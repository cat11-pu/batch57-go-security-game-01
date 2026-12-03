package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-05"
)

func newMixer(t *testing.T) *impl.FuelGradeMixer {
	t.Helper()
	m := impl.NewFuelGradeMixer()
	if m == nil {
		t.Fatal("NewFuelGradeMixer returned nil")
	}
	return m
}

func mustRegister(t *testing.T, m *impl.FuelGradeMixer, id string, required float64, grades []int, tankLiters float64) {
	t.Helper()
	spec := impl.OctaneSpec{Required: required, Grades: grades}
	if err := m.RegisterVehicle(id, spec, tankLiters); err != nil {
		t.Fatalf("RegisterVehicle(%q, %+v, %v) failed: %v", id, spec, tankLiters, err)
	}
}

func mustAdd(t *testing.T, m *impl.FuelGradeMixer, id string, grade int, liters float64) {
	t.Helper()
	if err := m.AddFuel(id, grade, liters); err != nil {
		t.Fatalf("AddFuel(%q, %d, %v) failed: %v", id, grade, liters, err)
	}
}

func mustBlend(t *testing.T, m *impl.FuelGradeMixer, id string) impl.StratumView {
	t.Helper()
	view, err := m.Blend(id)
	if err != nil {
		t.Fatalf("Blend(%q) failed: %v", id, err)
	}
	return view
}

func mustOctane(t *testing.T, m *impl.FuelGradeMixer, id string) float64 {
	t.Helper()
	oct, err := m.Octane(id)
	if err != nil {
		t.Fatalf("Octane(%q) failed: %v", id, err)
	}
	return oct
}

func nearly(got, want float64) bool {
	diff := got - want
	if diff < 0 {
		diff = -diff
	}
	return diff <= 1e-9
}

func TestRegisterVehicleValidatesSpec(t *testing.T) {
	m := newMixer(t)
	spec := impl.OctaneSpec{Required: 95, Grades: []int{91, 95, 98}}
	if err := m.RegisterVehicle("", spec, 60); !errors.Is(err, impl.ErrVehicleInvalid) {
		t.Fatalf("RegisterVehicle with a blank id error = %v, want ErrVehicleInvalid", err)
	}
	if err := m.RegisterVehicle("truck-1", impl.OctaneSpec{Grades: []int{95}}, 60); !errors.Is(err, impl.ErrVehicleInvalid) {
		t.Fatalf("RegisterVehicle without a requirement error = %v, want ErrVehicleInvalid", err)
	}
	if err := m.RegisterVehicle("truck-1", impl.OctaneSpec{Required: 95}, 60); !errors.Is(err, impl.ErrVehicleInvalid) {
		t.Fatalf("RegisterVehicle without grades error = %v, want ErrVehicleInvalid", err)
	}
	if err := m.RegisterVehicle("truck-1", spec, 0); !errors.Is(err, impl.ErrVehicleInvalid) {
		t.Fatalf("RegisterVehicle with a zero tank error = %v, want ErrVehicleInvalid", err)
	}
	if err := m.RegisterVehicle("truck-1", spec, -20); !errors.Is(err, impl.ErrVehicleInvalid) {
		t.Fatalf("RegisterVehicle with a negative tank error = %v, want ErrVehicleInvalid", err)
	}
	if stats := m.Stats(); stats.Vehicles != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want no vehicle", stats)
	}

	mustRegister(t, m, "truck-1", 95, []int{91, 95, 98}, 60)
	if err := m.RegisterVehicle("truck-1", impl.OctaneSpec{Required: 98, Grades: []int{98}}, 20); !errors.Is(err, impl.ErrVehicleInvalid) {
		t.Fatalf("second RegisterVehicle of truck-1 error = %v, want ErrVehicleInvalid", err)
	}
	if err := m.AddFuel("truck-1", 91, 10); err != nil {
		t.Fatalf("AddFuel with a grade of the original spec failed: %v", err)
	}
	if stats := m.Stats(); stats.Vehicles != 1 || stats.Strata != 1 {
		t.Fatalf("Stats = %+v, want one vehicle with one layer", stats)
	}
}

