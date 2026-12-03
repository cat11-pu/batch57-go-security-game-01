package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidMode reports a neighbour mode other than the eight-neighbour
	// or the four-neighbour mode.
	ErrInvalidMode = errors.New("invalid neighbour mode")
	// ErrInvalidPolicy reports a border policy that is neither empty, same
	// layer, nor a named terrain.
	ErrInvalidPolicy = errors.New("invalid border policy")
	// ErrUnknownGround reports a ground a cell cannot hold.
	ErrUnknownGround = errors.New("unknown ground")
	// ErrRuleConflict reports a rule registered again for the same mask,
	// ground and priority.
	ErrRuleConflict = errors.New("autotile rule already registered")
	// ErrOutOfBounds reports a coordinate outside the fixed map rectangle.
	ErrOutOfBounds = errors.New("coordinate outside the map")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid autotile snapshot")
)

// Neighbour modes. The eight-neighbour mode uses every direction bit; the
// four-neighbour mode uses only the orthogonal bits of the same direction set.
const (
	ModeEight = "8"
	ModeFour  = "4"
)

// Border policies. The empty policy leaves an out-of-bounds direction unset,
// the same policy treats it as the centre ground, and the terrain prefix names
// the ground every out-of-bounds direction stands for.
const (
	BorderEmpty         = "empty"
	BorderSame          = "same"
	BorderTerrainPrefix = "terrain:"
)

// Grounds a cell may hold. A cleared cell is empty.
const (
	GroundGrass = "grass"
	GroundSand  = "sand"
)

// Direction bits. Bits follow the clockwise ring starting north; the
// four-neighbour mode reuses the orthogonal bits.
const (
	DirN  uint32 = 1 << 0
	DirNE uint32 = 1 << 1
	DirE  uint32 = 1 << 2
	DirSE uint32 = 1 << 3
	DirS  uint32 = 1 << 4
	DirSW uint32 = 1 << 5
	DirW  uint32 = 1 << 6
	DirNW uint32 = 1 << 7
)

// Map rectangle in cells. Coordinates are zero based and half open on both
// axes, so the last row and the last column end at GridWidth and GridHeight.
const (
	GridWidth  = 16
	GridHeight = 16
)

// Point is one cell coordinate on the map.
type Point struct {
	X int
	Y int
}

// Variant is the resolved tile variant of one cell.
type Variant struct {
	X       int
	Y       int
	Ground  string
	Mask    uint32
	Variant string
	RuleID  int
}

// MaskStats summarizes the cells, rules and recompute passes held by one mask
// set. Cells counts non-empty cells, Rules counts live rules, and Recomputes
// counts completed recompute passes over a nine-cell neighbourhood.
type MaskStats struct {
	Cells      int
	Grass      int
	Sand       int
	Rules      int
	Recomputes int
}

// AutotileNeighborMask computes neighbour masks for every cell of a fixed map
// rectangle and resolves the masks against a priority-ordered tile rule table.
type AutotileNeighborMask struct {
	mode         string
	borderPolicy string
}

// NewAutotileNeighborMask creates a mask set for one neighbour mode and one
// explicit border policy.
func NewAutotileNeighborMask(mode, borderPolicy string) (*AutotileNeighborMask, error) {
	return &AutotileNeighborMask{mode: mode, borderPolicy: borderPolicy}, nil
}

// SetGround places one ground on a cell and refreshes the masks around it.
func (m *AutotileNeighborMask) SetGround(x, y int, ground string) error {
	return errNotImplemented
}

// ClearCell turns one cell back to empty and refreshes the masks around it.
func (m *AutotileNeighborMask) ClearCell(x, y int) error {
	return errNotImplemented
}

// MaskAt reports the neighbour mask of one cell.
func (m *AutotileNeighborMask) MaskAt(x, y int) (uint32, error) {
	return 0, errNotImplemented
}

// Neighbors reports the in-bounds neighbours of one cell in direction order.
func (m *AutotileNeighborMask) Neighbors(x, y int) []Point {
	return nil
}

// AddRule registers one tile variant for a mask and a ground at a priority.
func (m *AutotileNeighborMask) AddRule(mask uint32, ground, variant string, priority int) (int, error) {
	return 0, errNotImplemented
}

// RemoveRule removes one rule by its registration number.
func (m *AutotileNeighborMask) RemoveRule(ruleID int) error {
	return errNotImplemented
}

// Resolve reports the tile variant of one cell under the current rule table.
func (m *AutotileNeighborMask) Resolve(x, y int) (Variant, error) {
	return Variant{}, errNotImplemented
}

// RecomputeAround refreshes the nine-cell neighbourhood of one cell and
// reports the coordinates it covered, clipped at the map border.
func (m *AutotileNeighborMask) RecomputeAround(x, y int) []Point {
	return nil
}

// Snapshot serializes the mode, border policy, cells and rule table.
func (m *AutotileNeighborMask) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the mask set state with snapshot content.
func (m *AutotileNeighborMask) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the cells, grounds and rules of the mask set.
func (m *AutotileNeighborMask) Stats() MaskStats {
	return MaskStats{}
}
