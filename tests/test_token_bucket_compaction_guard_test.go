package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch58-go-hell-lease-09"
)

func testConfig() impl.Config {
	return impl.Config{MaxKeys: 128, MaxBurst: 1 << 20, MaxRate: 1 << 20, IdleTTL: 1000}
}

func newLimiter(t *testing.T, cfg impl.Config) *impl.Limiter {
	t.Helper()
	l, err := impl.NewLimiter(cfg)
	if err != nil {
		t.Fatalf("NewLimiter failed: %v", err)
	}
	if l == nil {
		t.Fatal("NewLimiter returned nil limiter")
	}
	return l
}

func mustOpen(t *testing.T, l *impl.Limiter, key string, burst, rate int64, now uint64) impl.Handle {
	t.Helper()
	h, err := l.Open(key, burst, rate, now)
	if err != nil {
		t.Fatalf("Open(%q, %d, %d, %d) failed: %v", key, burst, rate, now, err)
	}
	return h
}

func mustInfo(t *testing.T, l *impl.Limiter, h impl.Handle) impl.BucketInfo {
	t.Helper()
	info, err := l.Info(h)
	if err != nil {
		t.Fatalf("Info(%+v) failed: %v", h, err)
	}
	return info
}

func mustTake(t *testing.T, l *impl.Limiter, h impl.Handle, amount int64, now uint64) impl.Decision {
	t.Helper()
	d, err := l.Take(h, amount, now)
	if err != nil {
		t.Fatalf("Take(%+v, %d, %d) failed: %v", h, amount, now, err)
	}
	return d
}

func snapshotMap(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	return raw
}

func mutateSnapshot(t *testing.T, data []byte, fn func(map[string]interface{})) []byte {
	t.Helper()
	raw := snapshotMap(t, data)
	fn(raw)
	bad, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal mutated snapshot: %v", err)
	}
	return bad
}

func TestNewLimiterRejectsInvalidConfig(t *testing.T) {
	valid := impl.Config{MaxKeys: 1, MaxBurst: 1, MaxRate: 0, IdleTTL: 1}
	if l, err := impl.NewLimiter(valid); err != nil || l == nil {
		t.Fatalf("boundary config rejected: %v", err)
	}
	cases := []impl.Config{
		{},
		{MaxKeys: -1, MaxBurst: 1, MaxRate: 0, IdleTTL: 1},
		{MaxKeys: 1 << 21, MaxBurst: 1, MaxRate: 0, IdleTTL: 1},
		{MaxKeys: 1, MaxBurst: 0, MaxRate: 0, IdleTTL: 1},
		{MaxKeys: 1, MaxBurst: 1 << 21, MaxRate: 0, IdleTTL: 1},
		{MaxKeys: 1, MaxBurst: 1, MaxRate: -1, IdleTTL: 1},
		{MaxKeys: 1, MaxBurst: 1, MaxRate: 1 << 21, IdleTTL: 1},
		{MaxKeys: 1, MaxBurst: 1, MaxRate: 0, IdleTTL: 0},
	}
	for i, cfg := range cases {
		l, err := impl.NewLimiter(cfg)
		if !errors.Is(err, impl.ErrInvalidConfig) || l != nil {
			t.Fatalf("case %d: got limiter=%v err=%v, want ErrInvalidConfig", i, l, err)
		}
	}
}

func TestOpenRejectsInvalidParamsAndDuplicates(t *testing.T) {
	l := newLimiter(t, testConfig())
	bad := []struct {
		key   string
		burst int64
		rate  int64
	}{
		{"", 1, 0},
		{"a", 0, 0},
		{"a", -1, 0},
		{"a", (1 << 20) + 1, 0},
		{"a", 1, -1},
		{"a", 1, (1 << 20) + 1},
	}
	for _, tc := range bad {
		if _, err := l.Open(tc.key, tc.burst, tc.rate, 0); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Open(%q, %d, %d): got %v", tc.key, tc.burst, tc.rate, err)
		}
	}
	h := mustOpen(t, l, "a", 5, 0, 0)
	if h.Key != "a" || h.Epoch != 1 || h.Generation != 1 {
		t.Fatalf("unexpected handle: %+v", h)
	}
	if _, err := l.Open("a", 5, 0, 0); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate open: got %v", err)
	}
	if got := l.Stats().Rejected; got != uint64(len(bad)+1) {
		t.Fatalf("rejected=%d, want %d", got, len(bad)+1)
	}
	if got := l.Stats().Keys; got != 1 {
		t.Fatalf("keys=%d, want 1", got)
	}
}

func TestOpenStartsFullBucketWithFreshGeneration(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "alpha", 10, 500, 7)
	if h.Key != "alpha" || h.Epoch != 1 || h.Generation != 1 {
		t.Fatalf("unexpected handle: %+v", h)
	}
	info := mustInfo(t, l, h)
	want := impl.BucketInfo{Key: "alpha", Epoch: 1, Generation: 1, Burst: 10, Rate: 500, TokensMilli: 10000, LastRefill: 7}
	if info != want {
		t.Fatalf("info=%+v, want %+v", info, want)
	}
	if got, err := l.Lookup("alpha"); err != nil || got != h {
		t.Fatalf("lookup=%+v err=%v", got, err)
	}
	stats := l.Stats()
	if stats.Keys != 1 || stats.TokensMilli != 10000 {
		t.Fatalf("stats=%+v", stats)
	}
	other := mustOpen(t, l, "beta", 4, 0, 9)
	if other.Generation != 1 || other.Key != "beta" {
		t.Fatalf("independent bucket handle: %+v", other)
	}
	if l.Stats().Keys != 2 {
		t.Fatalf("keys after second open: %d", l.Stats().Keys)
	}
}

func TestOpenCapacityExceededAndCloseRecyclesSlot(t *testing.T) {
	cfg := testConfig()
	cfg.MaxKeys = 2
	l := newLimiter(t, cfg)
	a := mustOpen(t, l, "a", 1, 0, 0)
	mustOpen(t, l, "b", 1, 0, 0)
	if _, err := l.Open("c", 1, 0, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if err := l.Close(a); err != nil {
		t.Fatalf("Close(a): %v", err)
	}
	mustOpen(t, l, "c", 1, 0, 0)
	if got := l.Stats().Keys; got != 2 {
		t.Fatalf("keys=%d after slot recycle, want 2", got)
	}
	if _, err := l.Lookup("a"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("closed key lookup: got %v", err)
	}
	if _, err := l.Open("b", 1, 0, 0); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate after capacity churn: got %v", err)
	}
}

