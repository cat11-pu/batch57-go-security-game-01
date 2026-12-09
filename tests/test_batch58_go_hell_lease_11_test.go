package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-11"
)

const (
	maxInt64 = int64(1<<63 - 1)
	minInt64 = int64(-1 << 63)
)

func testConfig() impl.Config {
	return impl.Config{MaxStreams: 16, MaxEntries: 256, MaxQuota: 1 << 20, MaxAmount: 1 << 20}
}

func newTestLog(t *testing.T, cfg impl.Config) *impl.Log {
	t.Helper()
	l, err := impl.NewLog(cfg)
	if err != nil {
		t.Fatalf("NewLog failed: %v", err)
	}
	if l == nil {
		t.Fatal("NewLog returned a nil log")
	}
	return l
}

func mustStream(t *testing.T, l *impl.Log, name string, quota int64) {
	t.Helper()
	if err := l.RegisterStream(name, quota); err != nil {
		t.Fatalf("RegisterStream(%q, %d) failed: %v", name, quota, err)
	}
}

func mustAppend(t *testing.T, l *impl.Log, stream string, seq uint64, key string, amount int64) impl.Receipt {
	t.Helper()
	rec, err := l.Append(stream, seq, key, amount)
	if err != nil {
		t.Fatalf("Append(%q, %d, %q, %d) failed: %v", stream, seq, key, amount, err)
	}
	return rec
}

func mustSnapshot(t *testing.T, l *impl.Log) []byte {
	t.Helper()
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty document")
	}
	return data
}

func mustRestore(t *testing.T, l *impl.Log, data []byte) {
	t.Helper()
	if err := l.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
}

func assertStats(t *testing.T, l *impl.Log, want impl.Stats) {
	t.Helper()
	if got := l.Stats(); got != want {
		t.Fatalf("stats mismatch: got %+v, want %+v", got, want)
	}
}

func assertProjection(t *testing.T, l *impl.Log, stream string, balance int64, lastSeq uint64, entries int) {
	t.Helper()
	p, err := l.Projection(stream)
	if err != nil {
		t.Fatalf("Projection(%q) failed: %v", stream, err)
	}
	if p.Balance != balance || p.LastSeq != lastSeq || p.Entries != entries || p.Applied != int(lastSeq) {
		t.Fatalf("projection %q: %+v, want balance=%d lastSeq=%d entries=%d", stream, p, balance, lastSeq, entries)
	}
}

func snapshotObject(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	return raw
}

func encodeObject(t *testing.T, raw map[string]interface{}) []byte {
	t.Helper()
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("encode snapshot: %v", err)
	}
	return data
}

func mutateSnapshot(t *testing.T, data []byte, mutate func(map[string]interface{})) []byte {
	t.Helper()
	raw := snapshotObject(t, data)
	mutate(raw)
	return encodeObject(t, raw)
}

func objectList(t *testing.T, raw map[string]interface{}, field string) []interface{} {
	t.Helper()
	list, ok := raw[field].([]interface{})
	if !ok {
		t.Fatalf("snapshot field %q is not a list", field)
	}
	return list
}

func configObject(t *testing.T, raw map[string]interface{}) map[string]interface{} {
	t.Helper()
	obj, ok := raw["config"].(map[string]interface{})
	if !ok {
		t.Fatal("snapshot config is not an object")
	}
	return obj
}

func findEntry(t *testing.T, list []interface{}, field, value string) map[string]interface{} {
	t.Helper()
	for _, item := range list {
		obj, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if obj[field] == value {
			return obj
		}
	}
	t.Fatalf("snapshot entry %s=%q not found", field, value)
	return nil
}

func TestNewLogRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxStreams: -1, MaxEntries: 1, MaxQuota: 1, MaxAmount: 1},
		{MaxStreams: 1, MaxEntries: 0, MaxQuota: 1, MaxAmount: 1},
		{MaxStreams: 1, MaxEntries: 1, MaxQuota: 0, MaxAmount: 1},
		{MaxStreams: 1, MaxEntries: 1, MaxQuota: 1, MaxAmount: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewLog(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
	l := newTestLog(t, testConfig())
	assertStats(t, l, impl.Stats{})
}

func TestRegisterStreamValidationAndCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxStreams = 2
	cfg.MaxQuota = 100
	l := newTestLog(t, cfg)
	bad := []struct {
		name  string
		quota int64
	}{
		{"", 10},
		{"a", 0},
		{"a", -1},
		{"a", 101},
	}
	for i, tc := range bad {
		if err := l.RegisterStream(tc.name, tc.quota); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("bad case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
	mustStream(t, l, "a", 100)
	if err := l.RegisterStream("a", 50); !errors.Is(err, impl.ErrStreamExists) {
		t.Fatalf("duplicate stream: %v", err)
	}
	mustStream(t, l, "b", 50)
	if err := l.RegisterStream("c", 50); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("stream capacity: %v", err)
	}
	assertStats(t, l, impl.Stats{Streams: 2, Rejected: 6})
}

func TestAppendRejectsUnknownStreamBlankKeyAndBadAmount(t *testing.T) {
	l := newTestLog(t, testConfig())
	rec, err := l.Append("ghost", 1, "k", 1)
	if !errors.Is(err, impl.ErrStreamUnknown) {
		t.Fatalf("expected ErrStreamUnknown, got %v", err)
	}
	if rec.Position != 0 || rec.Seq != 0 || rec.Balance != 0 {
		t.Fatalf("rejection leaked a receipt: %+v", rec)
	}
	mustStream(t, l, "a", 100)
	cases := []struct {
		seq    uint64
		key    string
		amount int64
	}{
		{0, "k", 1},
		{1, "", 1},
		{1, "k", 0},
		{1, "k", 1<<20 + 1},
		{1, "k", -(1 << 20) - 1},
	}
	for i, tc := range cases {
		if _, err := l.Append("a", tc.seq, tc.key, tc.amount); !errors.Is(err, impl.ErrInvalidEvent) {
			t.Fatalf("case %d: expected ErrInvalidEvent, got %v", i, err)
		}
	}
	assertProjection(t, l, "a", 0, 0, 0)
	rec = mustAppend(t, l, "a", 1, "k", 1)
	if rec.Position != 1 {
		t.Fatalf("position=%d, want 1", rec.Position)
	}
	assertStats(t, l, impl.Stats{Streams: 1, Entries: 1, LastPosition: 1, Accepted: 1, Rejected: 6})
}

func TestAppendFirstEventReceiptAndProjection(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	rec := mustAppend(t, l, "a", 1, "k1", 4)
	if rec.Stream != "a" || rec.Seq != 1 || rec.Position != 1 || rec.Balance != 4 {
		t.Fatalf("receipt: %+v", rec)
	}
	p, err := l.Projection("a")
	if err != nil {
		t.Fatalf("Projection failed: %v", err)
	}
	want := impl.Projection{Stream: "a", Balance: 4, LastSeq: 1, Applied: 1, Entries: 1, Through: 0, Root: 0}
	if p != want {
		t.Fatalf("projection: got %+v, want %+v", p, want)
	}
	assertStats(t, l, impl.Stats{Streams: 1, Entries: 1, LastPosition: 1, Accepted: 1})
}

func TestAppendGlobalPositionStrictlyMonotonic(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "left", 10)
	mustStream(t, l, "right", 10)
	order := []struct {
		stream string
		seq    uint64
		key    string
	}{
		{"left", 1, "l1"},
		{"right", 1, "r1"},
		{"left", 2, "l2"},
		{"right", 2, "r2"},
	}
	var last uint64
	for i, op := range order {
		rec := mustAppend(t, l, op.stream, op.seq, op.key, 1)
		if rec.Position != uint64(i+1) || rec.Position <= last {
			t.Fatalf("op %d position=%d last=%d", i, rec.Position, last)
		}
		last = rec.Position
	}
	for _, name := range []string{"left", "right"} {
		assertProjection(t, l, name, 2, 2, 2)
	}
	assertStats(t, l, impl.Stats{Streams: 2, Entries: 4, LastPosition: 4, Accepted: 4})
}

