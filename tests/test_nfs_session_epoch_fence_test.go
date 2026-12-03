package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-15"
)

func mustFence(t *testing.T, slotCount int) *impl.NfsSessionEpochFence {
	t.Helper()
	f, err := impl.NewNfsSessionEpochFence(slotCount)
	if err != nil {
		t.Fatalf("NewNfsSessionEpochFence(%d) failed: %v", slotCount, err)
	}
	if f == nil {
		t.Fatalf("NewNfsSessionEpochFence(%d) returned nil", slotCount)
	}
	return f
}

func mustCreate(t *testing.T, f *impl.NfsSessionEpochFence, epoch uint64) {
	t.Helper()
	if err := f.CreateSession(epoch); err != nil {
		t.Fatalf("CreateSession(%d) failed: %v", epoch, err)
	}
}

func mustDestroy(t *testing.T, f *impl.NfsSessionEpochFence, epoch uint64) {
	t.Helper()
	if err := f.DestroySession(epoch); err != nil {
		t.Fatalf("DestroySession(%d) failed: %v", epoch, err)
	}
}

func mustBegin(t *testing.T, f *impl.NfsSessionEpochFence, slot, seq int, epoch uint64) {
	t.Helper()
	if err := f.Begin(slot, seq, epoch); err != nil {
		t.Fatalf("Begin(%d, %d, %d) failed: %v", slot, seq, epoch, err)
	}
}

func mustComplete(t *testing.T, f *impl.NfsSessionEpochFence, slot, seq int, epoch uint64, reply string) {
	t.Helper()
	if err := f.Complete(slot, seq, epoch, []byte(reply)); err != nil {
		t.Fatalf("Complete(%d, %d, %d, %q) failed: %v", slot, seq, epoch, reply, err)
	}
}

func TestNewRejectsNonPositiveSlotCount(t *testing.T) {
	if _, err := impl.NewNfsSessionEpochFence(0); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("NewNfsSessionEpochFence(0) error = %v, want ErrBadSlot", err)
	}
	if _, err := impl.NewNfsSessionEpochFence(-3); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("NewNfsSessionEpochFence(-3) error = %v, want ErrBadSlot", err)
	}
	f := mustFence(t, 3)
	if f.Epoch() != 0 || f.LastEpoch() != 0 || f.Fence() != 0 {
		t.Fatalf("fresh fence reports epoch %d, last %d, fence %d, want all zero", f.Epoch(), f.LastEpoch(), f.Fence())
	}
	if stats := f.Stats(); stats != (impl.FenceStats{}) {
		t.Fatalf("Stats on a fresh fence = %+v, want zero counters", stats)
	}
}

func TestBadSlotIndexRejected(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 4)
	for _, slot := range []int{-1, 2} {
		if err := f.Begin(slot, 1, 4); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Begin(%d, 1, 4) error = %v, want ErrBadSlot", slot, err)
		}
		if _, err := f.SlotState(slot, 4); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("SlotState(%d, 4) error = %v, want ErrBadSlot", slot, err)
		}
		if err := f.Complete(slot, 1, 4, []byte("x")); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Complete(%d, 1, 4) error = %v, want ErrBadSlot", slot, err)
		}
	}
	if stats := f.Stats(); stats.Begins != 0 || stats.Completes != 0 || stats.AuditedReplies != 0 {
		t.Fatalf("Stats after out-of-range calls = %+v, want no executions", stats)
	}
	view, err := f.SlotState(0, 4)
	if err != nil {
		t.Fatalf("SlotState(0, 4) failed: %v", err)
	}
	if view.Slot != 0 || view.Epoch != 4 || view.Running || view.HasReply || len(view.Reply) != 0 {
		t.Fatalf("SlotState(0, 4) = %+v, want an idle slot of generation 4", view)
	}
}

