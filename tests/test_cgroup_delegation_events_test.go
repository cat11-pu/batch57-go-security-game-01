package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-05"
)

func newCursor(t *testing.T, retain int) *impl.DelegationEventCursor {
	t.Helper()
	d := impl.NewDelegationEventCursor(retain)
	if d == nil {
		t.Fatal("NewDelegationEventCursor returned nil")
	}
	return d
}

func mustSetActive(t *testing.T, d *impl.DelegationEventCursor, path string, active bool, tick int64) {
	t.Helper()
	if err := d.SetActive(path, active, tick); err != nil {
		t.Fatalf("SetActive(%q, %v, %d) failed: %v", path, active, tick, err)
	}
}

func mustSubscribe(t *testing.T, d *impl.DelegationEventCursor, sub string, cursor uint64) {
	t.Helper()
	if err := d.Subscribe(sub, cursor); err != nil {
		t.Fatalf("Subscribe(%q, %d) failed: %v", sub, cursor, err)
	}
}

func mustPoll(t *testing.T, d *impl.DelegationEventCursor, sub string, max int) []impl.SubtreeEvent {
	t.Helper()
	events, err := d.Poll(sub, max)
	if err != nil {
		t.Fatalf("Poll(%q, %d) failed: %v", sub, max, err)
	}
	return events
}

func TestGetNodeUnknownPathAndRegisteredView(t *testing.T) {
	d := newCursor(t, 100)
	if _, err := d.GetNode("missing/sub"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("GetNode on an unobserved path error = %v, want ErrNodeNotFound", err)
	}
	mustSetActive(t, d, "team/app", true, 10)
	view, err := d.GetNode("team/app")
	if err != nil {
		t.Fatalf("GetNode(team/app) failed: %v", err)
	}
	if view.Path != "team/app" || !view.Active {
		t.Fatalf("node view = %+v, want an active team/app", view)
	}
	if view.Transitions != 1 || view.LastTick != 10 {
		t.Fatalf("node view = %+v, want one transition at tick 10", view)
	}
}

func TestNegativeTickChangesNothing(t *testing.T) {
	d := newCursor(t, 100)
	if err := d.SetActive("g", true, -1); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("SetActive with a negative tick error = %v, want ErrInvalidTick", err)
	}
	if _, err := d.GetNode("g"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("GetNode after a rejected tick error = %v, want ErrNodeNotFound", err)
	}
	if stats := d.Stats(); stats.Nodes != 0 || stats.Transitions != 0 || stats.LatestSeq != 0 {
		t.Fatalf("Stats after a rejected tick = %+v, want an untouched cursor", stats)
	}
}

func TestTickRegressionRejected(t *testing.T) {
	d := newCursor(t, 100)
	mustSetActive(t, d, "g", true, 10)
	before, err := d.GetNode("g")
	if err != nil {
		t.Fatalf("GetNode before the regression failed: %v", err)
	}
	if err := d.SetActive("g", false, 5); !errors.Is(err, impl.ErrInvalidTick) {
		t.Fatalf("SetActive with a regressed tick error = %v, want ErrInvalidTick", err)
	}
	after, err := d.GetNode("g")
	if err != nil {
		t.Fatalf("GetNode after the regression failed: %v", err)
	}
	if after.Active != before.Active || after.Transitions != before.Transitions || after.LastTick != before.LastTick {
		t.Fatalf("node view changed after a rejected tick: before %+v, after %+v", before, after)
	}
	if stats := d.Stats(); stats.Transitions != 1 {
		t.Fatalf("Stats after a rejected tick = %+v, want exactly one transition", stats)
	}
	mustSubscribe(t, d, "s", 0)
	mustSetActive(t, d, "g", true, 11)
	events := mustPoll(t, d, "s", 10)
	if len(events) != 1 {
		t.Fatalf("polled %d events, want one event after a rejected tick", len(events))
	}
	if events[0].Path != "g" || !events[0].Active || events[0].Tick != 10 {
		t.Fatalf("first event = %+v, want the active g event at tick 10", events[0])
	}
}

