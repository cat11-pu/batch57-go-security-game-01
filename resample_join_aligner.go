package task

import (
	"errors"
	"math"
	"sync"
)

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
	limit := cfg.PadLimit
	if limit < 0 {
		limit = 0
	}
	return &ResampleJoinAligner{padLimit: limit, streams: make(map[string]*streamRecord)}
}

func alignmentCounts(inputStart, origin int) (trim, pad int) {
	switch {
	case inputStart < origin:
		return origin - inputStart, 0
	case inputStart > origin:
		return 0, inputStart - origin
	default:
		return 0, 0
	}
}

// Prepare validates a stream identifier and input start, compares the input
// start with the current group origin and returns the plan that aligns the
// stream to that origin.
func (a *ResampleJoinAligner) Prepare(streamID string, inputStart int) (JoinPlan, error) {
	if streamID == "" || inputStart < 0 {
		return JoinPlan{}, ErrPlanInvalid
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.streams[streamID]; ok {
		return JoinPlan{}, ErrStreamExists
	}

	origin := a.origin
	trim, pad := alignmentCounts(inputStart, origin)
	if pad > a.padLimit {
		return JoinPlan{}, ErrPadLimit
	}

	a.streams[streamID] = &streamRecord{
		streamID:   streamID,
		state:      statePending,
		inputStart: inputStart,
		origin:     origin,
		trim:       trim,
		pad:        pad,
	}

	return JoinPlan{
		StreamID:   streamID,
		InputStart: inputStart,
		Origin:     origin,
		Trim:       trim,
		Pad:        pad,
	}, nil
}

// Join executes a plan. The plan must have been issued for a pending stream;
// the leading trim or pad is settled against the group origin in effect when
// the plan is submitted.
func (a *ResampleJoinAligner) Join(plan JoinPlan) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if plan.StreamID == "" {
		return ErrPlanInvalid
	}
	rec, ok := a.streams[plan.StreamID]
	if !ok {
		return ErrPlanInvalid
	}
	switch rec.state {
	case stateCanceled:
		return ErrJoinCanceled
	case stateJoined:
		return ErrStreamExists
	}

	if plan.InputStart < 0 || plan.Origin < 0 || plan.Trim < 0 || plan.Pad < 0 {
		return ErrPlanInvalid
	}

	expectedTrim, expectedPad := alignmentCounts(plan.InputStart, plan.Origin)
	if plan.Trim != expectedTrim || plan.Pad != expectedPad {
		return ErrOriginMismatch
	}

	// The plan must be the one issued at Prepare time. Its stale origin and
	// trim/pad counts are still accepted; they are recomputed below against
	// the current group origin.
	if plan.InputStart != rec.inputStart || plan.Origin != rec.origin ||
		plan.Trim != rec.trim || plan.Pad != rec.pad {
		return ErrPlanInvalid
	}

	trim, pad := alignmentCounts(rec.inputStart, a.origin)
	if pad > a.padLimit {
		return ErrPadLimit
	}

	rec.state = stateJoined
	rec.origin = a.origin
	rec.trim = trim
	rec.pad = pad
	rec.emitted = 0
	rec.entered = true
	return nil
}

// Cancel cancels a pending or joined stream and keeps its registered offset
// queryable. Repeated cancellation is harmless.
func (a *ResampleJoinAligner) Cancel(streamID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.streams[streamID]
	if !ok {
		return ErrStreamNotFound
	}
	rec.state = stateCanceled
	return nil
}

// Offset reports the registered offset of one stream.
func (a *ResampleJoinAligner) Offset(streamID string) (JoinOffset, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.streams[streamID]
	if !ok {
		return JoinOffset{}, false
	}
	return JoinOffset{
		StreamID: rec.streamID,
		Origin:   rec.origin,
		Trim:     rec.trim,
		Pad:      rec.pad,
	}, true
}

// Emitted reports how many output samples one stream has emitted since it
// joined, or -1 when the stream is unknown.
func (a *ResampleJoinAligner) Emitted(streamID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	rec, ok := a.streams[streamID]
	if !ok {
		return -1
	}
	return rec.emitted
}

// Origin reports the next output sample number of the group.
func (a *ResampleJoinAligner) Origin() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.origin
}

