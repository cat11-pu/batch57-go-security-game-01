package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidConfig reports an equipment layout that cannot describe a
	// usable fitting bench: a blank equipment or slot name, a blank slot kind,
	// an equipment without slots, or two slots with the same name.
	ErrInvalidConfig = errors.New("invalid custody configuration")
	// ErrInvalidPart reports a blank part number or a blank slot kind.
	ErrInvalidPart = errors.New("invalid part registration")
	// ErrInvalidWear reports a wear value that is negative, NaN or infinite.
	ErrInvalidWear = errors.New("part wear must be a finite non-negative number")
	// ErrDuplicatePart reports a part number that is already registered.
	ErrDuplicatePart = errors.New("part is already registered")
	// ErrUnknownEquip reports an equipment that is not part of the configured
	// fitting bench.
	ErrUnknownEquip = errors.New("unknown equipment")
	// ErrUnknownSlot reports a slot name that the equipment does not carry.
	ErrUnknownSlot = errors.New("unknown equipment slot")
	// ErrUnknownPart reports an unregistered part, or a detach aimed at a slot
	// that currently holds no part.
	ErrUnknownPart = errors.New("unknown part")
	// ErrSlotKindMismatch reports a part whose declared slot kind differs from
	// the kind of the target slot.
	ErrSlotKindMismatch = errors.New("slot kind does not match the part")
	// ErrPartInUse reports a part that is currently held by another equipment.
	ErrPartInUse = errors.New("part is already held by an equipment")
	// ErrPartNotDetached reports an install of a part that has never been
	// detached from an equipment; such a part has no place in the spare area.
	ErrPartNotDetached = errors.New("part has never been detached")
	// ErrSlotOccupied reports a slot that already holds a part.
	ErrSlotOccupied = errors.New("equipment slot already holds a part")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid custody snapshot")
)

// Common fitting kinds. A slot kind is a plain string, so a bench may declare
// any kind it needs; these constants cover the usual weapon fittings.
const (
	KindGrip    = "grip"
	KindBarrel  = "barrel"
	KindTrigger = "trigger"
)

// SlotSpec describes one fitting position carried by an equipment. Slot is the
// position name used by the public API and Kind is the only kind of part that
// may occupy it.
type SlotSpec struct {
	Slot string
	Kind string
}

// CustodyConfig declares the equipment known to the fitting bench and the slots
// each equipment carries. The order of the SlotSpec slice is the order used by
// VacantSlots when it reports the missing positions of an equipment.
type CustodyConfig struct {
	Equips map[string][]SlotSpec
}

// SwappablePart is one detachable part. Wear travels with the part across
// equipment, OriginEquip remembers the equipment it was most recently detached
// from, and Custody is the equipment currently holding it. Custody is empty
// while the part is not mounted, and Detached records whether the part has ever
// left an equipment and entered the spare area.
type SwappablePart struct {
	PartID      string
	SlotKind    string
	Wear        float64
	OriginEquip string
	Custody     string
	Slot        string
	Detached    bool
}

// PartCustody is the ownership record of one part: the equipment and slot that
// currently hold it, or an empty equipment when the part is not mounted.
type PartCustody struct {
	PartID  string
	EquipID string
	Slot    string
}

// CustodyStats summarizes the registered parts and equipment occupancy of one
// fitting bench. Spare counts parts that left an equipment and have not been
// mounted again; a registered part that has never been mounted is neither
// mounted nor spare.
type CustodyStats struct {
	Parts   int
	Mounted int
	Spare   int
	Equips  int
	Vacant  int
}

// PartCustodySwap keeps every detachable part, its wear and the equipment that
// currently holds it. It mounts new parts, detaches mounted parts into the
// spare area and installs spare parts on the same slot kind of another
// equipment, always keeping a part in at most one place.
type PartCustodySwap struct {
	cfg CustodyConfig
}

// NewPartCustodySwap builds a fitting bench for the equipment layout carried by
// cfg. The constructor only records the layout; equipment state starts empty.
func NewPartCustodySwap(cfg CustodyConfig) *PartCustodySwap {
	return &PartCustodySwap{cfg: cfg}
}

// RegisterPart adds one detachable part with its declared slot kind and its
// current wear. A part number may be registered only once, and wear must be a
// finite non-negative number.
func (p *PartCustodySwap) RegisterPart(partID, slotKind string, wear float64) error {
	return errNotImplemented
}

// Attach mounts a registered part on one slot of one equipment. A part that is
// already held elsewhere is rejected, the slot kind must match the part, and
// the target slot must be vacant. On success the part's custody moves to the
// target equipment and the slot is no longer vacant.
func (p *PartCustodySwap) Attach(equipID, slot, partID string) error {
	return errNotImplemented
}

// Detach removes the part currently mounted on one slot and returns it to the
// spare area. Its wear is not changed by leaving the equipment. The slot must
// currently hold a part; a vacant slot reports an unknown part.
func (p *PartCustodySwap) Detach(equipID, slot string) error {
	return errNotImplemented
}

// Install mounts a part from the spare area on one slot of one equipment. The
// part must have been detached before, must not be held by any equipment, and
// its slot kind must match the target slot. On success the target slot stops
// being vacant and the part is held by the target equipment only.
func (p *PartCustodySwap) Install(equipID, slot, partID string) error {
	return errNotImplemented
}

// PartWear reports the current wear value of one part.
func (p *PartCustodySwap) PartWear(partID string) (float64, error) {
	return 0, errNotImplemented
}

// CustodyOf reports the equipment that currently holds one part. The result is
// empty when the part is not mounted; spare and never-mounted parts both report
// an empty equipment.
func (p *PartCustodySwap) CustodyOf(partID string) (string, error) {
	return "", errNotImplemented
}

// SlotKind reports the kind of part one slot accepts.
func (p *PartCustodySwap) SlotKind(equipID, slot string) (string, error) {
	return "", errNotImplemented
}

// VacantSlots lists the slots of one equipment that currently hold no part, in
// the order the slots were declared by the configuration.
func (p *PartCustodySwap) VacantSlots(equipID string) ([]string, error) {
	return nil, errNotImplemented
}

// Stats summarizes registered parts, mounted parts, parts in the spare area,
// configured equipment and vacant slots.
func (p *PartCustodySwap) Stats() CustodyStats {
	return CustodyStats{}
}

// Snapshot serializes every registered part with its wear, slot kind, origin
// equipment, current custody, mounted slot and detached marker, together with
// the occupancy of every configured slot.
func (p *PartCustodySwap) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the bench state with the snapshot content. Data that cannot
// describe a consistent bench is rejected and leaves the current custody and
// wear untouched.
func (p *PartCustodySwap) Restore(data []byte) error {
	return errNotImplemented
}
