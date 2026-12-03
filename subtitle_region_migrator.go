// Package task models subtitle placement across two display regions: a bottom
// dialogue region and a top note region. Every region caps its rows and its
// column width, a cue holds at most one region at any moment, a migration plan
// is only issued when the target region can still carry the shortest readable
// frame count for the cue, and a layout revision voids every pending plan. A
// snapshot keeps region occupancy, cue order, pending plans, the layout
// generation and the readable-frame ledger so a resumed migrator behaves like
// the interrupted one. All frames are logical frame numbers carried by the
// cues themselves; nothing here reads a wall clock.
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

var (
	// ErrRegionNotFound reports an operation on a region that was never added.
	ErrRegionNotFound = errors.New("subtitle region not found")
	// ErrCueNotFound reports an unknown cue, or a cue that the addressed
	// region does not hold.
	ErrCueNotFound = errors.New("subtitle cue not found")
	// ErrPlanNotFound reports an unknown plan, or a plan that was already
	// committed, aborted or voided by a layout revision.
	ErrPlanNotFound = errors.New("migration plan not found")
	// ErrMigrationDenied reports a migration that cannot be performed: no
	// other region, conflicting region limits, or a target region whose
	// columns cannot carry the cue text.
	ErrMigrationDenied = errors.New("migration denied")
	// ErrRegionFull reports a region without a free row.
	ErrRegionFull = errors.New("subtitle region full")
	// ErrDoubleOccupy reports an attempt to hold one cue in a second region.
	ErrDoubleOccupy = errors.New("cue already occupies a region")
	// ErrWindowTooShort reports a target region whose remaining window cannot
	// carry the shortest readable frame count of the cue.
	ErrWindowTooShort = errors.New("target region window too short")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid subtitle migrator snapshot")
)

// Defaults applied when the configuration leaves a policy value unset.
const (
	// DefaultMinReadFrames is the shortest readable frame count of any cue.
	DefaultMinReadFrames = 2
	// DefaultWindowFrames is the readable window of one region inside one
	// layout generation, counted in frames.
	DefaultWindowFrames = 8

	snapshotVersion = 1
)

// Config carries the readable-frame policy of one migrator.
type Config struct {
	// MinReadFrames is the shortest readable frame count. A cue that is
	// already partly shown still needs at least this many frames after a
	// migration; a non-positive value selects DefaultMinReadFrames.
	MinReadFrames int
	// WindowFrames is the number of frames a region keeps its current layout
	// before it must be redesigned. A region's remaining window shrinks as
	// frames advance, is refilled when the layout generation changes, and a
	// non-positive value selects DefaultWindowFrames.
	WindowFrames int
}

// Cue is one subtitle line offered to a region.
type Cue struct {
	// ID is the cue identifier; a repeated submission keeps the first content.
	ID string
	// RegionID is the preferred display region.
	RegionID string
	// Text is the rendered line. Its display width counts a full-width glyph
	// as two columns and a half-width glyph as one column.
	Text string
	// Need is the total number of readable frames the cue requires.
	Need int
	// Shown is the number of readable frames already displayed before the
	// submission; a migration must keep it together with the outstanding
	// frames.
	Shown int
	// Arrival is the logical frame at which the cue appeared. The highest
	// arrival seen so far is the current frame of the migrator, so arrivals
	// also close the remaining window of the regions.
	Arrival int64
}

// RegionView is a read-only view of one display region.
type RegionView struct {
	// ID is the region identifier.
	ID string
	// Rows is the number of cues the region can hold at once.
	Rows int
	// Cols is the column width limit of one line in the region.
	Cols int
	// Occupied lists the cues held by the region in placement order.
	Occupied []string
	// Free is the number of rows without a cue.
	Free int
	// Window is the remaining readable window of the region in frames.
	Window int
}

