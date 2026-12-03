package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-07"
)

func newScope(t *testing.T) *impl.NamespaceSignalScope {
	t.Helper()
	s := impl.NewNamespaceSignalScope()
	if s == nil {
		t.Fatal("NewNamespaceSignalScope returned nil")
	}
	return s
}

func mustAddNamespace(t *testing.T, s *impl.NamespaceSignalScope, ns, parent string) {
	t.Helper()
	if err := s.AddNamespace(ns, parent); err != nil {
		t.Fatalf("AddNamespace(%q, %q) failed: %v", ns, parent, err)
	}
}

func mustCreateProcess(t *testing.T, s *impl.NamespaceSignalScope, pid int, ns string, parent int) {
	t.Helper()
	if err := s.CreateProcess(pid, ns, parent); err != nil {
		t.Fatalf("CreateProcess(%d, %q, %d) failed: %v", pid, ns, parent, err)
	}
}

func mustMarkInit(t *testing.T, s *impl.NamespaceSignalScope, pid int) {
	t.Helper()
	if err := s.MarkInit(pid); err != nil {
		t.Fatalf("MarkInit(%d) failed: %v", pid, err)
	}
}

func mustRestrict(t *testing.T, s *impl.NamespaceSignalScope, pid int, names ...string) {
	t.Helper()
	layers := make([]impl.ScopeLayer, 0, len(names))
	for _, name := range names {
		layers = append(layers, impl.ScopeLayer{Name: name})
	}
	if err := s.Restrict(pid, layers); err != nil {
		t.Fatalf("Restrict(%d, %v) failed: %v", pid, names, err)
	}
}

func findProcessRecord(t *testing.T, snap impl.Snapshot, ns string, pid int) impl.ProcessRecord {
	t.Helper()
	for _, rec := range snap.Processes {
		if rec.Namespace == ns && rec.PID == pid {
			return rec
		}
	}
	t.Fatalf("process record for %s/%d not found in snapshot", ns, pid)
	return impl.ProcessRecord{}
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

func TestAddNamespaceTree(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")

	if err := s.AddNamespace("root", ""); !errors.Is(err, impl.ErrNamespaceExists) {
		t.Fatalf("duplicate AddNamespace error = %v, want ErrNamespaceExists", err)
	}
	if err := s.AddNamespace("grandchild", "ghost"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("AddNamespace under an unknown parent error = %v, want ErrNamespaceNotFound", err)
	}

	stats := s.Stats()
	if stats.Namespaces != 2 {
		t.Fatalf("Stats.Namespaces = %d, want 2", stats.Namespaces)
	}
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Namespaces) != 2 {
		t.Fatalf("snapshot holds %d namespaces, want 2", len(snap.Namespaces))
	}
	if snap.Namespaces[0] != (impl.NamespaceRecord{Name: "root", Parent: ""}) {
		t.Fatalf("first namespace record = %+v, want root without a parent", snap.Namespaces[0])
	}
	if snap.Namespaces[1] != (impl.NamespaceRecord{Name: "child", Parent: "root"}) {
		t.Fatalf("second namespace record = %+v, want child under root", snap.Namespaces[1])
	}
}

func TestCreateProcessRecordsOwnerAndParent(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 11, "child", 0)
	mustCreateProcess(t, s, 12, "child", 11)

	if err := s.CreateProcess(12, "child", 11); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate CreateProcess error = %v, want ErrProcessExists", err)
	}
	if err := s.CreateProcess(13, "ghost", 0); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("CreateProcess in an unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}
	if err := s.CreateProcess(14, "child", 999); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("CreateProcess with an unknown parent error = %v, want ErrProcessNotFound", err)
	}

	if ns, ok := s.NamespaceOf(12); !ok || ns != "child" {
		t.Fatalf("NamespaceOf(12) = %q/%v, want child", ns, ok)
	}
	if stats := s.Stats(); stats.Processes != 3 {
		t.Fatalf("Stats.Processes = %d, want 3", stats.Processes)
	}
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	rec := findProcessRecord(t, snap, "child", 12)
	if rec.Parent != 11 {
		t.Fatalf("process 12 parent = %d, want 11", rec.Parent)
	}
	if len(rec.Layers) != 0 || rec.Init || rec.Exited {
		t.Fatalf("new process record = %+v, want no layers, not init and alive", rec)
	}
}

