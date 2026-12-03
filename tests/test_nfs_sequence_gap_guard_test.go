package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch57-go-safety-net-12"
)

func newGuard(t *testing.T, slotCount int) *impl.NfsSequenceGapGuard {
	t.Helper()
	g, err := impl.NewNfsSequenceGapGuard(slotCount)
	if err != nil {
		t.Fatalf("NewNfsSequenceGapGuard(%d) failed: %v", slotCount, err)
	}
	if g == nil {
		t.Fatal("NewNfsSequenceGapGuard returned a nil guard without an error")
	}
	return g
}

func mustAdvance(t *testing.T, g *impl.NfsSequenceGapGuard, slot int, seq uint32) {
	t.Helper()
	if err := g.Advance(slot, seq); err != nil {
		t.Fatalf("Advance(%d, %d) failed: %v", slot, seq, err)
	}
}

func mustExpect(t *testing.T, g *impl.NfsSequenceGapGuard, slot int, want uint32) {
	t.Helper()
	got, err := g.Expect(slot)
	if err != nil {
		t.Fatalf("Expect(%d) failed: %v", slot, err)
	}
	if got != want {
		t.Fatalf("Expect(%d) = %d, want %d", slot, got, want)
	}
}

func TestConstructorRejectsNonPositiveSlotCount(t *testing.T) {
	for _, count := range []int{0, -1, -8} {
		g, err := impl.NewNfsSequenceGapGuard(count)
		if !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("NewNfsSequenceGapGuard(%d) error = %v, want ErrBadSlot", count, err)
		}
		if g != nil {
			t.Fatalf("NewNfsSequenceGapGuard(%d) returned %+v, want a nil guard", count, g)
		}
	}
	g, err := impl.NewNfsSequenceGapGuard(3)
	if err != nil || g == nil {
		t.Fatalf("NewNfsSequenceGapGuard(3) = %v/%v, want a usable guard", g, err)
	}
}

func TestBadSlotRejected(t *testing.T) {
	g := newGuard(t, 2)
	for _, slot := range []int{-1, 2, 7} {
		if _, err := g.Expect(slot); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Expect(%d) error = %v, want ErrBadSlot", slot, err)
		}
		if err := g.Advance(slot, 1); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Advance(%d, 1) error = %v, want ErrBadSlot", slot, err)
		}
		if _, err := g.Classify(slot, 1); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Classify(%d, 1) error = %v, want ErrBadSlot", slot, err)
		}
		if err := g.Replay(slot, 1); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Replay(%d, 1) error = %v, want ErrBadSlot", slot, err)
		}
		if _, err := g.SlotState(slot); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("SlotState(%d) error = %v, want ErrBadSlot", slot, err)
		}
		if err := g.ResetSlot(slot); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("ResetSlot(%d) error = %v, want ErrBadSlot", slot, err)
		}
	}
	stats := g.Stats()
	want := impl.Stats{Slots: 2}
	if stats != want {
		t.Fatalf("Stats after rejected calls = %+v, want %+v", stats, want)
	}
}

func TestInitialExpectationAndState(t *testing.T) {
	g := newGuard(t, 3)
	for slot := 0; slot < 3; slot++ {
		mustExpect(t, g, slot, 1)
		state, err := g.SlotState(slot)
		if err != nil {
			t.Fatalf("SlotState(%d) failed: %v", slot, err)
		}
		if state != impl.Idle {
			t.Fatalf("SlotState(%d) = %q, want %q before any request", slot, state, impl.Idle)
		}
		last, ok := g.LastCompleted(slot)
		if ok || last != 0 {
			t.Fatalf("LastCompleted(%d) = %d/%v, want 0/false before any request", slot, last, ok)
		}
	}
}

func TestAdvanceAcceptsExpectedSequence(t *testing.T) {
	g := newGuard(t, 2)
	mustAdvance(t, g, 0, 1)
	mustExpect(t, g, 0, 2)
	last, ok := g.LastCompleted(0)
	if !ok || last != 1 {
		t.Fatalf("LastCompleted(0) = %d/%v, want 1/true after the first advance", last, ok)
	}
	state, err := g.SlotState(0)
	if err != nil {
		t.Fatalf("SlotState(0) failed: %v", err)
	}
	if state != impl.Done {
		t.Fatalf("SlotState(0) = %q, want %q after a completed advance", state, impl.Done)
	}

	// The neighbouring slot keeps its own expectation.
	mustExpect(t, g, 1, 1)
	other, err := g.SlotState(1)
	if err != nil {
		t.Fatalf("SlotState(1) failed: %v", err)
	}
	if other != impl.Idle {
		t.Fatalf("SlotState(1) = %q, want %q; advances must not leak across slots", other, impl.Idle)
	}

	mustAdvance(t, g, 0, 2)
	last, ok = g.LastCompleted(0)
	if !ok || last != 2 {
		t.Fatalf("LastCompleted(0) = %d/%v, want 2/true after the second advance", last, ok)
	}
}

