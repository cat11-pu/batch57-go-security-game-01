package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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
// A view that sets any attachment bit is a write view; a view that only
// samples is a read-only view.
const (
	UsageColor   uint32 = 1 << 0
	UsageDepth   uint32 = 1 << 1
	UsageStencil uint32 = 1 << 2
	UsageSample  uint32 = 1 << 3

	knownUsageMask = UsageColor | UsageDepth | UsageStencil | UsageSample

	snapshotMagic   = "gsb/batch57-go-game-render-18/rtvc"
	snapshotVersion = 1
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
	mu            sync.RWMutex
	resources     map[string]resourceRecord
	resourceOrder []string
	views         map[string]viewRecord
	viewOrder     []string
	bindings      map[string]map[int]struct{}
}

// NewRenderTargetViewCompat creates an empty view compatibility validator.
func NewRenderTargetViewCompat() *RenderTargetViewCompat {
	return &RenderTargetViewCompat{
		resources: make(map[string]resourceRecord),
		views:     make(map[string]viewRecord),
		bindings:  make(map[string]map[int]struct{}),
	}
}

func (r *RenderTargetViewCompat) ensureLocked() {
	if r.resources == nil {
		r.resources = make(map[string]resourceRecord)
	}
	if r.views == nil {
		r.views = make(map[string]viewRecord)
	}
	if r.bindings == nil {
		r.bindings = make(map[string]map[int]struct{})
	}
}

// formatClass is the broad storage class a format belongs to. The class is the
// outermost compatibility boundary: colour storage never shares a family with
// depth/stencil storage.
type formatClass int

const (
	formatOpaque formatClass = iota
	formatColor
	formatDepth
)

// componentDecl describes one depth or stencil component declaration: its bit
// width and numeric encoding (for example 32-bit float versus 24-bit unorm).
type componentDecl struct {
	Bits     int
	Encoding string
}

// formatSpec is the structural parsing of a format token.
type formatSpec struct {
	Raw      string
	Class    formatClass
	Family   string
	Order    string
	ChanBits int
	Encoding string
	Depth    *componentDecl
	Stencil  *componentDecl
}

// parseFormat turns a render-format token into its structural description. The
// grammar covers the colour tokens (rgba8_unorm, bgra8_unorm, rgba8_srgb,
// rgba16_float, ...) and the depth/stencil tokens (d16_unorm, d24_unorm_s8,
// d32_float, s8_uint, ...). Unknown tokens fall back to an opaque family that
// only matches the identical token, so validation never depends on a fixed
// input list.
func parseFormat(raw string) formatSpec {
	token := strings.ToLower(strings.TrimSpace(raw))
	if spec, ok := parseDepthFormat(token, raw); ok {
		return spec
	}
	if spec, ok := parseColorFormat(token, raw); ok {
		return spec
	}
	return formatSpec{Raw: token, Class: formatOpaque, Family: "raw:" + token}
}

func parseDepthFormat(token, raw string) (formatSpec, bool) {
	if strings.HasPrefix(token, "s") {
		if bits, enc, ok := parseLeadingComponent(token[1:]); ok {
			return formatSpec{
				Raw: raw, Class: formatDepth, Family: "depth",
				Stencil: &componentDecl{Bits: bits, Encoding: enc},
			}, true
		}
	}
	if !strings.HasPrefix(token, "d") || len(token) < 2 {
		return formatSpec{}, false
	}
	parts := strings.Split(token[1:], "_")
	if len(parts) < 2 {
		return formatSpec{}, false
	}
	depthBits, err := strconv.Atoi(parts[0])
	if err != nil || depthBits <= 0 {
		return formatSpec{}, false
	}
	spec := formatSpec{
		Raw: raw, Class: formatDepth, Family: "depth",
		Depth: &componentDecl{Bits: depthBits, Encoding: parts[1]},
	}
	for i := 2; i < len(parts); i++ {
		part := parts[i]
		if !strings.HasPrefix(part, "s") {
			continue
		}
		stencilBits, convErr := strconv.Atoi(part[1:])
		if convErr != nil || stencilBits <= 0 {
			continue
		}
		encoding := "uint"
		if i+1 < len(parts) {
			encoding = parts[i+1]
		}
		spec.Stencil = &componentDecl{Bits: stencilBits, Encoding: encoding}
		break
	}
	return spec, true
}

