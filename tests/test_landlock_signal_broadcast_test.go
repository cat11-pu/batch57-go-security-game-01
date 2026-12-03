package task

import (
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-08"
)

func newScope(t *testing.T) *impl.BroadcastSignalScope {
	t.Helper()
	s := impl.NewBroadcastSignalScope()
	if s == nil {
		t.Fatal("NewBroadcastSignalScope returned nil")
	}
	return s
}

func mustCreate(t *testing.T, s *impl.BroadcastSignalScope, pid int, domain string) {
	t.Helper()
	if err := s.CreateProcess(pid, domain); err != nil {
		t.Fatalf("CreateProcess(%d, %q) failed: %v", pid, domain, err)
	}
}

func mustRestrict(t *testing.T, s *impl.BroadcastSignalScope, pid int, names ...string) {
	t.Helper()
	layers := make([]impl.ScopeLayer, 0, len(names))
	for _, name := range names {
		layers = append(layers, impl.ScopeLayer{Name: name})
	}
	if err := s.Restrict(pid, layers); err != nil {
		t.Fatalf("Restrict(%d, %v) failed: %v", pid, names, err)
	}
}

func mustBroadcast(t *testing.T, s *impl.BroadcastSignalScope, from int, targets []int, sig int, batch uint64) impl.BroadcastReport {
	t.Helper()
	report, err := s.Broadcast(from, targets, sig, batch)
	if err != nil {
		t.Fatalf("Broadcast(%d, %v, %d, %d) failed: %v", from, targets, sig, batch, err)
	}
	return report
}

func TestCreateProcessRegistersDomainMembers(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 101, "web")
	mustCreate(t, s, 102, "web")

	allowed, reason := s.CheckTarget(101, 102)
	if !allowed {
		t.Fatalf("CheckTarget(101, 102) = false (%s), want two processes of one domain to reach each other", reason)
	}
	if reason != impl.ReasonAllowed {
		t.Fatalf("CheckTarget(101, 102) reason = %q, want %q", reason, impl.ReasonAllowed)
	}
	if stats := s.Stats(); stats.Processes != 2 || stats.Batches != 0 {
		t.Fatalf("Stats = %+v, want two live processes and no used batch", stats)
	}

	mustCreate(t, s, 201, "db")
	if allowed, reason := s.CheckTarget(101, 201); allowed || reason != impl.ReasonScopeDenied {
		t.Fatalf("CheckTarget across domains = (%v, %q), want a scope denial", allowed, reason)
	}
	if allowed, reason := s.CheckTarget(101, 999); allowed || reason != impl.ReasonProcessNotFound {
		t.Fatalf("CheckTarget to an unknown pid = (%v, %q), want a not-found marker", allowed, reason)
	}
}

func TestCreateProcessRejectsInvalidIdentity(t *testing.T) {
	s := newScope(t)
	for _, pid := range []int{0, -7} {
		if err := s.CreateProcess(pid, "web"); !errors.Is(err, impl.ErrProcessNotFound) {
			t.Fatalf("CreateProcess(%d, \"web\") error = %v, want ErrProcessNotFound", pid, err)
		}
	}
	if err := s.CreateProcess(101, ""); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("CreateProcess with a blank domain error = %v, want ErrProcessNotFound", err)
	}
	if stats := s.Stats(); stats.Processes != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want no process", stats)
	}
}

func TestRestrictTightensSignalScope(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 301, "worker")
	mustCreate(t, s, 302, "worker")
	mustRestrict(t, s, 302, "signal-lock")

	if allowed, reason := s.CheckTarget(301, 302); allowed || reason != impl.ReasonScopeDenied {
		t.Fatalf("unrestricted sender to a locked target = (%v, %q), want a scope denial", allowed, reason)
	}
	mustRestrict(t, s, 301, "signal-lock")
	if allowed, reason := s.CheckTarget(301, 302); !allowed || reason != impl.ReasonAllowed {
		t.Fatalf("sender holding the target layer = (%v, %q), want it allowed", allowed, reason)
	}
	mustRestrict(t, s, 301, "audit")
	if allowed, reason := s.CheckTarget(301, 302); !allowed || reason != impl.ReasonAllowed {
		t.Fatalf("sender with an extra layer = (%v, %q), want the target layer to stay covered", allowed, reason)
	}
	if allowed, reason := s.CheckTarget(302, 301); allowed || reason != impl.ReasonScopeDenied {
		t.Fatalf("sender missing a target layer = (%v, %q), want a scope denial", allowed, reason)
	}
	if err := s.Restrict(999, []impl.ScopeLayer{{Name: "audit"}}); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Restrict on an unknown pid error = %v, want ErrProcessNotFound", err)
	}
}

