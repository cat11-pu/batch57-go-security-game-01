package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-07"
)

func newGuard(t *testing.T) *impl.KeyBackupScopeGuard {
	t.Helper()
	g := impl.NewKeyBackupScopeGuard()
	if g == nil {
		t.Fatal("NewKeyBackupScopeGuard returned nil")
	}
	return g
}

func mustTenant(t *testing.T, g *impl.KeyBackupScopeGuard, tenant string) {
	t.Helper()
	if err := g.RegisterTenant(tenant); err != nil {
		t.Fatalf("RegisterTenant(%q) failed: %v", tenant, err)
	}
}

func mustKey(t *testing.T, g *impl.KeyBackupScopeGuard, tenant, keyID, usage string, version int, state impl.KeyState) {
	t.Helper()
	if err := g.AddKey(tenant, keyID, usage, version, state); err != nil {
		t.Fatalf("AddKey(%q, %q, %q, %d, %q) failed: %v", tenant, keyID, usage, version, state, err)
	}
}

func mustManifest(t *testing.T, g *impl.KeyBackupScopeGuard, scope impl.Scope) string {
	t.Helper()
	id, err := g.CreateManifest(scope)
	if err != nil {
		t.Fatalf("CreateManifest(%+v) failed: %v", scope, err)
	}
	if id == "" {
		t.Fatalf("CreateManifest(%+v) returned an empty identifier", scope)
	}
	return id
}

func scope(tenants, usages []string) impl.Scope {
	return impl.Scope{Tenants: tenants, Usages: usages}
}

func TestRegisterTenantAndAddKeyValidation(t *testing.T) {
	g := newGuard(t)
	if err := g.RegisterTenant(""); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("RegisterTenant with a blank tenant error = %v, want ErrTenantUnknown", err)
	}
	mustTenant(t, g, "alpha")
	if err := g.RegisterTenant("alpha"); err != nil {
		t.Fatalf("repeated RegisterTenant(alpha) failed: %v", err)
	}
	if err := g.AddKey("beta", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive); !errors.Is(err, impl.ErrTenantUnknown) {
		t.Fatalf("AddKey for an unregistered tenant error = %v, want ErrTenantUnknown", err)
	}
	if err := g.AddKey("alpha", "", impl.UsageEncrypt, 1, impl.KeyStateActive); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("AddKey with a blank key number error = %v, want ErrInvalidKey", err)
	}
	if err := g.AddKey("alpha", "k-1", impl.UsageEncrypt, 0, impl.KeyStateActive); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("AddKey with version 0 error = %v, want ErrInvalidKey", err)
	}
	if err := g.AddKey("alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyState("quarantined")); !errors.Is(err, impl.ErrInvalidKey) {
		t.Fatalf("AddKey with an unknown state error = %v, want ErrInvalidKey", err)
	}
	if stats := g.Stats(); stats.Tenants != 1 || stats.Keys != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want one tenant and no keys", stats)
	}

	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)
	stats := g.Stats()
	if stats.Keys != 1 || stats.ByTenant["alpha"] != 1 || stats.ByUsage[impl.UsageEncrypt] != 1 {
		t.Fatalf("Stats after one registration = %+v, want one alpha/encrypt key", stats)
	}
	if stats.ByState[string(impl.KeyStateActive)] != 1 {
		t.Fatalf("Stats by state = %+v, want one active key", stats.ByState)
	}
}

func TestAddKeyRejectsUnregisteredUsage(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	for _, usage := range []string{"", "*", "export", "encrypt-all"} {
		if err := g.AddKey("alpha", "k-1", usage, 1, impl.KeyStateActive); !errors.Is(err, impl.ErrUsageNotAllowed) {
			t.Fatalf("AddKey with usage %q error = %v, want ErrUsageNotAllowed", usage, err)
		}
	}
	if stats := g.Stats(); stats.Keys != 0 {
		t.Fatalf("Stats after rejected usages = %+v, want no keys", stats)
	}
	mustKey(t, g, "alpha", "k-1", impl.UsageSign, 1, impl.KeyStateActive)
	if stats := g.Stats(); stats.Keys != 1 || stats.ByUsage[impl.UsageSign] != 1 {
		t.Fatalf("Stats after a signing key = %+v, want one sign key", stats)
	}
}

