package task

import (
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-03"
)

func newAligned(t *testing.T) *impl.UploadRowAlignment {
	t.Helper()
	u, err := impl.NewUploadRowAlignment(256, 512)
	if err != nil {
		t.Fatalf("NewUploadRowAlignment(256, 512) failed: %v", err)
	}
	if u == nil {
		t.Fatal("NewUploadRowAlignment(256, 512) returned nil")
	}
	return u
}

func mustPlan(t *testing.T, u *impl.UploadRowAlignment, width, height, bytesPerPixel, bufferOffset, rowPitch int) impl.Plan {
	t.Helper()
	plan, err := u.Plan(width, height, bytesPerPixel, bufferOffset, rowPitch)
	if err != nil {
		t.Fatalf("Plan(%d, %d, %d, %d, %d) failed: %v", width, height, bytesPerPixel, bufferOffset, rowPitch, err)
	}
	return plan
}

func TestNewUploadRowAlignmentValidatesAlignment(t *testing.T) {
	u, err := impl.NewUploadRowAlignment(256, 512)
	if err != nil {
		t.Fatalf("NewUploadRowAlignment(256, 512) error = %v, want nil", err)
	}
	if u == nil {
		t.Fatal("NewUploadRowAlignment(256, 512) returned nil")
	}
	invalid := []struct{ row, offset int }{
		{0, 4},
		{-4, 4},
		{3, 4},
		{4, 6},
		{4, 0},
	}
	for _, c := range invalid {
		if _, err := impl.NewUploadRowAlignment(c.row, c.offset); !errors.Is(err, impl.ErrInvalidAlignment) {
			t.Fatalf("NewUploadRowAlignment(%d, %d) error = %v, want ErrInvalidAlignment", c.row, c.offset, err)
		}
	}
	overLimit := []struct{ row, offset int }{
		{8192, 512},
		{256, 8192},
	}
	for _, c := range overLimit {
		if _, err := impl.NewUploadRowAlignment(c.row, c.offset); !errors.Is(err, impl.ErrDeviceLimit) {
			t.Fatalf("NewUploadRowAlignment(%d, %d) error = %v, want ErrDeviceLimit", c.row, c.offset, err)
		}
	}
}

func TestSetDeviceLimitsKeepsPreviousOnInvalidInput(t *testing.T) {
	u := newAligned(t)
	if err := u.SetDeviceLimits(128, 32); err != nil {
		t.Fatalf("SetDeviceLimits(128, 32) failed: %v", err)
	}
	if got, err := u.AlignRowPitch(100); err != nil || got != 128 {
		t.Fatalf("AlignRowPitch(100) under new limits = %d, %v, want 128, nil", got, err)
	}
	if got, err := u.AlignOffset(100); err != nil || got != 128 {
		t.Fatalf("AlignOffset(100) under new limits = %d, %v, want 128, nil", got, err)
	}
	if err := u.SetDeviceLimits(64, 48); !errors.Is(err, impl.ErrInvalidAlignment) {
		t.Fatalf("SetDeviceLimits(64, 48) error = %v, want ErrInvalidAlignment", err)
	}
	if got, _ := u.AlignRowPitch(100); got != 128 {
		t.Fatalf("row alignment after a failed set = %d, want 128", got)
	}
	if got, _ := u.AlignOffset(100); got != 128 {
		t.Fatalf("offset alignment after a failed set = %d, want 128", got)
	}
	if err := u.SetDeviceLimits(0, 32); !errors.Is(err, impl.ErrInvalidAlignment) {
		t.Fatalf("SetDeviceLimits(0, 32) error = %v, want ErrInvalidAlignment", err)
	}
	if err := u.SetDeviceLimits(128, 8192); !errors.Is(err, impl.ErrDeviceLimit) {
		t.Fatalf("SetDeviceLimits(128, 8192) error = %v, want ErrDeviceLimit", err)
	}
	if got, _ := u.AlignRowPitch(100); got != 128 {
		t.Fatalf("row alignment after a device-limit failure = %d, want 128", got)
	}
	if got, _ := u.AlignOffset(100); got != 128 {
		t.Fatalf("offset alignment after a device-limit failure = %d, want 128", got)
	}
}

