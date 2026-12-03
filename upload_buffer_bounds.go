package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const (
	maxInt64Value   = int64(1<<63 - 1)
	snapshotVersion = 1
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
	mu      sync.Mutex
	buffers map[string]int64
	lastID  string
	stats   BoundsStats
}

// NewUploadBufferBounds returns an empty bounds table.
func NewUploadBufferBounds() *UploadBufferBounds {
	return &UploadBufferBounds{buffers: make(map[string]int64)}
}

// SetBuffer registers the byte length of one upload buffer. Registering the
// same number again replaces the length; the most recently registered buffer
// is the one later plans are made against.
func (u *UploadBufferBounds) SetBuffer(id string, length int64) error {
	if length < 0 {
		return ErrInvalidSize
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	if u.buffers == nil {
		u.buffers = make(map[string]int64)
	}
	u.buffers[id] = length
	u.lastID = id
	return nil
}

// Plan computes the upload geometry without touching any registered buffer.
func (u *UploadBufferBounds) Plan(width, height, bytesPerPixel int, bufferOffset, rowPitch int64) (UploadPlan, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	plan := UploadPlan{
		BufferID:      u.lastID,
		Width:         width,
		Height:        height,
		BytesPerPixel: bytesPerPixel,
		BufferOffset:  bufferOffset,
		RowPitch:      rowPitch,
	}
	computed, err := calculatePlan(plan)
	if err != nil {
		return UploadPlan{}, err
	}
	u.stats.Plans++
	return computed, nil
}

// FinalRowEnd returns the buffer position just past the end of the last row.
func (u *UploadBufferBounds) FinalRowEnd(plan UploadPlan) (int64, error) {
	computed, err := calculatePlan(plan)
	if err != nil {
		return 0, err
	}
	return computed.FinalRowEnd, nil
}

// RequiredBytes returns the number of bytes counted from the buffer start to
// the end of the last row, including the gaps between rows.
func (u *UploadBufferBounds) RequiredBytes(plan UploadPlan) (int64, error) {
	computed, err := calculatePlan(plan)
	if err != nil {
		return 0, err
	}
	return computed.RequiredBytes, nil
}

// Shortfall returns how many bytes the registered buffer lacks for the plan,
// or zero when the buffer is large enough.
func (u *UploadBufferBounds) Shortfall(plan UploadPlan) (int64, error) {
	computed, err := calculatePlan(plan)
	if err != nil {
		return 0, err
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	length, ok := u.buffers[computed.BufferID]
	if !ok {
		return 0, ErrUnknownBuffer
	}
	if length >= computed.FinalRowEnd {
		return 0, nil
	}
	return computed.FinalRowEnd - length, nil
}

// Validate reports whether the plan fits the buffer it targets.
func (u *UploadBufferBounds) Validate(plan UploadPlan) error {
	return u.evaluate(plan, true)
}

// Fits reports whether the plan fits its buffer; it agrees with Validate.
func (u *UploadBufferBounds) Fits(plan UploadPlan) bool {
	return u.evaluate(plan, true) == nil
}

// Stats summarizes the buffer table and boundary decisions.
func (u *UploadBufferBounds) Stats() BoundsStats {
	u.mu.Lock()
	defer u.mu.Unlock()
	stats := u.stats
	stats.Buffers = len(u.buffers)
	return stats
}

// Snapshot serializes the registered buffer ids and lengths.
func (u *UploadBufferBounds) Snapshot() ([]byte, error) {
	u.mu.Lock()
	entries := make([]snapshotBuffer, 0, len(u.buffers))
	for id, length := range u.buffers {
		entries = append(entries, snapshotBuffer{ID: id, Length: length})
	}
	lastID := u.lastID
	u.mu.Unlock()

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ID < entries[j].ID
	})
	return json.Marshal(snapshotData{
		Version: snapshotVersion,
		Buffers: entries,
		LastID:  lastID,
	})
}

// Restore replaces the buffer table from a snapshot. Invalid data is rejected
// without changing the current table.
func (u *UploadBufferBounds) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.Buffers == nil {
		return ErrInvalidSnapshot
	}

	buffers := make(map[string]int64, len(snapshot.Buffers))
	for _, entry := range snapshot.Buffers {
		if entry.Length < 0 {
			return ErrInvalidSnapshot
		}
		if _, exists := buffers[entry.ID]; exists {
			return ErrInvalidSnapshot
		}
		buffers[entry.ID] = entry.Length
	}
	if len(buffers) == 0 {
		if snapshot.LastID != "" {
			return ErrInvalidSnapshot
		}
	} else if _, ok := buffers[snapshot.LastID]; !ok {
		return ErrInvalidSnapshot
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	u.buffers = buffers
	u.lastID = snapshot.LastID
	return nil
}

func (u *UploadBufferBounds) evaluate(plan UploadPlan, record bool) error {
	computed, err := calculatePlan(plan)

	u.mu.Lock()
	defer u.mu.Unlock()
	if err == nil {
		length, ok := u.buffers[computed.BufferID]
		switch {
		case !ok:
			err = ErrUnknownBuffer
		case length < computed.FinalRowEnd:
			err = ErrBufferTooSmall
		}
	}
	if record {
		if err == nil {
			u.stats.Accepted++
		} else {
			u.stats.Rejected++
		}
	}
	return err
}

func calculatePlan(plan UploadPlan) (UploadPlan, error) {
	if plan.Width <= 0 || plan.Height <= 0 || plan.BytesPerPixel <= 0 {
		return UploadPlan{}, ErrInvalidSize
	}

	rowBytes, ok := checkedMul(int64(plan.Width), int64(plan.BytesPerPixel))
	if !ok {
		return UploadPlan{}, ErrSizeOverflow
	}
	plan.RowBytes = rowBytes

	if plan.RowPitch <= 0 || plan.RowPitch < rowBytes {
		return UploadPlan{}, ErrRowPitchTooSmall
	}
	if plan.BufferOffset < 0 {
		return UploadPlan{}, ErrInvalidSize
	}
	if plan.BufferOffset%rowBytes != 0 {
		return UploadPlan{}, ErrMisalignedOffset
	}

	height := int64(plan.Height)
	if _, ok := checkedMul(plan.RowPitch, height); !ok {
		return UploadPlan{}, ErrSizeOverflow
	}
	previousRows, _ := checkedMul(plan.RowPitch, height-1)
	finalRowEnd, ok := checkedAdd(plan.BufferOffset, previousRows)
	if !ok {
		return UploadPlan{}, ErrSizeOverflow
	}
	finalRowEnd, ok = checkedAdd(finalRowEnd, rowBytes)
	if !ok {
		return UploadPlan{}, ErrSizeOverflow
	}

	plan.FinalRowEnd = finalRowEnd
	plan.RequiredBytes = finalRowEnd
	return plan, nil
}

func checkedMul(a, b int64) (int64, bool) {
	if a < 0 || b < 0 {
		return 0, false
	}
	if a == 0 || b == 0 {
		return 0, true
	}
	if a > maxInt64Value/b {
		return 0, false
	}
	return a * b, true
}

func checkedAdd(a, b int64) (int64, bool) {
	if a < 0 || b < 0 || a > maxInt64Value-b {
		return 0, false
	}
	return a + b, true
}

type snapshotData struct {
	Version int              `json:"version"`
	Buffers []snapshotBuffer `json:"buffers"`
	LastID  string           `json:"last_id"`
}

type snapshotBuffer struct {
	ID     string `json:"id"`
	Length int64  `json:"length"`
}
