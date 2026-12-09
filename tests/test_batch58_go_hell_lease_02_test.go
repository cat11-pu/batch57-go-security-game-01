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

	impl "gsb/batch58-go-hell-lease-02"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxTenants:       16,
		MaxTokens:        8192,
		MaxCost:          1 << 20,
		MaxTTL:           1 << 20,
		MaxSnapshotBytes: 1 << 20,
	}
}

func newTestPool(t *testing.T, cfg impl.Config) *impl.TokenPool {
	t.Helper()
	p, err := impl.NewTokenPool(cfg)
	if err != nil {
		t.Fatalf("NewTokenPool failed: %v", err)
	}
	if p == nil {
		t.Fatal("NewTokenPool returned a nil pool")
	}
	return p
}

func mustTenant(t *testing.T, p *impl.TokenPool, name string, quota int64) {
	t.Helper()
	if err := p.RegisterTenant(name, quota); err != nil {
		t.Fatalf("RegisterTenant(%q, %d) failed: %v", name, quota, err)
	}
}

func mustAcquire(t *testing.T, p *impl.TokenPool, tenant string, generation uint64, cost int64, ttl, now uint64) uint64 {
	t.Helper()
	id, err := p.AcquireToken(tenant, generation, cost, ttl, now)
	if err != nil {
		t.Fatalf("AcquireToken(%q, gen=%d, cost=%d, ttl=%d, now=%d) failed: %v", tenant, generation, cost, ttl, now, err)
	}
	return id
}

func mustRelease(t *testing.T, p *impl.TokenPool, id uint64) {
	t.Helper()
	if err := p.ReleaseToken(id); err != nil {
		t.Fatalf("ReleaseToken(%d) failed: %v", id, err)
	}
}

func mustFence(t *testing.T, p *impl.TokenPool, tenant string, generation uint64) {
	t.Helper()
	if err := p.AdvanceGeneration(tenant, generation); err != nil {
		t.Fatalf("AdvanceGeneration(%q, %d) failed: %v", tenant, generation, err)
	}
}

func mustSnapshot(t *testing.T, p *impl.TokenPool) []byte {
	t.Helper()
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	return data
}

func mustTenantState(t *testing.T, p *impl.TokenPool, tenant string) impl.TenantState {
	t.Helper()
	st, err := p.TenantState(tenant)
	if err != nil {
		t.Fatalf("TenantState(%q) failed: %v", tenant, err)
	}
	return st
}

func mustTokenState(t *testing.T, p *impl.TokenPool, id uint64) impl.TokenState {
	t.Helper()
	tok, err := p.TokenState(id)
	if err != nil {
		t.Fatalf("TokenState(%d) failed: %v", id, err)
	}
	return tok
}

type rawDoc struct {
	Version int         `json:"version"`
	NextID  uint64      `json:"next_id"`
	Tenants []rawTenant `json:"tenants"`
	Tokens  []rawToken  `json:"tokens"`
}

type rawTenant struct {
	Name       string `json:"name"`
	Quota      int64  `json:"quota"`
	Reserved   int64  `json:"reserved"`
	Generation uint64 `json:"generation"`
}

type rawToken struct {
	ID         uint64 `json:"id"`
	Tenant     string `json:"tenant"`
	Generation uint64 `json:"generation"`
	Cost       int64  `json:"cost"`
	IssuedAt   uint64 `json:"issued_at"`
	Deadline   uint64 `json:"deadline"`
}

func parseSnapshot(t *testing.T, data []byte) rawDoc {
	t.Helper()
	var doc rawDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	return doc
}

func mutateSnapshot(t *testing.T, data []byte, mutate func(*rawDoc)) []byte {
	t.Helper()
	doc := parseSnapshot(t, data)
	mutate(&doc)
	out, err := json.Marshal(&doc)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	return out
}

func TestNewTokenPoolRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxTenants: -1, MaxTokens: 1, MaxCost: 1, MaxTTL: 1, MaxSnapshotBytes: 1},
		{MaxTenants: 1, MaxTokens: 0, MaxCost: 1, MaxTTL: 1, MaxSnapshotBytes: 1},
		{MaxTenants: 1, MaxTokens: 1, MaxCost: -5, MaxTTL: 1, MaxSnapshotBytes: 1},
		{MaxTenants: 1, MaxTokens: 1, MaxCost: 1, MaxTTL: 0, MaxSnapshotBytes: 1},
		{MaxTenants: 1, MaxTokens: 1, MaxCost: 1, MaxTTL: 1, MaxSnapshotBytes: 0},
	}
	for i, cfg := range cases {
		p, err := impl.NewTokenPool(cfg)
		if !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
		if p != nil {
			t.Fatalf("case %d: a rejected config must not yield a pool", i)
		}
	}
	p := newTestPool(t, testConfig())
	if s := p.Stats(); s.Tenants != 0 || s.ActiveTokens != 0 || s.Reserved != 0 || s.Acquired != 0 {
		t.Fatalf("fresh pool stats: %+v", s)
	}
}

func TestRegisterTenantRejectsBlankDuplicateAndCapacity(t *testing.T) {
	p := newTestPool(t, testConfig())
	if err := p.RegisterTenant("", 10); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank name: got %v", err)
	}
	if err := p.RegisterTenant("alpha", 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero quota: got %v", err)
	}
	if err := p.RegisterTenant("alpha", -4); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative quota: got %v", err)
	}
	mustTenant(t, p, "alpha", 10)
	if err := p.RegisterTenant("alpha", 20); !errors.Is(err, impl.ErrTenantExists) {
		t.Fatalf("duplicate tenant: got %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Quota != 10 || st.Reserved != 0 || st.Generation != 0 || st.ActiveTokens != 0 {
		t.Fatalf("tenant state after duplicate registration: %+v", st)
	}
	if got := p.Stats().Rejected; got != 4 {
		t.Fatalf("rejected=%d, want 4", got)
	}

	cfg := testConfig()
	cfg.MaxTenants = 1
	q := newTestPool(t, cfg)
	mustTenant(t, q, "only", 5)
	if err := q.RegisterTenant("second", 5); !errors.Is(err, impl.ErrPoolCapacity) {
		t.Fatalf("over MaxTenants: got %v", err)
	}
	if _, err := q.TenantState("second"); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("rejected tenant must not exist: got %v", err)
	}
	if got := q.Stats().Rejected; got != 1 {
		t.Fatalf("second pool rejected=%d, want 1", got)
	}
}

func TestAcquireTokenRejectsBadTenantCostAndTTL(t *testing.T) {
	p := newTestPool(t, testConfig())
	if _, err := p.AcquireToken("ghost", 0, 1, 1, 0); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("unknown tenant: got %v", err)
	}
	if _, err := p.AcquireToken("", 0, 1, 1, 0); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("blank tenant: got %v", err)
	}
	mustTenant(t, p, "alpha", 10)
	if _, err := p.AcquireToken("alpha", 0, 0, 1, 0); !errors.Is(err, impl.ErrCostInvalid) {
		t.Fatalf("zero cost: got %v", err)
	}
	if _, err := p.AcquireToken("alpha", 0, -3, 1, 0); !errors.Is(err, impl.ErrCostInvalid) {
		t.Fatalf("negative cost: got %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("rejected acquires changed tenant state: %+v", st)
	}
	if got := p.Stats().Rejected; got != 4 || p.Stats().Acquired != 0 {
		t.Fatalf("stats after rejected acquires: %+v", p.Stats())
	}

	cfg := testConfig()
	cfg.MaxTTL = 10
	q := newTestPool(t, cfg)
	mustTenant(t, q, "alpha", 10)
	if _, err := q.AcquireToken("alpha", 0, 1, 0, 0); !errors.Is(err, impl.ErrTTLInvalid) {
		t.Fatalf("zero ttl: got %v", err)
	}
	if _, err := q.AcquireToken("alpha", 0, 1, 11, 0); !errors.Is(err, impl.ErrTTLInvalid) {
		t.Fatalf("over max ttl: got %v", err)
	}
	max := ^uint64(0)
	if _, err := q.AcquireToken("alpha", 0, 1, 10, max-5); !errors.Is(err, impl.ErrTTLInvalid) {
		t.Fatalf("overflowing deadline: got %v", err)
	}
	id := mustAcquire(t, q, "alpha", 0, 1, 10, max-10)
	if tok := mustTokenState(t, q, id); tok.Deadline != max {
		t.Fatalf("deadline=%d, want %d", tok.Deadline, max)
	}
	if err := q.RenewToken(id, 0, 2, max-1); !errors.Is(err, impl.ErrTTLInvalid) {
		t.Fatalf("overflowing renewal: got %v", err)
	}
	if err := q.RenewToken(id, 0, 1, max-1); err != nil {
		t.Fatalf("renewal that exactly reaches the maximum: %v", err)
	}
	if n := q.ReclaimExpired(max); n != 1 {
		t.Fatalf("ReclaimExpired(max)=%d, want 1", n)
	}
	if got := q.Stats().Rejected; got != 4 {
		t.Fatalf("ttl pool rejected=%d, want 4", got)
	}
}

