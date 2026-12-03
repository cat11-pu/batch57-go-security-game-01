package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-16"
)

func newSet(t *testing.T, maxDialogs int) *impl.SipEarlyDialogSet {
	t.Helper()
	s := impl.NewSipEarlyDialogSet(maxDialogs)
	if s == nil {
		t.Fatal("NewSipEarlyDialogSet returned nil")
	}
	return s
}

func mustProvisional(t *testing.T, s *impl.SipEarlyDialogSet, callID, localTag, remoteTag string, cseq int, route ...string) {
	t.Helper()
	if err := s.OnProvisional(callID, localTag, remoteTag, cseq, route); err != nil {
		t.Fatalf("OnProvisional(%q, %q, %q, %d, %v) failed: %v", callID, localTag, remoteTag, cseq, route, err)
	}
}

func mustFinal2xx(t *testing.T, s *impl.SipEarlyDialogSet, callID, localTag, remoteTag string, cseq int) {
	t.Helper()
	if err := s.OnFinal2xx(callID, localTag, remoteTag, cseq); err != nil {
		t.Fatalf("OnFinal2xx(%q, %q, %q, %d) failed: %v", callID, localTag, remoteTag, cseq, err)
	}
}

func mustState(t *testing.T, s *impl.SipEarlyDialogSet, callID, localTag, remoteTag string) impl.DialogState {
	t.Helper()
	st, err := s.State(callID, localTag, remoteTag)
	if err != nil {
		t.Fatalf("State(%q, %q, %q) failed: %v", callID, localTag, remoteTag, err)
	}
	return st
}

func mustMatch(t *testing.T, s *impl.SipEarlyDialogSet, callID, localTag, remoteTag string) impl.DialogView {
	t.Helper()
	v, err := s.Match(callID, localTag, remoteTag)
	if err != nil {
		t.Fatalf("Match(%q, %q, %q) failed: %v", callID, localTag, remoteTag, err)
	}
	return v
}

func TestProvisionalOpensOneDialogPerRemoteTag(t *testing.T) {
	s := newSet(t, 4)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10, "sip:a.example;lr")
	mustProvisional(t, s, "call-1", "lt-1", "rt-b", 20, "sip:b.example;lr")

	viewA := mustMatch(t, s, "call-1", "lt-1", "rt-a")
	if viewA.LocalCSeq != 10 {
		t.Fatalf("branch rt-a local CSeq = %d, want 10", viewA.LocalCSeq)
	}
	if viewA.State != impl.DialogEarly {
		t.Fatalf("branch rt-a state = %q, want %q", viewA.State, impl.DialogEarly)
	}
	if len(viewA.RecordRoute) != 1 || viewA.RecordRoute[0] != "sip:a.example;lr" {
		t.Fatalf("branch rt-a route set = %v, want the a route", viewA.RecordRoute)
	}

	viewB := mustMatch(t, s, "call-1", "lt-1", "rt-b")
	if viewB.LocalCSeq != 20 {
		t.Fatalf("branch rt-b local CSeq = %d, want 20", viewB.LocalCSeq)
	}
	if len(viewB.RecordRoute) != 1 || viewB.RecordRoute[0] != "sip:b.example;lr" {
		t.Fatalf("branch rt-b route set = %v, want the b route", viewB.RecordRoute)
	}

	// Tags compare literally, so a different case is a different dialog.
	mustProvisional(t, s, "call-1", "lt-1", "RT-A", 30, "sip:c.example;lr")
	if st := mustState(t, s, "call-1", "lt-1", "RT-A"); st != impl.DialogEarly {
		t.Fatalf("upper-case branch state = %q, want %q", st, impl.DialogEarly)
	}

	branches, err := s.Branches("call-1", "lt-1")
	if err != nil {
		t.Fatalf("Branches failed: %v", err)
	}
	if len(branches) != 3 {
		t.Fatalf("Branches length = %d, want 3", len(branches))
	}
	wantOrder := []string{"RT-A", "rt-a", "rt-b"}
	for i, want := range wantOrder {
		if branches[i].RemoteTag != want {
			t.Fatalf("Branches[%d].RemoteTag = %q, want %q", i, branches[i].RemoteTag, want)
		}
	}
	if stats := s.Stats(); stats.Dialogs != 3 {
		t.Fatalf("Stats.Dialogs = %d, want 3", stats.Dialogs)
	}
}

