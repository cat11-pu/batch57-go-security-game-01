package task

import (
	"errors"
	"sync"
)

// errNotImplemented is returned by every operation whose behaviour is still
// missing from this package.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrTaskBound reports an OpenTask call for a task number that already
	// exists. A task number is never reused for a second haul.
	ErrTaskBound = errors.New("HRD_TASK_BOUND: the haul task number is already in use")
	// ErrNotBoundary reports an arrival or a reassignment that is not anchored
	// on the next segment boundary of the task.
	ErrNotBoundary = errors.New("HRD_NOT_BOUNDARY: the haul task is not on the requested segment boundary")
	// ErrCargoRemain reports a reassignment whose source vehicle still carries
	// cargo in its hold.
	ErrCargoRemain = errors.New("HRD_CARGO_REMAIN: the source vehicle hold still carries cargo")
	// ErrPermitMiss reports a target vehicle whose cargo-class permit does not
	// cover the cargo class of the task.
	ErrPermitMiss = errors.New("HRD_PERMIT_MISS: the target vehicle permit does not cover the cargo class")
	// ErrLoadLimit reports a target vehicle whose load limit is lower than the
	// remaining cargo of the task.
	ErrLoadLimit = errors.New("HRD_LOAD_LIMIT: the target vehicle load limit is below the remaining cargo")
	// ErrDuplicateRequest reports a request number that already belongs to a
	// different haul task.
	ErrDuplicateRequest = errors.New("HRD_DUPLICATE_REQUEST: the request number already belongs to another task")
	// ErrInvalidVehicle reports a blank plate, a blank cargo class or a
	// non-positive load limit.
	ErrInvalidVehicle = errors.New("HRD_VEHICLE_INVALID: the vehicle registration is incomplete")
	// ErrInvalidTask reports a blank task number or cargo class, a non-positive
	// cargo, a non-positive segment count or a non-positive deadline.
	ErrInvalidTask = errors.New("HRD_TASK_INVALID: the haul task is incomplete")
	// ErrTaskNotFound reports a task number that was never opened.
	ErrTaskNotFound = errors.New("HRD_TASK_UNKNOWN: the haul task is unknown")
	// ErrVehicleNotFound reports a plate that was never registered.
	ErrVehicleNotFound = errors.New("HRD_VEHICLE_UNKNOWN: the vehicle is unknown")
	// ErrRequestNotFound reports a request number that was never accepted.
	ErrRequestNotFound = errors.New("HRD_REQUEST_UNKNOWN: the reassign request is unknown")
	// ErrOrderStale reports an accepted request whose source binding changed
	// before the request was approved.
	ErrOrderStale = errors.New("HRD_ORDER_STALE: the request was made for an earlier binding")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("HRD_SNAPSHOT_INVALID: the snapshot cannot be restored")
)

// Haul states. A task opens unbound, moves to at-boundary on every accepted
// arrival and to reassigned once a new vehicle takes it over.
const (
	TaskOpen       = "open"
	TaskAtBoundary = "at-boundary"
	TaskReassigned = "reassigned"
)

// Order states. An accepted request waits as pending and ends approved.
const (
	OrderPending  = "pending"
	OrderApproved = "approved"
)

// VehiclePermit is the registration of one haul vehicle: its plate, the single
// cargo class it may carry and the highest load its hold accepts.
type VehiclePermit struct {
	Plate      string
	CargoClass string
	LoadLimit  int
}

// ReassignOrder is one accepted reassignment request. It records the source
// and target vehicles, the cargo left on the task and the tick it was made.
type ReassignOrder struct {
	RequestID      string
	TaskID         string
	FromVehicle    string
	ToVehicle      string
	CargoClass     string
	RemainingCargo int
	Deadline       int64
	RequestedAt    int64
	ApprovedAt     int64
	State          string
	View           TaskView
}

