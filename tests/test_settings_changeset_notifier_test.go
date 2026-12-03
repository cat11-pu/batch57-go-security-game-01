package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-12"
)

func newSettingsNotifier(t *testing.T) *impl.SettingsChangesetNotifier {
	t.Helper()
	n := impl.NewSettingsChangesetNotifier()
	if n == nil {
		t.Fatal("NewSettingsChangesetNotifier returned nil")
	}
	return n
}

func mustSubscribePrefix(t *testing.T, n *impl.SettingsChangesetNotifier, id, prefix string) {
	t.Helper()
	if err := n.Subscribe(id, prefix); err != nil {
		t.Fatalf("Subscribe(%q, %q) failed: %v", id, prefix, err)
	}
}

func mustApplyBatch(t *testing.T, n *impl.SettingsChangesetNotifier, changes ...impl.SettingChange) impl.ApplyReport {
	t.Helper()
	report, err := n.Apply(changes)
	if err != nil {
		t.Fatalf("Apply(%v) failed: %v", changes, err)
	}
	return report
}

type sinkEvent struct {
	id      string
	changes []impl.Change
}

type sinkRecorder struct {
	mu      sync.Mutex
	events  []sinkEvent
	failing map[string]bool
}

func newSinkRecorder() *sinkRecorder {
	return &sinkRecorder{failing: make(map[string]bool)}
}

func (r *sinkRecorder) fail(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failing[id] = true
}

func (r *sinkRecorder) deliver(id string, changes []impl.Change) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failing[id] {
		return fmt.Errorf("observer %s is no longer attached", id)
	}
	copied := make([]impl.Change, len(changes))
	copy(copied, changes)
	r.events = append(r.events, sinkEvent{id: id, changes: copied})
	return nil
}

func (r *sinkRecorder) snapshot() []sinkEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]sinkEvent, len(r.events))
	copy(out, r.events)
	return out
}

func (r *sinkRecorder) ids() []string {
	events := r.snapshot()
	out := make([]string, 0, len(events))
	for _, event := range events {
		out = append(out, event.id)
	}
	return out
}

func (r *sinkRecorder) forObserver(id string) []sinkEvent {
	events := r.snapshot()
	var out []sinkEvent
	for _, event := range events {
		if event.id == id {
			out = append(out, event)
		}
	}
	return out
}

func TestSubscribeRejectsDuplicateRegistrationAndBadPrefix(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-light", "graphics")
	mustSubscribePrefix(t, n, "panel-light", "graphics.shadows")

	if err := n.Subscribe("panel-light", "graphics"); !errors.Is(err, impl.ErrObserverExists) {
		t.Fatalf("duplicate Subscribe error = %v, want ErrObserverExists", err)
	}
	if err := n.Subscribe("panel-sound", ""); !errors.Is(err, impl.ErrPrefixInvalid) {
		t.Fatalf("Subscribe with a blank prefix error = %v, want ErrPrefixInvalid", err)
	}
	for _, prefix := range []string{"graphics..shadows", ".graphics", "graphics/lighting", "graphics "} {
		if err := n.Subscribe("panel-sound", prefix); !errors.Is(err, impl.ErrPrefixInvalid) {
			t.Fatalf("Subscribe with prefix %q error = %v, want ErrPrefixInvalid", prefix, err)
		}
	}

	ids, err := n.Observers("graphics")
	if err != nil {
		t.Fatalf("Observers(graphics) failed: %v", err)
	}
	if len(ids) != 1 || ids[0] != "panel-light" {
		t.Fatalf("Observers(graphics) = %v, want [panel-light]", ids)
	}
}

func TestUnsubscribeRemovesEveryDelivery(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-light", "graphics")
	mustSubscribePrefix(t, n, "panel-sound", "audio")

	if err := n.Unsubscribe("panel-missing"); !errors.Is(err, impl.ErrObserverUnknown) {
		t.Fatalf("Unsubscribe of an unknown id error = %v, want ErrObserverUnknown", err)
	}
	if err := n.Unsubscribe("panel-light"); err != nil {
		t.Fatalf("Unsubscribe(panel-light) failed: %v", err)
	}
	if ids, err := n.Observers("graphics"); err != nil || len(ids) != 0 {
		t.Fatalf("Observers(graphics) after Unsubscribe = %v/%v, want none", ids, err)
	}

	recorder := newSinkRecorder()
	n.SetDelivery(recorder.deliver)
	mustSubscribePrefix(t, n, "panel-light", "graphics")
	if err := n.Unsubscribe("panel-light"); err != nil {
		t.Fatalf("second Unsubscribe(panel-light) failed: %v", err)
	}
	mustApplyBatch(t, n,
		impl.SettingChange{Key: "graphics.shadows", Value: "high"},
		impl.SettingChange{Key: "audio.volume", Value: "60"},
	)
	got := recorder.ids()
	if len(got) != 1 || got[0] != "panel-sound" {
		t.Fatalf("deliveries after Unsubscribe = %v, want [panel-sound]", got)
	}
}