func TestProvisionalRejectsBlankIdentity(t *testing.T) {
	s := newSet(t, 4)
	if err := s.OnProvisional("", "lt-1", "rt-a", 10, nil); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("blank call identifier error = %v, want ErrInvalidIdentity", err)
	}
	if err := s.OnProvisional("call-1", "", "rt-a", 10, nil); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("blank local tag error = %v, want ErrInvalidIdentity", err)
	}
	if err := s.OnProvisional("call-1", "lt-1", "", 10, nil); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("blank remote tag error = %v, want ErrInvalidIdentity", err)
	}
	if _, err := s.Match("", "lt-1", "rt-a"); !errors.Is(err, impl.ErrInvalidIdentity) {
		t.Fatalf("Match with a blank call identifier error = %v, want ErrInvalidIdentity", err)
	}
	if stats := s.Stats(); stats.Dialogs != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats after blank identities = %+v, want an empty set", stats)
	}
}

func TestProvisionalOutOfOrderKeepsRecordedCSeq(t *testing.T) {
	s := newSet(t, 2)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10, "sip:a.example;lr")

	err := s.OnProvisional("call-1", "lt-1", "rt-a", 9, []string{"sip:stale.example;lr"})
	if !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("stale provisional error = %v, want ErrOutOfOrder", err)
	}
	view := mustMatch(t, s, "call-1", "lt-1", "rt-a")
	if view.LocalCSeq != 10 {
		t.Fatalf("local CSeq after the stale response = %d, want 10", view.LocalCSeq)
	}
	if len(view.RecordRoute) != 1 || view.RecordRoute[0] != "sip:a.example;lr" {
		t.Fatalf("route set after the stale response = %v, want the original a route", view.RecordRoute)
	}
	if st := mustState(t, s, "call-1", "lt-1", "rt-a"); st != impl.DialogEarly {
		t.Fatalf("state after the stale response = %q, want %q", st, impl.DialogEarly)
	}
	if stats := s.Stats(); stats.Rejected != 1 {
		t.Fatalf("Stats.Rejected = %d, want 1", stats.Rejected)
	}
}

func TestFinal2xxConfirmsOneBranchAndEndsTheOther(t *testing.T) {
	s := newSet(t, 4)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10, "sip:a.example;lr")
	mustProvisional(t, s, "call-1", "lt-1", "rt-b", 20, "sip:b.example;lr")
	mustFinal2xx(t, s, "call-1", "lt-1", "rt-a", 10)

	confirmed := mustMatch(t, s, "call-1", "lt-1", "rt-a")
	if confirmed.State != impl.DialogConfirmed {
		t.Fatalf("winning branch state = %q, want %q", confirmed.State, impl.DialogConfirmed)
	}
	if confirmed.Reason != "" {
		t.Fatalf("winning branch reason = %q, want an empty reason", confirmed.Reason)
	}
	if len(confirmed.RecordRoute) != 1 || confirmed.RecordRoute[0] != "sip:a.example;lr" {
		t.Fatalf("winning branch route set = %v, want the a route", confirmed.RecordRoute)
	}

	lost := mustMatch(t, s, "call-1", "lt-1", "rt-b")
	if lost.State != impl.DialogTerminated {
		t.Fatalf("losing branch state = %q, want %q", lost.State, impl.DialogTerminated)
	}
	if lost.Reason == "" {
		t.Fatal("losing branch carries no termination reason")
	}
	if len(lost.RecordRoute) != 1 || lost.RecordRoute[0] != "sip:b.example;lr" {
		t.Fatalf("losing branch route set = %v, want the b route", lost.RecordRoute)
	}

	branches, err := s.Branches("call-1", "lt-1")
	if err != nil {
		t.Fatalf("Branches failed: %v", err)
	}
	if len(branches) != 2 {
		t.Fatalf("Branches length = %d, want 2", len(branches))
	}
	if branches[0].RemoteTag != "rt-a" || branches[0].State != impl.DialogConfirmed {
		t.Fatalf("Branches[0] = %+v, want rt-a confirmed", branches[0])
	}
	if branches[1].RemoteTag != "rt-b" || branches[1].State != impl.DialogTerminated {
		t.Fatalf("Branches[1] = %+v, want rt-b terminated", branches[1])
	}

	stats := s.Stats()
	if stats.Dialogs != 2 || stats.Confirmed != 1 || stats.Terminated != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want two dialogs with one confirmed and one terminated", stats)
	}
}

