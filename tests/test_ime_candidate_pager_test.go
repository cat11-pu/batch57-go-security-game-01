package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-game-other-07"
)

func newPager(t *testing.T, maxCandidates, pageSize int) *impl.ImeCandidatePager {
	t.Helper()
	p := impl.NewImeCandidatePager(maxCandidates, pageSize)
	if p == nil {
		t.Fatal("NewImeCandidatePager returned nil")
	}
	return p
}

func mustLoad(t *testing.T, p *impl.ImeCandidatePager, compID string, candidates []string) {
	t.Helper()
	if err := p.Load(compID, candidates); err != nil {
		t.Fatalf("Load(%q, %v) failed: %v", compID, candidates, err)
	}
}

func mustCurrent(t *testing.T, p *impl.ImeCandidatePager) impl.Page {
	t.Helper()
	page, err := p.Current()
	if err != nil {
		t.Fatalf("Current() failed: %v", err)
	}
	return page
}

func TestNewPagerStartsEmpty(t *testing.T) {
	p := newPager(t, 6, 3)
	if got := p.Cursor(); got != -1 {
		t.Fatalf("Cursor() on a fresh pager = %d, want -1", got)
	}
	if got := p.Total(); got != 0 {
		t.Fatalf("Total() on a fresh pager = %d, want 0", got)
	}
	stats := p.Stats()
	if stats.Total != 0 || stats.PageSize != 3 || stats.Page != 0 || stats.Pages != 0 {
		t.Fatalf("Stats() on a fresh pager = %+v, want no candidates at page size 3", stats)
	}
	if stats.Flips != 0 || stats.Clamps != 0 {
		t.Fatalf("Stats() counters on a fresh pager = %+v, want no page turns", stats)
	}
}

func TestLoadRejectsEmptyInputsAndUnknownComposition(t *testing.T) {
	p := newPager(t, 8, 2)
	if err := p.Load("", []string{"alpha"}); !errors.Is(err, impl.ErrCandidateEmpty) {
		t.Fatalf("Load with a blank composition = %v, want ErrCandidateEmpty", err)
	}
	if err := p.Load("comp-1", nil); !errors.Is(err, impl.ErrCandidateEmpty) {
		t.Fatalf("Load with no candidates = %v, want ErrCandidateEmpty", err)
	}
	if err := p.Load("comp-1", []string{}); !errors.Is(err, impl.ErrCandidateEmpty) {
		t.Fatalf("Load with an empty sequence = %v, want ErrCandidateEmpty", err)
	}
	if _, err := p.Next(); !errors.Is(err, impl.ErrCompositionUnknown) {
		t.Fatalf("Next before Load = %v, want ErrCompositionUnknown", err)
	}
	if _, err := p.Prev(); !errors.Is(err, impl.ErrCompositionUnknown) {
		t.Fatalf("Prev before Load = %v, want ErrCompositionUnknown", err)
	}
	if _, err := p.Current(); !errors.Is(err, impl.ErrCompositionUnknown) {
		t.Fatalf("Current before Load = %v, want ErrCompositionUnknown", err)
	}
	if _, err := p.Select(0); !errors.Is(err, impl.ErrCompositionUnknown) {
		t.Fatalf("Select before Load = %v, want ErrCompositionUnknown", err)
	}
	if err := p.Remove(0); !errors.Is(err, impl.ErrCompositionUnknown) {
		t.Fatalf("Remove before Load = %v, want ErrCompositionUnknown", err)
	}
	if err := p.PageSize(3); !errors.Is(err, impl.ErrCompositionUnknown) {
		t.Fatalf("PageSize before Load = %v, want ErrCompositionUnknown", err)
	}
}

