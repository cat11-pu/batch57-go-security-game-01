package task

import (
	"errors"
	"sync"
)

const snapshotVersion = 1

// Errors reported by the row band planner.
var (
	ErrInvalidLimit    = errors.New("invalid row band limit")
	ErrRowExceedsLimit = errors.New("row bytes exceed the segment byte limit")
	ErrEmptyRegion     = errors.New("empty upload region")
	ErrSegmentNotFound = errors.New("row band segment not found")
	ErrOutOfOrder      = errors.New("row band segment is out of order")
	ErrInvalidSnapshot = errors.New("invalid row band snapshot")
)

// Segment states. A segment starts pending and ends committed or failed.
const (
	SegmentPending   = "pending"
	SegmentCommitted = "committed"
	SegmentFailed    = "failed"
)

// Segment is one contiguous band of complete rows taken from the upload area.
type Segment struct {
	Seq      int
	StartRow int
	Rows     int
	Bytes    int
	Offset   int
	State    string
	Failure  string
}

// PlanStats summarizes the planned band table and its commit progress.
type PlanStats struct {
	Segments      int
	Committed     int
	Pending       int
	Failed        int
	TotalRows     int
	RemainingRows int
	TotalBytes    int
}

// BandState is a consistent copy of a planner that can be restored later.
type BandState struct {
	Version       int
	MaxRows       int
	MaxBytes      int
	Planned       bool
	Width         int
	Height        int
	BytesPerPixel int
	BufferOffset  int
	RowPitch      int
	Segments      []Segment
	ReadCursor    int
	CommitCursor  int
}

// UploadRowBandPlanner splits an upload region into consecutive bands of
// complete rows and tracks their commit progress.
type UploadRowBandPlanner struct {
	mu sync.Mutex

	maxRows  int
	maxBytes int

	planned       bool
	width         int
	height        int
	bytesPerPixel int
	bufferOffset  int
	rowPitch      int

	segments     []Segment
	readCursor   int
	commitCursor int
}

// NewUploadRowBandPlanner creates a planner with a row cap and a byte cap per
// band.
func NewUploadRowBandPlanner(maxRows, maxBytes int) (*UploadRowBandPlanner, error) {
	if maxRows <= 0 || maxBytes <= 0 {
		return nil, ErrInvalidLimit
	}
	return &UploadRowBandPlanner{maxRows: maxRows, maxBytes: maxBytes}, nil
}

// Plan splits the region into consecutive row bands.
func (p *UploadRowBandPlanner) Plan(width, height, bytesPerPixel, bufferOffset, rowPitch int) error {
	if width == 0 || height == 0 {
		return ErrEmptyRegion
	}
	if width < 0 || height < 0 || bytesPerPixel <= 0 {
		return ErrInvalidLimit
	}
	if bufferOffset < 0 || rowPitch < 0 || rowPitch < width*bytesPerPixel {
		return ErrInvalidLimit
	}

	// A single complete row, together with the in-row buffer offset, must fit
	// into one band: rows may never be split across segments.
	singleRowBytes := rowPitch + bufferOffset
	if singleRowBytes > p.maxBytes {
		return ErrRowExceedsLimit
	}

	// The byte cap bounds the number of complete rows per band:
	// rows*rowPitch + bufferOffset <= maxBytes.
	rowsByBytes := (p.maxBytes - bufferOffset) / rowPitch
	if rowsByBytes < 1 {
		return ErrRowExceedsLimit
	}
	rowCap := p.maxRows
	if rowsByBytes < rowCap {
		rowCap = rowsByBytes
	}

	var planned []Segment
	startRow := 0
	for startRow < height {
		rows := rowCap
		if remaining := height - startRow; rows > remaining {
			rows = remaining
		}
		planned = append(planned, Segment{
			Seq:      len(planned),
			StartRow: startRow,
			Rows:     rows,
			Bytes:    rows*rowPitch + bufferOffset,
			Offset:   bufferOffset + startRow*rowPitch,
			State:    SegmentPending,
		})
		startRow += rows
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.planned = true
	p.width = width
	p.height = height
	p.bytesPerPixel = bytesPerPixel
	p.bufferOffset = bufferOffset
	p.rowPitch = rowPitch
	p.segments = planned
	p.readCursor = 0
	p.commitCursor = 0
	return nil
}

// Segments returns the planned band table.
func (p *UploadRowBandPlanner) Segments() []Segment {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Segment(nil), p.segments...)
}

// Next returns the next band in plan order.
func (p *UploadRowBandPlanner) Next() (Segment, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readCursor < 0 || p.readCursor >= len(p.segments) {
		return Segment{}, ErrSegmentNotFound
	}
	seg := p.segments[p.readCursor]
	p.readCursor++
	return seg, nil
}

// Commit marks the next band as done.
func (p *UploadRowBandPlanner) Commit(seq int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if seq < 0 || seq >= len(p.segments) {
		return ErrSegmentNotFound
	}
	if seq < p.commitCursor {
		if p.segments[seq].State == SegmentCommitted {
			return nil
		}
		return ErrOutOfOrder
	}
	if seq > p.commitCursor {
		return ErrOutOfOrder
	}
	p.segments[seq].State = SegmentCommitted
	p.segments[seq].Failure = ""
	p.commitCursor++
	return nil
}

