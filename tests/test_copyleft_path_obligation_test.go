package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-02"
)

func newObligation() *impl.CopyleftPathObligation {
	return &impl.CopyleftPathObligation{}
}

func addComponent(t *testing.T, o *impl.CopyleftPathObligation, id, license, kind string) {
	t.Helper()
	if err := o.AddComponent(id, license, kind); err != nil {
		t.Fatalf("AddComponent(%q, %q, %q) failed: %v", id, license, kind, err)
	}
}

func addEdge(t *testing.T, o *impl.CopyleftPathObligation, parent, child string) {
	t.Helper()
	if err := o.AddEdge(parent, child); err != nil {
		t.Fatalf("AddEdge(%q, %q) failed: %v", parent, child, err)
	}
}

func evaluate(t *testing.T, o *impl.CopyleftPathObligation, root string) {
	t.Helper()
	if err := o.Evaluate(root); err != nil {
		t.Fatalf("Evaluate(%q) failed: %v", root, err)
	}
}

func explain(t *testing.T, o *impl.CopyleftPathObligation, pathID string) impl.PathReport {
	t.Helper()
	rep, err := o.Explain(pathID)
	if err != nil {
		t.Fatalf("Explain(%q) failed: %v", pathID, err)
	}
	return rep
}

func TestAddComponentValidatesKindAndLicense(t *testing.T) {
	o := newObligation()
	if err := o.AddComponent("lib-a", "MIT", "permissive-ish"); !errors.Is(err, impl.ErrInvalidKind) {
		t.Fatalf("AddComponent with an unknown kind = %v, want ErrInvalidKind", err)
	}
	if err := o.AddComponent("lib-a", "Nope-1.0", impl.KindPlain); !errors.Is(err, impl.ErrUnknownLicense) {
		t.Fatalf("AddComponent with an unknown license = %v, want ErrUnknownLicense", err)
	}
	if got := o.Components(); len(got) != 0 {
		t.Fatalf("Components after two rejected registrations = %v, want no entry", got)
	}
	addComponent(t, o, "lib-a", "MIT", impl.KindPlain)
	if got, want := o.Components(), []string{"lib-a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Components = %v, want %v", got, want)
	}
}

func TestAddComponentLastRegistrationWins(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "runtime", "GPL-3.0-only", impl.KindStrongCopyleft)
	addComponent(t, o, "runtime", "LGPL-2.1-only", impl.KindWeakCopyleft)
	addEdge(t, o, "root", "runtime")
	evaluate(t, o, "root")
	trig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) failed after re-registering the runtime component: %v", err)
	}
	if len(trig) != 0 {
		t.Fatalf("Triggers = %v, want an empty set because the last kind of runtime is weak copyleft", trig)
	}
	if got, want := o.Components(), []string{"root", "runtime"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Components = %v, want %v with no duplicate entry", got, want)
	}
	policy, err := o.Policy("runtime")
	if err != nil {
		t.Fatalf("Policy(runtime) failed: %v", err)
	}
	if policy != impl.ObligationLibraryBoundary {
		t.Fatalf("Policy(runtime) = %q, want %q", policy, impl.ObligationLibraryBoundary)
	}
}

func TestAddEdgeRejectsUnknownNode(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "lib", "Apache-2.0", impl.KindPlain)
	if err := o.AddEdge("root", "ghost"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("AddEdge(root, ghost) = %v, want ErrUnknownNode", err)
	}
	if err := o.AddEdge("ghost", "lib"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("AddEdge(ghost, lib) = %v, want ErrUnknownNode", err)
	}
	if got := o.Edges(); len(got) != 0 {
		t.Fatalf("Edges after rejected edges = %v, want no entry", got)
	}
}

