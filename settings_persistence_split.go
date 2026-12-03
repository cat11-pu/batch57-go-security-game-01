package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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
	mu         sync.RWMutex
	capability int
	version    int
	specs      map[string]SettingSpec
	users      map[string]string
	set        map[string]bool
	effective  map[string]string
	fallbacks  int
	recomputed int
}

type outlineUser struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type outlineBody struct {
	Version int           `json:"version"`
	Users   []outlineUser `json:"users"`
}

type outlineEnvelope struct {
	Version   *int            `json:"version"`
	Users     []outlineUser   `json:"users"`
	Effective json.RawMessage `json:"effective,omitempty"`
	Checksum  string          `json:"checksum"`
}

const snapshotFormat = "settings-persistence-split-snapshot"

const snapshotVersion = 1

type snapshotPayload struct {
	Persisted  []outlineUser `json:"persisted"`
	Memory     []outlineUser `json:"memory"`
	Fallbacks  int           `json:"fallbacks"`
	Recomputed int           `json:"recomputed"`
}

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

// NewSettingsPersistenceSplit creates a store from the configuration. It has
// no user values yet, while the memory layer starts at the configured defaults
// for the current device capability.
func NewSettingsPersistenceSplit(cfg Config) *SettingsPersistenceSplit {
	specs := make(map[string]SettingSpec, len(cfg.Settings))
	for _, spec := range cfg.Settings {
		spec.Values = append([]string(nil), spec.Values...)
		specs[spec.Key] = spec
	}
	version := cfg.OutlineVersion
	if version == 0 {
		version = CurrentOutlineVersion
	}
	s := &SettingsPersistenceSplit{
		capability: cfg.Capability,
		version:    version,
		specs:      specs,
		users:      make(map[string]string, len(specs)),
		set:        make(map[string]bool, len(specs)),
		effective:  make(map[string]string, len(specs)),
	}
	s.effective = s.recomputeLocked(s.users)
	return s
}

// SetUser records one explicit user value after checking that the key is
// registered and the value belongs to the allowed set. A rejected call leaves
// the stored user value and the effective value untouched.
func (s *SettingsPersistenceSplit) SetUser(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	spec, ok := s.specs[key]
	if !ok {
		return ErrKeyUnknown
	}
	if !valueAllowed(spec, value) {
		return ErrValueInvalid
	}
	s.users[key] = value
	s.set[key] = true
	s.effective[key] = s.effectiveValue(spec, value)
	return nil
}

// Persist serializes the persisted layer. Only setting identifiers and user
// values are written; effective values never reach the output. Repeated calls
// over the same user values return identical bytes with items ordered by
// identifier.
func (s *SettingsPersistenceSplit) Persist() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	users := make([]outlineUser, 0, len(s.users))
	for key, value := range s.users {
		if _, ok := s.specs[key]; !ok {
			continue
		}
		users = append(users, outlineUser{Key: key, Value: value})
	}
	sort.Slice(users, func(i, j int) bool {
		return users[i].Key < users[j].Key
	})

	checksum, err := outlineChecksum(s.version, users)
	if err != nil {
		return nil, err
	}
	return json.Marshal(outlineEnvelope{
		Version:  intPtr(s.version),
		Users:    users,
		Checksum: checksum,
	})
}

// Load replaces both layers wholesale from a persisted outline. Effective
// values are recomputed for the capability of this store. An outline written
// by an unreadable version is rejected without touching the current layers; a
// truncated or checksum-failing outline falls back to all defaults and is
// reported.
func (s *SettingsPersistenceSplit) Load(data []byte) (LoadReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var envelope outlineEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return s.fallbackLocked(), ErrOutlineCorrupt
	}
	if envelope.Version == nil {
		return s.fallbackLocked(), ErrOutlineCorrupt
	}
	if *envelope.Version != s.version {
		return LoadReport{Items: len(s.specs)}, ErrOutlineVersion
	}

	checksum, err := outlineChecksum(*envelope.Version, envelope.Users)
	if err != nil || envelope.Checksum == "" || checksum != envelope.Checksum {
		return s.fallbackLocked(), ErrOutlineCorrupt
	}

	users, set, err := s.decodeUsersLocked(envelope.Users)
	if err != nil {
		return s.fallbackLocked(), ErrOutlineCorrupt
	}

	s.users = users
	s.set = set
	s.effective = s.recomputeLocked(users)
	s.recomputed = len(s.specs)

	report := LoadReport{
		Items:            len(s.specs),
		Restored:         len(users),
		Missing:          len(s.specs) - len(users),
		EffectiveDropped: effectiveValueCount(envelope.Effective),
	}
	if envelope.Effective != nil {
		return report, ErrEffectivePresent
	}
	return report, nil
}

