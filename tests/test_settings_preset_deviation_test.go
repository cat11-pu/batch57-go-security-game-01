package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-13"
)

func newTestRegistry(t *testing.T, factory map[string]string) *impl.SettingsPresetDeviation {
	t.Helper()
	s := impl.NewSettingsPresetDeviation(factory)
	if s == nil {
		t.Fatal("NewSettingsPresetDeviation returned nil")
	}
	return s
}

func mustDefinePreset(t *testing.T, s *impl.SettingsPresetDeviation, id string, values map[string]string) {
	t.Helper()
	if err := s.DefinePreset(id, values); err != nil {
		t.Fatalf("DefinePreset(%q, %v) failed: %v", id, values, err)
	}
}

func mustApplyPreset(t *testing.T, s *impl.SettingsPresetDeviation, id string) impl.ApplyReport {
	t.Helper()
	report, err := s.ApplyPreset(id)
	if err != nil {
		t.Fatalf("ApplyPreset(%q) failed: %v", id, err)
	}
	return report
}

func mustSetUser(t *testing.T, s *impl.SettingsPresetDeviation, key, value string) {
	t.Helper()
	if err := s.SetUser(key, value); err != nil {
		t.Fatalf("SetUser(%q, %q) failed: %v", key, value, err)
	}
}

func effectiveOf(t *testing.T, s *impl.SettingsPresetDeviation, key string) string {
	t.Helper()
	value, err := s.Effective(key)
	if err != nil {
		t.Fatalf("Effective(%q) failed: %v", key, err)
	}
	return value
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func cloneSnapshot(in impl.Snapshot) impl.Snapshot {
	out := impl.Snapshot{
		Preset:     in.Preset,
		Presets:    make(map[string]map[string]string, len(in.Presets)),
		LastBase:   in.LastBase,
		Locked:     append([]string(nil), in.Locked...),
		Deviations: impl.DeviationSet{Values: make(map[string]string, len(in.Deviations.Values))},
		Effective:  make(map[string]string, len(in.Effective)),
		Applies:    in.Applies,
	}
	for id, values := range in.Presets {
		copied := make(map[string]string, len(values))
		for key, value := range values {
			copied[key] = value
		}
		out.Presets[id] = copied
	}
	for key, value := range in.Deviations.Values {
		out.Deviations.Values[key] = value
	}
	for key, value := range in.Effective {
		out.Effective[key] = value
	}
	return out
}

func TestDefinePresetValidatesAndOverridesBeforeApply(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium", "aa": "off"})
	mustDefinePreset(t, s, "high", map[string]string{"volume": "80", "shadows": "high", "aa": "on"})
	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high", "aa": "on"})

	if err := s.DefinePreset("broken", map[string]string{"volume": "70", "vendor.magic": "on"}); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("DefinePreset with an unknown setting key error = %v, want ErrKeyUnknown", err)
	}
	if err := s.DefinePreset("broken", map[string]string{"volume": ""}); !errors.Is(err, impl.ErrValueInvalid) {
		t.Fatalf("DefinePreset with a blank value error = %v, want ErrValueInvalid", err)
	}
	if err := s.DefinePreset("broken", map[string]string{"volume": "bad\x00value"}); !errors.Is(err, impl.ErrValueInvalid) {
		t.Fatalf("DefinePreset with a control character error = %v, want ErrValueInvalid", err)
	}
	if err := s.DefinePreset("", map[string]string{"volume": "70"}); !errors.Is(err, impl.ErrValueInvalid) {
		t.Fatalf("DefinePreset with a blank id error = %v, want ErrValueInvalid", err)
	}
	if _, err := s.ApplyPreset("broken"); !errors.Is(err, impl.ErrPresetUnknown) {
		t.Fatalf("ApplyPreset of a rejected definition error = %v, want ErrPresetUnknown", err)
	}
	if stats := s.Stats(); stats.Presets != 1 {
		t.Fatalf("Stats.Presets after the rejected definitions = %d, want 1", stats.Presets)
	}

	mustApplyPreset(t, s, "high")
	for key, want := range map[string]string{"volume": "90", "shadows": "high", "aa": "on"} {
		if got := effectiveOf(t, s, key); got != want {
			t.Fatalf("Effective(%q) after the later definition = %q, want %q", key, got, want)
		}
	}
}

