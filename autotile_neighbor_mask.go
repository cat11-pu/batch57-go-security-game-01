package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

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
	mu           sync.RWMutex
	mode         string
	borderPolicy string
	grounds      [GridHeight][GridWidth]string
	masks        [GridHeight][GridWidth]uint32
	rules        []tileRule
	nextRuleID   int
	recomputes   int
}

// tileRule is one registered mapping from a mask and a ground to a variant.
// Rules stay in declaration order; the id doubles as the declaration number.
type tileRule struct {
	id       int
	mask     uint32
	ground   string
	variant  string
	priority int
}

// directionStep pairs one direction bit with its coordinate offset.
type directionStep struct {
	bit    uint32
	dx, dy int
}

// orthogonalDirs lists the four orthogonal directions in ring order. Both
// neighbour modes share this direction set.
var orthogonalDirs = []directionStep{
	{DirN, 0, -1},
	{DirE, 1, 0},
	{DirS, 0, 1},
	{DirW, -1, 0},
}

// diagonalDir pairs one diagonal direction with the two orthogonal
// directions (indices into orthogonalDirs) that gate it.
type diagonalDir struct {
	step   directionStep
	orthoA int
	orthoB int
}

// diagonalDirs lists the four diagonal directions in ring order.
var diagonalDirs = []diagonalDir{
	{directionStep{DirNE, 1, -1}, 0, 1},
	{directionStep{DirSE, 1, 1}, 2, 1},
	{directionStep{DirSW, -1, 1}, 2, 3},
	{directionStep{DirNW, -1, -1}, 0, 3},
}

func inBounds(x, y int) bool {
	return x >= 0 && x < GridWidth && y >= 0 && y < GridHeight
}

func validMode(mode string) bool {
	return mode == ModeEight || mode == ModeFour
}

func validGround(ground string) bool {
	return ground == GroundGrass || ground == GroundSand
}

func validPolicy(policy string) bool {
	if policy == BorderEmpty || policy == BorderSame {
		return true
	}
	if strings.HasPrefix(policy, BorderTerrainPrefix) {
		return validGround(strings.TrimPrefix(policy, BorderTerrainPrefix))
	}
	return false
}

// NewAutotileNeighborMask creates a mask set for one neighbour mode and one
// explicit border policy.
func NewAutotileNeighborMask(mode, borderPolicy string) (*AutotileNeighborMask, error) {
	if !validMode(mode) {
		return nil, ErrInvalidMode
	}
	if !validPolicy(borderPolicy) {
		return nil, ErrInvalidPolicy
	}
	return &AutotileNeighborMask{
		mode:         mode,
		borderPolicy: borderPolicy,
		nextRuleID:   1,
	}, nil
}

// neighbourGround reports the ground a direction sees, applying the border
// policy for out-of-bounds coordinates. Out-of-bounds directions never wrap
// around to the other side of the map.
func (m *AutotileNeighborMask) neighbourGround(x, y int, center string) string {
	if inBounds(x, y) {
		return m.grounds[y][x]
	}
	switch {
	case m.borderPolicy == BorderSame:
		return center
	case strings.HasPrefix(m.borderPolicy, BorderTerrainPrefix):
		return strings.TrimPrefix(m.borderPolicy, BorderTerrainPrefix)
	default:
		return ""
	}
}

// computeMaskLocked derives the neighbour mask of one cell from the current
// grounds. Diagonal bits only join when both gating orthogonal bits match.
func (m *AutotileNeighborMask) computeMaskLocked(x, y int) uint32 {
	ground := m.grounds[y][x]
	if ground == "" {
		return 0
	}
	var mask uint32
	var orthoMatch [4]bool
	for i, dir := range orthogonalDirs {
		if m.neighbourGround(x+dir.dx, y+dir.dy, ground) == ground {
			mask |= dir.bit
			orthoMatch[i] = true
		}
	}
	if m.mode == ModeEight {
		for _, diag := range diagonalDirs {
			if !orthoMatch[diag.orthoA] || !orthoMatch[diag.orthoB] {
				continue
			}
			if m.neighbourGround(x+diag.step.dx, y+diag.step.dy, ground) == ground {
				mask |= diag.step.bit
			}
		}
	}
	return mask
}

