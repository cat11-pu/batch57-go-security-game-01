package task

import "errors"

// errNotImplemented marks an entry point whose behaviour is still missing.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrKeyUnknown reports a setting key that was never registered.
	ErrKeyUnknown = errors.New("setting key is not registered")
	// ErrValueInvalid reports a value outside the allowed set of one setting.
	ErrValueInvalid = errors.New("value is not allowed for the setting")
	// ErrOutlineVersion reports a persisted outline written in a version this
	// store does not read.
	ErrOutlineVersion = errors.New("persisted outline version is not supported")
	// ErrOutlineCorrupt reports a persisted outline that is truncated or does
	// not match its checksum.
	ErrOutlineCorrupt = errors.New("persisted outline is truncated or corrupt")
	// ErrEffectivePresent reports that a loaded outline carried effective
	// values; those values are discarded and the user values are recomputed.
	ErrEffectivePresent = errors.New("persisted outline carried effective values")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid settings snapshot")
)

// CurrentOutlineVersion is the persisted outline version a store writes and
// reads when its configuration does not select one.
const CurrentOutlineVersion = 1

// SettingSpec registers one setting item.
type SettingSpec struct {
	// Key is the identifier used by every entry point.
	Key string
	// Values lists the allowed user values in ascending strength.
	Values []string
	// Default is the value used while the item has no user value.
	Default string
	// DeviceBound marks items whose effective value cannot exceed the
	// capability rank of the current device.
	DeviceBound bool
}

// Config configures one settings store.
type Config struct {
	// Capability is the capability rank of the current device; a device-bound
	// item cannot take an effective value stronger than this rank.
	Capability int
	// OutlineVersion is the persisted outline version this store reads and
	// writes. Zero selects CurrentOutlineVersion.
	OutlineVersion int
	// Settings registers the setting items of the store.
	Settings []SettingSpec
}

// LoadReport describes what one Load call did.
type LoadReport struct {
	// Items is the number of registered setting items.
	Items int
	// Restored is the number of user values applied from the outline.
	Restored int
	// Missing is the number of items left without a user value.
	Missing int
	// EffectiveDropped is the number of effective values found in the
	// outline and discarded.
	EffectiveDropped int
	// Fallback reports that the outline was corrupt and both layers were
	// reset to defaults.
	Fallback bool
}

// SettingsStats summarizes the registered items and the two layers.
type SettingsStats struct {
	// Items is the number of registered setting items.
	Items int
	// Set is the number of items with an explicit user value.
	Set int
	// Missing is the number of items without an explicit user value.
	Missing int
	// Fallbacks is the number of corrupt-outline fallbacks since the last
	// reset.
	Fallbacks int
	// Recomputed is the number of effective values recomputed by the most
	// recent successful load; it is zero before the first load and after a
	// reset.
	Recomputed int
}

// SettingsPersistenceSplit keeps the persisted layer (setting identifiers and
// user values only) apart from the memory layer (effective values recomputed
// for the current device capability).
type SettingsPersistenceSplit struct {
	capability int
	version    int
	specs      map[string]SettingSpec
	users      map[string]string
	set        map[string]bool
	effective  map[string]string
	fallbacks  int
	recomputed int
}

// NewSettingsPersistenceSplit creates a store from the configuration. Only the
// configuration is kept here; no user value or effective value exists yet.
func NewSettingsPersistenceSplit(cfg Config) *SettingsPersistenceSplit {
	specs := make(map[string]SettingSpec, len(cfg.Settings))
	for _, spec := range cfg.Settings {
		specs[spec.Key] = spec
	}
	return &SettingsPersistenceSplit{
		capability: cfg.Capability,
		version:    cfg.OutlineVersion,
		specs:      specs,
	}
}

// SetUser records one explicit user value after checking that the key is
// registered and the value belongs to the allowed set. A rejected call leaves
// the stored user value and the effective value untouched.
func (s *SettingsPersistenceSplit) SetUser(key, value string) error {
	return errNotImplemented
}

// Persist serializes the persisted layer. Only setting identifiers and user
// values are written; effective values never reach the output. Repeated calls
// over the same user values return identical bytes with items ordered by
// identifier.
func (s *SettingsPersistenceSplit) Persist() ([]byte, error) {
	return nil, errNotImplemented
}

// Load replaces both layers wholesale from a persisted outline. Effective
// values are recomputed for the capability of this store. An outline written
// by an unreadable version is rejected without touching the current layers; a
// truncated or checksum-failing outline falls back to all defaults and is
// reported.
func (s *SettingsPersistenceSplit) Load(data []byte) (LoadReport, error) {
	return LoadReport{}, errNotImplemented
}

// Effective reports the effective value of one setting item as computed for
// the capability of this store.
func (s *SettingsPersistenceSplit) Effective(key string) (string, error) {
	return "", errNotImplemented
}

// UserValue reports the user value of one setting item. An item without an
// explicit value reports its default.
func (s *SettingsPersistenceSplit) UserValue(key string) (string, error) {
	return "", errNotImplemented
}

// SetDefault changes the default of one setting item. Only items without an
// explicit user value follow the new default; the default itself is never
// written into the persisted outline.
func (s *SettingsPersistenceSplit) SetDefault(key, value string) error {
	return errNotImplemented
}

// Missing reports whether an item has no explicit user value. An item whose
// user value equals the default is still explicitly set.
func (s *SettingsPersistenceSplit) Missing(key string) (bool, error) {
	return false, errNotImplemented
}

// Snapshot serializes the two layers separately: the persisted layer holds the
// user values and the memory layer holds the recomputed effective values.
func (s *SettingsPersistenceSplit) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces both layers from a snapshot. Invalid snapshot data returns
// ErrInvalidSnapshot and leaves both layers unchanged.
func (s *SettingsPersistenceSplit) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the registered items and the two layers.
func (s *SettingsPersistenceSplit) Stats() SettingsStats {
	return SettingsStats{}
}

// Reset drops every user value, returns all items to their defaults with the
// effective values recomputed for the current capability, and clears the
// statistics.
func (s *SettingsPersistenceSplit) Reset() error {
	return errNotImplemented
}
