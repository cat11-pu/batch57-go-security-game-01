package task

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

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

type tenantState struct {
	epoch   uint64
	entries map[string]CacheEntry
}

type adoptionRecord struct {
	digest  string
	tenants map[string]bool
}

type snapshotData struct {
	Version int              `json:"version"`
	Tenants []snapshotTenant `json:"tenants"`
}

type snapshotTenant struct {
	Tenant  string          `json:"tenant"`
	Epoch   uint64          `json:"epoch"`
	Entries []snapshotEntry `json:"entries"`
}

type snapshotEntry struct {
	Key         string `json:"key"`
	Value       []byte `json:"value"`
	Epoch       uint64 `json:"epoch"`
	Quarantined bool   `json:"quarantined"`
}

// CacheSnapshotEpochGuard keeps one effective epoch, one entry table and one
// isolation set per tenant space, and lets snapshots carry the tenant epochs
// they were taken at so that restores can reject epoch regressions.
type CacheSnapshotEpochGuard struct {
	mu sync.RWMutex

	tenants     map[string]*tenantState
	credentials map[string]FillCredential
	credSeq     uint64

	snapshots     map[uint64]string
	adoptions     map[uint64]*adoptionRecord
	nextSnapshot  uint64
	restores      int
	audit         []AuditEvent
	restoreActive atomic.Bool
}

// NewCacheSnapshotEpochGuard creates an empty guard.
func NewCacheSnapshotEpochGuard() *CacheSnapshotEpochGuard {
	return &CacheSnapshotEpochGuard{
		tenants:      make(map[string]*tenantState),
		credentials:  make(map[string]FillCredential),
		snapshots:    make(map[uint64]string),
		adoptions:    make(map[uint64]*adoptionRecord),
		nextSnapshot: 1,
	}
}

