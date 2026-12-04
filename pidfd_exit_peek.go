package task

import (
	"errors"
	"sort"
	"sync"
)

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
	mu      sync.Mutex
	slips   map[int]*slip
	peeks   int
	nextSeq int
}

// slip is the mutable state behind one exit slip.
type slip struct {
	pid    int
	status SlipStatus
	code   int
	seq    int
	peeks  int
	copies []string
}

// NewPidfdExitPeek creates an empty peek table.
func NewPidfdExitPeek() *PidfdExitPeek {
	return &PidfdExitPeek{slips: make(map[int]*slip)}
}

// Open registers an exit slip for pid. Opening an already registered pid is
// a no-op that keeps the existing slip and its record.
func (p *PidfdExitPeek) Open(pid int) error {
	if pid <= 0 {
		return ErrInvalidPid
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.slips[pid]; ok {
		return nil
	}
	p.nextSeq++
	p.slips[pid] = &slip{pid: pid, status: Waiting, seq: p.nextSeq}
	return nil
}

// MarkExited writes the exit record of pid and makes its slip ready. The
// first exit code wins; later marks never overwrite it.
func (p *PidfdExitPeek) MarkExited(pid, code int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.slips[pid]
	if !ok {
		return ErrSlipNotFound
	}
	if s.status != Waiting {
		return nil
	}
	s.code = code
	s.status = Exited
	return nil
}

// Peek reports the retained exit record of pid without consuming it.
func (p *PidfdExitPeek) Peek(pid int) (ExitInfo, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.slips[pid]
	if !ok {
		return ExitInfo{}, false, ErrSlipNotFound
	}
	switch s.status {
	case Waiting:
		return ExitInfo{}, false, ErrNotExited
	case Reaped:
		return ExitInfo{}, false, ErrAlreadyReaped
	}
	s.peeks++
	p.peeks++
	return ExitInfo{Pid: s.pid, Code: s.code, Seq: s.seq}, true, nil
}

// Reap consumes the retained exit record of pid once and reports it.
func (p *PidfdExitPeek) Reap(pid int) (ExitInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.slips[pid]
	if !ok {
		return ExitInfo{}, ErrSlipNotFound
	}
	switch s.status {
	case Waiting:
		return ExitInfo{}, ErrNotExited
	case Reaped:
		return ExitInfo{}, ErrAlreadyReaped
	}
	s.status = Reaped
	return ExitInfo{Pid: s.pid, Code: s.code, Seq: s.seq}, nil
}

// Dup registers one more copy name on the slip of pid.
func (p *PidfdExitPeek) Dup(pid int, copyName string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.slips[pid]
	if !ok {
		return ErrSlipNotFound
	}
	if copyName == "" {
		return ErrCopyUnknown
	}
	for _, name := range s.copies {
		if name == copyName {
			return ErrCopyUnknown
		}
	}
	s.copies = append(s.copies, copyName)
	return nil
}

// CloseCopy removes one copy name from the slip of pid without touching the
// slip or its exit record.
func (p *PidfdExitPeek) CloseCopy(pid int, copyName string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.slips[pid]
	if !ok {
		return ErrSlipNotFound
	}
	for i, name := range s.copies {
		if name == copyName {
			s.copies = append(s.copies[:i], s.copies[i+1:]...)
			return nil
		}
	}
	return ErrCopyUnknown
}

// Status reports the slip stage of pid.
func (p *PidfdExitPeek) Status(pid int) (SlipStatus, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.slips[pid]
	if !ok {
		return SlipStatus(""), false
	}
	return s.status, true
}

// Copies reports how many copy names are registered on the slip of pid.
func (p *PidfdExitPeek) Copies(pid int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.slips[pid]
	if !ok {
		return 0
	}
	return len(s.copies)
}

// Snapshot serializes the slips, exit records, copy table, peek count and
// exit sequence of the peek table.
func (p *PidfdExitPeek) Snapshot() (Snapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pids := make([]int, 0, len(p.slips))
	for pid := range p.slips {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	snap := Snapshot{
		Slips:   make([]SlipRecord, 0, len(pids)),
		Peeks:   p.peeks,
		NextSeq: p.nextSeq,
	}
	for _, pid := range pids {
		s := p.slips[pid]
		snap.Slips = append(snap.Slips, SlipRecord{
			Pid:    s.pid,
			Status: s.status,
			Code:   s.code,
			Seq:    s.seq,
			Peeks:  s.peeks,
		})
		if len(s.copies) > 0 {
			if snap.CopyTable == nil {
				snap.CopyTable = make(map[int][]string)
			}
			snap.CopyTable[pid] = append([]string(nil), s.copies...)
		}
	}
	return snap, nil
}

// Restore replaces the peek table state with the snapshot content.
func (p *PidfdExitPeek) Restore(s Snapshot) error {
	if s.Peeks < 0 || s.NextSeq < 0 {
		return ErrInvalidSnapshot
	}
	slips := make(map[int]*slip, len(s.Slips))
	for _, rec := range s.Slips {
		if rec.Pid <= 0 || rec.Seq <= 0 || rec.Peeks < 0 {
			return ErrInvalidSnapshot
		}
		switch rec.Status {
		case Waiting, Exited, Reaped:
		default:
			return ErrInvalidSnapshot
		}
		if _, dup := slips[rec.Pid]; dup {
			return ErrInvalidSnapshot
		}
		if rec.Seq > s.NextSeq {
			return ErrInvalidSnapshot
		}
		slips[rec.Pid] = &slip{
			pid:    rec.Pid,
			status: rec.Status,
			code:   rec.Code,
			seq:    rec.Seq,
			peeks:  rec.Peeks,
		}
	}
	for pid, names := range s.CopyTable {
		target, ok := slips[pid]
		if !ok {
			return ErrInvalidSnapshot
		}
		seen := make(map[string]struct{}, len(names))
		for _, name := range names {
			if name == "" {
				return ErrInvalidSnapshot
			}
			if _, dup := seen[name]; dup {
				return ErrInvalidSnapshot
			}
			seen[name] = struct{}{}
		}
		target.copies = append([]string(nil), names...)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slips = slips
	p.peeks = s.Peeks
	p.nextSeq = s.NextSeq
	return nil
}

// Stats summarizes slips, stages, peeks and copy registrations.
func (p *PidfdExitPeek) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := Stats{Slips: len(p.slips), Peeks: p.peeks}
	for _, s := range p.slips {
		switch s.status {
		case Exited:
			stats.Exited++
		case Reaped:
			stats.Reaped++
		}
		if s.status != Reaped {
			stats.Active++
		}
		stats.Copies += len(s.copies)
	}
	return stats
}