func TestAppendDuplicateKeyRejectedIdempotently(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustAppend(t, l, "a", 1, "dup", 4)
	if _, err := l.Append("a", 2, "dup", 4); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("expected ErrDuplicateEvent, got %v", err)
	}
	assertProjection(t, l, "a", 4, 1, 1)
	mustStream(t, l, "b", 10)
	rec := mustAppend(t, l, "b", 1, "dup", 2)
	if rec.Balance != 2 {
		t.Fatalf("cross-stream key must be independent, balance=%d", rec.Balance)
	}
	assertStats(t, l, impl.Stats{Streams: 2, Entries: 2, LastPosition: 2, Accepted: 2, Rejected: 1, Duplicates: 1})
}

func TestAppendOutOfOrderSequenceRejected(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustAppend(t, l, "a", 1, "k1", 2)
	if _, err := l.Append("a", 1, "k2", 1); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("expected ErrOutOfOrder, got %v", err)
	}
	assertProjection(t, l, "a", 2, 1, 1)
	assertStats(t, l, impl.Stats{Streams: 1, Entries: 1, LastPosition: 1, Accepted: 1, Rejected: 1, OutOfOrder: 1})
	mustAppend(t, l, "a", 2, "k2", 1)
}

func TestAppendSequenceGapRejected(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustAppend(t, l, "a", 1, "k1", 1)
	if _, err := l.Append("a", 3, "k3", 1); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("expected ErrSequenceGap, got %v", err)
	}
	assertProjection(t, l, "a", 1, 1, 1)
	assertStats(t, l, impl.Stats{Streams: 1, Entries: 1, LastPosition: 1, Accepted: 1, Rejected: 1, Gaps: 1})
	mustAppend(t, l, "a", 2, "k2", 1)
}

func TestAppendQuotaUpperBoundRejected(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 5)
	mustAppend(t, l, "a", 1, "k1", 3)
	if _, err := l.Append("a", 2, "k2", 3); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("over quota: %v", err)
	}
	assertProjection(t, l, "a", 3, 1, 1)
	mustAppend(t, l, "a", 2, "k2", 2)
	if _, err := l.Append("a", 3, "k3", 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("at quota: %v", err)
	}
	assertStats(t, l, impl.Stats{Streams: 1, Entries: 2, LastPosition: 2, Accepted: 2, Rejected: 2})
}

func TestAppendNegativeBalanceRejected(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustAppend(t, l, "a", 1, "k1", 4)
	if _, err := l.Append("a", 2, "k2", -5); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("underflow: %v", err)
	}
	assertProjection(t, l, "a", 4, 1, 1)
	mustAppend(t, l, "a", 2, "k2", -4)
	if _, err := l.Append("a", 3, "k3", -1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("at zero: %v", err)
	}
	rec := mustAppend(t, l, "a", 3, "k3", 2)
	if rec.Balance != 2 {
		t.Fatalf("balance=%d, want 2", rec.Balance)
	}
}

func TestAppendMaxAmountAndOverflowBoundary(t *testing.T) {
	cfg := testConfig()
	cfg.MaxQuota = 100
	cfg.MaxAmount = 10
	l := newTestLog(t, cfg)
	mustStream(t, l, "a", 100)
	mustAppend(t, l, "a", 1, "max", 10)
	mustAppend(t, l, "a", 2, "min", -10)
	if _, err := l.Append("a", 3, "over", 11); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("over max amount: %v", err)
	}
	if _, err := l.Append("a", 3, "under", -11); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("under min amount: %v", err)
	}
	big := testConfig()
	big.MaxQuota = maxInt64
	big.MaxAmount = maxInt64
	huge := newTestLog(t, big)
	mustStream(t, huge, "h", maxInt64)
	mustAppend(t, huge, "h", 1, "full", maxInt64)
	if _, err := huge.Append("h", 2, "more", 1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("int64 overflow must be rejected as quota, got %v", err)
	}
	rec := mustAppend(t, huge, "h", 2, "back", -1)
	if rec.Balance != maxInt64-1 {
		t.Fatalf("balance=%d, want %d", rec.Balance, maxInt64-1)
	}
	if _, err := huge.Append("h", 3, "flip", minInt64); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("min int64 amount: %v", err)
	}
}

func TestAppendEntryCapRejectedThenTruncateFrees(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEntries = 3
	l := newTestLog(t, cfg)
	mustStream(t, l, "a", 10)
	mustStream(t, l, "b", 10)
	mustAppend(t, l, "a", 1, "a1", 1)
	mustAppend(t, l, "a", 2, "a2", 1)
	mustAppend(t, l, "b", 1, "b1", 1)
	if _, err := l.Append("a", 3, "a3", 1); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("entry cap: %v", err)
	}
	assertProjection(t, l, "a", 2, 2, 2)
	tr, err := l.Truncate("a", 1, 1)
	if err != nil || tr.Dropped != 1 || tr.Entries != 2 {
		t.Fatalf("truncate: %+v err=%v", tr, err)
	}
	mustAppend(t, l, "a", 3, "a3", 1)
	assertStats(t, l, impl.Stats{
		Streams: 2, Entries: 3, LastPosition: 4, Accepted: 4, Rejected: 1,
		Truncations: 1, MaxRoot: 1,
	})
}

