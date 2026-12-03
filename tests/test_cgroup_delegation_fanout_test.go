package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-02"
)

func newTally(t *testing.T, maxDescendants int) *impl.DelegationFanoutTally {
	t.Helper()
	d := impl.NewDelegationFanoutTally(maxDescendants)
	if d == nil {
		t.Fatal("NewDelegationFanoutTally returned nil")
	}
	return d
}

func mustCreate(t *testing.T, d *impl.DelegationFanoutTally, parent, name string) string {
	t.Helper()
	path, err := d.CreatePath(parent, name)
	if err != nil {
		t.Fatalf("CreatePath(%q, %q) failed: %v", parent, name, err)
	}
	return path
}

func mustDescendants(t *testing.T, d *impl.DelegationFanoutTally, path string) int {
	t.Helper()
	n, ok := d.Descendants(path)
	if !ok {
		t.Fatalf("Descendants(%q) reports no node", path)
	}
	return n
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestCreatePathBuildsChain(t *testing.T) {
	d := newTally(t, 8)
	if path := mustCreate(t, d, "/", "a"); path != "/a" {
		t.Fatalf("CreatePath(/, a) = %q, want /a", path)
	}
	if path := mustCreate(t, d, "/a", "b"); path != "/a/b" {
		t.Fatalf("CreatePath(/a, b) = %q, want /a/b", path)
	}
	if path := mustCreate(t, d, "/a/b", "c"); path != "/a/b/c" {
		t.Fatalf("CreatePath(/a/b, c) = %q, want /a/b/c", path)
	}
	mustCreate(t, d, "/", "z")
	mustCreate(t, d, "/", "m")

	view, err := d.GetNode("/a/b/c")
	if err != nil {
		t.Fatalf("GetNode(/a/b/c) failed: %v", err)
	}
	if view.Path != "/a/b/c" || view.Name != "c" || view.Parent != "/a/b" {
		t.Fatalf("GetNode(/a/b/c) = %+v, want path /a/b/c named c under /a/b", view)
	}
	if view.Descendants != 0 {
		t.Fatalf("Descendants on the leaf = %d, want 0", view.Descendants)
	}
	if got := mustDescendants(t, d, "/"); got != 5 {
		t.Fatalf("Descendants(/) = %d, want 5", got)
	}
	if got := mustDescendants(t, d, "/a"); got != 2 {
		t.Fatalf("Descendants(/a) = %d, want 2", got)
	}
	if got := mustDescendants(t, d, "/a/b"); got != 1 {
		t.Fatalf("Descendants(/a/b) = %d, want 1", got)
	}
	if kids := d.Children("/"); !sameStrings(kids, []string{"a", "m", "z"}) {
		t.Fatalf("Children(/) = %v, want [a m z]", kids)
	}
	if kids := d.Children("/a"); !sameStrings(kids, []string{"b"}) {
		t.Fatalf("Children(/a) = %v, want [b]", kids)
	}
	if kids := d.Children("/a/b/c"); len(kids) != 0 {
		t.Fatalf("Children on a leaf = %v, want none", kids)
	}
	stats := d.Stats()
	if stats.Nodes != 6 || stats.Descendants != 5 {
		t.Fatalf("Stats = %+v, want 6 nodes with 5 descendants below the root", stats)
	}
}

func TestCreatePathRejectsInvalidPathAndParent(t *testing.T) {
	d := newTally(t, 8)
	cases := [][2]string{
		{"", "a"},
		{"/", ""},
		{"/", "a/b"},
		{"/", "."},
		{"/", ".."},
		{"relative", "a"},
		{"/a//b", "c"},
		{"/", "/"},
	}
	for _, c := range cases {
		if _, err := d.CreatePath(c[0], c[1]); !errors.Is(err, impl.ErrInvalidPath) {
			t.Fatalf("CreatePath(%q, %q) error = %v, want ErrInvalidPath", c[0], c[1], err)
		}
	}
	if _, err := d.CreatePath("/missing", "x"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("CreatePath under a missing parent error = %v, want ErrNodeNotFound", err)
	}
	if stats := d.Stats(); stats.Nodes != 1 {
		t.Fatalf("Stats after rejected creates = %+v, want only the root", stats)
	}
	if _, ok := d.Descendants("/missing"); ok {
		t.Fatal("Descendants on a missing path reports a node")
	}
}

func TestCreatePathRejectsDuplicateNode(t *testing.T) {
	d := newTally(t, 8)
	mustCreate(t, d, "/", "a")
	if _, err := d.CreatePath("/", "a"); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("duplicate CreatePath error = %v, want ErrDuplicateNode", err)
	}
	mustCreate(t, d, "/a", "b")
	if _, err := d.CreatePath("/a", "b"); !errors.Is(err, impl.ErrDuplicateNode) {
		t.Fatalf("duplicate nested CreatePath error = %v, want ErrDuplicateNode", err)
	}
	if stats := d.Stats(); stats.Nodes != 3 {
		t.Fatalf("Stats after duplicate creates = %+v, want 3 nodes", stats)
	}
	if got := mustDescendants(t, d, "/"); got != 2 {
		t.Fatalf("Descendants(/) = %d, want 2", got)
	}
}