func TestLoadBindsCompositionAndReloadResetsCursor(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma"})
	if got := p.Total(); got != 3 {
		t.Fatalf("Total() after Load = %d, want 3", got)
	}
	if got := p.Cursor(); got != 0 {
		t.Fatalf("Cursor() after Load = %d, want 0", got)
	}
	page := mustCurrent(t, p)
	if page.CompID != "comp-1" || page.Number != 1 || page.Pages != 2 || page.Start != 0 || page.Offset != 0 {
		t.Fatalf("Current() after Load = %+v, want the first page of two starting at 0", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"alpha", "beta"}) {
		t.Fatalf("Current() entries after Load = %v, want [alpha beta]", page.Entries)
	}

	mustLoad(t, p, "comp-1", []string{"delta", "epsilon"})
	if got := p.Total(); got != 2 {
		t.Fatalf("Total() after reloading comp-1 = %d, want 2", got)
	}
	if got := p.Cursor(); got != 0 {
		t.Fatalf("Cursor() after reloading comp-1 = %d, want 0", got)
	}
	page = mustCurrent(t, p)
	if page.Number != 1 || page.Pages != 1 || page.Start != 0 {
		t.Fatalf("Current() after reloading comp-1 = %+v, want the single first page", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"delta", "epsilon"}) {
		t.Fatalf("Current() entries after reloading comp-1 = %v, want [delta epsilon]", page.Entries)
	}
}

func TestLoadEnforcesCandidateLimit(t *testing.T) {
	p := newPager(t, 3, 2)
	err := p.Load("comp-1", []string{"alpha", "beta", "gamma", "delta"})
	if !errors.Is(err, impl.ErrCandidateLimit) {
		t.Fatalf("Load over the candidate limit = %v, want ErrCandidateLimit", err)
	}
	if got := p.Total(); got != 0 {
		t.Fatalf("Total() after a rejected Load = %d, want 0", got)
	}
	if _, err := p.Next(); !errors.Is(err, impl.ErrCompositionUnknown) {
		t.Fatalf("Next after a rejected Load = %v, want ErrCompositionUnknown", err)
	}

	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma"})
	err = p.Load("comp-1", []string{"one", "two", "three", "four"})
	if !errors.Is(err, impl.ErrCandidateLimit) {
		t.Fatalf("Reload over the candidate limit = %v, want ErrCandidateLimit", err)
	}
	if got := p.Total(); got != 3 {
		t.Fatalf("Total() after a rejected reload = %d, want the previous 3 candidates", got)
	}
	page := mustCurrent(t, p)
	if !reflect.DeepEqual(page.Entries, []string{"alpha", "beta"}) {
		t.Fatalf("Current() entries after a rejected reload = %v, want the previous sequence", page.Entries)
	}
}

func TestPageSizeRejectsInvalidValues(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma", "delta"})
	before := p.Stats()
	for _, size := range []int{0, -1, -7} {
		if err := p.PageSize(size); !errors.Is(err, impl.ErrPageSizeInvalid) {
			t.Fatalf("PageSize(%d) = %v, want ErrPageSizeInvalid", size, err)
		}
	}
	after := p.Stats()
	if after.PageSize != before.PageSize || after.Total != before.Total || after.Page != before.Page || after.Pages != before.Pages {
		t.Fatalf("Stats() changed after rejected page sizes: before %+v, after %+v", before, after)
	}
	page := mustCurrent(t, p)
	if page.Number != 1 || page.Start != 0 {
		t.Fatalf("Current() after rejected page sizes = %+v, want the unchanged first page", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"alpha", "beta"}) {
		t.Fatalf("Current() entries after rejected page sizes = %v, want [alpha beta]", page.Entries)
	}
}

