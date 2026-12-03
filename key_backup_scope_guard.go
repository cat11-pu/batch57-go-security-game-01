// Package task models the backup scope of managed key versions. A backup
// manifest is selected from the registered keys by tenant and usage, freezes
// the selected versions, can be sealed, and may only be narrowed afterwards.
package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrTenantUnknown reports a tenant that has not been registered with the
	// guard, including a blank tenant identifier.
	ErrTenantUnknown = errors.New("tenant is not registered")
	// ErrUsageNotAllowed reports a key usage outside the allowed set.
	ErrUsageNotAllowed = errors.New("key usage is not allowed")
	// ErrKeyNotFound reports a key registration or entry reference that does
	// not match any registered key.
	ErrKeyNotFound = errors.New("key not found")
	// ErrKeyVersionStale reports a registration or entry reference whose
	// version is not newer than the registered version.
	ErrKeyVersionStale = errors.New("key version is not newer than the registered version")
	// ErrInvalidKey reports a blank key number, a non-positive version or an
	// unknown key state.
	ErrInvalidKey = errors.New("invalid key registration")
	// ErrManifestNotFound reports an unknown manifest identifier.
	ErrManifestNotFound = errors.New("manifest not found")
	// ErrManifestSealed reports an append to a manifest that is already sealed.
	ErrManifestSealed = errors.New("manifest is sealed")
	// ErrScopeWidenDenied reports a scope change that would add a tenant or a
	// usage that the manifest scope did not already contain.
	ErrScopeWidenDenied = errors.New("scope may only be narrowed")
	// ErrKeyTenantAmbiguous reports an entry reference that names only a key
	// number which exists under more than one tenant.
	ErrKeyTenantAmbiguous = errors.New("key number resolves to more than one tenant")
	// ErrManifestDigestMismatch reports manifest entries, entry order, scope or
	// parent chain that no longer match the recorded digest.
	ErrManifestDigestMismatch = errors.New("manifest digest does not match its content")
	// ErrInvalidManifest reports a rejected scope, a manifest over its entry
	// limit, or snapshot bytes that cannot be restored.
	ErrInvalidManifest = errors.New("invalid manifest")
)

// KeyState is the lifecycle state of one managed key version.
type KeyState string

// Key states. A version starts active, may move through grace and retired,
// and ends destroyed or revoked.
const (
	KeyStateActive    KeyState = "active"
	KeyStateGrace     KeyState = "grace"
	KeyStateRetired   KeyState = "retired"
	KeyStateDestroyed KeyState = "destroyed"
	KeyStateRevoked   KeyState = "revoked"
)

// Allowed key usages. A key registered with any other usage is rejected, and a
// backup scope that names any other usage selects nothing.
const (
	UsageEncrypt      = "encrypt"
	UsageSign         = "sign"
	UsageWrap         = "wrap"
	UsageAuthenticate = "authenticate"
)

// MaxManifestEntries is the hard upper bound on the entries of one manifest.
const MaxManifestEntries = 32

// Audit actions recorded against a manifest.
const (
	AuditActionSeal        = "seal"
	AuditActionNarrowScope = "narrow_scope"
)

// Scope selects key versions by tenant and usage. Both lists are matched by
// exact string equality; a scope never expands into a prefix or a wildcard.
type Scope struct {
	Tenants []string
	Usages  []string
}

// KeyRef identifies one selected key version. Tenant and KeyID together form
// the identity of the key; the same key number under two tenants is two
// different keys.
type KeyRef struct {
	Tenant  string
	KeyID   string
	Usage   string
	Version int
}

// AuditEvent is one audit record of a manifest. At is a manifest-local logical
// stamp, not a wall-clock reading.
type AuditEvent struct {
	Seq      uint64
	Action   string
	OldScope Scope
	NewScope Scope
	At       int64
}

// GuardStats summarizes the registrations and manifests held by the guard.
// ByTenant, ByUsage and ByState count registered keys.
type GuardStats struct {
	Tenants   int
	Keys      int
	Manifests int
	Draft     int
	Sealed    int
	Entries   int
	ByTenant  map[string]int
	ByUsage   map[string]int
	ByState   map[string]int
}

// KeyBackupScopeGuard owns tenant registrations, managed key versions, backup
// manifests, their frozen entries and the per-manifest audit events.
type KeyBackupScopeGuard struct {
}

// NewKeyBackupScopeGuard creates an empty guard.
func NewKeyBackupScopeGuard() *KeyBackupScopeGuard {
	return &KeyBackupScopeGuard{}
}

// RegisterTenant admits one tenant to the guard. Registering the same tenant
// again is a no-op.
func (g *KeyBackupScopeGuard) RegisterTenant(tenant string) error {
	return errNotImplemented
}

// AddKey registers one managed key version under a tenant. A newer version of
// the same tenant and key number replaces the stored version; an equal or
// older version is rejected and the stored version is kept.
func (g *KeyBackupScopeGuard) AddKey(tenant, keyID, usage string, version int, state KeyState) error {
	return errNotImplemented
}

// CreateManifest selects every registered key that matches the scope exactly,
// freezes the selected versions, and returns the manifest identifier.
func (g *KeyBackupScopeGuard) CreateManifest(scope Scope) (string, error) {
	return "", errNotImplemented
}

// Seal freezes a manifest against further appends and records its digest.
// Sealing an already sealed manifest succeeds without changing it.
func (g *KeyBackupScopeGuard) Seal(manifestID string) error {
	return errNotImplemented
}

// AddEntry appends one key reference to an unsealed manifest. The reference
// must name a registered version that is already inside the manifest scope.
func (g *KeyBackupScopeGuard) AddEntry(manifestID string, keyRef KeyRef) error {
	return errNotImplemented
}

// NarrowScope shrinks a manifest scope to a subset of its current tenants and
// usages, drops the entries that fall outside the new scope and records an
// audit event.
func (g *KeyBackupScopeGuard) NarrowScope(manifestID string, scope Scope) error {
	return errNotImplemented
}

// Verify recomputes the manifest digest and checks the entry order and the
// parent chain. It returns ErrManifestDigestMismatch when anything differs.
func (g *KeyBackupScopeGuard) Verify(manifestID string) error {
	return errNotImplemented
}

// Entries returns the manifest entries in composite identity order.
func (g *KeyBackupScopeGuard) Entries(manifestID string) []KeyRef {
	return nil
}

// Digest returns the recorded digest of a manifest.
func (g *KeyBackupScopeGuard) Digest(manifestID string) (string, error) {
	return "", errNotImplemented
}

// AuditEvents returns the audit events of a manifest in sequence order.
func (g *KeyBackupScopeGuard) AuditEvents(manifestID string) []AuditEvent {
	return nil
}

// Snapshot serializes tenant registrations, key versions, manifests, scopes,
// sealed marks, digests and audit events.
func (g *KeyBackupScopeGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with the snapshot content. Invalid bytes or
// inconsistent content leave the current state untouched.
func (g *KeyBackupScopeGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes tenant registrations, key versions and manifests.
func (g *KeyBackupScopeGuard) Stats() GuardStats {
	return GuardStats{}
}
