package task

import (
	"errors"
	"fmt"
	"sync"
)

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
	mu          sync.Mutex
	trees       map[string]*treeState
	treeOrder   []string
	sources     map[string]*mountSet
	sourceOrder []string
	nextTree    uint64
	nextIdent   uint64
	released    int
	audit       []string
}

// mountSet holds the ordered mount points of one detached tree or source
// reference together with the per-path generation counters.
type mountSet struct {
	order       []string
	views       map[string]MountView
	generations map[string]uint64
}

func newMountSet() *mountSet {
	return &mountSet{
		views:       make(map[string]MountView),
		generations: make(map[string]uint64),
	}
}

// add stamps a fresh identity and the next generation for a path that is not
// currently mounted.
func (m *mountSet) add(path string, identity uint64) MountView {
	generation := m.generations[path] + 1
	m.generations[path] = generation
	view := MountView{Path: path, Identity: identity, Generation: generation}
	if _, ok := m.views[path]; !ok {
		m.order = append(m.order, path)
	}
	m.views[path] = view
	return view
}

// remove drops a mount point while keeping its generation counter so a later
// re-add advances to a new generation.
func (m *mountSet) remove(path string) {
	delete(m.views, path)
	for i, p := range m.order {
		if p == path {
			m.order = append(m.order[:i], m.order[i+1:]...)
			return
		}
	}
}

// clone returns an independent deep copy: later changes on either side never
// leak into the other.
func (m *mountSet) clone() *mountSet {
	out := newMountSet()
	out.order = append(out.order, m.order...)
	for path, view := range m.views {
		out.views[path] = view
	}
	for path, generation := range m.generations {
		out.generations[path] = generation
	}
	return out
}

// paths returns a copy of the mount paths in join order.
func (m *mountSet) paths() []string {
	if len(m.order) == 0 {
		return nil
	}
	return append([]string(nil), m.order...)
}

// views returns a copy of the mount views in join order.
func (m *mountSet) mountViews() []MountView {
	if len(m.order) == 0 {
		return nil
	}
	out := make([]MountView, 0, len(m.order))
	for _, path := range m.order {
		out = append(out, m.views[path])
	}
	return out
}

// treeState is one live detached tree.
type treeState struct {
	id       string
	source   string
	flags    uint64
	mounts   *mountSet
	attached bool
	target   string
	once     bool
}

// NewDetachedTreeClone creates an empty component.
func NewDetachedTreeClone() *DetachedTreeClone {
	return &DetachedTreeClone{
		trees:   make(map[string]*treeState),
		sources: make(map[string]*mountSet),
	}
}

// nextIdentity hands out a component-wide unique mount identity.
func (c *DetachedTreeClone) nextIdentity() uint64 {
	c.nextIdent++
	return c.nextIdent
}

// lookup resolves a tree identifier or a source reference to its mount set.
func (c *DetachedTreeClone) lookup(tree string) *mountSet {
	if t, ok := c.trees[tree]; ok {
		return t.mounts
	}
	if s, ok := c.sources[tree]; ok {
		return s
	}
	return nil
}

// Clone captures the mount view of one source reference into an independent
// detached tree and returns the new tree identifier. A blank source path or a
// source whose root mount is gone reports ErrSourceGone and leaves no tree
// behind.
func (c *DetachedTreeClone) Clone(source string, flags uint64) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if source == "" {
		c.released++
		return "", ErrSourceGone
	}
	src, ok := c.sources[source]
	if !ok {
		src = newMountSet()
		src.add("/", c.nextIdentity())
		c.sources[source] = src
		c.sourceOrder = append(c.sourceOrder, source)
	}
	if _, ok := src.views["/"]; !ok {
		c.released++
		return "", ErrSourceGone
	}

	c.nextTree++
	id := fmt.Sprintf("tree-%d", c.nextTree)
	c.trees[id] = &treeState{
		id:     id,
		source: source,
		flags:  flags,
		mounts: src.clone(),
	}
	c.treeOrder = append(c.treeOrder, id)
	return id, nil
}

// AddMount adds one mount point to a detached tree or to a source reference.
// Adding a path that is already mounted is a no-op.
func (c *DetachedTreeClone) AddMount(tree, path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if path == "" {
		return ErrInvalidMount
	}
	ms := c.lookup(tree)
	if ms == nil {
		return ErrTreeNotFound
	}
	if _, ok := ms.views[path]; ok {
		return nil
	}
	ms.add(path, c.nextIdentity())
	return nil
}

// RemoveMount removes one mount point from a detached tree or from a source
// reference.
func (c *DetachedTreeClone) RemoveMount(tree, path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	ms := c.lookup(tree)
	if ms == nil {
		return ErrTreeNotFound
	}
	if _, ok := ms.views[path]; !ok {
		return ErrMountNotFound
	}
	ms.remove(path)
	return nil
}

// Attach binds a detached tree to exactly one isolated target path. A clone
// can attach only once for its whole life, and clones created without
// FlagAttachAllowed are denied.
func (c *DetachedTreeClone) Attach(tree, target string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.trees[tree]
	if !ok {
		return ErrTreeNotFound
	}
	if target == "" {
		return ErrInvalidTarget
	}
	if t.once {
		return ErrAlreadyAttached
	}
	if t.flags&FlagAttachAllowed == 0 {
		c.audit = append(c.audit, fmt.Sprintf("attach denied: tree=%s target=%s", tree, target))
		return ErrPermissionDenied
	}
	t.attached = true
	t.once = true
	t.target = target
	return nil
}

