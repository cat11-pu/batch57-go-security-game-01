package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-01"
)

func newPlanner(t *testing.T) *impl.FuelRangePlanner {
	t.Helper()
	p := impl.NewFuelRangePlanner()
	if p == nil {
		t.Fatal("NewFuelRangePlanner returned nil")
	}
	return p
}

func mustRegister(t *testing.T, p *impl.FuelRangePlanner, rigID string, curbMass, tankFuel int) impl.RigView {
	t.Helper()
	view, err := p.RegisterRig(rigID, curbMass, tankFuel)
	if err != nil {
		t.Fatalf("RegisterRig(%q, %d, %d) failed: %v", rigID, curbMass, tankFuel, err)
	}
	return view
}

func mustAttach(t *testing.T, p *impl.FuelRangePlanner, rigID, trailerID string, mass int) {
	t.Helper()
	if err := p.AttachTrailer(rigID, trailerID, mass); err != nil {
		t.Fatalf("AttachTrailer(%q, %q, %d) failed: %v", rigID, trailerID, mass, err)
	}
}

func mustLock(t *testing.T, p *impl.FuelRangePlanner, rigID, trailerID string) {
	t.Helper()
	if err := p.LockBrakeLine(rigID, trailerID); err != nil {
		t.Fatalf("LockBrakeLine(%q, %q) failed: %v", rigID, trailerID, err)
	}
}

func mustPlan(t *testing.T, p *impl.FuelRangePlanner, rigID, legID string, distance, grade, load int) impl.LegPlan {
	t.Helper()
	plan, err := p.PlanLeg(rigID, legID, distance, grade, load)
	if err != nil {
		t.Fatalf("PlanLeg(%q, %q, %d, %d, %d) failed: %v", rigID, legID, distance, grade, load, err)
	}
	return plan
}

func TestRegisterRigRejectsInvalidInput(t *testing.T) {
	p := newPlanner(t)
	if _, err := p.RegisterRig("", 1000, 200); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("empty rig id error = %v, want ErrInvalidRig", err)
	}
	if _, err := p.RegisterRig("r1", 0, 200); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("zero curb mass error = %v, want ErrInvalidRig", err)
	}
	if _, err := p.RegisterRig("r1", 1000, 0); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("zero tank fuel error = %v, want ErrInvalidRig", err)
	}
	mustRegister(t, p, "r1", 1000, 200)
	if _, err := p.RegisterRig("r1", 1500, 300); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("duplicate registration error = %v, want ErrInvalidRig", err)
	}
	if err := p.AttachTrailer("ghost", "t1", 800); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("unknown rig attach error = %v, want ErrInvalidRig", err)
	}
}

func TestRegisterRigReturnsInitialView(t *testing.T) {
	p := newPlanner(t)
	view := mustRegister(t, p, "r1", 3000, 500)
	if view.RigID != "r1" {
		t.Fatalf("view rig id = %q, want r1", view.RigID)
	}
	if view.CurbMass != 3000 {
		t.Fatalf("view curb mass = %d, want 3000", view.CurbMass)
	}
	if view.TotalMass != 3000 {
		t.Fatalf("view total mass = %d, want 3000 without trailers", view.TotalMass)
	}
	if view.Fuel != 500 {
		t.Fatalf("view fuel = %d, want 500", view.Fuel)
	}
	if view.Reserve != impl.ReserveLine {
		t.Fatalf("view reserve = %d, want %d", view.Reserve, impl.ReserveLine)
	}
	if view.Trailers != 0 {
		t.Fatalf("view trailers = %d, want 0", view.Trailers)
	}
	if view.Limped || view.Stranded {
		t.Fatalf("fresh rig limped=%v stranded=%v, want false/false", view.Limped, view.Stranded)
	}
	stats := p.Stats()
	if stats.Rigs != 1 || stats.FuelTotal != 500 {
		t.Fatalf("stats = %+v, want one rig holding 500 fuel", stats)
	}
}

