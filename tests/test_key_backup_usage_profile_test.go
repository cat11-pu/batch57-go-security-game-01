package task

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-08"
)

func newProfile(t *testing.T) *impl.KeyBackupUsageProfile {
	t.Helper()
	k := impl.NewKeyBackupUsageProfile()
	if k == nil {
		t.Fatal("NewKeyBackupUsageProfile returned nil")
	}
	return k
}

func mustRegister(t *testing.T, k *impl.KeyBackupUsageProfile, keyID string, version int, usages ...string) {
	t.Helper()
	if err := k.RegisterVersion(keyID, version, usages); err != nil {
		t.Fatalf("RegisterVersion(%q, %d, %v) failed: %v", keyID, version, usages, err)
	}
}

func mustProfile(t *testing.T, k *impl.KeyBackupUsageProfile, keyID string, version int) []string {
	t.Helper()
	got, err := k.UsageProfile(keyID, version)
	if err != nil {
		t.Fatalf("UsageProfile(%q, %d) failed: %v", keyID, version, err)
	}
	return got
}

func mustManifest(t *testing.T, k *impl.KeyBackupUsageProfile, scope ...string) impl.Manifest {
	t.Helper()
	m, err := k.CreateManifest(scope)
	if err != nil {
		t.Fatalf("CreateManifest(%v) failed: %v", scope, err)
	}
	if m.ManifestID == "" {
		t.Fatalf("CreateManifest(%v) returned an empty manifest number", scope)
	}
	return m
}

func sameRefs(a, b []impl.KeyRef) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].KeyID != b[i].KeyID || a[i].Version != b[i].Version {
			return false
		}
	}
	return true
}

func TestRegisterNormalizesUsageVocabulary(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-one", 1, " Encrypt ", "DECRYPT", "derive", " derive ", "Wrap")
	if got, want := mustProfile(t, k, "k-one", 1), []string{"decrypt", "derive", "encrypt", "wrap"}; !slices.Equal(got, want) {
		t.Fatalf("UsageProfile(k-one, 1) = %v, want %v", got, want)
	}

	mustRegister(t, k, "k-two", 1, "unwrap")
	if got, want := mustProfile(t, k, "k-two", 1), []string{"unwrap"}; !slices.Equal(got, want) {
		t.Fatalf("UsageProfile(k-two, 1) = %v, want %v", got, want)
	}

	stats := k.Stats()
	if stats.Keys != 2 || stats.Versions != 2 {
		t.Fatalf("Stats after two registrations = %+v, want two keys with two versions", stats)
	}
}

func TestRegisterRejectsUnknownUsageAtomically(t *testing.T) {
	k := newProfile(t)
	if err := k.RegisterVersion("k-one", 1, []string{"encrypt", "rotate"}); !errors.Is(err, impl.ErrUsageUnknown) {
		t.Fatalf("RegisterVersion with an unknown usage error = %v, want ErrUsageUnknown", err)
	}
	if _, err := k.UsageProfile("k-one", 1); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("UsageProfile after a rejected registration error = %v, want ErrKeyNotFound", err)
	}
	if stats := k.Stats(); stats.Keys != 0 || stats.Versions != 0 || stats.Audit != 0 {
		t.Fatalf("Stats after a rejected registration = %+v, want an empty table", stats)
	}

	mustRegister(t, k, "k-one", 1, "encrypt")
	if err := k.RegisterVersion("k-one", 2, []string{"wrap", "rotate"}); !errors.Is(err, impl.ErrUsageUnknown) {
		t.Fatalf("RegisterVersion of a second version with an unknown usage error = %v, want ErrUsageUnknown", err)
	}
	if _, err := k.UsageProfile("k-one", 2); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("UsageProfile of the rejected second version error = %v, want ErrKeyNotFound", err)
	}
	mustRegister(t, k, "k-one", 2, "derive")
	if got, want := mustProfile(t, k, "k-one", 2), []string{"derive"}; !slices.Equal(got, want) {
		t.Fatalf("UsageProfile(k-one, 2) = %v, want %v", got, want)
	}
}

