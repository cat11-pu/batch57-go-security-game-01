package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-03"
)

func newGuard(t *testing.T) *impl.TenantCacheReplicaGuard {
	t.Helper()
	g := impl.NewTenantCacheReplicaGuard("cluster-target")
	if g == nil {
		t.Fatal("NewTenantCacheReplicaGuard returned nil")
	}
	return g
}

func cacheEntry(key, value string) impl.CacheEntry {
	return impl.CacheEntry{Key: key, Value: value}
}

func seedReplica(t *testing.T, g *impl.TenantCacheReplicaGuard, replicaID, sourceCluster, tenant string, epoch, seq uint64, entries ...impl.CacheEntry) impl.ReplicaEnvelope {
	t.Helper()
	env := impl.NewReplicaEnvelope(replicaID, sourceCluster, tenant, epoch, seq, entries)
	if err := g.Replicate(env); err != nil {
		t.Fatalf("Replicate(%q) failed: %v", replicaID, err)
	}
	if err := g.Admit(replicaID); err != nil {
		t.Fatalf("Admit(%q) failed: %v", replicaID, err)
	}
	return env
}

func mustGet(t *testing.T, g *impl.TenantCacheReplicaGuard, tenant, key, want string) {
	t.Helper()
	value, err := g.Get(tenant, key)
	if err != nil {
		t.Fatalf("Get(%q, %q) failed: %v", tenant, key, err)
	}
	if value != want {
		t.Fatalf("Get(%q, %q) = %q, want %q", tenant, key, value, want)
	}
}

func TestReplicateRequiresEnvelopeIdentity(t *testing.T) {
	g := newGuard(t)
	cases := []impl.ReplicaEnvelope{
		{ReplicaID: "", SourceCluster: "cluster-east", Tenant: "acme", Epoch: 2, Digest: "digest", Entries: []impl.CacheEntry{cacheEntry("config", "v")}},
		{ReplicaID: "r1", SourceCluster: "", Tenant: "acme", Epoch: 2, Digest: "digest", Entries: []impl.CacheEntry{cacheEntry("config", "v")}},
		{ReplicaID: "r1", SourceCluster: "cluster-east", Tenant: "", Epoch: 2, Digest: "digest", Entries: []impl.CacheEntry{cacheEntry("config", "v")}},
		{ReplicaID: "r1", SourceCluster: "cluster-east", Tenant: "acme", Epoch: 0, Digest: "digest", Entries: []impl.CacheEntry{cacheEntry("config", "v")}},
		{ReplicaID: "r1", SourceCluster: "cluster-east", Tenant: "acme", Epoch: 2, Digest: "", Entries: []impl.CacheEntry{cacheEntry("config", "v")}},
	}
	for i, env := range cases {
		if err := g.Replicate(env); !errors.Is(err, impl.ErrOwnershipMismatch) {
			t.Fatalf("case %d Replicate error = %v, want ErrOwnershipMismatch", i, err)
		}
	}
	if value, err := g.Get("acme", "config"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get after rejected envelopes = (%q, %v), want ErrKeyNotFound", value, err)
	}
	if stats := g.Stats(); stats.Replicas != 0 || stats.Admitted != 0 {
		t.Fatalf("Stats after rejected envelopes = %+v, want no replicas", stats)
	}
}

func TestAdmitRejectsTamperedEnvelope(t *testing.T) {
	g := newGuard(t)
	env := impl.NewReplicaEnvelope("r1", "cluster-east", "acme", 2, 4, []impl.CacheEntry{cacheEntry("session", "alpha")})
	env.Tenant = "globex"
	if err := g.Replicate(env); err != nil {
		t.Fatalf("Replicate of the staged envelope failed: %v", err)
	}
	if err := g.Admit("r1"); !errors.Is(err, impl.ErrOwnershipMismatch) {
		t.Fatalf("Admit of the tampered envelope error = %v, want ErrOwnershipMismatch", err)
	}
	if value, err := g.Get("acme", "session"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get under the original tenant after a tampered Admit = (%q, %v), want ErrKeyNotFound", value, err)
	}
	if value, err := g.Get("globex", "session"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get under the rewritten tenant after a tampered Admit = (%q, %v), want ErrKeyNotFound", value, err)
	}
	if stats := g.Stats(); stats.Admitted != 0 || stats.Replicas != 0 {
		t.Fatalf("Stats after a tampered Admit = %+v, want no admitted replicas", stats)
	}
}

