package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-game-av-01"
)

func newArbiter(t *testing.T, cfg impl.Config) *impl.SubtitleSlotArbiter {
	t.Helper()
	a := impl.NewSubtitleSlotArbiter(cfg)
	if a == nil {
		t.Fatal("NewSubtitleSlotArbiter returned nil")
	}
	return a
}

func mustSlot(t *testing.T, a *impl.SubtitleSlotArbiter, id string, rows, cols int) {
	t.Helper()
	if err := a.AddSlot(id, rows, cols); err != nil {
		t.Fatalf("AddSlot(%q, %d, %d) failed: %v", id, rows, cols, err)
	}
}

func mustSubmit(t *testing.T, a *impl.SubtitleSlotArbiter, cue impl.Cue) {
	t.Helper()
	if err := a.Submit(cue); err != nil {
		t.Fatalf("Submit(%q) failed: %v", cue.ID, err)
	}
}

func mustAdvance(t *testing.T, a *impl.SubtitleSlotArbiter, tick int) []impl.Display {
	t.Helper()
	displays, err := a.Advance(tick)
	if err != nil {
		t.Fatalf("Advance(%d) failed: %v", tick, err)
	}
	return displays
}

func mustRemaining(t *testing.T, a *impl.SubtitleSlotArbiter, cueID string) int {
	t.Helper()
	left, ok := a.Remaining(cueID)
	if !ok {
		t.Fatalf("Remaining(%q) reported an unknown cue", cueID)
	}
	return left
}

func TestSlotRegistrationAndSubmitValidation(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 2, MaxPerFrame: 2, WindowTicks: 12, MaxCues: 8})
	if err := a.AddSlot("", 2, 4); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("empty slot id error = %v, want ErrInvalidWindow", err)
	}
	if err := a.AddSlot("s1", 0, 4); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("zero rows error = %v, want ErrInvalidWindow", err)
	}
	if err := a.AddSlot("s1", 2, -3); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("negative cols error = %v, want ErrInvalidWindow", err)
	}
	mustSlot(t, a, "s1", 2, 12)
	if err := a.AddSlot("s1", 3, 6); !errors.Is(err, impl.ErrSlotConflict) {
		t.Fatalf("duplicate slot error = %v, want ErrSlotConflict", err)
	}
	if err := a.Submit(impl.Cue{ID: "stray", SlotID: "ghost", Priority: 3, Length: 2, Arrival: 0}); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("submit to unknown slot error = %v, want ErrSlotNotFound", err)
	}
	mustSubmit(t, a, impl.Cue{ID: "c1", SlotID: "s1", Priority: 3, Length: 3, Arrival: 0})
	if err := a.Submit(impl.Cue{ID: "c1", SlotID: "s1", Priority: 9, Length: 1, Arrival: 0}); !errors.Is(err, impl.ErrCueDuplicate) {
		t.Fatalf("duplicate cue error = %v, want ErrCueDuplicate", err)
	}
	if left := mustRemaining(t, a, "c1"); left != 3 {
		t.Fatalf("Remaining(c1) after duplicate reject = %d, want 3", left)
	}
	if _, ok := a.Remaining("nobody"); ok {
		t.Fatal("Remaining(unknown) reported an existing cue")
	}
}

