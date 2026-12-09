package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-19"
)

func testConfig() impl.Config {
	return impl.Config{MaxTracks: 16, MaxCues: 4096, MaxSpan: 1 << 20, MaxShift: 1 << 18}
}

func newSheet(t *testing.T, cfg impl.Config) *impl.CueSheet {
	t.Helper()
	s, err := impl.NewCueSheet(cfg)
	if err != nil {
		t.Fatalf("NewCueSheet failed: %v", err)
	}
	if s == nil {
		t.Fatal("NewCueSheet returned nil")
	}
	return s
}

func mustTrack(t *testing.T, s *impl.CueSheet, name string, span int64) {
	t.Helper()
	if err := s.OpenTrack(name, span); err != nil {
		t.Fatalf("OpenTrack(%q, %d) failed: %v", name, span, err)
	}
}

func mustCue(t *testing.T, s *impl.CueSheet, track string, generation uint64, start, end int64) uint64 {
	t.Helper()
	id, err := s.PlaceCue(track, generation, start, end)
	if err != nil {
		t.Fatalf("PlaceCue(%q, %d, %d, %d) failed: %v", track, generation, start, end, err)
	}
	return id
}

func TestNewCueSheetRejectsDegenerateConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxTracks: -1, MaxCues: 1, MaxSpan: 1, MaxShift: 1},
		{MaxTracks: 1, MaxCues: 0, MaxSpan: 1, MaxShift: 1},
		{MaxTracks: 1, MaxCues: 1, MaxSpan: 0, MaxShift: 1},
		{MaxTracks: 1, MaxCues: 1, MaxSpan: 1, MaxShift: 0},
		{MaxTracks: 1, MaxCues: 1, MaxSpan: -4, MaxShift: 1},
	}
	for i, cfg := range cases {
		if _, err := impl.NewCueSheet(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestOpenTrackValidatesNameAndCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxSpan = 100
	s := newSheet(t, cfg)
	for _, tc := range []struct {
		name string
		span int64
	}{
		{"", 10},
		{"a", 0},
		{"a", -5},
		{"a", 101},
	} {
		if err := s.OpenTrack(tc.name, tc.span); !errors.Is(err, impl.ErrInvalidSpan) {
			t.Fatalf("name=%q span=%d: expected ErrInvalidSpan, got %v", tc.name, tc.span, err)
		}
	}
	mustTrack(t, s, "a", 100)
	info, err := s.TrackInfo("a")
	if err != nil || info.Generation != 0 || info.Span != 100 || info.Debt != 0 || info.LiveCues != 0 {
		t.Fatalf("track info: %+v err=%v", info, err)
	}
	if st := s.Stats(); st.Tracks != 1 || st.Rejected != 4 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestOpenTrackRejectsDuplicateAndTrackLimit(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTracks = 1
	s := newSheet(t, cfg)
	mustTrack(t, s, "a", 10)
	if err := s.OpenTrack("b", 10); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("second track: expected ErrCapacityExceeded, got %v", err)
	}
	if err := s.OpenTrack("a", 20); !errors.Is(err, impl.ErrTrackExists) {
		t.Fatalf("duplicate track: expected ErrTrackExists, got %v", err)
	}
	if _, err := s.TrackInfo("b"); !errors.Is(err, impl.ErrUnknownTrack) {
		t.Fatalf("unknown track: expected ErrUnknownTrack, got %v", err)
	}
	info, _ := s.TrackInfo("a")
	if info.Span != 10 || info.LiveCues != 0 {
		t.Fatalf("track changed after rejections: %+v", info)
	}
	if st := s.Stats(); st.Tracks != 1 || st.Rejected != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestPlaceCueRejectsUnknownTrackAndStaleGeneration(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	if _, err := s.PlaceCue("ghost", 0, 0, 1); !errors.Is(err, impl.ErrUnknownTrack) {
		t.Fatalf("unknown track: got %v", err)
	}
	if _, err := s.PlaceCue("a", 1, 0, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("future generation: got %v", err)
	}
	id := mustCue(t, s, "a", 0, 0, 1)
	if err := s.BumpGeneration("a", 2); err != nil {
		t.Fatalf("BumpGeneration failed: %v", err)
	}
	if _, err := s.PlaceCue("a", 0, 2, 3); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation after bump: got %v", err)
	}
	cue, _ := s.CueInfo(id)
	if cue.Live {
		t.Fatalf("cue survived generation bump: %+v", cue)
	}
	if st := s.Stats(); st.Rejected != 3 || st.LiveCues != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestPlaceCueRejectsMalformedRange(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	for _, tc := range []struct {
		start int64
		end   int64
	}{
		{-1, 2},
		{3, 3},
		{5, 4},
		{10, 11},
		{9, 11},
	} {
		if _, err := s.PlaceCue("a", 0, tc.start, tc.end); !errors.Is(err, impl.ErrInvalidCue) {
			t.Fatalf("start=%d end=%d: expected ErrInvalidCue, got %v", tc.start, tc.end, err)
		}
	}
	mustCue(t, s, "a", 0, 0, 1)
	if st := s.Stats(); st.LiveCues != 1 || st.Rejected != 5 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestPlaceCueRejectsOverlapButAllowsTouching(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 20)
	mustCue(t, s, "a", 0, 0, 5)
	mustCue(t, s, "a", 0, 5, 9)
	for _, tc := range []struct {
		start int64
		end   int64
	}{
		{4, 6},
		{1, 2},
		{8, 12},
	} {
		if _, err := s.PlaceCue("a", 0, tc.start, tc.end); !errors.Is(err, impl.ErrOverlap) {
			t.Fatalf("start=%d end=%d: expected ErrOverlap, got %v", tc.start, tc.end, err)
		}
	}
	id := mustCue(t, s, "a", 0, 9, 12)
	cue, _ := s.CueInfo(id)
	if !cue.Live || cue.Start != 9 || cue.End != 12 {
		t.Fatalf("touching cue: %+v", cue)
	}
	if st := s.Stats(); st.LiveCues != 3 || st.Rejected != 3 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestPlaceCueExactTimelineCapacity(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	mustCue(t, s, "a", 0, 0, 4)
	id := mustCue(t, s, "a", 0, 4, 10)
	cue, _ := s.CueInfo(id)
	if cue.Start != 4 || cue.End != 10 || !cue.Live {
		t.Fatalf("cue at span: %+v", cue)
	}
	if _, err := s.PlaceCue("a", 0, 10, 11); !errors.Is(err, impl.ErrInvalidCue) {
		t.Fatalf("beyond span: got %v", err)
	}
	if _, err := s.PlaceCue("a", 0, 0, 1); !errors.Is(err, impl.ErrOverlap) {
		t.Fatalf("overlap at span: got %v", err)
	}
	info, _ := s.TrackInfo("a")
	if info.LiveCues != 2 || info.Span != 10 {
		t.Fatalf("track info: %+v", info)
	}
}

func TestGlobalCueCapacityExhaustedAndFreed(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCues = 2
	s := newSheet(t, cfg)
	mustTrack(t, s, "a", 10)
	mustTrack(t, s, "b", 10)
	idA := mustCue(t, s, "a", 0, 0, 1)
	mustCue(t, s, "b", 0, 0, 1)
	if _, err := s.PlaceCue("a", 0, 2, 3); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("global capacity: got %v", err)
	}
	if err := s.RetireCue(idA); err != nil {
		t.Fatalf("RetireCue failed: %v", err)
	}
	id := mustCue(t, s, "a", 0, 2, 3)
	cue, _ := s.CueInfo(id)
	if !cue.Live {
		t.Fatalf("replacement cue not live: %+v", cue)
	}
	if st := s.Stats(); st.LiveCues != 2 || st.Rejected != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRetireCueLifecycleAndDoubleRetire(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	id := mustCue(t, s, "a", 0, 0, 2)
	if err := s.RetireCue(id); err != nil {
		t.Fatalf("RetireCue failed: %v", err)
	}
	cue, err := s.CueInfo(id)
	if err != nil || cue.Live || cue.Start != 0 || cue.End != 2 || cue.Generation != 0 {
		t.Fatalf("retired cue info: %+v err=%v", cue, err)
	}
	info, _ := s.TrackInfo("a")
	if info.LiveCues != 0 {
		t.Fatalf("track still counts retired cue: %+v", info)
	}
	again := mustCue(t, s, "a", 0, 0, 2)
	if again == id {
		t.Fatalf("cue id %d was reused", id)
	}
	if err := s.RetireCue(id); !errors.Is(err, impl.ErrCueRetired) {
		t.Fatalf("double retire: got %v", err)
	}
	if err := s.RetireCue(9999); !errors.Is(err, impl.ErrUnknownCue) {
		t.Fatalf("unknown cue: got %v", err)
	}
	if st := s.Stats(); st.Retired != 1 || st.LiveCues != 1 || st.Rejected != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRebasePositiveMovesTimeline(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 20)
	id1 := mustCue(t, s, "a", 0, 0, 2)
	id2 := mustCue(t, s, "a", 0, 4, 6)
	out, err := s.Rebase("a", 0, 3)
	if err != nil {
		t.Fatalf("Rebase failed: %v", err)
	}
	if out.Applied != 3 || out.Debt != 0 || out.Clamped != 0 {
		t.Fatalf("outcome: %+v", out)
	}
	first, _ := s.CueInfo(id1)
	second, _ := s.CueInfo(id2)
	if first.Start != 3 || first.End != 5 || second.Start != 7 || second.End != 9 {
		t.Fatalf("cues after rebase: %+v %+v", first, second)
	}
	if st := s.Stats(); st.Rebases != 1 || st.Debt != 0 || st.LiveCues != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRebaseNegativeClampsAtZero(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 20)
	id1 := mustCue(t, s, "a", 0, 5, 7)
	id2 := mustCue(t, s, "a", 0, 10, 12)
	out, err := s.Rebase("a", 0, -3)
	if err != nil {
		t.Fatalf("Rebase failed: %v", err)
	}
	if out.Applied != -3 || out.Clamped != 0 || out.Debt != 0 {
		t.Fatalf("outcome: %+v", out)
	}
	out, err = s.Rebase("a", 0, -2)
	if err != nil {
		t.Fatalf("second Rebase failed: %v", err)
	}
	if out.Applied != -2 || out.Clamped != 0 || out.Debt != 0 {
		t.Fatalf("second outcome: %+v", out)
	}
	first, _ := s.CueInfo(id1)
	second, _ := s.CueInfo(id2)
	if first.Start != 0 || second.Start != 5 {
		t.Fatalf("cues after clamp: %+v %+v", first, second)
	}
	info, _ := s.TrackInfo("a")
	if info.Debt != 0 {
		t.Fatalf("debt=%d after exact clamp", info.Debt)
	}
}

func TestRebaseNegativeAccruesDebt(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 20)
	id := mustCue(t, s, "a", 0, 0, 2)
	out, err := s.Rebase("a", 0, -4)
	if err != nil {
		t.Fatalf("Rebase failed: %v", err)
	}
	if out.Applied != 0 || out.Debt != 4 || out.Clamped != 4 {
		t.Fatalf("outcome: %+v", out)
	}
	out, err = s.Rebase("a", 0, -2)
	if err != nil {
		t.Fatalf("second Rebase failed: %v", err)
	}
	if out.Applied != 0 || out.Debt != 6 || out.Clamped != 2 {
		t.Fatalf("second outcome: %+v", out)
	}
	cue, _ := s.CueInfo(id)
	if cue.Start != 0 || cue.End != 2 {
		t.Fatalf("cue moved below zero: %+v", cue)
	}
	info, _ := s.TrackInfo("a")
	if info.Debt != 6 {
		t.Fatalf("track debt=%d, want 6", info.Debt)
	}
	if st := s.Stats(); st.Debt != 6 || st.Rebases != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRebasePositiveSettlesDebtFirst(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 20)
	id := mustCue(t, s, "a", 0, 1, 3)
	out, err := s.Rebase("a", 0, -4)
	if err != nil {
		t.Fatalf("negative Rebase failed: %v", err)
	}
	if out.Applied != -1 || out.Debt != 3 || out.Clamped != 3 {
		t.Fatalf("negative outcome: %+v", out)
	}
	out, err = s.Rebase("a", 0, 7)
	if err != nil {
		t.Fatalf("positive Rebase failed: %v", err)
	}
	if out.Applied != 4 || out.Debt != 0 || out.Clamped != 0 {
		t.Fatalf("positive outcome: %+v", out)
	}
	cue, _ := s.CueInfo(id)
	if cue.Start != 4 || cue.End != 6 {
		t.Fatalf("cue after debt settlement: %+v", cue)
	}
}

func TestRebaseRejectsZeroAndOversizedDelta(t *testing.T) {
	cfg := testConfig()
	cfg.MaxShift = 10
	s := newSheet(t, cfg)
	mustTrack(t, s, "a", 20)
	id := mustCue(t, s, "a", 0, 0, 1)
	if _, err := s.Rebase("a", 0, 0); !errors.Is(err, impl.ErrInvalidShift) {
		t.Fatalf("zero delta: got %v", err)
	}
	if _, err := s.Rebase("a", 0, 11); !errors.Is(err, impl.ErrShiftTooLarge) {
		t.Fatalf("positive oversized: got %v", err)
	}
	if _, err := s.Rebase("a", 0, -11); !errors.Is(err, impl.ErrShiftTooLarge) {
		t.Fatalf("negative oversized: got %v", err)
	}
	cue, _ := s.CueInfo(id)
	if cue.Start != 0 || cue.End != 1 {
		t.Fatalf("cue moved on rejection: %+v", cue)
	}
	if st := s.Stats(); st.Rebases != 0 || st.Rejected != 3 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRebaseCapacityRejectionIsAtomic(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	id := mustCue(t, s, "a", 0, 1, 9)
	out, err := s.Rebase("a", 0, -4)
	if err != nil {
		t.Fatalf("negative Rebase failed: %v", err)
	}
	if out.Applied != -1 || out.Debt != 3 {
		t.Fatalf("negative outcome: %+v", out)
	}
	if _, err := s.Rebase("a", 0, 6); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	cue, _ := s.CueInfo(id)
	if cue.Start != 0 || cue.End != 8 {
		t.Fatalf("cue moved on capacity rejection: %+v", cue)
	}
	info, _ := s.TrackInfo("a")
	if info.Debt != 3 {
		t.Fatalf("debt=%d after rejected rebase, want 3", info.Debt)
	}
	if st := s.Stats(); st.Rebases != 1 || st.Rejected != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRebaseEmptyTrackAppliesNothing(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	for _, delta := range []int64{5, -5} {
		out, err := s.Rebase("a", 0, delta)
		if err != nil {
			t.Fatalf("Rebase(%d) failed: %v", delta, err)
		}
		if out.Applied != 0 || out.Debt != 0 || out.Clamped != 0 {
			t.Fatalf("Rebase(%d) outcome: %+v", delta, out)
		}
	}
	info, _ := s.TrackInfo("a")
	if info.Debt != 0 || info.LiveCues != 0 {
		t.Fatalf("empty track info: %+v", info)
	}
	if st := s.Stats(); st.Rebases != 2 || st.Debt != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestBumpGenerationInvalidatesCuesAndResetsDebt(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 20)
	id1 := mustCue(t, s, "a", 0, 1, 3)
	id2 := mustCue(t, s, "a", 0, 5, 7)
	if _, err := s.Rebase("a", 0, -2); err != nil {
		t.Fatalf("Rebase failed: %v", err)
	}
	if err := s.BumpGeneration("a", 3); err != nil {
		t.Fatalf("BumpGeneration failed: %v", err)
	}
	for _, id := range []uint64{id1, id2} {
		cue, _ := s.CueInfo(id)
		if cue.Live {
			t.Fatalf("cue %d still live after bump", id)
		}
	}
	info, _ := s.TrackInfo("a")
	if info.Generation != 3 || info.Debt != 0 || info.LiveCues != 0 {
		t.Fatalf("track info after bump: %+v", info)
	}
	mustCue(t, s, "a", 3, 0, 2)
	if _, err := s.PlaceCue("a", 2, 3, 4); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation after bump: got %v", err)
	}
	if st := s.Stats(); st.Invalidated != 2 || st.GenerationBumps != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestBumpGenerationRejectsRegressionReuseAndUnknown(t *testing.T) {
	s := newSheet(t, testConfig())
	if err := s.BumpGeneration("ghost", 1); !errors.Is(err, impl.ErrUnknownTrack) {
		t.Fatalf("unknown track: got %v", err)
	}
	mustTrack(t, s, "a", 10)
	if err := s.BumpGeneration("a", 2); err != nil {
		t.Fatalf("BumpGeneration failed: %v", err)
	}
	id := mustCue(t, s, "a", 2, 0, 1)
	if err := s.BumpGeneration("a", 2); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("same generation: got %v", err)
	}
	if err := s.BumpGeneration("a", 1); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("older generation: got %v", err)
	}
	info, _ := s.TrackInfo("a")
	if info.Generation != 2 {
		t.Fatalf("generation regressed to %d", info.Generation)
	}
	cue, _ := s.CueInfo(id)
	if !cue.Live {
		t.Fatal("cue died on rejected generation change")
	}
	if st := s.Stats(); st.Rejected != 3 || st.GenerationBumps != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestBumpGenerationFreesGlobalCueSlots(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCues = 1
	s := newSheet(t, cfg)
	mustTrack(t, s, "a", 10)
	old := mustCue(t, s, "a", 0, 0, 1)
	if _, err := s.PlaceCue("a", 0, 1, 2); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("global capacity: got %v", err)
	}
	if err := s.BumpGeneration("a", 1); err != nil {
		t.Fatalf("BumpGeneration failed: %v", err)
	}
	mustCue(t, s, "a", 1, 0, 1)
	cue, _ := s.CueInfo(old)
	if cue.Live {
		t.Fatalf("old cue still live: %+v", cue)
	}
	if st := s.Stats(); st.LiveCues != 1 || st.Invalidated != 1 || st.Rejected != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRebaseStaleGenerationAfterBumpRejected(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	mustCue(t, s, "a", 0, 0, 2)
	if err := s.BumpGeneration("a", 1); err != nil {
		t.Fatalf("first bump: %v", err)
	}
	id := mustCue(t, s, "a", 1, 0, 2)
	if err := s.BumpGeneration("a", 2); err != nil {
		t.Fatalf("second bump: %v", err)
	}
	if _, err := s.Rebase("a", 1, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale rebase: got %v", err)
	}
	cue, _ := s.CueInfo(id)
	if cue.Live {
		t.Fatalf("stale generation cue survived: %+v", cue)
	}
	out, err := s.Rebase("a", 2, 1)
	if err != nil || out.Applied != 0 {
		t.Fatalf("empty current generation rebase: %+v err=%v", out, err)
	}
	if st := s.Stats(); st.Rejected != 1 || st.LiveCues != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestDropBeforeRetiresOnlyDueCuesAtBoundary(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 20)
	id1 := mustCue(t, s, "a", 0, 0, 2)
	id2 := mustCue(t, s, "a", 0, 2, 5)
	id3 := mustCue(t, s, "a", 0, 5, 9)
	if n, err := s.DropBefore("a", 0, -1); err != nil || n != 0 {
		t.Fatalf("DropBefore(-1) = %d, %v", n, err)
	}
	if n, err := s.DropBefore("a", 0, 2); err != nil || n != 1 {
		t.Fatalf("DropBefore(2) = %d, %v", n, err)
	}
	first, _ := s.CueInfo(id1)
	second, _ := s.CueInfo(id2)
	third, _ := s.CueInfo(id3)
	if first.Live || !second.Live || !third.Live {
		t.Fatalf("boundary drop wrong: %+v %+v %+v", first, second, third)
	}
	if n, err := s.DropBefore("a", 0, 5); err != nil || n != 1 {
		t.Fatalf("DropBefore(5) = %d, %v", n, err)
	}
	second, _ = s.CueInfo(id2)
	third, _ = s.CueInfo(id3)
	if second.Live || !third.Live {
		t.Fatalf("second boundary drop wrong: %+v %+v", second, third)
	}
	if st := s.Stats(); st.Dropped != 2 || st.LiveCues != 1 || st.Rejected != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestDropBeforeIdempotentAndRejectsStaleGeneration(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 20)
	mustCue(t, s, "a", 0, 0, 5)
	if n, err := s.DropBefore("a", 0, 5); err != nil || n != 1 {
		t.Fatalf("first drop = %d, %v", n, err)
	}
	if n, err := s.DropBefore("a", 0, 5); err != nil || n != 0 {
		t.Fatalf("second drop = %d, %v", n, err)
	}
	if err := s.BumpGeneration("a", 2); err != nil {
		t.Fatalf("BumpGeneration failed: %v", err)
	}
	if _, err := s.DropBefore("a", 1, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale drop: got %v", err)
	}
	if _, err := s.DropBefore("ghost", 2, 10); !errors.Is(err, impl.ErrUnknownTrack) {
		t.Fatalf("unknown track drop: got %v", err)
	}
	if st := s.Stats(); st.Dropped != 1 || st.Rejected != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestSnapshotRestoreRoundTripPreservesDebtAndGenerations(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 50)
	mustTrack(t, s, "b", 40)
	idA1 := mustCue(t, s, "a", 0, 1, 3)
	idA2 := mustCue(t, s, "a", 0, 3, 5)
	if err := s.RetireCue(idA1); err != nil {
		t.Fatalf("RetireCue failed: %v", err)
	}
	if _, err := s.Rebase("a", 0, -4); err != nil {
		t.Fatalf("Rebase failed: %v", err)
	}
	idB1 := mustCue(t, s, "b", 0, 0, 2)
	if err := s.BumpGeneration("b", 4); err != nil {
		t.Fatalf("BumpGeneration failed: %v", err)
	}
	idB2 := mustCue(t, s, "b", 4, 0, 2)
	first, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	second, err := s.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("snapshot bytes are not deterministic")
	}
	fresh := newSheet(t, impl.Config{MaxTracks: 1, MaxCues: 1, MaxSpan: 10, MaxShift: 10})
	if err := fresh.Restore(first); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	infoA, _ := fresh.TrackInfo("a")
	infoB, _ := fresh.TrackInfo("b")
	if infoA.Generation != 0 || infoA.Span != 50 || infoA.Debt != 1 || infoA.LiveCues != 1 {
		t.Fatalf("restored track a: %+v", infoA)
	}
	if infoB.Generation != 4 || infoB.Span != 40 || infoB.Debt != 0 || infoB.LiveCues != 1 {
		t.Fatalf("restored track b: %+v", infoB)
	}
	checks := []struct {
		id    uint64
		live  bool
		gen   uint64
		start int64
		end   int64
	}{
		{idA1, false, 0, 1, 3},
		{idA2, true, 0, 0, 2},
		{idB1, false, 0, 0, 2},
		{idB2, true, 4, 0, 2},
	}
	for _, tc := range checks {
		cue, err := fresh.CueInfo(tc.id)
		if err != nil || cue.Live != tc.live || cue.Generation != tc.gen || cue.Start != tc.start || cue.End != tc.end {
			t.Fatalf("cue %d: %+v err=%v", tc.id, cue, err)
		}
	}
	st := fresh.Stats()
	if st.Tracks != 2 || st.LiveCues != 2 || st.Debt != 1 || st.Placed != 4 || st.Retired != 1 {
		t.Fatalf("restored stats: %+v", st)
	}
	if st.Invalidated != 1 || st.GenerationBumps != 1 || st.Rebases != 1 || st.Restored != 1 {
		t.Fatalf("restored counters: %+v", st)
	}
	out, err := fresh.Rebase("a", 0, 5)
	if err != nil || out.Applied != 4 || out.Debt != 0 {
		t.Fatalf("rebase after restore: %+v err=%v", out, err)
	}
	cueA2, _ := fresh.CueInfo(idA2)
	if cueA2.Start != 4 || cueA2.End != 6 {
		t.Fatalf("cue after restored debt settlement: %+v", cueA2)
	}
	if _, err := fresh.PlaceCue("b", 3, 5, 6); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation after restore: got %v", err)
	}
	mustCue(t, fresh, "b", 4, 5, 6)
	if st := fresh.Stats(); st.Placed != 5 || st.LiveCues != 3 || st.Rejected != 1 {
		t.Fatalf("stats after resumed work: %+v", st)
	}
}

func TestRestoreRejectsCorruptJSONAtomically(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	mustCue(t, s, "a", 0, 1, 9)
	if _, err := s.Rebase("a", 0, -4); err != nil {
		t.Fatalf("Rebase failed: %v", err)
	}
	before, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	for _, data := range [][]byte{[]byte("{"), nil, []byte(""), []byte("{}")} {
		if err := s.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q): expected ErrInvalidSnapshot, got %v", data, err)
		}
		after, err := s.Snapshot()
		if err != nil {
			t.Fatalf("Snapshot after failed restore: %v", err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("state or counters changed after failed restore of %q", data)
		}
	}
	mustCue(t, s, "a", 0, 8, 9)
}

