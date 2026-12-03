package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-15"
)

func newExitTable(t *testing.T) *impl.PidfdNsInitExit {
	t.Helper()
	w := impl.NewPidfdNsInitExit()
	if w == nil {
		t.Fatal("NewPidfdNsInitExit returned nil")
	}
	return w
}

func mustNamespace(t *testing.T, w *impl.PidfdNsInitExit, ns, parent string) {
	t.Helper()
	if err := w.AddNamespace(ns, parent); err != nil {
		t.Fatalf("AddNamespace(%q, %q) failed: %v", ns, parent, err)
	}
}

func mustProcess(t *testing.T, w *impl.PidfdNsInitExit, pid int, ns string, parent int) {
	t.Helper()
	if err := w.AddProcess(pid, ns, parent); err != nil {
		t.Fatalf("AddProcess(%d, %q, %d) failed: %v", pid, ns, parent, err)
	}
}

func mustMarkInit(t *testing.T, w *impl.PidfdNsInitExit, pid int) {
	t.Helper()
	if err := w.MarkInit(pid); err != nil {
		t.Fatalf("MarkInit(%d) failed: %v", pid, err)
	}
}

func mustExitInit(t *testing.T, w *impl.PidfdNsInitExit, pid int) impl.CascadeReport {
	t.Helper()
	report, err := w.ExitInit(pid)
	if err != nil {
		t.Fatalf("ExitInit(%d) failed: %v", pid, err)
	}
	return report
}

func reportPids(report impl.CascadeReport) []int {
	out := make([]int, 0, len(report.Records))
	for _, rec := range report.Records {
		out = append(out, rec.Pid)
	}
	return out
}

func reportCodes(report impl.CascadeReport) map[int]int {
	out := make(map[int]int, len(report.Records))
	for _, rec := range report.Records {
		out[rec.Pid] = rec.Code
	}
	return out
}

func wantPids(t *testing.T, got []int, want ...int) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("pids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("pids = %v, want %v", got, want)
		}
	}
}

func wantSetPids(t *testing.T, got []int, want ...int) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("pids = %v, want the set %v", got, want)
	}
	seen := make(map[int]bool, len(got))
	for _, pid := range got {
		seen[pid] = true
	}
	for _, pid := range want {
		if !seen[pid] {
			t.Fatalf("pids = %v, want the set %v", got, want)
		}
	}
}

func TestAddNamespaceHierarchyAndDuplicates(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "root", "")
	mustNamespace(t, w, "mid", "root")
	mustNamespace(t, w, "leaf", "mid")
	if stats := w.Stats(); stats.Namespaces != 3 {
		t.Fatalf("Stats.Namespaces = %d, want 3", stats.Namespaces)
	}

	if err := w.AddNamespace("mid", "leaf"); err == nil {
		t.Fatal("AddNamespace of a duplicate name was accepted")
	}
	snap := w.Snapshot()
	seenMid := false
	for _, rec := range snap.Namespaces {
		if rec.Name != "mid" {
			continue
		}
		seenMid = true
		if rec.Parent != "root" {
			t.Fatalf("mid parent = %q after a rejected duplicate, want root", rec.Parent)
		}
	}
	if !seenMid {
		t.Fatal("mid disappeared from the snapshot after a rejected duplicate")
	}

	if err := w.AddNamespace("extra", "ghost"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("AddNamespace under an unknown parent error = %v, want ErrNamespaceNotFound", err)
	}
	if stats := w.Stats(); stats.Namespaces != 3 {
		t.Fatalf("Stats.Namespaces after rejected namespaces = %d, want 3", stats.Namespaces)
	}
}

