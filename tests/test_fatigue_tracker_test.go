package task

import (
	"errors"
	"math"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-10"
)

func newTracker(t *testing.T, zones []string) *impl.FatigueTracker {
	t.Helper()
	f := impl.NewFatigueTracker(impl.FatigueConfig{
		Zones:            zones,
		MaxIntegrity:     100,
		SwapLine:         30,
		AmplifyThreshold: 60,
		AmplifyScale:     1.5,
		FatigueCap:       100,
	})
	if f == nil {
		t.Fatal("NewFatigueTracker returned nil")
	}
	return f
}

func mustImpact(t *testing.T, f *impl.FatigueTracker, zone string, amount float64, tick int64) impl.ImpactResult {
	t.Helper()
	res, err := f.Impact(zone, amount, tick)
	if err != nil {
		t.Fatalf("Impact(%q, %v, %d) failed: %v", zone, amount, tick, err)
	}
	return res
}

func zoneValues(t *testing.T, f *impl.FatigueTracker, zone string) (float64, float64) {
	t.Helper()
	integrity, err := f.IntegrityOf(zone)
	if err != nil {
		t.Fatalf("IntegrityOf(%q) failed: %v", zone, err)
	}
	fatigue, err := f.FatigueOf(zone)
	if err != nil {
		t.Fatalf("FatigueOf(%q) failed: %v", zone, err)
	}
	return integrity, fatigue
}

func TestNewTrackerRegistersZonesAtFullIntegrity(t *testing.T) {
	f := newTracker(t, []string{"front-left", "rear-right"})

	integrity, fatigue := zoneValues(t, f, "front-left")
	if integrity != 100 {
		t.Fatalf("fresh zone integrity = %v, want 100", integrity)
	}
	if fatigue != 0 {
		t.Fatalf("fresh zone fatigue = %v, want 0", fatigue)
	}
	if scale := f.DamageScale("front-left"); scale != 1.0 {
		t.Fatalf("fresh zone damage scale = %v, want 1.0", scale)
	}
	canSwap, err := f.CanSwap("front-left")
	if err != nil {
		t.Fatalf("CanSwap on a registered zone failed: %v", err)
	}
	if canSwap {
		t.Fatal("a zone at full integrity must not be swappable")
	}

	stats := f.Stats()
	if stats.Zones != 2 || stats.Impacts != 0 || stats.Repairs != 0 || stats.Swaps != 0 || stats.Critical != 0 {
		t.Fatalf("fresh tracker Stats = %+v, want two zones and no activity", stats)
	}
	if stats.TotalIntegrity != 200 || stats.TotalFatigue != 0 {
		t.Fatalf("fresh tracker totals = %v/%v, want 200/0", stats.TotalIntegrity, stats.TotalFatigue)
	}
}

