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
	// ErrInvalidFlags reports a blank identifier or malformed flag sets.
	ErrInvalidFlags = errors.New("invalid tutorial hint flags")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid tutorial hint snapshot")
)

// CurrentSnapshotVersion is the snapshot format version a trigger writes and
// reads.
const CurrentSnapshotVersion = 1

// StateFlags is a read-only player state snapshot. A flag name maps to true
// when the player currently carries that flag.
type StateFlags map[string]bool

// Verdict explains whether one hint may trigger for a state snapshot.
type Verdict struct {
	// Triggerable reports whether Evaluate would include the hint.
	Triggerable bool
	// MissingRequired lists the required flags absent from the snapshot.
	MissingRequired []string
	// HitForbidden lists the forbidden flags present in the snapshot.
	HitForbidden []string
	// Shown reports whether the hint has already been displayed.
	Shown bool
	// Once reports whether the hint is a one-shot hint.
	Once bool
}

// HintView is a detached copy of one registered hint.
type HintView struct {
	ID            string
	Required      []string
	Forbidden     []string
	Once          bool
	Shown         bool
	LastShownTick int64
	Sequence      int
}

// HintStats summarizes the registered hints.
type HintStats struct {
	Hints    int
	Shown    int
	Once     int
	MaxHints int
}

// TutorialHintTrigger registers tutorial hints together with their required
// and forbidden state flags and evaluates which hints may trigger for a state
// snapshot.
type TutorialHintTrigger struct {
	maxHints int
}

// NewTutorialHintTrigger creates a trigger that accepts at most maxHints
// registered hints.
func NewTutorialHintTrigger(maxHints int) *TutorialHintTrigger {
	return &TutorialHintTrigger{maxHints: maxHints}
}

// Register adds one hint with its required flags, forbidden flags and
// one-shot flag.
func (t *TutorialHintTrigger) Register(id string, required, forbidden []string, once bool) error {
	return errNotImplemented
}

// Evaluate returns the identifiers of the hints that may trigger for the
// given state snapshot, in registration order.
func (t *TutorialHintTrigger) Evaluate(state StateFlags) []string {
	return nil
}

// Explain reports why one hint would or would not trigger for the given state
// snapshot.
func (t *TutorialHintTrigger) Explain(id string, state StateFlags) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// MarkShown records that a hint has been displayed at the given logical tick.
func (t *TutorialHintTrigger) MarkShown(id string, tick int64) error {
	return errNotImplemented
}

// Reset clears the display record of a registered hint.
func (t *TutorialHintTrigger) Reset(id string) error {
	return errNotImplemented
}

// Shown reports whether a hint has been displayed.
func (t *TutorialHintTrigger) Shown(id string) (bool, error) {
	return false, errNotImplemented
}

// Hints returns a detached view of every registered hint in registration
// order.
func (t *TutorialHintTrigger) Hints() []HintView {
	return nil
}

// Snapshot serializes the registered hints and their display records.
func (t *TutorialHintTrigger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registered hints and display records with the
// snapshot content.
func (t *TutorialHintTrigger) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the registered hints by display and one-shot state.
func (t *TutorialHintTrigger) Stats() HintStats {
	return HintStats{}
}
