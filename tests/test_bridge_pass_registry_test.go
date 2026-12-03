package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-10"
)

func newRegistry(t *testing.T, bridgeTicks int64) *impl.BridgePassRegistry {
	t.Helper()
	r := impl.NewBridgePassRegistry(bridgeTicks)
	if r == nil {
		t.Fatal("NewBridgePassRegistry returned nil")
	}
	return r
}

func mustRegister(t *testing.T, r *impl.BridgePassRegistry, credentialID, user string, tick int64) {
	t.Helper()
	if err := r.Register(credentialID, user, tick); err != nil {
		t.Fatalf("Register(%q, %q, %d) failed: %v", credentialID, user, tick, err)
	}
}

func mustRotate(t *testing.T, r *impl.BridgePassRegistry, credentialID, requestID string, tick int64) impl.Generation {
	t.Helper()
	generation, err := r.Rotate(credentialID, requestID, tick)
	if err != nil {
		t.Fatalf("Rotate(%q, %q, %d) failed: %v", credentialID, requestID, tick, err)
	}
	return generation
}

func mustIssue(t *testing.T, r *impl.BridgePassRegistry, credentialID string, requestStart, tick int64) impl.BridgePass {
	t.Helper()
	pass, err := r.IssuePass(credentialID, requestStart, tick)
	if err != nil {
		t.Fatalf("IssuePass(%q, %d, %d) failed: %v", credentialID, requestStart, tick, err)
	}
	return pass
}

func mustAuthorize(t *testing.T, r *impl.BridgePassRegistry, credentialID string, generation impl.Generation, passID string, requestStart, tick int64) {
	t.Helper()
	if err := r.Authorize(credentialID, generation, passID, requestStart, tick); err != nil {
		t.Fatalf("Authorize(%q, %d, %q, %d, %d) failed: %v", credentialID, generation, passID, requestStart, tick, err)
	}
}

func TestRegisterIsIdempotentForSameUser(t *testing.T) {
	r := newRegistry(t, 20)
	mustRegister(t, r, "cred-a", "user-1", 5)
	mustRegister(t, r, "cred-a", "user-1", 9)

	stats := r.Stats()
	if stats.Credentials != 1 || stats.Revoked != 0 {
		t.Fatalf("Stats after repeated Register = %+v, want one live credential", stats)
	}

	mustRotate(t, r, "cred-a", "rot-1", 10)
	mustRegister(t, r, "cred-a", "user-1", 11)
	generation := mustRotate(t, r, "cred-a", "rot-2", 12)
	if generation != 3 {
		t.Fatalf("generation after re-register and rotation = %d, want 3", generation)
	}
}