func TestCreateOrdering(t *testing.T) {
	f := mustFence(t, 2)
	if err := f.CreateSession(0); !errors.Is(err, impl.ErrEpochOrder) {
		t.Fatalf("CreateSession(0) without a session error = %v, want ErrEpochOrder", err)
	}
	if f.Epoch() != 0 {
		t.Fatalf("Epoch after a refused first create = %d, want 0", f.Epoch())
	}
	mustCreate(t, f, 5)
	if f.Epoch() != 5 || f.LastEpoch() != 5 || f.Fence() != 0 {
		t.Fatalf("after CreateSession(5): epoch %d, last %d, fence %d, want 5/5/0", f.Epoch(), f.LastEpoch(), f.Fence())
	}
	if err := f.CreateSession(6); !errors.Is(err, impl.ErrEpochOrder) {
		t.Fatalf("second CreateSession(6) error = %v, want ErrEpochOrder", err)
	}
	if err := f.CreateSession(5); !errors.Is(err, impl.ErrEpochOrder) {
		t.Fatalf("CreateSession(5) on a live session error = %v, want ErrEpochOrder", err)
	}
	if f.Epoch() != 5 {
		t.Fatalf("Epoch after refused duplicates = %d, want 5", f.Epoch())
	}
	if stats := f.Stats(); stats.Creates != 1 || stats.Destroys != 0 {
		t.Fatalf("Stats after create ordering = %+v, want one create and no destroy", stats)
	}
}

func TestDestroyRequiresCurrentEpoch(t *testing.T) {
	f := mustFence(t, 2)
	if err := f.DestroySession(3); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("DestroySession(3) without a session error = %v, want ErrSessionClosed", err)
	}
	mustCreate(t, f, 5)
	for _, epoch := range []uint64{4, 6} {
		if err := f.DestroySession(epoch); !errors.Is(err, impl.ErrSessionClosed) {
			t.Fatalf("DestroySession(%d) on a generation 5 session error = %v, want ErrSessionClosed", epoch, err)
		}
	}
	if f.Epoch() != 5 || f.Fence() != 0 {
		t.Fatalf("after refused destroys: epoch %d, fence %d, want 5/0", f.Epoch(), f.Fence())
	}
	mustDestroy(t, f, 5)
	if f.Epoch() != 0 || f.Fence() != 5 || f.LastEpoch() != 5 {
		t.Fatalf("after DestroySession(5): epoch %d, fence %d, last %d, want 0/5/5", f.Epoch(), f.Fence(), f.LastEpoch())
	}
	if err := f.DestroySession(5); !errors.Is(err, impl.ErrSessionClosed) {
		t.Fatalf("second DestroySession(5) error = %v, want ErrSessionClosed", err)
	}
	if stats := f.Stats(); stats.Destroys != 1 || stats.Creates != 1 {
		t.Fatalf("Stats after destroy ordering = %+v, want one create and one destroy", stats)
	}
}

func TestRebuildRequiresGreaterEpoch(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 5)
	mustDestroy(t, f, 5)
	for _, epoch := range []uint64{5, 4, 1} {
		if err := f.CreateSession(epoch); !errors.Is(err, impl.ErrEpochOrder) {
			t.Fatalf("CreateSession(%d) after destroying generation 5 error = %v, want ErrEpochOrder", epoch, err)
		}
	}
	if f.Epoch() != 0 {
		t.Fatalf("Epoch after refused rebuilds = %d, want 0", f.Epoch())
	}
	mustCreate(t, f, 6)
	if f.Epoch() != 6 || f.LastEpoch() != 6 || f.Fence() != 5 {
		t.Fatalf("after rebuild: epoch %d, last %d, fence %d, want 6/6/5", f.Epoch(), f.LastEpoch(), f.Fence())
	}
	if stats := f.Stats(); stats.Creates != 2 || stats.Destroys != 1 {
		t.Fatalf("Stats after rebuild = %+v, want two creates and one destroy", stats)
	}
}