func parseColorFormat(token, raw string) (formatSpec, bool) {
	orders := []string{"rgba", "bgra", "argb", "abgr", "rgb", "bgr"}
	for _, order := range orders {
		if !strings.HasPrefix(token, order) {
			continue
		}
		rest := token[len(order):]
		bits, consumed, ok := parseLeadingInt(rest)
		if !ok || bits <= 0 {
			continue
		}
		encoding := "unorm"
		tail := rest[consumed:]
		if strings.HasPrefix(tail, "_") && tail[1:] != "" {
			encoding = tail[1:]
		}
		return formatSpec{
			Raw:      raw,
			Class:    formatColor,
			Family:   "color:" + order + ":" + strconv.Itoa(bits),
			Order:    order,
			ChanBits: bits,
			Encoding: encoding,
		}, true
	}
	return formatSpec{}, false
}

// parseLeadingInt reads a leading decimal integer and reports how many bytes
// were consumed.
func parseLeadingInt(s string) (value int, consumed int, ok bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, 0, false
	}
	value, err := strconv.Atoi(s[:i])
	if err != nil {
		return 0, 0, false
	}
	return value, i, true
}

// parseLeadingComponent parses "<bits>[_<encoding>]" used by stencil tokens.
func parseLeadingComponent(s string) (bits int, encoding string, ok bool) {
	value, consumed, ok := parseLeadingInt(s)
	if !ok {
		return 0, "", false
	}
	encoding = "uint"
	tail := s[consumed:]
	if strings.HasPrefix(tail, "_") && tail[1:] != "" {
		encoding = tail[1:]
	}
	return value, encoding, true
}

// sameFamily reports whether two formats share a compatible storage family.
// For colour formats the channel order and per-channel width define the
// family; the transfer encoding (unorm versus sRGB) is deliberately not part
// of the key because linear and sRGB views alias the same storage with
// automatic conversion. Depth and stencil formats share one broad depth
// family; their precise components are checked separately by
// checkViewCompat.
func sameFamily(base, view formatSpec) bool {
	if base.Class == formatOpaque || view.Class == formatOpaque {
		return base.Raw == view.Raw
	}
	return base.Class == view.Class && base.Family == view.Family
}

func componentsMatch(base, view *componentDecl) bool {
	if base == nil || view == nil {
		return base == nil && view == nil
	}
	return base.Bits == view.Bits && base.Encoding == view.Encoding
}

// checkViewCompat runs the three creation-time checks for one declared view:
// format family, usage mask and depth/stencil component identity.
func checkViewCompat(resource resourceRecord, view viewRecord) error {
	base := parseFormat(resource.BaseFormat)
	declared := parseFormat(view.Format)
	if !sameFamily(base, declared) {
		return ErrFormatFamilyMismatch
	}
	if view.Usage == 0 || view.Usage&^knownUsageMask != 0 || view.Usage&^resource.UsageMask != 0 {
		return ErrUsageNotAllowed
	}
	if view.Usage&UsageDepth != 0 && !componentsMatch(base.Depth, declared.Depth) {
		return ErrAspectMismatch
	}
	if view.Usage&UsageStencil != 0 && !componentsMatch(base.Stencil, declared.Stencil) {
		return ErrAspectMismatch
	}
	return nil
}

// isWriteUsage reports whether a usage declaration drives an attachment write
// (colour, depth or stencil). A usage that only carries Sample is read-only.
func isWriteUsage(usage uint32) bool {
	return usage&(UsageColor|UsageDepth|UsageStencil) != 0
}

// writeReadOverlap reports whether a bound writer and a bound reader would
// touch the same storage. Colour views overlap whenever they share a family
// (this covers identical formats and the linear/sRGB alias pair). Depth and
// stencil components are matched exactly at view creation, and a depth
// read-only view is allowed to coexist with a write view, so depth pairs do
// not raise a bind conflict here.
func writeReadOverlap(writer, reader viewRecord) bool {
	writerFormat := parseFormat(writer.Format)
	readerFormat := parseFormat(reader.Format)
	if writerFormat.Class == formatDepth || readerFormat.Class == formatDepth {
		return false
	}
	return sameFamily(writerFormat, readerFormat)
}

