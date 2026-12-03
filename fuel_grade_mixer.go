package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrGradeInvalid reports a fuel grade the vehicle never registered for its
	// tank, or a fueling volume that is zero or negative. A rejected call
	// leaves the layers of that tank exactly as they were.
	ErrGradeInvalid = errors.New("FGM_GRADE_INVALID: grade is not registered for this vehicle or the volume is not positive")
	// ErrTankOverflow reports a fueling volume larger than the free space left
	// in the tank. The whole fueling is rejected; no partial amount is poured.
	ErrTankOverflow = errors.New("FGM_TANK_OVERFLOW: fueling exceeds the free space left in the tank")
	// ErrOctaneLow is the reason a blend is reported as below the vehicle
	// requirement. Power and towing queries fold the same condition into their
	// result instead of returning an error.
	ErrOctaneLow = errors.New("FGM_OCTANE_LOW: blended octane is below the vehicle requirement")
	// ErrTowingBlocked reports that towing is refused because the blended
	// octane of the tank is below the requirement of the vehicle.
	ErrTowingBlocked = errors.New("FGM_TOW_BLOCKED: towing is blocked while the blend is below the requirement")
	// ErrDrainPartial reports a drain request larger than the stored volume. The
	// tank is emptied, the drained amount is returned together with this error
	// and the blend is recomputed from what is left.
	ErrDrainPartial = errors.New("FGM_DRAIN_PARTIAL: drain request exceeds the stored volume")
	// ErrVehicleUnknown reports a vehicle identifier that was never registered.
	ErrVehicleUnknown = errors.New("FGM_VEHICLE_UNKNOWN: vehicle is not registered")
	// ErrVehicleInvalid reports a blank identifier, a non-positive tank volume,
	// a non-positive octane requirement, an empty grade list, or a second
	// registration of an identifier that already exists.
	ErrVehicleInvalid = errors.New("FGM_VEHICLE_INVALID: vehicle registration is not usable")
	// ErrSnapshotInvalid reports snapshot bytes that cannot be restored. The
	// live state of the mixer is left untouched in that case.
	ErrSnapshotInvalid = errors.New("FGM_SNAPSHOT_INVALID: snapshot cannot be restored")
)

// Power factors a vehicle may use. The full factor needs a blend that reaches
// the requirement; the three smaller factors belong to blends that fall one,
// three or more than three octane points short.
const (
	PowerFull      = 1.0
	PowerSmallGap  = 0.75
	PowerMediumGap = 0.5
	PowerLargeGap  = 0.25
)

// SnapshotVersion identifies the snapshot layout written by Snapshot and
// accepted by Restore.
const SnapshotVersion = 1

// OctaneSpec is what one vehicle asks from its fuel: the minimum octane its
// engine is rated for and the grades the depot may pour into its tank. Fueling
// with any other grade is refused.
type OctaneSpec struct {
	Required float64
	Grades   []int
}

// FuelStratum is one layer of fuel inside a tank. Liters is the current volume
// of that layer and Seq is the settlement order in which it was recorded.
// Layers are kept in the order the fuel was poured and are never reordered.
type FuelStratum struct {
	Grade  int
	Liters float64
	Seq    int64
}

// StratumView is a copy of the layers of one tank together with the values
// derived from the whole tank: the stored volume, the volume-weighted octane
// and the requirement of the vehicle.
type StratumView struct {
	Strata   []FuelStratum
	Liters   float64
	Octane   float64
	Required float64
}

// FuelEvent records one settled fueling of one tank: the grade, the poured
// volume, the settlement tick it belongs to and its order inside that tick.
// Fueling records are append-only; draining does not add a fueling record.
type FuelEvent struct {
	Grade  int
	Liters float64
	Tick   int64
	Seq    int64
}

// MixerStats summarizes a mixer: how many vehicles it knows, how many layers
// and liters it holds across all tanks, and how many fueling records it keeps.
type MixerStats struct {
	Vehicles   int
	Strata     int
	Liters     float64
	FuelEvents int
}

// FuelGradeMixer records the tank of every vehicle as fuel layers by volume,
// blends them into a volume-weighted octane number and derives the power
// factor and the towing permission from the requirement of the vehicle.
//
// All entry points are safe for concurrent use. A single fueling, drain or
// restore becomes visible as one whole state change: readers never observe a
// tank that is halfway through an operation.
type FuelGradeMixer struct {
	mu       sync.Mutex
	tick     int64
	seq      int64
	vehicles map[string]*vehicleState
}

