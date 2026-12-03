package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var (
	// ErrHintUnknown reports an identifier that was never registered.
	ErrHintUnknown = errors.New("tutorial hint is not registered")
	// ErrHintExists reports a repeated registration of the same identifier.
	ErrHintExists = errors.New("tutorial hint is already registered")
	// ErrHintLimit reports a registration beyond the configured hint limit.
	ErrHintLimit = errors.New("tutorial hint limit reached")
	// ErrInvalidFlags reports a blank identifier or malformed flag sets.
	ErrInvalidFlags = errors.New("invalid tutorial hint flags")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid tutorial hint snapshot")
)

// CurrentSnapshotVersion is the snapshot format version a trigger writes and
// reads.
const CurrentSnapshotVersion = 1

// StateFlags is a read-only player state snapshot. A flag name maps to true
// when the player currently carries that flag.
type StateFlags map[string]bool

// Verdict explains whether one hint may trigger for a state snapshot.
type Verdict struct {
	// Triggerable reports whether Evaluate would include the hint.
	Triggerable bool
	// MissingRequired lists the required flags absent from the snapshot.
	MissingRequired []string
	// HitForbidden lists the forbidden flags present in the snapshot.
	HitForbidden []string
	// Shown reports whether the hint has already been displayed.
	Shown bool
	// Once reports whether the hint is a one-shot hint.
	Once bool
}

// HintView is a detached copy of one registered hint.
type HintView struct {
	ID            string
	Required      []string
	Forbidden     []string
	Once          bool
	Shown         bool
	LastShownTick int64
	Sequence      int
}

// HintStats summarizes the registered hints.
type HintStats struct {
	Hints    int
	Shown    int
	Once     int
	MaxHints int
}

// TutorialHintTrigger registers tutorial hints together with their required
// and forbidden state flags and evaluates which hints may trigger for a state
// snapshot.
type TutorialHintTrigger struct {
	mu       sync.RWMutex
	maxHints int
	hints    []*hintRecord
	index    map[string]*hintRecord
	nextSeq  int
}

// hintRecord is the internal, mutable registration of one tutorial hint.
type hintRecord struct {
	id            string
	required      []string
	forbidden     []string
	once          bool
	shown         bool
	lastShownTick int64
	sequence      int
}

// NewTutorialHintTrigger creates a trigger that accepts at most maxHints
// registered hints.
func NewTutorialHintTrigger(maxHints int) *TutorialHintTrigger {
	return &TutorialHintTrigger{
		maxHints: maxHints,
		index:    make(map[string]*hintRecord),
		nextSeq:  1,
	}
}

// validateFlags rejects blank or duplicated flags inside one set.
func validateFlags(flags []string) bool {
	seen := make(map[string]struct{}, len(flags))
	for _, flag := range flags {
		if flag == "" {
			return false
		}
		if _, ok := seen[flag]; ok {
			return false
		}
		seen[flag] = struct{}{}
	}
	return true
}

// cloneStrings returns a detached copy of flags so later caller mutations
// cannot reach the stored registration.
func cloneStrings(flags []string) []string {
	if len(flags) == 0 {
		return nil
	}
	cloned := make([]string, len(flags))
	copy(cloned, flags)
	return cloned
}