func TestDefineAfterApplyIsLocked(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium"})
	mustDefinePreset(t, s, "high", map[string]string{"volume": "80", "shadows": "high"})
	mustApplyPreset(t, s, "high")

	if err := s.DefinePreset("high", map[string]string{"volume": "60", "shadows": "low"}); !errors.Is(err, impl.ErrPresetLocked) {
		t.Fatalf("redefinition of an applied preset error = %v, want ErrPresetLocked", err)
	}
	if got := effectiveOf(t, s, "volume"); got != "80" {
		t.Fatalf("Effective(volume) after the locked redefinition = %q, want the applied baseline 80", got)
	}

	mustDefinePreset(t, s, "low", map[string]string{"volume": "20", "shadows": "low"})
	mustApplyPreset(t, s, "low")
	if got := effectiveOf(t, s, "volume"); got != "20" {
		t.Fatalf("Effective(volume) after applying low = %q, want 20", got)
	}
	if got := effectiveOf(t, s, "shadows"); got != "low" {
		t.Fatalf("Effective(shadows) after applying low = %q, want low", got)
	}
}

func TestApplyUnknownPresetLeavesStateIntact(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium"})
	mustSetUser(t, s, "shadows", "soft")

	if _, err := s.ApplyPreset("ghost"); !errors.Is(err, impl.ErrPresetUnknown) {
		t.Fatalf("ApplyPreset of an unknown preset error = %v, want ErrPresetUnknown", err)
	}
	if got := effectiveOf(t, s, "volume"); got != "50" {
		t.Fatalf("Effective(volume) after the rejected apply = %q, want the factory value 50", got)
	}
	if got := effectiveOf(t, s, "shadows"); got != "soft" {
		t.Fatalf("Effective(shadows) after the rejected apply = %q, want the player value soft", got)
	}
	if devs := s.Deviations(); !equalStrings(devs, []string{"shadows"}) {
		t.Fatalf("Deviations() after the rejected apply = %v, want [shadows]", devs)
	}
	if id, err := s.CurrentPreset(); id != "" || err == nil {
		t.Fatalf("CurrentPreset() after the rejected apply = %q/%v, want an empty id and an error", id, err)
	}

	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high"})
	mustApplyPreset(t, s, "high")
	if got := effectiveOf(t, s, "volume"); got != "90" {
		t.Fatalf("Effective(volume) after applying high = %q, want 90", got)
	}
	if got := effectiveOf(t, s, "shadows"); got != "soft" {
		t.Fatalf("Effective(shadows) after applying high = %q, want the player value soft", got)
	}
}

func TestApplyPresetChangesOnlyFollowingItems(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium", "aa": "off"})
	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high", "aa": "on"})

	report := mustApplyPreset(t, s, "high")
	if report.Preset != "high" {
		t.Fatalf("report preset = %q, want high", report.Preset)
	}
	if !equalStrings(report.Changed, []string{"aa", "shadows", "volume"}) {
		t.Fatalf("report.Changed = %v, want [aa shadows volume]", report.Changed)
	}
	if len(report.Retained) != 0 {
		t.Fatalf("report.Retained = %v, want an empty list", report.Retained)
	}
	for key, want := range map[string]string{"volume": "90", "shadows": "high", "aa": "on"} {
		if got := effectiveOf(t, s, key); got != want {
			t.Fatalf("Effective(%q) after applying high = %q, want %q", key, got, want)
		}
	}

	again := mustApplyPreset(t, s, "high")
	if again.Preset != "high" {
		t.Fatalf("repeated report preset = %q, want high", again.Preset)
	}
	if len(again.Changed) != 0 || len(again.Retained) != 0 {
		t.Fatalf("repeated report = %+v, want an empty report", again)
	}
	if got := effectiveOf(t, s, "volume"); got != "90" {
		t.Fatalf("Effective(volume) after the repeated apply = %q, want 90", got)
	}
	if devs := s.Deviations(); len(devs) != 0 {
		t.Fatalf("Deviations() after applying presets = %v, want none", devs)
	}
	if stats := s.Stats(); stats.Presets != 1 || stats.Deviations != 0 || stats.Applies != 2 {
		t.Fatalf("Stats after two applies = %+v, want 1 preset, 0 deviations and 2 applies", stats)
	}
}

