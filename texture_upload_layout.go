package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	ErrUnknownFormat    = errors.New("texture format is not registered")
	ErrInvalidSize      = errors.New("invalid texture size")
	ErrRowPitchTooSmall = errors.New("row pitch is smaller than row bytes")
	ErrMisalignedOffset = errors.New("buffer offset is not aligned for the format")
	ErrSizeOverflow     = errors.New("upload layout size exceeds the 64-bit limit")
	ErrInvalidSnapshot  = errors.New("invalid layout snapshot")
)

// TextureFormat describes the buffer requirements registered for one format.
type TextureFormat struct {
	Name          string
	BytesPerPixel int
	RowAlign      int
}

// UploadPlan is the computed buffer layout of one texture upload.
type UploadPlan struct {
	Format        string
	Width         int
	Height        int
	BytesPerPixel int
	RowBytes      int
	RowPitch      int
	BufferOffset  int
	RowAlign      int
}

// UploadStats summarizes registered formats and layout decisions.
type UploadStats struct {
	Formats       int
	Plans         int
	Rejected      int
	PlansByFormat map[string]int
	Rejections    map[string]int
}

// TextureUploadLayout keeps registered formats and computes upload layouts.
type TextureUploadLayout struct {
	formats map[string]TextureFormat
	stats   UploadStats
}

// NewTextureUploadLayout returns an empty upload layout registry.
func NewTextureUploadLayout() *TextureUploadLayout {
	return &TextureUploadLayout{}
}

// RegisterFormat registers the per-pixel bytes and row alignment of a format.
func (l *TextureUploadLayout) RegisterFormat(name string, bytesPerPixel, rowAlign int) error {
	return errNotImplemented
}

// Plan computes the upload layout for one format and size.
func (l *TextureUploadLayout) Plan(format string, width, height, bufferOffset, rowPitch int) (UploadPlan, error) {
	return UploadPlan{}, errNotImplemented
}

// RowOffsets returns the buffer offset of every row in the plan.
func (l *TextureUploadLayout) RowOffsets(plan UploadPlan) ([]int, error) {
	return nil, errNotImplemented
}

// RequiredBytes returns the total buffer bytes needed by the plan.
func (l *TextureUploadLayout) RequiredBytes(plan UploadPlan) (int, error) {
	return 0, errNotImplemented
}

// LastRowEnd returns the end position of the last row in the plan.
func (l *TextureUploadLayout) LastRowEnd(plan UploadPlan) (int, error) {
	return 0, errNotImplemented
}

// PaddingBytes returns the inter-row padding byte count of the plan.
func (l *TextureUploadLayout) PaddingBytes(plan UploadPlan) (int, error) {
	return 0, errNotImplemented
}

// Validate checks the plan without changing any state.
func (l *TextureUploadLayout) Validate(plan UploadPlan) error {
	return errNotImplemented
}

// Stats returns a summary of registered formats and layout decisions.
func (l *TextureUploadLayout) Stats() UploadStats {
	return UploadStats{}
}

// Snapshot serializes the registered formats and layout summary.
func (l *TextureUploadLayout) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registered formats and layout summary from a snapshot.
func (l *TextureUploadLayout) Restore(data []byte) error {
	return errNotImplemented
}
