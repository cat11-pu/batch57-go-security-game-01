package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-07"
)

func newClassifier(t *testing.T, slotCount int) *impl.RedisRedirectClassifier {
	t.Helper()
	c, err := impl.NewRedisRedirectClassifier(slotCount)
	if err != nil {
		t.Fatalf("NewRedisRedirectClassifier(%d) failed: %v", slotCount, err)
	}
	if c == nil {
		t.Fatal("NewRedisRedirectClassifier returned nil")
	}
	return c
}

func mustApplyMoved(t *testing.T, c *impl.RedisRedirectClassifier, slot int, node string, mapVersion uint64) {
	t.Helper()
	if err := c.ApplyMoved(slot, node, mapVersion); err != nil {
		t.Fatalf("ApplyMoved(%d, %q, %d) failed: %v", slot, node, mapVersion, err)
	}
}

func mustBeginAsk(t *testing.T, c *impl.RedisRedirectClassifier, slot int, node string, tick int64) impl.AskToken {
	t.Helper()
	token, err := c.BeginAsk(slot, node, tick)
	if err != nil {
		t.Fatalf("BeginAsk(%d, %q, %d) failed: %v", slot, node, tick, err)
	}
	if token.Seq == 0 {
		t.Fatal("BeginAsk returned a token without a sequence number")
	}
	return token
}

func mustMarkAsking(t *testing.T, c *impl.RedisRedirectClassifier, conn string) {
	t.Helper()
	if err := c.MarkAsking(conn); err != nil {
		t.Fatalf("MarkAsking(%q) failed: %v", conn, err)
	}
}

func mustConsumeAsk(t *testing.T, c *impl.RedisRedirectClassifier, token impl.AskToken, conn string) {
	t.Helper()
	if err := c.ConsumeAsk(token, conn); err != nil {
		t.Fatalf("ConsumeAsk(slot %d, %q) failed: %v", token.Slot, conn, err)
	}
}

func TestNewRejectsNonPositiveSlotCount(t *testing.T) {
	if c, err := impl.NewRedisRedirectClassifier(0); !errors.Is(err, impl.ErrSlotOutOfRange) {
		t.Fatalf("NewRedisRedirectClassifier(0) = (%v, %v), want ErrSlotOutOfRange", c, err)
	}
	if c, err := impl.NewRedisRedirectClassifier(-4); !errors.Is(err, impl.ErrSlotOutOfRange) {
		t.Fatalf("NewRedisRedirectClassifier(-4) = (%v, %v), want ErrSlotOutOfRange", c, err)
	}

	c := newClassifier(t, 3)
	if stats := c.Stats(); stats.Slots != 3 {
		t.Fatalf("Stats().Slots = %d, want 3", stats.Slots)
	}
}

func TestSlotIndexBounds(t *testing.T) {
	c := newClassifier(t, 4)
	for _, slot := range []int{-1, 4, 9} {
		if err := c.ApplyMoved(slot, "node-a", 1); !errors.Is(err, impl.ErrSlotOutOfRange) {
			t.Fatalf("ApplyMoved(%d, node-a, 1) error = %v, want ErrSlotOutOfRange", slot, err)
		}
		if _, err := c.BeginAsk(slot, "node-a", 1); !errors.Is(err, impl.ErrSlotOutOfRange) {
			t.Fatalf("BeginAsk(%d, node-a, 1) error = %v, want ErrSlotOutOfRange", slot, err)
		}
		if owner, ok := c.SlotOwner(slot); ok {
			t.Fatalf("SlotOwner(%d) = (%q, true) outside the slot range", slot, owner)
		}
	}
	if got := c.Version(); got != 0 {
		t.Fatalf("Version() = %d after rejected slots, want 0", got)
	}
	if stats := c.Stats(); stats.OwnedSlots != 0 {
		t.Fatalf("Stats().OwnedSlots = %d after rejected slots, want 0", stats.OwnedSlots)
	}
}

func TestApplyMovedPublishesOwnerAndVersion(t *testing.T) {
	c := newClassifier(t, 4)
	mustApplyMoved(t, c, 2, "node-a", 3)

	owner, ok := c.SlotOwner(2)
	if !ok || owner != "node-a" {
		t.Fatalf("SlotOwner(2) = (%q, %v), want (node-a, true)", owner, ok)
	}
	if owner, ok := c.SlotOwner(3); ok {
		t.Fatalf("SlotOwner(3) = (%q, true), want no owner", owner)
	}
	if got := c.Version(); got != 3 {
		t.Fatalf("Version() = %d, want 3", got)
	}
	counters := c.AuditCounters()
	if counters.MovedApplied != 1 || counters.MovedDuplicate != 0 || counters.MovedStale != 0 {
		t.Fatalf("AuditCounters() = %+v, want exactly one applied move", counters)
	}
	stats := c.Stats()
	if stats.Slots != 4 || stats.OwnedSlots != 1 || stats.Version != 3 {
		t.Fatalf("Stats() = %+v, want four slots with one owned at version 3", stats)
	}
}

