package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrUnknownFormat reports a format name that is not registered in the
	// capability table.
	ErrUnknownFormat = errors.New("format is not registered")
	// ErrNoCandidate reports that no registered format satisfies every
	// requested usage.
	ErrNoCandidate = errors.New("no candidate format satisfies the request")
	// ErrInvalidRequest reports a request whose channel count, bit width,
	// sample count or usage set cannot be negotiated.
	ErrInvalidRequest = errors.New("invalid format request")
	// ErrUsageUnsupported reports a usage name outside the capability table's
	// fixed usage vocabulary.
	ErrUsageUnsupported = errors.New("usage is not supported by the negotiator")
	// ErrFormatConflict reports a second registration of an existing format
	// name with different parameters.
	ErrFormatConflict = errors.New("format is already registered with different parameters")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid negotiator snapshot")
)

// Usage names registered with a format. Colour attachment, depth attachment,
// sampling, storage, resolve and stencil are kept apart; one of them never
// implies another.
const (
	UsageColorAttachment = "color-attachment"
	UsageDepthAttachment = "depth-attachment"
	UsageSampling        = "sampling"
	UsageStorage         = "storage"
	UsageResolve         = "resolve"
	UsageStencil         = "stencil"
)

// Colour space names used by formats and requests.
const (
	ColorSpaceSRGB   = "srgb"
	ColorSpaceLinear = "linear"
)

// FormatRequest is one render target request: the wanted channel count, bit
// width, colour space, sample count and the usages the target must provide.
type FormatRequest struct {
	Channels   int
	Bits       int
	ColorSpace string
	Samples    int
	Usages     []string
}

// FormatChoice is the complete result of a successful negotiation.
type FormatChoice struct {
	Format     string
	Channels   int
	Bits       int
	ColorSpace string
	Usages     []string
}

// FormatView describes one registered format.
type FormatView struct {
	Name       string
	Channels   int
	Bits       int
	ColorSpace string
	Usages     []string
}

// NegotiatorStats summarizes negotiations and rejections. Counters only grow.
type NegotiatorStats struct {
	Negotiations    int
	NoCandidate     int
	InvalidRequests int
	UnknownFormats  int
}

// RenderTargetFormatNegotiator keeps the capability table of render target
// formats and negotiates a usable format for each request.
type RenderTargetFormatNegotiator struct {
	mu sync.Mutex
}

// NewRenderTargetFormatNegotiator creates an empty capability table.
func NewRenderTargetFormatNegotiator() *RenderTargetFormatNegotiator {
	return &RenderTargetFormatNegotiator{}
}

// RegisterFormat adds one format with its channel count, per-channel bit width,
// colour space and usages. Repeated registration with identical parameters is
// idempotent; a conflicting registration is rejected.
func (n *RenderTargetFormatNegotiator) RegisterFormat(name string, channels, bits int, colorSpace string, usages ...string) error {
	return errNotImplemented
}

// Negotiate returns the highest fidelity format whose registered usages cover
// every usage of the request.
func (n *RenderTargetFormatNegotiator) Negotiate(req FormatRequest) (FormatChoice, error) {
	return FormatChoice{}, errNotImplemented
}

// Candidates lists every format that satisfies the request, ordered by
// fidelity and then by registration order.
func (n *RenderTargetFormatNegotiator) Candidates(req FormatRequest) ([]FormatChoice, error) {
	return nil, errNotImplemented
}

// Select returns only the format name of the negotiated choice. It agrees with
// Negotiate for every request.
func (n *RenderTargetFormatNegotiator) Select(req FormatRequest) (string, error) {
	return "", errNotImplemented
}

// Explain reports the channel count, bit width, colour space and registered
// usages of one format.
func (n *RenderTargetFormatNegotiator) Explain(format string) (FormatView, error) {
	return FormatView{}, errNotImplemented
}

// Supports reports whether a format registered the given usage itself.
func (n *RenderTargetFormatNegotiator) Supports(format, usage string) bool {
	return false
}

// RemoveFormat drops one registered format; later negotiations no longer see
// it.
func (n *RenderTargetFormatNegotiator) RemoveFormat(name string) error {
	return errNotImplemented
}

// Snapshot serializes the format registrations, usage sets, registration order
// and counters.
func (n *RenderTargetFormatNegotiator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the capability table with snapshot content. Corrupt data is
// rejected without touching the current table.
func (n *RenderTargetFormatNegotiator) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the negotiation and rejection counters.
func (n *RenderTargetFormatNegotiator) Stats() NegotiatorStats {
	return NegotiatorStats{}
}
