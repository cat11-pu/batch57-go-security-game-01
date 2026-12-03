package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-05"
)

func newMerger(t *testing.T, maxPacks, maxEntriesPerPack int) *impl.LocaleModpackMerger {
	t.Helper()
	m := impl.NewLocaleModpackMerger(maxPacks, maxEntriesPerPack)
	if m == nil {
		t.Fatal("NewLocaleModpackMerger returned nil")
	}
	return m
}

func withBase(t *testing.T, m *impl.LocaleModpackMerger, entries map[string]string) {
	t.Helper()
	if err := m.LoadBase(entries); err != nil {
		t.Fatalf("LoadBase failed: %v", err)
	}
}

func addPack(t *testing.T, m *impl.LocaleModpackMerger, id string, priority int, entries map[string]string, requires []string) {
	t.Helper()
	if err := m.AddPack(id, priority, entries, requires); err != nil {
		t.Fatalf("AddPack(%q, %d) failed: %v", id, priority, err)
	}
}

func TestLoadBaseOnlyOnceAndLookup(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"menu.start": "开始", "menu.quit": "退出"})

	value, source, err := m.Resolve("menu.start")
	if err != nil {
		t.Fatalf("Resolve(menu.start) failed: %v", err)
	}
	if value != "开始" || source != "" {
		t.Fatalf("Resolve(menu.start) = %q/%q, want 开始 with an empty source", value, source)
	}

	if err := m.LoadBase(map[string]string{"menu.start": "changed"}); err == nil {
		t.Fatal("a second LoadBase succeeded, want a rejection")
	}
	value, source, err = m.Resolve("menu.start")
	if err != nil || value != "开始" || source != "" {
		t.Fatalf("Resolve(menu.start) after repeated LoadBase = %q/%q/%v, want the first catalog", value, source, err)
	}

	value, source, err = m.Resolve("menu.absent")
	if !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Resolve(menu.absent) error = %v, want ErrKeyMissing", err)
	}
	if value != "" || source != "" {
		t.Fatalf("Resolve(menu.absent) = %q/%q, want empty value and source", value, source)
	}
}

func TestPackAndResolveRequireBase(t *testing.T) {
	m := newMerger(t, 4, 8)
	if err := m.AddPack("alpha", 1, map[string]string{"menu.start": "A"}, nil); !errors.Is(err, impl.ErrBaseMissing) {
		t.Fatalf("AddPack before LoadBase error = %v, want ErrBaseMissing", err)
	}
	value, source, err := m.Resolve("menu.start")
	if !errors.Is(err, impl.ErrBaseMissing) {
		t.Fatalf("Resolve before LoadBase error = %v, want ErrBaseMissing", err)
	}
	if value != "" || source != "" {
		t.Fatalf("Resolve before LoadBase = %q/%q, want empty values", value, source)
	}
	if got := m.Packs(); len(got) != 0 {
		t.Fatalf("Packs before LoadBase = %v, want none", got)
	}
	if stats := m.Stats(); stats.Packs != 0 {
		t.Fatalf("Stats before LoadBase = %+v, want zero packs", stats)
	}
}

func TestDuplicatePackIDRejected(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"menu.start": "基础"})
	addPack(t, m, "extra", 1, map[string]string{"menu.start": "补丁一"}, nil)

	err := m.AddPack("extra", 2, map[string]string{"menu.start": "补丁二"}, nil)
	if !errors.Is(err, impl.ErrPackDuplicate) {
		t.Fatalf("second AddPack(extra) error = %v, want ErrPackDuplicate", err)
	}
	value, source, err := m.Resolve("menu.start")
	if err != nil || value != "补丁一" || source != "extra" {
		t.Fatalf("Resolve(menu.start) = %q/%q/%v, want the first pack content", value, source, err)
	}
	if got := m.Packs(); !reflect.DeepEqual(got, []string{"extra"}) {
		t.Fatalf("Packs = %v, want [extra]", got)
	}
	if stats := m.Stats(); stats.Packs != 1 {
		t.Fatalf("Stats = %+v, want one pack", stats)
	}
}

