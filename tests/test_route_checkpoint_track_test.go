package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch57-go-game-dev-14"
)

func newTrack(t *testing.T, totalTicks int64) *impl.RouteCheckpointTrack {
	t.Helper()
	track := impl.NewRouteCheckpointTrack(totalTicks)
	if track == nil {
		t.Fatal("NewRouteCheckpointTrack returned nil")
	}
	return track
}

func mustAdd(t *testing.T, track *impl.RouteCheckpointTrack, name string, holdTicks int64) {
	t.Helper()
	if err := track.AddCheckpoint(name, holdTicks); err != nil {
		t.Fatalf("AddCheckpoint(%q, %d) failed: %v", name, holdTicks, err)
	}
}

func mustOpen(t *testing.T, track *impl.RouteCheckpointTrack, name string, tick int64) {
	t.Helper()
	if err := track.OpenRoute(name, tick); err != nil {
		t.Fatalf("OpenRoute(%q, %d) failed: %v", name, tick, err)
	}
}

func mustArrive(t *testing.T, track *impl.RouteCheckpointTrack, name string, tick int64) {
	t.Helper()
	if err := track.ArriveCheckpoint(name, tick); err != nil {
		t.Fatalf("ArriveCheckpoint(%q, %d) failed: %v", name, tick, err)
	}
}

func mustHold(t *testing.T, track *impl.RouteCheckpointTrack, name string, ticks int64) {
	t.Helper()
	if err := track.HoldAt(name, ticks); err != nil {
		t.Fatalf("HoldAt(%q, %d) failed: %v", name, ticks, err)
	}
}

func mustLeave(t *testing.T, track *impl.RouteCheckpointTrack, name string, tick int64) {
	t.Helper()
	if err := track.LeaveCheckpoint(name, tick); err != nil {
		t.Fatalf("LeaveCheckpoint(%q, %d) failed: %v", name, tick, err)
	}
}

func mustNext(t *testing.T, track *impl.RouteCheckpointTrack) string {
	t.Helper()
	name, ok := track.NextCheckpoint()
	if !ok {
		t.Fatal("NextCheckpoint reported no remaining checkpoint")
	}
	return name
}

func mustLeft(t *testing.T, track *impl.RouteCheckpointTrack, tick int64) int64 {
	t.Helper()
	left, err := track.DeadlineLeft(tick)
	if err != nil {
		t.Fatalf("DeadlineLeft(%d) failed: %v", tick, err)
	}
	return left
}

func passPoint(t *testing.T, track *impl.RouteCheckpointTrack, name string, arriveTick, held, leaveTick int64) {
	t.Helper()
	mustArrive(t, track, name, arriveTick)
	mustHold(t, track, name, held)
	mustLeave(t, track, name, leaveTick)
}

func TestCheckpointsRegisteredBeforeOpenKeepOrder(t *testing.T) {
	track := newTrack(t, 100)
	mustAdd(t, track, "cp-a", 4)
	mustAdd(t, track, "cp-b", 6)
	mustAdd(t, track, "cp-c", 8)
	mustOpen(t, track, "route-alpha", 1000)

	if got := track.PassedCount(); got != 0 {
		t.Fatalf("PassedCount right after open = %d, want 0", got)
	}
	if name := mustNext(t, track); name != "cp-a" {
		t.Fatalf("first checkpoint = %q, want cp-a", name)
	}
	if left := mustLeft(t, track, 1010); left != 90 {
		t.Fatalf("DeadlineLeft at tick 1010 = %d, want 90", left)
	}
	stats := track.Stats()
	if stats.Route != "route-alpha" || stats.OpenTick != 1000 || stats.DeadlineTick != 1100 {
		t.Fatalf("Stats route timing = %+v, want route-alpha from 1000 to 1100", stats)
	}
	if !stats.Opened || stats.Failed || stats.Completed {
		t.Fatalf("Stats flags right after open = %+v, want opened and neither failed nor completed", stats)
	}
	if stats.Checkpoints != 3 || stats.Passed != 0 || stats.Remaining != 3 || stats.LastPassed != "" {
		t.Fatalf("Stats progress right after open = %+v, want three remaining checkpoints", stats)
	}
}

