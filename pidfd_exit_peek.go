package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidPid reports a pid that cannot name an isolatable process.
	ErrInvalidPid = errors.New("invalid pid")
	// ErrSlipNotFound reports an unknown exit slip.
	ErrSlipNotFound = errors.New("exit slip not found")
	// ErrNotExited reports a slip whose process has not exited yet, or a reap
	// attempt on such a slip.
	ErrNotExited = errors.New("process has not exited yet")
	// ErrAlreadyReaped reports a slip whose exit record was already consumed.
	ErrAlreadyReaped = errors.New("exit status has already been reaped")
	// ErrCopyUnknown reports a blank, duplicate or unregistered copy name.
	ErrCopyUnknown = errors.New("unknown copy name")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid exit slip snapshot")
)

// SlipStatus is the stage of one exit slip. A slip starts Waiting, moves to
// Exited when its exit record arrives, and ends Reaped once the record was
// consumed.
type SlipStatus string

const (
	// Waiting is a slip whose process is still running.
	Waiting SlipStatus = "waiting"
	// Exited is a slip with a retained exit record that may be peeked and
	// reaped once.
	Exited SlipStatus = "exited"
	// Reaped is a slip whose exit record was already consumed.
	Reaped SlipStatus = "reaped"
)

// ExitInfo is the read-only view of one exit record.
type ExitInfo struct {
	Pid  int
	Code int
	Seq  int
}

// SlipRecord is the saved state of one exit slip.
type SlipRecord struct {
	Pid    int
	Status SlipStatus
	Code   int
	Seq    int
	Peeks  int
}

// Snapshot is the whole saved state of one peek table: the slips with their
// exit records, the copy names per slip, the total peek count and the last
// exit sequence handed out.
type Snapshot struct {
	Slips     []SlipRecord
	CopyTable map[int][]string
	Peeks     int
	NextSeq   int
}

// Stats summarizes the slips held by one peek table.
type Stats struct {
	Slips  int
	Active int
	Exited int
	Reaped int
	Peeks  int
	Copies int
}

// PidfdExitPeek holds one exit slip per observed process. Peeking reads the
// retained exit record without consuming it; reaping consumes it at most once
// and every copy name of a slip observes the same record.
type PidfdExitPeek struct {
}

// NewPidfdExitPeek creates an empty peek table.
func NewPidfdExitPeek() *PidfdExitPeek {
	return &PidfdExitPeek{}
}

// Open registers an exit slip for pid. Opening an already registered pid is
// a no-op that keeps the existing slip and its record.
func (p *PidfdExitPeek) Open(pid int) error {
	return errNotImplemented
}

// MarkExited writes the exit record of pid and makes its slip ready. The
// first exit code wins; later marks never overwrite it.
func (p *PidfdExitPeek) MarkExited(pid, code int) error {
	return errNotImplemented
}

// Peek reports the retained exit record of pid without consuming it.
func (p *PidfdExitPeek) Peek(pid int) (ExitInfo, bool, error) {
	return ExitInfo{}, false, errNotImplemented
}

// Reap consumes the retained exit record of pid once and reports it.
func (p *PidfdExitPeek) Reap(pid int) (ExitInfo, error) {
	return ExitInfo{}, errNotImplemented
}

// Dup registers one more copy name on the slip of pid.
func (p *PidfdExitPeek) Dup(pid int, copyName string) error {
	return errNotImplemented
}

// CloseCopy removes one copy name from the slip of pid without touching the
// slip or its exit record.
func (p *PidfdExitPeek) CloseCopy(pid int, copyName string) error {
	return errNotImplemented
}

// Status reports the slip stage of pid.
func (p *PidfdExitPeek) Status(pid int) (SlipStatus, bool) {
	return SlipStatus(""), false
}

// Copies reports how many copy names are registered on the slip of pid.
func (p *PidfdExitPeek) Copies(pid int) int {
	return 0
}

// Snapshot serializes the slips, exit records, copy table, peek count and
// exit sequence of the peek table.
func (p *PidfdExitPeek) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the peek table state with the snapshot content.
func (p *PidfdExitPeek) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes slips, stages, peeks and copy registrations.
func (p *PidfdExitPeek) Stats() Stats {
	return Stats{}
}
