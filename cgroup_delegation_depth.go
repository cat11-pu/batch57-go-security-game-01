package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// DelegationDepthBudget tracks delegated subgroups and their depth budget.
type DelegationDepthBudget struct {
	maxDepth int
}

// NewDelegationDepthBudget creates a budget with the given depth limit.
func NewDelegationDepthBudget(maxDepth int) *DelegationDepthBudget {
	return &DelegationDepthBudget{maxDepth: maxDepth}
}

// CreatePath creates one child node under an existing parent path.
func (d *DelegationDepthBudget) CreatePath(parent, name string) (string, error) {
	return "", errNotImplemented
}

// RemovePath removes one node and reports the depth budget reclaimed.
func (d *DelegationDepthBudget) RemovePath(path string) (int, error) {
	return 0, errNotImplemented
}

// Delegate hands a node to an owner.
func (d *DelegationDepthBudget) Delegate(path, owner string) error {
	return errNotImplemented
}

// Revoke turns the subtree below a node read-only.
func (d *DelegationDepthBudget) Revoke(path string) error {
	return errNotImplemented
}

// SetLimit stores one limit key and value on a node.
func (d *DelegationDepthBudget) SetLimit(path, key, value string) error {
	return errNotImplemented
}

// GetNode returns the read view of one node.
func (d *DelegationDepthBudget) GetNode(path string) (NodeView, error) {
	return NodeView{}, errNotImplemented
}

// Depth returns the depth of one node from the root.
func (d *DelegationDepthBudget) Depth(path string) (int, bool) {
	return 0, false
}

// Children returns the direct child names of one node in ascending order.
func (d *DelegationDepthBudget) Children(path string) []string {
	return nil
}

// Snapshot returns a deterministic copy of the delegation tree.
func (d *DelegationDepthBudget) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the delegation tree with a validated snapshot.
func (d *DelegationDepthBudget) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the live nodes.
func (d *DelegationDepthBudget) Stats() BudgetStats {
	return BudgetStats{}
}
