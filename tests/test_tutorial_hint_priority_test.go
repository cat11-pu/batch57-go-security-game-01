package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-17"
)

func newScheduler(t *testing.T, maxHints int) *impl.TutorialHintPriority {
	t.Helper()
	s := impl.NewTutorialHintPriority(maxHints)
	if s == nil {
		t.Fatal("NewTutorialHintPriority returned nil")
	}
	return s
}

func registerHint(t *testing.T, s *impl.TutorialHintPriority, id string, priority int) {
	t.Helper()
	if err := s.Register(id, priority); err != nil {
		t.Fatalf("Register(%q, %d) failed: %v", id, priority, err)
	}
}

func offerHint(t *testing.T, s *impl.TutorialHintPriority, id string) {
	t.Helper()
	if err := s.Offer(id); err != nil {
		t.Fatalf("Offer(%q) failed: %v", id, err)
	}
}

func showHint(t *testing.T, s *impl.TutorialHintPriority, want string) {
	t.Helper()
	got, err := s.Show()
	if err != nil {
		t.Fatalf("Show() failed: %v", err)
	}
	if got != want {
		t.Fatalf("Show() = %q, want %q", got, want)
	}
}

func closeHint(t *testing.T, s *impl.TutorialHintPriority, id string) {
	t.Helper()
	if err := s.Close(id); err != nil {
		t.Fatalf("Close(%q) failed: %v", id, err)
	}
}

func shownHint(t *testing.T, s *impl.TutorialHintPriority) string {
	t.Helper()
	id, ok := s.Visible()
	if !ok {
		return ""
	}
	return id
}

func wantPending(t *testing.T, s *impl.TutorialHintPriority, want []string) {
	t.Helper()
	got := s.Pending()
	if len(got) != len(want) {
		t.Fatalf("Pending() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Pending() = %v, want %v", got, want)
		}
	}
}

func TestRegisterRejectsDuplicateAndLimitedEntries(t *testing.T) {
	s := newScheduler(t, 2)
	registerHint(t, s, "hint-alpha", 3)
	if err := s.Register("hint-alpha", 7); !errors.Is(err, impl.ErrHintExists) {
		t.Fatalf("repeated Register error = %v, want ErrHintExists", err)
	}
	registerHint(t, s, "hint-beta", 2)
	if err := s.Register("hint-gamma", 1); !errors.Is(err, impl.ErrHintLimit) {
		t.Fatalf("Register past the limit error = %v, want ErrHintLimit", err)
	}
	if stats := s.Stats(); stats.Registered != 2 {
		t.Fatalf("Stats after a rejected Register = %+v, want two registered hints", stats)
	}
	if err := s.Offer("hint-gamma"); !errors.Is(err, impl.ErrHintUnknown) {
		t.Fatalf("Offer on the rejected identifier error = %v, want ErrHintUnknown", err)
	}
}

func TestRegisterChecksPriorityRange(t *testing.T) {
	s := newScheduler(t, 4)
	if err := s.Register("hint-negative", -1); !errors.Is(err, impl.ErrPriorityInvalid) {
		t.Fatalf("Register with a negative priority error = %v, want ErrPriorityInvalid", err)
	}
	if err := s.Register("hint-too-high", 101); !errors.Is(err, impl.ErrPriorityInvalid) {
		t.Fatalf("Register above the priority ceiling error = %v, want ErrPriorityInvalid", err)
	}
	if stats := s.Stats(); stats.Registered != 0 {
		t.Fatalf("Stats after rejected priorities = %+v, want no registered hints", stats)
	}
	registerHint(t, s, "hint-floor", 0)
	registerHint(t, s, "hint-ceiling", 100)
	offerHint(t, s, "hint-floor")
	offerHint(t, s, "hint-ceiling")
	showHint(t, s, "hint-ceiling")
	wantPending(t, s, []string{"hint-floor"})
}

func TestUnknownHintOperationsLeaveStateUntouched(t *testing.T) {
	s := newScheduler(t, 3)
	if err := s.Offer("hint-ghost"); !errors.Is(err, impl.ErrHintUnknown) {
		t.Fatalf("Offer on an unknown hint error = %v, want ErrHintUnknown", err)
	}
	if err := s.Close("hint-ghost"); !errors.Is(err, impl.ErrHintUnknown) {
		t.Fatalf("Close on an unknown hint error = %v, want ErrHintUnknown", err)
	}
	if err := s.Withdraw("hint-ghost"); !errors.Is(err, impl.ErrHintUnknown) {
		t.Fatalf("Withdraw on an unknown hint error = %v, want ErrHintUnknown", err)
	}
	if id, ok := s.Visible(); ok {
		t.Fatalf("Visible() = %q after unknown operations, want nothing on screen", id)
	}
	if got := s.Pending(); len(got) != 0 {
		t.Fatalf("Pending() = %v after unknown operations, want nothing waiting", got)
	}
	if got := s.Preempted(); len(got) != 0 {
		t.Fatalf("Preempted() = %v after unknown operations, want nothing preempted", got)
	}
	if stats := s.Stats(); stats != (impl.HintStats{}) {
		t.Fatalf("Stats after unknown operations = %+v, want an empty summary", stats)
	}
}

