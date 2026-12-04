package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

type slotState struct {
	wear       int
	mode       Mode
	generation int
	fatigue    int
	repairs    int
	partGrade  int
}

type equipment struct {
	mu           sync.RWMutex
	slots        []slotState
	repairs      int
	replacements int
}

// FractureModeRepair keeps the wear, failure mode, repair generation and
// fatigue of every equipment slot and decides whether one repair is accepted.
type FractureModeRepair struct {
	cfg   Config
	valid bool

	mu     sync.RWMutex
	equips map[string]*equipment
}

// NewFractureModeRepair builds a tracker from the given wear model.
func NewFractureModeRepair(cfg Config) *FractureModeRepair {
	return &FractureModeRepair{
		cfg:    cfg,
		valid:  validConfig(cfg),
		equips: make(map[string]*equipment),
	}
}

func validConfig(cfg Config) bool {
	return cfg.FirstThreshold > 0 &&
		cfg.LastThreshold > 0 &&
		cfg.FirstThreshold < cfg.LastThreshold &&
		cfg.FatigueLimit > 0 &&
		cfg.GenerationDiscount > 0 &&
		cfg.SlotCount > 0
}

func (f *FractureModeRepair) slotInRange(slot int) bool {
	return slot >= 0 && slot < f.cfg.SlotCount
}

func (f *FractureModeRepair) loadEquipment(equipID string) *equipment {
	f.mu.RLock()
	eq := f.equips[equipID]
	f.mu.RUnlock()
	return eq
}

