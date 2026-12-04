package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

var (
	// ErrMarkConflict reports an image whose squash flag or layer marks would
	// change after they have been recorded, or an image that cannot keep the
	// submitted mark group.
	ErrMarkConflict = errors.New("image mark conflict")
	// ErrOriginUnavailable reports an attribution request on a squashed image.
	ErrOriginUnavailable = errors.New("origin unavailable for squashed image")
	// ErrHistoryLost reports an attribution request on an image that was
	// declared layered but kept no layer history.
	ErrHistoryLost = errors.New("layer history lost")
	// ErrImageNotFound reports an image identity that was never registered.
	ErrImageNotFound = errors.New("image not found")
	// ErrPackageNotFound reports a package that is missing from a registered
	// image.
	ErrPackageNotFound = errors.New("package not found")
	// ErrInvalidImage reports a blank image identity.
	ErrInvalidImage = errors.New("invalid image identity")
	// ErrInvalidPackage reports a blank package name or version.
	ErrInvalidPackage = errors.New("invalid package identity")
	// ErrPolicyDenied reports an attribution policy outside the known pair.
	ErrPolicyDenied = errors.New("attribution policy denied")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid guard snapshot")
)

// AttributionPolicy selects how Validate reports images that claim layer
// history but carry none.
type AttributionPolicy int

const (
	// PolicyStrict makes Validate return ErrHistoryLost for an image that was
	// registered as layered but has no layer marks.
	PolicyStrict AttributionPolicy = 1
	// PolicyLoose keeps Validate quiet about such images and only counts them
	// in GuardStats.
	PolicyLoose AttributionPolicy = 2
)

// GuardConfig configures a SquashedLayerGuard. A zero or unknown policy falls
// back to PolicyStrict.
type GuardConfig struct {
	Policy AttributionPolicy
}

// OriginView is the attribution answer for one package. Known is false and
// Layer stays zero when the image cannot answer with a layer number.
type OriginView struct {
	Image string
	Name  string
	Layer int
	Known bool
}

// Hit is one package matched by an advisory. Known is false and Layer stays
// zero when the image cannot attribute the package to a layer.
type Hit struct {
	Name    string
	Version string
	Layer   int
	Known   bool
}

// PackageView is one recorded package version.
type PackageView struct {
	Name    string
	Version string
}

// GuardStats summarizes one guard. OriginRefused and MatchHits are running
// counters; Images, Squashed, UnknownOrigins and NoHistory describe the
// current state. Reading Stats never changes any of them.
type GuardStats struct {
	Images         int
	Squashed       int
	OriginRefused  int
	MatchHits      int
	UnknownOrigins int
	NoHistory      int
}

type imageState struct {
	mu       sync.Mutex
	id       string
	squashed bool
	marks    []int
	packages []PackageView
}

const snapshotVersion = 1

type snapshotImage struct {
	ID       string        `json:"id"`
	Squashed bool          `json:"squashed"`
	Marks    []int         `json:"marks"`
	Packages []PackageView `json:"packages"`
}

type guardSnapshot struct {
	Version int               `json:"version"`
	Policy  AttributionPolicy `json:"policy"`
	Stats   GuardStats        `json:"stats"`
	Images  []snapshotImage   `json:"images"`
}

// SquashedLayerGuard tracks images, their squash flag, layer marks and package
// lists, and answers attribution and advisory matching per image.
type SquashedLayerGuard struct {
	mu     sync.RWMutex
	images map[string]*imageState
	policy AttributionPolicy

	originRefused atomic.Int64
	matchHits     atomic.Int64
}

// NewSquashedLayerGuard creates a guard with the configured policy.
func NewSquashedLayerGuard(cfg GuardConfig) *SquashedLayerGuard {
	policy := cfg.Policy
	if policy != PolicyStrict && policy != PolicyLoose {
		policy = PolicyStrict
	}
	return &SquashedLayerGuard{
		images: make(map[string]*imageState),
		policy: policy,
	}
}

// AddImage registers an image identity with its squash flag. An image
// identity is non-empty and unique: the same identity with the same flag is an
// idempotent success, a different flag reports ErrMarkConflict and leaves the
// recorded image untouched.
func (g *SquashedLayerGuard) AddImage(id string, squashed bool) error {
	if strings.TrimSpace(id) == "" {
		return ErrInvalidImage
	}

	g.mu.RLock()
	if img := g.images[id]; img != nil {
		img.mu.Lock()
		sameFlag := img.squashed == squashed
		img.mu.Unlock()
		g.mu.RUnlock()
		if !sameFlag {
			return ErrMarkConflict
		}
		return nil
	}
	g.mu.RUnlock()

	g.mu.Lock()
	defer g.mu.Unlock()
	if img := g.images[id]; img != nil {
		if img.squashed != squashed {
			return ErrMarkConflict
		}
		return nil
	}
	if g.images == nil {
		g.images = make(map[string]*imageState)
	}
	g.images[id] = &imageState{id: id, squashed: squashed}
	return nil
}

