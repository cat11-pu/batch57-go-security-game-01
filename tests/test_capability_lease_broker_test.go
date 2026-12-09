package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-15"
)

func testConfig() impl.Config {
	return impl.Config{MaxDomains: 16, MaxLeases: 8192, MaxCost: 1 << 20, MaxTTL: 1 << 20}
}

func newTestBroker(t *testing.T, cfg impl.Config) *impl.CapabilityBroker {
	t.Helper()
	b, err := impl.NewCapabilityBroker(cfg)
	if err != nil {
		t.Fatalf("NewCapabilityBroker failed: %v", err)
	}
	if b == nil {
		t.Fatal("NewCapabilityBroker returned a nil broker")
	}
	return b
}

func mustEnroll(t *testing.T, b *impl.CapabilityBroker, name string, quota int64) {
	t.Helper()
	if err := b.EnrollDomain(name, quota); err != nil {
		t.Fatalf("EnrollDomain(%q, %d) failed: %v", name, quota, err)
	}
}

func mustGrant(t *testing.T, b *impl.CapabilityBroker, domain string, generation uint64, cost int64, ttl, now uint64) uint64 {
	t.Helper()
	id, err := b.Grant(domain, generation, cost, ttl, now)
	if err != nil {
		t.Fatalf("Grant(%q, gen=%d, cost=%d, ttl=%d, now=%d) failed: %v", domain, generation, cost, ttl, now, err)
	}
	return id
}

func mustFence(t *testing.T, b *impl.CapabilityBroker, domain string, generation uint64) {
	t.Helper()
	if err := b.Fence(domain, generation); err != nil {
		t.Fatalf("Fence(%q, %d) failed: %v", domain, generation, err)
	}
}

func snapshotMap(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	return raw
}

func snapshotBytes(t *testing.T, raw map[string]interface{}) []byte {
	t.Helper()
	out, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("encode snapshot: %v", err)
	}
	return out
}

func snapshotDomains(t *testing.T, raw map[string]interface{}) []interface{} {
	t.Helper()
	domains, ok := raw["domains"].([]interface{})
	if !ok {
		t.Fatal("snapshot has no domains array")
	}
	return domains
}

func snapshotDomainByName(t *testing.T, raw map[string]interface{}, name string) map[string]interface{} {
	t.Helper()
	for _, item := range snapshotDomains(t, raw) {
		domain, ok := item.(map[string]interface{})
		if ok && domain["name"] == name {
			return domain
		}
	}
	t.Fatalf("snapshot domain %q not found", name)
	return nil
}

func firstSnapshotLease(t *testing.T, domain map[string]interface{}) map[string]interface{} {
	t.Helper()
	leases, ok := domain["leases"].([]interface{})
	if !ok || len(leases) == 0 {
		t.Fatalf("domain %v has no leases", domain["name"])
	}
	lease, ok := leases[0].(map[string]interface{})
	if !ok {
		t.Fatal("lease is not an object")
	}
	return lease
}

func TestNewCapabilityBrokerRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxDomains: -1, MaxLeases: 1, MaxCost: 1, MaxTTL: 1},
		{MaxDomains: 1, MaxLeases: 0, MaxCost: 1, MaxTTL: 1},
		{MaxDomains: 1, MaxLeases: 1, MaxCost: 0, MaxTTL: 1},
		{MaxDomains: 1, MaxLeases: 1, MaxCost: 1, MaxTTL: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewCapabilityBroker(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
	if b := newTestBroker(t, testConfig()); b == nil {
		t.Fatal("valid config returned nil")
	}
}

func TestEnrollDomainRejectsBlankDuplicateAndCapacity(t *testing.T) {
	b := newTestBroker(t, testConfig())
	if err := b.EnrollDomain("", 10); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank name: got %v", err)
	}
	if err := b.EnrollDomain("alpha", 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero quota: got %v", err)
	}
	if err := b.EnrollDomain("alpha", -5); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative quota: got %v", err)
	}
	mustEnroll(t, b, "alpha", 10)
	if err := b.EnrollDomain("alpha", 20); !errors.Is(err, impl.ErrDomainExists) {
		t.Fatalf("duplicate: got %v", err)
	}
	info, err := b.DomainInfo("alpha")
	if err != nil || info.Quota != 10 || info.Reserved != 0 || info.Generation != 0 || info.ActiveLeases != 0 {
		t.Fatalf("unexpected domain info: %+v err=%v", info, err)
	}

	cfg := testConfig()
	cfg.MaxDomains = 1
	tiny := newTestBroker(t, cfg)
	mustEnroll(t, tiny, "only", 10)
	if err := tiny.EnrollDomain("second", 10); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("domain capacity: got %v", err)
	}
}

