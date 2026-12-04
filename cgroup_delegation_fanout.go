package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	// ErrNodeNotFound reports a path that has no node in the delegation tree.
	ErrNodeNotFound = errors.New("delegated node not found")
	// ErrDescendantsExceeded reports a reservation that would push one ancestor
	// past its descendant budget.
	ErrDescendantsExceeded = errors.New("descendant tally would exceed the limit")
	// ErrDuplicateNode reports a create for a path that already exists.
	ErrDuplicateNode = errors.New("delegated node already exists")
	// ErrOrphanNotAllowed reports an adoption that would break the tree shape.
	ErrOrphanNotAllowed = errors.New("orphan adoption not allowed")
	// ErrNotDelegated reports a delegation-only operation on a node whose
	// delegation is not effective.
	ErrNotDelegated = errors.New("node is not delegated")
	// ErrReadOnly reports a write below a revoked delegation boundary.
	ErrReadOnly = errors.New("delegated subtree is read only")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid delegation snapshot")
	// ErrInvalidPath reports a blank path, a blank segment or a segment that
	// carries a path separator or a dot segment.
	ErrInvalidPath = errors.New("invalid delegation path")
)

// maxDescendantsKey is the per-node limit key that caps descendant counts.
const maxDescendantsKey = "max_descendants"

// NodeView is the read view of one node in the delegated subtree. Descendants
// excludes the node itself.
type NodeView struct {
	Path        string
	Name        string
	Parent      string
	Descendants int
	Delegated   bool
	Owner       string
	ReadOnly    bool
	LimitKey    string
	LimitValue  string
}

// TallyStats summarizes the nodes and descendant counts held by one tally.
type TallyStats struct {
	Nodes          int
	Descendants    int
	Delegated      int
	ReadOnly       int
	MaxDescendants int
}

// fanoutNode is one live node of the delegation tree. All fields are guarded
// by DelegationFanoutTally.mu. The children map is keyed by the segment name;
// nodes is keyed by the canonical absolute path.
type fanoutNode struct {
	path        string
	name        string
	parent      *fanoutNode
	children    map[string]*fanoutNode
	descendants int

	delegated  bool
	owner      string
	readOnly   bool
	limitKey   string
	limitValue string
	limit      int
	limitSet   bool
}

// snapshotNode is the serialized form of one tree node. The descendants value
// is the recorded tally that Restore must reproduce from the parent edges.
type snapshotNode struct {
	Path        string `json:"path"`
	Parent      string `json:"parent"`
	Descendants int    `json:"descendants"`
	Delegated   bool   `json:"delegated"`
	Owner       string `json:"owner"`
	ReadOnly    bool   `json:"read_only"`
	LimitKey    string `json:"limit_key"`
	LimitValue  string `json:"limit_value"`
}

type snapshotFile struct {
	Format         string         `json:"format"`
	MaxDescendants int            `json:"max_descendants"`
	Nodes          []snapshotNode `json:"nodes"`
}

// DelegationFanoutTally keeps a delegated subtree with a per-ancestor
// descendant tally, reservations before creation and reclamation on removal.
//
// Every structural transition (create, remove with takeover, adopt) is
// applied under one mutex together with its parent edges; the descendant
// tallies are always reconciled from those edges, so the recorded counts can
// be recomputed at any instant. Operations on the same tally are serialized;
// this makes interleaved create/remove/adopt sequences match a serial run.
type DelegationFanoutTally struct {
	mu             sync.Mutex
	maxDescendants int
	root           *fanoutNode
	nodes          map[string]*fanoutNode
	reserved       map[string]int
}

// NewDelegationFanoutTally creates a tally whose default per-node descendant
// budget is maxDescendants. The root node always exists.
func NewDelegationFanoutTally(maxDescendants int) *DelegationFanoutTally {
	root := &fanoutNode{
		path:     "/",
		name:     "/",
		children: make(map[string]*fanoutNode),
	}
	return &DelegationFanoutTally{
		maxDescendants: maxDescendants,
		root:           root,
		nodes:          map[string]*fanoutNode{"/": root},
		reserved:       make(map[string]int),
	}
}

// validateCanonicalPath validates an absolute canonical path and returns its
// segments. The root path "/" yields an empty segment slice. Blank segments
// (repeated or trailing slashes), separator-bearing input and "." / ".."
// segments are rejected.
func validateCanonicalPath(path string) ([]string, error) {
	if path == "" || path[0] != '/' {
		return nil, ErrInvalidPath
	}
	if path == "/" {
		return nil, nil
	}
	segments := strings.Split(path, "/")[1:]
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return nil, ErrInvalidPath
		}
	}
	return segments, nil
}