func TestAddProcessRequiresRegisteredNamespace(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")

	if err := w.AddProcess(10, "ghost", 0); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("AddProcess in an unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}

	mustProcess(t, w, 10, "n1", 0)
	mustProcess(t, w, 11, "n1", 10)
	if err := w.AddProcess(11, "n1", 99); err == nil {
		t.Fatal("AddProcess of a duplicate process number was accepted")
	}

	snap := w.Snapshot()
	found := false
	for _, rec := range snap.Processes {
		if rec.Pid != 11 {
			continue
		}
		found = true
		if rec.Parent != 10 {
			t.Fatalf("process 11 parent = %d after a rejected duplicate, want 10", rec.Parent)
		}
	}
	if !found {
		t.Fatal("process 11 disappeared from the snapshot after a rejected duplicate")
	}
	if stats := w.Stats(); stats.Processes != 2 {
		t.Fatalf("Stats.Processes = %d, want 2", stats.Processes)
	}
}

func TestMarkInitSinglePerNamespace(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 101, "n1", 100)
	mustProcess(t, w, 102, "n1", 100)

	if err := w.MarkInit(999); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("MarkInit on an unknown process error = %v, want ErrProcessNotFound", err)
	}
	mustMarkInit(t, w, 100)
	if err := w.MarkInit(102); !errors.Is(err, impl.ErrNotInit) {
		t.Fatalf("second MarkInit error = %v, want ErrNotInit", err)
	}
	if _, err := w.ExitInit(101); !errors.Is(err, impl.ErrNotInit) {
		t.Fatalf("ExitInit by a non-init error = %v, want ErrNotInit", err)
	}
	if _, err := w.ExitInit(999); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("ExitInit on an unknown process error = %v, want ErrProcessNotFound", err)
	}

	report := mustExitInit(t, w, 100)
	if report.NS != "n1" || report.Init != 100 {
		t.Fatalf("report = %+v, want namespace n1 and init 100", report)
	}
	if report.Total != 3 {
		t.Fatalf("report.Total = %d, want 3", report.Total)
	}
	if _, err := w.ExitInit(100); err == nil {
		t.Fatal("a second ExitInit for the same init was accepted")
	}
}

func TestExitInitOrdersProcessTreeDeepToShallow(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 200, "n1", 100)
	mustProcess(t, w, 300, "n1", 200)
	mustProcess(t, w, 400, "n1", 300)
	mustMarkInit(t, w, 100)

	report := mustExitInit(t, w, 100)
	wantPids(t, reportPids(report), 400, 300, 200, 100)
	if report.Total != 4 {
		t.Fatalf("report.Total = %d, want 4", report.Total)
	}
	wantPids(t, w.Order("n1"), 400, 300, 200, 100)
	for _, pid := range []int{100, 200, 300, 400} {
		stage, ok := w.Status(pid)
		if !ok {
			t.Fatalf("Status(%d) reports no slip after ExitInit", pid)
		}
		if stage != impl.SlipReady {
			t.Fatalf("Status(%d) = %q, want %q", pid, stage, impl.SlipReady)
		}
	}
}

func TestExitInitOrdersNamespaceSubtreeDeepFirst(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "outer", "")
	mustNamespace(t, w, "inner", "outer")
	mustNamespace(t, w, "deep", "inner")
	mustProcess(t, w, 1000, "outer", 0)
	mustProcess(t, w, 1100, "inner", 0)
	mustProcess(t, w, 1200, "deep", 0)
	mustProcess(t, w, 1300, "deep", 1200)
	mustProcess(t, w, 1400, "inner", 1100)
	mustMarkInit(t, w, 1000)
	mustMarkInit(t, w, 1100)
	mustMarkInit(t, w, 1200)

	report := mustExitInit(t, w, 1000)
	wantPids(t, reportPids(report), 1300, 1200, 1400, 1100, 1000)
	wantSetPids(t, w.Pending("outer"), 1000)
	wantSetPids(t, w.Pending("inner"), 1100, 1400)
	wantSetPids(t, w.Pending("deep"), 1200, 1300)
}

func TestPendingAndStatusBeforeCollection(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 200, "n1", 100)
	mustProcess(t, w, 300, "n1", 200)
	mustMarkInit(t, w, 100)

	wantSetPids(t, w.Pending("n1"), 100, 200, 300)
	if stage, ok := w.Status(100); !ok || stage != impl.SlipPending {
		t.Fatalf("Status(100) = %q/%v before ExitInit, want %q", stage, ok, impl.SlipPending)
	}
	if stage, ok := w.Status(999); ok {
		t.Fatalf("Status(999) = %q for an unknown process", stage)
	}

	mustExitInit(t, w, 100)
	wantSetPids(t, w.Pending("n1"), 100, 200, 300)
	if stage, ok := w.Status(300); !ok || stage != impl.SlipReady {
		t.Fatalf("Status(300) = %q/%v after ExitInit, want %q", stage, ok, impl.SlipReady)
	}
	if _, err := w.Reap(300, 200); err != nil {
		t.Fatalf("Reap(300, 200) failed: %v", err)
	}
	wantSetPids(t, w.Pending("n1"), 100, 200)
	if stage, ok := w.Status(300); !ok || stage != impl.SlipReaped {
		t.Fatalf("Status(300) = %q/%v after Reap, want %q", stage, ok, impl.SlipReaped)
	}
	stats := w.Stats()
	if stats.Ready != 2 || stats.Reaped != 1 || stats.Pending != 0 {
		t.Fatalf("Stats = %+v, want 2 ready, 1 reaped and 0 pending", stats)
	}
}