func TestApplyAnotherPresetRetainsDeviatedValues(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium", "aa": "off"})
	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high", "aa": "on"})
	mustDefinePreset(t, s, "low", map[string]string{"volume": "20", "shadows": "low", "aa": "off"})

	mustApplyPreset(t, s, "high")
	mustSetUser(t, s, "volume", "77")
	if got := effectiveOf(t, s, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after SetUser = %q, want 77", got)
	}

	report := mustApplyPreset(t, s, "low")
	if !equalStrings(report.Retained, []string{"volume"}) {
		t.Fatalf("report.Retained = %v, want [volume]", report.Retained)
	}
	if !equalStrings(report.Changed, []string{"aa", "shadows"}) {
		t.Fatalf("report.Changed = %v, want [aa shadows]", report.Changed)
	}
	if got := effectiveOf(t, s, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after applying low = %q, want the player value 77", got)
	}
	if got := effectiveOf(t, s, "shadows"); got != "low" {
		t.Fatalf("Effective(shadows) after applying low = %q, want low", got)
	}
	if got := effectiveOf(t, s, "aa"); got != "off" {
		t.Fatalf("Effective(aa) after applying low = %q, want off", got)
	}
}

func TestSetUserMarksDeviationAndRejectsBadInput(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium"})

	if err := s.SetUser("vendor.magic", "on"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("SetUser with an unknown key error = %v, want ErrKeyUnknown", err)
	}
	if err := s.SetUser("volume", ""); !errors.Is(err, impl.ErrValueInvalid) {
		t.Fatalf("SetUser with a blank value error = %v, want ErrValueInvalid", err)
	}
	if err := s.SetUser("volume", "bad\x00value"); !errors.Is(err, impl.ErrValueInvalid) {
		t.Fatalf("SetUser with a control character error = %v, want ErrValueInvalid", err)
	}
	if devs := s.Deviations(); len(devs) != 0 {
		t.Fatalf("Deviations() after the rejected writes = %v, want none", devs)
	}
	if got := effectiveOf(t, s, "volume"); got != "50" {
		t.Fatalf("Effective(volume) after the rejected writes = %q, want the factory value 50", got)
	}

	mustSetUser(t, s, "volume", "70")
	if got := effectiveOf(t, s, "volume"); got != "70" {
		t.Fatalf("Effective(volume) after SetUser = %q, want 70", got)
	}
	if devs := s.Deviations(); !equalStrings(devs, []string{"volume"}) {
		t.Fatalf("Deviations() after SetUser = %v, want [volume]", devs)
	}
	if stats := s.Stats(); stats.Deviations != 1 {
		t.Fatalf("Stats.Deviations after SetUser = %d, want 1", stats.Deviations)
	}

	mustSetUser(t, s, "volume", "70")
	if devs := s.Deviations(); !equalStrings(devs, []string{"volume"}) {
		t.Fatalf("Deviations() after repeating the same value = %v, want [volume]", devs)
	}
	if stats := s.Stats(); stats.Deviations != 1 {
		t.Fatalf("Stats.Deviations after repeating the same value = %d, want 1", stats.Deviations)
	}

	mustSetUser(t, s, "volume", "75")
	if got := effectiveOf(t, s, "volume"); got != "75" {
		t.Fatalf("Effective(volume) after a second player value = %q, want 75", got)
	}
	if devs := s.Deviations(); !equalStrings(devs, []string{"volume"}) {
		t.Fatalf("Deviations() after a second player value = %v, want [volume]", devs)
	}
}

func TestClearDeviationRequiresActiveDeviation(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium"})
	mustSetUser(t, s, "volume", "70")

	if err := s.ClearDeviation("shadows"); !errors.Is(err, impl.ErrDeviationMissing) {
		t.Fatalf("ClearDeviation of a following key error = %v, want ErrDeviationMissing", err)
	}
	if err := s.ClearDeviation("vendor.magic"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("ClearDeviation of an unknown key error = %v, want ErrKeyUnknown", err)
	}
	if devs := s.Deviations(); !equalStrings(devs, []string{"volume"}) {
		t.Fatalf("Deviations() after the rejected clears = %v, want [volume]", devs)
	}
	if got := effectiveOf(t, s, "volume"); got != "70" {
		t.Fatalf("Effective(volume) after the rejected clears = %q, want the player value 70", got)
	}

	if err := s.ClearDeviation("volume"); err != nil {
		t.Fatalf("ClearDeviation(volume) failed: %v", err)
	}
	if devs := s.Deviations(); len(devs) != 0 {
		t.Fatalf("Deviations() after ClearDeviation = %v, want none", devs)
	}
	if stats := s.Stats(); stats.Deviations != 0 {
		t.Fatalf("Stats.Deviations after ClearDeviation = %d, want 0", stats.Deviations)
	}
	if err := s.ClearDeviation("volume"); !errors.Is(err, impl.ErrDeviationMissing) {
		t.Fatalf("second ClearDeviation of the same key error = %v, want ErrDeviationMissing", err)
	}
}

