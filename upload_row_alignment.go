package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidAlignment reports an alignment that is not a positive power
	// of two.
	ErrInvalidAlignment = errors.New("alignment must be a positive power of two")
	// ErrDeviceLimit reports an alignment above the largest value the device
	// can honor.
	ErrDeviceLimit = errors.New("alignment exceeds the device alignment limit")
	// ErrRowPitchTooSmall reports a row pitch that cannot hold one aligned
	// row of pixels.
	ErrRowPitchTooSmall = errors.New("row pitch does not satisfy the row alignment")
	// ErrOffsetMisaligned reports a negative buffer offset or a layout whose
	// first row does not start on the aligned offset.
	ErrOffsetMisaligned = errors.New("buffer offset is negative or not aligned")
	// ErrSizeOverflow reports an aligned layout that does not fit inside the
	// device buffer ceiling.
	ErrSizeOverflow = errors.New("aligned layout exceeds the buffer ceiling")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid alignment snapshot")
	// ErrInvalidSize reports a non-positive width, height or pixel size.
	ErrInvalidSize = errors.New("width, height and bytes per pixel must be positive")
)

// Device and buffer limits shared by every upload layout.
const (
	// MaxDeviceAlignment is the largest row or offset alignment the device
	// accepts.
	MaxDeviceAlignment = 1 << 12
	// MaxBufferBytes is the largest upload buffer the device exposes.
	MaxBufferBytes = 1 << 31
	// SnapshotVersion identifies the snapshot layout accepted by Restore.
	SnapshotVersion = 1
)

// Plan is the aligned buffer layout of one texture upload.
type Plan struct {
	Width         int
	Height        int
	BytesPerPixel int
	RowBytes      int
	RowAlign      int
	OffsetAlign   int
	RowPitch      int
	RowPadding    int
	TotalPadding  int
	BufferOffset  int
	FirstRowStart int
	TotalBytes    int
	LastRowEnd    int
}

// Stats summarizes the current device limits and the layout decisions of one
// UploadRowAlignment.
type Stats struct {
	RowAlign    int
	OffsetAlign int
	Plans       int
	Rejected    int
	Rejections  map[string]int
}

// UploadRowAlignment computes aligned row pitches, aligned offsets and whole
// upload layouts for one pair of device alignment limits.
type UploadRowAlignment struct {
	mu          sync.RWMutex
	rowAlign    int
	offsetAlign int
	counters    counters
}

type counters struct {
	plans      int
	rejected   int
	rejections map[string]int
}

// NewUploadRowAlignment creates a layout calculator for the given row and
// offset alignment limits.
func NewUploadRowAlignment(rowAlign, offsetAlign int) (*UploadRowAlignment, error) {
	return &UploadRowAlignment{rowAlign: rowAlign, offsetAlign: offsetAlign}, nil
}

// SetDeviceLimits replaces both alignment limits.
func (u *UploadRowAlignment) SetDeviceLimits(rowAlign, offsetAlign int) error {
	return errNotImplemented
}

// AlignRowPitch rounds a row byte count up to the row alignment.
func (u *UploadRowAlignment) AlignRowPitch(rowBytes int) (int, error) {
	return 0, errNotImplemented
}

// AlignOffset rounds a buffer offset up to the offset alignment.
func (u *UploadRowAlignment) AlignOffset(offset int) (int, error) {
	return 0, errNotImplemented
}

// Plan computes the aligned layout of one upload.
func (u *UploadRowAlignment) Plan(width, height, bytesPerPixel, bufferOffset, rowPitch int) (Plan, error) {
	return Plan{}, errNotImplemented
}

// PaddedBytes reports the padding bytes included in a plan.
func (u *UploadRowAlignment) PaddedBytes(plan Plan) (int, error) {
	return 0, errNotImplemented
}

// Validate checks a plan against the alignment limits recorded in it.
func (u *UploadRowAlignment) Validate(plan Plan) error {
	return errNotImplemented
}

// Explain renders a stable, human readable description of a plan.
func (u *UploadRowAlignment) Explain(plan Plan) string {
	return ""
}

// Stats summarizes the current limits and the recorded layout decisions.
func (u *UploadRowAlignment) Stats() Stats {
	return Stats{}
}

// Snapshot serializes the limits and the statistics.
func (u *UploadRowAlignment) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the limits and the statistics from a snapshot.
func (u *UploadRowAlignment) Restore(data []byte) error {
	return errNotImplemented
}
