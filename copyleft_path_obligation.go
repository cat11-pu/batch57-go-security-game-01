package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrInvalidKind reports a component kind outside the supported set.
	ErrInvalidKind = errors.New("invalid component kind")
	// ErrUnknownLicense reports a license identifier outside the recognized
	// set.
	ErrUnknownLicense = errors.New("unknown license identifier")
	// ErrUnknownNode reports a parent or child identifier that was never
	// registered.
	ErrUnknownNode = errors.New("unknown component")
	// ErrCycle reports an edge that would make the dependency graph cyclic.
	ErrCycle = errors.New("dependency graph contains a cycle")
	// ErrNoRoot reports a root identifier that was never registered.
	ErrNoRoot = errors.New("unknown root component")
	// ErrDepthExceeded reports a dependency path longer than the configured
	// depth limit.
	ErrDepthExceeded = errors.New("path exceeds the depth limit")
	// ErrPathBudget reports a dependency graph with more paths than the
	// configured path budget.
	ErrPathBudget = errors.New("dependency graph exceeds the path budget")
	// ErrPathNotFound reports a path identifier that has no record.
	ErrPathNotFound = errors.New("path record not found")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid obligation snapshot")
	// ErrInvalidLimits reports non-positive path limits.
	ErrInvalidLimits = errors.New("invalid path limits")
)

// Component kinds. AddComponent accepts exactly these three values.
const (
	KindStrongCopyleft = "strong-copyleft"
	KindWeakCopyleft   = "weak-copyleft"
	KindPlain          = "plain"
)

// Obligation codes a dependency path can accumulate.
const (
	// ObligationSourceOffer is the source provision obligation a strong
	// copyleft component pushes upstream to the distribution root.
	ObligationSourceOffer = "source-offer"
	// ObligationLibraryBoundary is the boundary obligation a weak copyleft
	// component records at the library itself.
	ObligationLibraryBoundary = "library-boundary"
	// ObligationNone is the policy of a plain component.
	ObligationNone = "none"
)

// Path classes reported by Explain. The class of a path is the strongest
// copyleft kind met on that path.
const (
	PathClassStrong = "strong"
	PathClassWeak   = "weak"
	PathClassPlain  = "plain"
)

const (
	defaultMaxDepth = 64
	defaultMaxPaths = 4096
	snapshotVersion = 1
)

// PathReport describes one root-to-component dependency path and the
// obligations accumulated along it. PathID is the node identifiers joined
// with ">" in root-to-target order.
type PathReport struct {
	PathID        string   `json:"pathId"`
	Root          string   `json:"root"`
	Nodes         []string `json:"nodes"`
	Depth         int      `json:"depth"`
	Class         string   `json:"class"`
	FirstStrong   string   `json:"firstStrong"`
	Obligations   []string `json:"obligations"`
	RootTriggered bool     `json:"rootTriggered"`
}

// Stats summarizes the registered graph and the retained path records.
type Stats struct {
	Components int `json:"components"`
	Edges      int `json:"edges"`
	Roots      int `json:"roots"`
	Paths      int `json:"paths"`
	Triggered  int `json:"triggered"`
	Rejected   int `json:"rejected"`
}

type componentRecord struct {
	ID      string `json:"id"`
	License string `json:"license"`
	Kind    string `json:"kind"`
}

type rootEvaluation struct {
	root          string
	paths         map[string]PathReport
	triggers      map[string]struct{}
	rootTriggered bool
	rejected      int
}

type snapshotEvaluation struct {
	Root          string       `json:"root"`
	Paths         []PathReport `json:"paths"`
	Triggers      []string     `json:"triggers"`
	RootTriggered bool         `json:"rootTriggered"`
	Rejected      int          `json:"rejected"`
}

