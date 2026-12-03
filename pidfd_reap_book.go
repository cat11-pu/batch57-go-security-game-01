// Package task keeps the exit-status book of thread groups observed through
// pidfd handles. One slip belongs to a whole thread group rather than to a
// single thread: the leader leaving only makes the exit code available, the
// group can be reaped after every thread has exited, and the exit status is
// consumed at most once.
package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidPid reports a pid, thread id or group id that cannot exist.
	ErrInvalidPid = errors.New("invalid pid")
	// ErrSlipNotFound reports a pid without a registered reap slip.
	ErrSlipNotFound = errors.New("reap slip not found")
	// ErrThreadUnknown reports a thread that is not registered in the group.
	ErrThreadUnknown = errors.New("thread is not registered in the group")
	// ErrGroupAlive reports a reap attempt while the leader or any thread of
	// the group is still running.
	ErrGroupAlive = errors.New("thread group still has running threads")
	// ErrAlreadyReaped reports a slip whose exit status was already consumed.
	ErrAlreadyReaped = errors.New("exit status has already been reaped")
	// ErrReaperDenied reports a reaper that was not registered for the slip.
	ErrReaperDenied = errors.New("reaper is not registered for the slip")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid reap book snapshot")
)

// SlipStatus is the stage of one reap slip. A slip starts pending, becomes
// ready when the whole group has exited, and ends reaped.
type SlipStatus string

const (
	// SlipPending is a slip whose group still has an unexited thread, or whose
	// leader has not exited yet.
	SlipPending SlipStatus = "pending"
	// SlipReady is a slip whose leader and every thread have exited, so the
	// exit status may be consumed once.
	SlipReady SlipStatus = "ready"
	// SlipReaped is a slip whose exit status was already consumed.
	SlipReaped SlipStatus = "reaped"
)

// ExitInfo is the exit view of one thread group.
type ExitInfo struct {
	Pid           int
	Tgid          int
	Code          int
	ExitedThreads int
	Reaped        bool
}

// GroupSnapshot is the saved state of one thread group.
type GroupSnapshot struct {
	Pid           int
	Tgid          int
	Threads       []int
	LeaderExited  bool
	Code          int
	Status        SlipStatus
	Copies        int
	ExitedThreads int
	Reapers       []string
}

// Snapshot is the whole saved state of a book.
type Snapshot struct {
	Groups []GroupSnapshot
}

// Stats summarizes the slips held by one book.
type Stats struct {
	Groups        int
	Threads       int
	Pending       int
	Ready         int
	Reaped        int
	ExitedThreads int
	Copies        int
	Reapers       int
	Denied        int
}

// AuditEvent records one reaper that was refused for a slip.
type AuditEvent struct {
	Pid    int
	Reaper string
	Action string
}

// PidfdReapBook holds one reap slip per thread group.
type PidfdReapBook struct {
}

// NewPidfdReapBook creates an empty book.
func NewPidfdReapBook() *PidfdReapBook {
	return &PidfdReapBook{}
}

// Open registers the thread pid in the group tgid. The first call for a group
// registers its leader, additional calls join further threads of the same
// group, and a thread is never registered twice.
func (b *PidfdReapBook) Open(pid, tgid int) error {
	return errNotImplemented
}

// ExitThread records the exit of the non-leader thread tid in the group pid.
func (b *PidfdReapBook) ExitThread(pid, tid, code int) error {
	return errNotImplemented
}

// ExitLeader records the exit of the leader and keeps its exit code.
func (b *PidfdReapBook) ExitLeader(pid, code int) error {
	return errNotImplemented
}

// Reap consumes the exit status of the group pid once the whole group has
// exited.
func (b *PidfdReapBook) Reap(pid int) (ExitInfo, error) {
	return ExitInfo{}, errNotImplemented
}

// ReapAs consumes the exit status on behalf of a registered reaper.
func (b *PidfdReapBook) ReapAs(pid int, reaper string) (ExitInfo, error) {
	return ExitInfo{}, errNotImplemented
}

// AllowReaper registers one reaper for the slip of the group pid.
func (b *PidfdReapBook) AllowReaper(pid int, reaper string) error {
	return errNotImplemented
}

// Peek reports the exit view of a group whose leader has exited without
// consuming anything.
func (b *PidfdReapBook) Peek(pid int) (ExitInfo, bool, error) {
	return ExitInfo{}, false, errNotImplemented
}

// Threads lists the threads of the group pid that are still running.
func (b *PidfdReapBook) Threads(pid int) []int {
	return nil
}

// Status reports the slip stage of the group pid.
func (b *PidfdReapBook) Status(pid int) (SlipStatus, bool) {
	return SlipStatus(""), false
}

// Copies reports how many times the exit status of the group pid was consumed.
func (b *PidfdReapBook) Copies(pid int) int {
	return 0
}

// Snapshot serializes the thread sets, slip stages and exit codes of the book.
func (b *PidfdReapBook) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the book state with the snapshot content.
func (b *PidfdReapBook) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes groups, stages, thread exits and reaper registrations.
func (b *PidfdReapBook) Stats() Stats {
	return Stats{}
}
