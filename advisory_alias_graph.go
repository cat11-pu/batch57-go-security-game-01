package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const snapshotVersion = 1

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

type sourceRecord struct {
	name  string
	quota int
	used  int
}

type advisoryRecord struct {
	id         string
	source     string
	score      int64
	root       string
	generation uint64
}

type clusterRecord struct {
	root       string
	generation uint64
	severity   int64
	conflicts  uint64
	members    map[string]*advisoryRecord
	aliases    map[string]struct{}
}

// AdvisoryGraph is a concurrent advisory alias/severity state machine with
// generation-stamped roots and forward-only snapshots.
type AdvisoryGraph struct {
	mu          sync.Mutex
	cfg         Config
	sources     map[string]*sourceRecord
	advisories  map[string]*advisoryRecord
	clusters    map[string]*clusterRecord
	aliasOwners map[string]string
	stats       Stats
}

type snapshotSource struct {
	Name  string `json:"name"`
	Quota int    `json:"quota"`
	Used  int    `json:"used"`
}

type snapshotMember struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Score  int64  `json:"score"`
}

type snapshotCluster struct {
	Root       string           `json:"root"`
	Generation uint64           `json:"generation"`
	Severity   int64            `json:"severity"`
	Conflicts  uint64           `json:"conflicts"`
	Members    []snapshotMember `json:"members"`
	Aliases    []string         `json:"aliases"`
}

type snapshotDocument struct {
	Version  int               `json:"version"`
	Config   Config            `json:"config"`
	Stats    Stats             `json:"stats"`
	Sources  []snapshotSource  `json:"sources"`
	Clusters []snapshotCluster `json:"clusters"`
}

type snapshotState struct {
	cfg         Config
	stats       Stats
	sources     map[string]*sourceRecord
	advisories  map[string]*advisoryRecord
	clusters    map[string]*clusterRecord
	aliasOwners map[string]string
}

// NewAdvisoryGraph validates cfg and returns an empty graph.
func NewAdvisoryGraph(cfg Config) (*AdvisoryGraph, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &AdvisoryGraph{
		cfg:         cfg,
		sources:     make(map[string]*sourceRecord),
		advisories:  make(map[string]*advisoryRecord),
		clusters:    make(map[string]*clusterRecord),
		aliasOwners: make(map[string]string),
	}, nil
}

func validateConfig(cfg Config) error {
	if cfg.MaxAdvisories <= 0 || cfg.MaxClusterSize <= 0 || cfg.MaxAliases <= 0 ||
		cfg.MaxScore <= 0 || cfg.MaxGeneration == 0 {
		return ErrInvalidConfig
	}
	return nil
}

func blankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func sortedMapKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedAliasNames(aliases map[string]struct{}) []string {
	names := make([]string, 0, len(aliases))
	for alias := range aliases {
		names = append(names, alias)
	}
	sort.Strings(names)
	return names
}

func (g *AdvisoryGraph) reject(err error) error {
	g.stats.Rejections++
	return err
}

func (g *AdvisoryGraph) resolveHandle(handle Handle) (*clusterRecord, error) {
	if blankIdentifier(handle.Root) {
		return nil, ErrInvalidName
	}
	if cluster, ok := g.clusters[handle.Root]; ok {
		if cluster.generation != handle.Generation {
			return nil, ErrStaleHandle
		}
		return cluster, nil
	}
	if _, ok := g.advisories[handle.Root]; ok {
		return nil, ErrStaleHandle
	}
	return nil, ErrAdvisoryUnknown
}

func clusterInfoFromRecord(cluster *clusterRecord) ClusterInfo {
	return ClusterInfo{
		Root:       cluster.root,
		Generation: cluster.generation,
		Severity:   cluster.severity,
		Members:    len(cluster.members),
		Aliases:    len(cluster.aliases),
		Conflicts:  cluster.conflicts,
	}
}

func maximumScore(members map[string]*advisoryRecord) int64 {
	severity := int64(0)
	first := true
	for _, member := range members {
		if first || member.score > severity {
			severity = member.score
			first = false
		}
	}
	return severity
}

