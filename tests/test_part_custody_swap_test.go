package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-18"
)

func swapConfig() impl.CustodyConfig {
	return impl.CustodyConfig{
		Equips: map[string][]impl.SlotSpec{
			"wpn-a": {
				{Slot: "grip", Kind: impl.KindGrip},
				{Slot: "barrel", Kind: impl.KindBarrel},
			},
			"wpn-b": {
				{Slot: "grip", Kind: impl.KindGrip},
				{Slot: "barrel", Kind: impl.KindBarrel},
			},
			"wpn-c": {
				{Slot: "grip", Kind: impl.KindGrip},
				{Slot: "barrel", Kind: impl.KindBarrel},
			},
		},
	}
}

func newSwap(t *testing.T) *impl.PartCustodySwap {
	t.Helper()
	p := impl.NewPartCustodySwap(swapConfig())
	if p == nil {
		t.Fatal("NewPartCustodySwap returned nil")
	}
	return p
}

func mustRegister(t *testing.T, p *impl.PartCustodySwap, partID, slotKind string, wear float64) {
	t.Helper()
	if err := p.RegisterPart(partID, slotKind, wear); err != nil {
		t.Fatalf("RegisterPart(%q, %q, %v) failed: %v", partID, slotKind, wear, err)
	}
}

func mustAttach(t *testing.T, p *impl.PartCustodySwap, equipID, slot, partID string) {
	t.Helper()
	if err := p.Attach(equipID, slot, partID); err != nil {
		t.Fatalf("Attach(%q, %q, %q) failed: %v", equipID, slot, partID, err)
	}
}

func mustDetach(t *testing.T, p *impl.PartCustodySwap, equipID, slot string) {
	t.Helper()
	if err := p.Detach(equipID, slot); err != nil {
		t.Fatalf("Detach(%q, %q) failed: %v", equipID, slot, err)
	}
}

func mustInstall(t *testing.T, p *impl.PartCustodySwap, equipID, slot, partID string) {
	t.Helper()
	if err := p.Install(equipID, slot, partID); err != nil {
		t.Fatalf("Install(%q, %q, %q) failed: %v", equipID, slot, partID, err)
	}
}

func mustWear(t *testing.T, p *impl.PartCustodySwap, partID string) float64 {
	t.Helper()
	wear, err := p.PartWear(partID)
	if err != nil {
		t.Fatalf("PartWear(%q) failed: %v", partID, err)
	}
	return wear
}

func mustCustody(t *testing.T, p *impl.PartCustodySwap, partID string) string {
	t.Helper()
	equipID, err := p.CustodyOf(partID)
	if err != nil {
		t.Fatalf("CustodyOf(%q) failed: %v", partID, err)
	}
	return equipID
}

func mustSlotKind(t *testing.T, p *impl.PartCustodySwap, equipID, slot string) string {
	t.Helper()
	kind, err := p.SlotKind(equipID, slot)
	if err != nil {
		t.Fatalf("SlotKind(%q, %q) failed: %v", equipID, slot, err)
	}
	return kind
}

func mustVacant(t *testing.T, p *impl.PartCustodySwap, equipID string) []string {
	t.Helper()
	slots, err := p.VacantSlots(equipID)
	if err != nil {
		t.Fatalf("VacantSlots(%q) failed: %v", equipID, err)
	}
	return slots
}

func TestRegisterAndAttachFillsSlot(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 25)

	if wear := mustWear(t, p, "grip-1"); wear != 25 {
		t.Fatalf("PartWear(grip-1) = %v, want 25", wear)
	}
	if custody := mustCustody(t, p, "grip-1"); custody != "" {
		t.Fatalf("CustodyOf(grip-1) = %q, want empty before Attach", custody)
	}
	stats := p.Stats()
	if stats.Parts != 1 || stats.Mounted != 0 || stats.Equips != 3 {
		t.Fatalf("Stats before Attach = %+v, want one part and three equipment", stats)
	}

	mustAttach(t, p, "wpn-a", "grip", "grip-1")
	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-a" {
		t.Fatalf("CustodyOf(grip-1) = %q, want wpn-a", custody)
	}
	if kind := mustSlotKind(t, p, "wpn-a", "grip"); kind != impl.KindGrip {
		t.Fatalf("SlotKind(wpn-a, grip) = %q, want %q", kind, impl.KindGrip)
	}
	if wear := mustWear(t, p, "grip-1"); wear != 25 {
		t.Fatalf("PartWear(grip-1) after Attach = %v, want 25", wear)
	}
	vacant := mustVacant(t, p, "wpn-a")
	if len(vacant) != 1 || vacant[0] != "barrel" {
		t.Fatalf("VacantSlots(wpn-a) = %v, want [barrel]", vacant)
	}
	stats = p.Stats()
	if stats.Mounted != 1 || stats.Spare != 0 || stats.Vacant != 5 {
		t.Fatalf("Stats after Attach = %+v, want one mounted part and five vacant slots", stats)
	}
}

