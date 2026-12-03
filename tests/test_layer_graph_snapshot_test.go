package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-15"
)

func newGraph(t *testing.T) *impl.LayerGraphSnapshot {
	t.Helper()
	g := impl.NewLayerGraphSnapshot()
	if g == nil {
		t.Fatal("NewLayerGraphSnapshot returned nil")
	}
	return g
}

func mustAdd(t *testing.T, g *impl.LayerGraphSnapshot, id, parent string) {
	t.Helper()
	if err := g.AddLayer(id, parent); err != nil {
		t.Fatalf("AddLayer(%q, %q) failed: %v", id, parent, err)
	}
}

func mustAppend(t *testing.T, g *impl.LayerGraphSnapshot, id, parent string) {
	t.Helper()
	if err := g.AppendLayer(id, parent); err != nil {
		t.Fatalf("AppendLayer(%q, %q) failed: %v", id, parent, err)
	}
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func sameLayers(got, want []impl.Layer) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i].ID != want[i].ID || got[i].Parent != want[i].Parent || got[i].White != want[i].White {
			return false
		}
	}
	return true
}

func TestAddLayerRegistersAndRejectsInvalid(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/lib", "")
	mustAdd(t, g, "/app", "")
	mustAdd(t, g, "/lib/ssl", "/lib")

	if got, want := g.ListLayers(), []string{"/app", "/lib", "/lib/ssl"}; !sameStrings(got, want) {
		t.Fatalf("ListLayers = %v, want %v", got, want)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation = %d, want 1", got)
	}
	if stats := g.Stats(); stats.Layers != 3 || stats.Generations != 1 {
		t.Fatalf("Stats = %+v, want 3 layers at generation 1", stats)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate after registration failed: %v", err)
	}

	if err := g.AddLayer("/lib", ""); err == nil {
		t.Fatal("AddLayer with a duplicate identity succeeded")
	}
	if got, want := g.ListLayers(), []string{"/app", "/lib", "/lib/ssl"}; !sameStrings(got, want) {
		t.Fatalf("ListLayers after duplicate registration = %v, want the unchanged %v", got, want)
	}
	if stats := g.Stats(); stats.Layers != 3 {
		t.Fatalf("Stats after duplicate registration = %+v, want 3 layers", stats)
	}

	if err := g.AddLayer("/orphan", "/missing"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("AddLayer under an unknown parent error = %v, want ErrLayerNotFound", err)
	}
	if got := g.ListLayers(); len(got) != 3 {
		t.Fatalf("ListLayers after a rejected registration = %v, want 3 layers", got)
	}
}

func TestAppendBindsCurrentGeneration(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")
	mustAdd(t, g, "/mid", "/base")
	mustAppend(t, g, "/tip", "/mid")

	if got := g.Generation(); got != 2 {
		t.Fatalf("Generation after AppendLayer = %d, want 2", got)
	}
	if stats := g.Stats(); stats.Generations != 2 || stats.Layers != 3 {
		t.Fatalf("Stats after AppendLayer = %+v, want 3 layers at generation 2", stats)
	}
	chain, err := g.Chain("/tip")
	if err != nil {
		t.Fatalf("Chain(/tip) after AppendLayer failed: %v", err)
	}
	if want := []string{"/base", "/mid", "/tip"}; !sameStrings(chain, want) {
		t.Fatalf("Chain(/tip) = %v, want %v", chain, want)
	}

	if err := g.AppendLayer("/late", "/mid"); !errors.Is(err, impl.ErrParentGeneration) {
		t.Fatalf("AppendLayer under an older-generation parent error = %v, want ErrParentGeneration", err)
	}
	if err := g.AddLayer("/root2", "/base"); !errors.Is(err, impl.ErrParentGeneration) {
		t.Fatalf("AddLayer under an older-generation parent error = %v, want ErrParentGeneration", err)
	}
	if got := g.Generation(); got != 2 {
		t.Fatalf("Generation after rejected attaches = %d, want the unchanged 2", got)
	}
	if got := g.ListLayers(); len(got) != 3 {
		t.Fatalf("ListLayers after rejected attaches = %v, want 3 layers", got)
	}

	mustAppend(t, g, "/top", "/tip")
	if got := g.Generation(); got != 3 {
		t.Fatalf("Generation after a second successful append = %d, want 3", got)
	}
	topChain, err := g.Chain("/top")
	if err != nil {
		t.Fatalf("Chain(/top) after a second append failed: %v", err)
	}
	if want := []string{"/base", "/mid", "/tip", "/top"}; !sameStrings(topChain, want) {
		t.Fatalf("Chain(/top) = %v, want %v", topChain, want)
	}
}

