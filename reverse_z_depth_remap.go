package task

import "errors"

// errNotImplemented is returned by the entry points that still need their
// behaviour supplied.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidBitDepth reports a bit depth other than 16, 24 or 32.
	ErrInvalidBitDepth = errors.New("depth bit depth must be 16, 24 or 32")
	// ErrInvalidConvention reports a depth convention other than reversed and
	// normal.
	ErrInvalidConvention = errors.New("unknown depth convention")
	// ErrNonFinite marks a non-finite depth value. Remap entries pin such
	// values to the far plane of the target convention and count them, so the
	// error stays a caller-facing sentinel.
	ErrNonFinite = errors.New("non-finite depth value")
	// ErrDirtyWord reports a 32-bit word whose high eight bits are not part of
	// the 24-bit depth payload.
	ErrDirtyWord = errors.New("depth word carries dirty high bits")
	// ErrBufferEmpty reports an empty depth buffer.
	ErrBufferEmpty = errors.New("depth buffer is empty")
	// ErrSnapshotBitDepth reports a snapshot taken at another bit depth.
	ErrSnapshotBitDepth = errors.New("snapshot bit depth does not match")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid depth remap snapshot")
)

// Convention is the depth value convention used by a render pass.
type Convention string

const (
	// ConventionReversed keeps the far plane at one and the near plane at
	// zero.
	ConventionReversed Convention = "reversed"
	// ConventionNormal keeps the far plane at zero and the near plane at one.
	ConventionNormal Convention = "normal"
)

// RemapStats summarizes the values handled by one remapper. Non-finite values
// are counted per category and kept apart from the normally processed values.
type RemapStats struct {
	BitDepth    int    `json:"bit_depth"`
	Remaps      int    `json:"remaps"`
	Batches     int    `json:"batches"`
	Elements    int    `json:"elements"`
	Processed   int    `json:"processed"`
	Clamped     int    `json:"clamped"`
	NaN         int    `json:"nan"`
	PositiveInf int    `json:"positive_inf"`
	NegativeInf int    `json:"negative_inf"`
	Dirty       int    `json:"dirty"`
	Rejected    int    `json:"rejected"`
	LastError   string `json:"last_error"`
}

// ReverseZDepthRemap converts depth values between the reversed and normal
// conventions, quantizes them to one fixed bit depth and keeps counters for
// snapshots.
type ReverseZDepthRemap struct {
	bits int
	grid float64
}

// NewReverseZDepthRemap creates a remapper fixed to the given bit depth.
func NewReverseZDepthRemap(bits int) (*ReverseZDepthRemap, error) {
	return nil, errNotImplemented
}

// ToReversed converts a normal depth value to the reversed convention.
func (m *ReverseZDepthRemap) ToReversed(value float64) (float64, error) {
	return 0, errNotImplemented
}

// FromReversed converts a reversed depth value to the normal convention.
func (m *ReverseZDepthRemap) FromReversed(value float64) (float64, error) {
	return 0, errNotImplemented
}

// ZeroOneToMinusOne converts a zero-to-one depth value to minus-one-to-one.
func (m *ReverseZDepthRemap) ZeroOneToMinusOne(value float64) (float64, error) {
	return 0, errNotImplemented
}

// MinusOneToZeroOne converts a minus-one-to-one depth value to zero-to-one.
func (m *ReverseZDepthRemap) MinusOneToZeroOne(value float64) (float64, error) {
	return 0, errNotImplemented
}

// Remap converts one depth value between the two conventions.
func (m *ReverseZDepthRemap) Remap(value float64, from, to Convention) (float64, error) {
	return 0, errNotImplemented
}

// RemapBuffer converts a whole depth buffer without modifying it.
func (m *ReverseZDepthRemap) RemapBuffer(values []float64, from, to Convention) ([]float64, error) {
	return nil, errNotImplemented
}

// Quantize rounds one depth value to the nearest grid point of the fixed bit
// depth and keeps the result inside zero to one.
func (m *ReverseZDepthRemap) Quantize(value float64) float64 {
	return 0
}

// EndpointCheck verifies that the four endpoint mappings are exact and lists
// every deviation it finds.
func (m *ReverseZDepthRemap) EndpointCheck() (bool, error) {
	return false, errNotImplemented
}

// QuantizeWord decodes one 24-bit depth word carried in a 32-bit word.
func (m *ReverseZDepthRemap) QuantizeWord(word uint32) (float64, error) {
	return 0, errNotImplemented
}

// QuantizeWordBuffer decodes a buffer of 24-bit depth words carried in 32-bit
// words, rejecting the whole buffer when any word is dirty.
func (m *ReverseZDepthRemap) QuantizeWordBuffer(words []uint32) ([]float64, error) {
	return nil, errNotImplemented
}

// Snapshot serializes the bit depth, the counters and the last error.
func (m *ReverseZDepthRemap) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the counters and the last error with the snapshot content.
func (m *ReverseZDepthRemap) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the counters gathered by the remapper.
func (m *ReverseZDepthRemap) Stats() RemapStats {
	return RemapStats{}
}
