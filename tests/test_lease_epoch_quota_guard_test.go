package task

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-01"
)

func testConfig() impl.Config {
	return impl.Config{MaxTenants: 16, MaxLeases: 4096, MaxCost: 1 << 20, MaxTTL: 1 << 20}
}

func newTestGuard(t *testing.T, cfg impl.Config) *impl.Guard {
	t.Helper()
	g, err := impl.NewGuard(cfg)
	if err != nil {
		t.Fatalf("NewGuard failed: %v", err)
	}
	if g == nil {
		t.Fatal("NewGuard returned nil")
	}
	return g
}

func mustTenant(t *testing.T, g *impl.Guard, name string, quota int64) {
	t.Helper()
	if err := g.RegisterTenant(name, quota); err != nil {
		t.Fatalf("RegisterTenant(%q, %d) failed: %v", name, quota, err)
	}
}

func mustAcquire(t *testing.T, g *impl.Guard, tenant string, epoch uint64, cost int64, ttl, now uint64) uint64 {
	t.Helper()
	id, err := g.Acquire(tenant, epoch, cost, ttl, now)
	if err != nil {
		t.Fatalf("Acquire(%q, %d, %d, %d, %d) failed: %v", tenant, epoch, cost, ttl, now, err)
	}
	return id
}

func TestNewGuardRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxTenants: -1, MaxLeases: 1, MaxCost: 1, MaxTTL: 1},
		{MaxTenants: 1, MaxLeases: 0, MaxCost: 1, MaxTTL: 1},
		{MaxTenants: 1, MaxLeases: 1, MaxCost: 0, MaxTTL: 1},
		{MaxTenants: 1, MaxLeases: 1, MaxCost: 1, MaxTTL: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewGuard(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestRegisterTenantRejectsInvalidAndDuplicate(t *testing.T) {
	g := newTestGuard(t, testConfig())
	if err := g.RegisterTenant("", 10); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank tenant: got %v", err)
	}
	if err := g.RegisterTenant("a", 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero quota: got %v", err)
	}
	mustTenant(t, g, "a", 10)
	if err := g.RegisterTenant("a", 20); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate: got %v", err)
	}
	info, err := g.TenantInfo("a")
	if err != nil || info.Quota != 10 || info.Used != 0 || info.Epoch != 0 {
		t.Fatalf("unexpected tenant info: %+v err=%v", info, err)
	}
	cfg := testConfig()
	cfg.MaxTenants = 1
	small := newTestGuard(t, cfg)
	mustTenant(t, small, "a", 10)
	if err := small.RegisterTenant("b", 10); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("max tenants: got %v", err)
	}
}

func TestAcquireRejectsUnknownTenant(t *testing.T) {
	g := newTestGuard(t, testConfig())
	if _, err := g.Acquire("missing", 0, 1, 1, 0); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("expected ErrTenantUnknown, got %v", err)
	}
	if g.Stats().Rejected == 0 {
		t.Fatal("rejected counter did not move")
	}
}

func TestAcquireRejectsInvalidCostAndTTL(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	for _, tc := range []struct {
		cost int64
		ttl  uint64
	}{
		{0, 1}, {-1, 1}, {1, 0}, {1<<20 + 1, 1},
	} {
		if _, err := g.Acquire("a", 0, tc.cost, tc.ttl, 0); !errors.Is(err, impl.ErrInvalidCost) {
			t.Fatalf("cost=%d ttl=%d: expected ErrInvalidCost, got %v", tc.cost, tc.ttl, err)
		}
	}
	mustAcquire(t, g, "a", 0, 10, 1, 0)
}

func TestAcquireExactQuotaSucceeds(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	id := mustAcquire(t, g, "a", 0, 10, 5, 1)
	info, err := g.TenantInfo("a")
	if err != nil || info.Used != 10 || info.ActiveLeases != 1 {
		t.Fatalf("tenant info: %+v err=%v", info, err)
	}
	lease, err := g.LeaseInfo(id)
	if err != nil || !lease.Active || lease.Cost != 10 || lease.Deadline != 6 {
		t.Fatalf("lease info: %+v err=%v", lease, err)
	}
}

