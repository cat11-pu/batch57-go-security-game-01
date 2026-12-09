package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch58-go-hell-lease-13"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxSessions:        8,
		MaxGapEntries:      64,
		MaxGapSpan:         1 << 10,
		ReplayWindow:       8,
		MaxPendingOutbound: 64,
	}
}

func newTestEngine(t *testing.T, cfg impl.Config) *impl.Engine {
	t.Helper()
	e, err := impl.NewEngine(cfg)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	if e == nil {
		t.Fatal("NewEngine returned nil")
	}
	return e
}

func mustSession(t *testing.T, e *impl.Engine, id string, gen impl.Generation) *impl.Session {
	t.Helper()
	s, err := e.OpenSession(id, gen)
	if err != nil {
		t.Fatalf("OpenSession(%q, %d) failed: %v", id, gen, err)
	}
	if s == nil {
		t.Fatalf("OpenSession(%q, %d) returned nil", id, gen)
	}
	return s
}

func mustRecover(t *testing.T, e *impl.Engine, snap impl.Snapshot) *impl.Session {
	t.Helper()
	s, err := e.Recover(snap)
	if err != nil {
		t.Fatalf("Recover(%q, %d) failed: %v", snap.SessionID, snap.Gen, err)
	}
	if s == nil {
		t.Fatal("Recover returned nil")
	}
	return s
}

func mustAccept(t *testing.T, s *impl.Session, gen impl.Generation, seq uint64, payload []byte) []impl.Delivery {
	t.Helper()
	out, err := s.AcceptInbound(impl.Frame{Gen: gen, Seq: seq, Payload: payload})
	if err != nil {
		t.Fatalf("AcceptInbound(gen=%d, seq=%d) failed: %v", gen, seq, err)
	}
	return out
}

func mustNext(t *testing.T, s *impl.Session) uint64 {
	t.Helper()
	seq, err := s.NextOutbound()
	if err != nil {
		t.Fatalf("NextOutbound failed: %v", err)
	}
	return seq
}

func seqsOf(deliveries []impl.Delivery) []uint64 {
	out := make([]uint64, len(deliveries))
	for i, d := range deliveries {
		out[i] = d.Seq
	}
	return out
}

func requireSeqs(t *testing.T, deliveries []impl.Delivery, want ...uint64) {
	t.Helper()
	got := seqsOf(deliveries)
	if len(got) != len(want) {
		t.Fatalf("delivery seqs=%v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delivery seqs=%v, want %v", got, want)
		}
	}
}

func TestNewEngineRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxSessions: -1, MaxGapEntries: 1, MaxGapSpan: 1, ReplayWindow: 1, MaxPendingOutbound: 1},
		{MaxSessions: 1, MaxGapEntries: 0, MaxGapSpan: 1, ReplayWindow: 1, MaxPendingOutbound: 1},
		{MaxSessions: 1, MaxGapEntries: 1, MaxGapSpan: 0, ReplayWindow: 1, MaxPendingOutbound: 1},
		{MaxSessions: 1, MaxGapEntries: 1, MaxGapSpan: 1, ReplayWindow: 0, MaxPendingOutbound: 1},
		{MaxSessions: 1, MaxGapEntries: 1, MaxGapSpan: 1, ReplayWindow: 1, MaxPendingOutbound: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewEngine(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestOpenSessionInitialState(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	if s.Generation() != 1 || s.InboundNext() != 1 || s.OutboundNext() != 1 || s.PendingOutbound() != 0 {
		t.Fatalf("unexpected initial session state: gen=%d in=%d out=%d pending=%d",
			s.Generation(), s.InboundNext(), s.OutboundNext(), s.PendingOutbound())
	}
	q := s.GapQueue()
	if q.Len() != 0 || len(q.Seqs()) != 0 {
		t.Fatalf("unexpected gap queue: len=%d seqs=%v", q.Len(), q.Seqs())
	}
	if _, ok := q.Peek(); ok {
		t.Fatal("empty gap queue returned an entry")
	}
	st := e.Stats()
	if st.Sessions != 1 || st.Active != 1 || st.Delivered != 0 || st.Rejected != 0 || st.GapsQueued != 0 || st.Snapshots != 0 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestOpenSessionInvalidInputs(t *testing.T) {
	e := newTestEngine(t, testConfig())
	if _, err := e.OpenSession("", 1); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("empty id: expected ErrInvalidSession, got %v", err)
	}
	if _, err := e.OpenSession("s", 0); !errors.Is(err, impl.ErrInvalidGeneration) {
		t.Fatalf("zero generation: expected ErrInvalidGeneration, got %v", err)
	}
	mustSession(t, e, "s", 1)
	if _, err := e.OpenSession("s", 1); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate generation: expected ErrSessionExists, got %v", err)
	}
	if _, err := e.OpenSession("s", 2); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("active session replacement: expected ErrSessionExists, got %v", err)
	}
	if st := e.Stats(); st.Sessions != 1 || st.Active != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestOpenSessionCapacityExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxSessions = 2
	e := newTestEngine(t, cfg)
	mustSession(t, e, "a", 1)
	mustSession(t, e, "b", 1)
	if _, err := e.OpenSession("c", 1); !errors.Is(err, impl.ErrSessionCapacity) {
		t.Fatalf("expected ErrSessionCapacity, got %v", err)
	}
	if st := e.Stats(); st.Sessions != 2 || st.Active != 2 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	if _, err := e.OpenSession("a", 2); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("existing session: expected ErrSessionExists, got %v", err)
	}
}

