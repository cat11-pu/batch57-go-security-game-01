package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

var (
	// ErrUnknownComponent reports an identifier that was never registered in
	// the dependency graph.
	ErrUnknownComponent = errors.New("unknown component")
	// ErrEdgeNotFound reports a removal request for an edge that the graph
	// does not hold.
	ErrEdgeNotFound = errors.New("dependency edge not found")
	// ErrCycle reports an edge that would make the dependency graph cyclic.
	ErrCycle = errors.New("dependency edge would close a cycle")
	// ErrStaleGeneration reports a read of a generation whose obligation
	// result is not committed, or a generation that the graph has moved past.
	ErrStaleGeneration = errors.New("obligation generation is stale")
	// ErrGenerationMismatch reports a generation that is ahead of the current
	// graph generation.
	ErrGenerationMismatch = errors.New("generation is ahead of the current graph")
	// ErrRecalcBusy reports a second recalculation while one is still running.
	ErrRecalcBusy = errors.New("a recalculation is already in progress")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid obligation snapshot")
	// ErrInvalidComponent reports a blank component identifier or license.
	ErrInvalidComponent = errors.New("invalid component identity")
	// ErrInvalidPolicy reports a policy version outside the accepted range.
	ErrInvalidPolicy = errors.New("invalid policy version")
	// ErrLimitExceeded reports an addition past the configured component or
	// edge limit.
	ErrLimitExceeded = errors.New("component or edge limit exceeded")
)

// ObligationView is the committed licence obligation set of one component at
// one graph generation under one policy version.
type ObligationView struct {
	Component     string
	Licenses      []string
	Generation    uint64
	PolicyVersion int
}

// CacheEntryView exposes the cache entry of one component, including whether
// it may be served as a valid conclusion.
type CacheEntryView struct {
	Component     string
	Generation    uint64
	PolicyVersion int
	Valid         bool
	Licenses      []string
	Hits          int
}

// EdgeView is one dependency edge: Parent depends on Child and inherits its
// licence obligations.
type EdgeView struct {
	Parent string
	Child  string
}

// Stats summarizes the graph, the cache and the counters of one instance.
type Stats struct {
	Components     int
	Edges          int
	Generation     uint64
	PolicyVersion  int
	ValidEntries   int
	CacheHits      int
	CacheMisses    int
	Invalidations  int
	Recalculations int
}

type edgeKey struct {
	parent string
	child  string
}

type cacheEntry struct {
	generation    uint64
	policyVersion int
	valid         bool
	licenses      []string
	hits          int
}

// ObligationSnapshotRecalc keeps a licence dependency graph, stamps every
// graph change with a new generation and caches obligation sets per
// generation so that stale conclusions are refused instead of served.
type ObligationSnapshotRecalc struct {
	mu       sync.Mutex
	recalcMu sync.Mutex

	maxComponents int
	maxEdges      int

	generation    uint64
	policyVersion int

	components map[string]string
	edges      map[edgeKey]struct{}
	children   map[string]map[string]struct{}
	parents    map[string]map[string]struct{}
	cache      map[string]*cacheEntry

	cacheHits      int
	cacheMisses    int
	invalidations  int
	recalculations int
}

// NewObligationSnapshotRecalc creates an instance whose graph accepts at most
// maxComponents components and maxEdges edges.
func NewObligationSnapshotRecalc(maxComponents, maxEdges int) *ObligationSnapshotRecalc {
	return &ObligationSnapshotRecalc{
		maxComponents: maxComponents,
		maxEdges:      maxEdges,
		components:    make(map[string]string),
		edges:         make(map[edgeKey]struct{}),
		children:      make(map[string]map[string]struct{}),
		parents:       make(map[string]map[string]struct{}),
		cache:         make(map[string]*cacheEntry),
	}
}

