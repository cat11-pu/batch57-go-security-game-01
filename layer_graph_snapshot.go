package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
type LayerGraphSnapshot struct{}

// NewLayerGraphSnapshot creates an empty graph at its first generation.
func NewLayerGraphSnapshot() *LayerGraphSnapshot {
	return &LayerGraphSnapshot{}
}

// AddLayer registers one layer below parent at the live generation. A blank or
// unknown parent is reported as ErrLayerNotFound; a duplicate identity is
// rejected without touching the existing node or its parent edge.
func (g *LayerGraphSnapshot) AddLayer(id, parent string) error {
	return errNotImplemented
}

// AppendLayer appends one layer to the parent and moves the graph to a new
// generation. The parent must belong to the live generation.
func (g *LayerGraphSnapshot) AppendLayer(id, parent string) error {
	return errNotImplemented
}

// Origin reports the layer that owns the package path, resolving to the
// deepest registered layer whose identity is a path prefix of the package.
func (g *LayerGraphSnapshot) Origin(pkg string) (string, error) {
	return "", errNotImplemented
}

// Chain reports the layer identities from the base layer down to id.
func (g *LayerGraphSnapshot) Chain(id string) ([]string, error) {
	return nil, errNotImplemented
}

// Generation reports the live generation of the graph.
func (g *LayerGraphSnapshot) Generation() int {
	return 0
}

// InvalidateCache drops every attribution result computed so far.
func (g *LayerGraphSnapshot) InvalidateCache() error {
	return errNotImplemented
}

// Validate checks the parent edges, the generations and the attribution cache
// for consistency without changing any state.
func (g *LayerGraphSnapshot) Validate() error {
	return errNotImplemented
}

// ListLayers reports every registered layer identity in ascending order.
func (g *LayerGraphSnapshot) ListLayers() []string {
	return nil
}

// Snapshot reports the layers, parent edges, whitening marks, attribution
// results, audit records and the current generation.
func (g *LayerGraphSnapshot) Snapshot() Snapshot {
	return Snapshot{}
}

// Restore replaces the graph content with the snapshot and marks every saved
// attribution as invalid.
func (g *LayerGraphSnapshot) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the layer count, the generation and cache activity.
func (g *LayerGraphSnapshot) Stats() GraphStats {
	return GraphStats{}
}
