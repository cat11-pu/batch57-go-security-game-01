package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Sentinel errors returned by the scheduler operations.
var (
	// ErrHintUnknown reports an identifier that was never registered.
	ErrHintUnknown = errors.New("tutorial hint is not registered")
	// ErrHintExists reports a repeated registration of the same identifier.
	ErrHintExists = errors.New("tutorial hint is already registered")
	// ErrHintLimit reports a registration beyond the configured hint limit.
	ErrHintLimit = errors.New("tutorial hint limit reached")
	// ErrPriorityInvalid reports a priority outside the accepted range.
	ErrPriorityInvalid = errors.New("tutorial hint priority is out of range")
	// ErrHintNotPending reports a hint that is not waiting for display.
	ErrHintNotPending = errors.New("tutorial hint is not waiting for display")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid tutorial hint snapshot")
)

// Accepted priority range for Register.
const (
	minHintPriority = 0
	maxHintPriority = 100
)

// Hint lifecycle states: a registered hint starts as a candidate, waits as
// pending, may hold the display as visible and ends closed; a preempted
// visible hint returns to pending with its preemption mark set.
const (
	hintStateCandidate = "candidate"
	hintStatePending   = "pending"
	hintStateVisible   = "visible"
	hintStateClosed    = "closed"
)

// Snapshot format markers.
const (
	snapshotKind    = "gsb/batch57-go-game-other-17/tutorial_hint_priority"
	snapshotVersion = 1
)

// HintStats summarizes the hint bookkeeping of one scheduler.
type HintStats struct {
	Registered int
	Pending    int
	Preempted  int
	Visible    int
	Closed     int
}

// hintRecord tracks one registered hint and its lifecycle state.
type hintRecord struct {
	ID        string `json:"id"`
	Priority  int    `json:"priority"`
	State     string `json:"state"`
	Preempted bool   `json:"preempted"`
}

// snapshotPayload is the serialized state of a TutorialHintPriority.
type snapshotPayload struct {
	Kind     string       `json:"kind"`
	Version  int          `json:"version"`
	MaxHints int          `json:"maxHints"`
	Hints    []hintRecord `json:"hints"`
	Waiting  []string     `json:"waiting"`
	Visible  string       `json:"visible"`
}

// TutorialHintPriority displays at most one tutorial hint at a time and
// schedules the waiting hints by priority descending and hint identifier
// ascending. Every field is guarded by mu so each public call observes a
// complete, atomic state.
type TutorialHintPriority struct {
	mu         sync.Mutex
	maxHints   int
	hints      map[string]*hintRecord
	registered []string
	waiting    []string
	visible    string
}

// NewTutorialHintPriority creates a scheduler that accepts at most maxHints
// registered hints.
func NewTutorialHintPriority(maxHints int) *TutorialHintPriority {
	if maxHints < 0 {
		maxHints = 0
	}
	return &TutorialHintPriority{
		maxHints: maxHints,
		hints:    make(map[string]*hintRecord),
	}
}

// Register adds one hint with its priority. The priority must stay within the
// accepted range [minHintPriority, maxHintPriority].
func (t *TutorialHintPriority) Register(id string, priority int) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if priority < minHintPriority || priority > maxHintPriority {
		return ErrPriorityInvalid
	}
	if _, exists := t.hints[id]; exists {
		return ErrHintExists
	}
	if len(t.hints) >= t.maxHints {
		return ErrHintLimit
	}

	t.hints[id] = &hintRecord{
		ID:       id,
		Priority: priority,
		State:    hintStateCandidate,
	}
	t.registered = append(t.registered, id)
	return nil
}

// Offer puts a registered hint forward for display. A strictly higher
// priority takes over the display immediately; every other offer only joins
// the waiting set. Duplicate offers do not create another candidate and do
// not change the existing position.
func (t *TutorialHintPriority) Offer(id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	hint, ok := t.hints[id]
	if !ok {
		return ErrHintUnknown
	}

	switch hint.State {
	case hintStatePending:
		// Already waiting: a repeated submission keeps its current position.
		return nil
	case hintStateVisible:
		// Already on screen: the repeated offer changes nothing.
		return nil
	case hintStateCandidate, hintStateClosed:
		hint.State = hintStatePending
		hint.Preempted = false
		t.waiting = append(t.waiting, id)
		t.sortWaitingLocked()
	default:
		return ErrHintNotPending
	}

	t.preemptIfHigherLocked(id)
	return nil
}

