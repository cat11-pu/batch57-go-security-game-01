package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-06"
)

func newZoneMap(t *testing.T) *impl.DamageZoneMap {
	t.Helper()
	m := impl.NewDamageZoneMap()
	if m == nil {
		t.Fatal("NewDamageZoneMap returned nil")
	}
	return m
}

func zoneSpec(name string, cap int, adjacent ...string) impl.ZoneSpec {
	return impl.ZoneSpec{Name: name, Cap: cap, Adjacent: adjacent}
}

func baseZones(frontCap, cabinCap, chassisCap, bedCap, suspensionCap int) []impl.ZoneSpec {
	return []impl.ZoneSpec{
		zoneSpec(impl.ZoneFront, frontCap),
		zoneSpec(impl.ZoneCabin, cabinCap),
		zoneSpec(impl.ZoneChassis, chassisCap),
		zoneSpec(impl.ZoneBed, bedCap),
		zoneSpec(impl.ZoneSuspension, suspensionCap),
	}
}

func mustRegister(t *testing.T, m *impl.DamageZoneMap, id string, zones []impl.ZoneSpec) {
	t.Helper()
	if err := m.RegisterVehicle(id, zones); err != nil {
		t.Fatalf("RegisterVehicle(%q) failed: %v", id, err)
	}
}

func mustImpact(t *testing.T, m *impl.DamageZoneMap, id, zone string, value int) impl.ImpactResult {
	t.Helper()
	res, err := m.Impact(id, impl.ImpactPoint{Zone: zone, Value: value})
	if err != nil {
		t.Fatalf("Impact(%q, %s, %d) failed: %v", id, zone, value, err)
	}
	return res
}

func mustIntegrity(t *testing.T, m *impl.DamageZoneMap, id, zone string) int {
	t.Helper()
	got, err := m.ZoneIntegrity(id, zone)
	if err != nil {
		t.Fatalf("ZoneIntegrity(%q, %q) failed: %v", id, zone, err)
	}
	return got
}

func wantIntegrity(t *testing.T, m *impl.DamageZoneMap, id, zone string, want int) {
	t.Helper()
	if got := mustIntegrity(t, m, id, zone); got != want {
		t.Fatalf("integrity of %s = %d, want %d", zone, got, want)
	}
}

func wantAdjacent(t *testing.T, m *impl.DamageZoneMap, id, zone string, want []string) {
	t.Helper()
	got, err := m.AdjacentZones(id, zone)
	if err != nil {
		t.Fatalf("AdjacentZones(%q, %q) failed: %v", id, zone, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("adjacent zones of %s = %v, want %v", zone, got, want)
	}
}

func TestRegisterVehicleRequiresFiveKnownZones(t *testing.T) {
	m := newZoneMap(t)

	missing := baseZones(20, 15, 25, 30, 18)[:4]
	if err := m.RegisterVehicle("truck-1", missing); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RegisterVehicle with four zones error = %v, want ErrZoneUnknown", err)
	}

	unknown := baseZones(20, 15, 25, 30, 18)
	unknown[2].Name = "roof"
	if err := m.RegisterVehicle("truck-1", unknown); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RegisterVehicle with an unknown zone error = %v, want ErrZoneUnknown", err)
	}

	duplicated := baseZones(20, 15, 25, 30, 18)
	duplicated[4].Name = impl.ZoneBed
	if err := m.RegisterVehicle("truck-1", duplicated); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RegisterVehicle with a duplicated zone error = %v, want ErrZoneUnknown", err)
	}

	six := append(baseZones(20, 15, 25, 30, 18), zoneSpec(impl.ZoneFront, 5))
	if err := m.RegisterVehicle("truck-1", six); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RegisterVehicle with six zones error = %v, want ErrZoneUnknown", err)
	}

	if stats := m.Stats(); stats.Vehicles != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want no vehicle", stats)
	}
}

