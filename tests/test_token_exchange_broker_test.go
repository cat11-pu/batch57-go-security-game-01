package task_test

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-12"
)

func testConfig() impl.Config {
	return impl.Config{MaxTenants: 8, MaxTokens: 4096, MaxTTL: 1 << 20, MaxReplay: 4096}
}

func newBroker(t *testing.T, cfg impl.Config) *impl.Broker {
	t.Helper()
	b, err := impl.NewBroker(cfg)
	if err != nil {
		t.Fatalf("NewBroker failed: %v", err)
	}
	if b == nil {
		t.Fatal("NewBroker returned nil")
	}
	return b
}

func mustTenant(t *testing.T, b *impl.Broker, name string, quota int) {
	t.Helper()
	if err := b.RegisterTenant(name, quota); err != nil {
		t.Fatalf("RegisterTenant(%q, %d) failed: %v", name, quota, err)
	}
}

func mustIssue(t *testing.T, b *impl.Broker, tenant, subject, actor string, gen, ttl, now uint64) impl.Token {
	t.Helper()
	tok, err := b.Issue(tenant, subject, actor, gen, ttl, now)
	if err != nil {
		t.Fatalf("Issue(%q, %q, %q, %d, %d, %d) failed: %v", tenant, subject, actor, gen, ttl, now, err)
	}
	return tok
}

func decodeSnapshot(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	return m
}

func encodeSnapshot(t *testing.T, m map[string]interface{}) []byte {
	t.Helper()
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("encode snapshot: %v", err)
	}
	return data
}

func tenantNode(t *testing.T, m map[string]interface{}, i int) map[string]interface{} {
	t.Helper()
	list, ok := m["tenants"].([]interface{})
	if !ok || len(list) <= i {
		t.Fatalf("snapshot has no tenant node %d", i)
	}
	node, ok := list[i].(map[string]interface{})
	if !ok {
		t.Fatalf("tenant node %d is not an object", i)
	}
	return node
}

func TestNewBrokerRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxTenants: -1, MaxTokens: 1, MaxTTL: 1, MaxReplay: 1},
		{MaxTenants: 1, MaxTokens: 0, MaxTTL: 1, MaxReplay: 1},
		{MaxTenants: 1, MaxTokens: 1, MaxTTL: 0, MaxReplay: 1},
		{MaxTenants: 1, MaxTokens: 1, MaxTTL: 1, MaxReplay: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewBroker(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestRegisterTenantRejectsBlankDuplicateAndCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTenants = 2
	b := newBroker(t, cfg)
	if err := b.RegisterTenant("", 5); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank name: got %v", err)
	}
	if err := b.RegisterTenant("acme", 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero quota: got %v", err)
	}
	if err := b.RegisterTenant("acme", -3); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative quota: got %v", err)
	}
	mustTenant(t, b, "acme", 5)
	if err := b.RegisterTenant("acme", 6); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate: got %v", err)
	}
	mustTenant(t, b, "beta", 5)
	if err := b.RegisterTenant("gamma", 5); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("tenant capacity: got %v", err)
	}
	info, err := b.TenantInfo("acme")
	if err != nil {
		t.Fatalf("TenantInfo: %v", err)
	}
	if info.Name != "acme" || info.Quota != 5 || info.Generation != 1 || info.Active != 0 || info.Replay != 0 {
		t.Fatalf("unexpected tenant info: %+v", info)
	}
	if got := b.Stats().Rejected; got != 5 {
		t.Fatalf("rejected=%d, want 5", got)
	}
}

func TestUnknownTenantRejectedOnEveryEntryPoint(t *testing.T) {
	b := newBroker(t, testConfig())
	if _, err := b.Issue("ghost", "alice", "svc-a", 1, 10, 0); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("issue: got %v", err)
	}
	if _, err := b.Exchange("ghost", 1, 1, "alice", "svc-b", 10, 0); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("exchange: got %v", err)
	}
	if err := b.Revoke("ghost", 1); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("revoke: got %v", err)
	}
	if err := b.Rotate("ghost", 2); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("rotate: got %v", err)
	}
	if _, err := b.TenantInfo("ghost"); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("tenant info: got %v", err)
	}
	if got := b.Stats().Rejected; got != 4 {
		t.Fatalf("rejected=%d, want 4", got)
	}
}

