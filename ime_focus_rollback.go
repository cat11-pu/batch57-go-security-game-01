package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var (
	// ErrOwnerUnknown reports a blank owner identity on a call that needs one.
	ErrOwnerUnknown = errors.New("owner identity is unknown")
	// ErrFocusHeld reports that a different owner currently holds the input
	// focus, so the caller may not touch the composition buffer.
	ErrFocusHeld = errors.New("input focus is held by another owner")
	// ErrNoFocus reports that nobody holds the input focus.
	ErrNoFocus = errors.New("no input focus is active")
	// ErrCompositionGone reports a composition number that was committed,
	// invalidated, released or never issued.
	ErrCompositionGone = errors.New("composition is no longer live")
	// ErrBufferLimit reports a non-positive limit or an append that crossed
	// the buffer budget.
	ErrBufferLimit = errors.New("composition buffer limit reached")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid input snapshot")
)

// ImeStats summarizes one rollback state: who holds the focus, how many
// compositions were started and the three running counters.
type ImeStats struct {
	Focus        string
	Compositions int
	Discarded    int
	Committed    int
	Commits      int
}

// ImeFocusRollback pairs the composition buffer with its focus owner. Only the
// current focus holder may append to, read or commit a composition; losing the
// focus always drops the half-composed text instead of submitting it. The type
// also keeps the buffer budget and the snapshot state.
type ImeFocusRollback struct {
	mu sync.Mutex

	limit       int
	focus       string
	composition int
	next        int
	voided      int
	buffers     map[string]string
	discarded   int
	committed   int
	commits     int
}

// NewImeFocusRollback creates a rollback state whose composition buffer may
// hold at most limit characters.
func NewImeFocusRollback(limit int) *ImeFocusRollback {
	if limit < 0 {
		limit = 0
	}
	return &ImeFocusRollback{
		limit:   limit,
		buffers: make(map[string]string),
	}
}

// Acquire takes the input focus for owner. Acquiring while the same owner
// already composes keeps one composition and drops the accumulated buffer;
// acquiring while another owner holds the focus fails with ErrFocusHeld.
func (r *ImeFocusRollback) Acquire(owner string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if owner == "" {
		return ErrOwnerUnknown
	}
	if r.focus != "" && r.focus != owner {
		return ErrFocusHeld
	}

	if r.focus == owner && r.composition != 0 {
		r.discarded += charCount(r.buffers[owner])
		r.buffers[owner] = ""
		return nil
	}

	r.focus = owner
	r.next++
	r.composition = r.next
	r.buffers[owner] = ""
	return nil
}

// Release gives the focus back. An owner that does not hold the focus gets
// ErrFocusHeld, and releasing with no focus gets ErrNoFocus. A release always
// discards the uncommitted buffer instead of submitting it.
func (r *ImeFocusRollback) Release(owner string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if owner == "" {
		return ErrOwnerUnknown
	}
	if r.focus == "" {
		return ErrNoFocus
	}
	if r.focus != owner {
		return ErrFocusHeld
	}

	r.discarded += r.voidComposition(owner)
	r.focus = ""
	return nil
}

// Append extends the composition of owner with text. Appends beyond the buffer
// budget keep only the newest characters and report ErrBufferLimit.
func (r *ImeFocusRollback) Append(owner, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if owner == "" {
		return ErrOwnerUnknown
	}
	if r.focus == "" {
		return ErrNoFocus
	}
	if r.focus != owner {
		return ErrFocusHeld
	}
	if r.composition == 0 {
		return ErrCompositionGone
	}

	runes := []rune(r.buffers[owner] + text)
	if len(runes) > r.limit {
		overflow := len(runes) - r.limit
		r.discarded += overflow
		runes = runes[overflow:]
		r.buffers[owner] = string(runes)
		return ErrBufferLimit
	}
	r.buffers[owner] = string(runes)
	return nil
}

// Buffer reports the current composition text of owner.
func (r *ImeFocusRollback) Buffer(owner string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if owner == "" {
		return "", ErrOwnerUnknown
	}
	if r.focus == "" {
		return "", ErrNoFocus
	}
	if r.focus != owner {
		return "", ErrFocusHeld
	}
	return r.buffers[owner], nil
}

// Commit returns the whole composition text of owner, clears the buffer and
// closes the composition so the same number can never be committed twice.
func (r *ImeFocusRollback) Commit(owner string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if owner == "" {
		return "", ErrOwnerUnknown
	}
	if r.focus == "" {
		if _, known := r.buffers[owner]; known {
			return "", ErrCompositionGone
		}
		return "", ErrNoFocus
	}
	if r.focus != owner {
		return "", ErrFocusHeld
	}
	if r.composition == 0 {
		return "", ErrCompositionGone
	}

	text := r.buffers[owner]
	r.voidComposition(owner)
	r.committed += charCount(text)
	r.commits++
	return text, nil
}

// Invalidate voids the live composition of owner, clears the buffer and
// reports how many characters were dropped. The focus stays with owner.
func (r *ImeFocusRollback) Invalidate(owner string) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if owner == "" || r.focus == "" || r.focus != owner || r.composition == 0 {
		return 0
	}

	dropped := r.voidComposition(owner)
	r.discarded += dropped
	return dropped
}