func (f *FractureModeRepair) ensureEquipment(equipID string) *equipment {
	eq := f.loadEquipment(equipID)
	if eq != nil {
		return eq
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	if eq = f.equips[equipID]; eq != nil {
		return eq
	}
	eq = &equipment{slots: make([]slotState, f.cfg.SlotCount)}
	f.equips[equipID] = eq
	return eq
}

func (f *FractureModeRepair) target(equipID string, slot int) (*equipment, error) {
	if !f.valid {
		return nil, ErrInvalidConfig
	}
	eq := f.loadEquipment(equipID)
	if eq == nil {
		return nil, ErrUnknownEquip
	}
	if !f.slotInRange(slot) {
		return nil, ErrUnknownSlot
	}
	return eq, nil
}

func effectiveThreshold(base, generation, discount int) int {
	if base < 1 {
		return 1
	}
	if generation <= 0 {
		return base
	}

	value := base
	for i := 0; i < generation && value > 1; i++ {
		quotient := value / discount
		if value%discount != 0 {
			quotient++
		}
		if quotient == value {
			break
		}
		value = quotient
	}
	if value < 1 {
		return 1
	}
	return value
}

func (f *FractureModeRepair) thresholdsFor(generation int) Thresholds {
	return Thresholds{
		First: effectiveThreshold(f.cfg.FirstThreshold, generation, f.cfg.GenerationDiscount),
		Last:  effectiveThreshold(f.cfg.LastThreshold, generation, f.cfg.GenerationDiscount),
	}
}

func modeFor(wear int, thresholds Thresholds) Mode {
	switch {
	case wear < thresholds.First:
		return ModeIntact
	case wear < thresholds.Last:
		return ModeRepairableCrack
	default:
		return ModeFracture
	}
}

// Impact adds wear to one slot of one equipment and registers the equipment on
// its first impact.
func (f *FractureModeRepair) Impact(equipID string, slot int, amount int) error {
	if !f.valid {
		return ErrInvalidConfig
	}
	if !f.slotInRange(slot) {
		return ErrUnknownSlot
	}
	if amount <= 0 {
		return ErrNoDamage
	}

	eq := f.ensureEquipment(equipID)
	eq.mu.Lock()
	defer eq.mu.Unlock()

	current := &eq.slots[slot]
	maxInt := int(^uint(0) >> 1)
	if current.wear > maxInt-amount {
		current.wear = maxInt
	} else {
		current.wear += amount
	}
	current.mode = modeFor(current.wear, f.thresholdsFor(current.generation))
	return nil
}

// WearOf reports the accumulated wear of one slot.
func (f *FractureModeRepair) WearOf(equipID string, slot int) (int, error) {
	eq, err := f.target(equipID, slot)
	if err != nil {
		return 0, err
	}
	eq.mu.RLock()
	defer eq.mu.RUnlock()
	return eq.slots[slot].wear, nil
}

// Judge reports the failure mode of one slot without changing any state.
func (f *FractureModeRepair) Judge(equipID string, slot int) (Mode, error) {
	eq, err := f.target(equipID, slot)
	if err != nil {
		return ModeIntact, err
	}
	eq.mu.RLock()
	defer eq.mu.RUnlock()
	return eq.slots[slot].mode, nil
}

// Repair accepts a repair of one repairable crack and clears the slot.
func (f *FractureModeRepair) Repair(equipID string, slot int) error {
	eq, err := f.target(equipID, slot)
	if err != nil {
		return err
	}
	eq.mu.Lock()
	defer eq.mu.Unlock()

	current := &eq.slots[slot]
	switch current.mode {
	case ModeIntact:
		return ErrNoDamage
	case ModeFracture:
		return ErrNotRepairable
	}
	if current.fatigue >= f.cfg.FatigueLimit {
		return ErrFatigueLimit
	}

	current.wear = 0
	current.mode = ModeIntact
	current.generation++
	current.repairs++
	eq.repairs++
	if f.cfg.FatigueStep > 0 {
		if f.cfg.FatigueStep >= f.cfg.FatigueLimit-current.fatigue {
			current.fatigue = f.cfg.FatigueLimit
		} else {
			current.fatigue += f.cfg.FatigueStep
		}
	}
	return nil
}

// ReplacePart swaps one fractured or worn out part and resets its slot.
func (f *FractureModeRepair) ReplacePart(equipID string, slot int, partGrade int) error {
	eq, err := f.target(equipID, slot)
	if err != nil {
		return err
	}
	eq.mu.Lock()
	defer eq.mu.Unlock()

	current := &eq.slots[slot]
	if current.mode != ModeFracture && current.fatigue < f.cfg.FatigueLimit {
		return ErrNotRepairable
	}

	current.wear = 0
	current.mode = ModeIntact
	current.generation = 0
	current.fatigue = 0
	current.repairs = 0
	current.partGrade = partGrade
	eq.replacements++
	return nil
}

// RepairCount reports how many repairs one slot has accepted.
func (f *FractureModeRepair) RepairCount(equipID string, slot int) (int, error) {
	eq, err := f.target(equipID, slot)
	if err != nil {
		return 0, err
	}
	eq.mu.RLock()
	defer eq.mu.RUnlock()
	return eq.slots[slot].repairs, nil
}

// ThresholdOf reports the two wear thresholds in force for the current repair
// generation of one slot.
func (f *FractureModeRepair) ThresholdOf(equipID string, slot int) (Thresholds, error) {
	eq, err := f.target(equipID, slot)
	if err != nil {
		return Thresholds{}, err
	}
	eq.mu.RLock()
	generation := eq.slots[slot].generation
	eq.mu.RUnlock()
	return f.thresholdsFor(generation), nil
}

// FatigueOf reports the accumulated repair fatigue of one slot.
func (f *FractureModeRepair) FatigueOf(equipID string, slot int) (int, error) {
	eq, err := f.target(equipID, slot)
	if err != nil {
		return 0, err
	}
	eq.mu.RLock()
	defer eq.mu.RUnlock()
	return eq.slots[slot].fatigue, nil
}

const snapshotVersion = 1

type snapshot struct {
	Version int                 `json:"version"`
	Equips  []equipmentSnapshot `json:"equips"`
}

type equipmentSnapshot struct {
	ID           string         `json:"id"`
	Slots        []slotSnapshot `json:"slots"`
	Repairs      int            `json:"repairs"`
	Replacements int            `json:"replacements"`
}

type slotSnapshot struct {
	Wear       int  `json:"wear"`
	Mode       Mode `json:"mode"`
	Generation int  `json:"generation"`
	Fatigue    int  `json:"fatigue"`
	Repairs    int  `json:"repairs"`
	PartGrade  int  `json:"part_grade"`
}

// Snapshot serializes every registered equipment slot.
func (f *FractureModeRepair) Snapshot() ([]byte, error) {
	if !f.valid {
		return nil, ErrInvalidConfig
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]string, 0, len(f.equips))
	for id := range f.equips {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	out := snapshot{
		Version: snapshotVersion,
		Equips:  make([]equipmentSnapshot, 0, len(ids)),
	}
	for _, id := range ids {
		eq := f.equips[id]
		eq.mu.RLock()
		es := equipmentSnapshot{
			ID:           id,
			Slots:        make([]slotSnapshot, len(eq.slots)),
			Repairs:      eq.repairs,
			Replacements: eq.replacements,
		}
		for i, slot := range eq.slots {
			es.Slots[i] = slotSnapshot{
				Wear:       slot.wear,
				Mode:       slot.mode,
				Generation: slot.generation,
				Fatigue:    slot.fatigue,
				Repairs:    slot.repairs,
				PartGrade:  slot.partGrade,
			}
		}
		eq.mu.RUnlock()
		out.Equips = append(out.Equips, es)
	}
	return json.Marshal(out)
}

// Restore replaces the tracker state with the snapshot content.
func (f *FractureModeRepair) Restore(data []byte) error {
	if !f.valid {
		return ErrInvalidConfig
	}

	var in snapshot
	if err := json.Unmarshal(data, &in); err != nil {
		return ErrInvalidSnapshot
	}
	if in.Version != snapshotVersion || in.Equips == nil {
		return ErrInvalidSnapshot
	}

	restored := make(map[string]*equipment, len(in.Equips))
	for _, es := range in.Equips {
		if _, exists := restored[es.ID]; exists {
			return ErrInvalidSnapshot
		}
		if len(es.Slots) != f.cfg.SlotCount || es.Repairs < 0 || es.Replacements < 0 {
			return ErrInvalidSnapshot
		}

		eq := &equipment{
			slots:        make([]slotState, len(es.Slots)),
			repairs:      es.Repairs,
			replacements: es.Replacements,
		}
		slotRepairs := 0
		for i, slot := range es.Slots {
			if slot.Wear < 0 || slot.Generation < 0 || slot.Fatigue < 0 ||
				slot.Fatigue > f.cfg.FatigueLimit || slot.Repairs < 0 ||
				slot.Repairs != slot.Generation ||
				slot.Mode < ModeIntact || slot.Mode > ModeFracture {
				return ErrInvalidSnapshot
			}
			if modeFor(slot.Wear, f.thresholdsFor(slot.Generation)) != slot.Mode {
				return ErrInvalidSnapshot
			}
			eq.slots[i] = slotState{
				wear:       slot.Wear,
				mode:       slot.Mode,
				generation: slot.Generation,
				fatigue:    slot.Fatigue,
				repairs:    slot.Repairs,
				partGrade:  slot.PartGrade,
			}
			slotRepairs += slot.Repairs
		}
		if es.Repairs < slotRepairs {
			return ErrInvalidSnapshot
		}
		restored[es.ID] = eq
	}

	f.mu.Lock()
	f.equips = restored
	f.mu.Unlock()
	return nil
}

// Stats summarizes registered equipment, modes and repair activity.
func (f *FractureModeRepair) Stats() RepairStats {
	if !f.valid {
		return RepairStats{}
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	stats := RepairStats{Equips: len(f.equips)}
	for _, eq := range f.equips {
		eq.mu.RLock()
		stats.Slots += len(eq.slots)
		stats.Repairs += eq.repairs
		stats.Replacements += eq.replacements
		for _, slot := range eq.slots {
			switch slot.mode {
			case ModeIntact:
				stats.Intact++
			case ModeRepairableCrack:
				stats.Cracks++
			case ModeFracture:
				stats.Fractures++
			}
		}
		eq.mu.RUnlock()
	}
	return stats
}
