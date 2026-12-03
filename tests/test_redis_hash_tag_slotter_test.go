package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-06"
)

func newSlotter(t *testing.T) *impl.RedisHashTagSlotter {
	t.Helper()
	s := impl.NewRedisHashTagSlotter()
	if s == nil {
		t.Fatal("NewRedisHashTagSlotter returned nil")
	}
	return s
}

func mustSlot(t *testing.T, s *impl.RedisHashTagSlotter, key string) uint16 {
	t.Helper()
	slot, err := s.KeySlot(key)
	if err != nil {
		t.Fatalf("KeySlot(%q) failed: %v", key, err)
	}
	return slot
}

func TestKeySlotSameMarkerSameSlot(t *testing.T) {
	s := newSlotter(t)
	slotOrders := mustSlot(t, s, "{t1}.orders")
	slotSessions := mustSlot(t, s, "{t1}.sessions")
	if slotOrders != slotSessions {
		t.Fatalf("keys sharing marker t1 landed on slots %d and %d", slotOrders, slotSessions)
	}
	want := s.CRC16([]byte("t1")) % 16384
	if slotOrders != want {
		t.Fatalf("slot for marker t1 = %d, want CRC16(t1) mod 16384 = %d", slotOrders, want)
	}
	if braces := s.CRC16([]byte("{t1}.orders")) % 16384; slotOrders == braces {
		t.Fatalf("slot equals the checksum of the full key including braces (%d)", braces)
	}
}

func TestKeySlotWithoutMarkerUsesWholeKey(t *testing.T) {
	s := newSlotter(t)
	const key = "tenant-alpha.sessions"
	slot := mustSlot(t, s, key)
	if want := s.CRC16([]byte(key)) % 16384; slot != want {
		t.Fatalf("unmarked slot = %d, want CRC16 of the whole key = %d", slot, want)
	}
	if marker, ok := s.MarkerOf(key); ok || marker != "" {
		t.Fatalf("MarkerOf(%q) = (%q, %v), want no marker", key, marker, ok)
	}
}

func TestEmptyMarkerPairMatchesUnmarkedKey(t *testing.T) {
	s := newSlotter(t)
	empty := mustSlot(t, s, "{}alpha")
	plain := mustSlot(t, s, "alpha")
	if empty != plain {
		t.Fatalf("{}alpha slot = %d, alpha slot = %d, want the same slot", empty, plain)
	}
	if marker, ok := s.MarkerOf("{}alpha"); ok || marker != "" {
		t.Fatalf("MarkerOf({}alpha) = (%q, %v), want no marker", marker, ok)
	}
}

func TestMarkerStopsAtFirstClosingBrace(t *testing.T) {
	s := newSlotter(t)
	marker, ok := s.MarkerOf("{t1{a}}x")
	if !ok || marker != "t1{a" {
		t.Fatalf("MarkerOf({t1{a}}x) = (%q, %v), want (t1{a, true)", marker, ok)
	}
	slot := mustSlot(t, s, "{t1{a}}x")
	if want := s.CRC16([]byte("t1{a")) % 16384; slot != want {
		t.Fatalf("nested marker slot = %d, want %d", slot, want)
	}
	first, ok := s.MarkerOf("{a}{b}")
	if !ok || first != "a" {
		t.Fatalf("MarkerOf({a}{b}) = (%q, %v), want (a, true)", first, ok)
	}
}

func TestDifferentMarkersComputeOwnSlots(t *testing.T) {
	s := newSlotter(t)
	slotT1 := mustSlot(t, s, "{t1}.x")
	slotT2 := mustSlot(t, s, "{t2}.x")
	if want := s.CRC16([]byte("t1")) % 16384; slotT1 != want {
		t.Fatalf("slot for marker t1 = %d, want %d", slotT1, want)
	}
	if want := s.CRC16([]byte("t2")) % 16384; slotT2 != want {
		t.Fatalf("slot for marker t2 = %d, want %d", slotT2, want)
	}
	if slotT1 == slotT2 {
		t.Fatalf("markers t1 and t2 both landed on slot %d", slotT1)
	}
}

