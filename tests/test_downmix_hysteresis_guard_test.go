package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-15"
)

func newGuard(t *testing.T, cfg impl.Config) *impl.DownmixHysteresisGuard {
	t.Helper()
	g := impl.NewDownmixHysteresisGuard(cfg)
	if g == nil {
		t.Fatal("NewDownmixHysteresisGuard returned nil")
	}
	return g
}

func baseConfig() impl.Config {
	return impl.Config{
		Channels:    []string{"L", "R", "C"},
		Enter:       0.8,
		Exit:        0.5,
		Blocks:      3,
		MaxChannels: 8,
	}
}

func mustObserve(t *testing.T, g *impl.DownmixHysteresisGuard, channel string, coherence float64) impl.Decision {
	t.Helper()
	d, err := g.Observe(channel, coherence)
	if err != nil {
		t.Fatalf("Observe(%q, %v) failed: %v", channel, coherence, err)
	}
	if d.Channel != channel || d.Coherence != coherence {
		t.Fatalf("Observe(%q, %v) decision = %+v, want the same channel and coherence", channel, coherence, d)
	}
	return d
}

func mustState(t *testing.T, g *impl.DownmixHysteresisGuard, channel string) impl.HysteresisState {
	t.Helper()
	st, err := g.State(channel)
	if err != nil {
		t.Fatalf("State(%q) failed: %v", channel, err)
	}
	return st
}

func mustApply(t *testing.T, g *impl.DownmixHysteresisGuard, channel string) {
	t.Helper()
	if err := g.Apply(channel); err != nil {
		t.Fatalf("Apply(%q) failed: %v", channel, err)
	}
}

func TestRegistrationHonorsChannelCapAndRejectsUnknown(t *testing.T) {
	g := newGuard(t, impl.Config{
		Channels:    []string{"L", "R", "C", "Ls", "L"},
		Enter:       0.8,
		Exit:        0.5,
		Blocks:      3,
		MaxChannels: 3,
	})
	counters := g.Counters()
	if len(counters) != 3 {
		t.Fatalf("Counters() has %d channels, want 3", len(counters))
	}
	for _, name := range []string{"L", "R", "C"} {
		if _, ok := counters[name]; !ok {
			t.Fatalf("Counters() is missing the registered channel %q", name)
		}
	}
	if _, err := g.Observe("Ls", -0.9); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("Observe on a channel beyond the cap error = %v, want ErrChannelUnknown", err)
	}
	if _, err := g.State(""); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("State on a blank channel error = %v, want ErrChannelUnknown", err)
	}
	if err := g.Apply("ghost"); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("Apply on an unknown channel error = %v, want ErrChannelUnknown", err)
	}
	if err := g.Reset("ghost"); !errors.Is(err, impl.ErrChannelUnknown) {
		t.Fatalf("Reset on an unknown channel error = %v, want ErrChannelUnknown", err)
	}
	st := mustState(t, g, "L")
	if st.Inverted || st.Candidate || st.EnterCount != 0 || st.Window != 3 {
		t.Fatalf("fresh state = %+v, want a clean channel with window 3", st)
	}
}

func TestSetThresholdsEnforcesOrderAndWindow(t *testing.T) {
	g := newGuard(t, baseConfig())
	if err := g.SetThresholds(0.5, 0.8, 3); !errors.Is(err, impl.ErrThresholdOrder) {
		t.Fatalf("SetThresholds with enter below exit error = %v, want ErrThresholdOrder", err)
	}
	if err := g.SetThresholds(0.8, 0.8, 3); !errors.Is(err, impl.ErrThresholdOrder) {
		t.Fatalf("SetThresholds with equal gates error = %v, want ErrThresholdOrder", err)
	}
	if err := g.SetThresholds(0.9, 0.5, 0); !errors.Is(err, impl.ErrWindowInvalid) {
		t.Fatalf("SetThresholds with a zero window error = %v, want ErrWindowInvalid", err)
	}
	if err := g.SetThresholds(0.9, 0.5, -1); !errors.Is(err, impl.ErrWindowInvalid) {
		t.Fatalf("SetThresholds with a negative window error = %v, want ErrWindowInvalid", err)
	}
	if err := g.SetThresholds(0.9, 0.5, 4); err != nil {
		t.Fatalf("SetThresholds with valid gates failed: %v", err)
	}
	if err := g.Reset("L"); err != nil {
		t.Fatalf("Reset after SetThresholds failed: %v", err)
	}
	first := mustObserve(t, g, "L", -0.95)
	second := mustObserve(t, g, "L", -0.95)
	if first.Count != 1 || second.Count != 2 || second.Candidate {
		t.Fatalf("observations under the new gates = %+v then %+v, want counts 1 and 2", first, second)
	}
	if st := mustState(t, g, "L"); st.Window != 4 {
		t.Fatalf("Window after SetThresholds = %d, want 4", st.Window)
	}
}

