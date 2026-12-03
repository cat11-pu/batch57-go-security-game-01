package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-17"
)

func newCloneSet(t *testing.T) *impl.DetachedTreeClone {
	t.Helper()
	c := impl.NewDetachedTreeClone()
	if c == nil {
		t.Fatal("NewDetachedTreeClone returned nil")
	}
	return c
}

func cloneTree(t *testing.T, c *impl.DetachedTreeClone, source string) string {
	t.Helper()
	id, err := c.Clone(source, impl.FlagAttachAllowed)
	if err != nil {
		t.Fatalf("Clone(%q) failed: %v", source, err)
	}
	if id == "" {
		t.Fatalf("Clone(%q) returned an empty tree id", source)
	}
	return id
}

func addMount(t *testing.T, c *impl.DetachedTreeClone, tree, path string) {
	t.Helper()
	if err := c.AddMount(tree, path); err != nil {
		t.Fatalf("AddMount(%q, %q) failed: %v", tree, path, err)
	}
}

func mountViewOf(t *testing.T, c *impl.DetachedTreeClone, tree, path string) impl.MountView {
	t.Helper()
	snap, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	for _, ts := range snap.Trees {
		if ts.ID != tree {
			continue
		}
		for _, mv := range ts.Mounts {
			if mv.Path == path {
				return mv
			}
		}
	}
	t.Fatalf("snapshot has no mount %q on tree %q", path, tree)
	return impl.MountView{}
}

func TestCloneCopiesSourceRootMount(t *testing.T) {
	c := newCloneSet(t)
	id, err := c.Clone("host:/srv/data", impl.FlagAttachAllowed)
	if err != nil {
		t.Fatalf("Clone failed: %v", err)
	}
	if id == "" {
		t.Fatal("Clone returned an empty tree id")
	}

	src, ok := c.Source(id)
	if !ok || src != "host:/srv/data" {
		t.Fatalf("Source(%q) = (%q, %v), want the host:/srv/data reference", id, src, ok)
	}
	if got := c.Mounts(id); !slices.Equal(got, []string{"/"}) {
		t.Fatalf("Mounts(%q) = %v, want the copied root mount", id, got)
	}

	ident, ok := c.Identity(id, "/")
	if !ok || ident == 0 {
		t.Fatalf("Identity(%q, /) = (%d, %v), want a stamped identity", id, ident, ok)
	}
	view := mountViewOf(t, c, id, "/")
	if view.Identity != ident {
		t.Fatalf("Identity(%q, /) = %d but the snapshot view carries %d", id, ident, view.Identity)
	}
	if view.Generation != 1 {
		t.Fatalf("root mount generation = %d, want 1", view.Generation)
	}

	stats := c.Stats()
	if stats.Trees != 1 || stats.Mounts != 1 || stats.Attached != 0 || stats.Detached != 1 || stats.Released != 0 {
		t.Fatalf("Stats after Clone = %+v, want one detached tree with one mount", stats)
	}
}

func TestCloneRejectsBlankSourceWithoutLeavingTree(t *testing.T) {
	c := newCloneSet(t)
	if _, err := c.Clone("", impl.FlagAttachAllowed); !errors.Is(err, impl.ErrSourceGone) {
		t.Fatalf("Clone with a blank source error = %v, want ErrSourceGone", err)
	}
	if _, err := c.Clone("", 0); !errors.Is(err, impl.ErrSourceGone) {
		t.Fatalf("second Clone with a blank source error = %v, want ErrSourceGone", err)
	}

	stats := c.Stats()
	if stats.Trees != 0 || stats.Mounts != 0 || stats.Attached != 0 || stats.Released != 2 {
		t.Fatalf("Stats after rejected clones = %+v, want no live tree and two released trees", stats)
	}
	if got := c.Mounts("tree-1"); len(got) != 0 {
		t.Fatalf("Mounts of a tree id that was never issued = %v, want empty", got)
	}
}