func TestProfileIsImmutableAcrossReRegistration(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-one", 1, "encrypt", "wrap")
	before := mustProfile(t, k, "k-one", 1)

	if err := k.RegisterVersion("k-one", 1, []string{"wrap", "encrypt"}); err != nil {
		t.Fatalf("re-registering the same usage set failed: %v", err)
	}
	if stats := k.Stats(); stats.Versions != 1 {
		t.Fatalf("Stats after an idempotent registration = %+v, want one version", stats)
	}
	if got := mustProfile(t, k, "k-one", 1); !slices.Equal(got, before) {
		t.Fatalf("UsageProfile changed after an idempotent registration: %v, want %v", got, before)
	}

	if err := k.RegisterVersion("k-one", 1, []string{"encrypt"}); !errors.Is(err, impl.ErrProfileConflict) {
		t.Fatalf("re-registering a different usage set error = %v, want ErrProfileConflict", err)
	}
	if got, want := mustProfile(t, k, "k-one", 1), []string{"encrypt", "wrap"}; !slices.Equal(got, want) {
		t.Fatalf("UsageProfile after a conflicting registration = %v, want the untouched %v", got, want)
	}
}

func TestNewVersionMustExceedHighest(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-one", 1, "encrypt")
	mustRegister(t, k, "k-one", 5, "wrap")

	if err := k.RegisterVersion("k-one", 3, []string{"derive"}); !errors.Is(err, impl.ErrDuplicateVersion) {
		t.Fatalf("RegisterVersion below the highest version error = %v, want ErrDuplicateVersion", err)
	}
	if _, err := k.UsageProfile("k-one", 3); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("UsageProfile of the rejected version error = %v, want ErrKeyNotFound", err)
	}
	if err := k.RegisterVersion("k-one", 5, []string{"derive"}); !errors.Is(err, impl.ErrProfileConflict) {
		t.Fatalf("RegisterVersion of an existing version with another profile error = %v, want ErrProfileConflict", err)
	}

	mustRegister(t, k, "k-one", 6, "derive")
	stats := k.Stats()
	if stats.Keys != 1 || stats.Versions != 3 {
		t.Fatalf("Stats after three accepted versions = %+v, want one key with three versions", stats)
	}
}

func TestUsageProfileUnknownKeyOrVersion(t *testing.T) {
	k := newProfile(t)
	if _, err := k.UsageProfile("k-missing", 1); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("UsageProfile of an unknown key error = %v, want ErrKeyNotFound", err)
	}
	mustRegister(t, k, "k-one", 1, "encrypt")
	if _, err := k.UsageProfile("k-other", 1); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("UsageProfile of a second unknown key error = %v, want ErrKeyNotFound", err)
	}
	if _, err := k.UsageProfile("k-one", 2); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("UsageProfile of an unknown version error = %v, want ErrKeyNotFound", err)
	}
	if got, want := mustProfile(t, k, "k-one", 1), []string{"encrypt"}; !slices.Equal(got, want) {
		t.Fatalf("UsageProfile(k-one, 1) = %v, want %v", got, want)
	}
}

func TestRegisterAuditRecordsFullUsageSet(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-one", 1, "encrypt", "unwrap")
	mustRegister(t, k, "k-two", 3, "derive")

	events := k.AuditEvents()
	if len(events) != 2 {
		t.Fatalf("AuditEvents after two registrations = %d entries, want 2", len(events))
	}
	if events[0].KeyID != "k-one" || events[0].Version != 1 {
		t.Fatalf("first audit event = %+v, want k-one at version 1", events[0])
	}
	if want := []string{"encrypt", "unwrap"}; !slices.Equal(events[0].Usages, want) {
		t.Fatalf("first audit usages = %v, want the complete %v", events[0].Usages, want)
	}
	if events[1].KeyID != "k-two" || events[1].Version != 3 {
		t.Fatalf("second audit event = %+v, want k-two at version 3", events[1])
	}
	if want := []string{"derive"}; !slices.Equal(events[1].Usages, want) {
		t.Fatalf("second audit usages = %v, want %v", events[1].Usages, want)
	}
	if events[1].Seq <= events[0].Seq {
		t.Fatalf("audit sequence numbers = %d then %d, want a strict increase", events[0].Seq, events[1].Seq)
	}
}

