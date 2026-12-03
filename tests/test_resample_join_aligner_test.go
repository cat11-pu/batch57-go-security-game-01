package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-17"
)

func newAligner(t *testing.T, padLimit int) *impl.ResampleJoinAligner {
	t.Helper()
	a := impl.NewResampleJoinAligner(impl.Config{PadLimit: padLimit})
	if a == nil {
		t.Fatal("NewResampleJoinAligner returned nil")
	}
	return a
}

func mustPrepare(t *testing.T, a *impl.ResampleJoinAligner, streamID string, inputStart int) impl.JoinPlan {
	t.Helper()
	plan, err := a.Prepare(streamID, inputStart)
	if err != nil {
		t.Fatalf("Prepare(%q, %d) failed: %v", streamID, inputStart, err)
	}
	return plan
}

func mustJoin(t *testing.T, a *impl.ResampleJoinAligner, plan impl.JoinPlan) {
	t.Helper()
	if err := a.Join(plan); err != nil {
		t.Fatalf("Join(%+v) failed: %v", plan, err)
	}
}

func mustOffset(t *testing.T, a *impl.ResampleJoinAligner, streamID string) impl.JoinOffset {
	t.Helper()
	offset, ok := a.Offset(streamID)
	if !ok {
		t.Fatalf("Offset(%q) reported the stream as unknown", streamID)
	}
	return offset
}

func TestPrepareTrimsLeadingSamples(t *testing.T) {
	a := newAligner(t, 64)
	first := mustPrepare(t, a, "vocal", 0)
	if first.Origin != 0 || first.InputStart != 0 || first.Trim != 0 || first.Pad != 0 {
		t.Fatalf("first plan = %+v, want zero origin and zero trim/pad", first)
	}
	mustJoin(t, a, first)
	if err := a.Advance(96); err != nil {
		t.Fatalf("Advance(96) failed: %v", err)
	}
	plan := mustPrepare(t, a, "guitar", 40)
	if plan.Origin != 96 || plan.InputStart != 40 || plan.Trim != 56 || plan.Pad != 0 {
		t.Fatalf("plan = %+v, want Origin 96, InputStart 40, Trim 56, Pad 0", plan)
	}
	mustJoin(t, a, plan)
	offset := mustOffset(t, a, "guitar")
	want := impl.JoinOffset{StreamID: "guitar", Origin: 96, Trim: 56, Pad: 0}
	if offset != want {
		t.Fatalf("Offset(guitar) = %+v, want %+v", offset, want)
	}
	stats := a.Stats()
	if stats.Streams != 2 || stats.Joined != 2 || stats.Trimmed != 1 || stats.Padded != 0 || stats.Canceled != 0 {
		t.Fatalf("Stats() = %+v, want 2 streams, 2 joined and 1 trimmed", stats)
	}
}

func TestPreparePadsSilenceWithinLimit(t *testing.T) {
	a := newAligner(t, 64)
	lead := mustPrepare(t, a, "vocal", 0)
	mustJoin(t, a, lead)
	if err := a.Advance(96); err != nil {
		t.Fatalf("Advance(96) failed: %v", err)
	}
	plan := mustPrepare(t, a, "flute", 136)
	if plan.Origin != 96 || plan.InputStart != 136 || plan.Trim != 0 || plan.Pad != 40 {
		t.Fatalf("plan = %+v, want Origin 96, InputStart 136, Trim 0, Pad 40", plan)
	}
	mustJoin(t, a, plan)
	offset := mustOffset(t, a, "flute")
	want := impl.JoinOffset{StreamID: "flute", Origin: 96, Trim: 0, Pad: 40}
	if offset != want {
		t.Fatalf("Offset(flute) = %+v, want %+v", offset, want)
	}
	if err := a.Advance(24); err != nil {
		t.Fatalf("Advance(24) failed: %v", err)
	}
	if got := a.Emitted("flute"); got != 24 {
		t.Fatalf("Emitted(flute) = %d, want 24", got)
	}
	if got := a.Emitted("vocal"); got != 120 {
		t.Fatalf("Emitted(vocal) = %d, want 120", got)
	}
}

