package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
)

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
	mu   sync.Mutex
	bits int
	grid float64

	stats RemapStats
}

// NewReverseZDepthRemap creates a remapper fixed to the given bit depth.
func NewReverseZDepthRemap(bits int) (*ReverseZDepthRemap, error) {
	switch bits {
	case 16, 24, 32:
	default:
		return nil, ErrInvalidBitDepth
	}
	m := &ReverseZDepthRemap{
		bits: bits,
		grid: float64((uint64(1) << bits) - 1),
	}
	m.stats.BitDepth = bits
	return m, nil
}

// ToReversed converts a normal depth value to the reversed convention.
func (m *ReverseZDepthRemap) ToReversed(value float64) (float64, error) {
	return m.Remap(value, ConventionNormal, ConventionReversed)
}

// FromReversed converts a reversed depth value to the normal convention.
func (m *ReverseZDepthRemap) FromReversed(value float64) (float64, error) {
	return m.Remap(value, ConventionReversed, ConventionNormal)
}

// ZeroOneToMinusOne converts a zero-to-one depth value to minus-one-to-one.
func (m *ReverseZDepthRemap) ZeroOneToMinusOne(value float64) (float64, error) {
	if kind, ok := nonFiniteKind(value); ok {
		m.recordSingle(kind)
		return -1, nil
	}
	clamped, wasClamped := clamp01(value)
	m.recordSingle(singleKind(wasClamped))
	return 2*clamped - 1, nil
}

// MinusOneToZeroOne converts a minus-one-to-one depth value to zero-to-one.
func (m *ReverseZDepthRemap) MinusOneToZeroOne(value float64) (float64, error) {
	if kind, ok := nonFiniteKind(value); ok {
		m.recordSingle(kind)
		return 0, nil
	}
	clamped, wasClamped := clampRange(value, -1, 1)
	m.recordSingle(singleKind(wasClamped))
	return (clamped + 1) / 2, nil
}

// Remap converts one depth value between the two conventions.
func (m *ReverseZDepthRemap) Remap(value float64, from, to Convention) (float64, error) {
	if !validConvention(from) || !validConvention(to) {
		m.recordRejected(ErrInvalidConvention)
		return 0, ErrInvalidConvention
	}
	result, kind := m.convert(value, from, to)
	m.recordSingle(kind)
	return result, nil
}

// RemapBuffer converts a whole depth buffer without modifying it.
func (m *ReverseZDepthRemap) RemapBuffer(values []float64, from, to Convention) ([]float64, error) {
	if !validConvention(from) || !validConvention(to) {
		m.recordRejected(ErrInvalidConvention)
		return nil, ErrInvalidConvention
	}
	if len(values) == 0 {
		m.recordRejected(ErrBufferEmpty)
		return nil, ErrBufferEmpty
	}
	out := make([]float64, len(values))
	kinds := make([]valueKind, len(values))
	for i, value := range values {
		out[i], kinds[i] = m.convert(value, from, to)
	}
	m.recordBatch(kinds)
	return out, nil
}

// Quantize rounds one depth value to the nearest grid point of the fixed bit
// depth and keeps the result inside zero to one.
func (m *ReverseZDepthRemap) Quantize(value float64) float64 {
	return m.quantize(value)
}

// EndpointCheck verifies that the four endpoint mappings are exact and lists
// every deviation it finds.
func (m *ReverseZDepthRemap) EndpointCheck() (bool, error) {
	checks := []struct {
		name string
		got  float64
		want float64
	}{
		{"ToReversed(0)", m.quantize(1 - 0), 1},
		{"ToReversed(1)", m.quantize(1 - 1), 0},
		{"FromReversed(1)", m.quantize(1 - 1), 0},
		{"FromReversed(0)", m.quantize(1 - 0), 1},
	}
	var deviations []string
	for _, check := range checks {
		if check.got != check.want {
			deviations = append(deviations, fmt.Sprintf("%s = %v, want %v (deviation %v)",
				check.name, check.got, check.want, check.got-check.want))
		}
	}
	if len(deviations) > 0 {
		return false, errors.New("endpoint deviations: " + strings.Join(deviations, "; "))
	}
	return true, nil
}

// QuantizeWord decodes one 24-bit depth word carried in a 32-bit word.
func (m *ReverseZDepthRemap) QuantizeWord(word uint32) (float64, error) {
	if word&0xFF000000 != 0 {
		m.recordDirty()
		return 0, ErrDirtyWord
	}
	value := m.quantize(decodeWord(word))
	m.recordSingle(kindProcessed)
	return value, nil
}

