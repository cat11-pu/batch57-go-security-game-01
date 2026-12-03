package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-av-05"
)

func newCursor(t *testing.T, slots int) *impl.SubtitleResumeCursor {
	t.Helper()
	c := impl.NewSubtitleResumeCursor(impl.Config{SlotLimit: slots, Version: 1})
	if c == nil {
		t.Fatal("NewSubtitleResumeCursor returned nil")
	}
	return c
}

func mustRegister(t *testing.T, c *impl.SubtitleResumeCursor, cueID string, dueTick, totalTicks int) {
	t.Helper()
	if err := c.Register(cueID, dueTick, totalTicks); err != nil {
		t.Fatalf("Register(%q, %d, %d) failed: %v", cueID, dueTick, totalTicks, err)
	}
}

func mustMark(t *testing.T, c *impl.SubtitleResumeCursor, cueID string, shown int) {
	t.Helper()
	if err := c.Mark(cueID, shown); err != nil {
		t.Fatalf("Mark(%q, %d) failed: %v", cueID, shown, err)
	}
}

func mustAdvance(t *testing.T, c *impl.SubtitleResumeCursor, tick int) []impl.Display {
	t.Helper()
	shows, err := c.Advance(tick)
	if err != nil {
		t.Fatalf("Advance(%d) failed: %v", tick, err)
	}
	return shows
}

func mustResume(t *testing.T, c *impl.SubtitleResumeCursor, cueID string) impl.ResumeState {
	t.Helper()
	st, err := c.Resume(cueID)
	if err != nil {
		t.Fatalf("Resume(%q) failed: %v", cueID, err)
	}
	return st
}

func mustSnapshot(t *testing.T, c *impl.SubtitleResumeCursor) impl.ResumeSnapshot {
	t.Helper()
	snap, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	return snap
}

func entryByID(snap impl.ResumeSnapshot, cueID string) (impl.ResumeEntry, bool) {
	for _, e := range snap.Entries {
		if e.CueID == cueID {
			return e, true
		}
	}
	return impl.ResumeEntry{}, false
}

func TestUnknownCueIsRejectedByEveryEntryPoint(t *testing.T) {
	c := newCursor(t, 2)
	if err := c.Mark("ghost", 1); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Mark on an unknown cue error = %v, want ErrCueNotFound", err)
	}
	if _, err := c.Resume("ghost"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Resume on an unknown cue error = %v, want ErrCueNotFound", err)
	}
	if err := c.Complete("ghost"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Complete on an unknown cue error = %v, want ErrCueNotFound", err)
	}
	if err := c.Preempt("ghost", 2); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Preempt on an unknown cue error = %v, want ErrCueNotFound", err)
	}
	if _, err := c.ConsumeDebt("ghost", 2); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("ConsumeDebt on an unknown cue error = %v, want ErrCueNotFound", err)
	}
	if debt := c.Debt("ghost"); debt != 0 {
		t.Fatalf("Debt on an unknown cue = %d, want 0", debt)
	}
	if st := c.Stats(); st.Registered != 0 || st.Displaying != 0 || st.Completed != 0 {
		t.Fatalf("Stats after only unknown cue work = %+v, want an empty cursor", st)
	}
}

func TestMarkRejectsOutOfRangeWithoutChangingBreakpoint(t *testing.T) {
	c := newCursor(t, 2)
	mustRegister(t, c, "cue-a", 0, 10)
	for _, shown := range []int{-1, 11} {
		if err := c.Mark("cue-a", shown); !errors.Is(err, impl.ErrMarkOutOfRange) {
			t.Fatalf("Mark(%d) error = %v, want ErrMarkOutOfRange", shown, err)
		}
	}
	st := mustResume(t, c, "cue-a")
	if st.ShownTicks != 0 || st.RemainingTicks != 10 {
		t.Fatalf("state after rejected marks = %+v, want the cue at frame zero", st)
	}
}

func TestMarkOnlyMovesForward(t *testing.T) {
	c := newCursor(t, 2)
	mustRegister(t, c, "cue-a", 0, 10)
	mustMark(t, c, "cue-a", 3)
	if err := c.Mark("cue-a", 2); !errors.Is(err, impl.ErrMarkOutOfRange) {
		t.Fatalf("Mark(2) after Mark(3) error = %v, want ErrMarkOutOfRange", err)
	}
	if err := c.Mark("cue-a", 3); err != nil {
		t.Fatalf("Mark(3) repeated failed: %v", err)
	}
	st := mustResume(t, c, "cue-a")
	if st.ShownTicks != 3 || st.RemainingTicks != 7 {
		t.Fatalf("state = %+v, want three of ten frames shown", st)
	}
}

