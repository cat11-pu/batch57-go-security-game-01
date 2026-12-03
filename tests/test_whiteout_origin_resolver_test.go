package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-12"
)

func newResolver(t *testing.T) *impl.WhiteoutOriginResolver {
	t.Helper()
	r := impl.NewWhiteoutOriginResolver()
	if r == nil {
		t.Fatal("NewWhiteoutOriginResolver returned nil")
	}
	return r
}

func mustLayer(t *testing.T, r *impl.WhiteoutOriginResolver, id, parent string) {
	t.Helper()
	if err := r.AddLayer(id, parent); err != nil {
		t.Fatalf("AddLayer(%q, %q) failed: %v", id, parent, err)
	}
}

func mustFile(t *testing.T, r *impl.WhiteoutOriginResolver, layerID, path string) {
	t.Helper()
	if err := r.AddFile(layerID, path); err != nil {
		t.Fatalf("AddFile(%q, %q) failed: %v", layerID, path, err)
	}
}

func mustWhiteout(t *testing.T, r *impl.WhiteoutOriginResolver, layerID, path string) {
	t.Helper()
	if err := r.AddWhiteout(layerID, path); err != nil {
		t.Fatalf("AddWhiteout(%q, %q) failed: %v", layerID, path, err)
	}
}

func mustOpaque(t *testing.T, r *impl.WhiteoutOriginResolver, layerID, dir string) {
	t.Helper()
	if err := r.AddOpaque(layerID, dir); err != nil {
		t.Fatalf("AddOpaque(%q, %q) failed: %v", layerID, dir, err)
	}
}

func mustResolve(t *testing.T, r *impl.WhiteoutOriginResolver, finalLayer string) impl.View {
	t.Helper()
	v, err := r.Resolve(finalLayer)
	if err != nil {
		t.Fatalf("Resolve(%q) failed: %v", finalLayer, err)
	}
	return v
}

func assertLayer(t *testing.T, v impl.View, path string, want int) {
	t.Helper()
	got, ok := v.Layer(path)
	if !ok {
		t.Fatalf("view has no entry for %q", path)
	}
	if got != want {
		t.Fatalf("layer of %q = %d, want %d", path, got, want)
	}
}

func assertNoLayer(t *testing.T, v impl.View, path string) {
	t.Helper()
	if got, ok := v.Layer(path); ok {
		t.Fatalf("view unexpectedly has %q from layer %d", path, got)
	}
}

func TestAddLayerBuildsOrderedChain(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "mid", "base")
	mustLayer(t, r, "top", "mid")

	got := strings.Join(r.ListLayers(), ",")
	if got != "base,mid,top" {
		t.Fatalf("ListLayers = %q, want base,mid,top", got)
	}
	if stats := r.Stats(); stats.Planes != 3 {
		t.Fatalf("Planes = %d, want 3", stats.Planes)
	}

	mustFile(t, r, "base", "app/core/lib.so")
	mustFile(t, r, "top", "app/core/bin.so")
	v := mustResolve(t, r, "top")
	assertLayer(t, v, "app/core/lib.so", 0)
	assertLayer(t, v, "app/core/bin.so", 2)
}

func TestAddLayerRejectsDuplicateSelfAndUnknownParent(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")

	if err := r.AddLayer("base", ""); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("duplicate layer error = %v, want ErrLayerOrder", err)
	}
	if err := r.AddLayer("self", "self"); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("self parent error = %v, want ErrLayerOrder", err)
	}
	if err := r.AddLayer("child", "ghost"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrLayerNotFound", err)
	}
	if got := strings.Join(r.ListLayers(), ","); got != "base" {
		t.Fatalf("ListLayers after rejected layers = %q, want base", got)
	}
	if stats := r.Stats(); stats.Planes != 1 {
		t.Fatalf("Planes after rejected layers = %d, want 1", stats.Planes)
	}
}

