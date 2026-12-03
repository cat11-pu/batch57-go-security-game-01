package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported by the composition gate.
var (
	// ErrCompositionUnknown reports a composition number the gate never
	// issued.
	ErrCompositionUnknown = errors.New("composition number is unknown")
	// ErrCompositionClosed reports a composition number that already reached
	// a final state: committed or cancelled.
	ErrCompositionClosed = errors.New("composition number is closed")
	// ErrStaleComposition reports an unknown or voided composition number on
	// paths that treat both of them as stale.
	ErrStaleComposition = errors.New("composition number is stale")
	// ErrEmptyComposition reports a commit whose buffer is empty or holds
	// only whitespace.
	ErrEmptyComposition = errors.New("composition buffer is empty")
	// ErrEmptyOwner reports a blank owner passed to Begin.
	ErrEmptyOwner = errors.New("owner must not be empty")
	// ErrOwnerBusy is reserved for callers that query a busy owner; Begin
	// never returns it because a new Begin supersedes the previous
	// composition of the same owner.
	ErrOwnerBusy = errors.New("owner already holds a live composition")
	// ErrAlreadyCommitted is reserved for explicit re-commit requests; a
	// repeated commit returns the original receipt instead.
	ErrAlreadyCommitted = errors.New("composition is already committed")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid composition snapshot")
)

// Composition states. A composition starts composing and ends committed,
// cancelled or stale; final states never move back.
const (
	CompositionComposing = "composing"
	CompositionCommitted = "committed"
	CompositionCancelled = "cancelled"
	CompositionStale     = "stale"
)

// CompositionBuffer is the running text of one composition together with the
// owner it belongs to and its current state.
type CompositionBuffer struct {
	CompID int
	Owner  string
	Text   string
	State  string
}

// CommitReceipt is the immutable record produced by the first successful
// commit of one composition.
type CommitReceipt struct {
	CompID int
	Owner  string
	Text   string
	Seq    int
}

// Receipt is the value handed back by Commit and ReceiptOf.
type Receipt = CommitReceipt

// GateStats summarizes compositions by state and lists the landed receipts in
// ascending composition-number order.
type GateStats struct {
	Live      int
	Committed int
	Cancelled int
	Stale     int
	Landed    int
	Receipts  []Receipt
}

// ImeCompositionGate turns one in-progress input-method composition into at
// most one landed chat message.
type ImeCompositionGate struct{}

// NewImeCompositionGate creates an empty gate whose first composition number
// is 1.
func NewImeCompositionGate() *ImeCompositionGate {
	return &ImeCompositionGate{}
}

// Begin starts a composition for owner and returns its composition number.
// A blank owner is rejected. Starting again for the same owner supersedes the
// previous composition of that owner without reporting a busy error.
func (g *ImeCompositionGate) Begin(owner string) (int, error) {
	return 0, errNotImplemented
}

// Append adds one segment of text to a live composition. Unknown or voided
// numbers are stale, committed or cancelled numbers are closed, and an empty
// segment leaves the buffer unchanged.
func (g *ImeCompositionGate) Append(compID int, text string) error {
	return errNotImplemented
}

// Commit lands the buffered text of a composition once and returns its
// receipt. Repeating the call returns the original receipt; an empty or
// whitespace-only buffer is rejected.
func (g *ImeCompositionGate) Commit(compID int) (Receipt, error) {
	return Receipt{}, errNotImplemented
}

// Cancel closes a live composition so that it can never be committed.
func (g *ImeCompositionGate) Cancel(compID int) error {
	return errNotImplemented
}

// Pending reports the live composition of an owner, if any.
func (g *ImeCompositionGate) Pending(owner string) (int, bool) {
	return 0, false
}

// Buffer returns the current buffered text of a known composition.
func (g *ImeCompositionGate) Buffer(compID int) (string, error) {
	return "", errNotImplemented
}

// ReceiptOf returns the receipt of a committed composition without landing
// anything.
func (g *ImeCompositionGate) ReceiptOf(compID int) (Receipt, bool) {
	return Receipt{}, false
}

// NextID reports the next composition number that Begin will hand out.
func (g *ImeCompositionGate) NextID() int {
	return 0
}

// Snapshot serializes compositions, receipts and the composition-number
// watermark.
func (g *ImeCompositionGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the gate state with snapshot content. Invalid data is
// rejected without touching the current state.
func (g *ImeCompositionGate) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes compositions by state and lists landed receipts.
func (g *ImeCompositionGate) Stats() GateStats {
	return GateStats{}
}
