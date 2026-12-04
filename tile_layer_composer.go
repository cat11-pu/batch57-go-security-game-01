package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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

const snapshotVersion = 1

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

type cell struct {
	variant int
	opaque  bool
	filled  bool
}

type layerState struct {
	cells []cell
	masks []uint8
}

// TileLayerComposer stacks map layers, keeps one adjacency mask per layer,
// composes the tile shown at each coordinate and exports rectangles of
// composed tiles. All state is guarded by mu so cell and mask updates are
// observed atomically.
type TileLayerComposer struct {
	mu sync.Mutex

	layerCount int
	layers     []layerState
	order      []int
	cells      int

	maskQueries     int64
	composeQueries  int64
	recomputedCells int64
	layerMoves      int64
}

// NewTileLayerComposer creates a composer with layerCount layers. Layers are
// numbered from 0 and are stacked in ascending order: layer 0 starts at the
// bottom of the stack.
func NewTileLayerComposer(layerCount int) (*TileLayerComposer, error) {
	if layerCount <= 0 {
		return nil, ErrLayerOutOfRange
	}

	c := &TileLayerComposer{
		layerCount: layerCount,
		layers:     make([]layerState, layerCount),
		order:      make([]int, layerCount),
	}
	for i := 0; i < layerCount; i++ {
		c.layers[i].cells = make([]cell, MapWidth*MapHeight)
		c.layers[i].masks = make([]uint8, MapWidth*MapHeight)
		c.order[i] = i
	}
	return c, nil
}

func inBounds(x, y int) bool {
	return x >= 0 && x < MapWidth && y >= 0 && y < MapHeight
}

func validRect(x0, y0, x1, y1 int) bool {
	if x0 < 0 || y0 < 0 || x1 > MapWidth || y1 > MapHeight {
		return false
	}
	return x0 <= x1 && y0 <= y1
}

// SetCell writes one tile into a layer. The opaque flag decides whether the
// cell covers the layers below it.
func (c *TileLayerComposer) SetCell(layer, x, y, variant int, opaque bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if layer < 0 || layer >= c.layerCount {
		return ErrLayerOutOfRange
	}
	if !inBounds(x, y) {
		return ErrOutOfBounds
	}
	if variant < 0 || variant > MaxVariant {
		return ErrInvalidCell
	}

	idx := y*MapWidth + x
	old := c.layers[layer].cells[idx]
	if !old.filled {
		c.cells++
	}
	c.layers[layer].cells[idx] = cell{variant: variant, opaque: opaque, filled: true}
	c.refreshMasksAroundLocked(layer, x, y)
	return nil
}

// ClearCell removes the tile of one layer at one coordinate.
func (c *TileLayerComposer) ClearCell(layer, x, y int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if layer < 0 || layer >= c.layerCount {
		return ErrLayerOutOfRange
	}
	if !inBounds(x, y) {
		return ErrOutOfBounds
	}

	idx := y*MapWidth + x
	if !c.layers[layer].cells[idx].filled {
		return nil
	}
	c.layers[layer].cells[idx] = cell{}
	c.cells--
	c.refreshMasksAroundLocked(layer, x, y)
	return nil
}

// LayerMask returns the adjacency mask of one coordinate inside one layer.
// Only neighbours that belong to that same layer take part in the mask.
func (c *TileLayerComposer) LayerMask(layer, x, y int) (uint8, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if layer < 0 || layer >= c.layerCount {
		return 0, ErrLayerOutOfRange
	}
	if !inBounds(x, y) {
		return 0, ErrOutOfBounds
	}

	c.maskQueries++
	return c.layers[layer].masks[y*MapWidth+x], nil
}

