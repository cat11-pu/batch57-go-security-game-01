package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-10"
)

func newMigrator(t *testing.T) *impl.ImeSwitchMigrator {
	t.Helper()
	m := impl.NewImeSwitchMigrator()
	if m == nil {
		t.Fatal("NewImeSwitchMigrator returned nil")
	}
	return m
}

func mustSwitch(t *testing.T, m *impl.ImeSwitchMigrator, owner, imeID string) impl.MigrateReport {
	t.Helper()
	report, err := m.Switch(owner, imeID)
	if err != nil {
		t.Fatalf("Switch(%q, %q) failed: %v", owner, imeID, err)
	}
	return report
}

func mustAppend(t *testing.T, m *impl.ImeSwitchMigrator, genID int, text string) {
	t.Helper()
	if err := m.Append(genID, text); err != nil {
		t.Fatalf("Append(%d, %q) failed: %v", genID, text, err)
	}
}

func activeGen(t *testing.T, m *impl.ImeSwitchMigrator, owner string) int {
	t.Helper()
	genID, err := m.Active(owner)
	if err != nil {
		t.Fatalf("Active(%q) failed: %v", owner, err)
	}
	return genID
}

// restoreActive prepares a migrator whose owner already holds one live
// generation, optionally with pending composition text and committed history.
func restoreActive(t *testing.T, genID int, imeID, owner, buffer string, history []string) *impl.ImeSwitchMigrator {
	t.Helper()
	m := newMigrator(t)
	snapshot := impl.Snapshot{
		Generations: []impl.GenerationView{{
			GenID:  genID,
			ImeID:  imeID,
			Owner:  owner,
			Buffer: buffer,
			Valid:  true,
		}},
		Owners:    []impl.OwnerView{{Owner: owner, Active: genID}},
		History:   map[string][]string{},
		Watermark: genID - 1,
	}
	if len(history) > 0 {
		snapshot.History[owner] = append([]string(nil), history...)
	}
	if err := m.Restore(snapshot); err != nil {
		t.Fatalf("Restore of the prepared snapshot failed: %v", err)
	}
	return m
}

func TestNewGenerationIDsMonotonicAndAttributed(t *testing.T) {
	m := newMigrator(t)
	first := m.NewGeneration("pinyin")
	second := m.NewGeneration("kana")
	if first <= 0 {
		t.Fatalf("NewGeneration(pinyin) = %d, want a positive generation number", first)
	}
	if second <= first {
		t.Fatalf("NewGeneration(kana) = %d after %d, want a strictly increasing number", second, first)
	}

	snapshot, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	attributed := map[int]string{}
	for _, view := range snapshot.Generations {
		attributed[view.GenID] = view.ImeID
	}
	if attributed[first] != "pinyin" || attributed[second] != "kana" {
		t.Fatalf("generation attribution = %+v, want %d->pinyin and %d->kana", attributed, first, second)
	}
	if stats := m.Stats(); stats.Generations != 2 {
		t.Fatalf("Stats after two generations = %+v, want Generations=2", stats)
	}
}

func TestUnknownGenerationRejected(t *testing.T) {
	m := newMigrator(t)
	genID := m.NewGeneration("pinyin")
	if genID <= 0 {
		t.Fatalf("NewGeneration returned %d, want a positive generation number", genID)
	}
	for _, id := range []int{0, genID + 500} {
		if err := m.Append(id, "x"); !errors.Is(err, impl.ErrGenerationUnknown) {
			t.Fatalf("Append(%d) error = %v, want ErrGenerationUnknown", id, err)
		}
		if _, err := m.Commit(id); !errors.Is(err, impl.ErrGenerationUnknown) {
			t.Fatalf("Commit(%d) error = %v, want ErrGenerationUnknown", id, err)
		}
		if err := m.Carry(id, "x"); !errors.Is(err, impl.ErrGenerationUnknown) {
			t.Fatalf("Carry(%d) error = %v, want ErrGenerationUnknown", id, err)
		}
		if dropped := m.Drop(id); dropped != 0 {
			t.Fatalf("Drop(%d) = %d, want 0", id, dropped)
		}
	}
}