func TestUnknownVehicleIsReported(t *testing.T) {
	m := newMixer(t)
	if err := m.AddFuel("ghost", 95, 10); !errors.Is(err, impl.ErrVehicleUnknown) {
		t.Fatalf("AddFuel on an unknown vehicle error = %v, want ErrVehicleUnknown", err)
	}
	if drained, err := m.DrainFuel("ghost", 10); !errors.Is(err, impl.ErrVehicleUnknown) || drained != 0 {
		t.Fatalf("DrainFuel on an unknown vehicle = (%v, %v), want (0, ErrVehicleUnknown)", drained, err)
	}
	if _, err := m.Blend("ghost"); !errors.Is(err, impl.ErrVehicleUnknown) {
		t.Fatalf("Blend on an unknown vehicle error = %v, want ErrVehicleUnknown", err)
	}
	if _, err := m.Octane("ghost"); !errors.Is(err, impl.ErrVehicleUnknown) {
		t.Fatalf("Octane on an unknown vehicle error = %v, want ErrVehicleUnknown", err)
	}
	if factor := m.PowerFactor("ghost"); factor != 0 {
		t.Fatalf("PowerFactor on an unknown vehicle = %v, want 0", factor)
	}
	if m.TowAllowed("ghost") {
		t.Fatal("TowAllowed on an unknown vehicle reports true")
	}
	if log := m.FuelLog("ghost"); log != nil {
		t.Fatalf("FuelLog on an unknown vehicle = %+v, want no records", log)
	}
	if stats := m.Stats(); stats.Vehicles != 0 || stats.FuelEvents != 0 {
		t.Fatalf("Stats after queries on unknown vehicles = %+v, want an empty mixer", stats)
	}
}

func TestAddFuelRejectsBadGradeAndVolume(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 95, []int{91, 95, 98}, 60)
	if err := m.AddFuel("truck-1", 92, 10); !errors.Is(err, impl.ErrGradeInvalid) {
		t.Fatalf("AddFuel with an unregistered grade error = %v, want ErrGradeInvalid", err)
	}
	if err := m.AddFuel("truck-1", 95, 0); !errors.Is(err, impl.ErrGradeInvalid) {
		t.Fatalf("AddFuel with zero liters error = %v, want ErrGradeInvalid", err)
	}
	if err := m.AddFuel("truck-1", 95, -5); !errors.Is(err, impl.ErrGradeInvalid) {
		t.Fatalf("AddFuel with negative liters error = %v, want ErrGradeInvalid", err)
	}
	view := mustBlend(t, m, "truck-1")
	if len(view.Strata) != 0 || view.Liters != 0 || view.Octane != 0 {
		t.Fatalf("Blend after rejected fuelings = %+v, want an empty tank", view)
	}
	if stats := m.Stats(); stats.Strata != 0 || stats.Liters != 0 || stats.FuelEvents != 0 {
		t.Fatalf("Stats after rejected fuelings = %+v, want nothing stored", stats)
	}

	mustAdd(t, m, "truck-1", 95, 10)
	view = mustBlend(t, m, "truck-1")
	if len(view.Strata) != 1 || view.Strata[0].Grade != 95 || !nearly(view.Liters, 10) {
		t.Fatalf("Blend after one accepted fueling = %+v, want a single 10 liter layer of 95", view)
	}
}