// ComposeAt returns the tile finally shown at one coordinate.
func (c *TileLayerComposer) ComposeAt(x, y int) (ComposedTile, error) {
	if !inBounds(x, y) {
		return ComposedTile{}, ErrOutOfBounds
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.composeQueries++
	return c.composeAtLocked(x, y), nil
}

// ComposeRect exports the composed tiles of the half-open rectangle
// [x0, x1) x [y0, y1), one row per y coordinate and one entry per x
// coordinate.
func (c *TileLayerComposer) ComposeRect(x0, y0, x1, y1 int) ([][]ComposedTile, error) {
	if !validRect(x0, y0, x1, y1) {
		return nil, ErrOutOfBounds
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.composeQueries++

	if x0 == x1 || y0 == y1 {
		return [][]ComposedTile{}, nil
	}

	rows := make([][]ComposedTile, y1-y0)
	for y := y0; y < y1; y++ {
		row := make([]ComposedTile, x1-x0)
		for x := x0; x < x1; x++ {
			row[x-x0] = c.composeAtLocked(x, y)
		}
		rows[y-y0] = row
	}
	return rows, nil
}

// MoveLayer moves the layer numbered from to the stacking position currently
// held by the layer numbered to.
func (c *TileLayerComposer) MoveLayer(from, to int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if from < 0 || from >= c.layerCount || to < 0 || to >= c.layerCount || from == to {
		return ErrLayerOrderConflict
	}

	fromPos, toPos := -1, -1
	for pos, layer := range c.order {
		if layer == from {
			fromPos = pos
		}
		if layer == to {
			toPos = pos
		}
	}
	if fromPos < 0 || toPos < 0 || fromPos == toPos {
		return ErrLayerOrderConflict
	}

	moved := c.order[fromPos]
	displaced := c.order[toPos]

	if fromPos < toPos {
		copy(c.order[fromPos:toPos], c.order[fromPos+1:toPos+1])
	} else {
		copy(c.order[toPos+1:fromPos+1], c.order[toPos:fromPos])
	}
	c.order[toPos] = moved

	c.layerMoves++
	c.recomputedCells += int64(c.overlapAreaLocked(moved, displaced))
	return nil
}

// RecomputeRect recomposes the half-open rectangle [x0, x1) x [y0, y1) and
// reports how many cells were recomputed.
func (c *TileLayerComposer) RecomputeRect(x0, y0, x1, y1 int) (int, error) {
	if !validRect(x0, y0, x1, y1) {
		return 0, ErrOutOfBounds
	}

	count := (x1 - x0) * (y1 - y0)
	if count == 0 {
		return 0, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.recomputedCells += int64(count)
	return count, nil
}

// Visible reports whether the layer holds a tile at the coordinate. A tile
// that is covered by an opaque tile above it is still held by its layer;
// out-of-range layers and coordinates report false.
func (c *TileLayerComposer) Visible(layer, x, y int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	if layer < 0 || layer >= c.layerCount || !inBounds(x, y) {
		return false
	}

	return c.layers[layer].cells[y*MapWidth+x].filled
}

type snapshotCell struct {
	Layer   int  `json:"layer"`
	X       int  `json:"x"`
	Y       int  `json:"y"`
	Variant int  `json:"variant"`
	Opaque  bool `json:"opaque"`
}

type snapshot struct {
	Version int            `json:"version"`
	Layers  int            `json:"layers"`
	Order   []int          `json:"order"`
	Cells   []snapshotCell `json:"cells"`
}

// Snapshot serializes the layer order and the tile variant and opaque flag of
// every cell of every layer.
func (c *TileLayerComposer) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	data := snapshot{
		Version: snapshotVersion,
		Layers:  c.layerCount,
		Order:   append([]int(nil), c.order...),
		Cells:   make([]snapshotCell, 0, c.cells),
	}
	for layer := 0; layer < c.layerCount; layer++ {
		for y := 0; y < MapHeight; y++ {
			for x := 0; x < MapWidth; x++ {
				cell := c.layers[layer].cells[y*MapWidth+x]
				if !cell.filled {
					continue
				}
				data.Cells = append(data.Cells, snapshotCell{
					Layer:   layer,
					X:       x,
					Y:       y,
					Variant: cell.variant,
					Opaque:  cell.opaque,
				})
			}
		}
	}
	return json.Marshal(data)
}

// Restore replaces the composer state with the snapshot content.
func (c *TileLayerComposer) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion || snap.Layers <= 0 ||
		len(snap.Order) != snap.Layers {
		return ErrInvalidSnapshot
	}

	seenOrder := make([]bool, snap.Layers)
	for _, layer := range snap.Order {
		if layer < 0 || layer >= snap.Layers || seenOrder[layer] {
			return ErrInvalidSnapshot
		}
		seenOrder[layer] = true
	}

	layers := make([]layerState, snap.Layers)
	for i := range layers {
		layers[i].cells = make([]cell, MapWidth*MapHeight)
		layers[i].masks = make([]uint8, MapWidth*MapHeight)
	}

	seenCells := make([]bool, MapWidth*MapHeight*snap.Layers)
	for _, sc := range snap.Cells {
		if sc.Layer < 0 || sc.Layer >= snap.Layers || !inBounds(sc.X, sc.Y) ||
			sc.Variant < 0 || sc.Variant > MaxVariant {
			return ErrInvalidSnapshot
		}
		coord := sc.Layer*MapWidth*MapHeight + sc.Y*MapWidth + sc.X
		if seenCells[coord] {
			return ErrInvalidSnapshot
		}
		seenCells[coord] = true
		layers[sc.Layer].cells[sc.Y*MapWidth+sc.X] = cell{
			variant: sc.Variant,
			opaque:  sc.Opaque,
			filled:  true,
		}
	}

	for layer := 0; layer < snap.Layers; layer++ {
		for y := 0; y < MapHeight; y++ {
			for x := 0; x < MapWidth; x++ {
				layers[layer].masks[y*MapWidth+x] = maskAt(layers[layer].cells, x, y)
			}
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	c.layerCount = snap.Layers
	c.layers = layers
	c.order = append([]int(nil), snap.Order...)
	c.cells = len(snap.Cells)
	c.maskQueries = 0
	c.composeQueries = 0
	c.recomputedCells = 0
	c.layerMoves = 0
	return nil
}

// Stats reports the layer count, the stored cell count and the counters of
// the composer.
func (c *TileLayerComposer) Stats() ComposerStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	return ComposerStats{
		Layers:          c.layerCount,
		Cells:           c.cells,
		MaskQueries:     c.maskQueries,
		ComposeQueries:  c.composeQueries,
		RecomputedCells: c.recomputedCells,
		LayerMoves:      c.layerMoves,
	}
}

func (c *TileLayerComposer) composeAtLocked(x, y int) ComposedTile {
	idx := y*MapWidth + x
	for pos := len(c.order) - 1; pos >= 0; pos-- {
		layer := c.order[pos]
		cell := c.layers[layer].cells[idx]
		if cell.filled && cell.opaque {
			return ComposedTile{Layer: layer, Variant: cell.variant}
		}
	}
	return ComposedTile{Layer: -1, Empty: true}
}

func (c *TileLayerComposer) refreshMasksAroundLocked(layer, x, y int) {
	masks := c.layers[layer].masks
	cells := c.layers[layer].cells
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			nx, ny := x+dx, y+dy
			if !inBounds(nx, ny) {
				continue
			}
			masks[ny*MapWidth+nx] = maskAt(cells, nx, ny)
		}
	}
}

