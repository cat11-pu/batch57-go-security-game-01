package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-17"
)

func mustRecord(t *testing.T, idx *impl.CoverageNoveltyIndex, seedID string, edges ...string) impl.NoveltyResult {
	t.Helper()
	res, err := idx.Record(seedID, edges)
	if err != nil {
		t.Fatalf("Record(%q, %v) failed: %v", seedID, edges, err)
	}
	return res
}

func TestNewIndexStartsEmpty(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	if idx == nil {
		t.Fatal("NewCoverageNoveltyIndex returned nil")
	}
	if got := idx.Generation(); got != 0 {
		t.Fatalf("initial generation = %d, want 0", got)
	}
	if idx.Seen("pkg/a.go:edge-1") {
		t.Fatal("a fresh index reports an edge as seen")
	}
	if got := idx.SeenCount(); got != 0 {
		t.Fatalf("initial SeenCount = %d, want 0", got)
	}
	if seeds := idx.Seeds(); len(seeds) != 0 {
		t.Fatalf("initial Seeds = %v, want none", seeds)
	}
	if buckets := idx.Buckets(); len(buckets) != 0 {
		t.Fatalf("initial Buckets = %v, want none", buckets)
	}
	if got := idx.Active(); got != 0 {
		t.Fatalf("initial Active = %d, want 0", got)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate on a fresh index failed: %v", err)
	}
	if stats := idx.Stats(); stats != (impl.Stats{}) {
		t.Fatalf("initial Stats = %+v, want the zero value", stats)
	}
}

func TestFirstHitCountsAsNovel(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	res := mustRecord(t, idx, "seed-1", "pkg/a.go:edge-1")
	if res.SeedID != "seed-1" || res.Novel != 1 || res.Seen != 0 {
		t.Fatalf("first report result = %+v, want seed-1 with 1 novel and 0 seen", res)
	}
	if !idx.Seen("pkg/a.go:edge-1") {
		t.Fatal("Seen does not report the first hit edge")
	}
	if got := idx.Novelty("seed-1"); got != 1 {
		t.Fatalf("Novelty(seed-1) = %d, want 1", got)
	}
	if got := idx.SeenCount(); got != 1 {
		t.Fatalf("SeenCount = %d, want 1", got)
	}
	want := impl.Stats{Seeds: 1, Edges: 1, Novel: 1, Seen: 1, Generation: 0}
	if stats := idx.Stats(); stats != want {
		t.Fatalf("Stats = %+v, want %+v", stats, want)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate after one report failed: %v", err)
	}
}

func TestRepeatedHitsOnlyGrowSeen(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	if res := mustRecord(t, idx, "seed-1", "pkg/a.go:edge-1"); res.Novel != 1 {
		t.Fatalf("first report result = %+v, want 1 novel", res)
	}
	repeat := mustRecord(t, idx, "seed-1", "pkg/a.go:edge-1")
	if repeat.Novel != 0 || repeat.Seen != 1 {
		t.Fatalf("repeat report result = %+v, want 0 novel and 1 seen", repeat)
	}
	otherSeed := mustRecord(t, idx, "seed-2", "pkg/a.go:edge-1")
	if otherSeed.Novel != 0 || otherSeed.Seen != 1 {
		t.Fatalf("second seed result = %+v, want 0 novel and 1 seen", otherSeed)
	}
	if got := idx.SeenCount(); got != 3 {
		t.Fatalf("SeenCount = %d, want 3", got)
	}
	if got := idx.Novelty("seed-1"); got != 1 {
		t.Fatalf("Novelty(seed-1) = %d, want 1", got)
	}
	if got := idx.Novelty("seed-2"); got != 0 {
		t.Fatalf("Novelty(seed-2) = %d, want 0", got)
	}
	seeds := idx.Seeds()
	if !reflect.DeepEqual(seeds, []string{"seed-1", "seed-2"}) {
		t.Fatalf("Seeds = %v, want [seed-1 seed-2]", seeds)
	}
	want := impl.Stats{Seeds: 2, Edges: 1, Novel: 1, Seen: 3, Generation: 0}
	if stats := idx.Stats(); stats != want {
		t.Fatalf("Stats = %+v, want %+v", stats, want)
	}
}