type snapshotData struct {
	Version     int                  `json:"version"`
	Components  []componentRecord    `json:"components"`
	Edges       [][2]string          `json:"edges"`
	MaxDepth    int                  `json:"maxDepth"`
	MaxPaths    int                  `json:"maxPaths"`
	Evaluations []snapshotEvaluation `json:"evaluations"`
}

// CopyleftPathObligation accumulates copyleft obligations along the
// dependency paths of a distribution root.
//
// The zero value is ready to use; the default path limits are a depth of 64
// edges and a budget of 4096 paths. Recognized license identifiers are MIT,
// Apache-2.0, BSD-2-Clause, BSD-3-Clause, ISC, Zlib, MPL-2.0, EPL-2.0,
// CDDL-1.0, Unlicense, GPL-2.0-only, GPL-3.0-only, LGPL-2.1-only,
// LGPL-3.0-only and AGPL-3.0-only.
type CopyleftPathObligation struct {
	mu         sync.Mutex
	components map[string]componentRecord
	edges      map[string]map[string]struct{}
	evals      map[string]*rootEvaluation
	maxDepth   int
	maxPaths   int
}

// AddComponent registers a component identifier with its license and kind.
// A repeated identifier replaces the earlier registration.
func (o *CopyleftPathObligation) AddComponent(id string, license string, kind string) error {
	if !validKind(kind) {
		return ErrInvalidKind
	}
	if !knownLicense(license) {
		return ErrUnknownLicense
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()
	o.components[id] = componentRecord{ID: id, License: license, Kind: kind}
	return nil
}

// AddEdge records a parent-to-child dependency. Unknown endpoints and edges
// that would close a cycle are refused without leaving a partial edge behind.
func (o *CopyleftPathObligation) AddEdge(parent string, child string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()

	if _, ok := o.components[parent]; !ok {
		return ErrUnknownNode
	}
	if _, ok := o.components[child]; !ok {
		return ErrUnknownNode
	}
	if parent == child {
		return ErrCycle
	}
	if o.hasEdge(parent, child) {
		return nil
	}
	if o.reachableFrom(child, parent) {
		return ErrCycle
	}

	if o.edges[parent] == nil {
		o.edges[parent] = make(map[string]struct{})
	}
	o.edges[parent][child] = struct{}{}
	return nil
}

// Evaluate expands every dependency path of the root and records the
// obligations accumulated along each one. Paths deeper than the depth limit
// are refused with ErrDepthExceeded while the accepted paths keep their
// results.
func (o *CopyleftPathObligation) Evaluate(root string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()

	if _, ok := o.components[root]; !ok {
		return ErrNoRoot
	}

	depthLimit, pathLimit := o.limits()
	eval := &rootEvaluation{
		root:     root,
		paths:    make(map[string]PathReport),
		triggers: make(map[string]struct{}),
	}

	// A strong root itself is a distribution obligation source, even when the
	// root has no dependency children.
	if o.components[root].Kind == KindStrongCopyleft {
		eval.rootTriggered = true
		eval.triggers[root] = struct{}{}
	}

	var firstErr error
	budgetExceeded := false

	var walk func(nodes []string, depth int)
	walk = func(nodes []string, depth int) {
		if budgetExceeded {
			return
		}
		if depth > depthLimit {
			eval.rejected++
			if firstErr == nil {
				firstErr = ErrDepthExceeded
			}
			return
		}

		if depth > 0 {
			if len(eval.paths) >= pathLimit {
				eval.rejected++
				if firstErr == nil {
					firstErr = ErrPathBudget
				}
				budgetExceeded = true
				return
			}

			report := o.buildPathReport(root, nodes)
			eval.paths[report.PathID] = report
			if report.RootTriggered {
				eval.rootTriggered = true
				for _, id := range nodes {
					if o.components[id].Kind == KindStrongCopyleft {
						eval.triggers[id] = struct{}{}
					}
				}
			}
		}

		for _, child := range o.sortedChildren(nodes[len(nodes)-1]) {
			childNodes := append(append([]string(nil), nodes...), child)
			walk(childNodes, depth+1)
			if budgetExceeded {
				return
			}
		}
	}

	walk([]string{root}, 0)
	o.evals[root] = eval
	return firstErr
}

// Triggers reports the components that trigger the distribution obligation
// of the root, sorted by identifier. A root that is not triggered yields an
// empty set without an error.
func (o *CopyleftPathObligation) Triggers(root string) ([]string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()

	if _, ok := o.components[root]; !ok {
		return nil, ErrNoRoot
	}

	eval := o.evals[root]
	if eval == nil {
		return []string{}, nil
	}

	triggers := make([]string, 0, len(eval.triggers))
	for id := range eval.triggers {
		triggers = append(triggers, id)
	}
	sort.Strings(triggers)
	return triggers, nil
}

// Explain reports one retained dependency path by its identifier.
func (o *CopyleftPathObligation) Explain(pathID string) (PathReport, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()

	for _, eval := range o.evals {
		if report, ok := eval.paths[pathID]; ok {
			return clonePathReport(report), nil
		}
	}
	return PathReport{}, ErrPathNotFound
}

// SetLimits sets the depth limit and the path budget used by Evaluate.
func (o *CopyleftPathObligation) SetLimits(maxDepth int, maxPaths int) error {
	if maxDepth <= 0 || maxPaths <= 0 {
		return ErrInvalidLimits
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()
	o.maxDepth = maxDepth
	o.maxPaths = maxPaths
	return nil
}

// ValidateGraph reports unknown nodes, cycles and illegal component kinds
// without changing any retained evaluation result.
func (o *CopyleftPathObligation) ValidateGraph() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()

	for _, id := range o.sortedComponents() {
		comp := o.components[id]
		if !validKind(comp.Kind) {
			return ErrInvalidKind
		}
		if !knownLicense(comp.License) {
			return ErrUnknownLicense
		}
	}

	for parent := range o.edges {
		if _, ok := o.components[parent]; !ok {
			return ErrUnknownNode
		}
		for child := range o.edges[parent] {
			if _, ok := o.components[child]; !ok {
				return ErrUnknownNode
			}
		}
	}

	if o.hasCycle() {
		return ErrCycle
	}
	return nil
}

// Components lists the registered component identifiers in sorted order.
func (o *CopyleftPathObligation) Components() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()
	return o.sortedComponents()
}

