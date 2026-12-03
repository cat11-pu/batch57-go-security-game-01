package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-08"
)

func newRollback(t *testing.T, limit int) *impl.ImeFocusRollback {
	t.Helper()
	r := impl.NewImeFocusRollback(limit)
	if r == nil {
		t.Fatal("NewImeFocusRollback returned nil")
	}
	return r
}

func mustAcquire(t *testing.T, r *impl.ImeFocusRollback, owner string) {
	t.Helper()
	if err := r.Acquire(owner); err != nil {
		t.Fatalf("Acquire(%q) failed: %v", owner, err)
	}
}

func mustAppend(t *testing.T, r *impl.ImeFocusRollback, owner, text string) {
	t.Helper()
	if err := r.Append(owner, text); err != nil {
		t.Fatalf("Append(%q, %q) failed: %v", owner, text, err)
	}
}

func TestAcquireBindsFocusToFirstOwner(t *testing.T) {
	r := newRollback(t, 16)
	mustAcquire(t, r, "p1")
	if got := r.Stats().Focus; got != "p1" {
		t.Fatalf("Stats().Focus after Acquire = %q, want p1", got)
	}
	if err := r.Acquire("p2"); !errors.Is(err, impl.ErrFocusHeld) {
		t.Fatalf("Acquire(p2) while p1 holds the focus error = %v, want ErrFocusHeld", err)
	}
	if err := r.Acquire(""); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("Acquire with a blank owner error = %v, want ErrOwnerUnknown", err)
	}
	if got := r.Stats().Focus; got != "p1" {
		t.Fatalf("Stats().Focus after rejected Acquire = %q, want p1", got)
	}
	comp, err := r.CompositionOf("p1")
	if err != nil {
		t.Fatalf("CompositionOf(p1) failed: %v", err)
	}
	if comp != 1 {
		t.Fatalf("first composition number = %d, want 1", comp)
	}
}

func TestAppendAndReadRequireTheFocusHolder(t *testing.T) {
	r := newRollback(t, 16)
	mustAcquire(t, r, "p1")
	mustAppend(t, r, "p1", "abc")
	text, err := r.Buffer("p1")
	if err != nil {
		t.Fatalf("Buffer(p1) failed: %v", err)
	}
	if text != "abc" {
		t.Fatalf("Buffer(p1) = %q, want abc", text)
	}
	if err := r.Append("p2", "x"); !errors.Is(err, impl.ErrFocusHeld) {
		t.Fatalf("Append from a non-focus owner error = %v, want ErrFocusHeld", err)
	}
	if _, err := r.Buffer("p2"); !errors.Is(err, impl.ErrFocusHeld) {
		t.Fatalf("Buffer for a non-focus owner error = %v, want ErrFocusHeld", err)
	}
	if err := r.Append("", "x"); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("Append with a blank owner error = %v, want ErrOwnerUnknown", err)
	}
	if got := r.Stats().Discarded; got != 0 {
		t.Fatalf("Stats().Discarded after a legal append = %d, want 0", got)
	}
}

func TestOperationsWithoutFocusReportNoFocus(t *testing.T) {
	r := newRollback(t, 16)
	if err := r.Append("p1", "a"); !errors.Is(err, impl.ErrNoFocus) {
		t.Fatalf("Append without any focus error = %v, want ErrNoFocus", err)
	}
	if _, err := r.Buffer("p1"); !errors.Is(err, impl.ErrNoFocus) {
		t.Fatalf("Buffer without any focus error = %v, want ErrNoFocus", err)
	}
	if _, err := r.Commit("p1"); !errors.Is(err, impl.ErrNoFocus) {
		t.Fatalf("Commit for an owner that never held the focus error = %v, want ErrNoFocus", err)
	}
	if err := r.Release("p1"); !errors.Is(err, impl.ErrNoFocus) {
		t.Fatalf("Release without any focus error = %v, want ErrNoFocus", err)
	}
}

func TestReleaseClearsBufferAndVoidsCommit(t *testing.T) {
	r := newRollback(t, 16)
	mustAcquire(t, r, "p1")
	mustAppend(t, r, "p1", "abc")
	if err := r.Release("p1"); err != nil {
		t.Fatalf("Release(p1) failed: %v", err)
	}
	text, err := r.Buffer("p1")
	if !errors.Is(err, impl.ErrNoFocus) {
		t.Fatalf("Buffer(p1) after Release error = %v, want ErrNoFocus", err)
	}
	if text != "" {
		t.Fatalf("Buffer(p1) after Release = %q, want an empty buffer", text)
	}
	if _, err := r.Commit("p1"); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("Commit(p1) after Release error = %v, want ErrCompositionGone", err)
	}
	if _, err := r.FocusOwnerOf(1); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("FocusOwnerOf(1) after Release error = %v, want ErrCompositionGone", err)
	}
	if got := r.Stats().Focus; got != "" {
		t.Fatalf("Stats().Focus after Release = %q, want none", got)
	}
}

