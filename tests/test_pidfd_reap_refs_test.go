package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-14"
)

func newRefs(t *testing.T) *impl.PidfdReapRefs {
	t.Helper()
	r := impl.NewPidfdReapRefs()
	if r == nil {
		t.Fatal("NewPidfdReapRefs returned nil")
	}
	return r
}

func mustOpen(t *testing.T, r *impl.PidfdReapRefs, pid int, owner string) {
	t.Helper()
	if err := r.Open(pid, owner); err != nil {
		t.Fatalf("Open(%d, %q) failed: %v", pid, owner, err)
	}
}

func mustDup(t *testing.T, r *impl.PidfdReapRefs, pid int, owner string) {
	t.Helper()
	if err := r.Dup(pid, owner); err != nil {
		t.Fatalf("Dup(%d, %q) failed: %v", pid, owner, err)
	}
}

func mustMarkExit(t *testing.T, r *impl.PidfdReapRefs, pid, code int) {
	t.Helper()
	if err := r.MarkExit(pid, code); err != nil {
		t.Fatalf("MarkExit(%d, %d) failed: %v", pid, code, err)
	}
}

func wantRefs(t *testing.T, r *impl.PidfdReapRefs, pid, want int) {
	t.Helper()
	if got := r.Refs(pid); got != want {
		t.Fatalf("Refs(%d) = %d, want %d", pid, got, want)
	}
}

func wantCopies(t *testing.T, r *impl.PidfdReapRefs, pid int, want ...string) {
	t.Helper()
	got := append([]string(nil), r.Copies(pid)...)
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("Copies(%d) = %v, want %v", pid, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Copies(%d) = %v, want %v", pid, got, want)
		}
	}
}

func TestUnknownSlipOperationsReportNotFound(t *testing.T) {
	r := newRefs(t)
	if _, err := r.Reap(9101, "supervisor"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Reap of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if _, _, err := r.Peek(9101, "supervisor"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Peek of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if err := r.Close(9101, "supervisor"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Close of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if err := r.Dup(9101, "watcher"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Dup of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if err := r.Transfer(9101, "supervisor", "watcher"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Transfer of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	if err := r.MarkExit(9101, 3); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("MarkExit of an unknown pid error = %v, want ErrSlipNotFound", err)
	}
	wantRefs(t, r, 9101, 0)
	wantCopies(t, r, 9101)
	if stats := r.Stats(); stats != (impl.ReapStats{}) {
		t.Fatalf("Stats after unknown-pid operations = %+v, want the zero value", stats)
	}
}

func TestOpenCreatesFirstReference(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4201, "supervisor")
	wantRefs(t, r, 4201, 1)
	wantCopies(t, r, 4201, "supervisor")
	stats := r.Stats()
	if stats.Slips != 1 || stats.Open != 1 || stats.Refs != 1 || stats.Exited != 0 || stats.Reaped != 0 {
		t.Fatalf("Stats after Open = %+v, want one open slip with one reference", stats)
	}
}

func TestReopenExistingSlipIsRejected(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4202, "supervisor")
	if err := r.Open(4202, "other"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("repeated Open error = %v, want ErrSlipNotFound", err)
	}
	wantRefs(t, r, 4202, 1)
	wantCopies(t, r, 4202, "supervisor")
	if stats := r.Stats(); stats.Slips != 1 || stats.Refs != 1 {
		t.Fatalf("Stats after rejected reopen = %+v, want the untouched single reference", stats)
	}
}

func TestDupRejectsHolderWithCopy(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4203, "supervisor")
	if err := r.Dup(4203, "supervisor"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("Dup for an existing copy holder error = %v, want ErrOwnerMismatch", err)
	}
	wantRefs(t, r, 4203, 1)
	wantCopies(t, r, 4203, "supervisor")
}

func TestDupAddsIndependentCopy(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4204, "supervisor")
	mustDup(t, r, 4204, "watcher")
	wantRefs(t, r, 4204, 2)
	wantCopies(t, r, 4204, "supervisor", "watcher")

	mustMarkExit(t, r, 4204, 9)
	if err := r.Close(4204, "watcher"); err != nil {
		t.Fatalf("Close(watcher) failed: %v", err)
	}
	wantRefs(t, r, 4204, 1)
	wantCopies(t, r, 4204, "supervisor")
	info, ok, err := r.Peek(4204, "supervisor")
	if err != nil || !ok {
		t.Fatalf("Peek(supervisor) after the sibling copy closed = %+v/%v/%v, want a readable record", info, ok, err)
	}
	if info.Code != 9 {
		t.Fatalf("Peek(supervisor) code = %d, want 9", info.Code)
	}

	if err := r.Close(4204, "supervisor"); err != nil {
		t.Fatalf("Close(supervisor) failed: %v", err)
	}
	wantRefs(t, r, 4204, 0)
	if _, _, err := r.Peek(4204, "supervisor"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Peek after the last copy closed error = %v, want ErrSlipNotFound", err)
	}
}

