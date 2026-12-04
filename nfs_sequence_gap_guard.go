package task

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
)

var (
	// ErrBadSlot reports a slot number outside the configured slot range, or a
	// non-positive slot count.
	ErrBadSlot = errors.New("slot number or slot count is out of range")
	// ErrGap reports a sequence number ahead of the one the slot expects.
	ErrGap = errors.New("sequence number skips ahead of the expected value")
	// ErrStaleSequence reports a sequence older than expected whose result is no
	// longer held for replay.
	ErrStaleSequence = errors.New("sequence is older than expected and not held for replay")
	// ErrSlotBusy reports an advance against a slot still occupied by an
	// unfinished request.
	ErrSlotBusy = errors.New("slot is occupied by an unfinished request")
	// ErrSessionClosed reports an operation on a session that has been
	// destroyed.
	ErrSessionClosed = errors.New("session is closed")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid sequence guard snapshot")
)

// Verdict is the outcome of classifying one sequence number against a slot.
type Verdict string

// Verdict values reported by Classify.
const (
	Advance Verdict = "advance"
	Replay  Verdict = "replay"
	Gap     Verdict = "gap"
)

// SlotState is the occupancy state of one slot.
type SlotState string

// Slot states reported by SlotState.
const (
	Idle SlotState = "idle"
	Busy SlotState = "busy"
	Done SlotState = "done"
)

// Stats summarizes the work a guard has performed.
type Stats struct {
	Slots          int
	Advances       int
	Replays        int
	Gaps           int
	StaleSequences int
	Resets         int
	Destroyed      int
}

// Snapshot is a value copy of every slot the guard owns. It is meant to be
// produced by Snapshot and consumed by Restore; callers cannot change guard
// state through it.
type Snapshot struct {
	SlotCount       int
	Expects         []uint32
	Completed       []uint32
	CompletedFrames []int64
	States          []SlotState
	ReplayCache     map[int][]uint32
	Destroyed       bool
}

// slotState holds the lock-protected state of a single slot.
type slotState struct {
	mu        sync.Mutex
	expect    uint32
	completed uint32
	frame     int64
	state     SlotState
	cache     map[uint32]struct{}
}

func newSlotState() *slotState {
	return &slotState{
		expect: 1,
		state:  Idle,
		cache:  make(map[uint32]struct{}),
	}
}

// resetLocked restores the slot to its initial state. The caller must hold
// s.mu.
func (s *slotState) resetLocked() {
	s.expect = 1
	s.completed = 0
	s.frame = 0
	s.state = Idle
	s.cache = make(map[uint32]struct{})
}

func (s *slotState) inReplayCache(seq uint32) bool {
	_, ok := s.cache[seq]
	return ok
}

// NfsSequenceGapGuard tracks the expected sequence of every slot of one
// session, decides whether an incoming sequence is an advance, a replay or a
// gap, and keeps a replay cache of completed sequences.
type NfsSequenceGapGuard struct {
	slotCount int
	slots     []*slotState

	// lifeMu coordinates session lifecycle (destroy and snapshot restore)
	// with per-slot operations. Every operation takes lifeMu.RLock for its
	// whole duration; destroy/restore take lifeMu.Lock. Lock ordering is
	// always lifeMu -> slotState.mu.
	lifeMu    sync.RWMutex
	destroyed bool

	// frameSeq is the monotonic completion frame high-water mark.
	frameSeq atomic.Int64

	advances       atomic.Int64
	replays        atomic.Int64
	gaps           atomic.Int64
	staleSequences atomic.Int64
	resets         atomic.Int64
	destroyCount   atomic.Int64
}

// NewNfsSequenceGapGuard creates a guard with slotCount slots.
func NewNfsSequenceGapGuard(slotCount int) (*NfsSequenceGapGuard, error) {
	if slotCount <= 0 {
		return nil, ErrBadSlot
	}
	g := &NfsSequenceGapGuard{
		slotCount: slotCount,
		slots:     make([]*slotState, slotCount),
	}
	for i := range g.slots {
		g.slots[i] = newSlotState()
	}
	return g, nil
}

