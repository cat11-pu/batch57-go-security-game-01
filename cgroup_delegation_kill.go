package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrInvalidPath reports a blank path, a malformed path or a blank task
	// identifier.
	ErrInvalidPath = errors.New("invalid delegation path")
	// ErrNodeNotFound reports a path that has no node in the delegation tree.
	ErrNodeNotFound = errors.New("delegated node not found")
	// ErrTaskExists reports a task identifier that is already attached to the
	// same node.
	ErrTaskExists = errors.New("task already attached to the node")
	// ErrTerminating reports a write against a node that is terminating or
	// already terminated.
	ErrTerminating = errors.New("node is terminating")
	// ErrTaskNotFound reports a task identifier that is not attached to the
	// requested node.
	ErrTaskNotFound = errors.New("task is not attached to the node")
	// ErrNotRunning reports a kill or task write against the fixed scope root,
	// which exists but never runs delegated tasks.
	ErrNotRunning = errors.New("node is not running")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid termination snapshot")
)

// Node states. A delegated node starts running, moves to terminating when its
// subtree is killed and reaches terminated only when every task in the subtree
// has exited. The path "/" is the fixed scope root and carries NodeScope.
const (
	NodeScope       = "scope"
	NodeRunning     = "running"
	NodeTerminating = "terminating"
	NodeTerminated  = "terminated"
)

// rootPath is the fixed scope root that anchors every delegated tree.
const rootPath = "/"

// KillReport is the outcome of one Kill call. Remaining counts the nodes in the
// killed subtree that still hold active tasks in their own subtree (equivalently
// the nodes that are still terminating after convergence), and States maps
// every node in that subtree to its state after the call.
type KillReport struct {
	Path      string
	Remaining int
	States    map[string]string
}

// NodeStatus is the compact state of one node.
type NodeStatus struct {
	Path      string
	State     string
	Remaining int
}

// NodeView is the full read view of one node. OwnTasks counts the tasks
// attached directly to the node, SubtreeTasks counts the whole subtree
// including the node itself.
type NodeView struct {
	Path         string
	Parent       string
	OwnTasks     int
	SubtreeTasks int
	State        string
	Terminating  bool
}

// NodeSnapshot is one node inside a Snapshot. Subtree is the active task count
// of the whole subtree at export time.
type NodeSnapshot struct {
	Path    string
	Parent  string
	Tasks   []string
	State   string
	Subtree int
}

// Snapshot is a point in time copy of the delegation tree without the scope
// root, whose counters are recomputed on restore.
type Snapshot struct {
	Nodes []NodeSnapshot
}

// Stats summarizes the delegation tree held by one mark.
type Stats struct {
	Nodes       int
	Tasks       int
	Terminating int
	Terminated  int
}

// delegatedNode is one node of the delegation tree. The path "/" is the fixed
// scope root; it never carries tasks and never enters a termination state.
type delegatedNode struct {
	path     string
	parent   string
	children map[string]struct{}
	tasks    map[string]struct{}
	subtree  int
	state    string
}

// DelegationTerminationMark owns one delegation tree and the termination marks
// of its subtrees. All public operations serialize on mu so that a whole-tree
// termination mark, a count roll-up and a snapshot each observe one instant.
type DelegationTerminationMark struct {
	mu    sync.Mutex
	nodes map[string]*delegatedNode
}

// NewDelegationTerminationMark creates an empty delegation tree whose only
// node is the fixed scope root "/".
func NewDelegationTerminationMark() *DelegationTerminationMark {
	return &DelegationTerminationMark{
		nodes: map[string]*delegatedNode{
			rootPath: {
				path:     rootPath,
				parent:   "",
				children: make(map[string]struct{}),
				tasks:    make(map[string]struct{}),
				state:    NodeScope,
			},
		},
	}
}

// validatePath enforces the canonical absolute path grammar: a leading slash,
// no blank segments and no "." or ".." segments. The scope root "/" is valid.
func validatePath(path string) error {
	if path == "" || path[0] != '/' {
		return ErrInvalidPath
	}
	if path == rootPath {
		return nil
	}
	for _, segment := range strings.Split(path, "/")[1:] {
		if segment == "" || segment == "." || segment == ".." {
			return ErrInvalidPath
		}
	}
	return nil
}