// MigrationPlan is one pending move of a cue between two regions.
type MigrationPlan struct {
	// PlanID is the plan identifier.
	PlanID string
	// CueID is the cue to move.
	CueID string
	// From is the source region.
	From string
	// To is the target region.
	To string
	// Window is the remaining window of the target region when the plan was
	// made, counted in frames.
	Window int
	// Need is the shortest readable frame count recomputed for the target.
	Need int
	// Shown is the number of frames already displayed.
	Shown int
	// Debt is the number of readable frames still owed to the cue.
	Debt int
	// Frame is the current frame when the plan was made.
	Frame int64
	// Generation is the layout generation the plan belongs to.
	Generation int
}

// regionState is the mutable internal state of one display region.
type regionState struct {
	id       string
	rows     int
	cols     int
	occupied []string
}

// cueState keeps the first submitted content of a cue and the single region
// that currently holds it; an empty region means the cue is not placed.
type cueState struct {
	cue    Cue
	region string
}

// snapshotRegion is the serializable form of a region.
type snapshotRegion struct {
	ID       string   `json:"id"`
	Rows     int      `json:"rows"`
	Cols     int      `json:"cols"`
	Occupied []string `json:"occupied"`
}

// snapshotCue is the serializable form of a cue together with its holder.
type snapshotCue struct {
	Cue    Cue    `json:"cue"`
	Region string `json:"region"`
}

// snapshotEnvelope is the versioned JSON payload written by Snapshot.
type snapshotEnvelope struct {
	Version       int               `json:"version"`
	MinReadFrames int               `json:"min_read_frames"`
	WindowFrames  int               `json:"window_frames"`
	Frame         int64             `json:"frame"`
	Generation    int               `json:"generation"`
	GenBase       int64             `json:"gen_base"`
	PlanSeq       int64             `json:"plan_seq"`
	Regions       []snapshotRegion  `json:"regions"`
	Cues          []snapshotCue     `json:"cues"`
	Plans         []MigrationPlan   `json:"plans"`
	CuePlan       map[string]string `json:"cue_plan"`
}

// SubtitleRegionMigrator holds the display regions, the cues placed on them
// and the pending migration plans. One cue occupies at most one region at any
// moment; a move is applied atomically when its plan is committed.
type SubtitleRegionMigrator struct {
	mu sync.RWMutex

	cfg Config

	regionOrder []string
	regions     map[string]*regionState

	cueOrder []string
	cues     map[string]*cueState

	plans   map[string]MigrationPlan
	cuePlan map[string]string
	planSeq int64

	// frame is the highest logical arrival frame accepted so far.
	frame int64
	// generation is the current layout generation, starting at one.
	generation int
	// genBase is the frame at which the current layout generation started.
	genBase int64
}

// NewSubtitleRegionMigrator creates a migrator for the given readable-frame
// policy.
func NewSubtitleRegionMigrator(cfg Config) *SubtitleRegionMigrator {
	if cfg.MinReadFrames <= 0 {
		cfg.MinReadFrames = DefaultMinReadFrames
	}
	if cfg.WindowFrames <= 0 {
		cfg.WindowFrames = DefaultWindowFrames
	}
	return &SubtitleRegionMigrator{
		cfg:        cfg,
		regions:    make(map[string]*regionState),
		cues:       make(map[string]*cueState),
		plans:      make(map[string]MigrationPlan),
		cuePlan:    make(map[string]string),
		generation: 1,
	}
}

// AddRegion registers a region with its row limit and its column width limit.
// Registering the same identifier with the same limits again is a no-op;
// conflicting limits are rejected.
func (m *SubtitleRegionMigrator) AddRegion(regionID string, rows, cols int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if existing, ok := m.regions[regionID]; ok {
		if existing.rows == rows && existing.cols == cols {
			return nil
		}
		return ErrMigrationDenied
	}
	m.regions[regionID] = &regionState{id: regionID, rows: rows, cols: cols}
	m.regionOrder = append(m.regionOrder, regionID)
	return nil
}

