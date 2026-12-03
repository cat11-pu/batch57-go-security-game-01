package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-13"
)

func newStore(t *testing.T, grantTicks int) *impl.GrantCancelTombstone {
	t.Helper()
	g := impl.NewGrantCancelTombstone(grantTicks)
	if g == nil {
		t.Fatal("NewGrantCancelTombstone returned nil")
	}
	return g
}

func mustBegin(t *testing.T, g *impl.GrantCancelTombstone, sessionID, user, operation, digest string, tick int) string {
	t.Helper()
	id, err := g.BeginChallenge(sessionID, user, operation, digest, tick)
	if err != nil {
		t.Fatalf("BeginChallenge(%q, %q, %q, %q, %d) failed: %v", sessionID, user, operation, digest, tick, err)
	}
	if id == "" {
		t.Fatal("BeginChallenge returned an empty challenge number")
	}
	return id
}

func mustApprove(t *testing.T, g *impl.GrantCancelTombstone, challengeID, proof string, tick int) impl.Grant {
	t.Helper()
	grant, err := g.Approve(challengeID, proof, tick)
	if err != nil {
		t.Fatalf("Approve(%q, %q, %d) failed: %v", challengeID, proof, tick, err)
	}
	if grant.GrantID == "" {
		t.Fatal("Approve returned an empty grant number")
	}
	return grant
}

func TestBeginChallengeRejectsBlankFields(t *testing.T) {
	g := newStore(t, 5)
	if _, err := g.BeginChallenge("", "user-1", "op-1", "digest-1", 10); err == nil {
		t.Fatal("BeginChallenge accepted a blank session number")
	}
	if _, err := g.BeginChallenge("sess-1", "", "op-1", "digest-1", 10); err == nil {
		t.Fatal("BeginChallenge accepted a blank user")
	}
	if _, err := g.BeginChallenge("sess-1", "user-1", "", "digest-1", 10); err == nil {
		t.Fatal("BeginChallenge accepted a blank operation number")
	}
	if _, err := g.BeginChallenge("sess-1", "user-1", "op-1", "", 10); err == nil {
		t.Fatal("BeginChallenge accepted a blank digest")
	}
	if stats := g.Stats(); stats.Challenges != 0 || stats.Issued != 0 {
		t.Fatalf("Stats after rejected challenges = %+v, want no challenge and no grant", stats)
	}

	mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 11)
	if stats := g.Stats(); stats.Challenges != 1 {
		t.Fatalf("Stats after one challenge = %+v, want one challenge", stats)
	}
}

func TestApproveUnknownChallengeFails(t *testing.T) {
	g := newStore(t, 5)
	if _, err := g.Approve("challenge-missing", "digest-1", 10); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("Approve on an unknown challenge error = %v, want ErrChallengeNotFound", err)
	}
	if stats := g.Stats(); stats.Issued != 0 || stats.Challenges != 0 {
		t.Fatalf("Stats after rejected approval = %+v, want no grant", stats)
	}
}

func TestApproveRejectsMismatchedProof(t *testing.T) {
	g := newStore(t, 5)
	id := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	if _, err := g.Approve(id, "digest-wrong", 11); !errors.Is(err, impl.ErrProofMismatch) {
		t.Fatalf("Approve with a mismatched proof error = %v, want ErrProofMismatch", err)
	}
	if stats := g.Stats(); stats.Issued != 0 {
		t.Fatalf("Stats after mismatched proof = %+v, want no grant", stats)
	}

	grant := mustApprove(t, g, id, "digest-1", 12)
	if grant.Operation != "op-1" || grant.Digest != "digest-1" {
		t.Fatalf("grant after retry = %+v, want operation op-1 bound to digest-1", grant)
	}
	if stats := g.Stats(); stats.Issued != 1 {
		t.Fatalf("Stats after retried approval = %+v, want one grant", stats)
	}
}

