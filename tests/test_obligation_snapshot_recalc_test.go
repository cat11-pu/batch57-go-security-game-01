package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-05"
)

func newRecalc(t *testing.T, maxComponents, maxEdges int) *impl.ObligationSnapshotRecalc {
	t.Helper()
	o := impl.NewObligationSnapshotRecalc(maxComponents, maxEdges)
	if o == nil {
		t.Fatal("NewObligationSnapshotRecalc returned nil")
	}
	return o
}

func mustAddComponent(t *testing.T, o *impl.ObligationSnapshotRecalc, id, license string) {
	t.Helper()
	if err := o.AddComponent(id, license); err != nil {
		t.Fatalf("AddComponent(%q, %q) failed: %v", id, license, err)
	}
}

func mustAddEdge(t *testing.T, o *impl.ObligationSnapshotRecalc, parent, child string) {
	t.Helper()
	if err := o.AddEdge(parent, child); err != nil {
		t.Fatalf("AddEdge(%q, %q) failed: %v", parent, child, err)
	}
}

func mustRecalcAll(t *testing.T, o *impl.ObligationSnapshotRecalc) int {
	t.Helper()
	n, err := o.Recalculate(o.Components())
	if err != nil {
		t.Fatalf("Recalculate(all components) failed: %v", err)
	}
	return n
}

func mustResolve(t *testing.T, o *impl.ObligationSnapshotRecalc, id string) impl.ObligationView {
	t.Helper()
	gen := o.Generation()
	view, err := o.Resolve(id, gen)
	if err != nil {
		t.Fatalf("Resolve(%q, %d) failed: %v", id, gen, err)
	}
	return view
}

func wantLicenses(t *testing.T, view impl.ObligationView, want ...string) {
	t.Helper()
	if len(view.Licenses) != len(want) {
		t.Fatalf("Resolve(%q) licences = %v, want %v", view.Component, view.Licenses, want)
	}
	for i := range want {
		if view.Licenses[i] != want[i] {
			t.Fatalf("Resolve(%q) licences = %v, want %v", view.Component, view.Licenses, want)
		}
	}
}

func sameStrings(a, b []string) bool {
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

func TestAddComponentRegistersDistinctIdentities(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "app", "MIT")
	mustAddComponent(t, o, "codec", "Apache-2.0")

	got := o.Components()
	if len(got) != 2 || got[0] != "app" || got[1] != "codec" {
		t.Fatalf("Components() = %v, want [app codec]", got)
	}
	gen := o.Generation()
	if err := o.AddComponent("app", "MIT"); err != nil {
		t.Fatalf("repeating the same licence failed: %v", err)
	}
	if o.Generation() != gen {
		t.Fatalf("repeating the same licence moved the generation from %d to %d", gen, o.Generation())
	}
	if again := o.Components(); len(again) != 2 {
		t.Fatalf("Components() after a repeated registration = %v, want two entries", again)
	}
	if err := o.AddComponent("", "MIT"); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("AddComponent with a blank identifier error = %v, want ErrInvalidComponent", err)
	}
	if err := o.AddComponent("app", ""); !errors.Is(err, impl.ErrInvalidComponent) {
		t.Fatalf("AddComponent with a blank licence error = %v, want ErrInvalidComponent", err)
	}
	if _, err := o.Resolve("ghost", o.Generation()); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("Resolve on an unregistered component error = %v, want ErrUnknownComponent", err)
	}
	if _, err := o.CacheState("ghost"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("CacheState on an unregistered component error = %v, want ErrUnknownComponent", err)
	}
}