// Effective reports the effective value of one setting item as computed for
// the capability of this store.
func (s *SettingsPersistenceSplit) Effective(key string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.specs[key]; !ok {
		return "", ErrKeyUnknown
	}
	value, ok := s.effective[key]
	if !ok {
		spec := s.specs[key]
		return s.effectiveValue(spec, spec.Default), nil
	}
	return value, nil
}

// UserValue reports the user value of one setting item. An item without an
// explicit value reports its default.
func (s *SettingsPersistenceSplit) UserValue(key string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	spec, ok := s.specs[key]
	if !ok {
		return "", ErrKeyUnknown
	}
	if value, ok := s.users[key]; ok {
		return value, nil
	}
	return spec.Default, nil
}

// SetDefault changes the default of one setting item. Only items without an
// explicit user value follow the new default; the default itself is never
// written into the persisted outline.
func (s *SettingsPersistenceSplit) SetDefault(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	spec, ok := s.specs[key]
	if !ok {
		return ErrKeyUnknown
	}
	if !valueAllowed(spec, value) {
		return ErrValueInvalid
	}
	spec.Default = value
	s.specs[key] = spec
	if !s.set[key] {
		s.effective[key] = s.effectiveValue(spec, value)
	}
	return nil
}

// Missing reports whether an item has no explicit user value. An item whose
// user value equals the default is still explicitly set.
func (s *SettingsPersistenceSplit) Missing(key string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if _, ok := s.specs[key]; !ok {
		return false, ErrKeyUnknown
	}
	return !s.set[key], nil
}

// Snapshot serializes the two layers separately: the persisted layer holds the
// user values and the memory layer holds the recomputed effective values.
func (s *SettingsPersistenceSplit) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	persisted := make([]outlineUser, 0, len(s.users))
	for key, value := range s.users {
		if _, ok := s.specs[key]; !ok {
			continue
		}
		persisted = append(persisted, outlineUser{Key: key, Value: value})
	}
	sort.Slice(persisted, func(i, j int) bool {
		return persisted[i].Key < persisted[j].Key
	})

	memory := make([]outlineUser, 0, len(s.specs))
	for key, spec := range s.specs {
		value, ok := s.effective[key]
		if !ok {
			value = s.effectiveValue(spec, spec.Default)
		}
		memory = append(memory, outlineUser{Key: key, Value: value})
	}
	sort.Slice(memory, func(i, j int) bool {
		return memory[i].Key < memory[j].Key
	})

	payload, err := json.Marshal(snapshotPayload{
		Persisted:  persisted,
		Memory:     memory,
		Fallbacks:  s.fallbacks,
		Recomputed: s.recomputed,
	})
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	sum := sha256.Sum256(payload)
	return json.Marshal(snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  payload,
	})
}

// Restore replaces both layers from a snapshot. Invalid snapshot data returns
// ErrInvalidSnapshot and leaves both layers unchanged.
func (s *SettingsPersistenceSplit) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrInvalidSnapshot
	}
	if envelope.Format != snapshotFormat ||
		envelope.Version != snapshotVersion ||
		envelope.Checksum == "" ||
		len(envelope.Payload) == 0 {
		return ErrInvalidSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return ErrInvalidSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Fallbacks < 0 || payload.Recomputed < 0 {
		return ErrInvalidSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	users, set, err := s.decodeUsersLocked(payload.Persisted)
	if err != nil {
		return ErrInvalidSnapshot
	}
	effective, err := s.decodeEffectiveLocked(payload.Memory)
	if err != nil {
		return ErrInvalidSnapshot
	}

	s.users = users
	s.set = set
	s.effective = effective
	s.fallbacks = payload.Fallbacks
	s.recomputed = payload.Recomputed
	return nil
}

// Stats summarizes the registered items and the two layers.
func (s *SettingsPersistenceSplit) Stats() SettingsStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	set := 0
	for key := range s.specs {
		if s.set[key] {
			set++
		}
	}
	return SettingsStats{
		Items:      len(s.specs),
		Set:        set,
		Missing:    len(s.specs) - set,
		Fallbacks:  s.fallbacks,
		Recomputed: s.recomputed,
	}
}