func TestPrepareRejectsExistingStream(t *testing.T) {
	a := newAligner(t, 64)
	plan := mustPrepare(t, a, "vocal", 0)
	if _, err := a.Prepare("vocal", 10); !errors.Is(err, impl.ErrStreamExists) {
		t.Fatalf("duplicate Prepare error = %v, want ErrStreamExists", err)
	}
	mustJoin(t, a, plan)
	if _, err := a.Prepare("vocal", 10); !errors.Is(err, impl.ErrStreamExists) {
		t.Fatalf("Prepare after Join error = %v, want ErrStreamExists", err)
	}
	if got := a.Origin(); got != 0 {
		t.Fatalf("Origin() = %d, want 0", got)
	}
	stats := a.Stats()
	if stats.Streams != 1 || stats.Joined != 1 {
		t.Fatalf("Stats() = %+v, want one stream joined once", stats)
	}
}

func TestQueriesReportUnknownStream(t *testing.T) {
	a := newAligner(t, 64)
	if offset, ok := a.Offset("ghost"); ok {
		t.Fatalf("Offset(ghost) = (%+v, true), want ok false", offset)
	}
	if got := a.Emitted("ghost"); got != -1 {
		t.Fatalf("Emitted(ghost) = %d, want -1", got)
	}
	if stats := a.Stats(); stats != (impl.Stats{}) {
		t.Fatalf("Stats() on a fresh aligner = %+v, want zero value", stats)
	}
}

func TestJoinRejectsMalformedPlan(t *testing.T) {
	a := newAligner(t, 64)
	if err := a.Join(impl.JoinPlan{StreamID: "ghost"}); !errors.Is(err, impl.ErrPlanInvalid) {
		t.Fatalf("Join for unknown plan error = %v, want ErrPlanInvalid", err)
	}
	plan := mustPrepare(t, a, "vocal", 0)
	negative := impl.JoinPlan{StreamID: "vocal", InputStart: -1, Origin: 0, Trim: 1, Pad: 0}
	if err := a.Join(negative); !errors.Is(err, impl.ErrPlanInvalid) {
		t.Fatalf("Join with negative input start error = %v, want ErrPlanInvalid", err)
	}
	forged := impl.JoinPlan{StreamID: "vocal", InputStart: 5, Origin: 0, Trim: 0, Pad: 5}
	if err := a.Join(forged); !errors.Is(err, impl.ErrPlanInvalid) {
		t.Fatalf("Join with unmatched plan error = %v, want ErrPlanInvalid", err)
	}
	mustJoin(t, a, plan)
	offset := mustOffset(t, a, "vocal")
	if offset.Trim != 0 || offset.Pad != 0 {
		t.Fatalf("Offset(vocal) = %+v, want zero trim and pad", offset)
	}
	if got := a.Stats().Joined; got != 1 {
		t.Fatalf("joined streams = %d, want 1", got)
	}
}

func TestJoinRejectsContradictoryPlanFields(t *testing.T) {
	a := newAligner(t, 128)
	plan := mustPrepare(t, a, "vocal", 100)
	if plan.Origin != 0 || plan.Trim != 0 || plan.Pad != 100 {
		t.Fatalf("plan = %+v, want Origin 0, Trim 0, Pad 100", plan)
	}
	contradictory := plan
	contradictory.Trim = 40
	if err := a.Join(contradictory); !errors.Is(err, impl.ErrOriginMismatch) {
		t.Fatalf("Join with both trim and pad error = %v, want ErrOriginMismatch", err)
	}
	negative := plan
	negative.Pad = -1
	if err := a.Join(negative); !errors.Is(err, impl.ErrPlanInvalid) {
		t.Fatalf("Join with negative pad error = %v, want ErrPlanInvalid", err)
	}
	mustJoin(t, a, plan)
	offset := mustOffset(t, a, "vocal")
	want := impl.JoinOffset{StreamID: "vocal", Origin: 0, Trim: 0, Pad: 100}
	if offset != want {
		t.Fatalf("Offset(vocal) = %+v, want %+v", offset, want)
	}
	if got := a.Emitted("vocal"); got != 0 {
		t.Fatalf("Emitted(vocal) = %d, want 0", got)
	}
}

