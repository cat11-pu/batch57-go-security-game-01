package task

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-06"
)

func testConfig() impl.Config {
	return impl.Config{
		Levels:       2,
		LevelCap:     4096,
		MaxKeyLen:    64,
		MaxValueSize: 1 << 16,
		MaxVersion:   1 << 40,
	}
}

func newTestCache(t *testing.T, cfg impl.Config) *impl.FenceCache {
	t.Helper()
	c, err := impl.NewFenceCache(cfg)
	if err != nil {
		t.Fatalf("NewFenceCache failed: %v", err)
	}
	if c == nil {
		t.Fatal("NewFenceCache returned nil")
	}
	return c
}

func mustPut(t *testing.T, c *impl.FenceCache, level int, key string, value []byte, version uint64) {
	t.Helper()
	if err := c.Put(level, key, value, version); err != nil {
		t.Fatalf("Put(%d, %q, %d) failed: %v", level, key, version, err)
	}
}

func TestNewFenceCacheRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{Levels: -1, LevelCap: 1, MaxKeyLen: 1, MaxValueSize: 1, MaxVersion: 1},
		{Levels: 17, LevelCap: 1, MaxKeyLen: 1, MaxValueSize: 1, MaxVersion: 1},
		{Levels: 1, LevelCap: 0, MaxKeyLen: 1, MaxValueSize: 1, MaxVersion: 1},
		{Levels: 1, LevelCap: 1, MaxKeyLen: 0, MaxValueSize: 1, MaxVersion: 1},
		{Levels: 1, LevelCap: 1, MaxKeyLen: 1, MaxValueSize: 0, MaxVersion: 1},
		{Levels: 1, LevelCap: 1, MaxKeyLen: 1, MaxValueSize: 1, MaxVersion: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewFenceCache(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestInvalidArgumentsRejectedAcrossAPI(t *testing.T) {
	cfg := testConfig()
	cfg.MaxKeyLen = 8
	cfg.MaxValueSize = 16
	c := newTestCache(t, cfg)
	if err := c.Put(-1, "a", nil, 1); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("negative level: got %v", err)
	}
	if err := c.Put(2, "a", nil, 1); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("level past last tier: got %v", err)
	}
	if err := c.Put(0, "", nil, 1); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("empty key: got %v", err)
	}
	if err := c.Put(0, "123456789", nil, 1); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("over long key: got %v", err)
	}
	if err := c.Put(0, "a", make([]byte, 17), 1); !errors.Is(err, impl.ErrValueTooLarge) {
		t.Fatalf("over long value: got %v", err)
	}
	if _, err := c.Fence(""); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("empty key fence: got %v", err)
	}
	if _, err := c.Fence("123456789"); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("over long key fence: got %v", err)
	}
	if _, err := c.KeyInfo(""); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("empty key info: got %v", err)
	}
	if _, err := c.LevelStats(-1); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("negative level stats: got %v", err)
	}
	if _, err := c.LevelStats(2); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("level stats past last tier: got %v", err)
	}
	mustPut(t, c, 0, "12345678", make([]byte, 16), 1)
	if c.Stats().Puts != 1 {
		t.Fatalf("boundary put not counted: %+v", c.Stats())
	}
}

func TestPutRejectsInvalidAndReusedVersions(t *testing.T) {
	c := newTestCache(t, testConfig())
	if err := c.Put(0, "a", nil, 0); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("version zero: got %v", err)
	}
	if err := c.Put(0, "a", nil, (1<<40)+1); !errors.Is(err, impl.ErrInvalidVersion) {
		t.Fatalf("version over max: got %v", err)
	}
	mustPut(t, c, 0, "a", []byte("one"), 5)
	if err := c.Put(0, "a", []byte("x"), 5); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("same version reuse: got %v", err)
	}
	if err := c.Put(0, "a", []byte("x"), 4); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("regressed version: got %v", err)
	}
	mustPut(t, c, 0, "a", []byte("two"), 6)
	got, err := c.Get(0, "a", 6)
	if err != nil || string(got) != "two" {
		t.Fatalf("value after new version: %q err=%v", got, err)
	}
	if f, _ := c.Fence("a"); f != 6 {
		t.Fatalf("fence=%d, want 6", f)
	}
}

func TestPutStoresNilValueAndRaisesFence(t *testing.T) {
	c := newTestCache(t, testConfig())
	info, err := c.KeyInfo("a")
	if err != nil || info.Present || info.Level != -1 || info.Fence != 0 || info.ValueSize != 0 {
		t.Fatalf("empty key info: %+v err=%v", info, err)
	}
	mustPut(t, c, 0, "a", nil, 1)
	info, err = c.KeyInfo("a")
	if err != nil || !info.Present || info.Level != 0 || info.Version != 1 || info.ValueSize != 0 || info.Fence != 1 {
		t.Fatalf("key info after nil put: %+v err=%v", info, err)
	}
	got, err := c.Get(0, "a", 1)
	if err != nil || len(got) != 0 {
		t.Fatalf("nil value read: %q err=%v", got, err)
	}
	if c.Stats().Puts != 1 {
		t.Fatalf("puts=%d, want 1", c.Stats().Puts)
	}
}