func TestCompleteLatchesAndRejectsFurtherMarks(t *testing.T) {
	c := newCursor(t, 2)
	mustRegister(t, c, "cue-a", 0, 10)
	mustMark(t, c, "cue-a", 4)
	if err := c.Complete("cue-a"); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if err := c.Complete("cue-a"); err != nil {
		t.Fatalf("repeated Complete failed: %v", err)
	}
	if err := c.Mark("cue-a", 5); !errors.Is(err, impl.ErrCueCompleted) {
		t.Fatalf("Mark after Complete error = %v, want ErrCueCompleted", err)
	}
	if _, err := c.Resume("cue-a"); !errors.Is(err, impl.ErrCueCompleted) {
		t.Fatalf("Resume after Complete error = %v, want ErrCueCompleted", err)
	}
	if st := c.Stats(); st.Completed != 1 || st.Queued != 0 {
		t.Fatalf("Stats after Complete = %+v, want one completed cue", st)
	}
}

func TestCompleteReleasesSlotForWaitingCue(t *testing.T) {
	c := newCursor(t, 1)
	mustRegister(t, c, "cue-a", 0, 5)
	mustRegister(t, c, "cue-b", 1, 5)
	first := mustAdvance(t, c, 0)
	if len(first) != 1 || first[0].CueID != "cue-a" || first[0].Slot != 0 {
		t.Fatalf("Advance(0) = %+v, want cue-a in slot 0", first)
	}
	if second := mustAdvance(t, c, 1); len(second) != 0 {
		t.Fatalf("Advance(1) with the only slot held = %+v, want no display", second)
	}
	if err := c.Complete("cue-a"); err != nil {
		t.Fatalf("Complete(cue-a) failed: %v", err)
	}
	third := mustAdvance(t, c, 1)
	if len(third) != 1 || third[0].CueID != "cue-b" || third[0].Slot != 0 {
		t.Fatalf("Advance(1) after Complete = %+v, want cue-b in the freed slot", third)
	}
	if st := c.Stats(); st.Displaying != 1 || st.Completed != 1 || st.Queued != 0 {
		t.Fatalf("Stats = %+v, want one displaying, one completed and no queued cue", st)
	}
}

func TestSnapshotRestoreResumesDisplayingCue(t *testing.T) {
	c := newCursor(t, 2)
	mustRegister(t, c, "cue-a", 0, 10)
	if shows := mustAdvance(t, c, 0); len(shows) != 1 || shows[0].CueID != "cue-a" {
		t.Fatalf("Advance(0) = %+v, want cue-a on screen", shows)
	}
	mustMark(t, c, "cue-a", 4)
	snap := mustSnapshot(t, c)
	if snap.Version != 1 || snap.LayoutGen != 1 {
		t.Fatalf("snapshot header = version %d generation %d, want 1 and 1", snap.Version, snap.LayoutGen)
	}
	entry, ok := entryByID(snap, "cue-a")
	if !ok {
		t.Fatal("snapshot does not carry cue-a")
	}
	if entry.ShownTicks != 4 || entry.TotalTicks != 10 || entry.Slot != 0 || entry.Completed || entry.Debt != 0 {
		t.Fatalf("snapshot entry = %+v, want four of ten frames shown in slot 0", entry)
	}

	restored := newCursor(t, 2)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	st := mustResume(t, restored, "cue-a")
	if st.ShownTicks != 4 || st.RemainingTicks != 6 || !st.Displaying || st.Slot != 0 {
		t.Fatalf("restored state = %+v, want the breakpoint at four of ten frames", st)
	}
	if debt := restored.Debt("cue-a"); debt != 0 {
		t.Fatalf("restored debt = %d, want 0", debt)
	}
}

func TestRestoredCompletedCueStaysCompleted(t *testing.T) {
	c := newCursor(t, 2)
	mustRegister(t, c, "cue-a", 0, 8)
	mustAdvance(t, c, 0)
	mustMark(t, c, "cue-a", 3)
	if err := c.Complete("cue-a"); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	snap := mustSnapshot(t, c)
	restored := newCursor(t, 2)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.Resume("cue-a"); !errors.Is(err, impl.ErrCueCompleted) {
		t.Fatalf("Resume on the restored completed cue error = %v, want ErrCueCompleted", err)
	}
	if st := restored.Stats(); st.Completed != 1 || st.Displaying != 0 {
		t.Fatalf("Stats after restoring a completed cue = %+v, want it completed and off screen", st)
	}
	if shows := mustAdvance(t, restored, 1); len(shows) != 0 {
		t.Fatalf("Advance(1) = %+v, want a completed cue back on no slot", shows)
	}
}