func TestJoinRejectsCanceledStream(t *testing.T) {
	a := newAligner(t, 64)
	plan := mustPrepare(t, a, "bass", 20)
	if err := a.Cancel("bass"); err != nil {
		t.Fatalf("Cancel(bass) failed: %v", err)
	}
	if err := a.Join(plan); !errors.Is(err, impl.ErrJoinCanceled) {
		t.Fatalf("Join after Cancel error = %v, want ErrJoinCanceled", err)
	}
	offset := mustOffset(t, a, "bass")
	want := impl.JoinOffset{StreamID: "bass", Origin: 0, Trim: 0, Pad: 20}
	if offset != want {
		t.Fatalf("Offset(bass) = %+v, want %+v", offset, want)
	}
	if err := a.Cancel("bass"); err != nil {
		t.Fatalf("second Cancel(bass) = %v, want nil", err)
	}
	stats := a.Stats()
	if stats.Streams != 1 || stats.Joined != 0 || stats.Canceled != 1 || stats.Padded != 0 {
		t.Fatalf("Stats() = %+v, want one canceled stream that never joined", stats)
	}
	if got := a.Emitted("bass"); got != 0 {
		t.Fatalf("Emitted(bass) = %d, want 0", got)
	}
}

func TestJoinKeepsExistingMembersUnchanged(t *testing.T) {
	a := newAligner(t, 64)
	lead := mustPrepare(t, a, "vocal", 0)
	mustJoin(t, a, lead)
	if err := a.Advance(40); err != nil {
		t.Fatalf("Advance(40) failed: %v", err)
	}
	if got := a.Emitted("vocal"); got != 40 {
		t.Fatalf("Emitted(vocal) before second join = %d, want 40", got)
	}
	offsetBefore := mustOffset(t, a, "vocal")
	bass := mustPrepare(t, a, "bass", 20)
	if bass.Origin != 40 || bass.Trim != 20 {
		t.Fatalf("bass plan = %+v, want Origin 40 and Trim 20", bass)
	}
	mustJoin(t, a, bass)
	if got := a.Emitted("vocal"); got != 40 {
		t.Fatalf("Emitted(vocal) after second join = %d, want 40", got)
	}
	if offsetAfter := mustOffset(t, a, "vocal"); offsetAfter != offsetBefore {
		t.Fatalf("Offset(vocal) changed from %+v to %+v", offsetBefore, offsetAfter)
	}
	if got := a.Emitted("bass"); got != 0 {
		t.Fatalf("Emitted(bass) = %d, want 0", got)
	}
	bassOffset := mustOffset(t, a, "bass")
	want := impl.JoinOffset{StreamID: "bass", Origin: 40, Trim: 20, Pad: 0}
	if bassOffset != want {
		t.Fatalf("Offset(bass) = %+v, want %+v", bassOffset, want)
	}
	stats := a.Stats()
	if stats.Streams != 2 || stats.Joined != 2 || stats.Trimmed != 1 || stats.Padded != 0 || stats.Canceled != 0 {
		t.Fatalf("Stats() = %+v, want 2 streams with 1 trimmed", stats)
	}
}