func TestShowWithoutCandidateReportsNotPending(t *testing.T) {
	s := newScheduler(t, 3)
	if id, err := s.Show(); !errors.Is(err, impl.ErrHintNotPending) {
		t.Fatalf("Show() on an empty schedule error = %v, want ErrHintNotPending", err)
	} else if id != "" {
		t.Fatalf("Show() on an empty schedule = %q, want an empty identifier", id)
	}
	registerHint(t, s, "hint-late", 5)
	if id, err := s.Show(); !errors.Is(err, impl.ErrHintNotPending) {
		t.Fatalf("Show() after registration only error = %v, want ErrHintNotPending", err)
	} else if id != "" {
		t.Fatalf("Show() after registration only = %q, want an empty identifier", id)
	}
	offerHint(t, s, "hint-late")
	showHint(t, s, "hint-late")
	if id, ok := s.Visible(); !ok || id != "hint-late" {
		t.Fatalf("Visible() = %q/%v, want hint-late on screen", id, ok)
	}
	if stats := s.Stats(); stats.Visible != 1 || stats.Pending != 0 || stats.Registered != 1 {
		t.Fatalf("Stats with one hint on screen = %+v, want one visible and nothing waiting", stats)
	}
}

func TestPendingOrdersByPriorityThenHintNumber(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-bravo", 3)
	registerHint(t, s, "hint-alpha", 3)
	registerHint(t, s, "hint-delta", 7)
	registerHint(t, s, "hint-charlie", 1)
	for _, id := range []string{"hint-bravo", "hint-alpha", "hint-delta", "hint-charlie"} {
		offerHint(t, s, id)
	}
	want := []string{"hint-delta", "hint-alpha", "hint-bravo", "hint-charlie"}
	wantPending(t, s, want)
	wantPending(t, s, want)
	if stats := s.Stats(); stats.Pending != 4 || stats.Visible != 0 {
		t.Fatalf("Stats with four waiting hints = %+v, want four waiting and nothing visible", stats)
	}
}

func TestShowTakesHighestPriorityCandidate(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-low", 2)
	registerHint(t, s, "hint-high", 9)
	registerHint(t, s, "hint-mid", 5)
	offerHint(t, s, "hint-low")
	offerHint(t, s, "hint-high")
	offerHint(t, s, "hint-mid")
	showHint(t, s, "hint-high")
	if id, ok := s.Visible(); !ok || id != "hint-high" {
		t.Fatalf("Visible() = %q/%v, want hint-high on screen", id, ok)
	}
	wantPending(t, s, []string{"hint-mid", "hint-low"})
}

func TestLowerPriorityOfferWaitsBehindVisibleHint(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-main", 8)
	registerHint(t, s, "hint-small", 2)
	offerHint(t, s, "hint-main")
	showHint(t, s, "hint-main")
	offerHint(t, s, "hint-small")
	if id, ok := s.Visible(); !ok || id != "hint-main" {
		t.Fatalf("Visible() = %q/%v after a lower priority offer, want hint-main still on screen", id, ok)
	}
	wantPending(t, s, []string{"hint-small"})
	if got := s.Preempted(); len(got) != 0 {
		t.Fatalf("Preempted() = %v after a lower priority offer, want nothing preempted", got)
	}
}

func TestStrictlyHigherPriorityTakesOverDisplay(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-calm", 4)
	registerHint(t, s, "hint-urgent", 9)
	offerHint(t, s, "hint-calm")
	showHint(t, s, "hint-calm")
	offerHint(t, s, "hint-urgent")
	if id, ok := s.Visible(); !ok || id != "hint-urgent" {
		t.Fatalf("Visible() = %q/%v after a higher priority offer, want hint-urgent on screen", id, ok)
	}
	if stats := s.Stats(); stats.Visible != 1 || stats.Registered != 2 {
		t.Fatalf("Stats after the takeover = %+v, want exactly one hint on screen", stats)
	}
}