func TestInboundNilPayloadDelivered(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	out := mustAccept(t, s, 1, 1, nil)
	requireSeqs(t, out, 1)
	if len(out[0].Payload) != 0 {
		t.Fatalf("nil payload became %q", out[0].Payload)
	}
	out = mustAccept(t, s, 1, 2, []byte{})
	requireSeqs(t, out, 2)
	if len(out[0].Payload) != 0 {
		t.Fatalf("empty payload became %q", out[0].Payload)
	}
	if s.InboundNext() != 3 {
		t.Fatalf("inbound next=%d, want 3", s.InboundNext())
	}
}

func TestInboundGenerationFenceRejectsStaleAndFuture(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 2)
	if _, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 1}); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation: expected ErrStaleGeneration, got %v", err)
	}
	if _, err := s.AcceptInbound(impl.Frame{Gen: 3, Seq: 1}); !errors.Is(err, impl.ErrFutureGeneration) {
		t.Fatalf("future generation: expected ErrFutureGeneration, got %v", err)
	}
	if s.InboundNext() != 1 {
		t.Fatalf("inbound next=%d after fence rejections", s.InboundNext())
	}
	if st := e.Stats(); st.Rejected != 2 {
		t.Fatalf("rejected=%d, want 2", st.Rejected)
	}
	requireSeqs(t, mustAccept(t, s, 2, 1, []byte("ok")), 1)
}

func TestInboundContiguousDelivery(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	for seq := uint64(1); seq <= 3; seq++ {
		out := mustAccept(t, s, 1, seq, []byte{byte(seq)})
		requireSeqs(t, out, seq)
	}
	if s.InboundNext() != 4 {
		t.Fatalf("inbound next=%d, want 4", s.InboundNext())
	}
	if q := s.GapQueue(); q.Len() != 0 {
		t.Fatalf("gap queue len=%d, want 0", q.Len())
	}
	if st := e.Stats(); st.Delivered != 3 || st.GapsQueued != 0 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestInboundGapQueuedThenDrained(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	out, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 3, Payload: []byte("c")})
	if err != nil || len(out) != 0 {
		t.Fatalf("queue seq 3: out=%v err=%v", seqsOf(out), err)
	}
	q := s.GapQueue()
	if q.Len() != 1 {
		t.Fatalf("gap len=%d, want 1", q.Len())
	}
	if g, ok := q.Peek(); !ok || g.Seq != 3 {
		t.Fatalf("gap peek=%+v ok=%v", g, ok)
	}
	requireSeqs(t, mustAccept(t, s, 1, 1, []byte("a")), 1)
	if s.GapQueue().Len() != 1 {
		t.Fatal("gap drained before the missing sequence arrived")
	}
	requireSeqs(t, mustAccept(t, s, 1, 2, []byte("b")), 2, 3)
	if s.InboundNext() != 4 {
		t.Fatalf("inbound next=%d, want 4", s.InboundNext())
	}
	if q := s.GapQueue(); q.Len() != 0 {
		t.Fatalf("gap len=%d after drain", q.Len())
	}
	if st := e.Stats(); st.Delivered != 3 {
		t.Fatalf("delivered=%d, want 3", st.Delivered)
	}
}

func TestGapCapacityExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxGapEntries = 2
	cfg.MaxGapSpan = 16
	e := newTestEngine(t, cfg)
	s := mustSession(t, e, "s", 1)
	mustAccept(t, s, 1, 3, []byte("c"))
	mustAccept(t, s, 1, 4, []byte("d"))
	if _, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 5}); !errors.Is(err, impl.ErrGapCapacity) {
		t.Fatalf("expected ErrGapCapacity, got %v", err)
	}
	if q := s.GapQueue(); q.Len() != 2 {
		t.Fatalf("gap len=%d, want 2", q.Len())
	}
	requireSeqs(t, mustAccept(t, s, 1, 1, []byte("a")), 1)
	requireSeqs(t, mustAccept(t, s, 1, 2, []byte("b")), 2, 3, 4)
	if st := e.Stats(); st.Delivered != 4 || st.GapsQueued != 0 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestGapSpanExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxGapSpan = 3
	e := newTestEngine(t, cfg)
	s := mustSession(t, e, "s", 1)
	if _, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 5}); !errors.Is(err, impl.ErrGapSpan) {
		t.Fatalf("span 4: expected ErrGapSpan, got %v", err)
	}
	mustAccept(t, s, 1, 4, []byte("d"))
	if q := s.GapQueue(); q.Len() != 1 {
		t.Fatalf("boundary span not queued: len=%d", q.Len())
	}
	mustAccept(t, s, 1, 1, []byte("a"))
	mustAccept(t, s, 1, 2, []byte("b"))
	requireSeqs(t, mustAccept(t, s, 1, 3, []byte("c")), 3, 4)
	if s.InboundNext() != 5 {
		t.Fatalf("inbound next=%d, want 5", s.InboundNext())
	}
}

func TestDuplicateGapRejected(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	mustAccept(t, s, 1, 2, []byte("b"))
	if _, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 2, Payload: []byte("again")}); !errors.Is(err, impl.ErrDuplicateGap) {
		t.Fatalf("expected ErrDuplicateGap, got %v", err)
	}
	if q := s.GapQueue(); q.Len() != 1 {
		t.Fatalf("duplicate changed gap len to %d", q.Len())
	}
	requireSeqs(t, mustAccept(t, s, 1, 1, []byte("a")), 1, 2)
	if st := e.Stats(); st.Delivered != 2 {
		t.Fatalf("delivered=%d, want 2", st.Delivered)
	}
}

func TestReplayWithinWindowRejected(t *testing.T) {
	cfg := testConfig()
	cfg.ReplayWindow = 2
	e := newTestEngine(t, cfg)
	s := mustSession(t, e, "s", 1)
	mustAccept(t, s, 1, 1, []byte("a"))
	mustAccept(t, s, 1, 2, []byte("b"))
	if _, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 1}); !errors.Is(err, impl.ErrReplaySequence) {
		t.Fatalf("window boundary: expected ErrReplaySequence, got %v", err)
	}
	if s.InboundNext() != 3 {
		t.Fatalf("inbound next=%d, want 3", s.InboundNext())
	}
	if st := e.Stats(); st.Delivered != 2 || st.Rejected != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestSequenceTooOldRejected(t *testing.T) {
	cfg := testConfig()
	cfg.ReplayWindow = 2
	e := newTestEngine(t, cfg)
	s := mustSession(t, e, "s", 1)
	for seq := uint64(1); seq <= 5; seq++ {
		mustAccept(t, s, 1, seq, []byte{byte(seq)})
	}
	if _, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 4}); !errors.Is(err, impl.ErrReplaySequence) {
		t.Fatalf("boundary replay: expected ErrReplaySequence, got %v", err)
	}
	if _, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 3}); !errors.Is(err, impl.ErrSequenceTooOld) {
		t.Fatalf("outside window: expected ErrSequenceTooOld, got %v", err)
	}
	if s.InboundNext() != 6 {
		t.Fatalf("inbound next=%d, want 6", s.InboundNext())
	}
}

