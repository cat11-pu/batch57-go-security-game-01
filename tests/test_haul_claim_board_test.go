package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch57-go-game-dev-15"
)

func newBoard(t *testing.T, leaseTicks int) *impl.HaulClaimBoard {
	t.Helper()
	board := impl.NewHaulClaimBoard(impl.BoardConfig{LeaseTicks: leaseTicks})
	if board == nil {
		t.Fatal("NewHaulClaimBoard returned nil")
	}
	return board
}

func mustPost(t *testing.T, board *impl.HaulClaimBoard, id, from, to string) {
	t.Helper()
	if err := board.PostTask(impl.TaskSpec{ID: id, From: from, To: to}); err != nil {
		t.Fatalf("PostTask(%q) failed: %v", id, err)
	}
}

func mustClaim(t *testing.T, board *impl.HaulClaimBoard, taskID, vehicleID, requestID string, tick int) impl.Lease {
	t.Helper()
	lease, err := board.Claim(taskID, vehicleID, requestID, tick)
	if err != nil {
		t.Fatalf("Claim(%q, %q, %q, %d) failed: %v", taskID, vehicleID, requestID, tick, err)
	}
	return lease
}

func mustStart(t *testing.T, board *impl.HaulClaimBoard, taskID, vehicleID string, tick int) {
	t.Helper()
	if err := board.StartHaul(taskID, vehicleID, tick); err != nil {
		t.Fatalf("StartHaul(%q, %q, %d) failed: %v", taskID, vehicleID, tick, err)
	}
}

func mustDeliver(t *testing.T, board *impl.HaulClaimBoard, taskID, vehicleID string, tick int) {
	t.Helper()
	if err := board.Deliver(taskID, vehicleID, tick); err != nil {
		t.Fatalf("Deliver(%q, %q, %d) failed: %v", taskID, vehicleID, tick, err)
	}
}

func mustAbort(t *testing.T, board *impl.HaulClaimBoard, taskID, vehicleID string, tick int) {
	t.Helper()
	if err := board.Abort(taskID, vehicleID, tick); err != nil {
		t.Fatalf("Abort(%q, %q, %d) failed: %v", taskID, vehicleID, tick, err)
	}
}

func mustVehicleTasks(t *testing.T, board *impl.HaulClaimBoard, vehicleID string) []string {
	t.Helper()
	tasks, err := board.TasksOf(vehicleID)
	if err != nil {
		t.Fatalf("TasksOf(%q) failed: %v", vehicleID, err)
	}
	return tasks
}

func TestPostTaskRegistersUniqueTask(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")

	stats := board.Stats()
	if stats.Tasks != 1 || stats.Registered != 1 || stats.Claimable != 1 {
		t.Fatalf("Stats after posting one task = %+v, want one registered claimable task", stats)
	}
	if _, ok := board.LeaseOf("task-1"); ok {
		t.Fatal("LeaseOf reported a lease before any claim")
	}

	before := board.Stats()
	if err := board.PostTask(impl.TaskSpec{ID: "task-1", From: "dock-c", To: "depot-d"}); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("duplicate PostTask error = %v, want ErrTaskState", err)
	}
	if after := board.Stats(); after != before {
		t.Fatalf("Stats after a duplicate post = %+v, want unchanged %+v", after, before)
	}
}

func TestPostTaskRejectsMissingEndpoints(t *testing.T) {
	board := newBoard(t, 40)

	if err := board.PostTask(impl.TaskSpec{ID: "task-1", From: "", To: "depot-b"}); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("PostTask without an origin error = %v, want ErrTaskState", err)
	}
	if err := board.PostTask(impl.TaskSpec{ID: "task-1", From: "dock-a", To: ""}); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("PostTask without a destination error = %v, want ErrTaskState", err)
	}
	stats := board.Stats()
	if stats.Tasks != 0 || stats.Registered != 0 || stats.Claimable != 0 {
		t.Fatalf("Stats after invalid posts = %+v, want an empty board", stats)
	}

	mustPost(t, board, "task-1", "dock-a", "depot-b")
	if stats := board.Stats(); stats.Tasks != 1 || stats.Registered != 1 || stats.Claimable != 1 {
		t.Fatalf("Stats after a valid post on the same id = %+v, want one claimable task", stats)
	}
}