func TestEmptyKeyRejectedBeforeSlot(t *testing.T) {
	s := newSlotter(t)
	if _, err := s.KeySlot(""); !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("KeySlot(\"\") error = %v, want ErrEmptyKey", err)
	}
	if err := s.ValidateKey(""); !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("ValidateKey(\"\") error = %v, want ErrEmptyKey", err)
	}
	if _, ok := s.MarkerOf(""); ok {
		t.Fatal("MarkerOf(\"\") reported a marker")
	}
	if _, err := s.Explain(""); !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("Explain(\"\") error = %v, want ErrEmptyKey", err)
	}
	if stats := s.Stats(); stats.Queries != 0 {
		t.Fatalf("Stats after empty keys = %+v, want no successful query", stats)
	}
}

func TestOverlongMarkerRejected(t *testing.T) {
	s := newSlotter(t)
	long := strings.Repeat("m", impl.MaxMarkerLength+8)
	key := "{" + long + "}.x"
	if _, err := s.KeySlot(key); !errors.Is(err, impl.ErrMarkerTooLong) {
		t.Fatalf("KeySlot with an overlong marker error = %v, want ErrMarkerTooLong", err)
	}
	if _, err := s.SlotOfMarker(long); !errors.Is(err, impl.ErrMarkerTooLong) {
		t.Fatalf("SlotOfMarker with an overlong marker error = %v, want ErrMarkerTooLong", err)
	}
	if err := s.ValidateKey(key); !errors.Is(err, impl.ErrMarkerTooLong) {
		t.Fatalf("ValidateKey with an overlong marker error = %v, want ErrMarkerTooLong", err)
	}
}

func TestSlotRangeAndSlotCount(t *testing.T) {
	s := newSlotter(t)
	if got := s.SlotCount(); got != 16384 {
		t.Fatalf("SlotCount = %d, want 16384", got)
	}
	keys := []string{"tenant.z", "{t1}.a", "{}x", "{t1{a}}y", "{m}.n"}
	for _, key := range keys {
		slot := mustSlot(t, s, key)
		if int(slot) >= s.SlotCount() {
			t.Fatalf("KeySlot(%q) = %d, outside the slot range", key, slot)
		}
	}
	for _, marker := range []string{"", "t1", "t2", "marker"} {
		slot, err := s.SlotOfMarker(marker)
		if err != nil {
			t.Fatalf("SlotOfMarker(%q) failed: %v", marker, err)
		}
		if int(slot) >= 16384 {
			t.Fatalf("SlotOfMarker(%q) = %d, outside the slot range", marker, slot)
		}
	}
}

func TestValidateKeyRejectsInvalidMarker(t *testing.T) {
	s := newSlotter(t)
	if err := s.ValidateKey("{bad marker}.x"); !errors.Is(err, impl.ErrMarkerInvalid) {
		t.Fatalf("ValidateKey with a marker containing whitespace error = %v, want ErrMarkerInvalid", err)
	}
	if _, err := s.SlotOfMarker("bad marker"); !errors.Is(err, impl.ErrMarkerInvalid) {
		t.Fatalf("SlotOfMarker with a marker containing whitespace error = %v, want ErrMarkerInvalid", err)
	}
	if err := s.ValidateKey("{t1}.x"); err != nil {
		t.Fatalf("ValidateKey on a valid key failed: %v", err)
	}
}

func TestNormalizeKeyTrimsOuterSpaceAndKeepsMarker(t *testing.T) {
	s := newSlotter(t)
	got, err := s.NormalizeKey("  {T1}.AbC  ")
	if err != nil {
		t.Fatalf("NormalizeKey failed: %v", err)
	}
	if got != "{T1}.abc" {
		t.Fatalf("NormalizeKey = %q, want %q", got, "{T1}.abc")
	}
	again, err := s.NormalizeKey(got)
	if err != nil || again != got {
		t.Fatalf("second NormalizeKey = (%q, %v), want the unchanged %q", again, err, got)
	}
	plain, err := s.NormalizeKey(" Mixed.Key ")
	if err != nil || plain != "mixed.key" {
		t.Fatalf("NormalizeKey of an unmarked key = (%q, %v), want %q", plain, err, "mixed.key")
	}
}

