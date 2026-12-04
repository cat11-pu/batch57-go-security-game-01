package task

import (
	"errors"
	"sort"
	"sync"
	"unicode"
)

var (
	// ErrPresetUnknown reports a preset id that has never been defined and is
	// not the reserved custom preset.
	ErrPresetUnknown = errors.New("preset is not defined")
	// ErrKeyUnknown reports a setting key that is missing from the factory
	// baseline supplied to the constructor.
	ErrKeyUnknown = errors.New("setting key is not known")
	// ErrValueInvalid reports a blank or oversized preset id, a blank or
	// oversized setting value, or a value that contains control characters.
	ErrValueInvalid = errors.New("preset id or setting value is invalid")
	// ErrDeviationMissing reports a key that has no active player deviation.
	ErrDeviationMissing = errors.New("setting key has no active deviation")
	// ErrPresetLocked reports a redefinition of a preset that has already been
	// applied, and any definition of the reserved custom preset.
	ErrPresetLocked = errors.New("preset is locked")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid settings snapshot")
	// ErrNoPreset reports a current preset query before any preset has been
	// applied.
	ErrNoPreset = errors.New("no preset has been applied")
)

const (
	// CustomPresetID is the reserved preset that rebuilds the effective values
	// from the deviation set instead of from its own baseline.
	CustomPresetID = "custom"
	// MaxPresetIDLength is the longest accepted preset id in bytes.
	MaxPresetIDLength = 64
	// MaxValueLength is the longest accepted setting value in bytes.
	MaxValueLength = 64
)

// SettingEntry is one setting item: its key, the value currently in effect and
// whether the player tuned it away from the preset baseline.
type SettingEntry struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Deviated bool   `json:"deviated"`
}

// DeviationSet is the set of setting items the player tuned individually, with
// the player value recorded for every deviated key.
type DeviationSet struct {
	Values map[string]string `json:"values"`
}

// ApplyReport summarizes one preset application: the preset id that was
// applied, the following items whose effective value changed, and the deviated
// items whose player value was kept. Changed and Retained are sorted by
// setting key and never contain duplicates.
type ApplyReport struct {
	Preset   string   `json:"preset"`
	Changed  []string `json:"changed"`
	Retained []string `json:"retained"`
}

// Snapshot is the portable state of one preset registry: the current preset,
// every defined preset baseline, the most recent normal preset, the set of
// presets that were already applied, the deviation set and the effective value
// of every setting item.
type Snapshot struct {
	Preset     string                       `json:"preset"`
	Presets    map[string]map[string]string `json:"presets"`
	LastBase   string                       `json:"last_base"`
	Locked     []string                     `json:"locked"`
	Deviations DeviationSet                 `json:"deviations"`
	Effective  map[string]string            `json:"effective"`
	Applies    int                          `json:"applies"`
}

// Stats summarizes one registry: the number of defined presets, the number of
// active deviations and the number of successful preset applications.
// Applies counts every successful ApplyPreset call, including repeated calls
// that change no value.
type Stats struct {
	Presets    int `json:"presets"`
	Deviations int `json:"deviations"`
	Applies    int `json:"applies"`
}

// SettingsPresetDeviation keeps the factory baseline of every setting item,
// the defined preset baselines, the player deviations and the effective value
// of every item.
type SettingsPresetDeviation struct {
	mu         sync.Mutex
	factory    map[string]string
	presets    map[string]map[string]string
	locked     map[string]bool
	current    string
	lastBase   string
	deviations map[string]string
	effective  map[string]string
	applies    int
}

// NewSettingsPresetDeviation creates a registry whose setting items start at
// the factory values. Keys of the factory map are the only known setting keys.
func NewSettingsPresetDeviation(factory map[string]string) *SettingsPresetDeviation {
	registry := &SettingsPresetDeviation{
		factory:    make(map[string]string, len(factory)),
		presets:    make(map[string]map[string]string),
		locked:     make(map[string]bool),
		deviations: make(map[string]string),
		effective:  make(map[string]string, len(factory)),
	}
	for key, value := range factory {
		registry.factory[key] = value
		registry.effective[key] = value
	}
	return registry
}

