package task

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-20"
)

func testConfig() impl.Config {
	return impl.Config{MaxPools: 8, MaxTickets: 4096, MaxWeight: 1 << 20, MaxTTL: 1 << 20}
}

func newBroker(t *testing.T, cfg impl.Config) *impl.MatchBroker {
	t.Helper()
	b, err := impl.NewMatchBroker(cfg)
	if err != nil {
		t.Fatalf("NewMatchBroker failed: %v", err)
	}
	if b == nil {
		t.Fatal("NewMatchBroker returned nil")
	}
	return b
}

func mustPool(t *testing.T, b *impl.MatchBroker, name string, capacity int64) {
	t.Helper()
	if err := b.OpenPool(name, capacity); err != nil {
		t.Fatalf("OpenPool(%q, %d) failed: %v", name, capacity, err)
	}
}

func mustIssue(t *testing.T, b *impl.MatchBroker, pool string, generation uint64, weight int64, ttl, now uint64) uint64 {
	t.Helper()
	id, err := b.Issue(pool, generation, weight, ttl, now)
	if err != nil {
		t.Fatalf("Issue(%q, %d, %d, %d, %d) failed: %v", pool, generation, weight, ttl, now, err)
	}
	return id
}

func decodeSnapshot(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	return raw
}

func TestNewBrokerValidatesConfig(t *testing.T) {
	bad := []impl.Config{
		{},
		{MaxPools: -1, MaxTickets: 1, MaxWeight: 1, MaxTTL: 1},
		{MaxPools: 1, MaxTickets: 0, MaxWeight: 1, MaxTTL: 1},
		{MaxPools: 1, MaxTickets: 1, MaxWeight: 0, MaxTTL: 1},
		{MaxPools: 1, MaxTickets: 1, MaxWeight: 1, MaxTTL: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewMatchBroker(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("case %d: expected ErrBadConfig, got %v", i, err)
		}
	}
	b := newBroker(t, testConfig())
	if err := b.OpenPool("alpha", 4); err != nil {
		t.Fatalf("valid broker rejected OpenPool: %v", err)
	}
}

func TestOpenPoolRejectsBlankDuplicateAndBadCapacity(t *testing.T) {
	b := newBroker(t, testConfig())
	if err := b.OpenPool("", 4); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("blank name: got %v", err)
	}
	if err := b.OpenPool("zero", 0); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("zero capacity: got %v", err)
	}
	if err := b.OpenPool("neg", -3); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("negative capacity: got %v", err)
	}
	mustPool(t, b, "q", 8)
	if err := b.OpenPool("q", 9); !errors.Is(err, impl.ErrPoolExists) {
		t.Fatalf("duplicate pool: got %v", err)
	}
	view, err := b.PoolView("q")
	if err != nil || view.Name != "q" || view.Capacity != 8 || view.Used != 0 || view.Generation != 0 || view.Active != 0 {
		t.Fatalf("unexpected pool view: %+v err=%v", view, err)
	}
}

func TestOpenPoolTableLimitReached(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPools = 2
	b := newBroker(t, cfg)
	mustPool(t, b, "a", 4)
	mustPool(t, b, "b", 4)
	if err := b.OpenPool("c", 4); !errors.Is(err, impl.ErrPoolTableFull) {
		t.Fatalf("expected ErrPoolTableFull, got %v", err)
	}
	if s := b.Stats(); s.Pools != 2 {
		t.Fatalf("pools=%d, want 2", s.Pools)
	}
	mustIssue(t, b, "a", 0, 1, 5, 0)
}

func TestIssueRejectsUnknownPool(t *testing.T) {
	b := newBroker(t, testConfig())
	if _, err := b.Issue("ghost", 0, 1, 1, 0); !errors.Is(err, impl.ErrPoolMissing) {
		t.Fatalf("expected ErrPoolMissing, got %v", err)
	}
	if s := b.Stats(); s.Rejected != 1 || s.Pools != 0 {
		t.Fatalf("stats after unknown pool: %+v", s)
	}
}

