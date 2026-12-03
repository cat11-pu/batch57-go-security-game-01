package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-04"
)

func newLedger(t *testing.T) *impl.DelegationGrantEpoch {
	t.Helper()
	g := impl.NewDelegationGrantEpoch()
	if g == nil {
		t.Fatal("NewDelegationGrantEpoch returned nil")
	}
	return g
}

func mustRegister(t *testing.T, g *impl.DelegationGrantEpoch, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := g.Register(path); err != nil {
			t.Fatalf("Register(%q) failed: %v", path, err)
		}
	}
}

func mustDelegate(t *testing.T, g *impl.DelegationGrantEpoch, path, owner string) uint64 {
	t.Helper()
	epoch, err := g.Delegate(path, owner)
	if err != nil {
		t.Fatalf("Delegate(%q, %q) failed: %v", path, owner, err)
	}
	return epoch
}

func mustRevoke(t *testing.T, g *impl.DelegationGrantEpoch, path string) uint64 {
	t.Helper()
	epoch, err := g.Revoke(path)
	if err != nil {
		t.Fatalf("Revoke(%q) failed: %v", path, err)
	}
	return epoch
}

func mustReDelegate(t *testing.T, g *impl.DelegationGrantEpoch, path, owner string) uint64 {
	t.Helper()
	epoch, err := g.ReDelegate(path, owner)
	if err != nil {
		t.Fatalf("ReDelegate(%q, %q) failed: %v", path, owner, err)
	}
	return epoch
}

func mustSetLimit(t *testing.T, g *impl.DelegationGrantEpoch, path, owner string, epoch uint64, key, value string) {
	t.Helper()
	if err := g.SetLimit(path, owner, epoch, key, value); err != nil {
		t.Fatalf("SetLimit(%q, %q, %d, %q, %q) failed: %v", path, owner, epoch, key, value, err)
	}
}

