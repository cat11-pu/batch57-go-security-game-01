package task

import (
	"errors"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-15"
)

func newMap(t *testing.T, chunkW, chunkH, version int) *impl.TileMapSnapshotRebuild {
	t.Helper()
	m := impl.NewTileMapSnapshotRebuild(chunkW, chunkH)
	if m == nil {
		t.Fatalf("NewTileMapSnapshotRebuild(%d, %d) returned nil", chunkW, chunkH)
	}
	if version > 0 {
		if err := m.SetRuleVersion(version); err != nil {
			t.Fatalf("SetRuleVersion(%d) failed: %v", version, err)
		}
	}
	return m
}

func mustSet(t *testing.T, m *impl.TileMapSnapshotRebuild, x, y, terrain int) {
	t.Helper()
	if err := m.SetCell(x, y, terrain); err != nil {
		t.Fatalf("SetCell(%d, %d, %d) failed: %v", x, y, terrain, err)
	}
}

func mustCell(t *testing.T, m *impl.TileMapSnapshotRebuild, x, y int) int {
	t.Helper()
	v, err := m.CellAt(x, y)
	if err != nil {
		t.Fatalf("CellAt(%d, %d) failed: %v", x, y, err)
	}
	return v
}

func mustRebuildAll(t *testing.T, m *impl.TileMapSnapshotRebuild) {
	t.Helper()
	if err := m.RebuildAll(); err != nil {
		t.Fatalf("RebuildAll failed: %v", err)
	}
}

func mustSnapshot(t *testing.T, m *impl.TileMapSnapshotRebuild) impl.Snapshot {
	t.Helper()
	s, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	return s
}

func cloneSnapshot(s impl.Snapshot) impl.Snapshot {
	out := impl.Snapshot{
		ChunkW:      s.ChunkW,
		ChunkH:      s.ChunkH,
		RuleVersion: s.RuleVersion,
		Cells:       make(map[impl.ChunkID][]int, len(s.Cells)),
		Resolved:    make(map[impl.ChunkID][]int, len(s.Resolved)),
		Dirty:       make(map[impl.ChunkID]bool, len(s.Dirty)),
		Generations: make(map[impl.ChunkID]int64, len(s.Generations)),
	}
	for id, cells := range s.Cells {
		out.Cells[id] = append([]int(nil), cells...)
	}
	for id, tiles := range s.Resolved {
		out.Resolved[id] = append([]int(nil), tiles...)
	}
	for id, dirty := range s.Dirty {
		out.Dirty[id] = dirty
	}
	for id, gen := range s.Generations {
		out.Generations[id] = gen
	}
	return out
}

func TestNewRejectsInvalidChunkSizes(t *testing.T) {
	bad := [][2]int{{0, 4}, {4, 0}, {-1, 4}, {4, -1}, {impl.MaxChunkSide + 1, 2}, {2, impl.MaxChunkSide + 1}}
	for _, size := range bad {
		if got := impl.NewTileMapSnapshotRebuild(size[0], size[1]); got != nil {
			t.Fatalf("NewTileMapSnapshotRebuild(%d, %d) returned a map, want nil", size[0], size[1])
		}
	}
	good := [][2]int{{1, 1}, {4, 2}, {impl.MaxChunkSide, impl.MaxChunkSide}}
	for _, size := range good {
		if got := impl.NewTileMapSnapshotRebuild(size[0], size[1]); got == nil {
			t.Fatalf("NewTileMapSnapshotRebuild(%d, %d) returned nil", size[0], size[1])
		}
	}
}

func TestSetCellRejectsOutOfBoundsCoordinates(t *testing.T) {
	m := newMap(t, 4, 4, 3)
	for _, xy := range [][2]int{{-1, 0}, {0, -1}, {impl.MaxMapExtent, 0}, {0, impl.MaxMapExtent}} {
		if err := m.SetCell(xy[0], xy[1], 1); !errors.Is(err, impl.ErrOutOfBounds) {
			t.Fatalf("SetCell(%d, %d) error = %v, want ErrOutOfBounds", xy[0], xy[1], err)
		}
	}
	if dirty := m.DirtyChunks(); len(dirty) != 0 {
		t.Fatalf("rejected writes produced dirty chunks %v", dirty)
	}
	mustSet(t, m, 0, 0, 1)
}

