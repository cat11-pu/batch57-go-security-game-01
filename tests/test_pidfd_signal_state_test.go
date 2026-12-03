package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-13"
)

func newState(t *testing.T) *impl.PidfdSignalState {
	t.Helper()
	s := impl.NewPidfdSignalState()
	if s == nil {
		t.Fatal("NewPidfdSignalState returned nil")
	}
	return s
}

func mustOpen(t *testing.T, s *impl.PidfdSignalState, pid, uid int, ns string) {
	t.Helper()
	if err := s.Open(pid, uid, ns); err != nil {
		t.Fatalf("Open(%d, %d, %q) failed: %v", pid, uid, ns, err)
	}
}

func mustMarkExited(t *testing.T, s *impl.PidfdSignalState, pid, code int) {
	t.Helper()
	if err := s.MarkExited(pid, code); err != nil {
		t.Fatalf("MarkExited(%d, %d) failed: %v", pid, code, err)
	}
}

func mustReap(t *testing.T, s *impl.PidfdSignalState, pid int) {
	t.Helper()
	if err := s.Reap(pid); err != nil {
		t.Fatalf("Reap(%d) failed: %v", pid, err)
	}
}

func mustSend(t *testing.T, s *impl.PidfdSignalState, pid, sig int, group bool, uid int, ns string) impl.Delivery {
	t.Helper()
	d, err := s.Send(pid, sig, group, uid, ns)
	if err != nil {
		t.Fatalf("Send(%d, %d, %v, %d, %q) failed: %v", pid, sig, group, uid, ns, err)
	}
	return d
}

func TestOpenValidatesPidAndRegistersSlip(t *testing.T) {
	s := newState(t)
	if err := s.Open(0, 1000, "ns-a"); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("Open with pid 0 error = %v, want ErrInvalidPid", err)
	}
	if err := s.Open(-7, 1000, "ns-a"); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("Open with a negative pid error = %v, want ErrInvalidPid", err)
	}
	if err := s.Open(100, 1000, "ns-a"); err != nil {
		t.Fatalf("Open(100, 1000, ns-a) failed: %v", err)
	}
	if got, ok := s.Status(100); !ok || got != impl.SlipActive {
		t.Fatalf("Status(100) = %q, %v; want %q, true", got, ok, impl.SlipActive)
	}
	if got, ok := s.Status(101); ok || got != "" {
		t.Fatalf("Status(101) = %q, %v; want an empty status and false", got, ok)
	}
	if got, ok := s.Pending(100); !ok || got != 0 {
		t.Fatalf("Pending(100) = %d, %v; want 0, true", got, ok)
	}
	if got, ok := s.Pending(101); ok || got != 0 {
		t.Fatalf("Pending(101) = %d, %v; want 0, false", got, ok)
	}
	stats := s.Stats()
	if stats.Slips != 1 || stats.Active != 1 {
		t.Fatalf("Stats after one Open = %+v, want one active slip", stats)
	}
}

func TestOpenIdempotentAndOwnerChangeRejected(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 200, 1000, "ns-a")
	first := mustSend(t, s, 200, 15, false, 1000, "ns-a")
	if first.State != impl.DeliveryDelivered {
		t.Fatalf("delivery state = %q, want %q", first.State, impl.DeliveryDelivered)
	}

	if err := s.Open(200, 1000, "ns-a"); err != nil {
		t.Fatalf("repeated Open with the same owner failed: %v", err)
	}
	if err := s.Open(200, 2000, "ns-a"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("Open with another user error = %v, want ErrOwnerMismatch", err)
	}
	if err := s.Open(200, 1000, "ns-b"); !errors.Is(err, impl.ErrNamespaceMismatch) {
		t.Fatalf("Open from another namespace error = %v, want ErrNamespaceMismatch", err)
	}
	if err := s.Open(200, 2000, "ns-b"); !errors.Is(err, impl.ErrNamespaceMismatch) {
		t.Fatalf("Open from another namespace and user error = %v, want ErrNamespaceMismatch", err)
	}

	if got, ok := s.Status(200); !ok || got != impl.SlipActive {
		t.Fatalf("Status(200) after rejected re-registration = %q, %v; want %q, true", got, ok, impl.SlipActive)
	}
	if got := len(s.Deliveries(200)); got != 1 {
		t.Fatalf("Deliveries(200) after rejected re-registration holds %d records, want 1", got)
	}
	stats := s.Stats()
	if stats.Slips != 1 || stats.Active != 1 || stats.Delivered != 1 {
		t.Fatalf("Stats after rejected re-registration = %+v, want one active slip with one delivery", stats)
	}
}