// Reset drops every user value, returns all items to their defaults with the
// effective values recomputed for the current capability, and clears the
// statistics.
func (s *SettingsPersistenceSplit) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.users = make(map[string]string, len(s.specs))
	s.set = make(map[string]bool, len(s.specs))
	s.effective = s.recomputeLocked(s.users)
	s.fallbacks = 0
	s.recomputed = 0
	return nil
}

func (s *SettingsPersistenceSplit) recomputeLocked(users map[string]string) map[string]string {
	effective := make(map[string]string, len(s.specs))
	for key, spec := range s.specs {
		value, ok := users[key]
		if !ok {
			value = spec.Default
		}
		effective[key] = s.effectiveValue(spec, value)
	}
	return effective
}

func (s *SettingsPersistenceSplit) effectiveValue(spec SettingSpec, value string) string {
	if !spec.DeviceBound {
		return value
	}
	index := valueIndex(spec.Values, value)
	if index < 0 || len(spec.Values) == 0 {
		return value
	}
	capability := s.capability
	if capability < 0 {
		capability = 0
	}
	if capability >= len(spec.Values) {
		capability = len(spec.Values) - 1
	}
	if index > capability {
		index = capability
	}
	return spec.Values[index]
}

func (s *SettingsPersistenceSplit) decodeUsersLocked(entries []outlineUser) (map[string]string, map[string]bool, error) {
	users := make(map[string]string, len(entries))
	set := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if entry.Key == "" {
			return nil, nil, ErrOutlineCorrupt
		}
		if _, exists := users[entry.Key]; exists {
			return nil, nil, ErrOutlineCorrupt
		}
		spec, ok := s.specs[entry.Key]
		if !ok {
			continue
		}
		if !valueAllowed(spec, entry.Value) {
			return nil, nil, ErrOutlineCorrupt
		}
		users[entry.Key] = entry.Value
		set[entry.Key] = true
	}
	return users, set, nil
}

func (s *SettingsPersistenceSplit) decodeEffectiveLocked(entries []outlineUser) (map[string]string, error) {
	effective := make(map[string]string, len(s.specs))
	for _, entry := range entries {
		if entry.Key == "" {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := effective[entry.Key]; exists {
			return nil, ErrInvalidSnapshot
		}
		spec, ok := s.specs[entry.Key]
		if !ok {
			return nil, ErrInvalidSnapshot
		}
		if !valueAllowed(spec, entry.Value) {
			return nil, ErrInvalidSnapshot
		}
		effective[entry.Key] = entry.Value
	}
	if len(effective) != len(s.specs) {
		return nil, ErrInvalidSnapshot
	}
	return effective, nil
}

func (s *SettingsPersistenceSplit) fallbackLocked() LoadReport {
	s.users = make(map[string]string, len(s.specs))
	s.set = make(map[string]bool, len(s.specs))
	s.effective = s.recomputeLocked(s.users)
	s.fallbacks++
	s.recomputed = len(s.specs)
	return LoadReport{
		Items:    len(s.specs),
		Missing:  len(s.specs),
		Fallback: true,
	}
}

func outlineChecksum(version int, users []outlineUser) (string, error) {
	canonicalUsers := append([]outlineUser(nil), users...)
	if canonicalUsers == nil {
		canonicalUsers = make([]outlineUser, 0)
	}
	sort.Slice(canonicalUsers, func(i, j int) bool {
		if canonicalUsers[i].Key == canonicalUsers[j].Key {
			return canonicalUsers[i].Value < canonicalUsers[j].Value
		}
		return canonicalUsers[i].Key < canonicalUsers[j].Key
	})
	payload, err := json.Marshal(outlineBody{
		Version: version,
		Users:   canonicalUsers,
	})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func effectiveValueCount(raw json.RawMessage) int {
	if raw == nil {
		return 0
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0
	}
	var list []json.RawMessage
	if err := json.Unmarshal(trimmed, &list); err == nil {
		return len(list)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &object); err == nil {
		return len(object)
	}
	return 1
}

func valueAllowed(spec SettingSpec, value string) bool {
	return valueIndex(spec.Values, value) >= 0
}

func valueIndex(values []string, value string) int {
	for i, candidate := range values {
		if candidate == value {
			return i
		}
	}
	return -1
}

func intPtr(value int) *int {
	return &value
}
