package task

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-18"
)

func ledgerConfig() impl.Config {
	return impl.Config{MaxGraphs: 16, MaxAliases: 4096, MaxAliasSize: 1 << 20, MaxSpan: 1 << 20, MaxTotalBytes: 1 << 30}
}

func newLedger(t *testing.T, cfg impl.Config) *impl.AliasLedger {
	t.Helper()
	l, err := impl.NewAliasLedger(cfg)
	if err != nil {
		t.Fatalf("NewAliasLedger failed: %v", err)
	}
	if l == nil {
		t.Fatal("NewAliasLedger returned nil")
	}
	return l
}

func mustGraph(t *testing.T, l *impl.AliasLedger, name string, budget int64) {
	t.Helper()
	if err := l.DeclareGraph(name, budget); err != nil {
		t.Fatalf("DeclareGraph(%q, %d) failed: %v", name, budget, err)
	}
}

func mustBind(t *testing.T, l *impl.AliasLedger, graph string, generation uint64, size int64, span, tick uint64) uint64 {
	t.Helper()
	id, err := l.Bind(graph, generation, size, span, tick)
	if err != nil {
		t.Fatalf("Bind(%q, %d, %d, %d, %d) failed: %v", graph, generation, size, span, tick, err)
	}
	return id
}

func TestNewAliasLedgerRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxGraphs: -1, MaxAliases: 1, MaxAliasSize: 1, MaxSpan: 1, MaxTotalBytes: 1},
		{MaxGraphs: 1, MaxAliases: 0, MaxAliasSize: 1, MaxSpan: 1, MaxTotalBytes: 1},
		{MaxGraphs: 1, MaxAliases: 1, MaxAliasSize: 0, MaxSpan: 1, MaxTotalBytes: 1},
		{MaxGraphs: 1, MaxAliases: 1, MaxAliasSize: 1, MaxSpan: 0, MaxTotalBytes: 1},
		{MaxGraphs: 1, MaxAliases: 1, MaxAliasSize: 1, MaxSpan: 1, MaxTotalBytes: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewAliasLedger(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
	if _, err := impl.NewAliasLedger(ledgerConfig()); err != nil {
		t.Fatalf("well-formed config rejected: %v", err)
	}
}

func TestDeclareGraphRejectsBlankAndZeroBudget(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	if err := l.DeclareGraph("", 10); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("blank name: got %v", err)
	}
	if err := l.DeclareGraph("g", 0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero budget: got %v", err)
	}
	if err := l.DeclareGraph("g", -5); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("negative budget: got %v", err)
	}
	if got := l.Stats().Rejected; got != 3 {
		t.Fatalf("rejected=%d, want 3", got)
	}
	if got := l.Stats().Graphs; got != 0 {
		t.Fatalf("graphs=%d after rejections", got)
	}
	mustGraph(t, l, "g", 10)
	info, err := l.GraphInfo("g")
	if err != nil || info.Budget != 10 || info.Used != 0 || info.Generation != 0 || info.ActiveAliases != 0 {
		t.Fatalf("graph info: %+v err=%v", info, err)
	}
}

func TestDeclareGraphRejectsDuplicateAndCapacity(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxGraphs = 1
	l := newLedger(t, cfg)
	mustGraph(t, l, "a", 10)
	if err := l.DeclareGraph("a", 20); !errors.Is(err, impl.ErrGraphExists) {
		t.Fatalf("duplicate: got %v", err)
	}
	if err := l.DeclareGraph("b", 10); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity: got %v", err)
	}
	if got := l.Stats().Rejected; got != 2 {
		t.Fatalf("rejected=%d, want 2", got)
	}
	if _, err := l.GraphInfo("b"); !errors.Is(err, impl.ErrGraphUnknown) {
		t.Fatalf("unknown graph info: got %v", err)
	}
	info, err := l.GraphInfo("a")
	if err != nil || info.Budget != 10 || info.Generation != 0 {
		t.Fatalf("graph a info: %+v err=%v", info, err)
	}
}