func TestApproveIssuesOneBoundGrant(t *testing.T) {
	g := newStore(t, 3)
	id := mustBegin(t, g, "sess-9", "user-9", "op-9", "digest-9", 10)
	grant := mustApprove(t, g, id, "digest-9", 12)
	if grant.SessionID != "sess-9" || grant.User != "user-9" {
		t.Fatalf("grant identity = %+v, want sess-9/user-9", grant)
	}
	if grant.Operation != "op-9" || grant.Issued != 12 || grant.Expires != 15 {
		t.Fatalf("grant window = %+v, want operation op-9 issued at 12 and valid through 15", grant)
	}
	if grant.State != impl.GrantActive {
		t.Fatalf("grant state = %q, want %q", grant.State, impl.GrantActive)
	}

	if _, err := g.Approve(id, "digest-9", 13); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("second Approve on the same challenge error = %v, want ErrChallengeNotFound", err)
	}
	stored, ok := g.GrantOf(grant.GrantID)
	if !ok || stored.GrantID != grant.GrantID || stored.State != impl.GrantActive {
		t.Fatalf("stored grant = %+v/%v, want the single active grant", stored, ok)
	}
	if stats := g.Stats(); stats.Issued != 1 || stats.Challenges != 1 {
		t.Fatalf("Stats after one approval = %+v, want one challenge and one grant", stats)
	}
}

func TestConsumeRedeemsGrantOnlyOnce(t *testing.T) {
	g := newStore(t, 20)
	id := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	grant := mustApprove(t, g, id, "digest-1", 10)

	if err := g.Consume(grant.GrantID, "op-1", 11); err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	if err := g.Consume(grant.GrantID, "op-1", 12); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("second Consume error = %v, want ErrGrantConsumed", err)
	}
	stored, ok := g.GrantOf(grant.GrantID)
	if !ok || stored.State != impl.GrantConsumed {
		t.Fatalf("grant after redemption = %+v/%v, want state %q", stored, ok, impl.GrantConsumed)
	}
	if stats := g.Stats(); stats.Consumed != 1 {
		t.Fatalf("Stats after redemption = %+v, want one consumption", stats)
	}
}

func TestConsumeRequiresMatchingOperation(t *testing.T) {
	g := newStore(t, 20)
	id := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	grant := mustApprove(t, g, id, "digest-1", 10)

	if err := g.Consume(grant.GrantID, "op-other", 11); !errors.Is(err, impl.ErrOperationMismatch) {
		t.Fatalf("Consume with a foreign operation error = %v, want ErrOperationMismatch", err)
	}
	stored, ok := g.GrantOf(grant.GrantID)
	if !ok || stored.State != impl.GrantActive {
		t.Fatalf("grant after mismatched operation = %+v/%v, want an active grant", stored, ok)
	}
	if err := g.Consume(grant.GrantID, "op-1", 12); err != nil {
		t.Fatalf("Consume with the bound operation failed: %v", err)
	}
	if stats := g.Stats(); stats.Consumed != 1 {
		t.Fatalf("Stats after mismatched and correct Consume = %+v, want one consumption", stats)
	}
}

func TestConsumeExpiryBoundary(t *testing.T) {
	g := newStore(t, 5)
	first := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	grant := mustApprove(t, g, first, "digest-1", 12)
	if err := g.Consume(grant.GrantID, "op-1", 17); err != nil {
		t.Fatalf("Consume on the last valid tick failed: %v", err)
	}

	second := mustBegin(t, g, "sess-2", "user-2", "op-2", "digest-2", 100)
	late := mustApprove(t, g, second, "digest-2", 102)
	if err := g.Consume(late.GrantID, "op-2", 108); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume one tick past the window error = %v, want ErrGrantExpired", err)
	}
	stored, ok := g.GrantOf(late.GrantID)
	if !ok || stored.State != impl.GrantExpired {
		t.Fatalf("grant after expiry = %+v/%v, want state %q", stored, ok, impl.GrantExpired)
	}
	if ok, err := g.TombstoneOf("op-2"); ok || err != nil {
		t.Fatalf("TombstoneOf(op-2) after expiry = %v/%v, want no tombstone", ok, err)
	}
	if stats := g.Stats(); stats.Expired != 1 || stats.Consumed != 1 {
		t.Fatalf("Stats after expiry = %+v, want one expired and one consumed grant", stats)
	}
}

