package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"sort"
	"strings"
	"sync"
)

// Errors reported by KeyBackupManifestSeal. Every exported operation returns
// one of these values (wrapped with %w where context is needed) so callers can
// match them with errors.Is.
var (
	// ErrManifestSealed reports an append, an entry rewrite or a scope change
	// aimed at a manifest that is already sealed.
	ErrManifestSealed = errors.New("key backup manifest is sealed")
	// ErrSealConflict reports a seal request that lost against another seal of
	// the same manifest, or a request that reached a manifest mid-transition.
	ErrSealConflict = errors.New("key backup manifest seal conflict")
	// ErrManifestDigestMismatch reports that a sealed manifest no longer
	// matches the digest recorded when it was sealed.
	ErrManifestDigestMismatch = errors.New("key backup manifest digest mismatch")
	// ErrParentMissing reports a parent link that names no manifest.
	ErrParentMissing = errors.New("key backup manifest parent missing")
	// ErrScopeMismatch reports a scope change whose value differs from the
	// scope recorded at seal time.
	ErrScopeMismatch = errors.New("key backup manifest scope mismatch")
	// ErrEntryNotFound reports a rewrite that names an entry the manifest does
	// not hold.
	ErrEntryNotFound = errors.New("key backup manifest entry not found")
	// ErrInvalidManifest reports a blank identity, an unknown manifest, a state
	// that does not allow the request, or snapshot content that fails the
	// cross-check performed by Restore.
	ErrInvalidManifest = errors.New("invalid key backup manifest")
	// ErrKeyNotFound reports an entry that names no managed key version.
	ErrKeyNotFound = errors.New("key version not found")
)

// Manifest states. A manifest is created as a draft, moves through the sealing
// step into the sealed state, and a sealed manifest may end up voided. Sealed
// and voided manifests never return to draft.
const (
	ManifestDraft   = "draft"
	ManifestSealing = "sealing"
	ManifestSealed  = "sealed"
	ManifestVoided  = "voided"
)

// Audit event kinds recorded by the seal. Every accepted or rejected state
// change appends exactly one event; events are kept in the order they happen.
const (
	AuditManifestCreated = "manifest-created"
	AuditEntryAppended   = "entry-appended"
	AuditEntryDuplicate  = "entry-duplicate"
	AuditEntryReplaced   = "entry-replaced"
	AuditScopeChanged    = "scope-changed"
	AuditAppendRejected  = "append-rejected"
	AuditRewriteRejected = "rewrite-rejected"
	AuditSealed          = "manifest-sealed"
	AuditSealConflict    = "seal-conflict"
	AuditVerified        = "manifest-verified"
	AuditVerifyFailed    = "manifest-verify-failed"
	AuditVoided          = "manifest-voided"
	AuditRestored        = "state-restored"
	AuditRestoreRejected = "restore-rejected"
)

// AuditEvent is one entry of the audit trail. Seq is strictly increasing across
// the whole seal. ManifestID is empty for events that belong to the seal itself
// rather than to one manifest, for example a rejected Restore.
type AuditEvent struct {
	Seq        int64
	ManifestID string
	Kind       string
	Detail     string
}

// KeyVersion is one managed key version that a backup manifest may name. Ref is
// the reference string manifests store; it is keyID followed by "@" and the
// version number.
type KeyVersion struct {
	KeyID   string
	Version int
	Ref     string
}

// SealDigest describes the digest computed from a manifest's scope, its entry
// set and its parent chain. Value is a lower-case hexadecimal string. Entries
// is the number of entries that took part in the computation and ParentDigest
// is the chain value contributed by the parent link.
type SealDigest struct {
	Value        string
	Scope        string
	Entries      int
	ParentDigest string
}

// KeyBackupManifest is the readable view of one manifest. Entries is a copy in
// canonical order. Root reports that the manifest declares an explicit empty
// parent chain. Digest is empty until the manifest is sealed and keeps the
// value recorded at seal time afterwards.
type KeyBackupManifest struct {
	ID       string
	Scope    string
	Entries  []string
	ParentID string
	Root     bool
	State    string
	Digest   string
}