// AddPackage appends one package version to a registered image. Blank names
// and versions report ErrInvalidPackage, unknown images report
// ErrImageNotFound. The same name and version is an idempotent success, while
// the same name with another version is recorded as a separate entry.
func (g *SquashedLayerGuard) AddPackage(imageID, name, version string) error {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(version) == "" {
		return ErrInvalidPackage
	}

	g.mu.RLock()
	defer g.mu.RUnlock()
	img := g.images[imageID]
	if img == nil {
		return ErrImageNotFound
	}

	img.mu.Lock()
	defer img.mu.Unlock()
	for _, pkg := range img.packages {
		if pkg.Name == name && pkg.Version == version {
			return nil
		}
	}
	img.packages = append(img.packages, PackageView{Name: name, Version: version})
	return nil
}

// AddLayerMark records the layer marks of an image as one group. Marks are
// positive and strictly increasing; a blank group, a repeated mark, a
// decreasing mark or any non-positive mark reports ErrMarkConflict. A squashed
// image rejects every mark group with ErrMarkConflict and keeps zero layers.
// The first accepted group may be resubmitted unchanged; a second, different
// group reports ErrMarkConflict.
func (g *SquashedLayerGuard) AddLayerMark(imageID string, marks []int) error {
	g.mu.RLock()
	defer g.mu.RUnlock()
	img := g.images[imageID]
	if img == nil {
		return ErrImageNotFound
	}

	img.mu.Lock()
	defer img.mu.Unlock()
	if img.squashed {
		return ErrMarkConflict
	}
	if len(marks) == 0 || !marksOrdered(marks) {
		return ErrMarkConflict
	}
	if len(img.marks) != 0 {
		if equalInts(img.marks, marks) {
			return nil
		}
		return ErrMarkConflict
	}
	img.marks = cloneInts(marks)
	return nil
}

// Origin reports the layer that introduced a package. On a squashed image the
// answer is ErrOriginUnavailable and no layer number is produced. On an image
// that was declared layered but recorded no layer marks the answer is
// ErrHistoryLost, again without a layer number. Unknown images report
// ErrImageNotFound and unknown packages report ErrPackageNotFound. For an
// image with recorded marks, packages are laid out over the marks in
// registration order and the last mark covers any remaining packages.
func (g *SquashedLayerGuard) Origin(imageID, pkg string) (OriginView, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	img := g.images[imageID]
	if img == nil {
		return OriginView{}, ErrImageNotFound
	}

	img.mu.Lock()
	defer img.mu.Unlock()
	if img.squashed {
		g.originRefused.Add(1)
		return OriginView{}, ErrOriginUnavailable
	}
	if len(img.marks) == 0 {
		g.originRefused.Add(1)
		return OriginView{}, ErrHistoryLost
	}

	index := -1
	for i, recorded := range img.packages {
		if recorded.Name == pkg {
			index = i
			break
		}
	}
	if index < 0 {
		return OriginView{}, ErrPackageNotFound
	}

	layerIndex := index
	if layerIndex >= len(img.marks) {
		layerIndex = len(img.marks) - 1
	}
	return OriginView{
		Image: imageID,
		Name:  pkg,
		Layer: img.marks[layerIndex],
		Known: true,
	}, nil
}

// Match reports every recorded package of an image whose name equals the
// advisory, compared case-insensitively. Matching only reads the package list,
// so it also answers for squashed images; such hits carry Known false and no
// layer number. Hits are ordered by package name and then version.
func (g *SquashedLayerGuard) Match(imageID, advisory string) ([]Hit, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	img := g.images[imageID]
	if img == nil {
		return nil, ErrImageNotFound
	}

	img.mu.Lock()
	defer img.mu.Unlock()
	known := !img.squashed && len(img.marks) > 0
	hits := make([]Hit, 0)
	for i, pkg := range img.packages {
		if !strings.EqualFold(pkg.Name, advisory) {
			continue
		}
		hit := Hit{Name: pkg.Name, Version: pkg.Version}
		if known {
			layerIndex := i
			if layerIndex >= len(img.marks) {
				layerIndex = len(img.marks) - 1
			}
			hit.Layer = img.marks[layerIndex]
			hit.Known = true
		}
		hits = append(hits, hit)
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Name == hits[j].Name {
			return hits[i].Version < hits[j].Version
		}
		return hits[i].Name < hits[j].Name
	})
	g.matchHits.Add(int64(len(hits)))
	return hits, nil
}