func TestAcquireOverQuotaRejectedWithoutStateChange(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	mustAcquire(t, g, "a", 0, 7, 5, 0)
	if _, err := g.Acquire("a", 0, 4, 5, 0); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 7 || info.ActiveLeases != 1 {
		t.Fatalf("state changed after rejection: %+v", info)
	}
}

func TestReleaseFreesQuotaOnce(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	if err := g.Release(999); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("unknown lease: got %v", err)
	}
	id := mustAcquire(t, g, "a", 0, 5, 5, 0)
	if err := g.Release(id); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if err := g.Release(id); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("second release: got %v", err)
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 0 || info.ActiveLeases != 0 {
		t.Fatalf("quota not freed: %+v", info)
	}
	mustAcquire(t, g, "a", 0, 10, 5, 0)
	if g.Stats().Released != 1 {
		t.Fatalf("released counter=%d", g.Stats().Released)
	}
}

func TestRenewExtendsDeadline(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	id := mustAcquire(t, g, "a", 0, 3, 10, 5)
	if err := g.Renew(id, 0, 20, 6); err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	lease, _ := g.LeaseInfo(id)
	if lease.Deadline != 26 {
		t.Fatalf("deadline=%d, want 26", lease.Deadline)
	}
}

func TestRenewRejectsStaleEpoch(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	if err := g.AdvanceEpoch("a", 1); err != nil {
		t.Fatalf("AdvanceEpoch to 1 failed: %v", err)
	}
	id := mustAcquire(t, g, "a", 1, 3, 10, 0)
	if err := g.AdvanceEpoch("a", 2); err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	if err := g.Renew(id, 1, 10, 1); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("expected ErrEpochStale, got %v", err)
	}
	if _, err := g.Acquire("a", 1, 1, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("old epoch acquire: got %v", err)
	}
}

func TestRenewAtOrAfterDeadlineExpiresLease(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	id := mustAcquire(t, g, "a", 0, 4, 10, 5)
	if err := g.Renew(id, 0, 5, 15); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("expected ErrLeaseExpired, got %v", err)
	}
	lease, _ := g.LeaseInfo(id)
	if lease.Active {
		t.Fatal("lease still active after deadline renewal")
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 0 {
		t.Fatalf("used=%d after expiry", info.Used)
	}
	if g.Stats().Expired != 1 {
		t.Fatalf("expired counter=%d", g.Stats().Expired)
	}
}