func TestCustomPresetRebuildsFromDeviationSet(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium", "aa": "off"})
	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high", "aa": "on"})
	mustDefinePreset(t, s, "low", map[string]string{"volume": "20", "shadows": "low", "aa": "off"})

	mustApplyPreset(t, s, "high")
	mustSetUser(t, s, "volume", "77")
	mustApplyPreset(t, s, "low")
	mustSetUser(t, s, "shadows", "player-soft")

	report := mustApplyPreset(t, s, impl.CustomPresetID)
	if report.Preset != impl.CustomPresetID {
		t.Fatalf("report preset = %q, want %q", report.Preset, impl.CustomPresetID)
	}
	if len(report.Changed) != 0 {
		t.Fatalf("report.Changed = %v, want an empty list because the following item already matches the last normal baseline", report.Changed)
	}
	if got := effectiveOf(t, s, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after custom = %q, want the player value 77", got)
	}
	if got := effectiveOf(t, s, "shadows"); got != "player-soft" {
		t.Fatalf("Effective(shadows) after custom = %q, want the player value player-soft", got)
	}
	if got := effectiveOf(t, s, "aa"); got != "off" {
		t.Fatalf("Effective(aa) after custom = %q, want the low baseline off", got)
	}
	if id, err := s.CurrentPreset(); err != nil || id != impl.CustomPresetID {
		t.Fatalf("CurrentPreset() after custom = %q/%v, want %q", id, err, impl.CustomPresetID)
	}

	again := mustApplyPreset(t, s, impl.CustomPresetID)
	if len(again.Changed) != 0 {
		t.Fatalf("repeated custom report.Changed = %v, want an empty list", again.Changed)
	}

	mustApplyPreset(t, s, "high")
	if got := effectiveOf(t, s, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after switching back to high = %q, want 77", got)
	}
	if got := effectiveOf(t, s, "shadows"); got != "player-soft" {
		t.Fatalf("Effective(shadows) after switching back to high = %q, want player-soft", got)
	}
	if got := effectiveOf(t, s, "aa"); got != "on" {
		t.Fatalf("Effective(aa) after switching back to high = %q, want on", got)
	}
}

func TestResetClearsPresetsAndRestoresFactory(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium"})
	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high"})
	mustApplyPreset(t, s, "high")
	mustSetUser(t, s, "volume", "77")

	if err := s.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if got := effectiveOf(t, s, "volume"); got != "50" {
		t.Fatalf("Effective(volume) after Reset = %q, want the factory value 50", got)
	}
	if got := effectiveOf(t, s, "shadows"); got != "medium" {
		t.Fatalf("Effective(shadows) after Reset = %q, want the factory value medium", got)
	}
	if devs := s.Deviations(); len(devs) != 0 {
		t.Fatalf("Deviations() after Reset = %v, want none", devs)
	}
	if id, err := s.CurrentPreset(); id != "" || err == nil {
		t.Fatalf("CurrentPreset() after Reset = %q/%v, want an empty id and an error", id, err)
	}
	if stats := s.Stats(); stats.Presets != 0 || stats.Deviations != 0 {
		t.Fatalf("Stats after Reset = %+v, want no presets and no deviations", stats)
	}

	mustDefinePreset(t, s, "high", map[string]string{"volume": "65", "shadows": "high"})
	mustApplyPreset(t, s, "high")
	if got := effectiveOf(t, s, "volume"); got != "65" {
		t.Fatalf("Effective(volume) after redefining and applying high = %q, want 65", got)
	}
	if id, err := s.CurrentPreset(); err != nil || id != "high" {
		t.Fatalf("CurrentPreset() after reusing high = %q/%v, want high", id, err)
	}
}

