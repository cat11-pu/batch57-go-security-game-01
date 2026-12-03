package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-07"
)

func newPlanner(t *testing.T, window int) *impl.BusDrainPlanner {
	t.Helper()
	p := impl.NewBusDrainPlanner(impl.Config{DrainWindow: window})
	if p == nil {
		t.Fatal("NewBusDrainPlanner returned nil")
	}
	return p
}

func mustRegister(t *testing.T, p *impl.BusDrainPlanner, name, fallback string) {
	t.Helper()
	if err := p.Register(name, fallback); err != nil {
		t.Fatalf("Register(%q, %q) failed: %v", name, fallback, err)
	}
}

func mustBind(t *testing.T, p *impl.BusDrainPlanner, name, voiceID string) {
	t.Helper()
	if err := p.Bind(name, voiceID); err != nil {
		t.Fatalf("Bind(%q, %q) failed: %v", name, voiceID, err)
	}
}

func mustState(t *testing.T, p *impl.BusDrainPlanner, name string) impl.DrainState {
	t.Helper()
	state, err := p.State(name)
	if err != nil {
		t.Fatalf("State(%q) failed: %v", name, err)
	}
	return state
}

func findEvent(events []impl.DrainEvent, kind, bus string) (impl.DrainEvent, bool) {
	for _, ev := range events {
		if ev.Kind == kind && ev.Bus == bus {
			return ev, true
		}
	}
	return impl.DrainEvent{}, false
}

func equalVoices(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestRegisterValidatesNameFallbackAndUniqueness(t *testing.T) {
	p := newPlanner(t, 4)
	if err := p.Register("", "music"); !errors.Is(err, impl.ErrInvalidBus) {
		t.Fatalf("Register with a blank name error = %v, want ErrInvalidBus", err)
	}
	if err := p.Register("   ", ""); !errors.Is(err, impl.ErrInvalidBus) {
		t.Fatalf("Register with a whitespace name error = %v, want ErrInvalidBus", err)
	}
	if err := p.Register("music", "missing"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Register with an unknown fallback error = %v, want ErrBusNotFound", err)
	}
	if err := p.Register("music", "music"); !errors.Is(err, impl.ErrInvalidBus) {
		t.Fatalf("Register with itself as fallback error = %v, want ErrInvalidBus", err)
	}
	if _, err := p.State("music"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("a rejected Register created a bus: State error = %v", err)
	}

	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	if err := p.Register("music", ""); !errors.Is(err, impl.ErrBusExists) {
		t.Fatalf("duplicate Register error = %v, want ErrBusExists", err)
	}
	if got := mustState(t, p, "music"); got != impl.StateActive {
		t.Fatalf("state of a fresh bus = %q, want %q", got, impl.StateActive)
	}
}

func TestRegisterKeepsFallbackForMigration(t *testing.T) {
	p := newPlanner(t, 4)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	mustBind(t, p, "music", "v1")

	if err := p.SetDeadline("music", 2); err != nil {
		t.Fatalf("SetDeadline failed: %v", err)
	}
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}
	if _, err := p.Tick(12); err != nil {
		t.Fatalf("Tick(12) failed: %v", err)
	}
	if _, err := p.Tick(13); err != nil {
		t.Fatalf("Tick(13) failed: %v", err)
	}

	if got := p.Bindings("spare"); got != 1 {
		t.Fatalf("fallback bindings = %d, want the migrated voice", got)
	}
	if got := p.Bindings("music"); got != 0 {
		t.Fatalf("source bindings = %d, want 0 after migration", got)
	}
	if got := mustState(t, p, "music"); got != impl.StateReclaimed {
		t.Fatalf("source state = %q, want %q", got, impl.StateReclaimed)
	}
	if stats := p.Stats(); stats.Migrations != 1 {
		t.Fatalf("Stats migrations = %d, want 1", stats.Migrations)
	}
}

