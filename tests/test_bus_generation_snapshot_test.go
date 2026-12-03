package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-09"
)

func newStore(t *testing.T, maxBuses int, drainTicks int64) *impl.BusGenerationSnapshot {
	t.Helper()
	b := impl.NewBusGenerationSnapshot(maxBuses, drainTicks)
	if b == nil {
		t.Fatal("NewBusGenerationSnapshot returned nil")
	}
	return b
}

func mustCreate(t *testing.T, b *impl.BusGenerationSnapshot, name string) impl.Handle {
	t.Helper()
	h, err := b.Create(name)
	if err != nil {
		t.Fatalf("Create(%q) failed: %v", name, err)
	}
	if h.Bus != name {
		t.Fatalf("Create(%q) handle = %+v, want bus %q", name, h, name)
	}
	if h.Generation < 1 {
		t.Fatalf("Create(%q) generation = %d, want at least 1", name, h.Generation)
	}
	return h
}

func mustBind(t *testing.T, b *impl.BusGenerationSnapshot, h impl.Handle, voice string) {
	t.Helper()
	if err := b.Bind(h, voice); err != nil {
		t.Fatalf("Bind(%+v, %q) failed: %v", h, voice, err)
	}
}

func mustState(t *testing.T, b *impl.BusGenerationSnapshot, name string) impl.BusState {
	t.Helper()
	st, err := b.State(name)
	if err != nil {
		t.Fatalf("State(%q) failed: %v", name, err)
	}
	return st
}

func mustCapture(t *testing.T, b *impl.BusGenerationSnapshot) impl.GenSnapshot {
	t.Helper()
	snap, err := b.Capture()
	if err != nil {
		t.Fatalf("Capture failed: %v", err)
	}
	return snap
}

func findRecord(t *testing.T, snap impl.GenSnapshot, name string, generation int) impl.BusRecord {
	t.Helper()
	for _, rec := range snap.Records {
		if rec.Name == name && rec.Generation == generation {
			return rec
		}
	}
	t.Fatalf("snapshot has no record %q at generation %d: %+v", name, generation, snap.Records)
	return impl.BusRecord{}
}

func hasVoice(voices []string, want string) bool {
	for _, v := range voices {
		if v == want {
			return true
		}
	}
	return false
}

func TestCreateBusBasicsAndNameChecks(t *testing.T) {
	b := newStore(t, 3, 1000)
	h := mustCreate(t, b, "music")
	if h.Generation != 1 {
		t.Fatalf("first incarnation generation = %d, want 1", h.Generation)
	}
	if st := mustState(t, b, "music"); st != impl.BusActive {
		t.Fatalf("State(music) after Create = %q, want %q", st, impl.BusActive)
	}
	gen, err := b.Generation("music")
	if err != nil {
		t.Fatalf("Generation(music) failed: %v", err)
	}
	if gen != 1 {
		t.Fatalf("Generation(music) = %d, want 1", gen)
	}
	if _, err := b.Create("music"); !errors.Is(err, impl.ErrBusExists) {
		t.Fatalf("Create on an active name error = %v, want ErrBusExists", err)
	}
	if _, err := b.Create(""); !errors.Is(err, impl.ErrBusInvalid) {
		t.Fatalf("Create with a blank name error = %v, want ErrBusInvalid", err)
	}
	if _, err := b.Create("   "); !errors.Is(err, impl.ErrBusInvalid) {
		t.Fatalf("Create with a whitespace name error = %v, want ErrBusInvalid", err)
	}
	stats := b.Stats()
	if stats.Names != 1 || stats.Records != 1 || stats.Active != 1 || stats.Retiring != 0 || stats.Recycled != 0 || stats.Voices != 0 {
		t.Fatalf("Stats after one Create = %+v, want one active record and no voices", stats)
	}
}