func TestAttachTrailerAddsMassAndRejectsDuplicate(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 500)
	mustRegister(t, p, "r2", 2000, 400)
	mustAttach(t, p, "r1", "t1", 800)
	mustLock(t, p, "r1", "t1")
	plan := mustPlan(t, p, "r1", "leg1", 100, 0, 0)
	if plan.TotalMass != 3800 {
		t.Fatalf("planned total mass = %d, want 3800 with one 800 trailer", plan.TotalMass)
	}
	if err := p.AttachTrailer("r1", "t1", 800); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("double attach on one rig error = %v, want ErrInvalidRig", err)
	}
	if err := p.AttachTrailer("r2", "t1", 800); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("trailer attached by two rigs error = %v, want ErrInvalidRig", err)
	}
	if stats := p.Stats(); stats.Trailers != 1 {
		t.Fatalf("stats trailers = %d, want 1", stats.Trailers)
	}
}

func TestDetachTrailerRemovesMass(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 500)
	mustAttach(t, p, "r1", "t1", 800)
	mustAttach(t, p, "r1", "t2", 500)
	mustLock(t, p, "r1", "t1")
	mustLock(t, p, "r1", "t2")
	heavy := mustPlan(t, p, "r1", "leg1", 100, 0, 0)
	if heavy.TotalMass != 4300 {
		t.Fatalf("total mass = %d, want 4300 with both trailers", heavy.TotalMass)
	}
	if err := p.DetachTrailer("r1", "t2"); err != nil {
		t.Fatalf("DetachTrailer failed: %v", err)
	}
	light := mustPlan(t, p, "r1", "leg2", 100, 0, 0)
	if light.TotalMass != 3800 {
		t.Fatalf("total mass after detach = %d, want 3800", light.TotalMass)
	}
	if light.Fuel >= heavy.Fuel {
		t.Fatalf("lighter rig fuel = %d, want below the heavier budget %d", light.Fuel, heavy.Fuel)
	}
	if err := p.DetachTrailer("r1", "nope"); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("unknown trailer detach error = %v, want ErrInvalidRig", err)
	}
	if stats := p.Stats(); stats.Trailers != 1 {
		t.Fatalf("stats trailers = %d, want 1 after detach", stats.Trailers)
	}
}

func TestPlanLegWithUnlockedBrakeFails(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 500)
	mustAttach(t, p, "r1", "t1", 800)
	if _, err := p.PlanLeg("r1", "leg1", 100, 0, 0); !errors.Is(err, impl.ErrBrakeUnlocked) {
		t.Fatalf("plan with unlocked brake error = %v, want ErrBrakeUnlocked", err)
	}
	mustLock(t, p, "r1", "t1")
	if _, err := p.PlanLeg("r1", "leg1", 100, 0, 0); err != nil {
		t.Fatalf("plan after brake lock failed: %v", err)
	}
	if _, err := p.PlanLeg("ghost", "leg1", 100, 0, 0); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("plan for unknown rig error = %v, want ErrInvalidRig", err)
	}
}

func TestLockBrakeLineRequiresKnownCoupler(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 500)
	if err := p.LockBrakeLine("r1", "ghost"); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("lock unknown trailer error = %v, want ErrInvalidRig", err)
	}
	if err := p.LockBrakeLine("ghost", "t1"); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("lock on unknown rig error = %v, want ErrInvalidRig", err)
	}
	mustAttach(t, p, "r1", "t1", 800)
	mustLock(t, p, "r1", "t1")
	plan := mustPlan(t, p, "r1", "leg1", 200, 0, 0)
	if plan.Fuel <= 0 {
		t.Fatalf("planned fuel = %d, want a positive budget", plan.Fuel)
	}
}

