package task

import (
	"encoding/json"
	"errors"
	"strconv"
	"sync"
)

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

type cacheKey struct {
	slot int
	seq  uint32
}

type slotRecord struct {
	state         SlotState
	lastCompleted uint32
	runningSeq    uint32
	token         string
}

// NfsSlotReplyCache tracks the expected sequence and the reply of every request
// slot of one session. A slot accepts a request only for its next sequence,
// runs at most one request at a time, and keeps the reply of the most recent
// completed requests so that a duplicate request is served from the cache
// instead of being executed again.
type NfsSlotReplyCache struct {
	mu sync.Mutex

	slotCount int
	cacheSize int
	slots     []slotRecord

	cache      map[cacheKey][]byte
	cacheOrder []cacheKey

	executions int
	hits       int
	misses     int
	evictions  int

	nextToken uint64
}

// NewNfsSlotReplyCache creates a cache with a fixed number of slots and a
// bounded number of cached replies shared by all slots. A non-positive cache
// size keeps no replies.
func NewNfsSlotReplyCache(slotCount, cacheSize int) *NfsSlotReplyCache {
	if slotCount < 0 {
		slotCount = 0
	}
	if cacheSize < 0 {
		cacheSize = 0
	}

	c := &NfsSlotReplyCache{
		slotCount: slotCount,
		cacheSize: cacheSize,
		slots:     make([]slotRecord, slotCount),
		cache:     make(map[cacheKey][]byte),
	}
	for i := range c.slots {
		c.slots[i].state = SlotIdle
	}
	return c
}

// Begin starts the request with the given sequence on a slot and returns a
// token that identifies the execution. The sequence must be exactly one past
// the last completed sequence of the slot (the first sequence is 1). A slot
// that is already executing a request rejects every new Begin with
// ErrSlotBusy.
func (c *NfsSlotReplyCache) Begin(slot int, seq uint32) (token string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slot < 0 || slot >= c.slotCount {
		return "", ErrBadSlot
	}

	record := &c.slots[slot]
	if record.state == SlotRunning {
		return "", ErrSlotBusy
	}

	expected, ok := nextSequence(record.lastCompleted)
	if !ok || seq != expected {
		return "", ErrBadSequence
	}

	c.nextToken++
	token = strconv.FormatUint(c.nextToken, 10)

	record.state = SlotRunning
	record.runningSeq = seq
	record.token = token
	c.executions++
	return token, nil
}

// Complete records the reply of the running request and advances the slot to
// the next expected sequence. It only accepts the slot and sequence that are
// currently executing; the reply enters the cache only on success.
func (c *NfsSlotReplyCache) Complete(slot int, seq uint32, reply []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slot < 0 || slot >= c.slotCount {
		return ErrBadSlot
	}

	record := &c.slots[slot]
	if record.state != SlotRunning || record.runningSeq != seq {
		return ErrBadSequence
	}

	record.lastCompleted = seq
	record.state = SlotDone
	record.runningSeq = 0
	record.token = ""
	c.putReplyLocked(slot, seq, reply)
	return nil
}

// Replay serves a duplicate request from the cache. A cached reply is returned
// with hit set and the request is not executed again. A sequence that completed
// before but is no longer cached reports ErrReplyEvicted; a sequence that never
// completed reports ErrReplyMissing.
func (c *NfsSlotReplyCache) Replay(slot int, seq uint32) (reply []byte, hit bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slot < 0 || slot >= c.slotCount {
		return nil, false, ErrBadSlot
	}

	if cached, ok := c.cache[cacheKey{slot: slot, seq: seq}]; ok {
		c.hits++
		return cloneBytes(cached), true, nil
	}

	c.misses++
	if seq >= 1 && seq <= c.slots[slot].lastCompleted {
		return nil, false, ErrReplyEvicted
	}
	return nil, false, ErrReplyMissing
}

// ReplyOf reports the cached reply of one sequence without executing anything.
func (c *NfsSlotReplyCache) ReplyOf(slot int, seq uint32) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slot < 0 || slot >= c.slotCount {
		return nil, false
	}
	cached, ok := c.cache[cacheKey{slot: slot, seq: seq}]
	if !ok {
		return nil, false
	}
	return cloneBytes(cached), true
}

