package task

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch57-go-safety-net-13"
)

func expectPanic(t *testing.T, label string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("%s did not panic", label)
		}
	}()
	fn()
}

func TestNewBoundarySetsInitialLimits(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	if b == nil {
		t.Fatal("NewNfsSlotBoundary(8) returned nil")
	}
	if got := b.Highest(); got != 8 {
		t.Fatalf("Highest() = %d, want 8", got)
	}
	if got := b.TargetHighest(); got != 8 {
		t.Fatalf("TargetHighest() = %d, want 8", got)
	}

	expectPanic(t, "NewNfsSlotBoundary(0)", func() { impl.NewNfsSlotBoundary(0) })
	expectPanic(t, "NewNfsSlotBoundary(-3)", func() { impl.NewNfsSlotBoundary(-3) })
	expectPanic(t, "NewNfsSlotBoundary(ProtocolMaxSlots+1)", func() {
		impl.NewNfsSlotBoundary(impl.ProtocolMaxSlots + 1)
	})

	edge := impl.NewNfsSlotBoundary(impl.ProtocolMaxSlots)
	if edge == nil || edge.Highest() != impl.ProtocolMaxSlots {
		t.Fatalf("protocol-limit boundary = %v, want it to accept %d slots", edge, impl.ProtocolMaxSlots)
	}
}

func TestSlotNumbersOutsideConstructionRange(t *testing.T) {
	b := impl.NewNfsSlotBoundary(6)
	for _, slot := range []int{0, -1, 7} {
		if err := b.Begin(slot); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Begin(%d) error = %v, want ErrBadSlot", slot, err)
		}
		if err := b.Complete(slot); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Complete(%d) error = %v, want ErrBadSlot", slot, err)
		}
		if _, err := b.SlotState(slot); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("SlotState(%d) error = %v, want ErrBadSlot", slot, err)
		}
	}
	if err := b.Begin(1); err != nil {
		t.Fatalf("Begin(1) failed: %v", err)
	}
	if err := b.Begin(6); err != nil {
		t.Fatalf("Begin(6) on the construction limit failed: %v", err)
	}
	if st, err := b.SlotState(6); err != nil || st != impl.SlotOccupied {
		t.Fatalf("SlotState(6) = (%q, %v), want occupied", st, err)
	}
	if err := b.Complete(1); err != nil {
		t.Fatalf("Complete(1) failed: %v", err)
	}
	if err := b.Complete(6); err != nil {
		t.Fatalf("Complete(6) failed: %v", err)
	}
}

func TestBeginAndCompleteTrackSlotState(t *testing.T) {
	b := impl.NewNfsSlotBoundary(6)
	if st, err := b.SlotState(3); err != nil || st != impl.SlotFree {
		t.Fatalf("SlotState(3) before Begin = (%q, %v), want free", st, err)
	}
	if err := b.Begin(3); err != nil {
		t.Fatalf("Begin(3) failed: %v", err)
	}
	if err := b.Begin(3); !errors.Is(err, impl.ErrSlotsBusy) {
		t.Fatalf("second Begin(3) error = %v, want ErrSlotsBusy", err)
	}
	if st, err := b.SlotState(3); err != nil || st != impl.SlotOccupied {
		t.Fatalf("SlotState(3) while busy = (%q, %v), want occupied", st, err)
	}
	if err := b.Complete(3); err != nil {
		t.Fatalf("Complete(3) failed: %v", err)
	}
	if st, err := b.SlotState(3); err != nil || st != impl.SlotFree {
		t.Fatalf("SlotState(3) after Complete = (%q, %v), want free", st, err)
	}
	if err := b.Begin(3); err != nil {
		t.Fatalf("Begin(3) after Complete failed: %v", err)
	}
	if peak := b.Stats().PeakOccupied; peak != 1 {
		t.Fatalf("PeakOccupied = %d, want 1", peak)
	}
	if err := b.Complete(3); err != nil {
		t.Fatalf("final Complete(3) failed: %v", err)
	}
}