func TestPlanLegCostGrowsWithMassAndGrade(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "light", 1000, 900)
	mustAttach(t, p, "light", "t1", 800)
	mustLock(t, p, "light", "t1")
	mustRegister(t, p, "heavy", 7000, 900)

	light := mustPlan(t, p, "light", "leg1", 500, 0, 0)
	heavy := mustPlan(t, p, "heavy", "leg1", 500, 0, 0)
	if heavy.Fuel <= light.Fuel {
		t.Fatalf("heavy fuel = %d, want above the light budget %d", heavy.Fuel, light.Fuel)
	}
	steep := mustPlan(t, p, "light", "leg2", 500, 4, 0)
	if steep.Fuel <= light.Fuel {
		t.Fatalf("steep fuel = %d, want above the flat budget %d", steep.Fuel, light.Fuel)
	}
	long := mustPlan(t, p, "light", "leg3", 1000, 0, 0)
	if long.Fuel <= light.Fuel {
		t.Fatalf("long leg fuel = %d, want above the short budget %d", long.Fuel, light.Fuel)
	}
	loaded := mustPlan(t, p, "light", "leg4", 500, 0, 2500)
	if loaded.TotalMass != 4300 {
		t.Fatalf("loaded total mass = %d, want 4300", loaded.TotalMass)
	}
	if loaded.Fuel <= light.Fuel {
		t.Fatalf("loaded fuel = %d, want above the unloaded budget %d", loaded.Fuel, light.Fuel)
	}
}

func TestPlanLegFixedAfterTrailerChange(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 500)
	mustAttach(t, p, "r1", "t1", 800)
	mustLock(t, p, "r1", "t1")
	plan1 := mustPlan(t, p, "r1", "leg1", 400, 2, 0)

	mustAttach(t, p, "r1", "t2", 1500)
	mustLock(t, p, "r1", "t2")
	commit, err := p.CommitLeg("r1", "leg1", 1)
	if err != nil {
		t.Fatalf("CommitLeg failed: %v", err)
	}
	if commit.FuelSpent != plan1.Fuel {
		t.Fatalf("settled fuel = %d, want the frozen budget %d", commit.FuelSpent, plan1.Fuel)
	}
	if commit.FuelLeft != 500-plan1.Fuel {
		t.Fatalf("fuel left = %d, want %d", commit.FuelLeft, 500-plan1.Fuel)
	}
	plan2 := mustPlan(t, p, "r1", "leg2", 400, 2, 0)
	if plan2.TotalMass != 5300 {
		t.Fatalf("second plan total mass = %d, want 5300", plan2.TotalMass)
	}
	if plan2.Fuel == plan1.Fuel {
		t.Fatalf("second plan fuel = %d, want a different budget after the mass changed", plan2.Fuel)
	}
}

func TestCommitLegDeductsFuelExactlyOnce(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 500)
	mustAttach(t, p, "r1", "t1", 800)
	mustLock(t, p, "r1", "t1")
	plan := mustPlan(t, p, "r1", "leg1", 300, 0, 0)
	commit, err := p.CommitLeg("r1", "leg1", 4)
	if err != nil {
		t.Fatalf("CommitLeg failed: %v", err)
	}
	if commit.FuelSpent != plan.Fuel {
		t.Fatalf("fuel spent = %d, want the planned budget %d", commit.FuelSpent, plan.Fuel)
	}
	if commit.FuelLeft != 500-plan.Fuel {
		t.Fatalf("fuel left = %d, want %d", commit.FuelLeft, 500-plan.Fuel)
	}
	if commit.Limped || commit.Stranded {
		t.Fatalf("healthy settlement limped=%v stranded=%v, want false/false", commit.Limped, commit.Stranded)
	}
	stats := p.Stats()
	if stats.Legs != 1 || stats.FuelTotal != 500-plan.Fuel {
		t.Fatalf("stats = %+v, want one settled leg and %d fuel", stats, 500-plan.Fuel)
	}
}

func TestCommitLegRejectsInsufficientFuel(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 1)
	mustAttach(t, p, "r1", "t1", 800)
	mustLock(t, p, "r1", "t1")
	mustPlan(t, p, "r1", "leg1", 300, 0, 0)
	if _, err := p.CommitLeg("r1", "leg1", 1); !errors.Is(err, impl.ErrInsufficientFuel) {
		t.Fatalf("short fuel commit error = %v, want ErrInsufficientFuel", err)
	}
	stats := p.Stats()
	if stats.FuelTotal != 1 || stats.Legs != 0 {
		t.Fatalf("stats = %+v, want untouched fuel and no settled leg", stats)
	}
	if _, err := p.CommitLeg("r1", "ghost", 1); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("unknown leg commit error = %v, want ErrInvalidRig", err)
	}
}

