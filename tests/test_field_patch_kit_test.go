package task

import (
	"errors"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-08"
)

func newKit(t *testing.T, patchLife int) *impl.FieldPatchKit {
	t.Helper()
	k := impl.NewFieldPatchKit(patchLife)
	if k == nil {
		t.Fatal("NewFieldPatchKit returned nil")
	}
	return k
}

func mustRegisterZone(t *testing.T, k *impl.FieldPatchKit, zoneID string, integrity int) {
	t.Helper()
	if err := k.RegisterZone(zoneID, integrity); err != nil {
		t.Fatalf("RegisterZone(%q, %d) failed: %v", zoneID, integrity, err)
	}
}

func mustApplyPatch(t *testing.T, k *impl.FieldPatchKit, zoneID string, liftTo, tick int) {
	t.Helper()
	if err := k.ApplyPatch(zoneID, liftTo, tick); err != nil {
		t.Fatalf("ApplyPatch(%q, %d, %d) failed: %v", zoneID, liftTo, tick, err)
	}
}

func mustPeelPatch(t *testing.T, k *impl.FieldPatchKit, zoneID string, tick int) {
	t.Helper()
	if err := k.PeelPatch(zoneID, tick); err != nil {
		t.Fatalf("PeelPatch(%q, %d) failed: %v", zoneID, tick, err)
	}
}

func mustStartRepair(t *testing.T, k *impl.FieldPatchKit, zoneID string, tick int) {
	t.Helper()
	if err := k.StartRepair(zoneID, tick); err != nil {
		t.Fatalf("StartRepair(%q, %d) failed: %v", zoneID, tick, err)
	}
}

func mustTickPatches(t *testing.T, k *impl.FieldPatchKit, tick int) {
	t.Helper()
	if err := k.TickPatches(tick); err != nil {
		t.Fatalf("TickPatches(%d) failed: %v", tick, err)
	}
}

func zoneView(t *testing.T, k *impl.FieldPatchKit, zoneID string) impl.ZoneView {
	t.Helper()
	view, err := k.ZoneState(zoneID)
	if err != nil {
		t.Fatalf("ZoneState(%q) failed: %v", zoneID, err)
	}
	return view
}

func TestConstructorRejectsNonPositiveLife(t *testing.T) {
	for _, life := range []int{0, -4} {
		k := newKit(t, life)
		if err := k.RegisterZone("zone-1", 40); !errors.Is(err, impl.ErrInvalidLife) {
			t.Fatalf("RegisterZone on a kit with life %d error = %v, want ErrInvalidLife", life, err)
		}
		if err := k.ApplyPatch("zone-1", 60, 10); !errors.Is(err, impl.ErrInvalidLife) {
			t.Fatalf("ApplyPatch on a kit with life %d error = %v, want ErrInvalidLife", life, err)
		}
		if err := k.TickPatches(10); !errors.Is(err, impl.ErrInvalidLife) {
			t.Fatalf("TickPatches on a kit with life %d error = %v, want ErrInvalidLife", life, err)
		}
		if _, err := k.ZoneState("zone-1"); !errors.Is(err, impl.ErrInvalidLife) {
			t.Fatalf("ZoneState on a kit with life %d error = %v, want ErrInvalidLife", life, err)
		}
		if count := k.PatchCount(); count != 0 {
			t.Fatalf("PatchCount on a kit with life %d = %d, want 0", life, count)
		}
	}
}

