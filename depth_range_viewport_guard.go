package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

var (
	// ErrUnknownViewport reports an identifier that the guard does not hold.
	ErrUnknownViewport = errors.New("unknown viewport")
	// ErrDuplicateViewport reports a second registration for an identifier that
	// is already held.
	ErrDuplicateViewport = errors.New("viewport already registered")
	// ErrInvalidRange reports a minimum window depth that is greater than the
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

type viewportRange struct {
	minDepth float64
	maxDepth float64
	hasRange bool
}

// DepthRangeViewportGuard validates the window depth range of every viewport
// that writes into one shared depth attachment and maps clip-space depth into
// those ranges.
type DepthRangeViewportGuard struct {
	mu         sync.RWMutex
	convention DepthConvention
	viewports  map[string]viewportRange
}

// NewDepthRangeViewportGuard creates a guard for one shared depth attachment
// under the given channel convention.
func NewDepthRangeViewportGuard(convention DepthConvention) *DepthRangeViewportGuard {
	if !validConvention(convention) {
		convention = DepthStandard
	}
	return &DepthRangeViewportGuard{
		convention: convention,
		viewports:  make(map[string]viewportRange),
	}
}

// AddViewport registers a viewport with its minimum and maximum window depth.
// The identifier must be new and the range must fit the convention domain
// without colliding with an interval already held on the attachment.
func (g *DepthRangeViewportGuard) AddViewport(id string, minDepth, maxDepth float64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.viewports[id]; exists {
		return ErrDuplicateViewport
	}
	if err := validateWindowRange(minDepth, maxDepth); err != nil {
		return err
	}
	for otherID, current := range g.viewports {
		if otherID == id || !current.hasRange {
			continue
		}
		if rangesOverlap(minDepth, maxDepth, current.minDepth, current.maxDepth) {
			return ErrViewportOverlap
		}
	}
	if g.viewports == nil {
		g.viewports = make(map[string]viewportRange)
	}
	g.viewports[id] = viewportRange{
		minDepth: minDepth,
		maxDepth: maxDepth,
		hasRange: true,
	}
	return nil
}

// UpdateViewport replaces the window depth range of a registered viewport.
// A rejected update leaves the previous range in place.
func (g *DepthRangeViewportGuard) UpdateViewport(id string, minDepth, maxDepth float64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	current, exists := g.viewports[id]
	if !exists {
		return ErrUnknownViewport
	}
	if err := validateWindowRange(minDepth, maxDepth); err != nil {
		return err
	}
	for otherID, other := range g.viewports {
		if otherID == id || !other.hasRange {
			continue
		}
		if rangesOverlap(minDepth, maxDepth, other.minDepth, other.maxDepth) {
			return ErrViewportOverlap
		}
	}
	current.minDepth = minDepth
	current.maxDepth = maxDepth
	current.hasRange = true
	g.viewports[id] = current
	return nil
}

// RemoveViewport unregisters a viewport and releases the write interval it
// held.
func (g *DepthRangeViewportGuard) RemoveViewport(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.viewports[id]; !exists {
		return ErrUnknownViewport
	}
	delete(g.viewports, id)
	return nil
}

// MapDepth maps one clip-space depth to the window depth of the viewport.
func (g *DepthRangeViewportGuard) MapDepth(viewportID string, ndcDepth float64) (float64, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	current, exists := g.viewports[viewportID]
	if !exists {
		return 0, ErrUnknownViewport
	}
	if !current.hasRange {
		return 0, ErrNoDepthRange
	}
	if !(ndcDepth >= 0 && ndcDepth <= 1) {
		return 0, ErrDepthOutOfDomain
	}

	span := current.maxDepth - current.minDepth
	if g.convention == DepthReverse {
		switch ndcDepth {
		case 0:
			return current.maxDepth, nil
		case 1:
			return current.minDepth, nil
		default:
			return current.maxDepth - ndcDepth*span, nil
		}
	}
	switch ndcDepth {
	case 0:
		return current.minDepth, nil
	case 1:
		return current.maxDepth, nil
	default:
		return current.minDepth + ndcDepth*span, nil
	}
}

// WindowRange reports the minimum and maximum window depth stored for one
// viewport.
func (g *DepthRangeViewportGuard) WindowRange(viewportID string) (float64, float64, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	current, exists := g.viewports[viewportID]
	if !exists {
		return 0, 0, ErrUnknownViewport
	}
	if !current.hasRange {
		return 0, 0, ErrNoDepthRange
	}
	return current.minDepth, current.maxDepth, nil
}

// Overlaps reports whether the write intervals currently held by two viewports
// intersect.
func (g *DepthRangeViewportGuard) Overlaps(a, b string) (bool, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	first, firstExists := g.viewports[a]
	if !firstExists {
		return false, ErrUnknownViewport
	}
	second, secondExists := g.viewports[b]
	if !secondExists {
		return false, ErrUnknownViewport
	}
	if !first.hasRange || !second.hasRange {
		return false, nil
	}
	if a == b {
		return true, nil
	}
	return rangesOverlap(first.minDepth, first.maxDepth, second.minDepth, second.maxDepth), nil
}

// Validate checks that the stored range of one viewport is usable.
func (g *DepthRangeViewportGuard) Validate(viewportID string) error {
	g.mu.RLock()
	defer g.mu.RUnlock()

	current, exists := g.viewports[viewportID]
	if !exists {
		return ErrUnknownViewport
	}
	if !current.hasRange {
		return ErrNoDepthRange
	}
	return validateWindowRange(current.minDepth, current.maxDepth)
}

// ClearDepth releases the write interval of a viewport while keeping the
// viewport registered.
func (g *DepthRangeViewportGuard) ClearDepth(viewportID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	current, exists := g.viewports[viewportID]
	if !exists {
		return ErrUnknownViewport
	}
	if !current.hasRange {
		return nil
	}
	current.hasRange = false
	current.minDepth = 0
	current.maxDepth = 0
	g.viewports[viewportID] = current
	return nil
}

type snapshotDocument struct {
	Version            int                `json:"version"`
	Convention         DepthConvention    `json:"convention"`
	Viewports          []snapshotViewport `json:"viewports"`
	AttachmentOccupied bool               `json:"attachmentOccupied"`
}

type snapshotViewport struct {
	ID                 string  `json:"id"`
	MinDepth           float64 `json:"minDepth"`
	MaxDepth           float64 `json:"maxDepth"`
	HasRange           bool    `json:"hasRange"`
	OccupiesAttachment bool    `json:"occupiesAttachment"`
}

type snapshotDocumentPayload struct {
	Version            *int                       `json:"version"`
	Convention         *DepthConvention           `json:"convention"`
	Viewports          *[]snapshotViewportPayload `json:"viewports"`
	AttachmentOccupied *bool                      `json:"attachmentOccupied"`
}

type snapshotViewportPayload struct {
	ID                 *string  `json:"id"`
	MinDepth           *float64 `json:"minDepth"`
	MaxDepth           *float64 `json:"maxDepth"`
	HasRange           *bool    `json:"hasRange"`
	OccupiesAttachment *bool    `json:"occupiesAttachment"`
}

const snapshotVersion = 1

// Snapshot serializes the convention and the stored viewport ranges.
func (g *DepthRangeViewportGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ids := make([]string, 0, len(g.viewports))
	for id := range g.viewports {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	viewports := make([]snapshotViewport, 0, len(ids))
	attachmentOccupied := false
	for _, id := range ids {
		current := g.viewports[id]
		entry := snapshotViewport{
			ID:                 id,
			HasRange:           current.hasRange,
			OccupiesAttachment: current.hasRange,
		}
		if current.hasRange {
			entry.MinDepth = current.minDepth
			entry.MaxDepth = current.maxDepth
			attachmentOccupied = true
		}
		viewports = append(viewports, entry)
	}

	document := snapshotDocument{
		Version:            snapshotVersion,
		Convention:         g.convention,
		Viewports:          viewports,
		AttachmentOccupied: attachmentOccupied,
	}
	return json.Marshal(document)
}

// Restore replaces the guard state with the snapshot content.
func (g *DepthRangeViewportGuard) Restore(data []byte) error {
	viewports, convention, err := decodeSnapshot(data)
	if err != nil {
		return ErrInvalidSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.convention = convention
	g.viewports = viewports
	return nil
}

// Stats summarizes registered viewports by range state.
func (g *DepthRangeViewportGuard) Stats() ViewportStats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	stats := ViewportStats{Viewports: len(g.viewports)}
	for _, current := range g.viewports {
		if current.hasRange {
			stats.Ranged++
		} else {
			stats.Cleared++
		}
	}
	return stats
}

func validateWindowRange(minDepth, maxDepth float64) error {
	if !(minDepth >= 0 && minDepth <= 1) || !(maxDepth >= 0 && maxDepth <= 1) {
		return ErrRangeOutOfDomain
	}
	if minDepth > maxDepth {
		return ErrInvalidRange
	}
	return nil
}

func rangesOverlap(firstMin, firstMax, secondMin, secondMax float64) bool {
	return firstMin <= secondMax && secondMin <= firstMax
}

func validConvention(convention DepthConvention) bool {
	return convention == DepthStandard || convention == DepthReverse
}

func decodeSnapshot(data []byte) (map[string]viewportRange, DepthConvention, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var document snapshotDocumentPayload
	if err := decoder.Decode(&document); err != nil {
		return nil, 0, ErrInvalidSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, 0, ErrInvalidSnapshot
	}
	if document.Version == nil || document.Convention == nil ||
		document.Viewports == nil || document.AttachmentOccupied == nil {
		return nil, 0, ErrInvalidSnapshot
	}
	if *document.Version != snapshotVersion || !validConvention(*document.Convention) {
		return nil, 0, ErrInvalidSnapshot
	}

	viewports := make(map[string]viewportRange, len(*document.Viewports))
	anyOccupied := false
	for _, entry := range *document.Viewports {
		if entry.ID == nil || entry.MinDepth == nil || entry.MaxDepth == nil ||
			entry.HasRange == nil || entry.OccupiesAttachment == nil {
			return nil, 0, ErrInvalidSnapshot
		}
		if _, duplicate := viewports[*entry.ID]; duplicate {
			return nil, 0, ErrInvalidSnapshot
		}

		hasRange := *entry.HasRange
		occupiesAttachment := *entry.OccupiesAttachment
		if hasRange != occupiesAttachment {
			return nil, 0, ErrInvalidSnapshot
		}
		if !hasRange {
			if *entry.MinDepth != 0 || *entry.MaxDepth != 0 {
				return nil, 0, ErrInvalidSnapshot
			}
			viewports[*entry.ID] = viewportRange{}
			continue
		}
		if err := validateWindowRange(*entry.MinDepth, *entry.MaxDepth); err != nil {
			return nil, 0, ErrInvalidSnapshot
		}
		for _, occupied := range viewports {
			if occupied.hasRange &&
				rangesOverlap(*entry.MinDepth, *entry.MaxDepth, occupied.minDepth, occupied.maxDepth) {
				return nil, 0, ErrInvalidSnapshot
			}
		}
		viewports[*entry.ID] = viewportRange{
			minDepth: *entry.MinDepth,
			maxDepth: *entry.MaxDepth,
			hasRange: true,
		}
		anyOccupied = true
	}
	if anyOccupied != *document.AttachmentOccupied {
		return nil, 0, ErrInvalidSnapshot
	}
	return viewports, *document.Convention, nil
}