func TestVersionMismatchRejectsWholeSnapshot(t *testing.T) {
	source := newCursor(t, 2)
	mustRegister(t, source, "cue-a", 0, 6)
	mustAdvance(t, source, 0)
	mustMark(t, source, "cue-a", 2)
	snap := mustSnapshot(t, source)
	snap.Version = snap.Version + 1

	target := newCursor(t, 2)
	mustRegister(t, target, "keep", 0, 5)
	mustMark(t, target, "keep", 1)
	if err := target.Restore(snap); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("Restore of a foreign version error = %v, want ErrVersionMismatch", err)
	}
	st := mustResume(t, target, "keep")
	if st.ShownTicks != 1 || st.RemainingTicks != 4 {
		t.Fatalf("state after rejected restore = %+v, want the untouched keep cue", st)
	}
	if _, err := target.Resume("cue-a"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Resume(cue-a) after rejected restore error = %v, want ErrCueNotFound", err)
	}
	if stats := target.Stats(); stats.Registered != 1 {
		t.Fatalf("Stats after rejected restore = %+v, want only the existing cue", stats)
	}
}

func TestLayoutMismatchRejectsWholeSnapshot(t *testing.T) {
	source := newCursor(t, 2)
	mustRegister(t, source, "cue-a", 0, 6)
	mustMark(t, source, "cue-a", 2)
	snap := mustSnapshot(t, source)
	snap.LayoutGen = snap.LayoutGen + 1

	target := newCursor(t, 2)
	mustRegister(t, target, "keep", 0, 5)
	mustMark(t, target, "keep", 2)
	if err := target.Restore(snap); !errors.Is(err, impl.ErrLayoutMismatch) {
		t.Fatalf("Restore of a foreign layout error = %v, want ErrLayoutMismatch", err)
	}
	st := mustResume(t, target, "keep")
	if st.ShownTicks != 2 || st.RemainingTicks != 3 {
		t.Fatalf("state after rejected restore = %+v, want the untouched keep cue", st)
	}
	if _, err := target.Resume("cue-a"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Resume(cue-a) after rejected restore error = %v, want ErrCueNotFound", err)
	}
}

func TestInvalidateLayoutVoidsOldBreakpointsAndSnapshots(t *testing.T) {
	c := newCursor(t, 1)
	mustRegister(t, c, "cue-a", 0, 8)
	mustRegister(t, c, "cue-b", 0, 8)
	mustAdvance(t, c, 0)
	mustMark(t, c, "cue-a", 3)
	mustMark(t, c, "cue-b", 2)
	if err := c.Preempt("cue-b", 2); err != nil {
		t.Fatalf("Preempt(cue-b) failed: %v", err)
	}
	old := mustSnapshot(t, c)
	if old.LayoutGen != 1 {
		t.Fatalf("old snapshot generation = %d, want 1", old.LayoutGen)
	}
	if err := c.InvalidateLayout(); err != nil {
		t.Fatalf("InvalidateLayout failed: %v", err)
	}
	onScreen := mustResume(t, c, "cue-a")
	if onScreen.ShownTicks != 3 || !onScreen.Displaying || onScreen.Slot != 0 {
		t.Fatalf("on-screen cue after layout change = %+v, want the untouched breakpoint", onScreen)
	}
	queued := mustResume(t, c, "cue-b")
	if queued.ShownTicks != 0 || queued.RemainingTicks != 8 || queued.Debt != 0 || queued.Displaying {
		t.Fatalf("queued cue after layout change = %+v, want its breakpoint and debt voided", queued)
	}
	fresh := mustSnapshot(t, c)
	if fresh.LayoutGen != 2 {
		t.Fatalf("fresh snapshot generation = %d, want 2", fresh.LayoutGen)
	}
	if err := c.Restore(old); !errors.Is(err, impl.ErrLayoutMismatch) {
		t.Fatalf("Restore of the old generation snapshot error = %v, want ErrLayoutMismatch", err)
	}
}