func limitReached(limit, current int) bool {
	return limit >= 0 && current >= limit
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func (o *ObligationSnapshotRecalc) bumpGenerationLocked() {
	o.generation++
	for _, entry := range o.cache {
		entry.generation = o.generation
		entry.policyVersion = o.policyVersion
	}
}

// closureUpLocked returns the seeds together with all of their ancestors.
func (o *ObligationSnapshotRecalc) closureUpLocked(seeds []string) []string {
	seen := make(map[string]struct{}, len(seeds))
	stack := make([]string, 0, len(seeds))
	for _, id := range seeds {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		stack = append(stack, id)
	}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for parent := range o.parents[cur] {
			if _, ok := seen[parent]; ok {
				continue
			}
			seen[parent] = struct{}{}
			stack = append(stack, parent)
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (o *ObligationSnapshotRecalc) invalidateClosureLocked(seeds []string) {
	for _, id := range o.closureUpLocked(seeds) {
		entry := o.cache[id]
		if entry == nil || !entry.valid {
			continue
		}
		entry.valid = false
		o.invalidations++
	}
}

func (o *ObligationSnapshotRecalc) reachesLocked(start, target string) bool {
	seen := make(map[string]struct{})
	stack := []string{start}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == target {
			return true
		}
		if _, ok := seen[cur]; ok {
			continue
		}
		seen[cur] = struct{}{}
		for child := range o.children[cur] {
			if _, ok := seen[child]; !ok {
				stack = append(stack, child)
			}
		}
	}
	return false
}

func (o *ObligationSnapshotRecalc) obligationsLocked(id string) []string {
	seen := make(map[string]struct{})
	licenses := make(map[string]struct{})
	stack := []string{id}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, ok := seen[cur]; ok {
			continue
		}
		seen[cur] = struct{}{}
		if license, ok := o.components[cur]; ok {
			licenses[license] = struct{}{}
		}
		for child := range o.children[cur] {
			if _, ok := seen[child]; !ok {
				stack = append(stack, child)
			}
		}
	}
	out := make([]string, 0, len(licenses))
	for license := range licenses {
		out = append(out, license)
	}
	sort.Strings(out)
	return out
}

func (o *ObligationSnapshotRecalc) componentsLocked() []string {
	out := make([]string, 0, len(o.components))
	for id := range o.components {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (o *ObligationSnapshotRecalc) edgesLocked() []EdgeView {
	out := make([]EdgeView, 0, len(o.edges))
	for edge := range o.edges {
		out = append(out, EdgeView{Parent: edge.parent, Child: edge.child})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Parent != out[j].Parent {
			return out[i].Parent < out[j].Parent
		}
		return out[i].Child < out[j].Child
	})
	return out
}

// AddComponent registers a component with its declared licence. Repeating the
// same licence is a no-op; a different licence invalidates the component and
// every ancestor.
func (o *ObligationSnapshotRecalc) AddComponent(id, license string) error {
	if id == "" || license == "" {
		return ErrInvalidComponent
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	if current, ok := o.components[id]; ok {
		if current == license {
			return nil
		}
		o.components[id] = license
		o.invalidateClosureLocked([]string{id})
		o.bumpGenerationLocked()
		return nil
	}

	if limitReached(o.maxComponents, len(o.components)) {
		return ErrLimitExceeded
	}

	o.components[id] = license
	o.cache[id] = &cacheEntry{
		generation:    o.generation,
		policyVersion: o.policyVersion,
	}
	o.bumpGenerationLocked()
	return nil
}

// AddEdge records that parent depends on child. The edge is refused when it
// would close a cycle or when the graph is full.
func (o *ObligationSnapshotRecalc) AddEdge(parent, child string) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if _, ok := o.components[parent]; !ok {
		return ErrUnknownComponent
	}
	if _, ok := o.components[child]; !ok {
		return ErrUnknownComponent
	}

	key := edgeKey{parent: parent, child: child}
	if _, ok := o.edges[key]; ok {
		return nil
	}
	if limitReached(o.maxEdges, len(o.edges)) {
		return ErrLimitExceeded
	}
	if parent == child || o.reachesLocked(child, parent) {
		return ErrCycle
	}

	o.edges[key] = struct{}{}
	if o.children[parent] == nil {
		o.children[parent] = make(map[string]struct{})
	}
	o.children[parent][child] = struct{}{}
	if o.parents[child] == nil {
		o.parents[child] = make(map[string]struct{})
	}
	o.parents[child][parent] = struct{}{}

	o.invalidateClosureLocked([]string{parent})
	o.bumpGenerationLocked()
	return nil
}

// RemoveEdge drops a dependency edge and invalidates the component that
// inherited through it together with its ancestors.
func (o *ObligationSnapshotRecalc) RemoveEdge(parent, child string) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	key := edgeKey{parent: parent, child: child}
	if _, ok := o.edges[key]; !ok {
		return ErrEdgeNotFound
	}

	delete(o.edges, key)
	if children := o.children[parent]; children != nil {
		delete(children, child)
		if len(children) == 0 {
			delete(o.children, parent)
		}
	}
	if parents := o.parents[child]; parents != nil {
		delete(parents, parent)
		if len(parents) == 0 {
			delete(o.parents, child)
		}
	}

	o.invalidateClosureLocked([]string{parent})
	o.bumpGenerationLocked()
	return nil
}

// Resolve returns the committed obligation set of a component for the given
// generation, or a stale/mismatch error instead of an old conclusion.
func (o *ObligationSnapshotRecalc) Resolve(id string, generation uint64) (ObligationView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if _, ok := o.components[id]; !ok {
		return ObligationView{}, ErrUnknownComponent
	}
	if generation > o.generation {
		return ObligationView{}, ErrGenerationMismatch
	}
	if generation < o.generation {
		return ObligationView{}, ErrStaleGeneration
	}

	entry := o.cache[id]
	if entry == nil || !entry.valid || entry.policyVersion != o.policyVersion {
		o.cacheMisses++
		return ObligationView{}, ErrStaleGeneration
	}

	entry.hits++
	o.cacheHits++
	return ObligationView{
		Component:     id,
		Licenses:      cloneStrings(entry.licenses),
		Generation:    generation,
		PolicyVersion: o.policyVersion,
	}, nil
}

// Recalculate recomputes the affected components and their ancestors and
// commits the result as one new generation.
func (o *ObligationSnapshotRecalc) Recalculate(affected []string) (int, error) {
	if !o.recalcMu.TryLock() {
		return 0, ErrRecalcBusy
	}
	defer o.recalcMu.Unlock()

	o.mu.Lock()
	defer o.mu.Unlock()

	for _, id := range affected {
		if _, ok := o.components[id]; !ok {
			return 0, ErrUnknownComponent
		}
	}

	closure := o.closureUpLocked(affected)
	computed := make(map[string][]string, len(closure))
	for _, id := range closure {
		computed[id] = o.obligationsLocked(id)
	}

	o.generation++
	for id, entry := range o.cache {
		entry.generation = o.generation
		entry.policyVersion = o.policyVersion
		if licenses, ok := computed[id]; ok {
			entry.licenses = licenses
			entry.valid = true
		}
	}
	o.recalculations++

	return len(closure), nil
}

// Generation reports the current graph generation.
func (o *ObligationSnapshotRecalc) Generation() uint64 {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.generation
}

// CacheState reports the cache entry of one component.
func (o *ObligationSnapshotRecalc) CacheState(id string) (CacheEntryView, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if _, ok := o.components[id]; !ok {
		return CacheEntryView{}, ErrUnknownComponent
	}
	entry := o.cache[id]
	if entry == nil {
		return CacheEntryView{}, ErrStaleGeneration
	}
	return CacheEntryView{
		Component:     id,
		Generation:    entry.generation,
		PolicyVersion: entry.policyVersion,
		Valid:         entry.valid,
		Licenses:      cloneStrings(entry.licenses),
		Hits:          entry.hits,
	}, nil
}

// Invalidate marks one component as stale without changing the generation.
func (o *ObligationSnapshotRecalc) Invalidate(id string) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	entry, ok := o.cache[id]
	if _, exists := o.components[id]; !exists {
		return ErrUnknownComponent
	}
	if ok && entry.valid {
		entry.valid = false
		o.invalidations++
	}
	return nil
}