func TestReapOnlyByDirectParentWithAudit(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 200, "n1", 100)
	mustProcess(t, w, 300, "n1", 200)
	mustProcess(t, w, 400, "n1", 100)
	mustMarkInit(t, w, 100)
	mustExitInit(t, w, 100)

	if _, err := w.Reap(300, 400); !errors.Is(err, impl.ErrNotDirectChild) {
		t.Fatalf("Reap of a grandchild by an uncle error = %v, want ErrNotDirectChild", err)
	}
	if stats := w.Stats(); stats.Denied != 1 {
		t.Fatalf("Stats.Denied = %d after one refused reap, want 1", stats.Denied)
	}
	if stage, ok := w.Status(300); !ok || stage != impl.SlipReady {
		t.Fatalf("Status(300) = %q/%v after a refused reap, want %q", stage, ok, impl.SlipReady)
	}
	if _, err := w.Reap(300, 999); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Reap by an unknown process error = %v, want ErrProcessNotFound", err)
	}
	if stats := w.Stats(); stats.Denied != 1 {
		t.Fatalf("Stats.Denied = %d after an unknown reaper, want the unchanged 1", stats.Denied)
	}

	info, err := w.Reap(300, 200)
	if err != nil {
		t.Fatalf("Reap of a direct child by its parent failed: %v", err)
	}
	if info.Pid != 300 || info.NS != "n1" {
		t.Fatalf("reaped record = %+v, want pid 300 in n1", info)
	}
	if stage, ok := w.Status(300); !ok || stage != impl.SlipReaped {
		t.Fatalf("Status(300) = %q/%v after Reap, want %q", stage, ok, impl.SlipReaped)
	}
	wantSetPids(t, w.Pending("n1"), 100, 200, 400)
}

func TestInitTicketCollectsWholeCascade(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 200, "n1", 100)
	mustProcess(t, w, 201, "n1", 100)
	mustProcess(t, w, 300, "n1", 200)
	mustMarkInit(t, w, 100)
	report := mustExitInit(t, w, 100)
	codes := reportCodes(report)

	info, err := w.Reap(200, 100)
	if err != nil {
		t.Fatalf("Reap(200, 100) failed: %v", err)
	}
	if info.Pid != 200 || info.Code != codes[200] {
		t.Fatalf("init ticket record = %+v, want pid 200 with code %d", info, codes[200])
	}
	if got := w.Pending("n1"); len(got) != 0 {
		t.Fatalf("Pending(n1) = %v after the init ticket collected the set, want empty", got)
	}

	order := w.Order("n1")
	if len(order) != 4 {
		t.Fatalf("Order(n1) = %v after collection, want the four saved records", order)
	}
	if order[0] != 300 || order[3] != 100 {
		t.Fatalf("Order(n1) = %v, want the grandchild first and the init last", order)
	}
	wantSetPids(t, order[1:3], 200, 201)
}

func TestNonInitCannotCollectCascade(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 200, "n1", 100)
	mustProcess(t, w, 201, "n1", 100)
	mustProcess(t, w, 300, "n1", 200)
	mustMarkInit(t, w, 100)
	mustExitInit(t, w, 100)

	if _, err := w.Reap(300, 201); !errors.Is(err, impl.ErrNotDirectChild) {
		t.Fatalf("Reap of a cascade record by a sibling error = %v, want ErrNotDirectChild", err)
	}
	if _, err := w.Reap(200, 201); !errors.Is(err, impl.ErrNotDirectChild) {
		t.Fatalf("Reap of a sibling error = %v, want ErrNotDirectChild", err)
	}
	if stats := w.Stats(); stats.Denied != 2 {
		t.Fatalf("Stats.Denied = %d after two refused reaps, want 2", stats.Denied)
	}
	if stage, ok := w.Status(200); !ok || stage != impl.SlipReady {
		t.Fatalf("Status(200) = %q/%v after refused reaps, want %q", stage, ok, impl.SlipReady)
	}
	wantSetPids(t, w.Pending("n1"), 100, 200, 201, 300)

	info, err := w.Reap(300, 200)
	if err != nil {
		t.Fatalf("Reap of a direct child by its parent failed: %v", err)
	}
	if info.Pid != 300 {
		t.Fatalf("reaped record = %+v, want pid 300", info)
	}
}

