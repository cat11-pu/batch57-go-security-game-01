package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-10"
)

func newBarrier(t *testing.T, waitLimit int) *impl.BusNameBarrier {
	t.Helper()
	b := impl.NewBusNameBarrier(impl.Config{WaitLimit: waitLimit})
	if b == nil {
		t.Fatal("NewBusNameBarrier returned nil")
	}
	return b
}

func mustCreate(t *testing.T, b *impl.BusNameBarrier, name string, seq int) impl.Handle {
	t.Helper()
	h, err := b.SubmitCreate(name, seq)
	if err != nil {
		t.Fatalf("SubmitCreate(%q, %d) failed: %v", name, seq, err)
	}
	return h
}

func TestCreateAllocatesMonotonicGeneration(t *testing.T) {
	b := newBarrier(t, 4)
	first := mustCreate(t, b, "mix-a", 1)
	if first.Name != "mix-a" || first.Gen != 1 || first.Waiting {
		t.Fatalf("first create = %+v, want mix-a at generation 1 without waiting", first)
	}
	second := mustCreate(t, b, "mix-b", 2)
	if second.Name != "mix-b" || second.Gen != 2 || second.Waiting {
		t.Fatalf("second create = %+v, want mix-b at generation 2 without waiting", second)
	}
	if gen, ok := b.Active("mix-a"); !ok || gen != 1 {
		t.Fatalf("Active(mix-a) = %d/%v, want 1/true", gen, ok)
	}
	if gen, ok := b.Active("mix-b"); !ok || gen != 2 {
		t.Fatalf("Active(mix-b) = %d/%v, want 2/true", gen, ok)
	}
	if gen, ok := b.Active("mix-missing"); ok || gen != 0 {
		t.Fatalf("Active(mix-missing) = %d/%v, want 0/false", gen, ok)
	}
	if b.Seq() != 2 {
		t.Fatalf("Seq = %d, want 2", b.Seq())
	}
	if stats := b.Stats(); stats.Names != 2 || stats.Active != 2 || stats.Retiring != 0 || stats.Waiting != 0 {
		t.Fatalf("Stats = %+v, want two active names", stats)
	}
}

func TestDuplicateActiveCreateRejected(t *testing.T) {
	b := newBarrier(t, 4)
	first := mustCreate(t, b, "mix-a", 3)
	if first.Gen != 1 {
		t.Fatalf("first create generation = %d, want 1", first.Gen)
	}
	if _, err := b.SubmitCreate("mix-a", 4); !errors.Is(err, impl.ErrDuplicateActive) {
		t.Fatalf("duplicate create error = %v, want ErrDuplicateActive", err)
	}
	if gen, ok := b.Active("mix-a"); !ok || gen != 1 {
		t.Fatalf("Active after duplicate create = %d/%v, want the unchanged generation 1", gen, ok)
	}
	if stats := b.Stats(); stats.Names != 1 || stats.Active != 1 || stats.Retiring != 0 {
		t.Fatalf("Stats after duplicate create = %+v, want one active name", stats)
	}
}

func TestUnknownNameOperations(t *testing.T) {
	b := newBarrier(t, 4)
	if gen, ok := b.Active("mix-ghost"); ok || gen != 0 {
		t.Fatalf("Active(mix-ghost) = %d/%v, want 0/false", gen, ok)
	}
	if err := b.SubmitRemove("mix-ghost", 1); !errors.Is(err, impl.ErrNameNotFound) {
		t.Fatalf("remove of an unknown name error = %v, want ErrNameNotFound", err)
	}
	if err := b.Recycle("mix-ghost"); !errors.Is(err, impl.ErrNameNotFound) {
		t.Fatalf("recycle of an unknown name error = %v, want ErrNameNotFound", err)
	}
	if stats := b.Stats(); stats.Names != 0 || stats.Active != 0 || stats.Retiring != 0 {
		t.Fatalf("Stats after unknown operations = %+v, want an empty table", stats)
	}

	mustCreate(t, b, "mix-a", 2)
	if err := b.SubmitRemove("mix-a", 3); err != nil {
		t.Fatalf("remove of mix-a failed: %v", err)
	}
	if err := b.Recycle("mix-a"); err != nil {
		t.Fatalf("recycle of mix-a failed: %v", err)
	}
	if err := b.SubmitRemove("mix-a", 4); !errors.Is(err, impl.ErrNameNotFound) {
		t.Fatalf("remove of a name without a generation error = %v, want ErrNameNotFound", err)
	}
}

