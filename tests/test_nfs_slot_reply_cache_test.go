package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-11"
)

func newCache(t *testing.T, slotCount, cacheSize int) *impl.NfsSlotReplyCache {
	t.Helper()
	c := impl.NewNfsSlotReplyCache(slotCount, cacheSize)
	if c == nil {
		t.Fatal("NewNfsSlotReplyCache returned nil")
	}
	return c
}

func mustBegin(t *testing.T, c *impl.NfsSlotReplyCache, slot int, seq uint32) string {
	t.Helper()
	token, err := c.Begin(slot, seq)
	if err != nil {
		t.Fatalf("Begin(%d, %d) failed: %v", slot, seq, err)
	}
	if token == "" {
		t.Fatalf("Begin(%d, %d) returned an empty token", slot, seq)
	}
	return token
}

func mustComplete(t *testing.T, c *impl.NfsSlotReplyCache, slot int, seq uint32, reply string) {
	t.Helper()
	if err := c.Complete(slot, seq, []byte(reply)); err != nil {
		t.Fatalf("Complete(%d, %d, %q) failed: %v", slot, seq, reply, err)
	}
}

func mustReplay(t *testing.T, c *impl.NfsSlotReplyCache, slot int, seq uint32) string {
	t.Helper()
	reply, hit, err := c.Replay(slot, seq)
	if err != nil {
		t.Fatalf("Replay(%d, %d) failed: %v", slot, seq, err)
	}
	if !hit {
		t.Fatalf("Replay(%d, %d) did not report a cache hit", slot, seq)
	}
	return string(reply)
}

func TestBadSlotRejectedEverywhere(t *testing.T) {
	c := newCache(t, 2, 4)
	for _, slot := range []int{-1, 2} {
		if _, err := c.Begin(slot, 1); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Begin(%d, 1) error = %v, want ErrBadSlot", slot, err)
		}
		if err := c.Complete(slot, 1, []byte("x")); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("Complete(%d, 1) error = %v, want ErrBadSlot", slot, err)
		}
		if reply, hit, err := c.Replay(slot, 1); !errors.Is(err, impl.ErrBadSlot) || hit || reply != nil {
			t.Fatalf("Replay(%d, 1) = %q/%v/%v, want ErrBadSlot with no reply", slot, reply, hit, err)
		}
		if err := c.ClearSlot(slot); !errors.Is(err, impl.ErrBadSlot) {
			t.Fatalf("ClearSlot(%d) error = %v, want ErrBadSlot", slot, err)
		}
		if reply, ok := c.ReplyOf(slot, 1); ok || reply != nil {
			t.Fatalf("ReplyOf(%d, 1) = %q/%v, want no reply", slot, reply, ok)
		}
		if state := c.SlotState(slot); state != impl.SlotUnknown {
			t.Fatalf("SlotState(%d) = %q, want %q", slot, state, impl.SlotUnknown)
		}
	}
	if got := c.HighestSlot(); got != -1 {
		t.Fatalf("HighestSlot = %d, want -1", got)
	}
	stats := c.Stats()
	if stats.Slots != 2 || stats.Running != 0 || stats.Done != 0 || stats.Entries != 0 || stats.Executions != 0 {
		t.Fatalf("Stats after rejected calls = %+v, want an untouched empty cache", stats)
	}
}

func TestFirstSequenceStartsAtOne(t *testing.T) {
	c := newCache(t, 1, 4)
	if _, err := c.Begin(0, 0); !errors.Is(err, impl.ErrBadSequence) {
		t.Fatalf("Begin(0, 0) error = %v, want ErrBadSequence", err)
	}
	if _, err := c.Begin(0, 2); !errors.Is(err, impl.ErrBadSequence) {
		t.Fatalf("first Begin(0, 2) error = %v, want ErrBadSequence", err)
	}
	if state := c.SlotState(0); state != impl.SlotIdle {
		t.Fatalf("SlotState(0) after rejected beginnings = %q, want %q", state, impl.SlotIdle)
	}
	if got := c.InFlight(); got != 0 {
		t.Fatalf("InFlight after rejected beginnings = %d, want 0", got)
	}

	first := mustBegin(t, c, 0, 1)
	mustComplete(t, c, 0, 1, "first")
	if _, err := c.Begin(0, 1); !errors.Is(err, impl.ErrBadSequence) {
		t.Fatalf("Begin(0, 1) after sequence 1 completed error = %v, want ErrBadSequence", err)
	}
	second := mustBegin(t, c, 0, 2)
	if second == first {
		t.Fatalf("Begin(0, 2) reused token %q", second)
	}
}

