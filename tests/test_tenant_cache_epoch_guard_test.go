package task

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-02"
)

func newGuard(t *testing.T) *impl.TenantCacheEpochGuard {
	t.Helper()
	g := impl.NewTenantCacheEpochGuard(impl.Config{})
	if g == nil {
		t.Fatal("NewTenantCacheEpochGuard returned nil")
	}
	return g
}

func mustAcquire(t *testing.T, g *impl.TenantCacheEpochGuard, tenant, namespace, key string, epoch uint64) impl.Credential {
	t.Helper()
	cred, err := g.AcquireFillCredential(tenant, namespace, key, epoch)
	if err != nil {
		t.Fatalf("AcquireFillCredential(%q, %q, %q, %d) failed: %v", tenant, namespace, key, epoch, err)
	}
	return cred
}

func mustCommit(t *testing.T, g *impl.TenantCacheEpochGuard, cred impl.Credential, payload string) {
	t.Helper()
	if err := g.Commit(cred, []byte(payload)); err != nil {
		t.Fatalf("Commit(credential %d, %q) failed: %v", cred.ID, payload, err)
	}
}

func mustGet(t *testing.T, g *impl.TenantCacheEpochGuard, tenant, namespace, key string) []byte {
	t.Helper()
	payload, ok, err := g.Get(tenant, namespace, key)
	if err != nil {
		t.Fatalf("Get(%q, %q, %q) failed: %v", tenant, namespace, key, err)
	}
	if !ok {
		t.Fatalf("Get(%q, %q, %q) missed, want a hit", tenant, namespace, key)
	}
	return payload
}

func mustBump(t *testing.T, g *impl.TenantCacheEpochGuard, tenant string) uint64 {
	t.Helper()
	epoch, err := g.BumpEpoch(tenant)
	if err != nil {
		t.Fatalf("BumpEpoch(%q) failed: %v", tenant, err)
	}
	return epoch
}

func TestTenantEpochsStartAtOneAndStayIndependent(t *testing.T) {
	g := newGuard(t)

	alpha := mustAcquire(t, g, "tenant-alpha", "cache", "alpha-settings", 1)
	if alpha.Tenant != "tenant-alpha" || alpha.Namespace != "cache" || alpha.Key != "alpha-settings" || alpha.Epoch != 1 {
		t.Fatalf("credential = %+v, want tenant-alpha/cache/alpha-settings at epoch 1", alpha)
	}
	if alpha.ID == 0 {
		t.Fatal("credential ID is zero, want a non-zero identifier")
	}
	mustCommit(t, g, alpha, "alpha-v1")
	if got := string(mustGet(t, g, "tenant-alpha", "cache", "alpha-settings")); got != "alpha-v1" {
		t.Fatalf("Get = %q, want alpha-v1", got)
	}
	stats := g.Stats("tenant-alpha")
	if stats.Epoch != 1 || stats.Entries != 1 || stats.Commits != 1 {
		t.Fatalf("Stats = %+v, want epoch 1 with one entry and one commit", stats)
	}

	beta := mustAcquire(t, g, "tenant-beta", "cache", "beta-settings", 1)
	mustCommit(t, g, beta, "beta-v1")
	if got := string(mustGet(t, g, "tenant-beta", "cache", "beta-settings")); got != "beta-v1" {
		t.Fatalf("Get on the second tenant = %q, want beta-v1", got)
	}

	if got := mustBump(t, g, "tenant-alpha"); got != 2 {
		t.Fatalf("BumpEpoch(tenant-alpha) = %d, want 2", got)
	}
	if got := mustBump(t, g, "tenant-alpha"); got != 3 {
		t.Fatalf("second BumpEpoch(tenant-alpha) = %d, want 3", got)
	}
	if stats := g.Stats("tenant-alpha"); stats.Epoch != 3 {
		t.Fatalf("tenant-alpha epoch = %d, want 3", stats.Epoch)
	}
	if stats := g.Stats("tenant-beta"); stats.Epoch != 1 || stats.Entries != 1 {
		t.Fatalf("tenant-beta Stats = %+v, want an untouched epoch 1 with one entry", stats)
	}
	if got := string(mustGet(t, g, "tenant-beta", "cache", "beta-settings")); got != "beta-v1" {
		t.Fatalf("tenant-beta read after foreign bumps = %q, want beta-v1", got)
	}
}

