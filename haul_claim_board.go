package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

var (
	// ErrAlreadyClaimed reports a claim on a task that already carries an
	// active lease.
	ErrAlreadyClaimed = errors.New("HCB_ALREADY_CLAIMED: task already has an active lease")
	// ErrLeaseExpired reports a haul start attempted after the claim lease
	// stopped being valid.
	ErrLeaseExpired = errors.New("HCB_LEASE_EXPIRED: claim lease has expired")
	// ErrVehicleBusy reports a claim by a vehicle that already carries another
	// task.
	ErrVehicleBusy = errors.New("HCB_VEHICLE_BUSY: vehicle already holds an active lease")
	// ErrTaskState reports a task in a state that does not allow the requested
	// action.
	ErrTaskState = errors.New("HCB_TASK_STATE: task is not in the required state")
	// ErrDuplicateClaim reports a request id that was already used by another
	// task.
	ErrDuplicateClaim = errors.New("HCB_DUPLICATE_CLAIM: request id was already used by another task")
	// ErrNotOwner reports an action from a vehicle that does not hold the
	// claim lease.
	ErrNotOwner = errors.New("HCB_NOT_OWNER: vehicle does not hold the claim lease")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid haul claim snapshot")
)

const snapshotVersion = 1

// taskState is the position of one task on the claim board.
type taskState int

const (
	stateClaimable taskState = iota
	stateClaimed
	stateHauling
	stateDelivered
)

// BoardConfig configures the claim board. LeaseTicks is the number of ticks a
// claim lease stays valid while the task has not been started.
type BoardConfig struct {
	LeaseTicks int
}

// TaskSpec is a haul task posted to the board: identity plus the endpoint it
// moves cargo between.
type TaskSpec struct {
	ID   string
	From string
	To   string
}

// Lease is the claim lease that binds one task to one vehicle for one request.
type Lease struct {
	TaskID     string `json:"taskId"`
	VehicleID  string `json:"vehicleId"`
	RequestID  string `json:"requestId"`
	ClaimTick  int    `json:"claimTick"`
	ExpireTick int    `json:"expireTick"`
	Started    bool   `json:"started"`
}

// BoardStats summarizes the board: how many tasks sit in each state, how many
// leases are active, and the counters for each accepted action.
type BoardStats struct {
	Tasks           int
	Claimable       int
	Claimed         int
	Hauling         int
	Delivered       int
	ActiveLeases    int
	Registered      int
	Claims          int
	DuplicateClaims int
	Starts          int
	Deliveries      int
	Aborts          int
	Expired         int
}

// taskRecord is the mutable board entry for one posted task.
type taskRecord struct {
	spec  TaskSpec
	state taskState
}

// HaulClaimBoard binds haul tasks to vehicles through claim leases.
//
// One mutex guards every map, so a claim writes the lease, the vehicle and
// request indexes and flips the task state inside a single atomic critical
// section. The indexes always agree: a claimed or hauling task has exactly one
// lease; every lease belongs to one vehicle and one request; and a vehicle or
// request id points at most at one active lease.
type HaulClaimBoard struct {
	mu         sync.Mutex
	leaseTicks int

	tasks     map[string]*taskRecord
	leases    map[string]Lease
	vehicleOf map[string]string
	requestOf map[string]string

	counts BoardStats
}

// NewHaulClaimBoard creates a claim board that uses cfg for its lease length.
func NewHaulClaimBoard(cfg BoardConfig) *HaulClaimBoard {
	return &HaulClaimBoard{
		leaseTicks: cfg.LeaseTicks,
		tasks:      make(map[string]*taskRecord),
		leases:     make(map[string]Lease),
		vehicleOf:  make(map[string]string),
		requestOf:  make(map[string]string),
	}
}

