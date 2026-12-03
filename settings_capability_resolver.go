package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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
	mu        sync.RWMutex
	entries   map[string]*settingState
	order     []string
	backfills int
}

// settingState is the internal two-layer state of one declared setting. The
// layers are only mutated while the resolver lock is held, so a reader can
// never observe a half-applied update.
type settingState struct {
	values    []string
	index     map[string]int
	caps      map[string]string
	userSet   bool
	user      string
	resolved  bool
	effective string
	fallback  bool
}

// NewSettingsCapabilityResolver creates an empty resolver.
func NewSettingsCapabilityResolver() *SettingsCapabilityResolver {
	return &SettingsCapabilityResolver{
		entries: make(map[string]*settingState),
	}
}

// Declare registers a setting key together with its ordered value set.
// Declaring the same key with the same value set again is idempotent.
func (r *SettingsCapabilityResolver) Declare(key string, values []string) error {
	if key == "" {
		return ErrKeyUnknown
	}
	if len(values) == 0 {
		return ErrValueUnknown
	}
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value == "" {
			return ErrValueUnknown
		}
		if _, dup := seen[value]; dup {
			return ErrValueUnknown
		}
		seen[value] = struct{}{}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if existing, ok := r.entries[key]; ok {
		if !sameStringSlice(existing.values, values) {
			return ErrValueUnknown
		}
		return nil
	}

	index := make(map[string]int, len(values))
	for position, value := range values {
		index[value] = position
	}
	valuesCopy := append([]string(nil), values...)
	r.entries[key] = &settingState{
		values: valuesCopy,
		index:  index,
		caps:   make(map[string]string),
	}
	r.order = append(r.order, key)
	return nil
}

// SetCapability records the capability state of one declared value and
// recomputes the effective value of the setting.
func (r *SettingsCapabilityResolver) SetCapability(key, value, state string) error {
	if state != CapSupported && state != CapUnsupported && state != CapUnknown {
		return ErrCapabilityUnknown
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.entries[key]
	if !ok {
		return ErrKeyUnknown
	}
	if _, ok := entry.index[value]; !ok {
		return ErrValueUnknown
	}

	// Repeating the same state is idempotent and must not produce any change.
	if entry.caps[value] == state {
		return nil
	}

	// The capability snapshot lands first; the effective layer is recomputed
	// afterwards from the new snapshot.
	entry.caps[value] = state
	entry.recompute()
	if entry.userSet && !entry.resolved {
		return ErrNoSupportedValue
	}
	return nil
}

// SetUser records the value the player picked and recomputes the effective
// value of the setting.
func (r *SettingsCapabilityResolver) SetUser(key, value string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.entries[key]
	if !ok {
		return ErrKeyUnknown
	}
	if _, ok := entry.index[value]; !ok {
		return ErrUserValueInvalid
	}

	// Both layers are updated inside the same locked operation: either the
	// clip succeeds and the effective layer moves with the player value, or
	// the player value is still stored while the last legal effective value
	// is retained.
	entry.userSet = true
	entry.user = value
	entry.recompute()
	if !entry.resolved {
		return ErrNoSupportedValue
	}
	return nil
}

// Effective reports the value that is currently honoured for one setting.
func (r *SettingsCapabilityResolver) Effective(key string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry, ok := r.entries[key]
	if !ok {
		return "", ErrKeyUnknown
	}
	if !entry.resolved {
		return entry.effective, ErrNoSupportedValue
	}
	return entry.effective, nil
}

// UserValue reports the value the player picked for one setting.
func (r *SettingsCapabilityResolver) UserValue(key string) (string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry, ok := r.entries[key]
	if !ok {
		return "", ErrKeyUnknown
	}
	if !entry.userSet {
		return "", nil
	}
	return entry.user, nil
}

// Apply clips every declared setting and reports the outcome in declaration
// order.
func (r *SettingsCapabilityResolver) Apply() (ApplyReport, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	report := ApplyReport{Results: make([]ApplyResult, 0, len(r.order))}
	var unresolved bool
	for _, key := range r.order {
		entry := r.entries[key]
		supported := entry.resolved
		if entry.userSet && !entry.resolved {
			unresolved = true
		}
		report.Results = append(report.Results, ApplyResult{
			Key:            key,
			UserValue:      entry.user,
			EffectiveValue: entry.effective,
			Supported:      supported,
		})
	}
	if unresolved {
		return report, ErrNoSupportedValue
	}
	return report, nil
}

// Backfill writes back the effective layer of one setting without touching
// the player value.
func (r *SettingsCapabilityResolver) Backfill(key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.entries[key]
	if !ok || !entry.userSet || !entry.resolved {
		return ErrBackfillDenied
	}

	// Only the effective layer is written back; the player value is never
	// touched by a backfill.
	r.backfills++
	return nil
}

// Snapshot serializes the player values, effective values and capability
// states of the resolver.
func (r *SettingsCapabilityResolver) Snapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	snap := snapshotData{
		Version:   1,
		Entries:   []snapshotEntry{},
		Backfills: r.backfills,
	}
	for _, key := range r.order {
		entry := r.entries[key]
		caps := make(map[string]string, len(entry.caps))
		for _, value := range entry.values {
			state, ok := entry.caps[value]
			if !ok {
				// Unrecorded capability is unknown, which clips as
				// unsupported.
				continue
			}
			if state != CapSupported && state != CapUnsupported && state != CapUnknown {
				continue
			}
			caps[value] = state
		}
		snap.Entries = append(snap.Entries, snapshotEntry{
			Key:            key,
			Values:         append([]string(nil), entry.values...),
			Capabilities:   caps,
			UserSet:        entry.userSet,
			UserValue:      entry.user,
			HasEffective:   entry.resolved || entry.effective != "",
			EffectiveValue: entry.effective,
			Resolved:       entry.resolved,
			Fallback:       entry.fallback,
		})
	}
	return json.Marshal(&snap)
}

