package task

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-07"
)

func newBay(t *testing.T, maxWear int, tolerance float64) *impl.RepairProcedureBay {
	t.Helper()
	b := impl.NewRepairProcedureBay(maxWear, tolerance)
	if b == nil {
		t.Fatal("NewRepairProcedureBay returned nil")
	}
	return b
}

func registerSlot(t *testing.T, b *impl.RepairProcedureBay, name string, critical bool) {
	t.Helper()
	if err := b.RegisterSlot(name, critical); err != nil {
		t.Fatalf("RegisterSlot(%q, %v) failed: %v", name, critical, err)
	}
}

func registerPart(t *testing.T, b *impl.RepairProcedureBay, id, specCode string, wear int) {
	t.Helper()
	if err := b.RegisterPart(id, specCode, wear); err != nil {
		t.Fatalf("RegisterPart(%q, %q, %d) failed: %v", id, specCode, wear, err)
	}
}

func openOrder(t *testing.T, b *impl.RepairProcedureBay, id, device, specCode string) {
	t.Helper()
	if err := b.OpenOrder(id, device, specCode); err != nil {
		t.Fatalf("OpenOrder(%q, %q, %q) failed: %v", id, device, specCode, err)
	}
}

func disassemble(t *testing.T, b *impl.RepairProcedureBay, order string) {
	t.Helper()
	if err := b.Disassemble(order); err != nil {
		t.Fatalf("Disassemble(%q) failed: %v", order, err)
	}
}

func installPart(t *testing.T, b *impl.RepairProcedureBay, order, partID, slot string, critical bool) {
	t.Helper()
	if err := b.InstallPart(order, partID, slot, critical); err != nil {
		t.Fatalf("InstallPart(%q, %q, %q, %v) failed: %v", order, partID, slot, critical, err)
	}
}

func calibrate(t *testing.T, b *impl.RepairProcedureBay, order string, residual float64) {
	t.Helper()
	if err := b.Calibrate(order, residual); err != nil {
		t.Fatalf("Calibrate(%q, %v) failed: %v", order, residual, err)
	}
}

func inspect(t *testing.T, b *impl.RepairProcedureBay, order string) {
	t.Helper()
	if err := b.Inspect(order); err != nil {
		t.Fatalf("Inspect(%q) failed: %v", order, err)
	}
}

func deliver(t *testing.T, b *impl.RepairProcedureBay, order string) {
	t.Helper()
	if err := b.Deliver(order); err != nil {
		t.Fatalf("Deliver(%q) failed: %v", order, err)
	}
}

func orderView(t *testing.T, b *impl.RepairProcedureBay, order string) impl.OrderView {
	t.Helper()
	view, ok := b.OrderOf(order)
	if !ok {
		t.Fatalf("OrderOf(%q) reports no order", order)
	}
	return view
}

func partViews(t *testing.T, b *impl.RepairProcedureBay, order string) []impl.PartView {
	t.Helper()
	parts, err := b.Parts(order)
	if err != nil {
		t.Fatalf("Parts(%q) failed: %v", order, err)
	}
	return parts
}

func TestOpenOrderKeepsFirstRegistration(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerSlot(t, b, "gearbox", false)
	openOrder(t, b, "ord-1", "rig-9", "SPEC-A")

	if err := b.OpenOrder("ord-1", "rig-other", "SPEC-B"); !errors.Is(err, impl.ErrOrderExists) {
		t.Fatalf("second OpenOrder error = %v, want ErrOrderExists", err)
	}
	view := orderView(t, b, "ord-1")
	if view.Device != "rig-9" || view.SpecCode != "SPEC-A" {
		t.Fatalf("order after a repeated open = %+v, want the original rig-9/SPEC-A registration", view)
	}
	if view.Step != impl.StepAwaitingDisassembly {
		t.Fatalf("new order step = %q, want %q", view.Step, impl.StepAwaitingDisassembly)
	}
	if view.Delivered || view.Residual != 0 || len(view.Parts) != 0 {
		t.Fatalf("new order view = %+v, want an empty undelivered order at zero residual", view)
	}
	if stats := b.Stats(); stats.Orders != 1 {
		t.Fatalf("Orders after a repeated open = %d, want 1", stats.Orders)
	}
}

