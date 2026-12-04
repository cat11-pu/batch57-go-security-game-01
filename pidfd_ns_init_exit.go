package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	errDuplicateNamespace = errors.New("namespace already registered")
	errDuplicateProcess   = errors.New("process already registered")
)

var (
	// ErrNamespaceNotFound reports an operation on a namespace name that was
	// never registered, or a child whose parent namespace is unknown.
	ErrNamespaceNotFound = errors.New("namespace not found")
	// ErrProcessNotFound reports a process number that is not registered.
	ErrProcessNotFound = errors.New("process not found")
	// ErrNotInit reports an init-only operation performed by another process,
	// or a second init mark inside one namespace.
	ErrNotInit = errors.New("process is not the namespace init")
	// ErrNotDirectChild reports a reap attempt by a process that is neither the
	// direct parent of the target nor the init ticket of its terminal set.
	ErrNotDirectChild = errors.New("reaper is not the direct parent or the init ticket")
	// ErrAlreadyReaped reports an exit record that was already delivered.
	ErrAlreadyReaped = errors.New("exit record has already been reaped")
	// ErrNotExited reports a reap attempt before a process has an exit record.
	ErrNotExited = errors.New("process has not exited")
	// ErrInvalidSnapshot reports snapshot content whose terminal set or order
	// does not match the namespace hierarchy.
	ErrInvalidSnapshot = errors.New("invalid namespace exit snapshot")
)

// NSState is the stage of one pid namespace.
type NSState string

const (
	// NSRunning is a namespace whose processes still run normally.
	NSRunning NSState = "running"
	// NSTerminating is a namespace whose init has exited and whose records are
	// being delivered.
	NSTerminating NSState = "terminating"
	// NSTerminated is a namespace whose init ticket collected the whole
	// terminal set.
	NSTerminated NSState = "terminated"
)

// SlipStatus is the stage of one reap slip.
type SlipStatus string

const (
	// SlipPending is a slip whose process has not exited yet.
	SlipPending SlipStatus = "pending"
	// SlipReady is a slip whose exit record waits to be taken.
	SlipReady SlipStatus = "ready"
	// SlipReaped is a slip whose exit record was already delivered.
	SlipReaped SlipStatus = "reaped"
)

// ExitInfo is one process exit record as delivered by a reap.
type ExitInfo struct {
	Pid  int
	Code int
	NS   string
}

// CascadeReport is the ordered terminal set produced by one init exit.
type CascadeReport struct {
	NS      string
	Init    int
	Records []ExitInfo
	Total   int
}

// NamespaceRecord is the saved state of one namespace.
type NamespaceRecord struct {
	Name   string
	Parent string
	State  NSState
}

// ProcessRecord is the saved state of one process slip.
type ProcessRecord struct {
	Pid    int
	NS     string
	Parent int
	Init   bool
	Slip   SlipStatus
	Code   int
}

// CascadeRecord is one saved terminal set with its fixed delivery order.
type CascadeRecord struct {
	NS    string
	Init  int
	Order []int
}

// Snapshot is the whole saved state of one exit table.
type Snapshot struct {
	Namespaces []NamespaceRecord
	Processes  []ProcessRecord
	Cascades   []CascadeRecord
}

// Stats summarizes the namespaces, slips and refusals held by one table.
type Stats struct {
	Namespaces int
	Processes  int
	Pending    int
	Ready      int
	Reaped     int
	Denied     int
	Cascades   int
}

type pidNamespace struct {
	name    string
	parent  string
	state   NSState
	initPID int
	hasInit bool
}

type pidSlip struct {
	pid    int
	ns     string
	parent int
	init   bool
	slip   SlipStatus
	code   int
}

type terminalSet struct {
	ns    string
	init  int
	order []int
}

// PidfdNsInitExit keeps the pid namespace hierarchy, the per-process reap
// slips and the terminal sets raised when a namespace init exits.
type PidfdNsInitExit struct {
	mu sync.RWMutex

	namespaces map[string]*pidNamespace
	processes  map[int]*pidSlip
	cascades   []*terminalSet
	nsOrder    []string
	pidOrder   []int
	denied     int
}