func TestRemoveProcessRemovesRegistration(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 401, "worker")
	mustCreate(t, s, 402, "worker")
	if err := s.RemoveProcess(402); err != nil {
		t.Fatalf("RemoveProcess(402) failed: %v", err)
	}
	if stats := s.Stats(); stats.Processes != 1 {
		t.Fatalf("Stats after RemoveProcess = %+v, want one live process", stats)
	}
	if allowed, reason := s.CheckTarget(401, 402); allowed || reason != impl.ReasonProcessNotFound {
		t.Fatalf("CheckTarget to a removed pid = (%v, %q), want a not-found marker", allowed, reason)
	}
	if err := s.RemoveProcess(402); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("second RemoveProcess error = %v, want ErrProcessNotFound", err)
	}
	if err := s.RemoveProcess(999); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("RemoveProcess on an unknown pid error = %v, want ErrProcessNotFound", err)
	}
}

func TestBroadcastRequiresRegisteredSender(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 501, "worker")
	if _, err := s.Broadcast(999, []int{501}, 9, 1); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Broadcast from an unknown sender error = %v, want ErrProcessNotFound", err)
	}
	if _, err := s.Collect(1); !errors.Is(err, impl.ErrBatchUnknown) {
		t.Fatalf("Collect on the rejected broadcast error = %v, want ErrBatchUnknown", err)
	}
	if pending, used := s.Pending(1); pending != 0 || used {
		t.Fatalf("Pending on the rejected broadcast = (%d, %v), want (0, false)", pending, used)
	}
	if stats := s.Stats(); stats.Batches != 0 || stats.Delivered != 0 {
		t.Fatalf("Stats after a rejected broadcast = %+v, want no used batch and no delivery", stats)
	}
	if _, err := s.Broadcast(0, []int{501}, 9, 2); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Broadcast from pid 0 error = %v, want ErrProcessNotFound", err)
	}
}

func TestBroadcastRejectsUnknownTargetWholeBatch(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 601, "worker")
	mustCreate(t, s, 602, "worker")
	if _, err := s.Broadcast(601, []int{602, 999}, 9, 3); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Broadcast with an unknown target error = %v, want ErrProcessNotFound", err)
	}
	if _, err := s.Broadcast(601, []int{602, 0}, 9, 4); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Broadcast with an invalid target id error = %v, want ErrProcessNotFound", err)
	}
	if _, err := s.Collect(3); !errors.Is(err, impl.ErrBatchUnknown) {
		t.Fatalf("Collect after the rejected batch error = %v, want ErrBatchUnknown", err)
	}
	if _, err := s.Collect(4); !errors.Is(err, impl.ErrBatchUnknown) {
		t.Fatalf("Collect after the invalid-target batch error = %v, want ErrBatchUnknown", err)
	}
	if stats := s.Stats(); stats.Delivered != 0 || stats.Batches != 0 {
		t.Fatalf("Stats after rejected batches = %+v, want no delivery and no used batch", stats)
	}
}

