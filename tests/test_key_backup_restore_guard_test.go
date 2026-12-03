package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-09"
)

var (
	keyAlpha = impl.KeyRef{KeyID: "alpha-key", Version: 2}
	keyBeta  = impl.KeyRef{KeyID: "beta-key", Version: 1}
)

func newGuard(t *testing.T) *impl.KeyBackupRestoreGuard {
	t.Helper()
	g := impl.NewKeyBackupRestoreGuard()
	if g == nil {
		t.Fatal("NewKeyBackupRestoreGuard returned nil")
	}
	return g
}

func sealManifest(t *testing.T, g *impl.KeyBackupRestoreGuard, manifestID, tenant, purpose string, refs ...impl.KeyRef) string {
	t.Helper()
	digest, err := g.SealManifest(manifestID, tenant, purpose, refs)
	if err != nil {
		t.Fatalf("SealManifest(%q, %q, %q) failed: %v", manifestID, tenant, purpose, err)
	}
	return digest
}

func issueGrant(t *testing.T, g *impl.KeyBackupRestoreGuard, manifestID, tenant, purpose string, expiresTick int) string {
	t.Helper()
	grantID, err := g.IssueGrant(manifestID, tenant, purpose, expiresTick)
	if err != nil {
		t.Fatalf("IssueGrant(%q, %q, %q, %d) failed: %v", manifestID, tenant, purpose, expiresTick, err)
	}
	return grantID
}

func mustView(t *testing.T, g *impl.KeyBackupRestoreGuard, ref impl.KeyRef) impl.KeyView {
	t.Helper()
	view, err := g.GetKey(ref)
	if err != nil {
		t.Fatalf("GetKey(%s/%d) failed: %v", ref.KeyID, ref.Version, err)
	}
	return view
}

func TestSealManifestKeepsDigestStableAcrossOrder(t *testing.T) {
	g := newGuard(t)
	grace := impl.KeyRef{KeyID: "gamma-key", Version: 3, State: impl.KeyGrace}
	digest := sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha, grace)
	if digest == "" {
		t.Fatal("SealManifest returned an empty digest")
	}

	again := sealManifest(t, g, "mf-1", "tenant-a", "snapshot", grace, keyAlpha)
	if again != digest {
		t.Fatalf("repeated seal digest = %q, want the fixed digest %q", again, digest)
	}

	view := mustView(t, g, keyAlpha)
	if view.Tenant != "tenant-a" || view.Purpose != "snapshot" {
		t.Fatalf("key view = %+v, want tenant-a/snapshot", view)
	}
	stats := g.Stats()
	if stats.Manifests != 1 || stats.Keys != 2 {
		t.Fatalf("Stats after one seal = %+v, want one manifest and two key versions", stats)
	}
}

func TestSealManifestRejectsBlankManifestTenantOrEmptySet(t *testing.T) {
	g := newGuard(t)
	if _, err := g.SealManifest("", "tenant-a", "snapshot", []impl.KeyRef{keyAlpha}); !errors.Is(err, impl.ErrManifestNotFound) {
		t.Fatalf("seal with a blank manifest identity error = %v, want ErrManifestNotFound", err)
	}
	if _, err := g.SealManifest("mf-1", "", "snapshot", []impl.KeyRef{keyAlpha}); !errors.Is(err, impl.ErrManifestNotFound) {
		t.Fatalf("seal with a blank tenant error = %v, want ErrManifestNotFound", err)
	}
	if _, err := g.SealManifest("mf-1", "tenant-a", "snapshot", nil); !errors.Is(err, impl.ErrManifestNotFound) {
		t.Fatalf("seal with an empty key set error = %v, want ErrManifestNotFound", err)
	}

	stats := g.Stats()
	if stats.Manifests != 0 || stats.Keys != 0 {
		t.Fatalf("Stats after rejected seals = %+v, want no manifests and no key versions", stats)
	}
	if _, err := g.GetKey(keyAlpha); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("GetKey after rejected seals error = %v, want ErrKeyNotFound", err)
	}
}