func TestSamePIDInTwoNamespaces(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 100, "root", 0)
	mustCreateProcess(t, s, 100, "child", 0)

	if stats := s.Stats(); stats.Processes != 2 {
		t.Fatalf("Stats.Processes = %d, want the same number registered in two namespaces", stats.Processes)
	}
	ns, ok := s.NamespaceOf(100)
	if !ok || ns != "root" {
		t.Fatalf("NamespaceOf(100) = %q/%v, want the first registered namespace root", ns, ok)
	}
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	findProcessRecord(t, snap, "root", 100)
	findProcessRecord(t, snap, "child", 100)

	mustCreateProcess(t, s, 200, "child", 0)
	verdict, err := s.SendSignal(100, 200, 9, 1)
	if err != nil {
		t.Fatalf("SendSignal(100 -> 200) failed: %v", err)
	}
	if !verdict.Allowed || verdict.FromNamespace != "root" || verdict.ToNamespace != "child" {
		t.Fatalf("verdict = %+v, want a delivery from root to child", verdict)
	}
}

func TestSameNamespaceSameDomainAllowed(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 11, "root", 10)

	allowed, reason := s.CheckPair(10, 11)
	if !allowed || reason != impl.ReasonAllowed {
		t.Fatalf("CheckPair(10, 11) = %v/%q, want allowed", allowed, reason)
	}
	verdict, err := s.SendSignal(10, 11, 15, 7)
	if err != nil {
		t.Fatalf("SendSignal(10 -> 11) failed: %v", err)
	}
	if !verdict.Allowed || verdict.Signal != 15 || verdict.Tick != 7 {
		t.Fatalf("verdict = %+v, want an allowed signal 15 at tick 7", verdict)
	}
	if verdict.FromPID != 10 || verdict.ToPID != 11 {
		t.Fatalf("verdict endpoints = %d -> %d, want 10 -> 11", verdict.FromPID, verdict.ToPID)
	}
	stats := s.Stats()
	if stats.Allowed != 1 || stats.Denied != 0 {
		t.Fatalf("Stats = %+v, want one allowed delivery and no denial", stats)
	}
}

func TestDifferentDomainDenied(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 11, "root", 10)
	mustRestrict(t, s, 11, impl.LayerSignals)

	verdict, err := s.SendSignal(10, 11, 9, 1)
	if !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("SendSignal across domains error = %v, want ErrScopeDenied", err)
	}
	if verdict.Allowed || verdict.Reason != impl.ReasonScopeDenied {
		t.Fatalf("verdict = %+v, want a scope denial", verdict)
	}
	if allowed, _ := s.CheckPair(10, 11); allowed {
		t.Fatal("CheckPair reports a cross-domain pair as allowed")
	}
	if _, err := s.SendSignal(11, 10, 9, 2); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("reverse cross-domain SendSignal error = %v, want ErrScopeDenied", err)
	}
	stats := s.Stats()
	if stats.Denied != 2 || stats.Allowed != 0 {
		t.Fatalf("Stats = %+v, want two denials and no allowance", stats)
	}
	if stats.Init != 0 {
		t.Fatalf("Stats.Init = %d, want no init flag after denials", stats.Init)
	}
	if ns, ok := s.NamespaceOf(11); !ok || ns != "root" {
		t.Fatalf("NamespaceOf(11) = %q/%v after denials, want root", ns, ok)
	}
}

