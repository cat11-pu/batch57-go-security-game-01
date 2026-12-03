package task

import (
	"errors"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-04"
)

func newGuard(t *testing.T) *impl.CacheBarrierOrderGuard {
	t.Helper()
	g := impl.NewCacheBarrierOrderGuard()
	if g == nil {
		t.Fatal("NewCacheBarrierOrderGuard returned nil")
	}
	return g
}

func mustWrite(t *testing.T, g *impl.CacheBarrierOrderGuard, tenant, key string, seq uint64, payload string) {
	t.Helper()
	if err := g.Write(tenant, key, seq, payload); err != nil {
		t.Fatalf("Write(%q, %q, %d, %q) failed: %v", tenant, key, seq, payload, err)
	}
}

func mustInvalidate(t *testing.T, g *impl.CacheBarrierOrderGuard, tenant, prefix string, seq uint64) impl.Barrier {
	t.Helper()
	barrier, err := g.InvalidatePrefix(tenant, prefix, seq)
	if err != nil {
		t.Fatalf("InvalidatePrefix(%q, %q, %d) failed: %v", tenant, prefix, seq, err)
	}
	return barrier
}

func mustGet(t *testing.T, g *impl.CacheBarrierOrderGuard, tenant, key, want string) {
	t.Helper()
	got, err := g.Get(tenant, key)
	if err != nil {
		t.Fatalf("Get(%q, %q) failed: %v", tenant, key, err)
	}
	if got != want {
		t.Fatalf("Get(%q, %q) = %q, want %q", tenant, key, got, want)
	}
}

func wantError(t *testing.T, err error, want error, what string) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s error = %v, want %v", what, err, want)
	}
}

func TestGuardStartsEmpty(t *testing.T) {
	g := newGuard(t)
	if _, err := g.Get("tenant-1", "cfg/x"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get on a new guard error = %v, want ErrKeyNotFound", err)
	}
	if _, err := g.Barrier("tenant-1", "cfg"); !errors.Is(err, impl.ErrBarrierNotFound) {
		t.Fatalf("Barrier on a new guard error = %v, want ErrBarrierNotFound", err)
	}
	if events := g.AuditEvents("tenant-1"); len(events) != 0 {
		t.Fatalf("AuditEvents on a new guard = %d events, want 0", len(events))
	}
	wantError(t, g.ReplayBarrier("br-404"), impl.ErrBarrierNotFound, "ReplayBarrier of an unknown barrier")
	stats := g.Stats()
	if stats.Tenants != 0 || stats.Prefixes != 0 || stats.Entries != 0 || stats.Barriers != 0 || stats.Events != 0 {
		t.Fatalf("Stats on a new guard = %+v, want all zero", stats)
	}
}

func TestWriteAndGetRoundTrip(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/tls/cert", 3, "cert-v3")
	mustGet(t, g, "tenant-1", "cfg/tls/cert", "cert-v3")
	mustWrite(t, g, "tenant-1", "cfg/tls/cert", 4, "cert-v4")
	mustGet(t, g, "tenant-1", "cfg/tls/cert", "cert-v4")
	mustWrite(t, g, "tenant-1", "cfg/tls/key", 4, "key-v4")
	mustGet(t, g, "tenant-1", "cfg/tls/key", "key-v4")
	stats := g.Stats()
	if stats.Tenants != 1 || stats.Entries != 2 || stats.Valid != 2 || stats.Stale != 0 {
		t.Fatalf("Stats after two writes = %+v, want one tenant with two valid entries", stats)
	}
}

func TestBlankTenantRejected(t *testing.T) {
	g := newGuard(t)
	wantError(t, g.Write("", "cfg/x", 3, "v"), impl.ErrTenantMismatch, "Write with a blank tenant")
	_, err := g.Get("", "cfg/x")
	wantError(t, err, impl.ErrTenantMismatch, "Get with a blank tenant")
	_, err = g.InvalidatePrefix("", "cfg", 5)
	wantError(t, err, impl.ErrTenantMismatch, "InvalidatePrefix with a blank tenant")
	stats := g.Stats()
	if stats.Tenants != 0 || stats.Entries != 0 || stats.Barriers != 0 {
		t.Fatalf("Stats after rejected blank tenants = %+v, want no state", stats)
	}
}

