// Package task models the shared cache of a multi-tenant service whose fills
// are accepted only under the tenant epoch that issued the fill credential.
package task

import (
	"errors"
	"math"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrTenantMismatch reports a key that belongs to another tenant.
	ErrTenantMismatch = errors.New("tenant mismatch")
	// ErrEpochStale reports a fill credential request for a non-current epoch.
	ErrEpochStale = errors.New("epoch stale")
	// ErrCredentialRevoked reports a credential invalidated by an epoch bump.
	ErrCredentialRevoked = errors.New("credential revoked")
	// ErrEpochExhausted reports that a tenant epoch cannot advance further.
	ErrEpochExhausted = errors.New("epoch exhausted")
	// ErrCredentialNotFound reports an unknown or mismatched credential.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrKeyNotFound reports a key that was never written for the tenant.
	ErrKeyNotFound = errors.New("key not found")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid snapshot")
	// ErrAlreadyCommitted reports a credential that already completed one
	// commit.
	ErrAlreadyCommitted = errors.New("credential already committed")
	// ErrAlreadyRevoked reports a credential that was already revoked.
	ErrAlreadyRevoked = errors.New("credential already revoked")
	// ErrInvalidArgument reports blank tenant, namespace or key values.
	ErrInvalidArgument = errors.New("invalid argument")
)

// Event kinds recorded in a tenant audit trail.
const (
	EventKindBump       = "bump"
	EventKindRevoke     = "revoke"
	EventKindQuarantine = "quarantine"
	EventKindCommit     = "commit"
)

// Config carries the guard limits. MaxEpoch caps every tenant epoch; a zero
// value means the unsigned 64-bit maximum.
type Config struct {
	MaxEpoch uint64
}

// Credential is a fill permit for one tenant, namespace and key at the epoch
// that was current when the permit was taken.
type Credential struct {
	ID        uint64
	Tenant    string
	Namespace string
	Key       string
	Epoch     uint64
}

// Stats summarizes one tenant at one point in time.
type Stats struct {
	Epoch            uint64
	Entries          int
	Quarantined      int
	QuarantineDigest string
	Commits          int
	Revocations      int
	Misses           int
	QuarantineReads  int
}

// Event is one audit record of a tenant.
type Event struct {
	Seq    int
	Kind   string
	Detail string
}

// TenantCacheEpochGuard keeps one monotonic epoch per tenant, issues fill
// credentials, commits payloads only under the current epoch and moves the
// entries of older epochs into quarantine.
type TenantCacheEpochGuard struct {
	maxEpoch uint64
}

// NewTenantCacheEpochGuard creates a guard. A zero MaxEpoch means the epoch of
// a tenant may rise up to the unsigned 64-bit maximum.
func NewTenantCacheEpochGuard(cfg Config) *TenantCacheEpochGuard {
	if cfg.MaxEpoch == 0 {
		cfg.MaxEpoch = math.MaxUint64
	}
	return &TenantCacheEpochGuard{maxEpoch: cfg.MaxEpoch}
}

// AcquireFillCredential takes a fill credential for the given tenant,
// namespace and key. The epoch must be the tenant epoch that is current now.
func (g *TenantCacheEpochGuard) AcquireFillCredential(tenant, namespace, key string, epoch uint64) (Credential, error) {
	return Credential{}, errNotImplemented
}

// Commit writes the payload of one fill credential. A credential is accepted
// at most once and only while its epoch is still current.
func (g *TenantCacheEpochGuard) Commit(credential Credential, payload []byte) error {
	return errNotImplemented
}

// Get reads one key for one tenant. A key held in quarantine is reported as a
// miss; a key that was never written is reported as missing.
func (g *TenantCacheEpochGuard) Get(tenant, namespace, key string) ([]byte, bool, error) {
	return nil, false, errNotImplemented
}

// BumpEpoch advances the tenant epoch, revokes the outstanding credentials of
// the tenant and moves the entries of the previous epoch into quarantine.
func (g *TenantCacheEpochGuard) BumpEpoch(tenant string) (uint64, error) {
	return 0, errNotImplemented
}

// Quarantine reports how many entries of the tenant are held in quarantine.
func (g *TenantCacheEpochGuard) Quarantine(tenant string) (int, error) {
	return 0, errNotImplemented
}

// ReleaseCredential voids one credential without touching any other state.
func (g *TenantCacheEpochGuard) ReleaseCredential(credential Credential) error {
	return errNotImplemented
}

// Snapshot serializes the epochs, entries, quarantined entries, credentials,
// counters and audit events of every tenant.
func (g *TenantCacheEpochGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with snapshot content. A snapshot that
// would move any tenant epoch backwards is refused.
func (g *TenantCacheEpochGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes one tenant.
func (g *TenantCacheEpochGuard) Stats(tenant string) Stats {
	return Stats{}
}

// AuditEvents returns the audit trail of one tenant in occurrence order.
func (g *TenantCacheEpochGuard) AuditEvents(tenant string) []Event {
	return nil
}
