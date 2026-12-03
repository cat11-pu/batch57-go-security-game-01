package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidPid reports a process number that cannot name a process.
	ErrInvalidPid = errors.New("invalid pid")
	// ErrSlipNotFound reports an unknown reap slip.
	ErrSlipNotFound = errors.New("reap slip not found")
	// ErrNotExited reports a reap attempt on a slip whose process is still
	// active.
	ErrNotExited = errors.New("process has not exited yet")
	// ErrAlreadyReaped reports a slip whose exit record was already collected.
	ErrAlreadyReaped = errors.New("process has already been reaped")
	// ErrOwnerMismatch reports a request whose user is not the slip owner.
	ErrOwnerMismatch = errors.New("slip owner mismatch")
	// ErrNamespaceMismatch reports a request from another owner namespace.
	ErrNamespaceMismatch = errors.New("slip owner namespace mismatch")
	// ErrInvalidSignal reports a signal number outside the accepted range.
	ErrInvalidSignal = errors.New("invalid signal number")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid pidfd signal snapshot")
)

// SlipStatus is the stage of one reap slip. A slip starts active, moves to
// exited-unreaped when its process exits, and ends reaped once the exit record
// was collected; a slip never moves backwards.
type SlipStatus string

const (
	// SlipActive is a slip whose process is still running and directly
	// accepts signals.
	SlipActive SlipStatus = "active"
	// SlipExitedUnreaped is a slip whose process has exited while the exit
	// record is still retained.
	SlipExitedUnreaped SlipStatus = "exited-unreaped"
	// SlipReaped is a slip whose exit record was already collected.
	SlipReaped SlipStatus = "reaped"
)

// Delivery outcomes. Every attempt is adjudicated against the slip status and
// lands in exactly one of these outcomes.
const (
	// DeliveryDelivered is an attempt that reached a live target.
	DeliveryDelivered = "delivered"
	// DeliveryExited is an attempt accepted by an exited but unreaped target.
	// It is recorded for the audit trail but has no effect on the target.
	DeliveryExited = "exited"
)

// Delivery is one signal attempt recorded on a slip, in the order it was
// adjudicated.
type Delivery struct {
	Pid   int
	Sig   int
	Group bool
	State string
	Seq   int
}

// AuditEvent is one delivery attempt rejected for cross-owner access.
type AuditEvent struct {
	Pid   int
	Sig   int
	Group bool
	UID   int
	NS    string
	Seq   int
}

// SlipRecord is the saved state of one reap slip.
type SlipRecord struct {
	Pid        int
	Status     SlipStatus
	Code       int
	OwnerUID   int
	OwnerNS    string
	Deliveries []Delivery
	Pending    int
}

// Snapshot is the whole saved state of one signal table: every slip with its
// deliveries and pending count, plus the audit trail.
type Snapshot struct {
	Slips  []SlipRecord
	Audits []AuditEvent
}

// Stats summarizes slips, deliveries and audit events held by one signal
// table.
type Stats struct {
	Slips          int
	Active         int
	ExitedUnreaped int
	Reaped         int
	Delivered      int
	Ineffective    int
	ThreadSends    int
	GroupSends     int
	Audits         int
}

type slipState struct {
	pid        int
	status     SlipStatus
	code       int
	ownerUID   int
	ownerNS    string
	deliveries []Delivery
}

// PidfdSignalState tracks one reap slip per process number and adjudicates
// every signal attempt against the slip status.
type PidfdSignalState struct {
	mu     sync.Mutex
	slips  map[int]*slipState
	audits []AuditEvent
}

// NewPidfdSignalState creates an empty signal table.
func NewPidfdSignalState() *PidfdSignalState {
	return &PidfdSignalState{}
}

// Open registers a process number with its owning user and namespace. The
// process number must be positive. Registering the same process again with the
// same owner is idempotent; registering it with another namespace or user is
// rejected and leaves the slip untouched.
func (s *PidfdSignalState) Open(pid, uid int, ns string) error {
	return errNotImplemented
}

// MarkExited moves an active slip to exited-unreaped and records the exit
// code. Repeated calls are idempotent and keep the first code.
func (s *PidfdSignalState) MarkExited(pid, code int) error {
	return errNotImplemented
}

// Reap collects the exit record of an exited-unreaped slip and moves it to
// reaped. An active slip cannot be reaped and a reaped slip cannot be reaped
// twice.
func (s *PidfdSignalState) Reap(pid int) error {
	return errNotImplemented
}

// Send adjudicates one signal attempt against the slip status and records it.
// The signal number must be within the accepted range. The owner namespace and
// user are checked against the registered owner; a rejected cross-owner
// attempt is appended to the audit trail.
func (s *PidfdSignalState) Send(pid, sig int, group bool, uid int, ns string) (Delivery, error) {
	return Delivery{}, errNotImplemented
}

// Deliveries returns the delivery records of one slip in the order they were
// adjudicated. The returned slice is a copy.
func (s *PidfdSignalState) Deliveries(pid int) []Delivery {
	return nil
}

// Status reports the stage of one slip.
func (s *PidfdSignalState) Status(pid int) (SlipStatus, bool) {
	return "", false
}

// CheckOwner verifies that the user and namespace match the registered owner
// of the slip.
func (s *PidfdSignalState) CheckOwner(pid, uid int, ns string) error {
	return errNotImplemented
}

// Pending reports how many delivery attempts of the slip are still awaiting
// adjudication. The second result is false for an unknown slip.
func (s *PidfdSignalState) Pending(pid int) (int, bool) {
	return 0, false
}

// AuditEvents returns the audit trail in the order events were appended. The
// returned slice is a copy.
func (s *PidfdSignalState) AuditEvents() []AuditEvent {
	return nil
}

// Snapshot serializes every slip with its status, exit code, delivery records
// and pending count, plus the audit trail.
func (s *PidfdSignalState) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the table with the snapshot content. A snapshot whose
// delivery records contradict the slip status, or whose counts do not match
// its records, is rejected and leaves the table untouched. Restoring the same
// snapshot twice is idempotent.
func (s *PidfdSignalState) Restore(snap Snapshot) error {
	return errNotImplemented
}

// Stats summarizes slips by stage, deliveries by outcome and direction, and
// audit events.
func (s *PidfdSignalState) Stats() Stats {
	return Stats{}
}