func TestCloseUnknownAndDoubleClose(t *testing.T) {
	l := newLimiter(t, testConfig())
	if err := l.Close(impl.Handle{}); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("zero handle: got %v", err)
	}
	old := mustOpen(t, l, "k", 5, 0, 0)
	if err := l.Close(old); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := l.Close(old); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("double close: got %v", err)
	}
	fresh := mustOpen(t, l, "k", 5, 0, 10)
	if fresh.Generation != 2 {
		t.Fatalf("reopened generation=%d, want 2", fresh.Generation)
	}
	if err := l.Close(old); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale close after reopen: got %v", err)
	}
	if err := l.Close(fresh); err != nil {
		t.Fatalf("close fresh: %v", err)
	}
	if got := l.Stats().Rejected; got != 3 {
		t.Fatalf("rejected=%d, want 3", got)
	}
}

func TestHandleValidationErrors(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 10, 0, 0)
	if _, err := l.Take(impl.Handle{}, 1, 0); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("empty key: got %v", err)
	}
	if _, err := l.Take(impl.Handle{Key: "ghost", Epoch: 1, Generation: 1}, 1, 0); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("unknown key: got %v", err)
	}
	if _, err := l.Take(impl.Handle{Key: "k", Epoch: 5, Generation: 1}, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("stale epoch: got %v", err)
	}
	if _, err := l.Take(impl.Handle{Key: "k", Epoch: 1, Generation: 7}, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale generation: got %v", err)
	}
	if _, err := l.Info(impl.Handle{Key: "k", Epoch: 9, Generation: 1}); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("info stale epoch: got %v", err)
	}
	if _, err := l.Info(impl.Handle{Key: "k", Epoch: 1, Generation: 9}); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("info stale generation: got %v", err)
	}
	if d := mustTake(t, l, h, 1, 0); !d.Allowed || d.Remaining != 9 {
		t.Fatalf("valid handle decision: %+v", d)
	}
	stats := l.Stats()
	if stats.Rejected != 4 || stats.Allowed != 1 || stats.Throttled != 0 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestTakeExactBurstDrainsToZero(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 8, 100, 0)
	d := mustTake(t, l, h, 8, 10)
	if !d.Allowed || d.Remaining != 0 || d.RetryAfter != 0 {
		t.Fatalf("drain decision: %+v", d)
	}
	info := mustInfo(t, l, h)
	if info.TokensMilli != 0 || info.LastRefill != 10 {
		t.Fatalf("info after drain: %+v", info)
	}
	d = mustTake(t, l, h, 1, 10)
	if d.Allowed || d.Remaining != 0 || d.RetryAfter != 10 {
		t.Fatalf("throttled decision: %+v", d)
	}
	stats := l.Stats()
	if stats.Allowed != 1 || stats.Throttled != 1 || stats.TokensMilli != 0 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestTakeThrottledRetryAfterExact(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 3, 400, 0)
	if d := mustTake(t, l, h, 3, 0); !d.Allowed {
		t.Fatalf("drain: %+v", d)
	}
	d := mustTake(t, l, h, 1, 1)
	if d.Allowed || d.Remaining != 0 || d.RetryAfter != 2 {
		t.Fatalf("throttle at one tick: %+v", d)
	}
	info := mustInfo(t, l, h)
	if info.TokensMilli != 400 || info.LastRefill != 1 {
		t.Fatalf("refill not committed on throttle: %+v", info)
	}
	d = mustTake(t, l, h, 1, 3)
	if !d.Allowed || d.Remaining != 0 || d.RetryAfter != 0 {
		t.Fatalf("decision after two ticks: %+v", d)
	}
	if info := mustInfo(t, l, h); info.TokensMilli != 200 {
		t.Fatalf("leftover tokens=%d, want 200", info.TokensMilli)
	}
}

func TestTakeRefillMilliPrecision(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 10, 250, 0)
	mustTake(t, l, h, 10, 0)
	d := mustTake(t, l, h, 1, 3)
	if d.Allowed || d.RetryAfter != 1 {
		t.Fatalf("750 milli tokens must not cover one token: %+v", d)
	}
	if info := mustInfo(t, l, h); info.TokensMilli != 750 {
		t.Fatalf("tokens=%d, want 750", info.TokensMilli)
	}
	d = mustTake(t, l, h, 1, 4)
	if !d.Allowed || d.Remaining != 0 {
		t.Fatalf("1000 milli tokens must cover exactly one token: %+v", d)
	}
	d = mustTake(t, l, h, 1, 4)
	if d.Allowed || d.RetryAfter != 4 {
		t.Fatalf("retry after exact spend: %+v", d)
	}
}

func TestTakeRefillCappedAtBurstAndHugeElapsed(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 100, 1, 5)
	mustTake(t, l, h, 100, 5)
	d := mustTake(t, l, h, 1, ^uint64(0))
	if !d.Allowed || d.Remaining != 99 {
		t.Fatalf("huge elapsed decision: %+v", d)
	}
	if info := mustInfo(t, l, h); info.TokensMilli != 99000 || info.LastRefill != ^uint64(0) {
		t.Fatalf("huge elapsed info: %+v", info)
	}
	d = mustTake(t, l, h, 1, ^uint64(0))
	if !d.Allowed || d.Remaining != 98 {
		t.Fatalf("same-tick decision: %+v", d)
	}
	full := mustOpen(t, l, "full", 3, 1, 5)
	d = mustTake(t, l, full, 1, ^uint64(0))
	if !d.Allowed || d.Remaining != 2 {
		t.Fatalf("full bucket with huge elapsed: %+v", d)
	}
	dry := mustOpen(t, l, "dry", 2, 0, 5)
	mustTake(t, l, dry, 2, 5)
	d = mustTake(t, l, dry, 1, ^uint64(0))
	if d.Allowed || d.RetryAfter != impl.RetryNever || d.Remaining != 0 {
		t.Fatalf("zero-rate bucket refilled on huge elapsed: %+v", d)
	}
	if info := mustInfo(t, l, dry); info.TokensMilli != 0 {
		t.Fatalf("zero-rate bucket tokens=%d, want 0", info.TokensMilli)
	}
}

