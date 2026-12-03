package task

import "errors"

// errNotImplemented is returned by every entry point whose behaviour still has
// to be supplied.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrUnknownViewport reports an identifier that the guard does not hold.
	ErrUnknownViewport = errors.New("unknown viewport")
	// ErrDuplicateViewport reports a second registration for an identifier that
	// is already held.
	ErrDuplicateViewport = errors.New("viewport already registered")
	// ErrInvalidRange reports a minimum window depth that is not below the
	// maximum window depth.
	ErrInvalidRange = errors.New("window depth range is inverted")
	// ErrRangeOutOfDomain reports a range endpoint outside the zero-to-one
	// domain shared by every convention.
	ErrRangeOutOfDomain = errors.New("window depth endpoint out of domain")
	// ErrViewportOverlap reports a write interval that collides with an interval
	// already held on the shared depth attachment.
	ErrViewportOverlap = errors.New("viewport write ranges overlap")
	// ErrDepthOutOfDomain reports a clip-space depth outside the zero-to-one
	// range used by the convention.
	ErrDepthOutOfDomain = errors.New("clip-space depth out of domain")
	// ErrNoDepthRange reports a viewport whose depth range has been cleared and
	// therefore holds no write interval.
	ErrNoDepthRange = errors.New("viewport has no depth range")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid depth range snapshot")
)

// DepthConvention names the direction used to map clip-space depth to window
// depth for the shared depth attachment.
type DepthConvention int

const (
	// DepthStandard maps clip-space zero (near) to the minimum window depth and
	// clip-space one (far) to the maximum window depth.
	DepthStandard DepthConvention = iota
	// DepthReverse maps clip-space zero (near) to the maximum window depth and
	// clip-space one (far) to the minimum window depth.
	DepthReverse
)

// ViewportStats summarizes the viewports held by one guard.
type ViewportStats struct {
	Viewports int `json:"viewports"`
	Ranged    int `json:"ranged"`
	Cleared   int `json:"cleared"`
}

// DepthRangeViewportGuard validates the window depth range of every viewport
// that writes into one shared depth attachment and maps clip-space depth into
// those ranges.
type DepthRangeViewportGuard struct {
	convention DepthConvention
}

// NewDepthRangeViewportGuard creates a guard for one shared depth attachment
// under the given channel convention.
func NewDepthRangeViewportGuard(convention DepthConvention) *DepthRangeViewportGuard {
	return &DepthRangeViewportGuard{convention: convention}
}

// AddViewport registers a viewport with its minimum and maximum window depth.
// The identifier must be new and the range must fit the convention domain
// without colliding with an interval already held on the attachment.
func (g *DepthRangeViewportGuard) AddViewport(id string, minDepth, maxDepth float64) error {
	return errNotImplemented
}

// UpdateViewport replaces the window depth range of a registered viewport.
// A rejected update leaves the previous range in place.
func (g *DepthRangeViewportGuard) UpdateViewport(id string, minDepth, maxDepth float64) error {
	return errNotImplemented
}

// RemoveViewport unregisters a viewport and releases the write interval it
// held.
func (g *DepthRangeViewportGuard) RemoveViewport(id string) error {
	return errNotImplemented
}

// MapDepth maps one clip-space depth to the window depth of the viewport.
func (g *DepthRangeViewportGuard) MapDepth(viewportID string, ndcDepth float64) (float64, error) {
	return 0, errNotImplemented
}

// WindowRange reports the minimum and maximum window depth stored for one
// viewport.
func (g *DepthRangeViewportGuard) WindowRange(viewportID string) (float64, float64, error) {
	return 0, 0, errNotImplemented
}

// Overlaps reports whether the write intervals currently held by two viewports
// intersect.
func (g *DepthRangeViewportGuard) Overlaps(a, b string) (bool, error) {
	return false, errNotImplemented
}

// Validate checks that the stored range of one viewport is usable.
func (g *DepthRangeViewportGuard) Validate(viewportID string) error {
	return errNotImplemented
}

// ClearDepth releases the write interval of a viewport while keeping the
// viewport registered.
func (g *DepthRangeViewportGuard) ClearDepth(viewportID string) error {
	return errNotImplemented
}

// Snapshot serializes the convention and the stored viewport ranges.
func (g *DepthRangeViewportGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with the snapshot content.
func (g *DepthRangeViewportGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes registered viewports by range state.
func (g *DepthRangeViewportGuard) Stats() ViewportStats {
	return ViewportStats{}
}
