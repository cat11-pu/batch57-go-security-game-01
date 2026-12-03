package task

import "errors"

// errNotImplemented is returned by every entry point while the boundary
// bookkeeping, the lowering checks and the audit trail are still missing.
var errNotImplemented = errors.New("not implemented")

// Error codes reported by NfsSlotBoundary.
var (
	// ErrBadSlot reports a slot number outside the configured range or above
	// the current highest slot.
	ErrBadSlot = errors.New("slot number out of range")
	// ErrLowerBound reports a target that would cut off a slot still in use.
	ErrLowerBound = errors.New("target highest is below the highest slot in use")
	// ErrSlotsBusy reports a boundary change while at least one slot is busy.
	ErrSlotsBusy = errors.New("slots are still in use")
	// ErrDraining reports a lowering attempt while the session is draining.
	ErrDraining = errors.New("session is draining")
	// ErrInvalidTarget reports a target that is not a positive slot number
	// inside the configured and protocol limits.
	ErrInvalidTarget = errors.New("invalid target highest slot")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid slot boundary snapshot")
)

// ProtocolMaxSlots is the largest slot number the protocol allows.
const ProtocolMaxSlots = 1024

// SlotState is the occupancy state of one session slot.
type SlotState string

// Slot states. A slot is free before it is taken and after its request has
// finished; it is occupied while one request runs on it.
const (
	SlotFree     SlotState = "free"
	SlotOccupied SlotState = "occupied"
)

// AuditRecord is one boundary change attempt kept in the append-only audit
// trail: the highest in effect when the attempt started, the requested target,
// whether the boundary actually moved, and the reason when it did not.
type AuditRecord struct {
	Seq      int    `json:"seq"`
	Original int    `json:"original"`
	Target   int    `json:"target"`
	Applied  bool   `json:"applied"`
	Reason   string `json:"reason"`
}

// BoundaryStats summarizes one NfsSlotBoundary. PeakOccupied is the largest
// number of slots that were occupied at the same time, LowerApplied and
// LowerRejected count finished lowering attempts, and LastReason keeps the most
// recent rejection reason.
type BoundaryStats struct {
	PeakOccupied  int
	LowerApplied  int
	LowerRejected int
	LastReason    string
}

// NfsSlotBoundary owns the highest slot number of one session, the target the
// highest is being moved to, the per-slot occupancy and reply-cache flags, and
// the audit trail of boundary changes.
type NfsSlotBoundary struct {
	maxSlots int
}

// NewNfsSlotBoundary creates a boundary whose highest slot is maxSlots. It
// panics when maxSlots is below one or above ProtocolMaxSlots.
func NewNfsSlotBoundary(maxSlots int) *NfsSlotBoundary {
	return &NfsSlotBoundary{maxSlots: maxSlots}
}

// SetTargetHighest stages a new target highest slot. A lower target must keep
// every busy slot inside the new boundary and is refused while the session is
// draining; an equal target is accepted without any change.
func (b *NfsSlotBoundary) SetTargetHighest(n int) error {
	return errNotImplemented
}

// CommitTarget applies the staged target to the highest slot in one atomic
// step. A lowering is refused while any slot is busy and leaves the boundary
// untouched; a raising target is applied without touching busy slots.
func (b *NfsSlotBoundary) CommitTarget() error {
	return errNotImplemented
}

// Highest reports the highest slot number currently in effect.
func (b *NfsSlotBoundary) Highest() int {
	return 0
}

// TargetHighest reports the target highest slot number.
func (b *NfsSlotBoundary) TargetHighest() int {
	return 0
}

// Begin occupies one free slot for a request. It reports ErrSlotsBusy when the
// slot is already occupied and ErrBadSlot outside the slot range.
func (b *NfsSlotBoundary) Begin(slot int) error {
	return errNotImplemented
}

// Complete releases one occupied slot. Completing a free slot is idempotent
// and does not change the highest slot in use.
func (b *NfsSlotBoundary) Complete(slot int) error {
	return errNotImplemented
}

// Drain enters or leaves the session draining state. Draining blocks lowering
// the highest slot and nothing else.
func (b *NfsSlotBoundary) Drain(on bool) error {
	return errNotImplemented
}

// SlotState reports whether one slot is free or occupied.
func (b *NfsSlotBoundary) SlotState(slot int) (SlotState, error) {
	return "", errNotImplemented
}

// Snapshot serializes the boundary, the per-slot occupancy and reply-cache
// flags, the audit trail and the counters.
func (b *NfsSlotBoundary) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the boundary state with the snapshot content. It reports
// ErrInvalidSnapshot and leaves the current state untouched when the payload
// cannot be restored.
func (b *NfsSlotBoundary) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the occupancy peak and the lowering counters.
func (b *NfsSlotBoundary) Stats() BoundaryStats {
	return BoundaryStats{}
}

// Audit returns the boundary change records in the order they happened.
func (b *NfsSlotBoundary) Audit() []AuditRecord {
	return nil
}
