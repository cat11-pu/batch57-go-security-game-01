package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-14"
)

// testConfig is the configuration used by most cases: at most eight channels
// per layout and measurement blocks of at least four samples.
func testConfig() impl.Config {
	return impl.Config{MaxChannels: 8, MinSamples: 4}
}

// mustNew builds a registry or stops the case with a clear message.
func mustNew(t *testing.T) *impl.DownmixLayoutGeneration {
	t.Helper()
	d, err := impl.NewDownmixLayoutGeneration(testConfig())
	if err != nil {
		t.Fatalf("NewDownmixLayoutGeneration failed: %v", err)
	}
	if d == nil {
		t.Fatal("NewDownmixLayoutGeneration returned a nil registry")
	}
	return d
}

// mustDefine registers one layout and fails the case when it is refused.
func mustDefine(t *testing.T, d *impl.DownmixLayoutGeneration, layout string, channels []string) {
	t.Helper()
	if err := d.Define(layout, channels); err != nil {
		t.Fatalf("Define(%q, %v) failed: %v", layout, channels, err)
	}
}

// mustActivate activates one layout and returns the resulting generation.
func mustActivate(t *testing.T, d *impl.DownmixLayoutGeneration, layout string) int {
	t.Helper()
	gen, err := d.Activate(layout)
	if err != nil {
		t.Fatalf("Activate(%q) failed: %v", layout, err)
	}
	return gen
}

// tone builds one deterministic measurement block.
func tone(n int, amp float64) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = float32(amp * math.Sin(2*math.Pi*float64(i)/float64(n)))
	}
	return out
}

// flipped returns the same block with every sample negated.
func flipped(block []float32) []float32 {
	out := make([]float32, len(block))
	for i, v := range block {
		out[i] = -v
	}
	return out
}

// near reports whether two float64 values are close enough for the tolerance
// of a measurement assertion.
func near(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

// TestActivateUnknownLayoutKeepsState pins the first boundary: an undefined
// layout name is refused without touching the current layout or generation.
func TestActivateUnknownLayoutKeepsState(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R", "C"})

	if _, err := d.Activate("7.1"); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Activate(7.1) before defining it error = %v, want ErrLayoutUnknown", err)
	}
	if gen := d.Generation(); gen != 0 {
		t.Fatalf("Generation after a refused activation = %d, want 0", gen)
	}

	first := mustActivate(t, d, "5.1")
	if first != 1 {
		t.Fatalf("first Activate(5.1) generation = %d, want 1", first)
	}
	if _, err := d.Activate("9.2"); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Activate(9.2) error = %v, want ErrLayoutUnknown", err)
	}
	if gen := d.Generation(); gen != first {
		t.Fatalf("Generation after a refused activation = %d, want %d", gen, first)
	}
	if _, err := d.Analyze("L", tone(16, 0.5)); err != nil {
		t.Fatalf("Analyze(L) on the still current layout failed: %v", err)
	}
}

// TestDefineRejectsInvalidChannelLists pins the second boundary: empty lists
// and duplicate channel names are refused and leave the registry unchanged.
func TestDefineRejectsInvalidChannelLists(t *testing.T) {
	d := mustNew(t)

	if err := d.Define("bad-empty", nil); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Define with a nil channel list error = %v, want ErrLayoutUnknown", err)
	}
	if err := d.Define("bad-empty", []string{}); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Define with an empty channel list error = %v, want ErrLayoutUnknown", err)
	}
	if err := d.Define("bad-dup", []string{"L", "R", "L"}); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Define with a duplicate channel error = %v, want ErrLayoutUnknown", err)
	}
	if _, err := d.Activate("bad-empty"); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Activate of a refused layout error = %v, want ErrLayoutUnknown", err)
	}

	mustDefine(t, d, "5.1", []string{"L", "R", "C"})
	if gen := mustActivate(t, d, "5.1"); gen != 1 {
		t.Fatalf("Activate(5.1) generation = %d, want 1", gen)
	}
}

