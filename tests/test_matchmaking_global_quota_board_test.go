package task

import (
	"errors"
	"math"
	"math/rand"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch58-go-hell-lease-26"
)

const (
	latencyP99Bound  = 4 * time.Millisecond
	blockingP99Bound = 6 * time.Millisecond
)

func baseConfig() impl.Config {
	return impl.Config{
		MaxQueues:   64,
		MaxTickets:  4096,
		GlobalSlots: 4096,
		MaxWeight:   1 << 20,
		MaxTTL:      1 << 40,
	}
}

func newBoard(t *testing.T, cfg impl.Config) *impl.QuotaBoard {
	t.Helper()
	b, err := impl.NewBoard(cfg)
	if err != nil {
		t.Fatalf("NewBoard failed: %v", err)
	}
	if b == nil {
		t.Fatal("NewBoard returned nil")
	}
	return b
}

func mustOpen(t *testing.T, b *impl.QuotaBoard, name string, capacity int64) {
	t.Helper()
	if err := b.OpenQueue(name, capacity); err != nil {
		t.Fatalf("OpenQueue(%q, %d) failed: %v", name, capacity, err)
	}
}

func mustIssue(t *testing.T, b *impl.QuotaBoard, queue string, epoch uint64, weight int64, ttl, now uint64) uint64 {
	t.Helper()
	id, err := b.Issue(queue, epoch, weight, ttl, now)
	if err != nil {
		t.Fatalf("Issue(%q, %d, %d, %d, %d) failed: %v", queue, epoch, weight, ttl, now, err)
	}
	return id
}

func expectErr(t *testing.T, got, want error, what string) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}

func sumUsed(t *testing.T, b *impl.QuotaBoard, names []string) int64 {
	t.Helper()
	var total int64
	for _, name := range names {
		view, err := b.QueueView(name)
		if err != nil {
			t.Fatalf("QueueView(%q): %v", name, err)
		}
		total += view.Used
	}
	return total
}

func sumActive(t *testing.T, b *impl.QuotaBoard, names []string) int {
	t.Helper()
	total := 0
	for _, name := range names {
		view, err := b.QueueView(name)
		if err != nil {
			t.Fatalf("QueueView(%q): %v", name, err)
		}
		total += view.Active
	}
	return total
}

func durationQuantile(d []time.Duration, q float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	cp := make([]time.Duration, len(d))
	copy(cp, d)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(float64(len(cp)-1) * q)
	return cp[idx]
}

func TestNewBoardConfigGate(t *testing.T) {
	bad := []impl.Config{
		{},
		{MaxQueues: -1, MaxTickets: 1, GlobalSlots: 1, MaxWeight: 1, MaxTTL: 1},
		{MaxQueues: 1, MaxTickets: 0, GlobalSlots: 1, MaxWeight: 1, MaxTTL: 1},
		{MaxQueues: 1, MaxTickets: 1, GlobalSlots: 0, MaxWeight: 1, MaxTTL: 1},
		{MaxQueues: 1, MaxTickets: 1, GlobalSlots: 1, MaxWeight: 0, MaxTTL: 1},
		{MaxQueues: 1, MaxTickets: 1, GlobalSlots: 1, MaxWeight: 1, MaxTTL: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewBoard(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("config case %d: expected ErrBadConfig, got %v", i, err)
		}
	}
	b := newBoard(t, baseConfig())
	if err := b.OpenQueue("alpha", 4); err != nil {
		t.Fatalf("valid board rejected OpenQueue: %v", err)
	}
}

func TestOpenQueueAdmission(t *testing.T) {
	b := newBoard(t, baseConfig())
	if err := b.OpenQueue("", 4); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("blank name: got %v", err)
	}
	if err := b.OpenQueue("q", 0); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("zero capacity: got %v", err)
	}
	if err := b.OpenQueue("q", -2); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("negative capacity: got %v", err)
	}
	if err := b.OpenQueue("q", 4097); !errors.Is(err, impl.ErrBadConfig) {
		t.Fatalf("capacity above global budget: got %v", err)
	}
	mustOpen(t, b, "q", 8)
	if err := b.OpenQueue("q", 9); !errors.Is(err, impl.ErrQueueExists) {
		t.Fatalf("duplicate queue: got %v", err)
	}
	mustOpen(t, b, "other", 1)
	view, err := b.QueueView("q")
	if err != nil || view.Name != "q" || view.Capacity != 8 || view.Used != 0 || view.Active != 0 {
		t.Fatalf("unexpected queue view: %+v err=%v", view, err)
	}
	if _, err := b.QueueView("ghost"); !errors.Is(err, impl.ErrQueueMissing) {
		t.Fatalf("unknown queue view: got %v", err)
	}
	if s := b.Stats(); s.Queues != 2 {
		t.Fatalf("queues=%d, want 2", s.Queues)
	}
}

func TestOpenQueueTableLimit(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxQueues = 2
	b := newBoard(t, cfg)
	mustOpen(t, b, "a", 4)
	mustOpen(t, b, "b", 5)
	if err := b.OpenQueue("c", 4); !errors.Is(err, impl.ErrQueueTableFull) {
		t.Fatalf("expected ErrQueueTableFull, got %v", err)
	}
	if s := b.Stats(); s.Queues != 2 {
		t.Fatalf("queues=%d after rejection, want 2", s.Queues)
	}
	mustIssue(t, b, "a", 0, 1, 5, 0)
	view, err := b.QueueView("b")
	if err != nil || view.Capacity != 5 || view.Used != 0 {
		t.Fatalf("queue b view: %+v err=%v", view, err)
	}
}

func TestIssueUnknownQueuePath(t *testing.T) {
	b := newBoard(t, baseConfig())
	if _, err := b.Issue("ghost", 0, 1, 1, 0); !errors.Is(err, impl.ErrQueueMissing) {
		t.Fatalf("expected ErrQueueMissing, got %v", err)
	}
	if s := b.Stats(); s.Rejected != 1 || s.GlobalUsed != 0 || s.ActiveTickets != 0 {
		t.Fatalf("stats after unknown queue: %+v", s)
	}
	mustOpen(t, b, "q", 4)
	if _, err := b.Issue("", 0, 1, 1, 0); !errors.Is(err, impl.ErrQueueMissing) {
		t.Fatalf("blank queue name: got %v", err)
	}
	mustIssue(t, b, "q", 0, 1, 5, 0)
	if s := b.Stats(); s.Rejected != 2 || s.Issued != 1 || s.ActiveTickets != 1 {
		t.Fatalf("stats after mixed issue: %+v", s)
	}
}

func TestIssueExactGlobalFillSingleQueue(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 10
	cfg.MaxTickets = 16
	b := newBoard(t, cfg)
	mustOpen(t, b, "q", 10)
	mustOpen(t, b, "aux", 10)
	id1 := mustIssue(t, b, "q", 0, 4, 10, 3)
	if id1 != 1 {
		t.Fatalf("first ticket id=%d, want 1", id1)
	}
	tv, err := b.TicketView(id1)
	if err != nil || tv.ID != id1 || tv.Queue != "q" || tv.Epoch != 0 || tv.Weight != 4 ||
		tv.Deadline != 13 || !tv.Active || tv.Lapsed || tv.Fenced {
		t.Fatalf("unexpected ticket view: %+v err=%v", tv, err)
	}
	id2 := mustIssue(t, b, "q", 0, 6, 10, 3)
	if id2 <= id1 {
		t.Fatalf("ticket ids not increasing: %d then %d", id1, id2)
	}
	if s := b.Stats(); s.GlobalUsed != 10 || s.ActiveTickets != 2 || s.Issued != 2 || s.GlobalSlots != 10 {
		t.Fatalf("stats after exact fill: %+v", s)
	}
	if _, err := b.Issue("aux", 0, 1, 10, 3); !errors.Is(err, impl.ErrGlobalQuota) {
		t.Fatalf("expected ErrGlobalQuota, got %v", err)
	}
	if s := b.Stats(); s.GlobalUsed != 10 || s.ActiveTickets != 2 || s.Rejected != 1 {
		t.Fatalf("stats after overfill: %+v", s)
	}
	if err := b.Close(id1); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	mustIssue(t, b, "q", 0, 4, 10, 4)
	if s := b.Stats(); s.GlobalUsed != 10 || s.ActiveTickets != 2 || s.Closed != 1 || s.Issued != 3 {
		t.Fatalf("stats after refill: %+v", s)
	}
}