func TestObserveRejectsCoherenceOutsideRange(t *testing.T) {
	g := newGuard(t, baseConfig())
	mustObserve(t, g, "L", -0.9)
	if _, err := g.Observe("L", 1.5); !errors.Is(err, impl.ErrCoherenceRange) {
		t.Fatalf("Observe above the range error = %v, want ErrCoherenceRange", err)
	}
	if _, err := g.Observe("L", -1.5); !errors.Is(err, impl.ErrCoherenceRange) {
		t.Fatalf("Observe below the range error = %v, want ErrCoherenceRange", err)
	}
	if _, err := g.Observe("L", 1.0001); !errors.Is(err, impl.ErrCoherenceRange) {
		t.Fatalf("Observe just above the range error = %v, want ErrCoherenceRange", err)
	}
	st := mustState(t, g, "L")
	if st.EnterCount != 1 || st.Inverted || st.Candidate {
		t.Fatalf("state after rejected observations = %+v, want the single counted block kept", st)
	}
	if c := g.Counters(); c["L"] != 1 {
		t.Fatalf("Counters()[L] after rejected observations = %d, want 1", c["L"])
	}
	if stats := g.Stats(); stats.ObservedBlocks != 1 {
		t.Fatalf("ObservedBlocks after rejected observations = %d, want 1", stats.ObservedBlocks)
	}
	d := mustObserve(t, g, "L", -1.0)
	if d.Count != 2 || d.Candidate || d.Inverted {
		t.Fatalf("decision at the lower bound = %+v, want the second counted block", d)
	}
	d = mustObserve(t, g, "L", 1.0)
	if d.Count != 0 || d.Candidate {
		t.Fatalf("decision at the upper bound = %+v, want the enter count reset", d)
	}
}

func TestNegativeBlocksBelowWindowKeepMark(t *testing.T) {
	g := newGuard(t, baseConfig())
	first := mustObserve(t, g, "L", -0.9)
	if first.Inverted || first.Candidate || first.Count != 1 || first.Direction != impl.DirectionNone {
		t.Fatalf("first block decision = %+v, want one counted block and no candidate", first)
	}
	second := mustObserve(t, g, "L", -0.95)
	if second.Inverted || second.Candidate || second.Count != 2 {
		t.Fatalf("second block decision = %+v, want two counted blocks and no candidate", second)
	}
	if c := g.Counters(); c["L"] != 2 {
		t.Fatalf("Counters()[L] = %d, want 2", c["L"])
	}
	if err := g.Apply("L"); !errors.Is(err, impl.ErrNotCandidate) {
		t.Fatalf("Apply below the window error = %v, want ErrNotCandidate", err)
	}
	st := mustState(t, g, "L")
	if st.Inverted || st.Candidate || st.EnterCount != 2 || st.ExitCount != 0 {
		t.Fatalf("state after rejected Apply = %+v, want the untouched two blocks", st)
	}
	reversed := mustObserve(t, g, "L", -0.3)
	if reversed.Count != 0 || reversed.Candidate {
		t.Fatalf("decision after a non-qualifying block = %+v, want the enter count cleared", reversed)
	}
	if st := mustState(t, g, "L"); st.EnterCount != 0 || st.Inverted {
		t.Fatalf("state after a non-qualifying block = %+v, want the enter count cleared", st)
	}
}

