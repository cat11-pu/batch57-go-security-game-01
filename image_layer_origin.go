package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Sentinel errors reported by the layer origin tracker.
var (
	// ErrLayerNotFound reports a layer identity that is not registered.
	ErrLayerNotFound = errors.New("layer not found")
	// ErrLayerOrder reports a layer registration that breaks the chain order.
	ErrLayerOrder = errors.New("layer registration order is invalid")
	// ErrTooManyLayers reports that the configured layer limit was reached.
	ErrTooManyLayers = errors.New("layer limit reached")
	// ErrPackageNotFound reports a package that is absent from the final view.
	ErrPackageNotFound = errors.New("package not found")
	// ErrPathConflict reports conflicting file records for one path.
	ErrPathConflict = errors.New("path state conflict")
	// ErrHistoryIncomplete reports a layer chain that cannot be walked back to
	// the designated base layer.
	ErrHistoryIncomplete = errors.New("layer history is incomplete")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid layer snapshot")
	// ErrInvalidPackage reports a package record with missing fields or paths.
	ErrInvalidPackage = errors.New("invalid package record")
)

// File states recorded inside one layer.
const (
	FileAdded       = "added"
	FileOverwritten = "overwritten"
	FileWhitedOut   = "whited-out"
)

// Roles a layer can play in the current view.
const (
	RoleBase         = "base"
	RoleIntermediate = "intermediate"
	RoleBusiness     = "business"
)

// SnapshotVersion is the only snapshot layout accepted by Restore.
const SnapshotVersion = 1

// FileEntry is one path recorded by a layer together with the state it was
// recorded in.
type FileEntry struct {
	Path  string
	State string
}

// PathEvidence ties one package path to the layer that currently owns it.
type PathEvidence struct {
	Path    string
	LayerID string
	State   string
}

// OriginReport is the ownership verdict for one package: the evidence layer,
// its role, the version taken from the final layer and the paths that support
// the verdict.
type OriginReport struct {
	Package   string
	Version   string
	LayerID   string
	LayerRole string
	Reason    string
	Evidence  []PathEvidence
}

// PlaneView is the public view of one registered layer.
type PlaneView struct {
	ID     string
	Parent string
	Role   string
	Files  int
	Order  int
}

// PackageView is the public view of one package in the final layer chain.
type PackageView struct {
	Name         string
	Version      string
	VersionLayer string
	Visible      bool
}

// Stats summarizes the registered layers, files, packages and audit records.
type Stats struct {
	Layers       int
	Packages     int
	Files        int
	AuditRecords int
	BaseLayer    string
}

// layerRecord is one registered layer in the fixed linear chain. Order is the
// registration position and therefore the chain position; it never changes.
type layerRecord struct {
	ID     string
	Parent string
	Order  int
	// files maps every path recorded by this layer to its state. Repeated
	// identical registrations are collapsed; conflicting states are rejected
	// before the layer is committed.
	files map[string]string
}

// packageRecord is one AddPackage observation: a package version attached to
// paths inside a registered layer.
type packageRecord struct {
	LayerID string
	Name    string
	Version string
	Paths   []string
	Order   int
	Seq     int
}

// auditRecord is one append-only verdict entry.
type auditRecord struct {
	Package  string         `json:"package"`
	LayerID  string         `json:"layer_id"`
	Role     string         `json:"role"`
	Version  string         `json:"version"`
	Reason   string         `json:"reason"`
	Evidence []PathEvidence `json:"evidence"`
}

type snapshotLayer struct {
	ID     string            `json:"id"`
	Parent string            `json:"parent"`
	Files  map[string]string `json:"files"`
}

type snapshotPackage struct {
	LayerID string   `json:"layer_id"`
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Paths   []string `json:"paths"`
}

type snapshotPayload struct {
	Version  int               `json:"version"`
	Base     string            `json:"base"`
	Layers   []snapshotLayer   `json:"layers"`
	Packages []snapshotPackage `json:"packages"`
	Audit    []auditRecord     `json:"audit"`
}

