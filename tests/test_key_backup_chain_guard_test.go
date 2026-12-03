package task

import (
	"errors"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-11"
)

func newChainGuard(t *testing.T) *impl.KeyBackupChainGuard {
	t.Helper()
	g := impl.NewKeyBackupChainGuard()
	if g == nil {
		t.Fatal("NewKeyBackupChainGuard returned nil")
	}
	return g
}

func addRoot(t *testing.T, g *impl.KeyBackupChainGuard, manifestID string) {
	t.Helper()
	if err := g.AddRoot(manifestID); err != nil {
		t.Fatalf("AddRoot(%q) failed: %v", manifestID, err)
	}
}

func addIncremental(t *testing.T, g *impl.KeyBackupChainGuard, manifestID, parentID string, entries []impl.Entry) {
	t.Helper()
	if err := g.AddIncremental(manifestID, parentID, entries); err != nil {
		t.Fatalf("AddIncremental(%q, %q, %d entries) failed: %v", manifestID, parentID, len(entries), err)
	}
}

func sealManifest(t *testing.T, g *impl.KeyBackupChainGuard, manifestID string) {
	t.Helper()
	if err := g.Seal(manifestID); err != nil {
		t.Fatalf("Seal(%q) failed: %v", manifestID, err)
	}
}

func keyEntry(keyID, version, digest, tenant string) impl.Entry {
	return impl.Entry{KeyID: keyID, Version: version, Digest: digest, Tenant: tenant}
}

func manifestSlot(t *testing.T, snapshot impl.Snapshot, manifestID string) int {
	t.Helper()
	for i, view := range snapshot.Manifests {
		if view.ID == manifestID {
			return i
		}
	}
	t.Fatalf("snapshot carries no manifest %q", manifestID)
	return -1
}

func TestAddRootRegistersExplicitRootOnce(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	if err := g.AddRoot("root-main"); err != nil {
		t.Fatalf("repeated AddRoot error = %v, want nil", err)
	}
	if err := g.AddRoot(""); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("AddRoot with a blank number error = %v, want ErrInvalidManifest", err)
	}

	stats := g.Stats()
	if stats.Manifests != 1 || stats.Roots != 1 || stats.Depth != 1 {
		t.Fatalf("Stats = %+v, want one manifest, one root and depth 1", stats)
	}
	chain, err := g.ResolveChain("root-main")
	if err != nil {
		t.Fatalf("ResolveChain(root-main) failed: %v", err)
	}
	if len(chain) != 1 || chain[0] != "root-main" {
		t.Fatalf("chain = %v, want [root-main]", chain)
	}
}

func TestAddIncrementalRequiresKnownParent(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	entries := []impl.Entry{keyEntry("key-1", "v1", "d1", "tenant-a")}

	if err := g.AddIncremental("inc-one", "missing-parent", entries); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("AddIncremental on an unknown parent error = %v, want ErrChainBroken", err)
	}
	if err := g.AddIncremental("", "root-main", entries); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("AddIncremental with a blank manifest number error = %v, want ErrInvalidManifest", err)
	}
	if err := g.AddIncremental("inc-one", "", entries); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("AddIncremental with a blank parent number error = %v, want ErrInvalidManifest", err)
	}
	addIncremental(t, g, "inc-one", "root-main", entries)

	if stats := g.Stats(); stats.Manifests != 2 || stats.Depth != 2 {
		t.Fatalf("Stats = %+v, want two manifests at depth 2", stats)
	}
	chain, err := g.ResolveChain("inc-one")
	if err != nil {
		t.Fatalf("ResolveChain(inc-one) failed: %v", err)
	}
	if !reflect.DeepEqual(chain, []string{"root-main", "inc-one"}) {
		t.Fatalf("chain = %v, want [root-main inc-one]", chain)
	}
}

func TestAddIncrementalRejectsBlankEntryFields(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	badSets := [][]impl.Entry{
		{keyEntry("", "v1", "d1", "")},
		{keyEntry("key-1", "", "d1", "tenant-a")},
		{keyEntry("key-1", "v1", "d1", "")},
	}
	for _, entries := range badSets {
		if err := g.AddIncremental("inc-one", "root-main", entries); !errors.Is(err, impl.ErrInvalidManifest) {
			t.Fatalf("AddIncremental(%+v) error = %v, want ErrInvalidManifest", entries, err)
		}
	}
	if stats := g.Stats(); stats.Manifests != 1 {
		t.Fatalf("Stats = %+v, want the rejected entries to leave one manifest", stats)
	}
}