func TestGrantRejectsUnknownDomain(t *testing.T) {
	b := newTestBroker(t, testConfig())
	if _, err := b.Grant("ghost", 0, 1, 1, 0); !errors.Is(err, impl.ErrDomainUnknown) {
		t.Fatalf("expected ErrDomainUnknown, got %v", err)
	}
	if b.Stats().Rejected == 0 {
		t.Fatal("rejected counter did not move")
	}
}

func TestGrantRejectsInvalidCostAndTTL(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCost = 64
	cfg.MaxTTL = 64
	b := newTestBroker(t, cfg)
	mustEnroll(t, b, "alpha", 128)
	for _, tc := range []struct {
		cost int64
		ttl  uint64
	}{
		{0, 1}, {-1, 1}, {65, 1}, {1, 0}, {1, 65},
	} {
		if _, err := b.Grant("alpha", 0, tc.cost, tc.ttl, 0); !errors.Is(err, impl.ErrInvalidCost) {
			t.Fatalf("cost=%d ttl=%d: expected ErrInvalidCost, got %v", tc.cost, tc.ttl, err)
		}
	}
	mustGrant(t, b, "alpha", 0, 64, 64, 0)
	mustGrant(t, b, "alpha", 0, 64, 64, 0)
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 128 {
		t.Fatalf("reserved=%d, want 128", info.Reserved)
	}
}