func TestRestoreMissingKeyKeepsFenceAndDropsStaleCopy(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "keep", []byte("k1"), 1)
	old, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	mustPut(t, c, 1, "a", []byte("fresh"), 3)
	if err := c.Invalidate("a", 5); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	mustPut(t, c, 0, "b", []byte("b2"), 2)
	if err := c.Restore(old); err != nil {
		t.Fatalf("restore older snapshot: %v", err)
	}
	if f, err := c.Fence("a"); err != nil || f != 5 {
		t.Fatalf("fence of missing key regressed: %d err=%v", f, err)
	}
	if f, err := c.Fence("b"); err != nil || f != 2 {
		t.Fatalf("fence of key absent from snapshot regressed: %d err=%v", f, err)
	}
	if err := c.Put(0, "a", []byte("replay"), 5); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("same version after rollback: got %v", err)
	}
	if err := c.Put(1, "a", []byte("replay"), 4); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("lower version after rollback: got %v", err)
	}
	info, _ := c.KeyInfo("a")
	if info.Present || info.Fence != 5 {
		t.Fatalf("stale copy resurrected: %+v", info)
	}
	if err := c.Put(0, "b", []byte("replay"), 2); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("version from newer key replayed: got %v", err)
	}
	got, err := c.Get(0, "keep", 1)
	if err != nil || string(got) != "k1" {
		t.Fatalf("valid snapshot copy not restored: %q err=%v", got, err)
	}
	mustPut(t, c, 0, "a", []byte("six"), 6)
	if f, _ := c.Fence("a"); f != 6 {
		t.Fatalf("fence=%d after fresh write, want 6", f)
	}
}

func TestPutMovesKeyAcrossLevels(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "a", []byte("one"), 1)
	mustPut(t, c, 1, "a", []byte("two"), 2)
	l0, _ := c.LevelStats(0)
	l1, _ := c.LevelStats(1)
	if l0.Entries != 0 || l1.Entries != 1 {
		t.Fatalf("occupancy after cross-tier put: l0=%+v l1=%+v", l0, l1)
	}
	if _, err := c.Get(0, "a", 1); !errors.Is(err, impl.ErrKeyMiss) {
		t.Fatalf("old tier lookup: got %v", err)
	}
	got, err := c.Get(1, "a", 1)
	if err != nil || string(got) != "two" {
		t.Fatalf("new tier lookup: %q err=%v", got, err)
	}
	info, _ := c.KeyInfo("a")
	if !info.Present || info.Level != 1 || info.Version != 2 {
		t.Fatalf("key info: %+v", info)
	}
}

func TestGetOnlyHitsRequestedLevel(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 1, "a", []byte("deep"), 1)
	if _, err := c.Get(0, "a", 1); !errors.Is(err, impl.ErrKeyMiss) {
		t.Fatalf("shallow lookup: got %v", err)
	}
	got, err := c.Get(1, "a", 1)
	if err != nil || string(got) != "deep" {
		t.Fatalf("requested tier lookup: %q err=%v", got, err)
	}
	stats := c.Stats()
	if stats.Gets != 2 || stats.Misses != 1 || stats.Hits != 1 {
		t.Fatalf("get counters: %+v", stats)
	}
}

func TestGetRejectsStaleRead(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "a", []byte("data"), 2)
	if _, err := c.Get(0, "a", 3); !errors.Is(err, impl.ErrStaleRead) {
		t.Fatalf("stale read: got %v", err)
	}
	stats := c.Stats()
	if stats.StaleReads != 1 || stats.Hits != 0 {
		t.Fatalf("stale read counters: %+v", stats)
	}
	got, err := c.Get(0, "a", 2)
	if err != nil || string(got) != "data" {
		t.Fatalf("exact version read: %q err=%v", got, err)
	}
	if c.Stats().Hits != 1 {
		t.Fatalf("hits=%d, want 1", c.Stats().Hits)
	}
}

func TestGetReturnsDetachedCopy(t *testing.T) {
	c := newTestCache(t, testConfig())
	src := []byte("xyz")
	mustPut(t, c, 0, "a", src, 1)
	src[0] = 'q'
	got, err := c.Get(0, "a", 1)
	if err != nil || string(got) != "xyz" {
		t.Fatalf("stored value aliases caller slice: %q err=%v", got, err)
	}
	got[0] = 'z'
	again, err := c.Get(0, "a", 1)
	if err != nil || string(again) != "xyz" {
		t.Fatalf("returned value aliases stored slice: %q err=%v", again, err)
	}
}

func TestInvalidateDropsEntryAndRaisesFence(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 1, "a", []byte("v"), 1)
	if err := c.Invalidate("a", 7); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	info, _ := c.KeyInfo("a")
	if info.Present || info.Level != -1 || info.Fence != 7 {
		t.Fatalf("key info after invalidate: %+v", info)
	}
	st, _ := c.LevelStats(1)
	if st.Entries != 0 {
		t.Fatalf("tier not cleared: %+v", st)
	}
	if _, err := c.Get(1, "a", 1); !errors.Is(err, impl.ErrKeyMiss) {
		t.Fatalf("read after invalidate: got %v", err)
	}
	if c.Stats().Invalidations != 1 {
		t.Fatalf("invalidations=%d, want 1", c.Stats().Invalidations)
	}
}