func TestConcurrentJoinSameStreamSucceedsOnce(t *testing.T) {
	a := newAligner(t, 64)
	plan := mustPrepare(t, a, "vocal", 0)
	const workers = 8
	start := make(chan struct{})
	results := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = a.Join(plan)
		}(i)
	}
	close(start)
	wg.Wait()
	success, exists := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrStreamExists):
			exists++
		default:
			t.Fatalf("unexpected concurrent Join error: %v", err)
		}
	}
	if success != 1 {
		t.Fatalf("successful joins = %d, want exactly 1", success)
	}
	if exists != workers-1 {
		t.Fatalf("duplicate join errors = %d, want %d", exists, workers-1)
	}
	if got := a.Origin(); got != 0 {
		t.Fatalf("Origin() = %d, want 0", got)
	}
	if got := a.Emitted("vocal"); got != 0 {
		t.Fatalf("Emitted(vocal) = %d, want 0", got)
	}
	stats := a.Stats()
	if stats.Streams != 1 || stats.Joined != 1 {
		t.Fatalf("Stats() = %+v, want one joined stream", stats)
	}
}

func TestSetPadLimitValidationKeepsOffsets(t *testing.T) {
	a := newAligner(t, 64)
	lead := mustPrepare(t, a, "vocal", 0)
	mustJoin(t, a, lead)
	if err := a.Advance(96); err != nil {
		t.Fatalf("Advance(96) failed: %v", err)
	}
	flute := mustPrepare(t, a, "flute", 136)
	mustJoin(t, a, flute)
	offsetBefore := mustOffset(t, a, "flute")
	if err := a.SetPadLimit(-1); !errors.Is(err, impl.ErrPadLimit) {
		t.Fatalf("SetPadLimit(-1) error = %v, want ErrPadLimit", err)
	}
	if err := a.SetPadLimit(-64); !errors.Is(err, impl.ErrPadLimit) {
		t.Fatalf("SetPadLimit(-64) error = %v, want ErrPadLimit", err)
	}
	if err := a.SetPadLimit(8); err != nil {
		t.Fatalf("SetPadLimit(8) failed: %v", err)
	}
	if offsetAfter := mustOffset(t, a, "flute"); offsetAfter != offsetBefore {
		t.Fatalf("Offset(flute) changed from %+v to %+v", offsetBefore, offsetAfter)
	}
	oboe := mustPrepare(t, a, "oboe", 100)
	if oboe.Pad != 4 || oboe.Trim != 0 {
		t.Fatalf("oboe plan = %+v, want Pad 4 and Trim 0", oboe)
	}
	mustJoin(t, a, oboe)
	oboeOffset := mustOffset(t, a, "oboe")
	if oboeOffset.Pad != 4 || oboeOffset.Origin != 96 {
		t.Fatalf("Offset(oboe) = %+v, want Pad 4 at Origin 96", oboeOffset)
	}
}

func TestCancelKeepsOffsetEmittedAndIsIdempotent(t *testing.T) {
	a := newAligner(t, 64)
	vocal := mustPrepare(t, a, "vocal", 0)
	mustJoin(t, a, vocal)
	if err := a.Advance(32); err != nil {
		t.Fatalf("Advance(32) failed: %v", err)
	}
	bass := mustPrepare(t, a, "bass", 10)
	mustJoin(t, a, bass)
	if err := a.Advance(8); err != nil {
		t.Fatalf("Advance(8) failed: %v", err)
	}
	if err := a.Cancel("bass"); err != nil {
		t.Fatalf("Cancel(bass) failed: %v", err)
	}
	offset := mustOffset(t, a, "bass")
	want := impl.JoinOffset{StreamID: "bass", Origin: 32, Trim: 22, Pad: 0}
	if offset != want {
		t.Fatalf("Offset(bass) = %+v, want %+v", offset, want)
	}
	if got := a.Emitted("bass"); got != 8 {
		t.Fatalf("Emitted(bass) after Cancel = %d, want 8", got)
	}
	if err := a.Cancel("bass"); err != nil {
		t.Fatalf("second Cancel(bass) = %v, want nil", err)
	}
	if err := a.Advance(10); err != nil {
		t.Fatalf("Advance(10) after Cancel failed: %v", err)
	}
	if got := a.Origin(); got != 50 {
		t.Fatalf("Origin() = %d, want 50", got)
	}
	if got := a.Emitted("vocal"); got != 50 {
		t.Fatalf("Emitted(vocal) after Cancel = %d, want 50", got)
	}
	if got := a.Emitted("bass"); got != 8 {
		t.Fatalf("Emitted(bass) after further Advance = %d, want 8", got)
	}
	stats := a.Stats()
	if stats.Streams != 2 || stats.Joined != 1 || stats.Trimmed != 1 || stats.Padded != 0 || stats.Canceled != 1 {
		t.Fatalf("Stats() = %+v, want 1 joined and 1 canceled", stats)
	}
}