// TestDefineOverwritesLayoutName pins the overwrite rule: defining the same
// name again replaces the channel order used by a later activation.
func TestDefineOverwritesLayoutName(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "alt", []string{"L", "R"})
	mustDefine(t, d, "alt", []string{"L", "C"})

	if gen := mustActivate(t, d, "alt"); gen != 1 {
		t.Fatalf("Activate(alt) generation = %d, want 1", gen)
	}
	if _, err := d.Analyze("C", tone(16, 0.5)); err != nil {
		t.Fatalf("Analyze(C) on the replaced layout failed: %v", err)
	}
	if _, err := d.Analyze("R", tone(16, 0.5)); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Analyze(R) after the replacement error = %v, want ErrLayoutUnknown", err)
	}
	if d.Measured("R") {
		t.Fatal("Measured(R) = true after the channel was replaced out of the layout")
	}
}

// TestActivateDifferentLayoutAdvancesGeneration pins the third boundary:
// switching to a different layout increments the generation and reports it.
func TestActivateDifferentLayoutAdvancesGeneration(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R", "C"})
	mustDefine(t, d, "7.1", []string{"L", "R", "C", "Ls", "Rs"})

	if gen := mustActivate(t, d, "5.1"); gen != 1 {
		t.Fatalf("Activate(5.1) generation = %d, want 1", gen)
	}
	if gen := mustActivate(t, d, "7.1"); gen != 2 {
		t.Fatalf("Activate(7.1) generation = %d, want 2", gen)
	}
	if gen := d.Generation(); gen != 2 {
		t.Fatalf("Generation after switching to 7.1 = %d, want 2", gen)
	}
	if gen := mustActivate(t, d, "5.1"); gen != 3 {
		t.Fatalf("Activate(5.1) again generation = %d, want 3", gen)
	}
}

// TestActivateCurrentLayoutKeepsGeneration pins the other half of the third
// boundary: activating the layout already in effect neither increments the
// generation nor invalidates a current measurement.
func TestActivateCurrentLayoutKeepsGeneration(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R", "C"})
	first := mustActivate(t, d, "5.1")
	if _, err := d.Analyze("L", tone(16, 0.5)); err != nil {
		t.Fatalf("Analyze(L) failed: %v", err)
	}

	again := mustActivate(t, d, "5.1")
	if again != first {
		t.Fatalf("Activate of the current layout generation = %d, want %d", again, first)
	}
	if gen := d.Generation(); gen != first {
		t.Fatalf("Generation after re-activating the current layout = %d, want %d", gen, first)
	}
	if !d.Measured("L") {
		t.Fatal("Measured(L) = false after re-activating the same layout")
	}
}

// TestBlockBeginEndMustPair pins the pairing boundary: a second begin and an
// unmatched end are both refused.
func TestBlockBeginEndMustPair(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R", "C"})
	mustActivate(t, d, "5.1")

	if err := d.BeginBlock(); err != nil {
		t.Fatalf("first BeginBlock failed: %v", err)
	}
	if err := d.BeginBlock(); !errors.Is(err, impl.ErrBlockOpen) {
		t.Fatalf("second BeginBlock error = %v, want ErrBlockOpen", err)
	}
	if err := d.EndBlock(); err != nil {
		t.Fatalf("EndBlock failed: %v", err)
	}
	if err := d.EndBlock(); !errors.Is(err, impl.ErrBlockOpen) {
		t.Fatalf("EndBlock without an open block error = %v, want ErrBlockOpen", err)
	}
	if err := d.BeginBlock(); err != nil {
		t.Fatalf("BeginBlock after a closed block failed: %v", err)
	}
	if err := d.EndBlock(); err != nil {
		t.Fatalf("second EndBlock failed: %v", err)
	}
}

// TestAnalyzeRejectsChannelOutsideLayout pins the sixth boundary: measuring a
// channel that is not part of the current layout is refused and the existing
// measurement stays intact.
func TestAnalyzeRejectsChannelOutsideLayout(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R", "C"})
	mustActivate(t, d, "5.1")

	first, err := d.Analyze("L", tone(16, 0.5))
	if err != nil {
		t.Fatalf("Analyze(L) failed: %v", err)
	}
	if _, err := d.Analyze("Ls", tone(16, 0.5)); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Analyze(Ls) error = %v, want ErrLayoutUnknown", err)
	}
	mark, err := d.Mark("L")
	if err != nil {
		t.Fatalf("Mark(L) after a refused Analyze failed: %v", err)
	}
	if mark.Generation != first.Generation {
		t.Fatalf("Mark(L) generation = %d, want %d", mark.Generation, first.Generation)
	}
	if !near(mark.Coherence, first.Coherence) {
		t.Fatalf("Mark(L) coherence = %v, want the untouched %v", mark.Coherence, first.Coherence)
	}
	if !d.Measured("L") {
		t.Fatal("Measured(L) = false after a refused Analyze of another channel")
	}
	if d.Measured("Ls") {
		t.Fatal("Measured(Ls) = true although the channel is not in the current layout")
	}
}

