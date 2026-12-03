package task

import (
	"errors"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-11"
)

func newOrigin(t *testing.T, maxLayers int) *impl.ImageLayerOrigin {
	t.Helper()
	o := impl.NewImageLayerOrigin(maxLayers)
	if o == nil {
		t.Fatal("NewImageLayerOrigin returned nil")
	}
	return o
}

func addLayer(t *testing.T, o *impl.ImageLayerOrigin, id, parent string, files ...impl.FileEntry) {
	t.Helper()
	if err := o.AddLayer(id, parent, files); err != nil {
		t.Fatalf("AddLayer(%q, %q) failed: %v", id, parent, err)
	}
}

func addPkg(t *testing.T, o *impl.ImageLayerOrigin, layerID, name, version string, paths ...string) {
	t.Helper()
	if err := o.AddPackage(layerID, name, version, paths); err != nil {
		t.Fatalf("AddPackage(%q, %q, %q, %v) failed: %v", layerID, name, version, paths, err)
	}
}

func TestAddLayerBuildsChainInOrder(t *testing.T) {
	o := newOrigin(t, 5)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/etc/os-release", State: impl.FileAdded})
	addLayer(t, o, "middle", "base", impl.FileEntry{Path: "/opt/runtime/libc.so", State: impl.FileAdded})
	addLayer(t, o, "app", "middle", impl.FileEntry{Path: "/srv/app/main", State: impl.FileAdded})

	views := o.ListLayers()
	if len(views) != 3 {
		t.Fatalf("ListLayers returned %d layers, want 3", len(views))
	}
	wantIDs := []string{"base", "middle", "app"}
	for i, view := range views {
		if view.ID != wantIDs[i] {
			t.Fatalf("layer %d id = %q, want %q", i, view.ID, wantIDs[i])
		}
		if view.Order != i {
			t.Fatalf("layer %q order = %d, want %d", view.ID, view.Order, i)
		}
		if view.Files != 1 {
			t.Fatalf("layer %q files = %d, want 1", view.ID, view.Files)
		}
	}
	if views[0].Parent != "" || views[0].Role != impl.RoleBase {
		t.Fatalf("base view = %+v, want no parent and role %q", views[0], impl.RoleBase)
	}
	if views[1].Parent != "base" || views[1].Role != impl.RoleIntermediate {
		t.Fatalf("middle view = %+v, want parent base and role %q", views[1], impl.RoleIntermediate)
	}
	if views[2].Parent != "middle" || views[2].Role != impl.RoleBusiness {
		t.Fatalf("app view = %+v, want parent middle and role %q", views[2], impl.RoleBusiness)
	}

	chain, err := o.Chain("app")
	if err != nil {
		t.Fatalf("Chain(app) failed: %v", err)
	}
	if !reflect.DeepEqual(chain, wantIDs) {
		t.Fatalf("Chain(app) = %v, want %v", chain, wantIDs)
	}
	chain, err = o.Chain("middle")
	if err != nil {
		t.Fatalf("Chain(middle) failed: %v", err)
	}
	if !reflect.DeepEqual(chain, []string{"base", "middle"}) {
		t.Fatalf("Chain(middle) = %v, want [base middle]", chain)
	}
	if _, err := o.Chain("ghost"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("Chain(ghost) error = %v, want ErrLayerNotFound", err)
	}
}

func TestAddLayerRejectsBadOrderAndDuplicate(t *testing.T) {
	o := newOrigin(t, 5)
	if err := o.AddLayer("child", "ghost", nil); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("AddLayer with an unknown parent error = %v, want ErrLayerNotFound", err)
	}
	if stats := o.Stats(); stats.Layers != 0 {
		t.Fatalf("Stats after a rejected layer = %+v, want no layers", stats)
	}

	addLayer(t, o, "base", "")
	if err := o.AddLayer("base", "base", nil); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("duplicate layer id error = %v, want ErrLayerOrder", err)
	}
	if err := o.AddLayer("", "base", nil); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("blank layer id error = %v, want ErrLayerOrder", err)
	}
	if err := o.AddLayer("second", "", nil); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("second root layer error = %v, want ErrLayerOrder", err)
	}
	addLayer(t, o, "second", "base")
	if err := o.AddLayer("third", "base", nil); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("layer branching off a non-tip parent error = %v, want ErrLayerOrder", err)
	}
	if stats := o.Stats(); stats.Layers != 2 {
		t.Fatalf("Stats after rejected registrations = %+v, want two layers", stats)
	}
	chain, err := o.Chain("second")
	if err != nil {
		t.Fatalf("Chain(second) failed: %v", err)
	}
	if !reflect.DeepEqual(chain, []string{"base", "second"}) {
		t.Fatalf("Chain(second) = %v, want [base second]", chain)
	}
}

