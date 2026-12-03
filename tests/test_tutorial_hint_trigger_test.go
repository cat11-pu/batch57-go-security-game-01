package task

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-16"
)

func newHintTrigger(t *testing.T, maxHints int) *impl.TutorialHintTrigger {
	t.Helper()
	tr := impl.NewTutorialHintTrigger(maxHints)
	if tr == nil {
		t.Fatal("NewTutorialHintTrigger returned nil")
	}
	return tr
}

func mustRegister(t *testing.T, tr *impl.TutorialHintTrigger, id string, required, forbidden []string, once bool) {
	t.Helper()
	if err := tr.Register(id, required, forbidden, once); err != nil {
		t.Fatalf("Register(%q, %v, %v, %v) failed: %v", id, required, forbidden, once, err)
	}
}

func mustMarkShown(t *testing.T, tr *impl.TutorialHintTrigger, id string, tick int64) {
	t.Helper()
	if err := tr.MarkShown(id, tick); err != nil {
		t.Fatalf("MarkShown(%q, %d) failed: %v", id, tick, err)
	}
}

func mustEvaluate(t *testing.T, tr *impl.TutorialHintTrigger, state impl.StateFlags) []string {
	t.Helper()
	names := tr.Evaluate(state)
	if names == nil {
		t.Fatalf("Evaluate(%v) returned a nil list", state)
	}
	return names
}

func mustExplain(t *testing.T, tr *impl.TutorialHintTrigger, id string, state impl.StateFlags) impl.Verdict {
	t.Helper()
	v, err := tr.Explain(id, state)
	if err != nil {
		t.Fatalf("Explain(%q, %v) failed: %v", id, state, err)
	}
	return v
}

func containsName(names []string, id string) bool {
	for _, name := range names {
		if name == id {
			return true
		}
	}
	return false
}

func viewByID(t *testing.T, tr *impl.TutorialHintTrigger, id string) impl.HintView {
	t.Helper()
	for _, view := range tr.Hints() {
		if view.ID == id {
			return view
		}
	}
	t.Fatalf("Hints() does not contain %q", id)
	return impl.HintView{}
}

func TestRegisterMaintainsRegistrationOrder(t *testing.T) {
	tr := newHintTrigger(t, 6)
	mustRegister(t, tr, "hint-map", []string{"moved", "opened_map"}, []string{"paused"}, true)
	mustRegister(t, tr, "hint-jump", []string{"jumped"}, nil, false)
	mustRegister(t, tr, "hint-run", []string{"ran", "stamina_ok"}, nil, true)

	views := tr.Hints()
	if len(views) != 3 {
		t.Fatalf("Hints() returned %d views, want 3", len(views))
	}
	want := []struct {
		id        string
		required  []string
		forbidden []string
		once      bool
	}{
		{"hint-map", []string{"moved", "opened_map"}, []string{"paused"}, true},
		{"hint-jump", []string{"jumped"}, nil, false},
		{"hint-run", []string{"ran", "stamina_ok"}, nil, true},
	}
	for i, spec := range want {
		view := views[i]
		if view.ID != spec.id {
			t.Fatalf("views[%d].ID = %q, want %q", i, view.ID, spec.id)
		}
		if view.Sequence != i+1 {
			t.Fatalf("%s sequence = %d, want %d", view.ID, view.Sequence, i+1)
		}
		if view.Once != spec.once {
			t.Fatalf("%s once = %v, want %v", view.ID, view.Once, spec.once)
		}
		if view.Shown || view.LastShownTick != 0 {
			t.Fatalf("%s starts shown=%v tick=%d, want an untouched record", view.ID, view.Shown, view.LastShownTick)
		}
		if !reflect.DeepEqual(view.Required, spec.required) {
			t.Fatalf("%s required = %v, want %v", view.ID, view.Required, spec.required)
		}
		if len(spec.forbidden) == 0 {
			if len(view.Forbidden) != 0 {
				t.Fatalf("%s forbidden = %v, want none", view.ID, view.Forbidden)
			}
		} else if !reflect.DeepEqual(view.Forbidden, spec.forbidden) {
			t.Fatalf("%s forbidden = %v, want %v", view.ID, view.Forbidden, spec.forbidden)
		}
	}

	stats := tr.Stats()
	if stats.Hints != 3 || stats.Once != 2 || stats.Shown != 0 || stats.MaxHints != 6 {
		t.Fatalf("Stats = %+v, want 3 hints, 2 one-shot, 0 shown, limit 6", stats)
	}
}