// TestMarkStaleMeasureAfterLayoutSwitch pins the seventh boundary: after a
// switch, a measurement from the old generation is reported as stale and the
// channel counts as unmeasured.
func TestMarkStaleMeasureAfterLayoutSwitch(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R", "C"})
	mustDefine(t, d, "7.1", []string{"L", "R", "C", "Ls", "Rs"})
	mustActivate(t, d, "5.1")

	if _, err := d.Analyze("L", tone(32, 0.5)); err != nil {
		t.Fatalf("Analyze(L) failed: %v", err)
	}
	if _, err := d.Analyze("C", flipped(tone(32, 0.5))); err != nil {
		t.Fatalf("Analyze(C) failed: %v", err)
	}
	before, err := d.Mark("C")
	if err != nil {
		t.Fatalf("Mark(C) before the switch failed: %v", err)
	}
	if !before.Inverted || before.Coherence > -0.99 {
		t.Fatalf("Mark(C) before the switch = %+v, want an inverted mark near -1", before)
	}

	if gen := mustActivate(t, d, "7.1"); gen != 2 {
		t.Fatalf("Activate(7.1) generation = %d, want 2", gen)
	}
	if d.Measured("C") {
		t.Fatal("Measured(C) = true although its measurement belongs to the old generation")
	}
	if _, err := d.Mark("C"); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Mark(C) after the switch error = %v, want ErrGenerationStale", err)
	}
	if _, err := d.Analyze("C", tone(32, 0.5)); err != nil {
		t.Fatalf("Analyze(C) in the new generation failed: %v", err)
	}
	after, err := d.Mark("C")
	if err != nil {
		t.Fatalf("Mark(C) after re-measuring failed: %v", err)
	}
	if after.Generation != 2 || after.Inverted {
		t.Fatalf("Mark(C) after re-measuring = %+v, want generation 2 and a non-inverted mark", after)
	}
}

// TestMeasuredFalseWithoutSample pins the eighth boundary from the sampling
// side: a channel that has never been sampled reports no measurement.
func TestMeasuredFalseWithoutSample(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R", "C"})
	mustActivate(t, d, "5.1")

	if d.Measured("L") {
		t.Fatal("Measured(L) = true before any sample")
	}
	if d.Measured("R") {
		t.Fatal("Measured(R) = true before any sample")
	}
	if _, err := d.Analyze("L", tone(16, 0.5)); err != nil {
		t.Fatalf("Analyze(L) failed: %v", err)
	}
	if !d.Measured("L") {
		t.Fatal("Measured(L) = false right after Analyze(L)")
	}
	if d.Measured("R") {
		t.Fatal("Measured(R) = true although only L was sampled")
	}
}

// TestMixSkipsUnmeasuredChannel pins the eighth boundary from the downmix
// side: an unsampled channel contributes silence instead of a neighbour's
// samples and is not summed into the output.
func TestMixSkipsUnmeasuredChannel(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R"})
	mustActivate(t, d, "5.1")

	if _, err := d.Analyze("L", []float32{1, 2, 3, 4}); err != nil {
		t.Fatalf("Analyze(L) failed: %v", err)
	}

	out, err := d.Mix(map[string][]float32{
		"L": {1, 2, 3, 4},
		"R": {9, 9, 9, 9},
	})
	if err != nil {
		t.Fatalf("Mix with one unsampled channel failed: %v", err)
	}
	if len(out) != 4 {
		t.Fatalf("Mix output length = %d, want 4", len(out))
	}
	for i, want := range []float32{1, 2, 3, 4} {
		if out[i] != want {
			t.Fatalf("Mix output[%d] = %v, want %v (the unsampled channel must stay silent)", i, out[i], want)
		}
	}

	silent, err := d.Mix(map[string][]float32{"R": {9, 9, 9, 9}})
	if err != nil {
		t.Fatalf("Mix of the unsampled channel alone failed: %v", err)
	}
	if len(silent) != 4 {
		t.Fatalf("Mix of the unsampled channel alone length = %d, want 4", len(silent))
	}
	for i, v := range silent {
		if v != 0 {
			t.Fatalf("Mix of the unsampled channel alone[%d] = %v, want silence", i, v)
		}
	}
}