// NewPidfdNsInitExit creates an empty exit table.
func NewPidfdNsInitExit() *PidfdNsInitExit {
	p := &PidfdNsInitExit{}
	p.initLocked()
	return p
}

// AddNamespace registers one namespace under an already registered parent.
// An empty parent registers a root namespace.
func (p *PidfdNsInitExit) AddNamespace(ns, parent string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initLocked()

	if _, ok := p.namespaces[ns]; ok {
		return errDuplicateNamespace
	}
	if parent != "" {
		if _, ok := p.namespaces[parent]; !ok {
			return ErrNamespaceNotFound
		}
	}
	p.namespaces[ns] = &pidNamespace{
		name:   ns,
		parent: parent,
		state:  NSRunning,
	}
	p.nsOrder = append(p.nsOrder, ns)
	return nil
}

// AddProcess registers one process inside an already registered namespace.
func (p *PidfdNsInitExit) AddProcess(pid int, ns string, parent int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initLocked()

	if _, ok := p.namespaces[ns]; !ok {
		return ErrNamespaceNotFound
	}
	if _, ok := p.processes[pid]; ok {
		return errDuplicateProcess
	}
	p.processes[pid] = &pidSlip{
		pid:    pid,
		ns:     ns,
		parent: parent,
		slip:   SlipPending,
	}
	p.pidOrder = append(p.pidOrder, pid)
	return nil
}

// MarkInit marks one registered process as the init of its namespace.
func (p *PidfdNsInitExit) MarkInit(pid int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initLocked()

	proc, ok := p.processes[pid]
	if !ok {
		return ErrProcessNotFound
	}
	ns := p.namespaces[proc.ns]
	if ns.hasInit {
		return ErrNotInit
	}
	proc.init = true
	ns.initPID = pid
	ns.hasInit = true
	return nil
}

// ExitInit terminates the namespace subtree of the given init and returns the
// ordered terminal set.
func (p *PidfdNsInitExit) ExitInit(pid int) (CascadeReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initLocked()

	proc, ok := p.processes[pid]
	if !ok {
		return CascadeReport{}, ErrProcessNotFound
	}
	ns := p.namespaces[proc.ns]
	if !proc.init || !ns.hasInit || ns.initPID != pid || ns.state != NSRunning {
		return CascadeReport{}, ErrNotInit
	}

	subtree := p.descendantsLocked(ns.name)
	for name := range subtree {
		child := p.namespaces[name]
		if child.state == NSRunning {
			child.state = NSTerminating
		}
	}

	order := p.terminalOrderLocked(ns.name)
	records := make([]ExitInfo, 0, len(order))
	for _, recordPID := range order {
		record := p.processes[recordPID]
		if record.slip == SlipPending {
			record.slip = SlipReady
			record.code = recordPID
		}
		records = append(records, ExitInfo{
			Pid:  record.pid,
			Code: record.code,
			NS:   record.ns,
		})
	}

	cascade := &terminalSet{
		ns:    ns.name,
		init:  pid,
		order: append([]int(nil), order...),
	}
	p.cascades = append(p.cascades, cascade)

	return CascadeReport{
		NS:      ns.name,
		Init:    pid,
		Records: records,
		Total:   len(records),
	}, nil
}

// Reap delivers one exit record to its direct parent or, for the init ticket,
// to the whole terminal set.
func (p *PidfdNsInitExit) Reap(pid int, reaper int) (ExitInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.initLocked()

	proc, ok := p.processes[pid]
	if !ok {
		return ExitInfo{}, ErrProcessNotFound
	}
	if proc.slip == SlipReaped {
		return ExitInfo{}, ErrAlreadyReaped
	}
	if _, ok := p.processes[reaper]; !ok {
		return ExitInfo{}, ErrProcessNotFound
	}
	if proc.slip != SlipReady {
		return ExitInfo{}, ErrNotExited
	}

	info := ExitInfo{Pid: proc.pid, Code: proc.code, NS: proc.ns}
	if ticket := p.ticketForLocked(pid, reaper); ticket != nil {
		p.collectTicketLocked(ticket)
		return info, nil
	}
	if proc.parent != reaper {
		p.denied++
		return ExitInfo{}, ErrNotDirectChild
	}

	proc.slip = SlipReaped
	return info, nil
}