func TestSetCellRejectsInvalidTerrainAndKeepsCell(t *testing.T) {
	m := newMap(t, 4, 4, 3)
	mustSet(t, m, 1, 1, 2)
	mustRebuildAll(t, m)
	before := mustCell(t, m, 1, 1)
	for _, terrain := range []int{-1, impl.MaxTerrain + 1} {
		if err := m.SetCell(1, 1, terrain); err == nil {
			t.Fatalf("SetCell with terrain %d succeeded", terrain)
		}
	}
	if after := mustCell(t, m, 1, 1); after != before {
		t.Fatalf("CellAt(1, 1) after rejected writes = %d, want %d", after, before)
	}
	if dirty := m.DirtyChunks(); len(dirty) != 0 {
		t.Fatalf("rejected terrain writes dirtied chunks %v", dirty)
	}
	s := mustSnapshot(t, m)
	cells := s.Cells[impl.ChunkID{Y: 0, X: 0}]
	if len(cells) != 16 {
		t.Fatalf("snapshot cell slice has %d values, want 16", len(cells))
	}
	if cells[1*4+1] != 2 {
		t.Fatalf("snapshot terrain at (1, 1) = %d, want 2", cells[1*4+1])
	}
}

func TestSetCellMarksChunksDirtyInRowThenColumnOrder(t *testing.T) {
	m := newMap(t, 4, 4, 3)
	mustSet(t, m, 9, 9, 1)
	mustSet(t, m, 0, 0, 1)
	mustSet(t, m, 5, 1, 1)
	mustSet(t, m, 1, 1, 1)
	want := []impl.ChunkID{{Y: 0, X: 0}, {Y: 0, X: 1}, {Y: 2, X: 2}}
	got := m.DirtyChunks()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("DirtyChunks = %v, want %v", got, want)
	}
	again := m.DirtyChunks()
	if !reflect.DeepEqual(got, again) {
		t.Fatalf("DirtyChunks changed between calls: %v then %v", got, again)
	}
}

func TestCellAtBoundsAndUnbuiltCells(t *testing.T) {
	m := newMap(t, 4, 4, 6)
	for _, xy := range [][2]int{{-1, 0}, {0, -1}, {impl.MaxMapExtent, 0}, {0, impl.MaxMapExtent}} {
		if _, err := m.CellAt(xy[0], xy[1]); !errors.Is(err, impl.ErrOutOfBounds) {
			t.Fatalf("CellAt(%d, %d) error = %v, want ErrOutOfBounds", xy[0], xy[1], err)
		}
	}
	if v := mustCell(t, m, 0, 0); v != 0 {
		t.Fatalf("CellAt(0, 0) of an empty map = %d, want 0", v)
	}
	mustSet(t, m, 2, 3, 5)
	if v := mustCell(t, m, 2, 3); v != 5 {
		t.Fatalf("CellAt(2, 3) before a rebuild = %d, want the painted terrain 5", v)
	}
	if v := mustCell(t, m, 3, 3); v != 0 {
		t.Fatalf("CellAt(3, 3) of an untouched cell = %d, want 0", v)
	}
}

func TestRebuildAllComposesSeamAcrossChunkBorder(t *testing.T) {
	m := newMap(t, 2, 2, 4)
	for y := 0; y < 2; y++ {
		for x := 0; x < 3; x++ {
			mustSet(t, m, x, y, 1)
		}
	}
	mustRebuildAll(t, m)
	if dirty := m.DirtyChunks(); len(dirty) != 0 {
		t.Fatalf("dirty chunks after RebuildAll = %v, want none", dirty)
	}
	if got := mustCell(t, m, 1, 1); got != 215 {
		t.Fatalf("CellAt(1, 1) = %d, want 215", got)
	}
	if got := mustCell(t, m, 2, 1); got != 209 {
		t.Fatalf("CellAt(2, 1) = %d, want 209", got)
	}
}

func TestRebuildAllStatsStayStableAcrossRepeats(t *testing.T) {
	m := newMap(t, 3, 2, 3)
	mustSet(t, m, 0, 0, 1)
	mustSet(t, m, 3, 0, 2)
	mustRebuildAll(t, m)
	first := m.Stats()
	want := impl.RebuildStats{CoveredChunks: 2, RecomputedCells: 12}
	if first != want {
		t.Fatalf("Stats after RebuildAll = %+v, want %+v", first, want)
	}
	mustRebuildAll(t, m)
	if second := m.Stats(); second != first {
		t.Fatalf("Stats after the second RebuildAll = %+v, want %+v", second, first)
	}
}

