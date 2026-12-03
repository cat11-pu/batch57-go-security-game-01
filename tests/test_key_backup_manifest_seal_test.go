package task

import (
	"bytes"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-10"
)

func newSeal(t *testing.T) *impl.KeyBackupManifestSeal {
	t.Helper()
	m := impl.NewKeyBackupManifestSeal()
	if m == nil {
		t.Fatal("NewKeyBackupManifestSeal returned nil")
	}
	return m
}

func registerKey(t *testing.T, m *impl.KeyBackupManifestSeal, keyID string, version int) string {
	t.Helper()
	kv, err := m.RegisterKeyVersion(keyID, version)
	if err != nil {
		t.Fatalf("RegisterKeyVersion(%q, %d) failed: %v", keyID, version, err)
	}
	if kv.Ref == "" {
		t.Fatalf("RegisterKeyVersion(%q, %d) returned a blank reference", keyID, version)
	}
	return kv.Ref
}

func createDraft(t *testing.T, m *impl.KeyBackupManifestSeal, scope string) string {
	t.Helper()
	id, err := m.CreateDraft(scope)
	if err != nil {
		t.Fatalf("CreateDraft(%q) failed: %v", scope, err)
	}
	if id == "" {
		t.Fatalf("CreateDraft(%q) returned a blank manifest number", scope)
	}
	return id
}

func appendEntry(t *testing.T, m *impl.KeyBackupManifestSeal, manifestID, keyRef string) {
	t.Helper()
	if err := m.Append(manifestID, keyRef); err != nil {
		t.Fatalf("Append(%q, %q) failed: %v", manifestID, keyRef, err)
	}
}

func sealManifest(t *testing.T, m *impl.KeyBackupManifestSeal, manifestID string) string {
	t.Helper()
	digest, err := m.Seal(manifestID)
	if err != nil {
		t.Fatalf("Seal(%q) failed: %v", manifestID, err)
	}
	return digest
}

func listEntries(t *testing.T, m *impl.KeyBackupManifestSeal, manifestID string) []string {
	t.Helper()
	entries, err := m.ListEntries(manifestID)
	if err != nil {
		t.Fatalf("ListEntries(%q) failed: %v", manifestID, err)
	}
	return entries
}

func assertEntrySet(t *testing.T, got []string, want ...string) {
	t.Helper()
	g := append([]string(nil), got...)
	w := append([]string(nil), want...)
	sort.Strings(g)
	sort.Strings(w)
	if !slices.Equal(g, w) {
		t.Fatalf("entry set = %v, want %v", got, want)
	}
}

