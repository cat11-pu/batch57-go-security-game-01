package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrAliasConflict reports that an alias is already declared by another
	// advisory. The declaration is still recorded so that the conflict stays
	// visible from both sides.
	ErrAliasConflict = errors.New("alias is already declared by another advisory")
	// ErrAdvisoryNotFound reports a blank or unknown advisory identifier.
	ErrAdvisoryNotFound = errors.New("advisory not found")
	// ErrAliasBound reports an alias that is not bound to any advisory yet.
	ErrAliasBound = errors.New("alias is not bound to any advisory")
	// ErrSplitNotAllowed reports a request to separate an alias from its
	// merged group.
	ErrSplitNotAllowed = errors.New("alias split is not allowed")
	// ErrEmptyAlias reports a blank alias after trimming surrounding space.
	ErrEmptyAlias = errors.New("empty alias")
	// ErrMergeCycle reports a merge that would close a cycle between aliases
	// that already share a group through existing merge edges.
	ErrMergeCycle = errors.New("merge would close a cycle")
	// ErrInvalidSnapshot reports snapshot data or a graph that cannot be
	// accepted without corrupting the stored alias graph.
	ErrInvalidSnapshot = errors.New("invalid advisory alias snapshot")
)

// AliasStats summarizes the advisories and aliases held by one union.
type AliasStats struct {
	// Advisories is the number of registered advisories.
	Advisories int
	// Aliases is the number of distinct normalised aliases.
	Aliases int
	// Groups is the number of alias groups that hold more than one alias.
	Groups int
	// Edges is the number of explicit merge edges.
	Edges int
	// Conflicts is the number of conflicting declarations recorded so far.
	Conflicts int
}

// aliasNode is one alias vertex of the advisory state graph.
type aliasNode struct {
	key     string
	display string
	sources []string
}

// snapshotNode is the serializable view of an alias node.
type snapshotNode struct {
	Key     string   `json:"key"`
	Display string   `json:"display"`
	Sources []string `json:"sources"`
}

// snapshotData is the serialized form of the whole union. It carries the
// graph nodes, the explicit merge edges and the alias-to-representative map.
type snapshotData struct {
	Version         int                 `json:"version"`
	Advisories      []string            `json:"advisories"`
	AdvisoryAliases map[string][]string `json:"advisory_aliases"`
	Nodes           []snapshotNode      `json:"nodes"`
	Edges           [][2]string         `json:"edges"`
	Representatives map[string]string   `json:"representatives"`
	Conflicts       int                 `json:"conflicts"`
}

// AdvisoryAliasUnion keeps the alias graph of vulnerability advisories: every
// alias is one node of a union-find structure, merges link two groups under a
// deterministic representative, and conflicting declarations stay visible
// instead of overwriting each other.
//
// There is exactly one representative notion: the root of the alias
// union-find. Merge, Find and the snapshot representative map all derive
// from that same structure.
type AdvisoryAliasUnion struct {
	mu sync.Mutex

	advisories map[string]struct{}
	// advAliases maps a canonical advisory id to the normalized alias keys it
	// has declared, including aliases that other advisories also declared.
	advAliases map[string]map[string]struct{}
	nodes      map[string]*aliasNode
	// dsu is the alias union-find over normalized alias keys. Each component
	// root is the deterministic representative of that group.
	dsu map[string]string
	// edges is the explicit merge state graph keyed by canonical unordered
	// normalized alias pairs. The graph is always a forest.
	edges map[[2]string]struct{}
	// conflicts is the number of declarations that collided with an alias
	// already declared by a different advisory.
	conflicts int
}

// NewAdvisoryAliasUnion creates an empty alias union.
func NewAdvisoryAliasUnion() *AdvisoryAliasUnion {
	return &AdvisoryAliasUnion{
		advisories: map[string]struct{}{},
		advAliases: map[string]map[string]struct{}{},
		nodes:      map[string]*aliasNode{},
		dsu:        map[string]string{},
		edges:      map[[2]string]struct{}{},
	}
}