func TestUnregisteredPidOperationsReturnSlipNotFound(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 300, 1000, "ns-a")

	if err := s.MarkExited(301, 0); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("MarkExited on an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if err := s.Reap(301); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Reap on an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if d, err := s.Send(301, 15, false, 1000, "ns-a"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Send to an unknown pid error = %v, want ErrSlipNotFound (delivery %+v)", err, d)
	}
	if err := s.CheckOwner(301, 1000, "ns-a"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("CheckOwner on an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if got, ok := s.Status(301); ok || got != "" {
		t.Fatalf("Status(301) = %q, %v; want an empty status and false", got, ok)
	}
	if got, ok := s.Pending(301); ok || got != 0 {
		t.Fatalf("Pending(301) = %d, %v; want 0, false", got, ok)
	}
	if got := len(s.Deliveries(301)); got != 0 {
		t.Fatalf("Deliveries(301) holds %d records for an unknown pid", got)
	}
	if got := len(s.AuditEvents()); got != 0 {
		t.Fatalf("AuditEvents holds %d events after unknown-pid queries, want 0", got)
	}
}

func TestCheckOwnerDistinguishesNamespaceAndUser(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 400, 1000, "ns-a")

	if err := s.CheckOwner(400, 1000, "ns-a"); err != nil {
		t.Fatalf("CheckOwner with the registered owner failed: %v", err)
	}
	if err := s.CheckOwner(400, 1000, "ns-b"); !errors.Is(err, impl.ErrNamespaceMismatch) {
		t.Fatalf("CheckOwner from another namespace error = %v, want ErrNamespaceMismatch", err)
	}
	if err := s.CheckOwner(400, 2000, "ns-a"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("CheckOwner with another user error = %v, want ErrOwnerMismatch", err)
	}
	if err := s.CheckOwner(400, 2000, "ns-b"); !errors.Is(err, impl.ErrNamespaceMismatch) {
		t.Fatalf("CheckOwner with another namespace and user error = %v, want ErrNamespaceMismatch", err)
	}
	if err := s.CheckOwner(401, 1000, "ns-a"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("CheckOwner on an unknown pid error = %v, want ErrSlipNotFound", err)
	}
}

func TestInvalidSignalRejectedWithoutSideEffects(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 500, 1000, "ns-a")

	for _, sig := range []int{0, -1, 65, 100} {
		if d, err := s.Send(500, sig, false, 1000, "ns-a"); !errors.Is(err, impl.ErrInvalidSignal) {
			t.Fatalf("Send with signal %d error = %v, want ErrInvalidSignal (delivery %+v)", sig, err, d)
		}
	}
	if got := len(s.Deliveries(500)); got != 0 {
		t.Fatalf("Deliveries holds %d records after rejected signals, want 0", got)
	}
	if got, ok := s.Status(500); !ok || got != impl.SlipActive {
		t.Fatalf("Status(500) after rejected signals = %q, %v; want %q, true", got, ok, impl.SlipActive)
	}
	if got, ok := s.Pending(500); !ok || got != 0 {
		t.Fatalf("Pending(500) after rejected signals = %d, %v; want 0, true", got, ok)
	}
	if stats := s.Stats(); stats.Delivered != 0 || stats.Audits != 0 {
		t.Fatalf("Stats after rejected signals = %+v, want no deliveries and no audit events", stats)
	}

	low := mustSend(t, s, 500, 1, false, 1000, "ns-a")
	high := mustSend(t, s, 500, 64, true, 1000, "ns-a")
	if low.State != impl.DeliveryDelivered || high.State != impl.DeliveryDelivered {
		t.Fatalf("boundary signal states = %q/%q, want %q", low.State, high.State, impl.DeliveryDelivered)
	}
	if low.Seq != 1 || high.Seq != 2 {
		t.Fatalf("boundary signal sequence = %d/%d, want 1/2", low.Seq, high.Seq)
	}
}