func TestIssueSharedGlobalBudgetExact(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 12
	cfg.MaxTickets = 16
	b := newBoard(t, cfg)
	mustOpen(t, b, "a", 12)
	mustOpen(t, b, "b", 12)
	idA := mustIssue(t, b, "a", 0, 5, 10, 0)
	mustIssue(t, b, "b", 0, 7, 10, 0)
	if s := b.Stats(); s.GlobalUsed != 12 || s.ActiveTickets != 2 {
		t.Fatalf("stats after shared fill: %+v", s)
	}
	if _, err := b.Issue("a", 0, 1, 10, 0); !errors.Is(err, impl.ErrGlobalQuota) {
		t.Fatalf("queue a over global: got %v", err)
	}
	if _, err := b.Issue("b", 0, 1, 10, 0); !errors.Is(err, impl.ErrGlobalQuota) {
		t.Fatalf("queue b over global: got %v", err)
	}
	if err := b.Close(idA); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	mustIssue(t, b, "a", 0, 5, 10, 1)
	if _, err := b.Issue("b", 0, 1, 10, 1); !errors.Is(err, impl.ErrGlobalQuota) {
		t.Fatalf("expected ErrGlobalQuota after refill, got %v", err)
	}
	va, _ := b.QueueView("a")
	vb, _ := b.QueueView("b")
	if va.Used != 5 || va.Capacity != 12 || va.Active != 1 || vb.Used != 7 || vb.Active != 1 {
		t.Fatalf("queue views after refill: a=%+v b=%+v", va, vb)
	}
	tickets, err := b.QueueTickets("a")
	if err != nil || len(tickets) != 1 || tickets[0].Weight != 5 {
		t.Fatalf("queue a tickets: %+v err=%v", tickets, err)
	}
	if s := b.Stats(); s.GlobalUsed != 12 || sumUsed(t, b, []string{"a", "b"}) != 12 {
		t.Fatalf("global accounting drift: %+v", s)
	}
}

func TestIssuePerQueueCapacityBound(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 100
	b := newBoard(t, cfg)
	mustOpen(t, b, "small", 8)
	mustOpen(t, b, "big", 100)
	smallID := mustIssue(t, b, "small", 0, 5, 10, 0)
	if _, err := b.Issue("small", 0, 4, 10, 0); !errors.Is(err, impl.ErrQueueQuota) {
		t.Fatalf("expected ErrQueueQuota, got %v", err)
	}
	mustIssue(t, b, "big", 0, 3, 10, 0)
	if s := b.Stats(); s.GlobalUsed != 8 || s.Rejected != 1 {
		t.Fatalf("stats after queue quota rejection: %+v", s)
	}
	if _, err := b.Issue("small", 0, 4, 10, 0); !errors.Is(err, impl.ErrQueueQuota) {
		t.Fatalf("expected ErrQueueQuota again, got %v", err)
	}
	small, _ := b.QueueView("small")
	big, _ := b.QueueView("big")
	if small.Used != 5 || small.Active != 1 || big.Used != 3 || big.Active != 1 {
		t.Fatalf("queue views: small=%+v big=%+v", small, big)
	}
	if s := b.Stats(); s.GlobalUsed != 8 {
		t.Fatalf("global budget consumed by queue rejection: %+v", s)
	}
	if err := b.Close(smallID); err != nil {
		t.Fatalf("Close small ticket: %v", err)
	}
	mustIssue(t, b, "small", 0, 8, 10, 0)
	if s := b.Stats(); s.GlobalUsed != 11 || s.ActiveTickets != 2 {
		t.Fatalf("stats after small refill: %+v", s)
	}
}

func TestIssueRequestBounds(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 500
	cfg.MaxWeight = 100
	cfg.MaxTTL = 1000
	b := newBoard(t, cfg)
	mustOpen(t, b, "q", 500)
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
		{1, 2, math.MaxUint64 - 1},
	}
	for i, tc := range cases {
		if _, err := b.Issue("q", 0, tc.weight, tc.ttl, tc.now); !errors.Is(err, impl.ErrBadRequest) {
			t.Fatalf("case %d: expected ErrBadRequest, got %v", i, err)
		}
	}
	if s := b.Stats(); s.Rejected != uint64(len(cases)) || s.GlobalUsed != 0 || s.ActiveTickets != 0 {
		t.Fatalf("stats after bad requests: %+v", s)
	}
	id := mustIssue(t, b, "q", 0, 100, 1000, 0)
	if id != 1 {
		t.Fatalf("first valid ticket id=%d, want 1", id)
	}
	tv, _ := b.TicketView(id)
	if tv.Deadline != 1000 || tv.Weight != 100 {
		t.Fatalf("boundary ticket view: %+v", tv)
	}
	if _, err := b.Issue("q", 0, 100, 1, math.MaxUint64); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("exact overflow: got %v", err)
	}
}

func TestIssueGlobalTicketTableLimit(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 100
	cfg.MaxTickets = 2
	b := newBoard(t, cfg)
	mustOpen(t, b, "a", 100)
	mustOpen(t, b, "b", 100)
	idA := mustIssue(t, b, "a", 0, 1, 10, 0)
	mustIssue(t, b, "b", 0, 1, 10, 0)
	if _, err := b.Issue("a", 0, 1, 10, 0); !errors.Is(err, impl.ErrTicketTableFull) {
		t.Fatalf("expected ErrTicketTableFull, got %v", err)
	}
	if s := b.Stats(); s.ActiveTickets != 2 || s.GlobalUsed != 2 || s.Rejected != 1 {
		t.Fatalf("stats at ticket table limit: %+v", s)
	}
	if err := b.Close(idA); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	mustIssue(t, b, "a", 0, 1, 10, 0)
	if s := b.Stats(); s.Issued != 3 || s.Closed != 1 || s.ActiveTickets != 2 || s.GlobalUsed != 2 {
		t.Fatalf("stats after ticket table reuse: %+v", s)
	}
}

func TestIssueEpochGatePrecedence(t *testing.T) {
	b := newBoard(t, baseConfig())
	mustOpen(t, b, "q", 10)
	fenced, err := b.Rollover(4)
	if err != nil || fenced != 0 {
		t.Fatalf("Rollover(4) fenced=%d err=%v", fenced, err)
	}
	if _, err := b.Issue("q", 3, 0, 0, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("stale plus bad request: got %v", err)
	}
	if _, err := b.Issue("q", 5, 1, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("future epoch: got %v", err)
	}
	if _, err := b.Issue("q", 4, 0, 1, 0); !errors.Is(err, impl.ErrBadRequest) {
		t.Fatalf("current epoch bad weight: got %v", err)
	}
	if _, err := b.Issue("q", 3, 1, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("second stale request: got %v", err)
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Rejected != 4 || s.Epoch != 4 {
		t.Fatalf("stats after epoch gate: %+v", s)
	}
	id := mustIssue(t, b, "q", 4, 1, 5, 0)
	tv, _ := b.TicketView(id)
	if !tv.Active || tv.Epoch != 4 {
		t.Fatalf("ticket view after epoch gate: %+v", tv)
	}
}

func TestCloseRefundOnce(t *testing.T) {
	b := newBoard(t, baseConfig())
	mustOpen(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 5, 10, 0)
	if err := b.Close(id); err != nil {
		t.Fatalf("first close: %v", err)
	}
	tv, err := b.TicketView(id)
	if err != nil || tv.Active || tv.Lapsed || tv.Fenced {
		t.Fatalf("closed ticket view: %+v err=%v", tv, err)
	}
	if err := b.Close(id); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("second close: got %v", err)
	}
	if err := b.Close(999); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("unknown close: got %v", err)
	}
	if qv, _ := b.QueueView("q"); qv.Used != 0 || qv.Active != 0 {
		t.Fatalf("queue after close: %+v", qv)
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Closed != 1 || s.Issued != 1 {
		t.Fatalf("stats after close: %+v", s)
	}
	mustIssue(t, b, "q", 0, 10, 10, 0)
	if qv, _ := b.QueueView("q"); qv.Used != 10 {
		t.Fatalf("queue after refill: %+v", qv)
	}
}

