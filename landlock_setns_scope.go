package task

import (
	"crypto/sha256"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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
	mu sync.RWMutex

	namespaces     map[string]*namespaceNode
	namespaceOrder []string
	processes      map[int]*processState
	processOrder   []int

	switches []SetnsRecord
	deliver  []SignalRecord
	failures int

	nextSwitchSeq int
	nextSignalSeq int
}

type namespaceNode struct {
	name   string
	parent string
	layers []ScopeLayer
}

type processState struct {
	pid        int
	namespace  string
	origin     string
	parent     int
	layers     []ScopeLayer
	signals    []int
	restricted bool
	closed     bool
}

// NewSetnsSignalScope creates an empty scope.
func NewSetnsSignalScope() *SetnsSignalScope {
	return &SetnsSignalScope{
		namespaces:    make(map[string]*namespaceNode),
		processes:     make(map[int]*processState),
		nextSwitchSeq: 1,
		nextSignalSeq: 1,
	}
}

// AddNamespace registers one namespace under its parent; an empty parent marks
// a root namespace.
func (s *SetnsSignalScope) AddNamespace(name, parent string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitialized()

	name = strings.TrimSpace(name)
	parent = strings.TrimSpace(parent)
	if name == "" {
		return ErrInvalidNamespace
	}
	if _, exists := s.namespaces[name]; exists {
		return ErrNamespaceExists
	}
	if parent == name {
		return ErrInvalidNamespace
	}
	if parent != "" {
		if _, exists := s.namespaces[parent]; !exists {
			return ErrNamespaceNotFound
		}
		if s.namespaceHasAncestor(parent, name) {
			return ErrInvalidNamespace
		}
	}

	s.namespaces[name] = &namespaceNode{name: name, parent: parent}
	s.namespaceOrder = append(s.namespaceOrder, name)
	return nil
}

// CreateProcess registers one process inside a namespace and records its
// parent process; a zero parent means the process has no parent.
func (s *SetnsSignalScope) CreateProcess(pid int, ns string, parent int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitialized()

	if _, exists := s.processes[pid]; exists {
		return ErrProcessNotFound
	}
	node, exists := s.namespaces[ns]
	if !exists {
		return ErrNamespaceNotFound
	}
	if parent == pid {
		return ErrInvalidProcess
	}
	if parent != 0 {
		if _, exists := s.processes[parent]; !exists {
			return ErrProcessNotFound
		}
	}
	chain, err := s.namespaceChain(node.name)
	if err != nil {
		return ErrNamespaceNotFound
	}
	layers := make([]ScopeLayer, 0)
	for _, ancestor := range chain {
		layers = appendUniqueLayers(layers, ancestor.layers)
	}
	signals, restricted := effectiveSignals(layers)
	ps := &processState{
		pid:        pid,
		namespace:  ns,
		origin:     ns,
		parent:     parent,
		layers:     layers,
		signals:    signals,
		restricted: restricted,
	}
	s.processes[pid] = ps
	s.processOrder = append(s.processOrder, pid)
	return nil
}

