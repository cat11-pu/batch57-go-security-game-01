package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-06"
)

func newGate(t *testing.T) *impl.ImeCompositionGate {
	t.Helper()
	g := impl.NewImeCompositionGate()
	if g == nil {
		t.Fatal("NewImeCompositionGate returned nil")
	}
	return g
}

func mustBegin(t *testing.T, g *impl.ImeCompositionGate, owner string) int {
	t.Helper()
	id, err := g.Begin(owner)
	if err != nil {
		t.Fatalf("Begin(%q) failed: %v", owner, err)
	}
	if id <= 0 {
		t.Fatalf("Begin(%q) returned composition number %d, want a positive number", owner, id)
	}
	return id
}

func mustAppend(t *testing.T, g *impl.ImeCompositionGate, compID int, text string) {
	t.Helper()
	if err := g.Append(compID, text); err != nil {
		t.Fatalf("Append(%d, %q) failed: %v", compID, text, err)
	}
}

func mustCommit(t *testing.T, g *impl.ImeCompositionGate, compID int) impl.Receipt {
	t.Helper()
	receipt, err := g.Commit(compID)
	if err != nil {
		t.Fatalf("Commit(%d) failed: %v", compID, err)
	}
	if receipt.CompID != compID {
		t.Fatalf("Commit(%d) returned a receipt for composition %d", compID, receipt.CompID)
	}
	return receipt
}

func TestBeginAssignsIncreasingCompositionNumbers(t *testing.T) {
	g := newGate(t)
	first := mustBegin(t, g, "player-1")
	second := mustBegin(t, g, "player-2")
	if first != 1 || second != 2 {
		t.Fatalf("first two composition numbers = %d and %d, want 1 and 2", first, second)
	}
	if next := g.NextID(); next != 3 {
		t.Fatalf("NextID = %d, want 3", next)
	}
	id, ok := g.Pending("player-1")
	if !ok || id != first {
		t.Fatalf("Pending(player-1) = %d/%v, want %d/true", id, ok, first)
	}
	if other, ok := g.Pending("player-9"); ok {
		t.Fatalf("Pending(player-9) = %d/true, want no pending composition", other)
	}
	stats := g.Stats()
	if stats.Live != 2 || stats.Committed != 0 || stats.Landed != 0 {
		t.Fatalf("Stats = %+v, want two live compositions and nothing landed", stats)
	}
}

func TestBeginRejectsBlankOwner(t *testing.T) {
	g := newGate(t)
	if _, err := g.Begin(""); !errors.Is(err, impl.ErrEmptyOwner) {
		t.Fatalf("Begin with a blank owner error = %v, want ErrEmptyOwner", err)
	}
	if next := g.NextID(); next != 1 {
		t.Fatalf("NextID after a rejected Begin = %d, want 1", next)
	}
	if stats := g.Stats(); stats.Live != 0 || stats.Landed != 0 {
		t.Fatalf("Stats after a rejected Begin = %+v, want no compositions", stats)
	}
}

func TestAppendKeepsArrivalOrder(t *testing.T) {
	g := newGate(t)
	id := mustBegin(t, g, "player-1")
	mustAppend(t, g, id, "你")
	mustAppend(t, g, id, "好")
	mustAppend(t, g, id, "，世界")
	buffer, err := g.Buffer(id)
	if err != nil {
		t.Fatalf("Buffer(%d) failed: %v", id, err)
	}
	if buffer != "你好，世界" {
		t.Fatalf("Buffer(%d) = %q, want %q", id, buffer, "你好，世界")
	}
	if pending, ok := g.Pending("player-1"); !ok || pending != id {
		t.Fatalf("Pending(player-1) = %d/%v, want %d/true", pending, ok, id)
	}
}

func TestAppendRejectsUnknownAndFinishedNumbers(t *testing.T) {
	g := newGate(t)
	if err := g.Append(90, "幽灵"); !errors.Is(err, impl.ErrStaleComposition) {
		t.Fatalf("Append on an unknown number error = %v, want ErrStaleComposition", err)
	}
	committed := mustBegin(t, g, "player-1")
	mustAppend(t, g, committed, "已发送")
	mustCommit(t, g, committed)
	if err := g.Append(committed, "追加"); !errors.Is(err, impl.ErrCompositionClosed) {
		t.Fatalf("Append after Commit error = %v, want ErrCompositionClosed", err)
	}
	cancelled := mustBegin(t, g, "player-2")
	if err := g.Cancel(cancelled); err != nil {
		t.Fatalf("Cancel(%d) failed: %v", cancelled, err)
	}
	if err := g.Append(cancelled, "追加"); !errors.Is(err, impl.ErrCompositionClosed) {
		t.Fatalf("Append after Cancel error = %v, want ErrCompositionClosed", err)
	}
}