func TestAddMountIsIdempotentAndOrdered(t *testing.T) {
	c := newCloneSet(t)
	id := cloneTree(t, c, "host:/srv")

	addMount(t, c, id, "/data")
	addMount(t, c, id, "/data")
	addMount(t, c, id, "/var/log")

	got := c.Mounts(id)
	if !slices.Equal(got, []string{"/", "/data", "/var/log"}) {
		t.Fatalf("Mounts = %v, want the root and the mounts in add order", got)
	}
	got[0] = "/tampered"
	if again := c.Mounts(id); again[0] != "/" {
		t.Fatalf("Mounts returned the internal slice: %v", again)
	}

	stats := c.Stats()
	if stats.Mounts != 3 {
		t.Fatalf("Stats.Mounts = %d, want 3 de-duplicated mounts", stats.Mounts)
	}
}

func TestQueriesOnUnknownTree(t *testing.T) {
	c := newCloneSet(t)
	if src, ok := c.Source("missing-tree"); ok || src != "" {
		t.Fatalf("Source(unknown) = (%q, %v), want an empty miss", src, ok)
	}
	if got := c.Mounts("missing-tree"); len(got) != 0 {
		t.Fatalf("Mounts(unknown) = %v, want empty", got)
	}
	if ident, ok := c.Identity("missing-tree", "/"); ok || ident != 0 {
		t.Fatalf("Identity(unknown) = (%d, %v), want a zero miss", ident, ok)
	}
	if err := c.Attach("missing-tree", "/mnt/isolated"); !errors.Is(err, impl.ErrTreeNotFound) {
		t.Fatalf("Attach(unknown) error = %v, want ErrTreeNotFound", err)
	}
	if err := c.Detach("missing-tree"); !errors.Is(err, impl.ErrTreeNotFound) {
		t.Fatalf("Detach(unknown) error = %v, want ErrTreeNotFound", err)
	}
	if err := c.AddMount("missing-tree", "/x"); !errors.Is(err, impl.ErrTreeNotFound) {
		t.Fatalf("AddMount(unknown) error = %v, want ErrTreeNotFound", err)
	}
	if err := c.RemoveMount("missing-tree", "/x"); !errors.Is(err, impl.ErrTreeNotFound) {
		t.Fatalf("RemoveMount(unknown) error = %v, want ErrTreeNotFound", err)
	}
}

func TestRemoveMountRejectsUnknownPath(t *testing.T) {
	c := newCloneSet(t)
	id := cloneTree(t, c, "host:/srv")
	addMount(t, c, id, "/data")

	if err := c.RemoveMount(id, "/absent"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("RemoveMount of an absent path error = %v, want ErrMountNotFound", err)
	}
	if got := c.Mounts(id); !slices.Equal(got, []string{"/", "/data"}) {
		t.Fatalf("Mounts after a rejected remove = %v, want both mounts intact", got)
	}
	if err := c.RemoveMount(id, "/data"); err != nil {
		t.Fatalf("RemoveMount of a mounted path failed: %v", err)
	}
	if got := c.Mounts(id); !slices.Equal(got, []string{"/"}) {
		t.Fatalf("Mounts after remove = %v, want only the root mount", got)
	}
	if stats := c.Stats(); stats.Mounts != 1 {
		t.Fatalf("Stats.Mounts after remove = %d, want 1", stats.Mounts)
	}
}

func TestAttachOnlyOnce(t *testing.T) {
	c := newCloneSet(t)
	id := cloneTree(t, c, "host:/srv")

	if err := c.Attach(id, "/srv/isolated"); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if stats := c.Stats(); stats.Attached != 1 || stats.Detached != 0 {
		t.Fatalf("Stats after Attach = %+v, want one attached tree", stats)
	}
	if err := c.Attach(id, "/srv/other"); !errors.Is(err, impl.ErrAlreadyAttached) {
		t.Fatalf("second Attach error = %v, want ErrAlreadyAttached", err)
	}
	if stats := c.Stats(); stats.Attached != 1 || stats.Detached != 0 {
		t.Fatalf("Stats after a rejected second Attach = %+v, want the attachment unchanged", stats)
	}
	if got := c.Mounts(id); !slices.Equal(got, []string{"/"}) {
		t.Fatalf("Mounts after Attach = %v, want the tree view unchanged", got)
	}
	if src, ok := c.Source(id); !ok || src != "host:/srv" {
		t.Fatalf("Source after Attach = (%q, %v), want host:/srv", src, ok)
	}
}