func TestPassingCheckpointsInOrderAdvancesSequence(t *testing.T) {
	track := newTrack(t, 500)
	mustAdd(t, track, "cp-a", 4)
	mustAdd(t, track, "cp-b", 6)
	mustAdd(t, track, "cp-c", 8)
	mustOpen(t, track, "route-order", 100)

	passPoint(t, track, "cp-a", 103, 7, 110)
	if got := track.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after the first pass = %d, want 1", got)
	}
	if name := mustNext(t, track); name != "cp-b" {
		t.Fatalf("next checkpoint after cp-a = %q, want cp-b", name)
	}

	passPoint(t, track, "cp-b", 112, 9, 120)
	if got := track.PassedCount(); got != 2 {
		t.Fatalf("PassedCount after the second pass = %d, want 2", got)
	}
	if name := mustNext(t, track); name != "cp-c" {
		t.Fatalf("next checkpoint after cp-b = %q, want cp-c", name)
	}

	passPoint(t, track, "cp-c", 130, 11, 140)
	if got := track.PassedCount(); got != 3 {
		t.Fatalf("PassedCount after the third pass = %d, want 3", got)
	}
	if _, ok := track.NextCheckpoint(); ok {
		t.Fatal("NextCheckpoint still reports a checkpoint after the final pass")
	}
	stats := track.Stats()
	if stats.Passed != 3 || stats.Remaining != 0 || !stats.Completed {
		t.Fatalf("Stats after the final pass = %+v, want three passed and completed", stats)
	}
	if stats.LastPassed != "cp-c" || stats.LastPassedTick != 140 {
		t.Fatalf("last receipt = %q at %d, want cp-c at 140", stats.LastPassed, stats.LastPassedTick)
	}
	if stats.HoldRecorded != 27 || stats.HoldRequired != 18 {
		t.Fatalf("hold counters = recorded %d required %d, want 27 and 18", stats.HoldRecorded, stats.HoldRequired)
	}
}

func TestUnknownCheckpointLeavesSequenceUnchanged(t *testing.T) {
	track := newTrack(t, 200)
	mustAdd(t, track, "cp-a", 5)
	mustOpen(t, track, "route-unknown", 50)

	if err := track.ArriveCheckpoint("cp-ghost", 55); !errors.Is(err, impl.ErrCheckpointUnknown) {
		t.Fatalf("arriving at an unknown checkpoint error = %v, want ErrCheckpointUnknown", err)
	}
	if err := track.HoldAt("cp-ghost", 3); !errors.Is(err, impl.ErrCheckpointUnknown) {
		t.Fatalf("holding at an unknown checkpoint error = %v, want ErrCheckpointUnknown", err)
	}
	if err := track.LeaveCheckpoint("cp-ghost", 56); !errors.Is(err, impl.ErrCheckpointUnknown) {
		t.Fatalf("leaving an unknown checkpoint error = %v, want ErrCheckpointUnknown", err)
	}

	if got := track.PassedCount(); got != 0 {
		t.Fatalf("PassedCount after unknown reports = %d, want 0", got)
	}
	if name := mustNext(t, track); name != "cp-a" {
		t.Fatalf("next checkpoint after unknown reports = %q, want cp-a", name)
	}
	if left := mustLeft(t, track, 60); left != 190 {
		t.Fatalf("DeadlineLeft after unknown reports = %d, want 190", left)
	}
	if stats := track.Stats(); stats.Passed != 0 || stats.Arrivals != 0 || stats.HoldRecorded != 0 {
		t.Fatalf("Stats after unknown reports = %+v, want no arrival and no hold", stats)
	}

	passPoint(t, track, "cp-a", 61, 8, 70)
	if got := track.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after a later pass = %d, want 1", got)
	}
}

