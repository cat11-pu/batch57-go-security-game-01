package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-03"
)

func newHitch(t *testing.T, maxAxleLoad, alignTolerance int) *impl.AxleLoadHitch {
	t.Helper()
	h := impl.NewAxleLoadHitch(maxAxleLoad, alignTolerance)
	if h == nil {
		t.Fatal("NewAxleLoadHitch returned nil")
	}
	return h
}

func registerTrailer(t *testing.T, h *impl.AxleLoadHitch, id string, frontBase, rearBase int) {
	t.Helper()
	if err := h.RegisterTrailer(id, frontBase, rearBase); err != nil {
		t.Fatalf("RegisterTrailer(%q, %d, %d) failed: %v", id, frontBase, rearBase, err)
	}
}

func loadCargo(t *testing.T, h *impl.AxleLoadHitch, id string, weight, offset int) {
	t.Helper()
	if err := h.LoadCargo(id, weight, offset); err != nil {
		t.Fatalf("LoadCargo(%q, %d, %d) failed: %v", id, weight, offset, err)
	}
}

func lockTrailer(t *testing.T, h *impl.AxleLoadHitch, id string) {
	t.Helper()
	if err := h.LockHitch(id); err != nil {
		t.Fatalf("LockHitch(%q) failed: %v", id, err)
	}
}

func TestRegisterRejectsNonPositiveBase(t *testing.T) {
	h := newHitch(t, 5000, 50)
	if err := h.RegisterTrailer("t1", 0, 900); !errors.Is(err, impl.ErrInvalidBase) {
		t.Fatalf("RegisterTrailer with a zero front base error = %v, want ErrInvalidBase", err)
	}
	if err := h.RegisterTrailer("t1", 1100, -1); !errors.Is(err, impl.ErrInvalidBase) {
		t.Fatalf("RegisterTrailer with a negative rear base error = %v, want ErrInvalidBase", err)
	}
	if err := h.RegisterTractor("unit-1", -5, 900); !errors.Is(err, impl.ErrInvalidBase) {
		t.Fatalf("RegisterTractor with a negative front base error = %v, want ErrInvalidBase", err)
	}
	if stats := h.Stats(); stats.Tractors != 0 || stats.Trailers != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want an empty registry", stats)
	}

	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 2000, 0)
	if err := h.RegisterTrailer("t1", -3, 900); !errors.Is(err, impl.ErrInvalidBase) {
		t.Fatalf("re-registering with a negative base error = %v, want ErrInvalidBase", err)
	}
	front, rear, err := h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads after a rejected re-registration failed: %v", err)
	}
	if front != 900 || rear != 1100 {
		t.Fatalf("axle loads after a rejected re-registration = %d/%d, want 900/1100", front, rear)
	}
}

func TestTractorAndTrailerRegistriesAreSeparate(t *testing.T) {
	h := newHitch(t, 5000, 50)
	if err := h.RegisterTractor("unit-1", 3000, 4000); err != nil {
		t.Fatalf("RegisterTractor(unit-1) failed: %v", err)
	}
	registerTrailer(t, h, "unit-1", 1100, 900)
	loadCargo(t, h, "unit-1", 2000, 0)

	stats := h.Stats()
	if stats.Tractors != 1 || stats.Trailers != 1 {
		t.Fatalf("Stats = %+v, want one tractor and one trailer under the same identifier", stats)
	}
	front, rear, err := h.AxleLoads("unit-1")
	if err != nil {
		t.Fatalf("AxleLoads(unit-1) failed: %v", err)
	}
	if front != 900 || rear != 1100 {
		t.Fatalf("axle loads = %d/%d, want the trailer bases 900/1100 rather than the tractor bases", front, rear)
	}
}

