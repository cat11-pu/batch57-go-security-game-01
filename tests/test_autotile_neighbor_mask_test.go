package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-11"
)

func newMask(t *testing.T, mode, policy string) *impl.AutotileNeighborMask {
	t.Helper()
	m, err := impl.NewAutotileNeighborMask(mode, policy)
	if err != nil {
		t.Fatalf("NewAutotileNeighborMask(%q, %q) failed: %v", mode, policy, err)
	}
	if m == nil {
		t.Fatalf("NewAutotileNeighborMask(%q, %q) returned nil", mode, policy)
	}
	return m
}

func mustSetGround(t *testing.T, m *impl.AutotileNeighborMask, x, y int, ground string) {
	t.Helper()
	if err := m.SetGround(x, y, ground); err != nil {
		t.Fatalf("SetGround(%d, %d, %q) failed: %v", x, y, ground, err)
	}
}

func maskOf(t *testing.T, m *impl.AutotileNeighborMask, x, y int) uint32 {
	t.Helper()
	mask, err := m.MaskAt(x, y)
	if err != nil {
		t.Fatalf("MaskAt(%d, %d) failed: %v", x, y, err)
	}
	return mask
}

func checkPoints(t *testing.T, label string, got, want []impl.Point) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s returned %d coordinates %v, want %d %v", label, len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s coordinate %d = %+v, want %+v (full: %v)", label, i, got[i], want[i], got)
		}
	}
}

func TestNewRejectsInvalidModeAndPolicy(t *testing.T) {
	for _, mode := range []string{"", "6", "eight", "0"} {
		m, err := impl.NewAutotileNeighborMask(mode, impl.BorderEmpty)
		if !errors.Is(err, impl.ErrInvalidMode) {
			t.Fatalf("NewAutotileNeighborMask(mode=%q) error = %v, want ErrInvalidMode", mode, err)
		}
		if m != nil {
			t.Fatalf("NewAutotileNeighborMask(mode=%q) returned a half-built mask set", mode)
		}
	}
	for _, policy := range []string{"", "wrap", "terrain:", "terrain:lava", "same-layer"} {
		m, err := impl.NewAutotileNeighborMask(impl.ModeEight, policy)
		if !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("NewAutotileNeighborMask(policy=%q) error = %v, want ErrInvalidPolicy", policy, err)
		}
		if m != nil {
			t.Fatalf("NewAutotileNeighborMask(policy=%q) returned a half-built mask set", policy)
		}
	}
	m, err := impl.NewAutotileNeighborMask(impl.ModeEight, impl.BorderSame)
	if err != nil || m == nil {
		t.Fatalf("NewAutotileNeighborMask with valid arguments = %v/%v, want a mask set", m, err)
	}
}

func TestSetGroundRejectsUnknownTerrain(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	if err := m.SetGround(5, 5, "lava"); !errors.Is(err, impl.ErrUnknownGround) {
		t.Fatalf("SetGround with an unknown ground error = %v, want ErrUnknownGround", err)
	}
	if mask := maskOf(t, m, 5, 5); mask != 0 {
		t.Fatalf("MaskAt after a rejected SetGround = %d, want an empty cell", mask)
	}
	if stats := m.Stats(); stats.Cells != 0 || stats.Grass != 0 || stats.Recomputes != 0 {
		t.Fatalf("Stats after a rejected SetGround = %+v, want no cells and no recompute", stats)
	}
	mustSetGround(t, m, 5, 5, impl.GroundSand)
	if stats := m.Stats(); stats.Cells != 1 || stats.Sand != 1 || stats.Grass != 0 {
		t.Fatalf("Stats after SetGround = %+v, want one sand cell", stats)
	}
}

