package task

import (
	"bytes"
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-08"
)

func TestRouteSingleKeyAllowed(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	res, err := g.Route([]string{"alpha"}, false)
	if err != nil {
		t.Fatalf("Route([alpha]) failed: %v", err)
	}
	if !res.Allowed || res.Executed != 1 || res.Keys != 1 {
		t.Fatalf("Route([alpha]) result = %+v, want an allowed single-key decision", res)
	}
	slot, err := g.SlotOf("alpha")
	if err != nil {
		t.Fatalf("SlotOf(alpha) failed: %v", err)
	}
	if res.Slot != slot {
		t.Fatalf("Route([alpha]) target slot = %d, want %d", res.Slot, slot)
	}
	if audit := g.Audit(); len(audit) != 0 {
		t.Fatalf("Audit after an allowed route = %+v, want no entries", audit)
	}
	stats := g.Stats()
	if stats.Total != 1 || stats.Allowed != 1 || stats.CrossSlotRejections != 0 || stats.TooManyRejections != 0 {
		t.Fatalf("Stats after one allowed route = %+v", stats)
	}
	if rejects := g.RejectCount(); rejects != 0 {
		t.Fatalf("RejectCount after an allowed route = %d, want 0", rejects)
	}
}

func TestRouteHashTagAllowsDifferentPrefixes(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	keys := []string{"{shared}.left", "{shared}.right", "{shared}.other"}
	res, err := g.Route(keys, false)
	if err != nil {
		t.Fatalf("Route(%v) failed: %v", keys, err)
	}
	if !res.Allowed || res.Executed != 3 || res.Keys != 3 {
		t.Fatalf("Route(%v) result = %+v, want an allowed three-key decision", keys, res)
	}
	if len(res.Slots) != 3 || res.Slots[0] != res.Slots[1] || res.Slots[1] != res.Slots[2] {
		t.Fatalf("Route(%v) slots = %v, want one shared slot", keys, res.Slots)
	}
	want, err := g.SlotOf("{shared}.left")
	if err != nil {
		t.Fatalf("SlotOf({shared}.left) failed: %v", err)
	}
	if res.Slot != want {
		t.Fatalf("Route(%v) target slot = %d, want %d", keys, res.Slot, want)
	}
	if audit := g.Audit(); len(audit) != 0 {
		t.Fatalf("Audit after an allowed route = %+v, want no entries", audit)
	}
}

func TestRouteCrossSlotRejectedWithZeroExecution(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	res, err := g.Route([]string{"alpha", "omega"}, false)
	if !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("Route([alpha omega]) error = %v, want ErrCrossSlot", err)
	}
	if res.Allowed || res.Executed != 0 {
		t.Fatalf("cross-slot result = %+v, want no allowed execution", res)
	}
	if len(res.Slots) != 2 || res.Slots[0] == res.Slots[1] {
		t.Fatalf("cross-slot result slots = %v, want two different slots", res.Slots)
	}
	audit := g.Audit()
	if len(audit) != 1 {
		t.Fatalf("Audit after one cross-slot refusal = %+v, want one entry", audit)
	}
	entry := audit[0]
	if entry.Keys != 2 || len(entry.Slots) != 2 || entry.Reason == "" || entry.Repeats != 1 {
		t.Fatalf("audit entry = %+v, want two keys, two slots, a reason and one repeat", entry)
	}
	if rejects := g.RejectCount(); rejects != 1 {
		t.Fatalf("RejectCount after one cross-slot refusal = %d, want 1", rejects)
	}
	if stats := g.Stats(); stats.Total != 1 || stats.Allowed != 0 || stats.CrossSlotRejections != 1 {
		t.Fatalf("Stats after one cross-slot refusal = %+v", stats)
	}
}

func TestRouteEmptyKeyVoidsDecision(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	if _, err := g.Route([]string{"{k}.a", ""}, false); !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("Route with a blank key error = %v, want ErrEmptyKey", err)
	}
	if _, err := g.Route(nil, false); !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("Route with no keys error = %v, want ErrEmptyKey", err)
	}
	if _, err := g.SlotOf(""); !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("SlotOf with a blank key error = %v, want ErrEmptyKey", err)
	}
	if audit := g.Audit(); len(audit) != 0 {
		t.Fatalf("Audit after void requests = %+v, want no entries", audit)
	}
	if rejects := g.RejectCount(); rejects != 0 {
		t.Fatalf("RejectCount after void requests = %d, want 0", rejects)
	}
	stats := g.Stats()
	if stats.Total != 0 || stats.Allowed != 0 || stats.CrossSlotRejections != 0 || stats.TooManyRejections != 0 {
		t.Fatalf("Stats after void requests = %+v, want all zero", stats)
	}
}

