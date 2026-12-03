package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-09"
)

func newScope(t *testing.T) *impl.SetnsSignalScope {
	t.Helper()
	s := impl.NewSetnsSignalScope()
	if s == nil {
		t.Fatal("NewSetnsSignalScope returned nil")
	}
	return s
}

func mustAddNamespace(t *testing.T, s *impl.SetnsSignalScope, name, parent string) {
	t.Helper()
	if err := s.AddNamespace(name, parent); err != nil {
		t.Fatalf("AddNamespace(%q, %q) failed: %v", name, parent, err)
	}
}

func mustCreateProcess(t *testing.T, s *impl.SetnsSignalScope, pid int, ns string, parent int) {
	t.Helper()
	if err := s.CreateProcess(pid, ns, parent); err != nil {
		t.Fatalf("CreateProcess(%d, %q, %d) failed: %v", pid, ns, parent, err)
	}
}

func mustRestrict(t *testing.T, s *impl.SetnsSignalScope, pid int, layers []impl.ScopeLayer) {
	t.Helper()
	if err := s.Restrict(pid, layers); err != nil {
		t.Fatalf("Restrict(%d, %+v) failed: %v", pid, layers, err)
	}
}

func mustEnter(t *testing.T, s *impl.SetnsSignalScope, pid int, ns string) impl.DomainView {
	t.Helper()
	view, err := s.EnterNamespace(pid, ns)
	if err != nil {
		t.Fatalf("EnterNamespace(%d, %q) failed: %v", pid, ns, err)
	}
	return view
}

func mustAllow(t *testing.T, s *impl.SetnsSignalScope, from, to, sig int, tick int64) impl.Verdict {
	t.Helper()
	verdict, err := s.SendSignal(from, to, sig, tick)
	if err != nil {
		t.Fatalf("SendSignal(%d, %d, %d, %d) failed: %v", from, to, sig, tick, err)
	}
	if !verdict.Allowed {
		t.Fatalf("SendSignal(%d, %d, %d, %d) returned Allowed=false", from, to, sig, tick)
	}
	return verdict
}

func mustDenySignal(t *testing.T, s *impl.SetnsSignalScope, from, to, sig int, tick int64) impl.Verdict {
	t.Helper()
	verdict, err := s.SendSignal(from, to, sig, tick)
	if !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("SendSignal(%d, %d, %d, %d) error = %v, want ErrScopeDenied", from, to, sig, tick, err)
	}
	if verdict.Allowed {
		t.Fatalf("SendSignal(%d, %d, %d, %d) denied but reported Allowed=true", from, to, sig, tick)
	}
	return verdict
}

func TestAddNamespaceBuildsValidatedTree(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustAddNamespace(t, s, "leaf", "child")
	mustAddNamespace(t, s, "root2", "")

	if err := s.AddNamespace("child", "root"); err == nil {
		t.Fatal("AddNamespace with an already registered name succeeded, want rejection")
	}
	if err := s.AddNamespace("", "root"); err == nil {
		t.Fatal("AddNamespace with a blank name succeeded, want rejection")
	}
	if err := s.AddNamespace("orphan", "ghost"); err == nil {
		t.Fatal("AddNamespace under a missing parent succeeded, want rejection")
	}
	if err := s.AddNamespace("loop", "loop"); err == nil {
		t.Fatal("AddNamespace with itself as parent succeeded, want rejection")
	}
	if stats := s.Stats(); stats.Namespaces != 4 {
		t.Fatalf("Stats().Namespaces = %d, want 4 after the rejected registrations", stats.Namespaces)
	}
}