// bindPairConflict evaluates one candidate view against one already bound
// view on the same resource. The returned error wraps ErrWriteConflict and
// names the incumbent view that blocks the candidate.
func bindPairConflict(candidate, incumbent viewRecord) error {
	candidateWrites := isWriteUsage(candidate.Usage)
	incumbentWrites := isWriteUsage(incumbent.Usage)
	switch {
	case candidateWrites && incumbentWrites:
		return fmt.Errorf("%w: view %q conflicts with already bound write view %q on resource %q",
			ErrWriteConflict, candidate.ID, incumbent.ID, candidate.ResourceID)
	case candidateWrites != incumbentWrites && writeReadOverlap(candidate, incumbent):
		return fmt.Errorf("%w: view %q overlaps bound view %q on resource %q",
			ErrWriteConflict, candidate.ID, incumbent.ID, candidate.ResourceID)
	default:
		return nil
	}
}

// CreateResource registers a render target resource with a base format and the
// usage mask that views on it may declare.
func (r *RenderTargetViewCompat) CreateResource(id, baseFormat string, usageMask uint32) error {
	if id == "" {
		return errors.New("render target resource id must not be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()
	if _, exists := r.resources[id]; exists {
		return fmt.Errorf("render target resource %q is already registered", id)
	}
	r.resources[id] = resourceRecord{ID: id, BaseFormat: baseFormat, UsageMask: usageMask}
	r.resourceOrder = append(r.resourceOrder, id)
	return nil
}

// CreateView declares a view on a resource after checking that the view format
// stays inside the base format family, that the usage is allowed by the
// resource mask and that depth and stencil components match the resource.
// Validation runs before any state change, so a rejected declaration leaves
// the resource and every existing view untouched.
func (r *RenderTargetViewCompat) CreateView(viewID, resourceID, format string, usage uint32) error {
	if viewID == "" {
		return errors.New("render target view id must not be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()
	resource, ok := r.resources[resourceID]
	if !ok {
		return ErrUnknownResource
	}
	if _, exists := r.views[viewID]; exists {
		return fmt.Errorf("render target view %q is already registered", viewID)
	}
	view := viewRecord{ID: viewID, ResourceID: resourceID, Format: format, Usage: usage}
	if err := checkViewCompat(resource, view); err != nil {
		return err
	}
	r.views[viewID] = view
	r.viewOrder = append(r.viewOrder, viewID)
	return nil
}

// conflictForLocked scans the currently bound views on the candidate's resource
// and returns the first conflict. The candidate itself is skipped so a view
// bound to several slots is never compared against its own records.
func (r *RenderTargetViewCompat) conflictForLocked(candidate viewRecord) error {
	for _, otherID := range r.viewOrder {
		if otherID == candidate.ID {
			continue
		}
		incumbent, ok := r.views[otherID]
		if !ok || incumbent.ResourceID != candidate.ResourceID {
			continue
		}
		if len(r.bindings[otherID]) == 0 {
			continue
		}
		if err := bindPairConflict(candidate, incumbent); err != nil {
			return err
		}
	}
	return nil
}

// Bind attaches a view to a slot. Repeating the same view on the same slot is
// an idempotent duplicate submission. A second write view on the resource, or
// a write/read overlap on shared colour storage, is rejected with
// ErrWriteConflict and the incumbent view is reported by Conflicts. The
// check-and-insert happens under one lock, so concurrent binds of two write
// views have exactly one winner.
func (r *RenderTargetViewCompat) Bind(viewID string, slot int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureLocked()
	view, ok := r.views[viewID]
	if !ok {
		return ErrUnknownView
	}
	if slots := r.bindings[viewID]; slots != nil {
		if _, present := slots[slot]; present {
			return nil
		}
	}
	if err := r.conflictForLocked(view); err != nil {
		return err
	}
	if r.bindings[viewID] == nil {
		r.bindings[viewID] = make(map[int]struct{})
	}
	r.bindings[viewID][slot] = struct{}{}
	return nil
}

// Unbind removes every slot binding of a view. An unregistered view reports
// ErrUnknownView; a registered view without any binding is a successful no-op
// and the view immediately leaves conflict computation.
func (r *RenderTargetViewCompat) Unbind(viewID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.views[viewID]; !ok {
		return ErrUnknownView
	}
	delete(r.bindings, viewID)
	return nil
}

// Validate re-checks one declared view against its resource.
func (r *RenderTargetViewCompat) Validate(viewID string) error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	view, ok := r.views[viewID]
	if !ok {
		return ErrUnknownView
	}
	resource, ok := r.resources[view.ResourceID]
	if !ok {
		return ErrUnknownResource
	}
	return checkViewCompat(resource, view)
}

// Conflicts reports the views on a resource that currently hold the exclusive
// write role. The write mutex guarantees at most one bound write view per
// resource; that view is the incumbent named by a rejected bind. Read-only
// views never appear here.
func (r *RenderTargetViewCompat) Conflicts(resourceID string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	conflicts := make([]string, 0)
	for _, viewID := range r.viewOrder {
		view := r.views[viewID]
		if view.ResourceID != resourceID {
			continue
		}
		if len(r.bindings[viewID]) == 0 || !isWriteUsage(view.Usage) {
			continue
		}
		conflicts = append(conflicts, viewID)
	}
	return conflicts
}

// Views lists every view declared on a resource in declaration order.
func (r *RenderTargetViewCompat) Views(resourceID string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	views := make([]string, 0)
	for _, viewID := range r.viewOrder {
		if view := r.views[viewID]; view.ResourceID == resourceID {
			views = append(views, viewID)
		}
	}
	return views
}

// ReadOnlyViews lists the declared views on a resource that only sample, in
// declaration order.
func (r *RenderTargetViewCompat) ReadOnlyViews(resourceID string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	views := make([]string, 0)
	for _, viewID := range r.viewOrder {
		view := r.views[viewID]
		if view.ResourceID == resourceID && !isWriteUsage(view.Usage) {
			views = append(views, viewID)
		}
	}
	return views
}

// Stats summarizes resources, views, slot binding records and the write
// conflict holders. Bound counts slot records (a view on several slots counts
// several records); Writers and Readers count distinct bound views.
func (r *RenderTargetViewCompat) Stats() ViewStats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	stats := ViewStats{Resources: len(r.resources), Views: len(r.views)}
	for viewID, slots := range r.bindings {
		if len(slots) == 0 {
			continue
		}
		stats.Bound += len(slots)
		view, ok := r.views[viewID]
		if !ok {
			continue
		}
		if isWriteUsage(view.Usage) {
			stats.Writers++
			stats.Conflicts++
		} else {
			stats.Readers++
		}
	}
	return stats
}

// snapshotDocument is the versioned JSON payload produced by Snapshot.
type snapshotDocument struct {
	Magic     string             `json:"magic"`
	Version   int                `json:"version"`
	Resources []snapshotResource `json:"resources"`
	Views     []snapshotView     `json:"views"`
	Bindings  []snapshotBinding  `json:"bindings"`
}

type snapshotResource struct {
	ID         string `json:"id"`
	BaseFormat string `json:"baseFormat"`
	UsageMask  uint32 `json:"usageMask"`
}

type snapshotView struct {
	ID         string `json:"id"`
	ResourceID string `json:"resourceId"`
	Format     string `json:"format"`
	Usage      uint32 `json:"usage"`
}

type snapshotBinding struct {
	ViewID string `json:"viewId"`
	Slots  []int  `json:"slots"`
}

// Snapshot serializes every resource format and usage mask, every view
// declaration and every binding relation in a deterministic document.
func (r *RenderTargetViewCompat) Snapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	doc := snapshotDocument{Magic: snapshotMagic, Version: snapshotVersion}
	for _, resourceID := range r.resourceOrder {
		resource := r.resources[resourceID]
		doc.Resources = append(doc.Resources, snapshotResource{
			ID:         resource.ID,
			BaseFormat: resource.BaseFormat,
			UsageMask:  resource.UsageMask,
		})
	}
	for _, viewID := range r.viewOrder {
		view := r.views[viewID]
		doc.Views = append(doc.Views, snapshotView{
			ID:         view.ID,
			ResourceID: view.ResourceID,
			Format:     view.Format,
			Usage:      view.Usage,
		})
	}
	for _, viewID := range r.viewOrder {
		slots := r.bindings[viewID]
		if len(slots) == 0 {
			continue
		}
		orderedSlots := make([]int, 0, len(slots))
		for slot := range slots {
			orderedSlots = append(orderedSlots, slot)
		}
		sort.Ints(orderedSlots)
		doc.Bindings = append(doc.Bindings, snapshotBinding{ViewID: viewID, Slots: orderedSlots})
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode view compatibility snapshot: %w", err)
	}
	return data, nil
}

// Restore validates the payload and replaces the held state. Every check runs
// against freshly built maps before the receiver is touched, so an invalid
// snapshot returns ErrInvalidSnapshot and leaves resources, views and bindings
// exactly as they were.
func (r *RenderTargetViewCompat) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrInvalidSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}

	resources := make(map[string]resourceRecord, len(doc.Resources))
	resourceOrder := make([]string, 0, len(doc.Resources))
	for _, entry := range doc.Resources {
		if entry.ID == "" || entry.BaseFormat == "" {
			return ErrInvalidSnapshot
		}
		if _, duplicate := resources[entry.ID]; duplicate {
			return ErrInvalidSnapshot
		}
		resources[entry.ID] = resourceRecord{
			ID:         entry.ID,
			BaseFormat: entry.BaseFormat,
			UsageMask:  entry.UsageMask,
		}
		resourceOrder = append(resourceOrder, entry.ID)
	}

	views := make(map[string]viewRecord, len(doc.Views))
	viewOrder := make([]string, 0, len(doc.Views))
	for _, entry := range doc.Views {
		if entry.ID == "" || entry.Format == "" {
			return ErrInvalidSnapshot
		}
		resource, ok := resources[entry.ResourceID]
		if !ok {
			return ErrInvalidSnapshot
		}
		if _, duplicate := views[entry.ID]; duplicate {
			return ErrInvalidSnapshot
		}
		view := viewRecord{
			ID:         entry.ID,
			ResourceID: entry.ResourceID,
			Format:     entry.Format,
			Usage:      entry.Usage,
		}
		if err := checkViewCompat(resource, view); err != nil {
			return ErrInvalidSnapshot
		}
		views[entry.ID] = view
		viewOrder = append(viewOrder, view.ID)
	}

	bindings := make(map[string]map[int]struct{}, len(doc.Bindings))
	for _, entry := range doc.Bindings {
		if _, ok := views[entry.ViewID]; !ok {
			return ErrInvalidSnapshot
		}
		slotSet := make(map[int]struct{}, len(entry.Slots))
		for _, slot := range entry.Slots {
			slotSet[slot] = struct{}{}
		}
		if len(slotSet) > 0 {
			bindings[entry.ViewID] = slotSet
		}
	}

	if err := validateRestoredBindings(viewOrder, views, bindings); err != nil {
		return ErrInvalidSnapshot
	}

	r.resources = resources
	r.resourceOrder = resourceOrder
	r.views = views
	r.viewOrder = viewOrder
	r.bindings = bindings
	return nil
}

// validateRestoredBindings replays the bind conflict rules over a candidate
// snapshot so a restored document cannot encode a state that Bind would never
// have accepted.
func validateRestoredBindings(viewOrder []string, views map[string]viewRecord, bindings map[string]map[int]struct{}) error {
	for _, candidateID := range viewOrder {
		candidate := views[candidateID]
		if len(bindings[candidateID]) == 0 {
			continue
		}
		for _, incumbentID := range viewOrder {
			if incumbentID == candidateID {
				continue
			}
			incumbent := views[incumbentID]
			if incumbent.ResourceID != candidate.ResourceID || len(bindings[incumbentID]) == 0 {
				continue
			}
			if err := bindPairConflict(candidate, incumbent); err != nil {
				return err
			}
		}
	}
	return nil
}