func TestAddIncrementalRepeatIsIdempotentOrConflicts(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	first := []impl.Entry{keyEntry("key-1", "v1", "digest-1", "tenant-a")}
	addIncremental(t, g, "inc-one", "root-main", first)
	addIncremental(t, g, "inc-one", "root-main", []impl.Entry{keyEntry("key-1", "v1", "digest-1", "tenant-a")})

	if stats := g.Stats(); stats.Manifests != 2 || stats.Conflicts != 0 {
		t.Fatalf("Stats after an identical repeat = %+v, want two manifests and no conflict", stats)
	}

	changed := []impl.Entry{keyEntry("key-1", "v1", "digest-2", "tenant-a")}
	if err := g.AddIncremental("inc-one", "root-main", changed); !errors.Is(err, impl.ErrManifestConflict) {
		t.Fatalf("AddIncremental with changed content error = %v, want ErrManifestConflict", err)
	}
	if stats := g.Stats(); stats.Manifests != 2 || stats.Conflicts != 1 {
		t.Fatalf("Stats after a conflicting repeat = %+v, want two manifests and one conflict", stats)
	}

	sealManifest(t, g, "root-main")
	sealManifest(t, g, "inc-one")
	restored, err := g.Restore("inc-one")
	if err != nil {
		t.Fatalf("Restore failed after the conflicting repeat: %v", err)
	}
	if len(restored) != 1 || restored[0].Digest != "digest-1" {
		t.Fatalf("restored entries = %+v, want the recorded digest-1 entry", restored)
	}
}

func TestSealIsIdempotentAndRestoreNeedsSealedChain(t *testing.T) {
	g := newChainGuard(t)
	if err := g.Seal("unknown"); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Seal of an unknown manifest error = %v, want ErrInvalidManifest", err)
	}
	addRoot(t, g, "root-main")
	addIncremental(t, g, "inc-one", "root-main", []impl.Entry{keyEntry("key-1", "v1", "d1", "tenant-a")})
	sealManifest(t, g, "root-main")
	sealManifest(t, g, "root-main")

	chain, err := g.ResolveChain("inc-one")
	if err != nil {
		t.Fatalf("ResolveChain on an unsealed chain failed: %v", err)
	}
	if !reflect.DeepEqual(chain, []string{"root-main", "inc-one"}) {
		t.Fatalf("chain = %v, want [root-main inc-one]", chain)
	}
	if _, err := g.Restore("inc-one"); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Restore of an unsealed chain error = %v, want ErrInvalidManifest", err)
	}

	sealManifest(t, g, "inc-one")
	sealManifest(t, g, "inc-one")
	restored, err := g.Restore("inc-one")
	if err != nil {
		t.Fatalf("Restore of the sealed chain failed: %v", err)
	}
	if len(restored) != 1 || restored[0].KeyID != "key-1" {
		t.Fatalf("restored entries = %+v, want the key-1 entry", restored)
	}
}

func TestResolveChainReturnsRootToLeafOrder(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{keyEntry("key-1", "v1", "d1", "tenant-a")})
	addIncremental(t, g, "leaf-one", "mid-one", []impl.Entry{keyEntry("key-2", "v1", "d2", "tenant-a")})

	chain, err := g.ResolveChain("leaf-one")
	if err != nil {
		t.Fatalf("ResolveChain(leaf-one) failed: %v", err)
	}
	if !reflect.DeepEqual(chain, []string{"root-main", "mid-one", "leaf-one"}) {
		t.Fatalf("chain = %v, want [root-main mid-one leaf-one]", chain)
	}
	mid, err := g.ResolveChain("mid-one")
	if err != nil {
		t.Fatalf("ResolveChain(mid-one) failed: %v", err)
	}
	if !reflect.DeepEqual(mid, []string{"root-main", "mid-one"}) {
		t.Fatalf("chain = %v, want [root-main mid-one]", mid)
	}
	if _, err := g.ResolveChain("nope"); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("ResolveChain of an unknown leaf error = %v, want ErrInvalidManifest", err)
	}
	if _, err := g.ResolveChain(""); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("ResolveChain of a blank leaf error = %v, want ErrInvalidManifest", err)
	}
}

