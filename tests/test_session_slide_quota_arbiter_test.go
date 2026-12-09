package task

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-05"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxTenants:  16,
		MaxSessions: 4096,
		MaxQuota:    1 << 20,
		MaxWindow:   1 << 20,
		MaxBudget:   1 << 20,
		MaxWeight:   1 << 20,
		MaxTTL:      1 << 20,
	}
}

func newTestArbiter(t *testing.T, cfg impl.Config) *impl.SessionSlideQuotaArbiter {
	t.Helper()
	a, err := impl.NewSessionSlideQuotaArbiter(cfg)
	if err != nil {
		t.Fatalf("NewSessionSlideQuotaArbiter failed: %v", err)
	}
	if a == nil {
		t.Fatal("NewSessionSlideQuotaArbiter returned nil")
	}
	return a
}

func mustRegister(t *testing.T, a *impl.SessionSlideQuotaArbiter, name string, quota int64, window uint64) {
	t.Helper()
	if err := a.RegisterTenant(name, quota, window); err != nil {
		t.Fatalf("RegisterTenant(%q, %d, %d) failed: %v", name, quota, window, err)
	}
}

func mustOpen(t *testing.T, a *impl.SessionSlideQuotaArbiter, tenant string, generation uint64, budget int64, ttl, now uint64) uint64 {
	t.Helper()
	id, err := a.OpenSession(tenant, generation, budget, ttl, now)
	if err != nil {
		t.Fatalf("OpenSession(%q, %d, %d, %d, %d) failed: %v", tenant, generation, budget, ttl, now, err)
	}
	return id
}

func snapshotObject(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var obj map[string]interface{}
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	return obj
}

func objectList(t *testing.T, obj map[string]interface{}, key string) []interface{} {
	t.Helper()
	raw, ok := obj[key]
	if !ok {
		t.Fatalf("snapshot has no %q", key)
	}
	list, ok := raw.([]interface{})
	if !ok {
		t.Fatalf("snapshot %q is not a list", key)
	}
	return list
}

func objectAt(t *testing.T, list []interface{}, index int) map[string]interface{} {
	t.Helper()
	if index < 0 || index >= len(list) {
		t.Fatalf("snapshot list index %d out of range", index)
	}
	obj, ok := list[index].(map[string]interface{})
	if !ok {
		t.Fatalf("snapshot list item %d is not an object", index)
	}
	return obj
}

func TestNewArbiterRejectsInvalidConfig(t *testing.T) {
	valid := impl.Config{MaxTenants: 1, MaxSessions: 1, MaxQuota: 1, MaxWindow: 1, MaxBudget: 1, MaxWeight: 1, MaxTTL: 1}
	cases := []impl.Config{
		{},
		{MaxTenants: -1, MaxSessions: 1, MaxQuota: 1, MaxWindow: 1, MaxBudget: 1, MaxWeight: 1, MaxTTL: 1},
		{MaxTenants: 1, MaxSessions: 0, MaxQuota: 1, MaxWindow: 1, MaxBudget: 1, MaxWeight: 1, MaxTTL: 1},
		{MaxTenants: 1, MaxSessions: 1, MaxQuota: 0, MaxWindow: 1, MaxBudget: 1, MaxWeight: 1, MaxTTL: 1},
		{MaxTenants: 1, MaxSessions: 1, MaxQuota: 1, MaxWindow: 0, MaxBudget: 1, MaxWeight: 1, MaxTTL: 1},
		{MaxTenants: 1, MaxSessions: 1, MaxQuota: 1, MaxWindow: 1, MaxBudget: 0, MaxWeight: 1, MaxTTL: 1},
		{MaxTenants: 1, MaxSessions: 1, MaxQuota: 1, MaxWindow: 1, MaxBudget: 1, MaxWeight: 0, MaxTTL: 1},
		{MaxTenants: 1, MaxSessions: 1, MaxQuota: 1, MaxWindow: 1, MaxBudget: 1, MaxWeight: 1, MaxTTL: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewSessionSlideQuotaArbiter(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
	if _, err := impl.NewSessionSlideQuotaArbiter(valid); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestRegisterTenantRejectsInvalidQuotaAndWindow(t *testing.T) {
	cfg := testConfig()
	cfg.MaxQuota = 100
	cfg.MaxWindow = 50
	a := newTestArbiter(t, cfg)
	cases := []struct {
		name   string
		quota  int64
		window uint64
	}{
		{"", 10, 5},
		{"a", 0, 5},
		{"a", -1, 5},
		{"a", 101, 5},
		{"a", 10, 0},
		{"a", 10, 51},
	}
	for i, tc := range cases {
		if err := a.RegisterTenant(tc.name, tc.quota, tc.window); !errors.Is(err, impl.ErrInvalidTenant) {
			t.Fatalf("case %d: expected ErrInvalidTenant, got %v", i, err)
		}
	}
	mustRegister(t, a, "a", 100, 50)
	info, err := a.TenantInfo("a")
	if err != nil || info.Quota != 100 || info.Window != 50 || info.Generation != 0 || info.Used != 0 || info.ActiveSessions != 0 {
		t.Fatalf("tenant info: %+v err=%v", info, err)
	}
}

func TestRegisterTenantRejectsDuplicateAndCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTenants = 2
	a := newTestArbiter(t, cfg)
	mustRegister(t, a, "a", 10, 5)
	mustRegister(t, a, "b", 20, 5)
	if err := a.RegisterTenant("a", 30, 5); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate: expected ErrTenantExists, got %v", err)
	}
	if err := a.RegisterTenant("c", 30, 5); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity: expected ErrCapacityExceeded, got %v", err)
	}
	stats := a.Stats()
	if stats.Tenants != 2 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
	if _, err := a.TenantInfo("c"); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("unknown tenant: got %v", err)
	}
}

func TestOpenSessionRejectsUnknownTenant(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	if _, err := a.OpenSession("ghost", 0, 1, 1, 0); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("expected ErrTenantUnknown, got %v", err)
	}
	if a.Stats().Rejected != 1 {
		t.Fatalf("rejected=%d, want 1", a.Stats().Rejected)
	}
}

