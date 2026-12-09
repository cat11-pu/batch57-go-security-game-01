package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch58-go-hell-lease-04"
)

func testChainConfig() impl.ChainConfig {
	return impl.ChainConfig{MaxRecords: 512, MaxPayload: 1 << 20, MaxEntry: 1 << 16, MaxBatch: 32}
}

func newTestChain(t *testing.T, cfg impl.ChainConfig) *impl.AuditChain {
	t.Helper()
	c, err := impl.NewChain(cfg)
	if err != nil {
		t.Fatalf("NewChain failed: %v", err)
	}
	if c == nil {
		t.Fatal("NewChain returned nil")
	}
	return c
}

func mustAppend(t *testing.T, c *impl.AuditChain, payload []byte) impl.Record {
	t.Helper()
	rec, err := c.Append(payload)
	if err != nil {
		t.Fatalf("Append(%q) failed: %v", payload, err)
	}
	return rec
}

func mustSnapshot(t *testing.T, c *impl.AuditChain) []byte {
	t.Helper()
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned empty payload")
	}
	return data
}

type snapshotDoc struct {
	Version    int                 `json:"version"`
	Config     impl.ChainConfig    `json:"config"`
	AnchorSeq  uint64              `json:"anchor_seq"`
	AnchorHash string              `json:"anchor_hash"`
	HeadSeq    uint64              `json:"head_seq"`
	HeadHash   string              `json:"head_hash"`
	Used       int64               `json:"used"`
	Records    []snapshotRecordDoc `json:"records"`
}

type snapshotRecordDoc struct {
	Seq      uint64 `json:"seq"`
	PrevHash string `json:"prev_hash"`
	Hash     string `json:"hash"`
	Payload  []byte `json:"payload"`
}

func decodeSnapshot(t *testing.T, data []byte) snapshotDoc {
	t.Helper()
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	return doc
}

func encodeSnapshot(t *testing.T, doc snapshotDoc) []byte {
	t.Helper()
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	return data
}

func assertRetainedChain(t *testing.T, c *impl.AuditChain) {
	t.Helper()
	head, headHash := c.Head()
	tail, tailHash := c.Tail()
	if head < tail {
		t.Fatalf("head %d below tail %d", head, tail)
	}
	stats := c.Stats()
	if stats.Records != int(head-tail) {
		t.Fatalf("records=%d, head-tail=%d", stats.Records, head-tail)
	}
	prev := tailHash
	var sum int64
	for seq := tail + 1; seq <= head; seq++ {
		rec, err := c.RecordAt(seq)
		if err != nil {
			t.Fatalf("RecordAt(%d): %v", seq, err)
		}
		if rec.Seq != seq {
			t.Fatalf("record seq=%d, want %d", rec.Seq, seq)
		}
		if rec.PrevHash != prev {
			t.Fatalf("record %d prev=%s, want %s", seq, rec.PrevHash, prev)
		}
		if rec.Size != len(rec.Payload) {
			t.Fatalf("record %d size=%d len=%d", seq, rec.Size, len(rec.Payload))
		}
		if rec.Hash != impl.ComputeHash(seq, rec.PrevHash, rec.Payload) {
			t.Fatalf("record %d hash mismatch", seq)
		}
		sum += int64(len(rec.Payload))
		prev = rec.Hash
	}
	if prev != headHash {
		t.Fatalf("walked head=%s, reported head=%s", prev, headHash)
	}
	if sum != stats.Payload {
		t.Fatalf("walked payload=%d, stats=%d", sum, stats.Payload)
	}
	if stats.Payload < 0 || stats.Payload > 1<<20 {
		t.Fatalf("payload out of range: %d", stats.Payload)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("Verify after walk: %v", err)
	}
}

