package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-16"
)

func newScheduler(t *testing.T, maxEnergy, decay int) *impl.SeedEnergyScheduler {
	t.Helper()
	s := impl.NewSeedEnergyScheduler(impl.Config{MaxEnergy: maxEnergy, Decay: decay})
	if s == nil {
		t.Fatalf("NewSeedEnergyScheduler(%d, %d) returned nil", maxEnergy, decay)
	}
	return s
}

func addSeed(t *testing.T, s *impl.SeedEnergyScheduler, id, inputHash string) {
	t.Helper()
	if err := s.AddSeed(id, inputHash); err != nil {
		t.Fatalf("AddSeed(%q, %q) failed: %v", id, inputHash, err)
	}
}

func settle(t *testing.T, s *impl.SeedEnergyScheduler, runID, seedID string, newEdges int) int {
	t.Helper()
	energy, err := s.RecordRun(runID, seedID, newEdges)
	if err != nil {
		t.Fatalf("RecordRun(%q, %q, %d) failed: %v", runID, seedID, newEdges, err)
	}
	return energy
}

func pick(t *testing.T, s *impl.SeedEnergyScheduler) string {
	t.Helper()
	id, err := s.Pick()
	if err != nil {
		t.Fatalf("Pick() failed: %v", err)
	}
	return id
}

func sameIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func containsID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

func TestAddSeedActivatesAndEnumeratesInJoinOrder(t *testing.T) {
	s := newScheduler(t, 10, 2)
	addSeed(t, s, "seed-b", "hash-b")
	addSeed(t, s, "seed-a", "hash-a")

	views := s.Seeds()
	if len(views) != 2 {
		t.Fatalf("Seeds() = %d entries, want 2", len(views))
	}
	if views[0].ID != "seed-b" || views[0].JoinSeq != 1 {
		t.Fatalf("first seed = %+v, want seed-b at join sequence 1", views[0])
	}
	if views[1].ID != "seed-a" || views[1].JoinSeq != 2 {
		t.Fatalf("second seed = %+v, want seed-a at join sequence 2", views[1])
	}
	for _, v := range views {
		if v.Energy != 10 {
			t.Fatalf("seed %s starts with energy %d, want the limit 10", v.ID, v.Energy)
		}
		if v.State != impl.SeedStateActive {
			t.Fatalf("seed %s starts in state %q, want %q", v.ID, v.State, impl.SeedStateActive)
		}
		if v.Runs != 0 || v.Covered != 0 {
			t.Fatalf("seed %s starts with runs=%d covered=%d, want zero", v.ID, v.Runs, v.Covered)
		}
	}

	if energy, ok := s.Energy("seed-a"); !ok || energy != 10 {
		t.Fatalf("Energy(seed-a) = %d/%v, want 10/true", energy, ok)
	}
	if energy, ok := s.Energy("missing"); ok || energy != 0 {
		t.Fatalf("Energy(missing) = %d/%v, want 0/false", energy, ok)
	}

	active := s.Active()
	if len(active) != 2 || !containsID(active, "seed-a") || !containsID(active, "seed-b") {
		t.Fatalf("Active() = %v, want seed-a and seed-b", active)
	}
	stats := s.Stats()
	if stats.Seeds != 2 || stats.Active != 2 || stats.Retired != 0 {
		t.Fatalf("Stats() = %+v, want two active seeds", stats)
	}
}

func TestAddSeedRejectsBlankIdentity(t *testing.T) {
	s := newScheduler(t, 10, 2)
	if err := s.AddSeed("", "hash-a"); !errors.Is(err, impl.ErrInvalidSeed) {
		t.Fatalf("AddSeed with a blank identifier error = %v, want ErrInvalidSeed", err)
	}
	if err := s.AddSeed("seed-a", ""); !errors.Is(err, impl.ErrInvalidSeed) {
		t.Fatalf("AddSeed with a blank input hash error = %v, want ErrInvalidSeed", err)
	}
	if err := s.AddSeed("", ""); !errors.Is(err, impl.ErrInvalidSeed) {
		t.Fatalf("AddSeed with both fields blank error = %v, want ErrInvalidSeed", err)
	}
	if views := s.Seeds(); len(views) != 0 {
		t.Fatalf("Seeds() = %d entries after rejected adds, want 0", len(views))
	}
	if stats := s.Stats(); stats.Seeds != 0 || stats.Active != 0 {
		t.Fatalf("Stats() = %+v after rejected adds, want no seeds", stats)
	}
}