func TestCreateProcessValidatesNamespaceAndParent(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 10, "root", 0)

	if err := s.CreateProcess(11, "ghost", 10); err == nil {
		t.Fatal("CreateProcess in an unknown namespace succeeded, want rejection")
	}
	if err := s.CreateProcess(11, "root", 99); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("CreateProcess with an unknown parent error = %v, want ErrProcessNotFound", err)
	}
	if err := s.CreateProcess(11, "root", 11); err == nil {
		t.Fatal("CreateProcess with itself as parent succeeded, want rejection")
	}
	if err := s.CreateProcess(10, "child", 0); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("CreateProcess with a duplicate process number error = %v, want ErrProcessNotFound", err)
	}
	if _, err := s.DomainOf(11); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("DomainOf(11) after rejected registrations error = %v, want ErrProcessNotFound", err)
	}
	if stats := s.Stats(); stats.Processes != 1 {
		t.Fatalf("Stats().Processes = %d, want 1", stats.Processes)
	}

	mustCreateProcess(t, s, 11, "child", 10)
	view, err := s.DomainOf(11)
	if err != nil {
		t.Fatalf("DomainOf(11) failed: %v", err)
	}
	if view.Namespace != "child" || view.Parent != 10 {
		t.Fatalf("process view = %+v, want the child namespace under parent 10", view)
	}
}

func TestRestrictRejectsInvalidLayerKeepsDomain(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustCreateProcess(t, s, 20, "root", 0)
	before, err := s.DomainOf(20)
	if err != nil {
		t.Fatalf("DomainOf(20) failed: %v", err)
	}

	if err := s.Restrict(20, []impl.ScopeLayer{{Name: " ", Signals: []int{9}}}); err == nil {
		t.Fatal("Restrict with a blank layer name succeeded, want rejection")
	}
	if err := s.Restrict(20, []impl.ScopeLayer{{Name: "seccomp", Signals: []int{0}}}); err == nil {
		t.Fatal("Restrict with signal 0 succeeded, want rejection")
	}
	if err := s.Restrict(20, []impl.ScopeLayer{{Name: "seccomp", Signals: []int{-3}}}); err == nil {
		t.Fatal("Restrict with a negative signal succeeded, want rejection")
	}
	afterReject, err := s.DomainOf(20)
	if err != nil {
		t.Fatalf("DomainOf(20) after rejected layers failed: %v", err)
	}
	if afterReject.Fingerprint != before.Fingerprint {
		t.Fatalf("a rejected Restrict changed the domain: %q -> %q", before.Fingerprint, afterReject.Fingerprint)
	}
	if err := s.Restrict(70, []impl.ScopeLayer{{Name: "seccomp", Signals: []int{9}}}); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Restrict on an unknown process error = %v, want ErrProcessNotFound", err)
	}

	mustRestrict(t, s, 20, []impl.ScopeLayer{{Name: "seccomp", Signals: []int{9}}})
	view, err := s.DomainOf(20)
	if err != nil {
		t.Fatalf("DomainOf(20) after Restrict failed: %v", err)
	}
	if view.Fingerprint == before.Fingerprint {
		t.Fatal("an accepted Restrict left the domain fingerprint unchanged")
	}
	if !view.Restricted || len(view.Signals) != 1 || view.Signals[0] != 9 {
		t.Fatalf("restricted domain = restricted %v with signals %v, want only signal 9", view.Restricted, view.Signals)
	}

	mustRestrict(t, s, 20, []impl.ScopeLayer{{Name: "seccomp", Signals: []int{9}}})
	again, err := s.DomainOf(20)
	if err != nil {
		t.Fatalf("DomainOf(20) after repeated Restrict failed: %v", err)
	}
	if again.Fingerprint != view.Fingerprint || len(again.Layers) != len(view.Layers) {
		t.Fatalf("repeated Restrict changed the domain: %+v -> %+v", view, again)
	}
}

func TestRestrictOnlyNarrowsSignalSet(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustCreateProcess(t, s, 30, "root", 0)
	mustCreateProcess(t, s, 31, "root", 0)

	mustRestrict(t, s, 30, []impl.ScopeLayer{{Name: "first", Signals: []int{9, 15}}})
	mustAllow(t, s, 30, 31, 9, 1)
	mustAllow(t, s, 30, 31, 15, 2)

	mustRestrict(t, s, 30, []impl.ScopeLayer{{Name: "second", Signals: []int{15, 18}}})
	mustAllow(t, s, 30, 31, 15, 3)
	mustDenySignal(t, s, 30, 31, 9, 4)
	mustDenySignal(t, s, 30, 31, 18, 5)

	view, err := s.DomainOf(30)
	if err != nil {
		t.Fatalf("DomainOf(30) failed: %v", err)
	}
	if !view.Restricted || len(view.Signals) != 1 || view.Signals[0] != 15 {
		t.Fatalf("domain after two layers = restricted %v with signals %v, want only signal 15", view.Restricted, view.Signals)
	}
	if len(view.Layers) != 2 {
		t.Fatalf("domain carries %d layers, want 2", len(view.Layers))
	}
}

