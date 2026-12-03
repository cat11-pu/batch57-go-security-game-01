package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the layer graph.
var (
	// ErrLayerNotFound reports a blank layer identity, an unknown layer or an
	// unknown package path.
	ErrLayerNotFound = errors.New("layer not found")
	// ErrDuplicateLayer reports a layer identity that is already registered.
	ErrDuplicateLayer = errors.New("layer already registered")
	// ErrParentGeneration reports an append whose parent belongs to an older
	// generation than the live one.
	ErrParentGeneration = errors.New("parent layer belongs to an older generation")
	// ErrStaleGeneration reports an append or a query that carries an older
	// generation than the live one.
	ErrStaleGeneration = errors.New("stale generation")
	// ErrCacheStale reports an origin read that followed a restore: the saved
	// attribution is invalid and must be recomputed from the live layer graph.
	ErrCacheStale = errors.New("origin cache is stale")
	// ErrGenerationMismatch reports a whole-graph check that found a layer edge
	// or a cache mark inconsistent with the live generation.
	ErrGenerationMismatch = errors.New("layer generation mismatch")
	// ErrCycle reports a layer edge that would make the parent chain form a
	// cycle.
	ErrCycle = errors.New("layer graph contains a cycle")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid layer graph snapshot")
)

// Audit event kinds. A generation change writes exactly one record.
const (
	// AuditAppend marks the record written when an append moves the graph to a
	// new generation.
	AuditAppend = "append"
)

// maxAuditRecords bounds the append-only audit history. When a new record
// exceeds the bound, only the oldest record is discarded.
const maxAuditRecords = 10

// Layer is one node of the layer graph: its identity, the parent edge, the
// generation it was created in and the whitening mark kept by the scanner.
type Layer struct {
	ID         string
	Parent     string
	Generation int
	White      bool
}

// AuditRecord is one append-only record of a generation change.
type AuditRecord struct {
	Seq        int
	Generation int
	LayerID    string
	Kind       string
}

// Snapshot carries the layer nodes with their parent edges and whitening
// marks, the attribution results and the current generation.
type Snapshot struct {
	Generation int
	Layers     []Layer
	Origins    map[string]string
	Audits     []AuditRecord
}

// GraphStats summarizes the layer graph and its attribution cache.
type GraphStats struct {
	Layers             int
	Generations        int
	CacheHits          int
	CacheInvalidations int
}

// LayerGraphSnapshot keeps image layers by generation, binds every appended
// layer to the live generation, attributes package paths to the deepest layer
// that owns them and drops saved attributions when a snapshot is restored.
type LayerGraphSnapshot struct {
	mu sync.RWMutex

	generation int
	layers     map[string]*Layer

	origins          map[string]string
	originGeneration int
	cacheStale       bool

	cacheHits          int
	cacheInvalidations int

	audits []AuditRecord
}

// NewLayerGraphSnapshot creates an empty graph at its first generation.
func NewLayerGraphSnapshot() *LayerGraphSnapshot {
	return &LayerGraphSnapshot{
		generation:       1,
		layers:           make(map[string]*Layer),
		origins:          make(map[string]string),
		originGeneration: 1,
	}
}

// AddLayer registers one layer below parent at the live generation. A blank or
// unknown parent is reported as ErrLayerNotFound; a duplicate identity is
// rejected without touching the existing node or its parent edge.
func (g *LayerGraphSnapshot) AddLayer(id, parent string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if id == "" {
		return ErrLayerNotFound
	}
	if _, exists := g.layers[id]; exists {
		return ErrDuplicateLayer
	}
	if parent != "" {
		p, exists := g.layers[parent]
		if !exists {
			return ErrLayerNotFound
		}
		if p.Generation != g.generation {
			return ErrParentGeneration
		}
	}

	g.layers[id] = &Layer{
		ID:         id,
		Parent:     parent,
		Generation: g.generation,
	}
	g.invalidateCacheLocked()
	return nil
}

// AppendLayer appends one layer to the parent and moves the graph to a new
// generation. The parent must belong to the live generation.
func (g *LayerGraphSnapshot) AppendLayer(id, parent string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if id == "" {
		return ErrLayerNotFound
	}

	if _, exists := g.layers[id]; exists {
		if parent != "" {
			p, exists := g.layers[parent]
			if !exists {
				return ErrLayerNotFound
			}
			if p.Generation != g.generation {
				return ErrParentGeneration
			}
			if g.wouldCycleLocked(id, parent) {
				return ErrCycle
			}
		}
		return ErrDuplicateLayer
	}

	if parent != "" {
		p, exists := g.layers[parent]
		if !exists {
			return ErrLayerNotFound
		}
		if p.Generation != g.generation {
			return ErrParentGeneration
		}
		if g.wouldCycleLocked(id, parent) {
			return ErrCycle
		}
	}

	// All checks have passed, so commit the node, generation and audit record
	// together while the graph is locked.
	g.generation++
	g.layers[id] = &Layer{
		ID:         id,
		Parent:     parent,
		Generation: g.generation,
	}
	g.invalidateCacheLocked()
	g.appendAuditLocked(AuditRecord{
		Seq:        g.generation - 1,
		Generation: g.generation,
		LayerID:    id,
		Kind:       AuditAppend,
	})
	return nil
}

