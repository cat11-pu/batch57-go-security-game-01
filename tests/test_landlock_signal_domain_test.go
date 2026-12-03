package task

import (
	"encoding/json"
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-06"
)

func newDomain(t *testing.T) *impl.SignalScopeDomain {
	t.Helper()
	d := impl.NewSignalScopeDomain()
	if d == nil {
		t.Fatal("NewSignalScopeDomain returned nil")
	}
	return d
}

func mustCreate(t *testing.T, d *impl.SignalScopeDomain, pid, parent, uid int) {
	t.Helper()
	if err := d.CreateProcess(pid, parent, uid); err != nil {
		t.Fatalf("CreateProcess(%d, %d, %d) failed: %v", pid, parent, uid, err)
	}
}

func mustRestrict(t *testing.T, d *impl.SignalScopeDomain, pid int, layers []impl.ScopeLayer) {
	t.Helper()
	if err := d.Restrict(pid, layers); err != nil {
		t.Fatalf("Restrict(%d, %+v) failed: %v", pid, layers, err)
	}
}

func TestNewDomainStartsAtRootDomain(t *testing.T) {
	d := newDomain(t)
	view, err := d.DomainOf(0)
	if err != nil {
		t.Fatalf("DomainOf(0) failed: %v", err)
	}
	if view.Depth != 0 || len(view.Layers) != 0 {
		t.Fatalf("root domain = depth %d with %d layers, want depth 0 with no layers", view.Depth, len(view.Layers))
	}
	if view.Fingerprint == "" {
		t.Fatal("root domain fingerprint is empty")
	}
	if _, err := d.DomainOf(4242); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("DomainOf(4242) error = %v, want ErrProcessNotFound", err)
	}
	stats := d.Stats()
	if stats.Processes != 1 || stats.Layers != 0 || stats.Allowed != 0 || stats.Denied != 0 || stats.Violations != 0 {
		t.Fatalf("Stats() = %+v, want one root process and zero counters", stats)
	}
}

func TestCreateProcessRequiresExistingParent(t *testing.T) {
	d := newDomain(t)
	if err := d.CreateProcess(100, 777, 10); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("CreateProcess with a missing parent error = %v, want ErrProcessNotFound", err)
	}
	if err := d.CreateProcess(0, 0, 10); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("CreateProcess reusing the root process number error = %v, want ErrProcessNotFound", err)
	}
	mustCreate(t, d, 100, 0, 10)
	if err := d.CreateProcess(100, 0, 11); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("CreateProcess with a duplicate process number error = %v, want ErrProcessNotFound", err)
	}
	view, err := d.DomainOf(100)
	if err != nil {
		t.Fatalf("DomainOf(100) failed: %v", err)
	}
	if view.UID != 10 || view.Parent != 0 || view.Depth != 0 {
		t.Fatalf("process view = %+v, want uid 10 under parent 0 at depth 0", view)
	}
	if stats := d.Stats(); stats.Processes != 2 {
		t.Fatalf("Stats().Processes = %d, want 2 after the root and one child", stats.Processes)
	}
}

func TestCreateProcessInheritsParentDomain(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 10, 0, 5)
	mustRestrict(t, d, 10, []impl.ScopeLayer{{Name: "net", Signals: []int{15, 9}}})
	mustCreate(t, d, 11, 10, 5)
	parentView, err := d.DomainOf(10)
	if err != nil {
		t.Fatalf("DomainOf(10) failed: %v", err)
	}
	childView, err := d.DomainOf(11)
	if err != nil {
		t.Fatalf("DomainOf(11) failed: %v", err)
	}
	if childView.Parent != 10 || childView.UID != 5 || childView.Depth != 1 {
		t.Fatalf("child view = %+v, want parent 10, uid 5, depth 1", childView)
	}
	if childView.Fingerprint != parentView.Fingerprint {
		t.Fatalf("child fingerprint %q != parent fingerprint %q", childView.Fingerprint, parentView.Fingerprint)
	}
	if len(childView.Layers) != 1 || childView.Layers[0].Name != "net" {
		t.Fatalf("child layers = %+v, want the inherited net layer", childView.Layers)
	}
}