func TestReleaseRejectsNonFocusOrUnknownOwner(t *testing.T) {
	r := newRollback(t, 16)
	if err := r.Release(""); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("Release with a blank owner error = %v, want ErrOwnerUnknown", err)
	}
	if err := r.Release("p1"); !errors.Is(err, impl.ErrNoFocus) {
		t.Fatalf("Release without any focus error = %v, want ErrNoFocus", err)
	}
	mustAcquire(t, r, "p1")
	if err := r.Release("p2"); !errors.Is(err, impl.ErrFocusHeld) {
		t.Fatalf("Release by a non-focus owner error = %v, want ErrFocusHeld", err)
	}
	if got := r.Stats().Focus; got != "p1" {
		t.Fatalf("Stats().Focus after a rejected Release = %q, want p1", got)
	}
	if err := r.Release("p1"); err != nil {
		t.Fatalf("Release(p1) failed: %v", err)
	}
}

func TestCommitReturnsBufferAndEndsComposition(t *testing.T) {
	r := newRollback(t, 16)
	mustAcquire(t, r, "p1")
	mustAppend(t, r, "p1", "abc")
	mustAppend(t, r, "p1", "de")
	text, err := r.Commit("p1")
	if err != nil {
		t.Fatalf("Commit(p1) failed: %v", err)
	}
	if text != "abcde" {
		t.Fatalf("Commit(p1) = %q, want abcde", text)
	}
	empty, err := r.Buffer("p1")
	if err != nil {
		t.Fatalf("Buffer(p1) after Commit failed: %v", err)
	}
	if empty != "" {
		t.Fatalf("Buffer(p1) after Commit = %q, want an empty buffer", empty)
	}
	if _, err := r.Commit("p1"); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("second Commit(p1) error = %v, want ErrCompositionGone", err)
	}
	stats := r.Stats()
	if stats.Committed != 5 || stats.Commits != 1 {
		t.Fatalf("Stats after Commit = %+v, want 5 committed characters in 1 commit", stats)
	}
}

func TestInvalidateDropsCompositionAndKeepsFocus(t *testing.T) {
	r := newRollback(t, 16)
	mustAcquire(t, r, "p1")
	mustAppend(t, r, "p1", "hello")
	if dropped := r.Invalidate("p1"); dropped != 5 {
		t.Fatalf("Invalidate(p1) = %d, want 5", dropped)
	}
	text, err := r.Buffer("p1")
	if err != nil {
		t.Fatalf("Buffer(p1) after Invalidate failed: %v", err)
	}
	if text != "" {
		t.Fatalf("Buffer(p1) after Invalidate = %q, want an empty buffer", text)
	}
	if _, err := r.Commit("p1"); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("Commit(p1) after Invalidate error = %v, want ErrCompositionGone", err)
	}
	if _, err := r.CompositionOf("p1"); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("CompositionOf(p1) after Invalidate error = %v, want ErrCompositionGone", err)
	}
	if got := r.Stats().Focus; got != "p1" {
		t.Fatalf("Stats().Focus after Invalidate = %q, want p1", got)
	}
	if dropped := r.Invalidate("p2"); dropped != 0 {
		t.Fatalf("Invalidate(p2) while p1 holds the focus = %d, want 0", dropped)
	}
	mustAcquire(t, r, "p1")
	comp, err := r.CompositionOf("p1")
	if err != nil {
		t.Fatalf("CompositionOf(p1) after re-acquire failed: %v", err)
	}
	if comp != 2 {
		t.Fatalf("composition after re-acquire = %d, want 2", comp)
	}
	mustAppend(t, r, "p1", "x")
	if got, err := r.Buffer("p1"); err != nil || got != "x" {
		t.Fatalf("Buffer(p1) after re-acquire = %q with %v, want x", got, err)
	}
}

func TestAppendOverLimitKeepsNewestCharacters(t *testing.T) {
	r := newRollback(t, 5)
	mustAcquire(t, r, "p1")
	if err := r.Append("p1", "abcdef"); !errors.Is(err, impl.ErrBufferLimit) {
		t.Fatalf("Append over the limit error = %v, want ErrBufferLimit", err)
	}
	text, err := r.Buffer("p1")
	if err != nil {
		t.Fatalf("Buffer(p1) failed: %v", err)
	}
	if text != "bcdef" {
		t.Fatalf("Buffer(p1) after truncation = %q, want bcdef", text)
	}
	if got := r.Stats().Discarded; got != 1 {
		t.Fatalf("Stats().Discarded after truncation = %d, want 1", got)
	}
}