func TestOpenOrderRejectsBlankIdentity(t *testing.T) {
	b := newBay(t, 80, 0.5)
	cases := []struct{ id, device, spec string }{
		{"", "rig-1", "SPEC-A"},
		{"ord-1", "", "SPEC-A"},
		{"ord-1", "rig-1", ""},
	}
	for _, c := range cases {
		if err := b.OpenOrder(c.id, c.device, c.spec); !errors.Is(err, impl.ErrInvalidOrder) {
			t.Fatalf("OpenOrder(%q, %q, %q) error = %v, want ErrInvalidOrder", c.id, c.device, c.spec, err)
		}
	}
	if _, ok := b.OrderOf("ord-1"); ok {
		t.Fatal("a rejected OpenOrder left a record behind")
	}
	if stats := b.Stats(); stats.Orders != 0 {
		t.Fatalf("Orders after rejected opens = %d, want 0", stats.Orders)
	}
}

func TestStepsCannotBeSkipped(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerPart(t, b, "p-1", "SPEC-A", 20)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")

	if err := b.Calibrate("ord-1", 0.2); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Calibrate before disassembly error = %v, want ErrStepOrder", err)
	}
	if err := b.InstallPart("ord-1", "p-1", "axle", true); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("InstallPart before disassembly error = %v, want ErrStepOrder", err)
	}
	if err := b.Inspect("ord-1"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Inspect before disassembly error = %v, want ErrStepOrder", err)
	}
	if err := b.Deliver("ord-1"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Deliver before disassembly error = %v, want ErrStepOrder", err)
	}
	view := orderView(t, b, "ord-1")
	if view.Step != impl.StepAwaitingDisassembly {
		t.Fatalf("step after rejected early calls = %q, want %q", view.Step, impl.StepAwaitingDisassembly)
	}

	disassemble(t, b, "ord-1")
	if err := b.Calibrate("ord-1", 0.2); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Calibrate before installation error = %v, want ErrStepOrder", err)
	}
	disassemble(t, b, "ord-1")
	view = orderView(t, b, "ord-1")
	if view.Step != impl.StepDisassembled || len(view.Disassemblies) != 1 {
		t.Fatalf("view after a repeated Disassemble = %+v, want one record at step %q", view, impl.StepDisassembled)
	}
	if stats := b.Stats(); stats.Disassembled != 1 {
		t.Fatalf("Disassembled after a repeated step = %d, want 1", stats.Disassembled)
	}

	installPart(t, b, "ord-1", "p-1", "axle", true)
	if err := b.Inspect("ord-1"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Inspect before calibration error = %v, want ErrStepOrder", err)
	}
	if err := b.Deliver("ord-1"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Deliver before inspection error = %v, want ErrStepOrder", err)
	}
	view = orderView(t, b, "ord-1")
	if view.Step != impl.StepInstalled {
		t.Fatalf("step after rejected late calls = %q, want %q", view.Step, impl.StepInstalled)
	}
	stats := b.Stats()
	if stats.CalibrateFailures != 2 || stats.InstallFailures != 1 || stats.InspectFailures != 2 || stats.DeliverFailures != 2 {
		t.Fatalf("failure counters = %+v, want 2 calibrate, 1 install, 2 inspect and 2 deliver rejections", stats)
	}
}

func TestInstallRequiresFreshDisassemblyAfterRework(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerPart(t, b, "p-1", "SPEC-A", 25)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")

	if err := b.InstallPart("ord-1", "p-1", "axle", true); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("InstallPart before disassembly error = %v, want ErrStepOrder", err)
	}
	if parts := partViews(t, b, "ord-1"); len(parts) != 0 {
		t.Fatalf("Parts before disassembly = %+v, want an empty list", parts)
	}
	disassemble(t, b, "ord-1")
	installPart(t, b, "ord-1", "p-1", "axle", true)
	if err := b.Rework("ord-1"); err != nil {
		t.Fatalf("Rework failed: %v", err)
	}
	if err := b.InstallPart("ord-1", "p-1", "axle", true); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("InstallPart after rework error = %v, want ErrStepOrder until a fresh disassembly", err)
	}
	if parts := partViews(t, b, "ord-1"); len(parts) != 0 {
		t.Fatalf("Parts after rework = %+v, want the installed parts removed", parts)
	}
	disassemble(t, b, "ord-1")
	installPart(t, b, "ord-1", "p-1", "axle", true)
	view := orderView(t, b, "ord-1")
	if view.Step != impl.StepInstalled || len(view.Disassemblies) != 2 {
		t.Fatalf("view after the second cycle = %+v, want step %q with two records", view, impl.StepInstalled)
	}
	if stats := b.Stats(); stats.PartUses != 2 {
		t.Fatalf("PartUses after two successful installs = %d, want 2", stats.PartUses)
	}
}

