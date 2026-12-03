package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrManifestNotFound reports a blank manifest identity, a blank tenant, an
	// empty key set or a manifest that was never sealed.
	ErrManifestNotFound = errors.New("key backup manifest not found")
	// ErrManifestConflict reports a repeated seal of one manifest identity with
	// a different key set than the digest already fixed for it.
	ErrManifestConflict = errors.New("manifest already sealed with a different key set")
	// ErrGrantMismatch reports an unknown restore grant, a revoked grant, or a
	// request whose key set does not belong to the manifest bound to the grant.
	ErrGrantMismatch = errors.New("restore grant does not match the manifest")
	// ErrGrantExpired reports a restore grant that is no longer usable at the
	// tick supplied by the caller.
	ErrGrantExpired = errors.New("restore grant has expired")
	// ErrRestoreDenied reports a blank restore set or a quarantine release for a
	// key version that is not quarantined.
	ErrRestoreDenied = errors.New("restore request denied")
	// ErrKeyDestroyed reports a destroyed key version inside a restore set.
	ErrKeyDestroyed = errors.New("key version is destroyed and cannot be restored")
	// ErrKeyRevoked reports a revoked key version inside a restore set.
	ErrKeyRevoked = errors.New("key version is revoked and cannot be restored")
	// ErrPartialRestore reports a restore set that does not reproduce the
	// manifest digest, after every write of the attempt has been rolled back.
	ErrPartialRestore = errors.New("restore set does not match the manifest digest")
	// ErrKeyNotFound reports an unknown key version.
	ErrKeyNotFound = errors.New("key version not found")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid restore guard snapshot")
)

// Key version states. A version starts in the state recorded by the sealed
// manifest; destroyed and revoked are terminal unless a restore request moves a
// revoked version into quarantine.
const (
	KeyActive      = "active"
	KeyGrace       = "grace"
	KeyRetired     = "retired"
	KeyDestroyed   = "destroyed"
	KeyRevoked     = "revoked"
	KeyQuarantined = "quarantined"
)

// Audit event kinds and results. Events only grow and keep their order.
const (
	AuditKindRestore    = "restore"
	AuditKindQuarantine = "quarantine"
	AuditKindRelease    = "release"

	AuditResultAllowed         = "allowed"
	AuditResultDeniedExpired   = "denied_expired"
	AuditResultDeniedEmpty     = "denied_empty"
	AuditResultDeniedMismatch  = "denied_mismatch"
	AuditResultDeniedDestroyed = "denied_destroyed"
	AuditResultDeniedRevoked   = "denied_revoked"
	AuditResultDeniedPartial   = "denied_partial"
	AuditResultReleased        = "released"
)

// KeyRef identifies one managed key version. State is the state recorded for
// the version when a manifest is sealed; an empty value means active. Lookup
// and mutation calls compare only KeyID and Version.
type KeyRef struct {
	KeyID   string
	Version int
	State   string
}

// KeyView is the current view of one managed key version.
type KeyView struct {
	Ref        KeyRef
	Tenant     string
	Purpose    string
	State      string
	Available  bool
	RestoredAt int
}

// RestoreResult reports one accepted restore attempt and the versions it wrote.
type RestoreResult struct {
	GrantID    string
	ManifestID string
	Digest     string
	Restored   int
	Refs       []KeyRef
}

// KeyStats summarizes manifests, key versions by state and restore activity.
type KeyStats struct {
	Manifests   int
	Keys        int
	Active      int
	Grace       int
	Retired     int
	Destroyed   int
	Revoked     int
	Quarantined int
	Grants      int
	Restores    int
	Audit       int
}

// AuditEvent is one immutable audit record. Restore attempts and quarantine
// releases append events in occurrence order.
type AuditEvent struct {
	Seq            int
	Kind           string
	GrantID        string
	ManifestDigest string
	Result         string
	Tick           int
	Ref            KeyRef
}

// KeyBackupRestoreGuard holds sealed key backup manifests, managed key versions,
// restore grants, quarantine markers and the audit trail.
type KeyBackupRestoreGuard struct {
}

// NewKeyBackupRestoreGuard creates an empty guard.
func NewKeyBackupRestoreGuard() *KeyBackupRestoreGuard {
	return &KeyBackupRestoreGuard{}
}

// SealManifest fixes a manifest identity, tenant, purpose and the ordered key
// versions behind one digest.
func (g *KeyBackupRestoreGuard) SealManifest(manifestID, tenant, purpose string, refs []KeyRef) (string, error) {
	return "", errNotImplemented
}

// IssueGrant issues a restore grant bound to the manifest digest, tenant,
// purpose and expiry tick.
func (g *KeyBackupRestoreGuard) IssueGrant(manifestID, tenant, purpose string, expiresTick int) (string, error) {
	return "", errNotImplemented
}

// Restore applies one restore request atomically after the full set passes the
// precheck.
func (g *KeyBackupRestoreGuard) Restore(grantID string, refs []KeyRef, tick int) (RestoreResult, error) {
	return RestoreResult{}, errNotImplemented
}

// ReleaseQuarantine moves one quarantined key version back to revoked.
func (g *KeyBackupRestoreGuard) ReleaseQuarantine(ref KeyRef) error {
	return errNotImplemented
}

// GetKey reports the current view of one key version.
func (g *KeyBackupRestoreGuard) GetKey(ref KeyRef) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// Destroy moves a key version to the destroyed state.
func (g *KeyBackupRestoreGuard) Destroy(ref KeyRef) error {
	return errNotImplemented
}

// Revoke moves a key version to the revoked state.
func (g *KeyBackupRestoreGuard) Revoke(ref KeyRef) error {
	return errNotImplemented
}

// Snapshot serializes manifests, key states, grants, quarantine markers and the
// audit trail.
func (g *KeyBackupRestoreGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the guard state with the snapshot content. Invalid
// content leaves the current state untouched.
func (g *KeyBackupRestoreGuard) RestoreState(data []byte) error {
	return errNotImplemented
}

// Stats summarizes manifests, key versions by state and restore activity.
func (g *KeyBackupRestoreGuard) Stats() KeyStats {
	return KeyStats{}
}

// AuditEvents returns the audit trail in occurrence order.
func (g *KeyBackupRestoreGuard) AuditEvents() []AuditEvent {
	return nil
}