func TestResolveChainReportsBrokenLevel(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{keyEntry("key-1", "v1", "d1", "tenant-a")})
	addIncremental(t, g, "leaf-one", "mid-one", []impl.Entry{keyEntry("key-2", "v1", "d2", "tenant-a")})
	snapshot, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	slot := manifestSlot(t, snapshot, "mid-one")
	snapshot.Manifests = append(snapshot.Manifests[:slot], snapshot.Manifests[slot+1:]...)
	delete(snapshot.Entries, "mid-one")

	gapped := newChainGuard(t)
	if err := gapped.RestoreState(snapshot); err != nil {
		t.Fatalf("RestoreState of a snapshot with a missing level failed: %v", err)
	}
	if _, err := gapped.ResolveChain("leaf-one"); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("ResolveChain over a missing level error = %v, want ErrChainBroken", err)
	}
	if _, err := gapped.Restore("leaf-one"); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("Restore over a missing level error = %v, want ErrChainBroken", err)
	}

	found := false
	for _, event := range gapped.AuditEvents() {
		if event.Kind == impl.AuditChainBroken && event.Manifest == "leaf-one" && event.Reason != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit events = %+v, want a chain_broken event for leaf-one with a reason", gapped.AuditEvents())
	}
}

func TestResolveChainReportsCycle(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{keyEntry("key-1", "v1", "d1", "tenant-a")})
	addIncremental(t, g, "leaf-one", "mid-one", []impl.Entry{keyEntry("key-2", "v1", "d2", "tenant-a")})
	snapshot, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	slot := manifestSlot(t, snapshot, "root-main")
	snapshot.Manifests[slot].Parent = "leaf-one"
	snapshot.Manifests[slot].Root = false
	snapshot.Roots = nil

	looped := newChainGuard(t)
	if err := looped.RestoreState(snapshot); err != nil {
		t.Fatalf("RestoreState of a snapshot with a looped parent link failed: %v", err)
	}
	if _, err := looped.ResolveChain("leaf-one"); !errors.Is(err, impl.ErrChainCycle) {
		t.Fatalf("ResolveChain over a looped parent link error = %v, want ErrChainCycle", err)
	}

	found := false
	for _, event := range looped.AuditEvents() {
		if event.Kind == impl.AuditChainCycle && event.Manifest == "leaf-one" && event.Reason != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit events = %+v, want a chain_cycle event for leaf-one with a reason", looped.AuditEvents())
	}
}

func TestRestoreMergesEntriesInChainOrder(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{
		keyEntry("key-1", "v1", "d1", "tenant-a"),
		keyEntry("key-2", "v1", "d2", "tenant-a"),
	})
	addIncremental(t, g, "leaf-one", "mid-one", []impl.Entry{
		keyEntry("key-3", "v1", "d3", "tenant-a"),
	})
	sealManifest(t, g, "root-main")
	sealManifest(t, g, "mid-one")
	sealManifest(t, g, "leaf-one")

	restored, err := g.Restore("leaf-one")
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	want := []impl.Entry{
		keyEntry("key-1", "v1", "d1", "tenant-a"),
		keyEntry("key-2", "v1", "d2", "tenant-a"),
		keyEntry("key-3", "v1", "d3", "tenant-a"),
	}
	if !reflect.DeepEqual(restored, want) {
		t.Fatalf("restored entries = %+v, want %+v", restored, want)
	}
	stats := g.Stats()
	if stats.Manifests != 3 || stats.Roots != 1 || stats.Depth != 3 || stats.Conflicts != 0 {
		t.Fatalf("Stats = %+v, want three manifests, one root, depth 3 and no conflict", stats)
	}
}

func TestAddIncrementalRejectsCrossTenantChain(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{keyEntry("key-1", "v1", "d1", "tenant-a")})

	otherTenant := []impl.Entry{keyEntry("key-2", "v1", "d2", "tenant-b")}
	if err := g.AddIncremental("leaf-one", "mid-one", otherTenant); !errors.Is(err, impl.ErrManifestConflict) {
		t.Fatalf("AddIncremental with a foreign tenant error = %v, want ErrManifestConflict", err)
	}
	mixed := []impl.Entry{
		keyEntry("key-2", "v1", "d2", "tenant-a"),
		keyEntry("key-3", "v1", "d3", "tenant-b"),
	}
	if err := g.AddIncremental("leaf-one", "mid-one", mixed); !errors.Is(err, impl.ErrManifestConflict) {
		t.Fatalf("AddIncremental with mixed tenants error = %v, want ErrManifestConflict", err)
	}
	stats := g.Stats()
	if stats.Manifests != 2 || stats.Conflicts != 2 {
		t.Fatalf("Stats = %+v, want two manifests and two conflicts", stats)
	}
}