func TestEnterNamespaceSwitchesDomainAndRecords(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 40, "root", 0)
	mustRestrict(t, s, 40, []impl.ScopeLayer{{Name: "seccomp", Signals: []int{9}}})
	before, err := s.DomainOf(40)
	if err != nil {
		t.Fatalf("DomainOf(40) failed: %v", err)
	}

	view := mustEnter(t, s, 40, "child")
	if view.Namespace != "child" {
		t.Fatalf("switched domain namespace = %q, want child", view.Namespace)
	}
	if view.Fingerprint == before.Fingerprint {
		t.Fatal("the domain fingerprint did not change with the namespace")
	}
	if !view.Restricted || len(view.Signals) != 1 || view.Signals[0] != 9 {
		t.Fatalf("switched domain = restricted %v with signals %v, want signal 9 to survive", view.Restricted, view.Signals)
	}

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Switches) != 1 {
		t.Fatalf("snapshot carries %d switch records, want 1", len(snap.Switches))
	}
	rec := snap.Switches[0]
	if rec.PID != 40 || rec.FromNS != "root" || rec.ToNS != "child" || !rec.OK {
		t.Fatalf("switch record = %+v, want an accepted root -> child move of process 40", rec)
	}
	if rec.FromDomain != before.Fingerprint || rec.ToDomain != view.Fingerprint {
		t.Fatalf("switch record fingerprints = %q -> %q, want %q -> %q", rec.FromDomain, rec.ToDomain, before.Fingerprint, view.Fingerprint)
	}
	if stats := s.Stats(); stats.Switches != 1 || stats.SwitchFailures != 0 {
		t.Fatalf("Stats = %+v, want one successful switch and no failure", stats)
	}
}

func TestEnterNamespaceRejectsUnknownWithoutSideEffects(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 50, "root", 0)
	before, err := s.DomainOf(50)
	if err != nil {
		t.Fatalf("DomainOf(50) failed: %v", err)
	}

	if _, err := s.EnterNamespace(50, "ghost"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("EnterNamespace into an unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}
	if _, err := s.EnterNamespace(99, "child"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("EnterNamespace of an unknown process error = %v, want ErrProcessNotFound", err)
	}
	after, err := s.DomainOf(50)
	if err != nil {
		t.Fatalf("DomainOf(50) after rejected switches failed: %v", err)
	}
	if after.Namespace != "root" || after.Fingerprint != before.Fingerprint {
		t.Fatalf("a rejected switch changed the domain: %+v", after)
	}
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Switches) != 0 {
		t.Fatalf("rejected switches left %d records, want none", len(snap.Switches))
	}
	if stats := s.Stats(); stats.Switches != 0 || stats.SwitchFailures != 0 {
		t.Fatalf("Stats = %+v, want no successful and no failed switches", stats)
	}
}

func TestOldDomainStopsScopeAfterSwitch(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "alpha", "root")
	mustAddNamespace(t, s, "beta", "root")
	mustCreateProcess(t, s, 60, "root", 0)
	mustCreateProcess(t, s, 61, "alpha", 60)
	mustCreateProcess(t, s, 62, "beta", 60)

	mustAllow(t, s, 60, 62, 9, 1)
	mustAllow(t, s, 60, 61, 9, 2)

	mustEnter(t, s, 60, "alpha")
	mustAllow(t, s, 60, 61, 9, 3)
	mustDenySignal(t, s, 60, 62, 9, 4)
}