func TestAddKeyVersionAdvanceKeepsNewest(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 2, impl.KeyStateGrace)

	if err := g.AddKey("alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive); err == nil {
		t.Fatal("AddKey with an older version succeeded, want a rejection")
	}
	if err := g.AddKey("alpha", "k-1", impl.UsageEncrypt, 2, impl.KeyStateActive); err == nil {
		t.Fatal("AddKey with the same version succeeded, want a rejection")
	}

	id := mustManifest(t, g, scope([]string{"alpha"}, []string{impl.UsageEncrypt}))
	entries := g.Entries(id)
	if len(entries) != 1 {
		t.Fatalf("manifest entries = %+v, want one alpha/encrypt entry", entries)
	}
	if entries[0].Version != 2 {
		t.Fatalf("manifest entry version = %d, want the newest version 2", entries[0].Version)
	}
	if stats := g.Stats(); stats.ByState[string(impl.KeyStateGrace)] != 1 || stats.ByState[string(impl.KeyStateActive)] != 0 {
		t.Fatalf("Stats by state = %+v, want one grace version and no active version", stats.ByState)
	}
}

func TestManifestKeepsDistinctKeyIDsSeparate(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustKey(t, g, "alpha", "k-2", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)

	id := mustManifest(t, g, scope([]string{"alpha"}, []string{impl.UsageEncrypt}))
	entries := g.Entries(id)
	if len(entries) != 2 {
		t.Fatalf("manifest entries = %+v, want both alpha key numbers", entries)
	}
	if entries[0].KeyID != "k-1" || entries[1].KeyID != "k-2" {
		t.Fatalf("manifest entry order = %q, %q, want k-1 then k-2", entries[0].KeyID, entries[1].KeyID)
	}
	for _, entry := range entries {
		if entry.Tenant != "alpha" || entry.Usage != impl.UsageEncrypt || entry.Version != 1 {
			t.Fatalf("manifest entry = %+v, want alpha/encrypt version 1", entry)
		}
	}
}

func TestCreateManifestSelectsExactTenantAndUsage(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustTenant(t, g, "beta")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "beta", "k-2", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "alpha", "k-3", impl.UsageSign, 1, impl.KeyStateActive)
	mustKey(t, g, "beta", "k-4", impl.UsageSign, 1, impl.KeyStateActive)

	both := mustManifest(t, g, scope([]string{"alpha", "beta"}, []string{impl.UsageEncrypt}))
	entries := g.Entries(both)
	if len(entries) != 2 {
		t.Fatalf("encrypt manifest entries = %+v, want alpha/k-1 and beta/k-2", entries)
	}
	want := []impl.KeyRef{
		{Tenant: "alpha", KeyID: "k-1", Usage: impl.UsageEncrypt, Version: 1},
		{Tenant: "beta", KeyID: "k-2", Usage: impl.UsageEncrypt, Version: 1},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("encrypt manifest entries = %+v, want %+v", entries, want)
	}

	single := mustManifest(t, g, scope([]string{"beta"}, []string{impl.UsageSign}))
	singleEntries := g.Entries(single)
	if len(singleEntries) != 1 || singleEntries[0].KeyID != "k-4" || singleEntries[0].Tenant != "beta" {
		t.Fatalf("beta signing manifest entries = %+v, want only beta/k-4", singleEntries)
	}
}

func TestCreateManifestWildcardUsageSelectsNothing(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)

	usageWildcard := mustManifest(t, g, scope([]string{"alpha"}, []string{"*"}))
	if entries := g.Entries(usageWildcard); len(entries) != 0 {
		t.Fatalf("manifest with usage * = %+v, want no entries", entries)
	}
	tenantWildcard := mustManifest(t, g, scope([]string{"*"}, []string{impl.UsageEncrypt}))
	if entries := g.Entries(tenantWildcard); len(entries) != 0 {
		t.Fatalf("manifest with tenant * = %+v, want no entries", entries)
	}
	if err := g.Verify(usageWildcard); err != nil {
		t.Fatalf("Verify on an empty draft manifest failed: %v", err)
	}
	if stats := g.Stats(); stats.Entries != 0 || stats.Draft != 2 {
		t.Fatalf("Stats = %+v, want two draft manifests with no entries", stats)
	}
}