func TestSwitchBindsOwnerAndReports(t *testing.T) {
	m := newMigrator(t)
	report := mustSwitch(t, m, "chat", "pinyin")
	if report.From != 0 {
		t.Fatalf("first switch report.From = %d, want 0", report.From)
	}
	if report.To <= 0 {
		t.Fatalf("first switch report.To = %d, want a positive generation number", report.To)
	}
	if report.Carried != 0 || report.Dropped != 0 {
		t.Fatalf("first switch report = %+v, want no carried or dropped text", report)
	}
	if active := activeGen(t, m, "chat"); active != report.To {
		t.Fatalf("Active(chat) = %d, want %d", active, report.To)
	}
	if _, err := m.Active("nobody"); !errors.Is(err, impl.ErrGenerationUnknown) {
		t.Fatalf("Active(nobody) error = %v, want ErrGenerationUnknown", err)
	}
	if stats := m.Stats(); stats.Active != 1 || stats.Generations != 1 {
		t.Fatalf("Stats after the first switch = %+v, want one active generation", stats)
	}
}

func TestSwitchResetsCandidatePageAndRetiresOldGeneration(t *testing.T) {
	m := restoreActive(t, 7, "pinyin", "chat", "", []string{"old"})
	report := mustSwitch(t, m, "chat", "kana")
	if report.From != 7 {
		t.Fatalf("switch report.From = %d, want 7", report.From)
	}
	if report.To <= 7 {
		t.Fatalf("switch report.To = %d, want a number above 7", report.To)
	}
	if active := activeGen(t, m, "chat"); active != report.To {
		t.Fatalf("Active(chat) = %d, want %d", active, report.To)
	}
	if _, err := m.Commit(report.To); !errors.Is(err, impl.ErrCompositionEmpty) {
		t.Fatalf("Commit of the reset generation error = %v, want ErrCompositionEmpty", err)
	}
	history := m.History("chat")
	if len(history) != 1 || history[0] != "old" {
		t.Fatalf("History(chat) after the switch = %v, want only the committed text", history)
	}
	if err := m.Append(7, "x"); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Append to the retired generation error = %v, want ErrGenerationStale", err)
	}
}

func TestAppendAndCommitRoundTrip(t *testing.T) {
	m := newMigrator(t)
	report := mustSwitch(t, m, "chat", "pinyin")
	mustAppend(t, m, report.To, "ni")
	mustAppend(t, m, report.To, "hao")
	text, err := m.Commit(report.To)
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if text != "nihao" {
		t.Fatalf("Commit = %q, want %q", text, "nihao")
	}
	if _, err := m.Commit(report.To); !errors.Is(err, impl.ErrCompositionEmpty) {
		t.Fatalf("second Commit error = %v, want ErrCompositionEmpty", err)
	}
	history := m.History("chat")
	if len(history) != 1 || history[0] != "nihao" {
		t.Fatalf("History(chat) = %v, want one %q entry", history, "nihao")
	}
}

func TestCommitEmptyComposition(t *testing.T) {
	m := newMigrator(t)
	report := mustSwitch(t, m, "chat", "pinyin")
	if _, err := m.Commit(report.To); !errors.Is(err, impl.ErrCompositionEmpty) {
		t.Fatalf("Commit of an empty buffer error = %v, want ErrCompositionEmpty", err)
	}
	if history := m.History("chat"); len(history) != 0 {
		t.Fatalf("History(chat) after an empty Commit = %v, want no entries", history)
	}
}

func TestHistoryKeepsCommittedOrder(t *testing.T) {
	m := newMigrator(t)
	report := mustSwitch(t, m, "chat", "pinyin")
	mustAppend(t, m, report.To, "one")
	if text, err := m.Commit(report.To); err != nil || text != "one" {
		t.Fatalf("first Commit = %q, %v; want %q, nil", text, err, "one")
	}
	mustAppend(t, m, report.To, "two")
	if text, err := m.Commit(report.To); err != nil || text != "two" {
		t.Fatalf("second Commit = %q, %v; want %q, nil", text, err, "two")
	}
	history := m.History("chat")
	if len(history) != 2 || history[0] != "one" || history[1] != "two" {
		t.Fatalf("History(chat) = %v, want [one two] in commit order", history)
	}
	if other := m.History("nobody"); len(other) != 0 {
		t.Fatalf("History(nobody) = %v, want no entries", other)
	}
}