// SealStats summarizes the manifests held by one seal.
type SealStats struct {
	Manifests int
	Drafts    int
	Sealed    int
	Voided    int
	Entries   int
	Seals     int
	Verifies  int
	Failures  int
}

type manifestRecord struct {
	id       string
	scope    string
	entries  []string
	parentID string
	root     bool
	state    string
	digest   string
}

// KeyBackupManifestSeal keeps key backup manifests, the managed key versions
// they may reference, and the audit trail of every accepted or rejected state
// change.
type KeyBackupManifestSeal struct {
	mu        sync.Mutex
	nextID    int
	seq       int64
	keys      map[string]KeyVersion
	manifests map[string]*manifestRecord
	order     []string
	audit     []AuditEvent
	seals     int
	verifies  int
	failures  int
	// restoreBlocked is set when a sealed manifest fails verification. Once a
	// seal has observed corruption, a later Restore must not silently replace
	// the live state with another snapshot.
	restoreBlocked bool
}

// NewKeyBackupManifestSeal creates an empty seal.
func NewKeyBackupManifestSeal() *KeyBackupManifestSeal {
	return &KeyBackupManifestSeal{
		keys:      make(map[string]KeyVersion),
		manifests: make(map[string]*manifestRecord),
	}
}

// RegisterKeyVersion records one managed key version so manifests can name it.
// The same key identity registered twice returns the value recorded first.
// A blank key identity or a version that is not positive returns
// ErrInvalidManifest.
func (m *KeyBackupManifestSeal) RegisterKeyVersion(keyID string, version int) (KeyVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(keyID) == "" || version <= 0 {
		return KeyVersion{}, ErrInvalidManifest
	}
	if existing, ok := m.keys[keyID]; ok {
		return existing, nil
	}
	kv := KeyVersion{
		KeyID:   keyID,
		Version: version,
		Ref:     fmt.Sprintf("%s@%d", keyID, version),
	}
	m.keys[keyID] = kv
	return kv, nil
}

// CreateDraft creates a root manifest draft for a scope and returns its
// manifest number. The scope must not be blank. A second call with the same
// scope returns the existing manifest number instead of creating another
// manifest, and leaves the scope already recorded untouched.
func (m *KeyBackupManifestSeal) CreateDraft(scope string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(scope) == "" {
		return "", ErrInvalidManifest
	}
	for _, id := range m.order {
		rec, ok := m.manifests[id]
		if ok && rec.root && rec.scope == scope {
			return id, nil
		}
	}
	id := m.newManifestIDLocked()
	m.manifests[id] = &manifestRecord{
		id:    id,
		scope: scope,
		root:  true,
		state: ManifestDraft,
	}
	m.order = append(m.order, id)
	m.addEventLocked(id, AuditManifestCreated, scope)
	return id, nil
}

// CreateChildDraft creates a draft whose parent chain points at parentID. The
// parent must be a manifest this seal holds, otherwise ErrParentMissing is
// returned; a voided parent returns ErrInvalidManifest. A second call with the
// same scope and the same parent returns the existing manifest number.
func (m *KeyBackupManifestSeal) CreateChildDraft(scope, parentID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(scope) == "" {
		return "", ErrInvalidManifest
	}
	if strings.TrimSpace(parentID) == "" {
		return "", ErrParentMissing
	}
	parent, ok := m.manifests[parentID]
	if !ok {
		return "", ErrParentMissing
	}
	if parent.state == ManifestVoided {
		return "", ErrInvalidManifest
	}
	for _, id := range m.order {
		rec, ok := m.manifests[id]
		if ok && !rec.root && rec.scope == scope && rec.parentID == parentID {
			return id, nil
		}
	}
	id := m.newManifestIDLocked()
	m.manifests[id] = &manifestRecord{
		id:       id,
		scope:    scope,
		parentID: parentID,
		state:    ManifestDraft,
	}
	m.order = append(m.order, id)
	m.addEventLocked(id, AuditManifestCreated, scope)
	return id, nil
}

