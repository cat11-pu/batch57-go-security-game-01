package task

import (
	"bytes"
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-02"
)

func patternBytes(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte((int(seed) + i*11) % 251)
	}
	return b
}

func filledBytes(n int, value byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = value
	}
	return b
}

func TestPlanRejectsZeroRowsAndNegativeOffsets(t *testing.T) {
	u := impl.NewUploadRowRepack()
	if _, err := u.Plan(0, 32, 64, 32, 16, 0); !errors.Is(err, impl.ErrInvalidPlan) && !errors.Is(err, impl.ErrRowBytesZero) {
		t.Fatalf("Plan with zero rows error = %v, want ErrInvalidPlan or ErrRowBytesZero", err)
	}
	if _, err := u.Plan(-8, 32, 64, 32, 16, 2); !errors.Is(err, impl.ErrInvalidPlan) && !errors.Is(err, impl.ErrRowBytesZero) {
		t.Fatalf("Plan with a negative source offset error = %v, want ErrInvalidPlan or ErrRowBytesZero", err)
	}
	if _, err := u.Plan(0, 32, -8, 32, 16, 2); !errors.Is(err, impl.ErrInvalidPlan) && !errors.Is(err, impl.ErrRowBytesZero) {
		t.Fatalf("Plan with a negative target offset error = %v, want ErrInvalidPlan or ErrRowBytesZero", err)
	}
	if got := u.Stats().Plans; got != 0 {
		t.Fatalf("Stats().Plans after rejected plans = %d, want 0", got)
	}
}

func TestPlanRejectsZeroRowBytes(t *testing.T) {
	u := impl.NewUploadRowRepack()
	if _, err := u.Plan(0, 32, 64, 32, 0, 2); !errors.Is(err, impl.ErrRowBytesZero) {
		t.Fatalf("Plan with zero row bytes error = %v, want ErrRowBytesZero", err)
	}
	if _, err := u.Plan(0, 32, 64, 32, -4, 2); !errors.Is(err, impl.ErrRowBytesZero) {
		t.Fatalf("Plan with negative row bytes error = %v, want ErrRowBytesZero", err)
	}
}

func TestPlanRejectsPitchBelowRowBytes(t *testing.T) {
	u := impl.NewUploadRowRepack()
	if _, err := u.Plan(0, 8, 64, 32, 16, 2); !errors.Is(err, impl.ErrRowPitchTooSmall) {
		t.Fatalf("Plan with a short source pitch error = %v, want ErrRowPitchTooSmall", err)
	}
	if _, err := u.Plan(0, 32, 64, 12, 16, 2); !errors.Is(err, impl.ErrRowPitchTooSmall) {
		t.Fatalf("Plan with a short target pitch error = %v, want ErrRowPitchTooSmall", err)
	}
}

func TestRepackRejectsShortBuffers(t *testing.T) {
	u := impl.NewUploadRowRepack()
	plan, err := u.Plan(0, 32, 128, 32, 16, 2)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	src := patternBytes(48, 3)
	dst := patternBytes(100, 9)
	dstBefore := append([]byte(nil), dst...)
	if err := u.Repack(src, dst, plan); !errors.Is(err, impl.ErrBufferTooSmall) {
		t.Fatalf("Repack into a short target error = %v, want ErrBufferTooSmall", err)
	}
	if !bytes.Equal(dst, dstBefore) {
		t.Fatalf("a rejected Repack changed the target buffer")
	}
	if got := u.Stats().Repacks; got != 0 {
		t.Fatalf("Stats().Repacks after a rejected Repack = %d, want 0", got)
	}

	shortSrc := patternBytes(40, 5)
	wideDst := filledBytes(200, 0x5A)
	if err := u.Repack(shortSrc, wideDst, plan); !errors.Is(err, impl.ErrBufferTooSmall) {
		t.Fatalf("Repack from a short source error = %v, want ErrBufferTooSmall", err)
	}
}