func TestLicenseChangeInvalidatesComponentAndAncestors(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "root", "MIT")
	mustAddComponent(t, o, "middle", "Apache-2.0")
	mustAddComponent(t, o, "leaf", "BSD-3-Clause")
	mustAddComponent(t, o, "side", "ISC")
	mustAddEdge(t, o, "root", "middle")
	mustAddEdge(t, o, "middle", "leaf")
	mustRecalcAll(t, o)
	wantLicenses(t, mustResolve(t, o, "root"), "Apache-2.0", "BSD-3-Clause", "MIT")

	gen := o.Generation()
	if err := o.AddComponent("leaf", "GPL-3.0"); err != nil {
		t.Fatalf("re-registering leaf with a new licence failed: %v", err)
	}
	if o.Generation() != gen+1 {
		t.Fatalf("licence change generation = %d, want %d", o.Generation(), gen+1)
	}
	for _, id := range []string{"leaf", "middle", "root"} {
		entry, err := o.CacheState(id)
		if err != nil {
			t.Fatalf("CacheState(%q) failed: %v", id, err)
		}
		if entry.Valid {
			t.Fatalf("cache entry of %q is still valid after the licence change", id)
		}
	}
	side, err := o.CacheState("side")
	if err != nil {
		t.Fatalf("CacheState(side) failed: %v", err)
	}
	if !side.Valid {
		t.Fatal("cache entry of the untouched component was invalidated")
	}
	if _, err := o.Resolve("leaf", o.Generation()); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Resolve on the changed component error = %v, want ErrStaleGeneration", err)
	}
	n, err := o.Recalculate([]string{"leaf"})
	if err != nil || n != 3 {
		t.Fatalf("Recalculate([leaf]) = %d, %v, want 3, nil", n, err)
	}
	wantLicenses(t, mustResolve(t, o, "root"), "Apache-2.0", "GPL-3.0", "MIT")
}

func TestAddEdgeBumpsGenerationAndDuplicateAddIsIdempotent(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "app", "MIT")
	mustAddComponent(t, o, "lib", "GPL-3.0")
	gen := o.Generation()
	mustAddEdge(t, o, "app", "lib")
	if o.Generation() != gen+1 {
		t.Fatalf("AddEdge generation = %d, want %d", o.Generation(), gen+1)
	}
	edges := o.Edges()
	if len(edges) != 1 || edges[0].Parent != "app" || edges[0].Child != "lib" {
		t.Fatalf("Edges() = %+v, want one app -> lib edge", edges)
	}

	gen = o.Generation()
	if err := o.AddEdge("app", "lib"); err != nil {
		t.Fatalf("repeating an existing edge failed: %v", err)
	}
	if o.Generation() != gen {
		t.Fatalf("repeating an existing edge moved the generation from %d to %d", gen, o.Generation())
	}
	if again := o.Edges(); len(again) != 1 {
		t.Fatalf("Edges() after a repeated add = %+v, want one edge", again)
	}
	if err := o.AddEdge("app", "ghost"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("AddEdge with an unregistered child error = %v, want ErrUnknownComponent", err)
	}
	if o.Generation() != gen || len(o.Edges()) != 1 {
		t.Fatalf("a rejected edge changed the graph: generation %d, edges %+v", o.Generation(), o.Edges())
	}
}

func TestRemoveEdgeHandlesMissingEdgeAndUpdatesGraph(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "app", "MIT")
	mustAddComponent(t, o, "lib", "GPL-3.0")
	mustAddComponent(t, o, "util", "BSD-3-Clause")
	mustAddEdge(t, o, "app", "lib")
	mustAddEdge(t, o, "app", "util")
	gen := o.Generation()

	if err := o.RemoveEdge("app", "missing"); !errors.Is(err, impl.ErrEdgeNotFound) {
		t.Fatalf("RemoveEdge of an absent edge error = %v, want ErrEdgeNotFound", err)
	}
	if o.Generation() != gen {
		t.Fatalf("a rejected removal moved the generation from %d to %d", gen, o.Generation())
	}
	if edges := o.Edges(); len(edges) != 2 {
		t.Fatalf("Edges() after a rejected removal = %+v, want two edges", edges)
	}
	if err := o.RemoveEdge("app", "lib"); err != nil {
		t.Fatalf("RemoveEdge failed: %v", err)
	}
	if o.Generation() != gen+1 {
		t.Fatalf("RemoveEdge generation = %d, want %d", o.Generation(), gen+1)
	}
	edges := o.Edges()
	if len(edges) != 1 || edges[0].Parent != "app" || edges[0].Child != "util" {
		t.Fatalf("Edges() after removal = %+v, want one app -> util edge", edges)
	}
	if comps := o.Components(); len(comps) != 3 {
		t.Fatalf("removing an edge changed the component set: %v", comps)
	}
}

