package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-other-06"
)

func newGuard(t *testing.T) *impl.TenantCacheSuspensionGuard {
	t.Helper()
	g := impl.NewTenantCacheSuspensionGuard()
	if g == nil {
		t.Fatal("NewTenantCacheSuspensionGuard returned nil")
	}
	return g
}

func mustWrite(t *testing.T, g *impl.TenantCacheSuspensionGuard, tenant, key, value string) {
	t.Helper()
	if err := g.Write(tenant, key, value); err != nil {
		t.Fatalf("Write(%q, %q, %q) failed: %v", tenant, key, value, err)
	}
}

func mustRead(t *testing.T, g *impl.TenantCacheSuspensionGuard, tenant, key string) string {
	t.Helper()
	value, err := g.Get(tenant, key)
	if err != nil {
		t.Fatalf("Get(%q, %q) failed: %v", tenant, key, err)
	}
	return value
}

func mustSuspend(t *testing.T, g *impl.TenantCacheSuspensionGuard, tenant string) impl.SuspensionMark {
	t.Helper()
	mark, err := g.Suspend(tenant)
	if err != nil {
		t.Fatalf("Suspend(%q) failed: %v", tenant, err)
	}
	return mark
}

func mustResume(t *testing.T, g *impl.TenantCacheSuspensionGuard, tenant string) uint64 {
	t.Helper()
	epoch, err := g.Resume(tenant)
	if err != nil {
		t.Fatalf("Resume(%q) failed: %v", tenant, err)
	}
	return epoch
}

func mustStatus(t *testing.T, g *impl.TenantCacheSuspensionGuard, tenant string) impl.TenantStatus {
	t.Helper()
	status, err := g.Status(tenant)
	if err != nil {
		t.Fatalf("Status(%q) failed: %v", tenant, err)
	}
	return status
}

func mustSnapshot(t *testing.T, g *impl.TenantCacheSuspensionGuard) []byte {
	t.Helper()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	return data
}

func TestSuspendBlocksReadsAndWrites(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")

	mustSuspend(t, g, "tenant-a")

	for _, key := range []string{"alpha", "never-written"} {
		value, err := g.Get("tenant-a", key)
		if !errors.Is(err, impl.ErrTenantSuspended) {
			t.Fatalf("Get(%q) after Suspend error = %v, want ErrTenantSuspended", key, err)
		}
		if value != "" {
			t.Fatalf("Get(%q) after Suspend returned %q, want no value", key, value)
		}
	}
	if err := g.Write("tenant-a", "gamma", "three"); !errors.Is(err, impl.ErrTenantSuspended) {
		t.Fatalf("Write after Suspend error = %v, want ErrTenantSuspended", err)
	}
	if value, err := g.Get("tenant-a", "gamma"); !errors.Is(err, impl.ErrTenantSuspended) || value != "" {
		t.Fatalf("Get of a rejected write = (%q, %v), want ErrTenantSuspended and no value", value, err)
	}
}

func TestSuspendQuarantinesPrivateEntries(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")
	mustWrite(t, g, "tenant-a", "beta", "two")

	mark := mustSuspend(t, g, "tenant-a")
	if mark.Tenant != "tenant-a" {
		t.Fatalf("suspension mark tenant = %q, want tenant-a", mark.Tenant)
	}
	if mark.Epoch != 1 || mark.Seq == 0 {
		t.Fatalf("suspension mark = %+v, want generation 1 and a sequence number", mark)
	}

	status := mustStatus(t, g, "tenant-a")
	if status.State != impl.TenantStateSuspended {
		t.Fatalf("status state = %q, want %q", status.State, impl.TenantStateSuspended)
	}
	if status.Epoch != 1 {
		t.Fatalf("status generation = %d, want 1", status.Epoch)
	}
	if status.Private != 2 {
		t.Fatalf("status private entries = %d, want 2 retained entries", status.Private)
	}
	if status.Quarantined != 2 {
		t.Fatalf("status quarantined entries = %d, want 2", status.Quarantined)
	}
	if status.Readable != 0 {
		t.Fatalf("status readable entries = %d, want 0", status.Readable)
	}

	stats := g.Stats()
	if stats.Quarantined != 2 || stats.Withdrawn != 0 {
		t.Fatalf("Stats = %+v, want two quarantined and no withdrawn entries", stats)
	}
}

