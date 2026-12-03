package task

import (
	"errors"
	"math"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-11"
)

// tone builds one deterministic sine block; the sample count is the window
// length and cycles fixes how many periods the window holds.
func tone(n int, cycles, amp float64) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = float32(amp * math.Sin(2*math.Pi*cycles*float64(i)/float64(n)))
	}
	return out
}

// inverted returns the opposite polarity copy of one block row.
func inverted(samples []float32) []float32 {
	out := make([]float32, len(samples))
	for i, v := range samples {
		out[i] = -v
	}
	return out
}

// surroundBlock is a four channel block whose left, right and centre carry
// the same front signal while the surround channel carries it inverted.
func surroundBlock(n int) [][]float32 {
	front := tone(n, 1, 0.5)
	return [][]float32{front, front, front, inverted(front)}
}

func newGuard(t *testing.T, cfg impl.Config) *impl.DownmixPolarityGuard {
	t.Helper()
	g := impl.NewDownmixPolarityGuard(cfg)
	if g == nil {
		t.Fatal("NewDownmixPolarityGuard returned nil")
	}
	return g
}

func mustConfigure(t *testing.T, g *impl.DownmixPolarityGuard, layout string, channels []string) {
	t.Helper()
	if err := g.Configure(layout, channels); err != nil {
		t.Fatalf("Configure(%q, %v) failed: %v", layout, channels, err)
	}
}

func mustAnalyze(t *testing.T, g *impl.DownmixPolarityGuard, block [][]float32) []impl.PairReport {
	t.Helper()
	reports, err := g.Analyze(block)
	if err != nil {
		t.Fatalf("Analyze of a %d row block failed: %v", len(block), err)
	}
	return reports
}

// pairCoherence looks one pair up in a report list; the pair is symmetric.
func pairCoherence(t *testing.T, reports []impl.PairReport, a, b string) float64 {
	t.Helper()
	for _, report := range reports {
		if (report.A == a && report.B == b) || (report.A == b && report.B == a) {
			return report.Coherence
		}
	}
	t.Fatalf("pair report for %s/%s is missing", a, b)
	return 0
}

func TestConfigureRequiredBeforeAnyMeasurement(t *testing.T) {
	g := newGuard(t, impl.Config{})
	one := [][]float32{tone(32, 1, 0.5)}
	if _, err := g.Analyze(one); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Analyze before Configure error = %v, want ErrLayoutUnknown", err)
	}
	if _, err := g.Decide("L"); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Decide before Configure error = %v, want ErrLayoutUnknown", err)
	}
	if _, err := g.MonoFoldEnergy(one); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("MonoFoldEnergy before Configure error = %v, want ErrLayoutUnknown", err)
	}
	if err := g.Apply("L"); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Apply before Configure error = %v, want ErrLayoutUnknown", err)
	}

	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	reports := mustAnalyze(t, g, surroundBlock(64))
	if len(reports) != 6 {
		t.Fatalf("Analyze on four channels returned %d pair reports, want 6", len(reports))
	}
	if stats := g.Stats(); stats.Layout != "5.1" || stats.Channels != 4 {
		t.Fatalf("Stats after Configure = %+v, want layout 5.1 with four channels", stats)
	}
}

func TestConfigureRejectsBlankAndDuplicateChannels(t *testing.T) {
	g := newGuard(t, impl.Config{})
	if err := g.Configure("", []string{"L", "R"}); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Configure with a blank layout error = %v, want ErrLayoutUnknown", err)
	}
	if err := g.Configure("5.1", nil); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("Configure with no channels error = %v, want ErrChannelUnknown", err)
	}
	if err := g.Configure("5.1", []string{"L", "L"}); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("Configure with a duplicate channel error = %v, want ErrChannelUnknown", err)
	}
	if err := g.Configure("5.1", []string{"L", ""}); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("Configure with a blank channel name error = %v, want ErrChannelUnknown", err)
	}
	if _, err := g.Analyze([][]float32{tone(32, 1, 0.5)}); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Analyze after a rejected Configure error = %v, want ErrLayoutUnknown", err)
	}
	if stats := g.Stats(); stats.Channels != 0 {
		t.Fatalf("Stats after a rejected Configure = %+v, want no channels", stats)
	}
}

