package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-10"
)

func testConfig() impl.Config {
	return impl.Config{MaxTenants: 16, MaxLocks: 4096, MaxWaiters: 64}
}

func newTestTable(t *testing.T, cfg impl.Config) *impl.Table {
	t.Helper()
	tbl, err := impl.NewTable(cfg)
	if err != nil {
		t.Fatalf("NewTable failed: %v", err)
	}
	if tbl == nil {
		t.Fatal("NewTable returned nil")
	}
	return tbl
}

func mustTenant(t *testing.T, tbl *impl.Table, name string, quota int) {
	t.Helper()
	if err := tbl.AddTenant(name, quota); err != nil {
		t.Fatalf("AddTenant(%q, %d) failed: %v", name, quota, err)
	}
}

func mustLock(t *testing.T, tbl *impl.Table, tenant string, generation uint64, path string, mode impl.LockMode) uint64 {
	t.Helper()
	id, err := tbl.Lock(tenant, generation, path, mode)
	if err != nil {
		t.Fatalf("Lock(%q, %d, %q, %d) failed: %v", tenant, generation, path, mode, err)
	}
	return id
}

func mustLockWait(t *testing.T, tbl *impl.Table, tenant string, generation uint64, path string, mode impl.LockMode, now, timeout uint64) impl.Ticket {
	t.Helper()
	ticket, err := tbl.LockWait(tenant, generation, path, mode, now, timeout)
	if err != nil {
		t.Fatalf("LockWait(%q, %d, %q, %d, %d, %d) failed: %v", tenant, generation, path, mode, now, timeout, err)
	}
	return ticket
}

func mustUpgradeWait(t *testing.T, tbl *impl.Table, id uint64, now, timeout uint64) impl.Ticket {
	t.Helper()
	ticket, err := tbl.UpgradeWait(id, now, timeout)
	if err != nil {
		t.Fatalf("UpgradeWait(%d, %d, %d) failed: %v", id, now, timeout, err)
	}
	return ticket
}

func decodeSnapshot(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	return raw
}

func encodeSnapshot(t *testing.T, raw map[string]interface{}) []byte {
	t.Helper()
	out, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	return out
}

func raiseMax(ptr *int64, v int64) {
	for {
		cur := atomic.LoadInt64(ptr)
		if v <= cur || atomic.CompareAndSwapInt64(ptr, cur, v) {
			return
		}
	}
}

func TestNewTableRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxTenants: -1, MaxLocks: 1, MaxWaiters: 1},
		{MaxTenants: 1, MaxLocks: 0, MaxWaiters: 1},
		{MaxTenants: 1, MaxLocks: 1, MaxWaiters: -1},
	}
	for i, cfg := range cases {
		if _, err := impl.NewTable(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
	tbl, err := impl.NewTable(impl.Config{MaxTenants: 1, MaxLocks: 1, MaxWaiters: 0})
	if err != nil || tbl == nil {
		t.Fatalf("zero wait budget should be valid: %v", err)
	}
	if s := tbl.Stats(); s.Tenants != 0 || s.ActiveLocks != 0 || s.Waiters != 0 {
		t.Fatalf("fresh table stats: %+v", s)
	}
}

func TestAddTenantValidationDuplicateAndCapacity(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	if err := tbl.AddTenant("", 5); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank name: got %v", err)
	}
	if err := tbl.AddTenant("a", 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero quota: got %v", err)
	}
	if err := tbl.AddTenant("a", -3); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative quota: got %v", err)
	}
	mustTenant(t, tbl, "a", 10)
	if err := tbl.AddTenant("a", 20); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate tenant: got %v", err)
	}
	info, err := tbl.TenantInfo("a")
	if err != nil || info.Quota != 10 || info.Used != 0 || info.Pending != 0 || info.Generation != 0 {
		t.Fatalf("tenant info: %+v err=%v", info, err)
	}
	if _, err := tbl.TenantInfo("ghost"); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("unknown tenant info: got %v", err)
	}
	if s := tbl.Stats(); s.Tenants != 1 || s.Rejected != 4 {
		t.Fatalf("stats after tenant churn: %+v", s)
	}
	small := newTestTable(t, impl.Config{MaxTenants: 1, MaxLocks: 4, MaxWaiters: 4})
	mustTenant(t, small, "x", 4)
	if err := small.AddTenant("y", 4); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("tenant capacity: got %v", err)
	}
	if s := small.Stats(); s.Tenants != 1 || s.Rejected != 1 {
		t.Fatalf("small table stats: %+v", s)
	}
}

func TestLockRejectsUnknownTenantStaleGenerationAndInvalidMode(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	if _, err := tbl.Lock("ghost", 0, "/p", impl.ModeShared); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("unknown tenant: got %v", err)
	}
	mustTenant(t, tbl, "a", 10)
	if err := tbl.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	if _, err := tbl.Lock("a", 1, "/p", impl.ModeShared); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale generation: got %v", err)
	}
	if _, err := tbl.Lock("a", 2, "", impl.ModeShared); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path: got %v", err)
	}
	if _, err := tbl.Lock("a", 2, "/p", impl.LockMode(0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero mode: got %v", err)
	}
	if _, err := tbl.Lock("a", 2, "/p", impl.LockMode(9)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown mode: got %v", err)
	}
	id := mustLock(t, tbl, "a", 2, "/p", impl.ModeExclusive)
	info, err := tbl.TenantInfo("a")
	if err != nil || info.Used != 1 || info.Pending != 0 || info.Generation != 2 {
		t.Fatalf("tenant info: %+v err=%v", info, err)
	}
	lock, err := tbl.LockInfo(id)
	if err != nil || lock.Tenant != "a" || lock.Path != "/p" || lock.Mode != impl.ModeExclusive || lock.Generation != 2 || !lock.Active {
		t.Fatalf("lock info: %+v err=%v", lock, err)
	}
	if _, err := tbl.LockInfo(4242); !errors.Is(err, impl.ErrLockUnknown) {
		t.Fatalf("unknown lock info: got %v", err)
	}
	if s := tbl.Stats(); s.Rejected != 5 {
		t.Fatalf("rejected=%d, want 5", s.Rejected)
	}
}

func TestLockRejectsQuotaAndGlobalCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxLocks = 2
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "a", 2)
	mustTenant(t, tbl, "b", 5)
	id1 := mustLock(t, tbl, "a", 0, "/1", impl.ModeShared)
	mustLock(t, tbl, "a", 0, "/2", impl.ModeExclusive)
	if _, err := tbl.Lock("a", 0, "/3", impl.ModeShared); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("quota: got %v", err)
	}
	info, _ := tbl.TenantInfo("a")
	if info.Used != 2 || info.Pending != 0 {
		t.Fatalf("tenant state changed after quota rejection: %+v", info)
	}
	if _, err := tbl.Lock("b", 0, "/3", impl.ModeShared); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity: got %v", err)
	}
	infoB, _ := tbl.TenantInfo("b")
	if infoB.Used != 0 {
		t.Fatalf("tenant b used=%d after capacity rejection", infoB.Used)
	}
	if err := tbl.Unlock(id1); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	mustLock(t, tbl, "a", 0, "/4", impl.ModeShared)
	if _, err := tbl.Lock("b", 0, "/3", impl.ModeShared); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity after refill: got %v", err)
	}
	if s := tbl.Stats(); s.ActiveLocks != 2 || s.LocksAcquired != 3 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestSharedCompatibilityExclusiveConflict(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 5)
	mustTenant(t, tbl, "b", 5)
	id1 := mustLock(t, tbl, "a", 0, "/shared", impl.ModeShared)
	mustLock(t, tbl, "b", 0, "/shared", impl.ModeShared)
	if _, err := tbl.Lock("a", 0, "/shared", impl.ModeExclusive); !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("exclusive over shared: got %v", err)
	}
	id3 := mustLock(t, tbl, "a", 0, "/locked", impl.ModeExclusive)
	if _, err := tbl.Lock("b", 0, "/locked", impl.ModeShared); !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("shared over exclusive: got %v", err)
	}
	if _, err := tbl.Lock("b", 0, "/locked", impl.ModeExclusive); !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("exclusive over exclusive: got %v", err)
	}
	if _, err := tbl.Lock("b", 0, "/free", impl.LockMode(3)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid mode: got %v", err)
	}
	l1, _ := tbl.LockInfo(id1)
	l3, _ := tbl.LockInfo(id3)
	if l1.Mode != impl.ModeShared || l3.Mode != impl.ModeExclusive || !l3.Active {
		t.Fatalf("lock modes: %+v %+v", l1, l3)
	}
	if s := tbl.Stats(); s.ActiveLocks != 3 {
		t.Fatalf("active locks=%d, want 3", s.ActiveLocks)
	}
	infoA, _ := tbl.TenantInfo("a")
	infoB, _ := tbl.TenantInfo("b")
	if infoA.Used != 2 || infoB.Used != 1 {
		t.Fatalf("tenant usage: a=%+v b=%+v", infoA, infoB)
	}
}