func TestOpenSessionRejectsOldGenerationReuse(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 5)
	if err := a.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	if _, err := a.OpenSession("a", 1, 5, 5, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation: expected ErrGenerationStale, got %v", err)
	}
	if _, err := a.OpenSession("a", 3, 5, 5, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("future generation: expected ErrGenerationStale, got %v", err)
	}
	id := mustOpen(t, a, "a", 2, 5, 5, 0)
	info, err := a.SessionInfo(id)
	if err != nil || !info.Active || info.Generation != 2 || info.Budget != 5 {
		t.Fatalf("session info: %+v err=%v", info, err)
	}
	stats := a.Stats()
	if stats.Opened != 1 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestOpenSessionRejectsInvalidBudgetAndTTL(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBudget = 100
	cfg.MaxTTL = 50
	a := newTestArbiter(t, cfg)
	mustRegister(t, a, "a", 10, 5)
	cases := []struct {
		budget int64
		ttl    uint64
		now    uint64
	}{
		{0, 1, 0},
		{-1, 1, 0},
		{101, 1, 0},
		{1, 0, 0},
		{1, 51, 0},
		{1, 2, ^uint64(0)},
	}
	for i, tc := range cases {
		if _, err := a.OpenSession("a", 0, tc.budget, tc.ttl, tc.now); !errors.Is(err, impl.ErrInvalidBudget) {
			t.Fatalf("case %d: expected ErrInvalidBudget, got %v", i, err)
		}
	}
	id := mustOpen(t, a, "a", 0, 100, 50, 0)
	info, err := a.SessionInfo(id)
	if err != nil || info.Deadline != 50 || info.Budget != 100 {
		t.Fatalf("session info: %+v err=%v", info, err)
	}
	if a.Stats().Rejected != 6 {
		t.Fatalf("rejected=%d, want 6", a.Stats().Rejected)
	}
}

func TestOpenSessionCapacityFreedByCloseRevokeAndExpiry(t *testing.T) {
	cfg := testConfig()
	cfg.MaxSessions = 2
	a := newTestArbiter(t, cfg)
	mustRegister(t, a, "a", 100, 10)
	s1 := mustOpen(t, a, "a", 0, 10, 10, 0)
	s2 := mustOpen(t, a, "a", 0, 10, 10, 0)
	if _, err := a.OpenSession("a", 0, 10, 10, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity: expected ErrCapacityExceeded, got %v", err)
	}
	if err := a.CloseSession(s1); err != nil {
		t.Fatalf("CloseSession failed: %v", err)
	}
	s3 := mustOpen(t, a, "a", 0, 10, 10, 0)
	if err := a.RevokeSession(s2); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	s4 := mustOpen(t, a, "a", 0, 10, 10, 0)
	stats := a.Stats()
	if stats.Opened != 4 || stats.Closed != 1 || stats.Revoked != 1 || stats.ActiveSessions != 2 {
		t.Fatalf("stats: %+v", stats)
	}
	if n := a.Sweep(10); n != 2 {
		t.Fatalf("Sweep(10)=%d, want 2", n)
	}
	for _, id := range []uint64{s3, s4} {
		info, err := a.SessionInfo(id)
		if err != nil || !info.Expired || info.Active {
			t.Fatalf("session %d after sweep: %+v err=%v", id, info, err)
		}
	}
	s5 := mustOpen(t, a, "a", 0, 10, 5, 10)
	mustOpen(t, a, "a", 0, 10, 5, 10)
	if _, err := a.OpenSession("a", 0, 10, 5, 10); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity after expiry: got %v", err)
	}
	if info, err := a.SessionInfo(s5); err != nil || !info.Active {
		t.Fatalf("session s5: %+v err=%v", info, err)
	}
}

func TestClockRegressionRejectedAcrossMutations(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 5)
	s := mustOpen(t, a, "a", 0, 100, 100, 10)
	if err := a.Admit(s, 0, 1, 5); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("admit backwards: expected ErrClockRegression, got %v", err)
	}
	if err := a.ExtendSession(s, 0, 5, 9); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("extend backwards: expected ErrClockRegression, got %v", err)
	}
	if _, err := a.WindowUsage("a", 9); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("window backwards: expected ErrClockRegression, got %v", err)
	}
	if _, err := a.OpenSession("a", 0, 5, 5, 4); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("open backwards: expected ErrClockRegression, got %v", err)
	}
	if err := a.Admit(s, 0, 1, 10); err != nil {
		t.Fatalf("admit at clock: %v", err)
	}
	if n := a.Sweep(9); n != 0 {
		t.Fatalf("Sweep(9)=%d, want 0", n)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 1 {
		t.Fatalf("used=%d after backwards sweep", info.Used)
	}
	if n := a.Sweep(10); n != 0 {
		t.Fatalf("Sweep(10)=%d, want 0", n)
	}
}

