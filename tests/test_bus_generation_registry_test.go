package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-06"
)

func newRegistry(t *testing.T, maxVoices int) *impl.BusGenerationRegistry {
	t.Helper()
	r := impl.NewBusGenerationRegistry(impl.Config{MaxVoicesPerBus: maxVoices})
	if r == nil {
		t.Fatal("NewBusGenerationRegistry returned nil")
	}
	return r
}

func mustCreate(t *testing.T, r *impl.BusGenerationRegistry, name string) impl.Handle {
	t.Helper()
	h, err := r.CreateBus(name)
	if err != nil {
		t.Fatalf("CreateBus(%q) failed: %v", name, err)
	}
	return h
}

func mustBind(t *testing.T, r *impl.BusGenerationRegistry, h impl.Handle, voice string) {
	t.Helper()
	if err := r.Bind(h, voice); err != nil {
		t.Fatalf("Bind(%+v, %q) failed: %v", h, voice, err)
	}
}

func mustUnbind(t *testing.T, r *impl.BusGenerationRegistry, h impl.Handle, voice string) {
	t.Helper()
	if err := r.Unbind(h, voice); err != nil {
		t.Fatalf("Unbind(%+v, %q) failed: %v", h, voice, err)
	}
}

func mustRemove(t *testing.T, r *impl.BusGenerationRegistry, name string) {
	t.Helper()
	if err := r.RemoveBus(name); err != nil {
		t.Fatalf("RemoveBus(%q) failed: %v", name, err)
	}
}

func mustState(t *testing.T, r *impl.BusGenerationRegistry, name string, want impl.BusState) {
	t.Helper()
	got, err := r.State(name)
	if err != nil {
		t.Fatalf("State(%q) failed: %v", name, err)
	}
	if got != want {
		t.Fatalf("State(%q) = %q, want %q", name, got, want)
	}
}

// wantVoices compares the reported voices of a name with the expected set and
// requires ascending identifier order.
func wantVoices(t *testing.T, r *impl.BusGenerationRegistry, name string, want ...string) {
	t.Helper()
	got := r.Voices(name)
	sorted := append([]string(nil), want...)
	sort.Strings(sorted)
	if len(got) != len(sorted) {
		t.Fatalf("Voices(%q) = %v, want %v", name, got, sorted)
	}
	for i := range sorted {
		if got[i] != sorted[i] {
			t.Fatalf("Voices(%q) = %v, want ascending %v", name, got, sorted)
		}
	}
}

func TestCreateBusRejectsBlankAndDuplicateNames(t *testing.T) {
	r := newRegistry(t, 4)
	for _, name := range []string{"", "   ", "\t \n"} {
		if _, err := r.CreateBus(name); !errors.Is(err, impl.ErrInvalidName) {
			t.Fatalf("CreateBus(%q) error = %v, want ErrInvalidName", name, err)
		}
	}

	h := mustCreate(t, r, "music")
	if h.Name != "music" || h.Generation != 1 {
		t.Fatalf("CreateBus handle = %+v, want music at generation 1", h)
	}
	if _, err := r.CreateBus("music"); !errors.Is(err, impl.ErrNameInUse) {
		t.Fatalf("second CreateBus(music) error = %v, want ErrNameInUse", err)
	}

	mustBind(t, r, h, "lead")
	mustRemove(t, r, "music")
	if _, err := r.CreateBus("music"); !errors.Is(err, impl.ErrNameInUse) {
		t.Fatalf("CreateBus on a retiring name error = %v, want ErrNameInUse", err)
	}
}

func TestCreateBusIssuesHandlePerName(t *testing.T) {
	r := newRegistry(t, 4)
	music := mustCreate(t, r, "music")
	sfx := mustCreate(t, r, "sfx")
	if music.Name != "music" || music.Generation != 1 {
		t.Fatalf("music handle = %+v, want music at generation 1", music)
	}
	if sfx.Name != "sfx" || sfx.Generation != 1 {
		t.Fatalf("sfx handle = %+v, want sfx at generation 1", sfx)
	}
	if gen, ok := r.Generation("music"); !ok || gen != 1 {
		t.Fatalf("Generation(music) = (%d, %v), want (1, true)", gen, ok)
	}
	if gen, ok := r.Generation("missing"); ok || gen != 0 {
		t.Fatalf("Generation(missing) = (%d, %v), want (0, false)", gen, ok)
	}
	mustState(t, r, "music", impl.BusActive)
	if _, err := r.State("missing"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("State(missing) error = %v, want ErrBusNotFound", err)
	}
}

