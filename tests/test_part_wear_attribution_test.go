package task

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-16"
)

func newWear(t *testing.T, cfg impl.WearConfig) *impl.PartWearAttribution {
	t.Helper()
	p := impl.NewPartWearAttribution(cfg)
	if p == nil {
		t.Fatal("NewPartWearAttribution returned nil")
	}
	return p
}

func testWearConfig() impl.WearConfig {
	return impl.WearConfig{
		Equipments:      []string{"eq-1", "eq-2"},
		BladeLimit:      30,
		GuardLimit:      20,
		ShoulderLimit:   25,
		RingLimit:       10,
		GradeThresholds: map[string]float64{"tempered": 40, "reinforced": 60},
	}
}

func mustImpact(t *testing.T, p *impl.PartWearAttribution, equipID, impactID, slot, damageType string, amount float64, deflected bool) impl.ImpactResult {
	t.Helper()
	res, err := p.Impact(equipID, impactID, slot, damageType, amount, deflected)
	if err != nil {
		t.Fatalf("Impact(%q, %q, %q, %q, %v, %v) failed: %v", equipID, impactID, slot, damageType, amount, deflected, err)
	}
	return res
}

func mustWear(t *testing.T, p *impl.PartWearAttribution, equipID, slot string) float64 {
	t.Helper()
	wear, err := p.WearOf(equipID, slot)
	if err != nil {
		t.Fatalf("WearOf(%q, %q) failed: %v", equipID, slot, err)
	}
	return wear
}

func mustTotal(t *testing.T, p *impl.PartWearAttribution, equipID string) float64 {
	t.Helper()
	total, err := p.TotalWear(equipID)
	if err != nil {
		t.Fatalf("TotalWear(%q) failed: %v", equipID, err)
	}
	return total
}

func mustJudge(t *testing.T, p *impl.PartWearAttribution, equipID, slot string) impl.PartState {
	t.Helper()
	state, err := p.Judge(equipID, slot)
	if err != nil {
		t.Fatalf("Judge(%q, %q) failed: %v", equipID, slot, err)
	}
	return state
}

func TestNewRegistersFourSlotsPerEquipment(t *testing.T) {
	p := newWear(t, testWearConfig())

	for _, equipID := range []string{"eq-1", "eq-2"} {
		for _, slot := range []string{impl.SlotBlade, impl.SlotGuard, impl.SlotShoulder, impl.SlotRing} {
			if wear := mustWear(t, p, equipID, slot); wear != 0 {
				t.Fatalf("WearOf(%q, %q) = %v, want 0 on a fresh equipment", equipID, slot, wear)
			}
			if state := mustJudge(t, p, equipID, slot); state != impl.PartIntact {
				t.Fatalf("Judge(%q, %q) = %v, want PartIntact on a fresh slot", equipID, slot, state)
			}
		}
		if total := mustTotal(t, p, equipID); total != 0 {
			t.Fatalf("TotalWear(%q) = %v, want 0", equipID, total)
		}
	}

	views, err := p.Availability("eq-1")
	if err != nil {
		t.Fatalf("Availability(eq-1) failed: %v", err)
	}
	wantSlots := []string{impl.SlotBlade, impl.SlotGuard, impl.SlotShoulder, impl.SlotRing}
	if len(views) != 4 {
		t.Fatalf("Availability(eq-1) returned %d slots, want 4", len(views))
	}
	for i, view := range views {
		if view.Slot != wantSlots[i] {
			t.Fatalf("Availability(eq-1)[%d].Slot = %q, want %q", i, view.Slot, wantSlots[i])
		}
		if view.Threshold <= 0 || view.Remaining != view.Threshold || !view.EquipUsable {
			t.Fatalf("availability of a fresh slot = %+v, want a positive threshold, full remaining and a usable equipment", view)
		}
	}

	stats := p.Stats()
	if stats.Equipments != 2 {
		t.Fatalf("Stats().Equipments = %d, want 2", stats.Equipments)
	}
	for _, slot := range wantSlots {
		if stat, ok := stats.BySlot[slot]; !ok || stat.Impacts != 0 || stat.Wear != 0 {
			t.Fatalf("Stats().BySlot[%q] = %+v, %v, want a zero slot counter", slot, stat, ok)
		}
	}

	if _, err := p.WearOf("eq-missing", impl.SlotBlade); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("WearOf on an unregistered equipment error = %v, want ErrUnknownEquip", err)
	}
	if _, err := p.TotalWear("eq-missing"); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("TotalWear on an unregistered equipment error = %v, want ErrUnknownEquip", err)
	}
	if _, err := p.Judge("eq-1", "tail"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("Judge on an unknown slot error = %v, want ErrUnknownSlot", err)
	}
	if _, err := p.Availability("eq-missing"); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("Availability on an unregistered equipment error = %v, want ErrUnknownEquip", err)
	}
}

