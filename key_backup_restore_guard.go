package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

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

const snapshotVersion = 1

type keyIdentity struct {
	keyID   string
	version int
}

type manifestRecord struct {
	ID      string
	Tenant  string
	Purpose string
	Digest  string
	Refs    []KeyRef
}

type keyRecord struct {
	Ref            KeyRef
	Tenant         string
	Purpose        string
	State          string
	RestoredAt     int
	Quarantined    bool
	ManifestID     string
	ManifestDigest string
}

type grantRecord struct {
	ID          string
	ManifestID  string
	Digest      string
	Tenant      string
	Purpose     string
	ExpiresTick int
	Revoked     bool
}

// KeyBackupRestoreGuard holds sealed key backup manifests, managed key versions,
// restore grants, quarantine markers and the audit trail.
type KeyBackupRestoreGuard struct {
	mu          sync.Mutex
	manifests   map[string]*manifestRecord
	keys        map[keyIdentity]*keyRecord
	grants      map[string]*grantRecord
	audit       []AuditEvent
	nextGrant   int
	restores    int
	lastTick    int
	initialized bool
}

// NewKeyBackupRestoreGuard creates an empty guard.
func NewKeyBackupRestoreGuard() *KeyBackupRestoreGuard {
	g := &KeyBackupRestoreGuard{}
	g.initialize()
	return g
}

func (g *KeyBackupRestoreGuard) initialize() {
	if g.initialized {
		return
	}
	g.manifests = make(map[string]*manifestRecord)
	g.keys = make(map[keyIdentity]*keyRecord)
	g.grants = make(map[string]*grantRecord)
	g.initialized = true
}

func (g *KeyBackupRestoreGuard) ensureInitialized() {
	if !g.initialized {
		g.initialize()
	}
}

func identityOf(ref KeyRef) keyIdentity {
	return keyIdentity{keyID: ref.KeyID, version: ref.Version}
}

func identityRef(id keyIdentity) KeyRef {
	return KeyRef{KeyID: id.keyID, Version: id.version}
}

func normalizeState(state string) (string, bool) {
	switch state {
	case "":
		return KeyActive, true
	case KeyActive, KeyGrace, KeyRetired, KeyDestroyed, KeyRevoked, KeyQuarantined:
		return state, true
	default:
		return "", false
	}
}

func canonicalizeManifestRefs(refs []KeyRef) ([]KeyRef, error) {
	seen := make(map[keyIdentity]KeyRef, len(refs))
	for _, ref := range refs {
		if ref.KeyID == "" {
			return nil, ErrManifestNotFound
		}
		state, ok := normalizeState(ref.State)
		if !ok {
			return nil, ErrManifestConflict
		}
		id := identityOf(ref)
		normalized := KeyRef{KeyID: ref.KeyID, Version: ref.Version, State: state}
		if previous, exists := seen[id]; exists {
			if previous.State != normalized.State {
				return nil, ErrManifestConflict
			}
			continue
		}
		seen[id] = normalized
	}
	if len(seen) == 0 {
		return nil, ErrManifestNotFound
	}

	canonical := make([]KeyRef, 0, len(seen))
	for _, ref := range seen {
		canonical = append(canonical, ref)
	}
	sortKeyRefs(canonical)
	return canonical, nil
}

func deduplicateRestoreRefs(refs []KeyRef) ([]KeyRef, error) {
	seen := make(map[keyIdentity]struct{}, len(refs))
	unique := make([]KeyRef, 0, len(refs))
	for _, ref := range refs {
		if ref.KeyID == "" {
			return nil, ErrRestoreDenied
		}
		id := identityOf(ref)
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, identityRef(id))
	}
	sortKeyRefs(unique)
	return unique, nil
}

func sortKeyRefs(refs []KeyRef) {
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].KeyID != refs[j].KeyID {
			return refs[i].KeyID < refs[j].KeyID
		}
		return refs[i].Version < refs[j].Version
	})
}