func countKind(events []impl.AuditEvent, kind string) int {
	n := 0
	for _, ev := range events {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

// swapReferences exchanges two entry reference strings inside a snapshot
// payload so the payload keeps the same references but wires the wrong ones
// into the manifest entries.
func swapReferences(data []byte, first, second string) []byte {
	marker := []byte("\x00swap\x00")
	swapped := bytes.ReplaceAll(data, []byte(first), marker)
	swapped = bytes.ReplaceAll(swapped, []byte(second), []byte(first))
	return bytes.ReplaceAll(swapped, marker, []byte(second))
}

func TestCreateDraftIsUniquePerScope(t *testing.T) {
	m := newSeal(t)

	first, err := m.CreateDraft("tenant-a/prod")
	if err != nil {
		t.Fatalf("CreateDraft failed: %v", err)
	}
	if first == "" {
		t.Fatal("CreateDraft returned a blank manifest number")
	}
	second, err := m.CreateDraft("tenant-a/prod")
	if err != nil {
		t.Fatalf("repeated CreateDraft failed: %v", err)
	}
	if second != first {
		t.Fatalf("repeated CreateDraft number = %q, want the existing %q", second, first)
	}

	rec, err := m.Manifest(first)
	if err != nil {
		t.Fatalf("Manifest(%q) failed: %v", first, err)
	}
	if rec.ID != first {
		t.Fatalf("manifest ID = %q, want %q", rec.ID, first)
	}
	if rec.Scope != "tenant-a/prod" {
		t.Fatalf("manifest scope = %q, want tenant-a/prod", rec.Scope)
	}
	if rec.State != impl.ManifestDraft {
		t.Fatalf("manifest state = %q, want %q", rec.State, impl.ManifestDraft)
	}
	if len(rec.Entries) != 0 {
		t.Fatalf("new draft holds %d entries, want none", len(rec.Entries))
	}

	other, err := m.CreateDraft("tenant-b/prod")
	if err != nil {
		t.Fatalf("CreateDraft for a second scope failed: %v", err)
	}
	if other == first {
		t.Fatalf("second scope reused the manifest number %q", other)
	}
	rec, err = m.Manifest(first)
	if err != nil {
		t.Fatalf("Manifest(%q) failed: %v", first, err)
	}
	if rec.Scope != "tenant-a/prod" {
		t.Fatalf("scope of %q became %q after another draft was created", first, rec.Scope)
	}

	stats := m.Stats()
	if stats.Manifests != 2 || stats.Drafts != 2 {
		t.Fatalf("Stats = %+v, want two drafts", stats)
	}
}

func TestCreateDraftRejectsBlankScope(t *testing.T) {
	m := newSeal(t)

	for _, scope := range []string{"", "   ", "\t"} {
		if _, err := m.CreateDraft(scope); !errors.Is(err, impl.ErrInvalidManifest) {
			t.Fatalf("CreateDraft(%q) error = %v, want ErrInvalidManifest", scope, err)
		}
	}

	stats := m.Stats()
	if stats.Manifests != 0 || stats.Drafts != 0 {
		t.Fatalf("Stats after rejected drafts = %+v, want no manifest", stats)
	}
}

func TestAppendRejectsUnknownKeyVersion(t *testing.T) {
	m := newSeal(t)
	id := createDraft(t, m, "tenant-a")

	if err := m.Append(id, "ghost@7"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Append of an unregistered reference error = %v, want ErrKeyNotFound", err)
	}
	assertEntrySet(t, listEntries(t, m, id))

	alpha := registerKey(t, m, "alpha", 1)
	if err := m.Append(id, "ghost@7"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Append of an unregistered reference error = %v, want ErrKeyNotFound", err)
	}
	assertEntrySet(t, listEntries(t, m, id))

	appendEntry(t, m, id, alpha)
	appendEntry(t, m, id, alpha)
	if err := m.Append(id, "ghost@7"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Append after valid entries error = %v, want ErrKeyNotFound", err)
	}
	assertEntrySet(t, listEntries(t, m, id), alpha)
	if stats := m.Stats(); stats.Entries != 1 {
		t.Fatalf("Stats.Entries = %d, want 1", stats.Entries)
	}
}

func TestRepeatedAppendIsIdempotent(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	id := createDraft(t, m, "tenant-a")

	appendEntry(t, m, id, alpha)
	appendEntry(t, m, id, alpha)

	assertEntrySet(t, listEntries(t, m, id), alpha)
	stats := m.Stats()
	if stats.Entries != 1 {
		t.Fatalf("Stats.Entries = %d, want 1 after a repeated append", stats.Entries)
	}

	events := m.AuditEvents(id)
	if got := countKind(events, impl.AuditEntryAppended); got != 1 {
		t.Fatalf("append events = %d, want 1", got)
	}
	if got := countKind(events, impl.AuditEntryDuplicate); got != 1 {
		t.Fatalf("duplicate events = %d, want 1", got)
	}
}

func TestSealedManifestRejectsAppend(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	beta := registerKey(t, m, "beta", 1)
	id := createDraft(t, m, "tenant-a")
	appendEntry(t, m, id, alpha)
	if digest := sealManifest(t, m, id); digest == "" {
		t.Fatal("Seal returned a blank digest")
	}

	if err := m.Append(id, beta); !errors.Is(err, impl.ErrManifestSealed) {
		t.Fatalf("Append on a sealed manifest error = %v, want ErrManifestSealed", err)
	}
	assertEntrySet(t, listEntries(t, m, id), alpha)
	if stats := m.Stats(); stats.Entries != 1 {
		t.Fatalf("Stats.Entries = %d, want the sealed entry set of 1", stats.Entries)
	}
	if err := m.Verify(id); err != nil {
		t.Fatalf("Verify after a rejected append failed: %v", err)
	}
	if got := countKind(m.AuditEvents(id), impl.AuditAppendRejected); got != 1 {
		t.Fatalf("append rejection events = %d, want 1", got)
	}
}

func TestSealedManifestRejectsRewrite(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	beta := registerKey(t, m, "beta", 1)
	id := createDraft(t, m, "tenant-a")
	appendEntry(t, m, id, alpha)
	sealManifest(t, m, id)

	if err := m.ReplaceEntry(id, alpha, beta); !errors.Is(err, impl.ErrManifestSealed) {
		t.Fatalf("ReplaceEntry on a sealed manifest error = %v, want ErrManifestSealed", err)
	}
	assertEntrySet(t, listEntries(t, m, id), alpha)

	if err := m.SetScope(id, "tenant-a/wider"); !errors.Is(err, impl.ErrScopeMismatch) {
		t.Fatalf("SetScope on a sealed manifest error = %v, want ErrScopeMismatch", err)
	}
	rec, err := m.Manifest(id)
	if err != nil {
		t.Fatalf("Manifest(%q) failed: %v", id, err)
	}
	if rec.Scope != "tenant-a" {
		t.Fatalf("manifest scope = %q after a rejected scope change, want tenant-a", rec.Scope)
	}
	if err := m.SetScope(id, "tenant-a"); err != nil {
		t.Fatalf("SetScope with the sealed scope failed: %v", err)
	}
	if err := m.Verify(id); err != nil {
		t.Fatalf("Verify after rejected rewrites failed: %v", err)
	}
	if got := countKind(m.AuditEvents(id), impl.AuditRewriteRejected); got != 2 {
		t.Fatalf("rewrite rejection events = %d, want 2", got)
	}
}

func TestDraftRewriteValidatesEntriesAndKeys(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	beta := registerKey(t, m, "beta", 1)
	id := createDraft(t, m, "tenant-a")
	appendEntry(t, m, id, alpha)

	if err := m.ReplaceEntry(id, "ghost@1", beta); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("ReplaceEntry with a missing old entry error = %v, want ErrEntryNotFound", err)
	}
	assertEntrySet(t, listEntries(t, m, id), alpha)

	if err := m.ReplaceEntry(id, alpha, "ghost@1"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("ReplaceEntry with an unregistered new entry error = %v, want ErrKeyNotFound", err)
	}
	assertEntrySet(t, listEntries(t, m, id), alpha)

	if err := m.ReplaceEntry(id, alpha, beta); err != nil {
		t.Fatalf("ReplaceEntry on a draft failed: %v", err)
	}
	assertEntrySet(t, listEntries(t, m, id), beta)

	appendEntry(t, m, id, alpha)
	assertEntrySet(t, listEntries(t, m, id), alpha, beta)
	if stats := m.Stats(); stats.Entries != 2 {
		t.Fatalf("Stats.Entries = %d, want 2", stats.Entries)
	}
}

func TestSealFailureLeavesDraftWithoutDigest(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)

	root := createDraft(t, m, "tenant-root")
	appendEntry(t, m, root, alpha)
	sealManifest(t, m, root)

	child, err := m.CreateChildDraft("tenant-child", root)
	if err != nil {
		t.Fatalf("CreateChildDraft failed: %v", err)
	}
	appendEntry(t, m, child, alpha)

	if err := m.Void(root); err != nil {
		t.Fatalf("Void on a sealed manifest failed: %v", err)
	}

	if _, err := m.Seal(child); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Seal of a child whose parent is voided error = %v, want ErrInvalidManifest", err)
	}
	rec, err := m.Manifest(child)
	if err != nil {
		t.Fatalf("Manifest(%q) failed: %v", child, err)
	}
	if rec.State != impl.ManifestDraft {
		t.Fatalf("child state after a failed seal = %q, want %q", rec.State, impl.ManifestDraft)
	}
	if rec.Digest != "" {
		t.Fatalf("child digest after a failed seal = %q, want none", rec.Digest)
	}
	if stats := m.Stats(); stats.Seals != 1 {
		t.Fatalf("Stats.Seals = %d, want only the parent seal to count", stats.Seals)
	}
	if err := m.Verify(root); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Verify of a voided manifest error = %v, want ErrInvalidManifest", err)
	}
}

