package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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

// SnapshotVersion is the payload format written by Snapshot and accepted by
// Restore.
const SnapshotVersion = 1

// errEmptyStreamID rejects a Join that does not carry a stream identifier.
var errEmptyStreamID = errors.New("resample phase group: stream id must not be empty")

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

// laneRecord is the mutable per-lane state owned exclusively by the group.
// Every field is guarded by ResamplePhaseGroup.mu.
type laneRecord struct {
	streamID  string
	inRate    int
	outRate   int
	joinedAt  int
	emitted   int
	remainder int
	state     string
}

// snapshotLane is the serializable form of one lane record.
type snapshotLane struct {
	ID        string `json:"id"`
	InRate    int    `json:"in_rate"`
	OutRate   int    `json:"out_rate"`
	JoinedAt  int    `json:"joined_at"`
	Emitted   int    `json:"emitted"`
	Remainder int    `json:"remainder"`
	State     string `json:"state"`
}

// snapshotPayload is the complete, versioned state of a phase group.
type snapshotPayload struct {
	Version     int            `json:"version"`
	Phase       string         `json:"phase"`
	BlockFrames int            `json:"block_frames"`
	RatioIn     int            `json:"ratio_in"`
	RatioOut    int            `json:"ratio_out"`
	RawInRate   int            `json:"raw_in_rate"`
	RawOutRate  int            `json:"raw_out_rate"`
	Origin      int            `json:"origin"`
	Advances    int            `json:"advances"`
	Lanes       []snapshotLane `json:"lanes"`
}

// ResamplePhaseGroup holds several tracks under one rational resampling ratio
// and one output sample origin so that every lane shares the same output
// sequence. The group ratio, origin and sequence allocation are the single
// source of truth; lanes never accumulate their own timeline.
type ResamplePhaseGroup struct {
	mu sync.Mutex

	blockFrames int
	phase       string

	// rawInRate/rawOutRate are the rates passed to the first Lock; ratioIn and
	// ratioOut are their coprime reduction and drive every allocation.
	rawInRate  int
	rawOutRate int
	ratioIn    int
	ratioOut   int

	// origin is the next output sample number; advances is the number of
	// completed Advance calls.
	origin   int
	advances int

	// lanes keeps active and exited records so emitted counts stay queryable
	// after Leave.
	lanes map[string]*laneRecord
}

// NewResamplePhaseGroup creates an empty group with the given block budget.
func NewResamplePhaseGroup(cfg Config) *ResamplePhaseGroup {
	return &ResamplePhaseGroup{
		blockFrames: cfg.BlockFrames,
		phase:       GroupEmpty,
		lanes:       make(map[string]*laneRecord),
	}
}

// gcdInt returns the greatest common divisor of two positive integers.
func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// reduceRatio returns the coprime numerator and denominator of inRate/outRate.
func reduceRatio(inRate, outRate int) (int, int) {
	divisor := gcdInt(inRate, outRate)
	return inRate / divisor, outRate / divisor
}

// Lock validates the input and output rates together with the block budget,
// reduces them to a coprime ratio and places the output origin at zero. A
// second Lock on a group that already has a ratio is rejected without touching
// the existing members, origin or remainders.
func (g *ResamplePhaseGroup) Lock(inRate, outRate int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.phase != GroupEmpty {
		return ErrGroupLocked
	}
	if inRate <= 0 || outRate <= 0 || g.blockFrames <= 0 {
		return ErrInvalidRate
	}

	g.rawInRate = inRate
	g.rawOutRate = outRate
	g.ratioIn, g.ratioOut = reduceRatio(inRate, outRate)
	g.origin = 0
	g.advances = 0
	g.lanes = make(map[string]*laneRecord)
	g.phase = GroupLocked
	return nil
}

// Join attaches a track to the locked group. The new lane is aligned to the
// current group origin: its emitted coordinate starts at the origin and its
// phase remainder is the group accumulator value at that output position, so
// no lane restarts the sequence from zero.
func (g *ResamplePhaseGroup) Join(streamID string, inRate int) (Lane, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.phase == GroupClosed {
		return Lane{}, ErrGroupClosed
	}
	if g.phase != GroupLocked {
		return Lane{}, ErrGroupNotLocked
	}
	if streamID == "" {
		return Lane{}, errEmptyStreamID
	}
	if _, exists := g.lanes[streamID]; exists {
		return Lane{}, ErrLaneExists
	}
	if inRate <= 0 {
		return Lane{}, ErrRatioMismatch
	}

	// The declared input rate must define the same coprime ratio against the
	// locked group output clock as the ratio established by Lock.
	laneRatioIn, laneRatioOut := reduceRatio(inRate, g.rawOutRate)
	if laneRatioIn != g.ratioIn || laneRatioOut != g.ratioOut {
		return Lane{}, ErrRatioMismatch
	}

	remainder := (g.origin * g.ratioIn) % g.ratioOut
	record := &laneRecord{
		streamID:  streamID,
		inRate:    inRate,
		outRate:   g.rawOutRate,
		joinedAt:  g.origin,
		emitted:   g.origin,
		remainder: remainder,
		state:     LaneLocked,
	}
	g.lanes[streamID] = record

	return Lane{
		StreamID:  record.streamID,
		InRate:    record.inRate,
		OutRate:   record.outRate,
		JoinedAt:  record.joinedAt,
		Emitted:   record.emitted,
		Remainder: record.remainder,
		State:     record.state,
	}, nil
}

