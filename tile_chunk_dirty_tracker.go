package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	// ErrOutOfBounds reports a cell coordinate outside the map rectangle, a
	// rectangle whose start is greater than its end, or a map size that is not
	// positive.
	ErrOutOfBounds = errors.New("coordinate outside the map")
	// ErrChunkNotFound reports a chunk that is not part of the current grid,
	// is not dirty, or is not rebuilding.
	ErrChunkNotFound = errors.New("chunk not found")
	// ErrStaleGeneration reports a rebuild result from an old or repeated
	// generation.
	ErrStaleGeneration = errors.New("stale chunk generation")
	// ErrRebuildInProgress reports a second rebuild request for a chunk that is
	// already rebuilding.
	ErrRebuildInProgress = errors.New("chunk rebuild already in progress")
	// ErrInvalidChunkSize reports a chunk width or height that is not positive.
	ErrInvalidChunkSize = errors.New("invalid chunk size")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid chunk snapshot")
)

// ChunkID identifies one chunk by its row and column on the chunk grid.
type ChunkID struct {
	Row int
	Col int
}

// ChunkRebuild pairs a chunk with the generation of its running rebuild.
type ChunkRebuild struct {
	ID  ChunkID
	Gen int
}

// ChunkGeneration pairs a chunk with its current generation.
type ChunkGeneration struct {
	ID  ChunkID
	Gen int
}

// Snapshot is the exported view of a tracker saved for a later restore.
type Snapshot struct {
	Width       int
	Height      int
	ChunkW      int
	ChunkH      int
	Dirty       []ChunkID
	Rebuilding  []ChunkRebuild
	Generations []ChunkGeneration
	Frame       int
}

// Stats summarizes the chunk grid and the rebuild work of the tracker.
type Stats struct {
	Chunks           int
	Dirty            int
	Rebuilding       int
	Frames           int
	Rebuilds         int
	StaleGenerations int
}

// TileChunkDirtyTracker merges cell changes into chunk dirty markers and keeps
// the rebuild generations of those chunks.
type TileChunkDirtyTracker struct {
	mu sync.Mutex

	chunkW int
	chunkH int

	width  int
	height int
	rows   int
	cols   int

	// dirty is the set of chunks with pending changes. DrainFrame reports
	// the set without clearing it; BeginRebuild claims a chunk out of it.
	dirty map[ChunkID]struct{}

	// rebuilding maps a chunk to the generation of its active rebuild.
	rebuilding map[ChunkID]int

	// generation records the latest generation assigned to each chunk.
	generation map[ChunkID]int

	frame            int
	rebuilds         int
	staleGenerations int
}

// NewTileChunkDirtyTracker creates a tracker for chunks of the given size.
func NewTileChunkDirtyTracker(chunkW, chunkH int) (*TileChunkDirtyTracker, error) {
	if chunkW <= 0 || chunkH <= 0 {
		return nil, ErrInvalidChunkSize
	}
	return &TileChunkDirtyTracker{
		chunkW:     chunkW,
		chunkH:     chunkH,
		dirty:      make(map[ChunkID]struct{}),
		rebuilding: make(map[ChunkID]int),
		generation: make(map[ChunkID]int),
	}, nil
}

// SetMapSize fixes the map rectangle the tracker works on and resets all
// markers, generations and counters.
func (t *TileChunkDirtyTracker) SetMapSize(width, height int) error {
	if width <= 0 || height <= 0 {
		return ErrOutOfBounds
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	t.width = width
	t.height = height
	t.rows = ceilDiv(height, t.chunkH)
	t.cols = ceilDiv(width, t.chunkW)
	t.dirty = make(map[ChunkID]struct{})
	t.rebuilding = make(map[ChunkID]int)
	t.generation = make(map[ChunkID]int)
	t.frame = 0
	t.rebuilds = 0
	t.staleGenerations = 0
	return nil
}

// MarkCell marks the chunk of one cell and the chunks of its in-bounds
// neighbouring cells dirty.
func (t *TileChunkDirtyTracker) MarkCell(x, y int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.cellInMapLocked(x, y) {
		return ErrOutOfBounds
	}
	t.markCellRangeLocked(x, y, x, y)
	return nil
}

// MarkRect marks every chunk a rectangle of cells touches and the chunks of
// the cells immediately around that rectangle dirty.
func (t *TileChunkDirtyTracker) MarkRect(x0, y0, x1, y1 int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.width <= 0 || t.height <= 0 {
		return ErrOutOfBounds
	}
	if x0 < 0 || y0 < 0 || x1 >= t.width || y1 >= t.height || x0 > x1 || y0 > y1 {
		return ErrOutOfBounds
	}
	t.markCellRangeLocked(x0, y0, x1, y1)
	return nil
}

// DrainFrame settles the dirty markers collected since the last drain and
// reports every dirty chunk once in stable row-major order.
func (t *TileChunkDirtyTracker) DrainFrame() ([]ChunkID, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	chunks := sortedDirtyChunks(t.dirty)
	t.frame++
	return chunks, nil
}

// NextDirty reports the smallest dirty chunk in row-major order.
func (t *TileChunkDirtyTracker) NextDirty() (ChunkID, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	chunks := sortedDirtyChunks(t.dirty)
	if len(chunks) == 0 {
		return ChunkID{}, false
	}
	return chunks[0], true
}

// BeginRebuild moves one dirty chunk into rebuild state and returns its new
// generation.
func (t *TileChunkDirtyTracker) BeginRebuild(id ChunkID) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.chunkInGridLocked(id) {
		return 0, ErrChunkNotFound
	}
	if _, busy := t.rebuilding[id]; busy {
		return 0, ErrRebuildInProgress
	}
	if _, pending := t.dirty[id]; !pending {
		return 0, ErrChunkNotFound
	}

	delete(t.dirty, id)
	gen := t.generation[id] + 1
	t.generation[id] = gen
	t.rebuilding[id] = gen
	t.rebuilds++
	return gen, nil
}

