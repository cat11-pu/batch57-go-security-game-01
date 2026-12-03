package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-05"
)

func newBounds(t *testing.T) *impl.UploadBufferBounds {
	t.Helper()
	u := impl.NewUploadBufferBounds()
	if u == nil {
		t.Fatal("NewUploadBufferBounds returned nil")
	}
	return u
}

func mustSetBuffer(t *testing.T, u *impl.UploadBufferBounds, id string, length int64) {
	t.Helper()
	if err := u.SetBuffer(id, length); err != nil {
		t.Fatalf("SetBuffer(%q, %d) failed: %v", id, length, err)
	}
}

func mustPlan(t *testing.T, u *impl.UploadBufferBounds, width, height, bytesPerPixel int, bufferOffset, rowPitch int64) impl.UploadPlan {
	t.Helper()
	plan, err := u.Plan(width, height, bytesPerPixel, bufferOffset, rowPitch)
	if err != nil {
		t.Fatalf("Plan(%d, %d, %d, %d, %d) failed: %v", width, height, bytesPerPixel, bufferOffset, rowPitch, err)
	}
	return plan
}

func mustShortfall(t *testing.T, u *impl.UploadBufferBounds, plan impl.UploadPlan) int64 {
	t.Helper()
	got, err := u.Shortfall(plan)
	if err != nil {
		t.Fatalf("Shortfall failed: %v", err)
	}
	return got
}

func TestSetBufferRegistersAndUpdatesLength(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "tex", 70)
	if got := u.Stats().Buffers; got != 1 {
		t.Fatalf("Stats().Buffers = %d, want 1", got)
	}
	plan := mustPlan(t, u, 4, 4, 4, 0, 16) // four 16-byte rows, last row ends at 64
	if !u.Fits(plan) {
		t.Fatal("Fits = false for a 70-byte buffer holding a 64-byte upload")
	}
	mustSetBuffer(t, u, "tex", 40)
	if u.Fits(plan) {
		t.Fatal("Fits = true after the length shrank to 40 bytes")
	}
	mustSetBuffer(t, u, "tex", 100)
	if !u.Fits(plan) {
		t.Fatal("Fits = false after the length grew to 100 bytes")
	}
	if got := u.Stats().Buffers; got != 1 {
		t.Fatalf("Stats().Buffers after re-registration = %d, want 1", got)
	}
}

func TestPlanRejectsNonPositiveDimensions(t *testing.T) {
	u := newBounds(t)
	cases := []struct {
		width, height, bytesPerPixel int
		bufferOffset                 int64
	}{
		{0, 4, 4, 0},
		{4, 0, 4, 0},
		{4, 4, 0, 0},
		{4, 4, -4, 0},
		{4, 4, 4, -16},
	}
	for _, tc := range cases {
		if _, err := u.Plan(tc.width, tc.height, tc.bytesPerPixel, tc.bufferOffset, 64); !errors.Is(err, impl.ErrInvalidSize) {
			t.Fatalf("Plan(%d, %d, %d, %d) error = %v, want ErrInvalidSize", tc.width, tc.height, tc.bytesPerPixel, tc.bufferOffset, err)
		}
	}
}

func TestRowBytesMultipliedInSixtyFourBits(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "huge", 1<<60)
	plan := mustPlan(t, u, 1<<40, 1, 1<<20, 0, 1<<60)
	end, err := u.FinalRowEnd(plan)
	if err != nil {
		t.Fatalf("FinalRowEnd failed: %v", err)
	}
	if end != 1<<60 {
		t.Fatalf("FinalRowEnd = %d, want %d", int64(end), int64(1<<60))
	}
	required, err := u.RequiredBytes(plan)
	if err != nil {
		t.Fatalf("RequiredBytes failed: %v", err)
	}
	if required != 1<<60 {
		t.Fatalf("RequiredBytes = %d, want %d", required, int64(1<<60))
	}
	if !u.Fits(plan) {
		t.Fatal("Fits = false for a buffer exactly as large as one huge row")
	}
}

