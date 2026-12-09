package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch58-go-hell-lease-07"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxTasks:      128,
		MaxLeases:     128,
		MaxPriority:   10,
		MaxTTL:        1 << 20,
		AgingInterval: 1 << 30,
		AgingStep:     1,
	}
}

func newTestScheduler(t *testing.T, cfg impl.Config) *impl.Scheduler {
	t.Helper()
	s, err := impl.NewScheduler(cfg)
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	if s == nil {
		t.Fatal("NewScheduler returned nil")
	}
	return s
}

func mustSubmit(t *testing.T, s *impl.Scheduler, name string, priority int, now uint64) uint64 {
	t.Helper()
	id, err := s.Submit(name, priority, now)
	if err != nil {
		t.Fatalf("Submit(%q, %d, %d) failed: %v", name, priority, now, err)
	}
	return id
}

func mustClaim(t *testing.T, s *impl.Scheduler, worker string, now, ttl uint64) impl.LeaseView {
	t.Helper()
	v, err := s.Claim(worker, now, ttl)
	if err != nil {
		t.Fatalf("Claim(%q, %d, %d) failed: %v", worker, now, ttl, err)
	}
	return v
}

func decodeSnapshot(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	return raw
}

func encodeSnapshot(t *testing.T, raw map[string]interface{}) []byte {
	t.Helper()
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("encode snapshot: %v", err)
	}
	return data
}

func TestNewSchedulerRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxTasks: 1, MaxLeases: 1, MaxPriority: 1, MaxTTL: 1, AgingInterval: 0, AgingStep: 1},
		{MaxTasks: 1, MaxLeases: 1, MaxPriority: 1, MaxTTL: 1, AgingInterval: 1, AgingStep: 0},
		{MaxTasks: -1, MaxLeases: 1, MaxPriority: 1, MaxTTL: 1, AgingInterval: 1, AgingStep: 1},
		{MaxTasks: 1, MaxLeases: 0, MaxPriority: 1, MaxTTL: 1, AgingInterval: 1, AgingStep: 1},
		{MaxTasks: 1, MaxLeases: 1, MaxPriority: 0, MaxTTL: 1, AgingInterval: 1, AgingStep: 1},
		{MaxTasks: 1, MaxLeases: 1, MaxPriority: -3, MaxTTL: 1, AgingInterval: 1, AgingStep: 1},
		{MaxTasks: 1, MaxLeases: 1, MaxPriority: 1, MaxTTL: 0, AgingInterval: 1, AgingStep: 1},
	}
	for i, cfg := range cases {
		if _, err := impl.NewScheduler(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
	s := newTestScheduler(t, testConfig())
	if s == nil {
		t.Fatal("valid config produced nil scheduler")
	}
}

func TestSubmitRejectsEmptyNameAndBadPriority(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	if _, err := s.Submit("", 1, 0); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("empty name: got %v", err)
	}
	if _, err := s.Submit("neg", -1, 0); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("negative priority: got %v", err)
	}
	if _, err := s.Submit("over", 11, 0); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("priority above max: got %v", err)
	}
	id, err := s.Submit("max", 10, 0)
	if err != nil {
		t.Fatalf("max priority rejected: %v", err)
	}
	view, err := s.Task(id)
	if err != nil || !view.Pending || view.Priority != 10 {
		t.Fatalf("task view: %+v err=%v", view, err)
	}
	st := s.Stats()
	if st.Pending != 1 || st.Submitted != 1 || st.Rejected != 3 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestSubmitDuplicateNameRejected(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	first := mustSubmit(t, s, "job", 5, 0)
	if _, err := s.Submit("job", 9, 1); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("duplicate pending: got %v", err)
	}
	lease := mustClaim(t, s, "w", 2, 10)
	if _, err := s.Submit("job", 9, 3); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("duplicate while leased: got %v", err)
	}
	if err := s.Complete(lease.ID, lease.Generation); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	second := mustSubmit(t, s, "job", 7, 4)
	if second == first {
		t.Fatalf("task id %d was reused after completion", second)
	}
	if _, err := s.Task(first); !errors.Is(err, impl.ErrTaskUnknown) {
		t.Fatalf("completed task still visible: %v", err)
	}
	st := s.Stats()
	if st.Submitted != 2 || st.Rejected != 2 || st.Completed != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestSubmitQueueCapacityExhaustion(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTasks = 2
	cfg.MaxLeases = 2
	s := newTestScheduler(t, cfg)
	mustSubmit(t, s, "a", 5, 0)
	mustSubmit(t, s, "b", 1, 0)
	if _, err := s.Submit("c", 5, 1); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("third submit: got %v", err)
	}
	lease := mustClaim(t, s, "w", 2, 10)
	if _, err := s.Submit("c", 5, 3); !errors.Is(err, impl.ErrQueueFull) {
		t.Fatalf("submit with only one free slot: got %v", err)
	}
	if err := s.Complete(lease.ID, lease.Generation); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	mustSubmit(t, s, "c", 3, 4)
	st := s.Stats()
	if st.Tasks != 2 || st.Pending != 2 || st.Submitted != 3 || st.Completed != 1 || st.Rejected != 2 {
		t.Fatalf("stats: %+v", st)
	}
	if v := mustClaim(t, s, "w", 5, 10); v.TaskName != "c" {
		t.Fatalf("expected c first, got %q", v.TaskName)
	}
	if v := mustClaim(t, s, "w", 6, 10); v.TaskName != "b" {
		t.Fatalf("expected b second, got %q", v.TaskName)
	}
}

