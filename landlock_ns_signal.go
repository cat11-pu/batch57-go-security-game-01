package task

import (
	"errors"
	"sort"
	"sync"
)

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

var knownLayers = map[string]struct{}{
	LayerSignals: {},
	LayerPtrace:  {},
	LayerMount:   {},
	LayerNet:     {},
}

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

type processKey struct {
	namespace string
	pid       int
}

type processState struct {
	pid       int
	namespace string
	parent    int
	layers    []string
	init      bool
	exited    bool
}

// NamespaceSignalScope keeps the pid namespace tree, registers processes under
// their namespaces and judges signal delivery by domain chain and namespace
// tier.
type NamespaceSignalScope struct {
	mu sync.RWMutex

	namespaces []NamespaceRecord
	namespace  map[string]int

	processes    map[processKey]*processState
	processOrder []processKey

	collateral []CollateralRecord
	allowed    int
	denied     int
}

// NewNamespaceSignalScope creates an empty scope.
func NewNamespaceSignalScope() *NamespaceSignalScope {
	return &NamespaceSignalScope{
		namespace: make(map[string]int),
		processes: make(map[processKey]*processState),
	}
}

// AddNamespace registers one pid namespace under its parent; an empty parent
// marks the root namespace, which has to be registered first.
func (s *NamespaceSignalScope) AddNamespace(ns, parent string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if ns == "" {
		return ErrNamespaceNotFound
	}
	if _, ok := s.namespace[ns]; ok {
		return ErrNamespaceExists
	}
	if parent == "" {
		if len(s.namespaces) != 0 {
			return ErrNamespaceExists
		}
	} else if _, ok := s.namespace[parent]; !ok {
		return ErrNamespaceNotFound
	}

	s.namespace[ns] = len(s.namespaces)
	s.namespaces = append(s.namespaces, NamespaceRecord{Name: ns, Parent: parent})
	return nil
}

// CreateProcess registers one process inside a namespace and records its
// parent process; a zero parent means the process has no parent.
func (s *NamespaceSignalScope) CreateProcess(pid int, ns string, parent int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.namespace[ns]; !ok {
		return ErrNamespaceNotFound
	}
	key := processKey{namespace: ns, pid: pid}
	if _, ok := s.processes[key]; ok {
		return ErrProcessExists
	}
	if parent != 0 {
		parentKey := processKey{namespace: ns, pid: parent}
		p, ok := s.processes[parentKey]
		if !ok || p.exited {
			return ErrProcessNotFound
		}
	}

	s.processes[key] = &processState{
		pid:       pid,
		namespace: ns,
		parent:    parent,
	}
	s.processOrder = append(s.processOrder, key)
	return nil
}

// Restrict appends restriction layers to the domain chain of one process.
// Layers can only grow and keep their registration order.
func (s *NamespaceSignalScope) Restrict(pid int, layers []ScopeLayer) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	p := s.processByPIDLocked(pid)
	if p == nil || p.exited {
		return ErrProcessNotFound
	}
	if len(layers) == 0 {
		return ErrInvalidLayer
	}
	for _, layer := range layers {
		if _, ok := knownLayers[layer.Name]; !ok {
			return ErrInvalidLayer
		}
	}

	present := make(map[string]struct{}, len(p.layers))
	for _, name := range p.layers {
		present[name] = struct{}{}
	}
	for _, layer := range layers {
		if _, ok := present[layer.Name]; ok {
			continue
		}
		p.layers = append(p.layers, layer.Name)
		present[layer.Name] = struct{}{}
	}
	return nil
}