// pathVerdict pairs one resolved package path with the layer that currently
// owns it in the final view.
type pathVerdict struct {
	evidence PathEvidence
	order    int
	visible  bool
}

// ImageLayerOrigin expands an image layer chain, records the files each layer
// adds, overwrites or whites out, and reports which layer introduced each
// package together with the evidence behind the verdict.
type ImageLayerOrigin struct {
	mu        sync.Mutex
	maxLayers int

	layers   []*layerRecord
	byID     map[string]*layerRecord
	baseID   string
	packages []packageRecord
	audit    []auditRecord
	pkgSeq   int
}

// NewImageLayerOrigin creates an empty tracker that accepts at most maxLayers
// registered layers.
func NewImageLayerOrigin(maxLayers int) *ImageLayerOrigin {
	return &ImageLayerOrigin{
		maxLayers: maxLayers,
		byID:      make(map[string]*layerRecord),
	}
}

// baseIndexLocked returns the chain index of the designated base layer. The
// receiver mutex must be held. An empty base designation falls back to the
// first registered layer.
func (o *ImageLayerOrigin) baseIndexLocked() int {
	if o.baseID != "" {
		if layer, ok := o.byID[o.baseID]; ok {
			return layer.Order
		}
	}
	if len(o.layers) > 0 {
		return 0
	}
	return -1
}

// roleForOrder labels a layer relative to the active chain segment
// [baseIdx, tipIdx]: the designated base plays RoleBase, the newest layer is
// RoleBusiness and every layer between them is RoleIntermediate.
func roleForOrder(order, baseIdx, tipIdx int) string {
	if order == baseIdx {
		return RoleBase
	}
	if order == tipIdx {
		return RoleBusiness
	}
	return RoleIntermediate
}

// auditEntryEqual reports whether two audit entries describe the same verdict.
// PathEvidence contains only comparable strings.
func auditEntryEqual(a, b auditRecord) bool {
	if a.Package != b.Package || a.LayerID != b.LayerID || a.Role != b.Role ||
		a.Version != b.Version || a.Reason != b.Reason || len(a.Evidence) != len(b.Evidence) {
		return false
	}
	for i := range a.Evidence {
		if a.Evidence[i] != b.Evidence[i] {
			return false
		}
	}
	return true
}

func (o *ImageLayerOrigin) auditHasLocked(entry auditRecord) bool {
	for _, existing := range o.audit {
		if auditEntryEqual(existing, entry) {
			return true
		}
	}
	return false
}

// segmentTopStateLocked returns the state of path at the topmost layer of the
// active chain segment (designated base through the current tip).
func (o *ImageLayerOrigin) segmentTopStateLocked(path string, baseIdx int) (string, bool) {
	topState := ""
	found := false
	for i := baseIdx; i < len(o.layers); i++ {
		if state, ok := o.layers[i].files[path]; ok {
			topState = state
			found = true
		}
	}
	return topState, found
}

// normalizePaths deduplicates path lists while dropping empty entries.
func normalizePaths(paths []string) []string {
	unique := make([]string, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		unique = append(unique, path)
	}
	return unique
}