// Show starts displaying the first waiting hint when the display is empty.
// When the waiting set is empty it returns an empty identifier and
// ErrHintNotPending.
func (t *TutorialHintPriority) Show() (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.waiting) == 0 {
		return "", ErrHintNotPending
	}
	if t.visible != "" {
		// The display already holds a hint; Show is the take-next step for an
		// empty display, so report the current hint without changing state.
		return t.visible, nil
	}

	id := t.waiting[0]
	t.waiting = t.waiting[1:]
	t.hints[id].State = hintStateVisible
	t.visible = id
	return id, nil
}

// Visible reports the hint that is currently on screen.
func (t *TutorialHintPriority) Visible() (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.visible == "" {
		return "", false
	}
	return t.visible, true
}

// Close ends the display of the hint currently on screen and promotes the
// first waiting hint in priority/identifier order.
func (t *TutorialHintPriority) Close(id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	hint, ok := t.hints[id]
	if !ok {
		return ErrHintUnknown
	}
	if t.visible != id || hint.State != hintStateVisible {
		return ErrHintNotPending
	}

	hint.State = hintStateClosed
	hint.Preempted = false
	t.visible = ""

	if len(t.waiting) == 0 {
		return nil
	}

	nextID := t.waiting[0]
	t.waiting = t.waiting[1:]
	next := t.hints[nextID]
	next.State = hintStateVisible
	t.visible = nextID
	return nil
}

// Withdraw removes one hint that is still waiting from the schedule. Hints
// that are on screen cannot be withdrawn.
func (t *TutorialHintPriority) Withdraw(id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	hint, ok := t.hints[id]
	if !ok {
		return ErrHintUnknown
	}
	if hint.State != hintStatePending {
		return ErrHintNotPending
	}

	t.removeWaitingLocked(id)
	hint.State = hintStateCandidate
	hint.Preempted = false
	return nil
}

// Pending lists all waiting hints in priority descending, then identifier
// ascending order, independent of arrival order.
func (t *TutorialHintPriority) Pending() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.waiting...)
}

// Preempted lists the waiting hints that returned to the queue after being
// displaced by a strictly higher priority hint, in the same order as Pending.
func (t *TutorialHintPriority) Preempted() []string {
	t.mu.Lock()
	defer t.mu.Unlock()

	result := make([]string, 0)
	for _, id := range t.waiting {
		if hint := t.hints[id]; hint != nil && hint.Preempted {
			result = append(result, id)
		}
	}
	return result
}

// Stats summarizes the hint bookkeeping.
func (t *TutorialHintPriority) Stats() HintStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	stats := HintStats{
		Registered: len(t.hints),
		Pending:    len(t.waiting),
	}
	if t.visible != "" {
		stats.Visible = 1
	}
	for _, hint := range t.hints {
		switch hint.State {
		case hintStateClosed:
			stats.Closed++
		case hintStatePending:
			if hint.Preempted {
				stats.Preempted++
			}
		}
	}
	return stats
}