func (g *NfsSequenceGapGuard) checkSlot(slot int) error {
	if slot < 0 || slot >= g.slotCount {
		return ErrBadSlot
	}
	return nil
}

// lockSlot validates the slot, takes the lifecycle read lock and the slot
// mutex. The returned release must be called once the operation is finished.
func (g *NfsSequenceGapGuard) lockSlot(slot int) (*slotState, func(), error) {
	if err := g.checkSlot(slot); err != nil {
		return nil, nil, err
	}
	g.lifeMu.RLock()
	if g.destroyed {
		g.lifeMu.RUnlock()
		return nil, nil, ErrSessionClosed
	}
	s := g.slots[slot]
	s.mu.Lock()
	return s, func() {
		s.mu.Unlock()
		g.lifeMu.RUnlock()
	}, nil
}

// classifyLocked decides the verdict for seq against a locked slot using the
// fixed branch order: occupancy gate, exact expectation, replay-cache hit,
// stale (behind and uncached), then gap (ahead). It never mutates state.
func classifyLocked(s *slotState, seq uint32) (Verdict, error) {
	if s.state == Busy {
		return "", ErrSlotBusy
	}
	if seq == s.expect {
		return Advance, nil
	}
	if s.inReplayCache(seq) {
		return Replay, nil
	}
	if seq < s.expect {
		return "", ErrStaleSequence
	}
	return Gap, nil
}

// Expect reports the sequence number the slot will accept next.
func (g *NfsSequenceGapGuard) Expect(slot int) (uint32, error) {
	s, release, err := g.lockSlot(slot)
	if err != nil {
		return 0, err
	}
	defer release()
	return s.expect, nil
}

// Advance accepts a sequence that equals the expected value of the slot.
func (g *NfsSequenceGapGuard) Advance(slot int, seq uint32) error {
	s, release, err := g.lockSlot(slot)
	if err != nil {
		return err
	}
	defer release()

	verdict, decisionErr := classifyLocked(s, seq)
	if decisionErr != nil {
		if errors.Is(decisionErr, ErrStaleSequence) {
			g.staleSequences.Add(1)
		}
		return decisionErr
	}

	switch verdict {
	case Advance:
		s.state = Done
		s.completed = seq
		s.expect = seq + 1
		s.frame = g.frameSeq.Add(1)
		s.cache[seq] = struct{}{}
		g.advances.Add(1)
		return nil
	case Replay:
		g.replays.Add(1)
		return nil
	case Gap:
		g.gaps.Add(1)
		return ErrGap
	default:
		return ErrInvalidSnapshot
	}
}

// Classify reports whether the sequence would advance, replay or leave a gap
// without changing any state.
func (g *NfsSequenceGapGuard) Classify(slot int, seq uint32) (Verdict, error) {
	s, release, err := g.lockSlot(slot)
	if err != nil {
		return "", err
	}
	defer release()
	return classifyLocked(s, seq)
}

// Replay reports a completed sequence from the replay cache.
func (g *NfsSequenceGapGuard) Replay(slot int, seq uint32) error {
	s, release, err := g.lockSlot(slot)
	if err != nil {
		return err
	}
	defer release()
	if s.inReplayCache(seq) {
		g.replays.Add(1)
		return nil
	}
	g.staleSequences.Add(1)
	return ErrStaleSequence
}

// LastCompleted reports the last completed sequence of the slot and whether
// the slot has completed at least once.
func (g *NfsSequenceGapGuard) LastCompleted(slot int) (uint32, bool) {
	if err := g.checkSlot(slot); err != nil {
		return 0, false
	}
	g.lifeMu.RLock()
	defer g.lifeMu.RUnlock()
	if g.destroyed {
		return 0, false
	}
	s := g.slots[slot]
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completed == 0 {
		return 0, false
	}
	return s.completed, true
}

// SlotState reports the occupancy state of the slot.
func (g *NfsSequenceGapGuard) SlotState(slot int) (SlotState, error) {
	s, release, err := g.lockSlot(slot)
	if err != nil {
		return "", err
	}
	defer release()
	return s.state, nil
}

