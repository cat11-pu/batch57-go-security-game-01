package task

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-15"
)

func testSettings() []impl.SettingSpec {
	return []impl.SettingSpec{
		{Key: "quality", Values: []string{"low", "medium", "high", "ultra"}, Default: "medium", DeviceBound: true},
		{Key: "volume", Values: []string{"0", "20", "30", "50", "80", "100"}, Default: "50"},
	}
}

func newSplit(t *testing.T, capability int) *impl.SettingsPersistenceSplit {
	t.Helper()
	return newSplitAtVersion(t, capability, 0)
}

func newSplitAtVersion(t *testing.T, capability, version int) *impl.SettingsPersistenceSplit {
	t.Helper()
	s := impl.NewSettingsPersistenceSplit(impl.Config{
		Capability:     capability,
		OutlineVersion: version,
		Settings:       testSettings(),
	})
	if s == nil {
		t.Fatal("NewSettingsPersistenceSplit returned nil")
	}
	return s
}

func mustSet(t *testing.T, s *impl.SettingsPersistenceSplit, key, value string) {
	t.Helper()
	if err := s.SetUser(key, value); err != nil {
		t.Fatalf("SetUser(%q, %q) failed: %v", key, value, err)
	}
}

func mustPersist(t *testing.T, s *impl.SettingsPersistenceSplit) []byte {
	t.Helper()
	data, err := s.Persist()
	if err != nil {
		t.Fatalf("Persist failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Persist returned an empty payload")
	}
	return data
}

func mustLoad(t *testing.T, s *impl.SettingsPersistenceSplit, data []byte) impl.LoadReport {
	t.Helper()
	report, err := s.Load(data)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	return report
}

func mustEffective(t *testing.T, s *impl.SettingsPersistenceSplit, key string) string {
	t.Helper()
	value, err := s.Effective(key)
	if err != nil {
		t.Fatalf("Effective(%q) failed: %v", key, err)
	}
	return value
}

func mustUserValue(t *testing.T, s *impl.SettingsPersistenceSplit, key string) string {
	t.Helper()
	value, err := s.UserValue(key)
	if err != nil {
		t.Fatalf("UserValue(%q) failed: %v", key, err)
	}
	return value
}

func mustMissing(t *testing.T, s *impl.SettingsPersistenceSplit, key string) bool {
	t.Helper()
	missing, err := s.Missing(key)
	if err != nil {
		t.Fatalf("Missing(%q) failed: %v", key, err)
	}
	return missing
}

func mustSnapshot(t *testing.T, s *impl.SettingsPersistenceSplit) []byte {
	t.Helper()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	return data
}

func TestSetUserRejectsUnknownKeyAndInvalidValue(t *testing.T) {
	s := newSplit(t, 2)
	if err := s.SetUser("gamma", "on"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("SetUser with an unregistered key error = %v, want ErrKeyUnknown", err)
	}
	if err := s.SetUser("volume", "55"); !errors.Is(err, impl.ErrValueInvalid) {
		t.Fatalf("SetUser with a value outside the allowed set error = %v, want ErrValueInvalid", err)
	}
	if got := mustUserValue(t, s, "volume"); got != "50" {
		t.Fatalf("UserValue(volume) after a rejected write = %q, want the untouched default 50", got)
	}
	if missing := mustMissing(t, s, "volume"); !missing {
		t.Fatal("a rejected write turned volume into an explicitly set item")
	}

	mustSet(t, s, "quality", "high")
	if err := s.SetUser("quality", "cinematic"); !errors.Is(err, impl.ErrValueInvalid) {
		t.Fatalf("SetUser with an unknown quality error = %v, want ErrValueInvalid", err)
	}
	if got := mustEffective(t, s, "quality"); got != "high" {
		t.Fatalf("Effective(quality) after a rejected write = %q, want the stored user value high", got)
	}
	if got := mustUserValue(t, s, "quality"); got != "high" {
		t.Fatalf("UserValue(quality) after a rejected write = %q, want high", got)
	}

	for _, key := range []string{"gamma", ""} {
		if _, err := s.Effective(key); !errors.Is(err, impl.ErrKeyUnknown) {
			t.Fatalf("Effective(%q) error = %v, want ErrKeyUnknown", key, err)
		}
		if _, err := s.UserValue(key); !errors.Is(err, impl.ErrKeyUnknown) {
			t.Fatalf("UserValue(%q) error = %v, want ErrKeyUnknown", key, err)
		}
		if _, err := s.Missing(key); !errors.Is(err, impl.ErrKeyUnknown) {
			t.Fatalf("Missing(%q) error = %v, want ErrKeyUnknown", key, err)
		}
		if err := s.SetDefault(key, "on"); !errors.Is(err, impl.ErrKeyUnknown) {
			t.Fatalf("SetDefault(%q) error = %v, want ErrKeyUnknown", key, err)
		}
	}
	if err := s.SetDefault("quality", "cinematic"); !errors.Is(err, impl.ErrValueInvalid) {
		t.Fatalf("SetDefault with an unknown quality error = %v, want ErrValueInvalid", err)
	}
}