// SetPolicyVersion switches the compliance policy version that participates in
// every cache key.
func (o *ObligationSnapshotRecalc) SetPolicyVersion(v int) error {
	if v < 0 {
		return ErrInvalidPolicy
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	if o.policyVersion == v {
		return nil
	}
	o.policyVersion = v
	for _, entry := range o.cache {
		entry.policyVersion = v
		if entry.valid {
			entry.valid = false
			o.invalidations++
		}
	}
	return nil
}

// Components lists the registered component identifiers in ascending order.
func (o *ObligationSnapshotRecalc) Components() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.componentsLocked()
}

// Edges lists the dependency edges ordered by parent and then child.
func (o *ObligationSnapshotRecalc) Edges() []EdgeView {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.edgesLocked()
}

const snapshotVersion = 1

type snapshotComponent struct {
	ID      string `json:"id"`
	License string `json:"license"`
}

type snapshotCacheEntry struct {
	Component     string   `json:"component"`
	Generation    uint64   `json:"generation"`
	PolicyVersion int      `json:"policy_version"`
	Valid         bool     `json:"valid"`
	Licenses      []string `json:"licenses"`
	Hits          int      `json:"hits"`
}

type snapshotCounters struct {
	CacheHits      int `json:"cache_hits"`
	CacheMisses    int `json:"cache_misses"`
	Invalidations  int `json:"invalidations"`
	Recalculations int `json:"recalculations"`
}