func TestReadOnlyCrossSlotStillRejected(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	res, err := g.Route([]string{"alpha", "omega"}, true)
	if !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("read-only Route([alpha omega]) error = %v, want ErrCrossSlot", err)
	}
	if res.Allowed || res.Executed != 0 {
		t.Fatalf("read-only cross-slot result = %+v, want no allowed execution", res)
	}
	if !res.ReadOnly {
		t.Fatalf("read-only cross-slot result = %+v, want the request flag carried back", res)
	}
	audit := g.Audit()
	if len(audit) != 1 || audit[0].Keys != 2 {
		t.Fatalf("Audit after a read-only cross-slot refusal = %+v, want one two-key entry", audit)
	}
}

func TestRepeatedRequestDoesNotDuplicateAuditEntries(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	for i := 0; i < 2; i++ {
		if _, err := g.Route([]string{"alpha", "omega"}, false); !errors.Is(err, impl.ErrCrossSlot) {
			t.Fatalf("repeat %d of Route([alpha omega]) error = %v, want ErrCrossSlot", i, err)
		}
	}
	audit := g.Audit()
	if len(audit) != 1 {
		t.Fatalf("Audit after a repeated refusal = %+v, want one entry", audit)
	}
	if audit[0].Repeats != 2 || audit[0].Keys != 2 {
		t.Fatalf("audit entry after a repeated refusal = %+v, want two repeats", audit[0])
	}
	if rejects := g.RejectCount(); rejects != 2 {
		t.Fatalf("RejectCount after two refusals = %d, want 2", rejects)
	}
	if _, err := g.Route([]string{"beta", "gamma"}, false); !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("Route([beta gamma]) error = %v, want ErrCrossSlot", err)
	}
	if audit := g.Audit(); len(audit) != 2 {
		t.Fatalf("Audit after a different refusal = %+v, want two entries", audit)
	}
}

func TestTooManyKeysRejectedWithoutPartialSlots(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(3)
	keys := []string{"{t}.0", "{t}.1", "{t}.2", "{t}.3"}
	res, err := g.Route(keys, false)
	if !errors.Is(err, impl.ErrTooManyKeys) {
		t.Fatalf("Route(%v) error = %v, want ErrTooManyKeys", keys, err)
	}
	if res.Allowed || res.Executed != 0 || len(res.Slots) != 0 || res.Keys != 4 {
		t.Fatalf("over-limit result = %+v, want four keys and no computed slots", res)
	}
	audit := g.Audit()
	if len(audit) != 1 {
		t.Fatalf("Audit after one over-limit refusal = %+v, want one entry", audit)
	}
	entry := audit[0]
	if entry.Keys != 4 || len(entry.Slots) != 0 || entry.Reason == "" || entry.Repeats != 1 {
		t.Fatalf("over-limit audit entry = %+v, want four keys, no slots and a reason", entry)
	}
	if rejects := g.RejectCount(); rejects != 1 {
		t.Fatalf("RejectCount after one over-limit refusal = %d, want 1", rejects)
	}
	if stats := g.Stats(); stats.TooManyRejections != 1 || stats.CrossSlotRejections != 0 || stats.Allowed != 0 {
		t.Fatalf("Stats after one over-limit refusal = %+v", stats)
	}
}

