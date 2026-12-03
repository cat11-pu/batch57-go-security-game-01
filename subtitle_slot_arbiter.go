// Package task models a subtitle slot arbiter. Every display slot carries at
// most one cue per frame, a higher priority cue may only take a slot after the
// current occupant has reached the configured minimum readable frame count, and
// a snapshot keeps occupancy, shown frames and outstanding budget so a resumed
// frame matches the interrupted one.
package task

import (
	"errors"
	"sync"
)

var (
	errNotImplemented = errors.New("not implemented")

	// ErrInvalidWindow reports an illegal slot size or an illegal readable
	// frame budget.
	ErrInvalidWindow = errors.New("SSA_INVALID_WINDOW")
	// ErrSlotConflict reports a repeated registration of the same slot id.
	ErrSlotConflict = errors.New("SSA_SLOT_CONFLICT")
	// ErrSlotNotFound reports an operation on a slot that was never added.
	ErrSlotNotFound = errors.New("SSA_SLOT_NOT_FOUND")
	// ErrCueDuplicate reports a repeated submission of the same cue id.
	ErrCueDuplicate = errors.New("SSA_CUE_DUPLICATE")
	// ErrCueNotFound reports an unknown cue, or a cue that is not the current
	// occupant of the addressed slot.
	ErrCueNotFound = errors.New("SSA_CUE_NOT_FOUND")
	// ErrBudgetExhausted reports a submission that exceeds the number of cues
	// the arbiter can hold at once.
	ErrBudgetExhausted = errors.New("SSA_BUDGET_EXHAUSTED")
	// ErrForcedProtected reports a preemption attempt against a forced cue.
	ErrForcedProtected = errors.New("SSA_FORCED_PROTECTED")
	// ErrInvalidSnapshot reports a snapshot that cannot be restored.
	ErrInvalidSnapshot = errors.New("SSA_INVALID_SNAPSHOT")
)

// Configuration defaults and cue states.
const (
	// DefaultMinReadTicks is used when Config.MinReadTicks is not positive.
	DefaultMinReadTicks = 2
	// DefaultMaxPerFrame is used when Config.MaxPerFrame is not positive.
	DefaultMaxPerFrame = 1
	// DefaultWindowTicks is used when Config.WindowTicks is not positive.
	DefaultWindowTicks = 8
	// DefaultMaxCues is used when Config.MaxCues is not positive.
	DefaultMaxCues = 64

	StatePending  = "pending"
	StateShowing  = "showing"
	StateDeferred = "deferred"
	StateDone     = "done"

	snapshotVersion = 1
)

// Config carries the readable budget policy of one arbiter.
type Config struct {
	// MinReadTicks is the number of frames a cue must already have shown
	// before a higher priority cue may take its slot.
	MinReadTicks int
	// MaxPerFrame is the total number of cues displayed in one frame across
	// every slot.
	MaxPerFrame int
	// WindowTicks is the number of frames, counted from the arrival frame, in
	// which a cue may still be displayed.
	WindowTicks int
	// MaxCues is the number of not yet finished cues the arbiter holds.
	MaxCues int
}

// Cue is one subtitle submission.
type Cue struct {
	ID       string
	SlotID   string
	Priority int
	Forced   bool
	Length   int
	Arrival  int
}

// CueView is the outward view of one cue's readable budget account.
type CueView struct {
	ID        string
	SlotID    string
	Priority  int
	Forced    bool
	Arrival   int
	Length    int
	Shown     int
	Remaining int
	Unfilled  int
	State     string
}

// Display is one cue shown in one slot on one frame.
type Display struct {
	Tick     int
	SlotID   string
	CueID    string
	Priority int
	Forced   bool
	Shown    int
}

type slotState struct {
	id       string
	rows     int
	cols     int
	occupant string
}

type cueState struct {
	cue      Cue
	shown    int
	unfilled int
	state    string
	seq      int
}

func (c *cueState) remaining() int {
	r := c.cue.Length - c.shown - c.unfilled
	if r < 0 {
		return 0
	}
	return r
}

func (c *cueState) windowEnd(cfg Config) int {
	return c.cue.Arrival + cfg.WindowTicks - 1
}

// SubtitleSlotArbiter schedules cues onto display slots.
type SubtitleSlotArbiter struct {
	cfg      Config
	mu       sync.Mutex
	slots    map[string]*slotState
	cues     map[string]*cueState
	lastTick int
	seq      int
}

// NewSubtitleSlotArbiter builds an arbiter with the given policy.
func NewSubtitleSlotArbiter(cfg Config) *SubtitleSlotArbiter {
	return &SubtitleSlotArbiter{cfg: cfg}
}

// AddSlot registers one display slot.
func (a *SubtitleSlotArbiter) AddSlot(id string, rows, cols int) error {
	return errNotImplemented
}

// Submit registers one cue for a later frame.
func (a *SubtitleSlotArbiter) Submit(cue Cue) error {
	return errNotImplemented
}

// Advance moves to the given frame and returns the cues displayed on it.
func (a *SubtitleSlotArbiter) Advance(tick int) ([]Display, error) {
	return nil, errNotImplemented
}

// Preempt asks for the addressed slot to be handed to the given cue.
func (a *SubtitleSlotArbiter) Preempt(slotID, cueID string) error {
	return errNotImplemented
}

// Release frees the slot when the given cue is its current occupant.
func (a *SubtitleSlotArbiter) Release(slotID, cueID string) error {
	return errNotImplemented
}

// Remaining reports the readable frames still owed to the cue.
func (a *SubtitleSlotArbiter) Remaining(cueID string) (int, bool) {
	return 0, false
}

// Occupant reports the cue currently holding the slot.
func (a *SubtitleSlotArbiter) Occupant(slotID string) (string, bool) {
	return "", false
}

// SetPriority changes the priority of a registered cue.
func (a *SubtitleSlotArbiter) SetPriority(cueID string, p int) error {
	return errNotImplemented
}

// Pending reports the cues that still carry an outstanding budget account.
func (a *SubtitleSlotArbiter) Pending() []CueView {
	return nil
}

// Snapshot serialises occupancy, shown frames and outstanding budget.
func (a *SubtitleSlotArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole state with a snapshot.
func (a *SubtitleSlotArbiter) Restore(data []byte) error {
	return errNotImplemented
}
