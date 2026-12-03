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

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// SubtitleRegionMigrator holds the display regions, the cues placed on them
// and the pending migration plans. One cue occupies at most one region at any
// moment; a move is applied atomically when its plan is committed.
type SubtitleRegionMigrator struct {
	cfg Config
}

// NewSubtitleRegionMigrator creates a migrator for the given readable-frame
// policy.
func NewSubtitleRegionMigrator(cfg Config) *SubtitleRegionMigrator {
	return &SubtitleRegionMigrator{cfg: cfg}
}

// AddRegion registers a region with its row limit and its column width limit.
// Registering the same identifier with the same limits again is a no-op;
// conflicting limits are rejected.
func (m *SubtitleRegionMigrator) AddRegion(regionID string, rows, cols int) error {
	return errNotImplemented
}

// Submit offers a cue to its preferred region. When that region has no free
// row the cue is placed in another region with a free row; when no region can
// take it the submission is rejected. A repeated identifier keeps the first
// content.
func (m *SubtitleRegionMigrator) Submit(cue Cue) error {
	return errNotImplemented
}

// Plan prepares a migration of a placed cue. The plan records the source, the
// target, the remaining target window, the displayed frames and the
// outstanding frames. It is denied when the target cannot carry the recalculated
// shortest readable frame count. A cue with a pending plan returns that plan.
func (m *SubtitleRegionMigrator) Plan(cueID string) (MigrationPlan, error) {
	return MigrationPlan{}, errNotImplemented
}

// Commit applies a pending plan: the cue leaves the source and enters the
// target in one step, keeping the displayed frames and the outstanding frames.
// A plan takes effect only once. The target window, row limit and column width
// are checked again at commit time.
func (m *SubtitleRegionMigrator) Commit(planID string) error {
	return errNotImplemented
}

// Abort voids a pending plan and leaves both regions unchanged.
func (m *SubtitleRegionMigrator) Abort(planID string) error {
	return errNotImplemented
}

// Occupy places a cue in a region when it holds no region yet.
func (m *SubtitleRegionMigrator) Occupy(regionID, cueID string) error {
	return errNotImplemented
}

// Release removes a cue from the region that holds it.
func (m *SubtitleRegionMigrator) Release(regionID, cueID string) error {
	return errNotImplemented
}

// Regions reports every region in registration order.
func (m *SubtitleRegionMigrator) Regions() []RegionView {
	return nil
}

// InvalidateLayout advances the layout generation and voids every pending
// plan; committed moves and the current occupancy stay untouched.
func (m *SubtitleRegionMigrator) InvalidateLayout() error {
	return errNotImplemented
}

// Snapshot serializes region occupancy, cue order, pending plans, the layout
// generation and the displayed and outstanding frames.
func (m *SubtitleRegionMigrator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the state with the snapshot content. Data that cannot be
// restored is rejected without touching the current state.
func (m *SubtitleRegionMigrator) Restore(data []byte) error {
	return errNotImplemented
}