func TestCurrentPageUsesGlobalCursor(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma", "delta", "epsilon"})
	page := mustCurrent(t, p)
	if page.Number != 1 || page.Pages != 3 || page.Start != 0 || page.Offset != 0 || page.Cursor != 0 {
		t.Fatalf("Current() at cursor 0 = %+v, want page 1 of 3 with the cursor at its start", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"alpha", "beta"}) {
		t.Fatalf("Current() entries at cursor 0 = %v, want [alpha beta]", page.Entries)
	}

	word, err := p.Select(4)
	if err != nil {
		t.Fatalf("Select(4) failed: %v", err)
	}
	if word != "epsilon" {
		t.Fatalf("Select(4) = %q, want epsilon", word)
	}
	if got := p.Cursor(); got != 4 {
		t.Fatalf("Cursor() after Select(4) = %d, want 4", got)
	}
	page = mustCurrent(t, p)
	if page.Number != 3 || page.Pages != 3 || page.Start != 4 || page.Offset != 0 || page.Cursor != 4 {
		t.Fatalf("Current() at cursor 4 = %+v, want page 3 of 3 starting at 4", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"epsilon"}) {
		t.Fatalf("Current() entries at cursor 4 = %v, want [epsilon]", page.Entries)
	}

	word, err = p.Select(3)
	if err != nil {
		t.Fatalf("Select(3) failed: %v", err)
	}
	if word != "delta" {
		t.Fatalf("Select(3) = %q, want delta", word)
	}
	page = mustCurrent(t, p)
	if page.Number != 2 || page.Start != 2 || page.Offset != 1 {
		t.Fatalf("Current() at cursor 3 = %+v, want page 2 with a middle cursor", page)
	}
	stats := p.Stats()
	if stats.Total != 5 || stats.PageSize != 2 || stats.Page != 2 || stats.Pages != 3 {
		t.Fatalf("Stats() at cursor 3 = %+v, want 5 candidates on page 2 of 3", stats)
	}
}

func TestNextAndPrevMoveBetweenPages(t *testing.T) {
	words := []string{"alpha", "beta", "gamma", "delta", "epsilon"}
	p := newPager(t, 9, 2)
	q := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", words)
	mustLoad(t, q, "comp-1", words)

	first, err := p.Next()
	if err != nil {
		t.Fatalf("Next() from page 1 failed: %v", err)
	}
	firstTwin, err := q.Next()
	if err != nil {
		t.Fatalf("Next() from page 1 on the twin pager failed: %v", err)
	}
	if first.Clamped {
		t.Fatalf("Next() from page 1 reported a clamp, want a real page turn")
	}
	if first.Number != 2 || first.Start != 2 || first.Offset != 0 || first.Cursor != 2 {
		t.Fatalf("Next() from page 1 = %+v, want page 2 starting at 2", first)
	}
	if !reflect.DeepEqual(first.Entries, []string{"gamma", "delta"}) {
		t.Fatalf("Next() entries = %v, want [gamma delta]", first.Entries)
	}

	second, err := p.Next()
	if err != nil {
		t.Fatalf("Next() from page 2 failed: %v", err)
	}
	secondTwin, err := q.Next()
	if err != nil {
		t.Fatalf("Next() from page 2 on the twin pager failed: %v", err)
	}
	if second.Number != 3 || second.Start != 4 || second.Cursor != 4 {
		t.Fatalf("Next() from page 2 = %+v, want page 3 starting at 4", second)
	}
	if !reflect.DeepEqual(second.Entries, []string{"epsilon"}) {
		t.Fatalf("Next() entries on page 3 = %v, want [epsilon]", second.Entries)
	}

	back, err := p.Prev()
	if err != nil {
		t.Fatalf("Prev() from page 3 failed: %v", err)
	}
	backTwin, err := q.Prev()
	if err != nil {
		t.Fatalf("Prev() from page 3 on the twin pager failed: %v", err)
	}
	if back.Number != 2 || back.Start != 2 || back.Offset != 0 {
		t.Fatalf("Prev() from page 3 = %+v, want page 2 starting at 2", back)
	}
	if !reflect.DeepEqual(back.Entries, []string{"gamma", "delta"}) {
		t.Fatalf("Prev() entries = %v, want [gamma delta]", back.Entries)
	}

	home, err := p.Prev()
	if err != nil {
		t.Fatalf("Prev() from page 2 failed: %v", err)
	}
	homeTwin, err := q.Prev()
	if err != nil {
		t.Fatalf("Prev() from page 2 on the twin pager failed: %v", err)
	}
	if home.Number != 1 || home.Start != 0 || home.Offset != 0 || home.Cursor != 0 {
		t.Fatalf("Prev() from page 2 = %+v, want page 1 starting at 0", home)
	}
	if !reflect.DeepEqual(home.Entries, []string{"alpha", "beta"}) {
		t.Fatalf("Prev() entries = %v, want [alpha beta]", home.Entries)
	}

	if !reflect.DeepEqual(first, firstTwin) || !reflect.DeepEqual(second, secondTwin) ||
		!reflect.DeepEqual(back, backTwin) || !reflect.DeepEqual(home, homeTwin) {
		t.Fatal("the same page turns on two pagers produced different pages")
	}
	if p.Cursor() != q.Cursor() || p.Total() != q.Total() {
		t.Fatalf("twin pagers drifted: cursor %d/%d, total %d/%d", p.Cursor(), q.Cursor(), p.Total(), q.Total())
	}
}