func TestInvalidSignalRejected(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 11, "root", 10)

	for _, sig := range []int{0, -9} {
		verdict, err := s.SendSignal(10, 11, sig, 1)
		if !errors.Is(err, impl.ErrInvalidSignal) {
			t.Fatalf("SendSignal with signal %d error = %v, want ErrInvalidSignal", sig, err)
		}
		if verdict.Allowed {
			t.Fatalf("SendSignal with signal %d reported allowed", sig)
		}
	}
	stats := s.Stats()
	if stats.Allowed != 0 || stats.Denied != 0 {
		t.Fatalf("Stats after invalid signals = %+v, want no delivery counters", stats)
	}
}

func TestCrossNamespaceAncestorToDescendantAllowed(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 20, "child", 0)

	allowed, reason := s.CheckPair(10, 20)
	if !allowed || reason != impl.ReasonAllowed {
		t.Fatalf("CheckPair(root -> child) = %v/%q, want allowed", allowed, reason)
	}
	verdict, err := s.SendSignal(10, 20, 9, 5)
	if err != nil {
		t.Fatalf("SendSignal(root -> child) failed: %v", err)
	}
	if !verdict.Allowed || verdict.FromNamespace != "root" || verdict.ToNamespace != "child" {
		t.Fatalf("verdict = %+v, want an allowed root -> child delivery", verdict)
	}
	if stats := s.Stats(); stats.Allowed != 1 {
		t.Fatalf("Stats.Allowed = %d, want 1", stats.Allowed)
	}
}

func TestCrossNamespaceDescendantToAncestorMismatch(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 20, "child", 0)

	verdict, err := s.SendSignal(20, 10, 9, 5)
	if !errors.Is(err, impl.ErrNamespaceMismatch) {
		t.Fatalf("SendSignal(child -> root) error = %v, want ErrNamespaceMismatch", err)
	}
	if verdict.Allowed || verdict.Reason != impl.ReasonNamespaceMismatch {
		t.Fatalf("verdict = %+v, want a namespace mismatch", verdict)
	}
	if stats := s.Stats(); stats.Denied != 1 {
		t.Fatalf("Stats.Denied = %d, want 1", stats.Denied)
	}
}

func TestSiblingNamespacesMismatch(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "left", "root")
	mustAddNamespace(t, s, "right", "root")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 21, "left", 0)
	mustCreateProcess(t, s, 22, "right", 0)

	allowed, reason := s.CheckPair(21, 22)
	if allowed || reason != impl.ReasonNamespaceMismatch {
		t.Fatalf("CheckPair(left -> right) = %v/%q, want a namespace mismatch", allowed, reason)
	}
	if _, err := s.SendSignal(21, 22, 9, 5); !errors.Is(err, impl.ErrNamespaceMismatch) {
		t.Fatalf("SendSignal(left -> right) error = %v, want ErrNamespaceMismatch", err)
	}
	if stats := s.Stats(); stats.Denied != 1 || stats.Allowed != 0 {
		t.Fatalf("Stats = %+v, want one denial and no allowance", stats)
	}
}

func TestInitAncestorSameDomainTerminatesGroup(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 30, "child", 0)
	mustCreateProcess(t, s, 21, "child", 0)
	mustCreateProcess(t, s, 20, "child", 0)
	mustMarkInit(t, s, 20)

	verdict, err := s.SendSignal(10, 20, 9, 50)
	if err != nil {
		t.Fatalf("SendSignal(root -> child init) failed: %v", err)
	}
	if !verdict.Allowed || verdict.ToNamespace != "child" {
		t.Fatalf("verdict = %+v, want an allowed delivery to the child init", verdict)
	}
	if stats := s.Stats(); stats.Allowed != 1 || stats.Collateral != 3 {
		t.Fatalf("Stats = %+v, want one allowance and three collateral records", stats)
	}

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Collateral) != 3 {
		t.Fatalf("snapshot holds %d collateral records, want 3", len(snap.Collateral))
	}
	want := []int{20, 21, 30}
	for i, rec := range snap.Collateral {
		if rec.PID != want[i] {
			t.Fatalf("collateral record %d = pid %d, want %d (ascending order)", i, rec.PID, want[i])
		}
		if rec.Namespace != "child" || rec.InitPID != 20 || rec.Tick != 50 {
			t.Fatalf("collateral record %d = %+v, want child/init 20 at tick 50", i, rec)
		}
	}

	if _, err := s.SendSignal(10, 21, 9, 51); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("SendSignal to a group member after termination error = %v, want ErrProcessNotFound", err)
	}
}