func TestRestoreRejectsVersionDigestConflict(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{keyEntry("key-1", "v1", "d1", "tenant-a")})
	addIncremental(t, g, "leaf-one", "mid-one", []impl.Entry{
		keyEntry("key-2", "v1", "d2", "tenant-a"),
		keyEntry("key-1", "v1", "d9", "tenant-a"),
	})
	sealManifest(t, g, "root-main")
	sealManifest(t, g, "mid-one")
	sealManifest(t, g, "leaf-one")

	before := len(g.AuditEvents())
	if _, err := g.Restore("leaf-one"); !errors.Is(err, impl.ErrVersionConflict) {
		t.Fatalf("Restore with a clashing key version error = %v, want ErrVersionConflict", err)
	}
	events := g.AuditEvents()
	if len(events) != before+1 {
		t.Fatalf("audit events = %d, want %d after one refusal", len(events), before+1)
	}
	last := events[len(events)-1]
	if last.Kind != impl.AuditVersionConflict || last.Manifest != "leaf-one" || last.Reason == "" {
		t.Fatalf("last audit event = %+v, want a version_conflict event for leaf-one with a reason", last)
	}
	if stats := g.Stats(); stats.Conflicts != 1 {
		t.Fatalf("Stats = %+v, want one conflict after the refused restore", stats)
	}
}

func TestRestoreIsIdempotentForSameLeaf(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{
		keyEntry("key-1", "v1", "d1", "tenant-a"),
		keyEntry("key-2", "v1", "d2", "tenant-a"),
	})
	addIncremental(t, g, "leaf-one", "mid-one", []impl.Entry{keyEntry("key-3", "v1", "d3", "tenant-a")})
	sealManifest(t, g, "root-main")
	sealManifest(t, g, "mid-one")
	sealManifest(t, g, "leaf-one")

	first, err := g.Restore("leaf-one")
	if err != nil {
		t.Fatalf("first Restore failed: %v", err)
	}
	second, err := g.Restore("leaf-one")
	if err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("second restore = %+v, want the first result %+v", second, first)
	}
	if stats := g.Stats(); stats.Conflicts != 0 {
		t.Fatalf("Stats = %+v, want a repeated restore to add no conflict", stats)
	}

	second[0].Digest = "mutated-by-caller"
	third, err := g.Restore("leaf-one")
	if err != nil {
		t.Fatalf("third Restore failed: %v", err)
	}
	if third[0].Digest != "d1" {
		t.Fatalf("third restore starts with digest %q, want the recorded d1", third[0].Digest)
	}
}

func TestSnapshotRestoreStateRoundTrip(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{keyEntry("key-1", "v1", "d1", "tenant-a")})
	addIncremental(t, g, "leaf-one", "mid-one", []impl.Entry{keyEntry("key-2", "v1", "d2", "tenant-a")})
	sealManifest(t, g, "root-main")
	sealManifest(t, g, "mid-one")
	sealManifest(t, g, "leaf-one")
	source, err := g.Restore("leaf-one")
	if err != nil {
		t.Fatalf("Restore on the source guard failed: %v", err)
	}

	snapshot, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snapshot.Manifests) != 3 || len(snapshot.Roots) != 1 {
		t.Fatalf("snapshot = %+v, want three manifests and one root", snapshot)
	}

	restored := newChainGuard(t)
	if err := restored.RestoreState(snapshot); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	chain, err := restored.ResolveChain("leaf-one")
	if err != nil {
		t.Fatalf("ResolveChain after RestoreState failed: %v", err)
	}
	if !reflect.DeepEqual(chain, []string{"root-main", "mid-one", "leaf-one"}) {
		t.Fatalf("chain after RestoreState = %v, want [root-main mid-one leaf-one]", chain)
	}
	target, err := restored.Restore("leaf-one")
	if err != nil {
		t.Fatalf("Restore after RestoreState failed: %v", err)
	}
	if !reflect.DeepEqual(target, source) {
		t.Fatalf("restored entries = %+v, want %+v", target, source)
	}
	want, got := g.Stats(), restored.Stats()
	if want.Manifests != got.Manifests || want.Roots != got.Roots || want.Depth != got.Depth {
		t.Fatalf("restored Stats = %+v, want the source counts %+v", got, want)
	}

	broken, err := g.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot failed: %v", err)
	}
	broken.Manifests[0].ID = ""
	if err := restored.RestoreState(broken); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("RestoreState of a structurally broken snapshot error = %v, want ErrInvalidManifest", err)
	}
	after, err := restored.Restore("leaf-one")
	if err != nil {
		t.Fatalf("Restore after a refused RestoreState failed: %v", err)
	}
	if !reflect.DeepEqual(after, source) {
		t.Fatalf("entries after a refused RestoreState = %+v, want %+v", after, source)
	}
}