func TestSkippingAheadReturnsOutOfOrder(t *testing.T) {
	track := newTrack(t, 300)
	mustAdd(t, track, "cp-a", 5)
	mustAdd(t, track, "cp-b", 5)
	mustAdd(t, track, "cp-c", 5)
	mustOpen(t, track, "route-skip", 10)

	if err := track.ArriveCheckpoint("cp-c", 20); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("arriving at the third checkpoint first error = %v, want ErrOutOfOrder", err)
	}
	if got := track.PassedCount(); got != 0 {
		t.Fatalf("PassedCount after skipping ahead = %d, want 0", got)
	}
	if name := mustNext(t, track); name != "cp-a" {
		t.Fatalf("next checkpoint after skipping ahead = %q, want cp-a", name)
	}
	if stats := track.Stats(); stats.Remaining != 3 || stats.Passed != 0 {
		t.Fatalf("Stats after skipping ahead = %+v, want three remaining and none passed", stats)
	}

	if err := track.ArriveCheckpoint("cp-b", 21); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("arriving at the second checkpoint first error = %v, want ErrOutOfOrder", err)
	}
	if name := mustNext(t, track); name != "cp-a" {
		t.Fatalf("next checkpoint after a second skip = %q, want cp-a", name)
	}

	passPoint(t, track, "cp-a", 25, 8, 30)
	if got := track.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after passing the first checkpoint = %d, want 1", got)
	}
	if name := mustNext(t, track); name != "cp-b" {
		t.Fatalf("next checkpoint after cp-a = %q, want cp-b", name)
	}
	if stats := track.Stats(); stats.Remaining != 2 || stats.Passed != 1 {
		t.Fatalf("Stats after passing cp-a = %+v, want two remaining and one passed", stats)
	}
}

func TestRepeatedReportsOnPassedCheckpointStayIdempotent(t *testing.T) {
	track := newTrack(t, 400)
	mustAdd(t, track, "cp-a", 5)
	mustAdd(t, track, "cp-b", 5)
	mustOpen(t, track, "route-dup", 100)

	passPoint(t, track, "cp-a", 105, 8, 110)
	before := track.Stats()
	if before.Passed != 1 || before.LastPassedTick != 110 {
		t.Fatalf("Stats after the first pass = %+v, want cp-a passed at 110", before)
	}

	if err := track.ArriveCheckpoint("cp-a", 150); !errors.Is(err, impl.ErrAlreadyPassed) {
		t.Fatalf("repeating the arrival on a passed checkpoint error = %v, want ErrAlreadyPassed", err)
	}
	if err := track.HoldAt("cp-a", 9); !errors.Is(err, impl.ErrAlreadyPassed) {
		t.Fatalf("holding again on a passed checkpoint error = %v, want ErrAlreadyPassed", err)
	}
	if err := track.LeaveCheckpoint("cp-a", 160); !errors.Is(err, impl.ErrAlreadyPassed) {
		t.Fatalf("leaving a passed checkpoint again error = %v, want ErrAlreadyPassed", err)
	}

	after := track.Stats()
	if after != before {
		t.Fatalf("Stats after repeated reports = %+v, want no change from %+v", after, before)
	}
	if got := track.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after repeated reports = %d, want 1", got)
	}
	if name := mustNext(t, track); name != "cp-b" {
		t.Fatalf("next checkpoint after repeated reports = %q, want cp-b", name)
	}

	passPoint(t, track, "cp-b", 170, 7, 180)
	if got := track.PassedCount(); got != 2 {
		t.Fatalf("PassedCount after passing the second checkpoint = %d, want 2", got)
	}
}