func TestPositiveBlocksNeverEnterCandidate(t *testing.T) {
	g := newGuard(t, baseConfig())
	for i := 0; i < 4; i++ {
		d := mustObserve(t, g, "L", 0.4)
		if d.Candidate || d.Count != 0 || d.Inverted {
			t.Fatalf("positive block %d decision = %+v, want no candidate and no count", i+1, d)
		}
	}
	if err := g.Apply("L"); !errors.Is(err, impl.ErrNotCandidate) {
		t.Fatalf("Apply after positive blocks error = %v, want ErrNotCandidate", err)
	}
	if st := mustState(t, g, "L"); st.Inverted || st.EnterCount != 0 || st.Candidate {
		t.Fatalf("state after positive blocks = %+v, want a clean channel", st)
	}
	if stats := g.Stats(); stats.CandidateBlocks != 0 || stats.Flips != 0 {
		t.Fatalf("stats after positive blocks = %+v, want no candidate blocks and no flips", stats)
	}
}

func TestWindowReachedMakesCandidateAndApplyFlips(t *testing.T) {
	g := newGuard(t, baseConfig())
	mustObserve(t, g, "L", -0.85)
	mustObserve(t, g, "L", -0.9)
	reached := mustObserve(t, g, "L", -0.95)
	if !reached.Candidate || reached.Direction != impl.DirectionFlip || reached.Count != 3 || reached.Inverted {
		t.Fatalf("window-reaching decision = %+v, want a flip candidate at the window", reached)
	}
	st := mustState(t, g, "L")
	if !st.Candidate || st.Direction != impl.DirectionFlip || st.EnterCount != 3 || st.ExitCount != 0 || st.Inverted {
		t.Fatalf("state at the window = %+v, want a flip candidate at the window", st)
	}
	mustApply(t, g, "L")
	st = mustState(t, g, "L")
	if !st.Inverted || st.Candidate || st.EnterCount != 0 || st.ExitCount != 0 {
		t.Fatalf("state after Apply = %+v, want the polarity flipped and the counters cleared", st)
	}
	if c := g.Counters(); c["L"] != 0 {
		t.Fatalf("Counters()[L] after Apply = %d, want 0", c["L"])
	}
	if err := g.Apply("L"); !errors.Is(err, impl.ErrNotCandidate) {
		t.Fatalf("repeated Apply error = %v, want ErrNotCandidate", err)
	}
	if stats := g.Stats(); stats.Flips != 1 || stats.Inverted != 1 {
		t.Fatalf("stats after Apply = %+v, want one flip and one inverted channel", stats)
	}
}

func TestReversalResetsWindowCount(t *testing.T) {
	g := newGuard(t, baseConfig())
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "L", -0.9)
	reversed := mustObserve(t, g, "L", 0.9)
	if reversed.Count != 0 || reversed.Candidate {
		t.Fatalf("decision after a sign reversal = %+v, want the window restarted", reversed)
	}
	if c := g.Counters(); c["L"] != 0 {
		t.Fatalf("Counters()[L] after a sign reversal = %d, want 0", c["L"])
	}
	mustObserve(t, g, "L", -0.9)
	inBand := mustObserve(t, g, "L", -0.2)
	if inBand.Count != 0 || inBand.Candidate {
		t.Fatalf("decision after a block inside the band = %+v, want the window restarted", inBand)
	}
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "L", -0.9)
	reached := mustObserve(t, g, "L", -0.9)
	if !reached.Candidate || reached.Count != 3 || reached.Inverted {
		t.Fatalf("decision after three fresh negative blocks = %+v, want a flip candidate", reached)
	}
	mustApply(t, g, "L")
	if st := mustState(t, g, "L"); !st.Inverted {
		t.Fatalf("state after Apply = %+v, want the polarity flipped", st)
	}
}

func TestCountsNeverExceedWindow(t *testing.T) {
	g := newGuard(t, impl.Config{
		Channels:    []string{"L"},
		Enter:       0.8,
		Exit:        0.5,
		Blocks:      2,
		MaxChannels: 4,
	})
	var last impl.Decision
	for i := 0; i < 6; i++ {
		last = mustObserve(t, g, "L", -0.9)
	}
	if last.Count != 2 || !last.Candidate {
		t.Fatalf("decision after six blocks = %+v, want the count capped at the window", last)
	}
	if c := g.Counters(); c["L"] != 2 {
		t.Fatalf("Counters()[L] after six blocks = %d, want the window cap 2", c["L"])
	}
	st := mustState(t, g, "L")
	if st.EnterCount != 2 || st.ExitCount != 0 {
		t.Fatalf("state after six blocks = %+v, want the count capped at the window", st)
	}
	mustApply(t, g, "L")
	if st := mustState(t, g, "L"); !st.Inverted {
		t.Fatalf("state after Apply = %+v, want the polarity flipped", st)
	}
}

