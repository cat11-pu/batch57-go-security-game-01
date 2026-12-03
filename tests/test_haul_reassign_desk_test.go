package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch57-go-game-dev-12"
)

func newDesk(t *testing.T) *impl.HaulReassignDesk {
	t.Helper()
	d := impl.NewHaulReassignDesk()
	if d == nil {
		t.Fatal("NewHaulReassignDesk returned nil")
	}
	return d
}

func mustVehicle(t *testing.T, d *impl.HaulReassignDesk, plate, cargoClass string, loadLimit int) {
	t.Helper()
	if err := d.RegisterVehicle(plate, cargoClass, loadLimit); err != nil {
		t.Fatalf("RegisterVehicle(%q, %q, %d) failed: %v", plate, cargoClass, loadLimit, err)
	}
}

func mustTask(t *testing.T, d *impl.HaulReassignDesk, taskID, cargoClass string, cargo, segments int, deadline int64) {
	t.Helper()
	if err := d.OpenTask(taskID, cargoClass, cargo, segments, deadline); err != nil {
		t.Fatalf("OpenTask(%q, %q, %d, %d, %d) failed: %v", taskID, cargoClass, cargo, segments, deadline, err)
	}
}

func mustArrive(t *testing.T, d *impl.HaulReassignDesk, taskID string, segment int, tick int64) {
	t.Helper()
	if err := d.ArriveBoundary(taskID, segment, tick); err != nil {
		t.Fatalf("ArriveBoundary(%q, %d, %d) failed: %v", taskID, segment, tick, err)
	}
}

func mustUnload(t *testing.T, d *impl.HaulReassignDesk, taskID string, tick int64) {
	t.Helper()
	if err := d.UnloadConfirm(taskID, tick); err != nil {
		t.Fatalf("UnloadConfirm(%q, %d) failed: %v", taskID, tick, err)
	}
}

func mustRequest(t *testing.T, d *impl.HaulReassignDesk, taskID, newVehicle, requestID string, tick int64) impl.ReassignOrder {
	t.Helper()
	order, err := d.RequestReassign(taskID, newVehicle, requestID, tick)
	if err != nil {
		t.Fatalf("RequestReassign(%q, %q, %q, %d) failed: %v", taskID, newVehicle, requestID, tick, err)
	}
	return order
}

func mustApprove(t *testing.T, d *impl.HaulReassignDesk, requestID string, tick int64) impl.TaskView {
	t.Helper()
	view, err := d.ApproveReassign(requestID, tick)
	if err != nil {
		t.Fatalf("ApproveReassign(%q, %d) failed: %v", requestID, tick, err)
	}
	return view
}

func mustView(t *testing.T, d *impl.HaulReassignDesk, taskID string) impl.TaskView {
	t.Helper()
	view, err := d.TaskView(taskID)
	if err != nil {
		t.Fatalf("TaskView(%q) failed: %v", taskID, err)
	}
	return view
}

func TestRegisterVehicleRejectsInvalidPermit(t *testing.T) {
	d := newDesk(t)
	cases := []struct {
		plate      string
		cargoClass string
		loadLimit  int
	}{
		{"", "grain", 500},
		{"haul-1", "", 500},
		{"haul-1", "grain", 0},
		{"haul-1", "grain", -10},
	}
	for _, c := range cases {
		if err := d.RegisterVehicle(c.plate, c.cargoClass, c.loadLimit); !errors.Is(err, impl.ErrInvalidVehicle) {
			t.Fatalf("RegisterVehicle(%q, %q, %d) error = %v, want ErrInvalidVehicle", c.plate, c.cargoClass, c.loadLimit, err)
		}
	}
	mustVehicle(t, d, "haul-1", "grain", 500)
	if got := d.Stats().Vehicles; got != 1 {
		t.Fatalf("Stats().Vehicles = %d, want 1", got)
	}
}