func TestClosePromotesNextHintByOrder(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-lead", 9)
	registerHint(t, s, "hint-first", 2)
	registerHint(t, s, "hint-second", 4)
	offerHint(t, s, "hint-lead")
	showHint(t, s, "hint-lead")
	offerHint(t, s, "hint-first")
	offerHint(t, s, "hint-second")
	wantPending(t, s, []string{"hint-second", "hint-first"})
	closeHint(t, s, "hint-lead")
	if id, ok := s.Visible(); !ok || id != "hint-second" {
		t.Fatalf("Visible() = %q/%v after closing the leading hint, want hint-second", id, ok)
	}
	wantPending(t, s, []string{"hint-first"})
	if stats := s.Stats(); stats.Closed != 1 || stats.Visible != 1 {
		t.Fatalf("Stats after the first close = %+v, want one closed and one visible", stats)
	}
	closeHint(t, s, "hint-second")
	if id, ok := s.Visible(); !ok || id != "hint-first" {
		t.Fatalf("Visible() = %q/%v after the second close, want hint-first", id, ok)
	}
	closeHint(t, s, "hint-first")
	if id, ok := s.Visible(); ok {
		t.Fatalf("Visible() = %q after every hint was closed, want nothing on screen", id)
	}
	if _, err := s.Show(); !errors.Is(err, impl.ErrHintNotPending) {
		t.Fatalf("Show() after every hint was closed error = %v, want ErrHintNotPending", err)
	}
	if stats := s.Stats(); stats.Closed != 3 || stats.Visible != 0 || stats.Pending != 0 {
		t.Fatalf("Stats after every hint was closed = %+v, want three closed and nothing active", stats)
	}
}

func TestCloseOnlyAppliesToVisibleHint(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-showing", 5)
	registerHint(t, s, "hint-waiting", 3)
	offerHint(t, s, "hint-showing")
	offerHint(t, s, "hint-waiting")
	showHint(t, s, "hint-showing")
	if err := s.Close("hint-waiting"); !errors.Is(err, impl.ErrHintNotPending) {
		t.Fatalf("Close on a waiting hint error = %v, want ErrHintNotPending", err)
	}
	if err := s.Close("hint-missing"); !errors.Is(err, impl.ErrHintUnknown) {
		t.Fatalf("Close on an unknown hint error = %v, want ErrHintUnknown", err)
	}
	if id, ok := s.Visible(); !ok || id != "hint-showing" {
		t.Fatalf("Visible() = %q/%v after rejected closes, want hint-showing untouched", id, ok)
	}
	wantPending(t, s, []string{"hint-waiting"})
	if stats := s.Stats(); stats.Closed != 0 {
		t.Fatalf("Stats after rejected closes = %+v, want no closed hint", stats)
	}
}

func TestWithdrawRemovesWaitingCandidate(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-stay", 5)
	registerHint(t, s, "hint-drop", 4)
	offerHint(t, s, "hint-stay")
	offerHint(t, s, "hint-drop")
	if err := s.Withdraw("hint-drop"); err != nil {
		t.Fatalf("Withdraw(hint-drop) failed: %v", err)
	}
	wantPending(t, s, []string{"hint-stay"})
	if stats := s.Stats(); stats.Pending != 1 {
		t.Fatalf("Stats after Withdraw = %+v, want one waiting hint", stats)
	}
	offerHint(t, s, "hint-drop")
	wantPending(t, s, []string{"hint-stay", "hint-drop"})
	if stats := s.Stats(); stats.Pending != 2 {
		t.Fatalf("Stats after offering the withdrawn hint again = %+v, want two waiting hints", stats)
	}
}

func TestWithdrawRejectsVisibleHint(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-onair", 5)
	registerHint(t, s, "hint-backstage", 2)
	offerHint(t, s, "hint-onair")
	offerHint(t, s, "hint-backstage")
	showHint(t, s, "hint-onair")
	if err := s.Withdraw("hint-onair"); !errors.Is(err, impl.ErrHintNotPending) {
		t.Fatalf("Withdraw on the visible hint error = %v, want ErrHintNotPending", err)
	}
	if id, ok := s.Visible(); !ok || id != "hint-onair" {
		t.Fatalf("Visible() = %q/%v after rejected Withdraw, want hint-onair untouched", id, ok)
	}
	wantPending(t, s, []string{"hint-backstage"})
}