func TestDrainRespectsLimit(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustRecover(t, e, impl.Snapshot{
		SessionID:    "s",
		Gen:          1,
		InboundNext:  3,
		OutboundNext: 1,
		Gaps: []impl.GapEntry{
			{Seq: 3, Payload: []byte("c")},
			{Seq: 4, Payload: []byte("d")},
			{Seq: 5, Payload: []byte("e")},
		},
	})
	out, err := s.DrainGaps(2)
	if err != nil {
		t.Fatalf("DrainGaps(2) failed: %v", err)
	}
	requireSeqs(t, out, 3, 4)
	if s.InboundNext() != 5 {
		t.Fatalf("inbound next=%d, want 5", s.InboundNext())
	}
	if q := s.GapQueue(); q.Len() != 1 || q.Seqs()[0] != 5 {
		t.Fatalf("gap after limited drain: len=%d seqs=%v", q.Len(), q.Seqs())
	}
	out, err = s.DrainGaps(10)
	if err != nil {
		t.Fatalf("DrainGaps(10) failed: %v", err)
	}
	requireSeqs(t, out, 5)
	out, err = s.DrainGaps(0)
	if err != nil || len(out) != 0 {
		t.Fatalf("DrainGaps(0) on empty: out=%v err=%v", seqsOf(out), err)
	}
	if st := e.Stats(); st.Delivered != 3 || st.GapsQueued != 0 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestDrainEmptyNoop(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	out, err := s.DrainGaps(0)
	if err != nil || len(out) != 0 {
		t.Fatalf("DrainGaps on empty: out=%v err=%v", seqsOf(out), err)
	}
	q := s.GapQueue()
	if q.Len() != 0 {
		t.Fatalf("gap len=%d", q.Len())
	}
	if _, ok := q.Peek(); ok {
		t.Fatal("empty queue returned an entry")
	}
	if got := q.Seqs(); len(got) != 0 {
		t.Fatalf("empty queue seqs=%v", got)
	}
}

func TestOutboundMonotonicAllocation(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	for want := uint64(1); want <= 3; want++ {
		if got := mustNext(t, s); got != want {
			t.Fatalf("NextOutbound=%d, want %d", got, want)
		}
	}
	if s.OutboundNext() != 4 || s.PendingOutbound() != 3 {
		t.Fatalf("out=%d pending=%d", s.OutboundNext(), s.PendingOutbound())
	}
	snap := s.Snapshot()
	if snap.SessionID != "s" || snap.Gen != 1 || snap.OutboundNext != 4 || snap.AckedOutbound != 0 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}

func TestOutboundQuotaExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPendingOutbound = 2
	e := newTestEngine(t, cfg)
	s := mustSession(t, e, "s", 1)
	if mustNext(t, s) != 1 || mustNext(t, s) != 2 {
		t.Fatal("unexpected first allocations")
	}
	if _, err := s.NextOutbound(); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("expected ErrQuotaExhausted, got %v", err)
	}
	if s.PendingOutbound() != 2 {
		t.Fatalf("pending=%d, want 2", s.PendingOutbound())
	}
	if err := s.AckOutbound(1); err != nil {
		t.Fatalf("AckOutbound(1) failed: %v", err)
	}
	if s.PendingOutbound() != 1 {
		t.Fatalf("pending=%d after ack", s.PendingOutbound())
	}
	if got := mustNext(t, s); got != 3 {
		t.Fatalf("NextOutbound=%d, want 3", got)
	}
	if _, err := s.NextOutbound(); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("expected second ErrQuotaExhausted, got %v", err)
	}
}