func TestAnalyzeRequiresRegisteredLayoutRows(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C"})
	short := [][]float32{tone(32, 1, 0.5), tone(32, 1, 0.5)}
	if _, err := g.Analyze(short); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Analyze with two rows for three channels error = %v, want ErrLayoutUnknown", err)
	}
	if _, err := g.Decide("LS"); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("Decide on an unknown channel error = %v, want ErrChannelUnknown", err)
	}
	if _, err := g.MonoFoldEnergy(short); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("MonoFoldEnergy with two rows for three channels error = %v, want ErrLayoutUnknown", err)
	}

	full := [][]float32{tone(64, 1, 0.5), tone(64, 2, 0.4), tone(64, 3, 0.4)}
	reports := mustAnalyze(t, g, full)
	if len(reports) != 3 {
		t.Fatalf("Analyze on three channels returned %d pair reports, want 3", len(reports))
	}
	if _, err := g.Decide("LS"); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("Decide after a valid Analyze error = %v, want ErrChannelUnknown", err)
	}
}

func TestAnalyzeReportsNormalizedDeterministicPairs(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	block := surroundBlock(64)
	first := mustAnalyze(t, g, block)
	if len(first) != 6 {
		t.Fatalf("Analyze returned %d pair reports, want 6", len(first))
	}
	for _, report := range first {
		if report.Layout != "5.1" {
			t.Fatalf("pair report layout = %q, want 5.1", report.Layout)
		}
		if report.Coherence > 1 || report.Coherence < -1 {
			t.Fatalf("pair %s/%s coherence = %v, want it inside [-1, 1]", report.A, report.B, report.Coherence)
		}
		if report.A == "" || report.B == "" || report.A == report.B {
			t.Fatalf("pair report %+v does not name two distinct channels", report)
		}
	}
	if got := pairCoherence(t, first, "L", "R"); math.Abs(got-1) > 1e-6 {
		t.Fatalf("coherence(L, R) = %v, want 1", got)
	}
	if got := pairCoherence(t, first, "L", "LS"); math.Abs(got+1) > 1e-6 {
		t.Fatalf("coherence(L, LS) = %v, want -1", got)
	}

	second := mustAnalyze(t, g, block)
	if len(second) != len(first) {
		t.Fatalf("repeated Analyze returned %d pair reports, want %d", len(second), len(first))
	}
	for i := range first {
		if second[i] != first[i] {
			t.Fatalf("repeated Analyze changed report %d: %+v then %+v", i, first[i], second[i])
		}
	}
}

func TestInvertedSurroundIsMarkedForFlip(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	mustAnalyze(t, g, surroundBlock(64))

	mark, err := g.Decide("LS")
	if err != nil {
		t.Fatalf("Decide(LS) on an inverted surround channel failed: %v", err)
	}
	if mark.Channel != "LS" || mark.Mark != impl.MarkInvert {
		t.Fatalf("Decide(LS) = %+v, want the channel marked %q", mark, impl.MarkInvert)
	}
	if mark.Samples != 1 {
		t.Fatalf("Decide(LS) samples = %d, want 1", mark.Samples)
	}
	if mark.Coherence > -0.99 {
		t.Fatalf("Decide(LS) coherence = %v, want close to -1", mark.Coherence)
	}

	again, err := g.Decide("LS")
	if err != nil {
		t.Fatalf("repeated Decide(LS) failed: %v", err)
	}
	if again.Mark != impl.MarkInvert || again.Channel != "LS" {
		t.Fatalf("repeated Decide(LS) = %+v, want the same %q mark", again, impl.MarkInvert)
	}

	applied := 0
	for _, m := range g.Marks() {
		if m.Channel == "LS" && m.Mark != impl.MarkInvert {
			t.Fatalf("Marks reports LS as %q, want %q", m.Mark, impl.MarkInvert)
		}
		if m.Mark == impl.MarkApplied {
			applied++
		}
	}
	if applied != 0 {
		t.Fatalf("Marks reports %d applied channels before Apply, want 0", applied)
	}
}

func TestApplyFlipsOnceAndRejectsSecondApply(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	mustAnalyze(t, g, surroundBlock(64))
	if _, err := g.Decide("LS"); err != nil {
		t.Fatalf("Decide(LS) failed: %v", err)
	}

	if err := g.Apply("LS"); err != nil {
		t.Fatalf("Apply(LS) failed: %v", err)
	}
	if err := g.Apply("LS"); !errors.Is(err, impl.ErrAlreadyApplied) {
		t.Fatalf("second Apply(LS) error = %v, want ErrAlreadyApplied", err)
	}
	if err := g.Revert("L"); !errors.Is(err, impl.ErrNotApplied) {
		t.Fatalf("Revert(L) on a channel that was never flipped error = %v, want ErrNotApplied", err)
	}
	if err := g.Revert("LS"); err != nil {
		t.Fatalf("Revert(LS) failed: %v", err)
	}
	if err := g.Revert("LS"); !errors.Is(err, impl.ErrNotApplied) {
		t.Fatalf("second Revert(LS) error = %v, want ErrNotApplied", err)
	}
	if err := g.Apply("LS"); err != nil {
		t.Fatalf("Apply(LS) after Revert failed: %v", err)
	}
	if stats := g.Stats(); stats.Applied != 1 {
		t.Fatalf("Stats applied = %d, want 1", stats.Applied)
	}
}

