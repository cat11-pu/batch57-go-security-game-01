package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Redirect error codes reported by RedisRedirectClassifier.
var (
	// ErrSlotOutOfRange reports a slot count or slot index that falls outside
	// the fixed slot range of a classifier.
	ErrSlotOutOfRange = errors.New("slot index out of range")
	// ErrMovedStale reports a permanent redirect whose mapping version is not
	// higher than the version already in force.
	ErrMovedStale = errors.New("moved carries an older mapping version")
	// ErrMovedConflict reports a permanent redirect at the current mapping
	// version that names a different node than the slot already owns.
	ErrMovedConflict = errors.New("moved conflicts with the current mapping")
	// ErrAskUnknown reports an ask token that is unknown, tampered with, or no
	// longer usable.
	ErrAskUnknown = errors.New("ask token is unknown or no longer usable")
	// ErrAskUsed reports an ask token that has already been spent on the same
	// connection.
	ErrAskUsed = errors.New("ask token has already been used")
	// ErrAskingRequired reports a connection that tries to spend an ask token
	// without carrying the asking mark.
	ErrAskingRequired = errors.New("connection has no asking mark")
	// ErrRedirectLoop reports a redirect chain that points back at a node the
	// slot has already left.
	ErrRedirectLoop = errors.New("redirect chain revisits a previous target")
	// ErrEmptyNode reports a blank target node name.
	ErrEmptyNode = errors.New("redirect target node name is empty")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid redirect snapshot")
)

// Ask token states. A token starts pending and ends used or expired; a
// finished token never returns to pending.
const (
	AskPending = "pending"
	AskUsed    = "used"
	AskExpired = "expired"
)

// AskToken is the one-shot redirect ticket issued for a slot, naming the
// target node of a single request.
type AskToken struct {
	Slot int
	Node string
	Seq  uint64
	Tick int64
}

// RedirectCounters keeps the two redirect classes apart: permanent moves are
// split by outcome, one-shot asks by lifecycle step.
type RedirectCounters struct {
	MovedApplied   uint64
	MovedDuplicate uint64
	MovedStale     uint64
	AskRegistered  uint64
	AskConsumed    uint64
	AskExpired     uint64
}

// RedirectStats summarizes the slot map, the outstanding ask tokens and the
// audit counters of one classifier.
type RedirectStats struct {
	Slots       int
	OwnedSlots  int
	Version     uint64
	PendingAsks int
	AskingConns int
	Counters    RedirectCounters
}

// askTokenRecord tracks the lifecycle of one issued one-shot token.
type askTokenRecord struct {
	token  AskToken
	status string
	conn   string
}

// snapshotToken is the JSON form of an ask token record.
type snapshotToken struct {
	Seq    uint64 `json:"seq"`
	Slot   int    `json:"slot"`
	Node   string `json:"node"`
	Tick   int64  `json:"tick"`
	Status string `json:"status"`
	Conn   string `json:"conn"`
}

// snapshotPayload is the serializable state of a RedisRedirectClassifier.
type snapshotPayload struct {
	Format    int              `json:"format"`
	Module    string           `json:"module"`
	SlotCount int              `json:"slotCount"`
	Version   uint64           `json:"version"`
	Frame     int64            `json:"frame"`
	NextSeq   uint64           `json:"nextSeq"`
	Owners    []string         `json:"owners"`
	Chains    [][]string       `json:"chains"`
	Asking    []string         `json:"asking"`
	Tokens    []snapshotToken  `json:"tokens"`
	Counters  RedirectCounters `json:"counters"`
}

const (
	snapshotFormat = 1
	snapshotModule = "gsb/batch57-go-safety-net-07"

	// askTokenTTLFrames bounds token life in logical frames: a token issued at
	// frame t is spendable through frame t+askTokenTTLFrames and expires once
	// the observed high-water frame passes that deadline.
	askTokenTTLFrames int64 = 64
)

