// Package task models the shared cache of a multi-tenant service whose fills
// are accepted only under the tenant epoch that issued the fill credential.
package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
)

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

const (
	credentialActive    = "active"
	credentialCommitted = "committed"
	credentialReleased  = "released"
	credentialRevoked   = "revoked"
)

const snapshotVersion = 1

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

type cacheKey struct {
	namespace string
	key       string
}

type cacheEntry struct {
	epoch   uint64
	payload []byte
}

type quarantineEntry struct {
	namespace string
	key       string
	epoch     uint64
	payload   []byte
}

type credentialRecord struct {
	credential Credential
	status     string
}

type tenantState struct {
	epoch           uint64
	entries         map[cacheKey]cacheEntry
	quarantine      []quarantineEntry
	commits         int
	revocations     int
	misses          int
	quarantineReads int
	events          []Event
}

// TenantCacheEpochGuard keeps one monotonic epoch per tenant, issues fill
// credentials, commits payloads only under the current epoch and moves the
// entries of older epochs into quarantine.
type TenantCacheEpochGuard struct {
	mu               sync.Mutex
	maxEpoch         uint64
	tenants          map[string]*tenantState
	owners           map[cacheKey]string
	credentials      map[uint64]credentialRecord
	nextCredentialID uint64
}

// NewTenantCacheEpochGuard creates a guard. A zero MaxEpoch means the epoch of
// a tenant may rise up to the unsigned 64-bit maximum.
func NewTenantCacheEpochGuard(cfg Config) *TenantCacheEpochGuard {
	if cfg.MaxEpoch == 0 {
		cfg.MaxEpoch = math.MaxUint64
	}
	return &TenantCacheEpochGuard{
		maxEpoch:         cfg.MaxEpoch,
		tenants:          make(map[string]*tenantState),
		owners:           make(map[cacheKey]string),
		credentials:      make(map[uint64]credentialRecord),
		nextCredentialID: 1,
	}
}