func TestIssueRejectsInvalidBindingAndSelfDelegation(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	if _, err := b.Issue("acme", "", "svc-a", 1, 10, 0); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("empty subject: got %v", err)
	}
	if _, err := b.Issue("acme", "alice", "", 1, 10, 0); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("empty actor: got %v", err)
	}
	if _, err := b.Issue("acme", "alice", "alice", 1, 10, 0); !errors.Is(err, impl.ErrBindingConflict) {
		t.Fatalf("self delegation: got %v", err)
	}
	info, err := b.TenantInfo("acme")
	if err != nil || info.Active != 0 {
		t.Fatalf("tenant info after rejects: %+v err=%v", info, err)
	}
	mustIssue(t, b, "acme", "alice", "svc-a", 1, 10, 0)
}

func TestIssueRequiresExplicitGeneration(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	if _, err := b.Issue("acme", "alice", "svc-a", 0, 10, 0); !errors.Is(err, impl.ErrGenerationMissing) {
		t.Fatalf("zero generation: got %v", err)
	}
	if _, err := b.Issue("acme", "alice", "svc-a", 2, 10, 0); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("ahead generation: got %v", err)
	}
	mustIssue(t, b, "acme", "alice", "svc-a", 1, 10, 0)
	if err := b.Rotate("acme", 2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := b.Issue("acme", "alice", "svc-a", 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale generation: got %v", err)
	}
	mustIssue(t, b, "acme", "alice", "svc-a", 2, 10, 0)
}

func TestIssueRejectsInvalidTTLAndOverflow(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTTL = 100
	b := newBroker(t, cfg)
	mustTenant(t, b, "acme", 2)
	if _, err := b.Issue("acme", "alice", "svc-a", 1, 0, 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl: got %v", err)
	}
	if _, err := b.Issue("acme", "alice", "svc-a", 1, 101, 0); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("oversized ttl: got %v", err)
	}
	if _, err := b.Issue("acme", "alice", "svc-a", 1, 2, ^uint64(0)-1); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("ttl overflow: got %v", err)
	}
	if info, err := b.TenantInfo("acme"); err != nil || info.Active != 0 {
		t.Fatalf("tenant info after rejects: %+v err=%v", info, err)
	}
	mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 0)
}

func TestIssueStopsAtExactQuota(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 2)
	first := mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 0)
	mustIssue(t, b, "acme", "alice", "svc-b", 1, 100, 0)
	if _, err := b.Issue("acme", "alice", "svc-c", 1, 100, 0); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	info, err := b.TenantInfo("acme")
	if err != nil || info.Active != 2 || info.Quota != 2 {
		t.Fatalf("tenant info after quota reject: %+v err=%v", info, err)
	}
	if err := b.Revoke("acme", first.JTI); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	mustIssue(t, b, "acme", "alice", "svc-c", 1, 100, 0)
	if stats := b.Stats(); stats.Rejected != 1 || stats.Revoked != 1 {
		t.Fatalf("stats after quota cycle: %+v", stats)
	}
}

func TestIssueRejectsGlobalCapacityExhaustion(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTokens = 2
	b := newBroker(t, cfg)
	mustTenant(t, b, "acme", 10)
	mustTenant(t, b, "beta", 10)
	first := mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 0)
	mustIssue(t, b, "beta", "bob", "svc-b", 1, 100, 0)
	if _, err := b.Issue("acme", "alice", "svc-c", 1, 100, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if err := b.Revoke("acme", first.JTI); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	mustIssue(t, b, "acme", "alice", "svc-c", 1, 100, 0)
}

func TestExchangeRotatesActorAndPreservesSubject(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	first := mustIssue(t, b, "acme", "alice", "svc-read", 1, 100, 10)
	next, err := b.Exchange("acme", first.JTI, 1, "alice", "svc-admin", 50, 20)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if next.JTI == first.JTI {
		t.Fatal("successor reused the redeemed identifier")
	}
	if next.Tenant != "acme" || next.Subject != "alice" || next.Actor != "svc-admin" || next.Generation != 1 {
		t.Fatalf("unexpected successor: %+v", next)
	}
	if next.Expires != 70 {
		t.Fatalf("successor expires=%d, want 70", next.Expires)
	}
	old, err := b.TokenInfo("acme", first.JTI)
	if err != nil {
		t.Fatalf("TokenInfo(old): %v", err)
	}
	if old.Active || !old.Redeemed || old.Revoked {
		t.Fatalf("old token not redeemed: %+v", old)
	}
	fresh, err := b.TokenInfo("acme", next.JTI)
	if err != nil {
		t.Fatalf("TokenInfo(new): %v", err)
	}
	if !fresh.Active || fresh.Redeemed || fresh.Actor != "svc-admin" {
		t.Fatalf("successor not active: %+v", fresh)
	}
	info, err := b.TenantInfo("acme")
	if err != nil || info.Active != 1 || info.Replay != 1 {
		t.Fatalf("tenant info after exchange: %+v err=%v", info, err)
	}
	if stats := b.Stats(); stats.Issued != 1 || stats.Exchanged != 1 || stats.ActiveTokens != 1 {
		t.Fatalf("stats after exchange: %+v", stats)
	}
}