// TestMixRejectsChannelOutsideLayout pins the channel membership rule on the
// downmix entry point: a channel that is not part of the current layout is
// refused instead of being folded in.
func TestMixRejectsChannelOutsideLayout(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R"})
	mustActivate(t, d, "5.1")
	if _, err := d.Analyze("L", tone(16, 0.5)); err != nil {
		t.Fatalf("Analyze(L) failed: %v", err)
	}

	if _, err := d.Mix(map[string][]float32{
		"L": tone(16, 0.5),
		"X": tone(16, 0.5),
	}); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Mix with a channel outside the layout error = %v, want ErrLayoutUnknown", err)
	}
	if !d.Measured("L") {
		t.Fatal("Measured(L) = false after a refused Mix")
	}
	if gen := d.Generation(); gen != 1 {
		t.Fatalf("Generation after a refused Mix = %d, want 1", gen)
	}
}

// TestBlockKeepsOneGeneration pins the tenth boundary: while a block is open
// the layout and the generation stay fixed, and closing it does not move
// them either.
func TestBlockKeepsOneGeneration(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R", "C"})
	mustDefine(t, d, "7.1", []string{"L", "R", "C", "Ls", "Rs"})
	gen := mustActivate(t, d, "5.1")
	if _, err := d.Analyze("L", tone(16, 0.5)); err != nil {
		t.Fatalf("Analyze(L) failed: %v", err)
	}

	if err := d.BeginBlock(); err != nil {
		t.Fatalf("BeginBlock failed: %v", err)
	}
	if got := d.Generation(); got != gen {
		t.Fatalf("Generation inside the block = %d, want %d", got, gen)
	}
	if _, err := d.Analyze("C", tone(16, 0.5)); err != nil {
		t.Fatalf("Analyze(C) inside the block failed: %v", err)
	}
	if _, err := d.Mark("L"); err != nil {
		t.Fatalf("Mark(L) inside the block failed: %v", err)
	}
	if got := d.Generation(); got != gen {
		t.Fatalf("Generation after in-block work = %d, want %d", got, gen)
	}
	if err := d.EndBlock(); err != nil {
		t.Fatalf("EndBlock failed: %v", err)
	}
	if got := d.Generation(); got != gen {
		t.Fatalf("Generation after EndBlock = %d, want %d", got, gen)
	}
	if !d.Measured("L") {
		t.Fatal("Measured(L) = false after a block that did not switch layouts")
	}
}

// TestConcurrentAnalyzeUsesCurrentGeneration pins the eleventh boundary from
// the concurrency side: samples taken together all carry the generation that
// was current when they were taken.
func TestConcurrentAnalyzeUsesCurrentGeneration(t *testing.T) {
	d := mustNew(t)
	channels := []string{"L", "R", "C", "Ls", "Rs"}
	mustDefine(t, d, "7.1", channels)
	mustActivate(t, d, "7.1")

	type result struct {
		channel string
		measure impl.Measure
		err     error
	}
	results := make(chan result, len(channels))
	start := make(chan struct{})
	var ready sync.WaitGroup
	var done sync.WaitGroup
	ready.Add(len(channels))
	for i, channel := range channels {
		done.Add(1)
		go func(i int, channel string) {
			defer done.Done()
			ready.Done()
			<-start
			m, err := d.Analyze(channel, tone(12+i, 0.2))
			results <- result{channel: channel, measure: m, err: err}
		}(i, channel)
	}
	ready.Wait()
	close(start)
	done.Wait()
	close(results)

	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent Analyze(%s) error = %v", r.channel, r.err)
		}
		if r.measure.Generation != 1 {
			t.Fatalf("Analyze(%s) generation = %d, want 1", r.channel, r.measure.Generation)
		}
	}
	for _, channel := range channels {
		if !d.Measured(channel) {
			t.Fatalf("Measured(%s) = false after a concurrent sample", channel)
		}
	}
	if got := d.Stats().Analyses; got != len(channels) {
		t.Fatalf("Stats().Analyses = %d, want %d", got, len(channels))
	}
}

