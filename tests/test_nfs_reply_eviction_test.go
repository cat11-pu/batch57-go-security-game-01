package task

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-14"
)

func mustCache(t *testing.T, capacity int) *impl.NfsReplyEviction {
	t.Helper()
	c, err := impl.NewNfsReplyEviction(capacity)
	if err != nil {
		t.Fatalf("NewNfsReplyEviction(%d) failed: %v", capacity, err)
	}
	if c == nil {
		t.Fatalf("NewNfsReplyEviction(%d) returned nil", capacity)
	}
	return c
}

func mustPut(t *testing.T, c *impl.NfsReplyEviction, slot int, seq, epoch uint64, reply string) {
	t.Helper()
	if err := c.Put(slot, seq, []byte(reply), epoch); err != nil {
		t.Fatalf("Put(%d, %d, %q, %d) failed: %v", slot, seq, reply, epoch, err)
	}
}

func mustGet(t *testing.T, c *impl.NfsReplyEviction, slot int, seq, epoch uint64) string {
	t.Helper()
	reply, hit, err := c.Get(slot, seq, epoch)
	if err != nil {
		t.Fatalf("Get(%d, %d, %d) failed: %v", slot, seq, epoch, err)
	}
	if !hit {
		t.Fatalf("Get(%d, %d, %d) reported a miss, want a hit", slot, seq, epoch)
	}
	return string(reply)
}

func entrySeqs(t *testing.T, c *impl.NfsReplyEviction) []uint64 {
	t.Helper()
	entries := c.Entries()
	seqs := make([]uint64, len(entries))
	for i, e := range entries {
		seqs[i] = e.Seq
	}
	return seqs
}

func hasAudit(audits []impl.AuditRecord, kind string, slot int, seq, epoch uint64) bool {
	for _, a := range audits {
		if a.Kind == kind && a.Slot == slot && a.Seq == seq && a.Epoch == epoch {
			return true
		}
	}
	return false
}

func TestNewRejectsNonPositiveCacheSize(t *testing.T) {
	if c, err := impl.NewNfsReplyEviction(0); !errors.Is(err, impl.ErrInvalidCacheSize) {
		t.Fatalf("NewNfsReplyEviction(0) = (%+v, %v), want ErrInvalidCacheSize", c, err)
	}
	if _, err := impl.NewNfsReplyEviction(-3); !errors.Is(err, impl.ErrInvalidCacheSize) {
		t.Fatalf("NewNfsReplyEviction(-3) error = %v, want ErrInvalidCacheSize", err)
	}
	c := mustCache(t, 3)
	if c.Size() != 0 {
		t.Fatalf("Size after construction = %d, want 0", c.Size())
	}
	if c.Watermark() != 0 {
		t.Fatalf("Watermark after construction = %d, want 0", c.Watermark())
	}
	stats := c.Stats()
	if stats.Capacity != 3 || stats.Size != 0 {
		t.Fatalf("Stats after construction = %+v, want capacity 3 with no entries", stats)
	}
}

func TestNegativeSlotIsRejectedWithoutStateChange(t *testing.T) {
	c := mustCache(t, 2)
	mustPut(t, c, 0, 1, 1, "r1")
	before := c.Entries()
	if err := c.Put(-1, 2, []byte("x"), 1); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("Put with slot -1 error = %v, want ErrBadSlot", err)
	}
	if _, _, err := c.Get(-2, 1, 1); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("Get with slot -2 error = %v, want ErrBadSlot", err)
	}
	if err := c.Evict(-3, 1); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("Evict with slot -3 error = %v, want ErrBadSlot", err)
	}
	if c.Size() != 1 || c.Watermark() != 0 {
		t.Fatalf("cache after rejected slots = size %d watermark %d, want 1 and 0", c.Size(), c.Watermark())
	}
	after := c.Entries()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("entries changed by rejected slots: before %+v after %+v", before, after)
	}
	if stats := c.Stats(); stats.Rejections != 3 {
		t.Fatalf("Stats.Rejections = %d, want 3", stats.Rejections)
	}
}