func TestCueShowsForItsBudgetThenReleasesSlot(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 12, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 12)
	mustSubmit(t, a, impl.Cue{ID: "line", SlotID: "s1", Priority: 4, Length: 3, Arrival: 0})
	for tick := 0; tick < 3; tick++ {
		displays := mustAdvance(t, a, tick)
		if len(displays) != 1 {
			t.Fatalf("frame %d displays = %d, want 1", tick, len(displays))
		}
		got := displays[0]
		if got.SlotID != "s1" || got.CueID != "line" {
			t.Fatalf("frame %d display = %s/%s, want s1/line", tick, got.SlotID, got.CueID)
		}
		if got.Shown != tick+1 {
			t.Fatalf("frame %d shown = %d, want %d", tick, got.Shown, tick+1)
		}
		if tick < 2 {
			if occ, ok := a.Occupant("s1"); !ok || occ != "line" {
				t.Fatalf("frame %d occupant = %q/%v, want line/true", tick, occ, ok)
			}
		}
	}
	if left := mustRemaining(t, a, "line"); left != 0 {
		t.Fatalf("Remaining(line) after budget spent = %d, want 0", left)
	}
	if _, ok := a.Occupant("s1"); ok {
		t.Fatal("slot still occupied after the cue spent its budget")
	}
	if pending := a.Pending(); len(pending) != 0 {
		t.Fatalf("Pending after completion = %d, want 0", len(pending))
	}
	if displays := mustAdvance(t, a, 3); len(displays) != 0 {
		t.Fatalf("frame 3 displays = %d, want 0", len(displays))
	}
}

func TestHigherPriorityWinsFreeSlotInSameFrame(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 10, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 10)
	mustSubmit(t, a, impl.Cue{ID: "note", SlotID: "s1", Priority: 1, Length: 3, Arrival: 0})
	mustSubmit(t, a, impl.Cue{ID: "dialogue", SlotID: "s1", Priority: 9, Length: 2, Arrival: 0})
	displays := mustAdvance(t, a, 0)
	if len(displays) != 1 {
		t.Fatalf("frame 0 displays = %d, want 1", len(displays))
	}
	if displays[0].CueID != "dialogue" {
		t.Fatalf("frame 0 cue = %q, want dialogue", displays[0].CueID)
	}
	if occ, ok := a.Occupant("s1"); !ok || occ != "dialogue" {
		t.Fatalf("occupant after frame 0 = %q/%v, want dialogue/true", occ, ok)
	}
	if left := mustRemaining(t, a, "note"); left != 3 {
		t.Fatalf("Remaining(note) = %d, want 3", left)
	}
	displays = mustAdvance(t, a, 1)
	if len(displays) != 1 || displays[0].CueID != "dialogue" {
		t.Fatalf("frame 1 display = %v, want dialogue", displays)
	}
	displays = mustAdvance(t, a, 2)
	if len(displays) != 1 || displays[0].CueID != "note" {
		t.Fatalf("frame 2 display = %v, want note", displays)
	}
}

func TestComparisonUsesArrivalFrameThenPriority(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 10, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 10)
	if displays := mustAdvance(t, a, 0); len(displays) != 0 {
		t.Fatalf("empty frame displays = %d, want 0", len(displays))
	}
	mustSubmit(t, a, impl.Cue{ID: "early", SlotID: "s1", Priority: 5, Length: 1, Arrival: 0})
	mustSubmit(t, a, impl.Cue{ID: "late", SlotID: "s1", Priority: 5, Length: 1, Arrival: 1})
	displays := mustAdvance(t, a, 1)
	if len(displays) != 1 || displays[0].CueID != "early" {
		t.Fatalf("frame 1 display = %v, want early", displays)
	}
	displays = mustAdvance(t, a, 2)
	if len(displays) != 1 || displays[0].CueID != "late" {
		t.Fatalf("frame 2 display = %v, want late", displays)
	}
	mustSubmit(t, a, impl.Cue{ID: "normal", SlotID: "s1", Priority: 5, Length: 1, Arrival: 2})
	mustSubmit(t, a, impl.Cue{ID: "urgent", SlotID: "s1", Priority: 9, Length: 1, Arrival: 2})
	displays = mustAdvance(t, a, 3)
	if len(displays) != 1 || displays[0].CueID != "urgent" {
		t.Fatalf("frame 3 display = %v, want urgent", displays)
	}
	if left := mustRemaining(t, a, "normal"); left != 1 {
		t.Fatalf("Remaining(normal) = %d, want 1", left)
	}
}

