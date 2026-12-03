package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-12"
)

// testConfig is the configuration used by most cases: both floors sit halfway
// up the scale and a ramp may span at most four blocks.
func testConfig() impl.Config {
	return impl.Config{FoldFloor: 0.5, CenterFloor: 0.5, MaxSmooth: 4}
}

// mustNew builds a checker or stops the case with a clear message.
func mustNew(t *testing.T) *impl.DownmixMonoCompat {
	t.Helper()
	d, err := impl.NewDownmixMonoCompat(testConfig())
	if err != nil {
		t.Fatalf("NewDownmixMonoCompat failed: %v", err)
	}
	if d == nil {
		t.Fatal("NewDownmixMonoCompat returned a nil checker")
	}
	return d
}

// stereoSet proposes one stereo to mono weight set.
func stereoSet(t *testing.T, d *impl.DownmixMonoCompat, left, right float64) impl.WeightSet {
	t.Helper()
	set, err := d.Propose(impl.LayoutStereo, impl.LayoutMono, map[string]float64{"L": left, "R": right})
	if err != nil {
		t.Fatalf("Propose(stereo, mono, %.2f/%.2f) failed: %v", left, right, err)
	}
	return set
}

// stereoBlock is a two row block whose left and right rows carry the same
// programme material.
func stereoBlock() [][]float32 {
	return [][]float32{{1, 2, 3}, {1, 2, 3}}
}

// antiPhaseBlock carries equal amplitude rows of opposite sign.
func antiPhaseBlock() [][]float32 {
	return [][]float32{{0.25, -0.25, 0.5}, {-0.25, 0.25, -0.5}}
}

func copyBlock(block [][]float32) [][]float32 {
	out := make([][]float32, len(block))
	for i, row := range block {
		out[i] = append([]float32(nil), row...)
	}
	return out
}

func sameBlock(a, b [][]float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if len(a[i]) != len(b[i]) {
			return false
		}
		for j := range a[i] {
			if a[i][j] != b[i][j] {
				return false
			}
		}
	}
	return true
}

func closeTo(got, want float64) bool {
	return math.Abs(got-want) <= 1e-9
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	configs := []impl.Config{
		{FoldFloor: 0, CenterFloor: 0.5, MaxSmooth: 4},
		{FoldFloor: -0.1, CenterFloor: 0.5, MaxSmooth: 4},
		{FoldFloor: 1.01, CenterFloor: 0.5, MaxSmooth: 4},
		{FoldFloor: 0.5, CenterFloor: 0, MaxSmooth: 4},
		{FoldFloor: 0.5, CenterFloor: -0.2, MaxSmooth: 4},
		{FoldFloor: 0.5, CenterFloor: 1.5, MaxSmooth: 4},
		{FoldFloor: math.NaN(), CenterFloor: 0.5, MaxSmooth: 4},
		{FoldFloor: 0.5, CenterFloor: math.Inf(1), MaxSmooth: 4},
	}
	for i, cfg := range configs {
		d, err := impl.NewDownmixMonoCompat(cfg)
		if !errors.Is(err, impl.ErrWeightInvalid) {
			t.Fatalf("case %d: New error = %v, want ErrWeightInvalid", i, err)
		}
		if d != nil {
			t.Fatalf("case %d: New returned a checker for an invalid config", i)
		}
	}
}

func TestNewAcceptsValidConfigAndIsInactive(t *testing.T) {
	d := mustNew(t)
	if active, ok := d.Active(); ok {
		t.Fatalf("fresh checker reported an active set %+v", active)
	}
	if got := d.Stats(); got != (impl.Stats{}) {
		t.Fatalf("fresh stats = %+v, want zero counters", got)
	}
	if _, err := d.MonoEnergy(stereoBlock()); !errors.Is(err, impl.ErrNoActiveSet) {
		t.Fatalf("MonoEnergy error = %v, want ErrNoActiveSet", err)
	}
}