func TestAppendRejectsDuplicateMissingAndBlank(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")

	if err := g.AppendLayer("/base", ""); err == nil {
		t.Fatal("AppendLayer with an already registered identity succeeded")
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation after duplicate append = %d, want 1", got)
	}
	if err := g.AppendLayer("/x", "/missing"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("AppendLayer under an unknown parent error = %v, want ErrLayerNotFound", err)
	}
	if err := g.AppendLayer("", "/base"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("AppendLayer with a blank identity error = %v, want ErrLayerNotFound", err)
	}
	if got, want := g.ListLayers(), []string{"/base"}; !sameStrings(got, want) {
		t.Fatalf("ListLayers after rejected appends = %v, want %v", got, want)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate after rejected appends failed: %v", err)
	}
}

func TestAppendCycleKeepsGraphShape(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")
	mustAdd(t, g, "/mid", "/base")
	mustAdd(t, g, "/tip", "/mid")
	before := g.Snapshot()

	if err := g.AppendLayer("/mid", "/tip"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("AppendLayer that would close a cycle error = %v, want ErrCycle", err)
	}
	after := g.Snapshot()
	if after.Generation != before.Generation {
		t.Fatalf("Generation after a rejected cycle = %d, want %d", after.Generation, before.Generation)
	}
	if !sameLayers(after.Layers, before.Layers) {
		t.Fatalf("layers after a rejected cycle = %+v, want the unchanged %+v", after.Layers, before.Layers)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate after a rejected cycle failed: %v", err)
	}
}

func TestChainResolvesBottomToTop(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")
	mustAdd(t, g, "/mid", "/base")
	mustAdd(t, g, "/tip", "/mid")

	first, err := g.Chain("/tip")
	if err != nil {
		t.Fatalf("Chain(/tip) failed: %v", err)
	}
	if want := []string{"/base", "/mid", "/tip"}; !sameStrings(first, want) {
		t.Fatalf("Chain(/tip) = %v, want %v", first, want)
	}
	second, err := g.Chain("/tip")
	if err != nil {
		t.Fatalf("repeated Chain(/tip) failed: %v", err)
	}
	if !sameStrings(second, first) {
		t.Fatalf("repeated Chain(/tip) = %v, want the stable %v", second, first)
	}
	baseChain, err := g.Chain("/base")
	if err != nil {
		t.Fatalf("Chain(/base) failed: %v", err)
	}
	if want := []string{"/base"}; !sameStrings(baseChain, want) {
		t.Fatalf("Chain(/base) = %v, want %v", baseChain, want)
	}

	other := newGraph(t)
	mustAdd(t, other, "/elsewhere", "")
	mustAdd(t, other, "/base", "")
	mustAdd(t, other, "/mid", "/base")
	mustAdd(t, other, "/tip", "/mid")
	otherChain, err := other.Chain("/tip")
	if err != nil {
		t.Fatalf("Chain(/tip) on a graph with a different registration order failed: %v", err)
	}
	if !sameStrings(otherChain, first) {
		t.Fatalf("Chain(/tip) with a different registration order = %v, want %v", otherChain, first)
	}
}

func TestChainRejectsUnknownAndStale(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")
	mustAdd(t, g, "/mid", "/base")

	if _, err := g.Chain("/missing"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("Chain on an unknown layer error = %v, want ErrLayerNotFound", err)
	}
	mustAppend(t, g, "/tip", "/mid")
	if _, err := g.Chain("/mid"); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Chain on a layer from the previous generation error = %v, want ErrStaleGeneration", err)
	}
	chain, err := g.Chain("/tip")
	if err != nil {
		t.Fatalf("Chain(/tip) failed: %v", err)
	}
	if want := []string{"/base", "/mid", "/tip"}; !sameStrings(chain, want) {
		t.Fatalf("Chain(/tip) = %v, want %v", chain, want)
	}
}