func TestEmptyBatchRejected(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	if _, err := idx.Record("seed-1", nil); !errors.Is(err, impl.ErrEmptyEdges) {
		t.Fatalf("Record with nil edges error = %v, want ErrEmptyEdges", err)
	}
	if _, err := idx.Record("seed-1", []string{}); !errors.Is(err, impl.ErrEmptyEdges) {
		t.Fatalf("Record with an empty slice error = %v, want ErrEmptyEdges", err)
	}
	if got := idx.SeenCount(); got != 0 {
		t.Fatalf("SeenCount after rejected batches = %d, want 0", got)
	}
	if got := idx.Active(); got != 0 {
		t.Fatalf("Active after rejected batches = %d, want 0", got)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate after rejected batches failed: %v", err)
	}
}

func TestDuplicateEdgeRejectsWholeBatch(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	mustRecord(t, idx, "seed-1", "pkg/a.go:edge-1")
	seenBefore := idx.SeenCount()
	statsBefore := idx.Stats()
	bucketsBefore := idx.Buckets()

	if _, err := idx.Record("seed-1", []string{"pkg/a.go:edge-1", "pkg/b.go:edge-2", "pkg/b.go:edge-2"}); !errors.Is(err, impl.ErrDuplicateEdge) {
		t.Fatalf("Record with a repeated edge error = %v, want ErrDuplicateEdge", err)
	}
	if idx.Seen("pkg/b.go:edge-2") {
		t.Fatal("a rejected duplicate batch wrote one of its new edges")
	}
	if got := idx.SeenCount(); got != seenBefore {
		t.Fatalf("SeenCount after a rejected duplicate batch = %d, want %d", got, seenBefore)
	}
	if stats := idx.Stats(); stats != statsBefore {
		t.Fatalf("Stats after a rejected duplicate batch = %+v, want %+v", stats, statsBefore)
	}
	if buckets := idx.Buckets(); !reflect.DeepEqual(buckets, bucketsBefore) {
		t.Fatalf("Buckets after a rejected duplicate batch = %v, want %v", buckets, bucketsBefore)
	}
	if got := idx.Novelty("seed-1"); got != 1 {
		t.Fatalf("Novelty(seed-1) after a rejected duplicate batch = %d, want 1", got)
	}

	fresh := impl.NewCoverageNoveltyIndex()
	if _, err := fresh.Record("seed-1", []string{"pkg/a.go:edge-1", "pkg/a.go:edge-1"}); !errors.Is(err, impl.ErrDuplicateEdge) {
		t.Fatalf("Record on a fresh index with a repeated edge error = %v, want ErrDuplicateEdge", err)
	}
	if fresh.SeenCount() != 0 || fresh.Active() != 0 {
		t.Fatalf("a rejected first batch left state behind: SeenCount=%d Active=%d", fresh.SeenCount(), fresh.Active())
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate after a rejected first batch failed: %v", err)
	}
}

func TestBlankSeedRejectedAsUnknown(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	if _, err := idx.Record("", []string{"pkg/a.go:edge-1"}); !errors.Is(err, impl.ErrSeedNotFound) {
		t.Fatalf("Record with a blank seed error = %v, want ErrSeedNotFound", err)
	}
	if idx.Seen("pkg/a.go:edge-1") {
		t.Fatal("a rejected blank seed report wrote its edge")
	}
	if got := idx.SeenCount(); got != 0 {
		t.Fatalf("SeenCount after a rejected blank seed = %d, want 0", got)
	}
	if got := idx.Active(); got != 0 {
		t.Fatalf("Active after a rejected blank seed = %d, want 0", got)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate after a rejected blank seed failed: %v", err)
	}
}