func TestRegisterRejectsDuplicateIdentifier(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "h1", []string{"moved"}, nil, true)

	err := tr.Register("h1", []string{"jumped"}, []string{"paused"}, false)
	if !errors.Is(err, impl.ErrHintExists) {
		t.Fatalf("duplicate Register error = %v, want ErrHintExists", err)
	}
	views := tr.Hints()
	if len(views) != 1 {
		t.Fatalf("Hints() after duplicate Register returned %d views, want 1", len(views))
	}
	if !views[0].Once || !reflect.DeepEqual(views[0].Required, []string{"moved"}) {
		t.Fatalf("view after duplicate Register = %+v, want the original one-shot moved hint", views[0])
	}
	if len(views[0].Forbidden) != 0 {
		t.Fatalf("duplicate Register changed forbidden flags to %v", views[0].Forbidden)
	}
	if stats := tr.Stats(); stats.Hints != 1 {
		t.Fatalf("Stats after duplicate Register = %+v, want one hint", stats)
	}
}

func TestRegisterRejectsMalformedFlagSets(t *testing.T) {
	cases := []struct {
		label     string
		required  []string
		forbidden []string
	}{
		{"blank required", []string{""}, nil},
		{"duplicate required", []string{"moved", "moved"}, nil},
		{"duplicate forbidden", []string{"jumped"}, []string{"paused", "paused"}},
		{"overlapping sets", []string{"moved"}, []string{"moved"}},
		{"blank forbidden", nil, []string{""}},
	}
	for _, tc := range cases {
		tr := newHintTrigger(t, 4)
		err := tr.Register("h1", tc.required, tc.forbidden, false)
		if !errors.Is(err, impl.ErrInvalidFlags) {
			t.Fatalf("%s Register error = %v, want ErrInvalidFlags", tc.label, err)
		}
		if views := tr.Hints(); len(views) != 0 {
			t.Fatalf("%s Register left %d hints, want none", tc.label, len(views))
		}
		if stats := tr.Stats(); stats.Hints != 0 {
			t.Fatalf("%s Stats = %+v, want no hints", tc.label, stats)
		}
	}

	tr := newHintTrigger(t, 4)
	if err := tr.Register("", nil, nil, false); err == nil {
		t.Fatal("Register with a blank identifier succeeded, want an error")
	}
	if views := tr.Hints(); len(views) != 0 {
		t.Fatalf("blank identifier Register left %d hints, want none", len(views))
	}
}

func TestRegisterEnforcesHintLimit(t *testing.T) {
	tr := newHintTrigger(t, 2)
	mustRegister(t, tr, "h1", []string{"moved"}, nil, false)
	mustRegister(t, tr, "h2", []string{"jumped"}, nil, false)

	if err := tr.Register("h3", []string{"ran"}, nil, false); !errors.Is(err, impl.ErrHintLimit) {
		t.Fatalf("Register past the hint limit error = %v, want ErrHintLimit", err)
	}
	views := tr.Hints()
	if len(views) != 2 || views[0].ID != "h1" || views[1].ID != "h2" {
		t.Fatalf("Hints() after a rejected Register = %+v, want h1 and h2", views)
	}
	if views[0].Sequence != 1 || views[1].Sequence != 2 {
		t.Fatalf("sequences after a rejected Register = %d/%d, want 1/2", views[0].Sequence, views[1].Sequence)
	}

	for _, limit := range []int{0, -1} {
		blocked := newHintTrigger(t, limit)
		if err := blocked.Register("h1", []string{"moved"}, nil, false); !errors.Is(err, impl.ErrHintLimit) {
			t.Fatalf("Register with limit %d error = %v, want ErrHintLimit", limit, err)
		}
		if views := blocked.Hints(); len(views) != 0 {
			t.Fatalf("Register with limit %d left %d hints, want none", limit, len(views))
		}
	}
}