func TestRestoreRejectsGenerationInconsistencyAtomically(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	if err := s.BumpGeneration("a", 2); err != nil {
		t.Fatalf("BumpGeneration failed: %v", err)
	}
	mustCue(t, s, "a", 2, 0, 2)
	before, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	cases := []uint64{1, 5}
	for _, gen := range cases {
		var raw map[string]interface{}
		if err := json.Unmarshal(before, &raw); err != nil {
			t.Fatalf("unmarshal snapshot: %v", err)
		}
		tracks := raw["tracks"].([]interface{})
		track := tracks[0].(map[string]interface{})
		cues := track["cues"].([]interface{})
		cues[0].(map[string]interface{})["generation"] = float64(gen)
		bad, err := json.Marshal(raw)
		if err != nil {
			t.Fatalf("marshal mutated snapshot: %v", err)
		}
		if err := s.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("generation %d: expected ErrInvalidSnapshot, got %v", gen, err)
		}
		after, err := s.Snapshot()
		if err != nil {
			t.Fatalf("Snapshot after failed restore: %v", err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("state changed after generation %d restore", gen)
		}
	}
}

func TestRestoreRejectsCapacityAndIDInconsistencyAtomically(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "a", 10)
	mustCue(t, s, "a", 0, 0, 2)
	mustCue(t, s, "a", 0, 2, 4)
	if _, err := s.Rebase("a", 0, -1); err != nil {
		t.Fatalf("Rebase failed: %v", err)
	}
	before, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	mutations := []func(raw map[string]interface{}){
		func(raw map[string]interface{}) {
			tracks := raw["tracks"].([]interface{})
			tracks[0].(map[string]interface{})["debt"] = float64(-1)
		},
		func(raw map[string]interface{}) {
			tracks := raw["tracks"].([]interface{})
			cues := tracks[0].(map[string]interface{})["cues"].([]interface{})
			cues[0].(map[string]interface{})["end"] = float64(11)
		},
		func(raw map[string]interface{}) {
			raw["next_id"] = float64(2)
		},
		func(raw map[string]interface{}) {
			cfg := raw["config"].(map[string]interface{})
			cfg["max_cues"] = float64(1)
		},
		func(raw map[string]interface{}) {
			tracks := raw["tracks"].([]interface{})
			cues := tracks[0].(map[string]interface{})["cues"].([]interface{})
			cues[1].(map[string]interface{})["id"] = float64(1)
		},
	}
	for i, mutate := range mutations {
		var raw map[string]interface{}
		if err := json.Unmarshal(before, &raw); err != nil {
			t.Fatalf("unmarshal snapshot: %v", err)
		}
		mutate(raw)
		bad, err := json.Marshal(raw)
		if err != nil {
			t.Fatalf("case %d: marshal mutated snapshot: %v", i, err)
		}
		if err := s.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		after, err := s.Snapshot()
		if err != nil {
			t.Fatalf("case %d: Snapshot after failed restore: %v", i, err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("case %d: state changed after failed restore", i)
		}
	}
}