func TestRestrictAppendsLayersOnly(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 200, 0, 8)
	before, err := d.DomainOf(200)
	if err != nil {
		t.Fatalf("DomainOf(200) before Restrict failed: %v", err)
	}
	mustRestrict(t, d, 200, []impl.ScopeLayer{
		{Name: "net", Signals: []int{9}},
		{Name: "fs", Signals: []int{3, 7}},
	})
	after, err := d.DomainOf(200)
	if err != nil {
		t.Fatalf("DomainOf(200) after Restrict failed: %v", err)
	}
	if after.Depth != 2 || len(after.Layers) != 2 {
		t.Fatalf("restricted domain = %+v, want depth 2 with two layers", after)
	}
	if after.Layers[0].Name != "net" || after.Layers[1].Name != "fs" {
		t.Fatalf("layer order = %q, %q; want net then fs", after.Layers[0].Name, after.Layers[1].Name)
	}
	if after.Fingerprint == before.Fingerprint {
		t.Fatal("restricting did not change the domain fingerprint")
	}
	if stats := d.Stats(); stats.Layers != 2 {
		t.Fatalf("Stats().Layers = %d, want 2", stats.Layers)
	}
	mustRestrict(t, d, 200, []impl.ScopeLayer{{Name: "net", Signals: []int{9}}})
	again, err := d.DomainOf(200)
	if err != nil {
		t.Fatalf("DomainOf(200) after repeated Restrict failed: %v", err)
	}
	if again.Depth != 2 {
		t.Fatalf("re-applying an existing layer changed depth to %d, want 2", again.Depth)
	}
}

func TestRestrictRejectsWidening(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 300, 0, 9)
	mustRestrict(t, d, 300, []impl.ScopeLayer{{Name: "net", Signals: []int{9, 7}}})
	if err := d.Restrict(300, []impl.ScopeLayer{{Name: "net", Signals: []int{9}}}); !errors.Is(err, impl.ErrDomainMismatch) {
		t.Fatalf("Restrict removing a declared signal error = %v, want ErrDomainMismatch", err)
	}
	if err := d.Restrict(300, []impl.ScopeLayer{{Name: "net", Signals: []int{7, 9, 15}}}); !errors.Is(err, impl.ErrDomainMismatch) {
		t.Fatalf("Restrict adding a signal to a sealed layer error = %v, want ErrDomainMismatch", err)
	}
	view, err := d.DomainOf(300)
	if err != nil {
		t.Fatalf("DomainOf(300) failed: %v", err)
	}
	if view.Depth != 1 || len(view.Layers) != 1 {
		t.Fatalf("domain after rejected Restrict = %+v, want one unchanged layer", view)
	}
	signals := view.Layers[0].Signals
	if len(signals) != 2 || signals[0] != 7 || signals[1] != 9 {
		t.Fatalf("layer signals = %v, want [7 9]", signals)
	}
	if err := d.Restrict(999, []impl.ScopeLayer{{Name: "net", Signals: []int{9}}}); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Restrict on an unknown process error = %v, want ErrProcessNotFound", err)
	}
}

func TestSendSignalSameDomainAllowed(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 400, 0, 4)
	mustCreate(t, d, 401, 0, 4)
	verdict, err := d.SendSignal(400, 401, 9, 100)
	if err != nil {
		t.Fatalf("SendSignal failed: %v", err)
	}
	if !verdict.Allowed {
		t.Fatal("same-domain delivery was not allowed")
	}
	if verdict.FromPID != 400 || verdict.ToPID != 401 || verdict.Signal != 9 || verdict.Tick != 100 {
		t.Fatalf("verdict = %+v, want 400 -> 401 signal 9 at tick 100", verdict)
	}
	if verdict.FromDomain == "" || verdict.FromDomain != verdict.ToDomain {
		t.Fatalf("verdict domains = %q / %q, want the same non-empty fingerprint", verdict.FromDomain, verdict.ToDomain)
	}
	if stats := d.Stats(); stats.Allowed != 1 || stats.Denied != 0 || stats.Violations != 0 {
		t.Fatalf("Stats() = %+v, want one allowed delivery and no violation", stats)
	}
}

