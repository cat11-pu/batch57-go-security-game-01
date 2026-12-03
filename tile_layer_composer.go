package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrLayerOutOfRange reports a layer number outside the layer stack held
	// by the composer.
	ErrLayerOutOfRange = errors.New("layer out of range")
	// ErrOutOfBounds reports a coordinate outside the map or a rectangle that
	// is not a valid half-open range.
	ErrOutOfBounds = errors.New("coordinate out of bounds")
	// ErrInvalidCell reports a tile variant outside the accepted range.
	ErrInvalidCell = errors.New("invalid tile cell")
	// ErrLayerOrderConflict reports a layer move that cannot change the order:
	// the source and the target name the same layer or either layer number is
	// outside the stack.
	ErrLayerOrderConflict = errors.New("layer order conflict")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid composer snapshot")
)

// Map dimensions in cells. A coordinate is valid when it falls inside the
// half-open ranges [0, MapWidth) and [0, MapHeight).
const (
	MapWidth  = 32
	MapHeight = 32
)

// Tile variant range accepted by SetCell. Variants at or above
// DecorationVariantBase are decoration atlas tiles whose pixels carry
// transparent holes; a cell that uses such a variant can still be marked
// opaque, and the opaque flag alone decides whether the cell covers the
// layers below it.
const (
	MaxVariant            = 63
	DecorationVariantBase = 32
)

// Adjacency mask bits, one per neighbour of a cell, clockwise starting at the
// north neighbour. A bit is set when the neighbour holds a tile in the same
// layer.
const (
	MaskNorth     uint8 = 1 << 0
	MaskNorthEast uint8 = 1 << 1
	MaskEast      uint8 = 1 << 2
	MaskSouthEast uint8 = 1 << 3
	MaskSouth     uint8 = 1 << 4
	MaskSouthWest uint8 = 1 << 5
	MaskWest      uint8 = 1 << 6
	MaskNorthWest uint8 = 1 << 7
)

// ComposedTile is the tile finally shown at one map coordinate. Layer is the
// number of the layer that owns the shown tile and Variant its tile variant.
// An empty coordinate reports Empty true with Layer -1 and Variant 0.
type ComposedTile struct {
	Layer   int
	Variant int
	Empty   bool
}

// ComposerStats summarizes the state and the counters of one composer.
type ComposerStats struct {
	Layers          int
	Cells           int
	MaskQueries     int64
	ComposeQueries  int64
	RecomputedCells int64
	LayerMoves      int64
}

// TileLayerComposer stacks map layers, keeps one adjacency mask per layer,
// composes the tile shown at each coordinate and exports rectangles of
// composed tiles.
type TileLayerComposer struct {
	layerCount int
}

// NewTileLayerComposer creates a composer with layerCount layers. Layers are
// numbered from 0 and are stacked in ascending order: layer 0 starts at the
// bottom of the stack.
func NewTileLayerComposer(layerCount int) (*TileLayerComposer, error) {
	return &TileLayerComposer{layerCount: layerCount}, nil
}

// SetCell writes one tile into a layer. The opaque flag decides whether the
// cell covers the layers below it.
func (c *TileLayerComposer) SetCell(layer, x, y, variant int, opaque bool) error {
	return errNotImplemented
}

// ClearCell removes the tile of one layer at one coordinate.
func (c *TileLayerComposer) ClearCell(layer, x, y int) error {
	return errNotImplemented
}

// LayerMask returns the adjacency mask of one coordinate inside one layer.
// Only neighbours that belong to that same layer take part in the mask.
func (c *TileLayerComposer) LayerMask(layer, x, y int) (uint8, error) {
	return 0, errNotImplemented
}

// ComposeAt returns the tile finally shown at one coordinate.
func (c *TileLayerComposer) ComposeAt(x, y int) (ComposedTile, error) {
	return ComposedTile{}, errNotImplemented
}

// ComposeRect exports the composed tiles of the half-open rectangle
// [x0, x1) x [y0, y1), one row per y coordinate and one entry per x
// coordinate.
func (c *TileLayerComposer) ComposeRect(x0, y0, x1, y1 int) ([][]ComposedTile, error) {
	return nil, errNotImplemented
}

// MoveLayer moves the layer numbered from to the stacking position currently
// held by the layer numbered to.
func (c *TileLayerComposer) MoveLayer(from, to int) error {
	return errNotImplemented
}

// RecomputeRect recomposes the half-open rectangle [x0, x1) x [y0, y1) and
// reports how many cells were recomputed.
func (c *TileLayerComposer) RecomputeRect(x0, y0, x1, y1 int) (int, error) {
	return 0, errNotImplemented
}

// Visible reports whether the layer holds a tile at the coordinate. A tile
// that is covered by an opaque tile above it is still held by its layer;
// out-of-range layers and coordinates report false.
func (c *TileLayerComposer) Visible(layer, x, y int) bool {
	return false
}

// Snapshot serializes the layer order and the tile variant and opaque flag of
// every cell of every layer.
func (c *TileLayerComposer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the composer state with the snapshot content.
func (c *TileLayerComposer) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the layer count, the stored cell count and the counters of
// the composer.
func (c *TileLayerComposer) Stats() ComposerStats {
	return ComposerStats{}
}