func TestClaimRejectsNoTaskAndLeaseLimit(t *testing.T) {
	cfg := testConfig()
	cfg.MaxLeases = 1
	s := newTestScheduler(t, cfg)
	if _, err := s.Claim("w", 0, 10); !errors.Is(err, impl.ErrNoTask) {
		t.Fatalf("empty queue: got %v", err)
	}
	mustSubmit(t, s, "a", 5, 0)
	mustSubmit(t, s, "b", 3, 0)
	lease := mustClaim(t, s, "w", 1, 10)
	if lease.TaskName != "a" {
		t.Fatalf("expected a, got %q", lease.TaskName)
	}
	if _, err := s.Claim("w", 2, 10); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("second claim with one slot: got %v", err)
	}
	if err := s.Complete(lease.ID, lease.Generation); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if v := mustClaim(t, s, "w", 3, 10); v.TaskName != "b" {
		t.Fatalf("expected b after completion, got %q", v.TaskName)
	}
	if _, err := s.Claim("w", 4, 10); !errors.Is(err, impl.ErrNoTask) {
		t.Fatalf("drained queue: got %v", err)
	}
	st := s.Stats()
	if st.Claimed != 2 || st.Rejected != 3 || st.ActiveLeases != 1 || st.Pending != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestClaimOrderByPriorityDescending(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	low := mustSubmit(t, s, "low", 1, 0)
	mustSubmit(t, s, "high", 9, 0)
	mustSubmit(t, s, "mid", 5, 0)
	if _, err := s.EffectivePriority(low, 1); err != nil {
		t.Fatalf("EffectivePriority failed: %v", err)
	}
	order := []string{}
	for i := 0; i < 3; i++ {
		order = append(order, mustClaim(t, s, "w", uint64(i+1), 10).TaskName)
	}
	want := []string{"high", "mid", "low"}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("claim order %v, want %v", order, want)
		}
	}
	st := s.Stats()
	if st.Pending != 0 || st.ActiveLeases != 3 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestClaimFIFOTieBreakAndRequeuedTail(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	mustSubmit(t, s, "a", 5, 0)
	mustSubmit(t, s, "b", 5, 1)
	mustSubmit(t, s, "c", 5, 2)
	var third impl.LeaseView
	for _, want := range []string{"a", "b", "c"} {
		v := mustClaim(t, s, "w", 3, 50)
		if v.TaskName != want {
			t.Fatalf("expected FIFO %q, got %q", want, v.TaskName)
		}
		third = v
	}
	if err := s.Recycle(third.ID, third.Generation, 10); err != nil {
		t.Fatalf("Recycle failed: %v", err)
	}
	mustSubmit(t, s, "d", 5, 10)
	if v := mustClaim(t, s, "w", 11, 50); v.TaskName != "c" {
		t.Fatalf("expected recycled c first, got %q", v.TaskName)
	}
	if v := mustClaim(t, s, "w", 12, 50); v.TaskName != "d" {
		t.Fatalf("expected d second, got %q", v.TaskName)
	}
}

func TestAgingPromotesStarvedTask(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPriority = 10
	cfg.AgingInterval = 5
	cfg.AgingStep = 2
	cfg.MaxTasks = 10
	cfg.MaxLeases = 10
	s := newTestScheduler(t, cfg)
	starved := mustSubmit(t, s, "starved", 1, 0)
	fresh := mustSubmit(t, s, "fresh", 4, 10)
	got, err := s.EffectivePriority(starved, 10)
	if err != nil || got != 5 {
		t.Fatalf("starved effective priority=%d err=%v, want 5", got, err)
	}
	got, err = s.EffectivePriority(fresh, 10)
	if err != nil || got != 4 {
		t.Fatalf("fresh effective priority=%d err=%v, want 4", got, err)
	}
	if v := mustClaim(t, s, "w", 10, 10); v.TaskName != "starved" {
		t.Fatalf("expected starved first, got %q", v.TaskName)
	}
	if v := mustClaim(t, s, "w", 11, 10); v.TaskName != "fresh" {
		t.Fatalf("expected fresh second, got %q", v.TaskName)
	}
}

func TestAgingCappedAtMaxPriority(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPriority = 10
	cfg.AgingInterval = 1
	cfg.AgingStep = 4
	s := newTestScheduler(t, cfg)
	old := mustSubmit(t, s, "old", 8, 0)
	top := mustSubmit(t, s, "top", 10, 100)
	got, err := s.EffectivePriority(old, 100)
	if err != nil || got != 10 {
		t.Fatalf("aged old priority=%d err=%v, want capped 10", got, err)
	}
	got, err = s.EffectivePriority(top, 1000000)
	if err != nil || got != 10 {
		t.Fatalf("top priority=%d err=%v, want 10", got, err)
	}
	if v := mustClaim(t, s, "w", 100, 10); v.TaskName != "old" {
		t.Fatalf("expected older tied task first, got %q", v.TaskName)
	}
	if v := mustClaim(t, s, "w", 101, 10); v.TaskName != "top" {
		t.Fatalf("expected top second, got %q", v.TaskName)
	}
}