func TestEvaluateNeedsEveryRequiredFlag(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "open-map", []string{"moved", "opened_map"}, nil, false)

	if names := mustEvaluate(t, tr, impl.StateFlags{"moved": true}); len(names) != 0 {
		t.Fatalf("Evaluate with only one required flag = %v, want no hint", names)
	}
	if names := mustEvaluate(t, tr, impl.StateFlags{"opened_map": true}); len(names) != 0 {
		t.Fatalf("Evaluate with the other required flag only = %v, want no hint", names)
	}

	names := mustEvaluate(t, tr, impl.StateFlags{"moved": true, "opened_map": true, "paused": true})
	if len(names) != 1 || names[0] != "open-map" {
		t.Fatalf("Evaluate with every required flag = %v, want [open-map]", names)
	}
}

func TestEvaluateExcludesHintsWithForbiddenFlags(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "h1", []string{"moved"}, []string{"paused", "in_combat"}, false)

	if names := mustEvaluate(t, tr, impl.StateFlags{"moved": true, "paused": true}); len(names) != 0 {
		t.Fatalf("Evaluate with paused present = %v, want no hint", names)
	}
	if names := mustEvaluate(t, tr, impl.StateFlags{"moved": true, "in_combat": true}); len(names) != 0 {
		t.Fatalf("Evaluate with in_combat present = %v, want no hint", names)
	}

	names := mustEvaluate(t, tr, impl.StateFlags{"moved": true})
	if len(names) != 1 || names[0] != "h1" {
		t.Fatalf("Evaluate without forbidden flags = %v, want [h1]", names)
	}
}

func TestExplainReportsMissingAndForbidden(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "h1", []string{"moved", "opened_map"}, []string{"paused"}, false)

	state := impl.StateFlags{"moved": true, "paused": true}
	verdict := mustExplain(t, tr, "h1", state)
	if verdict.Triggerable {
		t.Fatalf("Explain(%v) reports triggerable, want blocked", state)
	}
	if !reflect.DeepEqual(verdict.MissingRequired, []string{"opened_map"}) {
		t.Fatalf("MissingRequired = %v, want [opened_map]", verdict.MissingRequired)
	}
	if !reflect.DeepEqual(verdict.HitForbidden, []string{"paused"}) {
		t.Fatalf("HitForbidden = %v, want [paused]", verdict.HitForbidden)
	}
	if names := mustEvaluate(t, tr, state); containsName(names, "h1") {
		t.Fatalf("Evaluate(%v) = %v, disagrees with Explain", state, names)
	}

	allowed := mustExplain(t, tr, "h1", impl.StateFlags{"moved": true, "opened_map": true})
	if !allowed.Triggerable || len(allowed.MissingRequired) != 0 || len(allowed.HitForbidden) != 0 {
		t.Fatalf("Explain with every flag satisfied = %+v, want a clear pass", allowed)
	}
	if _, err := tr.Explain("missing", nil); !errors.Is(err, impl.ErrHintUnknown) {
		t.Fatalf("Explain on an unknown hint error = %v, want ErrHintUnknown", err)
	}
}