func TestLayerCapStopsRegistration(t *testing.T) {
	o := newOrigin(t, 2)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/etc/os-release", State: impl.FileAdded})
	addLayer(t, o, "middle", "base", impl.FileEntry{Path: "/opt/runtime/libssl.so", State: impl.FileAdded})
	addPkg(t, o, "middle", "libssl", "1.0", "/opt/runtime/libssl.so")

	if err := o.AddLayer("app", "middle", nil); !errors.Is(err, impl.ErrTooManyLayers) {
		t.Fatalf("AddLayer past the cap error = %v, want ErrTooManyLayers", err)
	}
	if stats := o.Stats(); stats.Layers != 2 {
		t.Fatalf("Stats after the rejected layer = %+v, want two layers", stats)
	}
	if views := o.ListLayers(); len(views) != 2 {
		t.Fatalf("ListLayers after the rejected layer = %d, want 2", len(views))
	}
	report, err := o.Origin("libssl")
	if err != nil {
		t.Fatalf("Origin after the rejected layer failed: %v", err)
	}
	if report.LayerID != "middle" || report.Version != "1.0" {
		t.Fatalf("Origin after the rejected layer = %+v, want the middle layer at 1.0", report)
	}

	blocked := newOrigin(t, 0)
	if err := blocked.AddLayer("base", "", nil); !errors.Is(err, impl.ErrTooManyLayers) {
		t.Fatalf("AddLayer with a zero cap error = %v, want ErrTooManyLayers", err)
	}
	if stats := blocked.Stats(); stats.Layers != 0 {
		t.Fatalf("Stats with a zero cap = %+v, want no layers", stats)
	}
}

func TestConflictingFileStatesRejectedAtomically(t *testing.T) {
	o := newOrigin(t, 4)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/usr/lib/libfoo.so", State: impl.FileAdded})

	conflict := []impl.FileEntry{
		{Path: "/usr/lib/libfoo.so", State: impl.FileAdded},
		{Path: "/usr/lib/libfoo.so", State: impl.FileWhitedOut},
	}
	if err := o.AddLayer("app", "base", conflict); !errors.Is(err, impl.ErrPathConflict) {
		t.Fatalf("conflicting path states error = %v, want ErrPathConflict", err)
	}
	if stats := o.Stats(); stats.Layers != 1 {
		t.Fatalf("Stats after the conflicting layer = %+v, want only the base layer", stats)
	}
	if _, err := o.Chain("app"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("Chain(app) after the conflicting layer error = %v, want ErrLayerNotFound", err)
	}

	repeated := []impl.FileEntry{
		{Path: "/srv/app/main", State: impl.FileAdded},
		{Path: "/srv/app/main", State: impl.FileAdded},
	}
	addLayer(t, o, "app", "base", repeated...)
	paths, err := o.ListPathsFor("app")
	if err != nil {
		t.Fatalf("ListPathsFor(app) failed: %v", err)
	}
	if !reflect.DeepEqual(paths, []string{"/srv/app/main"}) {
		t.Fatalf("ListPathsFor(app) = %v, want one deduplicated path", paths)
	}
}