// Restrict adds restriction layers to the namespace of one process. Layers can
// only be added, never removed, and an invalid layer rejects the whole call.
func (s *SetnsSignalScope) Restrict(pid int, layers []ScopeLayer) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	ps, exists := s.processes[pid]
	if !exists {
		return ErrProcessNotFound
	}
	normalized, err := normalizeLayers(layers)
	if err != nil {
		return err
	}

	changed := false
	candidate := cloneLayers(ps.layers)
	for _, layer := range normalized {
		if !containsLayer(candidate, layer) {
			candidate = append(candidate, layer)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	signals, restricted := effectiveSignals(candidate)
	ps.layers = candidate
	ps.signals = signals
	ps.restricted = restricted
	return nil
}

// EnterNamespace moves one process into a namespace and rebuilds its signal
// domain in the same step.
func (s *SetnsSignalScope) EnterNamespace(pid int, ns string) (DomainView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitialized()

	ps, exists := s.processes[pid]
	if !exists {
		return DomainView{}, ErrProcessNotFound
	}
	target, exists := s.namespaces[ns]
	if !exists {
		return DomainView{}, ErrNamespaceNotFound
	}
	if target.name == ps.namespace && !ps.closed {
		return s.domainView(ps), nil
	}

	oldView := s.domainView(ps)
	if _, err := s.namespaceChain(ps.origin); err != nil {
		s.recordRecomputeFailure(ps, target.name, oldView)
		return DomainView{}, ErrRecomputeFailed
	}
	candidate := cloneLayers(ps.layers)
	chain, err := s.namespaceChain(target.name)
	if err != nil {
		s.recordRecomputeFailure(ps, target.name, oldView)
		return DomainView{}, ErrRecomputeFailed
	}
	if !chainContainsNamespace(chain, ps.origin) {
		return DomainView{}, ErrNamespaceMismatch
	}
	for _, ancestor := range chain {
		candidate = appendUniqueLayers(candidate, ancestor.layers)
	}
	signals, restricted := effectiveSignals(candidate)
	newView := s.domainViewFor(processState{
		pid:        ps.pid,
		namespace:  target.name,
		origin:     ps.origin,
		parent:     ps.parent,
		layers:     candidate,
		signals:    signals,
		restricted: restricted,
	})
	if newView.Fingerprint == "" {
		s.recordRecomputeFailure(ps, target.name, oldView)
		return DomainView{}, ErrRecomputeFailed
	}

	ps.namespace = target.name
	ps.layers = candidate
	ps.signals = signals
	ps.restricted = restricted
	ps.closed = false
	s.switches = append(s.switches, SetnsRecord{
		Seq:        s.nextSwitchSeq,
		PID:        ps.pid,
		FromNS:     oldView.Namespace,
		ToNS:       target.name,
		FromDomain: oldView.Fingerprint,
		ToDomain:   newView.Fingerprint,
		OK:         true,
	})
	s.nextSwitchSeq++
	return newView, nil
}

// SendSignal decides whether the sender may deliver sig to the target and
// records the outcome.
func (s *SetnsSignalScope) SendSignal(from, to int, sig int, tick int64) (Verdict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitialized()

	fromPS, fromExists := s.processes[from]
	if !fromExists {
		return Verdict{
			Signal:  sig,
			Tick:    tick,
			FromPID: from,
			ToPID:   to,
			Reason:  "sender process is not registered",
		}, ErrProcessNotFound
	}
	toPS, toExists := s.processes[to]
	if !toExists {
		return Verdict{
			Signal:     sig,
			Tick:       tick,
			FromPID:    from,
			ToPID:      to,
			FromDomain: fromPS.fingerprint(),
			Reason:     "target process is not registered",
		}, ErrProcessNotFound
	}

	fromView := s.domainView(fromPS)
	toView := s.domainView(toPS)
	allowed := false
	reason := ""
	switch {
	case fromPS.closed || toPS.closed:
		reason = "process domain is closed after a failed recompute"
	case sig <= 0:
		reason = "signal number must be positive"
	case !s.namespaceHasAncestor(fromPS.namespace, toPS.namespace):
		reason = "target namespace is not on the sender's descendant chain"
	case !domainAllowsSignal(fromPS, sig):
		reason = "signal is outside the sender's restricted domain"
	case !domainAllowsSignal(toPS, sig):
		reason = "signal is outside the target's restricted domain"
	default:
		allowed = true
		reason = "signal is allowed by both process domains in the namespace scope"
	}

	s.deliver = append(s.deliver, SignalRecord{
		Seq:     s.nextSignalSeq,
		From:    from,
		To:      to,
		Signal:  sig,
		Allowed: allowed,
		Reason:  reason,
	})
	s.nextSignalSeq++
	verdict := Verdict{
		Allowed:    allowed,
		Signal:     sig,
		Tick:       tick,
		FromPID:    from,
		ToPID:      to,
		FromDomain: fromView.Fingerprint,
		ToDomain:   toView.Fingerprint,
		Reason:     reason,
	}
	if !allowed {
		return verdict, ErrScopeDenied
	}
	return verdict, nil
}

// DomainOf reports the current domain view of one process.
func (s *SetnsSignalScope) DomainOf(pid int) (DomainView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	ps, exists := s.processes[pid]
	if !exists {
		return DomainView{}, ErrProcessNotFound
	}
	return s.domainView(ps), nil
}

// CheckPair reports whether the sender may deliver signals to the target at
// all, without creating a record.
func (s *SetnsSignalScope) CheckPair(from, to int) (bool, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	fromPS, fromExists := s.processes[from]
	if !fromExists {
		return false, "sender process is not registered"
	}
	toPS, toExists := s.processes[to]
	if !toExists {
		return false, "target process is not registered"
	}
	if fromPS.closed || toPS.closed {
		return false, "process domain is closed after a failed recompute"
	}
	if !s.namespaceHasAncestor(fromPS.namespace, toPS.namespace) {
		return false, "target namespace is not on the sender's descendant chain"
	}
	if !domainsShareSignal(fromPS, toPS) {
		return false, "process domains share no sendable signals"
	}
	return true, "process domains share at least one signal inside the namespace scope"
}

// Snapshot returns a copy of the namespace tree, process domains, switch
// records, delivery records and failure count.
func (s *SetnsSignalScope) Snapshot() (Snapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snapshot := Snapshot{
		Namespaces: make([]NamespaceRecord, 0, len(s.namespaceOrder)),
		Processes:  make([]ProcessRecord, 0, len(s.processOrder)),
		Switches:   cloneSetnsRecords(s.switches),
		Signals:    cloneSignalRecords(s.deliver),
		Failures:   s.failures,
	}
	for _, name := range s.namespaceOrder {
		node := s.namespaces[name]
		if node == nil {
			continue
		}
		snapshot.Namespaces = append(snapshot.Namespaces, NamespaceRecord{
			Name:   node.name,
			Parent: node.parent,
			Layers: cloneLayers(node.layers),
		})
	}
	for _, pid := range s.processOrder {
		ps := s.processes[pid]
		if ps == nil {
			continue
		}
		snapshot.Processes = append(snapshot.Processes, ProcessRecord{
			PID:       ps.pid,
			Namespace: ps.namespace,
			Origin:    ps.origin,
			Parent:    ps.parent,
			Layers:    cloneLayers(ps.layers),
			Closed:    ps.closed,
		})
	}
	return snapshot, nil
}

// Restore replaces the scope content with snapshot data.
func (s *SetnsSignalScope) Restore(snapshot Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	namespaces := make(map[string]*namespaceNode, len(snapshot.Namespaces))
	namespaceOrder := make([]string, 0, len(snapshot.Namespaces))
	for _, record := range snapshot.Namespaces {
		name := strings.TrimSpace(record.Name)
		parent := strings.TrimSpace(record.Parent)
		if name == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := namespaces[name]; exists {
			return ErrInvalidSnapshot
		}
		layers, err := normalizeLayers(record.Layers)
		if err != nil {
			return ErrInvalidSnapshot
		}
		namespaces[name] = &namespaceNode{name: name, parent: parent, layers: layers}
		namespaceOrder = append(namespaceOrder, name)
	}
	for _, node := range namespaces {
		if node.parent == "" {
			continue
		}
		if node.parent == node.name {
			return ErrInvalidSnapshot
		}
		if _, exists := namespaces[node.parent]; !exists {
			return ErrInvalidSnapshot
		}
	}
	for _, name := range namespaceOrder {
		if _, err := namespaceChainFrom(namespaces, name); err != nil {
			return ErrInvalidSnapshot
		}
	}

	processes := make(map[int]*processState, len(snapshot.Processes))
	processOrder := make([]int, 0, len(snapshot.Processes))
	for _, record := range snapshot.Processes {
		if _, exists := processes[record.PID]; exists {
			return ErrInvalidSnapshot
		}
		if _, exists := namespaces[record.Namespace]; !exists {
			return ErrInvalidSnapshot
		}
		if _, exists := namespaces[record.Origin]; !exists {
			return ErrInvalidSnapshot
		}
		if record.Parent == record.PID {
			return ErrInvalidSnapshot
		}
		layers, err := normalizeLayers(record.Layers)
		if err != nil {
			return ErrInvalidSnapshot
		}
		chain, err := namespaceChainFrom(namespaces, record.Namespace)
		if err != nil {
			return ErrInvalidSnapshot
		}
		descendsFromOrigin := false
		for _, ancestor := range chain {
			if ancestor.name == record.Origin {
				descendsFromOrigin = true
				break
			}
		}
		if !descendsFromOrigin {
			return ErrInvalidSnapshot
		}
		for _, ancestor := range chain {
			layers = appendUniqueLayers(layers, ancestor.layers)
		}
		signals, restricted := effectiveSignals(layers)
		processes[record.PID] = &processState{
			pid:        record.PID,
			namespace:  record.Namespace,
			origin:     record.Origin,
			parent:     record.Parent,
			layers:     layers,
			signals:    signals,
			restricted: restricted,
			closed:     record.Closed,
		}
		processOrder = append(processOrder, record.PID)
	}
	for _, record := range snapshot.Processes {
		if record.Parent != 0 {
			if _, exists := processes[record.Parent]; !exists {
				return ErrInvalidSnapshot
			}
		}
	}
	for _, pid := range processOrder {
		current := processes[pid].parent
		for steps := 0; current != 0; steps++ {
			if steps > len(processes) {
				return ErrInvalidSnapshot
			}
			parent, exists := processes[current]
			if !exists {
				return ErrInvalidSnapshot
			}
			current = parent.parent
		}
	}

	switches := cloneSetnsRecords(snapshot.Switches)
	lastSwitchSeq := 0
	failedSwitches := 0
	for i := range switches {
		record := &switches[i]
		if record.Seq <= lastSwitchSeq ||
			record.FromDomain == "" ||
			record.ToDomain == "" {
			return ErrInvalidSnapshot
		}
		lastSwitchSeq = record.Seq
		if _, exists := processes[record.PID]; !exists {
			return ErrInvalidSnapshot
		}
		if _, exists := namespaces[record.FromNS]; !exists {
			return ErrInvalidSnapshot
		}
		if _, exists := namespaces[record.ToNS]; !exists {
			return ErrInvalidSnapshot
		}
		if !record.OK {
			failedSwitches++
		}
	}
	if snapshot.Failures < 0 || snapshot.Failures != failedSwitches {
		return ErrInvalidSnapshot
	}

	deliveries := cloneSignalRecords(snapshot.Signals)
	lastSignalSeq := 0
	for i := range deliveries {
		record := &deliveries[i]
		if record.Seq <= lastSignalSeq ||
			record.Reason == "" {
			return ErrInvalidSnapshot
		}
		lastSignalSeq = record.Seq
		if _, exists := processes[record.From]; !exists {
			return ErrInvalidSnapshot
		}
		if _, exists := processes[record.To]; !exists {
			return ErrInvalidSnapshot
		}
	}

	for _, record := range snapshot.Processes {
		ps := processes[record.PID]
		if ps.namespace == ps.origin {
			continue
		}
		if !hasSuccessfulSwitchPath(switches, ps.pid, ps.origin, ps.namespace) {
			return ErrInvalidSnapshot
		}
	}

	s.namespaces = namespaces
	s.namespaceOrder = namespaceOrder
	s.processes = processes
	s.processOrder = processOrder
	s.switches = switches
	s.deliver = deliveries
	s.failures = snapshot.Failures
	s.nextSwitchSeq = lastSwitchSeq + 1
	s.nextSignalSeq = lastSignalSeq + 1
	return nil
}

// Stats summarizes the scope content and the recorded decisions.
func (s *SetnsSignalScope) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := Stats{
		Namespaces:     len(s.namespaces),
		Processes:      len(s.processes),
		SwitchFailures: s.failures,
	}
	for _, record := range s.switches {
		if record.OK {
			stats.Switches++
		}
	}
	for _, record := range s.deliver {
		if record.Allowed {
			stats.Allowed++
		} else {
			stats.Denied++
		}
	}
	return stats
}