func TestRepackCopiesOnlyRowBytes(t *testing.T) {
	u := impl.NewUploadRowRepack()
	plan, err := u.Plan(0, 24, 8, 40, 16, 3)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	src := patternBytes(64, 1)
	dst := filledBytes(112, 0xEE)
	want := filledBytes(112, 0xEE)
	for row := 0; row < 3; row++ {
		copy(want[8+row*40:8+row*40+16], src[row*24:row*24+16])
	}

	if err := u.Repack(src, dst, plan); err != nil {
		t.Fatalf("Repack failed: %v", err)
	}
	if !bytes.Equal(dst, want) {
		t.Fatalf("target = % x, want % x", dst, want)
	}
}

func TestRepackLeavesSourceUntouched(t *testing.T) {
	u := impl.NewUploadRowRepack()
	plan, err := u.Plan(8, 32, 0, 32, 16, 2)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	src := patternBytes(56, 2)
	srcBefore := append([]byte(nil), src...)
	dst := filledBytes(64, 0x00)
	if err := u.Repack(src, dst, plan); err != nil {
		t.Fatalf("Repack failed: %v", err)
	}
	if !bytes.Equal(src, srcBefore) {
		t.Fatalf("Repack changed the source buffer")
	}

	want := filledBytes(64, 0x00)
	for row := 0; row < 2; row++ {
		copy(want[row*32:row*32+16], srcBefore[8+row*32:8+row*32+16])
	}
	if !bytes.Equal(dst, want) {
		t.Fatalf("target = % x, want % x", dst, want)
	}
}