func TestQueriesReturnDetachedViews(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	mustRecord(t, idx, "seed-1", "pkg/a.go:edge-1", "pkg/a.go:edge-2")
	if !idx.Seen("pkg/a.go:edge-1") || !idx.Seen("pkg/a.go:edge-2") {
		t.Fatal("Seen lost one of the recorded edges")
	}
	if idx.Seen("pkg/b.go:edge-9") {
		t.Fatal("Seen reports an edge that never appeared")
	}
	if got := idx.Novelty("seed-1"); got != 2 {
		t.Fatalf("Novelty(seed-1) = %d, want 2", got)
	}

	seeds := idx.Seeds()
	if !reflect.DeepEqual(seeds, []string{"seed-1"}) {
		t.Fatalf("Seeds = %v, want [seed-1]", seeds)
	}
	seeds[0] = "tampered"
	if got := idx.Seeds(); !reflect.DeepEqual(got, []string{"seed-1"}) {
		t.Fatalf("mutating the Seeds result changed the index: %v", got)
	}

	buckets := idx.Buckets()
	want := []impl.Bucket{{Key: "pkg", Seen: 2, Novel: 2}}
	if !reflect.DeepEqual(buckets, want) {
		t.Fatalf("Buckets = %v, want %v", buckets, want)
	}
	buckets[0].Seen = 99
	buckets[0].Novel = 99
	if got := idx.Buckets(); !reflect.DeepEqual(got, want) {
		t.Fatalf("mutating the Buckets result changed the index: %v", got)
	}
}

func TestCoveragePersistsAcrossReports(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	first := mustRecord(t, idx, "seed-1", "pkg/a.go:edge-1", "pkg/a.go:edge-2")
	if first.Novel != 2 || first.Seen != 0 {
		t.Fatalf("first batch result = %+v, want 2 novel and 0 seen", first)
	}
	second := mustRecord(t, idx, "seed-2", "pkg/a.go:edge-1", "pkg/b.go:edge-3")
	if second.Novel != 1 || second.Seen != 1 {
		t.Fatalf("second batch result = %+v, want 1 novel and 1 seen", second)
	}
	for _, edge := range []string{"pkg/a.go:edge-1", "pkg/a.go:edge-2", "pkg/b.go:edge-3"} {
		if !idx.Seen(edge) {
			t.Fatalf("Seen(%q) = false after two batches", edge)
		}
	}
	if got := idx.SeenCount(); got != 4 {
		t.Fatalf("SeenCount = %d, want 4", got)
	}
	if got := idx.Novelty("seed-1"); got != 2 {
		t.Fatalf("Novelty(seed-1) = %d, want 2", got)
	}
	if got := idx.Novelty("seed-2"); got != 1 {
		t.Fatalf("Novelty(seed-2) = %d, want 1", got)
	}
	want := impl.Stats{Seeds: 2, Edges: 3, Novel: 3, Seen: 4, Generation: 0}
	if stats := idx.Stats(); stats != want {
		t.Fatalf("Stats = %+v, want %+v", stats, want)
	}
	seenSum, novelSum := 0, 0
	for _, bucket := range idx.Buckets() {
		seenSum += bucket.Seen
		novelSum += bucket.Novel
	}
	if seenSum != 4 || novelSum != 3 {
		t.Fatalf("bucket totals = %d seen and %d novel, want 4 and 3", seenSum, novelSum)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate after two batches failed: %v", err)
	}
}