// TaskView is the readable state of one haul task at one moment. The vehicle,
// the segment progress, the remaining cargo and the deadline are reported
// together so a reader never sees half of a reassignment.
type TaskView struct {
	TaskID            string
	CargoClass        string
	Cargo             int
	RemainingCargo    int
	Segments          int
	CompletedSegments int
	RemainingSegments int
	Vehicle           string
	Deadline          int64
	State             string
	RequestID         string
	AtBoundary        bool
}

// Stats summarizes the vehicles, tasks and reassignment activity of one desk.
type Stats struct {
	Vehicles   int
	Tasks      int
	Bound      int
	Boundaries int
	Unloads    int
	Requests   int
	Approved   int
	Rejected   int
	Switches   int
}

// counters keeps the running activity numbers of one desk.
type counters struct {
	Boundaries int
	Unloads    int
	Requests   int
	Approved   int
	Rejected   int
	Switches   int
}

// haulTask is the internal record of one haul task.
type haulTask struct {
	ID         string
	CargoClass string
	Cargo      int
	Remaining  int
	Segments   int
	Completed  int
	Deadline   int64
	Vehicle    string
	HoldEmpty  bool
	Boundary   bool
	State      string
	LastOrder  string
	LastTick   int64
}

// HaulReassignDesk accepts reassignment requests for haul tasks, checks the
// segment boundary, the cargo hold, the cargo-class permit and the load limit
// of the target vehicle and switches the vehicle binding of a task.
type HaulReassignDesk struct {
	mu       sync.RWMutex
	vehicles map[string]VehiclePermit
	tasks    map[string]*haulTask
	orders   map[string]*ReassignOrder
	stats    counters
}

// NewHaulReassignDesk creates an empty desk.
func NewHaulReassignDesk() *HaulReassignDesk {
	return &HaulReassignDesk{}
}

// RegisterVehicle records a vehicle with one cargo class and one load limit.
// Registering the same plate again leaves the first registration unchanged.
func (d *HaulReassignDesk) RegisterVehicle(plate, cargoClass string, loadLimit int) error {
	return errNotImplemented
}

// OpenTask registers a haul task with its cargo class, cargo amount, total
// segment count and deadline tick. An open task carries no vehicle yet.
func (d *HaulReassignDesk) OpenTask(taskID, cargoClass string, cargo int, segments int, deadline int64) error {
	return errNotImplemented
}

// ArriveBoundary records that a task reached the next segment boundary. Only
// the segment right after the completed one is accepted.
func (d *HaulReassignDesk) ArriveBoundary(taskID string, segment int, tick int64) error {
	return errNotImplemented
}

// UnloadConfirm confirms that the hold of the bound vehicle is empty. The
// confirmation itself does not move the task progress.
func (d *HaulReassignDesk) UnloadConfirm(taskID string, tick int64) error {
	return errNotImplemented
}

// RequestReassign validates one reassignment request against the boundary, the
// empty hold, the cargo-class permit and the load limit of the target vehicle.
func (d *HaulReassignDesk) RequestReassign(taskID, newVehicle, requestID string, tick int64) (ReassignOrder, error) {
	return ReassignOrder{}, errNotImplemented
}

// ApproveReassign switches the vehicle binding of the task of one accepted
// request in a single atomic step and reports the resulting task view.
func (d *HaulReassignDesk) ApproveReassign(requestID string, tick int64) (TaskView, error) {
	return TaskView{}, errNotImplemented
}

// TaskView reports the current state of one haul task.
func (d *HaulReassignDesk) TaskView(taskID string) (TaskView, error) {
	return TaskView{}, errNotImplemented
}

// VehicleTasks reports the tasks currently bound to one vehicle.
func (d *HaulReassignDesk) VehicleTasks(plate string) []TaskView {
	return nil
}

// Snapshot serializes the vehicles, tasks, requests and progress of the desk.
func (d *HaulReassignDesk) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the desk state with the snapshot content.
func (d *HaulReassignDesk) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the vehicles, tasks and activity of the desk.
func (d *HaulReassignDesk) Stats() Stats {
	return Stats{}
}