func TestPreemptionWaitsForMinimumReadableTicks(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 2, MaxPerFrame: 4, WindowTicks: 20, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 12)
	mustSubmit(t, a, impl.Cue{ID: "note", SlotID: "s1", Priority: 1, Length: 5, Arrival: 0})
	if displays := mustAdvance(t, a, 0); len(displays) != 1 || displays[0].CueID != "note" {
		t.Fatalf("frame 0 display = %v, want note", displays)
	}
	mustSubmit(t, a, impl.Cue{ID: "dialogue", SlotID: "s1", Priority: 9, Length: 2, Arrival: 1})
	displays := mustAdvance(t, a, 1)
	if len(displays) != 1 || displays[0].CueID != "note" {
		t.Fatalf("frame 1 display = %v, want note (preemption must wait)", displays)
	}
	displays = mustAdvance(t, a, 2)
	if len(displays) != 1 || displays[0].CueID != "dialogue" {
		t.Fatalf("frame 2 display = %v, want dialogue", displays)
	}
	if occ, ok := a.Occupant("s1"); !ok || occ != "dialogue" {
		t.Fatalf("occupant after preemption = %q/%v, want dialogue/true", occ, ok)
	}
	if left := mustRemaining(t, a, "note"); left != 3 {
		t.Fatalf("Remaining(note) after preemption = %d, want 3", left)
	}
	pending := a.Pending()
	if len(pending) != 1 {
		t.Fatalf("Pending count = %d, want 1", len(pending))
	}
	if pending[0].ID != "note" || pending[0].State != impl.StateDeferred || pending[0].Shown != 2 || pending[0].Remaining != 3 {
		t.Fatalf("pending view = %+v, want note/deferred/shown 2/remaining 3", pending[0])
	}
}

func TestPreemptedCueResumesFromRemainingBudget(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 2, MaxPerFrame: 4, WindowTicks: 20, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 12)
	mustSubmit(t, a, impl.Cue{ID: "note", SlotID: "s1", Priority: 1, Length: 4, Arrival: 0})
	mustAdvance(t, a, 0)
	mustSubmit(t, a, impl.Cue{ID: "dialogue", SlotID: "s1", Priority: 9, Length: 2, Arrival: 1})
	mustAdvance(t, a, 1)
	if displays := mustAdvance(t, a, 2); len(displays) != 1 || displays[0].CueID != "dialogue" {
		t.Fatalf("frame 2 display = %v, want dialogue", displays)
	}
	if left := mustRemaining(t, a, "note"); left != 2 {
		t.Fatalf("Remaining(note) after preemption = %d, want 2", left)
	}
	displays := mustAdvance(t, a, 3)
	if len(displays) != 1 || displays[0].CueID != "dialogue" {
		t.Fatalf("frame 3 display = %v, want dialogue", displays)
	}
	if left := mustRemaining(t, a, "dialogue"); left != 0 {
		t.Fatalf("Remaining(dialogue) = %d, want 0", left)
	}
	displays = mustAdvance(t, a, 4)
	if len(displays) != 1 || displays[0].CueID != "note" || displays[0].Shown != 3 {
		t.Fatalf("frame 4 display = %v, want note shown 3 (resume, not replay)", displays)
	}
	if left := mustRemaining(t, a, "note"); left != 1 {
		t.Fatalf("Remaining(note) = %d, want 1", left)
	}
	displays = mustAdvance(t, a, 5)
	if len(displays) != 1 || displays[0].CueID != "note" || displays[0].Shown != 4 {
		t.Fatalf("frame 5 display = %v, want note shown 4", displays)
	}
	if left := mustRemaining(t, a, "note"); left != 0 {
		t.Fatalf("Remaining(note) = %d, want 0", left)
	}
	if pending := a.Pending(); len(pending) != 0 {
		t.Fatalf("Pending after resume = %d, want 0", len(pending))
	}
}

