package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrPlanInvalid reports a join plan that is missing, malformed or not
	// issued by this aligner.
	ErrPlanInvalid = errors.New("join plan is invalid")
	// ErrStreamExists reports a second plan for a stream that is already
	// known to the aligner.
	ErrStreamExists = errors.New("stream already exists")
	// ErrStreamNotFound reports a query or cancellation for an unknown
	// stream.
	ErrStreamNotFound = errors.New("stream not found")
	// ErrOriginMismatch reports a plan whose origin fields disagree with
	// each other, or a negative origin advance.
	ErrOriginMismatch = errors.New("origin fields disagree")
	// ErrJoinCanceled reports a join for a stream whose plan was canceled.
	ErrJoinCanceled = errors.New("stream join has been canceled")
	// ErrPadLimit reports a pad length beyond the configured silence limit,
	// or a negative limit.
	ErrPadLimit = errors.New("pad length exceeds the configured limit")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid aligner snapshot")
)

// Stream states kept by the aligner.
const (
	statePending  = "pending"
	stateJoined   = "joined"
	stateCanceled = "canceled"
)

// Config carries the settings of one aligner. PadLimit is the largest number
// of silence samples a plan may insert in front of a late stream.
type Config struct {
	PadLimit int
}

// JoinPlan is the alignment a caller submits for one stream. Origin is the
// group origin observed when the plan was prepared; Trim and Pad are the
// leading sample counts that correspond to that origin.
type JoinPlan struct {
	StreamID   string
	InputStart int
	Origin     int
	Trim       int
	Pad        int
}

// JoinOffset is the registered alignment of one stream. Origin is the group
// origin the stream was aligned to, Trim is the number of leading input
// samples dropped and Pad is the number of silence samples inserted.
type JoinOffset struct {
	StreamID string
	Origin   int
	Trim     int
	Pad      int
}

// StreamEntry is one stream inside a Snapshot.
type StreamEntry struct {
	StreamID   string
	State      string
	InputStart int
	Origin     int
	Trim       int
	Pad        int
	Emitted    int
	Entered    bool
}

// Snapshot is the transferable state of one aligner: the group origin, the
// pad limit and one entry per known stream with its registered offset.
type Snapshot struct {
	Origin   int
	PadLimit int
	Trimmed  int
	Padded   int
	Streams  []StreamEntry
}

// Stats summarizes the aligner.
type Stats struct {
	Streams  int
	Joined   int
	Trimmed  int
	Padded   int
	Canceled int
}

type streamRecord struct {
	streamID   string
	state      string
	inputStart int
	origin     int
	trim       int
	pad        int
	emitted    int
	entered    bool
}

// ResampleJoinAligner aligns streams that join a running mix to the group
// output origin, registering the leading samples trimmed or padded for each
// stream.
type ResampleJoinAligner struct {
	mu       sync.Mutex
	origin   int
	padLimit int
	streams  map[string]*streamRecord
}

// NewResampleJoinAligner creates an aligner whose group origin is zero.
func NewResampleJoinAligner(cfg Config) *ResampleJoinAligner {
	return &ResampleJoinAligner{padLimit: cfg.PadLimit, streams: make(map[string]*streamRecord)}
}

// Prepare validates a stream identifier and input start, compares the input
// start with the current group origin and returns the plan that aligns the
// stream to that origin.
func (a *ResampleJoinAligner) Prepare(streamID string, inputStart int) (JoinPlan, error) {
	return JoinPlan{}, errNotImplemented
}

// Join executes a plan. The plan must have been issued for a pending stream;
// the leading trim or pad is settled against the group origin in effect when
// the plan is submitted.
func (a *ResampleJoinAligner) Join(plan JoinPlan) error {
	return errNotImplemented
}

// Cancel cancels a pending or joined stream and keeps its registered offset
// queryable. Repeated cancellation is harmless.
func (a *ResampleJoinAligner) Cancel(streamID string) error {
	return errNotImplemented
}

// Offset reports the registered offset of one stream.
func (a *ResampleJoinAligner) Offset(streamID string) (JoinOffset, bool) {
	return JoinOffset{}, false
}

// Emitted reports how many output samples one stream has emitted since it
// joined, or -1 when the stream is unknown.
func (a *ResampleJoinAligner) Emitted(streamID string) int {
	return 0
}

// Origin reports the next output sample number of the group.
func (a *ResampleJoinAligner) Origin() int {
	return 0
}

// Advance moves the group origin forward and counts the same number of
// emitted samples for every joined stream.
func (a *ResampleJoinAligner) Advance(frames int) error {
	return errNotImplemented
}

// SetPadLimit replaces the silence limit used by later plans.
func (a *ResampleJoinAligner) SetPadLimit(n int) error {
	return errNotImplemented
}

// Snapshot returns a copy of the group origin, the pad limit and every
// stream record with its registered offset.
func (a *ResampleJoinAligner) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the aligner state with snapshot content.
func (a *ResampleJoinAligner) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the known streams and their registered alignment.
func (a *ResampleJoinAligner) Stats() Stats {
	return Stats{}
}