func TestUnknownTrailerRejected(t *testing.T) {
	h := newHitch(t, 5000, 50)
	if err := h.RegisterTractor("unit-1", 1100, 900); err != nil {
		t.Fatalf("RegisterTractor(unit-1) failed: %v", err)
	}
	if err := h.LoadCargo("ghost", 100, 0); !errors.Is(err, impl.ErrTrailerUnknown) {
		t.Fatalf("LoadCargo on an unknown trailer error = %v, want ErrTrailerUnknown", err)
	}
	if err := h.ShiftCargo("ghost", 10); !errors.Is(err, impl.ErrTrailerUnknown) {
		t.Fatalf("ShiftCargo on an unknown trailer error = %v, want ErrTrailerUnknown", err)
	}
	if err := h.AlignHitch("ghost", 0); !errors.Is(err, impl.ErrTrailerUnknown) {
		t.Fatalf("AlignHitch on an unknown trailer error = %v, want ErrTrailerUnknown", err)
	}
	if err := h.LockHitch("ghost"); !errors.Is(err, impl.ErrTrailerUnknown) {
		t.Fatalf("LockHitch on an unknown trailer error = %v, want ErrTrailerUnknown", err)
	}
	if err := h.SetParkBrake("ghost", true); !errors.Is(err, impl.ErrTrailerUnknown) {
		t.Fatalf("SetParkBrake on an unknown trailer error = %v, want ErrTrailerUnknown", err)
	}
	if err := h.Uncouple("ghost", 0); !errors.Is(err, impl.ErrTrailerUnknown) {
		t.Fatalf("Uncouple on an unknown trailer error = %v, want ErrTrailerUnknown", err)
	}
	if _, _, err := h.AxleLoads("ghost"); !errors.Is(err, impl.ErrTrailerUnknown) {
		t.Fatalf("AxleLoads on an unknown trailer error = %v, want ErrTrailerUnknown", err)
	}
	if stats := h.Stats(); stats.Trailers != 0 {
		t.Fatalf("Stats = %+v, want no trailer after operations on an unknown identifier", stats)
	}
}

func TestLoadCargoSplitsAxleLoads(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)

	loadCargo(t, h, "t1", 2000, 0)
	front, rear, err := h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) failed: %v", err)
	}
	if front != 900 || rear != 1100 {
		t.Fatalf("axle loads at the middle of the wheelbase = %d/%d, want 900/1100", front, rear)
	}
	if front+rear != 2000 {
		t.Fatalf("axle load sum = %d, want the cargo weight 2000", front+rear)
	}

	loadCargo(t, h, "t1", 2000, 200)
	front, rear, err = h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) after a rearward load failed: %v", err)
	}
	if front != 700 || rear != 1300 {
		t.Fatalf("axle loads with the cargo 200 rearward = %d/%d, want 700/1300", front, rear)
	}
	if front+rear != 2000 {
		t.Fatalf("axle load sum = %d, want the cargo weight 2000", front+rear)
	}

	loadCargo(t, h, "t1", 2000, -200)
	front, rear, err = h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) after a forward load failed: %v", err)
	}
	if front != 1100 || rear != 900 {
		t.Fatalf("axle loads with the cargo 200 forward = %d/%d, want 1100/900", front, rear)
	}
}

func TestShiftCargoMovesShareRearward(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 1600, 0)

	front, rear, err := h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) failed: %v", err)
	}
	if front != 720 || rear != 880 {
		t.Fatalf("axle loads at offset 0 = %d/%d, want 720/880", front, rear)
	}

	if err := h.ShiftCargo("t1", 300); err != nil {
		t.Fatalf("ShiftCargo(t1, 300) failed: %v", err)
	}
	front, rear, err = h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) after ShiftCargo failed: %v", err)
	}
	if front != 480 || rear != 1120 {
		t.Fatalf("axle loads at offset 300 = %d/%d, want 480/1120", front, rear)
	}

	if err := h.ShiftCargo("t1", 0); err != nil {
		t.Fatalf("ShiftCargo(t1, 0) failed: %v", err)
	}
	front, rear, err = h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) after the second ShiftCargo failed: %v", err)
	}
	if front != 720 || rear != 880 {
		t.Fatalf("axle loads back at offset 0 = %d/%d, want 720/880", front, rear)
	}
	if stats := h.Stats(); stats.CargoWeight != 1600 {
		t.Fatalf("Stats cargo weight = %d, want 1600 after shifts that keep the weight", stats.CargoWeight)
	}
}

func TestCargoChangeBlockedWhileLocked(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 2000, 0)
	if err := h.AlignHitch("t1", 0); err != nil {
		t.Fatalf("AlignHitch(t1, 0) failed: %v", err)
	}
	lockTrailer(t, h, "t1")

	if err := h.LoadCargo("t1", 3000, 0); !errors.Is(err, impl.ErrCargoLocked) {
		t.Fatalf("LoadCargo on a locked trailer error = %v, want ErrCargoLocked", err)
	}
	if err := h.ShiftCargo("t1", 300); !errors.Is(err, impl.ErrCargoLocked) {
		t.Fatalf("ShiftCargo on a locked trailer error = %v, want ErrCargoLocked", err)
	}
	front, rear, err := h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) failed: %v", err)
	}
	if front != 900 || rear != 1100 {
		t.Fatalf("axle loads after rejected cargo changes = %d/%d, want the unchanged 900/1100", front, rear)
	}
	if stats := h.Stats(); stats.CargoWeight != 2000 {
		t.Fatalf("Stats cargo weight = %d, want the unchanged 2000", stats.CargoWeight)
	}
}