func TestSameTickRepeatedCallsMergeToOneEvent(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "s", 0)
	mustSetActive(t, d, "g", true, 5)
	mustSetActive(t, d, "g", true, 5)
	mustSetActive(t, d, "g", true, 6)
	events := mustPoll(t, d, "s", 10)
	if len(events) != 1 {
		t.Fatalf("polled %d events, want exactly one merged g event", len(events))
	}
	ev := events[0]
	if ev.Seq != 1 || ev.Path != "g" || !ev.Active || ev.Terminal || ev.Tick != 5 {
		t.Fatalf("merged event = %+v, want seq 1 for an active g at tick 5", ev)
	}
	if pending, ok := d.Pending("s"); !ok || pending != 1 {
		t.Fatalf("Pending = %d/%v, want one unacked event", pending, ok)
	}
}

func TestSameTickPathsGetSeparateEvents(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "s", 0)
	mustSetActive(t, d, "a", true, 7)
	mustSetActive(t, d, "b", true, 7)
	mustSetActive(t, d, "a", true, 7)
	mustSetActive(t, d, "a", true, 8)
	events := mustPoll(t, d, "s", 10)
	if len(events) != 2 {
		t.Fatalf("polled %d events, want one event per changed path", len(events))
	}
	if events[0].Seq != 1 || events[0].Path != "a" || events[1].Seq != 2 || events[1].Path != "b" {
		t.Fatalf("events = %+v, want seq 1 for a and seq 2 for b", events)
	}
	for _, ev := range events {
		if !ev.Active || ev.Tick != 7 {
			t.Fatalf("event = %+v, want an active event at tick 7", ev)
		}
	}
}

func TestDifferentTicksProduceOrderedEvents(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "s", 0)
	mustSetActive(t, d, "g", true, 1)
	mustSetActive(t, d, "g", false, 2)
	mustSetActive(t, d, "g", true, 3)
	mustSetActive(t, d, "g", false, 4)
	mustSetActive(t, d, "g", false, 5)
	events := mustPoll(t, d, "s", 10)
	if len(events) != 4 {
		t.Fatalf("polled %d events, want one per tick", len(events))
	}
	wantActive := []bool{true, false, true, false}
	wantTerminal := []bool{false, true, false, true}
	for i, ev := range events {
		if ev.Seq != uint64(i+1) || ev.Path != "g" || ev.Tick != int64(i+1) {
			t.Fatalf("event %d = %+v, want seq %d at tick %d", i, ev, i+1, i+1)
		}
		if ev.Active != wantActive[i] || ev.Terminal != wantTerminal[i] {
			t.Fatalf("event %d = %+v, want active=%v terminal=%v", i, ev, wantActive[i], wantTerminal[i])
		}
	}
	view, err := d.GetNode("g")
	if err != nil {
		t.Fatalf("GetNode failed: %v", err)
	}
	if view.Active || view.Transitions != 4 {
		t.Fatalf("node view = %+v, want an inactive node with four transitions", view)
	}
	if stats := d.Stats(); stats.LatestSeq != 4 || stats.Transitions != 4 {
		t.Fatalf("Stats = %+v, want four events and four transitions", stats)
	}
}

func TestTerminalEventStaysUntilAcked(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "s", 0)
	mustSetActive(t, d, "g", true, 5)
	mustSetActive(t, d, "g", false, 6)
	mustSetActive(t, d, "g", false, 7)
	first := mustPoll(t, d, "s", 10)
	if len(first) != 2 {
		t.Fatalf("polled %d events, want the activation and the terminal event", len(first))
	}
	terminal := first[1]
	if terminal.Seq != 2 || terminal.Path != "g" || terminal.Active || !terminal.Terminal || terminal.Tick != 6 {
		t.Fatalf("terminal event = %+v, want seq 2 for the idle g at tick 6", terminal)
	}
	again := mustPoll(t, d, "s", 10)
	if len(again) != len(first) || again[1].Seq != terminal.Seq || again[1].Terminal != terminal.Terminal {
		t.Fatalf("repeated poll = %+v, want the same two events", again)
	}
	if stats := d.Stats(); stats.Transitions != 2 {
		t.Fatalf("Stats = %+v, want two transitions counted once", stats)
	}
	if err := d.Ack("s", 2); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	if remaining := mustPoll(t, d, "s", 10); len(remaining) != 0 {
		t.Fatalf("polled %d events after Ack, want none", len(remaining))
	}
}