// PostTask registers one haul task on the board. The task id and both
// endpoints must be non-empty and the id must be unique.
func (b *HaulClaimBoard) PostTask(task TaskSpec) error {
	if task.ID == "" || task.From == "" || task.To == "" {
		return ErrTaskState
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.tasks[task.ID]; exists {
		return ErrTaskState
	}

	b.tasks[task.ID] = &taskRecord{spec: task, state: stateClaimable}
	b.counts.Registered++
	return nil
}

// Claim binds a task to a vehicle under the given request id and tick.
//
// A repeated request id already bound to this task returns the first lease
// without creating another. A request id used by another task is rejected with
// ErrDuplicateClaim. A vehicle already holding a different task is rejected
// with ErrVehicleBusy, while the same vehicle repeating its claim on the task
// it already holds returns the existing lease. Concurrent claims on one task
// are serialized and exactly one succeeds.
func (b *HaulClaimBoard) Claim(taskID, vehicleID, requestID string, tick int) (Lease, error) {
	if taskID == "" || vehicleID == "" || requestID == "" {
		return Lease{}, ErrTaskState
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	task, ok := b.tasks[taskID]
	if !ok {
		return Lease{}, ErrTaskState
	}

	if boundTask, used := b.requestOf[requestID]; used {
		if boundTask == taskID {
			if lease, ok := b.leases[taskID]; ok {
				return lease, nil
			}
		} else {
			b.counts.DuplicateClaims++
			return Lease{}, ErrDuplicateClaim
		}
	}

	if lease, ok := b.leases[taskID]; ok {
		if lease.VehicleID == vehicleID {
			return lease, nil
		}
		return Lease{}, ErrAlreadyClaimed
	}

	if task.state != stateClaimable {
		return Lease{}, ErrTaskState
	}

	if heldTask, busy := b.vehicleOf[vehicleID]; busy && heldTask != taskID {
		return Lease{}, ErrVehicleBusy
	}

	lease := Lease{
		TaskID:     taskID,
		VehicleID:  vehicleID,
		RequestID:  requestID,
		ClaimTick:  tick,
		ExpireTick: tick + b.leaseTicks,
	}

	b.leases[taskID] = lease
	b.vehicleOf[vehicleID] = taskID
	b.requestOf[requestID] = taskID
	task.state = stateClaimed
	b.counts.Claims++

	return lease, nil
}

// StartHaul turns an active, unexpired claim lease into an occupied haul. The
// expiry boundary is inclusive: a lease is still valid at its ExpireTick and
// only fails when tick is strictly greater.
func (b *HaulClaimBoard) StartHaul(taskID, vehicleID string, tick int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	task, ok := b.tasks[taskID]
	if !ok {
		return ErrTaskState
	}

	lease, ok := b.leases[taskID]
	if !ok {
		return ErrTaskState
	}
	if lease.VehicleID != vehicleID {
		return ErrNotOwner
	}
	if task.state != stateClaimed || lease.Started {
		return ErrTaskState
	}
	if tick > lease.ExpireTick {
		return ErrLeaseExpired
	}

	lease.Started = true
	b.leases[taskID] = lease
	task.state = stateHauling
	b.counts.Starts++
	return nil
}

// Deliver closes a started haul and terminates the task. Only the vehicle
// holding the lease may deliver.
func (b *HaulClaimBoard) Deliver(taskID, vehicleID string, _ int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	task, ok := b.tasks[taskID]
	if !ok {
		return ErrTaskState
	}

	lease, ok := b.leases[taskID]
	if !ok {
		return ErrTaskState
	}
	if lease.VehicleID != vehicleID {
		return ErrNotOwner
	}
	if task.state != stateHauling || !lease.Started {
		return ErrTaskState
	}

	b.removeLeaseLocked(taskID)
	task.state = stateDelivered
	b.counts.Deliveries++
	return nil
}

// Abort releases a claimed or started task back to the claimable state. Only
// the vehicle holding the lease may abort.
func (b *HaulClaimBoard) Abort(taskID, vehicleID string, _ int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	task, ok := b.tasks[taskID]
	if !ok {
		return ErrTaskState
	}

	lease, ok := b.leases[taskID]
	if !ok {
		return ErrTaskState
	}
	if lease.VehicleID != vehicleID {
		return ErrNotOwner
	}
	if task.state != stateClaimed && task.state != stateHauling {
		return ErrTaskState
	}

	b.removeLeaseLocked(taskID)
	task.state = stateClaimable
	b.counts.Aborts++
	return nil
}

// ExpireLeases releases every unstarted lease whose expiry tick is strictly
// before tick, returns the released task ids in ascending order, and is
// idempotent on repeated sweeps. Started leases are occupations and never
// expire here.
func (b *HaulClaimBoard) ExpireLeases(tick int) []string {
	b.mu.Lock()
	defer b.mu.Unlock()

	released := make([]string, 0)
	for taskID, lease := range b.leases {
		if !lease.Started && tick > lease.ExpireTick {
			released = append(released, taskID)
		}
	}
	sort.Strings(released)

	for _, taskID := range released {
		b.removeLeaseLocked(taskID)
		b.tasks[taskID].state = stateClaimable
		b.counts.Expired++
	}
	return released
}

// LeaseOf reports the active lease of one task.
func (b *HaulClaimBoard) LeaseOf(taskID string) (Lease, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	lease, ok := b.leases[taskID]
	return lease, ok
}

// TasksOf reports the tasks currently bound to one vehicle. Under the
// single-vehicle-single-lease invariant the result holds at most one task.
func (b *HaulClaimBoard) TasksOf(vehicleID string) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	tasks := make([]string, 0, 1)
	if taskID, ok := b.vehicleOf[vehicleID]; ok {
		tasks = append(tasks, taskID)
	}
	sort.Strings(tasks)
	return tasks, nil
}

// Stats summarizes the board states, active leases and action counters. It is
// a pure read: repeated calls return identical values and never move counters.
func (b *HaulClaimBoard) Stats() BoardStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.statsLocked()
}