func TestResetClearsCoverageAndAdvancesGeneration(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	mustRecord(t, idx, "seed-1", "pkg/a.go:edge-1")

	first, err := idx.Reset()
	if err != nil {
		t.Fatalf("first Reset failed: %v", err)
	}
	if first != 1 {
		t.Fatalf("first Reset returned generation %d, want 1", first)
	}
	if got := idx.Generation(); got != 1 {
		t.Fatalf("Generation after first Reset = %d, want 1", got)
	}
	if idx.Seen("pkg/a.go:edge-1") {
		t.Fatal("the coverage set survived a Reset")
	}
	if got := idx.SeenCount(); got != 0 {
		t.Fatalf("SeenCount after Reset = %d, want 0", got)
	}
	if seeds := idx.Seeds(); len(seeds) != 0 {
		t.Fatalf("Seeds after Reset = %v, want none", seeds)
	}
	if got := idx.Active(); got != 0 {
		t.Fatalf("Active after Reset = %d, want 0", got)
	}
	if buckets := idx.Buckets(); len(buckets) != 0 {
		t.Fatalf("Buckets after Reset = %v, want none", buckets)
	}
	if got := idx.Novelty("seed-1"); got != 0 {
		t.Fatalf("Novelty of a seed from the previous generation = %d, want 0", got)
	}
	want := impl.Stats{Generation: 1}
	if stats := idx.Stats(); stats != want {
		t.Fatalf("Stats after Reset = %+v, want %+v", stats, want)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate after Reset failed: %v", err)
	}

	second, err := idx.Reset()
	if err != nil {
		t.Fatalf("second Reset failed: %v", err)
	}
	if second != 2 || idx.Generation() != 2 {
		t.Fatalf("second Reset returned %d and Generation reports %d, want 2 and 2", second, idx.Generation())
	}
}

func TestFreshSeedAfterResetStartsNewCoverage(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	mustRecord(t, idx, "seed-old", "pkg/a.go:edge-1")
	if _, err := idx.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}

	res := mustRecord(t, idx, "seed-new", "pkg/a.go:edge-1")
	if res.Novel != 1 || res.Seen != 0 {
		t.Fatalf("first report of the new generation = %+v, want 1 novel and 0 seen", res)
	}
	if !idx.Seen("pkg/a.go:edge-1") {
		t.Fatal("the new generation does not report its first edge as seen")
	}
	if got := idx.SeenCount(); got != 1 {
		t.Fatalf("SeenCount = %d, want 1", got)
	}
	if got := idx.Novelty("seed-new"); got != 1 {
		t.Fatalf("Novelty(seed-new) = %d, want 1", got)
	}
	if got := idx.Novelty("seed-old"); got != 0 {
		t.Fatalf("Novelty(seed-old) = %d, want 0", got)
	}
	if seeds := idx.Seeds(); !reflect.DeepEqual(seeds, []string{"seed-new"}) {
		t.Fatalf("Seeds = %v, want [seed-new]", seeds)
	}
	if got := idx.Active(); got != 1 {
		t.Fatalf("Active = %d, want 1", got)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
}

