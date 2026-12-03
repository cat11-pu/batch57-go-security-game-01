package task

import (
	"errors"
	"strconv"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-02"
)

func newRollWindow(t *testing.T, cfg impl.Config) *impl.SubtitleRollWindow {
	t.Helper()
	w := impl.NewSubtitleRollWindow(cfg)
	if w == nil {
		t.Fatal("NewSubtitleRollWindow returned nil")
	}
	return w
}

func mustAddLine(t *testing.T, w *impl.SubtitleRollWindow, cue impl.Cue) {
	t.Helper()
	if err := w.AddLine(cue); err != nil {
		t.Fatalf("AddLine(%q) failed: %v", cue.LineID, err)
	}
}

func mustTick(t *testing.T, w *impl.SubtitleRollWindow, n int) []impl.Line {
	t.Helper()
	lines, err := w.Tick(n)
	if err != nil {
		t.Fatalf("Tick(%d) failed: %v", n, err)
	}
	return lines
}

func mustPromote(t *testing.T, w *impl.SubtitleRollWindow) impl.Display {
	t.Helper()
	display, ok := w.Promote()
	if !ok {
		t.Fatal("Promote returned no line")
	}
	return display
}

func pendingIDs(w *impl.SubtitleRollWindow) []string {
	views := w.Pending()
	ids := make([]string, len(views))
	for i, view := range views {
		ids[i] = view.LineID
	}
	return ids
}

func sameIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestAddLineRejectsDuplicateAndUnknownLine(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 6, Rows: 2, PendingLimit: 3, FadeFrames: 2, HoldFrames: 2})
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcd"})
	if err := w.AddLine(impl.Cue{LineID: "a", Text: "other"}); !errors.Is(err, impl.ErrLineDuplicate) {
		t.Fatalf("duplicate AddLine error = %v, want ErrLineDuplicate", err)
	}
	if err := w.Cut("missing"); !errors.Is(err, impl.ErrLineNotFound) {
		t.Fatalf("Cut(unknown) error = %v, want ErrLineNotFound", err)
	}
	if _, ok := w.Remaining("missing"); ok {
		t.Fatal("Remaining(unknown) reported an existing line")
	}
	mustTick(t, w, 6)
	if err := w.AddLine(impl.Cue{LineID: "a", Text: "abcd"}); !errors.Is(err, impl.ErrLineDuplicate) {
		t.Fatalf("AddLine after a natural finish error = %v, want ErrLineDuplicate", err)
	}
}

func TestWordRateAndWindowConfigValidation(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 6, Rows: 2, PendingLimit: 2, FadeFrames: 1, HoldFrames: 1})
	if err := w.SetWordRate(0); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("SetWordRate(0) error = %v, want ErrInvalidRate", err)
	}
	if err := w.SetWordRate(-3); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("SetWordRate(-3) error = %v, want ErrInvalidRate", err)
	}
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcdef"})
	if left, ok := w.Remaining("a"); !ok || left != 6 {
		t.Fatalf("Remaining(a) at rate 1 = %d/%v, want 6/true", left, ok)
	}
	if err := w.SetWordRate(2); err != nil {
		t.Fatalf("SetWordRate(2) failed: %v", err)
	}
	if left, ok := w.Remaining("a"); !ok || left != 3 {
		t.Fatalf("Remaining(a) at rate 2 = %d/%v, want 3/true", left, ok)
	}

	zeroWidth := newRollWindow(t, impl.Config{Width: 0, Rows: 2, PendingLimit: 1})
	if err := zeroWidth.AddLine(impl.Cue{LineID: "x", Text: "ab"}); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("AddLine on a zero width window error = %v, want ErrInvalidWindow", err)
	}
	if _, err := zeroWidth.Tick(1); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("Tick on a zero width window error = %v, want ErrInvalidWindow", err)
	}
	badRows := newRollWindow(t, impl.Config{Width: 4, Rows: -1, PendingLimit: 1})
	if err := badRows.AddLine(impl.Cue{LineID: "y", Text: "ab"}); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("AddLine on a negative row window error = %v, want ErrInvalidWindow", err)
	}
}

