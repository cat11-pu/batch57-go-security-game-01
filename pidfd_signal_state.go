package task

import (
	"errors"
	"sort"
	"sync"
)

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

// countPending returns the number of recorded attempts that landed on an
// exited target and therefore still await follow-up handling.
func countPending(deliveries []Delivery) int {
	pending := 0
	for _, delivery := range deliveries {
		if delivery.State == DeliveryExited {
			pending++
		}
	}
	return pending
}

// validStatus reports whether status is one of the known slip stages.
func validStatus(status SlipStatus) bool {
	switch status {
	case SlipActive, SlipExitedUnreaped, SlipReaped:
		return true
	default:
		return false
	}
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
	return &PidfdSignalState{slips: make(map[int]*slipState)}
}

// Open registers a process number with its owning user and namespace. The
// process number must be positive. Registering the same process again with the
// same owner is idempotent; registering it with another namespace or user is
// rejected and leaves the slip untouched.
func (s *PidfdSignalState) Open(pid, uid int, ns string) error {
	if pid <= 0 {
		return ErrInvalidPid
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	slip, ok := s.slips[pid]
	if !ok {
		s.slips[pid] = &slipState{
			pid:      pid,
			status:   SlipActive,
			ownerUID: uid,
			ownerNS:  ns,
		}
		return nil
	}
	if slip.ownerNS != ns {
		return ErrNamespaceMismatch
	}
	if slip.ownerUID != uid {
		return ErrOwnerMismatch
	}
	return nil
}

// MarkExited moves an active slip to exited-unreaped and records the exit
// code. Repeated calls are idempotent and keep the first code.
func (s *PidfdSignalState) MarkExited(pid, code int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	slip, ok := s.slips[pid]
	if !ok {
		return ErrSlipNotFound
	}
	switch slip.status {
	case SlipActive:
		slip.status = SlipExitedUnreaped
		slip.code = code
	case SlipExitedUnreaped:
		// Idempotent: the first exit code wins.
	case SlipReaped:
		// The exit was already recorded and collected; nothing moves
		// backwards, so repeated marking stays a no-op.
	}
	return nil
}

// Reap collects the exit record of an exited-unreaped slip and moves it to
// reaped. An active slip cannot be reaped and a reaped slip cannot be reaped
// twice.
func (s *PidfdSignalState) Reap(pid int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	slip, ok := s.slips[pid]
	if !ok {
		return ErrSlipNotFound
	}
	switch slip.status {
	case SlipActive:
		return ErrNotExited
	case SlipExitedUnreaped:
		slip.status = SlipReaped
		return nil
	default:
		return ErrAlreadyReaped
	}
}

// Send adjudicates one signal attempt against the slip status and records it.
// The signal number must be within the accepted range. The owner namespace and
// user are checked against the registered owner; a rejected cross-owner
// attempt is appended to the audit trail.
func (s *PidfdSignalState) Send(pid, sig int, group bool, uid int, ns string) (Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	slip, ok := s.slips[pid]
	if !ok {
		return Delivery{}, ErrSlipNotFound
	}
	if sig < 1 || sig > 64 {
		return Delivery{}, ErrInvalidSignal
	}
	if slip.ownerNS != ns {
		s.appendAudit(pid, sig, group, uid, ns)
		return Delivery{}, ErrNamespaceMismatch
	}
	if slip.ownerUID != uid {
		s.appendAudit(pid, sig, group, uid, ns)
		return Delivery{}, ErrOwnerMismatch
	}
	if slip.status == SlipReaped {
		return Delivery{}, ErrAlreadyReaped
	}

	delivery := Delivery{
		Pid:   pid,
		Sig:   sig,
		Group: group,
		Seq:   len(slip.deliveries) + 1,
	}
	if slip.status == SlipActive {
		delivery.State = DeliveryDelivered
	} else {
		delivery.State = DeliveryExited
	}
	slip.deliveries = append(slip.deliveries, delivery)
	return delivery, nil
}

// appendAudit records one rejected cross-owner attempt. Callers hold mu.
func (s *PidfdSignalState) appendAudit(pid, sig int, group bool, uid int, ns string) {
	s.audits = append(s.audits, AuditEvent{
		Pid:   pid,
		Sig:   sig,
		Group: group,
		UID:   uid,
		NS:    ns,
		Seq:   len(s.audits) + 1,
	})
}

// Deliveries returns the delivery records of one slip in the order they were
// adjudicated. The returned slice is a copy.
func (s *PidfdSignalState) Deliveries(pid int) []Delivery {
	s.mu.Lock()
	defer s.mu.Unlock()

	slip, ok := s.slips[pid]
	if !ok {
		return nil
	}
	out := make([]Delivery, len(slip.deliveries))
	copy(out, slip.deliveries)
	return out
}

// Status reports the stage of one slip.
func (s *PidfdSignalState) Status(pid int) (SlipStatus, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	slip, ok := s.slips[pid]
	if !ok {
		return "", false
	}
	return slip.status, true
}

// CheckOwner verifies that the user and namespace match the registered owner
// of the slip.
func (s *PidfdSignalState) CheckOwner(pid, uid int, ns string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	slip, ok := s.slips[pid]
	if !ok {
		return ErrSlipNotFound
	}
	if slip.ownerNS != ns {
		return ErrNamespaceMismatch
	}
	if slip.ownerUID != uid {
		return ErrOwnerMismatch
	}
	return nil
}

// Pending reports how many delivery attempts of the slip are still awaiting
// adjudication. The second result is false for an unknown slip.
func (s *PidfdSignalState) Pending(pid int) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	slip, ok := s.slips[pid]
	if !ok {
		return 0, false
	}
	return countPending(slip.deliveries), true
}