func TestHandleValidationRejectsBlankNameAndZeroGeneration(t *testing.T) {
	r := newRegistry(t, 4)
	mustCreate(t, r, "music")

	broken := []impl.Handle{
		{},
		{Name: "music"},
		{Generation: 1},
		{Name: "   ", Generation: 1},
	}
	for _, h := range broken {
		if err := r.Bind(h, "lead"); !errors.Is(err, impl.ErrStaleHandle) {
			t.Fatalf("Bind(%+v) error = %v, want ErrStaleHandle", h, err)
		}
	}
	wantVoices(t, r, "music")

	if err := r.Bind(impl.Handle{Name: "music", Generation: 1}, "lead"); err != nil {
		t.Fatalf("Bind with a complete handle failed: %v", err)
	}
	wantVoices(t, r, "music", "lead")
}

func TestBindRequiresMatchingNameAndGeneration(t *testing.T) {
	r := newRegistry(t, 8)
	music := mustCreate(t, r, "music")
	sfx := mustCreate(t, r, "sfx")

	if err := r.Bind(impl.Handle{Name: "music", Generation: music.Generation + 6}, "lead"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("Bind with a leading generation error = %v, want ErrStaleHandle", err)
	}
	if err := r.Bind(impl.Handle{Name: "ghost", Generation: 1}, "lead"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("Bind with a handle for an unknown name error = %v, want ErrStaleHandle", err)
	}
	wantVoices(t, r, "music")
	wantVoices(t, r, "sfx")

	mustBind(t, r, music, "lead")
	mustBind(t, r, sfx, "hit")
	wantVoices(t, r, "music", "lead")
	wantVoices(t, r, "sfx", "hit")
}

func TestBindAndUnbindMaintainSortedVoiceList(t *testing.T) {
	r := newRegistry(t, 8)
	h := mustCreate(t, r, "music")
	for _, voice := range []string{"pad", "lead", "bass"} {
		mustBind(t, r, h, voice)
	}
	wantVoices(t, r, "music", "bass", "lead", "pad")

	if err := r.Bind(h, "lead"); !errors.Is(err, impl.ErrVoiceBound) {
		t.Fatalf("repeated Bind error = %v, want ErrVoiceBound", err)
	}
	wantVoices(t, r, "music", "bass", "lead", "pad")

	mustUnbind(t, r, h, "lead")
	wantVoices(t, r, "music", "bass", "pad")
	if err := r.Unbind(h, "lead"); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Unbind of a released voice error = %v, want ErrVoiceNotFound", err)
	}
}

func TestVoiceLimitRejectsWithoutTouchingBindings(t *testing.T) {
	r := newRegistry(t, 2)
	h := mustCreate(t, r, "music")
	mustBind(t, r, h, "a")
	mustBind(t, r, h, "b")

	if err := r.Bind(h, "c"); !errors.Is(err, impl.ErrVoiceLimit) {
		t.Fatalf("Bind over the voice limit error = %v, want ErrVoiceLimit", err)
	}
	wantVoices(t, r, "music", "a", "b")

	mustUnbind(t, r, h, "a")
	mustBind(t, r, h, "c")
	wantVoices(t, r, "music", "b", "c")
}

func TestRemoveBusTurnsEntryRetiring(t *testing.T) {
	r := newRegistry(t, 4)
	h := mustCreate(t, r, "music")
	mustBind(t, r, h, "lead")

	mustRemove(t, r, "music")
	mustState(t, r, "music", impl.BusRetiring)
	if gen, ok := r.Generation("music"); !ok || gen != 1 {
		t.Fatalf("Generation(music) after remove = (%d, %v), want (1, true)", gen, ok)
	}
	wantVoices(t, r, "music", "lead")
}