func TestIssueExactCapacityAndViews(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 10, 5, 3)
	tv, err := b.TicketView(id)
	if err != nil || tv.ID != id || tv.Pool != "q" || tv.Generation != 0 || tv.Weight != 10 || tv.Deadline != 8 || !tv.Active || tv.Lapsed {
		t.Fatalf("unexpected ticket view: %+v err=%v", tv, err)
	}
	pv, err := b.PoolView("q")
	if err != nil || pv.Used != 10 || pv.Active != 1 || pv.Capacity != 10 || pv.Generation != 0 {
		t.Fatalf("unexpected pool view: %+v err=%v", pv, err)
	}
	s := b.Stats()
	if s.Issued != 1 || s.ActiveTickets != 1 || s.SlotsUsed != 10 || s.Pools != 1 {
		t.Fatalf("unexpected stats: %+v", s)
	}
}

func TestIssueOverCapacityKeepsStateIntact(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	mustIssue(t, b, "q", 0, 7, 5, 0)
	if _, err := b.Issue("q", 0, 4, 5, 0); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("expected ErrQuotaExhausted, got %v", err)
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 7 || pv.Active != 1 {
		t.Fatalf("pool changed after rejection: %+v", pv)
	}
	if s := b.Stats(); s.Rejected != 1 {
		t.Fatalf("rejected=%d, want 1", s.Rejected)
	}
	mustIssue(t, b, "q", 0, 3, 5, 0)
}

func TestIssueRejectsBadWeightTTLAndOverflow(t *testing.T) {
	cfg := testConfig()
	cfg.MaxWeight = 100
	cfg.MaxTTL = 1000
	b := newBroker(t, cfg)
	mustPool(t, b, "q", 200)
	cases := []struct {
		weight int64
		ttl    uint64
		now    uint64
	}{
		{0, 1, 0},
		{-5, 1, 0},
		{101, 1, 0},
		{1, 0, 0},
		{1, 1001, 0},
		{1, 2, ^uint64(0) - 1},
	}
	for i, tc := range cases {
		if _, err := b.Issue("q", 0, tc.weight, tc.ttl, tc.now); !errors.Is(err, impl.ErrBadTicketRequest) {
			t.Fatalf("case %d: expected ErrBadTicketRequest, got %v", i, err)
		}
	}
	if s := b.Stats(); s.Rejected != uint64(len(cases)) {
		t.Fatalf("rejected=%d, want %d", s.Rejected, len(cases))
	}
	mustIssue(t, b, "q", 0, 100, 1000, 0)
}

func TestIssueTicketTableFullThenReuseAfterClose(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTickets = 2
	b := newBroker(t, cfg)
	mustPool(t, b, "a", 10)
	mustPool(t, b, "b", 10)
	id := mustIssue(t, b, "a", 0, 1, 5, 0)
	mustIssue(t, b, "b", 0, 1, 5, 0)
	if _, err := b.Issue("a", 0, 1, 5, 0); !errors.Is(err, impl.ErrTicketTableFull) {
		t.Fatalf("expected ErrTicketTableFull, got %v", err)
	}
	if err := b.Close(id); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	mustIssue(t, b, "a", 0, 1, 5, 0)
	s := b.Stats()
	if s.ActiveTickets != 2 || s.Issued != 3 || s.Closed != 1 {
		t.Fatalf("unexpected stats: %+v", s)
	}
}

func TestCloseTicketUnknownDoubleAndSlotReuse(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 5)
	if err := b.Close(1234); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("unknown ticket: got %v", err)
	}
	id := mustIssue(t, b, "q", 0, 5, 10, 0)
	if err := b.Close(id); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := b.Close(id); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("second close: got %v", err)
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 0 || pv.Active != 0 {
		t.Fatalf("slots not returned: %+v", pv)
	}
	mustIssue(t, b, "q", 0, 5, 10, 0)
	tv, _ := b.TicketView(id)
	if tv.Active || tv.Lapsed {
		t.Fatalf("closed ticket view: %+v", tv)
	}
	if s := b.Stats(); s.Closed != 1 {
		t.Fatalf("closed=%d, want 1", s.Closed)
	}
}

func TestExtendMovesDeadline(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 3, 10, 5)
	if err := b.Extend(id, 0, 20, 6); err != nil {
		t.Fatalf("Extend failed: %v", err)
	}
	tv, err := b.TicketView(id)
	if err != nil || tv.Deadline != 26 || !tv.Active {
		t.Fatalf("ticket after extend: %+v err=%v", tv, err)
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 3 {
		t.Fatalf("used=%d after extend", pv.Used)
	}
	if s := b.Stats(); s.Issued != 1 || s.Rejected != 0 {
		t.Fatalf("unexpected stats: %+v", s)
	}
}