// Snapshot serializes the registration table, priorities, waiting order,
// current display and preemption marks.
func (t *TutorialHintPriority) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	payload := snapshotPayload{
		Kind:     snapshotKind,
		Version:  snapshotVersion,
		MaxHints: t.maxHints,
		Hints:    make([]hintRecord, 0, len(t.registered)),
		Waiting:  append([]string(nil), t.waiting...),
		Visible:  t.visible,
	}
	for _, id := range t.registered {
		hint := t.hints[id]
		payload.Hints = append(payload.Hints, hintRecord{
			ID:        hint.ID,
			Priority:  hint.Priority,
			State:     hint.State,
			Preempted: hint.Preempted,
		})
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the scheduler state with the snapshot content. Malformed
// or inconsistent snapshots return ErrInvalidSnapshot and leave the current
// state untouched.
func (t *TutorialHintPriority) Restore(data []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Kind != snapshotKind || payload.Version != snapshotVersion || payload.MaxHints < 0 {
		return ErrInvalidSnapshot
	}

	hints := make(map[string]*hintRecord, len(payload.Hints))
	registered := make([]string, 0, len(payload.Hints))
	for _, record := range payload.Hints {
		if record.ID == "" {
			return ErrInvalidSnapshot
		}
		if _, duplicated := hints[record.ID]; duplicated {
			return ErrInvalidSnapshot
		}
		if record.Priority < minHintPriority || record.Priority > maxHintPriority {
			return ErrInvalidSnapshot
		}
		switch record.State {
		case hintStateCandidate, hintStatePending, hintStateVisible, hintStateClosed:
		default:
			return ErrInvalidSnapshot
		}
		hints[record.ID] = &hintRecord{
			ID:        record.ID,
			Priority:  record.Priority,
			State:     record.State,
			Preempted: record.Preempted,
		}
		registered = append(registered, record.ID)
	}

	waiting := make([]string, 0, len(payload.Waiting))
	waitingSeen := make(map[string]bool, len(payload.Waiting))
	for _, id := range payload.Waiting {
		hint, ok := hints[id]
		if !ok || waitingSeen[id] || hint.State != hintStatePending {
			return ErrInvalidSnapshot
		}
		waitingSeen[id] = true
		waiting = append(waiting, id)
	}
	for id, hint := range hints {
		if hint.State == hintStatePending && !waitingSeen[id] {
			return ErrInvalidSnapshot
		}
		if hint.State == hintStateVisible && id != payload.Visible {
			return ErrInvalidSnapshot
		}
	}
	if payload.Visible != "" {
		hint, ok := hints[payload.Visible]
		if !ok || hint.State != hintStateVisible {
			return ErrInvalidSnapshot
		}
	}

	// The waiting order is a pure function of priority and identifier, so
	// canonicalize it instead of trusting serialized ordering bytes.
	sortWaiting(waiting, hints)

	// Commit the complete runtime state in one swap; no reader can observe a
	// partially restored scheduler. The configured capacity stays with the
	// receiver, matching the snapshot contract (registration table,
	// priorities, waiting order, visible hint and preemption marks).
	t.hints = hints
	t.registered = registered
	t.waiting = waiting
	t.visible = payload.Visible
	return nil
}

// sortWaiting orders ids by priority descending and identifier ascending.
func sortWaiting(waiting []string, hints map[string]*hintRecord) {
	sort.Slice(waiting, func(i, j int) bool {
		left := hints[waiting[i]]
		right := hints[waiting[j]]
		if left.Priority != right.Priority {
			return left.Priority > right.Priority
		}
		return waiting[i] < waiting[j]
	})
}

// sortWaitingLocked sorts the scheduler's own waiting slice. The caller must
// hold t.mu.
func (t *TutorialHintPriority) sortWaitingLocked() {
	sortWaiting(t.waiting, t.hints)
}

// removeWaitingLocked deletes id from the waiting slice when present. The
// caller must hold t.mu.
func (t *TutorialHintPriority) removeWaitingLocked(id string) {
	for index, waitingID := range t.waiting {
		if waitingID == id {
			t.waiting = append(t.waiting[:index], t.waiting[index+1:]...)
			return
		}
	}
}

// preemptIfHigherLocked lets a freshly offered hint take the display when it
// is strictly higher priority than the visible hint. The offered id is
// already present in t.waiting and the queue is already sorted.
func (t *TutorialHintPriority) preemptIfHigherLocked(id string) {
	if t.visible == "" {
		return
	}

	candidate := t.hints[id]
	current := t.hints[t.visible]
	if candidate.Priority <= current.Priority {
		return
	}

	preemptedID := t.visible
	preempted := current

	t.removeWaitingLocked(id)
	candidate.State = hintStateVisible
	candidate.Preempted = false
	t.visible = id

	// The displaced hint is not closed: it returns to the waiting set with
	// its preemption mark and re-enters the key-defined relative order.
	preempted.State = hintStatePending
	preempted.Preempted = true
	t.waiting = append(t.waiting, preemptedID)
	t.sortWaitingLocked()
}