// subtreeNodesLocked returns target followed by every node reachable through
// the parent/child edges. It must be called with mu held.
func (m *DelegationTerminationMark) subtreeNodesLocked(target string) []*delegatedNode {
	var nodes []*delegatedNode
	stack := []string{target}
	for len(stack) > 0 {
		path := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		node := m.nodes[path]
		if node == nil {
			continue
		}
		nodes = append(nodes, node)
		for child := range node.children {
			stack = append(stack, child)
		}
	}
	return nodes
}

// rollCountsLocked applies delta to the subtree counter of path and every
// ancestor up to and including the scope root. It must be called with mu held.
func (m *DelegationTerminationMark) rollCountsLocked(path string, delta int) {
	current := path
	for current != "" {
		node := m.nodes[current]
		if node == nil {
			return
		}
		node.subtree += delta
		if current == rootPath {
			return
		}
		current = node.parent
	}
}

// convergeLocked advances every termination-marked node whose complete subtree
// has no active tasks to terminated. The scan runs inside the caller's
// critical section, so the whole drained tree transitions together rather than
// stopping at terminating. It must be called with mu held.
func (m *DelegationTerminationMark) convergeLocked() {
	for _, node := range m.nodes {
		if node.state == NodeTerminating && node.subtree == 0 {
			node.state = NodeTerminated
		}
	}
}

// hasDescendantInState reports whether any descendant of root carries state.
func hasDescendantInState(nodes map[string]*delegatedNode, root *delegatedNode, state string) bool {
	stack := make([]string, 0, len(root.children))
	for child := range root.children {
		stack = append(stack, child)
	}
	for len(stack) > 0 {
		path := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		node := nodes[path]
		if node == nil {
			return true
		}
		if node.state == state {
			return true
		}
		for child := range node.children {
			stack = append(stack, child)
		}
	}
	return false
}

// AddNode registers one node under parent. A blank parent means the node hangs
// under the scope root. Registering an existing path is idempotent and never
// rewrites its parent edge or counters.
func (m *DelegationTerminationMark) AddNode(path, parent string) error {
	if err := validatePath(path); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.nodes[path]; exists {
		return nil
	}

	parentPath := rootPath
	if parent != "" {
		if _, ok := m.nodes[parent]; !ok {
			return ErrNodeNotFound
		}
		parentPath = parent
	}

	node := &delegatedNode{
		path:     path,
		parent:   parentPath,
		children: make(map[string]struct{}),
		tasks:    make(map[string]struct{}),
		state:    NodeRunning,
	}
	m.nodes[path] = node
	m.nodes[parentPath].children[path] = struct{}{}
	return nil
}