func TestInitAncestorDifferentDomainDenied(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 10, "root", 0)
	mustRestrict(t, s, 10, impl.LayerSignals)
	mustCreateProcess(t, s, 20, "child", 0)
	mustMarkInit(t, s, 20)
	if err := s.MarkInit(20); err != nil {
		t.Fatalf("repeated MarkInit(20) failed: %v", err)
	}
	if err := s.MarkInit(9999); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("MarkInit on an unknown process error = %v, want ErrProcessNotFound", err)
	}

	verdict, err := s.SendSignal(10, 20, 9, 5)
	if !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("SendSignal(restricted ancestor -> init) error = %v, want ErrScopeDenied", err)
	}
	if verdict.Allowed {
		t.Fatal("a denied init delivery reported allowed")
	}
	stats := s.Stats()
	if stats.Init != 1 || stats.Collateral != 0 || stats.Denied != 1 {
		t.Fatalf("Stats = %+v, want the init flag intact, no collateral record and one denial", stats)
	}
	if ns, ok := s.NamespaceOf(20); !ok || ns != "child" {
		t.Fatalf("NamespaceOf(20) = %q/%v after a denied delivery, want child", ns, ok)
	}
}

func TestRestrictLayersGrowInOrder(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustCreateProcess(t, s, 10, "root", 0)

	mustRestrict(t, s, 10, impl.LayerSignals)
	mustRestrict(t, s, 10, impl.LayerSignals)
	mustRestrict(t, s, 10, impl.LayerPtrace, impl.LayerSignals)

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	rec := findProcessRecord(t, snap, "root", 10)
	if !equalStrings(rec.Layers, []string{impl.LayerSignals, impl.LayerPtrace}) {
		t.Fatalf("layers = %v, want [signals ptrace] in registration order", rec.Layers)
	}

	if err := s.Restrict(10, nil); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("Restrict with an empty layer list error = %v, want ErrInvalidLayer", err)
	}
	if err := s.Restrict(10, []impl.ScopeLayer{{Name: ""}}); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("Restrict with a blank layer error = %v, want ErrInvalidLayer", err)
	}
	if err := s.Restrict(10, []impl.ScopeLayer{{Name: impl.LayerMount}, {Name: "bogus"}}); !errors.Is(err, impl.ErrInvalidLayer) {
		t.Fatalf("Restrict with an unknown layer error = %v, want ErrInvalidLayer", err)
	}

	snap, err = s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	rec = findProcessRecord(t, snap, "root", 10)
	if !equalStrings(rec.Layers, []string{impl.LayerSignals, impl.LayerPtrace}) {
		t.Fatalf("layers after rejected Restrict = %v, want the unchanged chain", rec.Layers)
	}

	mustRestrict(t, s, 10, impl.LayerMount)
	snap, err = s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	rec = findProcessRecord(t, snap, "root", 10)
	if !equalStrings(rec.Layers, []string{impl.LayerSignals, impl.LayerPtrace, impl.LayerMount}) {
		t.Fatalf("layers after appending mount = %v, want [signals ptrace mount]", rec.Layers)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 30, "root", 10)
	mustCreateProcess(t, s, 20, "child", 0)
	mustRestrict(t, s, 20, impl.LayerSignals)
	mustMarkInit(t, s, 20)
	if _, err := s.SendSignal(10, 30, 9, 3); err != nil {
		t.Fatalf("SendSignal(root pair) failed: %v", err)
	}
	if _, err := s.SendSignal(30, 20, 9, 4); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("SendSignal(across domains) error = %v, want ErrScopeDenied", err)
	}
	before := s.Stats()

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newScope(t)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if after := restored.Stats(); after != before {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	if ns, ok := restored.NamespaceOf(20); !ok || ns != "child" {
		t.Fatalf("NamespaceOf(20) after Restore = %q/%v, want child", ns, ok)
	}
	if allowed, _ := restored.CheckPair(10, 30); !allowed {
		t.Fatal("restored CheckPair(10, 30) reports a same-domain pair as denied")
	}
	if allowed, reason := restored.CheckPair(30, 20); allowed || reason != impl.ReasonScopeDenied {
		t.Fatalf("restored CheckPair(30, 20) = %v/%q, want a scope denial", allowed, reason)
	}
	if _, err := restored.SendSignal(30, 20, 9, 5); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("restored SendSignal across domains error = %v, want ErrScopeDenied", err)
	}
	restoredSnap, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after Restore failed: %v", err)
	}
	rec := findProcessRecord(t, restoredSnap, "root", 30)
	if rec.Parent != 10 {
		t.Fatalf("restored process 30 parent = %d, want 10", rec.Parent)
	}
	initRec := findProcessRecord(t, restoredSnap, "child", 20)
	if !initRec.Init || !equalStrings(initRec.Layers, []string{impl.LayerSignals}) {
		t.Fatalf("restored init record = %+v, want the init flag and the signals layer", initRec)
	}
}

