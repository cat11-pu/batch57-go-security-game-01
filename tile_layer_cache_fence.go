package task

import "errors"

var (
	ErrInvalidConfig    = errors.New("invalid config")
	ErrLayerExists      = errors.New("layer already exists")
	ErrLayerUnknown     = errors.New("layer is unknown")
	ErrInvalidBudget    = errors.New("invalid layer budget")
	ErrVersionStale     = errors.New("tile version does not match the layer fence")
	ErrVersionReused    = errors.New("version cannot be reused or regressed")
	ErrLayerOccluded    = errors.New("layer is occluded")
	ErrInvalidTile      = errors.New("invalid tile coordinates or size")
	ErrTileExists       = errors.New("tile already cached")
	ErrTileUnknown      = errors.New("tile is unknown")
	ErrTileReleased     = errors.New("tile was already released")
	ErrPinConflict      = errors.New("tile pin state conflict")
	ErrQuotaExceeded    = errors.New("layer byte budget exceeded")
	ErrCapacityExceeded = errors.New("cache capacity exceeded")
	ErrOcclusionInvalid = errors.New("invalid occlusion relation")
	ErrOcclusionExists  = errors.New("occlusion relation already exists")
	ErrOcclusionMissing = errors.New("layer is not occluded")
	ErrOcclusionCycle   = errors.New("occlusion relation would create a cycle")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config controls the hard limits of a TileCache.
type Config struct {
	MaxLayers    int
	MaxTiles     int
	MaxBytes     int64
	MaxTileBytes int64
}

// Stats is a point-in-time counter view.
type Stats struct {
	Layers       int
	ActiveTiles  int
	BytesUsed    int64
	Stored       uint64
	Released     uint64
	Evicted      uint64
	Invalidated  uint64
	Rejected     uint64
	VersionBumps uint64
	Occlusions   uint64
}

// LayerInfo is a read-only view of one layer.
type LayerInfo struct {
	Name        string
	Budget      int64
	Used        int64
	Version     uint64
	ActiveTiles int
	Occluded    bool
	OccludedBy  string
}

// TileInfo is a read-only view of one cached tile.
type TileInfo struct {
	ID       uint64
	Layer    string
	X        int
	Y        int
	Version  uint64
	Bytes    int64
	LastUsed uint64
	Active   bool
	Pinned   bool
}

// TileCache is a concurrent tile-layer cache with occlusion relations,
// version fences, byte budgets and atomic snapshots.
type TileCache struct{}

// NewCache validates cfg and returns an empty cache.
func NewCache(cfg Config) (*TileCache, error) {
	return &TileCache{}, nil
}

// DeclareLayer creates a layer with a positive byte budget.
func (c *TileCache) DeclareLayer(name string, budget int64) error {
	return errNotImplemented
}

// Store caches one tile under the layer's current version.
func (c *TileCache) Store(layer string, version uint64, x, y int, size int64, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// Release frees a tile's bytes exactly once.
func (c *TileCache) Release(id uint64) error {
	return errNotImplemented
}

// Touch refreshes a tile's eviction stamp.
func (c *TileCache) Touch(id uint64, now uint64) error {
	return errNotImplemented
}

// Pin protects an active tile from Evict.
func (c *TileCache) Pin(id uint64) error {
	return errNotImplemented
}

// Unpin removes Evict protection from an active tile.
func (c *TileCache) Unpin(id uint64) error {
	return errNotImplemented
}

// Evict releases least-recently-used unpinned tiles until targetBytes are reclaimed.
func (c *TileCache) Evict(targetBytes int64) (int, int64) {
	return 0, 0
}

// AdvanceVersion moves a layer's fence forward and invalidates older tiles.
func (c *TileCache) AdvanceVersion(layer string, version uint64) error {
	return errNotImplemented
}

// Occlude declares that upper fully covers lower.
func (c *TileCache) Occlude(lower, upper string) error {
	return errNotImplemented
}

// Reveal clears a layer's occlusion at a strictly newer version.
func (c *TileCache) Reveal(layer string, version uint64) error {
	return errNotImplemented
}

// Snapshot serializes the active state.
func (c *TileCache) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot and swaps state atomically.
func (c *TileCache) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current counters.
func (c *TileCache) Stats() Stats {
	return Stats{}
}

// LayerInfo returns one layer's state.
func (c *TileCache) LayerInfo(name string) (LayerInfo, error) {
	return LayerInfo{}, errNotImplemented
}

// TileInfo returns one tile's state.
func (c *TileCache) TileInfo(id uint64) (TileInfo, error) {
	return TileInfo{}, errNotImplemented
}