func TestAddEdgeRejectsCycleAndKeepsGraphWhole(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "app", "MIT", impl.KindPlain)
	addComponent(t, o, "mid", "Apache-2.0", impl.KindPlain)
	addComponent(t, o, "leaf", "BSD-3-Clause", impl.KindPlain)
	addEdge(t, o, "app", "mid")
	addEdge(t, o, "mid", "leaf")
	addEdge(t, o, "app", "mid")
	if err := o.AddEdge("leaf", "app"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("AddEdge(leaf, app) = %v, want ErrCycle", err)
	}
	if err := o.AddEdge("app", "app"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("AddEdge(app, app) = %v, want ErrCycle", err)
	}
	want := [][2]string{{"app", "mid"}, {"mid", "leaf"}}
	if got := o.Edges(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Edges = %v, want %v and no edge left over from the rejected calls", got, want)
	}
}

func TestComponentsAndPolicyReflectRegistration(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "c-strong", "GPL-3.0-only", impl.KindStrongCopyleft)
	addComponent(t, o, "c-weak", "LGPL-2.1-only", impl.KindWeakCopyleft)
	addComponent(t, o, "c-plain", "MIT", impl.KindPlain)
	if got, want := o.Components(), []string{"c-plain", "c-strong", "c-weak"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Components = %v, want %v", got, want)
	}
	cases := []struct{ id, want string }{
		{"c-strong", impl.ObligationSourceOffer},
		{"c-weak", impl.ObligationLibraryBoundary},
		{"c-plain", impl.ObligationNone},
	}
	for _, c := range cases {
		got, err := o.Policy(c.id)
		if err != nil {
			t.Fatalf("Policy(%q) failed: %v", c.id, err)
		}
		if got != c.want {
			t.Fatalf("Policy(%q) = %q, want %q", c.id, got, c.want)
		}
	}
	if _, err := o.Policy("c-missing"); !errors.Is(err, impl.ErrUnknownNode) {
		t.Fatalf("Policy(c-missing) error = %v, want ErrUnknownNode", err)
	}
}

func TestEvaluateStrongObligationTriggersRoot(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "firmware", "GPL-3.0-only", impl.KindStrongCopyleft)
	addComponent(t, o, "hal", "Apache-2.0", impl.KindPlain)
	addEdge(t, o, "root", "firmware")
	addEdge(t, o, "firmware", "hal")
	evaluate(t, o, "root")
	trig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) failed: %v", err)
	}
	if want := []string{"firmware"}; !reflect.DeepEqual(trig, want) {
		t.Fatalf("Triggers(root) = %v, want %v", trig, want)
	}
	stats := o.Stats()
	if stats.Components != 3 || stats.Edges != 2 || stats.Roots != 1 || stats.Paths != 2 || stats.Triggered != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want 3 components, 2 edges, 1 root, 2 paths, 1 triggered root", stats)
	}
}

func TestEvaluateWeakObligationStaysAtLibraryBoundary(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "lglib", "LGPL-2.1-only", impl.KindWeakCopyleft)
	addComponent(t, o, "helper", "MIT", impl.KindPlain)
	addEdge(t, o, "root", "lglib")
	addEdge(t, o, "lglib", "helper")
	evaluate(t, o, "root")
	trig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) failed: %v", err)
	}
	if len(trig) != 0 {
		t.Fatalf("Triggers = %v, want an empty set because weak copyleft stops at the library boundary", trig)
	}
	direct := explain(t, o, "root>lglib")
	if direct.Depth != 1 || direct.Class != impl.PathClassWeak || direct.FirstStrong != "" {
		t.Fatalf("Explain(root>lglib) = %+v, want depth 1, weak class and no strong node", direct)
	}
	if want := []string{impl.ObligationLibraryBoundary}; !reflect.DeepEqual(direct.Obligations, want) {
		t.Fatalf("Obligations = %v, want %v", direct.Obligations, want)
	}
	if direct.RootTriggered {
		t.Fatal("Explain(root>lglib) reports a triggered root, want the obligation kept at the library boundary")
	}
	deep := explain(t, o, "root>lglib>helper")
	if deep.Depth != 2 || deep.RootTriggered {
		t.Fatalf("Explain(root>lglib>helper) = %+v, want depth 2 and an untriggered root", deep)
	}
	if want := []string{impl.ObligationLibraryBoundary}; !reflect.DeepEqual(deep.Obligations, want) {
		t.Fatalf("Obligations along the weak path = %v, want %v", deep.Obligations, want)
	}
	if stats := o.Stats(); stats.Triggered != 0 {
		t.Fatalf("Stats.Triggered = %d, want 0", stats.Triggered)
	}
}