func TestAppendEmptySegmentLeavesBufferUntouched(t *testing.T) {
	g := newGate(t)
	id := mustBegin(t, g, "player-1")
	mustAppend(t, g, id, "")
	buffer, err := g.Buffer(id)
	if err != nil || buffer != "" {
		t.Fatalf("Buffer(%d) after an empty segment = %q/%v, want an empty buffer", id, buffer, err)
	}
	mustAppend(t, g, id, "帧")
	mustAppend(t, g, id, "")
	buffer, err = g.Buffer(id)
	if err != nil || buffer != "帧" {
		t.Fatalf("Buffer(%d) after empty and non-empty segments = %q/%v, want %q", id, buffer, err, "帧")
	}
	if stats := g.Stats(); stats.Live != 1 || stats.Landed != 0 {
		t.Fatalf("Stats = %+v, want one live composition and nothing landed", stats)
	}
}

func TestCommitLandsOnceAndClearsBuffer(t *testing.T) {
	g := newGate(t)
	id := mustBegin(t, g, "player-1")
	mustAppend(t, g, id, "集合")
	mustAppend(t, g, id, "出发")
	receipt := mustCommit(t, g, id)
	if receipt.Owner != "player-1" || receipt.Text != "集合出发" {
		t.Fatalf("receipt = %+v, want owner player-1 and text %q", receipt, "集合出发")
	}
	if receipt.Seq != 1 {
		t.Fatalf("receipt Seq = %d, want 1 for the first landed text", receipt.Seq)
	}
	buffer, err := g.Buffer(id)
	if err != nil || buffer != "" {
		t.Fatalf("Buffer(%d) after Commit = %q/%v, want an empty buffer", id, buffer, err)
	}
	if pending, ok := g.Pending("player-1"); ok {
		t.Fatalf("Pending(player-1) after Commit = %d/true, want the focus back in the input box", pending)
	}
	stats := g.Stats()
	if stats.Live != 0 || stats.Committed != 1 || stats.Landed != 1 {
		t.Fatalf("Stats after Commit = %+v, want one committed composition and one landed text", stats)
	}
}

func TestRepeatedCommitReturnsTheSameReceipt(t *testing.T) {
	g := newGate(t)
	id := mustBegin(t, g, "player-1")
	mustAppend(t, g, id, "只发一次")
	first := mustCommit(t, g, id)
	second := mustCommit(t, g, id)
	if first != second {
		t.Fatalf("second Commit receipt = %+v, want the original %+v", second, first)
	}
	stats := g.Stats()
	if stats.Landed != 1 || stats.Committed != 1 {
		t.Fatalf("Stats after a repeated Commit = %+v, want the text landed exactly once", stats)
	}
	if len(stats.Receipts) != 1 || stats.Receipts[0] != first {
		t.Fatalf("Stats.Receipts = %+v, want only the original receipt", stats.Receipts)
	}
}

func TestCommitRejectsEmptyComposition(t *testing.T) {
	g := newGate(t)
	id := mustBegin(t, g, "player-1")
	if _, err := g.Commit(id); !errors.Is(err, impl.ErrEmptyComposition) {
		t.Fatalf("Commit on an empty buffer error = %v, want ErrEmptyComposition", err)
	}
	mustAppend(t, g, id, "   ")
	if _, err := g.Commit(id); !errors.Is(err, impl.ErrEmptyComposition) {
		t.Fatalf("Commit on a whitespace buffer error = %v, want ErrEmptyComposition", err)
	}
	if _, ok := g.ReceiptOf(id); ok {
		t.Fatal("a rejected Commit produced a receipt")
	}
	stats := g.Stats()
	if stats.Live != 1 || stats.Committed != 0 || stats.Landed != 0 {
		t.Fatalf("Stats after rejected Commits = %+v, want the composition to stay live", stats)
	}
	mustAppend(t, g, id, "补一句")
	receipt := mustCommit(t, g, id)
	if receipt.CompID != id {
		t.Fatalf("receipt after a later Commit = %+v, want composition %d", receipt, id)
	}
}