func TestExchangeRejectsSubjectMismatch(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 2)
	tok := mustIssue(t, b, "acme", "alice", "svc-read", 1, 100, 0)
	if _, err := b.Exchange("acme", tok.JTI, 1, "bob", "svc-admin", 10, 5); !errors.Is(err, impl.ErrSubjectMismatch) {
		t.Fatalf("expected ErrSubjectMismatch, got %v", err)
	}
	info, err := b.TokenInfo("acme", tok.JTI)
	if err != nil || !info.Active || info.Redeemed {
		t.Fatalf("token changed after mismatch: %+v err=%v", info, err)
	}
	if ti, err := b.TenantInfo("acme"); err != nil || ti.Active != 1 || ti.Replay != 0 {
		t.Fatalf("tenant info after mismatch: %+v err=%v", ti, err)
	}
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-admin", 10, 5); err != nil {
		t.Fatalf("matching subject exchange failed: %v", err)
	}
}

func TestExchangeRejectsEmptyOrSelfActor(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 2)
	tok := mustIssue(t, b, "acme", "alice", "svc-read", 1, 100, 0)
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "", 10, 5); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("empty actor: got %v", err)
	}
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "alice", 10, 5); !errors.Is(err, impl.ErrBindingConflict) {
		t.Fatalf("self actor: got %v", err)
	}
	info, err := b.TokenInfo("acme", tok.JTI)
	if err != nil || !info.Active || info.Redeemed {
		t.Fatalf("token changed after actor rejects: %+v err=%v", info, err)
	}
}

func TestExchangeReplayAndSaturationFailClosed(t *testing.T) {
	cfg := testConfig()
	cfg.MaxReplay = 2
	b := newBroker(t, cfg)
	mustTenant(t, b, "acme", 6)
	a := mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 0)
	bb := mustIssue(t, b, "acme", "alice", "svc-b", 1, 100, 0)
	c := mustIssue(t, b, "acme", "alice", "svc-c", 1, 100, 0)
	if _, err := b.Exchange("acme", a.JTI, 1, "alice", "svc-a2", 100, 5); err != nil {
		t.Fatalf("first exchange: %v", err)
	}
	if _, err := b.Exchange("acme", a.JTI, 1, "alice", "svc-a3", 100, 6); !errors.Is(err, impl.ErrTokenRedeemed) {
		t.Fatalf("replayed identifier: got %v", err)
	}
	if _, err := b.Exchange("acme", bb.JTI, 1, "alice", "svc-b2", 100, 7); err != nil {
		t.Fatalf("second exchange: %v", err)
	}
	if _, err := b.Exchange("acme", c.JTI, 1, "alice", "svc-c2", 100, 8); !errors.Is(err, impl.ErrReplaySaturated) {
		t.Fatalf("saturated replay table: got %v", err)
	}
	info, err := b.TokenInfo("acme", c.JTI)
	if err != nil || !info.Active || info.Redeemed {
		t.Fatalf("token consumed despite saturation: %+v err=%v", info, err)
	}
	ti, err := b.TenantInfo("acme")
	if err != nil || ti.Active != 3 || ti.Replay != 2 {
		t.Fatalf("tenant info after saturation: %+v err=%v", ti, err)
	}
	if stats := b.Stats(); stats.Exchanged != 2 || stats.Rejected != 2 {
		t.Fatalf("stats after saturation: %+v", stats)
	}
}