// AcquireFillCredential takes a fill credential for the given tenant,
// namespace and key. The epoch must be the tenant epoch that is current now.
func (g *TenantCacheEpochGuard) AcquireFillCredential(tenant, namespace, key string, epoch uint64) (Credential, error) {
	if tenant == "" || namespace == "" || key == "" {
		return Credential{}, ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	ck := cacheKey{namespace: namespace, key: key}
	if owner, ok := g.owners[ck]; ok && owner != tenant {
		return Credential{}, ErrTenantMismatch
	}

	current := uint64(1)
	if st, ok := g.tenants[tenant]; ok {
		current = st.epoch
	}
	if epoch != current {
		return Credential{}, ErrEpochStale
	}

	st, ok := g.tenants[tenant]
	if !ok {
		st = newTenantState()
		g.tenants[tenant] = st
	}

	id := g.allocateCredentialID()
	g.owners[ck] = tenant
	credential := Credential{
		ID:        id,
		Tenant:    tenant,
		Namespace: namespace,
		Key:       key,
		Epoch:     epoch,
	}
	g.credentials[id] = credentialRecord{
		credential: credential,
		status:     credentialActive,
	}
	return credential, nil
}

// Commit writes the payload of one fill credential. A credential is accepted
// at most once and only while its epoch is still current.
func (g *TenantCacheEpochGuard) Commit(credential Credential, payload []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.credentials[credential.ID]
	if !ok || record.credential != credential {
		return ErrCredentialNotFound
	}
	st, ok := g.tenants[credential.Tenant]
	if !ok {
		return ErrCredentialNotFound
	}
	if credential.Epoch != st.epoch {
		return ErrCredentialRevoked
	}

	switch record.status {
	case credentialCommitted:
		return ErrAlreadyCommitted
	case credentialReleased, credentialRevoked:
		return ErrCredentialRevoked
	case credentialActive:
	default:
		return ErrCredentialNotFound
	}

	ck := cacheKey{namespace: credential.Namespace, key: credential.Key}
	st.entries[ck] = cacheEntry{
		epoch:   credential.Epoch,
		payload: cloneBytes(payload),
	}
	record.status = credentialCommitted
	g.credentials[credential.ID] = record
	st.commits++
	st.addEvent(EventKindCommit, fmt.Sprintf("credential %d committed %s/%s", credential.ID, credential.Namespace, credential.Key))
	return nil
}

// Get reads one key for one tenant. A key held in quarantine is reported as a
// miss; a key that was never written is reported as missing.
func (g *TenantCacheEpochGuard) Get(tenant, namespace, key string) ([]byte, bool, error) {
	if tenant == "" || namespace == "" || key == "" {
		return nil, false, ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	ck := cacheKey{namespace: namespace, key: key}
	if owner, ok := g.owners[ck]; ok && owner != tenant {
		return nil, false, ErrTenantMismatch
	}

	st, ok := g.tenants[tenant]
	if !ok {
		return nil, false, ErrKeyNotFound
	}
	if entry, ok := st.entries[ck]; ok {
		return cloneBytes(entry.payload), true, nil
	}
	if st.hasQuarantined(ck) {
		st.misses++
		st.quarantineReads++
		return nil, false, nil
	}
	st.misses++
	return nil, false, ErrKeyNotFound
}

// BumpEpoch advances the tenant epoch, revokes the outstanding credentials of
// the tenant and moves the entries of the previous epoch into quarantine.
func (g *TenantCacheEpochGuard) BumpEpoch(tenant string) (uint64, error) {
	if tenant == "" {
		return 0, ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	st, ok := g.tenants[tenant]
	if !ok {
		if uint64(1) >= g.maxEpoch {
			return 0, ErrEpochExhausted
		}
		st = newTenantState()
		g.tenants[tenant] = st
	}
	if st.epoch >= g.maxEpoch {
		return 0, ErrEpochExhausted
	}

	st.epoch++
	st.addEvent(EventKindBump, fmt.Sprintf("epoch advanced to %d", st.epoch))
	g.revokeOutstandingCredentials(tenant, st)
	moved := g.quarantineLiveEntries(st)
	if moved > 0 {
		st.addEvent(EventKindQuarantine, fmt.Sprintf("%d entries quarantined with digest %s", moved, st.quarantineDigest()))
	}
	return st.epoch, nil
}

// Quarantine reports how many entries of the tenant are held in quarantine.
func (g *TenantCacheEpochGuard) Quarantine(tenant string) (int, error) {
	if tenant == "" {
		return 0, ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	st, ok := g.tenants[tenant]
	if !ok {
		return 0, nil
	}
	return len(st.quarantine), nil
}

// ReleaseCredential voids one credential without touching any other state.
func (g *TenantCacheEpochGuard) ReleaseCredential(credential Credential) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.credentials[credential.ID]
	if !ok || record.credential != credential {
		return ErrCredentialNotFound
	}
	st, ok := g.tenants[credential.Tenant]
	if !ok {
		return ErrCredentialNotFound
	}
	switch record.status {
	case credentialReleased, credentialRevoked:
		return ErrAlreadyRevoked
	case credentialCommitted:
		return ErrAlreadyCommitted
	case credentialActive:
	default:
		return ErrCredentialNotFound
	}

	record.status = credentialReleased
	g.credentials[credential.ID] = record
	st.revocations++
	st.addEvent(EventKindRevoke, fmt.Sprintf("credential %d released", credential.ID))
	return nil
}

// Snapshot serializes the epochs, entries, quarantined entries, credentials,
// counters and audit events of every tenant.
func (g *TenantCacheEpochGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc := snapshotDocument{
		Version:          snapshotVersion,
		NextCredentialID: g.nextCredentialID,
	}

	tenantNames := make([]string, 0, len(g.tenants))
	for tenant := range g.tenants {
		tenantNames = append(tenantNames, tenant)
	}
	sort.Strings(tenantNames)
	for _, tenant := range tenantNames {
		st := g.tenants[tenant]
		t := tenantSnapshot{
			Tenant:          tenant,
			Epoch:           st.epoch,
			Commits:         st.commits,
			Revocations:     st.revocations,
			Misses:          st.misses,
			QuarantineReads: st.quarantineReads,
			Events:          cloneEvents(st.events),
		}

		keys := make([]cacheKey, 0, len(st.entries))
		for key := range st.entries {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].namespace != keys[j].namespace {
				return keys[i].namespace < keys[j].namespace
			}
			return keys[i].key < keys[j].key
		})
		for _, key := range keys {
			entry := st.entries[key]
			t.Entries = append(t.Entries, entrySnapshot{
				Namespace: key.namespace,
				Key:       key.key,
				Epoch:     entry.epoch,
				Payload:   cloneBytes(entry.payload),
			})
		}

		quarantine := append([]quarantineEntry(nil), st.quarantine...)
		sort.Slice(quarantine, func(i, j int) bool {
			if quarantine[i].namespace != quarantine[j].namespace {
				return quarantine[i].namespace < quarantine[j].namespace
			}
			if quarantine[i].key != quarantine[j].key {
				return quarantine[i].key < quarantine[j].key
			}
			return quarantine[i].epoch < quarantine[j].epoch
		})
		for _, entry := range quarantine {
			t.Quarantine = append(t.Quarantine, quarantineSnapshot{
				Namespace: entry.namespace,
				Key:       entry.key,
				Epoch:     entry.epoch,
				Payload:   cloneBytes(entry.payload),
			})
		}
		doc.Tenants = append(doc.Tenants, t)
	}

	credentialIDs := make([]uint64, 0, len(g.credentials))
	for id := range g.credentials {
		credentialIDs = append(credentialIDs, id)
	}
	sort.Slice(credentialIDs, func(i, j int) bool { return credentialIDs[i] < credentialIDs[j] })
	for _, id := range credentialIDs {
		record := g.credentials[id]
		doc.Credentials = append(doc.Credentials, credentialSnapshot{
			Credential: record.credential,
			Status:     record.status,
		})
	}

	ownerKeys := make([]cacheKey, 0, len(g.owners))
	for key := range g.owners {
		ownerKeys = append(ownerKeys, key)
	}
	sort.Slice(ownerKeys, func(i, j int) bool {
		if ownerKeys[i].namespace != ownerKeys[j].namespace {
			return ownerKeys[i].namespace < ownerKeys[j].namespace
		}
		return ownerKeys[i].key < ownerKeys[j].key
	})
	for _, key := range ownerKeys {
		doc.Owners = append(doc.Owners, ownerSnapshot{
			Namespace: key.namespace,
			Key:       key.key,
			Tenant:    g.owners[key],
		})
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	return data, nil
}

// Restore replaces the guard state with snapshot content. A snapshot that
// would move any tenant epoch backwards is refused.
func (g *TenantCacheEpochGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrInvalidSnapshot
	}

	restored, nextID, err := g.buildSnapshotState(doc)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	for tenant, current := range g.tenants {
		incoming, ok := restored[tenant]
		if !ok || incoming.epoch < current.epoch {
			return ErrInvalidSnapshot
		}
	}

	g.tenants = restored
	g.credentials = make(map[uint64]credentialRecord)
	g.owners = make(map[cacheKey]string)
	for _, credential := range doc.Credentials {
		g.credentials[credential.Credential.ID] = credentialRecord{
			credential: credential.Credential,
			status:     credential.Status,
		}
	}
	for _, owner := range doc.Owners {
		g.owners[cacheKey{namespace: owner.Namespace, key: owner.Key}] = owner.Tenant
	}
	g.nextCredentialID = nextID
	return nil
}

// Stats summarizes one tenant.
func (g *TenantCacheEpochGuard) Stats(tenant string) Stats {
	g.mu.Lock()
	defer g.mu.Unlock()

	st, ok := g.tenants[tenant]
	if !ok {
		return Stats{}
	}
	return Stats{
		Epoch:            st.epoch,
		Entries:          len(st.entries),
		Quarantined:      len(st.quarantine),
		QuarantineDigest: st.quarantineDigest(),
		Commits:          st.commits,
		Revocations:      st.revocations,
		Misses:           st.misses,
		QuarantineReads:  st.quarantineReads,
	}
}

// AuditEvents returns the audit trail of one tenant in occurrence order.
func (g *TenantCacheEpochGuard) AuditEvents(tenant string) []Event {
	g.mu.Lock()
	defer g.mu.Unlock()

	st, ok := g.tenants[tenant]
	if !ok {
		return nil
	}
	return cloneEvents(st.events)
}

func newTenantState() *tenantState {
	return &tenantState{
		epoch:   1,
		entries: make(map[cacheKey]cacheEntry),
	}
}

func (g *TenantCacheEpochGuard) allocateCredentialID() uint64 {
	for {
		id := g.nextCredentialID
		if id == 0 {
			id = 1
		}
		g.nextCredentialID = id + 1
		if _, exists := g.credentials[id]; !exists {
			return id
		}
	}
}

func (g *TenantCacheEpochGuard) revokeOutstandingCredentials(tenant string, st *tenantState) {
	ids := make([]uint64, 0)
	for id, record := range g.credentials {
		if record.credential.Tenant == tenant && record.status == credentialActive {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		record := g.credentials[id]
		record.status = credentialRevoked
		g.credentials[id] = record
		st.revocations++
		st.addEvent(EventKindRevoke, fmt.Sprintf("credential %d revoked by epoch bump", id))
	}
}

func (g *TenantCacheEpochGuard) quarantineLiveEntries(st *tenantState) int {
	keys := make([]cacheKey, 0, len(st.entries))
	for key, entry := range st.entries {
		if entry.epoch < st.epoch {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].namespace != keys[j].namespace {
			return keys[i].namespace < keys[j].namespace
		}
		return keys[i].key < keys[j].key
	})
	for _, key := range keys {
		entry := st.entries[key]
		st.quarantine = append(st.quarantine, quarantineEntry{
			namespace: key.namespace,
			key:       key.key,
			epoch:     entry.epoch,
			payload:   cloneBytes(entry.payload),
		})
		delete(st.entries, key)
	}
	return len(keys)
}

func (st *tenantState) addEvent(kind, detail string) {
	st.events = append(st.events, Event{
		Seq:    len(st.events) + 1,
		Kind:   kind,
		Detail: detail,
	})
}

func (st *tenantState) hasQuarantined(key cacheKey) bool {
	for _, entry := range st.quarantine {
		if entry.namespace == key.namespace && entry.key == key.key {
			return true
		}
	}
	return false
}

func (st *tenantState) quarantineDigest() string {
	if len(st.quarantine) == 0 {
		return ""
	}
	entries := append([]quarantineEntry(nil), st.quarantine...)
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].namespace != entries[j].namespace {
			return entries[i].namespace < entries[j].namespace
		}
		if entries[i].key != entries[j].key {
			return entries[i].key < entries[j].key
		}
		if entries[i].epoch != entries[j].epoch {
			return entries[i].epoch < entries[j].epoch
		}
		return string(entries[i].payload) < string(entries[j].payload)
	})

	h := sha256.New()
	for _, entry := range entries {
		fmt.Fprintf(h, "%s\x00%s\x00%d\x00%d\x00", entry.namespace, entry.key, entry.epoch, len(entry.payload))
		h.Write(entry.payload)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func cloneBytes(payload []byte) []byte {
	if payload == nil {
		return nil
	}
	return append([]byte(nil), payload...)
}

func cloneEvents(events []Event) []Event {
	if events == nil {
		return nil
	}
	return append([]Event(nil), events...)
}

type snapshotDocument struct {
	Version          int                  `json:"version"`
	NextCredentialID uint64               `json:"next_credential_id"`
	Tenants          []tenantSnapshot     `json:"tenants"`
	Credentials      []credentialSnapshot `json:"credentials"`
	Owners           []ownerSnapshot      `json:"owners"`
}

type tenantSnapshot struct {
	Tenant          string               `json:"tenant"`
	Epoch           uint64               `json:"epoch"`
	Entries         []entrySnapshot      `json:"entries"`
	Quarantine      []quarantineSnapshot `json:"quarantine"`
	Commits         int                  `json:"commits"`
	Revocations     int                  `json:"revocations"`
	Misses          int                  `json:"misses"`
	QuarantineReads int                  `json:"quarantine_reads"`
	Events          []Event              `json:"events"`
}

type entrySnapshot struct {
	Namespace string `json:"namespace"`
	Key       string `json:"key"`
	Epoch     uint64 `json:"epoch"`
	Payload   []byte `json:"payload"`
}

type quarantineSnapshot struct {
	Namespace string `json:"namespace"`
	Key       string `json:"key"`
	Epoch     uint64 `json:"epoch"`
	Payload   []byte `json:"payload"`
}

type credentialSnapshot struct {
	Credential Credential `json:"credential"`
	Status     string     `json:"status"`
}

type ownerSnapshot struct {
	Namespace string `json:"namespace"`
	Key       string `json:"key"`
	Tenant    string `json:"tenant"`
}

func (g *TenantCacheEpochGuard) buildSnapshotState(doc snapshotDocument) (map[string]*tenantState, uint64, error) {
	if doc.Version != snapshotVersion {
		return nil, 0, ErrInvalidSnapshot
	}

	tenants := make(map[string]*tenantState, len(doc.Tenants))
	for _, snapshot := range doc.Tenants {
		if snapshot.Tenant == "" || snapshot.Epoch == 0 || snapshot.Epoch > g.maxEpoch {
			return nil, 0, ErrInvalidSnapshot
		}
		if _, exists := tenants[snapshot.Tenant]; exists {
			return nil, 0, ErrInvalidSnapshot
		}

		st := &tenantState{
			epoch:           snapshot.Epoch,
			entries:         make(map[cacheKey]cacheEntry, len(snapshot.Entries)),
			quarantine:      make([]quarantineEntry, 0, len(snapshot.Quarantine)),
			commits:         snapshot.Commits,
			revocations:     snapshot.Revocations,
			misses:          snapshot.Misses,
			quarantineReads: snapshot.QuarantineReads,
			events:          cloneEvents(snapshot.Events),
		}
		for _, entry := range snapshot.Entries {
			if entry.Namespace == "" || entry.Key == "" || entry.Epoch != st.epoch {
				return nil, 0, ErrInvalidSnapshot
			}
			ck := cacheKey{namespace: entry.Namespace, key: entry.Key}
			if _, exists := st.entries[ck]; exists {
				return nil, 0, ErrInvalidSnapshot
			}
			st.entries[ck] = cacheEntry{epoch: entry.Epoch, payload: cloneBytes(entry.Payload)}
		}
		for _, entry := range snapshot.Quarantine {
			if entry.Namespace == "" || entry.Key == "" || entry.Epoch == 0 || entry.Epoch >= st.epoch {
				return nil, 0, ErrInvalidSnapshot
			}
			st.quarantine = append(st.quarantine, quarantineEntry{
				namespace: entry.Namespace,
				key:       entry.Key,
				epoch:     entry.Epoch,
				payload:   cloneBytes(entry.Payload),
			})
		}
		commitEvents, revokeEvents := 0, 0
		for i, event := range st.events {
			if event.Seq != i+1 {
				return nil, 0, ErrInvalidSnapshot
			}
			switch event.Kind {
			case EventKindCommit:
				commitEvents++
			case EventKindRevoke:
				revokeEvents++
			case EventKindBump, EventKindQuarantine:
			default:
				return nil, 0, ErrInvalidSnapshot
			}
		}
		if commitEvents != st.commits || revokeEvents != st.revocations {
			return nil, 0, ErrInvalidSnapshot
		}
		tenants[snapshot.Tenant] = st
	}

	maxCredentialID := uint64(0)
	credentials := make(map[uint64]credentialSnapshot, len(doc.Credentials))
	for _, snapshot := range doc.Credentials {
		credential := snapshot.Credential
		if credential.ID == 0 || credential.Tenant == "" || credential.Namespace == "" || credential.Key == "" || credential.Epoch == 0 {
			return nil, 0, ErrInvalidSnapshot
		}
		if _, exists := credentials[credential.ID]; exists {
			return nil, 0, ErrInvalidSnapshot
		}
		st, exists := tenants[credential.Tenant]
		if !exists || credential.Epoch > st.epoch {
			return nil, 0, ErrInvalidSnapshot
		}
		switch snapshot.Status {
		case credentialActive, credentialCommitted, credentialReleased, credentialRevoked:
		default:
			return nil, 0, ErrInvalidSnapshot
		}
		if snapshot.Status == credentialActive && credential.Epoch != st.epoch {
			return nil, 0, ErrInvalidSnapshot
		}
		credentials[credential.ID] = snapshot
		if credential.ID > maxCredentialID {
			maxCredentialID = credential.ID
		}
	}

	owners := make(map[cacheKey]string, len(doc.Owners))
	for _, owner := range doc.Owners {
		if owner.Namespace == "" || owner.Key == "" || owner.Tenant == "" {
			return nil, 0, ErrInvalidSnapshot
		}
		if _, exists := tenants[owner.Tenant]; !exists {
			return nil, 0, ErrInvalidSnapshot
		}
		ck := cacheKey{namespace: owner.Namespace, key: owner.Key}
		if _, exists := owners[ck]; exists {
			return nil, 0, ErrInvalidSnapshot
		}
		owners[ck] = owner.Tenant
	}
	for tenant, st := range tenants {
		for key := range st.entries {
			if owner, ok := owners[key]; !ok || owner != tenant {
				return nil, 0, ErrInvalidSnapshot
			}
		}
		for _, entry := range st.quarantine {
			key := cacheKey{namespace: entry.namespace, key: entry.key}
			if owner, ok := owners[key]; !ok || owner != tenant {
				return nil, 0, ErrInvalidSnapshot
			}
		}
	}
	for _, credential := range credentials {
		key := cacheKey{namespace: credential.Credential.Namespace, key: credential.Credential.Key}
		if owner, ok := owners[key]; !ok || owner != credential.Credential.Tenant {
			return nil, 0, ErrInvalidSnapshot
		}
	}

	nextID := doc.NextCredentialID
	if maxCredentialID == math.MaxUint64 {
		nextID = 1
	} else if minimum := maxCredentialID + 1; nextID < minimum {
		nextID = minimum
	}
	if nextID == 0 {
		nextID = 1
	}
	return tenants, nextID, nil
}