func TestFirstLineStartsWhenWindowIsIdle(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 6, Rows: 2, PendingLimit: 3, FadeFrames: 1, HoldFrames: 3})
	if err := w.SetWordRate(2); err != nil {
		t.Fatalf("SetWordRate(2) failed: %v", err)
	}
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcdef"})
	if stats := w.Stats(); stats.Displayed != 1 || stats.Waiting != 0 || stats.Frame != 0 {
		t.Fatalf("Stats after the first AddLine = %+v, want one displayed line", stats)
	}
	if views := w.Pending(); len(views) != 0 {
		t.Fatalf("Pending after the first AddLine = %+v, want empty", views)
	}
	if _, ok := w.Promote(); ok {
		t.Fatal("Promote returned a line while the window was displaying")
	}
	if left, ok := w.Remaining("a"); !ok || left != 3 {
		t.Fatalf("Remaining(a) = %d/%v, want 3/true", left, ok)
	}
	mustTick(t, w, 1)
	if left, ok := w.Remaining("a"); !ok || left != 2 {
		t.Fatalf("Remaining(a) after one frame = %d/%v, want 2/true", left, ok)
	}
	mustAddLine(t, w, impl.Cue{LineID: "b", Text: "xy"})
	if stats := w.Stats(); stats.Displayed != 1 || stats.Waiting != 1 {
		t.Fatalf("Stats after the second AddLine = %+v, want one displayed and one waiting", stats)
	}
	if limit := w.PendingLimit(); limit != 3 {
		t.Fatalf("PendingLimit = %d, want 3", limit)
	}
}

func TestCutBelowReadableMinimumIsForbidden(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 6, Rows: 2, PendingLimit: 3, FadeFrames: 2, HoldFrames: 3})
	if err := w.SetWordRate(2); err != nil {
		t.Fatalf("SetWordRate(2) failed: %v", err)
	}
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcdef"})
	mustTick(t, w, 1)
	if err := w.Cut("a"); !errors.Is(err, impl.ErrCutForbidden) {
		t.Fatalf("Cut below the readable minimum error = %v, want ErrCutForbidden", err)
	}
	if stats := w.Stats(); stats.Displayed != 1 || stats.Fading != 0 || stats.Cut != 0 {
		t.Fatalf("Stats after the rejected Cut = %+v, want the line still displayed", stats)
	}
	mustAddLine(t, w, impl.Cue{LineID: "b", Text: "uvwxyz", Priority: 2})
	if got := pendingIDs(w); !sameIDs(got, []string{"b"}) {
		t.Fatalf("Pending after the new line arrived = %v, want [b]", got)
	}
	if err := w.Cut("a"); !errors.Is(err, impl.ErrCutForbidden) {
		t.Fatalf("second Cut below the minimum error = %v, want ErrCutForbidden", err)
	}
	mustTick(t, w, 2)
	if err := w.Cut("a"); err != nil {
		t.Fatalf("Cut after the readable minimum failed: %v", err)
	}
	if stats := w.Stats(); stats.Fading != 1 || stats.Cut != 0 {
		t.Fatalf("Stats after the allowed Cut = %+v, want one fading line", stats)
	}
}

func TestCutAfterMinimumFadesAndBlocksPromotion(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 16, Rows: 2, PendingLimit: 3, FadeFrames: 3, HoldFrames: 4})
	if err := w.SetWordRate(2); err != nil {
		t.Fatalf("SetWordRate(2) failed: %v", err)
	}
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcdef"})
	mustTick(t, w, 3)
	if err := w.Cut("a"); err != nil {
		t.Fatalf("Cut(a) after the readable minimum failed: %v", err)
	}
	if stats := w.Stats(); stats.Displayed != 0 || stats.Fading != 1 || stats.Cut != 0 {
		t.Fatalf("Stats right after Cut = %+v, want one fading line", stats)
	}
	mustAddLine(t, w, impl.Cue{LineID: "b", Text: "uv", Priority: 1})
	mustAddLine(t, w, impl.Cue{LineID: "c", Text: "uv", Priority: 5})
	if _, ok := w.Promote(); ok {
		t.Fatal("Promote returned a line while the cut line was fading")
	}
	if got := pendingIDs(w); !sameIDs(got, []string{"c", "b"}) {
		t.Fatalf("Pending during the fade = %v, want [c b]", got)
	}
	if lines := mustTick(t, w, 2); len(lines) != 0 {
		t.Fatalf("Tick(2) during the fade returned %+v, want no completed line", lines)
	}
	if stats := w.Stats(); stats.Fading != 1 || stats.Cut != 0 {
		t.Fatalf("Stats in the middle of the fade = %+v, want the fade still running", stats)
	}
	lines := mustTick(t, w, 1)
	if len(lines) != 1 || lines[0].LineID != "a" || lines[0].State != impl.StateCut {
		t.Fatalf("Tick closing the fade returned %+v, want a as cut", lines)
	}
	if stats := w.Stats(); stats.Cut != 1 || stats.Fading != 0 || stats.Displayed != 0 {
		t.Fatalf("Stats after the fade = %+v, want one cut line and an idle window", stats)
	}
	display := mustPromote(t, w)
	if display.LineID != "c" {
		t.Fatalf("Promote after the fade showed %q, want c by priority", display.LineID)
	}
}