// Edges lists the dependency edges in sorted order.
func (o *CopyleftPathObligation) Edges() [][2]string {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()

	edges := make([][2]string, 0)
	for parent, children := range o.edges {
		for child := range children {
			edges = append(edges, [2]string{parent, child})
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i][0] != edges[j][0] {
			return edges[i][0] < edges[j][0]
		}
		return edges[i][1] < edges[j][1]
	})
	return edges
}

// Policy reports the obligation policy a component imposes.
func (o *CopyleftPathObligation) Policy(componentID string) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()

	comp, ok := o.components[componentID]
	if !ok {
		return "", ErrUnknownNode
	}
	return policyForKind(comp.Kind), nil
}

// Stats summarizes the graph and the retained path records.
func (o *CopyleftPathObligation) Stats() Stats {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()

	stats := Stats{
		Components: len(o.components),
		Edges:      o.edgeCount(),
		Roots:      len(o.evals),
	}
	for _, eval := range o.evals {
		stats.Paths += len(eval.paths)
		stats.Rejected += eval.rejected
		if eval.rootTriggered {
			stats.Triggered++
		}
	}
	return stats
}

// Reset clears the graph and every retained evaluation result.
func (o *CopyleftPathObligation) Reset() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.components = nil
	o.edges = nil
	o.evals = nil
	o.maxDepth = 0
	o.maxPaths = 0
}