// FinishRebuild records the result of one rebuild generation and returns the
// chunk to the clean state.
func (t *TileChunkDirtyTracker) FinishRebuild(id ChunkID, gen int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	active, running := t.rebuilding[id]
	if !running || gen != active {
		t.staleGenerations++
		return ErrStaleGeneration
	}
	delete(t.rebuilding, id)
	return nil
}

// CancelRebuild returns a rebuilding chunk to the dirty state while keeping
// its current generation.
func (t *TileChunkDirtyTracker) CancelRebuild(id ChunkID) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, running := t.rebuilding[id]; !running {
		return ErrChunkNotFound
	}
	delete(t.rebuilding, id)
	t.dirty[id] = struct{}{}
	return nil
}

// Generation reports the current generation of one chunk.
func (t *TileChunkDirtyTracker) Generation(id ChunkID) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.chunkInGridLocked(id) {
		return 0, ErrChunkNotFound
	}
	return t.generation[id], nil
}

// Snapshot saves the map size, chunk size, dirty set, rebuilding chunks with
// their generations and the frame number.
func (t *TileChunkDirtyTracker) Snapshot() (Snapshot, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snap := Snapshot{
		Width:       t.width,
		Height:      t.height,
		ChunkW:      t.chunkW,
		ChunkH:      t.chunkH,
		Frame:       t.frame,
		Dirty:       sortedDirtyChunks(t.dirty),
		Rebuilding:  make([]ChunkRebuild, 0, len(t.rebuilding)),
		Generations: make([]ChunkGeneration, 0, len(t.generation)),
	}

	rebuildingIDs := make([]ChunkID, 0, len(t.rebuilding))
	for id := range t.rebuilding {
		rebuildingIDs = append(rebuildingIDs, id)
	}
	sortChunkIDs(rebuildingIDs)
	for _, id := range rebuildingIDs {
		snap.Rebuilding = append(snap.Rebuilding, ChunkRebuild{ID: id, Gen: t.rebuilding[id]})
	}

	generationIDs := make([]ChunkID, 0, len(t.generation))
	for id := range t.generation {
		generationIDs = append(generationIDs, id)
	}
	sortChunkIDs(generationIDs)
	for _, id := range generationIDs {
		snap.Generations = append(snap.Generations, ChunkGeneration{ID: id, Gen: t.generation[id]})
	}

	return snap, nil
}

// Restore replaces the tracker state with snapshot content.
func (t *TileChunkDirtyTracker) Restore(snap Snapshot) error {
	dirty, rebuilding, generations, rows, cols, err := decodeSnapshot(snap)
	if err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.width = snap.Width
	t.height = snap.Height
	t.chunkW = snap.ChunkW
	t.chunkH = snap.ChunkH
	t.rows = rows
	t.cols = cols
	t.dirty = dirty
	t.rebuilding = rebuilding
	t.generation = generations
	t.frame = snap.Frame
	t.rebuilds = 0
	t.staleGenerations = 0
	return nil
}

// Stats summarizes the chunk grid, dirty markers, rebuilds and stale results.
func (t *TileChunkDirtyTracker) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Stats{
		Chunks:           t.rows * t.cols,
		Dirty:            len(t.dirty),
		Rebuilding:       len(t.rebuilding),
		Frames:           t.frame,
		Rebuilds:         t.rebuilds,
		StaleGenerations: t.staleGenerations,
	}
}