func TestLowCoherenceKeepsPolarity(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C"})
	mustAnalyze(t, g, [][]float32{tone(64, 1, 0.5), tone(64, 2, 0.4), tone(64, 3, 0.4)})

	mark, err := g.Decide("R")
	if !errors.Is(err, impl.ErrCoherenceLow) {
		t.Fatalf("Decide(R) on unrelated channels error = %v, want ErrCoherenceLow", err)
	}
	if mark.Mark != impl.MarkHold || mark.Channel != "R" {
		t.Fatalf("Decide(R) = %+v, want the channel held", mark)
	}
	if math.Abs(mark.Coherence) > 1e-4 {
		t.Fatalf("Decide(R) coherence = %v, want close to 0", mark.Coherence)
	}
	if err := g.Apply("R"); !errors.Is(err, impl.ErrNotApplied) {
		t.Fatalf("Apply(R) without coherent evidence error = %v, want ErrNotApplied", err)
	}
}

func TestCoherenceFloorIsHardGate(t *testing.T) {
	const n = 64
	front := tone(n, 1, 0.5)
	mixed := make([]float32, n)
	for i := range mixed {
		mixed[i] = float32(-0.7*float64(front[i]) + 0.5*math.Sqrt(1-0.49)*math.Cos(2*math.Pi*float64(i)/float64(n)))
	}
	block := [][]float32{front, mixed}

	loose := newGuard(t, impl.Config{CoherenceFloor: 0.5, MonoFoldFloor: 0.001})
	mustConfigure(t, loose, "5.1", []string{"L", "C"})
	mustAnalyze(t, loose, block)
	mark, err := loose.Decide("C")
	if err != nil {
		t.Fatalf("Decide(C) with a 0.5 floor failed: %v", err)
	}
	if mark.Mark != impl.MarkInvert {
		t.Fatalf("Decide(C) mark = %q, want %q", mark.Mark, impl.MarkInvert)
	}
	if math.Abs(mark.Coherence+0.7) > 0.01 {
		t.Fatalf("Decide(C) coherence = %v, want close to -0.7", mark.Coherence)
	}

	strict := newGuard(t, impl.Config{CoherenceFloor: 0.9, MonoFoldFloor: 0.001})
	mustConfigure(t, strict, "5.1", []string{"L", "C"})
	mustAnalyze(t, strict, block)
	if _, err := strict.Decide("C"); !errors.Is(err, impl.ErrCoherenceLow) {
		t.Fatalf("Decide(C) with a 0.9 floor error = %v, want ErrCoherenceLow", err)
	}
	if err := strict.Apply("C"); !errors.Is(err, impl.ErrNotApplied) {
		t.Fatalf("Apply(C) below the floor error = %v, want ErrNotApplied", err)
	}
}

func TestMonoFoldBelowFloorRefusesFlip(t *testing.T) {
	g := newGuard(t, impl.Config{CoherenceFloor: 0.5, MonoFoldFloor: 0.01})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	quiet := tone(64, 1, 0.001)
	mustAnalyze(t, g, [][]float32{quiet, quiet, quiet, inverted(quiet)})

	mark, err := g.Decide("LS")
	if !errors.Is(err, impl.ErrMonoFoldLow) {
		t.Fatalf("Decide(LS) on a quiet block error = %v, want ErrMonoFoldLow", err)
	}
	if mark.Mark != impl.MarkReview {
		t.Fatalf("Decide(LS) mark = %q, want %q", mark.Mark, impl.MarkReview)
	}
	if mark.FoldPass {
		t.Fatalf("Decide(LS) fold energy = %v passed the 0.01 floor", mark.FoldEnergy)
	}
	if err := g.Apply("LS"); !errors.Is(err, impl.ErrNotApplied) {
		t.Fatalf("Apply(LS) after the refused fold error = %v, want ErrNotApplied", err)
	}
	if stats := g.Stats(); stats.Reviews != 1 {
		t.Fatalf("Stats reviews = %d, want 1", stats.Reviews)
	}
}