func TestFinal2xxOnLosingBranchReportsTerminated(t *testing.T) {
	s := newSet(t, 4)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10)
	mustProvisional(t, s, "call-1", "lt-1", "rt-b", 20)
	mustFinal2xx(t, s, "call-1", "lt-1", "rt-a", 10)

	if err := s.OnFinal2xx("call-1", "lt-1", "rt-b", 20); !errors.Is(err, impl.ErrDialogTerminated) {
		t.Fatalf("2xx on the losing branch error = %v, want ErrDialogTerminated", err)
	}
	if st := mustState(t, s, "call-1", "lt-1", "rt-a"); st != impl.DialogConfirmed {
		t.Fatalf("winning branch state after the stray 2xx = %q, want %q", st, impl.DialogConfirmed)
	}
	stats := s.Stats()
	if stats.Confirmed != 1 || stats.Terminated != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats after the stray 2xx = %+v, want one confirmed, one terminated and one rejection", stats)
	}
}

func TestFinal2xxForUnknownDialogReportsNotFound(t *testing.T) {
	s := newSet(t, 2)
	if err := s.OnFinal2xx("call-x", "lt-x", "rt-x", 10); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("2xx for an unknown triple error = %v, want ErrDialogNotFound", err)
	}
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10)
	if err := s.OnFinal2xx("call-1", "lt-1", "rt-other", 10); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("2xx for an unopened branch error = %v, want ErrDialogNotFound", err)
	}
	if st := mustState(t, s, "call-1", "lt-1", "rt-a"); st != impl.DialogEarly {
		t.Fatalf("existing branch state = %q, want %q", st, impl.DialogEarly)
	}
	stats := s.Stats()
	if stats.Dialogs != 1 || stats.Confirmed != 0 || stats.Rejected != 2 {
		t.Fatalf("Stats after unknown 2xx responses = %+v, want one early dialog and two rejections", stats)
	}
}

func TestRepeatedFinal2xxConfirmsOnlyOnce(t *testing.T) {
	s := newSet(t, 4)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10)
	mustProvisional(t, s, "call-1", "lt-1", "rt-b", 20)
	mustFinal2xx(t, s, "call-1", "lt-1", "rt-a", 10)
	mustFinal2xx(t, s, "call-1", "lt-1", "rt-a", 10)
	mustFinal2xx(t, s, "call-1", "lt-1", "rt-a", 10)

	stats := s.Stats()
	if stats.Dialogs != 2 || stats.Confirmed != 1 || stats.Terminated != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats after repeated 2xx = %+v, want one confirmed and one terminated", stats)
	}
	if st := mustState(t, s, "call-1", "lt-1", "rt-b"); st != impl.DialogTerminated {
		t.Fatalf("losing branch state after repeated 2xx = %q, want %q", st, impl.DialogTerminated)
	}
}