func TestRequestRemoveMovesActiveBusToRetiring(t *testing.T) {
	p := newPlanner(t, 5)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	mustBind(t, p, "music", "v1")

	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}
	if got := mustState(t, p, "music"); got != impl.StateRetiring {
		t.Fatalf("state after removal = %q, want %q", got, impl.StateRetiring)
	}
	if err := p.RequestRemove("music", 11); err != nil {
		t.Fatalf("repeated RequestRemove failed: %v", err)
	}
	events, err := p.Tick(14)
	if err != nil {
		t.Fatalf("Tick(14) failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("Tick(14) events = %+v, want none before the deadline of frame 15", events)
	}
	events, err = p.Tick(15)
	if err != nil {
		t.Fatalf("Tick(15) failed: %v", err)
	}
	planned, ok := findEvent(events, impl.EventMigrationPlanned, "music")
	if !ok {
		t.Fatalf("Tick(15) events = %+v, want a planned migration for music", events)
	}
	if planned.Fallback != "spare" || planned.Bindings != 1 || !equalVoices(planned.Voices, []string{"v1"}) {
		t.Fatalf("planned event = %+v, want spare with voice v1", planned)
	}
	if err := p.RequestRemove("missing", 12); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("RequestRemove on an unknown bus error = %v, want ErrBusNotFound", err)
	}
}

func TestSetDeadlineValidatesAndApplies(t *testing.T) {
	p := newPlanner(t, 1)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")

	if err := p.SetDeadline("music", 0); !errors.Is(err, impl.ErrDeadlineInvalid) {
		t.Fatalf("SetDeadline with a zero window error = %v, want ErrDeadlineInvalid", err)
	}
	if err := p.SetDeadline("music", -3); !errors.Is(err, impl.ErrDeadlineInvalid) {
		t.Fatalf("SetDeadline with a negative window error = %v, want ErrDeadlineInvalid", err)
	}
	if err := p.SetDeadline("missing", 2); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("SetDeadline on an unknown bus error = %v, want ErrBusNotFound", err)
	}
	if err := p.SetDeadline("music", 3); err != nil {
		t.Fatalf("SetDeadline on an active bus failed: %v", err)
	}
	if got := mustState(t, p, "music"); got != impl.StateActive {
		t.Fatalf("state after SetDeadline on an active bus = %q, want %q", got, impl.StateActive)
	}

	mustBind(t, p, "music", "v1")
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}
	events, err := p.Tick(12)
	if err != nil {
		t.Fatalf("Tick(12) failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("Tick(12) events = %+v, want none before frame 13", events)
	}
	events, err = p.Tick(13)
	if err != nil {
		t.Fatalf("Tick(13) failed: %v", err)
	}
	if _, ok := findEvent(events, impl.EventMigrationPlanned, "music"); !ok {
		t.Fatalf("Tick(13) events = %+v, want the deadline of frame 13 to plan a migration", events)
	}
}

func TestBindRulesAndIdempotentCounts(t *testing.T) {
	p := newPlanner(t, 4)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")

	if err := p.Bind("music", ""); !errors.Is(err, impl.ErrVoiceInvalid) {
		t.Fatalf("Bind with a blank voice error = %v, want ErrVoiceInvalid", err)
	}
	if err := p.Bind("missing", "v1"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Bind on an unknown bus error = %v, want ErrBusNotFound", err)
	}
	mustBind(t, p, "music", "v1")
	mustBind(t, p, "music", "v1")
	if got := p.Bindings("music"); got != 1 {
		t.Fatalf("bindings after a repeated bind = %d, want 1", got)
	}
	mustBind(t, p, "music", "v2")
	if got := p.Bindings("music"); got != 2 {
		t.Fatalf("bindings after two distinct voices = %d, want 2", got)
	}

	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}
	mustBind(t, p, "music", "v3")
	if got := p.Bindings("music"); got != 3 {
		t.Fatalf("bindings after binding to a retiring bus = %d, want 3", got)
	}
}

func TestUnbindRequiresBoundVoice(t *testing.T) {
	p := newPlanner(t, 4)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	mustBind(t, p, "music", "v1")
	mustBind(t, p, "music", "v2")

	if err := p.Unbind("music", "missing"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Unbind of an unbound voice error = %v, want ErrVoiceNotFound", err)
	}
	if err := p.Unbind("music", ""); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Unbind of a blank voice error = %v, want ErrVoiceNotFound", err)
	}
	if err := p.Unbind("missing", "v1"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Unbind on an unknown bus error = %v, want ErrBusNotFound", err)
	}
	if err := p.Unbind("music", "v1"); err != nil {
		t.Fatalf("Unbind of a bound voice failed: %v", err)
	}
	if got := p.Bindings("music"); got != 1 {
		t.Fatalf("bindings after one unbind = %d, want 1", got)
	}
	if err := p.Unbind("music", "v1"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("second Unbind of the same voice error = %v, want ErrVoiceNotFound", err)
	}
}