func TestOverflowingFuelingIsRejectedWhole(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 93, []int{91, 95, 98}, 50)
	mustAdd(t, m, "truck-1", 95, 30)
	if err := m.AddFuel("truck-1", 91, 25); !errors.Is(err, impl.ErrTankOverflow) {
		t.Fatalf("AddFuel past the free space error = %v, want ErrTankOverflow", err)
	}
	view := mustBlend(t, m, "truck-1")
	if len(view.Strata) != 1 || !nearly(view.Liters, 30) || view.Strata[0].Grade != 95 {
		t.Fatalf("Blend after rejected overflow = %+v, want the untouched 30 liter layer of 95", view)
	}
	if factor := m.PowerFactor("truck-1"); !nearly(factor, 1) {
		t.Fatalf("PowerFactor after rejected overflow = %v, want 1", factor)
	}

	mustAdd(t, m, "truck-1", 91, 20)
	if err := m.AddFuel("truck-1", 98, 0.5); !errors.Is(err, impl.ErrTankOverflow) {
		t.Fatalf("AddFuel into a full tank error = %v, want ErrTankOverflow", err)
	}
	view = mustBlend(t, m, "truck-1")
	if len(view.Strata) != 2 || !nearly(view.Liters, 50) {
		t.Fatalf("Blend after filling the tank = %+v, want two layers of 50 liters", view)
	}
	if !nearly(view.Octane, 93.4) {
		t.Fatalf("octane of 30x95 and 20x91 = %v, want 93.4", view.Octane)
	}
}

func TestEachFuelingKeepsItsOwnLayerInOrder(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 95, []int{91, 95, 98}, 100)
	mustAdd(t, m, "truck-1", 95, 10)
	mustAdd(t, m, "truck-1", 91, 20)
	mustAdd(t, m, "truck-1", 98, 30)

	view := mustBlend(t, m, "truck-1")
	if len(view.Strata) != 3 {
		t.Fatalf("Blend returned %d layers, want 3", len(view.Strata))
	}
	wantGrades := []int{95, 91, 98}
	wantLiters := []float64{10, 20, 30}
	for i, layer := range view.Strata {
		if layer.Grade != wantGrades[i] || !nearly(layer.Liters, wantLiters[i]) {
			t.Fatalf("layer %d = %+v, want grade %d with %v liters", i, layer, wantGrades[i], wantLiters[i])
		}
		if i > 0 && layer.Seq <= view.Strata[i-1].Seq {
			t.Fatalf("layer %d sequence %d does not follow layer %d sequence %d", i, layer.Seq, i-1, view.Strata[i-1].Seq)
		}
	}
	if !nearly(view.Liters, 60) {
		t.Fatalf("stored volume = %v, want 60", view.Liters)
	}
	if !nearly(view.Octane, 5710.0/60.0) {
		t.Fatalf("octane = %v, want %v", view.Octane, 5710.0/60.0)
	}
	if !nearly(view.Required, 95) {
		t.Fatalf("view requirement = %v, want 95", view.Required)
	}
}

func TestOctaneIsVolumeWeighted(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 95, []int{91, 95, 98}, 100)
	mustAdd(t, m, "truck-1", 95, 40)
	mustAdd(t, m, "truck-1", 91, 40)

	if oct := mustOctane(t, m, "truck-1"); !nearly(oct, 93) {
		t.Fatalf("Octane of 40 liters of 95 and 40 liters of 91 = %v, want 93", oct)
	}
	view := mustBlend(t, m, "truck-1")
	if !nearly(view.Octane, 93) || !nearly(view.Liters, 80) {
		t.Fatalf("Blend = %+v, want 93 octane over 80 liters", view)
	}
}

func TestPowerFactorDropsByGapBucket(t *testing.T) {
	cases := []struct {
		required float64
		want     float64
	}{
		{required: 94, want: 0.75},
		{required: 95, want: 0.5},
		{required: 97, want: 0.25},
	}
	for _, tc := range cases {
		m := newMixer(t)
		mustRegister(t, m, "truck-1", tc.required, []int{91, 95, 98}, 100)
		mustAdd(t, m, "truck-1", 95, 40)
		mustAdd(t, m, "truck-1", 91, 40)
		if oct := mustOctane(t, m, "truck-1"); !nearly(oct, 93) {
			t.Fatalf("Octane before the factor check = %v, want 93", oct)
		}
		if factor := m.PowerFactor("truck-1"); !nearly(factor, tc.want) {
			t.Fatalf("PowerFactor for an octane of 93 against a requirement of %v = %v, want %v", tc.required, factor, tc.want)
		}
		if m.TowAllowed("truck-1") {
			t.Fatalf("TowAllowed for an octane of 93 against a requirement of %v reports true", tc.required)
		}
	}
}

