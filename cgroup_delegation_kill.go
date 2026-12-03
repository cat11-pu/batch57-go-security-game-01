package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// KillReport is the outcome of one Kill call. Remaining counts the nodes in the
// killed subtree that still hold active tasks, and States maps every node in
// that subtree to its state after the call.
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
// of its subtrees.
type DelegationTerminationMark struct {
	mu    sync.Mutex
	nodes map[string]*delegatedNode
}

// NewDelegationTerminationMark creates an empty delegation tree whose only
// node is the fixed scope root "/".
func NewDelegationTerminationMark() *DelegationTerminationMark {
	return &DelegationTerminationMark{}
}

// AddNode registers one node under parent. A blank parent means the node hangs
// under the scope root. Registering an existing path is idempotent.
func (m *DelegationTerminationMark) AddNode(path, parent string) error {
	return errNotImplemented
}

// AttachTask attaches one task identifier to a running node and rolls the
// active count up through every ancestor.
func (m *DelegationTerminationMark) AttachTask(path, task string) error {
	return errNotImplemented
}

// DetachTask removes one attached task and rolls the active count down through
// every ancestor.
func (m *DelegationTerminationMark) DetachTask(path, task string) error {
	return errNotImplemented
}

// Kill marks the target node and all of its descendants for termination and
// reports how many nodes still hold active tasks.
func (m *DelegationTerminationMark) Kill(path string) (KillReport, error) {
	return KillReport{}, errNotImplemented
}

// Status reports the state of one node and the active task count of its
// subtree.
func (m *DelegationTerminationMark) Status(path string) (NodeStatus, bool) {
	return NodeStatus{}, false
}

// Remaining reports the active task count of the subtree rooted at path.
func (m *DelegationTerminationMark) Remaining(path string) (int, bool) {
	return 0, false
}

// GetNode returns the full read view of one node.
func (m *DelegationTerminationMark) GetNode(path string) (NodeView, error) {
	return NodeView{}, errNotImplemented
}

// Siblings returns the other direct children of the same parent in ascending
// path order.
func (m *DelegationTerminationMark) Siblings(path string) []string {
	return nil
}

// Snapshot serializes the delegation tree, the task sets, the termination
// marks and the active counts.
func (m *DelegationTerminationMark) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the whole tree with the snapshot content.
func (m *DelegationTerminationMark) Restore(state Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the nodes and active tasks of the tree.
func (m *DelegationTerminationMark) Stats() Stats {
	return Stats{}
}