func TestSuspendLeavesOtherTenantsUntouched(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")
	mustWrite(t, g, "tenant-b", "beta", "two")

	mustSuspend(t, g, "tenant-a")

	if value := mustRead(t, g, "tenant-b", "beta"); value != "two" {
		t.Fatalf("Get(tenant-b, beta) = %q, want two", value)
	}
	mustWrite(t, g, "tenant-b", "gamma", "three")
	if value := mustRead(t, g, "tenant-b", "gamma"); value != "three" {
		t.Fatalf("Get(tenant-b, gamma) = %q, want three", value)
	}

	status := mustStatus(t, g, "tenant-b")
	if status.State != impl.TenantStateActive {
		t.Fatalf("tenant-b state = %q, want %q", status.State, impl.TenantStateActive)
	}
	if status.Epoch != 1 {
		t.Fatalf("tenant-b generation = %d, want 1", status.Epoch)
	}
	if status.Private != 2 || status.Readable != 2 || status.Quarantined != 0 {
		t.Fatalf("tenant-b status = %+v, want two readable private entries", status)
	}

	stats := g.Stats()
	if stats.Tenants != 2 || stats.Active != 1 || stats.Suspended != 1 {
		t.Fatalf("Stats = %+v, want one active and one suspended tenant", stats)
	}
}

func TestSuspendUnknownAndRepeatedRejected(t *testing.T) {
	g := newGuard(t)

	if _, err := g.Suspend("ghost"); !errors.Is(err, impl.ErrTenantNotFound) {
		t.Fatalf("Suspend of an unknown tenant error = %v, want ErrTenantNotFound", err)
	}

	mustWrite(t, g, "tenant-a", "alpha", "one")
	first := mustSuspend(t, g, "tenant-a")

	if _, err := g.Suspend("tenant-a"); !errors.Is(err, impl.ErrAlreadySuspended) {
		t.Fatalf("repeated Suspend error = %v, want ErrAlreadySuspended", err)
	}

	status := mustStatus(t, g, "tenant-a")
	if status.State != impl.TenantStateSuspended || status.Epoch != first.Epoch {
		t.Fatalf("status after repeated Suspend = %+v, want the unchanged suspension", status)
	}
	if status.Quarantined != 1 {
		t.Fatalf("quarantined entries after repeated Suspend = %d, want 1", status.Quarantined)
	}
}

func TestSuspendWithdrawsSourcedSharedEntry(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "src-a", "own", "source-value")
	mustWrite(t, g, "reader-b", "own", "reader-value")

	const sharedKey = "shared:src-a:catalog"
	mustWrite(t, g, "src-a", sharedKey, "price-list")

	if value := mustRead(t, g, "reader-b", sharedKey); value != "price-list" {
		t.Fatalf("Get(reader-b, shared key) = %q, want price-list", value)
	}
	if value := mustRead(t, g, "src-a", sharedKey); value != "price-list" {
		t.Fatalf("Get(src-a, shared key) = %q, want price-list", value)
	}

	mustSuspend(t, g, "src-a")

	if value, err := g.Get("reader-b", sharedKey); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get(reader-b, shared key) after the source suspension = (%q, %v), want ErrKeyNotFound", value, err)
	}
	if _, err := g.Get("src-a", sharedKey); !errors.Is(err, impl.ErrTenantSuspended) {
		t.Fatalf("Get(src-a, shared key) after its suspension error = %v, want ErrTenantSuspended", err)
	}
	if value := mustRead(t, g, "reader-b", "own"); value != "reader-value" {
		t.Fatalf("private entry of reader-b = %q, want reader-value", value)
	}

	stats := g.Stats()
	if stats.Shared != 1 || stats.Withdrawn != 1 {
		t.Fatalf("Stats = %+v, want one withdrawn shared entry", stats)
	}
	status := mustStatus(t, g, "reader-b")
	if status.Readable != 1 {
		t.Fatalf("reader-b readable entries = %d, want only its private entry", status.Readable)
	}
}