// FocusOwnerOf reports the owner that was holding the focus when the given
// composition number was issued.
func (r *ImeFocusRollback) FocusOwnerOf(compID int) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.focus == "" || r.composition == 0 || compID != r.composition {
		return "", ErrCompositionGone
	}
	return r.focus, nil
}

// CompositionOf reports the live composition number of owner.
func (r *ImeFocusRollback) CompositionOf(owner string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if owner == "" {
		return 0, ErrOwnerUnknown
	}
	if r.focus == "" {
		return 0, ErrNoFocus
	}
	if r.focus != owner {
		return 0, ErrFocusHeld
	}
	if r.composition == 0 {
		return 0, ErrCompositionGone
	}
	return r.composition, nil
}

// SetLimit replaces the buffer budget for later appends. Only positive values
// are accepted; a non-positive value leaves the current budget untouched.
func (r *ImeFocusRollback) SetLimit(n int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if n <= 0 {
		return ErrBufferLimit
	}
	r.limit = n
	return nil
}

// Snapshot serializes the focus owner, the live composition number, the void
// watermark, the per-owner buffers and the three counters.
func (r *ImeFocusRollback) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	buffers := make(map[string]string, len(r.buffers))
	for owner, text := range r.buffers {
		buffers[owner] = text
	}
	return json.Marshal(imeSnapshot{
		Limit:       r.limit,
		Focus:       r.focus,
		Composition: r.composition,
		Next:        r.next,
		Voided:      r.voided,
		Buffers:     buffers,
		Discarded:   r.discarded,
		Committed:   r.committed,
		Commits:     r.commits,
	})
}

// Restore replaces the state with the snapshot content. Malformed data must
// leave the current state untouched.
func (r *ImeFocusRollback) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrInvalidSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.limit = state.Limit
	r.focus = state.Focus
	r.composition = state.Composition
	r.next = state.Next
	r.voided = state.Voided
	r.buffers = make(map[string]string, len(state.Buffers))
	for owner, text := range state.Buffers {
		r.buffers[owner] = text
	}
	r.discarded = state.Discarded
	r.committed = state.Committed
	r.commits = state.Commits
	return nil
}

// Stats summarizes the focus owner, the number of started compositions and
// the discarded, committed and commit counters.
func (r *ImeFocusRollback) Stats() ImeStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	return ImeStats{
		Focus:        r.focus,
		Compositions: r.next,
		Discarded:    r.discarded,
		Committed:    r.committed,
		Commits:      r.commits,
	}
}

func (r *ImeFocusRollback) voidComposition(owner string) int {
	dropped := charCount(r.buffers[owner])
	if r.composition != 0 {
		if r.composition > r.voided {
			r.voided = r.composition
		}
		r.composition = 0
	}
	r.buffers[owner] = ""
	return dropped
}

func charCount(text string) int {
	return len([]rune(text))
}

type imeSnapshot struct {
	Limit       int               `json:"limit"`
	Focus       string            `json:"focus"`
	Composition int               `json:"composition"`
	Next        int               `json:"next"`
	Voided      int               `json:"voided"`
	Buffers     map[string]string `json:"buffers"`
	Discarded   int               `json:"discarded"`
	Committed   int               `json:"committed"`
	Commits     int               `json:"commits"`
}

var imeSnapshotFields = [...]string{
	"limit",
	"focus",
	"composition",
	"next",
	"voided",
	"buffers",
	"discarded",
	"committed",
	"commits",
}

func decodeSnapshot(data []byte) (imeSnapshot, error) {
	var zero imeSnapshot
	if len(data) == 0 {
		return zero, ErrInvalidSnapshot
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || len(fields) == 0 {
		return zero, ErrInvalidSnapshot
	}
	for key := range fields {
		if !isSnapshotField(key) {
			return zero, ErrInvalidSnapshot
		}
	}
	for _, key := range imeSnapshotFields {
		if _, ok := fields[key]; !ok {
			return zero, ErrInvalidSnapshot
		}
	}

	var state imeSnapshot
	if err := json.Unmarshal(data, &state); err != nil {
		return zero, ErrInvalidSnapshot
	}
	if !validSnapshot(state) {
		return zero, ErrInvalidSnapshot
	}
	return state, nil
}

func isSnapshotField(key string) bool {
	for _, field := range imeSnapshotFields {
		if key == field {
			return true
		}
	}
	return false
}

func validSnapshot(state imeSnapshot) bool {
	if state.Limit < 0 ||
		state.Next < 0 ||
		state.Voided < 0 ||
		state.Voided > state.Next ||
		state.Composition < 0 ||
		state.Composition > state.Next ||
		state.Buffers == nil ||
		state.Discarded < 0 ||
		state.Committed < 0 ||
		state.Commits < 0 {
		return false
	}

	if state.Focus == "" {
		if state.Composition != 0 {
			return false
		}
	} else {
		if state.Next == 0 {
			return false
		}
		if _, ok := state.Buffers[state.Focus]; !ok {
			return false
		}
	}

	for owner, text := range state.Buffers {
		if owner == "" {
			return false
		}
		if text != "" {
			if state.Focus != owner || state.Composition == 0 {
				return false
			}
		}
	}

	if state.Composition == 0 {
		if state.Voided != state.Next {
			return false
		}
	} else {
		if state.Composition != state.Next || state.Composition <= state.Voided {
			return false
		}
	}
	return true
}