func TestAddSeedRejectsDuplicateIdentifier(t *testing.T) {
	s := newScheduler(t, 10, 2)
	addSeed(t, s, "seed-a", "hash-a")
	settle(t, s, "run-1", "seed-a", 0)

	if err := s.AddSeed("seed-a", "hash-b"); !errors.Is(err, impl.ErrDuplicateSeed) {
		t.Fatalf("AddSeed with a repeated identifier error = %v, want ErrDuplicateSeed", err)
	}
	if energy, ok := s.Energy("seed-a"); !ok || energy != 8 {
		t.Fatalf("Energy(seed-a) = %d/%v after a rejected add, want the unchanged 8/true", energy, ok)
	}
	views := s.Seeds()
	if len(views) != 1 || views[0].InputHash != "hash-a" {
		t.Fatalf("Seeds() = %+v after a rejected add, want the original seed-a", views)
	}
	stats := s.Stats()
	if stats.Seeds != 1 || stats.Settlements != 1 {
		t.Fatalf("Stats() = %+v after a rejected add, want one seed and one settlement", stats)
	}
}

func TestValidationRejectsInvalidLimits(t *testing.T) {
	cases := []struct {
		cfg  impl.Config
		want error
	}{
		{impl.Config{MaxEnergy: 0, Decay: 1}, impl.ErrEnergyLimit},
		{impl.Config{MaxEnergy: -3, Decay: 1}, impl.ErrEnergyLimit},
		{impl.Config{MaxEnergy: 5, Decay: 0}, impl.ErrDecayRange},
		{impl.Config{MaxEnergy: 5, Decay: -1}, impl.ErrDecayRange},
		{impl.Config{MaxEnergy: 5, Decay: 6}, impl.ErrDecayRange},
	}
	for _, tc := range cases {
		s := impl.NewSeedEnergyScheduler(tc.cfg)
		if s == nil {
			t.Fatalf("NewSeedEnergyScheduler(%+v) returned nil", tc.cfg)
		}
		if err := s.Validate(); !errors.Is(err, tc.want) {
			t.Fatalf("Validate() with %+v error = %v, want %v", tc.cfg, err, tc.want)
		}
	}

	s := newScheduler(t, 10, 2)
	addSeed(t, s, "seed-a", "hash-a")
	settle(t, s, "run-1", "seed-a", 0)

	if err := s.SetLimits(0, 1); !errors.Is(err, impl.ErrEnergyLimit) {
		t.Fatalf("SetLimits(0, 1) error = %v, want ErrEnergyLimit", err)
	}
	if err := s.SetLimits(-2, 1); !errors.Is(err, impl.ErrEnergyLimit) {
		t.Fatalf("SetLimits(-2, 1) error = %v, want ErrEnergyLimit", err)
	}
	if err := s.SetLimits(10, 0); !errors.Is(err, impl.ErrDecayRange) {
		t.Fatalf("SetLimits(10, 0) error = %v, want ErrDecayRange", err)
	}
	if err := s.SetLimits(10, 11); !errors.Is(err, impl.ErrDecayRange) {
		t.Fatalf("SetLimits(10, 11) error = %v, want ErrDecayRange", err)
	}
	if energy, ok := s.Energy("seed-a"); !ok || energy != 8 {
		t.Fatalf("Energy(seed-a) = %d/%v after rejected limits, want the unchanged 8/true", energy, ok)
	}
	if got := settle(t, s, "run-2", "seed-a", 0); got != 6 {
		t.Fatalf("settlement after rejected limits returned %d, want 6 from the original decay step", got)
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate() on a valid scheduler returned %v", err)
	}
}

