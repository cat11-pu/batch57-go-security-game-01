// Package task models the display-slot budget shared by several subtitle
// language tracks. A primary language draws a base readable budget first,
// every secondary language can only use what is left, a primary switch must
// not recompute frames that were already displayed, and a saved state keeps
// the per-track occupancy and the budget balance.
package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrTrackDuplicate reports a track number that was already added.
	ErrTrackDuplicate = errors.New("subtitle track already added")
	// ErrTrackNotFound reports an operation on a track that was never added
	// or that is deactivated.
	ErrTrackNotFound = errors.New("subtitle track not found")
	// ErrPrimaryMissing reports an allocation without a usable primary track.
	ErrPrimaryMissing = errors.New("primary subtitle track is not set")
	// ErrBudgetExceeded reports a secondary request that exceeds the frame
	// budget while not even the single-line readable floor still fits.
	ErrBudgetExceeded = errors.New("frame slot budget exceeded")
	// ErrCueNotFound reports an unknown cue, or a cue that the addressed
	// track does not hold as a live allocation.
	ErrCueNotFound = errors.New("subtitle cue not found")
	// ErrCueClipped reports a cue that was compressed to zero frames and
	// therefore could not reach the readable floor.
	ErrCueClipped = errors.New("subtitle cue clipped to zero frames")
	// ErrInvalidSnapshot reports state data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid subtitle arbiter state")
	// ErrCueDuplicate reports a cue number already submitted on the track.
	ErrCueDuplicate = errors.New("subtitle cue already submitted")
	// ErrInvalidCue reports an empty number, rows outside the allowed range,
	// a frame count below the readable floor or a negative start frame.
	ErrInvalidCue = errors.New("invalid subtitle cue")
	// ErrInvalidTrack reports a blank track number.
	ErrInvalidTrack = errors.New("invalid subtitle track id")
	// ErrInvalidTick reports a negative frame number.
	ErrInvalidTick = errors.New("invalid frame number")
)

// Defaults applied when the configuration leaves a value unset.
const (
	DefaultSlotBudget     = 24
	DefaultPrimaryReserve = 12
	DefaultMinReadFrames  = 2
	DefaultMaxRows        = 2

	stateVersion = 1
)

// Cue states. A submitted cue waits as pending, becomes showing once it holds
// display units, and ends released or clipped.
const (
	CuePending  = "pending"
	CueShowing  = "showing"
	CueReleased = "released"
	CueClipped  = "clipped"
)

// Config carries the frame budget of one display slot and the policy values
// of the allocation. A zero field falls back to its default.
type Config struct {
	// SlotBudget is the total row-frame budget available in one frame.
	SlotBudget int
	// PrimaryReserve is the base readable budget the primary track draws
	// before any secondary track is served.
	PrimaryReserve int
	// MinReadFrames is the single-line readable floor, counted in frames.
	MinReadFrames int
	// MaxRows is the largest row count a cue may ask for.
	MaxRows int
}

// Cue is one subtitle entry submitted on a language track.
type Cue struct {
	ID     string
	Text   string
	Start  int
	Frames int
	Rows   int
}

// Share is the display budget granted to one cue at one allocation. Cost is
// the row-frame count the grant takes from the frame budget.
type Share struct {
	TrackID string
	CueID   string
	Rows    int
	Frames  int
	Start   int
	Cost    int
}

// TrackView is the read-only view of one language track.
type TrackView struct {
	TrackID   string
	Primary   bool
	Active    bool
	Held      int
	Displayed int
	Pending   int
	Allocated int
}

// ArbiterStats summarizes the tracks and cues of one arbiter.
type ArbiterStats struct {
	Tracks    int
	Active    int
	Allocated int
	Clipped   int
	Released  int
	Displayed int
	Held      int
	Remaining int
}

// CueState is the serializable record of one cue.
type CueState struct {
	ID          string
	Text        string
	State       string
	Start       int
	Rows        int
	Frames      int
	GrantRows   int
	GrantFrames int
	Cost        int
	GrantTick   int
}

