package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-13"
)

// near reports whether two measurements agree within the rounding tolerance
// used across the cases.
func near(got, want float64) bool {
	return math.Abs(got-want) <= 1e-5
}

// lfeConfig builds a configuration with the lfe row first and a peak ceiling
// that most fixtures stay under.
func lfeConfig(cutoff int, gain float64) impl.Config {
	return impl.Config{LfeChannel: 0, PeakLimit: 2, CutoffHz: cutoff, GainDB: gain}
}

// lfeIsolator builds an isolator and stops the case when the constructor
// hands back nothing usable.
func lfeIsolator(t *testing.T, cfg impl.Config) *impl.DownmixLfeIsolator {
	t.Helper()
	d := impl.NewDownmixLfeIsolator(cfg)
	if d == nil {
		t.Fatal("NewDownmixLfeIsolator returned nil")
	}
	return d
}

// constantRow builds a row of one repeated sample.
func constantRow(value float32, n int) []float32 {
	row := make([]float32, n)
	for i := range row {
		row[i] = value
	}
	return row
}

// lfeBlock builds a block whose first row is the lfe channel followed by the
// main rows.
func lfeBlock(lfe []float32, mains ...[]float32) [][]float32 {
	block := make([][]float32, 0, len(mains)+1)
	block = append(block, append([]float32(nil), lfe...))
	for _, row := range mains {
		block = append(block, append([]float32(nil), row...))
	}
	return block
}

// copyRows makes a deep copy of a block so a case can prove the input was not
// rewritten.
func copyRows(block [][]float32) [][]float32 {
	out := make([][]float32, len(block))
	for i, row := range block {
		out[i] = append([]float32(nil), row...)
	}
	return out
}

func sameSamples(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameRows(a, b [][]float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameSamples(a[i], b[i]) {
			return false
		}
	}
	return true
}

func TestConfigureRangeChecks(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(500, 0))
	if err := d.Configure(20, -24); err != nil {
		t.Fatalf("Configure(20, -24) error = %v, want nil", err)
	}
	if err := d.Configure(500, 0); err != nil {
		t.Fatalf("Configure(500, 0) error = %v, want nil", err)
	}
	for _, cutoff := range []int{-1, 0, 19, 501, 900} {
		if err := d.Configure(cutoff, 0); !errors.Is(err, impl.ErrCutoffInvalid) {
			t.Fatalf("Configure(%d, 0) error = %v, want ErrCutoffInvalid", cutoff, err)
		}
	}
	for _, gain := range []float64{-24.5, -40, 0.5, 1, math.NaN(), math.Inf(1)} {
		if err := d.Configure(200, gain); !errors.Is(err, impl.ErrGainInvalid) {
			t.Fatalf("Configure(200, %v) error = %v, want ErrGainInvalid", gain, err)
		}
	}
	if err := d.Configure(10, 5); !errors.Is(err, impl.ErrCutoffInvalid) {
		t.Fatalf("Configure(10, 5) error = %v, want ErrCutoffInvalid", err)
	}
	if err := d.SetGain(-24); err != nil {
		t.Fatalf("SetGain(-24) error = %v, want nil", err)
	}
	if err := d.SetGain(0); err != nil {
		t.Fatalf("SetGain(0) error = %v, want nil", err)
	}
	for _, gain := range []float64{-25, 0.25, math.NaN()} {
		if err := d.SetGain(gain); !errors.Is(err, impl.ErrGainInvalid) {
			t.Fatalf("SetGain(%v) error = %v, want ErrGainInvalid", gain, err)
		}
	}
}