func TestBroadcastDeliversAllTargetsInOrder(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 705, "worker")
	mustCreate(t, s, 701, "worker")
	mustCreate(t, s, 702, "worker")
	mustCreate(t, s, 703, "worker")

	report := mustBroadcast(t, s, 705, []int{703, 701, 702}, 15, 10)
	if report.Batch != 10 || report.From != 705 || report.Signal != 15 {
		t.Fatalf("report header = %+v, want batch 10 from 705 with signal 15", report)
	}
	if len(report.Targets) != 3 || len(report.Receipts) != 3 {
		t.Fatalf("report holds %d targets and %d receipts, want 3 and 3", len(report.Targets), len(report.Receipts))
	}
	for i, pid := range []int{703, 701, 702} {
		if report.Targets[i] != pid {
			t.Fatalf("report target[%d] = %d, want %d", i, report.Targets[i], pid)
		}
		receipt := report.Receipts[i]
		if receipt.Target != pid {
			t.Fatalf("receipt[%d] target = %d, want %d", i, receipt.Target, pid)
		}
		if !receipt.Allowed || receipt.State != impl.ReceiptDelivered || receipt.Reason != impl.ReasonAllowed {
			t.Fatalf("receipt[%d] = %+v, want a delivered receipt", i, receipt)
		}
	}
	if report.Delivered != 3 || report.Denied != 0 || report.Exited != 0 {
		t.Fatalf("counters = %d/%d/%d, want 3/0/0", report.Delivered, report.Denied, report.Exited)
	}
	if stats := s.Stats(); stats.Delivered != 3 || stats.Batches != 1 {
		t.Fatalf("Stats = %+v, want three deliveries over one used batch", stats)
	}
	stored, err := s.Collect(10)
	if err != nil {
		t.Fatalf("Collect(10) failed: %v", err)
	}
	if !reflect.DeepEqual(stored, report) {
		t.Fatalf("Collect(10) = %+v, want the broadcast report %+v", stored, report)
	}
}

func TestBroadcastMixedScopeReceipts(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 801, "worker")
	mustCreate(t, s, 802, "worker")
	mustCreate(t, s, 803, "worker")
	mustCreate(t, s, 804, "worker")
	mustRestrict(t, s, 803, "signal-lock")

	report := mustBroadcast(t, s, 801, []int{802, 803, 804}, 12, 20)
	if report.Delivered != 2 || report.Denied != 1 || report.Exited != 0 {
		t.Fatalf("counters = %d/%d/%d, want two delivered and one denied", report.Delivered, report.Denied, report.Exited)
	}
	if sum := report.Delivered + report.Denied + report.Exited; sum != len(report.Targets) {
		t.Fatalf("receipt counters sum to %d, want the target count %d", sum, len(report.Targets))
	}
	denied := report.Receipts[1]
	if denied.Target != 803 || denied.Allowed || denied.State != impl.ReceiptDenied || denied.Reason != impl.ReasonScopeDenied {
		t.Fatalf("denied receipt = %+v, want 803 denied by scope", denied)
	}
	for _, i := range []int{0, 2} {
		if receipt := report.Receipts[i]; !receipt.Allowed || receipt.State != impl.ReceiptDelivered {
			t.Fatalf("receipt[%d] = %+v, want a delivered receipt", i, receipt)
		}
	}
	stats := s.Stats()
	if stats.Delivered != 2 || stats.Denied != 1 || stats.Exited != 0 {
		t.Fatalf("Stats = %+v, want two delivered and one denied", stats)
	}
}

func TestBroadcastReplayReturnsFirstVerdicts(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 901, "worker")
	mustCreate(t, s, 902, "worker")
	mustCreate(t, s, 903, "worker")
	mustRestrict(t, s, 903, "signal-lock")

	first := mustBroadcast(t, s, 901, []int{902, 903}, 7, 30)
	second := mustBroadcast(t, s, 901, []int{902, 903}, 7, 30)
	if !reflect.DeepEqual(second, first) {
		t.Fatalf("replayed report = %+v, want the first verdict set %+v", second, first)
	}
	stats := s.Stats()
	if stats.Delivered != 1 || stats.Denied != 1 || stats.Batches != 1 {
		t.Fatalf("Stats after replay = %+v, want one delivered, one denied and one used batch", stats)
	}
	if pending, used := s.Pending(30); pending != 0 || !used {
		t.Fatalf("Pending(30) after replay = (%d, %v), want (0, true)", pending, used)
	}
	stored, err := s.Collect(30)
	if err != nil {
		t.Fatalf("Collect(30) failed: %v", err)
	}
	if !reflect.DeepEqual(stored, first) {
		t.Fatalf("Collect(30) = %+v, want the first report %+v", stored, first)
	}
}

