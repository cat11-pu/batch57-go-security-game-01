package task

import (
	"errors"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-04"
)

func newArbiter(t *testing.T) *impl.SubtitleTrackArbiter {
	t.Helper()
	a := impl.NewSubtitleTrackArbiter(impl.Config{
		SlotBudget:     12,
		PrimaryReserve: 6,
		MinReadFrames:  2,
		MaxRows:        2,
	})
	if a == nil {
		t.Fatal("NewSubtitleTrackArbiter returned nil")
	}
	return a
}

func newTightArbiter(t *testing.T, slot, reserve int) *impl.SubtitleTrackArbiter {
	t.Helper()
	a := impl.NewSubtitleTrackArbiter(impl.Config{
		SlotBudget:     slot,
		PrimaryReserve: reserve,
		MinReadFrames:  2,
		MaxRows:        2,
	})
	if a == nil {
		t.Fatal("NewSubtitleTrackArbiter returned nil")
	}
	return a
}

func mustAddTrack(t *testing.T, a *impl.SubtitleTrackArbiter, trackID string) {
	t.Helper()
	if err := a.AddTrack(trackID); err != nil {
		t.Fatalf("AddTrack(%q) failed: %v", trackID, err)
	}
}

func mustSetPrimary(t *testing.T, a *impl.SubtitleTrackArbiter, trackID string) {
	t.Helper()
	if err := a.SetPrimary(trackID); err != nil {
		t.Fatalf("SetPrimary(%q) failed: %v", trackID, err)
	}
}

func mustSubmit(t *testing.T, a *impl.SubtitleTrackArbiter, trackID string, cue impl.Cue) {
	t.Helper()
	if err := a.Submit(trackID, cue); err != nil {
		t.Fatalf("Submit(%q, %+v) failed: %v", trackID, cue, err)
	}
}

func mustAllocate(t *testing.T, a *impl.SubtitleTrackArbiter, tick int) []impl.Share {
	t.Helper()
	shares, err := a.Allocate(tick)
	if err != nil {
		t.Fatalf("Allocate(%d) failed: %v", tick, err)
	}
	return shares
}

func mustBudget(t *testing.T, a *impl.SubtitleTrackArbiter, trackID string) int {
	t.Helper()
	held, err := a.Budget(trackID)
	if err != nil {
		t.Fatalf("Budget(%q) failed: %v", trackID, err)
	}
	return held
}

func trackView(t *testing.T, a *impl.SubtitleTrackArbiter, trackID string) impl.TrackView {
	t.Helper()
	for _, view := range a.Tracks() {
		if view.TrackID == trackID {
			return view
		}
	}
	t.Fatalf("Tracks() has no view for %q", trackID)
	return impl.TrackView{}
}

func TestAddTrackRejectsDuplicate(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")

	if err := a.AddTrack("zh"); !errors.Is(err, impl.ErrTrackDuplicate) {
		t.Fatalf("AddTrack(zh) again error = %v, want ErrTrackDuplicate", err)
	}
	if err := a.AddTrack(""); !errors.Is(err, impl.ErrInvalidTrack) {
		t.Fatalf("AddTrack with a blank number error = %v, want ErrInvalidTrack", err)
	}

	views := a.Tracks()
	if len(views) != 2 {
		t.Fatalf("len(Tracks()) = %d, want 2", len(views))
	}
	if views[0].TrackID != "zh" || views[1].TrackID != "en" {
		t.Fatalf("track order = %q, %q, want zh, en", views[0].TrackID, views[1].TrackID)
	}
	if !views[0].Active || !views[1].Active {
		t.Fatalf("track views = %+v, want both active", views)
	}
	if stats := a.Stats(); stats.Tracks != 2 || stats.Active != 2 {
		t.Fatalf("Stats = %+v, want two tracked and active tracks", stats)
	}
}