func TestUnknownCredentialIsRejected(t *testing.T) {
	r := newRegistry(t, 20)
	if _, err := r.Rotate("missing", "rot-1", 1); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Rotate on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := r.IssuePass("missing", 1, 2); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("IssuePass on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if err := r.Authorize("missing", 1, "bp-000001", 1, 3); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Authorize on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if err := r.Revoke("missing", 4); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Revoke on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	r := newRegistry(t, 20)
	mustRegister(t, r, "cred-a", "user-1", 0)

	first := mustRotate(t, r, "cred-a", "rot-1", 10)
	if first != 2 {
		t.Fatalf("first rotation generation = %d, want 2", first)
	}
	second := mustRotate(t, r, "cred-a", "rot-2", 20)
	if second != 3 {
		t.Fatalf("second rotation generation = %d, want 3", second)
	}
	if second <= first {
		t.Fatalf("rotation generation went from %d to %d, want strictly increasing", first, second)
	}
}

func TestIssuePassBindsCredentialUserAndGeneration(t *testing.T) {
	r := newRegistry(t, 20)
	mustRegister(t, r, "cred-a", "user-1", 0)

	pass := mustIssue(t, r, "cred-a", 5, 6)
	if pass.PassID == "" {
		t.Fatal("IssuePass returned an empty pass number")
	}
	if pass.CredentialID != "" || pass.User != "" || pass.Generation != 0 ||
		pass.RequestStart != 0 || pass.Issued != 0 || pass.State != "" {
		t.Fatalf("IssuePass returned ownership fields %+v, want only the pass number", pass)
	}

	stored, err := r.PassOf(pass.PassID)
	if err != nil {
		t.Fatalf("PassOf(%q) failed: %v", pass.PassID, err)
	}
	if stored.CredentialID != "cred-a" || stored.User != "user-1" {
		t.Fatalf("stored pass owner = %q/%q, want cred-a/user-1", stored.CredentialID, stored.User)
	}
	if stored.Generation != 1 {
		t.Fatalf("stored pass generation = %d, want 1", stored.Generation)
	}
	if stored.RequestStart != 5 || stored.Issued != 6 {
		t.Fatalf("stored pass ticks = start %d issued %d, want 5/6", stored.RequestStart, stored.Issued)
	}
	if stored.State != impl.PassIssued {
		t.Fatalf("stored pass state = %q, want %q", stored.State, impl.PassIssued)
	}

	second := mustIssue(t, r, "cred-a", 5, 7)
	if second.PassID == pass.PassID {
		t.Fatalf("two passes share the number %q", pass.PassID)
	}
	if _, err := r.PassOf("bp-missing"); !errors.Is(err, impl.ErrPassNotFound) {
		t.Fatalf("PassOf on an unknown pass error = %v, want ErrPassNotFound", err)
	}
}

func TestOldGenerationIssuanceInsideBridgeWindow(t *testing.T) {
	r := newRegistry(t, 10)
	mustRegister(t, r, "cred-a", "user-1", 0)
	mustRotate(t, r, "cred-a", "rot-1", 100)

	old := mustIssue(t, r, "cred-a", 90, 105)
	storedOld, err := r.PassOf(old.PassID)
	if err != nil {
		t.Fatalf("PassOf(%q) failed: %v", old.PassID, err)
	}
	if storedOld.Generation != 1 {
		t.Fatalf("pass for a request started before the rotation has generation %d, want 1", storedOld.Generation)
	}
	mustAuthorize(t, r, "cred-a", 1, old.PassID, 90, 106)

	if _, err := r.IssuePass("cred-a", 90, 111); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old-generation IssuePass past the bridge window error = %v, want ErrGenerationStale", err)
	}
	fresh := mustIssue(t, r, "cred-a", 110, 112)
	storedFresh, err := r.PassOf(fresh.PassID)
	if err != nil {
		t.Fatalf("PassOf(%q) failed: %v", fresh.PassID, err)
	}
	if storedFresh.Generation != 2 {
		t.Fatalf("pass for a request started after the rotation has generation %d, want 2", storedFresh.Generation)
	}
}

func TestPassOfAnotherCredentialIsRejected(t *testing.T) {
	r := newRegistry(t, 20)
	mustRegister(t, r, "cred-a", "user-a", 0)
	mustRegister(t, r, "cred-b", "user-b", 0)
	passA := mustIssue(t, r, "cred-a", 1, 2)
	passB := mustIssue(t, r, "cred-b", 1, 2)

	if err := r.Authorize("cred-b", 1, passA.PassID, 1, 3); !errors.Is(err, impl.ErrPassOwnerMismatch) {
		t.Fatalf("Authorize with a pass of another credential error = %v, want ErrPassOwnerMismatch", err)
	}
	if err := r.Authorize("cred-a", 1, passB.PassID, 1, 4); !errors.Is(err, impl.ErrPassOwnerMismatch) {
		t.Fatalf("Authorize with a pass of another credential error = %v, want ErrPassOwnerMismatch", err)
	}

	mustAuthorize(t, r, "cred-a", 1, passA.PassID, 1, 5)
	mustAuthorize(t, r, "cred-b", 1, passB.PassID, 1, 6)
	stats := r.Stats()
	if stats.Authorized != 2 || stats.Consumed != 2 {
		t.Fatalf("Stats after owner checks = %+v, want two consumed passes", stats)
	}
}

func TestAuthorizeConsumesPassOnlyOnce(t *testing.T) {
	r := newRegistry(t, 20)
	mustRegister(t, r, "cred-a", "user-1", 0)
	pass := mustIssue(t, r, "cred-a", 3, 4)

	mustAuthorize(t, r, "cred-a", 1, pass.PassID, 3, 5)
	if err := r.Authorize("cred-a", 1, pass.PassID, 3, 6); !errors.Is(err, impl.ErrPassConsumed) {
		t.Fatalf("second Authorize error = %v, want ErrPassConsumed", err)
	}

	stored, err := r.PassOf(pass.PassID)
	if err != nil {
		t.Fatalf("PassOf after authorization failed: %v", err)
	}
	if stored.State != impl.PassConsumed {
		t.Fatalf("pass state after authorization = %q, want %q", stored.State, impl.PassConsumed)
	}
	stats := r.Stats()
	if stats.Authorized != 1 || stats.Consumed != 1 || stats.Live != 0 {
		t.Fatalf("Stats after one authorization = %+v, want one consumed pass", stats)
	}
}