func TestConcurrentPlace64ExactGlobalCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCues = 64
	s := newSheet(t, cfg)
	names := []string{"t0", "t1", "t2", "t3"}
	for _, name := range names {
		mustTrack(t, s, name, 1000)
	}
	var wg sync.WaitGroup
	var ok, bad int64
	for _, name := range names {
		for slot := 0; slot < 16; slot++ {
			wg.Add(1)
			go func(track string, slot int) {
				defer wg.Done()
				if _, err := s.PlaceCue(track, 0, int64(10+slot*2), int64(11+slot*2)); err == nil {
					atomic.AddInt64(&ok, 1)
				} else {
					atomic.AddInt64(&bad, 1)
				}
			}(name, slot)
		}
	}
	wg.Wait()
	if ok != 64 || bad != 0 {
		t.Fatalf("phase one ok=%d bad=%d, want 64/0", ok, bad)
	}
	if st := s.Stats(); st.LiveCues != 64 || st.Rejected != 0 {
		t.Fatalf("stats after fill: %+v", st)
	}
	for _, name := range names {
		if info, _ := s.TrackInfo(name); info.LiveCues != 16 {
			t.Fatalf("track %s live=%d, want 16", name, info.LiveCues)
		}
	}
	var capErr, otherErr int64
	for _, name := range names {
		for slot := 0; slot < 16; slot++ {
			wg.Add(1)
			go func(track string, slot int) {
				defer wg.Done()
				if _, err := s.PlaceCue(track, 0, int64(500+slot*2), int64(501+slot*2)); errors.Is(err, impl.ErrCapacityExceeded) {
					atomic.AddInt64(&capErr, 1)
				} else {
					atomic.AddInt64(&otherErr, 1)
				}
			}(name, slot)
		}
	}
	wg.Wait()
	if capErr != 64 || otherErr != 0 {
		t.Fatalf("phase two capErr=%d otherErr=%d", capErr, otherErr)
	}
	if st := s.Stats(); st.LiveCues != 64 || st.Rejected != 64 {
		t.Fatalf("stats after oversubscription: %+v", st)
	}
}