func sameRefs(a, b []KeyRef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type digestPayload struct {
	Tenant  string   `json:"tenant"`
	Purpose string   `json:"purpose"`
	Refs    []KeyRef `json:"refs"`
}

func digestForManifest(tenant, purpose string, refs []KeyRef) string {
	payload := digestPayload{Tenant: tenant, Purpose: purpose, Refs: refs}
	data, _ := json.Marshal(payload)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func stateAvailable(state string) bool {
	return state == KeyActive || state == KeyGrace
}

func (k *keyRecord) view() KeyView {
	return KeyView{
		Ref:        k.Ref,
		Tenant:     k.Tenant,
		Purpose:    k.Purpose,
		State:      k.State,
		Available:  stateAvailable(k.State),
		RestoredAt: k.RestoredAt,
	}
}

func (g *KeyBackupRestoreGuard) appendAudit(kind, grantID, digest, result string, tick int, ref KeyRef) {
	event := AuditEvent{
		Seq:            len(g.audit) + 1,
		Kind:           kind,
		GrantID:        grantID,
		ManifestDigest: digest,
		Result:         result,
		Tick:           tick,
		Ref:            ref,
	}
	g.audit = append(g.audit, event)
}

// SealManifest fixes a manifest identity, tenant, purpose and the ordered key
// versions behind one digest.
func (g *KeyBackupRestoreGuard) SealManifest(manifestID, tenant, purpose string, refs []KeyRef) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()

	if manifestID == "" || tenant == "" || len(refs) == 0 {
		return "", ErrManifestNotFound
	}
	canonical, err := canonicalizeManifestRefs(refs)
	if err != nil {
		return "", err
	}

	if existing, ok := g.manifests[manifestID]; ok {
		if existing.Tenant != tenant || existing.Purpose != purpose || !sameRefs(existing.Refs, canonical) {
			return "", ErrManifestConflict
		}
		return existing.Digest, nil
	}

	for _, ref := range canonical {
		record, ok := g.keys[identityOf(ref)]
		if !ok {
			continue
		}
		if record.Tenant != tenant || record.Purpose != purpose || record.Ref.State != ref.State {
			return "", ErrManifestConflict
		}
	}

	digest := digestForManifest(tenant, purpose, canonical)
	manifest := &manifestRecord{
		ID:      manifestID,
		Tenant:  tenant,
		Purpose: purpose,
		Digest:  digest,
		Refs:    append([]KeyRef(nil), canonical...),
	}
	g.manifests[manifestID] = manifest

	for _, ref := range canonical {
		id := identityOf(ref)
		if _, exists := g.keys[id]; exists {
			continue
		}
		g.keys[id] = &keyRecord{
			Ref:            ref,
			Tenant:         tenant,
			Purpose:        purpose,
			State:          ref.State,
			RestoredAt:     -1,
			ManifestID:     manifestID,
			ManifestDigest: digest,
		}
	}
	return digest, nil
}

// IssueGrant issues a restore grant bound to the manifest digest, tenant,
// purpose and expiry tick.
func (g *KeyBackupRestoreGuard) IssueGrant(manifestID, tenant, purpose string, expiresTick int) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()

	manifest, ok := g.manifests[manifestID]
	if !ok || manifestID == "" {
		return "", ErrManifestNotFound
	}
	if manifest.Tenant != tenant || manifest.Purpose != purpose {
		return "", ErrGrantMismatch
	}

	for {
		g.nextGrant++
		grantID := fmt.Sprintf("grant-%d", g.nextGrant)
		if _, exists := g.grants[grantID]; exists {
			continue
		}
		g.grants[grantID] = &grantRecord{
			ID:          grantID,
			ManifestID:  manifest.ID,
			Digest:      manifest.Digest,
			Tenant:      manifest.Tenant,
			Purpose:     manifest.Purpose,
			ExpiresTick: expiresTick,
		}
		return grantID, nil
	}
}

func (g *KeyBackupRestoreGuard) deniedRestore(grantID, digest, result string, tick int, ref KeyRef, err error) (RestoreResult, error) {
	g.appendAudit(AuditKindRestore, grantID, digest, result, tick, ref)
	return RestoreResult{}, err
}