func TestTickReclaimsAfterBindingsClearBeforeDeadline(t *testing.T) {
	p := newPlanner(t, 5)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	mustBind(t, p, "music", "v1")
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}
	if err := p.Unbind("music", "v1"); err != nil {
		t.Fatalf("Unbind failed: %v", err)
	}

	events, err := p.Tick(12)
	if err != nil {
		t.Fatalf("Tick(12) failed: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("Tick(12) events = %+v, want a single reclaim event", events)
	}
	ev := events[0]
	if ev.Kind != impl.EventReclaimed || ev.Bus != "music" || ev.Tick != 12 || ev.Bindings != 0 {
		t.Fatalf("reclaim event = %+v, want music reclaimed on frame 12 with no bindings", ev)
	}
	if got := mustState(t, p, "music"); got != impl.StateReclaimed {
		t.Fatalf("state after reclaim = %q, want %q", got, impl.StateReclaimed)
	}
	if got := p.Bindings("music"); got != 0 {
		t.Fatalf("bindings after reclaim = %d, want 0", got)
	}

	if err := p.Bind("music", "v2"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Bind on a reclaimed bus error = %v, want ErrBusNotFound", err)
	}
	if err := p.RequestRemove("music", 13); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("RequestRemove on a reclaimed bus error = %v, want ErrBusNotFound", err)
	}
	if got, err := p.State("music"); err != nil || got != impl.StateReclaimed {
		t.Fatalf("State of a reclaimed bus = %q/%v, want %q and no error", got, err, impl.StateReclaimed)
	}
}

func TestTickProcessesEachFrameOnce(t *testing.T) {
	p := newPlanner(t, 2)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	mustBind(t, p, "music", "v1")
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}

	events, err := p.Tick(12)
	if err != nil {
		t.Fatalf("Tick(12) failed: %v", err)
	}
	if _, ok := findEvent(events, impl.EventMigrationPlanned, "music"); !ok {
		t.Fatalf("Tick(12) events = %+v, want a planned migration", events)
	}
	if got := mustState(t, p, "music"); got != impl.StateDraining {
		t.Fatalf("state after planning = %q, want %q", got, impl.StateDraining)
	}

	repeated, err := p.Tick(12)
	if err != nil {
		t.Fatalf("repeated Tick(12) failed: %v", err)
	}
	if len(repeated) != 0 {
		t.Fatalf("repeated Tick(12) events = %+v, want the frame to be ignored", repeated)
	}
	if got := mustState(t, p, "music"); got != impl.StateDraining {
		t.Fatalf("state after repeated Tick(12) = %q, want %q", got, impl.StateDraining)
	}
	earlier, err := p.Tick(11)
	if err != nil {
		t.Fatalf("Tick(11) failed: %v", err)
	}
	if len(earlier) != 0 {
		t.Fatalf("Tick(11) events = %+v, want an earlier frame to be ignored", earlier)
	}

	final, err := p.Tick(13)
	if err != nil {
		t.Fatalf("Tick(13) failed: %v", err)
	}
	if _, ok := findEvent(final, impl.EventMigrated, "music"); !ok {
		t.Fatalf("Tick(13) events = %+v, want the migration to commit on the next frame", final)
	}
	if got := p.Bindings("spare"); got != 1 {
		t.Fatalf("fallback bindings = %d, want 1", got)
	}
}

