// Package task models the display-slot budget shared by several subtitle
// language tracks. A primary language draws a base readable budget first,
// every secondary language can only use what is left, a primary switch must
// not recompute frames that were already displayed, and a saved state keeps
// the per-track occupancy and the budget balance.
package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrTrackDuplicate reports a track number that was already added.
	ErrTrackDuplicate = errors.New("subtitle track already added")
	// ErrTrackNotFound reports an operation on a track that was never added
	// or that is deactivated.
	ErrTrackNotFound = errors.New("subtitle track not found")
	// ErrPrimaryMissing reports an allocation without a usable primary track.
	ErrPrimaryMissing = errors.New("primary subtitle track is not set")
	// ErrBudgetExceeded reports a secondary request that exceeds the frame
	// budget while not even the single-line readable floor still fits.
	ErrBudgetExceeded = errors.New("frame slot budget exceeded")
	// ErrCueNotFound reports an unknown cue, or a cue that the addressed
	// track does not hold as a live allocation.
	ErrCueNotFound = errors.New("subtitle cue not found")
	// ErrCueClipped reports a cue that was compressed to zero frames and
	// therefore could not reach the readable floor.
	ErrCueClipped = errors.New("subtitle cue clipped to zero frames")
	// ErrInvalidSnapshot reports state data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid subtitle arbiter state")
	// ErrCueDuplicate reports a cue number already submitted on the track.
	ErrCueDuplicate = errors.New("subtitle cue already submitted")
	// ErrInvalidCue reports an empty number, rows outside the allowed range,
	// a frame count below the readable floor or a negative start frame.
	ErrInvalidCue = errors.New("invalid subtitle cue")
	// ErrInvalidTrack reports a blank track number.
	ErrInvalidTrack = errors.New("invalid subtitle track id")
	// ErrInvalidTick reports a negative frame number.
	ErrInvalidTick = errors.New("invalid frame number")
)

// Defaults applied when the configuration leaves a value unset.
const (
	DefaultSlotBudget     = 24
	DefaultPrimaryReserve = 12
	DefaultMinReadFrames  = 2
	DefaultMaxRows        = 2

	stateVersion = 1
)

// Cue states. A submitted cue waits as pending, becomes showing once it holds
// display units, and ends released or clipped.
const (
	CuePending  = "pending"
	CueShowing  = "showing"
	CueReleased = "released"
	CueClipped  = "clipped"
)

// Config carries the frame budget of one display slot and the policy values
// of the allocation. A zero field falls back to its default.
type Config struct {
	// SlotBudget is the total row-frame budget available in one frame.
	SlotBudget int
	// PrimaryReserve is the base readable budget the primary track draws
	// before any secondary track is served.
	PrimaryReserve int
	// MinReadFrames is the single-line readable floor, counted in frames.
	MinReadFrames int
	// MaxRows is the largest row count a cue may ask for.
	MaxRows int
}

// Cue is one subtitle entry submitted on a language track.
type Cue struct {
	ID     string
	Text   string
	Start  int
	Frames int
	Rows   int
}

// Share is the display budget granted to one cue at one allocation. Cost is
// the row-frame count the grant takes from the frame budget.
type Share struct {
	TrackID string
	CueID   string
	Rows    int
	Frames  int
	Start   int
	Cost    int
}

// TrackView is the read-only view of one language track.
type TrackView struct {
	TrackID   string
	Primary   bool
	Active    bool
	Held      int
	Displayed int
	Pending   int
	Allocated int
}

// ArbiterStats summarizes the tracks and cues of one arbiter.
type ArbiterStats struct {
	Tracks    int
	Active    int
	Allocated int
	Clipped   int
	Released  int
	Displayed int
	Held      int
	Remaining int
}

// CueState is the serializable record of one cue.
type CueState struct {
	ID          string
	Text        string
	State       string
	Start       int
	Rows        int
	Frames      int
	GrantRows   int
	GrantFrames int
	Cost        int
	GrantTick   int
}

// TrackState is the serializable record of one track.
type TrackState struct {
	TrackID   string
	Active    bool
	Held      int
	Displayed int
	Cues      []CueState
}

// ArbiterState is the serializable state of one arbiter. Budget is the
// remaining frame budget at Tick.
type ArbiterState struct {
	Version int
	Primary string
	Tick    int
	Budget  int
	Tracks  []TrackState
}

// SubtitleTrackArbiter arbitrates the display budget of several subtitle
// language tracks that share one frame slot.
type SubtitleTrackArbiter struct {
	cfg Config
}

// NewSubtitleTrackArbiter creates an arbiter with the given frame budget and
// allocation policy.
func NewSubtitleTrackArbiter(cfg Config) *SubtitleTrackArbiter {
	return &SubtitleTrackArbiter{cfg: cfg}
}

// AddTrack adds one language track.
func (a *SubtitleTrackArbiter) AddTrack(trackID string) error {
	return errNotImplemented
}

// SetPrimary makes one active track the primary language.
func (a *SubtitleTrackArbiter) SetPrimary(trackID string) error {
	return errNotImplemented
}

// Deactivate stops a track.
func (a *SubtitleTrackArbiter) Deactivate(trackID string) error {
	return errNotImplemented
}

// Submit registers one subtitle cue on a track.
func (a *SubtitleTrackArbiter) Submit(trackID string, cue Cue) error {
	return errNotImplemented
}

// Allocate grants display budget for the given frame.
func (a *SubtitleTrackArbiter) Allocate(tick int) ([]Share, error) {
	return nil, errNotImplemented
}

// Release returns the held budget of one allocated cue.
func (a *SubtitleTrackArbiter) Release(trackID, cueID string) error {
	return errNotImplemented
}

// Budget reports the row-frame units currently held by one track.
func (a *SubtitleTrackArbiter) Budget(trackID string) (int, error) {
	return 0, errNotImplemented
}

// Remaining reports the frame budget still free at the given frame.
func (a *SubtitleTrackArbiter) Remaining(tick int) int {
	return 0
}

// Tracks reports every track in insertion order.
func (a *SubtitleTrackArbiter) Tracks() []TrackView {
	return nil
}

// Snapshot serializes the track occupancy and the budget balance.
func (a *SubtitleTrackArbiter) Snapshot() (ArbiterState, error) {
	return ArbiterState{}, errNotImplemented
}

// Restore replaces the arbiter state with the given snapshot.
func (a *SubtitleTrackArbiter) Restore(s ArbiterState) error {
	return errNotImplemented
}

// Stats summarizes tracks, grants, clips and holds of the arbiter.
func (a *SubtitleTrackArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}