func TestSubscribeRegistersSingleCursor(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "worker", 0)
	if stats := d.Stats(); stats.Subscriptions != 1 {
		t.Fatalf("Stats = %+v, want one subscription", stats)
	}
	if _, err := d.Poll("other", 5); !errors.Is(err, impl.ErrSubUnknown) {
		t.Fatalf("Poll on an unknown subscription error = %v, want ErrSubUnknown", err)
	}
	if err := d.Ack("other", 0); !errors.Is(err, impl.ErrSubUnknown) {
		t.Fatalf("Ack on an unknown subscription error = %v, want ErrSubUnknown", err)
	}
	if _, ok := d.Cursor("other"); ok {
		t.Fatal("Cursor reports an unknown subscription")
	}
	if _, ok := d.Pending("other"); ok {
		t.Fatal("Pending reports an unknown subscription")
	}
	mustSetActive(t, d, "g", true, 1)
	mustSetActive(t, d, "g", true, 2)
	events := mustPoll(t, d, "worker", 10)
	if len(events) != 1 || events[0].Path != "g" {
		t.Fatalf("events = %+v, want the g event", events)
	}
}

func TestRepeatedSubscribeKeepsOneCursor(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "s", 0)
	mustSetActive(t, d, "a", true, 1)
	mustSetActive(t, d, "b", true, 2)
	mustSetActive(t, d, "c", true, 3)
	mustSetActive(t, d, "c", true, 4)
	if err := d.Ack("s", 2); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	mustSubscribe(t, d, "s", 2)
	if stats := d.Stats(); stats.Subscriptions != 1 {
		t.Fatalf("Stats = %+v, want the repeated Subscribe to keep one subscription", stats)
	}
	if cursor, ok := d.Cursor("s"); !ok || cursor != 2 {
		t.Fatalf("Cursor = %d/%v, want 2", cursor, ok)
	}
	if pending, ok := d.Pending("s"); !ok || pending != 1 {
		t.Fatalf("Pending = %d/%v, want one unacked event", pending, ok)
	}
	events := mustPoll(t, d, "s", 10)
	if len(events) != 1 || events[0].Seq != 3 || events[0].Path != "c" {
		t.Fatalf("events after the restart = %+v, want the c event from seq 3", events)
	}
}

func TestPollHonorsLimitAndKeepsCursor(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "s", 0)
	mustSetActive(t, d, "a", true, 1)
	mustSetActive(t, d, "b", true, 2)
	mustSetActive(t, d, "c", true, 3)
	mustSetActive(t, d, "d", true, 4)
	mustSetActive(t, d, "d", true, 5)
	first := mustPoll(t, d, "s", 2)
	if len(first) != 2 || first[0].Seq != 1 || first[1].Seq != 2 {
		t.Fatalf("first poll = %+v, want two events in order", first)
	}
	if cursor, ok := d.Cursor("s"); !ok || cursor != 0 {
		t.Fatalf("Cursor after Poll = %d/%v, want 0", cursor, ok)
	}
	second := mustPoll(t, d, "s", 2)
	if len(second) != 2 || second[0].Seq != 1 || second[1].Seq != 2 {
		t.Fatalf("repeated poll = %+v, want the same first two events", second)
	}
	if err := d.Ack("s", 2); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	third := mustPoll(t, d, "s", 1)
	if len(third) != 1 || third[0].Seq != 3 {
		t.Fatalf("poll after Ack with max 1 = %+v, want the third event", third)
	}
	fourth := mustPoll(t, d, "s", 10)
	if len(fourth) != 2 || fourth[0].Seq != 3 || fourth[1].Seq != 4 {
		t.Fatalf("poll after Ack = %+v, want the third and fourth events", fourth)
	}
	if err := d.Ack("s", 4); err != nil {
		t.Fatalf("Ack(4) failed: %v", err)
	}
	if pending, ok := d.Pending("s"); !ok || pending != 0 {
		t.Fatalf("Pending after acking everything = %d/%v, want 0", pending, ok)
	}
	if remaining := mustPoll(t, d, "s", 10); len(remaining) != 0 {
		t.Fatalf("poll after acking everything = %+v, want no events", remaining)
	}
}