// Restore applies one restore request atomically after the full set passes the
// precheck.
func (g *KeyBackupRestoreGuard) Restore(grantID string, refs []KeyRef, tick int) (RestoreResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()
	g.lastTick = tick

	grant, ok := g.grants[grantID]
	if !ok || grant.Revoked {
		return g.deniedRestore(grantID, "", AuditResultDeniedMismatch, tick, KeyRef{}, ErrGrantMismatch)
	}

	manifest, ok := g.manifests[grant.ManifestID]
	if !ok || manifest.Digest != grant.Digest || manifest.Tenant != grant.Tenant || manifest.Purpose != grant.Purpose {
		return g.deniedRestore(grantID, grant.Digest, AuditResultDeniedMismatch, tick, KeyRef{}, ErrGrantMismatch)
	}
	if grant.ExpiresTick <= tick {
		return g.deniedRestore(grantID, manifest.Digest, AuditResultDeniedExpired, tick, KeyRef{}, ErrGrantExpired)
	}
	if len(refs) == 0 {
		return g.deniedRestore(grantID, manifest.Digest, AuditResultDeniedEmpty, tick, KeyRef{}, ErrRestoreDenied)
	}

	requested, err := deduplicateRestoreRefs(refs)
	if err != nil {
		return g.deniedRestore(grantID, manifest.Digest, AuditResultDeniedMismatch, tick, KeyRef{}, ErrGrantMismatch)
	}

	manifestRefs := make(map[keyIdentity]KeyRef, len(manifest.Refs))
	for _, ref := range manifest.Refs {
		manifestRefs[identityOf(ref)] = ref
	}
	for _, ref := range requested {
		if _, belongs := manifestRefs[identityOf(ref)]; !belongs {
			return g.deniedRestore(grantID, manifest.Digest, AuditResultDeniedMismatch, tick, ref, ErrGrantMismatch)
		}
	}

	for _, ref := range requested {
		record, exists := g.keys[identityOf(ref)]
		if !exists {
			return g.deniedRestore(grantID, manifest.Digest, AuditResultDeniedMismatch, tick, ref, ErrGrantMismatch)
		}
		if record.State == KeyDestroyed {
			return g.deniedRestore(grantID, manifest.Digest, AuditResultDeniedDestroyed, tick, ref, ErrKeyDestroyed)
		}
	}

	var revokedRef KeyRef
	hasRevoked := false
	for _, ref := range requested {
		record := g.keys[identityOf(ref)]
		if record.State == KeyRevoked || record.State == KeyQuarantined {
			if !hasRevoked {
				revokedRef = ref
				hasRevoked = true
			}
		}
	}
	if hasRevoked {
		for _, ref := range requested {
			record := g.keys[identityOf(ref)]
			if record.State != KeyRevoked {
				continue
			}
			record.State = KeyQuarantined
			record.Quarantined = true
			g.appendAudit(AuditKindQuarantine, grantID, manifest.Digest, AuditResultDeniedRevoked, tick, ref)
		}
		return g.deniedRestore(grantID, manifest.Digest, AuditResultDeniedRevoked, tick, revokedRef, ErrKeyRevoked)
	}

	if len(requested) != len(manifest.Refs) {
		return g.deniedRestore(grantID, manifest.Digest, AuditResultDeniedPartial, tick, KeyRef{}, ErrPartialRestore)
	}

	// Stage the complete result before touching visible key state. The staged
	// set is checked against the digest fixed at seal time, so a mismatch cannot
	// leave a partially restored set behind.
	staged := make([]KeyRef, len(manifest.Refs))
	for i, ref := range manifest.Refs {
		staged[i] = KeyRef{KeyID: ref.KeyID, Version: ref.Version, State: ref.State}
	}
	if digestForManifest(manifest.Tenant, manifest.Purpose, staged) != manifest.Digest {
		return g.deniedRestore(grantID, manifest.Digest, AuditResultDeniedPartial, tick, KeyRef{}, ErrPartialRestore)
	}

	for i, ref := range manifest.Refs {
		record := g.keys[identityOf(ref)]
		record.State = staged[i].State
		record.RestoredAt = tick
		record.Quarantined = false
	}
	g.restores++

	result := RestoreResult{
		GrantID:    grantID,
		ManifestID: manifest.ID,
		Digest:     manifest.Digest,
		Restored:   len(staged),
		Refs:       append([]KeyRef(nil), staged...),
	}
	g.appendAudit(AuditKindRestore, grantID, manifest.Digest, AuditResultAllowed, tick, KeyRef{})
	return result, nil
}

// ReleaseQuarantine moves one quarantined key version back to revoked.
func (g *KeyBackupRestoreGuard) ReleaseQuarantine(ref KeyRef) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()

	record, ok := g.keys[identityOf(ref)]
	if !ok {
		g.appendAudit(AuditKindRelease, "", "", AuditResultDeniedMismatch, g.lastTick, identityRef(identityOf(ref)))
		return ErrRestoreDenied
	}
	if record.State != KeyQuarantined || !record.Quarantined {
		g.appendAudit(AuditKindRelease, "", record.ManifestDigest, AuditResultDeniedMismatch, g.lastTick, identityRef(identityOf(ref)))
		return ErrRestoreDenied
	}

	record.State = KeyRevoked
	record.Quarantined = false
	g.appendAudit(AuditKindRelease, "", record.ManifestDigest, AuditResultReleased, g.lastTick, identityRef(identityOf(ref)))
	return nil
}