func TestCrossTenantAccessIsRejected(t *testing.T) {
	g := newGuard(t)
	alpha := mustAcquire(t, g, "tenant-alpha", "cache", "shared", 1)
	mustCommit(t, g, alpha, "alpha-secret")

	if _, _, err := g.Get("tenant-beta", "cache", "shared"); !errors.Is(err, impl.ErrTenantMismatch) {
		t.Fatalf("cross-tenant Get error = %v, want ErrTenantMismatch", err)
	}
	if _, err := g.AcquireFillCredential("tenant-beta", "cache", "shared", 1); !errors.Is(err, impl.ErrTenantMismatch) {
		t.Fatalf("cross-tenant AcquireFillCredential error = %v, want ErrTenantMismatch", err)
	}

	own := mustAcquire(t, g, "tenant-beta", "cache", "beta-only", 1)
	mustCommit(t, g, own, "beta-secret")
	if got := string(mustGet(t, g, "tenant-beta", "cache", "beta-only")); got != "beta-secret" {
		t.Fatalf("Get on the tenant's own key = %q, want beta-secret", got)
	}
	if _, _, err := g.Get("tenant-alpha", "cache", "beta-only"); !errors.Is(err, impl.ErrTenantMismatch) {
		t.Fatalf("reverse cross-tenant Get error = %v, want ErrTenantMismatch", err)
	}
}

func TestAcquireCredentialFieldsAndStaleEpoch(t *testing.T) {
	g := newGuard(t)
	if _, err := g.AcquireFillCredential("tenant-a", "cache", "k", 0); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("AcquireFillCredential with epoch 0 error = %v, want ErrEpochStale", err)
	}
	if _, err := g.AcquireFillCredential("tenant-a", "cache", "k", 2); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("AcquireFillCredential with epoch 2 error = %v, want ErrEpochStale", err)
	}

	first := mustAcquire(t, g, "tenant-a", "cache", "k1", 1)
	second := mustAcquire(t, g, "tenant-a", "cache", "k2", 1)
	if first.ID == 0 || second.ID == 0 || first.ID == second.ID {
		t.Fatalf("credential IDs = %d and %d, want distinct non-zero values", first.ID, second.ID)
	}
	if first.Tenant != "tenant-a" || first.Namespace != "cache" || first.Key != "k1" || first.Epoch != 1 {
		t.Fatalf("first credential = %+v, want tenant-a/cache/k1 at epoch 1", first)
	}
	if second.Key != "k2" || second.Epoch != 1 {
		t.Fatalf("second credential = %+v, want key k2 at epoch 1", second)
	}

	if got := mustBump(t, g, "tenant-a"); got != 2 {
		t.Fatalf("BumpEpoch = %d, want 2", got)
	}
	if _, err := g.AcquireFillCredential("tenant-a", "cache", "k3", 1); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("AcquireFillCredential with stale epoch 1 error = %v, want ErrEpochStale", err)
	}
	fresh := mustAcquire(t, g, "tenant-a", "cache", "k3", 2)
	if fresh.Epoch != 2 {
		t.Fatalf("fresh credential epoch = %d, want 2", fresh.Epoch)
	}
}