func TestCancelClosesCompositionForEveryEntryPoint(t *testing.T) {
	g := newGate(t)
	id := mustBegin(t, g, "player-1")
	mustAppend(t, g, id, "半句话")
	if err := g.Cancel(id); err != nil {
		t.Fatalf("Cancel(%d) failed: %v", id, err)
	}
	if _, err := g.Commit(id); !errors.Is(err, impl.ErrCompositionClosed) {
		t.Fatalf("Commit after Cancel error = %v, want ErrCompositionClosed", err)
	}
	if _, ok := g.ReceiptOf(id); ok {
		t.Fatal("a cancelled composition produced a receipt")
	}
	if pending, ok := g.Pending("player-1"); ok {
		t.Fatalf("Pending(player-1) after Cancel = %d/true, want no pending composition", pending)
	}
	stats := g.Stats()
	if stats.Cancelled != 1 || stats.Live != 0 || stats.Landed != 0 {
		t.Fatalf("Stats after Cancel = %+v, want one cancelled composition and nothing landed", stats)
	}
}

func TestCancelAfterCommitIsRejected(t *testing.T) {
	g := newGate(t)
	id := mustBegin(t, g, "player-1")
	mustAppend(t, g, id, "已经发出")
	mustCommit(t, g, id)
	if err := g.Cancel(id); !errors.Is(err, impl.ErrCompositionClosed) {
		t.Fatalf("Cancel after Commit error = %v, want ErrCompositionClosed", err)
	}
	stats := g.Stats()
	if stats.Committed != 1 || stats.Cancelled != 0 || stats.Landed != 1 {
		t.Fatalf("Stats after a rejected Cancel = %+v, want the committed state unchanged", stats)
	}
}

func TestCommitRejectsUnknownNumber(t *testing.T) {
	g := newGate(t)
	if _, err := g.Commit(41); !errors.Is(err, impl.ErrCompositionUnknown) {
		t.Fatalf("Commit on an unknown number error = %v, want ErrCompositionUnknown", err)
	}
	if _, err := g.Commit(0); !errors.Is(err, impl.ErrCompositionUnknown) {
		t.Fatalf("Commit on zero error = %v, want ErrCompositionUnknown", err)
	}
	if stats := g.Stats(); stats.Landed != 0 || len(stats.Receipts) != 0 {
		t.Fatalf("Stats after rejected Commits = %+v, want nothing landed", stats)
	}
}

func TestPendingFollowsOwnerFocus(t *testing.T) {
	g := newGate(t)
	first := mustBegin(t, g, "player-1")
	second := mustBegin(t, g, "player-2")
	if id, ok := g.Pending("player-1"); !ok || id != first {
		t.Fatalf("Pending(player-1) = %d/%v, want %d/true", id, ok, first)
	}
	if id, ok := g.Pending("player-2"); !ok || id != second {
		t.Fatalf("Pending(player-2) = %d/%v, want %d/true", id, ok, second)
	}
	mustAppend(t, g, first, "发出")
	mustCommit(t, g, first)
	if pending, ok := g.Pending("player-1"); ok {
		t.Fatalf("Pending(player-1) after Commit = %d/true, want the focus released", pending)
	}
	next := mustBegin(t, g, "player-1")
	if next <= second {
		t.Fatalf("new composition number after Commit = %d, want a fresh number above %d", next, second)
	}
	if id, ok := g.Pending("player-1"); !ok || id != next {
		t.Fatalf("Pending(player-1) after a new Begin = %d/%v, want %d/true", id, ok, next)
	}
}

