package task

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-17"
)

func standardConfig() impl.Config {
	return impl.Config{
		FirstThreshold:     12,
		LastThreshold:      40,
		FatigueLimit:       20,
		GenerationDiscount: 2,
		FatigueStep:        5,
		SlotCount:          4,
	}
}

func newRepair(t *testing.T) *impl.FractureModeRepair {
	t.Helper()
	r := impl.NewFractureModeRepair(standardConfig())
	if r == nil {
		t.Fatal("NewFractureModeRepair returned nil")
	}
	return r
}

func mustImpact(t *testing.T, r *impl.FractureModeRepair, equipID string, slot, amount int) {
	t.Helper()
	if err := r.Impact(equipID, slot, amount); err != nil {
		t.Fatalf("Impact(%q, %d, %d) failed: %v", equipID, slot, amount, err)
	}
}

func mustRepair(t *testing.T, r *impl.FractureModeRepair, equipID string, slot int) {
	t.Helper()
	if err := r.Repair(equipID, slot); err != nil {
		t.Fatalf("Repair(%q, %d) failed: %v", equipID, slot, err)
	}
}

func mustWear(t *testing.T, r *impl.FractureModeRepair, equipID string, slot int) int {
	t.Helper()
	wear, err := r.WearOf(equipID, slot)
	if err != nil {
		t.Fatalf("WearOf(%q, %d) failed: %v", equipID, slot, err)
	}
	return wear
}

func mustJudge(t *testing.T, r *impl.FractureModeRepair, equipID string, slot int) impl.Mode {
	t.Helper()
	mode, err := r.Judge(equipID, slot)
	if err != nil {
		t.Fatalf("Judge(%q, %d) failed: %v", equipID, slot, err)
	}
	return mode
}

func mustRepairCount(t *testing.T, r *impl.FractureModeRepair, equipID string, slot int) int {
	t.Helper()
	count, err := r.RepairCount(equipID, slot)
	if err != nil {
		t.Fatalf("RepairCount(%q, %d) failed: %v", equipID, slot, err)
	}
	return count
}

func mustFatigue(t *testing.T, r *impl.FractureModeRepair, equipID string, slot int) int {
	t.Helper()
	fatigue, err := r.FatigueOf(equipID, slot)
	if err != nil {
		t.Fatalf("FatigueOf(%q, %d) failed: %v", equipID, slot, err)
	}
	return fatigue
}