func TestTowingBlockedWhileOctaneIsLow(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 97, []int{91, 98}, 60)
	mustAdd(t, m, "truck-1", 98, 30)
	mustAdd(t, m, "truck-1", 91, 10)

	if oct := mustOctane(t, m, "truck-1"); !nearly(oct, 96.25) {
		t.Fatalf("Octane of 30 liters of 98 and 10 liters of 91 = %v, want 96.25", oct)
	}
	if factor := m.PowerFactor("truck-1"); !nearly(factor, 0.75) {
		t.Fatalf("PowerFactor at 96.25 against 97 = %v, want 0.75", factor)
	}
	if m.TowAllowed("truck-1") {
		t.Fatal("TowAllowed at 96.25 against 97 reports true")
	}

	mustRegister(t, m, "truck-2", 95, []int{91, 95}, 60)
	mustAdd(t, m, "truck-2", 91, 20)
	if factor := m.PowerFactor("truck-2"); !nearly(factor, 0.25) {
		t.Fatalf("PowerFactor at 91 against 95 = %v, want 0.25 for a gap of four", factor)
	}
	if m.TowAllowed("truck-2") {
		t.Fatal("TowAllowed at 91 against 95 reports true")
	}
}

func TestHighGradeDoesNotCancelLowGrade(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 95, []int{91, 95, 98}, 100)
	mustAdd(t, m, "truck-1", 91, 20)
	mustAdd(t, m, "truck-1", 98, 60)

	view := mustBlend(t, m, "truck-1")
	if len(view.Strata) != 2 {
		t.Fatalf("Blend returned %d layers, want the low and the high layer", len(view.Strata))
	}
	if view.Strata[0].Grade != 91 || !nearly(view.Strata[0].Liters, 20) {
		t.Fatalf("first layer = %+v, want the 20 liter layer of 91 kept in place", view.Strata[0])
	}
	if view.Strata[1].Grade != 98 || !nearly(view.Strata[1].Liters, 60) {
		t.Fatalf("second layer = %+v, want the 60 liter layer of 98", view.Strata[1])
	}
	if !nearly(view.Octane, 96.25) {
		t.Fatalf("octane after topping up with 98 = %v, want 96.25 from the weighted blend", view.Octane)
	}
	if !nearly(view.Liters, 80) {
		t.Fatalf("stored volume after topping up = %v, want 80", view.Liters)
	}
	if factor := m.PowerFactor("truck-1"); !nearly(factor, 1) {
		t.Fatalf("PowerFactor = %v, want 1 for a blend above the requirement", factor)
	}
}

func TestDrainTakesEarliestLayerFirst(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 90, []int{91, 95, 98}, 60)
	mustAdd(t, m, "truck-1", 91, 10)
	mustAdd(t, m, "truck-1", 95, 10)

	drained, err := m.DrainFuel("truck-1", 4)
	if err != nil {
		t.Fatalf("DrainFuel(truck-1, 4) failed: %v", err)
	}
	if !nearly(drained, 4) {
		t.Fatalf("DrainFuel(truck-1, 4) drained %v, want 4", drained)
	}
	view := mustBlend(t, m, "truck-1")
	if len(view.Strata) != 2 {
		t.Fatalf("Blend after a partial drain returned %d layers, want 2", len(view.Strata))
	}
	if view.Strata[0].Grade != 91 || !nearly(view.Strata[0].Liters, 6) {
		t.Fatalf("first layer after draining 4 = %+v, want 6 liters of 91", view.Strata[0])
	}
	if view.Strata[1].Grade != 95 || !nearly(view.Strata[1].Liters, 10) {
		t.Fatalf("second layer after draining 4 = %+v, want the untouched 10 liters of 95", view.Strata[1])
	}
	if !nearly(view.Octane, 93.5) {
		t.Fatalf("octane after draining 4 = %v, want 93.5", view.Octane)
	}
	if log := m.FuelLog("truck-1"); len(log) != 2 {
		t.Fatalf("FuelLog after a drain holds %d records, want the 2 fuelings only", len(log))
	}

	drained, err = m.DrainFuel("truck-1", 8)
	if err != nil {
		t.Fatalf("DrainFuel(truck-1, 8) failed: %v", err)
	}
	if !nearly(drained, 8) {
		t.Fatalf("DrainFuel(truck-1, 8) drained %v, want 8", drained)
	}
	view = mustBlend(t, m, "truck-1")
	if len(view.Strata) != 1 || view.Strata[0].Grade != 95 || !nearly(view.Strata[0].Liters, 8) {
		t.Fatalf("Blend after draining the first layer = %+v, want a single 8 liter layer of 95", view)
	}
	if !nearly(view.Octane, 95) {
		t.Fatalf("octane after draining the low layer = %v, want 95", view.Octane)
	}
}