func TestSnapshotRestoreKeepsWatermarkBuffersAndReceipts(t *testing.T) {
	g := newGate(t)
	live := mustBegin(t, g, "player-1")
	mustAppend(t, g, live, "草稿")
	late := mustBegin(t, g, "player-2")
	mustAppend(t, g, late, "后发")
	early := mustBegin(t, g, "player-3")
	mustAppend(t, g, early, "先发")
	mustCommit(t, g, early)
	mustCommit(t, g, late)
	cancelled := mustBegin(t, g, "player-4")
	mustAppend(t, g, cancelled, "撤掉")
	if err := g.Cancel(cancelled); err != nil {
		t.Fatalf("Cancel(%d) failed: %v", cancelled, err)
	}
	stats := g.Stats()
	if len(stats.Receipts) != 2 || stats.Receipts[0].CompID != late || stats.Receipts[1].CompID != early {
		t.Fatalf("Stats.Receipts = %+v, want receipts ordered by number %d then %d", stats.Receipts, late, early)
	}
	watermark := g.NextID()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newGate(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if next := restored.NextID(); next != watermark {
		t.Fatalf("NextID after Restore = %d, want the saved watermark %d", next, watermark)
	}
	buffer, err := restored.Buffer(live)
	if err != nil || buffer != "草稿" {
		t.Fatalf("Buffer(%d) after Restore = %q/%v, want the saved draft", live, buffer, err)
	}
	restoredStats := restored.Stats()
	if restoredStats.Live != 1 || restoredStats.Committed != 2 || restoredStats.Cancelled != 1 || restoredStats.Landed != 2 {
		t.Fatalf("Stats after Restore = %+v, want one live, two committed, one cancelled and two landed", restoredStats)
	}
	if len(restoredStats.Receipts) != 2 || restoredStats.Receipts[0].CompID != late || restoredStats.Receipts[1].CompID != early {
		t.Fatalf("restored receipts = %+v, want the same ascending order", restoredStats.Receipts)
	}
	if err := restored.Cancel(early); !errors.Is(err, impl.ErrCompositionClosed) {
		t.Fatalf("Cancel on a restored committed number error = %v, want ErrCompositionClosed", err)
	}
	if err := restored.Append(cancelled, "复活"); !errors.Is(err, impl.ErrCompositionClosed) {
		t.Fatalf("Append on a restored cancelled number error = %v, want ErrCompositionClosed", err)
	}
	fresh := mustBegin(t, restored, "player-5")
	if fresh != watermark {
		t.Fatalf("Begin after Restore = %d, want the saved watermark %d", fresh, watermark)
	}
	mustAppend(t, restored, live, "补完")
	receipt := mustCommit(t, restored, live)
	if receipt.Text != "草稿补完" {
		t.Fatalf("receipt text after Restore = %q, want %q", receipt.Text, "草稿补完")
	}
	if final := restored.Stats(); final.Landed != 3 {
		t.Fatalf("Landed after the restored Commit = %d, want 3", final.Landed)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	g := newGate(t)
	id := mustBegin(t, g, "player-1")
	mustAppend(t, g, id, "保留")
	watermark := g.NextID()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot"), []byte(`{"version":1}`)} {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", payload, err)
		}
	}
	buffer, err := g.Buffer(id)
	if err != nil || buffer != "保留" {
		t.Fatalf("Buffer(%d) after rejected Restores = %q/%v, want the untouched draft", id, buffer, err)
	}
	if next := g.NextID(); next != watermark {
		t.Fatalf("NextID after rejected Restores = %d, want %d", next, watermark)
	}
	if stats := g.Stats(); stats.Live != 1 || stats.Landed != 0 {
		t.Fatalf("Stats after rejected Restores = %+v, want the live composition untouched", stats)
	}
	if _, ok := g.Pending("player-1"); !ok {
		t.Fatal("Pending lost the live composition after rejected Restores")
	}
}

func TestConcurrentCommitLandsSingleText(t *testing.T) {
	g := newGate(t)
	id := mustBegin(t, g, "player-1")
	mustAppend(t, g, id, "并发一句")

	const workers = 8
	receipts := make([]impl.Receipt, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			<-start
			receipts[slot], errs[slot] = g.Commit(id)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Commit %d error = %v, want the shared receipt", i, errs[i])
		}
		if receipts[i] != receipts[0] {
			t.Fatalf("concurrent Commit %d receipt = %+v, want %+v", i, receipts[i], receipts[0])
		}
	}
	if receipts[0].Text != "并发一句" {
		t.Fatalf("shared receipt text = %q, want %q", receipts[0].Text, "并发一句")
	}
	stats := g.Stats()
	if stats.Landed != 1 || stats.Committed != 1 {
		t.Fatalf("Stats after concurrent Commits = %+v, want the text landed exactly once", stats)
	}
}