// Append adds one managed key version reference to a draft manifest. An
// unknown manifest or a voided manifest returns ErrInvalidManifest. A sealed
// manifest returns ErrManifestSealed and records the rejection. A reference
// that names no registered key version returns ErrKeyNotFound and leaves the
// manifest untouched. Appending a reference the manifest already holds is
// accepted without changing the entry set; each call records an event.
func (m *KeyBackupManifestSeal) Append(manifestID, keyRef string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok {
		return ErrInvalidManifest
	}
	switch rec.state {
	case ManifestSealed:
		m.addEventLocked(manifestID, AuditAppendRejected, keyRef)
		return ErrManifestSealed
	case ManifestDraft:
	default:
		m.addEventLocked(manifestID, AuditAppendRejected, keyRef)
		return ErrInvalidManifest
	}
	if !m.keyRefExistsLocked(keyRef) {
		m.addEventLocked(manifestID, AuditAppendRejected, keyRef)
		return ErrKeyNotFound
	}
	if containsString(rec.entries, keyRef) {
		m.addEventLocked(manifestID, AuditEntryDuplicate, keyRef)
		return nil
	}
	rec.entries = append(rec.entries, keyRef)
	sort.Strings(rec.entries)
	m.addEventLocked(manifestID, AuditEntryAppended, keyRef)
	return nil
}

// ReplaceEntry rewrites one entry of a draft manifest. A missing oldRef returns
// ErrEntryNotFound, an unregistered newRef returns ErrKeyNotFound, and both
// leave the manifest untouched. A sealed manifest returns ErrManifestSealed and
// records the rejection; a voided manifest returns ErrInvalidManifest. When
// newRef is already present the duplicate collapses into one entry.
func (m *KeyBackupManifestSeal) ReplaceEntry(manifestID, oldRef, newRef string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok {
		return ErrInvalidManifest
	}
	switch rec.state {
	case ManifestSealed:
		m.addEventLocked(manifestID, AuditRewriteRejected, oldRef+" -> "+newRef)
		return ErrManifestSealed
	case ManifestDraft:
	default:
		m.addEventLocked(manifestID, AuditRewriteRejected, oldRef+" -> "+newRef)
		return ErrInvalidManifest
	}
	if !containsString(rec.entries, oldRef) {
		return ErrEntryNotFound
	}
	if !m.keyRefExistsLocked(newRef) {
		return ErrKeyNotFound
	}
	for i, ref := range rec.entries {
		if ref == oldRef {
			rec.entries = append(rec.entries[:i], rec.entries[i+1:]...)
			break
		}
	}
	if !containsString(rec.entries, newRef) {
		rec.entries = append(rec.entries, newRef)
	}
	sort.Strings(rec.entries)
	m.addEventLocked(manifestID, AuditEntryReplaced, oldRef+" -> "+newRef)
	return nil
}

// SetScope changes the scope of a draft manifest. A blank scope returns
// ErrInvalidManifest. On a sealed manifest the recorded scope is accepted
// unchanged, any other value returns ErrScopeMismatch and records the
// rejection. A voided manifest returns ErrInvalidManifest.
func (m *KeyBackupManifestSeal) SetScope(manifestID, scope string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok {
		return ErrInvalidManifest
	}
	if strings.TrimSpace(scope) == "" {
		return ErrInvalidManifest
	}
	switch rec.state {
	case ManifestDraft:
		if rec.scope != scope {
			rec.scope = scope
			m.addEventLocked(manifestID, AuditScopeChanged, scope)
		}
		return nil
	case ManifestSealed:
		if rec.scope == scope {
			return nil
		}
		m.addEventLocked(manifestID, AuditRewriteRejected, scope)
		return ErrScopeMismatch
	default:
		m.addEventLocked(manifestID, AuditRewriteRejected, scope)
		return ErrInvalidManifest
	}
}

