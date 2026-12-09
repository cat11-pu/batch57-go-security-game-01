package task

import (
	"encoding/json"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch58-go-hell-lease-03"
)

func testConfig() impl.Config {
	return impl.Config{Slots: 4, MaxLeases: 4096, MaxCost: 1 << 20, MaxTTL: 1 << 20}
}

func newTestGate(t *testing.T, cfg impl.Config) *impl.SlotFenceGate {
	t.Helper()
	g, err := impl.NewSlotFenceGate(cfg)
	if err != nil {
		t.Fatalf("NewSlotFenceGate failed: %v", err)
	}
	if g == nil {
		t.Fatal("NewSlotFenceGate returned nil")
	}
	return g
}

func mustOwner(t *testing.T, g *impl.SlotFenceGate, name string, quota int64) {
	t.Helper()
	if err := g.RegisterOwner(name, quota); err != nil {
		t.Fatalf("RegisterOwner(%q, %d) failed: %v", name, quota, err)
	}
}

func mustAssign(t *testing.T, g *impl.SlotFenceGate, slot int, owner string, token uint64) {
	t.Helper()
	if err := g.AssignSlot(slot, owner, token); err != nil {
		t.Fatalf("AssignSlot(%d, %q, %d) failed: %v", slot, owner, token, err)
	}
}

func mustGrant(t *testing.T, g *impl.SlotFenceGate, slot int, token uint64, cost int64, ttl, now uint64) uint64 {
	t.Helper()
	id, err := g.Grant(slot, token, cost, ttl, now)
	if err != nil {
		t.Fatalf("Grant(%d, %d, %d, %d, %d) failed: %v", slot, token, cost, ttl, now, err)
	}
	if id == 0 {
		t.Fatal("Grant returned zero lease id")
	}
	return id
}

func mustBeginMigration(t *testing.T, g *impl.SlotFenceGate, slot int, target string, token uint64) {
	t.Helper()
	if err := g.BeginMigration(slot, target, token); err != nil {
		t.Fatalf("BeginMigration(%d, %q, %d) failed: %v", slot, target, token, err)
	}
}

func mustFreeze(t *testing.T, g *impl.SlotFenceGate, slot int, token uint64) {
	t.Helper()
	if err := g.FreezeSource(slot, token); err != nil {
		t.Fatalf("FreezeSource(%d, %d) failed: %v", slot, token, err)
	}
}

func mustClaim(t *testing.T, g *impl.SlotFenceGate, slot int, token uint64) {
	t.Helper()
	if err := g.ClaimTarget(slot, token); err != nil {
		t.Fatalf("ClaimTarget(%d, %d) failed: %v", slot, token, err)
	}
}

func mustConfirm(t *testing.T, g *impl.SlotFenceGate, slot int, token uint64) {
	t.Helper()
	if err := g.ConfirmTarget(slot, token); err != nil {
		t.Fatalf("ConfirmTarget(%d, %d) failed: %v", slot, token, err)
	}
}

func mustHandoff(t *testing.T, g *impl.SlotFenceGate, slot int, target string, token uint64) {
	t.Helper()
	mustBeginMigration(t, g, slot, target, token)
	mustFreeze(t, g, slot, token)
	mustClaim(t, g, slot, token)
	mustConfirm(t, g, slot, token)
}

func snapshotObject(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var doc map[string]interface{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("snapshot is not a JSON object: %v", err)
	}
	return doc
}

func snapshotListField(t *testing.T, doc map[string]interface{}, key string) []interface{} {
	t.Helper()
	v, ok := doc[key].([]interface{})
	if !ok {
		t.Fatalf("snapshot field %q is not a list", key)
	}
	return v
}

func snapshotListItem(t *testing.T, list []interface{}, idx int) map[string]interface{} {
	t.Helper()
	if idx >= len(list) {
		t.Fatalf("snapshot list has %d items, want index %d", len(list), idx)
	}
	v, ok := list[idx].(map[string]interface{})
	if !ok {
		t.Fatalf("snapshot list item %d is not an object", idx)
	}
	return v
}

func snapshotNumber(t *testing.T, m map[string]interface{}, key string) float64 {
	t.Helper()
	v, ok := m[key].(float64)
	if !ok {
		t.Fatalf("snapshot field %q is not a number", key)
	}
	return v
}

func filterSnapshotList(t *testing.T, list []interface{}, keep func(map[string]interface{}) bool) []interface{} {
	t.Helper()
	out := make([]interface{}, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]interface{})
		if !ok {
			t.Fatalf("snapshot list item is not an object")
		}
		if keep(m) {
			out = append(out, item)
		}
	}
	return out
}

func snapshotSlotByID(t *testing.T, doc map[string]interface{}, id int) map[string]interface{} {
	t.Helper()
	for _, item := range snapshotListField(t, doc, "slots") {
		m := item.(map[string]interface{})
		if int(snapshotNumber(t, m, "slot")) == id {
			return m
		}
	}
	t.Fatalf("snapshot has no slot %d", id)
	return nil
}

func snapshotLeaseByID(t *testing.T, doc map[string]interface{}, id uint64) map[string]interface{} {
	t.Helper()
	for _, item := range snapshotListField(t, doc, "leases") {
		m := item.(map[string]interface{})
		if uint64(snapshotNumber(t, m, "id")) == id {
			return m
		}
	}
	t.Fatalf("snapshot has no lease %d", id)
	return nil
}

func mutateSnapshot(t *testing.T, data []byte, fn func(doc map[string]interface{})) []byte {
	t.Helper()
	doc := snapshotObject(t, data)
	fn(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal mutated snapshot: %v", err)
	}
	return out
}

func TestNewSlotFenceGateRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{Slots: -1, MaxLeases: 1, MaxCost: 1, MaxTTL: 1},
		{Slots: 1, MaxLeases: 0, MaxCost: 1, MaxTTL: 1},
		{Slots: 1, MaxLeases: 1, MaxCost: 0, MaxTTL: 1},
		{Slots: 1, MaxLeases: 1, MaxCost: 1, MaxTTL: 0},
	}
	for i, cfg := range cases {
		g, err := impl.NewSlotFenceGate(cfg)
		if !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
		if g != nil {
			t.Fatalf("case %d: expected nil gate, got %+v", i, g)
		}
	}
}

func TestRegisterOwnerRejectsBlankZeroAndDuplicate(t *testing.T) {
	g := newTestGate(t, testConfig())
	if err := g.RegisterOwner("", 10); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank owner: got %v", err)
	}
	if err := g.RegisterOwner("a", 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero quota: got %v", err)
	}
	if err := g.RegisterOwner("a", -5); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative quota: got %v", err)
	}
	mustOwner(t, g, "a", 10)
	if err := g.RegisterOwner("a", 20); !errors.Is(err, impl.ErrOwnerExists) {
		t.Fatalf("duplicate owner: got %v", err)
	}
	info, err := g.OwnerInfo("a")
	if err != nil || info.Name != "a" || info.Quota != 10 || info.Used != 0 || info.ActiveLeases != 0 {
		t.Fatalf("unexpected owner info: %+v err=%v", info, err)
	}
	if st := g.Stats(); st.Owners != 1 || st.Rejections != 4 {
		t.Fatalf("stats after registrations: %+v", st)
	}
}

func TestAssignSlotRejectsOutOfRangeUnknownOwnerAndTokenZero(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	for _, slot := range []int{0, -3, 5} {
		if err := g.AssignSlot(slot, "a", 1); !errors.Is(err, impl.ErrInvalidSlot) {
			t.Fatalf("slot %d: expected ErrInvalidSlot, got %v", slot, err)
		}
	}
	if err := g.AssignSlot(1, "ghost", 1); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("unknown owner: got %v", err)
	}
	if err := g.AssignSlot(1, "", 1); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("blank owner: got %v", err)
	}
	if err := g.AssignSlot(1, "a", 0); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("zero token: got %v", err)
	}
	mustAssign(t, g, 1, "a", 3)
	info, err := g.SlotInfo(1)
	if err != nil || info.Owner != "a" || info.Fence != 3 || info.MaxToken != 3 || info.Phase != impl.PhaseStable {
		t.Fatalf("unexpected slot info: %+v err=%v", info, err)
	}
	if err := g.AssignSlot(1, "a", 4); !errors.Is(err, impl.ErrSlotAssigned) {
		t.Fatalf("reassign: got %v", err)
	}
	// Tokens are tracked per slot, so the same number is a fresh burn on slot 2.
	mustAssign(t, g, 2, "a", 3)
	if st := g.Stats(); st.Slots != 2 || st.Assigned != 2 || st.Rejections != 7 {
		t.Fatalf("stats after assignments: %+v", st)
	}
}

