package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrUnknownEquip reports an equipment number that was never registered on
	// the attributor.
	ErrUnknownEquip = errors.New("PWA_UNKNOWN_EQUIP: equipment is not registered")
	// ErrUnknownSlot reports a slot name that is not one of the four equipment
	// slots.
	ErrUnknownSlot = errors.New("PWA_UNKNOWN_SLOT: slot is not known")
	// ErrSlotMismatch reports a known slot that the submitted damage type can
	// never be attributed to.
	ErrSlotMismatch = errors.New("PWA_SLOT_MISMATCH: slot does not match the damage type")
	// ErrUnknownDamageType reports a damage type outside slash, blunt and
	// pierce.
	ErrUnknownDamageType = errors.New("PWA_UNKNOWN_DAMAGE_TYPE: damage type is not known")
	// ErrUnknownGrade reports a part grade that was never registered with the
	// attributor configuration.
	ErrUnknownGrade = errors.New("PWA_UNKNOWN_GRADE: part grade is not registered")
	// ErrDuplicateImpact reports an impact number that already belongs to a
	// different equipment.
	ErrDuplicateImpact = errors.New("PWA_DUPLICATE_IMPACT: impact number already belongs to another equipment")
	// ErrInvalidAmount reports an impulse that is not a finite positive number.
	ErrInvalidAmount = errors.New("PWA_INVALID_AMOUNT: amount must be a finite positive number")
	// ErrInvalidImpact reports a blank impact number.
	ErrInvalidImpact = errors.New("PWA_INVALID_IMPACT: impact number must not be blank")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid part wear snapshot")
)

// The four slots of one equipment. A blade, a guard, a shoulder plate and a
// ring are tracked independently.
const (
	SlotBlade    = "blade"
	SlotGuard    = "guard"
	SlotShoulder = "shoulder"
	SlotRing     = "ring"
)

// The damage types an incoming impulse may carry.
const (
	DamageSlash  = "slash"
	DamageBlunt  = "blunt"
	DamagePierce = "pierce"
)

// PartState is the condition of one slot, derived from its accumulated wear
// and its failure threshold.
type PartState int

const (
	// PartIntact reports a slot with no recorded wear.
	PartIntact PartState = iota
	// PartWorn reports a slot with wear above zero but below its threshold.
	PartWorn
	// PartFailed reports a slot whose wear reached or crossed its threshold.
	PartFailed
)

// String renders the part state as a stable lower-case word.
func (s PartState) String() string {
	return ""
}

// WearConfig registers the equipment roster, the initial failure threshold of
// each slot and the thresholds that named part grades provide on replacement.
type WearConfig struct {
	Equipments      []string
	BladeLimit      float64
	GuardLimit      float64
	ShoulderLimit   float64
	RingLimit       float64
	GradeThresholds map[string]float64
}

// ImpactResult is the attribution outcome of one impact. Slots lists the slots
// the impact was charged to in a stable order, Amount is the impulse as it was
// originally registered, and Repeated marks a replay of an already registered
// impact number.
type ImpactResult struct {
	ImpactID   string
	EquipID    string
	DamageType string
	Slots      []string
	Amount     float64
	Deflected  bool
	Repeated   bool
}

// SlotView is one row of an equipment availability report.
type SlotView struct {
	Slot        string
	Grade       string
	Wear        float64
	Threshold   float64
	Remaining   float64
	State       PartState
	EquipUsable bool
}

// SlotStat counts the impacts charged to one slot and the wear those impacts
// added over the whole life of the attributor.
type SlotStat struct {
	Impacts int
	Wear    float64
}

// WearStats summarizes the registered equipment and the accepted work.
type WearStats struct {
	Equipments   int
	Impacts      int
	Replayed     int
	Repairs      int
	Replacements int
	BySlot       map[string]SlotStat
}

// PartWearAttribution registers equipment, attributes impacts to their slots,
// accumulates wear, judges part states and keeps snapshots.
type PartWearAttribution struct {
	cfg WearConfig
}

// NewPartWearAttribution creates an attributor for the equipment roster and
// slot thresholds carried by cfg.
func NewPartWearAttribution(cfg WearConfig) *PartWearAttribution {
	return &PartWearAttribution{cfg: cfg}
}

// Impact attributes one impact to the slots prescribed by its damage type and
// deflection marker, then accumulates the impulse on those slots.
func (p *PartWearAttribution) Impact(equipID, impactID, slot, damageType string, amount float64, deflected bool) (ImpactResult, error) {
	return ImpactResult{}, errNotImplemented
}

// WearOf reports the accumulated wear of one slot.
func (p *PartWearAttribution) WearOf(equipID, slot string) (float64, error) {
	return 0, errNotImplemented
}

// TotalWear reports the sum of the four slot wear values of one equipment.
func (p *PartWearAttribution) TotalWear(equipID string) (float64, error) {
	return 0, errNotImplemented
}

// Judge reports the current state of one slot.
func (p *PartWearAttribution) Judge(equipID, slot string) (PartState, error) {
	return PartIntact, errNotImplemented
}

// Repair lowers the wear of one slot by the given amount.
func (p *PartWearAttribution) Repair(equipID, slot string, amount float64) error {
	return errNotImplemented
}

// ReplacePart clears the wear of one slot and resets its failure threshold to
// the threshold registered for partGrade.
func (p *PartWearAttribution) ReplacePart(equipID, slot, partGrade string) error {
	return errNotImplemented
}

// Availability reports one row for each of the four slots together with the
// remaining impulse each slot can still absorb.
func (p *PartWearAttribution) Availability(equipID string) ([]SlotView, error) {
	return nil, errNotImplemented
}

// Snapshot serializes the equipment roster, slot wear, thresholds, part grades,
// registered impact numbers and counters.
func (p *PartWearAttribution) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the attributor state with the snapshot content.
func (p *PartWearAttribution) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the registered equipment, accepted work and per-slot
// accumulation.
func (p *PartWearAttribution) Stats() WearStats {
	return WearStats{}
}