func TestCreateManifestSelectsMatchingVersions(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-alpha", 1, "encrypt")
	mustRegister(t, k, "k-alpha", 2, "derive")
	mustRegister(t, k, "k-beta", 2, "wrap")
	mustRegister(t, k, "k-gamma", 1, "derive")

	first := mustManifest(t, k, "wrap", "encrypt")
	if len(first.Entries) != 2 {
		t.Fatalf("manifest entries = %d (%+v), want 2", len(first.Entries), first.Entries)
	}
	if first.Entries[0].KeyID != "k-alpha" || first.Entries[0].Version != 1 {
		t.Fatalf("first entry = %+v, want k-alpha at version 1", first.Entries[0])
	}
	if first.Entries[1].KeyID != "k-beta" || first.Entries[1].Version != 2 {
		t.Fatalf("second entry = %+v, want k-beta at version 2", first.Entries[1])
	}
	if want := []string{"encrypt", "wrap"}; !slices.Equal(first.Usages, want) {
		t.Fatalf("manifest usages = %v, want %v", first.Usages, want)
	}
	if stats := k.Stats(); stats.Manifests != 1 {
		t.Fatalf("Stats after one manifest = %+v, want one manifest", stats)
	}

	second := mustManifest(t, k, "derive")
	if len(second.Entries) != 2 {
		t.Fatalf("second manifest entries = %d (%+v), want 2", len(second.Entries), second.Entries)
	}
	if second.Entries[0].KeyID != "k-alpha" || second.Entries[0].Version != 2 {
		t.Fatalf("second manifest first entry = %+v, want k-alpha at version 2", second.Entries[0])
	}
	if second.Entries[1].KeyID != "k-gamma" || second.Entries[1].Version != 1 {
		t.Fatalf("second manifest second entry = %+v, want k-gamma at version 1", second.Entries[1])
	}
	if second.ManifestID == first.ManifestID {
		t.Fatalf("two manifests share the number %q", first.ManifestID)
	}
	if stats := k.Stats(); stats.Manifests != 2 {
		t.Fatalf("Stats after two manifests = %+v, want two manifests", stats)
	}
}

func TestCreateManifestRejectsEmptyScope(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-one", 1, "encrypt")

	if _, err := k.CreateManifest(nil); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("CreateManifest(nil) error = %v, want ErrInvalidManifest", err)
	}
	if _, err := k.CreateManifest([]string{}); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("CreateManifest with an empty scope error = %v, want ErrInvalidManifest", err)
	}
	if stats := k.Stats(); stats.Manifests != 0 {
		t.Fatalf("Stats after rejected manifests = %+v, want no manifest", stats)
	}
}

func TestCreateManifestRejectsUnknownScopeUsage(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-one", 1, "encrypt")

	if _, err := k.CreateManifest([]string{"encrypt", "rotate"}); !errors.Is(err, impl.ErrUsageUnknown) {
		t.Fatalf("CreateManifest with an unknown scope usage error = %v, want ErrUsageUnknown", err)
	}
	if stats := k.Stats(); stats.Manifests != 0 {
		t.Fatalf("Stats after a rejected scope = %+v, want no manifest", stats)
	}
}

func TestMatchKeysStableOrderAndNoSideEffects(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-bravo", 2, "encrypt")
	mustRegister(t, k, "k-alpha", 1, "encrypt")
	mustRegister(t, k, "k-alpha", 3, "wrap")
	mustRegister(t, k, "k-charlie", 1, "derive")

	refs, err := k.MatchKeys([]string{"wrap", "encrypt"})
	if err != nil {
		t.Fatalf("MatchKeys failed: %v", err)
	}
	want := []impl.KeyRef{
		{KeyID: "k-alpha", Version: 1},
		{KeyID: "k-alpha", Version: 3},
		{KeyID: "k-bravo", Version: 2},
	}
	if !sameRefs(refs, want) {
		t.Fatalf("MatchKeys = %+v, want %v in key and version order", refs, want)
	}

	again, err := k.MatchKeys([]string{"encrypt", "wrap"})
	if err != nil {
		t.Fatalf("repeated MatchKeys failed: %v", err)
	}
	if !sameRefs(again, refs) {
		t.Fatalf("repeated MatchKeys = %+v, want the stable result %+v", again, refs)
	}
	if stats := k.Stats(); stats.Manifests != 0 {
		t.Fatalf("Stats after MatchKeys = %+v, want no manifest", stats)
	}

	derived, err := k.MatchKeys([]string{"derive"})
	if err != nil {
		t.Fatalf("MatchKeys for derive failed: %v", err)
	}
	if len(derived) != 1 || derived[0].KeyID != "k-charlie" || derived[0].Version != 1 {
		t.Fatalf("MatchKeys(derive) = %+v, want only k-charlie at version 1", derived)
	}
}

