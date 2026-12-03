package task

import (
	"bytes"
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-09"
)

func newSlotmap(t *testing.T, slots, budget int) *impl.RedisSlotmapVersion {
	t.Helper()
	m := impl.NewRedisSlotmapVersion(slots, budget)
	if m == nil {
		t.Fatal("NewRedisSlotmapVersion returned nil")
	}
	return m
}

func ownersOf(count int, prefix string) []string {
	owners := make([]string, count)
	for i := range owners {
		owners[i] = prefix
	}
	return owners
}

func TestConstructorKeepsSlotRangeAndDefaults(t *testing.T) {
	zero := newSlotmap(t, 0, 2)
	if got := zero.SlotCount(); got != impl.DefaultSlotCount {
		t.Fatalf("SlotCount for a zero count = %d, want %d", got, impl.DefaultSlotCount)
	}
	negative := newSlotmap(t, -5, -2)
	if got := negative.SlotCount(); got != impl.DefaultSlotCount {
		t.Fatalf("SlotCount for a negative count = %d, want %d", got, impl.DefaultSlotCount)
	}
	small := newSlotmap(t, 5, 1)
	if got := small.SlotCount(); got != 5 {
		t.Fatalf("SlotCount(5) = %d, want 5", got)
	}
	if got := small.Version(); got != 0 {
		t.Fatalf("fresh map version = %d, want 0", got)
	}
	if _, err := small.OwnerOf(-1); !errors.Is(err, impl.ErrSlotOutOfRange) {
		t.Fatalf("OwnerOf(-1) error = %v, want ErrSlotOutOfRange", err)
	}
	if _, err := small.OwnerOf(5); !errors.Is(err, impl.ErrSlotOutOfRange) {
		t.Fatalf("OwnerOf(slot count) error = %v, want ErrSlotOutOfRange", err)
	}
	if _, err := small.OwnerOf(0); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("OwnerOf on an unloaded slot error = %v, want ErrSlotUnassigned", err)
	}
	if got, want := small.Unassigned(), []int{0, 1, 2, 3, 4}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Unassigned of a fresh map = %v, want %v", got, want)
	}
}

func TestLoadFullAssignsEverySlot(t *testing.T) {
	m := newSlotmap(t, 4, 2)
	owners := []string{"node-a", "node-b", "node-c", "node-d"}
	if err := m.LoadFull(owners, 3); err != nil {
		t.Fatalf("LoadFull failed: %v", err)
	}
	if got := m.Version(); got != 3 {
		t.Fatalf("version after LoadFull = %d, want 3", got)
	}
	for slot, want := range owners {
		got, err := m.OwnerOf(slot)
		if err != nil {
			t.Fatalf("OwnerOf(%d) failed: %v", slot, err)
		}
		if got != want {
			t.Fatalf("OwnerOf(%d) = %q, want %q", slot, got, want)
		}
	}
	if got := m.Unassigned(); len(got) != 0 {
		t.Fatalf("Unassigned after a full load = %v, want none", got)
	}
	stats := m.Stats()
	if stats.Slots != 4 || stats.Assigned != 4 || stats.Unassigned != 0 || stats.Version != 3 {
		t.Fatalf("Stats after a full load = %+v", stats)
	}
	if stats.VersionRejects != 0 || stats.BudgetRejects != 0 {
		t.Fatalf("refusal counters after a full load = %+v, want zero", stats)
	}
}