func TestRebuildDirtyRecomputesOnlyDirtyChunks(t *testing.T) {
	m := newMap(t, 2, 2, 3)
	mustSet(t, m, 0, 0, 1)
	mustSet(t, m, 2, 0, 1)
	mustRebuildAll(t, m)
	if got := m.Stats(); got != (impl.RebuildStats{CoveredChunks: 2, RecomputedCells: 8}) {
		t.Fatalf("Stats after the first RebuildAll = %+v", got)
	}
	before := mustCell(t, m, 3, 0)
	mustSet(t, m, 0, 1, 1)
	if dirty := m.DirtyChunks(); !reflect.DeepEqual(dirty, []impl.ChunkID{{Y: 0, X: 0}}) {
		t.Fatalf("dirty chunks after one write = %v, want only (0, 0)", dirty)
	}
	if err := m.RebuildDirty(); err != nil {
		t.Fatalf("RebuildDirty failed: %v", err)
	}
	if got := m.Stats(); got != (impl.RebuildStats{CoveredChunks: 1, RecomputedCells: 4}) {
		t.Fatalf("Stats after RebuildDirty = %+v, want one covered chunk and four cells", got)
	}
	if after := mustCell(t, m, 3, 0); after != before {
		t.Fatalf("CellAt(3, 0) of a clean chunk changed from %d to %d", before, after)
	}
	if err := m.RebuildDirty(); err != nil {
		t.Fatalf("RebuildDirty with no dirty chunks failed: %v", err)
	}
	if got := m.Stats(); got != (impl.RebuildStats{}) {
		t.Fatalf("Stats after a rebuild without dirty chunks = %+v, want zero", got)
	}
	if dirty := m.DirtyChunks(); len(dirty) != 0 {
		t.Fatalf("dirty chunks after RebuildDirty = %v, want none", dirty)
	}
}

func TestSnapshotCarriesTerrainRulesDirtyMarksAndGenerations(t *testing.T) {
	m := newMap(t, 2, 2, 0)
	if _, err := m.Snapshot(); err == nil {
		t.Fatal("Snapshot without a rule table version succeeded")
	}
	if err := m.SetRuleVersion(0); err == nil {
		t.Fatal("SetRuleVersion(0) succeeded")
	}
	if err := m.SetRuleVersion(impl.MaxRuleVersion + 1); err == nil {
		t.Fatal("SetRuleVersion above the accepted range succeeded")
	}
	if err := m.SetRuleVersion(3); err != nil {
		t.Fatalf("SetRuleVersion(3) failed: %v", err)
	}
	mustSet(t, m, 0, 0, 1)
	mustSet(t, m, 1, 0, 2)
	s := mustSnapshot(t, m)
	if s.ChunkW != 2 || s.ChunkH != 2 {
		t.Fatalf("snapshot chunk size = %dx%d, want 2x2", s.ChunkW, s.ChunkH)
	}
	if s.RuleVersion != 3 {
		t.Fatalf("snapshot rule version = %d, want 3", s.RuleVersion)
	}
	id := impl.ChunkID{Y: 0, X: 0}
	cells := s.Cells[id]
	if len(cells) != 4 {
		t.Fatalf("snapshot holds %d cell values, want 4", len(cells))
	}
	if cells[0] != 1 || cells[1] != 2 {
		t.Fatalf("snapshot terrain row = %v, want 1 and 2 in the first row", cells[:2])
	}
	if !s.Dirty[id] {
		t.Fatalf("snapshot does not mark chunk %v dirty", id)
	}
	if _, ok := s.Generations[id]; !ok {
		t.Fatalf("snapshot does not record the generation of chunk %v", id)
	}
	if err := m.Verify(s); err != nil {
		t.Fatalf("Verify of a captured snapshot failed: %v", err)
	}
	empty := newMap(t, 2, 2, 3)
	es := mustSnapshot(t, empty)
	if len(es.Cells) != 0 || len(es.Dirty) != 0 {
		t.Fatalf("snapshot of an empty map holds cells %d and dirty marks %d", len(es.Cells), len(es.Dirty))
	}
	if err := empty.Verify(es); err != nil {
		t.Fatalf("Verify of an empty snapshot failed: %v", err)
	}
}