func TestBeginMigrationRequiresAssignedSlotKnownTargetAndDistinctOwner(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustOwner(t, g, "b", 10)
	if err := g.BeginMigration(2, "b", 2); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("unassigned slot: got %v", err)
	}
	if err := g.BeginMigration(0, "b", 2); !errors.Is(err, impl.ErrInvalidSlot) {
		t.Fatalf("out of range: got %v", err)
	}
	mustAssign(t, g, 1, "a", 1)
	if err := g.BeginMigration(1, "ghost", 2); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("unknown target: got %v", err)
	}
	if err := g.BeginMigration(1, "a", 2); !errors.Is(err, impl.ErrSameOwner) {
		t.Fatalf("same owner: got %v", err)
	}
	mustBeginMigration(t, g, 1, "b", 2)
	info, err := g.SlotInfo(1)
	if err != nil {
		t.Fatalf("SlotInfo failed: %v", err)
	}
	if info.Phase != impl.PhaseFrozenPending || info.Owner != "a" || info.Source != "a" ||
		info.Target != "b" || info.Token != 2 || info.Fence != 1 || info.MaxToken != 2 {
		t.Fatalf("slot during pending freeze: %+v", info)
	}
	if err := g.BeginMigration(1, "b", 3); !errors.Is(err, impl.ErrMigrationActive) {
		t.Fatalf("second migration: got %v", err)
	}
	if st := g.Stats(); st.Rejections != 5 || st.Migrations != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestBeginMigrationRejectsTokenReuseAndRegression(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustOwner(t, g, "b", 10)
	mustAssign(t, g, 1, "a", 5)
	if err := g.BeginMigration(1, "b", 5); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("reuse of serving fence: got %v", err)
	}
	if err := g.BeginMigration(1, "b", 4); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("regression: got %v", err)
	}
	mustBeginMigration(t, g, 1, "b", 6)
	if err := g.AbortMigration(1, 6); err != nil {
		t.Fatalf("AbortMigration failed: %v", err)
	}
	if err := g.BeginMigration(1, "b", 6); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("burned token reuse: got %v", err)
	}
	mustBeginMigration(t, g, 1, "b", 7)
	if err := g.AbortMigration(1, 7); err != nil {
		t.Fatalf("second abort failed: %v", err)
	}
	info, err := g.SlotInfo(1)
	if err != nil || info.Fence != 5 || info.MaxToken != 7 || info.Phase != impl.PhaseStable {
		t.Fatalf("slot after burned tokens: %+v err=%v", info, err)
	}
	if st := g.Stats(); st.Aborts != 2 || st.Migrations != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestMigrationFreezeClaimConfirmRevokesOldFence(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 20)
	mustOwner(t, g, "b", 20)
	mustAssign(t, g, 1, "a", 1)
	first := mustGrant(t, g, 1, 1, 2, 100, 0)
	second := mustGrant(t, g, 1, 1, 3, 100, 0)
	if a, _ := g.OwnerInfo("a"); a.Used != 5 || a.ActiveLeases != 2 {
		t.Fatalf("source before migration: %+v", a)
	}

	mustBeginMigration(t, g, 1, "b", 2)
	if info, _ := g.SlotInfo(1); info.Phase != impl.PhaseFrozenPending {
		t.Fatalf("phase after begin: %v", info.Phase)
	}
	mustFreeze(t, g, 1, 2)
	if info, _ := g.SlotInfo(1); info.Phase != impl.PhaseFrozen {
		t.Fatalf("phase after freeze: %v", info.Phase)
	}
	mustClaim(t, g, 1, 2)
	if info, _ := g.SlotInfo(1); info.Phase != impl.PhaseClaimed {
		t.Fatalf("phase after claim: %v", info.Phase)
	}
	mustConfirm(t, g, 1, 2)
	info, err := g.SlotInfo(1)
	if err != nil {
		t.Fatalf("SlotInfo failed: %v", err)
	}
	if info.Owner != "b" || info.Fence != 2 || info.MaxToken != 2 || info.Phase != impl.PhaseStable ||
		info.Source != "" || info.Target != "" || info.Token != 0 {
		t.Fatalf("slot after confirm: %+v", info)
	}
	if info.Leases != 0 {
		t.Fatalf("old leases still counted on the slot: %d", info.Leases)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("source quota not returned by confirm: %+v", a)
	}
	if b, _ := g.OwnerInfo("b"); b.Used != 0 || b.ActiveLeases != 0 {
		t.Fatalf("target quota before grants: %+v", b)
	}
	for _, id := range []uint64{first, second} {
		l, err := g.LeaseInfo(id)
		if err != nil || l.State != impl.LeaseRevoked || l.Owner != "a" || l.Fence != 1 {
			t.Fatalf("old lease %d after handoff: %+v err=%v", id, l, err)
		}
	}
	if err := g.Release(first); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("release revoked lease: got %v", err)
	}
	if err := g.Renew(first, 1, 10, 0); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("renew revoked lease: got %v", err)
	}
	mustGrant(t, g, 1, 2, 1, 100, 0)
	if b, _ := g.OwnerInfo("b"); b.Used != 1 || b.ActiveLeases != 1 {
		t.Fatalf("new owner accounting: %+v", b)
	}
	if st := g.Stats(); st.Migrations != 1 || st.Revoked != 2 || st.ActiveLeases != 1 || st.CapacityUsed != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestHandshakeOrderingAndRepeatedStepsRejected(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustOwner(t, g, "b", 10)
	mustAssign(t, g, 1, "a", 1)
	mustBeginMigration(t, g, 1, "b", 2)
	if err := g.ClaimTarget(1, 2); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("claim before freeze: got %v", err)
	}
	if err := g.ConfirmTarget(1, 2); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("confirm before freeze: got %v", err)
	}
	if info, _ := g.SlotInfo(1); info.Phase != impl.PhaseFrozenPending {
		t.Fatalf("phase moved on rejected steps: %v", info.Phase)
	}
	mustFreeze(t, g, 1, 2)
	if err := g.FreezeSource(1, 2); !errors.Is(err, impl.ErrAlreadyFrozen) {
		t.Fatalf("double freeze: got %v", err)
	}
	if err := g.ConfirmTarget(1, 2); !errors.Is(err, impl.ErrNotClaimed) {
		t.Fatalf("confirm before claim: got %v", err)
	}
	mustClaim(t, g, 1, 2)
	if err := g.ClaimTarget(1, 2); !errors.Is(err, impl.ErrAlreadyClaimed) {
		t.Fatalf("double claim: got %v", err)
	}
	if err := g.FreezeSource(1, 2); !errors.Is(err, impl.ErrAlreadyFrozen) {
		t.Fatalf("freeze after claim: got %v", err)
	}
	if info, _ := g.SlotInfo(1); info.Phase != impl.PhaseClaimed {
		t.Fatalf("phase disturbed by repeats: %v", info.Phase)
	}
	mustConfirm(t, g, 1, 2)
	if info, _ := g.SlotInfo(1); info.Owner != "b" || info.Fence != 2 || info.Phase != impl.PhaseStable {
		t.Fatalf("slot after confirm: %+v", info)
	}
	if st := g.Stats(); st.Migrations != 1 {
		t.Fatalf("migrations=%d, want 1", st.Migrations)
	}
}

func TestAbortRollsBackToSourceAndBurnsToken(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustOwner(t, g, "b", 10)
	mustAssign(t, g, 1, "a", 1)
	leaseID := mustGrant(t, g, 1, 1, 1, 100, 0)
	mustBeginMigration(t, g, 1, "b", 2)
	if err := g.AbortMigration(1, 3); !errors.Is(err, impl.ErrTokenStale) {
		t.Fatalf("abort with wrong token: got %v", err)
	}
	if err := g.AbortMigration(1, 2); err != nil {
		t.Fatalf("abort pending: %v", err)
	}
	info, _ := g.SlotInfo(1)
	if info.Owner != "a" || info.Fence != 1 || info.MaxToken != 2 || info.Phase != impl.PhaseStable ||
		info.Source != "" || info.Target != "" || info.Token != 0 {
		t.Fatalf("slot after abort: %+v", info)
	}
	// Abort must not retire leases: only a confirmed handoff does that.
	if l, _ := g.LeaseInfo(leaseID); l.State != impl.LeaseActive {
		t.Fatalf("abort retired a lease: %+v", l)
	}
	if err := g.Renew(leaseID, 1, 10, 1); err != nil {
		t.Fatalf("renew after abort: %v", err)
	}
	if _, err := g.Grant(1, 2, 1, 10, 0); !errors.Is(err, impl.ErrTokenStale) {
		t.Fatalf("burned token served: got %v", err)
	}
	if err := g.BeginMigration(1, "b", 2); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("retry with burned token: got %v", err)
	}
	mustBeginMigration(t, g, 1, "b", 3)
	mustFreeze(t, g, 1, 3)
	mustClaim(t, g, 1, 3)
	if err := g.AbortMigration(1, 3); err != nil {
		t.Fatalf("abort claimed: %v", err)
	}
	if l, _ := g.LeaseInfo(leaseID); l.State != impl.LeaseActive {
		t.Fatalf("second abort retired a lease: %+v", l)
	}
	if info, _ := g.SlotInfo(1); info.Owner != "a" || info.Fence != 1 || info.MaxToken != 3 {
		t.Fatalf("slot after second abort: %+v", info)
	}
	if err := g.BeginMigration(1, "b", 3); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("second burned token reuse: got %v", err)
	}
	mustBeginMigration(t, g, 1, "b", 4)
	if err := g.AbortMigration(1, 4); err != nil {
		t.Fatalf("abort third migration: %v", err)
	}
	if st := g.Stats(); st.Aborts != 3 || st.Grants != 1 || st.Renewals != 1 || st.Revoked != 0 || st.ActiveLeases != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestAbortAfterConfirmRejected(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustOwner(t, g, "b", 10)
	mustAssign(t, g, 1, "a", 1)
	leaseID := mustGrant(t, g, 1, 1, 2, 100, 0)
	mustHandoff(t, g, 1, "b", 2)
	if err := g.AbortMigration(1, 2); !errors.Is(err, impl.ErrNoMigration) {
		t.Fatalf("abort confirmed migration: got %v", err)
	}
	if err := g.AbortMigration(1, 99); !errors.Is(err, impl.ErrNoMigration) {
		t.Fatalf("abort with foreign token: got %v", err)
	}
	// Abort must not resurrect what confirm already revoked.
	if l, _ := g.LeaseInfo(leaseID); l.State != impl.LeaseRevoked {
		t.Fatalf("abort revived a revoked lease: %+v", l)
	}
	if err := g.Release(leaseID); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("release after failed abort: got %v", err)
	}
	if info, _ := g.SlotInfo(1); info.Owner != "b" || info.Fence != 2 || info.MaxToken != 2 {
		t.Fatalf("confirmed slot disturbed: %+v", info)
	}
	if err := g.BeginMigration(1, "a", 2); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("reuse of adopted token: got %v", err)
	}
	mustBeginMigration(t, g, 1, "a", 3)
	if info, _ := g.SlotInfo(1); info.Target != "a" || info.Token != 3 || info.Owner != "b" {
		t.Fatalf("migration back: %+v", info)
	}
	if err := g.AbortMigration(1, 3); err != nil {
		t.Fatalf("abort migration back: %v", err)
	}
	if info, _ := g.SlotInfo(1); info.Owner != "b" || info.Fence != 2 {
		t.Fatalf("slot after aborting return migration: %+v", info)
	}
	if st := g.Stats(); st.Migrations != 1 || st.Aborts != 1 || st.Revoked != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestGrantRequiresStableSlotAndCurrentFence(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustOwner(t, g, "b", 10)
	if _, err := g.Grant(2, 1, 1, 10, 0); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("unassigned slot: got %v", err)
	}
	if _, err := g.Grant(0, 1, 1, 10, 0); !errors.Is(err, impl.ErrInvalidSlot) {
		t.Fatalf("out of range: got %v", err)
	}
	mustAssign(t, g, 1, "a", 1)
	if _, err := g.Grant(1, 0, 1, 10, 0); !errors.Is(err, impl.ErrTokenStale) {
		t.Fatalf("zero token: got %v", err)
	}
	if _, err := g.Grant(1, 2, 1, 10, 0); !errors.Is(err, impl.ErrTokenStale) {
		t.Fatalf("future token: got %v", err)
	}
	mustBeginMigration(t, g, 1, "b", 2)
	if _, err := g.Grant(1, 1, 1, 10, 0); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("grant while pending freeze: got %v", err)
	}
	mustFreeze(t, g, 1, 2)
	if _, err := g.Grant(1, 1, 1, 10, 0); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("grant while frozen: got %v", err)
	}
	mustClaim(t, g, 1, 2)
	if _, err := g.Grant(1, 1, 1, 10, 0); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("grant while claimed: got %v", err)
	}
	if err := g.AbortMigration(1, 2); err != nil {
		t.Fatalf("abort: %v", err)
	}
	mustGrant(t, g, 1, 1, 1, 10, 0)
	if st := g.Stats(); st.Grants != 1 || st.ActiveLeases != 1 || st.CapacityUsed != 1 {
		t.Fatalf("rejected grants leaked state: %+v", st)
	}
}

