package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-01"
)

func newBudget(t *testing.T, maxDepth int) *impl.DelegationDepthBudget {
	t.Helper()
	d := impl.NewDelegationDepthBudget(maxDepth)
	if d == nil {
		t.Fatal("NewDelegationDepthBudget returned nil")
	}
	return d
}

func mustCreate(t *testing.T, d *impl.DelegationDepthBudget, parent, name string) string {
	t.Helper()
	path, err := d.CreatePath(parent, name)
	if err != nil {
		t.Fatalf("CreatePath(%q, %q) failed: %v", parent, name, err)
	}
	return path
}

func cloneSnapshot(s impl.Snapshot) impl.Snapshot {
	out := impl.Snapshot{MaxDepth: s.MaxDepth, Nodes: make([]impl.NodeState, len(s.Nodes))}
	copy(out.Nodes, s.Nodes)
	return out
}

func findState(t *testing.T, s impl.Snapshot, path string) *impl.NodeState {
	t.Helper()
	for i := range s.Nodes {
		if s.Nodes[i].Path == path {
			return &s.Nodes[i]
		}
	}
	t.Fatalf("snapshot has no node %q", path)
	return nil
}

func TestRootAndCreatePathView(t *testing.T) {
	d := newBudget(t, 3)

	root, err := d.GetNode("/")
	if err != nil {
		t.Fatalf("GetNode(/) failed: %v", err)
	}
	if root.Path != "/" || root.Name != "/" || root.Parent != "" || root.Depth != 0 {
		t.Fatalf("root view = %+v, want root path with depth 0 and no parent", root)
	}
	if root.Delegated || root.ReadOnly {
		t.Fatalf("root flags = delegated %v read-only %v, want false false", root.Delegated, root.ReadOnly)
	}

	stats := d.Stats()
	if stats.MaxDepth != 3 || stats.Nodes != 1 || stats.ReadOnly != 0 || stats.Delegated != 0 {
		t.Fatalf("initial Stats = %+v, want limit 3 with one writable node", stats)
	}

	path := mustCreate(t, d, "/", "sandbox")
	if path != "/sandbox" {
		t.Fatalf("CreatePath returned %q, want /sandbox", path)
	}
	view, err := d.GetNode("/sandbox")
	if err != nil {
		t.Fatalf("GetNode(/sandbox) failed: %v", err)
	}
	if view.Name != "sandbox" || view.Parent != "/" || view.Depth != 1 {
		t.Fatalf("sandbox view = %+v, want name sandbox with parent / and depth 1", view)
	}
	if view.Delegated || view.ReadOnly || view.LimitKey != "" {
		t.Fatalf("fresh node view = %+v, want no delegation, no read-only and no limit", view)
	}

	if stats = d.Stats(); stats.Nodes != 2 {
		t.Fatalf("Stats.Nodes = %d, want 2", stats.Nodes)
	}
}

func TestNestedCreateAccumulatesDepth(t *testing.T) {
	d := newBudget(t, 4)
	levels := []struct {
		parent string
		name   string
		path   string
		depth  int
	}{
		{"/", "a", "/a", 1},
		{"/a", "b", "/a/b", 2},
		{"/a/b", "c", "/a/b/c", 3},
		{"/a/b/c", "d", "/a/b/c/d", 4},
	}
	for _, level := range levels {
		if got := mustCreate(t, d, level.parent, level.name); got != level.path {
			t.Fatalf("CreatePath(%q, %q) = %q, want %q", level.parent, level.name, got, level.path)
		}
		depth, ok := d.Depth(level.path)
		if !ok || depth != level.depth {
			t.Fatalf("Depth(%q) = %d, %v; want %d, true", level.path, depth, ok, level.depth)
		}
		view, err := d.GetNode(level.path)
		if err != nil {
			t.Fatalf("GetNode(%q) failed: %v", level.path, err)
		}
		if view.Depth != level.depth {
			t.Fatalf("GetNode(%q).Depth = %d, want %d", level.path, view.Depth, level.depth)
		}
	}
	if stats := d.Stats(); stats.Nodes != 5 {
		t.Fatalf("Stats.Nodes = %d, want 5 including the root", stats.Nodes)
	}
}