func TestCompleteOnFreeSlotIsIdempotent(t *testing.T) {
	b := impl.NewNfsSlotBoundary(4)
	if err := b.Complete(2); err != nil {
		t.Fatalf("Complete(2) on a never-used slot failed: %v", err)
	}
	if err := b.Begin(2); err != nil {
		t.Fatalf("Begin(2) failed: %v", err)
	}
	for i := 0; i < 3; i++ {
		if err := b.Complete(2); err != nil {
			t.Fatalf("repeated Complete(2) #%d failed: %v", i+1, err)
		}
	}
	if st, err := b.SlotState(2); err != nil || st != impl.SlotFree {
		t.Fatalf("SlotState(2) = (%q, %v), want free", st, err)
	}
	if b.Highest() != 4 || b.TargetHighest() != 4 {
		t.Fatalf("boundary after repeated Complete = highest %d target %d, want 4/4", b.Highest(), b.TargetHighest())
	}
	stats := b.Stats()
	if stats.LowerApplied != 0 || stats.LowerRejected != 0 {
		t.Fatalf("Stats after repeated Complete = %+v, want zero lowering counters", stats)
	}
}

func TestBeginRejectsSlotBeyondLoweredBoundary(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	if err := b.SetTargetHighest(4); err != nil {
		t.Fatalf("SetTargetHighest(4) failed: %v", err)
	}
	if err := b.CommitTarget(); err != nil {
		t.Fatalf("CommitTarget failed: %v", err)
	}
	if got := b.Highest(); got != 4 {
		t.Fatalf("Highest() = %d, want 4", got)
	}
	if err := b.Begin(5); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("Begin(5) above the current boundary error = %v, want ErrBadSlot", err)
	}
	if err := b.Begin(4); err != nil {
		t.Fatalf("Begin(4) failed: %v", err)
	}
	if err := b.Complete(4); err != nil {
		t.Fatalf("Complete(4) failed: %v", err)
	}
}

func TestSetTargetRejectsInvalidValues(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	for _, target := range []int{0, -2, 9} {
		if err := b.SetTargetHighest(target); !errors.Is(err, impl.ErrInvalidTarget) {
			t.Fatalf("SetTargetHighest(%d) error = %v, want ErrInvalidTarget", target, err)
		}
		if b.TargetHighest() != 8 || b.Highest() != 8 {
			t.Fatalf("boundary after rejected target %d = highest %d target %d, want 8/8", target, b.Highest(), b.TargetHighest())
		}
	}
	wide := impl.NewNfsSlotBoundary(impl.ProtocolMaxSlots)
	if err := wide.SetTargetHighest(impl.ProtocolMaxSlots + 1); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("SetTargetHighest past the protocol limit error = %v, want ErrInvalidTarget", err)
	}
	if wide.TargetHighest() != impl.ProtocolMaxSlots {
		t.Fatalf("TargetHighest() = %d, want %d", wide.TargetHighest(), impl.ProtocolMaxSlots)
	}
	audit := b.Audit()
	if len(audit) != 3 {
		t.Fatalf("audit after three rejected targets has %d records, want 3", len(audit))
	}
	for i, rec := range audit {
		if rec.Applied || rec.Reason == "" || rec.Original != 8 {
			t.Fatalf("audit[%d] = %+v, want a rejected record with the original 8", i, rec)
		}
	}
}

func TestSetTargetEqualHighestIsIdempotent(t *testing.T) {
	b := impl.NewNfsSlotBoundary(6)
	if err := b.SetTargetHighest(6); err != nil {
		t.Fatalf("SetTargetHighest(6) on a fresh boundary failed: %v", err)
	}
	if len(b.Audit()) != 0 {
		t.Fatalf("equal target wrote %d audit records, want none", len(b.Audit()))
	}
	if b.TargetHighest() != 6 || b.Highest() != 6 {
		t.Fatalf("boundary after equal target = highest %d target %d, want 6/6", b.Highest(), b.TargetHighest())
	}
	if err := b.SetTargetHighest(3); err != nil {
		t.Fatalf("SetTargetHighest(3) failed: %v", err)
	}
	if err := b.CommitTarget(); err != nil {
		t.Fatalf("CommitTarget failed: %v", err)
	}
	before := len(b.Audit())
	if err := b.SetTargetHighest(3); err != nil {
		t.Fatalf("SetTargetHighest(3) at the new highest failed: %v", err)
	}
	if len(b.Audit()) != before {
		t.Fatalf("audit grew from %d to %d after an equal target", before, len(b.Audit()))
	}
}