func TestAppendOverLimitCountsCharactersNotBytes(t *testing.T) {
	r := newRollback(t, 3)
	mustAcquire(t, r, "p1")
	if err := r.Append("p1", "你好世界"); !errors.Is(err, impl.ErrBufferLimit) {
		t.Fatalf("Append over the limit error = %v, want ErrBufferLimit", err)
	}
	text, err := r.Buffer("p1")
	if err != nil {
		t.Fatalf("Buffer(p1) failed: %v", err)
	}
	if text != "好世界" {
		t.Fatalf("Buffer(p1) after truncation = %q, want 好世界", text)
	}
	if got := r.Stats().Discarded; got != 1 {
		t.Fatalf("Stats().Discarded after truncation = %d, want 1", got)
	}
}

func TestSetLimitGovernsOnlyLaterAppends(t *testing.T) {
	r := newRollback(t, 10)
	mustAcquire(t, r, "p1")
	mustAppend(t, r, "p1", "abcdefghij")
	if err := r.SetLimit(0); !errors.Is(err, impl.ErrBufferLimit) {
		t.Fatalf("SetLimit(0) error = %v, want ErrBufferLimit", err)
	}
	if err := r.SetLimit(-4); !errors.Is(err, impl.ErrBufferLimit) {
		t.Fatalf("SetLimit(-4) error = %v, want ErrBufferLimit", err)
	}
	if err := r.Append("p1", "k"); !errors.Is(err, impl.ErrBufferLimit) {
		t.Fatalf("Append past the untouched limit error = %v, want ErrBufferLimit", err)
	}
	text, err := r.Buffer("p1")
	if err != nil {
		t.Fatalf("Buffer(p1) failed: %v", err)
	}
	if text != "bcdefghijk" {
		t.Fatalf("Buffer(p1) after the rejected limits = %q, want bcdefghijk", text)
	}
	if err := r.SetLimit(4); err != nil {
		t.Fatalf("SetLimit(4) failed: %v", err)
	}
	if err := r.SetLimit(4); err != nil {
		t.Fatalf("repeated SetLimit(4) failed: %v", err)
	}
	kept, err := r.Buffer("p1")
	if err != nil {
		t.Fatalf("Buffer(p1) after SetLimit failed: %v", err)
	}
	if kept != "bcdefghijk" {
		t.Fatalf("Buffer(p1) after SetLimit = %q, want the untrimmed bcdefghijk", kept)
	}
	if err := r.Append("p1", "xyz"); !errors.Is(err, impl.ErrBufferLimit) {
		t.Fatalf("Append past the new limit error = %v, want ErrBufferLimit", err)
	}
	trimmed, err := r.Buffer("p1")
	if err != nil {
		t.Fatalf("Buffer(p1) after the second truncation failed: %v", err)
	}
	if trimmed != "kxyz" {
		t.Fatalf("Buffer(p1) after the second truncation = %q, want kxyz", trimmed)
	}
}

func TestReleasePathsBehaveIdenticallyForSceneAndPopup(t *testing.T) {
	r := newRollback(t, 16)
	mustAcquire(t, r, "p1")
	mustAppend(t, r, "p1", "abc")
	if err := r.Release("p1"); err != nil {
		t.Fatalf("Release(p1) at the scene switch failed: %v", err)
	}
	if _, err := r.Commit("p1"); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("Commit(p1) after the scene switch error = %v, want ErrCompositionGone", err)
	}
	mustAcquire(t, r, "p1")
	mustAppend(t, r, "p1", "de")
	if err := r.Release("p1"); err != nil {
		t.Fatalf("Release(p1) at the popup steal failed: %v", err)
	}
	if _, err := r.Commit("p1"); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("Commit(p1) after the popup steal error = %v, want ErrCompositionGone", err)
	}
	text, err := r.Buffer("p1")
	if !errors.Is(err, impl.ErrNoFocus) {
		t.Fatalf("Buffer(p1) after both releases error = %v, want ErrNoFocus", err)
	}
	if text != "" {
		t.Fatalf("Buffer(p1) after both releases = %q, want an empty buffer", text)
	}
	if got := r.Stats().Focus; got != "" {
		t.Fatalf("Stats().Focus after both releases = %q, want none", got)
	}
}