func TestUnlockRejectsUnknownDoubleReleaseFreesQuotaAndMonotonicIDs(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 1)
	if err := tbl.Unlock(777); !errors.Is(err, impl.ErrLockUnknown) {
		t.Fatalf("unknown unlock: got %v", err)
	}
	id1 := mustLock(t, tbl, "a", 0, "/p", impl.ModeShared)
	if err := tbl.Unlock(id1); err != nil {
		t.Fatalf("first unlock failed: %v", err)
	}
	info, _ := tbl.TenantInfo("a")
	if info.Used != 0 {
		t.Fatalf("used=%d after unlock", info.Used)
	}
	if err := tbl.Unlock(id1); !errors.Is(err, impl.ErrLockReleased) {
		t.Fatalf("double unlock: got %v", err)
	}
	id2 := mustLock(t, tbl, "a", 0, "/p", impl.ModeShared)
	if id2 <= id1 {
		t.Fatalf("lock ids not monotonic: %d then %d", id1, id2)
	}
	old, _ := tbl.LockInfo(id1)
	fresh, _ := tbl.LockInfo(id2)
	if old.Active || !fresh.Active {
		t.Fatalf("lock activity: old=%+v fresh=%+v", old, fresh)
	}
	if s := tbl.Stats(); s.LocksReleased != 1 || s.LocksAcquired != 2 || s.Rejected != 0 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestAdvanceGenerationInvalidatesLocks(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 5)
	mustTenant(t, tbl, "b", 2)
	id1 := mustLock(t, tbl, "a", 0, "/p", impl.ModeShared)
	id2 := mustLock(t, tbl, "a", 0, "/q", impl.ModeExclusive)
	id3 := mustLock(t, tbl, "a", 0, "/r", impl.ModeShared)
	if err := tbl.AdvanceGeneration("a", 1); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	for _, id := range []uint64{id1, id2, id3} {
		lock, _ := tbl.LockInfo(id)
		if lock.Active {
			t.Fatalf("lock %d still active after generation advance", id)
		}
	}
	info, _ := tbl.TenantInfo("a")
	if info.Used != 0 || info.Pending != 0 || info.Generation != 1 {
		t.Fatalf("tenant after advance: %+v", info)
	}
	if err := tbl.Unlock(id2); !errors.Is(err, impl.ErrLockReleased) {
		t.Fatalf("unlock invalidated lock: got %v", err)
	}
	if _, err := tbl.Lock("a", 0, "/p", impl.ModeShared); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation lock: got %v", err)
	}
	mustLock(t, tbl, "a", 1, "/q", impl.ModeExclusive)
	mustLock(t, tbl, "b", 0, "/p", impl.ModeExclusive)
	if s := tbl.Stats(); s.LocksInvalidated != 3 || s.GenerationAdvances != 1 || s.ActiveLocks != 2 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestAdvanceGenerationRegressionAndMaximum(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 2)
	if err := tbl.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("advance to 2 failed: %v", err)
	}
	if err := tbl.AdvanceGeneration("a", 2); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("same generation: got %v", err)
	}
	if err := tbl.AdvanceGeneration("a", 1); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("lower generation: got %v", err)
	}
	if err := tbl.AdvanceGeneration("ghost", 1); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("unknown tenant: got %v", err)
	}
	max := ^uint64(0)
	if err := tbl.AdvanceGeneration("a", max); err != nil {
		t.Fatalf("advance to max failed: %v", err)
	}
	id := mustLock(t, tbl, "a", max, "/p", impl.ModeShared)
	lock, _ := tbl.LockInfo(id)
	if lock.Generation != max {
		t.Fatalf("lock generation=%d, want max", lock.Generation)
	}
	if err := tbl.AdvanceGeneration("a", max); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("max generation reuse: got %v", err)
	}
	info, _ := tbl.TenantInfo("a")
	if info.Generation != max {
		t.Fatalf("generation=%d after failed regressions", info.Generation)
	}
}

func TestOldGenerationRejectedAcrossAllOperations(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 5)
	if err := tbl.AdvanceGeneration("a", 1); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	id := mustLock(t, tbl, "a", 1, "/p", impl.ModeShared)
	if _, err := tbl.Lock("a", 0, "/p2", impl.ModeShared); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation lock: got %v", err)
	}
	if _, err := tbl.LockWait("a", 0, "/p2", impl.ModeShared, 0, 5); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation wait: got %v", err)
	}
	if err := tbl.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("second advance failed: %v", err)
	}
	if err := tbl.Upgrade(id); !errors.Is(err, impl.ErrLockReleased) {
		t.Fatalf("upgrade of invalidated lock: got %v", err)
	}
	if _, err := tbl.UpgradeWait(id, 0, 5); !errors.Is(err, impl.ErrLockReleased) {
		t.Fatalf("upgrade wait of invalidated lock: got %v", err)
	}
	if _, err := tbl.LockWait("a", 1, "/p3", impl.ModeExclusive, 0, 5); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation exclusive wait: got %v", err)
	}
	mustLock(t, tbl, "a", 2, "/p3", impl.ModeExclusive)
}

func TestUpgradeSoleHolderSucceeds(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 3)
	mustTenant(t, tbl, "b", 3)
	id := mustLock(t, tbl, "a", 0, "/f", impl.ModeShared)
	if err := tbl.Upgrade(id); err != nil {
		t.Fatalf("Upgrade failed: %v", err)
	}
	lock, _ := tbl.LockInfo(id)
	if lock.Mode != impl.ModeExclusive || !lock.Active {
		t.Fatalf("lock after upgrade: %+v", lock)
	}
	if s := tbl.Stats(); s.Upgrades != 1 {
		t.Fatalf("upgrades=%d", s.Upgrades)
	}
	if _, err := tbl.Lock("b", 0, "/f", impl.ModeShared); !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("shared over upgraded exclusive: got %v", err)
	}
	if err := tbl.Upgrade(id); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("re-upgrade exclusive: got %v", err)
	}
	if err := tbl.Unlock(id); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	mustLock(t, tbl, "b", 0, "/f", impl.ModeShared)
}

func TestUpgradeConflictAndInvalidTarget(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 3)
	mustTenant(t, tbl, "b", 3)
	ia := mustLock(t, tbl, "a", 0, "/f", impl.ModeShared)
	mustLock(t, tbl, "b", 0, "/f", impl.ModeShared)
	if err := tbl.Upgrade(ia); !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("upgrade with other holder: got %v", err)
	}
	lock, _ := tbl.LockInfo(ia)
	if lock.Mode != impl.ModeShared || !lock.Active {
		t.Fatalf("failed upgrade changed mode: %+v", lock)
	}
	if err := tbl.Upgrade(9999); !errors.Is(err, impl.ErrLockUnknown) {
		t.Fatalf("upgrade unknown lock: got %v", err)
	}
	ex := mustLock(t, tbl, "a", 0, "/g", impl.ModeExclusive)
	if err := tbl.Upgrade(ex); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("upgrade exclusive lock: got %v", err)
	}
	if err := tbl.Unlock(ia); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	if err := tbl.Upgrade(ia); !errors.Is(err, impl.ErrLockReleased) {
		t.Fatalf("upgrade released lock: got %v", err)
	}
	if s := tbl.Stats(); s.Rejected != 4 {
		t.Fatalf("rejected=%d, want 4", s.Rejected)
	}
}

func TestUpgradeWaitPromotesOnRelease(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 3)
	mustTenant(t, tbl, "b", 3)
	ia := mustLock(t, tbl, "a", 0, "/f", impl.ModeShared)
	ib := mustLock(t, tbl, "b", 0, "/f", impl.ModeShared)
	ticket := mustUpgradeWait(t, tbl, ia, 1, 10)
	if ticket.Waiter == 0 || ticket.Lock != 0 {
		t.Fatalf("unexpected ticket: %+v", ticket)
	}
	lock, _ := tbl.LockInfo(ia)
	if lock.Mode != impl.ModeShared {
		t.Fatalf("queued upgrade already changed mode: %+v", lock)
	}
	info, err := tbl.WaiterInfo(ticket.Waiter)
	if err != nil || info.State != impl.WaiterPending || info.UpgradeLock != ia || info.Path != "/f" {
		t.Fatalf("waiter info: %+v err=%v", info, err)
	}
	if err := tbl.Unlock(ib); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	info, _ = tbl.WaiterInfo(ticket.Waiter)
	if info.State != impl.WaiterGranted || info.LockID != ia {
		t.Fatalf("waiter after release: %+v", info)
	}
	lock, _ = tbl.LockInfo(ia)
	if lock.Mode != impl.ModeExclusive {
		t.Fatalf("upgrade not promoted: %+v", lock)
	}
	if s := tbl.Stats(); s.Upgrades != 1 || s.WaitersGranted != 1 || s.Waiters != 0 {
		t.Fatalf("stats: %+v", s)
	}
	if _, err := tbl.Lock("b", 0, "/f", impl.ModeExclusive); !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("exclusive after promoted upgrade: got %v", err)
	}
}

