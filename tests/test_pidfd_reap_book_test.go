package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-11"
)

func newBook(t *testing.T) *impl.PidfdReapBook {
	t.Helper()
	b := impl.NewPidfdReapBook()
	if b == nil {
		t.Fatal("NewPidfdReapBook returned nil")
	}
	return b
}

func openGroup(t *testing.T, b *impl.PidfdReapBook, pid, tgid int) {
	t.Helper()
	if err := b.Open(pid, tgid); err != nil {
		t.Fatalf("Open(%d, %d) failed: %v", pid, tgid, err)
	}
}

func wantThreadSet(t *testing.T, got []int, want ...int) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("Threads = %v, want the set %v", got, want)
	}
	seen := make(map[int]bool, len(got))
	for _, tid := range got {
		seen[tid] = true
	}
	for _, tid := range want {
		if !seen[tid] {
			t.Fatalf("Threads = %v, missing thread %d", got, tid)
		}
	}
}

func TestInvalidPidRejectedEverywhere(t *testing.T) {
	b := newBook(t)

	if err := b.Open(0, 0); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("Open(0, 0) error = %v, want ErrInvalidPid", err)
	}
	if err := b.Open(-4, 9); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("Open(-4, 9) error = %v, want ErrInvalidPid", err)
	}
	if err := b.ExitThread(0, 3, 1); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("ExitThread(0, 3, 1) error = %v, want ErrInvalidPid", err)
	}
	if err := b.ExitLeader(-2, 1); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("ExitLeader(-2, 1) error = %v, want ErrInvalidPid", err)
	}
	if _, err := b.Reap(0); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("Reap(0) error = %v, want ErrInvalidPid", err)
	}
	if _, err := b.ReapAs(-7, "reaper-a"); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("ReapAs(-7) error = %v, want ErrInvalidPid", err)
	}
	if err := b.AllowReaper(0, "reaper-a"); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("AllowReaper(0) error = %v, want ErrInvalidPid", err)
	}
	if _, _, err := b.Peek(-9); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("Peek(-9) error = %v, want ErrInvalidPid", err)
	}
	if _, ok := b.Status(0); ok {
		t.Fatal("Status(0) reports a registered slip")
	}
	if threads := b.Threads(-1); len(threads) != 0 {
		t.Fatalf("Threads(-1) = %v, want no threads", threads)
	}
	if copies := b.Copies(0); copies != 0 {
		t.Fatalf("Copies(0) = %d, want 0", copies)
	}
}

func TestUnregisteredSlipReportsNotFound(t *testing.T) {
	b := newBook(t)

	if err := b.ExitThread(55, 56, 1); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("ExitThread on an unknown slip error = %v, want ErrSlipNotFound", err)
	}
	if err := b.ExitLeader(55, 1); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("ExitLeader on an unknown slip error = %v, want ErrSlipNotFound", err)
	}
	if _, err := b.Reap(55); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Reap on an unknown slip error = %v, want ErrSlipNotFound", err)
	}
	if _, err := b.ReapAs(55, "reaper-a"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("ReapAs on an unknown slip error = %v, want ErrSlipNotFound", err)
	}
	if err := b.AllowReaper(55, "reaper-a"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("AllowReaper on an unknown slip error = %v, want ErrSlipNotFound", err)
	}
	if _, ok, err := b.Peek(55); !errors.Is(err, impl.ErrSlipNotFound) || ok {
		t.Fatalf("Peek on an unknown slip = %v/%v, want ErrSlipNotFound and no info", ok, err)
	}
	if _, ok := b.Status(55); ok {
		t.Fatal("Status on an unknown slip reports a registered slip")
	}
	if threads := b.Threads(55); len(threads) != 0 {
		t.Fatalf("Threads on an unknown slip = %v, want no threads", threads)
	}
	if stats := b.Stats(); stats.Groups != 0 {
		t.Fatalf("Stats after unknown slip lookups = %+v, want no groups", stats)
	}
}