func TestUnknownEquipmentOrPartRejected(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 10)

	if err := p.Attach("missing", "grip", "grip-1"); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("Attach on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if err := p.Detach("missing", "grip"); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("Detach on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if err := p.Install("wpn-a", "grip", "missing"); !errors.Is(err, impl.ErrUnknownPart) {
		t.Fatalf("Install of an unknown part error = %v, want ErrUnknownPart", err)
	}
	if _, err := p.PartWear("missing"); !errors.Is(err, impl.ErrUnknownPart) {
		t.Fatalf("PartWear of an unknown part error = %v, want ErrUnknownPart", err)
	}
	if _, err := p.CustodyOf("missing"); !errors.Is(err, impl.ErrUnknownPart) {
		t.Fatalf("CustodyOf of an unknown part error = %v, want ErrUnknownPart", err)
	}
	if _, err := p.SlotKind("missing", "grip"); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("SlotKind on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if _, err := p.VacantSlots("missing"); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("VacantSlots on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}

	if custody := mustCustody(t, p, "grip-1"); custody != "" {
		t.Fatalf("CustodyOf(grip-1) after rejected calls = %q, want empty", custody)
	}
	stats := p.Stats()
	if stats.Parts != 1 || stats.Mounted != 0 || stats.Spare != 0 {
		t.Fatalf("Stats after rejected calls = %+v, want one unmounted part", stats)
	}
}

func TestUnknownSlotRejected(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 10)

	if err := p.Attach("wpn-a", "missing", "grip-1"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("Attach on an unknown slot error = %v, want ErrUnknownSlot", err)
	}
	if err := p.Detach("wpn-a", "missing"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("Detach on an unknown slot error = %v, want ErrUnknownSlot", err)
	}
	if err := p.Install("wpn-a", "missing", "grip-1"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("Install on an unknown slot error = %v, want ErrUnknownSlot", err)
	}
	if _, err := p.SlotKind("wpn-a", "missing"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("SlotKind on an unknown slot error = %v, want ErrUnknownSlot", err)
	}

	if custody := mustCustody(t, p, "grip-1"); custody != "" {
		t.Fatalf("CustodyOf(grip-1) after rejected calls = %q, want empty", custody)
	}
}

func TestSlotKindMismatchRejected(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 30)

	if err := p.Attach("wpn-a", "barrel", "grip-1"); !errors.Is(err, impl.ErrSlotKindMismatch) {
		t.Fatalf("Attach of a grip in a barrel slot error = %v, want ErrSlotKindMismatch", err)
	}
	if custody := mustCustody(t, p, "grip-1"); custody != "" {
		t.Fatalf("CustodyOf(grip-1) after a rejected Attach = %q, want empty", custody)
	}
	vacantA := mustVacant(t, p, "wpn-a")
	if len(vacantA) != 2 {
		t.Fatalf("VacantSlots(wpn-a) after a rejected Attach = %v, want two slots", vacantA)
	}

	mustAttach(t, p, "wpn-a", "grip", "grip-1")
	mustDetach(t, p, "wpn-a", "grip")
	if err := p.Install("wpn-b", "barrel", "grip-1"); !errors.Is(err, impl.ErrSlotKindMismatch) {
		t.Fatalf("Install of a grip in a barrel slot error = %v, want ErrSlotKindMismatch", err)
	}
	if custody := mustCustody(t, p, "grip-1"); custody != "" {
		t.Fatalf("CustodyOf(grip-1) after a rejected Install = %q, want empty", custody)
	}
	vacantB := mustVacant(t, p, "wpn-b")
	if len(vacantB) != 2 {
		t.Fatalf("VacantSlots(wpn-b) after a rejected Install = %v, want two slots", vacantB)
	}
}