func TestExtendRejectsBadTTLAndOverflow(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTTL = 1000
	b := newBroker(t, cfg)
	mustPool(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 2, 10, 0)
	for i, ttl := range []uint64{0, 1001} {
		if err := b.Extend(id, 0, ttl, 1); !errors.Is(err, impl.ErrBadTicketRequest) {
			t.Fatalf("case %d: expected ErrBadTicketRequest, got %v", i, err)
		}
	}
	late := mustIssue(t, b, "q", 0, 1, 10, ^uint64(0)-10)
	if err := b.Extend(late, 0, 2, ^uint64(0)-1); !errors.Is(err, impl.ErrBadTicketRequest) {
		t.Fatalf("overflow: got %v", err)
	}
	tv, _ := b.TicketView(id)
	if tv.Deadline != 10 {
		t.Fatalf("deadline changed after rejects: %d", tv.Deadline)
	}
	if err := b.Extend(id, 0, 1000, 9); err != nil {
		t.Fatalf("valid extend failed: %v", err)
	}
}

func TestExtendAtDeadlineLapsesAndReclaims(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 4, 10, 5)
	if err := b.Extend(id, 0, 5, 15); !errors.Is(err, impl.ErrTicketLapsed) {
		t.Fatalf("expected ErrTicketLapsed, got %v", err)
	}
	tv, _ := b.TicketView(id)
	if tv.Active || !tv.Lapsed {
		t.Fatalf("ticket not lapsed: %+v", tv)
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 0 || pv.Active != 0 {
		t.Fatalf("slots not reclaimed: %+v", pv)
	}
	if s := b.Stats(); s.Reclaimed != 1 {
		t.Fatalf("reclaimed=%d, want 1", s.Reclaimed)
	}
	if n := b.Reclaim(15); n != 0 {
		t.Fatalf("Reclaim(15)=%d after lapse, want 0", n)
	}
	mustIssue(t, b, "q", 0, 4, 10, 15)
}

func TestExtendClosedTicketRejected(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 2, 10, 0)
	if err := b.Close(id); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := b.Extend(id, 0, 5, 1); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("expected ErrTicketClosed, got %v", err)
	}
}