func TestProposeValidatesChannelTable(t *testing.T) {
	d := mustNew(t)
	cases := []struct {
		label   string
		source  string
		target  string
		weights map[string]float64
	}{
		{"missing channel", impl.LayoutStereo, impl.LayoutMono, map[string]float64{"L": 0.5}},
		{"extra channel", impl.LayoutStereo, impl.LayoutMono, map[string]float64{"L": 0.5, "R": 0.5, "C": 1}},
		{"nan weight", impl.LayoutStereo, impl.LayoutMono, map[string]float64{"L": math.NaN(), "R": 0.5}},
		{"infinite weight", impl.LayoutStereo, impl.LayoutMono, map[string]float64{"L": math.Inf(1), "R": 0.5}},
		{"unknown source", "7.2", impl.LayoutMono, map[string]float64{"L": 0.5, "R": 0.5}},
		{"non mono target", impl.LayoutStereo, impl.LayoutStereo, map[string]float64{"L": 0.5, "R": 0.5}},
		{"nil weights", impl.LayoutStereo, impl.LayoutMono, nil},
	}
	for _, tc := range cases {
		set, err := d.Propose(tc.source, tc.target, tc.weights)
		if !errors.Is(err, impl.ErrWeightInvalid) {
			t.Fatalf("%s: Propose error = %v, want ErrWeightInvalid", tc.label, err)
		}
		if set.ID != "" {
			t.Fatalf("%s: Propose returned a set with id %q", tc.label, set.ID)
		}
	}
	if got := d.Stats().Proposals; got != 0 {
		t.Fatalf("Stats.Proposals = %d after rejected proposals, want 0", got)
	}
}