// normalizeAlias is the comparison key: surrounding whitespace is trimmed and
// the result is lower-cased. Display text keeps the first-seen trimmed
// writing.
func normalizeAlias(alias string) string {
	return strings.ToLower(strings.TrimSpace(alias))
}

func normalizeAdvisory(id string) string {
	return strings.TrimSpace(id)
}

// sourcePriority gives the selection priority of an advisory source. The
// public API registers advisories without a priority, so every source shares
// the default priority and the advisory identifier lexicographic order is
// the deterministic tie-breaker. The ordering is a total order so that any
// merge interleaving converges on the same representative.
func sourcePriority(string) int { return 0 }

func invalidSnapshotf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidSnapshot, fmt.Sprintf(format, args...))
}

// bestSourceLocked returns the strongest source advisory of an alias node:
// highest source priority first, then the lexicographically smallest advisory
// identifier. The caller must hold u.mu.
func bestSourceLocked(node *aliasNode) string {
	best := node.sources[0]
	for _, source := range node.sources[1:] {
		if sourcePriority(source) > sourcePriority(best) ||
			(sourcePriority(source) == sourcePriority(best) && source < best) {
			best = source
		}
	}
	return best
}

// betterRepresentativeLocked returns the key of the better representative
// between two group roots. Ranking key: best source priority descending, best
// source advisory id ascending, then normalized alias key ascending as the
// final total-order tie-break. The caller must hold u.mu.
func (u *AdvisoryAliasUnion) betterRepresentativeLocked(aKey, bKey string) string {
	bestA := bestSourceLocked(u.nodes[aKey])
	bestB := bestSourceLocked(u.nodes[bKey])
	priorityA := sourcePriority(bestA)
	priorityB := sourcePriority(bestB)
	if priorityA != priorityB {
		if priorityA > priorityB {
			return aKey
		}
		return bKey
	}
	if bestA != bestB {
		if bestA < bestB {
			return aKey
		}
		return bKey
	}
	if aKey < bKey {
		return aKey
	}
	return bKey
}

// findRootLocked resolves the union-find root of key with path compression.
// The caller must hold u.mu.
func (u *AdvisoryAliasUnion) findRootLocked(key string) string {
	root := key
	for u.dsu[root] != root {
		root = u.dsu[root]
	}
	for u.dsu[key] != key {
		parent := u.dsu[key]
		u.dsu[key] = root
		key = parent
	}
	return root
}

// AddAdvisory registers an advisory identifier. Registering the same
// identifier twice is idempotent. A blank identifier is rejected with
// ErrAdvisoryNotFound.
func (u *AdvisoryAliasUnion) AddAdvisory(id string) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	advisoryID := normalizeAdvisory(id)
	if advisoryID == "" {
		return ErrAdvisoryNotFound
	}
	if _, exists := u.advisories[advisoryID]; exists {
		return nil
	}
	u.advisories[advisoryID] = struct{}{}
	u.advAliases[advisoryID] = map[string]struct{}{}
	return nil
}

// AddAlias records that an advisory declares an alias. The alias is compared
// trimmed and lower-cased, while the first-seen trimmed writing is kept for
// display. Re-declaring the same normalized alias from the same advisory is
// idempotent. A declaration of an alias already bound to another advisory is
// recorded as a conflict (both sources stay visible) and returns
// ErrAliasConflict without overwriting the existing representative.
func (u *AdvisoryAliasUnion) AddAlias(advisoryID, alias string) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	advisoryID = normalizeAdvisory(advisoryID)
	if _, known := u.advisories[advisoryID]; !known {
		return ErrAdvisoryNotFound
	}
	key := normalizeAlias(alias)
	if key == "" {
		return ErrEmptyAlias
	}

	if node, exists := u.nodes[key]; exists {
		for _, source := range node.sources {
			if source == advisoryID {
				// Same advisory re-declaring the same alias: idempotent.
				u.advAliases[advisoryID][key] = struct{}{}
				return nil
			}
		}
		// A different advisory claims the same alias: expose the conflict and
		// keep both sides; the existing node and representative are untouched.
		node.sources = append(node.sources, advisoryID)
		u.advAliases[advisoryID][key] = struct{}{}
		u.conflicts++
		return ErrAliasConflict
	}

	u.nodes[key] = &aliasNode{
		key:     key,
		display: strings.TrimSpace(alias),
		sources: []string{advisoryID},
	}
	u.dsu[key] = key
	u.advAliases[advisoryID][key] = struct{}{}
	return nil
}