func TestCreateRejectsInvalidPaths(t *testing.T) {
	d := newBudget(t, 3)
	cases := []struct {
		parent string
		name   string
	}{
		{"", "a"},
		{"a", "b"},
		{"/", ""},
		{"/", "a/b"},
		{"//", "a"},
		{"/a/", "b"},
		{"/", ".."},
	}
	for _, c := range cases {
		if _, err := d.CreatePath(c.parent, c.name); !errors.Is(err, impl.ErrInvalidPath) {
			t.Fatalf("CreatePath(%q, %q) error = %v, want ErrInvalidPath", c.parent, c.name, err)
		}
	}
	mustCreate(t, d, "/", "a")
	if err := d.SetLimit("/a", "", "1"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("SetLimit with empty key error = %v, want ErrInvalidPath", err)
	}
	if err := d.Delegate("/a", ""); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("Delegate with empty owner error = %v, want ErrInvalidPath", err)
	}
	if _, err := d.RemovePath("a"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("RemovePath(a) error = %v, want ErrInvalidPath", err)
	}
	if _, err := d.GetNode("relative"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("GetNode(relative) error = %v, want ErrInvalidPath", err)
	}
}

func TestCreateDepthExceededLeavesNoNode(t *testing.T) {
	d := newBudget(t, 2)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")
	before := d.Stats().Nodes
	if before != 3 {
		t.Fatalf("Stats.Nodes before = %d, want 3", before)
	}

	if _, err := d.CreatePath("/a/b", "c"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("CreatePath at depth 3 error = %v, want ErrDepthExceeded", err)
	}
	if got := d.Stats().Nodes; got != before {
		t.Fatalf("Stats.Nodes after rejected create = %d, want %d", got, before)
	}
	if children := d.Children("/a/b"); len(children) != 0 {
		t.Fatalf("Children(/a/b) = %v, want empty after rejected create", children)
	}
	if _, ok := d.Depth("/a/b/c"); ok {
		t.Fatal("Depth(/a/b/c) reports the rejected node as present")
	}
	if _, err := d.GetNode("/a/b/c"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("GetNode(/a/b/c) error = %v, want ErrNodeNotFound", err)
	}
	if _, err := d.CreatePath("/a/b", "d"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("second CreatePath at depth 3 error = %v, want ErrDepthExceeded", err)
	}
	if children := d.Children("/a/b"); len(children) != 0 {
		t.Fatalf("Children(/a/b) = %v, want still empty", children)
	}
}

func TestCreateDuplicateAndMissingParent(t *testing.T) {
	d := newBudget(t, 3)
	mustCreate(t, d, "/", "a")
	if _, err := d.CreatePath("/", "a"); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("duplicate CreatePath error = %v, want ErrDuplicateNode", err)
	}
	if _, err := d.CreatePath("/ghost", "x"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("CreatePath under missing parent error = %v, want ErrNodeNotFound", err)
	}
	if _, err := d.GetNode("/ghost"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("GetNode(/ghost) error = %v, want ErrNodeNotFound", err)
	}
	mustCreate(t, d, "/a", "b")
	if _, err := d.CreatePath("/a", "b"); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("duplicate child error = %v, want ErrDuplicateNode", err)
	}
	if stats := d.Stats(); stats.Nodes != 3 {
		t.Fatalf("Stats.Nodes = %d, want 3", stats.Nodes)
	}
}