func TestRegisterVehicleKeepsFirstPermitForPlate(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "ore", 500)
	if err := d.RegisterVehicle("haul-1", "gravel", 900); err != nil {
		t.Fatalf("re-registering haul-1 failed: %v", err)
	}
	if got := d.Stats().Vehicles; got != 1 {
		t.Fatalf("Stats().Vehicles after a repeated plate = %d, want 1", got)
	}
	mustVehicle(t, d, "haul-2", "gravel", 900)
	mustTask(t, d, "t-1", "ore", 300, 3, 600)
	mustArrive(t, d, "t-1", 1, 10)
	if _, err := d.RequestReassign("t-1", "haul-2", "req-1", 11); !errors.Is(err, impl.ErrPermitMiss) {
		t.Fatalf("RequestReassign to a vehicle of another cargo class error = %v, want ErrPermitMiss", err)
	}
	order := mustRequest(t, d, "t-1", "haul-1", "req-1", 12)
	if order.ToVehicle != "haul-1" || order.CargoClass != "ore" {
		t.Fatalf("order after the permit case = %+v, want haul-1 for ore", order)
	}
	if got := d.Stats().Requests; got != 1 {
		t.Fatalf("Stats().Requests = %d, want 1", got)
	}
}

func TestOpenTaskRejectsNonPositiveCargoAndDeadline(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 800)
	if err := d.OpenTask("t-1", "grain", 0, 3, 600); !errors.Is(err, impl.ErrInvalidTask) {
		t.Fatalf("OpenTask with zero cargo error = %v, want ErrInvalidTask", err)
	}
	if err := d.OpenTask("t-2", "grain", -5, 3, 600); !errors.Is(err, impl.ErrInvalidTask) {
		t.Fatalf("OpenTask with negative cargo error = %v, want ErrInvalidTask", err)
	}
	if err := d.OpenTask("t-3", "grain", 300, 3, 0); !errors.Is(err, impl.ErrInvalidTask) {
		t.Fatalf("OpenTask with zero deadline error = %v, want ErrInvalidTask", err)
	}
	if err := d.OpenTask("", "grain", 300, 3, 600); !errors.Is(err, impl.ErrInvalidTask) {
		t.Fatalf("OpenTask with a blank task number error = %v, want ErrInvalidTask", err)
	}
	mustTask(t, d, "t-4", "grain", 300, 3, 600)
	view := mustView(t, d, "t-4")
	if view.RemainingCargo != 300 || view.Deadline != 600 {
		t.Fatalf("view of the accepted task = %+v, want cargo 300 and deadline 600", view)
	}
	if got := d.Stats().Tasks; got != 1 {
		t.Fatalf("Stats().Tasks = %d, want 1", got)
	}
}

func TestOpenTaskRejectsDuplicateTaskID(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 800)
	mustTask(t, d, "t-1", "grain", 300, 4, 600)
	if err := d.OpenTask("t-1", "grain", 100, 2, 100); !errors.Is(err, impl.ErrTaskBound) {
		t.Fatalf("second OpenTask(t-1) error = %v, want ErrTaskBound", err)
	}
	view := mustView(t, d, "t-1")
	if view.Cargo != 300 || view.Segments != 4 || view.Deadline != 600 {
		t.Fatalf("view after a duplicate task number = %+v, want the first task untouched", view)
	}
	if got := d.Stats().Tasks; got != 1 {
		t.Fatalf("Stats().Tasks after a duplicate task number = %d, want 1", got)
	}
}