func mustNode(t *testing.T, g *impl.DelegationGrantEpoch, path string) impl.NodeView {
	t.Helper()
	view, err := g.GetNode(path)
	if err != nil {
		t.Fatalf("GetNode(%q) failed: %v", path, err)
	}
	return view
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRegisterBuildsSortedTreeAndRejectsBadPaths(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc", "/svc/zeta", "/svc/alpha")

	if got := mustNode(t, g, "/"); !equalStrings(got.Children, []string{"/svc"}) {
		t.Fatalf("root children = %v, want [/svc]", got.Children)
	}
	svc := mustNode(t, g, "/svc")
	if got := svc.Children; !equalStrings(got, []string{"/svc/alpha", "/svc/zeta"}) {
		t.Fatalf("children of /svc = %v, want lexicographic [/svc/alpha /svc/zeta]", got)
	}
	if svc.State != impl.NodeStateUnowned || svc.Owner != "" || svc.Epoch != 0 || svc.ReadOnly {
		t.Fatalf("fresh node = %+v, want an unowned writable node with epoch 0", svc)
	}

	if err := g.Register("/ghost/leaf"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Register below an unknown parent error = %v, want ErrNodeNotFound", err)
	}
	if err := g.Register("svc"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("Register with a relative path error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.GetNode(""); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("GetNode with an empty path error = %v, want ErrInvalidPath", err)
	}
	if _, err := g.GetNode("/missing"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("GetNode on an unregistered path error = %v, want ErrNodeNotFound", err)
	}
	if epoch, ok := g.Epoch("/missing"); ok || epoch != 0 {
		t.Fatalf("Epoch on an unregistered path = (%d, %v), want (0, false)", epoch, ok)
	}
	if err := g.Register("/svc"); err != nil {
		t.Fatalf("re-registering an existing path failed: %v", err)
	}
	if stats := g.Stats(); stats.Nodes != 4 || stats.Unowned != 4 || stats.Active != 0 {
		t.Fatalf("Stats after registration = %+v, want four unowned nodes", stats)
	}
}

func TestDelegateIssuesMonotonicEpochs(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/a", "/b")
	first := mustDelegate(t, g, "/a", "team-a")
	second := mustDelegate(t, g, "/b", "team-b")
	if first == 0 || second <= first {
		t.Fatalf("epochs = %d then %d, want strictly increasing positive epochs", first, second)
	}

	if _, err := g.Delegate("/a", "team-other"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("second direct Delegate error = %v, want ErrNotDelegated", err)
	}
	if epoch, ok := g.Epoch("/a"); !ok || epoch != first {
		t.Fatalf("Epoch(/a) after a rejected re-delegation = (%d, %v), want (%d, true)", epoch, ok, first)
	}
	node := mustNode(t, g, "/a")
	if node.Owner != "team-a" || node.State != impl.NodeStateActive || node.ReadOnly || node.Epoch != first {
		t.Fatalf("delegated node = %+v, want team-a active at epoch %d", node, first)
	}
	if stats := g.Stats(); stats.Active != 2 || stats.Unowned != 1 {
		t.Fatalf("Stats after two delegations = %+v, want two active nodes and only the root unowned", stats)
	}
}

func TestDelegateRequiresRegisteredNode(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc")

	if _, err := g.Delegate("/ghost/leaf", "team-a"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Delegate below an unknown parent error = %v, want ErrNodeNotFound", err)
	}
	if _, err := g.Delegate("svc", "team-a"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("Delegate with a relative path error = %v, want ErrInvalidPath", err)
	}
	node := mustNode(t, g, "/svc")
	if node.Owner != "" || node.State != impl.NodeStateUnowned || node.Epoch != 0 {
		t.Fatalf("node after rejected delegations = %+v, want it left unowned", node)
	}
	if stats := g.Stats(); stats.Active != 0 {
		t.Fatalf("Stats after rejected delegations = %+v, want no active node", stats)
	}
}

func TestSetLimitRequiresCurrentEpochAndOwner(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc", "/svc/api")
	epoch := mustDelegate(t, g, "/svc", "team-a")

	mustSetLimit(t, g, "/svc", "team-a", epoch, "memory.max", "1G")
	node := mustNode(t, g, "/svc")
	if node.Limits["memory.max"] != "1G" {
		t.Fatalf("node limits = %v, want memory.max=1G", node.Limits)
	}

	if err := g.SetLimit("/svc", "team-a", epoch+1, "cpu.max", "2"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("SetLimit with an unknown epoch error = %v, want ErrStaleEpoch", err)
	}
	if err := g.SetLimit("/svc", "team-x", epoch, "cpu.max", "2"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("SetLimit from a foreign owner error = %v, want ErrOwnerMismatch", err)
	}
	if err := g.SetLimit("/svc/api", "team-a", epoch, "pids.max", "10"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("SetLimit on an unowned node error = %v, want ErrNotDelegated", err)
	}
	if err := g.SetLimit("/ghost", "team-a", epoch, "pids.max", "10"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("SetLimit on an unregistered path error = %v, want ErrNodeNotFound", err)
	}
	if err := g.SetLimit("bad", "team-a", epoch, "pids.max", "10"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("SetLimit with a relative path error = %v, want ErrInvalidPath", err)
	}

	node = mustNode(t, g, "/svc")
	if _, ok := node.Limits["cpu.max"]; ok {
		t.Fatalf("a rejected SetLimit stored cpu.max: %v", node.Limits)
	}
	if len(node.Limits) != 1 {
		t.Fatalf("node limits = %v, want only the accepted memory.max key", node.Limits)
	}
}

func TestRevokeAdvancesEpochAndFailsClosed(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc")
	grant := mustDelegate(t, g, "/svc", "team-a")
	revoked := mustRevoke(t, g, "/svc")
	if revoked <= grant {
		t.Fatalf("revoke epoch = %d, want it above grant epoch %d", revoked, grant)
	}
	if epoch, ok := g.Epoch("/svc"); !ok || epoch != revoked {
		t.Fatalf("Epoch(/svc) after Revoke = (%d, %v), want (%d, true)", epoch, ok, revoked)
	}

	if err := g.SetLimit("/svc", "team-a", grant, "memory.max", "1G"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("SetLimit with the pre-revoke epoch error = %v, want ErrStaleEpoch", err)
	}
	node := mustNode(t, g, "/svc")
	if _, ok := node.Limits["memory.max"]; ok {
		t.Fatalf("a stale write after Revoke landed: %v", node.Limits)
	}
	if node.Owner != "team-a" || node.State != impl.NodeStateRevoked || !node.ReadOnly {
		t.Fatalf("revoked node = %+v, want the recorded owner, revoked state and read only", node)
	}
	if _, err := g.Revoke("/svc"); !errors.Is(err, impl.ErrAlreadyRevoked) {
		t.Fatalf("second Revoke error = %v, want ErrAlreadyRevoked", err)
	}
	if _, err := g.Revoke("/ghost"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Revoke on an unregistered path error = %v, want ErrNodeNotFound", err)
	}
	if _, err := g.Revoke("bad"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("Revoke with a relative path error = %v, want ErrInvalidPath", err)
	}
}

func TestRevokeFreezesSubtreeButKeepsNodes(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc", "/svc/api", "/svc/api/db")
	rootGrant := mustDelegate(t, g, "/svc", "team-a")
	apiGrant := mustDelegate(t, g, "/svc/api", "team-a")
	dbGrant := mustDelegate(t, g, "/svc/api/db", "team-a")
	revoked := mustRevoke(t, g, "/svc")

	if node := mustNode(t, g, "/svc"); node.State != impl.NodeStateRevoked || !node.ReadOnly || node.Epoch != revoked {
		t.Fatalf("revoked root = %+v, want revoked read only at epoch %d", node, revoked)
	}
	api := mustNode(t, g, "/svc/api")
	if api.State != impl.NodeStateActive || !api.ReadOnly || api.Epoch != apiGrant || api.Owner != "team-a" {
		t.Fatalf("child after the parent revoke = %+v, want an active but frozen child at epoch %d", api, apiGrant)
	}
	if db := mustNode(t, g, "/svc/api/db"); !db.ReadOnly || db.Epoch != dbGrant {
		t.Fatalf("grandchild after the parent revoke = %+v, want it frozen at epoch %d", db, dbGrant)
	}
	if got := g.Children("/svc"); !equalStrings(got, []string{"/svc/api"}) {
		t.Fatalf("children of the revoked node = %v, want [/svc/api]", got)
	}
	if got := g.Children("/svc/api"); !equalStrings(got, []string{"/svc/api/db"}) {
		t.Fatalf("children of the frozen child = %v, want [/svc/api/db]", got)
	}

	if err := g.SetLimit("/svc/api", "team-a", apiGrant, "memory.max", "1G"); !errors.Is(err, impl.ErrReadOnly) {
		t.Fatalf("SetLimit with the current child credential after the revoke error = %v, want ErrReadOnly", err)
	}
	if err := g.SetLimit("/svc", "team-a", rootGrant, "memory.max", "1G"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("SetLimit with the pre-revoke root credential error = %v, want ErrStaleEpoch", err)
	}
	if stats := g.Stats(); stats.Nodes != 4 || stats.Revoked != 1 || stats.Active != 2 || stats.ReadOnly != 3 {
		t.Fatalf("Stats after the subtree revoke = %+v, want one revoked node and three read only nodes", stats)
	}
}

func TestReDelegateIssuesFreshEpoch(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc")
	first := mustDelegate(t, g, "/svc", "team-a")
	revoked := mustRevoke(t, g, "/svc")
	fresh := mustReDelegate(t, g, "/svc", "team-b")
	if fresh <= revoked {
		t.Fatalf("re-delegation epoch = %d, want it above the revoke epoch %d", fresh, revoked)
	}
	node := mustNode(t, g, "/svc")
	if node.Owner != "team-b" || node.State != impl.NodeStateActive || node.ReadOnly || node.Epoch != fresh {
		t.Fatalf("re-delegated node = %+v, want team-b active at epoch %d", node, fresh)
	}

	if err := g.SetLimit("/svc", "team-a", first, "memory.max", "1G"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("SetLimit with the original epoch error = %v, want ErrStaleEpoch", err)
	}
	if err := g.SetLimit("/svc", "team-a", revoked, "memory.max", "1G"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("SetLimit with the revoke epoch error = %v, want ErrStaleEpoch", err)
	}
	if err := g.SetLimit("/svc", "team-a", fresh, "memory.max", "1G"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("SetLimit from the replaced owner error = %v, want ErrOwnerMismatch", err)
	}
	mustSetLimit(t, g, "/svc", "team-b", fresh, "memory.max", "2G")
	if got := mustNode(t, g, "/svc").Limits["memory.max"]; got != "2G" {
		t.Fatalf("limit written with the fresh credential = %q, want 2G", got)
	}
}

func TestReDelegateRequiresRevokedNode(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc", "/fresh")
	active := mustDelegate(t, g, "/fresh", "team-a")

	if _, err := g.ReDelegate("/svc", "team-b"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("ReDelegate on a never delegated node error = %v, want ErrNotDelegated", err)
	}
	if _, err := g.ReDelegate("/fresh", "team-b"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("ReDelegate on an active node error = %v, want ErrNotDelegated", err)
	}
	if _, err := g.ReDelegate("/ghost", "team-b"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("ReDelegate on an unregistered path error = %v, want ErrNodeNotFound", err)
	}
	if _, err := g.ReDelegate("bad", "team-b"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("ReDelegate with a relative path error = %v, want ErrInvalidPath", err)
	}
	if epoch, ok := g.Epoch("/fresh"); !ok || epoch != active {
		t.Fatalf("Epoch(/fresh) after rejected re-delegations = (%d, %v), want (%d, true)", epoch, ok, active)
	}
	if node := mustNode(t, g, "/fresh"); node.Owner != "team-a" || node.State != impl.NodeStateActive {
		t.Fatalf("active node after rejected re-delegations = %+v, want team-a still active", node)
	}
}

func TestReleaseRequiresReDelegatedNode(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc", "/svc/api")
	mustDelegate(t, g, "/svc", "team-a")

	if err := g.Release("/svc/api"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("Release on a never delegated node error = %v, want ErrNotDelegated", err)
	}
	if err := g.Release("/ghost"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Release on an unregistered path error = %v, want ErrNodeNotFound", err)
	}
	if err := g.Release("bad"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("Release with a relative path error = %v, want ErrInvalidPath", err)
	}

	mustRevoke(t, g, "/svc")
	if err := g.Release("/svc"); !errors.Is(err, impl.ErrNotDelegated) {
		t.Fatalf("Release on a revoked node error = %v, want ErrNotDelegated", err)
	}
	fresh := mustReDelegate(t, g, "/svc", "team-b")
	if err := g.Release("/svc"); err != nil {
		t.Fatalf("Release on a re-delegated node failed: %v", err)
	}
	if epoch, ok := g.Epoch("/svc"); !ok || epoch != fresh {
		t.Fatalf("Epoch(/svc) after Release = (%d, %v), want (%d, true)", epoch, ok, fresh)
	}
}

func TestSnapshotRestoreKeepsTreeAndLimits(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc", "/svc/api", "/svc/db")
	svcGrant := mustDelegate(t, g, "/svc", "team-a")
	apiGrant := mustDelegate(t, g, "/svc/api", "team-a")
	mustSetLimit(t, g, "/svc", "team-a", svcGrant, "memory.max", "1G")
	revoked := mustRevoke(t, g, "/svc")

	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	fresh := newLedger(t)
	if err := fresh.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	svc := mustNode(t, fresh, "/svc")
	if svc.Owner != "team-a" || svc.State != impl.NodeStateRevoked || !svc.ReadOnly || svc.Epoch != revoked {
		t.Fatalf("restored root = %+v, want team-a revoked read only at epoch %d", svc, revoked)
	}
	if svc.Limits["memory.max"] != "1G" {
		t.Fatalf("restored limits = %v, want memory.max=1G", svc.Limits)
	}
	api := mustNode(t, fresh, "/svc/api")
	if api.Owner != "team-a" || api.State != impl.NodeStateActive || !api.ReadOnly || api.Epoch != apiGrant {
		t.Fatalf("restored child = %+v, want team-a active but frozen at epoch %d", api, apiGrant)
	}
	if db := mustNode(t, fresh, "/svc/db"); db.State != impl.NodeStateUnowned || !db.ReadOnly || db.Epoch != 0 {
		t.Fatalf("restored untouched leaf = %+v, want an unowned frozen node", db)
	}
	if got := fresh.Children("/svc"); !equalStrings(got, []string{"/svc/api", "/svc/db"}) {
		t.Fatalf("restored children = %v, want [/svc/api /svc/db]", got)
	}
	if got, want := fresh.Stats(), g.Stats(); got != want {
		t.Fatalf("restored Stats = %+v, want %+v", got, want)
	}
	if err := fresh.SetLimit("/svc", "team-a", svcGrant, "memory.max", "2G"); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("stale write on the restored tree error = %v, want ErrStaleEpoch", err)
	}
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc")
	grant := mustDelegate(t, g, "/svc", "team-a")
	mustSetLimit(t, g, "/svc", "team-a", grant, "memory.max", "1G")

	invalid := []struct {
		label string
		snap  impl.GrantSnapshot
	}{
		{"empty snapshot", impl.GrantSnapshot{}},
		{"missing root", impl.GrantSnapshot{Issued: 2, Nodes: []impl.NodeRecord{
			{Path: "/svc", Owner: "team-a", Epoch: 1, State: impl.NodeStateActive},
		}}},
		{"duplicate path", impl.GrantSnapshot{Issued: 2, Nodes: []impl.NodeRecord{
			{Path: "/", State: impl.NodeStateUnowned},
			{Path: "/", State: impl.NodeStateUnowned},
		}}},
		{"unknown parent", impl.GrantSnapshot{Issued: 2, Nodes: []impl.NodeRecord{
			{Path: "/", State: impl.NodeStateUnowned},
			{Path: "/ghost/leaf", State: impl.NodeStateUnowned},
		}}},
		{"active without owner", impl.GrantSnapshot{Issued: 2, Nodes: []impl.NodeRecord{
			{Path: "/", State: impl.NodeStateUnowned},
			{Path: "/svc", Epoch: 2, State: impl.NodeStateActive},
		}}},
		{"epoch beyond the allocator", impl.GrantSnapshot{Issued: 1, Nodes: []impl.NodeRecord{
			{Path: "/", State: impl.NodeStateUnowned},
			{Path: "/svc", Owner: "team-a", Epoch: 9, State: impl.NodeStateActive},
		}}},
	}
	for _, tc := range invalid {
		if err := g.Restore(tc.snap); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%s) error = %v, want ErrInvalidSnapshot", tc.label, err)
		}
	}

	node := mustNode(t, g, "/svc")
	if node.Owner != "team-a" || node.Epoch != grant || node.ReadOnly || node.Limits["memory.max"] != "1G" {
		t.Fatalf("live node after rejected restores = %+v, want the untouched grant", node)
	}
	if epoch, ok := g.Epoch("/svc"); !ok || epoch != grant {
		t.Fatalf("Epoch(/svc) after rejected restores = (%d, %v), want (%d, true)", epoch, ok, grant)
	}
}