func TestInstallRejectsSpecAndSlotProblems(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerSlot(t, b, "gearbox", false)
	registerPart(t, b, "p-right", "SPEC-A", 30)
	registerPart(t, b, "p-wrong", "SPEC-B", 30)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	registerSlot(t, b, "gearbox", true)
	disassemble(t, b, "ord-1")

	if err := b.InstallPart("ord-1", "p-wrong", "axle", true); !errors.Is(err, impl.ErrPartSpec) {
		t.Fatalf("InstallPart with a foreign specification error = %v, want ErrPartSpec", err)
	}
	if err := b.InstallPart("ord-1", "p-right", "wing", false); !errors.Is(err, impl.ErrPartSpec) {
		t.Fatalf("InstallPart at an unregistered slot error = %v, want ErrPartSpec", err)
	}
	if err := b.InstallPart("ord-1", "p-right", "axle", false); !errors.Is(err, impl.ErrPartSpec) {
		t.Fatalf("InstallPart with a wrong critical flag error = %v, want ErrPartSpec", err)
	}
	if err := b.InstallPart("ord-1", "p-right", "gearbox", true); !errors.Is(err, impl.ErrPartSpec) {
		t.Fatalf("InstallPart on a slot whose category changed after opening error = %v, want ErrPartSpec", err)
	}
	view := orderView(t, b, "ord-1")
	if view.Step != impl.StepDisassembled || len(view.Parts) != 0 {
		t.Fatalf("view after rejected installs = %+v, want the untouched disassembled order", view)
	}
	if stats := b.Stats(); stats.PartUses != 0 || stats.InstallFailures != 4 {
		t.Fatalf("stats after rejected installs = %+v, want no part use and 4 install failures", stats)
	}

	installPart(t, b, "ord-1", "p-right", "axle", true)
	parts := partViews(t, b, "ord-1")
	if len(parts) != 1 {
		t.Fatalf("installed parts = %+v, want exactly one", parts)
	}
	got := parts[0]
	if got.Slot != "axle" || got.PartID != "p-right" || got.SpecCode != "SPEC-A" || got.Wear != 30 || !got.Critical {
		t.Fatalf("installed part = %+v, want p-right/SPEC-A wear 30 on the critical axle", got)
	}
}

func TestInstallRejectsWornPartEverywhere(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerSlot(t, b, "gearbox", false)
	registerPart(t, b, "p-good", "SPEC-A", 40)
	registerPart(t, b, "p-worn", "SPEC-A", 120)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	disassemble(t, b, "ord-1")

	if err := b.InstallPart("ord-1", "p-worn", "axle", true); !errors.Is(err, impl.ErrPartWorn) {
		t.Fatalf("InstallPart of a worn part on a critical slot error = %v, want ErrPartWorn", err)
	}
	if err := b.InstallPart("ord-1", "p-worn", "gearbox", false); !errors.Is(err, impl.ErrPartWorn) {
		t.Fatalf("InstallPart of a worn part on a non-critical slot error = %v, want ErrPartWorn", err)
	}
	if parts := partViews(t, b, "ord-1"); len(parts) != 0 {
		t.Fatalf("Parts after worn installs = %+v, want the worn part outside the list", parts)
	}
	installPart(t, b, "ord-1", "p-good", "gearbox", false)
	parts := partViews(t, b, "ord-1")
	if len(parts) != 1 || parts[0].PartID != "p-good" || parts[0].Critical {
		t.Fatalf("Parts after a good install = %+v, want only p-good on the non-critical gearbox", parts)
	}
}