func TestInvalidateRejectsRegressedAndEqualVersion(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "a", []byte("keep"), 3)
	if err := c.Invalidate("a", 3); !errors.Is(err, impl.ErrVersionRegression) {
		t.Fatalf("equal version: got %v", err)
	}
	if err := c.Invalidate("a", 2); !errors.Is(err, impl.ErrVersionRegression) {
		t.Fatalf("regressed version: got %v", err)
	}
	info, _ := c.KeyInfo("a")
	if !info.Present || info.Version != 3 || info.Fence != 3 {
		t.Fatalf("state changed after rejected invalidate: %+v", info)
	}
	got, err := c.Get(0, "a", 3)
	if err != nil || string(got) != "keep" {
		t.Fatalf("read after rejected invalidate: %q err=%v", got, err)
	}
	if err := c.Invalidate("a", 4); err != nil {
		t.Fatalf("higher invalidate failed: %v", err)
	}
	info, _ = c.KeyInfo("a")
	if info.Present || info.Fence != 4 {
		t.Fatalf("state after accepted invalidate: %+v", info)
	}
}

func TestInvalidateUnknownKeyAdvancesFenceOnly(t *testing.T) {
	c := newTestCache(t, testConfig())
	if err := c.Invalidate("ghost", 5); err != nil {
		t.Fatalf("Invalidate unknown key failed: %v", err)
	}
	if f, err := c.Fence("ghost"); err != nil || f != 5 {
		t.Fatalf("fence=%d err=%v, want 5", f, err)
	}
	info, _ := c.KeyInfo("ghost")
	if info.Present || info.Level != -1 || info.Fence != 5 {
		t.Fatalf("key info: %+v", info)
	}
	if err := c.Put(0, "ghost", []byte("old"), 5); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("same version after invalidate: got %v", err)
	}
	if err := c.Put(0, "ghost", []byte("old"), 4); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("lower version after invalidate: got %v", err)
	}
	mustPut(t, c, 0, "ghost", []byte("late"), 6)
	got, err := c.Get(0, "ghost", 6)
	if err != nil || string(got) != "late" {
		t.Fatalf("read after repopulate: %q err=%v", got, err)
	}
	if c.Stats().Invalidations != 1 {
		t.Fatalf("invalidations=%d, want 1", c.Stats().Invalidations)
	}
}

func TestRestoreMissingLevelClearsOldTierAndNoDoubleCount(t *testing.T) {
	cfg := testConfig()
	cfg.LevelCap = 4
	c := newTestCache(t, cfg)
	mustPut(t, c, 1, "a", []byte("a2"), 2)
	mustPut(t, c, 1, "b", []byte("b2"), 2)
	mustPut(t, c, 0, "c", []byte("c2"), 2)
	snap, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := c.Move("a", 0); err != nil {
		t.Fatalf("Move failed: %v", err)
	}
	mustPut(t, c, 1, "d", []byte("d2"), 2)
	if err := c.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := c.Get(0, "a", 2); !errors.Is(err, impl.ErrKeyMiss) {
		t.Fatalf("old tier copy survived restore: got %v", err)
	}
	got, err := c.Get(1, "a", 2)
	if err != nil || string(got) != "a2" {
		t.Fatalf("snapshot tier copy not restored: %q err=%v", got, err)
	}
	l0, _ := c.LevelStats(0)
	l1, _ := c.LevelStats(1)
	if l0.Entries != 1 || l1.Entries != 2 || l0.Entries+l1.Entries != 3 {
		t.Fatalf("occupancy after restore: l0=%+v l1=%+v", l0, l1)
	}
	if f, _ := c.Fence("d"); f != 2 {
		t.Fatalf("fence of dropped key d=%d, want 2", f)
	}
	if err := c.Put(1, "d", nil, 2); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("dropped key replayed at its old version: got %v", err)
	}
	mustPut(t, c, 0, "e", nil, 2)
	mustPut(t, c, 0, "f", nil, 2)
	mustPut(t, c, 0, "g", nil, 2)
	if err := c.Put(0, "h", nil, 2); !errors.Is(err, impl.ErrLevelFull) {
		t.Fatalf("capacity not exact after restore: got %v", err)
	}
	if err := c.Evict(0, "c"); err != nil {
		t.Fatalf("Evict failed: %v", err)
	}
	mustPut(t, c, 0, "h", nil, 2)
}

func TestMoveEntryBetweenLevels(t *testing.T) {
	c := newTestCache(t, testConfig())
	if err := c.Move("missing", 0); !errors.Is(err, impl.ErrKeyMiss) {
		t.Fatalf("unknown entry: got %v", err)
	}
	if err := c.Move("", 0); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("empty key: got %v", err)
	}
	if err := c.Move("a", 2); !errors.Is(err, impl.ErrInvalidLevel) {
		t.Fatalf("bad level: got %v", err)
	}
	mustPut(t, c, 1, "a", []byte("v"), 1)
	if err := c.Move("a", 1); err != nil {
		t.Fatalf("same-tier move failed: %v", err)
	}
	if c.Stats().Moves != 0 {
		t.Fatalf("same-tier move counted: moves=%d", c.Stats().Moves)
	}
	if err := c.Move("a", 0); err != nil {
		t.Fatalf("Move failed: %v", err)
	}
	info, _ := c.KeyInfo("a")
	if !info.Present || info.Level != 0 {
		t.Fatalf("key info after move: %+v", info)
	}
	if _, err := c.Get(1, "a", 1); !errors.Is(err, impl.ErrKeyMiss) {
		t.Fatalf("source tier after move: got %v", err)
	}
	got, err := c.Get(0, "a", 1)
	if err != nil || string(got) != "v" {
		t.Fatalf("target tier after move: %q err=%v", got, err)
	}
	if c.Stats().Moves != 1 {
		t.Fatalf("moves=%d, want 1", c.Stats().Moves)
	}
}