func TestUnknownZoneRejectedWithoutChange(t *testing.T) {
	f := newTracker(t, []string{"body"})

	if _, err := f.Impact("missing", 10, 1); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("Impact on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if err := f.RepairZone("missing", 10, 1); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("RepairZone on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if _, err := f.FatigueOf("missing"); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("FatigueOf on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if _, err := f.IntegrityOf("missing"); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("IntegrityOf on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if _, err := f.CanSwap("missing"); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("CanSwap on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if err := f.SwapSection("missing", 1); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("SwapSection on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if err := f.SetSwapLine("missing", 40); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("SetSwapLine on an unknown zone error = %v, want ErrZoneUnknown", err)
	}

	integrity, fatigue := zoneValues(t, f, "body")
	if integrity != 100 || fatigue != 0 {
		t.Fatalf("registered zone after unknown calls = %v/%v, want 100/0", integrity, fatigue)
	}
	stats := f.Stats()
	if stats.Zones != 1 || stats.Impacts != 0 || stats.Repairs != 0 || stats.Swaps != 0 {
		t.Fatalf("Stats after unknown calls = %+v, want one untouched zone", stats)
	}
}

func TestNonPositiveImpactIsIgnored(t *testing.T) {
	f := newTracker(t, []string{"body"})

	res, err := f.Impact("body", 0, 1)
	if err != nil {
		t.Fatalf("zero impact error = %v, want success", err)
	}
	if res.Applied != 0 {
		t.Fatalf("zero impact applied = %v, want 0", res.Applied)
	}
	res, err = f.Impact("body", -7, 2)
	if err != nil {
		t.Fatalf("negative impact error = %v, want success", err)
	}
	if res.Applied != 0 {
		t.Fatalf("negative impact applied = %v, want 0", res.Applied)
	}

	integrity, fatigue := zoneValues(t, f, "body")
	if integrity != 100 || fatigue != 0 {
		t.Fatalf("zone after invalid impacts = %v/%v, want 100/0", integrity, fatigue)
	}
	stats := f.Stats()
	if stats.Impacts != 0 {
		t.Fatalf("Stats after invalid impacts records %d impacts, want 0", stats.Impacts)
	}
}

func TestFatigueAccumulatesByDamageShare(t *testing.T) {
	f := newTracker(t, []string{"left", "right"})

	mustImpact(t, f, "left", 20, 1)
	mustImpact(t, f, "right", 4, 2)

	leftIntegrity, leftFatigue := zoneValues(t, f, "left")
	if leftIntegrity != 80 || leftFatigue != 20 {
		t.Fatalf("left zone after a 20 point impact = %v/%v, want 80/20", leftIntegrity, leftFatigue)
	}
	rightIntegrity, rightFatigue := zoneValues(t, f, "right")
	if rightIntegrity != 96 || rightFatigue != 4 {
		t.Fatalf("right zone after a 4 point impact = %v/%v, want 96/4", rightIntegrity, rightFatigue)
	}

	if err := f.RepairZone("left", 20, 3); err != nil {
		t.Fatalf("RepairZone failed: %v", err)
	}
	mustImpact(t, f, "left", 10, 4)

	leftIntegrity, leftFatigue = zoneValues(t, f, "left")
	if leftIntegrity != 90 || leftFatigue != 30 {
		t.Fatalf("left zone after repair and a 10 point impact = %v/%v, want 90/30", leftIntegrity, leftFatigue)
	}
}

func TestDamageScaleBelowAndAboveThreshold(t *testing.T) {
	f := newTracker(t, []string{"hood"})

	first := mustImpact(t, f, "hood", 25, 1)
	if first.Scale != 1.0 || first.Applied != 25 {
		t.Fatalf("first impact = scale %v applied %v, want 1.0/25", first.Scale, first.Applied)
	}
	second := mustImpact(t, f, "hood", 25, 2)
	if second.Scale != 1.0 || second.Applied != 25 {
		t.Fatalf("second impact = scale %v applied %v, want 1.0/25", second.Scale, second.Applied)
	}
	third := mustImpact(t, f, "hood", 25, 3)
	if third.Scale != 1.0 || third.Applied != 25 {
		t.Fatalf("third impact = scale %v applied %v, want 1.0/25", third.Scale, third.Applied)
	}

	integrity, fatigue := zoneValues(t, f, "hood")
	if integrity != 25 || fatigue != 75 {
		t.Fatalf("zone before the amplified impact = %v/%v, want 25/75", integrity, fatigue)
	}
	if scale := f.DamageScale("hood"); scale != 1.5 {
		t.Fatalf("damage scale above the threshold = %v, want 1.5", scale)
	}

	fourth := mustImpact(t, f, "hood", 10, 4)
	if fourth.Scale != 1.5 || fourth.Applied != 15 {
		t.Fatalf("amplified impact = scale %v applied %v, want 1.5/15", fourth.Scale, fourth.Applied)
	}
	if fourth.Integrity != 10 || fourth.Fatigue != 90 {
		t.Fatalf("amplified impact left %v/%v, want 10/90", fourth.Integrity, fourth.Fatigue)
	}
}

func TestFatigueCapStopsDamage(t *testing.T) {
	f := newTracker(t, []string{"hood"})

	res := mustImpact(t, f, "hood", 100, 1)
	if res.Applied != 100 || res.Integrity != 0 || res.Fatigue != 100 {
		t.Fatalf("impact that reaches the cap = applied %v integrity %v fatigue %v, want 100/0/100", res.Applied, res.Integrity, res.Fatigue)
	}

	if _, err := f.Impact("hood", 5, 2); !errors.Is(err, impl.ErrFatigueCap) {
		t.Fatalf("impact at the fatigue cap error = %v, want ErrFatigueCap", err)
	}
	integrity, fatigue := zoneValues(t, f, "hood")
	if integrity != 0 || fatigue != 100 {
		t.Fatalf("zone after a rejected capped impact = %v/%v, want 0/100", integrity, fatigue)
	}
	stats := f.Stats()
	if stats.Impacts != 1 {
		t.Fatalf("Stats records %d impacts, want 1", stats.Impacts)
	}
}

func TestRepairRestoresIntegrityOnlyAndRejectsFull(t *testing.T) {
	f := newTracker(t, []string{"door"})

	mustImpact(t, f, "door", 30, 1)
	if err := f.RepairZone("door", 15, 2); err != nil {
		t.Fatalf("RepairZone failed: %v", err)
	}
	integrity, fatigue := zoneValues(t, f, "door")
	if integrity != 85 || fatigue != 30 {
		t.Fatalf("zone after a partial repair = %v/%v, want 85/30", integrity, fatigue)
	}

	if err := f.RepairZone("door", 50, 3); err != nil {
		t.Fatalf("RepairZone that fills the zone failed: %v", err)
	}
	integrity, fatigue = zoneValues(t, f, "door")
	if integrity != 100 || fatigue != 30 {
		t.Fatalf("zone after a filling repair = %v/%v, want 100/30", integrity, fatigue)
	}

	if err := f.RepairZone("door", 5, 4); !errors.Is(err, impl.ErrZoneFull) {
		t.Fatalf("repair on a full zone error = %v, want ErrZoneFull", err)
	}
	integrity, fatigue = zoneValues(t, f, "door")
	if integrity != 100 || fatigue != 30 {
		t.Fatalf("zone after a rejected repair = %v/%v, want 100/30", integrity, fatigue)
	}
	if stats := f.Stats(); stats.Repairs != 2 {
		t.Fatalf("Stats records %d repairs, want 2", stats.Repairs)
	}
}

func TestCanSwapFollowsSwapLine(t *testing.T) {
	f := newTracker(t, []string{"door"})

	mustImpact(t, f, "door", 50, 1)
	integrity, fatigue := zoneValues(t, f, "door")
	if integrity != 50 || fatigue != 50 {
		t.Fatalf("zone after a 50 point impact = %v/%v, want 50/50", integrity, fatigue)
	}
	canSwap, err := f.CanSwap("door")
	if err != nil {
		t.Fatalf("CanSwap failed: %v", err)
	}
	if canSwap {
		t.Fatal("CanSwap reports true above the swap line")
	}

	mustImpact(t, f, "door", 25, 2)
	integrity, fatigue = zoneValues(t, f, "door")
	if integrity != 25 || fatigue != 75 {
		t.Fatalf("zone after crossing the swap line = %v/%v, want 25/75", integrity, fatigue)
	}
	canSwap, err = f.CanSwap("door")
	if err != nil {
		t.Fatalf("CanSwap failed: %v", err)
	}
	if !canSwap {
		t.Fatal("CanSwap reports false below the swap line")
	}
}

func TestSwapBelowLineClearsFatigue(t *testing.T) {
	f := newTracker(t, []string{"door"})

	mustImpact(t, f, "door", 80, 1)
	integrity, fatigue := zoneValues(t, f, "door")
	if integrity != 20 || fatigue != 80 {
		t.Fatalf("zone before the swap = %v/%v, want 20/80", integrity, fatigue)
	}
	canSwap, err := f.CanSwap("door")
	if err != nil {
		t.Fatalf("CanSwap failed: %v", err)
	}
	if !canSwap {
		t.Fatal("CanSwap reports false below the swap line")
	}

	if err := f.SwapSection("door", 5); err != nil {
		t.Fatalf("SwapSection below the line failed: %v", err)
	}
	fatigue, err = f.FatigueOf("door")
	if err != nil {
		t.Fatalf("FatigueOf failed: %v", err)
	}
	if fatigue != 0 {
		t.Fatalf("fatigue after a section swap = %v, want 0", fatigue)
	}
	if stats := f.Stats(); stats.Swaps != 1 {
		t.Fatalf("Stats records %d swaps, want 1", stats.Swaps)
	}
}

func TestSwapRejectsAboveLineAndLocksSameTick(t *testing.T) {
	f := newTracker(t, []string{"door"})

	mustImpact(t, f, "door", 50, 1)
	if err := f.SwapSection("door", 10); !errors.Is(err, impl.ErrSwapLine) {
		t.Fatalf("swap above the line error = %v, want ErrSwapLine", err)
	}
	integrity, fatigue := zoneValues(t, f, "door")
	if integrity != 50 || fatigue != 50 {
		t.Fatalf("zone after a rejected swap = %v/%v, want 50/50", integrity, fatigue)
	}

	mustImpact(t, f, "door", 25, 2)
	if err := f.SwapSection("door", 10); err != nil {
		t.Fatalf("SwapSection below the line failed: %v", err)
	}
	if err := f.SwapSection("door", 10); !errors.Is(err, impl.ErrSectionLocked) {
		t.Fatalf("second swap in the same tick error = %v, want ErrSectionLocked", err)
	}
	if err := f.SwapSection("door", 11); !errors.Is(err, impl.ErrSwapLine) {
		t.Fatalf("swap on the next tick above the line error = %v, want ErrSwapLine", err)
	}
	if stats := f.Stats(); stats.Swaps != 1 {
		t.Fatalf("Stats records %d swaps, want 1", stats.Swaps)
	}
}

func TestSetSwapLineRangeKeepsFatigue(t *testing.T) {
	f := newTracker(t, []string{"door"})

	mustImpact(t, f, "door", 20, 1)
	if err := f.SetSwapLine("door", 50); err != nil {
		t.Fatalf("SetSwapLine failed: %v", err)
	}
	integrity, fatigue := zoneValues(t, f, "door")
	if integrity != 80 || fatigue != 20 {
		t.Fatalf("zone after moving the swap line = %v/%v, want 80/20", integrity, fatigue)
	}

	if err := f.SetSwapLine("door", 0); !errors.Is(err, impl.ErrSwapLine) {
		t.Fatalf("SetSwapLine with a zero line error = %v, want ErrSwapLine", err)
	}
	if err := f.SetSwapLine("door", -5); !errors.Is(err, impl.ErrSwapLine) {
		t.Fatalf("SetSwapLine with a negative line error = %v, want ErrSwapLine", err)
	}
	if err := f.SetSwapLine("door", 101); !errors.Is(err, impl.ErrSwapLine) {
		t.Fatalf("SetSwapLine above full integrity error = %v, want ErrSwapLine", err)
	}

	mustImpact(t, f, "door", 45, 2)
	integrity, fatigue = zoneValues(t, f, "door")
	if integrity != 35 || fatigue != 65 {
		t.Fatalf("zone after the second impact = %v/%v, want 35/65", integrity, fatigue)
	}
	canSwap, err := f.CanSwap("door")
	if err != nil {
		t.Fatalf("CanSwap failed: %v", err)
	}
	if !canSwap {
		t.Fatal("CanSwap reports false against the adjusted swap line")
	}
}

func TestSnapshotRestoreContinuesIdentically(t *testing.T) {
	f := newTracker(t, []string{"body"})

	mustImpact(t, f, "body", 25, 1)
	if err := f.RepairZone("body", 10, 2); err != nil {
		t.Fatalf("RepairZone failed: %v", err)
	}
	integrity, fatigue := zoneValues(t, f, "body")
	if integrity != 85 || fatigue != 25 {
		t.Fatalf("zone before the snapshot = %v/%v, want 85/25", integrity, fatigue)
	}

	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newTracker(t, []string{"other"})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.FatigueOf("other"); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("stale zone after Restore error = %v, want ErrZoneUnknown", err)
	}
	restoredIntegrity, restoredFatigue := zoneValues(t, restored, "body")
	if restoredIntegrity != 85 || restoredFatigue != 25 {
		t.Fatalf("restored zone = %v/%v, want 85/25", restoredIntegrity, restoredFatigue)
	}

	original := mustImpact(t, f, "body", 40, 7)
	resumed := mustImpact(t, restored, "body", 40, 7)
	if original != resumed {
		t.Fatalf("impact after Restore = %+v, want the uninterrupted result %+v", resumed, original)
	}
	if resumed.Applied != 40 || resumed.Scale != 1.0 {
		t.Fatalf("resumed impact = scale %v applied %v, want 1.0/40", resumed.Scale, resumed.Applied)
	}
}

func TestSnapshotRestoresCapAndSwapLine(t *testing.T) {
	original := impl.NewFatigueTracker(impl.FatigueConfig{
		Zones:            []string{"hood"},
		MaxIntegrity:     100,
		SwapLine:         30,
		AmplifyThreshold: 60,
		AmplifyScale:     1.5,
		FatigueCap:       100,
	})
	if err := original.SetSwapLine("hood", 45); err != nil {
		t.Fatalf("SetSwapLine failed: %v", err)
	}
	mustImpact(t, original, "hood", 70, 1)
	data, err := original.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := impl.NewFatigueTracker(impl.FatigueConfig{
		Zones:            []string{"hood"},
		MaxIntegrity:     100,
		SwapLine:         10,
		AmplifyThreshold: 500,
		AmplifyScale:     3.0,
		FatigueCap:       20,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	integrity, fatigue := zoneValues(t, restored, "hood")
	if integrity != 30 || fatigue != 70 {
		t.Fatalf("restored zone = %v/%v, want 30/70", integrity, fatigue)
	}
	canSwap, err := restored.CanSwap("hood")
	if err != nil {
		t.Fatalf("CanSwap failed: %v", err)
	}
	if !canSwap {
		t.Fatal("restored swap line did not survive Restore")
	}
	if scale := restored.DamageScale("hood"); scale != 1.5 {
		t.Fatalf("restored damage scale = %v, want 1.5", scale)
	}

	res := mustImpact(t, restored, "hood", 10, 2)
	if res.Scale != 1.5 || res.Applied != 15 {
		t.Fatalf("impact after Restore = scale %v applied %v, want 1.5/15", res.Scale, res.Applied)
	}
	if res.Integrity != 15 || res.Fatigue != 85 {
		t.Fatalf("impact after Restore left %v/%v, want 15/85", res.Integrity, res.Fatigue)
	}
}

func TestInvalidSnapshotLeavesStateUntouched(t *testing.T) {
	f := newTracker(t, []string{"body"})
	mustImpact(t, f, "body", 25, 1)

	if err := f.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := f.Restore([]byte("{}")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty document error = %v, want ErrInvalidSnapshot", err)
	}

	integrity, fatigue := zoneValues(t, f, "body")
	if integrity != 75 || fatigue != 25 {
		t.Fatalf("zone after rejected restores = %v/%v, want 75/25", integrity, fatigue)
	}
	stats := f.Stats()
	if stats.Zones != 1 || stats.Impacts != 1 {
		t.Fatalf("Stats after rejected restores = %+v, want one zone and one impact", stats)
	}
}

func TestConcurrentStatsSeeWholeZone(t *testing.T) {
	f := impl.NewFatigueTracker(impl.FatigueConfig{
		Zones:            []string{"chassis"},
		MaxIntegrity:     100,
		SwapLine:         30,
		AmplifyThreshold: 1000,
		AmplifyScale:     1.5,
		FatigueCap:       100,
	})

	const writers = 8
	const readers = 4
	const reads = 500
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := f.Impact("chassis", 5, 1); err != nil {
				t.Errorf("concurrent Impact failed: %v", err)
			}
		}()
	}
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < reads; j++ {
				stats := f.Stats()
				if stats.Zones != 1 {
					t.Errorf("Stats during updates reports %d zones, want 1", stats.Zones)
					return
				}
				if stats.TotalIntegrity < 0 || stats.TotalIntegrity > 100 || stats.TotalFatigue < 0 || stats.TotalFatigue > 100 {
					t.Errorf("Stats during updates reports integrity %v fatigue %v, want both within 0..100", stats.TotalIntegrity, stats.TotalFatigue)
					return
				}
				if math.Abs(stats.TotalIntegrity+stats.TotalFatigue-100) > 1e-9 {
					t.Errorf("Stats observed a half update: integrity %v fatigue %v", stats.TotalIntegrity, stats.TotalFatigue)
					return
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	wg.Wait()

	integrity, fatigue := zoneValues(t, f, "chassis")
	if integrity != 60 || fatigue != 40 {
		t.Fatalf("zone after concurrent impacts = %v/%v, want 60/40", integrity, fatigue)
	}
	if stats := f.Stats(); stats.Impacts != writers {
		t.Fatalf("Stats records %d impacts, want %d", stats.Impacts, writers)
	}
}
