package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-04"
)

func newBandPlanner(t *testing.T, maxRows, maxBytes int) *impl.UploadRowBandPlanner {
	t.Helper()
	p, err := impl.NewUploadRowBandPlanner(maxRows, maxBytes)
	if err != nil {
		t.Fatalf("NewUploadRowBandPlanner(%d, %d) failed: %v", maxRows, maxBytes, err)
	}
	if p == nil {
		t.Fatalf("NewUploadRowBandPlanner(%d, %d) returned nil", maxRows, maxBytes)
	}
	return p
}

func mustPlanBands(t *testing.T, p *impl.UploadRowBandPlanner, width, height, bytesPerPixel, bufferOffset, rowPitch int) {
	t.Helper()
	if err := p.Plan(width, height, bytesPerPixel, bufferOffset, rowPitch); err != nil {
		t.Fatalf("Plan(%d, %d, %d, %d, %d) failed: %v", width, height, bytesPerPixel, bufferOffset, rowPitch, err)
	}
}

func cloneBandState(s impl.BandState) impl.BandState {
	out := s
	out.Segments = append([]impl.Segment(nil), s.Segments...)
	return out
}

func TestNewUploadRowBandPlannerRejectsNonPositiveLimits(t *testing.T) {
	bad := []struct{ rows, bytes int }{
		{0, 64},
		{-1, 64},
		{2, 0},
		{2, -8},
	}
	for _, c := range bad {
		if _, err := impl.NewUploadRowBandPlanner(c.rows, c.bytes); !errors.Is(err, impl.ErrInvalidLimit) {
			t.Fatalf("NewUploadRowBandPlanner(%d, %d) error = %v, want ErrInvalidLimit", c.rows, c.bytes, err)
		}
	}
	p, err := impl.NewUploadRowBandPlanner(4, 1024)
	if err != nil {
		t.Fatalf("NewUploadRowBandPlanner(4, 1024) error = %v, want nil", err)
	}
	if p == nil {
		t.Fatal("NewUploadRowBandPlanner(4, 1024) returned nil")
	}
}

func TestPlanRejectsEmptyAndNonPositiveGeometry(t *testing.T) {
	p := newBandPlanner(t, 4, 1024)
	cases := []struct {
		width  int
		height int
		bpp    int
		want   error
	}{
		{0, 4, 4, impl.ErrEmptyRegion},
		{4, 0, 4, impl.ErrEmptyRegion},
		{0, 0, 4, impl.ErrEmptyRegion},
		{-2, 4, 4, impl.ErrInvalidLimit},
		{4, -1, 4, impl.ErrInvalidLimit},
		{4, 4, 0, impl.ErrInvalidLimit},
		{4, 4, -4, impl.ErrInvalidLimit},
	}
	for _, c := range cases {
		err := p.Plan(c.width, c.height, c.bpp, 0, 16)
		if !errors.Is(err, c.want) {
			t.Fatalf("Plan(%d, %d, %d) error = %v, want %v", c.width, c.height, c.bpp, err, c.want)
		}
	}
	if segs := p.Segments(); len(segs) != 0 {
		t.Fatalf("segments after rejected plans = %d, want 0", len(segs))
	}
}

func TestPlanRejectsBadRowPitchWithoutSegments(t *testing.T) {
	p := newBandPlanner(t, 4, 1024)
	for _, pitch := range []int{-16, -1, 0, 15} {
		if err := p.Plan(4, 4, 4, 0, pitch); !errors.Is(err, impl.ErrInvalidLimit) {
			t.Fatalf("Plan with row pitch %d error = %v, want ErrInvalidLimit", pitch, err)
		}
	}
	if segs := p.Segments(); len(segs) != 0 {
		t.Fatalf("segments after a bad row pitch = %d, want 0", len(segs))
	}
}

func TestPlanKeepsExistingSegmentsOnInvalidInput(t *testing.T) {
	p := newBandPlanner(t, 2, 1024)
	mustPlanBands(t, p, 4, 4, 4, 0, 16)
	before := p.Segments()
	if len(before) != 2 {
		t.Fatalf("segments = %d, want 2", len(before))
	}
	if err := p.Plan(0, 4, 4, 0, 16); !errors.Is(err, impl.ErrEmptyRegion) {
		t.Fatalf("Plan with zero width error = %v, want ErrEmptyRegion", err)
	}
	if err := p.Plan(4, 4, 4, 0, 8); !errors.Is(err, impl.ErrInvalidLimit) {
		t.Fatalf("Plan with a short row pitch error = %v, want ErrInvalidLimit", err)
	}
	after := p.Segments()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("segments changed after rejected plans: %+v then %+v", before, after)
	}
	stats := p.Stats()
	if stats.Segments != 2 || stats.Committed != 0 {
		t.Fatalf("stats after rejected plans = %+v, want 2 segments and 0 committed", stats)
	}
}

