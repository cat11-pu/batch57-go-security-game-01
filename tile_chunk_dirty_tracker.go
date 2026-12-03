package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
}

// NewTileChunkDirtyTracker creates a tracker for chunks of the given size.
func NewTileChunkDirtyTracker(chunkW, chunkH int) (*TileChunkDirtyTracker, error) {
	return nil, errNotImplemented
}

// SetMapSize fixes the map rectangle the tracker works on and resets all
// markers, generations and counters.
func (t *TileChunkDirtyTracker) SetMapSize(width, height int) error {
	return errNotImplemented
}

// MarkCell marks the chunk of one cell and the chunks of its in-bounds
// neighbouring cells dirty.
func (t *TileChunkDirtyTracker) MarkCell(x, y int) error {
	return errNotImplemented
}

// MarkRect marks every chunk a rectangle of cells touches and the chunks of
// the cells immediately around that rectangle dirty.
func (t *TileChunkDirtyTracker) MarkRect(x0, y0, x1, y1 int) error {
	return errNotImplemented
}

// DrainFrame settles the dirty markers collected since the last drain and
// reports every dirty chunk once in stable row-major order.
func (t *TileChunkDirtyTracker) DrainFrame() ([]ChunkID, error) {
	return nil, errNotImplemented
}

// NextDirty reports the smallest dirty chunk in row-major order.
func (t *TileChunkDirtyTracker) NextDirty() (ChunkID, bool) {
	return ChunkID{}, false
}

// BeginRebuild moves one dirty chunk into rebuild state and returns its new
// generation.
func (t *TileChunkDirtyTracker) BeginRebuild(id ChunkID) (int, error) {
	return 0, errNotImplemented
}

// FinishRebuild records the result of one rebuild generation and returns the
// chunk to the clean state.
func (t *TileChunkDirtyTracker) FinishRebuild(id ChunkID, gen int) error {
	return errNotImplemented
}

// CancelRebuild returns a rebuilding chunk to the dirty state while keeping
// its current generation.
func (t *TileChunkDirtyTracker) CancelRebuild(id ChunkID) error {
	return errNotImplemented
}

// Generation reports the current generation of one chunk.
func (t *TileChunkDirtyTracker) Generation(id ChunkID) (int, error) {
	return 0, errNotImplemented
}

// Snapshot saves the map size, chunk size, dirty set, rebuilding chunks with
// their generations and the frame number.
func (t *TileChunkDirtyTracker) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the tracker state with snapshot content.
func (t *TileChunkDirtyTracker) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the chunk grid, dirty markers, rebuilds and stale results.
func (t *TileChunkDirtyTracker) Stats() Stats {
	return Stats{}
}