// Merge joins the groups of two aliases and returns the representative alias
// of the merged group. The representative is chosen by source priority and
// then advisory identifier lexicographic order, so every merge order converges
// on the same answer. A self-merge and a repeated merge of an existing edge
// are idempotent and add nothing. Merging two aliases already connected by a
// path of explicit edges would close a cycle and returns ErrMergeCycle
// without changing any mapping.
func (u *AdvisoryAliasUnion) Merge(a, b string) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	keyA := normalizeAlias(a)
	keyB := normalizeAlias(b)
	if keyA == "" || keyB == "" {
		return "", ErrEmptyAlias
	}
	if _, exists := u.nodes[keyA]; !exists {
		return "", ErrAliasBound
	}
	if _, exists := u.nodes[keyB]; !exists {
		return "", ErrAliasBound
	}

	// A normalized alias merged with itself is an idempotent no-op.
	if keyA == keyB {
		root := u.findRootLocked(keyA)
		return u.nodes[root].display, nil
	}

	lo, hi := keyA, keyB
	if lo > hi {
		lo, hi = hi, lo
	}
	pair := [2]string{lo, hi}

	// The same unordered pair was merged before (in either direction): the
	// edge and representative already exist, so the call is idempotent.
	if _, exists := u.edges[pair]; exists {
		root := u.findRootLocked(keyA)
		return u.nodes[root].display, nil
	}

	rootA := u.findRootLocked(keyA)
	rootB := u.findRootLocked(keyB)
	if rootA == rootB {
		// Connected through other edges but no direct edge: adding this edge
		// would close a cycle in the state graph. Nothing is mutated.
		return "", ErrMergeCycle
	}

	winner := u.betterRepresentativeLocked(rootA, rootB)
	if winner == rootA {
		u.dsu[rootB] = rootA
	} else {
		u.dsu[rootA] = rootB
	}
	u.edges[pair] = struct{}{}

	return u.nodes[winner].display, nil
}

// Find reports the display writing of the representative of the group that
// holds alias. Every alias of a merged group resolves to the same
// representative, including aliases that were merged earlier.
func (u *AdvisoryAliasUnion) Find(alias string) (string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()

	key := normalizeAlias(alias)
	if key == "" {
		return "", false
	}
	if _, exists := u.nodes[key]; !exists {
		return "", false
	}
	root := u.findRootLocked(key)
	node, exists := u.nodes[root]
	if !exists {
		return "", false
	}
	return node.display, true
}

// Aliases lists the display writings of the aliases declared by one
// advisory, ordered by normalized alias key. An unknown or blank advisory
// identifier returns ErrAdvisoryNotFound.
func (u *AdvisoryAliasUnion) Aliases(id string) ([]string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	advisoryID := normalizeAdvisory(id)
	if _, known := u.advisories[advisoryID]; !known {
		return nil, ErrAdvisoryNotFound
	}

	keys := make([]string, 0, len(u.advAliases[advisoryID]))
	for key := range u.advAliases[advisoryID] {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	aliases := make([]string, 0, len(keys))
	for _, key := range keys {
		if node, exists := u.nodes[key]; exists {
			aliases = append(aliases, node.display)
		}
	}
	return aliases, nil
}

// Conflict lists every advisory that declared the normalized alias, in
// declaration order. A single declaration returns that one advisory; a
// collision returns both sides and never collapses them. A blank alias
// returns ErrEmptyAlias; an alias that no advisory ever declared returns
// ErrAliasBound.
func (u *AdvisoryAliasUnion) Conflict(alias string) ([]string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	key := normalizeAlias(alias)
	if key == "" {
		return nil, ErrEmptyAlias
	}
	node, exists := u.nodes[key]
	if !exists {
		return nil, ErrAliasBound
	}
	return append([]string(nil), node.sources...), nil
}

// Split rejects every request to separate an alias from its group. The merge
// graph is append-only and merged aliases cannot drift apart through new
// declarations. A blank alias is reported as ErrEmptyAlias before the
// blanket rejection.
func (u *AdvisoryAliasUnion) Split(alias string) error {
	if normalizeAlias(alias) == "" {
		return ErrEmptyAlias
	}
	return ErrSplitNotAllowed
}

// Validate checks the alias graph for structural consistency: index
// reciprocity, union-find integrity, forest-shaped merge edges and agreement
// between edges and representative groups.
func (u *AdvisoryAliasUnion) Validate() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.validateLocked()
}