func TestCreatePathRespectsGlobalLimit(t *testing.T) {
	d := newTally(t, 2)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/", "b")
	if _, err := d.CreatePath("/", "c"); !errors.Is(err, impl.ErrDescendantsExceeded) {
		t.Fatalf("CreatePath past the limit error = %v, want ErrDescendantsExceeded", err)
	}
	if _, err := d.CreatePath("/a", "x"); !errors.Is(err, impl.ErrDescendantsExceeded) {
		t.Fatalf("CreatePath that would push the root past the limit error = %v, want ErrDescendantsExceeded", err)
	}
	if _, err := d.GetNode("/c"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("rejected CreatePath left a node: %v", err)
	}
	if _, err := d.GetNode("/a/x"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("rejected nested CreatePath left a node: %v", err)
	}
	if stats := d.Stats(); stats.Nodes != 3 {
		t.Fatalf("Stats after rejected creates = %+v, want 3 nodes", stats)
	}
	if got := mustDescendants(t, d, "/"); got != 2 {
		t.Fatalf("Descendants(/) = %d, want 2", got)
	}
	if got := mustDescendants(t, d, "/a"); got != 0 {
		t.Fatalf("Descendants(/a) = %d, want 0", got)
	}
}

func TestConcurrentCreatesShareQuota(t *testing.T) {
	d := newTally(t, 1)
	const workers = 8
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := d.CreatePath("/", fmt.Sprintf("n%d", i))
			results <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	created := 0
	rejected := 0
	for err := range results {
		switch {
		case err == nil:
			created++
		case errors.Is(err, impl.ErrDescendantsExceeded):
			rejected++
		default:
			t.Fatalf("concurrent CreatePath error = %v, want nil or ErrDescendantsExceeded", err)
		}
	}
	if created != 1 || rejected != workers-1 {
		t.Fatalf("concurrent creates: %d created, %d rejected; want 1 and %d", created, rejected, workers-1)
	}
	if got := mustDescendants(t, d, "/"); got != created {
		t.Fatalf("Descendants(/) = %d after the race, want the %d successful creates", got, created)
	}
	if stats := d.Stats(); stats.Nodes != 2 {
		t.Fatalf("Stats after the race = %+v, want the root and one child", stats)
	}
}