func TestCancelVoidsGrantAndBlocksConsume(t *testing.T) {
	g := newStore(t, 20)
	id := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	grant := mustApprove(t, g, id, "digest-1", 10)

	if err := g.CancelOperation("op-1", 11); err != nil {
		t.Fatalf("CancelOperation failed: %v", err)
	}
	if ok, err := g.TombstoneOf("op-1"); !ok || err != nil {
		t.Fatalf("TombstoneOf(op-1) after cancellation = %v/%v, want a tombstone", ok, err)
	}
	stored, ok := g.GrantOf(grant.GrantID)
	if !ok || stored.State != impl.GrantVoided {
		t.Fatalf("grant after cancellation = %+v/%v, want state %q", stored, ok, impl.GrantVoided)
	}
	if err := g.Consume(grant.GrantID, "op-1", 11); !errors.Is(err, impl.ErrOperationCancelled) {
		t.Fatalf("Consume after cancellation error = %v, want ErrOperationCancelled", err)
	}
	stored, ok = g.GrantOf(grant.GrantID)
	if !ok || stored.State != impl.GrantVoided {
		t.Fatalf("grant after blocked Consume = %+v/%v, want the voided grant to stay voided", stored, ok)
	}
	if stats := g.Stats(); stats.Cancelled != 1 || stats.Consumed != 0 {
		t.Fatalf("Stats after cancellation = %+v, want one cancellation and no consumption", stats)
	}
}

func TestCancelUnknownOperationFails(t *testing.T) {
	g := newStore(t, 5)
	if err := g.CancelOperation("op-ghost", 10); !errors.Is(err, impl.ErrOperationNotFound) {
		t.Fatalf("CancelOperation on an unknown operation error = %v, want ErrOperationNotFound", err)
	}
	if ok, err := g.TombstoneOf("op-ghost"); ok || !errors.Is(err, impl.ErrOperationNotFound) {
		t.Fatalf("TombstoneOf on an unknown operation = %v/%v, want false with ErrOperationNotFound", ok, err)
	}
	if stats := g.Stats(); stats.Cancelled != 0 {
		t.Fatalf("Stats after rejected cancellation = %+v, want no cancellation", stats)
	}
}

func TestRepeatCancelIsIdempotent(t *testing.T) {
	g := newStore(t, 20)
	id := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	grant := mustApprove(t, g, id, "digest-1", 10)

	if err := g.CancelOperation("op-1", 11); err != nil {
		t.Fatalf("first CancelOperation failed: %v", err)
	}
	if err := g.CancelOperation("op-1", 12); err != nil {
		t.Fatalf("second CancelOperation failed: %v", err)
	}
	if stats := g.Stats(); stats.Cancelled != 1 {
		t.Fatalf("Stats after two cancellations = %+v, want one cancellation", stats)
	}
	stored, ok := g.GrantOf(grant.GrantID)
	if !ok || stored.State != impl.GrantVoided {
		t.Fatalf("grant after repeated cancellation = %+v/%v, want the voided grant unchanged", stored, ok)
	}
	if ok, err := g.TombstoneOf("op-1"); !ok || err != nil {
		t.Fatalf("TombstoneOf(op-1) after repeated cancellation = %v/%v, want one tombstone", ok, err)
	}
}

func TestExpireKeepsCancellationTombstone(t *testing.T) {
	g := newStore(t, 3)
	id := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	mustApprove(t, g, id, "digest-1", 10)
	if err := g.CancelOperation("op-1", 11); err != nil {
		t.Fatalf("CancelOperation failed: %v", err)
	}

	g.Expire(100000)
	if ok, err := g.TombstoneOf("op-1"); !ok || err != nil {
		t.Fatalf("TombstoneOf(op-1) after Expire = %v/%v, want the tombstone to be retained", ok, err)
	}
	if err := g.CancelOperation("op-1", 100001); err != nil {
		t.Fatalf("CancelOperation on the retained tombstone failed: %v", err)
	}
	if stats := g.Stats(); stats.Cancelled != 1 {
		t.Fatalf("Stats after Expire = %+v, want one cancellation", stats)
	}
}