func TestDeadlineMigrationMovesVoicesInOrder(t *testing.T) {
	p := newPlanner(t, 2)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	mustBind(t, p, "music", "v3")
	mustBind(t, p, "music", "v1")
	mustBind(t, p, "music", "v2")
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}

	events, err := p.Tick(11)
	if err != nil {
		t.Fatalf("Tick(11) failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("Tick(11) events = %+v, want none before the deadline", events)
	}
	events, err = p.Tick(12)
	if err != nil {
		t.Fatalf("Tick(12) failed: %v", err)
	}
	planned, ok := findEvent(events, impl.EventMigrationPlanned, "music")
	if !ok {
		t.Fatalf("Tick(12) events = %+v, want a planned migration", events)
	}
	if planned.Fallback != "spare" || !equalVoices(planned.Voices, []string{"v1", "v2", "v3"}) {
		t.Fatalf("planned event = %+v, want the three voices in ascending order", planned)
	}
	if got := mustState(t, p, "music"); got != impl.StateDraining {
		t.Fatalf("state after planning = %q, want %q", got, impl.StateDraining)
	}

	events, err = p.Tick(13)
	if err != nil {
		t.Fatalf("Tick(13) failed: %v", err)
	}
	migrated, ok := findEvent(events, impl.EventMigrated, "music")
	if !ok {
		t.Fatalf("Tick(13) events = %+v, want a committed migration", events)
	}
	if !equalVoices(migrated.Voices, []string{"v1", "v2", "v3"}) {
		t.Fatalf("migrated voices = %v, want ascending v1, v2, v3", migrated.Voices)
	}
	if _, ok := findEvent(events, impl.EventReclaimed, "music"); !ok {
		t.Fatalf("Tick(13) events = %+v, want the source bus reclaimed after the move", events)
	}
	if got := p.Bindings("spare"); got != 3 {
		t.Fatalf("fallback bindings = %d, want 3", got)
	}
	if got := p.Bindings("music"); got != 0 {
		t.Fatalf("source bindings = %d, want 0", got)
	}
	if got := mustState(t, p, "music"); got != impl.StateReclaimed {
		t.Fatalf("source state = %q, want %q", got, impl.StateReclaimed)
	}
	if got := mustState(t, p, "spare"); got != impl.StateActive {
		t.Fatalf("fallback state = %q, want %q", got, impl.StateActive)
	}
}

func TestRetiredFallbackBlocksMigrationAtDeadline(t *testing.T) {
	p := newPlanner(t, 2)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	mustBind(t, p, "spare", "anchor")
	mustBind(t, p, "music", "v1")
	mustBind(t, p, "music", "v2")
	if err := p.SetDeadline("spare", 5); err != nil {
		t.Fatalf("SetDeadline(spare) failed: %v", err)
	}
	if err := p.RequestRemove("spare", 10); err != nil {
		t.Fatalf("RequestRemove(spare) failed: %v", err)
	}
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove(music) failed: %v", err)
	}

	events, err := p.Tick(12)
	if !errors.Is(err, impl.ErrFallbackUnavailable) {
		t.Fatalf("Tick(12) error = %v, want ErrFallbackUnavailable", err)
	}
	blocked, ok := findEvent(events, impl.EventMigrationBlocked, "music")
	if !ok {
		t.Fatalf("Tick(12) events = %+v, want a blocked migration event", events)
	}
	if blocked.Reason == "" {
		t.Fatalf("blocked event = %+v, want a recorded reason", blocked)
	}
	if got := mustState(t, p, "music"); got != impl.StateRetiring {
		t.Fatalf("source state after a blocked move = %q, want %q", got, impl.StateRetiring)
	}
	if got := p.Bindings("music"); got != 2 {
		t.Fatalf("source bindings after a blocked move = %d, want 2", got)
	}
	if got := mustState(t, p, "spare"); got != impl.StateRetiring {
		t.Fatalf("fallback state = %q, want %q", got, impl.StateRetiring)
	}
	if got := p.Bindings("spare"); got != 1 {
		t.Fatalf("fallback bindings = %d, want only the anchor voice", got)
	}
	if stats := p.Stats(); stats.Blocked != 1 || stats.Migrations != 0 || stats.Draining != 0 {
		t.Fatalf("Stats after a blocked move = %+v, want one blocked attempt and no migration", stats)
	}
}