func TestAdmitIsIdempotentAndRejectsSecondEnvelope(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r1", "cluster-east", "acme", 2, 4, cacheEntry("token", "v1"))
	if err := g.Admit("r1"); err != nil {
		t.Fatalf("repeated Admit failed: %v", err)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Entries != 1 {
		t.Fatalf("Stats after repeated Admit = %+v, want one admitted copy with one entry", stats)
	}
	other := impl.NewReplicaEnvelope("r1", "cluster-east", "globex", 2, 4, []impl.CacheEntry{cacheEntry("token", "v1")})
	if err := g.Replicate(other); !errors.Is(err, impl.ErrAdmitConflict) {
		t.Fatalf("Replicate of a second envelope for the same copy error = %v, want ErrAdmitConflict", err)
	}
	mustGet(t, g, "acme", "token", "v1")
	if value, err := g.Get("globex", "token"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get under the conflicting tenant = (%q, %v), want ErrKeyNotFound", value, err)
	}
}

func TestAdmitBindsPartitionBeforeEntriesAreReadable(t *testing.T) {
	g := newGuard(t)
	env := impl.NewReplicaEnvelope("r1", "cluster-east", "acme", 2, 4, []impl.CacheEntry{cacheEntry("first", "one")})
	if err := g.Replicate(env); err != nil {
		t.Fatalf("Replicate failed: %v", err)
	}
	if value, err := g.Get("acme", "first"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get before Admit = (%q, %v), want ErrKeyNotFound", value, err)
	}
	if err := g.Admit("r1"); err != nil {
		t.Fatalf("Admit failed: %v", err)
	}
	mustGet(t, g, "acme", "first", "one")
	next := impl.NewReplicaEnvelope("r1", "cluster-east", "acme", 2, 5, []impl.CacheEntry{cacheEntry("second", "two")})
	if err := g.Replicate(next); err != nil {
		t.Fatalf("incremental Replicate failed: %v", err)
	}
	mustGet(t, g, "acme", "first", "one")
	mustGet(t, g, "acme", "second", "two")
	if stats := g.Stats(); stats.Replicas != 1 || stats.Admitted != 1 || stats.Entries != 2 {
		t.Fatalf("Stats after incremental replication = %+v, want one admitted copy with two entries", stats)
	}
}

func TestGetKeepsTenantPartitionsApart(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r-alpha", "cluster-east", "tenant-alpha", 3, 6,
		cacheEntry("shared", "alpha-value"),
		cacheEntry("alpha-only", "a1"),
		cacheEntry("alpha-extra", "a2"),
	)
	seedReplica(t, g, "r-beta", "cluster-east", "tenant-beta", 3, 6,
		cacheEntry("shared", "beta-value"),
		cacheEntry("beta-only", "b1"),
	)
	mustGet(t, g, "tenant-alpha", "shared", "alpha-value")
	mustGet(t, g, "tenant-beta", "shared", "beta-value")
	mustGet(t, g, "tenant-alpha", "alpha-extra", "a2")
	mustGet(t, g, "tenant-beta", "beta-only", "b1")
	if value, err := g.Get("tenant-beta", "alpha-only"); !errors.Is(err, impl.ErrTenantMismatch) || value != "" {
		t.Fatalf("Get of another tenant's key = (%q, %v), want ErrTenantMismatch", value, err)
	}
	if value, err := g.Get("tenant-alpha", "beta-only"); !errors.Is(err, impl.ErrTenantMismatch) || value != "" {
		t.Fatalf("Get of another tenant's key from the first partition = (%q, %v), want ErrTenantMismatch", value, err)
	}
}

func TestLaggingReplicaDoesNotServeStaleEntry(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r1", "cluster-east", "acme", 2, 3, cacheEntry("config", "v3"))
	if err := g.SetWatermark("acme", 5); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}
	if value, err := g.Get("acme", "config"); !errors.Is(err, impl.ErrReplicaLagging) || value != "" {
		t.Fatalf("Get on a lagging copy = (%q, %v), want ErrReplicaLagging", value, err)
	}
	if value, err := g.Get("acme", "missing"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get of an unknown key on a lagging copy = (%q, %v), want ErrKeyNotFound", value, err)
	}
	if err := g.SetWatermark("acme", 3); err != nil {
		t.Fatalf("SetWatermark after catch-up failed: %v", err)
	}
	mustGet(t, g, "acme", "config", "v3")
}