func TestCutLineNeverReturnsToDisplay(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 16, Rows: 2, PendingLimit: 4, FadeFrames: 1, HoldFrames: 4})
	if err := w.SetWordRate(2); err != nil {
		t.Fatalf("SetWordRate(2) failed: %v", err)
	}
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcdef"})
	mustTick(t, w, 3)
	if err := w.Cut("a"); err != nil {
		t.Fatalf("Cut(a) failed: %v", err)
	}
	mustAddLine(t, w, impl.Cue{LineID: "b", Text: "xy"})
	lines := mustTick(t, w, 1)
	if len(lines) != 1 || lines[0].LineID != "a" || lines[0].State != impl.StateCut {
		t.Fatalf("Tick closing the fade returned %+v, want a as cut", lines)
	}
	if stats := w.Stats(); stats.Cut != 1 || stats.Fading != 0 {
		t.Fatalf("Stats after the fade = %+v, want one cut line and no fading", stats)
	}
	display := mustPromote(t, w)
	if display.LineID != "b" {
		t.Fatalf("Promote showed %q, want b after a was cut", display.LineID)
	}
	mustTick(t, w, 5)
	if _, ok := w.Promote(); ok {
		t.Fatal("Promote returned a line when the waiting sequence was empty")
	}
	if err := w.AddLine(impl.Cue{LineID: "a", Text: "abcdef"}); !errors.Is(err, impl.ErrLineDuplicate) {
		t.Fatalf("AddLine of a cut line error = %v, want ErrLineDuplicate", err)
	}
	if views := w.Pending(); len(views) != 0 {
		t.Fatalf("Pending after the cut line was resubmitted = %+v, want empty", views)
	}
	if stats := w.Stats(); stats.Cut != 1 || stats.Completed != 1 {
		t.Fatalf("Stats = %+v, want one cut and one completed line", stats)
	}
}

func TestPendingOrderUsesPriorityThenArrival(t *testing.T) {
	cfg := impl.Config{Width: 16, Rows: 2, PendingLimit: 8, FadeFrames: 1, HoldFrames: 10}
	w := newRollWindow(t, cfg)
	mustAddLine(t, w, impl.Cue{LineID: "onair", Text: "aaaaaaaaaa"})
	mustAddLine(t, w, impl.Cue{LineID: "p3", Text: "ab", Priority: 3})
	mustAddLine(t, w, impl.Cue{LineID: "p9", Text: "ab", Priority: 9})
	mustAddLine(t, w, impl.Cue{LineID: "p4a", Text: "ab", Priority: 4})
	mustAddLine(t, w, impl.Cue{LineID: "p5", Text: "ab", Priority: 5})
	mustAddLine(t, w, impl.Cue{LineID: "p4b", Text: "ab", Priority: 4})
	want := []string{"p9", "p5", "p4a", "p4b", "p3"}
	if got := pendingIDs(w); !sameIDs(got, want) {
		t.Fatalf("Pending order = %v, want %v", got, want)
	}
	views := w.Pending()
	for i := 1; i < len(views); i++ {
		if views[i].Priority == views[i-1].Priority && views[i].Arrival < views[i-1].Arrival {
			t.Fatalf("equal priority entries out of arrival order: %+v then %+v", views[i-1], views[i])
		}
	}

	again := newRollWindow(t, cfg)
	mustAddLine(t, again, impl.Cue{LineID: "onair", Text: "aaaaaaaaaa"})
	mustAddLine(t, again, impl.Cue{LineID: "p3", Text: "ab", Priority: 3})
	mustAddLine(t, again, impl.Cue{LineID: "p9", Text: "ab", Priority: 9})
	mustAddLine(t, again, impl.Cue{LineID: "p4a", Text: "ab", Priority: 4})
	mustAddLine(t, again, impl.Cue{LineID: "p5", Text: "ab", Priority: 5})
	mustAddLine(t, again, impl.Cue{LineID: "p4b", Text: "ab", Priority: 4})
	if got := pendingIDs(again); !sameIDs(got, want) {
		t.Fatalf("repeated input pending order = %v, want %v", got, want)
	}
}