func TestApplyNotifiesOnlyPrefixMatchingObservers(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-graphics", "graphics")
	mustSubscribePrefix(t, n, "panel-audio", "audio")
	mustSubscribePrefix(t, n, "panel-volume", "audio.volume")
	mustSubscribePrefix(t, n, "panel-shadow", "graphics.shadow")

	recorder := newSinkRecorder()
	n.SetDelivery(recorder.deliver)
	report := mustApplyBatch(t, n,
		impl.SettingChange{Key: "graphics.shadows", Value: "high"},
		impl.SettingChange{Key: "audio.volume", Value: "60"},
		impl.SettingChange{Key: "ui.scale", Value: "1.25"},
	)

	if report.ApplyID != 1 || report.Changed != 3 {
		t.Fatalf("report = %+v, want apply 1 with 3 changes", report)
	}
	if report.Notified != 3 || report.Failed != 0 {
		t.Fatalf("report counted %d notified and %d failed, want 3 and 0", report.Notified, report.Failed)
	}

	graphics := recorder.forObserver("panel-graphics")
	if len(graphics) != 1 || len(graphics[0].changes) != 1 {
		t.Fatalf("panel-graphics events = %+v, want one event with one change", graphics)
	}
	if graphics[0].changes[0].Key != "graphics.shadows" {
		t.Fatalf("panel-graphics change = %+v, want graphics.shadows", graphics[0].changes[0])
	}
	audio := recorder.forObserver("panel-audio")
	if len(audio) != 1 || len(audio[0].changes) != 1 || audio[0].changes[0].Key != "audio.volume" {
		t.Fatalf("panel-audio events = %+v, want one audio.volume change", audio)
	}
	volume := recorder.forObserver("panel-volume")
	if len(volume) != 1 || len(volume[0].changes) != 1 || volume[0].changes[0].Key != "audio.volume" {
		t.Fatalf("panel-volume events = %+v, want one audio.volume change", volume)
	}
	if shadow := recorder.forObserver("panel-shadow"); len(shadow) != 0 {
		t.Fatalf("panel-shadow received %+v, want nothing for a longer key segment", shadow)
	}
}

func TestRepeatedIdenticalApplyIsNoChange(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-graphics", "graphics")
	recorder := newSinkRecorder()
	n.SetDelivery(recorder.deliver)

	batch := []impl.SettingChange{{Key: "graphics.shadows", Value: "high"}}
	first := mustApplyBatch(t, n, batch...)
	if first.ApplyID != 1 || first.Changed != 1 {
		t.Fatalf("first report = %+v, want apply 1 with one change", first)
	}

	if _, err := n.Apply(batch); !errors.Is(err, impl.ErrNoChange) {
		t.Fatalf("repeated identical Apply error = %v, want ErrNoChange", err)
	}
	last, ok := n.LastApply()
	if !ok || last.ApplyID != 1 {
		t.Fatalf("LastApply after ErrNoChange = %+v/%v, want apply 1", last, ok)
	}
	stats := n.Stats()
	if stats.Applies != 1 || stats.Notifications != 1 {
		t.Fatalf("Stats after ErrNoChange = %+v, want one apply and one notification", stats)
	}
	if deliveries := len(recorder.snapshot()); deliveries != 1 {
		t.Fatalf("deliveries after ErrNoChange = %d, want 1", deliveries)
	}

	second := mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.shadows", Value: "ultra"})
	if second.ApplyID != 2 {
		t.Fatalf("apply number after a real change = %d, want 2", second.ApplyID)
	}
}

