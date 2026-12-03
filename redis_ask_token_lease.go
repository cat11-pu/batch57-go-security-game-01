package task

import "errors"

// errNotImplemented is returned by every entry point while the token lease is
// still missing.
var errNotImplemented = errors.New("not implemented")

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
	maxTokens int
	ttlTicks  int64
}

// NewRedisAskTokenLease creates a lease table with the given token capacity
// and lease length in logical ticks.
func NewRedisAskTokenLease(maxTokens int, ttlTicks int64) *RedisAskTokenLease {
	return &RedisAskTokenLease{maxTokens: maxTokens, ttlTicks: ttlTicks}
}

// Issue records a new token for the given slot, target node and connection at
// the given logical tick and returns the token string.
func (l *RedisAskTokenLease) Issue(slot int, node, conn string, tick int64) (string, error) {
	return "", errNotImplemented
}

// Consume spends a token on the connection it was issued for.
func (l *RedisAskTokenLease) Consume(token, conn string, tick int64) error {
	return errNotImplemented
}

// RevokeConn clears every unconsumed token bound to the connection and returns
// how many tokens were removed.
func (l *RedisAskTokenLease) RevokeConn(conn string) int {
	return 0
}

// Expire removes every token past its lease at the given logical tick and
// returns how many tokens were removed.
func (l *RedisAskTokenLease) Expire(tick int64) int {
	return 0
}

// Peek reports the record of one token.
func (l *RedisAskTokenLease) Peek(token string) (TokenView, error) {
	return TokenView{}, errNotImplemented
}

// BindTarget moves an unconsumed token to another target node.
func (l *RedisAskTokenLease) BindTarget(token, node string) error {
	return errNotImplemented
}

// ListByConn lists the unconsumed tokens bound to one connection.
func (l *RedisAskTokenLease) ListByConn(conn string) []string {
	return nil
}

// Usage reports how many records the table holds by state.
func (l *RedisAskTokenLease) Usage() LeaseUsage {
	return LeaseUsage{}
}

// Snapshot serializes the token records together with their connection
// bindings, expiration ticks and counters.
func (l *RedisAskTokenLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the lease state with the snapshot content.
func (l *RedisAskTokenLease) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the issuance, consumption, revocation, expiration and audit
// counters.
func (l *RedisAskTokenLease) Stats() LeaseStats {
	return LeaseStats{}
}