func TestInstallReplacesSlotWithoutDoubleConsumption(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerSlot(t, b, "gearbox", false)
	registerPart(t, b, "p-1", "SPEC-A", 10)
	registerPart(t, b, "p-2", "SPEC-A", 20)
	registerPart(t, b, "p-3", "SPEC-A", 30)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	disassemble(t, b, "ord-1")

	installPart(t, b, "ord-1", "p-1", "axle", true)
	installPart(t, b, "ord-1", "p-1", "axle", true)
	if stats := b.Stats(); stats.PartUses != 1 || stats.Installed != 1 {
		t.Fatalf("stats after reinstalling the same part = %+v, want one use and one install", stats)
	}

	installPart(t, b, "ord-1", "p-2", "axle", true)
	installPart(t, b, "ord-1", "p-3", "gearbox", false)
	parts := partViews(t, b, "ord-1")
	if len(parts) != 2 {
		t.Fatalf("installed parts = %+v, want two slots", parts)
	}
	if parts[0].Slot != "axle" || parts[0].PartID != "p-2" || parts[0].Wear != 20 {
		t.Fatalf("axle part = %+v, want the replacement p-2 without a trace of p-1", parts[0])
	}
	if parts[1].Slot != "gearbox" || parts[1].PartID != "p-3" || parts[1].Critical {
		t.Fatalf("gearbox part = %+v, want p-3 on a non-critical slot", parts[1])
	}
	if stats := b.Stats(); stats.PartUses != 3 || stats.Installed != 3 {
		t.Fatalf("stats after two more installs = %+v, want three part uses in total", stats)
	}
	if view := orderView(t, b, "ord-1"); view.Step != impl.StepInstalled {
		t.Fatalf("step after repeated installs = %q, want %q", view.Step, impl.StepInstalled)
	}
}

func TestCalibrateRequiresInstallAndOverwrites(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerPart(t, b, "p-1", "SPEC-A", 15)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	disassemble(t, b, "ord-1")

	if err := b.Calibrate("ord-1", 0.3); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Calibrate before installation error = %v, want ErrStepOrder", err)
	}
	installPart(t, b, "ord-1", "p-1", "axle", true)
	if err := b.Calibrate("ord-1", -0.3); err != nil {
		t.Fatalf("Calibrate with a negative value failed: %v", err)
	}
	view := orderView(t, b, "ord-1")
	if math.Abs(view.Residual-0.3) > 1e-9 || view.Step != impl.StepCalibrated {
		t.Fatalf("view after calibration = %+v, want residual 0.3 at step %q", view, impl.StepCalibrated)
	}
	if err := b.Calibrate("ord-1", 0.7); err != nil {
		t.Fatalf("second Calibrate failed: %v", err)
	}
	view = orderView(t, b, "ord-1")
	if math.Abs(view.Residual-0.7) > 1e-9 {
		t.Fatalf("residual after the second calibration = %v, want 0.7 overwritten rather than accumulated", view.Residual)
	}
	if err := b.Calibrate("ord-1", math.NaN()); !errors.Is(err, impl.ErrCalibrationDrift) {
		t.Fatalf("Calibrate with NaN error = %v, want ErrCalibrationDrift", err)
	}
	view = orderView(t, b, "ord-1")
	if math.Abs(view.Residual-0.7) > 1e-9 {
		t.Fatalf("residual after the rejected calibration = %v, want 0.7 left untouched", view.Residual)
	}
	stats := b.Stats()
	if stats.Calibrated != 2 || stats.CalibrateFailures != 2 {
		t.Fatalf("stats after calibrations = %+v, want two calibrations and two failures", stats)
	}
}

func TestInspectPassesWithinToleranceAndDelivers(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerPart(t, b, "p-1", "SPEC-A", 35)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	disassemble(t, b, "ord-1")
	installPart(t, b, "ord-1", "p-1", "axle", true)
	calibrate(t, b, "ord-1", 0.2)

	inspect(t, b, "ord-1")
	view := orderView(t, b, "ord-1")
	if view.Step != impl.StepInspected || view.Delivered {
		t.Fatalf("view after a passing inspection = %+v, want step %q before delivery", view, impl.StepInspected)
	}
	if stats := b.Stats(); stats.Inspected != 1 || stats.InspectFailures != 0 {
		t.Fatalf("stats after a passing inspection = %+v, want one inspection and no failure", stats)
	}

	deliver(t, b, "ord-1")
	view = orderView(t, b, "ord-1")
	if !view.Delivered || view.Step != impl.StepDelivered {
		t.Fatalf("view after delivery = %+v, want a delivered order at step %q", view, impl.StepDelivered)
	}
	parts := partViews(t, b, "ord-1")
	if len(parts) != 1 || parts[0].PartID != "p-1" {
		t.Fatalf("Parts after delivery = %+v, want the installed part still readable", parts)
	}
	if stats := b.Stats(); stats.Delivered != 1 || stats.PartUses != 1 {
		t.Fatalf("stats after delivery = %+v, want one delivery and one part use", stats)
	}
}

