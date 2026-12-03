package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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
	mu         sync.Mutex
	processes  map[int]*processEntry
	allowed    int
	denied     int
	violations int
}

const (
	rootPID        = 0
	noParent       = -1
	minSignal      = 1
	maxSignal      = 64
	fingerprintTag = "signal-scope-domain\x00"
)

// processEntry is the internal, lock-protected state of one process. Its
// domain chain is an independent copy: restricting a parent never rewrites the
// chains inherited earlier by its children.
type processEntry struct {
	pid    int
	uid    int
	parent int
	chain  []ScopeLayer
}

// NewSignalScopeDomain creates an empty domain table with its root process.
func NewSignalScopeDomain() *SignalScopeDomain {
	d := &SignalScopeDomain{processes: make(map[int]*processEntry)}
	d.processes[rootPID] = &processEntry{
		pid:    rootPID,
		uid:    0,
		parent: noParent,
		chain:  []ScopeLayer{},
	}
	return d
}

// CreateProcess registers a new process under an existing parent process; the
// new process inherits the parent domain chain.
func (d *SignalScopeDomain) CreateProcess(pid int, parent int, uid int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, exists := d.processes[pid]; exists {
		return ErrProcessNotFound
	}
	parentProc, ok := d.processes[parent]
	if !ok {
		return ErrProcessNotFound
	}
	d.processes[pid] = &processEntry{
		pid:    pid,
		uid:    uid,
		parent: parent,
		chain:  cloneLayers(parentProc.chain),
	}
	return nil
}

// Restrict appends constraint layers to the domain chain of one process. Layers
// can only be added, never removed or widened.
func (d *SignalScopeDomain) Restrict(pid int, layers []ScopeLayer) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	proc, ok := d.processes[pid]
	if !ok {
		return ErrProcessNotFound
	}
	// Build the candidate chain on a copy so that a rejected layer set leaves
	// the live domain chain untouched.
	candidate := cloneLayers(proc.chain)
	for _, layer := range layers {
		signals := append([]int(nil), layer.Signals...)
		sort.Ints(signals)
		signals = dedupeSignals(signals)
		index := layerIndex(candidate, layer.Name)
		if index >= 0 {
			if !equalSignals(candidate[index].Signals, signals) {
				return ErrDomainMismatch
			}
			continue
		}
		candidate = append(candidate, ScopeLayer{Name: layer.Name, Signals: signals})
	}
	proc.chain = candidate
	return nil
}

