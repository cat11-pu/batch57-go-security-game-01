package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var (
	// ErrCheckpointUnknown reports an unregistered route name or a checkpoint
	// name that is not part of the route.
	ErrCheckpointUnknown = errors.New("RCT_CHECKPOINT_UNKNOWN: route or checkpoint is not registered")
	// ErrOutOfOrder reports a report that would skip the next checkpoint or a
	// departure from a checkpoint that was never reached.
	ErrOutOfOrder = errors.New("RCT_OUT_OF_ORDER: checkpoint reported out of sequence")
	// ErrAlreadyPassed reports a repeated report on a checkpoint that already
	// holds a pass receipt.
	ErrAlreadyPassed = errors.New("RCT_ALREADY_PASSED: checkpoint was already passed")
	// ErrHoldShort reports a hold that is shorter than the checkpoint
	// requirement.
	ErrHoldShort = errors.New("RCT_HOLD_SHORT: hold time is shorter than required")
	// ErrDeadline reports a report made after the route deadline.
	ErrDeadline = errors.New("RCT_DEADLINE: route deadline exceeded")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid route checkpoint snapshot")
)

// PassReceipt records one checkpoint pass: the moment it was accepted and how
// long the vehicle stayed at that checkpoint.
type PassReceipt struct {
	Checkpoint string
	PassedTick int64
	HeldTicks  int64
}

// RouteStats summarizes one route: sequence progress, remaining time, arrival
// reports and hold counts.
type RouteStats struct {
	Route          string
	OpenTick       int64
	DeadlineTick   int64
	Opened         bool
	Failed         bool
	Completed      bool
	Checkpoints    int
	Passed         int
	Remaining      int
	Arrivals       int
	HoldRequired   int64
	HoldRecorded   int64
	LastPassed     string
	LastPassedTick int64
}

// RouteCheckpointTrack keeps the ordered checkpoint sequence of one transport
// route together with its pass receipts and remaining time budget.
type RouteCheckpointTrack struct {
	mu sync.Mutex

	totalTicks int64
	routeName  string
	openTick   int64
	opened     bool
	failed     bool
	completed  bool

	// Checkpoint order is fixed once checkpoints are registered; every
	// checkpoint owns at most one pass receipt that is never overwritten.
	checkpoints []*checkpointState
	index       map[string]*checkpointState

	arrivals     int
	holdRecorded int64
	lastPassed   string
}

type checkpointState struct {
	Name         string
	HoldRequired int64

	// Present stays true while the vehicle is physically at this checkpoint,
	// from an accepted arrival until the departure is processed.
	Present   bool
	HeldTicks int64
	Passed    bool

	PassedTick int64
	Receipt    *PassReceipt
}

// snapshotData is the serialized form of one track. It captures the route
// name, the checkpoint order, the pass tick and hold count of every
// checkpoint, plus every aggregate needed to resume reporting identically.
type snapshotData struct {
	Version      int               `json:"version"`
	TotalTicks   int64             `json:"total_ticks"`
	RouteName    string            `json:"route_name"`
	OpenTick     int64             `json:"open_tick"`
	Opened       bool              `json:"opened"`
	Failed       bool              `json:"failed"`
	Completed    bool              `json:"completed"`
	Arrivals     int               `json:"arrivals"`
	HoldRecorded int64             `json:"hold_recorded"`
	LastPassed   string            `json:"last_passed"`
	Checkpoints  []checkpointState `json:"checkpoints"`
}

// NewRouteCheckpointTrack creates a track whose route budget is totalTicks
// ticks counted from the moment the route opens.
func NewRouteCheckpointTrack(totalTicks int64) *RouteCheckpointTrack {
	return &RouteCheckpointTrack{
		totalTicks: totalTicks,
		index:      make(map[string]*checkpointState),
	}
}

// OpenRoute fixes the checkpoint order and starts the remaining time budget.
func (t *RouteCheckpointTrack) OpenRoute(name string, tick int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.routeName = name
	t.openTick = tick
	t.opened = true
	return nil
}

