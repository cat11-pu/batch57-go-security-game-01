package task

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-21"
)

func testConfig() impl.Config {
	return impl.Config{MaxLayers: 8, MaxTiles: 4096, MaxBytes: 1 << 20, MaxTileBytes: 1 << 16}
}

func newTestCache(t *testing.T, cfg impl.Config) *impl.TileCache {
	t.Helper()
	c, err := impl.NewCache(cfg)
	if err != nil {
		t.Fatalf("NewCache failed: %v", err)
	}
	if c == nil {
		t.Fatal("NewCache returned nil")
	}
	return c
}

func mustLayer(t *testing.T, c *impl.TileCache, name string, budget int64) {
	t.Helper()
	if err := c.DeclareLayer(name, budget); err != nil {
		t.Fatalf("DeclareLayer(%q, %d) failed: %v", name, budget, err)
	}
}

func mustStore(t *testing.T, c *impl.TileCache, layer string, version uint64, x, y int, size int64, now uint64) uint64 {
	t.Helper()
	id, err := c.Store(layer, version, x, y, size, now)
	if err != nil {
		t.Fatalf("Store(%q, %d, %d, %d, %d, %d) failed: %v", layer, version, x, y, size, now, err)
	}
	return id
}

func tamperSnapshot(t *testing.T, data []byte, mutate func(map[string]interface{})) []byte {
	t.Helper()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	mutate(raw)
	out, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal tampered snapshot: %v", err)
	}
	return out
}

func snapshotLayers(t *testing.T, raw map[string]interface{}) []interface{} {
	t.Helper()
	layers, ok := raw["layers"].([]interface{})
	if !ok {
		t.Fatalf("snapshot has no layers array: %v", raw["layers"])
	}
	return layers
}

func TestNewCacheRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxLayers: -1, MaxTiles: 1, MaxBytes: 1, MaxTileBytes: 1},
		{MaxLayers: 1, MaxTiles: 0, MaxBytes: 1, MaxTileBytes: 1},
		{MaxLayers: 1, MaxTiles: 1, MaxBytes: 0, MaxTileBytes: 1},
		{MaxLayers: 1, MaxTiles: 1, MaxBytes: 1, MaxTileBytes: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewCache(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestDeclareLayerRejectsBadValuesAndDuplicate(t *testing.T) {
	c := newTestCache(t, testConfig())
	if err := c.DeclareLayer("", 10); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank layer name: got %v", err)
	}
	if err := c.DeclareLayer("a", 0); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("zero budget: got %v", err)
	}
	if err := c.DeclareLayer("a", -5); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("negative budget: got %v", err)
	}
	mustLayer(t, c, "a", 10)
	if err := c.DeclareLayer("a", 20); !errors.Is(err, impl.ErrLayerExists) {
		t.Fatalf("duplicate layer: got %v", err)
	}
	info, err := c.LayerInfo("a")
	if err != nil || info.Budget != 10 || info.Used != 0 || info.Version != 0 ||
		info.ActiveTiles != 0 || info.Occluded || info.OccludedBy != "" {
		t.Fatalf("unexpected layer info: %+v err=%v", info, err)
	}
}

func TestDeclareLayerEnforcesMaxLayers(t *testing.T) {
	cfg := testConfig()
	cfg.MaxLayers = 1
	c := newTestCache(t, cfg)
	mustLayer(t, c, "a", 10)
	if err := c.DeclareLayer("b", 10); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if c.Stats().Layers != 1 {
		t.Fatalf("layers=%d after rejection", c.Stats().Layers)
	}
}

func TestStoreRejectsUnknownLayer(t *testing.T) {
	c := newTestCache(t, testConfig())
	if _, err := c.Store("ghost", 0, 0, 0, 1, 0); !errors.Is(err, impl.ErrLayerUnknown) {
		t.Fatalf("expected ErrLayerUnknown, got %v", err)
	}
	if c.Stats().Rejected == 0 {
		t.Fatal("rejected counter did not move")
	}
	if c.Stats().ActiveTiles != 0 || c.Stats().BytesUsed != 0 {
		t.Fatalf("state changed on unknown layer: %+v", c.Stats())
	}
}

func TestStoreRejectsStaleVersion(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 10)
	id := mustStore(t, c, "a", 0, 0, 0, 4, 5)
	if _, err := c.Store("a", 1, 1, 0, 4, 5); !errors.Is(err, impl.ErrVersionStale) {
		t.Fatalf("future version: got %v", err)
	}
	if _, err := c.Store("a", 3, 1, 1, 4, 5); !errors.Is(err, impl.ErrVersionStale) {
		t.Fatalf("unknown future version: got %v", err)
	}
	info, _ := c.LayerInfo("a")
	if info.Used != 4 || info.ActiveTiles != 1 {
		t.Fatalf("state changed on stale version: %+v", info)
	}
	tile, _ := c.TileInfo(id)
	if !tile.Active || tile.Version != 0 {
		t.Fatalf("unexpected tile: %+v", tile)
	}
}