func TestCommitLowersHighestAndRecordsAudit(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	if err := b.SetTargetHighest(4); err != nil {
		t.Fatalf("SetTargetHighest(4) failed: %v", err)
	}
	if b.Highest() != 8 {
		t.Fatalf("Highest() = %d before commit, want 8", b.Highest())
	}
	if b.TargetHighest() != 4 {
		t.Fatalf("TargetHighest() = %d before commit, want 4", b.TargetHighest())
	}
	if len(b.Audit()) != 0 {
		t.Fatalf("staging target 4 wrote %d audit records, want none", len(b.Audit()))
	}
	if err := b.CommitTarget(); err != nil {
		t.Fatalf("CommitTarget failed: %v", err)
	}
	if b.Highest() != 4 || b.TargetHighest() != 4 {
		t.Fatalf("boundary after commit = highest %d target %d, want 4/4", b.Highest(), b.TargetHighest())
	}
	audit := b.Audit()
	if len(audit) != 1 {
		t.Fatalf("audit after one lowering has %d records, want 1", len(audit))
	}
	if audit[0].Original != 8 || audit[0].Target != 4 || !audit[0].Applied || audit[0].Reason != "" {
		t.Fatalf("lowering record = %+v, want original 8, target 4, applied", audit[0])
	}
	if st, err := b.SlotState(5); err != nil || st != impl.SlotFree {
		t.Fatalf("SlotState(5) = (%q, %v), want free", st, err)
	}
	stats := b.Stats()
	if stats.LowerApplied != 1 || stats.LowerRejected != 0 {
		t.Fatalf("Stats = %+v, want one applied lowering", stats)
	}
}

func TestCommitFailureKeepsHighestAndResetsTarget(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	if err := b.Begin(2); err != nil {
		t.Fatalf("Begin(2) failed: %v", err)
	}
	if err := b.SetTargetHighest(4); err != nil {
		t.Fatalf("SetTargetHighest(4) failed: %v", err)
	}
	if err := b.CommitTarget(); !errors.Is(err, impl.ErrSlotsBusy) {
		t.Fatalf("CommitTarget with slot 2 busy error = %v, want ErrSlotsBusy", err)
	}
	if b.Highest() != 8 {
		t.Fatalf("Highest() = %d after a rejected commit, want 8", b.Highest())
	}
	if b.TargetHighest() != b.Highest() {
		t.Fatalf("TargetHighest() = %d after a rejected commit, want the unchanged highest %d", b.TargetHighest(), b.Highest())
	}
	if st, err := b.SlotState(2); err != nil || st != impl.SlotOccupied {
		t.Fatalf("SlotState(2) after rejected commit = (%q, %v), want occupied", st, err)
	}
	audit := b.Audit()
	if len(audit) != 1 || audit[0].Applied || audit[0].Original != 8 || audit[0].Target != 4 || audit[0].Reason == "" {
		t.Fatalf("audit after rejected commit = %+v, want one rejected record for 8 to 4", audit)
	}
	stats := b.Stats()
	if stats.LowerRejected != 1 || stats.LowerApplied != 0 || stats.LastReason == "" {
		t.Fatalf("Stats after rejected commit = %+v, want one rejection with a reason", stats)
	}
	if err := b.Complete(2); err != nil {
		t.Fatalf("Complete(2) failed: %v", err)
	}
	if err := b.SetTargetHighest(4); err != nil {
		t.Fatalf("second SetTargetHighest(4) failed: %v", err)
	}
	if err := b.CommitTarget(); err != nil {
		t.Fatalf("second CommitTarget failed: %v", err)
	}
	if b.Highest() != 4 {
		t.Fatalf("Highest() = %d after the retried commit, want 4", b.Highest())
	}
	stats = b.Stats()
	if stats.LowerApplied != 1 || stats.LowerRejected != 1 || len(b.Audit()) != 2 {
		t.Fatalf("Stats/audit after retried commit = %+v/%d, want one applied and one rejected", stats, len(b.Audit()))
	}
}

