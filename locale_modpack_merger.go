package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrBaseMissing reports a base catalog lookup before any base was loaded.
	ErrBaseMissing = errors.New("base catalog is not loaded")
	// ErrBaseLoaded reports a second attempt to load the base catalog.
	ErrBaseLoaded = errors.New("base catalog is already loaded")
	// ErrPackDuplicate reports a pack id that is already loaded.
	ErrPackDuplicate = errors.New("pack id is already loaded")
	// ErrPackMissing reports an unknown pack, a missing dependency or a pack
	// that other packs still require.
	ErrPackMissing = errors.New("pack is not loaded")
	// ErrPackCycle reports a dependency cycle among loaded packs.
	ErrPackCycle = errors.New("pack dependency cycle")
	// ErrPriorityInvalid reports a priority outside the allowed range.
	ErrPriorityInvalid = errors.New("pack priority is invalid")
	// ErrKeyMissing reports a key carried by neither the base catalog nor a
	// loaded pack.
	ErrKeyMissing = errors.New("catalog key is missing")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid merger snapshot")
	// ErrPackLimit reports a pack that exceeds the constructed pack count or
	// per-pack entry count.
	ErrPackLimit = errors.New("pack exceeds merger limits")
)

// Stats summarizes the catalogs and packs held by one merger.
type Stats struct {
	BaseEntries int
	PackEntries int
	Packs       int
	Keys        int
}

type packState struct {
	id       string
	priority int
	entries  map[string]string
	requires []string
}

type snapshotPack struct {
	ID       string            `json:"id"`
	Priority int               `json:"priority"`
	Entries  map[string]string `json:"entries"`
	Requires []string          `json:"requires"`
}

type snapshotDoc struct {
	Version    int               `json:"version"`
	BaseLoaded bool              `json:"base_loaded"`
	Base       map[string]string `json:"base"`
	Packs      []snapshotPack    `json:"packs"`
}

// LocaleModpackMerger merges a base locale catalog with prioritized mod packs
// into one stable entry view.
type LocaleModpackMerger struct {
	mu                sync.RWMutex
	maxPacks          int
	maxEntriesPerPack int
	baseLoaded        bool
	base              map[string]string
	packs             map[string]*packState
}

// NewLocaleModpackMerger creates an empty merger. Priorities accepted by the
// merger lie between zero and maxPacks inclusive; maxPacks also caps the number
// of loaded packs and maxEntriesPerPack caps the entries of one pack.
func NewLocaleModpackMerger(maxPacks, maxEntriesPerPack int) *LocaleModpackMerger {
	return &LocaleModpackMerger{
		maxPacks:          maxPacks,
		maxEntriesPerPack: maxEntriesPerPack,
		base:              make(map[string]string),
		packs:             make(map[string]*packState),
	}
}

// LoadBase installs the base catalog. The base catalog can be loaded only once.
func (m *LocaleModpackMerger) LoadBase(entries map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.baseLoaded {
		return ErrBaseLoaded
	}
	m.base = cloneEntries(entries)
	m.baseLoaded = true
	return nil
}

// AddPack loads one mod pack with an explicit priority and the pack ids it
// requires. Dependencies must already be loaded.
func (m *LocaleModpackMerger) AddPack(id string, priority int, entries map[string]string, requires []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.baseLoaded {
		return ErrBaseMissing
	}
	if _, ok := m.packs[id]; ok {
		return ErrPackDuplicate
	}
	if !m.priorityValid(priority) {
		return ErrPriorityInvalid
	}
	if m.maxPacks < 0 || len(m.packs) >= m.maxPacks {
		return ErrPackLimit
	}
	if m.maxEntriesPerPack < 0 || len(entries) > m.maxEntriesPerPack {
		return ErrPackLimit
	}

	deps := uniqueSorted(requires)
	for _, dep := range deps {
		if dep == id {
			continue
		}
		if _, ok := m.packs[dep]; !ok {
			return ErrPackMissing
		}
	}

	candidate := &packState{
		id:       id,
		priority: priority,
		entries:  cloneEntries(entries),
		requires: deps,
	}
	if cycle := m.cycleWith(candidate); len(cycle) > 0 {
		return cycleError(cycle)
	}

	m.packs[id] = candidate
	return nil
}

