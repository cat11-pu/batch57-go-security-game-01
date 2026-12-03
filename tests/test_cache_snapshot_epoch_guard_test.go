package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-05"
)

const testTenant = "tenant-1"

func newEpochGuard(t *testing.T) *impl.CacheSnapshotEpochGuard {
	t.Helper()
	g := impl.NewCacheSnapshotEpochGuard()
	if g == nil {
		t.Fatal("NewCacheSnapshotEpochGuard returned nil")
	}
	return g
}

func acquireCredential(t *testing.T, g *impl.CacheSnapshotEpochGuard, tenant string) impl.FillCredential {
	t.Helper()
	cred, err := g.AcquireFillCredential(tenant)
	if err != nil {
		t.Fatalf("AcquireFillCredential(%q) failed: %v", tenant, err)
	}
	if cred.Tenant != tenant || cred.Token == "" {
		t.Fatalf("credential = %+v, want an issued token for %q", cred, tenant)
	}
	return cred
}

func commitValue(t *testing.T, g *impl.CacheSnapshotEpochGuard, tenant, key, value string, cred impl.FillCredential) {
	t.Helper()
	if err := g.Commit(tenant, key, []byte(value), cred); err != nil {
		t.Fatalf("Commit(%q, %q, %q) failed: %v", tenant, key, value, err)
	}
}

func readValue(t *testing.T, g *impl.CacheSnapshotEpochGuard, tenant, key string) string {
	t.Helper()
	value, err := g.Get(tenant, key)
	if err != nil {
		t.Fatalf("Get(%q, %q) failed: %v", tenant, key, err)
	}
	return string(value)
}

func bumpEpoch(t *testing.T, g *impl.CacheSnapshotEpochGuard, tenant string) uint64 {
	t.Helper()
	epoch, err := g.BumpEpoch(tenant)
	if err != nil {
		t.Fatalf("BumpEpoch(%q) failed: %v", tenant, err)
	}
	return epoch
}

func bumpTimes(t *testing.T, g *impl.CacheSnapshotEpochGuard, tenant string, times int) {
	t.Helper()
	for i := 0; i < times; i++ {
		bumpEpoch(t, g, tenant)
	}
}

func sealSnapshot(t *testing.T, g *impl.CacheSnapshotEpochGuard) string {
	t.Helper()
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap == "" {
		t.Fatal("Snapshot returned an empty token")
	}
	return snap
}

// corruptSnapshotToken flips one payload character of an opaque snapshot token
// without touching separators.
func corruptSnapshotToken(t *testing.T, token string) string {
	t.Helper()
	raw := []byte(token)
	for i := len(raw) / 2; i < len(raw); i++ {
		if raw[i] == ':' || raw[i] == '=' {
			continue
		}
		if raw[i] == 'A' {
			raw[i] = 'B'
		} else {
			raw[i] = 'A'
		}
		return string(raw)
	}
	t.Fatal("snapshot token has no character that can be corrupted")
	return ""
}

func TestCommitAndGetRoundTrip(t *testing.T) {
	g := newEpochGuard(t)
	cred := acquireCredential(t, g, testTenant)
	commitValue(t, g, testTenant, "alpha", "one", cred)
	commitValue(t, g, testTenant, "beta", "two", cred)

	if got := readValue(t, g, testTenant, "alpha"); got != "one" {
		t.Fatalf("Get(alpha) = %q, want one", got)
	}
	if got := readValue(t, g, testTenant, "beta"); got != "two" {
		t.Fatalf("Get(beta) = %q, want two", got)
	}
	if _, err := g.Get(testTenant, "missing"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get(missing) error = %v, want ErrKeyNotFound", err)
	}

	stats := g.Stats()
	if stats.Tenants != 1 || stats.Entries != 2 || stats.Quarantined != 0 {
		t.Fatalf("Stats = %+v, want one tenant with two live entries", stats)
	}
}