func TestPriorityRangeValidation(t *testing.T) {
	m := newMerger(t, 3, 8)
	withBase(t, m, map[string]string{"menu.start": "基础"})

	if err := m.AddPack("huge", 1<<20, map[string]string{"menu.start": "H"}, nil); !errors.Is(err, impl.ErrPriorityInvalid) {
		t.Fatalf("AddPack with a huge priority error = %v, want ErrPriorityInvalid", err)
	}
	if err := m.AddPack("negative", -1, map[string]string{"menu.start": "N"}, nil); !errors.Is(err, impl.ErrPriorityInvalid) {
		t.Fatalf("AddPack with a negative priority error = %v, want ErrPriorityInvalid", err)
	}
	if got := m.Packs(); len(got) != 0 {
		t.Fatalf("Packs after rejected priorities = %v, want none", got)
	}

	addPack(t, m, "ok", 2, map[string]string{"menu.start": "OK"}, nil)
	if err := m.SetPriority("ok", 1<<20); !errors.Is(err, impl.ErrPriorityInvalid) {
		t.Fatalf("SetPriority with a huge priority error = %v, want ErrPriorityInvalid", err)
	}
	if err := m.SetPriority("ok", -1); !errors.Is(err, impl.ErrPriorityInvalid) {
		t.Fatalf("SetPriority with a negative priority error = %v, want ErrPriorityInvalid", err)
	}
	if err := m.SetPriority("ghost", 1); !errors.Is(err, impl.ErrPackMissing) {
		t.Fatalf("SetPriority on an unknown pack error = %v, want ErrPackMissing", err)
	}
	value, source, err := m.Resolve("menu.start")
	if err != nil || value != "OK" || source != "ok" {
		t.Fatalf("Resolve(menu.start) = %q/%q/%v, want the ok pack", value, source, err)
	}
}

func TestMissingRequirementRejectsWholePack(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"menu.start": "基础"})
	addPack(t, m, "solo", 1, map[string]string{"solo.only": "S"}, nil)

	err := m.AddPack("needs", 2, map[string]string{"menu.start": "覆盖", "needs.only": "N"}, []string{"solo", "ghost"})
	if !errors.Is(err, impl.ErrPackMissing) {
		t.Fatalf("AddPack with a missing dependency error = %v, want ErrPackMissing", err)
	}
	if got := m.Packs(); !reflect.DeepEqual(got, []string{"solo"}) {
		t.Fatalf("Packs after a rejected pack = %v, want [solo]", got)
	}
	value, source, err := m.Resolve("menu.start")
	if err != nil || value != "基础" || source != "" {
		t.Fatalf("Resolve(menu.start) = %q/%q/%v, want the base content", value, source, err)
	}
	if _, _, err := m.Resolve("needs.only"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Resolve(needs.only) error = %v, want ErrKeyMissing", err)
	}
}

func TestDuplicateRequiresCollapseToOneEdge(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"menu.start": "基础"})
	addPack(t, m, "dep", 1, map[string]string{"dep.only": "D"}, nil)
	addPack(t, m, "user", 2, map[string]string{"user.only": "U"}, []string{"dep", "dep", "dep"})

	missing, err := m.Missing("user")
	if err != nil {
		t.Fatalf("Missing(user) failed: %v", err)
	}
	if len(missing) != 0 {
		t.Fatalf("Missing(user) = %v, want no missing dependencies", missing)
	}
	if err := m.RemovePack("dep"); !errors.Is(err, impl.ErrPackMissing) {
		t.Fatalf("RemovePack(dep) while required error = %v, want ErrPackMissing", err)
	}
	if got := m.Packs(); !reflect.DeepEqual(got, []string{"dep", "user"}) {
		t.Fatalf("Packs = %v, want [dep user]", got)
	}

	if err := m.RemovePack("user"); err != nil {
		t.Fatalf("RemovePack(user) failed: %v", err)
	}
	if err := m.RemovePack("dep"); err != nil {
		t.Fatalf("RemovePack(dep) failed: %v", err)
	}
	if _, _, err := m.Resolve("dep.only"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Resolve(dep.only) after full removal error = %v, want ErrKeyMissing", err)
	}
}

