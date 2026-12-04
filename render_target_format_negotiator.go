package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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
// sampling, storage, resolve and stencil (the depth template component) are
// kept apart; one of them never implies another.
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

const snapshotVersion = 1

// formatRecord is one immutable capability entry. Parameters are fixed at
// registration; changing a format requires removing and re-registering it.
type formatRecord struct {
	name       string
	channels   int
	bits       int
	colorSpace string
	usages     map[string]struct{}
	order      uint64
}

type snapshotEnvelope struct {
	Version int              `json:"version"`
	Formats []snapshotRecord `json:"formats"`
	Stats   NegotiatorStats  `json:"stats"`
}

type snapshotRecord struct {
	Name       string   `json:"name"`
	Channels   int      `json:"channels"`
	Bits       int      `json:"bits"`
	ColorSpace string   `json:"color_space"`
	Usages     []string `json:"usages"`
	Order      uint64   `json:"order"`
}

// RenderTargetFormatNegotiator keeps the capability table of render target
// formats and negotiates a usable format for each request.
type RenderTargetFormatNegotiator struct {
	mu        sync.Mutex
	formats   map[string]*formatRecord
	nextOrder uint64
	stats     NegotiatorStats
}

// NewRenderTargetFormatNegotiator creates an empty capability table.
func NewRenderTargetFormatNegotiator() *RenderTargetFormatNegotiator {
	return &RenderTargetFormatNegotiator{formats: make(map[string]*formatRecord)}
}

func knownUsage(usage string) bool {
	switch usage {
	case UsageColorAttachment, UsageDepthAttachment, UsageSampling,
		UsageStorage, UsageResolve, UsageStencil:
		return true
	default:
		return false
	}
}

func normalizeUsages(usages []string) map[string]struct{} {
	set := make(map[string]struct{}, len(usages))
	for _, usage := range usages {
		set[usage] = struct{}{}
	}
	return set
}

func sortedUsageList(set map[string]struct{}) []string {
	usages := make([]string, 0, len(set))
	for usage := range set {
		usages = append(usages, usage)
	}
	sort.Strings(usages)
	return usages
}

func usageSetsEqual(a, b map[string]struct{}) bool {
	if len(a) != len(b) {
		return false
	}
	for usage := range a {
		if _, ok := b[usage]; !ok {
			return false
		}
	}
	return true
}

func validateRegistration(name string, channels, bits int, usages []string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: format name must not be empty", ErrInvalidRequest)
	}
	if channels <= 0 {
		return fmt.Errorf("%w: channels must be positive, got %d", ErrInvalidRequest, channels)
	}
	if bits <= 0 {
		return fmt.Errorf("%w: bit width must be positive, got %d", ErrInvalidRequest, bits)
	}
	if len(usages) == 0 {
		return fmt.Errorf("%w: at least one usage must be registered", ErrInvalidRequest)
	}
	for _, usage := range usages {
		if !knownUsage(usage) {
			return fmt.Errorf("%w: %q", ErrUsageUnsupported, usage)
		}
	}
	return nil
}

func validateRequest(req FormatRequest) error {
	if req.Channels <= 0 {
		return fmt.Errorf("%w: channels must be positive, got %d", ErrInvalidRequest, req.Channels)
	}
	if req.Bits < 0 {
		return fmt.Errorf("%w: bit width must not be negative, got %d", ErrInvalidRequest, req.Bits)
	}
	if req.Samples <= 0 {
		return fmt.Errorf("%w: sample count must be positive, got %d", ErrInvalidRequest, req.Samples)
	}
	if len(req.Usages) == 0 {
		return fmt.Errorf("%w: usage set must not be empty", ErrInvalidRequest)
	}
	return nil
}

// colorSpaceEligible applies the hard colour-space gate: the request colour
// space must match the format exactly, and only the canonical colour spaces
// known to the negotiator can participate.
func colorSpaceEligible(formatColorSpace, requestColorSpace string) bool {
	if formatColorSpace != ColorSpaceSRGB && formatColorSpace != ColorSpaceLinear {
		return false
	}
	return formatColorSpace == requestColorSpace
}

// fidelityScore ranks candidates. A matching bit width dominates proximity to
// the requested width; the colour-space match and the requested sample count
// are the remaining synthesis components. Every candidate of one request
// shares the colour-space and sample terms, so bit-width alignment is what
// separates candidates at equal registration position.
func fidelityScore(record *formatRecord, req FormatRequest) int {
	score := 0
	if record.bits == req.Bits {
		score += 1000
	} else {
		distance := record.bits - req.Bits
		if distance < 0 {
			distance = -distance
		}
		bitScore := 100 - distance
		if bitScore < 0 {
			bitScore = 0
		}
		score += bitScore
	}
	if record.colorSpace == req.ColorSpace {
		score += 100
	}
	score += req.Samples
	return score
}