// RemovePack unloads one pack and recalculates the entry view.
func (m *LocaleModpackMerger) RemovePack(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	p, ok := m.packs[id]
	if !ok {
		return ErrPackMissing
	}
	for _, other := range m.packs {
		if other.id == id {
			continue
		}
		for _, dep := range other.requires {
			if dep == p.id {
				return ErrPackMissing
			}
		}
	}
	delete(m.packs, id)
	return nil
}

// Resolve reports the effective value and the covering pack id of one key. An
// empty pack id means the value comes from the base catalog.
func (m *LocaleModpackMerger) Resolve(key string) (string, string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if !m.baseLoaded {
		return "", "", ErrBaseMissing
	}
	if best := m.bestPackForKey(key); best != nil {
		return best.entries[key], best.id, nil
	}
	if value, ok := m.base[key]; ok {
		return value, "", nil
	}
	return "", "", ErrKeyMissing
}

// Sources lists the pack ids that cover one key, ordered by priority.
func (m *LocaleModpackMerger) Sources(key string) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	covering := make([]*packState, 0, len(m.packs))
	for _, p := range m.packs {
		if _, ok := p.entries[key]; ok {
			covering = append(covering, p)
		}
	}
	sortPacks(covering)

	ids := make([]string, len(covering))
	for i, p := range covering {
		ids[i] = p.id
	}
	return ids
}

// Packs lists the loaded pack ids.
func (m *LocaleModpackMerger) Packs() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	ids := make([]string, 0, len(m.packs))
	for id := range m.packs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// SetPriority changes the priority of a loaded pack and recalculates the view.
func (m *LocaleModpackMerger) SetPriority(id string, priority int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	p, ok := m.packs[id]
	if !ok {
		return ErrPackMissing
	}
	if !m.priorityValid(priority) {
		return ErrPriorityInvalid
	}
	p.priority = priority
	return nil
}

// Missing reports dependencies of one pack that are not loaded.
func (m *LocaleModpackMerger) Missing(id string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if _, ok := m.packs[id]; !ok {
		return nil, ErrPackMissing
	}

	missing := make(map[string]struct{})
	visited := make(map[string]bool)
	var walk func(string)
	walk = func(node string) {
		if visited[node] {
			return
		}
		visited[node] = true
		p, ok := m.packs[node]
		if !ok {
			return
		}
		for _, dep := range p.requires {
			if _, ok := m.packs[dep]; ok {
				walk(dep)
				continue
			}
			missing[dep] = struct{}{}
		}
	}
	walk(id)

	result := make([]string, 0, len(missing))
	for dep := range missing {
		result = append(result, dep)
	}
	sort.Strings(result)
	return result, nil
}

// Snapshot serializes the base catalog, packs, priorities, dependencies and
// effective sources.
func (m *LocaleModpackMerger) Snapshot() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	doc := snapshotDoc{
		Version:    1,
		BaseLoaded: m.baseLoaded,
		Base:       cloneEntries(m.base),
		Packs:      make([]snapshotPack, 0, len(m.packs)),
	}
	for _, p := range m.sortedPacks() {
		doc.Packs = append(doc.Packs, snapshotPack{
			ID:       p.id,
			Priority: p.priority,
			Entries:  cloneEntries(p.entries),
			Requires: append([]string(nil), p.requires...),
		})
	}
	return json.Marshal(doc)
}

// Restore replaces the merger state with the snapshot content.
func (m *LocaleModpackMerger) Restore(data []byte) error {
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrInvalidSnapshot
	}
	if doc.Version != 1 {
		return ErrInvalidSnapshot
	}
	if !doc.BaseLoaded && len(doc.Base) != 0 {
		return ErrInvalidSnapshot
	}
	if len(doc.Packs) > m.maxPacks {
		return ErrInvalidSnapshot
	}

	restored := make(map[string]*packState, len(doc.Packs))
	for _, sp := range doc.Packs {
		if _, ok := restored[sp.ID]; ok {
			return ErrInvalidSnapshot
		}
		if !m.priorityValid(sp.Priority) {
			return ErrInvalidSnapshot
		}
		if len(sp.Entries) > m.maxEntriesPerPack {
			return ErrInvalidSnapshot
		}
		restored[sp.ID] = &packState{
			id:       sp.ID,
			priority: sp.Priority,
			entries:  cloneEntries(sp.Entries),
			requires: uniqueSorted(sp.Requires),
		}
	}

	for _, p := range restored {
		for _, dep := range p.requires {
			if _, ok := restored[dep]; !ok {
				return ErrInvalidSnapshot
			}
		}
	}
	graph := make(map[string][]string, len(restored))
	for id, p := range restored {
		graph[id] = p.requires
	}
	if cycle := findCycle(graph); len(cycle) > 0 {
		return ErrInvalidSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.baseLoaded = doc.BaseLoaded
	m.base = cloneEntries(doc.Base)
	m.packs = restored
	return nil
}