func TestOutOfBoundsCoordinatesRejected(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 0, 0, impl.GroundGrass)
	if err := m.SetGround(-1, 0, impl.GroundGrass); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("SetGround with a negative column error = %v, want ErrOutOfBounds", err)
	}
	if err := m.SetGround(0, impl.GridHeight, impl.GroundGrass); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("SetGround past the last row error = %v, want ErrOutOfBounds", err)
	}
	if _, err := m.MaskAt(impl.GridWidth, 0); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("MaskAt past the last column error = %v, want ErrOutOfBounds", err)
	}
	if _, err := m.Resolve(0, impl.GridHeight); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("Resolve past the last row error = %v, want ErrOutOfBounds", err)
	}
	if err := m.ClearCell(impl.GridWidth, impl.GridHeight-1); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("ClearCell past the last column error = %v, want ErrOutOfBounds", err)
	}
	if pts := m.Neighbors(-1, 0); pts != nil {
		t.Fatalf("Neighbors with a negative column returned %v, want nil", pts)
	}
	if pts := m.RecomputeAround(0, impl.GridHeight); pts != nil {
		t.Fatalf("RecomputeAround past the last row returned %v, want nil", pts)
	}
	if mask := maskOf(t, m, 0, 0); mask != 0 {
		t.Fatalf("MaskAt(0, 0) after rejected bounds operations = %d, want 0", mask)
	}
}

func TestBorderPoliciesAtFirstColumn(t *testing.T) {
	cases := []struct {
		policy string
		want   uint32
	}{
		{impl.BorderEmpty, 0},
		{impl.BorderSame, impl.DirW},
		{impl.BorderTerrainPrefix + impl.GroundGrass, impl.DirW},
		{impl.BorderTerrainPrefix + impl.GroundSand, 0},
	}
	for _, tc := range cases {
		m := newMask(t, impl.ModeFour, tc.policy)
		mustSetGround(t, m, 0, 5, impl.GroundGrass)
		if mask := maskOf(t, m, 0, 5); mask != tc.want {
			t.Fatalf("MaskAt(0, 5) under policy %q = %d, want %d", tc.policy, mask, tc.want)
		}
	}
}