func TestTriggerSetIsSortedAndEmptyWhenClean(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "s-b", "GPL-3.0-only", impl.KindStrongCopyleft)
	addComponent(t, o, "s-a", "AGPL-3.0-only", impl.KindStrongCopyleft)
	addComponent(t, o, "mid", "Apache-2.0", impl.KindPlain)
	addEdge(t, o, "root", "s-b")
	addEdge(t, o, "root", "s-a")
	addEdge(t, o, "root", "mid")
	addEdge(t, o, "mid", "s-a")
	addComponent(t, o, "clean-root", "MIT", impl.KindPlain)
	addComponent(t, o, "clean-lib", "Apache-2.0", impl.KindPlain)
	addEdge(t, o, "clean-root", "clean-lib")
	evaluate(t, o, "root")
	evaluate(t, o, "clean-root")
	trig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) failed: %v", err)
	}
	if want := []string{"s-a", "s-b"}; !reflect.DeepEqual(trig, want) {
		t.Fatalf("Triggers(root) = %v, want %v sorted and deduplicated", trig, want)
	}
	clean, err := o.Triggers("clean-root")
	if err != nil {
		t.Fatalf("Triggers(clean-root) failed: %v", err)
	}
	if len(clean) != 0 {
		t.Fatalf("Triggers(clean-root) = %v, want an empty set without an error", clean)
	}
	if _, err := o.Triggers("no-such-root"); !errors.Is(err, impl.ErrNoRoot) {
		t.Fatalf("Triggers(no-such-root) error = %v, want ErrNoRoot", err)
	}
}

func TestExplainReportsPathSource(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "vendor", "GPL-3.0-only", impl.KindStrongCopyleft)
	addComponent(t, o, "codec", "LGPL-2.1-only", impl.KindWeakCopyleft)
	addEdge(t, o, "root", "vendor")
	addEdge(t, o, "vendor", "codec")
	evaluate(t, o, "root")
	deep := explain(t, o, "root>vendor>codec")
	if deep.PathID != "root>vendor>codec" || deep.Root != "root" {
		t.Fatalf("Explain report identity = %q/%q, want root>vendor>codec under root", deep.PathID, deep.Root)
	}
	if want := []string{"root", "vendor", "codec"}; !reflect.DeepEqual(deep.Nodes, want) {
		t.Fatalf("Nodes = %v, want %v", deep.Nodes, want)
	}
	if deep.Depth != 2 {
		t.Fatalf("Depth = %d, want 2", deep.Depth)
	}
	if deep.Class != impl.PathClassStrong {
		t.Fatalf("Class = %q, want %q", deep.Class, impl.PathClassStrong)
	}
	if deep.FirstStrong != "vendor" {
		t.Fatalf("FirstStrong = %q, want vendor", deep.FirstStrong)
	}
	if want := []string{impl.ObligationSourceOffer, impl.ObligationLibraryBoundary}; !reflect.DeepEqual(deep.Obligations, want) {
		t.Fatalf("Obligations = %v, want %v", deep.Obligations, want)
	}
	if !deep.RootTriggered {
		t.Fatal("Explain(root>vendor>codec) reports an untriggered root, want the strong copyleft obligation propagated")
	}
	if _, err := o.Explain("root>codec"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("Explain of an unrecorded path error = %v, want ErrPathNotFound", err)
	}
}