func mustThresholds(t *testing.T, r *impl.FractureModeRepair, equipID string, slot int) impl.Thresholds {
	t.Helper()
	th, err := r.ThresholdOf(equipID, slot)
	if err != nil {
		t.Fatalf("ThresholdOf(%q, %d) failed: %v", equipID, slot, err)
	}
	return th
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		name string
		cfg  impl.Config
	}{
		{"zero first threshold", impl.Config{FirstThreshold: 0, LastThreshold: 40, FatigueLimit: 20, GenerationDiscount: 2, FatigueStep: 5, SlotCount: 4}},
		{"zero last threshold", impl.Config{FirstThreshold: 12, LastThreshold: 0, FatigueLimit: 20, GenerationDiscount: 2, FatigueStep: 5, SlotCount: 4}},
		{"zero fatigue limit", impl.Config{FirstThreshold: 12, LastThreshold: 40, FatigueLimit: 0, GenerationDiscount: 2, FatigueStep: 5, SlotCount: 4}},
		{"zero generation discount", impl.Config{FirstThreshold: 12, LastThreshold: 40, FatigueLimit: 20, GenerationDiscount: 0, FatigueStep: 5, SlotCount: 4}},
		{"zero slot count", impl.Config{FirstThreshold: 12, LastThreshold: 40, FatigueLimit: 20, GenerationDiscount: 2, FatigueStep: 5, SlotCount: 0}},
		{"first equals last", impl.Config{FirstThreshold: 12, LastThreshold: 12, FatigueLimit: 20, GenerationDiscount: 2, FatigueStep: 5, SlotCount: 4}},
		{"first above last", impl.Config{FirstThreshold: 40, LastThreshold: 12, FatigueLimit: 20, GenerationDiscount: 2, FatigueStep: 5, SlotCount: 4}},
	}
	for _, tc := range cases {
		r := impl.NewFractureModeRepair(tc.cfg)
		if r == nil {
			t.Fatalf("%s: NewFractureModeRepair returned nil", tc.name)
		}
		if err := r.Impact("e1", 0, 5); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: Impact error = %v, want ErrInvalidConfig", tc.name, err)
		}
		if _, err := r.WearOf("e1", 0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: WearOf error = %v, want ErrInvalidConfig", tc.name, err)
		}
		if _, err := r.Judge("e1", 0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: Judge error = %v, want ErrInvalidConfig", tc.name, err)
		}
		if err := r.Repair("e1", 0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: Repair error = %v, want ErrInvalidConfig", tc.name, err)
		}
		if err := r.ReplacePart("e1", 0, 1); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: ReplacePart error = %v, want ErrInvalidConfig", tc.name, err)
		}
		if _, err := r.RepairCount("e1", 0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: RepairCount error = %v, want ErrInvalidConfig", tc.name, err)
		}
		if _, err := r.ThresholdOf("e1", 0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: ThresholdOf error = %v, want ErrInvalidConfig", tc.name, err)
		}
		if _, err := r.FatigueOf("e1", 0); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: FatigueOf error = %v, want ErrInvalidConfig", tc.name, err)
		}
		if _, err := r.Snapshot(); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s: Snapshot error = %v, want ErrInvalidConfig", tc.name, err)
		}
		if stats := r.Stats(); stats != (impl.RepairStats{}) {
			t.Fatalf("%s: Stats = %+v, want the zero value", tc.name, stats)
		}
	}

	valid := impl.NewFractureModeRepair(standardConfig())
	if err := valid.Impact("e1", 0, 5); err != nil {
		t.Fatalf("Impact with a valid configuration failed: %v", err)
	}
}

func TestImpactRegistersEquipAndAccumulatesWear(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 5)
	if got := mustWear(t, r, "e1", 0); got != 5 {
		t.Fatalf("WearOf after the first impact = %d, want 5", got)
	}
	mustImpact(t, r, "e1", 0, 3)
	if got := mustWear(t, r, "e1", 0); got != 8 {
		t.Fatalf("WearOf after the second impact = %d, want 8", got)
	}

	if _, err := r.WearOf("ghost", 0); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("WearOf on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if err := r.Impact("e1", 0, 0); !errors.Is(err, impl.ErrNoDamage) {
		t.Fatalf("Impact with a zero amount error = %v, want ErrNoDamage", err)
	}
	if err := r.Impact("e1", 0, -4); !errors.Is(err, impl.ErrNoDamage) {
		t.Fatalf("Impact with a negative amount error = %v, want ErrNoDamage", err)
	}
	if err := r.Impact("e1", 4, 1); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("Impact on slot 4 of four slots error = %v, want ErrUnknownSlot", err)
	}
	if err := r.Impact("e1", -1, 1); !errors.Is(err, impl.ErrUnknownSlot) {
		t.Fatalf("Impact on slot -1 error = %v, want ErrUnknownSlot", err)
	}
	if got := mustWear(t, r, "e1", 0); got != 8 {
		t.Fatalf("WearOf after rejected impacts = %d, want the untouched 8", got)
	}

	stats := r.Stats()
	if stats.Equips != 1 || stats.Slots != 4 {
		t.Fatalf("Stats = %+v, want one equipment with four registered slots", stats)
	}
	if stats.Intact != 4 || stats.Cracks != 0 || stats.Fractures != 0 {
		t.Fatalf("Stats modes = %+v, want four intact slots", stats)
	}
	if stats.Repairs != 0 || stats.Replacements != 0 {
		t.Fatalf("Stats counters = %+v, want no repairs and no replacements", stats)
	}
}

