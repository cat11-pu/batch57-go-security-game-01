package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrLayerNotFound reports a layer identifier that is not part of the graph.
	ErrLayerNotFound = errors.New("layer not found")
	// ErrLayerOrder reports a duplicate, self-referencing or cyclic layer order.
	ErrLayerOrder = errors.New("layer order violation")
	// ErrPathNotFound reports a path that is not normalized or does not exist.
	ErrPathNotFound = errors.New("path not found")
	// ErrWhiteoutScope reports a whiteout that targets its own layer.
	ErrWhiteoutScope = errors.New("whiteout scope violation")
	// ErrOpaqueScope reports an opaque marker placed on a file path.
	ErrOpaqueScope = errors.New("opaque scope violation")
	// ErrPackagePartial reports a package whose files are only partly visible.
	ErrPackagePartial = errors.New("package partially hidden")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid snapshot")
)

// PackageStatus is the visibility state of one package root.
type PackageStatus string

const (
	// PackageComplete means every recorded file of the package is visible.
	PackageComplete PackageStatus = "Complete"
	// PackagePartial means only some recorded files of the package is visible.
	PackagePartial PackageStatus = "Partial"
	// PackageAbsent means none of the recorded files of the package is visible.
	PackageAbsent PackageStatus = "Absent"
)

// View is a read-only mapping from visible file path to layer number. The
// mapping is only reachable through its accessors.
type View struct {
	paths map[string]int
}

// Layer reports the layer number that supplies path in this view.
func (v View) Layer(path string) (int, bool) {
	layer, ok := v.paths[path]
	return layer, ok
}