func TestDualUpgradeDeadlockRejected(t *testing.T) {
	cfg := testConfig()
	cfg.MaxWaiters = 2
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "a", 4)
	mustTenant(t, tbl, "b", 4)
	mustTenant(t, tbl, "holder", 2)
	mustTenant(t, tbl, "c", 2)
	ia := mustLock(t, tbl, "a", 0, "/f", impl.ModeShared)
	ib := mustLock(t, tbl, "b", 0, "/f", impl.ModeShared)
	held := mustLock(t, tbl, "holder", 0, "/g", impl.ModeExclusive)
	ticket := mustUpgradeWait(t, tbl, ia, 0, 10)
	if _, err := tbl.UpgradeWait(ib, 0, 10); !errors.Is(err, impl.ErrDeadlock) {
		t.Fatalf("dual upgrade: expected ErrDeadlock, got %v", err)
	}
	lock, _ := tbl.LockInfo(ib)
	if lock.Mode != impl.ModeShared || !lock.Active {
		t.Fatalf("rejected upgrade changed lock: %+v", lock)
	}
	if s := tbl.Stats(); s.DeadlockRejections != 1 || s.Waiters != 1 ||
		s.WaitersGranted != 0 || s.WaitersCanceled != 0 || s.WaitersExpired != 0 {
		t.Fatalf("deadlock rejection left state behind: %+v", s)
	}
	// The rejected cycle must not hold a wait slot: exactly one slot is left
	// and it can be taken by an unrelated, legitimate wait.
	tc := mustLockWait(t, tbl, "c", 0, "/g", impl.ModeShared, 0, 10)
	if s := tbl.Stats(); s.Waiters != 2 {
		t.Fatalf("rejected deadlock consumed a wait slot: %+v", s)
	}
	if _, err := tbl.LockWait("c", 0, "/g", impl.ModeShared, 0, 10); !errors.Is(err, impl.ErrWaitLimit) {
		t.Fatalf("wait budget not exactly capped: got %v", err)
	}
	if err := tbl.Unlock(held); err != nil {
		t.Fatalf("Unlock held failed: %v", err)
	}
	cInfo, _ := tbl.WaiterInfo(tc.Waiter)
	if cInfo.State != impl.WaiterGranted {
		t.Fatalf("legitimate waiter blocked by deadlock residue: %+v", cInfo)
	}
	if err := tbl.Unlock(ib); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	info, _ := tbl.WaiterInfo(ticket.Waiter)
	if info.State != impl.WaiterGranted || info.LockID != ia {
		t.Fatalf("pending upgrade not promoted: %+v", info)
	}
	lock, _ = tbl.LockInfo(ia)
	if lock.Mode != impl.ModeExclusive {
		t.Fatalf("upgrade mode: %+v", lock)
	}
	if s := tbl.Stats(); s.Waiters != 0 || s.WaitersGranted != 2 || s.Upgrades != 1 || s.ActiveLocks != 2 {
		t.Fatalf("final stats: %+v", s)
	}
}

func TestRestoreUpgradeWaitDeadlockInterleave(t *testing.T) {
	cfg := testConfig()
	cfg.MaxWaiters = 8
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "a", 4)
	mustTenant(t, tbl, "b", 4)

	// A same-path double upgrade is rejected without leaving an edge behind.
	ia := mustLock(t, tbl, "a", 0, "/f", impl.ModeShared)
	ib := mustLock(t, tbl, "b", 0, "/f", impl.ModeShared)
	oldUp := mustUpgradeWait(t, tbl, ia, 0, 10)
	if _, err := tbl.UpgradeWait(ib, 0, 10); !errors.Is(err, impl.ErrDeadlock) {
		t.Fatalf("dual upgrade: expected ErrDeadlock, got %v", err)
	}
	if s := tbl.Stats(); s.Waiters != 1 || s.DeadlockRejections != 1 || s.WaitersGranted != 0 {
		t.Fatalf("stats after deadlock rejection: %+v", s)
	}
	oldSnapshot, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := tbl.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	// Replaying the old snapshot would roll generation 2 back to 0 and revive
	// the invalidated lock and waiter, so it must be rejected.
	if err := tbl.Restore(oldSnapshot); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("old generation replay: expected ErrInvalidSnapshot, got %v", err)
	}
	infoA, _ := tbl.TenantInfo("a")
	if infoA.Generation != 2 || infoA.Used != 0 || infoA.Pending != 0 {
		t.Fatalf("failed replay mutated tenant a: %+v", infoA)
	}
	lockA, _ := tbl.LockInfo(ia)
	if lockA.Active {
		t.Fatalf("failed replay revived old lock: %+v", lockA)
	}
	oldInfo, _ := tbl.WaiterInfo(oldUp.Waiter)
	if oldInfo.State != impl.WaiterCanceled || oldInfo.LockID != 0 {
		t.Fatalf("failed replay revived old waiter: %+v", oldInfo)
	}
	if s := tbl.Stats(); s.Waiters != 0 || s.WaitersCanceled != 1 || s.ActiveLocks != 1 {
		t.Fatalf("stats after failed replay: %+v", s)
	}
	if _, err := tbl.Lock("a", 0, "/f", impl.ModeShared); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation lock after replay: got %v", err)
	}
	if _, err := tbl.LockWait("a", 0, "/f", impl.ModeShared, 0, 5); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation wait after replay: got %v", err)
	}
	if err := tbl.Unlock(ib); err != nil {
		t.Fatalf("Unlock b failed: %v", err)
	}
	if s := tbl.Stats(); s.Waiters != 0 || s.ActiveLocks != 0 {
		t.Fatalf("deadlock residue after unlock: %+v", s)
	}
	mustLock(t, tbl, "a", 2, "/g", impl.ModeShared)

	// Restore a live snapshot that contains a pending upgrade, then promote it
	// through concurrent unlocks; quota must be counted exactly once.
	mustTenant(t, tbl, "d", 4)
	mustTenant(t, tbl, "e", 4)
	mustTenant(t, tbl, "g1", 4)
	mustTenant(t, tbl, "g2", 4)
	idh := mustLock(t, tbl, "d", 0, "/h", impl.ModeExclusive)
	we := mustLockWait(t, tbl, "e", 0, "/h", impl.ModeShared, 0, 10)
	iu1 := mustLock(t, tbl, "g1", 0, "/u", impl.ModeShared)
	iu2 := mustLock(t, tbl, "g2", 0, "/u", impl.ModeShared)
	upG := mustUpgradeWait(t, tbl, iu2, 0, 10)
	live, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	raw := decodeSnapshot(t, live)
	raw["next_id"] = float64(1)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("next id regression: got %v", err)
	}
	checkLive := func(stage string) {
		t.Helper()
		infoA, err := tbl.TenantInfo("a")
		if err != nil || infoA.Used != 1 || infoA.Pending != 0 {
			t.Fatalf("%s: tenant a changed: %+v err=%v", stage, infoA, err)
		}
		infoD, _ := tbl.TenantInfo("d")
		infoE, _ := tbl.TenantInfo("e")
		infoG2, _ := tbl.TenantInfo("g2")
		if infoD.Used != 1 || infoE.Pending != 1 || infoG2.Used != 1 || infoG2.Pending != 1 {
			t.Fatalf("%s: tenants changed: d=%+v e=%+v g2=%+v", stage, infoD, infoE, infoG2)
		}
		if s := tbl.Stats(); s.ActiveLocks != 4 || s.Waiters != 2 {
			t.Fatalf("%s: stats changed: %+v", stage, s)
		}
	}
	checkLive("failed restore")
	if err := tbl.Restore(live); err != nil {
		t.Fatalf("live Restore failed: %v", err)
	}
	checkLive("live restore")
	if _, err := tbl.WaiterInfo(oldUp.Waiter); !errors.Is(err, impl.ErrWaiterUnknown) {
		t.Fatalf("canceled waiter revived by restore: %v", err)
	}

	var released, already int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			switch err := tbl.Unlock(idh); {
			case err == nil:
				atomic.AddInt64(&released, 1)
			case errors.Is(err, impl.ErrLockReleased):
				atomic.AddInt64(&already, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if released != 1 || already != 15 {
		t.Fatalf("concurrent unlock: released=%d already=%d", released, already)
	}
	weInfo, _ := tbl.WaiterInfo(we.Waiter)
	if weInfo.State != impl.WaiterGranted {
		t.Fatalf("restored waiter not promoted once: %+v", weInfo)
	}
	infoE, _ := tbl.TenantInfo("e")
	if infoE.Used != 1 || infoE.Pending != 0 {
		t.Fatalf("quota double counted for e: %+v", infoE)
	}
	if s := tbl.Stats(); s.ActiveLocks != 4 || s.Waiters != 1 || s.WaitersGranted != 1 {
		t.Fatalf("stats after concurrent unlock: %+v", s)
	}
	if err := tbl.Unlock(iu1); err != nil {
		t.Fatalf("Unlock g1 failed: %v", err)
	}
	gInfo, _ := tbl.WaiterInfo(upG.Waiter)
	if gInfo.State != impl.WaiterGranted {
		t.Fatalf("restored upgrade not promoted: %+v", gInfo)
	}
	lockU, _ := tbl.LockInfo(iu2)
	if lockU.Mode != impl.ModeExclusive {
		t.Fatalf("restored upgrade mode: %+v", lockU)
	}
	infoG1, _ := tbl.TenantInfo("g1")
	infoG2, _ := tbl.TenantInfo("g2")
	if infoG1.Used != 0 || infoG2.Used != 1 || infoG2.Pending != 0 {
		t.Fatalf("quota after upgrade: g1=%+v g2=%+v", infoG1, infoG2)
	}
	if s := tbl.Stats(); s.ActiveLocks != 3 || s.Waiters != 0 || s.WaitersGranted != 2 || s.Upgrades != 1 {
		t.Fatalf("final interleave stats: %+v", s)
	}
}

func TestWaitLimitExactCap(t *testing.T) {
	cfg := testConfig()
	cfg.MaxWaiters = 2
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "holder", 2)
	mustTenant(t, tbl, "b", 2)
	mustTenant(t, tbl, "c", 2)
	mustTenant(t, tbl, "d", 2)
	holder := mustLock(t, tbl, "holder", 0, "/f", impl.ModeExclusive)
	mustLockWait(t, tbl, "b", 0, "/f", impl.ModeShared, 0, 10)
	mustLockWait(t, tbl, "c", 0, "/f", impl.ModeShared, 0, 10)
	if _, err := tbl.LockWait("d", 0, "/f", impl.ModeShared, 0, 10); !errors.Is(err, impl.ErrWaitLimit) {
		t.Fatalf("third waiter: got %v", err)
	}
	if _, err := tbl.LockWait("d", 0, "/f", impl.ModeExclusive, 0, 10); !errors.Is(err, impl.ErrWaitLimit) {
		t.Fatalf("fourth waiter: got %v", err)
	}
	if s := tbl.Stats(); s.Waiters != 2 || s.Rejected != 2 {
		t.Fatalf("stats: %+v", s)
	}
	if err := tbl.Unlock(holder); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	if s := tbl.Stats(); s.Waiters != 0 || s.ActiveLocks != 2 || s.WaitersGranted != 2 {
		t.Fatalf("stats after promotion: %+v", s)
	}
}