func TestBindUnknownGraphRejected(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	if _, err := l.Bind("missing", 0, 1, 1, 0); !errors.Is(err, impl.ErrGraphUnknown) {
		t.Fatalf("expected ErrGraphUnknown, got %v", err)
	}
	if got := l.Stats().Rejected; got != 1 {
		t.Fatalf("rejected=%d, want 1", got)
	}
	if got := l.Stats().ActiveAliases; got != 0 {
		t.Fatalf("active aliases=%d after unknown graph", got)
	}
}

func TestBindInvalidSizeAndSpanRejected(t *testing.T) {
	cfg := ledgerConfig()
	l := newLedger(t, cfg)
	mustGraph(t, l, "g", 10)
	for _, tc := range []struct {
		size int64
		span uint64
		tick uint64
	}{
		{0, 1, 0},
		{-1, 1, 0},
		{cfg.MaxAliasSize + 1, 1, 0},
		{1, 0, 0},
		{1, cfg.MaxSpan + 1, 0},
		{1, 2, ^uint64(0) - 1},
	} {
		if _, err := l.Bind("g", 0, tc.size, tc.span, tc.tick); !errors.Is(err, impl.ErrInvalidBinding) {
			t.Fatalf("size=%d span=%d tick=%d: expected ErrInvalidBinding, got %v", tc.size, tc.span, tc.tick, err)
		}
	}
	if got := l.Stats().Rejected; got != 6 {
		t.Fatalf("rejected=%d, want 6", got)
	}
	mustBind(t, l, "g", 0, 10, 1, 0)
}