func TestRouteWithMarkerBindsUntaggedKeysToOneSlot(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	res, err := g.RouteWithMarker([]string{"order-a", "order-b"}, "{tenant-x}", false)
	if err != nil {
		t.Fatalf("RouteWithMarker under tenant-x failed: %v", err)
	}
	if !res.Allowed || res.Executed != 2 || res.Keys != 2 {
		t.Fatalf("marker route result = %+v, want an allowed two-key decision", res)
	}
	if len(res.Slots) != 2 || res.Slots[0] != res.Slots[1] {
		t.Fatalf("marker route slots = %v, want one shared slot", res.Slots)
	}
	want, err := g.SlotOf("{tenant-x}.probe")
	if err != nil {
		t.Fatalf("SlotOf({tenant-x}.probe) failed: %v", err)
	}
	if res.Slot != want {
		t.Fatalf("marker route target slot = %d, want the tenant-x slot %d", res.Slot, want)
	}
	if audit := g.Audit(); len(audit) != 0 {
		t.Fatalf("Audit after an allowed marker route = %+v, want no entries", audit)
	}
}

func TestRouteWithMarkerKeepsMarkerViewsSeparate(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	keys := []string{"order-a", "{other}.z"}
	if _, err := g.RouteWithMarker(keys, "{tenant-a}", false); !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("RouteWithMarker under tenant-a error = %v, want ErrCrossSlot", err)
	}
	if _, err := g.RouteWithMarker(keys, "{tenant-b}", false); !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("RouteWithMarker under tenant-b error = %v, want ErrCrossSlot", err)
	}
	stats := g.Stats()
	if stats.Total != 2 || stats.CrossSlotRejections != 2 {
		t.Fatalf("Stats after two marker refusals = %+v", stats)
	}
	first := stats.ByMarker["tenant-a"]
	second := stats.ByMarker["tenant-b"]
	if first.CrossSlot != 1 || first.TooMany != 0 {
		t.Fatalf("tenant-a view = %+v, want one cross-slot refusal", first)
	}
	if second.CrossSlot != 1 || second.TooMany != 0 {
		t.Fatalf("tenant-b view = %+v, want one cross-slot refusal", second)
	}
	audit := g.Audit()
	if len(audit) != 2 || audit[0].Marker != "tenant-a" || audit[1].Marker != "tenant-b" {
		t.Fatalf("Audit after two marker refusals = %+v, want one entry per marker", audit)
	}
}

func TestSlotsAndDistinctSlotsAgreeWithSlotOf(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	keys := []string{"alpha", "{shared}.left", "{shared}.right", "omega"}
	slots, err := g.Slots(keys)
	if err != nil {
		t.Fatalf("Slots(%v) failed: %v", keys, err)
	}
	if len(slots) != len(keys) {
		t.Fatalf("Slots(%v) returned %d slots, want %d", keys, len(slots), len(keys))
	}
	for i, key := range keys {
		want, err := g.SlotOf(key)
		if err != nil {
			t.Fatalf("SlotOf(%q) failed: %v", key, err)
		}
		if slots[i] != want {
			t.Fatalf("Slots(%v)[%d] = %d, want SlotOf(%q) = %d", keys, i, slots[i], key, want)
		}
		if slots[i] >= impl.SlotCountValue {
			t.Fatalf("slot %d for key %q falls outside the fixed range", slots[i], key)
		}
	}
	distinct, err := g.DistinctSlots(keys)
	if err != nil || distinct != 3 {
		t.Fatalf("DistinctSlots(%v) = (%d, %v), want 3", keys, distinct, err)
	}
	one, err := g.DistinctSlots([]string{"{shared}.left", "{shared}.right"})
	if err != nil || one != 1 {
		t.Fatalf("DistinctSlots of one shared tag = (%d, %v), want 1", one, err)
	}
}