func TestResumePromotesEpochAndHidesOldKeys(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")
	mustSuspend(t, g, "tenant-a")

	epoch := mustResume(t, g, "tenant-a")
	if epoch != 2 {
		t.Fatalf("Resume returned generation %d, want 2", epoch)
	}

	status := mustStatus(t, g, "tenant-a")
	if status.State != impl.TenantStateActive {
		t.Fatalf("state after Resume = %q, want %q", status.State, impl.TenantStateActive)
	}
	if status.Epoch != 2 {
		t.Fatalf("generation after Resume = %d, want 2", status.Epoch)
	}
	if status.Private != 0 || status.Quarantined != 0 || status.Readable != 0 {
		t.Fatalf("status after Resume = %+v, want the quarantined entries retired", status)
	}

	if value, err := g.Get("tenant-a", "alpha"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get of a pre-suspension key = (%q, %v), want ErrKeyNotFound", value, err)
	}
}

func TestResumeOnActiveTenantConflicts(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")

	if _, err := g.Resume("tenant-a"); !errors.Is(err, impl.ErrResumeConflict) {
		t.Fatalf("Resume of an active tenant error = %v, want ErrResumeConflict", err)
	}

	status := mustStatus(t, g, "tenant-a")
	if status.State != impl.TenantStateActive || status.Epoch != 1 {
		t.Fatalf("status after conflicting Resume = %+v, want the untouched active generation 1", status)
	}
	if value := mustRead(t, g, "tenant-a", "alpha"); value != "one" {
		t.Fatalf("Get(tenant-a, alpha) = %q, want one", value)
	}
}

func TestWriteAfterResumeLandsInNewEpoch(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")
	mustSuspend(t, g, "tenant-a")

	if err := g.Write("tenant-a", "gamma", "three"); !errors.Is(err, impl.ErrTenantSuspended) {
		t.Fatalf("Write during the suspension error = %v, want ErrTenantSuspended", err)
	}

	mustResume(t, g, "tenant-a")
	mustWrite(t, g, "tenant-a", "beta", "two")

	if value := mustRead(t, g, "tenant-a", "beta"); value != "two" {
		t.Fatalf("Get(tenant-a, beta) = %q, want two", value)
	}
	status := mustStatus(t, g, "tenant-a")
	if status.Epoch != 2 || status.Private != 1 || status.Readable != 1 {
		t.Fatalf("status after the new write = %+v, want one readable entry at generation 2", status)
	}
	if _, err := g.Get("tenant-a", "gamma"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of the write rejected during the suspension error = %v, want ErrKeyNotFound", err)
	}
}

func TestWriteWithOldEpochMarkRejected(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")
	mustSuspend(t, g, "tenant-a")
	mustResume(t, g, "tenant-a")

	if err := g.Write("tenant-a", "alpha", "again"); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("Write to a key retired by the suspension error = %v, want ErrEpochStale", err)
	}
	if value, err := g.Get("tenant-a", "alpha"); !errors.Is(err, impl.ErrKeyNotFound) || value != "" {
		t.Fatalf("Get of the retired key after a rejected write = (%q, %v), want ErrKeyNotFound", value, err)
	}
	status := mustStatus(t, g, "tenant-a")
	if status.Private != 0 || status.Readable != 0 {
		t.Fatalf("status after the rejected write = %+v, want no entry stored", status)
	}
}