func TestAdmitExactQuotaThenRejectsOverflow(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 5)
	s := mustOpen(t, a, "a", 0, 100, 100, 0)
	if err := a.Admit(s, 0, 4, 0); err != nil {
		t.Fatalf("first admit: %v", err)
	}
	if err := a.Admit(s, 0, 6, 1); err != nil {
		t.Fatalf("exact quota admit: %v", err)
	}
	info, _ := a.TenantInfo("a")
	session, _ := a.SessionInfo(s)
	if info.Used != 10 || info.ActiveSessions != 1 || session.Charged != 10 || !session.Active {
		t.Fatalf("info=%+v session=%+v", info, session)
	}
	if err := a.Admit(s, 0, 1, 2); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("expected ErrQuotaExhausted, got %v", err)
	}
	info, _ = a.TenantInfo("a")
	if info.Used != 10 {
		t.Fatalf("used=%d after quota rejection", info.Used)
	}
	if stats := a.Stats(); stats.Admitted != 2 || stats.Rejected != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestAdmitBudgetExhaustionDoesNotConsumeWindow(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 100, 10)
	s := mustOpen(t, a, "a", 0, 5, 100, 0)
	if err := a.Admit(s, 0, 3, 0); err != nil {
		t.Fatalf("admit 3: %v", err)
	}
	if err := a.Admit(s, 0, 2, 1); err != nil {
		t.Fatalf("admit 2: %v", err)
	}
	if err := a.Admit(s, 0, 1, 2); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("expected ErrBudgetExhausted, got %v", err)
	}
	info, _ := a.TenantInfo("a")
	session, _ := a.SessionInfo(s)
	if info.Used != 5 || session.Charged != 5 || session.Budget != 5 {
		t.Fatalf("info=%+v session=%+v", info, session)
	}
	if usage, err := a.WindowUsage("a", 2); err != nil || usage != 5 {
		t.Fatalf("window usage=%d err=%v", usage, err)
	}
	if stats := a.Stats(); stats.Admitted != 2 || stats.Rejected != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestAdmitRejectsInvalidWeightBounds(t *testing.T) {
	cfg := testConfig()
	cfg.MaxWeight = 10
	a := newTestArbiter(t, cfg)
	mustRegister(t, a, "a", 100, 10)
	s := mustOpen(t, a, "a", 0, 100, 100, 0)
	for i, weight := range []int64{0, -1, 11} {
		if err := a.Admit(s, 0, weight, 0); !errors.Is(err, impl.ErrInvalidWeight) {
			t.Fatalf("case %d: expected ErrInvalidWeight, got %v", i, err)
		}
	}
	if err := a.Admit(s, 0, 10, 0); err != nil {
		t.Fatalf("max weight admit: %v", err)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 10 {
		t.Fatalf("used=%d", info.Used)
	}
	if stats := a.Stats(); stats.Admitted != 1 || stats.Rejected != 3 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestAdmitUnknownAndDoubleCloseBranches(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 5)
	if err := a.Admit(999, 0, 1, 0); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown admit: got %v", err)
	}
	if err := a.CloseSession(999); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown close: got %v", err)
	}
	s := mustOpen(t, a, "a", 0, 10, 10, 0)
	if err := a.CloseSession(s); err != nil {
		t.Fatalf("close: %v", err)
	}
	info, _ := a.SessionInfo(s)
	if info.Active || !info.Closed {
		t.Fatalf("closed session info: %+v", info)
	}
	if err := a.CloseSession(s); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("double close: got %v", err)
	}
	if err := a.Admit(s, 0, 1, 0); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("admit closed: got %v", err)
	}
	if err := a.ExtendSession(s, 0, 1, 0); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("extend closed: got %v", err)
	}
	if err := a.RevokeSession(s); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("revoke closed: got %v", err)
	}
	if a.Stats().Closed != 1 {
		t.Fatalf("closed counter=%d", a.Stats().Closed)
	}
}

func TestAdmitRevokedSessionRejected(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 5)
	s := mustOpen(t, a, "a", 0, 10, 10, 0)
	if err := a.RevokeSession(s); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	info, _ := a.SessionInfo(s)
	if info.Active || !info.Revoked {
		t.Fatalf("revoked session info: %+v", info)
	}
	if err := a.Admit(s, 0, 1, 0); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("admit revoked: got %v", err)
	}
	if err := a.RevokeSession(s); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("double revoke: got %v", err)
	}
	if err := a.CloseSession(s); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("close revoked: got %v", err)
	}
	if err := a.ExtendSession(s, 0, 1, 0); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("extend revoked: got %v", err)
	}
	if a.Stats().Revoked != 1 {
		t.Fatalf("revoked counter=%d", a.Stats().Revoked)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 0 {
		t.Fatalf("used=%d after revocation", info.Used)
	}
}

func TestAdmitExpiresAtExactDeadlineBoundary(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 10)
	s := mustOpen(t, a, "a", 0, 100, 5, 0)
	if err := a.Admit(s, 0, 1, 4); err != nil {
		t.Fatalf("admit before deadline: %v", err)
	}
	if err := a.Admit(s, 0, 1, 5); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("admit at deadline: got %v", err)
	}
	info, _ := a.SessionInfo(s)
	if info.Active || !info.Expired {
		t.Fatalf("expired session info: %+v", info)
	}
	if err := a.Admit(s, 0, 1, 5); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("admit after expiry: got %v", err)
	}
	if err := a.CloseSession(s); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("close expired: got %v", err)
	}
	if err := a.RevokeSession(s); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("revoke expired: got %v", err)
	}
	tenant, _ := a.TenantInfo("a")
	if tenant.ActiveSessions != 0 || tenant.Used != 1 {
		t.Fatalf("tenant after expiry: %+v", tenant)
	}
	if a.Stats().Expired != 1 {
		t.Fatalf("expired counter=%d", a.Stats().Expired)
	}
}