func TestApplyRejectsInvalidBatchWithoutSideEffects(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-graphics", "graphics")
	recorder := newSinkRecorder()
	n.SetDelivery(recorder.deliver)

	mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.shadows", Value: "high"})

	bad := [][]impl.SettingChange{
		{{Key: "", Value: "low"}},
		{{Key: "graphics.shadows", Value: ""}},
		{{Key: "graphics.lighting", Value: "bad\x00value"}},
		{{Key: "graphics.shadows", Value: "low"}, {Key: "graphics/broken", Value: "on"}},
	}
	for _, batch := range bad {
		if _, err := n.Apply(batch); !errors.Is(err, impl.ErrValueInvalid) {
			t.Fatalf("Apply(%v) error = %v, want ErrValueInvalid", batch, err)
		}
	}

	if last, ok := n.LastApply(); !ok || last.ApplyID != 1 {
		t.Fatalf("LastApply after rejected batches = %+v/%v, want apply 1", last, ok)
	}
	if stats := n.Stats(); stats.Applies != 1 || stats.Notifications != 1 {
		t.Fatalf("Stats after rejected batches = %+v, want one apply and one notification", stats)
	}
	if deliveries := len(recorder.snapshot()); deliveries != 1 {
		t.Fatalf("deliveries after rejected batches = %d, want 1", deliveries)
	}
	if ids, err := n.Observers("graphics"); err != nil || len(ids) != 1 {
		t.Fatalf("Observers(graphics) after rejected batches = %v/%v, want one subscription", ids, err)
	}

	report := mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.shadows", Value: "low"})
	if report.ApplyID != 2 {
		t.Fatalf("apply number after a legal batch = %d, want 2", report.ApplyID)
	}
	set, err := n.ChangeSet(report.ApplyID)
	if err != nil {
		t.Fatalf("ChangeSet(%d) failed: %v", report.ApplyID, err)
	}
	if len(set) != 1 || set[0].Old != "high" || set[0].New != "low" {
		t.Fatalf("change set after rejected batches = %+v, want high -> low", set)
	}
}

func TestChangeSetIsSortedAndCopied(t *testing.T) {
	n := newSettingsNotifier(t)
	report := mustApplyBatch(t, n,
		impl.SettingChange{Key: "ui.scale", Value: "1.5"},
		impl.SettingChange{Key: "graphics.shadows", Value: "high"},
		impl.SettingChange{Key: "audio.volume", Value: "40"},
	)
	if report.ApplyID != 1 || report.Changed != 3 {
		t.Fatalf("report = %+v, want apply 1 with 3 changes", report)
	}

	set, err := n.ChangeSet(1)
	if err != nil {
		t.Fatalf("ChangeSet(1) failed: %v", err)
	}
	want := []string{"audio.volume", "graphics.shadows", "ui.scale"}
	if len(set) != len(want) {
		t.Fatalf("change set length = %d, want %d", len(set), len(want))
	}
	for i, key := range want {
		if set[i].Key != key {
			t.Fatalf("change set entry %d = %q, want %q (sorted by key)", i, set[i].Key, key)
		}
		if set[i].Old != "" {
			t.Fatalf("change set old value of %q = %q, want an empty previous value", key, set[i].Old)
		}
	}

	set[0].Key = "tampered.key"
	set[0].New = "tampered"
	again, err := n.ChangeSet(1)
	if err != nil {
		t.Fatalf("second ChangeSet(1) failed: %v", err)
	}
	if again[0].Key != "audio.volume" || again[0].New != "40" {
		t.Fatalf("stored change set was mutated through the returned slice: %+v", again[0])
	}

	for _, applyID := range []int{-1, 0, 2, 99} {
		if _, err := n.ChangeSet(applyID); !errors.Is(err, impl.ErrApplyNotFound) {
			t.Fatalf("ChangeSet(%d) error = %v, want ErrApplyNotFound", applyID, err)
		}
	}
}

func TestDeliveryFailureKeepsSettingsAndIsReported(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-graphics", "graphics")
	mustSubscribePrefix(t, n, "panel-audio", "audio")
	mustSubscribePrefix(t, n, "panel-ui", "ui")

	recorder := newSinkRecorder()
	recorder.fail("panel-audio")
	n.SetDelivery(recorder.deliver)

	report := mustApplyBatch(t, n,
		impl.SettingChange{Key: "graphics.aa", Value: "high"},
		impl.SettingChange{Key: "audio.bb", Value: "30"},
		impl.SettingChange{Key: "ui.cc", Value: "on"},
	)
	if report.Changed != 3 || report.Notified != 2 || report.Failed != 1 {
		t.Fatalf("report = %+v, want 3 changes, 2 notified and 1 failed", report)
	}

	failed := n.Failed()
	if len(failed) != 1 || failed[0] != "panel-audio" {
		t.Fatalf("Failed() = %v, want [panel-audio]", failed)
	}
	last, ok := n.LastApply()
	if !ok || last != report {
		t.Fatalf("LastApply = %+v/%v, want the failed-delivery report %+v", last, ok, report)
	}

	set, err := n.ChangeSet(report.ApplyID)
	if err != nil || len(set) != 3 {
		t.Fatalf("ChangeSet(%d) = %+v/%v, want the three applied changes", report.ApplyID, set, err)
	}
	next := mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.aa", Value: "low"})
	follow, err := n.ChangeSet(next.ApplyID)
	if err != nil {
		t.Fatalf("ChangeSet(%d) failed: %v", next.ApplyID, err)
	}
	if len(follow) != 1 || follow[0].Old != "high" {
		t.Fatalf("follow-up change = %+v, want the failed delivery to keep the committed value", follow)
	}
}