func TestEventLookupRetainedUnknownAndTruncated(t *testing.T) {
	l := newTestLog(t, testConfig())
	if _, err := l.Projection("ghost"); !errors.Is(err, impl.ErrStreamUnknown) {
		t.Fatalf("unknown projection: %v", err)
	}
	if _, err := l.StreamInfo("ghost"); !errors.Is(err, impl.ErrStreamUnknown) {
		t.Fatalf("unknown stream info: %v", err)
	}
	mustStream(t, l, "a", 10)
	assertProjection(t, l, "a", 0, 0, 0)
	info, err := l.StreamInfo("a")
	if err != nil {
		t.Fatalf("StreamInfo failed: %v", err)
	}
	if info != (impl.StreamInfo{Name: "a", Quota: 10}) {
		t.Fatalf("fresh stream info: %+v", info)
	}
	if _, err := l.Event("a", 1); !errors.Is(err, impl.ErrEventUnknown) {
		t.Fatalf("empty stream event: %v", err)
	}
	if _, err := l.Event("ghost", 1); !errors.Is(err, impl.ErrStreamUnknown) {
		t.Fatalf("unknown stream event: %v", err)
	}
	mustAppend(t, l, "a", 1, "k1", 2)
	rec := mustAppend(t, l, "a", 2, "k2", 3)
	ev, err := l.Event("a", 2)
	if err != nil {
		t.Fatalf("Event failed: %v", err)
	}
	want := impl.EventInfo{Stream: "a", Seq: 2, Key: "k2", Amount: 3, Position: rec.Position}
	if ev != want {
		t.Fatalf("event: got %+v, want %+v", ev, want)
	}
	if _, err := l.Event("a", 0); !errors.Is(err, impl.ErrEventUnknown) {
		t.Fatalf("sequence zero: %v", err)
	}
	if _, err := l.Event("a", 3); !errors.Is(err, impl.ErrEventUnknown) {
		t.Fatalf("future event: %v", err)
	}
	if _, err := l.Truncate("a", 1, 1); err != nil {
		t.Fatalf("Truncate failed: %v", err)
	}
	if _, err := l.Event("a", 1); !errors.Is(err, impl.ErrEventTruncated) {
		t.Fatalf("truncated event: %v", err)
	}
	if _, err := l.Event("a", 2); err != nil {
		t.Fatalf("retained event after truncate: %v", err)
	}
	assertStats(t, l, impl.Stats{
		Streams: 1, Entries: 1, LastPosition: 2, Accepted: 2,
		Truncations: 1, MaxRoot: 1,
	})
}

func TestStatsCountersAfterMixedOperations(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustStream(t, l, "b", 10)
	mustAppend(t, l, "a", 1, "k1", 4)
	if _, err := l.Append("a", 1, "k2", 1); !errors.Is(err, impl.ErrOutOfOrder) {
		t.Fatalf("stale: %v", err)
	}
	if _, err := l.Append("a", 3, "k3", 1); !errors.Is(err, impl.ErrSequenceGap) {
		t.Fatalf("gap: %v", err)
	}
	if _, err := l.Append("a", 2, "k1", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := l.Append("a", 2, "k2", 11); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("quota: %v", err)
	}
	if _, err := l.Append("ghost", 1, "kg", 1); !errors.Is(err, impl.ErrStreamUnknown) {
		t.Fatalf("unknown stream: %v", err)
	}
	if _, err := l.Truncate("a", 1, 1); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	if _, err := l.Append("b", 1, "kb", -1); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("negative balance: %v", err)
	}
	mustAppend(t, l, "b", 1, "kb", 2)
	assertStats(t, l, impl.Stats{
		Streams: 2, Entries: 1, LastPosition: 2, Accepted: 2, Rejected: 6,
		Duplicates: 1, OutOfOrder: 1, Gaps: 1, Truncations: 1, MaxRoot: 1,
	})
}

func TestTruncateRejectsInvalidCutoff(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustAppend(t, l, "a", 1, "k1", 1)
	mustAppend(t, l, "a", 2, "k2", 1)
	if _, err := l.Truncate("a", 1, 0); !errors.Is(err, impl.ErrStaleCutoff) {
		t.Fatalf("zero cutoff: %v", err)
	}
	if _, err := l.Truncate("a", 1, 3); !errors.Is(err, impl.ErrStaleCutoff) {
		t.Fatalf("beyond head: %v", err)
	}
	tr, err := l.Truncate("a", 1, 1)
	if err != nil || tr.Dropped != 1 || tr.Entries != 1 || tr.Through != 1 || tr.Root != 1 {
		t.Fatalf("valid truncate: %+v err=%v", tr, err)
	}
	if _, err := l.Truncate("a", 2, 1); !errors.Is(err, impl.ErrStaleCutoff) {
		t.Fatalf("same cutoff: %v", err)
	}
	if _, err := l.Truncate("a", 2, 0); !errors.Is(err, impl.ErrStaleCutoff) {
		t.Fatalf("regressed cutoff: %v", err)
	}
	assertStats(t, l, impl.Stats{
		Streams: 1, Entries: 1, LastPosition: 2, Accepted: 2, Rejected: 4,
		Truncations: 1, MaxRoot: 1,
	})
}

func TestTruncatePreservesProjectionAndDedupe(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 20)
	for i := uint64(1); i <= 5; i++ {
		mustAppend(t, l, "a", i, fmt.Sprintf("k%d", i), 1)
	}
	tr, err := l.Truncate("a", 1, 3)
	if err != nil || tr.Dropped != 3 || tr.Entries != 2 {
		t.Fatalf("truncate: %+v err=%v", tr, err)
	}
	p, err := l.Projection("a")
	if err != nil {
		t.Fatalf("Projection failed: %v", err)
	}
	want := impl.Projection{Stream: "a", Balance: 5, LastSeq: 5, Applied: 5, Entries: 2, Through: 3, Root: 1}
	if p != want {
		t.Fatalf("projection: got %+v, want %+v", p, want)
	}
	info, err := l.StreamInfo("a")
	if err != nil || info.Base != 3 || info.Balance != 5 || info.Entries != 2 || info.Applied != 5 {
		t.Fatalf("stream info: %+v err=%v", info, err)
	}
	if _, err := l.Append("a", 6, "k1", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("dedupe index must survive truncation, got %v", err)
	}
	assertProjection(t, l, "a", 5, 5, 2)
	mustAppend(t, l, "a", 6, "k6", 1)
	assertProjection(t, l, "a", 6, 6, 3)
}