// AuditEvents returns the audit trail in the order events were appended. The
// returned slice is a copy.
func (s *PidfdSignalState) AuditEvents() []AuditEvent {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]AuditEvent, len(s.audits))
	copy(out, s.audits)
	return out
}

// Snapshot serializes every slip with its status, exit code, delivery records
// and pending count, plus the audit trail.
func (s *PidfdSignalState) Snapshot() (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	pids := make([]int, 0, len(s.slips))
	for pid := range s.slips {
		pids = append(pids, pid)
	}
	sort.Ints(pids)

	snap := Snapshot{
		Slips:  make([]SlipRecord, 0, len(pids)),
		Audits: make([]AuditEvent, len(s.audits)),
	}
	copy(snap.Audits, s.audits)
	for _, pid := range pids {
		slip := s.slips[pid]
		deliveries := make([]Delivery, len(slip.deliveries))
		copy(deliveries, slip.deliveries)
		snap.Slips = append(snap.Slips, SlipRecord{
			Pid:        slip.pid,
			Status:     slip.status,
			Code:       slip.code,
			OwnerUID:   slip.ownerUID,
			OwnerNS:    slip.ownerNS,
			Deliveries: deliveries,
			Pending:    countPending(deliveries),
		})
	}
	return snap, nil
}

// Restore replaces the table with the snapshot content. A snapshot whose
// delivery records contradict the slip status, or whose counts do not match
// its records, is rejected and leaves the table untouched. Restoring the same
// snapshot twice is idempotent.
func (s *PidfdSignalState) Restore(snap Snapshot) error {
	slips := make(map[int]*slipState, len(snap.Slips))
	audits := make([]AuditEvent, len(snap.Audits))
	copy(audits, snap.Audits)

	seen := make(map[int]struct{}, len(snap.Slips))
	for _, rec := range snap.Slips {
		if rec.Pid <= 0 {
			return ErrInvalidSnapshot
		}
		if _, duplicated := seen[rec.Pid]; duplicated {
			return ErrInvalidSnapshot
		}
		seen[rec.Pid] = struct{}{}

		if !validStatus(rec.Status) {
			return ErrInvalidSnapshot
		}
		if rec.Status == SlipActive && rec.Code != 0 {
			return ErrInvalidSnapshot
		}

		deliveries := make([]Delivery, len(rec.Deliveries))
		copy(deliveries, rec.Deliveries)
		ineffective := 0
		for index, delivery := range deliveries {
			if delivery.Pid != rec.Pid || delivery.Sig < 1 || delivery.Sig > 64 {
				return ErrInvalidSnapshot
			}
			if delivery.Seq != index+1 {
				return ErrInvalidSnapshot
			}
			switch delivery.State {
			case DeliveryDelivered:
			case DeliveryExited:
				ineffective++
				// An active slip never hosts an ineffective attempt;
				// exited-unreaped and reaped slips legitimately retain
				// records produced before the slip was collected.
				if rec.Status == SlipActive {
					return ErrInvalidSnapshot
				}
			default:
				return ErrInvalidSnapshot
			}
		}
		if rec.Pending != ineffective {
			return ErrInvalidSnapshot
		}

		slips[rec.Pid] = &slipState{
			pid:        rec.Pid,
			status:     rec.Status,
			code:       rec.Code,
			ownerUID:   rec.OwnerUID,
			ownerNS:    rec.OwnerNS,
			deliveries: deliveries,
		}
	}

	for index, event := range audits {
		if event.Seq != index+1 || event.Pid <= 0 || event.Sig < 1 || event.Sig > 64 {
			return ErrInvalidSnapshot
		}
	}

	s.mu.Lock()
	s.slips = slips
	s.audits = audits
	s.mu.Unlock()
	return nil
}

// Stats summarizes slips by stage, deliveries by outcome and direction, and
// audit events.
func (s *PidfdSignalState) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := Stats{
		Slips:  len(s.slips),
		Audits: len(s.audits),
	}
	for _, slip := range s.slips {
		switch slip.status {
		case SlipActive:
			stats.Active++
		case SlipExitedUnreaped:
			stats.ExitedUnreaped++
		case SlipReaped:
			stats.Reaped++
		}
		for _, delivery := range slip.deliveries {
			switch delivery.State {
			case DeliveryDelivered:
				stats.Delivered++
			case DeliveryExited:
				stats.Ineffective++
			}
			if delivery.Group {
				stats.GroupSends++
			} else {
				stats.ThreadSends++
			}
		}
	}
	return stats
}