func TestAcquireTokenExactQuotaFullReservation(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	id := mustAcquire(t, p, "alpha", 0, 10, 5, 1)
	tok := mustTokenState(t, p, id)
	if tok.ID != id || tok.Tenant != "alpha" || tok.Generation != 0 {
		t.Fatalf("token identity: %+v", tok)
	}
	if tok.Cost != 10 || tok.IssuedAt != 1 || tok.Deadline != 6 || !tok.Active || tok.Closed != "" {
		t.Fatalf("token reservation: %+v", tok)
	}
	st := mustTenantState(t, p, "alpha")
	if st.Quota != 10 || st.Reserved != 10 || st.ActiveTokens != 1 {
		t.Fatalf("tenant state: %+v", st)
	}
	stats := p.Stats()
	if stats.Acquired != 1 || stats.Reserved != 10 || stats.ActiveTokens != 1 || stats.Tenants != 1 || stats.Rejected != 0 {
		t.Fatalf("stats: %+v", stats)
	}
	if stats.GenerationHops != 0 || stats.Released != 0 || stats.Reclaimed != 0 {
		t.Fatalf("fresh cumulative counters: %+v", stats)
	}
}

func TestAcquireTokenQuotaExhaustedNoStateChange(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	mustAcquire(t, p, "alpha", 0, 7, 5, 0)
	if _, err := p.AcquireToken("alpha", 0, 4, 5, 0); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("over quota: got %v", err)
	}
	st := mustTenantState(t, p, "alpha")
	if st.Reserved != 7 || st.ActiveTokens != 1 {
		t.Fatalf("rejected acquire changed state: %+v", st)
	}
	if p.Stats().Acquired != 1 || p.Stats().Rejected != 1 {
		t.Fatalf("stats: %+v", p.Stats())
	}
	id := mustAcquire(t, p, "alpha", 0, 3, 5, 0)
	if _, err := p.AcquireToken("alpha", 0, 1, 5, 0); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("quota after exact fill: got %v", err)
	}
	mustRelease(t, p, id)
	mustAcquire(t, p, "alpha", 0, 1, 5, 0)
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 8 {
		t.Fatalf("reserved=%d after recycling, want 8", st.Reserved)
	}
}

func TestAcquireTokenRejectsStaleAndFutureGeneration(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	mustFence(t, p, "alpha", 3)
	id := mustAcquire(t, p, "alpha", 3, 4, 10, 0)
	if _, err := p.AcquireToken("alpha", 2, 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale generation: got %v", err)
	}
	if _, err := p.AcquireToken("alpha", 4, 1, 10, 0); !errors.Is(err, impl.ErrGenerationAhead) {
		t.Fatalf("future generation: got %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 4 || st.Generation != 3 || st.ActiveTokens != 1 {
		t.Fatalf("rejected generation acquires changed state: %+v", st)
	}
	mustFence(t, p, "alpha", 4)
	if _, err := p.AcquireToken("alpha", 3, 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("generation reuse after fence: got %v", err)
	}
	if tok := mustTokenState(t, p, id); tok.Active || tok.Closed != "superseded" {
		t.Fatalf("fenced token: %+v", tok)
	}
	mustAcquire(t, p, "alpha", 4, 10, 10, 0)
	if got := p.Stats().Rejected; got != 3 {
		t.Fatalf("rejected=%d, want 3", got)
	}
}

func TestReleaseTokenFreesQuotaOnceAndRejectsReuse(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	if err := p.ReleaseToken(404); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("unknown token: got %v", err)
	}
	first := mustAcquire(t, p, "alpha", 0, 10, 5, 0)
	mustRelease(t, p, first)
	st := mustTenantState(t, p, "alpha")
	if st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("quota not freed: %+v", st)
	}
	tok := mustTokenState(t, p, first)
	if tok.Active || tok.Closed != "released" {
		t.Fatalf("released token state: %+v", tok)
	}
	if err := p.ReleaseToken(first); !errors.Is(err, impl.ErrTokenReleased) {
		t.Fatalf("double release: got %v", err)
	}
	second := mustAcquire(t, p, "alpha", 0, 10, 5, 0)
	if second <= first {
		t.Fatalf("token ids must never be recycled: %d then %d", first, second)
	}
	mustFence(t, p, "alpha", 2)
	fenced := mustAcquire(t, p, "alpha", 2, 3, 10, 0)
	mustFence(t, p, "alpha", 3)
	if err := p.ReleaseToken(fenced); !errors.Is(err, impl.ErrTokenReleased) {
		t.Fatalf("release of a superseded token: got %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("closed tokens leaked quota: %+v", st)
	}
	stats := p.Stats()
	if stats.Released != 1 {
		t.Fatalf("released=%d, want exactly 1", stats.Released)
	}
	if stats.Rejected != 3 {
		t.Fatalf("rejected=%d, want 3", stats.Rejected)
	}
}

func TestRenewTokenExtendsAndShrinksDeadline(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	id := mustAcquire(t, p, "alpha", 0, 5, 10, 100)
	if tok := mustTokenState(t, p, id); tok.Deadline != 110 {
		t.Fatalf("initial deadline=%d, want 110", tok.Deadline)
	}
	if err := p.RenewToken(id, 0, 30, 100); err != nil {
		t.Fatalf("extend: %v", err)
	}
	if tok := mustTokenState(t, p, id); tok.Deadline != 130 {
		t.Fatalf("extended deadline=%d, want 130", tok.Deadline)
	}
	if err := p.RenewToken(id, 0, 5, 120); err != nil {
		t.Fatalf("shrink: %v", err)
	}
	if tok := mustTokenState(t, p, id); tok.Deadline != 125 || tok.IssuedAt != 100 {
		t.Fatalf("shrunk token=%+v", tok)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 5 || st.ActiveTokens != 1 {
		t.Fatalf("renewal changed the reservation: %+v", st)
	}
	if p.Stats().Acquired != 1 || p.Stats().Released != 0 || p.Stats().Rejected != 0 {
		t.Fatalf("stats: %+v", p.Stats())
	}
}

func TestRenewTokenRejectsStaleAheadClosedAndInvalidTTL(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	mustFence(t, p, "alpha", 3)
	id := mustAcquire(t, p, "alpha", 3, 4, 10, 0)
	if err := p.RenewToken(id, 2, 10, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale generation renewal: got %v", err)
	}
	if err := p.RenewToken(id, 4, 10, 1); !errors.Is(err, impl.ErrGenerationAhead) {
		t.Fatalf("future generation renewal: got %v", err)
	}
	if err := p.RenewToken(id, 3, 0, 1); !errors.Is(err, impl.ErrTTLInvalid) {
		t.Fatalf("zero ttl renewal: got %v", err)
	}
	if err := p.RenewToken(id, 3, (1<<20)+1, 1); !errors.Is(err, impl.ErrTTLInvalid) {
		t.Fatalf("over max ttl renewal: got %v", err)
	}
	if err := p.RenewToken(id, 3, 1, ^uint64(0)); !errors.Is(err, impl.ErrTTLInvalid) {
		t.Fatalf("overflowing renewal: got %v", err)
	}
	if err := p.RenewToken(999, 3, 10, 1); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("unknown token renewal: got %v", err)
	}
	if tok := mustTokenState(t, p, id); tok.Deadline != 10 || !tok.Active {
		t.Fatalf("rejected renewals changed the token: %+v", tok)
	}
	mustRelease(t, p, id)
	if err := p.RenewToken(id, 3, 10, 1); !errors.Is(err, impl.ErrTokenReleased) {
		t.Fatalf("closed token renewal: got %v", err)
	}
	if got := p.Stats().Rejected; got != 7 {
		t.Fatalf("rejected=%d, want 7", got)
	}
}