func TestBindExactBudgetSucceeds(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	id := mustBind(t, l, "g", 0, 10, 5, 1)
	alias, err := l.AliasInfo(id)
	if err != nil {
		t.Fatalf("AliasInfo failed: %v", err)
	}
	if alias.ID != id || alias.Graph != "g" || alias.Generation != 0 || alias.Bytes != 10 || alias.ExpireAt != 6 || !alias.Active {
		t.Fatalf("alias info: %+v", alias)
	}
	info, err := l.GraphInfo("g")
	if err != nil || info.Budget != 10 || info.Used != 10 || info.ActiveAliases != 1 {
		t.Fatalf("graph info: %+v err=%v", info, err)
	}
	st := l.Stats()
	if st.Graphs != 1 || st.ActiveAliases != 1 || st.BytesInUse != 10 || st.Binds != 1 || st.Rejected != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestBindOverBudgetRejectedWithoutStateChange(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	mustBind(t, l, "g", 0, 7, 5, 0)
	if _, err := l.Bind("g", 0, 4, 5, 0); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 7 || info.ActiveAliases != 1 {
		t.Fatalf("state changed after rejection: %+v", info)
	}
	st := l.Stats()
	if st.Rejected != 1 || st.Binds != 1 || st.BytesInUse != 7 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestBindGlobalByteCeilingRejected(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxTotalBytes = 12
	l := newLedger(t, cfg)
	mustGraph(t, l, "a", 100)
	mustGraph(t, l, "b", 100)
	mustBind(t, l, "a", 0, 8, 5, 0)
	if _, err := l.Bind("b", 0, 5, 5, 0); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}
	mustBind(t, l, "b", 0, 4, 5, 0)
	if _, err := l.Bind("b", 0, 1, 5, 0); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("expected second ErrBudgetExceeded, got %v", err)
	}
	info, _ := l.GraphInfo("b")
	if info.Used != 4 {
		t.Fatalf("graph b used=%d, want 4", info.Used)
	}
	st := l.Stats()
	if st.BytesInUse != 12 || st.ActiveAliases != 2 || st.Rejected != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestBindAliasCapacityExceeded(t *testing.T) {
	cfg := ledgerConfig()
	cfg.MaxAliases = 2
	l := newLedger(t, cfg)
	mustGraph(t, l, "g", 100)
	id1 := mustBind(t, l, "g", 0, 1, 5, 0)
	mustBind(t, l, "g", 0, 2, 5, 0)
	if _, err := l.Bind("g", 0, 3, 5, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if err := l.Release(id1); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	mustBind(t, l, "g", 0, 3, 5, 0)
	info, _ := l.GraphInfo("g")
	if info.Used != 5 || info.ActiveAliases != 2 {
		t.Fatalf("graph info: %+v", info)
	}
	if got := l.Stats().Rejected; got != 1 {
		t.Fatalf("rejected=%d, want 1", got)
	}
}

func TestReleaseFreesBudgetExactlyOnce(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	id := mustBind(t, l, "g", 0, 10, 5, 0)
	if err := l.Release(id); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 0 || info.ActiveAliases != 0 {
		t.Fatalf("budget not freed: %+v", info)
	}
	mustBind(t, l, "g", 0, 10, 5, 0)
	st := l.Stats()
	if st.Releases != 1 || st.Binds != 2 || st.BytesInUse != 10 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestReleaseUnknownAndDoubleRelease(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	if err := l.Release(999); !errors.Is(err, impl.ErrAliasUnknown) {
		t.Fatalf("unknown alias: got %v", err)
	}
	id := mustBind(t, l, "g", 0, 5, 5, 0)
	if err := l.Release(id); err != nil {
		t.Fatalf("first release: %v", err)
	}
	if err := l.Release(id); !errors.Is(err, impl.ErrAliasReleased) {
		t.Fatalf("second release: got %v", err)
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 0 {
		t.Fatalf("used=%d after double release", info.Used)
	}
	st := l.Stats()
	if st.Releases != 1 || st.Binds != 1 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestExtendSpanProlongsWindow(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	id := mustBind(t, l, "g", 0, 3, 10, 5)
	alias, _ := l.AliasInfo(id)
	if alias.ExpireAt != 15 {
		t.Fatalf("expireAt=%d, want 15", alias.ExpireAt)
	}
	if err := l.ExtendSpan(id, 0, 20, 6); err != nil {
		t.Fatalf("ExtendSpan failed: %v", err)
	}
	alias, _ = l.AliasInfo(id)
	if alias.ExpireAt != 26 {
		t.Fatalf("expireAt=%d, want 26", alias.ExpireAt)
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 3 || info.ActiveAliases != 1 {
		t.Fatalf("graph info: %+v", info)
	}
	if got := l.Stats().Reclaimed; got != 0 {
		t.Fatalf("reclaimed=%d after healthy extend", got)
	}
}

func TestExtendSpanRejectsStaleGeneration(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	if err := l.AdvanceGeneration("g", 1); err != nil {
		t.Fatalf("AdvanceGeneration to 1 failed: %v", err)
	}
	id := mustBind(t, l, "g", 1, 2, 10, 0)
	if err := l.AdvanceGeneration("g", 2); err != nil {
		t.Fatalf("AdvanceGeneration to 2 failed: %v", err)
	}
	if err := l.ExtendSpan(id, 1, 5, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation extend: got %v", err)
	}
	if err := l.ExtendSpan(id, 2, 5, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("fenced alias extend: got %v", err)
	}
	alias, _ := l.AliasInfo(id)
	if alias.Active {
		t.Fatal("fenced alias still active")
	}
	st := l.Stats()
	if st.Fenced != 1 || st.GenerationAdvances != 2 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestExtendSpanAtOrAfterExpiryReclaims(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	id := mustBind(t, l, "g", 0, 4, 10, 5)
	if err := l.ExtendSpan(id, 0, 5, 15); !errors.Is(err, impl.ErrAliasExpired) {
		t.Fatalf("expected ErrAliasExpired, got %v", err)
	}
	alias, _ := l.AliasInfo(id)
	if alias.Active {
		t.Fatal("alias still active after deadline extend")
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 0 || info.ActiveAliases != 0 {
		t.Fatalf("graph info after expiry: %+v", info)
	}
	if err := l.ExtendSpan(id, 0, 5, 14); !errors.Is(err, impl.ErrAliasExpired) {
		t.Fatalf("expired alias repeat extend: got %v", err)
	}
	st := l.Stats()
	if st.Reclaimed != 1 || st.Releases != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestAdvanceGenerationFencesActiveAliases(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	id1 := mustBind(t, l, "g", 0, 2, 10, 0)
	id2 := mustBind(t, l, "g", 0, 3, 10, 0)
	if err := l.AdvanceGeneration("g", 1); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	for _, id := range []uint64{id1, id2} {
		alias, _ := l.AliasInfo(id)
		if alias.Active {
			t.Fatalf("alias %d still active", id)
		}
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 0 || info.ActiveAliases != 0 || info.Generation != 1 {
		t.Fatalf("graph info after fence: %+v", info)
	}
	st := l.Stats()
	if st.Fenced != 2 || st.Releases != 0 {
		t.Fatalf("stats: %+v", st)
	}
	if err := l.Release(id1); !errors.Is(err, impl.ErrAliasReleased) {
		t.Fatalf("release fenced alias: got %v", err)
	}
	if _, err := l.Bind("g", 0, 1, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation bind: got %v", err)
	}
	mustBind(t, l, "g", 1, 1, 1, 0)
	info, _ = l.GraphInfo("g")
	if info.Used != 1 || info.ActiveAliases != 1 {
		t.Fatalf("graph info after rebind: %+v", info)
	}
}

func TestAdvanceGenerationCannotReuseOrRegress(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	if err := l.AdvanceGeneration("g", 2); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	if err := l.AdvanceGeneration("g", 2); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("same generation: got %v", err)
	}
	if err := l.AdvanceGeneration("g", 1); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("regressed generation: got %v", err)
	}
	info, _ := l.GraphInfo("g")
	if info.Generation != 2 {
		t.Fatalf("generation=%d after regression", info.Generation)
	}
	if got := l.Stats().GenerationAdvances; got != 1 {
		t.Fatalf("generation advances=%d, want 1", got)
	}
	mustBind(t, l, "g", 2, 1, 1, 0)
}

func TestBindOldGenerationAfterAdvanceRejected(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	mustBind(t, l, "g", 0, 4, 10, 0)
	if err := l.AdvanceGeneration("g", 1); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	if _, err := l.Bind("g", 0, 1, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("expected ErrGenerationStale, got %v", err)
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 0 || info.Generation != 1 {
		t.Fatalf("unexpected graph info: %+v", info)
	}
	if got := l.Stats().Rejected; got != 1 {
		t.Fatalf("rejected=%d, want 1", got)
	}
	mustBind(t, l, "g", 1, 10, 1, 0)
}

func TestReclaimReleasesOnlyDueAliases(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	idA := mustBind(t, l, "g", 0, 2, 5, 10)
	mustBind(t, l, "g", 0, 3, 20, 10)
	if n := l.Reclaim(14); n != 0 {
		t.Fatalf("Reclaim(14)=%d, want 0", n)
	}
	if n := l.Reclaim(15); n != 1 {
		t.Fatalf("Reclaim(15)=%d, want 1", n)
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 3 || info.ActiveAliases != 1 {
		t.Fatalf("graph info after reclaim: %+v", info)
	}
	alias, _ := l.AliasInfo(idA)
	if alias.Active {
		t.Fatal("reclaimed alias still active")
	}
	if err := l.Release(idA); !errors.Is(err, impl.ErrAliasExpired) {
		t.Fatalf("release reclaimed alias: got %v", err)
	}
	if n := l.Reclaim(15); n != 0 {
		t.Fatalf("repeated reclaim=%d, want 0", n)
	}
	if n := l.Reclaim(30); n != 1 {
		t.Fatalf("Reclaim(30)=%d, want 1", n)
	}
	info, _ = l.GraphInfo("g")
	if info.Used != 0 || info.ActiveAliases != 0 {
		t.Fatalf("graph info after final reclaim: %+v", info)
	}
	st := l.Stats()
	if st.Reclaimed != 2 || st.Releases != 0 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "a", 10)
	mustGraph(t, l, "b", 20)
	idA := mustBind(t, l, "a", 0, 4, 10, 2)
	idB := mustBind(t, l, "b", 0, 6, 20, 2)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newLedger(t, ledgerConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	infoA, err := other.GraphInfo("a")
	if err != nil || infoA.Used != 4 || infoA.ActiveAliases != 1 || infoA.Generation != 0 {
		t.Fatalf("restored graph a: %+v err=%v", infoA, err)
	}
	infoB, err := other.GraphInfo("b")
	if err != nil || infoB.Used != 6 || infoB.ActiveAliases != 1 {
		t.Fatalf("restored graph b: %+v err=%v", infoB, err)
	}
	aliasA, err := other.AliasInfo(idA)
	if err != nil || !aliasA.Active || aliasA.Bytes != 4 || aliasA.ExpireAt != 12 || aliasA.Generation != 0 {
		t.Fatalf("restored alias a: %+v err=%v", aliasA, err)
	}
	aliasB, err := other.AliasInfo(idB)
	if err != nil || !aliasB.Active || aliasB.Bytes != 6 || aliasB.ExpireAt != 22 {
		t.Fatalf("restored alias b: %+v err=%v", aliasB, err)
	}
	st := other.Stats()
	if st.Graphs != 2 || st.ActiveAliases != 2 || st.BytesInUse != 10 || st.Binds != 2 {
		t.Fatalf("restored stats: %+v", st)
	}
	mustBind(t, other, "a", 0, 6, 1, 2)
}

func TestRestoreRejectsCorruptPayloadAtomically(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "a", 10)
	id := mustBind(t, l, "a", 0, 4, 10, 0)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("{"), []byte("not-json")} {
		if err := l.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
	}
	info, _ := l.GraphInfo("a")
	alias, _ := l.AliasInfo(id)
	if info.Used != 4 || !alias.Active {
		t.Fatalf("state changed after corrupt restore: info=%+v alias=%+v", info, alias)
	}
	if got := l.Stats().Binds; got != 1 {
		t.Fatalf("binds=%d after corrupt restore", got)
	}
	if len(data) == 0 {
		t.Fatal("unexpected empty snapshot")
	}
}

func TestRestoreRejectsVersionMismatchAtomically(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "a", 10)
	mustBind(t, l, "a", 0, 4, 10, 0)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	raw["version"] = float64(99)
	bad, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal tampered snapshot: %v", err)
	}
	if err := l.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("expected ErrInvalidSnapshot, got %v", err)
	}
	info, _ := l.GraphInfo("a")
	if info.Used != 4 || info.ActiveAliases != 1 {
		t.Fatalf("state changed after version mismatch: %+v", info)
	}
}

func TestRestoreRejectsBudgetDriftAtomically(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "a", 10)
	mustBind(t, l, "a", 0, 4, 10, 0)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	graphs := raw["graphs"].([]interface{})
	first := graphs[0].(map[string]interface{})
	first["used"] = float64(3)
	bad, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal tampered snapshot: %v", err)
	}
	if err := l.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("expected ErrInvalidSnapshot, got %v", err)
	}
	info, _ := l.GraphInfo("a")
	if info.Used != 4 || info.ActiveAliases != 1 {
		t.Fatalf("state changed after budget drift: %+v", info)
	}
}

func TestRestorePreservesGenerationAndRejectsOldReuse(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "a", 10)
	if err := l.AdvanceGeneration("a", 3); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	id := mustBind(t, l, "a", 3, 2, 10, 0)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newLedger(t, ledgerConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := other.Bind("a", 2, 1, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation after restore: got %v", err)
	}
	if err := other.ExtendSpan(id, 2, 5, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation extend after restore: got %v", err)
	}
	info, _ := other.GraphInfo("a")
	if info.Generation != 3 || info.Used != 2 {
		t.Fatalf("graph info after restore: %+v", info)
	}
	mustBind(t, other, "a", 3, 1, 1, 0)
}

func TestConcurrentBind64ExactBudget(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 64)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.Bind("g", 0, 1, 100, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 64 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 64/0", ok, bad)
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 64 || info.ActiveAliases != 64 {
		t.Fatalf("graph info: %+v", info)
	}
	if st := l.Stats(); st.Binds != 64 || st.BytesInUse != 64 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestConcurrentBind128ExactBudget(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 128)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.Bind("g", 0, 1, 100, 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}()
	}
	wg.Wait()
	if ok != 128 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 128/0", ok, bad)
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 128 || info.ActiveAliases != 128 {
		t.Fatalf("graph info: %+v", info)
	}
}

func TestConcurrentGraphsIsolation(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "a", 32)
	mustGraph(t, l, "b", 32)
	var okA, badA, okB, badB int64
	var wg sync.WaitGroup
	for _, graph := range []string{"a", "b"} {
		graph := graph
		for i := 0; i < 64; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := l.Bind(graph, 0, 1, 100, 1)
				if err == nil {
					if graph == "a" {
						atomic.AddInt64(&okA, 1)
					} else {
						atomic.AddInt64(&okB, 1)
					}
					return
				}
				if graph == "a" {
					atomic.AddInt64(&badA, 1)
				} else {
					atomic.AddInt64(&badB, 1)
				}
			}()
		}
	}
	wg.Wait()
	if okA != 32 || badA != 32 || okB != 32 || badB != 32 {
		t.Fatalf("a=%d/%d b=%d/%d", okA, badA, okB, badB)
	}
	infoA, _ := l.GraphInfo("a")
	infoB, _ := l.GraphInfo("b")
	if infoA.Used != 32 || infoA.ActiveAliases != 32 || infoB.Used != 32 || infoB.ActiveAliases != 32 {
		t.Fatalf("graph info: a=%+v b=%+v", infoA, infoB)
	}
}