// AddCheckpoint appends one checkpoint with its required hold duration to the
// route sequence.
func (t *RouteCheckpointTrack) AddCheckpoint(name string, holdTicks int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if _, exists := t.index[name]; exists {
		return ErrCheckpointUnknown
	}
	state := &checkpointState{Name: name, HoldRequired: holdTicks}
	t.checkpoints = append(t.checkpoints, state)
	t.index[name] = state
	return nil
}

// ArriveCheckpoint records that the vehicle reached one checkpoint.
func (t *RouteCheckpointTrack) ArriveCheckpoint(name string, tick int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	state, err := t.lookupCheckpoint(name)
	if err != nil {
		return err
	}
	if state.Passed {
		return ErrAlreadyPassed
	}

	// Only the next checkpoint may become an active stay. Reverse and
	// skipped reports are recorded as arrivals but never advance the
	// pass sequence.
	if state != t.nextCheckpoint() {
		t.arrivals++
		return ErrOutOfOrder
	}
	if !t.opened || t.completed {
		return ErrOutOfOrder
	}
	if tick > t.deadlineTick() {
		// A late arrival (including any further arrival after the route
		// already failed this way) freezes the result as a deadline failure.
		t.failed = true
		return ErrDeadline
	}
	if t.failed {
		return ErrOutOfOrder
	}

	t.arrivals++
	if state.Present {
		// A repeated arrival inside one stay is idempotent: the original
		// arrival and the hold counters stay untouched.
		return nil
	}
	state.Present = true
	return nil
}

// HoldAt records additional stay ticks at one reached checkpoint.
func (t *RouteCheckpointTrack) HoldAt(name string, ticks int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	state, err := t.lookupCheckpoint(name)
	if err != nil {
		return err
	}
	if state.Passed {
		return ErrAlreadyPassed
	}
	if !t.opened || t.failed || t.completed || !state.Present {
		return ErrOutOfOrder
	}

	state.HeldTicks += ticks
	t.holdRecorded += ticks
	return nil
}

// LeaveCheckpoint closes the stay at one checkpoint and creates its pass
// receipt when the hold requirement is met.
func (t *RouteCheckpointTrack) LeaveCheckpoint(name string, tick int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	state, err := t.lookupCheckpoint(name)
	if err != nil {
		return err
	}
	if state.Passed {
		return ErrAlreadyPassed
	}
	if !t.opened || t.failed || t.completed || !state.Present {
		return ErrOutOfOrder
	}

	// A rejected departure keeps the stay open: the checkpoint stays
	// unpassed but the driver may add more hold ticks and leave again.
	if state.HeldTicks < state.HoldRequired {
		return ErrHoldShort
	}
	state.Present = false

	// One atomic step: receipt, pass flag, last-pass marker and the
	// completion flag change together under the track lock.
	state.Passed = true
	state.PassedTick = tick
	state.Receipt = &PassReceipt{
		Checkpoint: name,
		PassedTick: tick,
		HeldTicks:  state.HeldTicks,
	}
	t.lastPassed = name
	if t.passedCountLocked() == len(t.checkpoints) {
		t.completed = true
	}
	return nil
}

// PassedCount reports how many checkpoints already have a pass receipt.
func (t *RouteCheckpointTrack) PassedCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.passedCountLocked()
}

// NextCheckpoint reports the checkpoint that must be passed next.
func (t *RouteCheckpointTrack) NextCheckpoint() (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	state := t.nextCheckpoint()
	if state == nil {
		return "", false
	}
	return state.Name, true
}

// DeadlineLeft reports how many ticks remain at the given tick.
func (t *RouteCheckpointTrack) DeadlineLeft(tick int64) (int64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.opened {
		return 0, ErrCheckpointUnknown
	}
	left := t.deadlineTick() - tick
	if left < 0 {
		left = 0
	}
	return left, nil
}

