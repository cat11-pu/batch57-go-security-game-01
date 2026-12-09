package task

import "errors"

var (
	ErrInvalidConfig        = errors.New("invalid config")
	ErrGraphExists          = errors.New("render graph already declared")
	ErrGraphUnknown         = errors.New("render graph is unknown")
	ErrInvalidBinding       = errors.New("invalid alias bytes or span")
	ErrBudgetExceeded       = errors.New("render graph byte budget exceeded")
	ErrCapacityExceeded     = errors.New("alias capacity exceeded")
	ErrAliasUnknown         = errors.New("alias is unknown")
	ErrAliasReleased        = errors.New("alias was already released")
	ErrAliasExpired         = errors.New("alias has expired")
	ErrGenerationStale      = errors.New("alias generation is stale")
	ErrGenerationRegression = errors.New("generation cannot regress or be reused")
	ErrInvalidSnapshot      = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config controls the hard limits of an AliasLedger.
type Config struct {
	MaxGraphs     int
	MaxAliases    int
	MaxAliasSize  int64
	MaxSpan       uint64
	MaxTotalBytes int64
}

// Stats is a point-in-time counter view. It is copied, never shared.
type Stats struct {
	Graphs             int
	ActiveAliases      int
	BytesInUse         int64
	Binds              uint64
	Releases           uint64
	Reclaimed          uint64
	Fenced             uint64
	Rejected           uint64
	GenerationAdvances uint64
}

// GraphInfo is a read-only view of one render graph.
type GraphInfo struct {
	Name          string
	Budget        int64
	Used          int64
	Generation    uint64
	ActiveAliases int
}

// AliasInfo is a read-only view of one resource alias binding.
type AliasInfo struct {
	ID         uint64
	Graph      string
	Generation uint64
	Bytes      int64
	ExpireAt   uint64
	Active     bool
}

// AliasLedger is a concurrent render-graph alias budget machine with generation
// fencing and deterministic snapshots.
type AliasLedger struct{}

// NewAliasLedger validates cfg and returns an empty ledger.
func NewAliasLedger(cfg Config) (*AliasLedger, error) {
	return &AliasLedger{}, nil
}

// DeclareGraph creates a render graph with a positive byte budget.
func (l *AliasLedger) DeclareGraph(name string, budget int64) error {
	return errNotImplemented
}

// Bind reserves bytes from the graph budget at the given generation and returns
// an alias id that expires at tick+span.
func (l *AliasLedger) Bind(graph string, generation uint64, size int64, span uint64, tick uint64) (uint64, error) {
	return 0, errNotImplemented
}

// ExtendSpan prolongs an active alias. An alias at or past its expiry is
// reclaimed first and then reported as expired.
func (l *AliasLedger) ExtendSpan(id uint64, generation uint64, span uint64, tick uint64) error {
	return errNotImplemented
}

// Release frees the alias bytes exactly once.
func (l *AliasLedger) Release(id uint64) error {
	return errNotImplemented
}

// AdvanceGeneration moves a graph to a strictly greater generation and fences
// every alias of the old generation.
func (l *AliasLedger) AdvanceGeneration(graph string, generation uint64) error {
	return errNotImplemented
}

// Reclaim frees every active alias whose expiry is at or before tick.
func (l *AliasLedger) Reclaim(tick uint64) int {
	return 0
}

// Snapshot serializes the live state deterministically.
func (l *AliasLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates the whole snapshot into a temporary state and swaps only on
// success. Any inconsistency leaves the current state untouched.
func (l *AliasLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters.
func (l *AliasLedger) Stats() Stats {
	return Stats{}
}

// GraphInfo returns a copy of one graph's state.
func (l *AliasLedger) GraphInfo(name string) (GraphInfo, error) {
	return GraphInfo{}, errNotImplemented
}

// AliasInfo returns a copy of one alias's state.
func (l *AliasLedger) AliasInfo(id uint64) (AliasInfo, error) {
	return AliasInfo{}, errNotImplemented
}
