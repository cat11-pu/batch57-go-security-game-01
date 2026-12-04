// Package task models the backup scope of managed key versions. A backup
// manifest is selected from the registered keys by tenant and usage, freezes
// the selected versions, can be sealed, and may only be narrowed afterwards.
package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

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

// KeyVersion is the single current managed version of one composite identity
// (tenant + key number). Re-registering the same identity with a higher
// version replaces this record; equal or older versions are rejected.
type KeyVersion struct {
	Tenant  string   `json:"tenant"`
	KeyID   string   `json:"key_id"`
	Usage   string   `json:"usage"`
	Version int      `json:"version"`
	State   KeyState `json:"state"`
}

// SelectionReport records the hit count and the reasons registered keys were
// not selected when a manifest was created.
type SelectionReport struct {
	Matched      int `json:"matched"`
	TenantMisses int `json:"tenant_misses"`
	UsageMisses  int `json:"usage_misses"`
}

// KeyBackupManifest is one frozen backup manifest. Entries are always stored
// in composite identity order (tenant, key number). Digest binds the scope,
// the ordered entries, their entry parent chain and the previous attestation
// parent link.
type KeyBackupManifest struct {
	ID       string          `json:"id"`
	Scope    Scope           `json:"scope"`
	Entries  []KeyRef        `json:"entries"`
	Sealed   bool            `json:"sealed"`
	Digest   string          `json:"digest"`
	Parent   string          `json:"parent_digest"`
	Revision int             `json:"revision"`
	Clock    int64           `json:"clock"`
	Report   SelectionReport `json:"report"`
	Events   []AuditEvent    `json:"events"`
}

// compositeKey is the compound identity of a managed key.
type compositeKey struct {
	Tenant string
	KeyID  string
}

// KeyBackupScopeGuard owns tenant registrations, managed key versions, backup
// manifests, their frozen entries and the per-manifest audit events. All
// exported methods are safe for concurrent use.
type KeyBackupScopeGuard struct {
	mu        sync.RWMutex
	tenants   map[string]struct{}
	keys      map[compositeKey]*KeyVersion
	manifests map[string]*KeyBackupManifest
	order     []string
	nextID    uint64
}

const (
	snapshotFormat = "key-backup-scope-guard-snapshot"
	snapshotSchema = 1
	digestDomain   = "gsb/batch57-go-safety-other-07/key_backup_scope_guard/v1"
)

var allowedUsages = map[string]struct{}{
	UsageEncrypt:      {},
	UsageSign:         {},
	UsageWrap:         {},
	UsageAuthenticate: {},
}

var validKeyStates = map[KeyState]struct{}{
	KeyStateActive:    {},
	KeyStateGrace:     {},
	KeyStateRetired:   {},
	KeyStateDestroyed: {},
	KeyStateRevoked:   {},
}

// NewKeyBackupScopeGuard creates an empty guard.
func NewKeyBackupScopeGuard() *KeyBackupScopeGuard {
	return &KeyBackupScopeGuard{
		tenants:   make(map[string]struct{}),
		keys:      make(map[compositeKey]*KeyVersion),
		manifests: make(map[string]*KeyBackupManifest),
	}
}

// ensureLocked initializes maps for a zero-value guard. The caller must hold
// the write lock.
func (g *KeyBackupScopeGuard) ensureLocked() {
	if g.tenants == nil {
		g.tenants = make(map[string]struct{})
	}
	if g.keys == nil {
		g.keys = make(map[compositeKey]*KeyVersion)
	}
	if g.manifests == nil {
		g.manifests = make(map[string]*KeyBackupManifest)
	}
}