func TestLowerBarrierIsRejected(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/x", 2, "old-v2")
	barrier := mustInvalidate(t, g, "tenant-1", "cfg", 5)
	if barrier.Seq != 5 || barrier.State != impl.BarrierEffective {
		t.Fatalf("first barrier = %+v, want sequence 5 in state %q", barrier, impl.BarrierEffective)
	}
	mustWrite(t, g, "tenant-1", "cfg/x", 6, "keep-v6")

	if _, err := g.InvalidatePrefix("tenant-1", "cfg", 4); !errors.Is(err, impl.ErrBarrierRegression) {
		t.Fatalf("InvalidatePrefix with a lower sequence error = %v, want ErrBarrierRegression", err)
	}
	current, err := g.Barrier("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("Barrier after regression failed: %v", err)
	}
	if current.Seq != 5 || current.BarrierID != barrier.BarrierID {
		t.Fatalf("Barrier after regression = %+v, want the untouched sequence 5 barrier %q", current, barrier.BarrierID)
	}
	mustGet(t, g, "tenant-1", "cfg/x", "keep-v6")
	stats := g.Stats()
	if stats.Valid != 1 || stats.Stale != 0 || stats.Barriers != 1 || stats.Events != 1 {
		t.Fatalf("Stats after rejected regression = %+v, want one valid entry and one barrier", stats)
	}
}

func TestSameSequenceIsIdempotent(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/x", 4, "value-v4")
	first := mustInvalidate(t, g, "tenant-1", "cfg", 5)
	if events := g.AuditEvents("tenant-1"); len(events) != 1 {
		t.Fatalf("AuditEvents after the first barrier = %d, want 1", len(events))
	}
	second := mustInvalidate(t, g, "tenant-1", "cfg", 5)
	if second.BarrierID != first.BarrierID || second.Seq != 5 || second.State != impl.BarrierEffective {
		t.Fatalf("repeated barrier = %+v, want the original barrier %q", second, first.BarrierID)
	}
	if events := g.AuditEvents("tenant-1"); len(events) != 1 {
		t.Fatalf("AuditEvents after a repeated barrier = %d, want 1", len(events))
	}
	if _, err := g.Get("tenant-1", "cfg/x"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of the invalidated entry error = %v, want ErrKeyNotFound", err)
	}
	mustWrite(t, g, "tenant-1", "cfg/x", 6, "value-v6")
	mustGet(t, g, "tenant-1", "cfg/x", "value-v6")
}

func TestStaleWriteRejectedByWatermark(t *testing.T) {
	g := newGuard(t)
	mustInvalidate(t, g, "tenant-1", "cfg", 5)
	wantError(t, g.Write("tenant-1", "cfg/x", 5, "equal"), impl.ErrStaleWrite, "Write at the watermark")
	wantError(t, g.Write("tenant-1", "cfg/x", 4, "lower"), impl.ErrStaleWrite, "Write below the watermark")
	if _, err := g.Get("tenant-1", "cfg/x"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get after rejected writes error = %v, want ErrKeyNotFound", err)
	}
	wantError(t, g.Write("tenant-1", "cfg/nested/deep", 4, "deep"), impl.ErrStaleWrite, "Write below a covering prefix watermark")
	mustWrite(t, g, "tenant-1", "cfg/nested/deep", 7, "deep-v7")
	mustGet(t, g, "tenant-1", "cfg/nested/deep", "deep-v7")
	stats := g.Stats()
	if stats.Entries != 1 || stats.Valid != 1 {
		t.Fatalf("Stats after the accepted write = %+v, want one valid entry", stats)
	}
}

