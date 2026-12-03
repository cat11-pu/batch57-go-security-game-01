package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-04"
)

func newOverlay(t *testing.T) *impl.LocaleRegionOverlay {
	t.Helper()
	o := impl.NewLocaleRegionOverlay()
	if o == nil {
		t.Fatal("NewLocaleRegionOverlay returned nil")
	}
	return o
}

func mustLoadBase(t *testing.T, o *impl.LocaleRegionOverlay, tag string, entries map[string]string) {
	t.Helper()
	if err := o.LoadBase(tag, entries); err != nil {
		t.Fatalf("LoadBase(%q) failed: %v", tag, err)
	}
}

func mustApply(t *testing.T, o *impl.LocaleRegionOverlay, region, baseTag string, entries map[string]string, revision int) {
	t.Helper()
	if err := o.ApplyRegion(region, baseTag, entries, revision); err != nil {
		t.Fatalf("ApplyRegion(%q, %q, revision %d) failed: %v", region, baseTag, revision, err)
	}
}

func mustLookup(t *testing.T, o *impl.LocaleRegionOverlay, region, key string) (string, string) {
	t.Helper()
	value, source, err := o.Lookup(region, key)
	if err != nil {
		t.Fatalf("Lookup(%q, %q) failed: %v", region, key, err)
	}
	return value, source
}

func TestOverrideKeyFallsBackToBaseForOtherKeys(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好", "farewell": "再见"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"greet": "您好"}, 1)

	value, source := mustLookup(t, o, "zh-TW", "greet")
	if value != "您好" || source != impl.SourceRegion {
		t.Fatalf("Lookup(zh-TW, greet) = (%q, %q), want (您好, %q)", value, source, impl.SourceRegion)
	}
	value, source = mustLookup(t, o, "zh-TW", "farewell")
	if value != "再见" || source != impl.SourceBase {
		t.Fatalf("Lookup(zh-TW, farewell) = (%q, %q), want the base value 再见 from %q", value, source, impl.SourceBase)
	}
	stats := o.Stats()
	if stats.Bases != 1 || stats.Regions != 1 || stats.Keys != 2 || stats.Overrides != 1 {
		t.Fatalf("Stats = %+v, want one base with two keys and one region with one override", stats)
	}
}

func TestReloadingBaseReplacesWholeCatalog(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好", "farewell": "再见"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"greet": "您好"}, 1)

	mustLoadBase(t, o, "zh", map[string]string{"greet": "嗨", "color": "红"})

	if value, source := mustLookup(t, o, "zh-TW", "greet"); value != "您好" || source != impl.SourceRegion {
		t.Fatalf("override after base reload = (%q, %q), want (您好, %q)", value, source, impl.SourceRegion)
	}
	if value, source := mustLookup(t, o, "zh-TW", "color"); value != "红" || source != impl.SourceBase {
		t.Fatalf("new base key after reload = (%q, %q), want (红, %q)", value, source, impl.SourceBase)
	}
	if _, _, err := o.Lookup("zh-TW", "farewell"); !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("lookup of a key dropped by the reload error = %v, want ErrKeyMissing", err)
	}
}

func TestApplyRegionRejectsMalformedRegionCode(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好"})
	for _, region := range []string{"", "zh", "zh_TW", "zh-", "-TW", "zh-TW-x"} {
		if err := o.ApplyRegion(region, "zh", map[string]string{"greet": "您好"}, 1); !errors.Is(err, impl.ErrRegionInvalid) {
			t.Fatalf("ApplyRegion(%q) error = %v, want ErrRegionInvalid", region, err)
		}
	}
	if o.HasRegion("zh-TW") {
		t.Fatal("a rejected package created the region zh-TW")
	}
	if stats := o.Stats(); stats.Regions != 0 || stats.Overrides != 0 {
		t.Fatalf("Stats after rejected packages = %+v, want no regions", stats)
	}
}

func TestApplyRegionRequiresLoadedBase(t *testing.T) {
	o := newOverlay(t)
	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "您好"}, 1); !errors.Is(err, impl.ErrBaseMissing) {
		t.Fatalf("ApplyRegion without any base error = %v, want ErrBaseMissing", err)
	}
	if o.HasRegion("zh-TW") {
		t.Fatal("an unsuccessful package created the region zh-TW")
	}

	mustLoadBase(t, o, "en", map[string]string{"greet": "Hello"})
	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "您好"}, 1); !errors.Is(err, impl.ErrBaseMissing) {
		t.Fatalf("ApplyRegion naming an unloaded base error = %v, want ErrBaseMissing", err)
	}
	mustApply(t, o, "en-US", "en", map[string]string{"greet": "Hi"}, 1)
	if value, _ := mustLookup(t, o, "en-US", "greet"); value != "Hi" {
		t.Fatalf("Lookup after a valid package = %q, want Hi", value)
	}
}