// RegisterTenant admits one tenant to the guard. Registering the same tenant
// again is a no-op. A blank tenant is rejected with ErrTenantUnknown.
func (g *KeyBackupScopeGuard) RegisterTenant(tenant string) error {
	if tenant == "" {
		return ErrTenantUnknown
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()
	g.tenants[tenant] = struct{}{}
	return nil
}

// AddKey registers one managed key version under a tenant. The compound
// identity is (tenant, keyID): the same key number under two tenants is two
// independent records. A newer version of the same identity replaces the
// stored version; an equal or older version is rejected and the stored value
// is kept.
func (g *KeyBackupScopeGuard) AddKey(tenant, keyID, usage string, version int, state KeyState) error {
	if tenant == "" {
		return ErrTenantUnknown
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	if _, ok := g.tenants[tenant]; !ok {
		return fmt.Errorf("%w: tenant %q is not registered", ErrTenantUnknown, tenant)
	}
	if _, ok := allowedUsages[usage]; !ok {
		return fmt.Errorf("%w: usage %q is not in the allowed set", ErrUsageNotAllowed, usage)
	}
	if keyID == "" {
		return fmt.Errorf("%w: key number is blank", ErrInvalidKey)
	}
	if version <= 0 {
		return fmt.Errorf("%w: version %d is not positive", ErrInvalidKey, version)
	}
	if _, ok := validKeyStates[state]; !ok {
		return fmt.Errorf("%w: unknown key state %q", ErrInvalidKey, state)
	}

	identity := compositeKey{Tenant: tenant, KeyID: keyID}
	if existing, ok := g.keys[identity]; ok && version <= existing.Version {
		return fmt.Errorf("%w: %s/%s registered at version %d, rejected %d",
			ErrKeyVersionStale, tenant, keyID, existing.Version, version)
	}

	g.keys[identity] = &KeyVersion{
		Tenant:  tenant,
		KeyID:   keyID,
		Usage:   usage,
		Version: version,
		State:   state,
	}
	return nil
}

// CreateManifest selects every registered key that matches the scope exactly,
// freezes the selected versions in composite identity order and returns the
// manifest identifier. Matching is exact string equality on both tenant and
// usage; there is no prefix, wildcard or case folding.
func (g *KeyBackupScopeGuard) CreateManifest(scope Scope) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	entries, report := selectEntries(g.keys, scope)
	if len(entries) > MaxManifestEntries {
		return "", fmt.Errorf("%w: selected %d entries exceed the hard limit %d",
			ErrInvalidManifest, len(entries), MaxManifestEntries)
	}

	g.nextID++
	id := fmt.Sprintf("key-backup-manifest-%d", g.nextID)
	manifest := &KeyBackupManifest{
		ID:      id,
		Scope:   cloneScope(scope),
		Entries: entries,
		Report:  report,
		Events:  make([]AuditEvent, 0),
	}
	manifest.Digest = computeDigest(manifest)
	g.manifests[id] = manifest
	g.order = append(g.order, id)
	return id, nil
}

// Seal freezes a manifest against further appends and records its digest.
// The sealed mark and the digest are committed atomically under the guard
// lock. Sealing an already sealed manifest succeeds without changing the
// digest, the seal stamp or the audit trail.
func (g *KeyBackupScopeGuard) Seal(manifestID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	manifest, ok := g.manifests[manifestID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrManifestNotFound, manifestID)
	}
	if manifest.Sealed {
		return nil
	}
	manifest.Sealed = true
	manifest.Digest = computeDigest(manifest)
	g.appendEventLocked(manifest, AuditActionSeal, Scope{}, Scope{})
	return nil
}