func TestRecycleResetsAgingClockAndIncarnation(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPriority = 10
	cfg.AgingInterval = 10
	cfg.AgingStep = 3
	s := newTestScheduler(t, cfg)
	id := mustSubmit(t, s, "a", 2, 0)
	if got, _ := s.EffectivePriority(id, 100); got != 10 {
		t.Fatalf("aged priority=%d, want 10", got)
	}
	lease := mustClaim(t, s, "w", 100, 50)
	if lease.Incarnation != 0 {
		t.Fatalf("first incarnation=%d, want 0", lease.Incarnation)
	}
	if err := s.Recycle(lease.ID, lease.Generation, 120); err != nil {
		t.Fatalf("Recycle failed: %v", err)
	}
	view, err := s.Task(id)
	if err != nil || !view.Pending || view.Incarnation != 1 || view.EnqueuedAt != 120 || view.LeaseID != 0 {
		t.Fatalf("task after recycle: %+v err=%v", view, err)
	}
	if got, _ := s.EffectivePriority(id, 120); got != 2 {
		t.Fatalf("priority at recycle time=%d, want base 2", got)
	}
	if got, _ := s.EffectivePriority(id, 150); got != 10 {
		t.Fatalf("priority after aging=%d, want capped 10", got)
	}
	second := mustClaim(t, s, "w", 125, 10)
	if second.Incarnation != 1 || second.TaskName != "a" {
		t.Fatalf("second lease: %+v", second)
	}
}

func TestClaimRejectsEmptyWorkerAndInvalidTTL(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	mustSubmit(t, s, "a", 5, 0)
	if _, err := s.Claim("", 0, 10); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("empty worker: got %v", err)
	}
	if _, err := s.Claim("w", 0, 0); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("zero ttl: got %v", err)
	}
	if _, err := s.Claim("w", 0, (1<<20)+1); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("ttl above max: got %v", err)
	}
	max := ^uint64(0)
	if _, err := s.Claim("w", max-1, 2); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("ttl overflow: got %v", err)
	}
	st := s.Stats()
	if st.Pending != 1 || st.ActiveLeases != 0 || st.Claimed != 0 || st.Rejected != 4 {
		t.Fatalf("stats after rejects: %+v", st)
	}
	if v := mustClaim(t, s, "w", 0, 10); v.TaskName != "a" {
		t.Fatalf("expected a, got %q", v.TaskName)
	}
}

func TestRenewExtendsDeadline(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	mustSubmit(t, s, "a", 5, 0)
	lease := mustClaim(t, s, "w", 5, 10)
	if lease.Deadline != 15 {
		t.Fatalf("deadline=%d, want 15", lease.Deadline)
	}
	if err := s.Renew(lease.ID, lease.Generation, 20, 6); err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	view, err := s.Lease(lease.ID)
	if err != nil || view.Deadline != 26 || !view.Active {
		t.Fatalf("lease after renew: %+v err=%v", view, err)
	}
	if st := s.Stats(); st.Renewed != 1 || st.ActiveLeases != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRenewAtDeadlineExpiresAndRequeues(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	id := mustSubmit(t, s, "a", 5, 0)
	lease := mustClaim(t, s, "w", 0, 10)
	if err := s.Renew(lease.ID, lease.Generation, 5, 10); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew at deadline: got %v", err)
	}
	view, err := s.Lease(lease.ID)
	if err != nil || view.Active || !view.Expired {
		t.Fatalf("lease after expiry: %+v err=%v", view, err)
	}
	task, err := s.Task(id)
	if err != nil || !task.Pending || task.Incarnation != 1 || task.EnqueuedAt != 10 {
		t.Fatalf("task after expiry: %+v err=%v", task, err)
	}
	if st := s.Stats(); st.Expired != 1 || st.ActiveLeases != 0 {
		t.Fatalf("stats: %+v", st)
	}
	second := mustClaim(t, s, "w", 10, 10)
	if second.ID == lease.ID || second.Incarnation != 1 {
		t.Fatalf("second lease: %+v", second)
	}
}