func TestPartInUseRejected(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 5)
	mustAttach(t, p, "wpn-a", "grip", "grip-1")

	if err := p.Attach("wpn-b", "grip", "grip-1"); !errors.Is(err, impl.ErrPartInUse) {
		t.Fatalf("Attach of a held part error = %v, want ErrPartInUse", err)
	}
	if err := p.Install("wpn-b", "grip", "grip-1"); !errors.Is(err, impl.ErrPartInUse) {
		t.Fatalf("Install of a held part error = %v, want ErrPartInUse", err)
	}
	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-a" {
		t.Fatalf("CustodyOf(grip-1) after rejected moves = %q, want wpn-a", custody)
	}
	vacantB := mustVacant(t, p, "wpn-b")
	if len(vacantB) != 2 {
		t.Fatalf("VacantSlots(wpn-b) after rejected moves = %v, want two slots", vacantB)
	}
	stats := p.Stats()
	if stats.Mounted != 1 || stats.Spare != 0 {
		t.Fatalf("Stats after rejected moves = %+v, want one mounted part", stats)
	}
}

func TestInstallRequiresDetachedPart(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 15)

	if err := p.Install("wpn-a", "grip", "grip-1"); !errors.Is(err, impl.ErrPartNotDetached) {
		t.Fatalf("Install of a never-detached part error = %v, want ErrPartNotDetached", err)
	}
	if custody := mustCustody(t, p, "grip-1"); custody != "" {
		t.Fatalf("CustodyOf(grip-1) after a rejected Install = %q, want empty", custody)
	}
	vacantA := mustVacant(t, p, "wpn-a")
	if len(vacantA) != 2 {
		t.Fatalf("VacantSlots(wpn-a) after a rejected Install = %v, want two slots", vacantA)
	}
	stats := p.Stats()
	if stats.Parts != 1 || stats.Mounted != 0 || stats.Spare != 0 {
		t.Fatalf("Stats after a rejected Install = %+v, want one never-mounted part", stats)
	}
}

func TestDetachMovesPartToSpare(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 40)
	mustAttach(t, p, "wpn-a", "grip", "grip-1")
	mustDetach(t, p, "wpn-a", "grip")

	if custody := mustCustody(t, p, "grip-1"); custody != "" {
		t.Fatalf("CustodyOf(grip-1) after Detach = %q, want empty", custody)
	}
	stats := p.Stats()
	if stats.Mounted != 0 || stats.Spare != 1 {
		t.Fatalf("Stats after Detach = %+v, want one spare part and no mounted part", stats)
	}

	mustRegister(t, p, "grip-2", impl.KindGrip, 20)
	mustAttach(t, p, "wpn-a", "grip", "grip-2")
	if custody := mustCustody(t, p, "grip-2"); custody != "wpn-a" {
		t.Fatalf("CustodyOf(grip-2) = %q, want wpn-a in the freed slot", custody)
	}
	if custody := mustCustody(t, p, "grip-1"); custody != "" {
		t.Fatalf("CustodyOf(grip-1) after the freed slot was reused = %q, want empty", custody)
	}
	stats = p.Stats()
	if stats.Mounted != 1 || stats.Spare != 1 {
		t.Fatalf("Stats after reusing the freed slot = %+v, want one mounted and one spare part", stats)
	}
}

func TestInstallMovesPartToAnotherEquipment(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 40)
	mustAttach(t, p, "wpn-a", "grip", "grip-1")
	vacantA := mustVacant(t, p, "wpn-a")
	if len(vacantA) != 1 || vacantA[0] != "barrel" {
		t.Fatalf("VacantSlots(wpn-a) before Detach = %v, want [barrel]", vacantA)
	}

	mustDetach(t, p, "wpn-a", "grip")
	mustInstall(t, p, "wpn-b", "grip", "grip-1")
	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-b" {
		t.Fatalf("CustodyOf(grip-1) after Install = %q, want wpn-b", custody)
	}

	mustRegister(t, p, "grip-2", impl.KindGrip, 10)
	mustAttach(t, p, "wpn-a", "grip", "grip-2")
	if custody := mustCustody(t, p, "grip-2"); custody != "wpn-a" {
		t.Fatalf("CustodyOf(grip-2) = %q, want wpn-a in the slot freed by the swap", custody)
	}
	vacantB := mustVacant(t, p, "wpn-b")
	if len(vacantB) != 1 || vacantB[0] != "barrel" {
		t.Fatalf("VacantSlots(wpn-b) after Install = %v, want [barrel]", vacantB)
	}
	stats := p.Stats()
	if stats.Mounted != 2 || stats.Spare != 0 {
		t.Fatalf("Stats after Install = %+v, want two mounted parts", stats)
	}
}

