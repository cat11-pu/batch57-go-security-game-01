package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// ObligationSnapshotRecalc keeps a licence dependency graph, stamps every
// graph change with a new generation and caches obligation sets per
// generation so that stale conclusions are refused instead of served.
type ObligationSnapshotRecalc struct {
	maxComponents int
	maxEdges      int
}

// NewObligationSnapshotRecalc creates an instance whose graph accepts at most
// maxComponents components and maxEdges edges.
func NewObligationSnapshotRecalc(maxComponents, maxEdges int) *ObligationSnapshotRecalc {
	return &ObligationSnapshotRecalc{maxComponents: maxComponents, maxEdges: maxEdges}
}

// AddComponent registers a component with its declared licence. Repeating the
// same licence is a no-op; a different licence invalidates the component and
// every ancestor.
func (o *ObligationSnapshotRecalc) AddComponent(id, license string) error {
	return errNotImplemented
}

// AddEdge records that parent depends on child. The edge is refused when it
// would close a cycle or when the graph is full.
func (o *ObligationSnapshotRecalc) AddEdge(parent, child string) error {
	return errNotImplemented
}

// RemoveEdge drops a dependency edge and invalidates the component that
// inherited through it together with its ancestors.
func (o *ObligationSnapshotRecalc) RemoveEdge(parent, child string) error {
	return errNotImplemented
}

// Resolve returns the committed obligation set of a component for the given
// generation, or a stale/mismatch error instead of an old conclusion.
func (o *ObligationSnapshotRecalc) Resolve(id string, generation uint64) (ObligationView, error) {
	return ObligationView{}, errNotImplemented
}

// Recalculate recomputes the affected components and their ancestors and
// commits the result as one new generation.
func (o *ObligationSnapshotRecalc) Recalculate(affected []string) (int, error) {
	return 0, errNotImplemented
}

// Generation reports the current graph generation.
func (o *ObligationSnapshotRecalc) Generation() uint64 {
	return 0
}

// CacheState reports the cache entry of one component.
func (o *ObligationSnapshotRecalc) CacheState(id string) (CacheEntryView, error) {
	return CacheEntryView{}, errNotImplemented
}

// Invalidate marks one component as stale without changing the generation.
func (o *ObligationSnapshotRecalc) Invalidate(id string) error {
	return errNotImplemented
}

// SetPolicyVersion switches the compliance policy version that participates in
// every cache key.
func (o *ObligationSnapshotRecalc) SetPolicyVersion(v int) error {
	return errNotImplemented
}

// Components lists the registered component identifiers in ascending order.
func (o *ObligationSnapshotRecalc) Components() []string {
	return nil
}

// Edges lists the dependency edges ordered by parent and then child.
func (o *ObligationSnapshotRecalc) Edges() []EdgeView {
	return nil
}

// Snapshot serializes the graph, the generation, the policy version and the
// cache entries.
func (o *ObligationSnapshotRecalc) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the graph and the cache with snapshot content.
func (o *ObligationSnapshotRecalc) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the graph and the cache counters.
func (o *ObligationSnapshotRecalc) Stats() Stats {
	return Stats{}
}