func TestSelfDependencyCycleRejected(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"menu.start": "基础"})

	err := m.AddPack("loop", 1, map[string]string{"menu.start": "循环"}, []string{"loop"})
	if !errors.Is(err, impl.ErrPackCycle) {
		t.Fatalf("AddPack with a self dependency error = %v, want ErrPackCycle", err)
	}
	if got := m.Packs(); len(got) != 0 {
		t.Fatalf("Packs after a cycle rejection = %v, want none", got)
	}
	value, source, err := m.Resolve("menu.start")
	if err != nil || value != "基础" || source != "" {
		t.Fatalf("Resolve(menu.start) = %q/%q/%v, want the untouched base content", value, source, err)
	}
}

func TestHigherPriorityWinsAndStaysStable(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"hud.line": "基础"})
	addPack(t, m, "low", 1, map[string]string{"hud.line": "低", "low.only": "L"}, nil)
	addPack(t, m, "high", 3, map[string]string{"hud.line": "高"}, nil)

	for i := 0; i < 25; i++ {
		value, source, err := m.Resolve("hud.line")
		if err != nil || value != "高" || source != "high" {
			t.Fatalf("Resolve(hud.line) round %d = %q/%q/%v, want the high pack", i, value, source, err)
		}
	}
	value, source, err := m.Resolve("low.only")
	if err != nil || value != "L" || source != "low" {
		t.Fatalf("Resolve(low.only) = %q/%q/%v, want the low pack", value, source, err)
	}
	if got := m.Sources("hud.line"); !reflect.DeepEqual(got, []string{"high", "low"}) {
		t.Fatalf("Sources(hud.line) = %v, want [high low]", got)
	}
}

func TestRemoveOnlyCoveringPackFallsBackToBase(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"menu.start": "基础", "menu.quit": "退出"})
	addPack(t, m, "skin", 2, map[string]string{"menu.start": "皮肤", "menu.quit": "皮肤退出"}, nil)

	value, source, err := m.Resolve("menu.start")
	if err != nil || value != "皮肤" || source != "skin" {
		t.Fatalf("Resolve(menu.start) = %q/%q/%v, want the skin pack", value, source, err)
	}
	if err := m.RemovePack("skin"); err != nil {
		t.Fatalf("RemovePack(skin) failed: %v", err)
	}
	value, source, err = m.Resolve("menu.start")
	if err != nil || value != "基础" || source != "" {
		t.Fatalf("Resolve(menu.start) after removal = %q/%q/%v, want the base content", value, source, err)
	}
	value, source, err = m.Resolve("menu.quit")
	if err != nil || value != "退出" || source != "" {
		t.Fatalf("Resolve(menu.quit) after removal = %q/%q/%v, want the base content", value, source, err)
	}
	if got := m.Sources("menu.start"); len(got) != 0 {
		t.Fatalf("Sources(menu.start) after removal = %v, want none", got)
	}
	if stats := m.Stats(); stats.Packs != 0 {
		t.Fatalf("Stats after removal = %+v, want zero packs", stats)
	}
}

func TestRemoveRequiredAndUnknownPackRejected(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"menu.start": "基础"})

	if err := m.RemovePack("ghost"); !errors.Is(err, impl.ErrPackMissing) {
		t.Fatalf("RemovePack(ghost) error = %v, want ErrPackMissing", err)
	}
	addPack(t, m, "core", 1, map[string]string{"menu.start": "核心"}, nil)
	addPack(t, m, "shell", 2, map[string]string{"shell.only": "壳"}, []string{"core"})

	if err := m.RemovePack("core"); !errors.Is(err, impl.ErrPackMissing) {
		t.Fatalf("RemovePack(core) while required error = %v, want ErrPackMissing", err)
	}
	if got := m.Packs(); !reflect.DeepEqual(got, []string{"core", "shell"}) {
		t.Fatalf("Packs after a rejected removal = %v, want [core shell]", got)
	}
	value, source, err := m.Resolve("menu.start")
	if err != nil || value != "核心" || source != "core" {
		t.Fatalf("Resolve(menu.start) = %q/%q/%v, want the core pack", value, source, err)
	}

	if err := m.RemovePack("shell"); err != nil {
		t.Fatalf("RemovePack(shell) failed: %v", err)
	}
	if err := m.RemovePack("core"); err != nil {
		t.Fatalf("RemovePack(core) failed: %v", err)
	}
	value, source, err = m.Resolve("menu.start")
	if err != nil || value != "基础" || source != "" {
		t.Fatalf("Resolve(menu.start) after full removal = %q/%q/%v, want the base content", value, source, err)
	}
}