func TestTruncateRejectsRootReuseAcrossStreams(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustStream(t, l, "b", 10)
	mustAppend(t, l, "a", 1, "a1", 1)
	mustAppend(t, l, "a", 2, "a2", 1)
	mustAppend(t, l, "b", 1, "b1", 1)
	if _, err := l.Truncate("a", 0, 1); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("root zero: %v", err)
	}
	if _, err := l.Truncate("a", 5, 1); err != nil {
		t.Fatalf("first root: %v", err)
	}
	if _, err := l.Truncate("b", 5, 1); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("cross-stream root reuse: %v", err)
	}
	if _, err := l.Truncate("a", 4, 2); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("lower root: %v", err)
	}
	if _, err := l.Truncate("a", 6, 2); err != nil {
		t.Fatalf("higher root: %v", err)
	}
	if _, err := l.Truncate("ghost", 7, 1); !errors.Is(err, impl.ErrStreamUnknown) {
		t.Fatalf("unknown stream: %v", err)
	}
	if st := l.Stats(); st.MaxRoot != 6 {
		t.Fatalf("failed truncation burned a root: %+v", st)
	}
	if _, err := l.Truncate("b", 7, 1); err != nil {
		t.Fatalf("root after unknown stream: %v", err)
	}
	if _, err := l.Truncate("b", 6, 1); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("reused root: %v", err)
	}
	assertStats(t, l, impl.Stats{
		Streams: 2, Entries: 0, LastPosition: 3, Accepted: 3, Rejected: 5,
		Truncations: 3, MaxRoot: 7,
	})
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEntries = 32
	l := newTestLog(t, cfg)
	mustStream(t, l, "a", 50)
	mustStream(t, l, "b", 20)
	mustAppend(t, l, "a", 1, "a1", 2)
	mustAppend(t, l, "a", 2, "a2", 2)
	mustAppend(t, l, "a", 3, "a3", 2)
	mustAppend(t, l, "b", 1, "b1", 5)
	if _, err := l.Truncate("a", 4, 2); err != nil {
		t.Fatalf("Truncate failed: %v", err)
	}
	data := mustSnapshot(t, l)
	other := newTestLog(t, cfg)
	mustRestore(t, other, data)
	pa, err := other.Projection("a")
	if err != nil {
		t.Fatalf("restored projection: %v", err)
	}
	wantA := impl.Projection{Stream: "a", Balance: 6, LastSeq: 3, Applied: 3, Entries: 1, Through: 2, Root: 4}
	if pa != wantA {
		t.Fatalf("stream a: got %+v, want %+v", pa, wantA)
	}
	ia, err := other.StreamInfo("a")
	if err != nil || ia.Quota != 50 || ia.Base != 4 || ia.Balance != 6 {
		t.Fatalf("stream a info: %+v err=%v", ia, err)
	}
	pb, _ := other.Projection("b")
	if pb.Balance != 5 || pb.LastSeq != 1 || pb.Applied != 1 || pb.Entries != 1 || pb.Through != 0 || pb.Root != 0 {
		t.Fatalf("stream b: %+v", pb)
	}
	assertStats(t, other, impl.Stats{
		Streams: 2, Entries: 2, LastPosition: 4, Accepted: 4,
		Truncations: 1, MaxRoot: 4,
	})
	if _, err := other.Append("a", 4, "a1", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("restored dedupe index: %v", err)
	}
	rec := mustAppend(t, other, "a", 4, "a4", 1)
	if rec.Position != 5 || rec.Balance != 7 {
		t.Fatalf("post-restore append: %+v", rec)
	}
	if _, err := other.Event("a", 1); !errors.Is(err, impl.ErrEventTruncated) {
		t.Fatalf("restored truncation window: %v", err)
	}
}

func TestRestoreRejectsCorruptAndVersionAtomically(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	id := mustAppend(t, l, "a", 1, "k1", 3)
	before := l.Stats()
	data := mustSnapshot(t, l)
	bad := [][]byte{
		nil,
		{},
		[]byte("{"),
		[]byte("{}"),
		[]byte("null"),
		data[:len(data)/2],
	}
	for i, candidate := range bad {
		if err := l.Restore(candidate); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
	}
	for _, version := range []float64{0, 2, 99} {
		bad := mutateSnapshot(t, data, func(raw map[string]interface{}) {
			raw["version"] = version
		})
		if err := l.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("version %v: expected ErrInvalidSnapshot, got %v", version, err)
		}
	}
	assertStats(t, l, before)
	assertProjection(t, l, "a", 3, 1, 1)
	ev, err := l.Event("a", 1)
	if err != nil || ev.Position != id.Position {
		t.Fatalf("live event changed: %+v err=%v", ev, err)
	}
	other := newTestLog(t, testConfig())
	mustRestore(t, other, data)
	assertProjection(t, other, "a", 3, 1, 1)
}

func TestRestoreRejectsBalanceInconsistencyAtomically(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustStream(t, l, "b", 20)
	mustAppend(t, l, "a", 1, "a1", 4)
	mustAppend(t, l, "b", 1, "b1", 6)
	before := l.Stats()
	data := mustSnapshot(t, l)
	cases := [][]byte{
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			stream := findEntry(t, objectList(t, raw, "streams"), "name", "a")
			stream["balance"] = float64(5)
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			stream := findEntry(t, objectList(t, raw, "streams"), "name", "a")
			stream["base"] = float64(1)
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			event := objectList(t, raw, "events")[0].(map[string]interface{})
			event["amount"] = float64(7)
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			stream := findEntry(t, objectList(t, raw, "streams"), "name", "a")
			stream["balance"] = float64(11)
		}),
	}
	for i, candidate := range cases {
		if err := l.Restore(candidate); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		assertStats(t, l, before)
	}
	assertProjection(t, l, "a", 4, 1, 1)
	assertProjection(t, l, "b", 6, 1, 1)
	mustRestore(t, newTestLog(t, testConfig()), data)
}

func TestRestoreRejectsIndexAndCapacityAtomically(t *testing.T) {
	cfg := testConfig()
	cfg.MaxStreams = 4
	cfg.MaxEntries = 8
	cfg.MaxQuota = 50
	cfg.MaxAmount = 10
	l := newTestLog(t, cfg)
	mustStream(t, l, "a", 10)
	mustStream(t, l, "b", 20)
	mustAppend(t, l, "a", 1, "a1", 2)
	mustAppend(t, l, "a", 2, "a2", 3)
	mustAppend(t, l, "a", 3, "a3", 1)
	mustAppend(t, l, "b", 1, "b1", 4)
	if _, err := l.Truncate("a", 2, 1); err != nil {
		t.Fatalf("Truncate failed: %v", err)
	}
	before := l.Stats()
	data := mustSnapshot(t, l)
	cases := [][]byte{
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			raw["keys"] = objectList(t, raw, "keys")[1:]
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			keys := objectList(t, raw, "keys")
			raw["keys"] = append(keys, keys[0])
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			objectList(t, raw, "keys")[0].(map[string]interface{})["seq"] = float64(99)
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			objectList(t, raw, "events")[0].(map[string]interface{})["key"] = "ghost"
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			configObject(t, raw)["max_entries"] = float64(2)
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			configObject(t, raw)["max_streams"] = float64(1)
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			configObject(t, raw)["max_amount"] = float64(2)
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			configObject(t, raw)["max_quota"] = float64(5)
		}),
	}
	for i, candidate := range cases {
		if err := l.Restore(candidate); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		assertStats(t, l, before)
	}
	assertProjection(t, l, "a", 6, 3, 2)
	assertProjection(t, l, "b", 4, 1, 1)
	mustRestore(t, newTestLog(t, cfg), data)
}

