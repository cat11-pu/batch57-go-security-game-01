package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-01"
)

func newCatalog(t *testing.T, defaultTag string, maxDepth int) *impl.LocaleFallbackCatalog {
	t.Helper()
	c := impl.NewLocaleCatalog(defaultTag, maxDepth)
	if c == nil {
		t.Fatal("NewLocaleCatalog returned nil")
	}
	return c
}

func mustRegister(t *testing.T, c *impl.LocaleFallbackCatalog, tag string, entries map[string]string) {
	t.Helper()
	if err := c.Register(tag, entries); err != nil {
		t.Fatalf("Register(%q) failed: %v", tag, err)
	}
}

func mustResolve(t *testing.T, c *impl.LocaleFallbackCatalog, tag, key string) string {
	t.Helper()
	value, err := c.Resolve(tag, key)
	if err != nil {
		t.Fatalf("Resolve(%q, %q) failed: %v", tag, key, err)
	}
	return value
}

func TestCatalogInactiveUntilDefaultRegistered(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始"})
	if _, err := c.Resolve("zh", "menu.start"); !errors.Is(err, impl.ErrDefaultMissing) {
		t.Fatalf("Resolve before default registration error = %v, want ErrDefaultMissing", err)
	}
	if _, err := c.HitLevel("zh", "menu.start"); !errors.Is(err, impl.ErrDefaultMissing) {
		t.Fatalf("HitLevel before default registration error = %v, want ErrDefaultMissing", err)
	}
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	if got := mustResolve(t, c, "zh", "menu.start"); got != "开始" {
		t.Fatalf("Resolve after default registration = %q, want %q", got, "开始")
	}
	level, err := c.HitLevel("zh", "menu.start")
	if err != nil {
		t.Fatalf("HitLevel after default registration failed: %v", err)
	}
	if level != "zh" {
		t.Fatalf("HitLevel after default registration = %q, want zh", level)
	}
}

func TestResolveDirectHitReportsOwnLevel(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start", "menu.quit": "Quit"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始"})
	mustRegister(t, c, "zh-Hant", map[string]string{"menu.start": "開始"})
	if got := mustResolve(t, c, "zh-Hant", "menu.start"); got != "開始" {
		t.Fatalf("Resolve(zh-Hant) = %q, want %q", got, "開始")
	}
	level, err := c.HitLevel("zh-Hant", "menu.start")
	if err != nil {
		t.Fatalf("HitLevel(zh-Hant) failed: %v", err)
	}
	if level != "zh-Hant" {
		t.Fatalf("HitLevel(zh-Hant) = %q, want zh-Hant", level)
	}
	if got := mustResolve(t, c, "zh", "menu.start"); got != "开始" {
		t.Fatalf("Resolve(zh) = %q, want %q", got, "开始")
	}
	if got := mustResolve(t, c, "en", "menu.quit"); got != "Quit" {
		t.Fatalf("Resolve(en) = %q, want Quit", got)
	}
}

func TestInvalidTagsRejected(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	badTags := []string{"", "-zh", "zh-", "zh--TW", "zh_Hant", "zh Hant"}
	for _, tag := range badTags {
		if err := c.Register(tag, nil); !errors.Is(err, impl.ErrTagInvalid) {
			t.Fatalf("Register(%q) error = %v, want ErrTagInvalid", tag, err)
		}
		if _, err := c.Resolve(tag, "menu.start"); !errors.Is(err, impl.ErrTagInvalid) {
			t.Fatalf("Resolve(%q) error = %v, want ErrTagInvalid", tag, err)
		}
		if _, err := c.HitLevel(tag, "menu.start"); !errors.Is(err, impl.ErrTagInvalid) {
			t.Fatalf("HitLevel(%q) error = %v, want ErrTagInvalid", tag, err)
		}
	}
	if err := c.SetFallback("zh", "zh--TW"); !errors.Is(err, impl.ErrTagInvalid) {
		t.Fatalf("SetFallback with invalid next error = %v, want ErrTagInvalid", err)
	}
	if err := c.SetDefault("zh-Hant-"); !errors.Is(err, impl.ErrTagInvalid) {
		t.Fatalf("SetDefault with invalid tag error = %v, want ErrTagInvalid", err)
	}
	if err := c.Disable(""); !errors.Is(err, impl.ErrTagInvalid) {
		t.Fatalf("Disable with empty tag error = %v, want ErrTagInvalid", err)
	}
}