func TestDiamondPathsKeepSeparateOrigins(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "left", "Apache-2.0", impl.KindPlain)
	addComponent(t, o, "right", "BSD-3-Clause", impl.KindPlain)
	addComponent(t, o, "core", "MIT", impl.KindPlain)
	addEdge(t, o, "root", "left")
	addEdge(t, o, "root", "right")
	addEdge(t, o, "left", "core")
	addEdge(t, o, "right", "core")
	evaluate(t, o, "root")
	if stats := o.Stats(); stats.Paths != 4 {
		t.Fatalf("Stats.Paths = %d, want 4 path records for the diamond", stats.Paths)
	}
	viaLeft := explain(t, o, "root>left>core")
	viaRight := explain(t, o, "root>right>core")
	if viaLeft.PathID == viaRight.PathID {
		t.Fatalf("both paths report the same identifier %q, want one identifier per path", viaLeft.PathID)
	}
	if want := []string{"root", "left", "core"}; !reflect.DeepEqual(viaLeft.Nodes, want) {
		t.Fatalf("left path nodes = %v, want %v", viaLeft.Nodes, want)
	}
	if want := []string{"root", "right", "core"}; !reflect.DeepEqual(viaRight.Nodes, want) {
		t.Fatalf("right path nodes = %v, want %v", viaRight.Nodes, want)
	}
	if viaLeft.Depth != 2 || viaRight.Depth != 2 {
		t.Fatalf("path depths = %d/%d, want 2/2", viaLeft.Depth, viaRight.Depth)
	}
	if _, err := o.Explain("root>core"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("Explain(root>core) error = %v, want ErrPathNotFound because the edge does not exist", err)
	}
}

func TestLimitsRejectTooDeepAndTooManyPaths(t *testing.T) {
	deep := newObligation()
	if err := deep.SetLimits(2, 100); err != nil {
		t.Fatalf("SetLimits(2, 100) failed: %v", err)
	}
	addComponent(t, deep, "root", "MIT", impl.KindPlain)
	addComponent(t, deep, "d1", "MIT", impl.KindPlain)
	addComponent(t, deep, "d2", "Apache-2.0", impl.KindPlain)
	addComponent(t, deep, "d3", "BSD-3-Clause", impl.KindPlain)
	addEdge(t, deep, "root", "d1")
	addEdge(t, deep, "d1", "d2")
	addEdge(t, deep, "d2", "d3")
	if err := deep.Evaluate("root"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("Evaluate with a path deeper than the limit = %v, want ErrDepthExceeded", err)
	}
	wide := newObligation()
	if err := wide.SetLimits(10, 2); err != nil {
		t.Fatalf("SetLimits(10, 2) failed: %v", err)
	}
	addComponent(t, wide, "root", "MIT", impl.KindPlain)
	for _, leaf := range []string{"p1", "p2", "p3"} {
		addComponent(t, wide, leaf, "Apache-2.0", impl.KindPlain)
		addEdge(t, wide, "root", leaf)
	}
	if err := wide.Evaluate("root"); !errors.Is(err, impl.ErrPathBudget) {
		t.Fatalf("Evaluate with more paths than the budget = %v, want ErrPathBudget", err)
	}
}

func TestRepeatedEvaluateIsIdempotent(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "core", "GPL-3.0-only", impl.KindStrongCopyleft)
	addComponent(t, o, "codec", "LGPL-2.1-only", impl.KindWeakCopyleft)
	addEdge(t, o, "root", "core")
	addEdge(t, o, "core", "codec")
	evaluate(t, o, "root")
	firstTrig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) failed: %v", err)
	}
	firstStats := o.Stats()
	firstReport := explain(t, o, "root>core>codec")
	evaluate(t, o, "root")
	evaluate(t, o, "root")
	if stats := o.Stats(); stats != firstStats {
		t.Fatalf("Stats after three evaluations = %+v, want %+v without duplicated path sources", stats, firstStats)
	}
	if trig, err := o.Triggers("root"); err != nil || !reflect.DeepEqual(trig, firstTrig) {
		t.Fatalf("Triggers after repeated evaluations = %v, %v, want %v and no error", trig, err, firstTrig)
	}
	if rep := explain(t, o, "root>core>codec"); !reflect.DeepEqual(rep, firstReport) {
		t.Fatalf("Explain after repeated evaluations = %+v, want %+v", rep, firstReport)
	}
	if err := o.ValidateGraph(); err != nil {
		t.Fatalf("ValidateGraph on a consistent graph = %v, want no error", err)
	}
	if stats := o.Stats(); stats != firstStats {
		t.Fatalf("Stats after ValidateGraph = %+v, want %+v", stats, firstStats)
	}
	if trig, err := o.Triggers("root"); err != nil || !reflect.DeepEqual(trig, firstTrig) {
		t.Fatalf("Triggers after ValidateGraph = %v, %v, want %v unchanged", trig, err, firstTrig)
	}
}