// AddEntry appends one key reference to an unsealed manifest. The reference
// must exactly name a registered current version, must lie inside the
// manifest scope and must not duplicate an existing composite identity.
func (g *KeyBackupScopeGuard) AddEntry(manifestID string, keyRef KeyRef) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureLocked()

	manifest, ok := g.manifests[manifestID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrManifestNotFound, manifestID)
	}
	if manifest.Sealed {
		return fmt.Errorf("%w: %q", ErrManifestSealed, manifestID)
	}

	version, ok := g.keys[compositeKey{Tenant: keyRef.Tenant, KeyID: keyRef.KeyID}]
	if !ok {
		return fmt.Errorf("%w: %s/%s", ErrKeyNotFound, keyRef.Tenant, keyRef.KeyID)
	}
	if version.Usage != keyRef.Usage || version.Version != keyRef.Version {
		return fmt.Errorf("%w: reference %s/%s@%d/%s does not match registered %d/%s",
			ErrKeyVersionStale, keyRef.Tenant, keyRef.KeyID, keyRef.Version, keyRef.Usage,
			version.Version, version.Usage)
	}
	if !exactContains(manifest.Scope.Tenants, keyRef.Tenant) ||
		!exactContains(manifest.Scope.Usages, keyRef.Usage) {
		return fmt.Errorf("%w: entry %s/%s is outside the manifest scope",
			ErrInvalidManifest, keyRef.Tenant, keyRef.KeyID)
	}
	for _, existing := range manifest.Entries {
		if compareComposite(existing, keyRef) == 0 {
			return fmt.Errorf("%w: %s/%s is already an entry of manifest %q",
				ErrInvalidManifest, keyRef.Tenant, keyRef.KeyID, manifestID)
		}
	}
	if len(manifest.Entries) >= MaxManifestEntries {
		return fmt.Errorf("%w: manifest %q already holds the hard limit %d entries",
			ErrInvalidManifest, manifestID, MaxManifestEntries)
	}

	manifest.Entries = append(manifest.Entries, keyRef)
	sortKeyRefs(manifest.Entries)
	manifest.Digest = computeDigest(manifest)
	return nil
}

// NarrowScope shrinks a manifest scope to an exact subset of its current
// tenants and usages, drops the entries that fall outside the new scope,
// recomputes the chained digest and records one audit event. The subset test
// runs before any mutation, so a rejected widening leaves the manifest
// untouched and writes no audit event.
func (g *KeyBackupScopeGuard) NarrowScope(manifestID string, scope Scope) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	manifest, ok := g.manifests[manifestID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrManifestNotFound, manifestID)
	}
	if !scopeIsSubset(scope, manifest.Scope) {
		return fmt.Errorf("%w: new scope must be an exact subset of the current scope",
			ErrScopeWidenDenied)
	}

	oldScope := cloneScope(manifest.Scope)
	newScope := cloneScope(scope)
	reduced := make([]KeyRef, 0, len(manifest.Entries))
	for _, entry := range manifest.Entries {
		if exactContains(newScope.Tenants, entry.Tenant) &&
			exactContains(newScope.Usages, entry.Usage) {
			reduced = append(reduced, entry)
		}
	}
	sortKeyRefs(reduced)

	// Commit the narrowing as one atomic state transition and extend the
	// attestation parent chain from the previous recorded digest.
	manifest.Scope = newScope
	manifest.Entries = reduced
	manifest.Parent = manifest.Digest
	manifest.Revision++
	manifest.Digest = computeDigest(manifest)
	g.appendEventLocked(manifest, AuditActionNarrowScope, oldScope, newScope)
	return nil
}

// Verify recomputes the digest over the scope, the stored ordered entries and
// the parent chain and compares it with the recorded digest. For a sealed
// manifest any tampered entry, reordered entries, changed scope or missing
// parent link returns ErrManifestDigestMismatch. An unsealed manifest only
// runs consistency checks (canonical order and unique composite identity) and
// does not assert a recorded digest.
func (g *KeyBackupScopeGuard) Verify(manifestID string) error {
	g.mu.RLock()
	defer g.mu.RUnlock()

	manifest, ok := g.manifests[manifestID]
	if !ok {
		return fmt.Errorf("%w: %q", ErrManifestNotFound, manifestID)
	}
	if !canonicalEntryOrder(manifest.Entries) {
		return fmt.Errorf("%w: entries are not in composite identity order or contain a duplicate",
			ErrManifestDigestMismatch)
	}
	if !manifest.Sealed {
		return nil
	}
	if manifest.Revision > 0 && manifest.Parent == "" {
		return fmt.Errorf("%w: attestation parent chain link is missing", ErrManifestDigestMismatch)
	}
	if computeDigest(manifest) != manifest.Digest {
		return fmt.Errorf("%w: recorded digest does not match the scope, ordered entries or parent chain",
			ErrManifestDigestMismatch)
	}
	return nil
}