func TestRegionKeepsItsFirstBaseTag(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好"})
	mustLoadBase(t, o, "en", map[string]string{"greet": "Hello"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"farewell": "再會"}, 1)

	if err := o.ApplyRegion("zh-TW", "en", map[string]string{"greet": "Hi"}, 2); !errors.Is(err, impl.ErrRegionExists) {
		t.Fatalf("ApplyRegion bound to a second base error = %v, want ErrRegionExists", err)
	}
	if value, source := mustLookup(t, o, "zh-TW", "greet"); value != "你好" || source != impl.SourceBase {
		t.Fatalf("Lookup(zh-TW, greet) = (%q, %q), want the zh value 你好 from %q", value, source, impl.SourceBase)
	}
	if value, source := mustLookup(t, o, "zh-TW", "farewell"); value != "再會" || source != impl.SourceRegion {
		t.Fatalf("Lookup(zh-TW, farewell) = (%q, %q), want (再會, %q)", value, source, impl.SourceRegion)
	}
	if rev, err := o.Revision("zh-TW"); err != nil || rev != 1 {
		t.Fatalf("Revision(zh-TW) = (%d, %v), want (1, nil)", rev, err)
	}
}

func TestApplyRegionRejectsEmptyPackage(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好"})
	if err := o.ApplyRegion("zh-TW", "zh", nil, 1); !errors.Is(err, impl.ErrPackageInvalid) {
		t.Fatalf("ApplyRegion with a nil package error = %v, want ErrPackageInvalid", err)
	}
	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{}, 1); !errors.Is(err, impl.ErrPackageInvalid) {
		t.Fatalf("ApplyRegion with an empty package error = %v, want ErrPackageInvalid", err)
	}
	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"": "x"}, 1); !errors.Is(err, impl.ErrPackageInvalid) {
		t.Fatalf("ApplyRegion with a blank key error = %v, want ErrPackageInvalid", err)
	}
	if o.HasRegion("zh-TW") {
		t.Fatal("a rejected package created the region zh-TW")
	}

	mustApply(t, o, "zh-TW", "zh", map[string]string{"greet": "您好"}, 1)
	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{}, 2); !errors.Is(err, impl.ErrPackageInvalid) {
		t.Fatalf("ApplyRegion with an empty replacement error = %v, want ErrPackageInvalid", err)
	}
	if value, _ := mustLookup(t, o, "zh-TW", "greet"); value != "您好" {
		t.Fatalf("value after a rejected replacement = %q, want the untouched 您好", value)
	}
	if rev, err := o.Revision("zh-TW"); err != nil || rev != 1 {
		t.Fatalf("Revision after a rejected replacement = (%d, %v), want (1, nil)", rev, err)
	}
}

func TestApplyRegionRejectsNonPositiveRevision(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好"})
	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "您好"}, 0); !errors.Is(err, impl.ErrPackageInvalid) {
		t.Fatalf("ApplyRegion with revision 0 error = %v, want ErrPackageInvalid", err)
	}
	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "您好"}, -2); !errors.Is(err, impl.ErrPackageInvalid) {
		t.Fatalf("ApplyRegion with a negative revision error = %v, want ErrPackageInvalid", err)
	}
	if o.HasRegion("zh-TW") {
		t.Fatal("a non-positive revision created the region zh-TW")
	}
	if stats := o.Stats(); stats.Regions != 0 || stats.Overrides != 0 {
		t.Fatalf("Stats after rejected revisions = %+v, want no regions", stats)
	}
}