func TestDetachBeforeAttachRejected(t *testing.T) {
	c := newCloneSet(t)
	id := cloneTree(t, c, "host:/srv")

	if err := c.Detach(id); !errors.Is(err, impl.ErrNotDetached) {
		t.Fatalf("Detach of an unattached clone error = %v, want ErrNotDetached", err)
	}
	if stats := c.Stats(); stats.Attached != 0 || stats.Detached != 1 {
		t.Fatalf("Stats after rejected Detach = %+v, want the tree to stay detached", stats)
	}
	if got := c.Mounts(id); !slices.Equal(got, []string{"/"}) {
		t.Fatalf("Mounts after rejected Detach = %v, want the tree view unchanged", got)
	}
}

func TestDetachKeepsTreeMountsAndBlocksReattach(t *testing.T) {
	c := newCloneSet(t)
	id := cloneTree(t, c, "host:/srv")
	addMount(t, c, id, "/data")
	if err := c.Attach(id, "/srv/isolated"); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if err := c.Detach(id); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}

	if got := c.Mounts(id); !slices.Equal(got, []string{"/", "/data"}) {
		t.Fatalf("Mounts after Detach = %v, want the tree and mounts preserved", got)
	}
	if _, ok := c.Identity(id, "/data"); !ok {
		t.Fatal("Identity after Detach lost the mount identity")
	}
	if src, ok := c.Source(id); !ok || src != "host:/srv" {
		t.Fatalf("Source after Detach = (%q, %v), want host:/srv", src, ok)
	}
	if stats := c.Stats(); stats.Attached != 0 || stats.Detached != 1 {
		t.Fatalf("Stats after Detach = %+v, want the tree counted as detached", stats)
	}

	if err := c.Attach(id, "/srv/isolated"); !errors.Is(err, impl.ErrAlreadyAttached) {
		t.Fatalf("Attach after Detach error = %v, want ErrAlreadyAttached", err)
	}
	if err := c.Detach(id); !errors.Is(err, impl.ErrNotDetached) {
		t.Fatalf("second Detach error = %v, want ErrNotDetached", err)
	}
}

func TestMountIdentityAdvancesOnReAdd(t *testing.T) {
	c := newCloneSet(t)
	id := cloneTree(t, c, "host:/srv")
	addMount(t, c, id, "/opt")

	first, ok := c.Identity(id, "/opt")
	if !ok || first == 0 {
		t.Fatalf("Identity(%q, /opt) = (%d, %v), want a stamped identity", id, first, ok)
	}
	if view := mountViewOf(t, c, id, "/opt"); view.Generation != 1 {
		t.Fatalf("first /opt generation = %d, want 1", view.Generation)
	}

	if err := c.RemoveMount(id, "/opt"); err != nil {
		t.Fatalf("RemoveMount failed: %v", err)
	}
	addMount(t, c, id, "/opt")

	second, ok := c.Identity(id, "/opt")
	if !ok || second == 0 {
		t.Fatalf("Identity after re-add = (%d, %v), want a stamped identity", second, ok)
	}
	if second == first {
		t.Fatalf("re-added mount reused identity %d", first)
	}
	view := mountViewOf(t, c, id, "/opt")
	if view.Generation != 2 {
		t.Fatalf("re-added /opt generation = %d, want 2", view.Generation)
	}
	if view.Identity != second {
		t.Fatalf("re-added view identity = %d but Identity reports %d", view.Identity, second)
	}
}