func TestActiveSendRecordsDeliveredDelivery(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 600, 1000, "ns-a")

	thread := mustSend(t, s, 600, 15, false, 1000, "ns-a")
	if thread.Pid != 600 || thread.Sig != 15 || thread.Group {
		t.Fatalf("thread delivery = %+v, want pid 600, signal 15, thread-directed", thread)
	}
	if thread.State != impl.DeliveryDelivered || thread.Seq != 1 {
		t.Fatalf("thread delivery = %+v, want state %q and sequence 1", thread, impl.DeliveryDelivered)
	}
	group := mustSend(t, s, 600, 9, true, 1000, "ns-a")
	if group.Pid != 600 || group.Sig != 9 || !group.Group {
		t.Fatalf("group delivery = %+v, want pid 600, signal 9, group-directed", group)
	}
	if group.State != impl.DeliveryDelivered || group.Seq != 2 {
		t.Fatalf("group delivery = %+v, want state %q and sequence 2", group, impl.DeliveryDelivered)
	}

	deliveries := s.Deliveries(600)
	if len(deliveries) != 2 {
		t.Fatalf("Deliveries(600) holds %d records, want 2", len(deliveries))
	}
	if deliveries[0].Sig != 15 || deliveries[1].Sig != 9 {
		t.Fatalf("delivery order = %d then %d, want 15 then 9", deliveries[0].Sig, deliveries[1].Sig)
	}
	if got, ok := s.Pending(600); !ok || got != 0 {
		t.Fatalf("Pending(600) after delivered sends = %d, %v; want 0, true", got, ok)
	}
	stats := s.Stats()
	if stats.Delivered != 2 || stats.Ineffective != 0 || stats.ThreadSends != 1 || stats.GroupSends != 1 {
		t.Fatalf("Stats after delivered sends = %+v, want two delivered, one thread and one group send", stats)
	}
}

func TestDeliveriesReturnsCopyInOrder(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 700, 1000, "ns-a")
	for _, sig := range []int{1, 2, 3} {
		mustSend(t, s, 700, sig, false, 1000, "ns-a")
	}

	got := s.Deliveries(700)
	if len(got) != 3 {
		t.Fatalf("Deliveries(700) holds %d records, want 3", len(got))
	}
	for i := range got {
		if got[i].Seq != i+1 || got[i].Sig != i+1 {
			t.Fatalf("record %d = %+v, want signal %d at sequence %d", i, got[i], i+1, i+1)
		}
	}
	got[0].Sig = 64
	got[0].State = "tampered"
	got[2].Pid = 999

	again := s.Deliveries(700)
	if again[0].Sig != 1 || again[0].State != impl.DeliveryDelivered || again[2].Pid != 700 {
		t.Fatalf("Deliveries(700) changed after the caller mutated a returned slice: %+v", again)
	}
	if stats := s.Stats(); stats.Delivered != 3 || stats.ThreadSends != 3 {
		t.Fatalf("Stats after mutating a returned slice = %+v, want three delivered thread sends", stats)
	}
}