func TestRenewTokenAtDeadlineLazilyExpires(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	id := mustAcquire(t, p, "alpha", 0, 4, 5, 10)
	if err := p.RenewToken(id, 0, 100, 15); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("renewal exactly at the deadline: got %v", err)
	}
	tok := mustTokenState(t, p, id)
	if tok.Active || tok.Closed != "expired" || tok.Deadline != 15 {
		t.Fatalf("expired token: %+v", tok)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("lazy expiry leaked quota: %+v", st)
	}
	if p.Stats().Reclaimed != 1 || p.Stats().Rejected != 1 {
		t.Fatalf("stats after lazy expiry: %+v", p.Stats())
	}
	if err := p.ReleaseToken(id); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("release of an expired token: got %v", err)
	}
	if got := p.Stats().Rejected; got != 2 {
		t.Fatalf("rejected=%d, want 2", got)
	}
	mustAcquire(t, p, "alpha", 0, 10, 5, 15)
}

func TestAdvanceGenerationFencesAndRejectsRegress(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	first := mustAcquire(t, p, "alpha", 0, 2, 10, 0)
	second := mustAcquire(t, p, "alpha", 0, 3, 10, 0)
	mustFence(t, p, "alpha", 5)
	for _, id := range []uint64{first, second} {
		tok := mustTokenState(t, p, id)
		if tok.Active || tok.Closed != "superseded" {
			t.Fatalf("token %d after fence: %+v", id, tok)
		}
	}
	st := mustTenantState(t, p, "alpha")
	if st.Generation != 5 || st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("tenant state after fence: %+v", st)
	}
	stats := p.Stats()
	if stats.GenerationHops != 1 || stats.ActiveTokens != 0 || stats.Reserved != 0 || stats.Released != 0 {
		t.Fatalf("stats after fence: %+v", stats)
	}
	if err := p.AdvanceGeneration("alpha", 5); !errors.Is(err, impl.ErrGenerationRegress) {
		t.Fatalf("same generation: got %v", err)
	}
	if err := p.AdvanceGeneration("alpha", 4); !errors.Is(err, impl.ErrGenerationRegress) {
		t.Fatalf("lower generation: got %v", err)
	}
	if err := p.AdvanceGeneration("ghost", 9); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("unknown tenant: got %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Generation != 5 {
		t.Fatalf("generation=%d after rejected fences, want 5", st.Generation)
	}
	mustAcquire(t, p, "alpha", 5, 5, 10, 0)
	if _, err := p.AcquireToken("alpha", 5, 6, 10, 0); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("quota after fence: got %v", err)
	}
	if p.Stats().GenerationHops != 1 || p.Stats().Rejected != 4 {
		t.Fatalf("final stats: %+v", p.Stats())
	}
}