func TestStoreRejectsInvalidBytes(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTileBytes = 8
	c := newTestCache(t, cfg)
	mustLayer(t, c, "a", 64)
	cases := []struct {
		x, y int
		size int64
	}{
		{0, 0, 0},
		{0, 0, -1},
		{0, 0, 9},
		{-1, 0, 1},
		{0, -1, 1},
	}
	for i, tc := range cases {
		if _, err := c.Store("a", 0, tc.x, tc.y, tc.size, 0); !errors.Is(err, impl.ErrInvalidTile) {
			t.Fatalf("case %d: expected ErrInvalidTile, got %v", i, err)
		}
	}
	mustStore(t, c, "a", 0, 0, 0, 8, 0)
}

func TestStoreRejectsDuplicateTile(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 16)
	mustStore(t, c, "a", 0, 0, 0, 4, 1)
	if _, err := c.Store("a", 0, 0, 0, 4, 2); !errors.Is(err, impl.ErrTileExists) {
		t.Fatalf("expected ErrTileExists, got %v", err)
	}
	info, _ := c.LayerInfo("a")
	if info.Used != 4 || info.ActiveTiles != 1 {
		t.Fatalf("duplicate store changed state: %+v", info)
	}
	mustStore(t, c, "a", 0, 0, 1, 4, 2)
	mustLayer(t, c, "b", 16)
	mustStore(t, c, "b", 0, 0, 0, 4, 3)
	if c.Stats().ActiveTiles != 3 {
		t.Fatalf("active tiles=%d, want 3", c.Stats().ActiveTiles)
	}
}

func TestStoreExactLayerBudgetSucceeds(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTileBytes = 16
	c := newTestCache(t, cfg)
	mustLayer(t, c, "a", 32)
	id1 := mustStore(t, c, "a", 0, 1, 2, 16, 3)
	id2 := mustStore(t, c, "a", 0, 2, 2, 16, 4)
	info, err := c.LayerInfo("a")
	if err != nil || info.Used != 32 || info.ActiveTiles != 2 || info.Version != 0 {
		t.Fatalf("layer info: %+v err=%v", info, err)
	}
	tile, err := c.TileInfo(id2)
	if err != nil || tile.ID != id2 || tile.Layer != "a" || tile.X != 2 || tile.Y != 2 ||
		tile.Version != 0 || tile.Bytes != 16 || tile.LastUsed != 4 || !tile.Active || tile.Pinned {
		t.Fatalf("tile info: %+v err=%v", tile, err)
	}
	if id1 == id2 {
		t.Fatal("tile ids are not unique")
	}
	if c.Stats().BytesUsed != 32 || c.Stats().ActiveTiles != 2 || c.Stats().Stored != 2 {
		t.Fatalf("unexpected stats: %+v", c.Stats())
	}
}

func TestStoreOverLayerBudgetRejectedAtomically(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 10)
	mustStore(t, c, "a", 0, 0, 0, 6, 0)
	if _, err := c.Store("a", 0, 1, 0, 5, 0); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	info, _ := c.LayerInfo("a")
	if info.Used != 6 || info.ActiveTiles != 1 {
		t.Fatalf("quota rejection changed state: %+v", info)
	}
	mustStore(t, c, "a", 0, 1, 0, 4, 0)
	info, _ = c.LayerInfo("a")
	if info.Used != 10 || info.ActiveTiles != 2 {
		t.Fatalf("layer info after exact fill: %+v", info)
	}
}

func TestStoreGlobalTileCapacityExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTiles = 2
	cfg.MaxBytes = 1000
	cfg.MaxTileBytes = 8
	c := newTestCache(t, cfg)
	mustLayer(t, c, "a", 10)
	mustLayer(t, c, "b", 10)
	id := mustStore(t, c, "a", 0, 0, 0, 1, 0)
	mustStore(t, c, "b", 0, 0, 0, 1, 0)
	if _, err := c.Store("a", 0, 1, 0, 1, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if err := c.Release(id); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	mustStore(t, c, "a", 0, 1, 0, 1, 0)
	if c.Stats().ActiveTiles != 2 || c.Stats().BytesUsed != 2 {
		t.Fatalf("unexpected stats: %+v", c.Stats())
	}
}