func TestAdvanceRecordsCompletionFrame(t *testing.T) {
	g := newGuard(t, 3)
	mustAdvance(t, g, 0, 1)
	first, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after the first advance failed: %v", err)
	}
	if len(first.CompletedFrames) != 3 {
		t.Fatalf("snapshot holds %d completion frames, want 3", len(first.CompletedFrames))
	}
	if first.CompletedFrames[0] <= 0 {
		t.Fatalf("completion frame of slot 0 = %d, want a positive frame number", first.CompletedFrames[0])
	}
	if first.CompletedFrames[2] != 0 {
		t.Fatalf("completion frame of untouched slot 2 = %d, want 0", first.CompletedFrames[2])
	}

	mustAdvance(t, g, 0, 2)
	second, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after the second advance failed: %v", err)
	}
	if second.CompletedFrames[0] <= first.CompletedFrames[0] {
		t.Fatalf("completion frame moved from %d to %d, want it to advance with every completion",
			first.CompletedFrames[0], second.CompletedFrames[0])
	}
}

func TestSequenceGapRejected(t *testing.T) {
	g := newGuard(t, 2)
	if err := g.Advance(0, 3); !errors.Is(err, impl.ErrGap) {
		t.Fatalf("Advance(0, 3) error = %v, want ErrGap for a sequence that skips ahead", err)
	}
	if got := g.Stats().Gaps; got != 1 {
		t.Fatalf("Gaps = %d, want 1 after one rejected gap", got)
	}
}

func TestClassifyMatchesAdvanceWithoutMutation(t *testing.T) {
	g := newGuard(t, 3)

	verdict, err := g.Classify(0, 1)
	if err != nil {
		t.Fatalf("Classify(0, 1) failed: %v", err)
	}
	if verdict != impl.Advance {
		t.Fatalf("Classify(0, 1) = %q, want %q", verdict, impl.Advance)
	}
	// Classification is a decision only; it must not move the slot.
	mustExpect(t, g, 0, 1)
	state, err := g.SlotState(0)
	if err != nil {
		t.Fatalf("SlotState(0) failed: %v", err)
	}
	if state != impl.Idle {
		t.Fatalf("SlotState(0) = %q after Classify, want %q", state, impl.Idle)
	}

	mustAdvance(t, g, 0, 1)
	verdict, err = g.Classify(0, 1)
	if err != nil {
		t.Fatalf("Classify(0, 1) after completion failed: %v", err)
	}
	if verdict != impl.Replay {
		t.Fatalf("Classify(0, 1) after completion = %q, want %q", verdict, impl.Replay)
	}
	if err := g.Advance(0, 1); err != nil {
		t.Fatalf("Advance(0, 1) after completion failed: %v; want the replay path to succeed", err)
	}

	verdict, err = g.Classify(1, 4)
	if err != nil {
		t.Fatalf("Classify(1, 4) failed: %v", err)
	}
	if verdict != impl.Gap {
		t.Fatalf("Classify(1, 4) = %q, want %q", verdict, impl.Gap)
	}
	if err := g.Advance(1, 4); !errors.Is(err, impl.ErrGap) {
		t.Fatalf("Advance(1, 4) error = %v, want ErrGap to agree with the %q verdict", err, verdict)
	}
}

func TestDuplicateSequenceTreatedAsReplay(t *testing.T) {
	g := newGuard(t, 2)
	mustAdvance(t, g, 0, 1)
	mustAdvance(t, g, 0, 2)

	if err := g.Advance(0, 1); err != nil {
		t.Fatalf("Advance(0, 1) for a completed sequence failed: %v; want the replay path to succeed", err)
	}
	mustExpect(t, g, 0, 3)
	last, ok := g.LastCompleted(0)
	if !ok || last != 2 {
		t.Fatalf("LastCompleted(0) = %d/%v, want 2/true; a replay must not move the completion value", last, ok)
	}
	stats := g.Stats()
	if stats.Advances != 2 {
		t.Fatalf("Advances = %d, want 2; the duplicate must not count as a new advance", stats.Advances)
	}
	if stats.Replays != 1 {
		t.Fatalf("Replays = %d, want 1 for the cached duplicate", stats.Replays)
	}
}