func TestGrantRejectsInvalidCostAndTTL(t *testing.T) {
	cfg := impl.Config{Slots: 2, MaxLeases: 10, MaxCost: 100, MaxTTL: 50}
	g := newTestGate(t, cfg)
	mustOwner(t, g, "a", 1000)
	mustAssign(t, g, 1, "a", 1)
	cases := []struct {
		cost int64
		ttl  uint64
	}{
		{0, 1},
		{-1, 1},
		{101, 1},
		{1, 0},
		{1, 51},
		{1, 10},
	}
	for i, tc := range cases {
		now := uint64(0)
		if i == len(cases)-1 {
			now = ^uint64(0) - 2
		}
		if _, err := g.Grant(1, 1, tc.cost, tc.ttl, now); !errors.Is(err, impl.ErrInvalidCost) {
			t.Fatalf("case %d cost=%d ttl=%d: expected ErrInvalidCost, got %v", i, tc.cost, tc.ttl, err)
		}
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 {
		t.Fatalf("rejected grants leaked state: %+v", st)
	}
	id := mustGrant(t, g, 1, 1, 100, 50, 0)
	l, _ := g.LeaseInfo(id)
	if l.Deadline != 50 {
		t.Fatalf("max cost/ttl deadline=%d, want 50", l.Deadline)
	}
	id = mustGrant(t, g, 1, 1, 100, 50, ^uint64(0)-50)
	l, _ = g.LeaseInfo(id)
	if l.Deadline != ^uint64(0) {
		t.Fatalf("overflow boundary deadline=%d, want max", l.Deadline)
	}
}

func TestGrantQuotaExhaustionKeepsStateStable(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustAssign(t, g, 1, "a", 1)
	first := mustGrant(t, g, 1, 1, 7, 10, 0)
	second := mustGrant(t, g, 1, 1, 3, 10, 0)
	if _, err := g.Grant(1, 1, 1, 10, 0); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("over quota: got %v", err)
	}
	info, _ := g.OwnerInfo("a")
	if info.Used != 10 || info.ActiveLeases != 2 {
		t.Fatalf("owner after rejection: %+v", info)
	}
	if err := g.Release(second); err != nil {
		t.Fatalf("release: %v", err)
	}
	mustGrant(t, g, 1, 1, 2, 10, 0)
	info, _ = g.OwnerInfo("a")
	if info.Used != 9 || info.ActiveLeases != 2 {
		t.Fatalf("owner after partial release: %+v", info)
	}
	if _, err := g.Grant(1, 1, 2, 10, 0); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("second over quota: got %v", err)
	}
	if st := g.Stats(); st.Grants != 3 || st.ActiveLeases != 2 || st.CapacityUsed != 9 {
		t.Fatalf("stats: %+v", st)
	}
	if l, err := g.LeaseInfo(first); err != nil || l.State != impl.LeaseActive {
		t.Fatalf("first lease disturbed: %+v err=%v", l, err)
	}
}