func TestStoreGlobalByteQuotaAcrossLayers(t *testing.T) {
	cfg := testConfig()
	cfg.MaxBytes = 10
	cfg.MaxTileBytes = 8
	c := newTestCache(t, cfg)
	mustLayer(t, c, "a", 8)
	mustLayer(t, c, "b", 8)
	mustStore(t, c, "a", 0, 0, 0, 6, 0)
	if _, err := c.Store("b", 0, 0, 0, 5, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	info, _ := c.LayerInfo("b")
	if info.Used != 0 || info.ActiveTiles != 0 {
		t.Fatalf("global rejection changed layer b: %+v", info)
	}
	mustStore(t, c, "b", 0, 0, 0, 4, 0)
	if c.Stats().BytesUsed != 10 || c.Stats().ActiveTiles != 2 {
		t.Fatalf("unexpected stats: %+v", c.Stats())
	}
}

func TestReleaseUnknownAndDoubleRelease(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 10)
	if err := c.Release(999); !errors.Is(err, impl.ErrTileUnknown) {
		t.Fatalf("unknown tile: got %v", err)
	}
	id := mustStore(t, c, "a", 0, 0, 0, 7, 0)
	if err := c.Release(id); err != nil {
		t.Fatalf("first release: %v", err)
	}
	if err := c.Release(id); !errors.Is(err, impl.ErrTileReleased) {
		t.Fatalf("double release: got %v", err)
	}
	info, _ := c.LayerInfo("a")
	if info.Used != 0 || info.ActiveTiles != 0 {
		t.Fatalf("quota not freed: %+v", info)
	}
	tile, err := c.TileInfo(id)
	if err != nil || tile.Active {
		t.Fatalf("tile info after release: %+v err=%v", tile, err)
	}
	if c.Stats().Released != 1 || c.Stats().BytesUsed != 0 {
		t.Fatalf("unexpected stats: %+v", c.Stats())
	}
}

func TestTouchUnknownAndReordersEviction(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 64)
	if err := c.Touch(999, 5); !errors.Is(err, impl.ErrTileUnknown) {
		t.Fatalf("expected ErrTileUnknown, got %v", err)
	}
	id1 := mustStore(t, c, "a", 0, 0, 0, 1, 1)
	id2 := mustStore(t, c, "a", 0, 1, 0, 1, 2)
	id3 := mustStore(t, c, "a", 0, 2, 0, 1, 3)
	if err := c.Touch(id1, 10); err != nil {
		t.Fatalf("Touch failed: %v", err)
	}
	tile, _ := c.TileInfo(id1)
	if tile.LastUsed != 10 {
		t.Fatalf("last used=%d, want 10", tile.LastUsed)
	}
	count, freed := c.Evict(1)
	if count != 1 || freed != 1 {
		t.Fatalf("Evict=(%d, %d), want (1, 1)", count, freed)
	}
	victim, _ := c.TileInfo(id2)
	if victim.Active {
		t.Fatal("least recently used tile was not evicted")
	}
	for _, id := range []uint64{id1, id3} {
		tile, _ = c.TileInfo(id)
		if !tile.Active {
			t.Fatalf("tile %d should still be active", id)
		}
	}
}

func TestPinBlocksEvictionUntilUnpin(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 64)
	if err := c.Pin(999); !errors.Is(err, impl.ErrTileUnknown) {
		t.Fatalf("pin unknown: got %v", err)
	}
	id1 := mustStore(t, c, "a", 0, 0, 0, 1, 1)
	id2 := mustStore(t, c, "a", 0, 1, 0, 1, 2)
	id3 := mustStore(t, c, "a", 0, 2, 0, 1, 3)
	if err := c.Unpin(id2); !errors.Is(err, impl.ErrPinConflict) {
		t.Fatalf("unpin unpinned: got %v", err)
	}
	if err := c.Pin(id1); err != nil {
		t.Fatalf("Pin failed: %v", err)
	}
	if err := c.Pin(id1); !errors.Is(err, impl.ErrPinConflict) {
		t.Fatalf("double pin: got %v", err)
	}
	if err := c.Unpin(id1); err != nil {
		t.Fatalf("Unpin failed: %v", err)
	}
	if err := c.Unpin(id1); !errors.Is(err, impl.ErrPinConflict) {
		t.Fatalf("double unpin: got %v", err)
	}
	if err := c.Pin(id1); err != nil {
		t.Fatalf("re-pin failed: %v", err)
	}
	count, freed := c.Evict(100)
	if count != 2 || freed != 2 {
		t.Fatalf("Evict=(%d, %d), want (2, 2)", count, freed)
	}
	pinned, _ := c.TileInfo(id1)
	if !pinned.Active || !pinned.Pinned {
		t.Fatalf("pinned tile was evicted: %+v", pinned)
	}
	unpinned, _ := c.TileInfo(id3)
	if unpinned.Active {
		t.Fatalf("unpinned tile %d survived eviction", id3)
	}
	if err := c.Pin(id2); !errors.Is(err, impl.ErrTileReleased) {
		t.Fatalf("pin released tile: got %v", err)
	}
	if err := c.Unpin(id1); err != nil {
		t.Fatalf("Unpin failed: %v", err)
	}
	count, freed = c.Evict(1)
	if count != 1 || freed != 1 {
		t.Fatalf("post-unpin Evict=(%d, %d), want (1, 1)", count, freed)
	}
	if c.Stats().Evicted != 3 {
		t.Fatalf("evicted=%d, want 3", c.Stats().Evicted)
	}
}