func TestStaleSequenceWithoutCacheRejected(t *testing.T) {
	g := newGuard(t, 2)
	if err := g.Advance(0, 0); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("Advance(0, 0) error = %v, want ErrStaleSequence before any completion", err)
	}
	if err := g.Replay(0, 1); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("Replay(0, 1) error = %v, want ErrStaleSequence for a sequence that never completed", err)
	}

	mustAdvance(t, g, 0, 1)
	if err := g.Replay(0, 1); err != nil {
		t.Fatalf("Replay(0, 1) after completion failed: %v", err)
	}
	if err := g.Replay(0, 0); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("Replay(0, 0) error = %v, want ErrStaleSequence for an unheld sequence", err)
	}

	stats := g.Stats()
	if stats.StaleSequences != 3 {
		t.Fatalf("StaleSequences = %d, want 3", stats.StaleSequences)
	}
	if stats.Replays != 1 {
		t.Fatalf("Replays = %d, want 1", stats.Replays)
	}
}

func TestRestoredBusySlotRejectsAdvanceAndResetClears(t *testing.T) {
	g := newGuard(t, 2)
	mustAdvance(t, g, 0, 1)

	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	snap.States[0] = impl.Busy
	if err := g.Restore(snap); err != nil {
		t.Fatalf("Restore of an in-progress snapshot failed: %v", err)
	}
	if err := g.Advance(0, 2); !errors.Is(err, impl.ErrSlotBusy) {
		t.Fatalf("Advance(0, 2) on an occupied slot error = %v, want ErrSlotBusy", err)
	}

	if err := g.ResetSlot(0); err != nil {
		t.Fatalf("ResetSlot(0) failed: %v", err)
	}
	state, err := g.SlotState(0)
	if err != nil {
		t.Fatalf("SlotState(0) after reset failed: %v", err)
	}
	if state != impl.Idle {
		t.Fatalf("SlotState(0) after reset = %q, want %q", state, impl.Idle)
	}
	if last, ok := g.LastCompleted(0); ok || last != 0 {
		t.Fatalf("LastCompleted(0) after reset = %d/%v, want 0/false", last, ok)
	}
	mustExpect(t, g, 0, 1)
	mustAdvance(t, g, 0, 1)

	// The other slot was never part of the reset.
	mustExpect(t, g, 1, 1)
	if got := g.Stats().Resets; got != 1 {
		t.Fatalf("Resets = %d, want 1", got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newGuard(t, 2)
	mustAdvance(t, g, 0, 1)
	mustAdvance(t, g, 0, 2)
	mustAdvance(t, g, 1, 1)

	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.SlotCount != 2 {
		t.Fatalf("snapshot slot count = %d, want 2", snap.SlotCount)
	}
	if len(snap.Expects) != 2 || len(snap.Completed) != 2 || len(snap.CompletedFrames) != 2 || len(snap.States) != 2 {
		t.Fatalf("snapshot slices = %d/%d/%d/%d, want 2 each",
			len(snap.Expects), len(snap.Completed), len(snap.CompletedFrames), len(snap.States))
	}
	if snap.Destroyed {
		t.Fatal("a live guard must not produce a snapshot marked destroyed")
	}

	restored := newGuard(t, 2)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	mustExpect(t, restored, 0, 3)
	mustExpect(t, restored, 1, 2)
	if last, ok := restored.LastCompleted(0); !ok || last != 2 {
		t.Fatalf("LastCompleted(0) after restore = %d/%v, want 2/true", last, ok)
	}
	if last, ok := restored.LastCompleted(1); !ok || last != 1 {
		t.Fatalf("LastCompleted(1) after restore = %d/%v, want 1/true", last, ok)
	}
	state, err := restored.SlotState(1)
	if err != nil {
		t.Fatalf("SlotState(1) after restore failed: %v", err)
	}
	if state != impl.Done {
		t.Fatalf("SlotState(1) after restore = %q, want %q", state, impl.Done)
	}
	// The replay cache travels with the snapshot.
	if err := restored.Advance(0, 1); err != nil {
		t.Fatalf("Advance(0, 1) after restore failed: %v; want the restored replay cache to answer", err)
	}

	// Restoring the same snapshot again is idempotent.
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	mustExpect(t, restored, 0, 3)
	if err := restored.Advance(0, 1); err != nil {
		t.Fatalf("Advance(0, 1) after the repeated restore failed: %v", err)
	}
	if got := restored.Stats().Advances; got != 0 {
		t.Fatalf("Advances after two restores and two replays = %d, want 0", got)
	}
}

func TestInvalidSnapshotRejected(t *testing.T) {
	g := newGuard(t, 2)
	mustAdvance(t, g, 0, 1)
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	missing := snap
	missing.CompletedFrames = nil
	if err := g.Restore(missing); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with missing completion frames error = %v, want ErrInvalidSnapshot", err)
	}

	wrongCount := snap
	wrongCount.SlotCount = 3
	if err := g.Restore(wrongCount); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a foreign slot count error = %v, want ErrInvalidSnapshot", err)
	}

	// A rejected snapshot must leave the live state untouched.
	mustExpect(t, g, 0, 2)
	if last, ok := g.LastCompleted(0); !ok || last != 1 {
		t.Fatalf("LastCompleted(0) after rejected restores = %d/%v, want 1/true", last, ok)
	}
}