func TestOpenTaskViewAndStats(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 900)
	mustVehicle(t, d, "haul-2", "ore", 900)
	mustTask(t, d, "t-1", "grain", 500, 4, 900)
	view := mustView(t, d, "t-1")
	if view.TaskID != "t-1" || view.CargoClass != "grain" || view.Cargo != 500 {
		t.Fatalf("view identity = %+v, want t-1/grain/500", view)
	}
	if view.RemainingCargo != 500 || view.Segments != 4 || view.CompletedSegments != 0 || view.RemainingSegments != 4 {
		t.Fatalf("view progress = %+v, want 500/4/0/4", view)
	}
	if view.Deadline != 900 || view.Vehicle != "" || view.AtBoundary {
		t.Fatalf("view binding = %+v, want deadline 900 and no vehicle", view)
	}
	if got := len(d.VehicleTasks("haul-1")); got != 0 {
		t.Fatalf("VehicleTasks(haul-1) length = %d, want 0", got)
	}
	stats := d.Stats()
	if stats.Vehicles != 2 || stats.Tasks != 1 || stats.Bound != 0 || stats.Requests != 0 {
		t.Fatalf("Stats = %+v, want 2 vehicles, 1 task, 0 bound, 0 requests", stats)
	}
}

func TestReassignRequiresBoundaryArrival(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 900)
	mustTask(t, d, "t-1", "grain", 400, 3, 500)
	if _, err := d.RequestReassign("t-1", "haul-1", "req-1", 5); !errors.Is(err, impl.ErrNotBoundary) {
		t.Fatalf("RequestReassign before any arrival error = %v, want ErrNotBoundary", err)
	}
	if got := d.Stats().Requests; got != 0 {
		t.Fatalf("Stats().Requests after the rejected request = %d, want 0", got)
	}
	mustArrive(t, d, "t-1", 1, 6)
	order := mustRequest(t, d, "t-1", "haul-1", "req-1", 7)
	if order.RequestID != "req-1" || order.TaskID != "t-1" || order.ToVehicle != "haul-1" {
		t.Fatalf("accepted order = %+v, want req-1 on t-1 towards haul-1", order)
	}
	if order.FromVehicle != "" {
		t.Fatalf("FromVehicle = %q, want an unbound source before the first reassignment", order.FromVehicle)
	}
	if order.RemainingCargo != 400 || order.RequestedAt != 7 {
		t.Fatalf("order cargo or tick = %+v, want 400 at tick 7", order)
	}
	if got := d.Stats().Requests; got != 1 {
		t.Fatalf("Stats().Requests = %d, want 1", got)
	}
}

func TestArriveBoundaryRejectsSkipAndRepeat(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 900)
	mustTask(t, d, "t-1", "grain", 300, 4, 900)
	if err := d.ArriveBoundary("t-1", 2, 5); !errors.Is(err, impl.ErrNotBoundary) {
		t.Fatalf("ArriveBoundary skipping to segment 2 error = %v, want ErrNotBoundary", err)
	}
	mustArrive(t, d, "t-1", 1, 6)
	if err := d.ArriveBoundary("t-1", 1, 7); !errors.Is(err, impl.ErrNotBoundary) {
		t.Fatalf("repeated arrival on segment 1 error = %v, want ErrNotBoundary", err)
	}
	if err := d.ArriveBoundary("t-1", 3, 8); !errors.Is(err, impl.ErrNotBoundary) {
		t.Fatalf("ArriveBoundary skipping to segment 3 error = %v, want ErrNotBoundary", err)
	}
	mustArrive(t, d, "t-1", 2, 9)
	view := mustView(t, d, "t-1")
	if view.CompletedSegments != 2 || view.RemainingSegments != 2 {
		t.Fatalf("view after two arrivals = %+v, want 2 completed and 2 remaining", view)
	}
	if got := d.Stats().Boundaries; got != 2 {
		t.Fatalf("Stats().Boundaries = %d, want 2", got)
	}
}