func TestRowPitchBelowRowBytesRejected(t *testing.T) {
	u := newBounds(t)
	for _, pitch := range []int64{63, 0, -64} {
		if _, err := u.Plan(16, 4, 4, 0, pitch); !errors.Is(err, impl.ErrRowPitchTooSmall) {
			t.Fatalf("Plan with row pitch %d error = %v, want ErrRowPitchTooSmall", pitch, err)
		}
	}
	if _, err := u.Plan(4, 4, 4, 0, 16); err != nil {
		t.Fatalf("Plan with row pitch equal to the row bytes failed: %v", err)
	}
}

func TestMisalignedOffsetRejected(t *testing.T) {
	u := newBounds(t)
	for _, offset := range []int64{32, 96} {
		if _, err := u.Plan(16, 4, 4, offset, 64); !errors.Is(err, impl.ErrMisalignedOffset) {
			t.Fatalf("Plan with offset %d error = %v, want ErrMisalignedOffset", offset, err)
		}
	}
	if _, err := u.Plan(16, 4, 4, -64, 64); !errors.Is(err, impl.ErrInvalidSize) {
		t.Fatalf("Plan with a negative offset error = %v, want ErrInvalidSize", err)
	}
	plan := mustPlan(t, u, 16, 4, 4, 64, 64)
	end, err := u.FinalRowEnd(plan)
	if err != nil {
		t.Fatalf("FinalRowEnd failed: %v", err)
	}
	if end != 320 {
		t.Fatalf("FinalRowEnd = %d, want 320", end)
	}
}

func TestBufferTooSmallAndShortfall(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "tex", 63)
	plan := mustPlan(t, u, 4, 4, 4, 0, 16)
	if err := u.Validate(plan); !errors.Is(err, impl.ErrBufferTooSmall) {
		t.Fatalf("Validate error = %v, want ErrBufferTooSmall", err)
	}
	if got := mustShortfall(t, u, plan); got != 1 {
		t.Fatalf("Shortfall for a 63-byte buffer = %d, want 1", got)
	}
	if u.Fits(plan) {
		t.Fatal("Fits = true for a buffer one byte short")
	}
	mustSetBuffer(t, u, "tex", 0)
	if got := mustShortfall(t, u, plan); got != 64 {
		t.Fatalf("Shortfall for an empty buffer = %d, want 64", got)
	}
	mustSetBuffer(t, u, "tex", 70)
	if got := mustShortfall(t, u, plan); got != 0 {
		t.Fatalf("Shortfall for a large enough buffer = %d, want 0", got)
	}
	if !u.Fits(plan) {
		t.Fatal("Fits = false for a large enough buffer")
	}
}

func TestPitchedPlanFitsWhenBufferCoversWholeRows(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "tex", 128)
	plan := mustPlan(t, u, 4, 4, 4, 0, 32) // 16-byte rows with a 32-byte pitch
	if err := u.Validate(plan); err != nil {
		t.Fatalf("Validate failed for a buffer covering every pitched row: %v", err)
	}
	if !u.Fits(plan) {
		t.Fatal("Fits = false for a buffer covering every pitched row")
	}
	if got := mustShortfall(t, u, plan); got != 0 {
		t.Fatalf("Shortfall = %d, want 0", got)
	}
}

func TestFinalRowEndAndRequiredBytes(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "tex", 250)
	plan := mustPlan(t, u, 10, 5, 3, 90, 30) // 30-byte rows, five rows, offset 90
	end, err := u.FinalRowEnd(plan)
	if err != nil {
		t.Fatalf("FinalRowEnd failed: %v", err)
	}
	if end != 240 {
		t.Fatalf("FinalRowEnd = %d, want 240", end)
	}
	required, err := u.RequiredBytes(plan)
	if err != nil {
		t.Fatalf("RequiredBytes failed: %v", err)
	}
	if required != 240 {
		t.Fatalf("RequiredBytes = %d, want 240", required)
	}
	if !u.Fits(plan) {
		t.Fatal("Fits = false for a 250-byte buffer holding a 240-byte upload")
	}
}