// History reports the layer marks recorded for an image. Images without
// recorded marks report an empty list.
func (g *SquashedLayerGuard) History(imageID string) ([]int, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	img := g.images[imageID]
	if img == nil {
		return nil, ErrImageNotFound
	}

	img.mu.Lock()
	defer img.mu.Unlock()
	if img.squashed {
		return []int{}, nil
	}
	return cloneInts(img.marks), nil
}

// ListLayers reports the layer numbers that attribution may use for an image.
// Squashed images and images without recorded marks report an empty list.
func (g *SquashedLayerGuard) ListLayers(imageID string) ([]int, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	img := g.images[imageID]
	if img == nil {
		return nil, ErrImageNotFound
	}

	img.mu.Lock()
	defer img.mu.Unlock()
	if img.squashed || len(img.marks) == 0 {
		return []int{}, nil
	}
	return cloneInts(img.marks), nil
}

// Packages reports the recorded package versions of an image, ordered by
// package name and then version.
func (g *SquashedLayerGuard) Packages(imageID string) ([]PackageView, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	img := g.images[imageID]
	if img == nil {
		return nil, ErrImageNotFound
	}

	img.mu.Lock()
	defer img.mu.Unlock()
	packages := clonePackages(img.packages)
	sortPackageViews(packages)
	return packages, nil
}

// SetPolicy switches between the strict and the loose reporting policy.
// Anything outside the known pair reports ErrPolicyDenied and keeps the
// current policy.
func (g *SquashedLayerGuard) SetPolicy(p AttributionPolicy) error {
	if p != PolicyStrict && p != PolicyLoose {
		return ErrPolicyDenied
	}
	g.mu.Lock()
	g.policy = p
	g.mu.Unlock()
	return nil
}