func TestReassignRequiresEmptyHoldAfterUnload(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 900)
	mustVehicle(t, d, "haul-2", "grain", 900)
	mustTask(t, d, "t-1", "grain", 300, 4, 900)
	mustArrive(t, d, "t-1", 1, 10)
	first := mustRequest(t, d, "t-1", "haul-1", "req-1", 11)
	if first.FromVehicle != "" {
		t.Fatalf("first order FromVehicle = %q, want an unbound source", first.FromVehicle)
	}
	mustApprove(t, d, "req-1", 12)
	mustArrive(t, d, "t-1", 2, 13)
	if _, err := d.RequestReassign("t-1", "haul-2", "req-2", 14); !errors.Is(err, impl.ErrCargoRemain) {
		t.Fatalf("RequestReassign with a loaded hold error = %v, want ErrCargoRemain", err)
	}
	mustUnload(t, d, "t-1", 15)
	if view := mustView(t, d, "t-1"); view.CompletedSegments != 2 {
		t.Fatalf("progress after the unload confirmation = %d, want 2 segments untouched", view.CompletedSegments)
	}
	order := mustRequest(t, d, "t-1", "haul-2", "req-2", 16)
	if order.FromVehicle != "haul-1" || order.ToVehicle != "haul-2" {
		t.Fatalf("order after the unload confirmation = %+v, want haul-1 towards haul-2", order)
	}
	if got := d.Stats().Unloads; got != 1 {
		t.Fatalf("Stats().Unloads = %d, want 1", got)
	}
}

func TestReassignRequiresCoveringPermit(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 900)
	mustVehicle(t, d, "haul-2", "ore", 900)
	mustTask(t, d, "t-1", "grain", 300, 3, 700)
	mustArrive(t, d, "t-1", 1, 5)
	if _, err := d.RequestReassign("t-1", "haul-2", "req-1", 6); !errors.Is(err, impl.ErrPermitMiss) {
		t.Fatalf("RequestReassign to a vehicle without the cargo class error = %v, want ErrPermitMiss", err)
	}
	if view := mustView(t, d, "t-1"); view.Vehicle != "" {
		t.Fatalf("vehicle after the rejected permit = %q, want the task still unbound", view.Vehicle)
	}
	if got := d.Stats().Requests; got != 0 {
		t.Fatalf("Stats().Requests after the rejected permit = %d, want 0", got)
	}
	order := mustRequest(t, d, "t-1", "haul-1", "req-1", 7)
	if order.ToVehicle != "haul-1" {
		t.Fatalf("order after the permit failure = %+v, want haul-1", order)
	}
}

func TestReassignRejectsLoadOverLimit(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 500)
	mustVehicle(t, d, "haul-2", "grain", 400)
	mustVehicle(t, d, "haul-3", "grain", 1000)
	mustTask(t, d, "t-1", "grain", 900, 2, 900)
	mustArrive(t, d, "t-1", 1, 5)
	for _, plate := range []string{"haul-1", "haul-2"} {
		if _, err := d.RequestReassign("t-1", plate, "req-1", 6); !errors.Is(err, impl.ErrLoadLimit) {
			t.Fatalf("RequestReassign of 900 cargo to %s error = %v, want ErrLoadLimit", plate, err)
		}
	}
	if got := d.Stats().Requests; got != 0 {
		t.Fatalf("Stats().Requests after the rejected load = %d, want 0", got)
	}
	order := mustRequest(t, d, "t-1", "haul-3", "req-1", 7)
	if order.ToVehicle != "haul-3" || order.RemainingCargo != 900 {
		t.Fatalf("order for the large vehicle = %+v, want haul-3 with 900 cargo", order)
	}
}

func TestApproveKeepsProgressAndDeadline(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 600)
	mustVehicle(t, d, "haul-2", "grain", 600)
	mustTask(t, d, "t-1", "grain", 400, 5, 750)
	mustArrive(t, d, "t-1", 1, 20)
	mustArrive(t, d, "t-1", 2, 21)
	mustRequest(t, d, "t-1", "haul-2", "req-1", 22)
	view := mustApprove(t, d, "req-1", 23)
	if view.CompletedSegments != 2 || view.RemainingSegments != 3 {
		t.Fatalf("progress after the approval = %+v, want 2 completed and 3 remaining", view)
	}
	if view.Deadline != 750 {
		t.Fatalf("deadline after the approval = %d, want 750 untouched", view.Deadline)
	}
	if view.Cargo != 400 || view.RemainingCargo != 400 {
		t.Fatalf("cargo after the approval = %+v, want 400 remaining", view)
	}
	if view.Vehicle != "haul-2" {
		t.Fatalf("vehicle after the approval = %q, want haul-2", view.Vehicle)
	}
	after := mustView(t, d, "t-1")
	if after != view {
		t.Fatalf("TaskView after the approval = %+v, want the approved view %+v", after, view)
	}
}