func TestEvaluateDoesNotModifyStateOrShowRecords(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "hint-once", []string{"moved"}, nil, true)
	mustRegister(t, tr, "hint-repeat", []string{"moved", "opened_map"}, []string{"paused"}, false)

	state := impl.StateFlags{"moved": true, "opened_map": false}
	before := impl.StateFlags{}
	for key, value := range state {
		before[key] = value
	}

	names := mustEvaluate(t, tr, state)
	if !containsName(names, "hint-once") {
		t.Fatalf("Evaluate(%v) = %v, want hint-once", state, names)
	}
	if containsName(names, "hint-repeat") {
		t.Fatalf("Evaluate(%v) = %v, hint-repeat has an unmet required flag", state, names)
	}
	_ = mustEvaluate(t, tr, state)

	if !reflect.DeepEqual(state, before) {
		t.Fatalf("Evaluate changed the caller snapshot from %v to %v", before, state)
	}
	for _, id := range []string{"hint-once", "hint-repeat"} {
		shown, err := tr.Shown(id)
		if err != nil {
			t.Fatalf("Shown(%q) failed: %v", id, err)
		}
		if shown {
			t.Fatalf("Evaluate marked %q as shown", id)
		}
	}
	for _, view := range tr.Hints() {
		if view.Shown || view.LastShownTick != 0 {
			t.Fatalf("Evaluate changed the record of %q to shown=%v tick=%d", view.ID, view.Shown, view.LastShownTick)
		}
	}
}

func TestEvaluateFollowsRegistrationOrderAndIsStable(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "z-last", []string{"moved"}, nil, false)
	mustRegister(t, tr, "a-first", []string{"moved"}, nil, false)
	mustRegister(t, tr, "m-middle", []string{"moved", "opened_map"}, nil, false)

	want := []string{"z-last", "a-first", "m-middle"}
	state := impl.StateFlags{"moved": true, "opened_map": true}
	for round := 0; round < 5; round++ {
		names := mustEvaluate(t, tr, state)
		if !reflect.DeepEqual(names, want) {
			t.Fatalf("round %d Evaluate = %v, want %v", round, names, want)
		}
	}
}

func TestMarkShownSuppressesOnceHint(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "open-map", []string{"moved"}, nil, true)
	state := impl.StateFlags{"moved": true}

	if names := mustEvaluate(t, tr, state); !containsName(names, "open-map") {
		t.Fatalf("Evaluate before MarkShown = %v, want open-map", names)
	}
	mustMarkShown(t, tr, "open-map", 10)
	shown, err := tr.Shown("open-map")
	if err != nil {
		t.Fatalf("Shown(open-map) failed: %v", err)
	}
	if !shown {
		t.Fatal("Shown(open-map) = false after MarkShown")
	}
	if names := mustEvaluate(t, tr, state); containsName(names, "open-map") {
		t.Fatalf("Evaluate after MarkShown = %v, the one-shot hint is still offered", names)
	}
	if verdict := mustExplain(t, tr, "open-map", state); verdict.Triggerable {
		t.Fatalf("Explain after MarkShown = %+v, want a blocked verdict", verdict)
	}
}

func TestMarkShownKeepsNonOnceHintEvaluable(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "hint-jump", []string{"jumped"}, nil, false)

	mustMarkShown(t, tr, "hint-jump", 5)
	shown, err := tr.Shown("hint-jump")
	if err != nil {
		t.Fatalf("Shown(hint-jump) failed: %v", err)
	}
	if !shown {
		t.Fatal("Shown(hint-jump) = false after MarkShown")
	}
	if names := mustEvaluate(t, tr, impl.StateFlags{"jumped": true}); !containsName(names, "hint-jump") {
		t.Fatalf("Evaluate of a shown repeatable hint = %v, want hint-jump", names)
	}
	if names := mustEvaluate(t, tr, impl.StateFlags{}); containsName(names, "hint-jump") {
		t.Fatalf("Evaluate without the required flag = %v, want no hint", names)
	}
	if verdict := mustExplain(t, tr, "hint-jump", impl.StateFlags{"jumped": true}); !verdict.Triggerable {
		t.Fatalf("Explain of a shown repeatable hint = %+v, want a pass", verdict)
	}
}