func TestRepackRepeatedTwiceIsByteIdentical(t *testing.T) {
	u := impl.NewUploadRowRepack()
	plan, err := u.Plan(0, 24, 16, 40, 16, 3)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	src := patternBytes(64, 6)
	first := filledBytes(160, 0xEE)
	second := filledBytes(160, 0xEE)
	if err := u.Repack(src, first, plan); err != nil {
		t.Fatalf("first Repack failed: %v", err)
	}
	if err := u.Repack(src, second, plan); err != nil {
		t.Fatalf("second Repack failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("two runs of the same plan differ")
	}
	if err := u.Repack(src, first, plan); err != nil {
		t.Fatalf("third Repack failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("a repeated Repack changed the target bytes")
	}
	if got := u.Stats().Repacks; got != 3 {
		t.Fatalf("Stats().Repacks = %d, want 3", got)
	}
}

func TestRepackNonOverlappingInPlaceMatchesDistinct(t *testing.T) {
	u := impl.NewUploadRowRepack()
	plan, err := u.Plan(0, 24, 64, 40, 16, 2)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	origin := patternBytes(128, 7)
	inPlace := append([]byte(nil), origin...)
	if err := u.Repack(inPlace, inPlace, plan); err != nil {
		t.Fatalf("in-place Repack failed: %v", err)
	}
	want := append([]byte(nil), origin...)
	copy(want[64:80], origin[0:16])
	copy(want[104:120], origin[24:40])
	if !bytes.Equal(inPlace, want) {
		t.Fatalf("in-place target = % x, want % x", inPlace, want)
	}

	sepSrc := append([]byte(nil), origin[:40]...)
	sepDst := filledBytes(120, 0xEE)
	if err := u.Repack(sepSrc, sepDst, plan); err != nil {
		t.Fatalf("separate-buffer Repack failed: %v", err)
	}
	wantSep := filledBytes(120, 0xEE)
	copy(wantSep[64:80], origin[0:16])
	copy(wantSep[104:120], origin[24:40])
	if !bytes.Equal(sepDst, wantSep) {
		t.Fatalf("separate-buffer target = % x, want % x", sepDst, wantSep)
	}
}

func TestOverlapsAndDirectionFromPlan(t *testing.T) {
	u := impl.NewUploadRowRepack()

	touching := impl.RepackPlan{SrcOffset: 0, SrcPitch: 32, DstOffset: 48, DstPitch: 32, RowBytes: 16, Rows: 2}
	if u.Overlaps(touching) {
		t.Fatalf("Overlaps reports an intersection for two ranges that only touch")
	}
	if got := u.Direction(touching); got != impl.DirectionBackward {
		t.Fatalf("Direction of a plan with a larger target offset = %q, want %q", got, impl.DirectionBackward)
	}

	apart := impl.RepackPlan{SrcOffset: 64, SrcPitch: 32, DstOffset: 0, DstPitch: 32, RowBytes: 16, Rows: 2}
	if u.Overlaps(apart) {
		t.Fatalf("Overlaps reports an intersection for two separate ranges")
	}
	if got := u.Direction(apart); got != impl.DirectionForward {
		t.Fatalf("Direction of a plan with a smaller target offset = %q, want %q", got, impl.DirectionForward)
	}

	crossing := impl.RepackPlan{SrcOffset: 0, SrcPitch: 64, DstOffset: 8, DstPitch: 64, RowBytes: 16, Rows: 2}
	if !u.Overlaps(crossing) {
		t.Fatalf("Overlaps misses the intersection of the source and target ranges")
	}
	if got := u.Direction(crossing); got != impl.DirectionBackward {
		t.Fatalf("Direction of a crossing plan = %q, want %q", got, impl.DirectionBackward)
	}
}

func TestRepackInPlaceForwardOverlap(t *testing.T) {
	u := impl.NewUploadRowRepack()
	plan, err := u.Plan(32, 24, 0, 24, 16, 2)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	origin := patternBytes(96, 11)
	buf := append([]byte(nil), origin...)
	if err := u.Repack(buf, buf, plan); err != nil {
		t.Fatalf("in-place Repack failed: %v", err)
	}
	want := append([]byte(nil), origin...)
	copy(want[0:16], origin[32:48])
	copy(want[24:40], origin[56:72])
	if !bytes.Equal(buf, want) {
		t.Fatalf("target = % x, want % x", buf, want)
	}
}

func TestRepackRejectsAmbiguousOverlap(t *testing.T) {
	u := impl.NewUploadRowRepack()
	if _, err := u.Plan(0, 24, 0, 32, 16, 2); !errors.Is(err, impl.ErrOverlapAmbiguous) {
		t.Fatalf("Plan with equal offsets and intersecting ranges error = %v, want ErrOverlapAmbiguous", err)
	}

	plan := impl.RepackPlan{SrcOffset: 0, SrcPitch: 24, DstOffset: 0, DstPitch: 32, RowBytes: 16, Rows: 2}
	src := patternBytes(48, 13)
	dst := patternBytes(64, 17)
	dstBefore := append([]byte(nil), dst...)
	if err := u.Repack(src, dst, plan); !errors.Is(err, impl.ErrOverlapAmbiguous) {
		t.Fatalf("Repack with an ambiguous overlap error = %v, want ErrOverlapAmbiguous", err)
	}
	if !bytes.Equal(dst, dstBefore) {
		t.Fatalf("a rejected ambiguous plan changed the target buffer")
	}
	if got := u.Stats().Repacks; got != 0 {
		t.Fatalf("Stats().Repacks after a rejected ambiguous plan = %d, want 0", got)
	}
}

func TestRowMapIsDeterministicAndBytesCounts(t *testing.T) {
	u := impl.NewUploadRowRepack()
	plan, err := u.Plan(4, 32, 8, 48, 16, 4)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	spans := u.RowMap(plan)
	if len(spans) != 4 {
		t.Fatalf("RowMap length = %d, want 4", len(spans))
	}
	if !reflect.DeepEqual(spans, u.RowMap(plan)) {
		t.Fatalf("two RowMap calls of the same plan differ")
	}
	if spans[0] != (impl.RowSpan{Row: 0, SrcOffset: 4, DstOffset: 8, Bytes: 16}) {
		t.Fatalf("first span = %+v, want row 0 at 4 -> 8 with 16 bytes", spans[0])
	}
	if spans[3] != (impl.RowSpan{Row: 3, SrcOffset: 100, DstOffset: 152, Bytes: 16}) {
		t.Fatalf("last span = %+v, want row 3 at 100 -> 152 with 16 bytes", spans[3])
	}
	if got := u.Bytes(plan); got != 64 {
		t.Fatalf("Bytes(plan) = %d, want 64", got)
	}
	if got := u.Bytes(impl.RepackPlan{}); got != 0 {
		t.Fatalf("Bytes of an empty plan = %d, want 0", got)
	}
}

func TestStatsSummarizeRepacks(t *testing.T) {
	u := impl.NewUploadRowRepack()
	if got := u.Stats(); got != (impl.RepackStats{}) {
		t.Fatalf("Stats of a fresh repacker = %+v, want zero", got)
	}

	noOverlap, err := u.Plan(0, 32, 128, 32, 16, 2)
	if err != nil {
		t.Fatalf("Plan without overlap failed: %v", err)
	}
	overlap, err := u.Plan(0, 32, 8, 64, 16, 3)
	if err != nil {
		t.Fatalf("Plan with overlap failed: %v", err)
	}

	src := patternBytes(96, 21)
	if err := u.Repack(src, filledBytes(192, 0x00), noOverlap); err != nil {
		t.Fatalf("Repack without overlap failed: %v", err)
	}
	if err := u.Repack(src, filledBytes(192, 0x00), overlap); err != nil {
		t.Fatalf("Repack with overlap failed: %v", err)
	}

	want := impl.RepackStats{Plans: 2, Repacks: 2, Rows: 5, BytesCopied: 80, Overlaps: 1}
	if got := u.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
}

func TestSnapshotRestoreReplaysPlan(t *testing.T) {
	u := impl.NewUploadRowRepack()
	plan, err := u.Plan(0, 24, 16, 40, 16, 3)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	src := patternBytes(64, 23)
	first := filledBytes(160, 0xEE)
	if err := u.Repack(src, first, plan); err != nil {
		t.Fatalf("Repack failed: %v", err)
	}
	before := u.Stats()

	data, err := u.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("Snapshot returned an empty payload")
	}

	restored := impl.NewUploadRowRepack()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("restored Stats = %+v, want %+v", got, before)
	}

	if err := restored.Restore([]byte("{not json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("Stats after a rejected Restore = %+v, want %+v", got, before)
	}

	second := filledBytes(160, 0xEE)
	if err := restored.Repack(src, second, plan); err != nil {
		t.Fatalf("Repack on the restored repacker failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("replayed target differs from the original target")
	}
	if got := restored.Stats().Repacks; got != before.Repacks+1 {
		t.Fatalf("Stats().Repacks after replay = %d, want %d", got, before.Repacks+1)
	}
}

func TestConcurrentRepacksKeepStatsConsistent(t *testing.T) {
	u := impl.NewUploadRowRepack()
	plan, err := u.Plan(0, 32, 16, 48, 16, 4)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	const workers = 8
	srcs := make([][]byte, workers)
	outs := make([][]byte, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		srcs[i] = patternBytes(128, byte(i+1))
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			dst := filledBytes(192, 0xEE)
			errs[i] = u.Repack(srcs[i], dst, plan)
			outs[i] = dst
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Repack %d failed: %v", i, errs[i])
		}
		for row := 0; row < 4; row++ {
			got := outs[i][16+row*48 : 16+row*48+16]
			want := srcs[i][row*32 : row*32+16]
			if !bytes.Equal(got, want) {
				t.Fatalf("worker %d row %d = % x, want % x", i, row, got, want)
			}
		}
	}

	want := impl.RepackStats{Plans: 1, Repacks: workers, Rows: 4 * workers, BytesCopied: 64 * workers, Overlaps: workers}
	if got := u.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
}