func TestVerifyLinkReportsDigestMismatch(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{keyEntry("key-1", "v1", "d1", "tenant-a")})
	addIncremental(t, g, "leaf-one", "mid-one", []impl.Entry{keyEntry("key-2", "v1", "d2", "tenant-a")})
	sealManifest(t, g, "root-main")
	sealManifest(t, g, "mid-one")
	sealManifest(t, g, "leaf-one")

	if err := g.VerifyLink("leaf-one"); err != nil {
		t.Fatalf("VerifyLink on an intact chain failed: %v", err)
	}
	if err := g.VerifyLink("nope"); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("VerifyLink of an unknown manifest error = %v, want ErrInvalidManifest", err)
	}

	snapshot, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	slot := manifestSlot(t, snapshot, "leaf-one")
	snapshot.Manifests[slot].ParentDigest = "digest-does-not-link"

	tampered := newChainGuard(t)
	if err := tampered.RestoreState(snapshot); err != nil {
		t.Fatalf("RestoreState of a snapshot with a stale parent link failed: %v", err)
	}
	if err := tampered.VerifyLink("leaf-one"); !errors.Is(err, impl.ErrManifestDigestMismatch) {
		t.Fatalf("VerifyLink over a stale parent link error = %v, want ErrManifestDigestMismatch", err)
	}
	if _, err := tampered.Restore("leaf-one"); !errors.Is(err, impl.ErrManifestDigestMismatch) {
		t.Fatalf("Restore over a stale parent link error = %v, want ErrManifestDigestMismatch", err)
	}
	found := false
	for _, event := range tampered.AuditEvents() {
		if event.Kind == impl.AuditDigestMismatch && event.Manifest == "leaf-one" && event.Reason != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit events = %+v, want a digest_mismatch event for leaf-one with a reason", tampered.AuditEvents())
	}
}

func TestConcurrentRestoreMatchesSingleRestore(t *testing.T) {
	g := newChainGuard(t)
	addRoot(t, g, "root-main")
	addIncremental(t, g, "mid-one", "root-main", []impl.Entry{
		keyEntry("key-1", "v1", "d1", "tenant-a"),
		keyEntry("key-2", "v1", "d2", "tenant-a"),
	})
	addIncremental(t, g, "leaf-one", "mid-one", []impl.Entry{keyEntry("key-3", "v1", "d3", "tenant-a")})
	sealManifest(t, g, "root-main")
	sealManifest(t, g, "mid-one")
	sealManifest(t, g, "leaf-one")
	want, err := g.Restore("leaf-one")
	if err != nil {
		t.Fatalf("baseline Restore failed: %v", err)
	}

	const readers = 8
	start := make(chan struct{})
	results := make([][]impl.Entry, readers)
	failures := make([]error, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			<-start
			results[slot], failures[slot] = g.Restore("leaf-one")
			runtime.Gosched()
		}(i)
	}
	var writers sync.WaitGroup
	var writerErr error
	writers.Add(1)
	go func() {
		defer writers.Done()
		<-start
		if err := g.AddRoot("root-side"); err != nil {
			writerErr = err
			return
		}
		if err := g.AddIncremental("side-one", "root-side", []impl.Entry{keyEntry("key-9", "v1", "d9", "tenant-b")}); err != nil {
			writerErr = err
			return
		}
		if err := g.Seal("side-one"); err != nil {
			writerErr = err
		}
	}()
	close(start)
	wg.Wait()
	writers.Wait()
	if writerErr != nil {
		t.Fatalf("concurrent writer failed: %v", writerErr)
	}

	for i := 0; i < readers; i++ {
		if failures[i] != nil {
			t.Fatalf("concurrent operation %d failed: %v", i, failures[i])
		}
		if !reflect.DeepEqual(results[i], want) {
			t.Fatalf("concurrent restore %d = %+v, want %+v", i, results[i], want)
		}
	}
	stats := g.Stats()
	if stats.Manifests != 5 || stats.Depth != 3 {
		t.Fatalf("Stats = %+v, want five manifests at depth 3", stats)
	}
}