func TestMoveRejectsFullTargetLevelAtomically(t *testing.T) {
	cfg := testConfig()
	cfg.LevelCap = 2
	c := newTestCache(t, cfg)
	mustPut(t, c, 0, "a", nil, 1)
	mustPut(t, c, 0, "b", nil, 1)
	mustPut(t, c, 1, "c", nil, 1)
	if err := c.Move("c", 0); !errors.Is(err, impl.ErrLevelFull) {
		t.Fatalf("full target: got %v", err)
	}
	info, _ := c.KeyInfo("c")
	if !info.Present || info.Level != 1 {
		t.Fatalf("entry moved despite full target: %+v", info)
	}
	if _, err := c.Get(1, "c", 1); err != nil {
		t.Fatalf("source copy lost: %v", err)
	}
	if err := c.Evict(0, "a"); err != nil {
		t.Fatalf("Evict failed: %v", err)
	}
	if err := c.Move("c", 0); err != nil {
		t.Fatalf("Move after freeing room failed: %v", err)
	}
	l0, _ := c.LevelStats(0)
	if l0.Entries != 2 {
		t.Fatalf("level 0 entries=%d, want 2", l0.Entries)
	}
}

func TestInterleavedInvalidateRestoreAndWrite(t *testing.T) {
	cfg := testConfig()
	cfg.LevelCap = 4
	c := newTestCache(t, cfg)
	mustPut(t, c, 0, "hot", []byte("v1"), 1)
	old, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := c.Invalidate("hot", 2); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	var replayStale, newOK, newStale, restoreOK, hard int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Put(0, "hot", []byte("v1"), 1); errors.Is(err, impl.ErrStaleVersion) {
				atomic.AddInt64(&replayStale, 1)
			} else {
				atomic.AddInt64(&hard, 1)
			}
		}()
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := c.Put(0, "hot", []byte("v3"), 3)
			switch {
			case err == nil:
				atomic.AddInt64(&newOK, 1)
			case errors.Is(err, impl.ErrStaleVersion):
				atomic.AddInt64(&newStale, 1)
			default:
				atomic.AddInt64(&hard, 1)
			}
		}()
	}
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Restore(old); err != nil {
				atomic.AddInt64(&hard, 1)
				return
			}
			atomic.AddInt64(&restoreOK, 1)
		}()
	}
	wg.Wait()
	if hard != 0 || replayStale != 64 || newOK != 1 || newStale != 63 || restoreOK != 16 {
		t.Fatalf("replayStale=%d newOK=%d newStale=%d restoreOK=%d hard=%d",
			replayStale, newOK, newStale, restoreOK, hard)
	}
	if f, _ := c.Fence("hot"); f != 3 {
		t.Fatalf("fence after mixed round=%d, want 3", f)
	}
	info, _ := c.KeyInfo("hot")
	if info.Present && (info.Version != 3 || info.Level != 0) {
		t.Fatalf("resurrected hot copy: %+v", info)
	}
	got, err := c.Get(0, "hot", 1)
	switch {
	case err == nil:
		if string(got) != "v3" {
			t.Fatalf("stale hot copy readable: %q", got)
		}
	case errors.Is(err, impl.ErrKeyMiss):
	default:
		t.Fatalf("unexpected read error: %v", err)
	}
	if l0, _ := c.LevelStats(0); l0.Entries > 1 {
		t.Fatalf("hot key occupies %d copies at level 0", l0.Entries)
	}
	if l1, _ := c.LevelStats(1); l1.Entries != 0 {
		t.Fatalf("old tier copy survived: %+v", l1)
	}
	if err := c.Put(0, "hot", []byte("v1"), 1); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("v1 accepted after mixed round: %v", err)
	}
	if err := c.Put(0, "hot", []byte("v2"), 2); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("v2 accepted after mixed round: %v", err)
	}
	mustPut(t, c, 0, "hot", []byte("v4"), 4)
	if f, _ := c.Fence("hot"); f != 4 {
		t.Fatalf("fence=%d after v4, want 4", f)
	}
}

func TestEvictRemovesTargetEntryOnly(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "a", []byte("v"), 1)
	if err := c.Evict(1, "a"); !errors.Is(err, impl.ErrKeyMiss) {
		t.Fatalf("wrong tier evict: got %v", err)
	}
	info, _ := c.KeyInfo("a")
	if !info.Present {
		t.Fatal("entry disappeared after wrong-tier evict")
	}
	if err := c.Evict(0, "a"); err != nil {
		t.Fatalf("Evict failed: %v", err)
	}
	info, _ = c.KeyInfo("a")
	if info.Present || info.Level != -1 || info.Fence != 1 {
		t.Fatalf("key info after evict: %+v", info)
	}
	if err := c.Put(0, "a", []byte("v"), 1); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("evicted version replay: got %v", err)
	}
	mustPut(t, c, 0, "a", []byte("v2"), 2)
	if c.Stats().Evictions != 1 {
		t.Fatalf("evictions=%d, want 1", c.Stats().Evictions)
	}
}