func TestRepeatedIdenticalMovedIsIdempotent(t *testing.T) {
	c := newClassifier(t, 4)
	mustApplyMoved(t, c, 1, "node-a", 5)
	mustApplyMoved(t, c, 1, "node-a", 5)

	owner, ok := c.SlotOwner(1)
	if !ok || owner != "node-a" {
		t.Fatalf("SlotOwner(1) = (%q, %v), want (node-a, true)", owner, ok)
	}
	if got := c.Version(); got != 5 {
		t.Fatalf("Version() = %d after a repeated move, want 5", got)
	}
	counters := c.AuditCounters()
	if counters.MovedApplied != 1 || counters.MovedDuplicate != 1 {
		t.Fatalf("AuditCounters() = %+v, want one applied move and one duplicate", counters)
	}
}

func TestSameVersionDifferentNodeConflicts(t *testing.T) {
	c := newClassifier(t, 4)
	mustApplyMoved(t, c, 1, "node-a", 5)

	if err := c.ApplyMoved(1, "node-b", 5); !errors.Is(err, impl.ErrMovedConflict) {
		t.Fatalf("ApplyMoved at version 5 with another node error = %v, want ErrMovedConflict", err)
	}
	owner, ok := c.SlotOwner(1)
	if !ok || owner != "node-a" {
		t.Fatalf("SlotOwner(1) = (%q, %v) after a conflict, want (node-a, true)", owner, ok)
	}
	if got := c.Version(); got != 5 {
		t.Fatalf("Version() = %d after a conflict, want 5", got)
	}
	if counters := c.AuditCounters(); counters.MovedApplied != 1 {
		t.Fatalf("AuditCounters().MovedApplied = %d after a conflict, want 1", counters.MovedApplied)
	}
}

func TestEmptyMovedNodeRejected(t *testing.T) {
	c := newClassifier(t, 4)
	if err := c.ApplyMoved(0, "", 1); !errors.Is(err, impl.ErrEmptyNode) {
		t.Fatalf("ApplyMoved with an empty node error = %v, want ErrEmptyNode", err)
	}
	if owner, ok := c.SlotOwner(0); ok {
		t.Fatalf("SlotOwner(0) = (%q, true) after an empty-node move, want no owner", owner)
	}
	if got := c.Version(); got != 0 {
		t.Fatalf("Version() = %d after an empty-node move, want 0", got)
	}
	if _, err := c.BeginAsk(0, "", 1); !errors.Is(err, impl.ErrEmptyNode) {
		t.Fatalf("BeginAsk with an empty node error = %v, want ErrEmptyNode", err)
	}
	counters := c.AuditCounters()
	if counters.MovedApplied != 0 || counters.AskRegistered != 0 {
		t.Fatalf("AuditCounters() = %+v after rejected empty nodes, want no counted redirects", counters)
	}
}

func TestBeginAskDoesNotWriteSlotMapping(t *testing.T) {
	c := newClassifier(t, 3)
	token := mustBeginAsk(t, c, 1, "node-x", 10)
	if token.Slot != 1 || token.Node != "node-x" {
		t.Fatalf("BeginAsk token = %+v, want slot 1 with target node-x", token)
	}
	if owner, ok := c.SlotOwner(1); ok {
		t.Fatalf("SlotOwner(1) = (%q, true) after BeginAsk, want no owner", owner)
	}
	if got := c.Version(); got != 0 {
		t.Fatalf("Version() = %d after BeginAsk, want 0", got)
	}

	mustApplyMoved(t, c, 1, "node-a", 1)
	mustBeginAsk(t, c, 1, "node-y", 10)
	if owner, ok := c.SlotOwner(1); !ok || owner != "node-a" {
		t.Fatalf("SlotOwner(1) = (%q, %v) after an ask on an owned slot, want (node-a, true)", owner, ok)
	}
	if got := c.Version(); got != 1 {
		t.Fatalf("Version() = %d after BeginAsk, want 1", got)
	}
	if counters := c.AuditCounters(); counters.AskRegistered != 2 {
		t.Fatalf("AuditCounters().AskRegistered = %d, want 2", counters.AskRegistered)
	}
}