func TestRejectedConfigureKeepsEarlierChange(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(300, -3))
	block := lfeBlock(constantRow(0.25, 4), constantRow(0.5, 4))
	if _, err := d.Split(block); err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	state := d.State()
	if state.CutoffHz != 300 || !near(state.GainDB, -3) {
		t.Fatalf("state after the first Split = %+v, want cutoff 300 gain -3", state)
	}
	if err := d.Configure(400, -6); err != nil {
		t.Fatalf("Configure(400, -6) error = %v, want nil", err)
	}
	if err := d.Configure(900, -10); !errors.Is(err, impl.ErrCutoffInvalid) {
		t.Fatalf("Configure(900, -10) error = %v, want ErrCutoffInvalid", err)
	}
	if err := d.Configure(400, -30); !errors.Is(err, impl.ErrGainInvalid) {
		t.Fatalf("Configure(400, -30) error = %v, want ErrGainInvalid", err)
	}
	if _, err := d.Split(block); err != nil {
		t.Fatalf("second Split failed: %v", err)
	}
	state = d.State()
	if state.CutoffHz != 400 || !near(state.GainDB, -6) {
		t.Fatalf("state after the accepted change = %+v, want cutoff 400 gain -6", state)
	}
}

func TestSplitMirrorsMainAndFiltersLfe(t *testing.T) {
	cfg := impl.Config{LfeChannel: 1, PeakLimit: 2, CutoffHz: 500, GainDB: 0}
	d := lfeIsolator(t, cfg)
	first := []float32{0.1, 0.2, 0.3, 0.4}
	lfe := []float32{1, 1, 1, 1}
	last := []float32{0.1, -0.2, -0.3, -0.4}
	block := [][]float32{first, lfe, last}
	before := copyRows(block)

	split, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	if split.Channel != 1 {
		t.Fatalf("split channel = %d, want 1", split.Channel)
	}
	if split.CutoffHz != 500 {
		t.Fatalf("split cutoff = %d, want 500", split.CutoffHz)
	}
	if len(split.Main) != 2 {
		t.Fatalf("split main rows = %d, want 2", len(split.Main))
	}
	if !sameSamples(split.Main[0], first) || !sameSamples(split.Main[1], last) {
		t.Fatalf("split main = %v, want the block rows without the lfe row", split.Main)
	}
	if !sameSamples(split.Lfe, lfe) {
		t.Fatalf("split lfe = %v, want the steady lfe row %v", split.Lfe, lfe)
	}
	if split.Polarity != impl.PolarityPositive {
		t.Fatalf("split polarity = %q, want %q", split.Polarity, impl.PolarityPositive)
	}
	if !sameRows(block, before) {
		t.Fatalf("Split rewrote the input block: before %v, after %v", before, block)
	}
}

func TestSplitRejectsMissingLfeChannel(t *testing.T) {
	cfg := impl.Config{LfeChannel: 2, PeakLimit: 2, CutoffHz: 500, GainDB: 0}
	d := lfeIsolator(t, cfg)
	short := [][]float32{constantRow(0.1, 4), constantRow(0.2, 4)}
	if _, err := d.Split(short); !errors.Is(err, impl.ErrLfeMissing) {
		t.Fatalf("Split of a block without the lfe row error = %v, want ErrLfeMissing", err)
	}
	if state := d.State(); state.Branch != impl.BranchBypassed {
		t.Fatalf("branch after a missing lfe row = %q, want %q", state.Branch, impl.BranchBypassed)
	}
	if got := d.Stats().LfeMissing; got != 1 {
		t.Fatalf("Stats.LfeMissing = %d, want 1", got)
	}
	zeros := constantRow(0, 4)
	if _, err := d.Blend(zeros, zeros); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("Blend after a bypassed branch error = %v, want ErrStateInvalid", err)
	}
	full := [][]float32{constantRow(0.1, 4), constantRow(0.2, 4), constantRow(0.3, 4)}
	split, err := d.Split(full)
	if err != nil {
		t.Fatalf("Split of a complete block failed: %v", err)
	}
	if split.Channel != 2 {
		t.Fatalf("split channel = %d, want 2", split.Channel)
	}
	if state := d.State(); state.Branch != impl.BranchActive {
		t.Fatalf("branch after a complete split = %q, want %q", state.Branch, impl.BranchActive)
	}
}

