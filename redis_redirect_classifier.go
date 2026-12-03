package task

import "errors"

// errNotImplemented is returned by every entry point while the classifier
// behavior is still missing.
var errNotImplemented = errors.New("not implemented")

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

// RedisRedirectClassifier keeps the slot-to-node map used by a cache proxy,
// tells permanent moves apart from one-shot redirects, and keeps the ask mark
// of every client connection separate.
type RedisRedirectClassifier struct {
	slotCount int
}

// NewRedisRedirectClassifier creates a classifier with a fixed number of
// slots.
func NewRedisRedirectClassifier(slotCount int) (*RedisRedirectClassifier, error) {
	return &RedisRedirectClassifier{slotCount: slotCount}, errNotImplemented
}

// ApplyMoved records a permanent redirect that moves a slot to another node.
func (c *RedisRedirectClassifier) ApplyMoved(slot int, node string, mapVersion uint64) error {
	return errNotImplemented
}

// BeginAsk registers a one-shot redirect for a single request and returns the
// token together with the target node.
func (c *RedisRedirectClassifier) BeginAsk(slot int, node string, tick int64) (AskToken, error) {
	return AskToken{}, errNotImplemented
}

// ConsumeAsk spends an ask token on one connection.
func (c *RedisRedirectClassifier) ConsumeAsk(token AskToken, conn string) error {
	return errNotImplemented
}

// MarkAsking records that a connection may spend a one-shot redirect.
func (c *RedisRedirectClassifier) MarkAsking(conn string) error {
	return errNotImplemented
}

// IsAsking reports whether a connection currently carries the asking mark.
func (c *RedisRedirectClassifier) IsAsking(conn string) bool {
	return false
}

// ClearAsk drops the asking mark of a connection.
func (c *RedisRedirectClassifier) ClearAsk(conn string) error {
	return errNotImplemented
}

// SlotOwner reports the node that owns a slot.
func (c *RedisRedirectClassifier) SlotOwner(slot int) (string, bool) {
	return "", false
}

// Version reports the mapping version in force.
func (c *RedisRedirectClassifier) Version() uint64 {
	return 0
}

// AuditCounters reports the permanent-move and one-shot-redirect counters.
func (c *RedisRedirectClassifier) AuditCounters() RedirectCounters {
	return RedirectCounters{}
}

// Snapshot serializes the slot map, ask tokens, connection marks and counters.
func (c *RedisRedirectClassifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the classifier state with the snapshot content.
func (c *RedisRedirectClassifier) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes slots, owners, tokens, marks and counters.
func (c *RedisRedirectClassifier) Stats() RedirectStats {
	return RedirectStats{}
}