func TestOpenRegistersLeaderAndRejectsReopen(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 100, 100)

	threads := b.Threads(100)
	wantThreadSet(t, threads, 100)
	if status, ok := b.Status(100); !ok || status != impl.SlipPending {
		t.Fatalf("Status after Open = %q/%v, want %q/true", status, ok, impl.SlipPending)
	}

	if err := b.Open(100, 100); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("repeated Open of the leader error = %v, want ErrInvalidPid", err)
	}
	wantThreadSet(t, b.Threads(100), 100)

	openGroup(t, b, 101, 100)
	wantThreadSet(t, b.Threads(100), 100, 101)
	if err := b.Open(101, 100); !errors.Is(err, impl.ErrInvalidPid) {
		t.Fatalf("repeated Open of a joined thread error = %v, want ErrInvalidPid", err)
	}
	wantThreadSet(t, b.Threads(100), 100, 101)

	if status, ok := b.Status(100); !ok || status != impl.SlipPending {
		t.Fatalf("Status after joining a thread = %q/%v, want %q/true", status, ok, impl.SlipPending)
	}
	stats := b.Stats()
	if stats.Groups != 1 || stats.Threads != 2 || stats.Pending != 1 {
		t.Fatalf("Stats = %+v, want one pending group holding two threads", stats)
	}
}

func TestExitThreadRejectsUnknownThread(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 300, 300)
	openGroup(t, b, 301, 300)

	if err := b.ExitThread(300, 999, 4); !errors.Is(err, impl.ErrThreadUnknown) {
		t.Fatalf("ExitThread for an unregistered thread error = %v, want ErrThreadUnknown", err)
	}
	wantThreadSet(t, b.Threads(300), 300, 301)

	stats := b.Stats()
	if stats.ExitedThreads != 0 || stats.Pending != 1 {
		t.Fatalf("Stats after a rejected thread exit = %+v, want no counted exit", stats)
	}
}

func TestExitThreadLeavesSlipPending(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 100, 100)
	openGroup(t, b, 101, 100)
	openGroup(t, b, 102, 100)

	if err := b.ExitThread(100, 101, 3); err != nil {
		t.Fatalf("ExitThread(100, 101, 3) failed: %v", err)
	}
	wantThreadSet(t, b.Threads(100), 100, 102)

	if status, ok := b.Status(100); !ok || status != impl.SlipPending {
		t.Fatalf("Status after a non-leader exit = %q/%v, want %q/true", status, ok, impl.SlipPending)
	}
	if _, ok, err := b.Peek(100); err != nil || ok {
		t.Fatalf("Peek while the leader is running = %v/%v, want no exit info", ok, err)
	}
	if copies := b.Copies(100); copies != 0 {
		t.Fatalf("Copies after a non-leader exit = %d, want 0", copies)
	}
	if stats := b.Stats(); stats.ExitedThreads != 1 {
		t.Fatalf("Stats.ExitedThreads = %d, want 1", stats.ExitedThreads)
	}
}

func TestReapRefusedWhileThreadsRun(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 200, 200)
	openGroup(t, b, 201, 200)

	if _, err := b.Reap(200); !errors.Is(err, impl.ErrGroupAlive) {
		t.Fatalf("Reap with the leader running error = %v, want ErrGroupAlive", err)
	}
	if err := b.ExitThread(200, 201, 5); err != nil {
		t.Fatalf("ExitThread(200, 201, 5) failed: %v", err)
	}
	if _, err := b.Reap(200); !errors.Is(err, impl.ErrGroupAlive) {
		t.Fatalf("Reap after one thread left the running leader error = %v, want ErrGroupAlive", err)
	}
	if status, ok := b.Status(200); !ok || status != impl.SlipPending {
		t.Fatalf("Status after refused reaps = %q/%v, want %q/true", status, ok, impl.SlipPending)
	}
	if copies := b.Copies(200); copies != 0 {
		t.Fatalf("Copies after refused reaps = %d, want 0", copies)
	}
}