func TestSwitchCarriesPendingComposition(t *testing.T) {
	m := restoreActive(t, 7, "pinyin", "chat", "ni hao", nil)
	report := mustSwitch(t, m, "chat", "kana")
	if report.From != 7 {
		t.Fatalf("switch report.From = %d, want 7", report.From)
	}
	if report.Carried != 6 {
		t.Fatalf("switch report.Carried = %d, want 6 kept runes", report.Carried)
	}
	if report.To <= 7 {
		t.Fatalf("switch report.To = %d, want a number above 7", report.To)
	}
	text, err := m.Commit(report.To)
	if err != nil {
		t.Fatalf("Commit of the carried composition failed: %v", err)
	}
	if text != "ni hao" {
		t.Fatalf("Commit of the carried composition = %q, want %q", text, "ni hao")
	}
	history := m.History("chat")
	if len(history) != 1 || history[0] != "ni hao" {
		t.Fatalf("History(chat) = %v, want one carried entry", history)
	}
}

func TestCarryRejectsTextPastLimit(t *testing.T) {
	m := newMigrator(t)
	report := mustSwitch(t, m, "chat", "pinyin")
	oversized := strings.Repeat("拼", 80)
	if err := m.Carry(report.To, oversized); !errors.Is(err, impl.ErrCarryLimit) {
		t.Fatalf("Carry of 80 runes error = %v, want ErrCarryLimit", err)
	}
	if _, err := m.Commit(report.To); !errors.Is(err, impl.ErrCompositionEmpty) {
		t.Fatalf("Commit after a rejected Carry error = %v, want ErrCompositionEmpty", err)
	}
	if stats := m.Stats(); stats.Carried != 0 {
		t.Fatalf("Stats after a rejected Carry = %+v, want Carried=0", stats)
	}
}

func TestCarrySameTextIsIdempotent(t *testing.T) {
	m := newMigrator(t)
	report := mustSwitch(t, m, "chat", "pinyin")
	if err := m.Carry(report.To, "abc"); err != nil {
		t.Fatalf("first Carry failed: %v", err)
	}
	if err := m.Carry(report.To, "abc"); err != nil {
		t.Fatalf("second Carry failed: %v", err)
	}
	if carried := m.Stats().Carried; carried != 3 {
		t.Fatalf("Stats.Carried after the same text twice = %d, want 3", carried)
	}
	text, err := m.Commit(report.To)
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if text != "abc" {
		t.Fatalf("Commit = %q, want %q without a duplicated carry", text, "abc")
	}
}

func TestFailedSwitchKeepsOriginalGeneration(t *testing.T) {
	m := newMigrator(t)
	report := mustSwitch(t, m, "chat", "pinyin")
	long := strings.Repeat("长", 40)
	mustAppend(t, m, report.To, long)
	if _, err := m.Switch("chat", "kana"); !errors.Is(err, impl.ErrCarryLimit) {
		t.Fatalf("Switch with an oversized buffer error = %v, want ErrCarryLimit", err)
	}
	if active := activeGen(t, m, "chat"); active != report.To {
		t.Fatalf("Active(chat) after the rejected switch = %d, want %d", active, report.To)
	}
	text, err := m.Commit(report.To)
	if err != nil {
		t.Fatalf("Commit after the rejected switch failed: %v", err)
	}
	if text != long {
		t.Fatalf("Commit after the rejected switch = %q, want the original buffer", text)
	}
}

func TestDropClearsCompositionWithoutHistory(t *testing.T) {
	m := restoreActive(t, 7, "pinyin", "chat", "", nil)
	report := mustSwitch(t, m, "chat", "kana")
	mustAppend(t, m, report.To, "abc")
	if dropped := m.Drop(report.To); dropped != 3 {
		t.Fatalf("Drop = %d, want 3", dropped)
	}
	if _, err := m.Commit(report.To); !errors.Is(err, impl.ErrCompositionEmpty) {
		t.Fatalf("Commit after Drop error = %v, want ErrCompositionEmpty", err)
	}
	if history := m.History("chat"); len(history) != 0 {
		t.Fatalf("History after Drop = %v, want no entries", history)
	}
	snapshot, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snapshot.Watermark != 7 {
		t.Fatalf("snapshot watermark after Drop = %d, want 7", snapshot.Watermark)
	}
}

