package task

import (
	"bytes"
	"container/heap"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
)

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

const snapshotFormatVersion = 1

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

type tileKey struct {
	x int
	y int
}

type tileState struct {
	id        uint64
	layer     string
	x         int
	y         int
	version   uint64
	bytes     int64
	lastUsed  uint64
	active    bool
	pinned    bool
	owner     *layerState
	heapIndex int
}

type layerState struct {
	name       string
	budget     int64
	used       int64
	version    uint64
	occluded   bool
	occludedBy string
	occludedAt uint64
	tiles      map[tileKey]*tileState
}

type evictHeap []*tileState

func (h evictHeap) Len() int {
	return len(h)
}

func (h evictHeap) Less(i, j int) bool {
	if h[i].lastUsed != h[j].lastUsed {
		return h[i].lastUsed < h[j].lastUsed
	}
	return h[i].id < h[j].id
}

func (h evictHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].heapIndex = i
	h[j].heapIndex = j
}

func (h *evictHeap) Push(x any) {
	t := x.(*tileState)
	t.heapIndex = len(*h)
	*h = append(*h, t)
}

func (h *evictHeap) Pop() any {
	old := *h
	n := len(old)
	t := old[n-1]
	old[n-1] = nil
	*h = old[:n-1]
	t.heapIndex = -1
	return t
}

// TileCache is a concurrent tile-layer cache with occlusion relations,
// version fences, byte budgets and atomic snapshots.
type TileCache struct {
	mu     sync.Mutex
	cfg    Config
	layers map[string]*layerState
	tiles  map[uint64]*tileState
	evict  evictHeap
	nextID uint64
	stats  Stats
}

// NewCache validates cfg and returns an empty cache.
func NewCache(cfg Config) (*TileCache, error) {
	if !validConfig(cfg) {
		return nil, ErrInvalidConfig
	}
	return &TileCache{
		cfg:    cfg,
		layers: make(map[string]*layerState),
		tiles:  make(map[uint64]*tileState),
		nextID: 1,
	}, nil
}

func validConfig(cfg Config) bool {
	return cfg.MaxLayers > 0 && cfg.MaxTiles > 0 && cfg.MaxBytes > 0 && cfg.MaxTileBytes > 0
}

// DeclareLayer creates a layer with a positive byte budget.
func (c *TileCache) DeclareLayer(name string, budget int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(name) == "" {
		c.stats.Rejected++
		return ErrInvalidConfig
	}
	if budget <= 0 {
		c.stats.Rejected++
		return ErrInvalidBudget
	}
	if _, ok := c.layers[name]; ok {
		c.stats.Rejected++
		return ErrLayerExists
	}
	if len(c.layers) >= c.cfg.MaxLayers {
		c.stats.Rejected++
		return ErrCapacityExceeded
	}

	c.layers[name] = &layerState{
		name:   name,
		budget: budget,
		tiles:  make(map[tileKey]*tileState),
	}
	c.stats.Layers++
	return nil
}

// Store caches one tile under the layer's current version.
func (c *TileCache) Store(layer string, version uint64, x, y int, size int64, now uint64) (uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	l, ok := c.layers[layer]
	if !ok {
		c.stats.Rejected++
		return 0, ErrLayerUnknown
	}
	if l.occluded {
		c.stats.Rejected++
		return 0, ErrLayerOccluded
	}
	if version != l.version {
		c.stats.Rejected++
		return 0, ErrVersionStale
	}
	if x < 0 || y < 0 || size <= 0 || size > c.cfg.MaxTileBytes {
		c.stats.Rejected++
		return 0, ErrInvalidTile
	}
	key := tileKey{x: x, y: y}
	if _, exists := l.tiles[key]; exists {
		c.stats.Rejected++
		return 0, ErrTileExists
	}
	if size > l.budget-l.used {
		c.stats.Rejected++
		return 0, ErrQuotaExceeded
	}
	if c.stats.ActiveTiles >= c.cfg.MaxTiles || size > c.cfg.MaxBytes-c.stats.BytesUsed {
		c.stats.Rejected++
		return 0, ErrCapacityExceeded
	}
	if c.nextID == 0 {
		c.stats.Rejected++
		return 0, ErrCapacityExceeded
	}

	id := c.nextID
	if c.nextID == math.MaxUint64 {
		c.nextID = 0
	} else {
		c.nextID++
	}

	t := &tileState{
		id:        id,
		layer:     layer,
		x:         x,
		y:         y,
		version:   version,
		bytes:     size,
		lastUsed:  now,
		active:    true,
		owner:     l,
		heapIndex: -1,
	}
	l.tiles[key] = t
	l.used += size
	c.tiles[id] = t
	c.stats.ActiveTiles++
	c.stats.BytesUsed += size
	c.stats.Stored++
	heap.Push(&c.evict, t)
	return id, nil
}