// Origin reports the layer that owns the package path, resolving to the
// deepest registered layer whose identity is a path prefix of the package.
func (g *LayerGraphSnapshot) Origin(pkg string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pkg == "" {
		return "", ErrLayerNotFound
	}

	if g.cacheStale {
		// Saved attributions are never served after a restore. Recompute for
		// this path from the live graph, but still report the stale cache once.
		g.cacheStale = false
		g.origins = make(map[string]string)
		g.originGeneration = g.generation
		if origin, ok := g.resolveOriginLocked(pkg); ok {
			g.origins[pkg] = origin
		}
		return "", ErrCacheStale
	}

	if origin, ok := g.origins[pkg]; ok {
		g.cacheHits++
		return origin, nil
	}

	if len(g.origins) > 0 && g.originGeneration != g.generation {
		g.invalidateCacheLocked()
	}

	origin, ok := g.resolveOriginLocked(pkg)
	if !ok {
		return "", ErrLayerNotFound
	}
	if g.origins == nil {
		g.origins = make(map[string]string)
	}
	g.origins[pkg] = origin
	g.originGeneration = g.generation
	return origin, nil
}

// Chain reports the layer identities from the base layer down to id.
func (g *LayerGraphSnapshot) Chain(id string) ([]string, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if id == "" {
		return nil, ErrLayerNotFound
	}
	layer, ok := g.layers[id]
	if !ok {
		return nil, ErrLayerNotFound
	}
	if layer.Generation != g.generation {
		return nil, ErrStaleGeneration
	}

	reversed := make([]string, 0)
	seen := make(map[string]bool)
	for current := id; current != ""; {
		if seen[current] {
			return nil, ErrCycle
		}
		seen[current] = true
		reversed = append(reversed, current)
		node, ok := g.layers[current]
		if !ok {
			return nil, ErrLayerNotFound
		}
		current = node.Parent
	}

	chain := make([]string, len(reversed))
	for i := range reversed {
		chain[len(reversed)-1-i] = reversed[i]
	}
	return chain, nil
}

// Generation reports the live generation of the graph.
func (g *LayerGraphSnapshot) Generation() int {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.generation
}

// InvalidateCache drops every attribution result computed so far.
func (g *LayerGraphSnapshot) InvalidateCache() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.invalidateCacheLocked()
	return nil
}

// Validate checks the parent edges, the generations and the attribution cache
// for consistency without changing any state.
func (g *LayerGraphSnapshot) Validate() error {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if g.generation < 1 {
		return ErrGenerationMismatch
	}

	for id, layer := range g.layers {
		if layer == nil || id == "" || layer.ID != id {
			return ErrGenerationMismatch
		}
		if layer.Generation < 1 || layer.Generation > g.generation {
			return ErrGenerationMismatch
		}
		if layer.Parent != "" {
			parent, ok := g.layers[layer.Parent]
			if !ok {
				return ErrGenerationMismatch
			}
			if parent.Generation > layer.Generation {
				return ErrGenerationMismatch
			}
		}
	}

	for id := range g.layers {
		seen := make(map[string]bool)
		for current := id; current != ""; {
			if seen[current] {
				return ErrGenerationMismatch
			}
			seen[current] = true
			layer, ok := g.layers[current]
			if !ok {
				return ErrGenerationMismatch
			}
			current = layer.Parent
		}
	}

	if !g.cacheStale && len(g.origins) > 0 {
		if g.originGeneration != g.generation {
			return ErrGenerationMismatch
		}
		for pkg, id := range g.origins {
			if pkg == "" || id == "" {
				return ErrGenerationMismatch
			}
			if _, ok := g.layers[id]; !ok {
				return ErrGenerationMismatch
			}
		}
	}

	return nil
}

// ListLayers reports every registered layer identity in ascending order.
func (g *LayerGraphSnapshot) ListLayers() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ids := make([]string, 0, len(g.layers))
	for id := range g.layers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Snapshot reports the layers, parent edges, whitening marks, attribution
// results, audit records and the current generation.
func (g *LayerGraphSnapshot) Snapshot() Snapshot {
	g.mu.RLock()
	defer g.mu.RUnlock()

	layers := make([]Layer, 0, len(g.layers))
	for _, layer := range g.layers {
		layers = append(layers, *layer)
	}
	sort.Slice(layers, func(i, j int) bool {
		return layers[i].ID < layers[j].ID
	})

	origins := make(map[string]string, len(g.origins))
	for pkg, id := range g.origins {
		origins[pkg] = id
	}

	audits := make([]AuditRecord, len(g.audits))
	copy(audits, g.audits)

	return Snapshot{
		Generation: g.generation,
		Layers:     layers,
		Origins:    origins,
		Audits:     audits,
	}
}