func TestUnknownTrackOperationsFail(t *testing.T) {
	a := newArbiter(t)

	if err := a.SetPrimary("ghost"); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("SetPrimary on an unknown track error = %v, want ErrTrackNotFound", err)
	}
	if err := a.Submit("ghost", impl.Cue{ID: "c1", Start: 0, Frames: 2, Rows: 1}); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("Submit on an unknown track error = %v, want ErrTrackNotFound", err)
	}
	if _, err := a.Budget("ghost"); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("Budget on an unknown track error = %v, want ErrTrackNotFound", err)
	}
	if err := a.Release("ghost", "c1"); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("Release on an unknown track error = %v, want ErrTrackNotFound", err)
	}
	if err := a.Deactivate("ghost"); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("Deactivate on an unknown track error = %v, want ErrTrackNotFound", err)
	}
	if views := a.Tracks(); len(views) != 0 {
		t.Fatalf("len(Tracks()) = %d, want 0 after rejected operations", len(views))
	}
}

func TestSubmitValidatesCueFields(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")

	cases := []impl.Cue{
		{ID: "", Start: 0, Frames: 2, Rows: 1},
		{ID: "short", Start: 0, Frames: 1, Rows: 1},
		{ID: "wide", Start: 0, Frames: 2, Rows: 3},
		{ID: "early", Start: -1, Frames: 2, Rows: 1},
	}
	for _, cue := range cases {
		if err := a.Submit("zh", cue); !errors.Is(err, impl.ErrInvalidCue) {
			t.Fatalf("Submit(%+v) error = %v, want ErrInvalidCue", cue, err)
		}
	}

	mustSubmit(t, a, "zh", impl.Cue{ID: "c1", Start: 0, Frames: 4, Rows: 1})
	if err := a.Submit("zh", impl.Cue{ID: "c1", Start: 1, Frames: 2, Rows: 1}); !errors.Is(err, impl.ErrCueDuplicate) {
		t.Fatalf("Submit with a repeated cue number error = %v, want ErrCueDuplicate", err)
	}
	if view := trackView(t, a, "zh"); view.Pending != 1 || view.Allocated != 0 {
		t.Fatalf("view after submits = %+v, want one pending and nothing allocated", view)
	}
}

func TestAllocateWithoutPrimaryFails(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 0, Frames: 4, Rows: 1})

	shares, err := a.Allocate(0)
	if !errors.Is(err, impl.ErrPrimaryMissing) {
		t.Fatalf("Allocate without a primary error = %v, want ErrPrimaryMissing", err)
	}
	if shares != nil {
		t.Fatalf("Allocate without a primary returned %d shares, want none", len(shares))
	}
	if got := a.Remaining(0); got != 12 {
		t.Fatalf("Remaining(0) = %d, want the untouched budget 12", got)
	}
	if stats := a.Stats(); stats.Allocated != 0 || stats.Held != 0 {
		t.Fatalf("Stats after rejected Allocate = %+v, want no allocation", stats)
	}
}

func TestSetPrimaryRequiresActiveTrack(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustAddTrack(t, a, "fr")

	mustSetPrimary(t, a, "zh")
	if err := a.SetPrimary("ghost"); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("SetPrimary on an unknown track error = %v, want ErrTrackNotFound", err)
	}
	if view := trackView(t, a, "zh"); !view.Primary {
		t.Fatal("the rejected SetPrimary moved the primary marker away from zh")
	}

	if err := a.Deactivate("fr"); err != nil {
		t.Fatalf("Deactivate(fr) failed: %v", err)
	}
	if err := a.SetPrimary("fr"); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("SetPrimary on a deactivated track error = %v, want ErrTrackNotFound", err)
	}
	if err := a.Submit("fr", impl.Cue{ID: "fr-1", Start: 0, Frames: 2, Rows: 1}); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("Submit on a deactivated track error = %v, want ErrTrackNotFound", err)
	}
	if view := trackView(t, a, "zh"); !view.Primary {
		t.Fatal("the rejected SetPrimary changed the primary track")
	}

	if err := a.Deactivate("zh"); err != nil {
		t.Fatalf("Deactivate(zh) failed: %v", err)
	}
	if _, err := a.Allocate(0); !errors.Is(err, impl.ErrPrimaryMissing) {
		t.Fatalf("Allocate after deactivating the primary error = %v, want ErrPrimaryMissing", err)
	}
}