func TestWithdrawSharedCountIdempotenceAndUnknownSource(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "src-a", "own", "a")
	mustWrite(t, g, "src-b", "own", "b")
	mustWrite(t, g, "reader-c", "own", "c")

	const firstKey = "shared:src-a:first"
	const secondKey = "shared:src-a:second"
	mustWrite(t, g, "src-a", firstKey, "one")
	mustWrite(t, g, "src-a", secondKey, "two")
	if value := mustRead(t, g, "reader-c", firstKey); value != "one" {
		t.Fatalf("Get(reader-c, first shared key) = %q, want one", value)
	}

	count, err := g.WithdrawShared("src-a")
	if err != nil {
		t.Fatalf("WithdrawShared(src-a) failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("WithdrawShared(src-a) = %d, want 2", count)
	}
	for _, key := range []string{firstKey, secondKey} {
		if _, err := g.Get("reader-c", key); !errors.Is(err, impl.ErrKeyNotFound) {
			t.Fatalf("Get(reader-c, %q) after withdrawal error = %v, want ErrKeyNotFound", key, err)
		}
	}
	if value := mustRead(t, g, "src-a", "own"); value != "a" {
		t.Fatalf("private entry of src-a = %q, want a", value)
	}

	again, err := g.WithdrawShared("src-a")
	if err != nil {
		t.Fatalf("repeated WithdrawShared(src-a) failed: %v", err)
	}
	if again != 0 {
		t.Fatalf("repeated WithdrawShared(src-a) = %d, want 0", again)
	}
	if _, err := g.WithdrawShared("ghost"); !errors.Is(err, impl.ErrSharedSourceInvalid) {
		t.Fatalf("WithdrawShared(ghost) error = %v, want ErrSharedSourceInvalid", err)
	}
}

func TestAuditEventsAppendInOrder(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")
	mustSuspend(t, g, "tenant-a")
	if _, err := g.Suspend("tenant-a"); !errors.Is(err, impl.ErrAlreadySuspended) {
		t.Fatalf("repeated Suspend error = %v, want ErrAlreadySuspended", err)
	}
	mustResume(t, g, "tenant-a")
	if _, err := g.Resume("tenant-a"); !errors.Is(err, impl.ErrResumeConflict) {
		t.Fatalf("repeated Resume error = %v, want ErrResumeConflict", err)
	}
	if _, err := g.WithdrawShared("tenant-a"); err != nil {
		t.Fatalf("WithdrawShared(tenant-a) failed: %v", err)
	}

	events := g.AuditEvents()
	if len(events) != 5 {
		t.Fatalf("audit events = %d (%+v), want 5", len(events), events)
	}
	wantActions := []string{
		impl.AuditActionSuspend,
		impl.AuditActionReject,
		impl.AuditActionResume,
		impl.AuditActionReject,
		impl.AuditActionWithdraw,
	}
	wantEpochs := []uint64{1, 1, 2, 2, 2}
	for i, event := range events {
		if event.Action != wantActions[i] {
			t.Fatalf("event %d action = %q, want %q", i, event.Action, wantActions[i])
		}
		if event.Tenant != "tenant-a" {
			t.Fatalf("event %d tenant = %q, want tenant-a", i, event.Tenant)
		}
		if event.Epoch != wantEpochs[i] {
			t.Fatalf("event %d generation = %d, want %d", i, event.Epoch, wantEpochs[i])
		}
		if event.Seq == 0 {
			t.Fatalf("event %d has no sequence number", i)
		}
		if i > 0 && event.Seq <= events[i-1].Seq {
			t.Fatalf("event %d sequence %d does not follow %d", i, event.Seq, events[i-1].Seq)
		}
		if event.Result == "" {
			t.Fatalf("event %d has an empty result", i)
		}
	}
	if events[1].Result == events[0].Result {
		t.Fatalf("rejection result %q reads like a success", events[1].Result)
	}
	if events[3].Result == events[2].Result {
		t.Fatalf("rejection result %q reads like a success", events[3].Result)
	}
}