// Seal freezes a draft: it computes the digest over the scope, the entry set
// and the parent chain, records it, moves the manifest to sealed and returns
// the digest value. The transition is atomic: if it fails, the manifest stays a
// draft and holds no digest. Only one seal of a manifest can succeed; a seal
// that reaches an already sealed manifest returns ErrSealConflict. A manifest
// whose parent link names no manifest returns ErrParentMissing and a manifest
// with a voided parent returns ErrInvalidManifest.
func (m *KeyBackupManifestSeal) Seal(manifestID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok {
		return "", ErrInvalidManifest
	}
	switch rec.state {
	case ManifestDraft:
	case ManifestSealing, ManifestSealed:
		m.addEventLocked(manifestID, AuditSealConflict, "")
		return "", ErrSealConflict
	default:
		return "", ErrInvalidManifest
	}
	if strings.TrimSpace(rec.scope) == "" {
		return "", ErrInvalidManifest
	}
	if !rec.root {
		if strings.TrimSpace(rec.parentID) == "" {
			return "", ErrParentMissing
		}
		parent, ok := m.manifests[rec.parentID]
		if !ok {
			return "", ErrParentMissing
		}
		if parent.state == ManifestVoided {
			return "", ErrInvalidManifest
		}
	}

	// The state is not visible outside the lock. Marking it sealing here keeps
	// the draft/sealed transition explicit while still making it atomic.
	rec.state = ManifestSealing
	digest, err := m.computeDigestLocked(rec, make(map[string]bool))
	if err != nil {
		rec.state = ManifestDraft
		rec.digest = ""
		return "", err
	}
	rec.digest = digest.Value
	rec.state = ManifestSealed
	m.seals++
	m.addEventLocked(manifestID, AuditSealed, digest.Value)
	return digest.Value, nil
}

// Verify recomputes the digest of a sealed manifest from its current scope,
// entry set and parent chain and compares it with the value recorded at seal
// time; it never trusts the recorded value as the answer. A mismatch returns
// ErrManifestDigestMismatch and records a failed verification. A manifest that
// is not sealed returns ErrInvalidManifest.
func (m *KeyBackupManifestSeal) Verify(manifestID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok {
		return ErrInvalidManifest
	}
	if rec.state != ManifestSealed {
		return ErrInvalidManifest
	}

	m.verifies++
	digest, err := m.computeDigestLocked(rec, make(map[string]bool))
	if err == nil && digest.Value == rec.digest {
		m.addEventLocked(manifestID, AuditVerified, rec.digest)
		return nil
	}
	m.failures++
	m.restoreBlocked = true
	detail := "digest mismatch"
	if err != nil {
		detail = err.Error()
	}
	m.addEventLocked(manifestID, AuditVerifyFailed, detail)
	return fmt.Errorf("%w: %s", ErrManifestDigestMismatch, detail)
}

// Void moves a sealed manifest to voided and records the change. Only a sealed
// manifest can be voided; a draft or an already voided manifest returns
// ErrInvalidManifest and stays as it was.
func (m *KeyBackupManifestSeal) Void(manifestID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok || rec.state != ManifestSealed {
		return ErrInvalidManifest
	}
	rec.state = ManifestVoided
	m.addEventLocked(manifestID, AuditVoided, "")
	return nil
}

// Parent reports the parent manifest of a manifest. A root manifest answers
// with an empty string and no error, which is its explicit empty parent chain.
// A child whose parent link names no manifest answers with ErrParentMissing. An
// unknown manifest answers with ErrInvalidManifest.
func (m *KeyBackupManifestSeal) Parent(manifestID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok {
		return "", ErrInvalidManifest
	}
	if rec.root {
		return "", nil
	}
	if strings.TrimSpace(rec.parentID) == "" {
		return "", ErrParentMissing
	}
	if _, ok := m.manifests[rec.parentID]; !ok {
		return "", ErrParentMissing
	}
	return rec.parentID, nil
}

// ListEntries returns a copy of the entry set of a manifest in canonical order.
// An unknown manifest returns ErrInvalidManifest.
func (m *KeyBackupManifestSeal) ListEntries(manifestID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok {
		return nil, ErrInvalidManifest
	}
	return sortedCopy(rec.entries), nil
}

// Manifest returns a copy of the readable record of one manifest.
func (m *KeyBackupManifestSeal) Manifest(manifestID string) (KeyBackupManifest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok {
		return KeyBackupManifest{}, ErrInvalidManifest
	}
	return KeyBackupManifest{
		ID:       rec.id,
		Scope:    rec.scope,
		Entries:  sortedCopy(rec.entries),
		ParentID: rec.parentID,
		Root:     rec.root,
		State:    rec.state,
		Digest:   rec.digest,
	}, nil
}