func TestMinimumSampleBlocksBeforeDecision(t *testing.T) {
	g := newGuard(t, impl.Config{CoherenceFloor: 0.5, MonoFoldFloor: 0.001, MinSampleBlocks: 3})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	block := surroundBlock(64)

	mustAnalyze(t, g, block)
	if _, err := g.Decide("LS"); !errors.Is(err, impl.ErrCoherenceLow) {
		t.Fatalf("Decide(LS) after one block error = %v, want ErrCoherenceLow", err)
	}
	mustAnalyze(t, g, block)
	mustAnalyze(t, g, block)
	mark, err := g.Decide("LS")
	if err != nil {
		t.Fatalf("Decide(LS) after three blocks failed: %v", err)
	}
	if mark.Mark != impl.MarkInvert || mark.Samples != 3 {
		t.Fatalf("Decide(LS) = %+v, want the %q mark over three samples", mark, impl.MarkInvert)
	}
	if stats := g.Stats(); stats.Blocks != 3 || stats.Sampled != 4 {
		t.Fatalf("Stats after three blocks = %+v, want 3 blocks and 4 sampled channels", stats)
	}
}

func TestLayoutChangeInvalidatesOldMarks(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	mustAnalyze(t, g, surroundBlock(64))
	if _, err := g.Decide("LS"); err != nil {
		t.Fatalf("Decide(LS) failed: %v", err)
	}
	if err := g.Apply("LS"); err != nil {
		t.Fatalf("Apply(LS) failed: %v", err)
	}

	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS", "RS"})
	if err := g.Apply("LS"); !errors.Is(err, impl.ErrNotApplied) {
		t.Fatalf("Apply(LS) after the layout change error = %v, want ErrNotApplied", err)
	}
	if _, err := g.Decide("LS"); !errors.Is(err, impl.ErrCoherenceLow) {
		t.Fatalf("Decide(LS) after the layout change error = %v, want ErrCoherenceLow", err)
	}
	if stats := g.Stats(); stats.Blocks != 0 || stats.Applied != 0 {
		t.Fatalf("Stats after the layout change = %+v, want no blocks and no applied channel", stats)
	}

	front := tone(64, 1, 0.5)
	mustAnalyze(t, g, [][]float32{front, front, front, inverted(front), inverted(front)})
	mark, err := g.Decide("LS")
	if err != nil {
		t.Fatalf("Decide(LS) after re-sampling the new layout failed: %v", err)
	}
	if mark.Mark != impl.MarkInvert {
		t.Fatalf("Decide(LS) after re-sampling = %q, want %q", mark.Mark, impl.MarkInvert)
	}
}

func TestMarksFollowChannelIdentityAfterReorder(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	mustAnalyze(t, g, surroundBlock(64))
	if _, err := g.Decide("LS"); err != nil {
		t.Fatalf("Decide(LS) failed: %v", err)
	}
	if err := g.Apply("LS"); err != nil {
		t.Fatalf("Apply(LS) failed: %v", err)
	}
	before := g.Marks()
	if len(before) != 4 {
		t.Fatalf("Marks before the reorder returned %d entries, want 4", len(before))
	}

	mustConfigure(t, g, "5.1", []string{"LS", "C", "R", "L"})
	after := g.Marks()
	if len(after) != len(before) {
		t.Fatalf("Marks after the reorder returned %d entries, want %d", len(after), len(before))
	}
	for i := range before {
		if after[i] != before[i] {
			t.Fatalf("mark %d changed across the reorder: %+v then %+v", i, before[i], after[i])
		}
	}
	applied := 0
	for _, m := range after {
		if m.Mark != impl.MarkApplied {
			continue
		}
		applied++
		if m.Channel != "LS" {
			t.Fatalf("the applied mark moved to channel %q after the reorder, want LS", m.Channel)
		}
	}
	if applied != 1 {
		t.Fatalf("Marks after the reorder reports %d applied channels, want 1", applied)
	}
	if err := g.Apply("LS"); !errors.Is(err, impl.ErrAlreadyApplied) {
		t.Fatalf("Apply(LS) after the reorder error = %v, want ErrAlreadyApplied", err)
	}
}