func TestSendSignalToDescendantDomainAllowed(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 500, 0, 6)
	mustRestrict(t, d, 500, []impl.ScopeLayer{{Name: "io", Signals: []int{10}}})
	mustCreate(t, d, 501, 500, 6)
	verdict, err := d.SendSignal(0, 501, 10, 101)
	if err != nil {
		t.Fatalf("SendSignal to a descendant domain failed: %v", err)
	}
	if !verdict.Allowed {
		t.Fatal("descendant-domain delivery was not allowed")
	}
	if verdict.FromDomain == "" || verdict.ToDomain == "" || verdict.FromDomain == verdict.ToDomain {
		t.Fatalf("descendant verdict domains = %q / %q, want two distinct fingerprints", verdict.FromDomain, verdict.ToDomain)
	}
	if stats := d.Stats(); stats.Allowed != 1 || stats.Denied != 0 {
		t.Fatalf("Stats() = %+v, want one allowed delivery", stats)
	}
}

func TestSendSignalToAncestorDenied(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 600, 0, 3)
	mustCreate(t, d, 601, 600, 3)
	mustRestrict(t, d, 600, []impl.ScopeLayer{{Name: "net", Signals: []int{9}}})
	verdict, err := d.SendSignal(600, 601, 9, 102)
	if !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("SendSignal to an ancestor domain error = %v, want ErrScopeDenied", err)
	}
	if verdict.Allowed {
		t.Fatal("ancestor-domain delivery reported Allowed")
	}
	if verdict.FromDomain == "" || verdict.ToDomain == "" || verdict.FromDomain == verdict.ToDomain {
		t.Fatalf("denied verdict domains = %q / %q, want two distinct non-empty fingerprints", verdict.FromDomain, verdict.ToDomain)
	}
	if verdict.Reason == "" {
		t.Fatal("denied verdict carries an empty reason")
	}
	stats := d.Stats()
	if stats.Violations != 1 || stats.Denied != 1 || stats.Allowed != 0 {
		t.Fatalf("Stats() = %+v, want one denial and one violation", stats)
	}
}

func TestSendSignalRejectsInvalidSignalAndMissingTarget(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 700, 0, 2)
	if _, err := d.SendSignal(700, 700, 0, 103); !errors.Is(err, impl.ErrInvalidSignal) {
		t.Fatalf("SendSignal with signal 0 error = %v, want ErrInvalidSignal", err)
	}
	if _, err := d.SendSignal(700, 700, 65, 103); !errors.Is(err, impl.ErrInvalidSignal) {
		t.Fatalf("SendSignal with signal 65 error = %v, want ErrInvalidSignal", err)
	}
	if _, err := d.SendSignal(700, 999, 9, 104); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("SendSignal to an unknown target error = %v, want ErrProcessNotFound", err)
	}
	if _, err := d.SendSignal(999, 700, 9, 104); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("SendSignal from an unknown sender error = %v, want ErrProcessNotFound", err)
	}
	if stats := d.Stats(); stats.Allowed != 0 || stats.Denied != 0 || stats.Violations != 0 {
		t.Fatalf("Stats() after rejected deliveries = %+v, want zero counters", stats)
	}
}