func TestExitWindowKeepsFlipUntilFull(t *testing.T) {
	g := newGuard(t, baseConfig())
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "L", -0.9)
	mustApply(t, g, "L")
	if st := mustState(t, g, "L"); !st.Inverted {
		t.Fatalf("state before the exit window = %+v, want the polarity flipped", st)
	}

	atGate := mustObserve(t, g, "L", 0.5)
	if atGate.Count != 0 || atGate.Candidate || !atGate.Inverted {
		t.Fatalf("decision exactly at the exit gate = %+v, want no exit block counted", atGate)
	}
	first := mustObserve(t, g, "L", 0.7)
	if first.Count != 1 || first.Candidate || !first.Inverted || first.Direction != impl.DirectionNone {
		t.Fatalf("first exit block decision = %+v, want one exit block counted", first)
	}
	second := mustObserve(t, g, "L", 0.75)
	if second.Count != 2 || second.Candidate || !second.Inverted {
		t.Fatalf("second exit block decision = %+v, want two exit blocks counted", second)
	}
	if err := g.Apply("L"); !errors.Is(err, impl.ErrNotCandidate) {
		t.Fatalf("Apply below the exit window error = %v, want ErrNotCandidate", err)
	}
	if st := mustState(t, g, "L"); !st.Inverted || st.ExitCount != 2 {
		t.Fatalf("state below the exit window = %+v, want the flip kept with two exit blocks", st)
	}
	third := mustObserve(t, g, "L", 0.6)
	if !third.Candidate || third.Direction != impl.DirectionRevert || third.Count != 3 || !third.Inverted {
		t.Fatalf("third exit block decision = %+v, want a revert candidate at the window", third)
	}
	mustApply(t, g, "L")
	if st := mustState(t, g, "L"); st.Inverted || st.Candidate {
		t.Fatalf("state after the revert = %+v, want the polarity back to normal", st)
	}
	if stats := g.Stats(); stats.Flips != 2 {
		t.Fatalf("Flips after one flip and one revert = %d, want 2", stats.Flips)
	}
}

func TestResetClearsOnlyOneChannel(t *testing.T) {
	g := newGuard(t, baseConfig())
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "R", -0.9)
	if err := g.Reset("L"); err != nil {
		t.Fatalf("Reset(L) failed: %v", err)
	}
	stL := mustState(t, g, "L")
	if stL.EnterCount != 0 || stL.Inverted || stL.Candidate || stL.Window != 3 {
		t.Fatalf("state of L after Reset = %+v, want a clean channel with the gates kept", stL)
	}
	stR := mustState(t, g, "R")
	if stR.EnterCount != 1 || stR.Inverted {
		t.Fatalf("state of R after Reset(L) = %+v, want the one counted block kept", stR)
	}
	if c := g.Counters(); c["L"] != 0 || c["R"] != 1 {
		t.Fatalf("Counters after Reset(L) = %v, want L at 0 and R at 1", c)
	}
	if stats := g.Stats(); stats.ObservedBlocks != 3 || stats.Channels != 3 {
		t.Fatalf("stats after Reset(L) = %+v, want three observations over three channels", stats)
	}
	if err := g.InvalidateLayout(); err != nil {
		t.Fatalf("InvalidateLayout failed: %v", err)
	}
	if c := g.Counters(); len(c) != 3 {
		t.Fatalf("Counters after InvalidateLayout has %d channels, want the three registered channels", len(c))
	}
	if _, err := g.State("C"); err != nil {
		t.Fatalf("State(C) after InvalidateLayout failed: %v", err)
	}
}