func TestAddFileValidatesPathAndLayerWithIdempotentRepeats(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")

	if err := r.AddFile("ghost", "app/core/lib.so"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("AddFile on an unknown layer error = %v, want ErrLayerNotFound", err)
	}
	badPaths := []string{
		"",
		"/app/core/lib.so",
		"app/core/",
		"app//core/lib.so",
		"./app/core/lib.so",
		"app/../core/lib.so",
		"app/./core/lib.so",
	}
	for _, p := range badPaths {
		if err := r.AddFile("base", p); !errors.Is(err, impl.ErrPathNotFound) {
			t.Fatalf("AddFile with path %q error = %v, want ErrPathNotFound", p, err)
		}
	}

	mustFile(t, r, "base", "app/core/lib.so")
	if err := r.AddFile("base", "app/core/lib.so"); err != nil {
		t.Fatalf("repeated AddFile failed: %v", err)
	}
	stats := r.Stats()
	if stats.Files != 1 {
		t.Fatalf("Files after repeated AddFile = %d, want 1", stats.Files)
	}
	if stats.Planes != 1 {
		t.Fatalf("Planes = %d, want 1", stats.Planes)
	}
}

func TestWhiteoutOnSameLayerPathRejected(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustFile(t, r, "base", "app/core/lib.so")

	if err := r.AddWhiteout("base", "app/core/lib.so"); !errors.Is(err, impl.ErrWhiteoutScope) {
		t.Fatalf("same-layer whiteout error = %v, want ErrWhiteoutScope", err)
	}
	if err := r.AddWhiteout("ghost", "app/core/lib.so"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("whiteout on an unknown layer error = %v, want ErrLayerNotFound", err)
	}
	if err := r.AddWhiteout("base", "app//core/lib.so"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("whiteout with a malformed path error = %v, want ErrPathNotFound", err)
	}
	if stats := r.Stats(); stats.Whiteouts != 0 {
		t.Fatalf("Whiteouts after rejected whiteouts = %d, want 0", stats.Whiteouts)
	}
}

func TestWhiteoutHidesSingleLowerFile(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "top", "base")
	mustFile(t, r, "base", "app/core/old.so")
	mustFile(t, r, "base", "app/core/keep.so")
	mustWhiteout(t, r, "top", "app/core/old.so")

	v := mustResolve(t, r, "top")
	assertNoLayer(t, v, "app/core/old.so")
	assertLayer(t, v, "app/core/keep.so", 0)
	if r.Visible("app/core/old.so") {
		t.Fatal("Visible reports the whited-out file")
	}
	if !r.Visible("app/core/keep.so") {
		t.Fatal("Visible lost the sibling file")
	}
	if stats := r.Stats(); stats.Hidden != 1 {
		t.Fatalf("Hidden = %d, want 1", stats.Hidden)
	}
}

func TestWhiteoutLeavesHigherLayerFileVisible(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "mid", "base")
	mustLayer(t, r, "top", "mid")
	mustFile(t, r, "base", "app/core/lib.so")
	mustWhiteout(t, r, "mid", "app/core/lib.so")
	mustFile(t, r, "mid", "app/core/extra.so")
	mustFile(t, r, "top", "app/core/lib.so")

	midView := mustResolve(t, r, "mid")
	assertNoLayer(t, midView, "app/core/lib.so")
	assertLayer(t, midView, "app/core/extra.so", 1)

	topView := mustResolve(t, r, "top")
	assertLayer(t, topView, "app/core/lib.so", 2)
	assertLayer(t, topView, "app/core/extra.so", 1)
	if stats := r.Stats(); stats.Hidden != 0 {
		t.Fatalf("Hidden with a higher copy = %d, want 0", stats.Hidden)
	}
}

func TestOpaqueHidesDirectLowerEntries(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "top", "base")
	mustFile(t, r, "base", "app/core/a.so")
	mustFile(t, r, "base", "app/core/b.so")
	mustFile(t, r, "base", "app/corex/c.so")
	mustOpaque(t, r, "top", "app/core")
	mustFile(t, r, "top", "app/core/c.so")

	v := mustResolve(t, r, "top")
	assertNoLayer(t, v, "app/core/a.so")
	assertNoLayer(t, v, "app/core/b.so")
	assertLayer(t, v, "app/core/c.so", 1)
	assertLayer(t, v, "app/corex/c.so", 0)
	if stats := r.Stats(); stats.Hidden != 2 || stats.Opaques != 1 {
		t.Fatalf("Stats = %+v, want Hidden 2 and Opaques 1", stats)
	}
}