func TestTakeRejectsMalformedRequests(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 10, 100, 10)
	for _, amount := range []int64{0, -1, 11} {
		if _, err := l.Take(h, amount, 10); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("amount=%d: got %v", amount, err)
		}
	}
	if _, err := l.Take(h, 1, 9); !errors.Is(err, impl.ErrClockRegression) {
		t.Fatalf("backward clock: got %v", err)
	}
	info := mustInfo(t, l, h)
	if info.TokensMilli != 10000 || info.LastRefill != 10 {
		t.Fatalf("state changed by rejected requests: %+v", info)
	}
	if d := mustTake(t, l, h, 1, 10); !d.Allowed {
		t.Fatalf("valid take after rejections: %+v", d)
	}
	stats := l.Stats()
	if stats.Rejected != 4 || stats.Allowed != 1 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestRestoreMissingBucketKeepsGenerationAndRejectsOldHandle(t *testing.T) {
	src := newLimiter(t, testConfig())
	mustOpen(t, src, "other", 5, 0, 0)
	missing, err := src.Snapshot()
	if err != nil {
		t.Fatalf("snapshot without k: %v", err)
	}
	low := newLimiter(t, testConfig())
	mustOpen(t, low, "k", 10, 0, 0)
	lowerGen, err := low.Snapshot()
	if err != nil {
		t.Fatalf("snapshot with lower generation: %v", err)
	}
	l := newLimiter(t, testConfig())
	first := mustOpen(t, l, "k", 10, 0, 0)
	if err := l.Close(first); err != nil {
		t.Fatalf("close first incarnation: %v", err)
	}
	cur := mustOpen(t, l, "k", 10, 0, 5)
	if cur.Generation != 2 {
		t.Fatalf("generation=%d, want 2", cur.Generation)
	}
	mustTake(t, l, cur, 3, 5)
	before := l.Stats()
	beforeInfo := mustInfo(t, l, cur)
	if l.Epoch() != 1 {
		t.Fatalf("epoch moved before restore: %d", l.Epoch())
	}
	if err := l.Restore(missing); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("snapshot missing live key: got %v", err)
	}
	if l.Stats() != before || mustInfo(t, l, cur) != beforeInfo || l.Epoch() != 1 {
		t.Fatal("missing-key restore changed live state")
	}
	if err := l.Restore(lowerGen); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("snapshot lowering generation: got %v", err)
	}
	if l.Stats() != before || mustInfo(t, l, cur) != beforeInfo || l.Epoch() != 1 {
		t.Fatal("lower-generation restore changed live state")
	}
	if _, err := l.Take(first, 1, 5); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old handle still consumes after rejected restores: %v", err)
	}
	if d := mustTake(t, l, cur, 7, 5); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("live handle capacity wrong after rejected restores: %+v", d)
	}
	if d := mustTake(t, l, cur, 1, 5); d.Allowed || d.RetryAfter != impl.RetryNever {
		t.Fatalf("capacity leaked after rejected restores: %+v", d)
	}
	if err := l.Refund(cur, 7); err != nil {
		t.Fatalf("refund: %v", err)
	}
	own, err := l.Snapshot()
	if err != nil {
		t.Fatalf("snapshot of live state: %v", err)
	}
	if err := l.Restore(own); err != nil {
		t.Fatalf("self restore: %v", err)
	}
	if got := l.Epoch(); got != 2 {
		t.Fatalf("epoch=%d after self restore, want 2", got)
	}
	if _, err := l.Take(cur, 1, 5); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("pre-restore handle survived: %v", err)
	}
	reborn, err := l.Lookup("k")
	if err != nil || reborn.Generation != 2 || reborn.Epoch != 2 {
		t.Fatalf("generation lowered by self restore: %+v err=%v", reborn, err)
	}
	if d := mustTake(t, l, reborn, 2, 5); !d.Allowed || d.Remaining != 5000/1000 {
		t.Fatalf("self restore changed capacity: %+v", d)
	}
	if err := l.Close(reborn); err != nil {
		t.Fatalf("close after restore: %v", err)
	}
	third := mustOpen(t, l, "k", 10, 0, 6)
	if third.Generation != 3 {
		t.Fatalf("generation=%d after restore and reopen, want 3", third.Generation)
	}
	if _, err := l.Take(reborn, 1, 6); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("generation reused after restore: %v", err)
	}
}