func TestPlanIsPureAndRepeatable(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "tex", 10) // deliberately smaller than the plan needs
	plan := mustPlan(t, u, 4, 4, 4, 0, 16)
	again := mustPlan(t, u, 4, 4, 4, 0, 16)
	if plan != again {
		t.Fatalf("repeated Plan results differ: %+v vs %+v", plan, again)
	}
	if plan.RowBytes != 16 {
		t.Fatalf("plan row bytes = %d, want 16", plan.RowBytes)
	}
	if got := u.Stats().Buffers; got != 1 {
		t.Fatalf("Stats().Buffers after Plan = %d, want 1", got)
	}
	if err := u.Validate(plan); !errors.Is(err, impl.ErrBufferTooSmall) {
		t.Fatalf("Validate error = %v, want ErrBufferTooSmall", err)
	}
	if got := u.Stats().Buffers; got != 1 {
		t.Fatalf("Stats().Buffers after Validate = %d, want 1", got)
	}
}

func TestUnknownBufferReported(t *testing.T) {
	fresh := newBounds(t)
	unbound := mustPlan(t, fresh, 4, 4, 4, 0, 16)
	if err := fresh.Validate(unbound); !errors.Is(err, impl.ErrUnknownBuffer) {
		t.Fatalf("Validate on an unregistered plan error = %v, want ErrUnknownBuffer", err)
	}
	if fresh.Fits(unbound) {
		t.Fatal("Fits = true for an unregistered plan")
	}
	if _, err := fresh.Shortfall(unbound); !errors.Is(err, impl.ErrUnknownBuffer) {
		t.Fatalf("Shortfall on an unregistered plan error = %v, want ErrUnknownBuffer", err)
	}

	u := newBounds(t)
	mustSetBuffer(t, u, "tex", 70)
	bound := mustPlan(t, u, 4, 4, 4, 0, 16)
	if err := u.Validate(bound); err != nil {
		t.Fatalf("Validate before restoring an empty table failed: %v", err)
	}
	empty, err := newBounds(t).Snapshot()
	if err != nil {
		t.Fatalf("Snapshot of an empty table failed: %v", err)
	}
	if err := u.Restore(empty); err != nil {
		t.Fatalf("Restore of an empty table failed: %v", err)
	}
	if err := u.Validate(bound); !errors.Is(err, impl.ErrUnknownBuffer) {
		t.Fatalf("Validate after the buffer left the table error = %v, want ErrUnknownBuffer", err)
	}
	if u.Fits(bound) {
		t.Fatal("Fits = true after the buffer left the table")
	}
}

func TestLatestRegisteredBufferGovernsPlanning(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "small", 70)
	mustSetBuffer(t, u, "large", 140)
	plan := mustPlan(t, u, 4, 4, 4, 0, 16)
	if !u.Fits(plan) {
		t.Fatal("Fits = false for a plan against the latest 140-byte buffer")
	}

	mustSetBuffer(t, u, "small", 32)
	replanned := mustPlan(t, u, 4, 4, 4, 0, 16)
	if u.Fits(replanned) {
		t.Fatal("Fits = true for a plan against the latest 32-byte buffer")
	}
	if err := u.Validate(replanned); !errors.Is(err, impl.ErrBufferTooSmall) {
		t.Fatalf("Validate error = %v, want ErrBufferTooSmall", err)
	}
	if got := mustShortfall(t, u, replanned); got != 32 {
		t.Fatalf("Shortfall = %d, want 32", got)
	}
	if !u.Fits(plan) {
		t.Fatal("an older plan stopped fitting after another buffer was re-registered")
	}
}