func (s *SetnsSignalScope) recordRecomputeFailure(ps *processState, target string, oldView DomainView) {
	ps.closed = true
	s.failures++
	s.switches = append(s.switches, SetnsRecord{
		Seq:        s.nextSwitchSeq,
		PID:        ps.pid,
		FromNS:     oldView.Namespace,
		ToNS:       target,
		FromDomain: oldView.Fingerprint,
		ToDomain:   oldView.Fingerprint,
		OK:         false,
	})
	s.nextSwitchSeq++
}

func (s *SetnsSignalScope) ensureInitialized() {
	if s.namespaces == nil {
		s.namespaces = make(map[string]*namespaceNode)
	}
	if s.processes == nil {
		s.processes = make(map[int]*processState)
	}
	if s.nextSwitchSeq == 0 {
		s.nextSwitchSeq = 1
	}
	if s.nextSignalSeq == 0 {
		s.nextSignalSeq = 1
	}
}

func (s *SetnsSignalScope) namespaceHasAncestor(ancestor, namespace string) bool {
	if ancestor == "" || namespace == "" {
		return false
	}
	current := namespace
	for steps := 0; steps <= len(s.namespaces); steps++ {
		if current == ancestor {
			return true
		}
		node, exists := s.namespaces[current]
		if !exists {
			return false
		}
		current = node.parent
		if current == "" {
			return false
		}
	}
	return false
}