// Submit offers a cue to its preferred region. When that region has no free
// row the cue is placed in another region with a free row; when no region
// can take it the submission is rejected. A repeated identifier keeps the
// first content.
func (m *SubtitleRegionMigrator) Submit(cue Cue) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.cues[cue.ID]; exists {
		return nil
	}

	preferred, ok := m.regions[cue.RegionID]
	if !ok {
		return ErrRegionNotFound
	}

	target := preferred
	if len(target.occupied) >= target.rows {
		target = nil
		for _, regionID := range m.regionOrder {
			if regionID == preferred.id {
				continue
			}
			candidate := m.regions[regionID]
			if len(candidate.occupied) < candidate.rows {
				target = candidate
				break
			}
		}
		if target == nil {
			return ErrRegionFull
		}
	}

	// All validation succeeded; commit the new cue and its placement in one
	// critical section so no observer can see a cue without its region.
	if cue.Arrival > m.frame {
		m.frame = cue.Arrival
	}
	m.cues[cue.ID] = &cueState{cue: cue, region: target.id}
	m.cueOrder = append(m.cueOrder, cue.ID)
	target.occupied = append(target.occupied, cue.ID)
	return nil
}

// Plan prepares a migration of a placed cue. The plan records the source, the
// target, the remaining target window, the displayed frames and the
// outstanding frames. It is denied when the target cannot carry the
// recalculated shortest readable frame count. A cue with a pending plan
// returns that plan.
func (m *SubtitleRegionMigrator) Plan(cueID string) (MigrationPlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	cue, ok := m.cues[cueID]
	if !ok {
		return MigrationPlan{}, ErrCueNotFound
	}

	if planID, pending := m.cuePlan[cueID]; pending {
		if plan, exists := m.plans[planID]; exists {
			return plan, nil
		}
		delete(m.cuePlan, cueID)
	}

	fromID := cue.region
	if fromID == "" {
		return MigrationPlan{}, ErrMigrationDenied
	}
	from, ok := m.regions[fromID]
	if !ok {
		return MigrationPlan{}, ErrMigrationDenied
	}

	width := lineWidth(cue.cue.Text)
	required := recomputedNeed(m.cfg.MinReadFrames, cue.cue)
	remaining := m.windowRemainingLocked()

	// Scan regions in registration order. A candidate is usable only when it
	// has a free row, its column cap carries the text and its remaining
	// window carries the recomputed readable frame count.
	blockedByWindow := false
	denied := ErrMigrationDenied
	for _, regionID := range m.regionOrder {
		if regionID == from.id {
			continue
		}
		target := m.regions[regionID]
		if len(target.occupied) >= target.rows {
			continue
		}
		if width > target.cols {
			denied = ErrMigrationDenied
			continue
		}
		if remaining < required {
			blockedByWindow = true
			denied = ErrWindowTooShort
			continue
		}

		m.planSeq++
		plan := MigrationPlan{
			PlanID:     fmt.Sprintf("plan-%d", m.planSeq),
			CueID:      cue.cue.ID,
			From:       from.id,
			To:         target.id,
			Window:     remaining,
			Need:       required,
			Shown:      cue.cue.Shown,
			Debt:       cue.cue.Need - cue.cue.Shown,
			Frame:      m.frame,
			Generation: m.generation,
		}
		m.plans[plan.PlanID] = plan
		m.cuePlan[cue.cue.ID] = plan.PlanID
		return plan, nil
	}

	if blockedByWindow {
		return MigrationPlan{}, ErrWindowTooShort
	}
	return MigrationPlan{}, denied
}