func TestResolveDoesNotMergeLowerLevels(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start", "menu.quit": "Quit"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始", "menu.quit": "退出"})
	mustRegister(t, c, "zh-Hant", map[string]string{"menu.start": "開始"})
	if got := mustResolve(t, c, "zh-Hant", "menu.start"); got != "開始" {
		t.Fatalf("Resolve(zh-Hant) = %q, want its own entry %q", got, "開始")
	}
	if got := mustResolve(t, c, "zh", "menu.quit"); got != "退出" {
		t.Fatalf("Resolve(zh) = %q, want its own entry %q", got, "退出")
	}
	if got := mustResolve(t, c, "en", "menu.start"); got != "Start" {
		t.Fatalf("Resolve(en) = %q, want Start", got)
	}
}

func TestUnknownTagFallsToDefault(t *testing.T) {
	c := newCatalog(t, "en-US", 8)
	mustRegister(t, c, "en-US", map[string]string{"menu.start": "Start"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始"})
	if got := mustResolve(t, c, "ko-KR", "menu.start"); got != "Start" {
		t.Fatalf("Resolve(ko-KR) = %q, want the default value", got)
	}
	if got := mustResolve(t, c, "ja", "menu.start"); got != "Start" {
		t.Fatalf("Resolve(ja) = %q, want the default value", got)
	}
	level, err := c.HitLevel("ko-KR", "menu.start")
	if err != nil {
		t.Fatalf("HitLevel(ko-KR) failed: %v", err)
	}
	if level != "en-US" {
		t.Fatalf("HitLevel(ko-KR) = %q, want en-US", level)
	}
}

func TestEmptyAndBlankValuesNeverReturned(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "", "menu.quit": "   "})
	if got := mustResolve(t, c, "zh", "menu.start"); got != "Start" {
		t.Fatalf("Resolve over an empty entry = %q, want the default value", got)
	}
	value, err := c.Resolve("zh", "menu.quit")
	if !errors.Is(err, impl.ErrEmptyValue) {
		t.Fatalf("Resolve over a blank entry error = %v, want ErrEmptyValue", err)
	}
	if value != "" {
		t.Fatalf("blank entry produced %q, want no value at all", value)
	}
}

func TestSetDefaultRequiresRegisteredTag(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始"})
	if err := c.SetDefault("ja"); !errors.Is(err, impl.ErrTagUnregistered) {
		t.Fatalf("SetDefault to an unregistered tag error = %v, want ErrTagUnregistered", err)
	}
	if got := mustResolve(t, c, "ko", "menu.start"); got != "Start" {
		t.Fatalf("Resolve after rejected SetDefault = %q, want Start", got)
	}
	if err := c.SetDefault("zh"); err != nil {
		t.Fatalf("SetDefault to a registered tag failed: %v", err)
	}
	if got := mustResolve(t, c, "ko", "menu.start"); got != "开始" {
		t.Fatalf("Resolve after SetDefault = %q, want %q", got, "开始")
	}
}

func TestSetDefaultChangesTerminalLanguage(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	mustRegister(t, c, "fr", map[string]string{"menu.start": "Démarrer"})
	if got := mustResolve(t, c, "ko-KR", "menu.start"); got != "Start" {
		t.Fatalf("Resolve before SetDefault = %q, want Start", got)
	}
	if err := c.SetDefault("fr"); err != nil {
		t.Fatalf("SetDefault(fr) failed: %v", err)
	}
	if got := mustResolve(t, c, "ko-KR", "menu.start"); got != "Démarrer" {
		t.Fatalf("Resolve after SetDefault = %q, want the fr value", got)
	}
	level, err := c.HitLevel("ko-KR", "menu.start")
	if err != nil {
		t.Fatalf("HitLevel after SetDefault failed: %v", err)
	}
	if level != "fr" {
		t.Fatalf("HitLevel after SetDefault = %q, want fr", level)
	}
	if got := mustResolve(t, c, "ko-KR", "menu.start"); got != "Démarrer" {
		t.Fatalf("repeated Resolve = %q, want the stable fr value", got)
	}
}

func TestDepthCapRejectsLongFallback(t *testing.T) {
	c := newCatalog(t, "en", 2)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	if _, err := c.Resolve("ja-JP", "menu.start"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("Resolve over a three-level path error = %v, want ErrDepthExceeded", err)
	}
	short := newCatalog(t, "en", 1)
	mustRegister(t, short, "en", map[string]string{"menu.start": "Start"})
	if got := mustResolve(t, short, "en", "menu.start"); got != "Start" {
		t.Fatalf("Resolve at the depth cap = %q, want Start", got)
	}
	chained := newCatalog(t, "en", 2)
	mustRegister(t, chained, "en", map[string]string{"menu.start": "Start"})
	if err := chained.SetFallback("ko", "ja"); err != nil {
		t.Fatalf("SetFallback(ko, ja) failed: %v", err)
	}
	if _, err := chained.Resolve("ko", "menu.start"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("Resolve over an explicit chain error = %v, want ErrDepthExceeded", err)
	}
}