func TestLockRejectedWhenLoadOverLimit(t *testing.T) {
	h := newHitch(t, 2000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 2400, 0)
	if err := h.AlignHitch("t1", 0); err != nil {
		t.Fatalf("AlignHitch(t1, 0) failed: %v", err)
	}
	if err := h.LockHitch("t1"); !errors.Is(err, impl.ErrAxleOverload) {
		t.Fatalf("LockHitch above the axle load ceiling error = %v, want ErrAxleOverload", err)
	}
	if stats := h.Stats(); stats.Hitched != 0 {
		t.Fatalf("Stats after a rejected overload lock = %+v, want no hitched trailer", stats)
	}
	front, rear, err := h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) after a rejected overload lock failed: %v", err)
	}
	if front != 1080 || rear != 1320 {
		t.Fatalf("axle loads kept for inspection = %d/%d, want 1080/1320", front, rear)
	}

	loadCargo(t, h, "t1", 1800, 0)
	if err := h.AlignHitch("t1", 0); err != nil {
		t.Fatalf("AlignHitch(t1, 0) after unloading failed: %v", err)
	}
	lockTrailer(t, h, "t1")
	if stats := h.Stats(); stats.Hitched != 1 {
		t.Fatalf("Stats after unloading and locking = %+v, want one hitched trailer", stats)
	}
}

func TestLockWithinToleranceSucceeds(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 2000, 0)
	if err := h.AlignHitch("t1", 20); err != nil {
		t.Fatalf("AlignHitch(t1, 20) failed: %v", err)
	}
	lockTrailer(t, h, "t1")

	registerTrailer(t, h, "t2", 1100, 900)
	loadCargo(t, h, "t2", 1200, 0)
	if err := h.AlignHitch("t2", -20); err != nil {
		t.Fatalf("AlignHitch(t2, -20) failed: %v", err)
	}
	lockTrailer(t, h, "t2")

	stats := h.Stats()
	if stats.Trailers != 2 || stats.Hitched != 2 {
		t.Fatalf("Stats = %+v, want two trailers locked", stats)
	}
}

func TestLockBeyondToleranceRejected(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 2000, 0)

	if err := h.AlignHitch("t1", 200); err != nil {
		t.Fatalf("AlignHitch(t1, 200) failed: %v", err)
	}
	if stats := h.Stats(); stats.Hitched != 0 {
		t.Fatalf("Stats right after AlignHitch = %+v, want the trailer still detached", stats)
	}
	if err := h.LockHitch("t1"); !errors.Is(err, impl.ErrAlignTolerance) {
		t.Fatalf("LockHitch far above the height = %v, want ErrAlignTolerance", err)
	}
	if err := h.AlignHitch("t1", -200); err != nil {
		t.Fatalf("AlignHitch(t1, -200) failed: %v", err)
	}
	if err := h.LockHitch("t1"); !errors.Is(err, impl.ErrAlignTolerance) {
		t.Fatalf("LockHitch far below the height = %v, want ErrAlignTolerance", err)
	}
	if stats := h.Stats(); stats.Hitched != 0 {
		t.Fatalf("Stats after rejected locks = %+v, want no hitched trailer", stats)
	}
}

func TestLockWithoutAlignmentRejected(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 2000, 0)

	if err := h.LockHitch("t1"); !errors.Is(err, impl.ErrAlignTolerance) {
		t.Fatalf("LockHitch without an alignment record error = %v, want ErrAlignTolerance", err)
	}
	if err := h.AlignHitch("t1", 10); err != nil {
		t.Fatalf("AlignHitch(t1, 10) failed: %v", err)
	}
	if stats := h.Stats(); stats.Hitched != 0 || stats.Parked != 0 {
		t.Fatalf("Stats after AlignHitch alone = %+v, want the hitch and park flags untouched", stats)
	}
}