func TestBeginTransitionsIdleToRunning(t *testing.T) {
	c := newCache(t, 2, 4)
	if state := c.SlotState(0); state != impl.SlotIdle {
		t.Fatalf("SlotState(0) before any request = %q, want %q", state, impl.SlotIdle)
	}
	mustBegin(t, c, 0, 1)
	if state := c.SlotState(0); state != impl.SlotRunning {
		t.Fatalf("SlotState(0) after Begin = %q, want %q", state, impl.SlotRunning)
	}
	if got := c.InFlight(); got != 1 {
		t.Fatalf("InFlight after Begin = %d, want 1", got)
	}
	if _, err := c.Begin(0, 2); !errors.Is(err, impl.ErrSlotBusy) {
		t.Fatalf("Begin(0, 2) on a running slot error = %v, want ErrSlotBusy", err)
	}
	mustBegin(t, c, 1, 1)
	if got := c.InFlight(); got != 2 {
		t.Fatalf("InFlight with two running slots = %d, want 2", got)
	}
	mustComplete(t, c, 0, 1, "a")
	if state := c.SlotState(0); state != impl.SlotDone {
		t.Fatalf("SlotState(0) after Complete = %q, want %q", state, impl.SlotDone)
	}
	mustComplete(t, c, 1, 1, "b")
	if got := c.InFlight(); got != 0 {
		t.Fatalf("InFlight after both slots completed = %d, want 0", got)
	}
}

func TestSequenceGapRejected(t *testing.T) {
	c := newCache(t, 2, 4)
	mustBegin(t, c, 0, 1)
	mustComplete(t, c, 0, 1, "a")
	if _, err := c.Begin(0, 3); !errors.Is(err, impl.ErrBadSequence) {
		t.Fatalf("Begin(0, 3) after sequence 1 error = %v, want ErrBadSequence", err)
	}
	if state := c.SlotState(0); state != impl.SlotDone {
		t.Fatalf("SlotState(0) after a rejected gap = %q, want %q", state, impl.SlotDone)
	}
	if got := c.InFlight(); got != 0 {
		t.Fatalf("InFlight after a rejected gap = %d, want 0", got)
	}
	mustBegin(t, c, 0, 2)
	mustComplete(t, c, 0, 2, "b")
	if got := mustReplay(t, c, 0, 2); got != "b" {
		t.Fatalf("Replay(0, 2) = %q, want %q", got, "b")
	}
}

func TestCompleteRequiresRunningMatch(t *testing.T) {
	c := newCache(t, 2, 4)
	if err := c.Complete(0, 1, []byte("x")); !errors.Is(err, impl.ErrBadSequence) {
		t.Fatalf("Complete(0, 1) on an idle slot error = %v, want ErrBadSequence", err)
	}
	mustBegin(t, c, 0, 1)
	if err := c.Complete(0, 2, []byte("x")); !errors.Is(err, impl.ErrBadSequence) {
		t.Fatalf("Complete(0, 2) for a running sequence 1 error = %v, want ErrBadSequence", err)
	}
	if state := c.SlotState(0); state != impl.SlotRunning {
		t.Fatalf("SlotState(0) after a mismatched Complete = %q, want %q", state, impl.SlotRunning)
	}
	if got := c.InFlight(); got != 1 {
		t.Fatalf("InFlight after a mismatched Complete = %d, want 1", got)
	}
	mustComplete(t, c, 0, 1, "x")
	if err := c.Complete(0, 1, []byte("x")); !errors.Is(err, impl.ErrBadSequence) {
		t.Fatalf("repeated Complete(0, 1) error = %v, want ErrBadSequence", err)
	}
	if state := c.SlotState(0); state != impl.SlotDone {
		t.Fatalf("SlotState(0) after repeated Complete = %q, want %q", state, impl.SlotDone)
	}
}