func TestConcurrentPlace128ExactGlobalCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCues = 128
	cfg.MaxSpan = 2000
	s := newSheet(t, cfg)
	names := []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6", "t7"}
	for _, name := range names {
		mustTrack(t, s, name, 2000)
	}
	ids := make([]uint64, 128)
	var wg sync.WaitGroup
	var ok int64
	for ti, name := range names {
		for slot := 0; slot < 16; slot++ {
			wg.Add(1)
			go func(track string, slot, index int) {
				defer wg.Done()
				id, err := s.PlaceCue(track, 0, int64(10+slot*2), int64(11+slot*2))
				if err != nil {
					return
				}
				ids[index] = id
				atomic.AddInt64(&ok, 1)
			}(name, slot, ti*16+slot)
		}
	}
	wg.Wait()
	if ok != 128 {
		t.Fatalf("phase one ok=%d, want 128", ok)
	}
	for i, id := range ids {
		if id == 0 {
			t.Fatalf("missing id at %d", i)
		}
	}
	if st := s.Stats(); st.LiveCues != 128 || st.Rejected != 0 {
		t.Fatalf("stats after fill: %+v", st)
	}
	var capErr int64
	for _, name := range names {
		for slot := 0; slot < 16; slot++ {
			wg.Add(1)
			go func(track string, slot int) {
				defer wg.Done()
				if _, err := s.PlaceCue(track, 0, int64(300+slot*2), int64(301+slot*2)); errors.Is(err, impl.ErrCapacityExceeded) {
					atomic.AddInt64(&capErr, 1)
				}
			}(name, slot)
		}
	}
	wg.Wait()
	if capErr != 128 {
		t.Fatalf("phase two capacity errors=%d, want 128", capErr)
	}
	var retired int64
	for _, id := range ids {
		wg.Add(1)
		go func(id uint64) {
			defer wg.Done()
			if err := s.RetireCue(id); err == nil {
				atomic.AddInt64(&retired, 1)
			}
		}(id)
	}
	wg.Wait()
	if retired != 128 {
		t.Fatalf("retired=%d, want 128", retired)
	}
	if st := s.Stats(); st.LiveCues != 0 || st.Retired != 128 {
		t.Fatalf("stats after retire: %+v", st)
	}
	var refill int64
	for _, name := range names {
		for slot := 0; slot < 16; slot++ {
			wg.Add(1)
			go func(track string, slot int) {
				defer wg.Done()
				if _, err := s.PlaceCue(track, 0, int64(600+slot*2), int64(601+slot*2)); err == nil {
					atomic.AddInt64(&refill, 1)
				}
			}(name, slot)
		}
	}
	wg.Wait()
	if refill != 128 {
		t.Fatalf("refill=%d, want 128", refill)
	}
	if st := s.Stats(); st.LiveCues != 128 || st.Placed != 256 || st.Rejected != 128 {
		t.Fatalf("final stats: %+v", st)
	}
}