func TestAdmitStaleGenerationForLiveSession(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 5)
	s := mustOpen(t, a, "a", 0, 10, 10, 0)
	if err := a.Admit(s, 1, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("future generation: got %v", err)
	}
	if err := a.Admit(s, 9, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("wrong generation: got %v", err)
	}
	session, _ := a.SessionInfo(s)
	if session.Charged != 0 || !session.Active {
		t.Fatalf("session changed after stale rejects: %+v", session)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 0 {
		t.Fatalf("used=%d after stale rejects", info.Used)
	}
	if err := a.Admit(s, 0, 2, 0); err != nil {
		t.Fatalf("current generation admit: %v", err)
	}
	if stats := a.Stats(); stats.Admitted != 1 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestExtendSessionBoundaryAndStaleGeneration(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 10)
	s1 := mustOpen(t, a, "a", 0, 10, 10, 0)
	if err := a.ExtendSession(s1, 0, 5, 4); err != nil {
		t.Fatalf("extend forward: %v", err)
	}
	if info, _ := a.SessionInfo(s1); info.Deadline != 9 {
		t.Fatalf("deadline=%d, want 9", info.Deadline)
	}
	if err := a.ExtendSession(s1, 0, 5, 9); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("extend at deadline: got %v", err)
	}
	if err := a.ExtendSession(s1, 0, 5, 9); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("extend after expiry: got %v", err)
	}
	s2 := mustOpen(t, a, "a", 0, 10, 10, 9)
	if err := a.AdvanceGeneration("a", 1); err != nil {
		t.Fatalf("AdvanceGeneration: %v", err)
	}
	if err := a.ExtendSession(s2, 0, 5, 10); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("extend stale generation: got %v", err)
	}
	if err := a.ExtendSession(s2, 1, 5, 10); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("extend revoked old generation: got %v", err)
	}
	s3 := mustOpen(t, a, "a", 1, 10, 10, 10)
	if err := a.ExtendSession(s3, 1, 0, 10); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("extend zero ttl: got %v", err)
	}
	if err := a.ExtendSession(s3, 1, 3, 11); err != nil {
		t.Fatalf("extend valid: %v", err)
	}
	if info, _ := a.SessionInfo(s3); info.Deadline != 14 {
		t.Fatalf("deadline=%d, want 14", info.Deadline)
	}
	if err := a.ExtendSession(999, 1, 3, 11); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("extend unknown: got %v", err)
	}
}

func TestSlidingWindowExactExpiryBoundary(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 10)
	s := mustOpen(t, a, "a", 0, 100, 1000, 0)
	if err := a.Admit(s, 0, 4, 0); err != nil {
		t.Fatalf("admit 4: %v", err)
	}
	if err := a.Admit(s, 0, 6, 1); err != nil {
		t.Fatalf("admit 6: %v", err)
	}
	if usage, err := a.WindowUsage("a", 1); err != nil || usage != 10 {
		t.Fatalf("usage at 1=%d err=%v", usage, err)
	}
	if usage, err := a.WindowUsage("a", 10); err != nil || usage != 6 {
		t.Fatalf("usage at 10=%d err=%v", usage, err)
	}
	if err := a.Admit(s, 0, 1, 2); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("full window: got %v", err)
	}
	if err := a.Admit(s, 0, 4, 10); err != nil {
		t.Fatalf("admit after first slot expiry: %v", err)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 10 {
		t.Fatalf("used=%d after rollover", info.Used)
	}
	if err := a.Admit(s, 0, 1, 10); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("full window after rollover: got %v", err)
	}
	if usage, err := a.WindowUsage("a", 11); err != nil || usage != 4 {
		t.Fatalf("usage at 11=%d err=%v", usage, err)
	}
	if err := a.Admit(s, 0, 6, 11); err != nil {
		t.Fatalf("admit after second slot expiry: %v", err)
	}
	if n := a.Sweep(20); n != 0 {
		t.Fatalf("Sweep(20)=%d, want 0", n)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 6 {
		t.Fatalf("used=%d at 20", info.Used)
	}
	if usage, err := a.WindowUsage("a", 21); err != nil || usage != 0 {
		t.Fatalf("usage at 21=%d err=%v", usage, err)
	}
	a.Sweep(21)
	if stats := a.Stats(); stats.WindowUsed != 0 || stats.Admitted != 4 || stats.Rejected != 2 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestRestoreMissingTenantKeepsGenerationFloor(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 10)
	if err := a.AdvanceGeneration("a", 5); err != nil {
		t.Fatalf("advance a: %v", err)
	}
	old := mustOpen(t, a, "a", 5, 10, 100, 1)
	if err := a.Admit(old, 5, 4, 1); err != nil {
		t.Fatalf("admit a: %v", err)
	}
	other := newTestArbiter(t, testConfig())
	mustRegister(t, other, "b", 20, 20)
	data, err := other.Snapshot()
	if err != nil {
		t.Fatalf("snapshot b: %v", err)
	}
	if err := a.Restore(data); err != nil {
		t.Fatalf("restore missing a: %v", err)
	}
	infoA, err := a.TenantInfo("a")
	if err != nil || infoA.Generation != 5 || infoA.Used != 4 || infoA.ActiveSessions != 1 {
		t.Fatalf("tenant a after missing restore: %+v err=%v", infoA, err)
	}
	infoB, err := a.TenantInfo("b")
	if err != nil || infoB.Generation != 0 || infoB.Used != 0 {
		t.Fatalf("tenant b after merge: %+v err=%v", infoB, err)
	}
	if _, err := a.OpenSession("a", 4, 1, 10, 2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation reopen: got %v", err)
	}
	if _, err := a.OpenSession("a", 5, 1, 10, 2); err != nil {
		t.Fatalf("current generation reopen: %v", err)
	}
	if err := a.Admit(old, 4, 1, 2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old session stale argument: got %v", err)
	}
	if err := a.Admit(old, 5, 1, 2); err != nil {
		t.Fatalf("old session current argument: %v", err)
	}
	if err := a.RegisterTenant("a", 10, 10); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("tenant a was dropped: got %v", err)
	}
	data2, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot merged state: %v", err)
	}
	fresh := newTestArbiter(t, testConfig())
	if err := fresh.Restore(data2); err != nil {
		t.Fatalf("restore merged snapshot: %v", err)
	}
	freshA, err := fresh.TenantInfo("a")
	if err != nil || freshA.Generation != 5 || freshA.Used != 5 {
		t.Fatalf("floor lost in roundtrip: %+v err=%v", freshA, err)
	}
	if _, err := fresh.OpenSession("a", 4, 1, 10, 3); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation after roundtrip: got %v", err)
	}
	if _, err := fresh.OpenSession("a", 5, 1, 10, 3); err != nil {
		t.Fatalf("current generation after roundtrip: %v", err)
	}
}