// AddLayer registers one layer below parent. The parent must already be the tip
// of the chain; the files slice records the add, overwrite or white-out states
// of the paths touched by this layer.
func (o *ImageLayerOrigin) AddLayer(id, parent string, files []FileEntry) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if id == "" {
		return ErrLayerOrder
	}
	if _, exists := o.byID[id]; exists {
		return ErrLayerOrder
	}

	if parent == "" {
		if len(o.layers) != 0 {
			return ErrLayerOrder
		}
	} else {
		parentLayer, ok := o.byID[parent]
		if !ok {
			return ErrLayerNotFound
		}
		if len(o.layers) == 0 || o.layers[len(o.layers)-1].ID != parentLayer.ID {
			return ErrLayerOrder
		}
	}

	if len(o.layers) >= o.maxLayers {
		return ErrTooManyLayers
	}

	// Validate the whole file slice before touching the registry so a
	// conflicting layer is rejected atomically.
	states := make(map[string]string, len(files))
	for _, entry := range files {
		if previous, recorded := states[entry.Path]; recorded && previous != entry.State {
			return ErrPathConflict
		}
		states[entry.Path] = entry.State
	}

	layer := &layerRecord{
		ID:     id,
		Parent: parent,
		Order:  len(o.layers),
		files:  states,
	}
	o.layers = append(o.layers, layer)
	o.byID[id] = layer
	if o.baseID == "" && len(o.layers) == 1 {
		o.baseID = id
	}
	return nil
}

// AddPackage records that a package with a version owns the given paths inside
// one registered layer.
func (o *ImageLayerOrigin) AddPackage(layerID, name, version string, paths []string) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	layer, ok := o.byID[layerID]
	if !ok {
		return ErrLayerNotFound
	}
	if name == "" || len(paths) == 0 {
		return ErrInvalidPackage
	}

	uniquePaths := normalizePaths(paths)
	if len(uniquePaths) == 0 {
		return ErrInvalidPackage
	}

	o.pkgSeq++
	o.packages = append(o.packages, packageRecord{
		LayerID: layerID,
		Name:    name,
		Version: version,
		Paths:   uniquePaths,
		Order:   layer.Order,
		Seq:     o.pkgSeq,
	})
	return nil
}

// Origin reports the evidence layer, role and final version of one package.
func (o *ImageLayerOrigin) Origin(pkg string) (OriginReport, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if pkg == "" {
		return OriginReport{}, ErrPackageNotFound
	}
	report, err := o.buildOriginLocked(pkg)
	if err != nil {
		return OriginReport{}, err
	}

	entry := auditRecord{
		Package:  report.Package,
		LayerID:  report.LayerID,
		Role:     report.LayerRole,
		Version:  report.Version,
		Reason:   report.Reason,
		Evidence: append([]PathEvidence(nil), report.Evidence...),
	}
	// The audit log is append-only. Recomputing the same verdict yields the
	// same record and must not grow the log; a changed verdict appends one.
	if !o.auditHasLocked(entry) {
		o.audit = append(o.audit, entry)
	}
	return report, nil
}

// ListPathsFor reports every path recorded by one layer, including paths that
// later layers whited out.
func (o *ImageLayerOrigin) ListPathsFor(layerID string) ([]string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	layer, ok := o.byID[layerID]
	if !ok {
		return nil, ErrLayerNotFound
	}
	paths := make([]string, 0, len(layer.files))
	for path := range layer.files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, nil
}

// ListLayers reports the registered layers in registration order.
func (o *ImageLayerOrigin) ListLayers() []PlaneView {
	o.mu.Lock()
	defer o.mu.Unlock()

	baseIdx := o.baseIndexLocked()
	tipIdx := len(o.layers) - 1
	views := make([]PlaneView, 0, len(o.layers))
	for _, layer := range o.layers {
		views = append(views, PlaneView{
			ID:     layer.ID,
			Parent: layer.Parent,
			Role:   roleForOrder(layer.Order, baseIdx, tipIdx),
			Files:  len(layer.files),
			Order:  layer.Order,
		})
	}
	return views
}