func TestChildrenSortedAndUnknownQueries(t *testing.T) {
	d := newBudget(t, 3)
	mustCreate(t, d, "/", "c")
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/", "b")

	if got, want := d.Children("/"), []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Children(/) = %v, want %v", got, want)
	}
	if got := d.Children("/a"); len(got) != 0 {
		t.Fatalf("Children(/a) = %v, want empty", got)
	}
	if got := d.Children("/missing"); len(got) != 0 {
		t.Fatalf("Children(/missing) = %v, want empty", got)
	}
	if _, ok := d.Depth("/missing"); ok {
		t.Fatal("Depth(/missing) reports a missing node")
	}
	if _, err := d.GetNode("/missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("GetNode(/missing) error = %v, want ErrNodeNotFound", err)
	}
	if depth, ok := d.Depth("/"); !ok || depth != 0 {
		t.Fatalf("Depth(/) = %d, %v; want 0, true", depth, ok)
	}
}

func TestRemoveLeafReclaimsChainLength(t *testing.T) {
	d := newBudget(t, 4)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")
	mustCreate(t, d, "/a/b", "c")
	before := d.Stats().Nodes

	reclaimed, err := d.RemovePath("/a/b/c")
	if err != nil {
		t.Fatalf("RemovePath(/a/b/c) failed: %v", err)
	}
	if reclaimed != 4 {
		t.Fatalf("RemovePath(/a/b/c) reclaimed %d, want 4", reclaimed)
	}
	if got := d.Stats().Nodes; got != before-1 {
		t.Fatalf("Stats.Nodes = %d, want %d", got, before-1)
	}
	if _, err := d.GetNode("/a/b/c"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("GetNode(/a/b/c) error = %v, want ErrNodeNotFound", err)
	}
	if children := d.Children("/a/b"); len(children) != 0 {
		t.Fatalf("Children(/a/b) = %v, want empty", children)
	}
	if depth, ok := d.Depth("/a/b"); !ok || depth != 2 {
		t.Fatalf("Depth(/a/b) = %d, %v; want 2, true", depth, ok)
	}
	if depth, ok := d.Depth("/a"); !ok || depth != 1 {
		t.Fatalf("Depth(/a) = %d, %v; want 1, true", depth, ok)
	}
}

func TestRemoveMissingAndRepeatedIsIdempotent(t *testing.T) {
	d := newBudget(t, 4)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")
	before := d.Stats().Nodes

	first, err := d.RemovePath("/a/b")
	if err != nil {
		t.Fatalf("first RemovePath(/a/b) failed: %v", err)
	}
	if first != 3 {
		t.Fatalf("first RemovePath(/a/b) reclaimed %d, want 3", first)
	}
	afterNodes := d.Stats().Nodes
	parentDepth, ok := d.Depth("/a")
	if !ok || parentDepth != 1 {
		t.Fatalf("Depth(/a) = %d, %v; want 1, true", parentDepth, ok)
	}

	second, err := d.RemovePath("/a/b")
	if err != nil {
		t.Fatalf("second RemovePath(/a/b) failed: %v", err)
	}
	if second != 0 {
		t.Fatalf("second RemovePath(/a/b) reclaimed %d, want 0", second)
	}
	if got := d.Stats().Nodes; got != afterNodes {
		t.Fatalf("Stats.Nodes after repeat remove = %d, want %d", got, afterNodes)
	}
	if got, ok := d.Depth("/a"); !ok || got != parentDepth {
		t.Fatalf("Depth(/a) after repeat remove = %d, %v; want %d, true", got, ok, parentDepth)
	}
	if _, err := d.RemovePath("/never"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("RemovePath(/never) error = %v, want ErrNodeNotFound", err)
	}
	if got := d.Stats().Nodes; got != before-1 {
		t.Fatalf("Stats.Nodes = %d, want %d", got, before-1)
	}
}

func TestRemoveRootAndInvalidPath(t *testing.T) {
	d := newBudget(t, 2)
	mustCreate(t, d, "/", "a")
	before := d.Stats().Nodes

	for _, path := range []string{"/", "", "a/b", "/a/"} {
		if _, err := d.RemovePath(path); !errors.Is(err, impl.ErrInvalidPath) {
			t.Fatalf("RemovePath(%q) error = %v, want ErrInvalidPath", path, err)
		}
	}
	if got := d.Stats().Nodes; got != before {
		t.Fatalf("Stats.Nodes = %d, want %d", got, before)
	}
	if _, err := d.GetNode("/"); err != nil {
		t.Fatalf("root disappeared after rejected removals: %v", err)
	}
}