// Commit applies a pending plan: the cue leaves the source and enters the
// target in one step, keeping the displayed frames and the outstanding
// frames. A plan takes effect only once. The target window, row limit and
// column width are checked again at commit time.
func (m *SubtitleRegionMigrator) Commit(planID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	plan, ok := m.plans[planID]
	if !ok {
		return ErrPlanNotFound
	}
	if plan.Generation != m.generation {
		delete(m.plans, planID)
		delete(m.cuePlan, plan.CueID)
		return ErrPlanNotFound
	}

	cue, ok := m.cues[plan.CueID]
	if !ok {
		delete(m.plans, planID)
		delete(m.cuePlan, plan.CueID)
		return ErrCueNotFound
	}
	from, fromOK := m.regions[plan.From]
	to, toOK := m.regions[plan.To]
	if !fromOK || !toOK {
		return ErrRegionNotFound
	}
	if cue.region != plan.From {
		// The cue left the source through another path; the pending move is
		// stale and must not be applied.
		delete(m.plans, planID)
		delete(m.cuePlan, plan.CueID)
		return ErrPlanNotFound
	}

	for _, occupiedID := range to.occupied {
		if occupiedID == plan.CueID {
			return ErrDoubleOccupy
		}
	}
	if len(to.occupied) >= to.rows {
		return ErrRegionFull
	}
	if lineWidth(cue.cue.Text) > to.cols {
		return ErrMigrationDenied
	}
	if m.windowRemainingLocked() < recomputedNeed(m.cfg.MinReadFrames, cue.cue) {
		return ErrWindowTooShort
	}

	// Apply the whole move under the lock: the source row is removed and the
	// target row is appended before the lock is released, so every query sees
	// the cue in exactly one region. The cue ledger (Shown/Need) is untouched.
	from.occupied = removeCueID(from.occupied, plan.CueID)
	to.occupied = append(to.occupied, plan.CueID)
	cue.region = to.id

	delete(m.plans, planID)
	delete(m.cuePlan, plan.CueID)
	return nil
}

// Abort voids a pending plan and leaves both regions unchanged.
func (m *SubtitleRegionMigrator) Abort(planID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	plan, ok := m.plans[planID]
	if !ok {
		return ErrPlanNotFound
	}
	delete(m.plans, planID)
	delete(m.cuePlan, plan.CueID)
	return nil
}

// Occupy places a cue in a region when it holds no region yet.
func (m *SubtitleRegionMigrator) Occupy(regionID, cueID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	region, ok := m.regions[regionID]
	if !ok {
		return ErrRegionNotFound
	}
	cue, ok := m.cues[cueID]
	if !ok {
		return ErrCueNotFound
	}
	if cue.region != "" {
		return ErrDoubleOccupy
	}
	if len(region.occupied) >= region.rows {
		return ErrRegionFull
	}
	if lineWidth(cue.cue.Text) > region.cols {
		return ErrMigrationDenied
	}

	region.occupied = append(region.occupied, cueID)
	cue.region = regionID
	return nil
}

// Release removes a cue from the region that holds it.
func (m *SubtitleRegionMigrator) Release(regionID, cueID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	region, ok := m.regions[regionID]
	if !ok {
		return ErrRegionNotFound
	}
	cue, ok := m.cues[cueID]
	if !ok {
		return ErrCueNotFound
	}
	if cue.region != regionID {
		return ErrCueNotFound
	}

	region.occupied = removeCueID(region.occupied, cueID)
	cue.region = ""

	// A released cue no longer has a source for any pending migration, so its
	// plan is voided together with the release.
	if planID, pending := m.cuePlan[cueID]; pending {
		delete(m.plans, planID)
		delete(m.cuePlan, cueID)
	}
	return nil
}

// Regions reports every region in registration order. The returned slices are
// copies, so callers observe a consistent snapshot and cannot mutate state.
func (m *SubtitleRegionMigrator) Regions() []RegionView {
	m.mu.RLock()
	defer m.mu.RUnlock()

	window := m.windowRemainingLocked()
	views := make([]RegionView, 0, len(m.regionOrder))
	for _, regionID := range m.regionOrder {
		region := m.regions[regionID]
		occupied := append([]string(nil), region.occupied...)
		views = append(views, RegionView{
			ID:       region.id,
			Rows:     region.rows,
			Cols:     region.cols,
			Occupied: occupied,
			Free:     region.rows - len(occupied),
			Window:   window,
		})
	}
	return views
}

// InvalidateLayout advances the layout generation and voids every pending
// plan; committed moves and the current occupancy stay untouched.
func (m *SubtitleRegionMigrator) InvalidateLayout() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.generation++
	// The new layout generation opens with a full window at the current frame.
	m.genBase = m.frame
	m.plans = make(map[string]MigrationPlan)
	m.cuePlan = make(map[string]string)
	return nil
}

