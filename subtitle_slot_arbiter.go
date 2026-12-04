// Package task models a subtitle slot arbiter. Every display slot carries at
// most one cue per frame, a higher priority cue may only take a slot after the
// current occupant has reached the configured minimum readable frame count, and
// a snapshot keeps occupancy, shown frames and outstanding budget so a resumed
// frame matches the interrupted one.
package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	// ErrInvalidWindow reports an illegal slot size or an illegal readable
	// frame budget.
	ErrInvalidWindow = errors.New("SSA_INVALID_WINDOW")
	// ErrSlotConflict reports a repeated registration of the same slot id.
	ErrSlotConflict = errors.New("SSA_SLOT_CONFLICT")
	// ErrSlotNotFound reports an operation on a slot that was never added.
	ErrSlotNotFound = errors.New("SSA_SLOT_NOT_FOUND")
	// ErrCueDuplicate reports a repeated submission of the same cue id.
	ErrCueDuplicate = errors.New("SSA_CUE_DUPLICATE")
	// ErrCueNotFound reports an unknown cue, or a cue that is not the current
	// occupant of the addressed slot.
	ErrCueNotFound = errors.New("SSA_CUE_NOT_FOUND")
	// ErrBudgetExhausted reports a submission that exceeds the number of cues
	// the arbiter can hold at once.
	ErrBudgetExhausted = errors.New("SSA_BUDGET_EXHAUSTED")
	// ErrForcedProtected reports a preemption attempt against a forced cue.
	ErrForcedProtected = errors.New("SSA_FORCED_PROTECTED")
	// ErrInvalidSnapshot reports a snapshot that cannot be restored.
	ErrInvalidSnapshot = errors.New("SSA_INVALID_SNAPSHOT")
)

// Configuration defaults and cue states.
const (
	// DefaultMinReadTicks is used when Config.MinReadTicks is not positive.
	DefaultMinReadTicks = 2
	// DefaultMaxPerFrame is used when Config.MaxPerFrame is not positive.
	DefaultMaxPerFrame = 1
	// DefaultWindowTicks is used when Config.WindowTicks is not positive.
	DefaultWindowTicks = 8
	// DefaultMaxCues is used when Config.MaxCues is not positive.
	DefaultMaxCues = 64

	StatePending  = "pending"
	StateShowing  = "showing"
	StateDeferred = "deferred"
	StateDone     = "done"

	snapshotVersion = 1
)

// Config carries the readable budget policy of one arbiter.
type Config struct {
	// MinReadTicks is the number of frames a cue must already have shown
	// before a higher priority cue may take its slot.
	MinReadTicks int
	// MaxPerFrame is the total number of cues displayed in one frame across
	// every slot.
	MaxPerFrame int
	// WindowTicks is the number of frames, counted from the arrival frame, in
	// which a cue may still be displayed.
	WindowTicks int
	// MaxCues is the number of not yet finished cues the arbiter holds.
	MaxCues int
}

// Cue is one subtitle submission.
type Cue struct {
	ID       string
	SlotID   string
	Priority int
	Forced   bool
	Length   int
	Arrival  int
}

// CueView is the outward view of one cue's readable budget account.
type CueView struct {
	ID        string
	SlotID    string
	Priority  int
	Forced    bool
	Arrival   int
	Length    int
	Shown     int
	Remaining int
	Unfilled  int
	State     string
}

// Display is one cue shown in one slot on one frame.
type Display struct {
	Tick     int
	SlotID   string
	CueID    string
	Priority int
	Forced   bool
	Shown    int
}

type slotState struct {
	id       string
	rows     int
	cols     int
	occupant string
}

type cueState struct {
	cue      Cue
	shown    int
	unfilled int
	state    string
	seq      int
}

func (c *cueState) remaining() int {
	r := c.cue.Length - c.shown - c.unfilled
	if r < 0 {
		return 0
	}
	return r
}