func TestAckNeedsTheConfirmedBranch(t *testing.T) {
	s := newSet(t, 4)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10)
	mustFinal2xx(t, s, "call-1", "lt-1", "rt-a", 10)
	if err := s.OnAck("call-1", "lt-1", "rt-a", 10); err != nil {
		t.Fatalf("ACK on the confirmed branch failed: %v", err)
	}

	mustProvisional(t, s, "call-2", "lt-2", "rt-b", 20)
	if err := s.OnAck("call-2", "lt-2", "rt-b", 20); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("ACK on an early branch error = %v, want ErrDialogNotFound", err)
	}
	if st := mustState(t, s, "call-2", "lt-2", "rt-b"); st != impl.DialogEarly {
		t.Fatalf("early branch state after a refused ACK = %q, want %q", st, impl.DialogEarly)
	}

	if err := s.OnAck("call-3", "lt-3", "rt-c", 30); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("ACK for an unknown triple error = %v, want ErrDialogNotFound", err)
	}
	stats := s.Stats()
	if stats.Dialogs != 2 || stats.Confirmed != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats after the ACK attempts = %+v, want two dialogs, one confirmed and two rejections", stats)
	}
}

func TestAckForUnknownTripleLeavesNoDialog(t *testing.T) {
	s := newSet(t, 2)
	if err := s.OnAck("call-9", "lt-9", "rt-9", 10); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("ACK for an unknown triple error = %v, want ErrDialogNotFound", err)
	}
	if _, err := s.Match("call-9", "lt-9", "rt-9"); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("Match after the ACK error = %v, want ErrDialogNotFound", err)
	}
	if _, err := s.Branches("call-9", "lt-9"); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("Branches after the ACK error = %v, want ErrDialogNotFound", err)
	}
	stats := s.Stats()
	if stats.Dialogs != 0 || stats.Confirmed != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats after a lone ACK = %+v, want an empty set with one rejection", stats)
	}
}

func TestFinalNon2xxEndsEveryEarlyBranch(t *testing.T) {
	s := newSet(t, 4)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10)
	mustProvisional(t, s, "call-1", "lt-1", "rt-b", 20)
	if err := s.OnFinalNon2xx("call-1", "lt-1", 10); err != nil {
		t.Fatalf("OnFinalNon2xx failed: %v", err)
	}
	for _, tag := range []string{"rt-a", "rt-b"} {
		view := mustMatch(t, s, "call-1", "lt-1", tag)
		if view.State != impl.DialogTerminated {
			t.Fatalf("branch %q state = %q, want %q", tag, view.State, impl.DialogTerminated)
		}
		if view.Reason == "" {
			t.Fatalf("branch %q carries no termination reason", tag)
		}
	}
	stats := s.Stats()
	if stats.Dialogs != 2 || stats.Confirmed != 0 || stats.Terminated != 2 {
		t.Fatalf("Stats after the non-2xx final = %+v, want two terminated dialogs", stats)
	}

	// A repeated non-2xx final changes nothing.
	if err := s.OnFinalNon2xx("call-1", "lt-1", 10); err != nil {
		t.Fatalf("repeated OnFinalNon2xx failed: %v", err)
	}
	if again := s.Stats(); again != stats {
		t.Fatalf("Stats after a repeated non-2xx final = %+v, want %+v", again, stats)
	}

	if err := s.OnFinalNon2xx("call-99", "lt-99", 10); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("non-2xx final for an unknown call error = %v, want ErrDialogNotFound", err)
	}
	if after := s.Stats(); after.Rejected != stats.Rejected+1 {
		t.Fatalf("Stats.Rejected after the unknown final = %d, want %d", after.Rejected, stats.Rejected+1)
	}
}