func TestCreateManifestFreezesSelectedVersions(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)

	first := mustManifest(t, g, scope([]string{"alpha"}, []string{impl.UsageEncrypt}))
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 2, impl.KeyStateActive)
	mustKey(t, g, "alpha", "k-2", impl.UsageEncrypt, 1, impl.KeyStateActive)

	firstEntries := g.Entries(first)
	if len(firstEntries) != 1 {
		t.Fatalf("first manifest entries = %+v, want the frozen single entry", firstEntries)
	}
	if firstEntries[0].KeyID != "k-1" || firstEntries[0].Version != 1 {
		t.Fatalf("first manifest entry = %+v, want the frozen k-1 version 1", firstEntries[0])
	}

	second := mustManifest(t, g, scope([]string{"alpha"}, []string{impl.UsageEncrypt}))
	secondEntries := g.Entries(second)
	if len(secondEntries) != 2 {
		t.Fatalf("second manifest entries = %+v, want the newer version and the new key", secondEntries)
	}
	if secondEntries[0].KeyID != "k-1" || secondEntries[0].Version != 2 {
		t.Fatalf("second manifest first entry = %+v, want k-1 version 2", secondEntries[0])
	}
	if secondEntries[1].KeyID != "k-2" || secondEntries[1].Version != 1 {
		t.Fatalf("second manifest second entry = %+v, want k-2 version 1", secondEntries[1])
	}
}

func TestCreateManifestRejectsOverEntryLimit(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	for i := 0; i <= impl.MaxManifestEntries; i++ {
		mustKey(t, g, "alpha", fmt.Sprintf("k-%03d", i), impl.UsageEncrypt, 1, impl.KeyStateActive)
	}
	id, err := g.CreateManifest(scope([]string{"alpha"}, []string{impl.UsageEncrypt}))
	if !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("CreateManifest over the entry limit = (%q, %v), want ErrInvalidManifest", id, err)
	}
	if stats := g.Stats(); stats.Manifests != 0 || stats.Entries != 0 {
		t.Fatalf("Stats after a rejected manifest = %+v, want no manifest and no entries", stats)
	}
}

func TestAddEntryBeforeSealAddsInScopeKey(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustTenant(t, g, "beta")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "beta", "k-9", impl.UsageEncrypt, 1, impl.KeyStateActive)

	id := mustManifest(t, g, scope([]string{"alpha"}, []string{impl.UsageEncrypt}))
	if entries := g.Entries(id); len(entries) != 1 {
		t.Fatalf("manifest entries before AddEntry = %+v, want one entry", entries)
	}

	mustKey(t, g, "alpha", "k-2", impl.UsageEncrypt, 1, impl.KeyStateActive)
	if entries := g.Entries(id); len(entries) != 1 {
		t.Fatalf("manifest picked up a later registration automatically: %+v", entries)
	}
	if err := g.AddEntry(id, impl.KeyRef{Tenant: "alpha", KeyID: "k-2", Usage: impl.UsageEncrypt, Version: 1}); err != nil {
		t.Fatalf("AddEntry for an in-scope key failed: %v", err)
	}
	entries := g.Entries(id)
	if len(entries) != 2 || entries[0].KeyID != "k-1" || entries[1].KeyID != "k-2" {
		t.Fatalf("manifest entries after AddEntry = %+v, want k-1 then k-2", entries)
	}
	if err := g.Verify(id); err != nil {
		t.Fatalf("Verify after AddEntry failed: %v", err)
	}

	if err := g.AddEntry(id, impl.KeyRef{Tenant: "beta", KeyID: "k-9", Usage: impl.UsageEncrypt, Version: 1}); err == nil {
		t.Fatal("AddEntry for an out-of-scope key succeeded, want a rejection")
	}
	if err := g.AddEntry(id, impl.KeyRef{Tenant: "alpha", KeyID: "k-2", Usage: impl.UsageEncrypt, Version: 2}); err == nil {
		t.Fatal("AddEntry with a stale version succeeded, want a rejection")
	}
	if err := g.AddEntry(id, impl.KeyRef{Tenant: "alpha", KeyID: "k-7", Usage: impl.UsageEncrypt, Version: 1}); err == nil {
		t.Fatal("AddEntry for an unregistered key succeeded, want a rejection")
	}
	final := g.Entries(id)
	if len(final) != 2 || final[1].KeyID != "k-2" || final[1].Version != 1 {
		t.Fatalf("manifest entries after rejected AddEntry calls = %+v, want the unchanged two entries", final)
	}
}