// Register adds one hint with its required flags, forbidden flags and
// one-shot flag.
func (t *TutorialHintTrigger) Register(id string, required, forbidden []string, once bool) error {
	if id == "" || !validateFlags(required) || !validateFlags(forbidden) {
		return ErrInvalidFlags
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.maxHints <= 0 || len(t.hints) >= t.maxHints {
		return ErrHintLimit
	}
	if _, ok := t.index[id]; ok {
		return ErrHintExists
	}

	for _, flag := range required {
		for _, blocked := range forbidden {
			if flag == blocked {
				return ErrInvalidFlags
			}
		}
	}

	record := &hintRecord{
		id:        id,
		required:  cloneStrings(required),
		forbidden: cloneStrings(forbidden),
		once:      once,
		sequence:  t.nextSeq,
	}
	t.nextSeq++
	t.hints = append(t.hints, record)
	t.index[id] = record
	return nil
}

// stateHas reports whether flag is present in the read-only state snapshot.
// Absent keys and explicitly false values both count as "not present".
func stateHas(state StateFlags, flag string) bool {
	return state[flag]
}

// evaluateLocked decides whether a hint may trigger. The caller must hold the
// lock; the state snapshot is only ever read.
func (t *TutorialHintTrigger) evaluateLocked(record *hintRecord, state StateFlags) (triggerable bool, missing, hit []string) {
	for _, flag := range record.required {
		if !stateHas(state, flag) {
			missing = append(missing, flag)
		}
	}
	for _, flag := range record.forbidden {
		if stateHas(state, flag) {
			hit = append(hit, flag)
		}
	}
	triggerable = len(missing) == 0 && len(hit) == 0 &&
		!(record.once && record.shown)
	return triggerable, missing, hit
}

// Evaluate returns the identifiers of the hints that may trigger for the
// given state snapshot, in registration order.
func (t *TutorialHintTrigger) Evaluate(state StateFlags) []string {
	t.mu.RLock()
	defer t.mu.RUnlock()

	names := make([]string, 0, len(t.hints))
	for _, record := range t.hints {
		triggerable, _, _ := t.evaluateLocked(record, state)
		if triggerable {
			names = append(names, record.id)
		}
	}
	return names
}

// Explain reports why one hint would or would not trigger for the given state
// snapshot.
func (t *TutorialHintTrigger) Explain(id string, state StateFlags) (Verdict, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	record, ok := t.index[id]
	if !ok {
		return Verdict{}, ErrHintUnknown
	}

	triggerable, missing, hit := t.evaluateLocked(record, state)
	if missing == nil {
		missing = []string{}
	}
	if hit == nil {
		hit = []string{}
	}
	return Verdict{
		Triggerable:     triggerable,
		MissingRequired: missing,
		HitForbidden:    hit,
		Shown:           record.shown,
		Once:            record.once,
	}, nil
}

// MarkShown records that a hint has been displayed at the given logical tick.
func (t *TutorialHintTrigger) MarkShown(id string, tick int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	record, ok := t.index[id]
	if !ok {
		return ErrHintUnknown
	}
	record.shown = true
	if tick > record.lastShownTick {
		record.lastShownTick = tick
	}
	return nil
}

// Reset clears the display record of a registered hint.
func (t *TutorialHintTrigger) Reset(id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	record, ok := t.index[id]
	if !ok {
		return ErrHintUnknown
	}
	record.shown = false
	record.lastShownTick = 0
	return nil
}

// Shown reports whether a hint has been displayed.
func (t *TutorialHintTrigger) Shown(id string) (bool, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	record, ok := t.index[id]
	if !ok {
		return false, ErrHintUnknown
	}
	return record.shown, nil
}

// Hints returns a detached view of every registered hint in registration
// order.
func (t *TutorialHintTrigger) Hints() []HintView {
	t.mu.RLock()
	defer t.mu.RUnlock()

	views := make([]HintView, 0, len(t.hints))
	for _, record := range t.hints {
		views = append(views, HintView{
			ID:            record.id,
			Required:      cloneStrings(record.required),
			Forbidden:     cloneStrings(record.forbidden),
			Once:          record.once,
			Shown:         record.shown,
			LastShownTick: record.lastShownTick,
			Sequence:      record.sequence,
		})
	}
	return views
}

// snapshotHint is the on-disk representation of one stored hint.
type snapshotHint struct {
	ID            string   `json:"id"`
	Required      []string `json:"required"`
	Forbidden     []string `json:"forbidden"`
	Once          bool     `json:"once"`
	Shown         bool     `json:"shown"`
	LastShownTick int64    `json:"last_shown_tick"`
	Sequence      int      `json:"sequence"`
}

// snapshotPayload is the complete serializable state of a trigger.
type snapshotPayload struct {
	Version  int            `json:"version"`
	MaxHints int            `json:"max_hints"`
	NextSeq  int            `json:"next_seq"`
	Hints    []snapshotHint `json:"hints"`
}

// Snapshot serializes the registered hints and their display records.
func (t *TutorialHintTrigger) Snapshot() ([]byte, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	payload := snapshotPayload{
		Version:  CurrentSnapshotVersion,
		MaxHints: t.maxHints,
		NextSeq:  t.nextSeq,
		Hints:    make([]snapshotHint, 0, len(t.hints)),
	}
	for _, record := range t.hints {
		payload.Hints = append(payload.Hints, snapshotHint{
			ID:            record.id,
			Required:      cloneStrings(record.required),
			Forbidden:     cloneStrings(record.forbidden),
			Once:          record.once,
			Shown:         record.shown,
			LastShownTick: record.lastShownTick,
			Sequence:      record.sequence,
		})
	}
	return json.Marshal(payload)
}

// Restore replaces the registered hints and display records with the
// snapshot content. Malformed snapshots leave the current state untouched.
func (t *TutorialHintTrigger) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Version != CurrentSnapshotVersion {
		return ErrInvalidSnapshot
	}
	if payload.MaxHints <= 0 {
		return ErrInvalidSnapshot
	}

	records := make([]*hintRecord, 0, len(payload.Hints))
	index := make(map[string]*hintRecord, len(payload.Hints))
	maxSeq := 0

	for _, entry := range payload.Hints {
		if entry.ID == "" || !validateFlags(entry.Required) || !validateFlags(entry.Forbidden) {
			return ErrInvalidSnapshot
		}
		if entry.Sequence <= 0 {
			return ErrInvalidSnapshot
		}
		if _, duplicate := index[entry.ID]; duplicate {
			return ErrInvalidSnapshot
		}
		for _, flag := range entry.Required {
			for _, blocked := range entry.Forbidden {
				if flag == blocked {
					return ErrInvalidSnapshot
				}
			}
		}
		if !entry.Shown && entry.LastShownTick != 0 {
			return ErrInvalidSnapshot
		}

		record := &hintRecord{
			id:            entry.ID,
			required:      cloneStrings(entry.Required),
			forbidden:     cloneStrings(entry.Forbidden),
			once:          entry.Once,
			shown:         entry.Shown,
			lastShownTick: entry.LastShownTick,
			sequence:      entry.Sequence,
		}
		records = append(records, record)
		index[entry.ID] = record
		if entry.Sequence > maxSeq {
			maxSeq = entry.Sequence
		}
	}

	if payload.NextSeq <= maxSeq {
		return ErrInvalidSnapshot
	}

	t.mu.Lock()
	t.maxHints = payload.MaxHints
	t.nextSeq = payload.NextSeq
	t.hints = records
	t.index = index
	t.mu.Unlock()
	return nil
}

// Stats summarizes the registered hints by display and one-shot state.
func (t *TutorialHintTrigger) Stats() HintStats {
	t.mu.RLock()
	defer t.mu.RUnlock()

	stats := HintStats{
		Hints:    len(t.hints),
		MaxHints: t.maxHints,
	}
	for _, record := range t.hints {
		if record.shown {
			stats.Shown++
		}
		if record.once {
			stats.Once++
		}
	}
	return stats
}
