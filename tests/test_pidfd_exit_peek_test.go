package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-12"
)

func newPeek(t *testing.T) *impl.PidfdExitPeek {
	t.Helper()
	p := impl.NewPidfdExitPeek()
	if p == nil {
		t.Fatal("NewPidfdExitPeek returned nil")
	}
	return p
}

func mustOpen(t *testing.T, p *impl.PidfdExitPeek, pid int) {
	t.Helper()
	if err := p.Open(pid); err != nil {
		t.Fatalf("Open(%d) failed: %v", pid, err)
	}
}

func mustMarkExited(t *testing.T, p *impl.PidfdExitPeek, pid, code int) {
	t.Helper()
	if err := p.MarkExited(pid, code); err != nil {
		t.Fatalf("MarkExited(%d, %d) failed: %v", pid, code, err)
	}
}

func mustDup(t *testing.T, p *impl.PidfdExitPeek, pid int, name string) {
	t.Helper()
	if err := p.Dup(pid, name); err != nil {
		t.Fatalf("Dup(%d, %q) failed: %v", pid, name, err)
	}
}

func mustPeek(t *testing.T, p *impl.PidfdExitPeek, pid int) impl.ExitInfo {
	t.Helper()
	info, ok, err := p.Peek(pid)
	if err != nil {
		t.Fatalf("Peek(%d) failed: %v", pid, err)
	}
	if !ok {
		t.Fatalf("Peek(%d) reports no exit record", pid)
	}
	return info
}

func TestOpenRegistersOneSlipPerPid(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 3901)
	st, ok := p.Status(3901)
	if !ok || st != impl.Waiting {
		t.Fatalf("Status after Open = %q/%v, want %q/true", st, ok, impl.Waiting)
	}

	mustOpen(t, p, 3901)
	if stats := p.Stats(); stats.Slips != 1 {
		t.Fatalf("repeated Open created %d slips, want 1", stats.Slips)
	}

	mustMarkExited(t, p, 3901, 6)
	mustOpen(t, p, 3901)
	if st, ok := p.Status(3901); !ok || st != impl.Exited {
		t.Fatalf("Status after a reopen = %q/%v, want the existing %q slip", st, ok, impl.Exited)
	}
	if info := mustPeek(t, p, 3901); info.Code != 6 {
		t.Fatalf("Peek after a reopen code = %d, want the retained 6", info.Code)
	}

	mustOpen(t, p, 3902)
	stats := p.Stats()
	if stats.Slips != 2 || stats.Active != 2 || stats.Exited != 1 || stats.Reaped != 0 {
		t.Fatalf("Stats = %+v, want two slips with one exited", stats)
	}
}

func TestOpenRejectsNonPositivePid(t *testing.T) {
	p := newPeek(t)
	for _, pid := range []int{0, -1, -999} {
		if err := p.Open(pid); !errors.Is(err, impl.ErrInvalidPid) {
			t.Fatalf("Open(%d) error = %v, want ErrInvalidPid", pid, err)
		}
	}
	if stats := p.Stats(); stats.Slips != 0 {
		t.Fatalf("Stats after rejected opens = %+v, want no slips", stats)
	}
	if _, ok := p.Status(0); ok {
		t.Fatal("a rejected Open registered a slip for pid 0")
	}
}