func TestPrimaryAllocatedBeforeSecondary(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustSetPrimary(t, a, "zh")

	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 0, Frames: 6, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-1", Start: 0, Frames: 4, Rows: 1})

	shares := mustAllocate(t, a, 0)
	if len(shares) != 2 {
		t.Fatalf("Allocate returned %d shares, want 2", len(shares))
	}
	if shares[0].TrackID != "zh" || shares[0].CueID != "zh-1" || shares[0].Rows != 1 || shares[0].Frames != 6 || shares[0].Cost != 6 {
		t.Fatalf("first share = %+v, want zh-1 with one row and six frames", shares[0])
	}
	if shares[1].TrackID != "en" || shares[1].CueID != "en-1" || shares[1].Frames != 4 || shares[1].Cost != 4 {
		t.Fatalf("second share = %+v, want en-1 with four frames", shares[1])
	}
	total := shares[0].Cost + shares[1].Cost
	if total > 12 {
		t.Fatalf("granted cost %d exceeds the frame budget 12", total)
	}
	if got := mustBudget(t, a, "zh"); got != 6 {
		t.Fatalf("Budget(zh) = %d, want 6", got)
	}
	if got := mustBudget(t, a, "en"); got != 4 {
		t.Fatalf("Budget(en) = %d, want 4", got)
	}
	if got := a.Remaining(0); got != 2 {
		t.Fatalf("Remaining(0) = %d, want 2", got)
	}
	if view := trackView(t, a, "zh"); view.Displayed != 6 {
		t.Fatalf("zh displayed = %d, want 6", view.Displayed)
	}
	if view := trackView(t, a, "en"); view.Displayed != 4 {
		t.Fatalf("en displayed = %d, want 4", view.Displayed)
	}
}

func TestSecondaryOverBudgetLeavesPrimaryIntact(t *testing.T) {
	a := newTightArbiter(t, 8, 7)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustSetPrimary(t, a, "zh")

	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-0", Start: 0, Frames: 7, Rows: 1})
	mustAllocate(t, a, 0)
	if got := mustBudget(t, a, "zh"); got != 7 {
		t.Fatalf("Budget(zh) after the first frame = %d, want 7", got)
	}

	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 1, Frames: 7, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-1", Start: 1, Frames: 2, Rows: 1})

	shares, err := a.Allocate(1)
	if !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Allocate with a secondary that cannot reach the floor error = %v, want ErrBudgetExceeded", err)
	}
	if shares != nil {
		t.Fatalf("rejected Allocate returned %d shares, want none", len(shares))
	}
	if got := mustBudget(t, a, "zh"); got != 7 {
		t.Fatalf("Budget(zh) after the rejected frame = %d, want the earlier 7", got)
	}
	if view := trackView(t, a, "zh"); view.Displayed != 7 || view.Pending != 1 {
		t.Fatalf("zh view after the rejected frame = %+v, want displayed 7 and one pending cue", view)
	}
	if got := a.Remaining(1); got != 8 {
		t.Fatalf("Remaining(1) = %d, want the frame budget to be untouched", got)
	}
	if stats := a.Stats(); stats.Allocated != 1 || stats.Held != 7 {
		t.Fatalf("Stats after the rejected frame = %+v, want only the first grant", stats)
	}
}

func TestReleaseReturnsBudgetOnlyOnce(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustSetPrimary(t, a, "zh")

	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 0, Frames: 6, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-1", Start: 0, Frames: 4, Rows: 1})
	shares := mustAllocate(t, a, 0)

	if err := a.Release("en", "en-1"); err != nil {
		t.Fatalf("Release(en, en-1) failed: %v", err)
	}
	if got := mustBudget(t, a, "en"); got != 0 {
		t.Fatalf("Budget(en) after release = %d, want 0", got)
	}
	if got := a.Remaining(0); got != 6 {
		t.Fatalf("Remaining(0) after release = %d, want 6", got)
	}
	if err := a.Release("en", "en-1"); err != nil {
		t.Fatalf("second Release(en, en-1) failed: %v", err)
	}
	if got := a.Remaining(0); got != 6 {
		t.Fatalf("Remaining(0) after the repeated release = %d, want the budget returned once", got)
	}
	if err := a.Release("en", "ghost"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Release of an unknown cue error = %v, want ErrCueNotFound", err)
	}
	if err := a.Release("ghost", "en-1"); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("Release on an unknown track error = %v, want ErrTrackNotFound", err)
	}

	again := mustAllocate(t, a, 0)
	if !reflect.DeepEqual(shares, again) {
		t.Fatalf("repeated Allocate(0) shares = %+v, want the first decision %+v", again, shares)
	}
	if got := mustBudget(t, a, "zh"); got != 6 {
		t.Fatalf("Budget(zh) after the repeated allocation = %d, want 6", got)
	}
}