func TestPutBelowCapacityAndGetReturnsStoredReply(t *testing.T) {
	c := mustCache(t, 3)
	mustPut(t, c, 0, 10, 1, "alpha")
	mustPut(t, c, 1, 11, 2, "beta")
	if c.Size() != 2 {
		t.Fatalf("Size = %d, want 2", c.Size())
	}
	if got := mustGet(t, c, 0, 10, 1); got != "alpha" {
		t.Fatalf("Get(0, 10, 1) = %q, want %q", got, "alpha")
	}
	reply, hit, err := c.Get(0, 10, 1)
	if err != nil || !hit {
		t.Fatalf("Get(0, 10, 1) = (%q, %v, %v), want a hit", reply, hit, err)
	}
	if len(reply) != len("alpha") {
		t.Fatalf("cached reply = %q, want %q", reply, "alpha")
	}
	reply[0] = 'X'
	if got := mustGet(t, c, 0, 10, 1); got != "alpha" {
		t.Fatalf("cached reply was mutated through a returned slice: %q", got)
	}
	if got := mustGet(t, c, 1, 11, 2); got != "beta" {
		t.Fatalf("Get(1, 11, 2) = %q, want %q", got, "beta")
	}
	if c.Watermark() != 0 {
		t.Fatalf("Watermark after hits = %d, want 0", c.Watermark())
	}
	if stats := c.Stats(); stats.Hits != 4 || stats.Evictions != 0 {
		t.Fatalf("Stats after hits = %+v, want 4 hits and no eviction", stats)
	}
}

func TestDuplicatePutKeepsOneEntry(t *testing.T) {
	c := mustCache(t, 2)
	mustPut(t, c, 0, 7, 3, "first")
	mustPut(t, c, 0, 7, 3, "second")
	if c.Size() != 1 {
		t.Fatalf("Size after a repeated write = %d, want 1", c.Size())
	}
	if got := mustGet(t, c, 0, 7, 3); got != "second" {
		t.Fatalf("Get(0, 7, 3) = %q, want the latest reply %q", got, "second")
	}
	entries := c.Entries()
	if len(entries) != 1 {
		t.Fatalf("Entries length = %d, want 1", len(entries))
	}
	if entries[0].Slot != 0 || entries[0].Seq != 7 || entries[0].Epoch != 3 {
		t.Fatalf("entry = %+v, want slot 0 sequence 7 epoch 3", entries[0])
	}
	if string(entries[0].Reply) != "second" {
		t.Fatalf("stored reply = %q, want %q", entries[0].Reply, "second")
	}
	if c.Watermark() != 0 {
		t.Fatalf("Watermark after a repeated write = %d, want 0", c.Watermark())
	}
	if stats := c.Stats(); stats.Evictions != 0 || stats.Size != 1 {
		t.Fatalf("Stats after a repeated write = %+v, want one entry and no eviction", stats)
	}
}

func TestFullCacheEvictsEarliestCompleted(t *testing.T) {
	c := mustCache(t, 2)
	mustPut(t, c, 0, 20, 1, "a")
	mustPut(t, c, 1, 21, 1, "b")
	mustPut(t, c, 2, 22, 1, "c")
	if c.Watermark() != 20 {
		t.Fatalf("Watermark = %d, want the earliest completed sequence 20", c.Watermark())
	}
	if c.Size() != 2 {
		t.Fatalf("Size = %d, want the limit 2", c.Size())
	}
	if got := entrySeqs(t, c); !reflect.DeepEqual(got, []uint64{21, 22}) {
		t.Fatalf("held sequences = %v, want [21 22]", got)
	}
	if stats := c.Stats(); stats.Evictions != 1 {
		t.Fatalf("Stats.Evictions = %d, want 1", stats.Evictions)
	}
}