func TestEvictReclaimsToByteTarget(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 64)
	for i := 0; i < 4; i++ {
		mustStore(t, c, "a", 0, i, 0, 2, uint64(i+1))
	}
	if count, freed := c.Evict(0); count != 0 || freed != 0 {
		t.Fatalf("Evict(0)=(%d, %d)", count, freed)
	}
	if count, freed := c.Evict(-3); count != 0 || freed != 0 {
		t.Fatalf("Evict(-3)=(%d, %d)", count, freed)
	}
	count, freed := c.Evict(3)
	if count != 2 || freed != 4 {
		t.Fatalf("Evict(3)=(%d, %d), want (2, 4)", count, freed)
	}
	if c.Stats().ActiveTiles != 2 || c.Stats().BytesUsed != 4 {
		t.Fatalf("unexpected stats: %+v", c.Stats())
	}
	count, freed = c.Evict(100)
	if count != 2 || freed != 4 {
		t.Fatalf("Evict(100)=(%d, %d), want (2, 4)", count, freed)
	}
	if c.Stats().ActiveTiles != 0 || c.Stats().BytesUsed != 0 || c.Stats().Evicted != 4 {
		t.Fatalf("unexpected final stats: %+v", c.Stats())
	}
	if count, freed := c.Evict(1); count != 0 || freed != 0 {
		t.Fatalf("empty Evict=(%d, %d)", count, freed)
	}
}

func TestAdvanceVersionDropsOlderTiles(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 64)
	id1 := mustStore(t, c, "a", 0, 0, 0, 4, 0)
	id2 := mustStore(t, c, "a", 0, 1, 0, 5, 1)
	if err := c.Pin(id1); err != nil {
		t.Fatalf("Pin failed: %v", err)
	}
	if err := c.AdvanceVersion("a", 2); err != nil {
		t.Fatalf("AdvanceVersion failed: %v", err)
	}
	info, _ := c.LayerInfo("a")
	if info.Used != 0 || info.ActiveTiles != 0 || info.Version != 2 {
		t.Fatalf("layer info after advance: %+v", info)
	}
	for _, id := range []uint64{id1, id2} {
		tile, _ := c.TileInfo(id)
		if tile.Active {
			t.Fatalf("tile %d survived the version bump", id)
		}
	}
	if c.Stats().Invalidated != 2 || c.Stats().VersionBumps != 1 {
		t.Fatalf("unexpected stats: %+v", c.Stats())
	}
	mustStore(t, c, "a", 2, 2, 0, 4, 2)
}

func TestAdvanceVersionRejectsReusedOrLowerVersion(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 10)
	if err := c.AdvanceVersion("a", 5); err != nil {
		t.Fatalf("AdvanceVersion to 5 failed: %v", err)
	}
	if err := c.AdvanceVersion("a", 5); !errors.Is(err, impl.ErrVersionReused) {
		t.Fatalf("same version: got %v", err)
	}
	if err := c.AdvanceVersion("a", 4); !errors.Is(err, impl.ErrVersionReused) {
		t.Fatalf("lower version: got %v", err)
	}
	if err := c.AdvanceVersion("ghost", 1); !errors.Is(err, impl.ErrLayerUnknown) {
		t.Fatalf("unknown layer: got %v", err)
	}
	info, _ := c.LayerInfo("a")
	if info.Version != 5 || c.Stats().VersionBumps != 1 {
		t.Fatalf("version moved on rejection: %+v stats=%+v", info, c.Stats())
	}
}