func TestSignalDirectionFollowsNamespaceChain(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "alpha", "root")
	mustAddNamespace(t, s, "deep", "alpha")
	mustAddNamespace(t, s, "beta", "root")
	mustCreateProcess(t, s, 70, "root", 0)
	mustCreateProcess(t, s, 71, "alpha", 70)
	mustCreateProcess(t, s, 72, "deep", 71)
	mustCreateProcess(t, s, 73, "alpha", 70)
	mustCreateProcess(t, s, 74, "beta", 70)

	mustAllow(t, s, 70, 72, 15, 1)
	mustAllow(t, s, 71, 72, 15, 2)
	mustAllow(t, s, 71, 73, 15, 3)
	mustDenySignal(t, s, 72, 71, 15, 4)
	mustDenySignal(t, s, 71, 70, 15, 5)
	mustDenySignal(t, s, 73, 74, 15, 6)

	if _, err := s.SendSignal(70, 999, 15, 7); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("SendSignal to an unknown target error = %v, want ErrProcessNotFound", err)
	}
	if _, err := s.SendSignal(999, 70, 15, 8); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("SendSignal from an unknown sender error = %v, want ErrProcessNotFound", err)
	}
}

func TestSignalVerdictAndCounters(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustCreateProcess(t, s, 80, "root", 0)
	mustCreateProcess(t, s, 81, "root", 0)
	mustRestrict(t, s, 80, []impl.ScopeLayer{{Name: "seccomp", Signals: []int{9}}})

	allowed := mustAllow(t, s, 80, 81, 9, 10)
	if allowed.FromDomain == "" || allowed.ToDomain == "" {
		t.Fatalf("allowed verdict lacks domain fingerprints: %+v", allowed)
	}
	if allowed.Reason == "" {
		t.Fatalf("allowed verdict lacks a reason: %+v", allowed)
	}
	if allowed.Signal != 9 || allowed.Tick != 10 || allowed.FromPID != 80 || allowed.ToPID != 81 {
		t.Fatalf("allowed verdict = %+v, want signal 9 at tick 10 from 80 to 81", allowed)
	}

	denied := mustDenySignal(t, s, 80, 81, 15, 11)
	if denied.Reason == "" {
		t.Fatalf("denied verdict lacks a reason: %+v", denied)
	}
	if stats := s.Stats(); stats.Allowed != 1 || stats.Denied != 1 {
		t.Fatalf("Stats = %+v, want one allowed and one denied delivery", stats)
	}

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Signals) != 2 {
		t.Fatalf("snapshot carries %d delivery records, want 2", len(snap.Signals))
	}
	if !snap.Signals[0].Allowed || snap.Signals[1].Allowed {
		t.Fatalf("delivery records = %+v, want the first allowed and the second denied", snap.Signals)
	}
	if snap.Signals[0].Signal != 9 || snap.Signals[1].Signal != 15 {
		t.Fatalf("delivery records = %+v, want signals 9 then 15", snap.Signals)
	}
}

func TestCheckPairIsReadOnly(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 90, "root", 0)
	mustCreateProcess(t, s, 91, "child", 90)

	before := s.Stats()
	ok, reason := s.CheckPair(90, 91)
	if !ok || reason == "" {
		t.Fatalf("CheckPair(90, 91) = %v/%q, want an allowed pair with a reason", ok, reason)
	}
	okAgain, reasonAgain := s.CheckPair(90, 91)
	if okAgain != ok || reasonAgain != reason {
		t.Fatalf("repeated CheckPair = %v/%q, want %v/%q", okAgain, reasonAgain, ok, reason)
	}
	after := s.Stats()
	if after != before {
		t.Fatalf("CheckPair changed the counters: %+v -> %+v", before, after)
	}
	if snap, err := s.Snapshot(); err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	} else if len(snap.Signals) != 0 {
		t.Fatalf("CheckPair left %d delivery records, want none", len(snap.Signals))
	}

	reverse, reverseReason := s.CheckPair(91, 90)
	if reverse || reverseReason == "" {
		t.Fatalf("CheckPair(91, 90) = %v/%q, want a denied pair with a reason", reverse, reverseReason)
	}
	if unknown, _ := s.CheckPair(999, 91); unknown {
		t.Fatal("CheckPair with an unknown sender reported an allowed pair")
	}

	mustAllow(t, s, 90, 91, 9, 1)
	if okAfterSend, _ := s.CheckPair(90, 91); !okAfterSend {
		t.Fatal("CheckPair disagrees with an accepted delivery")
	}
	mustEnter(t, s, 90, "child")
	if okSameNamespace, _ := s.CheckPair(90, 91); !okSameNamespace {
		t.Fatal("CheckPair did not follow the namespace switch")
	}
}

