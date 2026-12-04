package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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
	mu       sync.Mutex
	maxSlots int
	highest  int
	target   int
	draining bool
	slots    []slotFlags
	occupied int
	audit    []AuditRecord
	stats    BoundaryStats
}

// slotFlags tracks one session slot: whether a request runs on it and
// whether a reply for it is still held in the reply cache.
type slotFlags struct {
	Occupied    bool `json:"occupied"`
	ReplyCached bool `json:"reply_cached"`
}

// snapshotVersion identifies the snapshot layout written by Snapshot.
const snapshotVersion = 1

// boundarySnapshot is the serialized form of NfsSlotBoundary.
type boundarySnapshot struct {
	Version  int            `json:"version"`
	MaxSlots int            `json:"max_slots"`
	Highest  int            `json:"highest"`
	Target   int            `json:"target"`
	Draining bool           `json:"draining"`
	Slots    []slotFlags    `json:"slots"`
	Audit    []AuditRecord  `json:"audit"`
	Stats    BoundaryStats  `json:"stats"`
}

// NewNfsSlotBoundary creates a boundary whose highest slot is maxSlots. It
// panics when maxSlots is below one or above ProtocolMaxSlots.
func NewNfsSlotBoundary(maxSlots int) *NfsSlotBoundary {
	if maxSlots < 1 || maxSlots > ProtocolMaxSlots {
		panic("nfs slot boundary: invalid slot limit")
	}
	return &NfsSlotBoundary{
		maxSlots: maxSlots,
		highest:  maxSlots,
		target:   maxSlots,
		slots:    make([]slotFlags, maxSlots),
	}
}

// SetTargetHighest stages a new target highest slot. A lower target must keep
// every busy slot inside the new boundary and is refused while the session is
// draining; an equal target is accepted without any change.
func (b *NfsSlotBoundary) SetTargetHighest(n int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if n < 1 || n > b.maxSlots {
		b.appendAuditLocked(n, false, ErrInvalidTarget.Error())
		b.stats.LastReason = ErrInvalidTarget.Error()
		return ErrInvalidTarget
	}
	if n == b.highest {
		b.target = b.highest
		return nil
	}
	if n > b.highest {
		b.target = n
		return nil
	}
	if b.draining {
		b.rejectLoweringLocked(n, ErrDraining)
		return ErrDraining
	}
	if inUse := b.highestInUseLocked(); n < inUse {
		b.rejectLoweringLocked(n, ErrLowerBound)
		return ErrLowerBound
	}
	b.target = n
	return nil
}

// CommitTarget applies the staged target to the highest slot in one atomic
// step. A lowering is refused while any slot is busy and leaves the boundary
// untouched; a raising target is applied without touching busy slots.
func (b *NfsSlotBoundary) CommitTarget() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.target == b.highest {
		return nil
	}
	if b.target > b.highest {
		original := b.highest
		b.highest = b.target
		b.appendAuditAtLocked(original, b.target, true, "")
		return nil
	}
	if b.draining {
		err := ErrDraining
		b.rejectLoweringLocked(b.target, err)
		b.target = b.highest
		return err
	}
	if b.occupied > 0 {
		err := ErrSlotsBusy
		b.rejectLoweringLocked(b.target, err)
		b.target = b.highest
		return err
	}
	for slot := b.target + 1; slot <= b.maxSlots; slot++ {
		if b.slots[slot-1].ReplyCached {
			err := ErrSlotsBusy
			b.rejectLoweringLocked(b.target, err)
			b.target = b.highest
			return err
		}
	}
	original := b.highest
	b.highest = b.target
	b.appendAuditAtLocked(original, b.target, true, "")
	b.stats.LowerApplied++
	return nil
}

// Highest reports the highest slot number currently in effect.
func (b *NfsSlotBoundary) Highest() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.highest
}

// TargetHighest reports the target highest slot number.
func (b *NfsSlotBoundary) TargetHighest() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.target
}

// Begin occupies one free slot for a request. It reports ErrSlotsBusy when the
// slot is already occupied and ErrBadSlot outside the slot range.
func (b *NfsSlotBoundary) Begin(slot int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if slot < 1 || slot > b.highest {
		return ErrBadSlot
	}
	flags := &b.slots[slot-1]
	if flags.Occupied {
		return ErrSlotsBusy
	}
	flags.Occupied = true
	flags.ReplyCached = true
	b.occupied++
	if b.occupied > b.stats.PeakOccupied {
		b.stats.PeakOccupied = b.occupied
	}
	return nil
}