// Source reports the source reference recorded for a detached tree.
func (c *DetachedTreeClone) Source(tree string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.trees[tree]
	if !ok {
		return "", false
	}
	return t.source, true
}

// Mounts reports the mount paths of a detached tree or source reference in
// the order they were added.
func (c *DetachedTreeClone) Mounts(tree string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	ms := c.lookup(tree)
	if ms == nil {
		return nil
	}
	return ms.paths()
}

// Identity reports the identity assigned to one mount path of a detached tree
// or source reference.
func (c *DetachedTreeClone) Identity(tree, path string) (uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	ms := c.lookup(tree)
	if ms == nil {
		return 0, false
	}
	view, ok := ms.views[path]
	if !ok {
		return 0, false
	}
	return view.Identity, true
}

// Detach releases the attachment of a clone while keeping its tree and mount
// points. The clone cannot be attached a second time.
func (c *DetachedTreeClone) Detach(tree string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.trees[tree]
	if !ok {
		return ErrTreeNotFound
	}
	if !t.attached {
		return ErrNotDetached
	}
	t.attached = false
	t.target = ""
	return nil
}

// Snapshot serializes the detached trees, source references, mount
// generations and attach markers of the component.
func (c *DetachedTreeClone) Snapshot() (Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := Snapshot{Released: c.released}
	for _, id := range c.treeOrder {
		t := c.trees[id]
		snap.Trees = append(snap.Trees, TreeSnapshot{
			ID:           t.id,
			Source:       t.source,
			Flags:        t.flags,
			Mounts:       t.mounts.mountViews(),
			Attached:     t.attached,
			AttachTarget: t.target,
			AttachedOnce: t.once,
		})
	}
	for _, path := range c.sourceOrder {
		snap.Sources = append(snap.Sources, SourceSnapshot{
			Path:   path,
			Mounts: c.sources[path].mountViews(),
		})
	}
	return snap, nil
}

// Restore replaces the component state with the snapshot content. A snapshot
// carrying an attached marker cannot be restored.
func (c *DetachedTreeClone) Restore(snap Snapshot) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	seenTrees := make(map[string]bool, len(snap.Trees))
	for _, ts := range snap.Trees {
		if ts.ID == "" || ts.Attached || seenTrees[ts.ID] {
			return ErrInvalidSnapshot
		}
		seenTrees[ts.ID] = true
	}
	seenSources := make(map[string]bool, len(snap.Sources))
	for _, ss := range snap.Sources {
		if ss.Path == "" || seenSources[ss.Path] {
			return ErrInvalidSnapshot
		}
		seenSources[ss.Path] = true
	}

	trees := make(map[string]*treeState, len(snap.Trees))
	treeOrder := make([]string, 0, len(snap.Trees))
	var maxIdent, maxTree uint64
	for _, ts := range snap.Trees {
		trees[ts.ID] = &treeState{
			id:     ts.ID,
			source: ts.Source,
			flags:  ts.Flags,
			mounts: mountSetFromViews(ts.Mounts),
			once:   ts.AttachedOnce,
		}
		treeOrder = append(treeOrder, ts.ID)
		for _, mv := range ts.Mounts {
			if mv.Identity > maxIdent {
				maxIdent = mv.Identity
			}
		}
		if n := treeIDSuffix(ts.ID); n > maxTree {
			maxTree = n
		}
	}
	sources := make(map[string]*mountSet, len(snap.Sources))
	sourceOrder := make([]string, 0, len(snap.Sources))
	for _, ss := range snap.Sources {
		sources[ss.Path] = mountSetFromViews(ss.Mounts)
		sourceOrder = append(sourceOrder, ss.Path)
		for _, mv := range ss.Mounts {
			if mv.Identity > maxIdent {
				maxIdent = mv.Identity
			}
		}
	}

	c.trees = trees
	c.treeOrder = treeOrder
	c.sources = sources
	c.sourceOrder = sourceOrder
	c.nextTree = maxTree
	c.nextIdent = maxIdent
	c.released = snap.Released
	return nil
}

// mountSetFromViews rebuilds a mount set from serialized views, restoring the
// per-path generation counters.
func mountSetFromViews(views []MountView) *mountSet {
	ms := newMountSet()
	for _, view := range views {
		if _, ok := ms.views[view.Path]; !ok {
			ms.order = append(ms.order, view.Path)
		}
		ms.views[view.Path] = view
		if view.Generation > ms.generations[view.Path] {
			ms.generations[view.Path] = view.Generation
		}
	}
	return ms
}

// treeIDSuffix extracts the numeric suffix of a "tree-N" identifier.
func treeIDSuffix(id string) uint64 {
	var n uint64
	if _, err := fmt.Sscanf(id, "tree-%d", &n); err != nil {
		return 0
	}
	return n
}

// Stats summarizes live trees, mount points and the attachment split.
func (c *DetachedTreeClone) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := Stats{Released: c.released}
	for _, id := range c.treeOrder {
		t := c.trees[id]
		stats.Trees++
		stats.Mounts += len(t.mounts.order)
		if t.attached {
			stats.Attached++
		} else {
			stats.Detached++
		}
	}
	return stats
}