func TestExplicitEvictionLeavesOneFreeSlot(t *testing.T) {
	c := mustCache(t, 3)
	mustPut(t, c, 0, 30, 1, "a")
	mustPut(t, c, 0, 31, 1, "b")
	mustPut(t, c, 1, 32, 1, "c")
	if err := c.Evict(0, 30); err != nil {
		t.Fatalf("Evict(0, 30) failed: %v", err)
	}
	if c.Size() != 2 {
		t.Fatalf("Size after an eviction = %d, want the limit minus one (2)", c.Size())
	}
	if c.Watermark() != 30 {
		t.Fatalf("Watermark after an eviction = %d, want 30", c.Watermark())
	}
	if got := entrySeqs(t, c); !reflect.DeepEqual(got, []uint64{31, 32}) {
		t.Fatalf("held sequences after an eviction = %v, want [31 32]", got)
	}
	mustPut(t, c, 2, 33, 1, "d")
	if c.Size() != 3 {
		t.Fatalf("Size after the next write = %d, want the limit 3", c.Size())
	}
	if stats := c.Stats(); stats.Evictions != 1 {
		t.Fatalf("Stats.Evictions = %d, want 1", stats.Evictions)
	}
}

func TestWatermarkNeverDecreases(t *testing.T) {
	c := mustCache(t, 2)
	previous := uint64(0)
	for seq := uint64(100); seq <= 105; seq++ {
		mustPut(t, c, int(seq%5), seq, 1, fmt.Sprintf("r%d", seq))
		current := c.Watermark()
		if current < previous {
			t.Fatalf("Watermark moved back from %d to %d", previous, current)
		}
		previous = current
	}
	if previous != 103 {
		t.Fatalf("final Watermark = %d, want 103", previous)
	}
}

func TestOldReplyHitsUntilEvicted(t *testing.T) {
	c := mustCache(t, 3)
	mustPut(t, c, 0, 40, 1, "old")
	mustPut(t, c, 0, 41, 1, "new")
	if got := mustGet(t, c, 0, 40, 1); got != "old" {
		t.Fatalf("Get of the earlier sequence = %q, want %q before eviction", got, "old")
	}
	if err := c.Evict(0, 41); !errors.Is(err, impl.ErrNotEvictable) {
		t.Fatalf("Evict of the latest reply error = %v, want ErrNotEvictable", err)
	}
	if c.Size() != 2 {
		t.Fatalf("Size after a refused eviction = %d, want 2", c.Size())
	}
	if err := c.Evict(0, 40); err != nil {
		t.Fatalf("Evict of the earlier sequence failed: %v", err)
	}
	if c.Size() != 1 {
		t.Fatalf("Size after evicting the earlier sequence = %d, want 1", c.Size())
	}
	if c.Watermark() != 40 {
		t.Fatalf("Watermark = %d, want 40", c.Watermark())
	}
	if got := entrySeqs(t, c); !reflect.DeepEqual(got, []uint64{41}) {
		t.Fatalf("held sequences = %v, want [41]", got)
	}
}

func TestUnknownSequenceIsCacheMiss(t *testing.T) {
	c := mustCache(t, 2)
	reply, hit, err := c.Get(0, 99, 1)
	if !errors.Is(err, impl.ErrCacheMiss) {
		t.Fatalf("Get of an unknown sequence error = %v, want ErrCacheMiss", err)
	}
	if hit || reply != nil {
		t.Fatalf("Get of an unknown sequence = (%q, %v), want (nil, false)", reply, hit)
	}
	if c.Evicted(99) {
		t.Fatal("Evicted(99) = true for a sequence that was never cached")
	}
	if c.Size() != 0 {
		t.Fatalf("Size after a miss = %d, want 0", c.Size())
	}
	if stats := c.Stats(); stats.Misses != 1 {
		t.Fatalf("Stats.Misses = %d, want 1", stats.Misses)
	}
}