func TestRemoveUnknownOrReclaimedNameFails(t *testing.T) {
	r := newRegistry(t, 4)
	if err := r.RemoveBus("ghost"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("RemoveBus(ghost) error = %v, want ErrBusNotFound", err)
	}

	h := mustCreate(t, r, "music")
	mustBind(t, r, h, "lead")
	mustRemove(t, r, "music")
	mustUnbind(t, r, h, "lead")
	mustState(t, r, "music", impl.BusReclaimed)
	if err := r.RemoveBus("music"); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("RemoveBus on a reclaimed name error = %v, want ErrBusNotFound", err)
	}
	wantVoices(t, r, "music")
}

func TestRepeatedRemoveIsIdempotent(t *testing.T) {
	r := newRegistry(t, 4)
	h := mustCreate(t, r, "music")
	mustBind(t, r, h, "lead")

	mustRemove(t, r, "music")
	mustRemove(t, r, "music")
	mustRemove(t, r, "music")

	mustState(t, r, "music", impl.BusRetiring)
	wantVoices(t, r, "music", "lead")
}

func TestLastUnbindReclaimsRetiringBus(t *testing.T) {
	r := newRegistry(t, 4)
	h := mustCreate(t, r, "music")
	mustBind(t, r, h, "lead")
	mustBind(t, r, h, "pad")
	mustRemove(t, r, "music")

	mustUnbind(t, r, h, "lead")
	mustState(t, r, "music", impl.BusRetiring)
	wantVoices(t, r, "music", "pad")

	mustUnbind(t, r, h, "pad")
	mustState(t, r, "music", impl.BusReclaimed)
	wantVoices(t, r, "music")

	if st := r.Stats(); st.Retiring != 0 || st.Reclaimed != 1 || st.Voices != 0 {
		t.Fatalf("Stats after reclamation = %+v, want retiring=0 reclaimed=1 voices=0", st)
	}
}

func TestWriteRequiresBoundVoice(t *testing.T) {
	r := newRegistry(t, 4)
	h := mustCreate(t, r, "music")

	if err := r.Write(h, []float32{0.1, 0.2}); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Write without bound voices error = %v, want ErrVoiceNotFound", err)
	}
	mustBind(t, r, h, "lead")
	if err := r.Write(h, []float32{0.1, 0.2}); err != nil {
		t.Fatalf("Write with a bound voice failed: %v", err)
	}
	mustUnbind(t, r, h, "lead")
	if err := r.Write(h, []float32{0.1, 0.2}); !errors.Is(err, impl.ErrVoiceNotFound) {
		t.Fatalf("Write after the last voice was released error = %v, want ErrVoiceNotFound", err)
	}
	if st := r.Stats(); st.Writes != 1 {
		t.Fatalf("Stats.Writes = %d, want 1", st.Writes)
	}
}

func TestWriteOnReclaimedBusIsRejected(t *testing.T) {
	r := newRegistry(t, 4)
	h := mustCreate(t, r, "music")
	mustBind(t, r, h, "lead")
	mustRemove(t, r, "music")
	mustUnbind(t, r, h, "lead")
	mustState(t, r, "music", impl.BusReclaimed)

	if err := r.Write(h, []float32{0.3}); !errors.Is(err, impl.ErrBusRetired) {
		t.Fatalf("Write on a reclaimed bus error = %v, want ErrBusRetired", err)
	}
	if err := r.Write(impl.Handle{Name: "ghost", Generation: 1}, []float32{0.3}); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("Write with an unknown name error = %v, want ErrStaleHandle", err)
	}
}

func TestSnapshotRestoreKeepsGenerationsAndBindings(t *testing.T) {
	r := newRegistry(t, 6)
	music := mustCreate(t, r, "music")
	sfx := mustCreate(t, r, "sfx")
	amb := mustCreate(t, r, "amb")
	mustBind(t, r, music, "lead")
	mustBind(t, r, music, "pad")
	mustBind(t, r, sfx, "hit")
	mustBind(t, r, amb, "wind")
	mustRemove(t, r, "sfx")
	mustRemove(t, r, "amb")
	mustUnbind(t, r, amb, "wind")

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty data")
	}

	fresh := newRegistry(t, 6)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	mustState(t, fresh, "music", impl.BusActive)
	mustState(t, fresh, "sfx", impl.BusRetiring)
	mustState(t, fresh, "amb", impl.BusReclaimed)
	if gen, ok := fresh.Generation("music"); !ok || gen != 1 {
		t.Fatalf("Generation(music) after restore = (%d, %v), want (1, true)", gen, ok)
	}
	wantVoices(t, fresh, "music", "lead", "pad")
	wantVoices(t, fresh, "sfx", "hit")
	wantVoices(t, fresh, "amb")

	if err := fresh.Write(amb, []float32{0.2}); !errors.Is(err, impl.ErrBusRetired) {
		t.Fatalf("Write on a restored reclaimed bus error = %v, want ErrBusRetired", err)
	}
	mustBind(t, fresh, music, "bass")
	wantVoices(t, fresh, "music", "bass", "lead", "pad")

	if st := fresh.Stats(); st.Active != 1 || st.Retiring != 1 || st.Reclaimed != 1 || st.Voices != 4 {
		t.Fatalf("Stats after restore = %+v, want active=1 retiring=1 reclaimed=1 voices=4", st)
	}
}