// TestSnapshotRestoreRoundTrip pins the twelfth boundary: the snapshot keeps
// the layout definitions, the current layout, the generation and every
// measurement, and restoring puts all of them back.
func TestSnapshotRestoreRoundTrip(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R", "C"})
	mustDefine(t, d, "7.1", []string{"L", "R", "C", "Ls", "Rs"})
	mustActivate(t, d, "5.1")
	if _, err := d.Analyze("L", tone(32, 0.5)); err != nil {
		t.Fatalf("Analyze(L) failed: %v", err)
	}
	if _, err := d.Analyze("C", flipped(tone(32, 0.5))); err != nil {
		t.Fatalf("Analyze(C) failed: %v", err)
	}
	before, err := d.Mark("C")
	if err != nil {
		t.Fatalf("Mark(C) before the snapshot failed: %v", err)
	}
	snap, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}

	if gen := mustActivate(t, d, "7.1"); gen != 2 {
		t.Fatalf("Activate(7.1) generation = %d, want 2", gen)
	}
	if _, err := d.Analyze("Ls", tone(32, 0.5)); err != nil {
		t.Fatalf("Analyze(Ls) in the new layout failed: %v", err)
	}
	if !d.Measured("Ls") {
		t.Fatal("Measured(Ls) = false after it was sampled in the new layout")
	}

	if err := d.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if gen := d.Generation(); gen != 1 {
		t.Fatalf("Generation after Restore = %d, want 1", gen)
	}
	if !d.Measured("C") {
		t.Fatal("Measured(C) = false after Restore although the snapshot carried it")
	}
	after, err := d.Mark("C")
	if err != nil {
		t.Fatalf("Mark(C) after Restore failed: %v", err)
	}
	if after.Generation != before.Generation || after.Inverted != before.Inverted || !near(after.Coherence, before.Coherence) {
		t.Fatalf("Mark(C) after Restore = %+v, want %+v", after, before)
	}
	if d.Measured("Ls") {
		t.Fatal("Measured(Ls) = true after Restore although the restored layout does not contain it")
	}
	if _, err := d.Analyze("Ls", tone(32, 0.5)); !errors.Is(err, impl.ErrLayoutUnknown) {
		t.Fatalf("Analyze(Ls) after Restore error = %v, want ErrLayoutUnknown", err)
	}
	if gen := mustActivate(t, d, "7.1"); gen != 2 {
		t.Fatalf("Activate(7.1) after Restore generation = %d, want 2", gen)
	}
}

// TestRestoreRejectsCorruptSnapshot pins the last boundary: content that
// cannot describe a snapshot is refused and the live state stays untouched.
func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	d := mustNew(t)
	mustDefine(t, d, "5.1", []string{"L", "R"})
	mustActivate(t, d, "5.1")
	if _, err := d.Analyze("L", tone(16, 0.5)); err != nil {
		t.Fatalf("Analyze(L) failed: %v", err)
	}

	if err := d.Restore([]byte("this is not a snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of garbage error = %v, want ErrInvalidSnapshot", err)
	}
	if err := d.Restore([]byte(`{"Version":99,"Layouts":{"5.1":["L","R"]},"Current":"5.1","Generation":1}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an unknown version error = %v, want ErrInvalidSnapshot", err)
	}
	if err := d.Restore([]byte(`{"Version":1,"Layouts":{"5.1":["L","L"]},"Current":"5.1","Generation":1}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a duplicate channel error = %v, want ErrInvalidSnapshot", err)
	}

	if gen := d.Generation(); gen != 1 {
		t.Fatalf("Generation after refused restores = %d, want 1", gen)
	}
	if !d.Measured("L") {
		t.Fatal("Measured(L) = false after refused restores")
	}
	if _, err := d.Mark("L"); err != nil {
		t.Fatalf("Mark(L) after refused restores failed: %v", err)
	}
}