func TestImpactAttributionByDamageType(t *testing.T) {
	p := newWear(t, testWearConfig())

	slash := mustImpact(t, p, "eq-1", "i-slash", impl.SlotBlade, impl.DamageSlash, 4, false)
	if slash.ImpactID != "i-slash" || slash.EquipID != "eq-1" || slash.DamageType != impl.DamageSlash {
		t.Fatalf("slash result = %+v, want the submitted impact identity", slash)
	}
	if slash.Amount != 4 || slash.Deflected || slash.Repeated {
		t.Fatalf("slash result = %+v, want amount 4, no deflection and no replay", slash)
	}
	if !slices.Equal(slash.Slots, []string{impl.SlotBlade}) {
		t.Fatalf("slash slots = %v, want [blade]", slash.Slots)
	}
	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 4 {
		t.Fatalf("blade wear after a slash impact = %v, want 4", wear)
	}

	pierce := mustImpact(t, p, "eq-1", "i-pierce", impl.SlotRing, impl.DamagePierce, 2.5, false)
	if !slices.Equal(pierce.Slots, []string{impl.SlotRing}) {
		t.Fatalf("pierce slots = %v, want [ring]", pierce.Slots)
	}
	if wear := mustWear(t, p, "eq-1", impl.SlotRing); wear != 2.5 {
		t.Fatalf("ring wear after a pierce impact = %v, want 2.5", wear)
	}
	if total := mustTotal(t, p, "eq-1"); total != 6.5 {
		t.Fatalf("TotalWear(eq-1) = %v, want 6.5", total)
	}
	if stats := p.Stats(); stats.Impacts != 2 || stats.BySlot[impl.SlotBlade].Impacts != 1 || stats.BySlot[impl.SlotRing].Impacts != 1 {
		t.Fatalf("Stats after two impacts = %+v, want one slash and one pierce impact", stats)
	}
}

func TestBluntImpulseWearsBothSlotsInFull(t *testing.T) {
	p := newWear(t, testWearConfig())

	first := mustImpact(t, p, "eq-1", "i-blunt-1", impl.SlotGuard, impl.DamageBlunt, 3, false)
	if !slices.Equal(first.Slots, []string{impl.SlotGuard, impl.SlotShoulder}) {
		t.Fatalf("blunt slots = %v, want [guard shoulder]", first.Slots)
	}
	if guard := mustWear(t, p, "eq-1", impl.SlotGuard); guard != 3 {
		t.Fatalf("guard wear = %v, want 3", guard)
	}
	if shoulder := mustWear(t, p, "eq-1", impl.SlotShoulder); shoulder != 3 {
		t.Fatalf("shoulder wear = %v, want 3", shoulder)
	}
	if total := mustTotal(t, p, "eq-1"); total != 6 {
		t.Fatalf("TotalWear = %v, want 6 because both blunt slots carry the full impulse", total)
	}

	second := mustImpact(t, p, "eq-1", "i-blunt-2", impl.SlotShoulder, impl.DamageBlunt, 1.5, false)
	if !slices.Equal(second.Slots, []string{impl.SlotGuard, impl.SlotShoulder}) {
		t.Fatalf("second blunt slots = %v, want [guard shoulder]", second.Slots)
	}
	if guard, shoulder := mustWear(t, p, "eq-1", impl.SlotGuard), mustWear(t, p, "eq-1", impl.SlotShoulder); guard != 4.5 || shoulder != 4.5 {
		t.Fatalf("wear after two blunt impacts = guard %v, shoulder %v, want 4.5 each", guard, shoulder)
	}
	if blade := mustWear(t, p, "eq-1", impl.SlotBlade); blade != 0 {
		t.Fatalf("blade wear after blunt impacts = %v, want 0", blade)
	}
	if ring := mustWear(t, p, "eq-1", impl.SlotRing); ring != 0 {
		t.Fatalf("ring wear after blunt impacts = %v, want 0", ring)
	}
}

