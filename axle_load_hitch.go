package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
}

// NewAxleLoadHitch creates a hitch board with an axle load ceiling and a
// height difference tolerance, both in the same units as the load bases and
// the cargo weight.
func NewAxleLoadHitch(maxAxleLoad int, alignTolerance int) *AxleLoadHitch {
	return &AxleLoadHitch{maxAxleLoad: maxAxleLoad, alignTolerance: alignTolerance}
}

// RegisterTractor records the axle bases of one towing unit. Non-positive
// bases are rejected and leave the registry untouched.
func (h *AxleLoadHitch) RegisterTractor(id string, frontBase int, rearBase int) error {
	return errNotImplemented
}

// RegisterTrailer records the axle bases of one trailer. Non-positive bases
// are rejected and leave the registry untouched.
func (h *AxleLoadHitch) RegisterTrailer(id string, frontBase int, rearBase int) error {
	return errNotImplemented
}

// LoadCargo places a cargo weight at a longitudinal offset measured from the
// middle of the wheelbase, positive towards the rear axle.
func (h *AxleLoadHitch) LoadCargo(trailerID string, weight int, offset int) error {
	return errNotImplemented
}

// ShiftCargo moves the cargo already on the trailer to a new offset without
// changing its weight.
func (h *AxleLoadHitch) ShiftCargo(trailerID string, offset int) error {
	return errNotImplemented
}

// AlignHitch records the height difference seen during the current alignment
// attempt. It does not change the hitch state.
func (h *AxleLoadHitch) AlignHitch(trailerID string, heightDiff int) error {
	return errNotImplemented
}

// LockHitch locks the trailer to its tractor when the alignment and the axle
// load both fit.
func (h *AxleLoadHitch) LockHitch(trailerID string) error {
	return errNotImplemented
}

// SetParkBrake sets or releases the trailer park brake. Setting the same value
// twice is harmless.
func (h *AxleLoadHitch) SetParkBrake(trailerID string, set bool) error {
	return errNotImplemented
}

// Uncouple releases the hitch. A positive slope requires the trailer park
// brake to be set first.
func (h *AxleLoadHitch) Uncouple(trailerID string, slopeDegrees int) error {
	return errNotImplemented
}

// AxleLoads reports the front and rear axle load produced by the cargo the
// trailer carries right now.
func (h *AxleLoadHitch) AxleLoads(trailerID string) (front int, rear int, err error) {
	return 0, 0, errNotImplemented
}

// Stats summarizes the registry and the most recent lock.
func (h *AxleLoadHitch) Stats() Stats {
	return Stats{}
}

// Snapshot serializes the axle loads, alignment record, hitch state and park
// flag of every registered trailer.
func (h *AxleLoadHitch) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the live state with the snapshot content. Invalid data is
// rejected without touching the live state.
func (h *AxleLoadHitch) Restore(data []byte) error {
	return errNotImplemented
}
