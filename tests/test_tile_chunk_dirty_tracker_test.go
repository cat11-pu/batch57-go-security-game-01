package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-12"
)

func newTracker(t *testing.T, chunkW, chunkH, width, height int) *impl.TileChunkDirtyTracker {
	t.Helper()
	tr, err := impl.NewTileChunkDirtyTracker(chunkW, chunkH)
	if err != nil {
		t.Fatalf("NewTileChunkDirtyTracker(%d, %d) failed: %v", chunkW, chunkH, err)
	}
	if tr == nil {
		t.Fatalf("NewTileChunkDirtyTracker(%d, %d) returned nil", chunkW, chunkH)
	}
	if err := tr.SetMapSize(width, height); err != nil {
		t.Fatalf("SetMapSize(%d, %d) failed: %v", width, height, err)
	}
	return tr
}

func mustMarkCell(t *testing.T, tr *impl.TileChunkDirtyTracker, x, y int) {
	t.Helper()
	if err := tr.MarkCell(x, y); err != nil {
		t.Fatalf("MarkCell(%d, %d) failed: %v", x, y, err)
	}
}

func drainFrame(t *testing.T, tr *impl.TileChunkDirtyTracker) []impl.ChunkID {
	t.Helper()
	got, err := tr.DrainFrame()
	if err != nil {
		t.Fatalf("DrainFrame failed: %v", err)
	}
	return got
}

func checkChunks(t *testing.T, label string, got, want []impl.ChunkID) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s returned %d chunks %v, want %d %v", label, len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s chunk %d = %+v, want %+v (full: %v)", label, i, got[i], want[i], got)
		}
	}
}

func TestNewRejectsNonPositiveChunkSize(t *testing.T) {
	for _, tc := range []struct{ w, h int }{{0, 4}, {-1, 4}, {4, 0}, {4, -3}} {
		tr, err := impl.NewTileChunkDirtyTracker(tc.w, tc.h)
		if !errors.Is(err, impl.ErrInvalidChunkSize) {
			t.Fatalf("NewTileChunkDirtyTracker(%d, %d) error = %v, want ErrInvalidChunkSize", tc.w, tc.h, err)
		}
		if tr != nil {
			t.Fatalf("NewTileChunkDirtyTracker(%d, %d) returned a tracker together with an error", tc.w, tc.h)
		}
	}
	tr, err := impl.NewTileChunkDirtyTracker(4, 8)
	if err != nil || tr == nil {
		t.Fatalf("NewTileChunkDirtyTracker(4, 8) = %v/%v, want a working tracker", tr, err)
	}
}

func TestSetMapSizeValidationAndOrdering(t *testing.T) {
	tr, err := impl.NewTileChunkDirtyTracker(4, 4)
	if err != nil || tr == nil {
		t.Fatalf("NewTileChunkDirtyTracker(4, 4) = %v/%v, want a working tracker", tr, err)
	}
	if err := tr.MarkCell(0, 0); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("MarkCell before SetMapSize error = %v, want ErrOutOfBounds", err)
	}
	for _, tc := range []struct{ w, h int }{{0, 16}, {16, 0}, {-8, 16}, {16, -8}} {
		if err := tr.SetMapSize(tc.w, tc.h); !errors.Is(err, impl.ErrOutOfBounds) {
			t.Fatalf("SetMapSize(%d, %d) error = %v, want ErrOutOfBounds", tc.w, tc.h, err)
		}
	}
	if err := tr.SetMapSize(16, 16); err != nil {
		t.Fatalf("SetMapSize(16, 16) failed: %v", err)
	}
	if stats := tr.Stats(); stats.Chunks != 16 {
		t.Fatalf("Stats after SetMapSize(16, 16) = %+v, want 16 chunks", stats)
	}
	if err := tr.MarkCell(0, 0); err != nil {
		t.Fatalf("MarkCell(0, 0) after SetMapSize failed: %v", err)
	}
}