func TestUnknownDamageTypeLeavesWearUntouched(t *testing.T) {
	p := newWear(t, testWearConfig())
	mustImpact(t, p, "eq-1", "ok-1", impl.SlotBlade, impl.DamageSlash, 5, false)

	if _, err := p.Impact("eq-1", "bad-1", impl.SlotGuard, "fire", 7, false); !errors.Is(err, impl.ErrUnknownDamageType) {
		t.Fatalf("unknown damage type error = %v, want ErrUnknownDamageType", err)
	}
	for _, slot := range []string{impl.SlotBlade, impl.SlotGuard, impl.SlotShoulder, impl.SlotRing} {
		want := 0.0
		if slot == impl.SlotBlade {
			want = 5
		}
		if wear := mustWear(t, p, "eq-1", slot); wear != want {
			t.Fatalf("wear of %q after a rejected damage type = %v, want %v", slot, wear, want)
		}
	}
	if total := mustTotal(t, p, "eq-1"); total != 5 {
		t.Fatalf("TotalWear after a rejected damage type = %v, want 5", total)
	}
	if stats := p.Stats(); stats.Impacts != 1 {
		t.Fatalf("Stats().Impacts after a rejected damage type = %d, want 1", stats.Impacts)
	}

	reused := mustImpact(t, p, "eq-1", "bad-1", impl.SlotGuard, impl.DamageBlunt, 2, false)
	if reused.Repeated || !slices.Equal(reused.Slots, []string{impl.SlotGuard, impl.SlotShoulder}) {
		t.Fatalf("reused impact number result = %+v, want a fresh blunt attribution", reused)
	}
	if stats := p.Stats(); stats.Impacts != 2 || stats.BySlot[impl.SlotGuard].Impacts != 1 {
		t.Fatalf("Stats after reusing a rejected impact number = %+v, want two registered impacts", stats)
	}
}

func TestSlotMismatchRejectedWithoutAttribution(t *testing.T) {
	p := newWear(t, testWearConfig())
	mustImpact(t, p, "eq-1", "m-ok", impl.SlotBlade, impl.DamageSlash, 2, false)

	if _, err := p.Impact("eq-1", "m-1", impl.SlotGuard, impl.DamageSlash, 3, false); !errors.Is(err, impl.ErrSlotMismatch) {
		t.Fatalf("slash on the guard error = %v, want ErrSlotMismatch", err)
	}
	if _, err := p.Impact("eq-1", "m-2", impl.SlotBlade, impl.DamageBlunt, 3, false); !errors.Is(err, impl.ErrSlotMismatch) {
		t.Fatalf("blunt on the blade error = %v, want ErrSlotMismatch", err)
	}
	if _, err := p.Impact("eq-1", "m-3", impl.SlotShoulder, impl.DamagePierce, 3, false); !errors.Is(err, impl.ErrSlotMismatch) {
		t.Fatalf("pierce on the shoulder error = %v, want ErrSlotMismatch", err)
	}
	if _, err := p.Impact("eq-1", "m-4", "tail", impl.DamageSlash, 3, false); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("unknown slot error = %v, want ErrUnknownSlot", err)
	}

	if blade := mustWear(t, p, "eq-1", impl.SlotBlade); blade != 2 {
		t.Fatalf("blade wear after rejected impacts = %v, want 2", blade)
	}
	if total := mustTotal(t, p, "eq-1"); total != 2 {
		t.Fatalf("TotalWear after rejected impacts = %v, want 2", total)
	}
	if stats := p.Stats(); stats.Impacts != 1 {
		t.Fatalf("Stats().Impacts after rejected impacts = %d, want 1", stats.Impacts)
	}
}

func TestNonPositiveAmountRejected(t *testing.T) {
	p := newWear(t, testWearConfig())
	mustImpact(t, p, "eq-1", "amount-ok", impl.SlotBlade, impl.DamageSlash, 1.5, false)

	badAmounts := []float64{0, -3, math.NaN(), math.Inf(1)}
	for i, amount := range badAmounts {
		if _, err := p.Impact("eq-1", fmt.Sprintf("amount-bad-%d", i), impl.SlotBlade, impl.DamageSlash, amount, false); !errors.Is(err, impl.ErrInvalidAmount) {
			t.Fatalf("impact with amount %v error = %v, want ErrInvalidAmount", amount, err)
		}
	}
	if blade := mustWear(t, p, "eq-1", impl.SlotBlade); blade != 1.5 {
		t.Fatalf("blade wear after invalid amounts = %v, want 1.5", blade)
	}
	if stats := p.Stats(); stats.Impacts != 1 {
		t.Fatalf("Stats().Impacts after invalid amounts = %d, want 1", stats.Impacts)
	}

	if _, err := p.Impact("eq-missing", "amount-x", impl.SlotBlade, impl.DamageSlash, 1, false); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("impact on an unregistered equipment error = %v, want ErrUnknownEquip", err)
	}
}