func TestConsumeAskRequiresAskingMark(t *testing.T) {
	c := newClassifier(t, 2)
	token := mustBeginAsk(t, c, 0, "node-x", 10)

	if err := c.ConsumeAsk(token, "conn-1"); !errors.Is(err, impl.ErrAskingRequired) {
		t.Fatalf("ConsumeAsk without the asking mark error = %v, want ErrAskingRequired", err)
	}
	if counters := c.AuditCounters(); counters.AskConsumed != 0 {
		t.Fatalf("AuditCounters().AskConsumed = %d after a rejected consume, want 0", counters.AskConsumed)
	}

	mustMarkAsking(t, c, "conn-1")
	mustConsumeAsk(t, c, token, "conn-1")
	if counters := c.AuditCounters(); counters.AskConsumed != 1 {
		t.Fatalf("AuditCounters().AskConsumed = %d, want 1", counters.AskConsumed)
	}
	if owner, ok := c.SlotOwner(0); ok {
		t.Fatalf("SlotOwner(0) = (%q, true) after consuming an ask, want no owner", owner)
	}
}

func TestAskingMarkIsPerConnection(t *testing.T) {
	c := newClassifier(t, 2)
	mustMarkAsking(t, c, "conn-1")
	mustMarkAsking(t, c, "conn-1")
	if !c.IsAsking("conn-1") {
		t.Fatal("IsAsking(conn-1) = false after two marks")
	}
	if c.IsAsking("conn-2") {
		t.Fatal("IsAsking(conn-2) = true without a mark")
	}
	if err := c.ClearAsk("conn-2"); err != nil {
		t.Fatalf("ClearAsk on an unmarked connection error = %v, want nil", err)
	}
	if err := c.ClearAsk("conn-1"); err != nil {
		t.Fatalf("ClearAsk(conn-1) error = %v, want nil", err)
	}
	if c.IsAsking("conn-1") {
		t.Fatal("IsAsking(conn-1) = true after ClearAsk")
	}
	if err := c.ClearAsk("conn-1"); err != nil {
		t.Fatalf("second ClearAsk(conn-1) error = %v, want nil", err)
	}
	if stats := c.Stats(); stats.AskingConns != 0 {
		t.Fatalf("Stats().AskingConns = %d after clearing the mark, want 0", stats.AskingConns)
	}
}

func TestConsumeAskLeavesMappingAndVersion(t *testing.T) {
	c := newClassifier(t, 2)
	mustApplyMoved(t, c, 0, "node-p", 2)
	token := mustBeginAsk(t, c, 0, "node-q", 10)
	mustMarkAsking(t, c, "conn-1")
	mustConsumeAsk(t, c, token, "conn-1")

	if owner, ok := c.SlotOwner(0); !ok || owner != "node-p" {
		t.Fatalf("SlotOwner(0) = (%q, %v) after an ask, want (node-p, true)", owner, ok)
	}
	if got := c.Version(); got != 2 {
		t.Fatalf("Version() = %d after an ask, want 2", got)
	}
	counters := c.AuditCounters()
	if counters.MovedApplied != 1 || counters.AskRegistered != 1 || counters.AskConsumed != 1 {
		t.Fatalf("AuditCounters() = %+v, want one move and one consumed ask", counters)
	}
	stats := c.Stats()
	if stats.OwnedSlots != 1 || stats.PendingAsks != 0 || stats.Version != 2 {
		t.Fatalf("Stats() = %+v, want one owned slot and no pending ask", stats)
	}
}

func TestAskTokenExpiresByLogicalFrame(t *testing.T) {
	c := newClassifier(t, 4)
	expiring := mustBeginAsk(t, c, 2, "node-z", 10)
	if owner, ok := c.SlotOwner(2); ok {
		t.Fatalf("SlotOwner(2) = (%q, true) after BeginAsk, want no owner", owner)
	}

	mustBeginAsk(t, c, 1, "node-w", 1<<40)

	mustMarkAsking(t, c, "conn-1")
	if err := c.ConsumeAsk(expiring, "conn-1"); !errors.Is(err, impl.ErrAskUnknown) {
		t.Fatalf("ConsumeAsk on an expired token error = %v, want ErrAskUnknown", err)
	}
	counters := c.AuditCounters()
	if counters.AskExpired != 1 || counters.AskConsumed != 0 {
		t.Fatalf("AuditCounters() = %+v after an expired consume, want one expiry and no consume", counters)
	}
	if owner, ok := c.SlotOwner(2); ok {
		t.Fatalf("SlotOwner(2) = (%q, true) after an expired ask, want no owner", owner)
	}
}