func TestRemovePathReclaimsOnlyDeletedNode(t *testing.T) {
	d := newTally(t, 8)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")

	removed, err := d.RemovePath("/a/b")
	if err != nil {
		t.Fatalf("RemovePath(/a/b) failed: %v", err)
	}
	if removed != 1 {
		t.Fatalf("RemovePath(/a/b) = %d deleted nodes, want 1", removed)
	}
	if got := mustDescendants(t, d, "/a"); got != 0 {
		t.Fatalf("Descendants(/a) = %d after removing the leaf, want 0", got)
	}
	if got := mustDescendants(t, d, "/"); got != 1 {
		t.Fatalf("Descendants(/) = %d after removing the leaf, want 1", got)
	}
	if _, err := d.GetNode("/a/b"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("removed node still readable: %v", err)
	}
	if kids := d.Children("/a"); len(kids) != 0 {
		t.Fatalf("Children(/a) after removal = %v, want none", kids)
	}

	removed, err = d.RemovePath("/a")
	if err != nil || removed != 1 {
		t.Fatalf("RemovePath(/a) = %d, %v; want 1, nil", removed, err)
	}
	if got := mustDescendants(t, d, "/"); got != 0 {
		t.Fatalf("Descendants(/) after removing both nodes = %d, want 0", got)
	}
	if stats := d.Stats(); stats.Nodes != 1 {
		t.Fatalf("Stats after removals = %+v, want only the root", stats)
	}
	if _, ok := d.Descendants("/zzz"); ok {
		t.Fatal("Descendants on an unknown path reports a node")
	}
}

func TestRemovePathFailureKeepsCounts(t *testing.T) {
	d := newTally(t, 8)
	mustCreate(t, d, "/", "a")

	if removed, err := d.RemovePath("/missing"); !errors.Is(err, impl.ErrNodeNotFound) || removed != 0 {
		t.Fatalf("RemovePath on an unknown path = %d, %v; want 0, ErrNodeNotFound", removed, err)
	}
	if removed, err := d.RemovePath("/"); !errors.Is(err, impl.ErrInvalidPath) || removed != 0 {
		t.Fatalf("RemovePath(/) = %d, %v; want 0, ErrInvalidPath", removed, err)
	}
	if removed, err := d.RemovePath(""); !errors.Is(err, impl.ErrInvalidPath) || removed != 0 {
		t.Fatalf("RemovePath with a blank path = %d, %v; want 0, ErrInvalidPath", removed, err)
	}
	if removed, err := d.RemovePath("/a/x"); !errors.Is(err, impl.ErrNodeNotFound) || removed != 0 {
		t.Fatalf("RemovePath on a missing child = %d, %v; want 0, ErrNodeNotFound", removed, err)
	}
	if got := mustDescendants(t, d, "/"); got != 1 {
		t.Fatalf("Descendants(/) after failed removals = %d, want 1", got)
	}
	if stats := d.Stats(); stats.Nodes != 2 {
		t.Fatalf("Stats after failed removals = %+v, want 2 nodes", stats)
	}
	if _, err := d.GetNode("/a"); err != nil {
		t.Fatalf("failed removals changed the tree: %v", err)
	}
}

