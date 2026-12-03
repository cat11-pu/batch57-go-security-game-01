package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrProcessNotFound reports an unknown process number or a process
	// number that has already been registered.
	ErrProcessNotFound = errors.New("process not found")
	// ErrNamespaceNotFound reports an unknown namespace or a missing parent
	// namespace.
	ErrNamespaceNotFound = errors.New("namespace not found")
	// ErrNamespaceExists reports a namespace name that is already registered.
	ErrNamespaceExists = errors.New("namespace already registered")
	// ErrInvalidNamespace reports a blank namespace name or a namespace that
	// would be its own parent.
	ErrInvalidNamespace = errors.New("invalid namespace registration")
	// ErrInvalidProcess reports a process registration that would make a
	// process its own parent.
	ErrInvalidProcess = errors.New("invalid process registration")
	// ErrNamespaceMismatch reports a target namespace that does not belong to
	// the namespace tree of the process being moved.
	ErrNamespaceMismatch = errors.New("target namespace does not match the process namespace tree")
	// ErrInvalidLayer reports an empty layer name or a non-positive signal
	// number inside a restriction layer.
	ErrInvalidLayer = errors.New("invalid restriction layer")
	// ErrRecomputeFailed reports a namespace switch whose domain chain cannot
	// be rebuilt from the target namespace.
	ErrRecomputeFailed = errors.New("signal domain recompute failed")
	// ErrScopeDenied reports a signal delivery denied by the signal scope.
	ErrScopeDenied = errors.New("signal delivery denied by scope")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid signal scope snapshot")
)

// ScopeLayer is one restriction layer. Signals lists the signal numbers that
// remain sendable at this layer; an empty list adds no extra restriction.
type ScopeLayer struct {
	Name    string
	Signals []int
}

// SetnsRecord is one namespace switch attempt kept for audit. A successful
// record carries the domain fingerprints of both sides; a failed record keeps
// the fingerprint of the domain that is still in force.
type SetnsRecord struct {
	Seq        int
	PID        int
	FromNS     string
	ToNS       string
	FromDomain string
	ToDomain   string
	OK         bool
}

// SignalRecord is one recorded delivery decision.
type SignalRecord struct {
	Seq     int
	From    int
	To      int
	Signal  int
	Allowed bool
	Reason  string
}

// DomainView is a read-only view of one process signal domain.
type DomainView struct {
	PID         int
	Namespace   string
	Parent      int
	Layers      []ScopeLayer
	Signals     []int
	Restricted  bool
	Fingerprint string
	Closed      bool
}

// Verdict is the outcome of one delivery attempt.
type Verdict struct {
	Allowed    bool
	Signal     int
	Tick       int64
	FromPID    int
	ToPID      int
	FromDomain string
	ToDomain   string
	Reason     string
}

// Stats summarizes the namespaces, processes and decisions held by one scope.
type Stats struct {
	Namespaces     int
	Processes      int
	Switches       int
	SwitchFailures int
	Allowed        int
	Denied         int
}

// NamespaceRecord is one namespace inside a snapshot.
type NamespaceRecord struct {
	Name   string
	Parent string
	Layers []ScopeLayer
}

// ProcessRecord is one process inside a snapshot. Origin is the namespace the
// process was registered in; Namespace is the namespace it currently lives in.
type ProcessRecord struct {
	PID       int
	Namespace string
	Origin    string
	Parent    int
	Layers    []ScopeLayer
	Closed    bool
}

// Snapshot is a point-in-time copy of the whole scope.
type Snapshot struct {
	Namespaces []NamespaceRecord
	Processes  []ProcessRecord
	Switches   []SetnsRecord
	Signals    []SignalRecord
	Failures   int
}

// SetnsSignalScope keeps the namespace tree, the process domains and the
// namespace switch records, and rebuilds the sendable signal set on every
// switch.
type SetnsSignalScope struct {
}

// NewSetnsSignalScope creates an empty scope.
func NewSetnsSignalScope() *SetnsSignalScope {
	return &SetnsSignalScope{}
}

// AddNamespace registers one namespace under its parent; an empty parent marks
// a root namespace.
func (s *SetnsSignalScope) AddNamespace(name, parent string) error {
	return errNotImplemented
}

// CreateProcess registers one process inside a namespace and records its
// parent process; a zero parent means the process has no parent.
func (s *SetnsSignalScope) CreateProcess(pid int, ns string, parent int) error {
	return errNotImplemented
}

// Restrict adds restriction layers to the namespace of one process. Layers can
// only be added, never removed, and an invalid layer rejects the whole call.
func (s *SetnsSignalScope) Restrict(pid int, layers []ScopeLayer) error {
	return errNotImplemented
}

// EnterNamespace moves one process into a namespace and rebuilds its signal
// domain in the same step.
func (s *SetnsSignalScope) EnterNamespace(pid int, ns string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// SendSignal decides whether the sender may deliver sig to the target and
// records the outcome.
func (s *SetnsSignalScope) SendSignal(from, to int, sig int, tick int64) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// DomainOf reports the current domain view of one process.
func (s *SetnsSignalScope) DomainOf(pid int) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// CheckPair reports whether the sender may deliver signals to the target at
// all, without creating a record.
func (s *SetnsSignalScope) CheckPair(from, to int) (bool, string) {
	return false, ""
}

// Snapshot returns a copy of the namespace tree, process domains, switch
// records, delivery records and failure count.
func (s *SetnsSignalScope) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the scope content with snapshot data.
func (s *SetnsSignalScope) Restore(snapshot Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the scope content and the recorded decisions.
func (s *SetnsSignalScope) Stats() Stats {
	return Stats{}
}