// Release frees a tile's bytes exactly once.
func (c *TileCache) Release(id uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.tiles[id]
	if !ok {
		c.stats.Rejected++
		return ErrTileUnknown
	}
	if !t.active {
		c.stats.Rejected++
		return ErrTileReleased
	}
	c.deactivate(t)
	c.stats.Released++
	return nil
}

// Touch refreshes a tile's eviction stamp.
func (c *TileCache) Touch(id uint64, now uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.tiles[id]
	if !ok {
		c.stats.Rejected++
		return ErrTileUnknown
	}
	if !t.active {
		c.stats.Rejected++
		return ErrTileReleased
	}
	t.lastUsed = now
	if t.heapIndex >= 0 {
		heap.Fix(&c.evict, t.heapIndex)
	}
	return nil
}

// Pin protects an active tile from Evict.
func (c *TileCache) Pin(id uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.tiles[id]
	if !ok {
		c.stats.Rejected++
		return ErrTileUnknown
	}
	if !t.active {
		c.stats.Rejected++
		return ErrTileReleased
	}
	if t.pinned {
		c.stats.Rejected++
		return ErrPinConflict
	}
	if t.heapIndex >= 0 {
		heap.Remove(&c.evict, t.heapIndex)
	}
	t.pinned = true
	return nil
}

// Unpin removes Evict protection from an active tile.
func (c *TileCache) Unpin(id uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.tiles[id]
	if !ok {
		c.stats.Rejected++
		return ErrTileUnknown
	}
	if !t.active {
		c.stats.Rejected++
		return ErrTileReleased
	}
	if !t.pinned {
		c.stats.Rejected++
		return ErrPinConflict
	}
	t.pinned = false
	heap.Push(&c.evict, t)
	return nil
}

// Evict releases least-recently-used unpinned tiles until targetBytes are reclaimed.
func (c *TileCache) Evict(targetBytes int64) (int, int64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if targetBytes <= 0 {
		return 0, 0
	}
	count := 0
	var freed int64
	for freed < targetBytes && c.evict.Len() > 0 {
		t := heap.Pop(&c.evict).(*tileState)
		if !t.active || t.pinned {
			continue
		}
		c.deactivate(t)
		c.stats.Evicted++
		count++
		freed += t.bytes
	}
	return count, freed
}

// AdvanceVersion moves a layer's fence forward and invalidates older tiles.
func (c *TileCache) AdvanceVersion(layer string, version uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	l, ok := c.layers[layer]
	if !ok {
		c.stats.Rejected++
		return ErrLayerUnknown
	}
	if version <= l.version {
		c.stats.Rejected++
		return ErrVersionReused
	}
	c.invalidateLayer(l)
	l.version = version
	c.stats.VersionBumps++
	return nil
}

// Occlude declares that upper fully covers lower.
func (c *TileCache) Occlude(lower, upper string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(lower) == "" || strings.TrimSpace(upper) == "" || lower == upper {
		c.stats.Rejected++
		return ErrOcclusionInvalid
	}
	lowerLayer, ok := c.layers[lower]
	if !ok {
		c.stats.Rejected++
		return ErrLayerUnknown
	}
	upperLayer, ok := c.layers[upper]
	if !ok {
		c.stats.Rejected++
		return ErrLayerUnknown
	}
	if lowerLayer.occluded {
		c.stats.Rejected++
		return ErrOcclusionExists
	}
	for cur := upperLayer; cur != nil; {
		if cur.name == lower {
			c.stats.Rejected++
			return ErrOcclusionCycle
		}
		if cur.occludedBy == "" {
			break
		}
		cur = c.layers[cur.occludedBy]
	}

	c.invalidateLayer(lowerLayer)
	lowerLayer.occluded = true
	lowerLayer.occludedBy = upper
	lowerLayer.occludedAt = lowerLayer.version
	c.stats.Occlusions++
	return nil
}