func TestRepeatedOfferDoesNotDuplicateCandidate(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-early", 4)
	registerHint(t, s, "hint-late", 6)
	offerHint(t, s, "hint-early")
	offerHint(t, s, "hint-late")
	offerHint(t, s, "hint-early")
	offerHint(t, s, "hint-late")
	wantPending(t, s, []string{"hint-late", "hint-early"})
	if stats := s.Stats(); stats.Pending != 2 {
		t.Fatalf("Stats after repeated offers = %+v, want exactly two waiting hints", stats)
	}
	showHint(t, s, "hint-late")
	offerHint(t, s, "hint-late")
	wantPending(t, s, []string{"hint-early"})
	if id := shownHint(t, s); id != "hint-late" {
		t.Fatalf("Visible() = %q after a repeated offer of the displayed hint, want hint-late", id)
	}
	if stats := s.Stats(); stats.Pending != 1 || stats.Visible != 1 {
		t.Fatalf("Stats after a repeated offer of the displayed hint = %+v, want one visible and one waiting", stats)
	}
}

func TestSnapshotRestoreKeepsSchedulingContinuity(t *testing.T) {
	s := newScheduler(t, 4)
	registerHint(t, s, "hint-alpha", 6)
	registerHint(t, s, "hint-bravo", 2)
	registerHint(t, s, "hint-charlie", 2)
	offerHint(t, s, "hint-charlie")
	offerHint(t, s, "hint-alpha")
	offerHint(t, s, "hint-bravo")
	showHint(t, s, "hint-alpha")
	wantPending(t, s, []string{"hint-bravo", "hint-charlie"})
	before := s.Stats()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot() returned an empty payload")
	}

	restored := newScheduler(t, 4)
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if id := shownHint(t, restored); id != "" {
		t.Fatalf("a rejected Restore left %q on screen", id)
	}
	if got := restored.Pending(); len(got) != 0 {
		t.Fatalf("a rejected Restore left %v waiting", got)
	}

	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	if id := shownHint(t, restored); id != "hint-alpha" {
		t.Fatalf("restored display = %q, want hint-alpha", id)
	}
	wantPending(t, restored, []string{"hint-bravo", "hint-charlie"})
	if got := restored.Stats(); got != before {
		t.Fatalf("restored Stats = %+v, want %+v", got, before)
	}

	for _, sched := range []*impl.TutorialHintPriority{s, restored} {
		registerHint(t, sched, "hint-delta", 1)
		offerHint(t, sched, "hint-delta")
	}
	wantPending(t, s, []string{"hint-bravo", "hint-charlie", "hint-delta"})
	wantPending(t, restored, []string{"hint-bravo", "hint-charlie", "hint-delta"})
	for _, sched := range []*impl.TutorialHintPriority{s, restored} {
		closeHint(t, sched, "hint-alpha")
	}
	if id := shownHint(t, s); id != "hint-bravo" {
		t.Fatalf("display after closing hint-alpha = %q, want hint-bravo", id)
	}
	if id := shownHint(t, restored); id != "hint-bravo" {
		t.Fatalf("restored display after closing hint-alpha = %q, want hint-bravo", id)
	}
	wantPending(t, restored, []string{"hint-charlie", "hint-delta"})
	if err := restored.Register("hint-echo", 3); !errors.Is(err, impl.ErrHintLimit) {
		t.Fatalf("Register past the restored limit error = %v, want ErrHintLimit", err)
	}
}

func TestConcurrentReadersSeeWholeHintState(t *testing.T) {
	s := newScheduler(t, 8)
	registerHint(t, s, "hint-lead", 9)
	registerHint(t, s, "hint-next", 8)
	registerHint(t, s, "hint-tail", 1)
	offerHint(t, s, "hint-lead")
	offerHint(t, s, "hint-next")
	offerHint(t, s, "hint-tail")
	showHint(t, s, "hint-lead")

	type observation struct {
		shown   string
		visible bool
		pending []string
	}
	const readers = 6
	const loops = 120
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				id, ok := s.Visible()
				out <- observation{shown: id, visible: ok, pending: s.Pending()}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	for _, id := range []string{"hint-lead", "hint-next", "hint-tail"} {
		if err := s.Close(id); err != nil {
			t.Fatalf("Close(%q) during concurrent reads failed: %v", id, err)
		}
		runtime.Gosched()
	}
	wg.Wait()
	close(out)

	for obs := range out {
		if obs.visible && len(obs.pending) > 2 {
			t.Fatalf("Pending() reported %d entries while one hint is on screen", len(obs.pending))
		}
		for _, waiting := range obs.pending {
			if obs.visible && waiting == obs.shown {
				t.Fatalf("hint %q was reported both on screen and waiting", waiting)
			}
		}
	}
	if id := shownHint(t, s); id != "" {
		t.Fatalf("Visible() = %q after every hint was closed, want nothing on screen", id)
	}
	if stats := s.Stats(); stats.Closed != 3 || stats.Visible != 0 || stats.Pending != 0 {
		t.Fatalf("Stats after closing every hint = %+v, want three closed and nothing active", stats)
	}
}