// vehicleState is the tank of one registered vehicle.
type vehicleState struct {
	spec       OctaneSpec
	tankLiters float64
	strata     []FuelStratum
	events     []FuelEvent
}

// NewFuelGradeMixer creates a mixer that knows no vehicle yet. The logical
// settlement tick starts at one.
func NewFuelGradeMixer() *FuelGradeMixer {
	return &FuelGradeMixer{tick: 1, vehicles: make(map[string]*vehicleState)}
}

// RegisterVehicle adds a vehicle with its octane requirement, the grades its
// tank accepts and the total volume of the tank. The identifier must be unused
// and the requirement, the tank volume and the grade list must all be usable;
// anything else is refused and no vehicle is created.
func (m *FuelGradeMixer) RegisterVehicle(id string, spec OctaneSpec, tankLiters float64) error {
	if strings.TrimSpace(id) == "" ||
		!positiveFinite(spec.Required) ||
		len(spec.Grades) == 0 ||
		!positiveFinite(tankLiters) {
		return ErrVehicleInvalid
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.vehicles[id]; exists {
		return ErrVehicleInvalid
	}

	grades := append([]int(nil), spec.Grades...)
	m.vehicles[id] = &vehicleState{
		spec: OctaneSpec{
			Required: spec.Required,
			Grades:   grades,
		},
		tankLiters: tankLiters,
	}
	return nil
}

// AddFuel pours one grade into the tank of a vehicle. The poured volume becomes
// a new layer that keeps the grade and its place in the pouring order, and a
// fueling record is appended under the current settlement tick. A grade the
// vehicle did not register and a volume that is zero or negative are refused;
// a volume that does not fit into the free space of the tank is refused as a
// whole. Refused fuelings leave the tank untouched.
func (m *FuelGradeMixer) AddFuel(id string, grade int, liters float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.vehicles[id]
	if !ok {
		return ErrVehicleUnknown
	}
	if !positiveFinite(liters) || !state.acceptsGrade(grade) {
		return ErrGradeInvalid
	}

	free := state.tankLiters - state.totalLiters()
	if liters > free && liters-free > volumeEpsilon {
		return ErrTankOverflow
	}

	m.seq++
	event := FuelEvent{
		Grade:  grade,
		Liters: liters,
		Tick:   m.tick,
		Seq:    m.seq,
	}
	state.strata = append(state.strata, FuelStratum{
		Grade:  grade,
		Liters: liters,
		Seq:    m.seq,
	})
	state.events = append(state.events, event)
	return nil
}

// DrainFuel takes fuel out of the tank starting from the layer poured first and
// returns how much was actually drained. A request larger than the stored
// volume empties the tank and reports ErrDrainPartial together with the amount
// that was really there. A request smaller than the stored volume stops as soon
// as the requested amount has been taken out.
func (m *FuelGradeMixer) DrainFuel(id string, liters float64) (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.vehicles[id]
	if !ok {
		return 0, ErrVehicleUnknown
	}
	if !positiveFinite(liters) {
		return 0, ErrGradeInvalid
	}

	stored := state.totalLiters()
	if liters > stored {
		if stored == 0 || liters-stored > volumeEpsilon {
			state.strata = nil
			return stored, ErrDrainPartial
		}
		liters = stored
	}

	remaining := liters
	consumed := 0
	for consumed < len(state.strata) && remaining > 0 {
		stratum := &state.strata[consumed]
		if stratum.Liters <= remaining+volumeEpsilon {
			remaining -= stratum.Liters
			if remaining < 0 {
				remaining = 0
			}
			consumed++
			continue
		}
		stratum.Liters -= remaining
		if stratum.Liters <= volumeEpsilon {
			stratum.Liters = 0
			consumed++
		}
		remaining = 0
	}
	if consumed > 0 {
		state.strata = append([]FuelStratum(nil), state.strata[consumed:]...)
	}
	return liters, nil
}

// Blend returns a copy of the layers of a tank together with the stored volume
// and the volume-weighted octane of the whole tank, and settles the current
// round: the logical tick advances by one so fuelings poured after the blend
// are recorded under the next tick.
func (m *FuelGradeMixer) Blend(id string) (StratumView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.vehicles[id]
	if !ok {
		return StratumView{}, ErrVehicleUnknown
	}

	view := state.view()
	m.tick++
	return view, nil
}

// Octane reports the volume-weighted octane of the fuel currently in the tank.
// An empty tank reports zero. Fuel that is no longer in the tank takes no part
// in the number.
func (m *FuelGradeMixer) Octane(id string) (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.vehicles[id]
	if !ok {
		return 0, ErrVehicleUnknown
	}
	return state.octane(), nil
}

// PowerFactor reports the share of engine power the vehicle may use: one while
// the blended octane reaches the requirement, a smaller factor once the blend
// falls short. An unknown vehicle reports zero.
func (m *FuelGradeMixer) PowerFactor(id string) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.vehicles[id]
	if !ok {
		return 0
	}
	return state.powerFactor()
}