// RedisRedirectClassifier keeps the slot-to-node map used by a cache proxy,
// tells permanent moves apart from one-shot redirects, and keeps the ask mark
// of every client connection separate. All state is guarded by mu.
type RedisRedirectClassifier struct {
	mu        sync.RWMutex
	slotCount int

	// owners[slot] is the current permanent owner; "" means unowned because
	// empty node names are rejected on entry.
	owners []string
	// chains[slot] is the ordered target history of applied permanent moves
	// for the slot; a repeated target within the chain closes a loop.
	chains [][]string

	// version is the monotonic mapping high-water mark.
	version uint64

	tokens  map[uint64]*askTokenRecord
	nextSeq uint64

	// asking is the set of connections carrying the per-connection ask mark.
	asking map[string]struct{}

	// frame is the high-water logical frame observed from BeginAsk ticks.
	frame int64

	counters RedirectCounters
}

// NewRedisRedirectClassifier creates a classifier with a fixed number of
// slots.
func NewRedisRedirectClassifier(slotCount int) (*RedisRedirectClassifier, error) {
	if slotCount <= 0 {
		return nil, ErrSlotOutOfRange
	}
	return &RedisRedirectClassifier{
		slotCount: slotCount,
		owners:    make([]string, slotCount),
		chains:    make([][]string, slotCount),
		tokens:    make(map[uint64]*askTokenRecord),
		asking:    make(map[string]struct{}),
	}, nil
}

// ApplyMoved records a permanent redirect that moves a slot to another node.
// A map version strictly above the version in force takes effect; an equal
// version is either an idempotent replay of the same migration or a conflict
// with another node; an older version is stale. A target already present in
// the slot's migration chain is rejected as a redirect loop.
func (c *RedisRedirectClassifier) ApplyMoved(slot int, node string, mapVersion uint64) error {
	if slot < 0 || slot >= c.slotCount {
		return ErrSlotOutOfRange
	}
	if node == "" {
		return ErrEmptyNode
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	switch {
	case mapVersion < c.version:
		c.counters.MovedStale++
		return ErrMovedStale
	case mapVersion == c.version:
		if c.owners[slot] == node {
			c.counters.MovedDuplicate++
			return nil
		}
		return ErrMovedConflict
	default:
		for _, previous := range c.chains[slot] {
			if previous == node {
				return ErrRedirectLoop
			}
		}
		c.owners[slot] = node
		c.chains[slot] = append(c.chains[slot], node)
		c.version = mapVersion
		c.counters.MovedApplied++
		return nil
	}
}

// BeginAsk registers a one-shot redirect for a single request and returns the
// token together with the target node.
func (c *RedisRedirectClassifier) BeginAsk(slot int, node string, tick int64) (AskToken, error) {
	if slot < 0 || slot >= c.slotCount {
		return AskToken{}, ErrSlotOutOfRange
	}
	if node == "" {
		return AskToken{}, ErrEmptyNode
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.nextSeq++
	token := AskToken{Slot: slot, Node: node, Seq: c.nextSeq, Tick: tick}
	c.tokens[token.Seq] = &askTokenRecord{token: token, status: AskPending}
	if tick > c.frame {
		c.frame = tick
	}
	c.counters.AskRegistered++
	return token, nil
}

// ConsumeAsk spends an ask token on one connection.
func (c *RedisRedirectClassifier) ConsumeAsk(token AskToken, conn string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	record, ok := c.tokens[token.Seq]
	if !ok || record.token != token {
		return ErrAskUnknown
	}

	switch record.status {
	case AskUsed:
		if record.conn == conn {
			return ErrAskUsed
		}
		return ErrAskUnknown
	case AskExpired:
		return ErrAskUnknown
	}

	age := c.frame - record.token.Tick
	if age < 0 {
		age = 0
	}
	if age > askTokenTTLFrames {
		record.status = AskExpired
		c.counters.AskExpired++
		return ErrAskUnknown
	}

	if _, marked := c.asking[conn]; !marked {
		return ErrAskingRequired
	}

	record.status = AskUsed
	record.conn = conn
	c.counters.AskConsumed++
	return nil
}

// MarkAsking records that a connection may spend a one-shot redirect.
func (c *RedisRedirectClassifier) MarkAsking(conn string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asking[conn] = struct{}{}
	return nil
}

// IsAsking reports whether a connection currently carries the asking mark.
func (c *RedisRedirectClassifier) IsAsking(conn string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.asking[conn]
	return ok
}

// ClearAsk drops the asking mark of a connection.
func (c *RedisRedirectClassifier) ClearAsk(conn string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.asking, conn)
	return nil
}

// SlotOwner reports the node that owns a slot.
func (c *RedisRedirectClassifier) SlotOwner(slot int) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if slot < 0 || slot >= c.slotCount {
		return "", false
	}
	node := c.owners[slot]
	return node, node != ""
}