func TestOriginResolvesDeepestPrefix(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/lib", "")
	mustAdd(t, g, "/lib/ssl", "/lib")
	mustAdd(t, g, "/app", "")

	cases := []struct {
		pkg  string
		want string
	}{
		{"/lib/ssl/libssl.so.3", "/lib/ssl"},
		{"/lib/libz.so.1", "/lib"},
		{"/lib", "/lib"},
		{"/app/bin/tool", "/app"},
	}
	for _, tc := range cases {
		got, err := g.Origin(tc.pkg)
		if err != nil {
			t.Fatalf("Origin(%q) failed: %v", tc.pkg, err)
		}
		if got != tc.want {
			t.Fatalf("Origin(%q) = %q, want %q", tc.pkg, got, tc.want)
		}
	}

	if _, err := g.Origin("/etc/passwd"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("Origin for a path no layer owns error = %v, want ErrLayerNotFound", err)
	}
	if _, err := g.Origin("/libx/shadow"); !errors.Is(err, impl.ErrLayerNotFound) {
		t.Fatalf("Origin for a sibling path error = %v, want ErrLayerNotFound", err)
	}
}

func TestOriginCacheHitsAndAppendInvalidates(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/lib", "")

	first, err := g.Origin("/lib/libz.so.1")
	if err != nil {
		t.Fatalf("Origin(/lib/libz.so.1) failed: %v", err)
	}
	if first != "/lib" {
		t.Fatalf("Origin(/lib/libz.so.1) = %q, want /lib", first)
	}
	second, err := g.Origin("/lib/libz.so.1")
	if err != nil || second != "/lib" {
		t.Fatalf("repeated Origin(/lib/libz.so.1) = (%q, %v), want /lib", second, err)
	}
	if stats := g.Stats(); stats.CacheHits != 1 {
		t.Fatalf("CacheHits after two identical reads = %d, want 1", stats.CacheHits)
	}

	before := g.Stats().CacheInvalidations
	mustAppend(t, g, "/opt", "/lib")
	after := g.Stats().CacheInvalidations
	if after <= before {
		t.Fatalf("CacheInvalidations after an append = %d, want more than %d", after, before)
	}

	third, err := g.Origin("/lib/libz.so.1")
	if err != nil || third != "/lib" {
		t.Fatalf("Origin after the append = (%q, %v), want the recomputed /lib", third, err)
	}
	if stats := g.Stats(); stats.CacheHits != 1 {
		t.Fatalf("CacheHits after a recomputed read = %d, want the hit count to stay 1", stats.CacheHits)
	}
	if _, err := g.Origin("/lib/libz.so.1"); err != nil {
		t.Fatalf("repeated Origin after the append failed: %v", err)
	}
	if stats := g.Stats(); stats.CacheHits != 2 {
		t.Fatalf("CacheHits after the cached read = %d, want 2", stats.CacheHits)
	}
}

func TestInvalidateCacheForcesRecompute(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/lib", "")
	if _, err := g.Origin("/lib/libz.so.1"); err != nil {
		t.Fatalf("Origin failed: %v", err)
	}
	if _, err := g.Origin("/lib/libz.so.1"); err != nil {
		t.Fatalf("repeated Origin failed: %v", err)
	}
	if stats := g.Stats(); stats.CacheHits != 1 {
		t.Fatalf("CacheHits before invalidation = %d, want 1", stats.CacheHits)
	}

	before := g.Stats().CacheInvalidations
	if err := g.InvalidateCache(); err != nil {
		t.Fatalf("InvalidateCache failed: %v", err)
	}
	if stats := g.Stats(); stats.CacheInvalidations != before+1 {
		t.Fatalf("CacheInvalidations after InvalidateCache = %d, want %d", stats.CacheInvalidations, before+1)
	}

	value, err := g.Origin("/lib/libz.so.1")
	if err != nil || value != "/lib" {
		t.Fatalf("Origin after InvalidateCache = (%q, %v), want the recomputed /lib", value, err)
	}
	if stats := g.Stats(); stats.CacheHits != 1 {
		t.Fatalf("CacheHits after a recomputed read = %d, want 1", stats.CacheHits)
	}
	if _, err := g.Origin("/lib/libz.so.1"); err != nil {
		t.Fatalf("cached Origin after InvalidateCache failed: %v", err)
	}
	if stats := g.Stats(); stats.CacheHits != 2 {
		t.Fatalf("CacheHits after a cached read = %d, want 2", stats.CacheHits)
	}
}