// SlotState reports whether a slot is idle, running or done. An out-of-range
// slot reports SlotUnknown.
func (c *NfsSlotReplyCache) SlotState(slot int) SlotState {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slot < 0 || slot >= c.slotCount {
		return SlotUnknown
	}
	return c.slots[slot].state
}

// HighestSlot reports the highest slot number that has completed at least one
// request, or -1 when no slot has completed anything.
func (c *NfsSlotReplyCache) HighestSlot() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	for slot := c.slotCount - 1; slot >= 0; slot-- {
		if c.slots[slot].lastCompleted > 0 {
			return slot
		}
	}
	return -1
}

// InFlight reports how many slots are currently executing a request.
func (c *NfsSlotReplyCache) InFlight() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	running := 0
	for i := range c.slots {
		if c.slots[i].state == SlotRunning {
			running++
		}
	}
	return running
}

// ClearSlot resets an idle slot to its initial state: the slot expects
// sequence 1 again and its cached replies are dropped. A running slot cannot be
// cleared.
func (c *NfsSlotReplyCache) ClearSlot(slot int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slot < 0 || slot >= c.slotCount {
		return ErrBadSlot
	}
	if c.slots[slot].state == SlotRunning {
		return ErrSlotBusy
	}

	c.slots[slot] = slotRecord{state: SlotIdle}
	c.removeSlotRepliesLocked(slot)
	return nil
}

type snapshotSlot struct {
	State         SlotState `json:"state"`
	Expected      uint32    `json:"expected"`
	LastCompleted uint32    `json:"last_completed"`
	RunningSeq    uint32    `json:"running_seq,omitempty"`
	Token         string    `json:"token,omitempty"`
}

type snapshotReply struct {
	Slot  int    `json:"slot"`
	Seq   uint32 `json:"seq"`
	Reply []byte `json:"reply"`
}

type snapshotData struct {
	Version    int             `json:"version"`
	SlotCount  int             `json:"slot_count"`
	Slots      []snapshotSlot  `json:"slots"`
	Replies    []snapshotReply `json:"replies"`
	Executions int             `json:"executions"`
	Hits       int             `json:"hits"`
	Misses     int             `json:"misses"`
	Evictions  int             `json:"evictions"`
	NextToken  uint64          `json:"next_token"`
}

const snapshotVersion = 1

// Snapshot serializes the expected sequence of every slot, the executing
// request and the cached replies of the session.
func (c *NfsSlotReplyCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	slots := make([]snapshotSlot, c.slotCount)
	for slot := range c.slots {
		record := c.slots[slot]
		expected, _ := nextSequence(record.lastCompleted)
		slots[slot] = snapshotSlot{
			State:         record.state,
			Expected:      expected,
			LastCompleted: record.lastCompleted,
			RunningSeq:    record.runningSeq,
			Token:         record.token,
		}
	}

	replies := make([]snapshotReply, 0, len(c.cacheOrder))
	for _, key := range c.cacheOrder {
		replies = append(replies, snapshotReply{
			Slot:  key.slot,
			Seq:   key.seq,
			Reply: cloneBytes(c.cache[key]),
		})
	}

	return json.Marshal(snapshotData{
		Version:    snapshotVersion,
		SlotCount:  c.slotCount,
		Slots:      slots,
		Replies:    replies,
		Executions: c.executions,
		Hits:       c.hits,
		Misses:     c.misses,
		Evictions:  c.evictions,
		NextToken:  c.nextToken,
	})
}

// Restore replaces the cache content with a snapshot taken from a cache with
// the same slot count. Invalid bytes are rejected without touching the current
// state.
func (c *NfsSlotReplyCache) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if !validSnapshot(&snapshot, c.slotCount, c.cacheSize) {
		return ErrInvalidSnapshot
	}

	slots := make([]slotRecord, c.slotCount)
	for i, saved := range snapshot.Slots {
		slots[i] = slotRecord{
			state:         saved.State,
			lastCompleted: saved.LastCompleted,
			runningSeq:    saved.RunningSeq,
			token:         saved.Token,
		}
	}

	cache := make(map[cacheKey][]byte, len(snapshot.Replies))
	order := make([]cacheKey, 0, len(snapshot.Replies))
	for _, saved := range snapshot.Replies {
		key := cacheKey{slot: saved.Slot, seq: saved.Seq}
		cache[key] = cloneBytes(saved.Reply)
		order = append(order, key)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.slots = slots
	c.cache = cache
	c.cacheOrder = order
	c.executions = snapshot.Executions
	c.hits = snapshot.Hits
	c.misses = snapshot.Misses
	c.evictions = snapshot.Evictions
	c.nextToken = snapshot.NextToken
	return nil
}