func TestCloseRejectsHolderWithoutCopy(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4205, "supervisor")
	mustDup(t, r, 4205, "watcher")
	if err := r.Close(4205, "intruder"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("Close by a name without a copy error = %v, want ErrOwnerMismatch", err)
	}
	wantRefs(t, r, 4205, 2)
	wantCopies(t, r, 4205, "supervisor", "watcher")

	mustMarkExit(t, r, 4205, 12)
	if info, ok, err := r.Peek(4205, "supervisor"); err != nil || !ok || info.Code != 12 {
		t.Fatalf("Peek(supervisor) after a rejected close = %+v/%v/%v, want code 12", info, ok, err)
	}
}

func TestTransferKeepsRefsAndMovesReapRight(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4206, "supervisor")
	mustDup(t, r, 4206, "watcher")
	mustMarkExit(t, r, 4206, 11)

	if err := r.Transfer(4206, "supervisor", "watcher"); err != nil {
		t.Fatalf("Transfer failed: %v", err)
	}
	wantRefs(t, r, 4206, 2)
	wantCopies(t, r, 4206, "supervisor", "watcher")

	if info, ok, err := r.Peek(4206, "supervisor"); err != nil || !ok || info.Code != 11 {
		t.Fatalf("Peek(supervisor) after Transfer = %+v/%v/%v, want the retained record", info, ok, err)
	}
	if _, err := r.Reap(4206, "supervisor"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("Reap by the former owner error = %v, want ErrOwnerMismatch", err)
	}
	info, err := r.Reap(4206, "watcher")
	if err != nil {
		t.Fatalf("Reap by the new owner failed: %v", err)
	}
	if info.Pid != 4206 || info.Code != 11 {
		t.Fatalf("Reap by the new owner = %+v, want pid 4206 code 11", info)
	}
	if stats := r.Stats(); stats.Denied != 1 || stats.Reaps != 1 {
		t.Fatalf("Stats after Transfer and two reaps = %+v, want one denial and one reap", stats)
	}
}

func TestPeekRequiresActiveCopy(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4207, "supervisor")
	mustMarkExit(t, r, 4207, 5)

	if _, _, err := r.Peek(4207, "stranger"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("Peek by a name without a copy error = %v, want ErrOwnerMismatch", err)
	}
	mustDup(t, r, 4207, "watcher")
	if _, ok, err := r.Peek(4207, "watcher"); err != nil || !ok {
		t.Fatalf("Peek(watcher) with a live copy = %v/%v, want a readable record", ok, err)
	}
	if err := r.Close(4207, "watcher"); err != nil {
		t.Fatalf("Close(watcher) failed: %v", err)
	}
	if _, _, err := r.Peek(4207, "watcher"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("Peek by a closed copy holder error = %v, want ErrOwnerMismatch", err)
	}
	if info, ok, err := r.Peek(4207, "supervisor"); err != nil || !ok || info.Code != 5 {
		t.Fatalf("Peek(supervisor) after the sibling closed = %+v/%v/%v, want code 5", info, ok, err)
	}
}

func TestLastCloseReleasesNotification(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4208, "supervisor")
	mustDup(t, r, 4208, "watcher")
	mustMarkExit(t, r, 4208, 7)

	if err := r.Close(4208, "supervisor"); err != nil {
		t.Fatalf("Close(supervisor) failed: %v", err)
	}
	wantRefs(t, r, 4208, 1)
	if info, ok, err := r.Peek(4208, "watcher"); err != nil || !ok || info.Code != 7 {
		t.Fatalf("Peek(watcher) while one copy remains = %+v/%v/%v, want code 7", info, ok, err)
	}

	if err := r.Close(4208, "watcher"); err != nil {
		t.Fatalf("Close(watcher) failed: %v", err)
	}
	wantRefs(t, r, 4208, 0)
	if _, _, err := r.Peek(4208, "watcher"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Peek after the last close error = %v, want ErrSlipNotFound", err)
	}
	if _, err := r.Reap(4208, "watcher"); !errors.Is(err, impl.ErrSlipNotFound) {
		t.Fatalf("Reap after the last close error = %v, want ErrSlipNotFound", err)
	}
	if stats := r.Stats(); stats != (impl.ReapStats{}) {
		t.Fatalf("Stats after the last close = %+v, want the zero value", stats)
	}
}