func TestReverseReportOnlyRecordsWithoutAdvancing(t *testing.T) {
	track := newTrack(t, 300)
	mustAdd(t, track, "cp-a", 4)
	mustAdd(t, track, "cp-b", 4)
	mustAdd(t, track, "cp-c", 4)
	mustOpen(t, track, "route-reverse", 500)

	passPoint(t, track, "cp-a", 505, 6, 510)
	before := track.Stats()
	if before.Passed != 1 || before.LastPassed != "cp-a" || before.LastPassedTick != 510 {
		t.Fatalf("Stats after cp-a = %+v, want cp-a passed at 510", before)
	}

	if err := track.ArriveCheckpoint("cp-c", 520); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("reverse arrival at the third checkpoint error = %v, want ErrOutOfOrder", err)
	}
	stats := track.Stats()
	if stats.Passed != 1 || stats.Remaining != 2 {
		t.Fatalf("Stats after the reverse report = %+v, want one passed and two remaining", stats)
	}
	if stats.LastPassed != "cp-a" || stats.LastPassedTick != 510 {
		t.Fatalf("last receipt after the reverse report = %q at %d, want cp-a at 510", stats.LastPassed, stats.LastPassedTick)
	}
	if stats.Arrivals != before.Arrivals+1 {
		t.Fatalf("arrival records after the reverse report = %d, want %d", stats.Arrivals, before.Arrivals+1)
	}
	if name := mustNext(t, track); name != "cp-b" {
		t.Fatalf("next checkpoint after the reverse report = %q, want cp-b", name)
	}

	passPoint(t, track, "cp-b", 525, 6, 530)
	if got := track.PassedCount(); got != 2 {
		t.Fatalf("PassedCount after cp-b = %d, want 2", got)
	}
	stats = track.Stats()
	if stats.LastPassed != "cp-b" || stats.LastPassedTick != 530 || stats.Remaining != 1 {
		t.Fatalf("Stats after cp-b = %+v, want cp-b passed at 530 and one remaining", stats)
	}
}

func TestHoldShortKeepsCheckpointUnpassed(t *testing.T) {
	track := newTrack(t, 300)
	mustAdd(t, track, "cp-a", 8)
	mustOpen(t, track, "route-hold", 100)

	mustArrive(t, track, "cp-a", 102)
	mustHold(t, track, "cp-a", 5)
	if err := track.LeaveCheckpoint("cp-a", 105); !errors.Is(err, impl.ErrHoldShort) {
		t.Fatalf("leaving after five held ticks error = %v, want ErrHoldShort", err)
	}
	if got := track.PassedCount(); got != 0 {
		t.Fatalf("PassedCount after a short hold = %d, want 0", got)
	}
	if name := mustNext(t, track); name != "cp-a" {
		t.Fatalf("next checkpoint after a short hold = %q, want cp-a", name)
	}
	if stats := track.Stats(); stats.Passed != 0 || stats.HoldRecorded != 5 {
		t.Fatalf("Stats after a short hold = %+v, want no pass and five held ticks", stats)
	}

	mustHold(t, track, "cp-a", 2)
	if err := track.LeaveCheckpoint("cp-a", 108); !errors.Is(err, impl.ErrHoldShort) {
		t.Fatalf("leaving after seven held ticks error = %v, want ErrHoldShort", err)
	}
	if stats := track.Stats(); stats.Passed != 0 || stats.HoldRecorded != 7 {
		t.Fatalf("Stats after seven held ticks = %+v, want no pass and seven held ticks", stats)
	}

	mustHold(t, track, "cp-a", 2)
	if err := track.LeaveCheckpoint("cp-a", 112); err != nil {
		t.Fatalf("leaving after nine held ticks failed: %v", err)
	}
	if got := track.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after a sufficient hold = %d, want 1", got)
	}
	stats := track.Stats()
	if stats.HoldRecorded != 9 || stats.HoldRequired != 8 {
		t.Fatalf("hold counters after the pass = recorded %d required %d, want 9 and 8", stats.HoldRecorded, stats.HoldRequired)
	}
	if stats.LastPassedTick != 112 {
		t.Fatalf("pass tick after a sufficient hold = %d, want 112", stats.LastPassedTick)
	}
}

func TestLeaveWithoutArrivalReturnsOutOfOrder(t *testing.T) {
	track := newTrack(t, 200)
	mustAdd(t, track, "cp-a", 5)
	mustOpen(t, track, "route-leave", 20)

	if err := track.LeaveCheckpoint("cp-a", 30); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("leaving before arriving error = %v, want ErrOutOfOrder", err)
	}
	if err := track.HoldAt("cp-a", 3); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("holding before arriving error = %v, want ErrOutOfOrder", err)
	}
	if got := track.PassedCount(); got != 0 {
		t.Fatalf("PassedCount after leaving without arriving = %d, want 0", got)
	}
	if name := mustNext(t, track); name != "cp-a" {
		t.Fatalf("next checkpoint after leaving without arriving = %q, want cp-a", name)
	}
	stats := track.Stats()
	if stats.Passed != 0 || stats.HoldRecorded != 0 || stats.LastPassed != "" {
		t.Fatalf("Stats after leaving without arriving = %+v, want no receipt and no hold", stats)
	}

	mustArrive(t, track, "cp-a", 31)
	mustHold(t, track, "cp-a", 7)
	mustLeave(t, track, "cp-a", 40)
	if got := track.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after a proper stay = %d, want 1", got)
	}
}