func TestStaleSequenceRejected(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix-a", 5)
	if _, err := b.SubmitCreate("mix-b", 5); !errors.Is(err, impl.ErrSeqStale) {
		t.Fatalf("create at the accepted sequence error = %v, want ErrSeqStale", err)
	}
	if _, err := b.SubmitCreate("mix-b", 4); !errors.Is(err, impl.ErrSeqStale) {
		t.Fatalf("create below the accepted sequence error = %v, want ErrSeqStale", err)
	}
	if err := b.SubmitRemove("mix-a", 3); !errors.Is(err, impl.ErrSeqStale) {
		t.Fatalf("remove below the accepted sequence error = %v, want ErrSeqStale", err)
	}
	if gen, ok := b.Active("mix-b"); ok || gen != 0 {
		t.Fatalf("stale create produced mix-b at generation %d", gen)
	}
	if gen, ok := b.Active("mix-a"); !ok || gen != 1 {
		t.Fatalf("Active(mix-a) after stale operations = %d/%v, want 1/true", gen, ok)
	}
	if stats := b.Stats(); stats.Stale != 3 || stats.Names != 1 || stats.Active != 1 {
		t.Fatalf("Stats = %+v, want three stale rejections and one active name", stats)
	}
	if b.Seq() != 5 {
		t.Fatalf("Seq = %d, want 5", b.Seq())
	}
}

func TestWaitingCreateDuringRetiring(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix", 1)
	if err := b.SubmitRemove("mix", 2); err != nil {
		t.Fatalf("remove of mix failed: %v", err)
	}
	waiting, err := b.SubmitCreate("mix", 3)
	if err != nil {
		t.Fatalf("create during retiring failed: %v", err)
	}
	if !waiting.Waiting || waiting.Name != "mix" || waiting.Gen != 0 {
		t.Fatalf("waiting handle = %+v, want a waiting handle without a generation", waiting)
	}
	if gen, ok := b.Active("mix"); !ok || gen != 1 {
		t.Fatalf("Active(mix) while waiting = %d/%v, want the old generation 1", gen, ok)
	}
	views := b.Waiting()
	if len(views) != 1 {
		t.Fatalf("Waiting returned %d views, want 1", len(views))
	}
	if views[0].Name != "mix" || views[0].Seq != 3 {
		t.Fatalf("Wait view = %+v, want mix at sequence 3", views[0])
	}
	if stats := b.Stats(); stats.Names != 1 || stats.Active != 0 || stats.Retiring != 1 || stats.Waiting != 1 {
		t.Fatalf("Stats = %+v, want one retiring name with one waiting create", stats)
	}
}

func TestRepeatedRemoveIsIdempotent(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix", 1)
	if err := b.SubmitRemove("mix", 2); err != nil {
		t.Fatalf("first remove failed: %v", err)
	}
	if err := b.SubmitRemove("mix", 3); err != nil {
		t.Fatalf("repeated remove failed: %v", err)
	}
	if gen, ok := b.Active("mix"); !ok || gen != 1 {
		t.Fatalf("Active(mix) after repeated remove = %d/%v, want the retiring generation 1", gen, ok)
	}
	if stats := b.Stats(); stats.Names != 1 || stats.Retiring != 1 || stats.Active != 0 {
		t.Fatalf("Stats after repeated remove = %+v, want one retiring name", stats)
	}
	events, err := b.Drain(3)
	if err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("Drain returned %d events, want 2 (create and one remove)", len(events))
	}
	if events[0].Seq != 1 || events[0].Kind != impl.EventCreated {
		t.Fatalf("first event = %+v, want the create at sequence 1", events[0])
	}
	if events[1].Seq != 2 || events[1].Kind != impl.EventRemoved || events[1].Gen != 1 {
		t.Fatalf("second event = %+v, want the remove of generation 1 at sequence 2", events[1])
	}
}

func TestRecycleRetiringNameThenRecreate(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix", 1)
	if err := b.SubmitRemove("mix", 2); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	if err := b.Recycle("mix"); err != nil {
		t.Fatalf("recycle failed: %v", err)
	}
	if gen, ok := b.Active("mix"); ok || gen != 0 {
		t.Fatalf("Active(mix) after recycle = %d/%v, want no generation", gen, ok)
	}
	again, err := b.SubmitCreate("mix", 3)
	if err != nil {
		t.Fatalf("create after recycle failed: %v", err)
	}
	if again.Waiting || again.Name != "mix" || again.Gen != 2 {
		t.Fatalf("recreated handle = %+v, want mix at a new generation 2", again)
	}
	if gen, ok := b.Active("mix"); !ok || gen != 2 {
		t.Fatalf("Active(mix) after recreate = %d/%v, want 2/true", gen, ok)
	}
	if b.Seq() != 3 {
		t.Fatalf("Seq = %d, want 3", b.Seq())
	}
	if stats := b.Stats(); stats.Names != 1 || stats.Active != 1 || stats.Retiring != 0 {
		t.Fatalf("Stats after recreate = %+v, want one active name", stats)
	}
}