func TestSetUserUpdatesBothLayers(t *testing.T) {
	s := newSplit(t, 3)
	stats := s.Stats()
	if stats.Items != 2 || stats.Set != 0 || stats.Missing != 2 || stats.Fallbacks != 0 || stats.Recomputed != 0 {
		t.Fatalf("Stats of a new store = %+v, want two missing items and zero counters", stats)
	}

	mustSet(t, s, "quality", "ultra")
	mustSet(t, s, "volume", "20")

	if got := mustEffective(t, s, "quality"); got != "ultra" {
		t.Fatalf("Effective(quality) = %q, want ultra on a device that reaches the strongest tier", got)
	}
	if got := mustUserValue(t, s, "quality"); got != "ultra" {
		t.Fatalf("UserValue(quality) = %q, want ultra", got)
	}
	if missing := mustMissing(t, s, "quality"); missing {
		t.Fatal("Missing(quality) reports true after an explicit user value")
	}
	if got := mustEffective(t, s, "volume"); got != "20" {
		t.Fatalf("Effective(volume) = %q, want the explicit user value 20", got)
	}
	if stats := s.Stats(); stats.Set != 2 || stats.Missing != 0 {
		t.Fatalf("Stats after two explicit values = %+v, want both items set", stats)
	}
}

func TestPersistStoresUserValuesOnly(t *testing.T) {
	low := newSplit(t, 1)
	mustSet(t, low, "quality", "ultra")
	data := mustPersist(t, low)
	if !bytes.Equal(data, mustPersist(t, low)) {
		t.Fatal("Persist returned different bytes for the same user values")
	}

	strong := newSplit(t, 3)
	report := mustLoad(t, strong, data)
	if got := mustEffective(t, strong, "quality"); got != "ultra" {
		t.Fatalf("Effective(quality) after loading on a stronger device = %q, want ultra; the capped value of the old device leaked into the outline", got)
	}
	if got := mustUserValue(t, strong, "quality"); got != "ultra" {
		t.Fatalf("UserValue(quality) after loading on a stronger device = %q, want ultra", got)
	}
	if report.Restored != 1 || report.Missing != 1 || report.EffectiveDropped != 0 || report.Fallback {
		t.Fatalf("LoadReport = %+v, want one restored item, one missing item and no fallback", report)
	}
}

func TestPersistIsIndependentOfInsertionOrder(t *testing.T) {
	first := newSplit(t, 2)
	mustSet(t, first, "quality", "high")
	mustSet(t, first, "volume", "20")

	second := newSplit(t, 2)
	mustSet(t, second, "volume", "20")
	mustSet(t, second, "quality", "high")

	if !bytes.Equal(mustPersist(t, first), mustPersist(t, second)) {
		t.Fatal("Persist depends on the order in which the user values were set")
	}
}

func TestLoadRecomputesEffectiveForCapability(t *testing.T) {
	source := newSplit(t, 3)
	mustSet(t, source, "quality", "ultra")
	mustSet(t, source, "volume", "80")
	data := mustPersist(t, source)

	restricted := newSplit(t, 1)
	mustLoad(t, restricted, data)
	if got := mustEffective(t, restricted, "quality"); got != "medium" {
		t.Fatalf("Effective(quality) on a one-tier device = %q, want medium", got)
	}
	if got := mustUserValue(t, restricted, "quality"); got != "ultra" {
		t.Fatalf("UserValue(quality) on a one-tier device = %q, want the stored ultra", got)
	}
	if got := mustEffective(t, restricted, "volume"); got != "80" {
		t.Fatalf("Effective(volume) on a one-tier device = %q, want 80; volume is not bound to the device tier", got)
	}

	mid := newSplit(t, 2)
	mustLoad(t, mid, data)
	if got := mustEffective(t, mid, "quality"); got != "high" {
		t.Fatalf("Effective(quality) on a two-tier device = %q, want high", got)
	}

	strong := newSplit(t, 3)
	mustLoad(t, strong, data)
	if got := mustEffective(t, strong, "quality"); got != "ultra" {
		t.Fatalf("Effective(quality) on a three-tier device = %q, want ultra", got)
	}
}

