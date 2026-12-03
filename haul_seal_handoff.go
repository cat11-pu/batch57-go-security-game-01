package task

import "errors"

// errNotImplemented is returned by every entry point of this module until the
// haul seal handoff behaviour is implemented.
var errNotImplemented = errors.New("not implemented")

// Error codes of the haul seal handoff module.
var (
	// ErrLegOrder reports an unregistered task, an out-of-range leg number or a
	// leg advance that skips a leg.
	ErrLegOrder = errors.New("HSH_LEG_ORDER: the task or the leg number is out of order")
	// ErrLegClosed reports a leg that no longer accepts the requested step:
	// sealed twice, started twice or started after its handoff.
	ErrLegClosed = errors.New("HSH_LEG_CLOSED: the leg no longer accepts this operation")
	// ErrSealDuplicate reports a seal number already used by another leg of the
	// same task.
	ErrSealDuplicate = errors.New("HSH_SEAL_DUPLICATE: the seal number is already used inside the task")
	// ErrSealMismatch reports an observed seal number that differs from the
	// registered one.
	ErrSealMismatch = errors.New("HSH_SEAL_MISMATCH: the observed seal number does not match the registration")
	// ErrSealBroken reports a broken seal.
	ErrSealBroken = errors.New("HSH_SEAL_BROKEN: the seal is broken")
	// ErrSingleConfirm reports a handoff that still waits for the second party.
	ErrSingleConfirm = errors.New("HSH_SINGLE_CONFIRM: only one party confirmed the handoff")
	// ErrSealMissing reports a leg without a registered seal.
	ErrSealMissing = errors.New("HSH_SEAL_MISSING: the leg has no registered seal")
	// ErrPartyInvalid reports a blank party or a third party on one handoff.
	ErrPartyInvalid = errors.New("HSH_PARTY_INVALID: a handoff takes exactly two parties")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("HSH_SNAPSHOT_INVALID: the snapshot cannot be restored")
)

// Leg phases. A leg starts pending, runs, waits for its handoff and ends handed
// off; a broken or mismatched seal sends it to review instead.
const (
	LegPending   = "pending"
	LegInTransit = "in_transit"
	LegAwaiting  = "awaiting_handoff"
	LegHandedOff = "handed_off"
	LegInReview  = "in_review"
)

// Seal status values. A leg without a registered seal reports unsealed.
const (
	SealUnsealed = "unsealed"
	SealIntact   = "intact"
	SealBroken   = "broken"
	SealMismatch = "mismatch"
)

// SealState is the registered seal of one leg together with the seal observed
// when the leg arrived at its handoff point.
type SealState struct {
	TaskID       string
	Leg          int
	SealNo       string
	Sealer       string
	Status       string
	ObservedSeal string
	SealedTick   int64
	ObservedTick int64
}

// TransferRecord is the handoff record of one leg. Tick is the tick of the
// first confirmation, Parties holds the distinct confirming parties in arrival
// order and Completed turns true once both parties confirmed.
type TransferRecord struct {
	TaskID    string
	Leg       int
	SealNo    string
	Parties   []string
	Tick      int64
	Completed bool
}

// LegView is the read-only picture of one leg.
type LegView struct {
	TaskID              string
	CargoID             string
	Leg                 int
	Legs                int
	Phase               string
	Seal                SealState
	ConfirmationParties []string
	Transfer            TransferRecord
	HasTransfer         bool
	StartedTick         int64
	ArrivedTick         int64
	HandedOffTick       int64
}

// HandoffStats summarizes the tasks, legs and seal findings of one haul seal
// handoff.
type HandoffStats struct {
	Tasks          int
	Legs           int
	Sealed         int
	InTransit      int
	Awaiting       int
	HandedOff      int
	InReview       int
	Transfers      int
	SealBreaks     int
	SealMismatches int
}

// HaulSealHandoff keeps every haul task of the simulation, registers one seal
// per leg and moves each leg from pending to handed off through a two-party
// confirmation.
type HaulSealHandoff struct {
}

// NewHaulSealHandoff creates an empty haul seal handoff.
func NewHaulSealHandoff() *HaulSealHandoff {
	return &HaulSealHandoff{}
}

// OpenTask registers a haul task with the given number of legs.
func (h *HaulSealHandoff) OpenTask(taskID, cargoID string, legs int) error {
	return errNotImplemented
}

// SealLeg registers the seal number and the sealer of one leg before the leg
// starts.
func (h *HaulSealHandoff) SealLeg(taskID string, leg int, sealNo, sealer string, tick int64) error {
	return errNotImplemented
}

// StartLeg starts the transport of one leg.
func (h *HaulSealHandoff) StartLeg(taskID string, leg int, tick int64) error {
	return errNotImplemented
}

// ArriveLeg reports the seal observed at the handoff point of one leg and the
// state of the seal strip.
func (h *HaulSealHandoff) ArriveLeg(taskID string, leg int, observedSeal string, broken bool, tick int64) error {
	return errNotImplemented
}

// ConfirmHandoff records the confirmation of one party on the handoff of one
// leg and returns the handoff record of that leg.
func (h *HaulSealHandoff) ConfirmHandoff(taskID string, leg int, party, sealNo string, tick int64) (TransferRecord, error) {
	return TransferRecord{}, errNotImplemented
}

// InspectSeal reports the registered seal of one leg.
func (h *HaulSealHandoff) InspectSeal(taskID string, leg int) (SealState, error) {
	return SealState{}, errNotImplemented
}

// NextLeg opens the leg that follows the handed off leg.
func (h *HaulSealHandoff) NextLeg(taskID string, leg int, tick int64) error {
	return errNotImplemented
}

// QueryLeg reports the state of one leg.
func (h *HaulSealHandoff) QueryLeg(taskID string, leg int) (LegView, error) {
	return LegView{}, errNotImplemented
}

// Snapshot serializes every task, leg, seal and confirmation.
func (h *HaulSealHandoff) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the state with the snapshot content.
func (h *HaulSealHandoff) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes tasks, legs, seal findings and handoffs.
func (h *HaulSealHandoff) Stats() HandoffStats {
	return HandoffStats{}
}
