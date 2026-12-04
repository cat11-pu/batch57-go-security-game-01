package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	ErrNodeNotFound    = errors.New("node not found")
	ErrDepthExceeded   = errors.New("depth exceeded")
	ErrDuplicateNode   = errors.New("duplicate node")
	ErrNotDelegated    = errors.New("not delegated")
	ErrOwnerMismatch   = errors.New("owner mismatch")
	ErrReadOnly        = errors.New("read only")
	ErrInvalidSnapshot = errors.New("invalid snapshot")
	ErrInvalidPath     = errors.New("invalid path")
)

// NodeView is the read view of one node in the delegated subtree.
type NodeView struct {
	Path       string
	Name       string
	Parent     string
	Depth      int
	Delegated  bool
	Owner      string
	ReadOnly   bool
	LimitKey   string
	LimitValue string
}

// BudgetStats summarizes the live nodes held by one budget.
type BudgetStats struct {
	MaxDepth  int
	Nodes     int
	ReadOnly  int
	Delegated int
}

// NodeState is the serialized state of one node inside a snapshot.
type NodeState struct {
	Path       string
	Parent     string
	Depth      int
	Delegated  bool
	Owner      string
	ReadOnly   bool
	LimitKey   string
	LimitValue string
}

// Snapshot is a point-in-time copy of the delegation tree.
type Snapshot struct {
	MaxDepth int
	Nodes    []NodeState
}

// DelegatedNode is one live node of the delegated subgroup tree.
// All fields are guarded by DelegationDepthBudget.mu.
type DelegatedNode struct {
	path       string
	name       string
	parent     *DelegatedNode
	children   map[string]*DelegatedNode
	depth      int
	delegated  bool
	owner      string
	readOnly   bool
	limitKey   string
	limitValue string
}

// DepthBudget owns the construction-time depth cap and answers whether a
// node sitting at a given ancestor-chain depth is admissible.
type DepthBudget struct {
	maxDepth int
}

// NewDepthBudget builds a depth budget with the given inclusive maximum depth.
func NewDepthBudget(maxDepth int) *DepthBudget {
	if maxDepth < 0 {
		maxDepth = 0
	}
	return &DepthBudget{maxDepth: maxDepth}
}

// Limit returns the configured maximum node depth (root is depth 0).
func (b *DepthBudget) Limit() int { return b.maxDepth }

// Allows reports whether a chain depth stays within the cap.
func (b *DepthBudget) Allows(depth int) bool {
	return depth >= 0 && depth <= b.maxDepth
}

// DelegationDepthBudget tracks delegated subgroups and their depth budget.
type DelegationDepthBudget struct {
	mu         sync.Mutex
	budget     *DepthBudget
	root       *DelegatedNode
	nodes      map[string]*DelegatedNode
	tombstones map[string]struct{}
}

// NewDelegationDepthBudget creates a budget with the given depth limit.
func NewDelegationDepthBudget(maxDepth int) *DelegationDepthBudget {
	root := &DelegatedNode{
		path:     "/",
		name:     "/",
		depth:    0,
		children: make(map[string]*DelegatedNode),
	}
	return &DelegationDepthBudget{
		budget:     NewDepthBudget(maxDepth),
		root:       root,
		nodes:      map[string]*DelegatedNode{"/": root},
		tombstones: make(map[string]struct{}),
	}
}

// splitPath validates an absolute canonical path and returns its segments.
// The root path "/" yields an empty segment slice. Empty segments, repeated
// slashes and "." / ".." traversal segments are rejected.
func splitPath(path string) ([]string, error) {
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

func joinPath(parent, name string) string {
	if parent == "/" {
		return "/" + name
	}
	return parent + "/" + name
}

func baseName(path string) string {
	if path == "/" {
		return "/"
	}
	return path[strings.LastIndex(path, "/")+1:]
}

func parentPathOf(node *DelegatedNode) string {
	if node.parent == nil {
		return ""
	}
	return node.parent.path
}

// chainDepthLocked counts edges from the root to node by following parent
// pointers, so depth always reflects the whole ancestor chain.
func chainDepthLocked(node *DelegatedNode) int {
	depth := 0
	for current := node; current.parent != nil; current = current.parent {
		depth++
	}
	return depth
}

// readOnlyChainLocked reports whether node or any ancestor is frozen.
func readOnlyChainLocked(node *DelegatedNode) bool {
	for current := node; current != nil; current = current.parent {
		if current.readOnly {
			return true
		}
	}
	return false
}

func (d *DelegationDepthBudget) viewLocked(node *DelegatedNode) NodeView {
	return NodeView{
		Path:       node.path,
		Name:       node.name,
		Parent:     parentPathOf(node),
		Depth:      node.depth,
		Delegated:  node.delegated,
		Owner:      node.owner,
		ReadOnly:   node.readOnly,
		LimitKey:   node.limitKey,
		LimitValue: node.limitValue,
	}
}

// repathSubtreeLocked rewrites path and depth for root and every descendant
// after root has been re-parented. Parent pointers inside the subtree are
// unchanged; BFS visits parents before children so updated paths are used.
func (d *DelegationDepthBudget) repathSubtreeLocked(root *DelegatedNode) {
	queue := []*DelegatedNode{root}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]

		newPath := joinPath(parentPathOf(current), current.name)
		newDepth := 0
		if current.parent != nil {
			newDepth = current.parent.depth + 1
		}

		delete(d.nodes, current.path)
		current.path = newPath
		current.depth = newDepth
		d.nodes[newPath] = current

		for _, child := range current.children {
			queue = append(queue, child)
		}
	}
}