func TestIssueGrantRequiresMatchingManifestTenantPurpose(t *testing.T) {
	g := newGuard(t)
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha, keyBeta)

	if _, err := g.IssueGrant("mf-missing", "tenant-a", "snapshot", 100); !errors.Is(err, impl.ErrManifestNotFound) {
		t.Fatalf("IssueGrant on an unknown manifest error = %v, want ErrManifestNotFound", err)
	}
	if _, err := g.IssueGrant("mf-1", "tenant-b", "snapshot", 100); !errors.Is(err, impl.ErrGrantMismatch) {
		t.Fatalf("IssueGrant with a foreign tenant error = %v, want ErrGrantMismatch", err)
	}
	if _, err := g.IssueGrant("mf-1", "tenant-a", "rotation", 100); !errors.Is(err, impl.ErrGrantMismatch) {
		t.Fatalf("IssueGrant with a foreign purpose error = %v, want ErrGrantMismatch", err)
	}

	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 100)
	if grantID == "" {
		t.Fatal("IssueGrant returned an empty grant identity")
	}
	if stats := g.Stats(); stats.Grants != 1 {
		t.Fatalf("Stats after IssueGrant = %+v, want one grant", stats)
	}
}

func TestRestoreRejectsForeignGrantAndForeignRefs(t *testing.T) {
	g := newGuard(t)
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha)
	sealManifest(t, g, "mf-2", "tenant-a", "snapshot", keyBeta)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 100)

	if _, err := g.Restore("grant-missing", []impl.KeyRef{keyAlpha}, 10); !errors.Is(err, impl.ErrGrantMismatch) {
		t.Fatalf("Restore with an unknown grant error = %v, want ErrGrantMismatch", err)
	}
	if _, err := g.Restore(grantID, []impl.KeyRef{keyBeta}, 10); !errors.Is(err, impl.ErrGrantMismatch) {
		t.Fatalf("Restore with a version outside the granted manifest error = %v, want ErrGrantMismatch", err)
	}

	if stats := g.Stats(); stats.Restores != 0 {
		t.Fatalf("Stats after rejected restores = %+v, want no counted restore", stats)
	}
	view := mustView(t, g, keyAlpha)
	if view.RestoredAt != -1 {
		t.Fatalf("key %s/%d restored at %d, want it untouched", keyAlpha.KeyID, keyAlpha.Version, view.RestoredAt)
	}
}

func TestRestoreRejectsExpiredGrant(t *testing.T) {
	g := newGuard(t)
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 50)

	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha}, 49); err != nil {
		t.Fatalf("Restore before the expiry failed: %v", err)
	}
	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha}, 50); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Restore at the expiry tick error = %v, want ErrGrantExpired", err)
	}
	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha}, 51); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Restore past the expiry tick error = %v, want ErrGrantExpired", err)
	}

	if stats := g.Stats(); stats.Restores != 1 {
		t.Fatalf("Stats after one accepted and two expired attempts = %+v, want one counted restore", stats)
	}
	events := g.AuditEvents()
	if len(events) != 3 {
		t.Fatalf("audit events = %d, want one event per restore attempt (3)", len(events))
	}
	if events[1].Result != impl.AuditResultDeniedExpired || events[2].Result != impl.AuditResultDeniedExpired {
		t.Fatalf("expired attempt results = %q/%q, want %q", events[1].Result, events[2].Result, impl.AuditResultDeniedExpired)
	}
}

func TestRestoreKeepsActiveAndGraceKeysUsable(t *testing.T) {
	g := newGuard(t)
	grace := impl.KeyRef{KeyID: "gamma-key", Version: 3, State: impl.KeyGrace}
	digest := sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha, grace)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)

	result, err := g.Restore(grantID, []impl.KeyRef{grace, keyAlpha}, 10)
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if result.Restored != 2 || len(result.Refs) != 2 {
		t.Fatalf("restore result = %+v, want two restored versions", result)
	}
	if result.Digest != digest || result.ManifestID != "mf-1" {
		t.Fatalf("restore result = %+v, want manifest mf-1 at digest %q", result, digest)
	}

	active := mustView(t, g, keyAlpha)
	if active.State != impl.KeyActive || !active.Available || active.RestoredAt != 10 {
		t.Fatalf("active view after restore = %+v, want available active at tick 10", active)
	}
	soft := mustView(t, g, grace)
	if soft.State != impl.KeyGrace || !soft.Available || soft.RestoredAt != 10 {
		t.Fatalf("grace view after restore = %+v, want available grace at tick 10", soft)
	}

	stats := g.Stats()
	if stats.Active != 1 || stats.Grace != 1 || stats.Restores != 1 {
		t.Fatalf("Stats after restore = %+v, want one active, one grace and one restore", stats)
	}
}