func TestCompositionNumbersAreMonotonicAndNotReused(t *testing.T) {
	r := newRollback(t, 16)
	mustAcquire(t, r, "p1")
	first, err := r.CompositionOf("p1")
	if err != nil {
		t.Fatalf("CompositionOf(p1) failed: %v", err)
	}
	if first != 1 {
		t.Fatalf("first composition = %d, want 1", first)
	}
	owner, err := r.FocusOwnerOf(first)
	if err != nil {
		t.Fatalf("FocusOwnerOf(%d) failed: %v", first, err)
	}
	if owner != "p1" {
		t.Fatalf("FocusOwnerOf(%d) = %q, want p1", first, owner)
	}
	if err := r.Release("p1"); err != nil {
		t.Fatalf("Release(p1) failed: %v", err)
	}
	mustAcquire(t, r, "p2")
	second, err := r.CompositionOf("p2")
	if err != nil {
		t.Fatalf("CompositionOf(p2) failed: %v", err)
	}
	if second != 2 {
		t.Fatalf("second composition = %d, want 2", second)
	}
	if _, err := r.FocusOwnerOf(first); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("FocusOwnerOf on a released composition error = %v, want ErrCompositionGone", err)
	}
	if _, err := r.FocusOwnerOf(99); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("FocusOwnerOf on an unknown composition error = %v, want ErrCompositionGone", err)
	}
	if _, err := r.FocusOwnerOf(0); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("FocusOwnerOf(0) error = %v, want ErrCompositionGone", err)
	}
	mustAppend(t, r, "p2", "ab")
	if text, err := r.Commit("p2"); err != nil || text != "ab" {
		t.Fatalf("Commit(p2) = %q with %v, want ab", text, err)
	}
	if _, err := r.FocusOwnerOf(second); !errors.Is(err, impl.ErrCompositionGone) {
		t.Fatalf("FocusOwnerOf on a committed composition error = %v, want ErrCompositionGone", err)
	}
	if got := r.Stats().Compositions; got != 2 {
		t.Fatalf("Stats().Compositions = %d, want 2", got)
	}
}

func TestSnapshotRoundTripKeepsFocusBufferAndComposition(t *testing.T) {
	r := newRollback(t, 7)
	mustAcquire(t, r, "p1")
	mustAppend(t, r, "p1", "abc")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newRollback(t, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stats := restored.Stats()
	if stats.Focus != "p1" {
		t.Fatalf("restored focus = %q, want p1", stats.Focus)
	}
	if stats.Compositions != 1 {
		t.Fatalf("restored compositions = %d, want 1", stats.Compositions)
	}
	if stats.Discarded != 0 || stats.Committed != 0 || stats.Commits != 0 {
		t.Fatalf("restored counters = %+v, want all zero", stats)
	}
	comp, err := restored.CompositionOf("p1")
	if err != nil {
		t.Fatalf("CompositionOf(p1) on the restored state failed: %v", err)
	}
	if comp != 1 {
		t.Fatalf("restored composition = %d, want 1", comp)
	}
	text, err := restored.Buffer("p1")
	if err != nil {
		t.Fatalf("Buffer(p1) on the restored state failed: %v", err)
	}
	if text != "abc" {
		t.Fatalf("restored buffer = %q, want abc", text)
	}
	if got, err := restored.Commit("p1"); err != nil || got != "abc" {
		t.Fatalf("Commit(p1) on the restored state = %q with %v, want abc", got, err)
	}
	if got := restored.Stats().Committed; got != 3 {
		t.Fatalf("restored Committed after Commit = %d, want 3", got)
	}
}

func TestRestoreRejectsMalformedDataWithoutChangingState(t *testing.T) {
	r := newRollback(t, 16)
	mustAcquire(t, r, "p2")
	mustAppend(t, r, "p2", "xy")
	if err := r.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := r.Restore([]byte(`{"limit":-4,"composition":2,"next":1}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of inconsistent data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := r.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of empty data error = %v, want ErrInvalidSnapshot", err)
	}
	stats := r.Stats()
	if stats.Focus != "p2" {
		t.Fatalf("focus after rejected Restores = %q, want p2", stats.Focus)
	}
	comp, err := r.CompositionOf("p2")
	if err != nil {
		t.Fatalf("CompositionOf(p2) after rejected Restores failed: %v", err)
	}
	if comp != 1 {
		t.Fatalf("composition after rejected Restores = %d, want 1", comp)
	}
	text, err := r.Buffer("p2")
	if err != nil {
		t.Fatalf("Buffer(p2) after rejected Restores failed: %v", err)
	}
	if text != "xy" {
		t.Fatalf("buffer after rejected Restores = %q, want xy", text)
	}
}

func TestConcurrentReadersSeeWholeFocusTransition(t *testing.T) {
	r := newRollback(t, 64)
	mustAcquire(t, r, "p1")
	mustAppend(t, r, "p1", "hello")

	type observation struct {
		text string
		err  error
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
				text, err := r.Buffer("p1")
				out <- observation{text: text, err: err}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	if err := r.Release("p1"); err != nil {
		t.Fatalf("Release(p1) during concurrent reads failed: %v", err)
	}
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		switch {
		case obs.err == nil && obs.text == "hello":
		case errors.Is(obs.err, impl.ErrNoFocus) && obs.text == "":
		default:
			t.Fatalf("observed a half-released buffer %q with error %v", obs.text, obs.err)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d buffers, want %d", seen, readers*loops)
	}
}