func TestCurrentPresetAndEffectiveQueries(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium", "aa": "off"})

	if id, err := s.CurrentPreset(); id != "" || err == nil {
		t.Fatalf("CurrentPreset() before any apply = %q/%v, want an empty id and an error", id, err)
	}

	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high", "aa": "on"})
	mustDefinePreset(t, s, "low", map[string]string{"volume": "20", "shadows": "low", "aa": "off"})
	mustApplyPreset(t, s, "high")

	if id, err := s.CurrentPreset(); err != nil || id != "high" {
		t.Fatalf("CurrentPreset() after applying high = %q/%v, want high", id, err)
	}
	if got := effectiveOf(t, s, "volume"); got != "90" {
		t.Fatalf("Effective(volume) while following high = %q, want 90", got)
	}
	if got := effectiveOf(t, s, "aa"); got != "on" {
		t.Fatalf("Effective(aa) while following high = %q, want on", got)
	}

	mustSetUser(t, s, "volume", "77")
	if got := effectiveOf(t, s, "volume"); got != "77" {
		t.Fatalf("Effective(volume) while deviated = %q, want 77", got)
	}
	if got := effectiveOf(t, s, "shadows"); got != "high" {
		t.Fatalf("Effective(shadows) while following high = %q, want high", got)
	}
	if _, err := s.Effective("vendor.magic"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("Effective of an unknown key error = %v, want ErrKeyUnknown", err)
	}

	mustApplyPreset(t, s, "low")
	if got := effectiveOf(t, s, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after applying low = %q, want the player value 77", got)
	}
	if got := effectiveOf(t, s, "shadows"); got != "low" {
		t.Fatalf("Effective(shadows) after applying low = %q, want low", got)
	}
	if got := effectiveOf(t, s, "aa"); got != "off" {
		t.Fatalf("Effective(aa) after applying low = %q, want off", got)
	}
}

func TestDeviationsAreSortedCopies(t *testing.T) {
	s := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium", "aa": "off"})
	mustSetUser(t, s, "shadows", "s-player")
	mustSetUser(t, s, "volume", "v-player")
	mustSetUser(t, s, "aa", "a-player")

	want := []string{"aa", "shadows", "volume"}
	got := s.Deviations()
	if !equalStrings(got, want) {
		t.Fatalf("Deviations() = %v, want %v", got, want)
	}
	if len(got) > 0 {
		got[0] = "tampered"
	}
	again := s.Deviations()
	if !equalStrings(again, want) {
		t.Fatalf("Deviations() after mutating the returned slice = %v, want %v", again, want)
	}
	if stats := s.Stats(); stats.Deviations != 3 {
		t.Fatalf("Stats.Deviations = %d, want 3", stats.Deviations)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	factory := map[string]string{"volume": "50", "shadows": "medium", "aa": "off"}
	s := newTestRegistry(t, factory)
	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high", "aa": "on"})
	mustDefinePreset(t, s, "low", map[string]string{"volume": "20", "shadows": "low", "aa": "off"})
	mustApplyPreset(t, s, "high")
	mustSetUser(t, s, "volume", "77")

	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snapshot.Effective) != 3 {
		t.Fatalf("snapshot effective entries = %d, want 3", len(snapshot.Effective))
	}

	restored := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium", "aa": "off"})
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if id, err := restored.CurrentPreset(); err != nil || id != "high" {
		t.Fatalf("restored CurrentPreset() = %q/%v, want high", id, err)
	}
	for key, want := range map[string]string{"volume": "77", "shadows": "high", "aa": "on"} {
		if got := effectiveOf(t, restored, key); got != want {
			t.Fatalf("restored Effective(%q) = %q, want %q", key, got, want)
		}
	}
	if devs := restored.Deviations(); !equalStrings(devs, []string{"volume"}) {
		t.Fatalf("restored Deviations() = %v, want [volume]", devs)
	}
	if stats := restored.Stats(); stats.Presets != 2 || stats.Deviations != 1 {
		t.Fatalf("restored Stats = %+v, want 2 presets and 1 deviation", stats)
	}

	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("second Restore of the same snapshot failed: %v", err)
	}
	if id, err := restored.CurrentPreset(); err != nil || id != "high" {
		t.Fatalf("CurrentPreset() after the repeated Restore = %q/%v, want high", id, err)
	}
	if got := effectiveOf(t, restored, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after the repeated Restore = %q, want 77", got)
	}

	mustApplyPreset(t, restored, "low")
	if got := effectiveOf(t, restored, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after applying low on the restored registry = %q, want 77", got)
	}
	if got := effectiveOf(t, restored, "shadows"); got != "low" {
		t.Fatalf("Effective(shadows) after applying low on the restored registry = %q, want low", got)
	}
	if got := effectiveOf(t, restored, "aa"); got != "off" {
		t.Fatalf("Effective(aa) after applying low on the restored registry = %q, want off", got)
	}
}

