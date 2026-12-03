package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

var (
	// ErrJigMissing reports that the alignment jig is not mounted, or that a
	// calibration was requested before the frame was measured.
	ErrJigMissing = errors.New("FAR_JIG_MISSING: the alignment jig is not mounted")
	// ErrAlreadyMounted reports a second mount of the alignment jig.
	ErrAlreadyMounted = errors.New("FAR_ALREADY_MOUNTED: the alignment jig is already mounted")
	// ErrSkewInvalid reports a skew input that is not finite and non-negative.
	ErrSkewInvalid = errors.New("FAR_SKEW_INVALID: skew input is not a finite non-negative number")
	// ErrResidualFloor reports a calibration that cannot lower the residual any
	// further because it already sits on its floor.
	ErrResidualFloor = errors.New("FAR_RESIDUAL_FLOOR: the residual offset already sits on its floor")
	// ErrStructuralDamage reports an attempt to calibrate the residual below the
	// floor kept by permanent structural damage.
	ErrStructuralDamage = errors.New("FAR_STRUCTURAL_DAMAGE: structural damage keeps the residual above its floor")
)

// Fixed bounds of the rig.
const (
	// ResidualFloor is the lowest residual offset a healthy frame can reach.
	ResidualFloor = 0.2
	// DriftThreshold is the offset above which a vehicle starts to drift.
	DriftThreshold = 1.0

	// snapshotVersion marks the serialized state format produced by this package.
	snapshotVersion = 1
)

// FrameSkew is the geometry a collision leaves on a frame: the angle between
// the front and rear axle centrelines plus the diagonal difference.
type FrameSkew struct {
	Angle    float64
	Diagonal float64
}

// Offset composes the two readings of the skew into one offset.
func (s FrameSkew) Offset() float64 {
	return math.Abs(s.Angle) + math.Abs(s.Diagonal)
}

// RigStats summarizes the readings of one rig at the moment of the call.
type RigStats struct {
	JigMounted   bool
	Measurements int
	Alignments   int
	Residual     float64
	DriftFactor  float64
	WearRate     float64
}

// snapshotPayload is the portable representation of every piece of rig state
// that Snapshot persists and Restore reloads.
type snapshotPayload struct {
	Version      int     `json:"version"`
	JigMounted   bool    `json:"jig_mounted"`
	Angle        float64 `json:"angle"`
	Diagonal     float64 `json:"diagonal"`
	Residual     float64 `json:"residual"`
	Measurements int     `json:"measurements"`
	Alignments   int     `json:"alignments"`
	Damage       float64 `json:"damage"`
}

// FrameAlignmentRig owns the frame skew, the alignment jig and the residual
// offset of one vehicle. Every field is guarded by mu so that a concurrent
// reader can only observe a complete pre- or post-calibration state.
type FrameAlignmentRig struct {
	mu sync.Mutex

	mounted      bool
	angle        float64
	diagonal     float64
	residual     float64
	damage       float64
	measurements int
	alignments   int
}

// NewFrameAlignmentRig creates a rig whose jig is not mounted and whose frame
// carries no offset.
func NewFrameAlignmentRig() *FrameAlignmentRig {
	return &FrameAlignmentRig{}
}

// finiteNonNegative reports whether v is a determinate, usable non-negative
// reading: neither NaN nor an infinity and not negative.
func finiteNonNegative(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

// composeOffset builds the synthesized offset as the sum of the absolute
// axle-angle deviation and the absolute diagonal difference.
func composeOffset(angle, diagonal float64) float64 {
	return math.Abs(angle) + math.Abs(diagonal)
}

// floorLocked returns the lowest residual the rig is allowed to keep after a
// calibration. Permanent structural damage raises the floor to the larger of
// the damage value and the healthy ResidualFloor. The caller must hold mu.
func (r *FrameAlignmentRig) floorLocked() float64 {
	if r.damage > ResidualFloor {
		return r.damage
	}
	return ResidualFloor
}

// driftForOffset maps a current offset to the deterministic drift factor:
// exactly DriftThreshold and below means no drift (1.0); above it the factor
// is the offset divided by the threshold.
func driftForOffset(offset float64) float64 {
	if offset <= DriftThreshold {
		return 1.0
	}
	return offset / DriftThreshold
}

// MountJig installs the alignment jig on the frame.
func (r *FrameAlignmentRig) MountJig() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mounted {
		return ErrAlreadyMounted
	}
	r.mounted = true
	return nil
}

// DismountJig removes the alignment jig from the frame.
func (r *FrameAlignmentRig) DismountJig() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.mounted {
		return ErrJigMissing
	}
	r.mounted = false
	return nil
}