// GetKey reports the current view of one key version.
func (g *KeyBackupRestoreGuard) GetKey(ref KeyRef) (KeyView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()

	record, ok := g.keys[identityOf(ref)]
	if !ok {
		return KeyView{}, ErrKeyNotFound
	}
	return record.view(), nil
}

// Destroy moves a key version to the destroyed state.
func (g *KeyBackupRestoreGuard) Destroy(ref KeyRef) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()

	record, ok := g.keys[identityOf(ref)]
	if !ok {
		return ErrKeyNotFound
	}
	switch record.State {
	case KeyDestroyed:
		return nil
	case KeyRevoked, KeyQuarantined:
		return ErrKeyRevoked
	default:
		record.State = KeyDestroyed
		record.Quarantined = false
		return nil
	}
}

// Revoke moves a key version to the revoked state.
func (g *KeyBackupRestoreGuard) Revoke(ref KeyRef) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()

	record, ok := g.keys[identityOf(ref)]
	if !ok {
		return ErrKeyNotFound
	}
	switch record.State {
	case KeyRevoked:
		return nil
	case KeyDestroyed:
		return ErrKeyDestroyed
	case KeyQuarantined:
		return ErrKeyRevoked
	default:
		record.State = KeyRevoked
		record.Quarantined = false
		return nil
	}
}

type snapshotManifest struct {
	ID      string   `json:"id"`
	Tenant  string   `json:"tenant"`
	Purpose string   `json:"purpose"`
	Digest  string   `json:"digest"`
	Refs    []KeyRef `json:"refs"`
}

type snapshotKey struct {
	Ref            KeyRef `json:"ref"`
	Tenant         string `json:"tenant"`
	Purpose        string `json:"purpose"`
	State          string `json:"state"`
	RestoredAt     int    `json:"restored_at"`
	Quarantined    bool   `json:"quarantined"`
	ManifestID     string `json:"manifest_id"`
	ManifestDigest string `json:"manifest_digest"`
}

type snapshotGrant struct {
	ID          string `json:"id"`
	ManifestID  string `json:"manifest_id"`
	Digest      string `json:"digest"`
	Tenant      string `json:"tenant"`
	Purpose     string `json:"purpose"`
	ExpiresTick int    `json:"expires_tick"`
	Revoked     bool   `json:"revoked"`
}

type snapshotPayload struct {
	Version   int                `json:"version"`
	NextGrant int                `json:"next_grant"`
	LastTick  int                `json:"last_tick"`
	Restores  int                `json:"restores"`
	Manifests []snapshotManifest `json:"manifests"`
	Keys      []snapshotKey      `json:"keys"`
	Grants    []snapshotGrant    `json:"grants"`
	Audit     []AuditEvent       `json:"audit"`
}

type decodedGuard struct {
	manifests map[string]*manifestRecord
	keys      map[keyIdentity]*keyRecord
	grants    map[string]*grantRecord
	audit     []AuditEvent
	nextGrant int
	restores  int
	lastTick  int
}