// Entries returns the manifest entries in composite identity order. The
// returned slice is a copy, so callers cannot mutate the guard state.
func (g *KeyBackupScopeGuard) Entries(manifestID string) []KeyRef {
	g.mu.RLock()
	defer g.mu.RUnlock()

	manifest, ok := g.manifests[manifestID]
	if !ok {
		return make([]KeyRef, 0)
	}
	return cloneKeyRefs(manifest.Entries)
}

// Digest returns the recorded digest of a manifest.
func (g *KeyBackupScopeGuard) Digest(manifestID string) (string, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	manifest, ok := g.manifests[manifestID]
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrManifestNotFound, manifestID)
	}
	return manifest.Digest, nil
}

// AuditEvents returns the audit events of a manifest in sequence order. The
// returned slice and its scope slices are copies.
func (g *KeyBackupScopeGuard) AuditEvents(manifestID string) []AuditEvent {
	g.mu.RLock()
	defer g.mu.RUnlock()

	manifest, ok := g.manifests[manifestID]
	if !ok {
		return make([]AuditEvent, 0)
	}
	events := make([]AuditEvent, len(manifest.Events))
	for i, event := range manifest.Events {
		event.OldScope = cloneScope(event.OldScope)
		event.NewScope = cloneScope(event.NewScope)
		events[i] = event
	}
	return events
}

// Snapshot serializes tenant registrations, current key versions, manifests,
// scopes, entries, sealed marks, digests, parent chains and audit events.
// The payload is deterministic for a given state and uses only the standard
// library.
func (g *KeyBackupScopeGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	payload := snapshotFile{
		Format:      snapshotFormat,
		Schema:      snapshotSchema,
		NextID:      g.nextID,
		Tenants:     sortedTenantNames(g.tenants),
		KeyVersions: sortedKeyVersions(g.keys),
		Manifests:   make([]*KeyBackupManifest, 0, len(g.order)),
	}
	for _, id := range g.order {
		if manifest := g.manifests[id]; manifest != nil {
			payload.Manifests = append(payload.Manifests, manifest)
		}
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("%w: cannot encode snapshot: %v", ErrInvalidManifest, err)
	}
	return data, nil
}

// Restore replaces the guard state with a previously produced snapshot. The
// payload is parsed and validated into fresh state first; any malformed or
// unrecognized bytes return ErrInvalidManifest without touching the live
// guard. Recorded digests are restored verbatim and never recomputed.
func (g *KeyBackupScopeGuard) Restore(data []byte) error {
	var payload snapshotFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: cannot parse snapshot: %v", ErrInvalidManifest, err)
	}
	if payload.Format != snapshotFormat || payload.Schema != snapshotSchema {
		return fmt.Errorf("%w: unrecognized snapshot format or schema", ErrInvalidManifest)
	}

	tenants := make(map[string]struct{}, len(payload.Tenants))
	for _, tenant := range payload.Tenants {
		tenants[tenant] = struct{}{}
	}
	keys := make(map[compositeKey]*KeyVersion, len(payload.KeyVersions))
	for i := range payload.KeyVersions {
		version := payload.KeyVersions[i]
		keys[compositeKey{Tenant: version.Tenant, KeyID: version.KeyID}] = &version
	}
	manifests := make(map[string]*KeyBackupManifest, len(payload.Manifests))
	order := make([]string, 0, len(payload.Manifests))
	for _, manifest := range payload.Manifests {
		if manifest == nil || manifest.ID == "" {
			return fmt.Errorf("%w: snapshot contains a manifest without an id", ErrInvalidManifest)
		}
		if _, exists := manifests[manifest.ID]; exists {
			return fmt.Errorf("%w: duplicate manifest id %q in snapshot", ErrInvalidManifest, manifest.ID)
		}
		manifests[manifest.ID] = manifest
		order = append(order, manifest.ID)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.tenants = tenants
	g.keys = keys
	g.manifests = manifests
	g.order = order
	g.nextID = payload.NextID
	return nil
}