func TestGrantExactQuotaSucceeds(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	id := mustGrant(t, b, "alpha", 0, 10, 5, 1)
	info, err := b.DomainInfo("alpha")
	if err != nil || info.Reserved != 10 || info.ActiveLeases != 1 {
		t.Fatalf("domain info: %+v err=%v", info, err)
	}
	lease, err := b.LeaseInfo(id)
	if err != nil || !lease.Active || lease.Cost != 10 || lease.Deadline != 6 || lease.Domain != "alpha" || lease.Generation != 0 {
		t.Fatalf("lease info: %+v err=%v", lease, err)
	}
	stats := b.Stats()
	if stats.Domains != 1 || stats.ActiveLeases != 1 || stats.Reserved != 10 || stats.Granted != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestGrantOverQuotaRejectedWithoutStateChange(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	mustGrant(t, b, "alpha", 0, 7, 5, 0)
	if _, err := b.Grant("alpha", 0, 4, 5, 0); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 7 || info.ActiveLeases != 1 {
		t.Fatalf("state changed after rejection: %+v", info)
	}
	if b.Stats().Rejected != 1 {
		t.Fatalf("rejected=%d, want 1", b.Stats().Rejected)
	}
}

func TestGrantRejectsStaleAndFutureGeneration(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	mustFence(t, b, "alpha", 2)
	if _, err := b.Grant("alpha", 1, 1, 1, 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation: got %v", err)
	}
	if _, err := b.Grant("alpha", 3, 1, 1, 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("future generation: got %v", err)
	}
	mustGrant(t, b, "alpha", 2, 1, 1, 0)
}

func TestRenewExtendsDeadline(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	id := mustGrant(t, b, "alpha", 0, 3, 10, 5)
	if err := b.Renew(id, "alpha", 0, 20, 6); err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	lease, _ := b.LeaseInfo(id)
	if lease.Deadline != 26 {
		t.Fatalf("deadline=%d, want 26", lease.Deadline)
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 3 || info.ActiveLeases != 1 {
		t.Fatalf("domain info: %+v", info)
	}
}

func TestRenewRejectsForeignDomain(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	mustEnroll(t, b, "beta", 10)
	id := mustGrant(t, b, "alpha", 0, 3, 10, 5)
	if err := b.Renew(id, "beta", 0, 20, 6); !errors.Is(err, impl.ErrDomainMismatch) {
		t.Fatalf("foreign renew: got %v", err)
	}
	lease, _ := b.LeaseInfo(id)
	if lease.Deadline != 15 || !lease.Active {
		t.Fatalf("foreign renew changed the lease: %+v", lease)
	}
	if err := b.Revoke(id, "beta", 0); !errors.Is(err, impl.ErrDomainMismatch) {
		t.Fatalf("foreign revoke: got %v", err)
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 3 || info.ActiveLeases != 1 {
		t.Fatalf("foreign revoke changed the domain: %+v", info)
	}
}

func TestRenewRejectsStaleGenerationAfterFence(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	mustFence(t, b, "alpha", 1)
	id := mustGrant(t, b, "alpha", 1, 3, 10, 0)
	mustFence(t, b, "alpha", 2)
	if err := b.Renew(id, "alpha", 1, 10, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale presented generation: got %v", err)
	}
	if err := b.Renew(id, "alpha", 2, 10, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("fenced lease under current generation: got %v", err)
	}
	lease, _ := b.LeaseInfo(id)
	if lease.Active {
		t.Fatal("fenced lease reported active")
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 0 {
		t.Fatalf("reserved=%d after fence", info.Reserved)
	}
}

func TestRenewAtOrAfterDeadlineExpiresLease(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	id := mustGrant(t, b, "alpha", 0, 4, 10, 5)
	if err := b.Renew(id, "alpha", 0, 5, 15); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("expected ErrLeaseExpired, got %v", err)
	}
	lease, _ := b.LeaseInfo(id)
	if lease.Active {
		t.Fatal("lease still active after deadline renewal")
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 0 || info.ActiveLeases != 0 {
		t.Fatalf("quota not released: %+v", info)
	}
	if b.Stats().Expired != 1 {
		t.Fatalf("expired=%d, want 1", b.Stats().Expired)
	}
	if err := b.Renew(id, "alpha", 0, 5, 15); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("second renewal of expired lease: got %v", err)
	}
	if b.Stats().Expired != 1 {
		t.Fatalf("expired double counted: %d", b.Stats().Expired)
	}
}

func TestRevokeFreesQuotaOnceAndRejectsReplay(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	id := mustGrant(t, b, "alpha", 0, 10, 5, 0)
	if err := b.Revoke(id, "alpha", 0); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 0 || info.ActiveLeases != 0 {
		t.Fatalf("quota not freed: %+v", info)
	}
	if err := b.Revoke(id, "alpha", 0); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("replayed revoke: got %v", err)
	}
	info, _ = b.DomainInfo("alpha")
	if info.Reserved != 0 {
		t.Fatalf("reserved=%d after replay", info.Reserved)
	}
	mustGrant(t, b, "alpha", 0, 10, 5, 0)
	if b.Stats().Revoked != 1 {
		t.Fatalf("revoked=%d, want 1", b.Stats().Revoked)
	}
}

func TestRevokeUnknownAndForeignDomain(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	if err := b.Revoke(999, "alpha", 0); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("unknown lease: got %v", err)
	}
	mustEnroll(t, b, "beta", 10)
	id := mustGrant(t, b, "alpha", 0, 5, 5, 0)
	if err := b.Revoke(id, "beta", 0); !errors.Is(err, impl.ErrDomainMismatch) {
		t.Fatalf("foreign revoke: got %v", err)
	}
	lease, _ := b.LeaseInfo(id)
	if !lease.Active {
		t.Fatal("foreign revoke deactivated the lease")
	}
	if err := b.Revoke(id, "alpha", 0); err != nil {
		t.Fatalf("owning revoke failed: %v", err)
	}
}

func TestFenceInvalidatesActiveLeases(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	mustFence(t, b, "alpha", 1)
	id1 := mustGrant(t, b, "alpha", 1, 2, 10, 0)
	id2 := mustGrant(t, b, "alpha", 1, 3, 10, 0)
	mustFence(t, b, "alpha", 2)
	for _, id := range []uint64{id1, id2} {
		lease, _ := b.LeaseInfo(id)
		if lease.Active {
			t.Fatalf("lease %d still active", id)
		}
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 0 || info.ActiveLeases != 0 || info.Generation != 2 {
		t.Fatalf("domain info after fence: %+v", info)
	}
	if b.Stats().Fenced != 2 {
		t.Fatalf("fenced=%d, want 2", b.Stats().Fenced)
	}
	mustGrant(t, b, "alpha", 2, 1, 1, 0)
}

func TestFenceCannotReuseOrRegressGeneration(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	mustFence(t, b, "alpha", 3)
	if err := b.Fence("alpha", 3); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("same generation: got %v", err)
	}
	if err := b.Fence("alpha", 2); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("lower generation: got %v", err)
	}
	info, _ := b.DomainInfo("alpha")
	if info.Generation != 3 || b.Stats().Fenced != 1 {
		t.Fatalf("state changed after regression: info=%+v fenced=%d", info, b.Stats().Fenced)
	}
	max := ^uint64(0)
	mustFence(t, b, "alpha", max)
	if err := b.Fence("alpha", max); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("max generation reuse: got %v", err)
	}
	info, _ = b.DomainInfo("alpha")
	if info.Generation != max {
		t.Fatalf("generation=%d, want %d", info.Generation, max)
	}
}

