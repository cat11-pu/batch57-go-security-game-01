package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrBarrierRegression reports a barrier whose sequence is below the
	// watermark already reached for the same tenant and prefix.
	ErrBarrierRegression = errors.New("invalidation barrier regressed below the current watermark")
	// ErrStaleWrite reports a write whose sequence does not exceed the
	// watermark of every prefix that covers the key.
	ErrStaleWrite = errors.New("write sequence does not exceed the prefix watermark")
	// ErrPrefixInvalid reports a blank prefix or a prefix whose separator
	// form cannot be matched by whole segments.
	ErrPrefixInvalid = errors.New("prefix or key form is invalid")
	// ErrSequenceExhausted reports a reserved or unusable sequence number.
	ErrSequenceExhausted = errors.New("sequence number is exhausted")
	// ErrTenantMismatch reports a blank or foreign tenant.
	ErrTenantMismatch = errors.New("tenant does not match")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid guard snapshot")
	// ErrKeyNotFound reports that no live cache entry exists for a key.
	ErrKeyNotFound = errors.New("cache key not found")
	// ErrBarrierNotFound reports an unknown barrier identifier.
	ErrBarrierNotFound = errors.New("invalidation barrier not found")
)

// Barrier states. A published barrier is effective while it sits at the
// watermark of its tenant and prefix, and becomes surpassed once a barrier
// with a higher sequence takes the watermark.
const (
	BarrierProposed  = "proposed"
	BarrierEffective = "effective"
	BarrierSurpassed = "surpassed"
)

// Barrier is one prefix invalidation watermark published for a tenant.
type Barrier struct {
	BarrierID string
	Tenant    string
	Prefix    string
	Seq       uint64
	State     string
}

// CacheEntry is one committed cache value together with the sequence it was
// written at and whether a barrier has already invalidated it.
type CacheEntry struct {
	Tenant  string
	Key     string
	Seq     uint64
	Payload string
	Stale   bool
}

// AuditEvent records one barrier publication or one barrier replay.
type AuditEvent struct {
	Action    string
	Tenant    string
	Prefix    string
	BarrierID string
	Seq       uint64
}

// BarrierStats summarizes the tenants, prefixes, entries and barriers held by
// one guard.
type BarrierStats struct {
	Tenants  int
	Prefixes int
	Entries  int
	Valid    int
	Stale    int
	Barriers int
	Events   int
}

// CacheBarrierOrderGuard keeps a monotonic invalidation watermark per tenant
// and key prefix and decides entry visibility from tenant, prefix and write
// sequence.
type CacheBarrierOrderGuard struct{}

// NewCacheBarrierOrderGuard creates an empty guard.
func NewCacheBarrierOrderGuard() *CacheBarrierOrderGuard {
	return &CacheBarrierOrderGuard{}
}

// Write stores payload for a key at the given write sequence. A write whose
// sequence does not exceed the watermark of any prefix covering the key is
// refused with ErrStaleWrite.
func (g *CacheBarrierOrderGuard) Write(tenant, key string, seq uint64, payload string) error {
	return errNotImplemented
}

// Get returns the payload of one live entry. A missing or invalidated entry
// reports ErrKeyNotFound.
func (g *CacheBarrierOrderGuard) Get(tenant, key string) (string, error) {
	return "", errNotImplemented
}

// InvalidatePrefix publishes a barrier at seq for the tenant and prefix and
// invalidates every matching entry written at or below that sequence.
func (g *CacheBarrierOrderGuard) InvalidatePrefix(tenant, prefix string, seq uint64) (Barrier, error) {
	return Barrier{}, errNotImplemented
}

// Barrier reports the current barrier of a tenant and prefix.
func (g *CacheBarrierOrderGuard) Barrier(tenant, prefix string) (Barrier, error) {
	return Barrier{}, errNotImplemented
}

// ReplayBarrier re-applies an existing barrier by identifier without raising
// the watermark or touching entries written after it.
func (g *CacheBarrierOrderGuard) ReplayBarrier(barrierID string) error {
	return errNotImplemented
}

// ListStale lists the invalidated keys under a prefix in stable order without
// changing entries or watermarks.
func (g *CacheBarrierOrderGuard) ListStale(tenant, prefix string) ([]string, error) {
	return nil, errNotImplemented
}

// AuditEvents returns the audit trail of one tenant in append order.
func (g *CacheBarrierOrderGuard) AuditEvents(tenant string) []AuditEvent {
	return nil
}

// Stats summarizes the guard without changing its state.
func (g *CacheBarrierOrderGuard) Stats() BarrierStats {
	return BarrierStats{}
}

// Snapshot serializes watermarks, barriers, entries and the audit trail.
func (g *CacheBarrierOrderGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with the snapshot content. Malformed data
// is rejected with ErrInvalidSnapshot and leaves the current state untouched.
func (g *CacheBarrierOrderGuard) Restore(data []byte) error {
	return errNotImplemented
}
