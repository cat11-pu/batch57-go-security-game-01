package task

import "errors"

// Error sentinels returned by the advisory graph.
var (
	ErrInvalidConfig    = errors.New("invalid config")
	ErrInvalidName      = errors.New("identifier must not be blank")
	ErrInvalidScore     = errors.New("severity score is out of range")
	ErrInvalidQuota     = errors.New("source quota must be positive")
	ErrSourceExists     = errors.New("source already exists")
	ErrSourceUnknown    = errors.New("source is unknown")
	ErrAdvisoryExists   = errors.New("advisory already exists")
	ErrAdvisoryUnknown  = errors.New("advisory is unknown")
	ErrClusterFull      = errors.New("cluster member limit reached")
	ErrAliasExists      = errors.New("alias already belongs to this cluster")
	ErrAliasConflict    = errors.New("alias is claimed by another cluster")
	ErrAliasLimit       = errors.New("cluster alias limit reached")
	ErrAliasUnknown     = errors.New("alias is unknown")
	ErrCapacityExceeded = errors.New("advisory capacity exceeded")
	ErrQuotaExceeded    = errors.New("source quota exceeded")
	ErrSelfMerge        = errors.New("cannot merge a cluster with itself")
	ErrStaleHandle      = errors.New("cluster handle is stale")
	ErrGenerationLimit  = errors.New("generation limit reached")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
	ErrSnapshotRollback = errors.New("snapshot would roll back live state")
)

var errNotImplemented = errors.New("not implemented")

// Config holds the hard limits of an AdvisoryGraph.
type Config struct {
	MaxAdvisories  int    `json:"max_advisories"`
	MaxClusterSize int    `json:"max_cluster_size"`
	MaxAliases     int    `json:"max_aliases"`
	MaxScore       int64  `json:"max_score"`
	MaxGeneration  uint64 `json:"max_generation"`
}

// Handle is a generation-stamped reference to a cluster root. Every structural
// change bumps the generation, so a handle from before a merge is rejected.
type Handle struct {
	Root       string
	Generation uint64
}

// Stats is a point-in-time counter view. It is copied, never shared.
type Stats struct {
	Sources    int    `json:"sources"`
	Advisories int    `json:"advisories"`
	Clusters   int    `json:"clusters"`
	Aliases    int    `json:"aliases"`
	Merges     uint64 `json:"merges"`
	Conflicts  uint64 `json:"conflicts"`
	Rejections uint64 `json:"rejections"`
}

// SourceInfo is a read-only view of one advisory source.
type SourceInfo struct {
	Name  string
	Quota int
	Used  int
}

// AdvisoryInfo is a read-only view of one advisory and its cluster.
type AdvisoryInfo struct {
	ID         string
	Source     string
	Root       string
	Generation uint64
	Score      int64
	Members    int
	Aliases    []string
}

// ClusterInfo is a read-only view of one alias/severity cluster.
type ClusterInfo struct {
	Root       string
	Generation uint64
	Severity   int64
	Members    int
	Aliases    int
	Conflicts  uint64
}

// AdvisoryGraph is a concurrent advisory alias/severity state machine with
// generation-stamped roots and forward-only snapshots.
type AdvisoryGraph struct{}

// NewAdvisoryGraph validates cfg and returns an empty graph.
func NewAdvisoryGraph(cfg Config) (*AdvisoryGraph, error) {
	return nil, errNotImplemented
}

// RegisterSource creates an advisory source with a positive quota.
func (g *AdvisoryGraph) RegisterSource(name string, quota int) error {
	return errNotImplemented
}

// AddAdvisory registers an advisory under a source and returns its root handle.
func (g *AdvisoryGraph) AddAdvisory(source, id string, score int64) (Handle, error) {
	return Handle{}, errNotImplemented
}

// BindAlias attaches an alias to the cluster behind a current handle.
func (g *AdvisoryGraph) BindAlias(h Handle, alias string) error {
	return errNotImplemented
}

// Merge folds two clusters into one and bumps the generation.
func (g *AdvisoryGraph) Merge(a, b Handle) (Handle, error) {
	return Handle{}, errNotImplemented
}

// Escalate sets one member's score and returns the propagated cluster severity.
func (g *AdvisoryGraph) Escalate(h Handle, id string, score int64) (int64, error) {
	return 0, errNotImplemented
}

// LookupAlias resolves an alias to its current cluster.
func (g *AdvisoryGraph) LookupAlias(alias string) (ClusterInfo, error) {
	return ClusterInfo{}, errNotImplemented
}

// ClusterInfo returns the cluster containing the given advisory id.
func (g *AdvisoryGraph) ClusterInfo(id string) (ClusterInfo, error) {
	return ClusterInfo{}, errNotImplemented
}

// AdvisoryInfo returns a read-only view of one advisory.
func (g *AdvisoryGraph) AdvisoryInfo(id string) (AdvisoryInfo, error) {
	return AdvisoryInfo{}, errNotImplemented
}

// SourceInfo returns a read-only view of one source.
func (g *AdvisoryGraph) SourceInfo(name string) (SourceInfo, error) {
	return SourceInfo{}, errNotImplemented
}

// Stats returns a copy of the current counters.
func (g *AdvisoryGraph) Stats() Stats {
	return Stats{}
}

// Snapshot serializes the whole state deterministically.
func (g *AdvisoryGraph) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot and swaps it in atomically.
func (g *AdvisoryGraph) Restore(data []byte) error {
	return errNotImplemented
}
