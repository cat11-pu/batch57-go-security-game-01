package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-01"
)

func newLayout(t *testing.T) *impl.TextureUploadLayout {
	t.Helper()
	l := impl.NewTextureUploadLayout()
	if l == nil {
		t.Fatal("NewTextureUploadLayout returned nil")
	}
	return l
}

func registerRGBA(t *testing.T, l *impl.TextureUploadLayout) {
	t.Helper()
	if err := l.RegisterFormat("rgba8", 4, 4); err != nil {
		t.Fatalf("RegisterFormat(rgba8) failed: %v", err)
	}
}

func mustPlan(t *testing.T, l *impl.TextureUploadLayout, format string, width, height, offset, pitch int) impl.UploadPlan {
	t.Helper()
	plan, err := l.Plan(format, width, height, offset, pitch)
	if err != nil {
		t.Fatalf("Plan(%q, %d, %d, %d, %d) failed: %v", format, width, height, offset, pitch, err)
	}
	return plan
}

func TestRegisterFormatRejectsInvalidInput(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	if _, err := l.Plan("missing", 4, 4, 0, 16); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("Plan with unknown format error = %v, want ErrUnknownFormat", err)
	}
	if err := l.RegisterFormat("zero-pixel", 0, 4); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("RegisterFormat with zero bytes per pixel error = %v, want ErrInvalidSize", err)
	}
	if err := l.RegisterFormat("zero-align", 4, 0); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("RegisterFormat with zero row alignment error = %v, want ErrInvalidSize", err)
	}
	if got := l.Stats().Formats; got != 1 {
		t.Fatalf("registered formats = %d, want 1", got)
	}
}

func TestPlanRejectsInvalidSizeAndOverflow(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	bad := []struct{ width, height int }{
		{0, 2},
		{-4, 2},
		{4, 0},
		{4, -3},
	}
	for _, c := range bad {
		if _, err := l.Plan("rgba8", c.width, c.height, 8, 16); !errors.Is(err, impl.ErrInvalidSize) {
			t.Fatalf("Plan size %dx%d error = %v, want ErrInvalidSize", c.width, c.height, err)
		}
	}
	const huge = 1 << 40
	if _, err := l.Plan("rgba8", huge, huge, 0, huge*4); !errors.Is(err, impl.ErrSizeOverflow) {
		t.Fatalf("Plan with an overflowing total error = %v, want ErrSizeOverflow", err)
	}
	if got := l.Stats().Rejected; got != len(bad)+1 {
		t.Fatalf("rejected plans = %d, want %d", got, len(bad)+1)
	}
}

func TestPlanRejectsSmallRowPitch(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	for _, pitch := range []int{15, 12, 0} {
		if _, err := l.Plan("rgba8", 4, 2, 8, pitch); !errors.Is(err, impl.ErrRowPitchTooSmall) {
			t.Fatalf("Plan with row pitch %d error = %v, want ErrRowPitchTooSmall", pitch, err)
		}
	}
	plan := mustPlan(t, l, "rgba8", 4, 2, 8, 16)
	if plan.RowPitch != 16 {
		t.Fatalf("row pitch = %d, want 16", plan.RowPitch)
	}
}

func TestPlanRejectsMisalignedBufferOffset(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	for _, offset := range []int{1, 2, 3, 6} {
		if _, err := l.Plan("rgba8", 4, 2, offset, 16); !errors.Is(err, impl.ErrMisalignedOffset) {
			t.Fatalf("Plan with buffer offset %d error = %v, want ErrMisalignedOffset", offset, err)
		}
	}
	plan := mustPlan(t, l, "rgba8", 4, 2, 8, 16)
	if plan.BufferOffset != 8 {
		t.Fatalf("buffer offset = %d, want 8", plan.BufferOffset)
	}
}