func TestExplicitFallbackOverridesTruncation(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始"})
	mustRegister(t, c, "yue", map[string]string{"menu.start": "開始"})
	if got := mustResolve(t, c, "zh-Hant", "menu.start"); got != "开始" {
		t.Fatalf("Resolve before SetFallback = %q, want the truncated zh value", got)
	}
	if err := c.SetFallback("zh-Hant", "yue"); err != nil {
		t.Fatalf("SetFallback(zh-Hant, yue) failed: %v", err)
	}
	if got := mustResolve(t, c, "zh-Hant", "menu.start"); got != "開始" {
		t.Fatalf("Resolve after SetFallback = %q, want the explicit yue value", got)
	}
	level, err := c.HitLevel("zh-Hant", "menu.start")
	if err != nil {
		t.Fatalf("HitLevel after SetFallback failed: %v", err)
	}
	if level != "yue" {
		t.Fatalf("HitLevel after SetFallback = %q, want yue", level)
	}
}

func TestSetFallbackRejectsCycleAndKeepsState(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始"})
	if err := c.SetFallback("zh-Hant-TW", "zh"); err != nil {
		t.Fatalf("SetFallback(zh-Hant-TW, zh) failed: %v", err)
	}
	if got := mustResolve(t, c, "zh-Hant-TW", "menu.start"); got != "开始" {
		t.Fatalf("Resolve over the explicit link = %q, want %q", got, "开始")
	}
	if err := c.SetFallback("zh", "zh-Hant-TW"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("SetFallback forming a loop error = %v, want ErrCycle", err)
	}
	if err := c.SetFallback("zh", "zh"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("SetFallback pointing at itself error = %v, want ErrCycle", err)
	}
	if got := mustResolve(t, c, "zh-Hant-TW", "menu.start"); got != "开始" {
		t.Fatalf("Resolve after rejected links = %q, want the untouched %q", got, "开始")
	}
	level, err := c.HitLevel("zh-Hant-TW", "menu.start")
	if err != nil {
		t.Fatalf("HitLevel after rejected links failed: %v", err)
	}
	if level != "zh" {
		t.Fatalf("HitLevel after rejected links = %q, want zh", level)
	}
}

func TestDisableSkipsLevelAndEnableRestores(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始"})
	mustRegister(t, c, "zh-Hant", map[string]string{"menu.start": "開始"})
	if got := mustResolve(t, c, "zh-Hant-TW", "menu.start"); got != "開始" {
		t.Fatalf("Resolve before Disable = %q, want %q", got, "開始")
	}
	if err := c.Disable("zh-Hant"); err != nil {
		t.Fatalf("Disable(zh-Hant) failed: %v", err)
	}
	if got := mustResolve(t, c, "zh-Hant-TW", "menu.start"); got != "开始" {
		t.Fatalf("Resolve while the level is disabled = %q, want the zh value", got)
	}
	level, err := c.HitLevel("zh-Hant-TW", "menu.start")
	if err != nil {
		t.Fatalf("HitLevel while the level is disabled failed: %v", err)
	}
	if level != "zh" {
		t.Fatalf("HitLevel while disabled = %q, want zh", level)
	}
	if err := c.Enable("zh-Hant"); err != nil {
		t.Fatalf("Enable(zh-Hant) failed: %v", err)
	}
	if got := mustResolve(t, c, "zh-Hant-TW", "menu.start"); got != "開始" {
		t.Fatalf("Resolve after Enable = %q, want %q", got, "開始")
	}
	level, err = c.HitLevel("zh-Hant-TW", "menu.start")
	if err != nil {
		t.Fatalf("HitLevel after Enable failed: %v", err)
	}
	if level != "zh-Hant" {
		t.Fatalf("HitLevel after Enable = %q, want zh-Hant", level)
	}
	if err := c.Enable("ko"); !errors.Is(err, impl.ErrTagUnregistered) {
		t.Fatalf("Enable of an unregistered tag error = %v, want ErrTagUnregistered", err)
	}
	if err := c.Disable("ko"); !errors.Is(err, impl.ErrTagUnregistered) {
		t.Fatalf("Disable of an unregistered tag error = %v, want ErrTagUnregistered", err)
	}
}

