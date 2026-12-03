package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrBaseMissing reports a region package that names a base language
	// catalog which has not been loaded.
	ErrBaseMissing = errors.New("base catalog is not loaded")
	// ErrRegionInvalid reports a missing, malformed or unknown region code.
	ErrRegionInvalid = errors.New("region code is invalid")
	// ErrRevisionStale reports an override package whose revision is below the
	// effective revision or the revision floor of the region.
	ErrRevisionStale = errors.New("override revision is stale")
	// ErrPackageInvalid reports an empty override package, a blank key or a
	// non-positive revision.
	ErrPackageInvalid = errors.New("override package is invalid")
	// ErrKeyMissing reports a lookup for a key that neither the region override
	// nor the base catalog carries.
	ErrKeyMissing = errors.New("catalog key is missing")
	// ErrRegionExists reports a region that is already bound to another base
	// language catalog.
	ErrRegionExists = errors.New("region is bound to another base catalog")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid catalog snapshot")
)

// Lookup sources. Every successful lookup reports exactly one of these.
const (
	SourceRegion = "region"
	SourceBase   = "base"
)

// RegionOverrideEntry is one effective region override package: the region,
// the base language it sits on, the revision that produced it and the keys it
// replaces.
type RegionOverrideEntry struct {
	Region   string
	BaseTag  string
	Revision int
	Keys     []string
}

// CatalogState carries the complete content of an overlay so it can be
// restored later: base catalogs, region bindings, override packages, revisions
// and revision floors.
type CatalogState struct {
	Version   int
	Bases     map[string]map[string]string
	Bindings  map[string]string
	Overrides map[string]map[string]string
	Revisions map[string]int
	Floors    map[string]int
}

// CatalogStats summarizes the catalogs and overrides held by an overlay.
type CatalogStats struct {
	Bases     int
	Regions   int
	Keys      int
	Overrides int
}

// LocaleRegionOverlay keeps base language catalogs and per-region override
// packages with monotonic revisions and revision floors.
type LocaleRegionOverlay struct {
}

// NewLocaleRegionOverlay creates an empty overlay.
func NewLocaleRegionOverlay() *LocaleRegionOverlay {
	return &LocaleRegionOverlay{}
}

// LoadBase installs or replaces the catalog of one base language. Regions
// already bound to that language read the new catalog on their next lookup.
func (o *LocaleRegionOverlay) LoadBase(tag string, entries map[string]string) error {
	return errNotImplemented
}

// ApplyRegion installs one region override package on top of a base language
// catalog. A package is applied as a whole or rejected as a whole.
func (o *LocaleRegionOverlay) ApplyRegion(region, baseTag string, entries map[string]string, revision int) error {
	return errNotImplemented
}

// RemoveRegion drops the override package of one region so that all of its keys
// fall back to the base catalog again.
func (o *LocaleRegionOverlay) RemoveRegion(region string) error {
	return errNotImplemented
}

// Lookup resolves one key for one region and reports where the value came from.
func (o *LocaleRegionOverlay) Lookup(region, key string) (string, string, error) {
	return "", "", errNotImplemented
}

// Overridden lists the keys the effective package of one region replaces, in
// lexicographic order.
func (o *LocaleRegionOverlay) Overridden(region string) ([]string, error) {
	return nil, errNotImplemented
}

// Revision reports the revision of the effective package of one region.
func (o *LocaleRegionOverlay) Revision(region string) (int, error) {
	return 0, errNotImplemented
}

// SetRevisionFloor raises the revision floor of one region. The floor never
// moves down and never changes the effective package.
func (o *LocaleRegionOverlay) SetRevisionFloor(region string, rev int) error {
	return errNotImplemented
}

// HasRegion reports whether a region currently has an effective package.
func (o *LocaleRegionOverlay) HasRegion(region string) bool {
	return false
}

// Snapshot captures base catalogs, region bindings, override packages,
// revisions and revision floors.
func (o *LocaleRegionOverlay) Snapshot() (CatalogState, error) {
	return CatalogState{}, errNotImplemented
}

// Restore replaces the whole overlay content with a snapshot.
func (o *LocaleRegionOverlay) Restore(s CatalogState) error {
	return errNotImplemented
}

// Stats summarizes the base catalogs and region overrides held by the overlay.
func (o *LocaleRegionOverlay) Stats() CatalogStats {
	return CatalogStats{}
}