func TestAddEdgeRejectsCycles(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "a", "MIT")
	mustAddComponent(t, o, "b", "Apache-2.0")
	mustAddComponent(t, o, "c", "BSD-3-Clause")
	mustAddEdge(t, o, "a", "b")
	mustAddEdge(t, o, "b", "c")
	mustRecalcAll(t, o)
	gen := o.Generation()
	before := mustResolve(t, o, "a")

	if err := o.AddEdge("c", "a"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("AddEdge closing a cycle error = %v, want ErrCycle", err)
	}
	if err := o.AddEdge("a", "a"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("AddEdge of a self dependency error = %v, want ErrCycle", err)
	}
	if o.Generation() != gen {
		t.Fatalf("a rejected cycle moved the generation from %d to %d", gen, o.Generation())
	}
	if edges := o.Edges(); len(edges) != 2 {
		t.Fatalf("Edges() after rejected cycles = %+v, want two edges", edges)
	}
	if after := mustResolve(t, o, "a"); !sameStrings(after.Licenses, before.Licenses) {
		t.Fatalf("obligations changed after a rejected cycle: %v -> %v", before.Licenses, after.Licenses)
	}
	if entry, err := o.CacheState("a"); err != nil || !entry.Valid {
		t.Fatalf("cache entry after a rejected cycle = %+v, %v, want a valid entry", entry, err)
	}
}

func TestStaleAndFutureGenerationsAreRejected(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "app", "MIT")
	mustAddComponent(t, o, "lib", "GPL-3.0")
	mustAddComponent(t, o, "util", "Apache-2.0")
	mustAddEdge(t, o, "app", "lib")
	mustRecalcAll(t, o)
	oldGen := o.Generation()
	wantLicenses(t, mustResolve(t, o, "app"), "GPL-3.0", "MIT")

	mustAddEdge(t, o, "app", "util")
	if o.Generation() != oldGen+1 {
		t.Fatalf("generation after AddEdge = %d, want %d", o.Generation(), oldGen+1)
	}
	if _, err := o.Resolve("app", oldGen); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Resolve with the previous generation error = %v, want ErrStaleGeneration", err)
	}
	if _, err := o.Resolve("app", o.Generation()+3); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("Resolve with a future generation error = %v, want ErrGenerationMismatch", err)
	}
	if _, err := o.Resolve("app", o.Generation()); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Resolve on the invalidated entry error = %v, want ErrStaleGeneration", err)
	}
	if _, err := o.Recalculate([]string{"app"}); err != nil {
		t.Fatalf("Recalculate([app]) failed: %v", err)
	}
	wantLicenses(t, mustResolve(t, o, "app"), "Apache-2.0", "GPL-3.0", "MIT")
}

func TestInvalidateFailsClosedUntilRecalculated(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "app", "MIT")
	mustAddComponent(t, o, "lib", "GPL-3.0")
	mustAddEdge(t, o, "app", "lib")
	mustRecalcAll(t, o)
	gen := o.Generation()
	before := o.Stats().Invalidations

	if err := o.Invalidate("lib"); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	if o.Generation() != gen {
		t.Fatalf("Invalidate moved the generation from %d to %d", gen, o.Generation())
	}
	entry, err := o.CacheState("lib")
	if err != nil {
		t.Fatalf("CacheState(lib) failed: %v", err)
	}
	if entry.Valid {
		t.Fatal("cache entry is still valid after Invalidate")
	}
	if _, err := o.Resolve("lib", gen); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Resolve on an invalidated entry error = %v, want ErrStaleGeneration", err)
	}
	firstCount := o.Stats().Invalidations
	if firstCount != before+1 {
		t.Fatalf("invalidation counter = %d, want %d", firstCount, before+1)
	}
	if err := o.Invalidate("lib"); err != nil {
		t.Fatalf("repeated Invalidate failed: %v", err)
	}
	if again := o.Stats().Invalidations; again != firstCount {
		t.Fatalf("repeated Invalidate counter = %d, want %d", again, firstCount)
	}
	if err := o.Invalidate("ghost"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("Invalidate on an unregistered component error = %v, want ErrUnknownComponent", err)
	}
	if _, err := o.Recalculate([]string{"lib"}); err != nil {
		t.Fatalf("Recalculate([lib]) failed: %v", err)
	}
	wantLicenses(t, mustResolve(t, o, "lib"), "GPL-3.0")
	wantLicenses(t, mustResolve(t, o, "app"), "GPL-3.0", "MIT")
}

