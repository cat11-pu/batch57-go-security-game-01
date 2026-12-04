package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	// ErrOutOfBounds reports a cell coordinate outside the editable map.
	ErrOutOfBounds = errors.New("coordinate or chunk size outside the accepted range")
	// ErrInvalidTerrain reports a terrain value outside the accepted range.
	ErrInvalidTerrain = errors.New("terrain value outside the accepted range")
	// ErrInvalidRuleVersion reports a rule table version outside the accepted
	// range.
	ErrInvalidRuleVersion = errors.New("rule table version outside the accepted range")
	// ErrRuleVersionUnset reports an operation that needs a rule table version
	// while none has been set on the map.
	ErrRuleVersionUnset = errors.New("rule table version is not set")
	// ErrInvalidMode reports a restore mode other than the full and
	// incremental modes.
	ErrInvalidMode = errors.New("restore mode is neither full nor incremental")
	// ErrRuleVersionMismatch reports a snapshot whose rule table version does
	// not match the version the map currently uses.
	ErrRuleVersionMismatch = errors.New("snapshot rule table version does not match the current version")
	// ErrSnapshotCorrupt reports snapshot content that is incomplete or cannot
	// be read back.
	ErrSnapshotCorrupt = errors.New("snapshot content is incomplete")
	// ErrInvalidSnapshot reports snapshot content that contradicts itself.
	ErrInvalidSnapshot = errors.New("snapshot content contradicts itself")
	// ErrRebuildFailed reports a rebuild that could not resolve every cell.
	ErrRebuildFailed = errors.New("tile rebuild failed")
	// ErrChunkGridFull reports that the map cannot hold another chunk.
	ErrChunkGridFull = errors.New("chunk grid is full")
)

// Restore modes accepted by Restore.
const (
	// ModeFull rebuilds every chunk of the restored map.
	ModeFull = "full"
	// ModeIncremental rebuilds only the dirty chunks of the restored map.
	ModeIncremental = "incremental"
)

// Construction limits. Chunk width and height are positive and at most
// MaxChunkSide. Map coordinates are non-negative and below MaxMapExtent. A
// map holds at most MaxChunks chunks. Terrain values lie in
// [0, MaxTerrain] and rule table versions in [1, MaxRuleVersion]; a version
// covers every terrain value at or below it.
const (
	MaxChunkSide   = 64
	MaxChunks      = 256
	MaxMapExtent   = 1024
	MaxTerrain     = 9
	MaxRuleVersion = 9
)

// ChunkID names one chunk by its row (Y) and column (X) on the chunk grid.
// Chunk rows and columns are counted from zero.
type ChunkID struct {
	Y int
	X int
}

// Snapshot is the saved state of a map. Cells holds the per-cell terrain of
// every chunk as a dense row-major slice of ChunkW*ChunkH values. Resolved
// holds the composed tiles of every chunk in the same layout. Dirty marks the
// chunks whose composed tiles must be recomputed. Generations records the
// generation of every chunk. RuleVersion is the rule table version the
// terrain was painted under.
type Snapshot struct {
	ChunkW      int
	ChunkH      int
	RuleVersion int
	Cells       map[ChunkID][]int
	Resolved    map[ChunkID][]int
	Dirty       map[ChunkID]bool
	Generations map[ChunkID]int64
}

// RebuildStats summarizes the last rebuild pass. CoveredChunks counts the
// chunks the pass covered and RecomputedCells counts the cells it recomputed.
type RebuildStats struct {
	CoveredChunks   int
	RecomputedCells int
}

// TileMapSnapshotRebuild keeps the terrain cells of a tiled level, the rule
// table version used to stitch them, the dirty markers and generations of its
// chunks, and the composed tile of every cell. It captures and restores map
// snapshots and rebuilds the composed tiles either for the whole map or only
// for the dirty chunks.
type TileMapSnapshotRebuild struct {
	mu sync.RWMutex

	chunkW int
	chunkH int

	ruleVersion int

	chunks      map[ChunkID][]int
	resolved    map[ChunkID][]int
	dirty       map[ChunkID]struct{}
	generations map[ChunkID]int64

	stats RebuildStats
}