func TestConcurrentSealHasOneWinner(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	id := createDraft(t, m, "tenant-a")
	appendEntry(t, m, id, alpha)

	const workers = 4
	start := make(chan struct{})
	digests := make(chan string, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			digest, err := m.Seal(id)
			digests <- digest
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(digests)
	close(errs)

	winners := 0
	conflicts := 0
	for err := range errs {
		switch {
		case err == nil:
			winners++
		case errors.Is(err, impl.ErrSealConflict):
			conflicts++
		default:
			t.Fatalf("unexpected Seal error: %v", err)
		}
	}
	if winners != 1 {
		t.Fatalf("successful seals = %d, want exactly 1", winners)
	}
	if conflicts != workers-1 {
		t.Fatalf("conflicting seals = %d, want %d", conflicts, workers-1)
	}

	winningDigest := ""
	for digest := range digests {
		if digest == "" {
			continue
		}
		if winningDigest != "" {
			t.Fatalf("two seal digests were reported: %q and %q", winningDigest, digest)
		}
		winningDigest = digest
	}
	if winningDigest == "" {
		t.Fatal("no seal returned a digest")
	}
	if stats := m.Stats(); stats.Seals != 1 {
		t.Fatalf("Stats.Seals = %d, want 1", stats.Seals)
	}
	rec, err := m.Manifest(id)
	if err != nil {
		t.Fatalf("Manifest(%q) failed: %v", id, err)
	}
	if rec.State != impl.ManifestSealed || rec.Digest != winningDigest {
		t.Fatalf("sealed manifest = %+v, want state %q and digest %q", rec, impl.ManifestSealed, winningDigest)
	}
	if err := m.Verify(id); err != nil {
		t.Fatalf("Verify after the seal race failed: %v", err)
	}
}

func TestSealProducesVerifiableDigest(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	beta := registerKey(t, m, "beta", 1)
	id := createDraft(t, m, "tenant-a")
	appendEntry(t, m, id, alpha)
	appendEntry(t, m, id, beta)

	digest := sealManifest(t, m, id)
	if len(digest) != 64 {
		t.Fatalf("digest length = %d, want 64 hexadecimal characters", len(digest))
	}
	if _, err := hex.DecodeString(digest); err != nil {
		t.Fatalf("digest %q is not hexadecimal: %v", digest, err)
	}

	rec, err := m.Manifest(id)
	if err != nil {
		t.Fatalf("Manifest(%q) failed: %v", id, err)
	}
	if rec.State != impl.ManifestSealed {
		t.Fatalf("manifest state = %q, want %q", rec.State, impl.ManifestSealed)
	}
	if rec.Digest != digest {
		t.Fatalf("recorded digest = %q, want %q", rec.Digest, digest)
	}

	detail, err := m.DigestOf(id)
	if err != nil {
		t.Fatalf("DigestOf(%q) failed: %v", id, err)
	}
	if detail.Value != digest {
		t.Fatalf("DigestOf value = %q, want %q", detail.Value, digest)
	}
	if detail.Scope != "tenant-a" || detail.Entries != 2 {
		t.Fatalf("DigestOf detail = %+v, want scope tenant-a with 2 entries", detail)
	}
	if err := m.Verify(id); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}

	if _, err := m.Seal(id); !errors.Is(err, impl.ErrSealConflict) {
		t.Fatalf("second Seal error = %v, want ErrSealConflict", err)
	}
	if stats := m.Stats(); stats.Seals != 1 || stats.Verifies != 1 {
		t.Fatalf("Stats = %+v, want one seal and one verification", stats)
	}
	if got := countKind(m.AuditEvents(id), impl.AuditSealed); got != 1 {
		t.Fatalf("seal events = %d, want 1", got)
	}
}

