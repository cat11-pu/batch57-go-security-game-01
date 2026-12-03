package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidTenant reports a blank tenant name or a tenant space that does
	// not exist in the guard.
	ErrInvalidTenant = errors.New("tenant name is blank or unknown")
	// ErrInvalidKey reports a blank cache key.
	ErrInvalidKey = errors.New("cache key must not be empty")
	// ErrKeyNotFound reports that no live cache entry exists for the key.
	ErrKeyNotFound = errors.New("cache entry not found")
	// ErrTenantMismatch reports a fill credential or adoption proof that is
	// bound to another tenant space.
	ErrTenantMismatch = errors.New("fill credential belongs to another tenant")
	// ErrEpochStale reports a fill credential issued for an epoch that is
	// behind the current epoch of the tenant space.
	ErrEpochStale = errors.New("fill credential epoch is behind the tenant epoch")
	// ErrCredentialRejected reports a fill credential whose token was not
	// issued by this guard.
	ErrCredentialRejected = errors.New("fill credential token is not valid")
	// ErrEpochExhausted reports that the tenant space already sits at the
	// highest epoch it may reach.
	ErrEpochExhausted = errors.New("tenant cache epoch limit reached")
	// ErrSnapshotRegression reports a snapshot whose tenant epoch is behind
	// the current epoch of the tenant space.
	ErrSnapshotRegression = errors.New("snapshot epoch is behind the current epoch")
	// ErrAdoptionRequired reports a snapshot whose tenant epoch is ahead of
	// the current epoch and has not been adopted yet.
	ErrAdoptionRequired = errors.New("snapshot epoch requires adoption before restore")
	// ErrAdoptionRejected reports an adoption proof that matches no tenant
	// space waiting for adoption.
	ErrAdoptionRejected = errors.New("adoption proof was rejected")
	// ErrSnapshotCorrupt reports snapshot content that cannot be trusted.
	ErrSnapshotCorrupt = errors.New("snapshot content is corrupt")
	// ErrSnapshotIDConflict reports a snapshot number already bound to
	// different content.
	ErrSnapshotIDConflict = errors.New("snapshot number is bound to different content")
	// ErrInvalidSnapshot reports an unknown or unreadable snapshot number.
	ErrInvalidSnapshot = errors.New("unknown snapshot number")
	// ErrRestoreInProgress reports a restore that is already running.
	ErrRestoreInProgress = errors.New("a restore is already running")
)

// EpochLimit is the highest cache epoch a tenant space may reach. A space at
// this epoch can no longer be promoted.
const EpochLimit uint64 = 1024

// FillCredential authorizes one cache write for one tenant space at the epoch
// the credential was acquired for.
type FillCredential struct {
	Tenant string
	Epoch  uint64
	Token  string
}

// CacheEntry is one cached payload together with the epoch it was written at
// and whether the entry sits in the isolation set of its tenant space.
type CacheEntry struct {
	Key         string
	Value       []byte
	Epoch       uint64
	Quarantined bool
}

// AuditEvent records one state change handled by the guard.
type AuditEvent struct {
	Kind   string
	Tenant string
	Epoch  uint64
	Detail string
}

// GuardStats summarizes tenant spaces, cache entries and snapshot activity.
type GuardStats struct {
	Tenants     int
	Entries     int
	Quarantined int
	Snapshots   int
	Restores    int
}

// CacheSnapshotEpochGuard keeps one effective epoch, one entry table and one
// isolation set per tenant space, and lets snapshots carry the tenant epochs
// they were taken at so that restores can reject epoch regressions.
type CacheSnapshotEpochGuard struct {
}

// NewCacheSnapshotEpochGuard creates an empty guard.
func NewCacheSnapshotEpochGuard() *CacheSnapshotEpochGuard {
	return &CacheSnapshotEpochGuard{}
}

// AcquireFillCredential issues a write credential for the tenant space at its
// current epoch, creating the space at epoch one when it is first seen.
func (g *CacheSnapshotEpochGuard) AcquireFillCredential(tenant string) (FillCredential, error) {
	return FillCredential{}, errNotImplemented
}

// Commit stores one payload for the tenant and key. The credential must belong
// to the tenant and must carry the current epoch; rejected commits change no
// entry.
func (g *CacheSnapshotEpochGuard) Commit(tenant, key string, value []byte, cred FillCredential) error {
	return errNotImplemented
}

// Get returns the payload of a live entry. Entries written at an older epoch
// or sitting in the isolation set are reported as missing.
func (g *CacheSnapshotEpochGuard) Get(tenant, key string) ([]byte, error) {
	return nil, errNotImplemented
}

// BumpEpoch promotes the tenant space to the next epoch and moves every entry
// written before the promotion into the isolation set.
func (g *CacheSnapshotEpochGuard) BumpEpoch(tenant string) (uint64, error) {
	return 0, errNotImplemented
}

// Snapshot seals the epochs, entries and isolation sets of every tenant space
// and returns the snapshot token.
func (g *CacheSnapshotEpochGuard) Snapshot() (string, error) {
	return "", errNotImplemented
}

// Restore applies the snapshot with all-or-nothing semantics. It rejects
// snapshots that would move a tenant epoch backwards and snapshots that run
// ahead of the current epoch until that epoch has been adopted.
func (g *CacheSnapshotEpochGuard) Restore(snapshotID string) error {
	return errNotImplemented
}

// AdoptEpoch records that the snapshot content for the tenant spaces whose
// snapshot epoch is ahead of the current epoch has been approved with the
// presented proof.
func (g *CacheSnapshotEpochGuard) AdoptEpoch(snapshotID, proof string) error {
	return errNotImplemented
}

// Quarantine moves every entry of the tenant space into the isolation set.
// Repeating the call changes nothing.
func (g *CacheSnapshotEpochGuard) Quarantine(tenant string) error {
	return errNotImplemented
}

// Stats summarizes tenant spaces, live entries, isolated entries and snapshot
// activity.
func (g *CacheSnapshotEpochGuard) Stats() GuardStats {
	return GuardStats{}
}

// AuditEvents returns the state changes recorded by the guard in order.
func (g *CacheSnapshotEpochGuard) AuditEvents() []AuditEvent {
	return nil
}