func TestSealIsFinalAndAuditsDigest(t *testing.T) {
	k := newProfile(t)
	if err := k.Seal("missing"); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Seal of an unknown manifest error = %v, want ErrInvalidManifest", err)
	}

	mustRegister(t, k, "k-one", 1, "encrypt")
	m := mustManifest(t, k, "encrypt")
	before := len(k.AuditEvents())
	if err := k.Seal(m.ManifestID); err != nil {
		t.Fatalf("Seal(%q) failed: %v", m.ManifestID, err)
	}
	events := k.AuditEvents()
	if len(events) != before+1 {
		t.Fatalf("AuditEvents after Seal = %d entries, want %d", len(events), before+1)
	}
	sealed := events[len(events)-1]
	if sealed.Action != impl.AuditActionSeal {
		t.Fatalf("seal audit action = %q, want %q", sealed.Action, impl.AuditActionSeal)
	}
	if sealed.ManifestID != m.ManifestID || sealed.Digest == "" {
		t.Fatalf("seal audit event = %+v, want the manifest number and a digest", sealed)
	}

	if err := k.Seal(m.ManifestID); !errors.Is(err, impl.ErrManifestSealed) {
		t.Fatalf("second Seal error = %v, want ErrManifestSealed", err)
	}
	if len(k.AuditEvents()) != len(events) {
		t.Fatalf("a rejected second Seal changed the audit trail")
	}
}

func TestRestoreRequiresSealedManifestAndKnownPurpose(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-one", 1, "encrypt")
	m := mustManifest(t, k, "encrypt")

	if _, err := k.Restore(m.ManifestID, "encrypt"); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Restore on a draft manifest error = %v, want ErrInvalidManifest", err)
	}
	if _, err := k.Restore("missing", "encrypt"); !errors.Is(err, impl.ErrInvalidManifest) {
		t.Fatalf("Restore of an unknown manifest error = %v, want ErrInvalidManifest", err)
	}

	if err := k.Seal(m.ManifestID); err != nil {
		t.Fatalf("Seal(%q) failed: %v", m.ManifestID, err)
	}
	before := len(k.AuditEvents())
	if _, err := k.Restore(m.ManifestID, ""); !errors.Is(err, impl.ErrUsageUnknown) {
		t.Fatalf("Restore with an empty purpose error = %v, want ErrUsageUnknown", err)
	}
	if _, err := k.Restore(m.ManifestID, "rotate"); !errors.Is(err, impl.ErrUsageUnknown) {
		t.Fatalf("Restore with an unknown purpose error = %v, want ErrUsageUnknown", err)
	}
	if len(k.AuditEvents()) != before {
		t.Fatalf("rejected restore requests changed the audit trail")
	}
}

func TestRestoreRejectsPurposeOutsideManifest(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-one", 1, "encrypt")
	m := mustManifest(t, k, "encrypt")
	if err := k.Seal(m.ManifestID); err != nil {
		t.Fatalf("Seal(%q) failed: %v", m.ManifestID, err)
	}

	before := len(k.AuditEvents())
	if _, err := k.Restore(m.ManifestID, "unwrap"); !errors.Is(err, impl.ErrUsageNotGranted) {
		t.Fatalf("Restore with a purpose outside the manifest error = %v, want ErrUsageNotGranted", err)
	}
	if len(k.AuditEvents()) != before {
		t.Fatalf("a rejected restore changed the audit trail")
	}

	grant, err := k.Restore(m.ManifestID, "encrypt")
	if err != nil {
		t.Fatalf("Restore(encrypt) failed: %v", err)
	}
	if grant.ManifestID != m.ManifestID || grant.Purpose != "encrypt" {
		t.Fatalf("grant = %+v, want manifest %q for purpose encrypt", grant, m.ManifestID)
	}
	if want := []string{"encrypt"}; !slices.Equal(grant.Usages, want) {
		t.Fatalf("grant usages = %v, want %v", grant.Usages, want)
	}
	events := k.AuditEvents()
	if len(events) != before+1 {
		t.Fatalf("AuditEvents after a granted restore = %d entries, want %d", len(events), before+1)
	}
	if got := events[len(events)-1]; got.Action != impl.AuditActionRestore || got.ManifestID != m.ManifestID {
		t.Fatalf("restore audit event = %+v, want a restore record for %q", got, m.ManifestID)
	}
}