// Packages reports the packages recorded so far in the final layer chain view.
func (o *ImageLayerOrigin) Packages() []PackageView {
	o.mu.Lock()
	defer o.mu.Unlock()

	baseIdx := o.baseIndexLocked()

	type aggregation struct {
		name         string
		version      string
		versionLayer string
		bestOrder    int
		bestSeq      int
		paths        []string
	}
	aggregations := make(map[string]*aggregation)
	var names []string
	for _, record := range o.packages {
		agg, ok := aggregations[record.Name]
		if !ok {
			agg = &aggregation{name: record.Name, bestOrder: -1}
			aggregations[record.Name] = agg
			names = append(names, record.Name)
		}
		if record.Order > agg.bestOrder ||
			(record.Order == agg.bestOrder && record.Seq > agg.bestSeq) {
			agg.bestOrder = record.Order
			agg.bestSeq = record.Seq
			agg.version = record.Version
			agg.versionLayer = record.LayerID
		}
		agg.paths = append(agg.paths, record.Paths...)
	}
	sort.Strings(names)

	views := make([]PackageView, 0, len(names))
	for _, name := range names {
		agg := aggregations[name]
		visible := false
		for _, path := range agg.paths {
			state, found := o.segmentTopStateLocked(path, baseIdx)
			if found && state != FileWhitedOut {
				visible = true
				break
			}
		}
		views = append(views, PackageView{
			Name:         name,
			Version:      agg.version,
			VersionLayer: agg.versionLayer,
			Visible:      visible,
		})
	}
	return views
}

// Chain reports the layer identities from the designated base layer down to
// finalLayer.
func (o *ImageLayerOrigin) Chain(finalLayer string) ([]string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	final, ok := o.byID[finalLayer]
	if !ok {
		return nil, ErrLayerNotFound
	}
	baseIdx := o.baseIndexLocked()
	if final.Order < baseIdx {
		return nil, ErrHistoryIncomplete
	}
	chain := make([]string, 0, final.Order-baseIdx+1)
	for i := baseIdx; i <= final.Order; i++ {
		chain = append(chain, o.layers[i].ID)
	}
	return chain, nil
}

// SetBase designates the layer that counts as the base layer of the view.
func (o *ImageLayerOrigin) SetBase(layerID string) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if _, ok := o.byID[layerID]; !ok {
		return ErrLayerNotFound
	}
	o.baseID = layerID
	return nil
}

// Validate checks the layer chain and the recorded path history without
// changing any state.
func (o *ImageLayerOrigin) Validate() error {
	o.mu.Lock()
	defer o.mu.Unlock()

	for i, layer := range o.layers {
		if i == 0 {
			if layer.Parent != "" {
				return ErrHistoryIncomplete
			}
		} else if layer.Parent != o.layers[i-1].ID {
			return ErrHistoryIncomplete
		}
		if o.byID[layer.ID] != layer {
			return ErrHistoryIncomplete
		}
	}

	baseIdx := o.baseIndexLocked()
	if baseIdx < 0 {
		return nil
	}

	// Every overwrite or white-out must rest on an earlier record of the same
	// path inside the active chain segment; otherwise the path history is cut.
	seen := make(map[string]bool)
	for i := baseIdx; i < len(o.layers); i++ {
		paths := make([]string, 0, len(o.layers[i].files))
		for path := range o.layers[i].files {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			state := o.layers[i].files[path]
			if (state == FileOverwritten || state == FileWhitedOut) && !seen[path] {
				return ErrHistoryIncomplete
			}
			seen[path] = true
		}
	}
	return nil
}

