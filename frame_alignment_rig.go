package task

import "errors"

// errNotImplemented is returned by every operation whose behaviour is still
// missing from this package.
var errNotImplemented = errors.New("not implemented")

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
)

// FrameSkew is the geometry a collision leaves on a frame: the angle between
// the front and rear axle centrelines plus the diagonal difference.
type FrameSkew struct {
	Angle    float64
	Diagonal float64
}

// Offset composes the two readings of the skew into one offset.
func (s FrameSkew) Offset() float64 {
	return 0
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

// FrameAlignmentRig owns the frame skew, the alignment jig and the residual
// offset of one vehicle.
type FrameAlignmentRig struct {
}

// NewFrameAlignmentRig creates a rig whose jig is not mounted and whose frame
// carries no offset.
func NewFrameAlignmentRig() *FrameAlignmentRig {
	return &FrameAlignmentRig{}
}

// MountJig installs the alignment jig on the frame.
func (r *FrameAlignmentRig) MountJig() error {
	return errNotImplemented
}

// DismountJig removes the alignment jig from the frame.
func (r *FrameAlignmentRig) DismountJig() error {
	return errNotImplemented
}

// SetSkew writes the axle angle and the diagonal difference of the frame.
func (r *FrameAlignmentRig) SetSkew(angle, diagonal float64) error {
	return errNotImplemented
}

// SetStructuralDamage writes the permanent structural damage of the frame.
func (r *FrameAlignmentRig) SetStructuralDamage(damage float64) error {
	return errNotImplemented
}

// Measure reads the current offset through the mounted jig.
func (r *FrameAlignmentRig) Measure() (float64, error) {
	return 0, errNotImplemented
}

// Align calibrates the frame and returns the residual offset left behind.
func (r *FrameAlignmentRig) Align() error {
	return errNotImplemented
}

// Residual reports the residual offset of the frame.
func (r *FrameAlignmentRig) Residual() float64 {
	return 0
}

// DriftFactor reports how strongly the vehicle drifts for the current offset.
func (r *FrameAlignmentRig) DriftFactor() float64 {
	return 0
}

// WearRate reports the tyre wear rate implied by the current drift.
func (r *FrameAlignmentRig) WearRate() float64 {
	return 0
}

// Snapshot serializes the jig state, the skew, the residual and the counters.
func (r *FrameAlignmentRig) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the rig state with the snapshot content.
func (r *FrameAlignmentRig) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the rig readings computed from the current state.
func (r *FrameAlignmentRig) Stats() RigStats {
	return RigStats{}
}