func TestSetLimitsClampsExistingEnergy(t *testing.T) {
	s := newScheduler(t, 10, 2)
	addSeed(t, s, "seed-a", "hash-a")
	addSeed(t, s, "seed-b", "hash-b")
	settle(t, s, "run-1", "seed-b", 0)

	if err := s.SetLimits(6, 2); err != nil {
		t.Fatalf("SetLimits(6, 2) failed: %v", err)
	}
	for _, id := range []string{"seed-a", "seed-b"} {
		if energy, ok := s.Energy(id); !ok || energy != 6 {
			t.Fatalf("Energy(%s) = %d/%v after lowering the limit to 6, want 6/true", id, energy, ok)
		}
	}

	if err := s.SetLimits(4, 4); err != nil {
		t.Fatalf("SetLimits(4, 4) with decay equal to the limit failed: %v", err)
	}
	for _, id := range []string{"seed-a", "seed-b"} {
		if energy, ok := s.Energy(id); !ok || energy != 4 {
			t.Fatalf("Energy(%s) = %d/%v after lowering the limit to 4, want 4/true", id, energy, ok)
		}
	}
	if err := s.SetLimits(4, 5); !errors.Is(err, impl.ErrDecayRange) {
		t.Fatalf("SetLimits(4, 5) error = %v, want ErrDecayRange", err)
	}
	if energy, _ := s.Energy("seed-a"); energy != 4 {
		t.Fatalf("Energy(seed-a) = %d after a rejected limit change, want the unchanged 4", energy)
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate() after clamped limits returned %v", err)
	}
	if stats := s.Stats(); stats.Active != 2 || stats.Retired != 0 {
		t.Fatalf("Stats() = %+v after clamped limits, want two active seeds", stats)
	}
}

func TestRecordRunAddsEnergyWithCap(t *testing.T) {
	s := newScheduler(t, 10, 2)
	addSeed(t, s, "seed-a", "hash-a")

	if got := settle(t, s, "run-1", "seed-a", 0); got != 8 {
		t.Fatalf("first settlement returned %d, want 8", got)
	}
	if got := settle(t, s, "run-2", "seed-a", 1); got != 9 {
		t.Fatalf("new coverage settlement returned %d, want 9", got)
	}
	if got := settle(t, s, "run-3", "seed-a", 5); got != 10 {
		t.Fatalf("capped settlement returned %d, want the limit 10", got)
	}

	views := s.Seeds()
	if len(views) != 1 {
		t.Fatalf("Seeds() = %d entries, want 1", len(views))
	}
	view := views[0]
	if view.Energy != 10 || view.State != impl.SeedStateActive {
		t.Fatalf("seed after three settlements = %+v, want energy 10 and active", view)
	}
	if view.Runs != 3 || view.Covered != 6 {
		t.Fatalf("seed counters runs=%d covered=%d, want 3 and 6", view.Runs, view.Covered)
	}
	stats := s.Stats()
	if stats.Settlements != 3 || stats.Coverage != 6 || stats.AuditRecords != 3 {
		t.Fatalf("Stats() = %+v, want three settlements, coverage 6 and three audit records", stats)
	}
}

func TestRecordRunDecayRetiresAtZero(t *testing.T) {
	s := newScheduler(t, 6, 4)
	addSeed(t, s, "seed-a", "hash-a")
	addSeed(t, s, "seed-b", "hash-b")

	if got := settle(t, s, "run-1", "seed-a", 0); got != 2 {
		t.Fatalf("first decay returned %d, want 2", got)
	}
	if got := settle(t, s, "run-2", "seed-a", 0); got != 0 {
		t.Fatalf("second decay returned %d, want 0 instead of a negative energy", got)
	}
	views := s.Seeds()
	if views[0].ID != "seed-a" || views[0].Energy != 0 || views[0].State != impl.SeedStateRetired {
		t.Fatalf("exhausted seed = %+v, want seed-a with energy 0 and retired", views[0])
	}
	if views[1].Energy != 6 || views[1].State != impl.SeedStateActive {
		t.Fatalf("untouched seed = %+v, want energy 6 and active", views[1])
	}

	active := s.Active()
	if len(active) != 1 || active[0] != "seed-b" {
		t.Fatalf("Active() = %v, want only seed-b", active)
	}
	for i := 0; i < 3; i++ {
		if id := pick(t, s); id != "seed-b" {
			t.Fatalf("Pick() = %q, want seed-b while seed-a is exhausted", id)
		}
	}
	if energy, ok := s.Energy("seed-a"); !ok || energy != 0 {
		t.Fatalf("Energy(seed-a) = %d/%v, want 0/true for an exhausted seed", energy, ok)
	}
	if energy, ok := s.Energy("seed-zzz"); ok || energy != 0 {
		t.Fatalf("Energy(seed-zzz) = %d/%v, want 0/false", energy, ok)
	}
	stats := s.Stats()
	if stats.Active != 1 || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want one active and one retired seed", stats)
	}
}