// Restore replaces the graph content with the snapshot and marks every saved
// attribution as invalid.
func (g *LayerGraphSnapshot) Restore(s Snapshot) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validateSnapshot(s); err != nil {
		return err
	}
	if s.Generation < g.generation {
		return ErrStaleGeneration
	}

	layers := make(map[string]*Layer, len(s.Layers))
	for _, layer := range s.Layers {
		copied := layer
		layers[layer.ID] = &copied
	}

	audits := make([]AuditRecord, len(s.Audits))
	copy(audits, s.Audits)
	if len(audits) > maxAuditRecords {
		audits = audits[len(audits)-maxAuditRecords:]
	}

	g.generation = s.Generation
	g.layers = layers
	g.origins = make(map[string]string)
	g.originGeneration = g.generation
	g.cacheStale = true
	g.cacheInvalidations++
	g.audits = audits
	return nil
}

// Stats summarizes the layer count, the generation and cache activity.
func (g *LayerGraphSnapshot) Stats() GraphStats {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return GraphStats{
		Layers:             len(g.layers),
		Generations:        g.generation,
		CacheHits:          g.cacheHits,
		CacheInvalidations: g.cacheInvalidations,
	}
}

func (g *LayerGraphSnapshot) invalidateCacheLocked() {
	g.origins = make(map[string]string)
	g.originGeneration = g.generation
	g.cacheStale = false
	g.cacheInvalidations++
}

func (g *LayerGraphSnapshot) appendAuditLocked(record AuditRecord) {
	g.audits = append(g.audits, record)
	if len(g.audits) > maxAuditRecords {
		g.audits = g.audits[len(g.audits)-maxAuditRecords:]
	}
}

func (g *LayerGraphSnapshot) wouldCycleLocked(id, parent string) bool {
	if parent == "" {
		return false
	}
	seen := make(map[string]bool)
	for current := parent; current != ""; {
		if current == id {
			return true
		}
		if seen[current] {
			return true
		}
		seen[current] = true
		layer, ok := g.layers[current]
		if !ok {
			return false
		}
		current = layer.Parent
	}
	return false
}

func (g *LayerGraphSnapshot) resolveOriginLocked(pkg string) (string, bool) {
	best := ""
	for id := range g.layers {
		if !layerPrefix(id, pkg) {
			continue
		}
		if best == "" || len(id) > len(best) || (len(id) == len(best) && id < best) {
			best = id
		}
	}
	return best, best != ""
}

func layerPrefix(id, pkg string) bool {
	if id == "" || pkg == "" {
		return false
	}
	if pkg == id {
		return true
	}
	if !strings.HasPrefix(pkg, id) {
		return false
	}
	if strings.HasSuffix(id, "/") {
		return true
	}
	next := pkg[len(id)]
	return next == '/'
}

func validateSnapshot(s Snapshot) error {
	if s.Generation < 1 {
		return ErrInvalidSnapshot
	}

	layers := make(map[string]Layer, len(s.Layers))
	for _, layer := range s.Layers {
		if layer.ID == "" {
			return ErrInvalidSnapshot
		}
		if _, duplicate := layers[layer.ID]; duplicate {
			return ErrInvalidSnapshot
		}
		if layer.Generation < 1 || layer.Generation > s.Generation {
			return ErrInvalidSnapshot
		}
		layers[layer.ID] = layer
	}

	for _, layer := range layers {
		if layer.Parent == "" {
			continue
		}
		parent, ok := layers[layer.Parent]
		if !ok {
			return ErrInvalidSnapshot
		}
		if parent.Generation > layer.Generation {
			return ErrInvalidSnapshot
		}
	}

	for id := range layers {
		seen := make(map[string]bool)
		for current := id; current != ""; {
			if seen[current] {
				return ErrInvalidSnapshot
			}
			seen[current] = true
			layer, ok := layers[current]
			if !ok {
				return ErrInvalidSnapshot
			}
			current = layer.Parent
		}
	}

	for pkg, id := range s.Origins {
		if pkg == "" || id == "" {
			return ErrInvalidSnapshot
		}
		if _, ok := layers[id]; !ok {
			return ErrInvalidSnapshot
		}
	}

	for _, record := range s.Audits {
		if record.Seq <= 0 || record.Generation < 1 || record.Generation > s.Generation {
			return ErrInvalidSnapshot
		}
		if record.Kind != AuditAppend {
			return ErrInvalidSnapshot
		}
	}

	return nil
}