func TestRenewExtendsAndRejectsRevokedOldFence(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 20)
	mustOwner(t, g, "b", 20)
	mustAssign(t, g, 1, "a", 1)
	old := mustGrant(t, g, 1, 1, 4, 10, 0)
	if err := g.Renew(old, 1, 20, 5); err != nil {
		t.Fatalf("renew before migration: %v", err)
	}
	if l, _ := g.LeaseInfo(old); l.Deadline != 25 {
		t.Fatalf("deadline=%d, want 25", l.Deadline)
	}
	mustHandoff(t, g, 1, "b", 2)
	if l, _ := g.LeaseInfo(old); l.State != impl.LeaseRevoked {
		t.Fatalf("handoff did not revoke the old lease: %+v", l)
	}
	if err := g.Renew(old, 1, 5, 6); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("renew revoked lease with old token: got %v", err)
	}
	// The adopted fence is newer than the lease fence: still revoked, never adopted.
	if err := g.Renew(old, 2, 5, 6); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("renew revoked lease with new token: got %v", err)
	}
	if err := g.Release(old); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("release revoked lease: got %v", err)
	}
	fresh := mustGrant(t, g, 1, 2, 1, 10, 6)
	if err := g.Renew(fresh, 2, 10, 7); err != nil {
		t.Fatalf("renew fresh lease: %v", err)
	}
	if l, _ := g.LeaseInfo(fresh); l.Deadline != 17 {
		t.Fatalf("fresh deadline=%d, want 17", l.Deadline)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("old owner accounting: %+v", a)
	}
	if b, _ := g.OwnerInfo("b"); b.Used != 1 || b.ActiveLeases != 1 {
		t.Fatalf("new owner accounting: %+v", b)
	}
	if st := g.Stats(); st.Renewals != 2 || st.Revoked != 1 || st.Migrations != 1 || st.ActiveLeases != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRenewRejectsExpiredAndReleasedLeases(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustAssign(t, g, 1, "a", 1)
	expiring := mustGrant(t, g, 1, 1, 2, 5, 10)
	if err := g.Renew(expiring, 1, 5, 15); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew at deadline: got %v", err)
	}
	if l, _ := g.LeaseInfo(expiring); l.State != impl.LeaseExpired {
		t.Fatalf("lease state after deadline renew: %v", l.State)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("quota after expiry: %+v", a)
	}
	if err := g.Renew(expiring, 1, 5, 16); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renew expired lease: got %v", err)
	}
	if err := g.Release(expiring); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("release expired lease: got %v", err)
	}
	released := mustGrant(t, g, 1, 1, 3, 5, 0)
	if err := g.Release(released); err != nil {
		t.Fatalf("release: %v", err)
	}
	if err := g.Renew(released, 1, 5, 1); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("renew released lease: got %v", err)
	}
	if err := g.Release(released); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("double release: got %v", err)
	}
	if n := g.Expire(1000); n != 0 {
		t.Fatalf("Expire after state transitions=%d, want 0", n)
	}
	if st := g.Stats(); st.Expired != 1 || st.Released != 1 || st.ActiveLeases != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestRenewDuringFrozenMigrationRejectedButAbortRestores(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustOwner(t, g, "b", 10)
	mustAssign(t, g, 1, "a", 1)
	id := mustGrant(t, g, 1, 1, 2, 100, 0)
	mustBeginMigration(t, g, 1, "b", 2)
	if err := g.Renew(id, 1, 10, 1); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("renew while pending freeze: got %v", err)
	}
	if err := g.AbortMigration(1, 2); err != nil {
		t.Fatalf("abort: %v", err)
	}
	if err := g.Renew(id, 1, 10, 1); err != nil {
		t.Fatalf("renew after abort: %v", err)
	}
	if l, _ := g.LeaseInfo(id); l.Deadline != 11 {
		t.Fatalf("deadline after restored renewal=%d, want 11", l.Deadline)
	}
	mustBeginMigration(t, g, 1, "b", 3)
	mustFreeze(t, g, 1, 3)
	if err := g.Renew(id, 1, 10, 2); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("renew while frozen: got %v", err)
	}
	mustClaim(t, g, 1, 3)
	if err := g.Renew(id, 1, 10, 2); !errors.Is(err, impl.ErrSlotFrozen) {
		t.Fatalf("renew while claimed: got %v", err)
	}
	if err := g.AbortMigration(1, 3); err != nil {
		t.Fatalf("second abort: %v", err)
	}
	if err := g.Renew(id, 1, 10, 2); err != nil {
		t.Fatalf("renew after second abort: %v", err)
	}
	if l, _ := g.LeaseInfo(id); l.Deadline != 12 {
		t.Fatalf("deadline=%d, want 12", l.Deadline)
	}
	if st := g.Stats(); st.Renewals != 2 || st.Aborts != 2 || st.Migrations != 0 || st.Revoked != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestReleaseUnknownDoubleReleaseAndQuotaAccounting(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustAssign(t, g, 1, "a", 1)
	if err := g.Release(999); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("unknown lease: got %v", err)
	}
	id := mustGrant(t, g, 1, 1, 6, 10, 0)
	if a, _ := g.OwnerInfo("a"); a.Used != 6 || a.ActiveLeases != 1 {
		t.Fatalf("owner before release: %+v", a)
	}
	if err := g.Release(id); err != nil {
		t.Fatalf("release: %v", err)
	}
	if l, _ := g.LeaseInfo(id); l.State != impl.LeaseReleased {
		t.Fatalf("lease state=%v, want released", l.State)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("owner after release: %+v", a)
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 || st.Released != 1 {
		t.Fatalf("stats after release: %+v", st)
	}
	if err := g.Release(id); !errors.Is(err, impl.ErrLeaseReleased) {
		t.Fatalf("double release: got %v", err)
	}
	mustGrant(t, g, 1, 1, 6, 10, 0)
	if a, _ := g.OwnerInfo("a"); a.Used != 6 || a.ActiveLeases != 1 {
		t.Fatalf("quota was not returned: %+v", a)
	}
	if st := g.Stats(); st.Released != 1 || st.Grants != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestExpireReleasesOnlyDueLeases(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustAssign(t, g, 1, "a", 1)
	due := mustGrant(t, g, 1, 1, 2, 5, 10)
	live := mustGrant(t, g, 1, 1, 3, 20, 10)
	if n := g.Expire(14); n != 0 {
		t.Fatalf("Expire(14)=%d, want 0", n)
	}
	if n := g.Expire(15); n != 1 {
		t.Fatalf("Expire(15)=%d, want 1", n)
	}
	if l, _ := g.LeaseInfo(due); l.State != impl.LeaseExpired {
		t.Fatalf("due lease state=%v", l.State)
	}
	if l, _ := g.LeaseInfo(live); l.State != impl.LeaseActive {
		t.Fatalf("live lease state=%v", l.State)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 3 || a.ActiveLeases != 1 {
		t.Fatalf("owner after boundary expire: %+v", a)
	}
	if n := g.Expire(15); n != 0 {
		t.Fatalf("repeated Expire(15)=%d, want 0", n)
	}
	if n := g.Expire(30); n != 1 {
		t.Fatalf("Expire(30)=%d, want 1", n)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("owner after final expire: %+v", a)
	}
	if st := g.Stats(); st.Expired != 2 || st.ActiveLeases != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestReadViewsForSlotOwnerAndLease(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustOwner(t, g, "b", 20)
	mustAssign(t, g, 1, "a", 4)
	id := mustGrant(t, g, 1, 4, 2, 7, 3)
	si, err := g.SlotInfo(1)
	if err != nil || si.Slot != 1 || si.Owner != "a" || si.Fence != 4 || si.MaxToken != 4 ||
		si.Phase != impl.PhaseStable || si.Source != "" || si.Target != "" || si.Token != 0 || si.Leases != 1 {
		t.Fatalf("slot view: %+v err=%v", si, err)
	}
	oa, err := g.OwnerInfo("a")
	if err != nil || oa.Quota != 10 || oa.Used != 2 || oa.ActiveLeases != 1 {
		t.Fatalf("owner a view: %+v err=%v", oa, err)
	}
	ob, err := g.OwnerInfo("b")
	if err != nil || ob.Quota != 20 || ob.Used != 0 || ob.ActiveLeases != 0 {
		t.Fatalf("owner b view: %+v err=%v", ob, err)
	}
	l, err := g.LeaseInfo(id)
	if err != nil || l.ID != id || l.Slot != 1 || l.Owner != "a" || l.Fence != 4 ||
		l.Cost != 2 || l.Deadline != 10 || l.State != impl.LeaseActive {
		t.Fatalf("lease view: %+v err=%v", l, err)
	}
	if _, err := g.SlotInfo(2); !errors.Is(err, impl.ErrSlotUnassigned) {
		t.Fatalf("unassigned slot view: got %v", err)
	}
	if _, err := g.SlotInfo(0); !errors.Is(err, impl.ErrInvalidSlot) {
		t.Fatalf("slot 0 view: got %v", err)
	}
	if _, err := g.SlotInfo(5); !errors.Is(err, impl.ErrInvalidSlot) {
		t.Fatalf("slot 5 view: got %v", err)
	}
	if _, err := g.OwnerInfo("ghost"); !errors.Is(err, impl.ErrOwnerUnknown) {
		t.Fatalf("unknown owner view: got %v", err)
	}
	if _, err := g.LeaseInfo(999); !errors.Is(err, impl.ErrLeaseUnknown) {
		t.Fatalf("unknown lease view: got %v", err)
	}
	if st := g.Stats(); st.CapacityUsed != 2 || st.ActiveLeases != 1 || st.Slots != 1 || st.Owners != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestSnapshotRestoreRoundTripPreservesMigrationState(t *testing.T) {
	cfg := impl.Config{Slots: 4, MaxLeases: 64, MaxCost: 100, MaxTTL: 1000}
	g := newTestGate(t, cfg)
	mustOwner(t, g, "a", 50)
	mustOwner(t, g, "b", 50)
	mustAssign(t, g, 1, "a", 1)
	mustAssign(t, g, 2, "b", 3)
	l1 := mustGrant(t, g, 1, 1, 5, 100, 1)
	l2 := mustGrant(t, g, 1, 1, 7, 200, 1)
	l3 := mustGrant(t, g, 2, 3, 2, 50, 2)
	mustBeginMigration(t, g, 1, "b", 2)
	mustFreeze(t, g, 1, 2)
	mustClaim(t, g, 1, 2)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newTestGate(t, cfg)
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	si, err := other.SlotInfo(1)
	if err != nil || si.Owner != "a" || si.Fence != 1 || si.MaxToken != 2 ||
		si.Phase != impl.PhaseClaimed || si.Source != "a" || si.Target != "b" || si.Token != 2 || si.Leases != 2 {
		t.Fatalf("restored slot 1: %+v err=%v", si, err)
	}
	si2, err := other.SlotInfo(2)
	if err != nil || si2.Owner != "b" || si2.Fence != 3 || si2.MaxToken != 3 || si2.Leases != 1 {
		t.Fatalf("restored slot 2: %+v err=%v", si2, err)
	}
	if a, _ := other.OwnerInfo("a"); a.Used != 12 || a.ActiveLeases != 2 {
		t.Fatalf("restored owner a: %+v", a)
	}
	if b, _ := other.OwnerInfo("b"); b.Used != 2 || b.ActiveLeases != 1 {
		t.Fatalf("restored owner b: %+v", b)
	}
	for _, tc := range []struct {
		id       uint64
		deadline uint64
	}{{l1, 101}, {l2, 201}, {l3, 52}} {
		l, err := other.LeaseInfo(tc.id)
		if err != nil || l.Deadline != tc.deadline || l.State != impl.LeaseActive {
			t.Fatalf("restored lease %d: %+v err=%v", tc.id, l, err)
		}
	}
	if st := other.Stats(); st.ActiveLeases != 3 || st.CapacityUsed != 14 || st.Migrations != 0 {
		t.Fatalf("restored stats: %+v", st)
	}
	mustConfirm(t, other, 1, 2)
	if si, _ := other.SlotInfo(1); si.Owner != "b" || si.Fence != 2 || si.Phase != impl.PhaseStable {
		t.Fatalf("restored migration did not finish: %+v", si)
	}
	if a, _ := other.OwnerInfo("a"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("source quota after restored confirm: %+v", a)
	}
	if l, _ := other.LeaseInfo(l1); l.State != impl.LeaseRevoked {
		t.Fatalf("restored old lease not revoked: %+v", l)
	}
	mustGrant(t, other, 1, 2, 1, 10, 3)
	if st := other.Stats(); st.Migrations != 1 || st.Revoked != 2 || st.ActiveLeases != 2 || st.CapacityUsed != 3 {
		t.Fatalf("stats after restored confirm: %+v", st)
	}
}

func TestRestoreRejectsCorruptAndVersionMismatchAtomically(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustAssign(t, g, 1, "a", 1)
	id := mustGrant(t, g, 1, 1, 4, 10, 0)
	if err := g.Restore([]byte("{")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("corrupt snapshot: got %v", err)
	}
	if err := g.Restore([]byte("null")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("null snapshot: got %v", err)
	}
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	badVersion := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		doc["version"] = float64(99)
	})
	if err := g.Restore(badVersion); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("version mismatch: got %v", err)
	}
	zeroNext := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		doc["next_id"] = float64(0)
	})
	if err := g.Restore(zeroNext); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("zero next id: got %v", err)
	}
	staleNext := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		lease := snapshotListItem(t, snapshotListField(t, doc, "leases"), 0)
		doc["next_id"] = lease["id"]
	})
	if err := g.Restore(staleNext); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("reused next id: got %v", err)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 4 || a.ActiveLeases != 1 {
		t.Fatalf("live owner changed after rejected restores: %+v", a)
	}
	if l, _ := g.LeaseInfo(id); l.State != impl.LeaseActive {
		t.Fatalf("live lease changed after rejected restores: %+v", l)
	}
	if si, _ := g.SlotInfo(1); si.Owner != "a" || si.Fence != 1 {
		t.Fatalf("live slot changed after rejected restores: %+v", si)
	}
	fresh := newTestGate(t, testConfig())
	if err := fresh.Restore(good); err != nil {
		t.Fatalf("good snapshot rejected: %v", err)
	}
	if l, err := fresh.LeaseInfo(id); err != nil || l.State != impl.LeaseActive || l.Cost != 4 {
		t.Fatalf("lease after good restore: %+v err=%v", l, err)
	}
}