func TestGrantOldGenerationAfterFenceRejected(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	mustFence(t, b, "alpha", 1)
	id := mustGrant(t, b, "alpha", 1, 4, 10, 0)
	mustFence(t, b, "alpha", 2)
	if _, err := b.Grant("alpha", 1, 1, 1, 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("expected ErrStaleGeneration, got %v", err)
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 0 || info.Generation != 2 {
		t.Fatalf("unexpected domain info: %+v", info)
	}
	lease, _ := b.LeaseInfo(id)
	if lease.Active {
		t.Fatal("old generation lease survived the fence")
	}
	mustGrant(t, b, "alpha", 2, 4, 1, 0)
}

func TestReapReleasesOnlyDueLeasesAndStaysIdempotent(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	mustGrant(t, b, "alpha", 0, 2, 5, 10)
	mustGrant(t, b, "alpha", 0, 3, 20, 10)
	if n := b.Reap(14); n != 0 {
		t.Fatalf("Reap(14)=%d, want 0", n)
	}
	if n := b.Reap(15); n != 1 {
		t.Fatalf("Reap(15)=%d, want 1", n)
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 3 || info.ActiveLeases != 1 {
		t.Fatalf("domain info after reap: %+v", info)
	}
	if n := b.Reap(15); n != 0 {
		t.Fatalf("second Reap(15)=%d, want 0", n)
	}
	if n := b.Reap(30); n != 1 {
		t.Fatalf("Reap(30)=%d, want 1", n)
	}
	info, _ = b.DomainInfo("alpha")
	if info.Reserved != 0 {
		t.Fatalf("reserved=%d after full reap", info.Reserved)
	}
	revoked := mustGrant(t, b, "alpha", 0, 1, 1, 0)
	if err := b.Revoke(revoked, "alpha", 0); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if n := b.Reap(100); n != 0 {
		t.Fatalf("Reap counted a revoked lease: %d", n)
	}
	if b.Stats().Expired != 2 {
		t.Fatalf("expired=%d, want 2", b.Stats().Expired)
	}
}

func TestMaxLeasesCapacityRejected(t *testing.T) {
	cfg := testConfig()
	cfg.MaxLeases = 2
	b := newTestBroker(t, cfg)
	mustEnroll(t, b, "alpha", 10)
	id := mustGrant(t, b, "alpha", 0, 1, 5, 0)
	mustGrant(t, b, "alpha", 0, 1, 5, 0)
	if _, err := b.Grant("alpha", 0, 1, 5, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if err := b.Revoke(id, "alpha", 0); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	mustGrant(t, b, "alpha", 0, 1, 5, 0)
	if b.Stats().ActiveLeases != 2 {
		t.Fatalf("active=%d, want 2", b.Stats().ActiveLeases)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := testConfig()
	b := newTestBroker(t, cfg)
	mustEnroll(t, b, "alpha", 10)
	mustEnroll(t, b, "beta", 20)
	mustFence(t, b, "alpha", 2)
	idA := mustGrant(t, b, "alpha", 2, 4, 10, 2)
	idB := mustGrant(t, b, "beta", 0, 6, 20, 2)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty bytes")
	}
	other := newTestBroker(t, cfg)
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	infoA, err := other.DomainInfo("alpha")
	if err != nil || infoA.Quota != 10 || infoA.Reserved != 4 || infoA.Generation != 2 || infoA.ActiveLeases != 1 {
		t.Fatalf("restored alpha: %+v err=%v", infoA, err)
	}
	infoB, err := other.DomainInfo("beta")
	if err != nil || infoB.Quota != 20 || infoB.Reserved != 6 || infoB.Generation != 0 || infoB.ActiveLeases != 1 {
		t.Fatalf("restored beta: %+v err=%v", infoB, err)
	}
	leaseA, err := other.LeaseInfo(idA)
	if err != nil || !leaseA.Active || leaseA.Domain != "alpha" || leaseA.Generation != 2 || leaseA.Cost != 4 || leaseA.Deadline != 12 {
		t.Fatalf("restored alpha lease: %+v err=%v", leaseA, err)
	}
	leaseB, err := other.LeaseInfo(idB)
	if err != nil || !leaseB.Active || leaseB.Domain != "beta" || leaseB.Cost != 6 || leaseB.Deadline != 22 {
		t.Fatalf("restored beta lease: %+v err=%v", leaseB, err)
	}
	if _, err := other.Grant("alpha", 1, 1, 1, 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("old generation after restore: got %v", err)
	}
	mustGrant(t, other, "alpha", 2, 1, 5, 2)
}

func TestSnapshotBytesDeterministic(t *testing.T) {
	cfg := testConfig()
	b := newTestBroker(t, cfg)
	mustEnroll(t, b, "beta", 20)
	mustEnroll(t, b, "alpha", 10)
	mustFence(t, b, "alpha", 2)
	mustGrant(t, b, "alpha", 2, 2, 10, 0)
	mustGrant(t, b, "beta", 0, 3, 10, 0)
	first, err := b.Snapshot()
	if err != nil {
		t.Fatalf("first snapshot: %v", err)
	}
	second, err := b.Snapshot()
	if err != nil {
		t.Fatalf("second snapshot: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("snapshots differ:\n%s\n%s", first, second)
	}
	other := newTestBroker(t, cfg)
	if err := other.Restore(first); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	third, err := other.Snapshot()
	if err != nil {
		t.Fatalf("restored snapshot: %v", err)
	}
	if !bytes.Equal(first, third) {
		t.Fatalf("round trip changed bytes:\n%s\n%s", first, third)
	}
}

func TestRestoreRejectsCorruptAndVersionMismatchAtomically(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	id := mustGrant(t, b, "alpha", 0, 4, 10, 0)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := b.Restore([]byte("{")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("corrupt snapshot: got %v", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("empty snapshot: got %v", err)
	}
	raw := snapshotMap(t, data)
	raw["version"] = float64(99)
	if err := b.Restore(snapshotBytes(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("version mismatch: got %v", err)
	}
	info, _ := b.DomainInfo("alpha")
	lease, _ := b.LeaseInfo(id)
	if info.Reserved != 4 || !lease.Active {
		t.Fatalf("state changed after failed restore: info=%+v lease=%+v", info, lease)
	}
}

func TestRestoreRejectsQuotaInconsistencyAtomically(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	id := mustGrant(t, b, "alpha", 0, 4, 10, 0)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	overQuota := snapshotMap(t, data)
	snapshotDomainByName(t, overQuota, "alpha")["reserved"] = float64(99)
	if err := b.Restore(snapshotBytes(t, overQuota)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("reserved over quota: got %v", err)
	}

	costMismatch := snapshotMap(t, data)
	firstSnapshotLease(t, snapshotDomainByName(t, costMismatch, "alpha"))["cost"] = float64(3)
	if err := b.Restore(snapshotBytes(t, costMismatch)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("lease cost sum mismatch: got %v", err)
	}

	reservedShort := snapshotMap(t, data)
	snapshotDomainByName(t, reservedShort, "alpha")["reserved"] = float64(3)
	if err := b.Restore(snapshotBytes(t, reservedShort)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("reserved below lease cost: got %v", err)
	}

	info, _ := b.DomainInfo("alpha")
	lease, _ := b.LeaseInfo(id)
	if info.Reserved != 4 || !lease.Active || lease.Cost != 4 {
		t.Fatalf("state changed after failed restore: info=%+v lease=%+v", info, lease)
	}
}

func TestRestoreRejectsDomainBindingViolationAtomically(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	mustEnroll(t, b, "beta", 10)
	idA := mustGrant(t, b, "alpha", 0, 4, 10, 0)
	idB := mustGrant(t, b, "beta", 0, 3, 10, 0)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	foreignLease := snapshotMap(t, data)
	firstSnapshotLease(t, snapshotDomainByName(t, foreignLease, "alpha"))["domain"] = "beta"
	if err := b.Restore(snapshotBytes(t, foreignLease)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("lease bound to a foreign domain: got %v", err)
	}

	staleGeneration := snapshotMap(t, data)
	firstSnapshotLease(t, snapshotDomainByName(t, staleGeneration, "alpha"))["generation"] = float64(7)
	if err := b.Restore(snapshotBytes(t, staleGeneration)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("lease generation mismatch: got %v", err)
	}

	duplicateDomain := snapshotMap(t, data)
	snapshotDomainByName(t, duplicateDomain, "beta")["name"] = "alpha"
	if err := b.Restore(snapshotBytes(t, duplicateDomain)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("duplicate domain name: got %v", err)
	}

	duplicateLease := snapshotMap(t, data)
	firstSnapshotLease(t, snapshotDomainByName(t, duplicateLease, "beta"))["id"] = float64(idA)
	if err := b.Restore(snapshotBytes(t, duplicateLease)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("duplicate lease id: got %v", err)
	}

	infoA, _ := b.DomainInfo("alpha")
	leaseA, _ := b.LeaseInfo(idA)
	leaseB, _ := b.LeaseInfo(idB)
	if infoA.Reserved != 4 || !leaseA.Active || !leaseB.Active {
		t.Fatalf("state changed after failed restore: info=%+v a=%+v b=%+v", infoA, leaseA, leaseB)
	}
}

func TestRestoreRejectsCapacityAndIDHighWaterAtomically(t *testing.T) {
	cfg := impl.Config{MaxDomains: 2, MaxLeases: 2, MaxCost: 10, MaxTTL: 100}
	b := newTestBroker(t, cfg)
	mustEnroll(t, b, "alpha", 10)
	mustEnroll(t, b, "beta", 10)
	idA := mustGrant(t, b, "alpha", 0, 4, 10, 0)
	idB := mustGrant(t, b, "beta", 0, 3, 10, 0)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	sameID := snapshotMap(t, data)
	sameID["next_id"] = float64(idB)
	if err := b.Restore(snapshotBytes(t, sameID)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("id high-water equal to max: got %v", err)
	}

	tooManyDomains := snapshotMap(t, data)
	tooManyDomains["domains"] = append(snapshotDomains(t, tooManyDomains), map[string]interface{}{
		"name": "gamma", "quota": float64(10), "reserved": float64(0),
		"generation": float64(0), "leases": []interface{}{},
	})
	if err := b.Restore(snapshotBytes(t, tooManyDomains)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("domain count over limit: got %v", err)
	}

	tooManyLeases := snapshotMap(t, data)
	extraDomain := snapshotDomainByName(t, tooManyLeases, "alpha")
	extraLease := map[string]interface{}{
		"id": float64(1000), "domain": "alpha", "generation": float64(0),
		"cost": float64(1), "deadline": float64(5),
	}
	extraDomain["leases"] = append(extraDomain["leases"].([]interface{}), extraLease)
	extraDomain["reserved"] = float64(5)
	tooManyLeases["next_id"] = float64(1001)
	if err := b.Restore(snapshotBytes(t, tooManyLeases)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("lease count over limit: got %v", err)
	}

	overCost := snapshotMap(t, data)
	alphaDomain := snapshotDomainByName(t, overCost, "alpha")
	alphaDomain["quota"] = float64(100)
	alphaDomain["reserved"] = float64(11)
	firstSnapshotLease(t, alphaDomain)["cost"] = float64(11)
	if err := b.Restore(snapshotBytes(t, overCost)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("lease cost over config limit: got %v", err)
	}

	info, _ := b.DomainInfo("alpha")
	lease, _ := b.LeaseInfo(idA)
	if info.Reserved != 4 || !lease.Active {
		t.Fatalf("state changed after failed restore: info=%+v lease=%+v", info, lease)
	}
	if err := b.Revoke(idA, "alpha", 0); err != nil {
		t.Fatalf("revoke before high-water probe: %v", err)
	}
	next := mustGrant(t, b, "alpha", 0, 1, 5, 0)
	if next != idA+2 {
		t.Fatalf("next id=%d, want %d: failed restores disturbed the high-water mark", next, idA+2)
	}
	_ = idB
}

func TestBoundaryEmptyNameMaxGenerationCostAndTTLOverflow(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCost = 100
	cfg.MaxTTL = 100
	b := newTestBroker(t, cfg)
	if err := b.EnrollDomain("", 10); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank domain: got %v", err)
	}
	if err := b.EnrollDomain("alpha", -1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative quota: got %v", err)
	}
	mustEnroll(t, b, "alpha", 100)
	max := ^uint64(0)
	mustFence(t, b, "alpha", max)
	mustGrant(t, b, "alpha", max, 100, 1, 0)
	if _, err := b.Grant("alpha", max, 101, 1, 0); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("over max cost: got %v", err)
	}
	if err := b.Fence("alpha", max); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("max generation reuse: got %v", err)
	}
	mustEnroll(t, b, "beta", 100)
	if _, err := b.Grant("beta", 0, 1, 2, max-1); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("ttl overflow: got %v", err)
	}
	id := mustGrant(t, b, "beta", 0, 1, 1, max-1)
	lease, _ := b.LeaseInfo(id)
	if lease.Deadline != max {
		t.Fatalf("deadline=%d, want %d", lease.Deadline, max)
	}
}

func TestTimingExactDeadlineBoundary(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 10)
	id := mustGrant(t, b, "alpha", 0, 2, 1, 0)
	if err := b.Renew(id, "alpha", 0, 1, 0); err != nil {
		t.Fatalf("renew before deadline: %v", err)
	}
	lease, _ := b.LeaseInfo(id)
	if lease.Deadline != 1 {
		t.Fatalf("deadline=%d, want 1", lease.Deadline)
	}
	if err := b.Renew(id, "alpha", 0, 1, 1); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew at deadline: got %v", err)
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 0 {
		t.Fatalf("reserved=%d after boundary expiry", info.Reserved)
	}
	if n := b.Reap(1); n != 0 {
		t.Fatalf("reap after boundary expiry=%d", n)
	}
	mustGrant(t, b, "alpha", 0, 2, 1, 1)
}

func TestConcurrentGrant64ExactQuota(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 64)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Grant("alpha", 0, 1, 100, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 64 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 64/0", ok, bad)
	}
	info, _ := b.DomainInfo("alpha")
	if info.Reserved != 64 || info.ActiveLeases != 64 {
		t.Fatalf("domain info: %+v", info)
	}
	if b.Stats().Granted != 64 || b.Stats().ActiveLeases != 64 {
		t.Fatalf("stats: %+v", b.Stats())
	}
}