// Reveal clears a layer's occlusion at a strictly newer version.
func (c *TileCache) Reveal(layer string, version uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	l, ok := c.layers[layer]
	if !ok {
		c.stats.Rejected++
		return ErrLayerUnknown
	}
	if !l.occluded {
		c.stats.Rejected++
		return ErrOcclusionMissing
	}
	if version <= l.version {
		c.stats.Rejected++
		return ErrVersionReused
	}
	c.invalidateLayer(l)
	l.version = version
	l.occluded = false
	l.occludedBy = ""
	l.occludedAt = 0
	c.stats.VersionBumps++
	return nil
}

func (c *TileCache) deactivate(t *tileState) {
	if !t.active {
		return
	}
	if t.heapIndex >= 0 {
		heap.Remove(&c.evict, t.heapIndex)
	}
	delete(t.owner.tiles, tileKey{x: t.x, y: t.y})
	t.active = false
	t.pinned = false
	t.owner.used -= t.bytes
	c.stats.ActiveTiles--
	c.stats.BytesUsed -= t.bytes
}

func (c *TileCache) invalidateLayer(l *layerState) {
	for _, t := range l.tiles {
		c.deactivate(t)
		c.stats.Invalidated++
	}
}

type snapshot struct {
	Format int             `json:"version"`
	Config Config          `json:"config"`
	NextID uint64          `json:"next_id"`
	Stats  Stats           `json:"stats"`
	Layers []snapshotLayer `json:"layers"`
}

type snapshotLayer struct {
	Name        string         `json:"name"`
	Budget      int64          `json:"budget"`
	Used        int64          `json:"used"`
	Version     uint64         `json:"version"`
	ActiveTiles int            `json:"active_tiles"`
	Occluded    bool           `json:"occluded"`
	OccludedBy  string         `json:"occluded_by"`
	OccludedAt  uint64         `json:"occluded_at"`
	Tiles       []snapshotTile `json:"tiles"`
}