func TestRestoreRejectsInconsistentSnapshotWithoutStateLoss(t *testing.T) {
	factory := map[string]string{"volume": "50", "shadows": "medium", "aa": "off"}
	s := newTestRegistry(t, factory)
	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high", "aa": "on"})
	mustApplyPreset(t, s, "high")
	mustSetUser(t, s, "volume", "77")
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	cases := []struct {
		label  string
		mutate func(*impl.Snapshot)
	}{
		{"unknown current preset", func(bad *impl.Snapshot) { bad.Preset = "ghost" }},
		{"unknown deviation key", func(bad *impl.Snapshot) { bad.Deviations.Values["vendor.magic"] = "1" }},
		{"deviated effective mismatch", func(bad *impl.Snapshot) { bad.Effective["volume"] = "50" }},
		{"missing effective entry", func(bad *impl.Snapshot) { delete(bad.Effective, "aa") }},
		{"preset with an unknown key", func(bad *impl.Snapshot) { bad.Presets["high"]["vendor.magic"] = "1" }},
	}

	target := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium", "aa": "off"})
	for _, tc := range cases {
		bad := cloneSnapshot(snapshot)
		tc.mutate(&bad)
		if err := target.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: Restore error = %v, want ErrInvalidSnapshot", tc.label, err)
		}
		if id, err := target.CurrentPreset(); id != "" || err == nil {
			t.Fatalf("%s: the rejected Restore changed the current preset to %q/%v", tc.label, id, err)
		}
		if got := effectiveOf(t, target, "volume"); got != "50" {
			t.Fatalf("%s: the rejected Restore changed Effective(volume) to %q", tc.label, got)
		}
		if devs := target.Deviations(); len(devs) != 0 {
			t.Fatalf("%s: the rejected Restore changed Deviations() to %v", tc.label, devs)
		}
	}

	if err := target.Restore(snapshot); err != nil {
		t.Fatalf("Restore of the valid snapshot failed: %v", err)
	}
	if id, err := target.CurrentPreset(); err != nil || id != "high" {
		t.Fatalf("CurrentPreset() after the valid Restore = %q/%v, want high", id, err)
	}
	if got := effectiveOf(t, target, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after the valid Restore = %q, want 77", got)
	}
}

func TestRestoredRegistryKeepsApplyingPresets(t *testing.T) {
	factory := map[string]string{"volume": "50", "shadows": "medium", "aa": "off"}
	s := newTestRegistry(t, factory)
	mustDefinePreset(t, s, "high", map[string]string{"volume": "90", "shadows": "high", "aa": "on"})
	mustDefinePreset(t, s, "low", map[string]string{"volume": "20", "shadows": "low", "aa": "off"})
	mustApplyPreset(t, s, "high")
	mustSetUser(t, s, "volume", "77")
	snapshot, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newTestRegistry(t, map[string]string{"volume": "50", "shadows": "medium", "aa": "off"})
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	report := mustApplyPreset(t, restored, "low")
	if !equalStrings(report.Retained, []string{"volume"}) {
		t.Fatalf("report.Retained after applying low on the restored registry = %v, want [volume]", report.Retained)
	}
	if got := effectiveOf(t, restored, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after applying low on the restored registry = %q, want 77", got)
	}
	if got := effectiveOf(t, restored, "shadows"); got != "low" {
		t.Fatalf("Effective(shadows) after applying low on the restored registry = %q, want low", got)
	}

	mustApplyPreset(t, restored, impl.CustomPresetID)
	if id, err := restored.CurrentPreset(); err != nil || id != impl.CustomPresetID {
		t.Fatalf("CurrentPreset() after custom on the restored registry = %q/%v, want %q", id, err, impl.CustomPresetID)
	}
	if got := effectiveOf(t, restored, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after custom on the restored registry = %q, want 77", got)
	}
	if got := effectiveOf(t, restored, "shadows"); got != "low" {
		t.Fatalf("Effective(shadows) after custom on the restored registry = %q, want the last normal baseline low", got)
	}
	if got := effectiveOf(t, restored, "aa"); got != "off" {
		t.Fatalf("Effective(aa) after custom on the restored registry = %q, want off", got)
	}

	if err := restored.DefinePreset("high", map[string]string{"volume": "10", "shadows": "low", "aa": "off"}); !errors.Is(err, impl.ErrPresetLocked) {
		t.Fatalf("redefinition of a restored applied preset error = %v, want ErrPresetLocked", err)
	}

	mustSetUser(t, restored, "shadows", "custom-shadow")
	mustApplyPreset(t, restored, "high")
	if got := effectiveOf(t, restored, "volume"); got != "77" {
		t.Fatalf("Effective(volume) after the final apply = %q, want 77", got)
	}
	if got := effectiveOf(t, restored, "shadows"); got != "custom-shadow" {
		t.Fatalf("Effective(shadows) after the final apply = %q, want custom-shadow", got)
	}
	if got := effectiveOf(t, restored, "aa"); got != "on" {
		t.Fatalf("Effective(aa) after the final apply = %q, want on", got)
	}
}

