package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrAdvisoryNotFound reports a blank advisory identifier or one that is not
	// registered in the graph.
	ErrAdvisoryNotFound = errors.New("advisory not found")
	// ErrAdvisoryExists reports an advisory identifier that is already registered.
	ErrAdvisoryExists = errors.New("advisory already registered")
	// ErrWithdrawnSource reports a supersede whose source advisory has already
	// been withdrawn.
	ErrWithdrawnSource = errors.New("supersede source is withdrawn")
	// ErrMultipleSuccessors reports a second supersede issued from the same
	// advisory.
	ErrMultipleSuccessors = errors.New("advisory already has a successor")
	// ErrCycle reports a supersede that would close a cycle in the graph.
	ErrCycle = errors.New("supersede cycle")
	// ErrDanglingSupersede reports a chain edge that points to an advisory that
	// is not registered, so the whole chain is unusable.
	ErrDanglingSupersede = errors.New("supersede target is not registered")
	// ErrChainTooLong reports a supersede or a resolution whose chain exceeds
	// the configured node budget.
	ErrChainTooLong = errors.New("supersede chain exceeds the node budget")
	// ErrTerminalWithdrawn reports a chain whose terminal advisory, or any other
	// advisory on the chain, is withdrawn. A conclusion computed before the
	// withdraw must not be reused.
	ErrTerminalWithdrawn = errors.New("chain ends on a withdrawn advisory")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid supersede chain snapshot")
)

// Terminal is the outcome of one resolution: the identifier of the advisory at
// the end of the chain together with the complete chain, ordered from the
// requested advisory to the terminal one.
type Terminal struct {
	ID   string
	Path []string
}

// ChainStats summarizes the advisory graph and its audit trail.
type ChainStats struct {
	// Advisories counts every registered advisory, withdrawn ones included.
	Advisories int
	// Withdrawn counts the advisories currently in the withdrawn state.
	Withdrawn int
	// Edges counts the supersede edges held by the graph.
	Edges int
	// Resolves counts successful resolutions, from both Resolve and Path.
	Resolves int
	// Withdrawals counts successful withdraw calls.
	Withdrawals int
	// Supersessions counts successful supersede calls.
	Supersessions int
	// Audits counts the audit records written for resolutions, withdraws and
	// supersedes.
	Audits int
}

type advisoryState struct {
	withdrawn bool
}

type auditRecord struct {
	Operation string   `json:"operation"`
	ID        string   `json:"id,omitempty"`
	OldID     string   `json:"old_id,omitempty"`
	NewID     string   `json:"new_id,omitempty"`
	Path      []string `json:"path,omitempty"`
}

const snapshotVersion = 1

type snapshotAdvisory struct {
	ID        string `json:"id"`
	Withdrawn bool   `json:"withdrawn"`
}

type snapshotEdge struct {
	OldID string `json:"old_id"`
	NewID string `json:"new_id"`
}

type snapshotStats struct {
	Resolves      int `json:"resolves"`
	Withdrawals   int `json:"withdrawals"`
	Supersessions int `json:"supersessions"`
}

type snapshotData struct {
	Version     int                `json:"version"`
	MaxChainLen int                `json:"max_chain_len"`
	Advisories  []snapshotAdvisory `json:"advisories"`
	Edges       []snapshotEdge     `json:"edges"`
	Stats       snapshotStats      `json:"stats"`
	Audits      []auditRecord      `json:"audits"`
}

// SupersedeChainResolver keeps the advisory graph built from supersede edges.
// Every advisory has at most one successor, the graph never holds a cycle, and
// a resolution always walks the chain down to its terminal advisory.
type SupersedeChainResolver struct {
	mu sync.RWMutex

	maxChainLen int
	advisories  map[string]*advisoryState
	successors  map[string]string
	// predecessors keeps every incoming edge. A terminal can have multiple
	// predecessors because two old advisories may name the same replacement.
	predecessors map[string][]string

	resolves      int
	withdrawals   int
	supersessions int
	audits        []auditRecord
}

// NewSupersedeChainResolver creates an empty resolver. maxChainLen is the node
// budget for one chain; a value that is not positive allows single-advisory
// chains only.
func NewSupersedeChainResolver(maxChainLen int) *SupersedeChainResolver {
	return &SupersedeChainResolver{
		maxChainLen:  maxChainLen,
		advisories:   make(map[string]*advisoryState),
		successors:   make(map[string]string),
		predecessors: make(map[string][]string),
	}
}