func TestAuthorizeRejectsStaleGeneration(t *testing.T) {
	r := newRegistry(t, 50)
	mustRegister(t, r, "cred-a", "user-1", 0)
	old := mustIssue(t, r, "cred-a", 0, 1)
	mustRotate(t, r, "cred-a", "rot-1", 10)

	if err := r.Authorize("cred-a", 2, old.PassID, 0, 11); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Authorize of an old-generation pass with the new generation error = %v, want ErrGenerationStale", err)
	}
	mustAuthorize(t, r, "cred-a", 1, old.PassID, 0, 12)

	fresh := mustIssue(t, r, "cred-a", 10, 13)
	if err := r.Authorize("cred-a", 1, fresh.PassID, 10, 14); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Authorize of a new-generation pass with the old generation error = %v, want ErrGenerationStale", err)
	}
	mustAuthorize(t, r, "cred-a", 2, fresh.PassID, 10, 15)
}

func TestRevokeInvalidatesLivePass(t *testing.T) {
	r := newRegistry(t, 100)
	mustRegister(t, r, "cred-a", "user-1", 0)
	pass := mustIssue(t, r, "cred-a", 0, 1)

	if err := r.Revoke("cred-a", 2); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := r.Authorize("cred-a", 1, pass.PassID, 0, 3); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Authorize after Revoke error = %v, want ErrCredentialRevoked", err)
	}

	stored, err := r.PassOf(pass.PassID)
	if err != nil {
		t.Fatalf("PassOf after Revoke failed: %v", err)
	}
	if stored.State != impl.PassInvalidated {
		t.Fatalf("pass state after Revoke = %q, want %q", stored.State, impl.PassInvalidated)
	}
	stats := r.Stats()
	if stats.Revoked != 1 || stats.Invalidated != 1 || stats.Authorized != 0 {
		t.Fatalf("Stats after Revoke = %+v, want one revoked credential and one invalidated pass", stats)
	}
	if err := r.Revoke("cred-a", 4); err != nil {
		t.Fatalf("repeated Revoke failed: %v", err)
	}
}

func TestRevokedCredentialRejectsRotationAndIssuance(t *testing.T) {
	r := newRegistry(t, 20)
	mustRegister(t, r, "cred-a", "user-1", 0)
	if err := r.Revoke("cred-a", 1); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}

	if _, err := r.Rotate("cred-a", "rot-1", 2); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Rotate on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if _, err := r.IssuePass("cred-a", 0, 3); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("IssuePass on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}

	mustRegister(t, r, "cred-a", "user-1", 4)
	if _, err := r.Rotate("cred-a", "rot-2", 5); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Rotate after idempotent Register on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if stats := r.Stats(); stats.Revoked != 1 || stats.Credentials != 1 {
		t.Fatalf("Stats after revoked re-register = %+v, want one revoked credential", stats)
	}
}

func TestExpireDropsPassAndAuthorizeReturnsNotFound(t *testing.T) {
	r := newRegistry(t, 10)
	mustRegister(t, r, "cred-a", "user-1", 0)
	pass := mustIssue(t, r, "cred-a", 0, 5)

	if removed := r.Expire(15); removed != 0 {
		t.Fatalf("Expire at the window edge removed %d passes, want 0", removed)
	}
	if removed := r.Expire(16); removed != 1 {
		t.Fatalf("Expire past the window removed %d passes, want 1", removed)
	}
	if err := r.Authorize("cred-a", 1, pass.PassID, 0, 17); !errors.Is(err, impl.ErrPassNotFound) {
		t.Fatalf("Authorize with a removed pass error = %v, want ErrPassNotFound", err)
	}
	if removed := r.Expire(17); removed != 0 {
		t.Fatalf("second Expire removed %d passes, want 0", removed)
	}
	if stats := r.Stats(); stats.Expired != 1 || stats.Live != 0 {
		t.Fatalf("Stats after Expire = %+v, want one expired pass and no live pass", stats)
	}
}