func TestRenewRejectsInvalidTTL(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	mustSubmit(t, s, "a", 5, 0)
	max := ^uint64(0)
	lease := mustClaim(t, s, "w", max-100, 100)
	if lease.Deadline != max {
		t.Fatalf("deadline=%d, want max", lease.Deadline)
	}
	if err := s.Renew(lease.ID, lease.Generation, 0, 1); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("zero ttl: got %v", err)
	}
	if err := s.Renew(lease.ID, lease.Generation, (1<<20)+1, 1); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("ttl above max: got %v", err)
	}
	if err := s.Renew(lease.ID, lease.Generation, 2, max-1); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("ttl overflow: got %v", err)
	}
	view, _ := s.Lease(lease.ID)
	if view.Deadline != max || !view.Active {
		t.Fatalf("lease changed after bad renews: %+v", view)
	}
	if st := s.Stats(); st.Renewed != 0 || st.Rejected != 3 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRenewRejectsUnknownAndClosedLease(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	if err := s.Renew(999, 0, 10, 0); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("unknown lease: got %v", err)
	}
	mustSubmit(t, s, "a", 5, 0)
	lease := mustClaim(t, s, "w", 0, 10)
	if err := s.Complete(lease.ID, lease.Generation); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if err := s.Renew(lease.ID, lease.Generation, 10, 0); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("renew after complete: got %v", err)
	}
	if err := s.Renew(lease.ID, lease.Generation+1, 10, 0); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("renew with wrong generation: got %v", err)
	}
	if err := s.Complete(lease.ID, lease.Generation); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("double complete: got %v", err)
	}
	if st := s.Stats(); st.Completed != 1 || st.Rejected != 4 || st.ActiveLeases != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRenewAfterRecycleReclaimRejectsStaleIncarnation(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	mustSubmit(t, s, "a", 5, 0)
	first := mustClaim(t, s, "w", 0, 100)
	if err := s.Recycle(first.ID, first.Generation, 10); err != nil {
		t.Fatalf("Recycle failed: %v", err)
	}
	second := mustClaim(t, s, "w", 10, 100)
	if second.Incarnation != first.Incarnation+1 {
		t.Fatalf("incarnations: first=%d second=%d", first.Incarnation, second.Incarnation)
	}
	if err := s.Renew(first.ID, first.Generation, 50, 20); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("renew old incarnation: got %v", err)
	}
	if err := s.Recycle(first.ID, first.Generation, 20); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("recycle old incarnation: got %v", err)
	}
	if err := s.Complete(first.ID, first.Generation); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("complete old incarnation: got %v", err)
	}
	if err := s.Renew(second.ID, second.Generation, 50, 20); err != nil {
		t.Fatalf("renew current incarnation: %v", err)
	}
	if st := s.Stats(); st.Renewed != 1 || st.Recycled != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRecycleReturnsTaskAndRejectsDoubleRecycle(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	id := mustSubmit(t, s, "a", 5, 0)
	lease := mustClaim(t, s, "w", 0, 100)
	if err := s.Recycle(lease.ID, lease.Generation, 10); err != nil {
		t.Fatalf("Recycle failed: %v", err)
	}
	task, err := s.Task(id)
	if err != nil || !task.Pending || task.Incarnation != 1 || task.LeaseID != 0 {
		t.Fatalf("task after recycle: %+v err=%v", task, err)
	}
	if st := s.Stats(); st.Recycled != 1 || st.ActiveLeases != 0 || st.Pending != 1 {
		t.Fatalf("stats: %+v", st)
	}
	if err := s.Recycle(lease.ID, lease.Generation, 11); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("double recycle: got %v", err)
	}
	if err := s.Recycle(999, 0, 11); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("unknown recycle: got %v", err)
	}
	if _, err := s.Submit("a", 5, 11); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("duplicate live name: got %v", err)
	}
	second := mustClaim(t, s, "w", 11, 10)
	if second.Incarnation != 1 || second.TaskName != "a" {
		t.Fatalf("reclaim: %+v", second)
	}
	if st := s.Stats(); st.Claimed != 2 {
		t.Fatalf("claimed=%d", st.Claimed)
	}
}

func TestRecycleAtDeadlineExpiresLease(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	id := mustSubmit(t, s, "a", 5, 0)
	lease := mustClaim(t, s, "w", 0, 10)
	if err := s.Recycle(lease.ID, lease.Generation, 10); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("recycle at deadline: got %v", err)
	}
	view, _ := s.Lease(lease.ID)
	if view.Active || !view.Expired {
		t.Fatalf("lease after recycle at deadline: %+v", view)
	}
	task, _ := s.Task(id)
	if !task.Pending || task.Incarnation != 1 {
		t.Fatalf("task after recycle at deadline: %+v", task)
	}
	if st := s.Stats(); st.Expired != 1 || st.Recycled != 0 {
		t.Fatalf("stats: %+v", st)
	}
	if err := s.Recycle(lease.ID, lease.Generation, 10); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("second recycle: got %v", err)
	}
}

