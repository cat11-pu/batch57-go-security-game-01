package task

import (
	"errors"
	"math"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-04"
)

func newSeal(t *testing.T, fuel, bias float64) *impl.FuelLeakSeal {
	t.Helper()
	f := impl.NewFuelLeakSeal(fuel, bias)
	if f == nil {
		t.Fatal("NewFuelLeakSeal returned nil")
	}
	return f
}

func mustAddSite(t *testing.T, f *impl.FuelLeakSeal, siteID string, rate float64) {
	t.Helper()
	if err := f.AddLeakSite(siteID, rate); err != nil {
		t.Fatalf("AddLeakSite(%q, %v) failed: %v", siteID, rate, err)
	}
}

func mustPatch(t *testing.T, f *impl.FuelLeakSeal, siteID string, life int64) impl.Patch {
	t.Helper()
	p, err := f.ApplyPatch(siteID, life)
	if err != nil {
		t.Fatalf("ApplyPatch(%q, %d) failed: %v", siteID, life, err)
	}
	if p.PatchID == "" {
		t.Fatalf("ApplyPatch(%q, %d) returned an empty patch number", siteID, life)
	}
	return p
}

func mustTick(t *testing.T, f *impl.FuelLeakSeal, ticks int64) impl.LeakReport {
	t.Helper()
	rep, err := f.TickLeak(ticks)
	if err != nil {
		t.Fatalf("TickLeak(%d) failed: %v", ticks, err)
	}
	return rep
}

func TestAddLeakSiteUpdatesWithoutDuplicating(t *testing.T) {
	f := newSeal(t, 100, 0)
	mustAddSite(t, f, "s1", 2)
	mustAddSite(t, f, "s1", 5)
	if stats := f.Stats(); stats.Sites != 1 {
		t.Fatalf("Stats after re-registering s1 = %+v, want one leak site", stats)
	}
	site, ok := f.SiteOf("s1")
	if !ok {
		t.Fatal("SiteOf(s1) reports no site after registration")
	}
	if site.RatePerTick != 5 || site.Wear != 0 {
		t.Fatalf("site after re-registration = %+v, want rate 5 and no wear", site)
	}
	rep := mustTick(t, f, 3)
	if rep.Leaked != 15 || rep.FuelAfter != 85 {
		t.Fatalf("three ticks = %+v, want 15 leaked from 100 leaving 85", rep)
	}
}

func TestAddLeakSiteRejectsMalformedInput(t *testing.T) {
	f := newSeal(t, 100, 0)
	if err := f.AddLeakSite("", 1); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("AddLeakSite with a blank site number error = %v, want ErrInvalidInput", err)
	}
	if err := f.AddLeakSite("s1", -0.5); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("AddLeakSite with a negative rate error = %v, want ErrInvalidInput", err)
	}
	if err := f.AddLeakSite("s1", math.NaN()); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("AddLeakSite with a NaN rate error = %v, want ErrInvalidInput", err)
	}
	if stats := f.Stats(); stats.Sites != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want no leak sites", stats)
	}
	if err := f.SetRoughness(-1); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("SetRoughness with a negative level error = %v, want ErrInvalidInput", err)
	}
	if _, err := f.TickLeak(-1); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("TickLeak with a negative tick count error = %v, want ErrInvalidInput", err)
	}
}

func TestTickLeakAtZeroRoughnessSumsBaseRates(t *testing.T) {
	f := newSeal(t, 100, 0)
	mustAddSite(t, f, "s1", 1.5)
	mustAddSite(t, f, "s2", 2.5)
	rep := mustTick(t, f, 2)
	if rep.Ticks != 2 || rep.FuelBefore != 100 || rep.FuelAfter != 92 || rep.Leaked != 8 {
		t.Fatalf("report = %+v, want two ticks leaking 8 from 100 down to 92", rep)
	}
	if rep.SiteLeaks["s1"] != 3 || rep.SiteLeaks["s2"] != 5 {
		t.Fatalf("per-site loss = %v, want s1 3 and s2 5", rep.SiteLeaks)
	}
}