func TestPlanReportsFormatAndRowFields(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	plan := mustPlan(t, l, "rgba8", 4, 3, 8, 16)
	if plan.Format != "rgba8" || plan.Width != 4 || plan.Height != 3 {
		t.Fatalf("plan identity = %q %dx%d, want rgba8 4x3", plan.Format, plan.Width, plan.Height)
	}
	if plan.BytesPerPixel != 4 || plan.RowBytes != 16 || plan.RowPitch != 16 {
		t.Fatalf("plan byte fields = bpp %d row bytes %d row pitch %d, want 4/16/16", plan.BytesPerPixel, plan.RowBytes, plan.RowPitch)
	}
	if plan.BufferOffset != 8 || plan.RowAlign != 4 {
		t.Fatalf("plan offset fields = offset %d align %d, want 8/4", plan.BufferOffset, plan.RowAlign)
	}
	offsets, err := l.RowOffsets(plan)
	if err != nil {
		t.Fatalf("RowOffsets failed: %v", err)
	}
	if len(offsets) != 3 || offsets[0] != 8 {
		t.Fatalf("row offsets = %v, want three rows starting at 8", offsets)
	}
}

func TestRowOffsetsAdvanceByRowPitch(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	plan := mustPlan(t, l, "rgba8", 4, 3, 8, 16)
	offsets, err := l.RowOffsets(plan)
	if err != nil {
		t.Fatalf("RowOffsets failed: %v", err)
	}
	want := []int{8, 24, 40}
	if !reflect.DeepEqual(offsets, want) {
		t.Fatalf("row offsets = %v, want %v", offsets, want)
	}
	for i := 1; i < len(offsets); i++ {
		if offsets[i]-offsets[i-1] != plan.RowPitch {
			t.Fatalf("row %d offset delta = %d, want row pitch %d", i, offsets[i]-offsets[i-1], plan.RowPitch)
		}
	}
	end, err := l.LastRowEnd(plan)
	if err != nil {
		t.Fatalf("LastRowEnd failed: %v", err)
	}
	if end != 56 {
		t.Fatalf("last row end = %d, want 56", end)
	}
	required, err := l.RequiredBytes(plan)
	if err != nil {
		t.Fatalf("RequiredBytes failed: %v", err)
	}
	if required != 56 {
		t.Fatalf("required bytes = %d, want 56", required)
	}
}

func TestRowOffsetsStableUnderConcurrentUse(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	plan := mustPlan(t, l, "rgba8", 4, 3, 8, 16)
	want := []int{8, 24, 40}
	const workers = 8
	results := make([][]int, workers)
	failures := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			got, err := l.RowOffsets(plan)
			if err != nil {
				failures[idx] = err
				return
			}
			results[idx] = got
			if _, err := l.RequiredBytes(plan); err != nil {
				failures[idx] = err
			}
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if failures[i] != nil {
			t.Fatalf("worker %d failed: %v", i, failures[i])
		}
		if !reflect.DeepEqual(results[i], want) {
			t.Fatalf("worker %d row offsets = %v, want %v", i, results[i], want)
		}
	}
}

func TestRequiredBytesMatchesLastRowEnd(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	plan := mustPlan(t, l, "rgba8", 4, 2, 8, 16)
	required, err := l.RequiredBytes(plan)
	if err != nil {
		t.Fatalf("RequiredBytes failed: %v", err)
	}
	end, err := l.LastRowEnd(plan)
	if err != nil {
		t.Fatalf("LastRowEnd failed: %v", err)
	}
	if required != 40 || end != 40 {
		t.Fatalf("required bytes = %d, last row end = %d, want both 40", required, end)
	}
	wide := mustPlan(t, l, "rgba8", 5, 4, 0, 20)
	required, err = l.RequiredBytes(wide)
	if err != nil {
		t.Fatalf("RequiredBytes for the wide plan failed: %v", err)
	}
	end, err = l.LastRowEnd(wide)
	if err != nil {
		t.Fatalf("LastRowEnd for the wide plan failed: %v", err)
	}
	if required != 80 || end != 80 {
		t.Fatalf("wide plan required bytes = %d, last row end = %d, want both 80", required, end)
	}
}