func (c *cueState) windowEnd(cfg Config) int {
	return c.cue.Arrival + cfg.WindowTicks - 1
}

// snapshotData is the on-wire representation of the whole arbiter state.
type snapshotData struct {
	Version  int            `json:"version"`
	LastTick int            `json:"last_tick"`
	Slots    []slotSnapshot `json:"slots"`
	Cues     []cueSnapshot  `json:"cues"`
}

type slotSnapshot struct {
	ID       string `json:"id"`
	Rows     int    `json:"rows"`
	Cols     int    `json:"cols"`
	Occupant string `json:"occupant"`
}

type cueSnapshot struct {
	ID       string `json:"id"`
	SlotID   string `json:"slot_id"`
	Priority int    `json:"priority"`
	Forced   bool   `json:"forced"`
	Length   int    `json:"length"`
	Arrival  int    `json:"arrival"`
	Shown    int    `json:"shown"`
	Unfilled int    `json:"unfilled"`
	State    string `json:"state"`
	Seq      int    `json:"seq"`
}

// SubtitleSlotArbiter schedules cues onto display slots.
type SubtitleSlotArbiter struct {
	cfg      Config
	mu       sync.Mutex
	slots    map[string]*slotState
	cues     map[string]*cueState
	lastTick int
	seq      int
}

// NewSubtitleSlotArbiter builds an arbiter with the given policy.
func NewSubtitleSlotArbiter(cfg Config) *SubtitleSlotArbiter {
	return &SubtitleSlotArbiter{
		cfg:   normalizeConfig(cfg),
		slots: make(map[string]*slotState),
		cues:  make(map[string]*cueState),
	}
}

func normalizeConfig(cfg Config) Config {
	if cfg.MinReadTicks <= 0 {
		cfg.MinReadTicks = DefaultMinReadTicks
	}
	if cfg.MaxPerFrame <= 0 {
		cfg.MaxPerFrame = DefaultMaxPerFrame
	}
	if cfg.WindowTicks <= 0 {
		cfg.WindowTicks = DefaultWindowTicks
	}
	if cfg.MaxCues <= 0 {
		cfg.MaxCues = DefaultMaxCues
	}
	return cfg
}

// rankBefore implements the fixed competition order: higher priority first,
// earlier arrival frame first, then lexicographic cue id.
func rankBefore(x, y *cueState) bool {
	if x.cue.Priority != y.cue.Priority {
		return x.cue.Priority > y.cue.Priority
	}
	if x.cue.Arrival != y.cue.Arrival {
		return x.cue.Arrival < y.cue.Arrival
	}
	return x.cue.ID < y.cue.ID
}

func viewRankBefore(x, y CueView) bool {
	if x.Priority != y.Priority {
		return x.Priority > y.Priority
	}
	if x.Arrival != y.Arrival {
		return x.Arrival < y.Arrival
	}
	return x.ID < y.ID
}

