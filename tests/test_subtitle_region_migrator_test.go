package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-03"
)

func newMigrator(t *testing.T, minReadFrames, windowFrames int) *impl.SubtitleRegionMigrator {
	t.Helper()
	m := impl.NewSubtitleRegionMigrator(impl.Config{MinReadFrames: minReadFrames, WindowFrames: windowFrames})
	if m == nil {
		t.Fatal("NewSubtitleRegionMigrator returned nil")
	}
	return m
}

func mustRegion(t *testing.T, m *impl.SubtitleRegionMigrator, regionID string, rows, cols int) {
	t.Helper()
	if err := m.AddRegion(regionID, rows, cols); err != nil {
		t.Fatalf("AddRegion(%q, %d, %d) failed: %v", regionID, rows, cols, err)
	}
}

func mustSubmit(t *testing.T, m *impl.SubtitleRegionMigrator, cue impl.Cue) {
	t.Helper()
	if err := m.Submit(cue); err != nil {
		t.Fatalf("Submit(%q) failed: %v", cue.ID, err)
	}
}

func mustPlan(t *testing.T, m *impl.SubtitleRegionMigrator, cueID string) impl.MigrationPlan {
	t.Helper()
	plan, err := m.Plan(cueID)
	if err != nil {
		t.Fatalf("Plan(%q) failed: %v", cueID, err)
	}
	return plan
}

func viewOf(t *testing.T, views []impl.RegionView, regionID string) impl.RegionView {
	t.Helper()
	for _, view := range views {
		if view.ID == regionID {
			return view
		}
	}
	t.Fatalf("region %q is missing from views %+v", regionID, views)
	return impl.RegionView{}
}

func requireOccupancy(t *testing.T, views []impl.RegionView, regionID string, want ...string) {
	t.Helper()
	view := viewOf(t, views, regionID)
	if len(view.Occupied) != len(want) {
		t.Fatalf("%s occupied = %v, want %v", regionID, view.Occupied, want)
	}
	for i := range want {
		if view.Occupied[i] != want[i] {
			t.Fatalf("%s occupied = %v, want %v in placement order", regionID, view.Occupied, want)
		}
	}
	if view.Free != view.Rows-len(view.Occupied) {
		t.Fatalf("%s reports %d free rows for %d of %d rows", regionID, view.Free, len(view.Occupied), view.Rows)
	}
}

func TestAddRegionRegistersLimitsAndIsIdempotent(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 2, 12)
	mustRegion(t, m, "note", 1, 12)
	if err := m.AddRegion("dialogue", 2, 12); err != nil {
		t.Fatalf("repeated AddRegion with identical limits failed: %v", err)
	}
	if err := m.AddRegion("dialogue", 3, 12); !errors.Is(err, impl.ErrMigrationDenied) {
		t.Fatalf("AddRegion with conflicting limits error = %v, want ErrMigrationDenied", err)
	}

	views := m.Regions()
	if len(views) != 2 {
		t.Fatalf("Regions() returned %d regions, want 2: %+v", len(views), views)
	}
	dialogue := viewOf(t, views, "dialogue")
	if dialogue.Rows != 2 || dialogue.Cols != 12 {
		t.Fatalf("dialogue limits = %dx%d, want 2x12", dialogue.Rows, dialogue.Cols)
	}
	if dialogue.Free != 2 || len(dialogue.Occupied) != 0 {
		t.Fatalf("dialogue occupancy = %+v, want two free rows", dialogue)
	}
	if note := viewOf(t, views, "note"); note.Rows != 1 || note.Cols != 12 {
		t.Fatalf("note limits = %dx%d, want 1x12", note.Rows, note.Cols)
	}
	if views[0].ID != "dialogue" || views[1].ID != "note" {
		t.Fatalf("Regions() order = %q, %q, want registration order", views[0].ID, views[1].ID)
	}
}

