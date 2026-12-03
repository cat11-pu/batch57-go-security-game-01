// Package task implements the repair procedure bay of a racing workshop.
package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

var (
	// ErrStepOrder reports a step attempted out of the fixed order
	// disassemble, install, calibrate, inspect.
	ErrStepOrder = errors.New("RPB_STEP_ORDER: repair step is out of order")
	// ErrPartSpec reports a slot that is not part of the order or a part
	// whose specification does not match the original equipment of the order.
	ErrPartSpec = errors.New("RPB_PART_SPEC: part or slot does not match the repair order")
	// ErrPartWorn reports a part worn beyond the wear limit of the bay.
	ErrPartWorn = errors.New("RPB_PART_WORN: part wear exceeds the allowed limit")
	// ErrCalibrationDrift reports a calibration value that cannot be stored.
	ErrCalibrationDrift = errors.New("RPB_CALIBRATION_DRIFT: calibration value is not usable")
	// ErrOrderClosed reports a change attempt on an order that was already
	// delivered and is read-only.
	ErrOrderClosed = errors.New("RPB_ORDER_CLOSED: repair order is closed")
	// ErrInspectFail reports a residual error above the tolerance. The order
	// is rolled back to the state before disassembly.
	ErrInspectFail = errors.New("RPB_INSPECT_FAIL: residual error exceeds the tolerance")
	// ErrOrderExists reports a second registration of the same order number.
	ErrOrderExists = errors.New("RPB_ORDER_EXISTS: repair order already exists")
	// ErrOrderUnknown reports an order number the bay does not know.
	ErrOrderUnknown = errors.New("RPB_ORDER_UNKNOWN: repair order is unknown")
	// ErrInvalidOrder reports a blank order number, device or specification.
	ErrInvalidOrder = errors.New("RPB_ORDER_INVALID: repair order identity is blank")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("RPB_SNAPSHOT_INVALID: snapshot cannot be restored")
)

// Steps of one repair order. A new order starts awaiting disassembly and
// moves forward only; a failed inspection or a rework puts it back to
// awaiting disassembly while the disassembly records stay in place.
const (
	StepAwaitingDisassembly = "awaiting_disassembly"
	StepDisassembled        = "disassembled"
	StepInstalled           = "installed"
	StepCalibrated          = "calibrated"
	StepInspected           = "inspected"
	StepDelivered           = "delivered"
)

// PartSpec is the registration of one part: its identifier, the
// specification code it was made for and its wear value.
type PartSpec struct {
	ID       string
	SpecCode string
	Wear     int
}

// PartView is one installed part together with the slot it sits in and the
// critical flag the order had fixed for that slot.
type PartView struct {
	Slot     string
	PartID   string
	SpecCode string
	Wear     int
	Critical bool
}

// DisassemblyRecord is one completed disassembly of an order. Cycle grows by
// one with every fresh disassembly and never shrinks when an order rolls back.
type DisassemblyRecord struct {
	Cycle int
}

// OrderView is a read-only copy of one repair order.
type OrderView struct {
	ID            string
	Device        string
	SpecCode      string
	Step          string
	Residual      float64
	Delivered     bool
	Parts         []PartView
	Disassemblies []DisassemblyRecord
}

// RepairStats summarizes one bay over its whole lifetime. Every counter only
// grows; rollbacks and failed inspections never reset a counter.
type RepairStats struct {
	Orders              int
	Disassembled        int
	Installed           int
	Calibrated          int
	Inspected           int
	Reworked            int
	Delivered           int
	PartUses            int
	DisassembleFailures int
	InstallFailures     int
	CalibrateFailures   int
	InspectFailures     int
	DeliverFailures     int
}

// repairOrder is the mutable state of one repair order.
type repairOrder struct {
	id            string
	device        string
	specCode      string
	step          string
	residual      float64
	delivered     bool
	slots         map[string]bool
	parts         map[string]PartView
	disassemblies []DisassemblyRecord
}