func TestRegisterVehicleRejectsBadCapAndAdjacency(t *testing.T) {
	m := newZoneMap(t)

	zeroCap := baseZones(20, 15, 25, 30, 18)
	zeroCap[1].Cap = 0
	if err := m.RegisterVehicle("truck-1", zeroCap); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RegisterVehicle with a zero cap error = %v, want ErrZoneUnknown", err)
	}

	negativeCap := baseZones(20, 15, 25, 30, 18)
	negativeCap[3].Cap = -5
	if err := m.RegisterVehicle("truck-1", negativeCap); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RegisterVehicle with a negative cap error = %v, want ErrZoneUnknown", err)
	}

	badAdjacent := baseZones(20, 15, 25, 30, 18)
	badAdjacent[0].Adjacent = []string{"roof"}
	if err := m.RegisterVehicle("truck-1", badAdjacent); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RegisterVehicle with unknown adjacency error = %v, want ErrZoneUnknown", err)
	}

	selfAdjacent := baseZones(20, 15, 25, 30, 18)
	selfAdjacent[0].Adjacent = []string{impl.ZoneFront}
	if err := m.RegisterVehicle("truck-1", selfAdjacent); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RegisterVehicle with self adjacency error = %v, want ErrZoneUnknown", err)
	}

	if stats := m.Stats(); stats.Vehicles != 0 || stats.SpillEvents != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want an empty map", stats)
	}

	valid := baseZones(20, 15, 25, 30, 18)
	valid[0].Adjacent = []string{impl.ZoneBed, impl.ZoneCabin}
	mustRegister(t, m, "truck-1", valid)
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 20)
	wantIntegrity(t, m, "truck-1", impl.ZoneCabin, 15)
	wantIntegrity(t, m, "truck-1", impl.ZoneChassis, 25)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 30)
	wantIntegrity(t, m, "truck-1", impl.ZoneSuspension, 18)
	wantAdjacent(t, m, "truck-1", impl.ZoneFront, []string{impl.ZoneBed, impl.ZoneCabin})
}

func TestRegistrationInitializesIntegrityAndAdjacencyOrder(t *testing.T) {
	m := newZoneMap(t)
	zones := baseZones(20, 15, 25, 30, 18)
	zones[0].Adjacent = []string{impl.ZoneBed, impl.ZoneCabin, impl.ZoneChassis}
	mustRegister(t, m, "truck-1", zones)

	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 20)
	wantIntegrity(t, m, "truck-1", impl.ZoneCabin, 15)
	wantIntegrity(t, m, "truck-1", impl.ZoneChassis, 25)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 30)
	wantIntegrity(t, m, "truck-1", impl.ZoneSuspension, 18)
	wantAdjacent(t, m, "truck-1", impl.ZoneFront, []string{impl.ZoneBed, impl.ZoneCabin, impl.ZoneChassis})

	got, err := m.AdjacentZones("truck-1", impl.ZoneFront)
	if err != nil {
		t.Fatalf("AdjacentZones failed: %v", err)
	}
	got[0] = "roof"
	wantAdjacent(t, m, "truck-1", impl.ZoneFront, []string{impl.ZoneBed, impl.ZoneCabin, impl.ZoneChassis})

	disabled, err := m.IsDisabled("truck-1")
	if err != nil || disabled {
		t.Fatalf("IsDisabled on a fresh vehicle = (%v, %v), want (false, nil)", disabled, err)
	}
	towable, err := m.Towable("truck-1")
	if err != nil || towable {
		t.Fatalf("Towable on a fresh vehicle = (%v, %v), want (false, nil)", towable, err)
	}

	stats := m.Stats()
	if stats.Vehicles != 1 || stats.Disabled != 0 || stats.SpillEvents != 0 {
		t.Fatalf("Stats after registration = %+v, want one intact vehicle", stats)
	}
	for _, name := range []string{impl.ZoneFront, impl.ZoneCabin, impl.ZoneChassis, impl.ZoneBed, impl.ZoneSuspension} {
		if stats.Deducted[name] != 0 {
			t.Fatalf("cumulative deduction of %s = %d, want 0", name, stats.Deducted[name])
		}
	}
}