func maskAt(cells []cell, x, y int) uint8 {
	var mask uint8
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			if !inBounds(x+dx, y+dy) {
				continue
			}
			if cells[(y+dy)*MapWidth+(x+dx)].filled {
				mask |= maskBit(dx, dy)
			}
		}
	}
	return mask
}

func maskBit(dx, dy int) uint8 {
	switch {
	case dx == 0 && dy == -1:
		return MaskNorth
	case dx == 1 && dy == -1:
		return MaskNorthEast
	case dx == 1 && dy == 0:
		return MaskEast
	case dx == 1 && dy == 1:
		return MaskSouthEast
	case dx == 0 && dy == 1:
		return MaskSouth
	case dx == -1 && dy == 1:
		return MaskSouthWest
	case dx == -1 && dy == 0:
		return MaskWest
	case dx == -1 && dy == -1:
		return MaskNorthWest
	default:
		return 0
	}
}

// overlapAreaLocked returns the area of the intersection of the occupied
// bounding rectangles of two layers. The bounds are half-open and the result
// is zero when the rectangles do not meet.
func (c *TileLayerComposer) overlapAreaLocked(a, b int) int {
	ax0, ay0, ax1, ay1, aOK := c.layerBoundsLocked(a)
	bx0, by0, bx1, by1, bOK := c.layerBoundsLocked(b)
	if !aOK || !bOK {
		return 0
	}
	x0, y0 := maxInt(ax0, bx0), maxInt(ay0, by0)
	x1, y1 := minInt(ax1, bx1), minInt(ay1, by1)
	if x0 >= x1 || y0 >= y1 {
		return 0
	}
	return (x1 - x0) * (y1 - y0)
}

func (c *TileLayerComposer) layerBoundsLocked(layer int) (int, int, int, int, bool) {
	x0, y0 := MapWidth, MapHeight
	x1, y1 := 0, 0
	cells := c.layers[layer].cells
	found := false
	for y := 0; y < MapHeight; y++ {
		for x := 0; x < MapWidth; x++ {
			if !cells[y*MapWidth+x].filled {
				continue
			}
			found = true
			if x < x0 {
				x0 = x
			}
			if y < y0 {
				y0 = y
			}
			if x+1 > x1 {
				x1 = x + 1
			}
			if y+1 > y1 {
				y1 = y + 1
			}
		}
	}
	return x0, y0, x1, y1, found
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