// AddAdvisory registers an advisory in the active, successor-less state. A
// blank identifier is rejected with ErrAdvisoryNotFound and an identifier that
// is already registered with ErrAdvisoryExists.
func (r *SupersedeChainResolver) AddAdvisory(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.ensureInitialized()
	if isBlankID(id) {
		return ErrAdvisoryNotFound
	}
	if _, ok := r.advisories[id]; ok {
		return ErrAdvisoryExists
	}
	r.advisories[id] = &advisoryState{}
	return nil
}

// Supersede records that oldID is replaced by newID. Both advisories must be
// registered; a blank or unregistered end returns ErrAdvisoryNotFound, a
// withdrawn source returns ErrWithdrawnSource, and a withdrawn target is
// treated as unavailable and reported with ErrAdvisoryNotFound. An advisory
// takes at most one successor, so a second supersede from the same source
// returns ErrMultipleSuccessors. A supersede that would close a cycle returns
// ErrCycle, and one that would push any chain past the node budget returns
// ErrChainTooLong. A rejected call changes nothing. Every committed supersede
// writes one audit record.
func (r *SupersedeChainResolver) Supersede(oldID, newID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.ensureInitialized()
	if isBlankID(oldID) || isBlankID(newID) {
		return ErrAdvisoryNotFound
	}
	source, ok := r.advisories[oldID]
	if !ok {
		return ErrAdvisoryNotFound
	}
	target, ok := r.advisories[newID]
	if !ok {
		return ErrAdvisoryNotFound
	}
	if source.withdrawn {
		return ErrWithdrawnSource
	}
	if target.withdrawn {
		return ErrAdvisoryNotFound
	}
	if _, ok := r.successors[oldID]; ok {
		return ErrMultipleSuccessors
	}

	if oldID == newID || r.reachesSuccessor(newID, oldID) {
		return ErrCycle
	}
	suffixLen, err := chainLengthForward(newID, r.advisories, r.successors)
	if err != nil {
		return err
	}
	prefixLen, err := longestPrefix(oldID, r.advisories, r.predecessors)
	if err != nil {
		return err
	}
	if prefixLen+suffixLen > r.nodeBudget() {
		return ErrChainTooLong
	}

	r.successors[oldID] = newID
	r.predecessors[newID] = append(r.predecessors[newID], oldID)
	r.supersessions++
	r.audits = append(r.audits, auditRecord{
		Operation: "supersede",
		OldID:     oldID,
		NewID:     newID,
	})
	return nil
}

// Withdraw marks an advisory as withdrawn while keeping it and its edges in
// the graph. A blank or unregistered identifier returns ErrAdvisoryNotFound.
// Withdrawing an advisory that is already withdrawn succeeds without writing a
// second audit record.
func (r *SupersedeChainResolver) Withdraw(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.ensureInitialized()
	if isBlankID(id) {
		return ErrAdvisoryNotFound
	}
	advisory, ok := r.advisories[id]
	if !ok {
		return ErrAdvisoryNotFound
	}
	if advisory.withdrawn {
		return nil
	}

	advisory.withdrawn = true
	r.withdrawals++
	r.audits = append(r.audits, auditRecord{Operation: "withdraw", ID: id})
	return nil
}

// Resolve follows the supersede chain from id to its terminal advisory and
// returns that terminal together with the complete path, ordered from id to the
// terminal. A blank or unregistered start returns ErrAdvisoryNotFound. A chain
// that touches a withdrawn advisory returns ErrTerminalWithdrawn, an edge to an
// unregistered advisory returns ErrDanglingSupersede, a cycle returns
// ErrCycle, and a chain beyond the node budget returns ErrChainTooLong. Every
// successful resolution writes one audit record.
func (r *SupersedeChainResolver) Resolve(id string) (Terminal, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.resolveLocked(id, true)
}

// Path returns the complete chain from id to its terminal advisory, ordered
// from id to the terminal, with the same errors and audit behaviour as
// Resolve. The returned slice is a copy, so later changes to it do not affect
// the resolver.
func (r *SupersedeChainResolver) Path(id string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	terminal, err := r.resolveLocked(id, true)
	if err != nil {
		return nil, err
	}
	return terminal.Path, nil
}

