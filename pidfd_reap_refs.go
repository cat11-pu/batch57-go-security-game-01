package task

import (
	"errors"
	"sort"
	"sync"
)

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
	mu      sync.Mutex
	slips   map[int]*reapSlip
	nextSeq int
	reaps   int
	denied  int
	audit   []AuditEvent
}

// reapSlip is the mutable state behind one slip. All fields are guarded by the
// owning PidfdReapRefs mutex.
type reapSlip struct {
	owner  string
	refs   int
	copies []string
	closed []string
	status SlipStatus
	code   int
	seq    int
}

func (s *reapSlip) hasCopy(owner string) bool {
	for _, name := range s.copies {
		if name == owner {
			return true
		}
	}
	return false
}

func (s *reapSlip) hasClosed(owner string) bool {
	for _, name := range s.closed {
		if name == owner {
			return true
		}
	}
	return false
}

func removeName(names []string, name string) []string {
	for i, candidate := range names {
		if candidate == name {
			return append(names[:i], names[i+1:]...)
		}
	}
	return names
}

func copyNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	return append([]string(nil), names...)
}

// NewPidfdReapRefs creates an empty slip table.
func NewPidfdReapRefs() *PidfdReapRefs {
	return &PidfdReapRefs{slips: make(map[int]*reapSlip)}
}

// Open creates the first copy of the slip for pid and gives owner the reap
// right.
func (r *PidfdReapRefs) Open(pid int, owner string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.slips[pid]; exists {
		return ErrSlipNotFound
	}
	if owner == "" {
		return ErrOwnerMismatch
	}
	r.slips[pid] = &reapSlip{
		owner:  owner,
		refs:   1,
		copies: []string{owner},
		status: SlipOpen,
	}
	return nil
}

// Dup adds an independent copy of the slip for owner and raises the reference
// count by one.
func (r *PidfdReapRefs) Dup(pid int, owner string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.slips[pid]
	if !ok || s.status == SlipReleased {
		return ErrSlipNotFound
	}
	if owner == "" || s.hasCopy(owner) {
		return ErrOwnerMismatch
	}
	// A holder that closed an old copy may receive a fresh one; forget the old
	// close so close idempotency applies to the new copy only.
	s.closed = removeName(s.closed, owner)
	s.copies = append(s.copies, owner)
	s.refs++
	return nil
}

// Transfer hands the reap right of the slip from one copy holder to another
// without changing the reference count.
func (r *PidfdReapRefs) Transfer(pid int, from, to string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.slips[pid]
	if !ok || s.status == SlipReleased {
		return ErrSlipNotFound
	}
	if from == "" || to == "" || s.owner != from || !s.hasCopy(from) || !s.hasCopy(to) {
		return ErrOwnerMismatch
	}
	s.owner = to
	return nil
}

// Close closes one copy of the slip. The exit notification is released only
// when the last copy is closed.
func (r *PidfdReapRefs) Close(pid int, owner string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.slips[pid]
	if !ok {
		return ErrSlipNotFound
	}
	if s.hasClosed(owner) {
		return nil
	}
	if s.status == SlipReleased {
		return ErrSlipNotFound
	}
	if !s.hasCopy(owner) {
		return ErrOwnerMismatch
	}
	if s.refs <= 0 {
		return ErrRefUnderflow
	}

	s.copies = removeName(s.copies, owner)
	s.closed = append(s.closed, owner)
	s.refs--
	if s.refs == 0 {
		// The last copy is gone: the exit notification is released. Keep the
		// tombstone so repeated closes by prior holders stay idempotent.
		s.status = SlipReleased
		s.code = 0
		s.seq = 0
	}
	return nil
}

// Peek reads the retained exit record without consuming it.
func (r *PidfdReapRefs) Peek(pid int, owner string) (ExitInfo, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.slips[pid]
	if !ok || s.status == SlipReleased {
		return ExitInfo{}, false, ErrSlipNotFound
	}
	if !s.hasCopy(owner) {
		return ExitInfo{}, false, ErrOwnerMismatch
	}
	switch s.status {
	case SlipExited, SlipReaped:
		return ExitInfo{Pid: pid, Code: s.code, Seq: s.seq}, true, nil
	default:
		return ExitInfo{}, false, nil
	}
}

// Reap consumes the exit record once for the current owner.
func (r *PidfdReapRefs) Reap(pid int, owner string) (ExitInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.slips[pid]
	if !ok || s.status == SlipReleased {
		return ExitInfo{}, ErrSlipNotFound
	}
	if s.owner != owner || !s.hasCopy(owner) {
		r.audit = append(r.audit, AuditEvent{
			Pid:    pid,
			Owner:  owner,
			Action: AuditReapDenied,
			Refs:   s.refs,
		})
		r.denied++
		return ExitInfo{}, ErrOwnerMismatch
	}
	switch s.status {
	case SlipOpen:
		return ExitInfo{}, ErrNotExited
	case SlipExited:
		s.status = SlipReaped
		r.reaps++
		return ExitInfo{Pid: pid, Code: s.code, Seq: s.seq}, nil
	case SlipReaped:
		return ExitInfo{}, ErrAlreadyReaped
	default:
		return ExitInfo{}, ErrSlipNotFound
	}
}