func TestWaitTimeoutBoundaryOverflowAndZero(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "holder", 2)
	mustTenant(t, tbl, "b", 4)
	holder := mustLock(t, tbl, "holder", 0, "/f", impl.ModeExclusive)
	ticket := mustLockWait(t, tbl, "b", 0, "/f", impl.ModeShared, 10, 5)
	info, _ := tbl.WaiterInfo(ticket.Waiter)
	if info.Deadline != 15 || info.State != impl.WaiterPending {
		t.Fatalf("waiter before deadline: %+v", info)
	}
	if n := tbl.ExpireWaits(14); n != 0 {
		t.Fatalf("ExpireWaits(14)=%d, want 0", n)
	}
	if n := tbl.ExpireWaits(15); n != 1 {
		t.Fatalf("ExpireWaits(15)=%d, want 1", n)
	}
	info, _ = tbl.WaiterInfo(ticket.Waiter)
	if info.State != impl.WaiterExpired || info.LockID != 0 {
		t.Fatalf("waiter after deadline: %+v", info)
	}
	if n := tbl.ExpireWaits(15); n != 0 {
		t.Fatalf("second ExpireWaits=%d, want 0", n)
	}
	if err := tbl.Unlock(holder); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	if s := tbl.Stats(); s.ActiveLocks != 0 || s.WaitersExpired != 1 || s.WaitersGranted != 0 {
		t.Fatalf("stats: %+v", s)
	}
	if _, err := tbl.LockWait("b", 0, "/f", impl.ModeShared, 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero timeout: got %v", err)
	}
	if _, err := tbl.LockWait("b", 0, "/f", impl.ModeShared, ^uint64(0)-2, 5); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("overflowing deadline: got %v", err)
	}
}

func TestWaitFairnessExclusiveAheadOfShared(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 4)
	mustTenant(t, tbl, "b", 4)
	mustTenant(t, tbl, "c", 4)
	ia := mustLock(t, tbl, "a", 0, "/f", impl.ModeShared)
	ib := mustLock(t, tbl, "b", 0, "/f", impl.ModeShared)
	up := mustUpgradeWait(t, tbl, ia, 0, 10)
	tc := mustLockWait(t, tbl, "c", 0, "/f", impl.ModeShared, 0, 10)
	if err := tbl.Unlock(ib); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	lock, _ := tbl.LockInfo(ia)
	if lock.Mode != impl.ModeExclusive {
		t.Fatalf("upgrade should jump the queue: %+v", lock)
	}
	info, _ := tbl.WaiterInfo(tc.Waiter)
	if info.State != impl.WaiterPending {
		t.Fatalf("shared waiter granted while exclusive held: %+v", info)
	}
	if err := tbl.Unlock(ia); err != nil {
		t.Fatalf("Unlock upgrade failed: %v", err)
	}
	info, _ = tbl.WaiterInfo(tc.Waiter)
	if info.State != impl.WaiterGranted || info.LockID == 0 {
		t.Fatalf("shared waiter after exclusive release: %+v", info)
	}
	upInfo, _ := tbl.WaiterInfo(up.Waiter)
	if upInfo.State != impl.WaiterGranted {
		t.Fatalf("upgrade waiter state: %+v", upInfo)
	}
	if s := tbl.Stats(); s.WaitersGranted != 2 || s.Upgrades != 1 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestCrossTenantWaitCycleDeadlock(t *testing.T) {
	cfg := testConfig()
	cfg.MaxWaiters = 2
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "a", 4)
	mustTenant(t, tbl, "b", 4)
	mustTenant(t, tbl, "c", 4)
	mustTenant(t, tbl, "d", 4)
	ia := mustLock(t, tbl, "a", 0, "/a", impl.ModeExclusive)
	ib := mustLock(t, tbl, "b", 0, "/b", impl.ModeExclusive)
	id := mustLock(t, tbl, "d", 0, "/d", impl.ModeExclusive)
	ticket := mustLockWait(t, tbl, "a", 0, "/b", impl.ModeExclusive, 0, 10)
	if _, err := tbl.LockWait("b", 0, "/a", impl.ModeExclusive, 0, 10); !errors.Is(err, impl.ErrDeadlock) {
		t.Fatalf("wait cycle: expected ErrDeadlock, got %v", err)
	}
	if s := tbl.Stats(); s.DeadlockRejections != 1 || s.Waiters != 1 ||
		s.WaitersCanceled != 0 || s.WaitersExpired != 0 {
		t.Fatalf("rejected cycle left state behind: %+v", s)
	}
	// The rejected request must not own a wait slot or a graph edge; an
	// unrelated wait can still take the remaining slot.
	tc := mustLockWait(t, tbl, "c", 0, "/d", impl.ModeShared, 0, 10)
	if s := tbl.Stats(); s.Waiters != 2 {
		t.Fatalf("rejected cycle consumed a wait slot: %+v", s)
	}
	if _, err := tbl.LockWait("c", 0, "/d", impl.ModeShared, 0, 10); !errors.Is(err, impl.ErrWaitLimit) {
		t.Fatalf("wait budget not exactly capped: got %v", err)
	}
	if err := tbl.Unlock(ib); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	info, _ := tbl.WaiterInfo(ticket.Waiter)
	if info.State != impl.WaiterGranted || info.LockID == 0 {
		t.Fatalf("queued waiter not promoted: %+v", info)
	}
	lock, _ := tbl.LockInfo(info.LockID)
	if lock.Mode != impl.ModeExclusive || lock.Path != "/b" {
		t.Fatalf("promoted lock: %+v", lock)
	}
	if _, err := tbl.Lock("b", 0, "/b", impl.ModeShared); !errors.Is(err, impl.ErrConflict) {
		t.Fatalf("shared over promoted exclusive: got %v", err)
	}
	if err := tbl.Unlock(id); err != nil {
		t.Fatalf("Unlock d failed: %v", err)
	}
	cInfo, _ := tbl.WaiterInfo(tc.Waiter)
	if cInfo.State != impl.WaiterGranted || cInfo.LockID == 0 {
		t.Fatalf("unrelated waiter lost to residual edge: %+v", cInfo)
	}
	if s := tbl.Stats(); s.Waiters != 0 || s.WaitersGranted != 2 || s.ActiveLocks != 3 {
		t.Fatalf("final stats: %+v", s)
	}
	if err := tbl.Unlock(ia); err != nil {
		t.Fatalf("Unlock a failed: %v", err)
	}
}