func TestMarkCellRejectsOutOfBoundsCoordinates(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	for _, p := range [][2]int{{-1, 0}, {0, -1}, {16, 0}, {0, 16}, {16, 16}, {-4, -9}} {
		if err := tr.MarkCell(p[0], p[1]); !errors.Is(err, impl.ErrOutOfBounds) {
			t.Fatalf("MarkCell(%d, %d) error = %v, want ErrOutOfBounds", p[0], p[1], err)
		}
	}
	if stats := tr.Stats(); stats.Dirty != 0 {
		t.Fatalf("Stats after rejected marks = %+v, want no dirty chunk", stats)
	}
	mustMarkCell(t, tr, 0, 0)
	mustMarkCell(t, tr, 15, 15)
	checkChunks(t, "DrainFrame after two corner cells", drainFrame(t, tr), []impl.ChunkID{
		{Row: 0, Col: 0},
		{Row: 3, Col: 3},
	})
}

func TestMarkCellMarksBoundaryNeighbourChunks(t *testing.T) {
	cases := []struct {
		label string
		x, y  int
		want  []impl.ChunkID
	}{
		{"interior cell", 5, 5, []impl.ChunkID{{Row: 1, Col: 1}}},
		{"west edge cell", 4, 5, []impl.ChunkID{{Row: 1, Col: 0}, {Row: 1, Col: 1}}},
		{"chunk corner cell", 4, 4, []impl.ChunkID{
			{Row: 0, Col: 0}, {Row: 0, Col: 1}, {Row: 1, Col: 0}, {Row: 1, Col: 1},
		}},
	}
	for _, tc := range cases {
		tr := newTracker(t, 4, 4, 16, 16)
		mustMarkCell(t, tr, tc.x, tc.y)
		if stats := tr.Stats(); stats.Dirty != len(tc.want) {
			t.Fatalf("%s: Stats dirty = %d, want %d", tc.label, stats.Dirty, len(tc.want))
		}
		checkChunks(t, tc.label, drainFrame(t, tr), tc.want)
	}
}

func TestMarkAtMapBorderStaysInsideChunkGrid(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	mustMarkCell(t, tr, 0, 0)
	mustMarkCell(t, tr, 15, 0)
	mustMarkCell(t, tr, 0, 15)
	mustMarkCell(t, tr, 15, 15)
	checkChunks(t, "DrainFrame after the four map corners", drainFrame(t, tr), []impl.ChunkID{
		{Row: 0, Col: 0},
		{Row: 0, Col: 3},
		{Row: 3, Col: 0},
		{Row: 3, Col: 3},
	})
	if stats := tr.Stats(); stats.Chunks != 16 || stats.Dirty != 4 {
		t.Fatalf("Stats after the corner marks = %+v, want 16 chunks and 4 dirty", stats)
	}
}

func TestMarkRectValidationAndSingleChunk(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	rects := [][4]int{
		{6, 6, 5, 5},
		{-1, 0, 2, 2},
		{0, 0, 16, 2},
		{0, 0, 2, 16},
		{3, 9, 3, 3},
	}
	for _, r := range rects {
		if err := tr.MarkRect(r[0], r[1], r[2], r[3]); !errors.Is(err, impl.ErrOutOfBounds) {
			t.Fatalf("MarkRect(%d, %d, %d, %d) error = %v, want ErrOutOfBounds", r[0], r[1], r[2], r[3], err)
		}
	}
	if stats := tr.Stats(); stats.Dirty != 0 {
		t.Fatalf("Stats after rejected rectangles = %+v, want no dirty chunk", stats)
	}
	if err := tr.MarkRect(5, 5, 6, 6); err != nil {
		t.Fatalf("MarkRect(5, 5, 6, 6) failed: %v", err)
	}
	checkChunks(t, "DrainFrame after a rectangle inside one chunk", drainFrame(t, tr), []impl.ChunkID{
		{Row: 1, Col: 1},
	})
	single := newTracker(t, 4, 4, 16, 16)
	if err := single.MarkRect(5, 5, 5, 5); err != nil {
		t.Fatalf("MarkRect(5, 5, 5, 5) failed: %v", err)
	}
	checkChunks(t, "DrainFrame after a one-cell rectangle", drainFrame(t, single), []impl.ChunkID{
		{Row: 1, Col: 1},
	})
}