func TestStoreOldVersionAfterAdvanceRejected(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 16)
	old := mustStore(t, c, "a", 0, 0, 0, 4, 0)
	if err := c.AdvanceVersion("a", 1); err != nil {
		t.Fatalf("AdvanceVersion failed: %v", err)
	}
	if _, err := c.Store("a", 0, 1, 0, 4, 0); !errors.Is(err, impl.ErrVersionStale) {
		t.Fatalf("old version store: got %v", err)
	}
	if _, err := c.Store("a", 3, 2, 0, 4, 0); !errors.Is(err, impl.ErrVersionStale) {
		t.Fatalf("future version store: got %v", err)
	}
	mustStore(t, c, "a", 1, 1, 0, 4, 0)
	info, _ := c.LayerInfo("a")
	if info.Used != 4 || info.ActiveTiles != 1 || info.Version != 1 {
		t.Fatalf("unexpected layer info: %+v", info)
	}
	tile, _ := c.TileInfo(old)
	if tile.Active {
		t.Fatal("tile from the old version is still active")
	}
}

func TestOcclusionRejectsUnknownSelfAndDuplicate(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 10)
	mustLayer(t, c, "b", 10)
	mustLayer(t, c, "c", 10)
	for _, tc := range []struct {
		lower, upper string
		want         error
	}{
		{"", "b", impl.ErrOcclusionInvalid},
		{"a", "", impl.ErrOcclusionInvalid},
		{"a", "a", impl.ErrOcclusionInvalid},
		{"ghost", "b", impl.ErrLayerUnknown},
		{"a", "ghost", impl.ErrLayerUnknown},
	} {
		if err := c.Occlude(tc.lower, tc.upper); !errors.Is(err, tc.want) {
			t.Fatalf("Occlude(%q, %q): got %v, want %v", tc.lower, tc.upper, err, tc.want)
		}
	}
	if err := c.Occlude("a", "b"); err != nil {
		t.Fatalf("Occlude failed: %v", err)
	}
	if err := c.Occlude("a", "c"); !errors.Is(err, impl.ErrOcclusionExists) {
		t.Fatalf("duplicate occlusion: got %v", err)
	}
	info, _ := c.LayerInfo("a")
	if !info.Occluded || info.OccludedBy != "b" {
		t.Fatalf("layer a not occluded by b: %+v", info)
	}
	if c.Stats().Occlusions != 1 {
		t.Fatalf("occlusions=%d, want 1", c.Stats().Occlusions)
	}
}

func TestOcclusionDropsTilesAndBlocksStore(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 64)
	mustLayer(t, c, "b", 64)
	id1 := mustStore(t, c, "a", 0, 0, 0, 4, 0)
	id2 := mustStore(t, c, "a", 0, 1, 0, 5, 0)
	mustStore(t, c, "b", 0, 0, 0, 3, 0)
	if err := c.Occlude("a", "b"); err != nil {
		t.Fatalf("Occlude failed: %v", err)
	}
	info, _ := c.LayerInfo("a")
	if info.Used != 0 || info.ActiveTiles != 0 || !info.Occluded {
		t.Fatalf("layer a after occlusion: %+v", info)
	}
	for _, id := range []uint64{id1, id2} {
		tile, _ := c.TileInfo(id)
		if tile.Active {
			t.Fatalf("tile %d survived occlusion", id)
		}
	}
	if _, err := c.Store("a", 0, 2, 0, 1, 0); !errors.Is(err, impl.ErrLayerOccluded) {
		t.Fatalf("store into occluded layer: got %v", err)
	}
	if err := c.AdvanceVersion("a", 1); err != nil {
		t.Fatalf("AdvanceVersion on occluded layer: %v", err)
	}
	if _, err := c.Store("a", 1, 2, 0, 1, 0); !errors.Is(err, impl.ErrLayerOccluded) {
		t.Fatalf("store after occluded advance: got %v", err)
	}
	mustStore(t, c, "b", 0, 1, 0, 1, 0)
	if c.Stats().Invalidated != 2 || c.Stats().Occlusions != 1 {
		t.Fatalf("unexpected stats: %+v", c.Stats())
	}
}

func TestOcclusionCycleRejected(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 10)
	mustLayer(t, c, "b", 10)
	mustLayer(t, c, "c", 10)
	if err := c.Occlude("b", "a"); err != nil {
		t.Fatalf("Occlude(b, a) failed: %v", err)
	}
	if err := c.Occlude("c", "b"); err != nil {
		t.Fatalf("Occlude(c, b) failed: %v", err)
	}
	if err := c.Occlude("a", "c"); !errors.Is(err, impl.ErrOcclusionCycle) {
		t.Fatalf("expected ErrOcclusionCycle, got %v", err)
	}
	info, _ := c.LayerInfo("a")
	if info.Occluded {
		t.Fatalf("layer a was occluded by the rejected cycle: %+v", info)
	}
	mustStore(t, c, "a", 0, 0, 0, 1, 0)
	if c.Stats().Occlusions != 2 {
		t.Fatalf("occlusions=%d, want 2", c.Stats().Occlusions)
	}
}