func (s *SetnsSignalScope) namespaceChain(namespace string) ([]*namespaceNode, error) {
	return namespaceChainFrom(s.namespaces, namespace)
}

func (s *SetnsSignalScope) domainView(ps *processState) DomainView {
	return s.domainViewFor(*ps)
}

func (s *SetnsSignalScope) domainViewFor(ps processState) DomainView {
	return DomainView{
		PID:         ps.pid,
		Namespace:   ps.namespace,
		Parent:      ps.parent,
		Layers:      cloneLayers(ps.layers),
		Signals:     cloneSignals(ps.signals),
		Restricted:  ps.restricted,
		Fingerprint: ps.fingerprint(),
		Closed:      ps.closed,
	}
}

func (ps *processState) fingerprint() string {
	return domainFingerprint(ps.pid, ps.namespace, ps.parent, ps.layers, ps.signals, ps.restricted)
}

func domainFingerprint(pid int, namespace string, parent int, layers []ScopeLayer, signals []int, restricted bool) string {
	canonicalLayers := cloneLayers(layers)
	sort.Slice(canonicalLayers, func(i, j int) bool {
		if canonicalLayers[i].Name != canonicalLayers[j].Name {
			return canonicalLayers[i].Name < canonicalLayers[j].Name
		}
		return compareSignals(canonicalLayers[i].Signals, canonicalLayers[j].Signals) < 0
	})
	canonicalSignals := cloneSignals(signals)
	sort.Ints(canonicalSignals)

	var builder strings.Builder
	writeIntField(&builder, "pid", pid)
	writeStringField(&builder, "namespace", namespace)
	writeIntField(&builder, "parent", parent)
	builder.WriteString("restricted=")
	builder.WriteString(strconv.FormatBool(restricted))
	builder.WriteByte(';')
	builder.WriteString("layers=")
	builder.WriteString(strconv.Itoa(len(canonicalLayers)))
	builder.WriteByte(';')
	for _, layer := range canonicalLayers {
		writeStringField(&builder, "name", layer.Name)
		builder.WriteString("signals=")
		builder.WriteString(strconv.Itoa(len(layer.Signals)))
		builder.WriteByte(';')
		for _, signal := range layer.Signals {
			builder.WriteString(strconv.Itoa(signal))
			builder.WriteByte(',')
		}
		builder.WriteByte('|')
	}
	builder.WriteString("signals=")
	builder.WriteString(strconv.Itoa(len(canonicalSignals)))
	builder.WriteByte(';')
	for _, signal := range canonicalSignals {
		builder.WriteString(strconv.Itoa(signal))
		builder.WriteByte(',')
	}
	sum := sha256.Sum256([]byte(builder.String()))
	return hexString(sum[:])
}