func TestAttachDeniedWithoutFlag(t *testing.T) {
	c := newCloneSet(t)
	id, err := c.Clone("host:/srv", 0)
	if err != nil {
		t.Fatalf("Clone failed: %v", err)
	}
	addMount(t, c, id, "/data")

	if got := c.Mounts(id); !slices.Equal(got, []string{"/", "/data"}) {
		t.Fatalf("Mounts on a clone without the attach flag = %v, want its local view", got)
	}
	if _, ok := c.Identity(id, "/data"); !ok {
		t.Fatal("Identity on a clone without the attach flag failed")
	}
	if err := c.Attach(id, "/srv/isolated"); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("Attach without the flag error = %v, want ErrPermissionDenied", err)
	}
	if err := c.Attach(id, "/srv/other"); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("second Attach without the flag error = %v, want ErrPermissionDenied", err)
	}
	if stats := c.Stats(); stats.Attached != 0 || stats.Detached != 1 {
		t.Fatalf("Stats after denied attaches = %+v, want no attachment", stats)
	}
	if err := c.Detach(id); !errors.Is(err, impl.ErrNotDetached) {
		t.Fatalf("Detach after denied attaches error = %v, want ErrNotDetached", err)
	}
	if got := c.Mounts(id); !slices.Equal(got, []string{"/", "/data"}) {
		t.Fatalf("Mounts after denied attaches = %v, want the local view intact", got)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newCloneSet(t)
	id := cloneTree(t, c, "host:/srv")
	addMount(t, c, id, "/data")
	addMount(t, c, id, "/var/log")
	if err := c.RemoveMount(id, "/var/log"); err != nil {
		t.Fatalf("RemoveMount failed: %v", err)
	}
	addMount(t, c, id, "/var/log")

	before, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(before.Trees) != 1 {
		t.Fatalf("snapshot holds %d trees, want 1", len(before.Trees))
	}

	restored := newCloneSet(t)
	if err := restored.Restore(before); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Mounts(id); !slices.Equal(got, []string{"/", "/data", "/var/log"}) {
		t.Fatalf("restored Mounts = %v, want the saved order", got)
	}
	if src, ok := restored.Source(id); !ok || src != "host:/srv" {
		t.Fatalf("restored Source = (%q, %v), want host:/srv", src, ok)
	}

	wantID, ok := c.Identity(id, "/var/log")
	if !ok {
		t.Fatal("original tree lost the /var/log identity")
	}
	gotID, ok := restored.Identity(id, "/var/log")
	if !ok || gotID != wantID {
		t.Fatalf("restored identity = (%d, %v), want %d", gotID, ok, wantID)
	}
	if view := mountViewOf(t, restored, id, "/var/log"); view.Generation != 2 {
		t.Fatalf("restored /var/log generation = %d, want the saved generation 2", view.Generation)
	}
	if got, want := restored.Stats(), c.Stats(); got != want {
		t.Fatalf("restored Stats = %+v, want %+v", got, want)
	}
}

func TestAttachedSnapshotCannotBeRestored(t *testing.T) {
	c := newCloneSet(t)
	id := cloneTree(t, c, "host:/srv")
	if err := c.Attach(id, "/srv/isolated"); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	snap, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot of an attached tree failed: %v", err)
	}
	if len(snap.Trees) != 1 || !snap.Trees[0].Attached {
		t.Fatalf("snapshot lost the attach marker: %+v", snap.Trees)
	}

	target := newCloneSet(t)
	keep := cloneTree(t, target, "other:/keep")
	addMount(t, target, keep, "/keep")
	if err := target.Restore(snap); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an attached snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if src, ok := target.Source(keep); !ok || src != "other:/keep" {
		t.Fatalf("state after a rejected Restore = (%q, %v), want the original tree kept", src, ok)
	}
	if got := target.Mounts(keep); !slices.Equal(got, []string{"/", "/keep"}) {
		t.Fatalf("mounts after a rejected Restore = %v, want the original view kept", got)
	}
}