func TestClaimBindsLeaseAndTaskState(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	lease := mustClaim(t, board, "task-1", "vehicle-1", "request-1", 10)

	if lease.TaskID != "task-1" || lease.VehicleID != "vehicle-1" || lease.RequestID != "request-1" {
		t.Fatalf("claim lease = %+v, want the requested task, vehicle and request", lease)
	}
	if lease.ClaimTick != 10 || lease.ExpireTick != 50 || lease.Started {
		t.Fatalf("claim lease timing = %+v, want a claim at 10 expiring at 50 and not started", lease)
	}
	stored, ok := board.LeaseOf("task-1")
	if !ok || stored != lease {
		t.Fatalf("LeaseOf after the claim = %+v, %v, want %+v", stored, ok, lease)
	}
	if tasks := mustVehicleTasks(t, board, "vehicle-1"); !slices.Equal(tasks, []string{"task-1"}) {
		t.Fatalf("TasksOf(vehicle-1) = %v, want [task-1]", tasks)
	}

	stats := board.Stats()
	if stats.Tasks != 1 || stats.Claimed != 1 || stats.Claimable != 0 || stats.ActiveLeases != 1 || stats.Claims != 1 {
		t.Fatalf("Stats after one claim = %+v, want one claimed task and one active lease", stats)
	}
	if again := board.Stats(); again != stats {
		t.Fatalf("Stats queried twice = %+v then %+v, want the same counters", stats, again)
	}

	if _, err := board.Claim("task-1", "vehicle-2", "request-2", 11); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("claiming an already claimed task error = %v, want ErrAlreadyClaimed", err)
	}
	if after := board.Stats(); after != stats {
		t.Fatalf("Stats after a rejected second claim = %+v, want unchanged %+v", after, stats)
	}
	if stored, ok := board.LeaseOf("task-1"); !ok || stored.VehicleID != "vehicle-1" {
		t.Fatalf("LeaseOf after a rejected second claim = %+v, %v, want the first vehicle", stored, ok)
	}
}

func TestStartHaulRequiresClaimedTask(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")

	if err := board.StartHaul("task-1", "vehicle-1", 5); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("starting an unclaimed task error = %v, want ErrTaskState", err)
	}
	if stats := board.Stats(); stats.Hauling != 0 || stats.Starts != 0 || stats.Claimable != 1 {
		t.Fatalf("Stats after starting an unclaimed task = %+v, want the task still claimable and no start", stats)
	}

	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 6)
	mustStart(t, board, "task-1", "vehicle-1", 7)

	stored, ok := board.LeaseOf("task-1")
	if !ok || !stored.Started {
		t.Fatalf("LeaseOf after the start = %+v, %v, want a started lease", stored, ok)
	}
	stats := board.Stats()
	if stats.Hauling != 1 || stats.Claimed != 0 || stats.Starts != 1 {
		t.Fatalf("Stats after the start = %+v, want one hauling task and one start", stats)
	}
	if err := board.StartHaul("task-1", "vehicle-1", 8); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("starting an already started task error = %v, want ErrTaskState", err)
	}
	if after := board.Stats(); after != stats {
		t.Fatalf("Stats after a repeated start = %+v, want unchanged %+v", after, stats)
	}
}