func TestMarkShownIsMonotonicAndIgnoresOlderTick(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "hint-jump", []string{"jumped"}, nil, false)

	mustMarkShown(t, tr, "hint-jump", 50)
	if view := viewByID(t, tr, "hint-jump"); view.LastShownTick != 50 {
		t.Fatalf("LastShownTick = %d after MarkShown(50), want 50", view.LastShownTick)
	}

	mustMarkShown(t, tr, "hint-jump", 20)
	view := viewByID(t, tr, "hint-jump")
	if !view.Shown || view.LastShownTick != 50 {
		t.Fatalf("record after an older tick = %+v, want shown with tick 50", view)
	}

	mustMarkShown(t, tr, "hint-jump", 50)
	if got := viewByID(t, tr, "hint-jump").LastShownTick; got != 50 {
		t.Fatalf("LastShownTick = %d after a repeated tick, want 50", got)
	}
	if err := tr.MarkShown("missing", 1); !errors.Is(err, impl.ErrHintUnknown) {
		t.Fatalf("MarkShown on an unknown hint error = %v, want ErrHintUnknown", err)
	}
}

func TestResetClearsShowState(t *testing.T) {
	tr := newHintTrigger(t, 4)
	mustRegister(t, tr, "open-map", []string{"moved"}, nil, true)
	mustMarkShown(t, tr, "open-map", 42)

	if names := mustEvaluate(t, tr, impl.StateFlags{"moved": true}); containsName(names, "open-map") {
		t.Fatalf("Evaluate after MarkShown = %v, want the one-shot hint suppressed", names)
	}
	if err := tr.Reset("open-map"); err != nil {
		t.Fatalf("Reset(open-map) failed: %v", err)
	}
	shown, err := tr.Shown("open-map")
	if err != nil {
		t.Fatalf("Shown(open-map) after Reset failed: %v", err)
	}
	if shown {
		t.Fatal("Shown(open-map) = true after Reset")
	}
	if view := viewByID(t, tr, "open-map"); view.LastShownTick != 0 {
		t.Fatalf("LastShownTick = %d after Reset, want 0", view.LastShownTick)
	}
	if names := mustEvaluate(t, tr, impl.StateFlags{"moved": true}); !containsName(names, "open-map") {
		t.Fatalf("Evaluate after Reset = %v, want open-map", names)
	}
	if err := tr.Reset("open-map"); err != nil {
		t.Fatalf("repeated Reset failed: %v", err)
	}
	if err := tr.Reset("missing"); !errors.Is(err, impl.ErrHintUnknown) {
		t.Fatalf("Reset on an unknown hint error = %v, want ErrHintUnknown", err)
	}
}

