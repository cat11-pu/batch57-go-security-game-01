package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// Lease error codes reported by RedisAskTokenLease.
var (
	// ErrTokenUnknown reports a token that was never issued or that has already
	// been cleared from the table.
	ErrTokenUnknown = errors.New("ask token is unknown")
	// ErrTokenUsed reports a token that has already been consumed.
	ErrTokenUsed = errors.New("ask token has already been consumed")
	// ErrTokenExpired reports a token past its lease at the given logical tick.
	ErrTokenExpired = errors.New("ask token has expired")
	// ErrConnMismatch reports a token presented on a connection other than the
	// one it was issued for.
	ErrConnMismatch = errors.New("ask token is bound to another connection")
	// ErrTokenLimit reports a new issuance refused because the table is full.
	ErrTokenLimit = errors.New("ask token table is full")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid ask token snapshot")
)

// Token states. A token starts issued and ends consumed or expired; a finished
// token never returns to issued.
const (
	TokenIssued   = "issued"
	TokenConsumed = "consumed"
	TokenExpired  = "expired"
)

// TokenView is the read-only projection of one token record.
type TokenView struct {
	Token        string
	Slot         int
	Node         string
	Conn         string
	IssuedTick   int64
	ExpireTick   int64
	State        string
	ConsumedTick int64
}

// LeaseUsage counts the records currently held by the table, split by state.
// It reports stored records only and never triggers cleanup.
type LeaseUsage struct {
	Max      int
	Live     int
	Consumed int
	Expired  int
}

// LeaseStats summarizes the counters of one token lease, including the audit
// records written by the issuance, consumption, revocation and expiration
// paths.
type LeaseStats struct {
	Issued          int
	Consumed        int
	Expired         int
	Revoked         int
	LimitRejects    int
	MismatchRejects int
	UsedRejects     int
	ExpiredRejects  int
	UnknownRejects  int
	Rebinds         int
	Audits          int
}

// RedisAskTokenLease keeps the ask tokens of a cluster reshard bound to the
// connection, target node, slot and expiration tick they were issued for.
type RedisAskTokenLease struct {
	mu        sync.Mutex
	maxTokens int
	ttlTicks  int64
	seq       uint64
	tokens    map[string]*tokenRecord
	order     []string
	stats     LeaseStats
	audits    []auditRecord
}

// tokenRecord is the stored state of one ask token.
type tokenRecord struct {
	Token        string `json:"token"`
	Slot         int    `json:"slot"`
	Node         string `json:"node"`
	Conn         string `json:"conn"`
	IssuedTick   int64  `json:"issuedTick"`
	ExpireTick   int64  `json:"expireTick"`
	State        string `json:"state"`
	ConsumedTick int64  `json:"consumedTick,omitempty"`
}

// auditRecord is one audit trail entry. Every issuance, consumption,
// revocation, expiration, rebind and refusal writes exactly one record so no
// invalidation path is ever silent.
type auditRecord struct {
	Path  string `json:"path"`
	Token string `json:"token,omitempty"`
	Conn  string `json:"conn,omitempty"`
	Tick  int64  `json:"tick,omitempty"`
	Note  string `json:"note,omitempty"`
}

const snapshotMagic = "redis-ask-token-lease/v1"

// snapshot is the serialized form of the lease table.
type snapshot struct {
	Magic     string        `json:"magic"`
	MaxTokens int           `json:"maxTokens"`
	TTLTicks  int64         `json:"ttlTicks"`
	Seq       uint64        `json:"seq"`
	Tokens    []tokenRecord `json:"tokens"`
	Stats     LeaseStats    `json:"stats"`
	Audits    []auditRecord `json:"audits"`
}

// NewRedisAskTokenLease creates a lease table with the given token capacity
// and lease length in logical ticks.
func NewRedisAskTokenLease(maxTokens int, ttlTicks int64) *RedisAskTokenLease {
	if maxTokens < 0 {
		maxTokens = 0
	}
	return &RedisAskTokenLease{
		maxTokens: maxTokens,
		ttlTicks:  ttlTicks,
		tokens:    make(map[string]*tokenRecord),
	}
}

// Issue records a new token for the given slot, target node and connection at
// the given logical tick and returns the token string.
func (l *RedisAskTokenLease) Issue(slot int, node, conn string, tick int64) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.tokens) >= l.maxTokens {
		l.reclaimLocked(tick)
	}
	if len(l.tokens) >= l.maxTokens {
		l.stats.LimitRejects++
		l.auditLocked("reject-limit", "", conn, tick, "token table full")
		return "", ErrTokenLimit
	}
	token := l.nextTokenLocked()
	l.tokens[token] = &tokenRecord{
		Token:      token,
		Slot:       slot,
		Node:       node,
		Conn:       conn,
		IssuedTick: tick,
		ExpireTick: tick + l.ttlTicks,
		State:      TokenIssued,
	}
	l.order = append(l.order, token)
	l.stats.Issued++
	l.auditLocked("issue", token, conn, tick, fmt.Sprintf("slot %d bound to %s", slot, node))
	return token, nil
}