// Snapshot serializes the components, edges, kinds, licenses, path sources
// and root trigger states.
func (o *CopyleftPathObligation) Snapshot() ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureInit()

	depthLimit, pathLimit := o.limits()
	components := make([]componentRecord, 0, len(o.components))
	for _, id := range o.sortedComponents() {
		components = append(components, o.components[id])
	}

	edges := o.sortedEdges()
	roots := make([]string, 0, len(o.evals))
	for root := range o.evals {
		roots = append(roots, root)
	}
	sort.Strings(roots)

	evals := make([]snapshotEvaluation, 0, len(roots))
	for _, root := range roots {
		eval := o.evals[root]
		pathIDs := make([]string, 0, len(eval.paths))
		for pathID := range eval.paths {
			pathIDs = append(pathIDs, pathID)
		}
		sort.Strings(pathIDs)

		paths := make([]PathReport, 0, len(pathIDs))
		for _, pathID := range pathIDs {
			paths = append(paths, clonePathReport(eval.paths[pathID]))
		}

		triggers := make([]string, 0, len(eval.triggers))
		for id := range eval.triggers {
			triggers = append(triggers, id)
		}
		sort.Strings(triggers)

		evals = append(evals, snapshotEvaluation{
			Root:          root,
			Paths:         paths,
			Triggers:      triggers,
			RootTriggered: eval.rootTriggered,
			Rejected:      eval.rejected,
		})
	}

	snap := snapshotData{
		Version:     snapshotVersion,
		Components:  components,
		Edges:       edges,
		MaxDepth:    depthLimit,
		MaxPaths:    pathLimit,
		Evaluations: evals,
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	return data, nil
}

// Restore replaces the current state with snapshot content. Damaged data is
// refused with ErrInvalidSnapshot and leaves the current state untouched.
func (o *CopyleftPathObligation) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var snap snapshotData
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&snap); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("%w: trailing snapshot data", ErrInvalidSnapshot)
	}
	if snap.Version != snapshotVersion || snap.MaxDepth <= 0 || snap.MaxPaths <= 0 {
		return ErrInvalidSnapshot
	}

	components := make(map[string]componentRecord, len(snap.Components))
	for _, comp := range snap.Components {
		if !validKind(comp.Kind) || !knownLicense(comp.License) {
			return ErrInvalidSnapshot
		}
		if _, exists := components[comp.ID]; exists {
			return ErrInvalidSnapshot
		}
		components[comp.ID] = comp
	}

	edges := make(map[string]map[string]struct{})
	for _, edge := range snap.Edges {
		parent, child := edge[0], edge[1]
		if _, ok := components[parent]; !ok {
			return ErrInvalidSnapshot
		}
		if _, ok := components[child]; !ok {
			return ErrInvalidSnapshot
		}
		if parent == child || hasAdjacencyEdge(edges, parent, child) {
			return ErrInvalidSnapshot
		}
		if reaches(edges, child, parent) {
			return ErrInvalidSnapshot
		}
		if edges[parent] == nil {
			edges[parent] = make(map[string]struct{})
		}
		edges[parent][child] = struct{}{}
	}

	evals := make(map[string]*rootEvaluation, len(snap.Evaluations))
	for _, snapshotEval := range snap.Evaluations {
		if _, ok := components[snapshotEval.Root]; !ok {
			return ErrInvalidSnapshot
		}
		if _, exists := evals[snapshotEval.Root]; exists {
			return ErrInvalidSnapshot
		}
		if snapshotEval.Rejected < 0 {
			return ErrInvalidSnapshot
		}

		eval := &rootEvaluation{
			root:          snapshotEval.Root,
			paths:         make(map[string]PathReport, len(snapshotEval.Paths)),
			triggers:      make(map[string]struct{}, len(snapshotEval.Triggers)),
			rootTriggered: snapshotEval.RootTriggered,
			rejected:      snapshotEval.Rejected,
		}
		for _, report := range snapshotEval.Paths {
			report = clonePathReport(report)
			if err := validatePathReport(snapshotEval.Root, report, components, edges); err != nil {
				return ErrInvalidSnapshot
			}
			if _, exists := eval.paths[report.PathID]; exists {
				return ErrInvalidSnapshot
			}
			eval.paths[report.PathID] = report
		}
		for _, id := range snapshotEval.Triggers {
			if _, ok := components[id]; !ok {
				return ErrInvalidSnapshot
			}
			eval.triggers[id] = struct{}{}
		}
		evals[snapshotEval.Root] = eval
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.components = components
	o.edges = edges
	o.evals = evals
	o.maxDepth = snap.MaxDepth
	o.maxPaths = snap.MaxPaths
	return nil
}