func TestBusLimitCountsActiveAndRetiring(t *testing.T) {
	released := newStore(t, 1, 0)
	mustCreate(t, released, "a")
	if _, err := released.Create("b"); !errors.Is(err, impl.ErrBusLimit) {
		t.Fatalf("Create past the limit error = %v, want ErrBusLimit", err)
	}
	if err := released.Recycle("a"); err != nil {
		t.Fatalf("Recycle(a) failed: %v", err)
	}
	if st := mustState(t, released, "a"); st != impl.BusRecycled {
		t.Fatalf("State(a) after the drain window error = %q, want %q", st, impl.BusRecycled)
	}
	mustCreate(t, released, "b")

	held := newStore(t, 2, 1000)
	mustCreate(t, held, "a")
	mustCreate(t, held, "b")
	if _, err := held.Create("c"); !errors.Is(err, impl.ErrBusLimit) {
		t.Fatalf("Create with two live buses error = %v, want ErrBusLimit", err)
	}
	if err := held.Recycle("a"); err != nil {
		t.Fatalf("Recycle(a) failed: %v", err)
	}
	if st := mustState(t, held, "a"); st != impl.BusRetiring {
		t.Fatalf("State(a) after Recycle = %q, want %q", st, impl.BusRetiring)
	}
	if _, err := held.Create("c"); !errors.Is(err, impl.ErrBusLimit) {
		t.Fatalf("Create while a slot is draining error = %v, want ErrBusLimit", err)
	}
}

func TestRecycleMarksRetiringAndRejectsRepeat(t *testing.T) {
	b := newStore(t, 2, 1000)
	h := mustCreate(t, b, "a")
	if err := b.Recycle("missing"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Recycle on an unknown name error = %v, want ErrBusNotFound", err)
	}
	if err := b.Recycle("a"); err != nil {
		t.Fatalf("Recycle(a) failed: %v", err)
	}
	if st := mustState(t, b, "a"); st != impl.BusRetiring {
		t.Fatalf("State(a) after Recycle = %q, want %q", st, impl.BusRetiring)
	}
	snap := mustCapture(t, b)
	rec := findRecord(t, snap, "a", h.Generation)
	if rec.State != impl.BusRetiring {
		t.Fatalf("captured record state = %q, want %q", rec.State, impl.BusRetiring)
	}
	if rec.DrainUntil <= 0 {
		t.Fatalf("captured drain deadline = %d, want a positive deadline", rec.DrainUntil)
	}
	if err := b.Recycle("a"); !errors.Is(err, impl.ErrBusRetiring) {
		t.Fatalf("second Recycle on a draining bus error = %v, want ErrBusRetiring", err)
	}
	if st := mustState(t, b, "a"); st != impl.BusRetiring {
		t.Fatalf("State(a) after the refused recycle = %q, want %q", st, impl.BusRetiring)
	}
}

func TestRecycledBusRejectsWritesAndRecycle(t *testing.T) {
	b := newStore(t, 2, 0)
	h := mustCreate(t, b, "a")
	mustBind(t, b, h, "v1")
	if err := b.Recycle("a"); err != nil {
		t.Fatalf("Recycle(a) failed: %v", err)
	}
	if st := mustState(t, b, "a"); st != impl.BusRecycled {
		t.Fatalf("State(a) = %q, want %q", st, impl.BusRecycled)
	}
	if err := b.Recycle("a"); !errors.Is(err, impl.ErrBusRetired) {
		t.Fatalf("recycle of a recycled bus error = %v, want ErrBusRetired", err)
	}
	if err := b.Bind(h, "v2"); !errors.Is(err, impl.ErrBusRetired) {
		t.Fatalf("Bind on a recycled bus error = %v, want ErrBusRetired", err)
	}
	if err := b.Unbind(h, "v1"); !errors.Is(err, impl.ErrBusRetired) {
		t.Fatalf("Unbind on a recycled bus error = %v, want ErrBusRetired", err)
	}
	if _, err := b.State("missing"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("State on an unknown name error = %v, want ErrBusNotFound", err)
	}
	if _, err := b.Generation("missing"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Generation on an unknown name error = %v, want ErrBusNotFound", err)
	}
	stats := b.Stats()
	if stats.Records != 1 || stats.Recycled != 1 || stats.Active != 0 || stats.Voices != 0 {
		t.Fatalf("Stats after the recycle = %+v, want one recycled record and no live voice", stats)
	}
}