func TestValidateReportsEmptyCrossSlotAndTooMany(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(3)
	if err := g.Validate([]string{"{s}.a", "{s}.b"}); err != nil {
		t.Fatalf("Validate of one shared tag failed: %v", err)
	}
	if err := g.Validate([]string{"alpha", "omega"}); !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("Validate of a cross-slot set error = %v, want ErrCrossSlot", err)
	}
	if err := g.Validate([]string{""}); !errors.Is(err, impl.ErrEmptyKey) {
		t.Fatalf("Validate of a blank key error = %v, want ErrEmptyKey", err)
	}
	if err := g.Validate([]string{"{t}.0", "{t}.1", "{t}.2", "{t}.3"}); !errors.Is(err, impl.ErrTooManyKeys) {
		t.Fatalf("Validate above the key limit error = %v, want ErrTooManyKeys", err)
	}
	if audit := g.Audit(); len(audit) != 0 {
		t.Fatalf("Audit after validation only = %+v, want no entries", audit)
	}
	stats := g.Stats()
	if stats.Total != 0 || stats.Allowed != 0 || stats.CrossSlotRejections != 0 || stats.TooManyRejections != 0 {
		t.Fatalf("Stats after validation only = %+v, want all zero", stats)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	if _, err := g.Route([]string{"alpha"}, false); err != nil {
		t.Fatalf("Route([alpha]) failed: %v", err)
	}
	if _, err := g.Route([]string{"alpha", "omega"}, false); !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("Route([alpha omega]) error = %v, want ErrCrossSlot", err)
	}
	keys := []string{"{t}.0", "{t}.1", "{t}.2", "{t}.3", "{t}.4", "{t}.5", "{t}.6", "{t}.7", "{t}.8"}
	if _, err := g.Route(keys, false); !errors.Is(err, impl.ErrTooManyKeys) {
		t.Fatalf("Route above the key limit error = %v, want ErrTooManyKeys", err)
	}
	data, err := g.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = (%d bytes, %v), want a non-empty payload", len(data), err)
	}
	restored := impl.NewRedisMultikeySlotGuard(2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore of a fresh snapshot failed: %v", err)
	}
	if restored.RejectCount() != g.RejectCount() {
		t.Fatalf("restored RejectCount = %d, want %d", restored.RejectCount(), g.RejectCount())
	}
	if !reflect.DeepEqual(restored.Audit(), g.Audit()) {
		t.Fatalf("restored Audit = %+v, want %+v", restored.Audit(), g.Audit())
	}
	if !reflect.DeepEqual(restored.Stats(), g.Stats()) {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	small := []string{"{t}.0", "{t}.1", "{t}.2"}
	res, err := restored.Route(small, false)
	if err != nil || !res.Allowed || res.Executed != 3 {
		t.Fatalf("Route(%v) on the restored guard = (%+v, %v), want the restored key limit to apply", small, res, err)
	}
	before := restored.Audit()
	if err := restored.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of broken data error = %v, want ErrInvalidSnapshot", err)
	}
	if restored.RejectCount() != g.RejectCount() {
		t.Fatalf("RejectCount after a rejected restore = %d, want %d", restored.RejectCount(), g.RejectCount())
	}
	if !reflect.DeepEqual(restored.Audit(), before) {
		t.Fatalf("Audit after a rejected restore = %+v, want %+v", restored.Audit(), before)
	}
}

func TestRestoreRejectsInconsistentSnapshot(t *testing.T) {
	exported := impl.NewRedisMultikeySlotGuard(8)
	if _, err := exported.Route([]string{"beta", "gamma"}, false); !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("Route([beta gamma]) error = %v, want ErrCrossSlot", err)
	}
	data, err := exported.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	tampered := bytes.Replace(data, []byte(`"rejects":1`), []byte(`"rejects":4`), 1)
	if bytes.Equal(tampered, data) {
		t.Fatalf("snapshot payload does not carry the reject counter: %s", data)
	}
	target := impl.NewRedisMultikeySlotGuard(8)
	if _, err := target.Route([]string{"alpha"}, false); err != nil {
		t.Fatalf("Route([alpha]) failed: %v", err)
	}
	if _, err := target.Route([]string{"beta", "gamma"}, false); !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("Route([beta gamma]) error = %v, want ErrCrossSlot", err)
	}
	auditBefore := target.Audit()
	if err := target.Restore(tampered); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an inconsistent payload error = %v, want ErrInvalidSnapshot", err)
	}
	if target.RejectCount() != 1 {
		t.Fatalf("RejectCount after a rejected restore = %d, want 1", target.RejectCount())
	}
	if !reflect.DeepEqual(target.Audit(), auditBefore) {
		t.Fatalf("Audit after a rejected restore = %+v, want %+v", target.Audit(), auditBefore)
	}
}