func (o *CopyleftPathObligation) ensureInit() {
	if o.components == nil {
		o.components = make(map[string]componentRecord)
	}
	if o.edges == nil {
		o.edges = make(map[string]map[string]struct{})
	}
	if o.evals == nil {
		o.evals = make(map[string]*rootEvaluation)
	}
}

func (o *CopyleftPathObligation) limits() (int, int) {
	depthLimit := o.maxDepth
	if depthLimit <= 0 {
		depthLimit = defaultMaxDepth
	}
	pathLimit := o.maxPaths
	if pathLimit <= 0 {
		pathLimit = defaultMaxPaths
	}
	return depthLimit, pathLimit
}

func (o *CopyleftPathObligation) hasEdge(parent string, child string) bool {
	return hasAdjacencyEdge(o.edges, parent, child)
}

func (o *CopyleftPathObligation) reachableFrom(start string, target string) bool {
	return reaches(o.edges, start, target)
}

func (o *CopyleftPathObligation) sortedChildren(parent string) []string {
	children := make([]string, 0, len(o.edges[parent]))
	for child := range o.edges[parent] {
		children = append(children, child)
	}
	sort.Strings(children)
	return children
}

func (o *CopyleftPathObligation) sortedComponents() []string {
	ids := make([]string, 0, len(o.components))
	for id := range o.components {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (o *CopyleftPathObligation) sortedEdges() [][2]string {
	edges := make([][2]string, 0, o.edgeCount())
	for parent, children := range o.edges {
		for child := range children {
			edges = append(edges, [2]string{parent, child})
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i][0] != edges[j][0] {
			return edges[i][0] < edges[j][0]
		}
		return edges[i][1] < edges[j][1]
	})
	return edges
}

func (o *CopyleftPathObligation) edgeCount() int {
	count := 0
	for _, children := range o.edges {
		count += len(children)
	}
	return count
}

func (o *CopyleftPathObligation) hasCycle() bool {
	return graphHasCycle(o.edges, o.components)
}

func (o *CopyleftPathObligation) buildPathReport(root string, nodes []string) PathReport {
	report := PathReport{
		PathID:        strings.Join(nodes, ">"),
		Root:          root,
		Nodes:         append([]string(nil), nodes...),
		Depth:         len(nodes) - 1,
		Class:         PathClassPlain,
		Obligations:   []string{},
		RootTriggered: false,
	}

	seenObligations := make(map[string]struct{})
	for _, id := range nodes {
		comp := o.components[id]
		switch comp.Kind {
		case KindStrongCopyleft:
			if report.FirstStrong == "" {
				report.FirstStrong = id
			}
			report.Class = PathClassStrong
			report.RootTriggered = true
			addObligation(&report, seenObligations, ObligationSourceOffer)
		case KindWeakCopyleft:
			if report.Class != PathClassStrong {
				report.Class = PathClassWeak
			}
			addObligation(&report, seenObligations, ObligationLibraryBoundary)
		}
	}
	return report
}

func addObligation(report *PathReport, seen map[string]struct{}, obligation string) {
	if _, ok := seen[obligation]; ok {
		return
	}
	seen[obligation] = struct{}{}
	report.Obligations = append(report.Obligations, obligation)
}

func policyForKind(kind string) string {
	switch kind {
	case KindStrongCopyleft:
		return ObligationSourceOffer
	case KindWeakCopyleft:
		return ObligationLibraryBoundary
	default:
		return ObligationNone
	}
}

func validKind(kind string) bool {
	switch kind {
	case KindStrongCopyleft, KindWeakCopyleft, KindPlain:
		return true
	default:
		return false
	}
}

func knownLicense(license string) bool {
	switch license {
	case "MIT", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "ISC", "Zlib",
		"MPL-2.0", "EPL-2.0", "CDDL-1.0", "Unlicense", "GPL-2.0-only",
		"GPL-3.0-only", "LGPL-2.1-only", "LGPL-3.0-only", "AGPL-3.0-only":
		return true
	default:
		return false
	}
}

func hasAdjacencyEdge(edges map[string]map[string]struct{}, parent string, child string) bool {
	children, ok := edges[parent]
	if !ok {
		return false
	}
	_, ok = children[child]
	return ok
}

func reaches(edges map[string]map[string]struct{}, start string, target string) bool {
	if start == target {
		return true
	}
	stack := []string{start}
	visited := map[string]struct{}{start: {}}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for child := range edges[node] {
			if child == target {
				return true
			}
			if _, seen := visited[child]; seen {
				continue
			}
			visited[child] = struct{}{}
			stack = append(stack, child)
		}
	}
	return false
}