func TestWatermarkIsScopedToOneTenant(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r-acme", "cluster-east", "acme", 2, 3, cacheEntry("config", "acme-3"))
	seedReplica(t, g, "r-globex", "cluster-east", "globex", 2, 2, cacheEntry("config", "globex-2"))
	if err := g.SetWatermark("acme", 9); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}
	if value, err := g.Get("acme", "config"); !errors.Is(err, impl.ErrReplicaLagging) || value != "" {
		t.Fatalf("Get on the lagging tenant = (%q, %v), want ErrReplicaLagging", value, err)
	}
	mustGet(t, g, "globex", "config", "globex-2")
	if stats := g.Stats(); stats.Admitted != 2 || stats.ReadOnly != 1 {
		t.Fatalf("Stats after a tenant watermark = %+v, want two admitted copies and one read only", stats)
	}
}

func TestReadOnlyReplicaRejectsNewEntries(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r-acme", "cluster-east", "acme", 2, 3, cacheEntry("config", "v3"))
	seedReplica(t, g, "r-globex", "cluster-east", "globex", 2, 5, cacheEntry("flags", "f5"))
	if err := g.SetWatermark("acme", 6); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}
	blocked := impl.NewReplicaEnvelope("r-acme", "cluster-east", "acme", 2, 7, []impl.CacheEntry{cacheEntry("fresh", "v7")})
	if err := g.Replicate(blocked); !errors.Is(err, impl.ErrReplicaReadOnly) {
		t.Fatalf("Replicate on a read only copy error = %v, want ErrReplicaReadOnly", err)
	}
	proof := impl.EpochProof{ReplicaID: "r-globex", SourceCluster: "cluster-east", Tenant: "globex", Epoch: 2}
	if err := g.Promote("r-globex", proof); err != nil {
		t.Fatalf("Promote of another tenant's copy failed: %v", err)
	}
	if err := g.Replicate(blocked); !errors.Is(err, impl.ErrReplicaReadOnly) {
		t.Fatalf("Replicate after an unrelated Promote error = %v, want ErrReplicaReadOnly", err)
	}
	if value, err := g.Get("acme", "config"); !errors.Is(err, impl.ErrReplicaLagging) || value != "" {
		t.Fatalf("Get on the read only copy = (%q, %v), want ErrReplicaLagging", value, err)
	}
	if err := g.SetWatermark("acme", 3); err != nil {
		t.Fatalf("SetWatermark after catch-up failed: %v", err)
	}
	if err := g.Replicate(blocked); err != nil {
		t.Fatalf("Replicate after the watermark caught up failed: %v", err)
	}
	mustGet(t, g, "acme", "fresh", "v7")
}

func TestPromoteRequiresMatchingEpochProof(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r1", "cluster-east", "acme", 3, 5, cacheEntry("config", "v5"))
	if err := g.Promote("missing", impl.EpochProof{ReplicaID: "missing", SourceCluster: "cluster-east", Tenant: "acme", Epoch: 3}); !errors.Is(err, impl.ErrOwnershipMismatch) {
		t.Fatalf("Promote of an unknown copy error = %v, want ErrOwnershipMismatch", err)
	}
	if err := g.Promote("r1", impl.EpochProof{ReplicaID: "r1", SourceCluster: "cluster-east", Tenant: "acme", Epoch: 2}); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("Promote with an older epoch proof error = %v, want ErrEpochStale", err)
	}
	if err := g.Promote("r1", impl.EpochProof{ReplicaID: "r1", SourceCluster: "cluster-east", Tenant: "globex", Epoch: 3}); !errors.Is(err, impl.ErrOwnershipMismatch) {
		t.Fatalf("Promote with a foreign tenant proof error = %v, want ErrOwnershipMismatch", err)
	}
	if err := g.Promote("r1", impl.EpochProof{ReplicaID: "r1", SourceCluster: "cluster-west", Tenant: "acme", Epoch: 3}); !errors.Is(err, impl.ErrOwnershipMismatch) {
		t.Fatalf("Promote with a foreign cluster proof error = %v, want ErrOwnershipMismatch", err)
	}
	if err := g.Promote("r1", impl.EpochProof{ReplicaID: "r1", SourceCluster: "cluster-east", Tenant: "acme", Epoch: 4}); !errors.Is(err, impl.ErrOwnershipMismatch) {
		t.Fatalf("Promote with a future epoch proof error = %v, want ErrOwnershipMismatch", err)
	}
	if stats := g.Stats(); stats.Demoted != 0 {
		t.Fatalf("Stats after rejected promotions = %+v, want no demoted copies", stats)
	}
	proof := impl.EpochProof{ReplicaID: "r1", SourceCluster: "cluster-east", Tenant: "acme", Epoch: 3}
	if err := g.Promote("r1", proof); err != nil {
		t.Fatalf("Promote with a matching proof failed: %v", err)
	}
	mustGet(t, g, "acme", "config", "v5")
}