func TestMarkExitedAdvancesOnceAndKeepsFirstCode(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 800, 1000, "ns-a")
	mustSend(t, s, 800, 15, false, 1000, "ns-a")

	mustMarkExited(t, s, 800, 3)
	if got, ok := s.Status(800); !ok || got != impl.SlipExitedUnreaped {
		t.Fatalf("Status(800) after MarkExited = %q, %v; want %q, true", got, ok, impl.SlipExitedUnreaped)
	}
	mustMarkExited(t, s, 800, 7)
	if got, ok := s.Status(800); !ok || got != impl.SlipExitedUnreaped {
		t.Fatalf("Status(800) after a repeated MarkExited = %q, %v; want %q, true", got, ok, impl.SlipExitedUnreaped)
	}

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	var found bool
	for _, rec := range snap.Slips {
		if rec.Pid != 800 {
			continue
		}
		found = true
		if rec.Status != impl.SlipExitedUnreaped {
			t.Fatalf("snapshot status = %q, want %q", rec.Status, impl.SlipExitedUnreaped)
		}
		if rec.Code != 3 {
			t.Fatalf("snapshot exit code = %d, want the first code 3", rec.Code)
		}
		if len(rec.Deliveries) != 1 {
			t.Fatalf("snapshot holds %d delivery records, want 1", len(rec.Deliveries))
		}
	}
	if !found {
		t.Fatal("Snapshot does not contain the slip 800")
	}
	if stats := s.Stats(); stats.Active != 0 || stats.ExitedUnreaped != 1 {
		t.Fatalf("Stats after MarkExited = %+v, want one exited-unreaped slip", stats)
	}
}

func TestReapRequiresExitedAndRejectsSecondReap(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 900, 1000, "ns-a")

	if err := s.Reap(900); !errors.Is(err, impl.ErrNotExited) {
		t.Fatalf("Reap on an active slip error = %v, want ErrNotExited", err)
	}
	if got, ok := s.Status(900); !ok || got != impl.SlipActive {
		t.Fatalf("Status(900) after rejected Reap = %q, %v; want %q, true", got, ok, impl.SlipActive)
	}

	mustMarkExited(t, s, 900, 0)
	mustReap(t, s, 900)
	if got, ok := s.Status(900); !ok || got != impl.SlipReaped {
		t.Fatalf("Status(900) after Reap = %q, %v; want %q, true", got, ok, impl.SlipReaped)
	}
	if err := s.Reap(900); !errors.Is(err, impl.ErrAlreadyReaped) {
		t.Fatalf("second Reap error = %v, want ErrAlreadyReaped", err)
	}
	if stats := s.Stats(); stats.Reaped != 1 || stats.ExitedUnreaped != 0 {
		t.Fatalf("Stats after Reap = %+v, want one reaped slip", stats)
	}
}

func TestReapedSlipRejectsSignalWithoutRecord(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 1000, 1000, "ns-a")
	mustMarkExited(t, s, 1000, 2)
	mustReap(t, s, 1000)

	if d, err := s.Send(1000, 15, false, 1000, "ns-a"); !errors.Is(err, impl.ErrAlreadyReaped) {
		t.Fatalf("thread Send to a reaped slip error = %v, want ErrAlreadyReaped (delivery %+v)", err, d)
	} else if d != (impl.Delivery{}) {
		t.Fatalf("rejected Send returned delivery %+v, want the zero record", d)
	}
	if d, err := s.Send(1000, 9, true, 1000, "ns-a"); !errors.Is(err, impl.ErrAlreadyReaped) {
		t.Fatalf("group Send to a reaped slip error = %v, want ErrAlreadyReaped (delivery %+v)", err, d)
	} else if d != (impl.Delivery{}) {
		t.Fatalf("rejected group Send returned delivery %+v, want the zero record", d)
	}
	if got := len(s.Deliveries(1000)); got != 0 {
		t.Fatalf("a reaped slip recorded %d deliveries, want 0", got)
	}
	if got, ok := s.Status(1000); !ok || got != impl.SlipReaped {
		t.Fatalf("Status(1000) after rejected sends = %q, %v; want %q, true", got, ok, impl.SlipReaped)
	}
	stats := s.Stats()
	if stats.Delivered != 0 || stats.Ineffective != 0 || stats.ThreadSends != 0 || stats.GroupSends != 0 {
		t.Fatalf("Stats after rejected sends = %+v, want no recordings", stats)
	}
}

