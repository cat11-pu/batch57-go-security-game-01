// Package task keeps the exit-status book of thread groups observed through
// pidfd handles. One slip belongs to a whole thread group rather than to a
// single thread: the leader leaving only makes the exit code available, the
// group can be reaped after every thread has exited, and the exit status is
// consumed at most once.
package task

import (
	"errors"
	"sort"
	"sync"
)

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
	// leader has not exited yet. A leader that has exited while sibling threads
	// keep running leaves the slip pending.
	SlipPending SlipStatus = "pending"
	// SlipReady is a slip whose leader and every thread have exited, so the
	// exit status may be consumed once.
	SlipReady SlipStatus = "ready"
	// SlipReaped is a slip whose exit status was already consumed.
	SlipReaped SlipStatus = "reaped"
)

const auditActionReapDenied = "reap-denied"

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

// groupSlip is the mutable state of one thread-group reap slip. All fields
// are guarded by PidfdReapBook.mu.
type groupSlip struct {
	pid           int
	tgid          int
	leaderTid     int
	active        map[int]struct{}
	registered    map[int]struct{}
	leaderExited  bool
	code          int
	status        SlipStatus
	copies        int
	exitedThreads int
	reapers       map[string]struct{}
}

// PidfdReapBook holds one reap slip per thread group.
type PidfdReapBook struct {
	mu        sync.Mutex
	groups    map[int]*groupSlip // keyed by the group pid exposed to callers
	tgidIndex map[int]int        // thread group id -> group key
	tidOwner  map[int]int        // registered thread tid -> group key
	audits    []AuditEvent
	denied    int
}

// NewPidfdReapBook creates an empty book.
func NewPidfdReapBook() *PidfdReapBook {
	return &PidfdReapBook{
		groups:    make(map[int]*groupSlip),
		tgidIndex: make(map[int]int),
		tidOwner:  make(map[int]int),
	}
}

// resolveLocked returns the slip addressed by pid. The primary key is the
// leader pid used by the public API; the thread group id is accepted as an
// alias because the leader tid equals the tgid in the usual case.
func (b *PidfdReapBook) resolveLocked(pid int) *groupSlip {
	if g, ok := b.groups[pid]; ok {
		return g
	}
	if key, ok := b.tgidIndex[pid]; ok {
		return b.groups[key]
	}
	return nil
}