// Paths returns the visible paths in ascending order.
func (v View) Paths() []string {
	paths := make([]string, 0, len(v.paths))
	for path := range v.paths {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

// Len returns the number of visible paths.
func (v View) Len() int {
	return len(v.paths)
}

// LayerRecord is one node of the layer graph.
type LayerRecord struct {
	ID     string
	Parent string
}

// FileRecord is one file entry recorded in a layer.
type FileRecord struct {
	LayerID string
	Path    string
}

// WhiteoutRecord is one whiteout entry recorded in a layer.
type WhiteoutRecord struct {
	LayerID string
	Path    string
}

// OpaqueRecord is one opaque directory marker recorded in a layer.
type OpaqueRecord struct {
	LayerID string
	Dir     string
}

// Snapshot holds the layer graph, files, whiteouts, opaque markers and the
// last resolved view of a resolver.
type Snapshot struct {
	Layers     []LayerRecord
	Files      []FileRecord
	Whiteouts  []WhiteoutRecord
	Opaques    []OpaqueRecord
	FinalLayer string
	Resolved   map[string]int
	Resolves   int
}

// Stats summarizes one resolver.
type Stats struct {
	Planes          int
	Files           int
	Whiteouts       int
	Opaques         int
	Hidden          int
	Dangling        int
	Resolves        int
	PartialPackages int
}

type layerNode struct {
	parent string
}

// WhiteoutOriginResolver resolves file visibility over a layer graph where
// upper layers may white out files or mask directories of lower layers.
type WhiteoutOriginResolver struct {
	mu sync.RWMutex

	layerOrder []string
	layers     map[string]layerNode

	files     map[string]map[string]struct{}
	whiteouts map[string]map[string]struct{}
	opaques   map[string]map[string]struct{}

	lastFinal string
	lastView  map[string]int
	resolves  int
}

// NewWhiteoutOriginResolver creates an empty layer graph.
func NewWhiteoutOriginResolver() *WhiteoutOriginResolver {
	return &WhiteoutOriginResolver{
		layers:    make(map[string]layerNode),
		files:     make(map[string]map[string]struct{}),
		whiteouts: make(map[string]map[string]struct{}),
		opaques:   make(map[string]map[string]struct{}),
	}
}

// normalizePath validates a slash-segment path and returns its canonical form.
// Leading/trailing or repeated slashes and "." / ".." segments are rejected.
func normalizePath(path string) (string, error) {
	if path == "" {
		return "", ErrPathNotFound
	}
	segments := strings.Split(path, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return "", ErrPathNotFound
		}
	}
	return strings.Join(segments, "/"), nil
}

func addRecord(set map[string]map[string]struct{}, layerID, path string) {
	entries := set[layerID]
	if entries == nil {
		entries = make(map[string]struct{})
		set[layerID] = entries
	}
	entries[path] = struct{}{}
}

func recordCount(set map[string]map[string]struct{}) int {
	total := 0
	for _, entries := range set {
		total += len(entries)
	}
	return total
}

func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// chainLocked returns the layer ids from the root down to finalLayer. The
// caller must hold the resolver lock.
func (r *WhiteoutOriginResolver) chainLocked(finalLayer string) ([]string, error) {
	if _, ok := r.layers[finalLayer]; !ok {
		return nil, ErrLayerOrder
	}
	chain := make([]string, 0, len(r.layerOrder))
	visited := make(map[string]struct{})
	current := finalLayer
	for current != "" {
		if _, seen := visited[current]; seen {
			return nil, ErrLayerOrder
		}
		visited[current] = struct{}{}
		chain = append(chain, current)
		node, ok := r.layers[current]
		if !ok {
			return nil, ErrLayerOrder
		}
		current = node.parent
	}
	for left, right := 0, len(chain)-1; left < right; left, right = left+1, right-1 {
		chain[left], chain[right] = chain[right], chain[left]
	}
	return chain, nil
}

// graphHasCycle reports whether following parent links from start revisits a
// node. A missing parent is reported as no cycle here; callers validate refs.
func graphHasCycle(layers map[string]layerNode, start string) bool {
	visited := make(map[string]struct{})
	current := start
	for current != "" {
		if _, seen := visited[current]; seen {
			return true
		}
		visited[current] = struct{}{}
		node, ok := layers[current]
		if !ok {
			return false
		}
		current = node.parent
	}
	return false
}

// opaqueMasksPath reports whether path is the opaque directory entry itself or
// lives below one of the active opaque directory prefixes.
func opaqueMasksPath(path string, dirs []string) bool {
	for _, dir := range dirs {
		if path == dir || strings.HasPrefix(path, dir+"/") {
			return true
		}
	}
	return false
}

// resolveViewLocked merges a root-to-final chain into the visible mapping.
// Layers are swept from the final layer down to the root so the nearest upper
// file wins; whiteouts become exact-path tombstones that only hide lower
// layers, and opaque directories add prefix masks that only apply below their
// own layer, leaving same-layer files untouched.
func (r *WhiteoutOriginResolver) resolveViewLocked(chain []string) map[string]int {
	view := make(map[string]int)
	tombstones := make(map[string]struct{})
	opaqueDirs := make([]string, 0)

	for index := len(chain) - 1; index >= 0; index-- {
		layerID := chain[index]

		for path := range r.files[layerID] {
			if _, tombstoned := tombstones[path]; tombstoned {
				continue
			}
			if opaqueMasksPath(path, opaqueDirs) {
				continue
			}
			if _, alreadyVisible := view[path]; alreadyVisible {
				continue
			}
			view[path] = index
		}

		for path := range r.whiteouts[layerID] {
			tombstones[path] = struct{}{}
		}
		for dir := range r.opaques[layerID] {
			opaqueDirs = append(opaqueDirs, dir)
		}
	}
	return view
}

func packageRoot(path string) string {
	segments := strings.Split(path, "/")
	if len(segments) >= 2 {
		return segments[0] + "/" + segments[1]
	}
	return segments[0]
}

func (r *WhiteoutOriginResolver) packageRootsLocked() []string {
	roots := make(map[string]struct{})
	for _, files := range r.files {
		for path := range files {
			roots[packageRoot(path)] = struct{}{}
		}
	}
	return sortedKeys(roots)
}

func (r *WhiteoutOriginResolver) packagePathsLocked(pkg string) []string {
	paths := make(map[string]struct{})
	for _, files := range r.files {
		for path := range files {
			if path == pkg || strings.HasPrefix(path, pkg+"/") {
				paths[path] = struct{}{}
			}
		}
	}
	return sortedKeys(paths)
}

// classifyPackageLocked judges the distinct recorded paths of pkg against the
// supplied view. The caller must hold the resolver lock.
func (r *WhiteoutOriginResolver) classifyPackageLocked(pkg string, view map[string]int) (PackageStatus, error) {
	paths := r.packagePathsLocked(pkg)
	if len(paths) == 0 {
		return PackageAbsent, ErrPathNotFound
	}
	visible := 0
	for _, path := range paths {
		if _, ok := view[path]; ok {
			visible++
		}
	}
	switch {
	case visible == len(paths):
		return PackageComplete, nil
	case visible == 0:
		return PackageAbsent, nil
	default:
		return PackagePartial, ErrPackagePartial
	}
}

// ancestorSetLocked returns the strict lower layers (parent chain) of layerID.
func (r *WhiteoutOriginResolver) ancestorSetLocked(layerID string) map[string]struct{} {
	ancestors := make(map[string]struct{})
	node, ok := r.layers[layerID]
	if !ok {
		return ancestors
	}
	visited := map[string]struct{}{layerID: {}}
	current := node.parent
	for current != "" {
		if _, seen := visited[current]; seen {
			break
		}
		visited[current] = struct{}{}
		ancestors[current] = struct{}{}
		next, ok := r.layers[current]
		if !ok {
			break
		}
		current = next.parent
	}
	return ancestors
}

// danglingCountLocked counts whiteouts whose target path has no file record
// in any strictly lower (ancestor) layer.
func (r *WhiteoutOriginResolver) danglingCountLocked() int {
	dangling := 0
	for layerID, whiteouts := range r.whiteouts {
		ancestors := r.ancestorSetLocked(layerID)
		for path := range whiteouts {
			targetExists := false
			for ancestor := range ancestors {
				if _, ok := r.files[ancestor][path]; ok {
					targetExists = true
					break
				}
			}
			if !targetExists {
				dangling++
			}
		}
	}
	return dangling
}

// AddLayer adds a layer below the given parent. An empty parent marks a root.
func (r *WhiteoutOriginResolver) AddLayer(id, parent string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if id == "" {
		return ErrLayerOrder
	}
	if _, exists := r.layers[id]; exists {
		return ErrLayerOrder
	}
	if parent != "" && parent == id {
		return ErrLayerOrder
	}
	if parent != "" {
		if _, ok := r.layers[parent]; !ok {
			return ErrLayerNotFound
		}
		if graphHasCycle(r.layers, parent) {
			return ErrLayerOrder
		}
	}

	r.layers[id] = layerNode{parent: parent}
	r.layerOrder = append(r.layerOrder, id)
	return nil
}

// AddFile records one file entry in a layer. Re-adding the same layer/path is
// idempotent.
func (r *WhiteoutOriginResolver) AddFile(layerID, path string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.layers[layerID]; !ok {
		return ErrLayerNotFound
	}
	canonical, err := normalizePath(path)
	if err != nil {
		return err
	}
	addRecord(r.files, layerID, canonical)
	return nil
}

// AddWhiteout records a whiteout for a lower-layer path. A whiteout placed on
// a path already recorded in its own layer violates the scope rules.
func (r *WhiteoutOriginResolver) AddWhiteout(layerID, path string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.layers[layerID]; !ok {
		return ErrLayerNotFound
	}
	canonical, err := normalizePath(path)
	if err != nil {
		return err
	}
	if _, sameLayerFile := r.files[layerID][canonical]; sameLayerFile {
		return ErrWhiteoutScope
	}
	addRecord(r.whiteouts, layerID, canonical)
	return nil
}

// AddOpaque records an opaque directory marker for a lower-layer subtree.
// Marking a path that is recorded as a file in the same layer is a scope error.
func (r *WhiteoutOriginResolver) AddOpaque(layerID, dir string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.layers[layerID]; !ok {
		return ErrLayerNotFound
	}
	canonical, err := normalizePath(dir)
	if err != nil {
		return err
	}
	if _, sameLayerFile := r.files[layerID][canonical]; sameLayerFile {
		return ErrOpaqueScope
	}
	addRecord(r.opaques, layerID, canonical)
	return nil
}

// Resolve computes the visible file view for the given final layer. The final
// layer must exist and its ancestor chain must be complete. Repeated calls
// over the same graph produce identical views.
func (r *WhiteoutOriginResolver) Resolve(finalLayer string) (View, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	chain, err := r.chainLocked(finalLayer)
	if err != nil {
		return View{}, err
	}
	view := r.resolveViewLocked(chain)
	r.lastFinal = finalLayer
	r.lastView = view
	r.resolves++
	return View{paths: view}, nil
}

// Visible reports whether path is visible in the last resolved view.
func (r *WhiteoutOriginResolver) Visible(path string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.lastView == nil {
		return false
	}
	_, ok := r.lastView[path]
	return ok
}

// PackageState reports whether the package root is complete, partial or absent
// according to the last resolved view. A partial package also returns
// ErrPackagePartial.
func (r *WhiteoutOriginResolver) PackageState(pkg string) (PackageStatus, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.classifyPackageLocked(pkg, r.lastView)
}

// Validate checks layer order, whiteout scope and opaque scope without
// changing any state.
func (r *WhiteoutOriginResolver) Validate() error {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, id := range r.layerOrder {
		node, ok := r.layers[id]
		if !ok {
			return ErrLayerOrder
		}
		if node.parent != "" {
			if _, ok := r.layers[node.parent]; !ok {
				return ErrLayerOrder
			}
			if graphHasCycle(r.layers, id) {
				return ErrLayerOrder
			}
		}
	}
	for layerID, whiteouts := range r.whiteouts {
		if _, ok := r.layers[layerID]; !ok {
			return ErrLayerOrder
		}
		for path := range whiteouts {
			if _, ok := r.files[layerID][path]; ok {
				return ErrWhiteoutScope
			}
		}
	}
	for layerID, opaques := range r.opaques {
		if _, ok := r.layers[layerID]; !ok {
			return ErrLayerOrder
		}
		for dir := range opaques {
			if _, ok := r.files[layerID][dir]; ok {
				return ErrOpaqueScope
			}
		}
	}
	return nil
}

// ListLayers returns the layer identifiers in insertion order.
func (r *WhiteoutOriginResolver) ListLayers() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.layerOrder...)
}