func TestRoughnessRaisesLeakMonotonically(t *testing.T) {
	leakAt := func(level float64) float64 {
		f := newSeal(t, 100, 0)
		mustAddSite(t, f, "s1", 2)
		if err := f.SetRoughness(level); err != nil {
			t.Fatalf("SetRoughness(%v) failed: %v", level, err)
		}
		return mustTick(t, f, 1).Leaked
	}
	flat := leakAt(0)
	light := leakAt(1)
	heavy := leakAt(3)
	if flat != 2 {
		t.Fatalf("leak at roughness 0 = %v, want the base rate 2", flat)
	}
	if light <= flat {
		t.Fatalf("leak at roughness 1 = %v, want more than the flat leak %v", light, flat)
	}
	if heavy <= light {
		t.Fatalf("leak at roughness 3 = %v, want more than at roughness 1 (%v)", heavy, light)
	}
}

func TestApplyPatchTwiceKeepsFirstPatch(t *testing.T) {
	f := newSeal(t, 100, 0)
	mustAddSite(t, f, "s1", 2)
	first := mustPatch(t, f, "s1", 5)
	if _, err := f.ApplyPatch("s1", 2); !errors.Is(err, impl.ErrPatchOccupied) {
		t.Fatalf("second ApplyPatch error = %v, want ErrPatchOccupied", err)
	}
	stored, ok := f.PatchOf(first.PatchID)
	if !ok {
		t.Fatalf("PatchOf(%q) reports no patch", first.PatchID)
	}
	if stored.State != impl.PatchActive || stored.LifeTicks != 5 || stored.RemainingTicks != 5 {
		t.Fatalf("stored patch = %+v, want the untouched patch with five ticks left", stored)
	}
	if stats := f.Stats(); stats.ActivePatches != 1 || stats.Patches != 1 {
		t.Fatalf("Stats after the rejected patch = %+v, want a single effective patch", stats)
	}
	if rep := mustTick(t, f, 3); rep.Leaked != 0 || rep.FuelAfter != 100 {
		t.Fatalf("three ticks under one patch = %+v, want the site sealed", rep)
	}
}

func TestPatchSealsSiteImmediately(t *testing.T) {
	f := newSeal(t, 100, 0)
	mustAddSite(t, f, "s1", 2)
	mustAddSite(t, f, "s2", 3)
	p := mustPatch(t, f, "s1", 5)
	if p.SiteID != "s1" || p.State != impl.PatchActive || p.RemainingTicks != 5 {
		t.Fatalf("patch = %+v, want an effective patch on s1 with five ticks left", p)
	}
	rep := mustTick(t, f, 4)
	if rep.Leaked != 12 || rep.FuelAfter != 88 {
		t.Fatalf("four ticks = %+v, want only s2 leaking 12", rep)
	}
	if rep.SiteLeaks["s1"] != 0 || rep.SiteLeaks["s2"] != 12 {
		t.Fatalf("per-site loss = %v, want s1 sealed and s2 at 12", rep.SiteLeaks)
	}
}

func TestPatchExpiryRestoresRateWithWear(t *testing.T) {
	f := newSeal(t, 100, 0)
	mustAddSite(t, f, "s1", 2)
	p := mustPatch(t, f, "s1", 3)
	if rep := mustTick(t, f, 2); rep.Leaked != 0 {
		t.Fatalf("loss during the first two sealed ticks = %v, want 0", rep.Leaked)
	}
	_ = mustTick(t, f, 1) // the last tick of the patch is deliberately left unasserted
	expired, ok := f.PatchOf(p.PatchID)
	if !ok || expired.State != impl.PatchExpired || expired.RemainingTicks != 0 {
		t.Fatalf("patch after its last tick = %+v/%v, want an expired patch with no life left", expired, ok)
	}
	site, ok := f.SiteOf("s1")
	if !ok || site.RatePerTick != 2+impl.WearPerExpiry || site.Wear != impl.WearPerExpiry {
		t.Fatalf("site after expiry = %+v/%v, want rate %v with one wear step", site, ok, 2+impl.WearPerExpiry)
	}
	if stats := f.Stats(); stats.ActivePatches != 0 || stats.ExpiredPatches != 1 || stats.TotalWear != impl.WearPerExpiry {
		t.Fatalf("Stats after expiry = %+v, want one expired patch and one wear step", stats)
	}
	if rep := mustTick(t, f, 1); rep.Leaked != 2+impl.WearPerExpiry {
		t.Fatalf("loss after expiry = %v, want %v", rep.Leaked, 2+impl.WearPerExpiry)
	}
}