func (a *SubtitleSlotArbiter) sortedSlotIDs() []string {
	ids := make([]string, 0, len(a.slots))
	for id := range a.slots {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func (a *SubtitleSlotArbiter) sortedCueIDs() []string {
	ids := make([]string, 0, len(a.cues))
	for id := range a.cues {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// AddSlot registers one display slot.
func (a *SubtitleSlotArbiter) AddSlot(id string, rows, cols int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if id == "" || rows <= 0 || cols <= 0 {
		return ErrInvalidWindow
	}
	if _, exists := a.slots[id]; exists {
		return ErrSlotConflict
	}
	a.slots[id] = &slotState{id: id, rows: rows, cols: cols}
	return nil
}

// Submit registers one cue for a later frame.
func (a *SubtitleSlotArbiter) Submit(cue Cue) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if cue.Length <= 0 {
		return ErrInvalidWindow
	}
	if _, ok := a.slots[cue.SlotID]; !ok {
		return ErrSlotNotFound
	}
	if _, exists := a.cues[cue.ID]; exists {
		return ErrCueDuplicate
	}
	active := 0
	for _, c := range a.cues {
		if c.state != StateDone {
			active++
		}
	}
	if active >= a.cfg.MaxCues {
		return ErrBudgetExhausted
	}
	a.seq++
	a.cues[cue.ID] = &cueState{cue: cue, state: StatePending, seq: a.seq}
	return nil
}

// Advance moves to the given frame and returns the cues displayed on it.
func (a *SubtitleSlotArbiter) Advance(tick int) ([]Display, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.lastTick = tick
	cfg := a.cfg

	// Settle cues whose readable window has closed: the budget that can no
	// longer be served is recorded as unfilled debt instead of being dropped.
	for _, id := range a.sortedCueIDs() {
		c := a.cues[id]
		if c.state == StateDone {
			continue
		}
		if tick > c.windowEnd(cfg) {
			c.unfilled += c.remaining()
			c.state = StateDone
			if slot := a.slots[c.cue.SlotID]; slot != nil && slot.occupant == c.cue.ID {
				slot.occupant = ""
			}
		}
	}

	type slotWinner struct {
		slotID string
		cue    *cueState
	}
	winners := make([]slotWinner, 0, len(a.slots))
	for _, slotID := range a.sortedSlotIDs() {
		slot := a.slots[slotID]
		if winner := a.arbitrateSlot(slot, tick, cfg); winner != nil {
			winners = append(winners, slotWinner{slotID: slotID, cue: winner})
		}
	}

	// The per-frame cap is applied over the fixed global order; losers stay
	// unoccupied and waiting for a later frame.
	sort.SliceStable(winners, func(i, j int) bool {
		return rankBefore(winners[i].cue, winners[j].cue)
	})
	displayed := winners
	if len(winners) > cfg.MaxPerFrame {
		displayed = winners[:cfg.MaxPerFrame]
	}

	// Commit the frame as one unit: occupancy handoff, shown budget and
	// completion accounting are all derived from the final displayed set.
	displays := make([]Display, 0, len(displayed))
	for _, w := range displayed {
		slot := a.slots[w.slotID]
		c := w.cue
		if slot.occupant != c.cue.ID {
			if oldID := slot.occupant; oldID != "" {
				if old := a.cues[oldID]; old != nil {
					old.state = StateDeferred
				}
			}
			slot.occupant = c.cue.ID
		}
		c.state = StateShowing
		c.shown++
		displays = append(displays, Display{
			Tick:     tick,
			SlotID:   w.slotID,
			CueID:    c.cue.ID,
			Priority: c.cue.Priority,
			Forced:   c.cue.Forced,
			Shown:    c.shown,
		})
		if c.remaining() == 0 {
			c.state = StateDone
			if slot.occupant == c.cue.ID {
				slot.occupant = ""
			}
		}
	}
	return displays, nil
}

// arbitrateSlot picks the single cue that may use slot on this frame. The
// current occupant keeps the slot unless a higher priority, non-forced
// challenger has cleared the minimum readable-frame gate; a free slot is
// decided by the fixed candidate order.
func (a *SubtitleSlotArbiter) arbitrateSlot(slot *slotState, tick int, cfg Config) *cueState {
	occupantID := slot.occupant
	if occupantID != "" {
		occupant := a.cues[occupantID]
		if occupant == nil || occupant.state == StateDone {
			slot.occupant = ""
			occupantID = ""
		}
	}

	candidates := make([]*cueState, 0)
	for _, id := range a.sortedCueIDs() {
		c := a.cues[id]
		if c.state == StateDone || c.cue.SlotID != slot.id {
			continue
		}
		if tick < c.cue.Arrival || tick > c.windowEnd(cfg) {
			continue
		}
		candidates = append(candidates, c)
	}

	if occupantID != "" {
		occupant := a.cues[occupantID]
		var challenger *cueState
		for _, c := range candidates {
			if c.cue.ID == occupantID || !canPreempt(occupant, c, cfg) {
				continue
			}
			if challenger == nil || rankBefore(c, challenger) {
				challenger = c
			}
		}
		if challenger != nil {
			return challenger
		}
		return occupant
	}

	var winner *cueState
	for _, c := range candidates {
		if winner == nil || rankBefore(c, winner) {
			winner = c
		}
	}
	return winner
}

// canPreempt reports whether challenger may take the slot from occupant on the
// current frame.
func canPreempt(occupant, challenger *cueState, cfg Config) bool {
	if occupant.cue.Forced {
		return false
	}
	if challenger.cue.Forced {
		return false
	}
	if challenger.cue.Priority <= occupant.cue.Priority {
		return false
	}
	return occupant.shown >= cfg.MinReadTicks
}

// Preempt hands the addressed slot to the given cue atomically. Forced
// occupants are protected and the previous occupant keeps its shown budget.
func (a *SubtitleSlotArbiter) Preempt(slotID, cueID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.slots[slotID]
	if !ok {
		return ErrSlotNotFound
	}
	cue, ok := a.cues[cueID]
	if !ok || cue.state == StateDone || cue.cue.SlotID != slotID {
		return ErrCueNotFound
	}
	if slot.occupant == cueID {
		return nil
	}
	if oldID := slot.occupant; oldID != "" {
		old := a.cues[oldID]
		if old == nil {
			slot.occupant = ""
		} else {
			if old.cue.Forced {
				return ErrForcedProtected
			}
			old.state = StateDeferred
			slot.occupant = cueID
			cue.state = StateShowing
			return nil
		}
	}
	slot.occupant = cueID
	cue.state = StateShowing
	return nil
}

// Release frees the slot only when the given cue is its current occupant.
func (a *SubtitleSlotArbiter) Release(slotID, cueID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.slots[slotID]
	if !ok {
		return ErrSlotNotFound
	}
	if slot.occupant != cueID {
		return ErrCueNotFound
	}
	slot.occupant = ""
	if cue := a.cues[cueID]; cue != nil && cue.state == StateShowing {
		cue.state = StateDeferred
	}
	return nil
}

// Remaining reports the readable frames still owed to the cue.
func (a *SubtitleSlotArbiter) Remaining(cueID string) (int, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	cue, ok := a.cues[cueID]
	if !ok {
		return 0, false
	}
	return cue.remaining(), true
}

// Occupant reports the cue currently holding the slot.
func (a *SubtitleSlotArbiter) Occupant(slotID string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	slot, ok := a.slots[slotID]
	if !ok || slot.occupant == "" {
		return "", false
	}
	return slot.occupant, true
}

// SetPriority changes the priority of a registered cue.
func (a *SubtitleSlotArbiter) SetPriority(cueID string, p int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	cue, ok := a.cues[cueID]
	if !ok {
		return ErrCueNotFound
	}
	cue.cue.Priority = p
	return nil
}

// Pending reports the cues waiting for a slot plus settled cues that still
// carry frames recorded as unfilled.
func (a *SubtitleSlotArbiter) Pending() []CueView {
	a.mu.Lock()
	defer a.mu.Unlock()

	views := make([]CueView, 0, len(a.cues))
	for _, id := range a.sortedCueIDs() {
		c := a.cues[id]
		waiting := c.state == StatePending || c.state == StateDeferred
		shortchanged := c.state == StateDone && c.unfilled > 0
		if !waiting && !shortchanged {
			continue
		}
		views = append(views, CueView{
			ID:        c.cue.ID,
			SlotID:    c.cue.SlotID,
			Priority:  c.cue.Priority,
			Forced:    c.cue.Forced,
			Arrival:   c.cue.Arrival,
			Length:    c.cue.Length,
			Shown:     c.shown,
			Remaining: c.remaining(),
			Unfilled:  c.unfilled,
			State:     c.state,
		})
	}
	sort.SliceStable(views, func(i, j int) bool {
		return viewRankBefore(views[i], views[j])
	})
	return views
}

// Snapshot serialises occupancy, shown frames and outstanding budget.
func (a *SubtitleSlotArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := snapshotData{Version: snapshotVersion, LastTick: a.lastTick}
	for _, id := range a.sortedSlotIDs() {
		slot := a.slots[id]
		snap.Slots = append(snap.Slots, slotSnapshot{
			ID:       slot.id,
			Rows:     slot.rows,
			Cols:     slot.cols,
			Occupant: slot.occupant,
		})
	}
	for _, id := range a.sortedCueIDs() {
		c := a.cues[id]
		snap.Cues = append(snap.Cues, cueSnapshot{
			ID:       c.cue.ID,
			SlotID:   c.cue.SlotID,
			Priority: c.cue.Priority,
			Forced:   c.cue.Forced,
			Length:   c.cue.Length,
			Arrival:  c.cue.Arrival,
			Shown:    c.shown,
			Unfilled: c.unfilled,
			State:    c.state,
			Seq:      c.seq,
		})
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole state with a validated snapshot. Any invalid
// payload leaves the current occupancy and accounts untouched.
func (a *SubtitleSlotArbiter) Restore(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}

	slots := make(map[string]*slotState, len(snap.Slots))
	for _, ss := range snap.Slots {
		if ss.ID == "" || ss.Rows <= 0 || ss.Cols <= 0 {
			return ErrInvalidSnapshot
		}
		if _, duplicate := slots[ss.ID]; duplicate {
			return ErrInvalidSnapshot
		}
		slots[ss.ID] = &slotState{id: ss.ID, rows: ss.Rows, cols: ss.Cols, occupant: ss.Occupant}
	}

	cues := make(map[string]*cueState, len(snap.Cues))
	maxSeq := 0
	for _, cs := range snap.Cues {
		if cs.ID == "" || cs.Length <= 0 || cs.Shown < 0 || cs.Unfilled < 0 {
			return ErrInvalidSnapshot
		}
		if cs.Shown+cs.Unfilled > cs.Length {
			return ErrInvalidSnapshot
		}
		if _, ok := slots[cs.SlotID]; !ok {
			return ErrInvalidSnapshot
		}
		if _, duplicate := cues[cs.ID]; duplicate {
			return ErrInvalidSnapshot
		}
		switch cs.State {
		case StatePending, StateShowing, StateDeferred, StateDone:
		default:
			return ErrInvalidSnapshot
		}
		cues[cs.ID] = &cueState{
			cue: Cue{
				ID:       cs.ID,
				SlotID:   cs.SlotID,
				Priority: cs.Priority,
				Forced:   cs.Forced,
				Length:   cs.Length,
				Arrival:  cs.Arrival,
			},
			shown:    cs.Shown,
			unfilled: cs.Unfilled,
			state:    cs.State,
			seq:      cs.Seq,
		}
		if cs.Seq > maxSeq {
			maxSeq = cs.Seq
		}
	}

	for _, ss := range snap.Slots {
		if ss.Occupant == "" {
			continue
		}
		occupant, ok := cues[ss.Occupant]
		if !ok || occupant.cue.SlotID != ss.ID || occupant.state == StateDone {
			return ErrInvalidSnapshot
		}
	}
	for _, cs := range snap.Cues {
		c := cues[cs.ID]
		slot := slots[cs.SlotID]
		if c.state == StateShowing && slot.occupant != cs.ID {
			return ErrInvalidSnapshot
		}
		if slot.occupant == cs.ID && c.state != StateShowing {
			return ErrInvalidSnapshot
		}
	}

	a.slots = slots
	a.cues = cues
	a.lastTick = snap.LastTick
	a.seq = maxSeq
	return nil
}