func TestGenerationAdvanceCancelsWaiters(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "holder", 2)
	mustTenant(t, tbl, "b", 4)
	holder := mustLock(t, tbl, "holder", 0, "/f", impl.ModeExclusive)
	ticket := mustLockWait(t, tbl, "b", 0, "/f", impl.ModeShared, 0, 30)
	info, _ := tbl.WaiterInfo(ticket.Waiter)
	if info.State != impl.WaiterPending {
		t.Fatalf("waiter not pending: %+v", info)
	}
	if err := tbl.AdvanceGeneration("b", 1); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	info, _ = tbl.WaiterInfo(ticket.Waiter)
	if info.State != impl.WaiterCanceled || info.LockID != 0 {
		t.Fatalf("waiter after generation advance: %+v", info)
	}
	if s := tbl.Stats(); s.WaitersCanceled != 1 || s.Waiters != 0 {
		t.Fatalf("stats: %+v", s)
	}
	if _, err := tbl.LockWait("b", 0, "/f", impl.ModeShared, 0, 5); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation wait: got %v", err)
	}
	fresh := mustLockWait(t, tbl, "b", 1, "/f", impl.ModeShared, 0, 5)
	if err := tbl.Unlock(holder); err != nil {
		t.Fatalf("Unlock failed: %v", err)
	}
	freshInfo, _ := tbl.WaiterInfo(fresh.Waiter)
	if freshInfo.State != impl.WaiterGranted {
		t.Fatalf("fresh waiter: %+v", freshInfo)
	}
	if _, err := tbl.WaiterInfo(987654); !errors.Is(err, impl.ErrWaiterUnknown) {
		t.Fatalf("unknown waiter: got %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := testConfig()
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "a", 8)
	mustTenant(t, tbl, "b", 4)
	mustTenant(t, tbl, "c", 4)
	if err := tbl.AdvanceGeneration("a", 3); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	ia1 := mustLock(t, tbl, "a", 3, "/p1", impl.ModeShared)
	ia2 := mustLock(t, tbl, "a", 3, "/p2", impl.ModeExclusive)
	ib1 := mustLock(t, tbl, "b", 0, "/p1", impl.ModeShared)
	mustLock(t, tbl, "b", 0, "/p3", impl.ModeExclusive)
	tc := mustLockWait(t, tbl, "c", 0, "/p2", impl.ModeShared, 0, 10)
	up := mustUpgradeWait(t, tbl, ia1, 0, 10)

	first, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	second, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("Snapshot is not deterministic")
	}

	other := newTestTable(t, cfg)
	if err := other.Restore(first); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	infoA, _ := other.TenantInfo("a")
	infoB, _ := other.TenantInfo("b")
	infoC, _ := other.TenantInfo("c")
	if infoA.Quota != 8 || infoA.Used != 2 || infoA.Pending != 1 || infoA.Generation != 3 {
		t.Fatalf("restored a: %+v", infoA)
	}
	if infoB.Quota != 4 || infoB.Used != 2 || infoB.Pending != 0 {
		t.Fatalf("restored b: %+v", infoB)
	}
	if infoC.Used != 0 || infoC.Pending != 1 {
		t.Fatalf("restored c: %+v", infoC)
	}
	lockA2, _ := other.LockInfo(ia2)
	if !lockA2.Active || lockA2.Mode != impl.ModeExclusive || lockA2.Generation != 3 || lockA2.Path != "/p2" {
		t.Fatalf("restored lock: %+v", lockA2)
	}
	wc, _ := other.WaiterInfo(tc.Waiter)
	wu, _ := other.WaiterInfo(up.Waiter)
	if wc.State != impl.WaiterPending || wc.Path != "/p2" {
		t.Fatalf("restored shared waiter: %+v", wc)
	}
	if wu.State != impl.WaiterPending || wu.UpgradeLock != ia1 {
		t.Fatalf("restored upgrade waiter: %+v", wu)
	}
	if s := other.Stats(); s.ActiveLocks != 4 || s.Waiters != 2 {
		t.Fatalf("restored stats: %+v", s)
	}

	if err := other.Unlock(ib1); err != nil {
		t.Fatalf("restored Unlock failed: %v", err)
	}
	lockA1, _ := other.LockInfo(ia1)
	if lockA1.Mode != impl.ModeExclusive {
		t.Fatalf("restored upgrade did not promote: %+v", lockA1)
	}
	if err := other.Unlock(ia2); err != nil {
		t.Fatalf("restored Unlock p2 failed: %v", err)
	}
	granted, _ := other.WaiterInfo(tc.Waiter)
	if granted.State != impl.WaiterGranted || granted.LockID == 0 {
		t.Fatalf("restored shared waiter not promoted: %+v", granted)
	}
	newID := mustLock(t, other, "c", 0, "/p4", impl.ModeShared)
	if newID <= up.Waiter || newID <= tc.Waiter || newID <= ib1 {
		t.Fatalf("restored next id not monotonic: new=%d", newID)
	}
	original, _ := tbl.LockInfo(ia1)
	if original.Mode != impl.ModeShared {
		t.Fatalf("source table mutated by Restore: %+v", original)
	}
}

func TestRestoreRejectsCorruptVersionAndConfigAtomically(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 5)
	id := mustLock(t, tbl, "a", 0, "/p", impl.ModeShared)
	good, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	checkIntact := func(stage string) {
		t.Helper()
		info, err := tbl.TenantInfo("a")
		if err != nil || info.Used != 1 || info.Pending != 0 {
			t.Fatalf("%s: tenant state changed: %+v err=%v", stage, info, err)
		}
		lock, err := tbl.LockInfo(id)
		if err != nil || !lock.Active || lock.Path != "/p" {
			t.Fatalf("%s: lock state changed: %+v err=%v", stage, lock, err)
		}
	}
	if err := tbl.Restore([]byte("{")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("corrupt json: got %v", err)
	}
	checkIntact("corrupt json")

	raw := decodeSnapshot(t, good)
	raw["version"] = float64(99)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("version mismatch: got %v", err)
	}
	checkIntact("version")

	raw = decodeSnapshot(t, good)
	raw["config"].(map[string]interface{})["max_locks"] = float64(0)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("zero max_locks: got %v", err)
	}
	checkIntact("max_locks")

	raw = decodeSnapshot(t, good)
	raw["config"].(map[string]interface{})["max_waiters"] = float64(-1)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("negative max_waiters: got %v", err)
	}
	checkIntact("max_waiters")

	raw = decodeSnapshot(t, good)
	raw["config"].(map[string]interface{})["max_tenants"] = float64(0)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("zero max_tenants: got %v", err)
	}
	checkIntact("max_tenants")
}

func TestRestoreRejectsGenerationQuotaAndDuplicateAtomically(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 5)
	if err := tbl.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	id := mustLock(t, tbl, "a", 2, "/p", impl.ModeShared)
	good, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	checkIntact := func(stage string) {
		t.Helper()
		info, err := tbl.TenantInfo("a")
		if err != nil || info.Used != 1 || info.Generation != 2 {
			t.Fatalf("%s: tenant state changed: %+v err=%v", stage, info, err)
		}
		lock, err := tbl.LockInfo(id)
		if err != nil || !lock.Active {
			t.Fatalf("%s: lock state changed: %+v err=%v", stage, lock, err)
		}
	}
	firstTenant := func(raw map[string]interface{}) map[string]interface{} {
		return raw["tenants"].([]interface{})[0].(map[string]interface{})
	}
	firstLock := func(raw map[string]interface{}) map[string]interface{} {
		return raw["locks"].([]interface{})[0].(map[string]interface{})
	}

	raw := decodeSnapshot(t, good)
	firstTenant(raw)["generation"] = float64(9)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("generation mismatch: got %v", err)
	}
	checkIntact("generation")

	raw = decodeSnapshot(t, good)
	firstLock(raw)["tenant"] = "ghost"
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("lock tenant unknown: got %v", err)
	}
	checkIntact("unknown lock tenant")

	raw = decodeSnapshot(t, good)
	firstTenant(raw)["quota"] = float64(0)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("zero quota: got %v", err)
	}
	checkIntact("zero quota")

	raw = decodeSnapshot(t, good)
	firstTenant(raw)["quota"] = float64(1)
	clone := map[string]interface{}{}
	for k, v := range firstLock(raw) {
		clone[k] = v
	}
	clone["id"] = float64(999)
	raw["locks"] = append(raw["locks"].([]interface{}), clone)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("quota sum: got %v", err)
	}
	checkIntact("quota sum")

	raw = decodeSnapshot(t, good)
	raw["tenants"] = append(raw["tenants"].([]interface{}), firstTenant(raw))
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("duplicate tenant: got %v", err)
	}
	checkIntact("duplicate tenant")

	raw = decodeSnapshot(t, good)
	raw["locks"] = append(raw["locks"].([]interface{}), firstLock(raw))
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("duplicate lock id: got %v", err)
	}
	checkIntact("duplicate lock id")
}