func TestPromoteDemotesPreviousReplicaWrites(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r-east", "cluster-east", "acme", 3, 5, cacheEntry("config", "east-value"))
	seedReplica(t, g, "r-west", "cluster-west", "acme", 3, 5, cacheEntry("config", "west-value"))
	proof := impl.EpochProof{ReplicaID: "r-west", SourceCluster: "cluster-west", Tenant: "acme", Epoch: 3}
	if err := g.Promote("r-west", proof); err != nil {
		t.Fatalf("Promote failed: %v", err)
	}
	if stats := g.Stats(); stats.Demoted != 1 {
		t.Fatalf("Stats after Promote = %+v, want one demoted copy", stats)
	}
	mustGet(t, g, "acme", "config", "west-value")
	oldWrite := impl.NewReplicaEnvelope("r-east", "cluster-east", "acme", 3, 6, []impl.CacheEntry{cacheEntry("late", "east-late")})
	if err := g.Replicate(oldWrite); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("Replicate through the demoted copy error = %v, want ErrEpochStale", err)
	}
	if err := g.Demote("r-west"); err != nil {
		t.Fatalf("first Demote failed: %v", err)
	}
	if err := g.Demote("r-west"); err != nil {
		t.Fatalf("repeated Demote failed: %v", err)
	}
	if stats := g.Stats(); stats.Demoted != 2 {
		t.Fatalf("Stats after repeated Demote = %+v, want two demoted copies", stats)
	}
	westWrite := impl.NewReplicaEnvelope("r-west", "cluster-west", "acme", 3, 6, []impl.CacheEntry{cacheEntry("late", "west-late")})
	if err := g.Replicate(westWrite); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("Replicate through a demoted serving copy error = %v, want ErrEpochStale", err)
	}
}

func TestDemoteIsRepeatableAndBlocksWrites(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r1", "cluster-east", "acme", 4, 8, cacheEntry("config", "v8"))
	if err := g.Demote("r1"); err != nil {
		t.Fatalf("first Demote failed: %v", err)
	}
	if err := g.Demote("r1"); err != nil {
		t.Fatalf("repeated Demote failed: %v", err)
	}
	if stats := g.Stats(); stats.Demoted != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats after two Demote calls = %+v, want one admitted and one demoted copy", stats)
	}
	write := impl.NewReplicaEnvelope("r1", "cluster-east", "acme", 4, 9, []impl.CacheEntry{cacheEntry("late", "v9")})
	if err := g.Replicate(write); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("Replicate through a demoted copy error = %v, want ErrEpochStale", err)
	}
	mustGet(t, g, "acme", "config", "v8")
}

func TestGetReportsUnknownKeysAndUnknownTenants(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r1", "cluster-east", "acme", 2, 4, cacheEntry("config", "v4"))
	if value, err := g.Get("acme", "missing"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get of an unknown key = (%q, %v), want ErrKeyNotFound", value, err)
	}
	if value, err := g.Get("tenant-ghost", "config"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get under an unknown tenant = (%q, %v), want ErrKeyNotFound", value, err)
	}
	if stats := g.Stats(); stats.Tenants != 1 {
		t.Fatalf("Stats after an unknown tenant read = %+v, want one tenant", stats)
	}
	if err := g.SetWatermark("tenant-ghost", 4); err != nil {
		t.Fatalf("SetWatermark for an unknown tenant failed: %v", err)
	}
	if value, err := g.Get("tenant-ghost", "config"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get under a watermark only tenant = (%q, %v), want ErrKeyNotFound", value, err)
	}
	if stats := g.Stats(); stats.Tenants != 1 {
		t.Fatalf("Stats after a watermark only tenant = %+v, want one tenant", stats)
	}
	mustGet(t, g, "acme", "config", "v4")
}

