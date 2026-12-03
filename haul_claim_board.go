package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	TaskID     string
	VehicleID  string
	RequestID  string
	ClaimTick  int
	ExpireTick int
	Started    bool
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

// HaulClaimBoard binds haul tasks to vehicles through claim leases.
type HaulClaimBoard struct {
	leaseTicks int
}

// NewHaulClaimBoard creates a claim board that uses cfg for its lease length.
func NewHaulClaimBoard(cfg BoardConfig) *HaulClaimBoard {
	return &HaulClaimBoard{leaseTicks: cfg.LeaseTicks}
}

// PostTask registers one haul task on the board.
func (b *HaulClaimBoard) PostTask(task TaskSpec) error {
	return errNotImplemented
}

// Claim binds a task to a vehicle under the given request id and tick.
func (b *HaulClaimBoard) Claim(taskID, vehicleID, requestID string, tick int) (Lease, error) {
	return Lease{}, errNotImplemented
}

// StartHaul turns an active claim lease into an occupied haul.
func (b *HaulClaimBoard) StartHaul(taskID, vehicleID string, tick int) error {
	return errNotImplemented
}

// Deliver closes a started haul and ends the task.
func (b *HaulClaimBoard) Deliver(taskID, vehicleID string, tick int) error {
	return errNotImplemented
}

// Abort releases a claimed or started task back to the claimable state.
func (b *HaulClaimBoard) Abort(taskID, vehicleID string, tick int) error {
	return errNotImplemented
}

// ExpireLeases releases every expired lease that was never started and
// reports the released task ids in ascending order.
func (b *HaulClaimBoard) ExpireLeases(tick int) []string {
	return nil
}

// LeaseOf reports the active lease of one task.
func (b *HaulClaimBoard) LeaseOf(taskID string) (Lease, bool) {
	return Lease{}, false
}

// TasksOf reports the tasks currently bound to one vehicle.
func (b *HaulClaimBoard) TasksOf(vehicleID string) ([]string, error) {
	return nil, errNotImplemented
}

// Snapshot serializes the task states, leases and request index.
func (b *HaulClaimBoard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the board state with the snapshot content.
func (b *HaulClaimBoard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the board states, active leases and action counters.
func (b *HaulClaimBoard) Stats() BoardStats {
	return BoardStats{}
}