// RepairProcedureBay keeps the registered parts and slots, the repair orders
// and the counters of one workshop.
type RepairProcedureBay struct {
	mu        sync.Mutex
	maxWear   int
	tolerance float64
	parts     map[string]PartSpec
	slots     map[string]bool
	orders    map[string]*repairOrder
	stats     RepairStats
}

const snapshotVersion = 1

type snapshotState struct {
	Version   int                      `json:"version"`
	MaxWear   int                      `json:"maxWear"`
	Tolerance float64                  `json:"tolerance"`
	Parts     map[string]PartSpec      `json:"parts"`
	Slots     map[string]bool          `json:"slots"`
	Orders    map[string]snapshotOrder `json:"orders"`
	Stats     RepairStats              `json:"stats"`
}

type snapshotOrder struct {
	ID            string              `json:"id"`
	Device        string              `json:"device"`
	SpecCode      string              `json:"specCode"`
	Step          string              `json:"step"`
	Residual      float64             `json:"residual"`
	Delivered     bool                `json:"delivered"`
	Slots         map[string]bool     `json:"slots"`
	Parts         map[string]PartView `json:"parts"`
	Disassemblies []DisassemblyRecord `json:"disassemblies"`
}

// NewRepairProcedureBay creates a bay with a fixed wear limit and a fixed
// inspection tolerance.
func NewRepairProcedureBay(maxWear int, tolerance float64) *RepairProcedureBay {
	return &RepairProcedureBay{
		maxWear:   maxWear,
		tolerance: tolerance,
		parts:     make(map[string]PartSpec),
		slots:     make(map[string]bool),
		orders:    make(map[string]*repairOrder),
	}
}

// initMaps makes a zero-valued bay usable as well.
func (b *RepairProcedureBay) initMaps() {
	if b.parts == nil {
		b.parts = make(map[string]PartSpec)
	}
	if b.slots == nil {
		b.slots = make(map[string]bool)
	}
	if b.orders == nil {
		b.orders = make(map[string]*repairOrder)
	}
}

// RegisterPart adds a part specification to the bay.
func (b *RepairProcedureBay) RegisterPart(id, specCode string, wear int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initMaps()
	b.parts[id] = PartSpec{ID: id, SpecCode: specCode, Wear: wear}
	return nil
}

// RegisterSlot adds or reconfigures a slot of the bay.
func (b *RepairProcedureBay) RegisterSlot(name string, critical bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initMaps()
	b.slots[name] = critical
	return nil
}

// OpenOrder registers a new repair order for one device and its original
// specification code.
func (b *RepairProcedureBay) OpenOrder(id, device, specCode string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initMaps()
	if id == "" || device == "" || specCode == "" {
		return ErrInvalidOrder
	}
	if _, ok := b.orders[id]; ok {
		return ErrOrderExists
	}
	slots := make(map[string]bool, len(b.slots))
	for name, critical := range b.slots {
		slots[name] = critical
	}
	b.orders[id] = &repairOrder{
		id:       id,
		device:   device,
		specCode: specCode,
		step:     StepAwaitingDisassembly,
		slots:    slots,
		parts:    make(map[string]PartView),
	}
	b.stats.Orders++
	return nil
}

// Disassemble moves an order from awaiting disassembly to disassembled.
func (b *RepairProcedureBay) Disassemble(order string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.orders[order]
	if !ok {
		b.stats.DisassembleFailures++
		return ErrOrderUnknown
	}
	if o.delivered {
		b.stats.DisassembleFailures++
		return ErrOrderClosed
	}
	switch o.step {
	case StepAwaitingDisassembly:
		o.disassemblies = append(o.disassemblies, DisassemblyRecord{Cycle: len(o.disassemblies) + 1})
		o.parts = make(map[string]PartView)
		o.residual = 0
		o.step = StepDisassembled
		b.stats.Disassembled++
		return nil
	case StepDisassembled:
		return nil
	default:
		b.stats.DisassembleFailures++
		return ErrStepOrder
	}
}