type snapshotTile struct {
	ID       uint64 `json:"id"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Version  uint64 `json:"version"`
	Bytes    int64  `json:"bytes"`
	LastUsed uint64 `json:"last_used"`
	Active   bool   `json:"active"`
	Pinned   bool   `json:"pinned"`
}

// Snapshot serializes the active state.
func (c *TileCache) Snapshot() ([]byte, error) {
	c.mu.Lock()
	snap := snapshot{
		Format: snapshotFormatVersion,
		Config: c.cfg,
		NextID: c.nextID,
		Stats:  c.stats,
		Layers: make([]snapshotLayer, 0, len(c.layers)),
	}

	names := make([]string, 0, len(c.layers))
	for name := range c.layers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		l := c.layers[name]
		sl := snapshotLayer{
			Name:        l.name,
			Budget:      l.budget,
			Used:        l.used,
			Version:     l.version,
			ActiveTiles: len(l.tiles),
			Occluded:    l.occluded,
			OccludedBy:  l.occludedBy,
			OccludedAt:  l.occludedAt,
			Tiles:       make([]snapshotTile, 0, len(l.tiles)),
		}
		for _, t := range l.tiles {
			sl.Tiles = append(sl.Tiles, snapshotTile{
				ID:       t.id,
				X:        t.x,
				Y:        t.y,
				Version:  t.version,
				Bytes:    t.bytes,
				LastUsed: t.lastUsed,
				Active:   t.active,
				Pinned:   t.pinned,
			})
		}
		sort.Slice(sl.Tiles, func(i, j int) bool {
			return sl.Tiles[i].ID < sl.Tiles[j].ID
		})
		snap.Layers = append(snap.Layers, sl)
	}
	c.mu.Unlock()

	return json.Marshal(snap)
}

// Restore validates a snapshot and swaps state atomically.
func (c *TileCache) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return ErrInvalidSnapshot
	}

	var snap snapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snap); err != nil {
		return ErrInvalidSnapshot
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return ErrInvalidSnapshot
	}

	if snap.Format != snapshotFormatVersion || snap.Config != c.cfg || !validConfig(snap.Config) {
		return ErrInvalidSnapshot
	}
	if snap.NextID == 0 {
		return ErrInvalidSnapshot
	}
	if len(snap.Layers) > snap.Config.MaxLayers {
		return ErrInvalidSnapshot
	}

	newLayers := make(map[string]*layerState, len(snap.Layers))
	newTiles := make(map[uint64]*tileState)
	var maxID uint64
	var totalTiles int
	var totalBytes int64

	for _, sl := range snap.Layers {
		if strings.TrimSpace(sl.Name) == "" || sl.Budget <= 0 {
			return ErrInvalidSnapshot
		}
		if _, exists := newLayers[sl.Name]; exists {
			return ErrInvalidSnapshot
		}
		if sl.Used < 0 || sl.Used > sl.Budget || sl.ActiveTiles < 0 || sl.ActiveTiles != len(sl.Tiles) {
			return ErrInvalidSnapshot
		}
		if sl.Occluded {
			if strings.TrimSpace(sl.OccludedBy) == "" || sl.OccludedBy == sl.Name || sl.OccludedAt > sl.Version {
				return ErrInvalidSnapshot
			}
			if len(sl.Tiles) != 0 || sl.Used != 0 {
				return ErrInvalidSnapshot
			}
		} else if sl.OccludedBy != "" || sl.OccludedAt != 0 {
			return ErrInvalidSnapshot
		}

		l := &layerState{
			name:       sl.Name,
			budget:     sl.Budget,
			version:    sl.Version,
			occluded:   sl.Occluded,
			occludedBy: sl.OccludedBy,
			occludedAt: sl.OccludedAt,
			tiles:      make(map[tileKey]*tileState, len(sl.Tiles)),
		}
		newLayers[sl.Name] = l

		var used int64
		for _, st := range sl.Tiles {
			if st.ID == 0 {
				return ErrInvalidSnapshot
			}
			if st.ID > maxID {
				maxID = st.ID
			}
			if _, exists := newTiles[st.ID]; exists {
				return ErrInvalidSnapshot
			}
			key := tileKey{x: st.X, y: st.Y}
			if st.X < 0 || st.Y < 0 || st.Bytes <= 0 || st.Bytes > snap.Config.MaxTileBytes {
				return ErrInvalidSnapshot
			}
			if _, exists := l.tiles[key]; exists {
				return ErrInvalidSnapshot
			}
			if !st.Active || st.Version != sl.Version {
				return ErrInvalidSnapshot
			}
			if st.Bytes > sl.Budget-used {
				return ErrInvalidSnapshot
			}
			if totalTiles >= snap.Config.MaxTiles {
				return ErrInvalidSnapshot
			}
			if totalBytes > snap.Config.MaxBytes-st.Bytes {
				return ErrInvalidSnapshot
			}
			used += st.Bytes
			totalBytes += st.Bytes
			t := &tileState{
				id:        st.ID,
				layer:     sl.Name,
				x:         st.X,
				y:         st.Y,
				version:   st.Version,
				bytes:     st.Bytes,
				lastUsed:  st.LastUsed,
				active:    true,
				pinned:    st.Pinned,
				owner:     l,
				heapIndex: -1,
			}
			l.tiles[key] = t
			newTiles[t.id] = t
			totalTiles++
		}
		l.used = used
		if used != sl.Used {
			return ErrInvalidSnapshot
		}
	}

	if snap.NextID <= maxID {
		return ErrInvalidSnapshot
	}
	if totalTiles > snap.Config.MaxTiles {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshotStats(snap, newLayers, totalTiles, totalBytes); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshotOcclusions(newLayers); err != nil {
		return ErrInvalidSnapshot
	}

	newEvict := make(evictHeap, 0, totalTiles)
	for _, t := range newTiles {
		if t.active && !t.pinned {
			newEvict = append(newEvict, t)
		}
	}
	for i, t := range newEvict {
		t.heapIndex = i
	}
	heap.Init(&newEvict)

	c.mu.Lock()
	c.layers = newLayers
	c.tiles = newTiles
	c.evict = newEvict
	c.nextID = snap.NextID
	c.stats = snap.Stats
	c.mu.Unlock()
	return nil
}

func validateSnapshotStats(snap snapshot, layers map[string]*layerState, totalTiles int, totalBytes int64) error {
	s := snap.Stats
	if s.Layers < 0 || s.Layers != len(layers) ||
		s.ActiveTiles < 0 || s.ActiveTiles != totalTiles ||
		s.BytesUsed < 0 || s.BytesUsed != totalBytes ||
		s.BytesUsed > snap.Config.MaxBytes ||
		s.ActiveTiles > snap.Config.MaxTiles {
		return ErrInvalidSnapshot
	}
	if s.Stored < uint64(s.ActiveTiles) {
		return ErrInvalidSnapshot
	}
	remaining := s.Stored - uint64(s.ActiveTiles)
	if s.Released > remaining {
		return ErrInvalidSnapshot
	}
	remaining -= s.Released
	if s.Evicted > remaining {
		return ErrInvalidSnapshot
	}
	remaining -= s.Evicted
	if s.Invalidated != remaining {
		return ErrInvalidSnapshot
	}

	var activeOcclusions uint64
	for _, l := range layers {
		if l.occluded {
			activeOcclusions++
		}
	}
	if s.Occlusions < activeOcclusions {
		return ErrInvalidSnapshot
	}
	return nil
}

func validateSnapshotOcclusions(layers map[string]*layerState) error {
	for _, l := range layers {
		if !l.occluded {
			continue
		}
		seen := make(map[string]struct{})
		for cur := l; cur != nil && cur.occluded; {
			if _, exists := seen[cur.name]; exists {
				return ErrInvalidSnapshot
			}
			seen[cur.name] = struct{}{}
			next, ok := layers[cur.occludedBy]
			if !ok || next == nil || next.name == cur.name {
				return ErrInvalidSnapshot
			}
			cur = next
		}
	}
	return nil
}

const maxJSONScanDepth = 64

var errMalformedJSON = errors.New("malformed JSON")

type jsonScanner struct {
	data      []byte
	pos       int
	objDepth  int
	seenSlots []map[string]struct{}
}

func rejectDuplicateJSONKeys(data []byte) error {
	s := jsonScanner{data: data}
	if err := s.value(0); err != nil {
		return err
	}
	s.skipSpace()
	if s.pos != len(s.data) {
		return errMalformedJSON
	}
	return nil
}

func (s *jsonScanner) value(depth int) error {
	if depth > maxJSONScanDepth {
		return errMalformedJSON
	}
	s.skipSpace()
	if s.pos >= len(s.data) {
		return errMalformedJSON
	}
	switch c := s.data[s.pos]; {
	case c == '{':
		return s.object(depth)
	case c == '[':
		return s.array(depth)
	case c == '"':
		return s.str()
	case c == 't':
		return s.literal("true")
	case c == 'f':
		return s.literal("false")
	case c == 'n':
		return s.literal("null")
	case c == '-' || (c >= '0' && c <= '9'):
		return s.number()
	default:
		return errMalformedJSON
	}
}

func (s *jsonScanner) object(depth int) error {
	if s.objDepth >= len(s.seenSlots) {
		s.seenSlots = append(s.seenSlots, make(map[string]struct{}))
	}
	seen := s.seenSlots[s.objDepth]
	clear(seen)
	s.objDepth++
	defer func() { s.objDepth-- }()

	s.pos++
	s.skipSpace()
	if s.pos < len(s.data) && s.data[s.pos] == '}' {
		s.pos++
		return nil
	}
	for {
		s.skipSpace()
		if s.pos >= len(s.data) || s.data[s.pos] != '"' {
			return errMalformedJSON
		}
		key, err := s.key()
		if err != nil {
			return err
		}
		if _, exists := seen[key]; exists {
			return errors.New("duplicate object key")
		}
		seen[key] = struct{}{}
		s.skipSpace()
		if s.pos >= len(s.data) || s.data[s.pos] != ':' {
			return errMalformedJSON
		}
		s.pos++
		if err := s.value(depth + 1); err != nil {
			return err
		}
		s.skipSpace()
		if s.pos >= len(s.data) {
			return errMalformedJSON
		}
		switch s.data[s.pos] {
		case ',':
			s.pos++
		case '}':
			s.pos++
			return nil
		default:
			return errMalformedJSON
		}
	}
}

func (s *jsonScanner) array(depth int) error {
	s.pos++
	s.skipSpace()
	if s.pos < len(s.data) && s.data[s.pos] == ']' {
		s.pos++
		return nil
	}
	for {
		if err := s.value(depth + 1); err != nil {
			return err
		}
		s.skipSpace()
		if s.pos >= len(s.data) {
			return errMalformedJSON
		}
		switch s.data[s.pos] {
		case ',':
			s.pos++
		case ']':
			s.pos++
			return nil
		default:
			return errMalformedJSON
		}
	}
}

func (s *jsonScanner) key() (string, error) {
	start := s.pos
	if err := s.str(); err != nil {
		return "", err
	}
	raw := s.data[start:s.pos]
	if !bytes.ContainsRune(raw, '\\') {
		return string(raw[1 : len(raw)-1]), nil
	}
	var key string
	if err := json.Unmarshal(raw, &key); err != nil {
		return "", errMalformedJSON
	}
	return key, nil
}

func (s *jsonScanner) str() error {
	s.pos++
	for s.pos < len(s.data) {
		c := s.data[s.pos]
		switch {
		case c == '"':
			s.pos++
			return nil
		case c == '\\':
			s.pos++
			if s.pos >= len(s.data) {
				return errMalformedJSON
			}
			switch s.data[s.pos] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				s.pos++
			case 'u':
				if s.pos+4 >= len(s.data) ||
					!isHex(s.data[s.pos+1]) || !isHex(s.data[s.pos+2]) ||
					!isHex(s.data[s.pos+3]) || !isHex(s.data[s.pos+4]) {
					return errMalformedJSON
				}
				s.pos += 5
			default:
				return errMalformedJSON
			}
		case c < 0x20:
			return errMalformedJSON
		default:
			s.pos++
		}
	}
	return errMalformedJSON
}

func (s *jsonScanner) literal(lit string) error {
	if s.pos+len(lit) > len(s.data) || string(s.data[s.pos:s.pos+len(lit)]) != lit {
		return errMalformedJSON
	}
	s.pos += len(lit)
	return nil
}

func (s *jsonScanner) number() error {
	start := s.pos
	if s.data[s.pos] == '-' {
		s.pos++
	}
	if s.pos >= len(s.data) {
		return errMalformedJSON
	}
	if s.data[s.pos] == '0' {
		s.pos++
	} else if s.data[s.pos] >= '1' && s.data[s.pos] <= '9' {
		for s.pos < len(s.data) && s.data[s.pos] >= '0' && s.data[s.pos] <= '9' {
			s.pos++
		}
	} else {
		return errMalformedJSON
	}
	if s.pos < len(s.data) && s.data[s.pos] == '.' {
		s.pos++
		digits := 0
		for s.pos < len(s.data) && s.data[s.pos] >= '0' && s.data[s.pos] <= '9' {
			s.pos++
			digits++
		}
		if digits == 0 {
			return errMalformedJSON
		}
	}
	if s.pos < len(s.data) && (s.data[s.pos] == 'e' || s.data[s.pos] == 'E') {
		s.pos++
		if s.pos < len(s.data) && (s.data[s.pos] == '+' || s.data[s.pos] == '-') {
			s.pos++
		}
		digits := 0
		for s.pos < len(s.data) && s.data[s.pos] >= '0' && s.data[s.pos] <= '9' {
			s.pos++
			digits++
		}
		if digits == 0 {
			return errMalformedJSON
		}
	}
	if s.pos == start {
		return errMalformedJSON
	}
	return nil
}

func (s *jsonScanner) skipSpace() {
	for s.pos < len(s.data) {
		switch s.data[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		default:
			return
		}
	}
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// Stats returns the current counters.
func (c *TileCache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// LayerInfo returns one layer's state.
func (c *TileCache) LayerInfo(name string) (LayerInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	l, ok := c.layers[name]
	if !ok {
		return LayerInfo{}, ErrLayerUnknown
	}
	return LayerInfo{
		Name:        l.name,
		Budget:      l.budget,
		Used:        l.used,
		Version:     l.version,
		ActiveTiles: len(l.tiles),
		Occluded:    l.occluded,
		OccludedBy:  l.occludedBy,
	}, nil
}

// TileInfo returns one tile's state.
func (c *TileCache) TileInfo(id uint64) (TileInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.tiles[id]
	if !ok {
		return TileInfo{}, ErrTileUnknown
	}
	return TileInfo{
		ID:       t.id,
		Layer:    t.layer,
		X:        t.x,
		Y:        t.y,
		Version:  t.version,
		Bytes:    t.bytes,
		LastUsed: t.lastUsed,
		Active:   t.active,
		Pinned:   t.pinned,
	}, nil
}