func TestSealBlocksFurtherEntriesAndIsIdempotent(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "alpha", "k-2", impl.UsageEncrypt, 1, impl.KeyStateActive)

	id := mustManifest(t, g, scope([]string{"alpha"}, []string{impl.UsageEncrypt}))
	if err := g.Seal(id); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if err := g.Verify(id); err != nil {
		t.Fatalf("Verify after Seal failed: %v", err)
	}
	digest, err := g.Digest(id)
	if err != nil || digest == "" {
		t.Fatalf("Digest after Seal = (%q, %v), want a non-empty digest", digest, err)
	}
	events := len(g.AuditEvents(id))

	if err := g.Seal(id); err != nil {
		t.Fatalf("repeated Seal failed: %v", err)
	}
	if again := len(g.AuditEvents(id)); again != events {
		t.Fatalf("repeated Seal changed the audit events from %d to %d", events, again)
	}
	if again, err := g.Digest(id); err != nil || again != digest {
		t.Fatalf("repeated Seal changed the digest to (%q, %v), want %q", again, err, digest)
	}

	mustKey(t, g, "alpha", "k-3", impl.UsageEncrypt, 1, impl.KeyStateActive)
	if err := g.AddEntry(id, impl.KeyRef{Tenant: "alpha", KeyID: "k-3", Usage: impl.UsageEncrypt, Version: 1}); !errors.Is(err, impl.ErrManifestSealed) {
		t.Fatalf("AddEntry after Seal error = %v, want ErrManifestSealed", err)
	}
	if entries := g.Entries(id); len(entries) != 2 {
		t.Fatalf("sealed manifest entries = %+v, want the original two entries", entries)
	}
	if err := g.Verify(id); err != nil {
		t.Fatalf("Verify after a rejected AddEntry failed: %v", err)
	}
}

func TestManifestLookupErrors(t *testing.T) {
	g := newGuard(t)
	if err := g.Seal("missing"); !errors.Is(err, impl.ErrManifestNotFound) {
		t.Fatalf("Seal on an unknown manifest error = %v, want ErrManifestNotFound", err)
	}
	if err := g.AddEntry("missing", impl.KeyRef{Tenant: "alpha", KeyID: "k-1", Usage: impl.UsageEncrypt, Version: 1}); !errors.Is(err, impl.ErrManifestNotFound) {
		t.Fatalf("AddEntry on an unknown manifest error = %v, want ErrManifestNotFound", err)
	}
	if err := g.NarrowScope("missing", scope([]string{"alpha"}, []string{impl.UsageEncrypt})); !errors.Is(err, impl.ErrManifestNotFound) {
		t.Fatalf("NarrowScope on an unknown manifest error = %v, want ErrManifestNotFound", err)
	}
	if err := g.Verify("missing"); !errors.Is(err, impl.ErrManifestNotFound) {
		t.Fatalf("Verify on an unknown manifest error = %v, want ErrManifestNotFound", err)
	}
	if _, err := g.Digest("missing"); !errors.Is(err, impl.ErrManifestNotFound) {
		t.Fatalf("Digest on an unknown manifest error = %v, want ErrManifestNotFound", err)
	}
	if entries := g.Entries("missing"); len(entries) != 0 {
		t.Fatalf("Entries on an unknown manifest = %+v, want none", entries)
	}
	if events := g.AuditEvents("missing"); len(events) != 0 {
		t.Fatalf("AuditEvents on an unknown manifest = %+v, want none", events)
	}
}

func TestNarrowScopeRejectsWidening(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustTenant(t, g, "beta")
	mustTenant(t, g, "gamma")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "beta", "k-2", impl.UsageEncrypt, 1, impl.KeyStateActive)

	id := mustManifest(t, g, scope([]string{"alpha", "beta"}, []string{impl.UsageEncrypt}))
	if err := g.Seal(id); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	digest, err := g.Digest(id)
	if err != nil {
		t.Fatalf("Digest failed: %v", err)
	}

	if err := g.NarrowScope(id, scope([]string{"alpha", "gamma"}, []string{impl.UsageEncrypt})); !errors.Is(err, impl.ErrScopeWidenDenied) {
		t.Fatalf("NarrowScope adding a tenant error = %v, want ErrScopeWidenDenied", err)
	}
	if err := g.NarrowScope(id, scope([]string{"alpha"}, []string{impl.UsageEncrypt, impl.UsageSign})); !errors.Is(err, impl.ErrScopeWidenDenied) {
		t.Fatalf("NarrowScope adding a usage error = %v, want ErrScopeWidenDenied", err)
	}
	if err := g.NarrowScope(id, scope([]string{"alpha", "beta"}, []string{impl.UsageEncrypt, impl.UsageWrap})); !errors.Is(err, impl.ErrScopeWidenDenied) {
		t.Fatalf("NarrowScope adding a usage to the full tenant set error = %v, want ErrScopeWidenDenied", err)
	}

	entries := g.Entries(id)
	if len(entries) != 2 {
		t.Fatalf("entries after rejected narrowing = %+v, want the unchanged two entries", entries)
	}
	if after, err := g.Digest(id); err != nil || after != digest {
		t.Fatalf("digest after rejected narrowing = (%q, %v), want %q", after, err, digest)
	}
	if err := g.Verify(id); err != nil {
		t.Fatalf("Verify after rejected narrowing failed: %v", err)
	}
	narrowed := 0
	for _, event := range g.AuditEvents(id) {
		if event.Action == impl.AuditActionNarrowScope {
			narrowed++
		}
	}
	if narrowed != 0 {
		t.Fatalf("rejected narrowing wrote %d audit events, want none", narrowed)
	}
}