func TestCancelUnknownStreamReportsNotFound(t *testing.T) {
	a := newAligner(t, 64)
	if err := a.Cancel("ghost"); !errors.Is(err, impl.ErrStreamNotFound) {
		t.Fatalf("Cancel(ghost) error = %v, want ErrStreamNotFound", err)
	}
	if _, ok := a.Offset("ghost"); ok {
		t.Fatal("Offset(ghost) reported a known stream")
	}
	if got := a.Emitted("ghost"); got != -1 {
		t.Fatalf("Emitted(ghost) = %d, want -1", got)
	}
	if stats := a.Stats(); stats != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero value", stats)
	}
}

func TestAdvanceRejectsNegativeDelta(t *testing.T) {
	a := newAligner(t, 64)
	vocal := mustPrepare(t, a, "vocal", 0)
	mustJoin(t, a, vocal)
	if err := a.Advance(25); err != nil {
		t.Fatalf("Advance(25) failed: %v", err)
	}
	if err := a.Advance(-1); !errors.Is(err, impl.ErrOriginMismatch) {
		t.Fatalf("Advance(-1) error = %v, want ErrOriginMismatch", err)
	}
	if err := a.Advance(-100); !errors.Is(err, impl.ErrOriginMismatch) {
		t.Fatalf("Advance(-100) error = %v, want ErrOriginMismatch", err)
	}
	if got := a.Origin(); got != 25 {
		t.Fatalf("Origin() after rejected advances = %d, want 25", got)
	}
	if got := a.Emitted("vocal"); got != 25 {
		t.Fatalf("Emitted(vocal) after rejected advances = %d, want 25", got)
	}
	if err := a.Advance(15); err != nil {
		t.Fatalf("Advance(15) failed: %v", err)
	}
	if got := a.Origin(); got != 40 {
		t.Fatalf("Origin() = %d, want 40", got)
	}
}

func TestAdvanceAppliesToEveryJoinedStream(t *testing.T) {
	a := newAligner(t, 64)
	lead := mustPrepare(t, a, "lead", 0)
	mustJoin(t, a, lead)
	pad := mustPrepare(t, a, "pad", 0)
	mustJoin(t, a, pad)
	if err := a.Advance(30); err != nil {
		t.Fatalf("Advance(30) failed: %v", err)
	}
	if got := a.Emitted("lead"); got != 30 {
		t.Fatalf("Emitted(lead) = %d, want 30", got)
	}
	if got := a.Emitted("pad"); got != 30 {
		t.Fatalf("Emitted(pad) = %d, want 30", got)
	}
	late := mustPrepare(t, a, "late", 0)
	if late.Origin != 30 || late.Trim != 30 {
		t.Fatalf("late plan = %+v, want Origin 30 and Trim 30", late)
	}
	mustJoin(t, a, late)
	if got := a.Emitted("late"); got != 0 {
		t.Fatalf("Emitted(late) at join = %d, want 0", got)
	}
	if err := a.Advance(20); err != nil {
		t.Fatalf("Advance(20) failed: %v", err)
	}
	if got := a.Origin(); got != 50 {
		t.Fatalf("Origin() = %d, want 50", got)
	}
	for _, id := range []string{"lead", "pad"} {
		if got := a.Emitted(id); got != 50 {
			t.Fatalf("Emitted(%s) = %d, want 50", id, got)
		}
	}
	if got := a.Emitted("late"); got != 20 {
		t.Fatalf("Emitted(late) = %d, want 20", got)
	}
	stats := a.Stats()
	if stats.Streams != 3 || stats.Joined != 3 || stats.Trimmed != 1 {
		t.Fatalf("Stats() = %+v, want 3 joined streams with 1 trimmed", stats)
	}
}