func TestRestoreRejectsUnknownModeWithoutTouchingTheMap(t *testing.T) {
	src := newMap(t, 2, 2, 3)
	mustSet(t, src, 0, 0, 1)
	mustRebuildAll(t, src)
	s := mustSnapshot(t, src)

	dst := newMap(t, 2, 2, 3)
	mustSet(t, dst, 1, 1, 2)
	mustRebuildAll(t, dst)
	before := mustCell(t, dst, 1, 1)
	for _, mode := range []string{"", "partial", "FULL"} {
		if err := dst.Restore(s, mode); !errors.Is(err, impl.ErrInvalidMode) {
			t.Fatalf("Restore with mode %q error = %v, want ErrInvalidMode", mode, err)
		}
	}
	if after := mustCell(t, dst, 1, 1); after != before {
		t.Fatalf("CellAt(1, 1) after rejected modes changed from %d to %d", before, after)
	}
	if dirty := dst.DirtyChunks(); len(dirty) != 0 {
		t.Fatalf("rejected modes left dirty chunks %v", dirty)
	}
}

func TestRestoreRejectsRuleVersionMismatch(t *testing.T) {
	src := newMap(t, 2, 2, 2)
	mustSet(t, src, 0, 0, 1)
	mustRebuildAll(t, src)
	s := mustSnapshot(t, src)

	dst := newMap(t, 2, 2, 3)
	mustSet(t, dst, 1, 1, 2)
	mustRebuildAll(t, dst)
	before := mustCell(t, dst, 1, 1)
	for _, mode := range []string{impl.ModeFull, impl.ModeIncremental} {
		if err := dst.Restore(s, mode); !errors.Is(err, impl.ErrRuleVersionMismatch) {
			t.Fatalf("Restore with mode %q error = %v, want ErrRuleVersionMismatch", mode, err)
		}
	}
	if after := mustCell(t, dst, 1, 1); after != before {
		t.Fatalf("CellAt(1, 1) after rejected restores changed from %d to %d", before, after)
	}
	if dirty := dst.DirtyChunks(); len(dirty) != 0 {
		t.Fatalf("rejected restores left dirty chunks %v", dirty)
	}
}

func TestRestoreRejectsCorruptAndContradictorySnapshots(t *testing.T) {
	base := newMap(t, 2, 2, 3)
	mustSet(t, base, 0, 0, 1)
	mustSet(t, base, 1, 1, 2)
	mustRebuildAll(t, base)
	valid := mustSnapshot(t, base)
	id := impl.ChunkID{Y: 0, X: 0}

	dst := newMap(t, 2, 2, 3)
	mustSet(t, dst, 1, 0, 1)
	mustRebuildAll(t, dst)
	before := mustCell(t, dst, 1, 0)

	wrongSize := valid
	wrongSize.ChunkW = 3
	if err := dst.Restore(wrongSize, impl.ModeFull); !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("Restore of a snapshot with another chunk width error = %v, want ErrSnapshotCorrupt", err)
	}

	missingGen := cloneSnapshot(valid)
	delete(missingGen.Generations, id)
	if err := dst.Restore(missingGen, impl.ModeFull); !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("Restore of a snapshot without a chunk generation error = %v, want ErrSnapshotCorrupt", err)
	}

	unknownDirty := cloneSnapshot(valid)
	unknownDirty.Dirty[impl.ChunkID{Y: 4, X: 4}] = true
	if err := dst.Restore(unknownDirty, impl.ModeFull); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a dirty chunk that has no cells error = %v, want ErrInvalidSnapshot", err)
	}

	staleTile := cloneSnapshot(valid)
	staleTile.Resolved[id][0]++
	if err := dst.Restore(staleTile, impl.ModeFull); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a clean chunk whose tiles do not match its cells error = %v, want ErrInvalidSnapshot", err)
	}

	if after := mustCell(t, dst, 1, 0); after != before {
		t.Fatalf("CellAt(1, 0) after rejected snapshots changed from %d to %d", before, after)
	}
	if err := dst.Verify(valid); err != nil {
		t.Fatalf("Verify of a valid snapshot failed: %v", err)
	}
}