func TestCommitRejectsForeignTenantCredential(t *testing.T) {
	g := newEpochGuard(t)
	cred := acquireCredential(t, g, "tenant-a")

	if err := g.Commit("tenant-b", "alpha", []byte("payload"), cred); !errors.Is(err, impl.ErrTenantMismatch) {
		t.Fatalf("Commit with a foreign tenant credential = %v, want ErrTenantMismatch", err)
	}
	if _, err := g.Get("tenant-b", "alpha"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get after a rejected commit = %v, want ErrKeyNotFound", err)
	}
	if stats := g.Stats(); stats.Tenants != 1 || stats.Entries != 0 {
		t.Fatalf("Stats after a rejected commit = %+v, want only tenant-a without entries", stats)
	}

	commitValue(t, g, "tenant-a", "alpha", "payload", cred)
	if got := readValue(t, g, "tenant-a", "alpha"); got != "payload" {
		t.Fatalf("Get on tenant-a = %q, want payload", got)
	}
}

func TestStaleCredentialLeavesEntriesUnchanged(t *testing.T) {
	g := newEpochGuard(t)
	cred := acquireCredential(t, g, testTenant)
	commitValue(t, g, testTenant, "stable", "original", cred)

	if epoch := bumpEpoch(t, g, testTenant); epoch != 2 {
		t.Fatalf("BumpEpoch = %d, want 2", epoch)
	}
	if err := g.Commit(testTenant, "stable", []byte("stale"), cred); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("Commit with an epoch-one credential at epoch two = %v, want ErrEpochStale", err)
	}
	if _, err := g.Get(testTenant, "stable"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get after a stale commit = %v, want ErrKeyNotFound", err)
	}
	if stats := g.Stats(); stats.Entries != 0 || stats.Quarantined != 1 {
		t.Fatalf("Stats after a stale commit = %+v, want no live entry and one isolated entry", stats)
	}

	fresh := acquireCredential(t, g, testTenant)
	commitValue(t, g, testTenant, "stable", "fresh", fresh)
	if got := readValue(t, g, testTenant, "stable"); got != "fresh" {
		t.Fatalf("Get after a fresh commit = %q, want fresh", got)
	}
}

func TestBumpEpochQuarantinesOlderEntries(t *testing.T) {
	g := newEpochGuard(t)
	cred := acquireCredential(t, g, testTenant)
	commitValue(t, g, testTenant, "alpha", "v1", cred)

	if epoch := bumpEpoch(t, g, testTenant); epoch != 2 {
		t.Fatalf("BumpEpoch = %d, want 2", epoch)
	}
	if _, err := g.Get(testTenant, "alpha"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get after the epoch bump = %v, want ErrKeyNotFound", err)
	}
	if stats := g.Stats(); stats.Entries != 0 || stats.Quarantined != 1 {
		t.Fatalf("Stats after the epoch bump = %+v, want the old entry isolated", stats)
	}

	fresh := acquireCredential(t, g, testTenant)
	commitValue(t, g, testTenant, "alpha", "v2", fresh)
	if got := readValue(t, g, testTenant, "alpha"); got != "v2" {
		t.Fatalf("Get after a same-key rewrite = %q, want v2", got)
	}
	if stats := g.Stats(); stats.Entries != 1 || stats.Quarantined != 0 {
		t.Fatalf("Stats after a same-key rewrite = %+v, want one live entry and no isolation", stats)
	}
}

func TestBumpEpochStopsAtLimit(t *testing.T) {
	g := newEpochGuard(t)
	acquireCredential(t, g, testTenant)

	for epoch := uint64(2); epoch <= impl.EpochLimit; epoch++ {
		got, err := g.BumpEpoch(testTenant)
		if err != nil {
			t.Fatalf("BumpEpoch at epoch %d failed: %v", epoch-1, err)
		}
		if got != epoch {
			t.Fatalf("BumpEpoch = %d, want %d", got, epoch)
		}
	}
	if _, err := g.BumpEpoch(testTenant); !errors.Is(err, impl.ErrEpochExhausted) {
		t.Fatalf("BumpEpoch at the limit = %v, want ErrEpochExhausted", err)
	}
	if _, err := g.BumpEpoch(testTenant); !errors.Is(err, impl.ErrEpochExhausted) {
		t.Fatalf("second BumpEpoch at the limit = %v, want ErrEpochExhausted", err)
	}

	cred := acquireCredential(t, g, testTenant)
	commitValue(t, g, testTenant, "top", "still-writable", cred)
	if got := readValue(t, g, testTenant, "top"); got != "still-writable" {
		t.Fatalf("Get at the epoch limit = %q, want still-writable", got)
	}
}