func TestSnapshotRestoreKeepsBufferLengths(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "tex", 70)
	plan := mustPlan(t, u, 4, 4, 4, 0, 16)
	data, err := u.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newBounds(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := restored.Validate(plan); err != nil {
		t.Fatalf("Validate after Restore failed: %v", err)
	}
	if !restored.Fits(plan) {
		t.Fatal("Fits = false after Restore")
	}
	if got := mustShortfall(t, restored, plan); got != 0 {
		t.Fatalf("Shortfall after Restore = %d, want 0", got)
	}
	replanned := mustPlan(t, restored, 4, 4, 4, 0, 16)
	if !restored.Fits(replanned) {
		t.Fatal("a plan made after Restore does not fit the restored buffer")
	}
	if got := restored.Stats().Buffers; got != 1 {
		t.Fatalf("Stats().Buffers after Restore = %d, want 1", got)
	}
}

func TestConcurrentSetBufferAndPlan(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "tex", 64)
	plan := mustPlan(t, u, 4, 4, 4, 0, 16)

	const (
		writers = 4
		readers = 8
		loops   = 150
	)
	start := make(chan struct{})
	failures := make(chan error, writers*loops+readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				length := int64(64)
				if (i+j)%2 == 0 {
					length = 128
				}
				if err := u.SetBuffer("tex", length); err != nil {
					failures <- err
					return
				}
			}
		}(i)
	}
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				if got := u.Stats().Buffers; got != 1 {
					failures <- fmt.Errorf("Stats().Buffers = %d during concurrent registration, want 1", got)
					return
				}
				if err := u.Validate(plan); err != nil {
					failures <- fmt.Errorf("Validate failed during concurrent registration: %v", err)
					return
				}
				if _, err := u.Plan(4, 4, 4, 0, 16); err != nil {
					failures <- fmt.Errorf("Plan failed during concurrent registration: %v", err)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent access: %v", err)
	}

	mustSetBuffer(t, u, "tex", 64)
	if !u.Fits(plan) {
		t.Fatal("Fits = false after concurrent registration settled on 64 bytes")
	}
}

func TestBadSnapshotLeavesBufferTableIntact(t *testing.T) {
	u := newBounds(t)
	mustSetBuffer(t, u, "tex", 70)
	plan := mustPlan(t, u, 4, 4, 4, 0, 16)
	data, err := u.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	if err := u.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := u.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of truncated data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := u.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of no data error = %v, want ErrInvalidSnapshot", err)
	}

	if !u.Fits(plan) {
		t.Fatal("Fits = false after rejected snapshots")
	}
	if err := u.Validate(plan); err != nil {
		t.Fatalf("Validate after rejected snapshots failed: %v", err)
	}
	if got := u.Stats().Buffers; got != 1 {
		t.Fatalf("Stats().Buffers after rejected snapshots = %d, want 1", got)
	}
}

func TestFitsAgreesWithValidate(t *testing.T) {
	u := newBounds(t)
	check := func(plan impl.UploadPlan, wantFit bool) {
		t.Helper()
		err := u.Validate(plan)
		if got := err == nil; got != wantFit {
			t.Fatalf("Validate error = %v, want fit = %v", err, wantFit)
		}
		if got := u.Fits(plan); got != wantFit {
			t.Fatalf("Fits = %v, want %v", got, wantFit)
		}
	}

	mustSetBuffer(t, u, "tex", 63)
	tight := mustPlan(t, u, 4, 4, 4, 0, 16)
	check(tight, false)
	mustSetBuffer(t, u, "tex", 65)
	check(tight, true)

	pitched := mustPlan(t, u, 4, 4, 4, 0, 32)
	mustSetBuffer(t, u, "tex", 111)
	check(pitched, false)
	mustSetBuffer(t, u, "tex", 128)
	check(pitched, true)
}