func TestDestroyIdempotentAndClosedForWrites(t *testing.T) {
	g := newGuard(t, 2)
	mustAdvance(t, g, 0, 1)

	if err := g.DestroySession(); err != nil {
		t.Fatalf("DestroySession failed: %v", err)
	}
	if err := g.DestroySession(); err != nil {
		t.Fatalf("repeated DestroySession failed: %v; want it to be idempotent", err)
	}
	if got := g.Stats().Destroyed; got != 1 {
		t.Fatalf("Destroyed = %d, want 1 even after a repeated destroy", got)
	}
	if _, err := g.Snapshot(); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("Snapshot after destroy error = %v, want ErrSessionClosed", err)
	}
	if err := g.ResetSlot(1); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("ResetSlot(1) after destroy error = %v, want ErrSessionClosed", err)
	}
	if err := g.Restore(impl.Snapshot{}); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("Restore after destroy error = %v, want ErrSessionClosed", err)
	}
}

func TestStatsCountersAndLastCompleted(t *testing.T) {
	g := newGuard(t, 3)
	if last, ok := g.LastCompleted(2); ok || last != 0 {
		t.Fatalf("LastCompleted(2) before any request = %d/%v, want 0/false", last, ok)
	}

	mustAdvance(t, g, 0, 1)
	mustAdvance(t, g, 0, 2)
	if err := g.Advance(0, 1); err != nil {
		t.Fatalf("Advance(0, 1) as a replay failed: %v", err)
	}
	if err := g.Advance(0, 0); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("Advance(0, 0) error = %v, want ErrStaleSequence", err)
	}
	if err := g.Advance(2, 5); !errors.Is(err, impl.ErrGap) {
		t.Fatalf("Advance(2, 5) error = %v, want ErrGap", err)
	}
	if err := g.ResetSlot(1); err != nil {
		t.Fatalf("ResetSlot(1) failed: %v", err)
	}

	want := impl.Stats{Slots: 3, Advances: 2, Replays: 1, Gaps: 1, StaleSequences: 1, Resets: 1}
	if got := g.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
	if got := g.Stats(); got != want {
		t.Fatalf("repeated Stats = %+v, want %+v; reading counters must not change them", got, want)
	}
	if last, ok := g.LastCompleted(1); ok || last != 0 {
		t.Fatalf("LastCompleted(1) after reset = %d/%v, want 0/false", last, ok)
	}
	if last, ok := g.LastCompleted(0); !ok || last != 2 {
		t.Fatalf("LastCompleted(0) = %d/%v, want 2/true", last, ok)
	}
}

func TestConcurrentAdvanceKeepsExpectationConsistent(t *testing.T) {
	g := newGuard(t, 2)
	const workers = 16
	var wg sync.WaitGroup
	var accepted int32
	start := make(chan struct{})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := g.Advance(0, 1); err == nil {
				atomic.AddInt32(&accepted, 1)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for seq := uint32(1); seq <= 5; seq++ {
			if err := g.Advance(1, seq); err != nil {
				t.Errorf("Advance(1, %d) failed: %v", seq, err)
			}
		}
	}()
	close(start)
	wg.Wait()

	if got := atomic.LoadInt32(&accepted); got != workers {
		t.Fatalf("%d callers succeeded on the shared sequence, want %d; duplicates must be answered as replays", got, workers)
	}
	stats := g.Stats()
	if stats.Advances != 6 {
		t.Fatalf("Advances = %d, want 6; exactly one advance on slot 0 and five on slot 1", stats.Advances)
	}
	if stats.Replays != workers-1 {
		t.Fatalf("Replays = %d, want %d duplicate callers on slot 0", stats.Replays, workers-1)
	}
	mustExpect(t, g, 0, 2)
	mustExpect(t, g, 1, 6)
	if last, ok := g.LastCompleted(0); !ok || last != 1 {
		t.Fatalf("LastCompleted(0) = %d/%v, want 1/true", last, ok)
	}
	if last, ok := g.LastCompleted(1); !ok || last != 5 {
		t.Fatalf("LastCompleted(1) = %d/%v, want 5/true", last, ok)
	}
}