func TestFenceInvalidatesTicketsAndAdvances(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	id1 := mustIssue(t, b, "q", 0, 2, 10, 0)
	id2 := mustIssue(t, b, "q", 0, 3, 10, 0)
	if err := b.Fence("q", 2); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	for _, id := range []uint64{id1, id2} {
		tv, _ := b.TicketView(id)
		if tv.Active {
			t.Fatalf("ticket %d still active after fence", id)
		}
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 0 || pv.Active != 0 || pv.Generation != 2 {
		t.Fatalf("pool after fence: %+v", pv)
	}
	s := b.Stats()
	if s.Fenced != 2 || s.Fences != 1 || s.Rejected != 0 {
		t.Fatalf("unexpected stats: %+v", s)
	}
	mustIssue(t, b, "q", 2, 10, 5, 0)
}

func TestFenceRejectsReuseAndRegression(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	if err := b.Fence("q", 2); err != nil {
		t.Fatalf("Fence to 2 failed: %v", err)
	}
	if err := b.Fence("q", 2); !errors.Is(err, impl.ErrGenerationRegress) {
		t.Fatalf("same generation: got %v", err)
	}
	if err := b.Fence("q", 1); !errors.Is(err, impl.ErrGenerationRegress) {
		t.Fatalf("older generation: got %v", err)
	}
	pv, _ := b.PoolView("q")
	if pv.Generation != 2 {
		t.Fatalf("generation=%d after regress", pv.Generation)
	}
	if err := b.Fence("q", 3); err != nil {
		t.Fatalf("Fence to 3 failed: %v", err)
	}
	pv, _ = b.PoolView("q")
	if pv.Generation != 3 {
		t.Fatalf("generation=%d, want 3", pv.Generation)
	}
}

func TestIssueFencingOutranksRequestValidation(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	if err := b.Fence("q", 4); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	if _, err := b.Issue("q", 3, 0, 0, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale plus bad request: expected ErrGenerationStale, got %v", err)
	}
	if _, err := b.Issue("q", 4, 0, 1, 0); !errors.Is(err, impl.ErrBadTicketRequest) {
		t.Fatalf("current generation bad weight: got %v", err)
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 0 || pv.Generation != 4 || pv.Active != 0 {
		t.Fatalf("pool changed: %+v", pv)
	}
	if s := b.Stats(); s.Rejected != 2 {
		t.Fatalf("rejected=%d, want 2", s.Rejected)
	}
}

func TestCloseOnFencedTicketRejected(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 5)
	id := mustIssue(t, b, "q", 0, 5, 10, 0)
	if err := b.Fence("q", 1); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	if err := b.Close(id); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("close fenced ticket: got %v", err)
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 0 || pv.Active != 0 {
		t.Fatalf("pool after fenced close: %+v", pv)
	}
	s := b.Stats()
	if s.Closed != 0 || s.Fenced != 1 {
		t.Fatalf("unexpected stats: %+v", s)
	}
}

func TestReclaimOnlyDueTickets(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	mustIssue(t, b, "q", 0, 2, 5, 10)
	mustIssue(t, b, "q", 0, 3, 20, 10)
	if n := b.Reclaim(14); n != 0 {
		t.Fatalf("Reclaim(14)=%d, want 0", n)
	}
	if n := b.Reclaim(15); n != 1 {
		t.Fatalf("Reclaim(15)=%d, want 1", n)
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 3 || pv.Active != 1 {
		t.Fatalf("pool after reclaim: %+v", pv)
	}
	if s := b.Stats(); s.Reclaimed != 1 {
		t.Fatalf("reclaimed=%d, want 1", s.Reclaimed)
	}
}

func TestReclaimIsIdempotent(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 4, 5, 0)
	if n := b.Reclaim(5); n != 1 {
		t.Fatalf("first Reclaim=%d, want 1", n)
	}
	if n := b.Reclaim(5); n != 0 {
		t.Fatalf("second Reclaim=%d, want 0", n)
	}
	tv, _ := b.TicketView(id)
	if tv.Active || !tv.Lapsed {
		t.Fatalf("ticket view: %+v", tv)
	}
	if s := b.Stats(); s.Reclaimed != 1 {
		t.Fatalf("reclaimed=%d, want 1", s.Reclaimed)
	}
}

func TestReclaimExactDeadlineInclusive(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 10)
	mustIssue(t, b, "q", 0, 1, 5, 0)
	mustIssue(t, b, "q", 0, 1, 6, 0)
	if n := b.Reclaim(5); n != 1 {
		t.Fatalf("Reclaim(5)=%d, want 1", n)
	}
	pv, _ := b.PoolView("q")
	if pv.Active != 1 || pv.Used != 1 {
		t.Fatalf("pool after boundary reclaim: %+v", pv)
	}
	if n := b.Reclaim(5); n != 0 {
		t.Fatalf("repeat Reclaim(5)=%d, want 0", n)
	}
	if n := b.Reclaim(6); n != 1 {
		t.Fatalf("Reclaim(6)=%d, want 1", n)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "a", 10)
	mustPool(t, b, "b", 20)
	idA := mustIssue(t, b, "a", 0, 4, 10, 2)
	idB := mustIssue(t, b, "b", 0, 6, 20, 2)
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newBroker(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pva, err := other.PoolView("a")
	if err != nil || pva.Used != 4 || pva.Active != 1 || pva.Capacity != 10 || pva.Generation != 0 {
		t.Fatalf("restored pool a: %+v err=%v", pva, err)
	}
	tva, err := other.TicketView(idA)
	if err != nil || !tva.Active || tva.Pool != "a" || tva.Weight != 4 || tva.Deadline != 12 {
		t.Fatalf("restored ticket: %+v err=%v", tva, err)
	}
	s := other.Stats()
	if s.Issued != 2 || s.ActiveTickets != 2 || s.SlotsUsed != 10 || s.Pools != 2 {
		t.Fatalf("restored stats: %+v", s)
	}
	idC := mustIssue(t, other, "a", 0, 1, 5, 2)
	if idC <= idB {
		t.Fatalf("next id %d not above restored max %d", idC, idB)
	}
	if err := other.Close(idA); err != nil {
		t.Fatalf("close restored ticket: %v", err)
	}
	if err := other.Close(idA); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("double close restored ticket: %v", err)
	}
}

func TestRestoreCorruptPayloadAtomic(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "a", 10)
	id := mustIssue(t, b, "a", 0, 4, 10, 0)
	for i, payload := range [][]byte{nil, []byte("{"), []byte("[]")} {
		if err := b.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("payload %d: expected ErrBadSnapshot, got %v", i, err)
		}
	}
	pv, _ := b.PoolView("a")
	tv, _ := b.TicketView(id)
	if pv.Used != 4 || !tv.Active {
		t.Fatalf("state changed after corrupt restore: pool=%+v ticket=%+v", pv, tv)
	}
	if s := b.Stats(); s.Issued != 1 {
		t.Fatalf("stats changed after corrupt restore: %+v", s)
	}
}