func TestLowerRevisionRejectedAndSameRevisionIdempotent(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"greet": "v3", "farewell": "b3"}, 3)

	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "v2"}, 2); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("ApplyRegion with a lower revision error = %v, want ErrRevisionStale", err)
	}
	if value, _ := mustLookup(t, o, "zh-TW", "greet"); value != "v3" {
		t.Fatalf("greet after a stale package = %q, want the untouched v3", value)
	}
	if value, _ := mustLookup(t, o, "zh-TW", "farewell"); value != "b3" {
		t.Fatalf("farewell after a stale package = %q, want the untouched b3", value)
	}

	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "other", "farewell": "other2"}, 3); err != nil {
		t.Fatalf("ApplyRegion with the same revision failed: %v", err)
	}
	if value, _ := mustLookup(t, o, "zh-TW", "greet"); value != "v3" {
		t.Fatalf("greet after an idempotent package = %q, want the unchanged v3", value)
	}
	if value, _ := mustLookup(t, o, "zh-TW", "farewell"); value != "b3" {
		t.Fatalf("farewell after an idempotent package = %q, want the unchanged b3", value)
	}
	if rev, err := o.Revision("zh-TW"); err != nil || rev != 3 {
		t.Fatalf("Revision after an idempotent package = (%d, %v), want (3, nil)", rev, err)
	}
}

func TestRemoveRegionFallsBackToBase(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好", "farewell": "再见"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"greet": "您好", "farewell": "再會"}, 2)

	if err := o.RemoveRegion("zh-TW"); err != nil {
		t.Fatalf("RemoveRegion failed: %v", err)
	}
	if value, source := mustLookup(t, o, "zh-TW", "greet"); value != "你好" || source != impl.SourceBase {
		t.Fatalf("Lookup(zh-TW, greet) after removal = (%q, %q), want (你好, %q)", value, source, impl.SourceBase)
	}
	if value, source := mustLookup(t, o, "zh-TW", "farewell"); value != "再见" || source != impl.SourceBase {
		t.Fatalf("Lookup(zh-TW, farewell) after removal = (%q, %q), want (再见, %q)", value, source, impl.SourceBase)
	}
	keys, err := o.Overridden("zh-TW")
	if err != nil {
		t.Fatalf("Overridden after removal failed: %v", err)
	}
	if len(keys) != 0 {
		t.Fatalf("Overridden after removal = %v, want no keys", keys)
	}
	if stats := o.Stats(); stats.Overrides != 0 {
		t.Fatalf("Stats after removal = %+v, want no override keys", stats)
	}
}

func TestRemovingOneRegionLeavesItsLanguageSiblingsAlone(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好", "farewell": "再见"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"greet": "您好"}, 1)
	mustApply(t, o, "zh-HK", "zh", map[string]string{"farewell": "再會"}, 1)

	if value, source := mustLookup(t, o, "zh-HK", "greet"); value != "你好" || source != impl.SourceBase {
		t.Fatalf("Lookup(zh-HK, greet) = (%q, %q), want the base value 你好 from %q", value, source, impl.SourceBase)
	}
	if value, source := mustLookup(t, o, "zh-TW", "farewell"); value != "再见" || source != impl.SourceBase {
		t.Fatalf("Lookup(zh-TW, farewell) = (%q, %q), want the base value 再见 from %q", value, source, impl.SourceBase)
	}

	if err := o.RemoveRegion("zh-TW"); err != nil {
		t.Fatalf("RemoveRegion(zh-TW) failed: %v", err)
	}
	if value, source := mustLookup(t, o, "zh-TW", "greet"); value != "你好" || source != impl.SourceBase {
		t.Fatalf("Lookup(zh-TW, greet) after removal = (%q, %q), want the base value 你好 from %q", value, source, impl.SourceBase)
	}
	if value, source := mustLookup(t, o, "zh-HK", "farewell"); value != "再會" || source != impl.SourceRegion {
		t.Fatalf("Lookup(zh-HK, farewell) after the sibling removal = (%q, %q), want (再會, %q)", value, source, impl.SourceRegion)
	}
	if value, source := mustLookup(t, o, "zh-HK", "greet"); value != "你好" || source != impl.SourceBase {
		t.Fatalf("Lookup(zh-HK, greet) after the sibling removal = (%q, %q), want (你好, %q)", value, source, impl.SourceBase)
	}
	if err := o.RemoveRegion("zh-MO"); !errors.Is(err, impl.ErrRegionInvalid) {
		t.Fatalf("RemoveRegion of an unknown region error = %v, want ErrRegionInvalid", err)
	}
	if err := o.RemoveRegion(""); !errors.Is(err, impl.ErrRegionInvalid) {
		t.Fatalf("RemoveRegion with a malformed region error = %v, want ErrRegionInvalid", err)
	}
}