func TestBucketsGroupEdgesByPrefix(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	mustRecord(t, idx, "seed-1", "pkg/a.go:edge-1", "pkg/b.go:edge-2")
	mustRecord(t, idx, "seed-2", "pkg/a.go:edge-1", "net/c.go:edge-3")
	mustRecord(t, idx, "seed-1", "net/c.go:edge-3")

	want := []impl.Bucket{
		{Key: "net", Seen: 2, Novel: 1},
		{Key: "pkg", Seen: 3, Novel: 2},
	}
	if buckets := idx.Buckets(); !reflect.DeepEqual(buckets, want) {
		t.Fatalf("Buckets = %v, want %v", buckets, want)
	}
	if got := idx.SeenCount(); got != 5 {
		t.Fatalf("SeenCount = %d, want 5", got)
	}
	wantStats := impl.Stats{Seeds: 2, Edges: 3, Novel: 3, Seen: 5, Generation: 0}
	if stats := idx.Stats(); stats != wantStats {
		t.Fatalf("Stats = %+v, want %+v", stats, wantStats)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
}

func TestSeedsSortedAndActiveTracksGeneration(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	mustRecord(t, idx, "seed-c", "pkg/a.go:edge-1")
	mustRecord(t, idx, "seed-a", "pkg/a.go:edge-2")
	mustRecord(t, idx, "seed-b", "pkg/a.go:edge-3")

	if seeds := idx.Seeds(); !reflect.DeepEqual(seeds, []string{"seed-a", "seed-b", "seed-c"}) {
		t.Fatalf("Seeds = %v, want [seed-a seed-b seed-c]", seeds)
	}
	if got := idx.Active(); got != 3 {
		t.Fatalf("Active = %d, want 3", got)
	}

	if _, err := idx.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if seeds := idx.Seeds(); len(seeds) != 0 {
		t.Fatalf("Seeds after Reset = %v, want none", seeds)
	}
	if got := idx.Active(); got != 0 {
		t.Fatalf("Active after Reset = %d, want 0", got)
	}

	mustRecord(t, idx, "seed-z", "pkg/z.go:edge-9")
	if seeds := idx.Seeds(); !reflect.DeepEqual(seeds, []string{"seed-z"}) {
		t.Fatalf("Seeds after a new-generation report = %v, want [seed-z]", seeds)
	}
	if got := idx.Active(); got != 1 {
		t.Fatalf("Active after a new-generation report = %d, want 1", got)
	}
	if stats := idx.Stats(); stats.Seeds != 1 || stats.Generation != 1 {
		t.Fatalf("Stats after a new-generation report = %+v, want 1 seed at generation 1", stats)
	}
}

func TestSnapshotRestoreRoundTripAndRejectsInvalid(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	mustRecord(t, idx, "seed-1", "pkg/a.go:edge-1", "pkg/a.go:edge-2")
	mustRecord(t, idx, "seed-2", "pkg/b.go:edge-3", "pkg/a.go:edge-1")

	snap, err := idx.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Generation != 0 || snap.SeenCount != 4 {
		t.Fatalf("snapshot header = generation %d and seen %d, want 0 and 4", snap.Generation, snap.SeenCount)
	}
	if len(snap.Edges) != 3 || len(snap.Seeds) != 2 {
		t.Fatalf("snapshot holds %d edges and %d seeds, want 3 and 2", len(snap.Edges), len(snap.Seeds))
	}

	saved := snap.Edges[0].Hits
	snap.Edges[0].Hits = saved + 7
	if got := idx.SeenCount(); got != 4 {
		t.Fatalf("mutating the snapshot changed the source index: SeenCount = %d, want 4", got)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("mutating the snapshot broke the source index: %v", err)
	}
	snap.Edges[0].Hits = saved

	restored := impl.NewCoverageNoveltyIndex()
	mustRecord(t, restored, "seed-x", "other/e.go:edge-9")
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.SeenCount(); got != 4 {
		t.Fatalf("SeenCount after Restore = %d, want 4", got)
	}
	for _, edge := range []string{"pkg/a.go:edge-1", "pkg/a.go:edge-2", "pkg/b.go:edge-3"} {
		if !restored.Seen(edge) {
			t.Fatalf("Seen(%q) = false after Restore", edge)
		}
	}
	if restored.Seen("other/e.go:edge-9") {
		t.Fatal("Restore kept an edge that was not in the snapshot")
	}
	if got := restored.Novelty("seed-1"); got != 2 {
		t.Fatalf("Novelty(seed-1) after Restore = %d, want 2", got)
	}
	if got := restored.Novelty("seed-2"); got != 1 {
		t.Fatalf("Novelty(seed-2) after Restore = %d, want 1", got)
	}
	if got := restored.Generation(); got != 0 {
		t.Fatalf("Generation after Restore = %d, want 0", got)
	}
	if seeds := restored.Seeds(); !reflect.DeepEqual(seeds, idx.Seeds()) {
		t.Fatalf("Seeds after Restore = %v, want %v", seeds, idx.Seeds())
	}
	if buckets := restored.Buckets(); !reflect.DeepEqual(buckets, idx.Buckets()) {
		t.Fatalf("Buckets after Restore = %v, want %v", buckets, idx.Buckets())
	}
	if stats := restored.Stats(); stats != idx.Stats() {
		t.Fatalf("Stats after Restore = %+v, want %+v", stats, idx.Stats())
	}
	if err := restored.Validate(); err != nil {
		t.Fatalf("Validate after Restore failed: %v", err)
	}

	if err := restored.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if got := restored.SeenCount(); got != 4 {
		t.Fatalf("SeenCount after a repeated Restore = %d, want 4", got)
	}
	if stats := restored.Stats(); stats != idx.Stats() {
		t.Fatalf("Stats after a repeated Restore = %+v, want %+v", stats, idx.Stats())
	}

	bad := impl.Snapshot{
		Generation: 3,
		Edges:      []impl.EdgeRecord{{Edge: "pkg/z.go:edge-9", Hits: 1}},
		SeenCount:  9,
	}
	if err := restored.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an inconsistent snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if got := restored.SeenCount(); got != 4 {
		t.Fatalf("SeenCount after a rejected Restore = %d, want 4", got)
	}
	if got := restored.Generation(); got != 0 {
		t.Fatalf("Generation after a rejected Restore = %d, want 0", got)
	}

	duplicate := impl.Snapshot{
		Generation: 0,
		Edges: []impl.EdgeRecord{
			{Edge: "pkg/a.go:edge-1", Hits: 1},
			{Edge: "pkg/a.go:edge-1", Hits: 1},
		},
		SeenCount: 2,
	}
	if err := restored.Restore(duplicate); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot with a repeated edge error = %v, want ErrInvalidSnapshot", err)
	}
}