func (u *AdvisoryAliasUnion) validateLocked() error {
	if len(u.dsu) != len(u.nodes) {
		return invalidSnapshotf("union-find has %d keys but %d nodes", len(u.dsu), len(u.nodes))
	}

	for key, node := range u.nodes {
		if node == nil || node.key != key || strings.TrimSpace(node.display) == "" {
			return invalidSnapshotf("malformed alias node %q", key)
		}
		if _, ok := u.dsu[key]; !ok {
			return invalidSnapshotf("node %q is missing from the union-find", key)
		}
		if len(node.sources) == 0 {
			return invalidSnapshotf("node %q has no declaring advisory", key)
		}
		seenSources := make(map[string]struct{}, len(node.sources))
		for _, source := range node.sources {
			if source == "" {
				return invalidSnapshotf("node %q has an empty source advisory", key)
			}
			if _, known := u.advisories[source]; !known {
				return invalidSnapshotf("node %q references unknown advisory %q", key, source)
			}
			if _, duplicate := seenSources[source]; duplicate {
				return invalidSnapshotf("node %q lists source %q twice", key, source)
			}
			seenSources[source] = struct{}{}
			index := u.advAliases[source]
			if index == nil {
				return invalidSnapshotf("advisory %q has no alias index", source)
			}
			if _, indexed := index[key]; !indexed {
				return invalidSnapshotf("declaration %q -> %q is missing from the advisory index", source, key)
			}
		}
	}

	for advisoryID, keys := range u.advAliases {
		if _, known := u.advisories[advisoryID]; !known {
			return invalidSnapshotf("alias index belongs to unknown advisory %q", advisoryID)
		}
		for key := range keys {
			node, exists := u.nodes[key]
			if !exists {
				return invalidSnapshotf("advisory %q indexes missing alias %q", advisoryID, key)
			}
			declared := false
			for _, source := range node.sources {
				if source == advisoryID {
					declared = true
					break
				}
			}
			if !declared {
				return invalidSnapshotf("advisory %q indexes %q without a matching source", advisoryID, key)
			}
		}
	}

	for key, parent := range u.dsu {
		if _, exists := u.nodes[parent]; !exists {
			return invalidSnapshotf("representative of %q points to missing node %q", key, parent)
		}
		visited := map[string]struct{}{}
		current := key
		for {
			if _, seen := visited[current]; seen {
				return invalidSnapshotf("union-find parent cycle at %q", key)
			}
			visited[current] = struct{}{}
			next := u.dsu[current]
			if next == current {
				break
			}
			if _, exists := u.nodes[next]; !exists {
				return invalidSnapshotf("parent chain of %q reaches missing node %q", key, next)
			}
			current = next
		}
	}

	edgeParent := make(map[string]string, len(u.nodes))
	for key := range u.nodes {
		edgeParent[key] = key
	}
	var edgeRoot func(string) string
	edgeRoot = func(key string) string {
		if edgeParent[key] != key {
			edgeParent[key] = edgeRoot(edgeParent[key])
		}
		return edgeParent[key]
	}

	for pair := range u.edges {
		lo, hi := pair[0], pair[1]
		if lo == "" || hi == "" {
			return invalidSnapshotf("edge has an empty endpoint")
		}
		if _, exists := u.nodes[lo]; !exists {
			return invalidSnapshotf("edge endpoint %q is not a node", lo)
		}
		if _, exists := u.nodes[hi]; !exists {
			return invalidSnapshotf("edge endpoint %q is not a node", hi)
		}
		if lo == hi {
			return invalidSnapshotf("merge edge %v is a self edge", pair)
		}
		if lo > hi {
			return invalidSnapshotf("merge edge %v is not canonically oriented", pair)
		}
		if u.findRootLocked(lo) != u.findRootLocked(hi) {
			return invalidSnapshotf("edge %v connects different representative groups", pair)
		}
		rootLo := edgeRoot(lo)
		rootHi := edgeRoot(hi)
		if rootLo == rootHi {
			return invalidSnapshotf("merge edge %v closes a graph cycle", pair)
		}
		edgeParent[rootLo] = rootHi
	}

	// Every representative group must be connected by its explicit edges.
	for key := range u.nodes {
		root := u.findRootLocked(key)
		if edgeRoot(key) != edgeRoot(root) {
			return invalidSnapshotf("alias group of %q is not connected by merge edges", key)
		}
	}

	return nil
}