func TestSplitIsRepeatableWithoutCarryOver(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(20, 0))
	first := lfeBlock(
		[]float32{0, 0, 0, 0, 1, -1, 1, -1, 1, -1, 1, -1},
		constantRow(0.5, 12),
	)
	other := lfeBlock(constantRow(0.25, 5), constantRow(-0.5, 5))
	beforeFirst := copyRows(first)

	a, err := d.Split(first)
	if err != nil {
		t.Fatalf("first Split failed: %v", err)
	}
	if _, err := d.Split(other); err != nil {
		t.Fatalf("Split of an unrelated block failed: %v", err)
	}
	b, err := d.Split(first)
	if err != nil {
		t.Fatalf("repeated Split failed: %v", err)
	}
	if !sameRows(a.Main, b.Main) || !sameSamples(a.Lfe, b.Lfe) {
		t.Fatalf("repeated Split changed the result: %v then %v", a, b)
	}
	if a.CutoffHz != b.CutoffHz || a.Polarity != b.Polarity {
		t.Fatalf("repeated Split metadata changed: %+v then %+v", a, b)
	}
	if !sameRows(first, beforeFirst) {
		t.Fatalf("Split rewrote the input block: before %v, after %v", beforeFirst, first)
	}
}

func TestSplitLowPassFollowsCutoff(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(500, 0))
	hot := []float32{0, 0, 0, 0, 0, 0, 1, -1, 1, -1, 1, -1, 1, -1, 1, -1}
	block := lfeBlock(hot, constantRow(0.5, 16))

	open, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split at the open cutoff failed: %v", err)
	}
	if peak := d.Peak(open.Lfe); !near(peak, 1) {
		t.Fatalf("branch peak at cutoff 500 = %.6f, want 1", peak)
	}
	if err := d.Configure(20, 0); err != nil {
		t.Fatalf("Configure(20, 0) error = %v, want nil", err)
	}
	closed, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split at the narrow cutoff failed: %v", err)
	}
	if closed.CutoffHz != 20 {
		t.Fatalf("split cutoff = %d, want 20", closed.CutoffHz)
	}
	if peak := d.Peak(closed.Lfe); peak >= 0.2 {
		t.Fatalf("branch peak at cutoff 20 = %.6f, want the alternating row attenuated", peak)
	}
	if sameSamples(open.Lfe, closed.Lfe) {
		t.Fatal("the cutoff change left the branch waveform untouched")
	}
	steady := lfeBlock(constantRow(0.25, 8), constantRow(0.5, 8))
	flat, err := d.Split(steady)
	if err != nil {
		t.Fatalf("Split of a steady row failed: %v", err)
	}
	for i, sample := range flat.Lfe {
		if !near(float64(sample), 0.25) {
			t.Fatalf("steady branch sample %d = %.6f, want 0.25", i, sample)
		}
	}
}

func TestLfeInversionKeepsMainPolarity(t *testing.T) {
	cfg := impl.Config{LfeChannel: 1, PeakLimit: 2, CutoffHz: 500, GainDB: 0}
	d := lfeIsolator(t, cfg)
	mainLow := constantRow(0.5, 3)
	mainHigh := constantRow(0.25, 3)
	straight := [][]float32{mainLow, {1, -1, 1}, mainHigh}
	inverted := [][]float32{mainLow, {-1, 1, -1}, mainHigh}

	splitStraight, err := d.Split(straight)
	if err != nil {
		t.Fatalf("Split of the in-phase block failed: %v", err)
	}
	if splitStraight.Polarity != impl.PolarityPositive {
		t.Fatalf("polarity of the in-phase block = %q, want %q", splitStraight.Polarity, impl.PolarityPositive)
	}
	mainMono := []float32{0, 0, 0}
	outStraight, err := d.Blend(mainMono, splitStraight.Lfe)
	if err != nil {
		t.Fatalf("Blend of the in-phase block failed: %v", err)
	}
	saved := append([]float32(nil), outStraight...)

	splitInverted, err := d.Split(inverted)
	if err != nil {
		t.Fatalf("Split of the anti-phase block failed: %v", err)
	}
	if splitInverted.Polarity != impl.PolarityPositive {
		t.Fatalf("polarity after inverting the lfe row = %q, want %q", splitInverted.Polarity, impl.PolarityPositive)
	}
	outInverted, err := d.Blend(mainMono, splitInverted.Lfe)
	if err != nil {
		t.Fatalf("Blend of the anti-phase block failed: %v", err)
	}
	if !sameSamples(outStraight, saved) {
		t.Fatalf("the earlier blend result changed from %v to %v", saved, outStraight)
	}
	if sameSamples(outStraight, outInverted) {
		t.Fatal("inverting the lfe row left the branch contribution identical")
	}
	if !near(float64(outStraight[0]), 1) || !near(float64(outInverted[0]), -1) {
		t.Fatalf("branch contributions = %.6f and %.6f, want 1 and -1", outStraight[0], outInverted[0])
	}
}