func TestRecalculateClosureCoversAncestorsOnly(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "root", "MIT")
	mustAddComponent(t, o, "left", "Apache-2.0")
	mustAddComponent(t, o, "right", "BSD-3-Clause")
	mustAddComponent(t, o, "base", "GPL-3.0")
	mustAddComponent(t, o, "lone", "ISC")
	mustAddEdge(t, o, "root", "left")
	mustAddEdge(t, o, "root", "right")
	mustAddEdge(t, o, "left", "base")
	mustAddEdge(t, o, "right", "base")
	mustRecalcAll(t, o)
	wantLicenses(t, mustResolve(t, o, "root"), "Apache-2.0", "BSD-3-Clause", "GPL-3.0", "MIT")

	if err := o.Invalidate("base"); err != nil {
		t.Fatalf("Invalidate(base) failed: %v", err)
	}
	n, err := o.Recalculate([]string{"base"})
	if err != nil || n != 4 {
		t.Fatalf("Recalculate([base]) = %d, %v, want 4, nil", n, err)
	}
	wantLicenses(t, mustResolve(t, o, "root"), "Apache-2.0", "BSD-3-Clause", "GPL-3.0", "MIT")
	if lone, err := o.CacheState("lone"); err != nil || !lone.Valid {
		t.Fatalf("CacheState(lone) = %+v, %v, want a valid entry", lone, err)
	}

	if err := o.Invalidate("right"); err != nil {
		t.Fatalf("Invalidate(right) failed: %v", err)
	}
	if n, err := o.Recalculate([]string{"right"}); err != nil || n != 2 {
		t.Fatalf("Recalculate([right]) = %d, %v, want 2, nil", n, err)
	}
}

func TestUnaffectedSubtreeKeepsCacheHits(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "app", "MIT")
	mustAddComponent(t, o, "applib", "GPL-3.0")
	mustAddComponent(t, o, "tool", "Apache-2.0")
	mustAddComponent(t, o, "toollib", "BSD-3-Clause")
	mustAddComponent(t, o, "extra", "ISC")
	mustAddEdge(t, o, "app", "applib")
	mustAddEdge(t, o, "tool", "toollib")
	mustRecalcAll(t, o)

	before, err := o.CacheState("applib")
	if err != nil {
		t.Fatalf("CacheState(applib) failed: %v", err)
	}
	if !before.Valid {
		t.Fatal("cache entry of the untouched subtree is not valid")
	}

	mustAddEdge(t, o, "tool", "extra")
	if o.Generation() == before.Generation {
		t.Fatalf("AddEdge did not advance the generation past %d", before.Generation)
	}
	entry, err := o.CacheState("applib")
	if err != nil {
		t.Fatalf("CacheState(applib) failed: %v", err)
	}
	if !entry.Valid {
		t.Fatal("cache entry of the untouched subtree became invalid")
	}
	if entry.Hits != before.Hits {
		t.Fatalf("hit counter of the untouched subtree changed from %d to %d", before.Hits, entry.Hits)
	}
	wantLicenses(t, mustResolve(t, o, "applib"), "GPL-3.0")
	served, err := o.CacheState("applib")
	if err != nil || served.Hits != entry.Hits+1 {
		t.Fatalf("hit counter after a served read = %d, %v, want %d", served.Hits, err, entry.Hits+1)
	}
	if _, err := o.Recalculate([]string{"tool"}); err != nil {
		t.Fatalf("Recalculate([tool]) failed: %v", err)
	}
	final, err := o.CacheState("applib")
	if err != nil || final.Hits < served.Hits {
		t.Fatalf("hit counter of the untouched subtree dropped from %d to %d (%v)", served.Hits, final.Hits, err)
	}
}

func TestObligationsAreSortedUniqueAndOrderIndependent(t *testing.T) {
	build := func(order []string) *impl.ObligationSnapshotRecalc {
		o := newRecalc(t, 8, 8)
		for _, id := range order {
			switch id {
			case "root":
				mustAddComponent(t, o, "root", "MIT")
			case "left":
				mustAddComponent(t, o, "left", "GPL-3.0")
			case "right":
				mustAddComponent(t, o, "right", "GPL-3.0")
			case "base":
				mustAddComponent(t, o, "base", "Apache-2.0")
			}
		}
		mustAddEdge(t, o, "root", "left")
		mustAddEdge(t, o, "root", "right")
		mustAddEdge(t, o, "left", "base")
		mustRecalcAll(t, o)
		return o
	}
	first := build([]string{"root", "left", "right", "base"})
	second := build([]string{"base", "right", "left", "root"})
	want := []string{"Apache-2.0", "GPL-3.0", "MIT"}
	wantLicenses(t, mustResolve(t, first, "root"), want...)
	wantLicenses(t, mustResolve(t, second, "root"), want...)

	view := mustResolve(t, first, "left")
	if len(view.Licenses) != 2 {
		t.Fatalf("Resolve(left) licences = %v, want one Apache entry and one GPL entry", view.Licenses)
	}
	if !sort.StringsAreSorted(view.Licenses) {
		t.Fatalf("licences are not sorted: %v", view.Licenses)
	}
}