// Leave removes one active lane from future blocks while retaining its record
// and emitted count for queries. The group origin never moves backwards.
func (g *ResamplePhaseGroup) Leave(streamID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.phase == GroupClosed {
		return ErrGroupClosed
	}
	if g.phase != GroupLocked {
		return ErrGroupNotLocked
	}

	record, ok := g.lanes[streamID]
	if !ok || record.state != LaneLocked {
		return ErrLaneNotFound
	}
	record.state = LaneExited
	return nil
}

// Advance allocates one shared output interval of frames samples to every
// active lane. All plans in the block share the same Start; each lane's input
// consumption is derived from the locked rational ratio and its carried
// remainder. The origin and every lane state commit atomically.
func (g *ResamplePhaseGroup) Advance(frames int) ([]BlockPlan, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.phase == GroupClosed {
		return nil, ErrGroupClosed
	}
	if g.phase != GroupLocked {
		return nil, ErrGroupNotLocked
	}
	if frames <= 0 || frames > g.blockFrames {
		return nil, ErrInvalidRate
	}

	start := g.origin
	ids := make([]string, 0, len(g.lanes))
	for id, record := range g.lanes {
		if record.state == LaneLocked {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	plans := make([]BlockPlan, 0, len(ids))
	for _, id := range ids {
		record := g.lanes[id]
		// Rational accumulator: each output frame adds ratioIn numerator
		// units; every consumed input sample drains ratioOut units. The
		// leftover numerator is the phase remainder carried to the next block.
		total := record.remainder + frames*g.ratioIn
		consumed := total / g.ratioOut
		remainder := total % g.ratioOut

		plans = append(plans, BlockPlan{
			StreamID:  id,
			Start:     start,
			Frames:    frames,
			Consumed:  consumed,
			Remainder: remainder,
		})

		record.remainder = remainder
		record.emitted += frames
	}

	g.origin = start + frames
	g.advances++
	return plans, nil
}

// Origin reports the next output sample number of the group.
func (g *ResamplePhaseGroup) Origin() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.origin
}

// Ratio reports the reduced input to output ratio of the group.
func (g *ResamplePhaseGroup) Ratio() (int, int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.ratioIn, g.ratioOut
}

// LaneState reports one joined lane, including a lane that has exited.
func (g *ResamplePhaseGroup) LaneState(streamID string) (LaneState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.lanes[streamID]
	if !ok {
		return LaneState{}, ErrLaneNotFound
	}
	return LaneState{
		StreamID:  record.streamID,
		State:     record.state,
		InRate:    record.inRate,
		Emitted:   record.emitted,
		Remainder: record.remainder,
	}, nil
}

// Emitted reports how many output samples one lane coordinates so far. An
// unknown identifier reports zero; an exited lane keeps its final count.
func (g *ResamplePhaseGroup) Emitted(streamID string) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.lanes[streamID]
	if !ok {
		return 0
	}
	return record.emitted
}

// Close ends the group. Repeated calls are harmless. State remains queryable
// afterwards.
func (g *ResamplePhaseGroup) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.phase = GroupClosed
	return nil
}

// Snapshot serializes the phase, reduced ratio, raw rates, origin, advance
// count and every lane's phase remainder and emitted count.
func (g *ResamplePhaseGroup) Snapshot() ([]byte, error) {
	g.mu.Lock()
	payload := snapshotPayload{
		Version:     SnapshotVersion,
		Phase:       g.phase,
		BlockFrames: g.blockFrames,
		RatioIn:     g.ratioIn,
		RatioOut:    g.ratioOut,
		RawInRate:   g.rawInRate,
		RawOutRate:  g.rawOutRate,
		Origin:      g.origin,
		Advances:    g.advances,
		Lanes:       make([]snapshotLane, 0, len(g.lanes)),
	}
	ids := make([]string, 0, len(g.lanes))
	for id := range g.lanes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		record := g.lanes[id]
		payload.Lanes = append(payload.Lanes, snapshotLane{
			ID:        record.streamID,
			InRate:    record.inRate,
			OutRate:   record.outRate,
			JoinedAt:  record.joinedAt,
			Emitted:   record.emitted,
			Remainder: record.remainder,
			State:     record.state,
		})
	}
	g.mu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode resample phase group snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the group state with snapshot content. The payload is fully