func TestAckRejectsBackwardAndBeyondLatest(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "s", 0)
	mustSetActive(t, d, "a", true, 1)
	mustSetActive(t, d, "b", true, 2)
	mustSetActive(t, d, "c", true, 3)
	mustSetActive(t, d, "d", true, 4)
	mustSetActive(t, d, "d", true, 5)
	if err := d.Ack("s", 1); err != nil {
		t.Fatalf("Ack(1) failed: %v", err)
	}
	if err := d.Ack("s", 0); !errors.Is(err, impl.ErrCursorAhead) {
		t.Fatalf("backward Ack error = %v, want ErrCursorAhead", err)
	}
	if cursor, ok := d.Cursor("s"); !ok || cursor != 1 {
		t.Fatalf("Cursor after a backward Ack = %d/%v, want 1", cursor, ok)
	}
	if err := d.Ack("s", 5); !errors.Is(err, impl.ErrCursorAhead) {
		t.Fatalf("Ack past the newest event error = %v, want ErrCursorAhead", err)
	}
	if cursor, ok := d.Cursor("s"); !ok || cursor != 1 {
		t.Fatalf("Cursor after an Ack past the newest event = %d/%v, want 1", cursor, ok)
	}
	if err := d.Ack("s", 4); err != nil {
		t.Fatalf("Ack(4) failed: %v", err)
	}
	if pending, ok := d.Pending("s"); !ok || pending != 0 {
		t.Fatalf("Pending after Ack to the newest event = %d/%v, want 0", pending, ok)
	}
}

func TestPendingCountsUnackedEvents(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "s", 0)
	if pending, ok := d.Pending("s"); !ok || pending != 0 {
		t.Fatalf("Pending on a fresh subscription = %d/%v, want 0", pending, ok)
	}
	mustSetActive(t, d, "a", true, 1)
	mustSetActive(t, d, "b", true, 2)
	mustSetActive(t, d, "c", true, 3)
	mustSetActive(t, d, "d", true, 4)
	mustSetActive(t, d, "d", true, 5)
	if pending, ok := d.Pending("s"); !ok || pending != 4 {
		t.Fatalf("Pending before Ack = %d/%v, want 4", pending, ok)
	}
	if err := d.Ack("s", 2); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	if pending, ok := d.Pending("s"); !ok || pending != 2 {
		t.Fatalf("Pending after Ack(2) = %d/%v, want 2", pending, ok)
	}
	if err := d.Ack("s", 4); err != nil {
		t.Fatalf("Ack(4) failed: %v", err)
	}
	if pending, ok := d.Pending("s"); !ok || pending != 0 {
		t.Fatalf("Pending after Ack to newest = %d/%v, want 0", pending, ok)
	}
}

func TestRetentionWindowDropsOldEvents(t *testing.T) {
	d := newCursor(t, 3)
	mustSubscribe(t, d, "s", 0)
	mustSetActive(t, d, "p1", true, 1)
	mustSetActive(t, d, "p2", true, 2)
	mustSetActive(t, d, "p3", true, 3)
	mustSetActive(t, d, "p4", true, 4)
	mustSetActive(t, d, "p5", true, 5)
	mustSetActive(t, d, "p6", true, 6)
	mustSetActive(t, d, "p6", true, 7)
	stats := d.Stats()
	if stats.LatestSeq != 6 || stats.Dropped < 3 {
		t.Fatalf("Stats = %+v, want six events with the oldest dropped from the window", stats)
	}
	if err := d.Ack("s", 4); err != nil {
		t.Fatalf("Ack(4) failed: %v", err)
	}
	events := mustPoll(t, d, "s", 10)
	if len(events) != 2 {
		t.Fatalf("polled %d events, want the two retained events", len(events))
	}
	if events[0].Seq != 5 || events[0].Tick != 5 || events[0].Path != "p5" {
		t.Fatalf("first retained event = %+v, want seq 5 for p5 at tick 5", events[0])
	}
	if events[1].Seq != 6 || events[1].Tick != 6 || events[1].Path != "p6" {
		t.Fatalf("second retained event = %+v, want seq 6 for p6 at tick 6", events[1])
	}
	if pending, ok := d.Pending("s"); !ok || pending != 2 {
		t.Fatalf("Pending = %d/%v, want two unacked events", pending, ok)
	}
}