func TestRevealRequiresNewerVersionAndReopensLayer(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 16)
	mustLayer(t, c, "b", 16)
	mustStore(t, c, "a", 0, 0, 0, 4, 0)
	if err := c.Occlude("a", "b"); err != nil {
		t.Fatalf("Occlude failed: %v", err)
	}
	if err := c.Reveal("a", 0); !errors.Is(err, impl.ErrVersionReused) {
		t.Fatalf("same version reveal: got %v", err)
	}
	if err := c.Reveal("ghost", 1); !errors.Is(err, impl.ErrLayerUnknown) {
		t.Fatalf("unknown layer reveal: got %v", err)
	}
	if err := c.Reveal("b", 1); !errors.Is(err, impl.ErrOcclusionMissing) {
		t.Fatalf("unoccluded reveal: got %v", err)
	}
	if err := c.Reveal("a", 1); err != nil {
		t.Fatalf("Reveal failed: %v", err)
	}
	info, _ := c.LayerInfo("a")
	if info.Occluded || info.OccludedBy != "" || info.Version != 1 || info.Used != 0 {
		t.Fatalf("layer a after reveal: %+v", info)
	}
	if _, err := c.Store("a", 0, 1, 0, 4, 0); !errors.Is(err, impl.ErrVersionStale) {
		t.Fatalf("old version after reveal: got %v", err)
	}
	mustStore(t, c, "a", 1, 1, 0, 4, 0)
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := testConfig()
	c1 := newTestCache(t, cfg)
	mustLayer(t, c1, "a", 32)
	mustLayer(t, c1, "b", 16)
	id1 := mustStore(t, c1, "a", 0, 1, 2, 4, 7)
	id2 := mustStore(t, c1, "a", 0, 3, 4, 6, 8)
	id3 := mustStore(t, c1, "b", 0, 0, 0, 5, 9)
	if err := c1.Pin(id3); err != nil {
		t.Fatalf("Pin failed: %v", err)
	}
	if err := c1.Touch(id1, 11); err != nil {
		t.Fatalf("Touch failed: %v", err)
	}
	if id2 == id1 || id2 == id3 {
		t.Fatal("tile ids are not unique")
	}
	data, err := c1.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	c2 := newTestCache(t, cfg)
	if err := c2.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, err := c2.LayerInfo("a")
	if err != nil || info.Budget != 32 || info.Used != 10 || info.ActiveTiles != 2 || info.Version != 0 {
		t.Fatalf("restored layer a: %+v err=%v", info, err)
	}
	tile, err := c2.TileInfo(id1)
	if err != nil || tile.Layer != "a" || tile.X != 1 || tile.Y != 2 || tile.Bytes != 4 ||
		tile.LastUsed != 11 || !tile.Active || tile.Pinned {
		t.Fatalf("restored tile: %+v err=%v", tile, err)
	}
	pinned, err := c2.TileInfo(id3)
	if err != nil || !pinned.Pinned || !pinned.Active {
		t.Fatalf("restored pin: %+v err=%v", pinned, err)
	}
	if got, want := c2.Stats(), c1.Stats(); got != want {
		t.Fatalf("stats mismatch after restore: got %+v want %+v", got, want)
	}
	mustStore(t, c2, "a", 0, 5, 5, 1, 12)
	if err := c2.Release(id2); err != nil {
		t.Fatalf("release after restore failed: %v", err)
	}
	info, _ = c2.LayerInfo("a")
	if info.Used != 5 || info.ActiveTiles != 2 {
		t.Fatalf("layer a after post-restore mutations: %+v", info)
	}
}

func TestRestoreRejectsCorruptPayloadAtomically(t *testing.T) {
	c := newTestCache(t, testConfig())
	mustLayer(t, c, "a", 32)
	id := mustStore(t, c, "a", 0, 0, 0, 4, 3)
	before := c.Stats()
	for i, payload := range [][]byte{
		nil,
		[]byte(""),
		[]byte("{"),
		[]byte("null"),
		[]byte(`{"version":99}`),
	} {
		if err := c.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		info, _ := c.LayerInfo("a")
		tile, _ := c.TileInfo(id)
		if info.Used != 4 || info.ActiveTiles != 1 || !tile.Active || c.Stats() != before {
			t.Fatalf("case %d leaked state: info=%+v tile=%+v stats=%+v", i, info, tile, c.Stats())
		}
	}
	valid, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	bad := tamperSnapshot(t, valid, func(raw map[string]interface{}) {
		raw["version"] = float64(99)
	})
	if err := c.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("version mismatch: got %v", err)
	}
	if c.Stats() != before {
		t.Fatalf("version mismatch leaked state: %+v", c.Stats())
	}
}