func TestRecalculateReportsBusyWhileOneIsRunning(t *testing.T) {
	o := newRecalc(t, 128, 256)
	const depth = 64
	for i := 0; i < depth; i++ {
		licence := "MIT"
		if i%2 == 1 {
			licence = "Apache-2.0"
		}
		mustAddComponent(t, o, fmt.Sprintf("c%02d", i), licence)
	}
	for i := 0; i < depth-1; i++ {
		mustAddEdge(t, o, fmt.Sprintf("c%02d", i), fmt.Sprintf("c%02d", i+1))
	}
	all := o.Components()
	mustRecalcAll(t, o)
	startGen := o.Generation()

	const rounds = 10
	const workers = 8
	busySeen := false
	successes := 0
	for round := 0; round < rounds; round++ {
		type outcome struct {
			recount int
			err     error
		}
		start := make(chan struct{})
		out := make(chan outcome, workers)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				n, err := o.Recalculate(all)
				out <- outcome{recount: n, err: err}
			}()
		}
		close(start)
		wg.Wait()
		close(out)
		for res := range out {
			switch {
			case res.err == nil:
				if res.recount != depth {
					t.Fatalf("Recalculate recount = %d, want %d", res.recount, depth)
				}
				successes++
			case errors.Is(res.err, impl.ErrRecalcBusy):
				busySeen = true
			default:
				t.Fatalf("Recalculate returned an unexpected error: %v", res.err)
			}
		}
	}
	if !busySeen {
		t.Fatal("no concurrent recalculation was refused while another one was running")
	}
	if successes == 0 {
		t.Fatal("no recalculation succeeded during the concurrent rounds")
	}
	if want := startGen + uint64(successes); o.Generation() != want {
		t.Fatalf("generation = %d, want %d after %d committed recalculation(s)", o.Generation(), want, successes)
	}
	wantLicenses(t, mustResolve(t, o, "c00"), "Apache-2.0", "MIT")
}

func TestConcurrentResolversSeeWholeObligationSets(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "root", "MIT")
	mustAddComponent(t, o, "left", "Apache-2.0")
	mustAddComponent(t, o, "right", "GPL-3.0")
	mustAddComponent(t, o, "base", "BSD-3-Clause")
	mustAddEdge(t, o, "root", "left")
	mustAddEdge(t, o, "root", "right")
	mustAddEdge(t, o, "left", "base")
	mustRecalcAll(t, o)
	want := []string{"Apache-2.0", "BSD-3-Clause", "GPL-3.0", "MIT"}

	const readers = 6
	const loops = 60
	start := make(chan struct{})
	problems := make(chan error, readers*loops)
	servedCh := make(chan int, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			served := 0
			for j := 0; j < loops; j++ {
				gen := o.Generation()
				view, err := o.Resolve("root", gen)
				if err != nil {
					if errors.Is(err, impl.ErrStaleGeneration) || errors.Is(err, impl.ErrGenerationMismatch) {
						continue
					}
					problems <- fmt.Errorf("unexpected Resolve error: %w", err)
					servedCh <- served
					return
				}
				if !sameStrings(view.Licenses, want) {
					problems <- fmt.Errorf("observed a partial obligation set %v, want %v", view.Licenses, want)
					servedCh <- served
					return
				}
				served++
			}
			servedCh <- served
		}()
	}
	close(start)
	for i := 0; i < 20; i++ {
		if _, err := o.Recalculate([]string{"base"}); err != nil {
			t.Fatalf("Recalculate during reads failed: %v", err)
		}
	}
	wg.Wait()
	close(problems)
	close(servedCh)
	for err := range problems {
		t.Fatalf("%v", err)
	}
	served := 0
	for n := range servedCh {
		served += n
	}
	if served == 0 {
		t.Fatal("no obligation set was served while the graph was being recalculated")
	}
}