func TestAlignRowPitchRoundsUpAndRejectsNonPositive(t *testing.T) {
	u := newAligned(t)
	cases := []struct{ in, want int }{
		{100, 256},
		{300, 512},
		{1, 256},
		{257, 512},
	}
	for _, c := range cases {
		got, err := u.AlignRowPitch(c.in)
		if err != nil {
			t.Fatalf("AlignRowPitch(%d) failed: %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("AlignRowPitch(%d) = %d, want %d", c.in, got, c.want)
		}
	}
	for _, in := range []int{0, -1, -256} {
		if _, err := u.AlignRowPitch(in); !errors.Is(err, impl.ErrRowPitchTooSmall) {
			t.Fatalf("AlignRowPitch(%d) error = %v, want ErrRowPitchTooSmall", in, err)
		}
	}
}

func TestAlignOffsetRoundsUpAndRejectsNegative(t *testing.T) {
	u := newAligned(t)
	cases := []struct{ in, want int }{
		{0, 0},
		{1, 512},
		{256, 512},
		{512, 512},
		{513, 1024},
	}
	for _, c := range cases {
		got, err := u.AlignOffset(c.in)
		if err != nil {
			t.Fatalf("AlignOffset(%d) failed: %v", c.in, err)
		}
		if got != c.want {
			t.Fatalf("AlignOffset(%d) = %d, want %d", c.in, got, c.want)
		}
	}
	for _, in := range []int{-1, -512} {
		if _, err := u.AlignOffset(in); !errors.Is(err, impl.ErrOffsetMisaligned) {
			t.Fatalf("AlignOffset(%d) error = %v, want ErrOffsetMisaligned", in, err)
		}
	}
}

func TestPlanComputesAlignedLayout(t *testing.T) {
	u := newAligned(t)
	plan := mustPlan(t, u, 300, 4, 4, 100, 0)
	want := impl.Plan{
		Width:         300,
		Height:        4,
		BytesPerPixel: 4,
		RowBytes:      1200,
		RowAlign:      256,
		OffsetAlign:   512,
		RowPitch:      1280,
		RowPadding:    80,
		TotalPadding:  240,
		BufferOffset:  100,
		FirstRowStart: 512,
		TotalBytes:    5040,
		LastRowEnd:    5552,
	}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("Plan = %+v, want %+v", plan, want)
	}
	padding, err := u.PaddedBytes(plan)
	if err != nil {
		t.Fatalf("PaddedBytes failed: %v", err)
	}
	if padding != 240 {
		t.Fatalf("PaddedBytes = %d, want 240", padding)
	}
	single := mustPlan(t, u, 300, 1, 4, 0, 0)
	wantSingle := impl.Plan{
		Width:         300,
		Height:        1,
		BytesPerPixel: 4,
		RowBytes:      1200,
		RowAlign:      256,
		OffsetAlign:   512,
		RowPitch:      1280,
		RowPadding:    80,
		TotalPadding:  0,
		BufferOffset:  0,
		FirstRowStart: 0,
		TotalBytes:    1200,
		LastRowEnd:    1200,
	}
	if !reflect.DeepEqual(single, wantSingle) {
		t.Fatalf("single row Plan = %+v, want %+v", single, wantSingle)
	}
	singlePadding, err := u.PaddedBytes(single)
	if err != nil {
		t.Fatalf("PaddedBytes for a single row failed: %v", err)
	}
	if singlePadding != 0 {
		t.Fatalf("single row padding = %d, want 0", singlePadding)
	}
}