// Complete releases one occupied slot. Completing a free slot is idempotent
// and does not change the highest slot in use.
func (b *NfsSlotBoundary) Complete(slot int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if slot < 1 || slot > b.highest {
		return ErrBadSlot
	}
	flags := &b.slots[slot-1]
	if flags.Occupied {
		flags.Occupied = false
		b.occupied--
	}
	flags.ReplyCached = false
	return nil
}

// Drain enters or leaves the session draining state. Draining blocks lowering
// the highest slot and nothing else.
func (b *NfsSlotBoundary) Drain(on bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.draining = on
	return nil
}

// SlotState reports whether one slot is free or occupied.
func (b *NfsSlotBoundary) SlotState(slot int) (SlotState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if slot < 1 || slot > b.maxSlots {
		return "", ErrBadSlot
	}
	if b.slots[slot-1].Occupied {
		return SlotOccupied, nil
	}
	return SlotFree, nil
}

// Snapshot serializes the boundary, the per-slot occupancy and reply-cache
// flags, the audit trail and the counters.
func (b *NfsSlotBoundary) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	snap := boundarySnapshot{
		Version:  snapshotVersion,
		MaxSlots: b.maxSlots,
		Highest:  b.highest,
		Target:   b.target,
		Draining: b.draining,
		Slots:    append([]slotFlags(nil), b.slots...),
		Audit:    append([]AuditRecord(nil), b.audit...),
		Stats:    b.stats,
	}
	return json.Marshal(snap)
}

// Restore replaces the boundary state with the snapshot content. It reports
// ErrInvalidSnapshot and leaves the current state untouched when the payload
// cannot be restored.
func (b *NfsSlotBoundary) Restore(data []byte) error {
	var snap boundarySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if snap.MaxSlots < 1 || snap.MaxSlots > ProtocolMaxSlots {
		return ErrInvalidSnapshot
	}
	if snap.Highest < 1 || snap.Highest > snap.MaxSlots {
		return ErrInvalidSnapshot
	}
	if snap.Target < 1 || snap.Target > snap.MaxSlots {
		return ErrInvalidSnapshot
	}
	if len(snap.Slots) != snap.MaxSlots {
		return ErrInvalidSnapshot
	}
	occupied := 0
	for slot, flags := range snap.Slots {
		if flags.Occupied {
			if slot+1 > snap.Highest {
				return ErrInvalidSnapshot
			}
			occupied++
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.maxSlots = snap.MaxSlots
	b.highest = snap.Highest
	b.target = snap.Target
	b.draining = snap.Draining
	b.slots = append([]slotFlags(nil), snap.Slots...)
	b.occupied = occupied
	b.audit = append([]AuditRecord(nil), snap.Audit...)
	b.stats = snap.Stats
	return nil
}

// Stats summarizes the occupancy peak and the lowering counters.
func (b *NfsSlotBoundary) Stats() BoundaryStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Audit returns the boundary change records in the order they happened.
func (b *NfsSlotBoundary) Audit() []AuditRecord {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]AuditRecord(nil), b.audit...)
}

// highestInUseLocked reports the highest occupied slot number, or zero when
// every slot is free. The caller must hold b.mu.
func (b *NfsSlotBoundary) highestInUseLocked() int {
	for slot := b.maxSlots; slot >= 1; slot-- {
		if b.slots[slot-1].Occupied {
			return slot
		}
	}
	return 0
}

// appendAuditLocked appends one record for an attempt against the current
// highest slot. The caller must hold b.mu.
func (b *NfsSlotBoundary) appendAuditLocked(target int, applied bool, reason string) {
	b.appendAuditAtLocked(b.highest, target, applied, reason)
}

// appendAuditAtLocked appends one record with an explicit original highest
// slot. The caller must hold b.mu.
func (b *NfsSlotBoundary) appendAuditAtLocked(original, target int, applied bool, reason string) {
	b.audit = append(b.audit, AuditRecord{
		Seq:      len(b.audit) + 1,
		Original: original,
		Target:   target,
		Applied:  applied,
		Reason:   reason,
	})
}

// rejectLoweringLocked records a refused lowering attempt in the audit trail
// and the stats. The caller must hold b.mu.
func (b *NfsSlotBoundary) rejectLoweringLocked(target int, err error) {
	b.appendAuditLocked(target, false, err.Error())
	b.stats.LowerRejected++
	b.stats.LastReason = err.Error()
}
