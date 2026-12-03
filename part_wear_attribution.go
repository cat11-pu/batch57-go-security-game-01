package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
)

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

var slotOrder = [...]string{SlotBlade, SlotGuard, SlotShoulder, SlotRing}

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
	switch s {
	case PartIntact:
		return "intact"
	case PartWorn:
		return "worn"
	case PartFailed:
		return "failed"
	default:
		return "unknown"
	}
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

type wearPart struct {
	wear      float64
	threshold float64
	grade     string
}

type wearEquipment struct {
	slots map[string]wearPart
}

// PartWearAttribution registers equipment, attributes impacts to their slots,
// accumulates wear, judges part states and keeps snapshots.
type PartWearAttribution struct {
	mu         sync.RWMutex
	cfg        WearConfig
	equipments map[string]*wearEquipment
	impacts    map[string]ImpactResult
	stats      WearStats
}

const snapshotVersion = 1

type snapshotDocument struct {
	Version    int                          `json:"version"`
	Config     WearConfig                   `json:"config"`
	Equipments map[string]snapshotEquipment `json:"equipments"`
	Impacts    map[string]ImpactResult      `json:"impacts"`
	Stats      WearStats                    `json:"stats"`
}

type snapshotEquipment struct {
	Slots map[string]snapshotPart `json:"slots"`
}

type snapshotPart struct {
	Wear      float64 `json:"wear"`
	Threshold float64 `json:"threshold"`
	Grade     string  `json:"grade"`
}

// NewPartWearAttribution creates an attributor for the equipment roster and
// slot thresholds carried by cfg.
func NewPartWearAttribution(cfg WearConfig) *PartWearAttribution {
	cfg = cloneConfig(cfg)
	p := &PartWearAttribution{
		cfg:        cfg,
		equipments: make(map[string]*wearEquipment, len(cfg.Equipments)),
		impacts:    make(map[string]ImpactResult),
		stats:      WearStats{BySlot: emptySlotStats()},
	}

	for _, equipID := range cfg.Equipments {
		if _, exists := p.equipments[equipID]; exists {
			continue
		}
		p.equipments[equipID] = newWearEquipment(cfg)
	}
	p.stats.Equipments = len(p.equipments)
	return p
}