func TestBlendRequiresSplitAndMatchingLengths(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(500, 0))
	main := constantRow(1, 4)
	if _, err := d.Blend(main, main); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("Blend before any Split error = %v, want ErrStateInvalid", err)
	}
	block := lfeBlock(constantRow(0.5, 4), constantRow(1, 4))
	split, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	if _, err := d.Blend(main, constantRow(0.5, 3)); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("Blend with a short branch error = %v, want ErrStateInvalid", err)
	}
	if _, err := d.Blend(constantRow(1, 3), constantRow(0.5, 3)); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("Blend with two short rows error = %v, want ErrStateInvalid", err)
	}
	if _, err := d.Blend(nil, nil); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("Blend with empty rows error = %v, want ErrStateInvalid", err)
	}
	out, err := d.Blend(main, split.Lfe)
	if err != nil {
		t.Fatalf("Blend with matching rows failed: %v", err)
	}
	if !sameSamples(out, constantRow(1.5, 4)) {
		t.Fatalf("blended output = %v, want the main plus the open branch", out)
	}
	if err := d.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if _, err := d.Blend(main, split.Lfe); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("Blend after Reset error = %v, want ErrStateInvalid", err)
	}
}

func TestBlendAppliesBranchAtCurrentGain(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(500, -6))
	block := lfeBlock(constantRow(0.5, 4), constantRow(0.5, 4))
	split, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	main := constantRow(0.5, 4)
	out, err := d.Blend(main, split.Lfe)
	if err != nil {
		t.Fatalf("Blend failed: %v", err)
	}
	factor := math.Pow(10, -6/20.0)
	want := 0.5 + 0.5*factor
	for i, sample := range out {
		if math.Abs(float64(sample)-want) > 1e-5 {
			t.Fatalf("blended sample %d = %.6f, want %.6f", i, sample, want)
		}
	}
	if peak := d.Peak(out); !near(peak, want) {
		t.Fatalf("blended peak = %.6f, want %.6f", peak, want)
	}
	again, err := d.Blend(main, split.Lfe)
	if err != nil {
		t.Fatalf("repeated Blend failed: %v", err)
	}
	if !sameSamples(again, out) {
		t.Fatalf("repeated Blend = %v, want the stored result %v", again, out)
	}
	if state := d.State(); !near(state.GainDB, -6) {
		t.Fatalf("state gain = %.6f, want -6", state.GainDB)
	}
}