func TestUnknownVehicleAndZoneQueries(t *testing.T) {
	m := newZoneMap(t)

	if _, err := m.ZoneIntegrity("ghost", impl.ZoneFront); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("ZoneIntegrity on an unknown vehicle error = %v, want ErrZoneUnknown", err)
	}
	if _, err := m.AdjacentZones("ghost", impl.ZoneFront); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("AdjacentZones on an unknown vehicle error = %v, want ErrZoneUnknown", err)
	}
	if err := m.RepairZone("ghost", impl.ZoneFront, 5); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RepairZone on an unknown vehicle error = %v, want ErrZoneUnknown", err)
	}
	if err := m.ReplaceZone("ghost", impl.ZoneFront, 10); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("ReplaceZone on an unknown vehicle error = %v, want ErrZoneUnknown", err)
	}
	if _, err := m.IsDisabled("ghost"); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("IsDisabled on an unknown vehicle error = %v, want ErrZoneUnknown", err)
	}
	if _, err := m.Towable("ghost"); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("Towable on an unknown vehicle error = %v, want ErrZoneUnknown", err)
	}
	if _, err := m.Impact("ghost", impl.ImpactPoint{Zone: impl.ZoneFront, Value: 5}); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("Impact on an unknown vehicle error = %v, want ErrZoneUnknown", err)
	}

	mustRegister(t, m, "truck-1", baseZones(20, 15, 25, 30, 18))
	if _, err := m.ZoneIntegrity("truck-1", "roof"); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("ZoneIntegrity of an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if _, err := m.AdjacentZones("truck-1", "roof"); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("AdjacentZones of an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if err := m.RepairZone("truck-1", "roof", 5); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RepairZone of an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if err := m.ReplaceZone("truck-1", "roof", 10); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("ReplaceZone of an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if _, err := m.Impact("truck-1", impl.ImpactPoint{Zone: "roof", Value: 5}); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("Impact into an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if stats := m.Stats(); stats.Vehicles != 1 || stats.Disabled != 0 || stats.SpillEvents != 0 {
		t.Fatalf("Stats after queries on unknown names = %+v, want one intact vehicle", stats)
	}
}

func TestImpactBelowThresholdDeductsOnlyMainZone(t *testing.T) {
	m := newZoneMap(t)
	zones := baseZones(20, 15, 25, 30, 18)
	zones[0].Adjacent = []string{impl.ZoneBed}
	mustRegister(t, m, "truck-1", zones)

	res := mustImpact(t, m, "truck-1", impl.ZoneFront, 15)
	if res.MainZone != impl.ZoneFront || res.Absorbed != 15 || res.Overflow != 0 {
		t.Fatalf("impact settlement = %+v, want the front zone absorbing all 15 points", res)
	}
	if len(res.Spills) != 0 {
		t.Fatalf("impact below the threshold records %d spills, want none", len(res.Spills))
	}
	if res.Disabled {
		t.Fatal("impact below the threshold disabled the vehicle")
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 5)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 30)
	stats := m.Stats()
	if stats.Deducted[impl.ZoneFront] != 15 || stats.Deducted[impl.ZoneBed] != 0 || stats.SpillEvents != 0 {
		t.Fatalf("Stats after an impact below the threshold = %+v, want 15 points on the front zone only", stats)
	}

	if _, err := m.Impact("truck-1", impl.ImpactPoint{Zone: impl.ZoneFront, Value: 0}); !errors.Is(err, impl.ErrImpactInvalid) {
		t.Fatalf("Impact with a zero value error = %v, want ErrImpactInvalid", err)
	}
	if _, err := m.Impact("truck-1", impl.ImpactPoint{Zone: impl.ZoneFront, Value: -3}); !errors.Is(err, impl.ErrImpactInvalid) {
		t.Fatalf("Impact with a negative value error = %v, want ErrImpactInvalid", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 5)
}

func TestImpactAboveThresholdSpillsToEachAdjacentZone(t *testing.T) {
	m := newZoneMap(t)
	zones := baseZones(20, 15, 25, 30, 25)
	zones[0].Adjacent = []string{impl.ZoneBed, impl.ZoneSuspension}
	mustRegister(t, m, "truck-1", zones)

	res := mustImpact(t, m, "truck-1", impl.ZoneFront, 25)
	if res.MainZone != impl.ZoneFront || res.Absorbed != 20 || res.Overflow != 5 {
		t.Fatalf("impact settlement = %+v, want 20 absorbed and 5 overflow", res)
	}
	if len(res.Spills) != 2 {
		t.Fatalf("impact records %d spills, want 2", len(res.Spills))
	}
	wantZones := []string{impl.ZoneBed, impl.ZoneSuspension}
	for i, edge := range res.Spills {
		if edge.Zone != wantZones[i] || edge.Amount != 5 || edge.Deducted != 5 || !edge.Applied {
			t.Fatalf("spill %d = %+v, want 5 deducted from %s", i, edge, wantZones[i])
		}
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 0)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 25)
	wantIntegrity(t, m, "truck-1", impl.ZoneSuspension, 20)
	if !res.Disabled {
		t.Fatal("impact that zeroed the front zone reports an enabled vehicle")
	}
	disabled, err := m.IsDisabled("truck-1")
	if err != nil || !disabled {
		t.Fatalf("IsDisabled after the impact = (%v, %v), want (true, nil)", disabled, err)
	}
	towable, err := m.Towable("truck-1")
	if err != nil || !towable {
		t.Fatalf("Towable after the impact = (%v, %v), want (true, nil)", towable, err)
	}

	stats := m.Stats()
	if stats.Vehicles != 1 || stats.Disabled != 1 || stats.SpillEvents != 2 {
		t.Fatalf("Stats after the impact = %+v, want one disabled vehicle with two spill events", stats)
	}
	if stats.Deducted[impl.ZoneFront] != 20 || stats.Deducted[impl.ZoneBed] != 5 || stats.Deducted[impl.ZoneSuspension] != 5 {
		t.Fatalf("cumulative deductions = %+v, want 20 on the front, 5 on the bed and 5 on the suspension", stats.Deducted)
	}
	if stats.Deducted[impl.ZoneCabin] != 0 || stats.Deducted[impl.ZoneChassis] != 0 {
		t.Fatalf("unconnected zones took damage: %+v", stats.Deducted)
	}
}