// Successor reports the direct successor of one advisory. The terminal advisory
// of a chain and an unregistered advisory both report false.
func (r *SupersedeChainResolver) Successor(id string) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if isBlankID(id) {
		return "", false
	}
	if _, ok := r.advisories[id]; !ok {
		return "", false
	}
	next, ok := r.successors[id]
	return next, ok
}

// Roots lists, in ascending order, the advisories that have no predecessor and
// are not withdrawn.
func (r *SupersedeChainResolver) Roots() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	roots := make([]string, 0)
	for id, advisory := range r.advisories {
		if advisory.withdrawn || len(r.predecessors[id]) != 0 {
			continue
		}
		roots = append(roots, id)
	}
	sort.Strings(roots)
	return roots
}

// Nodes lists, in ascending order, every registered advisory, withdrawn ones
// included. The returned slice is a copy.
func (r *SupersedeChainResolver) Nodes() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	nodes := make([]string, 0, len(r.advisories))
	for id := range r.advisories {
		nodes = append(nodes, id)
	}
	sort.Strings(nodes)
	return nodes
}

// Edges lists the supersede edges as {oldID, newID} pairs, ordered by oldID and
// then by newID. The returned slice is a copy.
func (r *SupersedeChainResolver) Edges() [][2]string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	edges := make([][2]string, 0, len(r.successors))
	for oldID, newID := range r.successors {
		edges = append(edges, [2]string{oldID, newID})
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i][0] != edges[j][0] {
			return edges[i][0] < edges[j][0]
		}
		return edges[i][1] < edges[j][1]
	})
	return edges
}

// Validate inspects the whole graph and returns the first problem it finds:
// ErrDanglingSupersede, ErrCycle or ErrChainTooLong. A consistent graph returns
// nil.
func (r *SupersedeChainResolver) Validate() error {
	r.mu.RLock()
	defer r.mu.RUnlock()

	nodes := sortedNodeIDs(r.advisories)
	edges := sortedEdges(r.successors)

	for _, edge := range edges {
		if _, ok := r.advisories[edge[1]]; !ok {
			return ErrDanglingSupersede
		}
	}
	if hasCycle(nodes, r.successors) {
		return ErrCycle
	}
	if maxChainLength(nodes, r.successors) > r.nodeBudget() {
		return ErrChainTooLong
	}
	return nil
}

// Snapshot serializes the advisory states, the supersede edges and the chain
// node budget.
func (r *SupersedeChainResolver) Snapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	nodes := sortedNodeIDs(r.advisories)
	advisories := make([]snapshotAdvisory, 0, len(nodes))
	for _, id := range nodes {
		advisories = append(advisories, snapshotAdvisory{
			ID:        id,
			Withdrawn: r.advisories[id].withdrawn,
		})
	}

	edges := sortedEdges(r.successors)
	edgeSnapshot := make([]snapshotEdge, 0, len(edges))
	for _, edge := range edges {
		edgeSnapshot = append(edgeSnapshot, snapshotEdge{OldID: edge[0], NewID: edge[1]})
	}

	audits := make([]auditRecord, len(r.audits))
	for i, record := range r.audits {
		audits[i] = record
		audits[i].Path = append([]string(nil), record.Path...)
	}

	data := snapshotData{
		Version:     snapshotVersion,
		MaxChainLen: r.maxChainLen,
		Advisories:  advisories,
		Edges:       edgeSnapshot,
		Stats: snapshotStats{
			Resolves:      r.resolves,
			Withdrawals:   r.withdrawals,
			Supersessions: r.supersessions,
		},
		Audits: audits,
	}
	return json.Marshal(data)
}