// InstallPart installs a registered part into a slot of a disassembled order.
func (b *RepairProcedureBay) InstallPart(order, partID, slot string, critical bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.orders[order]
	if !ok {
		b.stats.InstallFailures++
		return ErrOrderUnknown
	}
	if o.delivered {
		b.stats.InstallFailures++
		return ErrOrderClosed
	}
	if o.step != StepDisassembled && o.step != StepInstalled {
		b.stats.InstallFailures++
		return ErrStepOrder
	}
	slotCritical, registered := o.slots[slot]
	if !registered || slotCritical != critical {
		b.stats.InstallFailures++
		return ErrPartSpec
	}
	part, ok := b.parts[partID]
	if !ok || part.SpecCode != o.specCode {
		b.stats.InstallFailures++
		return ErrPartSpec
	}
	if part.Wear > b.maxWear {
		b.stats.InstallFailures++
		return ErrPartWorn
	}
	if previous, exists := o.parts[slot]; exists && previous.PartID == partID {
		return nil
	}
	o.parts[slot] = PartView{
		Slot:     slot,
		PartID:   partID,
		SpecCode: part.SpecCode,
		Wear:     part.Wear,
		Critical: slotCritical,
	}
	b.stats.PartUses++
	b.stats.Installed++
	if o.step == StepDisassembled {
		o.step = StepInstalled
	}
	return nil
}

// Calibrate stores the residual error produced by the calibration of an
// installed order.
func (b *RepairProcedureBay) Calibrate(order string, residual float64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.orders[order]
	if !ok {
		b.stats.CalibrateFailures++
		return ErrOrderUnknown
	}
	if o.delivered {
		b.stats.CalibrateFailures++
		return ErrOrderClosed
	}
	if o.step != StepInstalled && o.step != StepCalibrated {
		b.stats.CalibrateFailures++
		return ErrStepOrder
	}
	if math.IsNaN(residual) || math.IsInf(residual, 0) {
		b.stats.CalibrateFailures++
		return ErrCalibrationDrift
	}
	o.residual = math.Abs(residual)
	if o.step == StepInstalled {
		o.step = StepCalibrated
	}
	b.stats.Calibrated++
	return nil
}

// Inspect compares the stored residual error with the tolerance of the bay.
func (b *RepairProcedureBay) Inspect(order string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.orders[order]
	if !ok {
		b.stats.InspectFailures++
		return ErrOrderUnknown
	}
	if o.delivered {
		b.stats.InspectFailures++
		return ErrOrderClosed
	}
	if o.step == StepInspected {
		return nil
	}
	if o.step != StepCalibrated {
		b.stats.InspectFailures++
		return ErrStepOrder
	}
	if o.residual > b.tolerance {
		b.stats.InspectFailures++
		o.step = StepAwaitingDisassembly
		o.parts = make(map[string]PartView)
		o.residual = 0
		return ErrInspectFail
	}
	o.step = StepInspected
	b.stats.Inspected++
	return nil
}

// Rework rolls an active order back to the state before disassembly.
func (b *RepairProcedureBay) Rework(order string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.orders[order]
	if !ok {
		return ErrOrderUnknown
	}
	if o.delivered {
		return ErrOrderClosed
	}
	if o.step == StepAwaitingDisassembly {
		return ErrStepOrder
	}
	o.step = StepAwaitingDisassembly
	o.parts = make(map[string]PartView)
	o.residual = 0
	b.stats.Reworked++
	return nil
}

// Deliver closes an inspected order for good.
func (b *RepairProcedureBay) Deliver(order string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.orders[order]
	if !ok {
		b.stats.DeliverFailures++
		return ErrOrderUnknown
	}
	if o.delivered {
		b.stats.DeliverFailures++
		return ErrOrderClosed
	}
	if o.step != StepInspected {
		b.stats.DeliverFailures++
		return ErrStepOrder
	}
	o.delivered = true
	o.step = StepDelivered
	b.stats.Delivered++
	return nil
}

// Parts reports the parts installed in an order, ordered by slot.
func (b *RepairProcedureBay) Parts(order string) ([]PartView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.orders[order]
	if !ok {
		return nil, ErrOrderUnknown
	}
	return partsBySlot(o.parts), nil
}