// DigestOf recomputes the digest of a manifest from its current scope, entry
// set and parent chain without comparing it with the recorded value.
func (m *KeyBackupManifestSeal) DigestOf(manifestID string) (SealDigest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	rec, ok := m.manifests[manifestID]
	if !ok {
		return SealDigest{}, ErrInvalidManifest
	}
	return m.computeDigestLocked(rec, make(map[string]bool))
}

// AuditEvents returns the audit events recorded for one manifest, in order. An
// empty manifest number returns the events that belong to the seal itself.
func (m *KeyBackupManifestSeal) AuditEvents(manifestID string) []AuditEvent {
	m.mu.Lock()
	defer m.mu.Unlock()

	events := make([]AuditEvent, 0)
	for _, event := range m.audit {
		if event.ManifestID == manifestID {
			events = append(events, event)
		}
	}
	return events
}

// Snapshot serializes the key versions, manifests, counters and audit sequence
// as readable JSON. Each manifest carries its state, scope, entry references,
// parent link, root marker and recorded digest verbatim.
func (m *KeyBackupManifestSeal) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	snapshot := sealSnapshot{
		Version:        1,
		NextID:         m.nextID,
		Seq:            m.seq,
		Seals:          m.seals,
		Verifies:       m.verifies,
		Failures:       m.failures,
		RestoreBlocked: m.restoreBlocked,
		Keys:           make([]KeyVersion, 0, len(m.keys)),
	}
	for _, kv := range m.keys {
		snapshot.Keys = append(snapshot.Keys, kv)
	}
	sort.Slice(snapshot.Keys, func(i, j int) bool {
		return snapshot.Keys[i].KeyID < snapshot.Keys[j].KeyID
	})

	snapshot.Manifests = make([]snapshotManifest, 0, len(m.manifests))
	for _, id := range m.order {
		rec, ok := m.manifests[id]
		if !ok {
			continue
		}
		snapshot.Manifests = append(snapshot.Manifests, snapshotManifest{
			ID:       rec.id,
			Scope:    rec.scope,
			Entries:  sortedCopy(rec.entries),
			ParentID: rec.parentID,
			Root:     rec.root,
			State:    rec.state,
			Digest:   rec.digest,
		})
	}
	return json.MarshalIndent(snapshot, "", "  ")
}