// TowAllowed reports whether the vehicle may tow with the fuel currently in its
// tank. Towing is refused as soon as the blended octane is below the
// requirement; an unknown vehicle or an empty tank never tows.
func (m *FuelGradeMixer) TowAllowed(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.vehicles[id]
	if !ok || state.totalLiters() <= 0 {
		return false
	}
	octane := state.octane()
	return octane >= state.spec.Required
}

// FuelLog returns a copy of the fueling records of a vehicle in the order the
// fuelings were settled. Changing the returned slice does not change the
// records kept by the mixer.
func (m *FuelGradeMixer) FuelLog(id string) []FuelEvent {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.vehicles[id]
	if !ok || len(state.events) == 0 {
		return nil
	}
	return append([]FuelEvent(nil), state.events...)
}

// Snapshot serializes the registered vehicles, the tank layers, the fueling
// records, the settlement order and the logical tick.
func (m *FuelGradeMixer) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ids := make([]string, 0, len(m.vehicles))
	for id := range m.vehicles {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	snapshot := mixerSnapshot{
		Version:  SnapshotVersion,
		Tick:     m.tick,
		Seq:      m.seq,
		Vehicles: make([]vehicleSnapshot, 0, len(ids)),
	}
	for _, id := range ids {
		state := m.vehicles[id]
		snapshot.Vehicles = append(snapshot.Vehicles, vehicleSnapshot{
			ID:         id,
			Spec:       OctaneSpec{Required: state.spec.Required, Grades: append([]int(nil), state.spec.Grades...)},
			TankLiters: state.tankLiters,
			Strata:     append([]FuelStratum(nil), state.strata...),
			Events:     append([]FuelEvent(nil), state.events...),
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the live state with the content of a snapshot. Layers and
// fueling records keep the order they had when the snapshot was taken. Data
// that cannot be read is refused and the live state stays as it was.
func (m *FuelGradeMixer) Restore(data []byte) error {
	vehicles, tick, seq, err := decodeSnapshot(data)
	if err != nil {
		return ErrSnapshotInvalid
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.vehicles = vehicles
	m.tick = tick
	m.seq = seq
	return nil
}

// Stats summarizes the mixer across all tanks.
func (m *FuelGradeMixer) Stats() MixerStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := MixerStats{Vehicles: len(m.vehicles)}
	for _, state := range m.vehicles {
		stats.Strata += len(state.strata)
		stats.Liters += state.totalLiters()
		stats.FuelEvents += len(state.events)
	}
	return stats
}

const volumeEpsilon = 1e-9

func positiveFinite(value float64) bool {
	return value > 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func (state *vehicleState) acceptsGrade(grade int) bool {
	for _, accepted := range state.spec.Grades {
		if accepted == grade {
			return true
		}
	}
	return false
}

func (state *vehicleState) totalLiters() float64 {
	var total float64
	for _, stratum := range state.strata {
		total += stratum.Liters
	}
	return total
}

func (state *vehicleState) octane() float64 {
	var liters float64
	var weighted float64
	for _, stratum := range state.strata {
		if stratum.Liters <= 0 {
			continue
		}
		liters += stratum.Liters
		weighted += float64(stratum.Grade) * stratum.Liters
	}
	if liters == 0 {
		return 0
	}
	return weighted / liters
}

func (state *vehicleState) powerFactor() float64 {
	octane := state.octane()
	switch {
	case octane >= state.spec.Required:
		return PowerFull
	case state.spec.Required-octane <= 1:
		return PowerSmallGap
	case state.spec.Required-octane <= 3:
		return PowerMediumGap
	default:
		return PowerLargeGap
	}
}

func (state *vehicleState) view() StratumView {
	return StratumView{
		Strata:   append([]FuelStratum(nil), state.strata...),
		Liters:   state.totalLiters(),
		Octane:   state.octane(),
		Required: state.spec.Required,
	}
}

type mixerSnapshot struct {
	Version  int               `json:"version"`
	Tick     int64             `json:"tick"`
	Seq      int64             `json:"seq"`
	Vehicles []vehicleSnapshot `json:"vehicles"`
}

type vehicleSnapshot struct {
	ID         string        `json:"id"`
	Spec       OctaneSpec    `json:"spec"`
	TankLiters float64       `json:"tank_liters"`
	Strata     []FuelStratum `json:"strata"`
	Events     []FuelEvent   `json:"events"`
}

func decodeSnapshot(data []byte) (map[string]*vehicleState, int64, int64, error) {
	var snapshot mixerSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, 0, 0, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, 0, 0, errors.New("snapshot has trailing data")
	}
	if snapshot.Version != SnapshotVersion || snapshot.Tick < 1 || snapshot.Seq < 0 {
		return nil, 0, 0, errors.New("snapshot header is invalid")
	}

	vehicles := make(map[string]*vehicleState, len(snapshot.Vehicles))
	var maxEventSeq int64
	for _, saved := range snapshot.Vehicles {
		if strings.TrimSpace(saved.ID) == "" {
			return nil, 0, 0, errors.New("snapshot vehicle id is invalid")
		}
		if _, exists := vehicles[saved.ID]; exists {
			return nil, 0, 0, errors.New("snapshot vehicle id is duplicated")
		}
		if !positiveFinite(saved.Spec.Required) || len(saved.Spec.Grades) == 0 || !positiveFinite(saved.TankLiters) {
			return nil, 0, 0, errors.New("snapshot vehicle specification is invalid")
		}

		state := &vehicleState{
			spec: OctaneSpec{
				Required: saved.Spec.Required,
				Grades:   append([]int(nil), saved.Spec.Grades...),
			},
			tankLiters: saved.TankLiters,
			strata:     append([]FuelStratum(nil), saved.Strata...),
			events:     append([]FuelEvent(nil), saved.Events...),
		}

		var maxSeq int64
		var previousStratumSeq int64
		for _, stratum := range state.strata {
			if !state.acceptsGrade(stratum.Grade) ||
				!positiveFinite(stratum.Liters) ||
				stratum.Seq <= previousStratumSeq {
				return nil, 0, 0, errors.New("snapshot stratum is invalid")
			}
			previousStratumSeq = stratum.Seq
			if stratum.Seq > maxSeq {
				maxSeq = stratum.Seq
			}
		}
		if state.totalLiters() > state.tankLiters+volumeEpsilon {
			return nil, 0, 0, errors.New("snapshot tank is overflowing")
		}

		var previousEventSeq int64
		var previousEventTick int64
		for _, event := range state.events {
			if !state.acceptsGrade(event.Grade) ||
				!positiveFinite(event.Liters) ||
				event.Tick < 1 ||
				event.Tick > snapshot.Tick ||
				event.Seq <= previousEventSeq ||
				event.Tick < previousEventTick {
				return nil, 0, 0, errors.New("snapshot fuel event is invalid")
			}
			previousEventSeq = event.Seq
			previousEventTick = event.Tick
			if event.Seq > maxSeq {
				maxSeq = event.Seq
			}
			if event.Seq > maxEventSeq {
				maxEventSeq = event.Seq
			}
		}
		if maxSeq > snapshot.Seq {
			return nil, 0, 0, errors.New("snapshot sequence is inconsistent")
		}
		vehicles[saved.ID] = state
	}
	if maxEventSeq > snapshot.Seq {
		return nil, 0, 0, errors.New("snapshot sequence is inconsistent")
	}
	return vehicles, snapshot.Tick, snapshot.Seq, nil
}