// SetSkew writes the axle angle and the diagonal difference of the frame.
// Invalid inputs are rejected before any state is touched, so a rejected
// write leaves the previously written offset intact. A successful write makes
// the synthesized offset the rig's current offset (the residual baseline).
func (r *FrameAlignmentRig) SetSkew(angle, diagonal float64) error {
	if !finiteNonNegative(angle) || !finiteNonNegative(diagonal) {
		return ErrSkewInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.angle = angle
	r.diagonal = diagonal
	r.residual = composeOffset(angle, diagonal)
	return nil
}

// SetStructuralDamage writes the permanent structural damage of the frame.
// The damage later raises the calibration residual floor and can never be
// cleared by Align.
func (r *FrameAlignmentRig) SetStructuralDamage(damage float64) error {
	if !finiteNonNegative(damage) {
		return ErrSkewInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.damage = damage
	return nil
}

// Measure reads the current offset through the mounted jig. Repeated reads
// return the same deterministic value; after a calibration the reading is the
// new residual rather than the original skew composition.
func (r *FrameAlignmentRig) Measure() (float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.mounted {
		return 0, ErrJigMissing
	}
	r.measurements++
	return r.residual, nil
}

// Align calibrates the frame once. It requires the jig to be mounted and at
// least one accepted measurement. Each successful calibration halves the
// current residual; if the halved value would fall below the active floor the
// residual is pinned to that floor. Calibration at the floor is rejected with
// the floor-specific sentinel and does not advance the alignment counter.
func (r *FrameAlignmentRig) Align() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.mounted || r.measurements == 0 {
		return ErrJigMissing
	}

	floor := r.floorLocked()
	if r.residual <= floor {
		if floor > ResidualFloor {
			return ErrStructuralDamage
		}
		return ErrResidualFloor
	}

	halved := r.residual / 2
	if halved < floor {
		r.residual = floor
	} else {
		r.residual = halved
	}
	r.alignments++
	return nil
}

// Residual reports the residual offset of the frame.
func (r *FrameAlignmentRig) Residual() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.residual
}

// DriftFactor reports how strongly the vehicle drifts for the current offset,
// computed live from the current state without caching.
func (r *FrameAlignmentRig) DriftFactor() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return driftForOffset(r.residual)
}

// WearRate reports the tyre wear rate implied by the current drift; it is the
// square of the drift factor and is therefore monotone non-decreasing in the
// offset excess.
func (r *FrameAlignmentRig) WearRate() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	drift := driftForOffset(r.residual)
	return drift * drift
}

// Snapshot serializes the jig state, the skew, the residual, the counters and
// the structural damage into a self-contained JSON payload.
func (r *FrameAlignmentRig) Snapshot() ([]byte, error) {
	r.mu.Lock()
	payload := snapshotPayload{
		Version:      snapshotVersion,
		JigMounted:   r.mounted,
		Angle:        r.angle,
		Diagonal:     r.diagonal,
		Residual:     r.residual,
		Measurements: r.measurements,
		Alignments:   r.alignments,
		Damage:       r.damage,
	}
	r.mu.Unlock()
	return json.Marshal(payload)
}

// Restore replaces the rig state with the snapshot content. The payload is
// fully parsed and validated before the rig is touched, so any corrupt or
// semantically invalid snapshot returns ErrSkewInvalid and leaves the current
// state unchanged.
func (r *FrameAlignmentRig) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrSkewInvalid
	}
	if payload.Version != snapshotVersion ||
		!finiteNonNegative(payload.Angle) ||
		!finiteNonNegative(payload.Diagonal) ||
		!finiteNonNegative(payload.Residual) ||
		!finiteNonNegative(payload.Damage) ||
		payload.Measurements < 0 ||
		payload.Alignments < 0 {
		return ErrSkewInvalid
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.mounted = payload.JigMounted
	r.angle = payload.Angle
	r.diagonal = payload.Diagonal
	r.residual = payload.Residual
	r.damage = payload.Damage
	r.measurements = payload.Measurements
	r.alignments = payload.Alignments
	return nil
}

// Stats summarizes the rig readings computed from the current state.
func (r *FrameAlignmentRig) Stats() RigStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	drift := driftForOffset(r.residual)
	return RigStats{
		JigMounted:   r.mounted,
		Measurements: r.measurements,
		Alignments:   r.alignments,
		Residual:     r.residual,
		DriftFactor:  drift,
		WearRate:     drift * drift,
	}
}