func TestDrainBeyondStockEmptiesTank(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 95, []int{91, 95, 98}, 60)
	mustAdd(t, m, "truck-1", 95, 15)

	drained, err := m.DrainFuel("truck-1", 40)
	if !errors.Is(err, impl.ErrDrainPartial) {
		t.Fatalf("DrainFuel past the stored volume error = %v, want ErrDrainPartial", err)
	}
	if !nearly(drained, 15) {
		t.Fatalf("DrainFuel past the stored volume drained %v, want the 15 liters that were there", drained)
	}
	view := mustBlend(t, m, "truck-1")
	if len(view.Strata) != 0 || view.Liters != 0 || view.Octane != 0 {
		t.Fatalf("Blend after emptying the tank = %+v, want an empty tank", view)
	}
	if oct := mustOctane(t, m, "truck-1"); oct != 0 {
		t.Fatalf("Octane after emptying the tank = %v, want 0", oct)
	}
	if stats := m.Stats(); stats.Strata != 0 || stats.Liters != 0 {
		t.Fatalf("Stats after emptying the tank = %+v, want no stored fuel", stats)
	}

	mustRegister(t, m, "truck-2", 95, []int{91}, 60)
	mustAdd(t, m, "truck-2", 91, 12)
	drained, err = m.DrainFuel("truck-2", 12)
	if err != nil {
		t.Fatalf("DrainFuel of exactly the stored volume failed: %v", err)
	}
	if !nearly(drained, 12) {
		t.Fatalf("DrainFuel of exactly the stored volume drained %v, want 12", drained)
	}
	if view := mustBlend(t, m, "truck-2"); len(view.Strata) != 0 || view.Liters != 0 {
		t.Fatalf("Blend after draining exactly the stored volume = %+v, want an empty tank", view)
	}
}

func TestFuelLogKeepsCallOrderAndTicks(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 95, []int{91, 95, 98}, 100)
	mustAdd(t, m, "truck-1", 91, 10)
	mustAdd(t, m, "truck-1", 95, 20)
	mustAdd(t, m, "truck-1", 98, 30)

	log := m.FuelLog("truck-1")
	if len(log) != 3 {
		t.Fatalf("FuelLog holds %d records, want 3", len(log))
	}
	wantGrades := []int{91, 95, 98}
	wantLiters := []float64{10, 20, 30}
	for i, rec := range log {
		if rec.Grade != wantGrades[i] || !nearly(rec.Liters, wantLiters[i]) {
			t.Fatalf("record %d = %+v, want grade %d with %v liters", i, rec, wantGrades[i], wantLiters[i])
		}
		if rec.Tick < 1 {
			t.Fatalf("record %d tick = %d, want a settlement tick of at least 1", i, rec.Tick)
		}
		if i > 0 && rec.Tick < log[i-1].Tick {
			t.Fatalf("record %d tick %d runs before record %d tick %d", i, rec.Tick, i-1, log[i-1].Tick)
		}
	}

	log[0].Liters = 999
	if again := m.FuelLog("truck-1"); !nearly(again[0].Liters, 10) {
		t.Fatalf("editing the returned log changed the stored record: %+v", again[0])
	}

	mustBlend(t, m, "truck-1")
	mustAdd(t, m, "truck-1", 95, 5)
	log = m.FuelLog("truck-1")
	if len(log) != 4 {
		t.Fatalf("FuelLog holds %d records after the fourth fueling, want 4", len(log))
	}
	if log[3].Grade != 95 || !nearly(log[3].Liters, 5) {
		t.Fatalf("fourth record = %+v, want grade 95 with 5 liters", log[3])
	}
	if log[3].Tick <= log[2].Tick {
		t.Fatalf("fourth record tick = %d, want a tick after the settled round of %d", log[3].Tick, log[2].Tick)
	}
	if stats := m.Stats(); stats.FuelEvents != 4 {
		t.Fatalf("Stats counts %d fueling records, want 4", stats.FuelEvents)
	}
}