func TestRegressionSnapshotRejectedWithoutStateChange(t *testing.T) {
	g := newEpochGuard(t)
	cred := acquireCredential(t, g, testTenant)
	commitValue(t, g, testTenant, "alpha", "v1", cred)
	snap := sealSnapshot(t, g)

	bumpTimes(t, g, testTenant, 4)
	before := g.Stats()

	if err := g.Restore(snap); !errors.Is(err, impl.ErrSnapshotRegression) {
		t.Fatalf("Restore of an epoch-one snapshot at epoch five = %v, want ErrSnapshotRegression", err)
	}
	after := g.Stats()
	if after != before {
		t.Fatalf("Stats after a rejected regression = %+v, want the untouched %+v", after, before)
	}
	if _, err := g.Get(testTenant, "alpha"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get after a rejected regression = %v, want ErrKeyNotFound", err)
	}
}

func TestAdoptedSnapshotQuarantinesOlderEntries(t *testing.T) {
	source := newEpochGuard(t)
	sourceCred := acquireCredential(t, source, testTenant)
	commitValue(t, source, testTenant, "legacy", "old", sourceCred)
	bumpTimes(t, source, testTenant, 4)
	commitValue(t, source, testTenant, "fresh", "new", acquireCredential(t, source, testTenant))
	snap := sealSnapshot(t, source)

	target := newEpochGuard(t)
	targetEarly := acquireCredential(t, target, testTenant)
	commitValue(t, target, testTenant, "retired", "stale", targetEarly)
	bumpTimes(t, target, testTenant, 2)
	targetCred := acquireCredential(t, target, testTenant)
	commitValue(t, target, testTenant, "local", "local-value", targetCred)

	if err := target.AdoptEpoch(snap, "not-the-issued-proof"); err == nil {
		t.Fatal("AdoptEpoch accepted a proof that was never issued")
	}
	if err := target.AdoptEpoch(snap, targetCred.Token); err != nil {
		t.Fatalf("AdoptEpoch with the issued proof failed: %v", err)
	}
	if err := target.Restore(snap); err != nil {
		t.Fatalf("Restore after adoption failed: %v", err)
	}

	if _, err := target.Get(testTenant, "legacy"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get(legacy) after adoption = %v, want ErrKeyNotFound", err)
	}
	if got := readValue(t, target, testTenant, "fresh"); got != "new" {
		t.Fatalf("Get(fresh) after adoption = %q, want new", got)
	}
	stats := target.Stats()
	if stats.Tenants != 1 || stats.Entries != 1 || stats.Quarantined != 2 {
		t.Fatalf("Stats after adoption = %+v, want one live entry and both isolation sets merged", stats)
	}
}

func TestRestoreMergesQuarantineSets(t *testing.T) {
	source := newEpochGuard(t)
	sourceCred := acquireCredential(t, source, testTenant)
	commitValue(t, source, testTenant, "old-key", "old-value", sourceCred)
	if err := source.Quarantine(testTenant); err != nil {
		t.Fatalf("Quarantine on the source failed: %v", err)
	}
	commitValue(t, source, testTenant, "live-key", "live-value", acquireCredential(t, source, testTenant))
	snap := sealSnapshot(t, source)

	target := newEpochGuard(t)
	targetCred := acquireCredential(t, target, testTenant)
	commitValue(t, target, testTenant, "local-key", "local-value", targetCred)
	if err := target.Quarantine(testTenant); err != nil {
		t.Fatalf("Quarantine on the target failed: %v", err)
	}

	if err := target.Restore(snap); err != nil {
		t.Fatalf("Restore into a same-epoch space failed: %v", err)
	}
	if _, err := target.Get(testTenant, "old-key"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get(old-key) after restore = %v, want ErrKeyNotFound", err)
	}
	if got := readValue(t, target, testTenant, "live-key"); got != "live-value" {
		t.Fatalf("Get(live-key) after restore = %q, want live-value", got)
	}
	if stats := target.Stats(); stats.Entries != 1 || stats.Quarantined != 2 {
		t.Fatalf("Stats after restore = %+v, want one live entry and the merged isolation set", stats)
	}
}