func TestPlanUsesExternalRowPitch(t *testing.T) {
	u := newAligned(t)
	plan := mustPlan(t, u, 300, 4, 4, 100, 1536)
	want := impl.Plan{
		Width:         300,
		Height:        4,
		BytesPerPixel: 4,
		RowBytes:      1200,
		RowAlign:      256,
		OffsetAlign:   512,
		RowPitch:      1536,
		RowPadding:    336,
		TotalPadding:  1008,
		BufferOffset:  100,
		FirstRowStart: 512,
		TotalBytes:    5808,
		LastRowEnd:    6320,
	}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("Plan with an external pitch = %+v, want %+v", plan, want)
	}
}

func TestPlanRejectsNegativeBufferOffset(t *testing.T) {
	u := newAligned(t)
	for _, offset := range []int{-1, -512, -100000} {
		if _, err := u.Plan(300, 4, 4, offset, 0); !errors.Is(err, impl.ErrOffsetMisaligned) {
			t.Fatalf("Plan with buffer offset %d error = %v, want ErrOffsetMisaligned", offset, err)
		}
	}
}

func TestPlanRejectsLayoutBeyondBufferCeiling(t *testing.T) {
	u := newAligned(t)
	if _, err := u.Plan(999999, 1<<20, 4, 0, 0); !errors.Is(err, impl.ErrSizeOverflow) {
		t.Fatalf("Plan with an oversized area error = %v, want ErrSizeOverflow", err)
	}
	if _, err := u.Plan(300, 4, 4, 1<<31, 0); !errors.Is(err, impl.ErrSizeOverflow) {
		t.Fatalf("Plan that ends beyond the buffer ceiling error = %v, want ErrSizeOverflow", err)
	}
}

func TestValidateChecksPlanConsistencyWithoutCounting(t *testing.T) {
	u := newAligned(t)
	plan := mustPlan(t, u, 300, 4, 4, 100, 0)
	before := u.Stats()
	for i := 0; i < 3; i++ {
		if err := u.Validate(plan); err != nil {
			t.Fatalf("Validate on a computed plan failed: %v", err)
		}
	}
	after := u.Stats()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("stats changed by validation: before %+v, after %+v", before, after)
	}
	badOffset := plan
	badOffset.FirstRowStart = 3
	if err := u.Validate(badOffset); !errors.Is(err, impl.ErrOffsetMisaligned) {
		t.Fatalf("Validate with a misaligned first row error = %v, want ErrOffsetMisaligned", err)
	}
	badTotal := plan
	badTotal.TotalBytes = 1
	if err := u.Validate(badTotal); !errors.Is(err, impl.ErrSizeOverflow) {
		t.Fatalf("Validate with an inconsistent total error = %v, want ErrSizeOverflow", err)
	}
	badAlign := plan
	badAlign.RowAlign = 3
	if err := u.Validate(badAlign); !errors.Is(err, impl.ErrInvalidAlignment) {
		t.Fatalf("Validate with an invalid row alignment error = %v, want ErrInvalidAlignment", err)
	}
}

func TestExplainIsStableAndReadable(t *testing.T) {
	u := newAligned(t)
	plan := mustPlan(t, u, 300, 4, 4, 100, 0)
	text := u.Explain(plan)
	if text == "" {
		t.Fatal("Explain returned an empty description")
	}
	if again := u.Explain(plan); again != text {
		t.Fatalf("Explain changed for the same plan: %q then %q", text, again)
	}
	if !strings.Contains(text, "1280") || !strings.Contains(text, "5552") {
		t.Fatalf("Explain text %q does not mention the row pitch and the last row end", text)
	}
}