// Snapshot serializes the layer chain, file states, package versions and the
// audit records.
func (o *ImageLayerOrigin) Snapshot() ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	payload := snapshotPayload{
		Version:  SnapshotVersion,
		Base:     o.baseID,
		Layers:   make([]snapshotLayer, 0, len(o.layers)),
		Packages: make([]snapshotPackage, 0, len(o.packages)),
		Audit:    make([]auditRecord, 0, len(o.audit)),
	}
	for _, layer := range o.layers {
		files := make(map[string]string, len(layer.files))
		for path, state := range layer.files {
			files[path] = state
		}
		payload.Layers = append(payload.Layers, snapshotLayer{
			ID:     layer.ID,
			Parent: layer.Parent,
			Files:  files,
		})
	}
	for _, record := range o.packages {
		payload.Packages = append(payload.Packages, snapshotPackage{
			LayerID: record.LayerID,
			Name:    record.Name,
			Version: record.Version,
			Paths:   append([]string(nil), record.Paths...),
		})
	}
	payload.Audit = append(payload.Audit, o.audit...)

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the tracker content with a snapshot, rejecting broken
// content without touching the live state.
func (o *ImageLayerOrigin) Restore(data []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Version != SnapshotVersion {
		return ErrInvalidSnapshot
	}

	layers, byID, err := buildSnapshotLayers(payload.Layers)
	if err != nil {
		return ErrInvalidSnapshot
	}

	baseID := payload.Base
	if baseID == "" && len(layers) > 0 {
		baseID = layers[0].ID
	}
	if _, ok := byID[baseID]; !ok {
		return ErrInvalidSnapshot
	}

	packages := make([]packageRecord, 0, len(payload.Packages))
	for seq, item := range payload.Packages {
		layer, ok := byID[item.LayerID]
		if !ok || item.Name == "" || len(item.Paths) == 0 {
			return ErrInvalidSnapshot
		}
		paths := normalizePaths(item.Paths)
		if len(paths) == 0 {
			return ErrInvalidSnapshot
		}
		packages = append(packages, packageRecord{
			LayerID: item.LayerID,
			Name:    item.Name,
			Version: item.Version,
			Paths:   paths,
			Order:   layer.Order,
			Seq:     seq + 1,
		})
	}

	audit := make([]auditRecord, 0, len(payload.Audit))
	for _, entry := range payload.Audit {
		if entry.Package == "" || entry.LayerID == "" || entry.Reason == "" {
			return ErrInvalidSnapshot
		}
		if _, ok := byID[entry.LayerID]; !ok {
			return ErrInvalidSnapshot
		}
		audit = append(audit, entry)
	}

	// The payload is fully validated; only now replace the live state so a
	// rejected restore leaves the tracker untouched.
	o.layers = layers
	o.byID = byID
	o.baseID = baseID
	o.packages = packages
	o.audit = audit
	o.pkgSeq = len(packages)
	return nil
}

// Stats summarizes the tracker.
func (o *ImageLayerOrigin) Stats() Stats {
	o.mu.Lock()
	defer o.mu.Unlock()

	fileCount := 0
	for _, layer := range o.layers {
		fileCount += len(layer.files)
	}
	packageNames := make(map[string]struct{})
	for _, record := range o.packages {
		packageNames[record.Name] = struct{}{}
	}
	baseLayer := o.baseID
	if baseLayer == "" && len(o.layers) > 0 {
		baseLayer = o.layers[0].ID
	}
	return Stats{
		Layers:       len(o.layers),
		Packages:     len(packageNames),
		Files:        fileCount,
		AuditRecords: len(o.audit),
		BaseLayer:    baseLayer,
	}
}