func TestRestoreWindowMonotonicNoDoubleCount(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 10)
	s := mustOpen(t, a, "a", 0, 100, 1000, 0)
	if err := a.Admit(s, 0, 3, 0); err != nil {
		t.Fatalf("admit 3: %v", err)
	}
	if err := a.Admit(s, 0, 2, 1); err != nil {
		t.Fatalf("admit 2: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if err := a.Admit(s, 0, 4, 2); err != nil {
		t.Fatalf("admit 4: %v", err)
	}
	if n := a.Sweep(10); n != 0 {
		t.Fatalf("Sweep(10)=%d, want 0", n)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 6 {
		t.Fatalf("used before restore=%d, want 6", info.Used)
	}
	if err := a.Restore(data); err != nil {
		t.Fatalf("restore older window: %v", err)
	}
	info, _ := a.TenantInfo("a")
	if info.Used != 6 {
		t.Fatalf("window rolled back or leaked: used=%d, want 6", info.Used)
	}
	if usage, err := a.WindowUsage("a", 10); err != nil || usage != 6 {
		t.Fatalf("usage=%d err=%v, want 6", usage, err)
	}
	if err := a.Restore(data); err != nil {
		t.Fatalf("second restore: %v", err)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 6 {
		t.Fatalf("double counted on restore: used=%d, want 6", info.Used)
	}
	if err := a.Admit(s, 0, 4, 10); err != nil {
		t.Fatalf("exact quota after restore: %v", err)
	}
	if err := a.Admit(s, 0, 1, 10); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("quota after restore: got %v", err)
	}
	if err := a.AdvanceGeneration("a", 1); err != nil {
		t.Fatalf("advance after restore: %v", err)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 10 || info.Generation != 1 {
		t.Fatalf("window rolled back on generation advance: %+v", info)
	}
	if _, err := a.OpenSession("a", 0, 10, 10, 10); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation after restore: got %v", err)
	}
	ns := mustOpen(t, a, "a", 1, 100, 1000, 10)
	if err := a.Admit(ns, 1, 1, 10); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("generation advance refunded window: got %v", err)
	}
	data2, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot after advance: %v", err)
	}
	fresh := newTestArbiter(t, testConfig())
	if err := fresh.Restore(data2); err != nil {
		t.Fatalf("restore merged snapshot: %v", err)
	}
	freshInfo, err := fresh.TenantInfo("a")
	if err != nil || freshInfo.Used != 10 || freshInfo.Generation != 1 {
		t.Fatalf("merged snapshot window: %+v err=%v", freshInfo, err)
	}
}

func TestRestoreDoesNotResurrectTerminalSessions(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 100)
	s1 := mustOpen(t, a, "a", 0, 10, 5, 0)
	s2 := mustOpen(t, a, "a", 0, 10, 100, 0)
	if err := a.Admit(s1, 0, 2, 0); err != nil {
		t.Fatalf("admit s1: %v", err)
	}
	if err := a.Admit(s2, 0, 3, 0); err != nil {
		t.Fatalf("admit s2: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if n := a.Sweep(5); n != 1 {
		t.Fatalf("Sweep(5)=%d, want 1", n)
	}
	if err := a.RevokeSession(s2); err != nil {
		t.Fatalf("revoke s2: %v", err)
	}
	if err := a.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("terminal resurrection accepted: %v", err)
	}
	info1, _ := a.SessionInfo(s1)
	info2, _ := a.SessionInfo(s2)
	if info1.Active || !info1.Expired || info2.Active || !info2.Revoked {
		t.Fatalf("terminal state changed: s1=%+v s2=%+v", info1, info2)
	}
	tenant, _ := a.TenantInfo("a")
	if tenant.Used != 5 || tenant.ActiveSessions != 0 {
		t.Fatalf("tenant after rejected restore: %+v", tenant)
	}
	if err := a.Admit(s1, 0, 1, 5); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("expired session revived: got %v", err)
	}
	if err := a.Admit(s2, 0, 1, 5); !errors.Is(err, impl.ErrSessionRevoked) {
		t.Fatalf("revoked session revived: got %v", err)
	}
	if err := a.AdvanceGeneration("a", 1); err != nil {
		t.Fatalf("advance: %v", err)
	}
	if _, err := a.OpenSession("a", 0, 10, 100, 6); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation reopened: got %v", err)
	}
	if err := a.Admit(s1, 0, 1, 6); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("expired old generation admit: got %v", err)
	}
	if err := a.Admit(s2, 0, 1, 6); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("revoked old generation admit: got %v", err)
	}
	fresh := mustOpen(t, a, "a", 1, 10, 100, 6)
	if err := a.Admit(fresh, 1, 5, 6); err != nil {
		t.Fatalf("admit new generation: %v", err)
	}
	if err := a.Admit(fresh, 1, 1, 6); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("quota leaked after terminal restore: got %v", err)
	}
	if info, _ := a.TenantInfo("a"); info.Used != 10 {
		t.Fatalf("used=%d after exact fill", info.Used)
	}
}

func TestAdvanceGenerationRevokesSessionsKeepsWindow(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 10)
	s1 := mustOpen(t, a, "a", 0, 100, 100, 0)
	s2 := mustOpen(t, a, "a", 0, 100, 100, 0)
	if err := a.Admit(s1, 0, 2, 0); err != nil {
		t.Fatalf("admit s1: %v", err)
	}
	if err := a.Admit(s2, 0, 3, 0); err != nil {
		t.Fatalf("admit s2: %v", err)
	}
	if err := a.AdvanceGeneration("a", 3); err != nil {
		t.Fatalf("AdvanceGeneration: %v", err)
	}
	for _, id := range []uint64{s1, s2} {
		info, _ := a.SessionInfo(id)
		if info.Active || !info.Revoked {
			t.Fatalf("session %d after advance: %+v", id, info)
		}
	}
	tenant, _ := a.TenantInfo("a")
	if tenant.Generation != 3 || tenant.ActiveSessions != 0 || tenant.Used != 5 {
		t.Fatalf("tenant after advance: %+v", tenant)
	}
	stats := a.Stats()
	if stats.Revoked != 2 || stats.GenerationAdvances != 1 || stats.ActiveSessions != 0 {
		t.Fatalf("stats after advance: %+v", stats)
	}
	if err := a.Admit(s1, 0, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation admit: got %v", err)
	}
	s3 := mustOpen(t, a, "a", 3, 100, 100, 1)
	if err := a.Admit(s3, 3, 5, 1); err != nil {
		t.Fatalf("admit new generation: %v", err)
	}
	if err := a.Admit(s3, 3, 1, 1); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("window carried across generation: got %v", err)
	}
}