func TestPeakGuardLowersGainAndRejectsOnce(t *testing.T) {
	cfg := impl.Config{LfeChannel: 0, PeakLimit: 1.4, CutoffHz: 500, GainDB: 0}
	d := lfeIsolator(t, cfg)
	block := lfeBlock(constantRow(0.5, 4), constantRow(1, 4))
	split, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	main := constantRow(1, 4)
	out, err := d.Blend(main, split.Lfe)
	if !errors.Is(err, impl.ErrPeakExceeded) {
		t.Fatalf("Blend that passes the ceiling error = %v, want ErrPeakExceeded", err)
	}
	if len(out) != 0 {
		t.Fatalf("rejected blend returned %v, want an empty output", out)
	}
	state := d.State()
	if state.PeakGuards != 1 {
		t.Fatalf("peak guard count = %d, want 1", state.PeakGuards)
	}
	if !near(state.GainDB, 0-impl.GainStepDB) {
		t.Fatalf("gain after the peak guard = %.6f, want %.6f", state.GainDB, 0-impl.GainStepDB)
	}
	retry, err := d.Blend(main, split.Lfe)
	if err != nil {
		t.Fatalf("Blend at the lowered gain failed: %v", err)
	}
	factor := math.Pow(10, (0-impl.GainStepDB)/20)
	want := 1 + 0.5*factor
	if peak := d.Peak(retry); !near(peak, want) {
		t.Fatalf("retried blend peak = %.6f, want %.6f", peak, want)
	}
	if peak := d.Peak(retry); peak > cfg.PeakLimit {
		t.Fatalf("retried blend peak = %.6f, still above the ceiling %.6f", peak, cfg.PeakLimit)
	}
	if got := d.Stats().PeakGuards; got != 1 {
		t.Fatalf("Stats.PeakGuards = %d, want 1", got)
	}
}

func TestMuteSilencesBranch(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(500, 0))
	block := lfeBlock(constantRow(0.5, 4), constantRow(1, 4))
	split, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	if peak := d.Peak(split.Lfe); !near(peak, 0.5) {
		t.Fatalf("branch peak before muting = %.6f, want 0.5", peak)
	}
	if err := d.Mute(true); err != nil {
		t.Fatalf("Mute(true) error = %v, want nil", err)
	}
	if state := d.State(); state.Branch != impl.BranchMuted {
		t.Fatalf("branch after muting = %q, want %q", state.Branch, impl.BranchMuted)
	}
	mutedSplit, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split while muted failed: %v", err)
	}
	if peak := d.Peak(mutedSplit.Lfe); peak != 0 {
		t.Fatalf("branch peak while muted = %.6f, want 0", peak)
	}
	main := constantRow(1, 4)
	out, err := d.Blend(main, mutedSplit.Lfe)
	if err != nil {
		t.Fatalf("Blend while muted failed: %v", err)
	}
	if !sameSamples(out, main) {
		t.Fatalf("blend while muted = %v, want the main signal %v", out, main)
	}
	if err := d.Mute(false); err != nil {
		t.Fatalf("Mute(false) error = %v, want nil", err)
	}
	if state := d.State(); state.Branch != impl.BranchActive {
		t.Fatalf("branch after unmuting = %q, want %q", state.Branch, impl.BranchActive)
	}
	loudSplit, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split after unmuting failed: %v", err)
	}
	out, err = d.Blend(main, loudSplit.Lfe)
	if err != nil {
		t.Fatalf("Blend after unmuting failed: %v", err)
	}
	if peak := d.Peak(out); !near(peak, 1.5) {
		t.Fatalf("blend peak after unmuting = %.6f, want 1.5", peak)
	}
}

func TestGainChangeWaitsForNextBlock(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(500, 0))
	block := lfeBlock(constantRow(0.5, 4), constantRow(1, 4))
	main := constantRow(1, 4)

	first, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	if err := d.SetGain(-6); err != nil {
		t.Fatalf("SetGain(-6) error = %v, want nil", err)
	}
	out, err := d.Blend(main, first.Lfe)
	if err != nil {
		t.Fatalf("Blend inside the block failed: %v", err)
	}
	if peak := d.Peak(out); !near(peak, 1.5) {
		t.Fatalf("blend peak inside the block = %.6f, want the opening gain 1.5", peak)
	}
	if state := d.State(); !near(state.GainDB, 0) {
		t.Fatalf("state gain inside the block = %.6f, want 0", state.GainDB)
	}
	again, err := d.Blend(main, first.Lfe)
	if err != nil {
		t.Fatalf("repeated Blend failed: %v", err)
	}
	if !sameSamples(again, out) {
		t.Fatalf("repeated Blend = %v, want %v", again, out)
	}

	second, err := d.Split(block)
	if err != nil {
		t.Fatalf("second Split failed: %v", err)
	}
	if state := d.State(); !near(state.GainDB, -6) {
		t.Fatalf("state gain on the next block = %.6f, want -6", state.GainDB)
	}
	out2, err := d.Blend(main, second.Lfe)
	if err != nil {
		t.Fatalf("Blend on the next block failed: %v", err)
	}
	want := 1 + 0.5*math.Pow(10, -6/20.0)
	if peak := d.Peak(out2); !near(peak, want) {
		t.Fatalf("blend peak on the next block = %.6f, want %.6f", peak, want)
	}
}