func TestLoadFullRejectsIncompleteTable(t *testing.T) {
	m := newSlotmap(t, 4, 2)
	if err := m.LoadFull([]string{"a", "b", "c", "d"}, 5); err != nil {
		t.Fatalf("initial LoadFull failed: %v", err)
	}
	if err := m.LoadFull([]string{"a", "b", "c"}, 6); !errors.Is(err, impl.ErrMapIncomplete) {
		t.Fatalf("LoadFull with a short table error = %v, want ErrMapIncomplete", err)
	}
	if err := m.LoadFull([]string{"a", "b", "", "d"}, 6); !errors.Is(err, impl.ErrMapIncomplete) {
		t.Fatalf("LoadFull with an empty owner error = %v, want ErrMapIncomplete", err)
	}
	if err := m.LoadFull([]string{"a", "b", "c", "d"}, 0); !errors.Is(err, impl.ErrMapIncomplete) {
		t.Fatalf("LoadFull with a zero version error = %v, want ErrMapIncomplete", err)
	}
	if got := m.Version(); got != 5 {
		t.Fatalf("version after refused loads = %d, want the untouched 5", got)
	}
	for slot, want := range []string{"a", "b", "c", "d"} {
		got, err := m.OwnerOf(slot)
		if err != nil || got != want {
			t.Fatalf("OwnerOf(%d) after refused loads = (%q, %v), want %q", slot, got, err, want)
		}
	}
	if stats := m.Stats(); stats.VersionRejects != 0 || stats.Assigned != 4 {
		t.Fatalf("Stats after refused loads = %+v, want the old table without version refusals", stats)
	}
}

func TestLoadFullRejectsStaleVersion(t *testing.T) {
	m := newSlotmap(t, 4, 2)
	if err := m.LoadFull([]string{"a", "b", "c", "d"}, 5); err != nil {
		t.Fatalf("initial LoadFull failed: %v", err)
	}
	if err := m.LoadFull([]string{"w", "x", "y", "z"}, 4); !errors.Is(err, impl.ErrVersionStale) {
		t.Fatalf("LoadFull with an older version error = %v, want ErrVersionStale", err)
	}
	if got := m.Version(); got != 5 {
		t.Fatalf("version after a stale load = %d, want 5", got)
	}
	for slot, want := range []string{"a", "b", "c", "d"} {
		got, err := m.OwnerOf(slot)
		if err != nil || got != want {
			t.Fatalf("OwnerOf(%d) after a stale load = (%q, %v), want %q", slot, got, err, want)
		}
	}
	if stats := m.Stats(); stats.VersionRejects != 1 || stats.Version != 5 {
		t.Fatalf("Stats after a stale load = %+v, want one version refusal at version 5", stats)
	}
}

func TestLoadFullEqualVersionIdenticalIsIdempotent(t *testing.T) {
	m := newSlotmap(t, 3, 2)
	owners := []string{"a", "b", "c"}
	if err := m.LoadFull(owners, 5); err != nil {
		t.Fatalf("first LoadFull failed: %v", err)
	}
	if err := m.LoadFull(owners, 5); err != nil {
		t.Fatalf("repeated LoadFull at the same version failed: %v", err)
	}
	if got := m.Version(); got != 5 {
		t.Fatalf("version after a repeated load = %d, want 5", got)
	}
	if stats := m.Stats(); stats.VersionRejects != 0 || stats.Assigned != 3 {
		t.Fatalf("Stats after a repeated load = %+v", stats)
	}
}

func TestApplyMovedAdvancesVersionForOneSlot(t *testing.T) {
	m := newSlotmap(t, 4, 2)
	if err := m.LoadFull([]string{"a", "b", "c", "d"}, 2); err != nil {
		t.Fatalf("initial LoadFull failed: %v", err)
	}
	if err := m.ApplyMoved(1, "node-x", 6); err != nil {
		t.Fatalf("ApplyMoved failed: %v", err)
	}
	if got := m.Version(); got != 6 {
		t.Fatalf("version after ApplyMoved = %d, want 6", got)
	}
	if got, err := m.OwnerOf(1); err != nil || got != "node-x" {
		t.Fatalf("OwnerOf(1) after ApplyMoved = (%q, %v), want node-x", got, err)
	}
	for slot, want := range []string{"a", "b", "c", "d"} {
		if slot == 1 {
			continue
		}
		got, err := m.OwnerOf(slot)
		if err != nil || got != want {
			t.Fatalf("OwnerOf(%d) after ApplyMoved = (%q, %v), want %q", slot, got, err, want)
		}
	}
	if err := m.ApplyMoved(4, "node-y", 7); !errors.Is(err, impl.ErrSlotOutOfRange) {
		t.Fatalf("ApplyMoved on an out-of-range slot error = %v, want ErrSlotOutOfRange", err)
	}
	if err := m.ApplyMoved(-1, "node-y", 7); !errors.Is(err, impl.ErrSlotOutOfRange) {
		t.Fatalf("ApplyMoved on a negative slot error = %v, want ErrSlotOutOfRange", err)
	}
	if got := m.Version(); got != 6 {
		t.Fatalf("version after refused moves = %d, want 6", got)
	}
}