func TestRecordRunRejectsUnknownSeedAndNegativeEdges(t *testing.T) {
	s := newScheduler(t, 10, 2)
	addSeed(t, s, "seed-a", "hash-a")

	if _, err := s.RecordRun("run-1", "seed-missing", 0); !errors.Is(err, impl.ErrSeedNotFound) {
		t.Fatalf("settlement of an unknown seed error = %v, want ErrSeedNotFound", err)
	}
	if _, err := s.RecordRun("run-2", "seed-a", -1); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("settlement with a negative edge count error = %v, want ErrRunUnknown", err)
	}
	if energy, ok := s.Energy("seed-a"); !ok || energy != 10 {
		t.Fatalf("Energy(seed-a) = %d/%v after rejected settlements, want the unchanged 10/true", energy, ok)
	}
	view := s.Seeds()[0]
	if view.Runs != 0 || view.Covered != 0 || view.State != impl.SeedStateActive {
		t.Fatalf("seed after rejected settlements = %+v, want no runs and no coverage", view)
	}
	stats := s.Stats()
	if stats.Settlements != 0 || stats.Coverage != 0 || stats.AuditRecords != 0 {
		t.Fatalf("Stats() = %+v after rejected settlements, want zero counters", stats)
	}
}

func TestRecordRunIdempotentPerRunID(t *testing.T) {
	s := newScheduler(t, 20, 3)
	addSeed(t, s, "seed-a", "hash-a")

	if got := settle(t, s, "run-1", "seed-a", 0); got != 17 {
		t.Fatalf("first settlement returned %d, want 17", got)
	}
	if _, err := s.RecordRun("run-1", "seed-a", 0); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("repeated settlement error = %v, want ErrRunUnknown", err)
	}
	if _, err := s.RecordRun("run-1", "seed-a", 9); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("repeated settlement with new edges error = %v, want ErrRunUnknown", err)
	}
	if energy, ok := s.Energy("seed-a"); !ok || energy != 17 {
		t.Fatalf("Energy(seed-a) = %d/%v after repeated settlements, want the unchanged 17/true", energy, ok)
	}
	view := s.Seeds()[0]
	if view.Runs != 1 || view.Covered != 0 {
		t.Fatalf("seed after repeated settlements = %+v, want one run and no coverage", view)
	}
	stats := s.Stats()
	if stats.Settlements != 1 || stats.AuditRecords != 1 {
		t.Fatalf("Stats() = %+v after repeated settlements, want one settlement and one audit record", stats)
	}

	if got := settle(t, s, "run-2", "seed-a", 2); got != 19 {
		t.Fatalf("fresh settlement returned %d, want 19", got)
	}
}

func TestPickOrderByEnergyThenJoinSeq(t *testing.T) {
	s := newScheduler(t, 20, 1)
	addSeed(t, s, "seed-z", "hash-z")
	addSeed(t, s, "seed-a", "hash-a")
	addSeed(t, s, "seed-m", "hash-m")

	settle(t, s, "run-1", "seed-z", 0)
	settle(t, s, "run-2", "seed-z", 0)
	settle(t, s, "run-3", "seed-a", 0)
	settle(t, s, "run-4", "seed-a", 0)

	energies := map[string]int{}
	for _, v := range s.Seeds() {
		energies[v.ID] = v.Energy
	}
	if energies["seed-m"] != 20 || energies["seed-z"] != 18 || energies["seed-a"] != 18 {
		t.Fatalf("energies before picks = %v, want m=20 z=18 a=18", energies)
	}

	if got := pick(t, s); got != "seed-m" {
		t.Fatalf("Pick() #1 = %q, want seed-m with the highest energy", got)
	}
	if got := pick(t, s); got != "seed-m" {
		t.Fatalf("Pick() #2 = %q, want seed-m again because picking consumes nothing", got)
	}
	if energy, ok := s.Energy("seed-m"); !ok || energy != 20 {
		t.Fatalf("Energy(seed-m) = %d/%v after two picks, want the unchanged 20/true", energy, ok)
	}
	if err := s.Retire("seed-m"); err != nil {
		t.Fatalf("Retire(seed-m) failed: %v", err)
	}
	if got := pick(t, s); got != "seed-z" {
		t.Fatalf("Pick() #3 = %q, want seed-z as the earlier join sequence among the tied seeds", got)
	}
	if err := s.Retire("seed-z"); err != nil {
		t.Fatalf("Retire(seed-z) failed: %v", err)
	}
	if got := pick(t, s); got != "seed-a" {
		t.Fatalf("Pick() #4 = %q, want seed-a", got)
	}
	if stats := s.Stats(); stats.Picks != 4 || stats.AuditRecords != 8 {
		t.Fatalf("Stats() = %+v, want four picks and eight audit records", stats)
	}
}