func TestRepeatedReapKeepsRecord(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 200, "n1", 100)
	mustProcess(t, w, 300, "n1", 200)
	mustMarkInit(t, w, 100)
	report := mustExitInit(t, w, 100)
	codes := reportCodes(report)

	first, err := w.Reap(300, 200)
	if err != nil {
		t.Fatalf("Reap(300, 200) failed: %v", err)
	}
	if first.Code != codes[300] {
		t.Fatalf("first record code = %d, want the generation-time code %d", first.Code, codes[300])
	}
	if _, err := w.Reap(300, 200); !errors.Is(err, impl.ErrAlreadyReaped) {
		t.Fatalf("second Reap error = %v, want ErrAlreadyReaped", err)
	}
	if _, err := w.Reap(300, 300); !errors.Is(err, impl.ErrAlreadyReaped) {
		t.Fatalf("Reap of a reaped record by another caller error = %v, want ErrAlreadyReaped", err)
	}
	if stage, ok := w.Status(300); !ok || stage != impl.SlipReaped {
		t.Fatalf("Status(300) = %q/%v after repeated Reap, want %q", stage, ok, impl.SlipReaped)
	}
	wantPids(t, w.Order("n1"), 300, 200, 100)

	info, err := w.Reap(200, 100)
	if err != nil {
		t.Fatalf("init ticket Reap(200, 100) failed: %v", err)
	}
	if info.Code != codes[200] {
		t.Fatalf("record code = %d, want the generation-time code %d", info.Code, codes[200])
	}
}

func TestOrderFixedAtGeneration(t *testing.T) {
	first := newExitTable(t)
	mustNamespace(t, first, "n1", "")
	mustProcess(t, first, 100, "n1", 0)
	mustProcess(t, first, 200, "n1", 100)
	mustProcess(t, first, 300, "n1", 200)
	mustMarkInit(t, first, 100)
	firstReport := mustExitInit(t, first, 100)

	second := newExitTable(t)
	mustNamespace(t, second, "n1", "")
	mustProcess(t, second, 300, "n1", 200)
	mustProcess(t, second, 200, "n1", 100)
	mustProcess(t, second, 100, "n1", 0)
	mustMarkInit(t, second, 100)
	secondReport := mustExitInit(t, second, 100)

	wantPids(t, reportPids(firstReport), 300, 200, 100)
	wantPids(t, reportPids(secondReport), 300, 200, 100)
	wantPids(t, first.Order("n1"), 300, 200, 100)
	wantPids(t, second.Order("n1"), 300, 200, 100)
}

func TestExitCodeStableAcrossDeliveryOrder(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 200, "n1", 100)
	mustProcess(t, w, 201, "n1", 100)
	mustProcess(t, w, 300, "n1", 200)
	mustMarkInit(t, w, 100)
	report := mustExitInit(t, w, 100)
	codes := reportCodes(report)

	deep, err := w.Reap(300, 200)
	if err != nil {
		t.Fatalf("Reap(300, 200) failed: %v", err)
	}
	if deep.Code != codes[300] {
		t.Fatalf("deep record code = %d, want %d", deep.Code, codes[300])
	}
	rest, err := w.Reap(201, 100)
	if err != nil {
		t.Fatalf("Reap(201, 100) failed: %v", err)
	}
	if rest.Code != codes[201] {
		t.Fatalf("collected record code = %d, want %d", rest.Code, codes[201])
	}
	wantPids(t, w.Order("n1"), reportPids(report)...)
}