func TestReplayOnlyAfterComplete(t *testing.T) {
	c := newCache(t, 2, 4)
	if reply, ok := c.ReplyOf(0, 1); ok || reply != nil {
		t.Fatalf("ReplyOf(0, 1) before any request = %q/%v, want no reply", reply, ok)
	}
	if reply, hit, err := c.Replay(0, 1); !errors.Is(err, impl.ErrReplyMissing) || hit || reply != nil {
		t.Fatalf("Replay(0, 1) before any request = %q/%v/%v, want ErrReplyMissing", reply, hit, err)
	}

	mustBegin(t, c, 0, 1)
	if reply, ok := c.ReplyOf(0, 1); ok || reply != nil {
		t.Fatalf("ReplyOf(0, 1) while running = %q/%v, want no reply before Complete", reply, ok)
	}
	mustComplete(t, c, 0, 1, "alpha")
	if got := mustReplay(t, c, 0, 1); got != "alpha" {
		t.Fatalf("Replay(0, 1) = %q, want %q", got, "alpha")
	}
	if got := c.Stats().Executions; got != 1 {
		t.Fatalf("Executions after one replay hit = %d, want 1", got)
	}
	for i := 0; i < 2; i++ {
		if got := mustReplay(t, c, 0, 1); got != "alpha" {
			t.Fatalf("repeated Replay(0, 1) = %q, want %q", got, "alpha")
		}
	}
	stats := c.Stats()
	if stats.Executions != 1 {
		t.Fatalf("Executions after three replay hits = %d, want 1", stats.Executions)
	}
	if stats.Hits != 3 || stats.Misses != 1 {
		t.Fatalf("Hits/Misses = %d/%d, want 3/1", stats.Hits, stats.Misses)
	}
}

func TestReplayReturnsCopyOfReply(t *testing.T) {
	c := newCache(t, 1, 2)
	mustBegin(t, c, 0, 1)
	mustComplete(t, c, 0, 1, "alpha")

	first, hit, err := c.Replay(0, 1)
	if err != nil || !hit || string(first) != "alpha" {
		t.Fatalf("Replay(0, 1) = %q/%v/%v, want %q with a hit", first, hit, err, "alpha")
	}
	first[0] = 'Z'
	if got := mustReplay(t, c, 0, 1); got != "alpha" {
		t.Fatalf("Replay after mutating the returned slice = %q, want the cached %q", got, "alpha")
	}

	view, ok := c.ReplyOf(0, 1)
	if !ok || string(view) != "alpha" {
		t.Fatalf("ReplyOf(0, 1) = %q/%v, want %q", view, ok, "alpha")
	}
	view[0] = 'Y'
	if got := mustReplay(t, c, 0, 1); got != "alpha" {
		t.Fatalf("Replay after mutating the ReplyOf slice = %q, want the cached %q", got, "alpha")
	}
}

func TestFailedCompleteDoesNotCache(t *testing.T) {
	c := newCache(t, 2, 4)
	mustBegin(t, c, 0, 1)
	if err := c.Complete(0, 2, []byte("stale")); !errors.Is(err, impl.ErrBadSequence) {
		t.Fatalf("Complete(0, 2) while sequence 1 runs error = %v, want ErrBadSequence", err)
	}
	if reply, ok := c.ReplyOf(0, 1); ok || reply != nil {
		t.Fatalf("ReplyOf(0, 1) after a failed Complete = %q/%v, want no reply", reply, ok)
	}
	if state := c.SlotState(0); state != impl.SlotRunning {
		t.Fatalf("SlotState(0) after a failed Complete = %q, want %q", state, impl.SlotRunning)
	}
	mustComplete(t, c, 0, 1, "fresh")
	if got := mustReplay(t, c, 0, 1); got != "fresh" {
		t.Fatalf("Replay(0, 1) = %q, want %q", got, "fresh")
	}
	if reply, ok := c.ReplyOf(0, 2); ok || reply != nil {
		t.Fatalf("ReplyOf(0, 2) = %q/%v, want the failed sequence uncached", reply, ok)
	}
}