// Stats summarizes tenant registrations, key versions and manifests.
func (g *KeyBackupScopeGuard) Stats() GuardStats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	stats := GuardStats{
		ByTenant: make(map[string]int),
		ByUsage:  make(map[string]int),
		ByState:  make(map[string]int),
	}
	stats.Tenants = len(g.tenants)
	stats.Keys = len(g.keys)
	for _, version := range g.keys {
		stats.ByTenant[version.Tenant]++
		stats.ByUsage[version.Usage]++
		stats.ByState[string(version.State)]++
	}
	stats.Manifests = len(g.manifests)
	for _, manifest := range g.manifests {
		stats.Entries += len(manifest.Entries)
		if manifest.Sealed {
			stats.Sealed++
		} else {
			stats.Draft++
		}
	}
	return stats
}

// snapshotFile is the on-disk/bytes representation of the whole guard.
type snapshotFile struct {
	Format      string               `json:"format"`
	Schema      int                  `json:"schema"`
	NextID      uint64               `json:"next_id"`
	Tenants     []string             `json:"tenants"`
	KeyVersions []KeyVersion         `json:"key_versions"`
	Manifests   []*KeyBackupManifest `json:"manifests"`
}

// appendEventLocked appends one audit event with a manifest-local logical
// stamp. The caller must hold the write lock.
func (g *KeyBackupScopeGuard) appendEventLocked(manifest *KeyBackupManifest, action string, oldScope, newScope Scope) {
	manifest.Clock++
	event := AuditEvent{
		Seq:      uint64(len(manifest.Events) + 1),
		Action:   action,
		OldScope: cloneScope(oldScope),
		NewScope: cloneScope(newScope),
		At:       manifest.Clock,
	}
	manifest.Events = append(manifest.Events, event)
}

// selectEntries performs exact scope selection over the current key
// registrations and returns the frozen references in composite order together
// with a miss report.
func selectEntries(keys map[compositeKey]*KeyVersion, scope Scope) ([]KeyRef, SelectionReport) {
	tenantSet := make(map[string]struct{}, len(scope.Tenants))
	for _, tenant := range scope.Tenants {
		tenantSet[tenant] = struct{}{}
	}
	usageSet := make(map[string]struct{}, len(scope.Usages))
	for _, usage := range scope.Usages {
		usageSet[usage] = struct{}{}
	}

	entries := make([]KeyRef, 0)
	report := SelectionReport{}
	for _, version := range keys {
		if _, ok := tenantSet[version.Tenant]; !ok {
			report.TenantMisses++
			continue
		}
		if _, ok := usageSet[version.Usage]; !ok {
			report.UsageMisses++
			continue
		}
		report.Matched++
		entries = append(entries, KeyRef{
			Tenant:  version.Tenant,
			KeyID:   version.KeyID,
			Usage:   version.Usage,
			Version: version.Version,
		})
	}
	sortKeyRefs(entries)
	return entries, report
}

// scopeIsSubset reports whether every selector in newScope occurs exactly in
// currentScope. Matching is character-for-character equality only.
func scopeIsSubset(newScope, currentScope Scope) bool {
	for _, tenant := range newScope.Tenants {
		if !exactContains(currentScope.Tenants, tenant) {
			return false
		}
	}
	for _, usage := range newScope.Usages {
		if !exactContains(currentScope.Usages, usage) {
			return false
		}
	}
	return true
}