func TestRestoreRejectsStaleRootAtomically(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 20)
	mustAppend(t, l, "a", 1, "a1", 1)
	mustAppend(t, l, "a", 2, "a2", 1)
	mustAppend(t, l, "a", 3, "a3", 1)
	if _, err := l.Truncate("a", 3, 1); err != nil {
		t.Fatalf("first truncate: %v", err)
	}
	older := mustSnapshot(t, l)
	mustAppend(t, l, "a", 4, "a4", 1)
	if _, err := l.Truncate("a", 5, 2); err != nil {
		t.Fatalf("second truncate: %v", err)
	}
	newer := mustSnapshot(t, l)
	before := l.Stats()
	if err := l.Restore(older); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("older root: %v", err)
	}
	if err := l.Restore(newer); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("equal root: %v", err)
	}
	assertStats(t, l, before)
	assertProjection(t, l, "a", 4, 4, 2)
	other := newTestLog(t, testConfig())
	mustRestore(t, other, older)
	if err := other.Restore(newer); err != nil {
		t.Fatalf("newer root must advance the frontier: %v", err)
	}
	if err := other.Restore(older); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("older root after advance: %v", err)
	}
	if err := other.Restore(newer); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("equal root after advance: %v", err)
	}
	p, _ := other.Projection("a")
	if p.LastSeq != 4 || p.Through != 2 || p.Root != 5 || p.Balance != 4 {
		t.Fatalf("restored newer: %+v", p)
	}
}

func TestRestoreRejectsMissingStreamRollback(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustStream(t, l, "b", 10)
	mustAppend(t, l, "a", 1, "a1", 1)
	mustAppend(t, l, "a", 2, "a2", 1)
	mustAppend(t, l, "a", 3, "a3", 1)
	mustAppend(t, l, "b", 1, "b1", 1)
	mustAppend(t, l, "b", 2, "b2", 1)
	if _, err := l.Truncate("a", 5, 2); err != nil {
		t.Fatalf("Truncate failed: %v", err)
	}
	before := l.Stats()
	data := mustSnapshot(t, l)

	// Structurally valid snapshot that drops the live stream b entirely while
	// claiming a higher root and a lower global position.
	missingStream := mutateSnapshot(t, data, func(raw map[string]interface{}) {
		kept := []interface{}{}
		for _, item := range objectList(t, raw, "streams") {
			obj := item.(map[string]interface{})
			if obj["name"] != "a" {
				continue
			}
			obj["root"] = float64(6)
			obj["through"] = float64(3)
			obj["base"] = float64(3)
			obj["balance"] = float64(3)
			kept = append(kept, obj)
		}
		raw["streams"] = kept
		raw["events"] = []interface{}{}
		keys := []interface{}{}
		for _, item := range objectList(t, raw, "keys") {
			obj := item.(map[string]interface{})
			if obj["stream"] == "a" {
				keys = append(keys, obj)
			}
		}
		raw["keys"] = keys
		raw["next_position"] = float64(4)
		raw["max_root"] = float64(6)
		counters := raw["counters"].(map[string]interface{})
		counters["accepted"] = float64(3)
		counters["truncations"] = float64(2)
	})
	if err := l.Restore(missingStream); !errors.Is(err, impl.ErrSnapshotRollback) {
		t.Fatalf("missing stream: expected ErrSnapshotRollback, got %v", err)
	}

	// Structurally valid snapshot with every stream present but b regressed by
	// one event and the global position moved backwards.
	regressed := mutateSnapshot(t, data, func(raw map[string]interface{}) {
		events := []interface{}{}
		for _, item := range objectList(t, raw, "events") {
			obj := item.(map[string]interface{})
			if obj["stream"] == "b" && obj["seq"].(float64) == 2 {
				continue
			}
			events = append(events, obj)
		}
		raw["events"] = events
		keys := []interface{}{}
		for _, item := range objectList(t, raw, "keys") {
			obj := item.(map[string]interface{})
			if obj["stream"] == "b" && obj["key"] == "b2" {
				continue
			}
			keys = append(keys, obj)
		}
		raw["keys"] = keys
		b := findEntry(t, objectList(t, raw, "streams"), "name", "b")
		b["last_seq"] = float64(1)
		b["balance"] = float64(1)
		a := findEntry(t, objectList(t, raw, "streams"), "name", "a")
		a["root"] = float64(6)
		raw["max_root"] = float64(6)
		raw["next_position"] = float64(5)
		raw["counters"].(map[string]interface{})["accepted"] = float64(4)
	})
	if err := l.Restore(regressed); !errors.Is(err, impl.ErrSnapshotRollback) {
		t.Fatalf("regressed stream: expected ErrSnapshotRollback, got %v", err)
	}

	assertStats(t, l, before)
	assertProjection(t, l, "a", 3, 3, 1)
	assertProjection(t, l, "b", 2, 2, 2)
	if _, err := l.Append("b", 3, "b1", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("old key replay after rejected restore: %v", err)
	}
	rec := mustAppend(t, l, "b", 3, "b3", 1)
	if rec.Position != 6 || rec.Balance != 3 {
		t.Fatalf("global position after rejected restores: %+v", rec)
	}
	if _, err := l.Truncate("b", 6, 1); err != nil {
		t.Fatalf("rejected restore advanced the root watermark: %v", err)
	}
	ia, _ := l.StreamInfo("a")
	if ia.Through != 2 || ia.Root != 5 || ia.Balance != 3 {
		t.Fatalf("stream a changed: %+v", ia)
	}
	assertStats(t, l, impl.Stats{
		Streams: 2, Entries: 3, LastPosition: 6, Accepted: 6, Rejected: 1,
		Duplicates: 1, Truncations: 2, MaxRoot: 6,
	})
}

