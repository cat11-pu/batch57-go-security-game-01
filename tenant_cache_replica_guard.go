package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrOwnershipMismatch reports an envelope whose required identity fields
	// are missing or whose ownership digest does not match its content.
	ErrOwnershipMismatch = errors.New("replica ownership does not match the envelope")
	// ErrReplicaLagging reports a read from a copy that is behind the tenant
	// invalidation watermark and may therefore still hold invalidated entries.
	ErrReplicaLagging = errors.New("replica is behind the tenant watermark")
	// ErrEpochStale reports a write or a promotion proof bound to a tenant
	// epoch that has already been superseded.
	ErrEpochStale = errors.New("replica epoch is stale")
	// ErrReplicaReadOnly reports a write to a copy that must not accept new
	// entries.
	ErrReplicaReadOnly = errors.New("replica is read only")
	// ErrAdmitConflict reports one replica identifier bound to two different
	// envelopes.
	ErrAdmitConflict = errors.New("replica identifier is bound to another envelope")
	// ErrTenantMismatch reports a key that belongs to another tenant partition.
	ErrTenantMismatch = errors.New("cache key belongs to another tenant partition")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid replica guard snapshot")
	// ErrKeyNotFound reports an unknown cache key.
	ErrKeyNotFound = errors.New("cache key not found")
)

// Audit actions recorded for later inspection.
const (
	AuditReplicate = "replicate"
	AuditAdmit     = "admit"
	AuditWrite     = "write"
	AuditWatermark = "watermark"
	AuditPromote   = "promote"
	AuditDemote    = "demote"
)

// Audit results recorded together with an action.
const (
	ResultAccepted   = "accepted"
	ResultRejected   = "rejected"
	ResultIdempotent = "idempotent"
	ResultIgnored    = "ignored"
)

// CacheEntry is one key and value carried by a replicated copy.
type CacheEntry struct {
	Key   string
	Value string
}

// ReplicaOwnership is the composite identity of a replicated copy: the source
// cluster, the tenant and the tenant epoch.
type ReplicaOwnership struct {
	SourceCluster string
	Tenant        string
	Epoch         uint64
}

// ReplicaEnvelope is the unit handed to the local cluster by a source cluster.
// The digest covers the ownership identity together with the carried entries.
type ReplicaEnvelope struct {
	ReplicaID     string
	SourceCluster string
	Tenant        string
	Epoch         uint64
	Seq           uint64
	Digest        string
	Entries       []CacheEntry
}

// EpochProof is presented when one copy asks to become the serving copy of its
// tenant epoch.
type EpochProof struct {
	ReplicaID     string
	SourceCluster string
	Tenant        string
	Epoch         uint64
}

// AuditEvent is one recorded transition with the identity that caused it.
type AuditEvent struct {
	Index         int
	Action        string
	SourceCluster string
	Tenant        string
	Epoch         uint64
	Seq           uint64
	Result        string
}

// Stats summarizes the copies and entries held by the guard.
type Stats struct {
	Replicas int
	Admitted int
	ReadOnly int
	Demoted  int
	Tenants  int
	Entries  int
	Events   int
}

// TenantCacheReplicaGuard accepts replicated copies from peer clusters, keeps
// each tenant key space apart and refuses reads from copies that lag behind the
// tenant invalidation watermark.
type TenantCacheReplicaGuard struct {
	localCluster string
}

// NewTenantCacheReplicaGuard creates a guard for the given local cluster.
func NewTenantCacheReplicaGuard(localCluster string) *TenantCacheReplicaGuard {
	return &TenantCacheReplicaGuard{localCluster: localCluster}
}

// NewReplicaEnvelope builds an envelope and fills in its ownership digest.
func NewReplicaEnvelope(replicaID, sourceCluster, tenant string, epoch, seq uint64, entries []CacheEntry) ReplicaEnvelope {
	return ReplicaEnvelope{}
}

// OwnershipDigest returns the deterministic ownership digest of one copy.
func OwnershipDigest(sourceCluster, tenant string, epoch uint64, entries []CacheEntry) string {
	return ""
}

// Replicate receives one envelope from a source cluster.
func (g *TenantCacheReplicaGuard) Replicate(env ReplicaEnvelope) error {
	return errNotImplemented
}

// Admit validates the staged envelope of one copy and makes its entries
// readable inside the tenant partition bound at admission time.
func (g *TenantCacheReplicaGuard) Admit(replicaID string) error {
	return errNotImplemented
}

// Get reads one key from the partition of the named tenant.
func (g *TenantCacheReplicaGuard) Get(tenant string, key string) (string, error) {
	return "", errNotImplemented
}

// SetWatermark records the invalidation watermark of one tenant.
func (g *TenantCacheReplicaGuard) SetWatermark(tenant string, seq uint64) error {
	return errNotImplemented
}

// Promote makes one admitted copy the serving copy of its tenant epoch after
// checking the presented epoch proof.
func (g *TenantCacheReplicaGuard) Promote(replicaID string, epochProof EpochProof) error {
	return errNotImplemented
}

// Demote marks one admitted copy as no longer accepting writes.
func (g *TenantCacheReplicaGuard) Demote(replicaID string) error {
	return errNotImplemented
}

// AuditEvents returns the recorded audit events in the order they happened.
func (g *TenantCacheReplicaGuard) AuditEvents() []AuditEvent {
	return nil
}

// Stats summarizes the copies and entries held by the guard.
func (g *TenantCacheReplicaGuard) Stats() Stats {
	return Stats{}
}

// Snapshot serializes replica ownership, tenant watermarks, entries and read
// only markers.
func (g *TenantCacheReplicaGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with the snapshot content.
func (g *TenantCacheReplicaGuard) Restore(data []byte) error {
	return errNotImplemented
}
