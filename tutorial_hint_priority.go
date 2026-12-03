package task

import "errors"

// errNotImplemented marks an entry point whose behaviour is still missing.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrHintUnknown reports an identifier that was never registered.
	ErrHintUnknown = errors.New("tutorial hint is not registered")
	// ErrHintExists reports a repeated registration of the same identifier.
	ErrHintExists = errors.New("tutorial hint is already registered")
	// ErrHintLimit reports a registration beyond the configured hint limit.
	ErrHintLimit = errors.New("tutorial hint limit reached")
	// ErrPriorityInvalid reports a priority outside the accepted range.
	ErrPriorityInvalid = errors.New("tutorial hint priority is out of range")
	// ErrHintNotPending reports a hint that is not waiting for display.
	ErrHintNotPending = errors.New("tutorial hint is not waiting for display")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid tutorial hint snapshot")
)

// Accepted priority range for Register.
const (
	minHintPriority = 0
	maxHintPriority = 100
)

// Hint states: a registered hint starts as a candidate, waits as pending, may
// hold the display as visible and ends closed.
const (
	hintStateCandidate = "candidate"
	hintStatePending   = "pending"
	hintStateVisible   = "visible"
	hintStateClosed    = "closed"
)

// HintStats summarizes the hint bookkeeping of one scheduler.
type HintStats struct {
	Registered int
	Pending    int
	Preempted  int
	Visible    int
	Closed     int
}

// TutorialHintPriority displays at most one tutorial hint at a time and
// schedules the waiting hints by priority and hint number.
type TutorialHintPriority struct {
	maxHints int
}

// NewTutorialHintPriority creates a scheduler that accepts at most maxHints
// registered hints.
func NewTutorialHintPriority(maxHints int) *TutorialHintPriority {
	return &TutorialHintPriority{maxHints: maxHints}
}

// Register adds one hint with its priority. The priority must stay within the
// accepted range.
func (t *TutorialHintPriority) Register(id string, priority int) error {
	return errNotImplemented
}

// Offer puts a registered hint forward for display. A strictly higher
// priority takes over the display; every other offer only joins the waiting
// set.
func (t *TutorialHintPriority) Offer(id string) error {
	return errNotImplemented
}

// Show starts displaying the first waiting hint when nothing is on screen.
func (t *TutorialHintPriority) Show() (string, error) {
	return "", errNotImplemented
}

// Visible reports the hint that is currently on screen.
func (t *TutorialHintPriority) Visible() (string, bool) {
	return "", false
}

// Close ends the display of the hint that is currently on screen and lets the
// first waiting hint take over.
func (t *TutorialHintPriority) Close(id string) error {
	return errNotImplemented
}

// Withdraw removes one waiting hint from the display schedule.
func (t *TutorialHintPriority) Withdraw(id string) error {
	return errNotImplemented
}

// Pending lists the hints that are waiting for display.
func (t *TutorialHintPriority) Pending() []string {
	return nil
}

// Preempted lists the waiting hints that came back after a preemption.
func (t *TutorialHintPriority) Preempted() []string {
	return nil
}

// Stats summarizes the hint bookkeeping.
func (t *TutorialHintPriority) Stats() HintStats {
	return HintStats{}
}

// Snapshot serializes the registration table, priorities, waiting order,
// current display and preemption marks.
func (t *TutorialHintPriority) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the scheduler state with the snapshot content.
func (t *TutorialHintPriority) Restore(data []byte) error {
	return errNotImplemented
}