// Snapshot serializes region occupancy, cue order, pending plans, the layout
// generation and the displayed and outstanding frames.
func (m *SubtitleRegionMigrator) Snapshot() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	envelope := snapshotEnvelope{
		Version:       snapshotVersion,
		MinReadFrames: m.cfg.MinReadFrames,
		WindowFrames:  m.cfg.WindowFrames,
		Frame:         m.frame,
		Generation:    m.generation,
		GenBase:       m.genBase,
		PlanSeq:       m.planSeq,
		Regions:       make([]snapshotRegion, 0, len(m.regionOrder)),
		Cues:          make([]snapshotCue, 0, len(m.cueOrder)),
		Plans:         make([]MigrationPlan, 0, len(m.plans)),
		CuePlan:       make(map[string]string, len(m.cuePlan)),
	}

	for _, regionID := range m.regionOrder {
		region := m.regions[regionID]
		envelope.Regions = append(envelope.Regions, snapshotRegion{
			ID:       region.id,
			Rows:     region.rows,
			Cols:     region.cols,
			Occupied: append([]string(nil), region.occupied...),
		})
	}
	for _, cueID := range m.cueOrder {
		cue := m.cues[cueID]
		envelope.Cues = append(envelope.Cues, snapshotCue{Cue: cue.cue, Region: cue.region})
	}
	for _, plan := range m.plans {
		envelope.Plans = append(envelope.Plans, plan)
	}
	for cueID, planID := range m.cuePlan {
		envelope.CuePlan[cueID] = planID
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode subtitle region snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the state with the snapshot content. Data that cannot be
// restored is rejected without touching the current state.
func (m *SubtitleRegionMigrator) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshot(&envelope); err != nil {
		return ErrInvalidSnapshot
	}

	regions := make(map[string]*regionState, len(envelope.Regions))
	regionOrder := make([]string, 0, len(envelope.Regions))
	for _, snapshotRegion := range envelope.Regions {
		regions[snapshotRegion.ID] = &regionState{
			id:       snapshotRegion.ID,
			rows:     snapshotRegion.Rows,
			cols:     snapshotRegion.Cols,
			occupied: append([]string(nil), snapshotRegion.Occupied...),
		}
		regionOrder = append(regionOrder, snapshotRegion.ID)
	}

	cues := make(map[string]*cueState, len(envelope.Cues))
	cueOrder := make([]string, 0, len(envelope.Cues))
	for _, snapshotCue := range envelope.Cues {
		cues[snapshotCue.Cue.ID] = &cueState{cue: snapshotCue.Cue, region: snapshotCue.Region}
		cueOrder = append(cueOrder, snapshotCue.Cue.ID)
	}

	plans := make(map[string]MigrationPlan, len(envelope.Plans))
	for _, plan := range envelope.Plans {
		plans[plan.PlanID] = plan
	}
	cuePlan := make(map[string]string, len(envelope.CuePlan))
	for cueID, planID := range envelope.CuePlan {
		cuePlan[cueID] = planID
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.cfg = Config{MinReadFrames: envelope.MinReadFrames, WindowFrames: envelope.WindowFrames}
	m.regionOrder = regionOrder
	m.regions = regions
	m.cueOrder = cueOrder
	m.cues = cues
	m.plans = plans
	m.cuePlan = cuePlan
	m.planSeq = envelope.PlanSeq
	m.frame = envelope.Frame
	m.generation = envelope.Generation
	m.genBase = envelope.GenBase
	return nil
}

// windowRemainingLocked returns the frames still available in the current
// layout generation at the current frame. The caller must hold the lock.
func (m *SubtitleRegionMigrator) windowRemainingLocked() int {
	elapsed := m.frame - m.genBase
	remaining := m.cfg.WindowFrames - int(elapsed)
	if remaining < 0 {
		return 0
	}
	return remaining
}

// recomputedNeed returns the shortest readable frame count a migrated cue
// must carry in the target region: the policy floor and the outstanding
// debt are both respected.
func recomputedNeed(minReadFrames int, cue Cue) int {
	need := minReadFrames
	if debt := cue.Need - cue.Shown; debt > need {
		need = debt
	}
	return need
}

// lineWidth renders the display width of text: a rune above the ASCII range
// counts as two full-width columns, every other rune as one half-width column.
func lineWidth(text string) int {
	width := 0
	for _, r := range text {
		if r > 0x7F {
			width += 2
		} else {
			width++
		}
	}
	return width
}

// removeCueID returns the occupied slice without the given cue, preserving
// the order of the remaining entries.
func removeCueID(occupied []string, cueID string) []string {
	for index, id := range occupied {
		if id == cueID {
			return append(occupied[:index], occupied[index+1:]...)
		}
	}
	return occupied
}

// validateSnapshot checks that a decoded payload is internally consistent
// before it is allowed to replace live state.
func validateSnapshot(envelope *snapshotEnvelope) error {
	if envelope.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if envelope.MinReadFrames <= 0 || envelope.WindowFrames <= 0 {
		return ErrInvalidSnapshot
	}
	if envelope.Generation < 1 {
		return ErrInvalidSnapshot
	}

	regionIDs := make(map[string]bool, len(envelope.Regions))
	for _, region := range envelope.Regions {
		if region.ID == "" || regionIDs[region.ID] {
			return ErrInvalidSnapshot
		}
		regionIDs[region.ID] = true
		if region.Rows < 0 || region.Cols < 0 || len(region.Occupied) > region.Rows {
			return ErrInvalidSnapshot
		}
		seen := make(map[string]bool, len(region.Occupied))
		for _, cueID := range region.Occupied {
			if cueID == "" || seen[cueID] {
				return ErrInvalidSnapshot
			}
			seen[cueID] = true
		}
	}

	cueRegion := make(map[string]string, len(envelope.Cues))
	for _, snapshotCue := range envelope.Cues {
		cueID := snapshotCue.Cue.ID
		if cueID == "" {
			return ErrInvalidSnapshot
		}
		if _, duplicate := cueRegion[cueID]; duplicate {
			return ErrInvalidSnapshot
		}
		if snapshotCue.Region != "" && !regionIDs[snapshotCue.Region] {
			return ErrInvalidSnapshot
		}
		cueRegion[cueID] = snapshotCue.Region
	}

	for _, region := range envelope.Regions {
		for _, cueID := range region.Occupied {
			holder, known := cueRegion[cueID]
			if !known || holder != region.ID {
				return ErrInvalidSnapshot
			}
		}
	}
	for cueID, regionID := range cueRegion {
		if regionID == "" {
			continue
		}
		if !regionHoldsCue(envelope.Regions, regionID, cueID) {
			return ErrInvalidSnapshot
		}
	}

	plansByID := make(map[string]MigrationPlan, len(envelope.Plans))
	for _, plan := range envelope.Plans {
		if plan.PlanID == "" {
			return ErrInvalidSnapshot
		}
		if _, duplicate := plansByID[plan.PlanID]; duplicate {
			return ErrInvalidSnapshot
		}
		if _, knownCue := cueRegion[plan.CueID]; !knownCue {
			return ErrInvalidSnapshot
		}
		if !regionIDs[plan.From] || !regionIDs[plan.To] || plan.From == plan.To {
			return ErrInvalidSnapshot
		}
		if plan.Generation != envelope.Generation {
			return ErrInvalidSnapshot
		}
		if cueRegion[plan.CueID] != plan.From {
			return ErrInvalidSnapshot
		}
		plansByID[plan.PlanID] = plan
	}

	for cueID, planID := range envelope.CuePlan {
		plan, exists := plansByID[planID]
		if !exists || plan.CueID != cueID {
			return ErrInvalidSnapshot
		}
	}
	for _, plan := range envelope.Plans {
		if envelope.CuePlan[plan.CueID] != plan.PlanID {
			return ErrInvalidSnapshot
		}
	}

	return nil
}

func regionHoldsCue(regions []snapshotRegion, regionID, cueID string) bool {
	for _, region := range regions {
		if region.ID != regionID {
			continue
		}
		for _, occupiedID := range region.Occupied {
			if occupiedID == cueID {
				return true
			}
		}
	}
	return false
}