func TestStaleAndDuplicateBeginRejected(t *testing.T) {
	c := newCache(t, 1, 8)
	for seq := uint32(1); seq <= 3; seq++ {
		mustBegin(t, c, 0, seq)
		mustComplete(t, c, 0, seq, fmt.Sprintf("r%d", seq))
	}
	for _, seq := range []uint32{0, 2, 3} {
		if _, err := c.Begin(0, seq); !errors.Is(err, impl.ErrBadSequence) {
			t.Fatalf("Begin(0, %d) after sequence 3 error = %v, want ErrBadSequence", seq, err)
		}
	}
	if state := c.SlotState(0); state != impl.SlotDone {
		t.Fatalf("SlotState(0) after stale beginnings = %q, want %q", state, impl.SlotDone)
	}
	mustBegin(t, c, 0, 4)
	mustComplete(t, c, 0, 4, "r4")
	if got := mustReplay(t, c, 0, 4); got != "r4" {
		t.Fatalf("Replay(0, 4) = %q, want %q", got, "r4")
	}
}

func TestClearSlotResetsIdleSlot(t *testing.T) {
	c := newCache(t, 2, 4)
	mustBegin(t, c, 0, 1)
	mustComplete(t, c, 0, 1, "a")
	mustBegin(t, c, 0, 2)
	mustComplete(t, c, 0, 2, "b")
	if got := c.HighestSlot(); got != 0 {
		t.Fatalf("HighestSlot = %d, want 0", got)
	}

	if err := c.ClearSlot(0); err != nil {
		t.Fatalf("ClearSlot(0) failed: %v", err)
	}
	if state := c.SlotState(0); state != impl.SlotIdle {
		t.Fatalf("SlotState(0) after ClearSlot = %q, want %q", state, impl.SlotIdle)
	}
	if got := c.HighestSlot(); got != -1 {
		t.Fatalf("HighestSlot after ClearSlot = %d, want -1", got)
	}
	if reply, ok := c.ReplyOf(0, 1); ok || reply != nil {
		t.Fatalf("ReplyOf(0, 1) after ClearSlot = %q/%v, want no reply", reply, ok)
	}
	if reply, ok := c.ReplyOf(0, 2); ok || reply != nil {
		t.Fatalf("ReplyOf(0, 2) after ClearSlot = %q/%v, want no reply", reply, ok)
	}
	mustBegin(t, c, 0, 1)
	mustBegin(t, c, 1, 1)
	if err := c.ClearSlot(1); !errors.Is(err, impl.ErrSlotBusy) {
		t.Fatalf("ClearSlot(1) on a running slot error = %v, want ErrSlotBusy", err)
	}
	if state := c.SlotState(1); state != impl.SlotRunning {
		t.Fatalf("SlotState(1) after a rejected ClearSlot = %q, want %q", state, impl.SlotRunning)
	}
	mustComplete(t, c, 0, 1, "c")
	mustComplete(t, c, 1, 1, "d")
}