func TestLookupRejectsUnknownRegionAndMissingKey(t *testing.T) {
	o := newOverlay(t)
	if _, _, err := o.Lookup("zh-TW", "greet"); !errors.Is(err, impl.ErrRegionInvalid) {
		t.Fatalf("Lookup on an unknown region error = %v, want ErrRegionInvalid", err)
	}
	if _, _, err := o.Lookup("zh_TW", "greet"); !errors.Is(err, impl.ErrRegionInvalid) {
		t.Fatalf("Lookup with a malformed region error = %v, want ErrRegionInvalid", err)
	}

	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"farewell": "再會"}, 1)
	value, source, err := o.Lookup("zh-TW", "title")
	if !errors.Is(err, impl.ErrKeyMissing) {
		t.Fatalf("Lookup of a key missing everywhere error = %v, want ErrKeyMissing", err)
	}
	if value != "" || source != "" {
		t.Fatalf("failed Lookup returned (%q, %q), want no value and no source", value, source)
	}
	if value, source := mustLookup(t, o, "zh-TW", "greet"); value != "你好" || source != impl.SourceBase {
		t.Fatalf("Lookup(zh-TW, greet) = (%q, %q), want (你好, %q)", value, source, impl.SourceBase)
	}
	if value, source := mustLookup(t, o, "zh-TW", "farewell"); value != "再會" || source != impl.SourceRegion {
		t.Fatalf("Lookup(zh-TW, farewell) = (%q, %q), want (再會, %q)", value, source, impl.SourceRegion)
	}
}

func TestOverriddenKeysSortedLexicographically(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"zz": "1", "aa": "2", "mm": "3", "greet": "您好"}, 1)

	keys, err := o.Overridden("zh-TW")
	if err != nil {
		t.Fatalf("Overridden failed: %v", err)
	}
	want := []string{"aa", "greet", "mm", "zz"}
	if len(keys) != len(want) {
		t.Fatalf("Overridden returned %d keys (%v), want %d", len(keys), keys, len(want))
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("Overridden = %v, want %v", keys, want)
		}
	}
	if _, err := o.Overridden("zh-XX"); !errors.Is(err, impl.ErrRegionInvalid) {
		t.Fatalf("Overridden of an unknown region error = %v, want ErrRegionInvalid", err)
	}
}

func TestRevisionFloorBlocksLowerPackagesAndKeepsContent(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"greet": "v2"}, 2)

	if err := o.SetRevisionFloor("zh-TW", 5); err != nil {
		t.Fatalf("SetRevisionFloor(5) failed: %v", err)
	}
	if err := o.SetRevisionFloor("zh-TW", 3); err != nil {
		t.Fatalf("SetRevisionFloor(3) failed: %v", err)
	}
	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "v4"}, 4); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("ApplyRegion below the floor error = %v, want ErrRevisionStale", err)
	}
	if value, _ := mustLookup(t, o, "zh-TW", "greet"); value != "v2" {
		t.Fatalf("greet after a floor rejection = %q, want the untouched v2", value)
	}
	if rev, err := o.Revision("zh-TW"); err != nil || rev != 2 {
		t.Fatalf("Revision after a floor rejection = (%d, %v), want (2, nil)", rev, err)
	}

	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "v5"}, 5); err != nil {
		t.Fatalf("ApplyRegion at the floor failed: %v", err)
	}
	if value, _ := mustLookup(t, o, "zh-TW", "greet"); value != "v5" {
		t.Fatalf("greet after a package at the floor = %q, want v5", value)
	}

	if err := o.SetRevisionFloor("zh-TW", 6); err != nil {
		t.Fatalf("SetRevisionFloor(6) failed: %v", err)
	}
	if value, _ := mustLookup(t, o, "zh-TW", "greet"); value != "v5" {
		t.Fatalf("greet after raising the floor = %q, want the package to stay effective at v5", value)
	}
	if err := o.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "v7"}, 7); err != nil {
		t.Fatalf("ApplyRegion above the raised floor failed: %v", err)
	}
	if value, _ := mustLookup(t, o, "zh-TW", "greet"); value != "v7" {
		t.Fatalf("greet after a package above the floor = %q, want v7", value)
	}
	if err := o.SetRevisionFloor("zh-XX", 9); !errors.Is(err, impl.ErrRegionInvalid) {
		t.Fatalf("SetRevisionFloor on an unknown region error = %v, want ErrRegionInvalid", err)
	}
}