func TestRestoreDoesNotReissueEpochs(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/a", "/b")
	mustDelegate(t, g, "/a", "team-a")
	mustDelegate(t, g, "/b", "team-b")
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	mustRevoke(t, g, "/a")
	latest := mustReDelegate(t, g, "/a", "team-c")
	if err := g.Restore(snap); err != nil {
		t.Fatalf("Restore of an older snapshot failed: %v", err)
	}
	if epoch, ok := g.Epoch("/b"); !ok || epoch == 0 {
		t.Fatalf("Epoch(/b) after restore = (%d, %v), want a preserved positive epoch", epoch, ok)
	}

	mustRegister(t, g, "/c")
	next := mustDelegate(t, g, "/c", "team-d")
	if next <= latest {
		t.Fatalf("epoch issued after restoring an older snapshot = %d, want it above every epoch already issued (%d)", next, latest)
	}
}

func TestStatsTrackStatesAndReadOnly(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/a", "/a/b", "/c")
	mustDelegate(t, g, "/a", "team-a")
	mustDelegate(t, g, "/a/b", "team-a")
	mustRevoke(t, g, "/a")
	cEpoch := mustDelegate(t, g, "/c", "team-c")
	mustSetLimit(t, g, "/c", "team-c", cEpoch, "cpu.max", "4")

	stats := g.Stats()
	if stats.Nodes != 4 {
		t.Fatalf("Stats.Nodes = %d, want 4", stats.Nodes)
	}
	if stats.Unowned != 1 || stats.Active != 2 || stats.Revoked != 1 {
		t.Fatalf("Stats = %+v, want one unowned, two active and one revoked node", stats)
	}
	if stats.ReadOnly != 2 {
		t.Fatalf("Stats.ReadOnly = %d, want the revoked node and its child", stats.ReadOnly)
	}
	if stats.Limits != 1 {
		t.Fatalf("Stats.Limits = %d, want the single stored limit key", stats.Limits)
	}
	if got := g.Children("/"); !equalStrings(got, []string{"/a", "/c"}) {
		t.Fatalf("root children = %v, want [/a /c]", got)
	}
}