func TestForcedCueSurvivesHigherPriorityPreemption(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 20, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 12)
	mustSubmit(t, a, impl.Cue{ID: "forcing", SlotID: "s1", Priority: 1, Forced: true, Length: 5, Arrival: 0})
	if displays := mustAdvance(t, a, 0); len(displays) != 1 || displays[0].CueID != "forcing" {
		t.Fatalf("frame 0 display = %v, want forcing", displays)
	}
	mustSubmit(t, a, impl.Cue{ID: "dialogue", SlotID: "s1", Priority: 9, Length: 2, Arrival: 1})
	displays := mustAdvance(t, a, 1)
	if len(displays) != 1 || displays[0].CueID != "forcing" {
		t.Fatalf("frame 1 display = %v, want forcing to stay", displays)
	}
	if occ, ok := a.Occupant("s1"); !ok || occ != "forcing" {
		t.Fatalf("occupant = %q/%v, want forcing/true", occ, ok)
	}
	if err := a.Preempt("s1", "dialogue"); !errors.Is(err, impl.ErrForcedProtected) {
		t.Fatalf("preempt forced cue error = %v, want ErrForcedProtected", err)
	}
	if occ, ok := a.Occupant("s1"); !ok || occ != "forcing" {
		t.Fatalf("occupant after rejected preemption = %q/%v, want forcing/true", occ, ok)
	}
	if left := mustRemaining(t, a, "forcing"); left != 3 {
		t.Fatalf("Remaining(forcing) = %d, want 3", left)
	}
}

func TestForcedCueDoesNotPreemptOnItsOwn(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 20, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 12)
	mustSubmit(t, a, impl.Cue{ID: "normal", SlotID: "s1", Priority: 9, Length: 2, Arrival: 0})
	if displays := mustAdvance(t, a, 0); len(displays) != 1 || displays[0].CueID != "normal" {
		t.Fatalf("frame 0 display = %v, want normal", displays)
	}
	mustSubmit(t, a, impl.Cue{ID: "forcing", SlotID: "s1", Priority: 1, Forced: true, Length: 1, Arrival: 1})
	displays := mustAdvance(t, a, 1)
	if len(displays) != 1 || displays[0].CueID != "normal" {
		t.Fatalf("frame 1 display = %v, want normal (forced cue must not preempt)", displays)
	}
	displays = mustAdvance(t, a, 2)
	if len(displays) != 1 || displays[0].CueID != "forcing" {
		t.Fatalf("frame 2 display = %v, want forcing once the slot is free", displays)
	}
}

func TestPerFrameCapDefersExcessCandidates(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 1, MaxPerFrame: 1, WindowTicks: 10, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 10)
	mustSlot(t, a, "s2", 2, 10)
	mustSubmit(t, a, impl.Cue{ID: "low", SlotID: "s1", Priority: 5, Length: 2, Arrival: 0})
	mustSubmit(t, a, impl.Cue{ID: "top", SlotID: "s2", Priority: 9, Length: 2, Arrival: 0})
	displays := mustAdvance(t, a, 0)
	if len(displays) != 1 || displays[0].CueID != "top" {
		t.Fatalf("frame 0 display = %v, want only top", displays)
	}
	if _, ok := a.Occupant("s1"); ok {
		t.Fatal("capped candidate occupied a slot without being shown")
	}
	if left := mustRemaining(t, a, "low"); left != 2 {
		t.Fatalf("Remaining(low) = %d, want 2", left)
	}
	if displays := mustAdvance(t, a, 1); len(displays) != 1 || displays[0].CueID != "top" {
		t.Fatalf("frame 1 display = %v, want top", displays)
	}
	if displays := mustAdvance(t, a, 2); len(displays) != 1 || displays[0].CueID != "low" {
		t.Fatalf("frame 2 display = %v, want low", displays)
	}
	if displays := mustAdvance(t, a, 3); len(displays) != 1 || displays[0].CueID != "low" {
		t.Fatalf("frame 3 display = %v, want low", displays)
	}
	if left := mustRemaining(t, a, "low"); left != 0 {
		t.Fatalf("Remaining(low) = %d, want 0", left)
	}
}