// Nodes lists every alias node's display writing in deterministic order
// (ascending normalized alias key).
func (u *AdvisoryAliasUnion) Nodes() []string {
	u.mu.Lock()
	defer u.mu.Unlock()

	keys := make([]string, 0, len(u.nodes))
	for key := range u.nodes {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	nodes := make([]string, 0, len(keys))
	for _, key := range keys {
		nodes = append(nodes, u.nodes[key].display)
	}
	return nodes
}

// Edges lists every explicit merge edge as display-writing pairs in
// deterministic order (canonical normalized pair order).
func (u *AdvisoryAliasUnion) Edges() [][2]string {
	u.mu.Lock()
	defer u.mu.Unlock()

	pairs := make([][2]string, 0, len(u.edges))
	for pair := range u.edges {
		pairs = append(pairs, pair)
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i][0] != pairs[j][0] {
			return pairs[i][0] < pairs[j][0]
		}
		return pairs[i][1] < pairs[j][1]
	})

	edges := make([][2]string, 0, len(pairs))
	for _, pair := range pairs {
		edges = append(edges, [2]string{
			u.nodes[pair[0]].display,
			u.nodes[pair[1]].display,
		})
	}
	return edges
}

// Snapshot serializes the nodes, the explicit edges and the representative
// mapping together with the advisory relationships and conflict counter, so
// that Restore reproduces every query result.
func (u *AdvisoryAliasUnion) Snapshot() ([]byte, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	snap := snapshotData{
		Version:         1,
		Advisories:      make([]string, 0, len(u.advisories)),
		AdvisoryAliases: map[string][]string{},
		Nodes:           make([]snapshotNode, 0, len(u.nodes)),
		Edges:           make([][2]string, 0, len(u.edges)),
		Representatives: map[string]string{},
		Conflicts:       u.conflicts,
	}

	for advisoryID := range u.advisories {
		snap.Advisories = append(snap.Advisories, advisoryID)
	}
	sort.Strings(snap.Advisories)

	for _, advisoryID := range snap.Advisories {
		keys := make([]string, 0, len(u.advAliases[advisoryID]))
		for key := range u.advAliases[advisoryID] {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		snap.AdvisoryAliases[advisoryID] = keys
	}

	nodeKeys := make([]string, 0, len(u.nodes))
	for key := range u.nodes {
		nodeKeys = append(nodeKeys, key)
	}
	sort.Strings(nodeKeys)
	for _, key := range nodeKeys {
		node := u.nodes[key]
		snap.Nodes = append(snap.Nodes, snapshotNode{
			Key:     key,
			Display: node.display,
			Sources: append([]string(nil), node.sources...),
		})
		snap.Representatives[key] = u.findRootLocked(key)
	}

	for pair := range u.edges {
		snap.Edges = append(snap.Edges, pair)
	}
	sort.Slice(snap.Edges, func(i, j int) bool {
		if snap.Edges[i][0] != snap.Edges[j][0] {
			return snap.Edges[i][0] < snap.Edges[j][0]
		}
		return snap.Edges[i][1] < snap.Edges[j][1]
	})

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("snapshot encode failed: %w", err)
	}
	return data, nil
}