func TestValidateRejectsOutOfRangeSnapshotWithoutStateChange(t *testing.T) {
	c := newCursor(t, 2)
	mustRegister(t, c, "cue-a", 0, 6)
	mustMark(t, c, "cue-a", 2)
	snap := mustSnapshot(t, c)

	bad := snap
	bad.Entries = append([]impl.ResumeEntry(nil), snap.Entries...)
	bad.Entries[0].ShownTicks = bad.Entries[0].TotalTicks + 1
	if err := c.Validate(bad); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Validate of an out-of-range entry error = %v, want ErrSnapshotInvalid", err)
	}
	if err := c.Restore(bad); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Restore of an out-of-range entry error = %v, want ErrSnapshotInvalid", err)
	}
	st := mustResume(t, c, "cue-a")
	if st.ShownTicks != 2 || st.RemainingTicks != 4 {
		t.Fatalf("state after rejected snapshot = %+v, want the breakpoint at two of six frames", st)
	}

	dup := snap
	dup.Entries = append([]impl.ResumeEntry(nil), snap.Entries...)
	dup.Entries = append(dup.Entries, impl.ResumeEntry{CueID: "cue-a", TotalTicks: 6})
	if err := c.Validate(dup); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Validate of duplicate cue entries error = %v, want ErrSnapshotInvalid", err)
	}
	if err := c.Validate(snap); err != nil {
		t.Fatalf("Validate of a sound snapshot failed: %v", err)
	}
}

func TestPreemptRecordsDebtAndFreesSlot(t *testing.T) {
	c := newCursor(t, 1)
	mustRegister(t, c, "cue-a", 0, 6)
	mustRegister(t, c, "cue-b", 0, 6)
	mustAdvance(t, c, 0)
	mustMark(t, c, "cue-a", 2)
	if err := c.Preempt("cue-a", 3); err != nil {
		t.Fatalf("Preempt failed: %v", err)
	}
	if debt := c.Debt("cue-a"); debt != 3 {
		t.Fatalf("debt after Preempt = %d, want 3", debt)
	}
	st := mustResume(t, c, "cue-a")
	if st.ShownTicks != 2 || st.RemainingTicks != 4 || st.Displaying {
		t.Fatalf("preempted state = %+v, want the breakpoint kept and the slot released", st)
	}
	if stats := c.Stats(); stats.Displaying != 0 || stats.OccupiedSlots != 0 {
		t.Fatalf("Stats right after Preempt = %+v, want the slot released", stats)
	}
	shows := mustAdvance(t, c, 1)
	if len(shows) != 1 || shows[0].CueID != "cue-a" || shows[0].Slot != 0 {
		t.Fatalf("Advance(1) after Preempt = %+v, want the owed cue back in the freed slot", shows)
	}
	if st := mustResume(t, c, "cue-b"); st.Displaying {
		t.Fatalf("cue-b state = %+v, want it still waiting behind the slot limit", st)
	}
	if err := c.Complete("cue-a"); err != nil {
		t.Fatalf("Complete(cue-a) failed: %v", err)
	}
	next := mustAdvance(t, c, 1)
	if len(next) != 1 || next[0].CueID != "cue-b" || next[0].Slot != 0 {
		t.Fatalf("Advance(1) after Complete = %+v, want cue-b in the freed slot", next)
	}
}

func TestConsumeDebtNeverGoesNegative(t *testing.T) {
	c := newCursor(t, 2)
	mustRegister(t, c, "cue-a", 0, 6)
	mustAdvance(t, c, 0)
	mustMark(t, c, "cue-a", 1)
	if err := c.Preempt("cue-a", 5); err != nil {
		t.Fatalf("Preempt failed: %v", err)
	}
	left, err := c.ConsumeDebt("cue-a", 2)
	if err != nil || left != 3 {
		t.Fatalf("ConsumeDebt(2) = %d/%v, want 3 debt left", left, err)
	}
	st := mustResume(t, c, "cue-a")
	if st.ShownTicks != 1 || st.RemainingTicks != 5 || st.Debt != 3 {
		t.Fatalf("state after paying back two owed frames = %+v, want the readable frames untouched", st)
	}
	left, err = c.ConsumeDebt("cue-a", 10)
	if err != nil || left != 0 {
		t.Fatalf("ConsumeDebt(10) = %d/%v, want the debt floored at zero", left, err)
	}
	if _, err := c.ConsumeDebt("cue-a", -1); !errors.Is(err, impl.ErrMarkOutOfRange) {
		t.Fatalf("ConsumeDebt(-1) error = %v, want ErrMarkOutOfRange", err)
	}
	if debt := c.Debt("cue-a"); debt != 0 {
		t.Fatalf("debt after full payback = %d, want 0", debt)
	}
}

