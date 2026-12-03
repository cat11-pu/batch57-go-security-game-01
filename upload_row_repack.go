package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidPlan reports a plan with a non-positive row count or a
	// negative offset.
	ErrInvalidPlan = errors.New("invalid repack plan")
	// ErrRowBytesZero reports a plan whose effective row width is not positive.
	ErrRowBytesZero = errors.New("row bytes must be positive")
	// ErrRowPitchTooSmall reports a row pitch smaller than the effective row
	// width.
	ErrRowPitchTooSmall = errors.New("row pitch is smaller than row bytes")
	// ErrBufferTooSmall reports a source or target buffer that cannot hold the
	// last row described by the plan.
	ErrBufferTooSmall = errors.New("buffer too small for the plan")
	// ErrOverlapAmbiguous reports a plan whose source and target ranges
	// overlap without a determinable copy direction.
	ErrOverlapAmbiguous = errors.New("overlap has no determinable direction")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid repack snapshot")
)

// Direction is the row order used by one repack: forward runs from the first
// row to the last, backward runs from the last row to the first.
type Direction string

const (
	DirectionNone     Direction = "none"
	DirectionForward  Direction = "forward"
	DirectionBackward Direction = "backward"
)

// RepackPlan describes one row-wise copy from a source pitch to a target
// pitch.
type RepackPlan struct {
	SrcOffset int
	SrcPitch  int
	DstOffset int
	DstPitch  int
	RowBytes  int
	Rows      int
}

// RowSpan is the source and target position of one row.
type RowSpan struct {
	Row       int
	SrcOffset int
	DstOffset int
	Bytes     int
}

// RepackStats summarizes the plans recorded and the rows copied by one
// repacker.
type RepackStats struct {
	Plans       int
	Repacks     int
	Rows        int
	BytesCopied int
	Overlaps    int
}

// UploadRowRepack repacks rows between buffers whose row pitches differ.
type UploadRowRepack struct{}

// NewUploadRowRepack creates an empty row repacker.
func NewUploadRowRepack() *UploadRowRepack { return &UploadRowRepack{} }

// Plan checks the row geometry and records the plan for later statistics.
func (u *UploadRowRepack) Plan(srcOffset, srcPitch, dstOffset, dstPitch, rowBytes, rows int) (RepackPlan, error) {
	return RepackPlan{}, errNotImplemented
}

// Overlaps reports whether the source and target ranges of the plan intersect.
func (u *UploadRowRepack) Overlaps(plan RepackPlan) bool {
	return false
}

// Direction reports the row order that a repack of the plan follows.
func (u *UploadRowRepack) Direction(plan RepackPlan) Direction {
	return DirectionNone
}

// Validate reports whether the plan can be executed.
func (u *UploadRowRepack) Validate(plan RepackPlan) error {
	return errNotImplemented
}

// Repack copies the effective row bytes of src into dst row by row.
func (u *UploadRowRepack) Repack(src, dst []byte, plan RepackPlan) error {
	return errNotImplemented
}

// RowMap reports the source and target position of every row in ascending row
// order.
func (u *UploadRowRepack) RowMap(plan RepackPlan) []RowSpan {
	return nil
}

// Bytes reports how many effective row bytes one execution copies.
func (u *UploadRowRepack) Bytes(plan RepackPlan) int {
	return 0
}

// Stats summarizes the plans recorded and the rows copied so far.
func (u *UploadRowRepack) Stats() RepackStats {
	return RepackStats{}
}

// Snapshot serializes the recorded plans, their directions and the counters.
func (u *UploadRowRepack) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the recorded plans, directions and counters.
func (u *UploadRowRepack) Restore(data []byte) error {
	return errNotImplemented
}