func TestLimpEntryOnLowFuelAndRefuelExit(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 1)
	mustAttach(t, p, "r1", "t1", 800)
	mustLock(t, p, "r1", "t1")
	plan := mustPlan(t, p, "r1", "leg1", 2000, 5, 0)
	if plan.Fuel <= impl.ReserveLine {
		t.Fatalf("planned fuel = %d, want above the reserve line %d", plan.Fuel, impl.ReserveLine)
	}
	view, err := p.Refuel("r1", plan.Fuel)
	if err != nil {
		t.Fatalf("Refuel failed: %v", err)
	}
	if view.Fuel != plan.Fuel+1 {
		t.Fatalf("fuel after refuel = %d, want %d", view.Fuel, plan.Fuel+1)
	}
	if view.Limped {
		t.Fatalf("rig limped before the fuel dropped below the reserve line")
	}
	commit, err := p.CommitLeg("r1", "leg1", 2)
	if err != nil {
		t.Fatalf("CommitLeg failed: %v", err)
	}
	if !commit.Limped {
		t.Fatalf("settlement left %d fuel, want a limp below the reserve line", commit.FuelLeft)
	}
	if commit.FuelLeft != 1 {
		t.Fatalf("fuel left = %d, want 1", commit.FuelLeft)
	}
	if err := p.AttachTrailer("r1", "t2", 500); !errors.Is(err, impl.ErrLimpActive) {
		t.Fatalf("attach while limp error = %v, want ErrLimpActive", err)
	}
	if err := p.DetachTrailer("r1", "t1"); !errors.Is(err, impl.ErrLimpActive) {
		t.Fatalf("detach while limp error = %v, want ErrLimpActive", err)
	}
	view, err = p.Refuel("r1", 200)
	if err != nil {
		t.Fatalf("Refuel failed: %v", err)
	}
	if view.Fuel != 201 {
		t.Fatalf("fuel after second refuel = %d, want 201", view.Fuel)
	}
	if view.Limped {
		t.Fatalf("rig still limped after refueling above the reserve line")
	}
}

func TestLimpPlanAppliesFactorAndSpeedCap(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 1000)
	mustAttach(t, p, "r1", "t1", 800)
	mustLock(t, p, "r1", "t1")
	normal := mustPlan(t, p, "r1", "leg1", 500, 0, 0)
	if normal.SpeedCap != impl.SpeedCapNormal {
		t.Fatalf("normal speed cap = %d, want %d", normal.SpeedCap, impl.SpeedCapNormal)
	}
	if err := p.EnterLimp("r1"); err != nil {
		t.Fatalf("EnterLimp failed: %v", err)
	}
	limp := mustPlan(t, p, "r1", "leg2", 500, 0, 0)
	if limp.Fuel <= normal.Fuel {
		t.Fatalf("limp budget = %d, want above the normal budget %d", limp.Fuel, normal.Fuel)
	}
	if limp.SpeedCap != impl.SpeedCapLimp {
		t.Fatalf("limp speed cap = %d, want %d", limp.SpeedCap, impl.SpeedCapLimp)
	}
	if !limp.Limp {
		t.Fatalf("limp plan not marked as limping")
	}
	commit, err := p.CommitLeg("r1", "leg2", 3)
	if err != nil {
		t.Fatalf("CommitLeg while limp failed: %v", err)
	}
	if commit.FuelLeft != 1000-limp.Fuel {
		t.Fatalf("fuel left = %d, want %d", commit.FuelLeft, 1000-limp.Fuel)
	}
	if err := p.EnterLimp("ghost"); !errors.Is(err, impl.ErrInvalidRig) {
		t.Fatalf("enter limp on unknown rig error = %v, want ErrInvalidRig", err)
	}
}