// Fail records a failure for the current pending band.
func (p *UploadRowBandPlanner) Fail(seq int, reason string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if seq < 0 || seq >= len(p.segments) {
		return ErrSegmentNotFound
	}
	if seq != p.commitCursor {
		return ErrOutOfOrder
	}
	p.segments[seq].State = SegmentFailed
	p.segments[seq].Failure = reason
	p.commitCursor++
	return nil
}

// Remaining reports how many rows still sit in pending bands.
func (p *UploadRowBandPlanner) Remaining() int {
	return p.Stats().RemainingRows
}

// Bytes reports the byte size of one band.
func (p *UploadRowBandPlanner) Bytes(seq int) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if seq < 0 || seq >= len(p.segments) {
		return 0, ErrSegmentNotFound
	}
	return p.segments[seq].Bytes, nil
}

// Stats summarizes bands, commit progress and remaining rows.
func (p *UploadRowBandPlanner) Stats() PlanStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := PlanStats{Segments: len(p.segments)}
	for _, seg := range p.segments {
		stats.TotalRows += seg.Rows
		stats.TotalBytes += seg.Bytes
		switch seg.State {
		case SegmentCommitted:
			stats.Committed++
		case SegmentFailed:
			stats.Failed++
		default:
			stats.Pending++
			stats.RemainingRows += seg.Rows
		}
	}
	return stats
}

// Snapshot copies the band table, commit progress and failure records.
func (p *UploadRowBandPlanner) Snapshot() (BandState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return BandState{
		Version:       snapshotVersion,
		MaxRows:       p.maxRows,
		MaxBytes:      p.maxBytes,
		Planned:       p.planned,
		Width:         p.width,
		Height:        p.height,
		BytesPerPixel: p.bytesPerPixel,
		BufferOffset:  p.bufferOffset,
		RowPitch:      p.rowPitch,
		Segments:      append([]Segment(nil), p.segments...),
		ReadCursor:    p.readCursor,
		CommitCursor:  p.commitCursor,
	}, nil
}

// Restore replaces the planner with a snapshot.
func (p *UploadRowBandPlanner) Restore(state BandState) error {
	if err := validateBandState(state); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.maxRows = state.MaxRows
	p.maxBytes = state.MaxBytes
	p.planned = state.Planned
	p.width = state.Width
	p.height = state.Height
	p.bytesPerPixel = state.BytesPerPixel
	p.bufferOffset = state.BufferOffset
	p.rowPitch = state.RowPitch
	p.segments = append([]Segment(nil), state.Segments...)
	p.readCursor = state.ReadCursor
	p.commitCursor = state.CommitCursor
	return nil
}

// validateBandState checks every invariant of a snapshot without touching the
// planner, so a rejected restore leaves the current state untouched.
func validateBandState(state BandState) error {
	if state.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if state.MaxRows <= 0 || state.MaxBytes <= 0 {
		return ErrInvalidSnapshot
	}
	if !state.Planned {
		if len(state.Segments) != 0 || state.ReadCursor != 0 || state.CommitCursor != 0 ||
			state.Width != 0 || state.Height != 0 || state.BytesPerPixel != 0 ||
			state.BufferOffset != 0 || state.RowPitch != 0 {
			return ErrInvalidSnapshot
		}
		return nil
	}
	if state.Width <= 0 || state.Height <= 0 || state.BytesPerPixel <= 0 {
		return ErrInvalidSnapshot
	}
	if state.BufferOffset < 0 || state.RowPitch < 0 ||
		state.RowPitch < state.Width*state.BytesPerPixel {
		return ErrInvalidSnapshot
	}

	count := len(state.Segments)
	if state.ReadCursor < 0 || state.ReadCursor > count ||
		state.CommitCursor < 0 || state.CommitCursor > count {
		return ErrInvalidSnapshot
	}

	nextRow := 0
	for i, seg := range state.Segments {
		if seg.Seq != i || seg.Rows <= 0 || seg.StartRow != nextRow {
			return ErrInvalidSnapshot
		}
		if seg.Rows > state.MaxRows {
			return ErrInvalidSnapshot
		}
		wantBytes := seg.Rows*state.RowPitch + state.BufferOffset
		wantOffset := state.BufferOffset + seg.StartRow*state.RowPitch
		if seg.Bytes != wantBytes || seg.Offset != wantOffset || seg.Bytes > state.MaxBytes {
			return ErrInvalidSnapshot
		}
		switch seg.State {
		case SegmentPending, SegmentCommitted:
			if seg.Failure != "" {
				return ErrInvalidSnapshot
			}
		case SegmentFailed:
		default:
			return ErrInvalidSnapshot
		}
		if i < state.CommitCursor {
			if seg.State == SegmentPending {
				return ErrInvalidSnapshot
			}
		} else if seg.State != SegmentPending {
			return ErrInvalidSnapshot
		}
		nextRow += seg.Rows
	}
	if nextRow != state.Height {
		return ErrInvalidSnapshot
	}
	return nil
}