func TestQuarantineIsIdempotent(t *testing.T) {
	g := newEpochGuard(t)
	cred := acquireCredential(t, g, testTenant)
	commitValue(t, g, testTenant, "alpha", "one", cred)
	commitValue(t, g, testTenant, "beta", "two", cred)

	if err := g.Quarantine(testTenant); err != nil {
		t.Fatalf("Quarantine failed: %v", err)
	}
	for _, key := range []string{"alpha", "beta"} {
		if _, err := g.Get(testTenant, key); !errors.Is(err, impl.ErrKeyNotFound) {
			t.Fatalf("Get(%q) after Quarantine = %v, want ErrKeyNotFound", key, err)
		}
	}
	first := g.Stats()
	if first.Entries != 0 || first.Quarantined != 2 {
		t.Fatalf("Stats after Quarantine = %+v, want two isolated entries", first)
	}

	if err := g.Quarantine(testTenant); err != nil {
		t.Fatalf("repeated Quarantine failed: %v", err)
	}
	if second := g.Stats(); second != first {
		t.Fatalf("Stats after repeated Quarantine = %+v, want the unchanged %+v", second, first)
	}

	commitValue(t, g, testTenant, "gamma", "three", cred)
	if got := readValue(t, g, testTenant, "gamma"); got != "three" {
		t.Fatalf("Get(gamma) after Quarantine = %q, want three", got)
	}
}

func TestSnapshotPreservesQuarantineAcrossGuards(t *testing.T) {
	source := newEpochGuard(t)
	cred := acquireCredential(t, source, testTenant)
	commitValue(t, source, testTenant, "alpha", "one", cred)
	commitValue(t, source, testTenant, "beta", "two", cred)
	if err := source.Quarantine(testTenant); err != nil {
		t.Fatalf("Quarantine failed: %v", err)
	}
	snap := sealSnapshot(t, source)

	restored := newEpochGuard(t)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, key := range []string{"alpha", "beta"} {
		if _, err := restored.Get(testTenant, key); !errors.Is(err, impl.ErrKeyNotFound) {
			t.Fatalf("Get(%q) on the restored guard = %v, want ErrKeyNotFound", key, err)
		}
	}
	if stats := restored.Stats(); stats.Tenants != 1 || stats.Entries != 0 || stats.Quarantined != 2 {
		t.Fatalf("Stats on the restored guard = %+v, want the snapshot isolation kept", stats)
	}
	if epoch := bumpEpoch(t, restored, testTenant); epoch != 2 {
		t.Fatalf("BumpEpoch on the restored guard = %d, want the snapshot epoch preserved", epoch)
	}
}

func TestRepeatedRestoreIsIdempotent(t *testing.T) {
	source := newEpochGuard(t)
	cred := acquireCredential(t, source, testTenant)
	commitValue(t, source, testTenant, "alpha", "one", cred)
	commitValue(t, source, testTenant, "beta", "two", cred)
	snap := sealSnapshot(t, source)

	target := newEpochGuard(t)
	if err := target.Restore(snap); err != nil {
		t.Fatalf("first Restore failed: %v", err)
	}
	first := target.Stats()
	if err := target.Restore(snap); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	second := target.Stats()
	if first.Tenants != second.Tenants || first.Entries != second.Entries ||
		first.Quarantined != second.Quarantined || first.Snapshots != second.Snapshots {
		t.Fatalf("Stats before and after the second Restore = %+v and %+v, want equal state", first, second)
	}
	if got := readValue(t, target, testTenant, "alpha"); got != "one" {
		t.Fatalf("Get(alpha) after repeated restore = %q, want one", got)
	}
	if got := readValue(t, target, testTenant, "beta"); got != "two" {
		t.Fatalf("Get(beta) after repeated restore = %q, want two", got)
	}
	if next := sealSnapshot(t, target); next == snap {
		t.Fatalf("the restored guard reissued the existing snapshot number %q", snap)
	}
}