func TestRepeatedAllocateSameTickIsStable(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustSetPrimary(t, a, "zh")
	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 5, Frames: 4, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-1", Start: 5, Frames: 4, Rows: 1})

	first := mustAllocate(t, a, 5)
	stats := a.Stats()
	views := a.Tracks()
	remaining := a.Remaining(5)

	second := mustAllocate(t, a, 5)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated Allocate(5) = %+v, want %+v", second, first)
	}
	if !reflect.DeepEqual(stats, a.Stats()) {
		t.Fatalf("Stats changed on a repeated allocation: %+v then %+v", stats, a.Stats())
	}
	if !reflect.DeepEqual(views, a.Tracks()) {
		t.Fatalf("track views changed on a repeated allocation")
	}
	if got := a.Remaining(5); got != remaining {
		t.Fatalf("Remaining(5) changed on a repeated allocation: %d then %d", remaining, got)
	}
}

func TestEarlierTickLeavesOccupancyUntouched(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustSetPrimary(t, a, "zh")
	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 0, Frames: 6, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-1", Start: 0, Frames: 4, Rows: 1})
	mustAllocate(t, a, 10)

	stats := a.Stats()
	views := a.Tracks()
	remaining := a.Remaining(10)

	// A frame number before the one already decided must not move anything.
	a.Allocate(4)

	if !reflect.DeepEqual(stats, a.Stats()) {
		t.Fatalf("Stats changed after an earlier frame: %+v then %+v", stats, a.Stats())
	}
	if !reflect.DeepEqual(views, a.Tracks()) {
		t.Fatalf("track views changed after an earlier frame")
	}
	if got := a.Remaining(10); got != remaining {
		t.Fatalf("Remaining(10) changed after an earlier frame: %d then %d", remaining, got)
	}
	if got := mustBudget(t, a, "zh"); got != 6 {
		t.Fatalf("Budget(zh) = %d, want 6", got)
	}
	if got := a.Remaining(4); got != 12 {
		t.Fatalf("Remaining(4) = %d, want the untouched frame budget", got)
	}
}

func TestSwitchPrimaryKeepsDisplayedFrames(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustSetPrimary(t, a, "zh")
	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 0, Frames: 4, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-1", Start: 0, Frames: 2, Rows: 1})
	mustAllocate(t, a, 0)

	mustSetPrimary(t, a, "en")

	if got := mustBudget(t, a, "zh"); got != 4 {
		t.Fatalf("Budget(zh) after the switch = %d, want the untouched 4", got)
	}
	if got := mustBudget(t, a, "en"); got != 2 {
		t.Fatalf("Budget(en) after the switch = %d, want the untouched 2", got)
	}
	if view := trackView(t, a, "zh"); view.Displayed != 4 || view.Primary {
		t.Fatalf("zh view after the switch = %+v, want displayed 4 and no primary marker", view)
	}
	if view := trackView(t, a, "en"); view.Displayed != 2 || !view.Primary {
		t.Fatalf("en view after the switch = %+v, want displayed 2 and the primary marker", view)
	}

	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-2", Start: 1, Frames: 5, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-2", Start: 1, Frames: 5, Rows: 1})
	shares := mustAllocate(t, a, 1)

	if len(shares) != 2 {
		t.Fatalf("Allocate(1) returned %d shares, want 2", len(shares))
	}
	if shares[0].TrackID != "en" || shares[0].Frames != 5 || shares[0].Cost != 5 {
		t.Fatalf("first share after the switch = %+v, want the new primary en-2 with five frames", shares[0])
	}
	if shares[1].TrackID != "zh" || shares[1].Frames != 5 || shares[1].Cost != 5 {
		t.Fatalf("second share after the switch = %+v, want the former primary zh-2 with five frames", shares[1])
	}
	if got := mustBudget(t, a, "zh"); got != 9 {
		t.Fatalf("Budget(zh) = %d, want 4 plus 5", got)
	}
	if got := mustBudget(t, a, "en"); got != 7 {
		t.Fatalf("Budget(en) = %d, want 2 plus 5", got)
	}
	if view := trackView(t, a, "zh"); view.Displayed != 9 {
		t.Fatalf("zh displayed = %d, want 9", view.Displayed)
	}
	if view := trackView(t, a, "en"); view.Displayed != 7 {
		t.Fatalf("en displayed = %d, want 7", view.Displayed)
	}
}