func TestPendingOverflowReplacesLowestNormalLine(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 16, Rows: 2, PendingLimit: 2, FadeFrames: 1, HoldFrames: 10})
	mustAddLine(t, w, impl.Cue{LineID: "onair", Text: "aaaaaaaaaa"})
	mustAddLine(t, w, impl.Cue{LineID: "x", Text: "ab", Priority: 2})
	mustAddLine(t, w, impl.Cue{LineID: "y", Text: "ab", Priority: 6})
	mustAddLine(t, w, impl.Cue{LineID: "z", Text: "ab", Priority: 4})
	if got := pendingIDs(w); !sameIDs(got, []string{"y", "z"}) {
		t.Fatalf("Pending after the replacement = %v, want [y z]", got)
	}
	dropped := w.Dropped()
	if len(dropped) != 1 || dropped[0].LineID != "x" || dropped[0].State != impl.StateDropped || dropped[0].Reason != impl.DropReasonReplaced {
		t.Fatalf("Dropped after the replacement = %+v, want x with DropReasonReplaced", dropped)
	}
	if err := w.AddLine(impl.Cue{LineID: "w", Text: "ab", Priority: 1}); !errors.Is(err, impl.ErrPendingFull) {
		t.Fatalf("AddLine of a lower priority line error = %v, want ErrPendingFull", err)
	}
	if got := pendingIDs(w); !sameIDs(got, []string{"y", "z"}) {
		t.Fatalf("Pending after the rejection = %v, want [y z]", got)
	}
	dropped = w.Dropped()
	if len(dropped) != 2 || dropped[1].LineID != "w" || dropped[1].Reason != impl.DropReasonNoRoom {
		t.Fatalf("Dropped after the rejection = %+v, want w with DropReasonNoRoom", dropped)
	}
	if stats := w.Stats(); stats.Waiting != 2 || stats.Dropped != 2 {
		t.Fatalf("Stats = %+v, want two waiting and two dropped", stats)
	}
}

func TestFullPendingKeepsForcedEntriesProtected(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 16, Rows: 2, PendingLimit: 2, FadeFrames: 1, HoldFrames: 10})
	mustAddLine(t, w, impl.Cue{LineID: "onair", Text: "aaaaaaaaaa"})
	mustAddLine(t, w, impl.Cue{LineID: "f1", Text: "ab", Priority: 1, Forced: true})
	mustAddLine(t, w, impl.Cue{LineID: "f2", Text: "ab", Priority: 2, Forced: true})
	if err := w.AddLine(impl.Cue{LineID: "n", Text: "ab", Priority: 9}); !errors.Is(err, impl.ErrPendingFull) {
		t.Fatalf("AddLine of a normal line against protected entries error = %v, want ErrPendingFull", err)
	}
	views := w.Pending()
	if len(views) != 2 || views[0].LineID != "f2" || views[1].LineID != "f1" {
		t.Fatalf("Pending after the rejected normal line = %+v, want f2 then f1", views)
	}
	if !views[0].Forced || !views[1].Forced {
		t.Fatalf("Pending lost the forced protection = %+v", views)
	}
	dropped := w.Dropped()
	if len(dropped) != 1 || dropped[0].LineID != "n" || dropped[0].Reason != impl.DropReasonNoRoom {
		t.Fatalf("Dropped = %+v, want n with DropReasonNoRoom", dropped)
	}
}