// Restore replaces the resolver state with the snapshot content.
func (r *SettingsCapabilityResolver) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != 1 {
		return ErrInvalidSnapshot
	}
	if snap.Entries == nil {
		return ErrInvalidSnapshot
	}
	if snap.Backfills < 0 {
		return ErrInvalidSnapshot
	}

	entries := make(map[string]*settingState, len(snap.Entries))
	order := make([]string, 0, len(snap.Entries))
	for _, record := range snap.Entries {
		if record.Key == "" || len(record.Values) == 0 {
			return ErrInvalidSnapshot
		}
		index := make(map[string]int, len(record.Values))
		for position, value := range record.Values {
			if value == "" {
				return ErrInvalidSnapshot
			}
			if _, dup := index[value]; dup {
				return ErrInvalidSnapshot
			}
			index[value] = position
		}
		if _, dup := entries[record.Key]; dup {
			return ErrInvalidSnapshot
		}

		caps := make(map[string]string, len(record.Capabilities))
		for value, state := range record.Capabilities {
			if _, ok := index[value]; !ok {
				return ErrInvalidSnapshot
			}
			if state != CapSupported && state != CapUnsupported && state != CapUnknown {
				return ErrInvalidSnapshot
			}
			caps[value] = state
		}

		if record.UserSet {
			if _, ok := index[record.UserValue]; !ok {
				return ErrInvalidSnapshot
			}
		} else if record.UserValue != "" {
			return ErrInvalidSnapshot
		}
		if record.HasEffective {
			if _, ok := index[record.EffectiveValue]; !ok {
				return ErrInvalidSnapshot
			}
		} else if record.EffectiveValue != "" || record.Resolved {
			return ErrInvalidSnapshot
		}

		entry := &settingState{
			values:    append([]string(nil), record.Values...),
			index:     index,
			caps:      caps,
			userSet:   record.UserSet,
			user:      record.UserValue,
			effective: record.EffectiveValue,
			fallback:  record.Fallback,
		}

		// Recompute from the restored capability snapshot and the player
		// value, then require the stored effective layer to match. This
		// proves both layers and the capability snapshot came from one
		// consistent capture.
		entry.recompute()
		if entry.resolved != record.Resolved {
			return ErrInvalidSnapshot
		}
		if entry.resolved && entry.effective != record.EffectiveValue {
			return ErrInvalidSnapshot
		}
		if entry.fallback != record.Fallback {
			return ErrInvalidSnapshot
		}

		entries[record.Key] = entry
		order = append(order, record.Key)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = entries
	r.order = order
	r.backfills = snap.Backfills
	return nil
}

// Stats summarizes the declared settings, resolved settings and backfills.
func (r *SettingsCapabilityResolver) Stats() Stats {
	r.mu.RLock()
	defer r.mu.RUnlock()

	stats := Stats{
		Keys:      len(r.order),
		Backfills: r.backfills,
	}
	for _, key := range r.order {
		entry := r.entries[key]
		if entry.userSet {
			stats.WithUser++
		}
		if entry.resolved {
			stats.Resolved++
		}
		if entry.fallback {
			stats.Fallbacks++
		}
	}
	return stats
}

// recompute clips the effective layer from the player value against the
// current capability snapshot. Falling back walks strictly downward through
// the declared value set one step at a time and stops at the nearest
// supported value; it never skips a tier or rolls back upward past the
// bottom. When no supported value exists at or below the player value, the
// last legal effective value is preserved and the entry stays unresolved.
func (s *settingState) recompute() {
	s.resolved = false
	s.fallback = false
	if !s.userSet {
		s.effective = ""
		return
	}

	start, ok := s.index[s.user]
	if !ok {
		return
	}
	for position := start; position >= 0; position-- {
		// Only an explicit supported state is usable. An unrecorded state is
		// unknown, and unknown clips exactly like unsupported: the walk
		// continues downward instead of treating the value as supported.
		if state, known := s.caps[s.values[position]]; known && state == CapSupported {
			s.effective = s.values[position]
			s.resolved = true
			s.fallback = position < start
			return
		}
	}
}

// sameStringSlice reports whether two value sets carry the same values in the
// same order; declaration order defines the fallback direction.
func sameStringSlice(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for position := range left {
		if left[position] != right[position] {
			return false
		}
	}
	return true
}

// snapshotEntry is the on-disk view of one declared setting. It carries both
// layers together with the full capability snapshot so a restore can
// recompute the same effective value.
type snapshotEntry struct {
	Key            string            `json:"key"`
	Values         []string          `json:"values"`
	Capabilities   map[string]string `json:"capabilities"`
	UserSet        bool              `json:"user_set"`
	UserValue      string            `json:"user_value"`
	HasEffective   bool              `json:"has_effective"`
	EffectiveValue string            `json:"effective_value"`
	Resolved       bool              `json:"resolved"`
	Fallback       bool              `json:"fallback"`
}

// snapshotData is the complete serialized state of one resolver.
type snapshotData struct {
	Version   int             `json:"version"`
	Entries   []snapshotEntry `json:"entries"`
	Backfills int             `json:"backfills"`
}
