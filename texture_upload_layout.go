package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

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

// rowLayout holds the checked 64-bit quantities derived from an UploadPlan.
type rowLayout struct {
	rowBytes int64
	pitch    int64
	offset   int64
	height   int64
	lastEnd  int64
	padding  int64
}

// maxPlatformInt is the largest value representable by the platform int type.
var maxPlatformInt = int64(^uint(0) >> 1)

// TextureUploadLayout keeps registered formats and computes upload layouts.
type TextureUploadLayout struct {
	mu      sync.RWMutex
	formats map[string]TextureFormat
	stats   UploadStats
}

// NewTextureUploadLayout returns an empty upload layout registry.
func NewTextureUploadLayout() *TextureUploadLayout {
	return &TextureUploadLayout{
		formats: make(map[string]TextureFormat),
		stats: UploadStats{
			PlansByFormat: make(map[string]int),
			Rejections:    make(map[string]int),
		},
	}
}

// RegisterFormat registers the per-pixel bytes and row alignment of a format.
// A rejected registration (empty name or non-positive parameters) changes
// nothing.
func (l *TextureUploadLayout) RegisterFormat(name string, bytesPerPixel, rowAlign int) error {
	if name == "" || bytesPerPixel <= 0 || rowAlign <= 0 {
		return ErrInvalidSize
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.formats[name] = TextureFormat{
		Name:          name,
		BytesPerPixel: bytesPerPixel,
		RowAlign:      rowAlign,
	}
	return nil
}

// Plan computes the upload layout for one format and size. Every rejected
// decision is counted in the aggregate statistics keyed by the sentinel
// error string.
func (l *TextureUploadLayout) Plan(format string, width, height, bufferOffset, rowPitch int) (UploadPlan, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	registered, ok := l.formats[format]
	if !ok {
		l.countRejectionLocked(ErrUnknownFormat)
		return UploadPlan{}, ErrUnknownFormat
	}

	plan, _, err := computeLayout(format, width, height, bufferOffset, rowPitch,
		registered.BytesPerPixel, registered.RowAlign)
	if err != nil {
		l.countRejectionLocked(err)
		return UploadPlan{}, err
	}

	l.stats.Plans++
	if l.stats.PlansByFormat == nil {
		l.stats.PlansByFormat = make(map[string]int)
	}
	l.stats.PlansByFormat[format]++
	return plan, nil
}

// RowOffsets returns the buffer offset of every row in the plan. The first
// row starts at BufferOffset; each subsequent row is exactly RowPitch bytes
// later, so inter-row padding is traversed but never part of a row.
func (l *TextureUploadLayout) RowOffsets(plan UploadPlan) ([]int, error) {
	layout, err := l.evaluate(plan)
	if err != nil {
		return nil, err
	}

	offsets := make([]int, plan.Height)
	current := layout.offset
	for row := 0; row < plan.Height; row++ {
		value, ok := fitPlatformInt(current)
		if !ok {
			return nil, ErrSizeOverflow
		}
		offsets[row] = value
		if row+1 < plan.Height {
			current, err = addChecked(current, layout.pitch)
			if err != nil {
				return nil, ErrSizeOverflow
			}
		}
	}
	return offsets, nil
}

// RequiredBytes returns the end position of the last row, including the
// buffer offset and every inter-row padding byte.
func (l *TextureUploadLayout) RequiredBytes(plan UploadPlan) (int, error) {
	layout, err := l.evaluate(plan)
	if err != nil {
		return 0, err
	}
	value, ok := fitPlatformInt(layout.lastEnd)
	if !ok {
		return 0, ErrSizeOverflow
	}
	return value, nil
}

// LastRowEnd returns the end position of the last row in the plan.
func (l *TextureUploadLayout) LastRowEnd(plan UploadPlan) (int, error) {
	layout, err := l.evaluate(plan)
	if err != nil {
		return 0, err
	}
	value, ok := fitPlatformInt(layout.lastEnd)
	if !ok {
		return 0, ErrSizeOverflow
	}
	return value, nil
}

// PaddingBytes returns the total number of inter-row padding bytes: the
// pitch surplus over row bytes multiplied by the number of row gaps.
func (l *TextureUploadLayout) PaddingBytes(plan UploadPlan) (int, error) {
	layout, err := l.evaluate(plan)
	if err != nil {
		return 0, err
	}
	value, ok := fitPlatformInt(layout.padding)
	if !ok {
		return 0, ErrSizeOverflow
	}
	return value, nil
}

// Validate checks the plan against the registered format and the layout
// rules without mutating any state or statistics.
func (l *TextureUploadLayout) Validate(plan UploadPlan) error {
	_, err := l.evaluate(plan)
	return err
}

// Stats returns a summary with fresh copies of the per-format maps.
func (l *TextureUploadLayout) Stats() UploadStats {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return UploadStats{
		Formats:       len(l.formats),
		Plans:         l.stats.Plans,
		Rejected:      l.stats.Rejected,
		PlansByFormat: cloneIntMap(l.stats.PlansByFormat),
		Rejections:    cloneIntMap(l.stats.Rejections),
	}
}

// snapshotFormat is the serialized shape of one registered format.
type snapshotFormat struct {
	Name          string `json:"name"`
	BytesPerPixel int    `json:"bytesPerPixel"`
	RowAlign      int    `json:"rowAlign"`
}

type snapshotStats struct {
	Plans         int            `json:"plans"`
	Rejected      int            `json:"rejected"`
	PlansByFormat map[string]int `json:"plansByFormat"`
	Rejections    map[string]int `json:"rejections"`
}

type snapshotData struct {
	Version int              `json:"version"`
	Formats []snapshotFormat `json:"formats"`
	Stats   snapshotStats    `json:"stats"`
}

// Snapshot serializes the registered formats and the layout summary.
func (l *TextureUploadLayout) Snapshot() ([]byte, error) {
	l.mu.RLock()
	records := make([]snapshotFormat, 0, len(l.formats))
	for _, format := range l.formats {
		records = append(records, snapshotFormat{
			Name:          format.Name,
			BytesPerPixel: format.BytesPerPixel,
			RowAlign:      format.RowAlign,
		})
	}
	snap := snapshotData{
		Version: 1,
		Formats: records,
		Stats: snapshotStats{
			Plans:         l.stats.Plans,
			Rejected:      l.stats.Rejected,
			PlansByFormat: cloneIntMap(l.stats.PlansByFormat),
			Rejections:    cloneIntMap(l.stats.Rejections),
		},
	}
	l.mu.RUnlock()

	sort.Slice(records, func(i, j int) bool {
		return records[i].Name < records[j].Name
	})

	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the registered formats and layout summary with the ones
// stored in data. All parsing and validation happens on local values first,
// so a bad snapshot leaves the live layout untouched.
func (l *TextureUploadLayout) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshot(snap); err != nil {
		return ErrInvalidSnapshot
	}

	formats := make(map[string]TextureFormat, len(snap.Formats))
	for _, record := range snap.Formats {
		formats[record.Name] = TextureFormat{
			Name:          record.Name,
			BytesPerPixel: record.BytesPerPixel,
			RowAlign:      record.RowAlign,
		}
	}
	stats := UploadStats{
		Plans:         snap.Stats.Plans,
		Rejected:      snap.Stats.Rejected,
		PlansByFormat: cloneIntMap(snap.Stats.PlansByFormat),
		Rejections:    cloneIntMap(snap.Stats.Rejections),
	}

	l.mu.Lock()
	l.formats = formats
	l.stats = stats
	l.mu.Unlock()
	return nil
}

// evaluate looks up the plan's format and recomputes the checked layout.
func (l *TextureUploadLayout) evaluate(plan UploadPlan) (rowLayout, error) {
	l.mu.RLock()
	_, registered := l.formats[plan.Format]
	l.mu.RUnlock()
	if !registered {
		return rowLayout{}, ErrUnknownFormat
	}
	_, layout, err := computeLayout(plan.Format, plan.Width, plan.Height,
		plan.BufferOffset, plan.RowPitch, plan.BytesPerPixel, plan.RowAlign)
	return layout, err
}

func (l *TextureUploadLayout) countRejectionLocked(err error) {
	l.stats.Rejected++
	if l.stats.Rejections == nil {
		l.stats.Rejections = make(map[string]int)
	}
	l.stats.Rejections[err.Error()]++
}

func validateSnapshot(snap snapshotData) error {
	seen := make(map[string]struct{}, len(snap.Formats))
	for _, record := range snap.Formats {
		if record.Name == "" || record.BytesPerPixel <= 0 || record.RowAlign <= 0 {
			return ErrInvalidSnapshot
		}
		if _, duplicate := seen[record.Name]; duplicate {
			return ErrInvalidSnapshot
		}
		seen[record.Name] = struct{}{}
	}
	if snap.Stats.Plans < 0 || snap.Stats.Rejected < 0 {
		return ErrInvalidSnapshot
	}
	for _, count := range snap.Stats.PlansByFormat {
		if count < 0 {
			return ErrInvalidSnapshot
		}
	}
	for _, count := range snap.Stats.Rejections {
		if count < 0 {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

func cloneIntMap(input map[string]int) map[string]int {
	result := make(map[string]int, len(input))
	for key, value := range input {
		result[key] = value
	}
	return result
}

func fitPlatformInt(value int64) (int, bool) {
	if value > maxPlatformInt || value < -maxPlatformInt-1 {
		return 0, false
	}
	return int(value), true
}

// mulChecked multiplies two non-negative 64-bit values and rejects a result
// outside the signed 64-bit range instead of truncating it.
func mulChecked(left, right int64) (int64, error) {
	if left < 0 || right < 0 {
		return 0, ErrSizeOverflow
	}
	if left != 0 && right > math.MaxInt64/left {
		return 0, ErrSizeOverflow
	}
	return left * right, nil
}

// addChecked adds two 64-bit values with signed overflow detection.
func addChecked(left, right int64) (int64, error) {
	sum := left + right
	if (left > 0 && right > 0 && sum < 0) || (left < 0 && right < 0 && sum > 0) {
		return 0, ErrSizeOverflow
	}
	return sum, nil
}

// computeLayout validates the layout inputs and derives every offset in
// 64-bit arithmetic. The formulas are:
//
//	rowBytes   = width * bytesPerPixel
//	rowStart   = bufferOffset + row * rowPitch
//	lastRowEnd = bufferOffset + (height-1) * rowPitch + rowBytes
//	padding    = (rowPitch - rowBytes) * (height - 1)
func computeLayout(format string, width, height, bufferOffset, rowPitch, bytesPerPixel, rowAlign int) (UploadPlan, rowLayout, error) {
	if width <= 0 || height <= 0 {
		return UploadPlan{}, rowLayout{}, ErrInvalidSize
	}
	if bytesPerPixel <= 0 || rowAlign <= 0 {
		return UploadPlan{}, rowLayout{}, ErrInvalidSize
	}

	rowBytes, err := mulChecked(int64(width), int64(bytesPerPixel))
	if err != nil {
		return UploadPlan{}, rowLayout{}, err
	}
	rowBytesValue, ok := fitPlatformInt(rowBytes)
	if !ok {
		return UploadPlan{}, rowLayout{}, ErrSizeOverflow
	}

	pitch := int64(rowPitch)
	if pitch < rowBytes {
		return UploadPlan{}, rowLayout{}, ErrRowPitchTooSmall
	}

	offset := int64(bufferOffset)
	align := int64(rowAlign)
	if offset%align != 0 {
		return UploadPlan{}, rowLayout{}, ErrMisalignedOffset
	}

	rowCount := int64(height)
	gap, err := mulChecked(pitch, rowCount-1)
	if err != nil {
		return UploadPlan{}, rowLayout{}, err
	}
	lastRowStart, err := addChecked(offset, gap)
	if err != nil {
		return UploadPlan{}, rowLayout{}, err
	}
	lastRowEnd, err := addChecked(lastRowStart, rowBytes)
	if err != nil {
		return UploadPlan{}, rowLayout{}, err
	}
	padding, err := mulChecked(pitch-rowBytes, rowCount-1)
	if err != nil {
		return UploadPlan{}, rowLayout{}, err
	}

	plan := UploadPlan{
		Format:        format,
		Width:         width,
		Height:        height,
		BytesPerPixel: bytesPerPixel,
		RowBytes:      rowBytesValue,
		RowPitch:      rowPitch,
		BufferOffset:  bufferOffset,
		RowAlign:      rowAlign,
	}
	layout := rowLayout{
		rowBytes: rowBytes,
		pitch:    pitch,
		offset:   offset,
		height:   rowCount,
		lastEnd:  lastRowEnd,
		padding:  padding,
	}
	return plan, layout, nil
}