// OrderOf reports a read-only view of one repair order.
func (b *RepairProcedureBay) OrderOf(order string) (OrderView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.orders[order]
	if !ok {
		return OrderView{}, false
	}
	return OrderView{
		ID:            o.id,
		Device:        o.device,
		SpecCode:      o.specCode,
		Step:          o.step,
		Residual:      o.residual,
		Delivered:     o.delivered,
		Parts:         partsBySlot(o.parts),
		Disassemblies: append([]DisassemblyRecord(nil), o.disassemblies...),
	}, true
}

// partsBySlot returns a sorted, independent copy of the installed parts.
func partsBySlot(parts map[string]PartView) []PartView {
	views := make([]PartView, 0, len(parts))
	for _, part := range parts {
		views = append(views, part)
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].Slot < views[j].Slot
	})
	return views
}

// Snapshot serializes the state of the bay.
func (b *RepairProcedureBay) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initMaps()
	state := snapshotState{
		Version:   snapshotVersion,
		MaxWear:   b.maxWear,
		Tolerance: b.tolerance,
		Parts:     make(map[string]PartSpec, len(b.parts)),
		Slots:     make(map[string]bool, len(b.slots)),
		Orders:    make(map[string]snapshotOrder, len(b.orders)),
		Stats:     b.stats,
	}
	for id, part := range b.parts {
		state.Parts[id] = part
	}
	for name, critical := range b.slots {
		state.Slots[name] = critical
	}
	for id, o := range b.orders {
		so := snapshotOrder{
			ID:            o.id,
			Device:        o.device,
			SpecCode:      o.specCode,
			Step:          o.step,
			Residual:      o.residual,
			Delivered:     o.delivered,
			Slots:         make(map[string]bool, len(o.slots)),
			Parts:         make(map[string]PartView, len(o.parts)),
			Disassemblies: append([]DisassemblyRecord(nil), o.disassemblies...),
		}
		for name, critical := range o.slots {
			so.Slots[name] = critical
		}
		for slot, part := range o.parts {
			so.Parts[slot] = part
		}
		state.Orders[id] = so
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the state of the bay with snapshot content.
func (b *RepairProcedureBay) Restore(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrInvalidSnapshot
	}
	if state.Version != snapshotVersion ||
		state.MaxWear != b.maxWear ||
		state.Tolerance != b.tolerance {
		return ErrInvalidSnapshot
	}
	parts := make(map[string]PartSpec, len(state.Parts))
	for id, part := range state.Parts {
		parts[id] = part
	}
	slots := make(map[string]bool, len(state.Slots))
	for name, critical := range state.Slots {
		slots[name] = critical
	}
	orders := make(map[string]*repairOrder, len(state.Orders))
	for id, so := range state.Orders {
		if !validStep(so.Step) {
			return ErrInvalidSnapshot
		}
		o := &repairOrder{
			id:            id,
			device:        so.Device,
			specCode:      so.SpecCode,
			step:          so.Step,
			residual:      so.Residual,
			delivered:     so.Delivered,
			slots:         make(map[string]bool, len(so.Slots)),
			parts:         make(map[string]PartView, len(so.Parts)),
			disassemblies: append([]DisassemblyRecord(nil), so.Disassemblies...),
		}
		for name, critical := range so.Slots {
			o.slots[name] = critical
		}
		for slot, part := range so.Parts {
			o.parts[slot] = part
		}
		orders[id] = o
	}
	b.parts = parts
	b.slots = slots
	b.orders = orders
	b.stats = state.Stats
	return nil
}

func validStep(step string) bool {
	switch step {
	case StepAwaitingDisassembly,
		StepDisassembled,
		StepInstalled,
		StepCalibrated,
		StepInspected,
		StepDelivered:
		return true
	default:
		return false
	}
}

// Stats summarizes the counters of the bay.
func (b *RepairProcedureBay) Stats() RepairStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}
