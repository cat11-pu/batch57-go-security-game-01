package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrCheckpointUnknown reports an unregistered route name or a checkpoint
	// name that is not part of the route.
	ErrCheckpointUnknown = errors.New("RCT_CHECKPOINT_UNKNOWN: route or checkpoint is not registered")
	// ErrOutOfOrder reports a report that would skip the next checkpoint or a
	// departure from a checkpoint that was never reached.
	ErrOutOfOrder = errors.New("RCT_OUT_OF_ORDER: checkpoint reported out of sequence")
	// ErrAlreadyPassed reports a repeated report on a checkpoint that already
	// holds a pass receipt.
	ErrAlreadyPassed = errors.New("RCT_ALREADY_PASSED: checkpoint was already passed")
	// ErrHoldShort reports a hold that is shorter than the checkpoint
	// requirement.
	ErrHoldShort = errors.New("RCT_HOLD_SHORT: hold time is shorter than required")
	// ErrDeadline reports a report made after the route deadline.
	ErrDeadline = errors.New("RCT_DEADLINE: route deadline exceeded")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid route checkpoint snapshot")
)

// PassReceipt records one checkpoint pass: the moment it was accepted and how
// long the vehicle stayed at that checkpoint.
type PassReceipt struct {
	Checkpoint string
	PassedTick int64
	HeldTicks  int64
}

// RouteStats summarizes one route: sequence progress, remaining time, arrival
// reports and hold counts.
type RouteStats struct {
	Route          string
	OpenTick       int64
	DeadlineTick   int64
	Opened         bool
	Failed         bool
	Completed      bool
	Checkpoints    int
	Passed         int
	Remaining      int
	Arrivals       int
	HoldRequired   int64
	HoldRecorded   int64
	LastPassed     string
	LastPassedTick int64
}

// RouteCheckpointTrack keeps the ordered checkpoint sequence of one transport
// route together with its pass receipts and remaining time budget.
type RouteCheckpointTrack struct {
	totalTicks int64
}

// NewRouteCheckpointTrack creates a track whose route budget is totalTicks
// ticks counted from the moment the route opens.
func NewRouteCheckpointTrack(totalTicks int64) *RouteCheckpointTrack {
	return &RouteCheckpointTrack{totalTicks: totalTicks}
}

// OpenRoute fixes the checkpoint order and starts the remaining time budget.
func (t *RouteCheckpointTrack) OpenRoute(name string, tick int64) error {
	return errNotImplemented
}

// AddCheckpoint appends one checkpoint with its required hold duration to the
// route sequence.
func (t *RouteCheckpointTrack) AddCheckpoint(name string, holdTicks int64) error {
	return errNotImplemented
}

// ArriveCheckpoint records that the vehicle reached one checkpoint.
func (t *RouteCheckpointTrack) ArriveCheckpoint(name string, tick int64) error {
	return errNotImplemented
}

// HoldAt records additional stay ticks at one reached checkpoint.
func (t *RouteCheckpointTrack) HoldAt(name string, ticks int64) error {
	return errNotImplemented
}

// LeaveCheckpoint closes the stay at one checkpoint and creates its pass
// receipt when the hold requirement is met.
func (t *RouteCheckpointTrack) LeaveCheckpoint(name string, tick int64) error {
	return errNotImplemented
}

// PassedCount reports how many checkpoints already have a pass receipt.
func (t *RouteCheckpointTrack) PassedCount() int {
	return 0
}

// NextCheckpoint reports the checkpoint that must be passed next.
func (t *RouteCheckpointTrack) NextCheckpoint() (string, bool) {
	return "", false
}

// DeadlineLeft reports how many ticks remain at the given tick.
func (t *RouteCheckpointTrack) DeadlineLeft(tick int64) (int64, error) {
	return 0, errNotImplemented
}

// Snapshot serializes the route sequence, pass receipts and hold counts.
func (t *RouteCheckpointTrack) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the track state with the snapshot content.
func (t *RouteCheckpointTrack) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the route progress and hold counters.
func (t *RouteCheckpointTrack) Stats() RouteStats {
	return RouteStats{}
}