// parsed and validated before the live state is touched, so a bad snapshot
// returns ErrInvalidSnapshot and leaves the group unchanged.
func (g *ResamplePhaseGroup) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: malformed snapshot: %v", ErrInvalidSnapshot, err)
	}
	if err := validateSnapshot(&payload); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.blockFrames = payload.BlockFrames
	g.phase = payload.Phase
	g.ratioIn = payload.RatioIn
	g.ratioOut = payload.RatioOut
	g.rawInRate = payload.RawInRate
	g.rawOutRate = payload.RawOutRate
	g.origin = payload.Origin
	g.advances = payload.Advances
	g.lanes = make(map[string]*laneRecord, len(payload.Lanes))
	for _, lane := range payload.Lanes {
		g.lanes[lane.ID] = &laneRecord{
			streamID:  lane.ID,
			inRate:    lane.InRate,
			outRate:   lane.OutRate,
			joinedAt:  lane.JoinedAt,
			emitted:   lane.Emitted,
			remainder: lane.Remainder,
			state:     lane.State,
		}
	}
	return nil
}

// validateSnapshot checks the envelope and every invariant needed to rebuild
// a coherent group without touching the live state.
func validateSnapshot(payload *snapshotPayload) error {
	if payload.Version != SnapshotVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrInvalidSnapshot, payload.Version)
	}
	switch payload.Phase {
	case GroupEmpty, GroupLocked, GroupClosed:
	default:
		return fmt.Errorf("%w: unknown phase %q", ErrInvalidSnapshot, payload.Phase)
	}
	if payload.BlockFrames < 0 || payload.Origin < 0 || payload.Advances < 0 {
		return fmt.Errorf("%w: negative block budget, origin or advance count", ErrInvalidSnapshot)
	}

	locked := payload.Phase == GroupLocked || payload.Phase == GroupClosed
	if locked {
		if payload.BlockFrames <= 0 || payload.RatioIn <= 0 || payload.RatioOut <= 0 ||
			payload.RawInRate <= 0 || payload.RawOutRate <= 0 {
			return fmt.Errorf("%w: locked snapshot is missing rate configuration", ErrInvalidSnapshot)
		}
		if gcdInt(payload.RatioIn, payload.RatioOut) != 1 {
			return fmt.Errorf("%w: locked ratio is not coprime", ErrInvalidSnapshot)
		}
		reducedIn, reducedOut := reduceRatio(payload.RawInRate, payload.RawOutRate)
		if reducedIn != payload.RatioIn || reducedOut != payload.RatioOut {
			return fmt.Errorf("%w: reduced ratio does not match the locked rates", ErrInvalidSnapshot)
		}
	}

	seen := make(map[string]struct{}, len(payload.Lanes))
	for _, lane := range payload.Lanes {
		if lane.ID == "" {
			return fmt.Errorf("%w: lane with an empty stream id", ErrInvalidSnapshot)
		}
		if _, duplicate := seen[lane.ID]; duplicate {
			return fmt.Errorf("%w: duplicate lane %q", ErrInvalidSnapshot, lane.ID)
		}
		seen[lane.ID] = struct{}{}
		if lane.State != LaneLocked && lane.State != LaneExited {
			return fmt.Errorf("%w: lane %q has unknown state %q", ErrInvalidSnapshot, lane.ID, lane.State)
		}
		if lane.InRate <= 0 || lane.OutRate <= 0 || lane.JoinedAt < 0 ||
			lane.Emitted < 0 || lane.Remainder < 0 {
			return fmt.Errorf("%w: lane %q has invalid counters", ErrInvalidSnapshot, lane.ID)
		}
		if locked {
			if lane.OutRate != payload.RawOutRate {
				return fmt.Errorf("%w: lane %q output rate does not match the group", ErrInvalidSnapshot, lane.ID)
			}
			if lane.Remainder >= payload.RatioOut {
				return fmt.Errorf("%w: lane %q remainder is outside the phase range", ErrInvalidSnapshot, lane.ID)
			}
		}
	}
	return nil
}

// Stats summarizes the group phase, membership, timeline and aggregate
// emitted coordinates.
func (g *ResamplePhaseGroup) Stats() GroupStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GroupStats{
		Phase:    g.phase,
		Origin:   g.origin,
		InRate:   g.ratioIn,
		OutRate:  g.ratioOut,
		Advances: g.advances,
	}
	for _, record := range g.lanes {
		stats.Emitted += record.emitted
		switch record.state {
		case LaneLocked:
			stats.Lanes++
		case LaneExited:
			stats.Exited++
		}
	}
	return stats
}