func TestRefundCapsAtBurstAndRejectsInvalid(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 10, 0, 0)
	mustTake(t, l, h, 4, 0)
	if err := l.Refund(h, 3); err != nil {
		t.Fatalf("refund 3: %v", err)
	}
	if info := mustInfo(t, l, h); info.TokensMilli != 9000 {
		t.Fatalf("tokens=%d after refund, want 9000", info.TokensMilli)
	}
	if err := l.Refund(h, 10); err != nil {
		t.Fatalf("refund 10: %v", err)
	}
	if info := mustInfo(t, l, h); info.TokensMilli != 10000 {
		t.Fatalf("refund exceeded burst: %+v", info)
	}
	for _, amount := range []int64{0, -1, 11} {
		if err := l.Refund(h, amount); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("refund %d: got %v", amount, err)
		}
	}
	stats := l.Stats()
	if stats.Refunded != 2 || stats.Rejected != 3 || stats.TokensMilli != 10000 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestEvictionRestoreInterleavingNoResurrectionOrDoubleCount(t *testing.T) {
	cfg := testConfig()
	cfg.IdleTTL = 20
	l := newLimiter(t, cfg)
	old := mustOpen(t, l, "hot", 4096, 0, 0)
	staleSnapshot, err := l.Snapshot()
	if err != nil {
		t.Fatalf("snapshot before eviction: %v", err)
	}
	if report := l.Compact(20); report.Evicted != 1 || report.Remaining != 0 {
		t.Fatalf("full idle bucket not evicted: %+v", report)
	}
	if _, err := l.Take(old, 1, 20); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("handle before reopen: got %v", err)
	}
	cur := mustOpen(t, l, "hot", 4096, 0, 20)
	if cur.Generation != 2 {
		t.Fatalf("generation=%d after eviction, want 2", cur.Generation)
	}
	var allowed, throttled, staleRejected, restoreConflicts, compactEvicted, unexpected int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				d, err := l.Take(cur, 1, 20)
				switch {
				case err != nil:
					atomic.AddInt64(&unexpected, 1)
				case d.Allowed:
					atomic.AddInt64(&allowed, 1)
				default:
					atomic.AddInt64(&throttled, 1)
				}
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := l.Restore(staleSnapshot); errors.Is(err, impl.ErrGenerationStale) {
					atomic.AddInt64(&restoreConflicts, 1)
				} else {
					atomic.AddInt64(&unexpected, 1)
				}
				atomic.AddInt64(&compactEvicted, int64(l.Compact(20).Evicted))
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 100; j++ {
			if _, err := l.Take(old, 1, 20); errors.Is(err, impl.ErrGenerationStale) {
				atomic.AddInt64(&staleRejected, 1)
			} else {
				atomic.AddInt64(&unexpected, 1)
			}
		}
	}()
	wg.Wait()
	if unexpected != 0 {
		t.Fatalf("unexpected outcomes=%d", unexpected)
	}
	if allowed != 64*40 || throttled != 0 {
		t.Fatalf("allowed=%d throttled=%d, want 2560/0", allowed, throttled)
	}
	if restoreConflicts != 4*20 || staleRejected != 100 || compactEvicted != 0 {
		t.Fatalf("restoreConflicts=%d staleRejected=%d compactEvicted=%d", restoreConflicts, staleRejected, compactEvicted)
	}
	wantTokens := int64(4096-64*40) * 1000
	stats := l.Stats()
	if stats.Allowed != 64*40 || stats.Throttled != 0 || stats.Rejected != 101 || stats.Restores != 0 {
		t.Fatalf("stats after interleaving=%+v", stats)
	}
	if stats.TokensMilli != wantTokens || stats.Evicted != 1 {
		t.Fatalf("token/eviction accounting=%+v, want tokens %d", stats, wantTokens)
	}
	if got := l.Epoch(); got != 1 {
		t.Fatalf("failed restores advanced epoch to %d", got)
	}
	conflictBefore := l.Stats()
	if err := l.Restore(staleSnapshot); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old-generation restore after interleaving: %v", err)
	}
	if l.Stats() != conflictBefore || l.Epoch() != 1 {
		t.Fatal("failed restore after interleaving changed state")
	}
	live, err := l.Lookup("hot")
	if err != nil || live.Generation != 2 {
		t.Fatalf("live generation=%+v err=%v", live, err)
	}
	if d := mustTake(t, l, live, 1536, 20); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("remaining capacity wrong: %+v", d)
	}
	if d := mustTake(t, l, live, 1, 20); d.Allowed {
		t.Fatalf("capacity doubled by rejected restores: %+v", d)
	}
	if err := l.Refund(live, 1000); err != nil {
		t.Fatalf("refund for snapshot: %v", err)
	}
	own, err := l.Snapshot()
	if err != nil {
		t.Fatalf("snapshot after interleaving: %v", err)
	}
	if err := l.Restore(own); err != nil {
		t.Fatalf("self restore: %v", err)
	}
	if got := l.Stats().TokensMilli; got != 1000*1000 {
		t.Fatalf("self restore double-counted capacity: %d", got)
	}
	next, err := l.Lookup("hot")
	if err != nil || next.Generation != 2 || next.Epoch != 2 {
		t.Fatalf("self restore lost generation: %+v err=%v", next, err)
	}
	if _, err := l.Take(live, 1, 20); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("pre-restore handle survived: %v", err)
	}
	if d := mustTake(t, l, next, 1000, 20); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("restored capacity wrong: %+v", d)
	}
	if d := mustTake(t, l, next, 1, 20); d.Allowed {
		t.Fatalf("restored capacity leaked: %+v", d)
	}
}

func TestReconfigureBumpsGenerationAndClampsTokens(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 10, 100, 0)
	mustTake(t, l, h, 5, 0)
	next, err := l.Reconfigure(h, 3, 500)
	if err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if next.Generation != 2 || next.Epoch != 1 {
		t.Fatalf("new handle: %+v", next)
	}
	info := mustInfo(t, l, next)
	if info.Burst != 3 || info.Rate != 500 || info.TokensMilli != 3000 {
		t.Fatalf("reconfigured bucket: %+v", info)
	}
	if _, err := l.Take(h, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old handle after reconfigure: %v", err)
	}
	if err := l.Refund(h, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old handle refund after reconfigure: %v", err)
	}
	if d := mustTake(t, l, next, 3, 0); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("take after reconfigure: %+v", d)
	}
	again, err := l.Reconfigure(next, 6, 500)
	if err != nil {
		t.Fatalf("second Reconfigure: %v", err)
	}
	if again.Generation != 3 {
		t.Fatalf("generation=%d, want 3", again.Generation)
	}
	if info := mustInfo(t, l, again); info.Burst != 6 || info.TokensMilli != 0 || info.Epoch != 1 {
		t.Fatalf("info after second reconfigure: %+v", info)
	}
	d := mustTake(t, l, again, 6, 1)
	if d.Allowed || d.RetryAfter != 11 {
		t.Fatalf("throttle after upward reconfigure: %+v", d)
	}
}

func TestReconfigureRejectsInvalidParamsAtomically(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 5, 100, 0)
	bad := []struct {
		burst int64
		rate  int64
	}{
		{0, 100},
		{-1, 100},
		{(1 << 20) + 1, 100},
		{5, -1},
		{5, (1 << 20) + 1},
	}
	for _, tc := range bad {
		if _, err := l.Reconfigure(h, tc.burst, tc.rate); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("reconfigure %d/%d: got %v", tc.burst, tc.rate, err)
		}
	}
	info := mustInfo(t, l, h)
	if info.Burst != 5 || info.Rate != 100 || info.Generation != 1 {
		t.Fatalf("state changed by rejected reconfigure: %+v", info)
	}
	if got := l.Stats().Rejected; got != uint64(len(bad)) {
		t.Fatalf("rejected=%d, want %d", got, len(bad))
	}
	if d := mustTake(t, l, h, 5, 0); !d.Allowed {
		t.Fatalf("handle should still be valid: %+v", d)
	}
}