func TestRestoreKeepsRetiredKeyRetired(t *testing.T) {
	g := newGuard(t)
	retired := impl.KeyRef{KeyID: "delta-key", Version: 4, State: impl.KeyRetired}
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", retired)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)

	if _, err := g.Restore(grantID, []impl.KeyRef{retired}, 20); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view := mustView(t, g, retired)
	if view.State != impl.KeyRetired {
		t.Fatalf("retired view after restore = %+v, want state %q", view, impl.KeyRetired)
	}
	if view.Available {
		t.Fatalf("retired view after restore = %+v, want it unavailable", view)
	}
	if view.RestoredAt != 20 {
		t.Fatalf("restored tick = %d, want 20", view.RestoredAt)
	}
	stats := g.Stats()
	if stats.Retired != 1 || stats.Active != 0 || stats.Restores != 1 {
		t.Fatalf("Stats after retired restore = %+v, want one retired version and one restore", stats)
	}
}

func TestDestroyedKeyBlocksWholeRestore(t *testing.T) {
	g := newGuard(t)
	digest := sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha, keyBeta)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)
	if err := g.Destroy(keyBeta); err != nil {
		t.Fatalf("Destroy failed: %v", err)
	}

	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha, keyBeta}, 10); !errors.Is(err, impl.ErrKeyDestroyed) {
		t.Fatalf("Restore of a set holding a destroyed version error = %v, want ErrKeyDestroyed", err)
	}

	alpha := mustView(t, g, keyAlpha)
	if alpha.State != impl.KeyActive || alpha.RestoredAt != -1 {
		t.Fatalf("alpha view after rejected restore = %+v, want an untouched active version", alpha)
	}
	beta := mustView(t, g, keyBeta)
	if beta.State != impl.KeyDestroyed || beta.Available {
		t.Fatalf("beta view after rejected restore = %+v, want a destroyed unavailable version", beta)
	}
	stats := g.Stats()
	if stats.Restores != 0 || stats.Destroyed != 1 || stats.Active != 1 {
		t.Fatalf("Stats after rejected restore = %+v, want no restore and no state change", stats)
	}

	events := g.AuditEvents()
	if len(events) != 1 {
		t.Fatalf("audit events = %d, want one trace for the denied attempt", len(events))
	}
	last := events[0]
	if last.Kind != impl.AuditKindRestore || last.Result != impl.AuditResultDeniedDestroyed {
		t.Fatalf("denied event = %+v, want a restore event with result %q", last, impl.AuditResultDeniedDestroyed)
	}
	if last.GrantID != grantID || last.ManifestDigest != digest || last.Tick != 10 {
		t.Fatalf("denied event = %+v, want grant %q at digest %q and tick 10", last, grantID, digest)
	}
}

func TestRevokedKeyMovesToQuarantineAndDeniesRestore(t *testing.T) {
	g := newGuard(t)
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha, keyBeta)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)
	if err := g.Revoke(keyBeta); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}

	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha, keyBeta}, 15); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("Restore of a set holding a revoked version error = %v, want ErrKeyRevoked", err)
	}

	beta := mustView(t, g, keyBeta)
	if beta.State != impl.KeyQuarantined {
		t.Fatalf("revoked version after a restore attempt = %+v, want state %q", beta, impl.KeyQuarantined)
	}
	if beta.Available {
		t.Fatalf("quarantined version = %+v, want it unavailable", beta)
	}
	alpha := mustView(t, g, keyAlpha)
	if alpha.State != impl.KeyActive || alpha.RestoredAt != -1 {
		t.Fatalf("alpha view after the denied set = %+v, want an untouched active version", alpha)
	}

	stats := g.Stats()
	if stats.Quarantined != 1 || stats.Revoked != 0 || stats.Restores != 0 {
		t.Fatalf("Stats after the denied set = %+v, want one quarantined version and no restore", stats)
	}

	events := g.AuditEvents()
	if len(events) != 2 {
		t.Fatalf("audit events = %d, want a quarantine event and a denied attempt", len(events))
	}
	if events[0].Kind != impl.AuditKindQuarantine || events[0].Ref.KeyID != keyBeta.KeyID || events[0].Ref.Version != keyBeta.Version {
		t.Fatalf("quarantine event = %+v, want it recorded for %s/%d", events[0], keyBeta.KeyID, keyBeta.Version)
	}
	if events[1].Kind != impl.AuditKindRestore || events[1].Result != impl.AuditResultDeniedRevoked {
		t.Fatalf("denied attempt event = %+v, want a restore event with result %q", events[1], impl.AuditResultDeniedRevoked)
	}
}