func TestAdvanceGenerationRejectsRegressionAndUnknownTenant(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 10, 5)
	if err := a.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("advance to 2: %v", err)
	}
	if err := a.AdvanceGeneration("a", 2); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("same generation: got %v", err)
	}
	if err := a.AdvanceGeneration("a", 1); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("older generation: got %v", err)
	}
	if err := a.AdvanceGeneration("ghost", 3); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("unknown tenant: got %v", err)
	}
	if err := a.AdvanceGeneration("a", ^uint64(0)); err != nil {
		t.Fatalf("advance to max: %v", err)
	}
	if err := a.AdvanceGeneration("a", ^uint64(0)); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("max generation reuse: got %v", err)
	}
	if _, err := a.OpenSession("a", ^uint64(0), 1, 1, 0); err != nil {
		t.Fatalf("open at max generation: %v", err)
	}
	stats := a.Stats()
	if stats.GenerationAdvances != 2 || stats.Rejected != 0 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestSnapshotRestoreRoundTripPreservesGenerationAndWindow(t *testing.T) {
	cfg := testConfig()
	a := newTestArbiter(t, cfg)
	mustRegister(t, a, "a", 10, 10)
	if err := a.AdvanceGeneration("a", 2); err != nil {
		t.Fatalf("advance a: %v", err)
	}
	sa := mustOpen(t, a, "a", 2, 20, 20, 3)
	if err := a.Admit(sa, 2, 4, 3); err != nil {
		t.Fatalf("admit a: %v", err)
	}
	mustRegister(t, a, "b", 20, 20)
	sb := mustOpen(t, a, "b", 0, 10, 30, 1)
	if err := a.Admit(sb, 0, 5, 1); err != nil {
		t.Fatalf("admit b: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newTestArbiter(t, cfg)
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	infoA, err := other.TenantInfo("a")
	if err != nil || infoA.Quota != 10 || infoA.Window != 10 || infoA.Generation != 2 || infoA.Used != 4 || infoA.ActiveSessions != 1 {
		t.Fatalf("restored tenant a: %+v err=%v", infoA, err)
	}
	leaseA, err := other.SessionInfo(sa)
	if err != nil || !leaseA.Active || leaseA.Generation != 2 || leaseA.Charged != 4 || leaseA.Deadline != 23 {
		t.Fatalf("restored session a: %+v err=%v", leaseA, err)
	}
	stats := other.Stats()
	if stats.Opened != 2 || stats.Admitted != 2 || stats.Tenants != 2 || stats.ActiveSessions != 2 || stats.WindowUsed != 9 {
		t.Fatalf("restored stats: %+v", stats)
	}
	if _, err := other.OpenSession("a", 1, 1, 5, 4); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale open after restore: got %v", err)
	}
	fresh := mustOpen(t, other, "a", 2, 1, 5, 4)
	if fresh <= sa || fresh <= sb {
		t.Fatalf("next id reused: fresh=%d sa=%d sb=%d", fresh, sa, sb)
	}
	if err := other.Admit(sa, 2, 6, 4); err != nil {
		t.Fatalf("admit to restored quota: %v", err)
	}
	if err := other.Admit(sa, 2, 1, 4); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("restored quota overflow: got %v", err)
	}
	if infoB, _ := other.TenantInfo("b"); infoB.Used != 5 {
		t.Fatalf("tenant b changed: %+v", infoB)
	}
}

func TestRestoreRejectsCorruptAndVersionMismatchAtomically(t *testing.T) {
	source := newTestArbiter(t, testConfig())
	mustRegister(t, source, "a", 10, 10)
	s := mustOpen(t, source, "a", 0, 100, 10, 0)
	if err := source.Admit(s, 0, 4, 0); err != nil {
		t.Fatalf("source admit: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("source snapshot: %v", err)
	}
	target := newTestArbiter(t, testConfig())
	mustRegister(t, target, "b", 20, 20)
	ts := mustOpen(t, target, "b", 0, 100, 10, 0)
	if err := target.Admit(ts, 0, 2, 0); err != nil {
		t.Fatalf("target admit: %v", err)
	}
	assertTarget := func() {
		t.Helper()
		tenant, err := target.TenantInfo("b")
		if err != nil || tenant.Used != 2 || tenant.ActiveSessions != 1 {
			t.Fatalf("target tenant changed: %+v err=%v", tenant, err)
		}
		session, err := target.SessionInfo(ts)
		if err != nil || !session.Active || session.Charged != 2 {
			t.Fatalf("target session changed: %+v err=%v", session, err)
		}
	}
	if err := target.Restore([]byte("{")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("corrupt json: got %v", err)
	}
	assertTarget()
	obj := snapshotObject(t, data)
	obj["version"] = float64(99)
	bad, _ := json.Marshal(obj)
	if err := target.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("version mismatch: got %v", err)
	}
	assertTarget()
	if err := target.Restore([]byte("null")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("null snapshot: got %v", err)
	}
	assertTarget()
}