func TestSubmitHonoursCueCapacity(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 10, MaxCues: 2})
	mustSlot(t, a, "s1", 2, 10)
	mustSlot(t, a, "s2", 2, 10)
	mustSubmit(t, a, impl.Cue{ID: "c1", SlotID: "s1", Priority: 5, Length: 1, Arrival: 0})
	mustSubmit(t, a, impl.Cue{ID: "c2", SlotID: "s2", Priority: 5, Length: 3, Arrival: 0})
	if err := a.Submit(impl.Cue{ID: "c3", SlotID: "s1", Priority: 5, Length: 1, Arrival: 0}); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("submit over capacity error = %v, want ErrBudgetExhausted", err)
	}
	if _, ok := a.Remaining("c3"); ok {
		t.Fatal("rejected cue was registered")
	}
	if left := mustRemaining(t, a, "c1"); left != 1 {
		t.Fatalf("Remaining(c1) = %d, want 1", left)
	}
	if displays := mustAdvance(t, a, 0); len(displays) != 2 {
		t.Fatalf("frame 0 displays = %d, want 2", len(displays))
	}
	mustSubmit(t, a, impl.Cue{ID: "c3", SlotID: "s1", Priority: 5, Length: 1, Arrival: 1})
	if err := a.Submit(impl.Cue{ID: "c4", SlotID: "s2", Priority: 5, Length: 1, Arrival: 1}); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("second over-capacity submit error = %v, want ErrBudgetExhausted", err)
	}
	if displays := mustAdvance(t, a, 1); len(displays) != 2 {
		t.Fatalf("frame 1 displays = %d, want 2", len(displays))
	}
	if left := mustRemaining(t, a, "c2"); left != 1 {
		t.Fatalf("Remaining(c2) = %d, want 1", left)
	}
}