func TestNewChainRejectsInvalidConfig(t *testing.T) {
	cases := []impl.ChainConfig{
		{},
		{MaxRecords: -1, MaxPayload: 1, MaxEntry: 1, MaxBatch: 1},
		{MaxRecords: 1, MaxPayload: 0, MaxEntry: 1, MaxBatch: 1},
		{MaxRecords: 1, MaxPayload: 1, MaxEntry: 0, MaxBatch: 1},
		{MaxRecords: 1, MaxPayload: 1, MaxEntry: 1, MaxBatch: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewChain(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestNewChainStartsEmptyAtGenesis(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	if head, hash := c.Head(); head != 0 || hash != impl.GenesisHash {
		t.Fatalf("head=(%d,%s), want genesis", head, hash)
	}
	if tail, hash := c.Tail(); tail != 0 || hash != impl.GenesisHash {
		t.Fatalf("tail=(%d,%s), want genesis", tail, hash)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("empty Verify: %v", err)
	}
	st := c.Stats()
	if st.Records != 0 || st.Payload != 0 || st.HeadSeq != 0 || st.AnchorSeq != 0 || st.Appended != 0 {
		t.Fatalf("non-zero stats on empty chain: %+v", st)
	}
	if _, err := c.RecordAt(1); !errors.Is(err, impl.ErrSequenceOutOfRange) {
		t.Fatalf("RecordAt(1) on empty chain: %v", err)
	}
}

func TestAppendChainsMonotonicSequenceAndHash(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	r1 := mustAppend(t, c, []byte("alpha"))
	r2 := mustAppend(t, c, []byte("beta"))
	r3 := mustAppend(t, c, []byte("gamma"))
	if r1.Seq != 1 || r2.Seq != 2 || r3.Seq != 3 {
		t.Fatalf("seqs=%d,%d,%d", r1.Seq, r2.Seq, r3.Seq)
	}
	if r1.PrevHash != impl.GenesisHash || r2.PrevHash != r1.Hash || r3.PrevHash != r2.Hash {
		t.Fatalf("prev links broken: %+v %+v %+v", r1, r2, r3)
	}
	for _, r := range []impl.Record{r1, r2, r3} {
		want := impl.ComputeHash(r.Seq, r.PrevHash, r.Payload)
		if r.Hash != want {
			t.Fatalf("record %d hash=%s want=%s", r.Seq, r.Hash, want)
		}
		if r.Size != len(r.Payload) {
			t.Fatalf("record %d size=%d", r.Seq, r.Size)
		}
	}
	st := c.Stats()
	if st.Appended != 3 || st.Records != 3 || st.Payload != 14 || st.HeadSeq != 3 {
		t.Fatalf("stats after three appends: %+v", st)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestAppendRejectsEmptyAndOversizedPayload(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxEntry = 4
	c := newTestChain(t, cfg)
	for _, payload := range [][]byte{nil, {}, []byte("12345")} {
		if _, err := c.Append(payload); !errors.Is(err, impl.ErrInvalidEntry) {
			t.Fatalf("payload %q: expected ErrInvalidEntry, got %v", payload, err)
		}
	}
	if head, _ := c.Head(); head != 0 {
		t.Fatalf("head moved to %d after invalid entries", head)
	}
	if st := c.Stats(); st.Records != 0 || st.Payload != 0 || st.Rejected != 3 {
		t.Fatalf("stats after invalid entries: %+v", st)
	}
	rec := mustAppend(t, c, []byte("1234"))
	if rec.Seq != 1 {
		t.Fatalf("first valid seq=%d", rec.Seq)
	}
}

func TestAppendRejectsPayloadQuotaExactly(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxPayload = 10
	c := newTestChain(t, cfg)
	mustAppend(t, c, []byte("1234567"))
	if _, err := c.Append([]byte("1234")); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	if st := c.Stats(); st.Payload != 7 || st.Records != 1 || st.Rejected != 1 {
		t.Fatalf("state after quota rejection: %+v", st)
	}
	mustAppend(t, c, []byte("123"))
	if st := c.Stats(); st.Payload != 10 || st.Records != 2 {
		t.Fatalf("state after exact fill: %+v", st)
	}
	if _, err := c.Append([]byte("1")); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("append beyond full quota: %v", err)
	}
}

func TestAppendRejectsRecordCapacityThenCompactionFrees(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxRecords = 2
	c := newTestChain(t, cfg)
	mustAppend(t, c, []byte("aa"))
	mustAppend(t, c, []byte("bb"))
	if _, err := c.Append([]byte("cc")); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if head, _ := c.Head(); head != 2 {
		t.Fatalf("head=%d after capacity rejection", head)
	}
	if n, err := c.Compact(1); err != nil || n != 1 {
		t.Fatalf("Compact(1)=(%d,%v)", n, err)
	}
	rec := mustAppend(t, c, []byte("cc"))
	if rec.Seq != 3 {
		t.Fatalf("seq after capacity release=%d", rec.Seq)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestAppendBatchAssignsConsecutiveSequence(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	recs, err := c.AppendBatch([][]byte{[]byte("aa"), []byte("bbb"), []byte("c")})
	if err != nil {
		t.Fatalf("AppendBatch failed: %v", err)
	}
	if len(recs) != 3 {
		t.Fatalf("batch returned %d records", len(recs))
	}
	prev := impl.GenesisHash
	for i, rec := range recs {
		wantSeq := uint64(i + 1)
		if rec.Seq != wantSeq || rec.PrevHash != prev {
			t.Fatalf("record %d seq=%d prev=%s", i, rec.Seq, rec.PrevHash)
		}
		if rec.Hash != impl.ComputeHash(rec.Seq, rec.PrevHash, rec.Payload) {
			t.Fatalf("record %d hash mismatch", i)
		}
		prev = rec.Hash
	}
	st := c.Stats()
	if st.Appended != 3 || st.Batched != 1 || st.Records != 3 || st.Payload != 6 || st.HeadSeq != 3 {
		t.Fatalf("stats after batch: %+v", st)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestAppendBatchRejectsInvalidBatchSize(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxBatch = 2
	c := newTestChain(t, cfg)
	if _, err := c.AppendBatch(nil); !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("nil batch: %v", err)
	}
	if _, err := c.AppendBatch([][]byte{}); !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("empty batch: %v", err)
	}
	if _, err := c.AppendBatch([][]byte{[]byte("a"), []byte("b"), []byte("c")}); !errors.Is(err, impl.ErrBatchTooLarge) {
		t.Fatalf("oversized batch: %v", err)
	}
	if st := c.Stats(); st.Records != 0 || st.Payload != 0 || st.Rejected != 3 {
		t.Fatalf("state after invalid batches: %+v", st)
	}
}

func TestAppendBatchRejectsInvalidEntryAtomically(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	_, err := c.AppendBatch([][]byte{[]byte("ok"), nil, []byte("ok2")})
	if !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("expected ErrInvalidEntry, got %v", err)
	}
	head, hash := c.Head()
	if head != 0 || hash != impl.GenesisHash {
		t.Fatalf("head moved to (%d,%s) after failed batch", head, hash)
	}
	if st := c.Stats(); st.Records != 0 || st.Payload != 0 || st.Appended != 0 {
		t.Fatalf("partial batch leaked state: %+v", st)
	}
	rec := mustAppend(t, c, []byte("first"))
	if rec.Seq != 1 || rec.PrevHash != impl.GenesisHash {
		t.Fatalf("first record after failed batch: %+v", rec)
	}
}

func TestAppendBatchRejectsCapacityAtomically(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxRecords = 3
	c := newTestChain(t, cfg)
	mustAppend(t, c, []byte("aa"))
	_, err := c.AppendBatch([][]byte{[]byte("b"), []byte("c"), []byte("d")})
	if !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if st := c.Stats(); st.Records != 1 || st.Payload != 2 || st.HeadSeq != 1 {
		t.Fatalf("state after capacity batch rejection: %+v", st)
	}
	recs, err := c.AppendBatch([][]byte{[]byte("b"), []byte("c")})
	if err != nil || len(recs) != 2 {
		t.Fatalf("batch that exactly fits failed: %d %v", len(recs), err)
	}
	if st := c.Stats(); st.Records != 3 {
		t.Fatalf("records=%d after fitting batch", st.Records)
	}
}

func TestAppendBatchRejectsQuotaAtomically(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxPayload = 10
	c := newTestChain(t, cfg)
	mustAppend(t, c, []byte("12345"))
	_, err := c.AppendBatch([][]byte{[]byte("123"), []byte("456")})
	if !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("expected ErrQuotaExceeded, got %v", err)
	}
	if st := c.Stats(); st.Payload != 5 || st.Records != 1 || st.HeadSeq != 1 {
		t.Fatalf("state after quota batch rejection: %+v", st)
	}
	recs, err := c.AppendBatch([][]byte{[]byte("12"), []byte("345")})
	if err != nil || len(recs) != 2 {
		t.Fatalf("batch filling remaining quota failed: %d %v", len(recs), err)
	}
	if st := c.Stats(); st.Payload != 10 {
		t.Fatalf("payload=%d after filling quota", st.Payload)
	}
}

func TestVerifyAcceptsEmptyPartialAndFullWindows(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	if err := c.Verify(); err != nil {
		t.Fatalf("empty window: %v", err)
	}
	mustAppend(t, c, []byte("aa"))
	mustAppend(t, c, []byte("bb"))
	mustAppend(t, c, []byte("cc"))
	if err := c.Verify(); err != nil {
		t.Fatalf("full window: %v", err)
	}
	if n, err := c.Compact(2); err != nil || n != 2 {
		t.Fatalf("Compact(2)=(%d,%v)", n, err)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("partial window: %v", err)
	}
	if n, err := c.Compact(3); err != nil || n != 1 {
		t.Fatalf("Compact(3)=(%d,%v)", n, err)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("empty retained window: %v", err)
	}
	if st := c.Stats(); st.Records != 0 || st.AnchorSeq != 3 || st.HeadSeq != 3 {
		t.Fatalf("stats after full compaction: %+v", st)
	}
}

func TestCompactFreesQuotaAndPreservesHead(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxPayload = 100
	c := newTestChain(t, cfg)
	mustAppend(t, c, []byte(strings.Repeat("a", 10)))
	r2 := mustAppend(t, c, []byte(strings.Repeat("b", 20)))
	r3 := mustAppend(t, c, []byte(strings.Repeat("c", 30)))
	n, err := c.Compact(2)
	if err != nil || n != 2 {
		t.Fatalf("Compact(2)=(%d,%v)", n, err)
	}
	head, _ := c.Head()
	tail, tailHash := c.Tail()
	if head != 3 || tail != 2 || tailHash != r2.Hash {
		t.Fatalf("head=%d tail=%d tailHash=%s", head, tail, tailHash)
	}
	st := c.Stats()
	if st.Payload != 30 || st.Records != 1 || st.Compacted != 2 {
		t.Fatalf("stats after compact: %+v", st)
	}
	rec := mustAppend(t, c, []byte(strings.Repeat("d", 40)))
	if rec.Seq != 4 || rec.PrevHash != r3.Hash {
		t.Fatalf("append after compact: %+v", rec)
	}
	if st := c.Stats(); st.Payload != 70 || st.Records != 2 {
		t.Fatalf("stats after append: %+v", st)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestCompactRejectsBeyondHeadAndStaleWatermark(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	for i := 0; i < 5; i++ {
		mustAppend(t, c, []byte{byte('a' + i)})
	}
	if n, err := c.Compact(6); !errors.Is(err, impl.ErrSequenceOutOfRange) || n != 0 {
		t.Fatalf("Compact beyond head=(%d,%v)", n, err)
	}
	if st := c.Stats(); st.AnchorSeq != 0 || st.Records != 5 || st.Payload != 5 {
		t.Fatalf("state after out-of-range compact: %+v", st)
	}
	if n, err := c.Compact(4); err != nil || n != 4 {
		t.Fatalf("Compact(4)=(%d,%v)", n, err)
	}
	for _, upto := range []uint64{3, 4, 0} {
		if n, err := c.Compact(upto); !errors.Is(err, impl.ErrStaleSequence) || n != 0 {
			t.Fatalf("Compact(%d) stale watermark=(%d,%v)", upto, n, err)
		}
	}
	if st := c.Stats(); st.AnchorSeq != 4 || st.Records != 1 || st.HeadSeq != 5 {
		t.Fatalf("state after stale compacts: %+v", st)
	}
}

func TestCompactAllKeepsHeadAnchorForNextAppend(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	mustAppend(t, c, []byte("aa"))
	r2 := mustAppend(t, c, []byte("bb"))
	r3 := mustAppend(t, c, []byte("cc"))
	n, err := c.Compact(3)
	if err != nil || n != 3 {
		t.Fatalf("Compact(3)=(%d,%v)", n, err)
	}
	head, headHash := c.Head()
	tail, tailHash := c.Tail()
	if head != 3 || tail != 3 || headHash != r3.Hash || tailHash != r3.Hash {
		t.Fatalf("anchors after full compact: head=(%d,%s) tail=(%d,%s)", head, headHash, tail, tailHash)
	}
	if st := c.Stats(); st.Records != 0 || st.Payload != 0 || st.AnchorSeq != 3 {
		t.Fatalf("stats after full compact: %+v", st)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("Verify after full compact: %v", err)
	}
	if _, err := c.RecordAt(2); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("RecordAt(2) after full compact: %v", err)
	}
	rec := mustAppend(t, c, []byte("dd"))
	if rec.Seq != 4 || rec.PrevHash != r3.Hash || r2.Hash == r3.Hash {
		t.Fatalf("append after full compact: %+v", rec)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("Verify after post-compact append: %v", err)
	}
}

func TestAppendAfterAcceptsMatchingHeadAndGenesis(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	r1, err := c.AppendAfter(0, impl.GenesisHash, []byte("one"))
	if err != nil || r1.Seq != 1 {
		t.Fatalf("append at genesis: %+v %v", r1, err)
	}
	r2, err := c.AppendAfter(1, r1.Hash, []byte("two"))
	if err != nil || r2.Seq != 2 || r2.PrevHash != r1.Hash {
		t.Fatalf("append after head: %+v %v", r2, err)
	}
	if r2.Hash != impl.ComputeHash(2, r1.Hash, []byte("two")) {
		t.Fatalf("append-after hash mismatch")
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestAppendAfterRejectsStaleSequence(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	mustAppend(t, c, []byte("one"))
	r2 := mustAppend(t, c, []byte("two"))
	mustAppend(t, c, []byte("three"))
	before := c.Stats()
	if _, err := c.AppendAfter(2, r2.Hash, []byte("replay")); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("historical head replay: %v", err)
	}
	if _, err := c.AppendAfter(0, impl.GenesisHash, []byte("genesis-replay")); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("genesis replay: %v", err)
	}
	after := c.Stats()
	if after.HeadSeq != 3 || after.Records != 3 || after.Payload != before.Payload || after.Appended != 3 {
		t.Fatalf("state changed after stale sequence: before=%+v after=%+v", before, after)
	}
}

func TestAppendAfterRejectsStaleRoot(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	mustAppend(t, c, []byte("seed"))
	wrong := strings.Repeat("ab", 32)
	if _, err := c.AppendAfter(1, impl.GenesisHash, []byte("x")); !errors.Is(err, impl.ErrStaleRoot) {
		t.Fatalf("genesis root at seq 1: %v", err)
	}
	if _, err := c.AppendAfter(1, wrong, []byte("y")); !errors.Is(err, impl.ErrStaleRoot) {
		t.Fatalf("foreign root at seq 1: %v", err)
	}
	if head, _ := c.Head(); head != 1 {
		t.Fatalf("head=%d after stale roots", head)
	}
	fresh := newTestChain(t, testChainConfig())
	if _, err := fresh.AppendAfter(0, wrong, []byte("z")); !errors.Is(err, impl.ErrStaleRoot) {
		t.Fatalf("foreign root at genesis: %v", err)
	}
}

func TestRecordAtRejectsCompactedAndOutOfRange(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	mustAppend(t, c, []byte("one"))
	r2 := mustAppend(t, c, []byte("two"))
	mustAppend(t, c, []byte("three"))
	if n, err := c.Compact(1); err != nil || n != 1 {
		t.Fatalf("Compact(1)=(%d,%v)", n, err)
	}
	if _, err := c.RecordAt(1); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("compacted seq: %v", err)
	}
	if _, err := c.RecordAt(0); !errors.Is(err, impl.ErrSequenceOutOfRange) {
		t.Fatalf("seq zero: %v", err)
	}
	if _, err := c.RecordAt(4); !errors.Is(err, impl.ErrSequenceOutOfRange) {
		t.Fatalf("seq beyond head: %v", err)
	}
	rec, err := c.RecordAt(2)
	if err != nil || rec.Hash != r2.Hash || string(rec.Payload) != "two" {
		t.Fatalf("RecordAt(2)=%+v err=%v", rec, err)
	}
	rec.Payload[0] = 'X'
	again, err := c.RecordAt(2)
	if err != nil || string(again.Payload) != "two" {
		t.Fatalf("RecordAt returned aliased payload: %+v err=%v", again, err)
	}
}

func TestSnapshotRestoreRoundTripPreservesChain(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	mustAppend(t, c, []byte("aa"))
	mustAppend(t, c, []byte("bbb"))
	mustAppend(t, c, []byte("c"))
	if n, err := c.Compact(1); err != nil || n != 1 {
		t.Fatalf("Compact(1)=(%d,%v)", n, err)
	}
	mustAppend(t, c, []byte("dddd"))
	r5 := mustAppend(t, c, []byte("ee"))
	data := mustSnapshot(t, c)
	other := newTestChain(t, testChainConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	cHead, cHeadHash := c.Head()
	oHead, oHeadHash := other.Head()
	if cHead != oHead || cHeadHash != oHeadHash {
		t.Fatalf("head mismatch: c=(%d,%s) other=(%d,%s)", cHead, cHeadHash, oHead, oHeadHash)
	}
	cTail, cTailHash := c.Tail()
	oTail, oTailHash := other.Tail()
	if cTail != oTail || cTailHash != oTailHash {
		t.Fatalf("tail mismatch: c=(%d,%s) other=(%d,%s)", cTail, cTailHash, oTail, oTailHash)
	}
	for seq := cTail + 1; seq <= cHead; seq++ {
		want, err := c.RecordAt(seq)
		if err != nil {
			t.Fatalf("source RecordAt(%d): %v", seq, err)
		}
		got, err := other.RecordAt(seq)
		if err != nil {
			t.Fatalf("restored RecordAt(%d): %v", seq, err)
		}
		if got.Hash != want.Hash || got.PrevHash != want.PrevHash || string(got.Payload) != string(want.Payload) {
			t.Fatalf("record %d mismatch: want=%+v got=%+v", seq, want, got)
		}
	}
	st := other.Stats()
	if st.Appended != 5 || st.Compacted != 1 || st.Records != 4 || st.Payload != 10 || st.AnchorSeq != 1 {
		t.Fatalf("restored stats: %+v", st)
	}
	rec := mustAppend(t, other, []byte("ff"))
	if rec.Seq != 6 || rec.PrevHash != r5.Hash {
		t.Fatalf("append after restore: %+v", rec)
	}
	if err := other.Verify(); err != nil {
		t.Fatalf("restored Verify: %v", err)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("source Verify: %v", err)
	}
}

func TestRestoreRejectsCorruptJSONAndVersionAtomically(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	r1 := mustAppend(t, c, []byte("keep"))
	for _, bad := range [][]byte{[]byte("{"), []byte("not-json"), nil, []byte("")} {
		if err := c.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("corrupt payload %q: %v", bad, err)
		}
	}
	doc := decodeSnapshot(t, mustSnapshot(t, c))
	doc.Version = 99
	if err := c.Restore(encodeSnapshot(t, doc)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("version mismatch: %v", err)
	}
	head, headHash := c.Head()
	got, err := c.RecordAt(1)
	if head != 1 || headHash != r1.Hash || err != nil || string(got.Payload) != "keep" {
		t.Fatalf("state changed after corrupt restores: head=%d hash=%s rec=%+v err=%v", head, headHash, got, err)
	}
}

func TestRestoreRejectsBrokenHashChainAtomically(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	mustAppend(t, c, []byte("one"))
	mustAppend(t, c, []byte("two"))
	mustAppend(t, c, []byte("three"))
	head, headHash := c.Head()
	doc := decodeSnapshot(t, mustSnapshot(t, c))
	doc.Records[1].Payload = []byte("tampered")
	if err := c.Restore(encodeSnapshot(t, doc)); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("payload tamper: %v", err)
	}
	doc2 := decodeSnapshot(t, mustSnapshot(t, c))
	doc2.Records[2].PrevHash = strings.Repeat("f", 64)
	if err := c.Restore(encodeSnapshot(t, doc2)); !errors.Is(err, impl.ErrChainBroken) {
		t.Fatalf("link tamper: %v", err)
	}
	headAfter, hashAfter := c.Head()
	if headAfter != head || hashAfter != headHash {
		t.Fatalf("head changed after broken restores: (%d,%s)", headAfter, hashAfter)
	}
	if err := c.Verify(); err != nil {
		t.Fatalf("source chain broke: %v", err)
	}
}

func TestRestoreRejectsDuplicateAndGapSequence(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	mustAppend(t, c, []byte("one"))
	mustAppend(t, c, []byte("two"))
	mustAppend(t, c, []byte("three"))
	doc := decodeSnapshot(t, mustSnapshot(t, c))
	doc.Records[1] = doc.Records[0]
	if err := c.Restore(encodeSnapshot(t, doc)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("duplicate sequence: %v", err)
	}
	doc2 := decodeSnapshot(t, mustSnapshot(t, c))
	doc2.Records[1].Seq = 9
	if err := c.Restore(encodeSnapshot(t, doc2)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("sequence gap: %v", err)
	}
	if head, _ := c.Head(); head != 3 {
		t.Fatalf("head=%d after malformed restores", head)
	}
	if st := c.Stats(); st.Records != 3 || st.Payload != 11 {
		t.Fatalf("state changed after malformed restores: %+v", st)
	}
}

func TestRestoreRejectsAnchorAndQuotaInconsistency(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	mustAppend(t, c, []byte("aa"))
	mustAppend(t, c, []byte("bbb"))
	if n, err := c.Compact(1); err != nil || n != 1 {
		t.Fatalf("Compact(1)=(%d,%v)", n, err)
	}
	doc := decodeSnapshot(t, mustSnapshot(t, c))
	doc.Used++
	if err := c.Restore(encodeSnapshot(t, doc)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("used mismatch: %v", err)
	}
	doc2 := decodeSnapshot(t, mustSnapshot(t, c))
	doc2.AnchorHash = ""
	if err := c.Restore(encodeSnapshot(t, doc2)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("anchor hash mismatch: %v", err)
	}
	doc3 := decodeSnapshot(t, mustSnapshot(t, c))
	doc3.AnchorSeq = 0
	if err := c.Restore(encodeSnapshot(t, doc3)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("anchor seq reset: %v", err)
	}
	if st := c.Stats(); st.AnchorSeq != 1 || st.Records != 1 || st.Payload != 3 || st.HeadSeq != 2 {
		t.Fatalf("state changed after inconsistent restores: %+v", st)
	}
}

func TestRestoreRejectsStaleSnapshotSequence(t *testing.T) {
	c := newTestChain(t, testChainConfig())
	mustAppend(t, c, []byte("a"))
	mustAppend(t, c, []byte("b"))
	mustAppend(t, c, []byte("c"))
	old := mustSnapshot(t, c)
	mustAppend(t, c, []byte("d"))
	mustAppend(t, c, []byte("e"))
	if err := c.Restore(old); !errors.Is(err, impl.ErrStaleSequence) {
		t.Fatalf("stale snapshot restore: %v", err)
	}
	head, _ := c.Head()
	if head != 5 {
		t.Fatalf("head rolled back to %d", head)
	}
	if st := c.Stats(); st.Records != 5 || st.Payload != 5 {
		t.Fatalf("state after stale restore: %+v", st)
	}
	rec := mustAppend(t, c, []byte("f"))
	if rec.Seq != 6 {
		t.Fatalf("append after stale restore seq=%d", rec.Seq)
	}
}

func TestRestoreRejectsSameSequenceDifferentRoot(t *testing.T) {
	a := newTestChain(t, testChainConfig())
	mustAppend(t, a, []byte("aa"))
	aRec := mustAppend(t, a, []byte("bb"))
	b := newTestChain(t, testChainConfig())
	mustAppend(t, b, []byte("cc"))
	bRec := mustAppend(t, b, []byte("dd"))
	bSnap := mustSnapshot(t, b)
	if aRec.Hash == bRec.Hash {
		t.Fatal("test setup produced identical roots")
	}
	if err := a.Restore(bSnap); !errors.Is(err, impl.ErrStaleRoot) {
		t.Fatalf("same height foreign root: %v", err)
	}
	rec, err := a.RecordAt(1)
	if err != nil || string(rec.Payload) != "aa" {
		t.Fatalf("chain a changed after root rejection: %+v err=%v", rec, err)
	}
	if head, hash := a.Head(); head != 2 || hash != aRec.Hash {
		t.Fatalf("chain a head changed: (%d,%s)", head, hash)
	}
	if rec := mustAppend(t, a, []byte("ee")); rec.Seq != 3 {
		t.Fatalf("chain a cannot continue: %+v", rec)
	}
}

func TestConcurrentAppend64ExactQuota(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxRecords = 64
	cfg.MaxPayload = 64
	cfg.MaxEntry = 1
	c := newTestChain(t, cfg)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := c.Append([]byte{byte(i)}); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}(i)
	}
	wg.Wait()
	if ok != 64 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 64/0", ok, bad)
	}
	head, _ := c.Head()
	st := c.Stats()
	if head != 64 || st.Records != 64 || st.Payload != 64 || st.Appended != 64 || st.Rejected != 0 {
		t.Fatalf("head=%d stats=%+v", head, st)
	}
	assertRetainedChain(t, c)
}

func TestConcurrentAppend128ExactQuota(t *testing.T) {
	cfg := testChainConfig()
	cfg.MaxRecords = 128
	cfg.MaxPayload = 128
	cfg.MaxEntry = 1
	c := newTestChain(t, cfg)
	var ok, bad int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := c.Append([]byte{byte(i)}); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}(i)
	}
	wg.Wait()
	if ok != 128 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 128/0", ok, bad)
	}
	head, _ := c.Head()
	st := c.Stats()
	if head != 128 || st.Records != 128 || st.Payload != 128 || st.Appended != 128 || st.Rejected != 0 {
		t.Fatalf("head=%d stats=%+v", head, st)
	}
	seen := make(map[uint64]bool, 128)
	for seq := uint64(1); seq <= 128; seq++ {
		rec, err := c.RecordAt(seq)
		if err != nil {
			t.Fatalf("RecordAt(%d): %v", seq, err)
		}
		if seen[rec.Seq] {
			t.Fatalf("duplicate seq %d", rec.Seq)
		}
		seen[rec.Seq] = true
		seenHash := impl.ComputeHash(rec.Seq, rec.PrevHash, rec.Payload)
		if rec.Hash != seenHash {
			t.Fatalf("record %d hash mismatch", rec.Seq)
		}
	}
	if len(seen) != 128 {
		t.Fatalf("seen=%d distinct seqs", len(seen))
	}
	assertRetainedChain(t, c)
}