func TestRequiredBytesForSingleRow(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	plan := mustPlan(t, l, "rgba8", 4, 1, 12, 16)
	required, err := l.RequiredBytes(plan)
	if err != nil {
		t.Fatalf("RequiredBytes failed: %v", err)
	}
	end, err := l.LastRowEnd(plan)
	if err != nil {
		t.Fatalf("LastRowEnd failed: %v", err)
	}
	if required != 28 || end != 28 {
		t.Fatalf("single row required bytes = %d, last row end = %d, want both 28", required, end)
	}
	padding, err := l.PaddingBytes(plan)
	if err != nil {
		t.Fatalf("PaddingBytes failed: %v", err)
	}
	if padding != 0 {
		t.Fatalf("single row padding = %d, want 0", padding)
	}
}

func TestLargerRowPitchAdvancesEachRow(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	plan := mustPlan(t, l, "rgba8", 3, 3, 8, 20)
	if plan.RowBytes != 12 {
		t.Fatalf("row bytes = %d, want 12", plan.RowBytes)
	}
	offsets, err := l.RowOffsets(plan)
	if err != nil {
		t.Fatalf("RowOffsets failed: %v", err)
	}
	want := []int{8, 28, 48}
	if !reflect.DeepEqual(offsets, want) {
		t.Fatalf("row offsets = %v, want %v", offsets, want)
	}
	padding, err := l.PaddingBytes(plan)
	if err != nil {
		t.Fatalf("PaddingBytes failed: %v", err)
	}
	if padding != 16 {
		t.Fatalf("padding bytes = %d, want 16", padding)
	}
}

func TestValidateAcceptsPlanAndRejectsTamperedCopies(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	plan := mustPlan(t, l, "rgba8", 4, 2, 8, 16)
	if err := l.Validate(plan); err != nil {
		t.Fatalf("Validate on a computed plan failed: %v", err)
	}
	smallPitch := plan
	smallPitch.RowPitch = 15
	if err := l.Validate(smallPitch); !errors.Is(err, impl.ErrRowPitchTooSmall) {
		t.Fatalf("Validate with small row pitch error = %v, want ErrRowPitchTooSmall", err)
	}
	misaligned := plan
	misaligned.BufferOffset = 3
	if err := l.Validate(misaligned); !errors.Is(err, impl.ErrMisalignedOffset) {
		t.Fatalf("Validate with misaligned offset error = %v, want ErrMisalignedOffset", err)
	}
	unknown := plan
	unknown.Format = "missing"
	if err := l.Validate(unknown); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("Validate with unknown format error = %v, want ErrUnknownFormat", err)
	}
}

func TestValidateDoesNotChangeStats(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	plan := mustPlan(t, l, "rgba8", 4, 2, 8, 16)
	before := l.Stats()
	for i := 0; i < 3; i++ {
		if err := l.Validate(plan); err != nil {
			t.Fatalf("Validate failed: %v", err)
		}
		if _, err := l.RowOffsets(plan); err != nil {
			t.Fatalf("RowOffsets failed: %v", err)
		}
		if _, err := l.RequiredBytes(plan); err != nil {
			t.Fatalf("RequiredBytes failed: %v", err)
		}
	}
	after := l.Stats()
	if after.Plans != before.Plans || after.Rejected != before.Rejected {
		t.Fatalf("stats changed by validation: before %+v, after %+v", before, after)
	}
	if after.Plans != 1 || after.Rejected != 0 {
		t.Fatalf("stats plans = %d rejected = %d, want 1 and 0", after.Plans, after.Rejected)
	}
	if !reflect.DeepEqual(after.PlansByFormat, before.PlansByFormat) {
		t.Fatalf("per-format stats changed by validation: before %v, after %v", before.PlansByFormat, after.PlansByFormat)
	}
}

