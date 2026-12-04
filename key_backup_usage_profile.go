// Package task models key backup manifests that keep the complete usage
// profile of every key version they contain. A manifest is selected by a set
// of usages, may be sealed, and a restore request must name the purpose it
// recovers.
package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	// ErrUsageUnknown reports a usage spelling that is not part of the fixed
	// vocabulary, including a value that reaches an entry from the alias table
	// with no target.
	ErrUsageUnknown = errors.New("usage is not part of the fixed vocabulary")
	// ErrProfileConflict reports a registration of an existing key version
	// with a usage set that differs from the recorded profile.
	ErrProfileConflict = errors.New("usage profile conflicts with the recorded profile")
	// ErrDuplicateVersion reports a new key version that is not greater than
	// the highest version already recorded for the key.
	ErrDuplicateVersion = errors.New("key version is not greater than the highest recorded version")
	// ErrKeyNotFound reports a key identifier or a key version that has no
	// recorded usage profile.
	ErrKeyNotFound = errors.New("key or version not found")
	// ErrInvalidManifest reports an empty selection, an unknown manifest, a
	// manifest that is still a draft, or a restore request that cannot be
	// served.
	ErrInvalidManifest = errors.New("invalid manifest")
	// ErrManifestSealed reports a change request against a manifest that is
	// already sealed.
	ErrManifestSealed = errors.New("manifest is already sealed")
	// ErrUsageNotGranted reports a restore purpose that the manifest usage set
	// does not cover.
	ErrUsageNotGranted = errors.New("restore purpose is not covered by the manifest")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid profile snapshot")
)

// Key usages accepted by the profile table. Every recorded usage set is stored
// in this canonical spelling.
const (
	UsageEncrypt = "encrypt"
	UsageDecrypt = "decrypt"
	UsageSign    = "sign"
	UsageVerify  = "verify"
	UsageWrap    = "wrap"
	UsageUnwrap  = "unwrap"
	UsageDerive  = "derive"
)

// Audit actions written by the profile table.
const (
	AuditActionRegister = "register"
	AuditActionSeal     = "seal"
	AuditActionRestore  = "restore"
)

// KeyRef points at one key version and carries its complete usage profile as
// recorded at registration time.
type KeyRef struct {
	KeyID   string
	Version int
	Usages  []string
}

// Manifest is a backup selection. Entries keep every usage of the selected
// versions, and the manifest usage set is the union of those profiles.
type Manifest struct {
	ManifestID string
	Entries    []KeyRef
	Usages     []string
	Sealed     bool
	Digest     string
}

// Grant is the outcome of a restore request. It names the declared purpose
// and the usages that the manifest covers for it.
type Grant struct {
	ManifestID string
	Purpose    string
	Usages     []string
}

// AuditEvent is one recorded change of the profile table.
type AuditEvent struct {
	Seq        int
	Action     string
	KeyID      string
	Version    int
	Usages     []string
	ManifestID string
	Digest     string
}

// ProfileStats summarizes the key versions, manifests and audit events held by
// one profile table.
type ProfileStats struct {
	Keys      int
	Versions  int
	Manifests int
	Audit     int
}

// KeyBackupUsageProfile records immutable usage profiles per key version and
// builds sealed backup manifests from them.
type KeyBackupUsageProfile struct {
	mu           sync.RWMutex
	profiles     map[profileKey][]string
	manifests    map[string]Manifest
	nextManifest int
	audit        []AuditEvent
}

type profileKey struct {
	keyID   string
	version int
}

type snapshotProfile struct {
	KeyID   string   `json:"key_id"`
	Version int      `json:"version"`
	Usages  []string `json:"usages"`
}

type snapshotState struct {
	Version      int               `json:"version"`
	Profiles     []snapshotProfile `json:"profiles"`
	Manifests    []Manifest        `json:"manifests"`
	NextManifest int               `json:"next_manifest"`
	Audit        []AuditEvent      `json:"audit"`
}

const snapshotVersion = 1

// NewKeyBackupUsageProfile creates an empty profile table.
func NewKeyBackupUsageProfile() *KeyBackupUsageProfile {
	return &KeyBackupUsageProfile{
		profiles:     make(map[profileKey][]string),
		manifests:    make(map[string]Manifest),
		nextManifest: 1,
	}
}