func TestRepeatedEnterNamespaceIsIdempotent(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustAddNamespace(t, s, "deep", "child")
	mustCreateProcess(t, s, 100, "root", 0)

	first := mustEnter(t, s, 100, "child")
	second := mustEnter(t, s, 100, "child")
	if second.Namespace != "child" || second.Fingerprint != first.Fingerprint {
		t.Fatalf("repeated switch = %+v, want the unchanged child domain %+v", second, first)
	}
	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Switches) != 1 {
		t.Fatalf("repeated switch left %d records, want 1", len(snap.Switches))
	}
	if stats := s.Stats(); stats.Switches != 1 {
		t.Fatalf("Stats().Switches = %d, want 1", stats.Switches)
	}

	third := mustEnter(t, s, 100, "deep")
	if third.Namespace != "deep" {
		t.Fatalf("switch to a deeper namespace landed in %q, want deep", third.Namespace)
	}
	if stats := s.Stats(); stats.Switches != 2 {
		t.Fatalf("Stats().Switches = %d, want 2 after the deeper switch", stats.Switches)
	}
}

func TestFailedSwitchThenSuccessUsesLast(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 110, "root", 0)

	if _, err := s.EnterNamespace(110, "ghost"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("EnterNamespace into an unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}
	view := mustEnter(t, s, 110, "child")
	if view.Namespace != "child" {
		t.Fatalf("switch landed in %q, want child", view.Namespace)
	}
	current, err := s.DomainOf(110)
	if err != nil {
		t.Fatalf("DomainOf(110) failed: %v", err)
	}
	if current.Namespace != "child" || current.Fingerprint != view.Fingerprint {
		t.Fatalf("domain after the successful switch = %+v, want the last successful domain", current)
	}
	if stats := s.Stats(); stats.Switches != 1 || stats.SwitchFailures != 0 {
		t.Fatalf("Stats = %+v, want one success and no recompute failure", stats)
	}
}

func TestSnapshotRestoreKeepsDomainAndAudit(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "alpha", "root")
	mustAddNamespace(t, s, "deep", "alpha")
	mustCreateProcess(t, s, 120, "root", 0)
	mustCreateProcess(t, s, 121, "alpha", 120)
	mustCreateProcess(t, s, 122, "alpha", 120)
	mustEnter(t, s, 120, "alpha")
	mustRestrict(t, s, 120, []impl.ScopeLayer{{Name: "seccomp", Signals: []int{9}}})
	mustAllow(t, s, 120, 121, 9, 1)

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	wantView, err := s.DomainOf(120)
	if err != nil {
		t.Fatalf("DomainOf(120) failed: %v", err)
	}
	wantStats := s.Stats()

	mustEnter(t, s, 121, "deep")
	mustDenySignal(t, s, 120, 121, 15, 2)

	fresh := newScope(t)
	if err := fresh.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gotView, err := fresh.DomainOf(120)
	if err != nil {
		t.Fatalf("DomainOf(120) after Restore failed: %v", err)
	}
	if gotView.Namespace != wantView.Namespace || gotView.Fingerprint != wantView.Fingerprint {
		t.Fatalf("restored domain = %+v, want %+v", gotView, wantView)
	}
	if gotStats := fresh.Stats(); gotStats != wantStats {
		t.Fatalf("restored Stats = %+v, want %+v", gotStats, wantStats)
	}
	restored, err := fresh.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after Restore failed: %v", err)
	}
	if len(restored.Switches) != 1 || len(restored.Signals) != 1 {
		t.Fatalf("restored snapshot = %d switches and %d deliveries, want 1 and 1", len(restored.Switches), len(restored.Signals))
	}

	if err := fresh.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	again, err := fresh.DomainOf(120)
	if err != nil {
		t.Fatalf("DomainOf(120) after repeated Restore failed: %v", err)
	}
	if again.Fingerprint != wantView.Fingerprint {
		t.Fatalf("repeated Restore changed the domain: %q, want %q", again.Fingerprint, wantView.Fingerprint)
	}
	mustAllow(t, fresh, 120, 121, 9, 3)
	mustDenySignal(t, fresh, 120, 121, 15, 4)
}