func TestMaxTokensCapacityRejected(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTokens = 2
	p := newTestPool(t, cfg)
	mustTenant(t, p, "alpha", 100)
	first := mustAcquire(t, p, "alpha", 0, 1, 10, 0)
	mustAcquire(t, p, "alpha", 0, 1, 10, 0)
	if _, err := p.AcquireToken("alpha", 0, 1, 10, 0); !errors.Is(err, impl.ErrPoolCapacity) {
		t.Fatalf("over MaxTokens: got %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 2 || st.ActiveTokens != 2 {
		t.Fatalf("capacity rejection changed state: %+v", st)
	}
	mustRelease(t, p, first)
	third := mustAcquire(t, p, "alpha", 0, 1, 10, 0)
	if third == first {
		t.Fatal("closed tokens must not free an id for reuse")
	}
	if p.Stats().ActiveTokens != 2 || p.Stats().Rejected != 1 {
		t.Fatalf("stats: %+v", p.Stats())
	}
}

func TestReclaimExpiredOnlyDueAndIdempotent(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	short := mustAcquire(t, p, "alpha", 0, 2, 5, 10)
	long := mustAcquire(t, p, "alpha", 0, 3, 20, 10)
	if n := p.ReclaimExpired(14); n != 0 {
		t.Fatalf("ReclaimExpired(14)=%d, want 0", n)
	}
	if n := p.ReclaimExpired(15); n != 1 {
		t.Fatalf("ReclaimExpired(15)=%d, want 1", n)
	}
	if n := p.ReclaimExpired(15); n != 0 {
		t.Fatalf("second ReclaimExpired(15)=%d, want 0", n)
	}
	if tok := mustTokenState(t, p, short); tok.Active || tok.Closed != "expired" {
		t.Fatalf("short token: %+v", tok)
	}
	if tok := mustTokenState(t, p, long); !tok.Active {
		t.Fatalf("long token must stay active: %+v", tok)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 3 || st.ActiveTokens != 1 {
		t.Fatalf("tenant state after partial reclaim: %+v", st)
	}
	if n := p.ReclaimExpired(30); n != 1 {
		t.Fatalf("ReclaimExpired(30)=%d, want 1", n)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("tenant state after full reclaim: %+v", st)
	}
	if p.Stats().Reclaimed != 2 {
		t.Fatalf("reclaimed=%d, want 2", p.Stats().Reclaimed)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	src := newTestPool(t, testConfig())
	mustTenant(t, src, "alpha", 10)
	mustTenant(t, src, "beta", 20)
	mustFence(t, src, "alpha", 3)
	idAlpha := mustAcquire(t, src, "alpha", 3, 4, 10, 2)
	idBeta := mustAcquire(t, src, "beta", 0, 6, 20, 2)
	data := mustSnapshot(t, src)

	dst := newTestPool(t, testConfig())
	if err := dst.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	alpha := mustTenantState(t, dst, "alpha")
	if alpha.Quota != 10 || alpha.Reserved != 4 || alpha.Generation != 3 || alpha.ActiveTokens != 1 {
		t.Fatalf("restored alpha: %+v", alpha)
	}
	beta := mustTenantState(t, dst, "beta")
	if beta.Quota != 20 || beta.Reserved != 6 || beta.Generation != 0 || beta.ActiveTokens != 1 {
		t.Fatalf("restored beta: %+v", beta)
	}
	tokAlpha := mustTokenState(t, dst, idAlpha)
	if tokAlpha.Generation != 3 || tokAlpha.Cost != 4 || tokAlpha.IssuedAt != 2 || tokAlpha.Deadline != 12 || !tokAlpha.Active {
		t.Fatalf("restored alpha token: %+v", tokAlpha)
	}
	tokBeta := mustTokenState(t, dst, idBeta)
	if tokBeta.Generation != 0 || tokBeta.Cost != 6 || tokBeta.Deadline != 22 || !tokBeta.Active {
		t.Fatalf("restored beta token: %+v", tokBeta)
	}
	if again := mustSnapshot(t, dst); !bytes.Equal(again, data) {
		t.Fatalf("snapshot layout is not deterministic:\nfirst  %s\nsecond %s", data, again)
	}
	next := mustAcquire(t, dst, "alpha", 3, 6, 10, 2)
	if next != idBeta+1 {
		t.Fatalf("next token id=%d, want %d", next, idBeta+1)
	}
	if _, err := dst.AcquireToken("alpha", 3, 1, 10, 2); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("restored quota: got %v", err)
	}
	mustRelease(t, dst, idAlpha)
	if st := mustTenantState(t, dst, "alpha"); st.Reserved != 6 {
		t.Fatalf("reserved=%d after release, want 6", st.Reserved)
	}
	if dst.Stats().Acquired != 1 || dst.Stats().Released != 1 {
		t.Fatalf("restored pool counters must be pool local: %+v", dst.Stats())
	}
	if src.Stats().Acquired != 2 || src.Stats().ActiveTokens != 2 {
		t.Fatalf("source pool must be untouched: %+v", src.Stats())
	}
}

func TestRestoreRejectsCorruptAndEmpty(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	id := mustAcquire(t, p, "alpha", 0, 4, 10, 0)
	before := mustSnapshot(t, p)
	bad := [][]byte{
		nil,
		{},
		[]byte("{"),
		[]byte("null"),
		[]byte("[]"),
		[]byte("this is not a snapshot"),
		[]byte(`{"version":3}`),
	}
	for _, data := range bad {
		if err := p.Restore(data); !errors.Is(err, impl.ErrSnapshotInvalid) {
			t.Fatalf("input %q: expected ErrSnapshotInvalid, got %v", string(data), err)
		}
		if got := mustSnapshot(t, p); !bytes.Equal(got, before) {
			t.Fatalf("input %q changed live state:\nwant %s\ngot  %s", string(data), before, got)
		}
	}
	if tok := mustTokenState(t, p, id); !tok.Active {
		t.Fatalf("token lost after failed restores: %+v", tok)
	}
	if err := p.RenewToken(id, 0, 5, 1); err != nil {
		t.Fatalf("live token must stay usable: %v", err)
	}
	if p.Stats().Rejected != 0 {
		t.Fatalf("failed restores must not move counters: %+v", p.Stats())
	}
}

func TestRestoreRejectsVersionMismatch(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	mustAcquire(t, p, "alpha", 0, 4, 10, 0)
	good := mustSnapshot(t, p)
	for _, version := range []int{0, 1, 2, 4, 99} {
		bad := mutateSnapshot(t, good, func(doc *rawDoc) { doc.Version = version })
		if err := p.Restore(bad); !errors.Is(err, impl.ErrSnapshotInvalid) {
			t.Fatalf("version %d: expected ErrSnapshotInvalid, got %v", version, err)
		}
		if got := mustSnapshot(t, p); !bytes.Equal(got, good) {
			t.Fatalf("version %d changed live state", version)
		}
	}
	if err := p.Restore(good); err != nil {
		t.Fatalf("the accepted version must still restore: %v", err)
	}
}

func TestRestoreRejectsReservedMismatchAndDuplicateTenant(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	mustTenant(t, p, "beta", 10)
	mustAcquire(t, p, "alpha", 0, 2, 10, 0)
	mustAcquire(t, p, "alpha", 0, 3, 10, 0)
	mustAcquire(t, p, "beta", 0, 4, 10, 0)
	good := mustSnapshot(t, p)
	parsed := parseSnapshot(t, good)
	if len(parsed.Tenants) != 2 || parsed.Tenants[0].Reserved != 5 || parsed.Tenants[1].Reserved != 4 {
		t.Fatalf("unexpected snapshot tenants: %+v", parsed.Tenants)
	}
	if len(parsed.Tokens) != 3 {
		t.Fatalf("unexpected snapshot tokens: %+v", parsed.Tokens)
	}
	cases := []struct {
		name   string
		mutate func(*rawDoc)
	}{
		{"alpha reserved above its own token sum", func(doc *rawDoc) { doc.Tenants[0].Reserved = 6 }},
		{"beta reserved below its own token sum", func(doc *rawDoc) { doc.Tenants[1].Reserved = 3 }},
		{"cross-tenant shuffle keeps the global sum", func(doc *rawDoc) {
			doc.Tenants[0].Reserved = 6
			doc.Tenants[1].Reserved = 3
		}},
		{"reserved below zero", func(doc *rawDoc) { doc.Tenants[0].Reserved = -1 }},
		{"reserved above quota", func(doc *rawDoc) { doc.Tenants[1].Reserved = 11 }},
		{"duplicate tenant", func(doc *rawDoc) { doc.Tenants = append(doc.Tenants, doc.Tenants[0]) }},
	}
	for _, tc := range cases {
		bad := mutateSnapshot(t, good, tc.mutate)
		if err := p.Restore(bad); !errors.Is(err, impl.ErrSnapshotInvalid) {
			t.Fatalf("%s: expected ErrSnapshotInvalid, got %v", tc.name, err)
		}
		if got := mustSnapshot(t, p); !bytes.Equal(got, good) {
			t.Fatalf("%s changed live state", tc.name)
		}
	}
	if err := p.Restore(good); err != nil {
		t.Fatalf("good snapshot must restore: %v", err)
	}
	alpha := mustTenantState(t, p, "alpha")
	beta := mustTenantState(t, p, "beta")
	if alpha.Reserved != 5 || alpha.ActiveTokens != 2 || beta.Reserved != 4 || beta.ActiveTokens != 1 {
		t.Fatalf("per-tenant accounting after restore: alpha=%+v beta=%+v", alpha, beta)
	}
	if stats := p.Stats(); stats.Reserved != 9 || stats.ActiveTokens != 3 {
		t.Fatalf("global accounting after restore: %+v", stats)
	}
}

func TestRestoreRejectsTokenBindingViolations(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	mustTenant(t, p, "beta", 10)
	mustFence(t, p, "alpha", 2)
	mustAcquire(t, p, "alpha", 2, 2, 10, 0)
	mustAcquire(t, p, "beta", 0, 3, 10, 0)
	good := mustSnapshot(t, p)
	parsed := parseSnapshot(t, good)
	if len(parsed.Tenants) != 2 || parsed.Tenants[0].Generation != 2 || parsed.Tenants[1].Generation != 0 {
		t.Fatalf("unexpected tenant generations: %+v", parsed.Tenants)
	}
	cases := []struct {
		name   string
		mutate func(*rawDoc)
	}{
		{"token of an unknown tenant", func(doc *rawDoc) { doc.Tokens[0].Tenant = "ghost" }},
		{"token generation above its tenant", func(doc *rawDoc) { doc.Tokens[0].Generation = 3 }},
		{"cross-tenant generation swap", func(doc *rawDoc) { doc.Tokens[1].Generation = 2 }},
		{"ttl window wider than max", func(doc *rawDoc) {
			doc.Tokens[0].Deadline = doc.Tokens[0].IssuedAt + (1 << 20) + 1
		}},
		{"duplicate token id", func(doc *rawDoc) { doc.Tokens = append(doc.Tokens, doc.Tokens[0]) }},
		{"token id at next id", func(doc *rawDoc) { doc.Tokens[0].ID = doc.NextID }},
		{"zero cost token", func(doc *rawDoc) { doc.Tokens[0].Cost = 0 }},
	}
	for _, tc := range cases {
		bad := mutateSnapshot(t, good, tc.mutate)
		if err := p.Restore(bad); !errors.Is(err, impl.ErrSnapshotInvalid) {
			t.Fatalf("%s: expected ErrSnapshotInvalid, got %v", tc.name, err)
		}
		if got := mustSnapshot(t, p); !bytes.Equal(got, good) {
			t.Fatalf("%s changed live state", tc.name)
		}
	}
	if err := p.Restore(good); err != nil {
		t.Fatalf("good snapshot must restore: %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 2 || st.Generation != 2 || st.ActiveTokens != 1 {
		t.Fatalf("restored alpha: %+v", st)
	}
	if st := mustTenantState(t, p, "beta"); st.Reserved != 3 || st.Generation != 0 || st.ActiveTokens != 1 {
		t.Fatalf("restored beta: %+v", st)
	}
}

func TestRestoreRejectsSnapshotExceedingConfigLimits(t *testing.T) {
	src := newTestPool(t, testConfig())
	mustTenant(t, src, "a", 10)
	mustTenant(t, src, "b", 10)
	mustTenant(t, src, "c", 10)
	mustAcquire(t, src, "a", 0, 1, 5, 0)
	mustAcquire(t, src, "b", 0, 1, 5, 0)
	mustAcquire(t, src, "c", 0, 1, 5, 0)
	data := mustSnapshot(t, src)

	tenantCfg := testConfig()
	tenantCfg.MaxTenants = 2
	byTenants := newTestPool(t, tenantCfg)
	if err := byTenants.Restore(data); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("too many tenants: got %v", err)
	}

	tokenCfg := testConfig()
	tokenCfg.MaxTokens = 2
	byTokens := newTestPool(t, tokenCfg)
	if err := byTokens.Restore(data); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("too many tokens: got %v", err)
	}

	byteCfg := testConfig()
	byteCfg.MaxSnapshotBytes = len(data) - 1
	byBytes := newTestPool(t, byteCfg)
	if err := byBytes.Restore(data); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("oversized snapshot: got %v", err)
	}

	for i, p := range []*impl.TokenPool{byTenants, byTokens, byBytes} {
		if s := p.Stats(); s.Tenants != 0 || s.ActiveTokens != 0 || s.Reserved != 0 {
			t.Fatalf("receiver %d changed state: %+v", i, s)
		}
		if _, err := p.TenantState("a"); !errors.Is(err, impl.ErrTenantUnknown) {
			t.Fatalf("receiver %d must stay empty: %v", i, err)
		}
	}

	exactCfg := testConfig()
	exactCfg.MaxTenants = 3
	exactCfg.MaxTokens = 3
	exactCfg.MaxSnapshotBytes = len(data)
	exact := newTestPool(t, exactCfg)
	if err := exact.Restore(data); err != nil {
		t.Fatalf("a snapshot exactly at every limit must restore: %v", err)
	}
	if stats := exact.Stats(); stats.Tenants != 3 || stats.ActiveTokens != 3 || stats.Reserved != 3 {
		t.Fatalf("exact-limit receiver: %+v", stats)
	}
	if st := mustTenantState(t, exact, "a"); st.Reserved != 1 || st.ActiveTokens != 1 {
		t.Fatalf("exact-limit tenant: %+v", st)
	}
}