func TestRestoreFloorKeepsGenerationAndRejectsOldRevival(t *testing.T) {
	cfg := testConfig()
	cfg.MaxWaiters = 8
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "a", 4)
	mustTenant(t, tbl, "b", 4)
	ia := mustLock(t, tbl, "a", 0, "/p", impl.ModeShared)
	ibLock := mustLock(t, tbl, "b", 0, "/q", impl.ModeExclusive)
	wa := mustLockWait(t, tbl, "a", 0, "/q", impl.ModeExclusive, 0, 20)
	old, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := tbl.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	// The old snapshot carries generation 0 for tenant a and would revive the
	// invalidated lock and waiter, so the restore must be refused wholesale.
	if err := tbl.Restore(old); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("old generation replay: expected ErrInvalidSnapshot, got %v", err)
	}
	infoA, _ := tbl.TenantInfo("a")
	infoB, _ := tbl.TenantInfo("b")
	if infoA.Generation != 2 || infoA.Used != 0 || infoA.Pending != 0 {
		t.Fatalf("failed replay mutated tenant a: %+v", infoA)
	}
	if infoB.Used != 1 {
		t.Fatalf("failed replay mutated tenant b: %+v", infoB)
	}
	lockIA, _ := tbl.LockInfo(ia)
	if lockIA.Active {
		t.Fatalf("failed replay revived old lock: %+v", lockIA)
	}
	oldWaiter, _ := tbl.WaiterInfo(wa.Waiter)
	if oldWaiter.State != impl.WaiterCanceled || oldWaiter.LockID != 0 {
		t.Fatalf("failed replay revived old waiter: %+v", oldWaiter)
	}
	if s := tbl.Stats(); s.Waiters != 0 || s.WaitersCanceled != 1 || s.ActiveLocks != 1 {
		t.Fatalf("stats after failed replay: %+v", s)
	}
	if _, err := tbl.Lock("a", 0, "/q", impl.ModeShared); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation lock after replay: got %v", err)
	}
	if _, err := tbl.LockWait("a", 0, "/q", impl.ModeShared, 0, 5); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation wait after replay: got %v", err)
	}
	if _, err := tbl.WaiterInfo(wa.Waiter); err != nil {
		t.Fatalf("canceled waiter record vanished: %v", err)
	}
	if err := tbl.Unlock(0); !errors.Is(err, impl.ErrLockUnknown) {
		t.Fatalf("unknown unlock after replay: got %v", err)
	}
	// b's lock is released normally, then a takes a fresh generation-2 lock.
	if err := tbl.Unlock(ibLock); err != nil {
		t.Fatalf("Unlock b failed: %v", err)
	}
	la2 := mustLock(t, tbl, "a", 2, "/r", impl.ModeShared)
	cur, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	checkIntact := func(stage string) {
		t.Helper()
		info, err := tbl.TenantInfo("a")
		if err != nil || info.Used != 1 || info.Generation != 2 {
			t.Fatalf("%s: tenant a changed: %+v err=%v", stage, info, err)
		}
		infoB, _ := tbl.TenantInfo("b")
		if infoB.Used != 0 {
			t.Fatalf("%s: tenant b changed: %+v", stage, infoB)
		}
		lock, err := tbl.LockInfo(la2)
		if err != nil || !lock.Active {
			t.Fatalf("%s: fresh lock changed: %+v err=%v", stage, lock, err)
		}
		if s := tbl.Stats(); s.ActiveLocks != 1 || s.Waiters != 0 {
			t.Fatalf("%s: stats changed: %+v", stage, s)
		}
	}
	firstTenant := func(raw map[string]interface{}) map[string]interface{} {
		return raw["tenants"].([]interface{})[0].(map[string]interface{})
	}

	// A snapshot whose tenant a generation is lower than the live one.
	raw := decodeSnapshot(t, cur)
	firstTenant(raw)["generation"] = float64(1)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("lower generation snapshot: got %v", err)
	}
	checkIntact("lower generation")

	// A snapshot that drops a live tenant entirely.
	raw = decodeSnapshot(t, cur)
	tenants := raw["tenants"].([]interface{})
	keptTenants := make([]interface{}, 0, len(tenants))
	for _, item := range tenants {
		if item.(map[string]interface{})["name"] != "b" {
			keptTenants = append(keptTenants, item)
		}
	}
	raw["tenants"] = keptTenants
	locks := raw["locks"].([]interface{})
	keptLocks := make([]interface{}, 0, len(locks))
	for _, item := range locks {
		if item.(map[string]interface{})["tenant"] != "b" {
			keptLocks = append(keptLocks, item)
		}
	}
	raw["locks"] = keptLocks
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("missing live tenant: got %v", err)
	}
	checkIntact("missing tenant")

	// A current-generation tenant carrying an old-generation lock.
	raw = decodeSnapshot(t, cur)
	locks = raw["locks"].([]interface{})
	for _, item := range locks {
		lock := item.(map[string]interface{})
		if lock["id"] == float64(la2) {
			lock["generation"] = float64(0)
		}
	}
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("old generation lock: got %v", err)
	}
	checkIntact("old generation lock")

	// A snapshot whose next id does not advance past live ids.
	raw = decodeSnapshot(t, cur)
	raw["next_id"] = float64(1)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("next id regression: got %v", err)
	}
	checkIntact("next id")

	// A higher generation snapshot is legal and keeps state monotonic.
	src := newTestTable(t, cfg)
	mustTenant(t, src, "a", 4)
	if err := src.AdvanceGeneration("a", 3); err != nil {
		t.Fatalf("src advance failed: %v", err)
	}
	srcLock := mustLock(t, src, "a", 3, "/s", impl.ModeExclusive)
	srcData, err := src.Snapshot()
	if err != nil {
		t.Fatalf("src Snapshot failed: %v", err)
	}
	fresh := newTestTable(t, cfg)
	if err := fresh.Restore(srcData); err != nil {
		t.Fatalf("higher generation restore failed: %v", err)
	}
	freshInfo, _ := fresh.TenantInfo("a")
	if freshInfo.Generation != 3 || freshInfo.Used != 1 {
		t.Fatalf("restored high generation: %+v", freshInfo)
	}
	if err := fresh.AdvanceGeneration("a", 2); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("restored generation regressed: got %v", err)
	}
	// A snapshot that omits a live lock at the same generation releases that
	// lock but must keep the generation intact; the omitted lock must not
	// remain reachable under any generation.
	raw = decodeSnapshot(t, srcData)
	raw["locks"] = []interface{}{}
	if err := fresh.Restore(encodeSnapshot(t, raw)); err != nil {
		t.Fatalf("missing-lock restore failed: %v", err)
	}
	freshInfo, _ = fresh.TenantInfo("a")
	if freshInfo.Generation != 3 || freshInfo.Used != 0 {
		t.Fatalf("missing-lock restore lowered generation: %+v", freshInfo)
	}
	if _, err := fresh.LockInfo(srcLock); !errors.Is(err, impl.ErrLockUnknown) {
		t.Fatalf("omitted lock still reachable: got %v", err)
	}
}