func TestConcurrentRoutesSeeWholeDecision(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(64)
	const workers = 8
	const rounds = 25
	type observation struct {
		res impl.RouteResult
		err error
	}
	allowedCh := make(chan observation, workers*rounds)
	crossCh := make(chan error, workers*rounds)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < rounds; j++ {
				res, err := g.Route([]string{"{shared}.left", "{shared}.right"}, false)
				allowedCh <- observation{res: res, err: err}
				_, err = g.Route([]string{"alpha", "omega"}, false)
				crossCh <- err
			}
		}()
	}
	close(start)
	wg.Wait()
	close(allowedCh)
	close(crossCh)

	allowed := 0
	for obs := range allowedCh {
		if obs.err != nil {
			t.Fatalf("concurrent same-slot route failed: %v", obs.err)
		}
		if !obs.res.Allowed || obs.res.Executed != 2 || obs.res.Keys != 2 {
			t.Fatalf("concurrent same-slot result = %+v, want a whole allowed decision", obs.res)
		}
		if len(obs.res.Slots) != 2 || obs.res.Slots[0] != obs.res.Slots[1] {
			t.Fatalf("concurrent same-slot result slots = %v, want one shared slot", obs.res.Slots)
		}
		allowed++
	}
	rejected := 0
	for err := range crossCh {
		if !errors.Is(err, impl.ErrCrossSlot) {
			t.Fatalf("concurrent cross-slot route error = %v, want ErrCrossSlot", err)
		}
		rejected++
	}
	if allowed != workers*rounds || rejected != workers*rounds {
		t.Fatalf("observed %d allowed and %d rejected routes, want %d each", allowed, rejected, workers*rounds)
	}
	if rejects := g.RejectCount(); rejects != workers*rounds {
		t.Fatalf("RejectCount after concurrent routes = %d, want %d", rejects, workers*rounds)
	}
	stats := g.Stats()
	if stats.Allowed != workers*rounds || stats.CrossSlotRejections != workers*rounds || stats.Total != 2*workers*rounds {
		t.Fatalf("Stats after concurrent routes = %+v", stats)
	}
	audit := g.Audit()
	if len(audit) != 1 || audit[0].Repeats != workers*rounds || audit[0].Keys != 2 {
		t.Fatalf("Audit after concurrent routes = %+v, want one entry with %d repeats", audit, workers*rounds)
	}
}

func TestStatsCountAllOutcomes(t *testing.T) {
	g := impl.NewRedisMultikeySlotGuard(8)
	if _, err := g.Route([]string{"alpha"}, false); err != nil {
		t.Fatalf("Route([alpha]) failed: %v", err)
	}
	if _, err := g.Route([]string{"{shared}.left", "{shared}.right"}, false); err != nil {
		t.Fatalf("Route of one shared tag failed: %v", err)
	}
	if _, err := g.Route([]string{"alpha", "omega"}, false); !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("Route([alpha omega]) error = %v, want ErrCrossSlot", err)
	}
	if _, err := g.Route([]string{"beta", "gamma"}, false); !errors.Is(err, impl.ErrCrossSlot) {
		t.Fatalf("Route([beta gamma]) error = %v, want ErrCrossSlot", err)
	}
	keys := []string{"{t}.0", "{t}.1", "{t}.2", "{t}.3", "{t}.4", "{t}.5", "{t}.6", "{t}.7", "{t}.8"}
	if _, err := g.Route(keys, false); !errors.Is(err, impl.ErrTooManyKeys) {
		t.Fatalf("Route above the key limit error = %v, want ErrTooManyKeys", err)
	}
	stats := g.Stats()
	if stats.Total != 5 || stats.Allowed != 2 || stats.CrossSlotRejections != 2 || stats.TooManyRejections != 1 {
		t.Fatalf("Stats over all outcomes = %+v", stats)
	}
	if rejects := g.RejectCount(); rejects != 3 {
		t.Fatalf("RejectCount over all outcomes = %d, want 3", rejects)
	}
	if audit := g.Audit(); len(audit) != 3 {
		t.Fatalf("Audit over all outcomes = %+v, want three entries", audit)
	}
	plain := stats.ByMarker[""]
	if plain.CrossSlot != 2 || plain.TooMany != 0 {
		t.Fatalf("marker view for untagged keys = %+v, want two cross-slot refusals", plain)
	}
	scoped := stats.ByMarker["t"]
	if scoped.TooMany != 1 || scoped.CrossSlot != 0 {
		t.Fatalf("marker view for tag t = %+v, want one over-limit refusal", scoped)
	}
}