func TestListPathsForLayerKeepsHistory(t *testing.T) {
	o := newOrigin(t, 4)
	addLayer(t, o, "base", "",
		impl.FileEntry{Path: "/usr/lib/libfoo.so", State: impl.FileAdded},
		impl.FileEntry{Path: "/usr/share/doc/libfoo/README", State: impl.FileAdded},
		impl.FileEntry{Path: "/opt/libfoo/config", State: impl.FileAdded},
	)
	addLayer(t, o, "app", "base",
		impl.FileEntry{Path: "/usr/share/doc/libfoo/README", State: impl.FileOverwritten},
		impl.FileEntry{Path: "/opt/libfoo/config", State: impl.FileWhitedOut},
	)

	basePaths, err := o.ListPathsFor("base")
	if err != nil {
		t.Fatalf("ListPathsFor(base) failed: %v", err)
	}
	wantBase := []string{"/opt/libfoo/config", "/usr/lib/libfoo.so", "/usr/share/doc/libfoo/README"}
	if !reflect.DeepEqual(basePaths, wantBase) {
		t.Fatalf("ListPathsFor(base) = %v, want %v", basePaths, wantBase)
	}
	appPaths, err := o.ListPathsFor("app")
	if err != nil {
		t.Fatalf("ListPathsFor(app) failed: %v", err)
	}
	wantApp := []string{"/opt/libfoo/config", "/usr/share/doc/libfoo/README"}
	if !reflect.DeepEqual(appPaths, wantApp) {
		t.Fatalf("ListPathsFor(app) = %v, want %v", appPaths, wantApp)
	}
	if _, err := o.ListPathsFor("ghost"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("ListPathsFor(ghost) error = %v, want ErrLayerNotFound", err)
	}
}

func TestOriginNamesEvidenceLayerForSingleLayer(t *testing.T) {
	o := newOrigin(t, 5)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/etc/os-release", State: impl.FileAdded})
	addLayer(t, o, "app", "base", impl.FileEntry{Path: "/usr/lib/libssl.so", State: impl.FileAdded})
	addPkg(t, o, "app", "libssl", "3.0", "/usr/lib/libssl.so")

	report, err := o.Origin("libssl")
	if err != nil {
		t.Fatalf("Origin(libssl) failed: %v", err)
	}
	if report.Package != "libssl" || report.Version != "3.0" {
		t.Fatalf("Origin report = %+v, want libssl at 3.0", report)
	}
	if report.LayerID != "app" || report.LayerRole != impl.RoleBusiness {
		t.Fatalf("Origin evidence = %q/%q, want app/%q", report.LayerID, report.LayerRole, impl.RoleBusiness)
	}
	if report.Reason == "" {
		t.Fatal("Origin report carries no reason for the verdict")
	}
	wantEvidence := []impl.PathEvidence{{Path: "/usr/lib/libssl.so", LayerID: "app", State: impl.FileAdded}}
	if !reflect.DeepEqual(report.Evidence, wantEvidence) {
		t.Fatalf("Origin evidence paths = %+v, want %+v", report.Evidence, wantEvidence)
	}
}

func TestOriginUnknownPackageNotFound(t *testing.T) {
	o := newOrigin(t, 3)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/etc/os-release", State: impl.FileAdded})
	if _, err := o.Origin("libghost"); !errors.Is(err, impl.ErrPackageNotFound) {
		t.Fatalf("Origin of an unknown package error = %v, want ErrPackageNotFound", err)
	}
	if _, err := o.Origin(""); !errors.Is(err, impl.ErrPackageNotFound) {
		t.Fatalf("Origin of a blank package error = %v, want ErrPackageNotFound", err)
	}
}

func TestWhiteoutHidesPackageButKeepsHistory(t *testing.T) {
	o := newOrigin(t, 5)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/opt/libfoo/libfoo.so", State: impl.FileAdded})
	addLayer(t, o, "app", "base", impl.FileEntry{Path: "/opt/libfoo/libfoo.so", State: impl.FileWhitedOut})
	addPkg(t, o, "base", "libfoo", "1.0", "/opt/libfoo/libfoo.so")

	if _, err := o.Origin("libfoo"); !errors.Is(err, impl.ErrPackageNotFound) {
		t.Fatalf("Origin of a whited-out package error = %v, want ErrPackageNotFound", err)
	}

	paths, err := o.ListPathsFor("base")
	if err != nil {
		t.Fatalf("ListPathsFor(base) failed: %v", err)
	}
	if !reflect.DeepEqual(paths, []string{"/opt/libfoo/libfoo.so"}) {
		t.Fatalf("ListPathsFor(base) = %v, want the historical path to remain", paths)
	}

	var found bool
	for _, view := range o.Packages() {
		if view.Name != "libfoo" {
			continue
		}
		found = true
		if view.Visible {
			t.Fatalf("package view = %+v, want the whited-out package to be invisible", view)
		}
		if view.Version != "1.0" || view.VersionLayer != "base" {
			t.Fatalf("package view = %+v, want version 1.0 recorded by base", view)
		}
	}
	if !found {
		t.Fatal("Packages() does not report libfoo after its path was whited out")
	}
	if stats := o.Stats(); stats.Packages != 1 || stats.Layers != 2 {
		t.Fatalf("Stats = %+v, want two layers and one package", stats)
	}
}