func TestDelegateOwnerRules(t *testing.T) {
	d := newBudget(t, 3)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")

	if err := d.Delegate("/a", "owner-1"); err != nil {
		t.Fatalf("Delegate(/a, owner-1) failed: %v", err)
	}
	view, err := d.GetNode("/a")
	if err != nil {
		t.Fatalf("GetNode(/a) failed: %v", err)
	}
	if !view.Delegated || view.Owner != "owner-1" {
		t.Fatalf("delegated view = %+v, want delegated true with owner-1", view)
	}
	if err := d.Delegate("/a", "owner-1"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("repeat Delegate error = %v, want ErrNotDelegated", err)
	}
	if err := d.Delegate("/a", "owner-2"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("conflicting Delegate error = %v, want ErrOwnerMismatch", err)
	}
	if err := d.Delegate("/missing", "owner-1"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Delegate on missing node error = %v, want ErrNodeNotFound", err)
	}
	if err := d.Delegate("/", "owner-1"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("Delegate on root error = %v, want ErrInvalidPath", err)
	}
	if err := d.Delegate("/a", ""); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("Delegate with empty owner error = %v, want ErrInvalidPath", err)
	}
	child, err := d.GetNode("/a/b")
	if err != nil {
		t.Fatalf("GetNode(/a/b) failed: %v", err)
	}
	if child.Delegated {
		t.Fatal("delegating /a also marked its child as delegated")
	}
	if stats := d.Stats(); stats.Delegated != 1 {
		t.Fatalf("Stats.Delegated = %d, want 1", stats.Delegated)
	}
}

func TestRevokeReadOnlyBlocksWrites(t *testing.T) {
	d := newBudget(t, 4)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")
	if err := d.Delegate("/a", "owner-1"); err != nil {
		t.Fatalf("Delegate(/a, owner-1) failed: %v", err)
	}
	if err := d.Revoke("/a"); err != nil {
		t.Fatalf("Revoke(/a) failed: %v", err)
	}

	view, err := d.GetNode("/a")
	if err != nil {
		t.Fatalf("GetNode(/a) after Revoke failed: %v", err)
	}
	if !view.ReadOnly {
		t.Fatalf("revoked view = %+v, want read-only true", view)
	}
	if view.Delegated {
		t.Fatalf("revoked view = %+v, want delegation cleared", view)
	}
	if depth, ok := d.Depth("/a"); !ok || depth != 1 {
		t.Fatalf("Depth(/a) after Revoke = %d, %v; want 1, true", depth, ok)
	}
	if err := d.SetLimit("/a", "cpu.max", "5000"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("SetLimit after Revoke error = %v, want ErrReadOnly", err)
	}
	if _, err := d.CreatePath("/a", "c"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("CreatePath after Revoke error = %v, want ErrReadOnly", err)
	}
	if err := d.Delegate("/a", "owner-2"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("Delegate after Revoke error = %v, want ErrReadOnly", err)
	}
	if _, err := d.RemovePath("/a"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("RemovePath after Revoke error = %v, want ErrReadOnly", err)
	}
	if err := d.Revoke("/a"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("repeat Revoke error = %v, want ErrNotDelegated", err)
	}
	if err := d.Revoke("/missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Revoke on missing node error = %v, want ErrNodeNotFound", err)
	}
}