func TestUnknownSlipReportsNotFound(t *testing.T) {
	p := newPeek(t)
	if st, ok := p.Status(9123); ok || st != impl.SlipStatus("") {
		t.Fatalf("Status of an unknown pid = %q/%v, want the zero status and false", st, ok)
	}
	if _, _, err := p.Peek(9123); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Peek of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if _, err := p.Reap(9123); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Reap of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if err := p.Dup(9123, "reader"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Dup of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if err := p.CloseCopy(9123, "reader"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("CloseCopy of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if got := p.Copies(9123); got != 0 {
		t.Fatalf("Copies of an unknown pid = %d, want 0", got)
	}
	if got := p.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats with no slip = %+v, want the zero value", got)
	}
}

func TestMarkExitedAdvancesSlipAndKeepsFirstCode(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 4001)
	if err := p.MarkExited(4055, 7); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("MarkExited on an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	mustMarkExited(t, p, 4001, 7)
	if st, ok := p.Status(4001); !ok || st != impl.Exited {
		t.Fatalf("Status after MarkExited = %q/%v, want %q/true", st, ok, impl.Exited)
	}

	mustMarkExited(t, p, 4001, 9)
	mustMarkExited(t, p, 4001, 7)
	if info := mustPeek(t, p, 4001); info.Code != 7 {
		t.Fatalf("Peek code after repeated marks = %d, want the first code 7", info.Code)
	}
	stats := p.Stats()
	if stats.Slips != 1 || stats.Active != 1 || stats.Exited != 1 || stats.Reaped != 0 {
		t.Fatalf("Stats = %+v, want one active exited slip", stats)
	}
}

func TestExitSequenceFollowsRegistrationOrder(t *testing.T) {
	p := newPeek(t)
	for _, pid := range []int{5201, 5202, 5203} {
		mustOpen(t, p, pid)
	}
	mustMarkExited(t, p, 5203, 30)
	mustMarkExited(t, p, 5201, 10)
	mustMarkExited(t, p, 5202, 20)

	seqs := make(map[int]int, 3)
	for _, pid := range []int{5201, 5202, 5203} {
		info := mustPeek(t, p, pid)
		if info.Seq <= 0 {
			t.Fatalf("Peek(%d) sequence = %d, want a positive sequence", pid, info.Seq)
		}
		seqs[pid] = info.Seq
	}
	if !(seqs[5201] < seqs[5202] && seqs[5202] < seqs[5203]) {
		t.Fatalf("exit sequences = %v, want them strictly increasing with registration order", seqs)
	}
}

func TestPeekReturnsStoredExitInfo(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 4201)
	mustMarkExited(t, p, 4201, 42)

	info, ok, err := p.Peek(4201)
	if err != nil {
		t.Fatalf("Peek failed: %v", err)
	}
	if !ok {
		t.Fatal("Peek reports no exit record after MarkExited")
	}
	if info.Pid != 4201 || info.Code != 42 {
		t.Fatalf("Peek = %+v, want pid 4201 with code 42", info)
	}
	if info.Seq <= 0 {
		t.Fatalf("Peek sequence = %d, want a positive sequence", info.Seq)
	}
	if st, ok := p.Status(4201); !ok || st != impl.Exited {
		t.Fatalf("Status after Peek = %q/%v, want the unchanged %q slip", st, ok, impl.Exited)
	}
	stats := p.Stats()
	if stats.Peeks != 1 || stats.Active != 1 || stats.Reaped != 0 {
		t.Fatalf("Stats after Peek = %+v, want one peek on one active slip", stats)
	}
}

func TestRepeatedPeekIsStable(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 4301)
	mustMarkExited(t, p, 4301, 8)

	first := mustPeek(t, p, 4301)
	for i := 0; i < 2; i++ {
		again := mustPeek(t, p, 4301)
		if again != first {
			t.Fatalf("repeated Peek = %+v, want the unchanged %+v", again, first)
		}
	}
	if st, ok := p.Status(4301); !ok || st != impl.Exited {
		t.Fatalf("Status after repeated peeks = %q/%v, want %q/true", st, ok, impl.Exited)
	}
	if stats := p.Stats(); stats.Peeks != 3 {
		t.Fatalf("Stats.Peeks = %d, want 3", stats.Peeks)
	}
}

func TestPeekLeavesExitRecordForReap(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 4401)
	mustMarkExited(t, p, 4401, 24)

	peeked := mustPeek(t, p, 4401)
	reaped, err := p.Reap(4401)
	if err != nil {
		t.Fatalf("Reap after Peek failed: %v", err)
	}
	if reaped.Pid != 4401 || reaped.Code != 24 || reaped.Seq != peeked.Seq {
		t.Fatalf("Reap after Peek = %+v, want pid 4401, code 24 and sequence %d", reaped, peeked.Seq)
	}
	if st, ok := p.Status(4401); !ok || st != impl.Reaped {
		t.Fatalf("Status after Reap = %q/%v, want %q/true", st, ok, impl.Reaped)
	}
	stats := p.Stats()
	if stats.Reaped != 1 || stats.Active != 0 {
		t.Fatalf("Stats after Reap = %+v, want one reaped slip and no active slip", stats)
	}
}

func TestReapConsumesExitRecordOnlyOnce(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 4501)
	mustMarkExited(t, p, 4501, 9)

	first, err := p.Reap(4501)
	if err != nil {
		t.Fatalf("first Reap failed: %v", err)
	}
	if first.Code != 9 {
		t.Fatalf("first Reap code = %d, want 9", first.Code)
	}
	if _, err := p.Reap(4501); !errors.Is(err, impl.ErrAlreadyReaped) {
		t.Fatalf("second Reap error = %v, want ErrAlreadyReaped", err)
	}
	if st, ok := p.Status(4501); !ok || st != impl.Reaped {
		t.Fatalf("Status after repeated Reap = %q/%v, want %q/true", st, ok, impl.Reaped)
	}
	if stats := p.Stats(); stats.Reaped != 1 || stats.Active != 0 {
		t.Fatalf("Stats after repeated Reap = %+v, want a single reaped slip", stats)
	}
}