func TestAckFifoOrdering(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	mustNext(t, s)
	mustNext(t, s)
	if err := s.AckOutbound(2); !errors.Is(err, impl.ErrAckOutOfOrder) {
		t.Fatalf("expected ErrAckOutOfOrder, got %v", err)
	}
	if err := s.AckOutbound(1); err != nil {
		t.Fatalf("AckOutbound(1) failed: %v", err)
	}
	if err := s.AckOutbound(2); err != nil {
		t.Fatalf("AckOutbound(2) failed: %v", err)
	}
	if s.PendingOutbound() != 0 {
		t.Fatalf("pending=%d, want 0", s.PendingOutbound())
	}
	if snap := s.Snapshot(); snap.AckedOutbound != 2 || snap.OutboundNext != 3 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
}

func TestAckDuplicateAndUnknown(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	mustNext(t, s)
	if err := s.AckOutbound(1); err != nil {
		t.Fatalf("AckOutbound(1) failed: %v", err)
	}
	if err := s.AckOutbound(1); !errors.Is(err, impl.ErrDuplicateAck) {
		t.Fatalf("duplicate ack: expected ErrDuplicateAck, got %v", err)
	}
	if err := s.AckOutbound(0); !errors.Is(err, impl.ErrInvalidAck) {
		t.Fatalf("zero ack: expected ErrInvalidAck, got %v", err)
	}
	if err := s.AckOutbound(2); !errors.Is(err, impl.ErrInvalidAck) {
		t.Fatalf("unallocated ack: expected ErrInvalidAck, got %v", err)
	}
	if s.PendingOutbound() != 0 {
		t.Fatalf("pending=%d, want 0", s.PendingOutbound())
	}
}

func TestRetireSessionBlocksTraffic(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	if err := e.Retire("s"); err != nil {
		t.Fatalf("Retire failed: %v", err)
	}
	if st := e.Stats(); st.Active != 0 || st.Sessions != 1 {
		t.Fatalf("unexpected stats after retire: %+v", st)
	}
	if _, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 1}); !errors.Is(err, impl.ErrSessionRetired) {
		t.Fatalf("accept on retired session: expected ErrSessionRetired, got %v", err)
	}
	if _, err := s.NextOutbound(); !errors.Is(err, impl.ErrSessionRetired) {
		t.Fatalf("outbound on retired session: expected ErrSessionRetired, got %v", err)
	}
	if _, err := s.DrainGaps(0); !errors.Is(err, impl.ErrSessionRetired) {
		t.Fatalf("drain on retired session: expected ErrSessionRetired, got %v", err)
	}
	if err := s.AckOutbound(1); !errors.Is(err, impl.ErrSessionRetired) {
		t.Fatalf("ack on retired session: expected ErrSessionRetired, got %v", err)
	}
	if err := e.Retire("s"); !errors.Is(err, impl.ErrSessionRetired) {
		t.Fatalf("second retire: expected ErrSessionRetired, got %v", err)
	}
}

func TestRetireUnknownSession(t *testing.T) {
	e := newTestEngine(t, testConfig())
	if err := e.Retire("ghost"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("expected ErrSessionUnknown, got %v", err)
	}
	if _, err := e.Session("ghost"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("expected ErrSessionUnknown, got %v", err)
	}
}

