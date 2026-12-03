package task

import "errors"

// errNotImplemented is returned by every entry point while the slot sequence
// bookkeeping and the reply cache are still missing.
var errNotImplemented = errors.New("not implemented")

// Error codes reported by NfsSlotReplyCache.
var (
	// ErrBadSlot reports a slot number outside the configured range.
	ErrBadSlot = errors.New("slot number out of range")
	// ErrBadSequence reports a sequence that is not the next expected value.
	ErrBadSequence = errors.New("sequence is not the next expected value")
	// ErrSlotBusy reports a slot that is already executing a request.
	ErrSlotBusy = errors.New("slot is already executing a request")
	// ErrReplyMissing reports a sequence that has no recorded reply at all.
	ErrReplyMissing = errors.New("no reply recorded for sequence")
	// ErrReplyEvicted reports a sequence that completed before but whose reply
	// is no longer held by the cache.
	ErrReplyEvicted = errors.New("reply for sequence has been evicted")
	// ErrSessionClosed reports a request that arrives after its session closed.
	ErrSessionClosed = errors.New("session is closed")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid slot reply cache snapshot")
)

// SlotState is the state of one session slot.
type SlotState string

// Slot states. A slot is idle before its first request, running while one
// request executes, and done after that request completed; a done slot moves
// back to running when the next request starts.
const (
	SlotIdle    SlotState = "idle"
	SlotRunning SlotState = "running"
	SlotDone    SlotState = "done"
	SlotUnknown SlotState = "unknown"
)

// CacheStats summarizes one NfsSlotReplyCache. Executions counts the requests
// that started executing, Hits and Misses count replay lookups, Entries counts
// the replies currently held, and Evictions counts the replies dropped because
// the cache was full.
type CacheStats struct {
	Slots      int
	Running    int
	Done       int
	Entries    int
	Executions int
	Hits       int
	Misses     int
	Evictions  int
}

// NfsSlotReplyCache tracks the expected sequence and the reply of every request
// slot of one session. A slot accepts a request only for its next sequence,
// runs at most one request at a time, and keeps the reply of the most recent
// completed requests so that a duplicate request is served from the cache
// instead of being executed again.
type NfsSlotReplyCache struct {
	slotCount int
	cacheSize int
}

// NewNfsSlotReplyCache creates a cache with a fixed number of slots and a
// bounded number of cached replies shared by all slots. A non-positive cache
// size keeps no replies.
func NewNfsSlotReplyCache(slotCount, cacheSize int) *NfsSlotReplyCache {
	return &NfsSlotReplyCache{slotCount: slotCount, cacheSize: cacheSize}
}

// Begin starts the request with the given sequence on a slot and returns a
// token that identifies the execution. The sequence must be exactly one past
// the last completed sequence of the slot (the first sequence is 1). A slot
// that is already executing a request rejects every new Begin with
// ErrSlotBusy.
func (c *NfsSlotReplyCache) Begin(slot int, seq uint32) (token string, err error) {
	return "", errNotImplemented
}

// Complete records the reply of the running request and advances the slot to
// the next expected sequence. It only accepts the slot and sequence that are
// currently executing; the reply enters the cache only on success.
func (c *NfsSlotReplyCache) Complete(slot int, seq uint32, reply []byte) error {
	return errNotImplemented
}

// Replay serves a duplicate request from the cache. A cached reply is returned
// with hit set and the request is not executed again. A sequence that completed
// before but is no longer cached reports ErrReplyEvicted; a sequence that never
// completed reports ErrReplyMissing.
func (c *NfsSlotReplyCache) Replay(slot int, seq uint32) (reply []byte, hit bool, err error) {
	return nil, false, errNotImplemented
}

// ReplyOf reports the cached reply of one sequence without executing anything.
func (c *NfsSlotReplyCache) ReplyOf(slot int, seq uint32) ([]byte, bool) {
	return nil, false
}

// SlotState reports whether a slot is idle, running or done. An out-of-range
// slot reports SlotUnknown.
func (c *NfsSlotReplyCache) SlotState(slot int) SlotState {
	return ""
}

// HighestSlot reports the highest slot number that has completed at least one
// request, or -1 when no slot has completed anything.
func (c *NfsSlotReplyCache) HighestSlot() int {
	return 0
}

// InFlight reports how many slots are currently executing a request.
func (c *NfsSlotReplyCache) InFlight() int {
	return 0
}

// ClearSlot resets an idle slot to its initial state: the slot expects
// sequence 1 again and its cached replies are dropped. A running slot cannot be
// cleared.
func (c *NfsSlotReplyCache) ClearSlot(slot int) error {
	return errNotImplemented
}

// Snapshot serializes the expected sequence of every slot, the executing
// request and the cached replies of the session.
func (c *NfsSlotReplyCache) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the cache content with a snapshot taken from a cache with
// the same slot count. Invalid bytes are rejected without touching the current
// state.
func (c *NfsSlotReplyCache) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes slots, running requests, cached replies and counters.
func (c *NfsSlotReplyCache) Stats() CacheStats {
	return CacheStats{}
}