func TestImpactKeepsSlotsIndependent(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 12)
	mustImpact(t, r, "e1", 1, 39)
	mustImpact(t, r, "e1", 2, 40)

	if got := mustJudge(t, r, "e1", 0); got != impl.ModeRepairableCrack {
		t.Fatalf("Judge on slot 0 with wear 12 = %v, want a repairable crack", got)
	}
	if got := mustJudge(t, r, "e1", 1); got != impl.ModeRepairableCrack {
		t.Fatalf("Judge on slot 1 with wear 39 = %v, want a repairable crack", got)
	}
	if got := mustJudge(t, r, "e1", 2); got != impl.ModeFracture {
		t.Fatalf("Judge on slot 2 with wear 40 = %v, want a fracture", got)
	}
	if got := mustJudge(t, r, "e1", 3); got != impl.ModeIntact {
		t.Fatalf("Judge on untouched slot 3 = %v, want intact", got)
	}

	mustRepair(t, r, "e1", 0)
	if got := mustWear(t, r, "e1", 0); got != 0 {
		t.Fatalf("WearOf on the repaired slot = %d, want 0", got)
	}
	if got := mustWear(t, r, "e1", 1); got != 39 {
		t.Fatalf("WearOf on the neighbouring slot = %d, want the untouched 39", got)
	}
	if got := mustWear(t, r, "e1", 2); got != 40 {
		t.Fatalf("WearOf on the fractured slot = %d, want the untouched 40", got)
	}
	if got := mustRepairCount(t, r, "e1", 0); got != 1 {
		t.Fatalf("RepairCount on the repaired slot = %d, want 1", got)
	}
	if got := mustRepairCount(t, r, "e1", 1); got != 0 {
		t.Fatalf("RepairCount on the neighbouring slot = %d, want 0", got)
	}
	if got := mustFatigue(t, r, "e1", 0); got != 5 {
		t.Fatalf("FatigueOf on the repaired slot = %d, want 5", got)
	}
	if got := mustFatigue(t, r, "e1", 1); got != 0 {
		t.Fatalf("FatigueOf on the neighbouring slot = %d, want 0", got)
	}

	th := mustThresholds(t, r, "e1", 1)
	if th.First != 12 || th.Last != 40 {
		t.Fatalf("ThresholdOf on the untouched slot = %+v, want the base 12/40", th)
	}
}

func TestJudgeModeBandsFollowThresholds(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 1)
	th := mustThresholds(t, r, "e1", 0)
	if th.First != 12 || th.Last != 40 {
		t.Fatalf("base ThresholdOf = %+v, want 12/40", th)
	}

	wear := 1
	for _, step := range []int{11, 1, 27, 1, 60} {
		mustImpact(t, r, "e1", 0, step)
		wear += step
		if got := mustWear(t, r, "e1", 0); got != wear {
			t.Fatalf("WearOf = %d, want %d", got, wear)
		}
		next := mustThresholds(t, r, "e1", 0)
		if next != th {
			t.Fatalf("ThresholdOf changed without a repair: %+v, want %+v", next, th)
		}
		want := impl.ModeFracture
		if wear < next.First {
			want = impl.ModeIntact
		} else if wear < next.Last {
			want = impl.ModeRepairableCrack
		}
		if got := mustJudge(t, r, "e1", 0); got != want {
			t.Fatalf("Judge at wear %d with thresholds %+v = %v, want %v", wear, next, got, want)
		}
	}
}