func TestRetireZeroesEnergyAndIsIdempotent(t *testing.T) {
	s := newScheduler(t, 10, 2)
	addSeed(t, s, "seed-a", "hash-a")
	addSeed(t, s, "seed-b", "hash-b")

	if err := s.Retire("seed-a"); err != nil {
		t.Fatalf("Retire(seed-a) failed: %v", err)
	}
	if energy, ok := s.Energy("seed-a"); !ok || energy != 0 {
		t.Fatalf("Energy(seed-a) = %d/%v after Retire, want 0/true", energy, ok)
	}
	if views := s.Seeds(); views[0].State != impl.SeedStateRetired {
		t.Fatalf("retired seed state = %q, want %q", views[0].State, impl.SeedStateRetired)
	}
	active := s.Active()
	if len(active) != 1 || active[0] != "seed-b" {
		t.Fatalf("Active() = %v after retiring seed-a, want only seed-b", active)
	}
	if err := s.Retire("seed-a"); err != nil {
		t.Fatalf("repeated Retire(seed-a) failed: %v", err)
	}
	if err := s.Retire("seed-missing"); !errors.Is(err, impl.ErrSeedNotFound) {
		t.Fatalf("Retire of an unknown seed error = %v, want ErrSeedNotFound", err)
	}
	if err := s.Retire("seed-b"); err != nil {
		t.Fatalf("Retire(seed-b) failed: %v", err)
	}
	if _, err := s.Pick(); !errors.Is(err, impl.ErrNoActiveSeed) {
		t.Fatalf("Pick() with no active seed error = %v, want ErrNoActiveSeed", err)
	}
	if active := s.Active(); len(active) != 0 {
		t.Fatalf("Active() = %v after retiring every seed, want an empty set", active)
	}
	stats := s.Stats()
	if stats.Active != 0 || stats.Retired != 2 {
		t.Fatalf("Stats() = %+v after retiring every seed, want two retired seeds", stats)
	}
}

func TestBucketsFixedBoundaries(t *testing.T) {
	s := newScheduler(t, 8, 2)
	buckets := s.Buckets()
	if len(buckets) != 4 {
		t.Fatalf("Buckets() = %d bands before any seed, want all four bands", len(buckets))
	}
	wantBounds := [][2]int{{0, 0}, {1, 2}, {3, 4}, {5, 8}}
	for i, want := range wantBounds {
		if buckets[i].Low != want[0] || buckets[i].High != want[1] {
			t.Fatalf("band %d bounds = [%d, %d], want [%d, %d]", i, buckets[i].Low, buckets[i].High, want[0], want[1])
		}
		if buckets[i].Count != 0 || len(buckets[i].Members) != 0 {
			t.Fatalf("band %d = %+v before any seed, want an empty band", i, buckets[i])
		}
	}

	for i := 1; i <= 5; i++ {
		addSeed(t, s, fmt.Sprintf("seed-%d", i), fmt.Sprintf("hash-%d", i))
	}
	settle(t, s, "run-2a", "seed-2", 0)
	settle(t, s, "run-2b", "seed-2", 0)
	settle(t, s, "run-3a", "seed-3", 0)
	settle(t, s, "run-3b", "seed-3", 0)
	settle(t, s, "run-3c", "seed-3", 0)
	settle(t, s, "run-4a", "seed-4", 0)
	settle(t, s, "run-4b", "seed-4", 0)
	settle(t, s, "run-4c", "seed-4", 0)
	settle(t, s, "run-4d", "seed-4", 0)
	settle(t, s, "run-5a", "seed-5", 0)
	settle(t, s, "run-5b", "seed-5", 0)
	settle(t, s, "run-5c", "seed-5", 0)

	buckets = s.Buckets()
	if len(buckets) != 4 {
		t.Fatalf("Buckets() = %d bands, want 4", len(buckets))
	}
	wantMembers := [][]string{
		{"seed-4"},
		{"seed-3", "seed-5"},
		{"seed-2"},
		{"seed-1"},
	}
	for i, want := range wantMembers {
		if !sameIDs(buckets[i].Members, want) {
			t.Fatalf("band %d members = %v, want %v", i, buckets[i].Members, want)
		}
		if buckets[i].Count != len(want) {
			t.Fatalf("band %d count = %d, want %d", i, buckets[i].Count, len(want))
		}
	}
	if views := s.Seeds(); views[3].State != impl.SeedStateRetired {
		t.Fatalf("seed-4 state = %q after four decays, want %q", views[3].State, impl.SeedStateRetired)
	}
}