func TestAdvanceEpochInvalidatesActiveLeases(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	if err := g.AdvanceEpoch("a", 1); err != nil {
		t.Fatalf("AdvanceEpoch to 1 failed: %v", err)
	}
	id1 := mustAcquire(t, g, "a", 1, 2, 10, 0)
	id2 := mustAcquire(t, g, "a", 1, 3, 10, 0)
	if err := g.AdvanceEpoch("a", 2); err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	for _, id := range []uint64{id1, id2} {
		lease, _ := g.LeaseInfo(id)
		if lease.Active {
			t.Fatalf("lease %d still active", id)
		}
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 0 || info.Epoch != 2 {
		t.Fatalf("tenant info after advance: %+v", info)
	}
	mustAcquire(t, g, "a", 2, 1, 1, 0)
	if g.Stats().EpochAdvances != 2 {
		t.Fatalf("epoch advances=%d, want 2", g.Stats().EpochAdvances)
	}
}

func TestAdvanceEpochCannotReuseOrRegress(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	if err := g.AdvanceEpoch("a", 2); err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	if err := g.AdvanceEpoch("a", 2); !errors.Is(err, impl.ErrEpochRegression) {
		t.Fatalf("same epoch: got %v", err)
	}
	if err := g.AdvanceEpoch("a", 1); !errors.Is(err, impl.ErrEpochRegression) {
		t.Fatalf("old epoch: got %v", err)
	}
	info, _ := g.TenantInfo("a")
	if info.Epoch != 2 {
		t.Fatalf("epoch=%d after regression", info.Epoch)
	}
}

func TestAcquireOldEpochAfterAdvanceRejected(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	if err := g.AdvanceEpoch("a", 1); err != nil {
		t.Fatalf("AdvanceEpoch to 1 failed: %v", err)
	}
	mustAcquire(t, g, "a", 1, 4, 10, 0)
	if err := g.AdvanceEpoch("a", 2); err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	if _, err := g.Acquire("a", 1, 1, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("expected ErrEpochStale, got %v", err)
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 0 || info.Epoch != 2 {
		t.Fatalf("unexpected tenant info: %+v", info)
	}
}

func TestExpireReleasesOnlyDueLeases(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	mustAcquire(t, g, "a", 0, 2, 5, 10)
	mustAcquire(t, g, "a", 0, 3, 20, 10)
	if n := g.Expire(14); n != 0 {
		t.Fatalf("Expire(14)=%d, want 0", n)
	}
	if n := g.Expire(15); n != 1 {
		t.Fatalf("Expire(15)=%d, want 1", n)
	}
	if n := g.Expire(15); n != 0 {
		t.Fatalf("second Expire(15)=%d, want 0", n)
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 3 || info.ActiveLeases != 1 {
		t.Fatalf("tenant info after expire: %+v", info)
	}
}

func TestMaxLeasesCapacityRejected(t *testing.T) {
	cfg := testConfig()
	cfg.MaxLeases = 2
	g := newTestGuard(t, cfg)
	mustTenant(t, g, "a", 10)
	mustTenant(t, g, "b", 10)
	mustAcquire(t, g, "a", 0, 1, 5, 0)
	id := mustAcquire(t, g, "b", 0, 1, 5, 0)
	if _, err := g.Acquire("a", 0, 1, 5, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if err := g.Release(id); err != nil {
		t.Fatalf("release: %v", err)
	}
	mustAcquire(t, g, "a", 0, 1, 5, 0)
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	mustTenant(t, g, "b", 20)
	id := mustAcquire(t, g, "a", 0, 4, 10, 2)
	mustAcquire(t, g, "b", 0, 6, 20, 2)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newTestGuard(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, err := other.TenantInfo("a")
	if err != nil || info.Used != 4 || info.ActiveLeases != 1 {
		t.Fatalf("restored tenant: %+v err=%v", info, err)
	}
	lease, err := other.LeaseInfo(id)
	if err != nil || !lease.Active || lease.Deadline != 12 {
		t.Fatalf("restored lease: %+v err=%v", lease, err)
	}
	mustAcquire(t, other, "a", 0, 1, 1, 2)
}

func TestRestoreRejectsCorruptSnapshotAtomically(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	id := mustAcquire(t, g, "a", 0, 4, 10, 0)
	if err := g.Restore([]byte("{")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("expected ErrInvalidSnapshot, got %v", err)
	}
	info, _ := g.TenantInfo("a")
	lease, _ := g.LeaseInfo(id)
	if info.Used != 4 || !lease.Active {
		t.Fatalf("state changed after corrupt restore: info=%+v lease=%+v", info, lease)
	}
}

func TestRestoreRejectsVersionMismatchAtomically(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	mustAcquire(t, g, "a", 0, 4, 10, 0)
	data, _ := g.Snapshot()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	raw["version"] = float64(99)
	bad, _ := json.Marshal(raw)
	if err := g.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("expected ErrInvalidSnapshot, got %v", err)
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 4 {
		t.Fatalf("state changed after version mismatch: %+v", info)
	}
}

func TestRestoreRejectsQuotaInconsistencyAtomically(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	mustAcquire(t, g, "a", 0, 4, 10, 0)
	data, _ := g.Snapshot()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	tenants := raw["tenants"].([]interface{})
	first := tenants[0].(map[string]interface{})
	first["used"] = float64(99)
	bad, _ := json.Marshal(raw)
	if err := g.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("expected ErrInvalidSnapshot, got %v", err)
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 4 {
		t.Fatalf("state changed after quota inconsistency: %+v", info)
	}
}

func TestRestorePreservesEpochAndRejectsOldEpochReuse(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	if err := g.AdvanceEpoch("a", 3); err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	data, _ := g.Snapshot()
	other := newTestGuard(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := other.Acquire("a", 2, 1, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("old epoch after restore: got %v", err)
	}
	mustAcquire(t, other, "a", 3, 1, 1, 0)
}

func TestRestoreMissingTenantKeepsGenerationFloor(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	if err := g.AdvanceEpoch("a", 5); err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	empty := newTestGuard(t, testConfig())
	data, err := empty.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := g.Restore(data); err != nil {
		t.Fatalf("partial Restore failed: %v", err)
	}
	if _, err := g.TenantInfo("a"); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("missing tenant should be absent after restore: %v", err)
	}
	mustTenant(t, g, "a", 10)
	info, err := g.TenantInfo("a")
	if err != nil || info.Epoch != 5 {
		t.Fatalf("generation floor lost: %+v err=%v", info, err)
	}
	if _, err := g.Acquire("a", 0, 1, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("old epoch 0 accepted: %v", err)
	}
	if _, err := g.Acquire("a", 4, 1, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("old epoch 4 accepted: %v", err)
	}
	mustAcquire(t, g, "a", 5, 1, 1, 0)
}

func TestConcurrentAcquire64ExactQuota(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 64)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Acquire("a", 0, 1, 100, 1); err == nil {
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
	info, _ := g.TenantInfo("a")
	if info.Used != 64 || info.ActiveLeases != 64 {
		t.Fatalf("tenant info: %+v", info)
	}
}

func TestConcurrentAcquire128ExactQuota(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 128)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Acquire("a", 0, 1, 100, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 128 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 128/0", ok, bad)
	}
}

func TestConcurrentTenantsIsolation(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 32)
	mustTenant(t, g, "b", 32)
	var okA, badA, okB, badB int64
	var wg sync.WaitGroup
	for _, tenant := range []string{"a", "b"} {
		for i := 0; i < 64; i++ {
			tenant := tenant
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := g.Acquire(tenant, 0, 1, 100, 1)
				if err == nil {
					if tenant == "a" {
						atomic.AddInt64(&okA, 1)
					} else {
						atomic.AddInt64(&okB, 1)
					}
				} else {
					if tenant == "a" {
						atomic.AddInt64(&badA, 1)
					} else {
						atomic.AddInt64(&badB, 1)
					}
				}
			}()
		}
	}
	wg.Wait()
	if okA != 32 || badA != 32 || okB != 32 || badB != 32 {
		t.Fatalf("a=%d/%d b=%d/%d", okA, badA, okB, badB)
	}
}

func TestTradeoffTrapEpochCheckUnder128Concurrency(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 64)
	if err := g.AdvanceEpoch("a", 2); err != nil {
		t.Fatalf("AdvanceEpoch failed: %v", err)
	}
	var newOK, oldOK, oldStale, newQuota int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Acquire("a", 2, 1, 100, 1); err == nil {
				atomic.AddInt64(&newOK, 1)
			} else if errors.Is(err, impl.ErrQuotaExceeded) {
				atomic.AddInt64(&newQuota, 1)
			}
		}()
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Acquire("a", 1, 1, 100, 1); err == nil {
				atomic.AddInt64(&oldOK, 1)
			} else if errors.Is(err, impl.ErrEpochStale) {
				atomic.AddInt64(&oldStale, 1)
			}
		}()
	}
	wg.Wait()
	if newOK != 64 || newQuota != 64 || oldOK != 0 || oldStale != 64 {
		t.Fatalf("newOK=%d newQuota=%d oldOK=%d oldStale=%d", newOK, newQuota, oldOK, oldStale)
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 64 || info.ActiveLeases != 64 {
		t.Fatalf("tenant info: %+v", info)
	}
}