func TestRestoreIsIdempotentAndKeepsStateOnReject(t *testing.T) {
	source := newCloneSet(t)
	id := cloneTree(t, source, "host:/srv")
	addMount(t, source, id, "/data")
	snap, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	c := newCloneSet(t)
	if err := c.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	firstMounts := c.Mounts(id)
	firstStats := c.Stats()

	if err := c.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if got := c.Mounts(id); !slices.Equal(got, firstMounts) {
		t.Fatalf("Mounts after repeated Restore = %v, want %v", got, firstMounts)
	}
	if got := c.Stats(); got != firstStats {
		t.Fatalf("Stats after repeated Restore = %+v, want %+v", got, firstStats)
	}

	bad := impl.Snapshot{Trees: []impl.TreeSnapshot{{
		ID:       "tree-bad",
		Source:   "host:/srv",
		Attached: true,
	}}}
	if err := c.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a rejected snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if got := c.Mounts(id); !slices.Equal(got, firstMounts) {
		t.Fatalf("Mounts after a rejected Restore = %v, want %v", got, firstMounts)
	}
	if got := c.Stats(); got != firstStats {
		t.Fatalf("Stats after a rejected Restore = %+v, want %+v", got, firstStats)
	}
}

func TestConcurrentAttachHasSingleWinner(t *testing.T) {
	c := newCloneSet(t)
	id := cloneTree(t, c, "host:/srv")

	const attempts = 8
	start := make(chan struct{})
	results := make([]error, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = c.Attach(id, fmt.Sprintf("/srv/target-%d", i))
		}(i)
	}
	close(start)
	wg.Wait()

	winners := 0
	for i, err := range results {
		if err == nil {
			winners++
			continue
		}
		if !errors.Is(err, impl.ErrAlreadyAttached) {
			t.Fatalf("attach attempt %d error = %v, want nil or ErrAlreadyAttached", i, err)
		}
	}
	if winners != 1 {
		t.Fatalf("%d concurrent attach attempts succeeded, want exactly 1", winners)
	}
	if stats := c.Stats(); stats.Attached != 1 || stats.Detached != 0 {
		t.Fatalf("Stats after concurrent attaches = %+v, want one attached tree", stats)
	}
	if got := c.Mounts(id); !slices.Equal(got, []string{"/"}) {
		t.Fatalf("Mounts after concurrent attaches = %v, want the tree view unchanged", got)
	}
	if err := c.Detach(id); err != nil {
		t.Fatalf("Detach after concurrent attaches failed: %v", err)
	}
	if err := c.Attach(id, "/srv/target-0"); !errors.Is(err, impl.ErrAlreadyAttached) {
		t.Fatalf("Attach after the winning attachment was detached error = %v, want ErrAlreadyAttached", err)
	}
}

func TestStatsAcrossMultipleClones(t *testing.T) {
	c := newCloneSet(t)
	a := cloneTree(t, c, "host:/srv-a")
	b := cloneTree(t, c, "host:/srv-b")
	if a == b {
		t.Fatalf("two clones share the tree id %q", a)
	}
	addMount(t, c, a, "/data")
	addMount(t, c, a, "/data")
	addMount(t, c, b, "/cache")

	stats := c.Stats()
	if stats.Trees != 2 || stats.Mounts != 4 || stats.Attached != 0 || stats.Detached != 2 || stats.Released != 0 {
		t.Fatalf("Stats after two clones = %+v, want two detached trees with four mounts", stats)
	}
	if err := c.Attach(a, "/srv/a-isolated"); err != nil {
		t.Fatalf("Attach failed: %v", err)
	}
	if stats := c.Stats(); stats.Attached != 1 || stats.Detached != 1 {
		t.Fatalf("Stats after attaching one clone = %+v, want one attached and one detached", stats)
	}
	if err := c.RemoveMount(b, "/cache"); err != nil {
		t.Fatalf("RemoveMount failed: %v", err)
	}
	if stats := c.Stats(); stats.Mounts != 3 {
		t.Fatalf("Stats.Mounts after removing one mount = %d, want 3", stats.Mounts)
	}
	if err := c.Detach(a); err != nil {
		t.Fatalf("Detach failed: %v", err)
	}
	if stats := c.Stats(); stats.Attached != 0 || stats.Detached != 2 {
		t.Fatalf("Stats after Detach = %+v, want two detached trees", stats)
	}
}