// RegisterSource creates an advisory source with a positive quota.
func (g *AdvisoryGraph) RegisterSource(name string, quota int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(name) {
		return g.reject(ErrInvalidName)
	}
	if quota <= 0 {
		return g.reject(ErrInvalidQuota)
	}
	if _, exists := g.sources[name]; exists {
		return g.reject(ErrSourceExists)
	}

	g.sources[name] = &sourceRecord{name: name, quota: quota}
	g.stats.Sources++
	return nil
}

// AddAdvisory registers an advisory under a source and returns its root handle.
func (g *AdvisoryGraph) AddAdvisory(source, id string, score int64) (Handle, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(id) {
		return Handle{}, g.reject(ErrInvalidName)
	}
	if score < 0 || score > g.cfg.MaxScore {
		return Handle{}, g.reject(ErrInvalidScore)
	}
	sourceRecord, ok := g.sources[source]
	if !ok {
		return Handle{}, g.reject(ErrSourceUnknown)
	}
	if _, exists := g.advisories[id]; exists {
		return Handle{}, g.reject(ErrAdvisoryExists)
	}
	if g.stats.Advisories >= g.cfg.MaxAdvisories {
		return Handle{}, g.reject(ErrCapacityExceeded)
	}
	if sourceRecord.used >= sourceRecord.quota {
		return Handle{}, g.reject(ErrQuotaExceeded)
	}

	advisory := &advisoryRecord{
		id:         id,
		source:     source,
		score:      score,
		root:       id,
		generation: 1,
	}
	cluster := &clusterRecord{
		root:       id,
		generation: 1,
		severity:   score,
		members:    map[string]*advisoryRecord{id: advisory},
		aliases:    make(map[string]struct{}),
	}

	g.advisories[id] = advisory
	g.clusters[id] = cluster
	sourceRecord.used++
	g.stats.Advisories++
	g.stats.Clusters++
	return Handle{Root: id, Generation: 1}, nil
}

// BindAlias attaches an alias to the cluster behind a current handle.
func (g *AdvisoryGraph) BindAlias(h Handle, alias string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(alias) {
		return g.reject(ErrInvalidName)
	}
	cluster, err := g.resolveHandle(h)
	if err != nil {
		return g.reject(err)
	}

	if owner, exists := g.aliasOwners[alias]; exists {
		if owner == cluster.root {
			return g.reject(ErrAliasExists)
		}
		cluster.conflicts++
		g.stats.Conflicts++
		return g.reject(ErrAliasConflict)
	}
	if len(cluster.aliases) >= g.cfg.MaxAliases {
		return g.reject(ErrAliasLimit)
	}

	cluster.aliases[alias] = struct{}{}
	g.aliasOwners[alias] = cluster.root
	g.stats.Aliases++
	return nil
}

// Merge folds two clusters into one and bumps the generation.
func (g *AdvisoryGraph) Merge(a, b Handle) (Handle, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	first, err := g.resolveHandle(a)
	if err != nil {
		return Handle{}, g.reject(err)
	}
	second, err := g.resolveHandle(b)
	if err != nil {
		return Handle{}, g.reject(err)
	}
	if first.root == second.root {
		return Handle{}, g.reject(ErrSelfMerge)
	}
	if len(first.members)+len(second.members) > g.cfg.MaxClusterSize {
		return Handle{}, g.reject(ErrClusterFull)
	}
	if len(first.aliases)+len(second.aliases) > g.cfg.MaxAliases {
		return Handle{}, g.reject(ErrAliasLimit)
	}
	highestGeneration := first.generation
	if second.generation > highestGeneration {
		highestGeneration = second.generation
	}
	if highestGeneration >= g.cfg.MaxGeneration {
		return Handle{}, g.reject(ErrGenerationLimit)
	}
	newGeneration := highestGeneration + 1

	root := first.root
	if second.root < root {
		root = second.root
	}
	merged := &clusterRecord{
		root:       root,
		generation: newGeneration,
		members:    make(map[string]*advisoryRecord, len(first.members)+len(second.members)),
		aliases:    make(map[string]struct{}, len(first.aliases)+len(second.aliases)),
	}

	for _, cluster := range []*clusterRecord{first, second} {
		for id, member := range cluster.members {
			member.root = root
			member.generation = newGeneration
			merged.members[id] = member
		}
		for alias := range cluster.aliases {
			merged.aliases[alias] = struct{}{}
			g.aliasOwners[alias] = root
		}
		merged.conflicts += cluster.conflicts
	}
	merged.severity = maximumScore(merged.members)

	delete(g.clusters, first.root)
	delete(g.clusters, second.root)
	g.clusters[root] = merged
	g.stats.Clusters--
	g.stats.Merges++

	return Handle{Root: root, Generation: newGeneration}, nil
}