func TestJudgeAndWearAreReadOnly(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 20)
	before := r.Stats()
	if before.Repairs != 0 || before.Replacements != 0 {
		t.Fatalf("Stats after one impact = %+v, want no repairs and no replacements", before)
	}
	if before.Cracks != 1 || before.Intact != 3 {
		t.Fatalf("Stats after wear 20 = %+v, want one crack and three intact slots", before)
	}

	for i := 0; i < 4; i++ {
		if got := mustJudge(t, r, "e1", 0); got != impl.ModeRepairableCrack {
			t.Fatalf("repeated Judge call %d = %v, want a repairable crack", i, got)
		}
		if got := mustWear(t, r, "e1", 0); got != 20 {
			t.Fatalf("repeated WearOf call %d = %d, want 20", i, got)
		}
		if got := mustRepairCount(t, r, "e1", 0); got != 0 {
			t.Fatalf("repeated RepairCount call %d = %d, want 0", i, got)
		}
		if got := mustFatigue(t, r, "e1", 0); got != 0 {
			t.Fatalf("repeated FatigueOf call %d = %d, want 0", i, got)
		}
		th := mustThresholds(t, r, "e1", 0)
		if th.First != 12 || th.Last != 40 {
			t.Fatalf("repeated ThresholdOf call %d = %+v, want 12/40", i, th)
		}
	}

	if after := r.Stats(); after != before {
		t.Fatalf("Stats after read-only calls = %+v, want the unchanged %+v", after, before)
	}
}

func TestRepairClearsCrackAndAdvancesGeneration(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 15)
	if got := mustJudge(t, r, "e1", 0); got != impl.ModeRepairableCrack {
		t.Fatalf("Judge at wear 15 = %v, want a repairable crack", got)
	}
	mustRepair(t, r, "e1", 0)
	if got := mustWear(t, r, "e1", 0); got != 0 {
		t.Fatalf("WearOf after the first repair = %d, want 0", got)
	}
	if got := mustJudge(t, r, "e1", 0); got != impl.ModeIntact {
		t.Fatalf("Judge after the first repair = %v, want intact", got)
	}
	if got := mustRepairCount(t, r, "e1", 0); got != 1 {
		t.Fatalf("RepairCount after the first repair = %d, want 1", got)
	}
	if got := mustFatigue(t, r, "e1", 0); got != 5 {
		t.Fatalf("FatigueOf after the first repair = %d, want 5", got)
	}

	mustImpact(t, r, "e1", 0, 15)
	if got := mustJudge(t, r, "e1", 0); got != impl.ModeRepairableCrack {
		t.Fatalf("Judge at wear 15 after one repair = %v, want a repairable crack", got)
	}
	mustRepair(t, r, "e1", 0)
	if got := mustWear(t, r, "e1", 0); got != 0 {
		t.Fatalf("WearOf after the second repair = %d, want 0", got)
	}
	if got := mustJudge(t, r, "e1", 0); got != impl.ModeIntact {
		t.Fatalf("Judge after the second repair = %v, want intact", got)
	}
	if got := mustRepairCount(t, r, "e1", 0); got != 2 {
		t.Fatalf("RepairCount after the second repair = %d, want 2", got)
	}
	if got := mustFatigue(t, r, "e1", 0); got != 10 {
		t.Fatalf("FatigueOf after the second repair = %d, want 10", got)
	}
	if got := mustWear(t, r, "e1", 2); got != 0 {
		t.Fatalf("WearOf on a neighbouring slot = %d, want 0", got)
	}

	stats := r.Stats()
	if stats.Repairs != 2 || stats.Cracks != 0 || stats.Fractures != 0 || stats.Intact != 4 {
		t.Fatalf("Stats after two repairs = %+v, want two repairs and four intact slots", stats)
	}
}

