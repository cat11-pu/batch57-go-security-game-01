package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

var (
	// ErrCacheMiss reports that no reply is held for the slot and sequence.
	ErrCacheMiss = errors.New("reply is not cached")
	// ErrEvicted reports that the sequence was evicted from the cache and must
	// not be executed again.
	ErrEvicted = errors.New("reply sequence has been evicted")
	// ErrEpochMismatch reports a session epoch that differs from the epoch
	// stored with the cached reply.
	ErrEpochMismatch = errors.New("session epoch does not match the cached reply")
	// ErrBadSlot reports a negative slot number.
	ErrBadSlot = errors.New("slot number is invalid")
	// ErrNotEvictable reports an explicit eviction of the newest reply of a
	// slot.
	ErrNotEvictable = errors.New("entry is the latest reply of its slot")
	// ErrInvalidCacheSize reports a cache limit below one.
	ErrInvalidCacheSize = errors.New("cache size must be positive")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid reply cache snapshot")
)

// Audit record kinds. Every audit record carries the slot, sequence and epoch
// of the operation it describes.
const (
	// AuditCacheFull marks a write that arrived while the cache was full.
	AuditCacheFull = "cache_full"
	// AuditEvict marks one entry leaving the cache.
	AuditEvict = "evict"
	// AuditReject marks one refused operation.
	AuditReject = "reject"
)

const snapshotVersion = 1

// AuditRecord is one audit trail entry. Audit records never occupy cache
// entries.
type AuditRecord struct {
	Kind  string
	Slot  int
	Seq   uint64
	Epoch uint64
}

// CacheEntry is one reply held by the cache.
type CacheEntry struct {
	Slot      int
	Seq       uint64
	Epoch     uint64
	Reply     []byte
	Completed uint64
}

// CacheStats summarizes one reply cache.
type CacheStats struct {
	Size       int
	Capacity   int
	Watermark  uint64
	Hits       int
	Misses     int
	Evictions  int
	Rejections int
	Audits     int
}

// entryKey identifies one live reply by its slot and sequence number.
type entryKey struct {
	slot int
	seq  uint64
}

// cacheEntry is the mutable internal representation of a CacheEntry. The
// order slice holds the same pointers in completion order, oldest first.
type cacheEntry struct {
	slot      int
	seq       uint64
	epoch     uint64
	reply     []byte
	completed uint64
}

// snapshotEntry is one serialized cache entry. Reply is base64 encoded by
// encoding/json.
type snapshotEntry struct {
	Slot      int    `json:"slot"`
	Seq       uint64 `json:"seq"`
	Epoch     uint64 `json:"epoch"`
	Completed uint64 `json:"completed"`
	Reply     []byte `json:"reply"`
}

// snapshotPayload is the serialized cache state: completion order, every held
// entry, the full evicted-sequence set and the watermark.
type snapshotPayload struct {
	Version   int             `json:"version"`
	Capacity  int             `json:"capacity"`
	Watermark uint64          `json:"watermark"`
	Evicted   []uint64        `json:"evicted"`
	Entries   []snapshotEntry `json:"entries"`
}

// snapshotWire keeps entry payloads raw so every entry can be checked for
// completeness before its fields are decoded.
type snapshotWire struct {
	Version   int               `json:"version"`
	Capacity  int               `json:"capacity"`
	Watermark uint64            `json:"watermark"`
	Evicted   []uint64          `json:"evicted"`
	Entries   []json.RawMessage `json:"entries"`
}

// NfsReplyEviction stores request replies by slot and sequence number under a
// fixed entry limit. When the cache is full the earliest completed entry is
// evicted and its sequence is remembered so a replay of that sequence is
// refused instead of executed again.
type NfsReplyEviction struct {
	mu         sync.Mutex
	capacity   int
	index      map[entryKey]*cacheEntry
	order      []*cacheEntry
	evicted    map[uint64]struct{}
	watermark  uint64
	completion uint64

	audits     []AuditRecord
	hits       int
	misses     int
	evictions  int
	rejections int
}

// NewNfsReplyEviction creates a reply cache with a fixed entry limit. A limit
// below one reports ErrInvalidCacheSize.
func NewNfsReplyEviction(cacheSize int) (*NfsReplyEviction, error) {
	if cacheSize < 1 {
		return nil, fmt.Errorf("%w: cache size must be at least 1, got %d", ErrInvalidCacheSize, cacheSize)
	}
	return &NfsReplyEviction{
		capacity: cacheSize,
		index:    make(map[entryKey]*cacheEntry),
		evicted:  make(map[uint64]struct{}),
	}, nil
}