func TestCompactEvictsIdleFullBucketsOnly(t *testing.T) {
	cfg := testConfig()
	cfg.IdleTTL = 10
	l := newLimiter(t, cfg)
	mustOpen(t, l, "full-idle", 4, 0, 0)
	partial := mustOpen(t, l, "partial", 4, 0, 0)
	mustTake(t, l, partial, 1, 0)
	mustOpen(t, l, "full-fresh", 4, 0, 9)
	report := l.Compact(10)
	if report.Scanned != 3 || report.Evicted != 1 || report.Remaining != 2 {
		t.Fatalf("compact report: %+v", report)
	}
	if _, err := l.Lookup("full-idle"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("idle full bucket survived: %v", err)
	}
	for _, key := range []string{"partial", "full-fresh"} {
		if _, err := l.Lookup(key); err != nil {
			t.Fatalf("bucket %q was wrongly evicted: %v", key, err)
		}
	}
	report = l.Compact(19)
	if report.Evicted != 1 || report.Remaining != 1 {
		t.Fatalf("second compact report: %+v", report)
	}
	stats := l.Stats()
	if stats.Evicted != 2 || stats.Compactions != 2 || stats.Keys != 1 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestCompactIdleTTLBoundaryAndBackwardClock(t *testing.T) {
	cfg := testConfig()
	cfg.IdleTTL = 10
	l := newLimiter(t, cfg)
	mustOpen(t, l, "k", 5, 0, 100)
	if report := l.Compact(109); report.Evicted != 0 || report.Remaining != 1 {
		t.Fatalf("compact just before boundary: %+v", report)
	}
	if report := l.Compact(110); report.Evicted != 1 || report.Remaining != 0 {
		t.Fatalf("compact at boundary: %+v", report)
	}
	mustOpen(t, l, "k", 5, 0, 200)
	mustOpen(t, l, "k2", 5, 0, 100)
	report := l.Compact(99)
	if report.Scanned != 2 || report.Evicted != 0 || report.Remaining != 2 {
		t.Fatalf("backward compact: %+v", report)
	}
	if got := l.Stats().Evicted; got != 1 {
		t.Fatalf("evicted=%d, want 1", got)
	}
}

func TestCompactEvictionForbidsGenerationReuse(t *testing.T) {
	cfg := testConfig()
	cfg.IdleTTL = 10
	l := newLimiter(t, cfg)
	old := mustOpen(t, l, "k", 5, 0, 0)
	if report := l.Compact(10); report.Evicted != 1 {
		t.Fatalf("expected eviction: %+v", report)
	}
	if _, err := l.Take(old, 1, 10); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("handle after eviction: got %v", err)
	}
	fresh := mustOpen(t, l, "k", 5, 0, 20)
	if fresh.Generation != 2 {
		t.Fatalf("reopened generation=%d, want 2", fresh.Generation)
	}
	if _, err := l.Take(old, 1, 20); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("generation reuse accepted: got %v", err)
	}
	if d := mustTake(t, l, fresh, 1, 20); !d.Allowed {
		t.Fatalf("fresh handle rejected: %+v", d)
	}
	if got := l.Stats().Rejected; got != 2 {
		t.Fatalf("rejected=%d, want 2", got)
	}
}

func TestSnapshotDeterministicAndCompact(t *testing.T) {
	l := newLimiter(t, testConfig())
	for i := 0; i < 64; i++ {
		mustOpen(t, l, fmt.Sprintf("k%02d", i), 1000, 0, 0)
	}
	first, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	second, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot again: %v", err)
	}
	if string(first) != string(second) {
		t.Fatal("snapshot bytes are not deterministic")
	}
	if len(first) > 64*48+256 {
		t.Fatalf("snapshot too large for full buckets: %d bytes", len(first))
	}
	raw := snapshotMap(t, first)
	if raw["n"].(float64) != 64 || raw["sum"].(float64) != 64000000 {
		t.Fatalf("aggregates: n=%v sum=%v", raw["n"], raw["sum"])
	}
	if _, ok := raw["tombs"]; ok {
		t.Fatal("empty tombstone table should be omitted")
	}
	for _, rec := range raw["keys"].([]interface{}) {
		m := rec.(map[string]interface{})
		if m["d"].(float64) != 0 || m["l"].(float64) != 0 {
			t.Fatalf("full bucket not trimmed: %v", m)
		}
	}
	h := mustOpen(t, l, "zz", 1000, 0, 0)
	mustTake(t, l, h, 1, 0)
	third, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after take: %v", err)
	}
	nonZero := 0
	for _, rec := range snapshotMap(t, third)["keys"].([]interface{}) {
		if rec.(map[string]interface{})["d"].(float64) != 0 {
			nonZero++
		}
	}
	if nonZero != 1 {
		t.Fatalf("deficit records=%d, want 1", nonZero)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	src := newLimiter(t, testConfig())
	a := mustOpen(t, src, "a", 10, 100, 0)
	mustTake(t, src, a, 3, 5)
	b := mustOpen(t, src, "b", 5, 0, 0)
	mustTake(t, src, b, 2, 0)
	c := mustOpen(t, src, "c", 4, 0, 0)
	if err := src.Close(c); err != nil {
		t.Fatalf("close c: %v", err)
	}
	data, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	dst := newLimiter(t, testConfig())
	if err := dst.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := dst.Epoch(); got != 2 {
		t.Fatalf("epoch=%d, want 2", got)
	}
	stats := dst.Stats()
	if stats.Keys != 2 || stats.TokensMilli != 10000 || stats.Allowed != 2 || stats.Restores != 1 {
		t.Fatalf("restored stats=%+v", stats)
	}
	ha, err := dst.Lookup("a")
	if err != nil {
		t.Fatalf("lookup a: %v", err)
	}
	info := mustInfo(t, dst, ha)
	if info.TokensMilli != 7000 || info.LastRefill != 5 || info.Burst != 10 || info.Rate != 100 {
		t.Fatalf("restored bucket a: %+v", info)
	}
	hb, err := dst.Lookup("b")
	if err != nil {
		t.Fatalf("lookup b: %v", err)
	}
	if info := mustInfo(t, dst, hb); info.TokensMilli != 3000 || info.LastRefill != 0 {
		t.Fatalf("restored bucket b: %+v", info)
	}
	if _, err := dst.Lookup("c"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("closed key came back: %v", err)
	}
	reopened := mustOpen(t, dst, "c", 4, 0, 6)
	if reopened.Generation != 2 {
		t.Fatalf("tombstone lost on restore: generation=%d", reopened.Generation)
	}
	d := mustTake(t, dst, ha, 7, 5)
	if !d.Allowed || d.Remaining != 0 {
		t.Fatalf("take on restored bucket: %+v", d)
	}
}