// Restore replaces the seal state with snapshot content. Restore cross-checks
// every record before installing anything: known states, one record per
// manifest number, a sealed or voided manifest must carry a valid digest, a
// draft must not, every entry must name a key version present in the snapshot,
// a root marker must not carry a parent, a non-root record must carry a parent
// present in the snapshot, and parent links must not form a cycle. Restore does
// not recompute seal digests; digest integrity is decided by Verify. Any failed
// cross-check returns ErrInvalidManifest, records the rejection and leaves the
// manifests already held untouched.
func (m *KeyBackupManifestSeal) Restore(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	reject := func(detail string) error {
		m.addEventLocked("", AuditRestoreRejected, detail)
		return fmt.Errorf("%w: %s", ErrInvalidManifest, detail)
	}
	if m.restoreBlocked {
		return reject("restore blocked after a failed verification")
	}
	if len(data) == 0 {
		return reject("empty snapshot")
	}

	var snapshot sealSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return reject("invalid snapshot encoding")
	}
	if snapshot.Version != 1 {
		return reject("unsupported snapshot version")
	}
	if snapshot.NextID < 0 {
		return reject("invalid snapshot sequence")
	}
	if snapshot.Seq < 0 || snapshot.Seals < 0 || snapshot.Verifies < 0 || snapshot.Failures < 0 {
		return reject("invalid snapshot counters")
	}
	if snapshot.RestoreBlocked {
		return reject("snapshot records a failed verification")
	}

	keys := make(map[string]KeyVersion, len(snapshot.Keys))
	refs := make(map[string]KeyVersion, len(snapshot.Keys))
	for _, kv := range snapshot.Keys {
		if strings.TrimSpace(kv.KeyID) == "" || kv.Version <= 0 || strings.TrimSpace(kv.Ref) == "" {
			return reject("invalid key version")
		}
		if _, exists := keys[kv.KeyID]; exists {
			return reject("duplicate key version identity")
		}
		if _, exists := refs[kv.Ref]; exists {
			return reject("duplicate key version reference")
		}
		keys[kv.KeyID] = kv
		refs[kv.Ref] = kv
	}

	manifests := make(map[string]*manifestRecord, len(snapshot.Manifests))
	order := make([]string, 0, len(snapshot.Manifests))
	for _, item := range snapshot.Manifests {
		if item.ID == "" {
			return reject("blank manifest identity")
		}
		if _, exists := manifests[item.ID]; exists {
			return reject("duplicate manifest identity")
		}
		if strings.TrimSpace(item.Scope) == "" {
			return reject("blank manifest scope")
		}
		state := item.State
		if state != ManifestDraft && state != ManifestSealed && state != ManifestVoided {
			return reject("invalid manifest state")
		}
		switch state {
		case ManifestDraft:
			if item.Digest != "" {
				return reject("draft carries a digest")
			}
		case ManifestSealed, ManifestVoided:
			if !validDigest(item.Digest) {
				return reject("invalid manifest digest")
			}
		}
		if item.Root {
			if item.ParentID != "" {
				return reject("root manifest carries a parent")
			}
		} else {
			if strings.TrimSpace(item.ParentID) == "" {
				return reject("non-root manifest lacks a parent")
			}
		}

		entries := make([]string, 0, len(item.Entries))
		seen := make(map[string]bool, len(item.Entries))
		for _, entry := range item.Entries {
			if seen[entry] {
				return reject("duplicate manifest entry")
			}
			if _, ok := refs[entry]; !ok {
				return reject("manifest entry names an unknown key version")
			}
			seen[entry] = true
			entries = append(entries, entry)
		}
		sort.Strings(entries)

		manifests[item.ID] = &manifestRecord{
			id:       item.ID,
			scope:    item.Scope,
			entries:  entries,
			parentID: item.ParentID,
			root:     item.Root,
			state:    state,
			digest:   item.Digest,
		}
		order = append(order, item.ID)
	}

	for _, id := range order {
		rec := manifests[id]
		if rec.root {
			continue
		}
		if _, ok := manifests[rec.parentID]; !ok {
			return reject("manifest parent is missing")
		}
	}
	if hasParentCycle(manifests) {
		return reject("manifest parent cycle")
	}

	m.keys = keys
	m.manifests = manifests
	m.order = order
	m.audit = nil
	m.seq = snapshot.Seq
	m.seals = snapshot.Seals
	m.verifies = snapshot.Verifies
	m.failures = snapshot.Failures
	m.restoreBlocked = false
	m.nextID = snapshot.NextID
	m.ensureNextIDLocked()
	m.addEventLocked("", AuditRestored, "snapshot restored")
	return nil
}

// Stats summarizes manifests, entries and verification counters.
func (m *KeyBackupManifestSeal) Stats() SealStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := SealStats{
		Manifests: len(m.manifests),
		Seals:     m.seals,
		Verifies:  m.verifies,
		Failures:  m.failures,
	}
	for _, rec := range m.manifests {
		switch rec.state {
		case ManifestDraft:
			stats.Drafts++
		case ManifestSealed:
			stats.Sealed++
		case ManifestVoided:
			stats.Voided++
		}
		stats.Entries += len(rec.entries)
	}
	return stats
}

type sealSnapshot struct {
	Version   int                `json:"version"`
	NextID    int                `json:"nextId"`
	Seq       int64              `json:"seq"`
	Keys      []KeyVersion       `json:"keys"`
	Manifests []snapshotManifest `json:"manifests"`
	Seals     int                `json:"seals"`
	Verifies  int                `json:"verifies"`
	Failures  int                `json:"failures"`
	// RestoreBlocked is persisted so a snapshot taken after a verification
	// failure cannot be used to launder the corrupted state into a fresh seal.
	RestoreBlocked bool `json:"restoreBlocked"`
}