func TestSetPriorityAndExplicitPreempt(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 10, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 10)
	mustSubmit(t, a, impl.Cue{ID: "a", SlotID: "s1", Priority: 1, Length: 5, Arrival: 0})
	mustAdvance(t, a, 0)
	mustSubmit(t, a, impl.Cue{ID: "b", SlotID: "s1", Priority: 2, Length: 3, Arrival: 1})
	if err := a.SetPriority("b", 9); err != nil {
		t.Fatalf("SetPriority(b, 9) failed: %v", err)
	}
	if err := a.Preempt("s1", "b"); err != nil {
		t.Fatalf("Preempt(s1, b) failed: %v", err)
	}
	if occ, ok := a.Occupant("s1"); !ok || occ != "b" {
		t.Fatalf("occupant after preempt = %q/%v, want b/true", occ, ok)
	}
	if left := mustRemaining(t, a, "a"); left != 4 {
		t.Fatalf("Remaining(a) = %d, want 4", left)
	}
	if left := mustRemaining(t, a, "b"); left != 3 {
		t.Fatalf("Remaining(b) = %d, want 3", left)
	}
	displays := mustAdvance(t, a, 1)
	if len(displays) != 1 || displays[0].CueID != "b" || displays[0].Shown != 1 {
		t.Fatalf("frame 1 display = %v, want b shown 1", displays)
	}
	if left := mustRemaining(t, a, "b"); left != 2 {
		t.Fatalf("Remaining(b) after one frame = %d, want 2", left)
	}
	pending := a.Pending()
	if len(pending) != 1 || pending[0].ID != "a" || pending[0].State != impl.StateDeferred || pending[0].Shown != 1 {
		t.Fatalf("pending view = %+v, want a/deferred/shown 1", pending)
	}
	if err := a.SetPriority("ghost", 5); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("SetPriority(unknown) error = %v, want ErrCueNotFound", err)
	}
	if err := a.Preempt("ghost", "b"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("Preempt(unknown slot) error = %v, want ErrSlotNotFound", err)
	}
	if err := a.Preempt("s1", "ghost"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Preempt(unknown cue) error = %v, want ErrCueNotFound", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := impl.Config{MinReadTicks: 2, MaxPerFrame: 4, WindowTicks: 20, MaxCues: 8}
	a := newArbiter(t, cfg)
	mustSlot(t, a, "s1", 2, 12)
	mustSubmit(t, a, impl.Cue{ID: "a", SlotID: "s1", Priority: 1, Length: 4, Arrival: 0})
	mustAdvance(t, a, 0)
	mustSubmit(t, a, impl.Cue{ID: "b", SlotID: "s1", Priority: 9, Length: 3, Arrival: 2})
	mustAdvance(t, a, 1)
	if displays := mustAdvance(t, a, 2); len(displays) != 1 || displays[0].CueID != "b" {
		t.Fatalf("frame 2 display = %v, want b", displays)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty data")
	}
	restored := newArbiter(t, cfg)
	mustSlot(t, restored, "s1", 2, 12)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if occ, ok := restored.Occupant("s1"); !ok || occ != "b" {
		t.Fatalf("restored occupant = %q/%v, want b/true", occ, ok)
	}
	if left := mustRemaining(t, restored, "a"); left != 2 {
		t.Fatalf("restored Remaining(a) = %d, want 2", left)
	}
	if left := mustRemaining(t, restored, "b"); left != 2 {
		t.Fatalf("restored Remaining(b) = %d, want 2", left)
	}
	pending := restored.Pending()
	if len(pending) != 1 || pending[0].ID != "a" || pending[0].Shown != 2 || pending[0].State != impl.StateDeferred || pending[0].Remaining != 2 {
		t.Fatalf("restored pending view = %+v, want a/shown 2/deferred/remaining 2", pending)
	}
	for tick := 3; tick <= 6; tick++ {
		got := mustAdvance(t, a, tick)
		restoredGot := mustAdvance(t, restored, tick)
		if !reflect.DeepEqual(got, restoredGot) {
			t.Fatalf("frame %d divergence: live=%v restored=%v", tick, got, restoredGot)
		}
	}
	if !reflect.DeepEqual(a.Pending(), restored.Pending()) {
		t.Fatalf("pending divergence: live=%v restored=%v", a.Pending(), restored.Pending())
	}
	if left := mustRemaining(t, restored, "a"); left != 0 {
		t.Fatalf("restored Remaining(a) after replay = %d, want 0", left)
	}
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	cfg := impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 20, MaxCues: 8}
	a := newArbiter(t, cfg)
	mustSlot(t, a, "s1", 2, 12)
	mustSubmit(t, a, impl.Cue{ID: "a", SlotID: "s1", Priority: 1, Length: 4, Arrival: 0})
	mustAdvance(t, a, 0)

	broken := [][]byte{
		[]byte("{not a snapshot"),
		[]byte(`{"version":1,"last_tick":0,"slots":[{"id":"s1","rows":2,"cols":12,"occupant":"ghost"}],"cues":[{"id":"a","slot_id":"s1","priority":1,"length":4,"arrival":0,"shown":1,"state":"deferred"}]}`),
		[]byte(`{"version":7,"last_tick":0,"slots":[],"cues":[]}`),
	}
	for i, payload := range broken {
		if err := a.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(broken %d) error = %v, want ErrInvalidSnapshot", i, err)
		}
		if occ, ok := a.Occupant("s1"); !ok || occ != "a" {
			t.Fatalf("occupant after broken restore %d = %q/%v, want a/true", i, occ, ok)
		}
		if left := mustRemaining(t, a, "a"); left != 3 {
			t.Fatalf("Remaining(a) after broken restore %d = %d, want 3", i, left)
		}
	}
}