// NewTileMapSnapshotRebuild creates a map whose chunks are chunkW cells wide
// and chunkH cells high. A non-positive or oversized chunk size makes the
// constructor return nil.
func NewTileMapSnapshotRebuild(chunkW, chunkH int) *TileMapSnapshotRebuild {
	if chunkW <= 0 || chunkH <= 0 || chunkW > MaxChunkSide || chunkH > MaxChunkSide {
		return nil
	}
	return &TileMapSnapshotRebuild{
		chunkW:      chunkW,
		chunkH:      chunkH,
		chunks:      make(map[ChunkID][]int),
		resolved:    make(map[ChunkID][]int),
		dirty:       make(map[ChunkID]struct{}),
		generations: make(map[ChunkID]int64),
	}
}

// SetCell paints one cell with a terrain value. Painting a cell marks the
// chunk of the cell and the chunks of its surrounding cells dirty.
func (t *TileMapSnapshotRebuild) SetCell(x, y, terrain int) error {
	if !cellInBounds(x, y) {
		return ErrOutOfBounds
	}
	if terrain < 0 || terrain > MaxTerrain {
		return ErrInvalidTerrain
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	id := chunkForCell(x, y, t.chunkW, t.chunkH)
	cells, ok := t.chunks[id]
	if !ok {
		if len(t.chunks) >= MaxChunks {
			return ErrChunkGridFull
		}
		cells = make([]int, t.chunkW*t.chunkH)
		t.chunks[id] = cells
		t.resolved[id] = make([]int, t.chunkW*t.chunkH)
		t.generations[id] = 0
	}

	idx := (y%t.chunkH)*t.chunkW + x%t.chunkW
	cells[idx] = terrain
	t.resolved[id][idx] = terrain

	affected := t.affectedChunksLocked(x, y)
	for chunkID := range affected {
		t.dirty[chunkID] = struct{}{}
		t.generations[chunkID]++
	}
	return nil
}

// SetRuleVersion selects the rule table version used for stitching. The
// version must be positive.
func (t *TileMapSnapshotRebuild) SetRuleVersion(v int) error {
	if v <= 0 || v > MaxRuleVersion {
		return ErrInvalidRuleVersion
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ruleVersion = v
	return nil
}

// Snapshot captures the terrain cells, the rule table version, the dirty
// markers and the chunk generations of the map.
func (t *TileMapSnapshotRebuild) Snapshot() (Snapshot, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	if t.ruleVersion <= 0 {
		return Snapshot{}, ErrRuleVersionUnset
	}

	snap := Snapshot{
		ChunkW:      t.chunkW,
		ChunkH:      t.chunkH,
		RuleVersion: t.ruleVersion,
		Cells:       make(map[ChunkID][]int, len(t.chunks)),
		Resolved:    make(map[ChunkID][]int, len(t.chunks)),
		Dirty:       make(map[ChunkID]bool, len(t.dirty)),
		Generations: make(map[ChunkID]int64, len(t.chunks)),
	}
	for id, cells := range t.chunks {
		snap.Cells[id] = append([]int(nil), cells...)
		snap.Resolved[id] = append([]int(nil), t.resolved[id]...)
		snap.Generations[id] = t.generations[id]
		if _, dirty := t.dirty[id]; dirty {
			snap.Dirty[id] = true
		}
	}
	return snap, nil
}

// Restore replaces the map with snapshot content and rebuilds the composed
// tiles in the requested mode.
func (t *TileMapSnapshotRebuild) Restore(s Snapshot, mode string) error {
	if mode != ModeFull && mode != ModeIncremental {
		return ErrInvalidMode
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if err := validateSnapshot(s, t.chunkW, t.chunkH); err != nil {
		return err
	}
	if s.RuleVersion != t.ruleVersion {
		return ErrRuleVersionMismatch
	}

	chunks := cloneChunkMap(s.Cells)
	resolved := cloneChunkMap(s.Resolved)
	dirty := make(map[ChunkID]struct{}, len(s.Dirty))
	generations := make(map[ChunkID]int64, len(s.Generations))
	for id, isDirty := range s.Dirty {
		if isDirty {
			dirty[id] = struct{}{}
		}
	}
	for id, generation := range s.Generations {
		generations[id] = generation
	}

	var ids []ChunkID
	if mode == ModeFull {
		ids = orderedChunkIDs(chunks)
	} else {
		ids = orderedChunkIDs(dirty)
	}

	stats, err := rebuildChunks(chunks, resolved, ids, t.chunkW, t.chunkH, s.RuleVersion)
	if err != nil {
		return ErrRebuildFailed
	}
	for _, id := range ids {
		delete(dirty, id)
	}

	t.chunks = chunks
	t.resolved = resolved
	t.dirty = dirty
	t.generations = generations
	t.stats = stats
	return nil
}

// RebuildAll recomputes the composed tiles of every chunk and clears every
// dirty marker.
func (t *TileMapSnapshotRebuild) RebuildAll() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	ids := orderedChunkIDs(t.chunks)
	resolved := cloneChunkMap(t.resolved)
	stats, err := rebuildChunks(t.chunks, resolved, ids, t.chunkW, t.chunkH, t.ruleVersion)
	if err != nil {
		return ErrRebuildFailed
	}

	t.resolved = resolved
	t.dirty = make(map[ChunkID]struct{})
	t.stats = stats
	return nil
}

// RebuildDirty recomputes the composed tiles of the dirty chunks and clears
// their dirty markers.
func (t *TileMapSnapshotRebuild) RebuildDirty() error {
	t.mu.Lock()
	defer t.mu.Unlock()

	ids := orderedChunkIDs(t.dirty)
	resolved := cloneChunkMap(t.resolved)
	stats, err := rebuildChunks(t.chunks, resolved, ids, t.chunkW, t.chunkH, t.ruleVersion)
	if err != nil {
		return ErrRebuildFailed
	}
	for _, id := range ids {
		delete(t.dirty, id)
	}

	t.resolved = resolved
	t.stats = stats
	return nil
}

// CellAt reports the composed tile of one cell. A cell that has not been
// recomposed since it was painted reports its terrain value.
func (t *TileMapSnapshotRebuild) CellAt(x, y int) (int, error) {
	if !cellInBounds(x, y) {
		return 0, ErrOutOfBounds
	}

	t.mu.RLock()
	defer t.mu.RUnlock()

	id := chunkForCell(x, y, t.chunkW, t.chunkH)
	resolved, ok := t.resolved[id]
	if !ok {
		return 0, nil
	}
	idx := (y%t.chunkH)*t.chunkW + x%t.chunkW
	return resolved[idx], nil
}

// DirtyChunks reports the dirty chunks in ascending row-then-column order.
func (t *TileMapSnapshotRebuild) DirtyChunks() []ChunkID {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return orderedChunkIDs(t.dirty)
}

// Verify checks snapshot content without changing the map.
func (t *TileMapSnapshotRebuild) Verify(s Snapshot) error {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return validateSnapshot(s, t.chunkW, t.chunkH)
}

// Stats reports the coverage of the last rebuild pass.
func (t *TileMapSnapshotRebuild) Stats() RebuildStats {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.stats
}

func cellInBounds(x, y int) bool {
	return x >= 0 && y >= 0 && x < MaxMapExtent && y < MaxMapExtent
}

func chunkForCell(x, y, chunkW, chunkH int) ChunkID {
	return ChunkID{Y: y / chunkH, X: x / chunkW}
}

func localCellIndex(x, y, chunkW, chunkH int) int {
	return (y%chunkH)*chunkW + x%chunkW
}

func chunkIDInGrid(id ChunkID, chunkW, chunkH int) bool {
	if id.X < 0 || id.Y < 0 {
		return false
	}
	return id.X <= (MaxMapExtent-1)/chunkW && id.Y <= (MaxMapExtent-1)/chunkH
}

func cellValue(chunks map[ChunkID][]int, chunkW, chunkH, x, y int) int {
	if !cellInBounds(x, y) {
		return 0
	}
	id := chunkForCell(x, y, chunkW, chunkH)
	cells, ok := chunks[id]
	if !ok {
		return 0
	}
	return cells[localCellIndex(x, y, chunkW, chunkH)]
}

func composedTile(chunks map[ChunkID][]int, chunkW, chunkH, x, y, ruleVersion int) (int, error) {
	terrain := cellValue(chunks, chunkW, chunkH, x, y)
	if terrain == 0 {
		return 0, nil
	}
	if terrain > ruleVersion {
		return 0, ErrRebuildFailed
	}

	var mask int
	directions := [...]struct {
		dx, dy int
		bit    int
	}{
		{0, -1, 1 << 0},
		{1, -1, 1 << 1},
		{1, 0, 1 << 2},
		{1, 1, 1 << 3},
		{0, 1, 1 << 4},
		{-1, 1, 1 << 5},
		{-1, 0, 1 << 6},
		{-1, -1, 1 << 7},
	}
	for _, direction := range directions {
		if cellValue(chunks, chunkW, chunkH, x+direction.dx, y+direction.dy) == terrain {
			mask |= direction.bit
		}
	}
	return terrain<<4 | mask, nil
}

func rebuildChunks(chunks, resolved map[ChunkID][]int, ids []ChunkID, chunkW, chunkH, ruleVersion int) (RebuildStats, error) {
	stats := RebuildStats{}
	for _, id := range ids {
		cells, ok := chunks[id]
		if !ok {
			continue
		}

		tiles := make([]int, len(cells))
		baseX := id.X * chunkW
		baseY := id.Y * chunkH
		for localY := 0; localY < chunkH; localY++ {
			for localX := 0; localX < chunkW; localX++ {
				tile, err := composedTile(chunks, chunkW, chunkH, baseX+localX, baseY+localY, ruleVersion)
				if err != nil {
					return RebuildStats{}, err
				}
				tiles[localY*chunkW+localX] = tile
			}
		}
		resolved[id] = tiles
		stats.CoveredChunks++
		stats.RecomputedCells += len(cells)
	}
	return stats, nil
}

func cloneChunkMap(source map[ChunkID][]int) map[ChunkID][]int {
	out := make(map[ChunkID][]int, len(source))
	for id, values := range source {
		out[id] = append([]int(nil), values...)
	}
	return out
}

func orderedChunkIDs[T any](source map[ChunkID]T) []ChunkID {
	ids := make([]ChunkID, 0, len(source))
	for id := range source {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if ids[i].Y != ids[j].Y {
			return ids[i].Y < ids[j].Y
		}
		return ids[i].X < ids[j].X
	})
	return ids
}

func validateSnapshot(s Snapshot, chunkW, chunkH int) error {
	if s.ChunkW != chunkW || s.ChunkH != chunkH {
		return ErrSnapshotCorrupt
	}
	if s.RuleVersion <= 0 || s.RuleVersion > MaxRuleVersion {
		return ErrSnapshotCorrupt
	}
	if len(s.Cells) > MaxChunks {
		return ErrSnapshotCorrupt
	}

	cellCount := chunkW * chunkH
	for id, cells := range s.Cells {
		if !chunkIDInGrid(id, chunkW, chunkH) {
			return ErrSnapshotCorrupt
		}
		if len(cells) != cellCount {
			return ErrSnapshotCorrupt
		}
		for _, terrain := range cells {
			if terrain < 0 || terrain > MaxTerrain {
				return ErrSnapshotCorrupt
			}
		}

		resolved, ok := s.Resolved[id]
		if !ok || len(resolved) != cellCount {
			return ErrSnapshotCorrupt
		}
		for _, tile := range resolved {
			if tile < 0 {
				return ErrSnapshotCorrupt
			}
		}
		generation, ok := s.Generations[id]
		if !ok {
			return ErrSnapshotCorrupt
		}
		if generation < 0 {
			return ErrSnapshotCorrupt
		}
	}

	for id := range s.Resolved {
		if _, ok := s.Cells[id]; !ok {
			return ErrInvalidSnapshot
		}
	}
	for id := range s.Generations {
		if _, ok := s.Cells[id]; !ok {
			return ErrInvalidSnapshot
		}
	}
	for id := range s.Dirty {
		if _, ok := s.Cells[id]; !ok {
			return ErrInvalidSnapshot
		}
	}

	for id := range s.Cells {
		if s.Dirty[id] {
			continue
		}
		resolved := s.Resolved[id]
		baseX := id.X * chunkW
		baseY := id.Y * chunkH
		for localY := 0; localY < chunkH; localY++ {
			for localX := 0; localX < chunkW; localX++ {
				tile, err := composedTile(s.Cells, chunkW, chunkH, baseX+localX, baseY+localY, s.RuleVersion)
				if err != nil {
					return ErrInvalidSnapshot
				}
				if tile != resolved[localY*chunkW+localX] {
					return ErrInvalidSnapshot
				}
			}
		}
	}
	return nil
}

func (t *TileMapSnapshotRebuild) affectedChunksLocked(x, y int) map[ChunkID]struct{} {
	affected := make(map[ChunkID]struct{})
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			neighborX := x + dx
			neighborY := y + dy
			if !cellInBounds(neighborX, neighborY) {
				continue
			}
			id := chunkForCell(neighborX, neighborY, t.chunkW, t.chunkH)
			if _, ok := t.chunks[id]; ok {
				affected[id] = struct{}{}
			}
		}
	}
	return affected
}