func TestRestoreRejectsBrokenTree(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 20, "child", 0)
	before := s.Stats()

	good, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	missingParent := good
	missingParent.Namespaces = append([]impl.NamespaceRecord(nil), good.Namespaces...)
	missingParent.Namespaces[1].Parent = "ghost"
	if err := s.Restore(missingParent); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a missing parent error = %v, want ErrInvalidSnapshot", err)
	}

	orphan := good
	orphan.Namespaces = append([]impl.NamespaceRecord(nil), good.Namespaces[:1]...)
	if err := s.Restore(orphan); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with unknown process ownership error = %v, want ErrInvalidSnapshot", err)
	}

	unknownOwner := good
	unknownOwner.Processes = append([]impl.ProcessRecord(nil), good.Processes...)
	unknownOwner.Processes[1].Namespace = "ghost"
	if err := s.Restore(unknownOwner); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a process owned by an unknown namespace error = %v, want ErrInvalidSnapshot", err)
	}

	duplicateNamespace := good
	duplicateNamespace.Namespaces = append(
		append([]impl.NamespaceRecord(nil), good.Namespaces...),
		impl.NamespaceRecord{Name: "root", Parent: ""},
	)
	if err := s.Restore(duplicateNamespace); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a duplicate namespace error = %v, want ErrInvalidSnapshot", err)
	}

	if after := s.Stats(); after != before {
		t.Fatalf("stats after rejected restores = %+v, want the untouched %+v", after, before)
	}
	if ns, ok := s.NamespaceOf(20); !ok || ns != "child" {
		t.Fatalf("NamespaceOf(20) after rejected restores = %q/%v, want child", ns, ok)
	}
}

func TestConcurrentReadersSeeWholeTermination(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 10, "root", 0)
	mustCreateProcess(t, s, 20, "child", 0)
	mustCreateProcess(t, s, 21, "child", 0)
	mustCreateProcess(t, s, 22, "child", 0)
	mustMarkInit(t, s, 20)

	const readers = 8
	const loops = 200
	start := make(chan struct{})
	out := make(chan int, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				out <- s.Stats().Collateral
				runtime.Gosched()
			}
		}()
	}
	close(start)
	if _, err := s.SendSignal(10, 20, 9, 100); err != nil {
		t.Fatalf("SendSignal to the child init failed: %v", err)
	}
	wg.Wait()
	close(out)

	seen := 0
	for collateral := range out {
		seen++
		if collateral != 0 && collateral != 3 {
			t.Fatalf("observed %d collateral records, want 0 or 3", collateral)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d reads, want %d", seen, readers*loops)
	}
	if stats := s.Stats(); stats.Collateral != 3 || stats.Allowed != 1 {
		t.Fatalf("final Stats = %+v, want three collateral records and one allowance", stats)
	}
}