func TestSnapshotRestoreAndInvalidSnapshot(t *testing.T) {
	build := func() *impl.ResampleJoinAligner {
		a := newAligner(t, 64)
		lead := mustPrepare(t, a, "lead", 0)
		mustJoin(t, a, lead)
		if err := a.Advance(96); err != nil {
			t.Fatalf("Advance(96) failed: %v", err)
		}
		guitar := mustPrepare(t, a, "guitar", 40)
		mustJoin(t, a, guitar)
		flute := mustPrepare(t, a, "flute", 136)
		mustJoin(t, a, flute)
		if err := a.Advance(24); err != nil {
			t.Fatalf("Advance(24) failed: %v", err)
		}
		return a
	}
	source := build()
	snap, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if snap.Origin != 120 || len(snap.Streams) != 3 {
		t.Fatalf("snapshot = %+v, want origin 120 and 3 streams", snap)
	}
	wantStats := source.Stats()
	wantGuitar := mustOffset(t, source, "guitar")
	wantFlute := mustOffset(t, source, "flute")

	restored := build()
	if err := restored.Advance(37); err != nil {
		t.Fatalf("Advance(37) failed: %v", err)
	}
	if err := restored.Cancel("guitar"); err != nil {
		t.Fatalf("Cancel(guitar) failed: %v", err)
	}
	if err := restored.SetPadLimit(1); err != nil {
		t.Fatalf("SetPadLimit(1) failed: %v", err)
	}
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if got := restored.Origin(); got != 120 {
		t.Fatalf("Origin() after Restore = %d, want 120", got)
	}
	if got := restored.Emitted("lead"); got != 120 {
		t.Fatalf("Emitted(lead) after Restore = %d, want 120", got)
	}
	if got := restored.Emitted("guitar"); got != 24 {
		t.Fatalf("Emitted(guitar) after Restore = %d, want 24", got)
	}
	if got := mustOffset(t, restored, "guitar"); got != wantGuitar {
		t.Fatalf("Offset(guitar) after Restore = %+v, want %+v", got, wantGuitar)
	}
	if got := mustOffset(t, restored, "flute"); got != wantFlute {
		t.Fatalf("Offset(flute) after Restore = %+v, want %+v", got, wantFlute)
	}
	if got := restored.Stats(); got != wantStats {
		t.Fatalf("Stats() after Restore = %+v, want %+v", got, wantStats)
	}
	if err := restored.Restore(impl.Snapshot{Origin: -1}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with negative origin error = %v, want ErrInvalidSnapshot", err)
	}
	if err := restored.Restore(impl.Snapshot{PadLimit: -3}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with negative pad limit error = %v, want ErrInvalidSnapshot", err)
	}
	if got := restored.Origin(); got != 120 {
		t.Fatalf("Origin() after rejected snapshots = %d, want 120", got)
	}
	if got := restored.Emitted("guitar"); got != 24 {
		t.Fatalf("Emitted(guitar) after rejected snapshots = %d, want 24", got)
	}
	if err := restored.Advance(10); err != nil {
		t.Fatalf("Advance(10) after Restore failed: %v", err)
	}
	if got := restored.Origin(); got != 130 {
		t.Fatalf("Origin() = %d, want 130", got)
	}
	if got := restored.Emitted("guitar"); got != 34 {
		t.Fatalf("Emitted(guitar) = %d, want 34", got)
	}
	if got := restored.Emitted("flute"); got != 34 {
		t.Fatalf("Emitted(flute) = %d, want 34", got)
	}
}