func TestInspectFailureRollsBackAndKeepsRecords(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerPart(t, b, "p-1", "SPEC-A", 25)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	disassemble(t, b, "ord-1")
	installPart(t, b, "ord-1", "p-1", "axle", true)
	calibrate(t, b, "ord-1", 0.9)

	if err := b.Inspect("ord-1"); !errors.Is(err, impl.ErrInspectFail) {
		t.Fatalf("Inspect beyond the tolerance error = %v, want ErrInspectFail", err)
	}
	view := orderView(t, b, "ord-1")
	if view.Step != impl.StepAwaitingDisassembly || view.Residual != 0 || view.Delivered || len(view.Parts) != 0 {
		t.Fatalf("view after a failed inspection = %+v, want the pre-disassembly state with no residual and no parts", view)
	}
	if len(view.Disassemblies) != 1 {
		t.Fatalf("disassembly records after rollback = %+v, want the original record kept", view.Disassemblies)
	}
	stats := b.Stats()
	if stats.InspectFailures != 1 || stats.Inspected != 0 {
		t.Fatalf("stats after a failed inspection = %+v, want one failure and no passing inspection", stats)
	}
	if stats.Disassembled != 1 || stats.Installed != 1 || stats.Calibrated != 1 || stats.PartUses != 1 {
		t.Fatalf("step counters after rollback = %+v, want the consumed work still counted", stats)
	}
	if err := b.Deliver("ord-1"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Deliver after rollback error = %v, want ErrStepOrder", err)
	}

	disassemble(t, b, "ord-1")
	installPart(t, b, "ord-1", "p-1", "axle", true)
	view = orderView(t, b, "ord-1")
	if view.Step != impl.StepInstalled || len(view.Disassemblies) != 2 {
		t.Fatalf("view after the second cycle = %+v, want step %q with two records", view, impl.StepInstalled)
	}
	if stats := b.Stats(); stats.PartUses != 2 {
		t.Fatalf("PartUses after the second install = %d, want 2", stats.PartUses)
	}
}

func TestReworkReturnsToAwaitingDisassembly(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerPart(t, b, "p-1", "SPEC-A", 20)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	disassemble(t, b, "ord-1")
	installPart(t, b, "ord-1", "p-1", "axle", true)
	calibrate(t, b, "ord-1", 0.2)

	if err := b.Rework("ord-1"); err != nil {
		t.Fatalf("Rework failed: %v", err)
	}
	view := orderView(t, b, "ord-1")
	if view.Step != impl.StepAwaitingDisassembly || view.Residual != 0 || len(view.Parts) != 0 {
		t.Fatalf("view after rework = %+v, want the pre-disassembly state", view)
	}
	if len(view.Disassemblies) != 1 {
		t.Fatalf("disassembly records after rework = %+v, want the record kept", view.Disassemblies)
	}
	if err := b.Rework("ord-1"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Rework on an awaiting order error = %v, want ErrStepOrder", err)
	}
	if err := b.Deliver("ord-1"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Deliver after rework error = %v, want ErrStepOrder", err)
	}
	stats := b.Stats()
	if stats.Reworked != 1 || stats.Disassembled != 1 || stats.Installed != 1 || stats.Calibrated != 1 || stats.PartUses != 1 {
		t.Fatalf("stats after rework = %+v, want the work counters kept", stats)
	}
}

