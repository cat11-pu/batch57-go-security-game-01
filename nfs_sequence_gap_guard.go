package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// NfsSequenceGapGuard tracks the expected sequence of every slot of one
// session, decides whether an incoming sequence is an advance, a replay or a
// gap, and keeps a replay cache of completed sequences.
type NfsSequenceGapGuard struct {
	slotCount int
}

// NewNfsSequenceGapGuard creates a guard with slotCount slots.
func NewNfsSequenceGapGuard(slotCount int) (*NfsSequenceGapGuard, error) {
	return &NfsSequenceGapGuard{slotCount: slotCount}, errNotImplemented
}

// Expect reports the sequence number the slot will accept next.
func (g *NfsSequenceGapGuard) Expect(slot int) (uint32, error) {
	return 0, errNotImplemented
}

// Advance accepts a sequence that equals the expected value of the slot.
func (g *NfsSequenceGapGuard) Advance(slot int, seq uint32) error {
	return errNotImplemented
}

// Classify reports whether the sequence would advance, replay or leave a gap
// without changing any state.
func (g *NfsSequenceGapGuard) Classify(slot int, seq uint32) (Verdict, error) {
	return "", errNotImplemented
}

// Replay reports a completed sequence from the replay cache.
func (g *NfsSequenceGapGuard) Replay(slot int, seq uint32) error {
	return errNotImplemented
}

// LastCompleted reports the last completed sequence of the slot and whether the
// slot has completed at least once.
func (g *NfsSequenceGapGuard) LastCompleted(slot int) (uint32, bool) {
	return 0, false
}

// SlotState reports the occupancy state of the slot.
func (g *NfsSequenceGapGuard) SlotState(slot int) (SlotState, error) {
	return "", errNotImplemented
}

// ResetSlot returns the slot to its initial state.
func (g *NfsSequenceGapGuard) ResetSlot(slot int) error {
	return errNotImplemented
}

// DestroySession clears every slot and closes the session.
func (g *NfsSequenceGapGuard) DestroySession() error {
	return errNotImplemented
}

// Snapshot returns a copy of the guard state.
func (g *NfsSequenceGapGuard) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the guard state with a snapshot.
func (g *NfsSequenceGapGuard) Restore(snap Snapshot) error {
	return errNotImplemented
}

// Stats returns the counters of the guard.
func (g *NfsSequenceGapGuard) Stats() Stats {
	return Stats{}
}
