package task

import (
	"errors"
	"path"
	"sort"
	"strings"
	"sync"
)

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
	mu     sync.RWMutex
	issued uint64
	nodes  map[string]*grantNode
}

type grantNode struct {
	path        string
	owner       string
	epoch       uint64
	state       string
	readOnly    bool
	reDelegated bool
	limits      map[string]string
}

// NewDelegationGrantEpoch creates a tree that already has the root path "/"
// registered.
func NewDelegationGrantEpoch() *DelegationGrantEpoch {
	g := &DelegationGrantEpoch{
		nodes: make(map[string]*grantNode),
	}
	g.nodes["/"] = &grantNode{
		path:  "/",
		state: NodeStateUnowned,
	}
	return g
}

// Register adds a node to the tree. The parent path of the new node must
// already be registered; the root path "/" is always present. Registering an
// existing path again is a no-op.
func (g *DelegationGrantEpoch) Register(path string) error {
	clean, err := validatePath(path)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.nodes[clean]; ok {
		return nil
	}
	parent := parentPath(clean)
	parentNode, ok := g.nodes[parent]
	if !ok {
		return ErrNodeNotFound
	}
	g.nodes[clean] = &grantNode{
		path:     clean,
		state:    NodeStateUnowned,
		readOnly: parentNode.readOnly,
	}
	return nil
}