func TestHighestSlotAndInFlight(t *testing.T) {
	c := newCache(t, 4, 8)
	if got := c.HighestSlot(); got != -1 {
		t.Fatalf("HighestSlot on a fresh cache = %d, want -1", got)
	}
	if got := c.InFlight(); got != 0 {
		t.Fatalf("InFlight on a fresh cache = %d, want 0", got)
	}

	mustBegin(t, c, 0, 1)
	mustBegin(t, c, 2, 1)
	if got := c.InFlight(); got != 2 {
		t.Fatalf("InFlight with slots 0 and 2 running = %d, want 2", got)
	}
	if got := c.HighestSlot(); got != -1 {
		t.Fatalf("HighestSlot while nothing completed = %d, want -1", got)
	}
	mustComplete(t, c, 0, 1, "a")
	mustComplete(t, c, 2, 1, "b")
	if got := c.InFlight(); got != 0 {
		t.Fatalf("InFlight after both completed = %d, want 0", got)
	}
	if got := c.HighestSlot(); got != 2 {
		t.Fatalf("HighestSlot after slots 0 and 2 completed = %d, want 2", got)
	}
	stats := c.Stats()
	if stats.Slots != 4 || stats.Running != 0 || stats.Done != 2 || stats.Entries != 2 {
		t.Fatalf("Stats = %+v, want 4 slots, 2 done and 2 cached replies", stats)
	}

	mustBegin(t, c, 1, 1)
	if got := c.InFlight(); got != 1 {
		t.Fatalf("InFlight with slot 1 running = %d, want 1", got)
	}
	if got := c.HighestSlot(); got != 2 {
		t.Fatalf("HighestSlot with slot 1 running = %d, want 2", got)
	}
	mustComplete(t, c, 1, 1, "c")
}

func TestConcurrentBeginSingleWinner(t *testing.T) {
	c := newCache(t, 1, 8)
	const workers = 8
	type outcome struct {
		seq   uint32
		token string
		err   error
	}
	outcomes := make([]outcome, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			token, err := c.Begin(0, uint32(i+1))
			outcomes[i] = outcome{seq: uint32(i + 1), token: token, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	successes := 0
	winner := uint32(0)
	for _, out := range outcomes {
		if out.err == nil {
			successes++
			winner = out.seq
			if out.token == "" {
				t.Fatalf("winning Begin(0, %d) returned an empty token", out.seq)
			}
			continue
		}
		if !errors.Is(out.err, impl.ErrSlotBusy) && !errors.Is(out.err, impl.ErrBadSequence) {
			t.Fatalf("Begin(0, %d) error = %v, want ErrSlotBusy or ErrBadSequence", out.seq, out.err)
		}
	}
	if successes != 1 {
		t.Fatalf("%d concurrent Begin calls entered execution, want exactly one", successes)
	}
	if winner != 1 {
		t.Fatalf("winning sequence = %d, want 1", winner)
	}
	if got := c.InFlight(); got != 1 {
		t.Fatalf("InFlight after concurrent beginnings = %d, want 1", got)
	}
	if got := c.Stats().Executions; got != 1 {
		t.Fatalf("Executions after concurrent beginnings = %d, want 1", got)
	}
	mustComplete(t, c, 0, 1, "done")
	if got := c.InFlight(); got != 0 {
		t.Fatalf("InFlight after the winner completed = %d, want 0", got)
	}
}

func TestConcurrentDistinctSlots(t *testing.T) {
	const workers = 8
	c := newCache(t, workers, workers*2)
	tokens := make([]string, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			tokens[i], errs[i] = c.Begin(i, 1)
		}(i)
	}
	close(start)
	wg.Wait()

	seen := make(map[string]bool, workers)
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("Begin(%d, 1) failed: %v", i, errs[i])
		}
		if tokens[i] == "" {
			t.Fatalf("Begin(%d, 1) returned an empty token", i)
		}
		if seen[tokens[i]] {
			t.Fatalf("token %q was issued for two slots", tokens[i])
		}
		seen[tokens[i]] = true
	}
	if got := c.InFlight(); got != workers {
		t.Fatalf("InFlight with %d running slots = %d", workers, got)
	}
	if got := c.Stats().Executions; got != workers {
		t.Fatalf("Executions = %d, want %d", got, workers)
	}
	for i := 0; i < workers; i++ {
		mustComplete(t, c, i, 1, fmt.Sprintf("slot-%d", i))
		if got := mustReplay(t, c, i, 1); got != fmt.Sprintf("slot-%d", i) {
			t.Fatalf("Replay(%d, 1) = %q, want %q", i, got, fmt.Sprintf("slot-%d", i))
		}
	}
	if got := c.InFlight(); got != 0 {
		t.Fatalf("InFlight after all slots completed = %d, want 0", got)
	}
	if got := c.HighestSlot(); got != workers-1 {
		t.Fatalf("HighestSlot = %d, want %d", got, workers-1)
	}
	if got := c.Stats().Entries; got != workers {
		t.Fatalf("Entries = %d, want %d", got, workers)
	}
}