// Validate inspects the recorded images without changing state. Images are
// checked in identity order and the first inconsistency is returned. Under the
// strict policy an image that was declared layered but carries no layer marks
// reports ErrHistoryLost; under the loose policy such images are only counted
// in Stats. Repeated calls on the same state reach the same conclusion.
func (g *SquashedLayerGuard) Validate() error {
	g.mu.RLock()
	defer g.mu.RUnlock()

	ids := make([]string, 0, len(g.images))
	for id := range g.images {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	strict := effectivePolicy(g.policy) == PolicyStrict
	for _, id := range ids {
		img := g.images[id]
		img.mu.Lock()
		err := validateImageState(img, strict)
		img.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// Snapshot serializes the squash flags, layer marks, package lists, policy and
// counters of the guard.
func (g *SquashedLayerGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := make([]string, 0, len(g.images))
	for id := range g.images {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	state := guardSnapshot{
		Version: snapshotVersion,
		Policy:  effectivePolicy(g.policy),
		Stats: GuardStats{
			OriginRefused: int(g.originRefused.Load()),
			MatchHits:     int(g.matchHits.Load()),
		},
		Images: make([]snapshotImage, 0, len(ids)),
	}
	for _, id := range ids {
		img := g.images[id]
		state.Images = append(state.Images, snapshotImage{
			ID:       img.id,
			Squashed: img.squashed,
			Marks:    cloneInts(img.marks),
			Packages: clonePackages(img.packages),
		})
		state.Stats.Images++
		if img.squashed {
			state.Stats.Squashed++
		}
		if !img.squashed && len(img.marks) == 0 {
			state.Stats.NoHistory++
		}
		if img.squashed || len(img.marks) == 0 {
			state.Stats.UnknownOrigins += len(img.packages)
		}
	}
	return json.Marshal(state)
}

// Restore replaces the guard state with snapshot content. Bytes that do not
// describe a consistent guard report ErrInvalidSnapshot and leave the current
// state untouched.
func (g *SquashedLayerGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}
	var state guardSnapshot
	if err := json.Unmarshal(data, &state); err != nil || state.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if state.Policy != PolicyStrict && state.Policy != PolicyLoose {
		return ErrInvalidSnapshot
	}
	if state.Stats.OriginRefused < 0 || state.Stats.MatchHits < 0 {
		return ErrInvalidSnapshot
	}

	images := make(map[string]*imageState, len(state.Images))
	stats := GuardStats{
		OriginRefused: state.Stats.OriginRefused,
		MatchHits:     state.Stats.MatchHits,
	}
	for _, item := range state.Images {
		if strings.TrimSpace(item.ID) == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := images[item.ID]; exists {
			return ErrInvalidSnapshot
		}
		if item.Squashed && len(item.Marks) != 0 {
			return ErrInvalidSnapshot
		}
		if len(item.Marks) != 0 && !marksOrdered(item.Marks) {
			return ErrInvalidSnapshot
		}
		if !packagesValid(item.Packages) {
			return ErrInvalidSnapshot
		}

		images[item.ID] = &imageState{
			id:       item.ID,
			squashed: item.Squashed,
			marks:    cloneInts(item.Marks),
			packages: clonePackages(item.Packages),
		}
		stats.Images++
		if item.Squashed {
			stats.Squashed++
		}
		if !item.Squashed && len(item.Marks) == 0 {
			stats.NoHistory++
		}
		if item.Squashed || len(item.Marks) == 0 {
			stats.UnknownOrigins += len(item.Packages)
		}
	}
	if stats.Images != state.Stats.Images ||
		stats.Squashed != state.Stats.Squashed ||
		stats.NoHistory != state.Stats.NoHistory ||
		stats.UnknownOrigins != state.Stats.UnknownOrigins {
		return ErrInvalidSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.images = images
	g.policy = state.Policy
	g.originRefused.Store(int64(stats.OriginRefused))
	g.matchHits.Store(int64(stats.MatchHits))
	return nil
}

// Stats summarizes images, squashed images, attribution refusals, matching
// hits and unknown attributions.
func (g *SquashedLayerGuard) Stats() GuardStats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	stats := GuardStats{
		Images:        len(g.images),
		OriginRefused: int(g.originRefused.Load()),
		MatchHits:     int(g.matchHits.Load()),
	}
	for _, img := range g.images {
		img.mu.Lock()
		if img.squashed {
			stats.Squashed++
		}
		if !img.squashed && len(img.marks) == 0 {
			stats.NoHistory++
		}
		if img.squashed || len(img.marks) == 0 {
			stats.UnknownOrigins += len(img.packages)
		}
		img.mu.Unlock()
	}
	return stats
}

func marksOrdered(marks []int) bool {
	for i, mark := range marks {
		if mark <= 0 {
			return false
		}
		if i > 0 && mark <= marks[i-1] {
			return false
		}
	}
	return true
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func cloneInts(values []int) []int {
	result := make([]int, len(values))
	copy(result, values)
	return result
}

func clonePackages(packages []PackageView) []PackageView {
	result := make([]PackageView, len(packages))
	copy(result, packages)
	return result
}

func sortPackageViews(packages []PackageView) {
	sort.Slice(packages, func(i, j int) bool {
		if packages[i].Name == packages[j].Name {
			return packages[i].Version < packages[j].Version
		}
		return packages[i].Name < packages[j].Name
	})
}

func packagesValid(packages []PackageView) bool {
	type packageKey struct {
		name    string
		version string
	}
	seen := make(map[packageKey]struct{}, len(packages))
	for _, pkg := range packages {
		if strings.TrimSpace(pkg.Name) == "" || strings.TrimSpace(pkg.Version) == "" {
			return false
		}
		key := packageKey{name: pkg.Name, version: pkg.Version}
		if _, exists := seen[key]; exists {
			return false
		}
		seen[key] = struct{}{}
	}
	return true
}

func effectivePolicy(policy AttributionPolicy) AttributionPolicy {
	if policy == PolicyLoose {
		return PolicyLoose
	}
	return PolicyStrict
}

func validateImageState(img *imageState, strict bool) error {
	if img.squashed {
		if len(img.marks) != 0 {
			return ErrMarkConflict
		}
		if !packagesValid(img.packages) {
			return ErrInvalidPackage
		}
		return nil
	}
	if len(img.marks) != 0 && !marksOrdered(img.marks) {
		return ErrMarkConflict
	}
	if len(img.marks) == 0 && strict {
		return ErrHistoryLost
	}
	if !packagesValid(img.packages) {
		return ErrInvalidPackage
	}
	if len(img.marks) != 0 {
		maxLayer := img.marks[len(img.marks)-1]
		for i := range img.packages {
			layerIndex := i
			if layerIndex >= len(img.marks) {
				layerIndex = len(img.marks) - 1
			}
			layer := img.marks[layerIndex]
			if layer <= 0 || layer > maxLayer {
				return ErrMarkConflict
			}
		}
	}
	return nil
}