func TestNarrowScopeReducesEntriesWritesAuditAndRedigests(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustTenant(t, g, "beta")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "beta", "k-2", impl.UsageEncrypt, 1, impl.KeyStateActive)

	id := mustManifest(t, g, scope([]string{"alpha", "beta"}, []string{impl.UsageEncrypt}))
	if err := g.Seal(id); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	before, err := g.Digest(id)
	if err != nil || before == "" {
		t.Fatalf("Digest before narrowing = (%q, %v), want a digest", before, err)
	}

	if err := g.NarrowScope(id, scope([]string{"alpha"}, []string{impl.UsageEncrypt})); err != nil {
		t.Fatalf("NarrowScope failed: %v", err)
	}
	entries := g.Entries(id)
	if len(entries) != 1 || entries[0].Tenant != "alpha" || entries[0].KeyID != "k-1" {
		t.Fatalf("entries after narrowing = %+v, want only alpha/k-1", entries)
	}
	if err := g.Verify(id); err != nil {
		t.Fatalf("Verify after narrowing failed: %v", err)
	}
	after, err := g.Digest(id)
	if err != nil || after == "" {
		t.Fatalf("Digest after narrowing = (%q, %v), want a digest", after, err)
	}
	if after == before {
		t.Fatalf("digest did not change after narrowing: %q", after)
	}

	var narrowEvent *impl.AuditEvent
	for _, event := range g.AuditEvents(id) {
		if event.Action == impl.AuditActionNarrowScope {
			copied := event
			narrowEvent = &copied
		}
	}
	if narrowEvent == nil {
		t.Fatal("narrowing did not record an audit event")
	}
	if narrowEvent.At <= 0 {
		t.Fatalf("narrowing audit event stamp = %d, want a positive logical stamp", narrowEvent.At)
	}
	wantOld := scope([]string{"alpha", "beta"}, []string{impl.UsageEncrypt})
	if !reflect.DeepEqual(narrowEvent.OldScope, wantOld) {
		t.Fatalf("audit old scope = %+v, want %+v", narrowEvent.OldScope, wantOld)
	}
	wantNew := scope([]string{"alpha"}, []string{impl.UsageEncrypt})
	if !reflect.DeepEqual(narrowEvent.NewScope, wantNew) {
		t.Fatalf("audit new scope = %+v, want %+v", narrowEvent.NewScope, wantNew)
	}

	if err := g.Seal(id); err != nil {
		t.Fatalf("repeated Seal after narrowing failed: %v", err)
	}
	if sealed, err := g.Digest(id); err != nil || sealed != after {
		t.Fatalf("repeated Seal changed the narrowed digest to (%q, %v), want %q", sealed, err, after)
	}
}