func TestClippedCueOccupiesNoSlot(t *testing.T) {
	a := newTightArbiter(t, 6, 6)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustSetPrimary(t, a, "zh")
	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 0, Frames: 6, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-1", Start: 0, Frames: 2, Rows: 1})

	shares, err := a.Allocate(0)
	if !errors.Is(err, impl.ErrCueClipped) {
		t.Fatalf("Allocate with a secondary compressed to zero frames error = %v, want ErrCueClipped", err)
	}
	if shares != nil {
		t.Fatalf("clipped Allocate returned %d shares, want none", len(shares))
	}
	if stats := a.Stats(); stats.Clipped != 1 || stats.Held != 0 {
		t.Fatalf("Stats after the clip = %+v, want one clip and no held units", stats)
	}
	if got := mustBudget(t, a, "zh"); got != 0 {
		t.Fatalf("Budget(zh) after the clip = %d, want the frame to be rolled back", got)
	}
	if got := a.Remaining(0); got != 6 {
		t.Fatalf("Remaining(0) after the clip = %d, want 6", got)
	}
	if view := trackView(t, a, "zh"); view.Pending != 1 {
		t.Fatalf("zh view after the clip = %+v, want its cue back to pending", view)
	}
	if view := trackView(t, a, "en"); view.Pending != 0 || view.Allocated != 0 {
		t.Fatalf("en view after the clip = %+v, want the clipped cue to stay out of the slot", view)
	}

	retry := mustAllocate(t, a, 0)
	if len(retry) != 1 || retry[0].CueID != "zh-1" || retry[0].Cost != 6 {
		t.Fatalf("retried Allocate(0) = %+v, want only the primary grant zh-1", retry)
	}
	if stats := a.Stats(); stats.Clipped != 1 {
		t.Fatalf("Stats after the retry = %+v, want the clip recorded once", stats)
	}
	if got := a.Remaining(0); got != 0 {
		t.Fatalf("Remaining(0) after the retry = %d, want 0", got)
	}
}

func TestSnapshotRestoreKeepsBalances(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustSetPrimary(t, a, "zh")
	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 0, Frames: 4, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-1", Start: 0, Frames: 4, Rows: 1})
	mustAllocate(t, a, 0)

	state, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(state.Tracks) != 2 || state.Primary != "zh" {
		t.Fatalf("snapshot = %+v, want two tracks with zh primary", state)
	}

	// Change the live arbiter after the snapshot was taken.
	if err := a.Release("en", "en-1"); err != nil {
		t.Fatalf("Release after Snapshot failed: %v", err)
	}
	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-2", Start: 1, Frames: 2, Rows: 1})
	mustAllocate(t, a, 1)

	restored := newArbiter(t)
	if err := restored.Restore(state); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := mustBudget(t, restored, "zh"); got != 4 {
		t.Fatalf("Budget(zh) after Restore = %d, want 4", got)
	}
	if got := mustBudget(t, restored, "en"); got != 4 {
		t.Fatalf("Budget(en) after Restore = %d, want 4", got)
	}
	if got := restored.Remaining(0); got != 4 {
		t.Fatalf("Remaining(0) after Restore = %d, want 4", got)
	}
	if view := trackView(t, restored, "zh"); view.Displayed != 4 {
		t.Fatalf("restored zh view = %+v, want displayed 4", view)
	}
	if view := trackView(t, restored, "en"); view.Displayed != 4 || view.Held != 4 || view.Allocated != 1 {
		t.Fatalf("restored en view = %+v, want displayed 4, held 4 and one allocation", view)
	}
	if view := trackView(t, restored, "zh"); view.Displayed != 4 || view.Held != 4 || !view.Primary {
		t.Fatalf("restored zh view = %+v, want displayed 4, held 4 and the primary marker", view)
	}

	mustSubmit(t, restored, "en", impl.Cue{ID: "en-2", Start: 1, Frames: 4, Rows: 1})
	shares := mustAllocate(t, restored, 1)
	if len(shares) != 1 || shares[0].CueID != "en-2" || shares[0].Cost != 4 {
		t.Fatalf("Allocate(1) on the restored arbiter = %+v, want the en-2 grant", shares)
	}
	if got := mustBudget(t, restored, "en"); got != 8 {
		t.Fatalf("Budget(en) after the restored grant = %d, want 4 plus 4", got)
	}
}