func TestCommitAfterBumpIsRevoked(t *testing.T) {
	g := newGuard(t)
	cred := mustAcquire(t, g, "tenant-a", "cache", "k", 1)
	mustCommit(t, g, cred, "v1")
	if got := mustBump(t, g, "tenant-a"); got != 2 {
		t.Fatalf("BumpEpoch = %d, want 2", got)
	}

	if err := g.Commit(cred, []byte("v2")); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Commit with the old credential error = %v, want ErrCredentialRevoked", err)
	}
	payload, ok, err := g.Get("tenant-a", "cache", "k")
	if err != nil || ok || payload != nil {
		t.Fatalf("Get after bump = (%q, %v, %v), want a miss without error", payload, ok, err)
	}
	stats := g.Stats("tenant-a")
	if stats.Epoch != 2 || stats.Entries != 0 || stats.Quarantined != 1 || stats.Commits != 1 {
		t.Fatalf("Stats = %+v, want epoch 2, no live entry, one quarantined entry and one commit", stats)
	}
	if stats.Misses != 1 || stats.QuarantineReads != 1 {
		t.Fatalf("Stats = %+v, want one miss and one quarantine read", stats)
	}
	if n, qerr := g.Quarantine("tenant-a"); qerr != nil || n != 1 {
		t.Fatalf("Quarantine = (%d, %v), want (1, nil)", n, qerr)
	}

	fresh := mustAcquire(t, g, "tenant-a", "cache", "k", 2)
	mustCommit(t, g, fresh, "v3")
	if got := string(mustGet(t, g, "tenant-a", "cache", "k")); got != "v3" {
		t.Fatalf("Get after the fresh commit = %q, want v3", got)
	}
	if n, _ := g.Quarantine("tenant-a"); n != 1 {
		t.Fatalf("Quarantine after the fresh commit = %d, want 1", n)
	}
}

func TestQuarantinedEntryReadIsMiss(t *testing.T) {
	g := newGuard(t)
	c1 := mustAcquire(t, g, "tenant-a", "cache", "k1", 1)
	c2 := mustAcquire(t, g, "tenant-a", "cache", "k2", 1)
	mustCommit(t, g, c1, "one")
	mustCommit(t, g, c2, "two")
	if got := mustBump(t, g, "tenant-a"); got != 2 {
		t.Fatalf("BumpEpoch = %d, want 2", got)
	}

	digest := g.Stats("tenant-a").QuarantineDigest
	if digest == "" {
		t.Fatal("QuarantineDigest is empty after entries moved into quarantine")
	}
	if again := g.Stats("tenant-a").QuarantineDigest; again != digest {
		t.Fatalf("QuarantineDigest changed across identical calls: %q then %q", digest, again)
	}

	for _, key := range []string{"k1", "k2"} {
		payload, ok, err := g.Get("tenant-a", "cache", key)
		if err != nil || ok || payload != nil {
			t.Fatalf("Get(%q) after bump = (%q, %v, %v), want a miss without error", key, payload, ok, err)
		}
	}
	stats := g.Stats("tenant-a")
	if stats.Misses != 2 || stats.QuarantineReads != 2 || stats.Quarantined != 2 || stats.Entries != 0 {
		t.Fatalf("Stats = %+v, want 2 misses, 2 quarantine reads and 2 quarantined entries", stats)
	}
	if n, qerr := g.Quarantine("tenant-a"); qerr != nil || n != 2 {
		t.Fatalf("Quarantine = (%d, %v), want (2, nil)", n, qerr)
	}

	if _, _, err := g.Get("tenant-a", "cache", "never"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of a never written key error = %v, want ErrKeyNotFound", err)
	}
	stats = g.Stats("tenant-a")
	if stats.Misses != 3 || stats.QuarantineReads != 2 || stats.Quarantined != 2 {
		t.Fatalf("Stats = %+v, want 3 misses with 2 quarantine reads and 2 quarantined entries", stats)
	}
	if got := len(g.AuditEvents("tenant-a")); got != 4 {
		t.Fatalf("audit events after reads = %d, want 4 (two commits, bump and quarantine)", got)
	}
}