func TestSnapshotRestoreKeepsOrderAndRejectsBadData(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 95, []int{91, 95, 98}, 100)
	mustAdd(t, m, "truck-1", 91, 10)
	mustAdd(t, m, "truck-1", 95, 20)
	mustAdd(t, m, "truck-1", 98, 30)

	before := mustBlend(t, m, "truck-1")
	octaneBefore := mustOctane(t, m, "truck-1")
	logBefore := m.FuelLog("truck-1")
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newMixer(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := mustBlend(t, restored, "truck-1")
	if len(after.Strata) != len(before.Strata) {
		t.Fatalf("restored tank holds %d layers, want %d", len(after.Strata), len(before.Strata))
	}
	for i := range before.Strata {
		if after.Strata[i] != before.Strata[i] {
			t.Fatalf("restored layer %d = %+v, want %+v", i, after.Strata[i], before.Strata[i])
		}
	}
	if !nearly(after.Liters, before.Liters) || !nearly(after.Octane, before.Octane) || !nearly(after.Required, before.Required) {
		t.Fatalf("restored blend = %+v, want %+v", after, before)
	}
	if oct := mustOctane(t, restored, "truck-1"); !nearly(oct, octaneBefore) {
		t.Fatalf("restored octane = %v, want %v", oct, octaneBefore)
	}
	logAfter := restored.FuelLog("truck-1")
	if len(logAfter) != len(logBefore) {
		t.Fatalf("restored log holds %d records, want %d", len(logAfter), len(logBefore))
	}
	for i := range logBefore {
		if logAfter[i] != logBefore[i] {
			t.Fatalf("restored record %d = %+v, want %+v", i, logAfter[i], logBefore[i])
		}
	}

	if err := m.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Restore of malformed data error = %v, want ErrSnapshotInvalid", err)
	}
	if oct := mustOctane(t, m, "truck-1"); !nearly(oct, octaneBefore) {
		t.Fatalf("octane after a rejected Restore = %v, want the untouched %v", oct, octaneBefore)
	}
	if log := m.FuelLog("truck-1"); len(log) != len(logBefore) {
		t.Fatalf("log after a rejected Restore holds %d records, want the untouched %d", len(log), len(logBefore))
	}
	live := mustBlend(t, m, "truck-1")
	if len(live.Strata) != len(before.Strata) || !nearly(live.Octane, before.Octane) {
		t.Fatalf("blend after a rejected Restore = %+v, want %+v", live, before)
	}
}