func TestRestoreRejectsWindowAccountingTamperAtomically(t *testing.T) {
	source := newTestArbiter(t, testConfig())
	mustRegister(t, source, "a", 10, 10)
	s := mustOpen(t, source, "a", 0, 100, 10, 3)
	if err := source.Admit(s, 0, 4, 3); err != nil {
		t.Fatalf("source admit: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("source snapshot: %v", err)
	}
	target := newTestArbiter(t, testConfig())
	mustRegister(t, target, "b", 20, 20)
	ts := mustOpen(t, target, "b", 0, 100, 10, 0)
	if err := target.Admit(ts, 0, 2, 0); err != nil {
		t.Fatalf("target admit: %v", err)
	}
	assertTarget := func() {
		t.Helper()
		tenant, err := target.TenantInfo("b")
		if err != nil || tenant.Used != 2 || tenant.ActiveSessions != 1 {
			t.Fatalf("target tenant changed: %+v err=%v", tenant, err)
		}
	}
	restoreBad := func(obj map[string]interface{}) {
		t.Helper()
		bad, _ := json.Marshal(obj)
		if err := target.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("expected ErrInvalidSnapshot, got %v", err)
		}
		assertTarget()
	}
	obj := snapshotObject(t, data)
	objectAt(t, objectList(t, obj, "tenants"), 0)["used"] = float64(99)
	restoreBad(obj)

	obj = snapshotObject(t, data)
	tenant := objectAt(t, objectList(t, obj, "tenants"), 0)
	objectAt(t, objectList(t, tenant, "entries"), 0)["weight"] = float64(7)
	restoreBad(obj)

	obj = snapshotObject(t, data)
	objectAt(t, objectList(t, obj, "tenants"), 0)["quota"] = float64(1 << 21)
	restoreBad(obj)

	obj = snapshotObject(t, data)
	tenant = objectAt(t, objectList(t, obj, "tenants"), 0)
	objectAt(t, objectList(t, tenant, "entries"), 0)["at"] = float64(99)
	restoreBad(obj)
}

func TestRestoreRejectsGenerationAndDuplicateTamperAtomically(t *testing.T) {
	source := newTestArbiter(t, testConfig())
	mustRegister(t, source, "a", 10, 10)
	mustOpen(t, source, "a", 0, 10, 10, 0)
	mustOpen(t, source, "a", 0, 10, 10, 0)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("source snapshot: %v", err)
	}
	target := newTestArbiter(t, testConfig())
	mustRegister(t, target, "b", 20, 20)
	ts := mustOpen(t, target, "b", 0, 100, 10, 0)
	if err := target.Admit(ts, 0, 2, 0); err != nil {
		t.Fatalf("target admit: %v", err)
	}
	assertTarget := func() {
		t.Helper()
		tenant, err := target.TenantInfo("b")
		if err != nil || tenant.Used != 2 || tenant.ActiveSessions != 1 {
			t.Fatalf("target tenant changed: %+v err=%v", tenant, err)
		}
	}
	restoreBad := func(obj map[string]interface{}) {
		t.Helper()
		bad, _ := json.Marshal(obj)
		if err := target.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("expected ErrInvalidSnapshot, got %v", err)
		}
		assertTarget()
	}
	obj := snapshotObject(t, data)
	objectAt(t, objectList(t, obj, "sessions"), 0)["generation"] = float64(99)
	restoreBad(obj)

	obj = snapshotObject(t, data)
	tenants := objectList(t, obj, "tenants")
	obj["tenants"] = append(tenants, tenants[0])
	restoreBad(obj)

	obj = snapshotObject(t, data)
	sessions := objectList(t, obj, "sessions")
	obj["sessions"] = append(sessions, sessions[0])
	restoreBad(obj)

	obj = snapshotObject(t, data)
	objectAt(t, objectList(t, obj, "sessions"), 0)["budget"] = float64((1 << 20) + 1)
	restoreBad(obj)

	obj = snapshotObject(t, data)
	obj["next_session_id"] = float64(1)
	restoreBad(obj)
}