func TestApplyMovedRejectsStaleVersion(t *testing.T) {
	m := newSlotmap(t, 4, 2)
	if err := m.LoadFull([]string{"a", "b", "c", "d"}, 5); err != nil {
		t.Fatalf("initial LoadFull failed: %v", err)
	}
	if err := m.ApplyMoved(3, "node-x", 4); !errors.Is(err, impl.ErrVersionStale) {
		t.Fatalf("ApplyMoved with an older version error = %v, want ErrVersionStale", err)
	}
	if got := m.Version(); got != 5 {
		t.Fatalf("version after a stale move = %d, want 5", got)
	}
	if got, err := m.OwnerOf(3); err != nil || got != "d" {
		t.Fatalf("OwnerOf(3) after a stale move = (%q, %v), want d", got, err)
	}
	if stats := m.Stats(); stats.VersionRejects != 1 {
		t.Fatalf("version refusals after a stale move = %d, want 1", stats.VersionRejects)
	}
}

func TestApplyMovedEqualVersionSameValueIsIdempotent(t *testing.T) {
	m := newSlotmap(t, 3, 2)
	if err := m.LoadFull([]string{"a", "b", "c"}, 5); err != nil {
		t.Fatalf("initial LoadFull failed: %v", err)
	}
	if err := m.ApplyMoved(2, "c", 5); err != nil {
		t.Fatalf("idempotent ApplyMoved failed: %v", err)
	}
	if err := m.ApplyMoved(2, "c", 5); err != nil {
		t.Fatalf("repeated idempotent ApplyMoved failed: %v", err)
	}
	if got := m.Version(); got != 5 {
		t.Fatalf("version after idempotent moves = %d, want 5", got)
	}
	if got, err := m.OwnerOf(2); err != nil || got != "c" {
		t.Fatalf("OwnerOf(2) after idempotent moves = (%q, %v), want c", got, err)
	}
	if stats := m.Stats(); stats.VersionRejects != 0 {
		t.Fatalf("version refusals after idempotent moves = %d, want 0", stats.VersionRejects)
	}
}

func TestOwnerOfUnassignedSlotReportsUnassigned(t *testing.T) {
	m := newSlotmap(t, 5, 2)
	if err := m.ApplyMoved(2, "node-a", 4); err != nil {
		t.Fatalf("ApplyMoved on an unloaded map failed: %v", err)
	}
	if got := m.Version(); got != 4 {
		t.Fatalf("version after the first move = %d, want 4", got)
	}
	if got, err := m.OwnerOf(2); err != nil || got != "node-a" {
		t.Fatalf("OwnerOf(2) after the first move = (%q, %v), want node-a", got, err)
	}
	if _, err := m.OwnerOf(0); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("OwnerOf on an unassigned slot error = %v, want ErrSlotUnassigned", err)
	}
	if _, err := m.OwnerOf(4); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("OwnerOf on another unassigned slot error = %v, want ErrSlotUnassigned", err)
	}
	if _, err := m.OwnerOf(5); !errors.Is(err, impl.ErrSlotOutOfRange) {
		t.Fatalf("OwnerOf on an out-of-range slot error = %v, want ErrSlotOutOfRange", err)
	}
	stats := m.Stats()
	if stats.Slots != 5 || stats.Assigned != 1 || stats.Unassigned != 4 || stats.Version != 4 {
		t.Fatalf("Stats after one move = %+v", stats)
	}
}