func TestPlanIsDeterministicAndCounted(t *testing.T) {
	u := newAligned(t)
	first := mustPlan(t, u, 300, 4, 4, 100, 0)
	second := mustPlan(t, u, 300, 4, 4, 100, 0)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("two identical Plan calls differ: %+v and %+v", first, second)
	}
	stats := u.Stats()
	if stats.Plans != 2 {
		t.Fatalf("recorded plans = %d, want 2", stats.Plans)
	}
	if _, err := u.Plan(300, 4, 4, -1, 0); !errors.Is(err, impl.ErrOffsetMisaligned) {
		t.Fatalf("Plan with a negative offset error = %v, want ErrOffsetMisaligned", err)
	}
	stats = u.Stats()
	if stats.Plans != 2 || stats.Rejected != 1 {
		t.Fatalf("stats after a rejection = plans %d rejected %d, want 2/1", stats.Plans, stats.Rejected)
	}
	if stats.Rejections[impl.ErrOffsetMisaligned.Error()] != 1 {
		t.Fatalf("offset rejections = %d, want 1", stats.Rejections[impl.ErrOffsetMisaligned.Error()])
	}
}

func TestSetDeviceLimitsOnlyAffectsLaterPlans(t *testing.T) {
	u := newAligned(t)
	oldPlan := mustPlan(t, u, 300, 4, 4, 100, 0)
	if err := u.SetDeviceLimits(512, 1024); err != nil {
		t.Fatalf("SetDeviceLimits(512, 1024) failed: %v", err)
	}
	if oldPlan.RowPitch != 1280 || oldPlan.RowPadding != 80 || oldPlan.TotalPadding != 240 {
		t.Fatalf("old plan changed after a limit update: %+v", oldPlan)
	}
	if oldPlan.RowAlign != 256 || oldPlan.OffsetAlign != 512 || oldPlan.FirstRowStart != 512 {
		t.Fatalf("old plan alignment fields changed: %+v", oldPlan)
	}
	if err := u.Validate(oldPlan); err != nil {
		t.Fatalf("Validate on the old plan failed: %v", err)
	}
	newPlan := mustPlan(t, u, 300, 4, 4, 100, 0)
	want := impl.Plan{
		Width:         300,
		Height:        4,
		BytesPerPixel: 4,
		RowBytes:      1200,
		RowAlign:      512,
		OffsetAlign:   1024,
		RowPitch:      1536,
		RowPadding:    336,
		TotalPadding:  1008,
		BufferOffset:  100,
		FirstRowStart: 1024,
		TotalBytes:    5808,
		LastRowEnd:    6832,
	}
	if !reflect.DeepEqual(newPlan, want) {
		t.Fatalf("new plan after a limit update = %+v, want %+v", newPlan, want)
	}
	if err := u.Validate(newPlan); err != nil {
		t.Fatalf("Validate on the new plan failed: %v", err)
	}
	if got, err := u.AlignRowPitch(100); err != nil || got != 512 {
		t.Fatalf("AlignRowPitch(100) under the new limits = %d, %v, want 512, nil", got, err)
	}
	if got, err := u.AlignOffset(100); err != nil || got != 1024 {
		t.Fatalf("AlignOffset(100) under the new limits = %d, %v, want 1024, nil", got, err)
	}
}

func TestSnapshotRestorePreservesLimitsAndStats(t *testing.T) {
	u := newAligned(t)
	plan := mustPlan(t, u, 300, 4, 4, 100, 0)
	if _, err := u.Plan(300, 4, 4, -1, 0); !errors.Is(err, impl.ErrOffsetMisaligned) {
		t.Fatalf("Plan with a negative offset error = %v, want ErrOffsetMisaligned", err)
	}
	before := u.Stats()
	data, err := u.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}
	fresh, err := impl.NewUploadRowAlignment(1, 1)
	if err != nil {
		t.Fatalf("NewUploadRowAlignment(1, 1) failed: %v", err)
	}
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := fresh.Stats()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if got, err := fresh.AlignRowPitch(100); err != nil || got != 256 {
		t.Fatalf("AlignRowPitch(100) after restore = %d, %v, want 256, nil", got, err)
	}
	if got, err := fresh.AlignOffset(100); err != nil || got != 512 {
		t.Fatalf("AlignOffset(100) after restore = %d, %v, want 512, nil", got, err)
	}
	restoredPlan := mustPlan(t, fresh, 300, 4, 4, 100, 0)
	if !reflect.DeepEqual(restoredPlan, plan) {
		t.Fatalf("restored plan = %+v, want %+v", restoredPlan, plan)
	}
}