func TestFenceHoldsDestroyedEpoch(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 3)
	mustDestroy(t, f, 3)
	if f.Fence() != 3 {
		t.Fatalf("Fence after destroying generation 3 = %d, want 3", f.Fence())
	}
	mustCreate(t, f, 4)
	if f.Fence() != 3 {
		t.Fatalf("Fence after rebuilding at generation 4 = %d, want the untouched 3", f.Fence())
	}
	if err := f.Begin(0, 1, 3); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("Begin at the destroyed generation error = %v, want ErrStaleEpoch", err)
	}
	if f.Fence() != 3 {
		t.Fatalf("Fence after a stale request = %d, want 3", f.Fence())
	}
	mustDestroy(t, f, 4)
	if f.Fence() != 4 {
		t.Fatalf("Fence after destroying generation 4 = %d, want 4", f.Fence())
	}
	mustCreate(t, f, 5)
	if f.Fence() != 4 || f.Epoch() != 5 {
		t.Fatalf("after second rebuild: fence %d, epoch %d, want 4/5", f.Fence(), f.Epoch())
	}
}

func TestDestroyClearsSlotsAndRebuildIsFresh(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 5)
	mustBegin(t, f, 0, 1, 5)
	mustComplete(t, f, 0, 1, 5, "first")
	mustBegin(t, f, 1, 2, 5)
	mustDestroy(t, f, 5)
	mustCreate(t, f, 6)
	for _, slot := range []int{0, 1} {
		view, err := f.SlotState(slot, 6)
		if err != nil {
			t.Fatalf("SlotState(%d, 6) failed: %v", slot, err)
		}
		if view.Running || view.HasReply || len(view.Reply) != 0 || view.Seq != 0 {
			t.Fatalf("slot %d of the rebuilt session = %+v, want an empty slot", slot, view)
		}
	}
	mustBegin(t, f, 0, 1, 6)
	mustBegin(t, f, 1, 2, 6)
	if stats := f.Stats(); stats.Begins != 4 || stats.Completes != 1 || stats.Destroys != 1 {
		t.Fatalf("Stats after rebuild = %+v, want four begins, one complete and one destroy", stats)
	}
}

func TestStaleBeginRejectedWithoutOccupyingSlot(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 5)
	mustDestroy(t, f, 5)
	mustCreate(t, f, 6)
	if err := f.Begin(0, 1, 5); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("Begin(0, 1, 5) on generation 6 error = %v, want ErrStaleEpoch", err)
	}
	view, err := f.SlotState(0, 6)
	if err != nil {
		t.Fatalf("SlotState(0, 6) failed: %v", err)
	}
	if view.Running || view.HasReply {
		t.Fatalf("slot after a stale Begin = %+v, want it to stay free", view)
	}
	if stats := f.Stats(); stats.StaleRejects != 1 || stats.Begins != 0 {
		t.Fatalf("Stats after a stale Begin = %+v, want one stale reject and no execution", stats)
	}
	mustBegin(t, f, 0, 1, 6)
	if stats := f.Stats(); stats.Begins != 1 {
		t.Fatalf("Begins after a valid Begin = %d, want 1", stats.Begins)
	}
}

func TestCompleteRequiresRunningSlot(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 5)
	if err := f.Complete(0, 1, 5, []byte("early")); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("Complete without Begin error = %v, want ErrBadSlot", err)
	}
	mustBegin(t, f, 0, 1, 5)
	if err := f.Begin(0, 1, 5); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("second Begin on a busy slot error = %v, want ErrBadSlot", err)
	}
	mustBegin(t, f, 1, 2, 5)
	if err := f.Complete(0, 9, 5, []byte("wrong-seq")); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("Complete with a different sequence error = %v, want ErrBadSlot", err)
	}
	view, err := f.SlotState(0, 5)
	if err != nil {
		t.Fatalf("SlotState(0, 5) failed: %v", err)
	}
	if !view.Running || view.Seq != 1 || view.HasReply {
		t.Fatalf("slot after refused Complete = %+v, want sequence 1 still running", view)
	}
	mustComplete(t, f, 0, 1, 5, "done")
	view, err = f.SlotState(0, 5)
	if err != nil {
		t.Fatalf("SlotState(0, 5) failed: %v", err)
	}
	if view.Running || view.Seq != 1 || !view.HasReply || string(view.Reply) != "done" {
		t.Fatalf("slot after Complete = %+v, want the held reply %q", view, "done")
	}
	if stats := f.Stats(); stats.Begins != 2 || stats.Completes != 1 || stats.StaleRejects != 0 {
		t.Fatalf("Stats after Complete = %+v, want two begins and one complete", stats)
	}
}