func TestDeliveredOrderIsReadOnly(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerPart(t, b, "p-1", "SPEC-A", 20)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	disassemble(t, b, "ord-1")
	installPart(t, b, "ord-1", "p-1", "axle", true)
	calibrate(t, b, "ord-1", 0.2)
	inspect(t, b, "ord-1")
	deliver(t, b, "ord-1")

	if err := b.Disassemble("ord-1"); !errors.Is(err, impl.ErrOrderClosed) {
		t.Fatalf("Disassemble on a delivered order error = %v, want ErrOrderClosed", err)
	}
	if err := b.InstallPart("ord-1", "p-1", "axle", true); !errors.Is(err, impl.ErrOrderClosed) {
		t.Fatalf("InstallPart on a delivered order error = %v, want ErrOrderClosed", err)
	}
	if err := b.Calibrate("ord-1", 0.2); !errors.Is(err, impl.ErrOrderClosed) {
		t.Fatalf("Calibrate on a delivered order error = %v, want ErrOrderClosed", err)
	}
	if err := b.Inspect("ord-1"); !errors.Is(err, impl.ErrOrderClosed) {
		t.Fatalf("Inspect on a delivered order error = %v, want ErrOrderClosed", err)
	}
	if err := b.Rework("ord-1"); !errors.Is(err, impl.ErrOrderClosed) {
		t.Fatalf("Rework on a delivered order error = %v, want ErrOrderClosed", err)
	}
	if err := b.Deliver("ord-1"); !errors.Is(err, impl.ErrOrderClosed) {
		t.Fatalf("second Deliver error = %v, want ErrOrderClosed", err)
	}
	if err := b.OpenOrder("ord-1", "rig-2", "SPEC-B"); !errors.Is(err, impl.ErrOrderExists) {
		t.Fatalf("OpenOrder for a delivered number error = %v, want ErrOrderExists", err)
	}
	view := orderView(t, b, "ord-1")
	if view.Device != "rig-1" || view.SpecCode != "SPEC-A" || !view.Delivered || view.Step != impl.StepDelivered {
		t.Fatalf("delivered order view = %+v, want the original registration still delivered", view)
	}
	stats := b.Stats()
	if stats.Delivered != 1 {
		t.Fatalf("Delivered count = %d, want 1", stats.Delivered)
	}
	if stats.DisassembleFailures != 1 || stats.InstallFailures != 1 || stats.CalibrateFailures != 1 || stats.InspectFailures != 1 || stats.DeliverFailures != 1 {
		t.Fatalf("failure counters on a delivered order = %+v, want one rejection per step", stats)
	}
}

func TestStatsCountEveryStepAndFailure(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerSlot(t, b, "gearbox", false)
	registerPart(t, b, "p-1", "SPEC-A", 10)
	registerPart(t, b, "p-2", "SPEC-A", 20)
	registerPart(t, b, "p-3", "SPEC-A", 30)

	openOrder(t, b, "ord-a", "rig-a", "SPEC-A")
	if err := b.Calibrate("ord-a", 0.2); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Calibrate before disassembly error = %v, want ErrStepOrder", err)
	}
	disassemble(t, b, "ord-a")
	disassemble(t, b, "ord-a")
	installPart(t, b, "ord-a", "p-1", "axle", true)
	calibrate(t, b, "ord-a", 0.2)
	inspect(t, b, "ord-a")
	deliver(t, b, "ord-a")

	openOrder(t, b, "ord-b", "rig-b", "SPEC-A")
	if err := b.InstallPart("ord-b", "p-2", "axle", true); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("InstallPart before disassembly error = %v, want ErrStepOrder", err)
	}
	disassemble(t, b, "ord-b")
	installPart(t, b, "ord-b", "p-2", "axle", true)
	calibrate(t, b, "ord-b", 0.9)
	if err := b.Inspect("ord-b"); !errors.Is(err, impl.ErrInspectFail) {
		t.Fatalf("Inspect beyond the tolerance error = %v, want ErrInspectFail", err)
	}
	if err := b.Deliver("ord-b"); !errors.Is(err, impl.ErrStepOrder) {
		t.Fatalf("Deliver after the failed inspection error = %v, want ErrStepOrder", err)
	}
	disassemble(t, b, "ord-b")
	installPart(t, b, "ord-b", "p-3", "gearbox", false)
	calibrate(t, b, "ord-b", 0.1)
	inspect(t, b, "ord-b")
	deliver(t, b, "ord-b")

	want := impl.RepairStats{
		Orders:              2,
		Disassembled:        3,
		Installed:           3,
		Calibrated:          3,
		Inspected:           2,
		Delivered:           2,
		PartUses:            3,
		InstallFailures:     1,
		CalibrateFailures:   1,
		InspectFailures:     1,
		DeliverFailures:     1,
		DisassembleFailures: 0,
		Reworked:            0,
	}
	if got := b.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
}