func TestSnapshotRestoreKeepsSuspension(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")
	mustSuspend(t, g, "tenant-a")

	data := mustSnapshot(t, g)

	restored := newGuard(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	status := mustStatus(t, restored, "tenant-a")
	if status.State != impl.TenantStateSuspended {
		t.Fatalf("restored state = %q, want %q", status.State, impl.TenantStateSuspended)
	}
	if status.Epoch != 1 || status.Quarantined != 1 {
		t.Fatalf("restored status = %+v, want generation 1 with one quarantined entry", status)
	}
	if value, err := restored.Get("tenant-a", "alpha"); !errors.Is(err, impl.ErrTenantSuspended) || value != "" {
		t.Fatalf("Get of a suspended tenant after Restore = (%q, %v), want ErrTenantSuspended", value, err)
	}

	epoch := mustResume(t, restored, "tenant-a")
	if epoch != 2 {
		t.Fatalf("Resume after Restore returned generation %d, want 2", epoch)
	}
	if _, err := restored.Get("tenant-a", "alpha"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("Get of the restored old key after Resume error = %v, want ErrKeyNotFound", err)
	}
}

func TestRestoreOlderSnapshotKeepsSuspension(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")

	beforeSuspension := mustSnapshot(t, g)
	mustSuspend(t, g, "tenant-a")

	if err := g.Restore(beforeSuspension); err != nil {
		t.Fatalf("Restore of the pre-suspension snapshot failed: %v", err)
	}
	status := mustStatus(t, g, "tenant-a")
	if status.State != impl.TenantStateSuspended {
		t.Fatalf("state after restoring a pre-suspension snapshot = %q, want %q", status.State, impl.TenantStateSuspended)
	}
	if status.Epoch != 1 {
		t.Fatalf("generation after the restore = %d, want 1", status.Epoch)
	}
	if value, err := g.Get("tenant-a", "alpha"); !errors.Is(err, impl.ErrTenantSuspended) || value != "" {
		t.Fatalf("Get after restoring a pre-suspension snapshot = (%q, %v), want ErrTenantSuspended", value, err)
	}

	fresh := newGuard(t)
	if err := fresh.Restore(beforeSuspension); err != nil {
		t.Fatalf("Restore into a new guard failed: %v", err)
	}
	freshStatus := mustStatus(t, fresh, "tenant-a")
	if freshStatus.State != impl.TenantStateActive || freshStatus.Epoch != 1 {
		t.Fatalf("status of a new guard restored from the pre-suspension snapshot = %+v, want active generation 1", freshStatus)
	}
	if value := mustRead(t, fresh, "tenant-a", "alpha"); value != "one" {
		t.Fatalf("Get(tenant-a, alpha) on the new guard = %q, want one", value)
	}
}

func TestInvalidSnapshotLeavesStateUntouched(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")

	badPayloads := [][]byte{
		[]byte("{not-json"),
		[]byte(""),
		[]byte(`{"version":"other-guard/v9","tenants":[]}`),
	}
	for _, payload := range badPayloads {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", string(payload), err)
		}
	}

	if value := mustRead(t, g, "tenant-a", "alpha"); value != "one" {
		t.Fatalf("Get after rejected snapshots = %q, want one", value)
	}
	status := mustStatus(t, g, "tenant-a")
	if status.State != impl.TenantStateActive || status.Epoch != 1 || status.Private != 1 {
		t.Fatalf("status after rejected snapshots = %+v, want the untouched tenant", status)
	}
	if stats := g.Stats(); stats.Entries != 1 || stats.Tenants != 1 {
		t.Fatalf("Stats after rejected snapshots = %+v, want one entry and one tenant", stats)
	}
}

func TestConcurrentReadsSeeWholeEntryOrSuspension(t *testing.T) {
	g := newGuard(t)
	mustWrite(t, g, "tenant-a", "alpha", "one")

	type observation struct {
		value string
		err   error
	}
	const readers = 8
	const loops = 100
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				value, err := g.Get("tenant-a", "alpha")
				out <- observation{value: value, err: err}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustSuspend(t, g, "tenant-a")
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		switch {
		case obs.err == nil && obs.value == "one":
		case errors.Is(obs.err, impl.ErrTenantSuspended) && obs.value == "":
		default:
			t.Fatalf("observed (%q, %v), want either the value or ErrTenantSuspended", obs.value, obs.err)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d reads, want %d", seen, readers*loops)
	}
	if value, err := g.Get("tenant-a", "alpha"); !errors.Is(err, impl.ErrTenantSuspended) || value != "" {
		t.Fatalf("final Get after Suspend = (%q, %v), want ErrTenantSuspended", value, err)
	}
}