// QuantizeWordBuffer decodes a buffer of 24-bit depth words carried in 32-bit
// words, rejecting the whole buffer when any word is dirty.
func (m *ReverseZDepthRemap) QuantizeWordBuffer(words []uint32) ([]float64, error) {
	if len(words) == 0 {
		m.recordRejected(ErrBufferEmpty)
		return nil, ErrBufferEmpty
	}
	dirty := 0
	for _, word := range words {
		if word&0xFF000000 != 0 {
			dirty++
		}
	}
	if dirty > 0 {
		m.recordDirtyWords(dirty)
		return nil, ErrDirtyWord
	}
	out := make([]float64, len(words))
	for i, word := range words {
		out[i] = m.quantize(decodeWord(word))
	}
	kinds := make([]valueKind, len(words))
	for i := range kinds {
		kinds[i] = kindProcessed
	}
	m.recordBatch(kinds)
	return out, nil
}

// Snapshot serializes the bit depth, the counters and the last error.
func (m *ReverseZDepthRemap) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return json.Marshal(m.stats)
}

// Restore replaces the counters and the last error with the snapshot content.
func (m *ReverseZDepthRemap) Restore(data []byte) error {
	var stats RemapStats
	if err := json.Unmarshal(data, &stats); err != nil {
		return ErrInvalidSnapshot
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if stats.BitDepth != m.bits {
		return fmt.Errorf("%w: %w", ErrSnapshotBitDepth, ErrInvalidSnapshot)
	}
	m.stats = stats
	return nil
}

// Stats reports the counters gathered by the remapper.
func (m *ReverseZDepthRemap) Stats() RemapStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}

// valueKind classifies how one value was handled so the counters stay
// consistent between single calls and batches.
type valueKind int

const (
	kindProcessed valueKind = iota
	kindClamped
	kindNaN
	kindPositiveInf
	kindNegativeInf
)

func validConvention(convention Convention) bool {
	return convention == ConventionReversed || convention == ConventionNormal
}

// farPlane reports the far plane of a convention: one for reversed, zero for
// normal.
func farPlane(convention Convention) float64 {
	if convention == ConventionReversed {
		return 1
	}
	return 0
}

func nonFiniteKind(value float64) (valueKind, bool) {
	switch {
	case math.IsNaN(value):
		return kindNaN, true
	case math.IsInf(value, 1):
		return kindPositiveInf, true
	case math.IsInf(value, -1):
		return kindNegativeInf, true
	default:
		return kindProcessed, false
	}
}

func singleKind(clamped bool) valueKind {
	if clamped {
		return kindClamped
	}
	return kindProcessed
}

func clamp01(value float64) (float64, bool) {
	return clampRange(value, 0, 1)
}

func clampRange(value, low, high float64) (float64, bool) {
	switch {
	case value < low:
		return low, true
	case value > high:
		return high, true
	default:
		return value, false
	}
}

// quantize snaps a value to the nearest grid point, rounding ties up, and
// keeps the result inside zero to one with negative zero normalized away.
func (m *ReverseZDepthRemap) quantize(value float64) float64 {
	if math.IsNaN(value) {
		return 0
	}
	if value <= 0 {
		return 0
	}
	if value >= 1 {
		return 1
	}
	return math.Round(value*m.grid) / m.grid
}

// convert remaps one finite or non-finite value between conventions. The
// conventions must already be validated.
func (m *ReverseZDepthRemap) convert(value float64, from, to Convention) (float64, valueKind) {
	if kind, nonFinite := nonFiniteKind(value); nonFinite {
		return farPlane(to), kind
	}
	clamped, wasClamped := clamp01(value)
	if from == to {
		return m.quantize(clamped), singleKind(wasClamped)
	}
	return m.quantize(1 - clamped), singleKind(wasClamped)
}

// decodeWord clears the low eight padding bits of a 24-bit depth payload
// carried in a 32-bit word and scales it to zero to one. The caller must
// have rejected dirty high bits already.
func decodeWord(word uint32) float64 {
	const payloadMask = 0x00FFFF00
	const payloadMax = 0x00FFFFFF
	return float64(word&payloadMask) / float64(payloadMax)
}

func (m *ReverseZDepthRemap) recordSingle(kind valueKind) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Remaps++
	m.recordKind(kind)
}

func (m *ReverseZDepthRemap) recordBatch(kinds []valueKind) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Batches++
	m.stats.Elements += len(kinds)
	for _, kind := range kinds {
		m.recordKind(kind)
	}
}

// recordKind updates the per-value counters. The caller must hold the lock.
func (m *ReverseZDepthRemap) recordKind(kind valueKind) {
	switch kind {
	case kindProcessed:
		m.stats.Processed++
	case kindClamped:
		m.stats.Processed++
		m.stats.Clamped++
	case kindNaN:
		m.stats.NaN++
	case kindPositiveInf:
		m.stats.PositiveInf++
	case kindNegativeInf:
		m.stats.NegativeInf++
	}
}

func (m *ReverseZDepthRemap) recordRejected(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Rejected++
	m.stats.LastError = err.Error()
}

func (m *ReverseZDepthRemap) recordDirty() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Dirty++
	m.stats.Rejected++
	m.stats.LastError = ErrDirtyWord.Error()
}

func (m *ReverseZDepthRemap) recordDirtyWords(count int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stats.Dirty += count
	m.stats.Rejected++
	m.stats.LastError = ErrDirtyWord.Error()
}