func hexString(data []byte) string {
	const digits = "0123456789abcdef"
	var builder strings.Builder
	builder.Grow(len(data) * 2)
	for _, value := range data {
		builder.WriteByte(digits[value>>4])
		builder.WriteByte(digits[value&0x0f])
	}
	return builder.String()
}

func writeIntField(builder *strings.Builder, name string, value int) {
	builder.WriteString(name)
	builder.WriteByte('=')
	builder.WriteString(strconv.Itoa(value))
	builder.WriteByte(';')
}

func writeStringField(builder *strings.Builder, name, value string) {
	builder.WriteString(name)
	builder.WriteByte('=')
	builder.WriteString(strconv.Itoa(len(value)))
	builder.WriteByte(':')
	builder.WriteString(value)
	builder.WriteByte(';')
}

func namespaceChainFrom(namespaces map[string]*namespaceNode, namespace string) ([]*namespaceNode, error) {
	if namespace == "" {
		return nil, ErrNamespaceNotFound
	}
	nodes := make([]*namespaceNode, 0)
	seen := make(map[string]struct{})
	current := namespace
	for steps := 0; steps <= len(namespaces); steps++ {
		if _, duplicate := seen[current]; duplicate {
			return nil, ErrInvalidNamespace
		}
		node, exists := namespaces[current]
		if !exists {
			return nil, ErrNamespaceNotFound
		}
		seen[current] = struct{}{}
		nodes = append(nodes, node)
		if node.parent == "" {
			for left, right := 0, len(nodes)-1; left < right; left, right = left+1, right-1 {
				nodes[left], nodes[right] = nodes[right], nodes[left]
			}
			return nodes, nil
		}
		current = node.parent
	}
	return nil, ErrInvalidNamespace
}