func TestPromoteMovesBestWaitingLineOnlyWhenIdle(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 16, Rows: 2, PendingLimit: 4, FadeFrames: 1, HoldFrames: 1})
	if err := w.SetWordRate(2); err != nil {
		t.Fatalf("SetWordRate(2) failed: %v", err)
	}
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcd"})
	mustAddLine(t, w, impl.Cue{LineID: "b", Text: "abcd", Priority: 3})
	mustAddLine(t, w, impl.Cue{LineID: "c", Text: "abcd", Priority: 5})
	if _, ok := w.Promote(); ok {
		t.Fatal("Promote returned a line while a was displaying")
	}
	lines := mustTick(t, w, 3)
	if len(lines) != 1 || lines[0].LineID != "a" || lines[0].State != impl.StateFinished {
		t.Fatalf("Tick(3) completed lines = %+v, want a finished", lines)
	}
	display := mustPromote(t, w)
	if display.LineID != "c" || display.Priority != 5 || display.Revealed != 0 {
		t.Fatalf("Promote display = %+v, want c at priority 5 with nothing revealed", display)
	}
	if _, ok := w.Promote(); ok {
		t.Fatal("Promote returned a second line while c was displaying")
	}
	mustTick(t, w, 3)
	display = mustPromote(t, w)
	if display.LineID != "b" {
		t.Fatalf("second Promote showed %q, want b", display.LineID)
	}
	mustTick(t, w, 3)
	if _, ok := w.Promote(); ok {
		t.Fatal("Promote returned a line after the waiting sequence was drained")
	}
}

func TestWindowWrapResetsPageRows(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 4, Rows: 1, PendingLimit: 2, FadeFrames: 1, HoldFrames: 1})
	if err := w.SetWordRate(2); err != nil {
		t.Fatalf("SetWordRate(2) failed: %v", err)
	}
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcdefgh"})
	if lines := mustTick(t, w, 2); len(lines) != 0 {
		t.Fatalf("Tick(2) completed %+v before the line was readable", lines)
	}
	stats := w.Stats()
	if stats.Page != 1 || stats.Cursor != 0 || stats.RowsUsed != 1 {
		t.Fatalf("Stats after the first wrap = %+v, want page 1, cursor 0 and one row in use", stats)
	}
	lines := mustTick(t, w, 3)
	if len(lines) != 1 || lines[0].LineID != "a" {
		t.Fatalf("Tick(3) completed lines = %+v, want a", lines)
	}
	stats = w.Stats()
	if stats.Page != 2 || stats.Cursor != 2 || stats.RowsUsed != 0 || stats.Completed != 1 {
		t.Fatalf("Stats after the line ended = %+v, want page 2, cursor 2 and no row left over", stats)
	}
	if views := w.Pending(); len(views) != 0 {
		t.Fatalf("Pending after the page wrapped = %+v, want empty", views)
	}
}

func TestSnapshotRestoreKeepsCursorPendingAndCutMarks(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 6, Rows: 2, PendingLimit: 3, FadeFrames: 2, HoldFrames: 5})
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abc"})
	mustAddLine(t, w, impl.Cue{LineID: "b", Text: "b", Priority: 1})
	mustAddLine(t, w, impl.Cue{LineID: "c", Text: "c", Priority: 5})
	mustTick(t, w, 3)
	if err := w.Cut("a"); err != nil {
		t.Fatalf("Cut(a) failed: %v", err)
	}
	mustTick(t, w, 2)
	before := w.Stats()
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newRollWindow(t, impl.Config{Width: 1, Rows: 1, PendingLimit: 1, FadeFrames: 1, HoldFrames: 1})
	if err := restored.Restore([]byte("{broken")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := restored.Stats()
	if after != before {
		t.Fatalf("restored Stats = %+v, want %+v", after, before)
	}
	if limit := restored.PendingLimit(); limit != 3 {
		t.Fatalf("restored PendingLimit = %d, want 3", limit)
	}
	if got := pendingIDs(restored); !sameIDs(got, []string{"c", "b"}) {
		t.Fatalf("restored Pending = %v, want [c b]", got)
	}
	if err := restored.AddLine(impl.Cue{LineID: "a", Text: "abc"}); !errors.Is(err, impl.ErrLineDuplicate) {
		t.Fatalf("AddLine of the cut line after Restore error = %v, want ErrLineDuplicate", err)
	}
	display := mustPromote(t, restored)
	if display.LineID != "c" {
		t.Fatalf("Promote after Restore showed %q, want c", display.LineID)
	}
}