func TestDrainFrameDeduplicatesAndSortsChunks(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	mustMarkCell(t, tr, 10, 10)
	mustMarkCell(t, tr, 10, 2)
	mustMarkCell(t, tr, 2, 10)
	mustMarkCell(t, tr, 10, 2)
	if stats := tr.Stats(); stats.Dirty != 3 || stats.Frames != 0 {
		t.Fatalf("Stats before DrainFrame = %+v, want 3 dirty chunks and 0 frames", stats)
	}
	checkChunks(t, "first DrainFrame", drainFrame(t, tr), []impl.ChunkID{
		{Row: 0, Col: 2},
		{Row: 2, Col: 0},
		{Row: 2, Col: 2},
	})
	if stats := tr.Stats(); stats.Frames != 1 || stats.Dirty != 3 {
		t.Fatalf("Stats after the first DrainFrame = %+v, want 1 frame and 3 dirty chunks", stats)
	}
	mustMarkCell(t, tr, 1, 1)
	checkChunks(t, "second DrainFrame", drainFrame(t, tr), []impl.ChunkID{
		{Row: 0, Col: 0},
		{Row: 0, Col: 2},
		{Row: 2, Col: 0},
		{Row: 2, Col: 2},
	})
	if stats := tr.Stats(); stats.Frames != 2 || stats.Dirty != 4 {
		t.Fatalf("Stats after the second DrainFrame = %+v, want 2 frames and 4 dirty chunks", stats)
	}
}

func TestMarkAfterDrainBelongsToTheNextFrame(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	mustMarkCell(t, tr, 5, 5)
	checkChunks(t, "first DrainFrame", drainFrame(t, tr), []impl.ChunkID{
		{Row: 1, Col: 1},
	})
	mustMarkCell(t, tr, 9, 9)
	id, ok := tr.NextDirty()
	if !ok || id != (impl.ChunkID{Row: 1, Col: 1}) {
		t.Fatalf("NextDirty after marking the next frame = %+v/%v, want chunk {1 1}", id, ok)
	}
	checkChunks(t, "second DrainFrame", drainFrame(t, tr), []impl.ChunkID{
		{Row: 1, Col: 1},
		{Row: 2, Col: 2},
	})
	if stats := tr.Stats(); stats.Frames != 2 {
		t.Fatalf("Stats after two frames = %+v, want 2 frames", stats)
	}
}

func TestNextDirtyWalksChunksInStableOrder(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	mustMarkCell(t, tr, 10, 10)
	mustMarkCell(t, tr, 10, 2)
	mustMarkCell(t, tr, 2, 10)
	drainFrame(t, tr)

	first, ok := tr.NextDirty()
	if !ok || first != (impl.ChunkID{Row: 0, Col: 2}) {
		t.Fatalf("first NextDirty = %+v/%v, want chunk {0 2}", first, ok)
	}
	again, ok := tr.NextDirty()
	if !ok || again != first {
		t.Fatalf("repeated NextDirty = %+v/%v, want the same chunk %+v", again, ok, first)
	}
	if gen, err := tr.BeginRebuild(first); err != nil || gen != 1 {
		t.Fatalf("BeginRebuild(%+v) = %d/%v, want generation 1", first, gen, err)
	}
	second, ok := tr.NextDirty()
	if !ok || second != (impl.ChunkID{Row: 2, Col: 0}) {
		t.Fatalf("second NextDirty = %+v/%v, want chunk {2 0}", second, ok)
	}
	if _, err := tr.BeginRebuild(second); err != nil {
		t.Fatalf("BeginRebuild(%+v) failed: %v", second, err)
	}
	third, ok := tr.NextDirty()
	if !ok || third != (impl.ChunkID{Row: 2, Col: 2}) {
		t.Fatalf("third NextDirty = %+v/%v, want chunk {2 2}", third, ok)
	}
	if _, err := tr.BeginRebuild(third); err != nil {
		t.Fatalf("BeginRebuild(%+v) failed: %v", third, err)
	}
	if id, ok := tr.NextDirty(); ok {
		t.Fatalf("NextDirty with no dirty chunk left = %+v/true, want false", id)
	}
	if stats := tr.Stats(); stats.Dirty != 0 || stats.Rebuilding != 3 || stats.Rebuilds != 3 {
		t.Fatalf("Stats while three chunks rebuild = %+v, want 0 dirty, 3 rebuilding, 3 rebuilds", stats)
	}
}