func TestSnapshotRestorePreservesHintsAndShowState(t *testing.T) {
	tr := newHintTrigger(t, 8)
	mustRegister(t, tr, "open-map", []string{"moved", "opened_map"}, []string{"paused"}, true)
	mustRegister(t, tr, "hint-jump", []string{"jumped"}, nil, false)
	mustMarkShown(t, tr, "open-map", 30)
	mustMarkShown(t, tr, "hint-jump", 10)

	data, err := tr.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	stateClosed := impl.StateFlags{"moved": true, "opened_map": true}
	if names := mustEvaluate(t, tr, stateClosed); len(names) != 0 {
		t.Fatalf("Evaluate before Restore = %v, want the shown one-shot hint suppressed", names)
	}
	stateOpen := impl.StateFlags{"moved": true, "opened_map": true, "jumped": true}
	if names := mustEvaluate(t, tr, stateOpen); len(names) != 1 || names[0] != "hint-jump" {
		t.Fatalf("Evaluate before Restore = %v, want [hint-jump]", names)
	}

	if err := tr.Restore([]byte("{broken")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if views := tr.Hints(); len(views) != 2 {
		t.Fatalf("Hints() after a rejected Restore returned %d views, want 2", len(views))
	}
	if names := mustEvaluate(t, tr, stateOpen); len(names) != 1 || names[0] != "hint-jump" {
		t.Fatalf("Evaluate after a rejected Restore = %v, want [hint-jump]", names)
	}

	restored := newHintTrigger(t, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Hints(), tr.Hints()) {
		t.Fatalf("restored Hints() = %+v, want %+v", restored.Hints(), tr.Hints())
	}
	if names := mustEvaluate(t, restored, stateClosed); len(names) != 0 {
		t.Fatalf("restored Evaluate with the closed state = %v, want no hint", names)
	}
	if names := mustEvaluate(t, restored, stateOpen); len(names) != 1 || names[0] != "hint-jump" {
		t.Fatalf("restored Evaluate with the open state = %v, want [hint-jump]", names)
	}
	for _, id := range []string{"open-map", "hint-jump"} {
		shown, err := restored.Shown(id)
		if err != nil {
			t.Fatalf("restored Shown(%q) failed: %v", id, err)
		}
		if !shown {
			t.Fatalf("restored Shown(%q) = false, want the saved display record", id)
		}
	}
	if got := viewByID(t, restored, "open-map").LastShownTick; got != 30 {
		t.Fatalf("restored open-map LastShownTick = %d, want 30", got)
	}
	if got := viewByID(t, restored, "hint-jump").LastShownTick; got != 10 {
		t.Fatalf("restored hint-jump LastShownTick = %d, want 10", got)
	}
	if verdict := mustExplain(t, restored, "open-map", stateClosed); verdict.Triggerable {
		t.Fatalf("restored Explain = %+v, want the one-shot hint blocked", verdict)
	}
}

func TestConcurrentRegisterMarkShownAndEvaluate(t *testing.T) {
	const workers = 16
	const readers = 4
	tr := newHintTrigger(t, workers+8)

	start := make(chan struct{})
	problems := make(chan error, workers+readers+8)

	var writers sync.WaitGroup
	for i := 0; i < workers; i++ {
		writers.Add(1)
		go func(i int) {
			defer writers.Done()
			<-start
			id := fmt.Sprintf("hint-%02d", i)
			once := i%2 == 0
			if err := tr.Register(id, []string{"moved"}, nil, once); err != nil {
				problems <- fmt.Errorf("concurrent Register(%q) failed: %w", id, err)
				return
			}
			if err := tr.MarkShown(id, int64(i+1)); err != nil {
				problems <- fmt.Errorf("concurrent MarkShown(%q) failed: %w", id, err)
				return
			}
			names := tr.Evaluate(impl.StateFlags{"moved": true})
			found := containsName(names, id)
			if once && found {
				problems <- fmt.Errorf("shown one-shot hint %q is still offered", id)
				return
			}
			if !once && !found {
				problems <- fmt.Errorf("repeatable hint %q disappeared from evaluation", id)
				return
			}
		}(i)
	}

	var audience sync.WaitGroup
	for i := 0; i < readers; i++ {
		audience.Add(1)
		go func() {
			defer audience.Done()
			<-start
			for round := 0; round < 50; round++ {
				_ = tr.Evaluate(impl.StateFlags{"moved": true})
				for _, view := range tr.Hints() {
					if view.ID == "" || view.Sequence < 1 || len(view.Required) == 0 {
						problems <- fmt.Errorf("observed a half-registered hint %+v", view)
						return
					}
				}
				runtime.Gosched()
			}
		}()
	}

	close(start)
	writers.Wait()
	audience.Wait()
	close(problems)
	for err := range problems {
		t.Fatal(err)
	}

	views := tr.Hints()
	if len(views) != workers {
		t.Fatalf("Hints() returned %d views, want %d", len(views), workers)
	}
	seen := map[int]bool{}
	for _, view := range views {
		if seen[view.Sequence] {
			t.Fatalf("sequence %d is assigned twice", view.Sequence)
		}
		seen[view.Sequence] = true
	}
	for seq := 1; seq <= workers; seq++ {
		if !seen[seq] {
			t.Fatalf("sequence %d is missing after concurrent registration", seq)
		}
	}
	stats := tr.Stats()
	if stats.Hints != workers || stats.Shown != workers || stats.Once != workers/2 {
		t.Fatalf("Stats after concurrent work = %+v, want %d hints, %d shown, %d one-shot", stats, workers, workers, workers/2)
	}
}