func TestUnknownIdentifiersAreReported(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 2, 12)

	if err := m.Submit(impl.Cue{ID: "c1", RegionID: "missing", Text: "hello", Need: 3, Arrival: 1}); !errors.Is(err, impl.ErrRegionNotFound) {
		t.Fatalf("Submit to an unknown region error = %v, want ErrRegionNotFound", err)
	}
	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "hello", Need: 3, Arrival: 1})

	if err := m.Occupy("missing", "c1"); !errors.Is(err, impl.ErrRegionNotFound) {
		t.Fatalf("Occupy on an unknown region error = %v, want ErrRegionNotFound", err)
	}
	if err := m.Occupy("dialogue", "ghost"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Occupy with an unknown cue error = %v, want ErrCueNotFound", err)
	}
	if err := m.Release("dialogue", "ghost"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Release with an unknown cue error = %v, want ErrCueNotFound", err)
	}
	if _, err := m.Plan("ghost"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Plan on an unknown cue error = %v, want ErrCueNotFound", err)
	}
	requireOccupancy(t, m.Regions(), "dialogue", "c1")
}

func TestSubmitDuplicateKeepsFirstContent(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 1, 12)
	mustRegion(t, m, "note", 1, 20)

	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "first", Need: 4, Shown: 1, Arrival: 1})
	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "second", Need: 9, Shown: 0, Arrival: 5})

	views := m.Regions()
	requireOccupancy(t, views, "dialogue", "c1")
	requireOccupancy(t, views, "note")

	plan := mustPlan(t, m, "c1")
	if plan.CueID != "c1" || plan.From != "dialogue" || plan.To != "note" {
		t.Fatalf("plan = %+v, want c1 moving from dialogue to note", plan)
	}
	if plan.Shown != 1 || plan.Debt != 3 || plan.Need != 3 {
		t.Fatalf("plan shown/debt/need = %d/%d/%d, want 1/3/3 from the first submission", plan.Shown, plan.Debt, plan.Need)
	}
}

func TestSubmitFallsBackToRegionWithFreeRow(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 1, 12)
	mustRegion(t, m, "note", 1, 12)

	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "a", Need: 3, Arrival: 1})
	mustSubmit(t, m, impl.Cue{ID: "c2", RegionID: "dialogue", Text: "b", Need: 3, Arrival: 2})

	views := m.Regions()
	requireOccupancy(t, views, "dialogue", "c1")
	requireOccupancy(t, views, "note", "c2")
}

func TestSubmitRegionFullWhenNoRowFree(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 1, 8)
	mustRegion(t, m, "note", 1, 8)

	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "a", Need: 2, Arrival: 1})
	mustSubmit(t, m, impl.Cue{ID: "c2", RegionID: "dialogue", Text: "b", Need: 2, Arrival: 2})
	if err := m.Submit(impl.Cue{ID: "c3", RegionID: "dialogue", Text: "c", Need: 2, Arrival: 3}); !errors.Is(err, impl.ErrRegionFull) {
		t.Fatalf("Submit with every region full error = %v, want ErrRegionFull", err)
	}
	if _, err := m.Plan("c3"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Plan on a rejected cue error = %v, want ErrCueNotFound", err)
	}
	views := m.Regions()
	requireOccupancy(t, views, "dialogue", "c1")
	requireOccupancy(t, views, "note", "c2")
}

func TestPlanRecordsWindowShownAndDebt(t *testing.T) {
	m := newMigrator(t, 2, 12)
	mustRegion(t, m, "dialogue", 1, 12)
	mustRegion(t, m, "note", 1, 12)

	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "hi", Need: 5, Shown: 1, Arrival: 4})
	plan := mustPlan(t, m, "c1")
	if plan.PlanID == "" {
		t.Fatal("Plan returned an empty plan identifier")
	}
	if plan.From != "dialogue" || plan.To != "note" {
		t.Fatalf("plan route = %s -> %s, want dialogue -> note", plan.From, plan.To)
	}
	if plan.Window != 8 {
		t.Fatalf("plan window = %d, want 8 frames left on frame 4 of a 12 frame layout", plan.Window)
	}
	if plan.Shown != 1 || plan.Debt != 4 || plan.Need != 4 {
		t.Fatalf("plan shown/debt/need = %d/%d/%d, want 1/4/4", plan.Shown, plan.Debt, plan.Need)
	}
	if plan.Frame != 4 || plan.Generation != 1 {
		t.Fatalf("plan frame/generation = %d/%d, want 4/1", plan.Frame, plan.Generation)
	}
	views := m.Regions()
	requireOccupancy(t, views, "dialogue", "c1")
	requireOccupancy(t, views, "note")
}