func TestFailedReceiptRecordsObserverOnlyOnce(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-graphics", "graphics")
	recorder := newSinkRecorder()
	recorder.fail("panel-graphics")
	n.SetDelivery(recorder.deliver)

	first := mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.aa", Value: "high"})
	second := mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.aa", Value: "low"})
	if first.Failed != 1 || second.Failed != 1 {
		t.Fatalf("failed counts = %d and %d, want 1 and 1", first.Failed, second.Failed)
	}
	if first.ApplyID != 1 || second.ApplyID != 2 {
		t.Fatalf("apply numbers = %d and %d, want 1 and 2", first.ApplyID, second.ApplyID)
	}

	failed := n.Failed()
	if len(failed) != 1 || failed[0] != "panel-graphics" {
		t.Fatalf("Failed() after two failed deliveries = %v, want a single receipt", failed)
	}
	stats := n.Stats()
	if stats.Applies != 2 || stats.Failures != 2 || stats.Notifications != 0 {
		t.Fatalf("Stats = %+v, want 2 applies, 2 failures and no delivery", stats)
	}
}

func TestDeliveryFollowsRegistrationOrder(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-c", "ui")
	mustSubscribePrefix(t, n, "panel-a", "audio")
	mustSubscribePrefix(t, n, "panel-b", "graphics")

	recorder := newSinkRecorder()
	n.SetDelivery(recorder.deliver)
	report := mustApplyBatch(t, n,
		impl.SettingChange{Key: "audio.volume", Value: "30"},
		impl.SettingChange{Key: "graphics.shadows", Value: "high"},
		impl.SettingChange{Key: "ui.scale", Value: "1.5"},
	)
	if report.Notified != 3 {
		t.Fatalf("notified = %d, want 3", report.Notified)
	}
	got := recorder.ids()
	want := []string{"panel-c", "panel-a", "panel-b"}
	if len(got) != len(want) {
		t.Fatalf("delivery order = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delivery order = %v, want %v", got, want)
		}
	}
	stats := n.Stats()
	if stats.Notifications != 3 || stats.Merged != 0 {
		t.Fatalf("Stats = %+v, want 3 notifications and no merged entries", stats)
	}
}

func TestObserversListsPrefixInRegistrationOrder(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-two", "graphics")
	mustSubscribePrefix(t, n, "panel-one", "graphics")
	mustSubscribePrefix(t, n, "panel-three", "graphics.shadows")
	mustSubscribePrefix(t, n, "panel-four", "audio")

	ids, err := n.Observers("graphics")
	if err != nil {
		t.Fatalf("Observers(graphics) failed: %v", err)
	}
	if len(ids) != 2 || ids[0] != "panel-two" || ids[1] != "panel-one" {
		t.Fatalf("Observers(graphics) = %v, want [panel-two panel-one]", ids)
	}
	shadow, err := n.Observers("graphics.shadows")
	if err != nil {
		t.Fatalf("Observers(graphics.shadows) failed: %v", err)
	}
	if len(shadow) != 1 || shadow[0] != "panel-three" {
		t.Fatalf("Observers(graphics.shadows) = %v, want [panel-three]", shadow)
	}
	if none, err := n.Observers("rendering"); err != nil || len(none) != 0 {
		t.Fatalf("Observers(rendering) = %v/%v, want an empty list", none, err)
	}
	if _, err := n.Observers("graphics..shadows"); !errors.Is(err, impl.ErrPrefixInvalid) {
		t.Fatalf("Observers with a malformed prefix error = %v, want ErrPrefixInvalid", err)
	}
}