func TestSnapshotRestoreKeepsOverridesAndRevisionFloor(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"greet": "你好"})
	mustLoadBase(t, o, "en", map[string]string{"greet": "Hello"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"greet": "您好"}, 2)
	mustApply(t, o, "en-US", "en", map[string]string{"farewell": "Bye"}, 1)
	if err := o.SetRevisionFloor("zh-TW", 4); err != nil {
		t.Fatalf("SetRevisionFloor failed: %v", err)
	}

	state, err := o.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if state.Version == 0 {
		t.Fatal("Snapshot returned an unversioned state")
	}

	mustApply(t, o, "zh-TW", "zh", map[string]string{"greet": "改"}, 4)

	restored := newOverlay(t)
	if err := restored.Restore(state); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if value, source := mustLookup(t, restored, "zh-TW", "greet"); value != "您好" || source != impl.SourceRegion {
		t.Fatalf("Lookup(zh-TW, greet) after restore = (%q, %q), want (您好, %q)", value, source, impl.SourceRegion)
	}
	if value, source := mustLookup(t, restored, "en-US", "farewell"); value != "Bye" || source != impl.SourceRegion {
		t.Fatalf("Lookup(en-US, farewell) after restore = (%q, %q), want (Bye, %q)", value, source, impl.SourceRegion)
	}
	if rev, err := restored.Revision("zh-TW"); err != nil || rev != 2 {
		t.Fatalf("Revision after restore = (%d, %v), want (2, nil)", rev, err)
	}
	if err := restored.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "v3"}, 3); !errors.Is(err, impl.ErrRevisionStale) {
		t.Fatalf("ApplyRegion below the restored floor error = %v, want ErrRevisionStale", err)
	}
	if err := restored.ApplyRegion("zh-TW", "zh", map[string]string{"greet": "v4"}, 4); err != nil {
		t.Fatalf("ApplyRegion at the restored floor failed: %v", err)
	}
	if value, _ := mustLookup(t, restored, "zh-TW", "greet"); value != "v4" {
		t.Fatalf("greet after a package at the restored floor = %q, want v4", value)
	}

	if err := restored.Restore(impl.CatalogState{Version: 99}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a corrupt state error = %v, want ErrInvalidSnapshot", err)
	}
	if value, _ := mustLookup(t, restored, "zh-TW", "greet"); value != "v4" {
		t.Fatalf("greet after a rejected restore = %q, want the untouched v4", value)
	}
}

func TestConcurrentApplyNeverExposesHalfReplacedPackage(t *testing.T) {
	o := newOverlay(t)
	mustLoadBase(t, o, "zh", map[string]string{"left": "base-left", "right": "base-right"})
	mustApply(t, o, "zh-TW", "zh", map[string]string{"left": "gen00-left", "right": "gen00-right"}, 1)

	const readers = 8
	const rounds = 100
	type observation struct {
		left     string
		right    string
		revision int
		err      error
	}
	start := make(chan struct{})
	out := make(chan observation, readers*rounds)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < rounds; j++ {
				state, err := o.Snapshot()
				if err != nil {
					out <- observation{err: err}
					continue
				}
				entries := state.Overrides["zh-TW"]
				if entries == nil {
					out <- observation{err: errors.New("snapshot lost the region package")}
					continue
				}
				out <- observation{
					left:     entries["left"],
					right:    entries["right"],
					revision: state.Revisions["zh-TW"],
				}
			}
		}()
	}
	close(start)
	for gen := 1; gen <= 30; gen++ {
		mustApply(t, o, "zh-TW", "zh", map[string]string{
			"left":  fmt.Sprintf("gen%02d-left", gen),
			"right": fmt.Sprintf("gen%02d-right", gen),
		}, gen+1)
	}
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if obs.err != nil {
			t.Fatalf("concurrent Snapshot failed: %v", obs.err)
		}
		wantLeft := fmt.Sprintf("gen%02d-left", obs.revision-1)
		wantRight := fmt.Sprintf("gen%02d-right", obs.revision-1)
		if obs.left != wantLeft || obs.right != wantRight {
			t.Fatalf("snapshot reported revision %d with a mixed package: left=%q right=%q, want %q/%q",
				obs.revision, obs.left, obs.right, wantLeft, wantRight)
		}
	}
	if seen != readers*rounds {
		t.Fatalf("observed %d snapshots, want %d", seen, readers*rounds)
	}
}
