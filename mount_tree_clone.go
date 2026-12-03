package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrTreeNotFound reports an unknown detached tree or source reference.
	ErrTreeNotFound = errors.New("detached tree not found")
	// ErrAlreadyAttached reports that a clone has already used its single
	// attachment.
	ErrAlreadyAttached = errors.New("detached tree has already been attached")
	// ErrNotDetached reports a detach call on a clone that is not attached.
	ErrNotDetached = errors.New("detached tree is not attached")
	// ErrSourceGone reports a blank source path or a source whose root mount
	// is no longer present.
	ErrSourceGone = errors.New("source tree is gone")
	// ErrMountNotFound reports a mount point that does not exist on the tree.
	ErrMountNotFound = errors.New("mount point not found")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid mount tree snapshot")
	// ErrPermissionDenied reports an attach attempt that the clone flags do
	// not allow.
	ErrPermissionDenied = errors.New("attach denied by clone flags")
	// ErrInvalidMount reports a blank mount path.
	ErrInvalidMount = errors.New("mount path is blank")
	// ErrInvalidTarget reports a blank attach target.
	ErrInvalidTarget = errors.New("attach target is blank")
)

// FlagAttachAllowed marks a clone that may be attached to one isolated target.
// A clone created without this flag still answers local queries and accepts
// mount changes, but every attach attempt is denied.
const FlagAttachAllowed uint64 = 1 << 0

// MountView is a read-only view of one mount point of a detached tree or of a
// source reference. Identity is unique for the lifetime of the component;
// Generation counts how many times the same path has been mounted in that
// tree.
type MountView struct {
	Path       string
	Identity   uint64
	Generation uint64
}

// TreeSnapshot captures one detached tree: its source reference, clone flags,
// mount points, attach markers and per-path generation counters.
type TreeSnapshot struct {
	ID           string
	Source       string
	Flags        uint64
	Mounts       []MountView
	Attached     bool
	AttachTarget string
	AttachedOnce bool
}

// SourceSnapshot captures one source reference and the mounts it exposes.
type SourceSnapshot struct {
	Path   string
	Mounts []MountView
}

// Snapshot captures every live detached tree, every source reference, the
// mount generations and the attach markers of a component.
type Snapshot struct {
	Trees    []TreeSnapshot
	Sources  []SourceSnapshot
	Released int
}

// Stats summarizes the live trees of a component, their mount points, the
// attachment split and the number of trees released after a failed clone.
type Stats struct {
	Trees    int
	Mounts   int
	Attached int
	Detached int
	Released int
}

// DetachedTreeClone clones a mounted source directory into an independent
// detached tree, hands out mount identities per generation and permits a
// single attachment per clone.
type DetachedTreeClone struct {
	mu sync.Mutex
}

// NewDetachedTreeClone creates an empty component.
func NewDetachedTreeClone() *DetachedTreeClone {
	return &DetachedTreeClone{}
}

// Clone captures the mount view of one source reference into an independent
// detached tree and returns the new tree identifier. A blank source path or a
// source whose root mount is gone reports ErrSourceGone and leaves no tree
// behind.
func (c *DetachedTreeClone) Clone(source string, flags uint64) (string, error) {
	return "", errNotImplemented
}

// AddMount adds one mount point to a detached tree or to a source reference.
// Adding a path that is already mounted is a no-op.
func (c *DetachedTreeClone) AddMount(tree, path string) error {
	return errNotImplemented
}

// RemoveMount removes one mount point from a detached tree or from a source
// reference.
func (c *DetachedTreeClone) RemoveMount(tree, path string) error {
	return errNotImplemented
}

// Attach binds a detached tree to exactly one isolated target path. A clone
// can attach only once for its whole life, and clones created without
// FlagAttachAllowed are denied.
func (c *DetachedTreeClone) Attach(tree, target string) error {
	return errNotImplemented
}

// Source reports the source reference recorded for a detached tree.
func (c *DetachedTreeClone) Source(tree string) (string, bool) {
	return "", false
}

// Mounts reports the mount paths of a detached tree or source reference in
// the order they were added.
func (c *DetachedTreeClone) Mounts(tree string) []string {
	return nil
}

// Identity reports the identity assigned to one mount path of a detached tree
// or source reference.
func (c *DetachedTreeClone) Identity(tree, path string) (uint64, bool) {
	return 0, false
}

// Detach releases the attachment of a clone while keeping its tree and mount
// points. The clone cannot be attached a second time.
func (c *DetachedTreeClone) Detach(tree string) error {
	return errNotImplemented
}

// Snapshot serializes the detached trees, source references, mount
// generations and attach markers of the component.
func (c *DetachedTreeClone) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the component state with the snapshot content. A snapshot
// carrying an attached marker cannot be restored.
func (c *DetachedTreeClone) Restore(snap Snapshot) error {
	return errNotImplemented
}

// Stats summarizes live trees, mount points and the attachment split.
func (c *DetachedTreeClone) Stats() Stats {
	return Stats{}
}