// AcquireFillCredential issues a write credential for the tenant space at its
// current epoch, creating the space at epoch one when it is first seen.
func (g *CacheSnapshotEpochGuard) AcquireFillCredential(tenant string) (FillCredential, error) {
	if strings.TrimSpace(tenant) == "" {
		return FillCredential{}, ErrInvalidTenant
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state, ok := g.tenants[tenant]
	if !ok {
		state = &tenantState{epoch: 1, entries: make(map[string]CacheEntry)}
		g.tenants[tenant] = state
	}

	cred := FillCredential{
		Tenant: tenant,
		Epoch:  state.epoch,
		Token:  g.newCredentialTokenLocked(),
	}
	g.credentials[cred.Token] = cred
	g.recordLocked("credential_acquired", tenant, state.epoch, "fill credential issued")
	return cred, nil
}

// Commit stores one payload for the tenant and key. The credential must belong
// to the tenant and must carry the current epoch; rejected commits change no
// entry.
func (g *CacheSnapshotEpochGuard) Commit(tenant, key string, value []byte, cred FillCredential) error {
	if strings.TrimSpace(tenant) == "" {
		return ErrInvalidTenant
	}
	if cred.Tenant != tenant {
		return ErrTenantMismatch
	}
	if strings.TrimSpace(key) == "" {
		return ErrInvalidKey
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	issued, ok := g.credentials[cred.Token]
	if !ok || issued.Tenant != cred.Tenant || issued.Epoch != cred.Epoch {
		return ErrCredentialRejected
	}

	state, ok := g.tenants[tenant]
	if !ok {
		return ErrInvalidTenant
	}
	if cred.Epoch < state.epoch {
		return ErrEpochStale
	}
	if cred.Epoch != state.epoch {
		return ErrCredentialRejected
	}

	entry := CacheEntry{
		Key:         key,
		Value:       append([]byte(nil), value...),
		Epoch:       state.epoch,
		Quarantined: false,
	}
	state.entries[key] = entry
	g.recordLocked("commit", tenant, state.epoch, "cache entry stored")
	return nil
}

// Get returns the payload of a live entry. Entries written at an older epoch
// or sitting in the isolation set are reported as missing.
func (g *CacheSnapshotEpochGuard) Get(tenant, key string) ([]byte, error) {
	if strings.TrimSpace(tenant) == "" {
		return nil, ErrInvalidTenant
	}
	if strings.TrimSpace(key) == "" {
		return nil, ErrInvalidKey
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	state, ok := g.tenants[tenant]
	if !ok {
		return nil, ErrKeyNotFound
	}
	entry, ok := state.entries[key]
	if !ok || entry.Quarantined || entry.Epoch != state.epoch {
		return nil, ErrKeyNotFound
	}
	return append([]byte(nil), entry.Value...), nil
}

// BumpEpoch promotes the tenant space to the next epoch and moves every entry
// written before the promotion into the isolation set.
func (g *CacheSnapshotEpochGuard) BumpEpoch(tenant string) (uint64, error) {
	if strings.TrimSpace(tenant) == "" {
		return 0, ErrInvalidTenant
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state, ok := g.tenants[tenant]
	if !ok {
		return 0, ErrInvalidTenant
	}
	if state.epoch >= EpochLimit {
		return state.epoch, ErrEpochExhausted
	}

	state.epoch++
	for key, entry := range state.entries {
		entry.Quarantined = true
		state.entries[key] = entry
	}
	g.recordLocked("epoch_bumped", tenant, state.epoch, "previous entries isolated")
	return state.epoch, nil
}

// Snapshot seals the epochs, entries and isolation sets of every tenant space
// and returns the snapshot token.
func (g *CacheSnapshotEpochGuard) Snapshot() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	data := g.buildSnapshotLocked()
	raw, err := json.Marshal(data)
	if err != nil {
		return "", ErrSnapshotCorrupt
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	number := g.nextSnapshot
	token := snapshotToken(number, digest, raw)

	g.snapshots[number] = digest
	g.nextSnapshot = number + 1
	g.recordLocked("snapshot_sealed", "", 0, fmt.Sprintf("snapshot %d sealed", number))
	return token, nil
}

// Restore applies the snapshot with all-or-nothing semantics. It rejects
// snapshots that would move a tenant epoch backwards and snapshots that run
// ahead of the current epoch until that epoch has been adopted.
func (g *CacheSnapshotEpochGuard) Restore(snapshotID string) error {
	if !g.restoreActive.CompareAndSwap(false, true) {
		return ErrRestoreInProgress
	}
	defer g.restoreActive.Store(false)

	number, digest, data, err := parseSnapshotToken(snapshotID)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if known, ok := g.snapshots[number]; ok && known != digest {
		return ErrSnapshotIDConflict
	}
	if record, ok := g.adoptions[number]; ok && record.digest != digest {
		return ErrSnapshotIDConflict
	}
	for tenant, snapshotTenant := range snapshotTenantsByTenant(data) {
		state, ok := g.tenants[tenant]
		if !ok {
			continue
		}
		if snapshotTenant.Epoch < state.epoch {
			return ErrSnapshotRegression
		}
		if snapshotTenant.Epoch > state.epoch {
			record, ok := g.adoptions[number]
			if !ok || record.digest != digest || !record.tenants[tenant] {
				return ErrAdoptionRequired
			}
		}
	}

	nextTenants := make(map[string]*tenantState, len(g.tenants)+len(data.Tenants))
	for tenant, state := range g.tenants {
		nextTenants[tenant] = state
	}
	for _, snapshotTenant := range data.Tenants {
		state := &tenantState{
			epoch:   snapshotTenant.Epoch,
			entries: make(map[string]CacheEntry),
		}
		if current, ok := g.tenants[snapshotTenant.Tenant]; ok {
			for key, entry := range current.entries {
				if entry.Quarantined {
					state.entries[key] = cloneEntry(entry)
				}
			}
		}
		for _, entry := range snapshotTenant.Entries {
			stored := CacheEntry{
				Key:         entry.Key,
				Value:       append([]byte(nil), entry.Value...),
				Epoch:       entry.Epoch,
				Quarantined: entry.Quarantined || entry.Epoch != snapshotTenant.Epoch,
			}
			state.entries[stored.Key] = stored
		}
		nextTenants[snapshotTenant.Tenant] = state
	}

	if _, ok := g.snapshots[number]; !ok {
		g.snapshots[number] = digest
	}
	if number >= g.nextSnapshot {
		g.nextSnapshot = number + 1
	}
	g.tenants = nextTenants
	g.restores++
	g.recordLocked("restore_applied", "", 0, fmt.Sprintf("snapshot %d restored", number))
	return nil
}

// AdoptEpoch records that the snapshot content for the tenant spaces whose
// snapshot epoch is ahead of the current epoch has been approved with the
// presented proof.
func (g *CacheSnapshotEpochGuard) AdoptEpoch(snapshotID, proof string) error {
	number, digest, data, err := parseSnapshotToken(snapshotID)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if known, ok := g.snapshots[number]; ok && known != digest {
		return ErrSnapshotIDConflict
	}
	if record, ok := g.adoptions[number]; ok && record.digest != digest {
		return ErrSnapshotIDConflict
	}

	var ahead []string
	for tenant, snapshotTenant := range snapshotTenantsByTenant(data) {
		state, ok := g.tenants[tenant]
		if ok && snapshotTenant.Epoch > state.epoch {
			ahead = append(ahead, tenant)
		}
	}
	if len(ahead) == 0 {
		return nil
	}
	sort.Strings(ahead)

	issued, ok := g.credentials[proof]
	if !ok {
		return ErrAdoptionRejected
	}
	matched := ""
	for _, tenant := range ahead {
		state := g.tenants[tenant]
		if issued.Tenant == tenant && issued.Epoch == state.epoch {
			matched = tenant
			break
		}
	}
	if matched == "" {
		return ErrAdoptionRejected
	}

	record, ok := g.adoptions[number]
	if !ok || record.digest != digest {
		record = &adoptionRecord{
			digest:  digest,
			tenants: make(map[string]bool),
		}
		g.adoptions[number] = record
	}
	record.tenants[matched] = true
	if _, ok := g.snapshots[number]; !ok {
		g.snapshots[number] = digest
	}
	if number >= g.nextSnapshot {
		g.nextSnapshot = number + 1
	}
	g.recordLocked("epoch_adopted", matched, g.tenants[matched].epoch, "snapshot epoch adopted")
	return nil
}

// Quarantine moves every entry of the tenant space into the isolation set.
// Repeating the call changes nothing.
func (g *CacheSnapshotEpochGuard) Quarantine(tenant string) error {
	if strings.TrimSpace(tenant) == "" {
		return ErrInvalidTenant
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	state, ok := g.tenants[tenant]
	if !ok {
		return ErrInvalidTenant
	}
	for key, entry := range state.entries {
		if !entry.Quarantined {
			entry.Quarantined = true
			state.entries[key] = entry
		}
	}
	g.recordLocked("tenant_quarantined", tenant, state.epoch, "entries isolated")
	return nil
}

// Stats summarizes tenant spaces, live entries, isolated entries and snapshot
// activity.
func (g *CacheSnapshotEpochGuard) Stats() GuardStats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	stats := GuardStats{
		Tenants:   len(g.tenants),
		Snapshots: len(g.snapshots),
		Restores:  g.restores,
	}
	for _, state := range g.tenants {
		for _, entry := range state.entries {
			if entry.Quarantined {
				stats.Quarantined++
				continue
			}
			if entry.Epoch == state.epoch {
				stats.Entries++
			} else {
				stats.Quarantined++
			}
		}
	}
	return stats
}

// AuditEvents returns the state changes recorded by the guard in order.
func (g *CacheSnapshotEpochGuard) AuditEvents() []AuditEvent {
	g.mu.RLock()
	defer g.mu.RUnlock()

	events := make([]AuditEvent, len(g.audit))
	copy(events, g.audit)
	return events
}

func (g *CacheSnapshotEpochGuard) newCredentialTokenLocked() string {
	g.credSeq++
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err == nil {
		return fmt.Sprintf("cred-%d-%s", g.credSeq, hex.EncodeToString(nonce[:]))
	}
	return fmt.Sprintf("cred-%d", g.credSeq)
}

func (g *CacheSnapshotEpochGuard) recordLocked(kind, tenant string, epoch uint64, detail string) {
	g.audit = append(g.audit, AuditEvent{
		Kind:   kind,
		Tenant: tenant,
		Epoch:  epoch,
		Detail: detail,
	})
}

func (g *CacheSnapshotEpochGuard) buildSnapshotLocked() snapshotData {
	names := make([]string, 0, len(g.tenants))
	for tenant := range g.tenants {
		names = append(names, tenant)
	}
	sort.Strings(names)

	data := snapshotData{
		Version: 1,
		Tenants: make([]snapshotTenant, 0, len(names)),
	}
	for _, tenant := range names {
		state := g.tenants[tenant]
		keys := make([]string, 0, len(state.entries))
		for key := range state.entries {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		entries := make([]snapshotEntry, 0, len(keys))
		for _, key := range keys {
			entry := state.entries[key]
			entries = append(entries, snapshotEntry{
				Key:         entry.Key,
				Value:       append([]byte(nil), entry.Value...),
				Epoch:       entry.Epoch,
				Quarantined: entry.Quarantined,
			})
		}
		data.Tenants = append(data.Tenants, snapshotTenant{
			Tenant:  tenant,
			Epoch:   state.epoch,
			Entries: entries,
		})
	}
	return data
}

func snapshotToken(number uint64, digest string, raw []byte) string {
	return fmt.Sprintf("snap-%d:%s:%s", number, digest, base64.RawURLEncoding.EncodeToString(raw))
}

func parseSnapshotToken(token string) (uint64, string, snapshotData, error) {
	var empty snapshotData
	if token == "" {
		return 0, "", empty, ErrInvalidSnapshot
	}
	parts := strings.Split(token, ":")
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "snap-") {
		return 0, "", empty, ErrInvalidSnapshot
	}
	numberText := strings.TrimPrefix(parts[0], "snap-")
	number, err := strconv.ParseUint(numberText, 10, 64)
	if err != nil || number == 0 {
		return 0, "", empty, ErrInvalidSnapshot
	}
	if len(parts[1]) != sha256.Size*2 {
		return 0, "", empty, ErrSnapshotCorrupt
	}
	expected, err := hex.DecodeString(parts[1])
	if err != nil {
		return 0, "", empty, ErrSnapshotCorrupt
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return 0, "", empty, ErrSnapshotCorrupt
	}
	actual := sha256.Sum256(raw)
	if subtle.ConstantTimeCompare(actual[:], expected) != 1 {
		return 0, "", empty, ErrSnapshotCorrupt
	}

	var data snapshotData
	if err := json.Unmarshal(raw, &data); err != nil {
		return 0, "", empty, ErrSnapshotCorrupt
	}
	if err := validateSnapshot(data); err != nil {
		return 0, "", empty, err
	}
	return number, parts[1], data, nil
}

func validateSnapshot(data snapshotData) error {
	if data.Version != 1 {
		return ErrSnapshotCorrupt
	}
	seenTenants := make(map[string]bool, len(data.Tenants))
	for _, tenant := range data.Tenants {
		if strings.TrimSpace(tenant.Tenant) == "" || tenant.Epoch == 0 || tenant.Epoch > EpochLimit {
			return ErrSnapshotCorrupt
		}
		if seenTenants[tenant.Tenant] {
			return ErrSnapshotCorrupt
		}
		seenTenants[tenant.Tenant] = true

		seenKeys := make(map[string]bool, len(tenant.Entries))
		for _, entry := range tenant.Entries {
			if strings.TrimSpace(entry.Key) == "" || entry.Epoch == 0 || entry.Epoch > tenant.Epoch {
				return ErrSnapshotCorrupt
			}
			if seenKeys[entry.Key] {
				return ErrSnapshotCorrupt
			}
			seenKeys[entry.Key] = true
		}
	}
	return nil
}

func snapshotTenantsByTenant(data snapshotData) map[string]snapshotTenant {
	result := make(map[string]snapshotTenant, len(data.Tenants))
	for _, tenant := range data.Tenants {
		result[tenant.Tenant] = tenant
	}
	return result
}

func cloneEntry(entry CacheEntry) CacheEntry {
	entry.Value = append([]byte(nil), entry.Value...)
	return entry
}