func TestQuarantineIsNotOverwrittenByNewEpoch(t *testing.T) {
	g := newGuard(t)
	old := mustAcquire(t, g, "tenant-a", "cache", "k", 1)
	mustCommit(t, g, old, "old-payload")
	if got := mustBump(t, g, "tenant-a"); got != 2 {
		t.Fatalf("BumpEpoch = %d, want 2", got)
	}
	firstDigest := g.Stats("tenant-a").QuarantineDigest
	if n, _ := g.Quarantine("tenant-a"); n != 1 {
		t.Fatalf("Quarantine after first bump = %d, want 1", n)
	}

	fresh := mustAcquire(t, g, "tenant-a", "cache", "k", 2)
	mustCommit(t, g, fresh, "new-payload")
	if got := string(mustGet(t, g, "tenant-a", "cache", "k")); got != "new-payload" {
		t.Fatalf("Get after the new-epoch commit = %q, want new-payload", got)
	}
	stats := g.Stats("tenant-a")
	if stats.Entries != 1 || stats.Quarantined != 1 || stats.Commits != 2 {
		t.Fatalf("Stats = %+v, want one live entry, one quarantined entry and two commits", stats)
	}
	if stats.QuarantineDigest != firstDigest {
		t.Fatalf("quarantine digest changed after a new-epoch commit: %q then %q", stats.QuarantineDigest, firstDigest)
	}
	if n, _ := g.Quarantine("tenant-a"); n != 1 {
		t.Fatalf("Quarantine after the new-epoch commit = %d, want 1", n)
	}

	if got := mustBump(t, g, "tenant-a"); got != 3 {
		t.Fatalf("second BumpEpoch = %d, want 3", got)
	}
	if n, _ := g.Quarantine("tenant-a"); n != 2 {
		t.Fatalf("Quarantine after second bump = %d, want 2", n)
	}
	if g.Stats("tenant-a").QuarantineDigest == firstDigest {
		t.Fatal("quarantine digest is unchanged after a second entry moved into quarantine")
	}
	payload, ok, err := g.Get("tenant-a", "cache", "k")
	if err != nil || ok || payload != nil {
		t.Fatalf("Get after second bump = (%q, %v, %v), want a miss without error", payload, ok, err)
	}
}

func TestRepeatCommitIsIdempotent(t *testing.T) {
	g := newGuard(t)
	cred := mustAcquire(t, g, "tenant-a", "cache", "k", 1)
	mustCommit(t, g, cred, "v1")

	if err := g.Commit(cred, []byte("v2")); !errors.Is(err, impl.ErrAlreadyCommitted) {
		t.Fatalf("second Commit error = %v, want ErrAlreadyCommitted", err)
	}
	if err := g.Commit(cred, []byte("v3")); !errors.Is(err, impl.ErrAlreadyCommitted) {
		t.Fatalf("third Commit error = %v, want ErrAlreadyCommitted", err)
	}
	stats := g.Stats("tenant-a")
	if stats.Commits != 1 || stats.Entries != 1 {
		t.Fatalf("Stats = %+v, want one commit on one entry", stats)
	}
	if got := string(mustGet(t, g, "tenant-a", "cache", "k")); got != "v1" {
		t.Fatalf("payload after repeated commits = %q, want v1", got)
	}
	commitEvents := 0
	for _, ev := range g.AuditEvents("tenant-a") {
		if ev.Kind == impl.EventKindCommit {
			commitEvents++
		}
	}
	if commitEvents != 1 {
		t.Fatalf("commit audit events = %d, want 1", commitEvents)
	}
}

func TestCommitOverwritesLiveEntryAndReadsAreCopies(t *testing.T) {
	g := newGuard(t)
	first := mustAcquire(t, g, "tenant-a", "cache", "k", 1)
	mustCommit(t, g, first, "one")
	second := mustAcquire(t, g, "tenant-a", "cache", "k", 1)
	mustCommit(t, g, second, "two")

	stats := g.Stats("tenant-a")
	if stats.Entries != 1 || stats.Commits != 2 {
		t.Fatalf("Stats = %+v, want one entry after two commits", stats)
	}
	got := mustGet(t, g, "tenant-a", "cache", "k")
	if string(got) != "two" {
		t.Fatalf("payload = %q, want two", got)
	}
	got[0] = 'X'
	if again := string(mustGet(t, g, "tenant-a", "cache", "k")); again != "two" {
		t.Fatalf("payload after mutating a read result = %q, want two", again)
	}

	payload := []byte("three")
	third := mustAcquire(t, g, "tenant-a", "cache", "k", 1)
	if err := g.Commit(third, payload); err != nil {
		t.Fatalf("Commit with a caller-owned payload failed: %v", err)
	}
	payload[0] = 'Z'
	if after := string(mustGet(t, g, "tenant-a", "cache", "k")); after != "three" {
		t.Fatalf("payload after mutating the committed slice = %q, want three", after)
	}
}