func TestSnapshotRestorePreservesPathSources(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "strong-lib", "GPL-3.0-only", impl.KindStrongCopyleft)
	addComponent(t, o, "plain-lib", "MIT", impl.KindPlain)
	addComponent(t, o, "weak-root", "MIT", impl.KindPlain)
	addComponent(t, o, "weak-lib", "LGPL-2.1-only", impl.KindWeakCopyleft)
	addEdge(t, o, "root", "strong-lib")
	addEdge(t, o, "strong-lib", "plain-lib")
	addEdge(t, o, "weak-root", "weak-lib")
	evaluate(t, o, "root")
	evaluate(t, o, "weak-root")
	wantTrig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) failed: %v", err)
	}
	wantWeakTrig, err := o.Triggers("weak-root")
	if err != nil {
		t.Fatalf("Triggers(weak-root) failed: %v", err)
	}
	wantStats := o.Stats()
	wantComponents := o.Components()
	wantEdges := o.Edges()
	pathIDs := []string{"root>strong-lib", "root>strong-lib>plain-lib", "weak-root>weak-lib"}
	wantReports := make(map[string]impl.PathReport, len(pathIDs))
	for _, id := range pathIDs {
		wantReports[id] = explain(t, o, id)
	}
	snap, err := o.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap) == 0 {
		t.Fatal("Snapshot returned empty data")
	}
	o.Reset()
	if got := o.Components(); len(got) != 0 {
		t.Fatalf("Components after Reset = %v, want none", got)
	}
	if got := o.Edges(); len(got) != 0 {
		t.Fatalf("Edges after Reset = %v, want none", got)
	}
	if stats := o.Stats(); stats != (impl.Stats{}) {
		t.Fatalf("Stats after Reset = %+v, want zero values", stats)
	}
	if _, err := o.Triggers("root"); !errors.Is(err, impl.ErrNoRoot) {
		t.Fatalf("Triggers after Reset error = %v, want ErrNoRoot", err)
	}
	if err := o.Evaluate("root"); !errors.Is(err, impl.ErrNoRoot) {
		t.Fatalf("Evaluate after Reset error = %v, want ErrNoRoot", err)
	}
	if err := o.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := o.Components(); !reflect.DeepEqual(got, wantComponents) {
		t.Fatalf("Components after Restore = %v, want %v", got, wantComponents)
	}
	if got := o.Edges(); !reflect.DeepEqual(got, wantEdges) {
		t.Fatalf("Edges after Restore = %v, want %v", got, wantEdges)
	}
	if got := o.Stats(); got != wantStats {
		t.Fatalf("Stats after Restore = %+v, want %+v", got, wantStats)
	}
	gotTrig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) after Restore failed: %v", err)
	}
	if !reflect.DeepEqual(gotTrig, wantTrig) {
		t.Fatalf("Triggers(root) after Restore = %v, want %v", gotTrig, wantTrig)
	}
	gotWeakTrig, err := o.Triggers("weak-root")
	if err != nil {
		t.Fatalf("Triggers(weak-root) after Restore failed: %v", err)
	}
	if !reflect.DeepEqual(gotWeakTrig, wantWeakTrig) {
		t.Fatalf("Triggers(weak-root) after Restore = %v, want %v", gotWeakTrig, wantWeakTrig)
	}
	for _, id := range pathIDs {
		if got := explain(t, o, id); !reflect.DeepEqual(got, wantReports[id]) {
			t.Fatalf("Explain(%q) after Restore = %+v, want %+v", id, got, wantReports[id])
		}
	}
}