func TestPlanWithoutCandidateRegionDenied(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 1, 12)
	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "a", Need: 2, Arrival: 1})

	if _, err := m.Plan("c1"); !errors.Is(err, impl.ErrMigrationDenied) {
		t.Fatalf("Plan with no other region error = %v, want ErrMigrationDenied", err)
	}

	mustRegion(t, m, "note", 1, 12)
	mustSubmit(t, m, impl.Cue{ID: "c2", RegionID: "note", Text: "b", Need: 2, Arrival: 2})
	if _, err := m.Plan("c1"); !errors.Is(err, impl.ErrMigrationDenied) {
		t.Fatalf("Plan with the only other region full error = %v, want ErrMigrationDenied", err)
	}
}

func TestPlanTargetWindowTooShort(t *testing.T) {
	m := newMigrator(t, 2, 5)
	mustRegion(t, m, "dialogue", 1, 12)
	mustRegion(t, m, "note", 1, 12)

	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "a", Need: 6, Arrival: 3})
	if _, err := m.Plan("c1"); !errors.Is(err, impl.ErrWindowTooShort) {
		t.Fatalf("Plan into a closed window error = %v, want ErrWindowTooShort", err)
	}
	if _, err := m.Plan("c1"); !errors.Is(err, impl.ErrWindowTooShort) {
		t.Fatalf("repeated Plan after a closed window error = %v, want ErrWindowTooShort", err)
	}
	views := m.Regions()
	requireOccupancy(t, views, "dialogue", "c1")
	requireOccupancy(t, views, "note")
}

func TestPlanIsIdempotentWhilePending(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 1, 12)
	mustRegion(t, m, "note", 1, 12)
	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "a", Need: 4, Arrival: 1})

	first := mustPlan(t, m, "c1")
	second := mustPlan(t, m, "c1")
	if first.PlanID != second.PlanID {
		t.Fatalf("repeated Plan returned %q and %q, want the pending plan", first.PlanID, second.PlanID)
	}
	if first.Window != second.Window || first.Debt != second.Debt {
		t.Fatalf("repeated Plan changed the plan: %+v then %+v", first, second)
	}
	if err := m.Abort(first.PlanID); err != nil {
		t.Fatalf("Abort(%q) failed: %v", first.PlanID, err)
	}
	third := mustPlan(t, m, "c1")
	if third.Debt != 4 || third.From != "dialogue" || third.To != "note" {
		t.Fatalf("plan after Abort = %+v, want a fresh dialogue -> note plan with debt 4", third)
	}
}

func TestCommitMovesCueAtomically(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 1, 12)
	mustRegion(t, m, "note", 1, 12)
	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "hi", Need: 5, Shown: 2, Arrival: 3})

	plan := mustPlan(t, m, "c1")
	if plan.Shown != 2 || plan.Debt != 3 {
		t.Fatalf("plan shown/debt = %d/%d, want 2/3", plan.Shown, plan.Debt)
	}
	before := m.Regions()
	requireOccupancy(t, before, "dialogue", "c1")
	requireOccupancy(t, before, "note")

	type observation struct {
		region string
		copies int
	}
	const readers = 8
	const loops = 100
	start := make(chan struct{})
	results := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				copies := 0
				region := ""
				for _, view := range m.Regions() {
					for _, id := range view.Occupied {
						if id == "c1" {
							copies++
							region = view.ID
						}
					}
				}
				results <- observation{region: region, copies: copies}
			}
		}()
	}
	close(start)
	commitErr := m.Commit(plan.PlanID)
	wg.Wait()
	close(results)
	if commitErr != nil {
		t.Fatalf("Commit(%q) failed: %v", plan.PlanID, commitErr)
	}
	for obs := range results {
		if obs.copies != 1 {
			t.Fatalf("a concurrent reader saw the cue in %d regions at once", obs.copies)
		}
		if obs.region != "dialogue" && obs.region != "note" {
			t.Fatalf("a concurrent reader saw the cue in region %q", obs.region)
		}
	}

	after := m.Regions()
	requireOccupancy(t, after, "dialogue")
	requireOccupancy(t, after, "note", "c1")
	next := mustPlan(t, m, "c1")
	if next.From != "note" || next.To != "dialogue" {
		t.Fatalf("plan after the move = %s -> %s, want note -> dialogue", next.From, next.To)
	}
	if next.Shown != 2 || next.Debt != 3 || next.Need != 3 {
		t.Fatalf("plan after the move shown/debt/need = %d/%d/%d, want 2/3/3", next.Shown, next.Debt, next.Need)
	}
}