func TestSlopeUncoupleRequiresParkBrake(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 2000, 0)
	if err := h.AlignHitch("t1", 0); err != nil {
		t.Fatalf("AlignHitch(t1, 0) failed: %v", err)
	}
	lockTrailer(t, h, "t1")

	if err := h.Uncouple("t1", 5); !errors.Is(err, impl.ErrParkUnset) {
		t.Fatalf("Uncouple on a slope without the park brake error = %v, want ErrParkUnset", err)
	}
	if stats := h.Stats(); stats.Hitched != 1 || stats.Parked != 0 {
		t.Fatalf("Stats after a rejected slope uncouple = %+v, want the trailer still hitched", stats)
	}

	if err := h.SetParkBrake("t1", true); err != nil {
		t.Fatalf("SetParkBrake(t1, true) failed: %v", err)
	}
	if err := h.SetParkBrake("t1", true); err != nil {
		t.Fatalf("repeating SetParkBrake(t1, true) failed: %v", err)
	}
	if stats := h.Stats(); stats.Parked != 1 {
		t.Fatalf("Stats after setting the park brake twice = %+v, want one parked trailer", stats)
	}
	if err := h.Uncouple("t1", 5); err != nil {
		t.Fatalf("Uncouple on a slope with the park brake set failed: %v", err)
	}
	stats := h.Stats()
	if stats.Hitched != 0 || stats.Parked != 1 {
		t.Fatalf("Stats after the slope uncouple = %+v, want the park brake kept on the detached trailer", stats)
	}
	if err := h.SetParkBrake("t1", false); err != nil {
		t.Fatalf("SetParkBrake(t1, false) failed: %v", err)
	}
	if stats := h.Stats(); stats.Parked != 0 {
		t.Fatalf("Stats after releasing the park brake = %+v, want no parked trailer", stats)
	}
}

func TestFlatUncoupleAndBusyGuards(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 2000, 0)

	if err := h.Uncouple("t1", 0); !errors.Is(err, impl.ErrHitchBusy) {
		t.Fatalf("Uncouple on a detached trailer error = %v, want ErrHitchBusy", err)
	}
	if err := h.AlignHitch("t1", 0); err != nil {
		t.Fatalf("AlignHitch(t1, 0) failed: %v", err)
	}
	lockTrailer(t, h, "t1")
	if err := h.LockHitch("t1"); !errors.Is(err, impl.ErrHitchBusy) {
		t.Fatalf("LockHitch on an already locked trailer error = %v, want ErrHitchBusy", err)
	}
	if err := h.Uncouple("t1", 0); err != nil {
		t.Fatalf("Uncouple on flat ground without a park brake failed: %v", err)
	}
	if err := h.Uncouple("t1", 0); !errors.Is(err, impl.ErrHitchBusy) {
		t.Fatalf("second Uncouple error = %v, want ErrHitchBusy", err)
	}
	if stats := h.Stats(); stats.Hitched != 0 || stats.Parked != 0 {
		t.Fatalf("Stats after a flat uncouple = %+v, want a detached, unparked trailer", stats)
	}
}

func TestRehitchNeedsAlignmentAndKeepsCargo(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 1000, 0)
	if err := h.AlignHitch("t1", 0); err != nil {
		t.Fatalf("AlignHitch(t1, 0) failed: %v", err)
	}
	lockTrailer(t, h, "t1")

	stats := h.Stats()
	if stats.LastHitchFront != 450 || stats.LastHitchRear != 550 || stats.LastHitchTotal != 1000 {
		t.Fatalf("recorded lock axle loads = %+v, want 450/550 with total 1000", stats)
	}
	if err := h.Uncouple("t1", 0); err != nil {
		t.Fatalf("Uncouple(t1, 0) failed: %v", err)
	}
	front, rear, err := h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) after uncoupling failed: %v", err)
	}
	if front != 450 || rear != 550 {
		t.Fatalf("axle loads after uncoupling = %d/%d, want the unchanged 450/550", front, rear)
	}
	if err := h.LockHitch("t1"); !errors.Is(err, impl.ErrAlignTolerance) {
		t.Fatalf("re-hitch without a fresh alignment error = %v, want ErrAlignTolerance", err)
	}

	loadCargo(t, h, "t1", 1500, 0)
	front, rear, err = h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) after the new cargo failed: %v", err)
	}
	if front != 675 || rear != 825 {
		t.Fatalf("axle loads for the new cargo = %d/%d, want 675/825", front, rear)
	}
	stats = h.Stats()
	if stats.LastHitchFront != 450 || stats.LastHitchRear != 550 || stats.LastHitchTotal != 1000 {
		t.Fatalf("recorded lock axle loads after a cargo change = %+v, want the untouched 450/550 from the previous lock", stats)
	}

	if err := h.AlignHitch("t1", 0); err != nil {
		t.Fatalf("AlignHitch(t1, 0) before the second lock failed: %v", err)
	}
	lockTrailer(t, h, "t1")
	stats = h.Stats()
	if stats.LastHitchFront != 675 || stats.LastHitchRear != 825 || stats.LastHitchTotal != 1500 {
		t.Fatalf("recorded lock axle loads after the second lock = %+v, want 675/825 with total 1500", stats)
	}
}

