package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// PidfdNsInitExit keeps the pid namespace hierarchy, the per-process reap
// slips and the terminal sets raised when a namespace init exits.
type PidfdNsInitExit struct{}

// NewPidfdNsInitExit creates an empty exit table.
func NewPidfdNsInitExit() *PidfdNsInitExit {
	return &PidfdNsInitExit{}
}

// AddNamespace registers one namespace under an already registered parent.
// An empty parent registers a root namespace.
func (p *PidfdNsInitExit) AddNamespace(ns, parent string) error {
	return errNotImplemented
}

// AddProcess registers one process inside an already registered namespace.
func (p *PidfdNsInitExit) AddProcess(pid int, ns string, parent int) error {
	return errNotImplemented
}

// MarkInit marks one registered process as the init of its namespace.
func (p *PidfdNsInitExit) MarkInit(pid int) error {
	return errNotImplemented
}

// ExitInit terminates the namespace subtree of the given init and returns the
// ordered terminal set.
func (p *PidfdNsInitExit) ExitInit(pid int) (CascadeReport, error) {
	return CascadeReport{}, errNotImplemented
}

// Reap delivers one exit record to its direct parent or, for the init ticket,
// to the whole terminal set.
func (p *PidfdNsInitExit) Reap(pid int, reaper int) (ExitInfo, error) {
	return ExitInfo{}, errNotImplemented
}

// Pending lists the processes of one namespace whose record was not taken.
func (p *PidfdNsInitExit) Pending(ns string) []int {
	return nil
}

// Status reports the slip stage of one process.
func (p *PidfdNsInitExit) Status(pid int) (SlipStatus, bool) {
	return SlipStatus(""), false
}

// Order reports the fixed delivery order of one namespace terminal set.
func (p *PidfdNsInitExit) Order(ns string) []int {
	return nil
}

// Snapshot saves the terminal sets, delivery orders and slip stages.
func (p *PidfdNsInitExit) Snapshot() Snapshot {
	return Snapshot{}
}

// Restore replaces the whole exit table with the snapshot content.
func (p *PidfdNsInitExit) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes namespaces, slips and refusals.
func (p *PidfdNsInitExit) Stats() Stats {
	return Stats{}
}