// recomputeAroundLocked refreshes the nine-cell neighbourhood of one cell,
// clipped at the map border, and counts one completed recompute pass.
func (m *AutotileNeighborMask) recomputeAroundLocked(x, y int) []Point {
	var points []Point
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			nx, ny := x+dx, y+dy
			if !inBounds(nx, ny) {
				continue
			}
			m.masks[ny][nx] = m.computeMaskLocked(nx, ny)
			points = append(points, Point{X: nx, Y: ny})
		}
	}
	m.recomputes++
	return points
}

// SetGround places one ground on a cell and refreshes the masks around it.
func (m *AutotileNeighborMask) SetGround(x, y int, ground string) error {
	if !inBounds(x, y) {
		return ErrOutOfBounds
	}
	if !validGround(ground) {
		return ErrUnknownGround
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.grounds[y][x] = ground
	m.recomputeAroundLocked(x, y)
	return nil
}

// ClearCell turns one cell back to empty and refreshes the masks around it.
func (m *AutotileNeighborMask) ClearCell(x, y int) error {
	if !inBounds(x, y) {
		return ErrOutOfBounds
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.grounds[y][x] = ""
	m.recomputeAroundLocked(x, y)
	return nil
}

// MaskAt reports the neighbour mask of one cell.
func (m *AutotileNeighborMask) MaskAt(x, y int) (uint32, error) {
	if !inBounds(x, y) {
		return 0, ErrOutOfBounds
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.masks[y][x], nil
}

// Neighbors reports the in-bounds neighbours of one cell in direction order.
func (m *AutotileNeighborMask) Neighbors(x, y int) []Point {
	if !inBounds(x, y) {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	dirs := orthogonalDirs
	if m.mode == ModeEight {
		dirs = []directionStep{
			{DirN, 0, -1}, {DirNE, 1, -1}, {DirE, 1, 0}, {DirSE, 1, 1},
			{DirS, 0, 1}, {DirSW, -1, 1}, {DirW, -1, 0}, {DirNW, -1, -1},
		}
	}
	var points []Point
	for _, dir := range dirs {
		nx, ny := x+dir.dx, y+dir.dy
		if inBounds(nx, ny) {
			points = append(points, Point{X: nx, Y: ny})
		}
	}
	return points
}

// AddRule registers one tile variant for a mask and a ground at a priority.
func (m *AutotileNeighborMask) AddRule(mask uint32, ground, variant string, priority int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rule := range m.rules {
		if rule.mask == mask && rule.ground == ground &&
			rule.variant == variant && rule.priority == priority {
			return 0, ErrRuleConflict
		}
	}
	id := m.nextRuleID
	m.nextRuleID++
	m.rules = append(m.rules, tileRule{
		id:       id,
		mask:     mask,
		ground:   ground,
		variant:  variant,
		priority: priority,
	})
	return id, nil
}

// RemoveRule removes one rule by its registration number.
func (m *AutotileNeighborMask) RemoveRule(ruleID int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, rule := range m.rules {
		if rule.id == ruleID {
			m.rules = append(m.rules[:i], m.rules[i+1:]...)
			return nil
		}
	}
	return nil
}

// Resolve reports the tile variant of one cell under the current rule table.
func (m *AutotileNeighborMask) Resolve(x, y int) (Variant, error) {
	if !inBounds(x, y) {
		return Variant{}, ErrOutOfBounds
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := Variant{X: x, Y: y, Ground: m.grounds[y][x], Mask: m.masks[y][x]}
	best := -1
	for i, rule := range m.rules {
		if rule.mask != result.Mask || rule.ground != result.Ground {
			continue
		}
		if best < 0 || rule.priority > m.rules[best].priority {
			best = i
		}
	}
	if best >= 0 {
		result.Variant = m.rules[best].variant
		result.RuleID = m.rules[best].id
	}
	return result, nil
}

// RecomputeAround refreshes the nine-cell neighbourhood of one cell and
// reports the coordinates it covered, clipped at the map border.
func (m *AutotileNeighborMask) RecomputeAround(x, y int) []Point {
	if !inBounds(x, y) {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.recomputeAroundLocked(x, y)
}

// snapshotRule is the serialized form of one tile rule.
type snapshotRule struct {
	ID       int    `json:"id"`
	Mask     uint32 `json:"mask"`
	Ground   string `json:"ground"`
	Variant  string `json:"variant"`
	Priority int    `json:"priority"`
}

// snapshot is the serialized form of the whole mask set.
type snapshot struct {
	Mode         string         `json:"mode"`
	BorderPolicy string         `json:"border_policy"`
	Cells        []string       `json:"cells"`
	Rules        []snapshotRule `json:"rules"`
	NextRuleID   int            `json:"next_rule_id"`
	Recomputes   int            `json:"recomputes"`
}

// Snapshot serializes the mode, border policy, cells and rule table.
func (m *AutotileNeighborMask) Snapshot() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	snap := snapshot{
		Mode:         m.mode,
		BorderPolicy: m.borderPolicy,
		Cells:        make([]string, 0, GridWidth*GridHeight),
		Rules:        make([]snapshotRule, 0, len(m.rules)),
		NextRuleID:   m.nextRuleID,
		Recomputes:   m.recomputes,
	}
	for y := 0; y < GridHeight; y++ {
		for x := 0; x < GridWidth; x++ {
			snap.Cells = append(snap.Cells, m.grounds[y][x])
		}
	}
	for _, rule := range m.rules {
		snap.Rules = append(snap.Rules, snapshotRule{
			ID:       rule.id,
			Mask:     rule.mask,
			Ground:   rule.ground,
			Variant:  rule.variant,
			Priority: rule.priority,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the mask set state with snapshot content.
func (m *AutotileNeighborMask) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if !validMode(snap.Mode) || !validPolicy(snap.BorderPolicy) {
		return ErrInvalidSnapshot
	}
	if len(snap.Cells) != GridWidth*GridHeight {
		return ErrInvalidSnapshot
	}
	for _, cell := range snap.Cells {
		if cell != "" && !validGround(cell) {
			return ErrInvalidSnapshot
		}
	}
	seen := make(map[int]bool, len(snap.Rules))
	maxID := 0
	for _, rule := range snap.Rules {
		if rule.ID <= 0 || seen[rule.ID] {
			return ErrInvalidSnapshot
		}
		seen[rule.ID] = true
		if rule.ID > maxID {
			maxID = rule.ID
		}
	}
	if snap.NextRuleID <= maxID || snap.Recomputes < 0 {
		return ErrInvalidSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode = snap.Mode
	m.borderPolicy = snap.BorderPolicy
	for y := 0; y < GridHeight; y++ {
		for x := 0; x < GridWidth; x++ {
			m.grounds[y][x] = snap.Cells[y*GridWidth+x]
		}
	}
	m.rules = m.rules[:0]
	for _, rule := range snap.Rules {
		m.rules = append(m.rules, tileRule{
			id:       rule.ID,
			mask:     rule.Mask,
			ground:   rule.Ground,
			variant:  rule.Variant,
			priority: rule.Priority,
		})
	}
	m.nextRuleID = snap.NextRuleID
	m.recomputes = snap.Recomputes
	for y := 0; y < GridHeight; y++ {
		for x := 0; x < GridWidth; x++ {
			m.masks[y][x] = m.computeMaskLocked(x, y)
		}
	}
	return nil
}

// Stats summarizes the cells, grounds and rules of the mask set.
func (m *AutotileNeighborMask) Stats() MaskStats {
	m.mu.RLock()
	defer m.mu.RUnlock()
	stats := MaskStats{Rules: len(m.rules), Recomputes: m.recomputes}
	for y := 0; y < GridHeight; y++ {
		for x := 0; x < GridWidth; x++ {
			switch m.grounds[y][x] {
			case GroundGrass:
				stats.Cells++
				stats.Grass++
			case GroundSand:
				stats.Cells++
				stats.Sand++
			}
		}
	}
	return stats
}