func TestSnapshotRestoreKeepsOrderAndPending(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "outer", "")
	mustNamespace(t, w, "inner", "outer")
	mustProcess(t, w, 1000, "outer", 0)
	mustProcess(t, w, 1100, "inner", 0)
	mustProcess(t, w, 1200, "inner", 1100)
	mustProcess(t, w, 1300, "outer", 1000)
	mustMarkInit(t, w, 1000)
	mustMarkInit(t, w, 1100)
	mustExitInit(t, w, 1000)

	order := w.Order("outer")
	wantPids(t, order, 1200, 1100, 1300, 1000)
	snap := w.Snapshot()

	restored := newExitTable(t)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore of a self-made snapshot failed: %v", err)
	}
	wantPids(t, restored.Order("outer"), order...)
	wantSetPids(t, restored.Pending("outer"), 1000, 1300)
	wantSetPids(t, restored.Pending("inner"), 1100, 1200)
	if stage, ok := restored.Status(1200); !ok || stage != impl.SlipReady {
		t.Fatalf("Status(1200) = %q/%v after Restore, want %q", stage, ok, impl.SlipReady)
	}

	if _, err := restored.Reap(1200, 1100); err != nil {
		t.Fatalf("Reap(1200, 1100) failed after Restore: %v", err)
	}
	wantSetPids(t, restored.Pending("inner"), 1100)
	if _, err := restored.Reap(1100, 1000); err != nil {
		t.Fatalf("init ticket Reap(1100, 1000) failed after Restore: %v", err)
	}
	if len(restored.Pending("outer")) != 0 || len(restored.Pending("inner")) != 0 {
		t.Fatalf("restored pending lists = %v/%v after collection, want empty",
			restored.Pending("outer"), restored.Pending("inner"))
	}
}

func TestRestoreRejectsOrderMismatch(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 200, "n1", 100)
	mustProcess(t, w, 300, "n1", 200)
	mustMarkInit(t, w, 100)
	mustExitInit(t, w, 100)

	live := w.Order("n1")
	wantPids(t, live, 300, 200, 100)
	snap := w.Snapshot()
	if len(snap.Cascades) != 1 {
		t.Fatalf("snapshot holds %d terminal sets, want 1", len(snap.Cascades))
	}

	wrong := snap
	wrong.Cascades = append([]impl.CascadeRecord(nil), snap.Cascades...)
	wrong.Cascades[0].Order = []int{100, 200, 300}
	if err := w.Restore(wrong); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a shallow-first order error = %v, want ErrInvalidSnapshot", err)
	}
	wantPids(t, w.Order("n1"), live...)
	wantSetPids(t, w.Pending("n1"), 100, 200, 300)
	if stage, ok := w.Status(200); !ok || stage != impl.SlipReady {
		t.Fatalf("Status(200) = %q/%v after a rejected Restore, want %q", stage, ok, impl.SlipReady)
	}

	extra := snap
	extra.Cascades = append([]impl.CascadeRecord(nil), snap.Cascades...)
	extra.Cascades[0].Order = append(append([]int(nil), snap.Cascades[0].Order...), 777)
	if err := w.Restore(extra); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with an unknown pid in the order error = %v, want ErrInvalidSnapshot", err)
	}
	wantPids(t, w.Order("n1"), live...)
}

type cascadeObservation struct {
	orderLen int
	cascades int
	stage    impl.SlipStatus
	found    bool
}

func TestConcurrentObserversSeeWholeCascade(t *testing.T) {
	w := newExitTable(t)
	mustNamespace(t, w, "n1", "")
	mustProcess(t, w, 100, "n1", 0)
	mustProcess(t, w, 200, "n1", 100)
	mustProcess(t, w, 201, "n1", 100)
	mustProcess(t, w, 202, "n1", 100)
	mustMarkInit(t, w, 100)

	const readers = 8
	const loops = 200
	start := make(chan struct{})
	out := make(chan cascadeObservation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				order := w.Order("n1")
				stage, found := w.Status(200)
				snap := w.Snapshot()
				out <- cascadeObservation{
					orderLen: len(order),
					cascades: len(snap.Cascades),
					stage:    stage,
					found:    found,
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustExitInit(t, w, 100)
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if obs.orderLen != 0 && obs.orderLen != 4 {
			t.Fatalf("observed a partial terminal set of %d records", obs.orderLen)
		}
		if obs.cascades != 0 && obs.cascades != 1 {
			t.Fatalf("observed %d terminal sets during one init exit", obs.cascades)
		}
		if !obs.found {
			t.Fatal("Status lost a registered process during the init exit")
		}
		if obs.stage != impl.SlipPending && obs.stage != impl.SlipReady {
			t.Fatalf("observed slip stage %q during the init exit", obs.stage)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d snapshots, want %d", seen, readers*loops)
	}

	final := w.Order("n1")
	if len(final) != 4 || final[3] != 100 {
		t.Fatalf("Order(n1) = %v after the init exit, want four records with the init last", final)
	}
	wantSetPids(t, final, 100, 200, 201, 202)
	for _, pid := range []int{100, 200, 201, 202} {
		if stage, ok := w.Status(pid); !ok || stage != impl.SlipReady {
			t.Fatalf("Status(%d) = %q/%v after the init exit, want %q", pid, stage, ok, impl.SlipReady)
		}
	}
}