func TestSecondInstallBlocked(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 40)
	mustAttach(t, p, "wpn-a", "grip", "grip-1")
	mustDetach(t, p, "wpn-a", "grip")
	mustInstall(t, p, "wpn-b", "grip", "grip-1")

	if err := p.Install("wpn-c", "grip", "grip-1"); !errors.Is(err, impl.ErrPartInUse) {
		t.Fatalf("Install on a third equipment error = %v, want ErrPartInUse", err)
	}
	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-b" {
		t.Fatalf("CustodyOf(grip-1) after the blocked Install = %q, want wpn-b", custody)
	}
	vacantC := mustVacant(t, p, "wpn-c")
	if len(vacantC) != 2 {
		t.Fatalf("VacantSlots(wpn-c) after the blocked Install = %v, want two slots", vacantC)
	}
	stats := p.Stats()
	if stats.Mounted != 1 || stats.Spare != 0 {
		t.Fatalf("Stats after the blocked Install = %+v, want one mounted part", stats)
	}
}

func TestDetachEmptySlotRejected(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "barrel-1", impl.KindBarrel, 12)
	mustAttach(t, p, "wpn-a", "barrel", "barrel-1")

	if err := p.Detach("wpn-a", "grip"); !errors.Is(err, impl.ErrUnknownPart) {
		t.Fatalf("Detach on a vacant slot error = %v, want ErrUnknownPart", err)
	}
	if custody := mustCustody(t, p, "barrel-1"); custody != "wpn-a" {
		t.Fatalf("CustodyOf(barrel-1) after a rejected Detach = %q, want wpn-a", custody)
	}

	mustDetach(t, p, "wpn-a", "barrel")
	if custody := mustCustody(t, p, "barrel-1"); custody != "" {
		t.Fatalf("CustodyOf(barrel-1) after Detach = %q, want empty", custody)
	}
	stats := p.Stats()
	if stats.Mounted != 0 || stats.Spare != 1 {
		t.Fatalf("Stats after Detach = %+v, want one spare part", stats)
	}
}

func TestOccupiedSlotRejectsSecondPart(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 5)
	mustRegister(t, p, "grip-2", impl.KindGrip, 7)
	mustAttach(t, p, "wpn-a", "grip", "grip-1")

	if err := p.Attach("wpn-a", "grip", "grip-2"); !errors.Is(err, impl.ErrSlotOccupied) {
		t.Fatalf("Attach into an occupied slot error = %v, want ErrSlotOccupied", err)
	}
	if custody := mustCustody(t, p, "grip-2"); custody != "" {
		t.Fatalf("CustodyOf(grip-2) after a rejected Attach = %q, want empty", custody)
	}
	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-a" {
		t.Fatalf("CustodyOf(grip-1) after a rejected second Attach = %q, want wpn-a", custody)
	}
	stats := p.Stats()
	if stats.Mounted != 1 || stats.Spare != 0 {
		t.Fatalf("Stats after a rejected second Attach = %+v, want one mounted part", stats)
	}
}

func TestSnapshotRestoreContinuesSwapping(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 40)
	mustAttach(t, p, "wpn-a", "grip", "grip-1")

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	if err := p.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-a" {
		t.Fatalf("CustodyOf(grip-1) after a rejected Restore = %q, want wpn-a", custody)
	}

	restored := impl.NewPartCustodySwap(swapConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if custody := mustCustody(t, restored, "grip-1"); custody != "wpn-a" {
		t.Fatalf("CustodyOf(grip-1) after Restore = %q, want wpn-a", custody)
	}
	vacantA := mustVacant(t, restored, "wpn-a")
	if len(vacantA) != 1 || vacantA[0] != "barrel" {
		t.Fatalf("VacantSlots(wpn-a) after Restore = %v, want [barrel]", vacantA)
	}

	mustDetach(t, restored, "wpn-a", "grip")
	mustInstall(t, restored, "wpn-b", "grip", "grip-1")
	if custody := mustCustody(t, restored, "grip-1"); custody != "wpn-b" {
		t.Fatalf("CustodyOf(grip-1) after a restored swap = %q, want wpn-b", custody)
	}
	vacantB := mustVacant(t, restored, "wpn-b")
	if len(vacantB) != 1 || vacantB[0] != "barrel" {
		t.Fatalf("VacantSlots(wpn-b) after a restored swap = %v, want [barrel]", vacantB)
	}
}