func TestTradeoffTrapGenerationFenceUnder128(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "gbuf", 64)
	if err := l.AdvanceGeneration("gbuf", 2); err != nil {
		t.Fatalf("AdvanceGeneration to 2 failed: %v", err)
	}
	oldIDs := make([]uint64, 0, 64)
	for i := 0; i < 64; i++ {
		oldIDs = append(oldIDs, mustBind(t, l, "gbuf", 2, 1, 100, 1))
	}
	if err := l.AdvanceGeneration("gbuf", 3); err != nil {
		t.Fatalf("AdvanceGeneration to 3 failed: %v", err)
	}
	var newOK, newBudget, oldOK, oldStale, extOK, extStale, relOK, relReleased int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Bind("gbuf", 3, 1, 100, 1)
			switch {
			case err == nil:
				atomic.AddInt64(&newOK, 1)
			case errors.Is(err, impl.ErrBudgetExceeded):
				atomic.AddInt64(&newBudget, 1)
			}
		}()
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Bind("gbuf", 2, 1, 100, 1)
			switch {
			case err == nil:
				atomic.AddInt64(&oldOK, 1)
			case errors.Is(err, impl.ErrGenerationStale):
				atomic.AddInt64(&oldStale, 1)
			}
		}()
	}
	for i := 0; i < 64; i++ {
		id := oldIDs[i]
		wg.Add(2)
		go func() {
			defer wg.Done()
			err := l.ExtendSpan(id, 2, 100, 2)
			switch {
			case err == nil:
				atomic.AddInt64(&extOK, 1)
			case errors.Is(err, impl.ErrGenerationStale):
				atomic.AddInt64(&extStale, 1)
			}
		}()
		go func() {
			defer wg.Done()
			err := l.Release(id)
			switch {
			case err == nil:
				atomic.AddInt64(&relOK, 1)
			case errors.Is(err, impl.ErrAliasReleased):
				atomic.AddInt64(&relReleased, 1)
			}
		}()
	}
	wg.Wait()
	if newOK != 64 || newBudget != 64 {
		t.Fatalf("newOK=%d newBudget=%d, want 64/64", newOK, newBudget)
	}
	if oldOK != 0 || oldStale != 64 {
		t.Fatalf("oldOK=%d oldStale=%d, want 0/64", oldOK, oldStale)
	}
	if extOK != 0 || extStale != 64 {
		t.Fatalf("extOK=%d extStale=%d, want 0/64", extOK, extStale)
	}
	if relOK != 0 || relReleased != 64 {
		t.Fatalf("relOK=%d relReleased=%d, want 0/64", relOK, relReleased)
	}
	info, _ := l.GraphInfo("gbuf")
	if info.Used != 64 || info.ActiveAliases != 64 || info.Generation != 3 {
		t.Fatalf("graph info: %+v", info)
	}
	st := l.Stats()
	if st.BytesInUse != 64 || st.ActiveAliases != 64 || st.Binds != 128 || st.Fenced != 64 || st.Rejected != 128 || st.Releases != 0 {
		t.Fatalf("stats: %+v", st)
	}
	if _, err := l.Bind("gbuf", 3, 1, 1, 1); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("post-round budget check: got %v", err)
	}
	if _, err := l.Bind("gbuf", 2, 1, 1, 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("post-round fence check: got %v", err)
	}
}