func TestRegisterZoneValidatesIntegrity(t *testing.T) {
	k := newKit(t, 5)
	if err := k.RegisterZone("zone-low", -1); !errors.Is(err, impl.ErrInvalidZone) {
		t.Fatalf("RegisterZone with integrity -1 error = %v, want ErrInvalidZone", err)
	}
	if err := k.RegisterZone("zone-high", 101); !errors.Is(err, impl.ErrInvalidZone) {
		t.Fatalf("RegisterZone with integrity 101 error = %v, want ErrInvalidZone", err)
	}
	mustRegisterZone(t, k, "zone-zero", 0)
	mustRegisterZone(t, k, "zone-full", 100)

	if view := zoneView(t, k, "zone-zero"); view.Integrity != 0 || view.Patched || view.Locked || view.Repairing {
		t.Fatalf("fresh zero zone view = %+v, want integrity 0 and no lock", view)
	}
	if view := zoneView(t, k, "zone-full"); view.Integrity != 100 {
		t.Fatalf("fresh full zone view = %+v, want integrity 100", view)
	}

	if _, err := k.ZoneState("zone-missing"); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("ZoneState on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if err := k.ApplyPatch("zone-missing", 50, 10); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("ApplyPatch on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if err := k.StartRepair("zone-missing", 10); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("StartRepair on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if err := k.ImpactDuringPatch("zone-missing", 10, 10); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("ImpactDuringPatch on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
}

func TestApplyPatchLiftsIntegrityAndLocks(t *testing.T) {
	k := newKit(t, 5)
	mustRegisterZone(t, k, "zone-1", 40)
	mustApplyPatch(t, k, "zone-1", 60, 10)

	view := zoneView(t, k, "zone-1")
	if view.ZoneID != "zone-1" || view.Integrity != 60 || view.PrePatch != 40 {
		t.Fatalf("view after applying = %+v, want zone-1 lifted from 40 to 60", view)
	}
	if !view.Patched || !view.Locked || view.Repairing {
		t.Fatalf("view after applying = %+v, want a patched zone locked by the patch", view)
	}
	if view.RemainingLife != 5 {
		t.Fatalf("remaining life after applying = %d, want 5", view.RemainingLife)
	}
	if count := k.PatchCount(); count != 1 {
		t.Fatalf("PatchCount after applying = %d, want 1", count)
	}
	if !k.RepairBlocked("zone-1") {
		t.Fatal("RepairBlocked reports false while a patch covers the zone")
	}
	if stats := k.Stats(); stats.PatchesApplied != 1 {
		t.Fatalf("Stats after applying = %+v, want one applied patch", stats)
	}
}

func TestSecondPatchRejectedAsStack(t *testing.T) {
	k := newKit(t, 5)
	mustRegisterZone(t, k, "zone-1", 40)
	mustApplyPatch(t, k, "zone-1", 60, 10)

	if err := k.ApplyPatch("zone-1", 80, 10); !errors.Is(err, impl.ErrPatchStack) {
		t.Fatalf("second ApplyPatch error = %v, want ErrPatchStack", err)
	}
	view := zoneView(t, k, "zone-1")
	if view.Integrity != 60 || view.PrePatch != 40 || view.RemainingLife != 5 || !view.Patched {
		t.Fatalf("view after the rejected stack = %+v, want the first patch untouched", view)
	}
	if count := k.PatchCount(); count != 1 {
		t.Fatalf("PatchCount after the rejected stack = %d, want 1", count)
	}
	if stats := k.Stats(); stats.PatchesApplied != 1 {
		t.Fatalf("Stats after the rejected stack = %+v, want one applied patch", stats)
	}
}

func TestPatchBlocksRepairUntilPeeled(t *testing.T) {
	k := newKit(t, 5)
	mustRegisterZone(t, k, "zone-1", 40)
	mustApplyPatch(t, k, "zone-1", 60, 10)

	if err := k.StartRepair("zone-1", 10); !errors.Is(err, impl.ErrRepairConflict) {
		t.Fatalf("StartRepair under a patch error = %v, want ErrRepairConflict", err)
	}
	if view := zoneView(t, k, "zone-1"); view.Repairing || !view.Patched {
		t.Fatalf("view after the blocked repair = %+v, want the patch still in place", view)
	}

	mustPeelPatch(t, k, "zone-1", 10)
	view := zoneView(t, k, "zone-1")
	if view.Integrity != 60 || view.Patched || view.Locked || view.PrePatch != 0 {
		t.Fatalf("view after peeling = %+v, want integrity 60 kept and the lock released", view)
	}
	if count := k.PatchCount(); count != 0 {
		t.Fatalf("PatchCount after peeling = %d, want 0", count)
	}

	mustStartRepair(t, k, "zone-1", 10)
	view = zoneView(t, k, "zone-1")
	if !view.Repairing || !view.Locked || view.Patched {
		t.Fatalf("view after the same-tick repair start = %+v, want the repair to hold the lock", view)
	}
	if err := k.FinishRepair("zone-1", 15); err != nil {
		t.Fatalf("FinishRepair failed: %v", err)
	}
	view = zoneView(t, k, "zone-1")
	if view.Integrity != 75 || view.Repairing || view.Locked {
		t.Fatalf("view after the repair = %+v, want integrity 75 and the lock released", view)
	}
	if stats := k.Stats(); stats.PatchesPeeled != 1 || stats.RepairsDone != 1 {
		t.Fatalf("Stats after the repair = %+v, want one peel and one repair", stats)
	}
}

func TestPeelWithoutPatchRejected(t *testing.T) {
	k := newKit(t, 5)
	mustRegisterZone(t, k, "zone-1", 40)

	if err := k.PeelPatch("zone-1", 10); !errors.Is(err, impl.ErrPatchUnknown) {
		t.Fatalf("PeelPatch on a zone without a patch error = %v, want ErrPatchUnknown", err)
	}
	if err := k.PeelPatch("zone-missing", 10); !errors.Is(err, impl.ErrPatchUnknown) {
		t.Fatalf("PeelPatch on an unknown zone error = %v, want ErrPatchUnknown", err)
	}

	mustApplyPatch(t, k, "zone-1", 60, 10)
	mustPeelPatch(t, k, "zone-1", 10)
	if err := k.PeelPatch("zone-1", 11); !errors.Is(err, impl.ErrPatchUnknown) {
		t.Fatalf("second PeelPatch error = %v, want ErrPatchUnknown", err)
	}
	view := zoneView(t, k, "zone-1")
	if view.Integrity != 60 || view.Patched || view.Locked {
		t.Fatalf("view after the repeated peel = %+v, want the peeled zone untouched", view)
	}
	if stats := k.Stats(); stats.PatchesApplied != 1 || stats.PatchesPeeled != 1 {
		t.Fatalf("Stats after the repeated peel = %+v, want one apply and one peel", stats)
	}
}

func TestPeelKeepsCurrentIntegrity(t *testing.T) {
	k := newKit(t, 10)
	mustRegisterZone(t, k, "zone-1", 40)
	mustApplyPatch(t, k, "zone-1", 60, 10)

	if err := k.ImpactDuringPatch("zone-1", 25, 12); err != nil {
		t.Fatalf("ImpactDuringPatch failed: %v", err)
	}
	if view := zoneView(t, k, "zone-1"); view.Integrity != 35 {
		t.Fatalf("integrity after the impact = %d, want 35", view.Integrity)
	}

	mustPeelPatch(t, k, "zone-1", 13)
	view := zoneView(t, k, "zone-1")
	if view.Integrity != 35 {
		t.Fatalf("integrity after peeling = %d, want the current value 35 kept", view.Integrity)
	}
	if view.Patched || view.Locked || view.RemainingLife != 0 {
		t.Fatalf("view after peeling = %+v, want the patch and its lifetime gone", view)
	}
	if stats := k.Stats(); stats.ImpactEvents != 1 || stats.PatchesPeeled != 1 {
		t.Fatalf("Stats after peeling = %+v, want one impact and one peel", stats)
	}
}

func TestRepairLockBlocksPatchAndPeel(t *testing.T) {
	k := newKit(t, 5)
	mustRegisterZone(t, k, "zone-1", 50)

	mustStartRepair(t, k, "zone-1", 10)
	if view := zoneView(t, k, "zone-1"); !view.Repairing || !view.Locked || view.Patched {
		t.Fatalf("view after starting the repair = %+v, want the repair to hold the lock", view)
	}
	if err := k.ApplyPatch("zone-1", 80, 11); !errors.Is(err, impl.ErrZoneLocked) {
		t.Fatalf("ApplyPatch during a repair error = %v, want ErrZoneLocked", err)
	}
	if err := k.PeelPatch("zone-1", 11); !errors.Is(err, impl.ErrZoneLocked) {
		t.Fatalf("PeelPatch during a repair error = %v, want ErrZoneLocked", err)
	}
	if count := k.PatchCount(); count != 0 {
		t.Fatalf("PatchCount during a repair = %d, want 0", count)
	}

	if err := k.FinishRepair("zone-1", 20); err != nil {
		t.Fatalf("FinishRepair failed: %v", err)
	}
	view := zoneView(t, k, "zone-1")
	if view.Integrity != 70 || view.Repairing || view.Locked {
		t.Fatalf("view after the repair = %+v, want integrity 70 and the lock released", view)
	}
	if err := k.FinishRepair("zone-1", 5); !errors.Is(err, impl.ErrRepairConflict) {
		t.Fatalf("FinishRepair without a running repair error = %v, want ErrRepairConflict", err)
	}

	mustApplyPatch(t, k, "zone-1", 70, 12)
	if count := k.PatchCount(); count != 1 {
		t.Fatalf("PatchCount after the repair = %d, want 1", count)
	}
	if stats := k.Stats(); stats.RepairsDone != 1 || stats.PatchesApplied != 1 {
		t.Fatalf("Stats after the repair = %+v, want one repair and one patch", stats)
	}
}

func TestPatchExpiryReleasesZone(t *testing.T) {
	k := newKit(t, 3)
	mustRegisterZone(t, k, "zone-1", 40)
	mustApplyPatch(t, k, "zone-1", 60, 10)

	mustTickPatches(t, k, 13)
	if count := k.PatchCount(); count != 0 {
		t.Fatalf("PatchCount after the expiry tick = %d, want 0", count)
	}
	if k.RepairBlocked("zone-1") {
		t.Fatal("RepairBlocked reports true after the patch expired")
	}
	view := zoneView(t, k, "zone-1")
	if view.Patched || view.Locked || view.Repairing || view.RemainingLife != 0 {
		t.Fatalf("view after the expiry tick = %+v, want the lock released and the lifetime gone", view)
	}
	if stats := k.Stats(); stats.PatchesExpired != 1 {
		t.Fatalf("Stats after the expiry tick = %+v, want one expired patch", stats)
	}

	mustStartRepair(t, k, "zone-1", 13)
	if view := zoneView(t, k, "zone-1"); !view.Repairing {
		t.Fatalf("view after the same-tick repair start = %+v, want the repair running", view)
	}
	if err := k.FinishRepair("zone-1", 10); err != nil {
		t.Fatalf("FinishRepair failed: %v", err)
	}
	if stats := k.Stats(); stats.RepairsDone != 1 {
		t.Fatalf("Stats after the repair = %+v, want one repair", stats)
	}
}

func TestPeelExpiredPatchRejected(t *testing.T) {
	k := newKit(t, 3)
	mustRegisterZone(t, k, "zone-1", 40)
	mustApplyPatch(t, k, "zone-1", 60, 10)
	mustTickPatches(t, k, 13)

	before := zoneView(t, k, "zone-1")
	if err := k.PeelPatch("zone-1", 13); !errors.Is(err, impl.ErrPatchExpired) {
		t.Fatalf("PeelPatch on an expired patch error = %v, want ErrPatchExpired", err)
	}
	after := zoneView(t, k, "zone-1")
	if after.Integrity != before.Integrity || after.Patched || after.Locked {
		t.Fatalf("state after the rejected peel = %+v, want the expired state unchanged from %+v", after, before)
	}
	if stats := k.Stats(); stats.PatchesPeeled != 0 || stats.PatchesExpired != 1 {
		t.Fatalf("Stats after the rejected peel = %+v, want no peel and one expiry", stats)
	}

	mustApplyPatch(t, k, "zone-1", 55, 14)
	view := zoneView(t, k, "zone-1")
	if !view.Patched || view.Integrity != 55 || view.PrePatch != before.Integrity {
		t.Fatalf("view after the fresh patch = %+v, want integrity 55 over the expired value %d", view, before.Integrity)
	}
	if stats := k.Stats(); stats.PatchesApplied != 2 {
		t.Fatalf("Stats after the fresh patch = %+v, want two applied patches in total", stats)
	}
}

func TestTickRegressionRejected(t *testing.T) {
	k := newKit(t, 5)
	mustRegisterZone(t, k, "zone-1", 40)

	mustTickPatches(t, k, 20)
	if err := k.TickPatches(19); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("TickPatches going backwards error = %v, want ErrTickRegression", err)
	}
	mustTickPatches(t, k, 20)

	mustApplyPatch(t, k, "zone-1", 60, 21)
	if view := zoneView(t, k, "zone-1"); view.RemainingLife != 5 {
		t.Fatalf("remaining life right after applying = %d, want 5", view.RemainingLife)
	}
	mustTickPatches(t, k, 22)
	view := zoneView(t, k, "zone-1")
	if view.RemainingLife != 4 || !view.Patched {
		t.Fatalf("view one tick later = %+v, want a patch with four ticks left", view)
	}
}

func TestSameTickExpiryIsDeterministic(t *testing.T) {
	build := func(order []string) *impl.FieldPatchKit {
		k := newKit(t, 4)
		for _, zoneID := range order {
			mustRegisterZone(t, k, zoneID, 40)
			mustApplyPatch(t, k, zoneID, 60, 10)
		}
		mustTickPatches(t, k, 14)
		return k
	}
	left := build([]string{"zone-b", "zone-a"})
	right := build([]string{"zone-a", "zone-b"})

	if left.PatchCount() != 0 || right.PatchCount() != 0 {
		t.Fatalf("PatchCount after the shared expiry tick = %d/%d, want 0/0", left.PatchCount(), right.PatchCount())
	}
	if stats := left.Stats(); stats.PatchesExpired != 2 {
		t.Fatalf("Stats after the shared expiry tick = %+v, want two expired patches", stats)
	}
	if got, want := right.Stats(), left.Stats(); got != want {
		t.Fatalf("stats differ with the registration order: %+v vs %+v", got, want)
	}
	for _, zoneID := range []string{"zone-a", "zone-b"} {
		lv := zoneView(t, left, zoneID)
		rv := zoneView(t, right, zoneID)
		if !reflect.DeepEqual(lv, rv) {
			t.Fatalf("view of %q differs with the registration order: %+v vs %+v", zoneID, lv, rv)
		}
	}
}

func TestImpactRules(t *testing.T) {
	k := newKit(t, 5)
	mustRegisterZone(t, k, "zone-plain", 50)
	mustRegisterZone(t, k, "zone-patched", 40)

	if err := k.ImpactDuringPatch("zone-plain", 20, 5); err != nil {
		t.Fatalf("ImpactDuringPatch on a plain zone failed: %v", err)
	}
	if view := zoneView(t, k, "zone-plain"); view.Integrity != 30 {
		t.Fatalf("plain zone integrity after 20 force = %d, want 30", view.Integrity)
	}
	if err := k.ImpactDuringPatch("zone-plain", 45, 6); err != nil {
		t.Fatalf("second ImpactDuringPatch on a plain zone failed: %v", err)
	}
	if view := zoneView(t, k, "zone-plain"); view.Integrity != 0 {
		t.Fatalf("plain zone integrity after 45 force = %d, want it floored at 0", view.Integrity)
	}

	mustApplyPatch(t, k, "zone-patched", 60, 10)
	if err := k.ImpactDuringPatch("zone-patched", 12, 11); err != nil {
		t.Fatalf("ImpactDuringPatch on a patched zone failed: %v", err)
	}
	if view := zoneView(t, k, "zone-patched"); view.Integrity != 48 {
		t.Fatalf("patched zone integrity after a later impact = %d, want 48", view.Integrity)
	}
	if err := k.ImpactDuringPatch("zone-missing", 10, 11); !errors.Is(err, impl.ErrZoneUnknown) {
		t.Fatalf("ImpactDuringPatch on an unknown zone error = %v, want ErrZoneUnknown", err)
	}
	if stats := k.Stats(); stats.ImpactEvents != 3 {
		t.Fatalf("Stats after the impacts = %+v, want three counted events", stats)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	k := newKit(t, 5)
	mustRegisterZone(t, k, "zone-1", 40)
	mustApplyPatch(t, k, "zone-1", 60, 10)
	mustRegisterZone(t, k, "zone-2", 50)
	mustStartRepair(t, k, "zone-2", 10)

	wantPatch := zoneView(t, k, "zone-1")
	wantRepair := zoneView(t, k, "zone-2")
	wantStats := k.Stats()
	if count := k.PatchCount(); count != 1 {
		t.Fatalf("PatchCount before the snapshot = %d, want 1", count)
	}

	data, err := k.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	if err := k.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if view := zoneView(t, k, "zone-1"); !reflect.DeepEqual(view, wantPatch) {
		t.Fatalf("patched view after the rejected restore = %+v, want %+v", view, wantPatch)
	}
	if view := zoneView(t, k, "zone-2"); !reflect.DeepEqual(view, wantRepair) {
		t.Fatalf("repairing view after the rejected restore = %+v, want %+v", view, wantRepair)
	}
	if got := k.Stats(); got != wantStats {
		t.Fatalf("stats after the rejected restore = %+v, want %+v", got, wantStats)
	}

	restored := newKit(t, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if view := zoneView(t, restored, "zone-1"); !reflect.DeepEqual(view, wantPatch) {
		t.Fatalf("restored patched view = %+v, want %+v", view, wantPatch)
	}
	if view := zoneView(t, restored, "zone-2"); !reflect.DeepEqual(view, wantRepair) {
		t.Fatalf("restored repairing view = %+v, want %+v", view, wantRepair)
	}
	if got := restored.Stats(); got != wantStats {
		t.Fatalf("restored stats = %+v, want %+v", got, wantStats)
	}
	if count := restored.PatchCount(); count != 1 {
		t.Fatalf("restored PatchCount = %d, want 1", count)
	}

	mustTickPatches(t, k, 14)
	mustTickPatches(t, restored, 14)
	if view, other := zoneView(t, restored, "zone-1"), zoneView(t, k, "zone-1"); !reflect.DeepEqual(view, other) {
		t.Fatalf("view one tick before the expiry differs after restore: %+v vs %+v", view, other)
	}
	mustTickPatches(t, k, 15)
	mustTickPatches(t, restored, 15)
	if view, other := zoneView(t, restored, "zone-1"), zoneView(t, k, "zone-1"); !reflect.DeepEqual(view, other) {
		t.Fatalf("view after the expiry differs after restore: %+v vs %+v", view, other)
	}
	if got, want := restored.Stats(), k.Stats(); got != want {
		t.Fatalf("stats after the expiry differ after restore: %+v vs %+v", got, want)
	}
	if k.PatchCount() != 0 || restored.PatchCount() != 0 {
		t.Fatalf("PatchCount after the expiry = %d/%d, want 0/0", k.PatchCount(), restored.PatchCount())
	}

	finished, err := k.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after the expiry failed: %v", err)
	}
	fresh := newKit(t, 1)
	if err := fresh.Restore(finished); err != nil {
		t.Fatalf("Restore after the expiry failed: %v", err)
	}
	if count := fresh.PatchCount(); count != 0 {
		t.Fatalf("PatchCount after restoring the expired snapshot = %d, want 0", count)
	}
	if view, other := zoneView(t, fresh, "zone-1"), zoneView(t, k, "zone-1"); !reflect.DeepEqual(view, other) {
		t.Fatalf("view after restoring the expired snapshot = %+v, want %+v", view, other)
	}
}

func TestConcurrentZoneViewsStayWhole(t *testing.T) {
	k := newKit(t, 5)
	mustRegisterZone(t, k, "zone-1", 40)
	mustApplyPatch(t, k, "zone-1", 60, 10)

	const readers = 6
	const loops = 120
	const cycles = 40

	start := make(chan struct{})
	out := make(chan impl.ZoneView, readers*loops)
	var readersWG sync.WaitGroup
	for i := 0; i < readers; i++ {
		readersWG.Add(1)
		go func() {
			defer readersWG.Done()
			<-start
			for j := 0; j < loops; j++ {
				view, err := k.ZoneState("zone-1")
				if err != nil {
					t.Errorf("ZoneState during the patch cycles failed: %v", err)
					return
				}
				out <- view
				runtime.Gosched()
			}
		}()
	}
	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		<-start
		for i := 0; i < cycles; i++ {
			if err := k.PeelPatch("zone-1", 10); err != nil {
				t.Errorf("PeelPatch cycle %d failed: %v", i, err)
				return
			}
			if err := k.ApplyPatch("zone-1", 60, 10); err != nil {
				t.Errorf("ApplyPatch cycle %d failed: %v", i, err)
				return
			}
			runtime.Gosched()
		}
	}()
	close(start)
	writerWG.Wait()
	readersWG.Wait()
	close(out)

	seen := 0
	for view := range out {
		seen++
		if view.Integrity != 60 {
			t.Fatalf("observed integrity %d during the patch cycles, want 60", view.Integrity)
		}
		if view.Patched {
			if !view.Locked || view.Repairing || view.RemainingLife != 5 {
				t.Fatalf("observed a half-patched view %+v", view)
			}
			if view.PrePatch != 40 && view.PrePatch != 60 {
				t.Fatalf("observed pre-patch value %d, want 40 before the first re-patch or 60 after it", view.PrePatch)
			}
		} else {
			if view.Locked || view.Repairing || view.PrePatch != 0 || view.RemainingLife != 0 {
				t.Fatalf("observed a half-peeled view %+v", view)
			}
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d zone views, want %d", seen, readers*loops)
	}

	final := zoneView(t, k, "zone-1")
	if !final.Patched || final.Integrity != 60 || final.PrePatch != 60 || final.RemainingLife != 5 {
		t.Fatalf("final view = %+v, want a patch of 60 over 60 with five ticks left", final)
	}
	if count := k.PatchCount(); count != 1 {
		t.Fatalf("final PatchCount = %d, want 1", count)
	}
	if stats := k.Stats(); stats.PatchesApplied != cycles+1 || stats.PatchesPeeled != cycles {
		t.Fatalf("final stats = %+v, want %d applied and %d peeled", stats, cycles+1, cycles)
	}
}