func TestSetLimitStoresAndValidates(t *testing.T) {
	d := newBudget(t, 3)
	mustCreate(t, d, "/", "a")

	if err := d.SetLimit("/a", "cpu.max", "80000"); err != nil {
		t.Fatalf("SetLimit(/a, cpu.max) failed: %v", err)
	}
	view, err := d.GetNode("/a")
	if err != nil {
		t.Fatalf("GetNode(/a) failed: %v", err)
	}
	if view.LimitKey != "cpu.max" || view.LimitValue != "80000" {
		t.Fatalf("limit = %q=%q, want cpu.max=80000", view.LimitKey, view.LimitValue)
	}
	if err := d.SetLimit("/a", "memory.max", "1024"); err != nil {
		t.Fatalf("SetLimit(/a, memory.max) failed: %v", err)
	}
	view, err = d.GetNode("/a")
	if err != nil {
		t.Fatalf("second GetNode(/a) failed: %v", err)
	}
	if view.LimitKey != "memory.max" || view.LimitValue != "1024" {
		t.Fatalf("limit = %q=%q, want memory.max=1024", view.LimitKey, view.LimitValue)
	}
	if err := d.SetLimit("/missing", "k", "v"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("SetLimit on missing node error = %v, want ErrNodeNotFound", err)
	}
	if err := d.SetLimit("/a", "", "v"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("SetLimit with empty key error = %v, want ErrInvalidPath", err)
	}
	if err := d.SetLimit("/a", "k", ""); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("SetLimit with empty value error = %v, want ErrInvalidPath", err)
	}
}

func TestConcurrentCreateIsAtomic(t *testing.T) {
	d := newBudget(t, 1)
	const workers = 8
	start := make(chan struct{})
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			<-start
			_, err := d.CreatePath("/", "same")
			errs[idx] = err
		}(i)
	}
	close(start)
	wg.Wait()

	accepted, rejected := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrDuplicateNode):
			rejected++
		}
	}
	if accepted != 1 || rejected != workers-1 {
		t.Fatalf("accepted %d, duplicate-rejected %d; want 1 and %d", accepted, rejected, workers-1)
	}
	if got := d.Stats().Nodes; got != 2 {
		t.Fatalf("Stats.Nodes = %d, want 2", got)
	}
	if got, want := d.Children("/"), []string{"same"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Children(/) = %v, want %v", got, want)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	d := newBudget(t, 4)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")
	mustCreate(t, d, "/a/b", "c")
	mustCreate(t, d, "/", "x")
	if err := d.Delegate("/a", "team-a"); err != nil {
		t.Fatalf("Delegate(/a) failed: %v", err)
	}
	if err := d.SetLimit("/a", "memory.max", "128"); err != nil {
		t.Fatalf("SetLimit(/a) failed: %v", err)
	}
	if err := d.Delegate("/x", "team-x"); err != nil {
		t.Fatalf("Delegate(/x) failed: %v", err)
	}
	if err := d.SetLimit("/x", "cpu.max", "9"); err != nil {
		t.Fatalf("SetLimit(/x) failed: %v", err)
	}
	if err := d.Revoke("/x"); err != nil {
		t.Fatalf("Revoke(/x) failed: %v", err)
	}

	snap, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.MaxDepth != 4 || len(snap.Nodes) != 5 {
		t.Fatalf("snapshot = maxDepth %d with %d nodes, want 4 and 5", snap.MaxDepth, len(snap.Nodes))
	}
	again, err := d.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot failed: %v", err)
	}
	if !reflect.DeepEqual(snap, again) {
		t.Fatal("Snapshot is not deterministic across identical calls")
	}

	mustCreate(t, d, "/a/b/c", "d")
	if err := d.Revoke("/a"); err != nil {
		t.Fatalf("Revoke(/a) after snapshot failed: %v", err)
	}

	if err := d.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stats := d.Stats()
	if stats.MaxDepth != 4 || stats.Nodes != 5 || stats.ReadOnly != 1 || stats.Delegated != 1 {
		t.Fatalf("Stats after Restore = %+v, want limit 4, 5 nodes, 1 read-only, 1 delegated", stats)
	}
	if _, err := d.GetNode("/a/b/c/d"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("GetNode(/a/b/c/d) error = %v, want ErrNodeNotFound after restore", err)
	}
	a, err := d.GetNode("/a")
	if err != nil {
		t.Fatalf("GetNode(/a) after Restore failed: %v", err)
	}
	if !a.Delegated || a.Owner != "team-a" || a.ReadOnly {
		t.Fatalf("restored /a = %+v, want delegated to team-a and writable", a)
	}
	if a.LimitKey != "memory.max" || a.LimitValue != "128" {
		t.Fatalf("restored /a limit = %q=%q, want memory.max=128", a.LimitKey, a.LimitValue)
	}
	bc, err := d.GetNode("/a/b/c")
	if err != nil {
		t.Fatalf("GetNode(/a/b/c) after Restore failed: %v", err)
	}
	if bc.Depth != 3 || bc.Parent != "/a/b" {
		t.Fatalf("restored /a/b/c = %+v, want parent /a/b at depth 3", bc)
	}
	x, err := d.GetNode("/x")
	if err != nil {
		t.Fatalf("GetNode(/x) after Restore failed: %v", err)
	}
	if !x.ReadOnly || x.Delegated {
		t.Fatalf("restored /x = %+v, want read-only with delegation cleared", x)
	}
	if x.LimitKey != "cpu.max" || x.LimitValue != "9" {
		t.Fatalf("restored /x limit = %q=%q, want cpu.max=9", x.LimitKey, x.LimitValue)
	}
	if got, want := d.Children("/a/b"), []string{"c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Children(/a/b) = %v, want %v", got, want)
	}
	if depth, ok := d.Depth("/x"); !ok || depth != 1 {
		t.Fatalf("Depth(/x) = %d, %v; want 1, true", depth, ok)
	}
	if err := d.Restore(snap); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
}