func TestArrivalPastDeadlineFailsRoute(t *testing.T) {
	track := newTrack(t, 100)
	mustAdd(t, track, "cp-a", 5)
	mustAdd(t, track, "cp-b", 5)
	mustOpen(t, track, "route-deadline", 1000)

	passPoint(t, track, "cp-a", 1005, 7, 1012)
	if err := track.ArriveCheckpoint("cp-b", 1104); !errors.Is(err, impl.ErrDeadline) {
		t.Fatalf("arrival after the deadline error = %v, want ErrDeadline", err)
	}
	if got := track.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after a late arrival = %d, want 1", got)
	}
	if name := mustNext(t, track); name != "cp-b" {
		t.Fatalf("next checkpoint after a late arrival = %q, want cp-b", name)
	}
	if stats := track.Stats(); !stats.Failed || stats.Passed != 1 {
		t.Fatalf("Stats after a late arrival = %+v, want a failed route with one pass", stats)
	}
	if left := mustLeft(t, track, 1104); left != 0 {
		t.Fatalf("DeadlineLeft after the deadline = %d, want 0", left)
	}

	if err := track.ArriveCheckpoint("cp-b", 1110); !errors.Is(err, impl.ErrDeadline) {
		t.Fatalf("arrival well after the deadline error = %v, want ErrDeadline", err)
	}
	if stats := track.Stats(); stats.Passed != 1 || !stats.Failed {
		t.Fatalf("Stats after a repeated late arrival = %+v, want the failed route unchanged", stats)
	}
}

func TestDeadlineLeftCountsFromOpenNotFromDetour(t *testing.T) {
	track := newTrack(t, 80)
	mustAdd(t, track, "cp-a", 5)
	if _, err := track.DeadlineLeft(299); !errors.Is(err, impl.ErrCheckpointUnknown) {
		t.Fatalf("DeadlineLeft before the route opened error = %v, want ErrCheckpointUnknown", err)
	}

	mustOpen(t, track, "route-clock", 300)
	if left := mustLeft(t, track, 300); left != 80 {
		t.Fatalf("DeadlineLeft on the opening tick = %d, want 80", left)
	}
	if left := mustLeft(t, track, 310); left != 70 {
		t.Fatalf("DeadlineLeft ten ticks after opening = %d, want 70", left)
	}

	passPoint(t, track, "cp-a", 315, 8, 325)
	if left := mustLeft(t, track, 325); left != 55 {
		t.Fatalf("DeadlineLeft after a pass = %d, want 55 without a reset", left)
	}
	stats := track.Stats()
	if stats.OpenTick != 300 || stats.DeadlineTick != 380 {
		t.Fatalf("Stats route timing = %+v, want opening 300 and deadline 380", stats)
	}
	if left := mustLeft(t, track, 378); left != 2 {
		t.Fatalf("DeadlineLeft near the deadline = %d, want 2", left)
	}
	if left := mustLeft(t, track, 385); left != 0 {
		t.Fatalf("DeadlineLeft past the deadline = %d, want 0", left)
	}
}