func TestSnapshotRoundTripAndBadData(t *testing.T) {
	k := newProfile(t)
	mustRegister(t, k, "k-alpha", 1, "encrypt")
	mustRegister(t, k, "k-beta", 2, "wrap")
	m := mustManifest(t, k, "encrypt", "wrap")
	if err := k.Seal(m.ManifestID); err != nil {
		t.Fatalf("Seal(%q) failed: %v", m.ManifestID, err)
	}

	beforeStats := k.Stats()
	beforeAudit := len(k.AuditEvents())
	beforeMatches, err := k.MatchKeys([]string{"encrypt", "wrap"})
	if err != nil {
		t.Fatalf("MatchKeys before Snapshot failed: %v", err)
	}
	data, err := k.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	if err := k.RestoreState([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("RestoreState of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if got, want := mustProfile(t, k, "k-alpha", 1), []string{"encrypt"}; !slices.Equal(got, want) {
		t.Fatalf("UsageProfile after a rejected RestoreState = %v, want %v", got, want)
	}
	if after := k.Stats(); after != beforeStats {
		t.Fatalf("Stats after a rejected RestoreState = %+v, want %+v", after, beforeStats)
	}
	if len(k.AuditEvents()) != beforeAudit {
		t.Fatalf("audit trail after a rejected RestoreState = %d entries, want %d", len(k.AuditEvents()), beforeAudit)
	}
	afterMatches, err := k.MatchKeys([]string{"encrypt", "wrap"})
	if err != nil {
		t.Fatalf("MatchKeys after a rejected RestoreState failed: %v", err)
	}
	if !sameRefs(afterMatches, beforeMatches) {
		t.Fatalf("MatchKeys after a rejected RestoreState = %+v, want %+v", afterMatches, beforeMatches)
	}

	restored := newProfile(t)
	if err := restored.RestoreState(data); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	if got, want := mustProfile(t, restored, "k-beta", 2), []string{"wrap"}; !slices.Equal(got, want) {
		t.Fatalf("restored UsageProfile(k-beta, 2) = %v, want %v", got, want)
	}
	if stats := restored.Stats(); stats != beforeStats {
		t.Fatalf("restored Stats = %+v, want %+v", stats, beforeStats)
	}
	restoredMatches, err := restored.MatchKeys([]string{"encrypt", "wrap"})
	if err != nil {
		t.Fatalf("MatchKeys on the restored table failed: %v", err)
	}
	if !sameRefs(restoredMatches, beforeMatches) {
		t.Fatalf("restored MatchKeys = %+v, want %+v", restoredMatches, beforeMatches)
	}
	grant, err := restored.Restore(m.ManifestID, "wrap")
	if err != nil {
		t.Fatalf("Restore on the restored table failed: %v", err)
	}
	if want := []string{"wrap"}; !slices.Equal(grant.Usages, want) {
		t.Fatalf("restored grant usages = %v, want %v", grant.Usages, want)
	}
}

func TestConcurrentRegistrationsAreWhole(t *testing.T) {
	k := newProfile(t)
	const workers = 8
	start := make(chan struct{})
	failures := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			keyID := fmt.Sprintf("k-%02d", i)
			usage := impl.UsageEncrypt
			if i%2 == 1 {
				usage = impl.UsageWrap
			}
			if err := k.RegisterVersion(keyID, 1, []string{usage}); err != nil {
				failures <- fmt.Errorf("RegisterVersion(%q) failed: %w", keyID, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent registration: %v", err)
	}

	stats := k.Stats()
	if stats.Keys != workers || stats.Versions != workers {
		t.Fatalf("Stats after concurrent registrations = %+v, want %d keys with %d versions", stats, workers, workers)
	}
	for i := 0; i < workers; i++ {
		keyID := fmt.Sprintf("k-%02d", i)
		want := impl.UsageEncrypt
		if i%2 == 1 {
			want = impl.UsageWrap
		}
		got, err := k.UsageProfile(keyID, 1)
		if err != nil {
			t.Fatalf("UsageProfile(%q, 1) failed: %v", keyID, err)
		}
		if !slices.Equal(got, []string{want}) {
			t.Fatalf("UsageProfile(%q, 1) = %v, want %v", keyID, got, []string{want})
		}
	}
}