func TestAuditEventsKeepOrderAndOwnership(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r1", "cluster-east", "acme", 3, 5, cacheEntry("config", "v5"))
	tampered := impl.NewReplicaEnvelope("r2", "cluster-west", "acme", 3, 5, []impl.CacheEntry{cacheEntry("config", "w5")})
	tampered.Tenant = "globex"
	if err := g.Replicate(tampered); err != nil {
		t.Fatalf("Replicate of the tampered envelope failed: %v", err)
	}
	if err := g.Admit("r2"); !errors.Is(err, impl.ErrOwnershipMismatch) {
		t.Fatalf("Admit of the tampered envelope error = %v, want ErrOwnershipMismatch", err)
	}
	if err := g.SetWatermark("acme", 5); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}
	events := g.AuditEvents()
	if len(events) != 5 {
		t.Fatalf("AuditEvents length = %d, want 5", len(events))
	}
	for i, event := range events {
		if event.Index != i+1 {
			t.Fatalf("event %d index = %d, want %d", i, event.Index, i+1)
		}
	}
	accepted := events[0]
	if accepted.Action != impl.AuditReplicate || accepted.SourceCluster != "cluster-east" || accepted.Tenant != "acme" || accepted.Epoch != 3 || accepted.Result != impl.ResultAccepted {
		t.Fatalf("first event = %+v, want the accepted replication from cluster-east/acme at epoch 3", accepted)
	}
	if events[1].Action != impl.AuditAdmit || events[1].Result != impl.ResultAccepted {
		t.Fatalf("second event = %+v, want an accepted admission", events[1])
	}
	replicated := events[2]
	if replicated.Action != impl.AuditReplicate || replicated.SourceCluster != "cluster-west" || replicated.Tenant != "globex" || replicated.Result != impl.ResultAccepted {
		t.Fatalf("third event = %+v, want the staged replication of the rewritten tenant", replicated)
	}
	rejected := events[3]
	if rejected.Action != impl.AuditAdmit || rejected.Result != impl.ResultRejected || rejected.Tenant != "globex" || rejected.Epoch != 3 {
		t.Fatalf("fourth event = %+v, want the rejected admission of the rewritten tenant", rejected)
	}
	watermark := events[4]
	if watermark.Action != impl.AuditWatermark || watermark.Tenant != "acme" || watermark.Seq != 5 || watermark.Result != impl.ResultAccepted {
		t.Fatalf("last event = %+v, want the accepted watermark for acme at 5", watermark)
	}
}

func TestSnapshotRestoreKeepsOwnershipWatermarkAndReadOnly(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r-acme", "cluster-east", "acme", 3, 3, cacheEntry("config", "v3"))
	seedReplica(t, g, "r-globex", "cluster-east", "globex", 2, 5, cacheEntry("config", "g5"))
	if err := g.SetWatermark("acme", 4); err != nil {
		t.Fatalf("SetWatermark failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := g.Restore([]byte("{broken")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if value, err := g.Get("acme", "config"); !errors.Is(err, impl.ErrReplicaLagging) || value != "" {
		t.Fatalf("Get after a rejected Restore = (%q, %v), want ErrReplicaLagging", value, err)
	}
	mustGet(t, g, "globex", "config", "g5")

	restored := newGuard(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if value, err := restored.Get("acme", "config"); !errors.Is(err, impl.ErrReplicaLagging) || value != "" {
		t.Fatalf("Get after Restore = (%q, %v), want ErrReplicaLagging", value, err)
	}
	mustGet(t, restored, "globex", "config", "g5")
	if err := restored.SetWatermark("acme", 3); err != nil {
		t.Fatalf("SetWatermark on the restored guard failed: %v", err)
	}
	mustGet(t, restored, "acme", "config", "v3")
	next := impl.NewReplicaEnvelope("r-globex", "cluster-east", "globex", 2, 6, []impl.CacheEntry{cacheEntry("fresh", "g6")})
	if err := restored.Replicate(next); err != nil {
		t.Fatalf("Replicate on the restored guard failed: %v", err)
	}
	mustGet(t, restored, "globex", "fresh", "g6")
	if stats := restored.Stats(); stats.Admitted != 2 || stats.Tenants != 2 || stats.Entries != 3 {
		t.Fatalf("Stats after Restore and replication = %+v, want two tenants with three entries", stats)
	}
}

func TestConcurrentReadsStayConsistentDuringWrites(t *testing.T) {
	g := newGuard(t)
	seedReplica(t, g, "r1", "cluster-east", "acme", 2, 1, cacheEntry("config", "v0"))

	const readers = 8
	const loops = 150
	start := make(chan struct{})
	problems := make(chan string, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				value, err := g.Get("acme", "config")
				if err != nil {
					select {
					case problems <- err.Error():
					default:
					}
					return
				}
				if value == "" {
					select {
					case problems <- "Get returned an empty value with no error":
					default:
					}
					return
				}
			}
		}()
	}
	close(start)
	values := []string{"v2", "v3", "v4", "v5", "v6"}
	for i, value := range values {
		seq := uint64(i + 2)
		env := impl.NewReplicaEnvelope("r1", "cluster-east", "acme", 2, seq, []impl.CacheEntry{cacheEntry("config", value)})
		if err := g.Replicate(env); err != nil {
			t.Fatalf("concurrent Replicate at seq %d failed: %v", seq, err)
		}
	}
	wg.Wait()
	close(problems)
	for problem := range problems {
		t.Fatalf("concurrent Get failed: %s", problem)
	}
	mustGet(t, g, "acme", "config", "v6")
}