func TestRecycleIsIdempotent(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix", 1)
	if err := b.SubmitRemove("mix", 2); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	if err := b.Recycle("mix"); err != nil {
		t.Fatalf("first recycle failed: %v", err)
	}
	if err := b.Recycle("mix"); err != nil {
		t.Fatalf("repeated recycle failed: %v", err)
	}
	if gen, ok := b.Active("mix"); ok || gen != 0 {
		t.Fatalf("Active(mix) after repeated recycle = %d/%v, want no generation", gen, ok)
	}
	if stats := b.Stats(); stats.Names != 1 || stats.Active != 0 || stats.Retiring != 0 || stats.Waiting != 0 {
		t.Fatalf("Stats after repeated recycle = %+v, want one idle name record", stats)
	}
}

func TestRecycleActiveNameRejected(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix", 1)
	if err := b.Recycle("mix"); !errors.Is(err, impl.ErrNameRetiring) {
		t.Fatalf("recycle of an active name error = %v, want ErrNameRetiring", err)
	}
	if gen, ok := b.Active("mix"); !ok || gen != 1 {
		t.Fatalf("Active(mix) after rejected recycle = %d/%v, want 1/true", gen, ok)
	}
	if stats := b.Stats(); stats.Active != 1 || stats.Retiring != 0 {
		t.Fatalf("Stats after rejected recycle = %+v, want one active name", stats)
	}
}

func TestDrainReturnsEventsInSequenceOrder(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix-a", 1)
	mustCreate(t, b, "mix-b", 2)
	if err := b.SubmitRemove("mix-a", 3); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	events, err := b.Drain(3)
	if err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("Drain returned %d events, want 3", len(events))
	}
	want := []impl.NameEvent{
		{Seq: 1, Name: "mix-a", Gen: 1, Kind: impl.EventCreated},
		{Seq: 2, Name: "mix-b", Gen: 2, Kind: impl.EventCreated},
		{Seq: 3, Name: "mix-a", Gen: 1, Kind: impl.EventRemoved},
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("event %d = %+v, want %+v", i, events[i], want[i])
		}
	}
	repeat, err := b.Drain(3)
	if err != nil {
		t.Fatalf("repeated Drain failed: %v", err)
	}
	if len(repeat) != 0 {
		t.Fatalf("repeated Drain returned %d events, want none", len(repeat))
	}
	if _, err := b.Drain(2); !errors.Is(err, impl.ErrSeqStale) {
		t.Fatalf("Drain behind the watermark error = %v, want ErrSeqStale", err)
	}
}

func TestDrainWatermarkAdvancesInSteps(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix-a", 1)
	mustCreate(t, b, "mix-b", 2)
	first, err := b.Drain(1)
	if err != nil {
		t.Fatalf("Drain(1) failed: %v", err)
	}
	if len(first) != 1 || first[0].Seq != 1 || first[0].Name != "mix-a" {
		t.Fatalf("Drain(1) = %+v, want only the create at sequence 1", first)
	}
	second, err := b.Drain(2)
	if err != nil {
		t.Fatalf("Drain(2) failed: %v", err)
	}
	if len(second) != 1 || second[0].Seq != 2 || second[0].Name != "mix-b" {
		t.Fatalf("Drain(2) = %+v, want only the create at sequence 2", second)
	}
	third, err := b.Drain(5)
	if err != nil {
		t.Fatalf("Drain(5) failed: %v", err)
	}
	if len(third) != 0 {
		t.Fatalf("Drain(5) returned %d events, want none", len(third))
	}
	if b.Seq() != 2 {
		t.Fatalf("Seq after drains = %d, want the accepted operation sequence 2", b.Seq())
	}
}

func TestSetWaitLimitValidation(t *testing.T) {
	b := newBarrier(t, 2)
	if err := b.SetWaitLimit(0); !errors.Is(err, impl.ErrWaitLimit) {
		t.Fatalf("SetWaitLimit(0) error = %v, want ErrWaitLimit", err)
	}
	if err := b.SetWaitLimit(-3); !errors.Is(err, impl.ErrWaitLimit) {
		t.Fatalf("SetWaitLimit(-3) error = %v, want ErrWaitLimit", err)
	}
	if err := b.SetWaitLimit(5); err != nil {
		t.Fatalf("SetWaitLimit(5) failed: %v", err)
	}
	mustCreate(t, b, "mix", 1)
	if err := b.SubmitRemove("mix", 2); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	waiting, err := b.SubmitCreate("mix", 3)
	if err != nil {
		t.Fatalf("create during retiring failed after the limit was raised: %v", err)
	}
	if !waiting.Waiting {
		t.Fatalf("handle = %+v, want a waiting handle", waiting)
	}
	if stats := b.Stats(); stats.Waiting != 1 {
		t.Fatalf("Stats = %+v, want one waiting create", stats)
	}
}