func TestRestoreRejectsFenceAndQuotaInconsistencyAtomically(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustAssign(t, g, 1, "a", 5)
	active := mustGrant(t, g, 1, 5, 4, 10, 0)
	tomb := mustGrant(t, g, 1, 5, 2, 10, 0)
	if err := g.Release(tomb); err != nil {
		t.Fatalf("release tombstone: %v", err)
	}
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(doc map[string]interface{})
	}{
		{"max-token-below-fence", func(doc map[string]interface{}) {
			slot := snapshotSlotByID(t, doc, 1)
			slot["max_token"] = float64(4)
		}},
		{"owner-used-mismatch", func(doc map[string]interface{}) {
			owner := snapshotListItem(t, snapshotListField(t, doc, "owners"), 0)
			owner["used"] = float64(3)
		}},
		{"lease-cost-mismatch", func(doc map[string]interface{}) {
			lease := snapshotLeaseByID(t, doc, active)
			lease["cost"] = float64(5)
		}},
		{"invalid-phase", func(doc map[string]interface{}) {
			slot := snapshotSlotByID(t, doc, 1)
			slot["phase"] = float64(9)
		}},
		{"zero-lease-fence", func(doc map[string]interface{}) {
			lease := snapshotLeaseByID(t, doc, active)
			lease["fence"] = float64(0)
		}},
		{"duplicate-slot", func(doc map[string]interface{}) {
			slots := snapshotListField(t, doc, "slots")
			doc["slots"] = append(slots, slots[0])
		}},
	}
	for _, tc := range cases {
		bad := mutateSnapshot(t, good, tc.mutate)
		if err := g.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: expected ErrInvalidSnapshot, got %v", tc.name, err)
		}
		if a, _ := g.OwnerInfo("a"); a.Used != 4 || a.ActiveLeases != 1 {
			t.Fatalf("%s: live owner changed: %+v", tc.name, a)
		}
		if l, _ := g.LeaseInfo(active); l.State != impl.LeaseActive {
			t.Fatalf("%s: live active lease changed: %+v", tc.name, l)
		}
		if l, _ := g.LeaseInfo(tomb); l.State != impl.LeaseReleased {
			t.Fatalf("%s: live tombstone changed: %+v", tc.name, l)
		}
		if si, _ := g.SlotInfo(1); si.Fence != 5 || si.MaxToken != 5 {
			t.Fatalf("%s: live slot changed: %+v", tc.name, si)
		}
	}
	fresh := newTestGate(t, testConfig())
	if err := fresh.Restore(good); err != nil {
		t.Fatalf("good snapshot rejected: %v", err)
	}
	if a, _ := fresh.OwnerInfo("a"); a.Used != 4 || a.ActiveLeases != 1 {
		t.Fatalf("restored owner: %+v", a)
	}
	if l, _ := fresh.LeaseInfo(tomb); l.State != impl.LeaseReleased {
		t.Fatalf("restored tombstone: %+v", l)
	}
}

func TestRestorePreservesBurnedTokenAcrossRestart(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 10)
	mustOwner(t, g, "b", 10)
	mustAssign(t, g, 1, "a", 2)
	mustBeginMigration(t, g, 1, "b", 5)
	if err := g.AbortMigration(1, 5); err != nil {
		t.Fatalf("abort: %v", err)
	}
	mustGrant(t, g, 1, 2, 1, 10, 0)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newTestGate(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	si, err := other.SlotInfo(1)
	if err != nil || si.Fence != 2 || si.MaxToken != 5 || si.Phase != impl.PhaseStable {
		t.Fatalf("restored burned slot: %+v err=%v", si, err)
	}
	if err := other.BeginMigration(1, "b", 5); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("burned token after restart: got %v", err)
	}
	if err := other.BeginMigration(1, "b", 4); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("regressed token after restart: got %v", err)
	}
	mustGrant(t, other, 1, 2, 1, 10, 5)
	mustBeginMigration(t, other, 1, "b", 6)
	if si, _ := other.SlotInfo(1); si.Target != "b" || si.Token != 6 || si.MaxToken != 6 {
		t.Fatalf("migration after restart: %+v", si)
	}
	if a, _ := other.OwnerInfo("a"); a.Used != 2 || a.ActiveLeases != 2 {
		t.Fatalf("owner after restart: %+v", a)
	}
}

func TestConcurrentGrant64ExactQuota(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 64)
	mustAssign(t, g, 1, "a", 1)
	const workers = 64
	ids := make(chan uint64, workers)
	errorsCh := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := g.Grant(1, 1, 1, 100, 1)
			if err != nil {
				errorsCh <- err
				return
			}
			ids <- id
		}()
	}
	wg.Wait()
	close(ids)
	close(errorsCh)
	for err := range errorsCh {
		t.Fatalf("unexpected grant failure: %v", err)
	}
	seen := make(map[uint64]struct{}, workers)
	for id := range ids {
		if _, ok := seen[id]; ok {
			t.Fatalf("duplicate lease id %d", id)
		}
		seen[id] = struct{}{}
	}
	if len(seen) != workers {
		t.Fatalf("succeeded=%d, want %d", len(seen), workers)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 64 || a.ActiveLeases != 64 {
		t.Fatalf("owner after burst: %+v", a)
	}
	if si, _ := g.SlotInfo(1); si.Leases != 64 {
		t.Fatalf("slot leases=%d, want 64", si.Leases)
	}
	if st := g.Stats(); st.Grants != 64 || st.ActiveLeases != 64 || st.CapacityUsed != 64 {
		t.Fatalf("stats after burst: %+v", st)
	}
	var released int64
	var releaseFail atomic.Int64
	for id := range seen {
		wg.Add(1)
		go func(id uint64) {
			defer wg.Done()
			if err := g.Release(id); err != nil {
				releaseFail.Add(1)
				return
			}
			atomic.AddInt64(&released, 1)
		}(id)
	}
	wg.Wait()
	if releaseFail.Load() != 0 {
		t.Fatalf("release failures: %d", releaseFail.Load())
	}
	if released != workers {
		t.Fatalf("released=%d, want %d", released, workers)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("owner after release burst: %+v", a)
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 || st.Released != 64 {
		t.Fatalf("stats after release burst: %+v", st)
	}
}

func TestConcurrentCapacity128ExactGrants(t *testing.T) {
	cfg := impl.Config{Slots: 2, MaxLeases: 64, MaxCost: 100, MaxTTL: 100}
	g := newTestGate(t, cfg)
	mustOwner(t, g, "a", 100)
	mustOwner(t, g, "b", 100)
	mustAssign(t, g, 1, "a", 1)
	mustAssign(t, g, 2, "b", 1)
	const workers = 128
	var ok, rejected int64
	ids := make(chan uint64, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			slot := 1
			if i%2 == 1 {
				slot = 2
			}
			id, err := g.Grant(slot, 1, 1, 100, 1)
			if err == nil {
				atomic.AddInt64(&ok, 1)
				ids <- id
				return
			}
			if !errors.Is(err, impl.ErrCapacityExceeded) {
				t.Errorf("unexpected error: %v", err)
				return
			}
			atomic.AddInt64(&rejected, 1)
		}(i)
	}
	wg.Wait()
	close(ids)
	if ok != 64 || rejected != 64 {
		t.Fatalf("ok=%d rejected=%d, want 64/64", ok, rejected)
	}
	seen := make(map[uint64]struct{}, 64)
	for id := range ids {
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate lease id %d", id)
		}
		seen[id] = struct{}{}
	}
	if len(seen) != 64 {
		t.Fatalf("collected %d ids, want 64", len(seen))
	}
	oa, _ := g.OwnerInfo("a")
	ob, _ := g.OwnerInfo("b")
	if oa.ActiveLeases+ob.ActiveLeases != 64 || oa.Used+ob.Used != 64 {
		t.Fatalf("owner split: a=%+v b=%+v", oa, ob)
	}
	if st := g.Stats(); st.ActiveLeases != 64 || st.CapacityUsed != 64 || st.Grants != 64 {
		t.Fatalf("stats after capacity race: %+v", st)
	}
	for id := range seen {
		if err := g.Release(id); err != nil {
			t.Fatalf("release %d: %v", id, err)
		}
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 || st.Released != 64 {
		t.Fatalf("stats after release: %+v", st)
	}
}