func TestRepairRejectsIntactPart(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 5)
	if err := r.Repair("e1", 0); !errors.Is(err, impl.ErrNoDamage) {
		t.Fatalf("Repair of an intact part error = %v, want ErrNoDamage", err)
	}
	if got := mustWear(t, r, "e1", 0); got != 5 {
		t.Fatalf("WearOf after the rejected repair = %d, want the untouched 5", got)
	}
	if got := mustRepairCount(t, r, "e1", 0); got != 0 {
		t.Fatalf("RepairCount after the rejected repair = %d, want 0", got)
	}
	if got := mustFatigue(t, r, "e1", 0); got != 0 {
		t.Fatalf("FatigueOf after the rejected repair = %d, want 0", got)
	}

	if err := r.Repair("e1", 1); !errors.Is(err, impl.ErrNoDamage) {
		t.Fatalf("Repair of a never worn slot error = %v, want ErrNoDamage", err)
	}
	if stats := r.Stats(); stats.Repairs != 0 || stats.Intact != 4 {
		t.Fatalf("Stats after rejected repairs = %+v, want four intact slots and no repair", stats)
	}
}

func TestRepairRejectsFractureAndKeepsState(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 45)
	if got := mustJudge(t, r, "e1", 0); got != impl.ModeFracture {
		t.Fatalf("Judge at wear 45 = %v, want a fracture", got)
	}
	if err := r.Repair("e1", 0); !errors.Is(err, impl.ErrNotRepairable) {
		t.Fatalf("Repair of a fracture error = %v, want ErrNotRepairable", err)
	}
	if got := mustWear(t, r, "e1", 0); got != 45 {
		t.Fatalf("WearOf after the rejected repair = %d, want the untouched 45", got)
	}
	if got := mustRepairCount(t, r, "e1", 0); got != 0 {
		t.Fatalf("RepairCount after the rejected repair = %d, want 0", got)
	}
	if got := mustFatigue(t, r, "e1", 0); got != 0 {
		t.Fatalf("FatigueOf after the rejected repair = %d, want 0", got)
	}
	if err := r.Repair("e1", 0); !errors.Is(err, impl.ErrNotRepairable) {
		t.Fatalf("repeated Repair of a fracture error = %v, want ErrNotRepairable", err)
	}
	if got := mustWear(t, r, "e1", 0); got != 45 {
		t.Fatalf("WearOf after the repeated rejection = %d, want the untouched 45", got)
	}

	mustImpact(t, r, "e1", 1, 15)
	mustRepair(t, r, "e1", 1)
	mustImpact(t, r, "e1", 1, 50)
	if got := mustWear(t, r, "e1", 1); got != 50 {
		t.Fatalf("WearOf on the second slot = %d, want 50", got)
	}
	if got := mustJudge(t, r, "e1", 1); got != impl.ModeFracture {
		t.Fatalf("Judge on the overgrown slot = %v, want a fracture", got)
	}
	if err := r.Repair("e1", 1); !errors.Is(err, impl.ErrNotRepairable) {
		t.Fatalf("Repair of an overgrown slot error = %v, want ErrNotRepairable", err)
	}
	if got := mustWear(t, r, "e1", 1); got != 50 {
		t.Fatalf("WearOf after the overgrown rejection = %d, want the untouched 50", got)
	}
	if got := mustRepairCount(t, r, "e1", 1); got != 1 {
		t.Fatalf("RepairCount after the overgrown rejection = %d, want the earlier 1", got)
	}
	if got := mustFatigue(t, r, "e1", 1); got != 5 {
		t.Fatalf("FatigueOf after the overgrown rejection = %d, want the earlier 5", got)
	}

	stats := r.Stats()
	if stats.Fractures != 2 || stats.Repairs != 1 || stats.Intact != 2 {
		t.Fatalf("Stats = %+v, want two fractures, one repair and two intact slots", stats)
	}
}