func TestSnapshotRestoreKeepsNameGenerationAndSeq(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix-a", 1)
	mustCreate(t, b, "mix-b", 2)
	if err := b.SubmitRemove("mix-a", 3); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	flushed, err := b.Drain(2)
	if err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if len(flushed) != 2 {
		t.Fatalf("Drain returned %d events, want 2", len(flushed))
	}
	snap, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	mustCreate(t, b, "mix-c", 4)
	if _, err := b.Drain(4); err != nil {
		t.Fatalf("Drain after snapshot failed: %v", err)
	}

	other := newBarrier(t, 4)
	if err := other.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if gen, ok := other.Active("mix-a"); !ok || gen != 1 {
		t.Fatalf("restored Active(mix-a) = %d/%v, want 1/true", gen, ok)
	}
	if gen, ok := other.Active("mix-b"); !ok || gen != 2 {
		t.Fatalf("restored Active(mix-b) = %d/%v, want 2/true", gen, ok)
	}
	if gen, ok := other.Active("mix-c"); ok || gen != 0 {
		t.Fatalf("restored Active(mix-c) = %d/%v, want no generation", gen, ok)
	}
	if other.Seq() != 3 {
		t.Fatalf("restored Seq = %d, want 3", other.Seq())
	}
	if stats := other.Stats(); stats.Names != 2 || stats.Active != 1 || stats.Retiring != 1 || stats.Waiting != 0 {
		t.Fatalf("restored Stats = %+v, want one active and one retiring name", stats)
	}
	pending, err := other.Drain(2)
	if err != nil {
		t.Fatalf("restored Drain(2) failed: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("restored Drain(2) returned %d events, want none below the watermark", len(pending))
	}
	tail, err := other.Drain(3)
	if err != nil {
		t.Fatalf("restored Drain(3) failed: %v", err)
	}
	if len(tail) != 1 || tail[0].Seq != 3 || tail[0].Name != "mix-a" || tail[0].Kind != impl.EventRemoved {
		t.Fatalf("restored Drain(3) = %+v, want the remove at sequence 3", tail)
	}
}

func TestInvalidSnapshotRejected(t *testing.T) {
	b := newBarrier(t, 4)
	bad := impl.Snapshot{
		Names:     []impl.NameSnapshot{{Name: "mix", Gen: 2}},
		NextGen:   1,
		LastSeq:   2,
		Watermark: 1,
	}
	if err := b.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a generation above the counter error = %v, want ErrInvalidSnapshot", err)
	}
	if stats := b.Stats(); stats.Names != 0 {
		t.Fatalf("Stats after rejected Restore = %+v, want an untouched empty barrier", stats)
	}

	mustCreate(t, b, "mix", 1)
	good, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := b.Restore(good); err != nil {
		t.Fatalf("first Restore failed: %v", err)
	}
	if err := b.Restore(good); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if gen, ok := b.Active("mix"); !ok || gen != 1 {
		t.Fatalf("Active after repeated Restore = %d/%v, want 1/true", gen, ok)
	}
	if b.Seq() != 1 {
		t.Fatalf("Seq after repeated Restore = %d, want 1", b.Seq())
	}

	behind := good
	behind.Watermark = -1
	if err := b.Restore(behind); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a negative watermark error = %v, want ErrInvalidSnapshot", err)
	}
	if gen, ok := b.Active("mix"); !ok || gen != 1 {
		t.Fatalf("Active after rejected watermark = %d/%v, want the unchanged 1/true", gen, ok)
	}
	if stats := b.Stats(); stats.Names != 1 || stats.Active != 1 {
		t.Fatalf("Stats after rejected watermark = %+v, want one active name", stats)
	}
}

func TestConcurrentActiveQueriesSeeOneGeneration(t *testing.T) {
	b := newBarrier(t, 4)
	mustCreate(t, b, "mix", 1)

	type observation struct {
		gen int
		ok  bool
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
				gen, ok := b.Active("mix")
				out <- observation{gen: gen, ok: ok}
			}
		}()
	}
	close(start)
	if err := b.SubmitRemove("mix", 2); err != nil {
		t.Fatalf("remove failed: %v", err)
	}
	if err := b.Recycle("mix"); err != nil {
		t.Fatalf("recycle failed: %v", err)
	}
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		switch {
		case obs.ok && obs.gen == 1:
		case !obs.ok && obs.gen == 0:
		default:
			t.Fatalf("Active reported generation %d with ok=%v, want only the old generation or none", obs.gen, obs.ok)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d results, want %d", seen, readers*loops)
	}
	if gen, ok := b.Active("mix"); ok || gen != 0 {
		t.Fatalf("Active after recycle = %d/%v, want no generation", gen, ok)
	}
}