func noCandidateError(req FormatRequest, missing []string) error {
	var detail strings.Builder
	detail.WriteString("requested usages [")
	for index, usage := range req.Usages {
		if index > 0 {
			detail.WriteString(", ")
		}
		detail.WriteString(usage)
	}
	detail.WriteString("]")
	if len(missing) > 0 {
		detail.WriteString("; missing capability per usage: ")
		for index, usage := range missing {
			if index > 0 {
				detail.WriteString(", ")
			}
			detail.WriteString(usage)
		}
	} else {
		detail.WriteString("; no registered format covers the complete usage set")
	}
	if req.ColorSpace != "" {
		detail.WriteString("; colour space ")
		detail.WriteString(req.ColorSpace)
	}
	return fmt.Errorf("%w: %s", ErrNoCandidate, detail.String())
}

// collectLocked performs usage/colour-space filtering and deterministic
// ordering in one critical section. Callers must hold n.mu.
func (n *RenderTargetFormatNegotiator) collectLocked(req FormatRequest) ([]FormatChoice, []string) {
	type rankedCandidate struct {
		choice FormatChoice
		score  int
		order  uint64
	}

	providedUsages := make(map[string]struct{})
	for _, record := range n.formats {
		for usage := range record.usages {
			providedUsages[usage] = struct{}{}
		}
	}

	ranked := make([]rankedCandidate, 0, len(n.formats))
	for _, record := range n.formats {
		if !colorSpaceEligible(record.colorSpace, req.ColorSpace) {
			continue
		}
		satisfiesAll := true
		for _, usage := range req.Usages {
			if _, ok := record.usages[usage]; !ok {
				satisfiesAll = false
				break
			}
		}
		if !satisfiesAll {
			continue
		}
		ranked = append(ranked, rankedCandidate{
			choice: FormatChoice{
				Format:     record.name,
				Channels:   record.channels,
				Bits:       record.bits,
				ColorSpace: record.colorSpace,
				Usages:     sortedUsageList(record.usages),
			},
			score: fidelityScore(record, req),
			order: record.order,
		})
	}

	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].order < ranked[j].order
	})

	choices := make([]FormatChoice, len(ranked))
	for index, candidate := range ranked {
		choices[index] = candidate.choice
	}

	missing := make([]string, 0)
	reported := make(map[string]struct{})
	for _, usage := range req.Usages {
		if _, provided := providedUsages[usage]; provided {
			continue
		}
		if _, duplicate := reported[usage]; duplicate {
			continue
		}
		reported[usage] = struct{}{}
		missing = append(missing, usage)
	}
	return choices, missing
}

// RegisterFormat adds one format with its channel count, per-channel bit width,
// colour space and usages. Repeated registration with identical parameters is
// idempotent; a conflicting registration is rejected.
func (n *RenderTargetFormatNegotiator) RegisterFormat(name string, channels, bits int, colorSpace string, usages ...string) error {
	if err := validateRegistration(name, channels, bits, usages); err != nil {
		return err
	}
	incoming := normalizeUsages(usages)

	n.mu.Lock()
	defer n.mu.Unlock()
	if n.formats == nil {
		n.formats = make(map[string]*formatRecord)
	}
	if existing, ok := n.formats[name]; ok {
		if existing.channels == channels &&
			existing.bits == bits &&
			existing.colorSpace == colorSpace &&
			usageSetsEqual(existing.usages, incoming) {
			return nil
		}
		return fmt.Errorf("%w: %q", ErrFormatConflict, name)
	}

	n.nextOrder++
	n.formats[name] = &formatRecord{
		name:       name,
		channels:   channels,
		bits:       bits,
		colorSpace: colorSpace,
		usages:     incoming,
		order:      n.nextOrder,
	}
	return nil
}

// Negotiate returns the highest fidelity format whose registered usages cover
// every usage of the request.
func (n *RenderTargetFormatNegotiator) Negotiate(req FormatRequest) (FormatChoice, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if err := validateRequest(req); err != nil {
		n.stats.InvalidRequests++
		return FormatChoice{}, err
	}

	choices, missing := n.collectLocked(req)
	if len(choices) == 0 {
		n.stats.NoCandidate++
		return FormatChoice{}, noCandidateError(req, missing)
	}

	n.stats.Negotiations++
	return choices[0], nil
}

// Candidates lists every format that satisfies the request, ordered by
// fidelity and then by registration order.
func (n *RenderTargetFormatNegotiator) Candidates(req FormatRequest) ([]FormatChoice, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if err := validateRequest(req); err != nil {
		n.stats.InvalidRequests++
		return nil, err
	}

	choices, missing := n.collectLocked(req)
	if len(choices) == 0 {
		n.stats.NoCandidate++
		return nil, noCandidateError(req, missing)
	}
	return choices, nil
}