// Consume spends a token on the connection it was issued for.
func (l *RedisAskTokenLease) Consume(token, conn string, tick int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.tokens[token]
	if !ok {
		l.stats.UnknownRejects++
		l.auditLocked("reject-unknown", token, conn, tick, "consume of unknown token")
		return ErrTokenUnknown
	}
	if rec.State == TokenConsumed {
		l.stats.UsedRejects++
		l.auditLocked("reject-used", token, conn, tick, "token already consumed")
		return ErrTokenUsed
	}
	if rec.State == TokenExpired {
		l.stats.ExpiredRejects++
		l.auditLocked("reject-expired", token, conn, tick, "token already expired")
		return ErrTokenExpired
	}
	if rec.Conn != conn {
		l.stats.MismatchRejects++
		l.auditLocked("reject-mismatch", token, conn, tick, "token bound to "+rec.Conn)
		return ErrConnMismatch
	}
	if tick > rec.ExpireTick {
		rec.State = TokenExpired
		l.stats.Expired++
		l.stats.ExpiredRejects++
		l.auditLocked("expire", token, conn, tick, "lease expired before consume")
		return ErrTokenExpired
	}
	rec.State = TokenConsumed
	rec.ConsumedTick = tick
	l.stats.Consumed++
	l.auditLocked("consume", token, conn, tick, "token consumed")
	return nil
}

// RevokeConn clears every unconsumed token bound to the connection and returns
// how many tokens were removed.
func (l *RedisAskTokenLease) RevokeConn(conn string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	removed := 0
	for _, id := range l.order {
		rec, ok := l.tokens[id]
		if !ok || rec.Conn != conn || rec.State == TokenConsumed {
			continue
		}
		delete(l.tokens, id)
		removed++
		l.stats.Revoked++
		l.auditLocked("revoke", id, conn, 0, "connection closed")
	}
	return removed
}

// Expire removes every token past its lease at the given logical tick and
// returns how many tokens were removed.
func (l *RedisAskTokenLease) Expire(tick int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	removed := 0
	for _, id := range l.order {
		rec, ok := l.tokens[id]
		if !ok {
			continue
		}
		switch {
		case rec.State == TokenExpired:
			delete(l.tokens, id)
			removed++
			l.auditLocked("expire", id, rec.Conn, tick, "expired record cleaned")
		case rec.State == TokenIssued && rec.ExpireTick < tick:
			delete(l.tokens, id)
			removed++
			l.stats.Expired++
			l.auditLocked("expire", id, rec.Conn, tick, "lease deadline passed")
		}
	}
	return removed
}

// Peek reports the record of one token.
func (l *RedisAskTokenLease) Peek(token string) (TokenView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.tokens[token]
	if !ok {
		return TokenView{}, ErrTokenUnknown
	}
	return TokenView{
		Token:        rec.Token,
		Slot:         rec.Slot,
		Node:         rec.Node,
		Conn:         rec.Conn,
		IssuedTick:   rec.IssuedTick,
		ExpireTick:   rec.ExpireTick,
		State:        rec.State,
		ConsumedTick: rec.ConsumedTick,
	}, nil
}

// BindTarget moves an unconsumed token to another target node.
func (l *RedisAskTokenLease) BindTarget(token, node string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	rec, ok := l.tokens[token]
	if !ok {
		l.stats.UnknownRejects++
		l.auditLocked("reject-unknown", token, "", 0, "rebind of unknown token")
		return ErrTokenUnknown
	}
	if rec.State == TokenConsumed {
		l.stats.UsedRejects++
		l.auditLocked("reject-used", token, rec.Conn, 0, "rebind of consumed token")
		return ErrTokenUsed
	}
	if rec.State == TokenExpired {
		l.stats.ExpiredRejects++
		l.auditLocked("reject-expired", token, rec.Conn, 0, "rebind of expired token")
		return ErrTokenExpired
	}
	if rec.Node == node {
		l.auditLocked("rebind-idempotent", token, rec.Conn, 0, "target already "+node)
		return nil
	}
	old := rec.Node
	rec.Node = node
	l.stats.Rebinds++
	l.auditLocked("rebind", token, rec.Conn, 0, fmt.Sprintf("target %s -> %s", old, node))
	return nil
}