func TestConcurrentPresetChangesKeepStateWhole(t *testing.T) {
	keys := []string{"k0", "k1", "k2", "k3"}
	factory := map[string]string{
		"k0": "base-0",
		"k1": "base-1",
		"k2": "base-2",
		"k3": "base-3",
	}
	s := newTestRegistry(t, factory)
	mustDefinePreset(t, s, "calm", map[string]string{
		"k0": "calm-0",
		"k1": "calm-1",
		"k2": "calm-2",
		"k3": "calm-3",
	})
	mustApplyPreset(t, s, "calm")

	const rounds = 20
	start := make(chan struct{})

	var writers sync.WaitGroup
	for _, key := range keys {
		writers.Add(1)
		go func(key string) {
			defer writers.Done()
			<-start
			for round := 0; round < rounds; round++ {
				value := fmt.Sprintf("%s-player-%d", key, round)
				if err := s.SetUser(key, value); err != nil {
					t.Errorf("concurrent SetUser(%q, %q) failed: %v", key, value, err)
					return
				}
				if round < rounds-1 {
					if err := s.ClearDeviation(key); err != nil {
						t.Errorf("concurrent ClearDeviation(%q) failed: %v", key, err)
						return
					}
				}
			}
		}(key)
	}

	stopApplier := make(chan struct{})
	var appliers sync.WaitGroup
	appliers.Add(1)
	go func() {
		defer appliers.Done()
		<-start
		for {
			select {
			case <-stopApplier:
				return
			default:
			}
			if _, err := s.ApplyPreset("calm"); err != nil {
				t.Errorf("concurrent ApplyPreset(calm) failed: %v", err)
				return
			}
			if _, err := s.ApplyPreset(impl.CustomPresetID); err != nil {
				t.Errorf("concurrent ApplyPreset(custom) failed: %v", err)
				return
			}
		}
	}()

	problems := make(chan error, 4)
	stopReaders := make(chan struct{})
	var readers sync.WaitGroup
	for i := 0; i < 2; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
				}
				deviated := s.Deviations()
				if !sort.StringsAreSorted(deviated) {
					problems <- fmt.Errorf("Deviations() = %v, want the keys sorted", deviated)
					return
				}
				for _, key := range keys {
					if _, err := s.Effective(key); err != nil {
						problems <- fmt.Errorf("Effective(%q) failed during concurrent changes: %v", key, err)
						return
					}
				}
			}
		}()
	}

	close(start)
	writers.Wait()
	close(stopApplier)
	appliers.Wait()
	close(stopReaders)
	readers.Wait()
	close(problems)
	for err := range problems {
		t.Fatal(err)
	}

	deviated := s.Deviations()
	present := make(map[string]bool, len(deviated))
	for _, key := range deviated {
		present[key] = true
	}
	for _, key := range keys {
		if !present[key] {
			t.Fatalf("Deviations() after the concurrent run = %v, want the key %q to be present", deviated, key)
		}
		want := fmt.Sprintf("%s-player-%d", key, rounds-1)
		if got := effectiveOf(t, s, key); got != want {
			t.Fatalf("Effective(%q) after the concurrent run = %q, want the last player value %q", key, got, want)
		}
	}
	if stats := s.Stats(); stats.Applies == 0 {
		t.Fatalf("Stats.Applies after the concurrent run = %d, want at least one apply", stats.Applies)
	}
}