func TestOccupyAndReleaseKeepOneRegionPerCue(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 2, 12)
	mustRegion(t, m, "note", 1, 12)
	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "a", Need: 2, Arrival: 1})
	mustSubmit(t, m, impl.Cue{ID: "c2", RegionID: "note", Text: "b", Need: 2, Arrival: 2})

	if err := m.Occupy("dialogue", "c1"); !errors.Is(err, impl.ErrDoubleOccupy) {
		t.Fatalf("Occupy of the current region error = %v, want ErrDoubleOccupy", err)
	}
	if err := m.Occupy("note", "c1"); !errors.Is(err, impl.ErrDoubleOccupy) {
		t.Fatalf("Occupy into a second region error = %v, want ErrDoubleOccupy", err)
	}
	if err := m.Release("note", "c1"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("Release from a region that does not hold the cue error = %v, want ErrCueNotFound", err)
	}
	if err := m.Release("dialogue", "c1"); err != nil {
		t.Fatalf("Release(dialogue, c1) failed: %v", err)
	}
	views := m.Regions()
	requireOccupancy(t, views, "dialogue")
	requireOccupancy(t, views, "note", "c2")

	if err := m.Release("dialogue", "c1"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("repeated Release error = %v, want ErrCueNotFound", err)
	}
	if err := m.Occupy("dialogue", "c1"); err != nil {
		t.Fatalf("Occupy after Release failed: %v", err)
	}
	requireOccupancy(t, m.Regions(), "dialogue", "c1")
}

func TestCommitRechecksTargetWindow(t *testing.T) {
	m := newMigrator(t, 2, 6)
	mustRegion(t, m, "dialogue", 1, 12)
	mustRegion(t, m, "note", 2, 12)
	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "a", Need: 4, Arrival: 2})
	plan := mustPlan(t, m, "c1")

	mustSubmit(t, m, impl.Cue{ID: "c2", RegionID: "note", Text: "b", Need: 2, Arrival: 4})
	if err := m.Commit(plan.PlanID); !errors.Is(err, impl.ErrWindowTooShort) {
		t.Fatalf("Commit after the target window closed error = %v, want ErrWindowTooShort", err)
	}
	views := m.Regions()
	requireOccupancy(t, views, "dialogue", "c1")
	requireOccupancy(t, views, "note", "c2")
}

func TestAbortUnmigratesAndPlanIsSingleUse(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 1, 12)
	mustRegion(t, m, "note", 1, 12)
	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "a", Need: 3, Arrival: 1})

	first := mustPlan(t, m, "c1")
	if err := m.Abort(first.PlanID); err != nil {
		t.Fatalf("Abort(%q) failed: %v", first.PlanID, err)
	}
	views := m.Regions()
	requireOccupancy(t, views, "dialogue", "c1")
	requireOccupancy(t, views, "note")

	if err := m.Abort(first.PlanID); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("repeated Abort error = %v, want ErrPlanNotFound", err)
	}
	views = m.Regions()
	requireOccupancy(t, views, "dialogue", "c1")
	requireOccupancy(t, views, "note")

	second := mustPlan(t, m, "c1")
	if err := m.Commit(second.PlanID); err != nil {
		t.Fatalf("Commit(%q) failed: %v", second.PlanID, err)
	}
	views = m.Regions()
	requireOccupancy(t, views, "dialogue")
	requireOccupancy(t, views, "note", "c1")

	if err := m.Commit(second.PlanID); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("second Commit of the same plan error = %v, want ErrPlanNotFound", err)
	}
	if err := m.Abort(second.PlanID); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("Abort of a committed plan error = %v, want ErrPlanNotFound", err)
	}
	views = m.Regions()
	requireOccupancy(t, views, "dialogue")
	requireOccupancy(t, views, "note", "c1")
}

