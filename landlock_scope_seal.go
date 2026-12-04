package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	mu        sync.Mutex
	processes map[int]*processState
	audit     []AuditEvent
	denials   int
}

type processState struct {
	layers       []ScopeLayer
	sealed       bool
	sealedLayers []ScopeLayer
	digest       string
}

// NewSealedScopeOrder creates an empty order table.
func NewSealedScopeOrder() *SealedScopeOrder {
	return &SealedScopeOrder{processes: make(map[int]*processState)}
}

// AppendLayer appends one scope layer to a process. A positive process number
// registers the process on its first accepted layer; a non-positive process
// number can never be registered. Appending the same name with the same digest
// is idempotent, and a different digest under an existing name is rejected.
func (o *SealedScopeOrder) AppendLayer(pid int, layer ScopeLayer) error {
	if pid <= 0 {
		return ErrProcessNotFound
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	proc, exists := o.processes[pid]
	if exists && proc.sealed {
		o.recordDenial(pid, proc.digest, ErrAlreadySealed.Error())
		return ErrAlreadySealed
	}
	if err := validateLayer(layer); err != nil {
		digest := ""
		if exists {
			digest = proc.digest
		}
		o.recordDenial(pid, digest, err.Error())
		return err
	}

	if !exists {
		layers := []ScopeLayer{layer}
		o.processes[pid] = &processState{
			layers: layers,
			digest: fingerprint(layers),
		}
		return nil
	}

	for i := range proc.layers {
		if proc.layers[i].Name != layer.Name {
			continue
		}
		if proc.layers[i].Digest == layer.Digest {
			return nil
		}
		o.recordDenial(pid, proc.digest, ErrLayerOrder.Error())
		return ErrLayerOrder
	}

	proc.layers = append(proc.layers, layer)
	proc.digest = fingerprint(proc.layers)
	return nil
}

// Seal fixes the layer order and the domain fingerprint of a process. Sealing
// is irreversible and repeated seals are idempotent.
func (o *SealedScopeOrder) Seal(pid int) error {
	if pid <= 0 {
		return ErrProcessNotFound
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	proc, ok := o.processes[pid]
	if !ok {
		return ErrProcessNotFound
	}
	if proc.sealed {
		return nil
	}

	proc.sealed = true
	proc.sealedLayers = cloneLayers(proc.layers)
	proc.digest = fingerprint(proc.sealedLayers)
	return nil
}

// Rebuild reconstructs the domain of a sealed process from its sealed layers,
// comparing every sealed position by name, order and digest. Equal or stricter
// domains are accepted; a missing sealed layer, an out-of-order layer, a
// changed digest and a wider scope are rejected.
func (o *SealedScopeOrder) Rebuild(pid int, layers []ScopeLayer) (DomainView, error) {
	if pid <= 0 {
		return DomainView{}, ErrProcessNotFound
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	proc, ok := o.processes[pid]
	if !ok {
		return DomainView{}, ErrProcessNotFound
	}
	if !proc.sealed {
		return DomainView{}, o.reject(pid, ErrSealRequired)
	}
	if len(layers) < len(proc.sealedLayers) {
		return DomainView{}, o.reject(pid, ErrSealRequired)
	}
	if err := validateLayerSet(layers); err != nil {
		return DomainView{}, o.reject(pid, err)
	}

	// The sealed prefix is fixed in place. A rebuild may append stricter
	// layers, but it cannot reorder the prefix, replace its content, or
	// increase the signal ceiling of any sealed position.
	for i := range proc.sealedLayers {
		want := proc.sealedLayers[i]
		got := layers[i]
		if got.Name != want.Name {
			return DomainView{}, o.reject(pid, ErrLayerOrder)
		}
		if got.Digest != want.Digest {
			return DomainView{}, o.reject(pid, ErrScopeDenied)
		}
		if got.Scope > want.Scope {
			return DomainView{}, o.reject(pid, ErrWidenNotAllowed)
		}
	}

	proc.layers = cloneLayers(layers)
	proc.sealedLayers = cloneLayers(layers[:len(proc.sealedLayers)])
	return domainView(pid, proc), nil
}

// SendSignal decides whether from may deliver sig to to. Both processes must be
// registered, the sender may not be wider than the target and the target layer
// order must extend the sender layer order. Every rejection is recorded.
func (o *SealedScopeOrder) SendSignal(from, to int, sig int) (Verdict, error) {
	if from <= 0 || to <= 0 {
		return Verdict{}, ErrProcessNotFound
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	sender, ok := o.processes[from]
	if !ok {
		return Verdict{}, ErrProcessNotFound
	}
	if _, ok := o.processes[to]; !ok {
		return Verdict{}, ErrProcessNotFound
	}

	allowed, reason := o.checkPairLocked(from, to)
	if !allowed {
		o.recordDenial(from, sender.digest, reason)
		return Verdict{Allowed: false, Reason: reason}, ErrScopeDenied
	}
	if sig <= 0 || sig > MaxSignal ||
		sig > effectiveScope(sender.layers) ||
		sig > effectiveScope(o.processes[to].layers) {
		reason = "signal outside sender domain"
		o.recordDenial(from, sender.digest, reason)
		return Verdict{Allowed: false, Reason: reason}, ErrScopeDenied
	}

	return Verdict{Allowed: true}, nil
}

// DomainOf reports the current domain of one process as a copy.
func (o *SealedScopeOrder) DomainOf(pid int) (DomainView, error) {
	if pid <= 0 {
		return DomainView{}, ErrProcessNotFound
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	proc, ok := o.processes[pid]
	if !ok {
		return DomainView{}, ErrProcessNotFound
	}
	return domainView(pid, proc), nil
}

// CheckPair reports whether a delivery from one process to another would be
// allowed, plus a reason that distinguishes a missing process, a wider sender
// and a layer order that does not extend. It never changes state.
func (o *SealedScopeOrder) CheckPair(from, to int) (bool, string) {
	if from <= 0 || to <= 0 {
		return false, reasonProcessNotFound
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	if _, ok := o.processes[from]; !ok {
		return false, reasonProcessNotFound
	}
	if _, ok := o.processes[to]; !ok {
		return false, reasonProcessNotFound
	}
	return o.checkPairLocked(from, to)
}

// LayerOrder reports the layer names of one process in append order. A layer
// never leaves the order once appended and sealing never reorders it.
func (o *SealedScopeOrder) LayerOrder(pid int) []string {
	if pid <= 0 {
		return nil
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	proc, ok := o.processes[pid]
	if !ok {
		return nil
	}
	return layerNames(proc.layers)
}

// Snapshot serializes every process with its layers, sealed prefix, layer
// order and domain fingerprint.
func (o *SealedScopeOrder) Snapshot() (Snapshot, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	pids := make([]int, 0, len(o.processes))
	for pid := range o.processes {
		pids = append(pids, pid)
	}
	sort.Ints(pids)

	snap := Snapshot{
		Version:   SnapshotVersion,
		Processes: make([]ProcessSnapshot, 0, len(pids)),
	}
	for _, pid := range pids {
		proc := o.processes[pid]
		snap.Processes = append(snap.Processes, ProcessSnapshot{
			PID:          pid,
			Layers:       cloneLayers(proc.layers),
			SealedLayers: cloneLayers(proc.sealedLayers),
			Sealed:       proc.sealed,
			Order:        layerNames(proc.layers),
			Digest:       proc.digest,
		})
	}
	return snap, nil
}

// Restore merges a snapshot without widening any live domain. Snapshot data is
// validated in full before any state changes; a rejected restore leaves the
// order table untouched and a repeated restore is idempotent.
func (o *SealedScopeOrder) Restore(s Snapshot) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if err := validateSnapshot(s); err != nil {
		return err
	}

	entries := cloneProcessSnapshots(s.Processes)
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].PID < entries[j].PID
	})

	// Order is checked for every process before any other merge rule, so a
	// differently ordered snapshot cannot be accepted just because its
	// signal ceiling happens to be narrower.
	for _, entry := range entries {
		proc, ok := o.processes[entry.PID]
		if !ok {
			continue
		}
		if !sameOrder(proc.layers, entry.Order) {
			return o.reject(entry.PID, ErrLayerOrder)
		}
	}

	// A snapshot may restore an equal or stricter domain, never a wider one.
	for _, entry := range entries {
		proc, ok := o.processes[entry.PID]
		if !ok {
			continue
		}
		if err := snapshotNoWiderThan(proc, entry); err != nil {
			return o.reject(entry.PID, err)
		}
	}

	// All checks passed. Commit every entry while still holding the lock so
	// readers can never observe a partially restored table.
	for _, entry := range entries {
		proc, ok := o.processes[entry.PID]
		if !ok {
			proc = &processState{}
			o.processes[entry.PID] = proc
		}
		proc.layers = cloneLayers(entry.Layers)
		proc.sealed = entry.Sealed
		proc.digest = entry.Digest
		if entry.Sealed {
			proc.sealedLayers = cloneLayers(entry.SealedLayers)
		} else {
			proc.sealedLayers = nil
			proc.digest = fingerprint(proc.layers)
		}
	}
	return nil
}

// AuditEvents reports every rejection in production order as a copy.
func (o *SealedScopeOrder) AuditEvents() []AuditEvent {
	o.mu.Lock()
	defer o.mu.Unlock()

	events := make([]AuditEvent, len(o.audit))
	copy(events, o.audit)
	return events
}

// Stats summarizes the order table.
func (o *SealedScopeOrder) Stats() Stats {
	o.mu.Lock()
	defer o.mu.Unlock()

	stats := Stats{
		Processes: len(o.processes),
		Denials:   o.denials,
	}
	for _, proc := range o.processes {
		if proc.sealed {
			stats.Sealed++
		}
		stats.Layers += len(proc.layers)
	}
	return stats
}

const (
	reasonProcessNotFound = "process not found"
	reasonSenderWider     = "sender domain is wider than receiver"
	reasonLayerOrder      = "layer order mismatch"
)

func validateLayer(layer ScopeLayer) error {
	if strings.TrimSpace(layer.Name) == "" {
		return ErrScopeDenied
	}
	if strings.TrimSpace(layer.Digest) == "" {
		return ErrScopeDenied
	}
	if layer.Scope < 0 || layer.Scope > MaxSignal {
		return ErrScopeDenied
	}
	return nil
}

func validateLayerSet(layers []ScopeLayer) error {
	seen := make(map[string]struct{}, len(layers))
	for _, layer := range layers {
		if err := validateLayer(layer); err != nil {
			return err
		}
		if _, ok := seen[layer.Name]; ok {
			return ErrLayerOrder
		}
		seen[layer.Name] = struct{}{}
	}
	return nil
}

func fingerprint(layers []ScopeLayer) string {
	h := sha256.New()
	_, _ = h.Write([]byte("scope-domain-v1"))

	var size [8]byte
	for _, layer := range layers {
		name := []byte(layer.Name)
		binary.BigEndian.PutUint64(size[:], uint64(len(name)))
		_, _ = h.Write(size[:])
		_, _ = h.Write(name)

		digest := []byte(layer.Digest)
		binary.BigEndian.PutUint64(size[:], uint64(len(digest)))
		_, _ = h.Write(size[:])
		_, _ = h.Write(digest)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func cloneLayers(layers []ScopeLayer) []ScopeLayer {
	if layers == nil {
		return nil
	}
	out := make([]ScopeLayer, len(layers))
	copy(out, layers)
	return out
}

func layerNames(layers []ScopeLayer) []string {
	if layers == nil {
		return nil
	}
	names := make([]string, len(layers))
	for i := range layers {
		names[i] = layers[i].Name
	}
	return names
}

func domainView(pid int, proc *processState) DomainView {
	return DomainView{
		PID:    pid,
		Layers: cloneLayers(proc.layers),
		Digest: proc.digest,
		Sealed: proc.sealed,
	}
}

func effectiveScope(layers []ScopeLayer) int {
	scope := MaxSignal
	for _, layer := range layers {
		if layer.Scope < scope {
			scope = layer.Scope
		}
	}
	return scope
}

func layerOrdersCompatible(from, to []ScopeLayer) bool {
	common := len(from)
	if len(to) < common {
		common = len(to)
	}
	for i := 0; i < common; i++ {
		if from[i].Name != to[i].Name || from[i].Digest != to[i].Digest {
			return false
		}
	}
	return true
}

func (o *SealedScopeOrder) checkPairLocked(from, to int) (bool, string) {
	sender := o.processes[from]
	receiver := o.processes[to]

	if effectiveScope(sender.layers) > effectiveScope(receiver.layers) {
		return false, reasonSenderWider
	}
	if !layerOrdersCompatible(sender.layers, receiver.layers) {
		return false, reasonLayerOrder
	}
	return true, ""
}

func (o *SealedScopeOrder) recordDenial(pid int, digest, reason string) {
	o.audit = append(o.audit, AuditEvent{
		Process: pid,
		Digest:  digest,
		Reason:  reason,
	})
	o.denials++
}

func (o *SealedScopeOrder) reject(pid int, err error) error {
	proc := o.processes[pid]
	o.recordDenial(pid, proc.digest, err.Error())
	return err
}

func validateSnapshot(s Snapshot) error {
	if s.Version != SnapshotVersion {
		return ErrInvalidSnapshot
	}

	seen := make(map[int]struct{}, len(s.Processes))
	for _, entry := range s.Processes {
		if entry.PID <= 0 {
			return ErrInvalidSnapshot
		}
		if _, ok := seen[entry.PID]; ok {
			return ErrInvalidSnapshot
		}
		seen[entry.PID] = struct{}{}

		if len(entry.Layers) == 0 || len(entry.Order) != len(entry.Layers) {
			return ErrInvalidSnapshot
		}
		if err := validateLayerSet(entry.Layers); err != nil {
			return ErrInvalidSnapshot
		}
		for i, layer := range entry.Layers {
			if entry.Order[i] != layer.Name {
				return ErrInvalidSnapshot
			}
		}

		if !entry.Sealed {
			if len(entry.SealedLayers) != 0 ||
				entry.Digest != fingerprint(entry.Layers) {
				return ErrInvalidSnapshot
			}
			continue
		}

		if len(entry.SealedLayers) == 0 ||
			len(entry.SealedLayers) > len(entry.Layers) {
			return ErrInvalidSnapshot
		}
		if err := validateLayerSet(entry.SealedLayers); err != nil {
			return ErrInvalidSnapshot
		}
		for i := range entry.SealedLayers {
			if entry.SealedLayers[i] != entry.Layers[i] {
				return ErrInvalidSnapshot
			}
		}
		if entry.Digest != fingerprint(entry.SealedLayers) {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

func cloneProcessSnapshots(entries []ProcessSnapshot) []ProcessSnapshot {
	out := make([]ProcessSnapshot, len(entries))
	for i, entry := range entries {
		out[i] = ProcessSnapshot{
			PID:          entry.PID,
			Layers:       cloneLayers(entry.Layers),
			SealedLayers: cloneLayers(entry.SealedLayers),
			Sealed:       entry.Sealed,
			Order:        append([]string(nil), entry.Order...),
			Digest:       entry.Digest,
		}
	}
	return out
}

func sameOrder(layers []ScopeLayer, order []string) bool {
	if len(layers) != len(order) {
		return false
	}
	for i := range layers {
		if layers[i].Name != order[i] {
			return false
		}
	}
	return true
}

func snapshotNoWiderThan(current *processState, incoming ProcessSnapshot) error {
	if current.sealed && !incoming.Sealed {
		return ErrWidenNotAllowed
	}
	if effectiveScope(incoming.Layers) > effectiveScope(current.layers) {
		return ErrWidenNotAllowed
	}

	for i := range current.layers {
		if current.layers[i].Digest != incoming.Layers[i].Digest {
			return ErrScopeDenied
		}
	}
	if current.sealed && incoming.Sealed && current.digest != incoming.Digest {
		return ErrScopeDenied
	}
	return nil
}