func TestExpireLeasesOnlyDueAndIdempotent(t *testing.T) {
	cfg := testConfig()
	cfg.MaxLeases = 4
	s := newTestScheduler(t, cfg)
	mustSubmit(t, s, "a", 5, 0)
	mustSubmit(t, s, "b", 4, 0)
	mustSubmit(t, s, "c", 3, 0)
	mustClaim(t, s, "w", 0, 5)
	mustClaim(t, s, "w", 0, 10)
	mustClaim(t, s, "w", 0, 20)
	if n := s.ExpireLeases(4); n != 0 {
		t.Fatalf("early expire=%d, want 0", n)
	}
	if n := s.ExpireLeases(5); n != 1 {
		t.Fatalf("expire at first deadline=%d, want 1", n)
	}
	if n := s.ExpireLeases(5); n != 0 {
		t.Fatalf("repeat expire=%d, want 0", n)
	}
	if n := s.ExpireLeases(20); n != 2 {
		t.Fatalf("expire at last deadline=%d, want 2", n)
	}
	if n := s.ExpireLeases(^uint64(0)); n != 0 {
		t.Fatalf("expire after drain=%d, want 0", n)
	}
	st := s.Stats()
	if st.Expired != 3 || st.Pending != 3 || st.ActiveLeases != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestExpireLeasesRequeuesForReclaim(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	mustSubmit(t, s, "a", 5, 0)
	first := mustClaim(t, s, "w", 0, 5)
	if n := s.ExpireLeases(5); n != 1 {
		t.Fatalf("expire=%d, want 1", n)
	}
	if err := s.Renew(first.ID, first.Generation, 5, 5); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew expired lease: got %v", err)
	}
	if err := s.Recycle(first.ID, first.Generation, 5); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("recycle expired lease: got %v", err)
	}
	second := mustClaim(t, s, "w", 5, 10)
	if second.Incarnation != 1 || second.TaskName != "a" {
		t.Fatalf("reclaim after expiry: %+v", second)
	}
	st := s.Stats()
	if st.Expired != 1 || st.Claimed != 2 || st.ActiveLeases != 1 || st.Pending != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestAdvanceGenerationInvalidatesAllLeases(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	aID := mustSubmit(t, s, "a", 5, 0)
	mustSubmit(t, s, "b", 3, 0)
	first := mustClaim(t, s, "w", 1, 100)
	second := mustClaim(t, s, "w", 2, 100)
	if err := s.AdvanceGeneration(5, 50); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	for _, lease := range []impl.LeaseView{first, second} {
		view, err := s.Lease(lease.ID)
		if err != nil || view.Active || view.Expired {
			t.Fatalf("lease %d after advance: %+v err=%v", lease.ID, view, err)
		}
		if err := s.Renew(lease.ID, lease.Generation, 10, 60); !errors.Is(err, impl.ErrStaleGeneration) {
			t.Fatalf("renew old generation %d: got %v", lease.ID, err)
		}
		if err := s.Recycle(lease.ID, 5, 60); !errors.Is(err, impl.ErrStaleGeneration) {
			t.Fatalf("recycle old generation %d: got %v", lease.ID, err)
		}
	}
	task, err := s.Task(aID)
	if err != nil || !task.Pending || task.Incarnation != 1 || task.EnqueuedAt != 50 {
		t.Fatalf("task after advance: %+v err=%v", task, err)
	}
	if st := s.Stats(); st.Generation != 5 || st.GenerationAdvances != 1 || st.ActiveLeases != 0 || st.Pending != 2 {
		t.Fatalf("stats: %+v", st)
	}
	fresh := mustClaim(t, s, "w", 51, 100)
	if fresh.Generation != 5 || fresh.Incarnation != 1 || fresh.TaskName != "a" {
		t.Fatalf("fresh lease after advance: %+v", fresh)
	}
}

func TestAdvanceGenerationCannotRegressOrReuse(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	if err := s.AdvanceGeneration(2, 0); err != nil {
		t.Fatalf("first advance failed: %v", err)
	}
	if err := s.AdvanceGeneration(2, 1); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("same generation: got %v", err)
	}
	if err := s.AdvanceGeneration(1, 1); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("lower generation: got %v", err)
	}
	if st := s.Stats(); st.Generation != 2 || st.GenerationAdvances != 1 {
		t.Fatalf("stats: %+v", st)
	}
	mustSubmit(t, s, "a", 5, 0)
	lease := mustClaim(t, s, "w", 1, 100)
	if lease.Generation != 2 {
		t.Fatalf("lease generation=%d, want 2", lease.Generation)
	}
	if err := s.Renew(lease.ID, 2, 10, 2); err != nil {
		t.Fatalf("renew current generation: %v", err)
	}
	if err := s.AdvanceGeneration(3, 5); err != nil {
		t.Fatalf("second advance failed: %v", err)
	}
	if err := s.Renew(lease.ID, 2, 10, 6); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("renew after second advance: got %v", err)
	}
	if err := s.AdvanceGeneration(3, 6); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("reuse after advance: got %v", err)
	}
	if st := s.Stats(); st.Generation != 3 || st.GenerationAdvances != 2 || st.ActiveLeases != 0 || st.Pending != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestCompleteRemovesTaskAndClosesLease(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	aID := mustSubmit(t, s, "a", 5, 0)
	bID := mustSubmit(t, s, "b", 1, 0)
	lease := mustClaim(t, s, "w", 1, 10)
	if lease.TaskID != aID {
		t.Fatalf("claimed task %d, want %d", lease.TaskID, aID)
	}
	if err := s.Complete(lease.ID, lease.Generation); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if _, err := s.Task(aID); !errors.Is(err, impl.ErrTaskUnknown) {
		t.Fatalf("completed task visible: %v", err)
	}
	view, err := s.Lease(lease.ID)
	if err != nil || view.Active || view.Expired || view.TaskName != "a" {
		t.Fatalf("lease after complete: %+v err=%v", view, err)
	}
	if err := s.Complete(lease.ID, lease.Generation); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("double complete: got %v", err)
	}
	st := s.Stats()
	if st.Tasks != 1 || st.Pending != 1 || st.ActiveLeases != 0 || st.Completed != 1 {
		t.Fatalf("stats: %+v", st)
	}
	newA := mustSubmit(t, s, "a", 5, 2)
	if newA == aID {
		t.Fatalf("reused task id %d", newA)
	}
	first := mustClaim(t, s, "w", 3, 10)
	if first.TaskName != "a" || first.TaskID != newA {
		t.Fatalf("expected replacement a, got %+v", first)
	}
	second := mustClaim(t, s, "w", 4, 10)
	if second.TaskName != "b" || second.TaskID != bID {
		t.Fatalf("expected b, got %+v", second)
	}
}

