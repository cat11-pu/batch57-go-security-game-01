package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidConfig reports construction values that cannot describe a
	// usable wear model.
	ErrInvalidConfig = errors.New("invalid fracture repair configuration")
	// ErrUnknownEquip reports an equipment identifier that was never touched
	// through an impact.
	ErrUnknownEquip = errors.New("unknown equipment")
	// ErrUnknownSlot reports a slot number outside the configured range.
	ErrUnknownSlot = errors.New("unknown equipment slot")
	// ErrNoDamage reports an impact without a positive amount or a repair of a
	// part that is still intact.
	ErrNoDamage = errors.New("no wear on the target slot")
	// ErrNotRepairable reports a repair that the fracture mode does not allow,
	// or a replacement of a part that is neither fractured nor worn out.
	ErrNotRepairable = errors.New("part is not in a repairable state")
	// ErrFatigueLimit reports a repair while the part already reached its
	// fatigue limit.
	ErrFatigueLimit = errors.New("part fatigue limit reached")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid fracture repair snapshot")
)

// Mode is the judged failure mode of one equipment slot.
type Mode int

// Failure modes ordered from healthy to unusable.
const (
	ModeIntact Mode = iota
	ModeRepairableCrack
	ModeFracture
)

// Thresholds holds the two wear thresholds in force for the current repair
// generation of one slot.
type Thresholds struct {
	First int
	Last  int
}

// Config describes the wear model of one tracker.
type Config struct {
	// FirstThreshold is the base wear value at which a slot stops being
	// intact and becomes a repairable crack.
	FirstThreshold int
	// LastThreshold is the base wear value at which a slot becomes a
	// fracture that can no longer be repaired.
	LastThreshold int
	// FatigueLimit caps the accumulated repair fatigue of one slot.
	FatigueLimit int
	// GenerationDiscount divides both base thresholds once per repair
	// generation; discounted thresholds are rounded up and never drop below
	// one.
	GenerationDiscount int
	// FatigueStep is the fixed fatigue added by one successful repair.
	FatigueStep int
	// SlotCount is the number of slots carried by every equipment.
	SlotCount int
}

// RepairStats summarizes the registered equipment and the repair activity.
type RepairStats struct {
	Equips       int
	Slots        int
	Intact       int
	Cracks       int
	Fractures    int
	Repairs      int
	Replacements int
}

// FractureModeRepair keeps the wear, failure mode, repair generation and
// fatigue of every equipment slot and decides whether one repair is accepted.
type FractureModeRepair struct {
	cfg Config
}

// NewFractureModeRepair builds a tracker from the given wear model.
func NewFractureModeRepair(cfg Config) *FractureModeRepair {
	return &FractureModeRepair{cfg: cfg}
}

// Impact adds wear to one slot of one equipment and registers the equipment on
// its first impact.
func (f *FractureModeRepair) Impact(equipID string, slot int, amount int) error {
	return errNotImplemented
}

// WearOf reports the accumulated wear of one slot.
func (f *FractureModeRepair) WearOf(equipID string, slot int) (int, error) {
	return 0, errNotImplemented
}

// Judge reports the failure mode of one slot without changing any state.
func (f *FractureModeRepair) Judge(equipID string, slot int) (Mode, error) {
	return ModeIntact, errNotImplemented
}

// Repair accepts a repair of one repairable crack and clears the slot.
func (f *FractureModeRepair) Repair(equipID string, slot int) error {
	return errNotImplemented
}

// ReplacePart swaps one fractured or worn out part and resets its slot.
func (f *FractureModeRepair) ReplacePart(equipID string, slot int, partGrade int) error {
	return errNotImplemented
}

// RepairCount reports how many repairs one slot has accepted.
func (f *FractureModeRepair) RepairCount(equipID string, slot int) (int, error) {
	return 0, errNotImplemented
}

// ThresholdOf reports the two wear thresholds in force for the current repair
// generation of one slot.
func (f *FractureModeRepair) ThresholdOf(equipID string, slot int) (Thresholds, error) {
	return Thresholds{}, errNotImplemented
}

// FatigueOf reports the accumulated repair fatigue of one slot.
func (f *FractureModeRepair) FatigueOf(equipID string, slot int) (int, error) {
	return 0, errNotImplemented
}

// Snapshot serializes every registered equipment slot.
func (f *FractureModeRepair) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the tracker state with the snapshot content.
func (f *FractureModeRepair) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes registered equipment, modes and repair activity.
func (f *FractureModeRepair) Stats() RepairStats {
	return RepairStats{}
}
