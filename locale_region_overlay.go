package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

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

const catalogStateVersion = 1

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
	mu sync.RWMutex

	bases     map[string]map[string]string
	bindings  map[string]string
	overrides map[string]map[string]string
	revisions map[string]int
	floors    map[string]int
}

// NewLocaleRegionOverlay creates an empty overlay.
func NewLocaleRegionOverlay() *LocaleRegionOverlay {
	return &LocaleRegionOverlay{
		bases:     make(map[string]map[string]string),
		bindings:  make(map[string]string),
		overrides: make(map[string]map[string]string),
		revisions: make(map[string]int),
		floors:    make(map[string]int),
	}
}

// LoadBase installs or replaces the catalog of one base language. Regions
// already bound to that language read the new catalog on their next lookup.
func (o *LocaleRegionOverlay) LoadBase(tag string, entries map[string]string) error {
	copied := cloneEntries(entries)

	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureMaps()
	o.bases[tag] = copied
	return nil
}

// ApplyRegion installs one region override package on top of a base language
// catalog. A package is applied as a whole or rejected as a whole.
func (o *LocaleRegionOverlay) ApplyRegion(region, baseTag string, entries map[string]string, revision int) error {
	if !validRegion(region) {
		return ErrRegionInvalid
	}

	copied, err := clonePackage(entries, revision)
	if err != nil {
		return err
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureMaps()

	if _, ok := o.bases[baseTag]; !ok {
		return ErrBaseMissing
	}
	if boundTag, ok := o.bindings[region]; ok && boundTag != baseTag {
		return ErrRegionExists
	}

	floor := o.floors[region]
	lastRevision := o.revisions[region]
	if revision < floor || revision < lastRevision {
		return ErrRevisionStale
	}
	if _, ok := o.overrides[region]; ok && revision == lastRevision {
		return nil
	}

	o.bindings[region] = baseTag
	o.overrides[region] = copied
	o.revisions[region] = revision
	return nil
}

// RemoveRegion drops the override package of one region so that all of its keys
// fall back to the base catalog again.
func (o *LocaleRegionOverlay) RemoveRegion(region string) error {
	if !validRegion(region) {
		return ErrRegionInvalid
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureMaps()

	if _, ok := o.bindings[region]; !ok {
		return ErrRegionInvalid
	}
	delete(o.overrides, region)
	return nil
}

// Lookup resolves one key for one region and reports where the value came from.
func (o *LocaleRegionOverlay) Lookup(region, key string) (string, string, error) {
	if !validRegion(region) {
		return "", "", ErrRegionInvalid
	}

	o.mu.RLock()
	defer o.mu.RUnlock()

	baseTag, ok := o.bindings[region]
	if !ok {
		return "", "", ErrRegionInvalid
	}

	if entries, ok := o.overrides[region]; ok {
		if value, found := entries[key]; found {
			return value, SourceRegion, nil
		}
	}

	base := o.bases[baseTag]
	if value, found := base[key]; found {
		return value, SourceBase, nil
	}
	return "", "", ErrKeyMissing
}

// Overridden lists the keys the effective package of one region replaces, in
// lexicographic order.
func (o *LocaleRegionOverlay) Overridden(region string) ([]string, error) {
	if !validRegion(region) {
		return nil, ErrRegionInvalid
	}

	o.mu.RLock()
	defer o.mu.RUnlock()

	if _, ok := o.bindings[region]; !ok {
		return nil, ErrRegionInvalid
	}

	entries := o.overrides[region]
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}

// Revision reports the revision of the effective package of one region.
func (o *LocaleRegionOverlay) Revision(region string) (int, error) {
	if !validRegion(region) {
		return 0, ErrRegionInvalid
	}

	o.mu.RLock()
	defer o.mu.RUnlock()

	if _, ok := o.bindings[region]; !ok {
		return 0, ErrRegionInvalid
	}
	return o.revisions[region], nil
}

// SetRevisionFloor raises the revision floor of one region. The floor never
// moves down and never changes the effective package.
func (o *LocaleRegionOverlay) SetRevisionFloor(region string, rev int) error {
	if !validRegion(region) {
		return ErrRegionInvalid
	}
	if rev < 0 {
		return ErrPackageInvalid
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.ensureMaps()

	if _, ok := o.bindings[region]; !ok {
		return ErrRegionInvalid
	}
	if rev > o.floors[region] {
		o.floors[region] = rev
	}
	return nil
}

// HasRegion reports whether a region currently has an effective package.
func (o *LocaleRegionOverlay) HasRegion(region string) bool {
	if !validRegion(region) {
		return false
	}

	o.mu.RLock()
	defer o.mu.RUnlock()
	_, ok := o.overrides[region]
	return ok
}

// Snapshot captures base catalogs, region bindings, override packages,
// revisions and revision floors.
func (o *LocaleRegionOverlay) Snapshot() (CatalogState, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()

	state := CatalogState{
		Version:   catalogStateVersion,
		Bases:     make(map[string]map[string]string, len(o.bases)),
		Bindings:  make(map[string]string, len(o.bindings)),
		Overrides: make(map[string]map[string]string, len(o.overrides)),
		Revisions: make(map[string]int, len(o.revisions)),
		Floors:    make(map[string]int, len(o.floors)),
	}
	for tag, entries := range o.bases {
		state.Bases[tag] = cloneEntries(entries)
	}
	for region, tag := range o.bindings {
		state.Bindings[region] = tag
	}
	for region, entries := range o.overrides {
		state.Overrides[region] = cloneEntries(entries)
	}
	for region, revision := range o.revisions {
		state.Revisions[region] = revision
	}
	for region, floor := range o.floors {
		state.Floors[region] = floor
	}
	return state, nil
}

// Restore replaces the whole overlay content with a snapshot.
func (o *LocaleRegionOverlay) Restore(s CatalogState) error {
	state, err := validateAndCloneState(s)
	if err != nil {
		return err
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	o.bases = state.Bases
	o.bindings = state.Bindings
	o.overrides = state.Overrides
	o.revisions = state.Revisions
	o.floors = state.Floors
	return nil
}

// Stats summarizes the base catalogs and region overrides held by the overlay.
func (o *LocaleRegionOverlay) Stats() CatalogStats {
	o.mu.RLock()
	defer o.mu.RUnlock()

	stats := CatalogStats{Bases: len(o.bases), Regions: len(o.overrides)}
	for _, entries := range o.bases {
		stats.Keys += len(entries)
	}
	for _, entries := range o.overrides {
		stats.Overrides += len(entries)
	}
	return stats
}

func (o *LocaleRegionOverlay) ensureMaps() {
	if o.bases == nil {
		o.bases = make(map[string]map[string]string)
	}
	if o.bindings == nil {
		o.bindings = make(map[string]string)
	}
	if o.overrides == nil {
		o.overrides = make(map[string]map[string]string)
	}
	if o.revisions == nil {
		o.revisions = make(map[string]int)
	}
	if o.floors == nil {
		o.floors = make(map[string]int)
	}
}

func cloneEntries(entries map[string]string) map[string]string {
	copied := make(map[string]string, len(entries))
	for key, value := range entries {
		copied[key] = value
	}
	return copied
}

func clonePackage(entries map[string]string, revision int) (map[string]string, error) {
	if revision <= 0 || len(entries) == 0 {
		return nil, ErrPackageInvalid
	}
	copied := make(map[string]string, len(entries))
	for key, value := range entries {
		if key == "" {
			return nil, ErrPackageInvalid
		}
		copied[key] = value
	}
	return copied, nil
}

func validRegion(region string) bool {
	parts := strings.Split(region, "-")
	if len(parts) != 2 {
		return false
	}

	language, territory := parts[0], parts[1]
	if len(language) < 2 || len(language) > 3 {
		return false
	}
	for _, ch := range language {
		if ch < 'a' || ch > 'z' {
			return false
		}
	}

	if len(territory) == 2 {
		for _, ch := range territory {
			if ch < 'A' || ch > 'Z' {
				return false
			}
		}
		return true
	}
	if len(territory) == 3 {
		for _, ch := range territory {
			if ch < '0' || ch > '9' {
				return false
			}
		}
		return true
	}
	return false
}

func validateAndCloneState(s CatalogState) (CatalogState, error) {
	if s.Version != catalogStateVersion {
		return CatalogState{}, ErrInvalidSnapshot
	}

	state := CatalogState{
		Version:   catalogStateVersion,
		Bases:     make(map[string]map[string]string, len(s.Bases)),
		Bindings:  make(map[string]string, len(s.Bindings)),
		Overrides: make(map[string]map[string]string, len(s.Overrides)),
		Revisions: make(map[string]int, len(s.Revisions)),
		Floors:    make(map[string]int, len(s.Floors)),
	}
	for tag, entries := range s.Bases {
		state.Bases[tag] = cloneEntries(entries)
	}
	for region, tag := range s.Bindings {
		if !validRegion(region) {
			return CatalogState{}, ErrInvalidSnapshot
		}
		if _, ok := state.Bases[tag]; !ok {
			return CatalogState{}, ErrInvalidSnapshot
		}
		state.Bindings[region] = tag
	}
	for region, entries := range s.Overrides {
		if !validRegion(region) || len(entries) == 0 {
			return CatalogState{}, ErrInvalidSnapshot
		}
		if _, ok := state.Bindings[region]; !ok {
			return CatalogState{}, ErrInvalidSnapshot
		}
		revision, ok := s.Revisions[region]
		if !ok || revision <= 0 {
			return CatalogState{}, ErrInvalidSnapshot
		}
		copied := make(map[string]string, len(entries))
		for key, value := range entries {
			if key == "" {
				return CatalogState{}, ErrInvalidSnapshot
			}
			copied[key] = value
		}
		state.Overrides[region] = copied
		state.Revisions[region] = revision
	}
	for region, revision := range s.Revisions {
		if !validRegion(region) {
			return CatalogState{}, ErrInvalidSnapshot
		}
		if _, ok := state.Bindings[region]; !ok {
			return CatalogState{}, ErrInvalidSnapshot
		}
		if revision <= 0 {
			return CatalogState{}, ErrInvalidSnapshot
		}
		if _, exists := state.Revisions[region]; !exists {
			state.Revisions[region] = revision
		}
	}
	for region, floor := range s.Floors {
		if !validRegion(region) || floor < 0 {
			return CatalogState{}, ErrInvalidSnapshot
		}
		if _, ok := state.Bindings[region]; !ok {
			return CatalogState{}, ErrInvalidSnapshot
		}
		state.Floors[region] = floor
	}
	return state, nil
}
