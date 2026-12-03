package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var (
	// ErrAxleOverload reports a hitch attempt whose axle load total is above
	// the configured ceiling. The hitch stays open for inspection.
	ErrAxleOverload = errors.New("ALH_AXLE_OVERLOAD")
	// ErrParkUnset reports decoupling on a slope while the trailer park brake
	// has not been set.
	ErrParkUnset = errors.New("ALH_PARK_UNSET")
	// ErrAlignTolerance reports a lock attempt without a valid alignment
	// record or with a height difference outside the tolerance band.
	ErrAlignTolerance = errors.New("ALH_ALIGN_TOLERANCE")
	// ErrHitchBusy reports a hitch transition that does not fit the current
	// state, such as locking twice or decoupling while detached.
	ErrHitchBusy = errors.New("ALH_HITCH_BUSY")
	// ErrTrailerUnknown reports an operation on a trailer that was never
	// registered.
	ErrTrailerUnknown = errors.New("ALH_TRAILER_UNKNOWN")
	// ErrCargoLocked reports a cargo load or shift while the trailer is locked
	// to the tractor.
	ErrCargoLocked = errors.New("ALH_CARGO_LOCKED")
	// ErrInvalidBase reports a non-positive axle base given at registration.
	ErrInvalidBase = errors.New("ALH_INVALID_BASE")
	// ErrInvalidCargo reports a cargo weight or offset outside the allowed
	// range for the trailer.
	ErrInvalidCargo = errors.New("ALH_INVALID_CARGO")
	// ErrSnapshotInvalid reports snapshot bytes that cannot be restored. The
	// live state is left untouched in that case.
	ErrSnapshotInvalid = errors.New("ALH_SNAPSHOT_INVALID")
)

// Hitch states of one trailer. A detached trailer can be aligned, an aligned
// trailer can be locked, and only a locked trailer can be decoupled.
const (
	HitchDetached = "detached"
	HitchAligned  = "aligned"
	HitchLocked   = "locked"
)

// SnapshotVersion identifies the layout written by Snapshot and accepted by
// Restore.
const SnapshotVersion = 1

// Tractor is one registered towing unit with the lever arms of its own axles.
type Tractor struct {
	ID        string
	FrontBase int
	RearBase  int
}

// Stats summarizes the registry, the hitch and park flags and the axle load
// recorded for the most recent successful lock.
type Stats struct {
	Tractors       int
	Trailers       int
	Hitched        int
	Parked         int
	CargoWeight    int
	LastHitchFront int
	LastHitchRear  int
	LastHitchTotal int
}

// AxleLoadHitch keeps the axle load distribution and the hitch, park and
// alignment state of every registered trailer, and decides whether a trailer
// may be locked to its tractor.
type AxleLoadHitch struct {
	maxAxleLoad    int
	alignTolerance int

	mu       sync.RWMutex
	tractors map[string]Tractor
	trailers map[string]*trailerState

	lastHitchFront int
	lastHitchRear  int
	lastHitchTotal int
}

type trailerState struct {
	ID string

	frontBase int
	rearBase  int

	cargoWeight int
	cargoOffset int
	axleFront   int
	axleRear    int

	heightDiff int
	aligned    bool
	locked     bool
	parkBrake  bool
}

type snapshotData struct {
	Version        int                        `json:"version"`
	MaxAxleLoad    int                        `json:"max_axle_load"`
	AlignTolerance int                        `json:"align_tolerance"`
	Tractors       map[string]Tractor         `json:"tractors"`
	Trailers       map[string]snapshotTrailer `json:"trailers"`
	LastHitchFront int                        `json:"last_hitch_front"`
	LastHitchRear  int                        `json:"last_hitch_rear"`
	LastHitchTotal int                        `json:"last_hitch_total"`
}

type snapshotTrailer struct {
	ID string `json:"id"`

	FrontBase int `json:"front_base"`
	RearBase  int `json:"rear_base"`

	CargoWeight int `json:"cargo_weight"`
	CargoOffset int `json:"cargo_offset"`
	AxleFront   int `json:"axle_front"`
	AxleRear    int `json:"axle_rear"`

	HeightDiff int  `json:"height_diff"`
	Aligned    bool `json:"aligned"`
	Locked     bool `json:"locked"`
	ParkBrake  bool `json:"park_brake"`
}

// NewAxleLoadHitch creates a hitch board with an axle load ceiling and a
// height difference tolerance, both in the same units as the load bases and
// the cargo weight.
func NewAxleLoadHitch(maxAxleLoad int, alignTolerance int) *AxleLoadHitch {
	return &AxleLoadHitch{
		maxAxleLoad:    maxAxleLoad,
		alignTolerance: alignTolerance,
		tractors:       make(map[string]Tractor),
		trailers:       make(map[string]*trailerState),
	}
}