func TestReapAfterWholeGroupExits(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 400, 400)
	openGroup(t, b, 401, 400)

	if err := b.ExitThread(400, 401, 2); err != nil {
		t.Fatalf("ExitThread(400, 401, 2) failed: %v", err)
	}
	if err := b.ExitLeader(400, 7); err != nil {
		t.Fatalf("ExitLeader(400, 7) failed: %v", err)
	}
	if status, ok := b.Status(400); !ok || status != impl.SlipReady {
		t.Fatalf("Status after the whole group exited = %q/%v, want %q/true", status, ok, impl.SlipReady)
	}

	info, err := b.Reap(400)
	if err != nil {
		t.Fatalf("Reap after the whole group exited failed: %v", err)
	}
	if info.Pid != 400 || info.Tgid != 400 {
		t.Fatalf("Reap info identity = %+v, want pid and tgid 400", info)
	}
	if info.Code != 7 {
		t.Fatalf("Reap info code = %d, want 7", info.Code)
	}
	if info.ExitedThreads != 1 {
		t.Fatalf("Reap info exited threads = %d, want 1", info.ExitedThreads)
	}
	if !info.Reaped {
		t.Fatal("Reap info does not report the exit status as consumed")
	}
	if copies := b.Copies(400); copies != 1 {
		t.Fatalf("Copies after Reap = %d, want 1", copies)
	}
	if status, ok := b.Status(400); !ok || status != impl.SlipReaped {
		t.Fatalf("Status after Reap = %q/%v, want %q/true", status, ok, impl.SlipReaped)
	}
	stats := b.Stats()
	if stats.Reaped != 1 || stats.Copies != 1 || stats.ExitedThreads != 1 {
		t.Fatalf("Stats after Reap = %+v, want one reaped slip", stats)
	}
}

func TestZeroExitCodeStillReapable(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 500, 500)

	if err := b.ExitLeader(500, 0); err != nil {
		t.Fatalf("ExitLeader(500, 0) failed: %v", err)
	}
	if status, ok := b.Status(500); !ok || status != impl.SlipReady {
		t.Fatalf("Status after a zero exit code = %q/%v, want %q/true", status, ok, impl.SlipReady)
	}
	info, err := b.Reap(500)
	if err != nil {
		t.Fatalf("Reap of a zero exit code failed: %v", err)
	}
	if info.Code != 0 || !info.Reaped {
		t.Fatalf("Reap info = %+v, want a consumed zero exit code", info)
	}
}

func TestPeekReportsLeaderExitCode(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 600, 600)
	openGroup(t, b, 601, 600)

	if _, ok, err := b.Peek(600); err != nil || ok {
		t.Fatalf("Peek before the leader exited = %v/%v, want no exit info", ok, err)
	}
	if err := b.ExitThread(600, 601, 9); err != nil {
		t.Fatalf("ExitThread(600, 601, 9) failed: %v", err)
	}
	if _, ok, err := b.Peek(600); err != nil || ok {
		t.Fatalf("Peek after only a non-leader exited = %v/%v, want no exit info", ok, err)
	}

	if err := b.ExitLeader(600, 12); err != nil {
		t.Fatalf("ExitLeader(600, 12) failed: %v", err)
	}
	info, ok, err := b.Peek(600)
	if err != nil {
		t.Fatalf("Peek after the leader exited failed: %v", err)
	}
	if !ok {
		t.Fatal("Peek after the leader exited reports no exit info")
	}
	if info.Code != 12 {
		t.Fatalf("Peek code = %d, want 12", info.Code)
	}
	if info.Reaped {
		t.Fatal("Peek before Reap reports the exit status as consumed")
	}
	if status, ok := b.Status(600); !ok || status != impl.SlipReady {
		t.Fatalf("Status after Peek = %q/%v, want %q/true", status, ok, impl.SlipReady)
	}
}

func TestNonLeaderExitsCountSeparately(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 700, 700)
	openGroup(t, b, 701, 700)
	openGroup(t, b, 702, 700)
	openGroup(t, b, 703, 700)

	for _, tid := range []int{701, 702, 703} {
		if err := b.ExitThread(700, tid, tid-700); err != nil {
			t.Fatalf("ExitThread(700, %d) failed: %v", tid, err)
		}
	}
	wantThreadSet(t, b.Threads(700), 700)
	if status, ok := b.Status(700); !ok || status != impl.SlipPending {
		t.Fatalf("Status after three thread exits = %q/%v, want %q/true", status, ok, impl.SlipPending)
	}
	if stats := b.Stats(); stats.ExitedThreads != 3 {
		t.Fatalf("Stats.ExitedThreads = %d, want 3", stats.ExitedThreads)
	}

	if err := b.ExitLeader(700, 42); err != nil {
		t.Fatalf("ExitLeader(700, 42) failed: %v", err)
	}
	info, err := b.Reap(700)
	if err != nil {
		t.Fatalf("Reap failed: %v", err)
	}
	if info.Code != 42 {
		t.Fatalf("Reap code = %d, want the leader exit code 42", info.Code)
	}
	if info.ExitedThreads != 3 {
		t.Fatalf("Reap exited threads = %d, want 3", info.ExitedThreads)
	}
	if stats := b.Stats(); stats.ExitedThreads != 3 || stats.Reaped != 1 {
		t.Fatalf("Stats after Reap = %+v, want three thread exits and one reaped slip", stats)
	}
}