func TestRestoreRejectsStaleSnapshotAndIDHighWater(t *testing.T) {
	fenced := newTestPool(t, testConfig())
	mustTenant(t, fenced, "alpha", 10)
	mustAcquire(t, fenced, "alpha", 0, 4, 10, 0)
	staleSnap := mustSnapshot(t, fenced)
	mustFence(t, fenced, "alpha", 2)
	before := mustSnapshot(t, fenced)
	if err := fenced.Restore(staleSnap); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("snapshot from before the fence: expected ErrGenerationStale, got %v", err)
	}
	if got := mustSnapshot(t, fenced); !bytes.Equal(got, before) {
		t.Fatal("rejected stale generation restore changed live state")
	}
	if st := mustTenantState(t, fenced, "alpha"); st.Generation != 2 || st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("fence state: %+v", st)
	}

	reused := newTestPool(t, testConfig())
	mustTenant(t, reused, "alpha", 10)
	mustAcquire(t, reused, "alpha", 0, 1, 10, 0)
	mustAcquire(t, reused, "alpha", 0, 1, 10, 0)
	mustAcquire(t, reused, "alpha", 0, 1, 10, 0)
	early := mustSnapshot(t, reused)
	mustAcquire(t, reused, "alpha", 0, 1, 10, 0)
	mustAcquire(t, reused, "alpha", 0, 1, 10, 0)
	live := mustSnapshot(t, reused)
	if err := reused.Restore(early); !errors.Is(err, impl.ErrIDHighWater) {
		t.Fatalf("snapshot that recycles ids: expected ErrIDHighWater, got %v", err)
	}
	if got := mustSnapshot(t, reused); !bytes.Equal(got, live) {
		t.Fatal("rejected id high-water restore changed live state")
	}
	if st := mustTenantState(t, reused, "alpha"); st.ActiveTokens != 5 || st.Reserved != 5 {
		t.Fatalf("reuse pool state: %+v", st)
	}
}

func TestRestorePartialSnapshotKeepsGenerationFloor(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 10)
	oldID := mustAcquire(t, p, "alpha", 0, 2, 10, 0)
	oldSnap := mustSnapshot(t, p)
	mustFence(t, p, "alpha", 5)
	alphaID := mustAcquire(t, p, "alpha", 5, 3, 10, 0)
	mustTenant(t, p, "beta", 10)
	betaID := mustAcquire(t, p, "beta", 0, 4, 10, 0)
	full := mustSnapshot(t, p)
	if tok := mustTokenState(t, p, oldID); tok.Active || tok.Closed != "superseded" {
		t.Fatalf("pre-fence token before the partial restore: %+v", tok)
	}

	partial := mutateSnapshot(t, full, func(doc *rawDoc) {
		var tenants []rawTenant
		for _, tn := range doc.Tenants {
			if tn.Name == "beta" {
				tenants = append(tenants, tn)
			}
		}
		doc.Tenants = tenants
		var tokens []rawToken
		for _, tk := range doc.Tokens {
			if tk.Tenant == "beta" {
				tokens = append(tokens, tk)
			}
		}
		doc.Tokens = tokens
	})
	if err := p.Restore(partial); err != nil {
		t.Fatalf("a partial snapshot must restore: %v", err)
	}
	if _, err := p.TenantState("alpha"); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("dropped tenant still present: %v", err)
	}
	if _, err := p.TokenState(alphaID); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("dropped token still present: %v", err)
	}
	if err := p.ReleaseToken(alphaID); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("release of a dropped token: %v", err)
	}
	if st := mustTenantState(t, p, "beta"); st.Quota != 10 || st.Reserved != 4 || st.Generation != 0 || st.ActiveTokens != 1 {
		t.Fatalf("surviving tenant: %+v", st)
	}
	if tok := mustTokenState(t, p, betaID); !tok.Active || tok.Cost != 4 || tok.Generation != 0 {
		t.Fatalf("surviving token: %+v", tok)
	}
	if err := p.RegisterTenant("alpha", 10); err != nil {
		t.Fatalf("re-registering the dropped tenant: %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Generation != 5 || st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("re-registered tenant must inherit generation 5: %+v", st)
	}
	if _, err := p.AcquireToken("alpha", 0, 1, 5, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation acquire after re-registration: %v", err)
	}
	if _, err := p.AcquireToken("alpha", 4, 1, 5, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("pre-floor generation acquire: %v", err)
	}
	mustAcquire(t, p, "alpha", 5, 2, 5, 0)
	if err := p.Restore(oldSnap); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("pre-fence snapshot after re-registration: %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Generation != 5 || st.Reserved != 2 || st.ActiveTokens != 1 {
		t.Fatalf("rejected restore changed alpha: %+v", st)
	}
	if st := mustTenantState(t, p, "beta"); st.Reserved != 4 || st.ActiveTokens != 1 {
		t.Fatalf("rejected restore changed beta: %+v", st)
	}
	stats := p.Stats()
	if stats.Tenants != 2 || stats.ActiveTokens != 2 || stats.Reserved != 6 || stats.Acquired != 4 {
		t.Fatalf("stats after partial restore cycle: %+v", stats)
	}
	if stats.Released != 0 || stats.GenerationHops != 1 {
		t.Fatalf("unexpected counters: %+v", stats)
	}
	staleAlpha := mutateSnapshot(t, oldSnap, func(doc *rawDoc) {
		doc.NextID = 99
		doc.Tokens = nil
		doc.Tenants[0].Reserved = 0
	})
	if err := p.Restore(staleAlpha); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale generation with a high next id: %v", err)
	}
	if st := mustTenantState(t, p, "alpha"); st.Generation != 5 || st.Reserved != 2 {
		t.Fatalf("stale generation restore changed alpha: %+v", st)
	}
}