func TestNextAtLastPageClamps(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma", "delta", "epsilon"})
	if _, err := p.Next(); err != nil {
		t.Fatalf("Next() from page 1 failed: %v", err)
	}
	if _, err := p.Next(); err != nil {
		t.Fatalf("Next() from page 2 failed: %v", err)
	}
	page, err := p.Next()
	if err != nil {
		t.Fatalf("Next() on the last page failed: %v", err)
	}
	if !page.Clamped {
		t.Fatalf("Next() on the last page = %+v, want a clamp marker", page)
	}
	if page.Number != 3 || page.Start != 4 || page.Cursor != 4 || page.Offset != 0 {
		t.Fatalf("Next() on the last page = %+v, want to stay on page 3 at cursor 4", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"epsilon"}) {
		t.Fatalf("Next() entries on the last page = %v, want [epsilon]", page.Entries)
	}
	if got := p.Cursor(); got != 4 {
		t.Fatalf("Cursor() after a clamped Next = %d, want 4", got)
	}

	again, err := p.Next()
	if err != nil {
		t.Fatalf("second Next() on the last page failed: %v", err)
	}
	if !again.Clamped || again.Number != 3 || again.Cursor != 4 {
		t.Fatalf("second Next() on the last page = %+v, want page 3 at cursor 4 again", again)
	}
	stats := p.Stats()
	if stats.Flips != 2 || stats.Clamps != 2 {
		t.Fatalf("Stats() after two page turns and two clamps = %+v, want 2 flips and 2 clamps", stats)
	}
}

func TestPrevAtFirstPageClamps(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma"})
	page, err := p.Prev()
	if err != nil {
		t.Fatalf("Prev() on the first page failed: %v", err)
	}
	if !page.Clamped {
		t.Fatalf("Prev() on the first page = %+v, want a clamp marker", page)
	}
	if page.Number != 1 || page.Start != 0 || page.Cursor != 0 || page.Offset != 0 {
		t.Fatalf("Prev() on the first page = %+v, want to stay on page 1 at cursor 0", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"alpha", "beta"}) {
		t.Fatalf("Prev() entries on the first page = %v, want [alpha beta]", page.Entries)
	}
	if got := p.Cursor(); got != 0 {
		t.Fatalf("Cursor() after a clamped Prev = %d, want 0", got)
	}
	stats := p.Stats()
	if stats.Flips != 0 || stats.Clamps != 1 {
		t.Fatalf("Stats() after a clamped Prev = %+v, want 0 flips and 1 clamp", stats)
	}
}