func TestRestoreRejectsInconsistentStateAtomically(t *testing.T) {
	cfg := testConfig()
	c := newTestCache(t, cfg)
	mustLayer(t, c, "a", 32)
	mustLayer(t, c, "b", 8)
	id := mustStore(t, c, "a", 0, 0, 0, 4, 1)
	valid, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	before := c.Stats()
	clearLayer := func(l map[string]interface{}) {
		l["tiles"] = []interface{}{}
		l["used"] = float64(0)
	}
	cases := []struct {
		name   string
		mutate func(map[string]interface{})
	}{
		{
			name: "used sum mismatch",
			mutate: func(raw map[string]interface{}) {
				layers := snapshotLayers(t, raw)
				layers[0].(map[string]interface{})["used"] = float64(99)
			},
		},
		{
			name: "duplicate tile coordinates",
			mutate: func(raw map[string]interface{}) {
				layers := snapshotLayers(t, raw)
				l0 := layers[0].(map[string]interface{})
				tiles := l0["tiles"].([]interface{})
				dup := map[string]interface{}{}
				for k, v := range tiles[0].(map[string]interface{}) {
					dup[k] = v
				}
				dup["id"] = float64(999)
				l0["tiles"] = append(tiles, dup)
				l0["used"] = float64(8)
				raw["next_id"] = float64(1000)
			},
		},
		{
			name: "unknown occluder",
			mutate: func(raw map[string]interface{}) {
				l0 := snapshotLayers(t, raw)[0].(map[string]interface{})
				clearLayer(l0)
				l0["occluded"] = true
				l0["occluded_by"] = "ghost"
				l0["occluded_at"] = float64(0)
			},
		},
		{
			name: "occlusion cycle",
			mutate: func(raw map[string]interface{}) {
				layers := snapshotLayers(t, raw)
				l0 := layers[0].(map[string]interface{})
				l1 := layers[1].(map[string]interface{})
				clearLayer(l0)
				clearLayer(l1)
				l0["occluded"] = true
				l0["occluded_by"] = l1["name"]
				l0["occluded_at"] = float64(0)
				l1["occluded"] = true
				l1["occluded_by"] = l0["name"]
				l1["occluded_at"] = float64(0)
			},
		},
		{
			name: "next id not above max id",
			mutate: func(raw map[string]interface{}) {
				raw["next_id"] = float64(1)
			},
		},
		{
			name: "global byte cap exceeded",
			mutate: func(raw map[string]interface{}) {
				raw["config"].(map[string]interface{})["MaxBytes"] = float64(2)
			},
		},
	}
	for _, tc := range cases {
		bad := tamperSnapshot(t, valid, tc.mutate)
		if err := c.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: expected ErrInvalidSnapshot, got %v", tc.name, err)
		}
		info, _ := c.LayerInfo("a")
		tile, _ := c.TileInfo(id)
		if info.Used != 4 || info.ActiveTiles != 1 || !tile.Active || c.Stats() != before {
			t.Fatalf("%s leaked state: info=%+v tile=%+v stats=%+v", tc.name, info, tile, c.Stats())
		}
	}
}

func TestRestorePreservesFenceAndOcclusion(t *testing.T) {
	cfg := testConfig()
	c1 := newTestCache(t, cfg)
	mustLayer(t, c1, "a", 32)
	mustLayer(t, c1, "b", 32)
	mustStore(t, c1, "a", 0, 0, 0, 4, 1)
	if err := c1.Occlude("a", "b"); err != nil {
		t.Fatalf("Occlude failed: %v", err)
	}
	data, err := c1.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	c2 := newTestCache(t, cfg)
	if err := c2.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, _ := c2.LayerInfo("a")
	if !info.Occluded || info.OccludedBy != "b" {
		t.Fatalf("occlusion not restored: %+v", info)
	}
	if _, err := c2.Store("a", 0, 1, 0, 1, 2); !errors.Is(err, impl.ErrLayerOccluded) {
		t.Fatalf("store into restored occluded layer: got %v", err)
	}
	if err := c2.AdvanceVersion("a", 1); err != nil {
		t.Fatalf("AdvanceVersion failed: %v", err)
	}
	if _, err := c2.Store("a", 1, 1, 0, 1, 2); !errors.Is(err, impl.ErrLayerOccluded) {
		t.Fatalf("store after restored advance: got %v", err)
	}
	if err := c2.Reveal("a", 2); err != nil {
		t.Fatalf("Reveal failed: %v", err)
	}
	if _, err := c2.Store("a", 1, 1, 0, 1, 2); !errors.Is(err, impl.ErrVersionStale) {
		t.Fatalf("old version after restored reveal: got %v", err)
	}
	mustStore(t, c2, "a", 2, 1, 0, 4, 2)
}