func TestOverwriteMovesOriginToUpperLayer(t *testing.T) {
	o := newOrigin(t, 6)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/etc/os-release", State: impl.FileAdded})
	addLayer(t, o, "middle", "base", impl.FileEntry{Path: "/usr/lib/libbar.so", State: impl.FileAdded})
	addLayer(t, o, "app", "middle", impl.FileEntry{Path: "/usr/lib/libbar.so", State: impl.FileOverwritten})
	addPkg(t, o, "middle", "libbar", "1.4", "/usr/lib/libbar.so")
	addPkg(t, o, "app", "libbar", "2.0", "/usr/lib/libbar.so")

	report, err := o.Origin("libbar")
	if err != nil {
		t.Fatalf("Origin(libbar) failed: %v", err)
	}
	if report.LayerID != "app" || report.Version != "2.0" {
		t.Fatalf("Origin report = %+v, want the app layer at version 2.0", report)
	}
	if report.LayerRole != impl.RoleBusiness {
		t.Fatalf("Origin role = %q, want %q", report.LayerRole, impl.RoleBusiness)
	}
	wantEvidence := []impl.PathEvidence{{Path: "/usr/lib/libbar.so", LayerID: "app", State: impl.FileOverwritten}}
	if !reflect.DeepEqual(report.Evidence, wantEvidence) {
		t.Fatalf("Origin evidence = %+v, want the overwriting app layer", report.Evidence)
	}
}

func TestPackageVersionComesFromFinalLayer(t *testing.T) {
	o := newOrigin(t, 6)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/usr/lib/libbaz.so", State: impl.FileAdded})
	addLayer(t, o, "middle", "base", impl.FileEntry{Path: "/usr/lib/libbaz.so", State: impl.FileOverwritten})
	addLayer(t, o, "app", "middle", impl.FileEntry{Path: "/usr/metrics/libbaz.dat", State: impl.FileAdded})
	addPkg(t, o, "base", "libbaz", "1.0", "/usr/lib/libbaz.so")
	addPkg(t, o, "middle", "libbaz", "1.5", "/usr/lib/libbaz.so")
	addPkg(t, o, "app", "libbaz", "2.0", "/usr/metrics/libbaz.dat")

	report, err := o.Origin("libbaz")
	if err != nil {
		t.Fatalf("Origin(libbaz) failed: %v", err)
	}
	if report.Version != "2.0" {
		t.Fatalf("Origin version = %q, want the final layer version 2.0", report.Version)
	}
	if len(report.Evidence) != 2 {
		t.Fatalf("Origin evidence holds %d paths, want both package paths", len(report.Evidence))
	}
	var visible bool
	for _, view := range o.Packages() {
		if view.Name == "libbaz" {
			visible = true
			if view.Version != "2.0" || view.VersionLayer != "app" {
				t.Fatalf("package view = %+v, want version 2.0 from app", view)
			}
		}
	}
	if !visible {
		t.Fatal("Packages() does not report libbaz")
	}
}

func TestCutHistoryReturnsHistoryIncomplete(t *testing.T) {
	o := newOrigin(t, 6)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/usr/lib/libold.so", State: impl.FileAdded})
	addLayer(t, o, "middle", "base", impl.FileEntry{Path: "/opt/runtime/libnew.so", State: impl.FileAdded})
	addLayer(t, o, "app", "middle", impl.FileEntry{Path: "/srv/app/main", State: impl.FileAdded})
	addPkg(t, o, "base", "libold", "0.9", "/usr/lib/libold.so")

	if err := o.SetBase("middle"); err != nil {
		t.Fatalf("SetBase(middle) failed: %v", err)
	}
	if _, err := o.Origin("libold"); !errors.Is(err, impl.ErrHistoryIncomplete) {
		t.Fatalf("Origin across a cut base error = %v, want ErrHistoryIncomplete", err)
	}
	if _, err := o.Chain("base"); !errors.Is(err, impl.ErrHistoryIncomplete) {
		t.Fatalf("Chain(base) under a cut base error = %v, want ErrHistoryIncomplete", err)
	}
	chain, err := o.Chain("app")
	if err != nil {
		t.Fatalf("Chain(app) under a cut base failed: %v", err)
	}
	if !reflect.DeepEqual(chain, []string{"middle", "app"}) {
		t.Fatalf("Chain(app) under a cut base = %v, want [middle app]", chain)
	}
	if err := o.SetBase("ghost"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("SetBase(ghost) error = %v, want ErrLayerNotFound", err)
	}
	if _, err := o.Origin("libold"); !errors.Is(err, impl.ErrHistoryIncomplete) {
		t.Fatalf("Origin after the rejected SetBase error = %v, want ErrHistoryIncomplete", err)
	}
}