func TestSnapshotRestoreRoundTripPreservesQueueOrderAndLeases(t *testing.T) {
	cfg := impl.Config{MaxTasks: 8, MaxLeases: 4, MaxPriority: 10, MaxTTL: 1000, AgingInterval: 1000, AgingStep: 2}
	s := newTestScheduler(t, cfg)
	mustSubmit(t, s, "a", 5, 0)
	bID := mustSubmit(t, s, "b", 3, 1)
	cID := mustSubmit(t, s, "c", 5, 2)
	dID := mustSubmit(t, s, "d", 1, 3)
	first := mustClaim(t, s, "w1", 10, 100)
	second := mustClaim(t, s, "w2", 10, 100)
	if first.TaskName != "a" || second.TaskName != "c" {
		t.Fatalf("setup claims: %q %q", first.TaskName, second.TaskName)
	}
	if err := s.Recycle(second.ID, second.Generation, 20); err != nil {
		t.Fatalf("Recycle failed: %v", err)
	}
	if err := s.Complete(first.ID, first.Generation); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	before := s.Stats()
	wantB, _ := s.Task(bID)
	wantC, _ := s.Task(cID)
	wantD, _ := s.Task(dID)
	wantLease, _ := s.Lease(second.ID)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	targetCfg := impl.Config{MaxTasks: 1, MaxLeases: 1, MaxPriority: 1, MaxTTL: 1, AgingInterval: 1, AgingStep: 1}
	target := newTestScheduler(t, targetCfg)
	old := mustSubmit(t, target, "old", 1, 0)
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := target.Stats(); got != before {
		t.Fatalf("restored stats %+v, want %+v", got, before)
	}
	if _, err := target.Task(old); !errors.Is(err, impl.ErrTaskUnknown) {
		t.Fatalf("old task survived restore: %v", err)
	}
	for id, want := range map[uint64]impl.TaskView{bID: wantB, cID: wantC, dID: wantD} {
		got, err := target.Task(id)
		if err != nil || got != want {
			t.Fatalf("task %d restored %+v err=%v, want %+v", id, got, err, want)
		}
	}
	gotLease, err := target.Lease(second.ID)
	if err != nil || gotLease != wantLease {
		t.Fatalf("lease restored %+v err=%v, want %+v", gotLease, err, wantLease)
	}
	if _, err := target.Claim("w", 20, 2000); !errors.Is(err, impl.ErrInvalidPriority) {
		t.Fatalf("restored MaxTTL not applied: %v", err)
	}
	if got, _ := target.EffectivePriority(cID, 20); got != 5 {
		t.Fatalf("restored priority=%d, want 5", got)
	}
	fresh := mustClaim(t, target, "w", 20, 100)
	if fresh.TaskName != "c" || fresh.Generation != 0 || fresh.Incarnation != 1 {
		t.Fatalf("first claim after restore: %+v", fresh)
	}
	if fresh.ID != 3 {
		t.Fatalf("lease id=%d, want continued id 3", fresh.ID)
	}
	if v := mustClaim(t, target, "w", 20, 100); v.TaskName != "b" {
		t.Fatalf("second claim %q, want b", v.TaskName)
	}
	if v := mustClaim(t, target, "w", 20, 100); v.TaskName != "d" {
		t.Fatalf("third claim %q, want d", v.TaskName)
	}
}