func TestUnassignedListIsSortedAndComplete(t *testing.T) {
	m := newSlotmap(t, 6, 1)
	if got, want := m.Unassigned(), []int{0, 1, 2, 3, 4, 5}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Unassigned before any load = %v, want %v", got, want)
	}
	if err := m.ApplyMoved(4, "node-a", 2); err != nil {
		t.Fatalf("ApplyMoved(4) failed: %v", err)
	}
	if got, want := m.Unassigned(), []int{0, 1, 2, 3, 5}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Unassigned after one move = %v, want %v", got, want)
	}
	if err := m.ApplyMoved(1, "node-b", 3); err != nil {
		t.Fatalf("ApplyMoved(1) failed: %v", err)
	}
	if got, want := m.Unassigned(), []int{0, 2, 3, 5}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Unassigned after two moves = %v, want %v", got, want)
	}
	if err := m.LoadFull(ownersOf(6, "node-c"), 4); err != nil {
		t.Fatalf("LoadFull after partial moves failed: %v", err)
	}
	if got := m.Unassigned(); len(got) != 0 {
		t.Fatalf("Unassigned after a full load = %v, want none", got)
	}
}

func TestRedirectBudgetChargeAndRelease(t *testing.T) {
	m := newSlotmap(t, 6, 3)
	first := m.BeginRequest()
	second := m.BeginRequest()
	if first <= 0 || second <= 0 {
		t.Fatalf("BeginRequest returned non-positive numbers %d and %d", first, second)
	}
	if first == second {
		t.Fatalf("BeginRequest returned the same number %d twice", first)
	}
	for i := 0; i < 3; i++ {
		if err := m.ChargeRedirect(first); err != nil {
			t.Fatalf("redirect %d inside the budget failed: %v", i+1, err)
		}
	}
	if err := m.ChargeRedirect(second); err != nil {
		t.Fatalf("first redirect of the second request failed: %v", err)
	}
	if err := m.ReleaseRequest(first); err != nil {
		t.Fatalf("ReleaseRequest failed: %v", err)
	}
	if err := m.ChargeRedirect(first); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("redirect after release error = %v, want ErrSlotUnassigned", err)
	}
	if err := m.ReleaseRequest(first); err != nil {
		t.Fatalf("repeated ReleaseRequest failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := m.ChargeRedirect(second); err != nil {
			t.Fatalf("redirect %d of the second request after the first release failed: %v", i+2, err)
		}
	}
	if stats := m.Stats(); stats.BudgetRejects != 0 {
		t.Fatalf("budget refusals after in-budget charges = %d, want 0", stats.BudgetRejects)
	}
}

