package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrNamespaceNotFound reports an unknown namespace or a missing parent
	// namespace.
	ErrNamespaceNotFound = errors.New("namespace not found")
	// ErrNamespaceExists reports a namespace name that is already registered,
	// including a second root namespace.
	ErrNamespaceExists = errors.New("namespace already registered")
	// ErrProcessNotFound reports an unknown process, a process of another
	// namespace, a missing parent process or a process that already exited.
	ErrProcessNotFound = errors.New("process not found")
	// ErrProcessExists reports a process number already used inside the same
	// namespace.
	ErrProcessExists = errors.New("process already registered")
	// ErrScopeDenied reports a delivery whose sender and target carry different
	// domain chains.
	ErrScopeDenied = errors.New("signal delivery denied by scope")
	// ErrInitProtected reports a delivery to an init process whose sender is not
	// in an ancestor namespace.
	ErrInitProtected = errors.New("init process accepts only ancestor namespace senders")
	// ErrNamespaceMismatch reports a cross-namespace delivery that does not run
	// from an ancestor namespace towards a descendant namespace.
	ErrNamespaceMismatch = errors.New("signal delivery breaks the namespace direction")
	// ErrInvalidSignal reports a non-positive signal number.
	ErrInvalidSignal = errors.New("invalid signal number")
	// ErrInvalidLayer reports an empty layer list or a layer outside the known
	// catalog.
	ErrInvalidLayer = errors.New("invalid restriction layer")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid scope snapshot")
)

// Known restriction layers. A process domain chain is built only from these
// layer names.
const (
	LayerSignals = "signals"
	LayerPtrace  = "ptrace"
	LayerMount   = "mount"
	LayerNet     = "net"
)

// Reasons carried by a Verdict and by CheckPair.
const (
	ReasonAllowed           = "allowed"
	ReasonScopeDenied       = "scope denied"
	ReasonInitProtected     = "init protected"
	ReasonNamespaceMismatch = "namespace mismatch"
	ReasonProcessNotFound   = "process not found"
	ReasonInvalidSignal     = "invalid signal"
)

// ScopeLayer is one restriction layer in a process domain chain.
type ScopeLayer struct {
	Name string
}

// Verdict is the result of one signal delivery attempt. A denied delivery
// carries the namespace identities of both sides for auditing.
type Verdict struct {
	Allowed       bool
	Signal        int
	Tick          int64
	FromPID       int
	ToPID         int
	FromNamespace string
	ToNamespace   string
	Reason        string
}

// NamespaceRecord is one pid namespace inside a snapshot.
type NamespaceRecord struct {
	Name   string
	Parent string
}

// ProcessRecord is one process inside a snapshot.
type ProcessRecord struct {
	PID       int
	Namespace string
	Parent    int
	Layers    []string
	Init      bool
	Exited    bool
}

// CollateralRecord is one termination record created when an init process
// exits and its whole namespace group is torn down.
type CollateralRecord struct {
	PID       int
	Namespace string
	InitPID   int
	Tick      int64
}

// Snapshot is a point-in-time copy of the namespace tree, process ownership,
// domain chains, init flags, collateral records and delivery counters.
type Snapshot struct {
	Namespaces []NamespaceRecord
	Processes  []ProcessRecord
	Collateral []CollateralRecord
	Allowed    int
	Denied     int
}

// SignalStats summarizes namespaces, processes and delivery outcomes held by
// one scope. Collateral termination records are counted separately from
// out-of-scope denials.
type SignalStats struct {
	Namespaces int
	Processes  int
	Init       int
	Allowed    int
	Denied     int
	Collateral int
}

// NamespaceSignalScope keeps the pid namespace tree, registers processes under
// their namespaces and judges signal delivery by domain chain and namespace
// tier.
type NamespaceSignalScope struct {
}

// NewNamespaceSignalScope creates an empty scope.
func NewNamespaceSignalScope() *NamespaceSignalScope {
	return &NamespaceSignalScope{}
}

// AddNamespace registers one pid namespace under its parent; an empty parent
// marks the root namespace, which has to be registered first.
func (s *NamespaceSignalScope) AddNamespace(ns, parent string) error {
	return errNotImplemented
}

// CreateProcess registers one process inside a namespace and records its
// parent process; a zero parent means the process has no parent.
func (s *NamespaceSignalScope) CreateProcess(pid int, ns string, parent int) error {
	return errNotImplemented
}

// Restrict appends restriction layers to the domain chain of one process.
// Layers can only grow and keep their registration order.
func (s *NamespaceSignalScope) Restrict(pid int, layers []ScopeLayer) error {
	return errNotImplemented
}

// SendSignal decides whether the sender may deliver sig to the target and
// records the outcome.
func (s *NamespaceSignalScope) SendSignal(from, to int, sig int, tick int64) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// MarkInit marks one process as the init of its namespace.
func (s *NamespaceSignalScope) MarkInit(pid int) error {
	return errNotImplemented
}

// NamespaceOf reports the namespace of the first process registered with pid.
func (s *NamespaceSignalScope) NamespaceOf(pid int) (string, bool) {
	return "", false
}

// CheckPair reports whether a delivery between two processes would be allowed
// and why, without recording anything.
func (s *NamespaceSignalScope) CheckPair(from, to int) (bool, string) {
	return false, ""
}

// Snapshot copies the namespace tree, process ownership, domain chains, init
// flags and collateral records.
func (s *NamespaceSignalScope) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the scope state with the snapshot content.
func (s *NamespaceSignalScope) Restore(snap Snapshot) error {
	return errNotImplemented
}

// Stats summarizes namespaces, processes and delivery outcomes.
func (s *NamespaceSignalScope) Stats() SignalStats {
	return SignalStats{}
}