// Restore replaces the graph with the snapshot content, including the chain
// node budget. Data that cannot be read is rejected with ErrInvalidSnapshot and
// leaves the current state untouched.
func (r *SupersedeChainResolver) Restore(data []byte) error {
	var snapshot snapshotData
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if snapshot.Stats.Resolves < 0 ||
		snapshot.Stats.Withdrawals < 0 ||
		snapshot.Stats.Supersessions < 0 {
		return ErrInvalidSnapshot
	}

	advisories := make(map[string]*advisoryState, len(snapshot.Advisories))
	for _, item := range snapshot.Advisories {
		if isBlankID(item.ID) {
			return ErrInvalidSnapshot
		}
		if _, exists := advisories[item.ID]; exists {
			return ErrInvalidSnapshot
		}
		advisories[item.ID] = &advisoryState{withdrawn: item.Withdrawn}
	}

	successors := make(map[string]string, len(snapshot.Edges))
	predecessors := make(map[string][]string)
	for _, edge := range snapshot.Edges {
		if isBlankID(edge.OldID) || isBlankID(edge.NewID) {
			return ErrInvalidSnapshot
		}
		if _, ok := advisories[edge.OldID]; !ok {
			return ErrInvalidSnapshot
		}
		if _, ok := advisories[edge.NewID]; !ok {
			return ErrInvalidSnapshot
		}
		if _, exists := successors[edge.OldID]; exists {
			return ErrInvalidSnapshot
		}
		successors[edge.OldID] = edge.NewID
		predecessors[edge.NewID] = append(predecessors[edge.NewID], edge.OldID)
	}

	nodes := sortedNodeIDs(advisories)
	edges := sortedEdges(successors)
	for _, edge := range edges {
		if _, ok := advisories[edge[1]]; !ok {
			return ErrInvalidSnapshot
		}
	}
	if hasCycle(nodes, successors) {
		return ErrInvalidSnapshot
	}
	if maxChainLength(nodes, successors) > nodeBudget(snapshot.MaxChainLen) {
		return ErrInvalidSnapshot
	}

	for _, record := range snapshot.Audits {
		switch record.Operation {
		case "resolve":
			if len(record.Path) == 0 {
				return ErrInvalidSnapshot
			}
		case "withdraw":
			if isBlankID(record.ID) {
				return ErrInvalidSnapshot
			}
		case "supersede":
			if isBlankID(record.OldID) || isBlankID(record.NewID) {
				return ErrInvalidSnapshot
			}
		default:
			return ErrInvalidSnapshot
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.maxChainLen = snapshot.MaxChainLen
	r.advisories = advisories
	r.successors = successors
	r.predecessors = predecessors
	r.resolves = snapshot.Stats.Resolves
	r.withdrawals = snapshot.Stats.Withdrawals
	r.supersessions = snapshot.Stats.Supersessions
	r.audits = make([]auditRecord, len(snapshot.Audits))
	for i, record := range snapshot.Audits {
		r.audits[i] = record
		r.audits[i].Path = append([]string(nil), record.Path...)
	}
	return nil
}

// Stats summarizes the registered advisories, the withdrawn ones, the edges,
// the successful operations and the audit records.
func (r *SupersedeChainResolver) Stats() ChainStats {
	r.mu.RLock()
	defer r.mu.RUnlock()

	stats := ChainStats{
		Advisories:    len(r.advisories),
		Edges:         len(r.successors),
		Resolves:      r.resolves,
		Withdrawals:   r.withdrawals,
		Supersessions: r.supersessions,
		Audits:        len(r.audits),
	}
	for _, advisory := range r.advisories {
		if advisory.withdrawn {
			stats.Withdrawn++
		}
	}
	return stats
}

func (r *SupersedeChainResolver) ensureInitialized() {
	if r.advisories == nil {
		r.advisories = make(map[string]*advisoryState)
	}
	if r.successors == nil {
		r.successors = make(map[string]string)
	}
	if r.predecessors == nil {
		r.predecessors = make(map[string][]string)
	}
}

func (r *SupersedeChainResolver) resolveLocked(id string, recordAudit bool) (Terminal, error) {
	if isBlankID(id) {
		return Terminal{}, ErrAdvisoryNotFound
	}
	advisory, ok := r.advisories[id]
	if !ok {
		return Terminal{}, ErrAdvisoryNotFound
	}

	budget := r.nodeBudget()
	path := make([]string, 0)
	seen := make(map[string]bool)
	current := id
	for {
		advisory, ok = r.advisories[current]
		if !ok {
			return Terminal{}, ErrDanglingSupersede
		}
		if advisory.withdrawn {
			return Terminal{}, ErrTerminalWithdrawn
		}
		if seen[current] {
			return Terminal{}, ErrCycle
		}
		seen[current] = true
		path = append(path, current)
		if len(path) > budget {
			return Terminal{}, ErrChainTooLong
		}

		next, exists := r.successors[current]
		if !exists {
			break
		}
		nextAdvisory, ok := r.advisories[next]
		if !ok {
			return Terminal{}, ErrDanglingSupersede
		}
		if nextAdvisory.withdrawn {
			return Terminal{}, ErrTerminalWithdrawn
		}
		if seen[next] {
			return Terminal{}, ErrCycle
		}
		current = next
	}

	terminal := Terminal{
		ID:   current,
		Path: append([]string(nil), path...),
	}
	if recordAudit {
		r.resolves++
		r.audits = append(r.audits, auditRecord{
			Operation: "resolve",
			ID:        id,
			Path:      append([]string(nil), path...),
		})
	}
	return terminal, nil
}

func (r *SupersedeChainResolver) reachesSuccessor(start, target string) bool {
	seen := make(map[string]bool)
	for {
		if start == target || seen[start] {
			return true
		}
		seen[start] = true
		next, ok := r.successors[start]
		if !ok {
			return false
		}
		start = next
	}
}

func (r *SupersedeChainResolver) nodeBudget() int {
	return nodeBudget(r.maxChainLen)
}

func nodeBudget(maxChainLen int) int {
	if maxChainLen <= 0 {
		return 1
	}
	return maxChainLen
}

func isBlankID(id string) bool {
	return strings.TrimSpace(id) == ""
}

func chainLengthForward(start string, advisories map[string]*advisoryState, successors map[string]string) (int, error) {
	seen := make(map[string]bool)
	length := 0
	current := start
	for {
		if _, ok := advisories[current]; !ok {
			return 0, ErrDanglingSupersede
		}
		if seen[current] {
			return 0, ErrCycle
		}
		seen[current] = true
		length++
		next, ok := successors[current]
		if !ok {
			return length, nil
		}
		current = next
	}
}

func longestPrefix(start string, advisories map[string]*advisoryState, predecessors map[string][]string) (int, error) {
	memo := make(map[string]int)
	visiting := make(map[string]bool)

	var visit func(string) (int, error)
	visit = func(id string) (int, error) {
		if length, ok := memo[id]; ok {
			return length, nil
		}
		if _, ok := advisories[id]; !ok {
			return 0, ErrDanglingSupersede
		}
		if visiting[id] {
			return 0, ErrCycle
		}
		visiting[id] = true

		longest := 0
		for _, predecessor := range predecessors[id] {
			length, err := visit(predecessor)
			if err != nil {
				return 0, err
			}
			if length > longest {
				longest = length
			}
		}
		delete(visiting, id)
		longest++
		memo[id] = longest
		return longest, nil
	}

	return visit(start)
}

func sortedNodeIDs(advisories map[string]*advisoryState) []string {
	nodes := make([]string, 0, len(advisories))
	for id := range advisories {
		nodes = append(nodes, id)
	}
	sort.Strings(nodes)
	return nodes
}

func sortedEdges(successors map[string]string) [][2]string {
	edges := make([][2]string, 0, len(successors))
	for oldID, newID := range successors {
		edges = append(edges, [2]string{oldID, newID})
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i][0] != edges[j][0] {
			return edges[i][0] < edges[j][0]
		}
		return edges[i][1] < edges[j][1]
	})
	return edges
}