// Packages returns the package roots recorded in the graph in ascending order.
func (r *WhiteoutOriginResolver) Packages() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.packageRootsLocked()
}

// Snapshot captures the layer graph, entries and the last resolved view.
func (r *WhiteoutOriginResolver) Snapshot() (Snapshot, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	snapshot := Snapshot{
		Layers:     make([]LayerRecord, 0, len(r.layerOrder)),
		Files:      make([]FileRecord, 0),
		Whiteouts:  make([]WhiteoutRecord, 0),
		Opaques:    make([]OpaqueRecord, 0),
		FinalLayer: r.lastFinal,
		Resolves:   r.resolves,
	}
	for _, id := range r.layerOrder {
		snapshot.Layers = append(snapshot.Layers, LayerRecord{ID: id, Parent: r.layers[id].parent})
	}
	for _, id := range r.layerOrder {
		for _, path := range sortedKeys(r.files[id]) {
			snapshot.Files = append(snapshot.Files, FileRecord{LayerID: id, Path: path})
		}
	}
	for _, id := range r.layerOrder {
		for _, path := range sortedKeys(r.whiteouts[id]) {
			snapshot.Whiteouts = append(snapshot.Whiteouts, WhiteoutRecord{LayerID: id, Path: path})
		}
	}
	for _, id := range r.layerOrder {
		for _, dir := range sortedKeys(r.opaques[id]) {
			snapshot.Opaques = append(snapshot.Opaques, OpaqueRecord{LayerID: id, Dir: dir})
		}
	}
	if r.lastView != nil {
		snapshot.Resolved = make(map[string]int, len(r.lastView))
		for path, layer := range r.lastView {
			snapshot.Resolved[path] = layer
		}
	}
	return snapshot, nil
}