func TestAdoptOrphanMovesCountsToNewParent(t *testing.T) {
	d := newTally(t, 8)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "x")
	mustCreate(t, d, "/a", "y")
	mustCreate(t, d, "/", "b")
	if got := mustDescendants(t, d, "/"); got != 4 {
		t.Fatalf("Descendants(/) before adoption = %d, want 4", got)
	}

	if err := d.AdoptOrphan("/a/x", "/b"); err != nil {
		t.Fatalf("AdoptOrphan(/a/x, /b) failed: %v", err)
	}
	if got := mustDescendants(t, d, "/b"); got != 1 {
		t.Fatalf("Descendants(/b) after adoption = %d, want 1", got)
	}
	if got := mustDescendants(t, d, "/a"); got != 1 {
		t.Fatalf("Descendants(/a) after adoption = %d, want 1", got)
	}
	if got := mustDescendants(t, d, "/"); got != 4 {
		t.Fatalf("Descendants(/) after adoption = %d, want the unchanged 4", got)
	}
	view, err := d.GetNode("/b/x")
	if err != nil {
		t.Fatalf("GetNode(/b/x) failed: %v", err)
	}
	if view.Path != "/b/x" || view.Parent != "/b" {
		t.Fatalf("adopted node = %+v, want path /b/x under /b", view)
	}
	if _, err := d.GetNode("/a/x"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("old path after adoption error = %v, want ErrNodeNotFound", err)
	}
	if kids := d.Children("/b"); !sameStrings(kids, []string{"x"}) {
		t.Fatalf("Children(/b) = %v, want [x]", kids)
	}
	if kids := d.Children("/a"); !sameStrings(kids, []string{"y"}) {
		t.Fatalf("Children(/a) = %v, want [y]", kids)
	}

	if err := d.AdoptOrphan("/a/y", "/"); err != nil {
		t.Fatalf("AdoptOrphan(/a/y, /) failed: %v", err)
	}
	if got := mustDescendants(t, d, "/a"); got != 0 {
		t.Fatalf("Descendants(/a) after moving its last child = %d, want 0", got)
	}
	if got := mustDescendants(t, d, "/"); got != 4 {
		t.Fatalf("Descendants(/) after moving a child to the root = %d, want 4", got)
	}
	rootChild, err := d.GetNode("/y")
	if err != nil {
		t.Fatalf("GetNode(/y) failed: %v", err)
	}
	if rootChild.Parent != "/" {
		t.Fatalf("node /y parent = %q, want /", rootChild.Parent)
	}
	if kids := d.Children("/"); !sameStrings(kids, []string{"a", "b", "y"}) {
		t.Fatalf("Children(/) = %v, want [a b y]", kids)
	}
}

func TestAdoptOrphanRejectsInvalidTargets(t *testing.T) {
	d := newTally(t, 8)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "x")
	mustCreate(t, d, "/", "b")

	if err := d.AdoptOrphan("/a", "/a/x"); !errors.Is(err, impl.ErrOrphanNotAllowed) {
		t.Fatalf("AdoptOrphan into its own subtree error = %v, want ErrOrphanNotAllowed", err)
	}
	if err := d.AdoptOrphan("/", "/a"); !errors.Is(err, impl.ErrOrphanNotAllowed) {
		t.Fatalf("AdoptOrphan of the root error = %v, want ErrOrphanNotAllowed", err)
	}
	if err := d.AdoptOrphan("/missing", "/b"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("AdoptOrphan of a missing node error = %v, want ErrNodeNotFound", err)
	}
	if err := d.AdoptOrphan("/a", "/missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("AdoptOrphan under a missing parent error = %v, want ErrNodeNotFound", err)
	}
	if err := d.AdoptOrphan("", "/b"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("AdoptOrphan with a blank path error = %v, want ErrInvalidPath", err)
	}
	if got := mustDescendants(t, d, "/"); got != 3 {
		t.Fatalf("Descendants(/) after rejected adoptions = %d, want 3", got)
	}
	view, err := d.GetNode("/a")
	if err != nil {
		t.Fatalf("GetNode(/a) failed: %v", err)
	}
	if view.Parent != "/" {
		t.Fatalf("rejected adoptions moved /a to %q", view.Parent)
	}
	if kids := d.Children("/a"); !sameStrings(kids, []string{"x"}) {
		t.Fatalf("Children(/a) after rejected adoptions = %v, want [x]", kids)
	}
}