func TestBeginRebuildRequiresDirtyChunk(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	for _, id := range []impl.ChunkID{
		{Row: 0, Col: 0},
		{Row: -1, Col: 0},
		{Row: 4, Col: 0},
		{Row: 0, Col: 4},
	} {
		if _, err := tr.BeginRebuild(id); !errors.Is(err, impl.ErrChunkNotFound) {
			t.Fatalf("BeginRebuild(%+v) on a clean or unknown chunk error = %v, want ErrChunkNotFound", id, err)
		}
	}
	mustMarkCell(t, tr, 5, 5)
	drainFrame(t, tr)
	id := impl.ChunkID{Row: 1, Col: 1}
	gen, err := tr.BeginRebuild(id)
	if err != nil || gen != 1 {
		t.Fatalf("BeginRebuild(%+v) = %d/%v, want generation 1", id, gen, err)
	}
	if _, err := tr.BeginRebuild(id); !errors.Is(err, impl.ErrRebuildInProgress) {
		t.Fatalf("second BeginRebuild(%+v) error = %v, want ErrRebuildInProgress", id, err)
	}
	if got, err := tr.Generation(id); err != nil || got != gen {
		t.Fatalf("Generation(%+v) = %d/%v, want %d", id, got, err, gen)
	}
	if stats := tr.Stats(); stats.Dirty != 0 || stats.Rebuilding != 1 || stats.Rebuilds != 1 {
		t.Fatalf("Stats after one rebuild started = %+v, want 0 dirty, 1 rebuilding, 1 rebuild", stats)
	}
}

func TestFinishRebuildRejectsStaleAndRepeatedResults(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	mustMarkCell(t, tr, 9, 9)
	drainFrame(t, tr)
	id := impl.ChunkID{Row: 2, Col: 2}
	first, err := tr.BeginRebuild(id)
	if err != nil || first != 1 {
		t.Fatalf("BeginRebuild(%+v) = %d/%v, want generation 1", id, first, err)
	}
	for _, gen := range []int{0, first + 1} {
		if err := tr.FinishRebuild(id, gen); !errors.Is(err, impl.ErrStaleGeneration) {
			t.Fatalf("FinishRebuild(%+v, %d) error = %v, want ErrStaleGeneration", id, gen, err)
		}
	}
	if stats := tr.Stats(); stats.Rebuilding != 1 || stats.StaleGenerations != 2 {
		t.Fatalf("Stats after two stale results = %+v, want 1 rebuilding and 2 stale", stats)
	}
	if err := tr.FinishRebuild(id, first); err != nil {
		t.Fatalf("FinishRebuild(%+v, %d) failed: %v", id, first, err)
	}
	if err := tr.FinishRebuild(id, first); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("repeated FinishRebuild(%+v, %d) error = %v, want ErrStaleGeneration", id, first, err)
	}
	if stats := tr.Stats(); stats.Rebuilding != 0 || stats.StaleGenerations != 3 {
		t.Fatalf("Stats after a repeated result = %+v, want 0 rebuilding and 3 stale", stats)
	}

	mustMarkCell(t, tr, 9, 9)
	drainFrame(t, tr)
	second, err := tr.BeginRebuild(id)
	if err != nil || second != first+1 {
		t.Fatalf("BeginRebuild(%+v) second time = %d/%v, want generation %d", id, second, err, first+1)
	}
	if err := tr.FinishRebuild(id, first); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("FinishRebuild(%+v, old generation %d) error = %v, want ErrStaleGeneration", id, first, err)
	}
	if stats := tr.Stats(); stats.Rebuilding != 1 || stats.StaleGenerations != 4 {
		t.Fatalf("Stats after an old result = %+v, want the new rebuild untouched and 4 stale", stats)
	}
	if err := tr.FinishRebuild(id, second); err != nil {
		t.Fatalf("FinishRebuild(%+v, %d) failed: %v", id, second, err)
	}
	if got, err := tr.Generation(id); err != nil || got != second {
		t.Fatalf("Generation(%+v) after two rebuilds = %d/%v, want %d", id, got, err, second)
	}
}