func TestValidateReportsCleanAndCutChain(t *testing.T) {
	clean := newOrigin(t, 6)
	addLayer(t, clean, "base", "", impl.FileEntry{Path: "/usr/lib/libfoo.so", State: impl.FileAdded})
	addLayer(t, clean, "middle", "base", impl.FileEntry{Path: "/usr/lib/libfoo.so", State: impl.FileOverwritten})
	addLayer(t, clean, "app", "middle", impl.FileEntry{Path: "/srv/app/main", State: impl.FileAdded})
	addPkg(t, clean, "middle", "libfoo", "2.0", "/usr/lib/libfoo.so")
	if err := clean.Validate(); err != nil {
		t.Fatalf("Validate on a clean chain failed: %v", err)
	}

	orphan := newOrigin(t, 4)
	addLayer(t, orphan, "base", "")
	addLayer(t, orphan, "app", "base", impl.FileEntry{Path: "/usr/lib/libbar.so", State: impl.FileOverwritten})
	if err := orphan.Validate(); !errors.Is(err, impl.ErrHistoryIncomplete) {
		t.Fatalf("Validate on an overwritten path without history error = %v, want ErrHistoryIncomplete", err)
	}

	cut := newOrigin(t, 6)
	addLayer(t, cut, "base", "")
	addLayer(t, cut, "middle", "base")
	addLayer(t, cut, "app", "middle")
	if err := cut.Validate(); err != nil {
		t.Fatalf("Validate before cutting the base failed: %v", err)
	}
	if err := cut.SetBase("middle"); err != nil {
		t.Fatalf("SetBase(middle) failed: %v", err)
	}
	if err := cut.Validate(); err != nil {
		t.Fatalf("Validate after moving the base inside the chain failed: %v", err)
	}
	if _, err := cut.Chain("app"); err != nil {
		t.Fatalf("Chain(app) after moving the base failed: %v", err)
	}
}

func TestAuditRecordIsIdempotent(t *testing.T) {
	o := newOrigin(t, 6)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/usr/lib/libssl.so", State: impl.FileAdded})
	addLayer(t, o, "app", "base", impl.FileEntry{Path: "/srv/app/main", State: impl.FileAdded})
	addPkg(t, o, "base", "libssl", "1.0", "/usr/lib/libssl.so")

	first, err := o.Origin("libssl")
	if err != nil {
		t.Fatalf("Origin(libssl) failed: %v", err)
	}
	second, err := o.Origin("libssl")
	if err != nil {
		t.Fatalf("repeated Origin(libssl) failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated Origin reports %+v and %+v, want identical records", first, second)
	}
	if stats := o.Stats(); stats.AuditRecords != 1 {
		t.Fatalf("Stats after two identical Origin calls = %+v, want one audit record", stats)
	}

	addLayer(t, o, "app2", "app", impl.FileEntry{Path: "/usr/lib/libssl.so", State: impl.FileOverwritten})
	addPkg(t, o, "app2", "libssl", "2.0", "/usr/lib/libssl.so")
	third, err := o.Origin("libssl")
	if err != nil {
		t.Fatalf("Origin(libssl) after the new layer failed: %v", err)
	}
	if third.LayerID != "app2" || third.Version != "2.0" {
		t.Fatalf("Origin after the overwrite = %+v, want the app2 layer at 2.0", third)
	}
	if stats := o.Stats(); stats.AuditRecords != 2 {
		t.Fatalf("Stats after the changed verdict = %+v, want a second audit record", stats)
	}
	fourth, err := o.Origin("libssl")
	if err != nil {
		t.Fatalf("final repeated Origin(libssl) failed: %v", err)
	}
	if !reflect.DeepEqual(third, fourth) {
		t.Fatalf("repeated Origin after the overwrite = %+v and %+v, want identical records", third, fourth)
	}
	if stats := o.Stats(); stats.AuditRecords != 2 {
		t.Fatalf("Stats after the repeated verdict = %+v, want two audit records", stats)
	}
}