func TestStatsAggregateByFormatAndReason(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	if err := l.RegisterFormat("bgra8", 4, 4); err != nil {
		t.Fatalf("RegisterFormat(bgra8) failed: %v", err)
	}
	mustPlan(t, l, "rgba8", 4, 2, 8, 16)
	mustPlan(t, l, "bgra8", 2, 2, 0, 8)
	if _, err := l.Plan("missing", 4, 2, 0, 16); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("unknown format error = %v, want ErrUnknownFormat", err)
	}
	if _, err := l.Plan("rgba8", 4, 2, 8, 15); !errors.Is(err, impl.ErrRowPitchTooSmall) {
		t.Fatalf("small row pitch error = %v, want ErrRowPitchTooSmall", err)
	}
	if _, err := l.Plan("rgba8", 4, 2, 3, 16); !errors.Is(err, impl.ErrMisalignedOffset) {
		t.Fatalf("misaligned offset error = %v, want ErrMisalignedOffset", err)
	}
	stats := l.Stats()
	if stats.Formats != 2 || stats.Plans != 2 || stats.Rejected != 3 {
		t.Fatalf("stats = formats %d plans %d rejected %d, want 2/2/3", stats.Formats, stats.Plans, stats.Rejected)
	}
	if stats.PlansByFormat["rgba8"] != 1 || stats.PlansByFormat["bgra8"] != 1 {
		t.Fatalf("plans by format = %v, want one plan per format", stats.PlansByFormat)
	}
	if stats.Rejections[impl.ErrUnknownFormat.Error()] != 1 {
		t.Fatalf("unknown format rejections = %d, want 1", stats.Rejections[impl.ErrUnknownFormat.Error()])
	}
	if stats.Rejections[impl.ErrRowPitchTooSmall.Error()] != 1 {
		t.Fatalf("small row pitch rejections = %d, want 1", stats.Rejections[impl.ErrRowPitchTooSmall.Error()])
	}
	if stats.Rejections[impl.ErrMisalignedOffset.Error()] != 1 {
		t.Fatalf("misaligned offset rejections = %d, want 1", stats.Rejections[impl.ErrMisalignedOffset.Error()])
	}
}

func TestSnapshotRestorePreservesLayout(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	plan := mustPlan(t, l, "rgba8", 4, 3, 8, 16)
	beforeOffsets, err := l.RowOffsets(plan)
	if err != nil {
		t.Fatalf("RowOffsets failed: %v", err)
	}
	beforeBytes, err := l.RequiredBytes(plan)
	if err != nil {
		t.Fatalf("RequiredBytes failed: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	other := newLayout(t)
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stats := other.Stats()
	if stats.Formats != 1 || stats.Plans != 1 {
		t.Fatalf("restored stats = formats %d plans %d, want 1/1", stats.Formats, stats.Plans)
	}
	restoredPlan := mustPlan(t, other, "rgba8", 4, 3, 8, 16)
	afterOffsets, err := other.RowOffsets(restoredPlan)
	if err != nil {
		t.Fatalf("RowOffsets after restore failed: %v", err)
	}
	afterBytes, err := other.RequiredBytes(restoredPlan)
	if err != nil {
		t.Fatalf("RequiredBytes after restore failed: %v", err)
	}
	if !reflect.DeepEqual(afterOffsets, beforeOffsets) {
		t.Fatalf("row offsets after restore = %v, want %v", afterOffsets, beforeOffsets)
	}
	if afterBytes != beforeBytes {
		t.Fatalf("required bytes after restore = %d, want %d", afterBytes, beforeBytes)
	}
}

func TestRestoreRejectsBadSnapshotWithoutChangingState(t *testing.T) {
	l := newLayout(t)
	registerRGBA(t, l)
	mustPlan(t, l, "rgba8", 4, 2, 8, 16)
	if err := l.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed bytes error = %v, want ErrInvalidSnapshot", err)
	}
	if err := l.Restore([]byte(`{"formats":[{"name":"broken","bytesPerPixel":0,"rowAlign":4}]}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of invalid format error = %v, want ErrInvalidSnapshot", err)
	}
	plan := mustPlan(t, l, "rgba8", 4, 2, 8, 16)
	if plan.RowBytes != 16 {
		t.Fatalf("row bytes after failed restores = %d, want 16", plan.RowBytes)
	}
	stats := l.Stats()
	if stats.Formats != 1 || stats.Plans != 2 {
		t.Fatalf("stats after failed restores = formats %d plans %d, want 1/2", stats.Formats, stats.Plans)
	}
}