func TestApproveSwitchesBindingAndReads(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 600)
	mustVehicle(t, d, "haul-2", "grain", 600)
	mustTask(t, d, "t-1", "grain", 400, 3, 800)
	mustArrive(t, d, "t-1", 1, 30)
	mustRequest(t, d, "t-1", "haul-1", "req-1", 31)
	mustApprove(t, d, "req-1", 32)
	if got := len(d.VehicleTasks("haul-1")); got != 1 {
		t.Fatalf("VehicleTasks(haul-1) length = %d, want 1", got)
	}
	if got := len(d.VehicleTasks("haul-2")); got != 0 {
		t.Fatalf("VehicleTasks(haul-2) length = %d, want 0", got)
	}
	mustArrive(t, d, "t-1", 2, 33)
	mustUnload(t, d, "t-1", 34)
	mustRequest(t, d, "t-1", "haul-2", "req-2", 35)
	mustApprove(t, d, "req-2", 36)
	if got := len(d.VehicleTasks("haul-1")); got != 0 {
		t.Fatalf("VehicleTasks of the source vehicle after the switch = %d, want 0", got)
	}
	views := d.VehicleTasks("haul-2")
	if len(views) != 1 {
		t.Fatalf("VehicleTasks of the target vehicle after the switch = %d, want 1", len(views))
	}
	if views[0].TaskID != "t-1" || views[0].RemainingCargo != 400 || views[0].Deadline != 800 {
		t.Fatalf("task read by the target vehicle = %+v, want t-1 with 400 cargo and deadline 800", views[0])
	}
	if view := mustView(t, d, "t-1"); view.Vehicle != "haul-2" {
		t.Fatalf("TaskView vehicle after the switch = %q, want haul-2", view.Vehicle)
	}
	stats := d.Stats()
	if stats.Approved != 2 || stats.Switches != 2 {
		t.Fatalf("Stats = %+v, want 2 approved and 2 switches", stats)
	}
}

func TestRequestIDConflictAcrossTasks(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 800)
	mustVehicle(t, d, "haul-2", "grain", 800)
	mustVehicle(t, d, "haul-3", "grain", 800)
	mustTask(t, d, "t-a", "grain", 300, 2, 400)
	mustTask(t, d, "t-b", "grain", 300, 2, 400)
	mustArrive(t, d, "t-a", 1, 5)
	mustArrive(t, d, "t-b", 1, 5)
	mustRequest(t, d, "t-a", "haul-2", "req-x", 6)
	if _, err := d.RequestReassign("t-b", "haul-3", "req-x", 7); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("RequestReassign reusing a request number of another task error = %v, want ErrDuplicateRequest", err)
	}
	if view := mustView(t, d, "t-b"); view.Vehicle != "" {
		t.Fatalf("vehicle of t-b after the duplicate request number = %q, want no binding", view.Vehicle)
	}
	if got := len(d.VehicleTasks("haul-3")); got != 0 {
		t.Fatalf("VehicleTasks(haul-3) length = %d, want 0", got)
	}
	if got := d.Stats().Requests; got != 1 {
		t.Fatalf("Stats().Requests = %d, want 1", got)
	}
}