func TestRebuildFailureRollsBackMapDirtyMarksAndStats(t *testing.T) {
	m := newMap(t, 2, 2, 2)
	mustSet(t, m, 0, 0, 1)
	mustRebuildAll(t, m)
	built := mustCell(t, m, 0, 0)
	stats := m.Stats()

	mustSet(t, m, 2, 0, 5)
	pending := mustCell(t, m, 2, 0)
	wantDirty := []impl.ChunkID{{Y: 0, X: 0}, {Y: 0, X: 1}}
	if dirty := m.DirtyChunks(); !reflect.DeepEqual(dirty, wantDirty) {
		t.Fatalf("dirty chunks before the failing rebuild = %v, want %v", dirty, wantDirty)
	}

	for _, rebuild := range []func() error{m.RebuildAll, m.RebuildDirty} {
		if err := rebuild(); !errors.Is(err, impl.ErrRebuildFailed) {
			t.Fatalf("rebuild with an unsupported terrain error = %v, want ErrRebuildFailed", err)
		}
		if got := m.Stats(); got != stats {
			t.Fatalf("Stats after a failed rebuild = %+v, want %+v", got, stats)
		}
		if after := mustCell(t, m, 0, 0); after != built {
			t.Fatalf("CellAt(0, 0) after a failed rebuild = %d, want %d", after, built)
		}
		if after := mustCell(t, m, 2, 0); after != pending {
			t.Fatalf("CellAt(2, 0) after a failed rebuild = %d, want %d", after, pending)
		}
		if dirty := m.DirtyChunks(); !reflect.DeepEqual(dirty, wantDirty) {
			t.Fatalf("dirty chunks after a failed rebuild = %v, want %v", dirty, wantDirty)
		}
	}
}

func TestFullAndIncrementalRestoreProduceIdenticalCells(t *testing.T) {
	src := newMap(t, 2, 2, 4)
	mustSet(t, src, 0, 0, 1)
	mustSet(t, src, 1, 0, 1)
	mustSet(t, src, 2, 0, 2)
	mustSet(t, src, 0, 1, 1)
	mustSet(t, src, 2, 1, 2)
	mustSet(t, src, 3, 3, 3)
	mustRebuildAll(t, src)
	mustSet(t, src, 0, 1, 3)
	s := mustSnapshot(t, src)
	if err := src.Verify(s); err != nil {
		t.Fatalf("Verify of the captured snapshot failed: %v", err)
	}

	full := newMap(t, 2, 2, 4)
	if err := full.Restore(s, impl.ModeFull); err != nil {
		t.Fatalf("Restore in full mode failed: %v", err)
	}
	incremental := newMap(t, 2, 2, 4)
	if err := incremental.Restore(s, impl.ModeIncremental); err != nil {
		t.Fatalf("Restore in incremental mode failed: %v", err)
	}

	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			fullTile := mustCell(t, full, x, y)
			incrementalTile := mustCell(t, incremental, x, y)
			if fullTile != incrementalTile {
				t.Fatalf("cell (%d, %d) differs: full = %d, incremental = %d", x, y, fullTile, incrementalTile)
			}
		}
	}
	if got := full.Stats(); got.CoveredChunks != 3 {
		t.Fatalf("full restore covered %d chunks, want 3", got.CoveredChunks)
	}
	if got := incremental.Stats(); got.CoveredChunks != 1 {
		t.Fatalf("incremental restore covered %d chunks, want 1", got.CoveredChunks)
	}
	if len(full.DirtyChunks()) != 0 || len(incremental.DirtyChunks()) != 0 {
		t.Fatalf("restored maps still hold dirty chunks: full %v, incremental %v", full.DirtyChunks(), incremental.DirtyChunks())
	}
}

func TestConcurrentReadersSeeCompletedRebuildResults(t *testing.T) {
	m := newMap(t, 3, 3, 3)
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			mustSet(t, m, x, y, 1)
		}
	}
	mustRebuildAll(t, m)
	want := mustCell(t, m, 0, 0)

	const workers = 8
	start := make(chan struct{})
	failures := make(chan string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 200; j++ {
				if err := m.RebuildAll(); err != nil {
					failures <- "RebuildAll failed during concurrent reads: " + err.Error()
					return
				}
				got, err := m.CellAt(0, 0)
				if err != nil {
					failures <- "CellAt failed during concurrent reads: " + err.Error()
					return
				}
				if got != want {
					failures <- "CellAt(0, 0) read a value that no completed rebuild produced"
					return
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	wg.Wait()
	close(failures)
	for msg := range failures {
		t.Fatal(msg)
	}
	if dirty := m.DirtyChunks(); len(dirty) != 0 {
		t.Fatalf("dirty chunks after concurrent rebuilds = %v, want none", dirty)
	}
}