func TestRepeatedImpactNumberReturnsFirstResult(t *testing.T) {
	p := newWear(t, testWearConfig())
	first := mustImpact(t, p, "eq-1", "dup-1", impl.SlotBlade, impl.DamageSlash, 10, false)
	if first.Amount != 10 || first.Repeated {
		t.Fatalf("first result = %+v, want amount 10 and no replay marker", first)
	}

	second := mustImpact(t, p, "eq-1", "dup-1", impl.SlotBlade, impl.DamageSlash, 25, false)
	if second.Amount != 10 || !second.Repeated {
		t.Fatalf("second result = %+v, want the original amount 10 marked as a replay", second)
	}
	if !slices.Equal(second.Slots, []string{impl.SlotBlade}) {
		t.Fatalf("second result slots = %v, want the original [blade]", second.Slots)
	}
	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 10 {
		t.Fatalf("blade wear after a repeated impact number = %v, want 10", wear)
	}

	third := mustImpact(t, p, "eq-1", "dup-1", impl.SlotBlade, impl.DamageSlash, 100, false)
	if third.Amount != 10 || !third.Repeated {
		t.Fatalf("third result = %+v, want the original amount 10 marked as a replay", third)
	}
	if total := mustTotal(t, p, "eq-1"); total != 10 {
		t.Fatalf("TotalWear after repeated submissions = %v, want 10", total)
	}
	stats := p.Stats()
	if stats.Impacts != 1 || stats.Replayed != 2 {
		t.Fatalf("Stats after repeated submissions = %+v, want one registered impact and two replays", stats)
	}
	if stat := stats.BySlot[impl.SlotBlade]; stat.Impacts != 1 || stat.Wear != 10 {
		t.Fatalf("blade slot stat = %+v, want one impact and wear 10", stat)
	}
}

func TestFractionalImpulsesAccumulateExactly(t *testing.T) {
	p := newWear(t, testWearConfig())
	mustImpact(t, p, "eq-1", "frac-1", impl.SlotBlade, impl.DamageSlash, 0.5, false)
	mustImpact(t, p, "eq-1", "frac-2", impl.SlotBlade, impl.DamageSlash, 0.25, false)
	mustImpact(t, p, "eq-1", "frac-3", impl.SlotBlade, impl.DamageSlash, 0.125, false)

	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 0.875 {
		t.Fatalf("blade wear after fractional impulses = %v, want the exact sum 0.875", wear)
	}
	if total := mustTotal(t, p, "eq-1"); total != 0.875 {
		t.Fatalf("TotalWear after fractional impulses = %v, want 0.875", total)
	}
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartWorn {
		t.Fatalf("blade state after fractional impulses = %v, want PartWorn", state)
	}
	if stats := p.Stats(); stats.Impacts != 3 || stats.BySlot[impl.SlotBlade].Impacts != 3 || stats.BySlot[impl.SlotBlade].Wear != 0.875 {
		t.Fatalf("Stats after fractional impulses = %+v, want three impacts totalling 0.875", stats)
	}
}