func TestDupRegistersCopyNames(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 4101)
	mustMarkExited(t, p, 4101, 21)

	for _, name := range []string{"watcher", "supervisor"} {
		mustDup(t, p, 4101, name)
	}
	if got := p.Copies(4101); got != 2 {
		t.Fatalf("Copies = %d, want 2", got)
	}
	if stats := p.Stats(); stats.Copies != 2 {
		t.Fatalf("Stats.Copies = %d, want 2", stats.Copies)
	}
	if err := p.Dup(4101, ""); !errors.Is(err, impl.ErrCopyUnknown) {
		t.Fatalf("Dup with a blank name error = %v, want ErrCopyUnknown", err)
	}
	if err := p.Dup(4101, "watcher"); !errors.Is(err, impl.ErrCopyUnknown) {
		t.Fatalf("Dup with an existing name error = %v, want ErrCopyUnknown", err)
	}
	if got := p.Copies(4101); got != 2 {
		t.Fatalf("Copies after rejected Dups = %d, want the unchanged 2", got)
	}

	first := mustPeek(t, p, 4101)
	second := mustPeek(t, p, 4101)
	if first != second {
		t.Fatalf("two copies of the slip see %+v and %+v, want one identical record", first, second)
	}
	if first.Code != 21 {
		t.Fatalf("copy view code = %d, want 21", first.Code)
	}
}

func TestCloseCopyKeepsSlipAndRecord(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 4601)
	mustDup(t, p, 4601, "reader")
	mustDup(t, p, 4601, "watcher")
	mustMarkExited(t, p, 4601, 5)

	if err := p.CloseCopy(4601, "reader"); err != nil {
		t.Fatalf("CloseCopy(reader) failed: %v", err)
	}
	if got := p.Copies(4601); got != 1 {
		t.Fatalf("Copies after closing one name = %d, want 1", got)
	}
	if err := p.CloseCopy(4601, "watcher"); err != nil {
		t.Fatalf("CloseCopy(watcher) failed: %v", err)
	}
	if got := p.Copies(4601); got != 0 {
		t.Fatalf("Copies after closing the last name = %d, want 0", got)
	}
	if st, ok := p.Status(4601); !ok || st != impl.Exited {
		t.Fatalf("Status after closing every copy = %q/%v, want %q/true", st, ok, impl.Exited)
	}
	stats := p.Stats()
	if stats.Active != 1 || stats.Copies != 0 {
		t.Fatalf("Stats after closing every copy = %+v, want one active slip with no copy", stats)
	}
	if info := mustPeek(t, p, 4601); info.Code != 5 {
		t.Fatalf("Peek after closing every copy code = %d, want the retained 5", info.Code)
	}
	reaped, err := p.Reap(4601)
	if err != nil {
		t.Fatalf("Reap after closing every copy failed: %v", err)
	}
	if reaped.Code != 5 {
		t.Fatalf("Reap after closing every copy code = %d, want 5", reaped.Code)
	}
}

func TestCloseCopyUnknownName(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 4701)
	if err := p.CloseCopy(4701, "never"); !errors.Is(err, impl.ErrCopyUnknown) {
		t.Fatalf("CloseCopy of an unregistered name error = %v, want ErrCopyUnknown", err)
	}
	if err := p.CloseCopy(4799, "never"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("CloseCopy on an unknown pid error = %v, want ErrSlipNotFound", err)
	}

	mustDup(t, p, 4701, "only")
	if err := p.CloseCopy(4701, "only"); err != nil {
		t.Fatalf("CloseCopy(only) failed: %v", err)
	}
	_ = p.CloseCopy(4701, "only")
	if got := p.Copies(4701); got != 0 {
		t.Fatalf("Copies after a repeated close = %d, want 0", got)
	}
	if st, ok := p.Status(4701); !ok || st != impl.Waiting {
		t.Fatalf("Status after closing copies = %q/%v, want the unchanged %q slip", st, ok, impl.Waiting)
	}
	if stats := p.Stats(); stats.Active != 1 || stats.Copies != 0 {
		t.Fatalf("Stats after closing copies = %+v, want one active slip with no copy", stats)
	}
}