func TestSnapshotRestoreKeepsCursorAndPollRange(t *testing.T) {
	d := newCursor(t, 50)
	mustSetActive(t, d, "a", true, 1)
	mustSetActive(t, d, "b", true, 2)
	mustSetActive(t, d, "b", true, 3)
	mustSubscribe(t, d, "s", 0)
	events := mustPoll(t, d, "s", 10)
	if len(events) != 2 || events[0].Seq != 1 || events[1].Seq != 2 {
		t.Fatalf("events before Snapshot = %+v, want seq 1 and 2", events)
	}
	if err := d.Ack("s", 1); err != nil {
		t.Fatalf("Ack failed: %v", err)
	}
	snap := d.Snapshot()

	restored := newCursor(t, 50)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if cursor, ok := restored.Cursor("s"); !ok || cursor != 1 {
		t.Fatalf("restored Cursor = %d/%v, want 1", cursor, ok)
	}
	if pending, ok := restored.Pending("s"); !ok || pending != 1 {
		t.Fatalf("restored Pending = %d/%v, want 1", pending, ok)
	}
	restoredEvents := mustPoll(t, restored, "s", 10)
	if len(restoredEvents) != 1 || restoredEvents[0].Seq != 2 || restoredEvents[0].Path != "b" {
		t.Fatalf("restored events = %+v, want the b event from seq 2", restoredEvents)
	}

	mustSetActive(t, restored, "c", true, 4)
	mustSetActive(t, restored, "c", true, 5)
	continued := mustPoll(t, restored, "s", 10)
	if len(continued) != 2 || continued[1].Seq != 3 || continued[1].Path != "c" {
		t.Fatalf("events after Restore = %+v, want a new seq 3 event", continued)
	}
	if stats := restored.Stats(); stats.LatestSeq != 3 {
		t.Fatalf("Stats after Restore = %+v, want the sequence to continue at 3", stats)
	}

	broken := restored.Snapshot()
	broken.LatestSeq = 1
	if err := restored.Restore(broken); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an inconsistent snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if cursor, ok := restored.Cursor("s"); !ok || cursor != 1 {
		t.Fatalf("Cursor after a rejected Restore = %d/%v, want 1", cursor, ok)
	}
}

func TestConcurrentWritersAndReaders(t *testing.T) {
	d := newCursor(t, 100)
	mustSubscribe(t, d, "a", 0)
	mustSubscribe(t, d, "b", 0)

	const writers = 8
	start := make(chan struct{})
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if err := d.SetActive(fmt.Sprintf("p%d", i), true, 1); err != nil {
				errs <- err
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent SetActive failed: %v", err)
	}
	if err := d.SetActive("p0", true, 2); err != nil {
		t.Fatalf("closing SetActive failed: %v", err)
	}
	if stats := d.Stats(); stats.Events != writers || stats.Transitions != writers || stats.LatestSeq != writers {
		t.Fatalf("Stats after concurrent writes = %+v, want one event and one transition per writer", stats)
	}

	const readers = 2
	const loops = 50
	startRead := make(chan struct{})
	results := make(chan []impl.SubtreeEvent, readers*loops)
	var readerWG sync.WaitGroup
	for r := 0; r < readers; r++ {
		name := "a"
		if r == 1 {
			name = "b"
		}
		readerWG.Add(1)
		go func(name string) {
			defer readerWG.Done()
			<-startRead
			for j := 0; j < loops; j++ {
				events, err := d.Poll(name, writers)
				if err != nil {
					results <- nil
					return
				}
				results <- events
			}
		}(name)
	}
	close(startRead)
	readerWG.Wait()
	close(results)

	polls := 0
	for events := range results {
		polls++
		if len(events) != writers {
			t.Fatalf("reader polled %d events, want %d", len(events), writers)
		}
		seen := make(map[string]bool, writers)
		for i, ev := range events {
			if ev.Seq != uint64(i+1) || ev.Tick != 1 || !ev.Active {
				t.Fatalf("event %d = %+v, want seq %d for an active tick 1 event", i, ev, i+1)
			}
			seen[ev.Path] = true
		}
		if len(seen) != writers {
			t.Fatalf("reader saw %d distinct paths, want %d", len(seen), writers)
		}
	}
	if polls != readers*loops {
		t.Fatalf("completed %d polls, want %d", polls, readers*loops)
	}
	if stats := d.Stats(); stats.Transitions != writers || stats.LatestSeq != writers {
		t.Fatalf("Stats after concurrent reads = %+v, want counters counted once", stats)
	}
}