// Advance moves the group origin forward and counts the same number of
// emitted samples for every joined stream.
func (a *ResampleJoinAligner) Advance(frames int) error {
	if frames < 0 {
		return ErrOriginMismatch
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if frames > math.MaxInt-a.origin {
		return ErrOriginMismatch
	}
	a.origin += frames
	for _, rec := range a.streams {
		if rec.state == stateJoined {
			rec.emitted += frames
		}
	}
	return nil
}

// SetPadLimit replaces the silence limit used by later plans.
func (a *ResampleJoinAligner) SetPadLimit(n int) error {
	if n < 0 {
		return ErrPadLimit
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.padLimit = n
	return nil
}

func (a *ResampleJoinAligner) statsLocked() Stats {
	var stats Stats
	stats.Streams = len(a.streams)
	for _, rec := range a.streams {
		if rec.state == stateJoined {
			stats.Joined++
		}
		if rec.entered {
			if rec.trim > 0 {
				stats.Trimmed++
			}
			if rec.pad > 0 {
				stats.Padded++
			}
		}
		if rec.state == stateCanceled {
			stats.Canceled++
		}
	}
	return stats
}

// Snapshot returns a copy of the group origin, the pad limit and every
// stream record with its registered offset.
func (a *ResampleJoinAligner) Snapshot() (Snapshot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := a.statsLocked()
	snap := Snapshot{
		Origin:   a.origin,
		PadLimit: a.padLimit,
		Trimmed:  stats.Trimmed,
		Padded:   stats.Padded,
		Streams:  make([]StreamEntry, 0, len(a.streams)),
	}
	for _, rec := range a.streams {
		snap.Streams = append(snap.Streams, StreamEntry{
			StreamID:   rec.streamID,
			State:      rec.state,
			InputStart: rec.inputStart,
			Origin:     rec.origin,
			Trim:       rec.trim,
			Pad:        rec.pad,
			Emitted:    rec.emitted,
			Entered:    rec.entered,
		})
	}
	return snap, nil
}

func validState(state string) bool {
	switch state {
	case statePending, stateJoined, stateCanceled:
		return true
	default:
		return false
	}
}

func (a *ResampleJoinAligner) validateSnapshot(s Snapshot) error {
	if s.Origin < 0 || s.PadLimit < 0 || s.Trimmed < 0 || s.Padded < 0 {
		return ErrInvalidSnapshot
	}

	seen := make(map[string]struct{}, len(s.Streams))
	for _, entry := range s.Streams {
		if entry.StreamID == "" {
			return ErrInvalidSnapshot
		}
		if _, ok := seen[entry.StreamID]; ok {
			return ErrInvalidSnapshot
		}
		seen[entry.StreamID] = struct{}{}

		if !validState(entry.State) {
			return ErrInvalidSnapshot
		}
		if entry.InputStart < 0 || entry.Origin < 0 || entry.Trim < 0 ||
			entry.Pad < 0 || entry.Emitted < 0 {
			return ErrInvalidSnapshot
		}

		expectedTrim, expectedPad := alignmentCounts(entry.InputStart, entry.Origin)
		if entry.Trim != expectedTrim || entry.Pad != expectedPad {
			return ErrInvalidSnapshot
		}

		switch entry.State {
		case statePending:
			if entry.Entered || entry.Emitted != 0 {
				return ErrInvalidSnapshot
			}
		case stateJoined:
			if !entry.Entered || entry.Emitted != s.Origin-entry.Origin {
				return ErrInvalidSnapshot
			}
		case stateCanceled:
			if !entry.Entered && entry.Emitted != 0 {
				return ErrInvalidSnapshot
			}
			if entry.Entered && entry.Emitted > s.Origin-entry.Origin {
				return ErrInvalidSnapshot
			}
		}
	}
	return nil
}

// Restore replaces the aligner state with snapshot content.
func (a *ResampleJoinAligner) Restore(s Snapshot) error {
	if err := a.validateSnapshot(s); err != nil {
		return err
	}

	streams := make(map[string]*streamRecord, len(s.Streams))
	for _, entry := range s.Streams {
		streams[entry.StreamID] = &streamRecord{
			streamID:   entry.StreamID,
			state:      entry.State,
			inputStart: entry.InputStart,
			origin:     entry.Origin,
			trim:       entry.Trim,
			pad:        entry.Pad,
			emitted:    entry.Emitted,
			entered:    entry.Entered,
		}
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.origin = s.Origin
	a.padLimit = s.PadLimit
	a.streams = streams
	return nil
}

// Stats summarizes the known streams and their registered alignment.
func (a *ResampleJoinAligner) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statsLocked()
}