func TestAuditAppendsOnPickAndSettlement(t *testing.T) {
	s := newScheduler(t, 20, 1)
	addSeed(t, s, "seed-a", "hash-a")
	addSeed(t, s, "seed-b", "hash-b")

	stats := s.Stats()
	if stats.AuditRecords != 0 || stats.Picks != 0 || stats.Settlements != 0 {
		t.Fatalf("fresh Stats() = %+v, want zero counters", stats)
	}

	settle(t, s, "run-1", "seed-a", 0)
	stats = s.Stats()
	if stats.Settlements != 1 || stats.AuditRecords != 1 {
		t.Fatalf("Stats() after one settlement = %+v, want one settlement and one audit record", stats)
	}
	if _, err := s.RecordRun("run-1", "seed-a", 0); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("repeated settlement error = %v, want ErrRunUnknown", err)
	}
	stats = s.Stats()
	if stats.Settlements != 1 || stats.AuditRecords != 1 {
		t.Fatalf("Stats() after a rejected settlement = %+v, want the counters unchanged", stats)
	}

	pick(t, s)
	pick(t, s)
	stats = s.Stats()
	if stats.Picks != 2 || stats.AuditRecords != 3 {
		t.Fatalf("Stats() after two picks = %+v, want two picks and three audit records", stats)
	}

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	restored := newScheduler(t, 20, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	restoredStats := restored.Stats()
	if restoredStats.Picks != 2 || restoredStats.Settlements != 1 || restoredStats.AuditRecords != 3 {
		t.Fatalf("restored Stats() = %+v, want picks=2 settlements=1 audit=3", restoredStats)
	}
}

func TestSnapshotRoundTripAndInvalidRestore(t *testing.T) {
	s := newScheduler(t, 12, 3)
	addSeed(t, s, "seed-a", "hash-a")
	addSeed(t, s, "seed-b", "hash-b")
	addSeed(t, s, "seed-c", "hash-c")
	settle(t, s, "run-1", "seed-a", 2)
	settle(t, s, "run-2", "seed-a", 0)
	settle(t, s, "run-3", "seed-b", 0)
	settle(t, s, "run-4", "seed-c", 0)
	settle(t, s, "run-5", "seed-c", 0)

	if id := pick(t, s); id != "seed-a" {
		t.Fatalf("Pick() before snapshot = %q, want seed-a", id)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot() returned an empty payload")
	}

	if err := s.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if energy, ok := s.Energy("seed-a"); !ok || energy != 9 {
		t.Fatalf("Energy(seed-a) = %d/%v after a rejected restore, want the untouched 9/true", energy, ok)
	}

	restored := newScheduler(t, 12, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if err := restored.Validate(); err != nil {
		t.Fatalf("Validate() after Restore returned %v", err)
	}
	before := s.Seeds()
	after := restored.Seeds()
	if len(before) != len(after) || len(after) != 3 {
		t.Fatalf("seed counts before/after restore = %d/%d, want 3/3", len(before), len(after))
	}
	for i := range before {
		if before[i].ID != after[i].ID || before[i].InputHash != after[i].InputHash ||
			before[i].Energy != after[i].Energy || before[i].State != after[i].State ||
			before[i].JoinSeq != after[i].JoinSeq || before[i].Runs != after[i].Runs ||
			before[i].Covered != after[i].Covered {
			t.Fatalf("seed %d before restore = %+v, after = %+v, want identical", i, before[i], after[i])
		}
	}
	for i := 0; i < 3; i++ {
		left := pick(t, s)
		right := pick(t, restored)
		if left != right {
			t.Fatalf("pick #%d before/after restore = %q/%q, want the same order", i+1, left, right)
		}
	}

	small := newScheduler(t, 4, 1)
	if err := small.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore into a scheduler with a lower limit error = %v, want ErrInvalidSnapshot", err)
	}
	if views := small.Seeds(); len(views) != 0 {
		t.Fatalf("Seeds() = %d entries after a rejected restore, want 0", len(views))
	}
	if _, ok := small.Energy("seed-a"); ok {
		t.Fatal("a rejected restore left seed-a behind")
	}
}