func TestExchangeRejectsUnknownAndForeignToken(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 2)
	mustTenant(t, b, "beta", 2)
	tok := mustIssue(t, b, "acme", "alice", "svc-read", 1, 100, 0)
	if _, err := b.Exchange("acme", tok.JTI+100, 1, "alice", "svc-b", 5, 1); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("unknown jti: got %v", err)
	}
	if _, err := b.Exchange("beta", tok.JTI, 1, "alice", "svc-b", 5, 1); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("foreign jti: got %v", err)
	}
	if err := b.Revoke("acme", tok.JTI+100); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("revoke unknown: got %v", err)
	}
	if _, err := b.TokenInfo("acme", tok.JTI+100); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("inspect unknown: got %v", err)
	}
	if info, err := b.TokenInfo("acme", tok.JTI); err != nil || !info.Active {
		t.Fatalf("original token damaged: %+v err=%v", info, err)
	}
}

func TestExchangeRejectsStaleAndRotatedGeneration(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	tok := mustIssue(t, b, "acme", "alice", "svc-read", 1, 100, 0)
	if err := b.Rotate("acme", 2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-next", 10, 5); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation request: got %v", err)
	}
	if _, err := b.Exchange("acme", tok.JTI, 2, "alice", "svc-next", 10, 5); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("rotated token presented as current: got %v", err)
	}
	if _, err := b.Issue("acme", "alice", "svc-x", 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale issue: got %v", err)
	}
	if _, err := b.Issue("acme", "alice", "svc-x", 3, 10, 0); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("ahead issue: got %v", err)
	}
	info, err := b.TokenInfo("acme", tok.JTI)
	if err != nil || info.Active || !info.Revoked {
		t.Fatalf("rotated token state: %+v err=%v", info, err)
	}
	mustIssue(t, b, "acme", "alice", "svc-x", 2, 10, 0)
}

func TestExchangeExpiresTokenAndFreesQuota(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 2)
	tok := mustIssue(t, b, "acme", "alice", "svc-read", 1, 5, 0)
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-next", 5, 5); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("exchange at deadline: got %v", err)
	}
	info, err := b.TokenInfo("acme", tok.JTI)
	if err != nil || info.Active || !info.Expired {
		t.Fatalf("token after deadline: %+v err=%v", info, err)
	}
	ti, err := b.TenantInfo("acme")
	if err != nil || ti.Active != 0 {
		t.Fatalf("quota not freed: %+v err=%v", ti, err)
	}
	if stats := b.Stats(); stats.Expired != 1 {
		t.Fatalf("expired counter=%d, want 1", stats.Expired)
	}
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-next", 5, 5); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("second exchange after expiry: got %v", err)
	}
	mustIssue(t, b, "acme", "alice", "svc-fresh", 1, 5, 5)
}

func TestExchangeSucceedsAtExactQuota(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 2)
	a := mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 0)
	bb := mustIssue(t, b, "acme", "alice", "svc-b", 1, 100, 0)
	next, err := b.Exchange("acme", a.JTI, 1, "alice", "svc-a2", 60, 10)
	if err != nil {
		t.Fatalf("exchange at exact quota: %v", err)
	}
	ti, err := b.TenantInfo("acme")
	if err != nil || ti.Active != 2 {
		t.Fatalf("occupancy changed by exchange: %+v err=%v", ti, err)
	}
	if info, err := b.TokenInfo("acme", bb.JTI); err != nil || !info.Active {
		t.Fatalf("sibling token damaged: %+v err=%v", info, err)
	}
	if info, err := b.TokenInfo("acme", next.JTI); err != nil || !info.Active {
		t.Fatalf("successor not active: %+v err=%v", info, err)
	}
}

func TestExchangeInvalidTTLKeepsTokenActive(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTTL = 50
	b := newBroker(t, cfg)
	mustTenant(t, b, "acme", 2)
	tok := mustIssue(t, b, "acme", "alice", "svc-read", 1, 40, 0)
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-next", 0, 5); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("zero ttl: got %v", err)
	}
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-next", 51, 5); !errors.Is(err, impl.ErrInvalidTTL) {
		t.Fatalf("oversized ttl: got %v", err)
	}
	info, err := b.TokenInfo("acme", tok.JTI)
	if err != nil || !info.Active || info.Redeemed {
		t.Fatalf("token consumed by invalid ttl: %+v err=%v", info, err)
	}
	if ti, err := b.TenantInfo("acme"); err != nil || ti.Replay != 0 {
		t.Fatalf("replay moved on invalid ttl: %+v err=%v", ti, err)
	}
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-next", 50, 5); err != nil {
		t.Fatalf("valid exchange after rejects: %v", err)
	}
}