func TestConcurrentDetachAndInstallSerialize(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 40)
	mustAttach(t, p, "wpn-a", "grip", "grip-1")

	start := make(chan struct{})
	var wg sync.WaitGroup
	var detachErr, installErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		detachErr = p.Detach("wpn-a", "grip")
	}()
	go func() {
		defer wg.Done()
		<-start
		installErr = p.Install("wpn-b", "grip", "grip-1")
	}()
	close(start)
	wg.Wait()

	custody, err := p.CustodyOf("grip-1")
	if err != nil {
		t.Fatalf("CustodyOf after the race failed: %v", err)
	}
	switch {
	case detachErr == nil && installErr == nil:
		if custody != "wpn-b" {
			t.Fatalf("CustodyOf after Detach then Install = %q, want wpn-b", custody)
		}
	case detachErr == nil && errors.Is(installErr, impl.ErrPartInUse):
		if custody != "" {
			t.Fatalf("CustodyOf after a blocked Install then Detach = %q, want empty", custody)
		}
	default:
		t.Fatalf("unexpected race outcome: Detach=%v Install=%v", detachErr, installErr)
	}
	stats := p.Stats()
	if stats.Mounted+stats.Spare != 1 {
		t.Fatalf("Stats after the race = %+v, want the part in exactly one place", stats)
	}
}

func TestStatsTrackPartsAndVacancies(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 30)
	mustRegister(t, p, "barrel-1", impl.KindBarrel, 20)
	mustRegister(t, p, "grip-2", impl.KindGrip, 10)

	stats := p.Stats()
	if stats.Parts != 3 || stats.Mounted != 0 || stats.Spare != 0 || stats.Equips != 3 || stats.Vacant != 6 {
		t.Fatalf("Stats at start = %+v, want three parts and six vacant slots", stats)
	}

	mustAttach(t, p, "wpn-a", "grip", "grip-1")
	mustAttach(t, p, "wpn-a", "barrel", "barrel-1")
	stats = p.Stats()
	if stats.Mounted != 2 || stats.Spare != 0 || stats.Vacant != 4 {
		t.Fatalf("Stats with two mounted parts = %+v, want two mounted and four vacant slots", stats)
	}

	mustDetach(t, p, "wpn-a", "grip")
	stats = p.Stats()
	if stats.Mounted != 1 || stats.Spare != 1 || stats.Vacant != 5 {
		t.Fatalf("Stats after Detach = %+v, want one mounted, one spare and five vacant slots", stats)
	}

	mustInstall(t, p, "wpn-b", "grip", "grip-1")
	stats = p.Stats()
	if stats.Mounted != 2 || stats.Spare != 0 || stats.Vacant != 4 {
		t.Fatalf("Stats after Install = %+v, want two mounted and four vacant slots", stats)
	}
}

func TestRepeatedSwapsKeepSingleCustody(t *testing.T) {
	p := newSwap(t)
	mustRegister(t, p, "grip-1", impl.KindGrip, 40)
	mustAttach(t, p, "wpn-a", "grip", "grip-1")
	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-a" {
		t.Fatalf("CustodyOf(grip-1) = %q, want wpn-a", custody)
	}

	mustDetach(t, p, "wpn-a", "grip")
	if custody := mustCustody(t, p, "grip-1"); custody != "" {
		t.Fatalf("CustodyOf(grip-1) after Detach = %q, want empty", custody)
	}
	mustInstall(t, p, "wpn-b", "grip", "grip-1")
	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-b" {
		t.Fatalf("CustodyOf(grip-1) after the first swap = %q, want wpn-b", custody)
	}
	if err := p.Install("wpn-c", "grip", "grip-1"); !errors.Is(err, impl.ErrPartInUse) {
		t.Fatalf("Install while wpn-b holds the part error = %v, want ErrPartInUse", err)
	}

	mustDetach(t, p, "wpn-b", "grip")
	mustRegister(t, p, "grip-2", impl.KindGrip, 5)
	mustAttach(t, p, "wpn-b", "grip", "grip-2")
	if custody := mustCustody(t, p, "grip-2"); custody != "wpn-b" {
		t.Fatalf("CustodyOf(grip-2) = %q, want wpn-b in the freed slot", custody)
	}
	mustInstall(t, p, "wpn-c", "grip", "grip-1")
	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-c" {
		t.Fatalf("CustodyOf(grip-1) after the second swap = %q, want wpn-c", custody)
	}
	if err := p.Install("wpn-a", "grip", "grip-1"); !errors.Is(err, impl.ErrPartInUse) {
		t.Fatalf("Install while wpn-c holds the part error = %v, want ErrPartInUse", err)
	}

	if custody := mustCustody(t, p, "grip-1"); custody != "wpn-c" {
		t.Fatalf("CustodyOf(grip-1) at the end = %q, want wpn-c", custody)
	}
	stats := p.Stats()
	if stats.Mounted != 2 || stats.Spare != 0 || stats.Vacant != 4 {
		t.Fatalf("Stats after repeated swaps = %+v, want two mounted parts and four vacant slots", stats)
	}
}