// Impact attributes one impact to the slots prescribed by its damage type and
// deflection marker, then accumulates the impulse on those slots.
func (p *PartWearAttribution) Impact(equipID, impactID, slot, damageType string, amount float64, deflected bool) (ImpactResult, error) {
	if strings.TrimSpace(impactID) == "" {
		return ImpactResult{}, ErrInvalidImpact
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	equipment, ok := p.equipments[equipID]
	if !ok {
		return ImpactResult{}, ErrUnknownEquip
	}

	if first, exists := p.impacts[impactID]; exists {
		if first.EquipID != equipID {
			return ImpactResult{}, fmt.Errorf("%w: %q", ErrDuplicateImpact, impactID)
		}
		p.stats.Replayed++
		first.Repeated = true
		first.Slots = cloneSlots(first.Slots)
		return first, nil
	}

	slots, err := attributionSlots(slot, damageType, deflected)
	if err != nil {
		return ImpactResult{}, err
	}
	if !validPositiveFinite(amount) {
		return ImpactResult{}, ErrInvalidAmount
	}

	result := ImpactResult{
		ImpactID:   impactID,
		EquipID:    equipID,
		DamageType: damageType,
		Slots:      cloneSlots(slots),
		Amount:     amount,
		Deflected:  deflected,
	}

	for _, attributedSlot := range slots {
		part := equipment.slots[attributedSlot]
		part.wear += amount
		equipment.slots[attributedSlot] = part

		stat := p.stats.BySlot[attributedSlot]
		stat.Impacts++
		stat.Wear += amount
		p.stats.BySlot[attributedSlot] = stat
	}
	p.stats.Impacts++
	p.impacts[impactID] = cloneImpactResult(result)

	return result, nil
}

// WearOf reports the accumulated wear of one slot.
func (p *PartWearAttribution) WearOf(equipID, slot string) (float64, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	part, err := p.partLocked(equipID, slot)
	if err != nil {
		return 0, err
	}
	return part.wear, nil
}

// TotalWear reports the sum of the four slot wear values of one equipment.
func (p *PartWearAttribution) TotalWear(equipID string) (float64, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	equipment, ok := p.equipments[equipID]
	if !ok {
		return 0, ErrUnknownEquip
	}

	var total float64
	for _, slot := range slotOrder {
		total += equipment.slots[slot].wear
	}
	return total, nil
}

// Judge reports the current state of one slot.
func (p *PartWearAttribution) Judge(equipID, slot string) (PartState, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	part, err := p.partLocked(equipID, slot)
	if err != nil {
		return PartIntact, err
	}
	return judgePart(part), nil
}

// Repair lowers the wear of one slot by the given amount.
func (p *PartWearAttribution) Repair(equipID, slot string, amount float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	part, err := p.partLocked(equipID, slot)
	if err != nil {
		return err
	}
	if !validPositiveFinite(amount) {
		return ErrInvalidAmount
	}

	equipment := p.equipments[equipID]
	part.wear -= amount
	if part.wear < 0 {
		part.wear = 0
	}
	equipment.slots[slot] = part
	p.stats.Repairs++
	return nil
}

// ReplacePart clears the wear of one slot and resets its failure threshold to
// the threshold registered for partGrade.
func (p *PartWearAttribution) ReplacePart(equipID, slot, partGrade string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.equipments[equipID]; !ok {
		return ErrUnknownEquip
	}
	if !knownSlot(slot) {
		return ErrUnknownSlot
	}
	threshold, ok := p.cfg.GradeThresholds[partGrade]
	if !ok {
		return ErrUnknownGrade
	}

	equipment := p.equipments[equipID]
	equipment.slots[slot] = wearPart{threshold: threshold, grade: partGrade}
	p.stats.Replacements++
	return nil
}

// Availability reports one row for each of the four slots together with the
// remaining impulse each slot can still absorb.
func (p *PartWearAttribution) Availability(equipID string) ([]SlotView, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	equipment, ok := p.equipments[equipID]
	if !ok {
		return nil, ErrUnknownEquip
	}

	views := make([]SlotView, 0, len(slotOrder))
	usable := true
	for _, slot := range slotOrder {
		part := equipment.slots[slot]
		state := judgePart(part)
		if state == PartFailed {
			usable = false
		}
		views = append(views, SlotView{
			Slot:      slot,
			Grade:     part.grade,
			Wear:      part.wear,
			Threshold: part.threshold,
			Remaining: remainingImpulse(part),
			State:     state,
		})
	}
	for i := range views {
		views[i].EquipUsable = usable
	}
	return views, nil
}

// Snapshot serializes the equipment roster, slot wear, thresholds, part grades,
// registered impact numbers and counters.
func (p *PartWearAttribution) Snapshot() ([]byte, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	doc := snapshotDocument{
		Version:    snapshotVersion,
		Config:     cloneConfig(p.cfg),
		Equipments: make(map[string]snapshotEquipment, len(p.equipments)),
		Impacts:    make(map[string]ImpactResult, len(p.impacts)),
		Stats:      cloneStats(p.stats),
	}
	for equipID, equipment := range p.equipments {
		slots := make(map[string]snapshotPart, len(slotOrder))
		for _, slot := range slotOrder {
			part := equipment.slots[slot]
			slots[slot] = snapshotPart{
				Wear:      part.wear,
				Threshold: part.threshold,
				Grade:     part.grade,
			}
		}
		doc.Equipments[equipID] = snapshotEquipment{Slots: slots}
	}
	for impactID, result := range p.impacts {
		doc.Impacts[impactID] = cloneImpactResult(result)
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the attributor state with the snapshot content.
func (p *PartWearAttribution) Restore(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot", ErrInvalidSnapshot)
	}

	doc, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	cfg, equipments, impacts, stats, err := restoreState(doc)
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = cfg
	p.equipments = equipments
	p.impacts = impacts
	p.stats = stats
	return nil
}

// Stats summarizes the registered equipment, accepted work and per-slot
// accumulation.
func (p *PartWearAttribution) Stats() WearStats {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneStats(p.stats)
}

func cloneConfig(cfg WearConfig) WearConfig {
	out := cfg
	out.Equipments = append([]string(nil), cfg.Equipments...)
	out.GradeThresholds = make(map[string]float64, len(cfg.GradeThresholds))
	for grade, threshold := range cfg.GradeThresholds {
		out.GradeThresholds[grade] = threshold
	}
	return out
}

func newWearEquipment(cfg WearConfig) *wearEquipment {
	return &wearEquipment{slots: map[string]wearPart{
		SlotBlade:    {threshold: cfg.BladeLimit},
		SlotGuard:    {threshold: cfg.GuardLimit},
		SlotShoulder: {threshold: cfg.ShoulderLimit},
		SlotRing:     {threshold: cfg.RingLimit},
	}}
}

func emptySlotStats() map[string]SlotStat {
	stats := make(map[string]SlotStat, len(slotOrder))
	for _, slot := range slotOrder {
		stats[slot] = SlotStat{}
	}
	return stats
}

func cloneSlots(slots []string) []string {
	return append([]string(nil), slots...)
}

func cloneImpactResult(result ImpactResult) ImpactResult {
	result.Slots = cloneSlots(result.Slots)
	return result
}

func cloneStats(stats WearStats) WearStats {
	out := stats
	out.BySlot = make(map[string]SlotStat, len(stats.BySlot))
	for slot, stat := range stats.BySlot {
		out.BySlot[slot] = stat
	}
	return out
}

func knownSlot(slot string) bool {
	switch slot {
	case SlotBlade, SlotGuard, SlotShoulder, SlotRing:
		return true
	default:
		return false
	}
}

func validPositiveFinite(amount float64) bool {
	return amount > 0 && !math.IsNaN(amount) && !math.IsInf(amount, 0)
}

func finiteNumber(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func attributionSlots(slot, damageType string, deflected bool) ([]string, error) {
	if !knownSlot(slot) {
		return nil, ErrUnknownSlot
	}

	switch damageType {
	case DamageSlash, DamageBlunt, DamagePierce:
	default:
		return nil, ErrUnknownDamageType
	}

	if deflected {
		if slot != SlotGuard {
			return nil, ErrSlotMismatch
		}
		return []string{SlotGuard}, nil
	}

	switch damageType {
	case DamageSlash:
		if slot != SlotBlade {
			return nil, ErrSlotMismatch
		}
		return []string{SlotBlade}, nil
	case DamageBlunt:
		if slot != SlotGuard && slot != SlotShoulder {
			return nil, ErrSlotMismatch
		}
		return []string{SlotGuard, SlotShoulder}, nil
	default: // DamagePierce
		if slot != SlotRing {
			return nil, ErrSlotMismatch
		}
		return []string{SlotRing}, nil
	}
}

func (p *PartWearAttribution) partLocked(equipID, slot string) (wearPart, error) {
	equipment, ok := p.equipments[equipID]
	if !ok {
		return wearPart{}, ErrUnknownEquip
	}
	if !knownSlot(slot) {
		return wearPart{}, ErrUnknownSlot
	}
	return equipment.slots[slot], nil
}

func judgePart(part wearPart) PartState {
	if part.wear >= part.threshold {
		return PartFailed
	}
	if part.wear > 0 {
		return PartWorn
	}
	return PartIntact
}

func remainingImpulse(part wearPart) float64 {
	remaining := part.threshold - part.wear
	if remaining < 0 {
		return 0
	}
	return remaining
}

func decodeSnapshot(data []byte) (snapshotDocument, error) {
	var doc snapshotDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc); err != nil {
		return snapshotDocument{}, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return snapshotDocument{}, fmt.Errorf("%w: trailing JSON value", ErrInvalidSnapshot)
		}
		return snapshotDocument{}, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	return doc, nil
}

func restoreState(doc snapshotDocument) (WearConfig, map[string]*wearEquipment, map[string]ImpactResult, WearStats, error) {
	invalid := func(format string, args ...any) (WearConfig, map[string]*wearEquipment, map[string]ImpactResult, WearStats, error) {
		return WearConfig{}, nil, nil, WearStats{}, fmt.Errorf("%w: %s", ErrInvalidSnapshot, fmt.Sprintf(format, args...))
	}

	if doc.Version != snapshotVersion {
		return invalid("unsupported version %d", doc.Version)
	}
	if doc.Equipments == nil {
		return invalid("missing equipment state")
	}

	cfg := cloneConfig(doc.Config)
	equipments := make(map[string]*wearEquipment, len(doc.Equipments))
	for equipID, snapshotEquip := range doc.Equipments {
		if snapshotEquip.Slots == nil || len(snapshotEquip.Slots) != len(slotOrder) {
			return invalid("equipment %q does not contain exactly four slots", equipID)
		}
		equipment := &wearEquipment{slots: make(map[string]wearPart, len(slotOrder))}
		for _, slot := range slotOrder {
			snapshotSlot, ok := snapshotEquip.Slots[slot]
			if !ok {
				return invalid("equipment %q is missing slot %q", equipID, slot)
			}
			if !finiteNumber(snapshotSlot.Wear) || snapshotSlot.Wear < 0 {
				return invalid("equipment %q slot %q has invalid wear", equipID, slot)
			}
			if !finiteNumber(snapshotSlot.Threshold) {
				return invalid("equipment %q slot %q has invalid threshold", equipID, slot)
			}
			if snapshotSlot.Grade != "" {
				if _, ok := cfg.GradeThresholds[snapshotSlot.Grade]; !ok {
					return invalid("equipment %q slot %q has unknown grade %q", equipID, slot, snapshotSlot.Grade)
				}
			}
			equipment.slots[slot] = wearPart{
				wear:      snapshotSlot.Wear,
				threshold: snapshotSlot.Threshold,
				grade:     snapshotSlot.Grade,
			}
		}
		equipments[equipID] = equipment
	}

	impacts := make(map[string]ImpactResult, len(doc.Impacts))
	for impactID, result := range doc.Impacts {
		if strings.TrimSpace(impactID) == "" || result.ImpactID != impactID {
			return invalid("impact key %q does not match its result", impactID)
		}
		if _, ok := equipments[result.EquipID]; !ok {
			return invalid("impact %q refers to unknown equipment %q", impactID, result.EquipID)
		}
		if !validPositiveFinite(result.Amount) {
			return invalid("impact %q has invalid amount", impactID)
		}
		if result.Repeated {
			return invalid("impact %q is stored as a replay", impactID)
		}
		expected, err := snapshotAttributionSlots(result)
		if err != nil {
			return invalid("impact %q has invalid attribution: %v", impactID, err)
		}
		if !sameSlots(expected, result.Slots) {
			return invalid("impact %q slots do not match its damage type", impactID)
		}
		impacts[impactID] = cloneImpactResult(result)
	}

	stats := cloneStats(doc.Stats)
	if stats.Equipments != len(equipments) {
		return invalid("statistics equipment count does not match state")
	}
	if stats.Impacts != len(impacts) {
		return invalid("statistics impact count does not match registered impacts")
	}
	if stats.Replayed < 0 || stats.Repairs < 0 || stats.Replacements < 0 {
		return invalid("statistics contain negative counters")
	}
	if len(stats.BySlot) != len(slotOrder) {
		return invalid("statistics do not contain exactly four slots")
	}
	for _, slot := range slotOrder {
		stat, ok := stats.BySlot[slot]
		if !ok {
			return invalid("statistics are missing slot %q", slot)
		}
		if stat.Impacts < 0 || !finiteNumber(stat.Wear) || stat.Wear < 0 {
			return invalid("statistics for slot %q are invalid", slot)
		}
	}

	return cfg, equipments, impacts, stats, nil
}

func snapshotAttributionSlots(result ImpactResult) ([]string, error) {
	switch result.DamageType {
	case DamageSlash, DamageBlunt, DamagePierce:
	default:
		return nil, ErrUnknownDamageType
	}
	if len(result.Slots) == 0 {
		return nil, ErrSlotMismatch
	}
	if result.Deflected {
		if len(result.Slots) != 1 || result.Slots[0] != SlotGuard {
			return nil, ErrSlotMismatch
		}
		return []string{SlotGuard}, nil
	}
	switch result.DamageType {
	case DamageSlash:
		return []string{SlotBlade}, nil
	case DamageBlunt:
		return []string{SlotGuard, SlotShoulder}, nil
	default:
		return []string{SlotRing}, nil
	}
}

func sameSlots(want, got []string) bool {
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if want[i] != got[i] {
			return false
		}
	}
	return true
}