// validSegment reports whether name is a single safe path segment.
func validSegment(name string) bool {
	if name == "" || strings.Contains(name, "/") {
		return false
	}
	return name != "." && name != ".."
}

// joinPath appends a single segment to a canonical parent path.
func joinPath(parent, name string) string {
	if parent == "/" {
		return "/" + name
	}
	return parent + "/" + name
}

// lexicalParent returns the canonical parent path of path purely from its
// spelling. The root maps to itself.
func lexicalParent(path string) string {
	if path == "/" {
		return "/"
	}
	index := strings.LastIndex(path, "/")
	if index <= 0 {
		return "/"
	}
	return path[:index]
}

// nameOfPath returns the final segment of a canonical path.
func nameOfPath(path string) string {
	if path == "/" {
		return "/"
	}
	return path[strings.LastIndex(path, "/")+1:]
}

// effectiveLimitLocked returns the descendant budget that applies to node:
// an explicit max_descendants limit wins, otherwise the constructor default.
func (d *DelegationFanoutTally) effectiveLimitLocked(node *fanoutNode) int {
	if node.limitSet {
		return node.limit
	}
	return d.maxDescendants
}

// ancestorChainLocked returns node followed by its ancestors up to the root.
// Each node on the chain gains one descendant when a child is created under
// the first element.
func ancestorChainLocked(node *fanoutNode) []*fanoutNode {
	chain := make([]*fanoutNode, 0, 8)
	for current := node; current != nil; current = current.parent {
		chain = append(chain, current)
	}
	return chain
}

// readOnlyChainLocked reports whether node or any of its ancestors carries a
// revoked (frozen) delegation boundary.
func readOnlyChainLocked(node *fanoutNode) bool {
	for current := node; current != nil; current = current.parent {
		if current.readOnly {
			return true
		}
	}
	return false
}

// freezeSubtreeLocked marks the boundary node and every descendant read only.
func freezeSubtreeLocked(root *fanoutNode) {
	queue := []*fanoutNode{root}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		current.readOnly = true
		for _, child := range current.children {
			queue = append(queue, child)
		}
	}
}

// repathSubtreeLocked rewrites the canonical path key of root and every
// descendant after root has been re-parented. Parent pointers inside the moved
// subtree stay intact; a BFS visits parents before children so each new path is
// derived from the already updated parent path. The nodes index is rekeyed.
func (d *DelegationFanoutTally) repathSubtreeLocked(root *fanoutNode) {
	queue := []*fanoutNode{root}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]

		parentPath := ""
		if current.parent != nil {
			parentPath = current.parent.path
		}
		newPath := "/" + current.name
		if parentPath != "" && parentPath != "/" {
			newPath = parentPath + "/" + current.name
		}

		delete(d.nodes, current.path)
		current.path = newPath
		d.nodes[newPath] = current

		for _, child := range current.children {
			queue = append(queue, child)
		}
	}
}

// recomputeCountsLocked derives every node's strict descendant count from the
// parent edges in a post-order pass. It is the authoritative reconciliation
// used after each structural transition and by Restore.
func (d *DelegationFanoutTally) recomputeCountsLocked() {
	var subtreeSize func(node *fanoutNode) int
	subtreeSize = func(node *fanoutNode) int {
		size := 1
		for _, child := range node.children {
			size += subtreeSize(child)
		}
		node.descendants = size - 1
		return size
	}
	subtreeSize(d.root)
}

// CreatePath reserves the descendant budget for one new node under parent and
// only then writes the parent edge, returning the canonical child path.
func (d *DelegationFanoutTally) CreatePath(parent, name string) (string, error) {
	if _, err := validateCanonicalPath(parent); err != nil {
		return "", err
	}
	if !validSegment(name) {
		return "", ErrInvalidPath
	}
	targetPath := joinPath(parent, name)

	d.mu.Lock()
	defer d.mu.Unlock()

	parentNode := d.nodes[parent]
	if parentNode == nil {
		return "", ErrNodeNotFound
	}
	if readOnlyChainLocked(parentNode) {
		return "", ErrReadOnly
	}
	if _, exists := d.nodes[targetPath]; exists {
		return "", ErrDuplicateNode
	}

	chain := ancestorChainLocked(parentNode)

	// Reservation phase: occupy one slot on every ancestor budget before any
	// node or edge is written. A failure here leaves the tree untouched.
	for _, ancestor := range chain {
		limit := d.effectiveLimitLocked(ancestor)
		if ancestor.descendants+d.reserved[ancestor.path]+1 > limit {
			return "", ErrDescendantsExceeded
		}
	}
	for _, ancestor := range chain {
		d.reserved[ancestor.path]++
	}

	// Confirmation phase: write the parent edge and the node, then fold the
	// reservation into the confirmed tallies by recomputing from the edges.
	node := &fanoutNode{
		path:     targetPath,
		name:     name,
		parent:   parentNode,
		children: make(map[string]*fanoutNode),
	}
	parentNode.children[name] = node
	d.nodes[targetPath] = node

	d.recomputeCountsLocked()
	for _, ancestor := range chain {
		d.reserved[ancestor.path]--
	}
	return targetPath, nil
}