func TestPlanSplitsRowsIntoContiguousBands(t *testing.T) {
	p := newBandPlanner(t, 2, 1024)
	mustPlanBands(t, p, 4, 6, 4, 5, 16)
	segs := p.Segments()
	if len(segs) != 3 {
		t.Fatalf("segments = %d, want 3", len(segs))
	}
	want := []impl.Segment{
		{Seq: 0, StartRow: 0, Rows: 2, Bytes: 37, Offset: 5, State: impl.SegmentPending},
		{Seq: 1, StartRow: 2, Rows: 2, Bytes: 37, Offset: 37, State: impl.SegmentPending},
		{Seq: 2, StartRow: 4, Rows: 2, Bytes: 37, Offset: 69, State: impl.SegmentPending},
	}
	if !reflect.DeepEqual(segs, want) {
		t.Fatalf("segments = %+v, want %+v", segs, want)
	}
	for i := 1; i < len(segs); i++ {
		if segs[i-1].StartRow+segs[i-1].Rows != segs[i].StartRow {
			t.Fatalf("segments %d and %d are not contiguous", i-1, i)
		}
	}
	last := segs[len(segs)-1]
	if last.StartRow+last.Rows != 6 {
		t.Fatalf("bands cover %d rows, want 6", last.StartRow+last.Rows)
	}
	if p.Remaining() != 6 {
		t.Fatalf("Remaining = %d, want 6", p.Remaining())
	}
}

func TestPlanRespectsByteLimitBeforeRowLimit(t *testing.T) {
	p := newBandPlanner(t, 8, 40)
	mustPlanBands(t, p, 4, 6, 4, 0, 16)
	segs := p.Segments()
	if len(segs) != 3 {
		t.Fatalf("segments = %d, want 3", len(segs))
	}
	for i, seg := range segs {
		if seg.Rows != 2 {
			t.Fatalf("segment %d rows = %d, want 2", i, seg.Rows)
		}
		if seg.Bytes != 32 {
			t.Fatalf("segment %d bytes = %d, want 32", i, seg.Bytes)
		}
		if seg.Bytes > 40 {
			t.Fatalf("segment %d bytes = %d exceeds the byte limit 40", i, seg.Bytes)
		}
	}
}

func TestNextReturnsSegmentsInOrderAndStops(t *testing.T) {
	p := newBandPlanner(t, 2, 1024)
	mustPlanBands(t, p, 4, 4, 4, 0, 16)
	first, err := p.Next()
	if err != nil {
		t.Fatalf("first Next failed: %v", err)
	}
	if first.Seq != 0 || first.StartRow != 0 || first.Rows != 2 || first.Bytes != 32 {
		t.Fatalf("first Next = %+v", first)
	}
	second, err := p.Next()
	if err != nil {
		t.Fatalf("second Next failed: %v", err)
	}
	if second.Seq != 1 || second.StartRow != 2 || second.Rows != 2 || second.Bytes != 32 {
		t.Fatalf("second Next = %+v", second)
	}
	if _, err := p.Next(); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("Next after the last segment error = %v, want ErrSegmentNotFound", err)
	}
	if _, err := p.Next(); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("repeated Next after the last segment error = %v, want ErrSegmentNotFound", err)
	}
}

func TestCommitRequiresOrderAndIsIdempotent(t *testing.T) {
	p := newBandPlanner(t, 2, 1024)
	mustPlanBands(t, p, 4, 4, 4, 0, 16)
	if err := p.Commit(1); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("Commit(1) before Commit(0) error = %v, want ErrOutOfOrder", err)
	}
	if stats := p.Stats(); stats.Committed != 0 {
		t.Fatalf("committed after an out-of-order commit = %d, want 0", stats.Committed)
	}
	if err := p.Commit(5); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("Commit(5) error = %v, want ErrSegmentNotFound", err)
	}
	if err := p.Commit(-1); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("Commit(-1) error = %v, want ErrSegmentNotFound", err)
	}
	if err := p.Commit(0); err != nil {
		t.Fatalf("Commit(0) failed: %v", err)
	}
	if err := p.Commit(0); err != nil {
		t.Fatalf("repeated Commit(0) failed: %v", err)
	}
	stats := p.Stats()
	if stats.Committed != 1 || stats.Pending != 1 {
		t.Fatalf("stats after a repeated commit = %+v, want 1 committed and 1 pending", stats)
	}
	if err := p.Commit(1); err != nil {
		t.Fatalf("Commit(1) failed: %v", err)
	}
	stats = p.Stats()
	if stats.Committed != 2 || stats.Pending != 0 || stats.RemainingRows != 0 {
		t.Fatalf("stats after finishing = %+v", stats)
	}
}