func TestRestoreFailureDoesNotAdvanceSequenceOrLeakEntries(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 10)
	mustAppend(t, l, "a", 1, "k1", 1)
	mustAppend(t, l, "a", 2, "k2", 1)
	before := l.Stats()
	data := mustSnapshot(t, l)
	bad := [][]byte{
		[]byte("{"),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			raw["version"] = float64(2)
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			findEntry(t, objectList(t, raw, "streams"), "name", "a")["balance"] = float64(3)
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			raw["keys"] = objectList(t, raw, "keys")[1:]
		}),
		mutateSnapshot(t, data, func(raw map[string]interface{}) {
			configObject(t, raw)["max_entries"] = float64(1)
		}),
	}
	for i, candidate := range bad {
		if err := l.Restore(candidate); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		assertStats(t, l, before)
	}
	rec := mustAppend(t, l, "a", 3, "k3", 1)
	if rec.Position != 3 || rec.Balance != 3 {
		t.Fatalf("failed restore consumed a position: %+v", rec)
	}
	if _, err := l.Truncate("a", 7, 1); err != nil {
		t.Fatalf("Truncate failed: %v", err)
	}
	if err := l.Restore(data); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("failed restore must not rewind the root frontier: %v", err)
	}
	assertProjection(t, l, "a", 3, 3, 2)
	if _, err := l.Truncate("a", 8, 2); err != nil {
		t.Fatalf("failed restore advanced the root frontier: %v", err)
	}
	rec = mustAppend(t, l, "a", 4, "k4", 1)
	if rec.Position != 4 || rec.Balance != 4 {
		t.Fatalf("sequence or entries leaked after restore failures: %+v", rec)
	}
	assertStats(t, l, impl.Stats{
		Streams: 1, Entries: 2, LastPosition: 4, Accepted: 4,
		Truncations: 2, MaxRoot: 8,
	})
}

func TestTruncateRestoreInterleavedDedupeAndQuota(t *testing.T) {
	l := newTestLog(t, testConfig())
	mustStream(t, l, "a", 100)
	for seq := uint64(1); seq <= 4; seq++ {
		mustAppend(t, l, "a", seq, fmt.Sprintf("k-%d", seq), 1)
	}
	if _, err := l.Truncate("a", 1, 2); err != nil {
		t.Fatalf("first truncate: %v", err)
	}
	first := mustSnapshot(t, l)
	mustAppend(t, l, "a", 5, "k-5", 1)
	if _, err := l.Truncate("a", 2, 4); err != nil {
		t.Fatalf("second truncate: %v", err)
	}
	if err := l.Restore(first); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("older snapshot after truncation: %v", err)
	}
	assertProjection(t, l, "a", 5, 5, 1)
	if _, err := l.Append("a", 6, "k-1", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("dedupe index lost across rejected restore: %v", err)
	}
	mustAppend(t, l, "a", 6, "k-6", 1)
	second := mustSnapshot(t, l)

	var wg sync.WaitGroup
	var appendOK, appendStale, restored, other int64
	for i := 0; i < 32; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.Append("a", 7, fmt.Sprintf("race-%d", i), 1); err == nil {
				atomic.AddInt64(&appendOK, 1)
			} else if errors.Is(err, impl.ErrOutOfOrder) {
				atomic.AddInt64(&appendStale, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := l.Restore(second)
			if err == nil {
				atomic.AddInt64(&restored, 1)
			} else if !errors.Is(err, impl.ErrSnapshotRootReuse) {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	wg.Wait()
	if appendOK != 1 || appendStale != 31 || restored != 0 || other != 0 {
		t.Fatalf("append/restore race: ok=%d stale=%d restored=%d other=%d", appendOK, appendStale, restored, other)
	}
	assertProjection(t, l, "a", 7, 7, 3)
	if _, err := l.Truncate("a", 3, 6); err != nil {
		t.Fatalf("third truncate: %v", err)
	}
	third := mustSnapshot(t, l)
	if err := l.Restore(third); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("same-root restore on the live log: %v", err)
	}
	assertProjection(t, l, "a", 7, 7, 1)
	if _, err := l.Append("a", 8, "k-1", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("dedupe index lost after truncation: %v", err)
	}

	otherLog := newTestLog(t, testConfig())
	mustRestore(t, otherLog, third)
	p, err := otherLog.Projection("a")
	if err != nil {
		t.Fatalf("restored projection: %v", err)
	}
	want := impl.Projection{Stream: "a", Balance: 7, LastSeq: 7, Applied: 7, Entries: 1, Through: 6, Root: 3}
	if p != want {
		t.Fatalf("restored projection: got %+v, want %+v", p, want)
	}
	if _, err := otherLog.Append("a", 8, "k-1", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("dropped key replay after restore: %v", err)
	}
	if _, err := otherLog.Append("a", 8, "k-5", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("dropped key replay after restore: %v", err)
	}
	var raceWg sync.WaitGroup
	var ok, stale, wrong int64
	for i := 0; i < 64; i++ {
		i := i
		raceWg.Add(1)
		go func() {
			defer raceWg.Done()
			if _, err := otherLog.Append("a", 8, fmt.Sprintf("post-%d", i), 1); err == nil {
				atomic.AddInt64(&ok, 1)
			} else if errors.Is(err, impl.ErrOutOfOrder) {
				atomic.AddInt64(&stale, 1)
			} else {
				atomic.AddInt64(&wrong, 1)
			}
		}()
	}
	raceWg.Wait()
	if ok != 1 || stale != 63 || wrong != 0 {
		t.Fatalf("restored append race: ok=%d stale=%d wrong=%d", ok, stale, wrong)
	}
	if err := otherLog.Restore(third); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("reused root after concurrent append: %v", err)
	}
	assertProjection(t, otherLog, "a", 8, 8, 2)
	assertStats(t, otherLog, impl.Stats{
		Streams: 1, Entries: 2, LastPosition: 8, Accepted: 8, Rejected: 97,
		Duplicates: 3, OutOfOrder: 94, Truncations: 3, MaxRoot: 3,
	})
}

func TestConcurrentStreams64GlobalPositionDense(t *testing.T) {
	const streamCount = 64
	const perStream = 4
	cfg := testConfig()
	cfg.MaxStreams = streamCount
	cfg.MaxEntries = streamCount * perStream
	cfg.MaxQuota = 64
	l := newTestLog(t, cfg)
	names := make([]string, streamCount)
	for i := 0; i < streamCount; i++ {
		names[i] = fmt.Sprintf("s%02d", i)
		mustStream(t, l, names[i], 16)
	}
	var wg sync.WaitGroup
	positions := make(chan uint64, streamCount*perStream)
	failures := make(chan error, streamCount)
	for i := 0; i < streamCount; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			for seq := uint64(1); seq <= perStream; seq++ {
				rec, err := l.Append(names[i], seq, fmt.Sprintf("%s-k%d", names[i], seq), 1)
				if err != nil {
					failures <- err
					return
				}
				positions <- rec.Position
			}
		}()
	}
	wg.Wait()
	close(positions)
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent append failed: %v", err)
	}
	seen := make(map[uint64]bool, streamCount*perStream)
	for pos := range positions {
		if pos < 1 || pos > streamCount*perStream || seen[pos] {
			t.Fatalf("bad or duplicate global position %d", pos)
		}
		seen[pos] = true
	}
	if len(seen) != streamCount*perStream {
		t.Fatalf("distinct positions=%d, want %d", len(seen), streamCount*perStream)
	}
	for i := 0; i < streamCount; i++ {
		assertProjection(t, l, names[i], perStream, perStream, perStream)
	}
	assertStats(t, l, impl.Stats{
		Streams: streamCount, Entries: streamCount * perStream,
		LastPosition: streamCount * perStream, Accepted: streamCount * perStream,
	})
}