func TestStateReportsProgressAndResetRestoresConfig(t *testing.T) {
	cfg := impl.Config{LfeChannel: 0, PeakLimit: 1.5, CutoffHz: 250, GainDB: -4}
	d := lfeIsolator(t, cfg)
	state := d.State()
	if state.Branch != impl.BranchActive || state.CutoffHz != 250 || !near(state.GainDB, -4) || state.PeakGuards != 0 {
		t.Fatalf("initial state = %+v, want an active branch at 250 Hz and -4 dB", state)
	}
	block := lfeBlock(constantRow(1, 4), constantRow(1, 4))
	split, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	main := constantRow(1, 4)
	if _, err := d.Blend(main, split.Lfe); !errors.Is(err, impl.ErrPeakExceeded) {
		t.Fatalf("Blend that passes the ceiling error = %v, want ErrPeakExceeded", err)
	}
	state = d.State()
	if state.PeakGuards != 1 || !near(state.GainDB, -4-impl.GainStepDB) {
		t.Fatalf("state after the peak guard = %+v, want one guard and the lowered gain", state)
	}
	out, err := d.Blend(main, split.Lfe)
	if err != nil {
		t.Fatalf("Blend at the lowered gain failed: %v", err)
	}
	want := 1 + math.Pow(10, (-4-impl.GainStepDB)/20)
	if peak := d.Peak(out); !near(peak, want) {
		t.Fatalf("blend peak after the guard = %.6f, want %.6f", peak, want)
	}
	if err := d.Reset(); err != nil {
		t.Fatalf("Reset error = %v, want nil", err)
	}
	state = d.State()
	if state.Branch != impl.BranchActive || state.CutoffHz != 250 || !near(state.GainDB, -4) || state.PeakGuards != 0 {
		t.Fatalf("state after Reset = %+v, want the construction configuration", state)
	}
	if got := d.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats after Reset = %+v, want zero counters", got)
	}
	if _, err := d.Blend(main, split.Lfe); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("Blend after Reset error = %v, want ErrStateInvalid", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(300, -2))
	block := lfeBlock(constantRow(0.5, 4), constantRow(1, 4))
	if _, err := d.Split(block); err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	if err := d.SetGain(-8); err != nil {
		t.Fatalf("SetGain(-8) error = %v, want nil", err)
	}
	snap, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Version != impl.SnapshotVersion {
		t.Fatalf("snapshot version = %d, want %d", snap.Version, impl.SnapshotVersion)
	}
	if snap.CutoffHz != 300 || !near(snap.GainDB, -2) {
		t.Fatalf("snapshot in-effect values = %d Hz / %.6f dB, want 300 Hz / -2 dB", snap.CutoffHz, snap.GainDB)
	}
	if !snap.Pending.HasGain || !near(snap.Pending.GainDB, -8) {
		t.Fatalf("snapshot pending change = %+v, want the -8 dB change", snap.Pending)
	}

	if _, err := d.Split(block); err != nil {
		t.Fatalf("Split after the snapshot failed: %v", err)
	}
	if state := d.State(); !near(state.GainDB, -8) {
		t.Fatalf("state gain after the pending change = %.6f, want -8", state.GainDB)
	}
	if err := d.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored := d.State()
	if restored.CutoffHz != 300 || !near(restored.GainDB, -2) || restored.PeakGuards != 0 {
		t.Fatalf("state after Restore = %+v, want 300 Hz / -2 dB", restored)
	}
	if err := d.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if again := d.State(); again != restored {
		t.Fatalf("repeated Restore changed the state from %+v to %+v", restored, again)
	}

	beforeInvalid := d.State()
	if err := d.Restore(impl.Snapshot{}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a zero snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	future := snap
	future.Version = impl.SnapshotVersion + 1
	if err := d.Restore(future); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a future snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	wide := snap
	wide.CutoffHz = 900
	if err := d.Restore(wide); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an out-of-range cutoff error = %v, want ErrInvalidSnapshot", err)
	}
	contradictory := snap
	contradictory.Pending = impl.PendingChange{CutoffHz: 200}
	if err := d.Restore(contradictory); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a contradictory pending change error = %v, want ErrInvalidSnapshot", err)
	}
	if after := d.State(); after != beforeInvalid {
		t.Fatalf("a rejected Restore changed the state from %+v to %+v", beforeInvalid, after)
	}

	if _, err := d.Split(block); err != nil {
		t.Fatalf("Split after the restores failed: %v", err)
	}
	if state := d.State(); !near(state.GainDB, -8) {
		t.Fatalf("state gain after the restored pending change = %.6f, want -8", state.GainDB)
	}
}

