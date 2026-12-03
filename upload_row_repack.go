package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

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

// recordedPlan keeps a plan together with the direction derived from its
// geometry so that snapshots can persist the decision.
type recordedPlan struct {
	Plan      RepackPlan `json:"plan"`
	Direction Direction  `json:"direction"`
}

// snapshotPayload is the serialized state of one UploadRowRepack.
type snapshotPayload struct {
	Version int            `json:"version"`
	Plans   []recordedPlan `json:"plans"`
	Stats   RepackStats    `json:"stats"`
}

// UploadRowRepack repacks rows between buffers whose row pitches differ.
type UploadRowRepack struct {
	mu    sync.Mutex
	plans []recordedPlan
	stats RepackStats
}

// NewUploadRowRepack creates an empty row repacker.
func NewUploadRowRepack() *UploadRowRepack {
	return &UploadRowRepack{plans: make([]recordedPlan, 0)}
}

// regionEnd returns the offset immediately after the last byte covered by a
// region starting at offset with the given pitch, row width and row count.
// It returns (0, false) when the geometry overflows the integer range.
func regionEnd(offset, pitch, rowBytes, rows int) (int, bool) {
	extent := int64(offset) + int64(pitch)*int64(rows-1) + int64(rowBytes)
	if extent < 0 || extent > int64(math.MaxInt) {
		return 0, false
	}
	return int(extent), true
}

// validateGeometry checks the plan fields themselves, without looking at any
// concrete buffer. A plan that fails here can never be executed.
func validateGeometry(plan RepackPlan) error {
	if plan.Rows <= 0 || plan.SrcOffset < 0 || plan.DstOffset < 0 {
		return ErrInvalidPlan
	}
	if plan.RowBytes <= 0 {
		return ErrRowBytesZero
	}
	if plan.SrcPitch < plan.RowBytes || plan.DstPitch < plan.RowBytes {
		return ErrRowPitchTooSmall
	}
	if plan.SrcPitch < 0 || plan.DstPitch < 0 {
		return ErrInvalidPlan
	}
	srcEnd, srcOK := regionEnd(plan.SrcOffset, plan.SrcPitch, plan.RowBytes, plan.Rows)
	dstEnd, dstOK := regionEnd(plan.DstOffset, plan.DstPitch, plan.RowBytes, plan.Rows)
	if !srcOK || !dstOK {
		return ErrInvalidPlan
	}
	// Equal starting offsets with intersecting ranges are the one overlap
	// configuration that cannot be resolved by choosing a copy direction.
	if plan.SrcOffset == plan.DstOffset && srcEnd > plan.SrcOffset && dstEnd > plan.DstOffset {
		return ErrOverlapAmbiguous
	}
	return nil
}