// ListByConn lists the unconsumed tokens bound to one connection.
func (l *RedisAskTokenLease) ListByConn(conn string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, id := range l.order {
		rec, ok := l.tokens[id]
		if ok && rec.Conn == conn && rec.State == TokenIssued {
			out = append(out, id)
		}
	}
	return out
}

// Usage reports how many records the table holds by state.
func (l *RedisAskTokenLease) Usage() LeaseUsage {
	l.mu.Lock()
	defer l.mu.Unlock()
	usage := LeaseUsage{Max: l.maxTokens}
	for _, rec := range l.tokens {
		switch rec.State {
		case TokenIssued:
			usage.Live++
		case TokenConsumed:
			usage.Consumed++
		case TokenExpired:
			usage.Expired++
		}
	}
	return usage
}

// Snapshot serializes the token records together with their connection
// bindings, expiration ticks and counters.
func (l *RedisAskTokenLease) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	snap := snapshot{
		Magic:     snapshotMagic,
		MaxTokens: l.maxTokens,
		TTLTicks:  l.ttlTicks,
		Seq:       l.seq,
		Stats:     l.stats,
		Audits:    append([]auditRecord(nil), l.audits...),
	}
	for _, id := range l.order {
		if rec, ok := l.tokens[id]; ok {
			snap.Tokens = append(snap.Tokens, *rec)
		}
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the lease state with the snapshot content.
func (l *RedisAskTokenLease) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Magic != snapshotMagic || snap.MaxTokens < 0 {
		return ErrInvalidSnapshot
	}
	tokens := make(map[string]*tokenRecord, len(snap.Tokens))
	order := make([]string, 0, len(snap.Tokens))
	var voided []tokenRecord
	for i := range snap.Tokens {
		rec := snap.Tokens[i]
		if rec.Token == "" {
			return ErrInvalidSnapshot
		}
		if _, dup := tokens[rec.Token]; dup {
			return ErrInvalidSnapshot
		}
		switch rec.State {
		case TokenIssued:
			// A restore means every previously live connection is gone: tokens
			// issued to those connections are void even if the same connection
			// identifier shows up again later.
			voided = append(voided, rec)
		case TokenConsumed, TokenExpired:
			stored := rec
			tokens[stored.Token] = &stored
			order = append(order, stored.Token)
		default:
			return ErrInvalidSnapshot
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.maxTokens = snap.MaxTokens
	l.ttlTicks = snap.TTLTicks
	l.seq = snap.Seq
	l.tokens = tokens
	l.order = order
	l.stats = snap.Stats
	l.audits = append([]auditRecord(nil), snap.Audits...)
	for _, rec := range voided {
		l.auditLocked("restore-void", rec.Token, rec.Conn, 0, "token voided by snapshot restore")
	}
	return nil
}

// Stats reports the issuance, consumption, revocation, expiration and audit
// counters.
func (l *RedisAskTokenLease) Stats() LeaseStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// reclaimLocked drops finished records (consumed, expired, or past their
// lease at the given tick) to make room for a new issuance. Live tokens that
// have not reached their deadline are never evicted.
func (l *RedisAskTokenLease) reclaimLocked(tick int64) {
	for _, id := range l.order {
		rec, ok := l.tokens[id]
		if !ok {
			continue
		}
		switch {
		case rec.State == TokenConsumed:
			delete(l.tokens, id)
			l.auditLocked("reclaim", id, rec.Conn, tick, "consumed record reclaimed")
		case rec.State == TokenExpired:
			delete(l.tokens, id)
			l.auditLocked("reclaim", id, rec.Conn, tick, "expired record reclaimed")
		case rec.ExpireTick < tick:
			delete(l.tokens, id)
			l.stats.Expired++
			l.auditLocked("expire", id, rec.Conn, tick, "lease expired before reclaim")
		}
	}
}

// nextTokenLocked returns a fresh token string that is not present in the
// table.
func (l *RedisAskTokenLease) nextTokenLocked() string {
	for {
		l.seq++
		var buf [8]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return fmt.Sprintf("ask-%d", l.seq)
		}
		token := fmt.Sprintf("ask-%d-%s", l.seq, hex.EncodeToString(buf[:]))
		if _, exists := l.tokens[token]; !exists {
			return token
		}
	}
}

// auditLocked appends one audit record and keeps the audit counter in sync.
func (l *RedisAskTokenLease) auditLocked(path, token, conn string, tick int64, note string) {
	l.audits = append(l.audits, auditRecord{
		Path:  path,
		Token: token,
		Conn:  conn,
		Tick:  tick,
		Note:  note,
	})
	l.stats.Audits = len(l.audits)
}