func TestSnapshotSizeLimitFailureIsAtomic(t *testing.T) {
	probe := newTestPool(t, testConfig())
	mustTenant(t, probe, "alpha", 10)
	emptySnap := mustSnapshot(t, probe)
	mustAcquire(t, probe, "alpha", 0, 1, 5, 0)
	fullSnap := mustSnapshot(t, probe)
	limit := len(emptySnap) + (len(fullSnap)-len(emptySnap))/2
	if limit <= len(emptySnap) || limit >= len(fullSnap) {
		t.Fatalf("cannot derive a limit between %d and %d bytes", len(emptySnap), len(fullSnap))
	}

	cfg := testConfig()
	cfg.MaxSnapshotBytes = limit
	p := newTestPool(t, cfg)
	mustTenant(t, p, "alpha", 10)
	base := mustSnapshot(t, p)
	if !bytes.Equal(base, emptySnap) {
		t.Fatalf("base snapshot drifted with the byte limit:\nwant %s\ngot  %s", emptySnap, base)
	}
	id := mustAcquire(t, p, "alpha", 0, 1, 5, 0)
	before := p.Stats()
	if _, err := p.Snapshot(); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("snapshot above the byte limit: expected ErrSnapshotInvalid, got %v", err)
	}
	if after := p.Stats(); after != before {
		t.Fatalf("a failed snapshot must not move counters: %+v -> %+v", before, after)
	}
	if st := mustTenantState(t, p, "alpha"); st.Reserved != 1 || st.ActiveTokens != 1 {
		t.Fatalf("failed snapshot changed tenant state: %+v", st)
	}
	second := mustAcquire(t, p, "alpha", 0, 1, 5, 0)
	if second != id+1 {
		t.Fatalf("failed snapshot consumed a token id: got %d after %d", second, id)
	}
	mustRelease(t, p, id)
	mustRelease(t, p, second)
	settled := mustSnapshot(t, p)
	doc := parseSnapshot(t, settled)
	if doc.NextID != second+1 || len(doc.Tokens) != 0 || len(doc.Tenants) != 1 || doc.Tenants[0].Reserved != 0 {
		t.Fatalf("settled snapshot: %+v", doc)
	}
	if again := mustSnapshot(t, p); !bytes.Equal(again, settled) {
		t.Fatalf("settled snapshot is not deterministic:\nwant %s\ngot  %s", settled, again)
	}
}

func TestBoundaryMaxGenerationAndDeadlineEdges(t *testing.T) {
	cfg := testConfig()
	cfg.MaxCost = 100
	cfg.MaxTTL = 100
	p := newTestPool(t, cfg)
	mustTenant(t, p, "alpha", 200)
	max := ^uint64(0)
	mustFence(t, p, "alpha", max)
	id := mustAcquire(t, p, "alpha", max, 100, 100, 0)
	if _, err := p.AcquireToken("alpha", max, 101, 100, 0); !errors.Is(err, impl.ErrCostInvalid) {
		t.Fatalf("cost above MaxCost: got %v", err)
	}
	if _, err := p.AcquireToken("alpha", max, 1, 101, 0); !errors.Is(err, impl.ErrTTLInvalid) {
		t.Fatalf("ttl above MaxTTL: got %v", err)
	}
	if err := p.RenewToken(id, max, 100, max); !errors.Is(err, impl.ErrTTLInvalid) {
		t.Fatalf("renewal at the maximum clock: got %v", err)
	}
	if tok := mustTokenState(t, p, id); tok.Deadline != 100 {
		t.Fatalf("rejected renewal changed deadline to %d", tok.Deadline)
	}
	if n := p.ReclaimExpired(99); n != 0 {
		t.Fatalf("ReclaimExpired(99)=%d, want 0", n)
	}
	if n := p.ReclaimExpired(100); n != 1 {
		t.Fatalf("ReclaimExpired(100)=%d, want 1", n)
	}
	if st := mustTenantState(t, p, "alpha"); st.Generation != max || st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("tenant state at the maximum generation: %+v", st)
	}
	mustAcquire(t, p, "alpha", max, 100, 1, 0)
	if got := p.Stats().Rejected; got != 3 {
		t.Fatalf("rejected=%d, want 3", got)
	}
}

func TestExpiryFenceRestoreInterleaving(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "arc", 10)
	expired := mustAcquire(t, p, "arc", 0, 4, 5, 10)
	beforeExpiry := mustSnapshot(t, p)
	if n := p.ReclaimExpired(15); n != 1 {
		t.Fatalf("ReclaimExpired(15)=%d, want 1", n)
	}
	if st := mustTenantState(t, p, "arc"); st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("expiry leaked quota: %+v", st)
	}
	mustFence(t, p, "arc", 1)
	if err := p.Restore(beforeExpiry); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("pre-expiry snapshot must not return: %v", err)
	}
	if st := mustTenantState(t, p, "arc"); st.Generation != 1 || st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("rejected restore changed state: %+v", st)
	}
	if tok := mustTokenState(t, p, expired); tok.Active || tok.Closed != "expired" || tok.Deadline != 15 {
		t.Fatalf("expired token state: %+v", tok)
	}
	if err := p.ReleaseToken(expired); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("release of an expired token: %v", err)
	}
	if err := p.RenewToken(expired, 0, 5, 16); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("old generation renew of an expired token: %v", err)
	}
	if err := p.RenewToken(expired, 1, 5, 16); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("new generation renew of an expired token: %v", err)
	}
	if _, err := p.AcquireToken("arc", 0, 1, 5, 16); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation acquire after fence: %v", err)
	}
	live := mustAcquire(t, p, "arc", 1, 10, 5, 16)
	if _, err := p.AcquireToken("arc", 1, 1, 5, 16); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("quota must be exactly 10: %v", err)
	}
	if st := mustTenantState(t, p, "arc"); st.Reserved != 10 || st.ActiveTokens != 1 {
		t.Fatalf("quota accounting after re-acquire: %+v", st)
	}
	afterFence := mustSnapshot(t, p)
	other := newTestPool(t, testConfig())
	if err := other.Restore(afterFence); err != nil {
		t.Fatalf("fenced snapshot into a fresh pool: %v", err)
	}
	if _, err := other.TokenState(expired); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("expired token leaked into the restored pool: %v", err)
	}
	if err := other.Restore(beforeExpiry); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("older snapshot after a newer restore: %v", err)
	}
	if st := mustTenantState(t, other, "arc"); st.Generation != 1 || st.Reserved != 10 || st.ActiveTokens != 1 {
		t.Fatalf("receiver state after rejected rollback: %+v", st)
	}
	if tok := mustTokenState(t, other, live); !tok.Active {
		t.Fatalf("restored live token: %+v", tok)
	}
	if got := p.Stats().Rejected; got != 5 {
		t.Fatalf("rejected=%d, want 5", got)
	}
	if stats := p.Stats(); stats.Reclaimed != 1 || stats.GenerationHops != 1 {
		t.Fatalf("counters: %+v", stats)
	}
}