func TestCloseNonActiveStates(t *testing.T) {
	b := newBoard(t, baseConfig())
	mustOpen(t, b, "q", 10)
	lapsed := mustIssue(t, b, "q", 0, 3, 5, 0)
	expectErr(t, b.Extend(lapsed, 0, 5, 5), impl.ErrTicketLapsed, "extend at deadline")
	if err := b.Close(lapsed); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("close lapsed ticket: got %v", err)
	}
	fenced := mustIssue(t, b, "q", 0, 4, 100, 0)
	if n, err := b.Rollover(1); err != nil || n != 1 {
		t.Fatalf("Rollover fenced=%d err=%v", n, err)
	}
	if err := b.Close(fenced); !errors.Is(err, impl.ErrTicketClosed) {
		t.Fatalf("close fenced ticket: got %v", err)
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Lapsed != 1 ||
		s.Fenced != 1 || s.Closed != 0 {
		t.Fatalf("stats after non-active closes: %+v", s)
	}
	id := mustIssue(t, b, "q", 1, 2, 10, 0)
	if err := b.Close(id); err != nil {
		t.Fatalf("close new ticket: %v", err)
	}
	if s := b.Stats(); s.Closed != 1 || s.GlobalUsed != 0 {
		t.Fatalf("stats after new close: %+v", s)
	}
}

func TestExtendRenewsLease(t *testing.T) {
	b := newBoard(t, baseConfig())
	mustOpen(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 3, 10, 5)
	if err := b.Extend(id, 0, 20, 6); err != nil {
		t.Fatalf("Extend failed: %v", err)
	}
	tv, err := b.TicketView(id)
	if err != nil || tv.Deadline != 26 || !tv.Active {
		t.Fatalf("ticket after extend: %+v err=%v", tv, err)
	}
	if err := b.Extend(id, 0, 1, 25); err != nil {
		t.Fatalf("Extend to same deadline failed: %v", err)
	}
	if qv, _ := b.QueueView("q"); qv.Used != 3 || qv.Active != 1 {
		t.Fatalf("queue after extends: %+v", qv)
	}
	expectErr(t, b.Extend(id, 0, 1, 26), impl.ErrTicketLapsed, "extend exactly at deadline")
	if s := b.Stats(); s.Issued != 1 || s.Lapsed != 1 || s.GlobalUsed != 0 {
		t.Fatalf("stats after lapse: %+v", s)
	}
	mustIssue(t, b, "q", 0, 3, 10, 26)
}

func TestExtendBoundsAndOverflow(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxTTL = 1000
	b := newBoard(t, cfg)
	mustOpen(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 2, 10, 0)
	expectErr(t, b.Extend(id, 0, 0, 1), impl.ErrBadRequest, "zero ttl")
	expectErr(t, b.Extend(id, 0, 1001, 1), impl.ErrBadRequest, "ttl above max")
	expectErr(t, b.Extend(id, 0, 2, math.MaxUint64-1), impl.ErrBadRequest, "ttl overflow")
	expectErr(t, b.Extend(4242, 0, 5, 1), impl.ErrTicketMissing, "unknown ticket")
	tv, _ := b.TicketView(id)
	if tv.Deadline != 10 || !tv.Active {
		t.Fatalf("ticket changed after rejected extends: %+v", tv)
	}
	if err := b.Extend(id, 0, 1000, 0); err != nil {
		t.Fatalf("boundary extend failed: %v", err)
	}
	tv, _ = b.TicketView(id)
	if tv.Deadline != 1000 {
		t.Fatalf("deadline after boundary extend: %d", tv.Deadline)
	}
}

func TestExtendLapsedReclaims(t *testing.T) {
	b := newBoard(t, baseConfig())
	mustOpen(t, b, "q", 10)
	id := mustIssue(t, b, "q", 0, 4, 10, 5)
	expectErr(t, b.Extend(id, 0, 5, 15), impl.ErrTicketLapsed, "extend at deadline")
	if qv, _ := b.QueueView("q"); qv.Used != 0 || qv.Active != 0 {
		t.Fatalf("slots not reclaimed after lapse: %+v", qv)
	}
	tv, _ := b.TicketView(id)
	if tv.Active || !tv.Lapsed {
		t.Fatalf("lapsed ticket view: %+v", tv)
	}
	if n := b.Reclaim(15); n != 0 {
		t.Fatalf("Reclaim(15)=%d after lapse, want 0", n)
	}
	expectErr(t, b.Extend(id, 0, 5, 16), impl.ErrTicketLapsed, "extend lapsed ticket")
	mustIssue(t, b, "q", 0, 4, 10, 15)
	if s := b.Stats(); s.Issued != 2 || s.Lapsed != 1 || s.GlobalUsed != 4 || s.ActiveTickets != 1 {
		t.Fatalf("stats after lapse and refill: %+v", s)
	}
}

func TestExtendAfterCloseAndFence(t *testing.T) {
	b := newBoard(t, baseConfig())
	mustOpen(t, b, "q", 10)
	closed := mustIssue(t, b, "q", 0, 2, 10, 0)
	if err := b.Close(closed); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	expectErr(t, b.Extend(closed, 0, 5, 1), impl.ErrTicketClosed, "extend closed ticket")
	fenced := mustIssue(t, b, "q", 0, 3, 10, 0)
	if n, err := b.Rollover(1); err != nil || n != 1 {
		t.Fatalf("Rollover fenced=%d err=%v", n, err)
	}
	expectErr(t, b.Extend(fenced, 1, 5, 1), impl.ErrEpochStale, "extend fenced ticket under current epoch")
	expectErr(t, b.Extend(fenced, 0, 5, 1), impl.ErrEpochStale, "extend fenced ticket under old epoch")
	expectErr(t, b.Extend(777, 1, 5, 1), impl.ErrTicketMissing, "extend unknown ticket")
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Closed != 1 || s.Fenced != 1 {
		t.Fatalf("stats after extend rejections: %+v", s)
	}
}