func sortedIntSet(set map[int]struct{}) []int {
	out := make([]int, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Ints(out)
	return out
}

func sortedStringSet(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func (g *groupSlip) exitInfo() ExitInfo {
	return ExitInfo{
		Pid:           g.pid,
		Tgid:          g.tgid,
		Code:          g.code,
		ExitedThreads: g.exitedThreads,
		Reaped:        g.status == SlipReaped,
	}
}

// advanceReadyLocked flips the slip to ready only in the same critical section
// in which the last active thread leaves the set and the leader has already
// exited. Callers can therefore never observe a ready slip whose thread set
// is still non-empty.
func (g *groupSlip) advanceReadyLocked() {
	if g.status == SlipPending && g.leaderExited && len(g.active) == 0 {
		g.status = SlipReady
	}
}

// Open registers the thread pid in the group tgid. The first call for a group
// registers its leader, additional calls join further threads of the same
// group, and a thread is never registered twice.
func (b *PidfdReapBook) Open(pid, tgid int) error {
	if pid <= 0 || tgid <= 0 {
		return ErrInvalidPid
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.tidOwner[pid]; exists {
		return ErrInvalidPid
	}

	var g *groupSlip
	if key, ok := b.tgidIndex[tgid]; ok {
		g = b.groups[key]
	} else {
		g = &groupSlip{
			pid:        pid,
			tgid:       tgid,
			leaderTid:  pid,
			active:     map[int]struct{}{pid: {}},
			registered: map[int]struct{}{pid: {}},
			status:     SlipPending,
			reapers:    make(map[string]struct{}),
		}
		b.groups[pid] = g
		b.tgidIndex[tgid] = pid
	}

	g.active[pid] = struct{}{}
	g.registered[pid] = struct{}{}
	b.tidOwner[pid] = g.pid
	return nil
}

// ExitThread records the exit of the non-leader thread tid in the group pid.
// The thread is removed from the active set and counted separately from the
// leader exit; the slip stays pending until the whole group is gone.
func (b *PidfdReapBook) ExitThread(pid, tid, code int) error {
	if pid <= 0 {
		return ErrInvalidPid
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	g := b.resolveLocked(pid)
	if g == nil {
		return ErrSlipNotFound
	}
	if tid == g.leaderTid {
		return ErrThreadUnknown
	}
	if _, registered := g.registered[tid]; !registered {
		return ErrThreadUnknown
	}
	if _, running := g.active[tid]; !running {
		return nil
	}

	delete(g.active, tid)
	g.exitedThreads++
	_ = code
	g.advanceReadyLocked()
	return nil
}

// ExitLeader records the exit of the leader and keeps its exit code. The
// leader leaves the active set, but the slip only becomes ready once every
// other thread has exited as well.
func (b *PidfdReapBook) ExitLeader(pid, code int) error {
	if pid <= 0 {
		return ErrInvalidPid
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	g := b.resolveLocked(pid)
	if g == nil {
		return ErrSlipNotFound
	}

	if !g.leaderExited {
		g.leaderExited = true
		g.code = code
		delete(g.active, g.leaderTid)
	}
	g.advanceReadyLocked()
	return nil
}

// consumeLocked performs the one-time consumption of a ready slip. The caller
// holds b.mu and has verified the group has fully exited.
func (b *PidfdReapBook) consumeLocked(g *groupSlip) ExitInfo {
	g.status = SlipReaped
	g.copies++
	return g.exitInfo()
}

// reapGateLocked enforces the whole-group exit and single-consumption rules.
func (b *PidfdReapBook) reapGateLocked(g *groupSlip) (ExitInfo, error) {
	if g.status == SlipReaped {
		return ExitInfo{}, ErrAlreadyReaped
	}
	if !g.leaderExited || len(g.active) != 0 {
		return ExitInfo{}, ErrGroupAlive
	}
	return b.consumeLocked(g), nil
}

// Reap consumes the exit status of the group pid once the whole group has
// exited.
func (b *PidfdReapBook) Reap(pid int) (ExitInfo, error) {
	if pid <= 0 {
		return ExitInfo{}, ErrInvalidPid
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	g := b.resolveLocked(pid)
	if g == nil {
		return ExitInfo{}, ErrSlipNotFound
	}
	return b.reapGateLocked(g)
}

// ReapAs consumes the exit status on behalf of a registered reaper. An
// unregistered reaper is refused and audited without touching the slip.
func (b *PidfdReapBook) ReapAs(pid int, reaper string) (ExitInfo, error) {
	if pid <= 0 {
		return ExitInfo{}, ErrInvalidPid
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	g := b.resolveLocked(pid)
	if g == nil {
		return ExitInfo{}, ErrSlipNotFound
	}
	if g.status == SlipReaped {
		return ExitInfo{}, ErrAlreadyReaped
	}
	if _, allowed := g.reapers[reaper]; !allowed {
		b.audits = append(b.audits, AuditEvent{
			Pid:    g.pid,
			Reaper: reaper,
			Action: auditActionReapDenied,
		})
		b.denied++
		return ExitInfo{}, ErrReaperDenied
	}
	return b.reapGateLocked(g)
}

// AllowReaper registers one reaper for the slip of the group pid. Registering
// the same reaper repeatedly is a successful no-op.
func (b *PidfdReapBook) AllowReaper(pid int, reaper string) error {
	if pid <= 0 {
		return ErrInvalidPid
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	g := b.resolveLocked(pid)
	if g == nil {
		return ErrSlipNotFound
	}
	g.reapers[reaper] = struct{}{}
	return nil
}

// Peek reports the exit view of a group whose leader has exited without
// consuming anything. The exit code may be staged while sibling threads are
// still running; that does not make the slip reapable.
func (b *PidfdReapBook) Peek(pid int) (ExitInfo, bool, error) {
	if pid <= 0 {
		return ExitInfo{}, false, ErrInvalidPid
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	g := b.resolveLocked(pid)
	if g == nil {
		return ExitInfo{}, false, ErrSlipNotFound
	}
	if !g.leaderExited {
		return ExitInfo{}, false, nil
	}
	return g.exitInfo(), true, nil
}

// Threads lists the threads of the group pid that are still running, sorted
// by thread id.
func (b *PidfdReapBook) Threads(pid int) []int {
	if pid <= 0 {
		return []int{}
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	g := b.resolveLocked(pid)
	if g == nil {
		return []int{}
	}
	return sortedIntSet(g.active)
}

// Status reports the slip stage of the group pid.
func (b *PidfdReapBook) Status(pid int) (SlipStatus, bool) {
	if pid <= 0 {
		return SlipStatus(""), false
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	g := b.resolveLocked(pid)
	if g == nil {
		return SlipStatus(""), false
	}
	return g.status, true
}

// Copies reports how many times the exit status of the group pid was consumed.
func (b *PidfdReapBook) Copies(pid int) int {
	if pid <= 0 {
		return 0
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	g := b.resolveLocked(pid)
	if g == nil {
		return 0
	}
	return g.copies
}

// Snapshot serializes the thread sets, slip stages and exit codes of the book.
func (b *PidfdReapBook) Snapshot() (Snapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	keys := make([]int, 0, len(b.groups))
	for pid := range b.groups {
		keys = append(keys, pid)
	}
	sort.Ints(keys)

	groups := make([]GroupSnapshot, 0, len(keys))
	for _, key := range keys {
		g := b.groups[key]
		groups = append(groups, GroupSnapshot{
			Pid:           g.pid,
			Tgid:          g.tgid,
			Threads:       sortedIntSet(g.active),
			LeaderExited:  g.leaderExited,
			Code:          g.code,
			Status:        g.status,
			Copies:        g.copies,
			ExitedThreads: g.exitedThreads,
			Reapers:       sortedStringSet(g.reapers),
		})
	}
	return Snapshot{Groups: groups}, nil
}

// snapshotToSlip validates one saved group and rebuilds its mutable state.
func snapshotToSlip(saved GroupSnapshot) (*groupSlip, error) {
	if saved.Pid <= 0 || saved.Tgid <= 0 {
		return nil, ErrInvalidSnapshot
	}
	switch saved.Status {
	case SlipPending, SlipReady, SlipReaped:
	default:
		return nil, ErrInvalidSnapshot
	}
	if saved.Copies < 0 || saved.ExitedThreads < 0 {
		return nil, ErrInvalidSnapshot
	}

	active := make(map[int]struct{}, len(saved.Threads))
	for _, tid := range saved.Threads {
		if tid <= 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, duplicate := active[tid]; duplicate {
			return nil, ErrInvalidSnapshot
		}
		active[tid] = struct{}{}
	}

	g := &groupSlip{
		pid:           saved.Pid,
		tgid:          saved.Tgid,
		leaderTid:     saved.Pid,
		active:        active,
		registered:    make(map[int]struct{}, len(active)+1),
		leaderExited:  saved.LeaderExited,
		code:          saved.Code,
		status:        saved.Status,
		copies:        saved.Copies,
		exitedThreads: saved.ExitedThreads,
		reapers:       make(map[string]struct{}, len(saved.Reapers)),
	}
	for _, reaper := range saved.Reapers {
		g.reapers[reaper] = struct{}{}
	}
	for tid := range active {
		g.registered[tid] = struct{}{}
	}

	if saved.LeaderExited {
		if _, leaderStillActive := active[saved.Pid]; leaderStillActive {
			return nil, ErrInvalidSnapshot
		}
		g.registered[saved.Pid] = struct{}{}
	} else if _, leaderActive := active[saved.Pid]; !leaderActive {
		return nil, ErrInvalidSnapshot
	}

	switch saved.Status {
	case SlipPending:
		if len(active) == 0 {
			return nil, ErrInvalidSnapshot
		}
	case SlipReady:
		if !saved.LeaderExited || len(active) != 0 || saved.Copies != 0 {
			return nil, ErrInvalidSnapshot
		}
	case SlipReaped:
		if !saved.LeaderExited || len(active) != 0 || saved.Copies <= 0 {
			return nil, ErrInvalidSnapshot
		}
	}
	return g, nil
}

// Restore replaces the book state with the snapshot content. The whole
// snapshot is validated before any live state is touched, so a rejected
// snapshot leaves the book exactly as it was.
func (b *PidfdReapBook) Restore(s Snapshot) error {
	restored := make([]*groupSlip, 0, len(s.Groups))
	pidSeen := make(map[int]struct{}, len(s.Groups))
	tgidSeen := make(map[int]struct{}, len(s.Groups))
	tidOwnerSeen := make(map[int]int)

	for _, saved := range s.Groups {
		g, err := snapshotToSlip(saved)
		if err != nil {
			return err
		}
		if _, duplicate := pidSeen[g.pid]; duplicate {
			return ErrInvalidSnapshot
		}
		pidSeen[g.pid] = struct{}{}
		if _, duplicate := tgidSeen[g.tgid]; duplicate {
			return ErrInvalidSnapshot
		}
		tgidSeen[g.tgid] = struct{}{}
		for tid := range g.registered {
			if owner, exists := tidOwnerSeen[tid]; exists && owner != g.pid {
				return ErrInvalidSnapshot
			}
			tidOwnerSeen[tid] = g.pid
		}
		restored = append(restored, g)
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.groups = make(map[int]*groupSlip, len(restored))
	b.tgidIndex = make(map[int]int, len(restored))
	b.tidOwner = make(map[int]int)
	b.audits = nil
	b.denied = 0

	for _, g := range restored {
		b.groups[g.pid] = g
		b.tgidIndex[g.tgid] = g.pid
		for tid := range g.registered {
			b.tidOwner[tid] = g.pid
		}
	}
	return nil
}

// Stats summarizes groups, stages, thread exits and reaper registrations.
func (b *PidfdReapBook) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := Stats{Groups: len(b.groups), Denied: b.denied}
	for _, g := range b.groups {
		stats.Threads += len(g.active)
		stats.ExitedThreads += g.exitedThreads
		stats.Copies += g.copies
		stats.Reapers += len(g.reapers)
		switch g.status {
		case SlipPending:
			stats.Pending++
		case SlipReady:
			stats.Ready++
		case SlipReaped:
			stats.Reaped++
		}
	}
	return stats
}