func chainContainsNamespace(chain []*namespaceNode, namespace string) bool {
	for _, node := range chain {
		if node.name == namespace {
			return true
		}
	}
	return false
}

func normalizeLayers(layers []ScopeLayer) ([]ScopeLayer, error) {
	normalized := make([]ScopeLayer, 0, len(layers))
	for _, layer := range layers {
		layer.Name = strings.TrimSpace(layer.Name)
		if layer.Name == "" {
			return nil, ErrInvalidLayer
		}
		layer.Signals = cloneSignals(layer.Signals)
		sort.Ints(layer.Signals)
		deduped := layer.Signals[:0]
		for _, signal := range layer.Signals {
			if signal <= 0 {
				return nil, ErrInvalidLayer
			}
			if len(deduped) == 0 || deduped[len(deduped)-1] != signal {
				deduped = append(deduped, signal)
			}
		}
		layer.Signals = deduped
		if !containsLayer(normalized, layer) {
			normalized = append(normalized, layer)
		}
	}
	return normalized, nil
}

func cloneLayers(layers []ScopeLayer) []ScopeLayer {
	if layers == nil {
		return nil
	}
	cloned := make([]ScopeLayer, len(layers))
	for i := range layers {
		cloned[i] = ScopeLayer{
			Name:    layers[i].Name,
			Signals: cloneSignals(layers[i].Signals),
		}
	}
	return cloned
}