// validPresetID reports whether id has an acceptable non-empty shape. The
// reserved custom id is handled separately by the caller.
func validPresetID(id string) bool {
	if id == "" || len(id) > MaxPresetIDLength {
		return false
	}
	for _, r := range id {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// validSettingValue reports whether a setting value is non-blank, within the
// length limit and free of control characters.
func validSettingValue(value string) bool {
	if value == "" || len(value) > MaxValueLength {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// sortedFactoryKeys returns every known setting key in lexicographic order.
// The caller must hold s.mu.
func (s *SettingsPresetDeviation) sortedFactoryKeys() []string {
	keys := make([]string, 0, len(s.factory))
	for key := range s.factory {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// baselineValue resolves the baseline a following item should take from one
// preset map. A preset that omits a key inherits the factory value for that
// item so every known key always has a well-defined baseline.
func baselineValue(preset map[string]string, factory map[string]string, key string) string {
	if preset != nil {
		if value, ok := preset[key]; ok {
			return value
		}
	}
	return factory[key]
}

// currentBaselineLocked resolves the baseline of a following item under the
// currently applied preset. The custom preset has no own baseline: its
// following items rebuild from the most recent normal preset (LastBase),
// falling back to the factory values when no normal preset exists yet.
// The caller must hold s.mu.
func (s *SettingsPresetDeviation) currentBaselineLocked(key string) string {
	if s.current == CustomPresetID {
		return baselineValue(s.presets[s.lastBase], s.factory, key)
	}
	if s.current != "" {
		return baselineValue(s.presets[s.current], s.factory, key)
	}
	return s.factory[key]
}

// DefinePreset stores one preset baseline. Keys must be known setting keys and
// values must be legal. A preset that has not been applied yet may be
// redefined and the later definition wins; a preset that has already been
// applied is locked and can no longer be redefined.
func (s *SettingsPresetDeviation) DefinePreset(id string, values map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if id == CustomPresetID {
		return ErrPresetLocked
	}
	if !validPresetID(id) {
		return ErrValueInvalid
	}
	if s.locked[id] {
		return ErrPresetLocked
	}

	// Validate the complete candidate before storing it so a rejected
	// definition never partially overwrites the previous preset.
	validated := make(map[string]string, len(values))
	for key, value := range values {
		if _, ok := s.factory[key]; !ok {
			return ErrKeyUnknown
		}
		if !validSettingValue(value) {
			return ErrValueInvalid
		}
		validated[key] = value
	}
	s.presets[id] = validated
	return nil
}

// ApplyPreset applies one preset: every following item takes the preset
// baseline while every deviated item keeps the player value. Applying a preset
// never creates a deviation. The custom preset rebuilds the following items
// from the most recent normal preset instead of from its own baseline.
func (s *SettingsPresetDeviation) ApplyPreset(id string) (ApplyReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if id == CustomPresetID {
		return s.applyCustomLocked(), nil
	}
	preset, ok := s.presets[id]
	if !ok {
		return ApplyReport{}, ErrPresetUnknown
	}
	return s.applyNormalLocked(id, preset), nil
}

// applyNormalLocked projects one ordinary preset onto the effective values.
// Deviated keys are retained untouched; every other key follows the preset
// baseline. The caller must hold s.mu.
func (s *SettingsPresetDeviation) applyNormalLocked(id string, preset map[string]string) ApplyReport {
	report := ApplyReport{Preset: id, Changed: []string{}, Retained: []string{}}
	for _, key := range s.sortedFactoryKeys() {
		if playerValue, deviated := s.deviations[key]; deviated {
			report.Retained = append(report.Retained, key)
			s.effective[key] = playerValue
			continue
		}
		target := baselineValue(preset, s.factory, key)
		if s.effective[key] != target {
			report.Changed = append(report.Changed, key)
			s.effective[key] = target
		}
	}
	s.current = id
	s.lastBase = id
	s.locked[id] = true
	s.applies++
	return report
}

// applyCustomLocked rebuilds the registry from the deviation set: deviated
// items keep their player values and following items return to the baseline of
// the most recent normal preset. The caller must hold s.mu.
func (s *SettingsPresetDeviation) applyCustomLocked() ApplyReport {
	report := ApplyReport{Preset: CustomPresetID, Changed: []string{}, Retained: []string{}}
	base := s.presets[s.lastBase]
	for _, key := range s.sortedFactoryKeys() {
		if playerValue, deviated := s.deviations[key]; deviated {
			report.Retained = append(report.Retained, key)
			s.effective[key] = playerValue
			continue
		}
		target := baselineValue(base, s.factory, key)
		if s.effective[key] != target {
			report.Changed = append(report.Changed, key)
			s.effective[key] = target
		}
	}
	s.current = CustomPresetID
	s.applies++
	return report
}

// SetUser records one individual player change: the item becomes deviated, the
// effective value becomes the player value and the deviation is kept until it
// is cleared. Writing the same value again is idempotent.
func (s *SettingsPresetDeviation) SetUser(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.factory[key]; !ok {
		return ErrKeyUnknown
	}
	if !validSettingValue(value) {
		return ErrValueInvalid
	}
	s.deviations[key] = value
	s.effective[key] = value
	return nil
}

// Deviations returns a copy of the deviated setting keys sorted by key.
func (s *SettingsPresetDeviation) Deviations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	keys := make([]string, 0, len(s.deviations))
	for key := range s.deviations {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// ClearDeviation removes one player deviation. The item falls back to the
// baseline of the current preset, never to the factory value. A key that is
// not deviated is rejected.
func (s *SettingsPresetDeviation) ClearDeviation(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.factory[key]; !ok {
		return ErrKeyUnknown
	}
	if _, ok := s.deviations[key]; !ok {
		return ErrDeviationMissing
	}
	delete(s.deviations, key)
	s.effective[key] = s.currentBaselineLocked(key)
	return nil
}

// CurrentPreset reports the preset that is currently applied. Before any
// preset has been applied it reports an empty id and ErrNoPreset.
func (s *SettingsPresetDeviation) CurrentPreset() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.current == "" {
		return "", ErrNoPreset
	}
	return s.current, nil
}

// Effective reports the value in effect for one setting key: the player value
// for a deviated item and the current preset baseline for a following item.
func (s *SettingsPresetDeviation) Effective(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.factory[key]; !ok {
		return "", ErrKeyUnknown
	}
	return s.effective[key], nil
}

// Reset clears every defined preset, the applied locks, the deviation set and
// the counters, and restores the factory values.
func (s *SettingsPresetDeviation) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.presets = make(map[string]map[string]string)
	s.locked = make(map[string]bool)
	s.deviations = make(map[string]string)
	s.effective = make(map[string]string, len(s.factory))
	for key, value := range s.factory {
		s.effective[key] = value
	}
	s.current = ""
	s.lastBase = ""
	s.applies = 0
	return nil
}

// Snapshot returns a deep copy of the current preset, the preset baselines,
// the applied locks, the deviation set and the effective values.
func (s *SettingsPresetDeviation) Snapshot() (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := Snapshot{
		Preset:     s.current,
		Presets:    make(map[string]map[string]string, len(s.presets)),
		LastBase:   s.lastBase,
		Locked:     make([]string, 0, len(s.locked)),
		Deviations: DeviationSet{Values: make(map[string]string, len(s.deviations))},
		Effective:  make(map[string]string, len(s.effective)),
		Applies:    s.applies,
	}
	for id := range s.locked {
		snapshot.Locked = append(snapshot.Locked, id)
	}
	sort.Strings(snapshot.Locked)
	for id, values := range s.presets {
		copied := make(map[string]string, len(values))
		for key, value := range values {
			copied[key] = value
		}
		snapshot.Presets[id] = copied
	}
	for key, value := range s.deviations {
		snapshot.Deviations.Values[key] = value
	}
	for key, value := range s.effective {
		snapshot.Effective[key] = value
	}
	return snapshot, nil
}

// Restore replaces the registry state with the snapshot content after checking
// that the preset, deviation and effective data are consistent. A rejected
// snapshot leaves the registry unchanged.
func (s *SettingsPresetDeviation) Restore(snapshot Snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.validateSnapshotLocked(snapshot); err != nil {
		return err
	}

	presets := make(map[string]map[string]string, len(snapshot.Presets))
	for id, values := range snapshot.Presets {
		copied := make(map[string]string, len(values))
		for key, value := range values {
			copied[key] = value
		}
		presets[id] = copied
	}
	deviations := make(map[string]string, len(snapshot.Deviations.Values))
	for key, value := range snapshot.Deviations.Values {
		deviations[key] = value
	}
	effective := make(map[string]string, len(snapshot.Effective))
	for key, value := range snapshot.Effective {
		effective[key] = value
	}
	locked := make(map[string]bool, len(snapshot.Locked))
	for _, id := range snapshot.Locked {
		locked[id] = true
	}

	s.presets = presets
	s.deviations = deviations
	s.effective = effective
	s.locked = locked
	s.current = snapshot.Preset
	s.lastBase = snapshot.LastBase
	s.applies = snapshot.Applies
	return nil
}

// validateSnapshotLocked checks that a snapshot is structurally sound and
// that its current preset, deviation set and effective values describe one
// coherent state of this registry's factory key universe. The caller must hold
// s.mu.
func (s *SettingsPresetDeviation) validateSnapshotLocked(snapshot Snapshot) error {
	if snapshot.Preset != "" && snapshot.Preset != CustomPresetID {
		if !validPresetID(snapshot.Preset) {
			return ErrInvalidSnapshot
		}
		preset, ok := snapshot.Presets[snapshot.Preset]
		if !ok || preset == nil {
			return ErrInvalidSnapshot
		}
	}
	if snapshot.LastBase != "" {
		if !validPresetID(snapshot.LastBase) {
			return ErrInvalidSnapshot
		}
		base, ok := snapshot.Presets[snapshot.LastBase]
		if !ok || base == nil {
			return ErrInvalidSnapshot
		}
	}
	for id, values := range snapshot.Presets {
		if !validPresetID(id) || id == CustomPresetID || values == nil {
			return ErrInvalidSnapshot
		}
		for key, value := range values {
			if _, ok := s.factory[key]; !ok {
				return ErrInvalidSnapshot
			}
			if !validSettingValue(value) {
				return ErrInvalidSnapshot
			}
		}
	}

	locked := make(map[string]bool, len(snapshot.Locked))
	for _, id := range snapshot.Locked {
		preset, ok := snapshot.Presets[id]
		if !ok || preset == nil {
			return ErrInvalidSnapshot
		}
		locked[id] = true
	}
	if snapshot.Preset != "" && snapshot.Preset != CustomPresetID && !locked[snapshot.Preset] {
		return ErrInvalidSnapshot
	}

	for key, value := range snapshot.Deviations.Values {
		if _, ok := s.factory[key]; !ok {
			return ErrInvalidSnapshot
		}
		if !validSettingValue(value) {
			return ErrInvalidSnapshot
		}
	}

	if len(snapshot.Effective) != len(s.factory) {
		return ErrInvalidSnapshot
	}
	for key := range s.factory {
		effectiveValue, ok := snapshot.Effective[key]
		if !ok {
			return ErrInvalidSnapshot
		}
		if playerValue, deviated := snapshot.Deviations.Values[key]; deviated {
			if effectiveValue != playerValue {
				return ErrInvalidSnapshot
			}
			continue
		}
		if expected := snapshotBaseline(snapshot, s.factory, key); effectiveValue != expected {
			return ErrInvalidSnapshot
		}
	}
	for key := range snapshot.Effective {
		if _, ok := s.factory[key]; !ok {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

// snapshotBaseline resolves the value a following item must have in a
// snapshot: the current normal preset baseline, the last normal preset for the
// custom preset, or the factory value when no normal preset applies.
func snapshotBaseline(snapshot Snapshot, factory map[string]string, key string) string {
	switch snapshot.Preset {
	case CustomPresetID:
		return baselineValue(snapshot.Presets[snapshot.LastBase], factory, key)
	case "":
		return factory[key]
	default:
		return baselineValue(snapshot.Presets[snapshot.Preset], factory, key)
	}
}

// Stats reports the number of defined presets, active deviations and
// successful preset applications.
func (s *SettingsPresetDeviation) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()

	return Stats{
		Presets:    len(s.presets),
		Deviations: len(s.deviations),
		Applies:    s.applies,
	}
}