func TestRepairLowersWearAndRejectsBadAmount(t *testing.T) {
	p := newWear(t, testWearConfig())
	mustImpact(t, p, "eq-1", "repair-1", impl.SlotBlade, impl.DamageSlash, 12.5, false)
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartWorn {
		t.Fatalf("blade state before repair = %v, want PartWorn", state)
	}

	if err := p.Repair("eq-1", impl.SlotBlade, 5); err != nil {
		t.Fatalf("Repair(5) failed: %v", err)
	}
	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 7.5 {
		t.Fatalf("blade wear after Repair(5) = %v, want 7.5", wear)
	}
	if err := p.Repair("eq-1", impl.SlotBlade, 100); err != nil {
		t.Fatalf("Repair above the recorded wear failed: %v", err)
	}
	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 0 {
		t.Fatalf("blade wear after an oversized Repair = %v, want the floor 0", wear)
	}
	if err := p.Repair("eq-1", impl.SlotBlade, -1); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("Repair(-1) error = %v, want ErrInvalidAmount", err)
	}
	if err := p.Repair("eq-1", impl.SlotBlade, 0); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("Repair(0) error = %v, want ErrInvalidAmount", err)
	}
	if err := p.Repair("eq-missing", impl.SlotBlade, 1); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("Repair on an unregistered equipment error = %v, want ErrUnknownEquip", err)
	}
	if err := p.Repair("eq-1", "tail", 1); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("Repair on an unknown slot error = %v, want ErrUnknownSlot", err)
	}

	mustImpact(t, p, "eq-1", "repair-2", impl.SlotBlade, impl.DamageSlash, 40, false)
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartFailed {
		t.Fatalf("blade state above the threshold = %v, want PartFailed", state)
	}
	if err := p.Repair("eq-1", impl.SlotBlade, 15); err != nil {
		t.Fatalf("Repair on a failed slot failed: %v", err)
	}
	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 25 {
		t.Fatalf("blade wear after repairing a failed slot = %v, want 25", wear)
	}
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartWorn {
		t.Fatalf("blade state after repairing below the threshold = %v, want PartWorn", state)
	}
	if stats := p.Stats(); stats.Repairs != 3 {
		t.Fatalf("Stats().Repairs = %d, want 3 accepted repairs", stats.Repairs)
	}
}

func TestJudgeAtFailureThreshold(t *testing.T) {
	p := newWear(t, testWearConfig())

	mustImpact(t, p, "eq-1", "judge-1", impl.SlotBlade, impl.DamageSlash, 29.5, false)
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartWorn {
		t.Fatalf("blade state below the threshold = %v, want PartWorn", state)
	}
	if state := mustJudge(t, p, "eq-1", impl.SlotGuard); state != impl.PartIntact {
		t.Fatalf("untouched guard state = %v, want PartIntact", state)
	}

	mustImpact(t, p, "eq-1", "judge-2", impl.SlotBlade, impl.DamageSlash, 0.5, false)
	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 30 {
		t.Fatalf("blade wear = %v, want exactly the threshold 30", wear)
	}
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartFailed {
		t.Fatalf("blade state exactly at the threshold = %v, want PartFailed", state)
	}

	mustImpact(t, p, "eq-1", "judge-3", impl.SlotBlade, impl.DamageSlash, 7, false)
	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 37 {
		t.Fatalf("blade wear after a post-failure impact = %v, want 37", wear)
	}
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartFailed {
		t.Fatalf("blade state after a post-failure impact = %v, want PartFailed", state)
	}
	if total := mustTotal(t, p, "eq-1"); total != 37 {
		t.Fatalf("TotalWear = %v, want 37", total)
	}
}

func TestReplacePartResetsOnlyItsSlot(t *testing.T) {
	p := newWear(t, testWearConfig())
	mustImpact(t, p, "eq-1", "replace-1", impl.SlotBlade, impl.DamageSlash, 35, false)
	mustImpact(t, p, "eq-1", "replace-2", impl.SlotGuard, impl.DamageBlunt, 4, false)
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartFailed {
		t.Fatalf("blade state before replacement = %v, want PartFailed", state)
	}

	if err := p.ReplacePart("eq-1", impl.SlotBlade, "reinforced"); err != nil {
		t.Fatalf("ReplacePart failed: %v", err)
	}
	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 0 {
		t.Fatalf("blade wear after replacement = %v, want 0", wear)
	}
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartIntact {
		t.Fatalf("blade state after replacement = %v, want PartIntact", state)
	}
	views, err := p.Availability("eq-1")
	if err != nil {
		t.Fatalf("Availability failed: %v", err)
	}
	if views[0].Threshold != 60 || views[0].Grade != "reinforced" || views[0].Remaining != 60 {
		t.Fatalf("blade view after replacement = %+v, want the reinforced threshold 60 and grade", views[0])
	}
	if guard, shoulder := mustWear(t, p, "eq-1", impl.SlotGuard), mustWear(t, p, "eq-1", impl.SlotShoulder); guard != 4 || shoulder != 4 {
		t.Fatalf("other slots after replacing the blade = guard %v, shoulder %v, want 4 each", guard, shoulder)
	}

	if err := p.ReplacePart("eq-1", impl.SlotBlade, "mythic"); !errors.Is(err, impl.ErrUnknownGrade) {
		t.Fatalf("replacement with an unregistered grade error = %v, want ErrUnknownGrade", err)
	}
	views, err = p.Availability("eq-1")
	if err != nil {
		t.Fatalf("Availability after a rejected replacement failed: %v", err)
	}
	if views[0].Threshold != 60 || views[0].Grade != "reinforced" || views[0].Wear != 0 {
		t.Fatalf("blade view after a rejected replacement = %+v, want the reinforced blade unchanged", views[0])
	}
	if err := p.ReplacePart("eq-1", "tail", "reinforced"); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("replacement on an unknown slot error = %v, want ErrUnknownSlot", err)
	}
	if err := p.ReplacePart("eq-missing", impl.SlotBlade, "reinforced"); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("replacement on an unregistered equipment error = %v, want ErrUnknownEquip", err)
	}

	mustImpact(t, p, "eq-1", "replace-3", impl.SlotBlade, impl.DamageSlash, 60, false)
	if state := mustJudge(t, p, "eq-1", impl.SlotBlade); state != impl.PartFailed {
		t.Fatalf("replaced blade state at the new threshold = %v, want PartFailed", state)
	}
	if stats := p.Stats(); stats.Replacements != 1 {
		t.Fatalf("Stats().Replacements = %d, want 1", stats.Replacements)
	}
}

