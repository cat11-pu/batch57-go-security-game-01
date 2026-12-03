package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// SquashedLayerGuard tracks images, their squash flag, layer marks and package
// lists, and answers attribution and advisory matching per image.
type SquashedLayerGuard struct {
	policy AttributionPolicy
}

// NewSquashedLayerGuard creates a guard with the configured policy.
func NewSquashedLayerGuard(cfg GuardConfig) *SquashedLayerGuard {
	return &SquashedLayerGuard{policy: cfg.Policy}
}

// AddImage registers an image identity with its squash flag. An image
// identity is non-empty and unique: the same identity with the same flag is an
// idempotent success, a different flag reports ErrMarkConflict and leaves the
// recorded image untouched.
func (g *SquashedLayerGuard) AddImage(id string, squashed bool) error {
	return errNotImplemented
}

// AddPackage appends one package version to a registered image. Blank names
// and versions report ErrInvalidPackage, unknown images report
// ErrImageNotFound. The same name and version is an idempotent success, while
// the same name with another version is recorded as a separate entry.
func (g *SquashedLayerGuard) AddPackage(imageID, name, version string) error {
	return errNotImplemented
}

// AddLayerMark records the layer marks of an image as one group. Marks are
// positive and strictly increasing; a blank group, a repeated mark, a
// decreasing mark or any non-positive mark reports ErrMarkConflict. A squashed
// image rejects every mark group with ErrMarkConflict and keeps zero layers.
// The first accepted group may be resubmitted unchanged; a second, different
// group reports ErrMarkConflict.
func (g *SquashedLayerGuard) AddLayerMark(imageID string, marks []int) error {
	return errNotImplemented
}

// Origin reports the layer that introduced a package. On a squashed image the
// answer is ErrOriginUnavailable and no layer number is produced. On an image
// that was declared layered but recorded no layer marks the answer is
// ErrHistoryLost, again without a layer number. Unknown images report
// ErrImageNotFound and unknown packages report ErrPackageNotFound. For an
// image with recorded marks, packages are laid out over the marks in
// registration order and the last mark covers any remaining packages.
func (g *SquashedLayerGuard) Origin(imageID, pkg string) (OriginView, error) {
	return OriginView{}, errNotImplemented
}

// Match reports every recorded package of an image whose name equals the
// advisory, compared case-insensitively. Matching only reads the package list,
// so it also answers for squashed images; such hits carry Known false and no
// layer number. Hits are ordered by package name and then version.
func (g *SquashedLayerGuard) Match(imageID, advisory string) ([]Hit, error) {
	return nil, errNotImplemented
}

// History reports the layer marks recorded for an image. Images without
// recorded marks report an empty list.
func (g *SquashedLayerGuard) History(imageID string) ([]int, error) {
	return nil, errNotImplemented
}

// ListLayers reports the layer numbers that attribution may use for an image.
// Squashed images and images without recorded marks report an empty list.
func (g *SquashedLayerGuard) ListLayers(imageID string) ([]int, error) {
	return nil, errNotImplemented
}

// Packages reports the recorded package versions of an image, ordered by
// package name and then version.
func (g *SquashedLayerGuard) Packages(imageID string) ([]PackageView, error) {
	return nil, errNotImplemented
}

// SetPolicy switches between the strict and the loose reporting policy.
// Anything outside the known pair reports ErrPolicyDenied and keeps the
// current policy.
func (g *SquashedLayerGuard) SetPolicy(p AttributionPolicy) error {
	return errNotImplemented
}

// Validate inspects the recorded images without changing state. Images are
// checked in identity order and the first inconsistency is returned. Under the
// strict policy an image that was declared layered but carries no layer marks
// reports ErrHistoryLost; under the loose policy such images are only counted
// in Stats. Repeated calls on the same state reach the same conclusion.
func (g *SquashedLayerGuard) Validate() error {
	return errNotImplemented
}

// Snapshot serializes the squash flags, layer marks, package lists, policy and
// counters of the guard.
func (g *SquashedLayerGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with snapshot content. Bytes that do not
// describe a consistent guard report ErrInvalidSnapshot and leave the current
// state untouched.
func (g *SquashedLayerGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes images, squashed images, attribution refusals, matching
// hits and unknown attributions.
func (g *SquashedLayerGuard) Stats() GuardStats {
	return GuardStats{}
}