func hasCycle(nodes []string, successors map[string]string) bool {
	const (
		unvisited = iota
		visiting
		done
	)
	state := make(map[string]int, len(nodes))
	for _, start := range nodes {
		if state[start] == done {
			continue
		}
		path := make([]string, 0)
		current := start
	traverse:
		for {
			switch state[current] {
			case visiting:
				return true
			case done:
				break traverse
			}
			state[current] = visiting
			path = append(path, current)
			next, ok := successors[current]
			if !ok {
				break traverse
			}
			current = next
		}
		for _, id := range path {
			state[id] = done
		}
	}
	return false
}

func maxChainLength(nodes []string, successors map[string]string) int {
	memo := make(map[string]int, len(nodes))
	maxLength := 0
	for _, start := range nodes {
		if _, ok := memo[start]; ok {
			continue
		}
		path := make([]string, 0)
		current := start
		for {
			if _, ok := memo[current]; ok {
				break
			}
			path = append(path, current)
			next, ok := successors[current]
			if !ok {
				break
			}
			current = next
		}

		baseLength := memo[current]
		for i := len(path) - 1; i >= 0; i-- {
			memo[path[i]] = baseLength + len(path) - i
		}
		if baseLength+len(path) > maxLength {
			maxLength = baseLength + len(path)
		}
	}
	return maxLength
}