func TestRestoreRejectsCorruptJSONAtomically(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	mustSubmit(t, s, "a", 5, 0)
	lease := mustClaim(t, s, "w", 0, 10)
	for i, data := range [][]byte{
		[]byte("{"),
		[]byte(""),
		[]byte("null"),
		[]byte("[]"),
		[]byte(`{"version":1}`),
	} {
		if err := s.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
	}
	task, err := s.Task(lease.TaskID)
	if err != nil || task.Pending || task.LeaseID != lease.ID {
		t.Fatalf("task changed: %+v err=%v", task, err)
	}
	view, err := s.Lease(lease.ID)
	if err != nil || !view.Active || view.Deadline != 10 {
		t.Fatalf("lease changed: %+v err=%v", view, err)
	}
	st := s.Stats()
	if st.Submitted != 1 || st.Claimed != 1 || st.ActiveLeases != 1 || st.Pending != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRestoreRejectsInconsistentStateAtomically(t *testing.T) {
	s := newTestScheduler(t, testConfig())
	aID := mustSubmit(t, s, "a", 5, 0)
	bID := mustSubmit(t, s, "b", 3, 0)
	lease := mustClaim(t, s, "w", 1, 10)
	base, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	sanity := newTestScheduler(t, testConfig())
	if err := sanity.Restore(base); err != nil {
		t.Fatalf("valid snapshot rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(map[string]interface{})
	}{
		{"version", func(raw map[string]interface{}) { raw["version"] = float64(99) }},
		{"next_task_id", func(raw map[string]interface{}) { raw["next_task_id"] = float64(2) }},
		{"next_lease_id", func(raw map[string]interface{}) { raw["next_lease_id"] = float64(1) }},
		{"next_seq", func(raw map[string]interface{}) { raw["next_seq"] = float64(1) }},
		{"duplicate_name", func(raw map[string]interface{}) {
			raw["tasks"].([]interface{})[1].(map[string]interface{})["name"] = "a"
		}},
		{"priority_out_of_range", func(raw map[string]interface{}) {
			raw["tasks"].([]interface{})[0].(map[string]interface{})["priority"] = float64(11)
		}},
		{"empty_task_name", func(raw map[string]interface{}) {
			raw["tasks"].([]interface{})[0].(map[string]interface{})["name"] = ""
		}},
		{"missing_lease", func(raw map[string]interface{}) {
			raw["tasks"].([]interface{})[0].(map[string]interface{})["lease_id"] = float64(999)
		}},
		{"future_lease_generation", func(raw map[string]interface{}) {
			raw["leases"].([]interface{})[0].(map[string]interface{})["generation"] = float64(1)
		}},
		{"zero_deadline", func(raw map[string]interface{}) {
			raw["leases"].([]interface{})[0].(map[string]interface{})["deadline"] = float64(0)
		}},
		{"empty_worker", func(raw map[string]interface{}) {
			raw["leases"].([]interface{})[0].(map[string]interface{})["worker"] = ""
		}},
		{"active_and_expired", func(raw map[string]interface{}) {
			raw["leases"].([]interface{})[0].(map[string]interface{})["expired"] = true
		}},
		{"lease_name_mismatch", func(raw map[string]interface{}) {
			raw["leases"].([]interface{})[0].(map[string]interface{})["task_name"] = "zzz"
		}},
	}
	for _, tc := range cases {
		raw := decodeSnapshot(t, base)
		tc.mutate(raw)
		bad := encodeSnapshot(t, raw)
		if err := s.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: expected ErrInvalidSnapshot, got %v", tc.name, err)
		}
		task, err := s.Task(aID)
		if err != nil || task.Pending || task.LeaseID != lease.ID {
			t.Fatalf("%s: leased task changed: %+v err=%v", tc.name, task, err)
		}
		other, err := s.Task(bID)
		if err != nil || !other.Pending {
			t.Fatalf("%s: pending task changed: %+v err=%v", tc.name, other, err)
		}
		view, err := s.Lease(lease.ID)
		if err != nil || !view.Active {
			t.Fatalf("%s: lease changed: %+v err=%v", tc.name, view, err)
		}
		if st := s.Stats(); st.Submitted != 2 || st.Claimed != 1 || st.Pending != 1 || st.ActiveLeases != 1 {
			t.Fatalf("%s: stats changed: %+v", tc.name, st)
		}
	}
}

func TestRestoreRejectsOverCapacityAtomically(t *testing.T) {
	srcCfg := impl.Config{MaxTasks: 5, MaxLeases: 2, MaxPriority: 10, MaxTTL: 1000, AgingInterval: 1000, AgingStep: 2}
	src := newTestScheduler(t, srcCfg)
	for i, priority := range []int{5, 4, 3, 2, 1} {
		mustSubmit(t, src, fmt.Sprintf("u%d", i), priority, 0)
	}
	mustClaim(t, src, "w", 1, 100)
	mustClaim(t, src, "w", 2, 100)
	base, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	target := newTestScheduler(t, testConfig())
	id := mustSubmit(t, target, "x", 5, 0)
	cases := []struct {
		name   string
		mutate func(map[string]interface{})
	}{
		{"task_capacity", func(raw map[string]interface{}) {
			raw["config"].(map[string]interface{})["max_tasks"] = float64(4)
		}},
		{"lease_capacity", func(raw map[string]interface{}) {
			raw["config"].(map[string]interface{})["max_leases"] = float64(1)
		}},
		{"invalid_config", func(raw map[string]interface{}) {
			raw["config"].(map[string]interface{})["max_tasks"] = float64(0)
		}},
	}
	for _, tc := range cases {
		raw := decodeSnapshot(t, base)
		tc.mutate(raw)
		bad := encodeSnapshot(t, raw)
		if err := target.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: expected ErrInvalidSnapshot, got %v", tc.name, err)
		}
		task, err := target.Task(id)
		if err != nil || !task.Pending || task.Name != "x" {
			t.Fatalf("%s: target task changed: %+v err=%v", tc.name, task, err)
		}
		if st := target.Stats(); st.Tasks != 1 || st.Pending != 1 || st.Submitted != 1 {
			t.Fatalf("%s: target stats changed: %+v", tc.name, st)
		}
	}
}