func TestRecreateAfterRecycleBumpsGeneration(t *testing.T) {
	b := newStore(t, 2, 0)
	first := mustCreate(t, b, "music")
	mustBind(t, b, first, "v1")
	if err := b.Recycle("music"); err != nil {
		t.Fatalf("Recycle(music) failed: %v", err)
	}
	second := mustCreate(t, b, "music")
	if second.Generation != first.Generation+1 {
		t.Fatalf("second incarnation generation = %d, want %d", second.Generation, first.Generation+1)
	}
	if second.Generation != 2 {
		t.Fatalf("second incarnation generation = %d, want 2", second.Generation)
	}
	gen, err := b.Generation("music")
	if err != nil {
		t.Fatalf("Generation(music) failed: %v", err)
	}
	if gen != 2 {
		t.Fatalf("Generation(music) = %d, want 2", gen)
	}
	if st := mustState(t, b, "music"); st != impl.BusActive {
		t.Fatalf("State(music) after the recreation = %q, want %q", st, impl.BusActive)
	}
	if err := b.Bind(first, "v2"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("Bind with the old handle error = %v, want ErrStaleHandle", err)
	}
	if err := b.Unbind(first, "v1"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("Unbind with the old handle error = %v, want ErrStaleHandle", err)
	}
	mustBind(t, b, second, "v2")
	stats := b.Stats()
	if stats.Names != 1 || stats.Records != 2 || stats.Active != 1 || stats.Recycled != 1 || stats.Voices != 1 {
		t.Fatalf("Stats after the recreation = %+v, want one active incarnation, one recycled and one live voice", stats)
	}
}

func TestBindUnbindVoiceCountsAndSingleBus(t *testing.T) {
	b := newStore(t, 3, 1000)
	sfx := mustCreate(t, b, "sfx")
	voice := mustCreate(t, b, "voice")
	mustBind(t, b, sfx, "v1")
	mustBind(t, b, sfx, "v2")
	if stats := b.Stats(); stats.Voices != 2 {
		t.Fatalf("Stats.Voices after two binds = %d, want 2", stats.Voices)
	}
	if err := b.Bind(sfx, "v1"); err != nil {
		t.Fatalf("repeated Bind of one voice on the same bus failed: %v", err)
	}
	if stats := b.Stats(); stats.Voices != 2 {
		t.Fatalf("Stats.Voices after a repeated bind = %d, want 2", stats.Voices)
	}
	if err := b.Bind(voice, "v1"); !errors.Is(err, impl.ErrVoiceBound) {
		t.Fatalf("Bind of a voice already on another bus error = %v, want ErrVoiceBound", err)
	}
	if err := b.Unbind(voice, "v1"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Unbind of a voice that is not on the bus error = %v, want ErrVoiceNotFound", err)
	}
	if err := b.Bind(sfx, ""); !errors.Is(err, impl.ErrVoiceInvalid) {
		t.Fatalf("Bind with a blank voice error = %v, want ErrVoiceInvalid", err)
	}
	if err := b.Bind(sfx, "   "); !errors.Is(err, impl.ErrVoiceInvalid) {
		t.Fatalf("Bind with a whitespace voice error = %v, want ErrVoiceInvalid", err)
	}
	if err := b.Unbind(sfx, "v1"); err != nil {
		t.Fatalf("Unbind(v1) failed: %v", err)
	}
	mustBind(t, b, voice, "v1")
	if stats := b.Stats(); stats.Voices != 2 {
		t.Fatalf("Stats.Voices after the rebind = %d, want v2 on sfx and v1 on voice", stats.Voices)
	}
	if err := b.Unbind(sfx, "v1"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Unbind of a moved voice error = %v, want ErrVoiceNotFound", err)
	}
	if err := b.Bind(impl.Handle{Bus: "missing", Generation: 1}, "v9"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("Bind with an unknown bus error = %v, want ErrBusNotFound", err)
	}
}