func TestFailMarksOnlyCurrentSegmentAndKeepsOthersPending(t *testing.T) {
	p := newBandPlanner(t, 2, 1024)
	mustPlanBands(t, p, 4, 6, 4, 0, 16)
	if err := p.Fail(1, "early"); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("Fail(1) before committing 0 error = %v, want ErrOutOfOrder", err)
	}
	if err := p.Fail(9, "unknown"); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("Fail(9) error = %v, want ErrSegmentNotFound", err)
	}
	if err := p.Commit(0); err != nil {
		t.Fatalf("Commit(0) failed: %v", err)
	}
	if err := p.Fail(1, "link lost"); err != nil {
		t.Fatalf("Fail(1) failed: %v", err)
	}
	stats := p.Stats()
	if stats.Committed != 1 || stats.Failed != 1 || stats.Pending != 1 {
		t.Fatalf("stats after a failure = %+v, want 1 committed, 1 failed, 1 pending", stats)
	}
	if stats.RemainingRows != 2 {
		t.Fatalf("remaining rows after a failure = %d, want 2", stats.RemainingRows)
	}
	segs := p.Segments()
	if segs[1].State != impl.SegmentFailed || segs[1].Failure != "link lost" {
		t.Fatalf("failed segment = %+v", segs[1])
	}
	if segs[0].State != impl.SegmentCommitted || segs[0].Failure != "" {
		t.Fatalf("committed segment changed by a later failure: %+v", segs[0])
	}
	if err := p.Commit(2); err != nil {
		t.Fatalf("Commit(2) after a failure failed: %v", err)
	}
	stats = p.Stats()
	if stats.Committed != 2 || stats.Failed != 1 || stats.Pending != 0 || stats.RemainingRows != 0 {
		t.Fatalf("stats after finishing past a failure = %+v", stats)
	}
	if err := p.Commit(1); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("Commit(1) on a failed segment error = %v, want ErrOutOfOrder", err)
	}
}

func TestBytesAndLookupsRejectUnknownSeqWithoutSideEffects(t *testing.T) {
	p := newBandPlanner(t, 2, 1024)
	mustPlanBands(t, p, 4, 4, 4, 0, 16)
	before := p.Stats()
	got, err := p.Bytes(0)
	if err != nil || got != 32 {
		t.Fatalf("Bytes(0) = %d, %v, want 32, nil", got, err)
	}
	for _, seq := range []int{-1, 2, 99} {
		if _, err := p.Bytes(seq); !errors.Is(err, impl.ErrSegmentNotFound) {
			t.Fatalf("Bytes(%d) error = %v, want ErrSegmentNotFound", seq, err)
		}
	}
	p.Next()
	p.Bytes(1)
	after := p.Stats()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("read-only queries changed stats: %+v then %+v", before, after)
	}
}

func TestStatsTrackSegmentsProgressAndRemainingRows(t *testing.T) {
	p := newBandPlanner(t, 2, 1024)
	mustPlanBands(t, p, 4, 6, 4, 0, 16)
	stats := p.Stats()
	if stats.Segments != 3 || stats.Committed != 0 || stats.Pending != 3 || stats.Failed != 0 {
		t.Fatalf("initial stats = %+v", stats)
	}
	if stats.TotalRows != 6 || stats.RemainingRows != 6 || stats.TotalBytes != 96 {
		t.Fatalf("initial totals = %+v", stats)
	}
	if err := p.Commit(0); err != nil {
		t.Fatalf("Commit(0) failed: %v", err)
	}
	stats = p.Stats()
	if stats.Segments != stats.Committed+stats.Pending+stats.Failed {
		t.Fatalf("segment states do not add up: %+v", stats)
	}
	if stats.Committed != 1 || stats.Pending != 2 || stats.RemainingRows != 4 {
		t.Fatalf("stats after one commit = %+v", stats)
	}
	if p.Remaining() != 4 {
		t.Fatalf("Remaining = %d, want 4", p.Remaining())
	}
}

func TestPlanIsDeterministicAndResetsProgress(t *testing.T) {
	p := newBandPlanner(t, 3, 1024)
	mustPlanBands(t, p, 4, 6, 4, 0, 16)
	first := p.Segments()
	if len(first) != 2 {
		t.Fatalf("segments = %d, want 2", len(first))
	}
	if err := p.Commit(0); err != nil {
		t.Fatalf("Commit(0) failed: %v", err)
	}
	mustPlanBands(t, p, 4, 6, 4, 0, 16)
	second := p.Segments()
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("replanning changed segments: %+v then %+v", first, second)
	}
	if stats := p.Stats(); stats.Committed != 0 || stats.Pending != 2 {
		t.Fatalf("replanning did not reset progress: %+v", stats)
	}
	other := newBandPlanner(t, 3, 1024)
	mustPlanBands(t, other, 4, 6, 4, 0, 16)
	if !reflect.DeepEqual(second, other.Segments()) {
		t.Fatalf("two planners disagree: %+v and %+v", second, other.Segments())
	}
}