// Plan checks the row geometry and records the plan for later statistics.
func (u *UploadRowRepack) Plan(srcOffset, srcPitch, dstOffset, dstPitch, rowBytes, rows int) (RepackPlan, error) {
	plan := RepackPlan{
		SrcOffset: srcOffset,
		SrcPitch:  srcPitch,
		DstOffset: dstOffset,
		DstPitch:  dstPitch,
		RowBytes:  rowBytes,
		Rows:      rows,
	}
	if err := validateGeometry(plan); err != nil {
		return RepackPlan{}, err
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	u.plans = append(u.plans, recordedPlan{Plan: plan, Direction: u.directionLocked(plan)})
	u.stats.Plans++
	return plan, nil
}

// Overlaps reports whether the source and target ranges of the plan intersect.
func (u *UploadRowRepack) Overlaps(plan RepackPlan) bool {
	if validateGeometry(plan) != nil {
		return false
	}
	srcEnd, _ := regionEnd(plan.SrcOffset, plan.SrcPitch, plan.RowBytes, plan.Rows)
	dstEnd, _ := regionEnd(plan.DstOffset, plan.DstPitch, plan.RowBytes, plan.Rows)
	return plan.SrcOffset < dstEnd && plan.DstOffset < srcEnd
}

// directionLocked derives the row order for a geometry-valid, non-ambiguous
// plan. The caller is expected to have validated the plan first.
func (u *UploadRowRepack) directionLocked(plan RepackPlan) Direction {
	switch {
	case plan.DstOffset > plan.SrcOffset:
		return DirectionBackward
	case plan.DstOffset < plan.SrcOffset:
		return DirectionForward
	default:
		return DirectionNone
	}
}

// Direction reports the row order that a repack of the plan follows.
func (u *UploadRowRepack) Direction(plan RepackPlan) Direction {
	if validateGeometry(plan) != nil {
		return DirectionNone
	}
	return u.directionLocked(plan)
}

// Validate reports whether the plan can be executed.
func (u *UploadRowRepack) Validate(plan RepackPlan) error {
	return validateGeometry(plan)
}

// Repack copies the effective row bytes of src into dst row by row.
func (u *UploadRowRepack) Repack(src, dst []byte, plan RepackPlan) error {
	if err := validateGeometry(plan); err != nil {
		return err
	}

	srcEnd, _ := regionEnd(plan.SrcOffset, plan.SrcPitch, plan.RowBytes, plan.Rows)
	dstEnd, _ := regionEnd(plan.DstOffset, plan.DstPitch, plan.RowBytes, plan.Rows)
	if len(src) < srcEnd || len(dst) < dstEnd {
		return ErrBufferTooSmall
	}

	// All validation happens before the first write, so a rejected plan
	// leaves the target buffer byte-for-byte untouched.
	overlaps := plan.SrcOffset < dstEnd && plan.DstOffset < srcEnd
	direction := u.directionLocked(plan)

	for step := 0; step < plan.Rows; step++ {
		row := step
		if direction == DirectionBackward {
			row = plan.Rows - 1 - step
		}
		srcRow := plan.SrcOffset + row*plan.SrcPitch
		dstRow := plan.DstOffset + row*plan.DstPitch
		copy(dst[dstRow:dstRow+plan.RowBytes], src[srcRow:srcRow+plan.RowBytes])
	}

	u.mu.Lock()
	u.stats.Repacks++
	u.stats.Rows += plan.Rows
	u.stats.BytesCopied += plan.RowBytes * plan.Rows
	if overlaps {
		u.stats.Overlaps++
	}
	u.mu.Unlock()
	return nil
}

// RowMap reports the source and target position of every row in ascending row
// order.
func (u *UploadRowRepack) RowMap(plan RepackPlan) []RowSpan {
	if validateGeometry(plan) != nil {
		return nil
	}
	spans := make([]RowSpan, plan.Rows)
	for row := 0; row < plan.Rows; row++ {
		spans[row] = RowSpan{
			Row:       row,
			SrcOffset: plan.SrcOffset + row*plan.SrcPitch,
			DstOffset: plan.DstOffset + row*plan.DstPitch,
			Bytes:     plan.RowBytes,
		}
	}
	return spans
}

// Bytes reports how many effective row bytes one execution copies.
func (u *UploadRowRepack) Bytes(plan RepackPlan) int {
	if validateGeometry(plan) != nil {
		return 0
	}
	return plan.RowBytes * plan.Rows
}

// Stats summarizes the plans recorded and the rows copied so far.
func (u *UploadRowRepack) Stats() RepackStats {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.stats
}

// Snapshot serializes the recorded plans, their directions and the counters.
func (u *UploadRowRepack) Snapshot() ([]byte, error) {
	u.mu.Lock()
	defer u.mu.Unlock()

	plans := make([]recordedPlan, len(u.plans))
	copy(plans, u.plans)
	payload := snapshotPayload{
		Version: 1,
		Plans:   plans,
		Stats:   u.stats,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return data, nil
}

// Restore replaces the recorded plans, directions and counters.
func (u *UploadRowRepack) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Version != 1 {
		return ErrInvalidSnapshot
	}

	restored := make([]recordedPlan, 0, len(payload.Plans))
	for _, recorded := range payload.Plans {
		if err := validateGeometry(recorded.Plan); err != nil {
			return ErrInvalidSnapshot
		}
		want := (&UploadRowRepack{}).directionLocked(recorded.Plan)
		switch recorded.Direction {
		case DirectionForward, DirectionBackward:
		default:
			return ErrInvalidSnapshot
		}
		if recorded.Direction != want {
			return ErrInvalidSnapshot
		}
		restored = append(restored, recorded)
	}
	stats := payload.Stats
	if stats.Plans < 0 || stats.Repacks < 0 || stats.Rows < 0 ||
		stats.BytesCopied < 0 || stats.Overlaps < 0 {
		return ErrInvalidSnapshot
	}

	u.mu.Lock()
	defer u.mu.Unlock()
	u.plans = restored
	u.stats = stats
	return nil
}
