package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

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

const (
	ownershipDigestDomain = "tenant-cache-replica-guard/ownership/v1"
	snapshotMagic         = "tenant-cache-replica-guard-snapshot"
	snapshotVersion       = 1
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

// replicaRecord is the internal mutable state of one copy identifier.
type replicaRecord struct {
	id            string
	owner         ReplicaOwnership
	seq           uint64
	order         uint64
	admitted      bool
	demoted       bool
	promoted      bool
	entries       map[string]string
	stagedDigest  string
	stagedEntries []CacheEntry
}

// snapshotFile is the serialized form of the guard state.
type snapshotFile struct {
	Magic        string            `json:"magic"`
	Version      int               `json:"version"`
	LocalCluster string            `json:"localCluster"`
	Watermarks   map[string]uint64 `json:"watermarks"`
	Replicas     []replicaSnapshot `json:"replicas"`
}

type replicaSnapshot struct {
	ID            string            `json:"id"`
	SourceCluster string            `json:"sourceCluster"`
	Tenant        string            `json:"tenant"`
	Epoch         uint64            `json:"epoch"`
	Seq           uint64            `json:"seq"`
	Order         uint64            `json:"order"`
	Admitted      bool              `json:"admitted"`
	Demoted       bool              `json:"demoted"`
	Promoted      bool              `json:"promoted"`
	Entries       map[string]string `json:"entries"`
	StagedDigest  string            `json:"stagedDigest,omitempty"`
	StagedEntries []CacheEntry      `json:"stagedEntries,omitempty"`
}

// TenantCacheReplicaGuard accepts replicated copies from peer clusters, keeps
// each tenant key space apart and refuses reads from copies that lag behind the
// tenant invalidation watermark.
type TenantCacheReplicaGuard struct {
	mu           sync.Mutex
	localCluster string
	replicas     map[string]*replicaRecord
	watermarks   map[string]uint64
	events       []AuditEvent
	nextOrder    uint64
	nextIndex    int
}

// NewTenantCacheReplicaGuard creates a guard for the given local cluster.
func NewTenantCacheReplicaGuard(localCluster string) *TenantCacheReplicaGuard {
	return &TenantCacheReplicaGuard{
		localCluster: localCluster,
		replicas:     make(map[string]*replicaRecord),
		watermarks:   make(map[string]uint64),
	}
}

// NewReplicaEnvelope builds an envelope and fills in its ownership digest.
func NewReplicaEnvelope(replicaID, sourceCluster, tenant string, epoch, seq uint64, entries []CacheEntry) ReplicaEnvelope {
	return ReplicaEnvelope{
		ReplicaID:     replicaID,
		SourceCluster: sourceCluster,
		Tenant:        tenant,
		Epoch:         epoch,
		Seq:           seq,
		Digest:        OwnershipDigest(sourceCluster, tenant, epoch, entries),
		Entries:       cloneEntries(entries),
	}
}

// OwnershipDigest returns the deterministic ownership digest of one copy.
func OwnershipDigest(sourceCluster, tenant string, epoch uint64, entries []CacheEntry) string {
	hasher := sha256.New()
	_, _ = io.WriteString(hasher, ownershipDigestDomain)
	_, _ = hasher.Write([]byte{0})
	writeFramedString(hasher, sourceCluster)
	writeFramedString(hasher, tenant)
	var epochBytes [8]byte
	binary.BigEndian.PutUint64(epochBytes[:], epoch)
	_, _ = hasher.Write(epochBytes[:])

	canonical := cloneEntries(entries)
	sort.SliceStable(canonical, func(i, j int) bool {
		return canonical[i].Key < canonical[j].Key
	})
	for _, entry := range canonical {
		writeFramedString(hasher, entry.Key)
		writeFramedString(hasher, entry.Value)
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func writeFramedString(w io.Writer, value string) {
	var lengthBytes [4]byte
	binary.BigEndian.PutUint32(lengthBytes[:], uint32(len(value)))
	_, _ = w.Write(lengthBytes[:])
	_, _ = io.WriteString(w, value)
}

func cloneEntries(entries []CacheEntry) []CacheEntry {
	if len(entries) == 0 {
		return nil
	}
	cloned := make([]CacheEntry, len(entries))
	copy(cloned, entries)
	return cloned
}

func cloneStringMap(source map[string]string) map[string]string {
	cloned := make(map[string]string, len(source))
	for key, value := range source {
		cloned[key] = value
	}
	return cloned
}

// recordAudit appends one event. The caller must hold g.mu.
func (g *TenantCacheReplicaGuard) recordAudit(action string, owner ReplicaOwnership, seq uint64, result string) AuditEvent {
	g.nextIndex++
	event := AuditEvent{
		Index:         g.nextIndex,
		Action:        action,
		SourceCluster: owner.SourceCluster,
		Tenant:        owner.Tenant,
		Epoch:         owner.Epoch,
		Seq:           seq,
		Result:        result,
	}
	g.events = append(g.events, event)
	return event
}

// Replicate receives one envelope from a source cluster. The identity fields
// must be present; the ownership digest is rechecked when the copy is admitted.
func (g *TenantCacheReplicaGuard) Replicate(env ReplicaEnvelope) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if env.ReplicaID == "" || env.SourceCluster == "" || env.Tenant == "" || env.Epoch == 0 || env.Digest == "" {
		g.recordAudit(AuditReplicate, ReplicaOwnership{
			SourceCluster: env.SourceCluster,
			Tenant:        env.Tenant,
			Epoch:         env.Epoch,
		}, env.Seq, ResultRejected)
		return ErrOwnershipMismatch
	}

	owner := ReplicaOwnership{
		SourceCluster: env.SourceCluster,
		Tenant:        env.Tenant,
		Epoch:         env.Epoch,
	}

	replica, exists := g.replicas[env.ReplicaID]
	if !exists {
		g.nextOrder++
		g.replicas[env.ReplicaID] = &replicaRecord{
			id:            env.ReplicaID,
			owner:         owner,
			seq:           env.Seq,
			order:         g.nextOrder,
			entries:       make(map[string]string),
			stagedDigest:  env.Digest,
			stagedEntries: cloneEntries(env.Entries),
		}
		g.recordAudit(AuditReplicate, owner, env.Seq, ResultAccepted)
		return nil
	}

	if replica.owner != owner {
		g.recordAudit(AuditReplicate, owner, env.Seq, ResultRejected)
		return ErrAdmitConflict
	}

	if replica.demoted {
		g.recordAudit(AuditReplicate, owner, env.Seq, ResultRejected)
		return ErrEpochStale
	}

	if !replica.admitted {
		replica.stagedDigest = env.Digest
		replica.stagedEntries = cloneEntries(env.Entries)
		if env.Seq > replica.seq {
			replica.seq = env.Seq
		}
		g.recordAudit(AuditReplicate, owner, env.Seq, ResultAccepted)
		return nil
	}

	if watermark, ok := g.watermarks[replica.owner.Tenant]; ok && replica.seq < watermark {
		g.recordAudit(AuditReplicate, owner, env.Seq, ResultRejected)
		return ErrReplicaReadOnly
	}

	for _, entry := range env.Entries {
		replica.entries[entry.Key] = entry.Value
	}
	if env.Seq > replica.seq {
		replica.seq = env.Seq
	}
	g.recordAudit(AuditReplicate, owner, env.Seq, ResultAccepted)
	return nil
}

// Admit validates the staged envelope of one copy and makes its entries
// readable inside the tenant partition bound at admission time.
func (g *TenantCacheReplicaGuard) Admit(replicaID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	replica, ok := g.replicas[replicaID]
	if !ok {
		g.recordAudit(AuditAdmit, ReplicaOwnership{}, 0, ResultRejected)
		return ErrOwnershipMismatch
	}

	if replica.admitted {
		g.recordAudit(AuditAdmit, replica.owner, replica.seq, ResultIdempotent)
		return nil
	}

	expectedDigest := OwnershipDigest(replica.owner.SourceCluster, replica.owner.Tenant, replica.owner.Epoch, replica.stagedEntries)
	if replica.stagedDigest == "" || expectedDigest != replica.stagedDigest {
		g.recordAudit(AuditAdmit, replica.owner, replica.seq, ResultRejected)
		delete(g.replicas, replicaID)
		return ErrOwnershipMismatch
	}

	replica.admitted = true
	if replica.entries == nil {
		replica.entries = make(map[string]string)
	}
	for _, entry := range replica.stagedEntries {
		replica.entries[entry.Key] = entry.Value
	}
	g.recordAudit(AuditAdmit, replica.owner, replica.seq, ResultAccepted)
	return nil
}

// Get reads one key from the partition of the named tenant.
func (g *TenantCacheReplicaGuard) Get(tenant string, key string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	partitionExists := false
	currentEpoch := uint64(0)
	for _, replica := range g.replicas {
		if !replica.admitted || replica.owner.Tenant != tenant {
			continue
		}
		partitionExists = true
		if replica.owner.Epoch > currentEpoch {
			currentEpoch = replica.owner.Epoch
		}
	}
	if !partitionExists {
		return "", ErrKeyNotFound
	}

	var candidates []*replicaRecord
	foreignMatch := false
	for _, replica := range g.replicas {
		if !replica.admitted {
			continue
		}
		if _, exists := replica.entries[key]; !exists {
			continue
		}
		if replica.owner.Tenant == tenant && replica.owner.Epoch == currentEpoch {
			candidates = append(candidates, replica)
		} else {
			foreignMatch = true
		}
	}

	if len(candidates) == 0 {
		if foreignMatch {
			return "", ErrTenantMismatch
		}
		return "", ErrKeyNotFound
	}

	chosen := candidates[0]
	for _, candidate := range candidates[1:] {
		if replicaRanksHigher(candidate, chosen) {
			chosen = candidate
		}
	}

	if watermark, ok := g.watermarks[tenant]; ok && chosen.seq < watermark {
		return "", ErrReplicaLagging
	}
	return chosen.entries[key], nil
}

// replicaRanksHigher reports whether a should serve before b for one key.
func replicaRanksHigher(a, b *replicaRecord) bool {
	aServing := a.promoted && !a.demoted
	bServing := b.promoted && !b.demoted
	if aServing != bServing {
		return aServing
	}
	if a.seq != b.seq {
		return a.seq > b.seq
	}
	return a.order > b.order
}

// SetWatermark records the invalidation watermark of one tenant.
func (g *TenantCacheReplicaGuard) SetWatermark(tenant string, seq uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.watermarks[tenant] = seq
	epoch := uint64(0)
	for _, replica := range g.replicas {
		if replica.admitted && replica.owner.Tenant == tenant && replica.owner.Epoch > epoch {
			epoch = replica.owner.Epoch
		}
	}
	g.recordAudit(AuditWatermark, ReplicaOwnership{
		SourceCluster: g.localCluster,
		Tenant:        tenant,
		Epoch:         epoch,
	}, seq, ResultAccepted)
	return nil
}

// Promote makes one admitted copy the serving copy of its tenant epoch after
// checking the presented epoch proof.
func (g *TenantCacheReplicaGuard) Promote(replicaID string, epochProof EpochProof) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	proofOwner := ReplicaOwnership{
		SourceCluster: epochProof.SourceCluster,
		Tenant:        epochProof.Tenant,
		Epoch:         epochProof.Epoch,
	}

	replica, ok := g.replicas[replicaID]
	if !ok {
		g.recordAudit(AuditPromote, proofOwner, 0, ResultRejected)
		return ErrOwnershipMismatch
	}

	if epochProof.ReplicaID != replicaID ||
		epochProof.SourceCluster != replica.owner.SourceCluster ||
		epochProof.Tenant != replica.owner.Tenant {
		g.recordAudit(AuditPromote, proofOwner, 0, ResultRejected)
		return ErrOwnershipMismatch
	}

	if epochProof.Epoch < replica.owner.Epoch {
		g.recordAudit(AuditPromote, proofOwner, 0, ResultRejected)
		return ErrEpochStale
	}

	if epochProof.Epoch > replica.owner.Epoch || !replica.admitted {
		g.recordAudit(AuditPromote, proofOwner, 0, ResultRejected)
		return ErrOwnershipMismatch
	}

	for _, other := range g.replicas {
		if other.id == replicaID || other.owner.Tenant != replica.owner.Tenant {
			continue
		}
		other.demoted = true
		other.promoted = false
	}
	replica.demoted = false
	replica.promoted = true

	g.recordAudit(AuditPromote, replica.owner, 0, ResultAccepted)
	return nil
}

// Demote marks one copy as no longer accepting writes. It is repeatable and
// keeps the demoted state stable across repeated calls.
func (g *TenantCacheReplicaGuard) Demote(replicaID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	replica, ok := g.replicas[replicaID]
	if !ok {
		g.recordAudit(AuditDemote, ReplicaOwnership{}, 0, ResultRejected)
		return ErrOwnershipMismatch
	}

	if replica.demoted {
		g.recordAudit(AuditDemote, replica.owner, replica.seq, ResultIdempotent)
		return nil
	}

	replica.demoted = true
	replica.promoted = false
	g.recordAudit(AuditDemote, replica.owner, replica.seq, ResultAccepted)
	return nil
}

// AuditEvents returns the recorded audit events in the order they happened.
func (g *TenantCacheReplicaGuard) AuditEvents() []AuditEvent {
	g.mu.Lock()
	defer g.mu.Unlock()

	events := make([]AuditEvent, len(g.events))
	copy(events, g.events)
	return events
}

// Stats summarizes the copies and entries held by the guard.
func (g *TenantCacheReplicaGuard) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := Stats{Events: len(g.events)}
	tenants := make(map[string]struct{})
	for _, replica := range g.replicas {
		stats.Replicas++
		if replica.demoted {
			stats.Demoted++
		}
		if !replica.admitted {
			continue
		}
		stats.Admitted++
		tenants[replica.owner.Tenant] = struct{}{}
		stats.Entries += len(replica.entries)
		if watermark, ok := g.watermarks[replica.owner.Tenant]; ok && replica.seq < watermark {
			stats.ReadOnly++
		}
	}
	stats.Tenants = len(tenants)
	return stats
}