// Put stores the reply of one completed request. A negative slot reports
// ErrBadSlot. A sequence that was already evicted reports ErrEvicted and is
// not stored. Repeating an identical slot, sequence and epoch replaces the
// reply without growing the cache; the same slot and sequence under a
// different epoch reports ErrEpochMismatch. A new entry on a full cache first
// evicts the earliest completed entry.
func (c *NfsReplyEviction) Put(slot int, seq uint64, reply []byte, epoch uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slot < 0 {
		c.rejectLocked(slot, seq, epoch)
		return fmt.Errorf("%w: slot %d is negative", ErrBadSlot, slot)
	}
	if _, ok := c.evicted[seq]; ok {
		c.rejectLocked(slot, seq, epoch)
		return fmt.Errorf("%w: sequence %d was evicted", ErrEvicted, seq)
	}

	key := entryKey{slot: slot, seq: seq}
	if existing, ok := c.index[key]; ok {
		if existing.epoch != epoch {
			c.rejectLocked(slot, seq, epoch)
			return fmt.Errorf("%w: slot %d sequence %d carries epoch %d but the cached reply carries epoch %d",
				ErrEpochMismatch, slot, seq, epoch, existing.epoch)
		}
		existing.reply = cloneBytes(reply)
		return nil
	}

	if len(c.order) >= c.capacity {
		c.appendAuditLocked(AuditCacheFull, slot, seq, epoch)
		c.evictOldestLocked()
	}

	entry := &cacheEntry{
		slot:      slot,
		seq:       seq,
		epoch:     epoch,
		reply:     cloneBytes(reply),
		completed: c.completion + 1,
	}
	c.completion++
	c.index[key] = entry
	c.order = append(c.order, entry)
	return nil
}

// Get returns the cached reply for a slot, sequence and session epoch. It
// reports ErrBadSlot for a negative slot, ErrEvicted for an evicted sequence,
// ErrEpochMismatch when the epoch differs from the stored one, and
// ErrCacheMiss when no reply is held. A hit returns a copy of the stored
// reply, does not change completion order and does not move the watermark.
func (c *NfsReplyEviction) Get(slot int, seq uint64, epoch uint64) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slot < 0 {
		c.rejectLocked(slot, seq, epoch)
		return nil, false, fmt.Errorf("%w: slot %d is negative", ErrBadSlot, slot)
	}
	if _, ok := c.evicted[seq]; ok {
		c.rejectLocked(slot, seq, epoch)
		return nil, false, fmt.Errorf("%w: sequence %d was evicted", ErrEvicted, seq)
	}

	entry, ok := c.index[entryKey{slot: slot, seq: seq}]
	if !ok {
		c.misses++
		return nil, false, fmt.Errorf("%w: slot %d sequence %d", ErrCacheMiss, slot, seq)
	}
	if entry.epoch != epoch {
		c.rejectLocked(slot, seq, epoch)
		return nil, false, fmt.Errorf("%w: slot %d sequence %d", ErrEpochMismatch, slot, seq)
	}

	c.hits++
	return cloneBytes(entry.reply), true, nil
}

// Evicted reports whether a sequence was ever evicted from the cache.
func (c *NfsReplyEviction) Evicted(seq uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.evicted[seq]
	return ok
}

// Watermark returns the highest sequence recorded by an eviction, or zero when
// nothing has been evicted yet. It never decreases.
func (c *NfsReplyEviction) Watermark() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.watermark
}

// Entries returns a copy of the held entries in completion order.
func (c *NfsReplyEviction) Entries() []CacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()

	entries := make([]CacheEntry, 0, len(c.order))
	for _, entry := range c.order {
		entries = append(entries, CacheEntry{
			Slot:      entry.slot,
			Seq:       entry.seq,
			Epoch:     entry.epoch,
			Reply:     cloneBytes(entry.reply),
			Completed: entry.completed,
		})
	}
	return entries
}

// Size returns the number of held entries.
func (c *NfsReplyEviction) Size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.order)
}

// Evict removes one explicit entry. A negative slot reports ErrBadSlot, an
// unknown entry reports ErrCacheMiss and the newest reply of a slot reports
// ErrNotEvictable. A successful eviction records the sequence in the
// watermark, appends one audit record and leaves the cache one entry below its
// limit until the next write.
func (c *NfsReplyEviction) Evict(slot int, seq uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if slot < 0 {
		c.rejectLocked(slot, seq, 0)
		return fmt.Errorf("%w: slot %d is negative", ErrBadSlot, slot)
	}

	entry, ok := c.index[entryKey{slot: slot, seq: seq}]
	if !ok {
		return fmt.Errorf("%w: slot %d sequence %d", ErrCacheMiss, slot, seq)
	}

	var newest *cacheEntry
	for _, candidate := range c.order {
		if candidate.slot == slot {
			newest = candidate
		}
	}
	if newest == entry {
		c.rejectLocked(slot, seq, entry.epoch)
		return fmt.Errorf("%w: slot %d sequence %d", ErrNotEvictable, slot, seq)
	}

	c.removeEntryLocked(entry)
	return nil
}