func TestSetPriorityReranksSourcesAndKeepsDependencies(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"menu.start": "基础"})
	addPack(t, m, "alpha", 1, map[string]string{"menu.start": "甲"}, nil)
	addPack(t, m, "beta", 2, map[string]string{"menu.start": "乙"}, nil)
	addPack(t, m, "tail", 0, map[string]string{"tail.only": "尾"}, []string{"alpha"})

	if err := m.SetPriority("alpha", 3); err != nil {
		t.Fatalf("SetPriority(alpha, 3) failed: %v", err)
	}
	value, source, err := m.Resolve("menu.start")
	if err != nil || value != "甲" || source != "alpha" {
		t.Fatalf("Resolve(menu.start) = %q/%q/%v, want the alpha pack", value, source, err)
	}
	if got := m.Sources("menu.start"); !reflect.DeepEqual(got, []string{"alpha", "beta"}) {
		t.Fatalf("Sources(menu.start) = %v, want [alpha beta]", got)
	}
	if err := m.RemovePack("alpha"); !errors.Is(err, impl.ErrPackMissing) {
		t.Fatalf("RemovePack(alpha) while required error = %v, want ErrPackMissing", err)
	}

	if err := m.SetPriority("alpha", 0); err != nil {
		t.Fatalf("SetPriority(alpha, 0) failed: %v", err)
	}
	value, source, err = m.Resolve("menu.start")
	if err != nil || value != "乙" || source != "beta" {
		t.Fatalf("Resolve(menu.start) = %q/%q/%v, want the beta pack", value, source, err)
	}
	missing, err := m.Missing("tail")
	if err != nil || len(missing) != 0 {
		t.Fatalf("Missing(tail) = %v/%v, want no missing dependencies", missing, err)
	}
	if err := m.SetPriority("ghost", 1); !errors.Is(err, impl.ErrPackMissing) {
		t.Fatalf("SetPriority on an unknown pack error = %v, want ErrPackMissing", err)
	}
}

func TestSourcesExcludeBaseAndSortByPriority(t *testing.T) {
	m := newMerger(t, 5, 8)
	withBase(t, m, map[string]string{"menu.start": "基础", "menu.quit": "退出"})
	addPack(t, m, "one", 1, map[string]string{"menu.start": "一"}, nil)
	addPack(t, m, "two", 3, map[string]string{"menu.start": "二"}, nil)
	addPack(t, m, "three", 2, map[string]string{"menu.start": "三"}, nil)

	first := m.Sources("menu.start")
	if !reflect.DeepEqual(first, []string{"two", "three", "one"}) {
		t.Fatalf("Sources(menu.start) = %v, want [two three one]", first)
	}
	second := m.Sources("menu.start")
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated Sources(menu.start) = %v then %v, want a stable order", first, second)
	}
	if got := m.Sources("menu.quit"); len(got) != 0 {
		t.Fatalf("Sources(menu.quit) = %v, want no pack", got)
	}
	value, source, err := m.Resolve("menu.quit")
	if err != nil || value != "退出" || source != "" {
		t.Fatalf("Resolve(menu.quit) = %q/%q/%v, want the base content", value, source, err)
	}
	if got := m.Sources("menu.absent"); len(got) != 0 {
		t.Fatalf("Sources(menu.absent) = %v, want none", got)
	}
}

