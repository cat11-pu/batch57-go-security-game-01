package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// DelegationFanoutTally keeps a delegated subtree with a per-ancestor
// descendant tally, reservations before creation and reclamation on removal.
type DelegationFanoutTally struct {
	maxDescendants int
}

// NewDelegationFanoutTally creates a tally whose default per-node descendant
// budget is maxDescendants.
func NewDelegationFanoutTally(maxDescendants int) *DelegationFanoutTally {
	return &DelegationFanoutTally{maxDescendants: maxDescendants}
}

// CreatePath reserves the descendant budget for one new node under parent and
// only then writes the parent edge, returning the canonical child path.
func (d *DelegationFanoutTally) CreatePath(parent, name string) (string, error) {
	return "", errNotImplemented
}

// RemovePath removes one node, hands its children to the nearest surviving
// ancestor and reports how many nodes were deleted.
func (d *DelegationFanoutTally) RemovePath(path string) (int, error) {
	return 0, errNotImplemented
}

// AdoptOrphan moves one node and its subtree under newParent and rebooks the
// descendant tally of both ancestor chains.
func (d *DelegationFanoutTally) AdoptOrphan(path, newParent string) error {
	return errNotImplemented
}

// Delegate hands one node to an owner.
func (d *DelegationFanoutTally) Delegate(path, owner string) error {
	return errNotImplemented
}

// Revoke withdraws the delegation of one node and makes its subtree read only.
func (d *DelegationFanoutTally) Revoke(path string) error {
	return errNotImplemented
}

// SetLimit stores one limit key and value on a node for later reservations.
func (d *DelegationFanoutTally) SetLimit(path, key, value string) error {
	return errNotImplemented
}

// GetNode returns the read view of one node.
func (d *DelegationFanoutTally) GetNode(path string) (NodeView, error) {
	return NodeView{}, errNotImplemented
}

// Descendants reports the number of nodes strictly below path.
func (d *DelegationFanoutTally) Descendants(path string) (int, bool) {
	return 0, false
}

// Children returns the direct child names of one node in ascending order.
func (d *DelegationFanoutTally) Children(path string) []string {
	return nil
}

// Snapshot serializes the parent edges, the descendant tallies, the delegation
// state and the per-node limits.
func (d *DelegationFanoutTally) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the tree with a snapshot after recomputing every descendant
// tally from the parent edges.
func (d *DelegationFanoutTally) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the live nodes and descendant tallies.
func (d *DelegationFanoutTally) Stats() TallyStats {
	return TallyStats{}
}