func TestLoadReplacesMemoryWholesale(t *testing.T) {
	s := newSplit(t, 2)
	mustSet(t, s, "quality", "high")
	mustSet(t, s, "volume", "20")

	other := newSplit(t, 2)
	mustSet(t, other, "volume", "80")
	report := mustLoad(t, s, mustPersist(t, other))

	if got := mustEffective(t, s, "quality"); got != "medium" {
		t.Fatalf("Effective(quality) after loading an outline without quality = %q, want the default medium", got)
	}
	if missing := mustMissing(t, s, "quality"); !missing {
		t.Fatal("quality stayed explicitly set after loading an outline without it")
	}
	if got := mustEffective(t, s, "volume"); got != "80" {
		t.Fatalf("Effective(volume) after loading = %q, want 80", got)
	}
	if report.Restored != 1 || report.Missing != 1 {
		t.Fatalf("LoadReport = %+v, want one restored item and one missing item", report)
	}
	if stats := s.Stats(); stats.Set != 1 || stats.Missing != 1 {
		t.Fatalf("Stats after a whole replacement = %+v, want one set item and one missing item", stats)
	}
}

func TestMissingItemsFollowTheDefault(t *testing.T) {
	s := newSplit(t, 2)
	if missing := mustMissing(t, s, "quality"); !missing {
		t.Fatal("Missing(quality) reports false before any user value was written")
	}
	if got := mustUserValue(t, s, "quality"); got != "medium" {
		t.Fatalf("UserValue(quality) of a missing item = %q, want the default medium", got)
	}
	if got := mustEffective(t, s, "quality"); got != "medium" {
		t.Fatalf("Effective(quality) of a missing item = %q, want the default medium", got)
	}
	if got := mustEffective(t, s, "volume"); got != "50" {
		t.Fatalf("Effective(volume) of a missing item = %q, want the default 50", got)
	}

	weak := newSplit(t, 0)
	if got := mustEffective(t, weak, "quality"); got != "low" {
		t.Fatalf("Effective(quality) of the default on the weakest device = %q, want low", got)
	}
}

func TestSetDefaultOnlyMovesMissingItems(t *testing.T) {
	s := newSplit(t, 3)
	mustSet(t, s, "quality", "low")
	if err := s.SetDefault("volume", "30"); err != nil {
		t.Fatalf("SetDefault(volume, 30) failed: %v", err)
	}
	if got := mustEffective(t, s, "volume"); got != "30" {
		t.Fatalf("Effective(volume) after a new default = %q, want 30", got)
	}
	if got := mustUserValue(t, s, "volume"); got != "30" {
		t.Fatalf("UserValue(volume) after a new default = %q, want 30", got)
	}
	if missing := mustMissing(t, s, "volume"); !missing {
		t.Fatal("changing a default turned a missing item into an explicitly set one")
	}

	if err := s.SetDefault("quality", "ultra"); err != nil {
		t.Fatalf("SetDefault(quality, ultra) failed: %v", err)
	}
	if got := mustEffective(t, s, "quality"); got != "low" {
		t.Fatalf("Effective(quality) after changing its default = %q, want the explicit user value low", got)
	}

	fresh := newSplit(t, 3)
	mustLoad(t, fresh, mustPersist(t, s))
	if got := mustEffective(t, fresh, "volume"); got != "50" {
		t.Fatalf("Effective(volume) after reload = %q, want the factory default 50; a default was written into the outline", got)
	}
	if got := mustEffective(t, fresh, "quality"); got != "low" {
		t.Fatalf("Effective(quality) after reload = %q, want low", got)
	}
}