func TestBindingsFrozenWhileEmptying(t *testing.T) {
	p := newPlanner(t, 2)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	mustBind(t, p, "music", "v1")
	mustBind(t, p, "music", "v2")
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}

	events, err := p.Tick(12)
	if err != nil {
		t.Fatalf("Tick(12) failed: %v", err)
	}
	if _, ok := findEvent(events, impl.EventMigrationPlanned, "music"); !ok {
		t.Fatalf("Tick(12) events = %+v, want a planned migration", events)
	}
	if got := mustState(t, p, "music"); got != impl.StateDraining {
		t.Fatalf("state after planning = %q, want %q", got, impl.StateDraining)
	}

	if err := p.Bind("music", "v3"); !errors.Is(err, impl.ErrBusActive) {
		t.Fatalf("Bind while emptying error = %v, want ErrBusActive", err)
	}
	if err := p.Unbind("music", "v1"); !errors.Is(err, impl.ErrBusActive) {
		t.Fatalf("Unbind while emptying error = %v, want ErrBusActive", err)
	}
	if err := p.SetDeadline("music", 4); !errors.Is(err, impl.ErrBusActive) {
		t.Fatalf("SetDeadline while emptying error = %v, want ErrBusActive", err)
	}
	if err := p.RequestRemove("music", 13); err != nil {
		t.Fatalf("repeated RequestRemove while emptying failed: %v", err)
	}
	if got := p.Bindings("music"); got != 2 {
		t.Fatalf("bindings while emptying = %d, want 2", got)
	}
	if got := mustState(t, p, "music"); got != impl.StateDraining {
		t.Fatalf("state after rejected mutations = %q, want %q", got, impl.StateDraining)
	}

	events, err = p.Tick(13)
	if err != nil {
		t.Fatalf("Tick(13) failed: %v", err)
	}
	if _, ok := findEvent(events, impl.EventMigrated, "music"); !ok {
		t.Fatalf("Tick(13) events = %+v, want the frozen set to migrate", events)
	}
	if got := p.Bindings("spare"); got != 2 {
		t.Fatalf("fallback bindings = %d, want 2", got)
	}
}

func TestReclaimedBusRejectsMutations(t *testing.T) {
	p := newPlanner(t, 4)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}
	if _, err := p.Tick(11); err != nil {
		t.Fatalf("Tick(11) failed: %v", err)
	}
	if got := mustState(t, p, "music"); got != impl.StateReclaimed {
		t.Fatalf("state of the drained bus = %q, want %q", got, impl.StateReclaimed)
	}

	if err := p.Bind("music", "v1"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Bind on a reclaimed bus error = %v, want ErrBusNotFound", err)
	}
	if err := p.RequestRemove("music", 12); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("RequestRemove on a reclaimed bus error = %v, want ErrBusNotFound", err)
	}
	if err := p.SetDeadline("music", 3); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("SetDeadline on a reclaimed bus error = %v, want ErrBusNotFound", err)
	}
	if err := p.Unbind("music", "v1"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Unbind on a reclaimed bus error = %v, want ErrVoiceNotFound", err)
	}
	if got := p.Bindings("music"); got != 0 {
		t.Fatalf("bindings of a reclaimed bus = %d, want 0", got)
	}
	if got, err := p.State("music"); err != nil || got != impl.StateReclaimed {
		t.Fatalf("State of a reclaimed bus = %q/%v, want %q and no error", got, err, impl.StateReclaimed)
	}
}