func TestSnapshotRestoreKeepsPeeksAndCopies(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 5101)
	mustOpen(t, p, 5102)
	mustMarkExited(t, p, 5101, 13)
	mustDup(t, p, 5101, "reader")
	mustDup(t, p, 5101, "watcher")

	first := mustPeek(t, p, 5101)
	second := mustPeek(t, p, 5101)
	if first != second {
		t.Fatalf("peeks before Snapshot differ: %+v and %+v", first, second)
	}

	snap, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Slips) != 2 {
		t.Fatalf("Snapshot holds %d slips, want 2", len(snap.Slips))
	}

	restored := newPeek(t)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if st, ok := restored.Status(5101); !ok || st != impl.Exited {
		t.Fatalf("restored Status(5101) = %q/%v, want %q/true", st, ok, impl.Exited)
	}
	if st, ok := restored.Status(5102); !ok || st != impl.Waiting {
		t.Fatalf("restored Status(5102) = %q/%v, want %q/true", st, ok, impl.Waiting)
	}
	if got := restored.Copies(5101); got != 2 {
		t.Fatalf("restored Copies = %d, want 2", got)
	}
	if info := mustPeek(t, restored, 5101); info != first {
		t.Fatalf("restored Peek = %+v, want the saved %+v", info, first)
	}
	if stats := restored.Stats(); stats.Peeks != 3 {
		t.Fatalf("restored Stats.Peeks = %d, want 2 saved peeks plus 1 new", stats.Peeks)
	}

	if err := restored.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if stats := restored.Stats(); stats.Peeks != 2 {
		t.Fatalf("Stats.Peeks after a repeated Restore = %d, want the saved 2", stats.Peeks)
	}
	if stats := restored.Stats(); stats.Slips != 2 || stats.Active != 2 || stats.Reaped != 0 {
		t.Fatalf("restored Stats = %+v, want two active slips", stats)
	}

	mustOpen(t, restored, 5103)
	mustMarkExited(t, restored, 5103, 1)
	if info := mustPeek(t, restored, 5103); info.Seq <= first.Seq {
		t.Fatalf("exit sequence after Restore = %d, want it above the saved %d", info.Seq, first.Seq)
	}
	if reaped, err := restored.Reap(5101); err != nil || reaped.Code != 13 {
		t.Fatalf("Reap of a restored slip = %+v/%v, want code 13", reaped, err)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 6101)
	mustMarkExited(t, p, 6101, 5)
	snap, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	badCopy := snap
	badCopy.CopyTable = map[int][]string{9999: {"ghost"}}
	if err := p.Restore(badCopy); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a copy for an unknown slip error = %v, want ErrInvalidSnapshot", err)
	}
	if st, ok := p.Status(6101); !ok || st != impl.Exited {
		t.Fatalf("Status after a rejected Restore = %q/%v, want the untouched %q slip", st, ok, impl.Exited)
	}
	if _, ok := p.Status(9999); ok {
		t.Fatal("a rejected Restore registered the unknown slip")
	}

	badSlip := snap
	badSlip.Slips = append([]impl.SlipRecord{}, snap.Slips...)
	badSlip.Slips = append(badSlip.Slips, impl.SlipRecord{Status: impl.Waiting})
	if err := p.Restore(badSlip); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a slip without pid error = %v, want ErrInvalidSnapshot", err)
	}
	if stats := p.Stats(); stats.Slips != 1 {
		t.Fatalf("Stats after the second rejected Restore = %+v, want the untouched single slip", stats)
	}
}

func TestConcurrentPeekAndReapAreAtomic(t *testing.T) {
	p := newPeek(t)
	mustOpen(t, p, 7331)
	mustMarkExited(t, p, 7331, 77)

	const workers = 12
	var wg sync.WaitGroup
	start := make(chan struct{})
	views := make(chan impl.ExitInfo, workers)
	failures := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			info, ok, err := p.Peek(7331)
			if err != nil {
				failures <- err
				return
			}
			if !ok {
				failures <- errors.New("Peek reports no exit record")
				return
			}
			views <- info
		}()
	}
	close(start)
	wg.Wait()
	close(views)
	close(failures)

	for err := range failures {
		t.Fatalf("concurrent Peek failed: %v", err)
	}
	seen := 0
	var want impl.ExitInfo
	for info := range views {
		if seen == 0 {
			want = info
		} else if info != want {
			t.Fatalf("concurrent Peek saw %+v after %+v, want one identical view", info, want)
		}
		seen++
	}
	if seen != workers {
		t.Fatalf("observed %d concurrent views, want %d", seen, workers)
	}
	if stats := p.Stats(); stats.Peeks != workers {
		t.Fatalf("Stats.Peeks = %d, want %d", stats.Peeks, workers)
	}

	var reapers sync.WaitGroup
	startReap := make(chan struct{})
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		reapers.Add(1)
		go func() {
			defer reapers.Done()
			<-startReap
			_, err := p.Reap(7331)
			results <- err
		}()
	}
	close(startReap)
	reapers.Wait()
	close(results)

	consumed, refused := 0, 0
	for err := range results {
		switch {
		case err == nil:
			consumed++
		case errors.Is(err, impl.ErrAlreadyReaped):
			refused++
		default:
			t.Fatalf("concurrent Reap returned an unexpected error: %v", err)
		}
	}
	if consumed != 1 || refused != workers-1 {
		t.Fatalf("concurrent Reap = %d consumed and %d refused, want 1 and %d", consumed, refused, workers-1)
	}
	stats := p.Stats()
	if stats.Reaped != 1 || stats.Active != 0 {
		t.Fatalf("Stats after concurrent Reap = %+v, want one reaped slip", stats)
	}
}