// exactContains reports whether want equals one of the list entries exactly.
func exactContains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// compareComposite orders references by (tenant, key number) and returns -1,
// 0 or 1.
func compareComposite(a, b KeyRef) int {
	if a.Tenant != b.Tenant {
		if a.Tenant < b.Tenant {
			return -1
		}
		return 1
	}
	if a.KeyID != b.KeyID {
		if a.KeyID < b.KeyID {
			return -1
		}
		return 1
	}
	return 0
}

// sortKeyRefs sorts references in composite identity order.
func sortKeyRefs(refs []KeyRef) {
	sort.SliceStable(refs, func(i, j int) bool {
		return compareComposite(refs[i], refs[j]) < 0
	})
}

// canonicalEntryOrder reports whether refs are strictly increasing in
// composite identity order (no reordering and no duplicate identity).
func canonicalEntryOrder(refs []KeyRef) bool {
	for i := 1; i < len(refs); i++ {
		if compareComposite(refs[i-1], refs[i]) >= 0 {
			return false
		}
	}
	return true
}

func cloneScope(scope Scope) Scope {
	return Scope{Tenants: cloneStrings(scope.Tenants), Usages: cloneStrings(scope.Usages)}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneKeyRefs(refs []KeyRef) []KeyRef {
	if refs == nil {
		return nil
	}
	cloned := make([]KeyRef, len(refs))
	copy(cloned, refs)
	return cloned
}

func sortedTenantNames(tenants map[string]struct{}) []string {
	names := make([]string, 0, len(tenants))
	for tenant := range tenants {
		names = append(names, tenant)
	}
	sort.Strings(names)
	return names
}

func sortedKeyVersions(keys map[compositeKey]*KeyVersion) []KeyVersion {
	versions := make([]KeyVersion, 0, len(keys))
	for _, version := range keys {
		versions = append(versions, *version)
	}
	sort.Slice(versions, func(i, j int) bool {
		if versions[i].Tenant != versions[j].Tenant {
			return versions[i].Tenant < versions[j].Tenant
		}
		return versions[i].KeyID < versions[j].KeyID
	})
	return versions
}

// digestEnvelope is the canonical content covered by a manifest digest.
type digestEnvelope struct {
	Domain     string   `json:"domain"`
	ManifestID string   `json:"manifest_id"`
	Parent     string   `json:"parent_chain"`
	Revision   int      `json:"revision"`
	Scope      Scope    `json:"scope"`
	Entries    []KeyRef `json:"entries"`
	EntryRoot  string   `json:"entry_parent_root"`
}

// entryParentRoot builds a linked hash chain over the entries in stored order.
// Every link binds the previous link, so changing, reordering or removing an
// entry breaks the chain root.
func entryParentRoot(entries []KeyRef) string {
	parent := ""
	for _, entry := range entries {
		body, _ := json.Marshal(entry)
		hasher := sha256.New()
		_, _ = hasher.Write([]byte(digestDomain + "/entry\n"))
		_, _ = hasher.Write(body)
		_, _ = hasher.Write([]byte("\nparent="))
		_, _ = hasher.Write([]byte(parent))
		parent = hex.EncodeToString(hasher.Sum(nil))
	}
	return parent
}

// computeDigest returns the recorded digest of a manifest. It covers the
// scope, the ordered entries, the entry parent chain root and the manifest
// attestation parent link.
func computeDigest(manifest *KeyBackupManifest) string {
	envelope := digestEnvelope{
		Domain:     digestDomain,
		ManifestID: manifest.ID,
		Parent:     manifest.Parent,
		Revision:   manifest.Revision,
		Scope:      manifest.Scope,
		Entries:    manifest.Entries,
		EntryRoot:  entryParentRoot(manifest.Entries),
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		// All fields are JSON-safe strings, integers and value structs.
		panic(fmt.Sprintf("key backup guard: cannot encode digest envelope: %v", err))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