func TestConcurrentCommitsStoreWholePayloads(t *testing.T) {
	g := newGuard(t)
	const writers = 8
	creds := make([]impl.Credential, writers)
	payloads := make([][]byte, writers)
	for i := 0; i < writers; i++ {
		creds[i] = mustAcquire(t, g, "tenant-a", "cache", "contended", 1)
		payloads[i] = bytes.Repeat([]byte{byte('a' + i)}, 4096)
	}

	start := make(chan struct{})
	done := make(chan struct{})
	var readers sync.WaitGroup
	for r := 0; r < 4; r++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				value, ok, err := g.Get("tenant-a", "cache", "contended")
				if err != nil {
					continue
				}
				if !ok {
					t.Error("concurrent Get reported a miss on a read path")
					return
				}
				matched := false
				for _, want := range payloads {
					if bytes.Equal(value, want) {
						matched = true
						break
					}
				}
				if !matched {
					t.Errorf("concurrent Get observed a partial payload of %d bytes", len(value))
					return
				}
			}
		}()
	}

	var wg sync.WaitGroup
	wg.Add(writers)
	for i := 0; i < writers; i++ {
		go func(idx int) {
			defer wg.Done()
			<-start
			if err := g.Commit(creds[idx], payloads[idx]); err != nil {
				t.Errorf("Commit %d failed: %v", idx, err)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(done)
	readers.Wait()

	stats := g.Stats("tenant-a")
	if stats.Commits != writers || stats.Entries != 1 {
		t.Fatalf("Stats = %+v, want %d commits on one entry", stats, writers)
	}
	final := mustGet(t, g, "tenant-a", "cache", "contended")
	matched := false
	for _, want := range payloads {
		if bytes.Equal(final, want) {
			matched = true
			break
		}
	}
	if !matched {
		t.Fatalf("final payload of %d bytes is not one of the committed payloads", len(final))
	}
}

func TestConcurrentBumpYieldsDistinctEpochs(t *testing.T) {
	g := newGuard(t)
	if got := mustBump(t, g, "tenant-a"); got != 2 {
		t.Fatalf("first BumpEpoch = %d, want 2", got)
	}

	const workers = 8
	start := make(chan struct{})
	results := make([]uint64, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			<-start
			results[idx], errs[idx] = g.BumpEpoch("tenant-a")
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent BumpEpoch %d failed: %v", i, err)
		}
	}
	seen := make(map[uint64]bool, workers)
	for _, epoch := range results {
		if seen[epoch] {
			t.Fatalf("epoch %d was handed out twice: %v", epoch, results)
		}
		seen[epoch] = true
	}
	for want := uint64(3); want <= uint64(2+workers); want++ {
		if !seen[want] {
			t.Fatalf("epoch %d is missing from %v", want, results)
		}
	}
	if stats := g.Stats("tenant-a"); stats.Epoch != 2+workers {
		t.Fatalf("final epoch = %d, want %d", stats.Epoch, 2+workers)
	}
	bumpEvents := 0
	for _, ev := range g.AuditEvents("tenant-a") {
		if ev.Kind == impl.EventKindBump {
			bumpEvents++
		}
	}
	if bumpEvents != workers+1 {
		t.Fatalf("bump audit events = %d, want %d", bumpEvents, workers+1)
	}
}

func TestCommitAndBumpRaceIsAtomic(t *testing.T) {
	g := newGuard(t)
	const workers = 6
	creds := make([]impl.Credential, workers)
	keys := make([]string, workers)
	for i := 0; i < workers; i++ {
		keys[i] = fmt.Sprintf("key-%d", i)
		creds[i] = mustAcquire(t, g, "tenant-a", "cache", keys[i], 1)
	}

	start := make(chan struct{})
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers + 1)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			<-start
			errs[idx] = g.Commit(creds[idx], []byte(fmt.Sprintf("payload-%d", idx)))
		}(i)
	}
	go func() {
		defer wg.Done()
		<-start
		if _, err := g.BumpEpoch("tenant-a"); err != nil {
			t.Errorf("BumpEpoch in the race failed: %v", err)
		}
	}()
	close(start)
	wg.Wait()

	successes := 0
	for i, err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrCredentialRevoked):
		default:
			t.Fatalf("commit %d error = %v, want nil or ErrCredentialRevoked", i, err)
		}
	}
	stats := g.Stats("tenant-a")
	if stats.Epoch != 2 {
		t.Fatalf("epoch after the race = %d, want 2", stats.Epoch)
	}
	if stats.Commits != successes {
		t.Fatalf("Stats.Commits = %d, want %d", stats.Commits, successes)
	}
	if stats.Entries != 0 || stats.Quarantined != successes {
		t.Fatalf("Stats = %+v, want no live entry and %d quarantined entries", stats, successes)
	}
	for i, err := range errs {
		payload, ok, getErr := g.Get("tenant-a", "cache", keys[i])
		if err == nil {
			if getErr != nil || ok || payload != nil {
				t.Fatalf("successful commit %d reads back (%q, %v, %v), want a quarantine miss", i, payload, ok, getErr)
			}
			continue
		}
		if !errors.Is(getErr, impl.ErrKeyNotFound) {
			t.Fatalf("revoked commit %d read error = %v, want ErrKeyNotFound", i, getErr)
		}
	}
}