// Restore replaces the union state with a validated snapshot. Any malformed or
// internally inconsistent payload returns ErrInvalidSnapshot and leaves the
// current state untouched.
func (u *AdvisoryAliasUnion) Restore(data []byte) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return invalidSnapshotf("payload is not a JSON object")
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		return fmt.Errorf("%w: decode failed: %v", ErrInvalidSnapshot, err)
	}
	for _, required := range []string{"nodes", "edges", "representatives"} {
		if _, present := envelope[required]; !present {
			return invalidSnapshotf("snapshot envelope is missing %q", required)
		}
	}

	var snap snapshotData
	if err := json.Unmarshal(trimmed, &snap); err != nil {
		return fmt.Errorf("%w: decode failed: %v", ErrInvalidSnapshot, err)
	}

	candidate, err := snapshotToUnion(&snap)
	if err != nil {
		return err
	}
	if err := candidate.validateLocked(); err != nil {
		return err
	}

	// The candidate is fully validated; swap the state atomically.
	u.advisories = candidate.advisories
	u.advAliases = candidate.advAliases
	u.nodes = candidate.nodes
	u.dsu = candidate.dsu
	u.edges = candidate.edges
	u.conflicts = candidate.conflicts
	return nil
}

// snapshotToUnion decodes a snapshot into a fresh union, enforcing the
// structural rules required of an accepted snapshot.
func snapshotToUnion(snap *snapshotData) (*AdvisoryAliasUnion, error) {
	if len(snap.Nodes) == 0 &&
		(len(snap.Advisories) != 0 || len(snap.Edges) != 0 || len(snap.Representatives) != 0) {
		return nil, invalidSnapshotf("snapshot has no nodes but carries graph data")
	}

	restored := NewAdvisoryAliasUnion()

	for _, advisoryID := range snap.Advisories {
		if advisoryID == "" {
			return nil, invalidSnapshotf("snapshot contains an empty advisory identifier")
		}
		if _, duplicate := restored.advisories[advisoryID]; duplicate {
			return nil, invalidSnapshotf("snapshot contains duplicate advisory %q", advisoryID)
		}
		restored.advisories[advisoryID] = struct{}{}
		restored.advAliases[advisoryID] = map[string]struct{}{}
	}

	for _, node := range snap.Nodes {
		if node.Key == "" {
			return nil, invalidSnapshotf("snapshot contains a node with an empty key")
		}
		if _, duplicate := restored.nodes[node.Key]; duplicate {
			return nil, invalidSnapshotf("snapshot contains duplicate node %q", node.Key)
		}
		if node.Display == "" {
			return nil, invalidSnapshotf("node %q has an empty display writing", node.Key)
		}
		if len(node.Sources) == 0 {
			return nil, invalidSnapshotf("node %q has no declaring advisory", node.Key)
		}
		sources := make([]string, 0, len(node.Sources))
		seenSources := map[string]struct{}{}
		for _, source := range node.Sources {
			if source == "" {
				return nil, invalidSnapshotf("node %q has an empty source", node.Key)
			}
			if _, known := restored.advisories[source]; !known {
				return nil, invalidSnapshotf("node %q references unknown advisory %q", node.Key, source)
			}
			if _, duplicate := seenSources[source]; duplicate {
				return nil, invalidSnapshotf("node %q repeats source %q", node.Key, source)
			}
			seenSources[source] = struct{}{}
			sources = append(sources, source)
		}
		restored.nodes[node.Key] = &aliasNode{key: node.Key, display: node.Display, sources: sources}
		restored.dsu[node.Key] = node.Key
	}

	for advisoryID, keys := range snap.AdvisoryAliases {
		index, known := restored.advAliases[advisoryID]
		if !known {
			return nil, invalidSnapshotf("advisory_aliases references unknown advisory %q", advisoryID)
		}
		for _, key := range keys {
			if _, exists := restored.nodes[key]; !exists {
				return nil, invalidSnapshotf("advisory %q references missing node %q", advisoryID, key)
			}
			index[key] = struct{}{}
		}
	}

	for _, edge := range snap.Edges {
		lo, hi := edge[0], edge[1]
		if lo == "" || hi == "" {
			return nil, invalidSnapshotf("snapshot edge has an empty endpoint")
		}
		if _, exists := restored.nodes[lo]; !exists {
			return nil, invalidSnapshotf("snapshot edge endpoint %q does not exist", lo)
		}
		if _, exists := restored.nodes[hi]; !exists {
			return nil, invalidSnapshotf("snapshot edge endpoint %q does not exist", hi)
		}
		if lo == hi {
			return nil, invalidSnapshotf("snapshot edge %v is a self edge", edge)
		}
		if lo > hi {
			lo, hi = hi, lo
		}
		pair := [2]string{lo, hi}
		if _, duplicate := restored.edges[pair]; duplicate {
			return nil, invalidSnapshotf("snapshot contains duplicate edge %v", pair)
		}
		restored.edges[pair] = struct{}{}
	}

	// A forest over N nodes has at most N-1 edges (and an empty graph has
	// no edges); an edge count inconsistent with the node count is rejected.
	if len(restored.nodes) == 0 {
		if len(restored.edges) != 0 {
			return nil, invalidSnapshotf("edge count %d is inconsistent with an empty node set", len(restored.edges))
		}
	} else if len(restored.edges) > len(restored.nodes)-1 {
		return nil, invalidSnapshotf("edge count %d is inconsistent with node count %d", len(restored.edges), len(restored.nodes))
	}

	if len(snap.Representatives) != len(restored.nodes) {
		return nil, invalidSnapshotf("representative mapping has %d entries for %d nodes", len(snap.Representatives), len(restored.nodes))
	}
	for key, representative := range snap.Representatives {
		if _, exists := restored.nodes[key]; !exists {
			return nil, invalidSnapshotf("representative mapping key %q is not a node", key)
		}
		if _, exists := restored.nodes[representative]; !exists {
			return nil, invalidSnapshotf("representative of %q points to missing node %q", key, representative)
		}
	}

	// Rebuild the union-find from the representative mapping, resolving any
	// chains and rejecting cycles.
	for key := range restored.nodes {
		current := key
		visited := map[string]struct{}{}
		for {
			representative, mapped := snap.Representatives[current]
			if !mapped {
				return nil, invalidSnapshotf("node %q has no representative mapping", current)
			}
			if _, exists := restored.nodes[representative]; !exists {
				return nil, invalidSnapshotf("representative chain from %q reaches missing node %q", key, representative)
			}
			if _, seen := visited[current]; seen {
				return nil, invalidSnapshotf("representative mapping contains a cycle at %q", current)
			}
			visited[current] = struct{}{}
			if representative == current {
				break
			}
			current = representative
		}
		restored.dsu[key] = current
	}

	if snap.Conflicts < 0 {
		return nil, invalidSnapshotf("conflict count is negative: %d", snap.Conflicts)
	}
	restored.conflicts = snap.Conflicts

	return restored, nil
}

// Stats summarizes advisories, aliases, merged groups, explicit edges and
// recorded conflicts. Groups are derived from the current representative
// mapping, so repeated merges never inflate the group count.
func (u *AdvisoryAliasUnion) Stats() AliasStats {
	u.mu.Lock()
	defer u.mu.Unlock()

	memberCounts := map[string]int{}
	for key := range u.nodes {
		root := u.findRootLocked(key)
		memberCounts[root]++
	}
	groups := 0
	for _, count := range memberCounts {
		if count > 1 {
			groups++
		}
	}

	return AliasStats{
		Advisories: len(u.advisories),
		Aliases:    len(u.nodes),
		Groups:     groups,
		Edges:      len(u.edges),
		Conflicts:  u.conflicts,
	}
}