func TestRemovePatchAfterExpiryIsRejected(t *testing.T) {
	f := newSeal(t, 100, 0)
	mustAddSite(t, f, "s1", 2)
	p := mustPatch(t, f, "s1", 1)
	_ = mustTick(t, f, 1) // the single sealed tick is deliberately left unasserted
	if err := f.RemovePatch(p.PatchID); !errors.Is(err, impl.ErrPatchExpired) {
		t.Fatalf("RemovePatch on the expired patch error = %v, want ErrPatchExpired", err)
	}
	site, ok := f.SiteOf("s1")
	if !ok || site.RatePerTick != 2+impl.WearPerExpiry {
		t.Fatalf("site after the rejected removal = %+v/%v, want rate %v", site, ok, 2+impl.WearPerExpiry)
	}
	if rep := mustTick(t, f, 1); rep.Leaked != 2+impl.WearPerExpiry {
		t.Fatalf("loss after the rejected removal = %v, want no extra wear", rep.Leaked)
	}
	if err := f.RemovePatch("patch-ghost"); !errors.Is(err, impl.ErrLeakUnknown) {
		t.Fatalf("RemovePatch on an unknown patch error = %v, want ErrLeakUnknown", err)
	}
}

func TestPatchAndTowLoadAreMutuallyExclusive(t *testing.T) {
	f := newSeal(t, 100, 0)
	mustAddSite(t, f, "s1", 2)
	p := mustPatch(t, f, "s1", 5)
	if err := f.SetTowLoad(3); !errors.Is(err, impl.ErrTowDenied) {
		t.Fatalf("SetTowLoad under a patch error = %v, want ErrTowDenied", err)
	}
	if stats := f.Stats(); stats.TowLoad != 0 {
		t.Fatalf("tow load after the rejected setting = %v, want 0", stats.TowLoad)
	}
	if err := f.SetTowLoad(0); err != nil {
		t.Fatalf("SetTowLoad(0) under a patch failed: %v", err)
	}

	towing := newSeal(t, 100, 0)
	mustAddSite(t, towing, "s1", 2)
	if err := towing.SetTowLoad(2); err != nil {
		t.Fatalf("SetTowLoad(2) without a patch failed: %v", err)
	}
	if _, err := towing.ApplyPatch("s1", 5); !errors.Is(err, impl.ErrTowDenied) {
		t.Fatalf("ApplyPatch under a tow load error = %v, want ErrTowDenied", err)
	}

	if err := f.RemovePatch(p.PatchID); err != nil {
		t.Fatalf("RemovePatch failed: %v", err)
	}
	if err := f.SetTowLoad(3); err != nil {
		t.Fatalf("SetTowLoad after the patch was taken off failed: %v", err)
	}
	if stats := f.Stats(); stats.TowLoad != 3 || stats.ActivePatches != 0 {
		t.Fatalf("Stats after hitching = %+v, want load 3 and no effective patch", stats)
	}
}

func TestMultiTickMatchesSingleTicks(t *testing.T) {
	build := func() *impl.FuelLeakSeal {
		f := newSeal(t, 100, 0)
		mustAddSite(t, f, "s1", 2)
		mustAddSite(t, f, "s2", 1)
		mustPatch(t, f, "s1", 10)
		if err := f.SetRoughness(2); err != nil {
			t.Fatalf("SetRoughness(2) failed: %v", err)
		}
		return f
	}
	whole := build()
	single := build()
	wholeRep := mustTick(t, whole, 5)
	var stepLeaked float64
	var stepSiteLoss float64
	for i := 0; i < 5; i++ {
		rep := mustTick(t, single, 1)
		stepLeaked += rep.Leaked
		stepSiteLoss += rep.SiteLeaks["s2"]
	}
	if wholeRep.Leaked != stepLeaked {
		t.Fatalf("five ticks at once leaked %v, tick by tick leaked %v", wholeRep.Leaked, stepLeaked)
	}
	if whole.Stats().Fuel != single.Stats().Fuel {
		t.Fatalf("five ticks at once left %v, tick by tick left %v", whole.Stats().Fuel, single.Stats().Fuel)
	}
	if wholeRep.SiteLeaks["s2"] != stepSiteLoss {
		t.Fatalf("site s2 lost %v at once, tick by tick lost %v", wholeRep.SiteLeaks["s2"], stepSiteLoss)
	}
	if wholeRep.Leaked <= 0 {
		t.Fatalf("five ticks leaked %v, want a positive loss from the open site", wholeRep.Leaked)
	}
}