func TestSnapshotConsistentDuringConcurrentMutation(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 256, 1000)
	s := mustOpen(t, a, "a", 0, 1<<20, 1000, 1)
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				err := a.Admit(s, 0, 1, 1)
				if err != nil && !errors.Is(err, impl.ErrQuotaExhausted) {
					errCh <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 20; i++ {
		data, err := a.Snapshot()
		if err != nil {
			errCh <- err
			break
		}
		other := newTestArbiter(t, testConfig())
		if err := other.Restore(data); err != nil {
			errCh <- err
			break
		}
		tenant, err := other.TenantInfo("a")
		if err != nil {
			errCh <- err
			break
		}
		if tenant.Used < 0 || tenant.Used > 256 {
			errCh <- errors.New("restored usage out of bounds")
			break
		}
		session, err := other.SessionInfo(s)
		if err != nil || !session.Active || session.Charged != tenant.Used {
			errCh <- errors.New("restored session inconsistent")
			break
		}
		if stats := other.Stats(); stats.WindowUsed != tenant.Used {
			errCh <- errors.New("restored window counter inconsistent")
			break
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("snapshot or mutation inconsistency: %v", err)
	}
	tenant, _ := a.TenantInfo("a")
	session, _ := a.SessionInfo(s)
	if tenant.Used != 256 || session.Charged != 256 {
		t.Fatalf("tenant=%+v session=%+v", tenant, session)
	}
	if stats := a.Stats(); stats.Admitted != 256 || stats.Tenants != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestConcurrentAdmit64WayQuotaExactness(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 64, 1000)
	s := mustOpen(t, a, "a", 0, 1<<20, 1000, 1)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := a.Admit(s, 0, 1, 1); err == nil {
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
	tenant, _ := a.TenantInfo("a")
	session, _ := a.SessionInfo(s)
	if tenant.Used != 64 || session.Charged != 64 {
		t.Fatalf("tenant=%+v session=%+v", tenant, session)
	}
	if err := a.Admit(s, 0, 1, 1); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("exact quota overflow: got %v", err)
	}
	if stats := a.Stats(); stats.Admitted != 64 || stats.Rejected != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestConcurrent128MixedGenerationWindowBoundary(t *testing.T) {
	a := newTestArbiter(t, testConfig())
	mustRegister(t, a, "a", 64, 10)
	var oldIDs []uint64
	for i := 0; i < 32; i++ {
		id := mustOpen(t, a, "a", 0, 100, 1000, 0)
		if err := a.Admit(id, 0, 1, 0); err != nil {
			t.Fatalf("seed admit %d: %v", i, err)
		}
		oldIDs = append(oldIDs, id)
	}
	if err := a.AdvanceGeneration("a", 1); err != nil {
		t.Fatalf("advance: %v", err)
	}
	var newIDs []uint64
	for i := 0; i < 64; i++ {
		newIDs = append(newIDs, mustOpen(t, a, "a", 1, 100, 1000, 0))
	}
	var oldStale, oldOK, newOK, newQuota, other int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := a.Admit(oldIDs[i%len(oldIDs)], 0, 1, 10)
			switch {
			case errors.Is(err, impl.ErrGenerationStale):
				atomic.AddInt64(&oldStale, 1)
			case err == nil:
				atomic.AddInt64(&oldOK, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}(i)
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := a.Admit(newIDs[i], 1, 1, 10)
			switch {
			case err == nil:
				atomic.AddInt64(&newOK, 1)
			case errors.Is(err, impl.ErrQuotaExhausted):
				atomic.AddInt64(&newQuota, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}(i)
	}
	wg.Wait()
	if oldStale != 64 || oldOK != 0 {
		t.Fatalf("old generation: stale=%d admitted=%d, want 64/0", oldStale, oldOK)
	}
	if newOK != 64 || newQuota != 0 || other != 0 {
		t.Fatalf("window boundary: ok=%d quota=%d other=%d, want 64/0/0", newOK, newQuota, other)
	}
	tenant, _ := a.TenantInfo("a")
	if tenant.Used != 64 || tenant.Generation != 1 || tenant.ActiveSessions != 64 {
		t.Fatalf("tenant after boundary: %+v", tenant)
	}
	stats := a.Stats()
	if stats.Admitted != 96 || stats.Rejected != 64 || stats.Revoked != 32 || stats.WindowUsed != 64 {
		t.Fatalf("stats after boundary: %+v", stats)
	}
	if err := a.Admit(newIDs[0], 1, 1, 10); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("boundary quota overflow: got %v", err)
	}
}

func TestTrapGenerationRevocationUnderConcurrentQuotaPressure(t *testing.T) {
	cfg := testConfig()
	cfg.MaxSessions = 4096
	a := newTestArbiter(t, cfg)
	mustRegister(t, a, "hot", 64, 1000)
	var oldIDs []uint64
	for i := 0; i < 64; i++ {
		oldIDs = append(oldIDs, mustOpen(t, a, "hot", 0, 1, 1000, 0))
	}
	if err := a.AdvanceGeneration("hot", 1); err != nil {
		t.Fatalf("AdvanceGeneration: %v", err)
	}
	var newIDs []uint64
	for i := 0; i < 128; i++ {
		newIDs = append(newIDs, mustOpen(t, a, "hot", 1, 1, 1000, 0))
	}
	var oldStale, oldOK, newOK, newQuota, other int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := a.Admit(oldIDs[i%len(oldIDs)], 0, 1, 1)
			switch {
			case errors.Is(err, impl.ErrGenerationStale):
				atomic.AddInt64(&oldStale, 1)
			case err == nil:
				atomic.AddInt64(&oldOK, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}(i)
	}
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := a.Admit(newIDs[i], 1, 1, 1)
			switch {
			case err == nil:
				atomic.AddInt64(&newOK, 1)
			case errors.Is(err, impl.ErrQuotaExhausted):
				atomic.AddInt64(&newQuota, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}(i)
	}
	wg.Wait()
	if oldStale != 128 || oldOK != 0 {
		t.Fatalf("old generation: stale=%d admitted=%d, want 128/0", oldStale, oldOK)
	}
	if newOK != 64 || newQuota != 64 || other != 0 {
		t.Fatalf("new generation: ok=%d quota=%d other=%d, want 64/64/0", newOK, newQuota, other)
	}
	tenant, _ := a.TenantInfo("hot")
	if tenant.Used != 64 || tenant.Generation != 1 || tenant.ActiveSessions != 128 {
		t.Fatalf("tenant after trap: %+v", tenant)
	}
	stats := a.Stats()
	if stats.Admitted != 64 || stats.Revoked != 64 || stats.Rejected != 192 {
		t.Fatalf("stats after trap: %+v", stats)
	}

	clone := newTestArbiter(t, cfg)
	mustRegister(t, clone, "x", 100, 1000)
	x := mustOpen(t, clone, "x", 0, 1<<20, 1000, 0)
	for i := 0; i < 64; i++ {
		if err := clone.Admit(x, 0, 1, 0); err != nil {
			t.Fatalf("clone seed admit %d: %v", i, err)
		}
	}
	mustRegister(t, clone, "hot", 64, 1000)
	if err := clone.AdvanceGeneration("hot", 1); err != nil {
		t.Fatalf("clone advance: %v", err)
	}
	h := mustOpen(t, clone, "hot", 1, 1<<20, 1000, 1)
	for i := 0; i < 64; i++ {
		if err := clone.Admit(h, 1, 1, 1); err != nil {
			t.Fatalf("clone hot admit %d: %v", i, err)
		}
	}
	leaky, err := clone.Snapshot()
	if err != nil {
		t.Fatalf("clone snapshot: %v", err)
	}
	if err := a.Restore(leaky); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("leaky restore accepted: %v", err)
	}
	tenant, _ = a.TenantInfo("hot")
	if tenant.Used != 64 || tenant.ActiveSessions != 128 || tenant.Generation != 1 {
		t.Fatalf("quota leak after failed restore: %+v", tenant)
	}
	if _, err := a.TenantInfo("x"); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("partial tenant merge after failed restore: %v", err)
	}
	stats = a.Stats()
	if stats.Admitted != 64 || stats.Revoked != 64 || stats.Rejected != 192 {
		t.Fatalf("stats changed after failed restore: %+v", stats)
	}
	probe := mustOpen(t, a, "hot", 1, 1, 100, 1)
	if err := a.Admit(probe, 1, 1, 1); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("window quota leaked after failed restore: got %v", err)
	}
}