func TestConcurrentStore64ExactBudget(t *testing.T) {
	cfg := impl.Config{MaxLayers: 4, MaxTiles: 256, MaxBytes: 256, MaxTileBytes: 4}
	c := newTestCache(t, cfg)
	mustLayer(t, c, "map", 64)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := c.Store("map", 0, i%8, i/8, 1, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}(i)
	}
	wg.Wait()
	if ok != 64 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 64/0", ok, bad)
	}
	info, _ := c.LayerInfo("map")
	if info.Used != 64 || info.ActiveTiles != 64 {
		t.Fatalf("layer info: %+v", info)
	}
	if c.Stats().BytesUsed != 64 || c.Stats().ActiveTiles != 64 || c.Stats().Stored != 64 {
		t.Fatalf("unexpected stats: %+v", c.Stats())
	}
}

func TestConcurrentStore128ExactBudget(t *testing.T) {
	cfg := impl.Config{MaxLayers: 4, MaxTiles: 256, MaxBytes: 256, MaxTileBytes: 4}
	c := newTestCache(t, cfg)
	mustLayer(t, c, "map", 128)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := c.Store("map", 0, i%16, i/16, 1, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}(i)
	}
	wg.Wait()
	if ok != 128 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 128/0", ok, bad)
	}
	info, _ := c.LayerInfo("map")
	if info.Used != 128 || info.ActiveTiles != 128 {
		t.Fatalf("layer info: %+v", info)
	}
}

func TestSnapshotDuringConcurrentMutationIsConsistent(t *testing.T) {
	cfg := impl.Config{MaxLayers: 4, MaxTiles: 4096, MaxBytes: 1 << 20, MaxTileBytes: 16}
	c := newTestCache(t, cfg)
	mustLayer(t, c, "map", 4096)
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				id, err := c.Store("map", 0, i, j, 4, uint64(j))
				if err != nil {
					errCh <- err
					return
				}
				if err := c.Release(id); err != nil {
					errCh <- err
					return
				}
			}
		}(i)
	}
	for i := 0; i < 20; i++ {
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
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("snapshot/mutation inconsistency: %v", err)
	}
	info, _ := c.LayerInfo("map")
	if info.Used < 0 || info.Used > info.Budget || c.Stats().BytesUsed != info.Used {
		t.Fatalf("final layer info: %+v stats=%+v", info, c.Stats())
	}
}

func TestTrapFenceAndCapacityUnder128Concurrency(t *testing.T) {
	cfg := impl.Config{MaxLayers: 4, MaxTiles: 256, MaxBytes: 256, MaxTileBytes: 8}
	c := newTestCache(t, cfg)
	mustLayer(t, c, "map", 64)
	mustLayer(t, c, "hud", 64)
	for i := 0; i < 8; i++ {
		mustStore(t, c, "map", 0, i, 0, 8, 1)
	}
	info, _ := c.LayerInfo("map")
	if info.Used != 64 {
		t.Fatalf("precondition failed: used=%d", info.Used)
	}
	if err := c.AdvanceVersion("map", 2); err != nil {
		t.Fatalf("AdvanceVersion failed: %v", err)
	}
	info, _ = c.LayerInfo("map")
	if info.Used != 0 || info.Version != 2 {
		t.Fatalf("version bump did not reclaim the budget: %+v", info)
	}
	var staleOK, staleRejected, freshOK, freshRejected int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := c.Store("map", 0, i, 1, 1, 2); err == nil {
				atomic.AddInt64(&staleOK, 1)
			} else if errors.Is(err, impl.ErrVersionStale) {
				atomic.AddInt64(&staleRejected, 1)
			}
		}(i)
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := c.Store("map", 2, i, 2, 1, 2); err == nil {
				atomic.AddInt64(&freshOK, 1)
			} else {
				atomic.AddInt64(&freshRejected, 1)
			}
		}(i)
	}
	wg.Wait()
	if staleOK != 0 || staleRejected != 64 || freshOK != 64 || freshRejected != 0 {
		t.Fatalf("trap: staleOK=%d staleRejected=%d freshOK=%d freshRejected=%d",
			staleOK, staleRejected, freshOK, freshRejected)
	}
	info, _ = c.LayerInfo("map")
	if info.Used != 64 || info.ActiveTiles != 64 {
		t.Fatalf("exact budget not reached: %+v", info)
	}
	if c.Stats().BytesUsed != 64 || c.Stats().ActiveTiles != 64 {
		t.Fatalf("unexpected stats: %+v", c.Stats())
	}
	mustStore(t, c, "hud", 0, 0, 0, 8, 1)
}