func TestSnapshotRestoreResumesIdentically(t *testing.T) {
	track := newTrack(t, 600)
	mustAdd(t, track, "cp-a", 5)
	mustAdd(t, track, "cp-b", 6)
	mustAdd(t, track, "cp-c", 7)
	mustOpen(t, track, "route-snap", 200)

	passPoint(t, track, "cp-a", 205, 9, 212)
	mustArrive(t, track, "cp-b", 220)
	mustHold(t, track, "cp-b", 4)
	mid := track.Stats()
	midLeft := mustLeft(t, track, 225)

	data, err := track.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}

	restored := newTrack(t, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after restore = %d, want 1", got)
	}
	if name := mustNext(t, restored); name != "cp-b" {
		t.Fatalf("next checkpoint after restore = %q, want cp-b", name)
	}
	if got := mustLeft(t, restored, 225); got != midLeft {
		t.Fatalf("DeadlineLeft after restore = %d, want %d", got, midLeft)
	}
	if got := restored.Stats(); got != mid {
		t.Fatalf("Stats after restore = %+v, want %+v", got, mid)
	}

	mustHold(t, track, "cp-b", 5)
	mustLeave(t, track, "cp-b", 230)
	passPoint(t, track, "cp-c", 240, 10, 250)

	mustHold(t, restored, "cp-b", 5)
	mustLeave(t, restored, "cp-b", 230)
	passPoint(t, restored, "cp-c", 240, 10, 250)

	if got, want := restored.Stats(), track.Stats(); got != want {
		t.Fatalf("Stats after resuming = %+v, want the uninterrupted result %+v", got, want)
	}
	if got := restored.PassedCount(); got != 3 {
		t.Fatalf("PassedCount after resuming = %d, want 3", got)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	track := newTrack(t, 300)
	mustAdd(t, track, "cp-a", 5)
	mustAdd(t, track, "cp-b", 5)
	mustOpen(t, track, "route-corrupt", 50)

	passPoint(t, track, "cp-a", 55, 8, 62)
	before := track.Stats()
	beforeLeft := mustLeft(t, track, 70)

	if err := track.Restore([]byte("{broken snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of broken bytes error = %v, want ErrInvalidSnapshot", err)
	}
	if err := track.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of nil bytes error = %v, want ErrInvalidSnapshot", err)
	}

	if got := track.Stats(); got != before {
		t.Fatalf("Stats after rejected restores = %+v, want %+v", got, before)
	}
	if got := track.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after rejected restores = %d, want 1", got)
	}
	if name := mustNext(t, track); name != "cp-b" {
		t.Fatalf("next checkpoint after rejected restores = %q, want cp-b", name)
	}
	if got := mustLeft(t, track, 70); got != beforeLeft {
		t.Fatalf("DeadlineLeft after rejected restores = %d, want %d", got, beforeLeft)
	}

	passPoint(t, track, "cp-b", 75, 7, 86)
	if got := track.PassedCount(); got != 2 {
		t.Fatalf("PassedCount after continuing past rejected restores = %d, want 2", got)
	}
}

func TestConcurrentReportsPassOnlyOneCheckpoint(t *testing.T) {
	track := newTrack(t, 500)
	mustAdd(t, track, "cp-a", 3)
	mustAdd(t, track, "cp-b", 3)
	mustOpen(t, track, "route-concurrent", 10)

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	var successes atomic.Int32

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := track.ArriveCheckpoint("cp-a", 12); err != nil {
				return
			}
			if err := track.HoldAt("cp-a", 2); err != nil {
				return
			}
			if err := track.HoldAt("cp-a", 2); err != nil {
				return
			}
			if err := track.LeaveCheckpoint("cp-a", 12); err == nil {
				successes.Add(1)
			}
		}()
	}

	close(start)
	wg.Wait()

	if got := successes.Load(); got != 1 {
		t.Fatalf("successful departures from concurrent reports = %d, want exactly 1", got)
	}
	if got := track.PassedCount(); got != 1 {
		t.Fatalf("PassedCount after concurrent reports = %d, want 1", got)
	}
	if name := mustNext(t, track); name != "cp-b" {
		t.Fatalf("next checkpoint after concurrent reports = %q, want cp-b", name)
	}
	stats := track.Stats()
	if stats.Passed != 1 || stats.LastPassed != "cp-a" || stats.LastPassedTick != 12 {
		t.Fatalf("Stats after concurrent reports = %+v, want one receipt for cp-a at 12", stats)
	}
	if stats.HoldRecorded < 3 {
		t.Fatalf("HoldRecorded after concurrent reports = %d, want at least 3", stats.HoldRecorded)
	}
}