// AttachTask attaches one task identifier to a running node and rolls the
// active count up through every ancestor. Terminating or terminated nodes
// reject new tasks with ErrTerminating.
func (m *DelegationTerminationMark) AttachTask(path, task string) error {
	if err := validatePath(path); err != nil {
		return err
	}
	if task == "" {
		return ErrInvalidPath
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	node, ok := m.nodes[path]
	if !ok {
		return ErrNodeNotFound
	}
	if path == rootPath {
		return ErrNotRunning
	}
	if node.state != NodeRunning {
		return ErrTerminating
	}
	if _, exists := node.tasks[task]; exists {
		return ErrTaskExists
	}

	node.tasks[task] = struct{}{}
	m.rollCountsLocked(path, 1)
	return nil
}

// DetachTask removes one attached task and rolls the active count down through
// every ancestor. Repeated or unknown task exits are ErrTaskNotFound without
// touching counters. Terminating nodes still allow their already attached
// tasks to exit, and the final exit converges the whole marked subtree to
// terminated.
func (m *DelegationTerminationMark) DetachTask(path, task string) error {
	if err := validatePath(path); err != nil {
		return err
	}
	if task == "" {
		return ErrInvalidPath
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	node, ok := m.nodes[path]
	if !ok {
		return ErrNodeNotFound
	}
	if _, exists := node.tasks[task]; !exists {
		return ErrTaskNotFound
	}

	delete(node.tasks, task)
	m.rollCountsLocked(path, -1)
	m.convergeLocked()
	return nil
}

// Kill marks the target node and all of its descendants for termination in one
// atomic sweep, then converges every already-empty node to terminated. It is
// idempotent: killing an already marked or terminated subtree reports the same
// remaining progress and never changes counts. The fixed scope root cannot be
// killed.
func (m *DelegationTerminationMark) Kill(path string) (KillReport, error) {
	if err := validatePath(path); err != nil {
		return KillReport{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if path == rootPath {
		return KillReport{}, ErrNotRunning
	}
	if _, ok := m.nodes[path]; !ok {
		return KillReport{}, ErrNodeNotFound
	}

	subtree := m.subtreeNodesLocked(path)

	// Atomic whole-subtree mark: every node receives the mark before any
	// convergence or report is visible.
	for _, node := range subtree {
		if node.state == NodeRunning {
			node.state = NodeTerminating
		}
	}

	// Converge nodes whose own subtree already has no active tasks.
	for _, node := range subtree {
		if node.state == NodeTerminating && node.subtree == 0 {
			node.state = NodeTerminated
		}
	}

	report := KillReport{
		Path:   path,
		States: make(map[string]string, len(subtree)),
	}
	for _, node := range subtree {
		report.States[node.path] = node.state
		if node.state == NodeTerminating {
			report.Remaining++
		}
	}
	return report, nil
}

// Status reports the state of one node and the active task count of its
// subtree. The scope root is reported as NodeScope.
func (m *DelegationTerminationMark) Status(path string) (NodeStatus, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	node, ok := m.nodes[path]
	if !ok {
		return NodeStatus{}, false
	}
	return NodeStatus{Path: path, State: node.state, Remaining: node.subtree}, true
}

// Remaining reports the active task count of the subtree rooted at path.
func (m *DelegationTerminationMark) Remaining(path string) (int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	node, ok := m.nodes[path]
	if !ok {
		return 0, false
	}
	return node.subtree, true
}

// GetNode returns the full read view of one node.
func (m *DelegationTerminationMark) GetNode(path string) (NodeView, error) {
	if err := validatePath(path); err != nil {
		return NodeView{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	node, ok := m.nodes[path]
	if !ok {
		return NodeView{}, ErrNodeNotFound
	}
	parent := node.parent
	if path == rootPath {
		parent = ""
	}
	return NodeView{
		Path:         node.path,
		Parent:       parent,
		OwnTasks:     len(node.tasks),
		SubtreeTasks: node.subtree,
		State:        node.state,
		Terminating:  node.state == NodeTerminating,
	}, nil
}

// Siblings returns the other direct children of the same parent in ascending
// path order. It never expands across levels.
func (m *DelegationTerminationMark) Siblings(path string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	node, ok := m.nodes[path]
	if !ok || path == rootPath {
		return nil
	}
	parent, ok := m.nodes[node.parent]
	if !ok {
		return nil
	}

	siblings := make([]string, 0, len(parent.children)-1)
	for child := range parent.children {
		if child != path {
			siblings = append(siblings, child)
		}
	}
	sort.Strings(siblings)
	return siblings
}

// Snapshot serializes the delegation tree, the task sets, the termination
// marks and the active counts as one consistent point-in-time copy.
func (m *DelegationTerminationMark) Snapshot() (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	paths := make([]string, 0, len(m.nodes)-1)
	for path := range m.nodes {
		if path != rootPath {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)

	snapshot := Snapshot{Nodes: make([]NodeSnapshot, 0, len(paths))}
	for _, path := range paths {
		node := m.nodes[path]
		tasks := make([]string, 0, len(node.tasks))
		for task := range node.tasks {
			tasks = append(tasks, task)
		}
		sort.Strings(tasks)

		parent := node.parent
		if parent == "" {
			parent = rootPath
		}
		snapshot.Nodes = append(snapshot.Nodes, NodeSnapshot{
			Path:    node.path,
			Parent:  parent,
			Tasks:   tasks,
			State:   node.state,
			Subtree: node.subtree,
		})
	}
	return snapshot, nil
}

// buildSnapshotTree validates state and constructs a fresh node tree including
// the scope root. It never touches the receiver, so a rejected snapshot leaves
// the live mark unchanged.
func buildSnapshotTree(state Snapshot) (map[string]*delegatedNode, error) {
	nodes := make(map[string]*delegatedNode, len(state.Nodes)+1)
	nodes[rootPath] = &delegatedNode{
		path:     rootPath,
		parent:   "",
		children: make(map[string]struct{}),
		tasks:    make(map[string]struct{}),
		state:    NodeScope,
	}

	seen := make(map[string]struct{}, len(state.Nodes))
	for _, item := range state.Nodes {
		if err := validatePath(item.Path); err != nil || item.Path == rootPath {
			return nil, ErrInvalidSnapshot
		}
		if _, duplicate := seen[item.Path]; duplicate {
			return nil, ErrInvalidSnapshot
		}
		seen[item.Path] = struct{}{}

		if item.State != NodeRunning && item.State != NodeTerminating && item.State != NodeTerminated {
			return nil, ErrInvalidSnapshot
		}
		if item.Subtree < 0 {
			return nil, ErrInvalidSnapshot
		}
		if err := validatePath(item.Parent); err != nil {
			return nil, ErrInvalidSnapshot
		}

		tasks := make(map[string]struct{}, len(item.Tasks))
		for _, task := range item.Tasks {
			if task == "" {
				return nil, ErrInvalidSnapshot
			}
			if _, duplicate := tasks[task]; duplicate {
				return nil, ErrInvalidSnapshot
			}
			tasks[task] = struct{}{}
		}

		parent := item.Parent
		if parent == "" {
			parent = rootPath
		}
		nodes[item.Path] = &delegatedNode{
			path:     item.Path,
			parent:   parent,
			children: make(map[string]struct{}),
			tasks:    tasks,
			state:    item.State,
		}
	}

	// Resolve parent edges; every parent must be the root or another node in
	// the snapshot.
	for _, node := range nodes {
		if node.path == rootPath {
			continue
		}
		parent, ok := nodes[node.parent]
		if !ok {
			return nil, ErrInvalidSnapshot
		}
		parent.children[node.path] = struct{}{}
	}

	// The parent graph must be a forest rooted at "/": reject cycles.
	for start := range seen {
		current := start
		visited := make(map[string]struct{})
		for current != rootPath {
			if _, cyclic := visited[current]; cyclic {
				return nil, ErrInvalidSnapshot
			}
			visited[current] = struct{}{}
			current = nodes[current].parent
		}
	}

	// Recompute every subtree count from the task sets and child edges.
	var recompute func(string) int
	recompute = func(path string) int {
		node := nodes[path]
		total := len(node.tasks)
		for child := range node.children {
			total += recompute(child)
		}
		node.subtree = total
		return total
	}
	recompute(rootPath)

	// Counters and termination progress must agree with the exported marks.
	for _, item := range state.Nodes {
		node := nodes[item.Path]
		if node.subtree != item.Subtree {
			return nil, ErrInvalidSnapshot
		}
		switch node.state {
		case NodeRunning:
			// A running node may sit above an independently killed sub-tree.
		case NodeTerminating:
			if node.subtree == 0 {
				return nil, ErrInvalidSnapshot
			}
			if hasDescendantInState(nodes, node, NodeRunning) {
				return nil, ErrInvalidSnapshot
			}
		case NodeTerminated:
			if node.subtree != 0 || len(node.tasks) != 0 {
				return nil, ErrInvalidSnapshot
			}
			if hasDescendantInState(nodes, node, NodeRunning) ||
				hasDescendantInState(nodes, node, NodeTerminating) {
				return nil, ErrInvalidSnapshot
			}
		}
	}

	return nodes, nil
}

// Restore replaces the whole tree with the snapshot content. The snapshot is
// fully validated and built before the live tree is swapped, so any invalid
// snapshot returns ErrInvalidSnapshot and leaves the current state intact.
func (m *DelegationTerminationMark) Restore(state Snapshot) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	candidate, err := buildSnapshotTree(state)
	if err != nil {
		return err
	}
	m.nodes = candidate
	return nil
}

// Stats summarizes the nodes and active tasks of the tree.
func (m *DelegationTerminationMark) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := Stats{}
	for path, node := range m.nodes {
		if path == rootPath {
			continue
		}
		stats.Nodes++
		stats.Tasks += len(node.tasks)
		switch node.state {
		case NodeTerminating:
			stats.Terminating++
		case NodeTerminated:
			stats.Terminated++
		}
	}
	return stats
}
