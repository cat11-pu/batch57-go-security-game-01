package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrUnknownBuffer reports a plan that names a buffer which is not
	// registered in the bounds table.
	ErrUnknownBuffer = errors.New("upload buffer is not registered")
	// ErrInvalidSize reports a non-positive width, height or pixel size, or a
	// negative buffer offset.
	ErrInvalidSize = errors.New("width, height, bytes per pixel or offset is invalid")
	// ErrRowPitchTooSmall reports a row pitch that cannot hold one complete
	// row of pixels.
	ErrRowPitchTooSmall = errors.New("row pitch is smaller than the row bytes")
	// ErrBufferTooSmall reports a buffer that ends before the last row does.
	ErrBufferTooSmall = errors.New("upload buffer is smaller than the last row end")
	// ErrMisalignedOffset reports a buffer offset that is not a whole number
	// of rows from the buffer start.
	ErrMisalignedOffset = errors.New("buffer offset is not a multiple of the row bytes")
	// ErrSizeOverflow reports a calculation that does not fit in 64 bits.
	ErrSizeOverflow = errors.New("upload layout exceeds the 64-bit range")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid upload buffer snapshot")
)

// UploadPlan is the computed geometry of one texture upload. BufferID is the
// buffer the plan was made against; the remaining fields describe the rows.
type UploadPlan struct {
	BufferID      string
	Width         int
	Height        int
	BytesPerPixel int
	RowBytes      int64
	RowPitch      int64
	BufferOffset  int64
	FinalRowEnd   int64
	RequiredBytes int64
}

// BoundsStats summarizes the registered buffers and boundary decisions of one
// UploadBufferBounds.
type BoundsStats struct {
	Buffers  int
	Plans    int
	Accepted int
	Rejected int
}

// UploadBufferBounds registers upload buffer lengths and checks whether a
// planned upload fits inside the buffer it targets.
type UploadBufferBounds struct {
}

// NewUploadBufferBounds returns an empty bounds table.
func NewUploadBufferBounds() *UploadBufferBounds {
	return &UploadBufferBounds{}
}

// SetBuffer registers the byte length of one upload buffer. Registering the
// same number again replaces the length; the most recently registered buffer
// is the one later plans are made against.
func (u *UploadBufferBounds) SetBuffer(id string, length int64) error {
	return errNotImplemented
}

// Plan computes the upload geometry without touching any registered buffer.
func (u *UploadBufferBounds) Plan(width, height, bytesPerPixel int, bufferOffset, rowPitch int64) (UploadPlan, error) {
	return UploadPlan{}, errNotImplemented
}

// FinalRowEnd returns the buffer position just past the end of the last row.
func (u *UploadBufferBounds) FinalRowEnd(plan UploadPlan) (int64, error) {
	return 0, errNotImplemented
}

// RequiredBytes returns the number of bytes counted from the buffer start to
// the end of the last row, including the gaps between rows.
func (u *UploadBufferBounds) RequiredBytes(plan UploadPlan) (int64, error) {
	return 0, errNotImplemented
}

// Shortfall returns how many bytes the registered buffer lacks for the plan,
// or zero when the buffer is large enough.
func (u *UploadBufferBounds) Shortfall(plan UploadPlan) (int64, error) {
	return 0, errNotImplemented
}

// Validate reports whether the plan fits the buffer it targets.
func (u *UploadBufferBounds) Validate(plan UploadPlan) error {
	return errNotImplemented
}

// Fits reports whether the plan fits its buffer; it agrees with Validate.
func (u *UploadBufferBounds) Fits(plan UploadPlan) bool {
	return false
}

// Stats summarizes the buffer table and boundary decisions.
func (u *UploadBufferBounds) Stats() BoundsStats {
	return BoundsStats{}
}

// Snapshot serializes the registered buffer ids and lengths.
func (u *UploadBufferBounds) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the buffer table from a snapshot. Invalid data is rejected
// without changing the current table.
func (u *UploadBufferBounds) Restore(data []byte) error {
	return errNotImplemented
}