func TestConcurrentFuelingsSerializeUnderTankLimit(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 92, []int{95}, 60)

	const workers = 20
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	accepted, overflowed, failed := 0, 0, 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := m.AddFuel("truck-1", 95, 5)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				accepted++
			case errors.Is(err, impl.ErrTankOverflow):
				overflowed++
			default:
				failed++
			}
		}()
	}
	close(start)
	wg.Wait()

	if failed != 0 {
		t.Fatalf("%d concurrent fuelings failed for an unexpected reason, want only overflow rejections", failed)
	}
	if accepted != 12 || overflowed != 8 {
		t.Fatalf("concurrent fuelings accepted %d and rejected %d, want 12 accepted and 8 rejected by the tank limit", accepted, overflowed)
	}
	view := mustBlend(t, m, "truck-1")
	if !nearly(view.Liters, 60) {
		t.Fatalf("stored volume after concurrent fuelings = %v, want 60", view.Liters)
	}
	if len(view.Strata) != accepted {
		t.Fatalf("tank holds %d layers, want one layer per accepted fueling (%d)", len(view.Strata), accepted)
	}
	for i, layer := range view.Strata {
		if !nearly(layer.Liters, 5) || layer.Grade != 95 {
			t.Fatalf("layer %d after concurrent fuelings = %+v, want 5 liters of 95", i, layer)
		}
	}
	if !nearly(view.Octane, 95) {
		t.Fatalf("octane after concurrent fuelings = %v, want 95", view.Octane)
	}
	if stats := m.Stats(); stats.Strata != accepted || stats.FuelEvents != accepted || !nearly(stats.Liters, 60) {
		t.Fatalf("Stats after concurrent fuelings = %+v, want %d layers and records over 60 liters", stats, accepted)
	}
}

func TestRestoreIsRepeatableAndKeepsBlend(t *testing.T) {
	m := newMixer(t)
	mustRegister(t, m, "truck-1", 95, []int{91, 95}, 60)
	mustAdd(t, m, "truck-1", 91, 12)
	mustAdd(t, m, "truck-1", 95, 8)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	first := newMixer(t)
	if err := first.Restore(data); err != nil {
		t.Fatalf("first Restore failed: %v", err)
	}
	firstView := mustBlend(t, first, "truck-1")
	firstOctane := mustOctane(t, first, "truck-1")
	firstLog := first.FuelLog("truck-1")
	firstStats := first.Stats()

	second := newMixer(t)
	if err := second.Restore(data); err != nil {
		t.Fatalf("first Restore of the second mixer failed: %v", err)
	}
	if err := second.Restore(data); err != nil {
		t.Fatalf("repeated Restore of the same snapshot failed: %v", err)
	}
	secondView := mustBlend(t, second, "truck-1")
	if len(secondView.Strata) != len(firstView.Strata) {
		t.Fatalf("repeated Restore left %d layers, want %d", len(secondView.Strata), len(firstView.Strata))
	}
	for i := range firstView.Strata {
		if secondView.Strata[i] != firstView.Strata[i] {
			t.Fatalf("layer %d after a repeated Restore = %+v, want %+v", i, secondView.Strata[i], firstView.Strata[i])
		}
	}
	if !nearly(secondView.Liters, firstView.Liters) || !nearly(secondView.Octane, firstView.Octane) {
		t.Fatalf("blend after a repeated Restore = %+v, want %+v", secondView, firstView)
	}
	if oct := mustOctane(t, second, "truck-1"); !nearly(oct, firstOctane) {
		t.Fatalf("octane after a repeated Restore = %v, want %v", oct, firstOctane)
	}
	secondLog := second.FuelLog("truck-1")
	if len(secondLog) != len(firstLog) {
		t.Fatalf("log after a repeated Restore holds %d records, want %d", len(secondLog), len(firstLog))
	}
	for i := range firstLog {
		if secondLog[i] != firstLog[i] {
			t.Fatalf("record %d after a repeated Restore = %+v, want %+v", i, secondLog[i], firstLog[i])
		}
	}
	if stats := second.Stats(); stats != firstStats {
		t.Fatalf("Stats after a repeated Restore = %+v, want %+v", stats, firstStats)
	}

	other := newMixer(t)
	mustRegister(t, other, "truck-9", 98, []int{98}, 40)
	mustAdd(t, other, "truck-9", 98, 40)
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore over another vehicle failed: %v", err)
	}
	if _, err := other.Octane("truck-9"); !errors.Is(err, impl.ErrVehicleUnknown) {
		t.Fatalf("Octane of the replaced vehicle after Restore error = %v, want ErrVehicleUnknown", err)
	}
	if view := mustBlend(t, other, "truck-1"); !nearly(view.Octane, firstView.Octane) || len(view.Strata) != len(firstView.Strata) {
		t.Fatalf("blend after Restore over another vehicle = %+v, want %+v", view, firstView)
	}
}