func TestSnapshotRestoreKeepsSealedManifest(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustTenant(t, g, "beta")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "beta", "k-2", impl.UsageEncrypt, 1, impl.KeyStateActive)

	id := mustManifest(t, g, scope([]string{"alpha", "beta"}, []string{impl.UsageEncrypt}))
	if err := g.Seal(id); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	mustKey(t, g, "alpha", "k-3", impl.UsageEncrypt, 1, impl.KeyStateActive)

	beforeEntries := g.Entries(id)
	beforeDigest, err := g.Digest(id)
	if err != nil {
		t.Fatalf("Digest failed: %v", err)
	}
	beforeEvents := g.AuditEvents(id)
	beforeStats := g.Stats()

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	if err := g.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidManifest", err)
	}
	if entries := g.Entries(id); !reflect.DeepEqual(entries, beforeEntries) {
		t.Fatalf("entries after a rejected Restore = %+v, want %+v", entries, beforeEntries)
	}
	if digest, err := g.Digest(id); err != nil || digest != beforeDigest {
		t.Fatalf("digest after a rejected Restore = (%q, %v), want %q", digest, err, beforeDigest)
	}

	restored := newGuard(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if entries := restored.Entries(id); !reflect.DeepEqual(entries, beforeEntries) {
		t.Fatalf("restored entries = %+v, want %+v", entries, beforeEntries)
	}
	if digest, err := restored.Digest(id); err != nil || digest != beforeDigest {
		t.Fatalf("restored digest = (%q, %v), want %q", digest, err, beforeDigest)
	}
	if events := restored.AuditEvents(id); !reflect.DeepEqual(events, beforeEvents) {
		t.Fatalf("restored audit events = %+v, want %+v", events, beforeEvents)
	}
	if stats := restored.Stats(); !reflect.DeepEqual(stats, beforeStats) {
		t.Fatalf("restored stats = %+v, want %+v", stats, beforeStats)
	}
	if err := restored.AddEntry(id, impl.KeyRef{Tenant: "alpha", KeyID: "k-3", Usage: impl.UsageEncrypt, Version: 1}); !errors.Is(err, impl.ErrManifestSealed) {
		t.Fatalf("AddEntry on the restored sealed manifest error = %v, want ErrManifestSealed", err)
	}

	second := mustManifest(t, restored, scope([]string{"alpha", "beta"}, []string{impl.UsageEncrypt}))
	if second == id {
		t.Fatalf("restored guard reused the manifest identifier %q", id)
	}
	if entries := restored.Entries(second); len(entries) != 3 {
		t.Fatalf("manifest after Restore has %d entries (%+v), want the three restored key versions", len(entries), entries)
	}
}

func TestConcurrentNarrowScopeReadersSeeWholeSets(t *testing.T) {
	g := newGuard(t)
	mustTenant(t, g, "alpha")
	mustTenant(t, g, "beta")
	mustKey(t, g, "alpha", "k-1", impl.UsageEncrypt, 1, impl.KeyStateActive)
	mustKey(t, g, "beta", "k-2", impl.UsageEncrypt, 1, impl.KeyStateActive)

	id := mustManifest(t, g, scope([]string{"alpha", "beta"}, []string{impl.UsageEncrypt}))
	if err := g.Seal(id); err != nil {
		t.Fatalf("Seal failed: %v", err)
	}

	const readers = 8
	const loops = 100
	start := make(chan struct{})
	observations := make(chan []impl.KeyRef, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				entries := g.Entries(id)
				copied := make([]impl.KeyRef, len(entries))
				copy(copied, entries)
				observations <- copied
			}
		}()
	}
	close(start)
	narrowErr := g.NarrowScope(id, scope([]string{"alpha"}, []string{impl.UsageEncrypt}))
	wg.Wait()
	close(observations)
	if narrowErr != nil {
		t.Fatalf("NarrowScope failed: %v", narrowErr)
	}

	wantWide := []impl.KeyRef{
		{Tenant: "alpha", KeyID: "k-1", Usage: impl.UsageEncrypt, Version: 1},
		{Tenant: "beta", KeyID: "k-2", Usage: impl.UsageEncrypt, Version: 1},
	}
	wantNarrow := []impl.KeyRef{
		{Tenant: "alpha", KeyID: "k-1", Usage: impl.UsageEncrypt, Version: 1},
	}
	seen := 0
	for observed := range observations {
		seen++
		switch {
		case reflect.DeepEqual(observed, wantWide):
		case reflect.DeepEqual(observed, wantNarrow):
		default:
			t.Fatalf("observed a torn entry set %+v, want either %+v or %+v", observed, wantWide, wantNarrow)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d entry sets, want %d", seen, readers*loops)
	}
	if entries := g.Entries(id); !reflect.DeepEqual(entries, wantNarrow) {
		t.Fatalf("final entries = %+v, want %+v", entries, wantNarrow)
	}
	if err := g.Verify(id); err != nil {
		t.Fatalf("Verify after concurrent narrowing failed: %v", err)
	}
}