func TestFuelStopsAtZero(t *testing.T) {
	f := newSeal(t, 3, 0)
	mustAddSite(t, f, "s1", 2)
	if err := f.SetRoughness(1); err != nil {
		t.Fatalf("SetRoughness(1) failed: %v", err)
	}
	rep := mustTick(t, f, 3)
	if rep.FuelBefore != 3 || rep.FuelAfter != 0 || rep.Leaked != 3 {
		t.Fatalf("report = %+v, want the tank emptied exactly to zero", rep)
	}
	var attributed float64
	for _, amount := range rep.SiteLeaks {
		attributed += amount
	}
	if attributed != 3 {
		t.Fatalf("per-site loss adds up to %v, want 3", attributed)
	}
	empty := mustTick(t, f, 2)
	if empty.Leaked != 0 || empty.FuelAfter != 0 {
		t.Fatalf("report on an empty tank = %+v, want no further loss", empty)
	}
}

func TestUnknownLeakSiteRejected(t *testing.T) {
	f := newSeal(t, 100, 0)
	mustAddSite(t, f, "s1", 1)
	if _, err := f.ApplyPatch("ghost", 3); !errors.Is(err, impl.ErrLeakUnknown) {
		t.Fatalf("ApplyPatch on an unknown site error = %v, want ErrLeakUnknown", err)
	}
	if err := f.RemovePatch("patch-ghost"); !errors.Is(err, impl.ErrLeakUnknown) {
		t.Fatalf("RemovePatch on an unknown patch error = %v, want ErrLeakUnknown", err)
	}
	if stats := f.Stats(); stats.Sites != 1 || stats.ActivePatches != 0 || stats.Patches != 0 {
		t.Fatalf("Stats after the rejected calls = %+v, want the untouched single site", stats)
	}
}

func TestGaugeReadingAndCalibration(t *testing.T) {
	f := newSeal(t, 10, 5)
	reading, err := f.ReadGauge()
	if !errors.Is(err, impl.ErrGaugeDrift) {
		t.Fatalf("ReadGauge before calibration error = %v, want ErrGaugeDrift", err)
	}
	if reading != 5 {
		t.Fatalf("gauge reading before calibration = %v, want 10-5 = 5", reading)
	}
	if err := f.CalibrateGauge(); err != nil {
		t.Fatalf("CalibrateGauge failed: %v", err)
	}
	reading, err = f.ReadGauge()
	if err != nil {
		t.Fatalf("ReadGauge after calibration failed: %v", err)
	}
	if reading != 5 {
		t.Fatalf("gauge reading after calibration = %v, want 5", reading)
	}
	if err := f.CalibrateGauge(); err != nil {
		t.Fatalf("repeated CalibrateGauge failed: %v", err)
	}
	reading, err = f.ReadGauge()
	if err != nil || reading != 5 {
		t.Fatalf("gauge reading after repeated calibration = %v/%v, want 5 with no drift", reading, err)
	}
	if stats := f.Stats(); !stats.Calibrated || stats.GaugeBias != 5 {
		t.Fatalf("Stats after calibration = %+v, want a calibrated gauge with bias 5", stats)
	}

	low := newSeal(t, 2, 5)
	if err := low.CalibrateGauge(); err != nil {
		t.Fatalf("CalibrateGauge on the low tank failed: %v", err)
	}
	reading, err = low.ReadGauge()
	if err != nil || reading != -3 {
		t.Fatalf("gauge reading of a low tank = %v/%v, want -3 without clamping", reading, err)
	}
}