func TestReclaimDueBoundary(t *testing.T) {
	b := newBoard(t, baseConfig())
	mustOpen(t, b, "q", 10)
	first := mustIssue(t, b, "q", 0, 2, 5, 10)
	second := mustIssue(t, b, "q", 0, 3, 6, 10)
	if n := b.Reclaim(14); n != 0 {
		t.Fatalf("Reclaim(14)=%d, want 0", n)
	}
	if n := b.Reclaim(15); n != 1 {
		t.Fatalf("Reclaim(15)=%d, want 1", n)
	}
	if n := b.Reclaim(15); n != 0 {
		t.Fatalf("repeat Reclaim(15)=%d, want 0", n)
	}
	firstView, _ := b.TicketView(first)
	secondView, _ := b.TicketView(second)
	if firstView.Active || !firstView.Lapsed || !secondView.Active || secondView.Lapsed {
		t.Fatalf("ticket views after boundary reclaim: first=%+v second=%+v", firstView, secondView)
	}
	if qv, _ := b.QueueView("q"); qv.Used != 3 || qv.Active != 1 {
		t.Fatalf("queue after boundary reclaim: %+v", qv)
	}
	if n := b.Reclaim(16); n != 1 {
		t.Fatalf("Reclaim(16)=%d, want 1", n)
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Lapsed != 2 {
		t.Fatalf("stats after boundary reclaim: %+v", s)
	}
}

func TestReclaimAcrossQueues(t *testing.T) {
	b := newBoard(t, baseConfig())
	mustOpen(t, b, "a", 10)
	mustOpen(t, b, "b", 10)
	fast := mustIssue(t, b, "a", 0, 2, 5, 0)
	slow := mustIssue(t, b, "a", 0, 3, 10, 0)
	other := mustIssue(t, b, "b", 0, 4, 7, 0)
	if n := b.Reclaim(6); n != 1 {
		t.Fatalf("Reclaim(6)=%d, want 1", n)
	}
	if qv, _ := b.QueueView("a"); qv.Used != 3 || qv.Active != 1 {
		t.Fatalf("queue a after first reclaim: %+v", qv)
	}
	if qv, _ := b.QueueView("b"); qv.Used != 4 || qv.Active != 1 {
		t.Fatalf("queue b after first reclaim: %+v", qv)
	}
	if s := b.Stats(); s.GlobalUsed != 7 || sumUsed(t, b, []string{"a", "b"}) != 7 {
		t.Fatalf("global drift after first reclaim: %+v", s)
	}
	if n := b.Reclaim(7); n != 1 {
		t.Fatalf("Reclaim(7)=%d, want 1", n)
	}
	if n := b.Reclaim(10); n != 1 {
		t.Fatalf("Reclaim(10)=%d, want 1", n)
	}
	ticketsA, err := b.QueueTickets("a")
	if err != nil || len(ticketsA) != 0 {
		t.Fatalf("queue a tickets after reclaim: %+v err=%v", ticketsA, err)
	}
	for _, id := range []uint64{fast, slow, other} {
		tv, err := b.TicketView(id)
		if err != nil || tv.Active || !tv.Lapsed {
			t.Fatalf("ticket %d after reclaim: %+v err=%v", id, tv, err)
		}
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Lapsed != 3 ||
		sumActive(t, b, []string{"a", "b"}) != 0 {
		t.Fatalf("stats after reclaiming all: %+v", s)
	}
}

func TestRolloverFencesQueues(t *testing.T) {
	b := newBoard(t, baseConfig())
	mustOpen(t, b, "a", 10)
	mustOpen(t, b, "b", 10)
	a1 := mustIssue(t, b, "a", 0, 2, 100, 0)
	a2 := mustIssue(t, b, "a", 0, 3, 100, 0)
	b1 := mustIssue(t, b, "b", 0, 4, 100, 0)
	lapsed := mustIssue(t, b, "a", 0, 1, 1, 0)
	if n := b.Reclaim(1); n != 1 {
		t.Fatalf("Reclaim(1)=%d, want 1", n)
	}
	n, err := b.Rollover(2)
	if err != nil || n != 3 {
		t.Fatalf("Rollover(2) fenced=%d err=%v, want 3", n, err)
	}
	for _, id := range []uint64{a1, a2, b1} {
		tv, err := b.TicketView(id)
		if err != nil || tv.Active || !tv.Fenced {
			t.Fatalf("ticket %d after rollover: %+v err=%v", id, tv, err)
		}
	}
	if tv, _ := b.TicketView(lapsed); tv.Fenced || !tv.Lapsed {
		t.Fatalf("lapsed ticket changed by rollover: %+v", tv)
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Fenced != 3 ||
		s.Rollovers != 1 || s.Epoch != 2 || s.Lapsed != 1 {
		t.Fatalf("stats after rollover: %+v", s)
	}
	if _, err := b.Issue("a", 1, 1, 10, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("old epoch after rollover: got %v", err)
	}
	mustIssue(t, b, "a", 2, 5, 10, 0)
	mustIssue(t, b, "b", 2, 5, 10, 0)
	if s := b.Stats(); s.GlobalUsed != 10 || s.ActiveTickets != 2 {
		t.Fatalf("stats after new epoch issue: %+v", s)
	}
	if n, err := b.Rollover(3); err != nil || n != 2 {
		t.Fatalf("second Rollover fenced=%d err=%v, want 2", n, err)
	}
}

func TestRolloverMonotonic(t *testing.T) {
	b := newBoard(t, baseConfig())
	if n, err := b.Rollover(3); err != nil || n != 0 {
		t.Fatalf("first Rollover fenced=%d err=%v", n, err)
	}
	if _, err := b.Rollover(3); !errors.Is(err, impl.ErrEpochRegress) {
		t.Fatalf("same epoch: got %v", err)
	}
	if _, err := b.Rollover(1); !errors.Is(err, impl.ErrEpochRegress) {
		t.Fatalf("older epoch: got %v", err)
	}
	if _, err := b.Rollover(0); !errors.Is(err, impl.ErrEpochRegress) {
		t.Fatalf("zero epoch: got %v", err)
	}
	if s := b.Stats(); s.Epoch != 3 || s.Rollovers != 1 {
		t.Fatalf("stats after regressions: %+v", s)
	}
	mustOpen(t, b, "q", 10)
	old := mustIssue(t, b, "q", 3, 2, 100, 0)
	if n, err := b.Rollover(4); err != nil || n != 1 {
		t.Fatalf("Rollover(4) fenced=%d err=%v", n, err)
	}
	if tv, _ := b.TicketView(old); tv.Active || !tv.Fenced {
		t.Fatalf("old ticket after Rollover(4): %+v", tv)
	}
	if _, err := b.Rollover(4); !errors.Is(err, impl.ErrEpochRegress) {
		t.Fatalf("reused epoch: got %v", err)
	}
	mustIssue(t, b, "q", 4, 1, 10, 0)
	if s := b.Stats(); s.Epoch != 4 || s.Rollovers != 2 {
		t.Fatalf("final stats: %+v", s)
	}
}

func TestRolloverRefillExact(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 10
	cfg.MaxTickets = 20
	b := newBoard(t, cfg)
	mustOpen(t, b, "a", 10)
	mustOpen(t, b, "b", 10)
	oldA := mustIssue(t, b, "a", 0, 4, 100, 0)
	oldB := mustIssue(t, b, "b", 0, 6, 100, 0)
	if n, err := b.Rollover(1); err != nil || n != 2 {
		t.Fatalf("Rollover fenced=%d err=%v, want 2", n, err)
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Fenced != 2 {
		t.Fatalf("stats after rollover: %+v", s)
	}
	if qv, _ := b.QueueView("a"); qv.Used != 0 || qv.Active != 0 {
		t.Fatalf("queue a not refunded: %+v", qv)
	}
	if qv, _ := b.QueueView("b"); qv.Used != 0 || qv.Active != 0 {
		t.Fatalf("queue b not refunded: %+v", qv)
	}
	for i := 0; i < 6; i++ {
		mustIssue(t, b, "a", 1, 1, 100, 0)
	}
	for i := 0; i < 4; i++ {
		mustIssue(t, b, "b", 1, 1, 100, 0)
	}
	if _, err := b.Issue("a", 1, 1, 100, 0); !errors.Is(err, impl.ErrGlobalQuota) {
		t.Fatalf("refill over budget: got %v", err)
	}
	if s := b.Stats(); s.GlobalUsed != 10 || s.ActiveTickets != 10 || s.Epoch != 1 ||
		s.Issued != 12 || s.Rejected != 1 {
		t.Fatalf("stats after exact refill: %+v", s)
	}
	if sumUsed(t, b, []string{"a", "b"}) != 10 {
		t.Fatalf("queue usage after refill: a=%d b=%d", sumUsed(t, b, []string{"a"}), sumUsed(t, b, []string{"b"}))
	}
	for _, id := range []uint64{oldA, oldB} {
		if tv, _ := b.TicketView(id); tv.Active || !tv.Fenced {
			t.Fatalf("old ticket %d after refill: %+v", id, tv)
		}
	}
}

func TestConcurrent256GlobalExactness(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 256
	cfg.MaxTickets = 512
	cfg.MaxQueues = 16
	b := newBoard(t, cfg)
	names := []string{"q0", "q1", "q2", "q3", "q4", "q5", "q6", "q7"}
	for _, name := range names {
		mustOpen(t, b, name, 256)
	}
	var ok, failed int64
	var wg sync.WaitGroup
	for i := 0; i < 256; i++ {
		name := names[i%len(names)]
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := b.Issue(name, 0, 1, 1000, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&failed, 1)
			}
		}(name)
	}
	wg.Wait()
	if ok != 256 || failed != 0 {
		t.Fatalf("ok=%d failed=%d, want 256/0", ok, failed)
	}
	s := b.Stats()
	if s.Issued != 256 || s.GlobalUsed != 256 || s.ActiveTickets != 256 || s.Rejected != 0 {
		t.Fatalf("stats after 256-way fill: %+v", s)
	}
	if sumUsed(t, b, names) != 256 || sumActive(t, b, names) != 256 {
		t.Fatalf("per-queue totals after 256-way fill: used=%d active=%d", sumUsed(t, b, names), sumActive(t, b, names))
	}
	for _, name := range names {
		qv, _ := b.QueueView(name)
		if qv.Used != 32 || qv.Active != 32 {
			t.Fatalf("queue %s expected 32 slots, got %+v", name, qv)
		}
	}
	var closed int64
	var closeWG sync.WaitGroup
	ids := make([]uint64, 0, 256)
	for _, name := range names {
		tickets, err := b.QueueTickets(name)
		if err != nil {
			t.Fatalf("QueueTickets(%q): %v", name, err)
		}
		for _, tv := range tickets {
			ids = append(ids, tv.ID)
		}
	}
	if len(ids) != 256 {
		t.Fatalf("collected %d ticket ids, want 256", len(ids))
	}
	for _, id := range ids {
		closeWG.Add(1)
		go func(id uint64) {
			defer closeWG.Done()
			if err := b.Close(id); err == nil {
				atomic.AddInt64(&closed, 1)
			}
		}(id)
	}
	closeWG.Wait()
	if closed != 256 {
		t.Fatalf("closed=%d, want 256", closed)
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Closed != 256 {
		t.Fatalf("stats after 256-way close: %+v", s)
	}
	if sumUsed(t, b, names) != 0 {
		t.Fatalf("per-queue usage after close: %d", sumUsed(t, b, names))
	}
}

func TestConcurrent512MixedQuotaAndFence(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 512
	cfg.MaxTickets = 1024
	cfg.MaxQueues = 32
	b := newBoard(t, cfg)
	names := make([]string, 16)
	for i := range names {
		names[i] = "q" + string(rune('a'+i))
		mustOpen(t, b, names[i], 64)
	}
	var ok, quota, other int64
	var wg sync.WaitGroup
	for i := 0; i < 512; i++ {
		name := names[i%len(names)]
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := b.Issue(name, 0, 1, 1000, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else if errors.Is(err, impl.ErrGlobalQuota) {
				atomic.AddInt64(&quota, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}(name)
	}
	wg.Wait()
	if ok != 512 || quota != 0 || other != 0 {
		t.Fatalf("first round ok=%d quota=%d other=%d, want 512/0/0", ok, quota, other)
	}
	if s := b.Stats(); s.GlobalUsed != 512 || s.ActiveTickets != 512 {
		t.Fatalf("stats after first 512-way round: %+v", s)
	}
	for _, name := range names {
		qv, _ := b.QueueView(name)
		if qv.Used != 32 || qv.Active != 32 {
			t.Fatalf("queue %s after first round: %+v", name, qv)
		}
	}
	ok, quota, other = 0, 0, 0
	for i := 0; i < 512; i++ {
		name := names[i%len(names)]
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := b.Issue(name, 0, 1, 1000, 2); err == nil {
				atomic.AddInt64(&ok, 1)
			} else if errors.Is(err, impl.ErrGlobalQuota) {
				atomic.AddInt64(&quota, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}(name)
	}
	wg.Wait()
	if ok != 0 || quota != 512 || other != 0 {
		t.Fatalf("second round ok=%d quota=%d other=%d, want 0/512/0", ok, quota, other)
	}
	n, err := b.Rollover(1)
	if err != nil || n != 512 {
		t.Fatalf("Rollover fenced=%d err=%v, want 512", n, err)
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Fenced != 512 {
		t.Fatalf("stats after 512-way fence: %+v", s)
	}
	ok, quota, other = 0, 0, 0
	for i := 0; i < 512; i++ {
		name := names[i%len(names)]
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := b.Issue(name, 1, 1, 1000, 3); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}(name)
	}
	wg.Wait()
	if ok != 512 || other != 0 {
		t.Fatalf("third round ok=%d other=%d, want 512/0", ok, other)
	}
	if s := b.Stats(); s.GlobalUsed != 512 || s.ActiveTickets != 512 || s.Epoch != 1 {
		t.Fatalf("stats after 512-way refill: %+v", s)
	}
	if _, err := b.Issue(names[0], 0, 1, 1000, 4); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("stale epoch after 512-way refill: got %v", err)
	}
}

func TestLatencyP99Under512Load(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxQueues = 64
	cfg.GlobalSlots = 1 << 20
	cfg.MaxTickets = 1 << 20
	b := newBoard(t, cfg)
	const queueCount = 32
	names := make([]string, queueCount)
	for i := range names {
		names[i] = "lat" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		mustOpen(t, b, names[i], 1<<20)
	}
	const prefill = 2048
	for i := 0; i < prefill; i++ {
		mustIssue(t, b, names[i%queueCount], 0, 1, 1<<20, 1)
	}
	const workers = 512
	const iters = 64
	const warm = 8
	issueSamples := make([]time.Duration, workers*iters)
	closeSamples := make([]time.Duration, workers*iters)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			name := names[w%queueCount]
			for i := 0; i < warm; i++ {
				id, err := b.Issue(name, 0, 1, 1<<20, 1)
				if err != nil {
					t.Errorf("warmup issue: %v", err)
					return
				}
				if err := b.Close(id); err != nil {
					t.Errorf("warmup close: %v", err)
					return
				}
			}
			for i := 0; i < iters; i++ {
				start := time.Now()
				id, err := b.Issue(name, 0, 1, 1<<20, 1)
				issueSamples[w*iters+i] = time.Since(start)
				if err != nil {
					t.Errorf("issue under load: %v", err)
					return
				}
				start = time.Now()
				if err := b.Close(id); err != nil {
					t.Errorf("close under load: %v", err)
					return
				}
				closeSamples[w*iters+i] = time.Since(start)
			}
		}(w)
	}
	wg.Wait()
	issueP99 := durationQuantile(issueSamples, 0.99)
	closeP99 := durationQuantile(closeSamples, 0.99)
	if issueP99 > latencyP99Bound {
		t.Fatalf("issue p99 under 512-way load = %v, bound %v", issueP99, latencyP99Bound)
	}
	if closeP99 > latencyP99Bound {
		t.Fatalf("close p99 under 512-way load = %v, bound %v", closeP99, latencyP99Bound)
	}
	s := b.Stats()
	if s.GlobalUsed != prefill || s.ActiveTickets != prefill {
		t.Fatalf("stats after 512-way load: %+v", s)
	}
	if s.Issued != uint64(prefill+workers*(iters+warm)) || s.Closed != uint64(workers*(iters+warm)) {
		t.Fatalf("operation counts after 512-way load: %+v", s)
	}
	if sumUsed(t, b, names) != prefill {
		t.Fatalf("per-queue usage after 512-way load: %d", sumUsed(t, b, names))
	}
}

func TestBlockingBoundWithHeavyObserver(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxQueues = 64
	cfg.GlobalSlots = 1 << 20
	cfg.MaxTickets = 1 << 20
	b := newBoard(t, cfg)
	const heavyCount = 4096
	mustOpen(t, b, "heavy", heavyCount)
	for i := 0; i < heavyCount; i++ {
		mustIssue(t, b, "heavy", 0, 1, 1<<20, 1)
	}
	const queueCount = 31
	names := make([]string, queueCount)
	for i := range names {
		names[i] = "blk" + string(rune('a'+i)) + "x"
		mustOpen(t, b, names[i], 1<<20)
	}
	const workers = 512
	const iters = 24
	samples := make([]time.Duration, workers*iters)
	stop := make(chan struct{})
	observerErr := make(chan error, 1)
	ready := make(chan struct{}, 1)
	var snapshots int64
	var observerWG sync.WaitGroup
	observerWG.Add(1)
	go func() {
		defer observerWG.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			views, err := b.QueueTickets("heavy")
			if err != nil {
				observerErr <- err
				return
			}
			if len(views) != heavyCount {
				observerErr <- errors.New("heavy queue snapshot changed shape")
				return
			}
			atomic.AddInt64(&snapshots, 1)
			select {
			case ready <- struct{}{}:
			default:
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("heavy observer did not complete a snapshot")
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			name := names[w%queueCount]
			for i := 0; i < iters; i++ {
				start := time.Now()
				id, err := b.Issue(name, 0, 1, 1<<20, 1)
				if err == nil {
					err = b.Close(id)
				}
				samples[w*iters+i] = time.Since(start)
				if err != nil {
					t.Errorf("worker under heavy observer: %v", err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(stop)
	observerWG.Wait()
	select {
	case err := <-observerErr:
		t.Fatalf("heavy observer failed: %v", err)
	default:
	}
	if atomic.LoadInt64(&snapshots) < 2 {
		t.Fatalf("observer completed %d snapshots, want at least 2", snapshots)
	}
	workerP99 := durationQuantile(samples, 0.99)
	if workerP99 > blockingP99Bound {
		t.Fatalf("issue+close p99 while a busy queue is snapshotted = %v, bound %v", workerP99, blockingP99Bound)
	}
	heavy, err := b.QueueView("heavy")
	if err != nil || heavy.Used != heavyCount || heavy.Active != heavyCount {
		t.Fatalf("heavy queue changed: %+v err=%v", heavy, err)
	}
	if s := b.Stats(); s.GlobalUsed != heavyCount || s.ActiveTickets != heavyCount {
		t.Fatalf("stats after blocking probe: %+v", s)
	}
	if sumUsed(t, b, names) != 0 {
		t.Fatalf("worker queues not drained: %d", sumUsed(t, b, names))
	}
}

func TestConcurrentIssueCloseConservation(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 4096
	cfg.MaxTickets = 4096
	b := newBoard(t, cfg)
	names := []string{"c0", "c1", "c2", "c3", "c4", "c5", "c6", "c7"}
	for _, name := range names {
		mustOpen(t, b, name, 1024)
	}
	var issued, closed, doubleClosed, unexpected int64
	seen := sync.Map{}
	var wg sync.WaitGroup
	const workers = 256
	const iters = 80
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			name := names[w%len(names)]
			for i := 0; i < iters; i++ {
				weight := int64(1 + (w+i)%3)
				id, err := b.Issue(name, 0, weight, 1<<20, uint64(i))
				if err != nil {
					return
				}
				if _, loaded := seen.LoadOrStore(id, struct{}{}); loaded {
					atomic.AddInt64(&unexpected, 1)
				}
				atomic.AddInt64(&issued, 1)
				if err := b.Close(id); err != nil {
					atomic.AddInt64(&unexpected, 1)
					return
				}
				atomic.AddInt64(&closed, 1)
				if i%7 == 0 {
					if err := b.Close(id); errors.Is(err, impl.ErrTicketClosed) {
						atomic.AddInt64(&doubleClosed, 1)
					} else {
						atomic.AddInt64(&unexpected, 1)
					}
				}
			}
		}(w)
	}
	wg.Wait()
	if unexpected != 0 {
		t.Fatalf("unexpected failures=%d", unexpected)
	}
	if issued != workers*iters || closed != issued {
		t.Fatalf("issued=%d closed=%d, want %d", issued, closed, workers*iters)
	}
	s := b.Stats()
	if s.GlobalUsed != 0 || s.ActiveTickets != 0 || s.Issued != uint64(issued) ||
		s.Closed != uint64(closed) || s.Rejected != 0 {
		t.Fatalf("stats after churn: %+v", s)
	}
	if sumUsed(t, b, names) != 0 || sumActive(t, b, names) != 0 {
		t.Fatalf("queue totals after churn: used=%d active=%d", sumUsed(t, b, names), sumActive(t, b, names))
	}
	if doubleClosed != int64(workers*((iters+6)/7)) {
		t.Fatalf("double-close count=%d", doubleClosed)
	}
}

func TestRandomLeaseChurnInvariants(t *testing.T) {
	cfg := baseConfig()
	cfg.MaxQueues = 12
	cfg.MaxTickets = 2048
	cfg.GlobalSlots = 512
	cfg.MaxWeight = 64
	cfg.MaxTTL = 1 << 20
	b := newBoard(t, cfg)
	names := []string{"r0", "r1", "r2", "r3", "r4", "r5", "r6", "r7"}
	for _, name := range names {
		mustOpen(t, b, name, 128)
	}
	rnd := rand.New(rand.NewSource(20261209))
	live := make(map[uint64]struct{})
	now := uint64(0)
	checkInvariants := func(step int) {
		s := b.Stats()
		if s.GlobalUsed < 0 || s.GlobalUsed > cfg.GlobalSlots {
			t.Fatalf("step %d: global used out of range: %d", step, s.GlobalUsed)
		}
		if s.ActiveTickets < 0 || s.ActiveTickets > cfg.MaxTickets {
			t.Fatalf("step %d: active tickets out of range: %d", step, s.ActiveTickets)
		}
		var used int64
		var active int
		for _, name := range names {
			qv, err := b.QueueView(name)
			if err != nil {
				t.Fatalf("step %d: QueueView(%q): %v", step, name, err)
			}
			if qv.Used < 0 || qv.Used > qv.Capacity {
				t.Fatalf("step %d: queue %s used=%d cap=%d", step, name, qv.Used, qv.Capacity)
			}
			tickets, err := b.QueueTickets(name)
			if err != nil || len(tickets) != qv.Active {
				t.Fatalf("step %d: queue %s tickets=%d active=%d err=%v", step, name, len(tickets), qv.Active, err)
			}
			for _, tv := range tickets {
				if !tv.Active {
					t.Fatalf("step %d: inactive ticket %d in queue %s", step, tv.ID, name)
				}
			}
			used += qv.Used
			active += qv.Active
		}
		if used != s.GlobalUsed || active != s.ActiveTickets {
			t.Fatalf("step %d: drift used=%d global=%d active=%d global=%d",
				step, used, s.GlobalUsed, active, s.ActiveTickets)
		}
	}
	for step := 0; step < 600; step++ {
		now += uint64(rnd.Intn(3))
		epoch := b.Stats().Epoch
		switch action := rnd.Intn(100); {
		case action < 45:
			name := names[rnd.Intn(len(names))]
			weight := int64(1 + rnd.Intn(5))
			ttl := uint64(1 + rnd.Intn(40))
			want := epoch
			if epoch > 0 && rnd.Intn(10) == 0 {
				want = epoch - 1
			}
			id, err := b.Issue(name, want, weight, ttl, now)
			if err == nil {
				if _, dup := live[id]; dup {
					t.Fatalf("step %d: duplicate id %d", step, id)
				}
				live[id] = struct{}{}
			} else if !errors.Is(err, impl.ErrGlobalQuota) && !errors.Is(err, impl.ErrQueueQuota) &&
				!errors.Is(err, impl.ErrTicketTableFull) && !errors.Is(err, impl.ErrEpochStale) {
				t.Fatalf("step %d: unexpected issue error: %v", step, err)
			}
		case action < 65:
			ids := make([]uint64, 0, len(live))
			for id := range live {
				ids = append(ids, id)
			}
			if len(ids) > 0 {
				id := ids[rnd.Intn(len(ids))]
				ttl := uint64(1 + rnd.Intn(40))
				err := b.Extend(id, epoch, ttl, now)
				if err == nil {
					continue
				}
				if errors.Is(err, impl.ErrTicketLapsed) {
					delete(live, id)
					continue
				}
				if errors.Is(err, impl.ErrTicketMissing) {
					delete(live, id)
					continue
				}
				t.Fatalf("step %d: unexpected extend error: %v", step, err)
			}
		case action < 85:
			ids := make([]uint64, 0, len(live))
			for id := range live {
				ids = append(ids, id)
			}
			if len(ids) > 0 {
				id := ids[rnd.Intn(len(ids))]
				if err := b.Close(id); err == nil {
					delete(live, id)
				}
			}
		case action < 92:
			b.Reclaim(now)
			for id := range live {
				tv, err := b.TicketView(id)
				if err != nil || !tv.Active {
					delete(live, id)
				}
			}
		default:
			if rnd.Intn(3) == 0 && step > 0 {
				fenced, err := b.Rollover(epoch + 1)
				if err != nil {
					t.Fatalf("step %d: rollover: %v", step, err)
				}
				if fenced != len(live) {
					t.Fatalf("step %d: fenced=%d live=%d", step, fenced, len(live))
				}
				live = make(map[uint64]struct{})
			}
		}
		if step%25 == 24 {
			checkInvariants(step)
		}
	}
	checkInvariants(600)
	for id := range live {
		if err := b.Close(id); err != nil {
			tv, verr := b.TicketView(id)
			if verr != nil || tv.Active {
				t.Fatalf("closing live ticket %d: %v", id, err)
			}
		}
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 {
		t.Fatalf("final stats not drained: %+v", s)
	}
	if sumUsed(t, b, names) != 0 || sumActive(t, b, names) != 0 {
		t.Fatalf("final queue totals: used=%d active=%d", sumUsed(t, b, names), sumActive(t, b, names))
	}
}

type modelTicket struct {
	id       uint64
	queue    string
	epoch    uint64
	weight   int64
	deadline uint64
	state    int32
}

const (
	modelActive int32 = iota
	modelClosed
	modelLapsed
	modelFenced
)

type modelQueue struct {
	capacity int64
	used     int64
	tickets  map[uint64]*modelTicket
}

type modelBoard struct {
	cfg       impl.Config
	queues    map[string]*modelQueue
	order     []string
	tickets   map[uint64]*modelTicket
	nextID    uint64
	epoch     uint64
	used      int64
	active    int
	issued    uint64
	closed    uint64
	lapsed    uint64
	fenced    uint64
	rollovers uint64
	rejected  uint64
}

func newModelBoard(cfg impl.Config) *modelBoard {
	return &modelBoard{
		cfg:     cfg,
		queues:  make(map[string]*modelQueue),
		tickets: make(map[uint64]*modelTicket),
	}
}

func (m *modelBoard) OpenQueue(name string, capacity int64) error {
	if name == "" || capacity <= 0 || capacity > m.cfg.GlobalSlots {
		return impl.ErrBadConfig
	}
	if _, ok := m.queues[name]; ok {
		return impl.ErrQueueExists
	}
	if len(m.order) >= m.cfg.MaxQueues {
		return impl.ErrQueueTableFull
	}
	m.order = append(m.order, name)
	m.queues[name] = &modelQueue{capacity: capacity, tickets: make(map[uint64]*modelTicket)}
	return nil
}

func (m *modelBoard) Issue(queue string, epoch uint64, weight int64, ttl uint64, now uint64) (uint64, error) {
	q, ok := m.queues[queue]
	if !ok {
		m.rejected++
		return 0, impl.ErrQueueMissing
	}
	if epoch != m.epoch {
		m.rejected++
		return 0, impl.ErrEpochStale
	}
	if weight <= 0 || weight > m.cfg.MaxWeight || ttl == 0 || ttl > m.cfg.MaxTTL ||
		now > math.MaxUint64-ttl {
		m.rejected++
		return 0, impl.ErrBadRequest
	}
	if weight > q.capacity-q.used {
		m.rejected++
		return 0, impl.ErrQueueQuota
	}
	if m.active >= m.cfg.MaxTickets {
		m.rejected++
		return 0, impl.ErrTicketTableFull
	}
	if weight > m.cfg.GlobalSlots-m.used {
		m.rejected++
		return 0, impl.ErrGlobalQuota
	}
	m.nextID++
	id := m.nextID
	t := &modelTicket{id: id, queue: queue, epoch: epoch, weight: weight, deadline: now + ttl, state: modelActive}
	q.tickets[id] = t
	q.used += weight
	m.used += weight
	m.active++
	m.tickets[id] = t
	m.issued++
	return id, nil
}

func (m *modelBoard) Extend(id uint64, epoch uint64, ttl uint64, now uint64) error {
	t, ok := m.tickets[id]
	if !ok {
		return impl.ErrTicketMissing
	}
	if epoch != m.epoch {
		return impl.ErrEpochStale
	}
	if ttl == 0 || ttl > m.cfg.MaxTTL || now > math.MaxUint64-ttl {
		return impl.ErrBadRequest
	}
	if m.epoch != t.epoch || epoch != t.epoch {
		return impl.ErrEpochStale
	}
	switch t.state {
	case modelClosed:
		return impl.ErrTicketClosed
	case modelLapsed:
		return impl.ErrTicketLapsed
	case modelFenced:
		return impl.ErrEpochStale
	}
	if t.deadline <= now {
		m.release(t, modelLapsed)
		m.lapsed++
		return impl.ErrTicketLapsed
	}
	t.deadline = now + ttl
	return nil
}

func (m *modelBoard) Close(id uint64) error {
	t, ok := m.tickets[id]
	if !ok {
		return impl.ErrTicketMissing
	}
	if t.state != modelActive {
		return impl.ErrTicketClosed
	}
	m.release(t, modelClosed)
	m.closed++
	return nil
}

func (m *modelBoard) release(t *modelTicket, state int32) {
	q := m.queues[t.queue]
	delete(q.tickets, t.id)
	q.used -= t.weight
	m.used -= t.weight
	m.active--
	t.state = state
}

func (m *modelBoard) Reclaim(now uint64) int {
	n := 0
	for _, name := range m.order {
		q := m.queues[name]
		for _, t := range q.tickets {
			if t.deadline <= now {
				m.release(t, modelLapsed)
				m.lapsed++
				n++
			}
		}
	}
	return n
}

func (m *modelBoard) Rollover(epoch uint64) (int, error) {
	if epoch <= m.epoch {
		return 0, impl.ErrEpochRegress
	}
	m.epoch = epoch
	n := 0
	for _, name := range m.order {
		q := m.queues[name]
		for _, t := range q.tickets {
			if t.epoch >= epoch {
				continue
			}
			m.release(t, modelFenced)
			m.fenced++
			n++
		}
	}
	m.rollovers++
	return n, nil
}

func (m *modelBoard) stats() impl.BoardStats {
	return impl.BoardStats{
		Queues:        len(m.order),
		ActiveTickets: m.active,
		GlobalUsed:    m.used,
		GlobalSlots:   m.cfg.GlobalSlots,
		Epoch:         m.epoch,
		Issued:        m.issued,
		Closed:        m.closed,
		Lapsed:        m.lapsed,
		Fenced:        m.fenced,
		Rollovers:     m.rollovers,
		Rejected:      m.rejected,
	}
}

func (m *modelBoard) queueView(name string) (impl.QueueView, error) {
	q, ok := m.queues[name]
	if !ok {
		return impl.QueueView{}, impl.ErrQueueMissing
	}
	return impl.QueueView{Name: name, Capacity: q.capacity, Used: q.used, Active: len(q.tickets)}, nil
}

func compareWithModel(t *testing.T, b *impl.QuotaBoard, m *modelBoard, step int) {
	t.Helper()
	if got, want := b.Stats(), m.stats(); got != want {
		t.Fatalf("step %d: stats mismatch\n got %+v\nwant %+v", step, got, want)
	}
	for _, name := range m.order {
		got, err := b.QueueView(name)
		if err != nil {
			t.Fatalf("step %d: QueueView(%q): %v", step, name, err)
		}
		want, _ := m.queueView(name)
		if got != want {
			t.Fatalf("step %d: queue %s mismatch got=%+v want=%+v", step, name, got, want)
		}
		tickets, err := b.QueueTickets(name)
		if err != nil || len(tickets) != want.Active {
			t.Fatalf("step %d: queue %s tickets=%d active=%d err=%v", step, name, len(tickets), want.Active, err)
		}
	}
}

func runDifferential(t *testing.T, seed int64, steps int, epochHeavy bool) {
	t.Helper()
	cfg := baseConfig()
	cfg.MaxQueues = 6
	cfg.MaxTickets = 24
	cfg.GlobalSlots = 48
	cfg.MaxWeight = 64
	cfg.MaxTTL = 1024
	b := newBoard(t, cfg)
	m := newModelBoard(cfg)
	names := []string{"d0", "d1", "d2", "d3", "d4"}
	for _, name := range names {
		if err := b.OpenQueue(name, 24); err != nil {
			t.Fatalf("OpenQueue(%q): %v", name, err)
		}
		if err := m.OpenQueue(name, 24); err != nil {
			t.Fatalf("model OpenQueue(%q): %v", name, err)
		}
	}
	rnd := rand.New(rand.NewSource(seed))
	epoch := uint64(0)
	for step := 0; step < steps; step++ {
		action := rnd.Intn(100)
		switch {
		case action < 8:
			pool := append(append([]string{}, names...), "d5", "d6")
			name := pool[rnd.Intn(len(pool))]
			capacity := int64(1 + rnd.Intn(24))
			gotErr := b.OpenQueue(name, capacity)
			wantErr := m.OpenQueue(name, capacity)
			if !errors.Is(gotErr, wantErr) && gotErr != wantErr {
				t.Fatalf("step %d: OpenQueue(%q,%d) got %v want %v", step, name, capacity, gotErr, wantErr)
			}
		case action < 48:
			name := names[rnd.Intn(len(names))]
			if rnd.Intn(8) == 0 {
				name = "ghost"
			}
			epochPick := epoch
			switch rnd.Intn(4) {
			case 0:
				if epoch > 0 {
					epochPick = epoch - 1
				}
			case 1:
				epochPick = epoch + 1
			}
			weights := []int64{-2, 0, 1, 2, 3, 7, 64, 65}
			weight := weights[rnd.Intn(len(weights))]
			ttls := []uint64{0, 1, 7, 1000, 1025}
			ttl := ttls[rnd.Intn(len(ttls))]
			now := uint64(rnd.Intn(2000))
			gotID, gotErr := b.Issue(name, epochPick, weight, ttl, now)
			wantID, wantErr := m.Issue(name, epochPick, weight, ttl, now)
			if gotID != wantID || (gotErr == nil) != (wantErr == nil) {
				t.Fatalf("step %d: Issue(%q,%d,%d,%d,%d) got (%d,%v) want (%d,%v)",
					step, name, epochPick, weight, ttl, now, gotID, gotErr, wantID, wantErr)
			}
			if gotErr != nil && !errors.Is(gotErr, wantErr) {
				t.Fatalf("step %d: Issue error got %v want %v", step, gotErr, wantErr)
			}
		case action < 63:
			id := uint64(rnd.Intn(int(m.nextID) + 3))
			epochPick := epoch
			if rnd.Intn(3) == 0 && epoch > 0 {
				epochPick = epoch - 1
			}
			ttl := uint64(rnd.Intn(3) * 400)
			now := uint64(rnd.Intn(2000))
			gotErr := b.Extend(id, epochPick, ttl, now)
			wantErr := m.Extend(id, epochPick, ttl, now)
			if (gotErr == nil) != (wantErr == nil) || (gotErr != nil && !errors.Is(gotErr, wantErr)) {
				t.Fatalf("step %d: Extend(%d,%d,%d,%d) got %v want %v", step, id, epochPick, ttl, now, gotErr, wantErr)
			}
		case action < 83:
			id := uint64(rnd.Intn(int(m.nextID) + 3))
			gotErr := b.Close(id)
			wantErr := m.Close(id)
			if (gotErr == nil) != (wantErr == nil) || (gotErr != nil && !errors.Is(gotErr, wantErr)) {
				t.Fatalf("step %d: Close(%d) got %v want %v", step, id, gotErr, wantErr)
			}
		case action < 93:
			now := uint64(rnd.Intn(2500))
			gotN := b.Reclaim(now)
			wantN := m.Reclaim(now)
			if gotN != wantN {
				t.Fatalf("step %d: Reclaim(%d)=%d want %d", step, now, gotN, wantN)
			}
		default:
			target := epoch + 1
			if !epochHeavy && rnd.Intn(4) == 0 && epoch > 0 {
				target = epoch - 1
			}
			gotN, gotErr := b.Rollover(target)
			wantN, wantErr := m.Rollover(target)
			if gotN != wantN || (gotErr == nil) != (wantErr == nil) || (gotErr != nil && !errors.Is(gotErr, wantErr)) {
				t.Fatalf("step %d: Rollover(%d) got (%d,%v) want (%d,%v)", step, target, gotN, gotErr, wantN, wantErr)
			}
			if gotErr == nil {
				epoch = target
			}
		}
		compareWithModel(t, b, m, step)
	}
	for _, name := range m.order {
		tickets, err := b.QueueTickets(name)
		if err != nil {
			t.Fatalf("final QueueTickets(%q): %v", name, err)
		}
		for _, tv := range tickets {
			if err := b.Close(tv.ID); err != nil {
				t.Fatalf("final Close(%d): %v", tv.ID, err)
			}
		}
	}
	if s := b.Stats(); s.GlobalUsed != 0 || s.ActiveTickets != 0 {
		t.Fatalf("final stats not drained: %+v", s)
	}
}

func TestRandomCrossQueueDifferential(t *testing.T) {
	runDifferential(t, 778899, 500, false)
}

func TestRandomEpochDifferential(t *testing.T) {
	runDifferential(t, 13579, 400, true)
}

func TestTrapEpochAndGlobalExactSameRound(t *testing.T) {
	cfg := baseConfig()
	cfg.GlobalSlots = 256
	cfg.MaxTickets = 512
	cfg.MaxQueues = 16
	b := newBoard(t, cfg)
	names := []string{"t0", "t1", "t2", "t3"}
	for _, name := range names {
		mustOpen(t, b, name, 256)
	}
	if n, err := b.Rollover(2); err != nil || n != 0 {
		t.Fatalf("Rollover(2) fenced=%d err=%v", n, err)
	}
	var newOK, newQuota, newOther int64
	var oldOK, oldStale, oldOther int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		name := names[i%len(names)]
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := b.Issue(name, 1, 1, 1000, 1); err == nil {
				atomic.AddInt64(&oldOK, 1)
			} else if errors.Is(err, impl.ErrEpochStale) {
				atomic.AddInt64(&oldStale, 1)
			} else {
				atomic.AddInt64(&oldOther, 1)
			}
		}(name)
	}
	for i := 0; i < 512; i++ {
		name := names[i%len(names)]
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			if _, err := b.Issue(name, 2, 1, 1000, 1); err == nil {
				atomic.AddInt64(&newOK, 1)
			} else if errors.Is(err, impl.ErrGlobalQuota) {
				atomic.AddInt64(&newQuota, 1)
			} else {
				atomic.AddInt64(&newOther, 1)
			}
		}(name)
	}
	wg.Wait()
	if oldOK != 0 || oldStale != 128 || oldOther != 0 {
		t.Fatalf("old epoch round: ok=%d stale=%d other=%d", oldOK, oldStale, oldOther)
	}
	if newOK != 256 || newQuota != 256 || newOther != 0 {
		t.Fatalf("new epoch round: ok=%d quota=%d other=%d", newOK, newQuota, newOther)
	}
	s := b.Stats()
	if s.GlobalUsed != 256 || s.ActiveTickets != 256 || s.Issued != 256 ||
		s.Rejected != 384 || s.Epoch != 2 {
		t.Fatalf("stats after trap round: %+v", s)
	}
	if sumUsed(t, b, names) != 256 || sumActive(t, b, names) != 256 {
		t.Fatalf("queue totals after trap round: used=%d active=%d", sumUsed(t, b, names), sumActive(t, b, names))
	}
	for _, name := range names {
		tickets, err := b.QueueTickets(name)
		if err != nil {
			t.Fatalf("QueueTickets(%q): %v", name, err)
		}
		for _, tv := range tickets {
			if tv.Epoch != 2 || !tv.Active {
				t.Fatalf("ticket after trap round: %+v", tv)
			}
		}
	}
}