func TestRevokeFreesQuotaAndBlocksReuse(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 2)
	tok := mustIssue(t, b, "acme", "alice", "svc-read", 1, 100, 0)
	if err := b.Revoke("acme", tok.JTI); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	info, err := b.TokenInfo("acme", tok.JTI)
	if err != nil || info.Active || !info.Revoked || info.Redeemed {
		t.Fatalf("token after revoke: %+v err=%v", info, err)
	}
	if ti, err := b.TenantInfo("acme"); err != nil || ti.Active != 0 {
		t.Fatalf("quota not freed: %+v err=%v", ti, err)
	}
	if err := b.Revoke("acme", tok.JTI); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("double revoke: got %v", err)
	}
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-next", 10, 5); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("exchange of revoked: got %v", err)
	}
	if err := b.Revoke("acme", tok.JTI+100); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("revoke unknown: got %v", err)
	}
	mustIssue(t, b, "acme", "alice", "svc-fresh", 1, 10, 0)
	if stats := b.Stats(); stats.Revoked != 1 {
		t.Fatalf("revoked counter=%d, want 1", stats.Revoked)
	}
}

func TestRotateAdvancesGenerationAndRevokesTokens(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	first := mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 0)
	second := mustIssue(t, b, "acme", "alice", "svc-b", 1, 100, 0)
	if err := b.Rotate("acme", 5); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	for _, id := range []uint64{first.JTI, second.JTI} {
		info, err := b.TokenInfo("acme", id)
		if err != nil || info.Active || !info.Revoked {
			t.Fatalf("token %d after rotation: %+v err=%v", id, info, err)
		}
	}
	ti, err := b.TenantInfo("acme")
	if err != nil || ti.Generation != 5 || ti.Active != 0 {
		t.Fatalf("tenant after rotation: %+v err=%v", ti, err)
	}
	if stats := b.Stats(); stats.Rotations != 1 || stats.Revoked != 2 {
		t.Fatalf("stats after rotation: %+v", stats)
	}
	if _, err := b.Issue("acme", "alice", "svc-x", 4, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation issue: got %v", err)
	}
	mustIssue(t, b, "acme", "alice", "svc-x", 5, 10, 0)
}

func TestRotateRejectsRegressionAndReuse(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 0)
	if err := b.Rotate("acme", 1); !errors.Is(err, impl.ErrRotationRegression) {
		t.Fatalf("same generation: got %v", err)
	}
	if err := b.Rotate("acme", 0); !errors.Is(err, impl.ErrRotationRegression) {
		t.Fatalf("zero generation: got %v", err)
	}
	if ti, err := b.TenantInfo("acme"); err != nil || ti.Generation != 1 {
		t.Fatalf("generation moved on regression: %+v err=%v", ti, err)
	}
	if err := b.Rotate("acme", 3); err != nil {
		t.Fatalf("Rotate(3): %v", err)
	}
	if err := b.Rotate("acme", 3); !errors.Is(err, impl.ErrRotationRegression) {
		t.Fatalf("reused generation: got %v", err)
	}
	if err := b.Rotate("acme", 2); !errors.Is(err, impl.ErrRotationRegression) {
		t.Fatalf("rewound generation: got %v", err)
	}
	if ti, err := b.TenantInfo("acme"); err != nil || ti.Generation != 3 {
		t.Fatalf("generation after rejects: %+v err=%v", ti, err)
	}
}

func TestExpireReleasesOnlyDueTokens(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	early := mustIssue(t, b, "acme", "alice", "svc-a", 1, 5, 10)
	late := mustIssue(t, b, "acme", "alice", "svc-b", 1, 20, 10)
	if n := b.Expire(14); n != 0 {
		t.Fatalf("Expire(14)=%d, want 0", n)
	}
	if n := b.Expire(15); n != 1 {
		t.Fatalf("Expire(15)=%d, want 1", n)
	}
	info, err := b.TokenInfo("acme", early.JTI)
	if err != nil || info.Active || !info.Expired {
		t.Fatalf("early token after expire: %+v err=%v", info, err)
	}
	if ti, err := b.TenantInfo("acme"); err != nil || ti.Active != 1 {
		t.Fatalf("tenant after first expire: %+v err=%v", ti, err)
	}
	if n := b.Expire(15); n != 0 {
		t.Fatalf("second Expire(15)=%d, want 0", n)
	}
	if n := b.Expire(30); n != 1 {
		t.Fatalf("Expire(30)=%d, want 1", n)
	}
	if info, err := b.TokenInfo("acme", late.JTI); err != nil || info.Active {
		t.Fatalf("late token after expire: %+v err=%v", info, err)
	}
	if stats := b.Stats(); stats.Expired != 2 || stats.ActiveTokens != 0 {
		t.Fatalf("stats after expiry: %+v", stats)
	}
}