func TestConcurrentClaim64AllUniqueTasks(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTasks = 64
	cfg.MaxLeases = 64
	s := newTestScheduler(t, cfg)
	for i := 0; i < 64; i++ {
		mustSubmit(t, s, fmt.Sprintf("t%02d", i), i%10, 0)
	}
	type result struct {
		view impl.LeaseView
		err  error
	}
	results := make(chan result, 64)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			view, err := s.Claim(fmt.Sprintf("w%d", i), 1, 100)
			results <- result{view: view, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	tasks := map[uint64]bool{}
	leases := map[uint64]bool{}
	var ok, bad int
	for r := range results {
		if r.err != nil {
			bad++
			continue
		}
		ok++
		tasks[r.view.TaskID] = true
		leases[r.view.ID] = true
	}
	if ok != 64 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 64/0", ok, bad)
	}
	if len(tasks) != 64 || len(leases) != 64 {
		t.Fatalf("unique tasks=%d leases=%d, want 64/64", len(tasks), len(leases))
	}
	st := s.Stats()
	if st.Tasks != 64 || st.Pending != 0 || st.ActiveLeases != 64 || st.Claimed != 64 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestConcurrentClaim128LimitedQueue(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTasks = 64
	cfg.MaxLeases = 64
	s := newTestScheduler(t, cfg)
	for i := 0; i < 64; i++ {
		mustSubmit(t, s, fmt.Sprintf("t%02d", i), i%10, 0)
	}
	type result struct {
		view impl.LeaseView
		err  error
	}
	results := make(chan result, 128)
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			view, err := s.Claim(fmt.Sprintf("w%d", i), 1, 100)
			results <- result{view: view, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	tasks := map[uint64]bool{}
	var ok, noTask, other int
	for r := range results {
		switch {
		case r.err == nil:
			ok++
			tasks[r.view.TaskID] = true
		case errors.Is(r.err, impl.ErrNoTask):
			noTask++
		default:
			other++
		}
	}
	if ok != 64 || noTask != 64 || other != 0 {
		t.Fatalf("ok=%d noTask=%d other=%d, want 64/64/0", ok, noTask, other)
	}
	if len(tasks) != 64 {
		t.Fatalf("unique tasks=%d, want 64", len(tasks))
	}
	st := s.Stats()
	if st.Pending != 0 || st.ActiveLeases != 64 || st.Claimed != 64 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestTradeoffTrapGenerationValidationUnderLoad(t *testing.T) {
	cfg := impl.Config{MaxTasks: 96, MaxLeases: 48, MaxPriority: 10, MaxTTL: 1 << 20, AgingInterval: 1000, AgingStep: 1}
	s := newTestScheduler(t, cfg)
	for i := 0; i < 96; i++ {
		mustSubmit(t, s, fmt.Sprintf("j%02d", i), i%10, 0)
	}
	start := time.Now()
	old := make([]impl.LeaseView, 0, 40)
	for i := 0; i < 40; i++ {
		old = append(old, mustClaim(t, s, fmt.Sprintf("setup%d", i), 1, 10))
	}
	for i := 0; i < 8; i++ {
		if err := s.Complete(old[i].ID, old[i].Generation); err != nil {
			t.Fatalf("setup complete: %v", err)
		}
	}
	if err := s.AdvanceGeneration(1, 5); err != nil {
		t.Fatalf("setup advance: %v", err)
	}
	var claimOK, claimLimit, claimOther int64
	var oldRenewOK, oldRecycleOK, oldOther int64
	var renewOK, renewBad int64
	claimed := make(chan impl.LeaseView, 128)
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			view, err := s.Claim(fmt.Sprintf("cw%d", i), 6, 100)
			if err != nil {
				if errors.Is(err, impl.ErrLeaseLimit) {
					atomic.AddInt64(&claimLimit, 1)
				} else {
					atomic.AddInt64(&claimOther, 1)
				}
				return
			}
			atomic.AddInt64(&claimOK, 1)
			claimed <- view
			if err := s.Renew(view.ID, view.Generation, 50, 7); err != nil {
				atomic.AddInt64(&renewBad, 1)
				return
			}
			atomic.AddInt64(&renewOK, 1)
		}(i)
	}
	for _, view := range old {
		view := view
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.Renew(view.ID, view.Generation, 5, 6)
			switch {
			case err == nil:
				atomic.AddInt64(&oldRenewOK, 1)
			case errors.Is(err, impl.ErrStaleGeneration), errors.Is(err, impl.ErrLeaseClosed), errors.Is(err, impl.ErrLeaseExpired):
			default:
				atomic.AddInt64(&oldOther, 1)
			}
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := s.Recycle(view.ID, view.Generation, 6)
			switch {
			case err == nil:
				atomic.AddInt64(&oldRecycleOK, 1)
			case errors.Is(err, impl.ErrStaleGeneration), errors.Is(err, impl.ErrLeaseClosed), errors.Is(err, impl.ErrLeaseExpired):
			default:
				atomic.AddInt64(&oldOther, 1)
			}
		}()
	}
	wg.Wait()
	close(claimed)
	tasks := map[uint64]bool{}
	leases := map[uint64]bool{}
	for view := range claimed {
		tasks[view.TaskID] = true
		leases[view.ID] = true
	}
	if claimOK != 48 || claimLimit != 80 || claimOther != 0 {
		t.Fatalf("claim ok=%d limit=%d other=%d, want 48/80/0", claimOK, claimLimit, claimOther)
	}
	if len(tasks) != 48 || len(leases) != 48 {
		t.Fatalf("unique tasks=%d leases=%d, want 48/48", len(tasks), len(leases))
	}
	if renewOK != 48 || renewBad != 0 {
		t.Fatalf("renew ok=%d bad=%d, want 48/0", renewOK, renewBad)
	}
	if oldRenewOK != 0 || oldRecycleOK != 0 || oldOther != 0 {
		t.Fatalf("old lease ops renewOK=%d recycleOK=%d other=%d, want all 0", oldRenewOK, oldRecycleOK, oldOther)
	}
	st := s.Stats()
	if st.Generation != 1 || st.ActiveLeases != 48 || st.Pending != 40 || st.Tasks != 88 {
		t.Fatalf("stats: %+v", st)
	}
	if elapsed := time.Since(start); elapsed >= 5*time.Second {
		t.Fatalf("workload took %v, want under 5s", elapsed)
	}
}