// Pending lists the processes of one namespace whose record was not taken.
func (p *PidfdNsInitExit) Pending(ns string) []int {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if _, ok := p.namespaces[ns]; !ok {
		return nil
	}
	pending := make([]int, 0, len(p.pidOrder))
	for _, pid := range p.pidOrder {
		proc := p.processes[pid]
		if proc.ns == ns && proc.slip != SlipReaped {
			pending = append(pending, pid)
		}
	}
	sort.Ints(pending)
	return pending
}

// Status reports the slip stage of one process.
func (p *PidfdNsInitExit) Status(pid int) (SlipStatus, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	proc, ok := p.processes[pid]
	if !ok {
		return SlipStatus(""), false
	}
	return proc.slip, true
}

// Order reports the fixed delivery order of one namespace terminal set.
func (p *PidfdNsInitExit) Order(ns string) []int {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if _, ok := p.namespaces[ns]; !ok {
		return nil
	}
	for i := len(p.cascades) - 1; i >= 0; i-- {
		cascade := p.cascades[i]
		if cascade.ns == ns {
			return append([]int(nil), cascade.order...)
		}
	}

	for i := len(p.cascades) - 1; i >= 0; i-- {
		cascade := p.cascades[i]
		if !p.descendantsLocked(cascade.ns)[ns] {
			continue
		}
		order := make([]int, 0, len(cascade.order))
		for _, pid := range cascade.order {
			if p.processes[pid].ns == ns {
				order = append(order, pid)
			}
		}
		return order
	}
	return nil
}

// Snapshot saves the terminal sets, delivery orders and slip stages.
func (p *PidfdNsInitExit) Snapshot() Snapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()

	snapshot := Snapshot{
		Namespaces: make([]NamespaceRecord, 0, len(p.namespaces)),
		Processes:  make([]ProcessRecord, 0, len(p.processes)),
		Cascades:   make([]CascadeRecord, 0, len(p.cascades)),
	}
	for _, name := range p.nsOrder {
		ns := p.namespaces[name]
		snapshot.Namespaces = append(snapshot.Namespaces, NamespaceRecord{
			Name:   ns.name,
			Parent: ns.parent,
			State:  ns.state,
		})
	}
	for _, pid := range p.pidOrder {
		proc := p.processes[pid]
		snapshot.Processes = append(snapshot.Processes, ProcessRecord{
			Pid:    proc.pid,
			NS:     proc.ns,
			Parent: proc.parent,
			Init:   proc.init,
			Slip:   proc.slip,
			Code:   proc.code,
		})
	}
	for _, cascade := range p.cascades {
		snapshot.Cascades = append(snapshot.Cascades, CascadeRecord{
			NS:    cascade.ns,
			Init:  cascade.init,
			Order: append([]int(nil), cascade.order...),
		})
	}
	return snapshot
}

// Restore replaces the whole exit table with the snapshot content.
func (p *PidfdNsInitExit) Restore(s Snapshot) error {
	next, err := tableFromSnapshot(s)
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.namespaces = next.namespaces
	p.processes = next.processes
	p.cascades = next.cascades
	p.nsOrder = next.nsOrder
	p.pidOrder = next.pidOrder
	p.denied = 0
	return nil
}