func TestLastApplyReportsMostRecentSuccess(t *testing.T) {
	n := newSettingsNotifier(t)
	if _, ok := n.LastApply(); ok {
		t.Fatal("LastApply reported a report before any apply")
	}

	first := mustApplyBatch(t, n, impl.SettingChange{Key: "a.b", Value: "on"})
	got, ok := n.LastApply()
	if !ok || got != first {
		t.Fatalf("LastApply = %+v/%v, want %+v", got, ok, first)
	}
	if _, err := n.Apply([]impl.SettingChange{{Key: "a.b", Value: "on"}}); !errors.Is(err, impl.ErrNoChange) {
		t.Fatalf("no-op Apply error = %v, want ErrNoChange", err)
	}
	got, ok = n.LastApply()
	if !ok || got != first {
		t.Fatalf("LastApply after a no-op Apply = %+v/%v, want the first report", got, ok)
	}

	second := mustApplyBatch(t, n, impl.SettingChange{Key: "a.b", Value: "off"})
	got, ok = n.LastApply()
	if !ok || got != second || got.ApplyID != 2 {
		t.Fatalf("LastApply = %+v/%v, want the second report with apply 2", got, ok)
	}
}

func TestSnapshotRestorePreservesSubscriptionsAndSequence(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-graphics", "graphics")
	mustSubscribePrefix(t, n, "panel-audio", "audio")
	source := newSinkRecorder()
	n.SetDelivery(source.deliver)

	mustApplyBatch(t, n,
		impl.SettingChange{Key: "graphics.shadows", Value: "high"},
		impl.SettingChange{Key: "audio.volume", Value: "30"},
	)
	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newSettingsNotifier(t)
	target := newSinkRecorder()
	restored.SetDelivery(target.deliver)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	ids, err := restored.Observers("graphics")
	if err != nil || len(ids) != 1 || ids[0] != "panel-graphics" {
		t.Fatalf("restored Observers(graphics) = %v/%v, want [panel-graphics]", ids, err)
	}
	last, ok := restored.LastApply()
	if !ok || last.ApplyID != 1 || last.Changed != 2 {
		t.Fatalf("restored LastApply = %+v/%v, want apply 1 with 2 changes", last, ok)
	}
	set, err := restored.ChangeSet(1)
	if err != nil {
		t.Fatalf("restored ChangeSet(1) failed: %v", err)
	}
	if len(set) != 2 || set[0].Key != "audio.volume" || set[1].Key != "graphics.shadows" {
		t.Fatalf("restored change set = %+v, want audio.volume then graphics.shadows", set)
	}
	if stats := restored.Stats(); stats.Applies != 1 || stats.Notifications != 2 {
		t.Fatalf("restored Stats = %+v, want one apply and two notifications", stats)
	}

	if _, err := restored.Apply([]impl.SettingChange{
		{Key: "graphics.shadows", Value: "high"},
		{Key: "audio.volume", Value: "30"},
	}); !errors.Is(err, impl.ErrNoChange) {
		t.Fatalf("Apply of the restored batch error = %v, want ErrNoChange", err)
	}

	report := mustApplyBatch(t, restored,
		impl.SettingChange{Key: "graphics.shadows", Value: "ultra"},
		impl.SettingChange{Key: "audio.volume", Value: "45"},
	)
	if report.ApplyID != 2 || report.Changed != 2 {
		t.Fatalf("report after restore = %+v, want apply 2 with 2 changes", report)
	}
	if deliveries := len(target.snapshot()); deliveries != 2 {
		t.Fatalf("deliveries after restore = %d, want 2", deliveries)
	}
}