func TestConcurrentMutationsRemainConsistent(t *testing.T) {
	s := newScheduler(t, 20, 1)
	const workers = 4
	for i := 0; i < workers; i++ {
		addSeed(t, s, fmt.Sprintf("seed-%d", i), fmt.Sprintf("hash-%d", i))
	}
	addSeed(t, s, "seed-retire", "hash-retire")

	const runsPerWorker = 30
	const retireCalls = 50
	const readers = 2
	const readsPerReader = 100

	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			seedID := fmt.Sprintf("seed-%d", idx)
			for j := 0; j < runsPerWorker; j++ {
				runID := fmt.Sprintf("run-%d-%d", idx, j)
				if _, err := s.RecordRun(runID, seedID, 1); err != nil {
					t.Errorf("RecordRun(%q, %q, 1) failed: %v", runID, seedID, err)
				}
			}
		}(i)
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for j := 0; j < retireCalls; j++ {
			if err := s.Retire("seed-retire"); err != nil {
				t.Errorf("Retire(seed-retire) failed: %v", err)
			}
		}
	}()

	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < readsPerReader; j++ {
				s.Pick()
				s.Active()
				s.Energy("seed-0")
			}
		}()
	}

	close(start)
	wg.Wait()

	if err := s.Validate(); err != nil {
		t.Fatalf("Validate() after concurrent calls returned %v", err)
	}
	for i := 0; i < workers; i++ {
		if energy, ok := s.Energy(fmt.Sprintf("seed-%d", i)); !ok || energy != 20 {
			t.Fatalf("Energy(seed-%d) = %d/%v, want the capped 20/true", i, energy, ok)
		}
	}
	if energy, ok := s.Energy("seed-retire"); !ok || energy != 0 {
		t.Fatalf("Energy(seed-retire) = %d/%v, want 0/true", energy, ok)
	}
	active := s.Active()
	if len(active) != workers || containsID(active, "seed-retire") {
		t.Fatalf("Active() = %v, want exactly the four worker seeds", active)
	}
	for _, v := range s.Seeds() {
		if v.Energy < 0 || v.Energy > 20 {
			t.Fatalf("seed %s energy %d outside [0, 20]", v.ID, v.Energy)
		}
	}
	stats := s.Stats()
	if stats.Seeds != workers+1 || stats.Active != workers || stats.Retired != 1 {
		t.Fatalf("Stats() = %+v, want %d total, %d active and 1 retired", stats, workers+1, workers)
	}
	if stats.Settlements != workers*runsPerWorker {
		t.Fatalf("Stats().Settlements = %d, want %d", stats.Settlements, workers*runsPerWorker)
	}
	if stats.Picks != readers*readsPerReader {
		t.Fatalf("Stats().Picks = %d, want %d", stats.Picks, readers*readsPerReader)
	}
	if stats.Coverage != workers*runsPerWorker {
		t.Fatalf("Stats().Coverage = %d, want %d", stats.Coverage, workers*runsPerWorker)
	}
	if stats.AuditRecords != stats.Settlements+stats.Picks {
		t.Fatalf("Stats().AuditRecords = %d, want the sum of settlements and picks", stats.AuditRecords)
	}
}