func TestRestoreAdvancesEpochAndInvalidatesOldHandles(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "k", 10, 0, 0)
	first, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := l.Restore(first); err != nil {
		t.Fatalf("first Restore: %v", err)
	}
	if got := l.Epoch(); got != 2 {
		t.Fatalf("epoch=%d, want 2", got)
	}
	if _, err := l.Take(h, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("old handle after restore: %v", err)
	}
	h2, err := l.Lookup("k")
	if err != nil || h2.Epoch != 2 || h2.Generation != 1 {
		t.Fatalf("lookup after restore: %+v err=%v", h2, err)
	}
	if d := mustTake(t, l, h2, 1, 0); !d.Allowed {
		t.Fatalf("fresh epoch handle: %+v", d)
	}
	second, err := l.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot: %v", err)
	}
	if err := l.Restore(second); err != nil {
		t.Fatalf("second Restore: %v", err)
	}
	if got := l.Epoch(); got != 3 {
		t.Fatalf("epoch=%d, want 3", got)
	}
	if _, err := l.Take(h2, 1, 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("previous epoch handle: %v", err)
	}
	replica := newLimiter(t, testConfig())
	for i := 0; i < 2; i++ {
		if err := replica.Restore(first); err != nil {
			t.Fatalf("replica restore %d: %v", i, err)
		}
	}
	if got := replica.Epoch(); got != 3 {
		t.Fatalf("replica epoch=%d, want 3", got)
	}
}

func TestRestoreRejectsCorruptAndTruncatedAtomically(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "keep", 10, 0, 0)
	mustTake(t, l, h, 2, 0)
	good, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	before := l.Stats()
	beforeInfo := mustInfo(t, l, h)
	bad := [][]byte{
		nil,
		{},
		[]byte("{"),
		[]byte("null"),
		[]byte("[]"),
		[]byte(`{"v":5}`),
		good[:len(good)/2],
	}
	for i, data := range bad {
		if err := l.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: got %v", i, err)
		}
		if l.Stats() != before {
			t.Fatalf("case %d: stats changed to %+v", i, l.Stats())
		}
		if mustInfo(t, l, h) != beforeInfo {
			t.Fatalf("case %d: bucket changed", i)
		}
		if l.Epoch() != 1 {
			t.Fatalf("case %d: epoch moved to %d", i, l.Epoch())
		}
	}
	if d := mustTake(t, l, h, 8, 0); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("capacity leaked or lost after failed restores: %+v", d)
	}
	if d := mustTake(t, l, h, 1, 0); d.Allowed || d.RetryAfter != impl.RetryNever {
		t.Fatalf("failed restores leaked capacity: %+v", d)
	}
}

func TestRestoreRejectsVersionAndAggregateMismatchAtomically(t *testing.T) {
	src := newLimiter(t, testConfig())
	sh := mustOpen(t, src, "src", 5, 0, 0)
	mustTake(t, src, sh, 1, 0)
	good, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	dst := newLimiter(t, testConfig())
	keep := mustOpen(t, dst, "keep", 10, 0, 0)
	mustTake(t, dst, keep, 2, 0)
	before := dst.Stats()
	beforeInfo := mustInfo(t, dst, keep)
	bad := [][]byte{
		mutateSnapshot(t, good, func(m map[string]interface{}) { m["v"] = float64(99) }),
		mutateSnapshot(t, good, func(m map[string]interface{}) { m["n"] = float64(0) }),
		mutateSnapshot(t, good, func(m map[string]interface{}) { m["sum"] = m["sum"].(float64) + 1 }),
		mutateSnapshot(t, good, func(m map[string]interface{}) { m["e"] = float64(0) }),
	}
	for i, data := range bad {
		if err := dst.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: got %v", i, err)
		}
		if dst.Stats() != before || mustInfo(t, dst, keep) != beforeInfo || dst.Epoch() != 1 {
			t.Fatalf("case %d: state changed after failure", i)
		}
	}
	if d := mustTake(t, dst, keep, 8, 0); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("capacity leaked or lost after bad snapshots: %+v", d)
	}
	if d := mustTake(t, dst, keep, 1, 0); d.Allowed {
		t.Fatalf("bad snapshots leaked capacity: %+v", d)
	}
	control := newLimiter(t, testConfig())
	if err := control.Restore(good); err != nil {
		t.Fatalf("control restore: %v", err)
	}
	if _, err := control.Lookup("src"); err != nil {
		t.Fatalf("control limiter missing key: %v", err)
	}
}

func TestRestoreRejectsInvalidBucketStateAtomically(t *testing.T) {
	src := newLimiter(t, testConfig())
	mustOpen(t, src, "x", 5, 0, 0)
	good, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	dst := newLimiter(t, testConfig())
	keep := mustOpen(t, dst, "keep", 10, 0, 0)
	mustTake(t, dst, keep, 2, 0)
	before := dst.Stats()
	beforeInfo := mustInfo(t, dst, keep)
	keysOf := func(m map[string]interface{}) []interface{} { return m["keys"].([]interface{}) }
	firstOf := func(m map[string]interface{}) map[string]interface{} { return keysOf(m)[0].(map[string]interface{}) }
	cases := []func(map[string]interface{}){
		func(m map[string]interface{}) { firstOf(m)["d"] = float64(-1) },
		func(m map[string]interface{}) { firstOf(m)["d"] = float64(5001) },
		func(m map[string]interface{}) { firstOf(m)["b"] = float64(0) },
		func(m map[string]interface{}) { firstOf(m)["b"] = float64(1 << 21) },
		func(m map[string]interface{}) { firstOf(m)["r"] = float64(-1) },
		func(m map[string]interface{}) { firstOf(m)["r"] = float64(1 << 21) },
		func(m map[string]interface{}) { firstOf(m)["g"] = float64(0) },
		func(m map[string]interface{}) { firstOf(m)["k"] = "" },
		func(m map[string]interface{}) {
			keys := keysOf(m)
			dup := map[string]interface{}{}
			for k, v := range keys[0].(map[string]interface{}) {
				dup[k] = v
			}
			m["keys"] = append(keys, dup)
			m["n"] = float64(2)
			m["sum"] = float64(10000)
		},
		func(m map[string]interface{}) {
			m["tombs"] = []interface{}{map[string]interface{}{"k": "x", "g": float64(1)}}
		},
		func(m map[string]interface{}) { m["base"] = float64(1 << 63); firstOf(m)["l"] = float64(1 << 63) },
		func(m map[string]interface{}) { m["sum"] = float64(-1) },
	}
	for i, mutate := range cases {
		bad := mutateSnapshot(t, good, mutate)
		if err := dst.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: got %v", i, err)
		}
		if dst.Stats() != before || mustInfo(t, dst, keep) != beforeInfo || dst.Epoch() != 1 {
			t.Fatalf("case %d: state changed after failure", i)
		}
	}
	if d := mustTake(t, dst, keep, 8, 0); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("capacity leaked or lost after invalid bucket states: %+v", d)
	}
	if d := mustTake(t, dst, keep, 1, 0); d.Allowed {
		t.Fatalf("invalid bucket states leaked capacity: %+v", d)
	}
}