func TestRetiringWritesDoNotExtendDrain(t *testing.T) {
	b := newStore(t, 2, 1000)
	h := mustCreate(t, b, "music")
	mustBind(t, b, h, "v1")
	if err := b.Recycle("music"); err != nil {
		t.Fatalf("Recycle(music) failed: %v", err)
	}
	before := findRecord(t, mustCapture(t, b), "music", h.Generation)
	if before.State != impl.BusRetiring || before.DrainUntil <= 0 {
		t.Fatalf("retiring record = %+v, want %q with a positive deadline", before, impl.BusRetiring)
	}
	mustBind(t, b, h, "v2")
	afterBind := findRecord(t, mustCapture(t, b), "music", h.Generation)
	if afterBind.DrainUntil != before.DrainUntil {
		t.Fatalf("drain deadline moved from %d to %d because of a bind", before.DrainUntil, afterBind.DrainUntil)
	}
	if err := b.Unbind(h, "v1"); err != nil {
		t.Fatalf("Unbind(v1) failed: %v", err)
	}
	afterUnbind := findRecord(t, mustCapture(t, b), "music", h.Generation)
	if afterUnbind.DrainUntil != before.DrainUntil {
		t.Fatalf("drain deadline moved from %d to %d because of an unbind", before.DrainUntil, afterUnbind.DrainUntil)
	}
	if st := mustState(t, b, "music"); st != impl.BusRetiring {
		t.Fatalf("State(music) = %q, want %q", st, impl.BusRetiring)
	}
}

func TestCaptureStoresRecordsAndConfig(t *testing.T) {
	b := newStore(t, 4, 250)
	music := mustCreate(t, b, "music")
	mustBind(t, b, music, "v1")
	mustBind(t, b, music, "v2")
	ambience := mustCreate(t, b, "ambience")
	if err := b.Recycle("ambience"); err != nil {
		t.Fatalf("Recycle(ambience) failed: %v", err)
	}
	snap := mustCapture(t, b)
	if snap.MaxBuses != 4 || snap.DrainTicks != 250 {
		t.Fatalf("snapshot config = %d/%d, want 4/250", snap.MaxBuses, snap.DrainTicks)
	}
	if stats := b.Stats(); snap.Generation != stats.Generation {
		t.Fatalf("snapshot generation = %d, but Stats reports %d", snap.Generation, stats.Generation)
	}
	if len(snap.Records) != 2 {
		t.Fatalf("snapshot carries %d records, want 2", len(snap.Records))
	}
	musicRec := findRecord(t, snap, "music", music.Generation)
	if musicRec.State != impl.BusActive || musicRec.DrainUntil != 0 {
		t.Fatalf("captured music record = %+v, want active without a drain deadline", musicRec)
	}
	if len(musicRec.Voices) != 2 || !hasVoice(musicRec.Voices, "v1") || !hasVoice(musicRec.Voices, "v2") {
		t.Fatalf("captured music voices = %v, want v1 and v2", musicRec.Voices)
	}
	ambienceRec := findRecord(t, snap, "ambience", ambience.Generation)
	if ambienceRec.State != impl.BusRetiring || ambienceRec.DrainUntil <= 0 {
		t.Fatalf("captured ambience record = %+v, want %q with a positive deadline", ambienceRec, impl.BusRetiring)
	}
}