func TestRestoreRejectsBrokenSnapshot(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustCreateProcess(t, s, 130, "root", 0)
	mustEnter(t, s, 130, "child")

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	missing := snap
	missing.Switches = nil
	if err := s.Restore(missing); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore without the switch records error = %v, want ErrInvalidSnapshot", err)
	}
	view, err := s.DomainOf(130)
	if err != nil {
		t.Fatalf("DomainOf(130) after rejected Restore failed: %v", err)
	}
	if view.Namespace != "child" {
		t.Fatalf("rejected Restore moved the process to %q, want child", view.Namespace)
	}

	broken := snap
	broken.Namespaces = append([]impl.NamespaceRecord(nil), snap.Namespaces...)
	for i := range broken.Namespaces {
		if broken.Namespaces[i].Name == "child" {
			broken.Namespaces[i].Parent = "ghost"
		}
	}
	if err := s.Restore(broken); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a broken namespace tree error = %v, want ErrInvalidSnapshot", err)
	}
	if after, err := s.DomainOf(130); err != nil || after.Namespace != "child" {
		t.Fatalf("rejected Restore changed the live domain: %+v/%v", after, err)
	}

	fresh := newScope(t)
	if err := fresh.Restore(snap); err != nil {
		t.Fatalf("Restore of the intact snapshot failed: %v", err)
	}
}

func TestConcurrentReadersSeeWholeDomain(t *testing.T) {
	s := newScope(t)
	mustAddNamespace(t, s, "root", "")
	mustAddNamespace(t, s, "child", "root")
	mustAddNamespace(t, s, "deep", "child")
	mustCreateProcess(t, s, 140, "root", 0)
	mustCreateProcess(t, s, 141, "child", 140)

	oldView, err := s.DomainOf(140)
	if err != nil {
		t.Fatalf("DomainOf(140) failed: %v", err)
	}

	type observation struct {
		namespace   string
		fingerprint string
		layers      int
		err         error
	}
	const readers = 6
	const loops = 120
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				view, err := s.DomainOf(140)
				out <- observation{namespace: view.Namespace, fingerprint: view.Fingerprint, layers: len(view.Layers), err: err}
			}
		}()
	}
	close(start)
	mustEnter(t, s, 140, "child")
	wg.Wait()
	close(out)

	finalView, err := s.DomainOf(140)
	if err != nil {
		t.Fatalf("DomainOf(140) after the switch failed: %v", err)
	}
	if finalView.Namespace != "child" {
		t.Fatalf("switch landed in %q, want child", finalView.Namespace)
	}
	seen := 0
	for obs := range out {
		seen++
		if obs.err != nil {
			t.Fatalf("concurrent DomainOf failed: %v", obs.err)
		}
		if obs.namespace == oldView.Namespace && obs.fingerprint == oldView.Fingerprint && obs.layers == len(oldView.Layers) {
			continue
		}
		if obs.namespace == finalView.Namespace && obs.fingerprint == finalView.Fingerprint && obs.layers == len(finalView.Layers) {
			continue
		}
		t.Fatalf("observed a mixed domain view %q/%s with %d layers", obs.namespace, obs.fingerprint, obs.layers)
	}
	if seen != readers*loops {
		t.Fatalf("observed %d domain views, want %d", seen, readers*loops)
	}
}