func TestRestoreRejectsBrokenSnapshotWithoutChangingState(t *testing.T) {
	r := newRegistry(t, 6)
	h := mustCreate(t, r, "music")
	mustBind(t, r, h, "lead")

	valid, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(valid) < 8 {
		t.Fatalf("Snapshot is too short to truncate: %d bytes", len(valid))
	}

	damaged := []struct {
		label string
		data  []byte
	}{
		{label: "empty", data: nil},
		{label: "garbage", data: []byte("not a registry snapshot")},
		{label: "truncated", data: valid[:len(valid)-3]},
	}
	for _, tc := range damaged {
		if err := r.Restore(tc.data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore of a %s snapshot error = %v, want ErrInvalidSnapshot", tc.label, err)
		}
		mustState(t, r, "music", impl.BusActive)
		if gen, ok := r.Generation("music"); !ok || gen != 1 {
			t.Fatalf("Generation(music) after a %s restore = (%d, %v), want (1, true)", tc.label, gen, ok)
		}
		wantVoices(t, r, "music", "lead")
	}

	if err := r.Write(h, []float32{0.5}); err != nil {
		t.Fatalf("Write after failed restores failed: %v", err)
	}
	mustBind(t, r, h, "pad")
	wantVoices(t, r, "music", "lead", "pad")
}

func TestConcurrentOperationsKeepRegistryConsistent(t *testing.T) {
	r := newRegistry(t, 32)
	mix := mustCreate(t, r, "mix")
	for i := 0; i < 4; i++ {
		mustBind(t, r, mix, fmt.Sprintf("base-%02d", i))
	}
	aux := mustCreate(t, r, "aux")
	mustBind(t, r, aux, "hit")

	const writers = 6
	const binders = 6
	const removers = 4

	var wg sync.WaitGroup
	errCh := make(chan error, writers+binders+removers)
	start := make(chan struct{})
	wg.Add(writers + binders + removers)

	for i := 0; i < writers; i++ {
		go func(i int) {
			defer wg.Done()
			<-start
			if err := r.Write(mix, []float32{float32(i) * 0.1}); err != nil {
				errCh <- fmt.Errorf("Write: %w", err)
			}
		}(i)
	}
	for i := 0; i < binders; i++ {
		go func(i int) {
			defer wg.Done()
			<-start
			if err := r.Bind(mix, fmt.Sprintf("add-%02d", i)); err != nil {
				errCh <- fmt.Errorf("Bind: %w", err)
			}
		}(i)
	}
	for i := 0; i < removers; i++ {
		go func() {
			defer wg.Done()
			<-start
			if err := r.RemoveBus("aux"); err != nil {
				errCh <- fmt.Errorf("RemoveBus: %w", err)
			}
		}()
	}

	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent call failed: %v", err)
	}

	mustState(t, r, "mix", impl.BusActive)
	mustState(t, r, "aux", impl.BusRetiring)
	expected := []string{"add-00", "add-01", "add-02", "add-03", "add-04", "add-05", "base-00", "base-01", "base-02", "base-03"}
	wantVoices(t, r, "mix", expected...)
	wantVoices(t, r, "aux", "hit")

	if st := r.Stats(); st.Active != 1 || st.Retiring != 1 || st.Voices != len(expected)+1 {
		t.Fatalf("Stats after concurrent calls = %+v, want active=1 retiring=1 voices=%d", st, len(expected)+1)
	}
}