// Stats summarizes slots, running requests, cached replies and counters.
func (c *NfsSlotReplyCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := CacheStats{
		Slots:      c.slotCount,
		Entries:    len(c.cache),
		Executions: c.executions,
		Hits:       c.hits,
		Misses:     c.misses,
		Evictions:  c.evictions,
	}
	for i := range c.slots {
		switch c.slots[i].state {
		case SlotRunning:
			stats.Running++
		case SlotDone:
			stats.Done++
		}
	}
	return stats
}

func nextSequence(last uint32) (uint32, bool) {
	if last == ^uint32(0) {
		return 0, false
	}
	return last + 1, true
}

func cloneBytes(data []byte) []byte {
	if data == nil {
		return nil
	}
	cloned := make([]byte, len(data))
	copy(cloned, data)
	return cloned
}

func (c *NfsSlotReplyCache) putReplyLocked(slot int, seq uint32, reply []byte) {
	if c.cacheSize == 0 {
		return
	}

	key := cacheKey{slot: slot, seq: seq}
	if _, exists := c.cache[key]; exists {
		c.cache[key] = cloneBytes(reply)
		return
	}

	for len(c.cacheOrder) >= c.cacheSize {
		oldest := c.cacheOrder[0]
		c.cacheOrder = c.cacheOrder[1:]
		delete(c.cache, oldest)
		c.evictions++
	}

	c.cache[key] = cloneBytes(reply)
	c.cacheOrder = append(c.cacheOrder, key)
}

func (c *NfsSlotReplyCache) removeSlotRepliesLocked(slot int) {
	kept := c.cacheOrder[:0]
	for _, key := range c.cacheOrder {
		if key.slot == slot {
			delete(c.cache, key)
			continue
		}
		kept = append(kept, key)
	}
	c.cacheOrder = kept
}

func validSnapshot(snapshot *snapshotData, slotCount, cacheSize int) bool {
	if snapshot.Version != snapshotVersion || snapshot.SlotCount != slotCount {
		return false
	}
	if len(snapshot.Slots) != slotCount {
		return false
	}
	if snapshot.Executions < 0 || snapshot.Hits < 0 || snapshot.Misses < 0 || snapshot.Evictions < 0 {
		return false
	}
	if len(snapshot.Replies) > cacheSize {
		return false
	}

	seen := make(map[cacheKey]bool, len(snapshot.Replies))
	for slot, saved := range snapshot.Slots {
		switch saved.State {
		case SlotIdle:
			if saved.LastCompleted != 0 || saved.Expected != 1 ||
				saved.RunningSeq != 0 || saved.Token != "" {
				return false
			}
		case SlotRunning:
			expected, ok := nextSequence(saved.LastCompleted)
			if !ok || saved.RunningSeq != expected || saved.Expected != expected || saved.Token == "" {
				return false
			}
		case SlotDone:
			expected, ok := nextSequence(saved.LastCompleted)
			if saved.LastCompleted == 0 || saved.RunningSeq != 0 || saved.Token != "" {
				return false
			}
			if (ok && saved.Expected != expected) || (!ok && saved.Expected != 0) {
				return false
			}
		default:
			return false
		}

		for _, savedReply := range snapshot.Replies {
			if savedReply.Slot != slot {
				continue
			}
			if savedReply.Seq < 1 || savedReply.Seq > saved.LastCompleted {
				return false
			}
		}
	}

	for _, savedReply := range snapshot.Replies {
		if savedReply.Slot < 0 || savedReply.Slot >= slotCount {
			return false
		}
		key := cacheKey{slot: savedReply.Slot, seq: savedReply.Seq}
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}