func TestRestoreRejectsGenerationReuseAtomically(t *testing.T) {
	src := newLimiter(t, testConfig())
	mustOpen(t, src, "a", 5, 0, 0)
	good, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	advanced := newLimiter(t, testConfig())
	h := mustOpen(t, advanced, "a", 5, 0, 0)
	if _, err := advanced.Reconfigure(h, 5, 0); err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	before := advanced.Stats()
	if err := advanced.Restore(good); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("restore over newer generation: got %v", err)
	}
	if advanced.Stats() != before || advanced.Epoch() != 1 {
		t.Fatalf("state changed after generation conflict: %+v", advanced.Stats())
	}
	if got, err := advanced.Lookup("a"); err != nil || got.Generation != 2 {
		t.Fatalf("generation after failed restore: %+v err=%v", got, err)
	}
	if _, err := advanced.Take(h, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation handle after failed restore: %v", err)
	}
	ah, err := advanced.Lookup("a")
	if err != nil {
		t.Fatalf("lookup advanced a: %v", err)
	}
	if d := mustTake(t, advanced, ah, 5, 0); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("advanced capacity changed by failed restore: %+v", d)
	}
	if d := mustTake(t, advanced, ah, 1, 0); d.Allowed {
		t.Fatalf("failed restore leaked advanced capacity: %+v", d)
	}
	extra := newLimiter(t, testConfig())
	mustOpen(t, extra, "b", 5, 0, 0)
	if err := extra.Restore(good); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("restore over unseen key: got %v", err)
	}
	if _, err := extra.Lookup("b"); err != nil {
		t.Fatalf("extra key lost after failed restore: %v", err)
	}
	eb, err := extra.Lookup("b")
	if err != nil {
		t.Fatalf("lookup extra b: %v", err)
	}
	if d := mustTake(t, extra, eb, 5, 0); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("extra capacity changed by failed restore: %+v", d)
	}
	if d := mustTake(t, extra, eb, 1, 0); d.Allowed {
		t.Fatalf("failed restore leaked extra capacity: %+v", d)
	}
	control := newLimiter(t, testConfig())
	if err := control.Restore(good); err != nil {
		t.Fatalf("control restore: %v", err)
	}
	ha, err := control.Lookup("a")
	if err != nil || ha.Generation != 1 || ha.Epoch != 2 {
		t.Fatalf("control handle: %+v err=%v", ha, err)
	}
}

func TestConcurrentTake64ExactAdmission(t *testing.T) {
	l := newLimiter(t, testConfig())
	h := mustOpen(t, l, "burst", 64, 0, 1)
	var allowed, throttled, other int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := l.Take(h, 1, 1)
			switch {
			case err != nil:
				atomic.AddInt64(&other, 1)
			case d.Allowed:
				atomic.AddInt64(&allowed, 1)
			default:
				atomic.AddInt64(&throttled, 1)
			}
		}()
	}
	wg.Wait()
	if allowed != 64 || throttled != 0 || other != 0 {
		t.Fatalf("allowed=%d throttled=%d other=%d", allowed, throttled, other)
	}
	stats := l.Stats()
	if stats.Allowed != 64 || stats.Throttled != 0 || stats.TokensMilli != 0 {
		t.Fatalf("stats=%+v", stats)
	}
}

func TestConcurrent128MixedTakeCompactRestoreExact(t *testing.T) {
	l := newLimiter(t, testConfig())
	seed := mustOpen(t, l, "mix", 12000, 0, 0)
	staleSnapshot, err := l.Snapshot()
	if err != nil {
		t.Fatalf("snapshot before reconfigure: %v", err)
	}
	cur, err := l.Reconfigure(seed, 12000, 0)
	if err != nil {
		t.Fatalf("reconfigure mix: %v", err)
	}
	if cur.Generation != 2 {
		t.Fatalf("mix generation=%d, want 2", cur.Generation)
	}
	decoySeed := mustOpen(t, l, "decoy", 500, 0, 0)
	decoy, err := l.Reconfigure(decoySeed, 500, 0)
	if err != nil {
		t.Fatalf("reconfigure decoy: %v", err)
	}
	if decoy.Generation != 2 {
		t.Fatalf("decoy generation=%d, want 2", decoy.Generation)
	}
	const workers = 128
	const takesPer = 100
	var allowed, throttled, staleRejected, restoreConflicts, compactEvicted, unexpected int64
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < takesPer; j++ {
				d, err := l.Take(cur, 1, 1)
				switch {
				case err != nil:
					atomic.AddInt64(&unexpected, 1)
				case d.Allowed:
					atomic.AddInt64(&allowed, 1)
				default:
					atomic.AddInt64(&throttled, 1)
				}
			}
			if _, err := l.Take(decoySeed, 1, 1); errors.Is(err, impl.ErrGenerationStale) {
				atomic.AddInt64(&staleRejected, 1)
			} else {
				atomic.AddInt64(&unexpected, 1)
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				if err := l.Restore(staleSnapshot); errors.Is(err, impl.ErrGenerationStale) {
					atomic.AddInt64(&restoreConflicts, 1)
				} else {
					atomic.AddInt64(&unexpected, 1)
				}
				atomic.AddInt64(&compactEvicted, int64(l.Compact(1).Evicted))
			}
		}()
	}
	wg.Wait()
	if unexpected != 0 {
		t.Fatalf("unexpected outcomes=%d", unexpected)
	}
	if allowed != 12000 || throttled != 800 {
		t.Fatalf("allowed=%d throttled=%d, want 12000/800", allowed, throttled)
	}
	if staleRejected != workers || restoreConflicts != 100 || compactEvicted != 0 {
		t.Fatalf("staleRejected=%d restoreConflicts=%d compactEvicted=%d", staleRejected, restoreConflicts, compactEvicted)
	}
	stats := l.Stats()
	if stats.Allowed != 12000 || stats.Throttled != 800 || stats.Rejected != workers || stats.Restores != 0 {
		t.Fatalf("stats after mixed workload=%+v", stats)
	}
	if stats.TokensMilli != 500*1000 || stats.Keys != 2 {
		t.Fatalf("token/keys accounting=%+v", stats)
	}
	if got := l.Epoch(); got != 1 {
		t.Fatalf("failed restores advanced epoch to %d", got)
	}
	live, err := l.Lookup("mix")
	if err != nil || live.Generation != 2 || live.Epoch != 1 {
		t.Fatalf("mix handle after workload: %+v err=%v", live, err)
	}
	if d := mustTake(t, l, live, 1, 1); d.Allowed {
		t.Fatalf("mix capacity leaked: %+v", d)
	}
	conflictBefore := l.Stats()
	if err := l.Restore(staleSnapshot); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("late stale restore: %v", err)
	}
	if l.Stats() != conflictBefore || l.Epoch() != 1 {
		t.Fatal("late failed restore changed state")
	}
	decoyLive, err := l.Lookup("decoy")
	if err != nil || decoyLive.Generation != 2 {
		t.Fatalf("decoy handle after workload: %+v err=%v", decoyLive, err)
	}
	if d := mustTake(t, l, decoyLive, 500, 1); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("decoy capacity wrong: %+v", d)
	}
	if d := mustTake(t, l, decoyLive, 1, 1); d.Allowed {
		t.Fatalf("decoy capacity leaked: %+v", d)
	}
	if stats := l.Stats(); stats.TokensMilli != 0 || stats.Allowed != 12001 || stats.Throttled != 802 {
		t.Fatalf("final exact accounting=%+v", stats)
	}
}