// Snapshot serializes replica ownership, tenant watermarks, entries and read
// only markers.
func (g *TenantCacheReplicaGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := snapshotFile{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		LocalCluster: g.localCluster,
		Watermarks:   make(map[string]uint64, len(g.watermarks)),
		Replicas:     make([]replicaSnapshot, 0, len(g.replicas)),
	}
	for tenant, seq := range g.watermarks {
		snapshot.Watermarks[tenant] = seq
	}

	ids := make([]string, 0, len(g.replicas))
	for id := range g.replicas {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		replica := g.replicas[id]
		snapshot.Replicas = append(snapshot.Replicas, replicaSnapshot{
			ID:            replica.id,
			SourceCluster: replica.owner.SourceCluster,
			Tenant:        replica.owner.Tenant,
			Epoch:         replica.owner.Epoch,
			Seq:           replica.seq,
			Order:         replica.order,
			Admitted:      replica.admitted,
			Demoted:       replica.demoted,
			Promoted:      replica.promoted,
			Entries:       cloneStringMap(replica.entries),
			StagedDigest:  replica.stagedDigest,
			StagedEntries: cloneEntries(replica.stagedEntries),
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the guard state with the snapshot content. A corrupt or
// unsupported payload returns ErrInvalidSnapshot without touching the current
// state.
func (g *TenantCacheReplicaGuard) Restore(data []byte) error {
	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	for _, replica := range snapshot.Replicas {
		if replica.ID == "" || replica.SourceCluster == "" || replica.Tenant == "" || replica.Epoch == 0 {
			return ErrInvalidSnapshot
		}
	}

	watermarks := make(map[string]uint64, len(snapshot.Watermarks))
	for tenant, seq := range snapshot.Watermarks {
		watermarks[tenant] = seq
	}

	replicas := make(map[string]*replicaRecord, len(snapshot.Replicas))
	var nextOrder uint64
	for _, item := range snapshot.Replicas {
		if item.Order > nextOrder {
			nextOrder = item.Order
		}
		replicas[item.ID] = &replicaRecord{
			id:            item.ID,
			owner:         ReplicaOwnership{SourceCluster: item.SourceCluster, Tenant: item.Tenant, Epoch: item.Epoch},
			seq:           item.Seq,
			order:         item.Order,
			admitted:      item.Admitted,
			demoted:       item.Demoted,
			promoted:      item.Promoted,
			entries:       cloneStringMap(item.Entries),
			stagedDigest:  item.StagedDigest,
			stagedEntries: cloneEntries(item.StagedEntries),
		}
	}

	g.mu.Lock()
	g.replicas = replicas
	g.watermarks = watermarks
	g.events = nil
	g.nextIndex = 0
	g.nextOrder = nextOrder
	g.mu.Unlock()
	return nil
}