func cloneSignals(signals []int) []int {
	if signals == nil {
		return nil
	}
	return append([]int(nil), signals...)
}

func appendUniqueLayers(target []ScopeLayer, layers []ScopeLayer) []ScopeLayer {
	for _, layer := range layers {
		if !containsLayer(target, layer) {
			target = append(target, cloneLayer(layer))
		}
	}
	return target
}

func cloneLayer(layer ScopeLayer) ScopeLayer {
	return ScopeLayer{Name: layer.Name, Signals: cloneSignals(layer.Signals)}
}

func containsLayer(layers []ScopeLayer, candidate ScopeLayer) bool {
	for i := range layers {
		if layers[i].Name != candidate.Name {
			continue
		}
		if equalSignals(layers[i].Signals, candidate.Signals) {
			return true
		}
	}
	return false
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

func compareSignals(left, right []int) int {
	for i := 0; i < len(left) && i < len(right); i++ {
		if left[i] < right[i] {
			return -1
		}
		if left[i] > right[i] {
			return 1
		}
	}
	switch {
	case len(left) < len(right):
		return -1
	case len(left) > len(right):
		return 1
	default:
		return 0
	}
}

func effectiveSignals(layers []ScopeLayer) ([]int, bool) {
	var current []int
	restricted := false
	for _, layer := range layers {
		if len(layer.Signals) == 0 {
			continue
		}
		if !restricted {
			current = cloneSignals(layer.Signals)
			restricted = true
			continue
		}
		current = intersectSignals(current, layer.Signals)
	}
	if !restricted {
		return nil, false
	}
	if current == nil {
		current = []int{}
	}
	return current, true
}

func intersectSignals(left, right []int) []int {
	leftIndex, rightIndex := 0, 0
	result := make([]int, 0, len(left))
	for leftIndex < len(left) && rightIndex < len(right) {
		switch {
		case left[leftIndex] < right[rightIndex]:
			leftIndex++
		case left[leftIndex] > right[rightIndex]:
			rightIndex++
		default:
			result = append(result, left[leftIndex])
			leftIndex++
			rightIndex++
		}
	}
	return result
}

func domainAllowsSignal(ps *processState, signal int) bool {
	if signal <= 0 {
		return false
	}
	if !ps.restricted {
		return true
	}
	index := sort.SearchInts(ps.signals, signal)
	return index < len(ps.signals) && ps.signals[index] == signal
}

func domainsShareSignal(from, to *processState) bool {
	if !from.restricted && !to.restricted {
		return true
	}
	if !from.restricted {
		return to.restricted && len(to.signals) > 0
	}
	if !to.restricted {
		return len(from.signals) > 0
	}
	return len(intersectSignals(from.signals, to.signals)) > 0
}

func hasSuccessfulSwitchPath(switches []SetnsRecord, pid int, origin, namespace string) bool {
	reachable := map[string]bool{origin: true}
	for {
		changed := false
		for _, record := range switches {
			if record.PID != pid || !record.OK || !reachable[record.FromNS] {
				continue
			}
			if !reachable[record.ToNS] {
				reachable[record.ToNS] = true
				changed = true
			}
		}
		if !changed {
			return reachable[namespace]
		}
	}
}

func cloneSetnsRecords(records []SetnsRecord) []SetnsRecord {
	if records == nil {
		return nil
	}
	return append([]SetnsRecord(nil), records...)
}

func cloneSignalRecords(records []SignalRecord) []SignalRecord {
	if records == nil {
		return nil
	}
	return append([]SignalRecord(nil), records...)
}