func TestVehicleCannotHoldTwoLeases(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	mustPost(t, board, "task-2", "dock-a", "depot-c")

	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 10)
	if _, err := board.Claim("task-2", "vehicle-1", "request-2", 11); !errors.Is(err, impl.ErrVehicleBusy) {
		t.Fatalf("claiming a second task with the same vehicle error = %v, want ErrVehicleBusy", err)
	}
	if _, ok := board.LeaseOf("task-2"); ok {
		t.Fatal("LeaseOf(task-2) reported a lease although the vehicle was busy")
	}
	stats := board.Stats()
	if stats.Claimed != 1 || stats.Claimable != 1 || stats.ActiveLeases != 1 {
		t.Fatalf("Stats after a busy vehicle claim = %+v, want one claimed and one claimable task", stats)
	}

	mustClaim(t, board, "task-2", "vehicle-2", "request-3", 12)

	if _, err := board.Claim("task-1", "vehicle-1", "request-4", 13); errors.Is(err, impl.ErrVehicleBusy) {
		t.Fatal("repeating the claim on the same task reported ErrVehicleBusy, want no second occupancy")
	}
	stored, ok := board.LeaseOf("task-1")
	if !ok || stored.RequestID != "request-1" || stored.VehicleID != "vehicle-1" {
		t.Fatalf("LeaseOf(task-1) after a repeated claim = %+v, %v, want the first lease", stored, ok)
	}
	stats = board.Stats()
	if stats.ActiveLeases != 2 || stats.Claims != 2 {
		t.Fatalf("Stats after the repeated claim = %+v, want two active leases and two claims", stats)
	}
}

func TestRequestIDRulesAcrossTasks(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	mustPost(t, board, "task-2", "dock-a", "depot-c")

	if _, err := board.Claim("task-1", "vehicle-1", "", 10); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("claim with an empty request id error = %v, want ErrTaskState", err)
	}
	if _, err := board.Claim("task-1", "", "request-1", 10); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("claim with an empty vehicle id error = %v, want ErrTaskState", err)
	}
	if _, ok := board.LeaseOf("task-1"); ok {
		t.Fatal("LeaseOf(task-1) reported a lease after invalid claims")
	}

	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 10)
	if _, err := board.Claim("task-2", "vehicle-2", "request-1", 11); !errors.Is(err, impl.ErrDuplicateClaim) {
		t.Fatalf("reusing a request id on another task error = %v, want ErrDuplicateClaim", err)
	}
	if _, ok := board.LeaseOf("task-2"); ok {
		t.Fatal("LeaseOf(task-2) reported a lease after a duplicate request id")
	}
	stats := board.Stats()
	if stats.DuplicateClaims != 1 || stats.Claims != 1 || stats.Claimed != 1 || stats.Claimable != 1 {
		t.Fatalf("Stats after a cross-task duplicate request = %+v, want one duplicate and one accepted claim", stats)
	}

	mustClaim(t, board, "task-2", "vehicle-2", "request-2", 12)
	if stats := board.Stats(); stats.Claimed != 2 || stats.ActiveLeases != 2 || stats.Claims != 2 {
		t.Fatalf("Stats after a fresh claim = %+v, want two claimed tasks", stats)
	}
}

func TestStartAfterExpiryReturnsLeaseExpired(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 10)

	if err := board.StartHaul("task-1", "vehicle-1", 51); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("starting one tick after the lease expiry error = %v, want ErrLeaseExpired", err)
	}
	if stats := board.Stats(); stats.Hauling != 0 || stats.Starts != 0 {
		t.Fatalf("Stats after a late start = %+v, want no hauling task and no start", stats)
	}

	released := board.ExpireLeases(51)
	if !slices.Equal(released, []string{"task-1"}) {
		t.Fatalf("ExpireLeases(51) = %v, want [task-1]", released)
	}
	mustClaim(t, board, "task-1", "vehicle-2", "request-2", 52)
}