func TestSnapshotRestoreKeepsState(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	registerTrailer(t, h, "t2", 1100, 900)
	loadCargo(t, h, "t1", 2000, 0)
	loadCargo(t, h, "t2", 800, 0)
	if err := h.AlignHitch("t1", 20); err != nil {
		t.Fatalf("AlignHitch(t1, 20) failed: %v", err)
	}
	lockTrailer(t, h, "t1")
	if err := h.SetParkBrake("t1", true); err != nil {
		t.Fatalf("SetParkBrake(t1, true) failed: %v", err)
	}
	if err := h.AlignHitch("t2", 30); err != nil {
		t.Fatalf("AlignHitch(t2, 30) failed: %v", err)
	}

	data, err := h.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := h.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Restore of malformed data error = %v, want ErrSnapshotInvalid", err)
	}
	front, rear, err := h.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) after a rejected Restore failed: %v", err)
	}
	if front != 900 || rear != 1100 {
		t.Fatalf("axle loads after a rejected Restore = %d/%d, want the untouched 900/1100", front, rear)
	}
	if stats := h.Stats(); stats.Hitched != 1 || stats.Parked != 1 {
		t.Fatalf("Stats after a rejected Restore = %+v, want one hitched and parked trailer", stats)
	}

	other := newHitch(t, 5000, 50)
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore of a good snapshot failed: %v", err)
	}
	restoredFront, restoredRear, err := other.AxleLoads("t1")
	if err != nil {
		t.Fatalf("AxleLoads(t1) on the restored board failed: %v", err)
	}
	if restoredFront != 900 || restoredRear != 1100 {
		t.Fatalf("restored axle loads = %d/%d, want 900/1100", restoredFront, restoredRear)
	}
	restoredStats := other.Stats()
	if restoredStats.Trailers != 2 || restoredStats.Hitched != 1 || restoredStats.Parked != 1 {
		t.Fatalf("restored Stats = %+v, want two trailers with one hitched and parked", restoredStats)
	}
	lockTrailer(t, other, "t2")
	if err := other.Uncouple("t1", 5); err != nil {
		t.Fatalf("Uncouple on the restored board failed: %v", err)
	}
	if err := other.Uncouple("t1", 5); !errors.Is(err, impl.ErrHitchBusy) {
		t.Fatalf("repeated Uncouple on the restored board error = %v, want ErrHitchBusy", err)
	}
	if stats := other.Stats(); stats.Hitched != 1 || stats.Parked != 1 {
		t.Fatalf("Stats after the restored uncouple = %+v, want the second trailer hitched and the park brake kept", stats)
	}
}

func TestConcurrentAxleReadsSeeWholeState(t *testing.T) {
	h := newHitch(t, 5000, 50)
	registerTrailer(t, h, "t1", 1100, 900)
	loadCargo(t, h, "t1", 2000, 0)

	type observation struct {
		front int
		rear  int
	}
	const readers = 6
	const loops = 120
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				front, rear, err := h.AxleLoads("t1")
				if err != nil {
					out <- observation{front: -1, rear: -1}
					continue
				}
				out <- observation{front: front, rear: rear}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	for cycle := 0; cycle < 20; cycle++ {
		if err := h.AlignHitch("t1", 0); err != nil {
			t.Fatalf("AlignHitch in cycle %d failed: %v", cycle, err)
		}
		if err := h.LockHitch("t1"); err != nil {
			t.Fatalf("LockHitch in cycle %d failed: %v", cycle, err)
		}
		if err := h.Uncouple("t1", 0); err != nil {
			t.Fatalf("Uncouple in cycle %d failed: %v", cycle, err)
		}
	}
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if obs.front < 0 {
			t.Fatal("AxleLoads failed while the hitch was cycling")
		}
		if obs.front != 900 || obs.rear != 1100 {
			t.Fatalf("observed axle loads %d/%d, want the whole 900/1100 pair on every read", obs.front, obs.rear)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d axle load reads, want %d", seen, readers*loops)
	}
}