func TestStaleGenerationReuseAfterRetire(t *testing.T) {
	e := newTestEngine(t, testConfig())
	mustSession(t, e, "s", 1)
	if err := e.Retire("s"); err != nil {
		t.Fatalf("Retire(gen 1) failed: %v", err)
	}
	if _, err := e.OpenSession("s", 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("reuse retired generation: expected ErrStaleGeneration, got %v", err)
	}
	mustSession(t, e, "s", 2)
	if err := e.Retire("s"); err != nil {
		t.Fatalf("Retire(gen 2) failed: %v", err)
	}
	if _, err := e.OpenSession("s", 2); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("reuse gen 2: expected ErrStaleGeneration, got %v", err)
	}
	if _, err := e.OpenSession("s", 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("regress to gen 1: expected ErrStaleGeneration, got %v", err)
	}
	mustSession(t, e, "s", 3)
	if st := e.Stats(); st.Sessions != 1 || st.Active != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestTakeoverFencesPreviousGeneration(t *testing.T) {
	e := newTestEngine(t, testConfig())
	old := mustSession(t, e, "s", 1)
	mustAccept(t, old, 1, 1, []byte("a"))
	mustAccept(t, old, 1, 2, []byte("b"))
	mustNext(t, old)
	mustNext(t, old)
	if err := old.AckOutbound(1); err != nil {
		t.Fatalf("AckOutbound(1) failed: %v", err)
	}
	cur := mustRecover(t, e, impl.Snapshot{
		SessionID:     "s",
		Gen:           2,
		InboundNext:   3,
		OutboundNext:  3,
		AckedOutbound: 1,
	})
	if cur.Generation() != 2 {
		t.Fatalf("recovered generation=%d, want 2", cur.Generation())
	}
	if _, err := old.AcceptInbound(impl.Frame{Gen: 1, Seq: 3}); !errors.Is(err, impl.ErrSessionRetired) {
		t.Fatalf("old pointer accept: expected ErrSessionRetired, got %v", err)
	}
	if _, err := old.NextOutbound(); !errors.Is(err, impl.ErrSessionRetired) {
		t.Fatalf("old pointer outbound: expected ErrSessionRetired, got %v", err)
	}
	requireSeqs(t, mustAccept(t, cur, 2, 3, []byte("c")), 3)
	if st := e.Stats(); st.Sessions != 1 || st.Active != 1 || st.Snapshots != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestRecoverRejectsStaleSnapshot(t *testing.T) {
	e := newTestEngine(t, testConfig())
	s := mustSession(t, e, "s", 1)
	mustAccept(t, s, 1, 1, []byte("a"))
	if _, err := e.Recover(impl.Snapshot{
		SessionID:    "s",
		Gen:          1,
		InboundNext:  2,
		OutboundNext: 1,
	}); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("expected ErrStaleGeneration, got %v", err)
	}
	cur, err := e.Session("s")
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if cur.Generation() != 1 || cur.InboundNext() != 2 {
		t.Fatalf("state changed after stale snapshot: gen=%d in=%d", cur.Generation(), cur.InboundNext())
	}
	if st := e.Stats(); st.Snapshots != 0 || st.Active != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestRecoverRequiresNextGeneration(t *testing.T) {
	e := newTestEngine(t, testConfig())
	mustSession(t, e, "s", 1)
	if _, err := e.Recover(impl.Snapshot{SessionID: "s", Gen: 3, InboundNext: 1, OutboundNext: 1}); !errors.Is(err, impl.ErrGenerationGap) {
		t.Fatalf("skip generation: expected ErrGenerationGap, got %v", err)
	}
	cur := mustRecover(t, e, impl.Snapshot{SessionID: "s", Gen: 2, InboundNext: 1, OutboundNext: 1})
	if cur.Generation() != 2 {
		t.Fatalf("generation=%d, want 2", cur.Generation())
	}
	if _, err := e.Recover(impl.Snapshot{SessionID: "s", Gen: 4, InboundNext: 1, OutboundNext: 1}); !errors.Is(err, impl.ErrGenerationGap) {
		t.Fatalf("second gap: expected ErrGenerationGap, got %v", err)
	}
	if st := e.Stats(); st.Snapshots != 1 {
		t.Fatalf("snapshots=%d, want 1", st.Snapshots)
	}
}

func TestRecoverInvalidSnapshotAtomicRollback(t *testing.T) {
	e := newTestEngine(t, testConfig())
	old := mustSession(t, e, "s", 1)
	mustAccept(t, old, 1, 1, []byte("a"))
	mustAccept(t, old, 1, 2, []byte("b"))
	mustNext(t, old)
	if _, err := e.Recover(impl.Snapshot{
		SessionID:    "s",
		Gen:          2,
		InboundNext:  3,
		OutboundNext: 2,
		Gaps: []impl.GapEntry{
			{Seq: 5, Payload: []byte("e")},
			{Seq: 5, Payload: []byte("duplicate")},
		},
	}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("expected ErrInvalidSnapshot, got %v", err)
	}
	cur, err := e.Session("s")
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if cur != old {
		t.Fatal("failed recovery replaced the active session")
	}
	if cur.Generation() != 1 || cur.InboundNext() != 3 {
		t.Fatalf("state changed: gen=%d in=%d", cur.Generation(), cur.InboundNext())
	}
	requireSeqs(t, mustAccept(t, cur, 1, 3, []byte("c")), 3)
	if got := mustNext(t, cur); got != 2 {
		t.Fatalf("outbound after rollback=%d, want 2", got)
	}
	if st := e.Stats(); st.Snapshots != 0 || st.Active != 1 || st.Delivered != 3 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestRecoverCapacitySnapshotAtomicRollback(t *testing.T) {
	cfg := testConfig()
	cfg.MaxGapEntries = 2
	e := newTestEngine(t, cfg)
	old := mustSession(t, e, "s", 1)
	mustAccept(t, old, 1, 1, []byte("a"))
	if _, err := e.Recover(impl.Snapshot{
		SessionID:    "s",
		Gen:          2,
		InboundNext:  2,
		OutboundNext: 1,
		Gaps: []impl.GapEntry{
			{Seq: 4, Payload: []byte("d")},
			{Seq: 5, Payload: []byte("e")},
			{Seq: 6, Payload: []byte("f")},
		},
	}); !errors.Is(err, impl.ErrGapCapacity) {
		t.Fatalf("expected ErrGapCapacity, got %v", err)
	}
	cur, err := e.Session("s")
	if err != nil {
		t.Fatalf("Session failed: %v", err)
	}
	if cur != old || cur.Generation() != 1 || cur.InboundNext() != 2 {
		t.Fatalf("state changed after capacity rollback: gen=%d in=%d", cur.Generation(), cur.InboundNext())
	}
	requireSeqs(t, mustAccept(t, cur, 1, 2, []byte("b")), 2)
	if st := e.Stats(); st.Snapshots != 0 || st.GapsQueued != 0 || st.Active != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestRecoverRestoresGapStateAndFencingTrap(t *testing.T) {
	cfg := testConfig()
	cfg.MaxGapEntries = 8
	cfg.MaxPendingOutbound = 4
	e := newTestEngine(t, cfg)
	old := mustSession(t, e, "s", 1)
	mustAccept(t, old, 1, 1, []byte("a"))
	mustAccept(t, old, 1, 2, []byte("b"))
	mustNext(t, old)
	mustNext(t, old)
	mustNext(t, old)
	if err := old.AckOutbound(1); err != nil {
		t.Fatalf("AckOutbound(1) failed: %v", err)
	}
	if err := old.AckOutbound(2); err != nil {
		t.Fatalf("AckOutbound(2) failed: %v", err)
	}
	s := mustRecover(t, e, impl.Snapshot{
		SessionID:     "s",
		Gen:           2,
		InboundNext:   3,
		OutboundNext:  5,
		AckedOutbound: 2,
		Gaps: []impl.GapEntry{
			{Seq: 5, Payload: []byte("e")},
		},
	})
	if s.Generation() != 2 {
		t.Fatalf("generation=%d, want 2", s.Generation())
	}
	if _, err := old.AcceptInbound(impl.Frame{Gen: 1, Seq: 3}); !errors.Is(err, impl.ErrSessionRetired) {
		t.Fatalf("old session still accepts: %v", err)
	}
	if _, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: 4}); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("stale generation filled a gap: %v", err)
	}
	requireSeqs(t, mustAccept(t, s, 2, 3, []byte("c")), 3)
	if q := s.GapQueue(); q.Len() != 1 || q.Seqs()[0] != 5 {
		t.Fatalf("restored gap lost: len=%d seqs=%v", q.Len(), q.Seqs())
	}
	requireSeqs(t, mustAccept(t, s, 2, 4, []byte("d")), 4, 5)
	if s.InboundNext() != 6 || s.GapQueue().Len() != 0 {
		t.Fatalf("gap continuity broken: in=%d gaps=%d", s.InboundNext(), s.GapQueue().Len())
	}
	if got := mustNext(t, s); got != 5 {
		t.Fatalf("restored outbound=%d, want 5", got)
	}
	if got := mustNext(t, s); got != 6 {
		t.Fatalf("second restored outbound=%d, want 6", got)
	}
	if _, err := s.NextOutbound(); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("restored quota not enforced: %v", err)
	}
	if err := s.AckOutbound(5); !errors.Is(err, impl.ErrAckOutOfOrder) {
		t.Fatalf("restored ack frontier not enforced: %v", err)
	}
	if err := s.AckOutbound(3); err != nil {
		t.Fatalf("AckOutbound(3) failed: %v", err)
	}
	if err := s.AckOutbound(2); !errors.Is(err, impl.ErrDuplicateAck) {
		t.Fatalf("ack below frontier: expected ErrDuplicateAck, got %v", err)
	}
	if st := e.Stats(); st.Snapshots != 1 || st.Active != 1 || st.Delivered != 5 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestConcurrentInbound64Consistency(t *testing.T) {
	cfg := testConfig()
	cfg.MaxGapEntries = 64
	cfg.MaxGapSpan = 64
	cfg.ReplayWindow = 16
	e := newTestEngine(t, cfg)
	s := mustSession(t, e, "s", 1)

	type result struct {
		out []impl.Delivery
		err error
	}
	ch := make(chan result, 64)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		seq := uint64(i + 1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := s.AcceptInbound(impl.Frame{Gen: 1, Seq: seq, Payload: []byte{byte(seq)}})
			ch <- result{out: out, err: err}
		}()
	}
	wg.Wait()
	close(ch)

	counts := make(map[uint64]int)
	for res := range ch {
		if res.err != nil {
			t.Fatalf("concurrent accept seq failed: %v", res.err)
		}
		for _, d := range res.out {
			if d.Gen != 1 {
				t.Fatalf("delivery generation=%d", d.Gen)
			}
			counts[d.Seq]++
		}
	}
	rest, err := s.DrainGaps(0)
	if err != nil {
		t.Fatalf("final drain failed: %v", err)
	}
	for _, d := range rest {
		if d.Gen != 1 {
			t.Fatalf("delivery generation=%d", d.Gen)
		}
		counts[d.Seq]++
	}
	if len(counts) != 64 {
		t.Fatalf("delivered %d distinct sequences, want 64", len(counts))
	}
	for seq := uint64(1); seq <= 64; seq++ {
		if counts[seq] != 1 {
			t.Fatalf("seq %d delivered %d times", seq, counts[seq])
		}
	}
	if s.InboundNext() != 65 {
		t.Fatalf("inbound next=%d, want 65", s.InboundNext())
	}
	if q := s.GapQueue(); q.Len() != 0 {
		t.Fatalf("gap len=%d, want 0", q.Len())
	}
	if st := e.Stats(); st.Delivered != 64 || st.Rejected != 0 || st.GapsQueued != 0 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestConcurrentOutbound128Consistency(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPendingOutbound = 128
	e := newTestEngine(t, cfg)
	s := mustSession(t, e, "s", 1)

	type result struct {
		seq uint64
		err error
	}
	ch := make(chan result, 128)
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seq, err := s.NextOutbound()
			ch <- result{seq: seq, err: err}
		}()
	}
	wg.Wait()
	close(ch)

	seen := make(map[uint64]bool, 128)
	for res := range ch {
		if res.err != nil {
			t.Fatalf("concurrent outbound failed: %v", res.err)
		}
		seen[res.seq] = true
	}
	if len(seen) != 128 {
		t.Fatalf("allocated %d distinct sequences, want 128", len(seen))
	}
	for seq := uint64(1); seq <= 128; seq++ {
		if !seen[seq] {
			t.Fatalf("sequence %d was not allocated", seq)
		}
	}
	if s.PendingOutbound() != 128 {
		t.Fatalf("pending=%d, want 128", s.PendingOutbound())
	}
	if _, err := s.NextOutbound(); !errors.Is(err, impl.ErrQuotaExhausted) {
		t.Fatalf("expected ErrQuotaExhausted, got %v", err)
	}
	for seq := uint64(1); seq <= 128; seq++ {
		if err := s.AckOutbound(seq); err != nil {
			t.Fatalf("AckOutbound(%d) failed: %v", seq, err)
		}
	}
	if s.PendingOutbound() != 0 {
		t.Fatalf("pending=%d after all acks", s.PendingOutbound())
	}
	if got := mustNext(t, s); got != 129 {
		t.Fatalf("next after acks=%d, want 129", got)
	}
}