func TestAvailabilityRemainingAndEquipmentUsability(t *testing.T) {
	p := newWear(t, testWearConfig())
	mustImpact(t, p, "eq-1", "avail-1", impl.SlotBlade, impl.DamageSlash, 10, false)
	mustImpact(t, p, "eq-1", "avail-2", impl.SlotGuard, impl.DamageBlunt, 5, false)
	mustImpact(t, p, "eq-1", "avail-3", impl.SlotRing, impl.DamagePierce, 10, false)

	views, err := p.Availability("eq-1")
	if err != nil {
		t.Fatalf("Availability(eq-1) failed: %v", err)
	}
	if len(views) != 4 {
		t.Fatalf("Availability(eq-1) returned %d rows, want 4", len(views))
	}
	wantSlots := []string{impl.SlotBlade, impl.SlotGuard, impl.SlotShoulder, impl.SlotRing}
	for i, view := range views {
		if view.Slot != wantSlots[i] {
			t.Fatalf("row %d slot = %q, want %q", i, view.Slot, wantSlots[i])
		}
		if view.EquipUsable {
			t.Fatalf("row %d of an equipment with a failed ring reports usable", i)
		}
		if view.Remaining < 0 || view.Remaining != view.Threshold-view.Wear {
			t.Fatalf("row %d = %+v, want remaining equal to threshold minus wear and never negative", i, view)
		}
	}
	if views[0].Wear != 10 || views[0].Threshold != 30 || views[0].Remaining != 20 || views[0].State != impl.PartWorn {
		t.Fatalf("blade row = %+v, want 10 worn of 30 with 20 remaining", views[0])
	}
	if views[1].Wear != 5 || views[1].Remaining != 15 || views[1].State != impl.PartWorn {
		t.Fatalf("guard row = %+v, want 5 worn of 20 with 15 remaining", views[1])
	}
	if views[2].Wear != 5 || views[2].Remaining != 20 || views[2].State != impl.PartWorn {
		t.Fatalf("shoulder row = %+v, want 5 worn of 25 with 20 remaining", views[2])
	}
	if views[3].Wear != 10 || views[3].Remaining != 0 || views[3].State != impl.PartFailed {
		t.Fatalf("ring row = %+v, want a failed slot with no remaining impulse", views[3])
	}

	fresh, err := p.Availability("eq-2")
	if err != nil {
		t.Fatalf("Availability(eq-2) failed: %v", err)
	}
	for _, view := range fresh {
		if !view.EquipUsable || view.State != impl.PartIntact || view.Remaining != view.Threshold {
			t.Fatalf("fresh equipment row = %+v, want an intact, fully usable slot", view)
		}
	}
	if _, err := p.Availability("eq-missing"); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("Availability on an unregistered equipment error = %v, want ErrUnknownEquip", err)
	}
}