type snapshotData struct {
	Version       int                  `json:"version"`
	Generation    uint64               `json:"generation"`
	PolicyVersion int                  `json:"policy_version"`
	Components    []snapshotComponent  `json:"components"`
	Edges         []EdgeView           `json:"edges"`
	Cache         []snapshotCacheEntry `json:"cache"`
	Counters      snapshotCounters     `json:"counters"`
}

// Snapshot serializes the graph, the generation, the policy version and the
// cache entries.
func (o *ObligationSnapshotRecalc) Snapshot() ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	data := snapshotData{
		Version:       snapshotVersion,
		Generation:    o.generation,
		PolicyVersion: o.policyVersion,
		Counters: snapshotCounters{
			CacheHits:      o.cacheHits,
			CacheMisses:    o.cacheMisses,
			Invalidations:  o.invalidations,
			Recalculations: o.recalculations,
		},
	}

	components := o.componentsLocked()
	data.Components = make([]snapshotComponent, 0, len(components))
	for _, id := range components {
		data.Components = append(data.Components, snapshotComponent{ID: id, License: o.components[id]})
	}

	data.Edges = o.edgesLocked()

	entries := make([]snapshotCacheEntry, 0, len(o.cache))
	for id, entry := range o.cache {
		entries = append(entries, snapshotCacheEntry{
			Component:     id,
			Generation:    entry.generation,
			PolicyVersion: entry.policyVersion,
			Valid:         entry.valid,
			Licenses:      cloneStrings(entry.licenses),
			Hits:          entry.hits,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Component < entries[j].Component
	})
	data.Cache = entries

	payload, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return payload, nil
}

func invalidSnapshot(err error) error {
	if err == nil {
		return ErrInvalidSnapshot
	}
	return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
}

func validateSnapshot(data *snapshotData) error {
	if data.Version != snapshotVersion {
		return invalidSnapshot(fmt.Errorf("unsupported snapshot version %d", data.Version))
	}
	if data.PolicyVersion < 0 {
		return invalidSnapshot(fmt.Errorf("negative policy version %d", data.PolicyVersion))
	}
	if data.Counters.CacheHits < 0 || data.Counters.CacheMisses < 0 ||
		data.Counters.Invalidations < 0 || data.Counters.Recalculations < 0 {
		return invalidSnapshot(fmt.Errorf("negative counter"))
	}

	components := make(map[string]struct{}, len(data.Components))
	for _, component := range data.Components {
		if component.ID == "" || component.License == "" {
			return invalidSnapshot(fmt.Errorf("blank component identity"))
		}
		if _, ok := components[component.ID]; ok {
			return invalidSnapshot(fmt.Errorf("duplicate component %q", component.ID))
		}
		components[component.ID] = struct{}{}
	}

	adjacency := make(map[string][]string, len(components))
	edges := make(map[edgeKey]struct{}, len(data.Edges))
	for _, edge := range data.Edges {
		if _, ok := components[edge.Parent]; !ok {
			return invalidSnapshot(fmt.Errorf("edge parent %q is unknown", edge.Parent))
		}
		if _, ok := components[edge.Child]; !ok {
			return invalidSnapshot(fmt.Errorf("edge child %q is unknown", edge.Child))
		}
		key := edgeKey{parent: edge.Parent, child: edge.Child}
		if _, ok := edges[key]; ok {
			return invalidSnapshot(fmt.Errorf("duplicate edge %q -> %q", edge.Parent, edge.Child))
		}
		edges[key] = struct{}{}
		adjacency[edge.Parent] = append(adjacency[edge.Parent], edge.Child)
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(components))
	var visit func(string) bool
	visit = func(id string) bool {
		switch state[id] {
		case visiting:
			return true
		case visited:
			return false
		}
		state[id] = visiting
		for _, child := range adjacency[id] {
			if visit(child) {
				return true
			}
		}
		state[id] = visited
		return false
	}
	for id := range components {
		if state[id] == unvisited && visit(id) {
			return invalidSnapshot(fmt.Errorf("snapshot graph contains a cycle"))
		}
	}

	cache := make(map[string]struct{}, len(data.Cache))
	for _, entry := range data.Cache {
		if _, ok := components[entry.Component]; !ok {
			return invalidSnapshot(fmt.Errorf("cache entry for unknown component %q", entry.Component))
		}
		if _, ok := cache[entry.Component]; ok {
			return invalidSnapshot(fmt.Errorf("duplicate cache entry for %q", entry.Component))
		}
		cache[entry.Component] = struct{}{}
		if entry.Generation != data.Generation {
			return invalidSnapshot(fmt.Errorf("cache key generation mismatch for %q", entry.Component))
		}
		if entry.PolicyVersion != data.PolicyVersion {
			return invalidSnapshot(fmt.Errorf("cache key policy mismatch for %q", entry.Component))
		}
		if entry.Hits < 0 {
			return invalidSnapshot(fmt.Errorf("negative cache hits for %q", entry.Component))
		}
		if entry.Valid {
			if len(entry.Licenses) == 0 {
				return invalidSnapshot(fmt.Errorf("valid cache entry for %q has no obligations", entry.Component))
			}
			for i, license := range entry.Licenses {
				if license == "" {
					return invalidSnapshot(fmt.Errorf("blank obligation for %q", entry.Component))
				}
				if i > 0 && entry.Licenses[i-1] >= license {
					return invalidSnapshot(fmt.Errorf("obligations for %q are not sorted and unique", entry.Component))
				}
			}
		}
	}
	if len(cache) != len(components) {
		return invalidSnapshot(fmt.Errorf("cache does not cover every component"))
	}
	return nil
}