func TestExpireExactDeadlineBoundary(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 2)
	tok := mustIssue(t, b, "acme", "alice", "svc-a", 1, 1, 0)
	if n := b.Expire(0); n != 0 {
		t.Fatalf("Expire(0)=%d, want 0", n)
	}
	if _, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-b", 5, 1); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("exchange at exact deadline: got %v", err)
	}
	if info, err := b.TokenInfo("acme", tok.JTI); err != nil || info.Active {
		t.Fatalf("token active at deadline: %+v err=%v", info, err)
	}
	if n := b.Expire(1); n != 0 {
		t.Fatalf("Expire after boundary expiry=%d, want 0", n)
	}
	mustIssue(t, b, "acme", "alice", "svc-fresh", 1, 1, 1)
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	mustTenant(t, b, "beta", 2)
	first := mustIssue(t, b, "acme", "alice", "svc-read", 1, 100, 5)
	second := mustIssue(t, b, "beta", "bob", "svc-write", 1, 10, 5)
	next, err := b.Exchange("acme", first.JTI, 1, "alice", "svc-admin", 40, 6)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	other := newBroker(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	acme, err := other.TenantInfo("acme")
	if err != nil || acme.Quota != 4 || acme.Generation != 1 || acme.Active != 1 || acme.Replay != 1 {
		t.Fatalf("restored acme: %+v err=%v", acme, err)
	}
	beta, err := other.TenantInfo("beta")
	if err != nil || beta.Active != 1 {
		t.Fatalf("restored beta: %+v err=%v", beta, err)
	}
	live, err := other.TokenInfo("acme", next.JTI)
	if err != nil || !live.Active || live.Subject != "alice" || live.Actor != "svc-admin" || live.Expires != 46 {
		t.Fatalf("restored successor: %+v err=%v", live, err)
	}
	if info, err := other.TokenInfo("beta", second.JTI); err != nil || !info.Active {
		t.Fatalf("restored beta token: %+v err=%v", info, err)
	}
	if _, err := other.Exchange("acme", first.JTI, 1, "alice", "svc-x", 5, 10); !errors.Is(err, impl.ErrTokenRedeemed) {
		t.Fatalf("replayed identifier after restore: got %v", err)
	}
	if stats := other.Stats(); stats.Tenants != 2 || stats.ActiveTokens != 2 || stats.Issued != 2 || stats.Exchanged != 1 {
		t.Fatalf("restored stats: %+v", stats)
	}
	fresh := mustIssue(t, other, "acme", "alice", "svc-next", 1, 10, 10)
	if fresh.JTI <= next.JTI {
		t.Fatalf("identifier space not preserved: fresh=%d previous=%d", fresh.JTI, next.JTI)
	}
}

