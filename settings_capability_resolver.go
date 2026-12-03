package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrKeyUnknown reports an operation on a setting key that has not been
	// declared yet.
	ErrKeyUnknown = errors.New("setting key is not declared")
	// ErrValueUnknown reports a setting value outside the declared value set.
	ErrValueUnknown = errors.New("setting value is not declared")
	// ErrCapabilityUnknown reports a capability state token other than the
	// supported, unsupported and unknown states.
	ErrCapabilityUnknown = errors.New("capability state is not recognized")
	// ErrUserValueInvalid reports a player value outside the declared value
	// set.
	ErrUserValueInvalid = errors.New("player value is not one of the declared values")
	// ErrNoSupportedValue reports a setting whose values have no supported
	// entry at or below the player value.
	ErrNoSupportedValue = errors.New("no supported value for the setting")
	// ErrBackfillDenied reports a backfill on a key that is not declared or
	// has no legal effective value to write back.
	ErrBackfillDenied = errors.New("backfill is not allowed for the setting")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid settings snapshot")
)

// Capability states of one declared setting value. Only CapSupported makes a
// value usable; CapUnsupported and CapUnknown both make it unusable.
const (
	CapSupported   = "supported"
	CapUnsupported = "unsupported"
	CapUnknown     = "unknown"
)

// SettingEntry is the two-layer view of one declared setting: the value the
// player picked and the value that is actually honoured.
type SettingEntry struct {
	Key            string
	Values         []string
	UserValue      string
	EffectiveValue string
	Fallback       bool
}

// CapabilityMatrix records the capability state of every value of one
// setting.
type CapabilityMatrix struct {
	states map[string]string
}

// ApplyResult is the clipping outcome of one declared setting.
type ApplyResult struct {
	Key            string
	UserValue      string
	EffectiveValue string
	Supported      bool
}

// ApplyReport lists the clipping outcome of every declared setting in
// declaration order.
type ApplyReport struct {
	Results []ApplyResult
}

// Stats summarizes the settings held by one resolver.
type Stats struct {
	Keys      int
	WithUser  int
	Resolved  int
	Fallbacks int
	Backfills int
}

// SettingsCapabilityResolver keeps the player value and the effective value
// of every declared setting apart, clips the effective value against the
// capability matrix, and writes back only the effective layer.
type SettingsCapabilityResolver struct {
}

// NewSettingsCapabilityResolver creates an empty resolver.
func NewSettingsCapabilityResolver() *SettingsCapabilityResolver {
	return &SettingsCapabilityResolver{}
}

// Declare registers a setting key together with its ordered value set.
// Declaring the same key with the same value set again is idempotent.
func (r *SettingsCapabilityResolver) Declare(key string, values []string) error {
	return errNotImplemented
}

// SetCapability records the capability state of one declared value and
// recomputes the effective value of the setting.
func (r *SettingsCapabilityResolver) SetCapability(key, value, state string) error {
	return errNotImplemented
}

// SetUser records the value the player picked and recomputes the effective
// value of the setting.
func (r *SettingsCapabilityResolver) SetUser(key, value string) error {
	return errNotImplemented
}

// Effective reports the value that is currently honoured for one setting.
func (r *SettingsCapabilityResolver) Effective(key string) (string, error) {
	return "", errNotImplemented
}

// UserValue reports the value the player picked for one setting.
func (r *SettingsCapabilityResolver) UserValue(key string) (string, error) {
	return "", errNotImplemented
}

// Apply clips every declared setting and reports the outcome in declaration
// order.
func (r *SettingsCapabilityResolver) Apply() (ApplyReport, error) {
	return ApplyReport{}, errNotImplemented
}

// Backfill writes back the effective layer of one setting without touching
// the player value.
func (r *SettingsCapabilityResolver) Backfill(key string) error {
	return errNotImplemented
}

// Snapshot serializes the player values, effective values and capability
// states of the resolver.
func (r *SettingsCapabilityResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the resolver state with the snapshot content.
func (r *SettingsCapabilityResolver) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the declared settings, resolved settings and backfills.
func (r *SettingsCapabilityResolver) Stats() Stats {
	return Stats{}
}