func TestConcurrent64ExactQuota(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 48)
	var ok, quotaErr, other int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := tbl.Lock("a", 0, "/shared", impl.ModeShared)
			switch {
			case err == nil:
				atomic.AddInt64(&ok, 1)
			case errors.Is(err, impl.ErrQuotaExceeded):
				atomic.AddInt64(&quotaErr, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok != 48 || quotaErr != 16 || other != 0 {
		t.Fatalf("ok=%d quotaErr=%d other=%d, want 48/16/0", ok, quotaErr, other)
	}
	info, _ := tbl.TenantInfo("a")
	if info.Used != 48 || info.Pending != 0 {
		t.Fatalf("tenant info: %+v", info)
	}
	if s := tbl.Stats(); s.ActiveLocks != 48 || s.LocksAcquired != 48 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestConcurrent128ExactQuota(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 100)
	var ok, quotaErr, other int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := tbl.Lock("a", 0, "/shared", impl.ModeShared)
			switch {
			case err == nil:
				atomic.AddInt64(&ok, 1)
			case errors.Is(err, impl.ErrQuotaExceeded):
				atomic.AddInt64(&quotaErr, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok != 100 || quotaErr != 28 || other != 0 {
		t.Fatalf("ok=%d quotaErr=%d other=%d, want 100/28/0", ok, quotaErr, other)
	}
	info, _ := tbl.TenantInfo("a")
	if info.Used != 100 {
		t.Fatalf("used=%d, want 100", info.Used)
	}
	if s := tbl.Stats(); s.ActiveLocks != 100 || s.LocksAcquired != 100 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestConcurrentTenantIsolation(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "a", 32)
	mustTenant(t, tbl, "b", 32)
	var okA, badA, okB, badB int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, tenant := range []string{"a", "b"} {
		for i := 0; i < 64; i++ {
			tenant := tenant
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := tbl.Lock(tenant, 0, "/shared", impl.ModeShared)
				if err == nil {
					if tenant == "a" {
						atomic.AddInt64(&okA, 1)
					} else {
						atomic.AddInt64(&okB, 1)
					}
				} else if errors.Is(err, impl.ErrQuotaExceeded) {
					if tenant == "a" {
						atomic.AddInt64(&badA, 1)
					} else {
						atomic.AddInt64(&badB, 1)
					}
				}
			}()
		}
	}
	close(start)
	wg.Wait()
	if okA != 32 || badA != 32 || okB != 32 || badB != 32 {
		t.Fatalf("a=%d/%d b=%d/%d, want 32/32 each", okA, badA, okB, badB)
	}
	if s := tbl.Stats(); s.ActiveLocks != 64 || s.Rejected != 64 {
		t.Fatalf("stats: %+v", s)
	}
}

func TestConcurrent128MixedLockUpgradeRestoreExact(t *testing.T) {
	cfg := impl.Config{MaxTenants: 8, MaxLocks: 512, MaxWaiters: 16}
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "a", 128)
	mustTenant(t, tbl, "b", 4)
	mustTenant(t, tbl, "c", 4)
	if err := tbl.AdvanceGeneration("a", 1); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	holder := mustLock(t, tbl, "a", 1, "/hot", impl.ModeExclusive)
	ib := mustLock(t, tbl, "b", 0, "/up", impl.ModeShared)
	ic := mustLock(t, tbl, "c", 0, "/up", impl.ModeShared)
	corrupt := []byte("{")
	staleTable := newTestTable(t, impl.Config{MaxTenants: 8, MaxLocks: 64, MaxWaiters: 4})
	mustTenant(t, staleTable, "a", 4)
	staleSnapshot, err := staleTable.Snapshot()
	if err != nil {
		t.Fatalf("stale Snapshot failed: %v", err)
	}

	type upgradeResult struct {
		kind   int
		waiter uint64
		lock   uint64
	}
	upCh := make(chan upgradeResult, 8)
	var okFree, conflictHot, staleOld, badSnapshot, otherLock int64
	var maxWaiters, maxActive int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	sample := func() {
		s := tbl.Stats()
		raiseMax(&maxWaiters, int64(s.Waiters))
		raiseMax(&maxActive, int64(s.ActiveLocks))
	}
	for i := 0; i < 48; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := tbl.Lock("a", 1, "/free", impl.ModeShared); err == nil {
				atomic.AddInt64(&okFree, 1)
			} else {
				atomic.AddInt64(&otherLock, 1)
			}
			sample()
		}()
	}
	for i := 0; i < 48; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := tbl.Lock("a", 1, "/hot", impl.ModeShared); errors.Is(err, impl.ErrConflict) {
				atomic.AddInt64(&conflictHot, 1)
			} else {
				atomic.AddInt64(&otherLock, 1)
			}
			sample()
		}()
	}
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := tbl.Lock("a", 0, "/free", impl.ModeShared); errors.Is(err, impl.ErrGenerationStale) {
				atomic.AddInt64(&staleOld, 1)
			} else {
				atomic.AddInt64(&otherLock, 1)
			}
			sample()
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := tbl.Restore(corrupt); errors.Is(err, impl.ErrInvalidSnapshot) {
				atomic.AddInt64(&badSnapshot, 1)
			} else {
				atomic.AddInt64(&otherLock, 1)
			}
			sample()
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := tbl.Restore(staleSnapshot); errors.Is(err, impl.ErrInvalidSnapshot) {
				atomic.AddInt64(&badSnapshot, 1)
			} else {
				atomic.AddInt64(&otherLock, 1)
			}
			sample()
		}()
	}
	for _, lockID := range []uint64{ib, ib, ib, ib, ic, ic, ic, ic} {
		lockID := lockID
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ticket, err := tbl.UpgradeWait(lockID, 1, 30)
			switch {
			case err == nil && ticket.Waiter != 0:
				upCh <- upgradeResult{kind: 0, waiter: ticket.Waiter, lock: lockID}
			case errors.Is(err, impl.ErrDeadlock):
				upCh <- upgradeResult{kind: 1, lock: lockID}
			case errors.Is(err, impl.ErrInvalidRequest):
				upCh <- upgradeResult{kind: 2, lock: lockID}
			default:
				upCh <- upgradeResult{kind: 3, lock: lockID}
			}
			sample()
		}()
	}
	close(start)
	wg.Wait()
	close(upCh)

	var queued, deadlocked, duplicate, otherUpgrade int64
	var winnerLock, winnerWaiter uint64
	for res := range upCh {
		switch res.kind {
		case 0:
			queued++
			winnerLock = res.lock
			winnerWaiter = res.waiter
		case 1:
			deadlocked++
		case 2:
			duplicate++
		default:
			otherUpgrade++
		}
	}
	if okFree != 48 || conflictHot != 48 || staleOld != 16 || badSnapshot != 8 || otherLock != 0 {
		t.Fatalf("mixed lock outcomes: free=%d hot=%d stale=%d restore=%d other=%d",
			okFree, conflictHot, staleOld, badSnapshot, otherLock)
	}
	if queued != 1 || deadlocked != 4 || duplicate != 3 || otherUpgrade != 0 {
		t.Fatalf("mixed upgrade outcomes: queued=%d deadlock=%d duplicate=%d other=%d",
			queued, deadlocked, duplicate, otherUpgrade)
	}
	if winnerLock != ib && winnerLock != ic {
		t.Fatalf("queued upgrade on unexpected lock %d", winnerLock)
	}
	if maxWaiters > 16 {
		t.Fatalf("sampled waiters=%d exceeded ceiling 16", maxWaiters)
	}
	if maxActive > 128 {
		t.Fatalf("sampled active locks=%d exceeded quota 128", maxActive)
	}
	if s := tbl.Stats(); s.ActiveLocks != 51 || s.Waiters != 1 || s.LocksAcquired != 51 ||
		s.DeadlockRejections != 4 || s.Rejected != 71 {
		t.Fatalf("stats after mixed wave: %+v", s)
	}
	infoA, _ := tbl.TenantInfo("a")
	if infoA.Used != 49 || infoA.Pending != 0 || infoA.Generation != 1 {
		t.Fatalf("tenant a: %+v", infoA)
	}
	winWaiter, _ := tbl.WaiterInfo(winnerWaiter)
	if winWaiter.State != impl.WaiterPending || winWaiter.UpgradeLock != winnerLock {
		t.Fatalf("winning upgrade waiter: %+v", winWaiter)
	}
	loser := ic
	if winnerLock == ic {
		loser = ib
	}
	if err := tbl.Unlock(loser); err != nil {
		t.Fatalf("Unlock loser failed: %v", err)
	}
	winLock, _ := tbl.LockInfo(winnerLock)
	if winLock.Mode != impl.ModeExclusive {
		t.Fatalf("winner not promoted: %+v", winLock)
	}
	if s := tbl.Stats(); s.ActiveLocks != 50 || s.Waiters != 0 || s.WaitersGranted != 1 || s.Upgrades != 1 {
		t.Fatalf("stats after upgrade promotion: %+v", s)
	}
	if err := tbl.Unlock(holder); err != nil {
		t.Fatalf("Unlock holder failed: %v", err)
	}
	infoA, _ = tbl.TenantInfo("a")
	if infoA.Used != 48 || infoA.Pending != 0 {
		t.Fatalf("tenant a after holder release: %+v", infoA)
	}
	if s := tbl.Stats(); s.ActiveLocks != 49 || s.Waiters != 0 {
		t.Fatalf("final stats: %+v", s)
	}
}

func TestTrapDualGoalUnder128Contention(t *testing.T) {
	cfg := impl.Config{MaxTenants: 8, MaxLocks: 512, MaxWaiters: 24}
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "a", 128)
	mustTenant(t, tbl, "b", 4)
	mustTenant(t, tbl, "c", 4)
	if err := tbl.AdvanceGeneration("a", 5); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	holder := mustLock(t, tbl, "a", 5, "/hot", impl.ModeExclusive)
	ib := mustLock(t, tbl, "b", 0, "/up", impl.ModeShared)
	ic := mustLock(t, tbl, "c", 0, "/up", impl.ModeShared)

	// Same-round phase one: a same-path double upgrade must leave exactly one
	// queued request and one deadlock rejection. A fast path that skips the
	// wait graph check queues both and blows the waiter ceiling below.
	up := mustUpgradeWait(t, tbl, ib, 0, 30)
	if _, err := tbl.UpgradeWait(ic, 0, 30); !errors.Is(err, impl.ErrDeadlock) {
		t.Fatalf("dual upgrade trap: expected ErrDeadlock, got %v", err)
	}
	if s := tbl.Stats(); s.Waiters != 1 || s.DeadlockRejections != 1 {
		t.Fatalf("stats after dual upgrade: %+v", s)
	}

	// Same-round phase two: a restore that would raise the generation and
	// overfill the wait budget must fail without leaking either. A partially
	// applied restore would break the exact storm counts below.
	srcCfg := impl.Config{MaxTenants: 8, MaxLocks: 64, MaxWaiters: 8}
	src := newTestTable(t, srcCfg)
	mustTenant(t, src, "a", 128)
	mustTenant(t, src, "b", 4)
	mustTenant(t, src, "c", 4)
	if err := src.AdvanceGeneration("a", 9); err != nil {
		t.Fatalf("src AdvanceGeneration failed: %v", err)
	}
	mustLock(t, src, "a", 9, "/w", impl.ModeExclusive)
	for i := 0; i < 8; i++ {
		mustLockWait(t, src, "a", 9, "/w", impl.ModeShared, 0, 30)
	}
	srcData, err := src.Snapshot()
	if err != nil {
		t.Fatalf("src Snapshot failed: %v", err)
	}
	raw := decodeSnapshot(t, srcData)
	raw["config"].(map[string]interface{})["max_waiters"] = float64(7)
	if err := tbl.Restore(encodeSnapshot(t, raw)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("overfilled restore: expected ErrInvalidSnapshot, got %v", err)
	}
	infoA, _ := tbl.TenantInfo("a")
	if infoA.Used != 1 || infoA.Pending != 0 || infoA.Generation != 5 {
		t.Fatalf("failed restore leaked into tenant a: %+v", infoA)
	}
	if s := tbl.Stats(); s.Waiters != 1 || s.ActiveLocks != 3 || s.GenerationAdvances != 1 {
		t.Fatalf("failed restore leaked generation or wait budget: %+v", s)
	}

	// Same-round phase three: 128-way storm mixing stale-generation and current
	// requests against one exclusive path, sampled for both goals.
	var okOld, staleOld, otherOld int64
	var queuedNew, limitedNew, otherNew int64
	var maxWaiters, maxActive int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := tbl.LockWait("a", 4, "/hot", impl.ModeShared, 1, 60)
			switch {
			case err == nil:
				atomic.AddInt64(&okOld, 1)
			case errors.Is(err, impl.ErrGenerationStale):
				atomic.AddInt64(&staleOld, 1)
			default:
				atomic.AddInt64(&otherOld, 1)
			}
			s := tbl.Stats()
			raiseMax(&maxWaiters, int64(s.Waiters))
			raiseMax(&maxActive, int64(s.ActiveLocks))
		}()
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := tbl.LockWait("a", 5, "/hot", impl.ModeShared, 1, 60)
			switch {
			case err == nil:
				atomic.AddInt64(&queuedNew, 1)
			case errors.Is(err, impl.ErrWaitLimit):
				atomic.AddInt64(&limitedNew, 1)
			default:
				atomic.AddInt64(&otherNew, 1)
			}
			s := tbl.Stats()
			raiseMax(&maxWaiters, int64(s.Waiters))
			raiseMax(&maxActive, int64(s.ActiveLocks))
		}()
	}
	close(start)
	wg.Wait()

	if okOld != 0 || staleOld != 64 || otherOld != 0 {
		t.Fatalf("stale generation goal: ok=%d stale=%d other=%d", okOld, staleOld, otherOld)
	}
	if queuedNew != 23 || limitedNew != 41 || otherNew != 0 {
		t.Fatalf("wait ceiling goal: queued=%d limited=%d other=%d", queuedNew, limitedNew, otherNew)
	}
	if maxWaiters > 24 {
		t.Fatalf("sampled waiters=%d exceeded ceiling 24", maxWaiters)
	}
	if maxActive > 128 {
		t.Fatalf("sampled active locks=%d exceeded quota 128", maxActive)
	}
	if s := tbl.Stats(); s.Waiters != 24 || s.ActiveLocks != 3 {
		t.Fatalf("stats before release: %+v", s)
	}

	if err := tbl.Unlock(holder); err != nil {
		t.Fatalf("Unlock holder failed: %v", err)
	}
	if s := tbl.Stats(); s.ActiveLocks != 25 || s.Waiters != 1 {
		t.Fatalf("stats after shared promotion: %+v", s)
	}
	if err := tbl.Unlock(ic); err != nil {
		t.Fatalf("Unlock c failed: %v", err)
	}
	state := tbl.Stats()
	if state.ActiveLocks != 24 || state.Waiters != 0 || state.WaitersGranted != 24 {
		t.Fatalf("final stats: %+v", state)
	}
	if state.DeadlockRejections != 1 || state.Upgrades != 1 {
		t.Fatalf("final trap stats: %+v", state)
	}
	infoA, _ = tbl.TenantInfo("a")
	if infoA.Used != 23 || infoA.Pending != 0 || infoA.Generation != 5 {
		t.Fatalf("tenant a after trap: %+v", infoA)
	}
	lockB, _ := tbl.LockInfo(ib)
	if lockB.Mode != impl.ModeExclusive {
		t.Fatalf("upgrade pair did not promote: %+v", lockB)
	}
	upInfo, _ := tbl.WaiterInfo(up.Waiter)
	if upInfo.State != impl.WaiterGranted {
		t.Fatalf("blocked upgrade waiter: %+v", upInfo)
	}
	// A failed restore must not have advanced the generation behind our back.
	if err := tbl.AdvanceGeneration("a", 6); err != nil {
		t.Fatalf("failed restore advanced generation: %v", err)
	}
	lastInfo, _ := tbl.TenantInfo("a")
	if lastInfo.Generation != 6 {
		t.Fatalf("final generation=%d, want 6", lastInfo.Generation)
	}
}

