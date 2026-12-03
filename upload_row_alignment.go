package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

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

const maxInt = int(^uint(0) >> 1)

// snapshotFormat is the JSON layout written by Snapshot and read by Restore.
type snapshotFormat struct {
	Version     int            `json:"version"`
	RowAlign    int            `json:"rowAlign"`
	OffsetAlign int            `json:"offsetAlign"`
	Plans       int            `json:"plans"`
	Rejected    int            `json:"rejected"`
	Rejections  map[string]int `json:"rejections"`
}

func isPowerOfTwo(value int) bool {
	return value > 0 && value&(value-1) == 0
}

func validateAlignments(rowAlign, offsetAlign int) error {
	if !isPowerOfTwo(rowAlign) || !isPowerOfTwo(offsetAlign) {
		return ErrInvalidAlignment
	}
	if rowAlign > MaxDeviceAlignment || offsetAlign > MaxDeviceAlignment {
		return ErrDeviceLimit
	}
	return nil
}

func mulOverflow(a, b int) (int, bool) {
	result := a * b
	if a != 0 && result/a != b {
		return 0, true
	}
	return result, false
}

func addOverflow(a, b int) (int, bool) {
	if (b > 0 && a > maxInt-b) || (b < 0 && a < -maxInt-1-b) {
		return 0, true
	}
	return a + b, false
}

// alignUp rounds value up to the next multiple of alignment, which must be a
// positive power of two. The boolean reports an arithmetic overflow.
func alignUp(value, alignment int) (int, bool) {
	if value < 0 {
		return 0, false
	}
	if value == 0 {
		return 0, false
	}
	units := (value-1)/alignment + 1
	return mulOverflow(units, alignment)
}

// NewUploadRowAlignment creates a layout calculator for the given row and
// offset alignment limits.
func NewUploadRowAlignment(rowAlign, offsetAlign int) (*UploadRowAlignment, error) {
	if err := validateAlignments(rowAlign, offsetAlign); err != nil {
		return nil, err
	}
	return &UploadRowAlignment{
		rowAlign:    rowAlign,
		offsetAlign: offsetAlign,
		counters:    counters{rejections: make(map[string]int)},
	}, nil
}

// SetDeviceLimits replaces both alignment limits.
func (u *UploadRowAlignment) SetDeviceLimits(rowAlign, offsetAlign int) error {
	if err := validateAlignments(rowAlign, offsetAlign); err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.rowAlign = rowAlign
	u.offsetAlign = offsetAlign
	return nil
}

// AlignRowPitch rounds a row byte count up to the row alignment.
func (u *UploadRowAlignment) AlignRowPitch(rowBytes int) (int, error) {
	if rowBytes <= 0 {
		return 0, ErrRowPitchTooSmall
	}
	u.mu.RLock()
	rowAlign := u.rowAlign
	u.mu.RUnlock()
	pitch, overflow := alignUp(rowBytes, rowAlign)
	if overflow {
		return 0, ErrSizeOverflow
	}
	return pitch, nil
}

// AlignOffset rounds a buffer offset up to the offset alignment.
func (u *UploadRowAlignment) AlignOffset(offset int) (int, error) {
	if offset < 0 {
		return 0, ErrOffsetMisaligned
	}
	u.mu.RLock()
	offsetAlign := u.offsetAlign
	u.mu.RUnlock()
	aligned, overflow := alignUp(offset, offsetAlign)
	if overflow {
		return 0, ErrSizeOverflow
	}
	return aligned, nil
}

// Plan computes the aligned layout of one upload.
func (u *UploadRowAlignment) Plan(width, height, bytesPerPixel, bufferOffset, rowPitch int) (Plan, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	reject := func(err error) (Plan, error) {
		u.counters.rejected++
		u.counters.rejections[err.Error()]++
		return Plan{}, err
	}

	if width <= 0 || height <= 0 || bytesPerPixel <= 0 {
		return reject(ErrInvalidSize)
	}
	if bufferOffset < 0 {
		return reject(ErrOffsetMisaligned)
	}

	rowBytes, overflow := mulOverflow(width, bytesPerPixel)
	if overflow {
		return reject(ErrSizeOverflow)
	}

	alignedPitch, overflow := alignUp(rowBytes, u.rowAlign)
	if overflow {
		return reject(ErrSizeOverflow)
	}

	effectivePitch := alignedPitch
	if rowPitch != 0 {
		if rowPitch < alignedPitch {
			return reject(ErrRowPitchTooSmall)
		}
		effectivePitch = rowPitch
	}

	firstRowStart, overflow := alignUp(bufferOffset, u.offsetAlign)
	if overflow {
		return reject(ErrSizeOverflow)
	}

	pitchSpan, overflow := mulOverflow(height-1, effectivePitch)
	if overflow {
		return reject(ErrSizeOverflow)
	}
	totalBytes, overflow := addOverflow(pitchSpan, rowBytes)
	if overflow {
		return reject(ErrSizeOverflow)
	}
	lastRowEnd, overflow := addOverflow(firstRowStart, totalBytes)
	if overflow || lastRowEnd > MaxBufferBytes {
		return reject(ErrSizeOverflow)
	}

	rowPadding := effectivePitch - rowBytes
	totalPadding, overflow := mulOverflow(rowPadding, height-1)
	if overflow {
		return reject(ErrSizeOverflow)
	}

	plan := Plan{
		Width:         width,
		Height:        height,
		BytesPerPixel: bytesPerPixel,
		RowBytes:      rowBytes,
		RowAlign:      u.rowAlign,
		OffsetAlign:   u.offsetAlign,
		RowPitch:      effectivePitch,
		RowPadding:    rowPadding,
		TotalPadding:  totalPadding,
		BufferOffset:  bufferOffset,
		FirstRowStart: firstRowStart,
		TotalBytes:    totalBytes,
		LastRowEnd:    lastRowEnd,
	}
	u.counters.plans++
	return plan, nil
}