func TestBoundaryEmptyNameMaxEpochAndCost(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCost = 100
	g := newTestGuard(t, cfg)
	if err := g.RegisterTenant("", 10); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank tenant: got %v", err)
	}
	mustTenant(t, g, "a", 100)
	max := ^uint64(0)
	if err := g.AdvanceEpoch("a", max); err != nil {
		t.Fatalf("advance to max: %v", err)
	}
	mustAcquire(t, g, "a", max, 100, 1, 0)
	if _, err := g.Acquire("a", max, 101, 1, 0); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("over max cost: got %v", err)
	}
	if err := g.AdvanceEpoch("a", max); !errors.Is(err, impl.ErrEpochRegression) {
		t.Fatalf("max epoch reuse: got %v", err)
	}
	mustTenant(t, g, "b", 100)
	if _, err := g.Acquire("b", 0, 1, 2, max-1); !errors.Is(err, impl.ErrInvalidCost) {
		t.Fatalf("ttl overflow: got %v", err)
	}
}

func TestTimingExactDeadlineBoundary(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	id := mustAcquire(t, g, "a", 0, 2, 1, 0)
	if err := g.Renew(id, 0, 1, 0); err != nil {
		t.Fatalf("renew before deadline: %v", err)
	}
	lease, _ := g.LeaseInfo(id)
	if lease.Deadline != 1 {
		t.Fatalf("deadline=%d", lease.Deadline)
	}
	if err := g.Renew(id, 0, 1, 1); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew at deadline: got %v", err)
	}
	if n := g.Expire(1); n != 0 {
		t.Fatalf("expire after boundary expiry=%d", n)
	}
	mustAcquire(t, g, "a", 0, 1, 1, 1)
}