// SendSignal decides whether the sender may deliver sig to the target and
// records the outcome.
func (d *SignalScopeDomain) SendSignal(from, to int, sig int, tick int64) (Verdict, error) {
	if sig < minSignal || sig > maxSignal {
		return Verdict{}, ErrInvalidSignal
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	sender, senderOK := d.processes[from]
	target, targetOK := d.processes[to]
	if !senderOK || !targetOK {
		return Verdict{}, ErrProcessNotFound
	}
	verdict := Verdict{
		Signal:     sig,
		Tick:       tick,
		FromPID:    from,
		ToPID:      to,
		FromDomain: fingerprintOf(sender.chain),
		ToDomain:   fingerprintOf(target.chain),
	}
	senderScope := effectiveLayers(sender.chain, sig)
	targetScope := effectiveLayers(target.chain, sig)
	if domainCovers(senderScope, targetScope) {
		verdict.Allowed = true
		verdict.Reason = "target domain is the sender domain or a descendant of it"
		d.allowed++
		return verdict, nil
	}
	verdict.Allowed = false
	verdict.Reason = "target domain is a sibling or ancestor of the sender domain"
	d.denied++
	d.violations++
	return verdict, ErrScopeDenied
}

// DomainOf reports the current domain view of one process.
func (d *SignalScopeDomain) DomainOf(pid int) (DomainView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	proc, ok := d.processes[pid]
	if !ok {
		return DomainView{}, ErrProcessNotFound
	}
	return DomainView{
		PID:         proc.pid,
		UID:         proc.uid,
		Parent:      proc.parent,
		Depth:       len(proc.chain),
		Fingerprint: fingerprintOf(proc.chain),
		Layers:      cloneLayers(proc.chain),
	}, nil
}

// InheritExec reports how a domain survives the exec of a new executable.
func (d *SignalScopeDomain) InheritExec(pid int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.processes[pid]; !ok {
		return ErrProcessNotFound
	}
	// Exec keeps the domain chain exactly as it is: a new executable can
	// neither add nor remove a constraint layer.
	return nil
}

// CheckPair reports whether two processes share a domain relation that allows
// delivery, plus a short reason.
func (d *SignalScopeDomain) CheckPair(from, to int) (bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	sender, senderOK := d.processes[from]
	target, targetOK := d.processes[to]
	if !senderOK || !targetOK {
		return false, "one or both processes are unknown to the domain table"
	}
	if domainCovers(sender.chain, target.chain) {
		return true, "target shares the sender domain or descends from it"
	}
	return false, "target is in a sibling or ancestor domain"
}

// RemoveProcess drops one process from the domain table.
func (d *SignalScopeDomain) RemoveProcess(pid int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.processes[pid]; !ok {
		return ErrProcessNotFound
	}
	delete(d.processes, pid)
	return nil
}

// Snapshot serializes the process table, domain chains and counters.
func (d *SignalScopeDomain) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	snapshot := SnapshotData{
		Processes:  make([]ProcessState, 0, len(d.processes)),
		Allowed:    d.allowed,
		Denied:     d.denied,
		Violations: d.violations,
	}
	pids := make([]int, 0, len(d.processes))
	for pid := range d.processes {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		proc := d.processes[pid]
		snapshot.Processes = append(snapshot.Processes, ProcessState{
			PID:    proc.pid,
			UID:    proc.uid,
			Parent: proc.parent,
			Chain:  cloneLayers(proc.chain),
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the domain table with the snapshot content.
func (d *SignalScopeDomain) Restore(data []byte) error {
	var snapshot SnapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Allowed < 0 || snapshot.Denied < 0 || snapshot.Violations < 0 {
		return ErrInvalidSnapshot
	}
	restored := make(map[int]*processEntry, len(snapshot.Processes))
	for _, state := range snapshot.Processes {
		if state.Chain == nil {
			return ErrInvalidSnapshot
		}
		if state.PID == state.Parent {
			return ErrInvalidSnapshot
		}
		if _, duplicate := restored[state.PID]; duplicate {
			return ErrInvalidSnapshot
		}
		chain := make([]ScopeLayer, 0, len(state.Chain))
		for _, layer := range state.Chain {
			signals := append([]int(nil), layer.Signals...)
			sort.Ints(signals)
			chain = append(chain, ScopeLayer{Name: layer.Name, Signals: dedupeSignals(signals)})
		}
		restored[state.PID] = &processEntry{
			pid:    state.PID,
			uid:    state.UID,
			parent: state.Parent,
			chain:  chain,
		}
	}
	for _, state := range snapshot.Processes {
		if state.Parent != noParent {
			if _, ok := restored[state.Parent]; !ok {
				return ErrInvalidSnapshot
			}
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.processes = restored
	d.allowed = snapshot.Allowed
	d.denied = snapshot.Denied
	d.violations = snapshot.Violations
	return nil
}

// Stats summarizes processes, layers and delivery decisions.
func (d *SignalScopeDomain) Stats() DomainStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	stats := DomainStats{
		Processes:  len(d.processes),
		Allowed:    d.allowed,
		Denied:     d.denied,
		Violations: d.violations,
	}
	for _, proc := range d.processes {
		stats.Layers += len(proc.chain)
	}
	return stats
}

// cloneLayers returns an independent, non-nil copy of a domain chain so that
// callers can never mutate lock-protected state through a returned slice.
func cloneLayers(chain []ScopeLayer) []ScopeLayer {
	clone := make([]ScopeLayer, len(chain))
	for i, layer := range chain {
		clone[i] = ScopeLayer{
			Name:    layer.Name,
			Signals: append([]int(nil), layer.Signals...),
		}
	}
	return clone
}

func layerIndex(chain []ScopeLayer, name string) int {
	for i, layer := range chain {
		if layer.Name == name {
			return i
		}
	}
	return -1
}

func equalSignals(left, right []int) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func dedupeSignals(sorted []int) []int {
	if len(sorted) <= 1 {
		return sorted
	}
	unique := sorted[:1]
	for _, sig := range sorted[1:] {
		if sig != unique[len(unique)-1] {
			unique = append(unique, sig)
		}
	}
	return unique
}

// effectiveLayers keeps only the layers that declare sig. A layer that does
// not declare the signal stays out of the decision entirely: it can neither
// deny nor relax the conclusion drawn by the other layers.
func effectiveLayers(chain []ScopeLayer, sig int) []ScopeLayer {
	var effective []ScopeLayer
	for _, layer := range chain {
		for _, declared := range layer.Signals {
			if declared == sig {
				effective = append(effective, layer)
				break
			}
		}
	}
	return effective
}

// domainCovers reports whether the target domain is the sender domain itself
// or a descendant of it, i.e. the sender chain is a strict prefix of, or equal
// to, the target chain.
func domainCovers(sender, target []ScopeLayer) bool {
	if len(target) < len(sender) {
		return false
	}
	for i, layer := range sender {
		other := target[i]
		if layer.Name != other.Name || !equalSignals(layer.Signals, other.Signals) {
			return false
		}
	}
	return true
}

// fingerprintOf derives a stable fingerprint from the full domain chain. It is
// a pure function of the chain, so inherited chains and restored snapshots
// keep the same fingerprint across processes and table replacements.
func fingerprintOf(chain []ScopeLayer) string {
	hasher := sha256.New()
	hasher.Write([]byte(fingerprintTag))
	for _, layer := range chain {
		fmt.Fprintf(hasher, "layer:%d:%s\x00", len(layer.Name), layer.Name)
		fmt.Fprintf(hasher, "signals:%d", len(layer.Signals))
		for _, sig := range layer.Signals {
			fmt.Fprintf(hasher, ":%d", sig)
		}
		hasher.Write([]byte("\x00"))
	}
	return hex.EncodeToString(hasher.Sum(nil))
}