func TestSnapshotRestoreKeepsLayersAndGeneration(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")
	mustAdd(t, g, "/mid", "/base")
	mustAppend(t, g, "/tip", "/mid")
	if got, err := g.Origin("/base/pkg-a"); err != nil || got != "/base" {
		t.Fatalf("Origin(/base/pkg-a) = (%q, %v), want /base", got, err)
	}

	snap := g.Snapshot()
	if snap.Generation != 2 {
		t.Fatalf("snapshot generation = %d, want 2", snap.Generation)
	}
	if len(snap.Layers) != 3 {
		t.Fatalf("snapshot layers = %+v, want three nodes", snap.Layers)
	}
	if got := snap.Origins["/base/pkg-a"]; got != "/base" {
		t.Fatalf("snapshot origin for /base/pkg-a = %q, want /base", got)
	}

	restored := newGraph(t)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Generation(); got != 2 {
		t.Fatalf("restored generation = %d, want 2", got)
	}
	if got, want := restored.ListLayers(), []string{"/base", "/mid", "/tip"}; !sameStrings(got, want) {
		t.Fatalf("restored ListLayers = %v, want %v", got, want)
	}
	chain, err := restored.Chain("/tip")
	if err != nil {
		t.Fatalf("Chain(/tip) after Restore failed: %v", err)
	}
	if want := []string{"/base", "/mid", "/tip"}; !sameStrings(chain, want) {
		t.Fatalf("Chain(/tip) after Restore = %v, want %v", chain, want)
	}
	if stats := restored.Stats(); stats.Layers != 3 {
		t.Fatalf("restored Stats = %+v, want 3 layers", stats)
	}
	if err := restored.Validate(); err != nil {
		t.Fatalf("Validate after Restore failed: %v", err)
	}

	white := newGraph(t)
	marked := impl.Snapshot{
		Generation: 3,
		Layers:     []impl.Layer{{ID: "/white", Generation: 2, White: true}},
	}
	if err := white.Restore(marked); err != nil {
		t.Fatalf("Restore of a snapshot with a whitening mark failed: %v", err)
	}
	whiteSnap := white.Snapshot()
	if len(whiteSnap.Layers) != 1 || !whiteSnap.Layers[0].White {
		t.Fatalf("restored whitening marks = %+v, want the marked layer", whiteSnap.Layers)
	}
}

func TestRestoreRejectsInvalidSnapshots(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")

	bad := []impl.Snapshot{
		{Generation: 0},
		{Generation: 2, Layers: []impl.Layer{{ID: "", Generation: 1}}},
		{Generation: 2, Layers: []impl.Layer{
			{ID: "/a", Generation: 1},
			{ID: "/a", Generation: 2},
		}},
		{Generation: 2, Layers: []impl.Layer{{ID: "/a", Parent: "/missing", Generation: 1}}},
		{Generation: 2, Layers: []impl.Layer{{ID: "/a", Generation: 3}}},
		{Generation: 2, Layers: []impl.Layer{
			{ID: "/a", Parent: "/c", Generation: 1},
			{ID: "/b", Parent: "/a", Generation: 2},
			{ID: "/c", Parent: "/b", Generation: 2},
		}},
		{Generation: 2, Layers: []impl.Layer{
			{ID: "/a", Generation: 2},
			{ID: "/b", Parent: "/a", Generation: 1},
		}},
		{Generation: 2, Layers: []impl.Layer{{ID: "/a", Generation: 1}}, Origins: map[string]string{"pkg-a": "/missing"}},
	}
	for i, snapshot := range bad {
		if err := g.Restore(snapshot); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore of invalid snapshot %d error = %v, want ErrInvalidSnapshot", i, err)
		}
	}

	if got := g.Generation(); got != 1 {
		t.Fatalf("generation after rejected restores = %d, want the unchanged 1", got)
	}
	if got, want := g.ListLayers(), []string{"/base"}; !sameStrings(got, want) {
		t.Fatalf("layers after rejected restores = %v, want %v", got, want)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate after rejected restores failed: %v", err)
	}
}

func TestRestoreRejectsStaleSnapshot(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")
	mustAppend(t, g, "/tip", "/base")
	saved := g.Snapshot()

	mustAppend(t, g, "/top", "/tip")
	if got := g.Generation(); got != 3 {
		t.Fatalf("generation before the stale restore = %d, want 3", got)
	}
	if err := g.Restore(saved); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("Restore of a snapshot from an older generation error = %v, want ErrStaleGeneration", err)
	}
	if got := g.Generation(); got != 3 {
		t.Fatalf("generation after the rejected restore = %d, want the unchanged 3", got)
	}
	if got, want := g.ListLayers(), []string{"/base", "/tip", "/top"}; !sameStrings(got, want) {
		t.Fatalf("layers after the rejected restore = %v, want %v", got, want)
	}
	if _, err := g.Chain("/top"); err != nil {
		t.Fatalf("Chain(/top) after the rejected restore failed: %v", err)
	}
}