func TestRestoreRejectsCorruptVersionAndConfigAtomically(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 2)
	tok := mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 0)
	if err := b.Restore([]byte("{")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("corrupt payload: got %v", err)
	}
	if info, err := b.TokenInfo("acme", tok.JTI); err != nil || !info.Active {
		t.Fatalf("state changed after corrupt restore: %+v err=%v", info, err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	m := decodeSnapshot(t, data)
	m["version"] = float64(99)
	if err := b.Restore(encodeSnapshot(t, m)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("version mismatch: got %v", err)
	}
	m = decodeSnapshot(t, data)
	cfgNode, ok := m["config"].(map[string]interface{})
	if !ok {
		t.Fatalf("snapshot has no config object: %v", m["config"])
	}
	cfgNode["max_tokens"] = float64(0)
	if err := b.Restore(encodeSnapshot(t, m)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("invalid config: got %v", err)
	}
	m = decodeSnapshot(t, data)
	m["next_jti"] = float64(0)
	if err := b.Restore(encodeSnapshot(t, m)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("zero next jti: got %v", err)
	}
	m = decodeSnapshot(t, data)
	m["next_jti"] = float64(1)
	if err := b.Restore(encodeSnapshot(t, m)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("next jti collides with live token: got %v", err)
	}
	if info, err := b.TokenInfo("acme", tok.JTI); err != nil || !info.Active {
		t.Fatalf("state changed after rejected restores: %+v err=%v", info, err)
	}
	if ti, err := b.TenantInfo("acme"); err != nil || ti.Active != 1 {
		t.Fatalf("tenant changed after rejected restores: %+v err=%v", ti, err)
	}
	mustIssue(t, b, "acme", "alice", "svc-b", 1, 10, 0)
}

func TestRestoreRejectsReplayAndGenerationInconsistencyAtomically(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	first := mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 0)
	second := mustIssue(t, b, "acme", "alice", "svc-b", 1, 100, 0)
	if _, err := b.Exchange("acme", first.JTI, 1, "alice", "svc-a2", 100, 5); err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	m := decodeSnapshot(t, data)
	node := tenantNode(t, m, 0)
	node["replay"] = []interface{}{float64(first.JTI), float64(first.JTI)}
	if err := b.Restore(encodeSnapshot(t, m)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("duplicate replay entry: got %v", err)
	}
	m = decodeSnapshot(t, data)
	node = tenantNode(t, m, 0)
	node["replay"] = []interface{}{float64(first.JTI), float64(second.JTI)}
	if err := b.Restore(encodeSnapshot(t, m)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("replay collides with live token: got %v", err)
	}
	m = decodeSnapshot(t, data)
	node = tenantNode(t, m, 0)
	tokens, ok := node["tokens"].([]interface{})
	if !ok || len(tokens) == 0 {
		t.Fatalf("snapshot has no live tokens: %v", node["tokens"])
	}
	tokenNode, ok := tokens[0].(map[string]interface{})
	if !ok {
		t.Fatalf("token node is not an object")
	}
	tokenNode["generation"] = float64(2)
	if err := b.Restore(encodeSnapshot(t, m)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("token generation mismatch: got %v", err)
	}
	m = decodeSnapshot(t, data)
	m["next_jti"] = float64(first.JTI)
	if err := b.Restore(encodeSnapshot(t, m)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("next jti behind replay history: got %v", err)
	}
	if ti, err := b.TenantInfo("acme"); err != nil || ti.Active != 2 || ti.Replay != 1 {
		t.Fatalf("tenant changed after rejected restores: %+v err=%v", ti, err)
	}
	if _, err := b.Exchange("acme", first.JTI, 1, "alice", "svc-x", 5, 10); !errors.Is(err, impl.ErrTokenRedeemed) {
		t.Fatalf("replay history lost: got %v", err)
	}
}

func TestRestoreKeepsReplayHistoryClosed(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	first := mustIssue(t, b, "acme", "alice", "svc-a", 1, 100, 10)
	next, err := b.Exchange("acme", first.JTI, 1, "alice", "svc-b", 60, 20)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newBroker(t, testConfig())
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, err := fresh.Exchange("acme", first.JTI, 1, "alice", "svc-c", 10, 30); !errors.Is(err, impl.ErrTokenRedeemed) {
		t.Fatalf("replayed identifier after restore: got %v", err)
	}
	if ti, err := fresh.TenantInfo("acme"); err != nil || ti.Replay != 1 || ti.Active != 1 {
		t.Fatalf("restored tenant: %+v err=%v", ti, err)
	}
	if info, err := fresh.TokenInfo("acme", next.JTI); err != nil || !info.Active || info.Actor != "svc-b" {
		t.Fatalf("restored live token: %+v err=%v", info, err)
	}
	if _, err := fresh.Exchange("acme", next.JTI, 1, "alice", "svc-c", 10, 30); err != nil {
		t.Fatalf("live token not exchangeable after restore: %v", err)
	}
}