func TestSnapshotRestoreKeepsViewAndDependencies(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"menu.start": "基础", "menu.quit": "退出"})
	addPack(t, m, "alpha", 1, map[string]string{"menu.start": "甲"}, nil)
	addPack(t, m, "beta", 2, map[string]string{"menu.start": "乙", "extra.line": "额外"}, []string{"alpha"})

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newMerger(t, 4, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	value, source, err := restored.Resolve("menu.start")
	if err != nil || value != "乙" || source != "beta" {
		t.Fatalf("restored Resolve(menu.start) = %q/%q/%v, want the beta pack", value, source, err)
	}
	if got := restored.Sources("menu.start"); !reflect.DeepEqual(got, []string{"beta", "alpha"}) {
		t.Fatalf("restored Sources(menu.start) = %v, want [beta alpha]", got)
	}
	value, source, err = restored.Resolve("extra.line")
	if err != nil || value != "额外" || source != "beta" {
		t.Fatalf("restored Resolve(extra.line) = %q/%q/%v, want the beta pack", value, source, err)
	}
	value, source, err = restored.Resolve("menu.quit")
	if err != nil || value != "退出" || source != "" {
		t.Fatalf("restored Resolve(menu.quit) = %q/%q/%v, want the base content", value, source, err)
	}
	if err := restored.RemovePack("alpha"); !errors.Is(err, impl.ErrPackMissing) {
		t.Fatalf("restored RemovePack(alpha) error = %v, want ErrPackMissing", err)
	}
	if got := restored.Packs(); !reflect.DeepEqual(got, []string{"alpha", "beta"}) {
		t.Fatalf("restored Packs = %v, want [alpha beta]", got)
	}
	if missing, err := restored.Missing("beta"); err != nil || len(missing) != 0 {
		t.Fatalf("restored Missing(beta) = %v/%v, want no missing dependencies", missing, err)
	}

	if err := m.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	value, source, err = m.Resolve("menu.start")
	if err != nil || value != "乙" || source != "beta" {
		t.Fatalf("Resolve(menu.start) after a rejected Restore = %q/%q/%v, want the untouched view", value, source, err)
	}
}

func TestConstructorLimitsRejectWholePack(t *testing.T) {
	m := newMerger(t, 2, 2)
	withBase(t, m, map[string]string{"menu.start": "基础"})
	addPack(t, m, "first", 1, map[string]string{"a.only": "A"}, nil)
	addPack(t, m, "second", 1, map[string]string{"b.only": "B"}, nil)

	if err := m.AddPack("third", 1, map[string]string{"c.only": "C"}, nil); err == nil {
		t.Fatal("AddPack past the pack count limit succeeded")
	}
	if got := m.Packs(); !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Fatalf("Packs after a rejected pack = %v, want [first second]", got)
	}
	if _, _, err := m.Resolve("c.only"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Resolve(c.only) error = %v, want ErrKeyMissing", err)
	}

	wide := newMerger(t, 3, 1)
	withBase(t, wide, map[string]string{"menu.start": "基础"})
	if err := wide.AddPack("wide", 1, map[string]string{"x.only": "X", "y.only": "Y"}, nil); err == nil {
		t.Fatal("AddPack past the per-pack entry limit succeeded")
	}
	if got := wide.Packs(); len(got) != 0 {
		t.Fatalf("Packs after a rejected wide pack = %v, want none", got)
	}
	if _, _, err := wide.Resolve("x.only"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Resolve(x.only) error = %v, want ErrKeyMissing", err)
	}
}

func TestConcurrentReadersSeeConsistentView(t *testing.T) {
	m := newMerger(t, 4, 8)
	withBase(t, m, map[string]string{"hud.line": "基础"})
	addPack(t, m, "alpha", 1, map[string]string{"hud.line": "甲"}, nil)
	addPack(t, m, "beta", 2, map[string]string{"hud.line": "乙"}, nil)

	const readers = 4
	const loops = 120
	start := make(chan struct{})
	errs := make(chan error, readers*loops+loops+1)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				value, source, err := m.Resolve("hud.line")
				if err != nil {
					errs <- fmt.Errorf("Resolve failed: %w", err)
					return
				}
				switch source {
				case "alpha":
					if value != "甲" {
						errs <- fmt.Errorf("alpha source reported value %q", value)
						return
					}
				case "beta":
					if value != "乙" {
						errs <- fmt.Errorf("beta source reported value %q", value)
						return
					}
				default:
					errs <- fmt.Errorf("unexpected source %q", source)
					return
				}
				sources := m.Sources("hud.line")
				if !reflect.DeepEqual(sources, []string{"alpha", "beta"}) && !reflect.DeepEqual(sources, []string{"beta", "alpha"}) {
					errs <- fmt.Errorf("Sources returned a partial view %v", sources)
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < loops; i++ {
			priority := 3
			if i%2 == 1 {
				priority = 0
			}
			if err := m.SetPriority("alpha", priority); err != nil {
				errs <- fmt.Errorf("SetPriority failed: %w", err)
				return
			}
		}
	}()
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