func TestFlushClearsSingleLevel(t *testing.T) {
	cfg := testConfig()
	cfg.LevelCap = 2
	c := newTestCache(t, cfg)
	mustPut(t, c, 0, "a", nil, 1)
	mustPut(t, c, 0, "b", nil, 1)
	mustPut(t, c, 1, "c", nil, 1)
	if n := c.Flush(0); n != 2 {
		t.Fatalf("Flush(0)=%d, want 2", n)
	}
	l0, _ := c.LevelStats(0)
	if l0.Entries != 0 {
		t.Fatalf("level 0 entries=%d, want 0", l0.Entries)
	}
	info, _ := c.KeyInfo("c")
	if !info.Present || info.Level != 1 {
		t.Fatalf("other tier lost entry: %+v", info)
	}
	if n := c.Flush(0); n != 0 {
		t.Fatalf("second flush=%d, want 0", n)
	}
	if n := c.Flush(-1); n != 0 {
		t.Fatalf("negative level flush=%d, want 0", n)
	}
	if n := c.Flush(2); n != 0 {
		t.Fatalf("out of range flush=%d, want 0", n)
	}
	if f, _ := c.Fence("a"); f != 1 {
		t.Fatalf("fence after flush=%d, want 1", f)
	}
	if err := c.Put(0, "a", nil, 1); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("flushed version replay: got %v", err)
	}
	mustPut(t, c, 0, "a", nil, 2)
	if c.Stats().Flushes != 1 {
		t.Fatalf("flushes=%d, want 1", c.Stats().Flushes)
	}
}

func TestLevelFullDoesNotAdvanceFence(t *testing.T) {
	cfg := testConfig()
	cfg.LevelCap = 1
	c := newTestCache(t, cfg)
	mustPut(t, c, 0, "a", nil, 1)
	if err := c.Put(0, "b", []byte("x"), 5); !errors.Is(err, impl.ErrLevelFull) {
		t.Fatalf("full level: got %v", err)
	}
	if f, err := c.Fence("b"); err != nil || f != 0 {
		t.Fatalf("fence advanced by rejected put: %d err=%v", f, err)
	}
	info, _ := c.KeyInfo("b")
	if info.Present || info.Level != -1 {
		t.Fatalf("rejected key became present: %+v", info)
	}
	if err := c.Evict(0, "a"); err != nil {
		t.Fatalf("Evict failed: %v", err)
	}
	mustPut(t, c, 0, "b", []byte("x"), 1)
	if c.Stats().Rejects == 0 {
		t.Fatal("reject counter did not move")
	}
}

func TestRestoreRejectsEntryFenceMismatchAtomically(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "a", []byte("v"), 2)
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	entries := raw["entries"].([]interface{})
	first := entries[0].(map[string]interface{})
	first["version"] = float64(3)
	bad, _ := json.Marshal(raw)
	if err := c.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("version/fence mismatch: got %v", err)
	}
	info, _ := c.KeyInfo("a")
	if !info.Present || info.Version != 2 || info.Fence != 2 {
		t.Fatalf("state changed after bad restore: %+v", info)
	}
	var raw2 map[string]interface{}
	if err := json.Unmarshal(data, &raw2); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	delete(raw2["fences"].(map[string]interface{}), "a")
	bad2, _ := json.Marshal(raw2)
	if err := c.Restore(bad2); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("missing fence: got %v", err)
	}
	got, err := c.Get(0, "a", 2)
	if err != nil || string(got) != "v" {
		t.Fatalf("state changed after missing fence restore: %q err=%v", got, err)
	}
}

func TestRestoreRejectsDuplicateKeysAtomically(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "a", []byte("v"), 1)
	data, _ := c.Snapshot()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	entries := raw["entries"].([]interface{})
	raw["entries"] = append(entries, entries[0])
	bad, _ := json.Marshal(raw)
	if err := c.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("duplicate keys: got %v", err)
	}
	st, _ := c.LevelStats(0)
	if st.Entries != 1 {
		t.Fatalf("entries=%d after rejected duplicate restore", st.Entries)
	}
	got, err := c.Get(0, "a", 1)
	if err != nil || string(got) != "v" {
		t.Fatalf("state changed after duplicate restore: %q err=%v", got, err)
	}
}

func TestRestoreRejectsBadLevelAndOversizeValueAtomically(t *testing.T) {
	cfg := testConfig()
	cfg.MaxValueSize = 8
	c := newTestCache(t, cfg)
	mustPut(t, c, 0, "a", []byte("v"), 1)
	data, _ := c.Snapshot()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	raw["entries"].([]interface{})[0].(map[string]interface{})["level"] = float64(9)
	bad, _ := json.Marshal(raw)
	if err := c.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("out of range level: got %v", err)
	}
	var raw2 map[string]interface{}
	if err := json.Unmarshal(data, &raw2); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	raw2["entries"].([]interface{})[0].(map[string]interface{})["value"] = base64.StdEncoding.EncodeToString(make([]byte, 9))
	bad2, _ := json.Marshal(raw2)
	if err := c.Restore(bad2); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("oversize value: got %v", err)
	}
	st, _ := c.LevelStats(0)
	if st.Entries != 1 {
		t.Fatalf("entries=%d after rejected restores", st.Entries)
	}
	got, err := c.Get(0, "a", 1)
	if err != nil || string(got) != "v" {
		t.Fatalf("state changed after rejected restores: %q err=%v", got, err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "a", []byte("aa"), 2)
	mustPut(t, c, 1, "b", []byte("bbb"), 1)
	if err := c.Invalidate("c", 4); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newTestCache(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	aInfo, err := other.KeyInfo("a")
	if err != nil || !aInfo.Present || aInfo.Level != 0 || aInfo.Version != 2 || aInfo.ValueSize != 2 {
		t.Fatalf("restored a: %+v err=%v", aInfo, err)
	}
	bInfo, _ := other.KeyInfo("b")
	if !bInfo.Present || bInfo.Level != 1 || bInfo.Version != 1 {
		t.Fatalf("restored b: %+v", bInfo)
	}
	cInfo, _ := other.KeyInfo("c")
	if cInfo.Present || cInfo.Fence != 4 {
		t.Fatalf("restored fence-only key: %+v", cInfo)
	}
	if st, _ := other.LevelStats(0); st.Entries != 1 {
		t.Fatalf("level 0 entries=%d, want 1", st.Entries)
	}
	stats := other.Stats()
	if stats.Puts != 2 || stats.Invalidations != 1 || stats.Restores != 1 {
		t.Fatalf("restored stats: %+v", stats)
	}
	got, err := other.Get(0, "a", 2)
	if err != nil || string(got) != "aa" {
		t.Fatalf("restored value: %q err=%v", got, err)
	}
	if err := other.Put(0, "c", []byte("x"), 4); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("fence-only old version: got %v", err)
	}
	mustPut(t, other, 0, "c", []byte("x"), 5)
}