// TrackState is the serializable record of one track.
type TrackState struct {
	TrackID   string
	Active    bool
	Held      int
	Displayed int
	Cues      []CueState
}

// ArbiterState is the serializable state of one arbiter. Budget is the
// remaining frame budget at Tick.
type ArbiterState struct {
	Version int
	Primary string
	Tick    int
	Budget  int
	Tracks  []TrackState

	results   map[int][]Share
	remaining map[int]int
}

// SubtitleTrackArbiter arbitrates the display budget of several subtitle
// language tracks that share one frame slot.
type SubtitleTrackArbiter struct {
	mu sync.Mutex

	cfg     Config
	tracks  map[string]*trackRecord
	order   []string
	primary string

	lastTick       int
	hasTick        bool
	frameRemaining int
	results        map[int][]Share
	remaining      map[int]int
}

type trackRecord struct {
	id        string
	active    bool
	held      int
	displayed int
	cues      []*cueRecord
	byID      map[string]*cueRecord
}

type cueRecord struct {
	id          string
	text        string
	state       string
	start       int
	rows        int
	frames      int
	grantRows   int
	grantFrames int
	cost        int
	grantTick   int
}

type sharePlan struct {
	track *trackRecord
	cue   *cueRecord
	share Share
}

// NewSubtitleTrackArbiter creates an arbiter with the given frame budget and
// allocation policy.
func NewSubtitleTrackArbiter(cfg Config) *SubtitleTrackArbiter {
	cfg = normalizeConfig(cfg)
	return &SubtitleTrackArbiter{
		cfg:            cfg,
		tracks:         make(map[string]*trackRecord),
		frameRemaining: cfg.SlotBudget,
		results:        make(map[int][]Share),
		remaining:      make(map[int]int),
	}
}

// AddTrack adds one language track.
func (a *SubtitleTrackArbiter) AddTrack(trackID string) error {
	if strings.TrimSpace(trackID) == "" {
		return ErrInvalidTrack
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if _, ok := a.tracks[trackID]; ok {
		return ErrTrackDuplicate
	}
	a.tracks[trackID] = &trackRecord{
		id:     trackID,
		active: true,
		byID:   make(map[string]*cueRecord),
	}
	a.order = append(a.order, trackID)
	return nil
}

// SetPrimary makes one active track the primary language.
func (a *SubtitleTrackArbiter) SetPrimary(trackID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	tr, ok := a.tracks[trackID]
	if !ok || !tr.active {
		return ErrTrackNotFound
	}
	a.primary = trackID
	return nil
}

// Deactivate stops a track.
func (a *SubtitleTrackArbiter) Deactivate(trackID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	tr, ok := a.tracks[trackID]
	if !ok || !tr.active {
		return ErrTrackNotFound
	}
	tr.active = false
	if a.primary == trackID {
		a.primary = ""
	}
	return nil
}

// Submit registers one subtitle cue on a track.
func (a *SubtitleTrackArbiter) Submit(trackID string, cue Cue) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	tr, ok := a.activeTrack(trackID)
	if !ok {
		return ErrTrackNotFound
	}
	if strings.TrimSpace(cue.ID) == "" ||
		cue.Start < 0 ||
		cue.Frames < a.cfg.MinReadFrames ||
		cue.Rows < 1 ||
		cue.Rows > a.cfg.MaxRows {
		return ErrInvalidCue
	}
	if _, ok := tr.byID[cue.ID]; ok {
		return ErrCueDuplicate
	}

	record := &cueRecord{
		id:     cue.ID,
		text:   cue.Text,
		state:  CuePending,
		start:  cue.Start,
		rows:   cue.Rows,
		frames: cue.Frames,
	}
	tr.byID[cue.ID] = record
	tr.cues = append(tr.cues, record)
	return nil
}