func TestRestoreRejectsInvalidSnapshotWithoutStateLoss(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-graphics", "graphics")
	recorder := newSinkRecorder()
	n.SetDelivery(recorder.deliver)
	mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.shadows", Value: "high"})

	if err := n.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := n.Restore([]byte(`{"apply_id":-5}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a negative apply number error = %v, want ErrInvalidSnapshot", err)
	}
	if err := n.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty payload error = %v, want ErrInvalidSnapshot", err)
	}

	ids, err := n.Observers("graphics")
	if err != nil || len(ids) != 1 || ids[0] != "panel-graphics" {
		t.Fatalf("Observers(graphics) after rejected restore = %v/%v, want the subscription intact", ids, err)
	}
	if last, ok := n.LastApply(); !ok || last.ApplyID != 1 {
		t.Fatalf("LastApply after rejected restore = %+v/%v, want apply 1", last, ok)
	}
	report := mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.shadows", Value: "low"})
	if report.ApplyID != 2 {
		t.Fatalf("apply number after rejected restore = %d, want 2", report.ApplyID)
	}
}

func TestResetClearsSubscriptionsCountersAndSequence(t *testing.T) {
	n := newSettingsNotifier(t)
	mustSubscribePrefix(t, n, "panel-graphics", "graphics")
	recorder := newSinkRecorder()
	recorder.fail("panel-graphics")
	n.SetDelivery(recorder.deliver)
	mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.shadows", Value: "high"})
	mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.shadows", Value: "low"})

	n.Reset()

	if ids, err := n.Observers("graphics"); err != nil || len(ids) != 0 {
		t.Fatalf("Observers(graphics) after Reset = %v/%v, want none", ids, err)
	}
	if _, ok := n.LastApply(); ok {
		t.Fatal("LastApply still reports a report after Reset")
	}
	if stats := n.Stats(); stats != (impl.NotifierStats{}) {
		t.Fatalf("Stats after Reset = %+v, want all zero", stats)
	}
	if failed := n.Failed(); len(failed) != 0 {
		t.Fatalf("Failed() after Reset = %v, want none", failed)
	}
	if _, err := n.ChangeSet(1); !errors.Is(err, impl.ErrApplyNotFound) {
		t.Fatalf("ChangeSet(1) after Reset error = %v, want ErrApplyNotFound", err)
	}

	mustSubscribePrefix(t, n, "panel-graphics", "graphics")
	report := mustApplyBatch(t, n, impl.SettingChange{Key: "graphics.shadows", Value: "high"})
	if report.ApplyID != 1 {
		t.Fatalf("apply number after Reset = %d, want 1", report.ApplyID)
	}
}

func TestConcurrentApplyNeverExposesHalfState(t *testing.T) {
	n := newSettingsNotifier(t)
	recorder := newSinkRecorder()
	n.SetDelivery(recorder.deliver)
	for i := 0; i < 4; i++ {
		mustSubscribePrefix(t, n, fmt.Sprintf("panel-w%d", i), fmt.Sprintf("w%d", i))
	}

	const writers = 4
	const rounds = 50
	start := make(chan struct{})
	var work sync.WaitGroup
	for w := 0; w < writers; w++ {
		work.Add(1)
		go func(writer int) {
			defer work.Done()
			<-start
			prefix := fmt.Sprintf("w%d", writer)
			for round := 0; round < rounds; round++ {
				change := impl.SettingChange{
					Key:   fmt.Sprintf("%s.k%d", prefix, round),
					Value: fmt.Sprintf("%d", round%50+1),
				}
				if _, err := n.Apply([]impl.SettingChange{change}); err != nil {
					t.Errorf("concurrent Apply(%s) failed: %v", change.Key, err)
					return
				}
			}
		}(w)
	}

	problems := make(chan error, 16)
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for r := 0; r < 3; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				report, ok := n.LastApply()
				if !ok {
					continue
				}
				set, err := n.ChangeSet(report.ApplyID)
				if err != nil {
					problems <- fmt.Errorf("apply %d is visible without its change set: %v", report.ApplyID, err)
					return
				}
				if len(set) != report.Changed {
					problems <- fmt.Errorf("apply %d reports %d changes but stores %d", report.ApplyID, report.Changed, len(set))
					return
				}
			}
		}()
	}

	close(start)
	work.Wait()
	close(stop)
	readers.Wait()
	close(problems)
	for err := range problems {
		t.Fatal(err)
	}

	total := writers * rounds
	stats := n.Stats()
	if stats.Applies != total {
		t.Fatalf("Stats.Applies = %d, want %d", stats.Applies, total)
	}
	if stats.Notifications != total {
		t.Fatalf("Stats.Notifications = %d, want %d", stats.Notifications, total)
	}
	for applyID := 1; applyID <= total; applyID++ {
		set, err := n.ChangeSet(applyID)
		if err != nil {
			t.Fatalf("ChangeSet(%d) failed: %v", applyID, err)
		}
		if len(set) != 1 || set[0].Old != "" {
			t.Fatalf("ChangeSet(%d) = %+v, want exactly one new key", applyID, set)
		}
	}
	if _, err := n.ChangeSet(total + 1); !errors.Is(err, impl.ErrApplyNotFound) {
		t.Fatalf("ChangeSet(%d) error = %v, want ErrApplyNotFound", total+1, err)
	}
	if deliveries := len(recorder.snapshot()); deliveries != total {
		t.Fatalf("deliveries = %d, want %d", deliveries, total)
	}
}