func TestSnapshotNumberConflictRejectsNewContent(t *testing.T) {
	first := newEpochGuard(t)
	commitValue(t, first, testTenant, "alpha", "from-first", acquireCredential(t, first, testTenant))
	firstSnap := sealSnapshot(t, first)

	second := newEpochGuard(t)
	commitValue(t, second, testTenant, "alpha", "from-second", acquireCredential(t, second, testTenant))
	secondSnap := sealSnapshot(t, second)

	if firstSnap == secondSnap {
		t.Fatal("two guards with different content returned the same snapshot token")
	}

	consumer := newEpochGuard(t)
	if err := consumer.Restore(firstSnap); err != nil {
		t.Fatalf("Restore of the first snapshot failed: %v", err)
	}
	if err := consumer.Restore(secondSnap); !errors.Is(err, impl.ErrSnapshotIDConflict) {
		t.Fatalf("Restore of a reused snapshot number = %v, want ErrSnapshotIDConflict", err)
	}
	if got := readValue(t, consumer, testTenant, "alpha"); got != "from-first" {
		t.Fatalf("Get after the conflict = %q, want the first snapshot content", got)
	}
}

func TestUnknownSnapshotNumberRejected(t *testing.T) {
	g := newEpochGuard(t)
	for _, token := range []string{"snap-404", "", "not-a-snapshot", "snap-x:00:zz"} {
		if err := g.Restore(token); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) = %v, want ErrInvalidSnapshot", token, err)
		}
	}
	if stats := g.Stats(); stats.Tenants != 0 || stats.Entries != 0 || stats.Quarantined != 0 {
		t.Fatalf("Stats after rejected restores = %+v, want an empty guard", stats)
	}
}

func TestCorruptSnapshotRejected(t *testing.T) {
	source := newEpochGuard(t)
	commitValue(t, source, testTenant, "alpha", "one", acquireCredential(t, source, testTenant))
	snap := sealSnapshot(t, source)
	corrupted := corruptSnapshotToken(t, snap)
	if corrupted == snap {
		t.Fatal("corruption helper returned the original token")
	}

	g := newEpochGuard(t)
	err := g.Restore(corrupted)
	if err == nil {
		t.Fatal("Restore accepted a corrupted snapshot token")
	}
	if !errors.Is(err, impl.ErrSnapshotCorrupt) && !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a corrupted token = %v, want a corruption or unknown snapshot error", err)
	}
}

func TestConcurrentRestoreKeepsReadersOnWholeState(t *testing.T) {
	target := newEpochGuard(t)
	commitValue(t, target, testTenant, "hot", "alpha", acquireCredential(t, target, testTenant))

	source := newEpochGuard(t)
	commitValue(t, source, testTenant, "hot", "beta", acquireCredential(t, source, testTenant))
	snap := sealSnapshot(t, source)

	const readers = 6
	const loops = 50
	type observed struct {
		value string
		err   error
	}

	start := make(chan struct{})
	out := make(chan observed, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				value, err := target.Get(testTenant, "hot")
				out <- observed{value: string(value), err: err}
			}
		}()
	}

	close(start)
	if err := target.Restore(snap); err != nil {
		t.Fatalf("Restore during concurrent reads failed: %v", err)
	}
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if obs.err != nil {
			t.Fatalf("Get during a restore failed: %v", obs.err)
		}
		if obs.value != "alpha" && obs.value != "beta" {
			t.Fatalf("observed value %q, want alpha or beta", obs.value)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d reads, want %d", seen, readers*loops)
	}
	if got := readValue(t, target, testTenant, "hot"); got != "beta" {
		t.Fatalf("final Get(hot) = %q, want beta", got)
	}
}