func TestStatsTrackPerChannelWork(t *testing.T) {
	g := newGuard(t, baseConfig())
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "L", -0.9)
	mustApply(t, g, "L")
	mustObserve(t, g, "L", 0.6)
	mustObserve(t, g, "R", 0.1)

	stats := g.Stats()
	if stats.Channels != 3 || stats.Inverted != 1 {
		t.Fatalf("stats summary = %+v, want three channels and one inverted", stats)
	}
	if stats.ObservedBlocks != 5 || stats.Flips != 1 || stats.CandidateBlocks != 1 {
		t.Fatalf("stats totals = %+v, want 5 observations, 1 flip and 1 candidate block", stats)
	}
	l := stats.ByChannel["L"]
	if l.Channel != "L" || l.ObservedBlocks != 4 || l.Flips != 1 || l.CandidateBlocks != 1 {
		t.Fatalf("stats of L = %+v, want 4 observations, 1 flip and 1 candidate block", l)
	}
	r := stats.ByChannel["R"]
	if r.ObservedBlocks != 1 || r.Flips != 0 || r.CandidateBlocks != 0 {
		t.Fatalf("stats of R = %+v, want 1 observation without flips or candidates", r)
	}
	c := stats.ByChannel["C"]
	if c.ObservedBlocks != 0 || c.Flips != 0 || c.CandidateBlocks != 0 {
		t.Fatalf("stats of C = %+v, want an untouched channel", c)
	}
}

func TestSnapshotRestoreKeepsCountsAndMark(t *testing.T) {
	g := newGuard(t, impl.Config{
		Channels:    []string{"L", "R"},
		Enter:       0.8,
		Exit:        0.5,
		Blocks:      3,
		MaxChannels: 4,
	})
	mustObserve(t, g, "R", -0.9)
	mustObserve(t, g, "R", -0.9)
	mustObserve(t, g, "R", -0.9)
	mustApply(t, g, "R")
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "L", -0.9)

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := g.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if st := mustState(t, g, "L"); st.EnterCount != 2 || st.Inverted || st.Window != 3 {
		t.Fatalf("state of L after rejected Restore = %+v, want the two counted blocks kept", st)
	}
	if st := mustState(t, g, "R"); !st.Inverted {
		t.Fatalf("state of R after rejected Restore = %+v, want the applied mark kept", st)
	}

	other := newGuard(t, impl.Config{
		Channels:    []string{"X"},
		Enter:       0.95,
		Exit:        0.9,
		Blocks:      5,
		MaxChannels: 2,
	})
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stL := mustState(t, other, "L")
	if stL.EnterCount != 2 || stL.Inverted || stL.Window != 3 {
		t.Fatalf("restored state of L = %+v, want the two counted blocks under window 3", stL)
	}
	if st := mustState(t, other, "R"); !st.Inverted || st.Candidate {
		t.Fatalf("restored state of R = %+v, want the applied mark without a pending candidate", st)
	}
	inBand := mustObserve(t, other, "L", -0.75)
	if inBand.Count != 0 || inBand.Candidate {
		t.Fatalf("decision inside the restored enter gate = %+v, want the restored gate of 0.8 respected", inBand)
	}
	mustObserve(t, other, "L", -0.85)
	mustObserve(t, other, "L", -0.9)
	reached := mustObserve(t, other, "L", -0.9)
	if !reached.Candidate || reached.Count != 3 {
		t.Fatalf("decision after three fresh negative blocks = %+v, want a flip candidate at the restored window", reached)
	}
	mustApply(t, other, "L")
	if st := mustState(t, other, "L"); !st.Inverted {
		t.Fatalf("state after Apply on the restored guard = %+v, want the polarity flipped", st)
	}
}

func TestRestoreKeepsPendingCandidateAndDoesNotRepeatFlip(t *testing.T) {
	g := newGuard(t, impl.Config{
		Channels:    []string{"L"},
		Enter:       0.8,
		Exit:        0.5,
		Blocks:      2,
		MaxChannels: 4,
	})
	mustObserve(t, g, "L", -0.9)
	mustObserve(t, g, "L", -0.9)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot of a pending candidate failed: %v", err)
	}
	restored := newGuard(t, baseConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore of a pending candidate failed: %v", err)
	}
	st := mustState(t, restored, "L")
	if !st.Candidate || st.EnterCount != 2 || st.Inverted {
		t.Fatalf("restored pending state = %+v, want the candidate preserved without extra counting", st)
	}
	mustApply(t, restored, "L")
	st = mustState(t, restored, "L")
	if !st.Inverted || st.Candidate || st.EnterCount != 0 {
		t.Fatalf("state after Apply on the restored guard = %+v, want exactly one applied flip", st)
	}

	data, err = restored.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after Apply failed: %v", err)
	}
	again := newGuard(t, baseConfig())
	if err := again.Restore(data); err != nil {
		t.Fatalf("Restore after Apply failed: %v", err)
	}
	st = mustState(t, again, "L")
	if !st.Inverted || st.Candidate || st.EnterCount != 0 || st.ExitCount != 0 {
		t.Fatalf("restored applied state = %+v, want the flip kept without a repeated flip", st)
	}
	if err := again.Apply("L"); !errors.Is(err, impl.ErrNotCandidate) {
		t.Fatalf("Apply after restoring an applied flip error = %v, want ErrNotCandidate", err)
	}
	if stats := again.Stats(); stats.Flips != 1 || stats.Inverted != 1 {
		t.Fatalf("restored stats = %+v, want the single applied flip counted", stats)
	}
}