// RegisterTractor records the axle bases of one towing unit. Non-positive
// bases are rejected and leave the registry untouched.
func (h *AxleLoadHitch) RegisterTractor(id string, frontBase int, rearBase int) error {
	if frontBase <= 0 || rearBase <= 0 {
		return ErrInvalidBase
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.tractors == nil {
		h.tractors = make(map[string]Tractor)
	}
	h.tractors[id] = Tractor{ID: id, FrontBase: frontBase, RearBase: rearBase}
	return nil
}

// RegisterTrailer records the axle bases of one trailer. Non-positive bases
// are rejected and leave the registry untouched.
func (h *AxleLoadHitch) RegisterTrailer(id string, frontBase int, rearBase int) error {
	if frontBase <= 0 || rearBase <= 0 {
		return ErrInvalidBase
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if h.trailers == nil {
		h.trailers = make(map[string]*trailerState)
	}

	state, ok := h.trailers[id]
	if !ok {
		h.trailers[id] = &trailerState{
			ID:        id,
			frontBase: frontBase,
			rearBase:  rearBase,
		}
		return nil
	}

	state.frontBase = frontBase
	state.rearBase = rearBase
	state.axleFront, state.axleRear = splitAxleLoad(
		frontBase,
		rearBase,
		state.cargoWeight,
		state.cargoOffset,
	)
	return nil
}

// LoadCargo places a cargo weight at a longitudinal offset measured from the
// middle of the wheelbase, positive towards the rear axle.
func (h *AxleLoadHitch) LoadCargo(trailerID string, weight int, offset int) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	state, err := h.trailer(trailerID)
	if err != nil {
		return err
	}
	if state.locked {
		return ErrCargoLocked
	}
	if weight < 0 || offset < -state.frontBase || offset > state.rearBase {
		return ErrInvalidCargo
	}

	state.cargoWeight = weight
	state.cargoOffset = offset
	state.axleFront, state.axleRear = splitAxleLoad(
		state.frontBase,
		state.rearBase,
		weight,
		offset,
	)
	return nil
}

// ShiftCargo moves the cargo already on the trailer to a new offset without
// changing its weight.
func (h *AxleLoadHitch) ShiftCargo(trailerID string, offset int) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	state, err := h.trailer(trailerID)
	if err != nil {
		return err
	}
	if state.locked {
		return ErrCargoLocked
	}
	if offset < -state.frontBase || offset > state.rearBase {
		return ErrInvalidCargo
	}

	state.cargoOffset = offset
	state.axleFront, state.axleRear = splitAxleLoad(
		state.frontBase,
		state.rearBase,
		state.cargoWeight,
		offset,
	)
	return nil
}

// AlignHitch records the height difference seen during the current alignment
// attempt. It does not change the hitch state.
func (h *AxleLoadHitch) AlignHitch(trailerID string, heightDiff int) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	state, err := h.trailer(trailerID)
	if err != nil {
		return err
	}
	state.heightDiff = heightDiff
	state.aligned = true
	return nil
}

// LockHitch locks the trailer to its tractor when the alignment and the axle
// load both fit.
func (h *AxleLoadHitch) LockHitch(trailerID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	state, err := h.trailer(trailerID)
	if err != nil {
		return err
	}
	if state.locked {
		return ErrHitchBusy
	}
	if !state.aligned || exceedsTolerance(state.heightDiff, h.alignTolerance) {
		return ErrAlignTolerance
	}

	front, rear := splitAxleLoad(
		state.frontBase,
		state.rearBase,
		state.cargoWeight,
		state.cargoOffset,
	)
	state.axleFront, state.axleRear = front, rear
	if front+rear > h.maxAxleLoad {
		return ErrAxleOverload
	}

	state.locked = true
	h.lastHitchFront = front
	h.lastHitchRear = rear
	h.lastHitchTotal = front + rear
	return nil
}

// SetParkBrake sets or releases the trailer park brake. Setting the same value
// twice is harmless.
func (h *AxleLoadHitch) SetParkBrake(trailerID string, set bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	state, err := h.trailer(trailerID)
	if err != nil {
		return err
	}
	state.parkBrake = set
	return nil
}

// Uncouple releases the hitch. A positive slope requires the trailer park
// brake to be set first.
func (h *AxleLoadHitch) Uncouple(trailerID string, slopeDegrees int) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	state, err := h.trailer(trailerID)
	if err != nil {
		return err
	}
	if !state.locked {
		return ErrHitchBusy
	}
	if slopeDegrees > 0 && !state.parkBrake {
		return ErrParkUnset
	}

	state.locked = false
	state.aligned = false
	state.heightDiff = 0
	return nil
}

// AxleLoads reports the front and rear axle load produced by the cargo the
// trailer carries right now.
func (h *AxleLoadHitch) AxleLoads(trailerID string) (front int, rear int, err error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	state, err := h.trailer(trailerID)
	if err != nil {
		return 0, 0, err
	}
	return state.axleFront, state.axleRear, nil
}

// Stats summarizes the registry and the most recent lock.
func (h *AxleLoadHitch) Stats() Stats {
	h.mu.RLock()
	defer h.mu.RUnlock()

	stats := Stats{
		Tractors:       len(h.tractors),
		Trailers:       len(h.trailers),
		LastHitchFront: h.lastHitchFront,
		LastHitchRear:  h.lastHitchRear,
		LastHitchTotal: h.lastHitchTotal,
	}
	for _, state := range h.trailers {
		stats.CargoWeight += state.cargoWeight
		if state.locked {
			stats.Hitched++
		}
		if state.parkBrake {
			stats.Parked++
		}
	}
	return stats
}