func TestCopiesCountsOnlyConsumedSlips(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 800, 800)
	openGroup(t, b, 801, 801)

	if err := b.ExitLeader(800, 5); err != nil {
		t.Fatalf("ExitLeader(800, 5) failed: %v", err)
	}
	if _, err := b.Reap(800); err != nil {
		t.Fatalf("Reap(800) failed: %v", err)
	}
	if copies := b.Copies(800); copies != 1 {
		t.Fatalf("Copies(800) = %d, want 1", copies)
	}
	if copies := b.Copies(801); copies != 0 {
		t.Fatalf("Copies(801) = %d, want 0", copies)
	}
	if copies := b.Copies(999); copies != 0 {
		t.Fatalf("Copies on an unknown slip = %d, want 0", copies)
	}
	if status, ok := b.Status(800); !ok || status != impl.SlipReaped {
		t.Fatalf("Status(800) = %q/%v, want %q/true", status, ok, impl.SlipReaped)
	}
	if status, ok := b.Status(801); !ok || status != impl.SlipPending {
		t.Fatalf("Status(801) = %q/%v, want %q/true", status, ok, impl.SlipPending)
	}
	if stats := b.Stats(); stats.Copies != 1 || stats.Reaped != 1 || stats.Pending != 1 {
		t.Fatalf("Stats = %+v, want one reaped and one pending slip", stats)
	}
}

func TestConcurrentReapConsumesOnce(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 900, 900)
	if err := b.ExitLeader(900, 6); err != nil {
		t.Fatalf("ExitLeader(900, 6) failed: %v", err)
	}

	const workers = 8
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := b.Reap(900); err != nil {
				results <- err
				return
			}
			results <- nil
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	consumed := 0
	for err := range results {
		if err == nil {
			consumed++
		}
	}
	if consumed != 1 {
		t.Fatalf("concurrent Reap consumed the exit status %d times, want exactly 1", consumed)
	}
	if copies := b.Copies(900); copies != 1 {
		t.Fatalf("Copies after concurrent Reap = %d, want 1", copies)
	}
	if status, ok := b.Status(900); !ok || status != impl.SlipReaped {
		t.Fatalf("Status after concurrent Reap = %q/%v, want %q/true", status, ok, impl.SlipReaped)
	}
}

func TestReapAsChecksReaperRegistration(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 1000, 1000)
	if err := b.ExitLeader(1000, 8); err != nil {
		t.Fatalf("ExitLeader(1000, 8) failed: %v", err)
	}

	if _, err := b.ReapAs(1000, "reaper-mallory"); !errors.Is(err, impl.ErrReaperDenied) {
		t.Fatalf("ReapAs by an unregistered reaper error = %v, want ErrReaperDenied", err)
	}
	if status, ok := b.Status(1000); !ok || status != impl.SlipReady {
		t.Fatalf("Status after a denied reap = %q/%v, want %q/true", status, ok, impl.SlipReady)
	}
	if copies := b.Copies(1000); copies != 0 {
		t.Fatalf("Copies after a denied reap = %d, want 0", copies)
	}
	if stats := b.Stats(); stats.Denied != 1 {
		t.Fatalf("Stats.Denied = %d, want 1", stats.Denied)
	}

	if err := b.AllowReaper(1000, "reaper-dave"); err != nil {
		t.Fatalf("AllowReaper(reaper-dave) failed: %v", err)
	}
	if err := b.AllowReaper(1000, "reaper-dave"); err != nil {
		t.Fatalf("repeated AllowReaper(reaper-dave) failed: %v", err)
	}
	if stats := b.Stats(); stats.Reapers != 1 {
		t.Fatalf("Stats.Reapers = %d, want 1 registration", stats.Reapers)
	}
	if status, ok := b.Status(1000); !ok || status != impl.SlipReady {
		t.Fatalf("Status after AllowReaper = %q/%v, want the slip to stay %q", status, ok, impl.SlipReady)
	}

	info, err := b.ReapAs(1000, "reaper-dave")
	if err != nil {
		t.Fatalf("ReapAs by a registered reaper failed: %v", err)
	}
	if info.Code != 8 || !info.Reaped {
		t.Fatalf("ReapAs info = %+v, want the consumed exit code 8", info)
	}
	if copies := b.Copies(1000); copies != 1 {
		t.Fatalf("Copies after ReapAs = %d, want 1", copies)
	}
}

