package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

var (
	// ErrRootMissing reports a manifest whose parent link is empty while the
	// manifest itself was never registered as an explicit root. An empty
	// parent link alone does not make a manifest a root.
	ErrRootMissing = errors.New("manifest has no parent and is not marked as a root")
	// ErrInvalidManifest reports a blank or unknown manifest number, a blank
	// key, version or tenant field, an unsealed manifest taking part in a
	// restore, or a snapshot whose structure cannot be loaded.
	ErrInvalidManifest = errors.New("invalid key backup manifest")
	// ErrChainBroken reports a parent link that points at a manifest the
	// guard does not hold, at any level of the chain.
	ErrChainBroken = errors.New("backup chain has a missing level")
	// ErrManifestConflict reports one manifest number recorded twice with
	// different content, or manifest entries that disagree on the tenant of
	// the chain.
	ErrManifestConflict = errors.New("backup manifest conflicts with the recorded content")
	// ErrChainCycle reports a parent chain that walks back into a manifest it
	// already visited. Resolution must stop instead of looping.
	ErrChainCycle = errors.New("backup chain revisits a manifest")
	// ErrManifestDigestMismatch reports a stored manifest digest or a parent
	// digest link that no longer matches the content it covers.
	ErrManifestDigestMismatch = errors.New("manifest digest does not match the linked content")
	// ErrVersionConflict reports one key version whose content digest differs
	// between two manifests of the same chain.
	ErrVersionConflict = errors.New("key version digest conflicts along the chain")
	// ErrKeyNotFound reports a key version that a restored chain does not
	// carry.
	ErrKeyNotFound = errors.New("key version not found in the chain")
)

// Audit event kinds written by the guard. The audit trail is append only and
// keeps the order in which the refusals happened.
const (
	AuditChainBroken      = "chain_broken"
	AuditChainCycle       = "chain_cycle"
	AuditVersionConflict  = "version_conflict"
	AuditDigestMismatch   = "digest_mismatch"
	AuditManifestConflict = "manifest_conflict"
)

// Entry is one managed key version covered by a backup manifest.
type Entry struct {
	KeyID   string
	Version string
	Digest  string
	Tenant  string
}

// ManifestView is the recorded state of one manifest: its number, the parent
// it hangs from, the root marker, the seal marker, its own digest and the
// parent digest it links to, plus the single tenant the manifest covers.
type ManifestView struct {
	ID           string
	Parent       string
	Root         bool
	Sealed       bool
	Digest       string
	ParentDigest string
	Tenant       string
}

// Snapshot is the complete manifest set of one guard: the manifest views, the
// numbers of the explicitly registered roots and the entries of every
// manifest keyed by manifest number.
type Snapshot struct {
	Manifests []ManifestView
	Roots     []string
	Entries   map[string][]Entry
}

// AuditEvent records one refused chain operation with the manifest the
// operation was aimed at and a human readable reason.
type AuditEvent struct {
	Kind     string
	Manifest string
	Reason   string
}

// Stats summarizes the manifests held by one guard. Depth is the length of the
// longest chain, one for a lone root and zero for an empty guard. Conflicts
// counts refused conflict operations, it is not part of a snapshot.
type Stats struct {
	Manifests int
	Roots     int
	Depth     int
	Conflicts int
}

// manifestRecord is the internal stored form of one manifest.
type manifestRecord struct {
	view    ManifestView
	entries []Entry
}

// versionKey identifies one managed key version by its key id and version.
type versionKey struct {
	keyID   string
	version string
}

// manifestDigestPayload is the deterministic content covered by a manifest
// digest. Struct fields and slice order make the JSON encoding stable.
type manifestDigestPayload struct {
	ID      string  `json:"id"`
	Parent  string  `json:"parent"`
	Tenant  string  `json:"tenant"`
	Entries []Entry `json:"entries"`
}

// KeyBackupChainGuard owns the key backup manifests of one incremental backup
// chain set. It registers explicit roots, hangs incremental manifests from
// their parents, seals manifests, resolves a chain from a leaf back to its
// explicit root and restores the merged key versions of a sealed chain.
//
// All exported operations are safe for concurrent use: a single mutex guards
// the whole manifest set, so resolution, restore, snapshot and state
// replacement are serialized and each multi-step operation either commits a
// complete result or fails closed without exposing a partial state.
type KeyBackupChainGuard struct {
	mu        sync.Mutex
	order     []string
	manifests map[string]*manifestRecord
	audit     []AuditEvent
	conflicts int
}