func graphHasCycle(edges map[string]map[string]struct{}, components map[string]componentRecord) bool {
	ids := make([]string, 0, len(components))
	for id := range components {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	state := make(map[string]uint8, len(ids))
	var visit func(string) bool
	visit = func(node string) bool {
		switch state[node] {
		case 1:
			return true
		case 2:
			return false
		}
		state[node] = 1
		children := make([]string, 0, len(edges[node]))
		for child := range edges[node] {
			children = append(children, child)
		}
		sort.Strings(children)
		for _, child := range children {
			if visit(child) {
				return true
			}
		}
		state[node] = 2
		return false
	}
	for _, id := range ids {
		if state[id] == 0 && visit(id) {
			return true
		}
	}
	return false
}

func clonePathReport(report PathReport) PathReport {
	report.Nodes = append([]string(nil), report.Nodes...)
	if report.Nodes == nil {
		report.Nodes = []string{}
	}
	report.Obligations = append([]string(nil), report.Obligations...)
	if report.Obligations == nil {
		report.Obligations = []string{}
	}
	return report
}

func validatePathReport(root string, report PathReport, components map[string]componentRecord, edges map[string]map[string]struct{}) error {
	if len(report.Nodes) < 2 || report.Nodes[0] != root || report.Root != root {
		return ErrInvalidSnapshot
	}
	if report.PathID != strings.Join(report.Nodes, ">") {
		return ErrInvalidSnapshot
	}
	if report.Depth != len(report.Nodes)-1 {
		return ErrInvalidSnapshot
	}
	switch report.Class {
	case PathClassStrong, PathClassWeak, PathClassPlain:
	default:
		return ErrInvalidSnapshot
	}
	for _, obligation := range report.Obligations {
		switch obligation {
		case ObligationSourceOffer, ObligationLibraryBoundary:
		default:
			return ErrInvalidSnapshot
		}
	}
	if report.FirstStrong != "" {
		found := false
		for _, id := range report.Nodes {
			if id == report.FirstStrong {
				found = true
				break
			}
		}
		if !found {
			return ErrInvalidSnapshot
		}
	}
	for i, id := range report.Nodes {
		if _, ok := components[id]; !ok {
			return ErrInvalidSnapshot
		}
		if i == 0 {
			continue
		}
		if !hasAdjacencyEdge(edges, report.Nodes[i-1], id) {
			return ErrInvalidSnapshot
		}
	}
	return nil
}
