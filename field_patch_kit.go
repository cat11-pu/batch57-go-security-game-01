// Package task implements the field patch kit of a test-drive stage: one
// temporary patch per zone, the patch lifetime countdown, the shared zone
// lock with the formal repair and a snapshot of the whole kit.
package task

import "errors"

// errNotImplemented is returned by every entry point until the field patch
// rules are written.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidLife reports a kit constructed with a non-positive patch life.
	ErrInvalidLife = errors.New("FPK_INVALID_LIFE: patch life must be positive")
	// ErrInvalidZone reports a blank zone identity or an integrity outside
	// the closed range zero to one hundred.
	ErrInvalidZone = errors.New("FPK_INVALID_ZONE: zone identity or integrity is out of range")
	// ErrZoneUnknown reports a zone the kit does not know.
	ErrZoneUnknown = errors.New("FPK_ZONE_UNKNOWN: zone is not registered")
	// ErrPatchStack reports a second patch requested for a zone that already
	// carries one.
	ErrPatchStack = errors.New("FPK_PATCH_STACK: the zone already carries a field patch")
	// ErrRepairConflict reports a formal repair that is blocked by a patch or
	// a repair that is already running.
	ErrRepairConflict = errors.New("FPK_REPAIR_CONFLICT: formal repair is blocked or already running")
	// ErrPatchUnknown reports a peel without a known patch on the zone.
	ErrPatchUnknown = errors.New("FPK_PATCH_UNKNOWN: the zone carries no field patch")
	// ErrZoneLocked reports an action on a zone whose shared lock is held by
	// the other action.
	ErrZoneLocked = errors.New("FPK_ZONE_LOCKED: the zone lock is held by another action")
	// ErrPatchExpired reports a peel of a patch that already expired. The
	// fallback and the wear were applied once and are not repeated.
	ErrPatchExpired = errors.New("FPK_PATCH_EXPIRED: the field patch has already expired")
	// ErrTickRegression reports a tick earlier than the last processed tick.
	ErrTickRegression = errors.New("FPK_TICK_REGRESSION: the tick moves backwards")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("FPK_INVALID_SNAPSHOT: snapshot cannot be restored")
)

// expiryWear is the fixed wear a zone takes when its patch reaches the end of
// its life.
const expiryWear = 5

// ZoneView is a read-only copy of one zone together with its patch and lock
// state. PrePatch and RemainingLife are only meaningful while Patched is true;
// Locked covers the shared lock and Repairing tells whether the formal repair
// currently holds it.
type ZoneView struct {
	ZoneID        string
	Integrity     int
	PrePatch      int
	Patched       bool
	RemainingLife int
	Locked        bool
	Repairing     bool
}

// PatchStats summarizes the actions of one kit. Every counter grows only when
// the corresponding action succeeds.
type PatchStats struct {
	PatchesApplied int
	PatchesPeeled  int
	PatchesExpired int
	ImpactEvents   int
	RepairsDone    int
}

// FieldPatchKit keeps the registered zones, the field patch of each zone and
// the lock shared by the patch and the formal repair.
type FieldPatchKit struct {
	patchLife int
}

// NewFieldPatchKit creates a kit whose patches live for the given number of
// logical ticks.
func NewFieldPatchKit(patchLife int) *FieldPatchKit {
	return &FieldPatchKit{patchLife: patchLife}
}

// RegisterZone adds a zone with an initial integrity between zero and one
// hundred.
func (k *FieldPatchKit) RegisterZone(zoneID string, integrity int) error {
	return errNotImplemented
}

// ApplyPatch covers one zone with a temporary patch that lifts its integrity
// to liftTo for the configured lifetime.
func (k *FieldPatchKit) ApplyPatch(zoneID string, liftTo, tick int) error {
	return errNotImplemented
}

// PeelPatch removes the patch of a zone, releases the lock and voids the
// remaining lifetime.
func (k *FieldPatchKit) PeelPatch(zoneID string, tick int) error {
	return errNotImplemented
}

// TickPatches advances the logical clock, expires due patches and applies
// their fallback integrity in ascending zone order.
func (k *FieldPatchKit) TickPatches(tick int) error {
	return errNotImplemented
}

// ZoneState reports a read-only copy of one zone.
func (k *FieldPatchKit) ZoneState(zoneID string) (ZoneView, error) {
	return ZoneView{}, errNotImplemented
}

// RepairBlocked reports whether a patch currently blocks the formal repair of
// a zone.
func (k *FieldPatchKit) RepairBlocked(zoneID string) bool {
	return false
}

// StartRepair takes the shared zone lock for a formal repair.
func (k *FieldPatchKit) StartRepair(zoneID string, tick int) error {
	return errNotImplemented
}

// FinishRepair adds the repaired integrity, capped at one hundred, and
// releases the shared zone lock.
func (k *FieldPatchKit) FinishRepair(zoneID string, amount int) error {
	return errNotImplemented
}

// ImpactDuringPatch applies one impact to a zone. An impact landing on the
// tick the patch was applied only counts as an event.
func (k *FieldPatchKit) ImpactDuringPatch(zoneID string, force, tick int) error {
	return errNotImplemented
}

// PatchCount reports how many zones currently carry an active patch.
func (k *FieldPatchKit) PatchCount() int {
	return 0
}

// Snapshot serializes the zones, the patch lifetimes, the shared locks and the
// counters of the kit.
func (k *FieldPatchKit) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the kit state with the snapshot content.
func (k *FieldPatchKit) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the actions of the kit.
func (k *FieldPatchKit) Stats() PatchStats {
	return PatchStats{}
}