func TestBoundaryMaxGenerationAndSpanOverflow(t *testing.T) {
	cfg := ledgerConfig()
	l := newLedger(t, cfg)
	mustGraph(t, l, "g", 100)
	mustGraph(t, l, "ov", 10)
	maxGen := ^uint64(0)
	if err := l.AdvanceGeneration("g", maxGen); err != nil {
		t.Fatalf("advance to max generation: %v", err)
	}
	mustBind(t, l, "g", maxGen, 100, 1, 0)
	if _, err := l.Bind("g", maxGen, 1, 1, 0); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("over budget at max generation: got %v", err)
	}
	if _, err := l.Bind("g", maxGen, cfg.MaxAliasSize+1, 1, 0); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("oversized alias: got %v", err)
	}
	if _, err := l.Bind("g", maxGen, 1, cfg.MaxSpan+1, 0); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("oversized span: got %v", err)
	}
	if _, err := l.Bind("g", maxGen, 1, 2, ^uint64(0)-1); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("expiry overflow: got %v", err)
	}
	if err := l.AdvanceGeneration("g", maxGen); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("max generation reuse: got %v", err)
	}
	id := mustBind(t, l, "ov", 0, 1, 2, ^uint64(0)-2)
	if err := l.ExtendSpan(id, 0, 2, ^uint64(0)-1); !errors.Is(err, impl.ErrInvalidBinding) {
		t.Fatalf("extend overflow: got %v", err)
	}
	alias, _ := l.AliasInfo(id)
	if !alias.Active || alias.ExpireAt != ^uint64(0) {
		t.Fatalf("overflow alias state: %+v", alias)
	}
}