// Stats summarizes the catalogs and packs held by the merger.
func (m *LocaleModpackMerger) Stats() Stats {
	m.mu.RLock()
	defer m.mu.RUnlock()

	stats := Stats{
		BaseEntries: len(m.base),
		Packs:       len(m.packs),
	}
	keys := make(map[string]struct{}, len(m.base))
	for key := range m.base {
		keys[key] = struct{}{}
	}
	for _, p := range m.packs {
		stats.PackEntries += len(p.entries)
		for key := range p.entries {
			keys[key] = struct{}{}
		}
	}
	stats.Keys = len(keys)
	return stats
}

func (m *LocaleModpackMerger) priorityValid(priority int) bool {
	return priority >= 0 && priority <= m.maxPacks
}

func (m *LocaleModpackMerger) bestPackForKey(key string) *packState {
	var best *packState
	for _, p := range m.packs {
		if _, ok := p.entries[key]; !ok {
			continue
		}
		if best == nil || packLess(p, best) {
			best = p
		}
	}
	return best
}

func (m *LocaleModpackMerger) sortedPacks() []*packState {
	packs := make([]*packState, 0, len(m.packs))
	for _, p := range m.packs {
		packs = append(packs, p)
	}
	sortPacks(packs)
	return packs
}

// cycleWith checks the graph formed by the loaded packs plus candidate.
func (m *LocaleModpackMerger) cycleWith(candidate *packState) []string {
	graph := make(map[string][]string, len(m.packs)+1)
	for id, p := range m.packs {
		graph[id] = p.requires
	}
	graph[candidate.id] = candidate.requires
	return findCycle(graph)
}

func packLess(a, b *packState) bool {
	if a.priority != b.priority {
		return a.priority > b.priority
	}
	return a.id < b.id
}

func sortPacks(packs []*packState) {
	sort.Slice(packs, func(i, j int) bool {
		return packLess(packs[i], packs[j])
	})
}

func cloneEntries(entries map[string]string) map[string]string {
	clone := make(map[string]string, len(entries))
	for key, value := range entries {
		clone[key] = value
	}
	return clone
}

func uniqueSorted(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		seen[value] = struct{}{}
	}
	result := make([]string, 0, len(seen))
	for value := range seen {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func cycleError(nodes []string) error {
	sorted := append([]string(nil), nodes...)
	sort.Strings(sorted)
	return fmt.Errorf("%w: %s", ErrPackCycle, strings.Join(sorted, ", "))
}

// findCycle returns the sorted ids of every pack that belongs to a dependency
// cycle. Each graph edge points from a pack to the packs it requires.
func findCycle(graph map[string][]string) []string {
	index := 0
	indices := make(map[string]int, len(graph))
	lowlink := make(map[string]int, len(graph))
	onStack := make(map[string]bool, len(graph))
	stack := make([]string, 0, len(graph))
	var result []string

	var strongConnect func(string)
	strongConnect = func(node string) {
		indices[node] = index
		lowlink[node] = index
		index++
		stack = append(stack, node)
		onStack[node] = true

		for _, next := range graph[node] {
			if _, ok := graph[next]; !ok {
				continue
			}
			if _, seen := indices[next]; !seen {
				strongConnect(next)
				if lowlink[next] < lowlink[node] {
					lowlink[node] = lowlink[next]
				}
			} else if onStack[next] && indices[next] < lowlink[node] {
				lowlink[node] = indices[next]
			}
		}

		if lowlink[node] != indices[node] {
			return
		}
		var component []string
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[last] = false
			component = append(component, last)
			if last == node {
				break
			}
		}
		if len(component) > 1 || requiresSelf(graph[node], node) {
			result = append(result, component...)
		}
	}

	ids := make([]string, 0, len(graph))
	for id := range graph {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if _, seen := indices[id]; !seen {
			strongConnect(id)
		}
	}
	sort.Strings(result)
	return result
}

func requiresSelf(requires []string, id string) bool {
	for _, dep := range requires {
		if dep == id {
			return true
		}
	}
	return false
}