func TestDuplicateCompleteKeepsFirstReply(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 5)
	mustBegin(t, f, 0, 1, 5)
	mustComplete(t, f, 0, 1, 5, "first")
	if err := f.Complete(0, 1, 5, []byte("second")); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("repeated Complete error = %v, want ErrBadSlot", err)
	}
	view, err := f.SlotState(0, 5)
	if err != nil {
		t.Fatalf("SlotState(0, 5) failed: %v", err)
	}
	if !view.HasReply || string(view.Reply) != "first" || view.Running {
		t.Fatalf("slot after repeated Complete = %+v, want the first reply untouched", view)
	}
	if stats := f.Stats(); stats.Completes != 1 || stats.AuditedReplies != 0 {
		t.Fatalf("Stats after repeated Complete = %+v, want one complete and no audit", stats)
	}
}

func TestAcceptReplyOnlyCurrentEpoch(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 5)
	if ok, err := f.AcceptReply(5); err != nil || !ok {
		t.Fatalf("AcceptReply(5) = (%v, %v), want true without an error", ok, err)
	}
	if ok, err := f.AcceptReply(4); err != nil || ok {
		t.Fatalf("AcceptReply(4) = (%v, %v), want false without an error", ok, err)
	}
	if stats := f.Stats(); stats.AuditedReplies != 1 {
		t.Fatalf("AuditedReplies after an old-epoch reply = %d, want 1", stats.AuditedReplies)
	}
	mustDestroy(t, f, 5)
	if ok, err := f.AcceptReply(5); err != nil || ok {
		t.Fatalf("AcceptReply(5) after the destroy = (%v, %v), want false without an error", ok, err)
	}
	if stats := f.Stats(); stats.AuditedReplies != 2 {
		t.Fatalf("AuditedReplies after the fenced reply = %d, want 2", stats.AuditedReplies)
	}
}

func TestSnapshotRejectsOldEpochSnapshot(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 5)
	mustBegin(t, f, 0, 1, 5)
	mustComplete(t, f, 0, 1, 5, "old-reply")
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	mustDestroy(t, f, 5)
	mustCreate(t, f, 6)
	if err := f.Restore(data); !errors.Is(err, impl.ErrStaleEpoch) {
		t.Fatalf("Restore of a generation 5 snapshot into generation 6 error = %v, want ErrStaleEpoch", err)
	}
	if f.Epoch() != 6 || f.Fence() != 5 || f.LastEpoch() != 6 {
		t.Fatalf("after refused Restore: epoch %d, fence %d, last %d, want 6/5/6", f.Epoch(), f.Fence(), f.LastEpoch())
	}
	view, err := f.SlotState(0, 6)
	if err != nil {
		t.Fatalf("SlotState(0, 6) failed: %v", err)
	}
	if view.HasReply || view.Running || len(view.Reply) != 0 {
		t.Fatalf("slot after refused Restore = %+v, want the live session untouched", view)
	}
}