func TestCredentialAndKeyErrorPaths(t *testing.T) {
	g := newGuard(t)
	if err := g.Commit(impl.Credential{}, []byte("x")); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Commit with an empty credential error = %v, want ErrCredentialNotFound", err)
	}
	if err := g.ReleaseCredential(impl.Credential{}); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("ReleaseCredential with an empty credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, _, err := g.Get("tenant-a", "cache", "absent"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of an absent key error = %v, want ErrKeyNotFound", err)
	}
	if n, err := g.Quarantine("tenant-a"); err != nil || n != 0 {
		t.Fatalf("Quarantine on an unknown tenant = (%d, %v), want (0, nil)", n, err)
	}
	if stats := g.Stats("tenant-a"); stats.Epoch != 0 || stats.Entries != 0 || stats.Commits != 0 {
		t.Fatalf("Stats on an unknown tenant = %+v, want the zero value", stats)
	}
	if events := g.AuditEvents("tenant-a"); len(events) != 0 {
		t.Fatalf("audit events on an unknown tenant = %v, want none", events)
	}

	cred := mustAcquire(t, g, "tenant-a", "cache", "k", 1)
	if err := g.ReleaseCredential(cred); err != nil {
		t.Fatalf("ReleaseCredential failed: %v", err)
	}
	if stats := g.Stats("tenant-a"); stats.Revocations != 1 {
		t.Fatalf("Stats.Revocations = %d, want 1", stats.Revocations)
	}
	if err := g.ReleaseCredential(cred); !errors.Is(err, impl.ErrAlreadyRevoked) {
		t.Fatalf("second ReleaseCredential error = %v, want ErrAlreadyRevoked", err)
	}
	if stats := g.Stats("tenant-a"); stats.Revocations != 1 {
		t.Fatalf("Stats.Revocations after a repeated release = %d, want 1", stats.Revocations)
	}
	if err := g.Commit(cred, []byte("x")); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Commit with a released credential error = %v, want ErrCredentialRevoked", err)
	}
	if stats := g.Stats("tenant-a"); stats.Commits != 0 || stats.Entries != 0 {
		t.Fatalf("Stats = %+v, want no commit and no entry", stats)
	}

	forged := cred
	forged.ID = cred.ID + 1000
	if err := g.Commit(forged, []byte("x")); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Commit with an unknown credential number error = %v, want ErrCredentialNotFound", err)
	}
	if err := g.ReleaseCredential(forged); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("ReleaseCredential with an unknown credential number error = %v, want ErrCredentialNotFound", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newGuard(t)
	c1 := mustAcquire(t, g, "tenant-a", "cache", "alpha-1", 1)
	c2 := mustAcquire(t, g, "tenant-a", "cache", "alpha-2", 1)
	mustCommit(t, g, c1, "a1")
	mustCommit(t, g, c2, "a2")
	if got := mustBump(t, g, "tenant-a"); got != 2 {
		t.Fatalf("BumpEpoch = %d, want 2", got)
	}
	fresh := mustAcquire(t, g, "tenant-a", "cache", "alpha-3", 2)
	mustCommit(t, g, fresh, "a3")
	_ = mustAcquire(t, g, "tenant-a", "cache", "alpha-held", 2)

	beta := mustAcquire(t, g, "tenant-beta", "store", "beta-1", 1)
	mustCommit(t, g, beta, "b1")
	released := mustAcquire(t, g, "tenant-beta", "store", "beta-2", 1)
	if err := g.ReleaseCredential(released); err != nil {
		t.Fatalf("ReleaseCredential failed: %v", err)
	}

	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	again, err := g.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot failed: %v", err)
	}
	if !bytes.Equal(snap, again) {
		t.Fatal("Snapshot is not deterministic across identical calls")
	}

	beforeAlpha := g.Stats("tenant-a")
	beforeBeta := g.Stats("tenant-beta")
	beforeEvents := g.AuditEvents("tenant-a")

	extra := mustAcquire(t, g, "tenant-a", "cache", "alpha-extra", 2)
	mustCommit(t, g, extra, "extra")
	if stats := g.Stats("tenant-a"); stats.Entries != 2 {
		t.Fatalf("Stats.Entries before Restore = %d, want 2", stats.Entries)
	}

	if err := g.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := g.Stats("tenant-a"); got != beforeAlpha {
		t.Fatalf("Stats after Restore = %+v, want %+v", got, beforeAlpha)
	}
	if got := g.Stats("tenant-beta"); got != beforeBeta {
		t.Fatalf("second tenant Stats after Restore = %+v, want %+v", got, beforeBeta)
	}
	if got := g.AuditEvents("tenant-a"); !reflect.DeepEqual(got, beforeEvents) {
		t.Fatalf("audit events after Restore = %v, want %v", got, beforeEvents)
	}
	if _, _, err := g.Get("tenant-a", "cache", "alpha-extra"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("entry written after the snapshot survived Restore: %v", err)
	}
	if got := string(mustGet(t, g, "tenant-a", "cache", "alpha-3")); got != "a3" {
		t.Fatalf("restored payload = %q, want a3", got)
	}
	if got := string(mustGet(t, g, "tenant-beta", "store", "beta-1")); got != "b1" {
		t.Fatalf("restored second tenant payload = %q, want b1", got)
	}
	if n, _ := g.Quarantine("tenant-a"); n != 2 {
		t.Fatalf("Quarantine after Restore = %d, want 2", n)
	}
	if err := g.Restore(snap); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
}