func TestSnapshotRestoreContinuesIdentically(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerSlot(t, b, "gearbox", false)
	registerPart(t, b, "p-1", "SPEC-A", 25)
	registerPart(t, b, "p-2", "SPEC-A", 35)
	registerPart(t, b, "p-3", "SPEC-A", 45)
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	disassemble(t, b, "ord-1")
	installPart(t, b, "ord-1", "p-1", "axle", true)

	data1, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data1) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newBay(t, 80, 0.5)
	if err := restored.Restore(data1); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view := orderView(t, restored, "ord-1")
	if view.Step != impl.StepInstalled || len(view.Parts) != 1 || len(view.Disassemblies) != 1 {
		t.Fatalf("restored view = %+v, want step %q with one part and one record", view, impl.StepInstalled)
	}
	if got, want := restored.Stats(), b.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}

	installPart(t, b, "ord-1", "p-2", "gearbox", false)
	installPart(t, restored, "ord-1", "p-2", "gearbox", false)
	calibrate(t, b, "ord-1", 0.2)
	calibrate(t, restored, "ord-1", 0.2)

	data2, err := b.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot failed: %v", err)
	}
	resumed := newBay(t, 80, 0.5)
	if err := resumed.Restore(data2); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	resumedView := orderView(t, resumed, "ord-1")
	if resumedView.Step != impl.StepCalibrated || math.Abs(resumedView.Residual-0.2) > 1e-9 {
		t.Fatalf("resumed view = %+v, want step %q with residual 0.2", resumedView, impl.StepCalibrated)
	}
	if len(resumedView.Parts) != 2 || len(resumedView.Disassemblies) != 1 {
		t.Fatalf("resumed parts/records = %+v/%+v, want two parts and one record", resumedView.Parts, resumedView.Disassemblies)
	}
	if got, want := resumed.Stats(), b.Stats(); got != want {
		t.Fatalf("resumed stats = %+v, want %+v", got, want)
	}

	if err := resumed.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if view := orderView(t, resumed, "ord-1"); view.Step != impl.StepCalibrated || math.Abs(view.Residual-0.2) > 1e-9 {
		t.Fatalf("view after a rejected restore = %+v, want the live state untouched", view)
	}
	other := newBay(t, 90, 0.5)
	if err := other.Restore(data2); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore into a bay with another wear limit error = %v, want ErrInvalidSnapshot", err)
	}

	inspect(t, b, "ord-1")
	deliver(t, b, "ord-1")
	inspect(t, restored, "ord-1")
	deliver(t, restored, "ord-1")
	inspect(t, resumed, "ord-1")
	deliver(t, resumed, "ord-1")

	want := orderView(t, b, "ord-1")
	if got := orderView(t, restored, "ord-1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("order after the restored run = %+v, want the uninterrupted result %+v", got, want)
	}
	if got := orderView(t, resumed, "ord-1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("order after the resumed run = %+v, want the uninterrupted result %+v", got, want)
	}
	if got, wantStats := restored.Stats(), b.Stats(); got != wantStats {
		t.Fatalf("stats after the restored run = %+v, want %+v", got, wantStats)
	}
	if got, wantStats := resumed.Stats(), b.Stats(); got != wantStats {
		t.Fatalf("stats after the resumed run = %+v, want %+v", got, wantStats)
	}

	finishedData, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after delivery failed: %v", err)
	}
	finished := newBay(t, 80, 0.5)
	if err := finished.Restore(finishedData); err != nil {
		t.Fatalf("Restore of a delivered order failed: %v", err)
	}
	finishedView := orderView(t, finished, "ord-1")
	if !finishedView.Delivered || finishedView.Step != impl.StepDelivered {
		t.Fatalf("restored delivered view = %+v, want a closed order at step %q", finishedView, impl.StepDelivered)
	}
	if err := finished.Deliver("ord-1"); !errors.Is(err, impl.ErrOrderClosed) {
		t.Fatalf("Deliver after restoring a delivered order error = %v, want ErrOrderClosed", err)
	}
	if parts := partViews(t, finished, "ord-1"); len(parts) != 2 {
		t.Fatalf("restored delivered parts = %+v, want the two installed parts still readable", parts)
	}
}