func TestHitDoesNotChangeCompletionOrder(t *testing.T) {
	c := mustCache(t, 2)
	mustPut(t, c, 0, 50, 1, "a")
	mustPut(t, c, 1, 51, 1, "b")
	if got := mustGet(t, c, 1, 51, 1); got != "b" {
		t.Fatalf("Get(1, 51, 1) = %q, want %q", got, "b")
	}
	if got := mustGet(t, c, 0, 50, 1); got != "a" {
		t.Fatalf("Get(0, 50, 1) = %q, want %q", got, "a")
	}
	mustPut(t, c, 2, 52, 1, "c")
	if c.Watermark() != 50 {
		t.Fatalf("Watermark = %d, want 50: hits must not move the completion order", c.Watermark())
	}
	if got := entrySeqs(t, c); !reflect.DeepEqual(got, []uint64{51, 52}) {
		t.Fatalf("held sequences = %v, want [51 52]", got)
	}
}

func TestAuditTrailRecordsFullEvictionAndRejection(t *testing.T) {
	c := mustCache(t, 1)
	mustPut(t, c, 0, 60, 4, "a")
	mustPut(t, c, 1, 61, 5, "b")
	audits := c.Audits()
	if !hasAudit(audits, impl.AuditCacheFull, 1, 61, 5) {
		t.Fatalf("audit trail %+v has no cache-full record for slot 1 sequence 61 epoch 5", audits)
	}
	if !hasAudit(audits, impl.AuditEvict, 0, 60, 4) {
		t.Fatalf("audit trail %+v has no eviction record for slot 0 sequence 60 epoch 4", audits)
	}
	if c.Size() != 1 {
		t.Fatalf("Size = %d, want 1: audit records must not consume cache entries", c.Size())
	}
	if err := c.Put(-1, 62, nil, 6); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("Put with slot -1 error = %v, want ErrBadSlot", err)
	}
	audits = c.Audits()
	if !hasAudit(audits, impl.AuditReject, -1, 62, 6) {
		t.Fatalf("audit trail %+v has no rejection record for slot -1 sequence 62 epoch 6", audits)
	}
	if c.Size() != 1 {
		t.Fatalf("Size after a rejection = %d, want 1", c.Size())
	}
	if stats := c.Stats(); stats.Audits != len(audits) {
		t.Fatalf("Stats.Audits = %d, want %d", stats.Audits, len(audits))
	}
}

func TestClearDropsEntriesAndAcceptsFreshWrites(t *testing.T) {
	c := mustCache(t, 2)
	mustPut(t, c, 0, 70, 1, "a")
	mustPut(t, c, 1, 71, 1, "b")
	if err := c.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if c.Size() != 0 {
		t.Fatalf("Size after Clear = %d, want 0", c.Size())
	}
	if entries := c.Entries(); len(entries) != 0 {
		t.Fatalf("Entries after Clear = %+v, want none", entries)
	}
	if _, _, err := c.Get(0, 70, 1); !errors.Is(err, impl.ErrCacheMiss) {
		t.Fatalf("Get after Clear error = %v, want ErrCacheMiss", err)
	}
	mustPut(t, c, 2, 72, 1, "c")
	mustPut(t, c, 3, 73, 1, "d")
	if c.Size() != 2 {
		t.Fatalf("Size after writes following Clear = %d, want 2", c.Size())
	}
	if got := entrySeqs(t, c); !reflect.DeepEqual(got, []uint64{72, 73}) {
		t.Fatalf("held sequences after Clear = %v, want [72 73]", got)
	}
}