// Select returns only the format name of the negotiated choice. It agrees with
// Negotiate for every request.
func (n *RenderTargetFormatNegotiator) Select(req FormatRequest) (string, error) {
	choice, err := n.Negotiate(req)
	if err != nil {
		return "", err
	}
	return choice.Format, nil
}

// Explain reports the channel count, bit width, colour space and registered
// usages of one format.
func (n *RenderTargetFormatNegotiator) Explain(format string) (FormatView, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	record, ok := n.formats[format]
	if !ok {
		n.stats.UnknownFormats++
		return FormatView{}, fmt.Errorf("%w: %q", ErrUnknownFormat, format)
	}
	return FormatView{
		Name:       record.name,
		Channels:   record.channels,
		Bits:       record.bits,
		ColorSpace: record.colorSpace,
		Usages:     sortedUsageList(record.usages),
	}, nil
}

// Supports reports whether a format registered the given usage itself.
func (n *RenderTargetFormatNegotiator) Supports(format, usage string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()

	record, ok := n.formats[format]
	if !ok {
		return false
	}
	_, registered := record.usages[usage]
	return registered
}

// RemoveFormat drops one registered format; later negotiations no longer see
// it.
func (n *RenderTargetFormatNegotiator) RemoveFormat(name string) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	if _, ok := n.formats[name]; !ok {
		n.stats.UnknownFormats++
		return fmt.Errorf("%w: %q", ErrUnknownFormat, name)
	}
	delete(n.formats, name)
	return nil
}

// Snapshot serializes the format registrations, usage sets, registration order
// and counters.
func (n *RenderTargetFormatNegotiator) Snapshot() ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	formats := make([]snapshotRecord, 0, len(n.formats))
	for _, record := range n.formats {
		formats = append(formats, snapshotRecord{
			Name:       record.name,
			Channels:   record.channels,
			Bits:       record.bits,
			ColorSpace: record.colorSpace,
			Usages:     sortedUsageList(record.usages),
			Order:      record.order,
		})
	}
	sort.Slice(formats, func(i, j int) bool {
		return formats[i].Order < formats[j].Order
	})

	payload, err := json.Marshal(snapshotEnvelope{
		Version: snapshotVersion,
		Formats: formats,
		Stats:   n.stats,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	return payload, nil
}

// Restore replaces the capability table with snapshot content. Corrupt data is
// rejected without touching the current table.
func (n *RenderTargetFormatNegotiator) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	if envelope.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrInvalidSnapshot, envelope.Version)
	}

	rebuilt := make(map[string]*formatRecord, len(envelope.Formats))
	orders := make(map[uint64]struct{}, len(envelope.Formats))
	var nextOrder uint64
	for _, item := range envelope.Formats {
		if item.Name == "" || item.Channels <= 0 || item.Bits <= 0 || len(item.Usages) == 0 {
			return fmt.Errorf("%w: record for %q is incomplete", ErrInvalidSnapshot, item.Name)
		}
		if item.Order == 0 {
			return fmt.Errorf("%w: record for %q is missing its registration order", ErrInvalidSnapshot, item.Name)
		}
		if _, duplicate := orders[item.Order]; duplicate {
			return fmt.Errorf("%w: duplicated registration order %d", ErrInvalidSnapshot, item.Order)
		}
		orders[item.Order] = struct{}{}

		usages := make(map[string]struct{}, len(item.Usages))
		for _, usage := range item.Usages {
			if !knownUsage(usage) {
				return fmt.Errorf("%w: record for %q contains unknown usage %q", ErrInvalidSnapshot, item.Name, usage)
			}
			if _, duplicate := usages[usage]; duplicate {
				return fmt.Errorf("%w: record for %q duplicates usage %q", ErrInvalidSnapshot, item.Name, usage)
			}
			usages[usage] = struct{}{}
		}
		if _, duplicate := rebuilt[item.Name]; duplicate {
			return fmt.Errorf("%w: duplicated format %q", ErrInvalidSnapshot, item.Name)
		}

		rebuilt[item.Name] = &formatRecord{
			name:       item.Name,
			channels:   item.Channels,
			bits:       item.Bits,
			colorSpace: item.ColorSpace,
			usages:     usages,
			order:      item.Order,
		}
		if item.Order > nextOrder {
			nextOrder = item.Order
		}
	}

	stats := envelope.Stats
	if stats.Negotiations < 0 || stats.NoCandidate < 0 ||
		stats.InvalidRequests < 0 || stats.UnknownFormats < 0 {
		return fmt.Errorf("%w: counters must not be negative", ErrInvalidSnapshot)
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	n.formats = rebuilt
	n.nextOrder = nextOrder
	n.stats = stats
	return nil
}

// Stats reports the negotiation and rejection counters.
func (n *RenderTargetFormatNegotiator) Stats() NegotiatorStats {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.stats
}