// SendSignal decides whether the sender may deliver sig to the target and
// records the outcome.
func (s *NamespaceSignalScope) SendSignal(from, to int, sig int, tick int64) (Verdict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	verdict := Verdict{
		Signal:  sig,
		Tick:    tick,
		FromPID: from,
		ToPID:   to,
	}
	if sig <= 0 {
		verdict.Reason = ReasonInvalidSignal
		return verdict, ErrInvalidSignal
	}

	sender := s.processByPIDLocked(from)
	target := s.processByPIDLocked(to)
	if sender != nil {
		verdict.FromNamespace = sender.namespace
	}
	if target != nil {
		verdict.ToNamespace = target.namespace
	}
	if sender == nil || sender.exited || target == nil || target.exited {
		verdict.Reason = ReasonProcessNotFound
		return verdict, ErrProcessNotFound
	}
	if !sameDomain(sender.layers, target.layers) {
		return s.denyLocked(verdict, ReasonScopeDenied, ErrScopeDenied)
	}

	if target.init {
		if !s.isAncestorLocked(sender.namespace, target.namespace) {
			return s.denyLocked(verdict, ReasonInitProtected, ErrInitProtected)
		}
		return s.allowInitLocked(verdict, target, tick)
	}

	if sender.namespace != target.namespace && !s.isAncestorLocked(sender.namespace, target.namespace) {
		return s.denyLocked(verdict, ReasonNamespaceMismatch, ErrNamespaceMismatch)
	}

	s.allowed++
	verdict.Allowed = true
	verdict.Reason = ReasonAllowed
	return verdict, nil
}

// MarkInit marks one process as the init of its namespace.
func (s *NamespaceSignalScope) MarkInit(pid int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	p := s.processByPIDLocked(pid)
	if p == nil || p.exited {
		return ErrProcessNotFound
	}
	p.init = true
	return nil
}

// NamespaceOf reports the namespace of the first process registered with pid.
func (s *NamespaceSignalScope) NamespaceOf(pid int) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, key := range s.processOrder {
		if key.pid == pid {
			return key.namespace, true
		}
	}
	return "", false
}

// CheckPair reports whether a delivery between two processes would be allowed
// and why, without recording anything.
func (s *NamespaceSignalScope) CheckPair(from, to int) (bool, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	sender := s.processByPIDLocked(from)
	target := s.processByPIDLocked(to)
	if sender == nil || sender.exited || target == nil || target.exited {
		return false, ReasonProcessNotFound
	}
	if !sameDomain(sender.layers, target.layers) {
		return false, ReasonScopeDenied
	}
	if target.init {
		if !s.isAncestorLocked(sender.namespace, target.namespace) {
			return false, ReasonInitProtected
		}
		return true, ReasonAllowed
	}
	if sender.namespace != target.namespace && !s.isAncestorLocked(sender.namespace, target.namespace) {
		return false, ReasonNamespaceMismatch
	}
	return true, ReasonAllowed
}

// Snapshot copies the namespace tree, process ownership, domain chains, init
// flags and collateral records.
func (s *NamespaceSignalScope) Snapshot() (Snapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snap := Snapshot{
		Namespaces: append([]NamespaceRecord(nil), s.namespaces...),
		Collateral: append([]CollateralRecord(nil), s.collateral...),
		Allowed:    s.allowed,
		Denied:     s.denied,
	}
	snap.Processes = make([]ProcessRecord, 0, len(s.processOrder))
	for _, key := range s.processOrder {
		p := s.processes[key]
		if p == nil {
			continue
		}
		snap.Processes = append(snap.Processes, ProcessRecord{
			PID:       p.pid,
			Namespace: p.namespace,
			Parent:    p.parent,
			Layers:    append([]string(nil), p.layers...),
			Init:      p.init,
			Exited:    p.exited,
		})
	}
	return snap, nil
}

// Restore replaces the scope state with the snapshot content.
func (s *NamespaceSignalScope) Restore(snap Snapshot) error {
	restored, err := buildScopeFromSnapshot(snap)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.namespaces = restored.namespaces
	s.namespace = restored.namespace
	s.processes = restored.processes
	s.processOrder = restored.processOrder
	s.collateral = restored.collateral
	s.allowed = restored.allowed
	s.denied = restored.denied
	return nil
}

// Stats summarizes namespaces, processes and delivery outcomes.
func (s *NamespaceSignalScope) Stats() SignalStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := SignalStats{
		Namespaces: len(s.namespaces),
		Processes:  len(s.processOrder),
		Allowed:    s.allowed,
		Denied:     s.denied,
		Collateral: len(s.collateral),
	}
	for _, key := range s.processOrder {
		if p := s.processes[key]; p != nil && p.init {
			stats.Init++
		}
	}
	return stats
}

func (s *NamespaceSignalScope) processByPIDLocked(pid int) *processState {
	for _, key := range s.processOrder {
		if key.pid == pid {
			return s.processes[key]
		}
	}
	return nil
}

