package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	maxRows  int
	maxBytes int
}

// NewUploadRowBandPlanner creates a planner with a row cap and a byte cap per
// band.
func NewUploadRowBandPlanner(maxRows, maxBytes int) (*UploadRowBandPlanner, error) {
	return &UploadRowBandPlanner{maxRows: maxRows, maxBytes: maxBytes}, nil
}

// Plan splits the region into consecutive row bands.
func (p *UploadRowBandPlanner) Plan(width, height, bytesPerPixel, bufferOffset, rowPitch int) error {
	return errNotImplemented
}

// Segments returns the planned band table.
func (p *UploadRowBandPlanner) Segments() []Segment {
	return nil
}

// Next returns the next band in plan order.
func (p *UploadRowBandPlanner) Next() (Segment, error) {
	return Segment{}, errNotImplemented
}

// Commit marks the next band as done.
func (p *UploadRowBandPlanner) Commit(seq int) error {
	return errNotImplemented
}

// Fail records a failure for the current pending band.
func (p *UploadRowBandPlanner) Fail(seq int, reason string) error {
	return errNotImplemented
}

// Remaining reports how many rows still sit in pending bands.
func (p *UploadRowBandPlanner) Remaining() int {
	return 0
}

// Bytes reports the byte size of one band.
func (p *UploadRowBandPlanner) Bytes(seq int) (int, error) {
	return 0, errNotImplemented
}

// Stats summarizes bands, commit progress and remaining rows.
func (p *UploadRowBandPlanner) Stats() PlanStats {
	return PlanStats{}
}

// Snapshot copies the band table, commit progress and failure records.
func (p *UploadRowBandPlanner) Snapshot() (BandState, error) {
	return BandState{}, errNotImplemented
}

// Restore replaces the planner with a snapshot.
func (p *UploadRowBandPlanner) Restore(state BandState) error {
	return errNotImplemented
}