func TestDrainBlocksLoweringOnly(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	if err := b.SetTargetHighest(4); err != nil {
		t.Fatalf("SetTargetHighest(4) failed: %v", err)
	}
	if err := b.CommitTarget(); err != nil {
		t.Fatalf("CommitTarget failed: %v", err)
	}
	if b.Highest() != 4 {
		t.Fatalf("Highest() = %d, want 4", b.Highest())
	}
	if err := b.Begin(2); err != nil {
		t.Fatalf("Begin(2) failed: %v", err)
	}
	if err := b.Drain(true); err != nil {
		t.Fatalf("Drain(true) failed: %v", err)
	}
	if err := b.Drain(true); err != nil {
		t.Fatalf("repeated Drain(true) failed: %v", err)
	}
	if err := b.SetTargetHighest(3); !errors.Is(err, impl.ErrDraining) {
		t.Fatalf("lowering while draining error = %v, want ErrDraining", err)
	}
	if b.Highest() != 4 || b.TargetHighest() != 4 {
		t.Fatalf("boundary after draining rejection = highest %d target %d, want 4/4", b.Highest(), b.TargetHighest())
	}
	if err := b.Complete(2); err != nil {
		t.Fatalf("Complete(2) while draining failed: %v", err)
	}
	if err := b.SetTargetHighest(6); err != nil {
		t.Fatalf("raising the target while draining failed: %v", err)
	}
	if b.TargetHighest() != 6 {
		t.Fatalf("TargetHighest() = %d after raising while draining, want 6", b.TargetHighest())
	}
	if err := b.Drain(false); err != nil {
		t.Fatalf("Drain(false) failed: %v", err)
	}
	if err := b.SetTargetHighest(3); err != nil {
		t.Fatalf("lowering after drain ended failed: %v", err)
	}
	if err := b.CommitTarget(); err != nil {
		t.Fatalf("CommitTarget after drain ended failed: %v", err)
	}
	if b.Highest() != 3 {
		t.Fatalf("Highest() = %d after lowering, want 3", b.Highest())
	}
	audit := b.Audit()
	if len(audit) != 3 || !audit[0].Applied || audit[1].Applied || !audit[2].Applied {
		t.Fatalf("audit after drain cycle = %+v, want applied, rejected, applied", audit)
	}
}

func TestCommitRaisesHighestWithoutTouchingBusySlots(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	if err := b.SetTargetHighest(4); err != nil {
		t.Fatalf("SetTargetHighest(4) failed: %v", err)
	}
	if err := b.CommitTarget(); err != nil {
		t.Fatalf("CommitTarget failed: %v", err)
	}
	if b.Highest() != 4 {
		t.Fatalf("Highest() = %d, want 4", b.Highest())
	}
	if err := b.Begin(3); err != nil {
		t.Fatalf("Begin(3) failed: %v", err)
	}
	if err := b.SetTargetHighest(6); err != nil {
		t.Fatalf("raising the target to 6 failed: %v", err)
	}
	if err := b.CommitTarget(); err != nil {
		t.Fatalf("committing the raise failed: %v", err)
	}
	if b.Highest() != 6 || b.TargetHighest() != 6 {
		t.Fatalf("boundary after raise = highest %d target %d, want 6/6", b.Highest(), b.TargetHighest())
	}
	if st, err := b.SlotState(3); err != nil || st != impl.SlotOccupied {
		t.Fatalf("SlotState(3) after raise = (%q, %v), want occupied", st, err)
	}
	if applied := b.Stats().LowerApplied; applied != 1 {
		t.Fatalf("LowerApplied = %d after a raise, want 1", applied)
	}
	audit := b.Audit()
	if len(audit) != 2 || !audit[1].Applied || audit[1].Original != 4 || audit[1].Target != 6 {
		t.Fatalf("audit after raise = %+v, want an applied 4 to 6 record", audit)
	}
	if err := b.Begin(6); err != nil {
		t.Fatalf("Begin(6) after the raise failed: %v", err)
	}
	if err := b.Complete(6); err != nil {
		t.Fatalf("Complete(6) failed: %v", err)
	}
	if err := b.Complete(3); err != nil {
		t.Fatalf("Complete(3) failed: %v", err)
	}
}