func TestCompletedRouteKeepsReceiptsFrozen(t *testing.T) {
	track := newTrack(t, 300)
	mustAdd(t, track, "cp-a", 3)
	mustAdd(t, track, "cp-b", 3)
	mustOpen(t, track, "route-complete", 20)

	passPoint(t, track, "cp-a", 22, 6, 30)
	passPoint(t, track, "cp-b", 32, 6, 40)
	if got := track.PassedCount(); got != 2 {
		t.Fatalf("PassedCount after finishing the route = %d, want 2", got)
	}
	if _, ok := track.NextCheckpoint(); ok {
		t.Fatal("NextCheckpoint still reports a checkpoint on a completed route")
	}
	before := track.Stats()
	if !before.Completed || before.Remaining != 0 || before.Passed != 2 {
		t.Fatalf("Stats after finishing the route = %+v, want a completed route", before)
	}

	if err := track.ArriveCheckpoint("cp-a", 50); !errors.Is(err, impl.ErrAlreadyPassed) {
		t.Fatalf("arrival on a completed route error = %v, want ErrAlreadyPassed", err)
	}
	if err := track.LeaveCheckpoint("cp-b", 50); !errors.Is(err, impl.ErrAlreadyPassed) {
		t.Fatalf("departure on a completed route error = %v, want ErrAlreadyPassed", err)
	}
	if err := track.ArriveCheckpoint("cp-z", 50); !errors.Is(err, impl.ErrCheckpointUnknown) {
		t.Fatalf("unknown checkpoint on a completed route error = %v, want ErrCheckpointUnknown", err)
	}

	if got := track.Stats(); got != before {
		t.Fatalf("Stats after reports on a completed route = %+v, want %+v", got, before)
	}
	if before.LastPassedTick != 40 {
		t.Fatalf("last receipt tick on the completed route = %d, want 40", before.LastPassedTick)
	}
}

func TestStatsSummarizeReceiptsAndHolds(t *testing.T) {
	track := newTrack(t, 500)
	mustAdd(t, track, "cp-a", 4)
	mustAdd(t, track, "cp-b", 6)
	mustAdd(t, track, "cp-c", 8)
	mustOpen(t, track, "route-stats", 100)

	passPoint(t, track, "cp-a", 105, 6, 110)
	passPoint(t, track, "cp-b", 120, 9, 130)

	stats := track.Stats()
	if stats.Route != "route-stats" || stats.OpenTick != 100 || stats.DeadlineTick != 600 {
		t.Fatalf("Stats route timing = %+v, want route-stats from 100 to 600", stats)
	}
	if stats.Checkpoints != 3 || stats.Passed != 2 || stats.Remaining != 1 {
		t.Fatalf("Stats progress = %+v, want two passed and one remaining", stats)
	}
	if stats.Arrivals != 2 {
		t.Fatalf("Stats arrivals = %d, want 2", stats.Arrivals)
	}
	if stats.HoldRequired != 18 || stats.HoldRecorded != 15 {
		t.Fatalf("Stats hold counters = required %d recorded %d, want 18 and 15", stats.HoldRequired, stats.HoldRecorded)
	}
	if stats.LastPassed != "cp-b" || stats.LastPassedTick != 130 {
		t.Fatalf("Stats last receipt = %q at %d, want cp-b at 130", stats.LastPassed, stats.LastPassedTick)
	}
	if stats.Completed || stats.Failed || !stats.Opened {
		t.Fatalf("Stats flags = %+v, want an open unfinished route", stats)
	}
	if name := mustNext(t, track); name != "cp-c" {
		t.Fatalf("next checkpoint after two passes = %q, want cp-c", name)
	}

	passPoint(t, track, "cp-c", 145, 10, 150)
	stats = track.Stats()
	if stats.Passed != 3 || stats.Remaining != 0 || !stats.Completed {
		t.Fatalf("Stats after the final pass = %+v, want a completed route", stats)
	}
	if stats.HoldRecorded != 25 || stats.LastPassed != "cp-c" || stats.LastPassedTick != 150 {
		t.Fatalf("Stats after the final pass = %+v, want 25 held ticks and cp-c passed at 150", stats)
	}
}