func TestSnapshotRestoreKeepsOwnershipAndConsumption(t *testing.T) {
	r := newRegistry(t, 100)
	mustRegister(t, r, "cred-a", "user-a", 0)
	mustRegister(t, r, "cred-b", "user-b", 0)
	passA := mustIssue(t, r, "cred-a", 0, 1)
	passB := mustIssue(t, r, "cred-b", 0, 1)
	mustAuthorize(t, r, "cred-a", 1, passA.PassID, 0, 2)

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newRegistry(t, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	storedA, err := restored.PassOf(passA.PassID)
	if err != nil {
		t.Fatalf("PassOf after Restore failed: %v", err)
	}
	if storedA.State != impl.PassConsumed || storedA.CredentialID != "cred-a" || storedA.User != "user-a" {
		t.Fatalf("restored pass A = %+v, want consumed cred-a/user-a", storedA)
	}
	storedB, err := restored.PassOf(passB.PassID)
	if err != nil {
		t.Fatalf("PassOf after Restore failed: %v", err)
	}
	if storedB.State != impl.PassIssued || storedB.CredentialID != "cred-b" || storedB.User != "user-b" {
		t.Fatalf("restored pass B = %+v, want issued cred-b/user-b", storedB)
	}

	if err := restored.Authorize("cred-a", 1, passA.PassID, 0, 3); !errors.Is(err, impl.ErrPassConsumed) {
		t.Fatalf("Authorize of a restored consumed pass error = %v, want ErrPassConsumed", err)
	}
	if err := restored.Authorize("cred-b", 1, passA.PassID, 0, 3); !errors.Is(err, impl.ErrPassOwnerMismatch) {
		t.Fatalf("Authorize of a restored pass against another credential error = %v, want ErrPassOwnerMismatch", err)
	}
	mustAuthorize(t, restored, "cred-b", 1, passB.PassID, 0, 4)

	stats := restored.Stats()
	if stats.Credentials != 2 || stats.Consumed != 2 || stats.Authorized != 2 || stats.Live != 0 {
		t.Fatalf("Stats after Restore and authorization = %+v, want two credentials and two consumed passes", stats)
	}
}

func TestRestoreRejectsInvalidSnapshotWithoutChangingState(t *testing.T) {
	r := newRegistry(t, 50)
	mustRegister(t, r, "cred-a", "user-1", 0)
	pass := mustIssue(t, r, "cred-a", 0, 1)

	if err := r.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := r.Restore([]byte("{}")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty snapshot error = %v, want ErrInvalidSnapshot", err)
	}

	stored, err := r.PassOf(pass.PassID)
	if err != nil {
		t.Fatalf("PassOf after rejected Restore failed: %v", err)
	}
	if stored.State != impl.PassIssued {
		t.Fatalf("pass state after rejected Restore = %q, want %q", stored.State, impl.PassIssued)
	}
	mustAuthorize(t, r, "cred-a", 1, pass.PassID, 0, 2)
	if stats := r.Stats(); stats.Authorized != 1 || stats.Credentials != 1 {
		t.Fatalf("Stats after rejected Restore and authorization = %+v, want one live credential", stats)
	}
}

func TestConcurrentAuthorizeConsumesExactlyOnce(t *testing.T) {
	r := newRegistry(t, 1000)
	mustRegister(t, r, "cred-a", "user-1", 0)
	pass := mustIssue(t, r, "cred-a", 0, 1)

	const workers = 16
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- r.Authorize("cred-a", 1, pass.PassID, 0, 2)
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	passed, consumed, other := 0, 0, 0
	for err := range results {
		switch {
		case err == nil:
			passed++
		case errors.Is(err, impl.ErrPassConsumed):
			consumed++
		default:
			other++
		}
	}
	if passed != 1 || consumed != workers-1 || other != 0 {
		t.Fatalf("concurrent Authorize results = %d passed, %d consumed, %d other; want 1/15/0", passed, consumed, other)
	}
	if stats := r.Stats(); stats.Authorized != 1 || stats.Consumed != 1 {
		t.Fatalf("Stats after concurrent Authorize = %+v, want one consumed pass", stats)
	}
}

func TestRevokeDoesNotAffectOtherCredentials(t *testing.T) {
	r := newRegistry(t, 100)
	mustRegister(t, r, "cred-a", "user-a", 0)
	mustRegister(t, r, "cred-b", "user-b", 0)
	passA := mustIssue(t, r, "cred-a", 0, 1)
	passB := mustIssue(t, r, "cred-b", 0, 1)

	if err := r.Revoke("cred-a", 2); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	mustAuthorize(t, r, "cred-b", 1, passB.PassID, 0, 3)
	if err := r.Authorize("cred-a", 1, passA.PassID, 0, 3); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Authorize on the revoked credential error = %v, want ErrCredentialRevoked", err)
	}

	stats := r.Stats()
	if stats.Revoked != 1 || stats.Invalidated != 1 || stats.Consumed != 1 || stats.Authorized != 1 {
		t.Fatalf("Stats after revoking one credential = %+v, want one revoked, one invalidated and one consumed pass", stats)
	}
}