func TestConcurrentAcquire64ExactQuota(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 64)
	var ok, bad int64
	var wg sync.WaitGroup
	ids := make([]uint64, 64)
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			id, err := p.AcquireToken("alpha", 0, 1, 100, 1)
			if err != nil {
				atomic.AddInt64(&bad, 1)
				return
			}
			atomic.AddInt64(&ok, 1)
			ids[slot] = id
		}(i)
	}
	wg.Wait()
	if ok != 64 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 64/0", ok, bad)
	}
	seen := make(map[uint64]struct{}, 64)
	for _, id := range ids {
		if id == 0 {
			t.Fatal("successful acquire returned id 0")
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate token id %d", id)
		}
		seen[id] = struct{}{}
	}
	st := mustTenantState(t, p, "alpha")
	if st.Reserved != 64 || st.ActiveTokens != 64 {
		t.Fatalf("tenant state: %+v", st)
	}
	if got := p.Stats(); got.Acquired != 64 || got.ActiveTokens != 64 || got.Reserved != 64 || got.Rejected != 0 {
		t.Fatalf("stats: %+v", got)
	}
}

func TestConcurrentAcquire128QuotaExhaustion(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 50)
	var ok, exhausted, other int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.AcquireToken("alpha", 0, 1, 100, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else if errors.Is(err, impl.ErrQuotaExhausted) {
				atomic.AddInt64(&exhausted, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 50 || exhausted != 78 || other != 0 {
		t.Fatalf("ok=%d exhausted=%d other=%d, want 50/78/0", ok, exhausted, other)
	}
	st := mustTenantState(t, p, "alpha")
	if st.Reserved != 50 || st.ActiveTokens != 50 {
		t.Fatalf("tenant state: %+v", st)
	}
	stats := p.Stats()
	if stats.Acquired != 50 || stats.Rejected != 78 || stats.Reserved != 50 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestConcurrentTwoTenantIsolation(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "alpha", 32)
	mustTenant(t, p, "beta", 32)
	var okAlpha, badAlpha, okBeta, badBeta, other int64
	var wg sync.WaitGroup
	for _, tenant := range []string{"alpha", "beta"} {
		for i := 0; i < 64; i++ {
			tenant := tenant
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := p.AcquireToken(tenant, 0, 1, 100, 1)
				switch {
				case err == nil && tenant == "alpha":
					atomic.AddInt64(&okAlpha, 1)
				case err == nil:
					atomic.AddInt64(&okBeta, 1)
				case errors.Is(err, impl.ErrQuotaExhausted) && tenant == "alpha":
					atomic.AddInt64(&badAlpha, 1)
				case errors.Is(err, impl.ErrQuotaExhausted):
					atomic.AddInt64(&badBeta, 1)
				default:
					atomic.AddInt64(&other, 1)
				}
			}()
		}
	}
	wg.Wait()
	if okAlpha != 32 || badAlpha != 32 || okBeta != 32 || badBeta != 32 || other != 0 {
		t.Fatalf("alpha=%d/%d beta=%d/%d other=%d", okAlpha, badAlpha, okBeta, badBeta, other)
	}
	alpha := mustTenantState(t, p, "alpha")
	beta := mustTenantState(t, p, "beta")
	if alpha.Reserved != 32 || alpha.ActiveTokens != 32 || beta.Reserved != 32 || beta.ActiveTokens != 32 {
		t.Fatalf("tenant gauges: alpha=%+v beta=%+v", alpha, beta)
	}
	if stats := p.Stats(); stats.Tenants != 2 || stats.ActiveTokens != 64 || stats.Reserved != 64 {
		t.Fatalf("stats: %+v", stats)
	}
}

func TestConcurrent128MixedGenerationQuotaCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTokens = 48
	p := newTestPool(t, cfg)
	mustTenant(t, p, "one", 32)
	mustFence(t, p, "one", 3)

	var ok, stale, quota, other int64
	var mu sync.Mutex
	ids := make([]uint64, 0, 32)
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		generation := uint64(3)
		if i%2 == 0 {
			generation = 2
		}
		wg.Add(1)
		go func(generation uint64) {
			defer wg.Done()
			id, err := p.AcquireToken("one", generation, 1, 100, 1)
			switch {
			case err == nil:
				atomic.AddInt64(&ok, 1)
				mu.Lock()
				ids = append(ids, id)
				mu.Unlock()
			case errors.Is(err, impl.ErrGenerationStale):
				atomic.AddInt64(&stale, 1)
			case errors.Is(err, impl.ErrQuotaExhausted):
				atomic.AddInt64(&quota, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}(generation)
	}
	wg.Wait()
	if ok != 32 || stale != 64 || quota != 32 || other != 0 {
		t.Fatalf("ok=%d stale=%d quota=%d other=%d, want 32/64/32/0", ok, stale, quota, other)
	}
	stats := p.Stats()
	if stats.ActiveTokens != 32 || stats.Reserved != 32 || stats.Acquired != 32 || stats.Rejected != 96 {
		t.Fatalf("phase one stats: %+v", stats)
	}
	if st := mustTenantState(t, p, "one"); st.Reserved != 32 || st.ActiveTokens != 32 || st.Generation != 3 {
		t.Fatalf("phase one tenant: %+v", st)
	}
	mu.Lock()
	won := append([]uint64(nil), ids...)
	mu.Unlock()
	if len(won) != 32 {
		t.Fatalf("collected %d ids, want 32", len(won))
	}
	seen := make(map[uint64]struct{}, 32)
	for _, id := range won {
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate token id %d", id)
		}
		seen[id] = struct{}{}
	}
	for _, id := range won[:20] {
		mustRelease(t, p, id)
	}
	if st := mustTenantState(t, p, "one"); st.Reserved != 12 || st.ActiveTokens != 12 {
		t.Fatalf("after releasing 20 tokens: %+v", st)
	}

	mustTenant(t, p, "two", 100)
	var okTwo, capacityErr, otherTwo int64
	var wgTwo sync.WaitGroup
	for i := 0; i < 64; i++ {
		wgTwo.Add(1)
		go func() {
			defer wgTwo.Done()
			if _, err := p.AcquireToken("two", 0, 1, 100, 1); err == nil {
				atomic.AddInt64(&okTwo, 1)
			} else if errors.Is(err, impl.ErrPoolCapacity) {
				atomic.AddInt64(&capacityErr, 1)
			} else {
				atomic.AddInt64(&otherTwo, 1)
			}
		}()
	}
	wgTwo.Wait()
	if okTwo != 36 || capacityErr != 28 || otherTwo != 0 {
		t.Fatalf("okTwo=%d capacityErr=%d other=%d, want 36/28/0", okTwo, capacityErr, otherTwo)
	}
	final := p.Stats()
	if final.Tenants != 2 || final.ActiveTokens != 48 || final.Reserved != 48 {
		t.Fatalf("capacity gauges: %+v", final)
	}
	if final.Acquired != 68 || final.Released != 20 || final.Rejected != 124 {
		t.Fatalf("final counters: %+v", final)
	}
	stOne := mustTenantState(t, p, "one")
	stTwo := mustTenantState(t, p, "two")
	if stOne.Reserved != 12 || stOne.ActiveTokens != 12 || stTwo.Reserved != 36 || stTwo.ActiveTokens != 36 {
		t.Fatalf("final tenant gauges: one=%+v two=%+v", stOne, stTwo)
	}
	if _, err := p.AcquireToken("two", 0, 1, 100, 1); !errors.Is(err, impl.ErrPoolCapacity) {
		t.Fatalf("capacity must bind before quota: %v", err)
	}
}