func TestSnapshotRestoreContinuesIdentically(t *testing.T) {
	f := newSeal(t, 100, 2.5)
	mustAddSite(t, f, "s1", 2)
	mustAddSite(t, f, "s2", 1.5)
	if err := f.SetRoughness(1); err != nil {
		t.Fatalf("SetRoughness(1) failed: %v", err)
	}
	p := mustPatch(t, f, "s1", 6)
	_ = mustTick(t, f, 2)

	data, err := f.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes, %v, want a non-empty payload", len(data), err)
	}
	clone := newSeal(t, 1, 0)
	if err := clone.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	originalStats := f.Stats()
	cloneStats := clone.Stats()
	if cloneStats.Fuel != originalStats.Fuel ||
		cloneStats.GaugeBias != originalStats.GaugeBias ||
		cloneStats.Roughness != originalStats.Roughness ||
		cloneStats.Sites != originalStats.Sites ||
		cloneStats.ActivePatches != originalStats.ActivePatches ||
		cloneStats.Patches != originalStats.Patches ||
		cloneStats.TotalWear != originalStats.TotalWear {
		t.Fatalf("restored stats = %+v, want %+v", cloneStats, originalStats)
	}
	clonePatch, ok := clone.PatchOf(p.PatchID)
	if !ok || clonePatch.SiteID != "s1" || clonePatch.RemainingTicks != 4 {
		t.Fatalf("restored patch = %+v/%v, want four ticks left on s1", clonePatch, ok)
	}
	whole := mustTick(t, f, 3)
	restored := mustTick(t, clone, 3)
	if whole.Leaked != restored.Leaked || whole.FuelAfter != restored.FuelAfter {
		t.Fatalf("continuation leaked %v and left %v, restored run leaked %v and left %v",
			whole.Leaked, whole.FuelAfter, restored.Leaked, restored.FuelAfter)
	}

	towing := newSeal(t, 50, 4)
	mustAddSite(t, towing, "s3", 1)
	if err := towing.SetTowLoad(2.5); err != nil {
		t.Fatalf("SetTowLoad(2.5) failed: %v", err)
	}
	if err := towing.SetRoughness(2); err != nil {
		t.Fatalf("SetRoughness(2) failed: %v", err)
	}
	if err := towing.CalibrateGauge(); err != nil {
		t.Fatalf("CalibrateGauge failed: %v", err)
	}
	towData, err := towing.Snapshot()
	if err != nil || len(towData) == 0 {
		t.Fatalf("Snapshot of the hitching tank = %d bytes, %v", len(towData), err)
	}
	copied := newSeal(t, 9, 9)
	if err := copied.Restore(towData); err != nil {
		t.Fatalf("Restore of the hitching tank failed: %v", err)
	}
	if stats := copied.Stats(); stats.Fuel != 50 || stats.TowLoad != 2.5 || !stats.Calibrated || stats.Roughness != 2 {
		t.Fatalf("restored hitching stats = %+v, want fuel 50, load 2.5, calibrated and roughness 2", stats)
	}
	if reading, err := copied.ReadGauge(); err != nil || reading != 46 {
		t.Fatalf("gauge reading of the restored hitching tank = %v/%v, want 46", reading, err)
	}

	before := copied.Stats()
	if err := copied.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Restore of malformed data error = %v, want ErrSnapshotInvalid", err)
	}
	if err := copied.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Restore of a snapshot with an unknown version error = %v, want ErrSnapshotInvalid", err)
	}
	if after := copied.Stats(); after != before {
		t.Fatalf("state after rejected restores = %+v, want the untouched %+v", after, before)
	}
}

func TestConcurrentReadersSeeConsistentState(t *testing.T) {
	f := newSeal(t, 1000, 0)
	mustAddSite(t, f, "s1", 2)
	mustAddSite(t, f, "s2", 1)
	mustPatch(t, f, "s1", 1000)
	if err := f.SetRoughness(1); err != nil {
		t.Fatalf("SetRoughness(1) failed: %v", err)
	}

	const readers = 6
	const loops = 100
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lastFuel := float64(1000)
			for j := 0; j < loops; j++ {
				stats := f.Stats()
				if stats.ActivePatches != 1 {
					t.Errorf("observed %d effective patches, want exactly one", stats.ActivePatches)
				}
				if stats.SealedSites != 1 {
					t.Errorf("observed %d sealed sites, want exactly one", stats.SealedSites)
				}
				if stats.TowLoad != 0 {
					t.Errorf("observed tow load %v while a patch is effective", stats.TowLoad)
				}
				if stats.Fuel > lastFuel {
					t.Errorf("fuel moved up from %v to %v", lastFuel, stats.Fuel)
				}
				if stats.Fuel < 0 || stats.Fuel > 1000 {
					t.Errorf("observed impossible fuel %v", stats.Fuel)
				}
				lastFuel = stats.Fuel
				runtime.Gosched()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for j := 0; j < loops; j++ {
			if err := f.SetTowLoad(2); !errors.Is(err, impl.ErrTowDenied) {
				t.Errorf("SetTowLoad under a patch error = %v, want ErrTowDenied", err)
			}
			if _, err := f.TickLeak(1); err != nil {
				t.Errorf("TickLeak failed: %v", err)
			}
		}
	}()
	close(start)
	wg.Wait()

	if fuel := f.Stats().Fuel; fuel <= 0 || fuel >= 1000 {
		t.Fatalf("fuel after the concurrent run = %v, want a positive loss without an empty tank", fuel)
	}
}