// buildOriginLocked computes the evidence-backed verdict for pkg. The caller
// must hold o.mu.
func (o *ImageLayerOrigin) buildOriginLocked(pkg string) (OriginReport, error) {
	var records []packageRecord
	for _, record := range o.packages {
		if record.Name == pkg {
			records = append(records, record)
		}
	}
	if len(records) == 0 {
		return OriginReport{}, ErrPackageNotFound
	}

	baseIdx := o.baseIndexLocked()
	tipIdx := len(o.layers) - 1

	// Version always comes from the package record attached to the final layer
	// that mentions the package, never from the attribution layer.
	finalRecord := records[0]
	for _, record := range records[1:] {
		if record.Order > finalRecord.Order ||
			(record.Order == finalRecord.Order && record.Seq > finalRecord.Seq) {
			finalRecord = record
		}
	}

	pathSet := make(map[string]struct{})
	var declaredPaths []string
	for _, record := range records {
		for _, path := range record.Paths {
			if _, ok := pathSet[path]; !ok {
				pathSet[path] = struct{}{}
				declaredPaths = append(declaredPaths, path)
			}
		}
	}
	sort.Strings(declaredPaths)

	evidence := make([]PathEvidence, 0, len(declaredPaths))
	resolved := make([]pathVerdict, 0, len(declaredPaths))
	for _, path := range declaredPaths {
		topOrder := -1
		var topLayer *layerRecord
		topState := ""
		for i, layer := range o.layers {
			state, touched := layer.files[path]
			if !touched {
				continue
			}
			if i >= baseIdx {
				topOrder = i
				topLayer = layer
				topState = state
			}
		}
		if topLayer == nil {
			// No write of this path survives inside the active chain segment:
			// its history is cut off before the designated base or the package
			// paths have no file evidence at all. Never guess an owner.
			return OriginReport{}, ErrHistoryIncomplete
		}
		entry := PathEvidence{Path: path, LayerID: topLayer.ID, State: topState}
		evidence = append(evidence, entry)
		resolved = append(resolved, pathVerdict{
			evidence: entry,
			order:    topOrder,
			visible:  topState != FileWhitedOut,
		})
	}

	// Attribution is the earliest surviving file evidence layer among the
	// package paths; the other paths stay on the report as corroboration.
	var attribution *pathVerdict
	for i := range resolved {
		candidate := &resolved[i]
		if !candidate.visible {
			continue
		}
		if attribution == nil || candidate.order < attribution.order {
			attribution = candidate
		}
	}
	if attribution == nil {
		// Every declared path ends whited out in the final view.
		return OriginReport{}, ErrPackageNotFound
	}

	role := roleForOrder(attribution.order, baseIdx, tipIdx)
	reason := buildReason(pkg, attribution.evidence, role, evidence)
	return OriginReport{
		Package:   pkg,
		Version:   finalRecord.Version,
		LayerID:   attribution.evidence.LayerID,
		LayerRole: role,
		Reason:    reason,
		Evidence:  evidence,
	}, nil
}

// buildReason renders the deterministic audit rationale: the attributed layer,
// the decisive path state and every supporting path evidence.
func buildReason(pkg string, attribution PathEvidence, role string, all []PathEvidence) string {
	var builder strings.Builder
	fmt.Fprintf(&builder,
		"package %q is attributed to layer %q (role %s): path %q is recorded as %q in that layer and is the earliest surviving file evidence",
		pkg, attribution.LayerID, role, attribution.Path, attribution.State)
	if len(all) > 1 {
		fmt.Fprintf(&builder, "; %d package paths support the verdict:", len(all))
		for i, entry := range all {
			if i > 0 {
				builder.WriteString(",")
			}
			fmt.Fprintf(&builder, " %s@%s(%s)", entry.Path, entry.LayerID, entry.State)
		}
	}
	return builder.String()
}

// buildSnapshotLayers validates and reconstructs the fixed linear layer chain
// carried by a snapshot.
func buildSnapshotLayers(in []snapshotLayer) ([]*layerRecord, map[string]*layerRecord, error) {
	layers := make([]*layerRecord, 0, len(in))
	byID := make(map[string]*layerRecord, len(in))
	for i, item := range in {
		if item.ID == "" {
			return nil, nil, ErrInvalidSnapshot
		}
		if _, duplicate := byID[item.ID]; duplicate {
			return nil, nil, ErrInvalidSnapshot
		}
		if i == 0 {
			if item.Parent != "" {
				return nil, nil, ErrInvalidSnapshot
			}
		} else if item.Parent != layers[i-1].ID {
			return nil, nil, ErrInvalidSnapshot
		}
		files := make(map[string]string, len(item.Files))
		for path, state := range item.Files {
			if path == "" || state == "" {
				return nil, nil, ErrInvalidSnapshot
			}
			files[path] = state
		}
		layer := &layerRecord{
			ID:     item.ID,
			Parent: item.Parent,
			Order:  i,
			files:  files,
		}
		layers = append(layers, layer)
		byID[item.ID] = layer
	}
	return layers, byID, nil
}
