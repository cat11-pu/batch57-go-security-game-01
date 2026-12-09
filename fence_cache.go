package task

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

// maxConfigLevels bounds the number of tiers a cache may declare.
const maxConfigLevels = 16

// snapshotFormatVersion is the wire format understood by Snapshot/Restore.
const snapshotFormatVersion = 2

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

// cachedEntry is the single live replica of a key. A key never has more than
// one copy across all tiers; tiers[level] records which keys live there.
type cachedEntry struct {
	key     string
	level   int
	version uint64
	value   []byte
}

// snapshotEntryDTO is one serialized tier copy.
type snapshotEntryDTO struct {
	Key     string `json:"key"`
	Level   int    `json:"level"`
	Version uint64 `json:"version"`
	Value   string `json:"value"`
}

// snapshotDTO is the stable on-disk representation of the whole hierarchy,
// its per-key fences and its counters.
type snapshotDTO struct {
	Format   int                `json:"format"`
	Config   Config             `json:"config"`
	Fences   map[string]uint64  `json:"fences"`
	Entries  []snapshotEntryDTO `json:"entries"`
	Counters Stats              `json:"counters"`
}

// FenceCache is a multi-tier cache guarded by per-key version fences and
// snapshot/restore of the full hierarchy. All state is guarded by mu; the
// critical sections are O(1) map operations plus bounded byte copies.
type FenceCache struct {
	mu     sync.Mutex
	cfg    Config
	fences map[string]uint64
	copies map[string]*cachedEntry
	tiers  []map[string]struct{}
	stats  Stats
}

// NewFenceCache validates cfg and returns an empty multi-tier cache.
func NewFenceCache(cfg Config) (*FenceCache, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	tiers := make([]map[string]struct{}, cfg.Levels)
	for level := range tiers {
		tiers[level] = make(map[string]struct{})
	}
	return &FenceCache{
		cfg:    cfg,
		fences: make(map[string]uint64),
		copies: make(map[string]*cachedEntry),
		tiers:  tiers,
	}, nil
}

func validateConfig(cfg Config) error {
	if cfg.Levels < 1 || cfg.Levels > maxConfigLevels {
		return ErrInvalidConfig
	}
	if cfg.LevelCap < 1 || cfg.MaxKeyLen < 1 || cfg.MaxValueSize < 1 || cfg.MaxVersion < 1 {
		return ErrInvalidConfig
	}
	return nil
}

func (c *FenceCache) validLevel(level int) bool {
	return level >= 0 && level < c.cfg.Levels
}

func (c *FenceCache) validKey(key string) bool {
	return len(key) > 0 && len(key) <= c.cfg.MaxKeyLen
}

func (c *FenceCache) validVersion(version uint64) bool {
	return version >= 1 && version <= c.cfg.MaxVersion
}

