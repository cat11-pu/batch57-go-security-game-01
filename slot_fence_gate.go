package task

import "errors"

var (
	ErrInvalidConfig    = errors.New("invalid config")
	ErrInvalidSlot      = errors.New("slot id is out of range")
	ErrSlotUnassigned   = errors.New("slot has no owner")
	ErrSlotAssigned     = errors.New("slot already has an owner")
	ErrOwnerExists      = errors.New("owner already exists")
	ErrOwnerUnknown     = errors.New("owner is unknown")
	ErrSameOwner        = errors.New("migration target is the current owner")
	ErrMigrationActive  = errors.New("slot already has an active migration")
	ErrNoMigration      = errors.New("slot has no active migration")
	ErrTokenStale       = errors.New("fencing token is stale")
	ErrTokenRegression  = errors.New("fencing token must strictly increase")
	ErrNotFrozen        = errors.New("source has not confirmed the freeze")
	ErrNotClaimed       = errors.New("target has not claimed the slot")
	ErrAlreadyFrozen    = errors.New("source is already frozen")
	ErrAlreadyClaimed   = errors.New("target already claimed the slot")
	ErrSlotFrozen       = errors.New("slot is not serving")
	ErrInvalidCost      = errors.New("invalid cost or ttl")
	ErrQuotaExceeded    = errors.New("owner quota exceeded")
	ErrCapacityExceeded = errors.New("lease capacity exceeded")
	ErrLeaseUnknown     = errors.New("lease is unknown")
	ErrLeaseReleased    = errors.New("lease was already released")
	ErrLeaseExpired     = errors.New("lease has expired")
	ErrLeaseRevoked     = errors.New("lease was revoked by a fence advance")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config holds the hard limits of a SlotFenceGate.
type Config struct {
	Slots     int    `json:"slots"`
	MaxLeases int    `json:"max_leases"`
	MaxCost   int64  `json:"max_cost"`
	MaxTTL    uint64 `json:"max_ttl"`
}

// Phase is the migration phase of one slot.
type Phase int

const (
	// PhaseStable means the slot serves traffic under its current fence.
	PhaseStable Phase = iota
	// PhaseFrozenPending means a migration was opened but the source has not
	// yet confirmed that it stopped serving the slot.
	PhaseFrozenPending
	// PhaseFrozen means the source confirmed the freeze and the target may claim.
	PhaseFrozen
	// PhaseClaimed means the target claimed the slot and may confirm adoption.
	PhaseClaimed
)

// LeaseState is the lifecycle state of one lease. A lease never leaves a
// terminal state: released, expired and revoked are final.
type LeaseState int

const (
	LeaseActive LeaseState = iota
	LeaseReleased
	LeaseExpired
	LeaseRevoked
)

// Stats is a point-in-time counter view. It is copied, never shared.
type Stats struct {
	Slots        int
	Owners       int
	ActiveLeases int
	CapacityUsed int64
	Assigned     uint64
	Grants       uint64
	Renewals     uint64
	Released     uint64
	Expired      uint64
	Revoked      uint64
	Rejections   uint64
	Migrations   uint64
	Aborts       uint64
}

// OwnerInfo is a read-only view of one owner.
type OwnerInfo struct {
	Name         string
	Quota        int64
	Used         int64
	ActiveLeases int
}

// SlotInfo is a read-only view of one slot.
type SlotInfo struct {
	Slot     int
	Owner    string
	Fence    uint64
	MaxToken uint64
	Phase    Phase
	Source   string
	Target   string
	Token    uint64
	Leases   int
}

// LeaseInfo is a read-only view of one lease.
type LeaseInfo struct {
	ID       uint64
	Slot     int
	Owner    string
	Fence    uint64
	Cost     int64
	Deadline uint64
	State    LeaseState
}

// SlotFenceGate is a concurrent slot-migration fencing state machine. A slot
// serves leases under one fencing token. A migration opens a strictly greater
// token, freezes the source, lets the target claim and confirm, and only then
// moves ownership. Confirming revokes every old-fence lease on the slot and
// returns its quota exactly once. Aborting burns the migration token without
// touching the leases. Restores are monotonic: they can never rewind a slot's
// owner, fence, burned token, lease ids or terminal lease states.
type SlotFenceGate struct{}

// NewSlotFenceGate validates cfg and returns an empty gate.
func NewSlotFenceGate(cfg Config) (*SlotFenceGate, error) {
	return nil, errNotImplemented
}

// RegisterOwner creates an owner with a positive capacity quota.
func (m *SlotFenceGate) RegisterOwner(name string, quota int64) error {
	return errNotImplemented
}

// AssignSlot bootstraps an unassigned slot with its first owner and token.
func (m *SlotFenceGate) AssignSlot(slot int, owner string, token uint64) error {
	return errNotImplemented
}

// BeginMigration opens a migration of slot towards target under a strictly
// greater fencing token.
func (m *SlotFenceGate) BeginMigration(slot int, target string, token uint64) error {
	return errNotImplemented
}

// FreezeSource records the source-side confirmation.
func (m *SlotFenceGate) FreezeSource(slot int, token uint64) error {
	return errNotImplemented
}

// ClaimTarget records the target-side claim.
func (m *SlotFenceGate) ClaimTarget(slot int, token uint64) error {
	return errNotImplemented
}

// ConfirmTarget completes the bidirectional handshake.
func (m *SlotFenceGate) ConfirmTarget(slot int, token uint64) error {
	return errNotImplemented
}

// AbortMigration rolls a non-confirmed migration back to the source.
func (m *SlotFenceGate) AbortMigration(slot int, token uint64) error {
	return errNotImplemented
}

// Grant reserves cost from the current owner's quota and returns a lease id.
func (m *SlotFenceGate) Grant(slot int, token uint64, cost int64, ttl uint64, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// Renew extends an active lease.
func (m *SlotFenceGate) Renew(id uint64, token uint64, ttl uint64, now uint64) error {
	return errNotImplemented
}

// Release frees the lease's quota exactly once.
func (m *SlotFenceGate) Release(id uint64) error {
	return errNotImplemented
}

// Expire releases every active lease whose deadline is at or before now.
func (m *SlotFenceGate) Expire(now uint64) int {
	return 0
}

// Snapshot serializes the whole state deterministically.
func (m *SlotFenceGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot and swaps state atomically.
func (m *SlotFenceGate) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters.
func (m *SlotFenceGate) Stats() Stats {
	return Stats{}
}

// SlotInfo returns a copy of one slot's state.
func (m *SlotFenceGate) SlotInfo(slot int) (SlotInfo, error) {
	return SlotInfo{}, errNotImplemented
}

// OwnerInfo returns a copy of one owner's state.
func (m *SlotFenceGate) OwnerInfo(name string) (OwnerInfo, error) {
	return OwnerInfo{}, errNotImplemented
}

// LeaseInfo returns a copy of one lease's state.
func (m *SlotFenceGate) LeaseInfo(id uint64) (LeaseInfo, error) {
	return LeaseInfo{}, errNotImplemented
}