func TestRemovingAllCandidatesYieldsEmptyPaging(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma"})
	for p.Total() > 0 {
		left := p.Total()
		if err := p.Remove(0); err != nil {
			t.Fatalf("Remove(0) with %d candidates left failed: %v", left, err)
		}
	}
	if got := p.Total(); got != 0 {
		t.Fatalf("Total() after removing every candidate = %d, want 0", got)
	}
	if got := p.Cursor(); got != -1 {
		t.Fatalf("Cursor() after removing every candidate = %d, want -1", got)
	}
	page, err := p.Current()
	if err != nil {
		t.Fatalf("Current() on an empty candidate set failed: %v", err)
	}
	if page.Number != 0 || page.Pages != 0 || page.Cursor != -1 || len(page.Entries) != 0 {
		t.Fatalf("Current() on an empty candidate set = %+v, want an empty page with cursor -1", page)
	}
	next, err := p.Next()
	if err != nil {
		t.Fatalf("Next() on an empty candidate set failed: %v", err)
	}
	if next.Number != 0 || len(next.Entries) != 0 {
		t.Fatalf("Next() on an empty candidate set = %+v, want an empty page", next)
	}
	prev, err := p.Prev()
	if err != nil {
		t.Fatalf("Prev() on an empty candidate set failed: %v", err)
	}
	if prev.Number != 0 || len(prev.Entries) != 0 {
		t.Fatalf("Prev() on an empty candidate set = %+v, want an empty page", prev)
	}
	stats := p.Stats()
	if stats.Total != 0 || stats.Page != 0 || stats.Pages != 0 {
		t.Fatalf("Stats() on an empty candidate set = %+v, want no page and no candidates", stats)
	}
}

func TestSelectRejectsOutOfRangeIndex(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma"})
	for _, index := range []int{-1, 3, 42} {
		if _, err := p.Select(index); !errors.Is(err, impl.ErrCursorOutOfRange) {
			t.Fatalf("Select(%d) = %v, want ErrCursorOutOfRange", index, err)
		}
	}
	if got := p.Cursor(); got != 0 {
		t.Fatalf("Cursor() after rejected Select calls = %d, want 0", got)
	}

	for p.Total() > 0 {
		left := p.Total()
		if err := p.Remove(0); err != nil {
			t.Fatalf("Remove(0) with %d candidates left failed: %v", left, err)
		}
	}
	if _, err := p.Select(0); !errors.Is(err, impl.ErrCursorOutOfRange) {
		t.Fatalf("Select(0) on an empty candidate set = %v, want ErrCursorOutOfRange", err)
	}
}

func TestSelectMovesCursorToWord(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma", "delta", "epsilon"})
	word, err := p.Select(3)
	if err != nil {
		t.Fatalf("Select(3) failed: %v", err)
	}
	if word != "delta" {
		t.Fatalf("Select(3) = %q, want delta", word)
	}
	if got := p.Cursor(); got != 3 {
		t.Fatalf("Cursor() after Select(3) = %d, want 3", got)
	}
	page := mustCurrent(t, p)
	if page.Number != 2 || page.Start != 2 || page.Offset != 1 || page.Cursor != 3 {
		t.Fatalf("Current() after Select(3) = %+v, want page 2 with offset 1", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"gamma", "delta"}) {
		t.Fatalf("Current() entries after Select(3) = %v, want [gamma delta]", page.Entries)
	}

	word, err = p.Select(0)
	if err != nil {
		t.Fatalf("Select(0) failed: %v", err)
	}
	if word != "alpha" {
		t.Fatalf("Select(0) = %q, want alpha", word)
	}
	page = mustCurrent(t, p)
	if page.Number != 1 || page.Start != 0 || page.Offset != 0 {
		t.Fatalf("Current() after Select(0) = %+v, want page 1 at offset 0", page)
	}
}

func TestRemoveCurrentItemMovesCursorToNext(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma", "delta", "epsilon"})
	if _, err := p.Select(2); err != nil {
		t.Fatalf("Select(2) failed: %v", err)
	}
	if err := p.Remove(2); err != nil {
		t.Fatalf("Remove(2) failed: %v", err)
	}
	if got := p.Total(); got != 4 {
		t.Fatalf("Total() after Remove(2) = %d, want 4", got)
	}
	if got := p.Cursor(); got != 2 {
		t.Fatalf("Cursor() after Remove(2) = %d, want 2", got)
	}
	page := mustCurrent(t, p)
	if page.Number != 2 || page.Start != 2 || page.Offset != 0 {
		t.Fatalf("Current() after Remove(2) = %+v, want page 2 starting at 2", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"delta", "epsilon"}) {
		t.Fatalf("Current() entries after Remove(2) = %v, want [delta epsilon]", page.Entries)
	}
	word, err := p.Select(2)
	if err != nil {
		t.Fatalf("Select(2) after Remove(2) failed: %v", err)
	}
	if word != "delta" {
		t.Fatalf("Select(2) after Remove(2) = %q, want the candidate that took the removed position", word)
	}
}