func TestSnapshotRestoreKeepsActiveThreads(t *testing.T) {
	src := newBook(t)
	openGroup(t, src, 1100, 1100)
	openGroup(t, src, 1101, 1100)
	openGroup(t, src, 1102, 1100)

	snap, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Groups) != 1 {
		t.Fatalf("Snapshot holds %d groups, want 1", len(snap.Groups))
	}

	dst := newBook(t)
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	wantThreadSet(t, dst.Threads(1100), 1100, 1101, 1102)
	if status, ok := dst.Status(1100); !ok || status != impl.SlipPending {
		t.Fatalf("restored Status = %q/%v, want %q/true", status, ok, impl.SlipPending)
	}
	if stats := dst.Stats(); stats.Groups != 1 || stats.Threads != 3 || stats.Pending != 1 {
		t.Fatalf("restored Stats = %+v, want one pending group with three threads", stats)
	}

	if err := dst.ExitThread(1100, 1101, 1); err != nil {
		t.Fatalf("ExitThread on the restored book failed: %v", err)
	}
	wantThreadSet(t, dst.Threads(1100), 1100, 1102)
	if err := dst.ExitThread(1100, 1102, 1); err != nil {
		t.Fatalf("ExitThread on the restored book failed: %v", err)
	}
	if err := dst.ExitLeader(1100, 3); err != nil {
		t.Fatalf("ExitLeader on the restored book failed: %v", err)
	}
	info, err := dst.Reap(1100)
	if err != nil {
		t.Fatalf("Reap on the restored book failed: %v", err)
	}
	if info.Code != 3 || !info.Reaped {
		t.Fatalf("restored Reap info = %+v, want the consumed exit code 3", info)
	}
}

func TestRestoreRejectsThreadStatusMismatch(t *testing.T) {
	b := newBook(t)
	openGroup(t, b, 1200, 1200)

	readyWithLeader := impl.Snapshot{Groups: []impl.GroupSnapshot{{
		Pid:          1300,
		Tgid:         1300,
		Threads:      []int{1300, 1301},
		LeaderExited: true,
		Code:         4,
		Status:       impl.SlipReady,
		Copies:       0,
	}}}
	if err := b.Restore(readyWithLeader); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a ready slip with the leader still listed error = %v, want ErrInvalidSnapshot", err)
	}

	pendingWithoutLeader := impl.Snapshot{Groups: []impl.GroupSnapshot{{
		Pid:          1500,
		Tgid:         1500,
		Threads:      []int{1501},
		LeaderExited: false,
		Code:         0,
		Status:       impl.SlipPending,
		Copies:       0,
	}}}
	if err := b.Restore(pendingWithoutLeader); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a pending slip without its running leader error = %v, want ErrInvalidSnapshot", err)
	}

	wantThreadSet(t, b.Threads(1200), 1200)
	if status, ok := b.Status(1200); !ok || status != impl.SlipPending {
		t.Fatalf("Status after rejected restores = %q/%v, want the untouched %q", status, ok, impl.SlipPending)
	}
	if _, ok := b.Status(1300); ok {
		t.Fatal("a rejected snapshot created the group 1300")
	}
	if stats := b.Stats(); stats.Groups != 1 {
		t.Fatalf("Stats after rejected restores = %+v, want the original single group", stats)
	}
}