func TestRestoreRejectsInconsistentSnapshot(t *testing.T) {
	d := newBudget(t, 4)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")
	snap, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	before := d.Stats()

	badDepth := cloneSnapshot(snap)
	findState(t, badDepth, "/a/b").Depth = 9
	if err := d.Restore(badDepth); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with wrong depth error = %v, want ErrInvalidSnapshot", err)
	}
	if got := d.Stats(); got != before {
		t.Fatalf("Stats after rejected depth = %+v, want %+v", got, before)
	}
	if depth, ok := d.Depth("/a/b"); !ok || depth != 2 {
		t.Fatalf("Depth(/a/b) after rejected depth = %d, %v; want 2, true", depth, ok)
	}

	badParent := cloneSnapshot(snap)
	findState(t, badParent, "/a/b").Parent = "/ghost"
	if err := d.Restore(badParent); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with missing parent error = %v, want ErrInvalidSnapshot", err)
	}

	duplicate := cloneSnapshot(snap)
	duplicate.Nodes = append(duplicate.Nodes, duplicate.Nodes[len(duplicate.Nodes)-1])
	if err := d.Restore(duplicate); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with duplicate node error = %v, want ErrInvalidSnapshot", err)
	}

	badRoot := cloneSnapshot(snap)
	findState(t, badRoot, "/").Depth = 1
	if err := d.Restore(badRoot); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with bad root error = %v, want ErrInvalidSnapshot", err)
	}

	delegatedNoOwner := cloneSnapshot(snap)
	state := findState(t, delegatedNoOwner, "/a")
	state.Delegated = true
	state.Owner = ""
	if err := d.Restore(delegatedNoOwner); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with delegated node without owner error = %v, want ErrInvalidSnapshot", err)
	}

	badMax := cloneSnapshot(snap)
	badMax.MaxDepth = 99
	if err := d.Restore(badMax); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with different max depth error = %v, want ErrInvalidSnapshot", err)
	}

	if got := d.Stats(); got != before {
		t.Fatalf("Stats after all rejected restores = %+v, want %+v", got, before)
	}
	if _, err := d.GetNode("/a/b"); err != nil {
		t.Fatalf("state changed after rejected restores: %v", err)
	}
}