func TestReleaseQuarantineReturnsKeyToRevoked(t *testing.T) {
	g := newGuard(t)
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)
	if err := g.Revoke(keyAlpha); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha}, 5); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("Restore of a revoked version error = %v, want ErrKeyRevoked", err)
	}

	if err := g.ReleaseQuarantine(keyAlpha); err != nil {
		t.Fatalf("ReleaseQuarantine failed: %v", err)
	}
	view := mustView(t, g, keyAlpha)
	if view.State != impl.KeyRevoked {
		t.Fatalf("released version = %+v, want state %q", view, impl.KeyRevoked)
	}
	if view.Available {
		t.Fatalf("released version = %+v, want it unavailable", view)
	}
	events := g.AuditEvents()
	release := events[len(events)-1]
	if release.Kind != impl.AuditKindRelease || release.Result != impl.AuditResultReleased {
		t.Fatalf("release event = %+v, want kind %q with result %q", release, impl.AuditKindRelease, impl.AuditResultReleased)
	}

	if err := g.ReleaseQuarantine(keyAlpha); !errors.Is(err, impl.ErrRestoreDenied) {
		t.Fatalf("ReleaseQuarantine on a revoked version error = %v, want ErrRestoreDenied", err)
	}
	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha}, 6); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("Restore after release error = %v, want ErrKeyRevoked", err)
	}
	events = g.AuditEvents()
	if events[len(events)-2].Kind != impl.AuditKindQuarantine || events[len(events)-1].Result != impl.AuditResultDeniedRevoked {
		t.Fatalf("audit tail after the second denial = %+v, want quarantine then a denied restore", events[len(events)-2:])
	}
}

func TestRestoreRejectsEmptyRequestSet(t *testing.T) {
	g := newGuard(t)
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)

	if _, err := g.Restore(grantID, nil, 10); !errors.Is(err, impl.ErrRestoreDenied) {
		t.Fatalf("Restore with an empty set error = %v, want ErrRestoreDenied", err)
	}
	if stats := g.Stats(); stats.Restores != 0 {
		t.Fatalf("Stats after an empty request = %+v, want no restore", stats)
	}
	events := g.AuditEvents()
	if len(events) != 1 || events[0].Result != impl.AuditResultDeniedEmpty {
		t.Fatalf("audit events after an empty request = %+v, want one %q trace", events, impl.AuditResultDeniedEmpty)
	}
}

func TestPartialSetIsRolledBack(t *testing.T) {
	g := newGuard(t)
	digest := sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha, keyBeta)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)

	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha}, 10); !errors.Is(err, impl.ErrPartialRestore) {
		t.Fatalf("Restore of a subset error = %v, want ErrPartialRestore", err)
	}
	for _, ref := range []impl.KeyRef{keyAlpha, keyBeta} {
		view := mustView(t, g, ref)
		if view.RestoredAt != -1 {
			t.Fatalf("version %s/%d restored at %d after a rolled back set, want it untouched", ref.KeyID, ref.Version, view.RestoredAt)
		}
	}
	if stats := g.Stats(); stats.Restores != 0 {
		t.Fatalf("Stats after a rolled back set = %+v, want no restore", stats)
	}
	events := g.AuditEvents()
	if len(events) != 1 || events[0].Result != impl.AuditResultDeniedPartial || events[0].ManifestDigest != digest {
		t.Fatalf("audit events after a rolled back set = %+v, want one %q trace at digest %q", events, impl.AuditResultDeniedPartial, digest)
	}

	result, err := g.Restore(grantID, []impl.KeyRef{keyBeta, keyAlpha}, 11)
	if err != nil {
		t.Fatalf("Restore of the full set after a rollback failed: %v", err)
	}
	if result.Restored != 2 {
		t.Fatalf("restored count = %d, want 2", result.Restored)
	}
	if stats := g.Stats(); stats.Restores != 1 {
		t.Fatalf("Stats after the full set = %+v, want one restore", stats)
	}
}