func TestConcurrentRebaseAndRetireInterleaving(t *testing.T) {
	s := newSheet(t, testConfig())
	mustTrack(t, s, "mix", 1000)
	ids := make([]uint64, 64)
	for i := 0; i < 64; i++ {
		ids[i] = mustCue(t, s, "mix", 0, int64(i*4), int64(i*4+2))
	}
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 64; i += 2 {
		wg.Add(1)
		go func(id uint64) {
			defer wg.Done()
			if err := s.RetireCue(id); err != nil {
				errCh <- err
			}
		}(ids[i])
	}
	for r := 0; r < 32; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Rebase("mix", 0, 1); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("interleaved operation failed: %v", err)
	}
	for i := 0; i < 64; i++ {
		cue, err := s.CueInfo(ids[i])
		if err != nil {
			t.Fatalf("CueInfo(%d): %v", ids[i], err)
		}
		if i%2 == 0 {
			if cue.Live {
				t.Fatalf("even cue %d still live", i)
			}
			continue
		}
		if !cue.Live || cue.Start != int64(i*4+32) || cue.End != int64(i*4+34) {
			t.Fatalf("odd cue %d after interleaving: %+v", i, cue)
		}
	}
	st := s.Stats()
	if st.LiveCues != 32 || st.Retired != 32 || st.Rebases != 32 || st.Debt != 0 {
		t.Fatalf("stats: %+v", st)
	}
	if info, _ := s.TrackInfo("mix"); info.LiveCues != 32 || info.Debt != 0 {
		t.Fatalf("track info: %+v", info)
	}
}

