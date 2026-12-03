package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
)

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

	mu      sync.RWMutex
	cfgErr  error
	parts   map[string]*SwappablePart
	slots   map[string]map[string]string
	invalid map[string]map[string]bool
}

// NewPartCustodySwap builds a fitting bench for the equipment layout carried by
// cfg. The constructor only records the layout; equipment state starts empty.
func NewPartCustodySwap(cfg CustodyConfig) *PartCustodySwap {
	copied := copyCustodyConfig(cfg)
	return &PartCustodySwap{
		cfg:     copied,
		cfgErr:  validateCustodyConfig(copied),
		parts:   make(map[string]*SwappablePart),
		slots:   make(map[string]map[string]string),
		invalid: make(map[string]map[string]bool),
	}
}

// RegisterPart adds one detachable part with its declared slot kind and its
// current wear. A part number may be registered only once, and wear must be a
// finite non-negative number.
func (p *PartCustodySwap) RegisterPart(partID, slotKind string, wear float64) error {
	if p == nil {
		return ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return err
	}
	if strings.TrimSpace(partID) == "" || strings.TrimSpace(slotKind) == "" {
		return ErrInvalidPart
	}
	if math.IsNaN(wear) || math.IsInf(wear, 0) || wear < 0 {
		return ErrInvalidWear
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.parts[partID]; ok {
		return ErrDuplicatePart
	}
	p.parts[partID] = &SwappablePart{
		PartID:   partID,
		SlotKind: slotKind,
		Wear:     wear,
	}
	return nil
}

// Attach mounts a registered part on one slot of one equipment. A part that is
// already held elsewhere is rejected, the slot kind must match the part, and
// the target slot must be vacant. On success the part's custody moves to the
// target equipment and the slot is no longer vacant.
func (p *PartCustodySwap) Attach(equipID, slot, partID string) error {
	if p == nil {
		return ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	slotSpec, err := p.lookupSlotLocked(equipID, slot)
	if err != nil {
		return err
	}
	part, ok := p.parts[partID]
	if !ok {
		return ErrUnknownPart
	}
	if part.SlotKind != slotSpec.Kind {
		return ErrSlotKindMismatch
	}
	if part.Custody != "" {
		return ErrPartInUse
	}
	if p.occupantLocked(equipID, slot) != "" {
		return ErrSlotOccupied
	}

	part.Custody = equipID
	part.Slot = slot
	p.setOccupantLocked(equipID, slot, partID)
	p.clearInvalidLocked(equipID, slot)
	return nil
}

// Detach removes the part currently mounted on one slot and returns it to the
// spare area. Its wear is not changed by leaving the equipment. The slot must
// currently hold a part; a vacant slot reports an unknown part.
func (p *PartCustodySwap) Detach(equipID, slot string) error {
	if p == nil {
		return ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, err := p.lookupSlotLocked(equipID, slot); err != nil {
		return err
	}
	partID := p.occupantLocked(equipID, slot)
	if partID == "" {
		return ErrUnknownPart
	}
	part, ok := p.parts[partID]
	if !ok {
		return ErrUnknownPart
	}

	delete(p.slots[equipID], slot)
	if len(p.slots[equipID]) == 0 {
		delete(p.slots, equipID)
	}
	part.Custody = ""
	part.Slot = ""
	part.OriginEquip = equipID
	part.Detached = true
	p.clearInvalidLocked(equipID, slot)
	return nil
}

// Install mounts a part from the spare area on one slot of one equipment. The
// part must have been detached before, must not be held by any equipment, and
// its slot kind must match the target slot. On success the target slot stops
// being vacant and the part is held by the target equipment only.
func (p *PartCustodySwap) Install(equipID, slot, partID string) error {
	if p == nil {
		return ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	slotSpec, err := p.lookupSlotLocked(equipID, slot)
	if err != nil {
		return err
	}
	part, ok := p.parts[partID]
	if !ok {
		return ErrUnknownPart
	}
	if part.SlotKind != slotSpec.Kind {
		return ErrSlotKindMismatch
	}
	if part.Custody != "" {
		return ErrPartInUse
	}
	if !part.Detached {
		return ErrPartNotDetached
	}
	if p.occupantLocked(equipID, slot) != "" {
		return ErrSlotOccupied
	}

	part.Custody = equipID
	part.Slot = slot
	p.setOccupantLocked(equipID, slot, partID)
	p.clearInvalidLocked(equipID, slot)
	return nil
}

// PartWear reports the current wear value of one part.
func (p *PartCustodySwap) PartWear(partID string) (float64, error) {
	if p == nil {
		return 0, ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return 0, err
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	part, ok := p.parts[partID]
	if !ok {
		return 0, ErrUnknownPart
	}
	return part.Wear, nil
}

// CustodyOf reports the equipment that currently holds one part. The result is
// empty when the part is not mounted; spare and never-mounted parts both report
// an empty equipment.
func (p *PartCustodySwap) CustodyOf(partID string) (string, error) {
	if p == nil {
		return "", ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return "", err
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	part, ok := p.parts[partID]
	if !ok {
		return "", ErrUnknownPart
	}
	return part.Custody, nil
}

// SlotKind reports the kind of part one slot accepts.
func (p *PartCustodySwap) SlotKind(equipID, slot string) (string, error) {
	if p == nil {
		return "", ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return "", err
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	slotSpec, err := p.lookupSlotLocked(equipID, slot)
	if err != nil {
		return "", err
	}
	return slotSpec.Kind, nil
}

// VacantSlots lists the slots of one equipment that currently hold no part, in
// the order the slots were declared by the configuration.
func (p *PartCustodySwap) VacantSlots(equipID string) ([]string, error) {
	if p == nil {
		return nil, ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return nil, err
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	slots, ok := p.cfg.Equips[equipID]
	if !ok {
		return nil, ErrUnknownEquip
	}
	vacant := make([]string, 0, len(slots))
	for _, spec := range slots {
		if p.occupantLocked(equipID, spec.Slot) == "" {
			vacant = append(vacant, spec.Slot)
		}
	}
	return vacant, nil
}

// Stats summarizes registered parts, mounted parts, parts in the spare area,
// configured equipment and vacant slots.
func (p *PartCustodySwap) Stats() CustodyStats {
	if p == nil {
		return CustodyStats{}
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	stats := CustodyStats{
		Parts:  len(p.parts),
		Equips: len(p.cfg.Equips),
	}
	for _, part := range p.parts {
		switch {
		case part.Custody != "":
			stats.Mounted++
		case part.Detached:
			stats.Spare++
		}
	}
	for equipID, slots := range p.cfg.Equips {
		for _, spec := range slots {
			if p.occupantLocked(equipID, spec.Slot) == "" {
				stats.Vacant++
			}
		}
	}
	return stats
}

// Snapshot serializes every registered part with its wear, slot kind, origin
// equipment, current custody, mounted slot and detached marker, together with
// the occupancy of every configured slot.
func (p *PartCustodySwap) Snapshot() ([]byte, error) {
	if p == nil {
		return nil, ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return nil, err
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	ids := make([]string, 0, len(p.parts))
	for partID := range p.parts {
		ids = append(ids, partID)
	}
	sort.Strings(ids)

	snapshot := custodySnapshot{
		Version: custodySnapshotVersion,
		Parts:   make([]snapshotPart, 0, len(ids)),
		Slots:   make([]snapshotSlot, 0),
	}
	for _, partID := range ids {
		part := p.parts[partID]
		snapshot.Parts = append(snapshot.Parts, snapshotPart{
			PartID:      part.PartID,
			SlotKind:    part.SlotKind,
			Wear:        part.Wear,
			OriginEquip: part.OriginEquip,
			Custody:     part.Custody,
			Slot:        part.Slot,
			Detached:    part.Detached,
		})
	}

	equipIDs := make([]string, 0, len(p.slots))
	for equipID := range p.slots {
		equipIDs = append(equipIDs, equipID)
	}
	sort.Strings(equipIDs)
	for _, equipID := range equipIDs {
		slotNames := make([]string, 0, len(p.slots[equipID]))
		for slot := range p.slots[equipID] {
			slotNames = append(slotNames, slot)
		}
		sort.Strings(slotNames)
		for _, slot := range slotNames {
			snapshot.Slots = append(snapshot.Slots, snapshotSlot{
				EquipID: equipID,
				Slot:    slot,
				PartID:  p.slots[equipID][slot],
			})
		}
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal custody snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the bench state with the snapshot content. Data that cannot
// describe a consistent bench is rejected and leaves the current custody and
// wear untouched.
func (p *PartCustodySwap) Restore(data []byte) error {
	if p == nil {
		return ErrInvalidConfig
	}
	if err := p.configError(); err != nil {
		return err
	}

	var snapshot custodySnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != nil {
		if !errors.Is(err, io.EOF) {
			return ErrInvalidSnapshot
		}
	} else {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != custodySnapshotVersion {
		return ErrInvalidSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	parts, slots, err := p.validateSnapshotLocked(snapshot)
	if err != nil {
		return ErrInvalidSnapshot
	}
	p.parts = parts
	p.slots = slots
	p.invalid = make(map[string]map[string]bool)
	return nil
}

const custodySnapshotVersion = 1

type custodySnapshot struct {
	Version int            `json:"version"`
	Parts   []snapshotPart `json:"parts"`
	Slots   []snapshotSlot `json:"slots"`
}

type snapshotPart struct {
	PartID      string  `json:"part_id"`
	SlotKind    string  `json:"slot_kind"`
	Wear        float64 `json:"wear"`
	OriginEquip string  `json:"origin_equip,omitempty"`
	Custody     string  `json:"custody,omitempty"`
	Slot        string  `json:"slot,omitempty"`
	Detached    bool    `json:"detached"`
}

type snapshotSlot struct {
	EquipID string `json:"equip_id"`
	Slot    string `json:"slot"`
	PartID  string `json:"part_id"`
}

func (p *PartCustodySwap) configError() error {
	if p.cfgErr != nil {
		return ErrInvalidConfig
	}
	return nil
}

func (p *PartCustodySwap) lookupSlotLocked(equipID, slot string) (SlotSpec, error) {
	slots, ok := p.cfg.Equips[equipID]
	if !ok {
		return SlotSpec{}, ErrUnknownEquip
	}
	for _, spec := range slots {
		if spec.Slot == slot {
			return spec, nil
		}
	}
	return SlotSpec{}, ErrUnknownSlot
}

func (p *PartCustodySwap) occupantLocked(equipID, slot string) string {
	return p.slots[equipID][slot]
}

func (p *PartCustodySwap) setOccupantLocked(equipID, slot, partID string) {
	if p.slots[equipID] == nil {
		p.slots[equipID] = make(map[string]string)
	}
	p.slots[equipID][slot] = partID
}

func (p *PartCustodySwap) clearInvalidLocked(equipID, slot string) {
	slots, ok := p.invalid[equipID]
	if !ok {
		return
	}
	delete(slots, slot)
	if len(slots) == 0 {
		delete(p.invalid, equipID)
	}
}

func (p *PartCustodySwap) validateSnapshotLocked(snapshot custodySnapshot) (map[string]*SwappablePart, map[string]map[string]string, error) {
	parts := make(map[string]*SwappablePart, len(snapshot.Parts))
	mountedAt := make(map[string]map[string]string)
	for _, saved := range snapshot.Parts {
		if strings.TrimSpace(saved.PartID) == "" || strings.TrimSpace(saved.SlotKind) == "" {
			return nil, nil, ErrInvalidSnapshot
		}
		if _, ok := parts[saved.PartID]; ok {
			return nil, nil, ErrInvalidSnapshot
		}
		if math.IsNaN(saved.Wear) || math.IsInf(saved.Wear, 0) || saved.Wear < 0 {
			return nil, nil, ErrInvalidSnapshot
		}
		if saved.OriginEquip != "" {
			if _, ok := p.cfg.Equips[saved.OriginEquip]; !ok {
				return nil, nil, ErrInvalidSnapshot
			}
		}
		if saved.Custody == "" {
			if saved.Slot != "" {
				return nil, nil, ErrInvalidSnapshot
			}
			if !saved.Detached && saved.OriginEquip != "" {
				return nil, nil, ErrInvalidSnapshot
			}
		} else {
			slotSpec, err := p.lookupSlotLocked(saved.Custody, saved.Slot)
			if err != nil || slotSpec.Kind != saved.SlotKind {
				return nil, nil, ErrInvalidSnapshot
			}
			if mountedAt[saved.Custody] == nil {
				mountedAt[saved.Custody] = make(map[string]string)
			}
			if mountedAt[saved.Custody][saved.Slot] != "" {
				return nil, nil, ErrInvalidSnapshot
			}
			mountedAt[saved.Custody][saved.Slot] = saved.PartID
		}
		parts[saved.PartID] = &SwappablePart{
			PartID:      saved.PartID,
			SlotKind:    saved.SlotKind,
			Wear:        saved.Wear,
			OriginEquip: saved.OriginEquip,
			Custody:     saved.Custody,
			Slot:        saved.Slot,
			Detached:    saved.Detached,
		}
	}

	slots := make(map[string]map[string]string, len(mountedAt))
	for _, saved := range snapshot.Slots {
		if saved.EquipID == "" || saved.Slot == "" || saved.PartID == "" {
			return nil, nil, ErrInvalidSnapshot
		}
		if _, err := p.lookupSlotLocked(saved.EquipID, saved.Slot); err != nil {
			return nil, nil, ErrInvalidSnapshot
		}
		part, ok := parts[saved.PartID]
		if !ok || part.Custody != saved.EquipID || part.Slot != saved.Slot {
			return nil, nil, ErrInvalidSnapshot
		}
		if slots[saved.EquipID] == nil {
			slots[saved.EquipID] = make(map[string]string)
		}
		if slots[saved.EquipID][saved.Slot] != "" {
			return nil, nil, ErrInvalidSnapshot
		}
		slots[saved.EquipID][saved.Slot] = saved.PartID
	}

	if len(slots) != len(mountedAt) {
		return nil, nil, ErrInvalidSnapshot
	}
	for equipID, slotsAtEquip := range mountedAt {
		restored := slots[equipID]
		if len(restored) != len(slotsAtEquip) {
			return nil, nil, ErrInvalidSnapshot
		}
		for slot, partID := range slotsAtEquip {
			if restored[slot] != partID {
				return nil, nil, ErrInvalidSnapshot
			}
		}
	}

	return parts, slots, nil
}

func copyCustodyConfig(cfg CustodyConfig) CustodyConfig {
	copied := CustodyConfig{Equips: make(map[string][]SlotSpec, len(cfg.Equips))}
	for equipID, slots := range cfg.Equips {
		slotsCopy := make([]SlotSpec, len(slots))
		copy(slotsCopy, slots)
		copied.Equips[equipID] = slotsCopy
	}
	return copied
}

func validateCustodyConfig(cfg CustodyConfig) error {
	for equipID, slots := range cfg.Equips {
		if strings.TrimSpace(equipID) == "" {
			return ErrInvalidConfig
		}
		if len(slots) == 0 {
			return ErrInvalidConfig
		}
		seen := make(map[string]struct{}, len(slots))
		for _, spec := range slots {
			if strings.TrimSpace(spec.Slot) == "" || strings.TrimSpace(spec.Kind) == "" {
				return ErrInvalidConfig
			}
			if _, ok := seen[spec.Slot]; ok {
				return ErrInvalidConfig
			}
			seen[spec.Slot] = struct{}{}
		}
	}
	return nil
}
