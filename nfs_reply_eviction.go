package task

import "errors"

// errNotImplemented marks the placeholder bodies shipped with the package.
var errNotImplemented = errors.New("not implemented")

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

// NfsReplyEviction stores request replies by slot and sequence number under a
// fixed entry limit. When the cache is full the earliest completed entry is
// evicted and its sequence is remembered so a replay of that sequence is
// refused instead of executed again.
type NfsReplyEviction struct {
	cacheSize int
}

// NewNfsReplyEviction creates a reply cache with a fixed entry limit. A limit
// below one reports ErrInvalidCacheSize.
func NewNfsReplyEviction(cacheSize int) (*NfsReplyEviction, error) {
	return nil, errNotImplemented
}

// Put stores the reply of one completed request. A negative slot reports
// ErrBadSlot. A sequence that was already evicted reports ErrEvicted and is
// not stored. Repeating an identical slot, sequence and epoch replaces the
// reply without growing the cache; the same slot and sequence under a
// different epoch reports ErrEpochMismatch. A new entry on a full cache first
// evicts the earliest completed entry.
func (c *NfsReplyEviction) Put(slot int, seq uint64, reply []byte, epoch uint64) error {
	return errNotImplemented
}

// Get returns the cached reply for a slot, sequence and session epoch. It
// reports ErrBadSlot for a negative slot, ErrEvicted for an evicted sequence,
// ErrEpochMismatch when the epoch differs from the stored one, and
// ErrCacheMiss when no reply is held. A hit returns a copy of the stored
// reply, does not change completion order and does not move the watermark.
func (c *NfsReplyEviction) Get(slot int, seq uint64, epoch uint64) ([]byte, bool, error) {
	return nil, false, errNotImplemented
}

// Evicted reports whether a sequence was ever evicted from the cache.
func (c *NfsReplyEviction) Evicted(seq uint64) bool {
	return false
}

// Watermark returns the highest sequence recorded by an eviction, or zero when
// nothing has been evicted yet. It never decreases.
func (c *NfsReplyEviction) Watermark() uint64 {
	return 0
}

// Entries returns a copy of the held entries in completion order.
func (c *NfsReplyEviction) Entries() []CacheEntry {
	return nil
}

// Size returns the number of held entries.
func (c *NfsReplyEviction) Size() int {
	return 0
}

// Evict removes one explicit entry. A negative slot reports ErrBadSlot, an
// unknown entry reports ErrCacheMiss and the newest reply of a slot reports
// ErrNotEvictable. A successful eviction records the sequence in the
// watermark, appends one audit record and leaves the cache one entry below its
// limit until the next write.
func (c *NfsReplyEviction) Evict(slot int, seq uint64) error {
	return errNotImplemented
}

// Clear drops every held entry. The eviction watermark and the audit trail are
// retained so replay protection survives a flush.
func (c *NfsReplyEviction) Clear() error {
	return errNotImplemented
}

// Snapshot serializes the capacity, the completion order, every held entry and
// the eviction watermark.
func (c *NfsReplyEviction) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the cache state from a snapshot. Data with more entries than
// capacity, incomplete entries, duplicate sequences, a sequence that is both
// live and evicted, or a watermark that disagrees with the evicted sequences
// reports ErrInvalidSnapshot and leaves the current cache untouched.
func (c *NfsReplyEviction) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the counters of one cache.
func (c *NfsReplyEviction) Stats() CacheStats {
	return CacheStats{}
}

// Audits returns a copy of the audit trail in the order the records were
// appended.
func (c *NfsReplyEviction) Audits() []AuditRecord {
	return nil
}