// cloneBytes returns an owned copy of b so callers can never alias stored
// payloads and returned payloads can never mutate cached state.
func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// Put stores value at the given tier only when version is strictly above the
// key's fence, raising the fence and dropping any copy held at another tier.
func (c *FenceCache) Put(level int, key string, value []byte, version uint64) error {
	if !c.validLevel(level) {
		return ErrInvalidLevel
	}
	if !c.validKey(key) {
		return ErrInvalidKey
	}
	if len(value) > c.cfg.MaxValueSize {
		return ErrValueTooLarge
	}
	if !c.validVersion(version) {
		return ErrInvalidVersion
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// The fence is the water gate: a version at or below it is refused and
	// never advances the barrier.
	if version <= c.fences[key] {
		c.stats.Rejects++
		return ErrStaleVersion
	}

	existing, hasCopy := c.copies[key]
	sameTierOverwrite := hasCopy && existing.level == level
	if !sameTierOverwrite && len(c.tiers[level]) >= c.cfg.LevelCap {
		// Capacity is a hard limit: never evict a still-valid entry to make
		// room, and never advance the fence on a rejected write.
		c.stats.Rejects++
		return ErrLevelFull
	}

	c.fences[key] = version
	if hasCopy && existing.level != level {
		delete(c.tiers[existing.level], key)
	}
	c.copies[key] = &cachedEntry{
		key:     key,
		level:   level,
		version: version,
		value:   cloneBytes(value),
	}
	c.tiers[level][key] = struct{}{}
	c.stats.Puts++
	return nil
}

// Get returns the copy stored at exactly the requested tier when it is not
// older than minVersion. Other tiers are not consulted.
func (c *FenceCache) Get(level int, key string, minVersion uint64) ([]byte, error) {
	if !c.validLevel(level) {
		return nil, ErrInvalidLevel
	}
	if !c.validKey(key) {
		return nil, ErrInvalidKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.stats.Gets++
	entry, ok := c.copies[key]
	if !ok || entry.level != level {
		c.stats.Misses++
		return nil, ErrKeyMiss
	}
	if entry.version < minVersion {
		// Do not degrade to a newer/other copy: report the stale read honestly.
		c.stats.StaleReads++
		return nil, ErrStaleRead
	}
	c.stats.Hits++
	return cloneBytes(entry.value), nil
}

// Invalidate raises the key's fence to version and removes the copy from every
// tier. The version must be strictly above the current fence.
func (c *FenceCache) Invalidate(key string, version uint64) error {
	if !c.validKey(key) {
		return ErrInvalidKey
	}
	if !c.validVersion(version) {
		return ErrInvalidVersion
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if version <= c.fences[key] {
		c.stats.Rejects++
		return ErrVersionRegression
	}

	c.fences[key] = version
	if entry, ok := c.copies[key]; ok {
		delete(c.tiers[entry.level], key)
		delete(c.copies, key)
	}
	c.stats.Invalidations++
	return nil
}

// Fence reports the current fence of key, or zero when the key was never seen.
func (c *FenceCache) Fence(key string) (uint64, error) {
	if !c.validKey(key) {
		return 0, ErrInvalidKey
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fences[key], nil
}

// Move relocates the key's single copy to another tier when that tier has room.
func (c *FenceCache) Move(key string, level int) error {
	if !c.validKey(key) {
		return ErrInvalidKey
	}
	if !c.validLevel(level) {
		return ErrInvalidLevel
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.copies[key]
	if !ok {
		return ErrKeyMiss
	}
	if entry.level == level {
		return nil
	}
	if len(c.tiers[level]) >= c.cfg.LevelCap {
		c.stats.Rejects++
		return ErrLevelFull
	}

	delete(c.tiers[entry.level], key)
	entry.level = level
	c.tiers[level][key] = struct{}{}
	c.stats.Moves++
	return nil
}

// Evict removes the copy held at exactly the given tier. The fence is kept so
// that an evicted version cannot be replayed.
func (c *FenceCache) Evict(level int, key string) error {
	if !c.validLevel(level) {
		return ErrInvalidLevel
	}
	if !c.validKey(key) {
		return ErrInvalidKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.copies[key]
	if !ok || entry.level != level {
		return ErrKeyMiss
	}
	delete(c.tiers[level], key)
	delete(c.copies, key)
	c.stats.Evictions++
	return nil
}

// Flush drops every copy at one tier and reports how many were removed.
// Invalid or out-of-range levels report zero. Fences are preserved.
func (c *FenceCache) Flush(level int) int {
	if !c.validLevel(level) {
		return 0
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	removed := len(c.tiers[level])
	if removed == 0 {
		return 0
	}
	for key := range c.tiers[level] {
		delete(c.copies, key)
	}
	c.tiers[level] = make(map[string]struct{})
	c.stats.Flushes++
	return removed
}

// Snapshot serializes the full hierarchy, fences and counters in a stable
// order without mutating any counter.
func (c *FenceCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	dto := snapshotDTO{
		Format:   snapshotFormatVersion,
		Config:   c.cfg,
		Fences:   make(map[string]uint64, len(c.fences)),
		Entries:  make([]snapshotEntryDTO, 0, len(c.copies)),
		Counters: c.stats,
	}
	for key, fence := range c.fences {
		dto.Fences[key] = fence
	}

	for level := 0; level < c.cfg.Levels; level++ {
		keys := make([]string, 0, len(c.tiers[level]))
		for key := range c.tiers[level] {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			entry := c.copies[key]
			dto.Entries = append(dto.Entries, snapshotEntryDTO{
				Key:     key,
				Level:   level,
				Version: entry.version,
				Value:   base64.StdEncoding.EncodeToString(entry.value),
			})
		}
	}

	return json.Marshal(dto)
}

// Restore validates the whole snapshot against this cache's limits, then
// applies it atomically without ever lowering a live fence. Snapshot copies
// that are older than the live fence are dropped, so an invalidated or
// evicted version cannot come back through a rollback.
func (c *FenceCache) Restore(data []byte) error {
	var dto snapshotDTO
	if err := json.Unmarshal(data, &dto); err != nil {
		return ErrInvalidSnapshot
	}
	if dto.Format != snapshotFormatVersion {
		return ErrInvalidSnapshot
	}
	if dto.Config != c.cfg {
		return ErrInvalidSnapshot
	}

	for key, fence := range dto.Fences {
		if !c.validKey(key) || fence < 1 || fence > c.cfg.MaxVersion {
			return ErrInvalidSnapshot
		}
	}

	seenKeys := make(map[string]struct{}, len(dto.Entries))
	perLevel := make([]int, c.cfg.Levels)
	values := make([][]byte, len(dto.Entries))
	for i := range dto.Entries {
		entry := &dto.Entries[i]
		if !c.validKey(entry.Key) {
			return ErrInvalidSnapshot
		}
		if entry.Level < 0 || entry.Level >= c.cfg.Levels {
			return ErrInvalidSnapshot
		}
		if entry.Version < 1 || entry.Version > c.cfg.MaxVersion {
			return ErrInvalidSnapshot
		}
		value, err := base64.StdEncoding.DecodeString(entry.Value)
		if err != nil || len(value) > c.cfg.MaxValueSize {
			return ErrInvalidSnapshot
		}
		// Every serialized copy must agree with its key's serialized fence.
		if dto.Fences[entry.Key] != entry.Version {
			return ErrInvalidSnapshot
		}
		if _, duplicate := seenKeys[entry.Key]; duplicate {
			return ErrInvalidSnapshot
		}
		seenKeys[entry.Key] = struct{}{}
		perLevel[entry.Level]++
		if perLevel[entry.Level] > c.cfg.LevelCap {
			return ErrInvalidSnapshot
		}
		values[i] = value
	}

	// Validation is complete: build the replacement state and swap it in one
	// critical section so a failure above never touches live fences, entries
	// or occupancy.
	c.mu.Lock()
	defer c.mu.Unlock()

	newFences := make(map[string]uint64, len(c.fences)+len(dto.Fences))
	for key, fence := range c.fences {
		newFences[key] = fence
	}
	for key, fence := range dto.Fences {
		// Monotonic merge: rollback data never rolls fences backwards; keys
		// absent from the snapshot keep the current (higher) live fence.
		if fence > newFences[key] {
			newFences[key] = fence
		}
	}

	newCopies := make(map[string]*cachedEntry, len(dto.Entries))
	newTiers := make([]map[string]struct{}, c.cfg.Levels)
	for level := range newTiers {
		newTiers[level] = make(map[string]struct{})
	}

	for i := range dto.Entries {
		entry := &dto.Entries[i]
		// A live fence strictly above the snapshot copy voids it: an
		// invalidated/evicted/newer version must not resurrect via restore.
		if entry.Version < c.fences[entry.Key] {
			continue
		}
		newCopies[entry.Key] = &cachedEntry{
			key:     entry.Key,
			level:   entry.Level,
			version: entry.Version,
			value:   cloneBytes(values[i]),
		}
		newTiers[entry.Level][entry.Key] = struct{}{}
	}

	c.fences = newFences
	c.copies = newCopies
	c.tiers = newTiers
	c.stats = dto.Counters
	c.stats.Restores++
	return nil
}

// Stats returns a copy of the current counters.
func (c *FenceCache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// KeyInfo reports the fence and cached-copy view of one key.
func (c *FenceCache) KeyInfo(key string) (KeyInfo, error) {
	if !c.validKey(key) {
		return KeyInfo{}, ErrInvalidKey
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	info := KeyInfo{Key: key, Fence: c.fences[key], Level: -1}
	if entry, ok := c.copies[key]; ok {
		info.Present = true
		info.Level = entry.level
		info.Version = entry.version
		info.ValueSize = len(entry.value)
	}
	return info, nil
}

// LevelStats reports occupancy and capacity of one tier.
func (c *FenceCache) LevelStats(level int) (LevelStats, error) {
	if !c.validLevel(level) {
		return LevelStats{}, ErrInvalidLevel
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return LevelStats{Level: level, Entries: len(c.tiers[level]), Capacity: c.cfg.LevelCap}, nil
}