func TestBroadcastUsedBatchDifferentTargets(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 1001, "worker")
	mustCreate(t, s, 1002, "worker")
	mustCreate(t, s, 1003, "worker")

	first := mustBroadcast(t, s, 1001, []int{1002}, 9, 40)
	if _, err := s.Broadcast(1001, []int{1002, 1003}, 9, 40); !errors.Is(err, impl.ErrBatchExists) {
		t.Fatalf("reuse of batch 40 with a wider target list error = %v, want ErrBatchExists", err)
	}
	if _, err := s.Broadcast(1001, []int{1003}, 9, 40); !errors.Is(err, impl.ErrBatchExists) {
		t.Fatalf("reuse of batch 40 with a different target error = %v, want ErrBatchExists", err)
	}
	stored, err := s.Collect(40)
	if err != nil {
		t.Fatalf("Collect(40) failed: %v", err)
	}
	if !reflect.DeepEqual(stored, first) {
		t.Fatalf("Collect(40) = %+v, want the original report %+v", stored, first)
	}
	if stats := s.Stats(); stats.Delivered != 1 || stats.Batches != 1 {
		t.Fatalf("Stats after rejected reuse = %+v, want the original one-delivery batch", stats)
	}
}

func TestCollectAndPendingMarkers(t *testing.T) {
	s := newScope(t)
	if _, err := s.Collect(55); !errors.Is(err, impl.ErrBatchUnknown) {
		t.Fatalf("Collect on an unused batch error = %v, want ErrBatchUnknown", err)
	}
	if pending, used := s.Pending(55); pending != 0 || used {
		t.Fatalf("Pending on an unused batch = (%d, %v), want (0, false)", pending, used)
	}

	mustCreate(t, s, 1101, "worker")
	mustCreate(t, s, 1102, "worker")
	report := mustBroadcast(t, s, 1101, []int{1102}, 3, 55)
	if pending, used := s.Pending(55); pending != 0 || !used {
		t.Fatalf("Pending on a completed batch = (%d, %v), want (0, true)", pending, used)
	}
	stored, err := s.Collect(55)
	if err != nil {
		t.Fatalf("Collect(55) failed: %v", err)
	}
	if !reflect.DeepEqual(stored, report) {
		t.Fatalf("Collect(55) = %+v, want %+v", stored, report)
	}
}

func TestSnapshotRestoreKeepsBatches(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 1201, "worker")
	mustCreate(t, s, 1202, "worker")
	mustCreate(t, s, 1203, "worker")
	mustCreate(t, s, 1204, "worker")
	mustRestrict(t, s, 1203, "signal-lock")
	first := mustBroadcast(t, s, 1201, []int{1202, 1203}, 9, 60)
	second := mustBroadcast(t, s, 1201, []int{1204}, 11, 61)
	before := s.Stats()

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	restored := newScope(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("restored Stats = %+v, want %+v", got, before)
	}
	for _, pair := range []struct {
		batch uint64
		want  impl.BroadcastReport
	}{{60, first}, {61, second}} {
		got, err := restored.Collect(pair.batch)
		if err != nil {
			t.Fatalf("restored Collect(%d) failed: %v", pair.batch, err)
		}
		if !reflect.DeepEqual(got, pair.want) {
			t.Fatalf("restored Collect(%d) = %+v, want %+v", pair.batch, got, pair.want)
		}
	}
	if pending, used := restored.Pending(60); pending != 0 || !used {
		t.Fatalf("restored Pending(60) = (%d, %v), want (0, true)", pending, used)
	}
	if pending, used := restored.Pending(62); pending != 0 || used {
		t.Fatalf("restored Pending(62) = (%d, %v), want (0, false)", pending, used)
	}
	if allowed, reason := restored.CheckTarget(1201, 1203); allowed || reason != impl.ReasonScopeDenied {
		t.Fatalf("restored scope check = (%v, %q), want the restored layers to deny", allowed, reason)
	}
}