func TestOpaqueOnFilePathRejected(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustFile(t, r, "base", "app/core/a.so")

	if err := r.AddOpaque("base", "app/core/a.so"); !errors.Is(err, impl.ErrOpaqueScope) {
		t.Fatalf("opaque on a file path error = %v, want ErrOpaqueScope", err)
	}
	if err := r.AddOpaque("ghost", "app/core"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("opaque on an unknown layer error = %v, want ErrLayerNotFound", err)
	}
	if err := r.AddOpaque("base", "app//core"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("opaque with a malformed path error = %v, want ErrPathNotFound", err)
	}
	mustOpaque(t, r, "base", "app/core")
	if stats := r.Stats(); stats.Opaques != 1 {
		t.Fatalf("Opaques after repeated marker = %d, want 1", stats.Opaques)
	}
}

func TestNearestUpperFileWins(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "mid", "base")
	mustLayer(t, r, "top", "mid")
	mustFile(t, r, "base", "app/core/lib.so")
	mustFile(t, r, "mid", "app/core/lib.so")

	assertLayer(t, mustResolve(t, r, "mid"), "app/core/lib.so", 1)
	assertLayer(t, mustResolve(t, r, "top"), "app/core/lib.so", 1)

	mustFile(t, r, "top", "app/core/lib.so")
	assertLayer(t, mustResolve(t, r, "top"), "app/core/lib.so", 2)
}

func TestResolveRejectsUnknownLayerAndIsIdempotent(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "top", "base")
	mustFile(t, r, "base", "app/core/lib.so")
	mustFile(t, r, "top", "app/data/state.bin")

	if _, err := r.Resolve("ghost"); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("Resolve on an unknown layer error = %v, want ErrLayerOrder", err)
	}

	first := mustResolve(t, r, "top")
	second := mustResolve(t, r, "top")
	if first.Len() != second.Len() {
		t.Fatalf("repeated Resolve lengths = %d and %d", first.Len(), second.Len())
	}
	for _, p := range first.Paths() {
		fl, ok := first.Layer(p)
		sl, ok2 := second.Layer(p)
		if !ok || !ok2 || fl != sl {
			t.Fatalf("path %q resolved differently: %d/%v and %d/%v", p, fl, ok, sl, ok2)
		}
	}
	if stats := r.Stats(); stats.Resolves != 2 {
		t.Fatalf("Resolves = %d, want 2", stats.Resolves)
	}
}

func TestPackageStateAndPackages(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "top", "base")
	mustFile(t, r, "base", "app/core/a.so")
	mustFile(t, r, "base", "app/core/b.so")
	mustFile(t, r, "base", "app/extra/c.so")
	mustFile(t, r, "base", "app/gone/x.so")
	mustFile(t, r, "base", "app/gone/y.so")
	mustWhiteout(t, r, "top", "app/core/a.so")
	mustWhiteout(t, r, "top", "app/gone/x.so")
	mustWhiteout(t, r, "top", "app/gone/y.so")

	mustResolve(t, r, "top")

	if status, err := r.PackageState("app/core"); status != impl.PackagePartial || !errors.Is(err, impl.ErrPackagePartial) {
		t.Fatalf("PackageState(app/core) = %q/%v, want Partial/ErrPackagePartial", status, err)
	}
	if status, err := r.PackageState("app/extra"); status != impl.PackageComplete || err != nil {
		t.Fatalf("PackageState(app/extra) = %q/%v, want Complete/nil", status, err)
	}
	if status, err := r.PackageState("app/gone"); status != impl.PackageAbsent || err != nil {
		t.Fatalf("PackageState(app/gone) = %q/%v, want Absent/nil", status, err)
	}

	got := strings.Join(r.Packages(), ",")
	if got != "app/core,app/extra,app/gone" {
		t.Fatalf("Packages = %q, want app/core,app/extra,app/gone", got)
	}
	if stats := r.Stats(); stats.PartialPackages != 1 {
		t.Fatalf("PartialPackages = %d, want 1", stats.PartialPackages)
	}
}

