package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrUnknownResource reports a resource id that was never created.
	ErrUnknownResource = errors.New("render target resource is not registered")
	// ErrUnknownView reports a view id that was never declared.
	ErrUnknownView = errors.New("render target view is not registered")
	// ErrFormatFamilyMismatch reports a view format that does not belong to the
	// compatible family of the resource base format.
	ErrFormatFamilyMismatch = errors.New("view format is outside the base format family")
	// ErrUsageNotAllowed reports a usage declaration that the resource usage
	// mask does not allow.
	ErrUsageNotAllowed = errors.New("usage bit is not allowed by the resource mask")
	// ErrWriteConflict reports a second write view on one resource, or a read
	// view that would overlap a bound write view on the same storage.
	ErrWriteConflict = errors.New("resource already has a conflicting write view")
	// ErrAspectMismatch reports a depth or stencil view whose component
	// declaration differs from the resource base format.
	ErrAspectMismatch = errors.New("depth or stencil components do not match the resource")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid view compatibility snapshot")
)

// Usage bits are declared by a resource usage mask and repeated by every view.
// A view that sets any attachment bit is a write view; a view that only samples
// is a read-only view.
const (
	UsageColor   uint32 = 1 << 0
	UsageDepth   uint32 = 1 << 1
	UsageStencil uint32 = 1 << 2
	UsageSample  uint32 = 1 << 3
)

// ViewStats summarizes the resources, views and bindings held by one
// RenderTargetViewCompat.
type ViewStats struct {
	Resources int
	Views     int
	Bound     int
	Writers   int
	Readers   int
	Conflicts int
}

// resourceRecord is one render target resource: a base format plus the usage
// mask every view on it must stay inside.
type resourceRecord struct {
	ID         string
	BaseFormat string
	UsageMask  uint32
}

// viewRecord is one declared view: a target format and usage over a resource.
type viewRecord struct {
	ID         string
	ResourceID string
	Format     string
	Usage      uint32
}

// RenderTargetViewCompat owns render target resources and the views declared
// over them. A resource carries a base format and a usage mask; a view carries
// its own target format and usage. Read-only views may share a resource while
// at most one write view may be bound at a time.
type RenderTargetViewCompat struct {
	mu        sync.RWMutex
	resources map[string]resourceRecord
	views     map[string]viewRecord
	bindings  map[string]map[int]struct{}
}

// NewRenderTargetViewCompat creates an empty view compatibility validator.
func NewRenderTargetViewCompat() *RenderTargetViewCompat {
	return &RenderTargetViewCompat{
		resources: make(map[string]resourceRecord),
		views:     make(map[string]viewRecord),
		bindings:  make(map[string]map[int]struct{}),
	}
}

// CreateResource registers a render target resource with a base format and the
// usage mask that views on it may declare.
func (r *RenderTargetViewCompat) CreateResource(id, baseFormat string, usageMask uint32) error {
	return errNotImplemented
}

// CreateView declares a view on a resource after checking that the view format
// stays inside the base format family, that the usage is allowed by the
// resource mask and that depth and stencil components match the resource.
func (r *RenderTargetViewCompat) CreateView(viewID, resourceID, format string, usage uint32) error {
	return errNotImplemented
}

// Bind attaches a view to a slot. A second write view on the same resource, or
// a read view that overlaps a bound write view, is rejected.
func (r *RenderTargetViewCompat) Bind(viewID string, slot int) error {
	return errNotImplemented
}

// Unbind removes every binding of a view. Unbinding a view without a binding
// succeeds and changes nothing.
func (r *RenderTargetViewCompat) Unbind(viewID string) error {
	return errNotImplemented
}

// Validate re-checks one declared view against its resource.
func (r *RenderTargetViewCompat) Validate(viewID string) error {
	return errNotImplemented
}

// Conflicts reports the views on a resource that currently hold or cause a
// write conflict.
func (r *RenderTargetViewCompat) Conflicts(resourceID string) []string {
	return nil
}

// Views lists every view declared on a resource.
func (r *RenderTargetViewCompat) Views(resourceID string) []string {
	return nil
}

// ReadOnlyViews lists the views declared on a resource that only sample.
func (r *RenderTargetViewCompat) ReadOnlyViews(resourceID string) []string {
	return nil
}

// Stats summarizes resources, views, bindings and conflicts.
func (r *RenderTargetViewCompat) Stats() ViewStats {
	return ViewStats{}
}

// Snapshot serializes every resource, view declaration and binding.
func (r *RenderTargetViewCompat) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the held resources, views and bindings with snapshot data.
func (r *RenderTargetViewCompat) Restore(data []byte) error {
	return errNotImplemented
}