func TestExplainReportsMarkerDataAndSlot(t *testing.T) {
	s := newSlotter(t)
	exp, err := s.Explain("{t1}.alpha")
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	if exp.Key != "{t1}.alpha" || !exp.HasMarker || exp.Marker != "t1" || exp.Data != "t1" {
		t.Fatalf("Explain = %+v, want marker t1 hashed for key {t1}.alpha", exp)
	}
	if want := s.CRC16([]byte("t1")) % 16384; exp.Slot != want {
		t.Fatalf("explained slot = %d, want %d", exp.Slot, want)
	}
	plain, err := s.Explain("plain.key")
	if err != nil {
		t.Fatalf("Explain of an unmarked key failed: %v", err)
	}
	if plain.HasMarker || plain.Marker != "" || plain.Data != "plain.key" {
		t.Fatalf("Explain of an unmarked key = %+v, want the whole key as data", plain)
	}
	if want := s.CRC16([]byte("plain.key")) % 16384; plain.Slot != want {
		t.Fatalf("unmarked explained slot = %d, want %d", plain.Slot, want)
	}
	bad, err := s.Explain("")
	if !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("Explain(\"\") error = %v, want ErrEmptyKey", err)
	}
	if bad.Reason == "" {
		t.Fatal("Explain of an empty key returned no reason")
	}
}

func TestSameSlotHelperAcrossKeys(t *testing.T) {
	s := newSlotter(t)
	same, err := s.SameSlot("{t1}.a", "{t1}.b", "{t1}c")
	if err != nil || !same {
		t.Fatalf("SameSlot for one marker = (%v, %v), want true", same, err)
	}
	split, err := s.SameSlot("{t1}.a", "{t2}.b")
	if err != nil {
		t.Fatalf("SameSlot for two markers failed: %v", err)
	}
	if split {
		t.Fatal("SameSlot reported two different markers in one slot")
	}
	if _, err := s.SameSlot("{t1}.a", ""); !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("SameSlot with an empty key error = %v, want ErrEmptyKey", err)
	}
}

func TestStatsCountQueriesAndRejections(t *testing.T) {
	s := newSlotter(t)
	mustSlot(t, s, "{t1}.a")
	mustSlot(t, s, "{t1}.b")
	mustSlot(t, s, "plain")
	if _, err := s.KeySlot(""); !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("KeySlot(\"\") error = %v, want ErrEmptyKey", err)
	}
	stats := s.Stats()
	if stats.Queries != 3 || stats.Marked != 2 || stats.Unmarked != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats = %+v, want 3 successful (2 marked, 1 unmarked) and 1 rejected query", stats)
	}
}

func TestConcurrentQueriesMatchSerialResults(t *testing.T) {
	s := newSlotter(t)
	keys := []string{"{t1}.a", "{t1}.b", "plain", "{}x", "{t2}.y", "{t1{a}}z"}
	want := make([]uint16, len(keys))
	for i, key := range keys {
		want[i] = mustSlot(t, s, key)
	}
	const readers = 8
	const loops = 40
	start := make(chan struct{})
	problems := make(chan string, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				for idx, key := range keys {
					slot, err := s.KeySlot(key)
					if err != nil {
						problems <- fmt.Sprintf("concurrent KeySlot(%q) failed: %v", key, err)
						return
					}
					if slot != want[idx] {
						problems <- fmt.Sprintf("concurrent KeySlot(%q) = %d, want %d", key, slot, want[idx])
						return
					}
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(problems)
	for problem := range problems {
		t.Fatal(problem)
	}
}

func TestSnapshotRestoreKeepsStatsAndQueries(t *testing.T) {
	s := newSlotter(t)
	mustSlot(t, s, "{t1}.a")
	mustSlot(t, s, "plain")
	before := s.Stats()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	mustSlot(t, s, "{t2}.b")
	changed := s.Stats()
	if changed == before {
		t.Fatal("statistics did not move after another query")
	}
	if err := s.Restore([]byte("{not valid json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if s.Stats() != changed {
		t.Fatalf("failed Restore changed the statistics to %+v, want %+v", s.Stats(), changed)
	}
	if err := s.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := s.Stats(); got != before {
		t.Fatalf("statistics after Restore = %+v, want %+v", got, before)
	}
	if slot := mustSlot(t, s, "{t1}.a"); slot != s.CRC16([]byte("t1"))%16384 {
		t.Fatalf("slot after Restore = %d, want %d", slot, s.CRC16([]byte("t1"))%16384)
	}
	if slot := mustSlot(t, s, "plain"); slot != s.CRC16([]byte("plain"))%16384 {
		t.Fatalf("unmarked slot after Restore = %d, want %d", slot, s.CRC16([]byte("plain"))%16384)
	}
}