func TestTerminateIsIdempotentAndKeepsDialogQueryable(t *testing.T) {
	s := newSet(t, 2)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10, "sip:a.example;lr")
	if err := s.Terminate("call-1", "lt-1", "rt-a"); err != nil {
		t.Fatalf("Terminate failed: %v", err)
	}
	if st := mustState(t, s, "call-1", "lt-1", "rt-a"); st != impl.DialogTerminated {
		t.Fatalf("state after Terminate = %q, want %q", st, impl.DialogTerminated)
	}
	view := mustMatch(t, s, "call-1", "lt-1", "rt-a")
	if view.State != impl.DialogTerminated || view.Reason == "" {
		t.Fatalf("view after Terminate = %+v, want a terminated branch with a reason", view)
	}
	if len(view.RecordRoute) != 1 || view.RecordRoute[0] != "sip:a.example;lr" {
		t.Fatalf("route set after Terminate = %v, want the original a route", view.RecordRoute)
	}
	if err := s.Terminate("call-1", "lt-1", "rt-a"); err != nil {
		t.Fatalf("repeated Terminate failed: %v", err)
	}
	stats := s.Stats()
	if stats.Dialogs != 1 || stats.Terminated != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats after repeated Terminate = %+v, want one terminated dialog", stats)
	}
	branches, err := s.Branches("call-1", "lt-1")
	if err != nil {
		t.Fatalf("Branches failed: %v", err)
	}
	if len(branches) != 1 || branches[0].State != impl.DialogTerminated {
		t.Fatalf("Branches after Terminate = %+v, want one terminated branch", branches)
	}
}

func TestTerminateDoesNotOverwriteConfirmed(t *testing.T) {
	s := newSet(t, 4)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10)
	mustProvisional(t, s, "call-1", "lt-1", "rt-b", 20)
	mustFinal2xx(t, s, "call-1", "lt-1", "rt-a", 10)

	if err := s.Terminate("call-1", "lt-1", "rt-a"); err != nil {
		t.Fatalf("Terminate on the confirmed branch failed: %v", err)
	}
	view := mustMatch(t, s, "call-1", "lt-1", "rt-a")
	if view.State != impl.DialogConfirmed {
		t.Fatalf("confirmed branch state after Terminate = %q, want %q", view.State, impl.DialogConfirmed)
	}
	if view.Reason != "" {
		t.Fatalf("confirmed branch reason after Terminate = %q, want an empty reason", view.Reason)
	}
	stats := s.Stats()
	if stats.Confirmed != 1 || stats.Terminated != 1 {
		t.Fatalf("Stats after Terminate on the winner = %+v, want one confirmed and one terminated", stats)
	}
}

func TestDialogLimitIsAHardCapFreedByFinalStates(t *testing.T) {
	s := newSet(t, 2)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10)
	mustProvisional(t, s, "call-1", "lt-1", "rt-b", 20)

	if err := s.OnProvisional("call-2", "lt-2", "rt-c", 30, nil); !errors.Is(err, impl.ErrDialogLimit) {
		t.Fatalf("third live early dialog error = %v, want ErrDialogLimit", err)
	}
	if stats := s.Stats(); stats.Dialogs != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats after the capped provisional = %+v, want two dialogs and one rejection", stats)
	}

	// The cap never blocks confirming an existing branch.
	mustFinal2xx(t, s, "call-1", "lt-1", "rt-a", 10)
	if st := mustState(t, s, "call-1", "lt-1", "rt-b"); st != impl.DialogTerminated {
		t.Fatalf("losing branch state after the 2xx = %q, want %q", st, impl.DialogTerminated)
	}

	// Confirmed and terminated branches no longer consume the cap.
	mustProvisional(t, s, "call-2", "lt-2", "rt-c", 30, "sip:c.example;lr")
	stats := s.Stats()
	if stats.Dialogs != 3 || stats.Confirmed != 1 || stats.Terminated != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats after the freed slot = %+v, want three dialogs with one confirmed, one terminated and one rejection", stats)
	}
}