// Escalate sets one member's score and returns the propagated cluster severity.
func (g *AdvisoryGraph) Escalate(h Handle, id string, score int64) (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if score < 0 || score > g.cfg.MaxScore {
		return 0, g.reject(ErrInvalidScore)
	}
	cluster, err := g.resolveHandle(h)
	if err != nil {
		return 0, g.reject(err)
	}
	member, ok := cluster.members[id]
	if !ok {
		return 0, g.reject(ErrAdvisoryUnknown)
	}

	member.score = score
	cluster.severity = maximumScore(cluster.members)
	return cluster.severity, nil
}

// LookupAlias resolves an alias to its current cluster.
func (g *AdvisoryGraph) LookupAlias(alias string) (ClusterInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(alias) {
		return ClusterInfo{}, ErrInvalidName
	}
	root, ok := g.aliasOwners[alias]
	if !ok {
		return ClusterInfo{}, ErrAliasUnknown
	}
	cluster, ok := g.clusters[root]
	if !ok {
		return ClusterInfo{}, ErrAliasUnknown
	}
	return clusterInfoFromRecord(cluster), nil
}

// ClusterInfo returns the cluster containing the given advisory id.
func (g *AdvisoryGraph) ClusterInfo(id string) (ClusterInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(id) {
		return ClusterInfo{}, ErrInvalidName
	}
	advisory, ok := g.advisories[id]
	if !ok {
		return ClusterInfo{}, ErrAdvisoryUnknown
	}
	cluster, ok := g.clusters[advisory.root]
	if !ok {
		return ClusterInfo{}, ErrAdvisoryUnknown
	}
	return clusterInfoFromRecord(cluster), nil
}

// AdvisoryInfo returns a read-only view of one advisory.
func (g *AdvisoryGraph) AdvisoryInfo(id string) (AdvisoryInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(id) {
		return AdvisoryInfo{}, ErrInvalidName
	}
	advisory, ok := g.advisories[id]
	if !ok {
		return AdvisoryInfo{}, ErrAdvisoryUnknown
	}
	cluster, ok := g.clusters[advisory.root]
	if !ok {
		return AdvisoryInfo{}, ErrAdvisoryUnknown
	}
	return AdvisoryInfo{
		ID:         advisory.id,
		Source:     advisory.source,
		Root:       cluster.root,
		Generation: cluster.generation,
		Score:      advisory.score,
		Members:    len(cluster.members),
		Aliases:    sortedAliasNames(cluster.aliases),
	}, nil
}

// SourceInfo returns a read-only view of one source.
func (g *AdvisoryGraph) SourceInfo(name string) (SourceInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(name) {
		return SourceInfo{}, ErrInvalidName
	}
	source, ok := g.sources[name]
	if !ok {
		return SourceInfo{}, ErrSourceUnknown
	}
	return SourceInfo{Name: source.name, Quota: source.quota, Used: source.used}, nil
}