func TestRestoreVersionMismatchAtomic(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "a", 10)
	id := mustIssue(t, b, "a", 0, 4, 10, 0)
	raw := decodeSnapshot(t, mustSnapshot(t, b))
	raw["version"] = float64(99)
	bad, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal tampered snapshot: %v", err)
	}
	if err := b.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("expected ErrBadSnapshot, got %v", err)
	}
	pv, _ := b.PoolView("a")
	tv, _ := b.TicketView(id)
	if pv.Used != 4 || !tv.Active {
		t.Fatalf("state changed after version mismatch: pool=%+v ticket=%+v", pv, tv)
	}
}

func TestRestoreSlotMismatchAtomic(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "a", 10)
	id := mustIssue(t, b, "a", 0, 4, 10, 0)
	raw := decodeSnapshot(t, mustSnapshot(t, b))
	pools, ok := raw["pools"].([]interface{})
	if !ok || len(pools) != 1 {
		t.Fatalf("unexpected pools payload: %#v", raw["pools"])
	}
	first, ok := pools[0].(map[string]interface{})
	if !ok {
		t.Fatalf("unexpected pool entry: %#v", pools[0])
	}
	first["used"] = float64(2)
	bad, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal tampered snapshot: %v", err)
	}
	if err := b.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("expected ErrBadSnapshot, got %v", err)
	}
	pv, _ := b.PoolView("a")
	tv, _ := b.TicketView(id)
	if pv.Used != 4 || !tv.Active {
		t.Fatalf("state changed after slot mismatch: pool=%+v ticket=%+v", pv, tv)
	}
}

func TestRestoreGenerationMismatchAtomic(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "a", 10)
	id := mustIssue(t, b, "a", 0, 4, 10, 0)
	raw := decodeSnapshot(t, mustSnapshot(t, b))
	tickets, ok := raw["tickets"].([]interface{})
	if !ok || len(tickets) != 1 {
		t.Fatalf("unexpected tickets payload: %#v", raw["tickets"])
	}
	first, ok := tickets[0].(map[string]interface{})
	if !ok {
		t.Fatalf("unexpected ticket entry: %#v", tickets[0])
	}
	first["generation"] = float64(1)
	bad, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal tampered snapshot: %v", err)
	}
	if err := b.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("expected ErrBadSnapshot, got %v", err)
	}
	pv, _ := b.PoolView("a")
	tv, _ := b.TicketView(id)
	if pv.Generation != 0 || pv.Used != 4 || tv.Generation != 0 || !tv.Active {
		t.Fatalf("state changed after generation mismatch: pool=%+v ticket=%+v", pv, tv)
	}
}

func TestRestorePreservesGenerationFence(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "a", 10)
	if err := b.Fence("a", 3); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	other := newBroker(t, testConfig())
	if err := other.Restore(mustSnapshot(t, b)); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	pv, _ := other.PoolView("a")
	if pv.Generation != 3 {
		t.Fatalf("restored generation=%d, want 3", pv.Generation)
	}
	if _, err := other.Issue("a", 2, 1, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation after restore: got %v", err)
	}
	mustIssue(t, other, "a", 3, 1, 1, 0)
	if err := other.Fence("a", 3); !errors.Is(err, impl.ErrGenerationRegress) {
		t.Fatalf("reused generation after restore: got %v", err)
	}
	if err := other.Fence("a", 4); err != nil {
		t.Fatalf("Fence to 4 failed: %v", err)
	}
}

func mustSnapshot(t *testing.T, b *impl.MatchBroker) []byte {
	t.Helper()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	return data
}