func TestCancelRebuildRestoresDirtyAndKeepsGeneration(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	mustMarkCell(t, tr, 10, 2)
	drainFrame(t, tr)
	id := impl.ChunkID{Row: 0, Col: 2}
	first, err := tr.BeginRebuild(id)
	if err != nil {
		t.Fatalf("BeginRebuild(%+v) failed: %v", id, err)
	}
	if err := tr.CancelRebuild(id); err != nil {
		t.Fatalf("CancelRebuild(%+v) failed: %v", id, err)
	}
	if stats := tr.Stats(); stats.Dirty != 1 || stats.Rebuilding != 0 {
		t.Fatalf("Stats after a cancelled rebuild = %+v, want 1 dirty and 0 rebuilding", stats)
	}
	if got, err := tr.Generation(id); err != nil || got != first {
		t.Fatalf("Generation(%+v) after cancel = %d/%v, want the kept generation %d", id, got, err, first)
	}
	if next, ok := tr.NextDirty(); !ok || next != id {
		t.Fatalf("NextDirty after cancel = %+v/%v, want the cancelled chunk %+v", next, ok, id)
	}
	second, err := tr.BeginRebuild(id)
	if err != nil || second != first+1 {
		t.Fatalf("BeginRebuild(%+v) after cancel = %d/%v, want generation %d", id, second, err, first+1)
	}
	if err := tr.FinishRebuild(id, second); err != nil {
		t.Fatalf("FinishRebuild(%+v, %d) failed: %v", id, second, err)
	}
	for _, clean := range []impl.ChunkID{id, {Row: 3, Col: 3}, {Row: -1, Col: 0}} {
		if err := tr.CancelRebuild(clean); !errors.Is(err, impl.ErrChunkNotFound) {
			t.Fatalf("CancelRebuild(%+v) on a chunk that is not rebuilding error = %v, want ErrChunkNotFound", clean, err)
		}
	}
}