func TestConcurrentMigrationFenceInterleaving(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "src", 1000)
	mustOwner(t, g, "dst", 1000)
	mustAssign(t, g, 1, "src", 1)
	const pre = 8
	old := make([]uint64, 0, pre)
	for i := 0; i < pre; i++ {
		old = append(old, mustGrant(t, g, 1, 1, 1, 1<<18, 5))
	}
	stop := make(chan struct{})
	var success, frozen, stale, other atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				id, err := g.Grant(1, 1, 1, 1<<18, 10)
				if err == nil {
					success.Add(1)
					if rerr := g.Release(id); rerr != nil && !errors.Is(rerr, impl.ErrLeaseRevoked) {
						other.Add(1)
					}
					continue
				}
				switch {
				case errors.Is(err, impl.ErrSlotFrozen):
					frozen.Add(1)
				case errors.Is(err, impl.ErrTokenStale):
					stale.Add(1)
				default:
					other.Add(1)
				}
			}
		}()
	}
	for i := 0; i < 400; i++ {
		runtime.Gosched()
	}
	mustBeginMigration(t, g, 1, "dst", 2)
	mustFreeze(t, g, 1, 2)
	mustClaim(t, g, 1, 2)
	mustConfirm(t, g, 1, 2)
	for i := 0; i < 400; i++ {
		runtime.Gosched()
	}
	close(stop)
	wg.Wait()
	if other.Load() != 0 {
		t.Fatalf("unexpected errors during interleaving: %d", other.Load())
	}
	if success.Load()+frozen.Load()+stale.Load() == 0 {
		t.Fatal("interleaving workload did not run")
	}
	si, err := g.SlotInfo(1)
	if err != nil || si.Owner != "dst" || si.Fence != 2 || si.MaxToken != 2 || si.Phase != impl.PhaseStable {
		t.Fatalf("slot after interleaved handoff: %+v err=%v", si, err)
	}
	if src, _ := g.OwnerInfo("src"); src.Used != 0 || src.ActiveLeases != 0 {
		t.Fatalf("source accounting after interleaving: %+v", src)
	}
	if dst, _ := g.OwnerInfo("dst"); dst.Used != 0 || dst.ActiveLeases != 0 {
		t.Fatalf("target accounting after interleaving: %+v", dst)
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 || st.Migrations != 1 || st.Revoked < pre {
		t.Fatalf("stats after interleaving: %+v", st)
	}
	for i := 0; i < 64; i++ {
		if _, err := g.Grant(1, 1, 1, 10, 20); !errors.Is(err, impl.ErrTokenStale) {
			t.Fatalf("post-confirm grant with old fence: got %v", err)
		}
		if err := g.Renew(old[i%pre], 1, 10, 20); !errors.Is(err, impl.ErrLeaseRevoked) {
			t.Fatalf("post-confirm renew with old fence: got %v", err)
		}
		if err := g.Release(old[i%pre]); !errors.Is(err, impl.ErrLeaseRevoked) {
			t.Fatalf("post-confirm release with old fence: got %v", err)
		}
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 {
		t.Fatalf("stats after revoked probes: %+v", st)
	}
	mustGrant(t, g, 1, 2, 1, 10, 30)
	if st := g.Stats(); st.ActiveLeases != 1 || st.CapacityUsed != 1 {
		t.Fatalf("slot did not resume under new fence: %+v", st)
	}
}

func TestRestoreMissingSlotOrOwnerCannotRewindFence(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 20)
	mustOwner(t, g, "b", 20)
	mustAssign(t, g, 1, "a", 7)
	mustAssign(t, g, 2, "b", 3)
	leaseID := mustGrant(t, g, 1, 7, 4, 100, 0)
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	// A snapshot that silently dropped the live slot must be rejected whole.
	missingSlot := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		doc["slots"] = filterSnapshotList(t, snapshotListField(t, doc, "slots"), func(m map[string]interface{}) bool {
			return int(snapshotNumber(t, m, "slot")) != 1
		})
		doc["leases"] = filterSnapshotList(t, snapshotListField(t, doc, "leases"), func(m map[string]interface{}) bool {
			return int(snapshotNumber(t, m, "slot")) != 1
		})
		owner := snapshotListItem(t, snapshotListField(t, doc, "owners"), 0)
		owner["used"] = float64(0)
	})
	if err := g.Restore(missingSlot); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("missing slot restore: got %v", err)
	}
	assertRewindGuard(t, g, leaseID)

	// A snapshot that silently dropped a live owner must also be rejected.
	missingOwner := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		doc["owners"] = filterSnapshotList(t, snapshotListField(t, doc, "owners"), func(m map[string]interface{}) bool {
			return m["name"] != "b"
		})
		doc["slots"] = filterSnapshotList(t, snapshotListField(t, doc, "slots"), func(m map[string]interface{}) bool {
			return int(snapshotNumber(t, m, "slot")) != 2
		})
	})
	if err := g.Restore(missingOwner); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("missing owner restore: got %v", err)
	}
	if si, _ := g.SlotInfo(2); si.Owner != "b" || si.Fence != 3 {
		t.Fatalf("slot 2 after missing-owner restore: %+v", si)
	}
	if _, err := g.OwnerInfo("b"); err != nil {
		t.Fatalf("owner b vanished after rejected restore: %v", err)
	}
	assertRewindGuard(t, g, leaseID)

	// Lowering the burned token watermark must be rejected even when the
	// snapshot is internally consistent.
	lowerMax := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		slot := snapshotSlotByID(t, doc, 1)
		slot["max_token"] = float64(6)
		slot["fence"] = float64(6)
		lease := snapshotLeaseByID(t, doc, leaseID)
		lease["fence"] = float64(6)
	})
	if err := g.Restore(lowerMax); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("lower max token restore: got %v", err)
	}
	assertRewindGuard(t, g, leaseID)

	// Lowering only the serving fence is also a rewind.
	lowerFence := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		slot := snapshotSlotByID(t, doc, 1)
		slot["fence"] = float64(6)
	})
	if err := g.Restore(lowerFence); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("lower fence restore: got %v", err)
	}
	assertRewindGuard(t, g, leaseID)

	// The old token and the old owner are still unusable.
	if err := g.BeginMigration(1, "b", 7); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("old token after rejected restores: got %v", err)
	}
	if err := g.BeginMigration(1, "b", 6); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("regressed token after rejected restores: got %v", err)
	}
	if err := g.RegisterOwner("a", 5); !errors.Is(err, impl.ErrOwnerExists) {
		t.Fatalf("old owner recycled: got %v", err)
	}
	if err := g.AssignSlot(1, "a", 9); !errors.Is(err, impl.ErrSlotAssigned) {
		t.Fatalf("old slot re-assigned: got %v", err)
	}
	mustBeginMigration(t, g, 1, "b", 8)
	if err := g.AbortMigration(1, 8); err != nil {
		t.Fatalf("abort: %v", err)
	}
	mustGrant(t, g, 1, 7, 1, 10, 1)
	if a, _ := g.OwnerInfo("a"); a.Used != 5 || a.ActiveLeases != 2 {
		t.Fatalf("serving fence broken after rejected restores: %+v", a)
	}
}

func assertRewindGuard(t *testing.T, g *impl.SlotFenceGate, leaseID uint64) {
	t.Helper()
	si, err := g.SlotInfo(1)
	if err != nil || si.Owner != "a" || si.Fence != 7 || si.MaxToken != 7 || si.Phase != impl.PhaseStable {
		t.Fatalf("slot rewound: %+v err=%v", si, err)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 4 || a.ActiveLeases != 1 {
		t.Fatalf("quota rewound: %+v", a)
	}
	if l, _ := g.LeaseInfo(leaseID); l.State != impl.LeaseActive {
		t.Fatalf("lease rewound: %+v", l)
	}
	if st := g.Stats(); st.ActiveLeases != 1 || st.CapacityUsed != 4 {
		t.Fatalf("stats rewound: %+v", st)
	}
}

func TestRestoreAfterAbortCannotReviveBurnedMigration(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 20)
	mustOwner(t, g, "b", 20)
	mustAssign(t, g, 1, "a", 1)
	leaseID := mustGrant(t, g, 1, 1, 4, 100, 0)
	mustBeginMigration(t, g, 1, "b", 2)
	mustFreeze(t, g, 1, 2)
	mustClaim(t, g, 1, 2)
	mid, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := g.AbortMigration(1, 2); err != nil {
		t.Fatalf("AbortMigration failed: %v", err)
	}

	// Restoring the pre-abort snapshot into the same gate would revive the
	// burned migration token, so it must be rejected atomically.
	if err := g.Restore(mid); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("reviving restore: got %v", err)
	}
	si, err := g.SlotInfo(1)
	if err != nil || si.Owner != "a" || si.Fence != 1 || si.MaxToken != 2 || si.Phase != impl.PhaseStable {
		t.Fatalf("slot after rejected revival: %+v err=%v", si, err)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 4 || a.ActiveLeases != 1 {
		t.Fatalf("quota doubled by rejected revival: %+v", a)
	}
	if l, _ := g.LeaseInfo(leaseID); l.State != impl.LeaseActive {
		t.Fatalf("lease after rejected revival: %+v", l)
	}
	if err := g.BeginMigration(1, "b", 2); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("burned token revived after rejected restore: got %v", err)
	}
	mustGrant(t, g, 1, 1, 1, 10, 1)
	if a, _ := g.OwnerInfo("a"); a.Used != 5 || a.ActiveLeases != 2 {
		t.Fatalf("serving after rejected revival: %+v", a)
	}

	// The very same snapshot is valid for a fresh gate; confirming there must
	// revoke the old lease exactly once and close the source quota.
	other := newTestGate(t, testConfig())
	if err := other.Restore(mid); err != nil {
		t.Fatalf("fresh restore failed: %v", err)
	}
	if si, _ := other.SlotInfo(1); si.Phase != impl.PhaseClaimed || si.Owner != "a" ||
		si.Fence != 1 || si.MaxToken != 2 || si.Target != "b" || si.Token != 2 {
		t.Fatalf("fresh restored migration: %+v", si)
	}
	mustConfirm(t, other, 1, 2)
	if a, _ := other.OwnerInfo("a"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("source quota not closed on confirm: %+v", a)
	}
	if l, _ := other.LeaseInfo(leaseID); l.State != impl.LeaseRevoked {
		t.Fatalf("old lease not revoked: %+v", l)
	}
	if _, err := other.Grant(1, 1, 1, 10, 0); !errors.Is(err, impl.ErrTokenStale) {
		t.Fatalf("old source kept writing: got %v", err)
	}
	if err := other.Renew(leaseID, 1, 10, 0); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("old source renewed: got %v", err)
	}
	if err := other.Renew(leaseID, 2, 10, 0); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("old lease adopted new fence: got %v", err)
	}
	if err := other.Release(leaseID); !errors.Is(err, impl.ErrLeaseRevoked) {
		t.Fatalf("old lease released twice: got %v", err)
	}
	if st := other.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 || st.Revoked != 1 || st.Migrations != 1 {
		t.Fatalf("stats after fresh confirm: %+v", st)
	}
	mustGrant(t, other, 1, 2, 2, 10, 0)
	if b, _ := other.OwnerInfo("b"); b.Used != 2 || b.ActiveLeases != 1 {
		t.Fatalf("target did not take over: %+v", b)
	}
}