func TestDeterministicReplay(t *testing.T) {
	sequence := []float64{-0.9, -0.75, -0.85, -0.82, -0.95, -0.2, -0.9, -0.9, -0.9, 0.2, 0.6, 0.6, 0.7, -0.9, 0.1}
	run := func() ([]bool, impl.HysteresisState, impl.GuardStats) {
		g := newGuard(t, baseConfig())
		marks := make([]bool, 0, len(sequence))
		for _, coherence := range sequence {
			d := mustObserve(t, g, "L", coherence)
			if d.Candidate {
				mustApply(t, g, "L")
			}
			marks = append(marks, mustState(t, g, "L").Inverted)
		}
		return marks, mustState(t, g, "L"), g.Stats()
	}
	marks1, state1, stats1 := run()
	marks2, state2, stats2 := run()
	if len(marks1) != len(sequence) || len(marks2) != len(sequence) {
		t.Fatalf("mark traces have %d and %d entries, want %d", len(marks1), len(marks2), len(sequence))
	}
	for i := range marks1 {
		if marks1[i] != marks2[i] {
			t.Fatalf("block %d mark = %v in the first replay and %v in the second", i+1, marks1[i], marks2[i])
		}
	}
	if state1 != state2 {
		t.Fatalf("final state differs between replays: %+v versus %+v", state1, state2)
	}
	if stats1.ObservedBlocks != stats2.ObservedBlocks || stats1.Flips != stats2.Flips || stats1.CandidateBlocks != stats2.CandidateBlocks || stats1.Inverted != stats2.Inverted {
		t.Fatalf("final stats differ between replays: %+v versus %+v", stats1, stats2)
	}
	want := []bool{false, false, false, false, true, true, true, true, true, true, true, true, false, false, false}
	for i := range want {
		if marks1[i] != want[i] {
			t.Fatalf("block %d mark = %v, want %v", i+1, marks1[i], want[i])
		}
	}
	if state1.Inverted || state1.EnterCount != 0 || state1.ExitCount != 0 {
		t.Fatalf("final state = %+v, want the polarity back to normal with clean counters", state1)
	}
	if stats1.ObservedBlocks != len(sequence) || stats1.Flips != 2 {
		t.Fatalf("final stats = %+v, want %d observations and 2 flips", stats1, len(sequence))
	}
}

func TestConcurrentObservesKeepChannelsIndependent(t *testing.T) {
	names := []string{"C0", "C1", "C2", "C3", "C4", "C5", "C6", "C7"}
	g := newGuard(t, impl.Config{
		Channels:    names,
		Enter:       0.8,
		Exit:        0.5,
		Blocks:      5,
		MaxChannels: 8,
	})
	const loops = 40
	start := make(chan struct{})
	errs := make(chan error, len(names))
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func(channel string) {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				if _, err := g.Observe(channel, -0.9); err != nil {
					errs <- fmt.Errorf("Observe(%q) failed: %w", channel, err)
					return
				}
			}
		}(name)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	for _, name := range names {
		st := mustState(t, g, name)
		if st.EnterCount != 5 || !st.Candidate || st.Inverted {
			t.Fatalf("state of %q = %+v, want the count capped at the five block window", name, st)
		}
	}
	stats := g.Stats()
	if stats.ObservedBlocks != len(names)*loops {
		t.Fatalf("ObservedBlocks = %d, want %d", stats.ObservedBlocks, len(names)*loops)
	}
	if stats.CandidateBlocks != len(names)*(loops-5+1) {
		t.Fatalf("CandidateBlocks = %d, want %d", stats.CandidateBlocks, len(names)*(loops-5+1))
	}
	if stats.Flips != 0 {
		t.Fatalf("Flips = %d, want no polarity change without Apply", stats.Flips)
	}
}