func TestGenerationIsMonotonicAndChunkScoped(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	id := impl.ChunkID{Row: 0, Col: 0}
	if got, err := tr.Generation(id); err != nil || got != 0 {
		t.Fatalf("Generation(%+v) on a fresh chunk = %d/%v, want 0", id, got, err)
	}
	for round := 1; round <= 3; round++ {
		mustMarkCell(t, tr, 1, 1)
		drainFrame(t, tr)
		gen, err := tr.BeginRebuild(id)
		if err != nil || gen != round {
			t.Fatalf("round %d BeginRebuild(%+v) = %d/%v, want generation %d", round, id, gen, err, round)
		}
		if err := tr.FinishRebuild(id, gen); err != nil {
			t.Fatalf("round %d FinishRebuild(%+v, %d) failed: %v", round, id, gen, err)
		}
		if got, err := tr.Generation(id); err != nil || got != round {
			t.Fatalf("round %d Generation(%+v) = %d/%v, want %d", round, id, got, err, round)
		}
	}
	for _, bad := range []impl.ChunkID{{Row: -1, Col: 0}, {Row: 4, Col: 0}, {Row: 0, Col: 4}, {Row: 9, Col: 9}} {
		if _, err := tr.Generation(bad); !errors.Is(err, impl.ErrChunkNotFound) {
			t.Fatalf("Generation(%+v) error = %v, want ErrChunkNotFound", bad, err)
		}
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	chunkA := impl.ChunkID{Row: 0, Col: 2}
	chunkB := impl.ChunkID{Row: 2, Col: 0}
	chunkC := impl.ChunkID{Row: 2, Col: 2}
	mustMarkCell(t, tr, 10, 2)
	mustMarkCell(t, tr, 2, 10)
	mustMarkCell(t, tr, 10, 10)
	drainFrame(t, tr)
	if _, err := tr.BeginRebuild(chunkA); err != nil {
		t.Fatalf("BeginRebuild(%+v) failed: %v", chunkA, err)
	}
	saved, err := tr.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	mustMarkCell(t, tr, 5, 5)
	drainFrame(t, tr)
	if err := tr.FinishRebuild(chunkA, 1); err != nil {
		t.Fatalf("FinishRebuild(%+v, 1) failed: %v", chunkA, err)
	}
	if stats := tr.Stats(); stats.Dirty != 3 || stats.Rebuilding != 0 || stats.Frames != 2 {
		t.Fatalf("Stats after mutation = %+v, want 3 dirty, 0 rebuilding, 2 frames", stats)
	}

	if err := tr.Restore(saved); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if stats := tr.Stats(); stats.Dirty != 2 || stats.Rebuilding != 1 || stats.Frames != 1 {
		t.Fatalf("Stats after Restore = %+v, want 2 dirty, 1 rebuilding, 1 frame", stats)
	}
	checkChunks(t, "DrainFrame after Restore", drainFrame(t, tr), []impl.ChunkID{chunkB, chunkC})
	if got, err := tr.Generation(chunkA); err != nil || got != 1 {
		t.Fatalf("Generation(%+v) after Restore = %d/%v, want 1", chunkA, got, err)
	}
	if err := tr.FinishRebuild(chunkA, 1); err != nil {
		t.Fatalf("FinishRebuild(%+v, 1) after Restore failed: %v", chunkA, err)
	}

	if err := tr.Restore(saved); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	if stats := tr.Stats(); stats.Dirty != 2 || stats.Rebuilding != 1 || stats.Frames != 1 {
		t.Fatalf("Stats after a repeated Restore = %+v, want 2 dirty, 1 rebuilding, 1 frame", stats)
	}
	checkChunks(t, "DrainFrame after a repeated Restore", drainFrame(t, tr), []impl.ChunkID{chunkB, chunkC})

	bad := []impl.Snapshot{
		{},
		{Width: 16, Height: 16, ChunkW: 0, ChunkH: 4},
		{Width: 16, Height: 16, ChunkW: 4, ChunkH: 4, Dirty: []impl.ChunkID{{Row: 4, Col: 0}}},
		{Width: 16, Height: 16, ChunkW: 4, ChunkH: 4, Rebuilding: []impl.ChunkRebuild{{ID: impl.ChunkID{Row: 0, Col: 0}}}},
	}
	for _, s := range bad {
		if err := tr.Restore(s); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%+v) error = %v, want ErrInvalidSnapshot", s, err)
		}
	}
	if stats := tr.Stats(); stats.Dirty != 2 || stats.Rebuilding != 1 || stats.Frames != 2 {
		t.Fatalf("Stats after rejected snapshots = %+v, want the state unchanged with 2 frames", stats)
	}
}

func TestConcurrentMarkingKeepsOneStableFrame(t *testing.T) {
	tr := newTracker(t, 4, 4, 16, 16)
	cells := [][2]int{{0, 0}, {2, 2}, {5, 5}, {6, 6}, {9, 9}, {10, 10}}
	const workers = 8
	const rounds = 40
	start := make(chan struct{})
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			<-start
			for i := 0; i < rounds; i++ {
				p := cells[(offset+i)%len(cells)]
				if err := tr.MarkCell(p[0], p[1]); err != nil {
					t.Errorf("concurrent MarkCell(%d, %d) failed: %v", p[0], p[1], err)
					return
				}
				runtime.Gosched()
			}
		}(w)
	}
	close(start)
	wg.Wait()

	checkChunks(t, "DrainFrame after concurrent marks", drainFrame(t, tr), []impl.ChunkID{
		{Row: 0, Col: 0},
		{Row: 1, Col: 1},
		{Row: 2, Col: 2},
	})
	stats := tr.Stats()
	if stats.Frames != 1 || stats.Dirty != 3 || stats.Rebuilding != 0 {
		t.Fatalf("Stats after concurrent marks = %+v, want 1 frame, 3 dirty and 0 rebuilding", stats)
	}
	if id, ok := tr.NextDirty(); !ok || id != (impl.ChunkID{Row: 0, Col: 0}) {
		t.Fatalf("NextDirty after concurrent marks = %+v/%v, want chunk {0 0}", id, ok)
	}
}