// RegisterVersion records the usage profile of one key version. The profile is
// immutable once accepted, and the call commits the profile and its audit
// event together.
func (k *KeyBackupUsageProfile) RegisterVersion(keyID string, version int, usages []string) error {
	normalized, err := normalizeUsages(usages)
	if err != nil {
		return err
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	k.initLocked()

	key := profileKey{keyID: keyID, version: version}
	if recorded, ok := k.profiles[key]; ok {
		if !slices.Equal(recorded, normalized) {
			return ErrProfileConflict
		}
		k.appendAuditLocked(AuditEvent{
			Action:  AuditActionRegister,
			KeyID:   keyID,
			Version: version,
			Usages:  recorded,
		})
		return nil
	}

	keyExists := false
	highestVersion := 0
	for profile := range k.profiles {
		if profile.keyID != keyID {
			continue
		}
		if !keyExists || profile.version > highestVersion {
			highestVersion = profile.version
		}
		keyExists = true
	}
	if keyExists && version <= highestVersion {
		return ErrDuplicateVersion
	}

	k.profiles[key] = normalized
	k.appendAuditLocked(AuditEvent{
		Action:  AuditActionRegister,
		KeyID:   keyID,
		Version: version,
		Usages:  normalized,
	})
	return nil
}

// CreateManifest selects the recorded key versions that share at least one
// usage with the scope and records a manifest holding their complete usage
// profiles.
func (k *KeyBackupUsageProfile) CreateManifest(scope []string) (Manifest, error) {
	normalizedScope, err := normalizeScope(scope)
	if err != nil {
		return Manifest{}, err
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	k.initLocked()

	entries := k.matchKeysLocked(normalizedScope)
	manifest := Manifest{
		ManifestID: fmt.Sprintf("manifest-%d", k.nextManifest),
		Entries:    entries,
		Usages:     unionUsages(entries),
	}
	k.nextManifest++
	k.manifests[manifest.ManifestID] = cloneManifest(manifest)
	return cloneManifest(manifest), nil
}

// MatchKeys reports which key versions the scope would select without
// recording a manifest.
func (k *KeyBackupUsageProfile) MatchKeys(scope []string) ([]KeyRef, error) {
	normalizedScope, err := normalizeScope(scope)
	if err != nil {
		return nil, err
	}

	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.matchKeysLocked(normalizedScope), nil
}

// Seal closes a manifest so that it can no longer change and records its
// digest in the audit trail.
func (k *KeyBackupUsageProfile) Seal(manifestID string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.initLocked()

	manifest, ok := k.manifests[manifestID]
	if !ok {
		return ErrInvalidManifest
	}
	if manifest.Sealed {
		return ErrManifestSealed
	}

	manifest.Digest = manifestDigest(manifest)
	manifest.Sealed = true
	k.manifests[manifestID] = manifest
	k.appendAuditLocked(AuditEvent{
		Action:     AuditActionSeal,
		Usages:     manifest.Usages,
		ManifestID: manifestID,
		Digest:     manifest.Digest,
	})
	return nil
}

// Restore serves a sealed manifest for one declared purpose and grants the
// usages covered by both the manifest and that purpose.
func (k *KeyBackupUsageProfile) Restore(manifestID, purpose string) (Grant, error) {
	normalizedPurpose, err := normalizeUsage(purpose)
	if err != nil {
		return Grant{}, err
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	k.initLocked()

	manifest, ok := k.manifests[manifestID]
	if !ok || !manifest.Sealed {
		return Grant{}, ErrInvalidManifest
	}
	if !slices.Contains(manifest.Usages, normalizedPurpose) {
		return Grant{}, ErrUsageNotGranted
	}

	grant := Grant{
		ManifestID: manifestID,
		Purpose:    normalizedPurpose,
		Usages:     []string{normalizedPurpose},
	}
	k.appendAuditLocked(AuditEvent{
		Action:     AuditActionRestore,
		Usages:     grant.Usages,
		ManifestID: manifestID,
		Digest:     manifest.Digest,
	})
	return grant, nil
}

// UsageProfile reports the complete usage profile recorded for one key
// version.
func (k *KeyBackupUsageProfile) UsageProfile(keyID string, version int) ([]string, error) {
	k.mu.RLock()
	defer k.mu.RUnlock()

	usages, ok := k.profiles[profileKey{keyID: keyID, version: version}]
	if !ok {
		return nil, ErrKeyNotFound
	}
	return cloneStrings(usages), nil
}

// AuditEvents returns the audit trail in commit order.
func (k *KeyBackupUsageProfile) AuditEvents() []AuditEvent {
	k.mu.RLock()
	defer k.mu.RUnlock()

	events := make([]AuditEvent, len(k.audit))
	for i, event := range k.audit {
		events[i] = cloneAuditEvent(event)
	}
	return events
}

// Snapshot serializes the recorded profiles, manifests, seal marks and audit
// events.
func (k *KeyBackupUsageProfile) Snapshot() ([]byte, error) {
	k.mu.RLock()
	defer k.mu.RUnlock()

	profiles := make([]snapshotProfile, 0, len(k.profiles))
	for key, usages := range k.profiles {
		profiles = append(profiles, snapshotProfile{
			KeyID:   key.keyID,
			Version: key.version,
			Usages:  cloneStrings(usages),
		})
	}
	sort.Slice(profiles, func(i, j int) bool {
		if profiles[i].KeyID != profiles[j].KeyID {
			return profiles[i].KeyID < profiles[j].KeyID
		}
		return profiles[i].Version < profiles[j].Version
	})

	manifests := make([]Manifest, 0, len(k.manifests))
	for _, manifest := range k.manifests {
		manifests = append(manifests, cloneManifest(manifest))
	}
	sort.Slice(manifests, func(i, j int) bool {
		return lessManifestID(manifests[i].ManifestID, manifests[j].ManifestID)
	})

	nextManifest := k.nextManifest
	if nextManifest < 1 {
		nextManifest = 1
	}
	events := make([]AuditEvent, len(k.audit))
	for i, event := range k.audit {
		events[i] = cloneAuditEvent(event)
	}

	data, err := json.Marshal(snapshotState{
		Version:      snapshotVersion,
		Profiles:     profiles,
		Manifests:    manifests,
		NextManifest: nextManifest,
		Audit:        events,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// RestoreState replaces the profile table with snapshot content, leaving the
// current state untouched when the content is rejected.
func (k *KeyBackupUsageProfile) RestoreState(data []byte) error {
	var state snapshotState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrInvalidSnapshot
	}
	profiles, manifests, nextManifest, audit, err := validateSnapshot(state)
	if err != nil {
		return ErrInvalidSnapshot
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	k.profiles = profiles
	k.manifests = manifests
	k.nextManifest = nextManifest
	k.audit = audit
	return nil
}

// Stats summarizes the recorded keys, versions, manifests and audit events.
func (k *KeyBackupUsageProfile) Stats() ProfileStats {
	k.mu.RLock()
	defer k.mu.RUnlock()

	keys := make(map[string]struct{})
	for key := range k.profiles {
		keys[key.keyID] = struct{}{}
	}
	return ProfileStats{
		Keys:      len(keys),
		Versions:  len(k.profiles),
		Manifests: len(k.manifests),
		Audit:     len(k.audit),
	}
}

func (k *KeyBackupUsageProfile) initLocked() {
	if k.profiles == nil {
		k.profiles = make(map[profileKey][]string)
	}
	if k.manifests == nil {
		k.manifests = make(map[string]Manifest)
	}
	if k.nextManifest < 1 {
		k.nextManifest = 1
	}
}

func (k *KeyBackupUsageProfile) appendAuditLocked(event AuditEvent) {
	seq := 1
	if len(k.audit) > 0 {
		seq = k.audit[len(k.audit)-1].Seq + 1
	}
	event.Seq = seq
	event.Usages = cloneStrings(event.Usages)
	k.audit = append(k.audit, event)
}

func (k *KeyBackupUsageProfile) matchKeysLocked(scope []string) []KeyRef {
	scopeSet := usageSet(scope)
	refs := make([]KeyRef, 0)
	for key, usages := range k.profiles {
		if !hasUsageIntersection(usages, scopeSet) {
			continue
		}
		refs = append(refs, KeyRef{
			KeyID:   key.keyID,
			Version: key.version,
			Usages:  cloneStrings(usages),
		})
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].KeyID != refs[j].KeyID {
			return refs[i].KeyID < refs[j].KeyID
		}
		return refs[i].Version < refs[j].Version
	})
	return refs
}

func normalizeScope(scope []string) ([]string, error) {
	if len(scope) == 0 {
		return nil, ErrInvalidManifest
	}
	return normalizeUsages(scope)
}

func normalizeUsages(usages []string) ([]string, error) {
	normalized := make([]string, 0, len(usages))
	seen := make(map[string]struct{}, len(usages))
	for _, usage := range usages {
		canonical, err := normalizeUsage(usage)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[canonical]; ok {
			continue
		}
		seen[canonical] = struct{}{}
		normalized = append(normalized, canonical)
	}
	sort.Strings(normalized)
	return normalized, nil
}

func normalizeUsage(usage string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(usage)) {
	case UsageEncrypt, "enc":
		return UsageEncrypt, nil
	case UsageDecrypt, "dec":
		return UsageDecrypt, nil
	case UsageSign, "sig":
		return UsageSign, nil
	case UsageVerify, "ver":
		return UsageVerify, nil
	case UsageWrap:
		return UsageWrap, nil
	case UsageUnwrap:
		return UsageUnwrap, nil
	case UsageDerive:
		return UsageDerive, nil
	default:
		return "", ErrUsageUnknown
	}
}

func usageSet(usages []string) map[string]struct{} {
	set := make(map[string]struct{}, len(usages))
	for _, usage := range usages {
		set[usage] = struct{}{}
	}
	return set
}

func hasUsageIntersection(usages []string, scope map[string]struct{}) bool {
	for _, usage := range usages {
		if _, ok := scope[usage]; ok {
			return true
		}
	}
	return false
}

func unionUsages(refs []KeyRef) []string {
	seen := make(map[string]struct{})
	for _, ref := range refs {
		for _, usage := range ref.Usages {
			seen[usage] = struct{}{}
		}
	}
	usages := make([]string, 0, len(seen))
	for usage := range seen {
		usages = append(usages, usage)
	}
	sort.Strings(usages)
	return usages
}

func cloneStrings(values []string) []string {
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneManifest(manifest Manifest) Manifest {
	manifest.Entries = cloneKeyRefs(manifest.Entries)
	manifest.Usages = cloneStrings(manifest.Usages)
	return manifest
}

func cloneKeyRefs(refs []KeyRef) []KeyRef {
	cloned := make([]KeyRef, len(refs))
	for i, ref := range refs {
		cloned[i] = KeyRef{
			KeyID:   ref.KeyID,
			Version: ref.Version,
			Usages:  cloneStrings(ref.Usages),
		}
	}
	return cloned
}

func cloneAuditEvent(event AuditEvent) AuditEvent {
	event.Usages = cloneStrings(event.Usages)
	return event
}

func manifestDigest(manifest Manifest) string {
	payload := struct {
		ManifestID string   `json:"manifest_id"`
		Entries    []KeyRef `json:"entries"`
		Usages     []string `json:"usages"`
	}{
		ManifestID: manifest.ManifestID,
		Entries:    manifest.Entries,
		Usages:     manifest.Usages,
	}
	data, _ := json.Marshal(payload)
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func lessManifestID(left, right string) bool {
	leftNumber, leftErr := manifestNumber(left)
	rightNumber, rightErr := manifestNumber(right)
	if leftErr == nil && rightErr == nil {
		return leftNumber < rightNumber
	}
	if leftErr == nil {
		return true
	}
	if rightErr == nil {
		return false
	}
	return left < right
}

func manifestNumber(manifestID string) (int, error) {
	const prefix = "manifest-"
	if !strings.HasPrefix(manifestID, prefix) {
		return 0, ErrInvalidSnapshot
	}
	number, err := strconv.Atoi(strings.TrimPrefix(manifestID, prefix))
	if err != nil || number < 1 {
		return 0, ErrInvalidSnapshot
	}
	return number, nil
}

func validateSnapshot(state snapshotState) (map[profileKey][]string, map[string]Manifest, int, []AuditEvent, error) {
	if state.Version != snapshotVersion || state.NextManifest < 1 {
		return nil, nil, 0, nil, ErrInvalidSnapshot
	}

	profiles := make(map[profileKey][]string, len(state.Profiles))
	for _, profile := range state.Profiles {
		usages, err := validateCanonicalUsages(profile.Usages)
		if err != nil {
			return nil, nil, 0, nil, ErrInvalidSnapshot
		}
		key := profileKey{keyID: profile.KeyID, version: profile.Version}
		if _, exists := profiles[key]; exists {
			return nil, nil, 0, nil, ErrInvalidSnapshot
		}
		profiles[key] = usages
	}

	manifests := make(map[string]Manifest, len(state.Manifests))
	highestManifest := 0
	for _, manifest := range state.Manifests {
		if _, err := manifestNumber(manifest.ManifestID); err != nil {
			return nil, nil, 0, nil, ErrInvalidSnapshot
		}
		if _, exists := manifests[manifest.ManifestID]; exists {
			return nil, nil, 0, nil, ErrInvalidSnapshot
		}
		validated, err := validateManifest(manifest, profiles)
		if err != nil {
			return nil, nil, 0, nil, ErrInvalidSnapshot
		}
		manifests[manifest.ManifestID] = validated
		if number, _ := manifestNumber(manifest.ManifestID); number > highestManifest {
			highestManifest = number
		}
	}
	if state.NextManifest <= highestManifest {
		return nil, nil, 0, nil, ErrInvalidSnapshot
	}

	audit := make([]AuditEvent, len(state.Audit))
	previousSequence := 0
	for i, event := range state.Audit {
		if event.Seq <= previousSequence {
			return nil, nil, 0, nil, ErrInvalidSnapshot
		}
		usages, err := validateCanonicalUsages(event.Usages)
		if err != nil {
			return nil, nil, 0, nil, ErrInvalidSnapshot
		}
		switch event.Action {
		case AuditActionRegister:
			if event.ManifestID != "" {
				return nil, nil, 0, nil, ErrInvalidSnapshot
			}
		case AuditActionSeal, AuditActionRestore:
			if event.ManifestID == "" {
				return nil, nil, 0, nil, ErrInvalidSnapshot
			}
		default:
			return nil, nil, 0, nil, ErrInvalidSnapshot
		}
		event.Usages = usages
		audit[i] = event
		previousSequence = event.Seq
	}

	return profiles, manifests, state.NextManifest, audit, nil
}

func validateManifest(manifest Manifest, profiles map[profileKey][]string) (Manifest, error) {
	entries := cloneKeyRefs(manifest.Entries)
	previousKey := ""
	previousVersion := 0
	for i, ref := range entries {
		usages, err := validateCanonicalUsages(ref.Usages)
		if err != nil {
			return Manifest{}, err
		}
		recorded, ok := profiles[profileKey{keyID: ref.KeyID, version: ref.Version}]
		if !ok || !slices.Equal(recorded, usages) {
			return Manifest{}, ErrInvalidSnapshot
		}
		if i > 0 && (ref.KeyID < previousKey || (ref.KeyID == previousKey && ref.Version <= previousVersion)) {
			return Manifest{}, ErrInvalidSnapshot
		}
		entries[i].Usages = usages
		previousKey = ref.KeyID
		previousVersion = ref.Version
	}

	usages, err := validateCanonicalUsages(unionUsages(entries))
	if err != nil {
		return Manifest{}, err
	}
	manifestUsages, err := validateCanonicalUsages(manifest.Usages)
	if err != nil || !slices.Equal(usages, manifestUsages) {
		return Manifest{}, ErrInvalidSnapshot
	}
	manifest.Entries = entries
	manifest.Usages = usages
	if manifest.Sealed {
		if manifest.Digest == "" || manifest.Digest != manifestDigest(manifest) {
			return Manifest{}, ErrInvalidSnapshot
		}
	} else if manifest.Digest != "" {
		return Manifest{}, ErrInvalidSnapshot
	}
	return manifest, nil
}

func validateCanonicalUsages(usages []string) ([]string, error) {
	normalized, err := normalizeUsages(usages)
	if err != nil {
		return nil, err
	}
	if len(normalized) != len(usages) {
		return nil, ErrInvalidSnapshot
	}
	for i, usage := range usages {
		if usage != normalized[i] {
			return nil, ErrInvalidSnapshot
		}
	}
	return normalized, nil
}