func TestConcurrentMixedAppendCompactSnapshot(t *testing.T) {
	cfg := impl.ChainConfig{MaxRecords: 128, MaxPayload: 1 << 16, MaxEntry: 64, MaxBatch: 8}
	c := newTestChain(t, cfg)
	peer := newTestChain(t, cfg)
	var wg sync.WaitGroup
	errCh := make(chan error, 128)
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 60; i++ {
				payload := []byte{byte(w), byte(i)}
				if _, err := c.Append(payload); err != nil {
					if !errors.Is(err, impl.ErrQuotaExceeded) && !errors.Is(err, impl.ErrCapacityExceeded) {
						errCh <- err
						return
					}
				}
			}
		}(w)
	}
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				head, _ := c.Head()
				tail, _ := c.Tail()
				if head <= tail {
					continue
				}
				_, err := c.Compact(tail + (head-tail)/2)
				if err != nil && !errors.Is(err, impl.ErrStaleSequence) && !errors.Is(err, impl.ErrSequenceOutOfRange) {
					errCh <- err
					return
				}
			}
		}()
	}
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				data, err := c.Snapshot()
				if err != nil {
					errCh <- err
					return
				}
				if err := peer.Restore(data); err != nil &&
					!errors.Is(err, impl.ErrStaleSequence) && !errors.Is(err, impl.ErrStaleRoot) {
					errCh <- err
					return
				}
			}
		}()
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("mixed workload did not finish (possible deadlock)")
	}
	close(errCh)
	for err := range errCh {
		t.Fatalf("unexpected concurrent error: %v", err)
	}
	assertRetainedChain(t, c)
	st := c.Stats()
	if st.Payload < 0 || st.Payload > cfg.MaxPayload {
		t.Fatalf("payload out of bounds: %+v", st)
	}
	if st.Records > cfg.MaxRecords {
		t.Fatalf("records exceed capacity: %+v", st)
	}
	final := newTestChain(t, cfg)
	if err := final.Restore(mustSnapshot(t, c)); err != nil {
		t.Fatalf("final snapshot restore: %v", err)
	}
	if err := final.Verify(); err != nil {
		t.Fatalf("final restored Verify: %v", err)
	}
	if err := peer.Verify(); err != nil {
		t.Fatalf("peer Verify: %v", err)
	}
}