// Snapshot serializes the route sequence, pass receipts and hold counts.
func (t *RouteCheckpointTrack) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snap := snapshotData{
		Version:      1,
		TotalTicks:   t.totalTicks,
		RouteName:    t.routeName,
		OpenTick:     t.openTick,
		Opened:       t.opened,
		Failed:       t.failed,
		Completed:    t.completed,
		Arrivals:     t.arrivals,
		HoldRecorded: t.holdRecorded,
		LastPassed:   t.lastPassed,
		Checkpoints:  make([]checkpointState, len(t.checkpoints)),
	}
	for i, state := range t.checkpoints {
		snap.Checkpoints[i] = *state
	}

	data, err := json.Marshal(&snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the track state with the snapshot content.
func (t *RouteCheckpointTrack) Restore(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(data) == 0 {
		return ErrInvalidSnapshot
	}
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if !snap.Opened || len(snap.Checkpoints) == 0 {
		return ErrInvalidSnapshot
	}

	passed := 0
	checkpoints := make([]checkpointState, len(snap.Checkpoints))
	index := make(map[string]*checkpointState, len(snap.Checkpoints))
	for i := range snap.Checkpoints {
		state := snap.Checkpoints[i]
		if state.Name == "" {
			return ErrInvalidSnapshot
		}
		if _, dup := index[state.Name]; dup {
			return ErrInvalidSnapshot
		}
		checkpoints[i] = state
		index[state.Name] = &checkpoints[i]
		if state.Passed {
			passed++
			if state.Receipt == nil || state.PassedTick != state.Receipt.PassedTick {
				return ErrInvalidSnapshot
			}
		}
	}

	// The pass sequence is append-only: passed checkpoints must form a
	// contiguous prefix of the registered order.
	for i := range checkpoints {
		wantPassed := i < passed
		if checkpoints[i].Passed != wantPassed {
			return ErrInvalidSnapshot
		}
	}

	// All checks passed: swap the whole state in one step so a corrupt
	// snapshot never leaves the track half-restored.
	t.totalTicks = snap.TotalTicks
	t.routeName = snap.RouteName
	t.openTick = snap.OpenTick
	t.opened = snap.Opened
	t.failed = snap.Failed
	t.completed = snap.Completed
	t.arrivals = snap.Arrivals
	t.holdRecorded = snap.HoldRecorded
	t.lastPassed = snap.LastPassed
	t.checkpoints = make([]*checkpointState, len(checkpoints))
	for i := range checkpoints {
		t.checkpoints[i] = &checkpoints[i]
	}
	t.index = index
	return nil
}

// Stats summarizes the route progress and hold counters.
func (t *RouteCheckpointTrack) Stats() RouteStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	passed := t.passedCountLocked()
	stats := RouteStats{
		Route:        t.routeName,
		OpenTick:     t.openTick,
		Opened:       t.opened,
		Failed:       t.failed,
		Completed:    t.completed,
		Checkpoints:  len(t.checkpoints),
		Passed:       passed,
		Remaining:    len(t.checkpoints) - passed,
		Arrivals:     t.arrivals,
		HoldRecorded: t.holdRecorded,
		LastPassed:   t.lastPassed,
	}
	if t.opened {
		stats.DeadlineTick = t.deadlineTick()
	}
	for _, state := range t.checkpoints {
		stats.HoldRequired += state.HoldRequired
		if state.Passed {
			stats.LastPassedTick = state.PassedTick
		}
	}
	return stats
}

func (t *RouteCheckpointTrack) lookupCheckpoint(name string) (*checkpointState, error) {
	state, ok := t.index[name]
	if !ok {
		return nil, ErrCheckpointUnknown
	}
	return state, nil
}

func (t *RouteCheckpointTrack) nextCheckpoint() *checkpointState {
	for _, state := range t.checkpoints {
		if !state.Passed {
			return state
		}
	}
	return nil
}

func (t *RouteCheckpointTrack) passedCountLocked() int {
	count := 0
	for _, state := range t.checkpoints {
		if state.Passed {
			count++
		}
	}
	return count
}

func (t *RouteCheckpointTrack) deadlineTick() int64 {
	return t.openTick + t.totalTicks
}