// Snapshot serializes manifests, key states, grants, quarantine markers and the
// audit trail.
func (g *KeyBackupRestoreGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()

	manifestIDs := make([]string, 0, len(g.manifests))
	for id := range g.manifests {
		manifestIDs = append(manifestIDs, id)
	}
	sort.Strings(manifestIDs)

	payload := snapshotPayload{
		Version:   snapshotVersion,
		NextGrant: g.nextGrant,
		LastTick:  g.lastTick,
		Restores:  g.restores,
		Manifests: make([]snapshotManifest, 0, len(g.manifests)),
		Keys:      make([]snapshotKey, 0, len(g.keys)),
		Grants:    make([]snapshotGrant, 0, len(g.grants)),
		Audit:     append([]AuditEvent(nil), g.audit...),
	}
	for _, id := range manifestIDs {
		manifest := g.manifests[id]
		payload.Manifests = append(payload.Manifests, snapshotManifest{
			ID:      manifest.ID,
			Tenant:  manifest.Tenant,
			Purpose: manifest.Purpose,
			Digest:  manifest.Digest,
			Refs:    append([]KeyRef(nil), manifest.Refs...),
		})
	}

	keyIDs := make([]keyIdentity, 0, len(g.keys))
	for id := range g.keys {
		keyIDs = append(keyIDs, id)
	}
	sort.Slice(keyIDs, func(i, j int) bool {
		if keyIDs[i].keyID != keyIDs[j].keyID {
			return keyIDs[i].keyID < keyIDs[j].keyID
		}
		return keyIDs[i].version < keyIDs[j].version
	})
	for _, id := range keyIDs {
		record := g.keys[id]
		payload.Keys = append(payload.Keys, snapshotKey{
			Ref:            record.Ref,
			Tenant:         record.Tenant,
			Purpose:        record.Purpose,
			State:          record.State,
			RestoredAt:     record.RestoredAt,
			Quarantined:    record.Quarantined,
			ManifestID:     record.ManifestID,
			ManifestDigest: record.ManifestDigest,
		})
	}

	grantIDs := make([]string, 0, len(g.grants))
	for id := range g.grants {
		grantIDs = append(grantIDs, id)
	}
	sort.Strings(grantIDs)
	for _, id := range grantIDs {
		grant := g.grants[id]
		payload.Grants = append(payload.Grants, snapshotGrant{
			ID:          grant.ID,
			ManifestID:  grant.ManifestID,
			Digest:      grant.Digest,
			Tenant:      grant.Tenant,
			Purpose:     grant.Purpose,
			ExpiresTick: grant.ExpiresTick,
			Revoked:     grant.Revoked,
		})
	}

	return json.Marshal(payload)
}