// Clear drops every held entry. The eviction watermark and the audit trail
// are retained so replay protection survives a flush. Entries dropped by Clear
// are not marked as evicted: a later lookup of them is a cache miss, while a
// sequence removed by eviction stays permanently refused.
func (c *NfsReplyEviction) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.order = nil
	c.index = make(map[entryKey]*cacheEntry)
	return nil
}

// Snapshot serializes the capacity, the completion order, every held entry and
// the eviction watermark together with the full evicted-sequence set.
func (c *NfsReplyEviction) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Version:   snapshotVersion,
		Capacity:  c.capacity,
		Watermark: c.watermark,
		Evicted:   make([]uint64, 0, len(c.evicted)),
		Entries:   make([]snapshotEntry, 0, len(c.order)),
	}
	for seq := range c.evicted {
		payload.Evicted = append(payload.Evicted, seq)
	}
	sort.Slice(payload.Evicted, func(i, j int) bool {
		return payload.Evicted[i] < payload.Evicted[j]
	})
	for _, entry := range c.order {
		payload.Entries = append(payload.Entries, snapshotEntry{
			Slot:      entry.slot,
			Seq:       entry.seq,
			Epoch:     entry.epoch,
			Completed: entry.completed,
			Reply:     cloneBytes(entry.reply),
		})
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode reply cache snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the cache state from a snapshot. Data with more entries
// than capacity, incomplete entries, duplicate sequences, a sequence that is
// both live and evicted, or a watermark that disagrees with the evicted
// sequences reports ErrInvalidSnapshot and leaves the current cache untouched.
func (c *NfsReplyEviction) Restore(data []byte) error {
	payload, evictedSet, err := decodeSnapshot(data)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrInvalidSnapshot, err.Error())
	}
	if len(payload.Entries) > c.capacity {
		return fmt.Errorf("%w: %d entries exceed the fixed limit %d",
			ErrInvalidSnapshot, len(payload.Entries), c.capacity)
	}

	order := make([]*cacheEntry, 0, len(payload.Entries))
	index := make(map[entryKey]*cacheEntry, len(payload.Entries))
	var maxCompleted uint64
	for position, stored := range payload.Entries {
		key := entryKey{slot: stored.Slot, seq: stored.Seq}
		if _, exists := index[key]; exists {
			return fmt.Errorf("%w: duplicate slot/sequence %d/%d",
				ErrInvalidSnapshot, stored.Slot, stored.Seq)
		}
		completed := stored.Completed
		if completed == 0 {
			completed = uint64(position + 1)
		}
		if completed > maxCompleted {
			maxCompleted = completed
		}
		entry := &cacheEntry{
			slot:      stored.Slot,
			seq:       stored.Seq,
			epoch:     stored.Epoch,
			reply:     cloneBytes(stored.Reply),
			completed: completed,
		}
		index[key] = entry
		order = append(order, entry)
	}

	c.mu.Lock()
	c.order = order
	c.index = index
	c.evicted = evictedSet
	c.watermark = payload.Watermark
	c.completion = maxCompleted
	c.mu.Unlock()
	return nil
}

// Stats returns the counters of one cache.
func (c *NfsReplyEviction) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	return CacheStats{
		Size:       len(c.order),
		Capacity:   c.capacity,
		Watermark:  c.watermark,
		Hits:       c.hits,
		Misses:     c.misses,
		Evictions:  c.evictions,
		Rejections: c.rejections,
		Audits:     len(c.audits),
	}
}

// Audits returns a copy of the audit trail in the order the records were
// appended.
func (c *NfsReplyEviction) Audits() []AuditRecord {
	c.mu.Lock()
	defer c.mu.Unlock()

	records := make([]AuditRecord, len(c.audits))
	copy(records, c.audits)
	return records
}

// appendAuditLocked adds one audit record. The caller must hold c.mu.
func (c *NfsReplyEviction) appendAuditLocked(kind string, slot int, seq uint64, epoch uint64) {
	c.audits = append(c.audits, AuditRecord{
		Kind:  kind,
		Slot:  slot,
		Seq:   seq,
		Epoch: epoch,
	})
}