func TestExpireLeasesReleasesSortedAndIdempotent(t *testing.T) {
	board := newBoard(t, 30)
	mustPost(t, board, "task-c", "dock-a", "depot-1")
	mustPost(t, board, "task-a", "dock-b", "depot-2")
	mustPost(t, board, "task-b", "dock-c", "depot-3")

	mustClaim(t, board, "task-c", "vehicle-c", "request-c", 100)
	mustClaim(t, board, "task-a", "vehicle-a", "request-a", 101)
	mustClaim(t, board, "task-b", "vehicle-b", "request-b", 102)

	if released := board.ExpireLeases(125); len(released) != 0 {
		t.Fatalf("ExpireLeases before any lease expiry = %v, want none", released)
	}
	if stats := board.Stats(); stats.Claimed != 3 || stats.Expired != 0 {
		t.Fatalf("Stats before any lease expiry = %+v, want three claimed tasks", stats)
	}

	released := board.ExpireLeases(140)
	if !slices.Equal(released, []string{"task-a", "task-b", "task-c"}) {
		t.Fatalf("ExpireLeases(140) = %v, want task-a, task-b, task-c in order", released)
	}
	stats := board.Stats()
	if stats.Claimed != 0 || stats.Claimable != 3 || stats.ActiveLeases != 0 || stats.Expired != 3 {
		t.Fatalf("Stats after releasing all leases = %+v, want three claimable tasks and three releases", stats)
	}
	for _, vehicle := range []string{"vehicle-a", "vehicle-b", "vehicle-c"} {
		if tasks := mustVehicleTasks(t, board, vehicle); len(tasks) != 0 {
			t.Fatalf("TasksOf(%s) after expiry = %v, want none", vehicle, tasks)
		}
	}
	if again := board.ExpireLeases(140); len(again) != 0 {
		t.Fatalf("repeated ExpireLeases(140) = %v, want none", again)
	}
	if after := board.Stats(); after != stats {
		t.Fatalf("Stats after a repeated expiry sweep = %+v, want unchanged %+v", after, stats)
	}

	mustClaim(t, board, "task-a", "vehicle-a", "request-a2", 150)
}

func TestConcurrentClaimsCreateSingleLease(t *testing.T) {
	board := newBoard(t, 50)
	mustPost(t, board, "task-1", "dock-a", "depot-b")

	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	var accepted atomic.Int32

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			_, err := board.Claim("task-1", fmt.Sprintf("vehicle-%02d", index), fmt.Sprintf("request-%02d", index), 10)
			if err == nil {
				accepted.Add(1)
			}
		}(i)
	}

	close(start)
	wg.Wait()

	if got := accepted.Load(); got != 1 {
		t.Fatalf("accepted concurrent claims = %d, want exactly 1", got)
	}
	stored, ok := board.LeaseOf("task-1")
	if !ok || stored.TaskID != "task-1" {
		t.Fatalf("LeaseOf after concurrent claims = %+v, %v, want one lease for task-1", stored, ok)
	}
	stats := board.Stats()
	if stats.ActiveLeases != 1 || stats.Claims != 1 || stats.Claimed != 1 {
		t.Fatalf("Stats after concurrent claims = %+v, want one active lease and one accepted claim", stats)
	}
}

func TestStartedLeaseDoesNotExpire(t *testing.T) {
	board := newBoard(t, 20)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 100)
	mustStart(t, board, "task-1", "vehicle-1", 110)

	if released := board.ExpireLeases(500); len(released) != 0 {
		t.Fatalf("ExpireLeases after a started haul = %v, want none", released)
	}
	if released := board.ExpireLeases(900); len(released) != 0 {
		t.Fatalf("a later ExpireLeases after a started haul = %v, want none", released)
	}
	stored, ok := board.LeaseOf("task-1")
	if !ok || !stored.Started {
		t.Fatalf("LeaseOf after expiry sweeps = %+v, %v, want the started lease", stored, ok)
	}
	stats := board.Stats()
	if stats.Hauling != 1 || stats.Claimed != 0 || stats.ActiveLeases != 1 || stats.Expired != 0 {
		t.Fatalf("Stats after expiry sweeps on a started haul = %+v, want one hauling task", stats)
	}
	if err := board.StartHaul("task-1", "vehicle-1", 130); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("starting an already started haul error = %v, want ErrTaskState", err)
	}
}