// Refs reports the reference count of one slip.
func (r *PidfdReapRefs) Refs(pid int) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.slips[pid]
	if !ok {
		return 0
	}
	return s.refs
}

// Copies lists the copy holders of one slip.
func (r *PidfdReapRefs) Copies(pid int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.slips[pid]
	if !ok || s.status == SlipReleased {
		return nil
	}
	return copyNames(s.copies)
}

// Snapshot saves the reference counts, copy holders, stages and exit records
// of every slip.
func (r *PidfdReapRefs) Snapshot() (Snapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	pids := make([]int, 0, len(r.slips))
	for pid := range r.slips {
		pids = append(pids, pid)
	}
	sort.Ints(pids)

	snap := Snapshot{
		Slips:   make([]SlipRecord, 0, len(pids)),
		NextSeq: r.nextSeq,
		Reaps:   r.reaps,
		Denied:  r.denied,
	}
	for _, pid := range pids {
		s := r.slips[pid]
		snap.Slips = append(snap.Slips, SlipRecord{
			Pid:    pid,
			Owner:  s.owner,
			Refs:   s.refs,
			Status: s.status,
			Code:   s.code,
			Seq:    s.seq,
			Copies: copyNames(s.copies),
			Closed: copyNames(s.closed),
		})
	}
	return snap, nil
}

// Restore replaces the whole slip table with the snapshot content.
func (r *PidfdReapRefs) Restore(s Snapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := validateSnapshot(s); err != nil {
		return err
	}

	slips := make(map[int]*reapSlip, len(s.Slips))
	for _, rec := range s.Slips {
		slips[rec.Pid] = &reapSlip{
			owner:  rec.Owner,
			refs:   rec.Refs,
			copies: copyNames(rec.Copies),
			closed: copyNames(rec.Closed),
			status: rec.Status,
			code:   rec.Code,
			seq:    rec.Seq,
		}
	}

	r.slips = slips
	r.nextSeq = s.NextSeq
	r.reaps = s.Reaps
	r.denied = s.Denied
	r.audit = nil
	return nil
}

// Stats summarizes the live slips of the table.
func (r *PidfdReapRefs) Stats() ReapStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := ReapStats{Reaps: r.reaps, Denied: r.denied}
	for _, s := range r.slips {
		if s.status == SlipReleased {
			continue
		}
		stats.Slips++
		stats.Refs += s.refs
		switch s.status {
		case SlipOpen:
			stats.Open++
		case SlipExited:
			stats.Exited++
		case SlipReaped:
			stats.Reaped++
		}
	}
	return stats
}

// MarkExit records the exit code of a process and makes its exit record
// readable. The sequence number is assigned once per exit.
func (r *PidfdReapRefs) MarkExit(pid, code int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	s, ok := r.slips[pid]
	if !ok || s.status == SlipReleased {
		return ErrSlipNotFound
	}
	if s.status == SlipOpen {
		r.nextSeq++
		s.status = SlipExited
		s.code = code
		s.seq = r.nextSeq
	}
	return nil
}

// AuditLog returns the refusal records written by denied reap attempts.
func (r *PidfdReapRefs) AuditLog() []AuditEvent {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.audit) == 0 {
		return nil
	}
	return append([]AuditEvent(nil), r.audit...)
}

func validateSnapshot(s Snapshot) error {
	if s.NextSeq < 0 || s.Reaps < 0 || s.Denied < 0 {
		return ErrInvalidSnapshot
	}

	seenPids := make(map[int]struct{}, len(s.Slips))
	for _, rec := range s.Slips {
		if rec.Refs < 0 || rec.Owner == "" {
			return ErrInvalidSnapshot
		}
		if _, seen := seenPids[rec.Pid]; seen {
			return ErrInvalidSnapshot
		}
		seenPids[rec.Pid] = struct{}{}
		if len(rec.Copies) != rec.Refs {
			return ErrInvalidSnapshot
		}
		if rec.Status == SlipReleased {
			if rec.Refs != 0 || len(rec.Copies) != 0 {
				return ErrInvalidSnapshot
			}
		} else if rec.Refs == 0 {
			return ErrInvalidSnapshot
		}

		seenCopies := make(map[string]struct{}, len(rec.Copies))
		for _, owner := range rec.Copies {
			if owner == "" {
				return ErrInvalidSnapshot
			}
			if _, duplicate := seenCopies[owner]; duplicate {
				return ErrInvalidSnapshot
			}
			seenCopies[owner] = struct{}{}
		}
		seenClosed := make(map[string]struct{}, len(rec.Closed))
		for _, owner := range rec.Closed {
			if owner == "" {
				return ErrInvalidSnapshot
			}
			if _, duplicate := seenClosed[owner]; duplicate {
				return ErrInvalidSnapshot
			}
			if _, alive := seenCopies[owner]; alive {
				return ErrInvalidSnapshot
			}
			seenClosed[owner] = struct{}{}
		}

		switch rec.Status {
		case SlipOpen, SlipExited, SlipReaped, SlipReleased:
		default:
			return ErrInvalidSnapshot
		}
	}
	return nil
}