func TestValidateRejectsBrokenSnapshots(t *testing.T) {
	b := newStore(t, 3, 500)
	h := mustCreate(t, b, "music")
	mustBind(t, b, h, "v1")
	good := mustCapture(t, b)
	if err := b.Validate(good); err != nil {
		t.Fatalf("Validate of a captured snapshot failed: %v", err)
	}
	if err := b.Validate(impl.GenSnapshot{Generation: 0, MaxBuses: 1, DrainTicks: 0}); err != nil {
		t.Fatalf("Validate of an empty snapshot failed: %v", err)
	}

	blank := good
	blank.Records = append([]impl.BusRecord(nil), good.Records...)
	blank.Records[0].Name = " "
	if err := b.Validate(blank); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Validate with a blank record name error = %v, want ErrSnapshotInvalid", err)
	}

	duplicate := good
	duplicate.Records = append(append([]impl.BusRecord(nil), good.Records...), good.Records[0])
	if err := b.Validate(duplicate); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Validate with a duplicate record error = %v, want ErrSnapshotInvalid", err)
	}

	regressed := good
	regressed.Generation = 0
	if err := b.Validate(regressed); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Validate with a lagging generation counter error = %v, want ErrSnapshotInvalid", err)
	}

	noDeadline := impl.GenSnapshot{
		Generation: 1,
		MaxBuses:   2,
		DrainTicks: 10,
		Records:    []impl.BusRecord{{Name: "x", Generation: 1, State: impl.BusRetiring}},
	}
	if err := b.Validate(noDeadline); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Validate with a retiring record without a deadline error = %v, want ErrSnapshotInvalid", err)
	}

	unknownState := impl.GenSnapshot{
		Generation: 1,
		MaxBuses:   2,
		DrainTicks: 10,
		Records:    []impl.BusRecord{{Name: "x", Generation: 1, State: impl.BusState("paused")}},
	}
	if err := b.Validate(unknownState); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Validate with an unknown state error = %v, want ErrSnapshotInvalid", err)
	}

	overLimit := impl.GenSnapshot{
		Generation: 1,
		MaxBuses:   0,
		DrainTicks: 10,
		Records:    []impl.BusRecord{{Name: "x", Generation: 1, State: impl.BusActive}},
	}
	if err := b.Validate(overLimit); !errors.Is(err, impl.ErrSnapshotInvalid) {
		t.Fatalf("Validate with more live records than the limit error = %v, want ErrSnapshotInvalid", err)
	}

	if st := mustState(t, b, "music"); st != impl.BusActive {
		t.Fatalf("State(music) after the rejected snapshots = %q, want %q", st, impl.BusActive)
	}
}

func TestRestoreReplaysSnapshotAndKeepsNewRecords(t *testing.T) {
	b := newStore(t, 5, 1000)
	music := mustCreate(t, b, "music")
	mustBind(t, b, music, "v1")
	mustCreate(t, b, "aux")
	snap := mustCapture(t, b)

	mustBind(t, b, music, "v2")
	fresh := mustCreate(t, b, "voice")
	mustBind(t, b, fresh, "v3")

	if err := b.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if stats := b.Stats(); stats.Voices != 3 {
		t.Fatalf("Stats.Voices after Restore = %d, want v1, v2 and v3", stats.Voices)
	}
	gen, err := b.Generation("voice")
	if err != nil {
		t.Fatalf("Generation(voice) failed: %v", err)
	}
	if gen != 1 {
		t.Fatalf("Generation(voice) = %d, want 1", gen)
	}
	if st := mustState(t, b, "aux"); st != impl.BusActive {
		t.Fatalf("State(aux) after Restore = %q, want %q", st, impl.BusActive)
	}
	if err := b.Bind(music, "v2"); err != nil {
		t.Fatalf("Bind(v2) after Restore failed: %v", err)
	}
	if stats := b.Stats(); stats.Records != 3 || stats.Active != 3 {
		t.Fatalf("Stats after Restore = %+v, want three active records", stats)
	}
}