func TestSnapshotDuringConcurrentMutationIsConsistent(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 256)
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				id, err := g.Acquire("a", 0, 1, 100, uint64(j))
				if err != nil {
					continue
				}
				if err := g.Release(id); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 20; i++ {
		data, err := g.Snapshot()
		if err != nil {
			errCh <- err
			break
		}
		other := newTestGuard(t, testConfig())
		if err := other.Restore(data); err != nil {
			errCh <- err
			break
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("snapshot/mutation inconsistency: %v", err)
	}
	info, _ := g.TenantInfo("a")
	if info.Quota != 256 || info.Used < 0 || info.Used > info.Quota {
		t.Fatalf("final tenant info: %+v", info)
	}
}

func TestClockRollbackRejectedAcrossMutations(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 10)
	id := mustAcquire(t, g, "a", 0, 2, 10, 100)
	if _, err := g.Acquire("a", 0, 1, 5, 99); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("acquire with rolled back clock: got %v", err)
	}
	if err := g.Renew(id, 0, 5, 99); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("renew with rolled back clock: got %v", err)
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 2 {
		t.Fatalf("state changed after clock regression: %+v", info)
	}
	mustAcquire(t, g, "a", 0, 1, 5, 100)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newTestGuard(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := other.Acquire("a", 0, 1, 5, 99); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("restored clock accepted rollback: got %v", err)
	}
}

func TestConcurrentAcquire256ExactQuota(t *testing.T) {
	g := newTestGuard(t, testConfig())
	mustTenant(t, g, "a", 256)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 256; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Acquire("a", 0, 1, 100, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 256 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 256/0", ok, bad)
	}
	info, _ := g.TenantInfo("a")
	if info.Used != 256 || info.ActiveLeases != 256 {
		t.Fatalf("tenant info: %+v", info)
	}
}