func TestTradeoffTrapGlobalCapacityWithStaleGeneration(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTracks = 8
	cfg.MaxCues = 64
	cfg.MaxSpan = 2000
	cfg.MaxShift = 100
	s := newSheet(t, cfg)
	names := []string{"t0", "t1", "t2", "t3", "t4", "t5", "t6", "t7"}
	for _, name := range names {
		mustTrack(t, s, name, 2000)
		if err := s.BumpGeneration(name, 1); err != nil {
			t.Fatalf("BumpGeneration(%s): %v", name, err)
		}
	}
	prefill := make([]uint64, 32)
	for ti, name := range names {
		for j := 0; j < 4; j++ {
			prefill[ti*4+j] = mustCue(t, s, name, 1, int64(j*2), int64(j*2+1))
		}
	}
	var validOK, capErr, staleAddOK, staleAddStale, staleRebaseOK, staleRebaseStale int64
	var perTrack [8]int64
	placed := make(chan uint64, 96)
	var wg sync.WaitGroup
	for ti, name := range names {
		for j := 0; j < 12; j++ {
			wg.Add(1)
			go func(index int, track string, slot int) {
				defer wg.Done()
				id, err := s.PlaceCue(track, 1, int64(100+slot*2), int64(101+slot*2))
				if err == nil {
					atomic.AddInt64(&validOK, 1)
					atomic.AddInt64(&perTrack[index], 1)
					placed <- id
				} else if errors.Is(err, impl.ErrCapacityExceeded) {
					atomic.AddInt64(&capErr, 1)
				}
			}(ti, name, j)
		}
		for j := 0; j < 8; j++ {
			wg.Add(1)
			go func(track string, slot int) {
				defer wg.Done()
				if _, err := s.PlaceCue(track, 0, int64(500+slot), int64(501+slot)); err == nil {
					atomic.AddInt64(&staleAddOK, 1)
				} else if errors.Is(err, impl.ErrStaleGeneration) {
					atomic.AddInt64(&staleAddStale, 1)
				}
			}(name, j)
		}
	}
	for r := 0; r < 32; r++ {
		wg.Add(1)
		go func(track string) {
			defer wg.Done()
			if _, err := s.Rebase(track, 0, 5); err == nil {
				atomic.AddInt64(&staleRebaseOK, 1)
			} else if errors.Is(err, impl.ErrStaleGeneration) {
				atomic.AddInt64(&staleRebaseStale, 1)
			}
		}(names[r%8])
	}
	wg.Wait()
	close(placed)
	if validOK != 32 || capErr != 64 {
		t.Fatalf("valid=%d capErr=%d, want 32/64", validOK, capErr)
	}
	if staleAddOK != 0 || staleAddStale != 64 {
		t.Fatalf("stale add ok=%d stale=%d", staleAddOK, staleAddStale)
	}
	if staleRebaseOK != 0 || staleRebaseStale != 32 {
		t.Fatalf("stale rebase ok=%d stale=%d", staleRebaseOK, staleRebaseStale)
	}
	var perTrackSum int64
	for ti, count := range perTrack {
		perTrackSum += count
		info, err := s.TrackInfo(names[ti])
		if err != nil {
			t.Fatalf("TrackInfo(%s): %v", names[ti], err)
		}
		if info.Generation != 1 || info.LiveCues != int(4+count) || info.Debt != 0 {
			t.Fatalf("track %s after trap: %+v (valid on track=%d)", names[ti], info, count)
		}
	}
	if perTrackSum != 32 {
		t.Fatalf("per-track successes sum=%d, want 32", perTrackSum)
	}
	for _, id := range prefill {
		cue, _ := s.CueInfo(id)
		if !cue.Live || cue.Start < 0 || cue.Start >= 8 || cue.End != cue.Start+1 || cue.Generation != 1 {
			t.Fatalf("prefill cue %d was disturbed: %+v", id, cue)
		}
	}
	count := 0
	for id := range placed {
		cue, err := s.CueInfo(id)
		if err != nil || !cue.Live || cue.Generation != 1 {
			t.Fatalf("placed cue %d: %+v err=%v", id, cue, err)
		}
		if cue.Start < 100 || cue.Start > 122 || cue.Start%2 != 0 || cue.End != cue.Start+1 {
			t.Fatalf("placed cue %d outside valid band: %+v", id, cue)
		}
		count++
	}
	if count != 32 {
		t.Fatalf("placed channel count=%d, want 32", count)
	}
	st := s.Stats()
	if st.LiveCues != 64 || st.Placed != 64 || st.Rejected != 160 || st.Rebases != 0 || st.Debt != 0 {
		t.Fatalf("final stats: %+v", st)
	}
}