func TestBarrierInvalidatesOnlyOlderEntries(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/old", 4, "old-v4")
	mustWrite(t, g, "tenant-1", "cfg/new", 6, "new-v6")
	barrier := mustInvalidate(t, g, "tenant-1", "cfg", 5)
	if barrier.Seq != 5 {
		t.Fatalf("barrier sequence = %d, want 5", barrier.Seq)
	}
	if _, err := g.Get("tenant-1", "cfg/old"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of the older entry error = %v, want ErrKeyNotFound", err)
	}
	mustGet(t, g, "tenant-1", "cfg/new", "new-v6")
	stats := g.Stats()
	if stats.Entries != 2 || stats.Valid != 1 || stats.Stale != 1 {
		t.Fatalf("Stats after the barrier = %+v, want one valid and one stale entry", stats)
	}
}

func TestPrefixBarrierOnNestedKeys(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/tls/cert", 4, "cert-v4")
	mustWrite(t, g, "tenant-1", "cfg/tls/key", 4, "key-v4")
	mustWrite(t, g, "tenant-1", "cfg/dns/zone", 4, "zone-v4")
	mustInvalidate(t, g, "tenant-1", "cfg/tls", 5)
	if _, err := g.Get("tenant-1", "cfg/tls/cert"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of an invalidated nested entry error = %v, want ErrKeyNotFound", err)
	}
	if _, err := g.Get("tenant-1", "cfg/tls/key"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of the second invalidated nested entry error = %v, want ErrKeyNotFound", err)
	}
	mustGet(t, g, "tenant-1", "cfg/dns/zone", "zone-v4")
	mustWrite(t, g, "tenant-1", "cfg/tls/cert", 6, "cert-v6")
	mustGet(t, g, "tenant-1", "cfg/tls/cert", "cert-v6")
	stats := g.Stats()
	if stats.Entries != 3 || stats.Valid != 2 || stats.Stale != 1 {
		t.Fatalf("Stats after the prefix barrier = %+v, want two valid and one stale entry", stats)
	}
}

func TestTenantIsolation(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/x", 4, "one")
	mustWrite(t, g, "tenant-2", "cfg/x", 4, "two")
	mustInvalidate(t, g, "tenant-1", "cfg", 5)
	if _, err := g.Get("tenant-1", "cfg/x"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of the invalidated tenant entry error = %v, want ErrKeyNotFound", err)
	}
	mustGet(t, g, "tenant-2", "cfg/x", "two")
	if _, err := g.Barrier("tenant-2", "cfg"); !errors.Is(err, impl.ErrBarrierNotFound) {
		t.Fatalf("Barrier on the untouched tenant error = %v, want ErrBarrierNotFound", err)
	}
	mustInvalidate(t, g, "tenant-2", "cfg", 5)
	if _, err := g.Get("tenant-2", "cfg/x"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get after the second tenant barrier error = %v, want ErrKeyNotFound", err)
	}
	if events := g.AuditEvents("tenant-1"); len(events) != 1 {
		t.Fatalf("tenant-1 audit events = %d, want 1", len(events))
	}
	if events := g.AuditEvents("tenant-2"); len(events) != 1 {
		t.Fatalf("tenant-2 audit events = %d, want 1", len(events))
	}
	stats := g.Stats()
	if stats.Tenants != 2 || stats.Entries != 2 || stats.Stale != 2 || stats.Valid != 0 {
		t.Fatalf("Stats after two tenant barriers = %+v, want two stale entries", stats)
	}
}

func TestPrefixValidation(t *testing.T) {
	g := newGuard(t)
	for _, prefix := range []string{"", "/cfg", "cfg/", "cfg//tls"} {
		if _, err := g.InvalidatePrefix("tenant-1", prefix, 5); !errors.Is(err, impl.ErrPrefixInvalid) {
			t.Fatalf("InvalidatePrefix(%q) error = %v, want ErrPrefixInvalid", prefix, err)
		}
	}
	if _, err := g.ListStale("tenant-1", ""); !errors.Is(err, impl.ErrPrefixInvalid) {
		t.Fatalf("ListStale with a blank prefix error = %v, want ErrPrefixInvalid", err)
	}
	if _, err := g.Get("tenant-1", "cfg/missing"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of a missing key error = %v, want ErrKeyNotFound", err)
	}
	mustInvalidate(t, g, "tenant-1", "cfg", 5)
	stale, err := g.ListStale("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("ListStale failed: %v", err)
	}
	if len(stale) != 0 {
		t.Fatalf("ListStale on a prefix without entries = %v, want an empty list", stale)
	}
}