func TestDropOnRetiredGenerationChangesNothing(t *testing.T) {
	m := restoreActive(t, 7, "pinyin", "chat", "", nil)
	report := mustSwitch(t, m, "chat", "kana")
	if dropped := m.Drop(7); dropped != 0 {
		t.Fatalf("Drop of the retired generation = %d, want 0", dropped)
	}
	if dropped := m.Drop(9999); dropped != 0 {
		t.Fatalf("Drop of an unknown generation = %d, want 0", dropped)
	}
	snapshot, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snapshot.Watermark != 7 {
		t.Fatalf("snapshot watermark = %d, want 7", snapshot.Watermark)
	}
	mustAppend(t, m, report.To, "ok")
	if text, err := m.Commit(report.To); err != nil || text != "ok" {
		t.Fatalf("Commit of the active generation = %q, %v; want %q, nil", text, err, "ok")
	}
}

func TestSnapshotRestoreRoundTripAndValidation(t *testing.T) {
	m := newMigrator(t)
	report := mustSwitch(t, m, "chat", "pinyin")
	mustAppend(t, m, report.To, "nihao")
	snapshot, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snapshot.Watermark != 0 {
		t.Fatalf("snapshot watermark = %d, want 0", snapshot.Watermark)
	}

	restored := newMigrator(t)
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if active := activeGen(t, restored, "chat"); active != report.To {
		t.Fatalf("Active(chat) after Restore = %d, want %d", active, report.To)
	}
	if err := restored.Restore(impl.Snapshot{Watermark: -1}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a negative watermark error = %v, want ErrInvalidSnapshot", err)
	}
	if active := activeGen(t, restored, "chat"); active != report.To {
		t.Fatalf("Active(chat) after a rejected Restore = %d, want %d", active, report.To)
	}
	text, err := restored.Commit(report.To)
	if err != nil {
		t.Fatalf("Commit after Restore failed: %v", err)
	}
	if text != "nihao" {
		t.Fatalf("Commit after Restore = %q, want %q", text, "nihao")
	}
	if history := restored.History("chat"); len(history) != 1 || history[0] != "nihao" {
		t.Fatalf("History(chat) after Restore = %v, want one %q entry", history, "nihao")
	}
	next, err := restored.Switch("chat", "kana")
	if err != nil {
		t.Fatalf("Switch after Restore failed: %v", err)
	}
	if next.To <= report.To {
		t.Fatalf("Switch after Restore issued %d, want a number above %d", next.To, report.To)
	}
}

func TestConcurrentSwitchesLeaveOneWholeActiveState(t *testing.T) {
	m := restoreActive(t, 7, "pinyin", "chat", "", nil)
	type switchResult struct {
		to  int
		err error
	}
	const workers = 8
	start := make(chan struct{})
	results := make(chan switchResult, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			report, err := m.Switch("chat", fmt.Sprintf("ime-%d", i))
			results <- switchResult{to: report.To, err: err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	landed := make([]int, 0, workers)
	for result := range results {
		if result.err == nil {
			landed = append(landed, result.to)
			continue
		}
		if !errors.Is(result.err, impl.ErrSwitchBusy) {
			t.Fatalf("concurrent Switch error = %v, want nil or ErrSwitchBusy", result.err)
		}
	}
	if len(landed) == 0 {
		t.Fatal("every concurrent Switch reported ErrSwitchBusy, want at least one to land")
	}
	active, err := m.Active("chat")
	if err != nil {
		t.Fatalf("Active(chat) after concurrent switches failed: %v", err)
	}
	matched := false
	for _, id := range landed {
		if id == active {
			matched = true
			break
		}
	}
	if !matched {
		t.Fatalf("Active(chat) = %d, want one of the generations that landed %v", active, landed)
	}
	if _, err := m.Commit(active); !errors.Is(err, impl.ErrCompositionEmpty) {
		t.Fatalf("Commit of the empty active generation error = %v, want ErrCompositionEmpty", err)
	}
	if stats := m.Stats(); stats.Active != 1 {
		t.Fatalf("Stats after concurrent switches = %+v, want one active owner", stats)
	}
}