func TestUnknownRequestChargeAndRelease(t *testing.T) {
	m := newSlotmap(t, 4, 2)
	if err := m.ChargeRedirect(7); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("ChargeRedirect on an unknown request error = %v, want ErrSlotUnassigned", err)
	}
	if err := m.ReleaseRequest(7); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("ReleaseRequest on an unknown request error = %v, want ErrSlotUnassigned", err)
	}
	req := m.BeginRequest()
	if req <= 0 {
		t.Fatalf("BeginRequest returned %d", req)
	}
	if err := m.ChargeRedirect(8); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("ChargeRedirect on a still unknown request error = %v, want ErrSlotUnassigned", err)
	}
	if err := m.ReleaseRequest(req); err != nil {
		t.Fatalf("ReleaseRequest of a live request failed: %v", err)
	}
	if stats := m.Stats(); stats.BudgetRejects != 0 {
		t.Fatalf("budget refusals after unknown requests = %d, want 0", stats.BudgetRejects)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	m := newSlotmap(t, 4, 2)
	if err := m.LoadFull([]string{"a", "b", "c", "d"}, 7); err != nil {
		t.Fatalf("initial LoadFull failed: %v", err)
	}
	if err := m.LoadFull([]string{"a", "b", "c", "d"}, 6); !errors.Is(err, impl.ErrVersionStale) {
		t.Fatalf("stale LoadFull error = %v, want ErrVersionStale", err)
	}
	if err := m.ApplyMoved(0, "node-x", 9); err != nil {
		t.Fatalf("ApplyMoved failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	restored := newSlotmap(t, 2, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.SlotCount(); got != 4 {
		t.Fatalf("restored SlotCount = %d, want 4", got)
	}
	if got := restored.Version(); got != 9 {
		t.Fatalf("restored version = %d, want 9", got)
	}
	for slot, want := range []string{"node-x", "b", "c", "d"} {
		got, err := restored.OwnerOf(slot)
		if err != nil || got != want {
			t.Fatalf("restored OwnerOf(%d) = (%q, %v), want %q", slot, got, err, want)
		}
	}
	if got := restored.Unassigned(); len(got) != 0 {
		t.Fatalf("restored Unassigned = %v, want none", got)
	}
	if got, want := restored.Stats(), m.Stats(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored Stats = %+v, want %+v", got, want)
	}
}

func TestRestoreRejectsBrokenSnapshot(t *testing.T) {
	m := newSlotmap(t, 4, 2)
	if err := m.LoadFull([]string{"a", "b", "c", "d"}, 5); err != nil {
		t.Fatalf("initial LoadFull failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	tampered := bytes.Replace(data, []byte(`"assigned":4`), []byte(`"assigned":1`), 1)
	if bytes.Equal(tampered, data) {
		t.Fatalf("snapshot payload does not carry the assigned counter: %s", data)
	}
	if err := m.Restore(tampered); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an inconsistent payload error = %v, want ErrInvalidSnapshot", err)
	}
	if got := m.Version(); got != 5 {
		t.Fatalf("version after a rejected restore = %d, want 5", got)
	}
	for slot, want := range []string{"a", "b", "c", "d"} {
		got, err := m.OwnerOf(slot)
		if err != nil || got != want {
			t.Fatalf("OwnerOf(%d) after a rejected restore = (%q, %v), want %q", slot, got, err, want)
		}
	}
	if stats := m.Stats(); stats.Assigned != 4 || stats.Unassigned != 0 || stats.VersionRejects != 0 {
		t.Fatalf("Stats after a rejected restore = %+v", stats)
	}
	if err := m.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if got, err := m.OwnerOf(2); err != nil || got != "c" {
		t.Fatalf("OwnerOf(2) after malformed data = (%q, %v), want c", got, err)
	}
}

func TestConcurrentLoadFullSeesWholeTable(t *testing.T) {
	m := newSlotmap(t, 64, 2)
	if err := m.ApplyMoved(3, "node-a", 1); err != nil {
		t.Fatalf("ApplyMoved on the empty map failed: %v", err)
	}
	owners := ownersOf(64, "node-b")
	owners[3] = "node-a"
	oldView := make([]int, 0, 63)
	for slot := 0; slot < 64; slot++ {
		if slot != 3 {
			oldView = append(oldView, slot)
		}
	}

	const readers = 8
	const loops = 100
	type observation struct {
		unassigned []int
	}
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				list := m.Unassigned()
				out <- observation{unassigned: append([]int(nil), list...)}
			}
		}()
	}
	close(start)
	if err := m.LoadFull(owners, 2); err != nil {
		t.Fatalf("LoadFull during reads failed: %v", err)
	}
	wg.Wait()
	close(out)

	observed := 0
	for obs := range out {
		observed++
		switch len(obs.unassigned) {
		case 0:
		case len(oldView):
			if !reflect.DeepEqual(obs.unassigned, oldView) {
				t.Fatalf("observed a partial unassigned list: %v", obs.unassigned)
			}
		default:
			t.Fatalf("observed a table with %d unassigned slots: %v", len(obs.unassigned), obs.unassigned)
		}
	}
	if observed != readers*loops {
		t.Fatalf("observed %d tables, want %d", observed, readers*loops)
	}
	if got := m.Unassigned(); len(got) != 0 {
		t.Fatalf("Unassigned after the concurrent load = %v, want none", got)
	}
	if got := m.Version(); got != 2 {
		t.Fatalf("version after the concurrent load = %d, want 2", got)
	}
	if got, err := m.OwnerOf(0); err != nil || got != "node-b" {
		t.Fatalf("OwnerOf(0) after the concurrent load = (%q, %v), want node-b", got, err)
	}
	if got, err := m.OwnerOf(3); err != nil || got != "node-a" {
		t.Fatalf("OwnerOf(3) after the concurrent load = (%q, %v), want node-a", got, err)
	}
}