func TestVerifyRecomputesDigestAfterRestore(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	beta := registerKey(t, m, "beta", 1)
	registerKey(t, m, "gamma", 1)
	id := createDraft(t, m, "tenant-a")
	appendEntry(t, m, id, alpha)
	appendEntry(t, m, id, beta)
	digest := sealManifest(t, m, id)

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	tampered := swapReferences(data, "beta@1", "gamma@1")
	if bytes.Equal(tampered, data) {
		t.Fatalf("snapshot does not carry entry references verbatim: %s", data)
	}

	fresh := newSeal(t)
	if err := fresh.Restore(tampered); err != nil {
		t.Fatalf("Restore of the tampered snapshot failed: %v", err)
	}
	assertEntrySet(t, listEntries(t, fresh, id), alpha, "gamma@1")

	if err := fresh.Verify(id); !errors.Is(err, impl.ErrManifestDigestMismatch) {
		t.Fatalf("Verify after the entry change error = %v, want ErrManifestDigestMismatch", err)
	}
	rec, err := fresh.Manifest(id)
	if err != nil {
		t.Fatalf("Manifest(%q) failed: %v", id, err)
	}
	if rec.Digest != digest {
		t.Fatalf("recorded digest = %q, want the stale %q", rec.Digest, digest)
	}
	if stats := fresh.Stats(); stats.Failures != 1 {
		t.Fatalf("Stats.Failures = %d, want 1", stats.Failures)
	}
	if got := countKind(fresh.AuditEvents(id), impl.AuditVerifyFailed); got != 1 {
		t.Fatalf("verify failure events = %d, want 1", got)
	}
}