func TestTrapCorrectnessAndQuotaUnderStaleRootStorm(t *testing.T) {
	cfg := impl.ChainConfig{MaxRecords: 125, MaxPayload: 128, MaxEntry: 8, MaxBatch: 8}
	c := newTestChain(t, cfg)
	mustAppend(t, c, []byte("seed"))
	if _, err := c.AppendAfter(1, impl.GenesisHash, []byte("x")); !errors.Is(err, impl.ErrStaleRoot) {
		t.Fatalf("preflight stale root: %v", err)
	}
	wrongRoot := strings.Repeat("ab", 32)
	var legitOK, legitQuota, legitOther, staleOK, staleRejected, staleOther int64
	var wg sync.WaitGroup
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := c.Append([]byte{byte(i)}); err == nil {
				atomic.AddInt64(&legitOK, 1)
			} else if errors.Is(err, impl.ErrQuotaExceeded) || errors.Is(err, impl.ErrCapacityExceeded) {
				atomic.AddInt64(&legitQuota, 1)
			} else {
				atomic.AddInt64(&legitOther, 1)
			}
		}(i)
	}
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var seq uint64
			var root string
			if i%2 == 0 {
				seq, root = 0, impl.GenesisHash
			} else {
				seq, root = 1, wrongRoot
			}
			if _, err := c.AppendAfter(seq, root, []byte("z")); err == nil {
				atomic.AddInt64(&staleOK, 1)
			} else if errors.Is(err, impl.ErrStaleSequence) || errors.Is(err, impl.ErrStaleRoot) {
				atomic.AddInt64(&staleRejected, 1)
			} else {
				atomic.AddInt64(&staleOther, 1)
			}
		}(i)
	}
	wg.Wait()
	if legitOther != 0 || staleOther != 0 {
		t.Fatalf("unexpected errors: legitOther=%d staleOther=%d", legitOther, staleOther)
	}
	if legitOK != 124 || legitQuota != 76 {
		t.Fatalf("quota split: ok=%d rejected=%d, want 124/76", legitOK, legitQuota)
	}
	if staleOK != 0 || staleRejected != 64 {
		t.Fatalf("stale storm: accepted=%d rejected=%d, want 0/64", staleOK, staleRejected)
	}
	head, _ := c.Head()
	st := c.Stats()
	if head != 125 || st.Records != 125 || st.Payload != 128 || st.Appended != 125 {
		t.Fatalf("final head=%d stats=%+v", head, st)
	}
	if _, err := c.Append([]byte("w")); err == nil {
		t.Fatal("append succeeded after both caps were exhausted")
	}
	assertRetainedChain(t, c)
}