func TestReapBeforeExitKeepsState(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4209, "supervisor")
	if _, err := r.Reap(4209, "supervisor"); !errors.Is(err, impl.ErrNotExited) {
		t.Fatalf("Reap before the process exits error = %v, want ErrNotExited", err)
	}
	wantRefs(t, r, 4209, 1)
	if stats := r.Stats(); stats.Open != 1 || stats.Exited != 0 || stats.Reaped != 0 || stats.Reaps != 0 {
		t.Fatalf("Stats after an early Reap = %+v, want the slip still open", stats)
	}
	if info, ok, err := r.Peek(4209, "supervisor"); err != nil || ok {
		t.Fatalf("Peek before the process exits = %+v/%v/%v, want no record and no error", info, ok, err)
	}

	mustMarkExit(t, r, 4209, 21)
	info, err := r.Reap(4209, "supervisor")
	if err != nil {
		t.Fatalf("Reap after the process exited failed: %v", err)
	}
	if info.Code != 21 {
		t.Fatalf("Reap code = %d, want 21", info.Code)
	}
}

func TestExitRecordIsConsumedOnce(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4210, "supervisor")
	mustDup(t, r, 4210, "watcher")
	mustMarkExit(t, r, 4210, 31)

	first, err := r.Reap(4210, "supervisor")
	if err != nil {
		t.Fatalf("first Reap failed: %v", err)
	}
	if first.Code != 31 || first.Seq == 0 {
		t.Fatalf("first Reap = %+v, want code 31 and a non-zero exit sequence", first)
	}
	if _, err := r.Reap(4210, "supervisor"); !errors.Is(err, impl.ErrAlreadyReaped) {
		t.Fatalf("second Reap error = %v, want ErrAlreadyReaped", err)
	}
	info, ok, err := r.Peek(4210, "watcher")
	if err != nil || !ok {
		t.Fatalf("Peek after Reap = %+v/%v/%v, want the retained record", info, ok, err)
	}
	if info.Code != 31 || info.Seq != first.Seq {
		t.Fatalf("Peek after Reap = %+v, want the same record %+v", info, first)
	}
	wantRefs(t, r, 4210, 2)
	if stats := r.Stats(); stats.Reaped != 1 || stats.Reaps != 1 || stats.Exited != 0 {
		t.Fatalf("Stats after Reap = %+v, want one reaped slip", stats)
	}
}

func TestDeniedReapWritesAuditEvent(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4211, "supervisor")
	mustDup(t, r, 4211, "watcher")
	mustMarkExit(t, r, 4211, 33)

	if _, err := r.Reap(4211, "watcher"); !errors.Is(err, impl.ErrOwnerMismatch) {
		t.Fatalf("Reap by a non-owner copy holder error = %v, want ErrOwnerMismatch", err)
	}
	wantRefs(t, r, 4211, 2)
	events := r.AuditLog()
	if len(events) != 1 {
		t.Fatalf("AuditLog has %d events, want exactly one refusal", len(events))
	}
	event := events[0]
	if event.Pid != 4211 || event.Owner != "watcher" || event.Action != impl.AuditReapDenied || event.Refs != 2 {
		t.Fatalf("audit event = %+v, want pid 4211, owner watcher, action %q, refs 2", event, impl.AuditReapDenied)
	}
	if stats := r.Stats(); stats.Denied != 1 || stats.Reaps != 0 {
		t.Fatalf("Stats after a denied Reap = %+v, want one denial and no reap", stats)
	}
	info, err := r.Reap(4211, "supervisor")
	if err != nil || info.Code != 33 {
		t.Fatalf("Reap by the owner = %+v/%v, want code 33", info, err)
	}
}