func TestRestoreRejectsLowEpochAndMalformed(t *testing.T) {
	g := newGuard(t)
	cred := mustAcquire(t, g, "tenant-a", "cache", "k", 1)
	mustCommit(t, g, cred, "v1")
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if got := mustBump(t, g, "tenant-a"); got != 2 {
		t.Fatalf("BumpEpoch = %d, want 2", got)
	}
	before := g.Stats("tenant-a")
	beforeEvents := g.AuditEvents("tenant-a")

	if err := g.Restore(snap); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a low-epoch snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if got := g.Stats("tenant-a"); got != before {
		t.Fatalf("Stats after the refused Restore = %+v, want %+v", got, before)
	}
	if got := g.AuditEvents("tenant-a"); !reflect.DeepEqual(got, beforeEvents) {
		t.Fatalf("audit events after the refused Restore = %v, want %v", got, beforeEvents)
	}
	payload, ok, getErr := g.Get("tenant-a", "cache", "k")
	if getErr != nil || ok || payload != nil {
		t.Fatalf("Get after the refused Restore = (%q, %v, %v), want a miss without error", payload, ok, getErr)
	}
	if n, _ := g.Quarantine("tenant-a"); n != 1 {
		t.Fatalf("Quarantine after the refused Restore = %d, want 1", n)
	}
	settled := g.Stats("tenant-a")
	settledEvents := g.AuditEvents("tenant-a")

	if err := g.Restore([]byte("{broken")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed bytes error = %v, want ErrInvalidSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of nil bytes error = %v, want ErrInvalidSnapshot", err)
	}
	if err := g.Restore(snap[:len(snap)/2]); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of truncated bytes error = %v, want ErrInvalidSnapshot", err)
	}

	other := newGuard(t)
	if got := mustBump(t, other, "tenant-z"); got != 2 {
		t.Fatalf("BumpEpoch on the second guard = %d, want 2", got)
	}
	if err := other.Restore(snap); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot without tenant-z error = %v, want ErrInvalidSnapshot", err)
	}
	if stats := other.Stats("tenant-z"); stats.Epoch != 2 {
		t.Fatalf("epoch of the second guard after the refused Restore = %d, want 2", stats.Epoch)
	}
	if got := g.Stats("tenant-a"); got != settled {
		t.Fatalf("Stats after the malformed restores = %+v, want %+v", got, settled)
	}
	if got := g.AuditEvents("tenant-a"); !reflect.DeepEqual(got, settledEvents) {
		t.Fatalf("audit events after the malformed restores = %v, want %v", got, settledEvents)
	}
}

