package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidPath reports a path that is empty, not slash rooted, or not a
	// clean absolute path.
	ErrInvalidPath = errors.New("invalid node path")
	// ErrNodeNotFound reports an operation on a path that is not registered in
	// the delegation tree.
	ErrNodeNotFound = errors.New("node not found")
	// ErrNotDelegated reports an operation that needs an active delegation on a
	// node that currently has none, or a second direct delegation of a path
	// that is already delegated.
	ErrNotDelegated = errors.New("node is not delegated")
	// ErrStaleEpoch reports a limit write that carries a superseded epoch.
	ErrStaleEpoch = errors.New("stale grant epoch")
	// ErrOwnerMismatch reports a limit write from an owner other than the one
	// the current epoch was issued to.
	ErrOwnerMismatch = errors.New("grant owner mismatch")
	// ErrReadOnly reports a write to a node whose subtree is frozen read only.
	ErrReadOnly = errors.New("node is read only")
	// ErrAlreadyRevoked reports a second revocation of a node that is already
	// revoked.
	ErrAlreadyRevoked = errors.New("node is already revoked")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid grant snapshot")
)

// Node states. A registered node starts unowned, becomes active when it is
// delegated and revoked when the delegation is taken back; a re-delegation
// moves a revoked node back to active.
const (
	NodeStateUnowned = "unowned"
	NodeStateActive  = "active"
	NodeStateRevoked = "revoked"
)

// NodeView is a detached copy of one node of the delegation tree. Limits is a
// copy of the limit keys currently stored on the node, and Children holds the
// direct child paths in lexicographic order.
type NodeView struct {
	Path        string
	Owner       string
	Epoch       uint64
	State       string
	ReadOnly    bool
	ReDelegated bool
	Children    []string
	Limits      map[string]string
}

// NodeRecord is the serialized form of one node inside a GrantSnapshot. The
// parent of a node is implied by its path.
type NodeRecord struct {
	Path        string
	Owner       string
	Epoch       uint64
	State       string
	ReadOnly    bool
	ReDelegated bool
	Limits      map[string]string
}

// GrantSnapshot is a full copy of a delegation tree together with the epoch
// allocator position at the moment the snapshot was taken.
type GrantSnapshot struct {
	Issued uint64
	Nodes  []NodeRecord
}

// GrantStats summarizes the delegation tree by node state, read only mark and
// stored limit keys.
type GrantStats struct {
	Nodes    int
	Unowned  int
	Active   int
	Revoked  int
	ReadOnly int
	Limits   int
}

// DelegationGrantEpoch owns one delegation tree in which every delegation,
// revocation and re-delegation hands out a new grant epoch. Limit writes are
// accepted only with the epoch and owner that are current for the node.
type DelegationGrantEpoch struct {
}

// NewDelegationGrantEpoch creates a tree that already has the root path "/"
// registered.
func NewDelegationGrantEpoch() *DelegationGrantEpoch {
	return &DelegationGrantEpoch{}
}

// Register adds a node to the tree. The parent path of the new node must
// already be registered; the root path "/" is always present. Registering an
// existing path again is a no-op.
func (g *DelegationGrantEpoch) Register(path string) error {
	return errNotImplemented
}

// Delegate hands a registered, not yet delegated node to an owner and returns
// the epoch issued for that grant.
func (g *DelegationGrantEpoch) Delegate(path, owner string) (uint64, error) {
	return 0, errNotImplemented
}

// Revoke takes a delegated node back, returns the epoch issued for the
// revocation and freezes the node and its descendants read only.
func (g *DelegationGrantEpoch) Revoke(path string) (uint64, error) {
	return 0, errNotImplemented
}

// ReDelegate hands an already revoked node to a new owner and returns the
// epoch issued for the new grant.
func (g *DelegationGrantEpoch) ReDelegate(path, owner string) (uint64, error) {
	return 0, errNotImplemented
}

// SetLimit stores one limit key on a delegated node. The write is accepted only
// when the epoch and owner are current for the node and the node is writable.
func (g *DelegationGrantEpoch) SetLimit(path, owner string, epoch uint64, key, value string) error {
	return errNotImplemented
}

// GetNode returns a detached view of one node.
func (g *DelegationGrantEpoch) GetNode(path string) (NodeView, error) {
	return NodeView{}, errNotImplemented
}

// Epoch reports the epoch currently attached to a node and whether the path is
// registered.
func (g *DelegationGrantEpoch) Epoch(path string) (uint64, bool) {
	return 0, false
}

// Children lists the direct child paths of a node in lexicographic order.
func (g *DelegationGrantEpoch) Children(path string) []string {
	return nil
}

// Release lifts the read only mark of an explicitly re-delegated node and of
// its descendants.
func (g *DelegationGrantEpoch) Release(path string) error {
	return errNotImplemented
}

// Snapshot copies the whole tree and the epoch allocator position.
func (g *DelegationGrantEpoch) Snapshot() (GrantSnapshot, error) {
	return GrantSnapshot{}, errNotImplemented
}

// Restore replaces the tree with the snapshot content. Epochs that were already
// issued are never handed out again.
func (g *DelegationGrantEpoch) Restore(s GrantSnapshot) error {
	return errNotImplemented
}

// Stats summarizes the tree by state, read only mark and limit keys.
func (g *DelegationGrantEpoch) Stats() GrantStats {
	return GrantStats{}
}