func TestPageSizeChangeKeepsCursorItem(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-1", []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta"})
	if got := p.Cursor(); got != 0 {
		t.Fatalf("Cursor() before the page size change = %d, want 0", got)
	}
	if err := p.PageSize(3); err != nil {
		t.Fatalf("PageSize(3) failed: %v", err)
	}
	if got := p.Total(); got != 6 {
		t.Fatalf("Total() after PageSize(3) = %d, want the 6 candidates untouched", got)
	}
	if got := p.Cursor(); got != 0 {
		t.Fatalf("Cursor() after PageSize(3) = %d, want 0", got)
	}
	page := mustCurrent(t, p)
	if page.Number != 1 || page.Pages != 2 || page.Start != 0 || page.Offset != 0 {
		t.Fatalf("Current() after PageSize(3) = %+v, want page 1 of 2 with the cursor at its start", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"alpha", "beta", "gamma"}) {
		t.Fatalf("Current() entries after PageSize(3) = %v, want [alpha beta gamma]", page.Entries)
	}
	stats := p.Stats()
	if stats.PageSize != 3 || stats.Page != 1 || stats.Pages != 2 || stats.Total != 6 {
		t.Fatalf("Stats() after PageSize(3) = %+v, want page size 3 on page 1 of 2", stats)
	}

	if err := p.PageSize(1); err != nil {
		t.Fatalf("PageSize(1) failed: %v", err)
	}
	page = mustCurrent(t, p)
	if page.Number != 1 || page.Pages != 6 || page.Start != 0 {
		t.Fatalf("Current() after PageSize(1) = %+v, want page 1 of 6", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"alpha"}) {
		t.Fatalf("Current() entries after PageSize(1) = %v, want [alpha]", page.Entries)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	p := newPager(t, 9, 2)
	mustLoad(t, p, "comp-7", []string{"alpha", "beta", "gamma", "delta", "epsilon"})
	if _, err := p.Select(3); err != nil {
		t.Fatalf("Select(3) before Snapshot failed: %v", err)
	}
	blob, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}

	q := newPager(t, 9, 1)
	if err := q.Restore(blob); err != nil {
		t.Fatalf("Restore() of a fresh snapshot failed: %v", err)
	}
	if got := q.Total(); got != 5 {
		t.Fatalf("Total() after Restore = %d, want 5", got)
	}
	if got := q.Cursor(); got != 3 {
		t.Fatalf("Cursor() after Restore = %d, want 3", got)
	}
	page := mustCurrent(t, q)
	if page.CompID != "comp-7" || page.Number != 2 || page.Pages != 3 || page.Start != 2 || page.Offset != 1 {
		t.Fatalf("Current() after Restore = %+v, want the saved composition on page 2 of 3", page)
	}
	if !reflect.DeepEqual(page.Entries, []string{"gamma", "delta"}) {
		t.Fatalf("Current() entries after Restore = %v, want [gamma delta]", page.Entries)
	}

	if err := q.Restore([]byte("this is not a pager snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of damaged data = %v, want ErrInvalidSnapshot", err)
	}
	if got := q.Cursor(); got != 3 {
		t.Fatalf("Cursor() after a rejected Restore = %d, want the previous 3", got)
	}
	if got := q.Total(); got != 5 {
		t.Fatalf("Total() after a rejected Restore = %d, want the previous 5", got)
	}
	page = mustCurrent(t, q)
	if page.Number != 2 || page.Start != 2 || page.Offset != 1 {
		t.Fatalf("Current() after a rejected Restore = %+v, want the previous page", page)
	}
}