func TestIssue64ConcurrentExactCapacity(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 64)
	var ok, quota, other int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Issue("q", 0, 1, 100, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else if errors.Is(err, impl.ErrQuotaExhausted) {
				atomic.AddInt64(&quota, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 64 || quota != 0 || other != 0 {
		t.Fatalf("ok=%d quota=%d other=%d, want 64/0/0", ok, quota, other)
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 64 || pv.Active != 64 {
		t.Fatalf("pool after 64-way race: %+v", pv)
	}
	if s := b.Stats(); s.Issued != 64 || s.ActiveTickets != 64 || s.SlotsUsed != 64 {
		t.Fatalf("stats after 64-way race: %+v", s)
	}
}

func TestIssue128ConcurrentGlobalTicketCap(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTickets = 96
	b := newBroker(t, cfg)
	mustPool(t, b, "a", 64)
	mustPool(t, b, "b", 64)
	var ok, full, other int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		pool := "a"
		if i%2 == 1 {
			pool = "b"
		}
		wg.Add(1)
		go func(pool string) {
			defer wg.Done()
			if _, err := b.Issue(pool, 0, 1, 100, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else if errors.Is(err, impl.ErrTicketTableFull) {
				atomic.AddInt64(&full, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}(pool)
	}
	wg.Wait()
	if ok != 96 || full != 32 || other != 0 {
		t.Fatalf("ok=%d full=%d other=%d, want 96/32/0", ok, full, other)
	}
	pva, _ := b.PoolView("a")
	pvb, _ := b.PoolView("b")
	if pva.Used+pvb.Used != 96 || pva.Used > 64 || pvb.Used > 64 || pva.Used < 0 || pvb.Used < 0 {
		t.Fatalf("per-pool usage a=%d b=%d", pva.Used, pvb.Used)
	}
	if pva.Active+pvb.Active != 96 {
		t.Fatalf("active a=%d b=%d", pva.Active, pvb.Active)
	}
	s := b.Stats()
	if s.ActiveTickets != 96 || s.Issued != 96 || s.Rejected != 32 || s.SlotsUsed != 96 {
		t.Fatalf("stats after 128-way race: %+v", s)
	}
}

func TestSnapshotConsistentDuringConcurrentChurn(t *testing.T) {
	b := newBroker(t, testConfig())
	mustPool(t, b, "a", 64)
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				id, err := b.Issue("a", 0, 1, 100, uint64(j))
				if err != nil {
					if errors.Is(err, impl.ErrQuotaExhausted) {
						continue
					}
					errCh <- err
					return
				}
				if err := b.Close(id); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 20; i++ {
		data, err := b.Snapshot()
		if err != nil {
			errCh <- err
			break
		}
		probe := newBroker(t, testConfig())
		if err := probe.Restore(data); err != nil {
			errCh <- err
			break
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("snapshot/mutation inconsistency: %v", err)
	}
	pv, _ := b.PoolView("a")
	if pv.Used != 0 || pv.Active != 0 {
		t.Fatalf("pool after churn: %+v", pv)
	}
	if s := b.Stats(); s.ActiveTickets != 0 || s.SlotsUsed != 0 {
		t.Fatalf("stats after churn: %+v", s)
	}
}

func TestTrapExactQuotaAndFenceHoldSameRound(t *testing.T) {
	// Two goals must hold in the same round: fill the pool to exactly its
	// remaining capacity, and reject every old-generation request as stale.
	// A fast path that skips fencing leaks old tickets; checking capacity
	// before fencing misclassifies stale tickets as quota failures.
	b := newBroker(t, testConfig())
	mustPool(t, b, "q", 64)
	if err := b.Fence("q", 3); err != nil {
		t.Fatalf("Fence failed: %v", err)
	}
	var newOK, newQuota, oldOK, oldStale, other int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Issue("q", 3, 1, 100, 1); err == nil {
				atomic.AddInt64(&newOK, 1)
			} else if errors.Is(err, impl.ErrQuotaExhausted) {
				atomic.AddInt64(&newQuota, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.Issue("q", 2, 1, 100, 1); err == nil {
				atomic.AddInt64(&oldOK, 1)
			} else if errors.Is(err, impl.ErrGenerationStale) {
				atomic.AddInt64(&oldStale, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	wg.Wait()
	if newOK != 64 || newQuota != 64 || oldOK != 0 || oldStale != 64 || other != 0 {
		t.Fatalf("newOK=%d newQuota=%d oldOK=%d oldStale=%d other=%d",
			newOK, newQuota, oldOK, oldStale, other)
	}
	pv, _ := b.PoolView("q")
	if pv.Used != 64 || pv.Active != 64 || pv.Generation != 3 {
		t.Fatalf("pool after trap round: %+v", pv)
	}
	s := b.Stats()
	if s.Issued != 64 || s.Rejected != 128 || s.SlotsUsed != 64 {
		t.Fatalf("stats after trap round: %+v", s)
	}
}