// Snapshot serializes the axle loads, alignment record, hitch state and park
// flag of every registered trailer.
func (h *AxleLoadHitch) Snapshot() ([]byte, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	snapshot := snapshotData{
		Version:        SnapshotVersion,
		MaxAxleLoad:    h.maxAxleLoad,
		AlignTolerance: h.alignTolerance,
		Tractors:       make(map[string]Tractor, len(h.tractors)),
		Trailers:       make(map[string]snapshotTrailer, len(h.trailers)),
		LastHitchFront: h.lastHitchFront,
		LastHitchRear:  h.lastHitchRear,
		LastHitchTotal: h.lastHitchTotal,
	}
	for id, tractor := range h.tractors {
		snapshot.Tractors[id] = tractor
	}
	for id, state := range h.trailers {
		snapshot.Trailers[id] = snapshotTrailer{
			ID:          state.ID,
			FrontBase:   state.frontBase,
			RearBase:    state.rearBase,
			CargoWeight: state.cargoWeight,
			CargoOffset: state.cargoOffset,
			AxleFront:   state.axleFront,
			AxleRear:    state.axleRear,
			HeightDiff:  state.heightDiff,
			Aligned:     state.aligned,
			Locked:      state.locked,
			ParkBrake:   state.parkBrake,
		}
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrSnapshotInvalid
	}
	return data, nil
}

// Restore replaces the live state with the snapshot content. Invalid data is
// rejected without touching the live state.
func (h *AxleLoadHitch) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrSnapshotInvalid
	}
	if snapshot.Version != SnapshotVersion {
		return ErrSnapshotInvalid
	}
	if snapshot.LastHitchFront < 0 ||
		snapshot.LastHitchRear < 0 ||
		snapshot.LastHitchTotal < 0 ||
		snapshot.LastHitchFront+snapshot.LastHitchRear != snapshot.LastHitchTotal {
		return ErrSnapshotInvalid
	}

	tractors := make(map[string]Tractor, len(snapshot.Tractors))
	for id, tractor := range snapshot.Tractors {
		if tractor.ID != id || tractor.FrontBase <= 0 || tractor.RearBase <= 0 {
			return ErrSnapshotInvalid
		}
		tractors[id] = tractor
	}

	trailers := make(map[string]*trailerState, len(snapshot.Trailers))
	for id, saved := range snapshot.Trailers {
		if saved.ID != id || saved.FrontBase <= 0 || saved.RearBase <= 0 {
			return ErrSnapshotInvalid
		}
		if saved.CargoWeight < 0 ||
			saved.CargoOffset < -saved.FrontBase ||
			saved.CargoOffset > saved.RearBase {
			return ErrSnapshotInvalid
		}

		expectedFront, expectedRear := splitAxleLoad(
			saved.FrontBase,
			saved.RearBase,
			saved.CargoWeight,
			saved.CargoOffset,
		)
		if saved.AxleFront != expectedFront ||
			saved.AxleRear != expectedRear ||
			saved.AxleFront < 0 ||
			saved.AxleRear < 0 ||
			saved.AxleFront+saved.AxleRear != saved.CargoWeight {
			return ErrSnapshotInvalid
		}
		if saved.Locked && !saved.Aligned {
			return ErrSnapshotInvalid
		}

		trailers[id] = &trailerState{
			ID:          saved.ID,
			frontBase:   saved.FrontBase,
			rearBase:    saved.RearBase,
			cargoWeight: saved.CargoWeight,
			cargoOffset: saved.CargoOffset,
			axleFront:   saved.AxleFront,
			axleRear:    saved.AxleRear,
			heightDiff:  saved.HeightDiff,
			aligned:     saved.Aligned,
			locked:      saved.Locked,
			parkBrake:   saved.ParkBrake,
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.maxAxleLoad = snapshot.MaxAxleLoad
	h.alignTolerance = snapshot.AlignTolerance
	h.tractors = tractors
	h.trailers = trailers
	h.lastHitchFront = snapshot.LastHitchFront
	h.lastHitchRear = snapshot.LastHitchRear
	h.lastHitchTotal = snapshot.LastHitchTotal
	return nil
}

func (h *AxleLoadHitch) trailer(id string) (*trailerState, error) {
	state, ok := h.trailers[id]
	if !ok {
		return nil, ErrTrailerUnknown
	}
	return state, nil
}

func splitAxleLoad(frontBase int, rearBase int, weight int, offset int) (front int, rear int) {
	span := frontBase + rearBase
	front = weight * (rearBase - offset) / span
	rear = weight - front
	return front, rear
}

func exceedsTolerance(heightDiff int, tolerance int) bool {
	diff := int64(heightDiff)
	if diff < 0 {
		diff = -diff
	}
	return diff > int64(tolerance)
}