func TestCorruptOutlineFallsBackAndIsNotWrittenBack(t *testing.T) {
	s := newSplit(t, 2)
	mustSet(t, s, "quality", "high")
	mustSet(t, s, "volume", "20")
	data := mustPersist(t, s)

	report, err := s.Load(data[:len(data)/2])
	if !errors.Is(err, impl.ErrOutlineCorrupt) {
		t.Fatalf("Load of a truncated outline error = %v, want ErrOutlineCorrupt", err)
	}
	if !report.Fallback || report.Missing != 2 {
		t.Fatalf("LoadReport of a truncated outline = %+v, want a fallback with two missing items", report)
	}
	if got := mustEffective(t, s, "quality"); got != "medium" {
		t.Fatalf("Effective(quality) after a corrupt fallback = %q, want the default medium", got)
	}
	if got := mustEffective(t, s, "volume"); got != "50" {
		t.Fatalf("Effective(volume) after a corrupt fallback = %q, want the default 50", got)
	}
	if missing := mustMissing(t, s, "quality"); !missing {
		t.Fatal("quality kept a user value after a corrupt fallback")
	}
	if missing := mustMissing(t, s, "volume"); !missing {
		t.Fatal("volume kept a user value after a corrupt fallback")
	}
	if stats := s.Stats(); stats.Set != 0 || stats.Missing != 2 || stats.Fallbacks != 1 || stats.Recomputed != 2 {
		t.Fatalf("Stats after a corrupt fallback = %+v, want no user values, one fallback and two recomputed values", stats)
	}

	tail := append(append([]byte{}, data...), 'x')
	if _, err := s.Load(tail); !errors.Is(err, impl.ErrOutlineCorrupt) {
		t.Fatalf("Load of an outline with trailing bytes error = %v, want ErrOutlineCorrupt", err)
	}

	clean := mustPersist(t, s)
	fresh := newSplit(t, 2)
	mustLoad(t, fresh, clean)
	if missing := mustMissing(t, fresh, "volume"); !missing {
		t.Fatal("the rejected outline was written back into the persisted layer")
	}
}

func TestUnknownOutlineVersionKeepsBothLayers(t *testing.T) {
	newer := newSplitAtVersion(t, 2, impl.CurrentOutlineVersion+1)
	mustSet(t, newer, "quality", "high")
	data := mustPersist(t, newer)

	older := newSplit(t, 2)
	mustSet(t, older, "volume", "20")
	before := mustPersist(t, older)

	report, err := older.Load(data)
	if !errors.Is(err, impl.ErrOutlineVersion) {
		t.Fatalf("Load of an outline from a newer version error = %v, want ErrOutlineVersion", err)
	}
	if report.Fallback {
		t.Fatalf("LoadReport of an unreadable version = %+v, want no fallback", report)
	}
	if got := mustEffective(t, older, "volume"); got != "20" {
		t.Fatalf("Effective(volume) after a rejected outline = %q, want the existing 20", got)
	}
	if missing := mustMissing(t, older, "volume"); missing {
		t.Fatal("a rejected outline dropped the existing user value of volume")
	}
	if got := mustEffective(t, older, "quality"); got != "medium" {
		t.Fatalf("Effective(quality) after a rejected outline = %q, want the default medium", got)
	}
	if missing := mustMissing(t, older, "quality"); !missing {
		t.Fatal("a rejected outline created a user value for quality")
	}
	if got := mustPersist(t, older); !bytes.Equal(got, before) {
		t.Fatal("a rejected outline changed the persisted layer")
	}
	if stats := older.Stats(); stats.Set != 1 || stats.Fallbacks != 0 {
		t.Fatalf("Stats after a rejected outline = %+v, want the previous single user value and no fallback", stats)
	}
}

func TestResetClearsUsersAndCounters(t *testing.T) {
	s := newSplit(t, 1)
	mustSet(t, s, "quality", "ultra")
	mustSet(t, s, "volume", "20")

	if err := s.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if missing := mustMissing(t, s, "quality"); !missing {
		t.Fatal("Missing(quality) reports false after Reset")
	}
	if missing := mustMissing(t, s, "volume"); !missing {
		t.Fatal("Missing(volume) reports false after Reset")
	}
	if got := mustEffective(t, s, "quality"); got != "medium" {
		t.Fatalf("Effective(quality) after Reset = %q, want the default medium capped by the current device", got)
	}
	if got := mustEffective(t, s, "volume"); got != "50" {
		t.Fatalf("Effective(volume) after Reset = %q, want the default 50", got)
	}
	if stats := s.Stats(); stats.Items != 2 || stats.Set != 0 || stats.Missing != 2 || stats.Fallbacks != 0 || stats.Recomputed != 0 {
		t.Fatalf("Stats after Reset = %+v, want two missing items and zero counters", stats)
	}

	fresh := newSplit(t, 1)
	mustLoad(t, fresh, mustPersist(t, s))
	if missing := mustMissing(t, fresh, "quality"); !missing {
		t.Fatal("Reset left a user value in the persisted layer")
	}
}