func TestCacheCapacityKeepsRecentReplies(t *testing.T) {
	c := newCache(t, 1, 2)
	for seq := uint32(1); seq <= 3; seq++ {
		mustBegin(t, c, 0, seq)
		mustComplete(t, c, 0, seq, fmt.Sprintf("r%d", seq))
	}
	stats := c.Stats()
	if stats.Entries != 2 {
		t.Fatalf("Entries after three completions with a cache size of 2 = %d, want 2", stats.Entries)
	}
	if stats.Evictions != 1 {
		t.Fatalf("Evictions after three completions with a cache size of 2 = %d, want 1", stats.Evictions)
	}
	if got := mustReplay(t, c, 0, 3); got != "r3" {
		t.Fatalf("Replay(0, 3) = %q, want the newest reply %q", got, "r3")
	}
	if got := mustReplay(t, c, 0, 2); got != "r2" {
		t.Fatalf("Replay(0, 2) = %q, want %q", got, "r2")
	}
	if view, ok := c.ReplyOf(0, 3); !ok || string(view) != "r3" {
		t.Fatalf("ReplyOf(0, 3) = %q/%v, want %q", view, ok, "r3")
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	c := newCache(t, 2, 3)
	mustBegin(t, c, 0, 1)
	mustBegin(t, c, 1, 1)
	mustComplete(t, c, 1, 1, "one")
	mustBegin(t, c, 1, 2)
	mustComplete(t, c, 1, 2, "two")

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newCache(t, 2, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if state := restored.SlotState(0); state != impl.SlotRunning {
		t.Fatalf("restored SlotState(0) = %q, want %q", state, impl.SlotRunning)
	}
	if state := restored.SlotState(1); state != impl.SlotDone {
		t.Fatalf("restored SlotState(1) = %q, want %q", state, impl.SlotDone)
	}
	if got := restored.InFlight(); got != 1 {
		t.Fatalf("restored InFlight = %d, want 1", got)
	}
	if got := mustReplay(t, restored, 1, 1); got != "one" {
		t.Fatalf("restored Replay(1, 1) = %q, want %q", got, "one")
	}
	if got := mustReplay(t, restored, 1, 2); got != "two" {
		t.Fatalf("restored Replay(1, 2) = %q, want %q", got, "two")
	}
	if got := restored.Stats().Executions; got != 3 {
		t.Fatalf("restored Executions = %d, want 3", got)
	}

	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if state := restored.SlotState(0); state != impl.SlotRunning {
		t.Fatalf("SlotState(0) after a rejected Restore = %q, want %q", state, impl.SlotRunning)
	}
	if got := mustReplay(t, restored, 1, 2); got != "two" {
		t.Fatalf("Replay(1, 2) after a rejected Restore = %q, want %q", got, "two")
	}

	if _, err := restored.Begin(0, 2); !errors.Is(err, impl.ErrSlotBusy) {
		t.Fatalf("Begin(0, 2) on a restored running slot error = %v, want ErrSlotBusy", err)
	}
	mustComplete(t, restored, 0, 1, "late")
	if got := mustReplay(t, restored, 0, 1); got != "late" {
		t.Fatalf("Replay(0, 1) after restored Complete = %q, want %q", got, "late")
	}
	mustBegin(t, restored, 0, 2)
	mustBegin(t, restored, 1, 3)
	mustComplete(t, restored, 1, 3, "three")
	if got := mustReplay(t, restored, 1, 3); got != "three" {
		t.Fatalf("Replay(1, 3) = %q, want %q", got, "three")
	}
}