func TestFourModeUsesSharedOrthogonalBits(t *testing.T) {
	m := newMask(t, impl.ModeFour, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	ring := []impl.Point{
		{X: 5, Y: 4}, {X: 6, Y: 4}, {X: 6, Y: 5}, {X: 6, Y: 6},
		{X: 5, Y: 6}, {X: 4, Y: 6}, {X: 4, Y: 5}, {X: 4, Y: 4},
	}
	for _, p := range ring {
		mustSetGround(t, m, p.X, p.Y, impl.GroundGrass)
	}
	want := impl.DirN | impl.DirE | impl.DirS | impl.DirW
	if mask := maskOf(t, m, 5, 5); mask != want {
		t.Fatalf("four-neighbour mask = %d, want %d", mask, want)
	}
	checkPoints(t, "Neighbors(5, 5)", m.Neighbors(5, 5), []impl.Point{
		{X: 5, Y: 4}, {X: 6, Y: 5}, {X: 5, Y: 6}, {X: 4, Y: 5},
	})
}

func TestEightModeMasksFollowTheCentreGround(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	mustSetGround(t, m, 4, 5, impl.GroundGrass)
	mustSetGround(t, m, 6, 5, impl.GroundSand)
	if mask := maskOf(t, m, 5, 5); mask != impl.DirW {
		t.Fatalf("mask with one grass neighbour west = %d, want %d", mask, impl.DirW)
	}
	for _, p := range []impl.Point{
		{X: 5, Y: 4}, {X: 6, Y: 4}, {X: 6, Y: 5}, {X: 6, Y: 6},
		{X: 5, Y: 6}, {X: 4, Y: 6}, {X: 4, Y: 4},
	} {
		mustSetGround(t, m, p.X, p.Y, impl.GroundGrass)
	}
	want := impl.DirN | impl.DirNE | impl.DirE | impl.DirSE | impl.DirS | impl.DirSW | impl.DirW | impl.DirNW
	if mask := maskOf(t, m, 5, 5); mask != want {
		t.Fatalf("mask with a full grass ring = %d, want %d", mask, want)
	}
}

func TestHighestPriorityRuleWins(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	mustSetGround(t, m, 6, 5, impl.GroundGrass)
	mask := maskOf(t, m, 5, 5)
	if mask != impl.DirE {
		t.Fatalf("mask with one grass neighbour east = %d, want %d", mask, impl.DirE)
	}
	lowID, err := m.AddRule(mask, impl.GroundGrass, "east-low", 1)
	if err != nil || lowID == 0 {
		t.Fatalf("AddRule(east-low) = %d/%v, want a rule number", lowID, err)
	}
	highID, err := m.AddRule(mask, impl.GroundGrass, "east-high", 7)
	if err != nil || highID == 0 {
		t.Fatalf("AddRule(east-high) = %d/%v, want a rule number", highID, err)
	}
	if lowID == highID {
		t.Fatalf("two rules share the number %d", lowID)
	}
	v, err := m.Resolve(5, 5)
	if err != nil {
		t.Fatalf("Resolve(5, 5) failed: %v", err)
	}
	if v.Variant != "east-high" || v.RuleID != highID {
		t.Fatalf("Resolve(5, 5) = %+v, want variant east-high from rule %d", v, highID)
	}
	if v.X != 5 || v.Y != 5 || v.Mask != mask || v.Ground != impl.GroundGrass {
		t.Fatalf("Resolve(5, 5) = %+v, want the grass cell at mask %d", v, mask)
	}
	if stats := m.Stats(); stats.Rules != 2 {
		t.Fatalf("Stats after two rules = %+v, want two rules", stats)
	}
}

func TestRuleTieUsesDeclarationOrder(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	mustSetGround(t, m, 6, 5, impl.GroundGrass)
	mask := maskOf(t, m, 5, 5)
	first, err := m.AddRule(mask, impl.GroundGrass, "declared-first", 5)
	if err != nil {
		t.Fatalf("AddRule(declared-first) failed: %v", err)
	}
	second, err := m.AddRule(mask, impl.GroundGrass, "declared-second", 5)
	if err != nil {
		t.Fatalf("AddRule(declared-second) failed: %v", err)
	}
	if first == second {
		t.Fatalf("two equal-priority rules share the number %d", first)
	}
	v, err := m.Resolve(5, 5)
	if err != nil {
		t.Fatalf("Resolve(5, 5) failed: %v", err)
	}
	if v.Variant != "declared-first" || v.RuleID != first {
		t.Fatalf("Resolve(5, 5) = %+v, want the earlier rule %d", v, first)
	}
}

func TestDuplicateRuleIsRejected(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	mustSetGround(t, m, 6, 5, impl.GroundGrass)
	mask := maskOf(t, m, 5, 5)
	id, err := m.AddRule(mask, impl.GroundGrass, "first-variant", 3)
	if err != nil {
		t.Fatalf("AddRule(first-variant) failed: %v", err)
	}
	if _, err := m.AddRule(mask, impl.GroundGrass, "first-variant", 3); !errors.Is(err, impl.ErrRuleConflict) {
		t.Fatalf("re-registering the same rule error = %v, want ErrRuleConflict", err)
	}
	if stats := m.Stats(); stats.Rules != 1 {
		t.Fatalf("Stats after a rejected rule = %+v, want one rule", stats)
	}
	v, err := m.Resolve(5, 5)
	if err != nil {
		t.Fatalf("Resolve(5, 5) failed: %v", err)
	}
	if v.Variant != "first-variant" || v.RuleID != id {
		t.Fatalf("Resolve(5, 5) = %+v, want the original rule %d", v, id)
	}
	samePriority, err := m.AddRule(mask, impl.GroundGrass, "second-variant", 3)
	if err != nil {
		t.Fatalf("AddRule with another variant at the same priority failed: %v", err)
	}
	v, err = m.Resolve(5, 5)
	if err != nil {
		t.Fatalf("Resolve(5, 5) failed: %v", err)
	}
	if v.Variant != "first-variant" || v.RuleID != id {
		t.Fatalf("Resolve(5, 5) = %+v, want the earlier rule %d over rule %d", v, id, samePriority)
	}
	higher, err := m.AddRule(mask, impl.GroundGrass, "higher-variant", 4)
	if err != nil {
		t.Fatalf("AddRule with a different priority failed: %v", err)
	}
	v, err = m.Resolve(5, 5)
	if err != nil {
		t.Fatalf("Resolve(5, 5) failed: %v", err)
	}
	if v.Variant != "higher-variant" || v.RuleID != higher {
		t.Fatalf("Resolve(5, 5) = %+v, want the higher-priority rule %d", v, higher)
	}
}

func TestRemoveRuleKeepsDeclarationOrder(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	mustSetGround(t, m, 6, 5, impl.GroundGrass)
	mask := maskOf(t, m, 5, 5)
	a, err := m.AddRule(mask, impl.GroundGrass, "variant-a", 5)
	if err != nil {
		t.Fatalf("AddRule(variant-a) failed: %v", err)
	}
	b, err := m.AddRule(mask, impl.GroundGrass, "variant-b", 5)
	if err != nil {
		t.Fatalf("AddRule(variant-b) failed: %v", err)
	}
	c, err := m.AddRule(mask, impl.GroundGrass, "variant-c", 9)
	if err != nil {
		t.Fatalf("AddRule(variant-c) failed: %v", err)
	}
	v, err := m.Resolve(5, 5)
	if err != nil || v.Variant != "variant-c" {
		t.Fatalf("Resolve(5, 5) = %+v/%v, want variant-c", v, err)
	}
	if err := m.RemoveRule(c); err != nil {
		t.Fatalf("RemoveRule(c) failed: %v", err)
	}
	v, err = m.Resolve(5, 5)
	if err != nil || v.Variant != "variant-a" || v.RuleID != a {
		t.Fatalf("Resolve(5, 5) after removing c = %+v/%v, want variant-a from rule %d", v, err, a)
	}
	if err := m.RemoveRule(b); err != nil {
		t.Fatalf("RemoveRule(b) failed: %v", err)
	}
	d, err := m.AddRule(mask, impl.GroundGrass, "variant-d", 5)
	if err != nil {
		t.Fatalf("AddRule(variant-d) failed: %v", err)
	}
	v, err = m.Resolve(5, 5)
	if err != nil || v.Variant != "variant-a" || v.RuleID != a {
		t.Fatalf("Resolve(5, 5) after adding d = %+v/%v, want the earlier rule %d", v, err, a)
	}
	if d == a {
		t.Fatalf("new rule reused rule number %d", a)
	}
	if err := m.RemoveRule(9999); err != nil {
		t.Fatalf("RemoveRule of an unknown number error = %v, want a no-op", err)
	}
	if stats := m.Stats(); stats.Rules != 2 {
		t.Fatalf("Stats after removals = %+v, want two live rules", stats)
	}
}

func TestResolveMatchesMaskAndGround(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	mustSetGround(t, m, 6, 5, impl.GroundGrass)
	grassRule, err := m.AddRule(impl.DirE, impl.GroundGrass, "grass-east", 2)
	if err != nil {
		t.Fatalf("AddRule(grass-east) failed: %v", err)
	}
	sandRule, err := m.AddRule(impl.DirE, impl.GroundSand, "sand-east", 9)
	if err != nil {
		t.Fatalf("AddRule(sand-east) failed: %v", err)
	}
	v, err := m.Resolve(5, 5)
	if err != nil {
		t.Fatalf("Resolve(5, 5) failed: %v", err)
	}
	if v.Variant != "grass-east" || v.RuleID != grassRule {
		t.Fatalf("Resolve(5, 5) = %+v, want grass-east from rule %d", v, grassRule)
	}
	v, err = m.Resolve(6, 5)
	if err != nil {
		t.Fatalf("Resolve(6, 5) failed: %v", err)
	}
	if v.Mask != impl.DirW || v.Variant != "" || v.RuleID != 0 {
		t.Fatalf("Resolve(6, 5) = %+v, want mask %d and no variant", v, impl.DirW)
	}
	v, err = m.Resolve(9, 9)
	if err != nil {
		t.Fatalf("Resolve(9, 9) failed: %v", err)
	}
	if v.Ground != "" || v.Mask != 0 || v.Variant != "" || v.RuleID != 0 {
		t.Fatalf("Resolve(9, 9) = %+v, want an empty cell", v)
	}
	mustSetGround(t, m, 9, 5, impl.GroundSand)
	mustSetGround(t, m, 10, 5, impl.GroundSand)
	v, err = m.Resolve(9, 5)
	if err != nil {
		t.Fatalf("Resolve(9, 5) failed: %v", err)
	}
	if v.Variant != "sand-east" || v.RuleID != sandRule {
		t.Fatalf("Resolve(9, 5) = %+v, want sand-east from rule %d", v, sandRule)
	}
}

func TestClearCellUpdatesTheNeighbourhood(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	mustSetGround(t, m, 6, 5, impl.GroundGrass)
	if mask := maskOf(t, m, 5, 5); mask != impl.DirE {
		t.Fatalf("MaskAt(5, 5) before ClearCell = %d, want %d", mask, impl.DirE)
	}
	if mask := maskOf(t, m, 6, 5); mask != impl.DirW {
		t.Fatalf("MaskAt(6, 5) before ClearCell = %d, want %d", mask, impl.DirW)
	}
	if err := m.ClearCell(5, 5); err != nil {
		t.Fatalf("ClearCell(5, 5) failed: %v", err)
	}
	if mask := maskOf(t, m, 5, 5); mask != 0 {
		t.Fatalf("MaskAt(5, 5) after ClearCell = %d, want 0", mask)
	}
	v, err := m.Resolve(5, 5)
	if err != nil {
		t.Fatalf("Resolve(5, 5) failed: %v", err)
	}
	if v.Ground != "" || v.Variant != "" {
		t.Fatalf("Resolve(5, 5) = %+v, want an empty cell", v)
	}
	if mask := maskOf(t, m, 6, 5); mask != 0 {
		t.Fatalf("east neighbour mask after ClearCell = %d, want 0", mask)
	}
	if stats := m.Stats(); stats.Cells != 1 || stats.Grass != 1 || stats.Recomputes != 3 {
		t.Fatalf("Stats after ClearCell = %+v, want one grass cell and three recompute passes", stats)
	}
}

func TestRecomputeAroundReturnsClippedNineGrid(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	checkPoints(t, "RecomputeAround(5, 5)", m.RecomputeAround(5, 5), []impl.Point{
		{X: 4, Y: 4}, {X: 5, Y: 4}, {X: 6, Y: 4},
		{X: 4, Y: 5}, {X: 5, Y: 5}, {X: 6, Y: 5},
		{X: 4, Y: 6}, {X: 5, Y: 6}, {X: 6, Y: 6},
	})
	checkPoints(t, "RecomputeAround(0, 0)", m.RecomputeAround(0, 0), []impl.Point{
		{X: 0, Y: 0}, {X: 1, Y: 0},
		{X: 0, Y: 1}, {X: 1, Y: 1},
	})
	last := impl.GridWidth - 1
	checkPoints(t, "RecomputeAround(last, last)", m.RecomputeAround(last, last), []impl.Point{
		{X: last - 1, Y: last - 1}, {X: last, Y: last - 1},
		{X: last - 1, Y: last}, {X: last, Y: last},
	})
	checkPoints(t, "RecomputeAround(8, 0)", m.RecomputeAround(8, 0), []impl.Point{
		{X: 7, Y: 0}, {X: 8, Y: 0}, {X: 9, Y: 0},
		{X: 7, Y: 1}, {X: 8, Y: 1}, {X: 9, Y: 1},
	})
	if pts := m.RecomputeAround(-1, 0); pts != nil {
		t.Fatalf("RecomputeAround with a negative column returned %v, want nil", pts)
	}
	if pts := m.RecomputeAround(0, impl.GridHeight); pts != nil {
		t.Fatalf("RecomputeAround past the last row returned %v, want nil", pts)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	for _, p := range []impl.Point{
		{X: 5, Y: 4}, {X: 6, Y: 4}, {X: 6, Y: 5}, {X: 6, Y: 6},
		{X: 5, Y: 6}, {X: 4, Y: 6}, {X: 4, Y: 5}, {X: 4, Y: 4},
	} {
		mustSetGround(t, m, p.X, p.Y, impl.GroundGrass)
	}
	full := maskOf(t, m, 5, 5)
	if full != impl.DirN|impl.DirNE|impl.DirE|impl.DirSE|impl.DirS|impl.DirSW|impl.DirW|impl.DirNW {
		t.Fatalf("full ring mask = %d, want all eight bits", full)
	}
	ruleID, err := m.AddRule(full, impl.GroundGrass, "full-ring", 4)
	if err != nil {
		t.Fatalf("AddRule(full-ring) failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	if err := m.ClearCell(5, 5); err != nil {
		t.Fatalf("ClearCell(5, 5) failed: %v", err)
	}
	mustSetGround(t, m, 9, 9, impl.GroundSand)
	if mask := maskOf(t, m, 5, 5); mask != 0 {
		t.Fatalf("MaskAt(5, 5) after mutation = %d, want 0", mask)
	}

	if err := m.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if mask := maskOf(t, m, 5, 5); mask != full {
		t.Fatalf("MaskAt(5, 5) after Restore = %d, want %d", mask, full)
	}
	v, err := m.Resolve(5, 5)
	if err != nil {
		t.Fatalf("Resolve(5, 5) failed: %v", err)
	}
	if v.Variant != "full-ring" || v.RuleID != ruleID {
		t.Fatalf("Resolve(5, 5) after Restore = %+v, want full-ring from rule %d", v, ruleID)
	}
	if stats := m.Stats(); stats.Cells != 9 || stats.Grass != 9 || stats.Rules != 1 {
		t.Fatalf("Stats after Restore = %+v, want nine grass cells and one rule", stats)
	}

	if err := m.Restore(data); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	if mask := maskOf(t, m, 5, 5); mask != full {
		t.Fatalf("MaskAt(5, 5) after a repeated Restore = %d, want %d", mask, full)
	}
	if err := m.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if mask := maskOf(t, m, 5, 5); mask != full {
		t.Fatalf("MaskAt(5, 5) after a rejected Restore = %d, want %d", mask, full)
	}

	fresh := newMask(t, impl.ModeFour, impl.BorderTerrainPrefix+impl.GroundSand)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore into a fresh mask set failed: %v", err)
	}
	if mask := maskOf(t, fresh, 5, 5); mask != full {
		t.Fatalf("MaskAt(5, 5) on the restored mask set = %d, want the eight-neighbour mask %d", mask, full)
	}
	if v, err := fresh.Resolve(5, 5); err != nil || v.Variant != "full-ring" {
		t.Fatalf("Resolve(5, 5) on the restored mask set = %+v/%v, want full-ring", v, err)
	}
}

func TestConcurrentMaskReadsStayWhole(t *testing.T) {
	m := newMask(t, impl.ModeEight, impl.BorderEmpty)
	mustSetGround(t, m, 5, 5, impl.GroundGrass)
	mustSetGround(t, m, 5, 4, impl.GroundGrass)
	mustSetGround(t, m, 5, 6, impl.GroundGrass)
	mustSetGround(t, m, 4, 5, impl.GroundGrass)
	mustSetGround(t, m, 6, 5, impl.GroundSand)
	if mask := maskOf(t, m, 5, 5); mask != impl.DirN|impl.DirS|impl.DirW {
		t.Fatalf("initial mask = %d, want %d", mask, impl.DirN|impl.DirS|impl.DirW)
	}

	const readers = 8
	const rounds = 120
	start := make(chan struct{})
	observed := make(chan uint32, readers*rounds)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < rounds; j++ {
				mask, err := m.MaskAt(5, 5)
				if err != nil {
					t.Errorf("MaskAt during a concurrent change failed: %v", err)
					return
				}
				observed <- mask
				runtime.Gosched()
			}
		}()
	}
	close(start)
	for i := 0; i < 60; i++ {
		ground := impl.GroundGrass
		if i%2 == 1 {
			ground = impl.GroundSand
		}
		mustSetGround(t, m, 6, 5, ground)
	}
	wg.Wait()
	close(observed)

	southWest := impl.DirN | impl.DirS | impl.DirW
	fullCross := impl.DirN | impl.DirE | impl.DirS | impl.DirW
	seen := 0
	for mask := range observed {
		seen++
		if mask != southWest && mask != fullCross {
			t.Fatalf("observed a mixed mask %d, want %d or %d", mask, southWest, fullCross)
		}
	}
	if seen != readers*rounds {
		t.Fatalf("observed %d masks, want %d", seen, readers*rounds)
	}
}