func TestConcurrentDistinctSeedsKeepCountsConsistent(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	const workers = 8
	results := make([]impl.NoveltyResult, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = idx.Record(
				fmt.Sprintf("seed-%d", i),
				[]string{fmt.Sprintf("pkg/file%d.go:edge", i)},
			)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Record for seed-%d failed: %v", i, errs[i])
		}
		if results[i].Novel != 1 || results[i].Seen != 0 {
			t.Fatalf("concurrent result for seed-%d = %+v, want 1 novel and 0 seen", i, results[i])
		}
	}
	if got := idx.SeenCount(); got != workers {
		t.Fatalf("SeenCount after concurrent reports = %d, want %d", got, workers)
	}
	if got := idx.Active(); got != workers {
		t.Fatalf("Active after concurrent reports = %d, want %d", got, workers)
	}
	if seeds := idx.Seeds(); len(seeds) != workers {
		t.Fatalf("Seeds after concurrent reports holds %d entries, want %d", len(seeds), workers)
	}
	want := impl.Stats{Seeds: workers, Edges: workers, Novel: workers, Seen: workers, Generation: 0}
	if stats := idx.Stats(); stats != want {
		t.Fatalf("Stats after concurrent reports = %+v, want %+v", stats, want)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate after concurrent reports failed: %v", err)
	}
}

func TestConcurrentSameSeedAccumulatesNovel(t *testing.T) {
	idx := impl.NewCoverageNoveltyIndex()
	const workers = 8
	start := make(chan struct{})
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = idx.Record("seed-shared", []string{fmt.Sprintf("pkg/file%d.go:edge", i)})
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Record number %d failed: %v", i, errs[i])
		}
	}
	if got := idx.Novelty("seed-shared"); got != workers {
		t.Fatalf("Novelty(seed-shared) = %d, want %d", got, workers)
	}
	if got := idx.SeenCount(); got != workers {
		t.Fatalf("SeenCount = %d, want %d", got, workers)
	}
	if seeds := idx.Seeds(); !reflect.DeepEqual(seeds, []string{"seed-shared"}) {
		t.Fatalf("Seeds = %v, want [seed-shared]", seeds)
	}
	if got := idx.Active(); got != 1 {
		t.Fatalf("Active = %d, want 1", got)
	}
	want := impl.Stats{Seeds: 1, Edges: workers, Novel: workers, Seen: workers, Generation: 0}
	if stats := idx.Stats(); stats != want {
		t.Fatalf("Stats = %+v, want %+v", stats, want)
	}
	if err := idx.Validate(); err != nil {
		t.Fatalf("Validate after concurrent reports failed: %v", err)
	}
}