// Snapshot serializes the tasks, their states, the leases (including expiry
// ticks and holder vehicles) and the request-id index.
func (b *HaulClaimBoard) Snapshot() ([]byte, error) {
	b.mu.Lock()
	snap := b.buildSnapshotLocked()
	b.mu.Unlock()

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode haul claim snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the board state with a validated snapshot. Malformed or
// internally inconsistent snapshots are rejected with ErrInvalidSnapshot and
// leave the current board untouched.
func (b *HaulClaimBoard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	if err := validateSnapshot(&snap); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.leaseTicks = snap.LeaseTicks
	b.tasks = make(map[string]*taskRecord, len(snap.Tasks))
	for i := range snap.Tasks {
		task := snap.Tasks[i]
		state, _ := parseTaskState(task.State)
		b.tasks[task.ID] = &taskRecord{
			spec:  TaskSpec{ID: task.ID, From: task.From, To: task.To},
			state: state,
		}
	}

	b.leases = make(map[string]Lease, len(snap.Leases))
	b.vehicleOf = make(map[string]string, len(snap.Leases))
	b.requestOf = make(map[string]string, len(snap.Requests))
	for _, lease := range snap.Leases {
		b.leases[lease.TaskID] = lease
		b.vehicleOf[lease.VehicleID] = lease.TaskID
	}
	for requestID, taskID := range snap.Requests {
		b.requestOf[requestID] = taskID
	}

	b.counts = BoardStats{
		Registered:      snap.Stats.Registered,
		Claims:          snap.Stats.Claims,
		DuplicateClaims: snap.Stats.DuplicateClaims,
		Starts:          snap.Stats.Starts,
		Deliveries:      snap.Stats.Deliveries,
		Aborts:          snap.Stats.Aborts,
		Expired:         snap.Stats.Expired,
	}
	return nil
}

// removeLeaseLocked drops a task lease and its vehicle/request indexes. The
// caller must hold b.mu and the lease must exist.
func (b *HaulClaimBoard) removeLeaseLocked(taskID string) {
	lease := b.leases[taskID]
	delete(b.leases, taskID)
	delete(b.vehicleOf, lease.VehicleID)
	delete(b.requestOf, lease.RequestID)
}

func (b *HaulClaimBoard) statsLocked() BoardStats {
	stats := BoardStats{
		Registered:      b.counts.Registered,
		Claims:          b.counts.Claims,
		DuplicateClaims: b.counts.DuplicateClaims,
		Starts:          b.counts.Starts,
		Deliveries:      b.counts.Deliveries,
		Aborts:          b.counts.Aborts,
		Expired:         b.counts.Expired,
		Tasks:           len(b.tasks),
		ActiveLeases:    len(b.leases),
	}
	for _, task := range b.tasks {
		switch task.state {
		case stateClaimable:
			stats.Claimable++
		case stateClaimed:
			stats.Claimed++
		case stateHauling:
			stats.Hauling++
		case stateDelivered:
			stats.Delivered++
		}
	}
	return stats
}

func (b *HaulClaimBoard) buildSnapshotLocked() snapshotFile {
	snap := snapshotFile{
		Version:    snapshotVersion,
		LeaseTicks: b.leaseTicks,
		Requests:   make(map[string]string, len(b.requestOf)),
		Stats:      b.statsLocked(),
	}

	taskIDs := make([]string, 0, len(b.tasks))
	for taskID := range b.tasks {
		taskIDs = append(taskIDs, taskID)
	}
	sort.Strings(taskIDs)
	for _, taskID := range taskIDs {
		task := b.tasks[taskID]
		snap.Tasks = append(snap.Tasks, snapshotTask{
			ID:    task.spec.ID,
			From:  task.spec.From,
			To:    task.spec.To,
			State: taskStateName(task.state),
		})
	}

	leaseTaskIDs := make([]string, 0, len(b.leases))
	for taskID := range b.leases {
		leaseTaskIDs = append(leaseTaskIDs, taskID)
	}
	sort.Strings(leaseTaskIDs)
	for _, taskID := range leaseTaskIDs {
		snap.Leases = append(snap.Leases, b.leases[taskID])
	}

	for requestID, taskID := range b.requestOf {
		snap.Requests[requestID] = taskID
	}
	return snap
}

type snapshotTask struct {
	ID    string `json:"id"`
	From  string `json:"from"`
	To    string `json:"to"`
	State string `json:"state"`
}

type snapshotFile struct {
	Version    int               `json:"version"`
	LeaseTicks int               `json:"leaseTicks"`
	Tasks      []snapshotTask    `json:"tasks"`
	Leases     []Lease           `json:"leases"`
	Requests   map[string]string `json:"requests"`
	Stats      BoardStats        `json:"stats"`
}

func taskStateName(state taskState) string {
	switch state {
	case stateClaimed:
		return "claimed"
	case stateHauling:
		return "hauling"
	case stateDelivered:
		return "delivered"
	default:
		return "claimable"
	}
}

func parseTaskState(name string) (taskState, bool) {
	switch name {
	case "claimable":
		return stateClaimable, true
	case "claimed":
		return stateClaimed, true
	case "hauling":
		return stateHauling, true
	case "delivered":
		return stateDelivered, true
	default:
		return stateClaimable, false
	}
}

func invalidSnapshot(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalidSnapshot, reason)
}