func TestRevokeMakesSubtreeReadOnly(t *testing.T) {
	d := newTally(t, 8)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "k")
	if err := d.Delegate("/a", "svc-1"); err != nil {
		t.Fatalf("Delegate(/a, svc-1) failed: %v", err)
	}
	before, err := d.GetNode("/a")
	if err != nil {
		t.Fatalf("GetNode(/a) failed: %v", err)
	}
	if !before.Delegated || before.Owner != "svc-1" || before.ReadOnly {
		t.Fatalf("delegated node = %+v, want delegated to svc-1 and writable", before)
	}
	if err := d.Revoke("/a"); err != nil {
		t.Fatalf("Revoke(/a) failed: %v", err)
	}
	after, err := d.GetNode("/a")
	if err != nil {
		t.Fatalf("GetNode(/a) after Revoke failed: %v", err)
	}
	if after.Delegated || after.Owner != "" || !after.ReadOnly {
		t.Fatalf("revoked node = %+v, want undelegated and read only", after)
	}
	child, err := d.GetNode("/a/k")
	if err != nil {
		t.Fatalf("GetNode(/a/k) failed: %v", err)
	}
	if !child.ReadOnly {
		t.Fatalf("child of a revoked node = %+v, want read only", child)
	}
	if _, err := d.CreatePath("/a", "z"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("CreatePath below a revoked node error = %v, want ErrReadOnly", err)
	}
	if _, err := d.CreatePath("/a/k", "w"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("CreatePath deeper below a revoked node error = %v, want ErrReadOnly", err)
	}
	if _, err := d.RemovePath("/a/k"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("RemovePath below a revoked node error = %v, want ErrReadOnly", err)
	}
	if err := d.SetLimit("/a/k", "max_descendants", "1"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("SetLimit below a revoked node error = %v, want ErrReadOnly", err)
	}
	if err := d.Delegate("/a/k", "svc-2"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("Delegate below a revoked node error = %v, want ErrReadOnly", err)
	}
	if stats := d.Stats(); stats.Nodes != 3 {
		t.Fatalf("Stats after rejected writes = %+v, want 3 nodes", stats)
	}
	if got := mustDescendants(t, d, "/"); got != 2 {
		t.Fatalf("Descendants(/) after rejected writes = %d, want 2", got)
	}
	if kids := d.Children("/a"); !sameStrings(kids, []string{"k"}) {
		t.Fatalf("Children(/a) after rejected writes = %v, want [k]", kids)
	}
}

func TestRevokeRequiresDelegation(t *testing.T) {
	d := newTally(t, 8)
	mustCreate(t, d, "/", "a")
	if err := d.Revoke("/a"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("Revoke on an undelegated node error = %v, want ErrNotDelegated", err)
	}
	if err := d.Revoke("/missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Revoke on a missing node error = %v, want ErrNodeNotFound", err)
	}
	if err := d.Delegate("/a", ""); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("Delegate with a blank owner error = %v, want ErrInvalidPath", err)
	}
	if err := d.Delegate("/missing", "svc-1"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Delegate on a missing node error = %v, want ErrNodeNotFound", err)
	}
	if err := d.Delegate("/a", "svc-1"); err != nil {
		t.Fatalf("Delegate(/a, svc-1) failed: %v", err)
	}
	if stats := d.Stats(); stats.Delegated != 1 {
		t.Fatalf("Stats.Delegated = %d after Delegate, want 1", stats.Delegated)
	}
	if err := d.Revoke("/a"); err != nil {
		t.Fatalf("Revoke of a delegated node failed: %v", err)
	}
	if err := d.Revoke("/a"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("second Revoke error = %v, want ErrNotDelegated", err)
	}
	view, err := d.GetNode("/a")
	if err != nil {
		t.Fatalf("GetNode(/a) failed: %v", err)
	}
	if view.Delegated || view.Owner != "" {
		t.Fatalf("node after Revoke = %+v, want no delegation", view)
	}
}