// rejectLocked records one refused operation and bumps the rejection counter.
// The caller must hold c.mu.
func (c *NfsReplyEviction) rejectLocked(slot int, seq uint64, epoch uint64) {
	c.appendAuditLocked(AuditReject, slot, seq, epoch)
	c.rejections++
}

// removeEntryLocked drops one live entry, records its sequence as evicted,
// advances the monotonic watermark and appends the eviction audit record.
// The caller must hold c.mu.
func (c *NfsReplyEviction) removeEntryLocked(target *cacheEntry) {
	for i, entry := range c.order {
		if entry == target {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
	delete(c.index, entryKey{slot: target.slot, seq: target.seq})

	c.evicted[target.seq] = struct{}{}
	if target.seq > c.watermark {
		c.watermark = target.seq
	}
	c.evictions++
	c.appendAuditLocked(AuditEvict, target.slot, target.seq, target.epoch)
}

// evictOldestLocked removes the earliest completed entry. The caller must
// hold c.mu and the cache must be non-empty.
func (c *NfsReplyEviction) evictOldestLocked() {
	if len(c.order) == 0 {
		return
	}
	c.removeEntryLocked(c.order[0])
}

// cloneBytes returns an independent copy of in so callers can never mutate the
// bytes held by the cache.
func cloneBytes(in []byte) []byte {
	if in == nil {
		return nil
	}
	out := make([]byte, len(in))
	copy(out, in)
	return out
}

// decodeSnapshot parses and fully validates a snapshot payload without
// touching the receiving cache. It returns the decoded entries, the evicted
// sequence set and the normalized watermark.
func decodeSnapshot(data []byte) (snapshotPayload, map[uint64]struct{}, error) {
	var wire snapshotWire
	if len(data) == 0 {
		return snapshotPayload{}, nil, errors.New("snapshot is empty")
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return snapshotPayload{}, nil, fmt.Errorf("snapshot is not valid JSON: %w", err)
	}
	if wire.Capacity < 1 {
		return snapshotPayload{}, nil, fmt.Errorf("capacity must be positive, got %d", wire.Capacity)
	}
	if len(wire.Entries) > wire.Capacity {
		return snapshotPayload{}, nil, fmt.Errorf("entries %d exceed capacity %d", len(wire.Entries), wire.Capacity)
	}

	evictedSet := make(map[uint64]struct{}, len(wire.Evicted))
	for _, seq := range wire.Evicted {
		evictedSet[seq] = struct{}{}
	}

	payload := snapshotPayload{
		Version:   wire.Version,
		Capacity:  wire.Capacity,
		Watermark: wire.Watermark,
		Evicted:   wire.Evicted,
		Entries:   make([]snapshotEntry, 0, len(wire.Entries)),
	}

	seenSeq := make(map[uint64]struct{}, len(wire.Entries))
	for i, raw := range wire.Entries {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return snapshotPayload{}, nil, fmt.Errorf("entry %d is not a JSON object: %w", i, err)
		}
		for _, required := range []string{"slot", "seq", "epoch", "reply"} {
			if _, ok := fields[required]; !ok {
				return snapshotPayload{}, nil, fmt.Errorf("entry %d is incomplete: missing %q", i, required)
			}
		}

		var entry snapshotEntry
		if err := json.Unmarshal(raw, &entry); err != nil {
			return snapshotPayload{}, nil, fmt.Errorf("entry %d is malformed: %w", i, err)
		}
		if entry.Slot < 0 {
			return snapshotPayload{}, nil, fmt.Errorf("entry %d carries negative slot %d", i, entry.Slot)
		}
		if _, duplicate := seenSeq[entry.Seq]; duplicate {
			return snapshotPayload{}, nil, fmt.Errorf("duplicate sequence %d", entry.Seq)
		}
		seenSeq[entry.Seq] = struct{}{}
		if _, liveAndEvicted := evictedSet[entry.Seq]; liveAndEvicted {
			return snapshotPayload{}, nil, fmt.Errorf("sequence %d is both live and evicted", entry.Seq)
		}
		payload.Entries = append(payload.Entries, entry)
	}

	var maxEvicted uint64
	for seq := range evictedSet {
		if seq > maxEvicted {
			maxEvicted = seq
		}
	}
	if wire.Watermark != maxEvicted {
		return snapshotPayload{}, nil, fmt.Errorf("watermark %d disagrees with evicted sequences (maximum %d)",
			wire.Watermark, maxEvicted)
	}

	return payload, evictedSet, nil
}