func TestValidateReportsScopeViolationsWithoutMutation(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "mid", "base")
	mustFile(t, r, "base", "app/core/a.so")
	mustFile(t, r, "base", "app/data/x.bin")
	mustFile(t, r, "mid", "app/core/a.so")

	if err := r.Validate(); err != nil {
		t.Fatalf("Validate on a consistent graph failed: %v", err)
	}
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	whiteoutSnap := snap
	whiteoutSnap.Whiteouts = append(append([]impl.WhiteoutRecord{}, snap.Whiteouts...),
		impl.WhiteoutRecord{LayerID: "base", Path: "app/core/a.so"})
	wr := newResolver(t)
	if err := wr.Restore(whiteoutSnap); err != nil {
		t.Fatalf("Restore of the tampered whiteout snapshot failed: %v", err)
	}
	before := wr.Stats()
	if err := wr.Validate(); !errors.Is(err, impl.ErrWhiteoutScope) {
		t.Fatalf("Validate with a same-layer whiteout error = %v, want ErrWhiteoutScope", err)
	}
	if after := wr.Stats(); after != before {
		t.Fatalf("Validate changed stats from %+v to %+v", before, after)
	}
	if got := strings.Join(wr.ListLayers(), ","); got != "base,mid" {
		t.Fatalf("ListLayers after Validate = %q, want base,mid", got)
	}

	opaqueSnap := snap
	opaqueSnap.Opaques = append(append([]impl.OpaqueRecord{}, snap.Opaques...),
		impl.OpaqueRecord{LayerID: "base", Dir: "app/data/x.bin"})
	or := newResolver(t)
	if err := or.Restore(opaqueSnap); err != nil {
		t.Fatalf("Restore of the tampered opaque snapshot failed: %v", err)
	}
	if err := or.Validate(); !errors.Is(err, impl.ErrOpaqueScope) {
		t.Fatalf("Validate with an opaque file path error = %v, want ErrOpaqueScope", err)
	}
}

func TestSnapshotRestoreRoundTripAndInvalidSnapshot(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "mid", "base")
	mustLayer(t, r, "top", "mid")
	mustFile(t, r, "base", "app/core/a.so")
	mustFile(t, r, "base", "app/data/x.bin")
	mustFile(t, r, "mid", "app/core/b.so")
	mustWhiteout(t, r, "top", "app/data/x.bin")
	mustFile(t, r, "top", "app/core/a.so")
	mustResolve(t, r, "top")

	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	before := r.Stats()
	if before.Resolves != 1 || before.Hidden != 1 {
		t.Fatalf("Stats before snapshot = %+v, want one resolve and one hidden path", before)
	}

	restored := newResolver(t)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := strings.Join(restored.ListLayers(), ","); got != "base,mid,top" {
		t.Fatalf("restored ListLayers = %q, want base,mid,top", got)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored Stats = %+v, want %+v", after, before)
	}
	if !restored.Visible("app/core/a.so") || !restored.Visible("app/core/b.so") {
		t.Fatal("restored view lost visible package files")
	}
	if restored.Visible("app/data/x.bin") {
		t.Fatal("restored view reports the whited-out file")
	}
	if status, err := restored.PackageState("app/core"); status != impl.PackageComplete || err != nil {
		t.Fatalf("restored PackageState(app/core) = %q/%v, want Complete/nil", status, err)
	}
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if again := restored.Stats(); again != before {
		t.Fatalf("Stats after repeated Restore = %+v, want %+v", again, before)
	}

	badLayer := snap
	badLayer.Files = append([]impl.FileRecord{{LayerID: "ghost", Path: "app/core/z.so"}}, snap.Files...)
	if err := restored.Restore(badLayer); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot with an unknown layer error = %v, want ErrInvalidSnapshot", err)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("Stats after rejected Restore = %+v, want %+v", after, before)
	}
	if got := strings.Join(restored.ListLayers(), ","); got != "base,mid,top" {
		t.Fatalf("ListLayers after rejected Restore = %q, want base,mid,top", got)
	}

	badPath := snap
	badPath.Whiteouts = append(append([]impl.WhiteoutRecord{}, snap.Whiteouts...),
		impl.WhiteoutRecord{LayerID: "top", Path: "../escape"})
	if err := restored.Restore(badPath); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot with a malformed path error = %v, want ErrInvalidSnapshot", err)
	}
}