func TestRestoreRejectsBadSnapshotKeepingState(t *testing.T) {
	u := newAligned(t)
	mustPlan(t, u, 300, 4, 4, 100, 0)
	bad := [][]byte{
		[]byte("{not-json"),
		[]byte(`{"version":1,"rowAlign":3,"offsetAlign":4,"plans":0,"rejected":0}`),
		[]byte(`{"version":1,"rowAlign":8,"offsetAlign":8,"plans":-1,"rejected":0}`),
	}
	for _, data := range bad {
		if err := u.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", data, err)
		}
	}
	if got, err := u.AlignRowPitch(100); err != nil || got != 256 {
		t.Fatalf("AlignRowPitch(100) after failed restores = %d, %v, want 256, nil", got, err)
	}
	if got, err := u.AlignOffset(100); err != nil || got != 512 {
		t.Fatalf("AlignOffset(100) after failed restores = %d, %v, want 512, nil", got, err)
	}
	stats := u.Stats()
	if stats.Plans != 1 || stats.Rejected != 0 {
		t.Fatalf("stats after failed restores = plans %d rejected %d, want 1/0", stats.Plans, stats.Rejected)
	}
}

func TestConcurrentPlansUseOneLimitSetAndExactStats(t *testing.T) {
	u := newAligned(t)
	const workers = 32
	const toggles = 64
	type outcome struct {
		plan impl.Plan
		err  error
	}
	results := make([]outcome, workers)
	var workersDone sync.WaitGroup
	var toggleDone sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		workersDone.Add(1)
		go func(index int) {
			defer workersDone.Done()
			<-start
			results[index].plan, results[index].err = u.Plan(100, 2, 4, 0, 0)
		}(i)
	}
	toggleDone.Add(1)
	go func() {
		defer toggleDone.Done()
		<-start
		for i := 0; i < toggles; i++ {
			var err error
			if i%2 == 0 {
				err = u.SetDeviceLimits(512, 1024)
			} else {
				err = u.SetDeviceLimits(256, 512)
			}
			if err != nil {
				t.Errorf("SetDeviceLimits at iteration %d failed: %v", i, err)
				return
			}
		}
	}()
	close(start)
	workersDone.Wait()
	toggleDone.Wait()
	for i, result := range results {
		if result.err != nil {
			t.Fatalf("worker %d failed: %v", i, result.err)
		}
		plan := result.plan
		firstPair := plan.RowAlign == 256 && plan.OffsetAlign == 512
		secondPair := plan.RowAlign == 512 && plan.OffsetAlign == 1024
		if !firstPair && !secondPair {
			t.Fatalf("worker %d saw a mixed limit pair: %+v", i, plan)
		}
		if plan.Width != 100 || plan.Height != 2 || plan.BytesPerPixel != 4 || plan.RowBytes != 400 {
			t.Fatalf("worker %d plan geometry = %+v", i, plan)
		}
		if plan.RowPitch != 512 || plan.RowPadding != 112 || plan.TotalPadding != 112 {
			t.Fatalf("worker %d plan padding = %+v", i, plan)
		}
		if plan.BufferOffset != 0 || plan.FirstRowStart != 0 || plan.TotalBytes != 912 || plan.LastRowEnd != 912 {
			t.Fatalf("worker %d plan offsets = %+v", i, plan)
		}
		if plan.RowPitch%plan.RowAlign != 0 {
			t.Fatalf("worker %d row pitch %d is not a multiple of row align %d", i, plan.RowPitch, plan.RowAlign)
		}
	}
	stats := u.Stats()
	if stats.Plans != workers || stats.Rejected != 0 {
		t.Fatalf("stats after concurrent plans = plans %d rejected %d, want %d/0", stats.Plans, stats.Rejected, workers)
	}
}