func TestOwnerMismatchSendWritesOrderedAudit(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 1100, 1000, "ns-a")

	if d, err := s.Send(1100, 15, false, 1001, "ns-a"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("Send with another user error = %v, want ErrOwnerMismatch (delivery %+v)", err, d)
	}
	if d, err := s.Send(1100, 9, true, 1000, "ns-b"); !errors.Is(err, impl.ErrNamespaceMismatch) {
		t.Fatalf("Send from another namespace error = %v, want ErrNamespaceMismatch (delivery %+v)", err, d)
	}
	mustSend(t, s, 1100, 12, false, 1000, "ns-a")

	audits := s.AuditEvents()
	if len(audits) != 2 {
		t.Fatalf("AuditEvents holds %d events, want 2", len(audits))
	}
	first, second := audits[0], audits[1]
	if first.Pid != 1100 || first.Sig != 15 || first.Group || first.UID != 1001 || first.NS != "ns-a" || first.Seq != 1 {
		t.Fatalf("first audit event = %+v, want pid 1100, signal 15, user 1001, namespace ns-a at sequence 1", first)
	}
	if second.Pid != 1100 || second.Sig != 9 || !second.Group || second.UID != 1000 || second.NS != "ns-b" || second.Seq != 2 {
		t.Fatalf("second audit event = %+v, want pid 1100, signal 9, user 1000, namespace ns-b at sequence 2", second)
	}

	audits[0].Sig = 1
	again := s.AuditEvents()
	if again[0].Sig != 15 || again[1].Sig != 9 {
		t.Fatalf("AuditEvents changed after the caller mutated a returned slice: %+v", again)
	}
	if got := len(s.Deliveries(1100)); got != 1 {
		t.Fatalf("Deliveries(1100) holds %d records, want only the accepted attempt", got)
	}
	if stats := s.Stats(); stats.Audits != 2 || stats.Delivered != 1 {
		t.Fatalf("Stats after rejected sends = %+v, want two audit events and one delivery", stats)
	}
}

func TestSnapshotRestoreRoundTripAndIdempotentRestore(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 1200, 1000, "ns-a")
	mustOpen(t, s, 1201, 1001, "ns-b")
	mustSend(t, s, 1200, 15, false, 1000, "ns-a")
	mustSend(t, s, 1200, 9, true, 1000, "ns-a")
	mustMarkExited(t, s, 1201, 4)

	snap, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Slips) != 2 {
		t.Fatalf("Snapshot holds %d slips, want 2", len(snap.Slips))
	}

	clone := newState(t)
	if err := clone.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, ok := clone.Status(1200); !ok || got != impl.SlipActive {
		t.Fatalf("restored Status(1200) = %q, %v; want %q, true", got, ok, impl.SlipActive)
	}
	if got, ok := clone.Status(1201); !ok || got != impl.SlipExitedUnreaped {
		t.Fatalf("restored Status(1201) = %q, %v; want %q, true", got, ok, impl.SlipExitedUnreaped)
	}
	deliveries := clone.Deliveries(1200)
	if len(deliveries) != 2 || deliveries[0].Sig != 15 || deliveries[1].Sig != 9 {
		t.Fatalf("restored deliveries = %+v, want signals 15 then 9", deliveries)
	}
	if stats, want := clone.Stats(), s.Stats(); stats != want {
		t.Fatalf("restored Stats = %+v, want %+v", stats, want)
	}

	if err := clone.Restore(snap); err != nil {
		t.Fatalf("repeated Restore of the same snapshot failed: %v", err)
	}
	if stats, want := clone.Stats(), s.Stats(); stats != want {
		t.Fatalf("Stats after repeated Restore = %+v, want %+v", stats, want)
	}

	mustMarkExited(t, clone, 1200, 0)
	if got, ok := s.Status(1200); !ok || got != impl.SlipActive {
		t.Fatalf("the original table changed after the restored copy advanced: %q, %v", got, ok)
	}
}