func TestDeliverRequiresStartedHaul(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 10)

	if err := board.Deliver("task-1", "vehicle-1", 20); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("delivering a claimed but not started task error = %v, want ErrTaskState", err)
	}
	stats := board.Stats()
	if stats.Delivered != 0 || stats.Claimed != 1 || stats.ActiveLeases != 1 {
		t.Fatalf("Stats after a premature delivery = %+v, want the claim unchanged", stats)
	}

	mustStart(t, board, "task-1", "vehicle-1", 25)
	mustDeliver(t, board, "task-1", "vehicle-1", 30)
	if stats := board.Stats(); stats.Delivered != 1 || stats.Hauling != 0 {
		t.Fatalf("Stats after a proper delivery = %+v, want one delivered task", stats)
	}
}

func TestDeliverEndsTask(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 10)
	mustStart(t, board, "task-1", "vehicle-1", 12)
	mustDeliver(t, board, "task-1", "vehicle-1", 14)

	if _, ok := board.LeaseOf("task-1"); ok {
		t.Fatal("LeaseOf after delivery reported an active lease")
	}
	if tasks := mustVehicleTasks(t, board, "vehicle-1"); len(tasks) != 0 {
		t.Fatalf("TasksOf(vehicle-1) after delivery = %v, want none", tasks)
	}
	stats := board.Stats()
	if stats.Delivered != 1 || stats.ActiveLeases != 0 || stats.Deliveries != 1 {
		t.Fatalf("Stats after delivery = %+v, want one delivered task and one delivery", stats)
	}

	if _, err := board.Claim("task-1", "vehicle-2", "request-2", 20); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("claiming a delivered task error = %v, want ErrTaskState", err)
	}
	if err := board.StartHaul("task-1", "vehicle-1", 21); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("starting a delivered task error = %v, want ErrTaskState", err)
	}
	if err := board.Deliver("task-1", "vehicle-1", 22); !errors.Is(err, impl.ErrTaskState) {
		t.Fatalf("delivering a delivered task again error = %v, want ErrTaskState", err)
	}
	if after := board.Stats(); after != stats {
		t.Fatalf("Stats after actions on a delivered task = %+v, want unchanged %+v", after, stats)
	}
}

func TestAbortReturnsTaskToClaimable(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	mustPost(t, board, "task-2", "dock-a", "depot-c")

	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 10)
	mustAbort(t, board, "task-1", "vehicle-1", 15)
	if _, ok := board.LeaseOf("task-1"); ok {
		t.Fatal("LeaseOf after abort reported an active lease")
	}
	stats := board.Stats()
	if stats.Aborts != 1 || stats.Claimable != 2 || stats.Claimed != 0 || stats.ActiveLeases != 0 {
		t.Fatalf("Stats after aborting a claimed task = %+v, want two claimable tasks", stats)
	}
	mustClaim(t, board, "task-1", "vehicle-2", "request-2", 16)

	mustClaim(t, board, "task-2", "vehicle-1", "request-3", 17)
	mustStart(t, board, "task-2", "vehicle-1", 18)
	mustAbort(t, board, "task-2", "vehicle-1", 19)
	stats = board.Stats()
	if stats.Aborts != 2 || stats.Hauling != 0 || stats.Claimable != 1 || stats.Claimed != 1 {
		t.Fatalf("Stats after aborting a started haul = %+v, want task-2 claimable and task-1 claimed", stats)
	}
	mustClaim(t, board, "task-2", "vehicle-3", "request-4", 20)
	if stats := board.Stats(); stats.Claimed != 2 || stats.Claimable != 0 || stats.ActiveLeases != 2 {
		t.Fatalf("Stats after reclaiming the aborted task = %+v, want two claimed tasks", stats)
	}
}