func TestReplayKeepsNewerWrites(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/x", 4, "value-v4")
	barrier := mustInvalidate(t, g, "tenant-1", "cfg", 5)
	mustWrite(t, g, "tenant-1", "cfg/x", 6, "value-v6")

	if err := g.ReplayBarrier(barrier.BarrierID); err != nil {
		t.Fatalf("ReplayBarrier failed: %v", err)
	}
	mustGet(t, g, "tenant-1", "cfg/x", "value-v6")
	current, err := g.Barrier("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("Barrier after replay failed: %v", err)
	}
	if current.Seq != 5 {
		t.Fatalf("watermark after replay = %d, want 5", current.Seq)
	}
	if err := g.ReplayBarrier(barrier.BarrierID); err != nil {
		t.Fatalf("second ReplayBarrier failed: %v", err)
	}
	mustGet(t, g, "tenant-1", "cfg/x", "value-v6")
	if events := g.AuditEvents("tenant-1"); len(events) != 2 {
		t.Fatalf("AuditEvents after repeated replays = %d, want 2", len(events))
	}
}

func TestReplayUnknownAndSurpassedBarrier(t *testing.T) {
	g := newGuard(t)
	wantError(t, g.ReplayBarrier("br-999"), impl.ErrBarrierNotFound, "ReplayBarrier of an unknown barrier")
	if events := g.AuditEvents("tenant-1"); len(events) != 0 {
		t.Fatalf("AuditEvents after a failed replay = %d, want 0", len(events))
	}
	mustWrite(t, g, "tenant-1", "cfg/x", 3, "value-v3")
	older := mustInvalidate(t, g, "tenant-1", "cfg", 5)
	mustInvalidate(t, g, "tenant-1", "cfg", 7)
	if events := g.AuditEvents("tenant-1"); len(events) != 2 {
		t.Fatalf("AuditEvents after two barriers = %d, want 2", len(events))
	}
	if err := g.ReplayBarrier(older.BarrierID); err != nil {
		t.Fatalf("ReplayBarrier of a surpassed barrier failed: %v", err)
	}
	if events := g.AuditEvents("tenant-1"); len(events) != 3 {
		t.Fatalf("AuditEvents after the first replay = %d, want 3", len(events))
	}
	if err := g.ReplayBarrier(older.BarrierID); err != nil {
		t.Fatalf("second ReplayBarrier of a surpassed barrier failed: %v", err)
	}
	if events := g.AuditEvents("tenant-1"); len(events) != 3 {
		t.Fatalf("AuditEvents after a repeated replay = %d, want 3", len(events))
	}
	current, err := g.Barrier("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("Barrier after replays failed: %v", err)
	}
	if current.Seq != 7 {
		t.Fatalf("watermark after replays = %d, want 7", current.Seq)
	}
	mustWrite(t, g, "tenant-1", "cfg/x", 8, "value-v8")
	if err := g.ReplayBarrier(older.BarrierID); err != nil {
		t.Fatalf("ReplayBarrier after a newer write failed: %v", err)
	}
	mustGet(t, g, "tenant-1", "cfg/x", "value-v8")
}