func decodeSnapshot(data []byte) (*decodedGuard, error) {
	if len(data) == 0 {
		return nil, ErrInvalidSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var payload snapshotPayload
	if err := decoder.Decode(&payload); err != nil {
		return nil, ErrInvalidSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrInvalidSnapshot
	}
	if payload.Version != snapshotVersion || payload.NextGrant < 0 || payload.Restores < 0 {
		return nil, ErrInvalidSnapshot
	}

	decoded := &decodedGuard{
		manifests: make(map[string]*manifestRecord, len(payload.Manifests)),
		keys:      make(map[keyIdentity]*keyRecord, len(payload.Keys)),
		grants:    make(map[string]*grantRecord, len(payload.Grants)),
		audit:     append([]AuditEvent(nil), payload.Audit...),
		nextGrant: payload.NextGrant,
		restores:  payload.Restores,
		lastTick:  payload.LastTick,
	}

	for _, snapshot := range payload.Manifests {
		if snapshot.ID == "" || snapshot.Tenant == "" || snapshot.Digest == "" {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := decoded.manifests[snapshot.ID]; exists {
			return nil, ErrInvalidSnapshot
		}
		refs, err := canonicalizeManifestRefs(snapshot.Refs)
		if err != nil {
			return nil, ErrInvalidSnapshot
		}
		if digestForManifest(snapshot.Tenant, snapshot.Purpose, refs) != snapshot.Digest {
			return nil, ErrInvalidSnapshot
		}
		decoded.manifests[snapshot.ID] = &manifestRecord{
			ID:      snapshot.ID,
			Tenant:  snapshot.Tenant,
			Purpose: snapshot.Purpose,
			Digest:  snapshot.Digest,
			Refs:    refs,
		}
	}

	for _, snapshot := range payload.Keys {
		if snapshot.Ref.KeyID == "" {
			return nil, ErrInvalidSnapshot
		}
		sealedState, ok := normalizeState(snapshot.Ref.State)
		if !ok {
			return nil, ErrInvalidSnapshot
		}
		if _, ok := normalizeState(snapshot.State); !ok {
			return nil, ErrInvalidSnapshot
		}
		if snapshot.Quarantined != (snapshot.State == KeyQuarantined) {
			return nil, ErrInvalidSnapshot
		}
		id := identityOf(snapshot.Ref)
		if _, exists := decoded.keys[id]; exists {
			return nil, ErrInvalidSnapshot
		}
		manifest, exists := decoded.manifests[snapshot.ManifestID]
		if !exists || manifest.Tenant != snapshot.Tenant || manifest.Purpose != snapshot.Purpose ||
			manifest.Digest != snapshot.ManifestDigest {
			return nil, ErrInvalidSnapshot
		}
		var manifestRef KeyRef
		found := false
		for _, ref := range manifest.Refs {
			if identityOf(ref) == id {
				manifestRef = ref
				found = true
				break
			}
		}
		if !found || manifestRef.State != sealedState {
			return nil, ErrInvalidSnapshot
		}
		decoded.keys[id] = &keyRecord{
			Ref:            KeyRef{KeyID: snapshot.Ref.KeyID, Version: snapshot.Ref.Version, State: sealedState},
			Tenant:         snapshot.Tenant,
			Purpose:        snapshot.Purpose,
			State:          snapshot.State,
			RestoredAt:     snapshot.RestoredAt,
			Quarantined:    snapshot.Quarantined,
			ManifestID:     snapshot.ManifestID,
			ManifestDigest: snapshot.ManifestDigest,
		}
	}

	for _, manifest := range decoded.manifests {
		for _, ref := range manifest.Refs {
			record, exists := decoded.keys[identityOf(ref)]
			if !exists || record.Ref.State != ref.State {
				return nil, ErrInvalidSnapshot
			}
		}
	}

	for _, snapshot := range payload.Grants {
		if snapshot.ID == "" {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := decoded.grants[snapshot.ID]; exists {
			return nil, ErrInvalidSnapshot
		}
		manifest, exists := decoded.manifests[snapshot.ManifestID]
		if !exists || manifest.Digest != snapshot.Digest ||
			manifest.Tenant != snapshot.Tenant || manifest.Purpose != snapshot.Purpose {
			return nil, ErrInvalidSnapshot
		}
		decoded.grants[snapshot.ID] = &grantRecord{
			ID:          snapshot.ID,
			ManifestID:  snapshot.ManifestID,
			Digest:      snapshot.Digest,
			Tenant:      snapshot.Tenant,
			Purpose:     snapshot.Purpose,
			ExpiresTick: snapshot.ExpiresTick,
			Revoked:     snapshot.Revoked,
		}
	}

	successfulRestores := 0
	for i, event := range decoded.audit {
		if event.Seq != i+1 || !validAuditKind(event.Kind) || !validAuditResult(event.Result) {
			return nil, ErrInvalidSnapshot
		}
		if event.Kind == AuditKindRestore && event.Result == AuditResultAllowed {
			successfulRestores++
		}
	}
	if decoded.restores != successfulRestores {
		return nil, ErrInvalidSnapshot
	}
	return decoded, nil
}

func validAuditKind(kind string) bool {
	switch kind {
	case AuditKindRestore, AuditKindQuarantine, AuditKindRelease:
		return true
	default:
		return false
	}
}

func validAuditResult(result string) bool {
	switch result {
	case AuditResultAllowed,
		AuditResultDeniedExpired,
		AuditResultDeniedEmpty,
		AuditResultDeniedMismatch,
		AuditResultDeniedDestroyed,
		AuditResultDeniedRevoked,
		AuditResultDeniedPartial,
		AuditResultReleased:
		return true
	default:
		return false
	}
}

// RestoreState replaces the guard state with the snapshot content. Invalid
// content leaves the current state untouched.
func (g *KeyBackupRestoreGuard) RestoreState(data []byte) error {
	decoded, err := decodeSnapshot(data)
	if err != nil {
		return ErrInvalidSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.manifests = decoded.manifests
	g.keys = decoded.keys
	g.grants = decoded.grants
	g.audit = decoded.audit
	g.nextGrant = decoded.nextGrant
	g.restores = decoded.restores
	g.lastTick = decoded.lastTick
	g.initialized = true
	return nil
}

// Stats summarizes manifests, key versions by state and restore activity.
func (g *KeyBackupRestoreGuard) Stats() KeyStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()

	stats := KeyStats{
		Manifests: len(g.manifests),
		Keys:      len(g.keys),
		Grants:    len(g.grants),
		Restores:  g.restores,
		Audit:     len(g.audit),
	}
	for _, record := range g.keys {
		switch record.State {
		case KeyActive:
			stats.Active++
		case KeyGrace:
			stats.Grace++
		case KeyRetired:
			stats.Retired++
		case KeyDestroyed:
			stats.Destroyed++
		case KeyRevoked:
			stats.Revoked++
		case KeyQuarantined:
			stats.Quarantined++
		}
	}
	return stats
}

// AuditEvents returns the audit trail in occurrence order.
func (g *KeyBackupRestoreGuard) AuditEvents() []AuditEvent {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureInitialized()
	return append([]AuditEvent(nil), g.audit...)
}
