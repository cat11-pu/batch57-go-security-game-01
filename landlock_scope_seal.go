package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrProcessNotFound reports an unknown process or a process number that
	// cannot be registered because it is not positive.
	ErrProcessNotFound = errors.New("process not found")
	// ErrAlreadySealed reports a layer append on a process whose scope layers
	// are sealed. Sealing is irreversible.
	ErrAlreadySealed = errors.New("scope layers are already sealed")
	// ErrSealRequired reports a rebuild that cannot obtain the sealed layer
	// set, either because the process was never sealed or because the
	// rebuild payload omits sealed layers.
	ErrSealRequired = errors.New("sealed layer set required")
	// ErrScopeDenied reports a layer whose content is not acceptable and a
	// signal delivery rejected by the scope order.
	ErrScopeDenied = errors.New("scope denied")
	// ErrWidenNotAllowed reports a domain that would become wider than the
	// sealed domain.
	ErrWidenNotAllowed = errors.New("domain widening is not allowed")
	// ErrLayerOrder reports a conflicting layer name or an out-of-order layer
	// sequence.
	ErrLayerOrder = errors.New("layer order mismatch")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid scope snapshot")
)

const (
	// MaxSignal is the highest signal number an unconstrained domain admits.
	// A stack of layers can only lower that ceiling.
	MaxSignal = 64
	// SnapshotVersion is the snapshot format version understood by Restore.
	SnapshotVersion = 1
	// KindGuard, KindSignal and KindAudit are the conventional layer kinds.
	KindGuard  = "guard"
	KindSignal = "signal"
	KindAudit  = "audit"
)

// ScopeLayer is one declared scope layer of a process. Scope is the highest
// signal number the layer admits; a domain admits only signals up to the
// smallest Scope of its layers. An empty stack is unconstrained up to
// MaxSignal.
type ScopeLayer struct {
	Name   string
	Kind   string
	Scope  int
	Digest string
}

// DomainView is a read-only view of one process domain. Digest is the sealed
// domain fingerprint once the process is sealed and the live fingerprint
// before that.
type DomainView struct {
	PID    int
	Layers []ScopeLayer
	Digest string
	Sealed bool
}

// Verdict is the outcome of one signal delivery decision. An allowed delivery
// carries an empty Reason.
type Verdict struct {
	Allowed bool
	Reason  string
}

// AuditEvent records one rejected operation with the involved process, its
// domain fingerprint and the rejection reason.
type AuditEvent struct {
	Process int
	Digest  string
	Reason  string
}

// Stats summarizes the processes, sealed domains, layers and denials held by
// one order table.
type Stats struct {
	Processes int
	Sealed    int
	Layers    int
	Denials   int
}

// ProcessSnapshot is the serialized state of one process. SealedLayers is the
// prefix of Layers that was fixed by Seal; Digest is the sealed fingerprint.
type ProcessSnapshot struct {
	PID          int
	Layers       []ScopeLayer
	SealedLayers []ScopeLayer
	Sealed       bool
	Order        []string
	Digest       string
}

// Snapshot is a point-in-time copy of every process in the order table.
type Snapshot struct {
	Version   int
	Processes []ProcessSnapshot
}

// SealedScopeOrder keeps the ordered scope layers of every process, seals them
// once, rebuilds sealed domains after a restart and judges signal delivery by
// the resulting scope order.
type SealedScopeOrder struct {
}

// NewSealedScopeOrder creates an empty order table.
func NewSealedScopeOrder() *SealedScopeOrder {
	return &SealedScopeOrder{}
}

// AppendLayer appends one scope layer to a process. A positive process number
// registers the process on its first accepted layer; a non-positive process
// number can never be registered. Appending the same name with the same digest
// is idempotent, and a different digest under an existing name is rejected.
func (o *SealedScopeOrder) AppendLayer(pid int, layer ScopeLayer) error {
	return errNotImplemented
}

// Seal fixes the layer order and the domain fingerprint of a process. Sealing
// is irreversible and repeated seals are idempotent.
func (o *SealedScopeOrder) Seal(pid int) error {
	return errNotImplemented
}

// Rebuild reconstructs the domain of a sealed process from its sealed layers,
// comparing every sealed position by name, order and digest. Equal or stricter
// domains are accepted; a missing sealed layer, an out-of-order layer, a
// changed digest and a wider scope are rejected.
func (o *SealedScopeOrder) Rebuild(pid int, layers []ScopeLayer) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// SendSignal decides whether from may deliver sig to to. Both processes must be
// registered, the sender may not be wider than the target and the target layer
// order must extend the sender layer order. Every rejection is recorded.
func (o *SealedScopeOrder) SendSignal(from, to int, sig int) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// DomainOf reports the current domain of one process as a copy.
func (o *SealedScopeOrder) DomainOf(pid int) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// CheckPair reports whether a delivery from one process to another would be
// allowed, plus a reason that distinguishes a missing process, a wider sender
// and a layer order that does not extend. It never changes state.
func (o *SealedScopeOrder) CheckPair(from, to int) (bool, string) {
	return false, ""
}

// LayerOrder reports the layer names of one process in append order. A layer
// never leaves the order once appended and sealing never reorders it.
func (o *SealedScopeOrder) LayerOrder(pid int) []string {
	return nil
}

// Snapshot serializes every process with its layers, sealed prefix, layer
// order and domain fingerprint.
func (o *SealedScopeOrder) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore merges a snapshot without widening any live domain. Snapshot data is
// validated in full before any state changes; a rejected restore leaves the
// order table untouched and a repeated restore is idempotent.
func (o *SealedScopeOrder) Restore(s Snapshot) error {
	return errNotImplemented
}

// AuditEvents reports every rejection in production order as a copy.
func (o *SealedScopeOrder) AuditEvents() []AuditEvent {
	return nil
}

// Stats summarizes the order table.
func (o *SealedScopeOrder) Stats() Stats {
	return Stats{}
}