func TestOnlyHolderMayFinishLease(t *testing.T) {
	board := newBoard(t, 40)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 10)

	if err := board.StartHaul("task-1", "vehicle-2", 11); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("a non-holder start error = %v, want ErrNotOwner", err)
	}
	mustStart(t, board, "task-1", "vehicle-1", 12)

	if err := board.Deliver("task-1", "vehicle-2", 13); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("a non-holder delivery error = %v, want ErrNotOwner", err)
	}
	if err := board.Abort("task-1", "vehicle-2", 14); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("a non-holder abort error = %v, want ErrNotOwner", err)
	}
	stats := board.Stats()
	if stats.Hauling != 1 || stats.Deliveries != 0 || stats.Aborts != 0 || stats.Starts != 1 {
		t.Fatalf("Stats after non-holder actions = %+v, want the haul unchanged", stats)
	}

	mustDeliver(t, board, "task-1", "vehicle-1", 15)
	if stats := board.Stats(); stats.Delivered != 1 || stats.Deliveries != 1 {
		t.Fatalf("Stats after the holder delivered = %+v, want one delivered task", stats)
	}
}

func TestSnapshotRestoreKeepsLeaseAndExpiry(t *testing.T) {
	board := newBoard(t, 30)
	mustPost(t, board, "task-1", "dock-a", "depot-b")
	mustPost(t, board, "task-2", "dock-a", "depot-c")
	mustClaim(t, board, "task-1", "vehicle-1", "request-1", 100)
	mustClaim(t, board, "task-2", "vehicle-2", "request-2", 105)

	data, err := board.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}

	restored := newBoard(t, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	first, ok := restored.LeaseOf("task-1")
	if !ok || first.VehicleID != "vehicle-1" || first.ExpireTick != 130 || first.Started {
		t.Fatalf("LeaseOf(task-1) after restore = %+v, %v, want the original lease expiring at 130", first, ok)
	}
	if tasks := mustVehicleTasks(t, restored, "vehicle-2"); !slices.Equal(tasks, []string{"task-2"}) {
		t.Fatalf("TasksOf(vehicle-2) after restore = %v, want [task-2]", tasks)
	}

	mustStart(t, board, "task-1", "vehicle-1", 120)
	mustStart(t, restored, "task-1", "vehicle-1", 120)

	got, want := restored.ExpireLeases(140), board.ExpireLeases(140)
	if !slices.Equal(got, want) || !slices.Equal(want, []string{"task-2"}) {
		t.Fatalf("ExpireLeases after restore = %v, want the uninterrupted result %v", got, want)
	}
	gotStats, wantStats := restored.Stats(), board.Stats()
	if gotStats.Claimable != wantStats.Claimable || gotStats.Claimed != wantStats.Claimed ||
		gotStats.Hauling != wantStats.Hauling || gotStats.Delivered != wantStats.Delivered ||
		gotStats.ActiveLeases != wantStats.ActiveLeases || gotStats.Expired != wantStats.Expired {
		t.Fatalf("state stats after restore = %+v, want the uninterrupted result %+v", gotStats, wantStats)
	}

	before := restored.Stats()
	beforeLease, _ := restored.LeaseOf("task-1")
	if err := restored.Restore([]byte("{broken snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of broken bytes error = %v, want ErrInvalidSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of nil bytes error = %v, want ErrInvalidSnapshot", err)
	}
	invalid := []byte(`{"leaseTicks":10,"tasks":[{"id":"task-9","from":"dock-z","to":"depot-z","state":"claimed"}],"leases":[],"requests":[]}`)
	if err := restored.Restore(invalid); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a claimed task without a lease error = %v, want ErrInvalidSnapshot", err)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("Stats after rejected restores = %+v, want unchanged %+v", after, before)
	}
	if afterLease, ok := restored.LeaseOf("task-1"); !ok || afterLease != beforeLease {
		t.Fatalf("LeaseOf after rejected restores = %+v, %v, want the lease unchanged", afterLease, ok)
	}

	mustDeliver(t, restored, "task-1", "vehicle-1", 125)
	if stats := restored.Stats(); stats.Delivered != 1 || stats.Hauling != 0 {
		t.Fatalf("Stats after continuing past rejected restores = %+v, want the task delivered", stats)
	}
}