func TestSnapshotRestoreRoundTripKeepsStateAndAuditOrder(t *testing.T) {
	g := newGuard(t)
	grace := impl.KeyRef{KeyID: "gamma-key", Version: 1, State: impl.KeyGrace}
	retired := impl.KeyRef{KeyID: "delta-key", Version: 1, State: impl.KeyRetired}
	zeta := impl.KeyRef{KeyID: "zeta-key", Version: 1}
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha, grace, retired)
	grantMain := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)
	if _, err := g.Restore(grantMain, []impl.KeyRef{keyAlpha, grace, retired}, 10); err != nil {
		t.Fatalf("main Restore failed: %v", err)
	}
	sealManifest(t, g, "mf-2", "tenant-a", "snapshot", keyBeta)
	grantQuarantine := issueGrant(t, g, "mf-2", "tenant-a", "snapshot", 500)
	if err := g.Revoke(keyBeta); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if _, err := g.Restore(grantQuarantine, []impl.KeyRef{keyBeta}, 20); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("quarantining Restore error = %v, want ErrKeyRevoked", err)
	}
	sealManifest(t, g, "mf-3", "tenant-a", "snapshot", zeta)
	if err := g.Destroy(zeta); err != nil {
		t.Fatalf("Destroy failed: %v", err)
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newGuard(t)
	if err := restored.RestoreState(data); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored Stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	refs := []impl.KeyRef{keyAlpha, grace, retired, keyBeta, zeta}
	for _, ref := range refs {
		want := mustView(t, g, ref)
		got := mustView(t, restored, ref)
		if got != want {
			t.Fatalf("view of %s/%d after snapshot round trip = %+v, want %+v", ref.KeyID, ref.Version, got, want)
		}
	}
	wantEvents := g.AuditEvents()
	gotEvents := restored.AuditEvents()
	if len(gotEvents) != len(wantEvents) {
		t.Fatalf("restored audit events = %d, want %d", len(gotEvents), len(wantEvents))
	}
	for i := range wantEvents {
		if gotEvents[i] != wantEvents[i] {
			t.Fatalf("audit event %d after round trip = %+v, want %+v", i, gotEvents[i], wantEvents[i])
		}
	}

	if _, err := restored.Restore(grantMain, []impl.KeyRef{keyAlpha, grace, retired}, 30); err != nil {
		t.Fatalf("Restore on the restored guard failed: %v", err)
	}
	tail := restored.AuditEvents()
	if last := tail[len(tail)-1]; last.Seq != len(wantEvents)+1 || last.Result != impl.AuditResultAllowed {
		t.Fatalf("event after a restored guard = %+v, want sequence %d with result %q", last, len(wantEvents)+1, impl.AuditResultAllowed)
	}
}

func TestRestoreStateRejectsBadPayload(t *testing.T) {
	g := newGuard(t)
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)
	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha}, 10); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	before := g.Stats()
	beforeView := mustView(t, g, keyAlpha)
	beforeEvents := len(g.AuditEvents())

	for _, payload := range [][]byte{[]byte("{not-json"), []byte(""), []byte("[]")} {
		if err := g.RestoreState(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("RestoreState(%q) error = %v, want ErrInvalidSnapshot", string(payload), err)
		}
	}

	if g.Stats() != before {
		t.Fatalf("Stats after rejected snapshots = %+v, want %+v", g.Stats(), before)
	}
	if view := mustView(t, g, keyAlpha); view != beforeView {
		t.Fatalf("key view after rejected snapshots = %+v, want %+v", view, beforeView)
	}
	if len(g.AuditEvents()) != beforeEvents {
		t.Fatalf("audit events after rejected snapshots = %d, want %d", len(g.AuditEvents()), beforeEvents)
	}
	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha}, 11); err != nil {
		t.Fatalf("Restore after rejected snapshots failed: %v", err)
	}
}

func TestQuarantineTransitionIsAtomicForConcurrentReaders(t *testing.T) {
	g := newGuard(t)
	sealManifest(t, g, "mf-1", "tenant-a", "snapshot", keyAlpha, keyBeta)
	grantID := issueGrant(t, g, "mf-1", "tenant-a", "snapshot", 500)
	if err := g.Revoke(keyBeta); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}

	const readers = 4
	const loops = 200
	start := make(chan struct{})
	observed := make(chan string, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				view, err := g.GetKey(keyBeta)
				if err != nil {
					observed <- "error: " + err.Error()
					continue
				}
				observed <- view.State
				runtime.Gosched()
			}
		}()
	}
	close(start)

	if _, err := g.Restore(grantID, []impl.KeyRef{keyAlpha, keyBeta}, 10); !errors.Is(err, impl.ErrKeyRevoked) {
		t.Fatalf("Restore with a revoked version error = %v, want ErrKeyRevoked", err)
	}
	wg.Wait()
	close(observed)

	seen := 0
	for state := range observed {
		seen++
		if state != impl.KeyRevoked && state != impl.KeyQuarantined {
			t.Fatalf("reader observed state %q, want only %q or %q", state, impl.KeyRevoked, impl.KeyQuarantined)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d states, want %d", seen, readers*loops)
	}
	view := mustView(t, g, keyBeta)
	if view.State != impl.KeyQuarantined {
		t.Fatalf("final view = %+v, want state %q", view, impl.KeyQuarantined)
	}
	if stats := g.Stats(); stats.Quarantined != 1 || stats.Restores != 0 {
		t.Fatalf("Stats after the concurrent attempt = %+v, want one quarantined version and no restore", stats)
	}
}