func TestTimingExactExpiryBoundary(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 10)
	id := mustBind(t, l, "g", 0, 2, 1, 0)
	if err := l.ExtendSpan(id, 0, 1, 0); err != nil {
		t.Fatalf("extend before expiry: %v", err)
	}
	alias, _ := l.AliasInfo(id)
	if alias.ExpireAt != 1 {
		t.Fatalf("expireAt=%d, want 1", alias.ExpireAt)
	}
	if err := l.ExtendSpan(id, 0, 1, 1); !errors.Is(err, impl.ErrAliasExpired) {
		t.Fatalf("extend at expiry: got %v", err)
	}
	info, _ := l.GraphInfo("g")
	if info.Used != 0 || info.ActiveAliases != 0 {
		t.Fatalf("graph info after boundary expiry: %+v", info)
	}
	if n := l.Reclaim(1); n != 0 {
		t.Fatalf("reclaim after boundary expiry=%d, want 0", n)
	}
	mustBind(t, l, "g", 0, 1, 1, 1)
	if n := l.Reclaim(2); n != 1 {
		t.Fatalf("Reclaim(2)=%d, want 1", n)
	}
	if n := l.Reclaim(2); n != 0 {
		t.Fatalf("repeated Reclaim(2)=%d, want 0", n)
	}
	if st := l.Stats(); st.Reclaimed != 2 {
		t.Fatalf("reclaimed=%d, want 2", st.Reclaimed)
	}
}

func TestSnapshotDuringConcurrentMutationIsConsistent(t *testing.T) {
	l := newLedger(t, ledgerConfig())
	mustGraph(t, l, "g", 256)
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				id, err := l.Bind("g", 0, 1, 100, uint64(j))
				if err != nil {
					errCh <- err
					return
				}
				if err := l.Release(id); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}
	for i := 0; i < 20; i++ {
		data, err := l.Snapshot()
		if err != nil {
			errCh <- err
			break
		}
		other := newLedger(t, ledgerConfig())
		if err := other.Restore(data); err != nil {
			errCh <- err
			break
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("snapshot/mutation inconsistency: %v", err)
	}
	info, _ := l.GraphInfo("g")
	if info.Budget != 256 || info.Used != 0 || info.ActiveAliases != 0 {
		t.Fatalf("final graph info: %+v", info)
	}
	st := l.Stats()
	if st.Binds != 320 || st.Releases != 320 || st.BytesInUse != 0 {
		t.Fatalf("final stats: %+v", st)
	}
}