// NewKeyBackupChainGuard creates an empty guard.
func NewKeyBackupChainGuard() *KeyBackupChainGuard {
	return &KeyBackupChainGuard{
		order:     make([]string, 0),
		manifests: make(map[string]*manifestRecord),
		audit:     make([]AuditEvent, 0),
	}
}

// computeManifestDigest returns the stable SHA-256 digest covering a
// manifest's identity, parent link, tenant and full ordered entry set.
func computeManifestDigest(id, parent, tenant string, entries []Entry) string {
	if entries == nil {
		entries = []Entry{}
	}
	payload, err := json.Marshal(manifestDigestPayload{
		ID:      id,
		Parent:  parent,
		Tenant:  tenant,
		Entries: entries,
	})
	if err != nil {
		// The payload only contains strings and plain structs/slices, so
		// encoding cannot fail.
		panic(fmt.Sprintf("task: failed to encode manifest digest input: %v", err))
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// entriesEqual reports whether two entry lists carry identical content in
// the same order. Entry is a struct of strings and is directly comparable.
func entriesEqual(a, b []Entry) bool {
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

// appendAuditLocked appends one audit event. The caller must hold g.mu.
func (g *KeyBackupChainGuard) appendAuditLocked(kind, manifest, reason string) {
	g.audit = append(g.audit, AuditEvent{Kind: kind, Manifest: manifest, Reason: reason})
}

// chainTenantLocked returns the tenant carried by the nearest manifest on the
// parent chain starting at start (inclusive). A root-only manifest carries an
// empty tenant because AddRoot records no entries. Chain shape defects make
// the walk stop and return the tenant found so far. The caller must hold g.mu.
func (g *KeyBackupChainGuard) chainTenantLocked(start string) string {
	visited := make(map[string]struct{})
	current := start
	for {
		record, ok := g.manifests[current]
		if !ok {
			return ""
		}
		if _, seen := visited[current]; seen {
			return ""
		}
		visited[current] = struct{}{}
		if record.view.Tenant != "" {
			return record.view.Tenant
		}
		if record.view.Root || record.view.Parent == "" {
			return ""
		}
		current = record.view.Parent
	}
}

// chainDepthLocked counts the levels from start back to the explicit root,
// stopping at a missing link or a revisit. The caller must hold g.mu.
func (g *KeyBackupChainGuard) chainDepthLocked(start string) int {
	visited := make(map[string]struct{})
	current := start
	depth := 0
	for {
		record, ok := g.manifests[current]
		if !ok {
			return depth
		}
		if _, seen := visited[current]; seen {
			return depth
		}
		visited[current] = struct{}{}
		depth++
		if record.view.Root || record.view.Parent == "" {
			return depth
		}
		current = record.view.Parent
	}
}

// AddRoot registers manifestID as an explicit root: its parent link stays
// empty and its root marker is set. Registering the same root again is
// idempotent. A blank number is refused; a number already recorded as a
// non-root manifest is a conflict.
func (g *KeyBackupChainGuard) AddRoot(manifestID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if manifestID == "" {
		return ErrInvalidManifest
	}
	if existing, ok := g.manifests[manifestID]; ok {
		if existing.view.Root {
			return nil
		}
		g.conflicts++
		g.appendAuditLocked(AuditManifestConflict, manifestID,
			fmt.Sprintf("manifest %q is already registered as an incremental manifest", manifestID))
		return ErrManifestConflict
	}

	g.manifests[manifestID] = &manifestRecord{
		view: ManifestView{
			ID:     manifestID,
			Root:   true,
			Digest: computeManifestDigest(manifestID, "", "", nil),
		},
		entries: []Entry{},
	}
	g.order = append(g.order, manifestID)
	return nil
}

// AddIncremental records manifestID as an incremental manifest whose parent is
// parentID and whose entries are given. A blank manifest or parent number is
// refused, an unknown parent is a broken chain, and entries of one manifest
// must share one tenant that also matches the tenant already carried by the
// parent chain. Recording the same manifest number with identical content is
// idempotent; different content is a conflict.
func (g *KeyBackupChainGuard) AddIncremental(manifestID, parentID string, entries []Entry) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if manifestID == "" || parentID == "" {
		return ErrInvalidManifest
	}

	// Copy the caller's entries and validate every field that the contract
	// treats as mandatory. The intra-manifest tenant must be uniform.
	copied := make([]Entry, 0, len(entries))
	tenant := ""
	for _, entry := range entries {
		if entry.KeyID == "" || entry.Version == "" || entry.Tenant == "" {
			return ErrInvalidManifest
		}
		if tenant == "" {
			tenant = entry.Tenant
		} else if tenant != entry.Tenant {
			g.conflicts++
			g.appendAuditLocked(AuditManifestConflict, manifestID,
				fmt.Sprintf("manifest %q mixes tenants %q and %q in one entry set",
					manifestID, tenant, entry.Tenant))
			return ErrManifestConflict
		}
		copied = append(copied, entry)
	}

	// A repeat of an already recorded number is judged against the recorded
	// registration (parent link plus ordered entries); identical content is
	// idempotent and never mutates the sealed or unsealed record.
	if existing, ok := g.manifests[manifestID]; ok {
		if existing.view.Root || existing.view.Parent != parentID || !entriesEqual(existing.entries, copied) {
			g.conflicts++
			g.appendAuditLocked(AuditManifestConflict, manifestID,
				fmt.Sprintf("manifest %q is already recorded with different content", manifestID))
			return ErrManifestConflict
		}
		return nil
	}

	parent, ok := g.manifests[parentID]
	if !ok {
		g.appendAuditLocked(AuditChainBroken, manifestID,
			fmt.Sprintf("incremental manifest %q links to unknown parent %q", manifestID, parentID))
		return ErrChainBroken
	}

	if chainTenant := g.chainTenantLocked(parentID); chainTenant != "" && chainTenant != tenant {
		g.conflicts++
		g.appendAuditLocked(AuditManifestConflict, manifestID,
			fmt.Sprintf("manifest %q carries tenant %q but its parent chain carries tenant %q",
				manifestID, tenant, chainTenant))
		return ErrManifestConflict
	}

	g.manifests[manifestID] = &manifestRecord{
		view: ManifestView{
			ID:           manifestID,
			Parent:       parentID,
			Digest:       computeManifestDigest(manifestID, parentID, tenant, copied),
			ParentDigest: parent.view.Digest,
			Tenant:       tenant,
		},
		entries: copied,
	}
	g.order = append(g.order, manifestID)
	return nil
}

// Seal freezes a manifest. Sealing an already sealed manifest is idempotent,
// sealing an unknown or blank number is refused. A manifest that is not sealed
// may not take part in a restore.
func (g *KeyBackupChainGuard) Seal(manifestID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if manifestID == "" {
		return ErrInvalidManifest
	}
	record, ok := g.manifests[manifestID]
	if !ok {
		return ErrInvalidManifest
	}
	record.view.Sealed = true
	return nil
}

// resolveChainLocked walks leafID up the parent links to the explicit root and
// returns the manifest numbers in root to leaf order. A blank or unknown leaf
// is ErrInvalidManifest; a missing level is ErrChainBroken; a revisit is
// ErrChainCycle; an empty parent link without a root marker is ErrRootMissing.
// Broken and cycle refusals are appended to the audit trail, attributed to the
// leaf the resolution started from. The caller must hold g.mu.
func (g *KeyBackupChainGuard) resolveChainLocked(leafID string) ([]string, error) {
	if leafID == "" {
		return nil, ErrInvalidManifest
	}
	if _, ok := g.manifests[leafID]; !ok {
		return nil, ErrInvalidManifest
	}

	leafToRoot := make([]string, 0)
	visited := make(map[string]struct{})
	current := leafID
	for {
		record, ok := g.manifests[current]
		if !ok {
			g.appendAuditLocked(AuditChainBroken, leafID,
				fmt.Sprintf("chain from leaf %q points at a manifest %q the guard does not hold",
					leafID, current))
			return nil, ErrChainBroken
		}
		if _, seen := visited[current]; seen {
			g.appendAuditLocked(AuditChainCycle, leafID,
				fmt.Sprintf("parent chain from leaf %q revisits manifest %q; resolution stopped",
					leafID, current))
			return nil, ErrChainCycle
		}
		visited[current] = struct{}{}
		leafToRoot = append(leafToRoot, current)

		if record.view.Root {
			break
		}
		if record.view.Parent == "" {
			g.appendAuditLocked(AuditChainBroken, leafID,
				fmt.Sprintf("manifest %q has an empty parent link but is not registered as an explicit root",
					current))
			return nil, ErrRootMissing
		}
		current = record.view.Parent
	}

	// Reverse the leaf-to-root walk into the required root-to-leaf order.
	chain := make([]string, len(leafToRoot))
	for i, id := range leafToRoot {
		chain[len(chain)-1-i] = id
	}
	return chain, nil
}

// ResolveChain walks from leafID up the parent links to the explicit root and
// returns the manifest numbers in root to leaf order. A missing level is a
// broken chain, a revisit is a cycle, and a manifest whose parent link is
// empty without a root marker is a missing root. Resolution checks neither
// sealing nor digests.
func (g *KeyBackupChainGuard) ResolveChain(leafID string) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.resolveChainLocked(leafID)
}

// verifyChainLocked checks every level of a root-to-leaf chain: the stored
// digest must cover the manifest content and, for every non-root level, the
// parent digest link must equal the digest of the parent level. The first
// mismatch is audited against the failing level and reported as
// ErrManifestDigestMismatch. The caller must hold g.mu.
func (g *KeyBackupChainGuard) verifyChainLocked(chain []string) error {
	for index, id := range chain {
		record := g.manifests[id]
		expectedDigest := computeManifestDigest(
			record.view.ID, record.view.Parent, record.view.Tenant, record.entries)
		if record.view.Digest != expectedDigest {
			g.appendAuditLocked(AuditDigestMismatch, id,
				fmt.Sprintf("stored digest of manifest %q does not match its recorded content", id))
			return ErrManifestDigestMismatch
		}
		if index > 0 {
			parentID := chain[index-1]
			parent := g.manifests[parentID]
			if record.view.ParentDigest != parent.view.Digest {
				g.appendAuditLocked(AuditDigestMismatch, id,
					fmt.Sprintf("parent digest link of manifest %q does not match the digest of parent %q",
						id, parentID))
				return ErrManifestDigestMismatch
			}
		}
	}
	return nil
}

// mergeChainLocked merges the sealed, verified root-to-leaf chain entries in
// chain order. The first occurrence of a (KeyID, Version) wins and establishes
// the deterministic output order; a repeated version with an identical digest
// is idempotent and adds nothing, while a different digest fails the whole
// restore with ErrVersionConflict. Entries of one chain must share one
// tenant; a disagreement is ErrManifestConflict. The caller must hold g.mu.
func (g *KeyBackupChainGuard) mergeChainLocked(chain []string, leafID string) ([]Entry, error) {
	merged := make([]Entry, 0)
	positions := make(map[versionKey]int)
	chainTenant := ""

	for _, id := range chain {
		record := g.manifests[id]
		for _, entry := range record.entries {
			if entry.Tenant != "" {
				if chainTenant == "" {
					chainTenant = entry.Tenant
				} else if chainTenant != entry.Tenant {
					g.conflicts++
					g.appendAuditLocked(AuditManifestConflict, leafID,
						fmt.Sprintf("manifest %q carries tenant %q but chain tenant is %q",
							id, entry.Tenant, chainTenant))
					return nil, ErrManifestConflict
				}
			}

			key := versionKey{keyID: entry.KeyID, version: entry.Version}
			if position, seen := positions[key]; seen {
				if merged[position].Digest != entry.Digest {
					g.conflicts++
					g.appendAuditLocked(AuditVersionConflict, leafID,
						fmt.Sprintf("key %q version %q has conflicting digests %q (first seen) and %q (manifest %q)",
							entry.KeyID, entry.Version, merged[position].Digest, entry.Digest, id))
					return nil, ErrVersionConflict
				}
				continue
			}

			positions[key] = len(merged)
			merged = append(merged, entry)
		}
	}

	result := make([]Entry, len(merged))
	copy(result, merged)
	return result, nil
}

// Restore resolves the chain of leafID, requires every level to be sealed,
// verifies the digest of every level and merges the entries in root to leaf
// order. Entries of the merged result keep the order in which the chain first
// carries them. A key version that appears twice with different content
// digests fails the whole restore. Repeated restores of the same leaf return
// the same result and do not change the conflict count.
func (g *KeyBackupChainGuard) Restore(leafID string) ([]Entry, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	// Chain shape is resolved first so a broken or cyclic chain is reported
	// even when the levels were never sealed.
	chain, err := g.resolveChainLocked(leafID)
	if err != nil {
		return nil, err
	}

	for _, id := range chain {
		if !g.manifests[id].view.Sealed {
			return nil, ErrInvalidManifest
		}
	}

	if err := g.verifyChainLocked(chain); err != nil {
		return nil, err
	}
	return g.mergeChainLocked(chain, leafID)
}

// VerifyLink resolves the chain ending at manifestID and checks, for every
// level, that the stored digest covers the manifest content and that the
// parent digest link matches the parent level. An unknown number is refused.
func (g *KeyBackupChainGuard) VerifyLink(manifestID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	chain, err := g.resolveChainLocked(manifestID)
	if err != nil {
		return err
	}
	return g.verifyChainLocked(chain)
}

// Snapshot copies the manifest set of the guard. The returned value does not
// alias the internals of the guard.
func (g *KeyBackupChainGuard) Snapshot() (Snapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := Snapshot{
		Manifests: make([]ManifestView, 0, len(g.order)),
		Roots:     make([]string, 0),
		Entries:   make(map[string][]Entry, len(g.manifests)),
	}
	for _, id := range g.order {
		record := g.manifests[id]
		snapshot.Manifests = append(snapshot.Manifests, record.view)
		if record.view.Root {
			snapshot.Roots = append(snapshot.Roots, id)
		}
		entries := make([]Entry, len(record.entries))
		copy(entries, record.entries)
		snapshot.Entries[id] = entries
	}
	return snapshot, nil
}

// RestoreState replaces the manifest set of the guard with the snapshot. Only
// the structure is checked here: blank or duplicate manifest numbers, root
// numbers that are unknown or not marked as roots, entry sets for unknown
// manifests and blank key, version or tenant fields are refused and leave the
// current state untouched. Chain shape (missing levels, cycles, parentless
// non-roots) and digest agreement are checked when a chain is resolved,
// verified or restored. The swap is atomic: the candidate set is fully built
// and validated before the live maps are replaced.
func (g *KeyBackupChainGuard) RestoreState(snapshot Snapshot) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	candidateManifests := make(map[string]*manifestRecord, len(snapshot.Manifests))
	candidateOrder := make([]string, 0, len(snapshot.Manifests))

	for _, view := range snapshot.Manifests {
		if view.ID == "" {
			return ErrInvalidManifest
		}
		if _, duplicate := candidateManifests[view.ID]; duplicate {
			return ErrInvalidManifest
		}
		entries := make([]Entry, 0, len(snapshot.Entries[view.ID]))
		for _, entry := range snapshot.Entries[view.ID] {
			if entry.KeyID == "" || entry.Version == "" || entry.Tenant == "" {
				return ErrInvalidManifest
			}
			entries = append(entries, entry)
		}
		viewCopy := view
		candidateManifests[view.ID] = &manifestRecord{view: viewCopy, entries: entries}
		candidateOrder = append(candidateOrder, view.ID)
	}

	for _, rootID := range snapshot.Roots {
		record, ok := candidateManifests[rootID]
		if !ok || !record.view.Root {
			return ErrInvalidManifest
		}
	}

	for entryID, entries := range snapshot.Entries {
		if _, ok := candidateManifests[entryID]; !ok {
			return ErrInvalidManifest
		}
		for _, entry := range entries {
			if entry.KeyID == "" || entry.Version == "" || entry.Tenant == "" {
				return ErrInvalidManifest
			}
		}
	}

	// Commit the candidate set atomically. The audit trail and conflict
	// counter are runtime history and are not part of a snapshot.
	g.manifests = candidateManifests
	g.order = candidateOrder
	return nil
}

// AuditEvents returns a copy of the audit trail in the order the events were
// written.
func (g *KeyBackupChainGuard) AuditEvents() []AuditEvent {
	g.mu.Lock()
	defer g.mu.Unlock()

	events := make([]AuditEvent, len(g.audit))
	copy(events, g.audit)
	return events
}

// Stats summarizes the manifest set of the guard. Depth is the length of the
// longest walkable chain from any manifest to its root.
func (g *KeyBackupChainGuard) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := Stats{
		Manifests: len(g.manifests),
		Conflicts: g.conflicts,
	}
	depth := 0
	for id, record := range g.manifests {
		if record.view.Root {
			stats.Roots++
		}
		if currentDepth := g.chainDepthLocked(id); currentDepth > depth {
			depth = currentDepth
		}
	}
	stats.Depth = depth
	return stats
}