func TestConcurrentSingleCell128OneWinner(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEntries = 128
	l := newTestLog(t, cfg)
	mustStream(t, l, "hot", 128)
	var ok, stale, other int64
	positions := make(chan uint64, 128)
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, err := l.Append("hot", 1, fmt.Sprintf("k-%d", i), 1)
			switch {
			case err == nil:
				atomic.AddInt64(&ok, 1)
				positions <- rec.Position
			case errors.Is(err, impl.ErrOutOfOrder):
				atomic.AddInt64(&stale, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	wg.Wait()
	close(positions)
	if ok != 1 || stale != 127 || other != 0 {
		t.Fatalf("ok=%d stale=%d other=%d, want 1/127/0", ok, stale, other)
	}
	var got []uint64
	for pos := range positions {
		got = append(got, pos)
	}
	if len(got) != 1 || got[0] != 1 {
		t.Fatalf("accepted positions=%v, want [1]", got)
	}
	assertProjection(t, l, "hot", 1, 1, 1)
	assertStats(t, l, impl.Stats{
		Streams: 1, Entries: 1, LastPosition: 1, Accepted: 1,
		Rejected: 127, OutOfOrder: 127,
	})
}

func TestConcurrentMixed128AppendTruncateRestore(t *testing.T) {
	cfg := testConfig()
	cfg.MaxEntries = 64
	cfg.MaxQuota = 200
	l := newTestLog(t, cfg)
	mustStream(t, l, "m", 200)
	for seq := uint64(1); seq <= 32; seq++ {
		mustAppend(t, l, "m", seq, fmt.Sprintf("k-%d", seq), 1)
	}
	if _, err := l.Truncate("m", 40, 16); err != nil {
		t.Fatalf("initial truncate: %v", err)
	}
	snap := mustSnapshot(t, l)

	var wg sync.WaitGroup
	var appendOK, appendStale, appendOther int64
	var truncOK, truncReuse, truncOther int64
	var restoreOK, restoreReuse, restoreOther int64
	positions := make(chan uint64, 1)
	for i := 0; i < 64; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, err := l.Append("m", 33, fmt.Sprintf("a-%d", i), 1)
			switch {
			case err == nil:
				atomic.AddInt64(&appendOK, 1)
				positions <- rec.Position
			case errors.Is(err, impl.ErrOutOfOrder):
				atomic.AddInt64(&appendStale, 1)
			default:
				atomic.AddInt64(&appendOther, 1)
			}
		}()
	}
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := l.Truncate("m", 41, 24)
			switch {
			case err == nil:
				atomic.AddInt64(&truncOK, 1)
			case errors.Is(err, impl.ErrSnapshotRootReuse):
				atomic.AddInt64(&truncReuse, 1)
			default:
				atomic.AddInt64(&truncOther, 1)
			}
		}()
	}
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := l.Restore(snap)
			switch {
			case err == nil:
				atomic.AddInt64(&restoreOK, 1)
			case errors.Is(err, impl.ErrSnapshotRootReuse):
				atomic.AddInt64(&restoreReuse, 1)
			default:
				atomic.AddInt64(&restoreOther, 1)
			}
		}()
	}
	wg.Wait()
	close(positions)
	if appendOK != 1 || appendStale != 63 || appendOther != 0 {
		t.Fatalf("append split: ok=%d stale=%d other=%d", appendOK, appendStale, appendOther)
	}
	if truncOK != 1 || truncReuse != 31 || truncOther != 0 {
		t.Fatalf("truncate split: ok=%d reuse=%d other=%d", truncOK, truncReuse, truncOther)
	}
	if restoreOK != 0 || restoreReuse != 32 || restoreOther != 0 {
		t.Fatalf("restore split: ok=%d reuse=%d other=%d", restoreOK, restoreReuse, restoreOther)
	}
	var got []uint64
	for pos := range positions {
		got = append(got, pos)
	}
	if len(got) != 1 || got[0] != 33 {
		t.Fatalf("accepted positions=%v, want [33]", got)
	}
	assertProjection(t, l, "m", 33, 33, 9)
	if _, err := l.Event("m", 24); !errors.Is(err, impl.ErrEventTruncated) {
		t.Fatalf("event at the watermark: %v", err)
	}
	if _, err := l.Event("m", 25); err != nil {
		t.Fatalf("event above the watermark: %v", err)
	}
	for seq := uint64(34); seq <= 88; seq++ {
		mustAppend(t, l, "m", seq, fmt.Sprintf("f-%d", seq), 1)
	}
	assertProjection(t, l, "m", 88, 88, 64)
	if _, err := l.Append("m", 89, "cap", 1); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("entry ceiling: %v", err)
	}
	if _, err := l.Truncate("m", 42, 60); err != nil {
		t.Fatalf("fifth truncate: %v", err)
	}
	rec := mustAppend(t, l, "m", 89, "post", 1)
	if rec.Position != 89 || rec.Balance != 89 {
		t.Fatalf("post append: %+v", rec)
	}
	if _, err := l.Append("m", 90, "k-1", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("dropped key replay: %v", err)
	}
	assertProjection(t, l, "m", 89, 89, 29)
	assertStats(t, l, impl.Stats{
		Streams: 1, Entries: 29, LastPosition: 89, Accepted: 89, Rejected: 96,
		Duplicates: 1, OutOfOrder: 63, Truncations: 3, MaxRoot: 42,
	})
}