func TestConcurrentTwoDomain128Isolation(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "alpha", 32)
	mustEnroll(t, b, "beta", 32)
	counters := map[string]*[3]int64{
		"alpha": {},
		"beta":  {},
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, name := range []string{"alpha", "beta"} {
		name := name
		for i := 0; i < 64; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := b.Grant(name, 0, 1, 100, 1)
				mu.Lock()
				c := counters[name]
				mu.Unlock()
				switch {
				case err == nil:
					atomic.AddInt64(&c[0], 1)
				case errors.Is(err, impl.ErrQuotaExceeded):
					atomic.AddInt64(&c[1], 1)
				default:
					atomic.AddInt64(&c[2], 1)
				}
			}()
		}
	}
	wg.Wait()
	for _, name := range []string{"alpha", "beta"} {
		c := counters[name]
		if c[0] != 32 || c[1] != 32 || c[2] != 0 {
			t.Fatalf("domain %s: ok=%d quota=%d other=%d, want 32/32/0", name, c[0], c[1], c[2])
		}
		info, _ := b.DomainInfo(name)
		if info.Reserved != 32 || info.ActiveLeases != 32 {
			t.Fatalf("domain %s: %+v", name, info)
		}
	}
	stats := b.Stats()
	if stats.Reserved != 64 || stats.ActiveLeases != 64 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestTradeoffTrapDualGoalFenceUnderContention(t *testing.T) {
	b := newTestBroker(t, testConfig())
	mustEnroll(t, b, "hot", 64)
	mustFence(t, b, "hot", 3)

	var violation atomic.Value
	stop := make(chan struct{})
	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			info, err := b.DomainInfo("hot")
			if err != nil {
				violation.Store(err)
				return
			}
			if info.Reserved < 0 || info.Reserved > info.Quota || info.ActiveLeases < 0 {
				violation.Store(fmt.Errorf("sampler saw reserved=%d quota=%d active=%d", info.Reserved, info.Quota, info.ActiveLeases))
				return
			}
			runtime.Gosched()
		}
	}()

	var granted []uint64
	var grantMu sync.Mutex
	var phase1OK, phase1Quota, phase1Other int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := b.Grant("hot", 3, 1, 1000, 1)
			switch {
			case err == nil:
				atomic.AddInt64(&phase1OK, 1)
				grantMu.Lock()
				granted = append(granted, id)
				grantMu.Unlock()
			case errors.Is(err, impl.ErrQuotaExceeded):
				atomic.AddInt64(&phase1Quota, 1)
			default:
				atomic.AddInt64(&phase1Other, 1)
			}
		}()
	}
	wg.Wait()
	if phase1OK != 64 || phase1Quota != 64 || phase1Other != 0 {
		t.Fatalf("phase1 ok=%d quota=%d other=%d, want 64/64/0", phase1OK, phase1Quota, phase1Other)
	}
	if len(granted) != 64 {
		t.Fatalf("collected %d lease ids, want 64", len(granted))
	}

	mustFence(t, b, "hot", 4)
	for _, id := range granted {
		lease, err := b.LeaseInfo(id)
		if err != nil {
			t.Fatalf("LeaseInfo(%d): %v", id, err)
		}
		if lease.Active {
			t.Fatalf("fenced lease %d still active", id)
		}
	}
	info, _ := b.DomainInfo("hot")
	if info.Reserved != 0 || info.ActiveLeases != 0 || info.Generation != 4 {
		t.Fatalf("fence did not reclaim exactly: %+v", info)
	}

	var staleOK, staleRejected, staleOther int64
	var newOK, newQuota, newOther int64
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Grant("hot", 3, 1, 1000, 1); err == nil {
				atomic.AddInt64(&staleOK, 1)
			} else if errors.Is(err, impl.ErrStaleGeneration) {
				atomic.AddInt64(&staleRejected, 1)
			} else {
				atomic.AddInt64(&staleOther, 1)
			}
		}()
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Grant("hot", 4, 1, 1000, 1); err == nil {
				atomic.AddInt64(&newOK, 1)
			} else if errors.Is(err, impl.ErrQuotaExceeded) {
				atomic.AddInt64(&newQuota, 1)
			} else {
				atomic.AddInt64(&newOther, 1)
			}
		}()
	}
	wg.Wait()
	if staleOK != 0 || staleRejected != 64 || staleOther != 0 {
		t.Fatalf("stale probes ok=%d rejected=%d other=%d, want 0/64/0", staleOK, staleRejected, staleOther)
	}
	if newOK != 64 || newQuota != 0 || newOther != 0 {
		t.Fatalf("new generation ok=%d quota=%d other=%d, want 64/0/0", newOK, newQuota, newOther)
	}
	info, _ = b.DomainInfo("hot")
	if info.Reserved != 64 || info.ActiveLeases != 64 || info.Generation != 4 {
		t.Fatalf("post-fence domain info: %+v", info)
	}

	var tailQuota, tailOther int64
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Grant("hot", 4, 1, 1000, 1); errors.Is(err, impl.ErrQuotaExceeded) {
				atomic.AddInt64(&tailQuota, 1)
			} else {
				atomic.AddInt64(&tailOther, 1)
			}
		}()
	}
	wg.Wait()
	if tailQuota != 64 || tailOther != 0 {
		t.Fatalf("tail quota=%d other=%d, want 64/0", tailQuota, tailOther)
	}

	close(stop)
	<-samplerDone
	if v := violation.Load(); v != nil {
		t.Fatalf("sampler violation: %v", v)
	}
}