func TestConcurrentMixedWriteInvalidateRestore128(t *testing.T) {
	cfg := testConfig()
	cfg.LevelCap = 128
	c := newTestCache(t, cfg)
	const workers = 128
	var wg sync.WaitGroup
	var hard, restoreOK int64
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := fmt.Sprintf("mix-%03d", i)
			if err := c.Put(0, key, []byte("v1"), 1); err != nil {
				atomic.AddInt64(&hard, 1)
				return
			}
			data, err := c.Snapshot()
			if err != nil {
				atomic.AddInt64(&hard, 1)
				return
			}
			fresh, err := impl.NewFenceCache(cfg)
			if err != nil {
				atomic.AddInt64(&hard, 1)
				return
			}
			if err := fresh.Restore(data); err != nil {
				atomic.AddInt64(&hard, 1)
				return
			}
			atomic.AddInt64(&restoreOK, 1)
			if err := c.Invalidate(key, 2); err != nil {
				atomic.AddInt64(&hard, 1)
				return
			}
			if err := c.Put(0, key, []byte("v1"), 1); !errors.Is(err, impl.ErrStaleVersion) {
				atomic.AddInt64(&hard, 1)
				return
			}
			if err := c.Put(0, key, []byte("v3"), 3); err != nil {
				atomic.AddInt64(&hard, 1)
				return
			}
		}()
	}
	wg.Wait()
	if hard != 0 || restoreOK != workers {
		t.Fatalf("hard=%d restoreOK=%d, want 0/%d", hard, restoreOK, workers)
	}
	st, _ := c.LevelStats(0)
	if st.Entries != workers || st.Capacity != workers {
		t.Fatalf("level 0 stats after mixed load: %+v", st)
	}
	if l1, _ := c.LevelStats(1); l1.Entries != 0 {
		t.Fatalf("level 1 entries=%d, want 0", l1.Entries)
	}
	for i := 0; i < workers; i++ {
		key := fmt.Sprintf("mix-%03d", i)
		if f, err := c.Fence(key); err != nil || f != 3 {
			t.Fatalf("key %q fence=%d err=%v, want 3", key, f, err)
		}
		info, err := c.KeyInfo(key)
		if err != nil || !info.Present || info.Level != 0 || info.Version != 3 {
			t.Fatalf("key %q info: %+v err=%v", key, info, err)
		}
	}
	stats := c.Stats()
	if stats.Puts != 2*workers || stats.Invalidations != workers || stats.Restores != 0 {
		t.Fatalf("counters after mixed load: %+v", stats)
	}
}

func TestRestoreFailureAtomicNoFenceAdvanceNoCapacityLeak(t *testing.T) {
	cfg := testConfig()
	cfg.LevelCap = 2
	c := newTestCache(t, cfg)
	mustPut(t, c, 0, "a", []byte("av"), 1)
	mustPut(t, c, 0, "b", []byte("bv"), 1)
	if err := c.Invalidate("gone", 4); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	before := c.Stats()
	if err := c.Restore([]byte("{")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("truncated json: got %v", err)
	}
	if err := c.Restore([]byte("null")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("null json: got %v", err)
	}
	otherCfg := cfg
	otherCfg.LevelCap = 1
	other := newTestCache(t, otherCfg)
	foreignData, err := other.Snapshot()
	if err != nil {
		t.Fatalf("foreign snapshot: %v", err)
	}
	if err := c.Restore(foreignData); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("config mismatch: got %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	raw["format"] = float64(99)
	badFormat, _ := json.Marshal(raw)
	if err := c.Restore(badFormat); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("wrong format: got %v", err)
	}
	var raw2 map[string]interface{}
	if err := json.Unmarshal(data, &raw2); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	raw2["fences"].(map[string]interface{})["zzz"] = float64(9)
	entries := raw2["entries"].([]interface{})
	entries[0].(map[string]interface{})["version"] = float64(9)
	badLate, _ := json.Marshal(raw2)
	if err := c.Restore(badLate); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("late entry failure: got %v", err)
	}
	if after := c.Stats(); after != before {
		t.Fatalf("failed restores moved counters: before=%+v after=%+v", before, after)
	}
	if f, _ := c.Fence("zzz"); f != 0 {
		t.Fatalf("failed restore advanced fence for zzz: %d", f)
	}
	if f, _ := c.Fence("gone"); f != 4 {
		t.Fatalf("failed restore changed live fence: %d", f)
	}
	l0, _ := c.LevelStats(0)
	if l0.Entries != 2 {
		t.Fatalf("failed restore changed occupancy: %d", l0.Entries)
	}
	got, err := c.Get(0, "a", 1)
	if err != nil || string(got) != "av" {
		t.Fatalf("failed restore changed data: %q err=%v", got, err)
	}
	if err := c.Put(0, "c", nil, 1); !errors.Is(err, impl.ErrLevelFull) {
		t.Fatalf("capacity leaked after failed restores: got %v", err)
	}
	if err := c.Evict(0, "a"); err != nil {
		t.Fatalf("Evict failed: %v", err)
	}
	mustPut(t, c, 0, "c", nil, 1)
}