// validateSnapshot checks that a snapshot is self-consistent before it is
// committed: every task has valid identity/endpoints/state; claimed and
// hauling tasks have exactly one matching lease; claimable and delivered tasks
// have none; leases obey the one-task-one-lease and one-vehicle-one-lease rules;
// and the request index agrees with the leases.
func validateSnapshot(snap *snapshotFile) error {
	if snap.Version != snapshotVersion {
		return invalidSnapshot("unsupported snapshot version")
	}
	if snap.LeaseTicks < 0 {
		return invalidSnapshot("negative lease ticks")
	}

	taskByID := make(map[string]snapshotTask, len(snap.Tasks))
	for _, task := range snap.Tasks {
		if task.ID == "" || task.From == "" || task.To == "" {
			return invalidSnapshot("task is missing id or endpoints")
		}
		if _, duplicate := taskByID[task.ID]; duplicate {
			return invalidSnapshot("duplicate task id " + task.ID)
		}
		if _, ok := parseTaskState(task.State); !ok {
			return invalidSnapshot("unknown task state " + task.State)
		}
		taskByID[task.ID] = task
	}

	leaseByTask := make(map[string]Lease, len(snap.Leases))
	vehicleTask := make(map[string]string, len(snap.Leases))
	requestTask := make(map[string]string, len(snap.Leases))
	for _, lease := range snap.Leases {
		if lease.TaskID == "" || lease.VehicleID == "" || lease.RequestID == "" {
			return invalidSnapshot("lease is missing task, vehicle or request id")
		}
		if _, duplicate := leaseByTask[lease.TaskID]; duplicate {
			return invalidSnapshot("task " + lease.TaskID + " has multiple leases")
		}
		if holder, exists := vehicleTask[lease.VehicleID]; exists && holder != lease.TaskID {
			return invalidSnapshot("vehicle " + lease.VehicleID + " holds multiple leases")
		}
		if ownerTask, exists := requestTask[lease.RequestID]; exists && ownerTask != lease.TaskID {
			return invalidSnapshot("request id " + lease.RequestID + " binds multiple tasks")
		}
		task, exists := taskByID[lease.TaskID]
		if !exists {
			return invalidSnapshot("lease references missing task " + lease.TaskID)
		}
		state, _ := parseTaskState(task.State)
		switch state {
		case stateClaimed:
			if lease.Started {
				return invalidSnapshot("claimed task " + lease.TaskID + " has a started lease")
			}
		case stateHauling:
			if !lease.Started {
				return invalidSnapshot("hauling task " + lease.TaskID + " has an unstarted lease")
			}
		default:
			return invalidSnapshot("lease bound to task " + lease.TaskID + " in state " + task.State)
		}
		if lease.ExpireTick < lease.ClaimTick {
			return invalidSnapshot("lease " + lease.TaskID + " expires before it is claimed")
		}
		leaseByTask[lease.TaskID] = lease
		vehicleTask[lease.VehicleID] = lease.TaskID
		requestTask[lease.RequestID] = lease.TaskID
	}

	for _, task := range snap.Tasks {
		state, _ := parseTaskState(task.State)
		_, hasLease := leaseByTask[task.ID]
		switch state {
		case stateClaimed, stateHauling:
			if !hasLease {
				return invalidSnapshot("task " + task.ID + " is " + task.State + " without a lease")
			}
		case stateClaimable, stateDelivered:
			if hasLease {
				return invalidSnapshot("task " + task.ID + " in state " + task.State + " carries a lease")
			}
		}
	}

	if len(snap.Requests) != len(requestTask) {
		return invalidSnapshot("request index does not match the leases")
	}
	for requestID, taskID := range snap.Requests {
		if requestID == "" {
			return invalidSnapshot("request index contains an empty request id")
		}
		expectedTask, ok := requestTask[requestID]
		if !ok || expectedTask != taskID {
			return invalidSnapshot("request index entry for " + requestID + " is inconsistent")
		}
	}
	return nil
}