// PaddedBytes reports the padding bytes included in a plan.
func (u *UploadRowAlignment) PaddedBytes(plan Plan) (int, error) {
	if plan.Height <= 0 || plan.RowPadding < 0 || plan.TotalPadding < 0 {
		return 0, ErrInvalidSize
	}
	return plan.TotalPadding, nil
}

// Validate checks a plan against the alignment limits recorded in it.
func (u *UploadRowAlignment) Validate(plan Plan) error {
	if !isPowerOfTwo(plan.RowAlign) || !isPowerOfTwo(plan.OffsetAlign) {
		return ErrInvalidAlignment
	}
	if plan.RowAlign > MaxDeviceAlignment || plan.OffsetAlign > MaxDeviceAlignment {
		return ErrDeviceLimit
	}
	if plan.Width <= 0 || plan.Height <= 0 || plan.BytesPerPixel <= 0 || plan.RowBytes <= 0 {
		return ErrInvalidSize
	}

	if plan.BufferOffset < 0 || plan.FirstRowStart < 0 ||
		plan.FirstRowStart < plan.BufferOffset ||
		plan.FirstRowStart%plan.OffsetAlign != 0 {
		return ErrOffsetMisaligned
	}

	if plan.RowPitch < plan.RowBytes || plan.RowPitch%plan.RowAlign != 0 {
		return ErrRowPitchTooSmall
	}

	rowBytes, overflow := mulOverflow(plan.Width, plan.BytesPerPixel)
	if overflow || rowBytes != plan.RowBytes {
		return ErrSizeOverflow
	}
	if plan.RowPadding != plan.RowPitch-plan.RowBytes {
		return ErrSizeOverflow
	}
	totalPadding, overflow := mulOverflow(plan.RowPadding, plan.Height-1)
	if overflow || totalPadding != plan.TotalPadding {
		return ErrSizeOverflow
	}
	totalBytes, overflow := mulOverflow(plan.Height-1, plan.RowPitch)
	if overflow {
		return ErrSizeOverflow
	}
	totalBytes, overflow = addOverflow(totalBytes, plan.RowBytes)
	if overflow || totalBytes != plan.TotalBytes {
		return ErrSizeOverflow
	}
	lastRowEnd, overflow := addOverflow(plan.FirstRowStart, plan.TotalBytes)
	if overflow || lastRowEnd != plan.LastRowEnd || plan.LastRowEnd > MaxBufferBytes {
		return ErrSizeOverflow
	}
	return nil
}

// Explain renders a stable, human readable description of a plan.
func (u *UploadRowAlignment) Explain(plan Plan) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "aligned texture upload layout\n")
	fmt.Fprintf(&builder, "geometry: width=%d height=%d bytesPerPixel=%d rowBytes=%d\n",
		plan.Width, plan.Height, plan.BytesPerPixel, plan.RowBytes)
	fmt.Fprintf(&builder, "alignment: rowAlign=%d offsetAlign=%d\n",
		plan.RowAlign, plan.OffsetAlign)
	fmt.Fprintf(&builder, "rows: rowPitch=%d rowPadding=%d totalPadding=%d\n",
		plan.RowPitch, plan.RowPadding, plan.TotalPadding)
	fmt.Fprintf(&builder, "buffer: bufferOffset=%d firstRowStart=%d totalBytes=%d lastRowEnd=%d\n",
		plan.BufferOffset, plan.FirstRowStart, plan.TotalBytes, plan.LastRowEnd)
	return builder.String()
}

// Stats summarizes the current limits and the recorded layout decisions.
func (u *UploadRowAlignment) Stats() Stats {
	u.mu.RLock()
	defer u.mu.RUnlock()
	rejections := make(map[string]int, len(u.counters.rejections))
	for reason, count := range u.counters.rejections {
		rejections[reason] = count
	}
	return Stats{
		RowAlign:    u.rowAlign,
		OffsetAlign: u.offsetAlign,
		Plans:       u.counters.plans,
		Rejected:    u.counters.rejected,
		Rejections:  rejections,
	}
}

// Snapshot serializes the limits and the statistics.
func (u *UploadRowAlignment) Snapshot() ([]byte, error) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	rejections := make(map[string]int, len(u.counters.rejections))
	for reason, count := range u.counters.rejections {
		rejections[reason] = count
	}
	data, err := json.Marshal(snapshotFormat{
		Version:     SnapshotVersion,
		RowAlign:    u.rowAlign,
		OffsetAlign: u.offsetAlign,
		Plans:       u.counters.plans,
		Rejected:    u.counters.rejected,
		Rejections:  rejections,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the limits and the statistics from a snapshot.
func (u *UploadRowAlignment) Restore(data []byte) error {
	var snap snapshotFormat
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != SnapshotVersion {
		return ErrInvalidSnapshot
	}
	if err := validateAlignments(snap.RowAlign, snap.OffsetAlign); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Plans < 0 || snap.Rejected < 0 {
		return ErrInvalidSnapshot
	}
	rejections := make(map[string]int, len(snap.Rejections))
	for reason, count := range snap.Rejections {
		if count < 0 {
			return ErrInvalidSnapshot
		}
		rejections[reason] = count
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	u.rowAlign = snap.RowAlign
	u.offsetAlign = snap.OffsetAlign
	u.counters = counters{
		plans:      snap.Plans,
		rejected:   snap.Rejected,
		rejections: rejections,
	}
	return nil
}