func TestConcurrentSnapshotRestoreConsistency(t *testing.T) {
	src := newLimiter(t, testConfig())
	h := mustOpen(t, src, "hot", 1<<20, 0, 1)
	const workers = 64
	const perWorker = 50
	var bad int64
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				d, err := src.Take(h, 1, 1)
				if err != nil || !d.Allowed {
					atomic.AddInt64(&bad, 1)
				}
			}
		}()
	}
	replica := newLimiter(t, testConfig())
	prev := int64(1 << 20 * 1000)
	for i := 0; i < 16; i++ {
		data, err := src.Snapshot()
		if err != nil {
			t.Fatalf("snapshot %d: %v", i, err)
		}
		if len(data) == 0 {
			t.Fatalf("snapshot %d is empty", i)
		}
		if err := replica.Restore(data); err != nil {
			t.Fatalf("restore %d: %v", i, err)
		}
		rh, err := replica.Lookup("hot")
		if err != nil {
			t.Fatalf("replica lookup %d: %v", i, err)
		}
		info := mustInfo(t, replica, rh)
		if info.TokensMilli < 0 || info.TokensMilli > prev || info.Burst != 1<<20 {
			t.Fatalf("restored token view %d: %+v (prev=%d)", i, info, prev)
		}
		prev = info.TokensMilli
	}
	wg.Wait()
	if bad != 0 {
		t.Fatalf("%d concurrent takes failed unexpectedly", bad)
	}
	final := int64(1<<20*1000) - workers*perWorker*1000
	if got := src.Stats().TokensMilli; got != final {
		t.Fatalf("source tokens=%d, want %d", got, final)
	}
	if got := mustInfo(t, src, h).TokensMilli; got != final {
		t.Fatalf("source bucket tokens=%d, want %d", got, final)
	}
	if got := src.Stats().Keys; got != 1 {
		t.Fatalf("source keys=%d, want 1", got)
	}
}

func TestTradeoffTrapThroughputVersusGenerationValidation(t *testing.T) {
	l := newLimiter(t, testConfig())
	old := mustOpen(t, l, "zone", 4096, 0, 1)
	conflict, err := l.Snapshot()
	if err != nil {
		t.Fatalf("snapshot before reconfigure: %v", err)
	}
	fresh, err := l.Reconfigure(old, 4096, 0)
	if err != nil {
		t.Fatalf("Reconfigure: %v", err)
	}
	if fresh.Generation != 2 {
		t.Fatalf("generation=%d, want 2", fresh.Generation)
	}
	const workers = 128
	const stalePer = 64
	const restorePer = 16
	const freshPer = 32
	var staleRejected, restoreRejected, freshAllowed, freshThrottled, unexpected int64
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < stalePer; j++ {
				if _, err := l.Take(old, 1, 1); errors.Is(err, impl.ErrGenerationStale) {
					atomic.AddInt64(&staleRejected, 1)
				} else {
					atomic.AddInt64(&unexpected, 1)
				}
			}
			for j := 0; j < restorePer; j++ {
				if err := l.Restore(conflict); errors.Is(err, impl.ErrGenerationStale) {
					atomic.AddInt64(&restoreRejected, 1)
				} else {
					atomic.AddInt64(&unexpected, 1)
				}
			}
			for j := 0; j < freshPer; j++ {
				d, err := l.Take(fresh, 1, 1)
				switch {
				case err != nil:
					atomic.AddInt64(&unexpected, 1)
				case d.Allowed:
					atomic.AddInt64(&freshAllowed, 1)
				default:
					atomic.AddInt64(&freshThrottled, 1)
				}
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	if unexpected != 0 {
		t.Fatalf("unexpected outcomes=%d", unexpected)
	}
	if staleRejected != workers*stalePer {
		t.Fatalf("stale rejections=%d, want %d", staleRejected, workers*stalePer)
	}
	if restoreRejected != workers*restorePer {
		t.Fatalf("restore rejections=%d, want %d", restoreRejected, workers*restorePer)
	}
	if freshAllowed != 4096 || freshThrottled != 0 {
		t.Fatalf("fresh allowed=%d throttled=%d, want 4096/0", freshAllowed, freshThrottled)
	}
	stats := l.Stats()
	if stats.Allowed != 4096 || stats.Throttled != 0 || stats.Rejected != workers*stalePer || stats.TokensMilli != 0 {
		t.Fatalf("stats=%+v", stats)
	}
	if stats.Restores != 0 {
		t.Fatalf("failed restores were counted as successful: %+v", stats)
	}
	if got := l.Epoch(); got != 1 {
		t.Fatalf("failed restores advanced epoch to %d", got)
	}
	info := mustInfo(t, l, fresh)
	if info.TokensMilli != 0 || info.Generation != 2 || info.Epoch != 1 {
		t.Fatalf("final bucket=%+v", info)
	}
	if d := mustTake(t, l, fresh, 1, 1); d.Allowed {
		t.Fatalf("failed restores leaked capacity: %+v", d)
	}
	ops := workers * (stalePer + restorePer + freshPer)
	perSecond := float64(ops) / elapsed.Seconds()
	if perSecond < 20000 {
		t.Fatalf("throughput %.0f ops/s below 20000 ops/s floor (elapsed %v)", perSecond, elapsed)
	}
	t.Logf("throughput: %.0f ops/s over %d ops in %v", perSecond, ops, elapsed)
}