func TestSpillStopsAtNeighborIntegrity(t *testing.T) {
	m := newZoneMap(t)
	zones := baseZones(20, 15, 25, 40, 18)
	zones[0].Adjacent = []string{impl.ZoneBed}
	mustRegister(t, m, "truck-1", zones)

	mustImpact(t, m, "truck-1", impl.ZoneBed, 35)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 5)

	res := mustImpact(t, m, "truck-1", impl.ZoneFront, 28)
	if res.Overflow != 8 {
		t.Fatalf("overflow = %d, want 8", res.Overflow)
	}
	if len(res.Spills) != 1 {
		t.Fatalf("impact records %d spills, want 1", len(res.Spills))
	}
	edge := res.Spills[0]
	if edge.Zone != impl.ZoneBed || edge.Amount != 8 || edge.Deducted != 5 || !edge.Applied {
		t.Fatalf("spill = %+v, want the bed to lose its remaining 5 points", edge)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 0)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 0)
	if got := mustIntegrity(t, m, "truck-1", impl.ZoneBed); got < 0 {
		t.Fatalf("bed integrity = %d, want no negative value", got)
	}
	if stats := m.Stats(); stats.Deducted[impl.ZoneBed] != 40 || stats.SpillEvents != 1 {
		t.Fatalf("Stats after the capped spill = %+v, want 40 cumulative damage on the bed and one spill event", stats)
	}
}

func TestDuplicateAdjacentEntriesSpillOncePerEdge(t *testing.T) {
	m := newZoneMap(t)
	zones := baseZones(20, 15, 25, 30, 18)
	zones[0].Adjacent = []string{impl.ZoneBed, impl.ZoneBed}
	mustRegister(t, m, "truck-1", zones)
	wantAdjacent(t, m, "truck-1", impl.ZoneFront, []string{impl.ZoneBed})

	res := mustImpact(t, m, "truck-1", impl.ZoneFront, 25)
	if len(res.Spills) != 1 {
		t.Fatalf("one connection edge produced %d spill records, want 1", len(res.Spills))
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 25)
	if stats := m.Stats(); stats.SpillEvents != 1 || stats.Deducted[impl.ZoneBed] != 5 {
		t.Fatalf("Stats after a duplicated edge = %+v, want one spill of 5", stats)
	}
}