func TestRestoreKeepsRetiringDrainDeadline(t *testing.T) {
	b := newStore(t, 2, 1000)
	h := mustCreate(t, b, "drain")
	if err := b.Recycle("drain"); err != nil {
		t.Fatalf("Recycle(drain) failed: %v", err)
	}
	snap := mustCapture(t, b)
	before := findRecord(t, snap, "drain", h.Generation)
	if before.State != impl.BusRetiring || before.DrainUntil <= 0 {
		t.Fatalf("captured record = %+v, want %q with a positive deadline", before, impl.BusRetiring)
	}

	mustBind(t, b, h, "v1")
	if err := b.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := findRecord(t, mustCapture(t, b), "drain", h.Generation)
	if after.State != impl.BusRetiring {
		t.Fatalf("state after Restore = %q, want %q", after.State, impl.BusRetiring)
	}
	if after.DrainUntil != before.DrainUntil {
		t.Fatalf("drain deadline after Restore = %d, want %d", after.DrainUntil, before.DrainUntil)
	}
	if stats := b.Stats(); stats.Voices != 1 {
		t.Fatalf("Stats.Voices after Restore = %d, want the post-capture voice kept", stats.Voices)
	}
	if st := mustState(t, b, "drain"); st != impl.BusRetiring {
		t.Fatalf("State(drain) after Restore = %q, want %q", st, impl.BusRetiring)
	}
}

func TestRestoreKeepsRecycledBusRecycled(t *testing.T) {
	b := newStore(t, 3, 0)
	dead := mustCreate(t, b, "dead")
	if err := b.Recycle("dead"); err != nil {
		t.Fatalf("Recycle(dead) failed: %v", err)
	}
	if st := mustState(t, b, "dead"); st != impl.BusRecycled {
		t.Fatalf("State(dead) = %q, want %q", st, impl.BusRecycled)
	}
	snap := mustCapture(t, b)
	live := mustCreate(t, b, "live")
	mustBind(t, b, live, "v1")

	if err := b.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if st := mustState(t, b, "dead"); st != impl.BusRecycled {
		t.Fatalf("State(dead) after Restore = %q, want %q", st, impl.BusRecycled)
	}
	if err := b.Bind(dead, "v2"); !errors.Is(err, impl.ErrBusRetired) {
		t.Fatalf("Bind on the recycled bus after Restore error = %v, want ErrBusRetired", err)
	}
	if st := mustState(t, b, "live"); st != impl.BusActive {
		t.Fatalf("State(live) after Restore = %q, want %q", st, impl.BusActive)
	}
	stats := b.Stats()
	if stats.Names != 2 || stats.Records != 2 || stats.Active != 1 || stats.Recycled != 1 || stats.Voices != 1 {
		t.Fatalf("Stats after Restore = %+v, want one active record, one recycled and one voice", stats)
	}
}

func TestRestoreRejectsNewerGeneration(t *testing.T) {
	source := newStore(t, 2, 0)
	mustCreate(t, source, "a")
	if err := source.Recycle("a"); err != nil {
		t.Fatalf("Recycle(a) on the source failed: %v", err)
	}
	second := mustCreate(t, source, "a")
	if second.Generation != 2 {
		t.Fatalf("source incarnation generation = %d, want 2", second.Generation)
	}
	snap := mustCapture(t, source)

	target := newStore(t, 2, 0)
	targetHandle := mustCreate(t, target, "a")
	if err := target.Restore(snap); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("Restore of a newer snapshot error = %v, want ErrGenerationRegression", err)
	}
	if st := mustState(t, target, "a"); st != impl.BusActive {
		t.Fatalf("State(a) after the rejected Restore = %q, want %q", st, impl.BusActive)
	}
	gen, err := target.Generation("a")
	if err != nil {
		t.Fatalf("Generation(a) after the rejected Restore failed: %v", err)
	}
	if gen != 1 {
		t.Fatalf("Generation(a) after the rejected Restore = %d, want 1", gen)
	}
	if err := target.Bind(targetHandle, "v1"); err != nil {
		t.Fatalf("Bind after the rejected Restore failed: %v", err)
	}
	if stats := target.Stats(); stats.Records != 1 || stats.Active != 1 || stats.Voices != 1 {
		t.Fatalf("Stats after the rejected Restore = %+v, want the untouched single active record", stats)
	}
}