func TestSetLimitOnlyAffectsLaterReservations(t *testing.T) {
	d := newTally(t, 5)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/", "b")
	mustCreate(t, d, "/", "c")

	if err := d.SetLimit("/", "max_descendants", "3"); err != nil {
		t.Fatalf("SetLimit(/, max_descendants, 3) failed: %v", err)
	}
	if _, err := d.CreatePath("/", "d"); !errors.Is(err, impl.ErrDescendantsExceeded) {
		t.Fatalf("CreatePath at the lowered limit error = %v, want ErrDescendantsExceeded", err)
	}
	if err := d.SetLimit("/", "max_descendants", "1"); err != nil {
		t.Fatalf("SetLimit(/, max_descendants, 1) failed: %v", err)
	}
	if stats := d.Stats(); stats.Nodes != 4 {
		t.Fatalf("Stats after shrinking the limit = %+v, want the 4 existing nodes kept", stats)
	}
	if got := mustDescendants(t, d, "/"); got != 3 {
		t.Fatalf("Descendants(/) after shrinking the limit = %d, want 3", got)
	}
	if _, err := d.CreatePath("/", "d"); !errors.Is(err, impl.ErrDescendantsExceeded) {
		t.Fatalf("CreatePath below the shrunk limit error = %v, want ErrDescendantsExceeded", err)
	}
	if err := d.SetLimit("/", "max_descendants", "4"); err != nil {
		t.Fatalf("SetLimit(/, max_descendants, 4) failed: %v", err)
	}
	mustCreate(t, d, "/", "d")
	if got := mustDescendants(t, d, "/"); got != 4 {
		t.Fatalf("Descendants(/) after raising the limit = %d, want 4", got)
	}
	if err := d.SetLimit("/", "max_descendants", "many"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("SetLimit with a non-numeric value error = %v, want ErrInvalidPath", err)
	}
	if err := d.SetLimit("/missing", "max_descendants", "2"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("SetLimit on a missing node error = %v, want ErrNodeNotFound", err)
	}
	if err := d.SetLimit("/", "", "2"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("SetLimit with a blank key error = %v, want ErrInvalidPath", err)
	}
	view, err := d.GetNode("/")
	if err != nil {
		t.Fatalf("GetNode(/) failed: %v", err)
	}
	if view.LimitKey != "max_descendants" || view.LimitValue != "4" {
		t.Fatalf("root limit = %q/%q, want max_descendants/4", view.LimitKey, view.LimitValue)
	}
}

func TestSnapshotRestoreKeepsEdgesAndTally(t *testing.T) {
	d := newTally(t, 4)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")
	mustCreate(t, d, "/", "c")
	if err := d.Delegate("/a", "svc-9"); err != nil {
		t.Fatalf("Delegate(/a, svc-9) failed: %v", err)
	}
	if err := d.SetLimit("/", "max_descendants", "4"); err != nil {
		t.Fatalf("SetLimit(/, max_descendants, 4) failed: %v", err)
	}
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newTally(t, 1)
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if stats := restored.Stats(); stats.Nodes != 1 {
		t.Fatalf("Stats after a rejected Restore = %+v, want only the root", stats)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stats := restored.Stats()
	if stats.Nodes != 4 || stats.Descendants != 3 {
		t.Fatalf("restored Stats = %+v, want 4 nodes with 3 descendants", stats)
	}
	if kids := restored.Children("/"); !sameStrings(kids, []string{"a", "c"}) {
		t.Fatalf("restored Children(/) = %v, want [a c]", kids)
	}
	child, err := restored.GetNode("/a/b")
	if err != nil {
		t.Fatalf("restored GetNode(/a/b) failed: %v", err)
	}
	if child.Parent != "/a" || child.Descendants != 0 {
		t.Fatalf("restored node = %+v, want parent /a with no descendants", child)
	}
	delegated, err := restored.GetNode("/a")
	if err != nil {
		t.Fatalf("restored GetNode(/a) failed: %v", err)
	}
	if !delegated.Delegated || delegated.Owner != "svc-9" {
		t.Fatalf("restored delegation = %+v, want delegated to svc-9", delegated)
	}
	root, err := restored.GetNode("/")
	if err != nil {
		t.Fatalf("restored GetNode(/) failed: %v", err)
	}
	if root.LimitKey != "max_descendants" || root.LimitValue != "4" {
		t.Fatalf("restored root limit = %q/%q, want max_descendants/4", root.LimitKey, root.LimitValue)
	}
	mustCreate(t, restored, "/", "d")
	if got := mustDescendants(t, restored, "/"); got != 4 {
		t.Fatalf("Descendants(/) after restoring and creating = %d, want 4", got)
	}
}

func TestRestoreRejectsTallyEdgeMismatch(t *testing.T) {
	d := newTally(t, 8)
	mustCreate(t, d, "/", "a")
	mustCreate(t, d, "/a", "b")
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("snapshot is not JSON: %v", err)
	}
	nodes, ok := doc["nodes"].([]any)
	if !ok || len(nodes) == 0 {
		t.Fatalf("snapshot has no nodes array: %s", string(data))
	}
	tampered := false
	for _, raw := range nodes {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if entry["path"] == "/" {
			entry["descendants"] = float64(7)
			tampered = true
		}
	}
	if !tampered {
		t.Fatal("snapshot does not expose the root descendant tally")
	}
	badTally, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if err := d.Restore(badTally); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a tally that disagrees with the edges error = %v, want ErrInvalidSnapshot", err)
	}
	if got := mustDescendants(t, d, "/"); got != 2 {
		t.Fatalf("Descendants(/) after a rejected Restore = %d, want the untouched 2", got)
	}
	if stats := d.Stats(); stats.Nodes != 3 {
		t.Fatalf("Stats after a rejected Restore = %+v, want 3 nodes", stats)
	}

	var doc2 map[string]any
	if err := json.Unmarshal(data, &doc2); err != nil {
		t.Fatalf("snapshot is not JSON: %v", err)
	}
	for _, raw := range doc2["nodes"].([]any) {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if entry["path"] == "/a/b" {
			entry["parent"] = "/ghost"
		}
	}
	badEdge, err := json.Marshal(doc2)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if err := d.Restore(badEdge); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a dangling parent edge error = %v, want ErrInvalidSnapshot", err)
	}
	if got := mustDescendants(t, d, "/a"); got != 1 {
		t.Fatalf("Descendants(/a) after a rejected Restore = %d, want 1", got)
	}
	if kids := d.Children("/a"); !sameStrings(kids, []string{"b"}) {
		t.Fatalf("Children(/a) after a rejected Restore = %v, want [b]", kids)
	}
}