func TestSnapshotRestoreKeepsDeadlineBindingsAndPlan(t *testing.T) {
	p := newPlanner(t, 1)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	mustBind(t, p, "music", "v1")
	mustBind(t, p, "music", "v2")
	mustBind(t, p, "music", "v3")
	if err := p.SetDeadline("music", 10); err != nil {
		t.Fatalf("SetDeadline failed: %v", err)
	}
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := p.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if got := mustState(t, p, "music"); got != impl.StateRetiring {
		t.Fatalf("state after a rejected Restore = %q, want %q", got, impl.StateRetiring)
	}
	if got := p.Bindings("music"); got != 3 {
		t.Fatalf("bindings after a rejected Restore = %d, want 3", got)
	}

	restored := newPlanner(t, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := mustState(t, restored, "music"); got != impl.StateRetiring {
		t.Fatalf("restored state = %q, want %q", got, impl.StateRetiring)
	}
	if got := restored.Bindings("music"); got != 3 {
		t.Fatalf("restored bindings = %d, want 3", got)
	}
	if got := mustState(t, restored, "spare"); got != impl.StateActive {
		t.Fatalf("restored fallback state = %q, want %q", got, impl.StateActive)
	}

	events, err := restored.Tick(19)
	if err != nil {
		t.Fatalf("Tick(19) failed: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("Tick(19) events = %+v, want none before the restored deadline", events)
	}
	events, err = restored.Tick(20)
	if err != nil {
		t.Fatalf("Tick(20) failed: %v", err)
	}
	planned, ok := findEvent(events, impl.EventMigrationPlanned, "music")
	if !ok {
		t.Fatalf("Tick(20) events = %+v, want the restored deadline to plan a migration", events)
	}
	if !equalVoices(planned.Voices, []string{"v1", "v2", "v3"}) {
		t.Fatalf("restored plan voices = %v, want ascending v1, v2, v3", planned.Voices)
	}
	events, err = restored.Tick(21)
	if err != nil {
		t.Fatalf("Tick(21) failed: %v", err)
	}
	if _, ok := findEvent(events, impl.EventMigrated, "music"); !ok {
		t.Fatalf("Tick(21) events = %+v, want the restored plan to commit", events)
	}
	if got := restored.Bindings("spare"); got != 3 {
		t.Fatalf("restored fallback bindings = %d, want 3", got)
	}
	if got := mustState(t, restored, "music"); got != impl.StateReclaimed {
		t.Fatalf("restored source state = %q, want %q", got, impl.StateReclaimed)
	}
}

func TestStatsSummarizesLifecycle(t *testing.T) {
	p := newPlanner(t, 1)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "alpha", "spare")
	mustRegister(t, p, "beta", "spare")
	mustRegister(t, p, "gamma", "spare")
	mustBind(t, p, "alpha", "a1")
	mustBind(t, p, "alpha", "a2")
	mustBind(t, p, "beta", "b1")
	if err := p.SetDeadline("gamma", 5); err != nil {
		t.Fatalf("SetDeadline(gamma) failed: %v", err)
	}
	if err := p.RequestRemove("alpha", 10); err != nil {
		t.Fatalf("RequestRemove(alpha) failed: %v", err)
	}
	if err := p.RequestRemove("beta", 10); err != nil {
		t.Fatalf("RequestRemove(beta) failed: %v", err)
	}
	if err := p.RequestRemove("gamma", 10); err != nil {
		t.Fatalf("RequestRemove(gamma) failed: %v", err)
	}

	if _, err := p.Tick(11); err != nil {
		t.Fatalf("Tick(11) failed: %v", err)
	}
	mid := p.Stats()
	if mid.Buses != 4 || mid.Active != 1 || mid.Retiring != 0 || mid.Draining != 2 || mid.Reclaimed != 1 {
		t.Fatalf("Stats after frame 11 = %+v, want 4 buses with one active, two draining and one reclaimed", mid)
	}
	if mid.Bindings != 3 || mid.Migrations != 0 {
		t.Fatalf("Stats after frame 11 = %+v, want three bindings and no migration yet", mid)
	}

	if _, err := p.Tick(12); err != nil {
		t.Fatalf("Tick(12) failed: %v", err)
	}
	final := p.Stats()
	if final.Reclaimed != 3 || final.Migrations != 2 || final.Bindings != 3 {
		t.Fatalf("Stats after frame 12 = %+v, want three reclaimed buses, two migrations and three bindings", final)
	}
	if got := p.Bindings("spare"); got != 3 {
		t.Fatalf("fallback bindings = %d, want 3", got)
	}
}

func TestConcurrentBindsOnRetiringBus(t *testing.T) {
	p := newPlanner(t, 10)
	mustRegister(t, p, "spare", "")
	mustRegister(t, p, "music", "spare")
	if err := p.RequestRemove("music", 10); err != nil {
		t.Fatalf("RequestRemove failed: %v", err)
	}

	const workers = 8
	start := make(chan struct{})
	failures := make(chan error, workers*2)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			voice := fmt.Sprintf("v%02d", i)
			if err := p.Bind("music", voice); err != nil {
				failures <- fmt.Errorf("Bind(%q) failed: %w", voice, err)
				return
			}
			if state, err := p.State("music"); err != nil || state != impl.StateRetiring {
				failures <- fmt.Errorf("State(music) = %q/%v, want %q", state, err, impl.StateRetiring)
			}
			_ = p.Bindings("music")
		}(i)
	}
	close(start)
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatalf("concurrent observation failed: %v", err)
		}
	}
	if got := p.Bindings("music"); got != workers {
		t.Fatalf("bindings after concurrent binds = %d, want %d", got, workers)
	}
	if got := mustState(t, p, "music"); got != impl.StateRetiring {
		t.Fatalf("state after concurrent binds = %q, want %q", got, impl.StateRetiring)
	}
}