// Stats returns a copy of the current counters.
func (g *AdvisoryGraph) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// Snapshot serializes the whole state deterministically.
func (g *AdvisoryGraph) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	document := snapshotDocument{
		Version:  snapshotVersion,
		Config:   g.cfg,
		Stats:    g.stats,
		Sources:  make([]snapshotSource, 0, len(g.sources)),
		Clusters: make([]snapshotCluster, 0, len(g.clusters)),
	}

	for _, name := range sortedMapKeys(g.sources) {
		source := g.sources[name]
		document.Sources = append(document.Sources, snapshotSource{
			Name:  source.name,
			Quota: source.quota,
			Used:  source.used,
		})
	}

	for _, root := range sortedMapKeys(g.clusters) {
		cluster := g.clusters[root]
		members := make([]snapshotMember, 0, len(cluster.members))
		for _, advisory := range cluster.members {
			members = append(members, snapshotMember{
				ID:     advisory.id,
				Source: advisory.source,
				Score:  advisory.score,
			})
		}
		sort.Slice(members, func(i, j int) bool {
			return members[i].ID < members[j].ID
		})

		document.Clusters = append(document.Clusters, snapshotCluster{
			Root:       cluster.root,
			Generation: cluster.generation,
			Severity:   cluster.severity,
			Conflicts:  cluster.conflicts,
			Members:    members,
			Aliases:    sortedAliasNames(cluster.aliases),
		})
	}

	return json.Marshal(document)
}

func decodeSnapshot(data []byte) (*snapshotDocument, error) {
	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, ErrInvalidSnapshot
	}
	if document.Version != snapshotVersion {
		return nil, ErrInvalidSnapshot
	}
	return &document, nil
}

func buildSnapshotState(document *snapshotDocument) (*snapshotState, error) {
	if err := validateConfig(document.Config); err != nil {
		return nil, ErrInvalidSnapshot
	}

	state := &snapshotState{
		cfg:         document.Config,
		stats:       document.Stats,
		sources:     make(map[string]*sourceRecord, len(document.Sources)),
		advisories:  make(map[string]*advisoryRecord),
		clusters:    make(map[string]*clusterRecord, len(document.Clusters)),
		aliasOwners: make(map[string]string),
	}
	sourceUsage := make(map[string]int)

	for _, source := range document.Sources {
		if blankIdentifier(source.Name) || source.Quota <= 0 || source.Used < 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := state.sources[source.Name]; exists {
			return nil, ErrInvalidSnapshot
		}
		state.sources[source.Name] = &sourceRecord{
			name:  source.Name,
			quota: source.Quota,
			used:  source.Used,
		}
	}

	for _, item := range document.Clusters {
		if blankIdentifier(item.Root) || item.Generation == 0 ||
			item.Generation > document.Config.MaxGeneration || len(item.Members) == 0 ||
			len(item.Members) > document.Config.MaxClusterSize ||
			len(item.Aliases) > document.Config.MaxAliases {
			return nil, ErrInvalidSnapshot
		}

		cluster := &clusterRecord{
			root:       item.Root,
			generation: item.Generation,
			severity:   item.Severity,
			conflicts:  item.Conflicts,
			members:    make(map[string]*advisoryRecord, len(item.Members)),
			aliases:    make(map[string]struct{}, len(item.Aliases)),
		}

		minimumMemberID := ""
		expectedSeverity := int64(0)
		haveMember := false
		for _, member := range item.Members {
			if blankIdentifier(member.ID) || member.Score < 0 ||
				member.Score > document.Config.MaxScore {
				return nil, ErrInvalidSnapshot
			}
			if _, ok := state.sources[member.Source]; !ok {
				return nil, ErrInvalidSnapshot
			}
			if _, exists := state.advisories[member.ID]; exists {
				return nil, ErrInvalidSnapshot
			}

			advisory := &advisoryRecord{
				id:         member.ID,
				source:     member.Source,
				score:      member.Score,
				root:       item.Root,
				generation: item.Generation,
			}
			state.advisories[member.ID] = advisory
			cluster.members[member.ID] = advisory
			sourceUsage[member.Source]++

			if !haveMember || member.Score > expectedSeverity {
				expectedSeverity = member.Score
				haveMember = true
			}
			if minimumMemberID == "" || member.ID < minimumMemberID {
				minimumMemberID = member.ID
			}
		}

		if item.Root != minimumMemberID || item.Severity != expectedSeverity {
			return nil, ErrInvalidSnapshot
		}

		for _, alias := range item.Aliases {
			if blankIdentifier(alias) {
				return nil, ErrInvalidSnapshot
			}
			if _, exists := state.aliasOwners[alias]; exists {
				return nil, ErrInvalidSnapshot
			}
			cluster.aliases[alias] = struct{}{}
			state.aliasOwners[alias] = item.Root
		}

		if _, exists := state.clusters[item.Root]; exists {
			return nil, ErrInvalidSnapshot
		}
		state.clusters[item.Root] = cluster
	}

	if len(state.advisories) > document.Config.MaxAdvisories {
		return nil, ErrInvalidSnapshot
	}
	for name, source := range state.sources {
		if source.used != sourceUsage[name] || source.used > source.quota {
			return nil, ErrInvalidSnapshot
		}
	}
	return state, nil
}