func TestSameFrameCuesTakeSlotsInLexicographicOrder(t *testing.T) {
	first := newCursor(t, 2)
	mustRegister(t, first, "cue-c", 4, 5)
	mustRegister(t, first, "cue-a", 4, 5)
	mustRegister(t, first, "cue-b", 4, 5)
	shows := mustAdvance(t, first, 4)
	if len(shows) != 2 {
		t.Fatalf("Advance(4) returned %d displays, want the two slots filled", len(shows))
	}
	if shows[0].CueID != "cue-a" || shows[0].Slot != 0 {
		t.Fatalf("first display = %+v, want cue-a in slot 0", shows[0])
	}
	if shows[1].CueID != "cue-b" || shows[1].Slot != 1 {
		t.Fatalf("second display = %+v, want cue-b in slot 1", shows[1])
	}
	if st := mustResume(t, first, "cue-c"); st.Displaying {
		t.Fatalf("cue-c state = %+v, want it waiting beyond the slot limit", st)
	}

	second := newCursor(t, 2)
	mustRegister(t, second, "cue-a", 4, 5)
	mustRegister(t, second, "cue-b", 4, 5)
	mustRegister(t, second, "cue-c", 4, 5)
	other := mustAdvance(t, second, 4)
	if len(other) != 2 || other[0].CueID != shows[0].CueID || other[1].CueID != shows[1].CueID {
		t.Fatalf("registration order changed the frame result: %+v versus %+v", other, shows)
	}

	if err := first.Complete("cue-a"); err != nil {
		t.Fatalf("Complete(cue-a) failed: %v", err)
	}
	later := mustAdvance(t, first, 5)
	if len(later) != 1 || later[0].CueID != "cue-c" || later[0].Slot != 0 {
		t.Fatalf("Advance(5) = %+v, want the waiting cue-c in the freed slot", later)
	}
	if st := mustResume(t, first, "cue-b"); !st.Displaying || st.Slot != 1 {
		t.Fatalf("cue-b state after the next frame = %+v, want it still in slot 1", st)
	}
}

func TestSnapshotRestoreKeepsDebtAndCompletedMark(t *testing.T) {
	c := newCursor(t, 2)
	mustRegister(t, c, "cue-a", 0, 8)
	mustRegister(t, c, "cue-b", 0, 8)
	mustAdvance(t, c, 0)
	mustMark(t, c, "cue-a", 2)
	mustMark(t, c, "cue-b", 3)
	if err := c.Preempt("cue-a", 4); err != nil {
		t.Fatalf("Preempt(cue-a) failed: %v", err)
	}
	if err := c.Complete("cue-b"); err != nil {
		t.Fatalf("Complete(cue-b) failed: %v", err)
	}
	snap := mustSnapshot(t, c)
	aEntry, ok := entryByID(snap, "cue-a")
	if !ok || aEntry.Debt != 4 || aEntry.ShownTicks != 2 || aEntry.Slot != -1 || aEntry.Completed {
		t.Fatalf("snapshot entry for cue-a = %+v/%v, want its debt and breakpoint kept", aEntry, ok)
	}
	bEntry, ok := entryByID(snap, "cue-b")
	if !ok || !bEntry.Completed {
		t.Fatalf("snapshot entry for cue-b = %+v/%v, want the completion mark kept", bEntry, ok)
	}

	restored := newCursor(t, 2)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if debt := restored.Debt("cue-a"); debt != 4 {
		t.Fatalf("restored debt = %d, want 4", debt)
	}
	st := mustResume(t, restored, "cue-a")
	if st.ShownTicks != 2 || st.RemainingTicks != 6 || st.Displaying || st.Debt != 4 {
		t.Fatalf("restored cue-a state = %+v, want the breakpoint and debt intact", st)
	}
	if _, err := restored.Resume("cue-b"); !errors.Is(err, impl.ErrCueCompleted) {
		t.Fatalf("Resume on the restored completed cue error = %v, want ErrCueCompleted", err)
	}
	stats := restored.Stats()
	if stats.Registered != 2 || stats.Completed != 1 || stats.DebtTotal != 4 {
		t.Fatalf("restored stats = %+v, want two cues, one completed and four frames owed", stats)
	}
}