func TestTradeoffTrapDualGoalFenceUnderContention(t *testing.T) {
	p := newTestPool(t, testConfig())
	mustTenant(t, p, "hot", 64)
	mustFence(t, p, "hot", 4)

	captured := make(chan uint64, 1)
	released := make(chan struct{})
	probeDone := make(chan error, 1)
	var probeRejected int64
	go func() {
		st, err := p.TenantState("hot")
		if err != nil {
			probeDone <- err
			return
		}
		captured <- st.Generation
		<-released
		if _, err := p.AcquireToken("hot", st.Generation, 1, 100, 1); err == nil {
			probeDone <- errors.New("an acquire riding on a fenced generation succeeded")
			return
		} else if errors.Is(err, impl.ErrGenerationStale) {
			atomic.AddInt64(&probeRejected, 1)
			probeDone <- nil
			return
		} else {
			probeDone <- err
			return
		}
	}()
	if gen := <-captured; gen != 4 {
		t.Fatalf("probe captured generation %d, want 4", gen)
	}
	mustFence(t, p, "hot", 5)
	close(released)
	if err := <-probeDone; err != nil {
		t.Fatalf("stale generation probe: %v", err)
	}
	if atomic.LoadInt64(&probeRejected) != 1 {
		t.Fatal("stale generation probe was not classified as rejected")
	}

	var successes, quotaErr, staleErr, otherErr, releaseRejected int64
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
			st, err := p.TenantState("hot")
			if err != nil {
				violation.Store(err)
				return
			}
			if st.Reserved < 0 || st.Reserved > st.Quota || st.ActiveTokens < 0 {
				violation.Store(fmt.Errorf("sampler saw reserved=%d quota=%d active=%d", st.Reserved, st.Quota, st.ActiveTokens))
				return
			}
			runtime.Gosched()
		}
	}()

	var wg sync.WaitGroup
	for w := 0; w < 64; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 6; i++ {
				st, err := p.TenantState("hot")
				if err != nil {
					atomic.AddInt64(&otherErr, 1)
					return
				}
				id, err := p.AcquireToken("hot", st.Generation, 1, 100, 1)
				switch {
				case err == nil:
					atomic.AddInt64(&successes, 1)
					if rerr := p.ReleaseToken(id); rerr != nil {
						if !errors.Is(rerr, impl.ErrTokenReleased) {
							atomic.AddInt64(&otherErr, 1)
							return
						}
						atomic.AddInt64(&releaseRejected, 1)
					}
				case errors.Is(err, impl.ErrQuotaExhausted):
					atomic.AddInt64(&quotaErr, 1)
				case errors.Is(err, impl.ErrGenerationStale):
					atomic.AddInt64(&staleErr, 1)
				default:
					atomic.AddInt64(&otherErr, 1)
					return
				}
			}
		}()
	}
	mustFence(t, p, "hot", 6)
	mustFence(t, p, "hot", 7)

	// Same-round recovery branch: a snapshot whose reserved does not match its
	// tokens must be rejected without leaking or double counting quota.
	for i := 0; i < 10; i++ {
		live := mustSnapshot(t, p)
		poisoned := mutateSnapshot(t, live, func(doc *rawDoc) {
			doc.Tenants[0].Reserved++
		})
		if err := p.Restore(poisoned); !errors.Is(err, impl.ErrSnapshotInvalid) {
			t.Fatalf("poisoned snapshot must be rejected: %v", err)
		}
		if st := mustTenantState(t, p, "hot"); st.Reserved < 0 || st.Reserved > st.Quota {
			t.Fatalf("failed restore leaked quota: %+v", st)
		}
	}
	wg.Wait()
	close(stop)
	<-samplerDone

	if v := violation.Load(); v != nil {
		t.Fatalf("quota invariant violated under contention: %v", v)
	}
	if got := atomic.LoadInt64(&otherErr); got != 0 {
		t.Fatalf("unexpected errors under contention: %d", got)
	}
	won := atomic.LoadInt64(&successes)
	if won < 128 {
		t.Fatalf("throughput floor missed: %d successes out of 384 attempts", won)
	}
	stats := p.Stats()
	if stats.Acquired != uint64(won) {
		t.Fatalf("acquired=%d but %d acquires succeeded", stats.Acquired, won)
	}
	rejected := atomic.LoadInt64(&quotaErr) + atomic.LoadInt64(&staleErr) + atomic.LoadInt64(&otherErr) +
		atomic.LoadInt64(&releaseRejected) + atomic.LoadInt64(&probeRejected)
	if stats.Rejected != uint64(rejected) {
		t.Fatalf("rejected=%d, want %d", stats.Rejected, rejected)
	}
	st := mustTenantState(t, p, "hot")
	if st.Generation != 7 {
		t.Fatalf("generation=%d, want 7", st.Generation)
	}
	if st.Reserved != 0 || st.ActiveTokens != 0 || stats.Reserved != 0 || stats.ActiveTokens != 0 {
		t.Fatalf("tokens escaped accounting: tenant=%+v stats=%+v", st, stats)
	}
	if stats.Released+uint64(atomic.LoadInt64(&releaseRejected)) != uint64(won) {
		t.Fatalf("released=%d fenced=%d successes=%d", stats.Released, releaseRejected, won)
	}
	if _, err := p.AcquireToken("hot", 4, 1, 100, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("post-storm stale probe: %v", err)
	}
	if _, err := p.AcquireToken("hot", 6, 1, 100, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("post-storm intermediate generation: %v", err)
	}
	id := mustAcquire(t, p, "hot", 7, 1, 100, 1)
	mustRelease(t, p, id)
	if got := p.Stats().Rejected; got != uint64(rejected)+2 {
		t.Fatalf("rejected=%d after probes, want %d", got, uint64(rejected)+2)
	}

	held := make([]uint64, 0, 64)
	for i := 0; i < 64; i++ {
		held = append(held, mustAcquire(t, p, "hot", 7, 1, 100, 1))
	}
	if _, err := p.AcquireToken("hot", 7, 1, 100, 1); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("failed restores leaked or double counted quota: %v", err)
	}
	if got := p.Stats().Rejected; got != uint64(rejected)+3 {
		t.Fatalf("rejected=%d after the quota oracle, want %d", got, uint64(rejected)+3)
	}
	for _, id := range held {
		mustRelease(t, p, id)
	}
	if st := mustTenantState(t, p, "hot"); st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("quota not fully recycled: %+v", st)
	}
}

func TestSnapshotDuringConcurrentMutationConsistent(t *testing.T) {
	cfg := testConfig()
	p := newTestPool(t, cfg)
	mustTenant(t, p, "flow", 256)
	var acquired, released int64
	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				id, err := p.AcquireToken("flow", 0, 1, 100, uint64(i))
				if err != nil {
					errCh <- err
					return
				}
				atomic.AddInt64(&acquired, 1)
				if err := p.ReleaseToken(id); err != nil {
					errCh <- err
					return
				}
				atomic.AddInt64(&released, 1)
			}
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	for i := 0; i < 20; i++ {
		data, err := p.Snapshot()
		if err != nil {
			t.Fatalf("Snapshot under mutation: %v", err)
		}
		other := newTestPool(t, cfg)
		if err := other.Restore(data); err != nil {
			t.Fatalf("Restore of a live snapshot: %v", err)
		}
		st := mustTenantState(t, other, "flow")
		if st.Reserved != int64(st.ActiveTokens) || st.Reserved < 0 || st.Reserved > st.Quota {
			t.Fatalf("restored snapshot is inconsistent: %+v", st)
		}
	}
	<-done
	close(errCh)
	for err := range errCh {
		t.Fatalf("mutation failed: %v", err)
	}
	stats := p.Stats()
	if stats.Acquired != uint64(atomic.LoadInt64(&acquired)) || stats.Acquired != 320 {
		t.Fatalf("acquired=%d, want 320", stats.Acquired)
	}
	if stats.Released != uint64(atomic.LoadInt64(&released)) || stats.Released != 320 {
		t.Fatalf("released=%d, want 320", stats.Released)
	}
	if stats.Reclaimed != 0 || stats.Rejected != 0 {
		t.Fatalf("unexpected counters: %+v", stats)
	}
	if st := mustTenantState(t, p, "flow"); st.Reserved != 0 || st.ActiveTokens != 0 {
		t.Fatalf("final tenant state: %+v", st)
	}
	if got := mustSnapshot(t, p); len(got) == 0 {
		t.Fatal("final snapshot is empty")
	}
}