func validateSnapshotStats(document *snapshotDocument, state *snapshotState) error {
	conflictTotal := uint64(0)
	for _, cluster := range state.clusters {
		conflictTotal += cluster.conflicts
	}
	expectedMerges := uint64(len(state.advisories) - len(state.clusters))

	if document.Stats.Sources != len(state.sources) ||
		document.Stats.Advisories != len(state.advisories) ||
		document.Stats.Clusters != len(state.clusters) ||
		document.Stats.Aliases != len(state.aliasOwners) ||
		document.Stats.Merges != expectedMerges ||
		document.Stats.Conflicts != conflictTotal {
		return ErrInvalidSnapshot
	}
	return nil
}

func (g *AdvisoryGraph) ensureForwardSnapshot(candidate *snapshotState) error {
	if len(g.advisories) == 0 {
		return nil
	}

	for name, source := range g.sources {
		restoredSource, ok := candidate.sources[name]
		if !ok || restoredSource.used < source.used {
			return ErrSnapshotRollback
		}
	}

	for id, current := range g.advisories {
		restored, ok := candidate.advisories[id]
		if !ok || restored.source != current.source {
			return ErrSnapshotRollback
		}
	}

	liveClusterRoots := make(map[string]string, len(g.clusters))
	for liveRoot, liveCluster := range g.clusters {
		candidateRoot := ""
		for _, member := range liveCluster.members {
			restored := candidate.advisories[member.id]
			if restored == nil {
				return ErrSnapshotRollback
			}
			if candidateRoot == "" {
				candidateRoot = restored.root
			} else if candidateRoot != restored.root {
				return ErrSnapshotRollback
			}
		}
		candidateCluster, ok := candidate.clusters[candidateRoot]
		if !ok || candidateCluster.generation < liveCluster.generation {
			return ErrSnapshotRollback
		}
		liveClusterRoots[liveRoot] = candidateRoot
	}

	for alias, liveRoot := range g.aliasOwners {
		candidateRoot, ok := candidate.aliasOwners[alias]
		if !ok || candidateRoot != liveClusterRoots[liveRoot] {
			return ErrSnapshotRollback
		}
	}

	return nil
}

func (g *AdvisoryGraph) installSnapshot(candidate *snapshotState) {
	g.cfg = candidate.cfg
	g.stats = candidate.stats
	g.sources = candidate.sources
	g.advisories = candidate.advisories
	g.clusters = candidate.clusters
	g.aliasOwners = candidate.aliasOwners
}

// Restore validates a snapshot and swaps it in atomically.
func (g *AdvisoryGraph) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	document, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	candidate, err := buildSnapshotState(document)
	if err != nil {
		return err
	}
	if err := g.ensureForwardSnapshot(candidate); err != nil {
		return err
	}
	if err := validateSnapshotStats(document, candidate); err != nil {
		return err
	}

	g.installSnapshot(candidate)
	return nil
}