// RemovePath removes exactly the named node and reports 1. Its direct children
// (together with their subtrees) are handed to the nearest surviving ancestor,
// namely the removed node's parent, in one bulk takeover. The returned count is
// the number of nodes actually deleted; the tallies are reconciled from the
// resulting edges. A failed removal changes no count.
func (d *DelegationFanoutTally) RemovePath(path string) (int, error) {
	if _, err := validateCanonicalPath(path); err != nil {
		return 0, err
	}
	if path == "/" {
		return 0, ErrInvalidPath
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	target := d.nodes[path]
	if target == nil {
		return 0, ErrNodeNotFound
	}
	if readOnlyChainLocked(target) {
		return 0, ErrReadOnly
	}
	adoptiveParent := target.parent
	if adoptiveParent == nil {
		return 0, ErrInvalidPath
	}

	// Pre-flight the takeover so a sibling-name collision is reported before
	// any link is touched. A child carrying the same name as the removed node
	// reuses the slot that is about to be freed and is allowed.
	for _, child := range target.children {
		if existing, ok := adoptiveParent.children[child.name]; ok && existing != target {
			return 0, ErrDuplicateNode
		}
	}

	// Reclaim the deleted node from its parent edge and the path index.
	delete(adoptiveParent.children, target.name)
	delete(d.nodes, target.path)

	// Bulk takeover of every direct child subtree into the nearest surviving
	// ancestor. Sorting keeps the transition deterministic; each moved subtree
	// is rekeyed once and the whole takeover is reconciled by a single pass.
	adopted := make([]*fanoutNode, 0, len(target.children))
	for _, child := range target.children {
		adopted = append(adopted, child)
	}
	sort.Slice(adopted, func(i, j int) bool { return adopted[i].name < adopted[j].name })
	for _, child := range adopted {
		child.parent = adoptiveParent
		adoptiveParent.children[child.name] = child
		d.repathSubtreeLocked(child)
	}

	target.children = nil
	target.parent = nil

	d.recomputeCountsLocked()
	return 1, nil
}

// AdoptOrphan moves path (with its whole subtree) under newParent and rebooks
// both ancestor chains through the edge reconciliation. Moving a node that is
// already a direct child of newParent is an idempotent no-op: counts and
// position are unchanged and the takeover is never accumulated twice.
func (d *DelegationFanoutTally) AdoptOrphan(path, newParent string) error {
	if _, err := validateCanonicalPath(path); err != nil {
		return err
	}
	if _, err := validateCanonicalPath(newParent); err != nil {
		return err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	source := d.nodes[path]
	if source == nil {
		return ErrNodeNotFound
	}
	targetParent := d.nodes[newParent]
	if targetParent == nil {
		return ErrNodeNotFound
	}
	if path == "/" {
		return ErrOrphanNotAllowed
	}
	if readOnlyChainLocked(source) || readOnlyChainLocked(targetParent) {
		return ErrReadOnly
	}
	if source.parent == targetParent {
		return nil
	}

	// The new parent must not be the moved node itself or one of its
	// descendants, otherwise the move would form a cycle.
	for current := targetParent; current != nil; current = current.parent {
		if current == source {
			return ErrOrphanNotAllowed
		}
	}
	if _, collision := targetParent.children[source.name]; collision {
		return ErrOrphanNotAllowed
	}

	oldParent := source.parent
	delete(oldParent.children, source.name)
	source.parent = targetParent
	targetParent.children[source.name] = source
	d.repathSubtreeLocked(source)
	d.recomputeCountsLocked()
	return nil
}

// Delegate hands an existing writable node to an owner, making its delegation
// effective.
func (d *DelegationFanoutTally) Delegate(path, owner string) error {
	if _, err := validateCanonicalPath(path); err != nil {
		return err
	}
	if owner == "" {
		return ErrInvalidPath
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	node := d.nodes[path]
	if node == nil {
		return ErrNodeNotFound
	}
	if readOnlyChainLocked(node) {
		return ErrReadOnly
	}
	node.delegated = true
	node.owner = owner
	return nil
}

// Revoke withdraws the effective delegation of path and freezes the whole
// subtree as read only. A node without an effective delegation reports
// ErrNotDelegated.
func (d *DelegationFanoutTally) Revoke(path string) error {
	if _, err := validateCanonicalPath(path); err != nil {
		return err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	node := d.nodes[path]
	if node == nil {
		return ErrNodeNotFound
	}
	if !node.delegated {
		return ErrNotDelegated
	}

	freezeSubtreeLocked(node)
	node.delegated = false
	node.owner = ""
	return nil
}

// SetLimit stores one limit key and value on a node for later reservations.
// The max_descendants value must be an integer; changing a limit never rewrites
// already confirmed counts or removes existing nodes.
func (d *DelegationFanoutTally) SetLimit(path, key, value string) error {
	if _, err := validateCanonicalPath(path); err != nil {
		return err
	}
	if key == "" {
		return ErrInvalidPath
	}
	if value == "" {
		return ErrInvalidPath
	}
	var parsedLimit int
	if key == maxDescendantsKey {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			return ErrInvalidPath
		}
		parsedLimit = parsed
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	node := d.nodes[path]
	if node == nil {
		return ErrNodeNotFound
	}
	if readOnlyChainLocked(node) {
		return ErrReadOnly
	}

	node.limitKey = key
	node.limitValue = value
	if key == maxDescendantsKey {
		node.limit = parsedLimit
		node.limitSet = true
	}
	return nil
}

// GetNode returns the read view of one node.
func (d *DelegationFanoutTally) GetNode(path string) (NodeView, error) {
	if _, err := validateCanonicalPath(path); err != nil {
		return NodeView{}, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	node := d.nodes[path]
	if node == nil {
		return NodeView{}, ErrNodeNotFound
	}
	parent := ""
	if node.parent != nil {
		parent = node.parent.path
	}
	return NodeView{
		Path:        node.path,
		Name:        node.name,
		Parent:      parent,
		Descendants: node.descendants,
		Delegated:   node.delegated,
		Owner:       node.owner,
		ReadOnly:    readOnlyChainLocked(node),
		LimitKey:    node.limitKey,
		LimitValue:  node.limitValue,
	}, nil
}

// Descendants reports the number of nodes strictly below path. The boolean is
// false when the path does not exist.
func (d *DelegationFanoutTally) Descendants(path string) (int, bool) {
	if _, err := validateCanonicalPath(path); err != nil {
		return 0, false
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	node := d.nodes[path]
	if node == nil {
		return 0, false
	}
	return node.descendants, true
}

// Children returns the direct child names of one node in ascending order.
func (d *DelegationFanoutTally) Children(path string) []string {
	if _, err := validateCanonicalPath(path); err != nil {
		return make([]string, 0)
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	node := d.nodes[path]
	if node == nil {
		return make([]string, 0)
	}
	names := make([]string, 0, len(node.children))
	for name := range node.children {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Snapshot serializes the parent edges, the descendant tallies, the delegation
// state and the per-node limits in deterministic path order.
func (d *DelegationFanoutTally) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	nodes := make([]snapshotNode, 0, len(d.nodes))
	for _, node := range d.nodes {
		parent := ""
		if node.parent != nil {
			parent = node.parent.path
		}
		nodes = append(nodes, snapshotNode{
			Path:        node.path,
			Parent:      parent,
			Descendants: node.descendants,
			Delegated:   node.delegated,
			Owner:       node.owner,
			ReadOnly:    readOnlyChainLocked(node),
			LimitKey:    node.limitKey,
			LimitValue:  node.limitValue,
		})
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Path < nodes[j].Path })

	payload := snapshotFile{
		Format:         "gsb/batch57-go-safety-sys-02/fanout",
		MaxDescendants: d.maxDescendants,
		Nodes:          nodes,
	}
	return json.Marshal(payload)
}

// Restore replaces the tree with a validated snapshot. Every parent edge is
// checked and every descendant tally is recomputed from the edges; a saved
// tally that disagrees makes the whole snapshot invalid and leaves the live
// tally unchanged.
func (d *DelegationFanoutTally) Restore(data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	var payload snapshotFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if len(payload.Nodes) == 0 {
		return ErrInvalidSnapshot
	}

	byPath := make(map[string]snapshotNode, len(payload.Nodes))
	for _, state := range payload.Nodes {
		if state.Path == "" {
			return ErrInvalidSnapshot
		}
		if _, err := validateCanonicalPath(state.Path); err != nil {
			return ErrInvalidSnapshot
		}
		if _, duplicate := byPath[state.Path]; duplicate {
			return ErrInvalidSnapshot
		}
		if state.Delegated && state.Owner == "" {
			return ErrInvalidSnapshot
		}
		if state.LimitKey == maxDescendantsKey {
			if _, err := strconv.Atoi(state.LimitValue); err != nil {
				return ErrInvalidSnapshot
			}
		}
		byPath[state.Path] = state
	}

	rootState, hasRoot := byPath["/"]
	if !hasRoot {
		return ErrInvalidSnapshot
	}
	if rootState.Parent != "" && rootState.Parent != "/" {
		return ErrInvalidSnapshot
	}

	// Validate the edge set: every non-root node points at an existing node
	// and the stored parent is the lexical parent of its path.
	childrenOf := make(map[string][]string)
	for path, state := range byPath {
		if path == "/" {
			continue
		}
		if state.Parent == "" {
			return ErrInvalidSnapshot
		}
		if _, err := validateCanonicalPath(state.Parent); err != nil {
			return ErrInvalidSnapshot
		}
		if _, exists := byPath[state.Parent]; !exists {
			return ErrInvalidSnapshot
		}
		if lexicalParent(path) != state.Parent {
			return ErrInvalidSnapshot
		}
		childrenOf[state.Parent] = append(childrenOf[state.Parent], path)
	}

	// Recompute every subtree size from the edges and compare against the
	// recorded descendant tally.
	subtreeSize := make(map[string]int, len(byPath))
	var computeSize func(path string) int
	computeSize = func(path string) int {
		size := 1
		for _, child := range childrenOf[path] {
			size += computeSize(child)
		}
		subtreeSize[path] = size
		return size
	}
	if computeSize("/") != len(byPath) {
		return ErrInvalidSnapshot
	}
	for path, state := range byPath {
		if recomputed := subtreeSize[path] - 1; recomputed != state.Descendants {
			return ErrInvalidSnapshot
		}
	}

	// All checks passed: build the replacement tree in local structures and
	// only then swap it into the live tally.
	newRoot := &fanoutNode{
		path:        "/",
		name:        "/",
		children:    make(map[string]*fanoutNode),
		descendants: subtreeSize["/"] - 1,
		delegated:   rootState.Delegated,
		owner:       rootState.Owner,
		readOnly:    rootState.ReadOnly,
		limitKey:    rootState.LimitKey,
		limitValue:  rootState.LimitValue,
	}
	if rootState.LimitKey == maxDescendantsKey {
		limit, _ := strconv.Atoi(rootState.LimitValue)
		newRoot.limit = limit
		newRoot.limitSet = true
	}

	newNodes := make(map[string]*fanoutNode, len(byPath))
	newNodes["/"] = newRoot
	for path, state := range byPath {
		if path == "/" {
			continue
		}
		node := &fanoutNode{
			path:        path,
			name:        nameOfPath(path),
			children:    make(map[string]*fanoutNode),
			descendants: subtreeSize[path] - 1,
			delegated:   state.Delegated,
			owner:       state.Owner,
			readOnly:    state.ReadOnly,
			limitKey:    state.LimitKey,
			limitValue:  state.LimitValue,
		}
		if state.LimitKey == maxDescendantsKey {
			limit, _ := strconv.Atoi(state.LimitValue)
			node.limit = limit
			node.limitSet = true
		}
		newNodes[path] = node
	}
	for path, state := range byPath {
		node := newNodes[path]
		if path == "/" {
			continue
		}
		parent := newNodes[state.Parent]
		node.parent = parent
		parent.children[node.name] = node
	}

	d.root = newRoot
	d.nodes = newNodes
	d.reserved = make(map[string]int)
	return nil
}

// Stats summarizes the live nodes and descendant tallies.
func (d *DelegationFanoutTally) Stats() TallyStats {
	d.mu.Lock()
	defer d.mu.Unlock()

	stats := TallyStats{
		Nodes:          len(d.nodes),
		MaxDescendants: d.maxDescendants,
	}
	if d.root != nil {
		stats.Descendants = d.root.descendants
	}
	for _, node := range d.nodes {
		if node.delegated {
			stats.Delegated++
		}
		if node.readOnly {
			stats.ReadOnly++
		}
	}
	return stats
}