func TestSnapshotRestorePreservesProgressAndFailures(t *testing.T) {
	p := newBandPlanner(t, 2, 1024)
	mustPlanBands(t, p, 4, 6, 4, 0, 16)
	if err := p.Commit(0); err != nil {
		t.Fatalf("Commit(0) failed: %v", err)
	}
	if err := p.Fail(1, "band unreadable"); err != nil {
		t.Fatalf("Fail(1) failed: %v", err)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data.Segments) != 3 {
		t.Fatalf("snapshot segments = %d, want 3", len(data.Segments))
	}
	fresh := newBandPlanner(t, 1, 1)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(fresh.Segments(), p.Segments()) {
		t.Fatalf("restored segments = %+v, want %+v", fresh.Segments(), p.Segments())
	}
	if !reflect.DeepEqual(fresh.Stats(), p.Stats()) {
		t.Fatalf("restored stats = %+v, want %+v", fresh.Stats(), p.Stats())
	}
	if fresh.Remaining() != 2 {
		t.Fatalf("Remaining after restore = %d, want 2", fresh.Remaining())
	}
	if err := fresh.Commit(2); err != nil {
		t.Fatalf("Commit(2) after restore failed: %v", err)
	}
	stats := fresh.Stats()
	if stats.Committed != 2 || stats.Failed != 1 || stats.RemainingRows != 0 {
		t.Fatalf("stats after finishing a restored planner = %+v", stats)
	}
}

func TestRestoreRejectsCorruptStateKeepingCurrent(t *testing.T) {
	p := newBandPlanner(t, 2, 1024)
	mustPlanBands(t, p, 4, 4, 4, 0, 16)
	if err := p.Commit(0); err != nil {
		t.Fatalf("Commit(0) failed: %v", err)
	}
	good, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	beforeSegs := p.Segments()
	beforeStats := p.Stats()
	corrupt := make([]impl.BandState, 0, 6)
	badVersion := cloneBandState(good)
	badVersion.Version = 0
	corrupt = append(corrupt, badVersion)
	badLimits := cloneBandState(good)
	badLimits.MaxBytes = 0
	corrupt = append(corrupt, badLimits)
	badSeq := cloneBandState(good)
	badSeq.Segments[1].Seq = 4
	corrupt = append(corrupt, badSeq)
	badRows := cloneBandState(good)
	badRows.Segments[1].Rows = 3
	corrupt = append(corrupt, badRows)
	badCursor := cloneBandState(good)
	badCursor.CommitCursor = 9
	corrupt = append(corrupt, badCursor)
	badState := cloneBandState(good)
	badState.Segments[1].State = "done"
	corrupt = append(corrupt, badState)
	for i, state := range corrupt {
		if err := p.Restore(state); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore of corrupt state %d error = %v, want ErrInvalidSnapshot", i, err)
		}
	}
	if !reflect.DeepEqual(p.Segments(), beforeSegs) {
		t.Fatalf("segments changed after rejected restores")
	}
	if !reflect.DeepEqual(p.Stats(), beforeStats) {
		t.Fatalf("stats changed after rejected restores: %+v then %+v", beforeStats, p.Stats())
	}
	if err := p.Commit(1); err != nil {
		t.Fatalf("Commit(1) after rejected restores failed: %v", err)
	}
	fresh := newBandPlanner(t, 1, 1)
	if err := fresh.Restore(good); err != nil {
		t.Fatalf("Restore of a valid snapshot failed: %v", err)
	}
}

func TestConcurrentCommitsAreIdempotentAndCountedOnce(t *testing.T) {
	p := newBandPlanner(t, 4, 4096)
	mustPlanBands(t, p, 4, 8, 4, 0, 16)
	if len(p.Segments()) != 2 {
		t.Fatalf("segments = %d, want 2", len(p.Segments()))
	}
	const workers = 16
	for _, seq := range []int{0, 1} {
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, workers)
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(index int) {
				defer wg.Done()
				<-start
				errs[index] = p.Commit(seq)
			}(i)
		}
		close(start)
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("worker %d committing segment %d failed: %v", i, seq, err)
			}
		}
	}
	stats := p.Stats()
	if stats.Committed != 2 || stats.Pending != 0 || stats.RemainingRows != 0 {
		t.Fatalf("stats after concurrent commits = %+v", stats)
	}
	if got, err := p.Bytes(1); err != nil || got != 64 {
		t.Fatalf("Bytes(1) after concurrent commits = %d, %v, want 64, nil", got, err)
	}
}