func TestExpireRestoreAdvanceInterleavingKeepsQuotaClosed(t *testing.T) {
	g := newTestGate(t, testConfig())
	mustOwner(t, g, "a", 20)
	mustOwner(t, g, "b", 20)
	mustAssign(t, g, 1, "a", 1)
	expiring := mustGrant(t, g, 1, 1, 3, 5, 10)
	survivor := mustGrant(t, g, 1, 1, 2, 100, 10)
	before, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if n := g.Expire(15); n != 1 {
		t.Fatalf("Expire(15)=%d, want 1", n)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 2 || a.ActiveLeases != 1 {
		t.Fatalf("owner after expiry: %+v", a)
	}

	// The pre-expiry snapshot would resurrect the expired lease and re-burn
	// its quota; it must be rejected with no partial effect.
	if err := g.Restore(before); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("resurrecting restore: got %v", err)
	}
	if l, _ := g.LeaseInfo(expiring); l.State != impl.LeaseExpired {
		t.Fatalf("expired lease revived: %+v", l)
	}
	if l, _ := g.LeaseInfo(survivor); l.State != impl.LeaseActive {
		t.Fatalf("surviving lease disturbed: %+v", l)
	}
	if a, _ := g.OwnerInfo("a"); a.Used != 2 || a.ActiveLeases != 1 {
		t.Fatalf("quota leaked on rejected restore: %+v", a)
	}
	free := mustGrant(t, g, 1, 1, 3, 10, 16)
	if a, _ := g.OwnerInfo("a"); a.Used != 5 || a.ActiveLeases != 2 {
		t.Fatalf("freed quota not reusable exactly once: %+v", a)
	}

	// Advancing the fence revokes every old-generation lease and closes quota.
	mustHandoff(t, g, 1, "b", 2)
	if a, _ := g.OwnerInfo("a"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("source quota after handoff: %+v", a)
	}
	if n := g.Expire(200); n != 0 {
		t.Fatalf("Expire after revocation=%d, want 0", n)
	}
	if _, err := g.Grant(1, 1, 1, 10, 20); !errors.Is(err, impl.ErrTokenStale) {
		t.Fatalf("old generation granted: got %v", err)
	}
	for _, id := range []uint64{survivor, free} {
		if err := g.Renew(id, 1, 10, 20); !errors.Is(err, impl.ErrLeaseRevoked) {
			t.Fatalf("old generation renewed lease %d: got %v", id, err)
		}
		if err := g.Renew(id, 2, 10, 20); !errors.Is(err, impl.ErrLeaseRevoked) {
			t.Fatalf("revoked lease %d adopted new fence: got %v", id, err)
		}
		if err := g.Release(id); !errors.Is(err, impl.ErrLeaseRevoked) {
			t.Fatalf("old generation released lease %d: got %v", id, err)
		}
	}
	if err := g.Renew(expiring, 1, 10, 20); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("expired lease renewed: got %v", err)
	}
	if err := g.Release(expiring); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("expired lease released: got %v", err)
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 || st.Revoked != 2 || st.Expired != 1 {
		t.Fatalf("stats after advance: %+v", st)
	}
	// The old snapshot is still unable to rewind anything.
	if err := g.Restore(before); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("second resurrection restore: got %v", err)
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 {
		t.Fatalf("quota leaked after second rejected restore: %+v", st)
	}
	mustGrant(t, g, 1, 2, 3, 10, 20)
	if b, _ := g.OwnerInfo("b"); b.Used != 3 || b.ActiveLeases != 1 {
		t.Fatalf("target quota unusable: %+v", b)
	}
}