func TestReplacePartOnFractureResetsSlot(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 45)
	if err := r.ReplacePart("e1", 0, 3); err != nil {
		t.Fatalf("ReplacePart on a fracture failed: %v", err)
	}
	if got := mustWear(t, r, "e1", 0); got != 0 {
		t.Fatalf("WearOf after the replacement = %d, want 0", got)
	}
	if got := mustJudge(t, r, "e1", 0); got != impl.ModeIntact {
		t.Fatalf("Judge after the replacement = %v, want intact", got)
	}
	if got := mustRepairCount(t, r, "e1", 0); got != 0 {
		t.Fatalf("RepairCount after the replacement = %d, want 0", got)
	}
	if got := mustFatigue(t, r, "e1", 0); got != 0 {
		t.Fatalf("FatigueOf after the replacement = %d, want 0", got)
	}
	th := mustThresholds(t, r, "e1", 0)
	if th.First != 12 || th.Last != 40 {
		t.Fatalf("ThresholdOf after the replacement = %+v, want the base 12/40", th)
	}

	stats := r.Stats()
	if stats.Replacements != 1 || stats.Fractures != 0 || stats.Intact != 4 {
		t.Fatalf("Stats after the replacement = %+v, want one replacement and four intact slots", stats)
	}
}

func TestReplacePartRejectsHealthyPart(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 20)
	if err := r.ReplacePart("e1", 0, 2); !errors.Is(err, impl.ErrNotRepairable) {
		t.Fatalf("ReplacePart on a crack error = %v, want ErrNotRepairable", err)
	}
	if got := mustWear(t, r, "e1", 0); got != 20 {
		t.Fatalf("WearOf after the rejected replacement = %d, want the untouched 20", got)
	}

	mustImpact(t, r, "e1", 1, 4)
	if err := r.ReplacePart("e1", 1, 2); !errors.Is(err, impl.ErrNotRepairable) {
		t.Fatalf("ReplacePart on an intact part error = %v, want ErrNotRepairable", err)
	}
	if got := mustJudge(t, r, "e1", 1); got != impl.ModeIntact {
		t.Fatalf("Judge after the rejected replacement = %v, want intact", got)
	}
	if got := mustWear(t, r, "e1", 1); got != 4 {
		t.Fatalf("WearOf after the rejected replacement = %d, want the untouched 4", got)
	}

	stats := r.Stats()
	if stats.Replacements != 0 || stats.Cracks != 1 || stats.Intact != 3 {
		t.Fatalf("Stats after rejected replacements = %+v, want one crack and three intact slots", stats)
	}
}