func TestSnapshotRestoreKeepsTombstoneAndGrantWindow(t *testing.T) {
	g := newStore(t, 4)
	first := mustBegin(t, g, "sess-a", "user-a", "op-a", "digest-a", 10)
	active := mustApprove(t, g, first, "digest-a", 10)
	second := mustBegin(t, g, "sess-b", "user-b", "op-b", "digest-b", 10)
	voided := mustApprove(t, g, second, "digest-b", 10)
	if err := g.CancelOperation("op-b", 11); err != nil {
		t.Fatalf("CancelOperation failed: %v", err)
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newStore(t, 99)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if ok, err := restored.TombstoneOf("op-b"); !ok || err != nil {
		t.Fatalf("restored TombstoneOf(op-b) = %v/%v, want the tombstone to survive", ok, err)
	}
	storedActive, ok := restored.GrantOf(active.GrantID)
	if !ok || storedActive.State != impl.GrantActive || storedActive.Expires != active.Expires {
		t.Fatalf("restored active grant = %+v/%v, want the same window through tick %d", storedActive, ok, active.Expires)
	}
	if err := restored.Consume(active.GrantID, "op-a", active.Expires); err != nil {
		t.Fatalf("Consume on the restored window boundary failed: %v", err)
	}
	if err := restored.Consume(voided.GrantID, "op-b", 12); !errors.Is(err, impl.ErrOperationCancelled) {
		t.Fatalf("Consume of the restored cancelled operation error = %v, want ErrOperationCancelled", err)
	}
	if stats := restored.Stats(); stats.Issued != 2 || stats.Cancelled != 1 || stats.Consumed != 1 {
		t.Fatalf("restored Stats = %+v, want counters to continue from the snapshot", stats)
	}
}

func TestRestoreRejectsInvalidSnapshot(t *testing.T) {
	g := newStore(t, 5)
	id := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	grant := mustApprove(t, g, id, "digest-1", 10)

	if err := g.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	stored, ok := g.GrantOf(grant.GrantID)
	if !ok || stored.State != impl.GrantActive {
		t.Fatalf("grant after rejected Restore = %+v/%v, want the untouched active grant", stored, ok)
	}
	if err := g.Consume(grant.GrantID, "op-1", 11); err != nil {
		t.Fatalf("Consume after rejected Restore failed: %v", err)
	}
}

func TestConcurrentConsumeHasSingleWinner(t *testing.T) {
	g := newStore(t, 100)
	id := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	grant := mustApprove(t, g, id, "digest-1", 10)

	const workers = 16
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- g.Consume(grant.GrantID, "op-1", 11)
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	successes := 0
	rejections := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrGrantConsumed):
			rejections++
		default:
			t.Fatalf("unexpected concurrent Consume result: %v", err)
		}
	}
	if successes != 1 || rejections != workers-1 {
		t.Fatalf("concurrent Consume results = %d successes and %d rejections, want 1 and %d", successes, rejections, workers-1)
	}
	if stats := g.Stats(); stats.Consumed != 1 {
		t.Fatalf("Stats after concurrent Consume = %+v, want one consumption", stats)
	}
}

func TestConcurrentCancelIsIdempotent(t *testing.T) {
	g := newStore(t, 100)
	id := mustBegin(t, g, "sess-1", "user-1", "op-1", "digest-1", 10)
	grant := mustApprove(t, g, id, "digest-1", 10)

	const workers = 16
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- g.CancelOperation("op-1", 11)
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	for err := range results {
		if err != nil {
			t.Fatalf("concurrent CancelOperation returned an error: %v", err)
		}
	}
	if stats := g.Stats(); stats.Cancelled != 1 {
		t.Fatalf("Stats after concurrent cancellations = %+v, want one cancellation", stats)
	}
	stored, ok := g.GrantOf(grant.GrantID)
	if !ok || stored.State != impl.GrantVoided {
		t.Fatalf("grant after concurrent cancellations = %+v/%v, want the voided grant", stored, ok)
	}
	if ok, err := g.TombstoneOf("op-1"); !ok || err != nil {
		t.Fatalf("TombstoneOf(op-1) after concurrent cancellations = %v/%v, want one tombstone", ok, err)
	}
}