func TestRestoreRejectsCorruptSnapshotWithoutChanges(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 8, Rows: 2, PendingLimit: 2, FadeFrames: 1, HoldFrames: 5})
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcd"})
	mustAddLine(t, w, impl.Cue{LineID: "b", Text: "ab", Priority: 1})
	before := w.Stats()
	beforePending := pendingIDs(w)
	if err := w.Restore([]byte("not a snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of garbage error = %v, want ErrInvalidSnapshot", err)
	}
	if err := w.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a wrong version error = %v, want ErrInvalidSnapshot", err)
	}
	if after := w.Stats(); after != before {
		t.Fatalf("Stats after rejected Restore = %+v, want %+v", after, before)
	}
	if got := pendingIDs(w); !sameIDs(got, beforePending) {
		t.Fatalf("Pending after rejected Restore = %v, want %v", got, beforePending)
	}
	mustAddLine(t, w, impl.Cue{LineID: "c", Text: "xy"})
	if stats := w.Stats(); stats.Waiting != 2 {
		t.Fatalf("Stats after a later AddLine = %+v, want two waiting lines", stats)
	}
}

func TestResetClearsWindowPendingAndCutMarks(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 8, Rows: 2, PendingLimit: 3, FadeFrames: 1, HoldFrames: 4})
	if err := w.SetWordRate(2); err != nil {
		t.Fatalf("SetWordRate(2) failed: %v", err)
	}
	mustAddLine(t, w, impl.Cue{LineID: "a", Text: "abcd"})
	mustTick(t, w, 2)
	if err := w.Cut("a"); err != nil {
		t.Fatalf("Cut(a) failed: %v", err)
	}
	mustTick(t, w, 1)
	if stats := w.Stats(); stats.Cut != 1 {
		t.Fatalf("Stats before Reset = %+v, want one cut line", stats)
	}
	mustAddLine(t, w, impl.Cue{LineID: "b", Text: "wxyz"})
	if err := w.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if stats := w.Stats(); stats != (impl.WindowStats{}) {
		t.Fatalf("Stats after Reset = %+v, want a zero window", stats)
	}
	if views := w.Pending(); len(views) != 0 {
		t.Fatalf("Pending after Reset = %+v, want empty", views)
	}
	if err := w.AddLine(impl.Cue{LineID: "a", Text: "ab"}); err != nil {
		t.Fatalf("AddLine of a formerly cut line after Reset failed: %v", err)
	}
	if stats := w.Stats(); stats.Displayed != 1 {
		t.Fatalf("Stats after AddLine following Reset = %+v, want one displayed line", stats)
	}
}

func TestConcurrentAddLineKeepsPendingConsistent(t *testing.T) {
	w := newRollWindow(t, impl.Config{Width: 8, Rows: 2, PendingLimit: 64, FadeFrames: 1, HoldFrames: 10})
	const workers = 4
	const perWorker = 10
	var wg sync.WaitGroup
	start := make(chan struct{})
	errCh := make(chan error, workers*perWorker)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for j := 0; j < perWorker; j++ {
				id := "w" + strconv.Itoa(worker) + "-" + strconv.Itoa(j)
				if err := w.AddLine(impl.Cue{LineID: id, Text: "ab", Priority: worker}); err != nil {
					errCh <- err
				}
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent AddLine failed: %v", err)
	}
	stats := w.Stats()
	if stats.Displayed != 1 || stats.Waiting != workers*perWorker-1 {
		t.Fatalf("Stats after the concurrent adds = %+v, want one displayed and %d waiting", stats, workers*perWorker-1)
	}
	views := w.Pending()
	if len(views) != workers*perWorker-1 {
		t.Fatalf("Pending holds %d entries, want %d", len(views), workers*perWorker-1)
	}
	seen := make(map[string]bool, len(views))
	for i, view := range views {
		if seen[view.LineID] {
			t.Fatalf("Pending returned the duplicate entry %q", view.LineID)
		}
		seen[view.LineID] = true
		if i == 0 {
			continue
		}
		if views[i-1].Priority < view.Priority {
			t.Fatalf("Pending out of priority order: %+v then %+v", views[i-1], view)
		}
		if views[i-1].Priority == view.Priority && views[i-1].Arrival > view.Arrival {
			t.Fatalf("Pending out of arrival order: %+v then %+v", views[i-1], view)
		}
	}
}