func TestConcurrentRevokeOnlyOneSucceeds(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc")
	grant := mustDelegate(t, g, "/svc", "team-a")

	const racers = 8
	start := make(chan struct{})
	errs := make(chan error, racers)
	epochs := make(chan uint64, racers)
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			epoch, err := g.Revoke("/svc")
			epochs <- epoch
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	close(epochs)

	succeeded := 0
	already := 0
	for err := range errs {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, impl.ErrAlreadyRevoked):
			already++
		default:
			t.Fatalf("unexpected concurrent Revoke error: %v", err)
		}
	}
	var winner uint64
	for epoch := range epochs {
		if epoch != 0 {
			winner = epoch
		}
	}
	if succeeded != 1 || already != racers-1 {
		t.Fatalf("concurrent Revoke outcomes = %d success / %d already revoked, want 1 / %d", succeeded, already, racers-1)
	}
	if winner <= grant {
		t.Fatalf("winning revoke epoch = %d, want it above the grant epoch %d", winner, grant)
	}
	if epoch, ok := g.Epoch("/svc"); !ok || epoch != winner {
		t.Fatalf("Epoch(/svc) after the concurrent revoke = (%d, %v), want (%d, true)", epoch, ok, winner)
	}
	if node := mustNode(t, g, "/svc"); node.State != impl.NodeStateRevoked || !node.ReadOnly {
		t.Fatalf("node after the concurrent revoke = %+v, want it revoked and read only", node)
	}
}

func TestConcurrentReadersSeeWholeNode(t *testing.T) {
	g := newLedger(t)
	mustRegister(t, g, "/svc", "/svc/api")
	grant := mustDelegate(t, g, "/svc", "team-a")

	type observation struct {
		found    bool
		epoch    uint64
		readOnly bool
		state    string
	}
	const readers = 6
	const loops = 150
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				view, err := g.GetNode("/svc")
				if err != nil {
					out <- observation{}
				} else {
					out <- observation{found: true, epoch: view.Epoch, readOnly: view.ReadOnly, state: view.State}
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	revoked := mustRevoke(t, g, "/svc")
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if !obs.found {
			t.Fatal("GetNode lost the node while the revoke was running")
		}
		switch {
		case obs.epoch == grant && !obs.readOnly && obs.state == impl.NodeStateActive:
		case obs.epoch == revoked && obs.readOnly && obs.state == impl.NodeStateRevoked:
		default:
			t.Fatalf("observed a mixed node view: epoch=%d readOnly=%v state=%q", obs.epoch, obs.readOnly, obs.state)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d node views, want %d", seen, readers*loops)
	}
}