func TestStatsCountsEntriesHiddenAndDangling(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "mid", "base")
	mustFile(t, r, "base", "app/core/a.so")
	mustFile(t, r, "base", "app/core/b.so")
	mustFile(t, r, "base", "app/data/x.bin")
	mustFile(t, r, "base", "app/data/y.bin")
	mustFile(t, r, "base", "app/svc/m.cfg")
	mustFile(t, r, "base", "app/svc/n.cfg")
	mustFile(t, r, "mid", "app/core/a.so")
	mustWhiteout(t, r, "mid", "app/data/x.bin")
	mustWhiteout(t, r, "mid", "app/svc/m.cfg")
	mustWhiteout(t, r, "mid", "app/missing/z.bin")
	mustOpaque(t, r, "mid", "app/data")

	mustResolve(t, r, "mid")

	if !r.Visible("app/core/a.so") || !r.Visible("app/core/b.so") || !r.Visible("app/svc/n.cfg") {
		t.Fatal("Visible lost files that should survive the whiteouts")
	}
	if r.Visible("app/svc/m.cfg") || r.Visible("app/data/x.bin") || r.Visible("app/data/y.bin") {
		t.Fatal("Visible reports files that should be hidden")
	}
	stats := r.Stats()
	if stats.Planes != 2 {
		t.Fatalf("Planes = %d, want 2", stats.Planes)
	}
	if stats.Files != 7 {
		t.Fatalf("Files = %d, want 7", stats.Files)
	}
	if stats.Whiteouts != 3 {
		t.Fatalf("Whiteouts = %d, want 3", stats.Whiteouts)
	}
	if stats.Opaques != 1 {
		t.Fatalf("Opaques = %d, want 1", stats.Opaques)
	}
	if stats.Hidden != 3 {
		t.Fatalf("Hidden = %d, want 3", stats.Hidden)
	}
	if stats.Dangling != 1 {
		t.Fatalf("Dangling = %d, want 1", stats.Dangling)
	}
	if stats.Resolves != 1 {
		t.Fatalf("Resolves = %d, want 1", stats.Resolves)
	}
	if stats.PartialPackages != 1 {
		t.Fatalf("PartialPackages = %d, want 1", stats.PartialPackages)
	}
}

func TestConcurrentResolveAndVisibleStayConsistent(t *testing.T) {
	r := newResolver(t)
	mustLayer(t, r, "base", "")
	mustLayer(t, r, "mid", "base")
	mustLayer(t, r, "top", "mid")
	mustFile(t, r, "base", "app/core/a.so")
	mustFile(t, r, "base", "app/core/b.so")
	mustFile(t, r, "base", "app/data/x.bin")
	mustWhiteout(t, r, "mid", "app/data/x.bin")
	mustFile(t, r, "mid", "app/core/a.so")
	mustFile(t, r, "top", "app/core/c.so")

	const workers = 8
	const loops = 50
	start := make(chan struct{})
	errs := make(chan error, workers+1)
	var wg sync.WaitGroup

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				v, err := r.Resolve("top")
				if err != nil {
					errs <- err
					return
				}
				if v.Len() != 3 && v.Len() != 4 {
					errs <- errors.New("resolved view has an unexpected number of paths")
					return
				}
				if _, ok := v.Layer("app/core/a.so"); !ok {
					errs <- errors.New("resolved view lost app/core/a.so")
					return
				}
				if !r.Visible("app/core/b.so") {
					errs <- errors.New("Visible lost app/core/b.so")
					return
				}
				if r.Packages() == nil {
					errs <- errors.New("Packages returned nil during concurrent reads")
					return
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		if err := r.AddFile("top", "app/core/d.so"); err != nil {
			errs <- err
		}
	}()

	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent access failed: %v", err)
	}

	finalView := mustResolve(t, r, "top")
	if finalView.Len() != 4 {
		t.Fatalf("final view length = %d, want 4", finalView.Len())
	}
	if !r.Visible("app/core/d.so") {
		t.Fatal("final view lost the concurrently added file")
	}
	if stats := r.Stats(); stats.Resolves != workers*loops+1 {
		t.Fatalf("Resolves = %d, want %d", stats.Resolves, workers*loops+1)
	}
}