func TestConcurrentInstallsStayWhole(t *testing.T) {
	b := newBay(t, 80, 0.5)
	registerSlot(t, b, "axle", true)
	registerSlot(t, b, "gearbox", false)
	for i := 1; i <= 5; i++ {
		registerPart(t, b, fmt.Sprintf("a-%d", i), "SPEC-A", i*10)
		registerPart(t, b, fmt.Sprintf("g-%d", i), "SPEC-A", i*10)
	}
	openOrder(t, b, "ord-1", "rig-1", "SPEC-A")
	disassemble(t, b, "ord-1")

	const readers = 6
	const loops = 150
	start := make(chan struct{})
	type observation struct {
		step  string
		parts []impl.PartView
		found bool
	}
	out := make(chan observation, readers*loops)
	var readersWG sync.WaitGroup
	for i := 0; i < readers; i++ {
		readersWG.Add(1)
		go func() {
			defer readersWG.Done()
			<-start
			for j := 0; j < loops; j++ {
				view, ok := b.OrderOf("ord-1")
				out <- observation{step: view.Step, parts: view.Parts, found: ok}
				runtime.Gosched()
			}
		}()
	}
	var writersWG sync.WaitGroup
	writersWG.Add(2)
	go func() {
		defer writersWG.Done()
		<-start
		for i := 1; i <= 5; i++ {
			if err := b.InstallPart("ord-1", fmt.Sprintf("a-%d", i), "axle", true); err != nil {
				t.Errorf("axle install %d failed: %v", i, err)
				return
			}
			runtime.Gosched()
		}
	}()
	go func() {
		defer writersWG.Done()
		<-start
		for i := 1; i <= 5; i++ {
			if err := b.InstallPart("ord-1", fmt.Sprintf("g-%d", i), "gearbox", false); err != nil {
				t.Errorf("gearbox install %d failed: %v", i, err)
				return
			}
			runtime.Gosched()
		}
	}()
	close(start)
	writersWG.Wait()
	readersWG.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if !obs.found {
			t.Fatal("OrderOf lost the repair order during concurrent installs")
		}
		if obs.step != impl.StepDisassembled && obs.step != impl.StepInstalled {
			t.Fatalf("observed step %q during concurrent installs", obs.step)
		}
		if obs.step == impl.StepDisassembled && len(obs.parts) != 0 {
			t.Fatalf("observed %d parts at step %q, want none before the first install", len(obs.parts), obs.step)
		}
		if obs.step == impl.StepInstalled && len(obs.parts) == 0 {
			t.Fatalf("observed step %q with no installed part", obs.step)
		}
		slots := map[string]bool{}
		for _, p := range obs.parts {
			if p.Slot == "" || p.PartID == "" || p.SpecCode != "SPEC-A" || p.Wear <= 0 {
				t.Fatalf("observed a half-filled part view %+v", p)
			}
			if slots[p.Slot] {
				t.Fatalf("observed slot %q twice in one order view", p.Slot)
			}
			slots[p.Slot] = true
			if p.Slot == "axle" && !p.Critical {
				t.Fatalf("axle part %+v lost its critical flag", p)
			}
			if p.Slot == "gearbox" && p.Critical {
				t.Fatalf("gearbox part %+v gained a critical flag", p)
			}
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d order views, want %d", seen, readers*loops)
	}

	view := orderView(t, b, "ord-1")
	if view.Step != impl.StepInstalled || len(view.Parts) != 2 {
		t.Fatalf("final view = %+v, want step %q with both slots filled", view, impl.StepInstalled)
	}
	if view.Parts[0].PartID != "a-5" || view.Parts[1].PartID != "g-5" {
		t.Fatalf("final parts = %+v, want a-5 on the axle and g-5 on the gearbox", view.Parts)
	}
	if stats := b.Stats(); stats.PartUses != 10 || stats.Installed != 10 {
		t.Fatalf("stats after concurrent installs = %+v, want ten part uses", stats)
	}
}