func TestVerifyRejectsUnsealedManifests(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	id := createDraft(t, m, "tenant-a")
	appendEntry(t, m, id, alpha)

	if err := m.Verify(id); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Verify of a draft error = %v, want ErrInvalidManifest", err)
	}
	sealManifest(t, m, id)
	if err := m.Verify(id); err != nil {
		t.Fatalf("Verify of a sealed manifest failed: %v", err)
	}
	if err := m.Void(id); err != nil {
		t.Fatalf("Void failed: %v", err)
	}
	rec, err := m.Manifest(id)
	if err != nil {
		t.Fatalf("Manifest(%q) failed: %v", id, err)
	}
	if rec.State != impl.ManifestVoided {
		t.Fatalf("manifest state = %q, want %q", rec.State, impl.ManifestVoided)
	}
	if err := m.Verify(id); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Verify of a voided manifest error = %v, want ErrInvalidManifest", err)
	}
	if err := m.Append(id, alpha); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Append on a voided manifest error = %v, want ErrInvalidManifest", err)
	}
	if err := m.Void(id); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("second Void error = %v, want ErrInvalidManifest", err)
	}
}

func TestAuditEventsFollowManifestLifecycle(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	id := createDraft(t, m, "tenant-a")
	appendEntry(t, m, id, alpha)
	appendEntry(t, m, id, alpha)
	sealManifest(t, m, id)
	if err := m.Verify(id); err != nil {
		t.Fatalf("Verify failed: %v", err)
	}

	events := m.AuditEvents(id)
	want := []string{
		impl.AuditManifestCreated,
		impl.AuditEntryAppended,
		impl.AuditEntryDuplicate,
		impl.AuditSealed,
		impl.AuditVerified,
	}
	if len(events) != len(want) {
		t.Fatalf("audit events = %d, want %d: %+v", len(events), len(want), events)
	}
	for i, kind := range want {
		if events[i].Kind != kind {
			t.Fatalf("event %d kind = %q, want %q", i, events[i].Kind, kind)
		}
		if events[i].ManifestID != id {
			t.Fatalf("event %d manifest = %q, want %q", i, events[i].ManifestID, id)
		}
		if i > 0 && events[i].Seq <= events[i-1].Seq {
			t.Fatalf("event sequence %d = %d does not increase after %d", i, events[i].Seq, events[i-1].Seq)
		}
	}
	if got := m.AuditEvents("kbm-unknown"); len(got) != 0 {
		t.Fatalf("audit events for an unknown manifest = %d, want none", len(got))
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	beta := registerKey(t, m, "beta", 1)

	root := createDraft(t, m, "tenant-root")
	appendEntry(t, m, root, alpha)
	rootDigest := sealManifest(t, m, root)

	child, err := m.CreateChildDraft("tenant-child", root)
	if err != nil {
		t.Fatalf("CreateChildDraft failed: %v", err)
	}
	appendEntry(t, m, child, beta)
	childDigest := sealManifest(t, m, child)
	if childDigest == rootDigest {
		t.Fatalf("root and child share the digest %q", rootDigest)
	}

	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	fresh := newSeal(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	cases := []struct {
		id      string
		scope   string
		digest  string
		entries []string
	}{
		{id: root, scope: "tenant-root", digest: rootDigest, entries: []string{alpha}},
		{id: child, scope: "tenant-child", digest: childDigest, entries: []string{beta}},
	}
	for _, tc := range cases {
		rec, err := fresh.Manifest(tc.id)
		if err != nil {
			t.Fatalf("Manifest(%q) after restore failed: %v", tc.id, err)
		}
		if rec.State != impl.ManifestSealed {
			t.Fatalf("restored state of %q = %q, want %q", tc.id, rec.State, impl.ManifestSealed)
		}
		if rec.Scope != tc.scope || rec.Digest != tc.digest {
			t.Fatalf("restored manifest %q = %+v, want scope %q and digest %q", tc.id, rec, tc.scope, tc.digest)
		}
		assertEntrySet(t, listEntries(t, fresh, tc.id), tc.entries...)
		if err := fresh.Verify(tc.id); err != nil {
			t.Fatalf("Verify of %q after restore failed: %v", tc.id, err)
		}
	}
	if err := fresh.Append(root, beta); !errors.Is(err, impl.ErrManifestSealed) {
		t.Fatalf("Append after restore error = %v, want ErrManifestSealed", err)
	}
	stats := fresh.Stats()
	if stats.Manifests != 2 || stats.Sealed != 2 || stats.Entries != 2 {
		t.Fatalf("Stats after restore = %+v, want two sealed manifests with two entries", stats)
	}
}

func TestRestoreRejectsBrokenSnapshotAndKeepsState(t *testing.T) {
	m := newSeal(t)
	alpha := registerKey(t, m, "alpha", 1)
	live := createDraft(t, m, "tenant-live")
	appendEntry(t, m, live, alpha)
	before := listEntries(t, m, live)

	src := newSeal(t)
	srcAlpha := registerKey(t, src, "alpha", 1)
	srcID := createDraft(t, src, "tenant-src")
	appendEntry(t, src, srcID, srcAlpha)
	digest := sealManifest(t, src, srcID)
	data, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	broken := bytes.Replace(data, []byte(digest), []byte(digest[:16]), 1)
	if bytes.Equal(broken, data) {
		t.Fatalf("snapshot does not carry the recorded digest verbatim: %s", data)
	}

	payloads := [][]byte{nil, []byte("{not-json"), broken}
	for _, payload := range payloads {
		if err := m.Restore(payload); !errors.Is(err, impl.ErrInvalidManifest) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidManifest", string(payload), err)
		}
	}

	after := listEntries(t, m, live)
	if !slices.Equal(before, after) {
		t.Fatalf("entries of the live manifest = %v after rejected restores, want %v", after, before)
	}
	rec, err := m.Manifest(live)
	if err != nil {
		t.Fatalf("Manifest(%q) failed: %v", live, err)
	}
	if rec.State != impl.ManifestDraft {
		t.Fatalf("live manifest state = %q, want %q", rec.State, impl.ManifestDraft)
	}
	if stats := m.Stats(); stats.Manifests != 1 || stats.Sealed != 0 {
		t.Fatalf("Stats after rejected restores = %+v, want one draft", stats)
	}
	if got := countKind(m.AuditEvents(""), impl.AuditRestoreRejected); got != len(payloads) {
		t.Fatalf("restore rejection events = %d, want %d", got, len(payloads))
	}
}