// Restore replaces the graph and the cache with snapshot content.
func (o *ObligationSnapshotRecalc) Restore(data []byte) error {
	var decoded snapshotData
	if err := json.Unmarshal(data, &decoded); err != nil {
		return invalidSnapshot(err)
	}
	if err := validateSnapshot(&decoded); err != nil {
		return err
	}

	components := make(map[string]string, len(decoded.Components))
	for _, component := range decoded.Components {
		components[component.ID] = component.License
	}

	edges := make(map[edgeKey]struct{}, len(decoded.Edges))
	children := make(map[string]map[string]struct{})
	parents := make(map[string]map[string]struct{})
	for _, edge := range decoded.Edges {
		key := edgeKey{parent: edge.Parent, child: edge.Child}
		edges[key] = struct{}{}
		if children[edge.Parent] == nil {
			children[edge.Parent] = make(map[string]struct{})
		}
		children[edge.Parent][edge.Child] = struct{}{}
		if parents[edge.Child] == nil {
			parents[edge.Child] = make(map[string]struct{})
		}
		parents[edge.Child][edge.Parent] = struct{}{}
	}

	cache := make(map[string]*cacheEntry, len(decoded.Cache))
	for _, entry := range decoded.Cache {
		cache[entry.Component] = &cacheEntry{
			generation:    entry.Generation,
			policyVersion: entry.PolicyVersion,
			valid:         entry.Valid,
			licenses:      cloneStrings(entry.Licenses),
			hits:          entry.Hits,
		}
	}

	o.recalcMu.Lock()
	defer o.recalcMu.Unlock()
	o.mu.Lock()
	defer o.mu.Unlock()

	o.generation = decoded.Generation
	o.policyVersion = decoded.PolicyVersion
	o.components = components
	o.edges = edges
	o.children = children
	o.parents = parents
	o.cache = cache
	o.cacheHits = decoded.Counters.CacheHits
	o.cacheMisses = decoded.Counters.CacheMisses
	o.invalidations = decoded.Counters.Invalidations
	o.recalculations = decoded.Counters.Recalculations
	return nil
}

// Stats summarizes the graph and the cache counters.
func (o *ObligationSnapshotRecalc) Stats() Stats {
	o.mu.Lock()
	defer o.mu.Unlock()

	valid := 0
	for _, entry := range o.cache {
		if entry.valid {
			valid++
		}
	}
	return Stats{
		Components:     len(o.components),
		Edges:          len(o.edges),
		Generation:     o.generation,
		PolicyVersion:  o.policyVersion,
		ValidEntries:   valid,
		CacheHits:      o.cacheHits,
		CacheMisses:    o.cacheMisses,
		Invalidations:  o.invalidations,
		Recalculations: o.recalculations,
	}
}
