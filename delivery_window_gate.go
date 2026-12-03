package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidTask reports a blank task number.
	ErrInvalidTask = errors.New("DWG_TASK_INVALID: the task number is blank")
	// ErrInvalidWindow reports window bounds that are not usable: the opening
	// tick must be earlier than the closing tick and the grace must not be
	// negative.
	ErrInvalidWindow = errors.New("DWG_WINDOW_INVALID: the delivery window bounds are not usable")
	// ErrTaskExists reports a task number that already owns a delivery window.
	ErrTaskExists = errors.New("DWG_TASK_EXISTS: the task number already has a delivery window")
	// ErrTaskUnknown reports a task number that was never opened.
	ErrTaskUnknown = errors.New("DWG_TASK_UNKNOWN: the task number was never opened")
	// ErrTaskFinished reports a delivery attempt on a task that already ended.
	ErrTaskFinished = errors.New("DWG_TASK_FINISHED: the task already reached a final state")
	// ErrNotArrived reports an operation that needs an arrival record on a
	// task that has not arrived yet.
	ErrNotArrived = errors.New("DWG_NOT_ARRIVED: the task has no arrival record")
	// ErrInvalidCode reports a confirmation code binding with a blank field.
	ErrInvalidCode = errors.New("DWG_CODE_INVALID: the confirmation code binding is incomplete")
	// ErrCodeMismatch reports a code that is not bound to the task in question.
	ErrCodeMismatch = errors.New("DWG_CODE_MISMATCH: the confirmation code is not bound to this task")
	// ErrCodeUsed reports a redeemed code presented by a different task.
	ErrCodeUsed = errors.New("DWG_CODE_USED: the confirmation code was redeemed by another task")
	// ErrHaulUnknown reports a delivery point that is not the one bound to the
	// task.
	ErrHaulUnknown = errors.New("DWG_HAUL_UNKNOWN: the delivery point is not bound to this task")
	// ErrSealMismatch reports a cargo seal that differs from the bound seal.
	ErrSealMismatch = errors.New("DWG_SEAL_MISMATCH: the cargo seal does not match the bound seal")
	// ErrTooEarly reports a submission before the delivery window opened.
	ErrTooEarly = errors.New("DWG_TOO_EARLY: the delivery window has not opened")
	// ErrWindowClosed reports a submission after the window and its grace
	// segment are over.
	ErrWindowClosed = errors.New("DWG_WINDOW_CLOSED: the delivery window and its grace segment are over")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("DWG_SNAPSHOT_INVALID: the snapshot cannot be restored")
)

// DeliveryState is the outward state of one delivery task.
type DeliveryState string

// Delivery task states. A task starts scheduled, may wait for the window to
// open, becomes open, and ends delivered or failed.
const (
	DeliveryScheduled DeliveryState = "scheduled"
	DeliveryWaiting   DeliveryState = "waiting"
	DeliveryOpen      DeliveryState = "open"
	DeliveryDelivered DeliveryState = "delivered"
	DeliveryFailed    DeliveryState = "failed"
)

// DeliveryResult is the record of one successful delivery. A repeated
// submission of the same code returns the first record unchanged.
type DeliveryResult struct {
	TaskID        string
	Code          string
	HaulID        string
	Seal          string
	DeliveredTick int
	State         DeliveryState
}

// GateStats aggregates the counters of one delivery gate. Counters only grow
// and are carried across snapshot and restore.
type GateStats struct {
	Tasks     int
	Waiting   int
	Open      int
	Delivered int
	Failed    int
	Rejected  int
}

// taskWindow is the gate-private progress record of one delivery task.
type taskWindow struct {
	taskID      string
	openTick    int
	closeTick   int
	graceTicks  int
	arrivalTick int
	arrived     bool
	state       DeliveryState
	haulID      string
	seal        string
	hasBinding  bool
}

// dropCode is one one-time confirmation code and its binding to a task, a
// delivery point and a cargo seal.
type dropCode struct {
	code          string
	taskID        string
	haulID        string
	seal          string
	used          bool
	usedTask      string
	deliveredTick int
}

// DeliveryWindowGate manages logic-tick delivery windows, one-time
// confirmation codes and the delivery state of every task.
type DeliveryWindowGate struct {
	mu          sync.Mutex
	currentTick int
	tasks       map[string]*taskWindow
	codes       map[string]*dropCode
	stats       GateStats
}

// NewDeliveryWindowGate creates an empty delivery gate.
func NewDeliveryWindowGate() *DeliveryWindowGate {
	return &DeliveryWindowGate{}
}

// OpenTask opens the delivery window of a task. A task number is opened once;
// reopening it keeps the first window and is rejected.
func (g *DeliveryWindowGate) OpenTask(taskID string, openTick, closeTick, graceTicks int) error {
	return errNotImplemented
}

// AttachCode binds one confirmation code to a task, a delivery point and a
// cargo seal. Every code binding of a task must agree on the delivery point
// and the seal.
func (g *DeliveryWindowGate) AttachCode(taskID, code, haulID, seal string) error {
	return errNotImplemented
}

// Arrive records the tick at which a player reaches the delivery point.
func (g *DeliveryWindowGate) Arrive(taskID string, tick int) error {
	return errNotImplemented
}

// TickWindow advances the logical tick of the gate. Ticks never move backward
// and repeating the current tick changes nothing.
func (g *DeliveryWindowGate) TickWindow(tick int) {
}

// SubmitCode redeems a confirmation code for one task. A successful
// submission and the task transition happen together.
func (g *DeliveryWindowGate) SubmitCode(taskID, code string, tick int) (DeliveryResult, error) {
	return DeliveryResult{}, errNotImplemented
}

// DeliveryState reports the current state of one delivery task.
func (g *DeliveryWindowGate) DeliveryState(taskID string) (DeliveryState, error) {
	return "", errNotImplemented
}

// GraceLeft reports how many grace ticks remain for a task. Tasks that never
// arrived and tasks that already ended report zero.
func (g *DeliveryWindowGate) GraceLeft(taskID string) (int, error) {
	return 0, errNotImplemented
}

// FailTask moves an unfinished, arrived task to the failed state. Repeated
// calls are idempotent and a task without an arrival record is not failed.
func (g *DeliveryWindowGate) FailTask(taskID string) error {
	return errNotImplemented
}

// Snapshot serializes the windows, arrival records, code states and counters
// of the gate.
func (g *DeliveryWindowGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the gate state with snapshot content. Invalid data leaves
// the current state untouched.
func (g *DeliveryWindowGate) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the counters of the gate.
func (g *DeliveryWindowGate) Stats() GateStats {
	return GateStats{}
}