func TestSnapshotRestoreKeepsBoundaryAndCounters(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	if err := b.Begin(2); err != nil {
		t.Fatalf("Begin(2) failed: %v", err)
	}
	if err := b.Begin(6); err != nil {
		t.Fatalf("Begin(6) failed: %v", err)
	}
	if err := b.Complete(6); err != nil {
		t.Fatalf("Complete(6) failed: %v", err)
	}
	if err := b.SetTargetHighest(4); err != nil {
		t.Fatalf("SetTargetHighest(4) failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := impl.NewNfsSlotBoundary(3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Highest() != 8 || restored.TargetHighest() != 4 {
		t.Fatalf("restored boundary = highest %d target %d, want 8/4", restored.Highest(), restored.TargetHighest())
	}
	if st, err := restored.SlotState(2); err != nil || st != impl.SlotOccupied {
		t.Fatalf("restored SlotState(2) = (%q, %v), want occupied", st, err)
	}
	if st, err := restored.SlotState(6); err != nil || st != impl.SlotFree {
		t.Fatalf("restored SlotState(6) = (%q, %v), want free", st, err)
	}
	if peak := restored.Stats().PeakOccupied; peak != 2 {
		t.Fatalf("restored PeakOccupied = %d, want 2", peak)
	}
	if err := restored.Complete(2); err != nil {
		t.Fatalf("Complete(2) after Restore failed: %v", err)
	}
	if err := restored.CommitTarget(); err != nil {
		t.Fatalf("restored CommitTarget failed: %v", err)
	}
	if restored.Highest() != 4 {
		t.Fatalf("Highest() = %d after restored commit, want 4", restored.Highest())
	}
	stats := restored.Stats()
	if stats.LowerApplied != 1 || stats.LowerRejected != 0 {
		t.Fatalf("restored Stats = %+v, want counters to continue from the snapshot", stats)
	}
	if err := restored.Begin(5); !errors.Is(err, impl.ErrBadSlot) {
		t.Fatalf("Begin(5) after restored lowering error = %v, want ErrBadSlot", err)
	}
	if err := restored.Begin(4); err != nil {
		t.Fatalf("Begin(4) after restored lowering failed: %v", err)
	}
	if err := restored.Complete(4); err != nil {
		t.Fatalf("Complete(4) failed: %v", err)
	}
	if err := restored.CommitTarget(); err != nil {
		t.Fatalf("no-op CommitTarget after restore failed: %v", err)
	}
	if again := restored.Stats().LowerApplied; again != 1 {
		t.Fatalf("LowerApplied = %d after a no-op commit, want 1", again)
	}
	if len(restored.Audit()) != 1 {
		t.Fatalf("restored audit has %d records, want the single lowered record", len(restored.Audit()))
	}
}

func TestRestoreRejectsBrokenSnapshots(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	if err := b.Begin(2); err != nil {
		t.Fatalf("Begin(2) failed: %v", err)
	}
	bad := [][]byte{
		nil,
		[]byte(""),
		[]byte("{not-json"),
		[]byte("{}"),
		[]byte(`{"version":1,"max_slots":8,"highest":0}`),
		[]byte(`{"version":1,"max_slots":4,"highest":9}`),
	}
	for i, data := range bad {
		if err := b.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(bad #%d) error = %v, want ErrInvalidSnapshot", i, err)
		}
	}
	if b.Highest() != 8 {
		t.Fatalf("Highest() = %d after rejected restores, want 8", b.Highest())
	}
	if st, err := b.SlotState(2); err != nil || st != impl.SlotOccupied {
		t.Fatalf("SlotState(2) after rejected restores = (%q, %v), want occupied", st, err)
	}
	if len(b.Audit()) != 0 {
		t.Fatalf("audit after rejected restores has %d records, want none", len(b.Audit()))
	}
}

func TestAuditTrailOrderAndCounts(t *testing.T) {
	b := impl.NewNfsSlotBoundary(8)
	if err := b.SetTargetHighest(4); err != nil {
		t.Fatalf("SetTargetHighest(4) failed: %v", err)
	}
	if err := b.CommitTarget(); err != nil {
		t.Fatalf("CommitTarget failed: %v", err)
	}
	if err := b.SetTargetHighest(0); !errors.Is(err, impl.ErrInvalidTarget) {
		t.Fatalf("SetTargetHighest(0) error = %v, want ErrInvalidTarget", err)
	}
	if err := b.Drain(true); err != nil {
		t.Fatalf("Drain(true) failed: %v", err)
	}
	if err := b.SetTargetHighest(3); !errors.Is(err, impl.ErrDraining) {
		t.Fatalf("lowering while draining error = %v, want ErrDraining", err)
	}
	if err := b.Drain(false); err != nil {
		t.Fatalf("Drain(false) failed: %v", err)
	}
	if err := b.SetTargetHighest(6); err != nil {
		t.Fatalf("raising the target to 6 failed: %v", err)
	}
	audit := b.Audit()
	if len(audit) != 3 {
		t.Fatalf("audit has %d records, want 3", len(audit))
	}
	if audit[0].Seq != 1 || audit[0].Original != 8 || audit[0].Target != 4 || !audit[0].Applied {
		t.Fatalf("audit[0] = %+v, want the applied 8 to 4 lowering", audit[0])
	}
	if audit[1].Seq != 2 || audit[1].Original != 4 || audit[1].Target != 0 || audit[1].Applied || audit[1].Reason == "" {
		t.Fatalf("audit[1] = %+v, want the rejected invalid target", audit[1])
	}
	if audit[2].Seq != 3 || audit[2].Original != 4 || audit[2].Target != 3 || audit[2].Applied || audit[2].Reason == "" {
		t.Fatalf("audit[2] = %+v, want the rejected draining lowering", audit[2])
	}
	stats := b.Stats()
	if stats.LowerApplied != 1 || stats.LowerRejected != 1 {
		t.Fatalf("Stats = %+v, want one applied and one rejected lowering", stats)
	}
	if b.TargetHighest() != 6 || b.Highest() != 4 {
		t.Fatalf("boundary = highest %d target %d, want 4/6", b.Highest(), b.TargetHighest())
	}
	copied := b.Audit()
	copied[0].Target = 99
	if fresh := b.Audit(); fresh[0].Target != 4 {
		t.Fatal("Audit exposed its internal records to callers")
	}
}

func TestConcurrentBeginIsAtomic(t *testing.T) {
	b := impl.NewNfsSlotBoundary(4)
	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	var okCount int32
	var busyCount int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			switch err := b.Begin(3); {
			case err == nil:
				atomic.AddInt32(&okCount, 1)
			case errors.Is(err, impl.ErrSlotsBusy):
				atomic.AddInt32(&busyCount, 1)
			default:
				t.Errorf("Begin(3) error = %v, want nil or ErrSlotsBusy", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if okCount != 1 || busyCount != workers-1 {
		t.Fatalf("concurrent Begin(3) = %d ok and %d busy, want 1 and %d", okCount, busyCount, workers-1)
	}
	if err := b.Complete(3); err != nil {
		t.Fatalf("Complete(3) failed: %v", err)
	}
	if peak := b.Stats().PeakOccupied; peak != 1 {
		t.Fatalf("PeakOccupied = %d after the concurrent wave, want 1", peak)
	}
}
