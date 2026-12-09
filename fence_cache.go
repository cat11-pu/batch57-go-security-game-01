package task

import "errors"

var (
	ErrInvalidConfig     = errors.New("invalid config")
	ErrInvalidLevel      = errors.New("invalid cache level")
	ErrInvalidKey        = errors.New("invalid key")
	ErrValueTooLarge     = errors.New("value exceeds size limit")
	ErrInvalidVersion    = errors.New("invalid version")
	ErrStaleVersion      = errors.New("version is not above the fence")
	ErrVersionRegression = errors.New("version cannot regress or be reused")
	ErrLevelFull         = errors.New("level capacity exceeded")
	ErrKeyMiss           = errors.New("key is not present at this level")
	ErrStaleRead         = errors.New("cached copy is older than required")
	ErrInvalidSnapshot   = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config controls the number of tiers and the hard limits of a FenceCache.
type Config struct {
	Levels       int
	LevelCap     int
	MaxKeyLen    int
	MaxValueSize int
	MaxVersion   uint64
}

// Stats is a point-in-time counter view. It is copied, never shared.
type Stats struct {
	Puts          uint64 `json:"puts"`
	Gets          uint64 `json:"gets"`
	Hits          uint64 `json:"hits"`
	Misses        uint64 `json:"misses"`
	StaleReads    uint64 `json:"staleReads"`
	Invalidations uint64 `json:"invalidations"`
	Moves         uint64 `json:"moves"`
	Evictions     uint64 `json:"evictions"`
	Flushes       uint64 `json:"flushes"`
	Rejects       uint64 `json:"rejects"`
	Restores      uint64 `json:"restores"`
}

// KeyInfo is a read-only view of one key's fence and cached copy.
type KeyInfo struct {
	Key       string
	Fence     uint64
	Level     int
	Version   uint64
	ValueSize int
	Present   bool
}

// LevelStats is a read-only view of one tier's occupancy.
type LevelStats struct {
	Level    int
	Entries  int
	Capacity int
}

// FenceCache is a multi-tier cache guarded by per-key version fences and
// snapshot/restore of the full hierarchy.
type FenceCache struct{}

// NewFenceCache validates cfg and returns an empty multi-tier cache.
func NewFenceCache(cfg Config) (*FenceCache, error) {
	return &FenceCache{}, nil
}

// Put stores value at the given tier only when version is strictly above the
// key's fence, raising the fence and dropping any copy held at another tier.
func (c *FenceCache) Put(level int, key string, value []byte, version uint64) error {
	return errNotImplemented
}

// Get returns the copy stored at exactly the requested tier when it is not
// older than minVersion. Other tiers are not consulted.
func (c *FenceCache) Get(level int, key string, minVersion uint64) ([]byte, error) {
	return nil, errNotImplemented
}

// Invalidate raises the key's fence to version and removes the copy from every
// tier. The version must be strictly above the current fence.
func (c *FenceCache) Invalidate(key string, version uint64) error {
	return errNotImplemented
}

// Fence reports the current fence of key, or zero when the key was never seen.
func (c *FenceCache) Fence(key string) (uint64, error) {
	return 0, errNotImplemented
}

// Move relocates the key's single copy to another tier when that tier has room.
func (c *FenceCache) Move(key string, level int) error {
	return errNotImplemented
}

// Evict removes the copy held at exactly the given tier. The fence is kept so
// that an evicted version cannot be replayed.
func (c *FenceCache) Evict(level int, key string) error {
	return errNotImplemented
}

// Flush drops every copy at one tier and reports how many were removed.
func (c *FenceCache) Flush(level int) int {
	return 0
}

// Snapshot serializes the full hierarchy, fences and counters in a stable
// order without mutating any counter.
func (c *FenceCache) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates the whole snapshot against this cache's limits, then
// applies it without ever lowering a live fence. Snapshot copies that are older
// than the live fence are dropped, so an invalidated or evicted version cannot
// come back through a rollback.
func (c *FenceCache) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters.
func (c *FenceCache) Stats() Stats {
	return Stats{}
}

// KeyInfo reports the fence and cached-copy view of one key.
func (c *FenceCache) KeyInfo(key string) (KeyInfo, error) {
	return KeyInfo{}, errNotImplemented
}

// LevelStats reports occupancy and capacity of one tier.
func (c *FenceCache) LevelStats(level int) (LevelStats, error) {
	return LevelStats{}, errNotImplemented
}