func TestRestoreRejectsInconsistentSnapshotAndKeepsState(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 1300, 1000, "ns-a")
	mustSend(t, s, 1300, 15, false, 1000, "ns-a")
	mustMarkExited(t, s, 1300, 5)
	before := s.Stats()

	rejected := []struct {
		label string
		snap  impl.Snapshot
	}{
		{
			label: "an active slip carrying an ineffective delivery",
			snap: impl.Snapshot{Slips: []impl.SlipRecord{{
				Pid: 1300, Status: impl.SlipActive, OwnerUID: 1000, OwnerNS: "ns-a",
				Deliveries: []impl.Delivery{{Pid: 1300, Sig: 15, State: impl.DeliveryExited, Seq: 1}},
				Pending:    1,
			}}},
		},
		{
			label: "a pending count that does not match the records",
			snap: impl.Snapshot{Slips: []impl.SlipRecord{{
				Pid: 1300, Status: impl.SlipExitedUnreaped, Code: 5, OwnerUID: 1000, OwnerNS: "ns-a",
				Deliveries: []impl.Delivery{{Pid: 1300, Sig: 15, State: impl.DeliveryExited, Seq: 1}},
				Pending:    0,
			}}},
		},
		{
			label: "an unknown delivery outcome",
			snap: impl.Snapshot{Slips: []impl.SlipRecord{{
				Pid: 1300, Status: impl.SlipActive, OwnerUID: 1000, OwnerNS: "ns-a",
				Deliveries: []impl.Delivery{{Pid: 1300, Sig: 15, State: "lost", Seq: 1}},
			}}},
		},
		{
			label: "a delivery with a signal outside the range",
			snap: impl.Snapshot{Slips: []impl.SlipRecord{{
				Pid: 1300, Status: impl.SlipActive, OwnerUID: 1000, OwnerNS: "ns-a",
				Deliveries: []impl.Delivery{{Pid: 1300, Sig: 0, State: impl.DeliveryDelivered, Seq: 1}},
			}}},
		},
		{
			label: "a delivery with a broken sequence",
			snap: impl.Snapshot{Slips: []impl.SlipRecord{{
				Pid: 1300, Status: impl.SlipActive, OwnerUID: 1000, OwnerNS: "ns-a",
				Deliveries: []impl.Delivery{{Pid: 1300, Sig: 15, State: impl.DeliveryDelivered, Seq: 2}},
			}}},
		},
		{
			label: "an unknown slip status",
			snap: impl.Snapshot{Slips: []impl.SlipRecord{{
				Pid: 1300, Status: "zombie", OwnerUID: 1000, OwnerNS: "ns-a",
			}}},
		},
		{
			label: "a duplicated slip",
			snap: impl.Snapshot{Slips: []impl.SlipRecord{
				{Pid: 1300, Status: impl.SlipActive, OwnerUID: 1000, OwnerNS: "ns-a"},
				{Pid: 1300, Status: impl.SlipExitedUnreaped, Code: 1, OwnerUID: 1000, OwnerNS: "ns-a"},
			}},
		},
		{
			label: "an audit event with a broken sequence",
			snap: impl.Snapshot{Slips: []impl.SlipRecord{
				{Pid: 1300, Status: impl.SlipExitedUnreaped, Code: 5, OwnerUID: 1000, OwnerNS: "ns-a",
					Deliveries: []impl.Delivery{{Pid: 1300, Sig: 15, State: impl.DeliveryDelivered, Seq: 1}}},
			}, Audits: []impl.AuditEvent{{Pid: 1300, Sig: 15, UID: 7, NS: "ns-a", Seq: 3}}},
		},
	}

	for _, tc := range rejected {
		if err := s.Restore(tc.snap); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore with %s error = %v, want ErrInvalidSnapshot", tc.label, err)
		}
		if s.Stats() != before {
			t.Fatalf("Stats changed after Restore rejected %s", tc.label)
		}
	}
	if got, ok := s.Status(1300); !ok || got != impl.SlipExitedUnreaped {
		t.Fatalf("Status(1300) after rejected restores = %q, %v; want %q, true", got, ok, impl.SlipExitedUnreaped)
	}
	if got := len(s.Deliveries(1300)); got != 1 {
		t.Fatalf("Deliveries(1300) after rejected restores holds %d records, want 1", got)
	}
}