func TestRestorePreservesFenceAndRejectsOldVersionReuse(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "a", []byte("v2"), 2)
	if err := c.Invalidate("a", 5); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newTestCache(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if f, _ := other.Fence("a"); f != 5 {
		t.Fatalf("restored fence=%d, want 5", f)
	}
	if err := other.Put(0, "a", []byte("replay"), 5); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("same version after restore: got %v", err)
	}
	if err := other.Put(0, "a", []byte("replay"), 4); !errors.Is(err, impl.ErrStaleVersion) {
		t.Fatalf("lower version after restore: got %v", err)
	}
	mustPut(t, other, 0, "a", []byte("six"), 6)
	got, err := other.Get(0, "a", 6)
	if err != nil || string(got) != "six" {
		t.Fatalf("read after restored fence: %q err=%v", got, err)
	}
}

func TestConcurrentPut64ExactCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.Levels = 1
	cfg.LevelCap = 64
	c := newTestCache(t, cfg)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		key := fmt.Sprintf("k%02d", i)
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			if err := c.Put(0, key, []byte(key), 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}(key)
	}
	wg.Wait()
	if ok != 64 || bad != 0 {
		t.Fatalf("first wave ok=%d bad=%d, want 64/0", ok, bad)
	}
	st, _ := c.LevelStats(0)
	if st.Entries != 64 || st.Capacity != 64 {
		t.Fatalf("level stats: %+v", st)
	}
	var rejected int64
	for i := 0; i < 64; i++ {
		key := fmt.Sprintf("x%02d", i)
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			if err := c.Put(0, key, []byte(key), 1); errors.Is(err, impl.ErrLevelFull) {
				atomic.AddInt64(&rejected, 1)
			}
		}(key)
	}
	wg.Wait()
	if rejected != 64 {
		t.Fatalf("overflow rejects=%d, want 64", rejected)
	}
	for i := 0; i < 64; i++ {
		if f, _ := c.Fence(fmt.Sprintf("x%02d", i)); f != 0 {
			t.Fatalf("rejected key %d advanced fence to %d", i, f)
		}
	}
	if c.Stats().Puts != 64 {
		t.Fatalf("puts=%d, want 64", c.Stats().Puts)
	}
	if err := c.Evict(0, "k00"); err != nil {
		t.Fatalf("Evict failed: %v", err)
	}
	mustPut(t, c, 0, "x00", []byte("late"), 1)
}

func TestConcurrentInvalidateVersusStalePut128(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustPut(t, c, 0, "hot", []byte("base"), 1)
	var stalePut, invOK, invReg, hard int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := c.Put(0, "hot", []byte("replay"), 1)
			switch {
			case errors.Is(err, impl.ErrStaleVersion):
				atomic.AddInt64(&stalePut, 1)
			default:
				atomic.AddInt64(&hard, 1)
			}
		}()
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := c.Invalidate("hot", 2)
			switch {
			case err == nil:
				atomic.AddInt64(&invOK, 1)
			case errors.Is(err, impl.ErrVersionRegression):
				atomic.AddInt64(&invReg, 1)
			default:
				atomic.AddInt64(&hard, 1)
			}
		}()
	}
	wg.Wait()
	if stalePut != 64 || invOK != 1 || invReg != 63 || hard != 0 {
		t.Fatalf("stalePut=%d invOK=%d invReg=%d hard=%d", stalePut, invOK, invReg, hard)
	}
	if f, _ := c.Fence("hot"); f != 2 {
		t.Fatalf("fence=%d, want 2", f)
	}
	info, _ := c.KeyInfo("hot")
	if info.Present || info.Level != -1 {
		t.Fatalf("key survived invalidate: %+v", info)
	}
	if _, err := c.Get(0, "hot", 1); !errors.Is(err, impl.ErrKeyMiss) {
		t.Fatalf("read after invalidate: got %v", err)
	}
	stats := c.Stats()
	if stats.Puts != 1 || stats.Invalidations != 1 {
		t.Fatalf("mutating counters: %+v", stats)
	}
}

