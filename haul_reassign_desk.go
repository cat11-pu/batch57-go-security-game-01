package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const snapshotVersion = 1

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

// deskSnapshot is the serialized form of a desk. Slices are used instead of
// maps so the snapshot is stable and duplicate identifiers can be detected.
type deskSnapshot struct {
	Version  int             `json:"version"`
	Vehicles []VehiclePermit `json:"vehicles"`
	Tasks    []haulTask      `json:"tasks"`
	Orders   []ReassignOrder `json:"orders"`
	Counters counters        `json:"counters"`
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
	return &HaulReassignDesk{
		vehicles: make(map[string]VehiclePermit),
		tasks:    make(map[string]*haulTask),
		orders:   make(map[string]*ReassignOrder),
	}
}

// RegisterVehicle records a vehicle with one cargo class and one load limit.
// Registering the same plate again leaves the first registration unchanged.
func (d *HaulReassignDesk) RegisterVehicle(plate, cargoClass string, loadLimit int) error {
	if plate == "" || cargoClass == "" || loadLimit <= 0 {
		return ErrInvalidVehicle
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if d.vehicles == nil {
		d.vehicles = make(map[string]VehiclePermit)
	}
	if _, exists := d.vehicles[plate]; exists {
		return nil
	}
	d.vehicles[plate] = VehiclePermit{Plate: plate, CargoClass: cargoClass, LoadLimit: loadLimit}
	return nil
}

// OpenTask registers a haul task with its cargo class, cargo amount, total
// segment count and deadline tick. An open task carries no vehicle yet.
func (d *HaulReassignDesk) OpenTask(taskID, cargoClass string, cargo int, segments int, deadline int64) error {
	if taskID == "" {
		return ErrInvalidTask
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if d.tasks == nil {
		d.tasks = make(map[string]*haulTask)
	}
	if _, exists := d.tasks[taskID]; exists {
		return ErrTaskBound
	}
	if cargoClass == "" || cargo <= 0 || segments <= 0 || deadline <= 0 {
		return ErrInvalidTask
	}

	d.tasks[taskID] = &haulTask{
		ID:         taskID,
		CargoClass: cargoClass,
		Cargo:      cargo,
		Remaining:  cargo,
		Segments:   segments,
		Deadline:   deadline,
		HoldEmpty:  true,
		State:      TaskOpen,
	}
	return nil
}

// ArriveBoundary records that a task reached the next segment boundary. Only
// the segment right after the completed one is accepted.
func (d *HaulReassignDesk) ArriveBoundary(taskID string, segment int, tick int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	task, ok := d.tasks[taskID]
	if !ok {
		return ErrTaskNotFound
	}
	if segment != task.Completed+1 || segment > task.Segments {
		return ErrNotBoundary
	}

	task.Completed = segment
	task.Boundary = true
	task.State = TaskAtBoundary
	task.LastTick = tick
	d.stats.Boundaries++
	return nil
}

// UnloadConfirm confirms that the hold of the bound vehicle is empty. The
// confirmation itself does not move the task progress.
func (d *HaulReassignDesk) UnloadConfirm(taskID string, tick int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	task, ok := d.tasks[taskID]
	if !ok {
		return ErrTaskNotFound
	}

	task.HoldEmpty = true
	task.LastTick = tick
	d.stats.Unloads++
	return nil
}

// RequestReassign validates one reassignment request against the boundary, the
// empty hold, the cargo-class permit and the load limit of the target vehicle.
func (d *HaulReassignDesk) RequestReassign(taskID, newVehicle, requestID string, tick int64) (ReassignOrder, error) {
	if requestID == "" {
		return ReassignOrder{}, ErrInvalidTask
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	// A request number is an idempotency key. The first accepted result wins,
	// both while it is pending and after it has been approved.
	if existing, ok := d.orders[requestID]; ok {
		if existing.TaskID != taskID {
			d.stats.Rejected++
			return ReassignOrder{}, ErrDuplicateRequest
		}
		return *existing, nil
	}

	task, ok := d.tasks[taskID]
	if !ok {
		d.stats.Rejected++
		return ReassignOrder{}, ErrTaskNotFound
	}
	vehicle, ok := d.vehicles[newVehicle]
	if !ok {
		d.stats.Rejected++
		return ReassignOrder{}, ErrVehicleNotFound
	}
	if !task.Boundary {
		d.stats.Rejected++
		return ReassignOrder{}, ErrNotBoundary
	}
	if task.Vehicle != "" && !task.HoldEmpty {
		d.stats.Rejected++
		return ReassignOrder{}, ErrCargoRemain
	}
	if vehicle.CargoClass != task.CargoClass {
		d.stats.Rejected++
		return ReassignOrder{}, ErrPermitMiss
	}
	if vehicle.LoadLimit < task.Remaining {
		d.stats.Rejected++
		return ReassignOrder{}, ErrLoadLimit
	}

	order := &ReassignOrder{
		RequestID:      requestID,
		TaskID:         taskID,
		FromVehicle:    task.Vehicle,
		ToVehicle:      newVehicle,
		CargoClass:     task.CargoClass,
		RemainingCargo: task.Remaining,
		Deadline:       task.Deadline,
		RequestedAt:    tick,
		State:          OrderPending,
	}
	if d.orders == nil {
		d.orders = make(map[string]*ReassignOrder)
	}
	d.orders[requestID] = order
	task.LastOrder = requestID
	task.LastTick = tick
	d.stats.Requests++
	return *order, nil
}

// ApproveReassign switches the vehicle binding of the task of one accepted
// request in a single atomic step and reports the resulting task view.
func (d *HaulReassignDesk) ApproveReassign(requestID string, tick int64) (TaskView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	order, ok := d.orders[requestID]
	if !ok {
		return TaskView{}, ErrRequestNotFound
	}
	if order.State == OrderApproved {
		return order.View, nil
	}

	task, ok := d.tasks[order.TaskID]
	if !ok {
		return TaskView{}, ErrTaskNotFound
	}
	if task.Vehicle != order.FromVehicle {
		return TaskView{}, ErrOrderStale
	}

	task.Vehicle = order.ToVehicle
	task.HoldEmpty = false
	task.Boundary = false
	task.State = TaskReassigned
	task.LastOrder = order.RequestID
	task.LastTick = tick

	order.State = OrderApproved
	order.ApprovedAt = tick
	order.View = task.view()

	d.stats.Approved++
	d.stats.Switches++
	return order.View, nil
}

// TaskView reports the current state of one haul task.
func (d *HaulReassignDesk) TaskView(taskID string) (TaskView, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	task, ok := d.tasks[taskID]
	if !ok {
		return TaskView{}, ErrTaskNotFound
	}
	return task.view(), nil
}

// VehicleTasks reports the tasks currently bound to one vehicle.
func (d *HaulReassignDesk) VehicleTasks(plate string) []TaskView {
	d.mu.RLock()
	defer d.mu.RUnlock()

	views := make([]TaskView, 0)
	for _, task := range d.tasks {
		if task.Vehicle == plate {
			views = append(views, task.view())
		}
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].TaskID < views[j].TaskID
	})
	return views
}

// Snapshot serializes the vehicles, tasks, requests and progress of the desk.
func (d *HaulReassignDesk) Snapshot() ([]byte, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	snap := deskSnapshot{
		Version:  snapshotVersion,
		Vehicles: make([]VehiclePermit, 0, len(d.vehicles)),
		Tasks:    make([]haulTask, 0, len(d.tasks)),
		Orders:   make([]ReassignOrder, 0, len(d.orders)),
		Counters: d.stats,
	}

	for _, plate := range sortedStringKeys(d.vehicles) {
		snap.Vehicles = append(snap.Vehicles, d.vehicles[plate])
	}
	for _, id := range sortedStringKeys(d.tasks) {
		snap.Tasks = append(snap.Tasks, *d.tasks[id])
	}
	for _, id := range sortedStringKeys(d.orders) {
		snap.Orders = append(snap.Orders, *d.orders[id])
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the desk state with the snapshot content.
func (d *HaulReassignDesk) Restore(data []byte) error {
	var snap deskSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion || snap.Vehicles == nil || snap.Tasks == nil || snap.Orders == nil {
		return ErrInvalidSnapshot
	}

	vehicles := make(map[string]VehiclePermit, len(snap.Vehicles))
	for _, vehicle := range snap.Vehicles {
		if vehicle.Plate == "" || vehicle.CargoClass == "" || vehicle.LoadLimit <= 0 {
			return ErrInvalidSnapshot
		}
		if _, duplicate := vehicles[vehicle.Plate]; duplicate {
			return ErrInvalidSnapshot
		}
		vehicles[vehicle.Plate] = vehicle
	}

	tasks := make(map[string]*haulTask, len(snap.Tasks))
	for i := range snap.Tasks {
		stored := snap.Tasks[i]
		if !validTaskRecord(stored) {
			return ErrInvalidSnapshot
		}
		if _, duplicate := tasks[stored.ID]; duplicate {
			return ErrInvalidSnapshot
		}
		cloned := stored
		tasks[cloned.ID] = &cloned
	}

	orders := make(map[string]*ReassignOrder, len(snap.Orders))
	for i := range snap.Orders {
		stored := snap.Orders[i]
		if !validOrderRecord(stored, tasks) {
			return ErrInvalidSnapshot
		}
		if _, duplicate := orders[stored.RequestID]; duplicate {
			return ErrInvalidSnapshot
		}
		cloned := stored
		orders[cloned.RequestID] = &cloned
	}

	approvedOrders := 0
	for _, order := range orders {
		task, exists := tasks[order.TaskID]
		if !exists {
			return ErrInvalidSnapshot
		}
		if order.FromVehicle != "" {
			if _, exists := vehicles[order.FromVehicle]; !exists {
				return ErrInvalidSnapshot
			}
		}
		if _, exists := vehicles[order.ToVehicle]; !exists {
			return ErrInvalidSnapshot
		}
		if order.CargoClass != task.CargoClass || order.RemainingCargo > task.Cargo || order.Deadline != task.Deadline {
			return ErrInvalidSnapshot
		}
		if order.State == OrderApproved {
			approvedOrders++
			if order.View.TaskID != order.TaskID ||
				order.View.Vehicle != order.ToVehicle ||
				order.View.CargoClass != task.CargoClass ||
				order.View.Cargo != task.Cargo ||
				order.View.Segments != task.Segments ||
				order.View.Deadline != task.Deadline ||
				order.View.RequestID != order.RequestID ||
				order.View.State != TaskReassigned {
				return ErrInvalidSnapshot
			}
		}
	}

	for _, task := range tasks {
		if task.Vehicle != "" {
			if _, exists := vehicles[task.Vehicle]; !exists {
				return ErrInvalidSnapshot
			}
		}
		if task.LastOrder != "" {
			order, exists := orders[task.LastOrder]
			if !exists || order.TaskID != task.ID {
				return ErrInvalidSnapshot
			}
		}
	}

	c := snap.Counters
	if c.Boundaries < 0 || c.Unloads < 0 || c.Requests < 0 ||
		c.Approved < 0 || c.Rejected < 0 || c.Switches < 0 {
		return ErrInvalidSnapshot
	}
	if c.Requests != len(orders) || c.Approved != approvedOrders || c.Switches != approvedOrders {
		return ErrInvalidSnapshot
	}
	completed := 0
	for _, task := range tasks {
		completed += task.Completed
	}
	if c.Boundaries != completed {
		return ErrInvalidSnapshot
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.vehicles = vehicles
	d.tasks = tasks
	d.orders = orders
	d.stats = c
	return nil
}

// Stats summarizes the vehicles, tasks and activity of the desk.
func (d *HaulReassignDesk) Stats() Stats {
	d.mu.RLock()
	defer d.mu.RUnlock()

	bound := 0
	for _, task := range d.tasks {
		if task.Vehicle != "" {
			bound++
		}
	}
	return Stats{
		Vehicles:   len(d.vehicles),
		Tasks:      len(d.tasks),
		Bound:      bound,
		Boundaries: d.stats.Boundaries,
		Unloads:    d.stats.Unloads,
		Requests:   d.stats.Requests,
		Approved:   d.stats.Approved,
		Rejected:   d.stats.Rejected,
		Switches:   d.stats.Switches,
	}
}

func (t *haulTask) view() TaskView {
	return TaskView{
		TaskID:            t.ID,
		CargoClass:        t.CargoClass,
		Cargo:             t.Cargo,
		RemainingCargo:    t.Remaining,
		Segments:          t.Segments,
		CompletedSegments: t.Completed,
		RemainingSegments: t.Segments - t.Completed,
		Vehicle:           t.Vehicle,
		Deadline:          t.Deadline,
		State:             t.State,
		RequestID:         t.LastOrder,
		AtBoundary:        t.Boundary,
	}
}

func sortedStringKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func validTaskRecord(task haulTask) bool {
	if task.ID == "" || task.CargoClass == "" || task.Cargo <= 0 ||
		task.Remaining <= 0 || task.Remaining > task.Cargo ||
		task.Segments <= 0 || task.Completed < 0 || task.Completed > task.Segments ||
		task.Deadline <= 0 {
		return false
	}
	switch task.State {
	case TaskOpen, TaskAtBoundary, TaskReassigned:
	default:
		return false
	}
	if task.Boundary != (task.State == TaskAtBoundary) {
		return false
	}
	if task.State == TaskOpen && task.Completed != 0 {
		return false
	}
	if task.Vehicle == "" {
		if task.State == TaskReassigned || !task.HoldEmpty {
			return false
		}
	} else if task.State == TaskOpen {
		return false
	}
	return true
}

func validOrderRecord(order ReassignOrder, tasks map[string]*haulTask) bool {
	if order.RequestID == "" || order.TaskID == "" || order.ToVehicle == "" {
		return false
	}
	task, exists := tasks[order.TaskID]
	if !exists {
		return false
	}
	if order.CargoClass == "" || order.RemainingCargo <= 0 ||
		order.RemainingCargo > task.Cargo || order.Deadline <= 0 {
		return false
	}
	switch order.State {
	case OrderPending, OrderApproved:
	default:
		return false
	}
	return true
}