// Stats summarizes namespaces, slips and refusals.
func (p *PidfdNsInitExit) Stats() Stats {
	p.mu.RLock()
	defer p.mu.RUnlock()

	stats := Stats{
		Namespaces: len(p.namespaces),
		Processes:  len(p.processes),
		Denied:     p.denied,
		Cascades:   len(p.cascades),
	}
	for _, proc := range p.processes {
		switch proc.slip {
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

func (p *PidfdNsInitExit) initLocked() {
	if p.namespaces == nil {
		p.namespaces = make(map[string]*pidNamespace)
	}
	if p.processes == nil {
		p.processes = make(map[int]*pidSlip)
	}
}

func (p *PidfdNsInitExit) descendantsLocked(root string) map[string]bool {
	set := map[string]bool{root: true}
	for changed := true; changed; {
		changed = false
		for name, ns := range p.namespaces {
			if set[name] || ns.parent == "" || !set[ns.parent] {
				continue
			}
			set[name] = true
			changed = true
		}
	}
	return set
}

func (p *PidfdNsInitExit) namespaceDepthLocked(name string) int {
	depth := 0
	seen := make(map[string]bool)
	for name != "" && !seen[name] {
		seen[name] = true
		ns, ok := p.namespaces[name]
		if !ok {
			break
		}
		name = ns.parent
		if name != "" {
			depth++
		}
	}
	return depth
}

func (p *PidfdNsInitExit) processDepthLocked(pid int) int {
	depth := 0
	seen := map[int]bool{pid: true}
	proc := p.processes[pid]
	for proc != nil && proc.parent != 0 && !seen[proc.parent] {
		parent, ok := p.processes[proc.parent]
		if !ok {
			break
		}
		seen[parent.pid] = true
		depth++
		proc = parent
	}
	return depth
}

func (p *PidfdNsInitExit) terminalOrderLocked(root string) []int {
	subtree := p.descendantsLocked(root)
	order := make([]int, 0, len(p.processes))
	for _, pid := range p.pidOrder {
		if subtree[p.processes[pid].ns] {
			order = append(order, pid)
		}
	}

	namespaceDepth := make(map[string]int, len(subtree))
	for name := range subtree {
		namespaceDepth[name] = p.namespaceDepthLocked(name)
	}
	processDepth := make(map[int]int, len(order))
	for _, pid := range order {
		processDepth[pid] = p.processDepthLocked(pid)
	}

	sort.Slice(order, func(i, j int) bool {
		left := p.processes[order[i]]
		right := p.processes[order[j]]
		if namespaceDepth[left.ns] != namespaceDepth[right.ns] {
			return namespaceDepth[left.ns] > namespaceDepth[right.ns]
		}
		if processDepth[left.pid] != processDepth[right.pid] {
			return processDepth[left.pid] > processDepth[right.pid]
		}
		return left.pid < right.pid
	})
	return order
}

func (p *PidfdNsInitExit) ticketForLocked(pid, reaper int) *terminalSet {
	for i := len(p.cascades) - 1; i >= 0; i-- {
		cascade := p.cascades[i]
		if cascade.init != reaper {
			continue
		}
		for _, recordPID := range cascade.order {
			if recordPID == pid {
				return cascade
			}
		}
	}
	return nil
}

func (p *PidfdNsInitExit) collectTicketLocked(cascade *terminalSet) {
	for _, pid := range cascade.order {
		proc := p.processes[pid]
		if proc != nil && proc.slip == SlipReady {
			proc.slip = SlipReaped
		}
	}
	for name := range p.descendantsLocked(cascade.ns) {
		p.namespaces[name].state = NSTerminated
	}
}

func tableFromSnapshot(s Snapshot) (*PidfdNsInitExit, error) {
	next := NewPidfdNsInitExit()
	for _, record := range s.Namespaces {
		if _, ok := next.namespaces[record.Name]; ok {
			return nil, ErrInvalidSnapshot
		}
		switch record.State {
		case NSRunning, NSTerminating, NSTerminated:
		default:
			return nil, ErrInvalidSnapshot
		}
		next.namespaces[record.Name] = &pidNamespace{
			name:   record.Name,
			parent: record.Parent,
			state:  record.State,
		}
		next.nsOrder = append(next.nsOrder, record.Name)
	}

	if err := validNamespaceTree(next.namespaces); err != nil {
		return nil, err
	}

	for _, record := range s.Processes {
		if _, ok := next.processes[record.Pid]; ok {
			return nil, ErrInvalidSnapshot
		}
		ns, ok := next.namespaces[record.NS]
		if !ok {
			return nil, ErrInvalidSnapshot
		}
		switch record.Slip {
		case SlipPending, SlipReady, SlipReaped:
		default:
			return nil, ErrInvalidSnapshot
		}
		if record.Init {
			if ns.hasInit {
				return nil, ErrInvalidSnapshot
			}
			ns.hasInit = true
			ns.initPID = record.Pid
		}
		next.processes[record.Pid] = &pidSlip{
			pid:    record.Pid,
			ns:     record.NS,
			parent: record.Parent,
			init:   record.Init,
			slip:   record.Slip,
			code:   record.Code,
		}
		next.pidOrder = append(next.pidOrder, record.Pid)
	}

	if err := validProcessTree(next.processes); err != nil {
		return nil, err
	}

	coveredNamespaces := make(map[string]bool)
	coveredProcesses := make(map[int]bool)
	seenCascades := make(map[string]bool)
	for _, record := range s.Cascades {
		if seenCascades[record.NS] {
			return nil, ErrInvalidSnapshot
		}
		seenCascades[record.NS] = true

		ns, ok := next.namespaces[record.NS]
		if !ok || !ns.hasInit || ns.initPID != record.Init {
			return nil, ErrInvalidSnapshot
		}
		expected := next.terminalOrderLocked(record.NS)
		if len(expected) != len(record.Order) {
			return nil, ErrInvalidSnapshot
		}
		for i := range expected {
			if expected[i] != record.Order[i] {
				return nil, ErrInvalidSnapshot
			}
		}
		for name := range next.descendantsLocked(record.NS) {
			coveredNamespaces[name] = true
		}
		for _, pid := range expected {
			proc := next.processes[pid]
			if proc.slip != SlipReady && proc.slip != SlipReaped {
				return nil, ErrInvalidSnapshot
			}
			coveredProcesses[pid] = true
		}
		next.cascades = append(next.cascades, &terminalSet{
			ns:    record.NS,
			init:  record.Init,
			order: append([]int(nil), record.Order...),
		})
	}

	for pid, proc := range next.processes {
		switch proc.slip {
		case SlipReady, SlipReaped:
			if !coveredProcesses[pid] {
				return nil, ErrInvalidSnapshot
			}
		case SlipPending:
			if coveredProcesses[pid] {
				return nil, ErrInvalidSnapshot
			}
		}
	}
	for name, ns := range next.namespaces {
		if ns.state == NSRunning {
			if coveredNamespaces[name] {
				return nil, ErrInvalidSnapshot
			}
			continue
		}
		if !coveredNamespaces[name] {
			return nil, ErrInvalidSnapshot
		}
	}
	return next, nil
}

func validNamespaceTree(namespaces map[string]*pidNamespace) error {
	for name, ns := range namespaces {
		if ns.parent == "" {
			continue
		}
		if _, ok := namespaces[ns.parent]; !ok {
			return ErrInvalidSnapshot
		}
		seen := map[string]bool{name: true}
		for current := ns.parent; current != ""; {
			if seen[current] {
				return ErrInvalidSnapshot
			}
			seen[current] = true
			parent, ok := namespaces[current]
			if !ok {
				return ErrInvalidSnapshot
			}
			current = parent.parent
		}
	}
	return nil
}

func validProcessTree(processes map[int]*pidSlip) error {
	for pid, proc := range processes {
		seen := map[int]bool{pid: true}
		for current := proc.parent; current != 0; {
			parent, ok := processes[current]
			if !ok {
				break
			}
			if seen[current] {
				return ErrInvalidSnapshot
			}
			seen[current] = true
			current = parent.parent
		}
	}
	return nil
}