func newAuditedGuard(t *testing.T) *impl.TenantCacheEpochGuard {
	t.Helper()
	g := newGuard(t)
	c1 := mustAcquire(t, g, "tenant-a", "cache", "k1", 1)
	c2 := mustAcquire(t, g, "tenant-a", "cache", "k2", 1)
	_ = mustAcquire(t, g, "tenant-a", "cache", "k3", 1)
	mustCommit(t, g, c1, "one")
	mustCommit(t, g, c2, "two")
	if got := mustBump(t, g, "tenant-a"); got != 2 {
		t.Fatalf("BumpEpoch = %d, want 2", got)
	}
	return g
}

func TestAuditEventsOrderAndStats(t *testing.T) {
	g := newAuditedGuard(t)
	events := g.AuditEvents("tenant-a")
	wantKinds := []string{
		impl.EventKindCommit,
		impl.EventKindCommit,
		impl.EventKindBump,
		impl.EventKindRevoke,
		impl.EventKindQuarantine,
	}
	if len(events) != len(wantKinds) {
		t.Fatalf("audit events = %v, want %d records", events, len(wantKinds))
	}
	for i, ev := range events {
		if ev.Seq != i+1 {
			t.Fatalf("event %d has sequence %d, want %d", i, ev.Seq, i+1)
		}
		if ev.Kind != wantKinds[i] {
			t.Fatalf("event %d has kind %q, want %q; full trail %v", i, ev.Kind, wantKinds[i], events)
		}
		if ev.Detail == "" {
			t.Fatalf("event %d of kind %q has an empty detail", i, ev.Kind)
		}
	}
	stats := g.Stats("tenant-a")
	if stats.Commits != 2 || stats.Revocations != 1 || stats.Quarantined != 2 || stats.Misses != 0 {
		t.Fatalf("Stats = %+v, want 2 commits, 1 revocation and 2 quarantined entries", stats)
	}

	if payload, ok, err := g.Get("tenant-a", "cache", "k1"); err != nil || ok || payload != nil {
		t.Fatalf("Get after bump = (%q, %v, %v), want a miss without error", payload, ok, err)
	}
	if after := g.AuditEvents("tenant-a"); len(after) != len(events) {
		t.Fatalf("audit events after a read = %d, want %d", len(after), len(events))
	}
	tampered := g.AuditEvents("tenant-a")
	tampered[0].Kind = "tampered"
	if again := g.AuditEvents("tenant-a"); again[0].Kind != wantKinds[0] {
		t.Fatal("AuditEvents does not return an independent copy")
	}

	replayed := newAuditedGuard(t)
	if got := replayed.AuditEvents("tenant-a"); !reflect.DeepEqual(got, events) {
		t.Fatalf("audit trail is not stable for identical input: %v vs %v", got, events)
	}
}