func TestSnapshotDuringConcurrentMutationIsConsistent(t *testing.T) {
	cfg := testConfig()
	b := newTestBroker(t, cfg)
	mustEnroll(t, b, "pool", 256)
	errCh := make(chan error, 64)
	var wg sync.WaitGroup
	for worker := 0; worker < 16; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				id, err := b.Grant("pool", 0, 1, 100, uint64(j))
				if err != nil {
					errCh <- err
					return
				}
				if err := b.Revoke(id, "pool", 0); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 20; i++ {
		data, err := b.Snapshot()
		if err != nil {
			t.Fatalf("Snapshot during mutation: %v", err)
		}
		other := newTestBroker(t, cfg)
		if err := other.Restore(data); err != nil {
			t.Fatalf("Restore during mutation: %v", err)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("mutation failed: %v", err)
	}
	info, err := b.DomainInfo("pool")
	if err != nil {
		t.Fatalf("DomainInfo: %v", err)
	}
	if info.Reserved < 0 || info.Reserved > info.Quota || info.ActiveLeases < 0 {
		t.Fatalf("final domain info: %+v", info)
	}
	if info.Reserved != int64(info.ActiveLeases) {
		t.Fatalf("reserved=%d does not match active=%d", info.Reserved, info.ActiveLeases)
	}
}