func (t *TileChunkDirtyTracker) cellInMapLocked(x, y int) bool {
	return t.width > 0 && t.height > 0 && x >= 0 && y >= 0 && x < t.width && y < t.height
}

func (t *TileChunkDirtyTracker) chunkInGridLocked(id ChunkID) bool {
	return id.Row >= 0 && id.Col >= 0 && id.Row < t.rows && id.Col < t.cols
}

// markCellRangeLocked merges every chunk touched by the rectangle expanded by
// one cell on each side into the dirty set. The one-cell halo is exactly the
// set of in-bounds neighbour cells that can cross a chunk boundary, including
// diagonal corner neighbours; coordinates are clipped to the map so the
// smaller edge chunks of a non-divisible map never reference out-of-range
// cells.
func (t *TileChunkDirtyTracker) markCellRangeLocked(x0, y0, x1, y1 int) {
	ex0 := x0 - 1
	if ex0 < 0 {
		ex0 = 0
	}
	ey0 := y0 - 1
	if ey0 < 0 {
		ey0 = 0
	}
	ex1 := x1 + 1
	if ex1 >= t.width {
		ex1 = t.width - 1
	}
	ey1 := y1 + 1
	if ey1 >= t.height {
		ey1 = t.height - 1
	}

	colStart := ex0 / t.chunkW
	colEnd := ex1 / t.chunkW
	rowStart := ey0 / t.chunkH
	rowEnd := ey1 / t.chunkH

	for row := rowStart; row <= rowEnd; row++ {
		for col := colStart; col <= colEnd; col++ {
			t.dirty[ChunkID{Row: row, Col: col}] = struct{}{}
		}
	}
}

func sortedDirtyChunks(dirty map[ChunkID]struct{}) []ChunkID {
	chunks := make([]ChunkID, 0, len(dirty))
	for id := range dirty {
		chunks = append(chunks, id)
	}
	sortChunkIDs(chunks)
	return chunks
}

func sortChunkIDs(chunks []ChunkID) {
	sort.Slice(chunks, func(i, j int) bool {
		if chunks[i].Row != chunks[j].Row {
			return chunks[i].Row < chunks[j].Row
		}
		return chunks[i].Col < chunks[j].Col
	})
}

func ceilDiv(value, divisor int) int {
	return (value + divisor - 1) / divisor
}

// decodeSnapshot validates a snapshot and builds fresh state maps. It returns
// ErrInvalidSnapshot without touching the tracker so a rejected restore is
// atomic.
func decodeSnapshot(snap Snapshot) (map[ChunkID]struct{}, map[ChunkID]int, map[ChunkID]int, int, int, error) {
	if snap.Width <= 0 || snap.Height <= 0 || snap.ChunkW <= 0 || snap.ChunkH <= 0 {
		return nil, nil, nil, 0, 0, ErrInvalidSnapshot
	}

	rows := ceilDiv(snap.Height, snap.ChunkH)
	cols := ceilDiv(snap.Width, snap.ChunkW)
	inGrid := func(id ChunkID) bool {
		return id.Row >= 0 && id.Col >= 0 && id.Row < rows && id.Col < cols
	}

	dirty := make(map[ChunkID]struct{}, len(snap.Dirty))
	for _, id := range snap.Dirty {
		if !inGrid(id) {
			return nil, nil, nil, 0, 0, ErrInvalidSnapshot
		}
		if _, exists := dirty[id]; exists {
			return nil, nil, nil, 0, 0, ErrInvalidSnapshot
		}
		dirty[id] = struct{}{}
	}

	rebuilding := make(map[ChunkID]int, len(snap.Rebuilding))
	for _, item := range snap.Rebuilding {
		if !inGrid(item.ID) || item.Gen <= 0 {
			return nil, nil, nil, 0, 0, ErrInvalidSnapshot
		}
		if _, exists := rebuilding[item.ID]; exists {
			return nil, nil, nil, 0, 0, ErrInvalidSnapshot
		}
		rebuilding[item.ID] = item.Gen
	}

	generations := make(map[ChunkID]int, len(snap.Generations))
	for _, item := range snap.Generations {
		if !inGrid(item.ID) || item.Gen < 0 {
			return nil, nil, nil, 0, 0, ErrInvalidSnapshot
		}
		if _, exists := generations[item.ID]; exists {
			return nil, nil, nil, 0, 0, ErrInvalidSnapshot
		}
		generations[item.ID] = item.Gen
	}

	for id, gen := range rebuilding {
		if current, exists := generations[id]; !exists || current < gen {
			generations[id] = gen
		}
	}

	return dirty, rebuilding, generations, rows, cols, nil
}