func TestStatsAccumulatePerSlotAndIgnoreRejections(t *testing.T) {
	p := newWear(t, testWearConfig())
	mustImpact(t, p, "eq-1", "stat-1", impl.SlotBlade, impl.DamageSlash, 5, false)
	mustImpact(t, p, "eq-1", "stat-2", impl.SlotGuard, impl.DamageBlunt, 2, false)
	mustImpact(t, p, "eq-1", "stat-3", impl.SlotRing, impl.DamagePierce, 3, false)

	before := p.Stats()
	if before.Impacts != 3 {
		t.Fatalf("Stats().Impacts = %d, want 3", before.Impacts)
	}
	wantBySlot := map[string]impl.SlotStat{
		impl.SlotBlade:    {Impacts: 1, Wear: 5},
		impl.SlotGuard:    {Impacts: 1, Wear: 2},
		impl.SlotShoulder: {Impacts: 1, Wear: 2},
		impl.SlotRing:     {Impacts: 1, Wear: 3},
	}
	if !reflect.DeepEqual(before.BySlot, wantBySlot) {
		t.Fatalf("Stats().BySlot = %+v, want %+v", before.BySlot, wantBySlot)
	}
	if total := mustTotal(t, p, "eq-1"); total != 12 {
		t.Fatalf("TotalWear = %v, want 12", total)
	}

	if _, err := p.Impact("eq-1", "stat-bad-1", impl.SlotBlade, "fire", 9, false); !errors.Is(err, impl.ErrUnknownDamageType) {
		t.Fatalf("rejected damage type error = %v, want ErrUnknownDamageType", err)
	}
	if _, err := p.Impact("eq-1", "stat-bad-2", impl.SlotGuard, impl.DamageSlash, 9, false); !errors.Is(err, impl.ErrSlotMismatch) {
		t.Fatalf("rejected slot error = %v, want ErrSlotMismatch", err)
	}
	if _, err := p.Impact("eq-1", "stat-bad-3", impl.SlotBlade, impl.DamageSlash, 0, false); !errors.Is(err, impl.ErrInvalidAmount) {
		t.Fatalf("rejected amount error = %v, want ErrInvalidAmount", err)
	}
	if afterRejections := p.Stats(); !reflect.DeepEqual(afterRejections, before) {
		t.Fatalf("Stats after rejected impacts = %+v, want unchanged %+v", afterRejections, before)
	}

	if err := p.Repair("eq-1", impl.SlotBlade, 2); err != nil {
		t.Fatalf("Repair failed: %v", err)
	}
	if err := p.ReplacePart("eq-1", impl.SlotGuard, "tempered"); err != nil {
		t.Fatalf("ReplacePart failed: %v", err)
	}
	after := p.Stats()
	if after.Repairs != 1 || after.Replacements != 1 || after.Impacts != 3 || after.Replayed != 0 {
		t.Fatalf("Stats after repair and replacement = %+v, want counters that only grew", after)
	}
	if after.BySlot[impl.SlotBlade].Wear != 5 || after.BySlot[impl.SlotGuard].Wear != 2 || after.BySlot[impl.SlotGuard].Impacts != 1 {
		t.Fatalf("per-slot totals after repair and replacement = %+v, want the accumulated impact history", after.BySlot)
	}
}