func TestStrandedRigRejectsCommitUntilRefuel(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 1)
	mustAttach(t, p, "r1", "t1", 800)
	mustLock(t, p, "r1", "t1")
	plan1 := mustPlan(t, p, "r1", "leg1", 100, 0, 0)
	mustPlan(t, p, "r1", "leg2", 100, 0, 0)
	if _, err := p.Refuel("r1", plan1.Fuel-1); err != nil {
		t.Fatalf("Refuel failed: %v", err)
	}
	commit, err := p.CommitLeg("r1", "leg1", 1)
	if err != nil {
		t.Fatalf("CommitLeg failed: %v", err)
	}
	if commit.FuelLeft != 0 || !commit.Stranded {
		t.Fatalf("settlement fuel left=%d stranded=%v, want 0/true", commit.FuelLeft, commit.Stranded)
	}
	if _, err := p.CommitLeg("r1", "leg2", 2); !errors.Is(err, impl.ErrLimpActive) {
		t.Fatalf("commit while stranded error = %v, want ErrLimpActive", err)
	}
	view, err := p.Refuel("r1", plan1.Fuel+12)
	if err != nil {
		t.Fatalf("Refuel failed: %v", err)
	}
	if view.Stranded {
		t.Fatalf("rig still stranded after refuel")
	}
	if _, err := p.CommitLeg("r1", "leg2", 3); err != nil {
		t.Fatalf("commit after refuel failed: %v", err)
	}
}

func TestSnapshotRestorePreservesCouplingAndLimp(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 150)
	mustAttach(t, p, "r1", "t1", 800)
	mustLock(t, p, "r1", "t1")
	mustPlan(t, p, "r1", "leg1", 1000, 5, 0)
	if _, err := p.CommitLeg("r1", "leg1", 9); err != nil {
		t.Fatalf("CommitLeg failed: %v", err)
	}
	mustRegister(t, p, "r2", 2000, 400)
	before := p.Stats()
	snapshot, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPlanner(t)
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("stats after restore = %+v, want %+v", after, before)
	}
	if err := restored.AttachTrailer("r1", "t9", 600); !errors.Is(err, impl.ErrLimpActive) {
		t.Fatalf("attach on restored limp rig error = %v, want ErrLimpActive", err)
	}
	if err := restored.DetachTrailer("r1", "t1"); !errors.Is(err, impl.ErrLimpActive) {
		t.Fatalf("detach on restored limp rig error = %v, want ErrLimpActive", err)
	}
	view, err := restored.Refuel("r1", 200)
	if err != nil {
		t.Fatalf("Refuel after restore failed: %v", err)
	}
	if view.Fuel != 246 || view.Limped {
		t.Fatalf("restored fuel=%d limped=%v, want 246/false", view.Fuel, view.Limped)
	}
	current := restored.Stats()
	if err := restored.Restore([]byte("not a snapshot")); err == nil {
		t.Fatal("broken snapshot was accepted")
	}
	if kept := restored.Stats(); kept != current {
		t.Fatalf("stats after broken snapshot = %+v, want the untouched %+v", kept, current)
	}
}

func TestConcurrentAttachSameTrailerOnlyOneWins(t *testing.T) {
	p := newPlanner(t)
	mustRegister(t, p, "r1", 3000, 500)
	mustRegister(t, p, "r2", 2000, 500)
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, 2)
	rigIDs := []string{"r1", "r2"}
	for i := range rigIDs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			errs[idx] = p.AttachTrailer(rigIDs[idx], "t1", 800)
		}(i)
	}
	close(start)
	wg.Wait()
	successes := 0
	for _, err := range errs {
		if err == nil {
			successes++
			continue
		}
		if !errors.Is(err, impl.ErrInvalidRig) {
			t.Fatalf("concurrent attach error = %v, want nil or ErrInvalidRig", err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent attach successes = %d, want exactly 1", successes)
	}
	if stats := p.Stats(); stats.Trailers != 1 {
		t.Fatalf("stats trailers = %d, want 1", stats.Trailers)
	}
}