func TestSnapshotRestoreMatchesAndRejectsCorrupt(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 600)
	mustVehicle(t, d, "haul-2", "grain", 600)
	mustTask(t, d, "t-1", "grain", 400, 4, 750)
	mustArrive(t, d, "t-1", 1, 10)
	mustRequest(t, d, "t-1", "haul-1", "req-1", 11)
	mustApprove(t, d, "req-1", 12)
	mustArrive(t, d, "t-1", 2, 13)
	mustUnload(t, d, "t-1", 14)

	before := mustView(t, d, "t-1")
	snap, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}

	twin := newDesk(t)
	if err := twin.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := mustView(t, twin, "t-1"); got != before {
		t.Fatalf("restored view = %+v, want the interrupted view %+v", got, before)
	}

	left := mustRequest(t, d, "t-1", "haul-2", "req-2", 15)
	right := mustRequest(t, twin, "t-1", "haul-2", "req-2", 15)
	if left != right {
		t.Fatalf("order after the restore = %+v, want the uninterrupted order %+v", right, left)
	}
	if d.Stats() != twin.Stats() {
		t.Fatalf("restored stats = %+v, want the uninterrupted stats %+v", twin.Stats(), d.Stats())
	}
	leftView := mustApprove(t, d, "req-2", 16)
	rightView := mustApprove(t, twin, "req-2", 16)
	if leftView != rightView {
		t.Fatalf("approval after the restore = %+v, want the uninterrupted approval %+v", rightView, leftView)
	}

	keep := mustView(t, d, "t-1")
	if err := d.Restore([]byte(`{"version":1,"tasks":[broken`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a damaged snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if got := mustView(t, d, "t-1"); got != keep {
		t.Fatalf("view after the rejected restore = %+v, want the state before %+v", got, keep)
	}
}

func TestConcurrentReadersSeeWholeBinding(t *testing.T) {
	d := newDesk(t)
	mustVehicle(t, d, "haul-1", "grain", 900)
	mustVehicle(t, d, "haul-2", "grain", 900)
	mustTask(t, d, "t-1", "grain", 400, 3, 900)
	mustArrive(t, d, "t-1", 1, 10)
	mustRequest(t, d, "t-1", "haul-1", "req-1", 11)
	mustApprove(t, d, "req-1", 12)
	mustArrive(t, d, "t-1", 2, 13)
	mustUnload(t, d, "t-1", 14)
	mustRequest(t, d, "t-1", "haul-2", "req-2", 15)

	baseline := mustView(t, d, "t-1")
	if baseline.Vehicle != "haul-1" || !baseline.AtBoundary {
		t.Fatalf("view before the concurrent switch = %+v, want haul-1 on a boundary", baseline)
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	var torn int32
	approveErr := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		_, err := d.ApproveReassign("req-2", 16)
		approveErr <- err
	}()
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < 500; j++ {
				view, err := d.TaskView("t-1")
				if err != nil {
					atomic.AddInt32(&torn, 1)
					continue
				}
				switch view.Vehicle {
				case "haul-1":
					if !view.AtBoundary {
						atomic.AddInt32(&torn, 1)
					}
				case "haul-2":
					if view.AtBoundary || view.State != impl.TaskReassigned {
						atomic.AddInt32(&torn, 1)
					}
				default:
					atomic.AddInt32(&torn, 1)
				}
				if view.TaskID != "t-1" || view.CompletedSegments != 2 || view.RemainingCargo != 400 || view.Deadline != 900 {
					atomic.AddInt32(&torn, 1)
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if err := <-approveErr; err != nil {
		t.Fatalf("ApproveReassign during the concurrent reads failed: %v", err)
	}
	if n := atomic.LoadInt32(&torn); n != 0 {
		t.Fatalf("readers observed %d task views that mix the two bindings", n)
	}
	final := mustView(t, d, "t-1")
	if final.Vehicle != "haul-2" || final.AtBoundary {
		t.Fatalf("view after the concurrent switch = %+v, want haul-2 off the boundary", final)
	}
	if got := len(d.VehicleTasks("haul-1")); got != 0 {
		t.Fatalf("source vehicle after the switch holds %d tasks, want 0", got)
	}
	if got := len(d.VehicleTasks("haul-2")); got != 1 {
		t.Fatalf("target vehicle after the switch holds %d tasks, want 1", got)
	}
}