func TestProposeIsIdempotent(t *testing.T) {
	d := mustNew(t)
	first, err := d.Propose(impl.LayoutStereo, impl.LayoutMono, map[string]float64{"L": 0.5, "R": 0.5})
	if err != nil {
		t.Fatalf("first Propose failed: %v", err)
	}
	second, err := d.Propose(impl.LayoutStereo, impl.LayoutMono, map[string]float64{"R": 0.5, "L": 0.5})
	if err != nil {
		t.Fatalf("repeated Propose failed: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("repeated candidate ids differ: %q then %q", first.ID, second.ID)
	}
	if first.Source != impl.LayoutStereo || first.Target != impl.LayoutMono {
		t.Fatalf("candidate layout = %s -> %s, want stereo -> mono", first.Source, first.Target)
	}
	if !closeTo(second.Weights["L"], 0.5) || !closeTo(second.Weights["R"], 0.5) {
		t.Fatalf("repeated candidate weights = %+v, want L=0.5 R=0.5", second.Weights)
	}
	if active, ok := d.Active(); ok {
		t.Fatalf("Propose adopted %+v; it must leave the active set untouched", active)
	}
	if got := d.Stats().Proposals; got != 1 {
		t.Fatalf("Stats.Proposals = %d, want 1 for one candidate", got)
	}
}

func TestCheckComputesFoldReport(t *testing.T) {
	d := mustNew(t)
	set := stereoSet(t, d, 0.5, 0.5)
	report, err := d.Check(set, stereoBlock())
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !closeTo(report.MonoEnergy, 14) {
		t.Fatalf("MonoEnergy = %.6f, want 14", report.MonoEnergy)
	}
	if !closeTo(report.InputEnergy, 28) {
		t.Fatalf("InputEnergy = %.6f, want 28", report.InputEnergy)
	}
	if !closeTo(report.FoldRatio, 0.5) {
		t.Fatalf("FoldRatio = %.6f, want 0.5", report.FoldRatio)
	}
	if !report.Pass {
		t.Fatalf("Pass = false for a fold ratio at the floor: %+v", report)
	}
	if got := d.Stats().Checks; got != 1 {
		t.Fatalf("Stats.Checks = %d, want 1", got)
	}
}

func TestCheckRejectsBadBlockShape(t *testing.T) {
	d := mustNew(t)
	set := stereoSet(t, d, 0.5, 0.5)
	blocks := [][][]float32{
		nil,
		{{}},
		{},
	}
	blocks = append(blocks,
		[][]float32{{1, 2, 3}},
		[][]float32{{1, 2, 3}, {1, 2, 3}, {1, 2, 3}},
		[][]float32{{1, 2, 3}, {4, 5}},
		[][]float32{{}, {1, 2}},
	)
	for i, block := range blocks {
		if _, err := d.Check(set, block); !errors.Is(err, impl.ErrLayoutMismatch) {
			t.Fatalf("block %d: Check error = %v, want ErrLayoutMismatch", i, err)
		}
	}
}

func TestCheckAntiPhaseBelowFloor(t *testing.T) {
	d := mustNew(t)
	set := stereoSet(t, d, 0.5, 0.5)
	block := antiPhaseBlock()
	before := copyBlock(block)
	report, err := d.Check(set, block)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if report.Pass {
		t.Fatalf("anti-phase block passed the fold check: %+v", report)
	}
	if report.FoldRatio > 1e-6 {
		t.Fatalf("anti-phase FoldRatio = %.9f, want approximately zero", report.FoldRatio)
	}
	if err := d.Adopt(set); !errors.Is(err, impl.ErrFoldBelowFloor) {
		t.Fatalf("Adopt error = %v, want ErrFoldBelowFloor", err)
	}
	if _, ok := d.Active(); ok {
		t.Fatal("Active reported a set after the anti-phase candidate was refused")
	}
	if !sameBlock(block, before) {
		t.Fatalf("Check rewrote the input block: before %v, after %v", before, block)
	}
}

func TestAdoptRequiresPassingCheck(t *testing.T) {
	d := mustNew(t)
	set := stereoSet(t, d, 0.5, 0.5)
	if err := d.Adopt(set); !errors.Is(err, impl.ErrFoldBelowFloor) {
		t.Fatalf("Adopt before Check error = %v, want ErrFoldBelowFloor", err)
	}
	if _, err := d.Check(set, antiPhaseBlock()); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if err := d.Adopt(set); !errors.Is(err, impl.ErrFoldBelowFloor) {
		t.Fatalf("Adopt of a failing check error = %v, want ErrFoldBelowFloor", err)
	}
	if _, ok := d.Active(); ok {
		t.Fatal("Active reported a set after a failing fold check")
	}
}

func TestAdoptKeepsOldWeightsOnFailure(t *testing.T) {
	d := mustNew(t)
	oldSet := stereoSet(t, d, 0.5, 0.5)
	if _, err := d.Check(oldSet, stereoBlock()); err != nil {
		t.Fatalf("Check of the first set failed: %v", err)
	}
	if err := d.Adopt(oldSet); err != nil {
		t.Fatalf("Adopt of the first set failed: %v", err)
	}
	badSet := stereoSet(t, d, 0.6, 0.4)
	if _, err := d.Check(badSet, antiPhaseBlock()); err != nil {
		t.Fatalf("Check of the anti-phase set failed: %v", err)
	}
	if err := d.Adopt(badSet); !errors.Is(err, impl.ErrFoldBelowFloor) {
		t.Fatalf("Adopt of the failing set error = %v, want ErrFoldBelowFloor", err)
	}
	current, ok := d.Active()
	if !ok {
		t.Fatal("Active lost the previous weight set after a refused adoption")
	}
	if current.ID != oldSet.ID {
		t.Fatalf("Active id = %q, want the previous set %q", current.ID, oldSet.ID)
	}
	energy, err := d.MonoEnergy(stereoBlock())
	if err != nil {
		t.Fatalf("MonoEnergy after refused adoption failed: %v", err)
	}
	if !closeTo(energy, 14) {
		t.Fatalf("MonoEnergy after refused adoption = %.6f, want 14 from the old weights", energy)
	}
}

func TestRejectIsIdempotentAndGuardsActive(t *testing.T) {
	d := mustNew(t)
	activeSet := stereoSet(t, d, 0.5, 0.5)
	if _, err := d.Check(activeSet, stereoBlock()); err != nil {
		t.Fatalf("Check of the active set failed: %v", err)
	}
	if err := d.Adopt(activeSet); err != nil {
		t.Fatalf("Adopt of the active set failed: %v", err)
	}
	candidate := stereoSet(t, d, 0.8, 0.6)
	if _, err := d.Check(candidate, stereoBlock()); err != nil {
		t.Fatalf("Check of the candidate failed: %v", err)
	}
	if err := d.Reject(candidate); err != nil {
		t.Fatalf("first Reject failed: %v", err)
	}
	if err := d.Reject(candidate); err != nil {
		t.Fatalf("repeated Reject failed: %v", err)
	}
	if got := d.Stats().Rejected; got != 1 {
		t.Fatalf("Stats.Rejected = %d, want 1 for one rejected candidate", got)
	}
	if err := d.Adopt(candidate); !errors.Is(err, impl.ErrWeightInvalid) {
		t.Fatalf("Adopt of a rejected candidate error = %v, want ErrWeightInvalid", err)
	}
	if err := d.Reject(activeSet); !errors.Is(err, impl.ErrWeightInvalid) {
		t.Fatalf("Reject of the active set error = %v, want ErrWeightInvalid", err)
	}
	current, ok := d.Active()
	if !ok || current.ID != activeSet.ID {
		t.Fatalf("Active = %+v, want the untouched set %q", current, activeSet.ID)
	}
}

func TestSmoothRangeValidation(t *testing.T) {
	d := mustNew(t)
	if err := d.Smooth(1); !errors.Is(err, impl.ErrNoActiveSet) {
		t.Fatalf("Smooth without an active set error = %v, want ErrNoActiveSet", err)
	}
	set := stereoSet(t, d, 0.5, 0.5)
	if _, err := d.Check(set, stereoBlock()); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if err := d.Adopt(set); err != nil {
		t.Fatalf("Adopt failed: %v", err)
	}
	if err := d.Smooth(-1); !errors.Is(err, impl.ErrSmoothRange) {
		t.Fatalf("Smooth(-1) error = %v, want ErrSmoothRange", err)
	}
	if err := d.Smooth(testConfig().MaxSmooth + 1); !errors.Is(err, impl.ErrSmoothRange) {
		t.Fatalf("Smooth above the limit error = %v, want ErrSmoothRange", err)
	}
	if err := d.Smooth(testConfig().MaxSmooth); err != nil {
		t.Fatalf("Smooth at the limit failed: %v", err)
	}
	if got := d.Stats().Smooths; got != 1 {
		t.Fatalf("Stats.Smooths = %d, want 1 for one accepted span", got)
	}
}

func TestMonoEnergyUsesActiveWeights(t *testing.T) {
	d := mustNew(t)
	if _, err := d.MonoEnergy(stereoBlock()); !errors.Is(err, impl.ErrNoActiveSet) {
		t.Fatalf("MonoEnergy without an active set error = %v, want ErrNoActiveSet", err)
	}
	set := stereoSet(t, d, 0.8, 0.6)
	if _, err := d.Check(set, stereoBlock()); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if err := d.Adopt(set); err != nil {
		t.Fatalf("Adopt failed: %v", err)
	}
	energy, err := d.MonoEnergy(stereoBlock())
	if err != nil {
		t.Fatalf("MonoEnergy failed: %v", err)
	}
	const want = 1.4 * 1.4 * 14
	if !closeTo(energy, want) {
		t.Fatalf("MonoEnergy = %.6f, want %.6f", energy, want)
	}
	if _, err := d.MonoEnergy([][]float32{{1, 2, 3}}); !errors.Is(err, impl.ErrLayoutMismatch) {
		t.Fatalf("MonoEnergy wrong shape error = %v, want ErrLayoutMismatch", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	d := mustNew(t)
	first := stereoSet(t, d, 0.5, 0.5)
	if _, err := d.Check(first, stereoBlock()); err != nil {
		t.Fatalf("Check of the first set failed: %v", err)
	}
	if err := d.Adopt(first); err != nil {
		t.Fatalf("Adopt of the first set failed: %v", err)
	}
	second := stereoSet(t, d, 0.8, 0.6)
	if _, err := d.Check(second, stereoBlock()); err != nil {
		t.Fatalf("Check of the second set failed: %v", err)
	}
	if err := d.Adopt(second); err != nil {
		t.Fatalf("Adopt of the second set failed: %v", err)
	}
	if err := d.Smooth(3); err != nil {
		t.Fatalf("Smooth failed: %v", err)
	}
	snapshot, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if !snapshot.HasActive {
		t.Fatal("snapshot reports no active set")
	}
	if snapshot.Smooth.Span != 3 || snapshot.Smooth.Step != 1 || !snapshot.Smooth.Ramping {
		t.Fatalf("snapshot smooth progress = %+v, want span 3 step 1 ramping", snapshot.Smooth)
	}
	before, err := d.MonoEnergy(stereoBlock())
	if err != nil {
		t.Fatalf("MonoEnergy before restore failed: %v", err)
	}
	if err := d.Smooth(3); err != nil {
		t.Fatalf("second Smooth failed: %v", err)
	}
	if err := d.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after, err := d.MonoEnergy(stereoBlock())
	if err != nil {
		t.Fatalf("MonoEnergy after restore failed: %v", err)
	}
	if !closeTo(before, after) {
		t.Fatalf("MonoEnergy changed across snapshot round trip: %.9f then %.9f", before, after)
	}
	active, ok := d.Active()
	if !ok || active.ID != second.ID {
		t.Fatalf("Active after restore = %+v, want %q", active, second.ID)
	}
	if !closeTo(active.Weights["L"], 0.8) || !closeTo(active.Weights["R"], 0.6) {
		t.Fatalf("active weights after restore = %+v, want L=0.8 R=0.6", active.Weights)
	}
	if got := d.Stats(); got != snapshot.Stats {
		t.Fatalf("Stats after restore = %+v, want snapshot stats %+v", got, snapshot.Stats)
	}
	if err := d.Restore(snapshot); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	again, err := d.MonoEnergy(stereoBlock())
	if err != nil {
		t.Fatalf("MonoEnergy after repeated restore failed: %v", err)
	}
	if !closeTo(again, before) {
		t.Fatalf("repeated Restore changed the fold energy: %.9f then %.9f", before, again)
	}
}

func TestRestoreRejectsInvalidSnapshotAndIsIdempotent(t *testing.T) {
	d := mustNew(t)
	set := stereoSet(t, d, 0.5, 0.5)
	if _, err := d.Check(set, stereoBlock()); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if err := d.Adopt(set); err != nil {
		t.Fatalf("Adopt failed: %v", err)
	}
	snapshot, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := d.Restore(impl.Snapshot{}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a zero snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	wrongVersion := snapshot
	wrongVersion.Version = impl.SnapshotVersion + 1
	if err := d.Restore(wrongVersion); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a future snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if err := d.Restore(snapshot); err != nil {
		t.Fatalf("Restore of a valid snapshot failed: %v", err)
	}
	if err := d.Restore(snapshot); err != nil {
		t.Fatalf("repeated Restore of a valid snapshot failed: %v", err)
	}
	active, ok := d.Active()
	if !ok || active.ID != set.ID {
		t.Fatalf("Active after repeated restore = %+v, want %q", active, set.ID)
	}
}

func TestConcurrentAdoptKeepsSingleActive(t *testing.T) {
	d := mustNew(t)
	pairs := [][2]float64{
		{0.5, 0.5},
		{0.6, 0.5},
		{0.7, 0.5},
		{0.5, 0.6},
		{0.5, 0.7},
		{0.55, 0.55},
	}
	sets := make([]impl.WeightSet, len(pairs))
	expected := make(map[string][2]float64, len(pairs))
	for i, pair := range pairs {
		set := stereoSet(t, d, pair[0], pair[1])
		if _, err := d.Check(set, stereoBlock()); err != nil {
			t.Fatalf("Check of set %d failed: %v", i, err)
		}
		sets[i] = set
		expected[set.ID] = pair
	}
	start := make(chan struct{})
	errs := make(chan error, len(sets))
	var wg sync.WaitGroup
	for i := range sets {
		set := sets[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- d.Adopt(set)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Adopt failed: %v", err)
		}
	}
	if got := d.Stats().Adopted; got != len(sets) {
		t.Fatalf("Stats.Adopted = %d, want %d", got, len(sets))
	}
	active, ok := d.Active()
	if !ok {
		t.Fatal("no active set after concurrent adoptions")
	}
	pair, ok := expected[active.ID]
	if !ok {
		t.Fatalf("active set %q is not one of the adopted candidates", active.ID)
	}
	if !closeTo(active.Weights["L"], pair[0]) || !closeTo(active.Weights["R"], pair[1]) {
		t.Fatalf("active weights = %+v, want the pair %.2f/%.2f", active.Weights, pair[0], pair[1])
	}
}