func TestConcurrentIssue64ExactQuota(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 64)
	var ok, rejected int64
	var mu sync.Mutex
	seen := make(map[uint64]struct{}, 64)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, err := b.Issue("acme", "alice", "svc-a", 1, 100, 1)
			if err != nil {
				atomic.AddInt64(&rejected, 1)
				return
			}
			atomic.AddInt64(&ok, 1)
			mu.Lock()
			seen[tok.JTI] = struct{}{}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if ok != 64 || rejected != 0 {
		t.Fatalf("ok=%d rejected=%d, want 64/0", ok, rejected)
	}
	if len(seen) != 64 {
		t.Fatalf("distinct identifiers=%d, want 64", len(seen))
	}
	info, err := b.TenantInfo("acme")
	if err != nil || info.Active != 64 {
		t.Fatalf("tenant info: %+v err=%v", info, err)
	}
	if stats := b.Stats(); stats.ActiveTokens != 64 || stats.Issued != 64 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestConcurrentIssue128QuotaExhaustion(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 64)
	var ok, quota, other int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Issue("acme", "alice", "svc-a", 1, 100, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else if errors.Is(err, impl.ErrQuotaExceeded) {
				atomic.AddInt64(&quota, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 64 || quota != 64 || other != 0 {
		t.Fatalf("ok=%d quota=%d other=%d, want 64/64/0", ok, quota, other)
	}
	info, err := b.TenantInfo("acme")
	if err != nil || info.Active != 64 {
		t.Fatalf("tenant info: %+v err=%v", info, err)
	}
	if stats := b.Stats(); stats.ActiveTokens != 64 {
		t.Fatalf("active tokens=%d, want 64", stats.ActiveTokens)
	}
}

func TestConcurrentExchange128SingleWinner(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 4)
	tok := mustIssue(t, b, "acme", "alice", "svc-read", 1, 100, 0)
	var ok, redeemed, other int64
	var mu sync.Mutex
	winners := make([]uint64, 0, 1)
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			next, err := b.Exchange("acme", tok.JTI, 1, "alice", "svc-next", 100, 5)
			if err == nil {
				atomic.AddInt64(&ok, 1)
				mu.Lock()
				winners = append(winners, next.JTI)
				mu.Unlock()
				return
			}
			if errors.Is(err, impl.ErrTokenRedeemed) {
				atomic.AddInt64(&redeemed, 1)
				return
			}
			atomic.AddInt64(&other, 1)
		}()
	}
	wg.Wait()
	if ok != 1 || redeemed != 127 || other != 0 {
		t.Fatalf("ok=%d redeemed=%d other=%d, want 1/127/0", ok, redeemed, other)
	}
	if len(winners) != 1 {
		t.Fatalf("winners=%d, want 1", len(winners))
	}
	if info, err := b.TokenInfo("acme", winners[0]); err != nil || !info.Active {
		t.Fatalf("winner token not active: %+v err=%v", info, err)
	}
	ti, err := b.TenantInfo("acme")
	if err != nil || ti.Active != 1 || ti.Replay != 1 {
		t.Fatalf("tenant after race: %+v err=%v", ti, err)
	}
}

func TestTrapExchangeAndIssueShareOneQuota(t *testing.T) {
	b := newBroker(t, testConfig())
	mustTenant(t, b, "acme", 64)
	base := mustIssue(t, b, "acme", "alice", "svc-base", 1, 1000, 0)
	for i := 0; i < 63; i++ {
		mustIssue(t, b, "acme", "alice", "svc-fill", 1, 1000, 0)
	}
	if ti, err := b.TenantInfo("acme"); err != nil || ti.Active != 64 {
		t.Fatalf("prefill failed: %+v err=%v", ti, err)
	}
	var exchangeOK, exchangeReplay, issueOK, issueQuota, other int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Exchange("acme", base.JTI, 1, "alice", "svc-ex", 100, 5); err == nil {
				atomic.AddInt64(&exchangeOK, 1)
			} else if errors.Is(err, impl.ErrTokenRedeemed) {
				atomic.AddInt64(&exchangeReplay, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Issue("acme", "alice", "svc-new", 1, 100, 5); err == nil {
				atomic.AddInt64(&issueOK, 1)
			} else if errors.Is(err, impl.ErrQuotaExceeded) {
				atomic.AddInt64(&issueQuota, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	wg.Wait()
	if exchangeOK != 1 || exchangeReplay != 63 || issueOK != 0 || issueQuota != 64 || other != 0 {
		t.Fatalf("exchangeOK=%d exchangeReplay=%d issueOK=%d issueQuota=%d other=%d",
			exchangeOK, exchangeReplay, issueOK, issueQuota, other)
	}
	ti, err := b.TenantInfo("acme")
	if err != nil || ti.Active != 64 || ti.Replay != 1 {
		t.Fatalf("tenant after trap: %+v err=%v", ti, err)
	}
	if stats := b.Stats(); stats.ActiveTokens != 64 || stats.Exchanged != 1 {
		t.Fatalf("stats after trap: %+v", stats)
	}
}