// Restore replaces the resolver state with the snapshot content. A snapshot
// that references unknown layers or paths is rejected and leaves the current
// state untouched. Restoring the same snapshot repeatedly is idempotent.
func (r *WhiteoutOriginResolver) Restore(snapshot Snapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	layers := make(map[string]layerNode, len(snapshot.Layers))
	order := make([]string, 0, len(snapshot.Layers))
	for _, record := range snapshot.Layers {
		if record.ID == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := layers[record.ID]; exists {
			return ErrInvalidSnapshot
		}
		layers[record.ID] = layerNode{parent: record.Parent}
		order = append(order, record.ID)
	}
	for id, node := range layers {
		if node.parent == "" {
			continue
		}
		if _, ok := layers[node.parent]; !ok {
			return ErrInvalidSnapshot
		}
		if graphHasCycle(layers, id) {
			return ErrInvalidSnapshot
		}
	}
	if snapshot.FinalLayer != "" {
		if _, ok := layers[snapshot.FinalLayer]; !ok {
			return ErrInvalidSnapshot
		}
	}

	files := make(map[string]map[string]struct{})
	for _, record := range snapshot.Files {
		if _, ok := layers[record.LayerID]; !ok {
			return ErrInvalidSnapshot
		}
		path, err := normalizePath(record.Path)
		if err != nil {
			return ErrInvalidSnapshot
		}
		addRecord(files, record.LayerID, path)
	}

	whiteouts := make(map[string]map[string]struct{})
	for _, record := range snapshot.Whiteouts {
		if _, ok := layers[record.LayerID]; !ok {
			return ErrInvalidSnapshot
		}
		path, err := normalizePath(record.Path)
		if err != nil {
			return ErrInvalidSnapshot
		}
		addRecord(whiteouts, record.LayerID, path)
	}

	opaques := make(map[string]map[string]struct{})
	for _, record := range snapshot.Opaques {
		if _, ok := layers[record.LayerID]; !ok {
			return ErrInvalidSnapshot
		}
		dir, err := normalizePath(record.Dir)
		if err != nil {
			return ErrInvalidSnapshot
		}
		addRecord(opaques, record.LayerID, dir)
	}

	r.layerOrder = order
	r.layers = layers
	r.files = files
	r.whiteouts = whiteouts
	r.opaques = opaques
	r.lastFinal = snapshot.FinalLayer
	r.resolves = snapshot.Resolves
	if snapshot.Resolved != nil {
		r.lastView = make(map[string]int, len(snapshot.Resolved))
		for path, layer := range snapshot.Resolved {
			r.lastView[path] = layer
		}
	} else {
		r.lastView = nil
	}
	return nil
}

// Stats summarizes layers, entries, hidden paths and resolutions.
func (r *WhiteoutOriginResolver) Stats() Stats {
	r.mu.RLock()
	defer r.mu.RUnlock()

	stats := Stats{
		Planes:    len(r.layerOrder),
		Files:     recordCount(r.files),
		Whiteouts: recordCount(r.whiteouts),
		Opaques:   recordCount(r.opaques),
		Dangling:  r.danglingCountLocked(),
		Resolves:  r.resolves,
	}

	if r.lastFinal != "" && r.lastView != nil {
		if chain, err := r.chainLocked(r.lastFinal); err == nil {
			recorded := make(map[string]struct{})
			for _, layerID := range chain {
				for path := range r.files[layerID] {
					recorded[path] = struct{}{}
				}
			}
			for path := range recorded {
				if _, visible := r.lastView[path]; !visible {
					stats.Hidden++
				}
			}
			for _, pkg := range r.packageRootsLocked() {
				status, _ := r.classifyPackageLocked(pkg, r.lastView)
				if status == PackagePartial {
					stats.PartialPackages++
				}
			}
		}
	}
	return stats
}