func TestUnknownEquipAndSlotAreRejected(t *testing.T) {
	r := newRepair(t)
	if _, err := r.WearOf("ghost", 0); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("WearOf on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if _, err := r.Judge("ghost", 0); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("Judge on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if err := r.Repair("ghost", 0); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("Repair on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if err := r.ReplacePart("ghost", 0, 1); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("ReplacePart on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if _, err := r.RepairCount("ghost", 0); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("RepairCount on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if _, err := r.ThresholdOf("ghost", 0); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("ThresholdOf on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}
	if _, err := r.FatigueOf("ghost", 0); !errors.Is(err, impl.ErrUnknownEquip) {
		t.Fatalf("FatigueOf on an unknown equipment error = %v, want ErrUnknownEquip", err)
	}

	mustImpact(t, r, "e1", 0, 5)
	for _, slot := range []int{-1, 4, 99} {
		if _, err := r.WearOf("e1", slot); !errors.Is(err, impl.ErrUnknownSlot) {
			t.Fatalf("WearOf on slot %d error = %v, want ErrUnknownSlot", slot, err)
		}
		if _, err := r.Judge("e1", slot); !errors.Is(err, impl.ErrUnknownSlot) {
			t.Fatalf("Judge on slot %d error = %v, want ErrUnknownSlot", slot, err)
		}
		if err := r.Repair("e1", slot); !errors.Is(err, impl.ErrUnknownSlot) {
			t.Fatalf("Repair on slot %d error = %v, want ErrUnknownSlot", slot, err)
		}
		if err := r.ReplacePart("e1", slot, 1); !errors.Is(err, impl.ErrUnknownSlot) {
			t.Fatalf("ReplacePart on slot %d error = %v, want ErrUnknownSlot", slot, err)
		}
		if _, err := r.RepairCount("e1", slot); !errors.Is(err, impl.ErrUnknownSlot) {
			t.Fatalf("RepairCount on slot %d error = %v, want ErrUnknownSlot", slot, err)
		}
		if _, err := r.ThresholdOf("e1", slot); !errors.Is(err, impl.ErrUnknownSlot) {
			t.Fatalf("ThresholdOf on slot %d error = %v, want ErrUnknownSlot", slot, err)
		}
		if _, err := r.FatigueOf("e1", slot); !errors.Is(err, impl.ErrUnknownSlot) {
			t.Fatalf("FatigueOf on slot %d error = %v, want ErrUnknownSlot", slot, err)
		}
	}
	if stats := r.Stats(); stats.Equips != 1 || stats.Slots != 4 {
		t.Fatalf("Stats = %+v, want the single registered equipment", stats)
	}
}

func TestStatsTrackModesAndOperations(t *testing.T) {
	r := newRepair(t)
	if stats := r.Stats(); stats != (impl.RepairStats{}) {
		t.Fatalf("Stats of a fresh tracker = %+v, want the zero value", stats)
	}

	mustImpact(t, r, "e1", 0, 12)
	mustImpact(t, r, "e1", 1, 45)
	mustImpact(t, r, "e1", 2, 5)
	mustImpact(t, r, "e2", 0, 1)

	stats := r.Stats()
	if stats.Equips != 2 || stats.Slots != 8 {
		t.Fatalf("Stats after two registrations = %+v, want two equipments with eight slots", stats)
	}
	if stats.Intact != 6 || stats.Cracks != 1 || stats.Fractures != 1 {
		t.Fatalf("Stats modes = %+v, want six intact, one crack and one fracture", stats)
	}
	if stats.Repairs != 0 || stats.Replacements != 0 {
		t.Fatalf("Stats counters = %+v, want no repairs and no replacements", stats)
	}

	mustRepair(t, r, "e1", 0)
	stats = r.Stats()
	if stats.Intact != 7 || stats.Cracks != 0 || stats.Fractures != 1 || stats.Repairs != 1 {
		t.Fatalf("Stats after one repair = %+v, want seven intact, one fracture and one repair", stats)
	}

	if err := r.ReplacePart("e1", 1, 4); err != nil {
		t.Fatalf("ReplacePart on the fracture failed: %v", err)
	}
	stats = r.Stats()
	if stats.Intact != 8 || stats.Fractures != 0 || stats.Replacements != 1 {
		t.Fatalf("Stats after one replacement = %+v, want eight intact and one replacement", stats)
	}
}

func TestSnapshotRestoreKeepsPartState(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 15)
	mustRepair(t, r, "e1", 0)
	mustImpact(t, r, "e1", 0, 15)
	if got := mustJudge(t, r, "e1", 0); got != impl.ModeRepairableCrack {
		t.Fatalf("Judge before the snapshot = %v, want a repairable crack", got)
	}
	mustImpact(t, r, "e1", 1, 45)

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newRepair(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := mustWear(t, restored, "e1", 0); got != 15 {
		t.Fatalf("restored WearOf = %d, want 15", got)
	}
	if got := mustJudge(t, restored, "e1", 0); got != impl.ModeRepairableCrack {
		t.Fatalf("restored Judge on the crack slot = %v, want a repairable crack", got)
	}
	if got := mustRepairCount(t, restored, "e1", 0); got != 1 {
		t.Fatalf("restored RepairCount = %d, want 1", got)
	}
	if got := mustFatigue(t, restored, "e1", 0); got != 5 {
		t.Fatalf("restored FatigueOf = %d, want 5", got)
	}
	if got := mustWear(t, restored, "e1", 1); got != 45 {
		t.Fatalf("restored WearOf on the fractured slot = %d, want 45", got)
	}
	if got := mustJudge(t, restored, "e1", 1); got != impl.ModeFracture {
		t.Fatalf("restored Judge on the fractured slot = %v, want a fracture", got)
	}
	if stats := restored.Stats(); stats.Equips != 1 || stats.Slots != 4 {
		t.Fatalf("restored Stats = %+v, want the single registered equipment", stats)
	}

	mustRepair(t, restored, "e1", 0)
	if got := mustWear(t, restored, "e1", 0); got != 0 {
		t.Fatalf("WearOf after the restored repair = %d, want 0", got)
	}
	if got := mustRepairCount(t, restored, "e1", 0); got != 2 {
		t.Fatalf("RepairCount after the restored repair = %d, want 2", got)
	}
	if got := mustFatigue(t, restored, "e1", 0); got != 10 {
		t.Fatalf("FatigueOf after the restored repair = %d, want 10", got)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "e1", 0, 45)

	for _, payload := range [][]byte{[]byte("{not-json"), []byte(""), []byte("[1,2,3]")} {
		if err := r.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", payload, err)
		}
		if got := mustWear(t, r, "e1", 0); got != 45 {
			t.Fatalf("WearOf after the rejected restore = %d, want the untouched 45", got)
		}
		if got := mustJudge(t, r, "e1", 0); got != impl.ModeFracture {
			t.Fatalf("Judge after the rejected restore = %v, want the untouched fracture", got)
		}
		stats := r.Stats()
		if stats.Equips != 1 || stats.Fractures != 1 {
			t.Fatalf("Stats after the rejected restore = %+v, want the untouched equipment", stats)
		}
	}
}

func TestConcurrentImpactsAndRepairsAreAtomic(t *testing.T) {
	r := newRepair(t)
	mustImpact(t, r, "anchor", 0, 7)
	mustImpact(t, r, "target", 1, 45)

	errCh := make(chan error, 64)
	start := make(chan struct{})
	var wg sync.WaitGroup

	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 50; j++ {
				if err := r.Impact("target", 0, 1); err != nil {
					errCh <- fmt.Errorf("concurrent Impact on the busy slot failed: %w", err)
					return
				}
			}
		}()
	}

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 20; j++ {
				if err := r.Impact("target", 1, 45); err != nil {
					errCh <- fmt.Errorf("concurrent Impact on the fractured slot failed: %w", err)
					return
				}
				if err := r.Repair("target", 1); !errors.Is(err, impl.ErrNotRepairable) {
					errCh <- fmt.Errorf("Repair on the fractured slot error = %v, want ErrNotRepairable", err)
					return
				}
			}
		}()
	}

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			previous := 0
			for j := 0; j < 300; j++ {
				if wear, err := r.WearOf("anchor", 0); err != nil || wear != 7 {
					errCh <- fmt.Errorf("WearOf(anchor, 0) = %d/%v, want the untouched 7", wear, err)
					return
				}
				wear, err := r.WearOf("target", 0)
				if err != nil {
					errCh <- fmt.Errorf("WearOf(target, 0) failed: %w", err)
					return
				}
				if wear < previous {
					errCh <- fmt.Errorf("WearOf(target, 0) went backwards from %d to %d", previous, wear)
					return
				}
				previous = wear
				runtime.Gosched()
			}
		}()
	}

	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	if got := mustWear(t, r, "target", 0); got != 400 {
		t.Fatalf("WearOf(target, 0) = %d, want 400 after 8x50 single-point impacts", got)
	}
	if got := mustWear(t, r, "target", 1); got != 45+4*20*45 {
		t.Fatalf("WearOf(target, 1) = %d, want %d", got, 45+4*20*45)
	}
	if got := mustRepairCount(t, r, "target", 1); got != 0 {
		t.Fatalf("RepairCount(target, 1) = %d, want 0", got)
	}
	if got := mustWear(t, r, "anchor", 0); got != 7 {
		t.Fatalf("WearOf(anchor, 0) = %d, want the untouched 7", got)
	}
	if stats := r.Stats(); stats.Repairs != 0 {
		t.Fatalf("Stats after rejected repairs = %+v, want no successful repair", stats)
	}
}