func TestSnapshotRestoreKeepsWearGradesAndImpactNumbers(t *testing.T) {
	p := newWear(t, testWearConfig())
	mustImpact(t, p, "eq-1", "snap-1", impl.SlotBlade, impl.DamageSlash, 6.5, false)
	mustImpact(t, p, "eq-1", "snap-2", impl.SlotGuard, impl.DamageBlunt, 4, false)
	if err := p.ReplacePart("eq-1", impl.SlotRing, "reinforced"); err != nil {
		t.Fatalf("ReplacePart before the snapshot failed: %v", err)
	}

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}

	restored := impl.NewPartWearAttribution(impl.WearConfig{
		Equipments:      []string{"eq-other"},
		BladeLimit:      1,
		GuardLimit:      1,
		ShoulderLimit:   1,
		RingLimit:       1,
		GradeThresholds: map[string]float64{"tempered": 2},
	})
	if restored == nil {
		t.Fatal("NewPartWearAttribution returned nil")
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, slot := range []string{impl.SlotBlade, impl.SlotGuard, impl.SlotShoulder, impl.SlotRing} {
		if got, want := mustWear(t, restored, "eq-1", slot), mustWear(t, p, "eq-1", slot); got != want {
			t.Fatalf("restored wear of %q = %v, want %v", slot, got, want)
		}
	}
	if got, want := mustTotal(t, restored, "eq-1"), mustTotal(t, p, "eq-1"); got != want {
		t.Fatalf("restored TotalWear = %v, want %v", got, want)
	}
	views, err := restored.Availability("eq-1")
	if err != nil {
		t.Fatalf("Availability after Restore failed: %v", err)
	}
	if views[3].Threshold != 60 || views[3].Grade != "reinforced" || views[3].State != impl.PartIntact {
		t.Fatalf("restored ring view = %+v, want the reinforced, intact ring", views[3])
	}
	if got, want := restored.Stats(), p.Stats(); !reflect.DeepEqual(got, want) {
		t.Fatalf("stats after Restore = %+v, want %+v", got, want)
	}

	replayOriginal := mustImpact(t, p, "eq-1", "snap-2", impl.SlotGuard, impl.DamageBlunt, 99, false)
	replayRestored := mustImpact(t, restored, "eq-1", "snap-2", impl.SlotGuard, impl.DamageBlunt, 99, false)
	if !replayOriginal.Repeated || !replayRestored.Repeated || replayOriginal.Amount != 4 || replayRestored.Amount != 4 {
		t.Fatalf("replays after Restore = %+v and %+v, want the registered amount 4 marked as a replay", replayOriginal, replayRestored)
	}
	if got, want := mustWear(t, restored, "eq-1", impl.SlotGuard), mustWear(t, p, "eq-1", impl.SlotGuard); got != want || got != 4 {
		t.Fatalf("guard wear after a restored replay = %v, want the uninterrupted value %v (4)", got, want)
	}

	mustImpact(t, p, "eq-1", "snap-3", impl.SlotRing, impl.DamagePierce, 3.25, false)
	mustImpact(t, restored, "eq-1", "snap-3", impl.SlotRing, impl.DamagePierce, 3.25, false)
	if got, want := mustWear(t, restored, "eq-1", impl.SlotRing), mustWear(t, p, "eq-1", impl.SlotRing); got != want || got != 3.25 {
		t.Fatalf("ring wear after continuing past Restore = %v, want the uninterrupted value %v (3.25)", got, want)
	}
	if got, want := restored.Stats(), p.Stats(); !reflect.DeepEqual(got, want) {
		t.Fatalf("stats after continuing past Restore = %+v, want %+v", got, want)
	}

	before := restored.Stats()
	if err := restored.Restore([]byte("{broken snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of broken bytes error = %v, want ErrInvalidSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of nil bytes error = %v, want ErrInvalidSnapshot", err)
	}
	if after := restored.Stats(); !reflect.DeepEqual(after, before) {
		t.Fatalf("stats after rejected Restores = %+v, want unchanged %+v", after, before)
	}
	if wear := mustWear(t, restored, "eq-1", impl.SlotRing); wear != 3.25 {
		t.Fatalf("ring wear after rejected Restores = %v, want 3.25", wear)
	}
}

func TestConcurrentSameImpactNumberAppliesOnce(t *testing.T) {
	p := newWear(t, testWearConfig())

	const workers = 12
	start := make(chan struct{})
	results := make([]impl.ImpactResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			results[index], errs[index] = p.Impact("eq-1", "crowd-1", impl.SlotBlade, impl.DamageSlash, 8, false)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Impact %d failed: %v", i, errs[i])
		}
		if results[i].Amount != 8 {
			t.Fatalf("concurrent result %d = %+v, want the registered amount 8", i, results[i])
		}
	}
	if wear := mustWear(t, p, "eq-1", impl.SlotBlade); wear != 8 {
		t.Fatalf("blade wear after concurrent identical impacts = %v, want 8", wear)
	}
	if total := mustTotal(t, p, "eq-1"); total != 8 {
		t.Fatalf("TotalWear after concurrent identical impacts = %v, want 8", total)
	}
	stats := p.Stats()
	if stats.Impacts != 1 || stats.Replayed != workers-1 {
		t.Fatalf("Stats after concurrent identical impacts = %+v, want one impact and %d replays", stats, workers-1)
	}
	if stat := stats.BySlot[impl.SlotBlade]; stat.Impacts != 1 || stat.Wear != 8 {
		t.Fatalf("blade slot stat after concurrent identical impacts = %+v, want one impact and wear 8", stat)
	}
}