func TestSnapshotRestoreKeepsBranchesRoutesAndCounters(t *testing.T) {
	s := newSet(t, 4)
	mustProvisional(t, s, "call-1", "lt-1", "rt-a", 10, "sip:a.example;lr")
	mustProvisional(t, s, "call-1", "lt-1", "rt-b", 20, "sip:b.example;lr")
	mustFinal2xx(t, s, "call-1", "lt-1", "rt-a", 10)
	if err := s.OnFinal2xx("call-x", "lt-x", "rt-x", 10); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("2xx for an unknown triple error = %v, want ErrDialogNotFound", err)
	}

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	before := s.Stats()

	if err := s.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty payload error = %v, want ErrInvalidSnapshot", err)
	}
	if after := s.Stats(); after != before {
		t.Fatalf("Stats after refused restores = %+v, want %+v", after, before)
	}
	if st := mustState(t, s, "call-1", "lt-1", "rt-a"); st != impl.DialogConfirmed {
		t.Fatalf("winner state after refused restores = %q, want %q", st, impl.DialogConfirmed)
	}

	restored := newSet(t, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("restored Stats = %+v, want %+v", got, before)
	}
	win := mustMatch(t, restored, "call-1", "lt-1", "rt-a")
	if win.State != impl.DialogConfirmed || len(win.RecordRoute) != 1 || win.RecordRoute[0] != "sip:a.example;lr" {
		t.Fatalf("restored winning branch = %+v, want rt-a confirmed with the a route", win)
	}
	lost := mustMatch(t, restored, "call-1", "lt-1", "rt-b")
	if lost.State != impl.DialogTerminated || lost.Reason == "" {
		t.Fatalf("restored losing branch = %+v, want rt-b terminated with a reason", lost)
	}
	if len(lost.RecordRoute) != 1 || lost.RecordRoute[0] != "sip:b.example;lr" {
		t.Fatalf("restored losing route set = %v, want the b route", lost.RecordRoute)
	}
	branches, err := restored.Branches("call-1", "lt-1")
	if err != nil {
		t.Fatalf("Branches on the restored set failed: %v", err)
	}
	if len(branches) != 2 || branches[0].RemoteTag != "rt-a" || branches[1].RemoteTag != "rt-b" {
		t.Fatalf("restored branches = %+v, want rt-a and rt-b", branches)
	}

	// The live early ceiling still comes from the constructor.
	mustProvisional(t, restored, "call-9", "lt-9", "rt-9", 10)
	if err := restored.OnProvisional("call-9", "lt-9", "rt-9b", 11, nil); !errors.Is(err, impl.ErrDialogLimit) {
		t.Fatalf("second live early dialog on the restored set error = %v, want ErrDialogLimit", err)
	}
}

func TestConcurrentProvisionalCreationRespectsLimit(t *testing.T) {
	const limit = 8
	const attempts = 24
	s := newSet(t, limit)

	start := make(chan struct{})
	results := make(chan error, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results <- s.OnProvisional("call-c", "lt-c", fmt.Sprintf("rt-%02d", i), 10+i, []string{fmt.Sprintf("sip:r%d.example;lr", i)})
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	accepted, capped := 0, 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrDialogLimit):
			capped++
		default:
			t.Fatalf("concurrent OnProvisional returned an unexpected error: %v", err)
		}
	}
	if accepted != limit {
		t.Fatalf("accepted dialogs = %d, want %d", accepted, limit)
	}
	if capped != attempts-limit {
		t.Fatalf("capped responses = %d, want %d", capped, attempts-limit)
	}
	stats := s.Stats()
	if stats.Dialogs != limit || stats.Rejected != attempts-limit {
		t.Fatalf("Stats after the concurrent burst = %+v, want %d dialogs and %d rejections", stats, limit, attempts-limit)
	}
	branches, err := s.Branches("call-c", "lt-c")
	if err != nil {
		t.Fatalf("Branches failed: %v", err)
	}
	if len(branches) != limit {
		t.Fatalf("Branches length after the burst = %d, want %d", len(branches), limit)
	}
}