func TestRestoreRejectsCorruptSnapshotWithoutChangingState(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "lib", "GPL-3.0-only", impl.KindStrongCopyleft)
	addEdge(t, o, "root", "lib")
	evaluate(t, o, "root")
	beforeComponents := o.Components()
	beforeEdges := o.Edges()
	beforeStats := o.Stats()
	beforeTrig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) failed: %v", err)
	}
	beforeReport := explain(t, o, "root>lib")
	if err := o.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of broken JSON = %v, want ErrInvalidSnapshot", err)
	}
	tampered := []byte(`{"components":[{"id":"x","license":"MIT","kind":"bogus"}]}`)
	if err := o.Restore(tampered); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot with an illegal kind = %v, want ErrInvalidSnapshot", err)
	}
	if err := o.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of empty data = %v, want ErrInvalidSnapshot", err)
	}
	if got := o.Components(); !reflect.DeepEqual(got, beforeComponents) {
		t.Fatalf("Components after refused restores = %v, want %v", got, beforeComponents)
	}
	if got := o.Edges(); !reflect.DeepEqual(got, beforeEdges) {
		t.Fatalf("Edges after refused restores = %v, want %v", got, beforeEdges)
	}
	if got := o.Stats(); got != beforeStats {
		t.Fatalf("Stats after refused restores = %+v, want %+v", got, beforeStats)
	}
	gotTrig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) after refused restores failed: %v", err)
	}
	if !reflect.DeepEqual(gotTrig, beforeTrig) {
		t.Fatalf("Triggers after refused restores = %v, want %v", gotTrig, beforeTrig)
	}
	if got := explain(t, o, "root>lib"); !reflect.DeepEqual(got, beforeReport) {
		t.Fatalf("Explain after refused restores = %+v, want %+v", got, beforeReport)
	}
}

func TestConcurrentEvaluateAndAddEdge(t *testing.T) {
	o := newObligation()
	addComponent(t, o, "root", "MIT", impl.KindPlain)
	addComponent(t, o, "strong-lib", "GPL-3.0-only", impl.KindStrongCopyleft)
	addEdge(t, o, "root", "strong-lib")
	for i := 0; i < 8; i++ {
		addComponent(t, o, fmt.Sprintf("x%d", i), "MIT", impl.KindPlain)
		addComponent(t, o, fmt.Sprintf("y%d", i), "Apache-2.0", impl.KindPlain)
	}
	evaluate(t, o, "root")
	var wg sync.WaitGroup
	failures := make(chan error, 32)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := o.Evaluate("root"); err != nil {
					failures <- err
					return
				}
				trig, err := o.Triggers("root")
				if err != nil {
					failures <- err
					return
				}
				if !reflect.DeepEqual(trig, []string{"strong-lib"}) {
					failures <- fmt.Errorf("concurrent Triggers = %v, want [strong-lib]", trig)
					return
				}
			}
		}()
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := o.AddEdge(fmt.Sprintf("x%d", i), fmt.Sprintf("y%d", i)); err != nil {
				failures <- err
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent operation failed: %v", err)
	}
	if got := o.Edges(); len(got) != 9 {
		t.Fatalf("Edges after concurrent additions = %d, want 9 with no lost or partial edge", len(got))
	}
	trig, err := o.Triggers("root")
	if err != nil {
		t.Fatalf("Triggers(root) failed: %v", err)
	}
	if want := []string{"strong-lib"}; !reflect.DeepEqual(trig, want) {
		t.Fatalf("Triggers(root) = %v, want %v", trig, want)
	}
}
