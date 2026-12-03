package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrGroupNotLocked reports an operation that needs a locked ratio before
	// the group has been locked.
	ErrGroupNotLocked = errors.New("resample phase group is not locked")
	// ErrGroupLocked reports a second Lock attempt after the group ratio has
	// already been established.
	ErrGroupLocked = errors.New("resample phase group ratio is already locked")
	// ErrGroupClosed reports a mutating operation on a closed group.
	ErrGroupClosed = errors.New("resample phase group is closed")
	// ErrInvalidRate reports a non-positive sample rate or block size.
	ErrInvalidRate = errors.New("invalid sample rate or block size")
	// ErrRatioMismatch reports a lane whose input rate does not reduce to the
	// ratio locked by the group.
	ErrRatioMismatch = errors.New("lane input rate does not match the group ratio")
	// ErrLaneExists reports a join with an identifier already in the group.
	ErrLaneExists = errors.New("lane already joined the group")
	// ErrLaneNotFound reports an unknown or already exited lane.
	ErrLaneNotFound = errors.New("lane not found")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid group snapshot")
)

// Group phases. A group starts empty, becomes locked on the first Lock and
// ends closed.
const (
	GroupEmpty  = "empty"
	GroupLocked = "locked"
	GroupClosed = "closed"
)

// Lane states. A joined lane is locked and becomes exited once it leaves the
// group.
const (
	LaneLocked = "locked"
	LaneExited = "exited"
)

// Config carries the settings of one resample phase group. BlockFrames is the
// largest number of output frames a single Advance call may allocate.
type Config struct {
	BlockFrames int
}

// Lane is the view of one member at the moment it joined the group. JoinedAt
// and Emitted are expressed in the group output sequence; Remainder is the
// phase remainder relative to the group origin, carried in units of
// 1/ratioOut input samples.
type Lane struct {
	StreamID  string
	InRate    int
	OutRate   int
	JoinedAt  int
	Emitted   int
	Remainder int
	State     string
}

// LaneState is the current state of one joined lane.
type LaneState struct {
	StreamID  string
	State     string
	InRate    int
	Emitted   int
	Remainder int
}

// BlockPlan is the output interval the group assigns to one lane for a single
// Advance call. Start is the first output sample number, Frames is the number
// of output samples, Consumed is the input samples used in this block and
// Remainder is the phase remainder carried into the next block.
type BlockPlan struct {
	StreamID  string
	Start     int
	Frames    int
	Consumed  int
	Remainder int
}

// GroupStats summarizes the phase group.
type GroupStats struct {
	Phase    string
	Lanes    int
	Exited   int
	Origin   int
	InRate   int
	OutRate  int
	Advances int
	Emitted  int
}

// ResamplePhaseGroup holds several tracks under one rational resampling ratio
// and one output sample origin so that every lane shares the same output
// sequence.
type ResamplePhaseGroup struct {
	blockFrames int
	phase       string
}

// NewResamplePhaseGroup creates an empty group with the given block budget.
func NewResamplePhaseGroup(cfg Config) *ResamplePhaseGroup {
	return &ResamplePhaseGroup{blockFrames: cfg.BlockFrames, phase: GroupEmpty}
}

// Lock validates the input and output rates, reduces them to a coprime ratio
// and places the output origin at zero.
func (g *ResamplePhaseGroup) Lock(inRate, outRate int) error {
	return errNotImplemented
}

// Join attaches a track to the locked group. The new lane starts at the
// current group origin instead of counting from zero.
func (g *ResamplePhaseGroup) Join(streamID string, inRate int) (Lane, error) {
	return Lane{}, errNotImplemented
}

// Leave removes one lane and keeps its emitted count queryable.
func (g *ResamplePhaseGroup) Leave(streamID string) error {
	return errNotImplemented
}

// Advance allocates one output block to every joined lane and moves the group
// origin forward by the planned frame count.
func (g *ResamplePhaseGroup) Advance(frames int) ([]BlockPlan, error) {
	return nil, errNotImplemented
}

// Origin reports the next output sample number of the group.
func (g *ResamplePhaseGroup) Origin() int {
	return 0
}

// Ratio reports the reduced input to output ratio of the group.
func (g *ResamplePhaseGroup) Ratio() (int, int) {
	return 0, 0
}

// LaneState reports one joined lane.
func (g *ResamplePhaseGroup) LaneState(streamID string) (LaneState, error) {
	return LaneState{}, errNotImplemented
}

// Emitted reports how many output samples one lane has emitted so far.
func (g *ResamplePhaseGroup) Emitted(streamID string) int {
	return 0
}

// Close ends the group. Repeated calls are harmless.
func (g *ResamplePhaseGroup) Close() error {
	return errNotImplemented
}

// Snapshot serializes the phase, reduced ratio, origin and per-lane phase
// remainders and emitted counts.
func (g *ResamplePhaseGroup) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the group state with snapshot content.
func (g *ResamplePhaseGroup) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the group.
func (g *ResamplePhaseGroup) Stats() GroupStats {
	return GroupStats{}
}