func TestInvalidateLayoutVoidsPendingPlans(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 1, 12)
	mustRegion(t, m, "note", 2, 12)

	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "a", Need: 4, Arrival: 2})
	first := mustPlan(t, m, "c1")
	if err := m.Commit(first.PlanID); err != nil {
		t.Fatalf("Commit(%q) failed: %v", first.PlanID, err)
	}

	mustSubmit(t, m, impl.Cue{ID: "c2", RegionID: "dialogue", Text: "b", Need: 4, Arrival: 4})
	second := mustPlan(t, m, "c2")

	mustSubmit(t, m, impl.Cue{ID: "c3", RegionID: "dialogue", Text: "c", Need: 2, Arrival: 11})
	if err := m.InvalidateLayout(); err != nil {
		t.Fatalf("InvalidateLayout failed: %v", err)
	}
	if err := m.Commit(second.PlanID); !errors.Is(err, impl.ErrPlanNotFound) {
		t.Fatalf("Commit of a plan made before the layout revision error = %v, want ErrPlanNotFound", err)
	}

	views := m.Regions()
	requireOccupancy(t, views, "dialogue", "c2")
	requireOccupancy(t, views, "note", "c1", "c3")
}

func TestSnapshotRestoreKeepsOccupancyAndPlans(t *testing.T) {
	m := newMigrator(t, 2, 8)
	mustRegion(t, m, "dialogue", 2, 12)
	mustRegion(t, m, "note", 1, 12)
	mustSubmit(t, m, impl.Cue{ID: "c1", RegionID: "dialogue", Text: "ab", Need: 6, Shown: 2, Arrival: 3})
	mustSubmit(t, m, impl.Cue{ID: "c2", RegionID: "dialogue", Text: "cd", Need: 2, Arrival: 4})
	plan := mustPlan(t, m, "c1")

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := m.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	views := m.Regions()
	requireOccupancy(t, views, "dialogue", "c1", "c2")
	requireOccupancy(t, views, "note")

	restored := newMigrator(t, 2, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredViews := restored.Regions()
	if len(restoredViews) != len(views) {
		t.Fatalf("restored %d regions, want %d", len(restoredViews), len(views))
	}
	for i := range views {
		before, after := views[i], restoredViews[i]
		if before.ID != after.ID || before.Rows != after.Rows || before.Cols != after.Cols {
			t.Fatalf("restored region %d = %+v, want %+v", i, after, before)
		}
		if before.Free != after.Free || before.Window != after.Window {
			t.Fatalf("restored region %q free/window = %d/%d, want %d/%d", before.ID, after.Free, after.Window, before.Free, before.Window)
		}
		if len(before.Occupied) != len(after.Occupied) {
			t.Fatalf("restored region %q occupied = %v, want %v", before.ID, after.Occupied, before.Occupied)
		}
		for j := range before.Occupied {
			if before.Occupied[j] != after.Occupied[j] {
				t.Fatalf("restored region %q occupied = %v, want %v in placement order", before.ID, after.Occupied, before.Occupied)
			}
		}
	}

	restoredPlan, err := restored.Plan("c1")
	if err != nil {
		t.Fatalf("Plan on the restored cue failed: %v", err)
	}
	if restoredPlan.PlanID != plan.PlanID || restoredPlan.Shown != 2 || restoredPlan.Debt != 4 {
		t.Fatalf("restored plan = %+v, want plan %q with shown 2 and debt 4", restoredPlan, plan.PlanID)
	}
	if err := restored.Commit(restoredPlan.PlanID); err != nil {
		t.Fatalf("Commit on the restored plan failed: %v", err)
	}
	afterCommit := restored.Regions()
	requireOccupancy(t, afterCommit, "dialogue", "c2")
	requireOccupancy(t, afterCommit, "note", "c1")
}