func TestDisabledVehicleRefusesImpacts(t *testing.T) {
	m := newZoneMap(t)
	mustRegister(t, m, "truck-1", baseZones(20, 20, 25, 30, 18))

	mustImpact(t, m, "truck-1", impl.ZoneFront, 12)
	mustImpact(t, m, "truck-1", impl.ZoneFront, 8)
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 0)
	disabled, err := m.IsDisabled("truck-1")
	if err != nil || !disabled {
		t.Fatalf("IsDisabled after the zone was emptied = (%v, %v), want (true, nil)", disabled, err)
	}
	towable, err := m.Towable("truck-1")
	if err != nil || !towable {
		t.Fatalf("Towable after the zone was emptied = (%v, %v), want (true, nil)", towable, err)
	}

	if _, err := m.Impact("truck-1", impl.ImpactPoint{Zone: impl.ZoneFront, Value: 1}); !errors.Is(err, impl.ErrVehicleDisabled) {
		t.Fatalf("Impact on a disabled vehicle error = %v, want ErrVehicleDisabled", err)
	}
	if _, err := m.Impact("truck-1", impl.ImpactPoint{Zone: impl.ZoneCabin, Value: 1}); !errors.Is(err, impl.ErrVehicleDisabled) {
		t.Fatalf("Impact on another zone of a disabled vehicle error = %v, want ErrVehicleDisabled", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 0)
	wantIntegrity(t, m, "truck-1", impl.ZoneCabin, 20)
	if stats := m.Stats(); stats.Deducted[impl.ZoneFront] != 20 || stats.Deducted[impl.ZoneCabin] != 0 {
		t.Fatalf("Stats after refused impacts = %+v, want no additional damage", stats)
	}
}

func TestRepairOnlyTargetZoneAndTruncatesAtCap(t *testing.T) {
	m := newZoneMap(t)
	mustRegister(t, m, "truck-1", baseZones(20, 20, 25, 30, 18))

	mustImpact(t, m, "truck-1", impl.ZoneFront, 10)
	mustImpact(t, m, "truck-1", impl.ZoneBed, 5)
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 10)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 25)

	if err := m.RepairZone("truck-1", impl.ZoneFront, 100); err != nil {
		t.Fatalf("RepairZone(front, 100) failed: %v", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 20)
	wantIntegrity(t, m, "truck-1", impl.ZoneCabin, 20)
	wantIntegrity(t, m, "truck-1", impl.ZoneChassis, 25)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 25)
	wantIntegrity(t, m, "truck-1", impl.ZoneSuspension, 18)

	if err := m.RepairZone("truck-1", impl.ZoneFront, 5); err != nil {
		t.Fatalf("second RepairZone(front, 5) failed: %v", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 20)
	if stats := m.Stats(); stats.Deducted[impl.ZoneFront] != 10 || stats.Deducted[impl.ZoneBed] != 5 {
		t.Fatalf("cumulative deductions after repairs = %+v, want the historical 10 and 5 kept", stats.Deducted)
	}
}