// Delegate hands a registered, not yet delegated node to an owner and returns
// the epoch issued for that grant.
func (g *DelegationGrantEpoch) Delegate(path, owner string) (uint64, error) {
	clean, err := validatePath(path)
	if err != nil {
		return 0, err
	}
	if owner == "" {
		return 0, ErrOwnerMismatch
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[clean]
	if !ok {
		return 0, ErrNodeNotFound
	}
	if node.state != NodeStateUnowned {
		return 0, ErrNotDelegated
	}

	epoch := g.nextEpochLocked()
	node.owner = owner
	node.epoch = epoch
	node.state = NodeStateActive
	node.reDelegated = false
	return epoch, nil
}

// Revoke takes a delegated node back, returns the epoch issued for the
// revocation and freezes the node and its descendants read only.
func (g *DelegationGrantEpoch) Revoke(path string) (uint64, error) {
	clean, err := validatePath(path)
	if err != nil {
		return 0, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[clean]
	if !ok {
		return 0, ErrNodeNotFound
	}
	switch node.state {
	case NodeStateRevoked:
		return 0, ErrAlreadyRevoked
	case NodeStateUnowned:
		return 0, ErrNotDelegated
	}

	epoch := g.nextEpochLocked()
	node.epoch = epoch
	node.state = NodeStateRevoked
	node.readOnly = true
	for _, child := range g.nodes {
		if isDescendant(child.path, clean) {
			child.readOnly = true
		}
	}
	return epoch, nil
}

// ReDelegate hands an already revoked node to a new owner and returns the
// epoch issued for the new grant.
func (g *DelegationGrantEpoch) ReDelegate(path, owner string) (uint64, error) {
	clean, err := validatePath(path)
	if err != nil {
		return 0, err
	}
	if owner == "" {
		return 0, ErrOwnerMismatch
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[clean]
	if !ok {
		return 0, ErrNodeNotFound
	}
	if node.state != NodeStateRevoked {
		return 0, ErrNotDelegated
	}

	epoch := g.nextEpochLocked()
	node.owner = owner
	node.epoch = epoch
	node.state = NodeStateActive
	node.readOnly = false
	node.reDelegated = true
	return epoch, nil
}

// SetLimit stores one limit key on a delegated node. The write is accepted only
// when the epoch and owner are current for the node and the node is writable.
func (g *DelegationGrantEpoch) SetLimit(path, owner string, epoch uint64, key, value string) error {
	clean, err := validatePath(path)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[clean]
	if !ok {
		return ErrNodeNotFound
	}
	if node.state == NodeStateUnowned {
		return ErrNotDelegated
	}
	if epoch != node.epoch {
		return ErrStaleEpoch
	}
	if owner != node.owner {
		return ErrOwnerMismatch
	}
	if node.state != NodeStateActive || node.readOnly {
		return ErrReadOnly
	}
	if node.limits == nil {
		node.limits = make(map[string]string)
	}
	node.limits[key] = value
	return nil
}

// GetNode returns a detached view of one node.
func (g *DelegationGrantEpoch) GetNode(path string) (NodeView, error) {
	clean, err := validatePath(path)
	if err != nil {
		return NodeView{}, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	node, ok := g.nodes[clean]
	if !ok {
		return NodeView{}, ErrNodeNotFound
	}
	return NodeView{
		Path:        node.path,
		Owner:       node.owner,
		Epoch:       node.epoch,
		State:       node.state,
		ReadOnly:    node.readOnly,
		ReDelegated: node.reDelegated,
		Children:    g.childrenLocked(clean),
		Limits:      copyLimits(node.limits),
	}, nil
}

// Epoch reports the epoch currently attached to a node and whether the path is
// registered.
func (g *DelegationGrantEpoch) Epoch(path string) (uint64, bool) {
	clean, err := validatePath(path)
	if err != nil {
		return 0, false
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	node, ok := g.nodes[clean]
	if !ok {
		return 0, false
	}
	return node.epoch, true
}

// Children lists the direct child paths of a node in lexicographic order.
func (g *DelegationGrantEpoch) Children(path string) []string {
	clean, err := validatePath(path)
	if err != nil {
		return nil
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	if _, ok := g.nodes[clean]; !ok {
		return nil
	}
	return g.childrenLocked(clean)
}

// Release lifts the read only mark of an explicitly re-delegated node and of
// its descendants.
func (g *DelegationGrantEpoch) Release(path string) error {
	clean, err := validatePath(path)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	node, ok := g.nodes[clean]
	if !ok {
		return ErrNodeNotFound
	}
	if node.state != NodeStateActive || !node.reDelegated {
		return ErrNotDelegated
	}

	node.readOnly = false
	for _, child := range g.nodes {
		if isDescendant(child.path, clean) {
			child.readOnly = false
		}
	}
	return nil
}

// Snapshot copies the whole tree and the epoch allocator position.
func (g *DelegationGrantEpoch) Snapshot() (GrantSnapshot, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	snap := GrantSnapshot{
		Issued: g.issued,
		Nodes:  make([]NodeRecord, 0, len(g.nodes)),
	}
	for _, node := range g.nodes {
		snap.Nodes = append(snap.Nodes, NodeRecord{
			Path:        node.path,
			Owner:       node.owner,
			Epoch:       node.epoch,
			State:       node.state,
			ReadOnly:    node.readOnly,
			ReDelegated: node.reDelegated,
			Limits:      copyLimits(node.limits),
		})
	}
	sort.Slice(snap.Nodes, func(i, j int) bool {
		return snap.Nodes[i].Path < snap.Nodes[j].Path
	})
	return snap, nil
}

// Restore replaces the tree with the snapshot content. Epochs that were already
// issued are never handed out again.
func (g *DelegationGrantEpoch) Restore(s GrantSnapshot) error {
	nodes, err := snapshotNodes(s)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if s.Issued > g.issued {
		g.issued = s.Issued
	}
	g.nodes = nodes
	return nil
}

// Stats summarizes the tree by state, read only mark and limit keys.
func (g *DelegationGrantEpoch) Stats() GrantStats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var stats GrantStats
	for _, node := range g.nodes {
		stats.Nodes++
		switch node.state {
		case NodeStateUnowned:
			stats.Unowned++
		case NodeStateActive:
			stats.Active++
		case NodeStateRevoked:
			stats.Revoked++
		}
		if node.readOnly {
			stats.ReadOnly++
		}
		stats.Limits += len(node.limits)
	}
	return stats
}

func (g *DelegationGrantEpoch) nextEpochLocked() uint64 {
	g.issued++
	return g.issued
}

func (g *DelegationGrantEpoch) childrenLocked(parent string) []string {
	children := make([]string, 0)
	for childPath := range g.nodes {
		if childPath != "/" && parentPath(childPath) == parent {
			children = append(children, childPath)
		}
	}
	sort.Strings(children)
	return children
}

func validatePath(p string) (string, error) {
	if p == "" || !strings.HasPrefix(p, "/") || path.Clean(p) != p {
		return "", ErrInvalidPath
	}
	return p, nil
}

func parentPath(p string) string {
	if p == "/" {
		return ""
	}
	return path.Dir(p)
}

func isDescendant(candidate, ancestor string) bool {
	if candidate == "/" || candidate == ancestor {
		return false
	}
	if ancestor == "/" {
		return true
	}
	return strings.HasPrefix(candidate, ancestor+"/")
}

func copyLimits(limits map[string]string) map[string]string {
	if limits == nil {
		return nil
	}
	out := make(map[string]string, len(limits))
	for key, value := range limits {
		out[key] = value
	}
	return out
}

func snapshotNodes(s GrantSnapshot) (map[string]*grantNode, error) {
	if len(s.Nodes) == 0 {
		return nil, ErrInvalidSnapshot
	}

	nodes := make(map[string]*grantNode, len(s.Nodes))
	epochs := make(map[uint64]struct{}, len(s.Nodes))
	for _, record := range s.Nodes {
		clean, err := validatePath(record.Path)
		if err != nil || clean != record.Path {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := nodes[clean]; exists {
			return nil, ErrInvalidSnapshot
		}
		if record.Epoch > s.Issued {
			return nil, ErrInvalidSnapshot
		}
		switch record.State {
		case NodeStateUnowned:
			if record.Owner != "" || record.Epoch != 0 || record.ReDelegated {
				return nil, ErrInvalidSnapshot
			}
		case NodeStateActive:
			if record.Owner == "" || record.Epoch == 0 {
				return nil, ErrInvalidSnapshot
			}
		case NodeStateRevoked:
			if record.Owner == "" || record.Epoch == 0 || !record.ReadOnly {
				return nil, ErrInvalidSnapshot
			}
		default:
			return nil, ErrInvalidSnapshot
		}
		if record.Epoch != 0 {
			if _, duplicate := epochs[record.Epoch]; duplicate {
				return nil, ErrInvalidSnapshot
			}
			epochs[record.Epoch] = struct{}{}
		}
		nodes[clean] = &grantNode{
			path:        record.Path,
			owner:       record.Owner,
			epoch:       record.Epoch,
			state:       record.State,
			readOnly:    record.ReadOnly,
			reDelegated: record.ReDelegated,
			limits:      copyLimits(record.Limits),
		}
	}

	root, ok := nodes["/"]
	if !ok || root.path != "/" {
		return nil, ErrInvalidSnapshot
	}
	for nodePath := range nodes {
		if nodePath == "/" {
			continue
		}
		parent := parentPath(nodePath)
		if _, ok := nodes[parent]; !ok {
			return nil, ErrInvalidSnapshot
		}
	}
	return nodes, nil
}
