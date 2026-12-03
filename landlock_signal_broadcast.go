package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrProcessNotFound reports an unknown sender or target, a process number
	// that is not positive, a blank domain, or a process that already exited.
	ErrProcessNotFound = errors.New("process not found")
	// ErrScopeDenied reports a target the sender may not reach inside its
	// signal scope. Its message is also the deny reason carried by a receipt.
	ErrScopeDenied = errors.New("signal scope denied")
	// ErrBatchExists reports a batch number already used by a different
	// broadcast.
	ErrBatchExists = errors.New("broadcast batch already used")
	// ErrBatchUnknown reports a Collect for a batch number that was never used.
	ErrBatchUnknown = errors.New("broadcast batch unknown")
	// ErrTargetExited reports a target that left before its delivery turn. Its
	// message is also the reason carried by an exited receipt.
	ErrTargetExited = errors.New("target already exited")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid broadcast snapshot")
)

// Receipt states. Every target slot of a used batch ends in exactly one of
// them; the three counters of a report always add up to the target count.
const (
	ReceiptDelivered = "delivered"
	ReceiptDenied    = "denied"
	ReceiptExited    = "exited"
)

// Reasons carried by a receipt and by CheckTarget.
const (
	ReasonAllowed         = "allowed"
	ReasonScopeDenied     = "signal scope denied"
	ReasonTargetExited    = "target already exited"
	ReasonProcessNotFound = "process not found"
)

// ScopeLayer is one restriction layer attached to a process inside a signal
// domain. A process only reaches targets whose layers it also carries.
type ScopeLayer struct {
	Name string
}

// BroadcastReceipt is the per-target outcome of one broadcast. It keeps the
// verdict taken before delivery together with the final target state.
type BroadcastReceipt struct {
	Target  int
	Allowed bool
	State   string
	Reason  string
}

// BroadcastReport is the verdict set and delivery receipt of one batch. The
// receipts follow the order of the targets given to the broadcast.
type BroadcastReport struct {
	Batch     uint64
	From      int
	Signal    int
	Targets   []int
	Delivered int
	Denied    int
	Exited    int
	Receipts  []BroadcastReceipt
}

// BroadcastStats summarizes the live processes, used batch numbers and
// cumulative delivery counters of one scope.
type BroadcastStats struct {
	Processes int
	Batches   int
	Delivered int
	Denied    int
	Exited    int
}

// ProcessRecord is one process inside a snapshot.
type ProcessRecord struct {
	PID    int
	Domain string
	Layers []string
	Exited bool
}

// BatchRecord is one used batch number inside a snapshot.
type BatchRecord struct {
	Batch     uint64
	From      int
	Signal    int
	Targets   []int
	Receipts  []BroadcastReceipt
	Delivered int
	Denied    int
	Exited    int
}

// ScopeSnapshot is the serialized state of one broadcast scope: registered
// processes, used batch numbers with their verdict sets, and the cumulative
// delivery counters.
type ScopeSnapshot struct {
	Processes []ProcessRecord
	Batches   []BatchRecord
	Delivered int
	Denied    int
	Exited    int
}

// BroadcastSignalScope keeps signal domains, process scope layers and the
// per-batch broadcast verdict sets of one sandbox.
type BroadcastSignalScope struct {
}

// NewBroadcastSignalScope creates an empty scope.
func NewBroadcastSignalScope() *BroadcastSignalScope {
	return &BroadcastSignalScope{}
}

// CreateProcess registers one process under a signal domain.
func (s *BroadcastSignalScope) CreateProcess(pid int, domain string) error {
	return errNotImplemented
}

// Restrict adds restriction layers to one process; a process only reaches
// targets whose layers it also carries.
func (s *BroadcastSignalScope) Restrict(pid int, layers []ScopeLayer) error {
	return errNotImplemented
}

// Broadcast judges the whole target list first, then delivers each allowed
// target and returns the per-target receipt of the batch.
func (s *BroadcastSignalScope) Broadcast(from int, targets []int, sig int, batch uint64) (BroadcastReport, error) {
	return BroadcastReport{}, errNotImplemented
}

// Collect returns the stored verdict set and receipts of one used batch.
func (s *BroadcastSignalScope) Collect(batch uint64) (BroadcastReport, error) {
	return BroadcastReport{}, errNotImplemented
}

// CheckTarget reports whether from may signal to and why, without delivering.
func (s *BroadcastSignalScope) CheckTarget(from, to int) (bool, string) {
	return false, ""
}

// RemoveProcess marks one process as exited; later broadcasts classify it as
// exited instead of denying it.
func (s *BroadcastSignalScope) RemoveProcess(pid int) error {
	return errNotImplemented
}

// Pending reports how many targets of a batch still have no final receipt and
// whether the batch number was used at all.
func (s *BroadcastSignalScope) Pending(batch uint64) (int, bool) {
	return 0, false
}

// Snapshot serializes the processes, used batches, verdict sets and delivery
// counters of the scope.
func (s *BroadcastSignalScope) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the scope state with the snapshot content.
func (s *BroadcastSignalScope) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes live processes, used batches and delivery counters.
func (s *BroadcastSignalScope) Stats() BroadcastStats {
	return BroadcastStats{}
}