func TestMissingReportsSortedKeys(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	for _, key := range []string{"zeta.key", "alpha.key", "mid.key"} {
		if _, err := c.Resolve("zh-Hant-TW", key); !errors.Is(err, impl.ErrKeyMissing) {
			t.Fatalf("Resolve(zh-Hant-TW, %q) error = %v, want ErrKeyMissing", key, err)
		}
	}
	got := c.Missing("zh-Hant-TW")
	want := []string{"alpha.key", "mid.key", "zeta.key"}
	if !slices.Equal(got, want) {
		t.Fatalf("Missing(zh-Hant-TW) = %v, want %v", got, want)
	}
	if other := c.Missing("zh"); len(other) != 0 {
		t.Fatalf("Missing(zh) = %v, want no keys for another tag", other)
	}
	if _, err := c.Resolve("zh-Hant-TW", "alpha.key"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("repeated Resolve error = %v, want ErrKeyMissing", err)
	}
	if again := c.Missing("zh-Hant-TW"); !slices.Equal(again, want) {
		t.Fatalf("repeated Missing = %v, want the stable %v", again, want)
	}
}

func TestSnapshotRestorePreservesCatalog(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始"})
	mustRegister(t, c, "zh-Hant", map[string]string{"menu.start": "開始"})
	if err := c.SetFallback("zh-Hant-TW", "zh"); err != nil {
		t.Fatalf("SetFallback(zh-Hant-TW, zh) failed: %v", err)
	}
	if err := c.Disable("zh-Hant"); err != nil {
		t.Fatalf("Disable(zh-Hant) failed: %v", err)
	}
	if got := mustResolve(t, c, "zh-Hant-TW", "menu.start"); got != "开始" {
		t.Fatalf("Resolve before snapshot = %q, want the zh value", got)
	}
	if _, err := c.Resolve("zh-Hant-TW", "absent.key"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("missing lookup before snapshot error = %v, want ErrKeyMissing", err)
	}
	snapshot, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCatalog(t, "fr", 2)
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := mustResolve(t, restored, "ja", "menu.start"); got != "Start" {
		t.Fatalf("Resolve after Restore = %q, want the restored default value", got)
	}
	if got := mustResolve(t, restored, "zh-Hant", "menu.start"); got != "开始" {
		t.Fatalf("Resolve on the restored disabled level = %q, want the zh value", got)
	}
	if got := mustResolve(t, restored, "zh-Hant-TW", "menu.start"); got != "开始" {
		t.Fatalf("Resolve over the restored explicit link = %q, want the zh value", got)
	}
	if missingKeys := restored.Missing("zh-Hant-TW"); !slices.Equal(missingKeys, []string{"absent.key"}) {
		t.Fatalf("Missing after Restore = %v, want the restored key set", missingKeys)
	}
	if err := restored.Restore([]byte("not a catalog snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of broken data error = %v, want ErrInvalidSnapshot", err)
	}
	if got := mustResolve(t, restored, "ja", "menu.start"); got != "Start" {
		t.Fatalf("Resolve after rejected Restore = %q, want the untouched state", got)
	}
	if missingKeys := restored.Missing("zh-Hant-TW"); !slices.Equal(missingKeys, []string{"absent.key"}) {
		t.Fatalf("Missing after rejected Restore = %v, want the untouched key set", missingKeys)
	}
}

func TestConcurrentResolvesAreStable(t *testing.T) {
	c := newCatalog(t, "en", 8)
	mustRegister(t, c, "en", map[string]string{"menu.start": "Start", "menu.quit": "Quit"})
	mustRegister(t, c, "zh", map[string]string{"menu.start": "开始"})
	mustRegister(t, c, "zh-Hant", map[string]string{"menu.start": "開始"})
	const workers = 8
	values := make([]string, workers)
	levels := make([]string, workers)
	errs := make([]error, workers)
	levelErrs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			values[idx], errs[idx] = c.Resolve("zh-Hant-TW", "menu.start")
			levels[idx], levelErrs[idx] = c.HitLevel("zh-Hant-TW", "menu.start")
		}(i)
	}
	close(start)
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Resolve %d failed: %v", i, errs[i])
		}
		if values[i] != "開始" {
			t.Fatalf("concurrent Resolve %d = %q, want %q", i, values[i], "開始")
		}
		if levelErrs[i] != nil {
			t.Fatalf("concurrent HitLevel %d failed: %v", i, levelErrs[i])
		}
		if levels[i] != "zh-Hant" {
			t.Fatalf("concurrent HitLevel %d = %q, want zh-Hant", i, levels[i])
		}
	}
}