type snapshotManifest struct {
	ID       string   `json:"id"`
	Scope    string   `json:"scope"`
	Entries  []string `json:"entries"`
	ParentID string   `json:"parentId"`
	Root     bool     `json:"root"`
	State    string   `json:"state"`
	Digest   string   `json:"digest"`
}

func (m *KeyBackupManifestSeal) newManifestIDLocked() string {
	m.ensureNextIDLocked()
	for {
		m.nextID++
		id := fmt.Sprintf("kbm-%d", m.nextID)
		if _, exists := m.manifests[id]; !exists {
			return id
		}
	}
}

func (m *KeyBackupManifestSeal) ensureNextIDLocked() {
	if m.nextID < 0 {
		m.nextID = 0
	}
	for id := range m.manifests {
		var suffix int
		if _, err := fmt.Sscanf(id, "kbm-%d", &suffix); err == nil && suffix > m.nextID {
			m.nextID = suffix
		}
	}
}

func (m *KeyBackupManifestSeal) keyRefExistsLocked(keyRef string) bool {
	if keyRef == "" {
		return false
	}
	for _, kv := range m.keys {
		if kv.Ref == keyRef {
			return true
		}
	}
	return false
}

func (m *KeyBackupManifestSeal) addEventLocked(manifestID, kind, detail string) {
	m.seq++
	m.audit = append(m.audit, AuditEvent{
		Seq:        m.seq,
		ManifestID: manifestID,
		Kind:       kind,
		Detail:     detail,
	})
}

func (m *KeyBackupManifestSeal) computeDigestLocked(rec *manifestRecord, visiting map[string]bool) (SealDigest, error) {
	if visiting[rec.id] {
		return SealDigest{}, ErrInvalidManifest
	}
	visiting[rec.id] = true
	defer delete(visiting, rec.id)

	entries := sortedCopy(rec.entries)
	parentDigest, err := m.parentChainDigestLocked(rec, visiting)
	if err != nil {
		return SealDigest{}, err
	}

	h := sha256.New()
	writeDigestField(h, "manifest-digest-v1")
	writeDigestField(h, rec.scope)
	writeDigestField(h, fmt.Sprintf("%d", len(entries)))
	for _, entry := range entries {
		writeDigestField(h, entry)
	}
	writeDigestField(h, parentDigest)
	value := fmt.Sprintf("%x", h.Sum(nil))
	return SealDigest{
		Value:        value,
		Scope:        rec.scope,
		Entries:      len(entries),
		ParentDigest: parentDigest,
	}, nil
}

func (m *KeyBackupManifestSeal) parentChainDigestLocked(rec *manifestRecord, visiting map[string]bool) (string, error) {
	if rec.root {
		return digestFields("explicit-root-v1"), nil
	}
	if strings.TrimSpace(rec.parentID) == "" {
		return "", ErrParentMissing
	}
	parent, ok := m.manifests[rec.parentID]
	if !ok {
		return "", ErrParentMissing
	}
	parentDigest, err := m.computeDigestLocked(parent, visiting)
	if err != nil {
		return "", err
	}
	return digestFields("parent-chain-v1", rec.parentID, parentDigest.Value), nil
}

func digestFields(fields ...string) string {
	h := sha256.New()
	for _, field := range fields {
		writeDigestField(h, field)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func writeDigestField(h hash.Hash, value string) {
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(value)))
	h.Write(size[:])
	h.Write([]byte(value))
}

func sortedCopy(values []string) []string {
	cp := append([]string(nil), values...)
	sort.Strings(cp)
	return cp
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, c := range value {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func hasParentCycle(manifests map[string]*manifestRecord) bool {
	const (
		unvisited = iota
		visiting
		visited
	)
	marks := make(map[string]int, len(manifests))
	var walk func(string) bool
	walk = func(id string) bool {
		switch marks[id] {
		case visiting:
			return true
		case visited:
			return false
		}
		rec, ok := manifests[id]
		if !ok {
			return false
		}
		marks[id] = visiting
		if !rec.root {
			if walk(rec.parentID) {
				return true
			}
		}
		marks[id] = visited
		return false
	}
	for id := range manifests {
		if walk(id) {
			return true
		}
	}
	return false
}