// freezeSubtreeLocked marks root and every descendant read-only.
func freezeSubtreeLocked(root *DelegatedNode) {
	queue := []*DelegatedNode{root}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		current.readOnly = true
		for _, child := range current.children {
			queue = append(queue, child)
		}
	}
}

// CreatePath creates one child node under an existing parent path. All
// validation, depth precheck and linking happen in one critical section, so
// a rejected create leaves no node or reservation behind.
func (d *DelegationDepthBudget) CreatePath(parent, name string) (string, error) {
	if _, err := splitPath(parent); err != nil {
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
	if _, exists := parentNode.children[name]; exists {
		return "", ErrDuplicateNode
	}

	targetDepth := chainDepthLocked(parentNode) + 1
	if !d.budget.Allows(targetDepth) {
		return "", ErrDepthExceeded
	}

	node := &DelegatedNode{
		path:     targetPath,
		name:     name,
		parent:   parentNode,
		children: make(map[string]*DelegatedNode),
		depth:    targetDepth,
	}
	parentNode.children[name] = node
	d.nodes[targetPath] = node
	return targetPath, nil
}

// RemovePath removes one node and reports the depth chain length reclaimed.
// Removing an intermediate node adopts its direct children by the parent and
// recomputes depths across the moved subtree; delegation marks are retained.
// A path already removed through this budget is idempotent (0, nil), while a
// path that never existed returns ErrNodeNotFound.
func (d *DelegationDepthBudget) RemovePath(path string) (int, error) {
	if _, err := splitPath(path); err != nil {
		return 0, err
	}
	if path == "/" {
		return 0, ErrInvalidPath
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	node := d.nodes[path]
	if node == nil {
		if _, removedBefore := d.tombstones[path]; removedBefore {
			return 0, nil
		}
		return 0, ErrNodeNotFound
	}
	if readOnlyChainLocked(node) {
		return 0, ErrReadOnly
	}

	reclaimed := node.depth + 1
	adoptiveParent := node.parent

	// Reject an adoption that would collide with an unrelated sibling before
	// any link is touched, keeping the tree intact on failure.
	for childName := range node.children {
		if existing, ok := adoptiveParent.children[childName]; ok && existing != node {
			return 0, ErrDuplicateNode
		}
	}

	delete(adoptiveParent.children, node.name)
	delete(d.nodes, node.path)

	adopted := make([]*DelegatedNode, 0, len(node.children))
	for _, child := range node.children {
		adopted = append(adopted, child)
	}
	sort.Slice(adopted, func(i, j int) bool { return adopted[i].name < adopted[j].name })
	for _, child := range adopted {
		child.parent = adoptiveParent
		adoptiveParent.children[child.name] = child
		d.repathSubtreeLocked(child)
	}

	node.children = nil
	node.parent = nil
	d.tombstones[path] = struct{}{}
	return reclaimed, nil
}

// Delegate hands an existing, writable node to an owner. Re-delegating a
// delegated node fails with ErrNotDelegated for the same holder and
// ErrOwnerMismatch for a different caller.
func (d *DelegationDepthBudget) Delegate(path, owner string) error {
	if _, err := splitPath(path); err != nil {
		return err
	}
	if owner == "" {
		return ErrInvalidPath
	}
	if path == "/" {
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
	if node.delegated {
		if node.owner == owner {
			return ErrNotDelegated
		}
		return ErrOwnerMismatch
	}

	node.delegated = true
	node.owner = owner
	return nil
}

// Revoke withdraws the delegation on path and freezes the whole subtree as
// read-only. Nodes are retained; reads and depth queries keep working.
func (d *DelegationDepthBudget) Revoke(path string) error {
	if _, err := splitPath(path); err != nil {
		return err
	}
	if path == "/" {
		return ErrInvalidPath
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

// SetLimit stores one limit key/value pair on a node, replacing any prior
// limit.
func (d *DelegationDepthBudget) SetLimit(path, key, value string) error {
	if _, err := splitPath(path); err != nil {
		return err
	}
	if key == "" || value == "" {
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

	node.limitKey = key
	node.limitValue = value
	return nil
}

// GetNode returns the read view of one node.
func (d *DelegationDepthBudget) GetNode(path string) (NodeView, error) {
	if _, err := splitPath(path); err != nil {
		return NodeView{}, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	node := d.nodes[path]
	if node == nil {
		return NodeView{}, ErrNodeNotFound
	}
	return d.viewLocked(node), nil
}

// Depth returns the depth of one node from the root.
func (d *DelegationDepthBudget) Depth(path string) (int, bool) {
	if _, err := splitPath(path); err != nil {
		return 0, false
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	node := d.nodes[path]
	if node == nil {
		return 0, false
	}
	return node.depth, true
}

// Children returns the direct child names of one node in ascending order.
func (d *DelegationDepthBudget) Children(path string) []string {
	empty := make([]string, 0)
	if _, err := splitPath(path); err != nil {
		return empty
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

// Snapshot returns a deterministic copy of the delegation tree.
func (d *DelegationDepthBudget) Snapshot() (Snapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	nodes := make([]NodeState, 0, len(d.nodes))
	for _, node := range d.nodes {
		nodes = append(nodes, NodeState{
			Path:       node.path,
			Parent:     parentPathOf(node),
			Depth:      node.depth,
			Delegated:  node.delegated,
			Owner:      node.owner,
			ReadOnly:   node.readOnly,
			LimitKey:   node.limitKey,
			LimitValue: node.limitValue,
		})
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Path < nodes[j].Path })

	return Snapshot{MaxDepth: d.budget.Limit(), Nodes: nodes}, nil
}

// Restore replaces the delegation tree with a validated snapshot. Every
// structural, depth, delegation and cap invariant is checked before the live
// state is touched; an invalid snapshot returns ErrInvalidSnapshot and leaves
// the current tree unchanged.
func (d *DelegationDepthBudget) Restore(snapshot Snapshot) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if snapshot.MaxDepth != d.budget.Limit() || len(snapshot.Nodes) == 0 {
		return ErrInvalidSnapshot
	}

	byPath := make(map[string]NodeState, len(snapshot.Nodes))
	for _, state := range snapshot.Nodes {
		if state.Path == "" {
			return ErrInvalidSnapshot
		}
		if _, err := splitPath(state.Path); err != nil {
			return ErrInvalidSnapshot
		}
		if _, duplicate := byPath[state.Path]; duplicate {
			return ErrInvalidSnapshot
		}
		if state.Delegated && state.Owner == "" {
			return ErrInvalidSnapshot
		}
		if !state.Delegated && state.Owner != "" {
			return ErrInvalidSnapshot
		}
		byPath[state.Path] = state
	}

	rootState, hasRoot := byPath["/"]
	if !hasRoot || rootState.Parent != "" || rootState.Depth != 0 || rootState.Delegated {
		return ErrInvalidSnapshot
	}

	// Recompute depths from the parent-child edges and require the stored
	// counts to match exactly; cycles and missing parents are rejected.
	depthByPath := make(map[string]int, len(byPath))
	var resolveDepth func(path string, onStack map[string]bool) (int, bool)
	resolveDepth = func(path string, onStack map[string]bool) (int, bool) {
		if depth, cached := depthByPath[path]; cached {
			return depth, true
		}
		state, exists := byPath[path]
		if !exists {
			return 0, false
		}
		if path == "/" {
			depthByPath["/"] = 0
			return 0, true
		}
		if onStack[path] {
			return 0, false
		}
		if _, err := splitPath(state.Parent); err != nil {
			return 0, false
		}
		onStack[path] = true
		parentDepth, ok := resolveDepth(state.Parent, onStack)
		delete(onStack, path)
		if !ok {
			return 0, false
		}
		expectedDepth := parentDepth + 1
		if state.Depth != expectedDepth || !d.budget.Allows(expectedDepth) {
			return 0, false
		}
		depthByPath[path] = expectedDepth
		return expectedDepth, true
	}
	for path := range byPath {
		if _, ok := resolveDepth(path, make(map[string]bool)); !ok {
			return ErrInvalidSnapshot
		}
	}

	// Validation succeeded: build the replacement tree and swap it in.
	root := &DelegatedNode{
		path:     "/",
		name:     "/",
		depth:    0,
		children: make(map[string]*DelegatedNode),
	}
	built := make(map[string]*DelegatedNode, len(byPath))
	built["/"] = root
	for path, state := range byPath {
		if path == "/" {
			continue
		}
		built[path] = &DelegatedNode{
			path:       path,
			name:       baseName(path),
			depth:      state.Depth,
			children:   make(map[string]*DelegatedNode),
			delegated:  state.Delegated,
			owner:      state.Owner,
			readOnly:   state.ReadOnly,
			limitKey:   state.LimitKey,
			limitValue: state.LimitValue,
		}
	}
	for path, state := range byPath {
		node := built[path]
		if path == "/" {
			node.parent = nil
			continue
		}
		parent := built[state.Parent]
		node.parent = parent
		parent.children[node.name] = node
	}

	d.root = root
	d.nodes = built
	d.tombstones = make(map[string]struct{})
	return nil
}

// Stats summarizes the live nodes.
func (d *DelegationDepthBudget) Stats() BudgetStats {
	d.mu.Lock()
	defer d.mu.Unlock()

	stats := BudgetStats{MaxDepth: d.budget.Limit()}
	for _, node := range d.nodes {
		stats.Nodes++
		if node.readOnly {
			stats.ReadOnly++
		}
		if node.delegated {
			stats.Delegated++
		}
	}
	return stats
}