func TestRepairRejectsCrossZoneRequest(t *testing.T) {
	m := newZoneMap(t)
	mustRegister(t, m, "truck-1", baseZones(20, 20, 25, 30, 18))
	mustImpact(t, m, "truck-1", impl.ZoneFront, 10)
	mustImpact(t, m, "truck-1", impl.ZoneBed, 5)

	if err := m.RepairZone("truck-1", impl.ZoneFront+","+impl.ZoneBed, 5); !errors.Is(err, impl.ErrRepairForbidden) {
		t.Fatalf("RepairZone naming two zones error = %v, want ErrRepairForbidden", err)
	}
	if err := m.RepairZone("truck-1", impl.ZoneFront+"+"+impl.ZoneCabin, 5); !errors.Is(err, impl.ErrRepairForbidden) {
		t.Fatalf("RepairZone naming a joined pair error = %v, want ErrRepairForbidden", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 10)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 25)

	if err := m.RepairZone("truck-1", "roof", 5); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RepairZone of an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if err := m.RepairZone("truck-1", impl.ZoneFront, 5); err != nil {
		t.Fatalf("RepairZone(front, 5) failed: %v", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 15)
}

func TestReplaceZoneChangesCapForOneZone(t *testing.T) {
	m := newZoneMap(t)
	mustRegister(t, m, "truck-1", baseZones(20, 20, 25, 30, 18))
	mustImpact(t, m, "truck-1", impl.ZoneFront, 10)
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 10)

	if err := m.ReplaceZone("truck-1", impl.ZoneFront, 30); err != nil {
		t.Fatalf("ReplaceZone(front, 30) failed: %v", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 30)
	wantIntegrity(t, m, "truck-1", impl.ZoneCabin, 20)
	wantIntegrity(t, m, "truck-1", impl.ZoneChassis, 25)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 30)
	wantIntegrity(t, m, "truck-1", impl.ZoneSuspension, 18)

	mustImpact(t, m, "truck-1", impl.ZoneFront, 10)
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 20)
	if err := m.RepairZone("truck-1", impl.ZoneFront, 100); err != nil {
		t.Fatalf("RepairZone after the replacement failed: %v", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 30)

	if err := m.ReplaceZone("truck-1", impl.ZoneBed, 10); err != nil {
		t.Fatalf("ReplaceZone(bed, 10) failed: %v", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 10)
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 30)
	wantIntegrity(t, m, "truck-1", impl.ZoneSuspension, 18)
}

func TestDisabledClearsOnlyWhenAllZonesPositive(t *testing.T) {
	m := newZoneMap(t)
	zones := baseZones(20, 20, 25, 40, 25)
	zones[0].Adjacent = []string{impl.ZoneBed, impl.ZoneSuspension}
	mustRegister(t, m, "truck-1", zones)

	mustImpact(t, m, "truck-1", impl.ZoneBed, 35)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 5)

	res := mustImpact(t, m, "truck-1", impl.ZoneFront, 25)
	if !res.Disabled {
		t.Fatal("impact that emptied the front and the bed reports an enabled vehicle")
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 0)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 0)
	wantIntegrity(t, m, "truck-1", impl.ZoneSuspension, 20)

	if err := m.RepairZone("truck-1", impl.ZoneFront, 100); err != nil {
		t.Fatalf("RepairZone(front) failed: %v", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 20)
	disabled, err := m.IsDisabled("truck-1")
	if err != nil || !disabled {
		t.Fatalf("IsDisabled after repairing one of two emptied zones = (%v, %v), want (true, nil)", disabled, err)
	}

	if err := m.RepairZone("truck-1", impl.ZoneBed, 5); err != nil {
		t.Fatalf("RepairZone(bed) failed: %v", err)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 5)
	disabled, err = m.IsDisabled("truck-1")
	if err != nil || disabled {
		t.Fatalf("IsDisabled after every zone became positive = (%v, %v), want (false, nil)", disabled, err)
	}
	towable, err := m.Towable("truck-1")
	if err != nil || towable {
		t.Fatalf("Towable after every zone became positive = (%v, %v), want (false, nil)", towable, err)
	}
	mustImpact(t, m, "truck-1", impl.ZoneCabin, 1)
	wantIntegrity(t, m, "truck-1", impl.ZoneCabin, 19)
}

func TestConcurrentImpactsAreAtomic(t *testing.T) {
	m := newZoneMap(t)
	mustRegister(t, m, "truck-1", baseZones(10, 20, 20, 20, 20))

	const workers = 10
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted, failed := 0, 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := m.Impact("truck-1", impl.ImpactPoint{Zone: impl.ZoneFront, Value: 1})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				accepted++
			} else {
				failed++
			}
		}()
	}
	close(start)
	wg.Wait()

	if failed != 0 {
		t.Fatalf("%d concurrent impacts failed, want every one of them accepted", failed)
	}
	if accepted != workers {
		t.Fatalf("%d concurrent impacts were accepted, want %d", accepted, workers)
	}
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 0)
	disabled, err := m.IsDisabled("truck-1")
	if err != nil || !disabled {
		t.Fatalf("IsDisabled after the concurrent impacts = (%v, %v), want (true, nil)", disabled, err)
	}
	stats := m.Stats()
	if stats.Vehicles != 1 || stats.Disabled != 1 || stats.SpillEvents != 0 {
		t.Fatalf("Stats after the concurrent impacts = %+v, want one disabled vehicle without spills", stats)
	}
	if stats.Deducted[impl.ZoneFront] != 10 {
		t.Fatalf("cumulative damage on the front = %d, want 10 after ten one-point impacts", stats.Deducted[impl.ZoneFront])
	}
}