func TestUndeclaredSignalLayerIgnored(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 800, 0, 1)
	mustRestrict(t, d, 800, []impl.ScopeLayer{{Name: "net", Signals: []int{9}}})
	mustCreate(t, d, 801, 800, 1)
	mustCreate(t, d, 802, 801, 1)
	mustRestrict(t, d, 802, []impl.ScopeLayer{{Name: "fs", Signals: []int{15}}})
	// For signal 9 the fs layer declares nothing, so it stays out of the
	// decision and the two net layers decide the delivery.
	if _, err := d.SendSignal(802, 800, 9, 105); err != nil {
		t.Fatalf("SendSignal(802, 800, 9) error = %v, want the undeclared fs layer ignored", err)
	}
	// For signal 15 the fs layer does declare the signal and the target lacks
	// it, so the delivery must be denied.
	verdict, err := d.SendSignal(802, 800, 15, 106)
	if !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("SendSignal(802, 800, 15) error = %v, want ErrScopeDenied", err)
	}
	if verdict.Allowed {
		t.Fatal("a signal declared by the fs layer was allowed past a target without it")
	}
	if stats := d.Stats(); stats.Allowed != 1 || stats.Denied != 1 || stats.Violations != 1 {
		t.Fatalf("Stats() = %+v, want one allowed and one denied delivery", stats)
	}
}

func TestCheckPairReportsDomainRelation(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 900, 0, 2)
	mustRestrict(t, d, 900, []impl.ScopeLayer{{Name: "net", Signals: []int{9}}})
	mustCreate(t, d, 901, 900, 2)
	if ok, reason := d.CheckPair(900, 901); !ok || reason == "" {
		t.Fatalf("CheckPair(900, 901) = %v, %q; want the same domain accepted", ok, reason)
	}
	if ok, reason := d.CheckPair(900, 0); ok || reason == "" {
		t.Fatalf("CheckPair(900, 0) = %v, %q; want the ancestor domain rejected", ok, reason)
	}
	if ok, _ := d.CheckPair(4242, 900); ok {
		t.Fatal("CheckPair with an unknown sender reported accepted")
	}
}

func TestInheritExecReportsMissingProcess(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 1000, 0, 3)
	if err := d.InheritExec(4242); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("InheritExec on an unknown process error = %v, want ErrProcessNotFound", err)
	}
	if err := d.InheritExec(1000); err != nil {
		t.Fatalf("InheritExec on a live process failed: %v", err)
	}
	if _, err := d.DomainOf(1000); err != nil {
		t.Fatalf("process disappeared after InheritExec: %v", err)
	}
}

func TestRemoveProcessKeepsChildDomain(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 1100, 0, 3)
	mustRestrict(t, d, 1100, []impl.ScopeLayer{{Name: "net", Signals: []int{9}}})
	mustCreate(t, d, 1101, 1100, 3)
	before, err := d.DomainOf(1101)
	if err != nil {
		t.Fatalf("DomainOf(1101) before removal failed: %v", err)
	}
	if err := d.RemoveProcess(1100); err != nil {
		t.Fatalf("RemoveProcess(1100) failed: %v", err)
	}
	if _, err := d.DomainOf(1100); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("DomainOf on a removed process error = %v, want ErrProcessNotFound", err)
	}
	after, err := d.DomainOf(1101)
	if err != nil {
		t.Fatalf("child vanished together with its parent: %v", err)
	}
	if after.Depth != before.Depth || after.Fingerprint != before.Fingerprint {
		t.Fatalf("child domain changed from %+v to %+v after the parent exited", before, after)
	}
	if len(after.Layers) != 1 || after.Layers[0].Name != "net" {
		t.Fatalf("child layers = %+v, want the inherited net layer", after.Layers)
	}
	mustCreate(t, d, 1102, 1101, 3)
	if _, err := d.SendSignal(1101, 1102, 9, 110); err != nil {
		t.Fatalf("child could not signal inside its own domain after the parent exited: %v", err)
	}
	if err := d.RemoveProcess(1100); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("repeated RemoveProcess error = %v, want ErrProcessNotFound", err)
	}
	if stats := d.Stats(); stats.Processes != 3 {
		t.Fatalf("Stats().Processes = %d, want root, child and grandchild", stats.Processes)
	}
}

