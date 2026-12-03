// Package task keeps the polarity decision of one downmix bus stable while
// the measured coherence of its channels jitters around the switching gates.
package task

import "errors"

// errNotImplemented marks every entry point whose behaviour still has to be
// built.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrThresholdOrder reports an enter gate that is not above the exit gate.
	ErrThresholdOrder = errors.New("enter threshold must be above the exit threshold")
	// ErrWindowInvalid reports a block window that is not a positive count.
	ErrWindowInvalid = errors.New("block window must be a positive count")
	// ErrChannelUnknown reports a channel name that is not registered on the
	// guard.
	ErrChannelUnknown = errors.New("channel is not registered on this guard")
	// ErrCoherenceRange reports a coherence value outside minus one to plus
	// one.
	ErrCoherenceRange = errors.New("coherence must stay between minus one and plus one")
	// ErrNotCandidate reports a polarity change request on a channel that has
	// not completed a full window.
	ErrNotCandidate = errors.New("channel has not completed a polarity window")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid hysteresis snapshot")
)

// SnapshotVersion identifies the snapshot payload written by Snapshot and
// accepted by Restore.
const SnapshotVersion = 1

// Direction values reported by Observe and State.
const (
	DirectionNone   = ""
	DirectionFlip   = "flip"
	DirectionRevert = "revert"
)

// Config describes one downmix bus: the channels that may be watched, the two
// gates, the consecutive block window and the channel cap.
type Config struct {
	Channels    []string
	Enter       float64
	Exit        float64
	Blocks      int
	MaxChannels int
}

// Decision is the outcome of one coherence observation.
type Decision struct {
	Channel   string
	Coherence float64
	Inverted  bool
	Candidate bool
	Direction string
	Count     int
	Window    int
}

// HysteresisState is the hysteresis state of one channel.
type HysteresisState struct {
	Channel    string
	Inverted   bool
	EnterCount int
	ExitCount  int
	Candidate  bool
	Direction  string
	Window     int
}

// ChannelStats counts the blocks observed and the polarity changes applied on
// one channel.
type ChannelStats struct {
	Channel         string
	ObservedBlocks  int
	Flips           int
	CandidateBlocks int
}

// GuardStats summarizes every channel of one guard.
type GuardStats struct {
	Channels        int
	Inverted        int
	ObservedBlocks  int
	Flips           int
	CandidateBlocks int
	ByChannel       map[string]ChannelStats
}

// DownmixHysteresisGuard keeps the polarity mark and the hysteresis counters
// of every registered channel.
type DownmixHysteresisGuard struct {
}

// NewDownmixHysteresisGuard registers the configured channels and gates.
func NewDownmixHysteresisGuard(cfg Config) *DownmixHysteresisGuard {
	return &DownmixHysteresisGuard{}
}

// SetThresholds replaces both gates and the block window.
func (g *DownmixHysteresisGuard) SetThresholds(enter, exit float64, blocks int) error {
	return errNotImplemented
}

// Observe feeds one block of coherence into one channel and reports the
// resulting decision.
func (g *DownmixHysteresisGuard) Observe(channel string, coherence float64) (Decision, error) {
	return Decision{}, errNotImplemented
}

// State reports the hysteresis state of one channel.
func (g *DownmixHysteresisGuard) State(channel string) (HysteresisState, error) {
	return HysteresisState{}, errNotImplemented
}

// Apply commits the pending polarity change of one channel.
func (g *DownmixHysteresisGuard) Apply(channel string) error {
	return errNotImplemented
}

// Reset clears the counters and the polarity mark of one channel.
func (g *DownmixHysteresisGuard) Reset(channel string) error {
	return errNotImplemented
}

// InvalidateLayout tells the guard that the sound field layout changed.
func (g *DownmixHysteresisGuard) InvalidateLayout() error {
	return errNotImplemented
}

// Counters reports the active window count of every channel.
func (g *DownmixHysteresisGuard) Counters() map[string]int {
	return nil
}

// Snapshot serialises the gates, the window and every channel state.
func (g *DownmixHysteresisGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state with the snapshot content.
func (g *DownmixHysteresisGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the work done by the guard.
func (g *DownmixHysteresisGuard) Stats() GuardStats {
	return GuardStats{}
}