// ResetSlot returns the slot to its initial state.
func (g *NfsSequenceGapGuard) ResetSlot(slot int) error {
	s, release, err := g.lockSlot(slot)
	if err != nil {
		return err
	}
	defer release()
	s.resetLocked()
	g.resets.Add(1)
	return nil
}

// DestroySession clears every slot and closes the session. It is idempotent.
func (g *NfsSequenceGapGuard) DestroySession() error {
	g.lifeMu.Lock()
	defer g.lifeMu.Unlock()
	if g.destroyed {
		return nil
	}
	g.destroyed = true
	for _, s := range g.slots {
		s.mu.Lock()
		s.resetLocked()
		s.mu.Unlock()
	}
	g.destroyCount.Add(1)
	return nil
}

// Snapshot returns a deep copy of the guard state.
func (g *NfsSequenceGapGuard) Snapshot() (Snapshot, error) {
	g.lifeMu.RLock()
	defer g.lifeMu.RUnlock()
	if g.destroyed {
		return Snapshot{}, ErrSessionClosed
	}

	count := g.slotCount
	snap := Snapshot{
		SlotCount:       count,
		Expects:         make([]uint32, count),
		Completed:       make([]uint32, count),
		CompletedFrames: make([]int64, count),
		States:          make([]SlotState, count),
		ReplayCache:     make(map[int][]uint32, count),
		Destroyed:       false,
	}
	for i, s := range g.slots {
		s.mu.Lock()
		snap.Expects[i] = s.expect
		snap.Completed[i] = s.completed
		snap.CompletedFrames[i] = s.frame
		snap.States[i] = s.state
		cached := make([]uint32, 0, len(s.cache))
		for seq := range s.cache {
			cached = append(cached, seq)
		}
		slices.Sort(cached)
		snap.ReplayCache[i] = cached
		s.mu.Unlock()
	}
	return snap, nil
}

// validateSnapshot ensures the snapshot carries a complete field set for the
// guard's fixed slot count.
func validateSnapshot(snap Snapshot, slotCount int) error {
	if snap.SlotCount != slotCount {
		return ErrInvalidSnapshot
	}
	if len(snap.Expects) != slotCount ||
		len(snap.Completed) != slotCount ||
		len(snap.CompletedFrames) != slotCount ||
		len(snap.States) != slotCount ||
		snap.ReplayCache == nil {
		return ErrInvalidSnapshot
	}
	return nil
}

// Restore replaces the guard state with a snapshot. A snapshot carrying the
// destroyed marker restores a closed session; restoring into an already
// destroyed session is rejected so a closed session can never be revived.
func (g *NfsSequenceGapGuard) Restore(snap Snapshot) error {
	g.lifeMu.Lock()
	defer g.lifeMu.Unlock()
	if g.destroyed {
		return ErrSessionClosed
	}
	if err := validateSnapshot(snap, g.slotCount); err != nil {
		return err
	}

	var maxFrame int64
	for i, s := range g.slots {
		s.mu.Lock()
		s.expect = snap.Expects[i]
		s.completed = snap.Completed[i]
		s.frame = snap.CompletedFrames[i]
		s.state = snap.States[i]
		cache := make(map[uint32]struct{}, len(snap.ReplayCache[i]))
		for _, seq := range snap.ReplayCache[i] {
			cache[seq] = struct{}{}
		}
		s.cache = cache
		if snap.CompletedFrames[i] > maxFrame {
			maxFrame = snap.CompletedFrames[i]
		}
		s.mu.Unlock()
	}
	g.frameSeq.Store(maxFrame)
	g.destroyed = snap.Destroyed
	return nil
}

// Stats returns the counters of the guard. Calling it never changes them.
func (g *NfsSequenceGapGuard) Stats() Stats {
	return Stats{
		Slots:          g.slotCount,
		Advances:       int(g.advances.Load()),
		Replays:        int(g.replays.Load()),
		Gaps:           int(g.gaps.Load()),
		StaleSequences: int(g.staleSequences.Load()),
		Resets:         int(g.resets.Load()),
		Destroyed:      int(g.destroyCount.Load()),
	}
}