func TestRedirectLoopRejectedPerChain(t *testing.T) {
	c := newClassifier(t, 8)
	mustApplyMoved(t, c, 6, "node-a", 1)
	mustApplyMoved(t, c, 6, "node-b", 2)

	if err := c.ApplyMoved(6, "node-a", 3); !errors.Is(err, impl.ErrRedirectLoop) {
		t.Fatalf("ApplyMoved back to node-a error = %v, want ErrRedirectLoop", err)
	}
	if owner, ok := c.SlotOwner(6); !ok || owner != "node-b" {
		t.Fatalf("SlotOwner(6) = (%q, %v) after a rejected loop, want (node-b, true)", owner, ok)
	}
	if got := c.Version(); got != 2 {
		t.Fatalf("Version() = %d after a rejected loop, want 2", got)
	}

	mustApplyMoved(t, c, 7, "node-a", 4)
	if owner, ok := c.SlotOwner(7); !ok || owner != "node-a" {
		t.Fatalf("SlotOwner(7) = (%q, %v), want (node-a, true)", owner, ok)
	}
	if got := c.Version(); got != 4 {
		t.Fatalf("Version() = %d after an unrelated move, want 4", got)
	}
	if counters := c.AuditCounters(); counters.MovedApplied != 3 {
		t.Fatalf("AuditCounters().MovedApplied = %d, want 3", counters.MovedApplied)
	}
}

func TestSnapshotRestoreKeepsMappingTokensAndMarks(t *testing.T) {
	c := newClassifier(t, 3)
	mustApplyMoved(t, c, 0, "node-a", 1)
	mustApplyMoved(t, c, 2, "node-b", 2)
	token := mustBeginAsk(t, c, 0, "node-c", 10)
	mustMarkAsking(t, c, "conn-9")

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newClassifier(t, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if owner, ok := restored.SlotOwner(0); !ok || owner != "node-a" {
		t.Fatalf("restored SlotOwner(0) = (%q, %v), want (node-a, true)", owner, ok)
	}
	if owner, ok := restored.SlotOwner(2); !ok || owner != "node-b" {
		t.Fatalf("restored SlotOwner(2) = (%q, %v), want (node-b, true)", owner, ok)
	}
	if got := restored.Version(); got != 2 {
		t.Fatalf("restored Version() = %d, want 2", got)
	}
	if !restored.IsAsking("conn-9") {
		t.Fatal("restored classifier lost the asking mark of conn-9")
	}
	counters := restored.AuditCounters()
	if counters.MovedApplied != 2 || counters.AskRegistered != 1 {
		t.Fatalf("restored AuditCounters() = %+v, want two moves and one registered ask", counters)
	}

	mustConsumeAsk(t, restored, token, "conn-9")
	if owner, ok := restored.SlotOwner(0); !ok || owner != "node-a" {
		t.Fatalf("SlotOwner(0) = (%q, %v) after a restored consume, want (node-a, true)", owner, ok)
	}
	if got := restored.Version(); got != 2 {
		t.Fatalf("Version() = %d after a restored consume, want 2", got)
	}
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	c := newClassifier(t, 2)
	mustApplyMoved(t, c, 0, "node-a", 1)

	if err := c.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if owner, ok := c.SlotOwner(0); !ok || owner != "node-a" {
		t.Fatalf("SlotOwner(0) = (%q, %v) after a rejected restore, want (node-a, true)", owner, ok)
	}
	if got := c.Version(); got != 1 {
		t.Fatalf("Version() = %d after a rejected restore, want 1", got)
	}

	other := newClassifier(t, 3)
	mustApplyMoved(t, other, 0, "node-x", 4)
	foreign, err := other.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot of the other classifier failed: %v", err)
	}
	if err := c.Restore(foreign); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot with another slot count error = %v, want ErrInvalidSnapshot", err)
	}
	if owner, ok := c.SlotOwner(0); !ok || owner != "node-a" {
		t.Fatalf("SlotOwner(0) = (%q, %v) after a foreign restore, want (node-a, true)", owner, ok)
	}
	if got := c.Version(); got != 1 {
		t.Fatalf("Version() = %d after a foreign restore, want 1", got)
	}
}

func TestConcurrentReadersObserveStableMapping(t *testing.T) {
	c := newClassifier(t, 1)
	mustApplyMoved(t, c, 0, "node-a", 1)

	type observation struct {
		owner   string
		found   bool
		version uint64
	}
	const readers = 8
	const loops = 200
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				owner, found := c.SlotOwner(0)
				out <- observation{owner: owner, found: found, version: c.Version()}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustApplyMoved(t, c, 0, "node-b", 2)
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if !obs.found {
			t.Fatal("SlotOwner(0) lost the slot owner during a move")
		}
		switch obs.owner {
		case "node-a":
			if obs.version < 1 {
				t.Fatalf("observed node-a at version %d, want at least 1", obs.version)
			}
		case "node-b":
			if obs.version < 2 {
				t.Fatalf("observed node-b at version %d, want at least 2", obs.version)
			}
		default:
			t.Fatalf("observed an unexpected slot owner %q", obs.owner)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d mappings, want %d", seen, readers*loops)
	}
	if owner, ok := c.SlotOwner(0); !ok || owner != "node-b" {
		t.Fatalf("final SlotOwner(0) = (%q, %v), want (node-b, true)", owner, ok)
	}
	if got := c.Version(); got != 2 {
		t.Fatalf("final Version() = %d, want 2", got)
	}
}
