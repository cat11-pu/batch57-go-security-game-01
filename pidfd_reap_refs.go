package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrSlipNotFound reports an unknown process slip, or a slip whose last
	// copy was closed and whose exit notification was therefore released.
	ErrSlipNotFound = errors.New("reap slip not found")
	// ErrOwnerMismatch reports an operation performed by a name that does not
	// hold the copy or the reap right required for that operation.
	ErrOwnerMismatch = errors.New("owner does not hold the required copy")
	// ErrAlreadyReaped reports a slip whose exit record was already consumed.
	ErrAlreadyReaped = errors.New("exit record has already been reaped")
	// ErrRefUnderflow reports a reference count that would drop below zero.
	ErrRefUnderflow = errors.New("reference count underflow")
	// ErrNotExited reports a reap attempt on a process that has not exited.
	ErrNotExited = errors.New("process has not exited yet")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid reap slip snapshot")
)

// AuditReapDenied is the action recorded when a reap attempt is refused
// because the caller does not own the slip.
const AuditReapDenied = "reap-denied"

// SlipStatus is the stage of one reap slip.
type SlipStatus string

const (
	// SlipOpen is a slip whose process has not exited yet.
	SlipOpen SlipStatus = "open"
	// SlipExited is a slip with an unconsumed exit record.
	SlipExited SlipStatus = "exited"
	// SlipReaped is a slip whose exit record has been consumed.
	SlipReaped SlipStatus = "reaped"
	// SlipReleased is a slip whose last copy was closed; its exit notification
	// is gone but the record stays as a tombstone so repeated closes remain
	// idempotent.
	SlipReleased SlipStatus = "released"
)

// ExitInfo is the read-only view of one retained exit record.
type ExitInfo struct {
	Pid  int
	Code int
	Seq  int
}

// AuditEvent is one refusal record written by a denied reap attempt.
type AuditEvent struct {
	Pid    int
	Owner  string
	Action string
	Refs   int
}

// SlipRecord is the saved state of one slip: its reference count, its copy
// holders, its stage and its exit record.
type SlipRecord struct {
	Pid    int
	Owner  string
	Refs   int
	Status SlipStatus
	Code   int
	Seq    int
	Copies []string
	Closed []string
}

// Snapshot is the whole saved state of one slip table.
type Snapshot struct {
	Slips   []SlipRecord
	NextSeq int
	Reaps   int
	Denied  int
}

// ReapStats summarizes the live slips of one table.
type ReapStats struct {
	Slips  int
	Open   int
	Exited int
	Reaped int
	Refs   int
	Reaps  int
	Denied int
}

// PidfdReapRefs keeps per-process reap slips whose exit notification lives
// until the last copy is closed. The reap right belongs to one owner and moves
// only through Transfer.
type PidfdReapRefs struct {
}

// NewPidfdReapRefs creates an empty slip table.
func NewPidfdReapRefs() *PidfdReapRefs {
	return &PidfdReapRefs{}
}

// Open creates the first copy of the slip for pid and gives owner the reap
// right.
func (r *PidfdReapRefs) Open(pid int, owner string) error {
	return errNotImplemented
}

// Dup adds an independent copy of the slip for owner and raises the reference
// count by one.
func (r *PidfdReapRefs) Dup(pid int, owner string) error {
	return errNotImplemented
}

// Transfer hands the reap right of the slip from one copy holder to another
// without changing the reference count.
func (r *PidfdReapRefs) Transfer(pid int, from, to string) error {
	return errNotImplemented
}

// Close closes one copy of the slip. The exit notification is released only
// when the last copy is closed.
func (r *PidfdReapRefs) Close(pid int, owner string) error {
	return errNotImplemented
}

// Peek reads the retained exit record without consuming it.
func (r *PidfdReapRefs) Peek(pid int, owner string) (ExitInfo, bool, error) {
	return ExitInfo{}, false, errNotImplemented
}

// Reap consumes the exit record once for the current owner.
func (r *PidfdReapRefs) Reap(pid int, owner string) (ExitInfo, error) {
	return ExitInfo{}, errNotImplemented
}

// Refs reports the reference count of one slip.
func (r *PidfdReapRefs) Refs(pid int) int {
	return 0
}

// Copies lists the copy holders of one slip.
func (r *PidfdReapRefs) Copies(pid int) []string {
	return nil
}

// Snapshot saves the reference counts, copy holders, stages and exit records
// of every slip.
func (r *PidfdReapRefs) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the whole slip table with the snapshot content.
func (r *PidfdReapRefs) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the live slips of the table.
func (r *PidfdReapRefs) Stats() ReapStats {
	return ReapStats{}
}

// MarkExit records the exit code of a process and makes its exit record
// readable. The sequence number is assigned once per exit.
func (r *PidfdReapRefs) MarkExit(pid, code int) error {
	return errNotImplemented
}

// AuditLog returns the refusal records written by denied reap attempts.
func (r *PidfdReapRefs) AuditLog() []AuditEvent {
	return nil
}