func TestConcurrent128MixedMigrationAndGrantsExact(t *testing.T) {
	cfg := impl.Config{Slots: 2, MaxLeases: 128, MaxCost: 10, MaxTTL: 1 << 20}
	g := newTestGate(t, cfg)
	mustOwner(t, g, "src", 64)
	mustOwner(t, g, "dst", 64)
	mustAssign(t, g, 1, "src", 1)
	const lane = 64
	old := make([]uint64, 0, lane)
	for i := 0; i < lane; i++ {
		old = append(old, mustGrant(t, g, 1, 1, 1, 1<<19, 10))
	}
	if src, _ := g.OwnerInfo("src"); src.Used != 64 || src.ActiveLeases != 64 {
		t.Fatalf("source before handoff: %+v", src)
	}
	mustHandoff(t, g, 1, "dst", 2)
	if src, _ := g.OwnerInfo("src"); src.Used != 0 || src.ActiveLeases != 0 {
		t.Fatalf("source after handoff: %+v", src)
	}
	if st := g.Stats(); st.Revoked != 64 || st.ActiveLeases != 0 || st.Migrations != 1 {
		t.Fatalf("stats after handoff: %+v", st)
	}

	var newOK, staleGrant, revokedRenew, revokedRelease, other atomic.Int64
	ids := make(chan uint64, lane)
	var wg sync.WaitGroup
	for i := 0; i < lane; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := g.Grant(1, 2, 1, 1<<19, 100)
			if err != nil {
				other.Add(1)
				return
			}
			newOK.Add(1)
			ids <- id
		}()
	}
	for i := 0; i < lane; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := g.Grant(1, 1, 1, 1<<19, 100); errors.Is(err, impl.ErrTokenStale) {
				staleGrant.Add(1)
			} else {
				other.Add(1)
			}
			if err := g.Renew(old[i], 1, 1<<19, 101); errors.Is(err, impl.ErrLeaseRevoked) {
				revokedRenew.Add(1)
			} else {
				other.Add(1)
			}
			if err := g.Release(old[i]); errors.Is(err, impl.ErrLeaseRevoked) {
				revokedRelease.Add(1)
			} else {
				other.Add(1)
			}
		}(i)
	}
	wg.Wait()
	close(ids)
	if newOK.Load() != 64 || staleGrant.Load() != 64 || revokedRenew.Load() != 64 || revokedRelease.Load() != 64 || other.Load() != 0 {
		t.Fatalf("mixed lanes: new=%d stale=%d renew=%d release=%d other=%d",
			newOK.Load(), staleGrant.Load(), revokedRenew.Load(), revokedRelease.Load(), other.Load())
	}
	seen := make(map[uint64]struct{}, 64)
	for id := range ids {
		if id <= 64 {
			t.Fatalf("lease id %d was reused from the old generation", id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate lease id %d", id)
		}
		seen[id] = struct{}{}
	}
	if len(seen) != 64 {
		t.Fatalf("collected %d new lease ids, want 64", len(seen))
	}
	if dst, _ := g.OwnerInfo("dst"); dst.Used != 64 || dst.ActiveLeases != 64 {
		t.Fatalf("target after mixed lanes: %+v", dst)
	}
	if src, _ := g.OwnerInfo("src"); src.Used != 0 || src.ActiveLeases != 0 {
		t.Fatalf("source after mixed lanes: %+v", src)
	}
	if st := g.Stats(); st.ActiveLeases != 64 || st.CapacityUsed != 64 || st.Revoked != 64 {
		t.Fatalf("capacity after mixed lanes: %+v", st)
	}
	if si, _ := g.SlotInfo(1); si.Leases != 64 || si.Fence != 2 || si.Owner != "dst" {
		t.Fatalf("slot after mixed lanes: %+v", si)
	}
	var released int64
	for id := range seen {
		wg.Add(1)
		go func(id uint64) {
			defer wg.Done()
			if err := g.Release(id); err != nil {
				other.Add(1)
				return
			}
			atomic.AddInt64(&released, 1)
		}(id)
	}
	wg.Wait()
	if released != 64 || other.Load() != 0 {
		t.Fatalf("released=%d other=%d", released, other.Load())
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 || st.Released != 64 {
		t.Fatalf("stats after drain: %+v", st)
	}
}

func TestDualGoalTrapFenceUnderSustainedLoad(t *testing.T) {
	cfg := impl.Config{Slots: 2, MaxLeases: 256, MaxCost: 8, MaxTTL: 1 << 20}
	g := newTestGate(t, cfg)
	mustOwner(t, g, "src", 64)
	mustOwner(t, g, "dst", 64)
	mustAssign(t, g, 1, "src", 1)
	const pre = 64
	old := make([]uint64, 0, pre)
	for i := 0; i < pre; i++ {
		old = append(old, mustGrant(t, g, 1, 1, 1, 1<<19, 10))
	}
	mustHandoff(t, g, 1, "dst", 2)
	if st := g.Stats(); st.Revoked != pre || st.ActiveLeases != 0 {
		t.Fatalf("handoff did not retire the old generation: %+v", st)
	}

	var other atomic.Int64
	start := time.Now()
	var grantPhase, releasePhase sync.WaitGroup
	release := make(chan struct{})
	var dstOK, dstQuota, staleGrant, staleRenew, released atomic.Int64
	for i := 0; i < 128; i++ {
		grantPhase.Add(1)
		releasePhase.Add(1)
		go func(i int) {
			defer releasePhase.Done()
			var held uint64
			if id, err := g.Grant(1, 2, 1, 1<<19, 100); err == nil {
				held = id
				dstOK.Add(1)
			} else if errors.Is(err, impl.ErrQuotaExceeded) {
				dstQuota.Add(1)
			} else {
				other.Add(1)
			}
			if _, err := g.Grant(1, 1, 1, 1<<19, 100); errors.Is(err, impl.ErrTokenStale) {
				staleGrant.Add(1)
			} else {
				other.Add(1)
			}
			if err := g.Renew(old[i%pre], 1, 1<<19, 101); errors.Is(err, impl.ErrLeaseRevoked) {
				staleRenew.Add(1)
			} else {
				other.Add(1)
			}
			grantPhase.Done()
			<-release
			if held != 0 {
				if err := g.Release(held); err != nil {
					other.Add(1)
					return
				}
				released.Add(1)
			}
		}(i)
	}
	grantPhase.Wait()
	elapsed := time.Since(start)
	if got := dstOK.Load(); got != 64 {
		t.Fatalf("target grants=%d, want exactly the 64 quota", got)
	}
	if got := dstQuota.Load(); got != 64 {
		t.Fatalf("quota rejections=%d, want 64", got)
	}
	if got := staleGrant.Load(); got != 128 {
		t.Fatalf("old-fence grants rejected=%d, want 128", got)
	}
	if got := staleRenew.Load(); got != 128 {
		t.Fatalf("revoked renewals rejected=%d, want 128", got)
	}
	if got := other.Load(); got != 0 {
		t.Fatalf("unexpected errors in dual workload: %d", got)
	}
	heldStats := g.Stats()
	if heldStats.ActiveLeases != 64 || heldStats.CapacityUsed != 64 {
		t.Fatalf("capacity during dual workload: %+v", heldStats)
	}
	if dst, _ := g.OwnerInfo("dst"); dst.Used != 64 || dst.ActiveLeases != 64 {
		t.Fatalf("target during dual workload: %+v", dst)
	}
	if src, _ := g.OwnerInfo("src"); src.Used != 0 || src.ActiveLeases != 0 {
		t.Fatalf("source during dual workload: %+v", src)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("dual workload took %v, want under 5s", elapsed)
	}

	// Failed restores inside the same round must not leak quota or fencing
	// watermarks: the live state stays exactly as before every attempt.
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	missingSlot := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		doc["slots"] = []interface{}{}
		doc["leases"] = []interface{}{}
		for _, item := range snapshotListField(t, doc, "owners") {
			item.(map[string]interface{})["used"] = float64(0)
		}
	})
	lowerFence := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		slot := snapshotSlotByID(t, doc, 1)
		slot["max_token"] = float64(1)
		slot["fence"] = float64(1)
		for _, item := range snapshotListField(t, doc, "leases") {
			item.(map[string]interface{})["fence"] = float64(1)
		}
	})
	resurrect := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		lease := snapshotLeaseByID(t, doc, old[0])
		lease["state"] = float64(0)
		for _, item := range snapshotListField(t, doc, "owners") {
			owner := item.(map[string]interface{})
			if owner["name"] == "src" {
				owner["used"] = float64(1)
			}
		}
	})
	rewindID := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		doc["leases"] = filterSnapshotList(t, snapshotListField(t, doc, "leases"), func(m map[string]interface{}) bool {
			id := uint64(snapshotNumber(t, m, "id"))
			return id <= pre
		})
		doc["next_id"] = float64(pre + 1)
		for _, item := range snapshotListField(t, doc, "owners") {
			owner := item.(map[string]interface{})
			if owner["name"] == "dst" {
				owner["used"] = float64(0)
			}
		}
	})
	for name, bad := range map[string][]byte{
		"missing-slot":   missingSlot,
		"lower-fence":    lowerFence,
		"resurrect":      resurrect,
		"next-id-rewind": rewindID,
	} {
		if err := g.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s restore: expected ErrInvalidSnapshot, got %v", name, err)
		}
		assertDualGuard(t, g, old[0])
	}
	if err := g.BeginMigration(1, "src", 2); !errors.Is(err, impl.ErrTokenRegression) {
		t.Fatalf("fencing watermark leaked after failed restores: got %v", err)
	}
	if _, err := g.Grant(1, 2, 1, 1<<19, 100); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("quota leaked after failed restores: got %v", err)
	}

	close(release)
	releasePhase.Wait()
	if released.Load() != 64 {
		t.Fatalf("released=%d, want 64", released.Load())
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 {
		t.Fatalf("capacity after dual workload: %+v", st)
	}
	if si, err := g.SlotInfo(1); err != nil || si.Owner != "dst" || si.Fence != 2 || si.Phase != impl.PhaseStable {
		t.Fatalf("slot after dual workload: %+v err=%v", si, err)
	}
	// Lease ids never rewind either.
	next := mustGrant(t, g, 1, 2, 1, 10, 300)
	if next <= 128 {
		t.Fatalf("lease id %d rewound below the burned range", next)
	}
	if err := g.Release(next); err != nil {
		t.Fatalf("release probe lease: %v", err)
	}

	sustain := time.Now()
	var sustainWG sync.WaitGroup
	for i := 0; i < 128; i++ {
		sustainWG.Add(1)
		go func(i int) {
			defer sustainWG.Done()
			for j := 0; j < 32; j++ {
				now := uint64(200 + j)
				id, err := g.Grant(1, 2, 1, 1<<19, now)
				if err != nil {
					if !errors.Is(err, impl.ErrQuotaExceeded) {
						other.Add(1)
					}
					continue
				}
				if err := g.Renew(id, 2, 1<<19, now); err != nil {
					other.Add(1)
				}
				if err := g.Release(id); err != nil {
					other.Add(1)
				}
			}
			for j := 0; j < 4; j++ {
				if _, err := g.Grant(1, 1, 1, 1<<19, 200); !errors.Is(err, impl.ErrTokenStale) {
					other.Add(1)
				}
			}
			if err := g.Renew(old[i%pre], 1, 1<<19, 200); !errors.Is(err, impl.ErrLeaseRevoked) {
				other.Add(1)
			}
		}(i)
	}
	sustainWG.Wait()
	sustainElapsed := time.Since(sustain)
	if other.Load() != 0 {
		t.Fatalf("unexpected errors under sustained load: %d", other.Load())
	}
	if sustainElapsed > 5*time.Second {
		t.Fatalf("sustained workload took %v, want under 5s", sustainElapsed)
	}
	final := g.Stats()
	if final.ActiveLeases != 0 || final.CapacityUsed != 0 || final.Revoked != pre {
		t.Fatalf("capacity drifted under sustained load: %+v", final)
	}
	if si, _ := g.SlotInfo(1); si.Leases != 0 || si.Fence != 2 || si.Owner != "dst" {
		t.Fatalf("slot drifted under sustained load: %+v", si)
	}
	for _, id := range old {
		if err := g.Release(id); !errors.Is(err, impl.ErrLeaseRevoked) {
			t.Fatalf("old lease %d released after handoff: got %v", id, err)
		}
	}
	if st := g.Stats(); st.ActiveLeases != 0 || st.CapacityUsed != 0 {
		t.Fatalf("capacity leaked after drain: %+v", st)
	}
	if a, _ := g.OwnerInfo("src"); a.Used != 0 || a.ActiveLeases != 0 {
		t.Fatalf("source quota leaked: %+v", a)
	}
	mustGrant(t, g, 1, 2, 1, 10, 500)
	if b, _ := g.OwnerInfo("dst"); b.Used != 1 || b.ActiveLeases != 1 {
		t.Fatalf("target did not resume serving: %+v", b)
	}
}

func assertDualGuard(t *testing.T, g *impl.SlotFenceGate, revokedID uint64) {
	t.Helper()
	si, err := g.SlotInfo(1)
	if err != nil || si.Owner != "dst" || si.Fence != 2 || si.MaxToken != 2 || si.Phase != impl.PhaseStable {
		t.Fatalf("slot leaked through failed restore: %+v err=%v", si, err)
	}
	if dst, _ := g.OwnerInfo("dst"); dst.Used != 64 || dst.ActiveLeases != 64 {
		t.Fatalf("target quota leaked through failed restore: %+v", dst)
	}
	if src, _ := g.OwnerInfo("src"); src.Used != 0 || src.ActiveLeases != 0 {
		t.Fatalf("source quota leaked through failed restore: %+v", src)
	}
	if st := g.Stats(); st.ActiveLeases != 64 || st.CapacityUsed != 64 {
		t.Fatalf("capacity leaked through failed restore: %+v", st)
	}
	if l, _ := g.LeaseInfo(revokedID); l.State != impl.LeaseRevoked {
		t.Fatalf("revoked lease revived through failed restore: %+v", l)
	}
	if _, err := g.Grant(1, 1, 1, 10, 10); !errors.Is(err, impl.ErrTokenStale) {
		t.Fatalf("old fence accepted after failed restore: got %v", err)
	}
}