func TestConcurrentSendAndReadersSeeWholeState(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 1400, 1000, "ns-a")

	const writers = 6
	const attempts = 40
	const readers = 4
	failures := make(chan string, writers+readers)

	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			<-start
			for i := 0; i < attempts; i++ {
				sig := (w*attempts+i)%64 + 1
				if _, err := s.Send(1400, sig, false, 1000, "ns-a"); err != nil {
					failures <- "Send failed: " + err.Error()
					return
				}
				runtime.Gosched()
			}
		}(w)
	}
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 100; i++ {
				if status, ok := s.Status(1400); !ok || status != impl.SlipActive {
					failures <- "Status changed while sends were running"
					return
				}
				for j, d := range s.Deliveries(1400) {
					if d.Pid != 1400 || d.Seq != j+1 || d.State != impl.DeliveryDelivered || d.Sig < 1 || d.Sig > 64 || d.Group {
						failures <- "Deliveries exposed a half-written record"
						return
					}
				}
				if pending, ok := s.Pending(1400); !ok || pending != 0 {
					failures <- "Pending reported work for a live target"
					return
				}
				runtime.Gosched()
			}
		}()
	}

	close(start)
	wg.Wait()
	close(failures)
	for msg := range failures {
		t.Fatalf("concurrent run: %s", msg)
	}

	deliveries := s.Deliveries(1400)
	if len(deliveries) != writers*attempts {
		t.Fatalf("Deliveries(1400) holds %d records, want %d", len(deliveries), writers*attempts)
	}
	for i, d := range deliveries {
		if d.Seq != i+1 {
			t.Fatalf("record %d has sequence %d, want %d", i, d.Seq, i+1)
		}
	}
	if stats := s.Stats(); stats.Delivered != writers*attempts || stats.ThreadSends != writers*attempts {
		t.Fatalf("Stats after concurrent sends = %+v, want %d delivered thread sends", stats, writers*attempts)
	}
}

func TestStatsCountThreadAndGroupSeparately(t *testing.T) {
	s := newState(t)
	mustOpen(t, s, 1500, 1000, "ns-a")
	mustOpen(t, s, 1501, 1001, "ns-b")

	mustSend(t, s, 1500, 15, false, 1000, "ns-a")
	mustSend(t, s, 1500, 9, true, 1000, "ns-a")
	mustSend(t, s, 1501, 1, false, 1001, "ns-b")
	mustMarkExited(t, s, 1501, 0)

	stats := s.Stats()
	if stats.Slips != 2 || stats.Active != 1 || stats.ExitedUnreaped != 1 || stats.Reaped != 0 {
		t.Fatalf("slip counts = %+v, want two slips split one active and one exited", stats)
	}
	if stats.Delivered != 3 || stats.Ineffective != 0 {
		t.Fatalf("delivery counts = %+v, want three delivered and none ineffective", stats)
	}
	if stats.ThreadSends != 2 || stats.GroupSends != 1 {
		t.Fatalf("direction counts = %+v, want two thread and one group send", stats)
	}
	if stats.Audits != 0 {
		t.Fatalf("audit count = %d, want 0", stats.Audits)
	}

	mustReap(t, s, 1501)
	stats = s.Stats()
	if stats.Reaped != 1 || stats.ExitedUnreaped != 0 || stats.Active != 1 {
		t.Fatalf("slip counts after Reap = %+v, want one reaped and one active", stats)
	}
}