func TestSnapshotRestoreKeepsGenerationAndCache(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "root", "MIT")
	mustAddComponent(t, o, "lib", "GPL-3.0")
	mustAddEdge(t, o, "root", "lib")
	mustRecalcAll(t, o)
	gen := o.Generation()
	wantLicenses(t, mustResolve(t, o, "root"), "GPL-3.0", "MIT")
	beforeSnapshot, err := o.CacheState("root")
	if err != nil {
		t.Fatalf("CacheState(root) failed: %v", err)
	}

	data, err := o.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := o.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if o.Generation() != gen {
		t.Fatalf("a rejected Restore moved the generation from %d to %d", gen, o.Generation())
	}
	wantLicenses(t, mustResolve(t, o, "root"), "GPL-3.0", "MIT")

	fresh := newRecalc(t, 8, 8)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if fresh.Generation() != gen {
		t.Fatalf("restored generation = %d, want %d", fresh.Generation(), gen)
	}
	if comps := fresh.Components(); !sameStrings(comps, []string{"lib", "root"}) {
		t.Fatalf("restored components = %v, want [lib root]", comps)
	}
	if edges := fresh.Edges(); len(edges) != 1 || edges[0].Parent != "root" || edges[0].Child != "lib" {
		t.Fatalf("restored edges = %+v, want one root -> lib edge", edges)
	}
	entry, err := fresh.CacheState("root")
	if err != nil {
		t.Fatalf("CacheState(root) after Restore failed: %v", err)
	}
	if !entry.Valid {
		t.Fatal("restored cache entry is not valid at the restored generation")
	}
	if entry.Hits != beforeSnapshot.Hits {
		t.Fatalf("restored hit counter = %d, want %d", entry.Hits, beforeSnapshot.Hits)
	}
	wantLicenses(t, mustResolve(t, fresh, "root"), "GPL-3.0", "MIT")
}

func TestLimitsRejectWholeOperation(t *testing.T) {
	o := newRecalc(t, 4, 1)
	mustAddComponent(t, o, "a", "MIT")
	mustAddComponent(t, o, "b", "GPL-3.0")
	mustAddComponent(t, o, "c", "Apache-2.0")
	mustAddComponent(t, o, "d", "BSD-3-Clause")
	gen := o.Generation()
	if err := o.AddComponent("e", "ISC"); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("AddComponent past the component limit error = %v, want ErrLimitExceeded", err)
	}
	if o.Generation() != gen || len(o.Components()) != 4 {
		t.Fatalf("a rejected component changed the graph: generation %d, components %v", o.Generation(), o.Components())
	}

	mustAddEdge(t, o, "a", "b")
	mustRecalcAll(t, o)
	gen = o.Generation()
	if err := o.AddEdge("c", "d"); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("AddEdge past the edge limit error = %v, want ErrLimitExceeded", err)
	}
	if o.Generation() != gen || len(o.Edges()) != 1 {
		t.Fatalf("a rejected edge changed the graph: generation %d, edges %+v", o.Generation(), o.Edges())
	}
	wantLicenses(t, mustResolve(t, o, "a"), "GPL-3.0", "MIT")
	if err := o.RemoveEdge("a", "b"); err != nil {
		t.Fatalf("RemoveEdge failed: %v", err)
	}
	if _, err := o.Recalculate([]string{"a"}); err != nil {
		t.Fatalf("Recalculate([a]) failed: %v", err)
	}
	wantLicenses(t, mustResolve(t, o, "a"), "MIT")
}

func TestRecalculateRejectsUnknownComponentAtomically(t *testing.T) {
	o := newRecalc(t, 8, 8)
	mustAddComponent(t, o, "app", "MIT")
	mustAddComponent(t, o, "lib", "GPL-3.0")
	mustAddEdge(t, o, "app", "lib")
	mustRecalcAll(t, o)
	gen := o.Generation()
	view := mustResolve(t, o, "app")

	_, err := o.Recalculate([]string{"app", "ghost"})
	if !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("Recalculate with an unregistered component error = %v, want ErrUnknownComponent", err)
	}
	if o.Generation() != gen {
		t.Fatalf("a rejected recalculation moved the generation from %d to %d", gen, o.Generation())
	}
	if after := mustResolve(t, o, "app"); !sameStrings(after.Licenses, view.Licenses) {
		t.Fatalf("obligations changed after a rejected recalculation: %v -> %v", view.Licenses, after.Licenses)
	}
}
