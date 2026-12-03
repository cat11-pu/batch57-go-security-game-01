// Package task models key backup manifests that keep the complete usage
// profile of every key version they contain. A manifest is selected by a set
// of usages, may be sealed, and a restore request must name the purpose it
// recovers.
package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
}

// NewKeyBackupUsageProfile creates an empty profile table.
func NewKeyBackupUsageProfile() *KeyBackupUsageProfile {
	return &KeyBackupUsageProfile{}
}

// RegisterVersion records the usage profile of one key version. The profile is
// immutable once accepted, and the call commits the profile and its audit
// event together.
func (k *KeyBackupUsageProfile) RegisterVersion(keyID string, version int, usages []string) error {
	return errNotImplemented
}

// CreateManifest selects the recorded key versions that share at least one
// usage with the scope and records a manifest holding their complete usage
// profiles.
func (k *KeyBackupUsageProfile) CreateManifest(scope []string) (Manifest, error) {
	return Manifest{}, errNotImplemented
}

// MatchKeys reports which key versions the scope would select without
// recording a manifest.
func (k *KeyBackupUsageProfile) MatchKeys(scope []string) ([]KeyRef, error) {
	return nil, errNotImplemented
}

// Seal closes a manifest so that it can no longer change and records its
// digest in the audit trail.
func (k *KeyBackupUsageProfile) Seal(manifestID string) error {
	return errNotImplemented
}

// Restore serves a sealed manifest for one declared purpose and grants the
// usages covered by both the manifest and that purpose.
func (k *KeyBackupUsageProfile) Restore(manifestID, purpose string) (Grant, error) {
	return Grant{}, errNotImplemented
}

// UsageProfile reports the complete usage profile recorded for one key
// version.
func (k *KeyBackupUsageProfile) UsageProfile(keyID string, version int) ([]string, error) {
	return nil, errNotImplemented
}

// AuditEvents returns the audit trail in commit order.
func (k *KeyBackupUsageProfile) AuditEvents() []AuditEvent {
	return nil
}

// Snapshot serializes the recorded profiles, manifests, seal marks and audit
// events.
func (k *KeyBackupUsageProfile) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the profile table with snapshot content, leaving the
// current state untouched when the content is rejected.
func (k *KeyBackupUsageProfile) RestoreState(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the recorded keys, versions, manifests and audit events.
func (k *KeyBackupUsageProfile) Stats() ProfileStats {
	return ProfileStats{}
}