func TestSnapshotRestoreKeepsRefsCopiesAndRecord(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4212, "supervisor")
	mustDup(t, r, 4212, "watcher")
	mustMarkExit(t, r, 4212, 44)

	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snap.Slips) != 1 {
		t.Fatalf("Snapshot has %d slips, want 1", len(snap.Slips))
	}
	rec := snap.Slips[0]
	if rec.Pid != 4212 || rec.Owner != "supervisor" || rec.Refs != 2 {
		t.Fatalf("snapshot record = %+v, want pid 4212, owner supervisor, refs 2", rec)
	}
	if rec.Status != impl.SlipExited || rec.Code != 44 {
		t.Fatalf("snapshot record = %+v, want the exited record with code 44", rec)
	}
	if len(rec.Copies) != 2 {
		t.Fatalf("snapshot record lists %d copies, want 2", len(rec.Copies))
	}

	other := newRefs(t)
	if err := other.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	wantRefs(t, other, 4212, 2)
	wantCopies(t, other, 4212, "supervisor", "watcher")
	if info, ok, err := other.Peek(4212, "watcher"); err != nil || !ok || info.Code != 44 {
		t.Fatalf("Peek after Restore = %+v/%v/%v, want code 44", info, ok, err)
	}
	info, err := other.Reap(4212, "supervisor")
	if err != nil || info.Code != 44 {
		t.Fatalf("Reap after Restore = %+v/%v, want code 44", info, err)
	}
	wantRefs(t, other, 4212, 2)
}

func TestRestoreRejectsInvalidSnapshots(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4213, "supervisor")
	mustDup(t, r, 4213, "watcher")
	mustMarkExit(t, r, 4213, 55)
	snap, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	negative := snap
	negative.Slips = append([]impl.SlipRecord(nil), snap.Slips...)
	negative.Slips[0].Refs = -1
	if err := r.Restore(negative); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a negative reference count error = %v, want ErrInvalidSnapshot", err)
	}
	wantRefs(t, r, 4213, 2)
	if info, ok, err := r.Peek(4213, "supervisor"); err != nil || !ok || info.Code != 55 {
		t.Fatalf("Peek after a rejected Restore = %+v/%v/%v, want the untouched record", info, ok, err)
	}

	blankOwner := snap
	blankOwner.Slips = append([]impl.SlipRecord(nil), snap.Slips...)
	blankOwner.Slips[0].Owner = ""
	if err := r.Restore(blankOwner); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with a blank owner error = %v, want ErrInvalidSnapshot", err)
	}
	wantRefs(t, r, 4213, 2)
	info, err := r.Reap(4213, "supervisor")
	if err != nil || info.Code != 55 {
		t.Fatalf("Reap after rejected Restores = %+v/%v, want the untouched code 55", info, err)
	}
}

func TestConcurrentSnapshotsSeeConsistentReferences(t *testing.T) {
	r := newRefs(t)
	mustOpen(t, r, 4214, "root")
	peers := []string{"peer-0", "peer-1", "peer-2", "peer-3"}
	for _, name := range peers {
		mustDup(t, r, 4214, name)
	}
	mustMarkExit(t, r, 4214, 66)

	const readers = 8
	const loops = 150
	start := make(chan struct{})
	problems := make(chan string, readers+len(peers))
	var wg sync.WaitGroup

	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				snap, err := r.Snapshot()
				if err != nil {
					problems <- fmt.Sprintf("Snapshot failed: %v", err)
					return
				}
				for _, rec := range snap.Slips {
					if rec.Refs < 0 {
						problems <- fmt.Sprintf("observed a negative reference count: %+v", rec)
						return
					}
					if rec.Refs != len(rec.Copies) {
						problems <- fmt.Sprintf("observed refs %d with %d copies: %+v", rec.Refs, len(rec.Copies), rec)
						return
					}
					if rec.Owner == "" {
						problems <- fmt.Sprintf("observed a blank owner: %+v", rec)
						return
					}
					switch rec.Status {
					case impl.SlipOpen, impl.SlipExited, impl.SlipReaped, impl.SlipReleased:
					default:
						problems <- fmt.Sprintf("observed an unknown slip status %q", rec.Status)
						return
					}
				}
			}
		}()
	}
	for _, name := range peers {
		name := name
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := r.Close(4214, name); err != nil {
				problems <- fmt.Sprintf("Close(%q) failed: %v", name, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(problems)
	for msg := range problems {
		t.Fatal(msg)
	}

	wantRefs(t, r, 4214, 1)
	wantCopies(t, r, 4214, "root")
	info, ok, err := r.Peek(4214, "root")
	if err != nil || !ok {
		t.Fatalf("Peek(root) after concurrent closes = %+v/%v/%v, want the retained record", info, ok, err)
	}
	if info.Code != 66 {
		t.Fatalf("Peek(root) code = %d, want 66", info.Code)
	}
}