func TestMonoFoldEnergyOfBlockIsStable(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	block := surroundBlock(64)

	first, err := g.MonoFoldEnergy(block)
	if err != nil {
		t.Fatalf("MonoFoldEnergy failed: %v", err)
	}
	second, err := g.MonoFoldEnergy(block)
	if err != nil {
		t.Fatalf("repeated MonoFoldEnergy failed: %v", err)
	}
	if first != second {
		t.Fatalf("MonoFoldEnergy changed between calls: %v then %v", first, second)
	}
	if first <= 0 {
		t.Fatalf("MonoFoldEnergy = %v, want a positive fold energy", first)
	}
	if _, err := g.MonoFoldEnergy([][]float32{tone(64, 1, 0.5)}); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("MonoFoldEnergy with one row for four channels error = %v, want ErrLayoutUnknown", err)
	}
	empty := [][]float32{tone(64, 1, 0.5), tone(64, 1, 0.5), tone(64, 1, 0.5), {}}
	if _, err := g.MonoFoldEnergy(empty); !errors.Is(err, impl.ErrCoherenceLow) {
		t.Fatalf("MonoFoldEnergy of a block without samples error = %v, want ErrCoherenceLow", err)
	}
}

func TestSnapshotRestoreKeepsMeasurementsAndMarks(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	mustAnalyze(t, g, surroundBlock(64))
	if _, err := g.Decide("LS"); err != nil {
		t.Fatalf("Decide(LS) failed: %v", err)
	}
	if err := g.Apply("LS"); err != nil {
		t.Fatalf("Apply(LS) failed: %v", err)
	}
	before := g.Marks()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newGuard(t, impl.Config{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := restored.Marks()
	if len(after) != len(before) {
		t.Fatalf("restored Marks returned %d entries, want %d", len(after), len(before))
	}
	for i := range before {
		if after[i] != before[i] {
			t.Fatalf("restored mark %d = %+v, want %+v", i, after[i], before[i])
		}
	}
	mark, err := restored.Decide("LS")
	if err != nil {
		t.Fatalf("Decide(LS) on the restored guard failed: %v", err)
	}
	if mark.Mark != impl.MarkApplied {
		t.Fatalf("Decide(LS) on the restored guard = %q, want %q", mark.Mark, impl.MarkApplied)
	}
	if err := restored.Revert("LS"); err != nil {
		t.Fatalf("Revert(LS) on the restored guard failed: %v", err)
	}
	if err := restored.Apply("LS"); err != nil {
		t.Fatalf("Apply(LS) on the restored guard failed: %v", err)
	}

	kept := restored.Marks()
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	remaining := restored.Marks()
	if len(remaining) != len(kept) {
		t.Fatalf("Marks after the rejected Restore returned %d entries, want %d", len(remaining), len(kept))
	}
	for i := range kept {
		if remaining[i] != kept[i] {
			t.Fatalf("rejected Restore changed mark %d: %+v then %+v", i, kept[i], remaining[i])
		}
	}
}

func TestConcurrentMarksNeverHalfApplied(t *testing.T) {
	g := newGuard(t, impl.Config{})
	mustConfigure(t, g, "5.1", []string{"L", "R", "C", "LS"})
	mustAnalyze(t, g, surroundBlock(64))
	if _, err := g.Decide("LS"); err != nil {
		t.Fatalf("Decide(LS) failed: %v", err)
	}

	const readers = 8
	const loops = 120
	start := make(chan struct{})
	out := make(chan []impl.PolarityMark, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				out <- g.Marks()
				runtime.Gosched()
			}
		}()
	}
	close(start)
	for k := 0; k < 200; k++ {
		if err := g.Apply("LS"); err != nil {
			t.Fatalf("Apply(LS) in round %d failed: %v", k, err)
		}
		if err := g.Revert("LS"); err != nil {
			t.Fatalf("Revert(LS) in round %d failed: %v", k, err)
		}
	}
	wg.Wait()
	close(out)

	seen := 0
	for marks := range out {
		seen++
		if len(marks) != 4 {
			t.Fatalf("Marks returned %d entries during a flip, want 4", len(marks))
		}
		found := false
		for _, m := range marks {
			if m.Channel != "LS" {
				continue
			}
			found = true
			if m.Mark != impl.MarkInvert && m.Mark != impl.MarkApplied {
				t.Fatalf("Marks reports LS as %q during a flip, want %q or %q", m.Mark, impl.MarkInvert, impl.MarkApplied)
			}
		}
		if !found {
			t.Fatal("Marks lost the LS channel during a flip")
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d mark sets, want %d", seen, readers*loops)
	}
}