// Allocate grants display budget for the given frame.
func (a *SubtitleTrackArbiter) Allocate(tick int) ([]Share, error) {
	if tick < 0 {
		return nil, ErrInvalidTick
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if a.hasTick {
		if tick < a.lastTick {
			if result, ok := a.results[tick]; ok {
				return cloneShares(result), nil
			}
			return nil, nil
		}
		if tick == a.lastTick {
			if result, ok := a.results[tick]; ok {
				return cloneShares(result), nil
			}
		}
	}

	primary, ok := a.tracks[a.primary]
	if a.primary == "" || !ok || !primary.active {
		return nil, ErrPrimaryMissing
	}

	var plans []sharePlan
	budget := a.cfg.SlotBudget

	primaryCues := a.eligibleCues(primary, tick)
	for _, cue := range primaryCues {
		plan, nextBudget, err := a.planGrant(primary, cue, budget)
		if err != nil {
			if errors.Is(err, ErrCueClipped) {
				cue.state = CueClipped
			}
			return nil, err
		}
		plans = append(plans, plan)
		budget = nextBudget
	}

	for _, trackID := range a.order {
		tr := a.tracks[trackID]
		if trackID == a.primary || !tr.active {
			continue
		}
		cues := a.eligibleCues(tr, tick)
		for _, cue := range cues {
			plan, nextBudget, err := a.planGrant(tr, cue, budget)
			if err != nil {
				if errors.Is(err, ErrCueClipped) {
					cue.state = CueClipped
				}
				return nil, err
			}
			plans = append(plans, plan)
			budget = nextBudget
		}
	}

	shares := make([]Share, len(plans))
	for i, plan := range plans {
		shares[i] = plan.share

		cue := plan.cue
		cue.state = CueShowing
		cue.grantRows = plan.share.Rows
		cue.grantFrames = plan.share.Frames
		cue.cost = plan.share.Cost
		cue.grantTick = tick

		plan.track.held += plan.share.Cost
		plan.track.displayed += plan.share.Frames
	}

	a.lastTick = tick
	a.hasTick = true
	a.frameRemaining = budget
	a.remaining[tick] = budget
	a.results[tick] = cloneShares(shares)
	return shares, nil
}

// Release returns the held budget of one allocated cue.
func (a *SubtitleTrackArbiter) Release(trackID, cueID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	tr, ok := a.activeTrack(trackID)
	if !ok {
		return ErrTrackNotFound
	}
	cue, ok := tr.byID[cueID]
	if !ok {
		return ErrCueNotFound
	}

	switch cue.state {
	case CueReleased:
		return nil
	case CueShowing:
	default:
		return ErrCueNotFound
	}

	tr.held -= cue.cost
	if tr.held < 0 {
		tr.held = 0
	}
	cue.state = CueReleased
	if frameBudget, ok := a.remaining[cue.grantTick]; ok {
		frameBudget += cue.cost
		if frameBudget > a.cfg.SlotBudget {
			frameBudget = a.cfg.SlotBudget
		}
		a.remaining[cue.grantTick] = frameBudget
		if cue.grantTick == a.lastTick {
			a.frameRemaining = frameBudget
		}
	}
	return nil
}

// Budget reports the row-frame units currently held by one track.
func (a *SubtitleTrackArbiter) Budget(trackID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	tr, ok := a.activeTrack(trackID)
	if !ok {
		return 0, ErrTrackNotFound
	}
	return tr.held, nil
}

// Remaining reports the frame budget still free at the given frame.
func (a *SubtitleTrackArbiter) Remaining(tick int) int {
	if tick < 0 {
		return 0
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	if frameBudget, ok := a.remaining[tick]; ok {
		return frameBudget
	}
	if !a.hasTick || tick != a.lastTick {
		return a.cfg.SlotBudget
	}
	return a.frameRemaining
}

// Tracks reports every track in insertion order.
func (a *SubtitleTrackArbiter) Tracks() []TrackView {
	a.mu.Lock()
	defer a.mu.Unlock()

	views := make([]TrackView, 0, len(a.order))
	for _, trackID := range a.order {
		tr := a.tracks[trackID]
		view := TrackView{
			TrackID:   tr.id,
			Primary:   tr.id == a.primary,
			Active:    tr.active,
			Held:      tr.held,
			Displayed: tr.displayed,
		}
		for _, cue := range tr.cues {
			switch cue.state {
			case CuePending:
				view.Pending++
			case CueShowing:
				view.Allocated++
			}
		}
		views = append(views, view)
	}
	return views
}

// Snapshot serializes the track occupancy and the budget balance.
func (a *SubtitleTrackArbiter) Snapshot() (ArbiterState, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	state := ArbiterState{
		Version:   stateVersion,
		Primary:   a.primary,
		Tick:      -1,
		Budget:    a.cfg.SlotBudget,
		Tracks:    make([]TrackState, 0, len(a.order)),
		results:   cloneResults(a.results),
		remaining: cloneRemaining(a.remaining),
	}
	if a.hasTick {
		state.Tick = a.lastTick
		state.Budget = a.frameRemaining
	}

	for _, trackID := range a.order {
		tr := a.tracks[trackID]
		trackState := TrackState{
			TrackID:   tr.id,
			Active:    tr.active,
			Held:      tr.held,
			Displayed: tr.displayed,
			Cues:      make([]CueState, 0, len(tr.cues)),
		}
		for _, cue := range tr.cues {
			trackState.Cues = append(trackState.Cues, CueState{
				ID:          cue.id,
				Text:        cue.text,
				State:       cue.state,
				Start:       cue.start,
				Rows:        cue.rows,
				Frames:      cue.frames,
				GrantRows:   cue.grantRows,
				GrantFrames: cue.grantFrames,
				Cost:        cue.cost,
				GrantTick:   cue.grantTick,
			})
		}
		state.Tracks = append(state.Tracks, trackState)
	}
	return state, nil
}

// Restore replaces the arbiter state with the given snapshot.
func (a *SubtitleTrackArbiter) Restore(s ArbiterState) error {
	restored, err := a.buildRestoredState(s)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.tracks = restored.tracks
	a.order = restored.order
	a.primary = restored.primary
	a.lastTick = restored.lastTick
	a.hasTick = restored.hasTick
	a.frameRemaining = restored.frameRemaining
	a.results = restored.results
	a.remaining = restored.remaining
	return nil
}

// Stats summarizes tracks, grants, clips and holds of the arbiter.
func (a *SubtitleTrackArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := ArbiterStats{
		Tracks:    len(a.order),
		Remaining: a.cfg.SlotBudget,
	}
	if a.hasTick {
		stats.Remaining = a.frameRemaining
	}
	for _, trackID := range a.order {
		tr := a.tracks[trackID]
		if tr.active {
			stats.Active++
		}
		stats.Displayed += tr.displayed
		stats.Held += tr.held
		for _, cue := range tr.cues {
			switch cue.state {
			case CueShowing:
				stats.Allocated++
			case CueClipped:
				stats.Clipped++
			case CueReleased:
				stats.Released++
			}
		}
	}
	return stats
}

func normalizeConfig(cfg Config) Config {
	if cfg.SlotBudget <= 0 {
		cfg.SlotBudget = DefaultSlotBudget
	}
	if cfg.PrimaryReserve <= 0 {
		cfg.PrimaryReserve = DefaultPrimaryReserve
	}
	if cfg.MinReadFrames <= 0 {
		cfg.MinReadFrames = DefaultMinReadFrames
	}
	if cfg.MaxRows <= 0 {
		cfg.MaxRows = DefaultMaxRows
	}
	return cfg
}

func (a *SubtitleTrackArbiter) activeTrack(trackID string) (*trackRecord, bool) {
	tr, ok := a.tracks[trackID]
	if !ok || !tr.active {
		return nil, false
	}
	return tr, true
}

func (a *SubtitleTrackArbiter) eligibleCues(tr *trackRecord, tick int) []*cueRecord {
	cues := make([]*cueRecord, 0, len(tr.cues))
	for _, cue := range tr.cues {
		if cue.state == CuePending && cue.start <= tick {
			cues = append(cues, cue)
		}
	}
	sort.SliceStable(cues, func(i, j int) bool {
		return cues[i].start < cues[j].start
	})
	return cues
}

func (a *SubtitleTrackArbiter) planGrant(tr *trackRecord, cue *cueRecord, available int) (sharePlan, int, error) {
	requestedRows := cue.rows
	requestedFrames := cue.frames
	requestedCost := requestedRows * requestedFrames

	if requestedCost <= available {
		share := Share{
			TrackID: tr.id,
			CueID:   cue.id,
			Rows:    requestedRows,
			Frames:  requestedFrames,
			Start:   cue.start,
			Cost:    requestedCost,
		}
		return sharePlan{track: tr, cue: cue, share: share}, available - requestedCost, nil
	}

	if available == 0 {
		return sharePlan{}, available, ErrCueClipped
	}
	if available < a.cfg.MinReadFrames {
		return sharePlan{}, available, ErrBudgetExceeded
	}

	rows := requestedRows
	if rows*a.cfg.MinReadFrames > available {
		rows = available / a.cfg.MinReadFrames
	}
	if rows < 1 {
		return sharePlan{}, available, ErrBudgetExceeded
	}
	frames := available / rows
	if frames > requestedFrames {
		frames = requestedFrames
	}
	if frames < a.cfg.MinReadFrames {
		return sharePlan{}, available, ErrBudgetExceeded
	}

	cost := rows * frames
	share := Share{
		TrackID: tr.id,
		CueID:   cue.id,
		Rows:    rows,
		Frames:  frames,
		Start:   cue.start,
		Cost:    cost,
	}
	return sharePlan{track: tr, cue: cue, share: share}, available - cost, nil
}

func cloneShares(shares []Share) []Share {
	if len(shares) == 0 {
		return []Share{}
	}
	cloned := make([]Share, len(shares))
	copy(cloned, shares)
	return cloned
}

type restoredState struct {
	tracks         map[string]*trackRecord
	order          []string
	primary        string
	lastTick       int
	hasTick        bool
	frameRemaining int
	results        map[int][]Share
	remaining      map[int]int
}

func (a *SubtitleTrackArbiter) buildRestoredState(s ArbiterState) (restoredState, error) {
	if s.Version != stateVersion || s.Tick < -1 || s.Budget < 0 || s.Budget > a.cfg.SlotBudget {
		return restoredState{}, ErrInvalidSnapshot
	}

	order := make([]string, 0, len(s.Tracks))
	tracks := make(map[string]*trackRecord, len(s.Tracks))
	primaryKnown := make(map[string]bool, len(s.Tracks))
	currentHold := 0

	for _, trackState := range s.Tracks {
		if strings.TrimSpace(trackState.TrackID) == "" || trackState.Held < 0 || trackState.Displayed < 0 {
			return restoredState{}, ErrInvalidSnapshot
		}
		if _, exists := tracks[trackState.TrackID]; exists {
			return restoredState{}, ErrInvalidSnapshot
		}

		tr := &trackRecord{
			id:        trackState.TrackID,
			active:    trackState.Active,
			held:      trackState.Held,
			displayed: trackState.Displayed,
			cues:      make([]*cueRecord, 0, len(trackState.Cues)),
			byID:      make(map[string]*cueRecord, len(trackState.Cues)),
		}
		expectedHeld := 0
		expectedDisplayed := 0

		for _, cueState := range trackState.Cues {
			if strings.TrimSpace(cueState.ID) == "" ||
				cueState.Start < 0 ||
				cueState.Rows < 1 ||
				cueState.Rows > a.cfg.MaxRows ||
				cueState.Frames < a.cfg.MinReadFrames {
				return restoredState{}, ErrInvalidSnapshot
			}
			if _, exists := tr.byID[cueState.ID]; exists {
				return restoredState{}, ErrInvalidSnapshot
			}

			switch cueState.State {
			case CuePending:
				if cueState.GrantRows != 0 || cueState.GrantFrames != 0 || cueState.Cost != 0 {
					return restoredState{}, ErrInvalidSnapshot
				}
			case CueClipped:
				if cueState.GrantRows != 0 || cueState.GrantFrames != 0 || cueState.Cost != 0 {
					return restoredState{}, ErrInvalidSnapshot
				}
			case CueShowing, CueReleased:
				if cueState.GrantRows < 1 ||
					cueState.GrantRows > cueState.Rows ||
					cueState.GrantFrames < a.cfg.MinReadFrames ||
					cueState.GrantFrames > cueState.Frames ||
					cueState.Cost != cueState.GrantRows*cueState.GrantFrames ||
					cueState.Cost <= 0 ||
					cueState.GrantTick < 0 ||
					cueState.GrantTick > s.Tick {
					return restoredState{}, ErrInvalidSnapshot
				}
				expectedDisplayed += cueState.GrantFrames
				if cueState.State == CueShowing {
					expectedHeld += cueState.Cost
					if cueState.GrantTick == s.Tick {
						currentHold += cueState.Cost
					}
				}
			default:
				return restoredState{}, ErrInvalidSnapshot
			}

			record := &cueRecord{
				id:          cueState.ID,
				text:        cueState.Text,
				state:       cueState.State,
				start:       cueState.Start,
				rows:        cueState.Rows,
				frames:      cueState.Frames,
				grantRows:   cueState.GrantRows,
				grantFrames: cueState.GrantFrames,
				cost:        cueState.Cost,
				grantTick:   cueState.GrantTick,
			}
			tr.cues = append(tr.cues, record)
			tr.byID[record.id] = record
		}

		if expectedHeld != trackState.Held || expectedDisplayed != trackState.Displayed {
			return restoredState{}, ErrInvalidSnapshot
		}
		if trackState.TrackID == s.Primary {
			primaryKnown[trackState.TrackID] = true
		}
		tracks[trackState.TrackID] = tr
		order = append(order, trackState.TrackID)
	}

	if s.Primary != "" && !primaryKnown[s.Primary] {
		return restoredState{}, ErrInvalidSnapshot
	}
	if s.Primary != "" {
		if tr := tracks[s.Primary]; tr != nil && !tr.active {
			return restoredState{}, ErrInvalidSnapshot
		}
	}
	if s.Tick < 0 && currentHold != 0 {
		return restoredState{}, ErrInvalidSnapshot
	}

	expectedBudget := a.cfg.SlotBudget - currentHold
	if expectedBudget < 0 || expectedBudget != s.Budget {
		return restoredState{}, ErrInvalidSnapshot
	}

	restored := restoredState{
		tracks:         tracks,
		order:          order,
		primary:        s.Primary,
		lastTick:       s.Tick,
		hasTick:        s.Tick >= 0,
		frameRemaining: s.Budget,
		results:        cloneResults(s.results),
		remaining:      cloneRemaining(s.remaining),
	}
	if restored.results == nil {
		restored.results = make(map[int][]Share)
	}
	if restored.remaining == nil {
		restored.remaining = make(map[int]int)
	}
	if restored.hasTick {
		if _, ok := restored.results[s.Tick]; !ok {
			restored.results[s.Tick] = collectTickShares(restored, s.Tick)
		}
		restored.remaining[s.Tick] = s.Budget
	}
	return restored, nil
}

func collectTickShares(state restoredState, tick int) []Share {
	shares := make([]Share, 0)
	addTrack := func(tr *trackRecord) {
		for _, cue := range tr.cues {
			if cue.grantTick != tick || (cue.state != CueShowing && cue.state != CueReleased) {
				continue
			}
			shares = append(shares, Share{
				TrackID: tr.id,
				CueID:   cue.id,
				Rows:    cue.grantRows,
				Frames:  cue.grantFrames,
				Start:   cue.start,
				Cost:    cue.cost,
			})
		}
	}
	if primary := state.tracks[state.primary]; primary != nil {
		addTrack(primary)
	}
	for _, trackID := range state.order {
		if trackID == state.primary {
			continue
		}
		addTrack(state.tracks[trackID])
	}
	return shares
}

func cloneResults(results map[int][]Share) map[int][]Share {
	if results == nil {
		return nil
	}
	cloned := make(map[int][]Share, len(results))
	for tick, shares := range results {
		cloned[tick] = cloneShares(shares)
	}
	return cloned
}

func cloneRemaining(remaining map[int]int) map[int]int {
	if remaining == nil {
		return nil
	}
	cloned := make(map[int]int, len(remaining))
	for tick, budget := range remaining {
		cloned[tick] = budget
	}
	return cloned
}