func TestSnapshotRejectsInvalidData(t *testing.T) {
	f := mustFence(t, 2)
	mustCreate(t, f, 6)
	mustBegin(t, f, 0, 1, 6)
	mustComplete(t, f, 0, 1, 6, "kept")
	payloads := [][]byte{nil, []byte(""), []byte("{not-json"), []byte("not a snapshot at all")}
	for _, data := range payloads {
		if err := f.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", string(data), err)
		}
		if f.Epoch() != 6 {
			t.Fatalf("Epoch after a refused Restore = %d, want 6", f.Epoch())
		}
		view, err := f.SlotState(0, 6)
		if err != nil {
			t.Fatalf("SlotState(0, 6) after a refused Restore failed: %v", err)
		}
		if !view.HasReply || string(view.Reply) != "kept" || view.Running {
			t.Fatalf("slot after a refused Restore = %+v, want the held reply %q", view, "kept")
		}
	}
	if stats := f.Stats(); stats.Creates != 1 || stats.Begins != 1 || stats.Completes != 1 || stats.Destroys != 0 {
		t.Fatalf("Stats after refused restores = %+v, want one create, one begin and one complete", stats)
	}
}

func TestSnapshotRoundTripRestoresSlotsAndCounts(t *testing.T) {
	src := mustFence(t, 3)
	mustCreate(t, src, 6)
	mustBegin(t, src, 0, 1, 6)
	mustComplete(t, src, 0, 1, 6, "hello")
	mustBegin(t, src, 1, 2, 6)
	data, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	dst := mustFence(t, 3)
	if err := dst.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if dst.Epoch() != 6 || dst.LastEpoch() != 6 || dst.Fence() != 0 {
		t.Fatalf("restored fence reports epoch %d, last %d, fence %d, want 6/6/0", dst.Epoch(), dst.LastEpoch(), dst.Fence())
	}
	done, err := dst.SlotState(0, 6)
	if err != nil {
		t.Fatalf("SlotState(0, 6) on the restored fence failed: %v", err)
	}
	if done.Running || !done.HasReply || done.Seq != 1 || string(done.Reply) != "hello" {
		t.Fatalf("restored slot 0 = %+v, want the completed reply %q", done, "hello")
	}
	running, err := dst.SlotState(1, 6)
	if err != nil {
		t.Fatalf("SlotState(1, 6) on the restored fence failed: %v", err)
	}
	if !running.Running || running.Seq != 2 || running.HasReply {
		t.Fatalf("restored slot 1 = %+v, want sequence 2 still running", running)
	}
	mustComplete(t, dst, 1, 2, 6, "tail")
	if stats := dst.Stats(); stats.Creates != 1 || stats.Begins != 2 || stats.Completes != 2 || stats.Destroys != 0 {
		t.Fatalf("Stats on the restored fence = %+v, want one create, two begins and two completes", stats)
	}
}

func TestConcurrentDestroyAndComplete(t *testing.T) {
	const slots = 4
	f := mustFence(t, slots)
	mustCreate(t, f, 5)
	for i := 0; i < slots; i++ {
		mustBegin(t, f, i, 1, 5)
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, slots)
	for i := 0; i < slots; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = f.Complete(i, 1, 5, []byte("reply"))
		}(i)
	}
	var destroyErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		destroyErr = f.DestroySession(5)
	}()
	close(start)
	wg.Wait()

	if destroyErr != nil {
		t.Fatalf("DestroySession(5) raced with Complete and failed: %v", destroyErr)
	}
	accepted, audited := 0, 0
	for i, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrStaleEpoch):
			audited++
		default:
			t.Fatalf("Complete on slot %d error = %v, want nil or ErrStaleEpoch", i, err)
		}
	}
	if f.Epoch() != 0 || f.Fence() != 5 || f.LastEpoch() != 5 {
		t.Fatalf("after the race: epoch %d, fence %d, last %d, want 0/5/5", f.Epoch(), f.Fence(), f.LastEpoch())
	}
	stats := f.Stats()
	if stats.Destroys != 1 {
		t.Fatalf("Destroys after the race = %d, want 1", stats.Destroys)
	}
	if stats.Completes != accepted || stats.AuditedReplies != audited {
		t.Fatalf("Stats after the race = %+v, want %d completes and %d audited replies", stats, accepted, audited)
	}
	if statsAgain := f.Stats(); statsAgain != stats {
		t.Fatalf("repeated Stats = %+v, want the unchanged %+v", statsAgain, stats)
	}
}