func TestSnapshotRejectsCorruptState(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustAddTrack(t, a, "en")
	mustSetPrimary(t, a, "zh")
	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 0, Frames: 4, Rows: 1})
	mustSubmit(t, a, "en", impl.Cue{ID: "en-1", Start: 0, Frames: 4, Rows: 1})
	mustAllocate(t, a, 0)

	before, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	badVersion := before
	badVersion.Version = before.Version + 7
	if err := a.Restore(badVersion); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a wrong version error = %v, want ErrInvalidSnapshot", err)
	}

	badBudget := before
	badBudget.Budget = -1
	if err := a.Restore(badBudget); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a negative budget error = %v, want ErrInvalidSnapshot", err)
	}

	badPrimary := before
	badPrimary.Primary = "ghost"
	if err := a.Restore(badPrimary); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with an unknown primary error = %v, want ErrInvalidSnapshot", err)
	}

	badHeld := before
	badHeld.Tracks = append([]impl.TrackState(nil), before.Tracks...)
	badHeld.Tracks[0].Held = badHeld.Tracks[0].Held + 1
	if err := a.Restore(badHeld); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with an occupancy that does not add up error = %v, want ErrInvalidSnapshot", err)
	}

	after, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after rejected restores failed: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("rejected Restore changed the live state: %+v then %+v", before, after)
	}
	if got := mustBudget(t, a, "zh"); got != 4 {
		t.Fatalf("Budget(zh) after rejected restores = %d, want 4", got)
	}
	if got := a.Remaining(0); got != 4 {
		t.Fatalf("Remaining(0) after rejected restores = %d, want 4", got)
	}
}

func TestConcurrentAllocateAndReaders(t *testing.T) {
	a := newArbiter(t)
	mustAddTrack(t, a, "zh")
	mustSetPrimary(t, a, "zh")
	mustSubmit(t, a, "zh", impl.Cue{ID: "zh-1", Start: 0, Frames: 6, Rows: 1})

	const readers = 6
	const loops = 60
	start := make(chan struct{})
	problems := make(chan string, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				held, err := a.Budget("zh")
				if err != nil {
					problems <- "Budget failed: " + err.Error()
					return
				}
				if held < 0 || held > 12 {
					problems <- "Budget reported an impossible hold"
					return
				}
				if rem := a.Remaining(0); rem < 0 || rem > 12 {
					problems <- "Remaining reported an impossible balance"
					return
				}
				views := a.Tracks()
				if len(views) != 1 || views[0].TrackID != "zh" {
					problems <- "Tracks reported an incomplete view"
					return
				}
				if views[0].Held < 0 || views[0].Held > 12 {
					problems <- "track view reported an impossible hold"
					return
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)

	shares, err := a.Allocate(0)
	wg.Wait()
	close(problems)

	if err != nil {
		t.Fatalf("Allocate under concurrent readers failed: %v", err)
	}
	if len(shares) != 1 || shares[0].Cost != 6 {
		t.Fatalf("Allocate returned %+v, want the single zh-1 grant", shares)
	}
	for problem := range problems {
		t.Fatal(problem)
	}
	if got := mustBudget(t, a, "zh"); got != 6 {
		t.Fatalf("Budget(zh) after the concurrent run = %d, want 6", got)
	}
	if got := a.Remaining(0); got != 6 {
		t.Fatalf("Remaining(0) after the concurrent run = %d, want 6", got)
	}
	if stats := a.Stats(); stats.Allocated != 1 || stats.Held != 6 || stats.Displayed != 6 {
		t.Fatalf("Stats after the concurrent run = %+v, want one grant of six frames", stats)
	}
}