func TestConcurrentSubtreeWorkMatchesSerial(t *testing.T) {
	d := newTally(t, 64)
	mustCreate(t, d, "/", "left")
	mustCreate(t, d, "/", "right")

	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	work := func(subtree string) {
		defer wg.Done()
		<-start
		created := make([]string, 0, 4)
		for i := 0; i < 4; i++ {
			path, err := d.CreatePath(subtree, fmt.Sprintf("k%d", i))
			if err != nil {
				errs <- fmt.Errorf("CreatePath(%s, k%d) failed: %w", subtree, i, err)
				return
			}
			created = append(created, path)
		}
		for i := 0; i < 2; i++ {
			removed, err := d.RemovePath(created[i])
			if err != nil || removed != 1 {
				errs <- fmt.Errorf("RemovePath(%s) = %d, %v; want 1, nil", created[i], removed, err)
				return
			}
		}
		errs <- nil
	}
	wg.Add(2)
	go work("/left")
	go work("/right")
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	if got := mustDescendants(t, d, "/left"); got != 2 {
		t.Fatalf("Descendants(/left) = %d, want 2", got)
	}
	if got := mustDescendants(t, d, "/right"); got != 2 {
		t.Fatalf("Descendants(/right) = %d, want 2", got)
	}
	if got := mustDescendants(t, d, "/"); got != 6 {
		t.Fatalf("Descendants(/) = %d, want 6", got)
	}
	if kids := d.Children("/left"); !sameStrings(kids, []string{"k2", "k3"}) {
		t.Fatalf("Children(/left) = %v, want [k2 k3]", kids)
	}
	if kids := d.Children("/right"); !sameStrings(kids, []string{"k2", "k3"}) {
		t.Fatalf("Children(/right) = %v, want [k2 k3]", kids)
	}
	if stats := d.Stats(); stats.Nodes != 7 {
		t.Fatalf("Stats after concurrent subtree work = %+v, want 7 nodes", stats)
	}
}