func TestConcurrentCallsStayWhole(t *testing.T) {
	d := lfeIsolator(t, lfeConfig(500, 0))
	block := lfeBlock(constantRow(0.5, 4), constantRow(1, 4))
	main := constantRow(1, 4)

	const workers = 4
	const observers = 2
	const loops = 100
	start := make(chan struct{})
	type finding struct {
		label string
		err   error
	}
	findings := make(chan finding, workers*loops+observers*loops*3+32)
	report := func(label string, err error) {
		findings <- finding{label: label, err: err}
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				split, err := d.Split(block)
				if err != nil {
					report("Split", err)
					return
				}
				out, err := d.Blend(main, split.Lfe)
				if err != nil {
					if !errors.Is(err, impl.ErrStateInvalid) {
						report("Blend", err)
						return
					}
					continue
				}
				for _, sample := range out {
					if !near(float64(sample), 1.5) {
						report("partial blend output", nil)
						return
					}
				}
			}
		}()
	}
	for i := 0; i < observers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				state := d.State()
				if state.Branch != impl.BranchActive || state.CutoffHz != 500 || !near(state.GainDB, 0) {
					report("state mix", nil)
					return
				}
				snap, err := d.Snapshot()
				if err != nil {
					report("Snapshot", err)
					return
				}
				if snap.Version != impl.SnapshotVersion || snap.CutoffHz != 500 || !near(snap.GainDB, 0) {
					report("snapshot mix", nil)
					return
				}
				if peak := d.Peak(main); !near(peak, 1) {
					report("Peak", nil)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(findings)

	for item := range findings {
		if item.err != nil {
			t.Fatalf("%s failed during concurrent calls: %v", item.label, item.err)
		}
		t.Fatalf("%s observed a mixed state during concurrent calls", item.label)
	}

	split, err := d.Split(block)
	if err != nil {
		t.Fatalf("Split after the concurrent calls failed: %v", err)
	}
	out, err := d.Blend(main, split.Lfe)
	if err != nil {
		t.Fatalf("Blend after the concurrent calls failed: %v", err)
	}
	if peak := d.Peak(out); !near(peak, 1.5) {
		t.Fatalf("blend peak after the concurrent calls = %.6f, want 1.5", peak)
	}
	if state := d.State(); state.CutoffHz != 500 || !near(state.GainDB, 0) || state.PeakGuards != 0 {
		t.Fatalf("final state = %+v, want the untouched configuration", state)
	}
}