func TestRestoreRejectsBadSnapshots(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 1301, "worker")
	mustCreate(t, s, 1302, "worker")
	first := mustBroadcast(t, s, 1301, []int{1302}, 9, 70)
	before := s.Stats()

	if err := s.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	checkIntact := func() {
		t.Helper()
		stored, err := s.Collect(70)
		if err != nil {
			t.Fatalf("Collect(70) after a rejected restore failed: %v", err)
		}
		if !reflect.DeepEqual(stored, first) {
			t.Fatalf("Collect(70) = %+v after a rejected restore, want %+v", stored, first)
		}
		if got := s.Stats(); got != before {
			t.Fatalf("Stats = %+v after a rejected restore, want %+v", got, before)
		}
	}
	checkIntact()

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	var counted impl.ScopeSnapshot
	if err := json.Unmarshal(data, &counted); err != nil {
		t.Fatalf("snapshot payload does not decode: %v", err)
	}
	counted.Delivered += 5
	tampered, err := json.Marshal(counted)
	if err != nil {
		t.Fatalf("marshalling the tampered snapshot failed: %v", err)
	}
	if err := s.Restore(tampered); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a delivery counter that cannot match the receipts error = %v, want ErrInvalidSnapshot", err)
	}
	checkIntact()

	var perBatch impl.ScopeSnapshot
	if err := json.Unmarshal(data, &perBatch); err != nil {
		t.Fatalf("snapshot payload does not decode: %v", err)
	}
	perBatch.Batches[0].Denied++
	perBatch.Denied++
	badBatch, err := json.Marshal(perBatch)
	if err != nil {
		t.Fatalf("marshalling the tampered snapshot failed: %v", err)
	}
	if err := s.Restore(badBatch); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a per-batch counter that cannot match the receipts error = %v, want ErrInvalidSnapshot", err)
	}
	checkIntact()
}

func TestConcurrentBroadcastsDistinctBatches(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 1400, "worker")
	for pid := 1401; pid <= 1416; pid++ {
		mustCreate(t, s, pid, "worker")
	}

	const workers = 8
	reports := make([]impl.BroadcastReport, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			targets := []int{1401 + i*2, 1402 + i*2}
			reports[i], errs[i] = s.Broadcast(1400, targets, 9, uint64(100+i))
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Broadcast %d failed: %v", i, errs[i])
		}
		if reports[i].Delivered != 2 || reports[i].Denied != 0 || reports[i].Exited != 0 {
			t.Fatalf("concurrent report %d = %+v, want two deliveries", i, reports[i])
		}
		if len(reports[i].Receipts) != 2 {
			t.Fatalf("concurrent report %d carries %d receipts, want 2", i, len(reports[i].Receipts))
		}
	}
	stats := s.Stats()
	if stats.Batches != workers || stats.Delivered != workers*2 || stats.Denied != 0 {
		t.Fatalf("Stats after concurrent broadcasts = %+v, want %d batches and %d deliveries", stats, workers, workers*2)
	}
}

func TestConcurrentSameBatchSingleEffect(t *testing.T) {
	s := newScope(t)
	mustCreate(t, s, 1500, "worker")
	mustCreate(t, s, 1501, "worker")
	mustCreate(t, s, 1502, "worker")

	const workers = 8
	reports := make([]impl.BroadcastReport, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			reports[i], errs[i] = s.Broadcast(1500, []int{1501, 1502}, 9, 200)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent same-batch Broadcast %d failed: %v", i, errs[i])
		}
		if !reflect.DeepEqual(reports[i], reports[0]) {
			t.Fatalf("concurrent report %d = %+v, want the shared verdict set %+v", i, reports[i], reports[0])
		}
	}
	stats := s.Stats()
	if stats.Batches != 1 || stats.Delivered != 2 || stats.Denied != 0 {
		t.Fatalf("Stats after concurrent same-batch broadcasts = %+v, want one delivery pass", stats)
	}
}