func (s *NamespaceSignalScope) isAncestorLocked(ancestor, descendant string) bool {
	if ancestor == descendant || ancestor == "" || descendant == "" {
		return false
	}
	current := descendant
	for {
		idx, ok := s.namespace[current]
		if !ok {
			return false
		}
		parent := s.namespaces[idx].Parent
		if parent == "" {
			return false
		}
		if parent == ancestor {
			return true
		}
		current = parent
	}
}

func (s *NamespaceSignalScope) denyLocked(verdict Verdict, reason string, err error) (Verdict, error) {
	s.denied++
	verdict.Allowed = false
	verdict.Reason = reason
	return verdict, err
}

func (s *NamespaceSignalScope) allowInitLocked(verdict Verdict, initProcess *processState, tick int64) (Verdict, error) {
	namespace := initProcess.namespace
	initPID := initProcess.pid

	collateral := make([]CollateralRecord, 0)
	for _, key := range s.processOrder {
		p := s.processes[key]
		if p == nil || p.exited || p.namespace != namespace {
			continue
		}
		collateral = append(collateral, CollateralRecord{
			PID:       p.pid,
			Namespace: p.namespace,
			InitPID:   initPID,
			Tick:      tick,
		})
	}
	sort.Slice(collateral, func(i, j int) bool {
		return collateral[i].PID < collateral[j].PID
	})
	for _, key := range s.processOrder {
		p := s.processes[key]
		if p != nil && p.namespace == namespace {
			p.exited = true
		}
	}
	s.collateral = append(s.collateral, collateral...)

	s.allowed++
	verdict.Allowed = true
	verdict.Reason = ReasonAllowed
	return verdict, nil
}

func sameDomain(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func buildScopeFromSnapshot(snap Snapshot) (*NamespaceSignalScope, error) {
	restored := NewNamespaceSignalScope()
	for _, rec := range snap.Namespaces {
		if rec.Name == "" {
			return nil, ErrInvalidSnapshot
		}
		if _, ok := restored.namespace[rec.Name]; ok {
			return nil, ErrInvalidSnapshot
		}
		restored.namespace[rec.Name] = len(restored.namespaces)
		restored.namespaces = append(restored.namespaces, rec)
	}
	if len(restored.namespaces) != 0 {
		roots := 0
		for _, rec := range restored.namespaces {
			if rec.Parent == "" {
				roots++
				continue
			}
			if _, ok := restored.namespace[rec.Parent]; !ok {
				return nil, ErrInvalidSnapshot
			}
		}
		if roots != 1 {
			return nil, ErrInvalidSnapshot
		}
		for _, rec := range restored.namespaces {
			seen := make(map[string]struct{})
			current := rec.Name
			for {
				if _, ok := seen[current]; ok {
					return nil, ErrInvalidSnapshot
				}
				seen[current] = struct{}{}
				parent := restored.namespaces[restored.namespace[current]].Parent
				if parent == "" {
					break
				}
				current = parent
			}
		}
	}

	for _, rec := range snap.Processes {
		if _, ok := restored.namespace[rec.Namespace]; !ok {
			return nil, ErrInvalidSnapshot
		}
		key := processKey{namespace: rec.Namespace, pid: rec.PID}
		if _, ok := restored.processes[key]; ok {
			return nil, ErrInvalidSnapshot
		}
		layers := append([]string(nil), rec.Layers...)
		for _, layer := range layers {
			if _, ok := knownLayers[layer]; !ok {
				return nil, ErrInvalidSnapshot
			}
		}
		restored.processes[key] = &processState{
			pid:       rec.PID,
			namespace: rec.Namespace,
			parent:    rec.Parent,
			layers:    layers,
			init:      rec.Init,
			exited:    rec.Exited,
		}
		restored.processOrder = append(restored.processOrder, key)
	}
	for _, rec := range snap.Processes {
		if rec.Parent == 0 {
			continue
		}
		parentKey := processKey{namespace: rec.Namespace, pid: rec.Parent}
		if _, ok := restored.processes[parentKey]; !ok {
			return nil, ErrInvalidSnapshot
		}
	}

	if snap.Allowed < 0 || snap.Denied < 0 {
		return nil, ErrInvalidSnapshot
	}
	restored.collateral = append([]CollateralRecord(nil), snap.Collateral...)
	restored.allowed = snap.Allowed
	restored.denied = snap.Denied
	return restored, nil
}