func TestConcurrentRestrictIsAtomic(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 1200, 0, 4)
	layers := []impl.ScopeLayer{
		{Name: "net", Signals: []int{1}},
		{Name: "fs", Signals: []int{2}},
		{Name: "io", Signals: []int{3}},
	}
	const readers = 8
	const loops = 50
	start := make(chan struct{})
	depths := make(chan int, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				view, err := d.DomainOf(1200)
				if err != nil {
					depths <- -1
					continue
				}
				depths <- view.Depth
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustRestrict(t, d, 1200, layers)
	wg.Wait()
	close(depths)
	seen := 0
	for depth := range depths {
		seen++
		if depth != 0 && depth != len(layers) {
			t.Fatalf("reader saw depth %d, want 0 or %d (no half-applied chain)", depth, len(layers))
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d depths, want %d", seen, readers*loops)
	}
	final, err := d.DomainOf(1200)
	if err != nil {
		t.Fatalf("DomainOf(1200) after the concurrent Restrict failed: %v", err)
	}
	if final.Depth != len(layers) {
		t.Fatalf("final depth = %d, want %d", final.Depth, len(layers))
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	d := newDomain(t)
	mustCreate(t, d, 1300, 0, 5)
	mustRestrict(t, d, 1300, []impl.ScopeLayer{{Name: "net", Signals: []int{9, 15}}})
	mustCreate(t, d, 1301, 1300, 5)
	mustCreate(t, d, 1302, 0, 6)
	if _, err := d.SendSignal(1300, 1301, 9, 200); err != nil {
		t.Fatalf("same-domain delivery before snapshot failed: %v", err)
	}
	if _, err := d.SendSignal(1301, 1302, 9, 201); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("ancestor-domain delivery before snapshot error = %v, want ErrScopeDenied", err)
	}
	beforeView, err := d.DomainOf(1301)
	if err != nil {
		t.Fatalf("DomainOf(1301) before snapshot failed: %v", err)
	}
	beforeStats := d.Stats()
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newDomain(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	afterView, err := restored.DomainOf(1301)
	if err != nil {
		t.Fatalf("DomainOf(1301) after restore failed: %v", err)
	}
	if afterView.Depth != beforeView.Depth || afterView.Fingerprint != beforeView.Fingerprint {
		t.Fatalf("restored domain = %+v, want %+v", afterView, beforeView)
	}
	if stats := restored.Stats(); stats != beforeStats {
		t.Fatalf("restored Stats() = %+v, want %+v", stats, beforeStats)
	}
	if _, err := restored.SendSignal(1301, 1302, 9, 202); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("ancestor-domain delivery after restore error = %v, want ErrScopeDenied", err)
	}
	if _, err := restored.SendSignal(1300, 1301, 9, 203); err != nil {
		t.Fatalf("same-domain delivery after restore failed: %v", err)
	}
	steady := restored.Stats()

	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	unknownParent := impl.SnapshotData{Processes: []impl.ProcessState{
		{PID: 0, UID: 0, Parent: -1, Chain: []impl.ScopeLayer{}},
		{PID: 50, UID: 1, Parent: 999, Chain: []impl.ScopeLayer{}},
	}}
	dataUnknownParent, err := json.Marshal(unknownParent)
	if err != nil {
		t.Fatalf("marshal snapshot with an unknown parent failed: %v", err)
	}
	if err := restored.Restore(dataUnknownParent); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot with an unknown parent error = %v, want ErrInvalidSnapshot", err)
	}
	missingChain := impl.SnapshotData{Processes: []impl.ProcessState{
		{PID: 0, UID: 0, Parent: -1},
	}}
	dataMissingChain, err := json.Marshal(missingChain)
	if err != nil {
		t.Fatalf("marshal snapshot with a missing chain failed: %v", err)
	}
	if err := restored.Restore(dataMissingChain); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot with a missing chain error = %v, want ErrInvalidSnapshot", err)
	}
	if stats := restored.Stats(); stats != steady {
		t.Fatalf("rejected Restore changed the state to %+v, want %+v", stats, steady)
	}
	view, err := restored.DomainOf(1301)
	if err != nil || view.Fingerprint != beforeView.Fingerprint {
		t.Fatalf("rejected Restore damaged the domain: view %+v, error %v", view, err)
	}
}