func TestSnapshotRestoreKeepsVerdicts(t *testing.T) {
	o := newOrigin(t, 6)
	addLayer(t, o, "base", "", impl.FileEntry{Path: "/usr/lib/libssl.so", State: impl.FileAdded})
	addLayer(t, o, "app", "base", impl.FileEntry{Path: "/srv/app/main", State: impl.FileAdded})
	addPkg(t, o, "base", "libssl", "3.0", "/usr/lib/libssl.so")

	before, err := o.Origin("libssl")
	if err != nil {
		t.Fatalf("Origin(libssl) failed: %v", err)
	}
	data, err := o.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newOrigin(t, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after, err := restored.Origin("libssl")
	if err != nil {
		t.Fatalf("Origin after Restore failed: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("restored verdict = %+v, want %+v", after, before)
	}
	if !reflect.DeepEqual(o.Stats(), restored.Stats()) {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), o.Stats())
	}

	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	still, err := restored.Origin("libssl")
	if err != nil {
		t.Fatalf("Origin after the rejected Restore failed: %v", err)
	}
	if !reflect.DeepEqual(still, after) {
		t.Fatalf("verdict after the rejected Restore = %+v, want %+v", still, after)
	}
	if stats := restored.Stats(); stats.Layers != 2 || stats.AuditRecords != 1 {
		t.Fatalf("Stats after the rejected Restore = %+v, want two layers and one audit record", stats)
	}
}

func TestConcurrentRestoreKeepsWholeVerdict(t *testing.T) {
	live := newOrigin(t, 8)
	addLayer(t, live, "base", "", impl.FileEntry{Path: "/usr/lib/libssl.so", State: impl.FileAdded})
	addLayer(t, live, "app", "base", impl.FileEntry{Path: "/srv/app/main", State: impl.FileAdded})
	addPkg(t, live, "base", "libssl", "1.0", "/usr/lib/libssl.so")
	if _, err := live.Origin("libssl"); err != nil {
		t.Fatalf("initial Origin(libssl) failed: %v", err)
	}

	next := newOrigin(t, 8)
	addLayer(t, next, "base", "", impl.FileEntry{Path: "/usr/lib/libssl.so", State: impl.FileAdded})
	addLayer(t, next, "app", "base", impl.FileEntry{Path: "/srv/app/main", State: impl.FileAdded})
	addLayer(t, next, "app2", "app", impl.FileEntry{Path: "/usr/lib/libssl.so", State: impl.FileOverwritten})
	addPkg(t, next, "app2", "libssl", "2.0", "/usr/lib/libssl.so")
	data, err := next.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot of the next state failed: %v", err)
	}

	const readers = 8
	const loops = 100
	start := make(chan struct{})
	out := make(chan impl.OriginReport, readers*loops)
	errs := make(chan error, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				report, err := live.Origin("libssl")
				if err != nil {
					errs <- err
					return
				}
				out <- report
				runtime.Gosched()
			}
		}()
	}
	close(start)
	if err := live.Restore(data); err != nil {
		t.Fatalf("Restore of the next state failed: %v", err)
	}
	wg.Wait()
	close(out)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Origin failed: %v", err)
	}
	seen := 0
	for report := range out {
		seen++
		switch {
		case report.Version == "1.0" && report.LayerID == "base":
		case report.Version == "2.0" && report.LayerID == "app2":
		default:
			t.Fatalf("observed a mixed verdict %+v", report)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d verdicts, want %d", seen, readers*loops)
	}
	final, err := live.Origin("libssl")
	if err != nil {
		t.Fatalf("final Origin(libssl) failed: %v", err)
	}
	if final.Version != "2.0" || final.LayerID != "app2" {
		t.Fatalf("final verdict = %+v, want the app2 layer at 2.0", final)
	}
}