func TestAuditRecordsStayWithinLimit(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")
	parent := "/base"
	const total = 20
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("/l%02d", i)
		mustAppend(t, g, id, parent)
		parent = id
	}
	if got := g.Generation(); got != total+1 {
		t.Fatalf("generation after %d appends = %d, want %d", total, got, total+1)
	}

	snap := g.Snapshot()
	if len(snap.Audits) == 0 {
		t.Fatal("snapshot carries no audit records after appends")
	}
	if len(snap.Audits) >= total {
		t.Fatalf("audit records = %d, want a capped window smaller than %d", len(snap.Audits), total)
	}
	first := snap.Audits[0].Seq
	if first <= 1 {
		t.Fatalf("first retained audit sequence = %d, want the oldest record dropped", first)
	}
	for i, record := range snap.Audits {
		if record.Seq != first+i {
			t.Fatalf("audit record %d sequence = %d, want %d", i, record.Seq, first+i)
		}
		if record.Generation != record.Seq+1 {
			t.Fatalf("audit record %d generation = %d, want %d", i, record.Generation, record.Seq+1)
		}
		if record.Kind != impl.AuditAppend {
			t.Fatalf("audit record %d kind = %q, want %q", i, record.Kind, impl.AuditAppend)
		}
	}
	last := snap.Audits[len(snap.Audits)-1]
	if last.Seq != total || last.LayerID != "/l19" {
		t.Fatalf("last audit record = %+v, want the newest append /l19 at sequence %d", last, total)
	}
}

func TestValidateAndStatsAgree(t *testing.T) {
	g := newGraph(t)
	stats := g.Stats()
	if stats.Layers != 0 || stats.Generations != 1 || stats.CacheHits != 0 || stats.CacheInvalidations != 0 {
		t.Fatalf("Stats of a fresh graph = %+v, want zero layers and activity at generation 1", stats)
	}

	mustAdd(t, g, "/a", "")
	mustAdd(t, g, "/b", "/a")
	stats = g.Stats()
	if stats.Layers != 2 || stats.Generations != 1 || stats.CacheInvalidations != 2 {
		t.Fatalf("Stats after two registrations = %+v, want 2 layers, 2 invalidations", stats)
	}
	if got, err := g.Origin("/a/one"); err != nil || got != "/a" {
		t.Fatalf("Origin(/a/one) = (%q, %v), want /a", got, err)
	}
	if got, err := g.Origin("/a/one"); err != nil || got != "/a" {
		t.Fatalf("repeated Origin(/a/one) = (%q, %v), want /a", got, err)
	}
	stats = g.Stats()
	if stats.CacheHits != 1 {
		t.Fatalf("Stats after two identical reads = %+v, want 1 cache hit", stats)
	}

	mustAppend(t, g, "/c", "/b")
	stats = g.Stats()
	if stats.Layers != 3 || stats.Generations != 2 || stats.CacheHits != 1 || stats.CacheInvalidations != 3 {
		t.Fatalf("Stats after the append = %+v, want 3 layers, generation 2, 3 invalidations", stats)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate after the append failed: %v", err)
	}
	if err := g.InvalidateCache(); err != nil {
		t.Fatalf("InvalidateCache failed: %v", err)
	}
	if stats := g.Stats(); stats.CacheInvalidations != 4 {
		t.Fatalf("Stats after InvalidateCache = %+v, want 4 invalidations", stats)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate after InvalidateCache failed: %v", err)
	}
}

func TestConcurrentAppendsBindSingleGeneration(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "/base", "")

	const workers = 8
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs <- g.AppendLayer(fmt.Sprintf("/w%d", i), "/base")
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)

	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrParentGeneration):
		default:
			t.Fatalf("unexpected append error: %v", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted appends = %d, want exactly 1", accepted)
	}
	if got := g.Generation(); got != 2 {
		t.Fatalf("generation after concurrent appends = %d, want 2", got)
	}
	if got := g.ListLayers(); len(got) != 2 {
		t.Fatalf("layers after concurrent appends = %v, want the base and one accepted layer", got)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("Validate after concurrent appends failed: %v", err)
	}
}