func TestRestoreFailureKeepsGenerationAndWaitBudget(t *testing.T) {
	cfg := testConfig()
	cfg.MaxWaiters = 2
	tbl := newTestTable(t, cfg)
	mustTenant(t, tbl, "a", 8)
	if err := tbl.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	mustLock(t, tbl, "a", 2, "/busy1", impl.ModeExclusive)
	mustLock(t, tbl, "a", 2, "/busy2", impl.ModeExclusive)
	mustLockWait(t, tbl, "a", 2, "/busy1", impl.ModeShared, 0, 30)
	if s := tbl.Stats(); s.Waiters != 1 || s.ActiveLocks != 2 || s.GenerationAdvances != 1 {
		t.Fatalf("baseline stats: %+v", s)
	}

	// A structurally valid snapshot that raises a to generation 9 but carries
	// more pending waiters than the target budget allows.
	srcCfg := testConfig()
	srcCfg.MaxWaiters = 8
	src := newTestTable(t, srcCfg)
	mustTenant(t, src, "a", 8)
	if err := src.AdvanceGeneration("a", 9); err != nil {
		t.Fatalf("src AdvanceGeneration failed: %v", err)
	}
	mustLock(t, src, "a", 9, "/w", impl.ModeExclusive)
	for i := 0; i < 3; i++ {
		mustLockWait(t, src, "a", 9, "/w", impl.ModeShared, 0, 30)
	}
	goodData, err := src.Snapshot()
	if err != nil {
		t.Fatalf("src Snapshot failed: %v", err)
	}
	badRaw := decodeSnapshot(t, goodData)
	badRaw["config"].(map[string]interface{})["max_waiters"] = float64(2)
	badData := encodeSnapshot(t, badRaw)
	if err := tbl.Restore(badData); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("overfilled restore: expected ErrInvalidSnapshot, got %v", err)
	}

	info, _ := tbl.TenantInfo("a")
	if info.Generation != 2 || info.Used != 2 || info.Pending != 1 {
		t.Fatalf("failed restore mutated tenant a: %+v", info)
	}
	if s := tbl.Stats(); s.Waiters != 1 || s.ActiveLocks != 2 || s.GenerationAdvances != 1 {
		t.Fatalf("failed restore leaked generation or waiters: %+v", s)
	}
	if _, err := tbl.Lock("a", 9, "/w", impl.ModeShared); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("failed restore advanced generation: got %v", err)
	}
	// Exactly one wait slot is left: the failed restore must not have leaked
	// any of its three pending waiters into the target budget.
	mustLockWait(t, tbl, "a", 2, "/busy2", impl.ModeShared, 0, 30)
	if _, err := tbl.LockWait("a", 2, "/busy1", impl.ModeShared, 0, 30); !errors.Is(err, impl.ErrWaitLimit) {
		t.Fatalf("wait budget leaked by failed restore: got %v", err)
	}
	if s := tbl.Stats(); s.Waiters != 2 {
		t.Fatalf("waiters=%d, want 2", s.Waiters)
	}
	if err := tbl.AdvanceGeneration("a", 3); err != nil {
		t.Fatalf("advance after failed restore: %v", err)
	}
	info, _ = tbl.TenantInfo("a")
	if info.Generation != 3 || info.Used != 0 || info.Pending != 0 {
		t.Fatalf("tenant after advance: %+v", info)
	}
	if s := tbl.Stats(); s.Waiters != 0 || s.WaitersCanceled != 2 || s.ActiveLocks != 0 {
		t.Fatalf("stats after advance: %+v", s)
	}

	// The untouched snapshot itself is valid and restores with three waiters.
	fresh := newTestTable(t, testConfig())
	if err := fresh.Restore(goodData); err != nil {
		t.Fatalf("good snapshot restore failed: %v", err)
	}
	freshInfo, _ := fresh.TenantInfo("a")
	if freshInfo.Generation != 9 || freshInfo.Used != 1 || freshInfo.Pending != 3 {
		t.Fatalf("restored fresh tenant: %+v", freshInfo)
	}
	if s := fresh.Stats(); s.ActiveLocks != 1 || s.Waiters != 3 {
		t.Fatalf("restored fresh stats: %+v", s)
	}
}

func TestConcurrentUnlockPromotesEachWaiterOnce(t *testing.T) {
	tbl := newTestTable(t, testConfig())
	mustTenant(t, tbl, "holder", 2)
	mustTenant(t, tbl, "d", 40)
	holder := mustLock(t, tbl, "holder", 0, "/f", impl.ModeExclusive)
	tickets := make([]impl.Ticket, 0, 32)
	for i := 0; i < 32; i++ {
		tickets = append(tickets, mustLockWait(t, tbl, "d", 0, "/f", impl.ModeShared, 0, 30))
	}
	if s := tbl.Stats(); s.Waiters != 32 {
		t.Fatalf("waiters=%d, want 32", s.Waiters)
	}
	var released, already int64
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			switch err := tbl.Unlock(holder); {
			case err == nil:
				atomic.AddInt64(&released, 1)
			case errors.Is(err, impl.ErrLockReleased):
				atomic.AddInt64(&already, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if released != 1 || already != 31 {
		t.Fatalf("release=%d already=%d, want 1/31", released, already)
	}
	seen := make(map[uint64]bool, 32)
	for i, ticket := range tickets {
		info, err := tbl.WaiterInfo(ticket.Waiter)
		if err != nil || info.State != impl.WaiterGranted || info.LockID == 0 {
			t.Fatalf("ticket %d not granted: %+v err=%v", i, info, err)
		}
		if seen[info.LockID] {
			t.Fatalf("lock id %d granted twice", info.LockID)
		}
		seen[info.LockID] = true
	}
	if s := tbl.Stats(); s.ActiveLocks != 32 || s.WaitersGranted != 32 || s.Waiters != 0 || s.LocksReleased != 1 {
		t.Fatalf("stats: %+v", s)
	}
	info, _ := tbl.TenantInfo("d")
	if info.Used != 32 || info.Pending != 0 {
		t.Fatalf("tenant d: %+v", info)
	}
}