func TestTradeoffTrapFenceCapacityAndRestoreFailureUnder128(t *testing.T) {
	cfg := testConfig()
	cfg.Levels = 1
	cfg.LevelCap = 64
	c := newTestCache(t, cfg)
	leakBase := newTestCache(t, cfg)
	mustPut(t, leakBase, 0, "leak", []byte("x"), 9)
	leakData, err := leakBase.Snapshot()
	if err != nil {
		t.Fatalf("leak snapshot: %v", err)
	}
	var leakRaw map[string]interface{}
	if err := json.Unmarshal(leakData, &leakRaw); err != nil {
		t.Fatalf("unmarshal leak snapshot: %v", err)
	}
	leakRaw["entries"].([]interface{})[0].(map[string]interface{})["version"] = float64(10)
	corruptLeak, _ := json.Marshal(leakRaw)
	const writers = 128
	const rounds = 6
	var wg sync.WaitGroup
	var admitted, hardErr, replayRejected, readOK, restoreFailed int64
	var admittedKeys sync.Map
	for i := 0; i < writers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Restore(corruptLeak); errors.Is(err, impl.ErrInvalidSnapshot) {
				atomic.AddInt64(&restoreFailed, 1)
			} else {
				atomic.AddInt64(&hardErr, 1)
			}
			key := fmt.Sprintf("hot-%03d", i)
			admittedLocal := true
			for v := 1; v <= rounds; v++ {
				value := bytes.Repeat([]byte("v"), v)
				if err := c.Put(0, key, value, uint64(v)); err != nil {
					if !errors.Is(err, impl.ErrLevelFull) {
						atomic.AddInt64(&hardErr, 1)
					}
					admittedLocal = false
					break
				}
				got, err := c.Get(0, key, uint64(v))
				if err != nil || len(got) != v {
					atomic.AddInt64(&hardErr, 1)
					return
				}
				atomic.AddInt64(&readOK, 1)
				if err := c.Put(0, key, []byte("poison"), uint64(v)); !errors.Is(err, impl.ErrStaleVersion) {
					atomic.AddInt64(&hardErr, 1)
					return
				}
				atomic.AddInt64(&replayRejected, 1)
			}
			if admittedLocal {
				atomic.AddInt64(&admitted, 1)
				admittedKeys.Store(key, true)
				if f, err := c.Fence(key); err != nil || f != uint64(rounds) {
					atomic.AddInt64(&hardErr, 1)
				}
			}
		}()
	}
	wg.Wait()
	if hardErr != 0 {
		t.Fatalf("hard errors under load: %d", hardErr)
	}
	if restoreFailed != writers {
		t.Fatalf("failed restores=%d, want %d", restoreFailed, writers)
	}
	if admitted != 64 {
		t.Fatalf("admitted keys=%d, want exactly the 64-entry capacity", admitted)
	}
	if replayRejected != 64*rounds {
		t.Fatalf("replayed versions rejected=%d, want %d", replayRejected, 64*rounds)
	}
	if readOK != 64*rounds {
		t.Fatalf("read-your-write successes=%d, want %d", readOK, 64*rounds)
	}
	st, err := c.LevelStats(0)
	if err != nil || st.Entries != 64 || st.Capacity != 64 {
		t.Fatalf("level occupancy: %+v err=%v", st, err)
	}
	if f, _ := c.Fence("leak"); f != 0 {
		t.Fatalf("failed restores advanced leak fence: %d", f)
	}
	if stats := c.Stats(); stats.Puts != 64*rounds || stats.Restores != 0 {
		t.Fatalf("counters after trap: %+v", stats)
	}
	probe := ""
	admittedKeys.Range(func(k, _ interface{}) bool {
		probe = k.(string)
		return true
	})
	got, err := c.Get(0, probe, uint64(rounds))
	if err != nil || len(got) != rounds {
		t.Fatalf("latest payload for %q: len=%d err=%v", probe, len(got), err)
	}
	if _, err := c.Get(0, probe, uint64(rounds+1)); !errors.Is(err, impl.ErrStaleRead) {
		t.Fatalf("stale read against newer minimum: got %v", err)
	}
	rejectedKey := ""
	for i := 0; i < writers; i++ {
		key := fmt.Sprintf("hot-%03d", i)
		if _, ok := admittedKeys.Load(key); ok {
			continue
		}
		rejectedKey = key
		if f, _ := c.Fence(key); f != 0 {
			t.Fatalf("rejected key %q carries fence %d", key, f)
		}
		info, _ := c.KeyInfo(key)
		if info.Present {
			t.Fatalf("rejected key %q became present", key)
		}
	}
	if rejectedKey == "" {
		t.Fatal("expected some capacity-rejected keys")
	}
	if err := c.Evict(0, probe); err != nil {
		t.Fatalf("Evict probe failed: %v", err)
	}
	if err := c.Put(0, rejectedKey, []byte("late"), 1); err != nil {
		t.Fatalf("rejected key could not start after capacity freed: %v", err)
	}
}

func TestSnapshotDuringConcurrentMutationIsConsistent(t *testing.T) {
	cfg := testConfig()
	cfg.LevelCap = 128
	c := newTestCache(t, cfg)
	const workers = 16
	const iterations = 20
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				key := fmt.Sprintf("k%02d-%02d", i, j)
				if err := c.Put(0, key, []byte{byte(j)}, 1); err != nil {
					errCh <- err
					return
				}
				if _, err := c.Get(0, key, 1); err != nil {
					errCh <- err
					return
				}
				if err := c.Evict(0, key); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	for s := 0; s < 32; s++ {
		data, err := c.Snapshot()
		if err != nil {
			errCh <- err
			break
		}
		other := newTestCache(t, cfg)
		if err := other.Restore(data); err != nil {
			errCh <- err
			break
		}
		st, err := other.LevelStats(0)
		if err != nil || st.Entries > st.Capacity {
			errCh <- fmt.Errorf("restored occupancy %+v err=%v", st, err)
			break
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("snapshot/mutation inconsistency: %v", err)
	}
	st, _ := c.LevelStats(0)
	if st.Entries != 0 {
		t.Fatalf("final entries=%d, want 0", st.Entries)
	}
	stats := c.Stats()
	if stats.Puts != workers*iterations || stats.Hits != workers*iterations || stats.Evictions != workers*iterations {
		t.Fatalf("final counters: %+v", stats)
	}
}