func TestListStaleStableOrderAndReadOnly(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/z", 2, "z-v2")
	mustWrite(t, g, "tenant-1", "cfg/b", 2, "b-v2")
	mustWrite(t, g, "tenant-1", "cfg/m", 2, "m-v2")
	mustWrite(t, g, "tenant-1", "cfg/q", 2, "q-v2")
	mustInvalidate(t, g, "tenant-1", "cfg", 3)

	want := []string{"cfg/b", "cfg/m", "cfg/q", "cfg/z"}
	first, err := g.ListStale("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("ListStale failed: %v", err)
	}
	if !reflect.DeepEqual(first, want) {
		t.Fatalf("ListStale = %v, want %v", first, want)
	}
	second, err := g.ListStale("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("second ListStale failed: %v", err)
	}
	if !reflect.DeepEqual(second, want) {
		t.Fatalf("repeated ListStale = %v, want %v", second, want)
	}
	current, err := g.Barrier("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("Barrier after ListStale failed: %v", err)
	}
	if current.Seq != 3 {
		t.Fatalf("watermark after ListStale = %d, want 3", current.Seq)
	}
	if events := g.AuditEvents("tenant-1"); len(events) != 1 {
		t.Fatalf("AuditEvents after ListStale = %d, want 1", len(events))
	}
	if _, err := g.Get("tenant-1", "cfg/b"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get after ListStale error = %v, want ErrKeyNotFound", err)
	}
	empty, err := g.ListStale("tenant-1", "other")
	if err != nil {
		t.Fatalf("ListStale on an unrelated prefix failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("ListStale on an unrelated prefix = %v, want an empty list", empty)
	}
}

func TestSnapshotRestoreKeepsWatermarksAndEntries(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/x", 4, "x-v4")
	mustWrite(t, g, "tenant-1", "cfg/y", 6, "y-v6")
	mustInvalidate(t, g, "tenant-1", "cfg", 5)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	mustWrite(t, g, "tenant-1", "cfg/z", 7, "z-v7")
	mustInvalidate(t, g, "tenant-1", "cfg", 9)

	restored := newGuard(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current, err := restored.Barrier("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("Barrier after Restore failed: %v", err)
	}
	if current.Seq != 5 {
		t.Fatalf("watermark after Restore = %d, want 5", current.Seq)
	}
	if _, err := restored.Get("tenant-1", "cfg/x"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of the stale restored entry error = %v, want ErrKeyNotFound", err)
	}
	mustGet(t, restored, "tenant-1", "cfg/y", "y-v6")
	if _, err := restored.Get("tenant-1", "cfg/z"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of a post-snapshot entry error = %v, want ErrKeyNotFound", err)
	}
	stale, err := restored.ListStale("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("ListStale after Restore failed: %v", err)
	}
	if !reflect.DeepEqual(stale, []string{"cfg/x"}) {
		t.Fatalf("ListStale after Restore = %v, want [cfg/x]", stale)
	}

	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	mustGet(t, restored, "tenant-1", "cfg/y", "y-v6")
	after, err := restored.Barrier("tenant-1", "cfg")
	if err != nil {
		t.Fatalf("Barrier after rejected Restore failed: %v", err)
	}
	if after.Seq != 5 || after.BarrierID != current.BarrierID {
		t.Fatalf("Barrier after rejected Restore = %+v, want the sequence 5 barrier %q", after, current.BarrierID)
	}
	if err := restored.ReplayBarrier(current.BarrierID); err != nil {
		t.Fatalf("ReplayBarrier after Restore failed: %v", err)
	}
	beforeEvents := len(restored.AuditEvents("tenant-1"))
	if err := restored.ReplayBarrier(current.BarrierID); err != nil {
		t.Fatalf("second ReplayBarrier after Restore failed: %v", err)
	}
	if got := len(restored.AuditEvents("tenant-1")); got != beforeEvents {
		t.Fatalf("audit events after a repeated replay = %d, want %d", got, beforeEvents)
	}
	mustGet(t, restored, "tenant-1", "cfg/y", "y-v6")
}

func TestConcurrentReadersSeeWholeEntries(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-1", "cfg/x", 3, "before")
	type observation struct {
		value string
		err   error
	}
	const readers = 8
	const loops = 150
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				value, err := g.Get("tenant-1", "cfg/x")
				out <- observation{value: value, err: err}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustInvalidate(t, g, "tenant-1", "cfg", 5)
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		switch {
		case obs.err == nil && obs.value == "before":
		case errors.Is(obs.err, impl.ErrKeyNotFound) && obs.value == "":
		default:
			t.Fatalf("observed a mixed read value=%q error=%v", obs.value, obs.err)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d reads, want %d", seen, readers*loops)
	}
}