func TestReleaseOnlyCurrentOccupant(t *testing.T) {
	a := newArbiter(t, impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 20, MaxCues: 8})
	mustSlot(t, a, "s1", 2, 12)
	mustSlot(t, a, "s2", 2, 12)
	mustSubmit(t, a, impl.Cue{ID: "a", SlotID: "s1", Priority: 1, Length: 5, Arrival: 0})
	mustSubmit(t, a, impl.Cue{ID: "b", SlotID: "s2", Priority: 1, Length: 5, Arrival: 0})
	if displays := mustAdvance(t, a, 0); len(displays) != 2 {
		t.Fatalf("frame 0 displays = %d, want 2", len(displays))
	}
	if err := a.Release("s1", "b"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("release by wrong cue error = %v, want ErrCueNotFound", err)
	}
	if occ, ok := a.Occupant("s1"); !ok || occ != "a" {
		t.Fatalf("occupant s1 = %q/%v, want a/true", occ, ok)
	}
	if occ, ok := a.Occupant("s2"); !ok || occ != "b" {
		t.Fatalf("occupant s2 = %q/%v, want b/true", occ, ok)
	}
	if left := mustRemaining(t, a, "b"); left != 4 {
		t.Fatalf("Remaining(b) after rejected release = %d, want 4", left)
	}
	if err := a.Release("ghost", "a"); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("release unknown slot error = %v, want ErrSlotNotFound", err)
	}
	if err := a.Release("s1", "a"); err != nil {
		t.Fatalf("Release(s1, a) failed: %v", err)
	}
	if _, ok := a.Occupant("s1"); ok {
		t.Fatal("slot s1 still occupied after release")
	}
	if left := mustRemaining(t, a, "a"); left != 4 {
		t.Fatalf("Remaining(a) after release = %d, want 4", left)
	}
	displays := mustAdvance(t, a, 1)
	if len(displays) != 2 {
		t.Fatalf("frame 1 displays = %d, want 2", len(displays))
	}
	seen := map[string]bool{}
	for _, d := range displays {
		seen[d.CueID] = true
	}
	if !seen["a"] || !seen["b"] {
		t.Fatalf("frame 1 cues = %v, want both a and b", seen)
	}
	if left := mustRemaining(t, a, "a"); left != 3 {
		t.Fatalf("Remaining(a) after resume = %d, want 3", left)
	}
	if left := mustRemaining(t, a, "b"); left != 3 {
		t.Fatalf("Remaining(b) = %d, want 3", left)
	}
}

func TestReplayIsDeterministic(t *testing.T) {
	cfg := impl.Config{MinReadTicks: 1, MaxPerFrame: 2, WindowTicks: 10, MaxCues: 8}
	build := func() *impl.SubtitleSlotArbiter {
		a := impl.NewSubtitleSlotArbiter(cfg)
		if a == nil {
			t.Fatal("NewSubtitleSlotArbiter returned nil")
		}
		if err := a.AddSlot("s1", 2, 10); err != nil {
			t.Fatalf("AddSlot(s1) failed: %v", err)
		}
		if err := a.AddSlot("s2", 2, 10); err != nil {
			t.Fatalf("AddSlot(s2) failed: %v", err)
		}
		cues := []impl.Cue{
			{ID: "a", SlotID: "s1", Priority: 3, Length: 2, Arrival: 0},
			{ID: "b", SlotID: "s2", Priority: 7, Length: 3, Arrival: 0},
			{ID: "c", SlotID: "s1", Priority: 5, Length: 2, Arrival: 1},
			{ID: "d", SlotID: "s2", Priority: 7, Length: 2, Arrival: 2},
			{ID: "e", SlotID: "s1", Priority: 9, Length: 1, Arrival: 2},
		}
		for _, cue := range cues {
			if err := a.Submit(cue); err != nil {
				t.Fatalf("Submit(%q) failed: %v", cue.ID, err)
			}
		}
		return a
	}
	first := build()
	second := build()
	total := 0
	for tick := 0; tick <= 5; tick++ {
		got := mustAdvance(t, first, tick)
		again := mustAdvance(t, second, tick)
		if !reflect.DeepEqual(got, again) {
			t.Fatalf("frame %d differs between identical runs: %v vs %v", tick, got, again)
		}
		total += len(got)
	}
	if total != 10 {
		t.Fatalf("total displays = %d, want 10", total)
	}
	if !reflect.DeepEqual(first.Pending(), second.Pending()) {
		t.Fatalf("pending sets differ: %v vs %v", first.Pending(), second.Pending())
	}
}