func TestDualGoalTrapSequenceAndDedupeUnder128Way(t *testing.T) {
	cfg := impl.Config{MaxStreams: 2, MaxEntries: 64, MaxQuota: 1000, MaxAmount: 10}
	l := newTestLog(t, cfg)
	mustStream(t, l, "s", 1000)
	for seq := uint64(1); seq <= 32; seq++ {
		mustAppend(t, l, "s", seq, fmt.Sprintf("k-%d", seq), 1)
	}
	mustAppend(t, l, "s", 33, "anchor-33", 1)
	mustAppend(t, l, "s", 34, "anchor-34", 1)

	var samples, violations int64
	started := make(chan struct{})
	stop := make(chan struct{})
	var sampler sync.WaitGroup
	sampler.Add(1)
	go func() {
		defer sampler.Done()
		first := true
		for {
			st := l.Stats()
			p, err := l.Projection("s")
			if err != nil || st.Entries > cfg.MaxEntries || p.Entries > cfg.MaxEntries ||
				p.Balance < 0 || p.Balance > 1000 || p.Entries != int(p.LastSeq-p.Through) {
				atomic.AddInt64(&violations, 1)
			}
			atomic.AddInt64(&samples, 1)
			if first {
				first = false
				close(started)
			}
			select {
			case <-stop:
				return
			default:
			}
			runtime.Gosched()
		}
	}()
	<-started

	var aOK, aStale, aOther int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.Append("s", 35, fmt.Sprintf("c-%d", i), 1); err == nil {
				atomic.AddInt64(&aOK, 1)
			} else if errors.Is(err, impl.ErrOutOfOrder) {
				atomic.AddInt64(&aStale, 1)
			} else {
				atomic.AddInt64(&aOther, 1)
			}
		}()
	}
	wg.Wait()
	if aOK != 1 || aStale != 127 || aOther != 0 {
		t.Fatalf("phase A: ok=%d stale=%d other=%d, want 1/127/0", aOK, aStale, aOther)
	}

	var bOK, bDup, bOther int64
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := l.Append("s", 36, "k-1", 1); err == nil {
				atomic.AddInt64(&bOK, 1)
			} else if errors.Is(err, impl.ErrDuplicateEvent) {
				atomic.AddInt64(&bDup, 1)
			} else {
				atomic.AddInt64(&bOther, 1)
			}
		}()
	}
	wg.Wait()
	close(stop)
	sampler.Wait()
	if bOK != 0 || bDup != 128 || bOther != 0 {
		t.Fatalf("phase B: ok=%d dup=%d other=%d, want 0/128/0", bOK, bDup, bOther)
	}
	if atomic.LoadInt64(&violations) != 0 || atomic.LoadInt64(&samples) == 0 {
		t.Fatalf("sampler: violations=%d samples=%d", violations, samples)
	}
	p, _ := l.Projection("s")
	if p.Balance != 35 || p.LastSeq != 35 || p.Entries != 35 || p.Applied != 35 {
		t.Fatalf("after storm: %+v", p)
	}

	for seq := uint64(36); seq <= 64; seq++ {
		mustAppend(t, l, "s", seq, fmt.Sprintf("fill-%d", seq), 1)
	}
	if st := l.Stats(); st.Entries != 64 || st.Accepted != 64 {
		t.Fatalf("at ceiling: %+v", st)
	}
	if _, err := l.Append("s", 65, "cap-65", 1); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("entry ceiling not enforced: %v", err)
	}
	stale := mustSnapshot(t, l)
	tr, err := l.Truncate("s", 9, 32)
	if err != nil || tr.Dropped != 32 || tr.Entries != 32 {
		t.Fatalf("truncate: %+v err=%v", tr, err)
	}
	rec := mustAppend(t, l, "s", 65, "post-65", 1)
	if rec.Position != 65 || rec.Balance != 65 {
		t.Fatalf("post append: %+v", rec)
	}

	if err := l.Restore(stale); !errors.Is(err, impl.ErrSnapshotRootReuse) {
		t.Fatalf("stale snapshot after truncation: %v", err)
	}
	corrupt := mutateSnapshot(t, stale, func(raw map[string]interface{}) {
		stream := findEntry(t, objectList(t, raw, "streams"), "name", "s")
		stream["balance"] = float64(65)
	})
	if err := l.Restore(corrupt); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("corrupt snapshot: %v", err)
	}
	leaked := l.Stats()
	if leaked.Entries != 33 || leaked.LastPosition != 65 || leaked.MaxRoot != 9 {
		t.Fatalf("failed restores leaked state: %+v", leaked)
	}
	rec = mustAppend(t, l, "s", 66, "post-66", 1)
	if rec.Position != 66 || rec.Balance != 66 {
		t.Fatalf("failed restores advanced the sequence: %+v", rec)
	}
	if _, err := l.Append("s", 67, "k-1", 1); !errors.Is(err, impl.ErrDuplicateEvent) {
		t.Fatalf("delayed replay of dropped key: %v", err)
	}
	final, _ := l.Projection("s")
	if final.Balance != 66 || final.LastSeq != 66 || final.Entries != 34 || final.Applied != 66 {
		t.Fatalf("final projection: %+v", final)
	}
	assertStats(t, l, impl.Stats{
		Streams: 1, Entries: 34, LastPosition: 66, Accepted: 66,
		Rejected: 257, Duplicates: 129, OutOfOrder: 127,
		Truncations: 1, MaxRoot: 9,
	})
}

func TestSnapshotDuringConcurrentAppendIsRestorable(t *testing.T) {
	const streamCount = 8
	const perStream = 12
	cfg := testConfig()
	cfg.MaxStreams = streamCount
	cfg.MaxEntries = streamCount * perStream * 2
	cfg.MaxQuota = 64
	cfg.MaxAmount = 8
	l := newTestLog(t, cfg)
	names := make([]string, streamCount)
	for i := 0; i < streamCount; i++ {
		names[i] = fmt.Sprintf("s%d", i)
		mustStream(t, l, names[i], 32)
	}
	var wg sync.WaitGroup
	failures := make(chan error, streamCount)
	for i := 0; i < streamCount; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			for seq := uint64(1); seq <= perStream; seq++ {
				if _, err := l.Append(names[i], seq, fmt.Sprintf("%s-%d", names[i], seq), 1); err != nil {
					failures <- err
					return
				}
			}
		}()
	}
	for round := 0; round < 24; round++ {
		data, err := l.Snapshot()
		if err != nil {
			t.Fatalf("snapshot round %d: %v", round, err)
		}
		copyLog := newTestLog(t, cfg)
		if err := copyLog.Restore(data); err != nil {
			t.Fatalf("restore round %d: %v", round, err)
		}
		for _, name := range names {
			p, err := copyLog.Projection(name)
			if err != nil {
				t.Fatalf("round %d projection %q: %v", round, name, err)
			}
			if p.Balance != int64(p.LastSeq) || p.Applied != int(p.LastSeq) || p.Entries != int(p.LastSeq-p.Through) {
				t.Fatalf("round %d stream %q inconsistent: %+v", round, name, p)
			}
		}
		p0, _ := copyLog.Projection(names[0])
		if p0.LastSeq < perStream {
			rec, err := copyLog.Append(names[0], p0.LastSeq+1, fmt.Sprintf("round-%d", round), 1)
			if err != nil {
				t.Fatalf("round %d restored append: %v", round, err)
			}
			if rec.Balance != int64(p0.LastSeq)+1 {
				t.Fatalf("round %d restored balance: %+v", round, rec)
			}
		}
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent append failed: %v", err)
	}
	assertStats(t, l, impl.Stats{
		Streams: streamCount, Entries: streamCount * perStream,
		LastPosition: streamCount * perStream, Accepted: streamCount * perStream,
	})
	for _, name := range names {
		assertProjection(t, l, name, perStream, perStream, perStream)
	}
}