func TestRestoreKeepsNewIncarnationAfterRecreate(t *testing.T) {
	b := newStore(t, 3, 0)
	old := mustCreate(t, b, "music")
	mustBind(t, b, old, "v0")
	snap := mustCapture(t, b)
	if err := b.Recycle("music"); err != nil {
		t.Fatalf("Recycle(music) failed: %v", err)
	}
	recreated := mustCreate(t, b, "music")
	if recreated.Generation != old.Generation+1 {
		t.Fatalf("recreated generation = %d, want %d", recreated.Generation, old.Generation+1)
	}
	mustBind(t, b, recreated, "v1")

	if err := b.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gen, err := b.Generation("music")
	if err != nil {
		t.Fatalf("Generation(music) after Restore failed: %v", err)
	}
	if gen != recreated.Generation {
		t.Fatalf("Generation(music) after Restore = %d, want %d", gen, recreated.Generation)
	}
	if st := mustState(t, b, "music"); st != impl.BusActive {
		t.Fatalf("State(music) after Restore = %q, want %q", st, impl.BusActive)
	}
	if err := b.Bind(old, "v2"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("Bind with the replaced handle after Restore error = %v, want ErrStaleHandle", err)
	}
	if err := b.Unbind(old, "v0"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("Unbind with the replaced handle after Restore error = %v, want ErrStaleHandle", err)
	}
	if err := b.Bind(recreated, "v2"); err != nil {
		t.Fatalf("Bind with the current handle after Restore failed: %v", err)
	}
	if err := b.Unbind(recreated, "v2"); err != nil {
		t.Fatalf("Unbind with the current handle after Restore failed: %v", err)
	}
}

func TestReadersSeeWholeStateDuringRestore(t *testing.T) {
	b := newStore(t, 4, 1000)
	h := mustCreate(t, b, "music")
	mustBind(t, b, h, "v1")
	snap := mustCapture(t, b)
	if err := b.Unbind(h, "v1"); err != nil {
		t.Fatalf("Unbind(v1) failed: %v", err)
	}

	type observation struct {
		state impl.BusState
		gen   int
		stats impl.BusStats
		err   error
	}
	const readers = 6
	const loops = 80
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				state, err := b.State("music")
				if err != nil {
					out <- observation{err: err}
					continue
				}
				gen, err := b.Generation("music")
				if err != nil {
					out <- observation{err: err}
					continue
				}
				out <- observation{state: state, gen: gen, stats: b.Stats()}
			}
		}()
	}
	close(start)
	if err := b.Restore(snap); err != nil {
		t.Fatalf("Restore during concurrent reads failed: %v", err)
	}
	wg.Wait()
	close(out)

	seen := 0
	voiceCounts := make(map[int]bool)
	for obs := range out {
		seen++
		if obs.err != nil {
			t.Fatalf("concurrent read failed: %v", obs.err)
		}
		if obs.state != impl.BusActive || obs.gen != 1 {
			t.Fatalf("observed bus %q at generation %d, want %q at generation 1", obs.state, obs.gen, impl.BusActive)
		}
		if obs.stats.Names != 1 || obs.stats.Records != 1 || obs.stats.Active != 1 {
			t.Fatalf("observed a partial Stats %+v, want one active record", obs.stats)
		}
		voiceCounts[obs.stats.Voices] = true
	}
	if seen != readers*loops {
		t.Fatalf("observed %d reads, want %d", seen, readers*loops)
	}
	for v := range voiceCounts {
		if v != 0 && v != 1 {
			t.Fatalf("observed Stats.Voices = %d, want 0 before the restore or 1 after it", v)
		}
	}
	if stats := b.Stats(); stats.Voices != 1 {
		t.Fatalf("Stats.Voices after Restore = %d, want the snapshot voice v1 back", stats.Voices)
	}
}