func TestSnapshotRestoreRoundTripAndBadData(t *testing.T) {
	m := newZoneMap(t)
	zones := baseZones(20, 20, 20, 30, 25)
	zones[0].Adjacent = []string{impl.ZoneBed, impl.ZoneSuspension}
	mustRegister(t, m, "truck-1", zones)

	mustImpact(t, m, "truck-1", impl.ZoneFront, 25)
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 0)
	wantIntegrity(t, m, "truck-1", impl.ZoneBed, 25)
	wantIntegrity(t, m, "truck-1", impl.ZoneSuspension, 20)

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newZoneMap(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, tc := range []struct {
		zone string
		want int
	}{
		{impl.ZoneFront, 0},
		{impl.ZoneCabin, 20},
		{impl.ZoneChassis, 20},
		{impl.ZoneBed, 25},
		{impl.ZoneSuspension, 20},
	} {
		wantIntegrity(t, restored, "truck-1", tc.zone, tc.want)
	}
	wantAdjacent(t, restored, "truck-1", impl.ZoneFront, []string{impl.ZoneBed, impl.ZoneSuspension})
	disabled, err := restored.IsDisabled("truck-1")
	if err != nil || !disabled {
		t.Fatalf("IsDisabled after Restore = (%v, %v), want (true, nil)", disabled, err)
	}
	towable, err := restored.Towable("truck-1")
	if err != nil || !towable {
		t.Fatalf("Towable after Restore = (%v, %v), want (true, nil)", towable, err)
	}
	stats := restored.Stats()
	if stats.Vehicles != 1 || stats.Disabled != 1 || stats.SpillEvents != 2 {
		t.Fatalf("Stats after Restore = %+v, want one disabled vehicle with two spill events", stats)
	}
	if stats.Deducted[impl.ZoneFront] != 20 || stats.Deducted[impl.ZoneBed] != 5 || stats.Deducted[impl.ZoneSuspension] != 5 {
		t.Fatalf("cumulative deductions after Restore = %+v, want the exported damage", stats.Deducted)
	}
	if _, err := restored.Impact("truck-1", impl.ImpactPoint{Zone: impl.ZoneFront, Value: 1}); !errors.Is(err, impl.ErrVehicleDisabled) {
		t.Fatalf("Impact on the restored disabled vehicle error = %v, want ErrVehicleDisabled", err)
	}

	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrImpactInvalid) {
		t.Fatalf("Restore of malformed data error = %v, want ErrImpactInvalid", err)
	}
	if err := restored.Restore([]byte("null")); !errors.Is(err, impl.ErrImpactInvalid) {
		t.Fatalf("Restore of a null payload error = %v, want ErrImpactInvalid", err)
	}
	wantIntegrity(t, restored, "truck-1", impl.ZoneFront, 0)
	wantIntegrity(t, restored, "truck-1", impl.ZoneBed, 25)
	if stats := restored.Stats(); stats.SpillEvents != 2 || stats.Deducted[impl.ZoneBed] != 5 {
		t.Fatalf("Stats after rejected restores = %+v, want the live state untouched", stats)
	}

	if err := restored.RepairZone("truck-1", impl.ZoneFront, 100); err != nil {
		t.Fatalf("RepairZone on the restored vehicle failed: %v", err)
	}
	wantIntegrity(t, restored, "truck-1", impl.ZoneFront, 20)
	wantIntegrity(t, m, "truck-1", impl.ZoneFront, 0)
}