func TestSnapshotRestoreKeepsOrderAndWatermark(t *testing.T) {
	c := mustCache(t, 3)
	mustPut(t, c, 0, 80, 2, "a")
	mustPut(t, c, 1, 81, 2, "b")
	mustPut(t, c, 2, 82, 2, "c")
	mustPut(t, c, 3, 83, 2, "d")
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	restored := mustCache(t, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Watermark() != 80 {
		t.Fatalf("restored Watermark = %d, want 80", restored.Watermark())
	}
	before := c.Entries()
	after := restored.Entries()
	if len(after) != len(before) {
		t.Fatalf("restored %d entries, want %d", len(after), len(before))
	}
	for i := range before {
		if before[i].Slot != after[i].Slot || before[i].Seq != after[i].Seq || before[i].Epoch != after[i].Epoch {
			t.Fatalf("entry %d after restore = %+v, want %+v", i, after[i], before[i])
		}
		if string(before[i].Reply) != string(after[i].Reply) {
			t.Fatalf("entry %d reply after restore = %q, want %q", i, after[i].Reply, before[i].Reply)
		}
		if i > 0 && after[i].Completed <= after[i-1].Completed {
			t.Fatalf("completion order after restore is not increasing: %+v", after)
		}
	}
	if got := mustGet(t, restored, 1, 81, 2); got != "b" {
		t.Fatalf("Get on the restored cache = %q, want %q", got, "b")
	}
	mustPut(t, restored, 4, 84, 2, "e")
	if restored.Watermark() != 81 {
		t.Fatalf("Watermark after the first write on the restored cache = %d, want 81", restored.Watermark())
	}
	if restored.Size() != 3 {
		t.Fatalf("restored Size = %d, want 3", restored.Size())
	}
}

func TestRestoreRejectsBrokenSnapshots(t *testing.T) {
	c := mustCache(t, 2)
	mustPut(t, c, 0, 90, 1, "a")
	before := c.Entries()
	broken := [][]byte{
		[]byte("{not-json"),
		nil,
		[]byte("[]"),
		[]byte(`{"capacity":0}`),
	}
	for _, data := range broken {
		if err := c.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", data, err)
		}
	}
	if c.Size() != 1 {
		t.Fatalf("Size after rejected restores = %d, want 1", c.Size())
	}
	if c.Watermark() != 0 {
		t.Fatalf("Watermark after rejected restores = %d, want 0", c.Watermark())
	}
	if after := c.Entries(); !reflect.DeepEqual(before, after) {
		t.Fatalf("entries changed by rejected restores: before %+v after %+v", before, after)
	}
	if got := mustGet(t, c, 0, 90, 1); got != "a" {
		t.Fatalf("Get after rejected restores = %q, want %q", got, "a")
	}
}

func TestConcurrentPutsKeepCountsAndWholeEntries(t *testing.T) {
	const capacity = 4
	const writers = 8
	c := mustCache(t, capacity)

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			seq := uint64(200 + i)
			if err := c.Put(i, seq, []byte(fmt.Sprintf("r%d", seq)), 7); err != nil {
				t.Errorf("concurrent Put(%d, %d) failed: %v", i, seq, err)
			}
		}(i)
	}

	stop := make(chan struct{})
	var readers sync.WaitGroup
	for r := 0; r < 4; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				entries := c.Entries()
				if len(entries) > capacity {
					t.Errorf("Entries returned %d entries, the limit is %d", len(entries), capacity)
				}
				for _, e := range entries {
					if e.Slot < 0 || e.Epoch != 7 || len(e.Reply) == 0 {
						t.Errorf("observed a half-written entry %+v", e)
					}
				}
				if size := c.Size(); size > capacity {
					t.Errorf("Size = %d, the limit is %d", size, capacity)
				}
				runtime.Gosched()
			}
		}()
	}

	close(start)
	wg.Wait()
	close(stop)
	readers.Wait()

	if c.Size() != capacity {
		t.Fatalf("Size after concurrent writes = %d, want %d", c.Size(), capacity)
	}
	stats := c.Stats()
	if stats.Evictions != writers-capacity {
		t.Fatalf("Stats.Evictions = %d, want %d", stats.Evictions, writers-capacity)
	}
	watermark := c.Watermark()
	if watermark < 200 || watermark > 207 {
		t.Fatalf("Watermark = %d, want a sequence between 200 and 207", watermark)
	}
	entries := c.Entries()
	if len(entries) != capacity {
		t.Fatalf("Entries length = %d, want %d", len(entries), capacity)
	}
	seen := make(map[uint64]struct{}, len(entries))
	for _, e := range entries {
		if _, duplicate := seen[e.Seq]; duplicate {
			t.Fatalf("sequence %d appears twice in the cache", e.Seq)
		}
		seen[e.Seq] = struct{}{}
		if len(e.Reply) == 0 {
			t.Fatalf("entry %+v has an empty reply", e)
		}
	}
}