// Version reports the mapping version in force.
func (c *RedisRedirectClassifier) Version() uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.version
}

// AuditCounters reports the permanent-move and one-shot-redirect counters.
func (c *RedisRedirectClassifier) AuditCounters() RedirectCounters {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.counters
}

// Snapshot serializes the slot map, ask tokens, connection marks and counters.
func (c *RedisRedirectClassifier) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Format:    snapshotFormat,
		Module:    snapshotModule,
		SlotCount: c.slotCount,
		Version:   c.version,
		Frame:     c.frame,
		NextSeq:   c.nextSeq,
		Owners:    append([]string(nil), c.owners...),
		Chains:    make([][]string, c.slotCount),
		Asking:    make([]string, 0, len(c.asking)),
		Tokens:    make([]snapshotToken, 0, len(c.tokens)),
		Counters:  c.counters,
	}
	for slot, chain := range c.chains {
		payload.Chains[slot] = append([]string(nil), chain...)
	}
	for conn := range c.asking {
		payload.Asking = append(payload.Asking, conn)
	}
	sort.Strings(payload.Asking)
	for seq, record := range c.tokens {
		payload.Tokens = append(payload.Tokens, snapshotToken{
			Seq:    seq,
			Slot:   record.token.Slot,
			Node:   record.token.Node,
			Tick:   record.token.Tick,
			Status: record.status,
			Conn:   record.conn,
		})
	}
	sort.Slice(payload.Tokens, func(i, j int) bool {
		return payload.Tokens[i].Seq < payload.Tokens[j].Seq
	})

	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return data, nil
}

// Restore replaces the classifier state with the snapshot content.
func (c *RedisRedirectClassifier) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Format != snapshotFormat || payload.Module != snapshotModule {
		return ErrInvalidSnapshot
	}
	if payload.SlotCount != c.slotCount {
		return ErrInvalidSnapshot
	}
	if len(payload.Owners) != c.slotCount || len(payload.Chains) != c.slotCount {
		return ErrInvalidSnapshot
	}

	asking := make(map[string]struct{}, len(payload.Asking))
	for _, conn := range payload.Asking {
		asking[conn] = struct{}{}
	}

	tokens := make(map[uint64]*askTokenRecord, len(payload.Tokens))
	var maxSeq uint64
	for _, item := range payload.Tokens {
		if item.Seq == 0 || item.Slot < 0 || item.Slot >= c.slotCount {
			return ErrInvalidSnapshot
		}
		switch item.Status {
		case AskPending, AskUsed, AskExpired:
		default:
			return ErrInvalidSnapshot
		}
		if item.Seq > maxSeq {
			maxSeq = item.Seq
		}
		tokens[item.Seq] = &askTokenRecord{
			token:  AskToken{Slot: item.Slot, Node: item.Node, Seq: item.Seq, Tick: item.Tick},
			status: item.Status,
			conn:   item.Conn,
		}
	}
	nextSeq := payload.NextSeq
	if nextSeq < maxSeq {
		nextSeq = maxSeq
	}

	c.mu.Lock()
	c.owners = payload.Owners
	c.chains = payload.Chains
	c.version = payload.Version
	c.frame = payload.Frame
	c.nextSeq = nextSeq
	c.asking = asking
	c.tokens = tokens
	c.counters = payload.Counters
	c.mu.Unlock()
	return nil
}

// Stats summarizes slots, owners, tokens, marks and counters.
func (c *RedisRedirectClassifier) Stats() RedirectStats {
	c.mu.RLock()
	defer c.mu.RUnlock()

	ownedSlots := 0
	for _, owner := range c.owners {
		if owner != "" {
			ownedSlots++
		}
	}
	pendingAsks := 0
	for _, record := range c.tokens {
		if record.status == AskPending {
			pendingAsks++
		}
	}

	return RedirectStats{
		Slots:       c.slotCount,
		OwnedSlots:  ownedSlots,
		Version:     c.version,
		PendingAsks: pendingAsks,
		AskingConns: len(c.asking),
		Counters:    c.counters,
	}
}
