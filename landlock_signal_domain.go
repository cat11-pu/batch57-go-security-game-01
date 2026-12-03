package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrProcessNotFound reports an unknown process number, a missing parent
	// process or a process number that is already in use.
	ErrProcessNotFound = errors.New("process not found")
	// ErrScopeDenied reports a signal delivery whose target is not in the
	// sender's own domain or a descendant domain.
	ErrScopeDenied = errors.New("signal delivery denied by signal scope")
	// ErrDomainMismatch reports a layer set that would redefine or widen an
	// existing domain chain.
	ErrDomainMismatch = errors.New("domain chain mismatch")
	// ErrLayerNotHandled reports a scope layer that cannot be applied.
	ErrLayerNotHandled = errors.New("scope layer not handled")
	// ErrInvalidSignal reports a signal number outside the supported range.
	ErrInvalidSignal = errors.New("invalid signal number")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid domain snapshot")
)

// ScopeLayer is one declared signal scope layer. It constrains only the signal
// numbers listed in Signals; a layer that lists no signal is unconstrained and
// stays out of every delivery decision.
type ScopeLayer struct {
	Name    string
	Signals []int
}

// Verdict is the result of one delivery attempt. A denied delivery carries the
// domain fingerprints of both sides so that the audit trail can tell which
// domains were involved.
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

// DomainView is a read-only view of one process domain.
type DomainView struct {
	PID         int
	UID         int
	Parent      int
	Depth       int
	Fingerprint string
	Layers      []ScopeLayer
}

// DomainStats summarizes the processes and delivery decisions held by one
// domain table.
type DomainStats struct {
	Processes  int
	Layers     int
	Allowed    int
	Denied     int
	Violations int
}

// ProcessState is the serialized state of one process inside a snapshot.
type ProcessState struct {
	PID    int          `json:"pid"`
	UID    int          `json:"uid"`
	Parent int          `json:"parent"`
	Chain  []ScopeLayer `json:"chain"`
}

// SnapshotData is a point-in-time copy of the process table, its domain chains
// and the delivery counters.
type SnapshotData struct {
	Processes  []ProcessState `json:"processes"`
	Allowed    int            `json:"allowed"`
	Denied     int            `json:"denied"`
	Violations int            `json:"violations"`
}

// SignalScopeDomain judges signal delivery by domain membership: the target
// must live in the sender's own domain or in a descendant domain.
type SignalScopeDomain struct {
}

// NewSignalScopeDomain creates an empty domain table with its root process.
func NewSignalScopeDomain() *SignalScopeDomain {
	return &SignalScopeDomain{}
}

// CreateProcess registers a new process under an existing parent process; the
// new process inherits the parent domain chain.
func (d *SignalScopeDomain) CreateProcess(pid int, parent int, uid int) error {
	return errNotImplemented
}

// Restrict appends constraint layers to the domain chain of one process. Layers
// can only be added, never removed or widened.
func (d *SignalScopeDomain) Restrict(pid int, layers []ScopeLayer) error {
	return errNotImplemented
}

// SendSignal decides whether the sender may deliver sig to the target and
// records the outcome.
func (d *SignalScopeDomain) SendSignal(from, to int, sig int, tick int64) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// DomainOf reports the current domain view of one process.
func (d *SignalScopeDomain) DomainOf(pid int) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// InheritExec reports how a domain survives the exec of a new executable.
func (d *SignalScopeDomain) InheritExec(pid int) error {
	return errNotImplemented
}

// CheckPair reports whether two processes share a domain relation that allows
// delivery, plus a short reason.
func (d *SignalScopeDomain) CheckPair(from, to int) (bool, string) {
	return false, ""
}

// RemoveProcess drops one process from the domain table.
func (d *SignalScopeDomain) RemoveProcess(pid int) error {
	return errNotImplemented
}

// Snapshot serializes the process table, domain chains and counters.
func (d *SignalScopeDomain) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the domain table with the snapshot content.
func (d *SignalScopeDomain) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes processes, layers and delivery decisions.
func (d *SignalScopeDomain) Stats() DomainStats {
	return DomainStats{}
}