func TestSnapshotRestoresBothLayers(t *testing.T) {
	s := newSplit(t, 3)
	mustSet(t, s, "quality", "high")
	if err := s.SetDefault("volume", "30"); err != nil {
		t.Fatalf("SetDefault(volume, 30) failed: %v", err)
	}
	snap := mustSnapshot(t, s)

	if err := s.SetDefault("volume", "80"); err != nil {
		t.Fatalf("SetDefault(volume, 80) failed: %v", err)
	}
	if got := mustEffective(t, s, "volume"); got != "80" {
		t.Fatalf("Effective(volume) before Restore = %q, want 80", got)
	}

	if err := s.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if missing := mustMissing(t, s, "volume"); !missing {
		t.Fatal("Restore lost the persisted layer: volume should still have no user value")
	}
	if got := mustEffective(t, s, "volume"); got != "30" {
		t.Fatalf("Effective(volume) after Restore = %q, want the memory layer 30 even though the default is now 80", got)
	}
	if got := mustEffective(t, s, "quality"); got != "high" {
		t.Fatalf("Effective(quality) after Restore = %q, want high", got)
	}
	if got := mustUserValue(t, s, "quality"); got != "high" {
		t.Fatalf("UserValue(quality) after Restore = %q, want high", got)
	}
}

func TestRestoreRejectsInvalidSnapshotWithoutChange(t *testing.T) {
	s := newSplit(t, 2)
	mustSet(t, s, "quality", "high")
	before := mustSnapshot(t, s)

	if err := s.Restore([]byte("{broken")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	after := mustSnapshot(t, s)
	if !bytes.Equal(before, after) {
		t.Fatal("a rejected Restore changed one of the two layers")
	}
}

func TestStatsAreRepeatableAcrossLoads(t *testing.T) {
	source := newSplit(t, 2)
	mustSet(t, source, "quality", "high")
	mustSet(t, source, "volume", "20")
	data := mustPersist(t, source)

	first := newSplit(t, 2)
	second := newSplit(t, 2)
	firstReport := mustLoad(t, first, data)
	secondReport := mustLoad(t, second, data)
	if firstReport != secondReport {
		t.Fatalf("LoadReport of the same outline differs: %+v vs %+v", firstReport, secondReport)
	}

	want := impl.SettingsStats{Items: 2, Set: 2, Missing: 0, Fallbacks: 0, Recomputed: 2}
	if got := first.Stats(); got != want {
		t.Fatalf("Stats after loading the outline = %+v, want %+v", got, want)
	}
	if first.Stats() != second.Stats() {
		t.Fatalf("two stores loaded the same outline report different stats: %+v vs %+v", first.Stats(), second.Stats())
	}
	if _, err := first.Load(data); err != nil {
		t.Fatalf("second Load of the same outline failed: %v", err)
	}
	if got := first.Stats(); got != want {
		t.Fatalf("Stats after loading the same outline twice = %+v, want %+v", got, want)
	}
	for _, key := range []string{"quality", "volume"} {
		if a, b := mustEffective(t, first, key), mustEffective(t, second, key); a != b {
			t.Fatalf("Effective(%q) differs between two stores loaded with the same outline: %q vs %q", key, a, b)
		}
	}
}

func TestConcurrentUseKeepsLayersWhole(t *testing.T) {
	s := newSplit(t, 3)
	source := newSplit(t, 3)
	mustSet(t, source, "volume", "80")
	data := mustPersist(t, source)

	allowed := map[string]bool{"0": true, "20": true, "30": true, "50": true, "80": true, "100": true}
	start := make(chan struct{})
	problems := make(chan string, 64)
	report := func(format string, args ...any) {
		select {
		case problems <- fmt.Sprintf(format, args...):
		default:
		}
	}

	var wg sync.WaitGroup
	for _, value := range []string{"20", "80", "20", "80"} {
		value := value
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 100; i++ {
				if err := s.SetUser("volume", value); err != nil {
					report("SetUser(volume, %s) failed: %v", value, err)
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
			for j := 0; j < 100; j++ {
				value, err := s.Effective("volume")
				if err != nil {
					report("Effective(volume) failed: %v", err)
					return
				}
				if !allowed[value] {
					report("Effective(volume) = %q, outside the allowed set", value)
					return
				}
				user, err := s.UserValue("volume")
				if err != nil {
					report("UserValue(volume) failed: %v", err)
					return
				}
				if !allowed[user] {
					report("UserValue(volume) = %q, outside the allowed set", user)
					return
				}
				s.Stats()
			}
		}()
	}
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 50; j++ {
				if _, err := s.Load(data); err != nil {
					report("Load failed: %v", err)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(problems)

	for problem := range problems {
		t.Fatalf("concurrent use broke the store: %s", problem)
	}
	if value := mustEffective(t, s, "volume"); !allowed[value] {
		t.Fatalf("final Effective(volume) = %q, outside the allowed set", value)
	}
}
