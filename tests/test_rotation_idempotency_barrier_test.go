package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-07"
)

func newBarrier(t *testing.T, bridgeTicks int) *impl.RotationIdempotencyBarrier {
	t.Helper()
	b := impl.NewRotationIdempotencyBarrier(bridgeTicks)
	if b == nil {
		t.Fatal("NewRotationIdempotencyBarrier returned nil")
	}
	return b
}

func mustRegister(t *testing.T, b *impl.RotationIdempotencyBarrier, credentialID, user string, tick int64) {
	t.Helper()
	if err := b.Register(credentialID, user, tick); err != nil {
		t.Fatalf("Register(%q, %q, %d) failed: %v", credentialID, user, tick, err)
	}
}

func mustRotate(t *testing.T, b *impl.RotationIdempotencyBarrier, credentialID, requestID string, tick int64) impl.Generation {
	t.Helper()
	gen, err := b.Rotate(credentialID, requestID, tick)
	if err != nil {
		t.Fatalf("Rotate(%q, %q, %d) failed: %v", credentialID, requestID, tick, err)
	}
	return gen
}

func TestRegisterRejectsBlankCredential(t *testing.T) {
	b := newBarrier(t, 4)
	if err := b.Register("", "user-a", 10); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Register with a blank credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, ok := b.GenerationOf(""); ok {
		t.Fatal("a rejected Register left a generation behind")
	}

	mustRegister(t, b, "cred-a", "user-a", 11)
	gen, ok := b.GenerationOf("cred-a")
	if !ok {
		t.Fatal("GenerationOf(cred-a) reports no credential after Register")
	}
	if gen != 1 {
		t.Fatalf("first generation = %d, want 1", gen)
	}
	if stats := b.Stats(); stats.Credentials != 1 {
		t.Fatalf("Stats = %+v, want one credential", stats)
	}
}

func TestRegisterTakesLatestUserWithoutAdvancing(t *testing.T) {
	b := newBarrier(t, 4)
	mustRegister(t, b, "cred-a", "user-first", 10)
	mustRegister(t, b, "cred-a", "user-last", 11)

	gen, ok := b.GenerationOf("cred-a")
	if !ok || gen != 1 {
		t.Fatalf("generation after repeated Register = %d/%v, want 1", gen, ok)
	}

	next := mustRotate(t, b, "cred-a", "req-alpha", 20)
	if next != 2 {
		t.Fatalf("first rotation generation = %d, want 2", next)
	}
	attempts, err := b.Attempts("cred-a")
	if err != nil {
		t.Fatalf("Attempts failed: %v", err)
	}
	if len(attempts) != 1 {
		t.Fatalf("attempt count = %d, want 1", len(attempts))
	}
	if got := attempts[0]; string(got.RequestID) != "req-alpha" || got.User != "user-last" || got.Tick != 20 {
		t.Fatalf("attempt = %+v, want req-alpha by user-last at tick 20", got)
	}
	if attempts[0].Result != impl.AttemptCommitted {
		t.Fatalf("attempt result = %q, want %q", attempts[0].Result, impl.AttemptCommitted)
	}
}

func TestRotateUnknownCredentialFails(t *testing.T) {
	b := newBarrier(t, 4)
	if _, err := b.Rotate("missing", "req-1", 10); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Rotate on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, ok := b.GenerationOf("missing"); ok {
		t.Fatal("a rejected Rotate created a credential")
	}
	if stats := b.Stats(); stats.Credentials != 0 || stats.Committed != 0 {
		t.Fatalf("Stats after a rejected Rotate = %+v, want an empty barrier", stats)
	}
}

func TestRotateRejectsBlankRequestID(t *testing.T) {
	b := newBarrier(t, 4)
	mustRegister(t, b, "cred-a", "user-a", 10)

	if _, err := b.Rotate("cred-a", "", 20); err == nil {
		t.Fatal("Rotate with a blank request number returned no error")
	}
	gen, ok := b.GenerationOf("cred-a")
	if !ok || gen != 1 {
		t.Fatalf("generation after a blank request = %d/%v, want the untouched 1", gen, ok)
	}
	attempts, err := b.Attempts("cred-a")
	if err != nil {
		t.Fatalf("Attempts failed: %v", err)
	}
	if len(attempts) != 0 {
		t.Fatalf("blank request left %d attempts, want none", len(attempts))
	}
}

func TestRotateAdvancesGenerationOneLevelPerRequest(t *testing.T) {
	b := newBarrier(t, 4)
	mustRegister(t, b, "cred-a", "user-a", 5)

	if got := mustRotate(t, b, "cred-a", "req-1", 10); got != 2 {
		t.Fatalf("first rotation generation = %d, want 2", got)
	}
	if got := mustRotate(t, b, "cred-a", "req-2", 11); got != 3 {
		t.Fatalf("second rotation generation = %d, want 3", got)
	}
	if got := mustRotate(t, b, "cred-a", "req-3", 12); got != 4 {
		t.Fatalf("third rotation generation = %d, want 4", got)
	}
	gen, ok := b.GenerationOf("cred-a")
	if !ok || gen != 4 {
		t.Fatalf("final generation = %d/%v, want 4", gen, ok)
	}

	attempts, err := b.Attempts("cred-a")
	if err != nil {
		t.Fatalf("Attempts failed: %v", err)
	}
	if len(attempts) != 3 {
		t.Fatalf("attempt count = %d, want 3", len(attempts))
	}
	for i, want := range []string{"req-1", "req-2", "req-3"} {
		if string(attempts[i].RequestID) != want {
			t.Fatalf("attempt %d request = %q, want %q", i, attempts[i].RequestID, want)
		}
	}
	if stats := b.Stats(); stats.Credentials != 1 || stats.Committed != 3 || stats.Conflicts != 0 || stats.Replayed != 0 {
		t.Fatalf("Stats = %+v, want one credential with three commits", stats)
	}
}

func TestAttemptsTrackEachCredentialInOrder(t *testing.T) {
	b := newBarrier(t, 4)
	mustRegister(t, b, "cred-a", "alice", 5)
	mustRegister(t, b, "cred-b", "bob", 6)
	mustRotate(t, b, "cred-a", "a-first", 10)
	mustRotate(t, b, "cred-b", "b-first", 11)
	mustRotate(t, b, "cred-a", "a-second", 12)

	attemptsA, err := b.Attempts("cred-a")
	if err != nil {
		t.Fatalf("Attempts(cred-a) failed: %v", err)
	}
	if len(attemptsA) != 2 {
		t.Fatalf("cred-a attempt count = %d, want 2", len(attemptsA))
	}
	if got := attemptsA[0]; string(got.RequestID) != "a-first" || got.User != "alice" || got.Tick != 10 {
		t.Fatalf("cred-a first attempt = %+v, want a-first by alice at tick 10", got)
	}
	if got := attemptsA[1]; string(got.RequestID) != "a-second" || got.User != "alice" || got.Tick != 12 {
		t.Fatalf("cred-a second attempt = %+v, want a-second by alice at tick 12", got)
	}

	attemptsB, err := b.Attempts("cred-b")
	if err != nil {
		t.Fatalf("Attempts(cred-b) failed: %v", err)
	}
	if len(attemptsB) != 1 {
		t.Fatalf("cred-b attempt count = %d, want 1", len(attemptsB))
	}
	if got := attemptsB[0]; string(got.RequestID) != "b-first" || got.User != "bob" || got.Tick != 11 {
		t.Fatalf("cred-b attempt = %+v, want b-first by bob at tick 11", got)
	}
	if got := attemptsB[0].Result; got != impl.AttemptCommitted {
		t.Fatalf("cred-b attempt result = %q, want %q", got, impl.AttemptCommitted)
	}
}

func TestAttemptsUnknownCredentialFails(t *testing.T) {
	b := newBarrier(t, 4)
	if _, err := b.Attempts("missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Attempts on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
}

func TestRequestIDRejectedForAnotherCredential(t *testing.T) {
	b := newBarrier(t, 4)
	mustRegister(t, b, "cred-a", "user-a", 1)
	mustRegister(t, b, "cred-b", "user-b", 2)

	if got := mustRotate(t, b, "cred-a", "shared-req", 10); got != 2 {
		t.Fatalf("cred-a rotation generation = %d, want 2", got)
	}
	if _, err := b.Rotate("cred-b", "shared-req", 11); !errors.Is(err, impl.ErrRequestReplayed) {
		t.Fatalf("cred-b reuse of the request number error = %v, want ErrRequestReplayed", err)
	}
	genB, ok := b.GenerationOf("cred-b")
	if !ok || genB != 1 {
		t.Fatalf("cred-b generation = %d/%v, want the untouched 1", genB, ok)
	}
	genA, ok := b.GenerationOf("cred-a")
	if !ok || genA != 2 {
		t.Fatalf("cred-a generation = %d/%v, want 2", genA, ok)
	}
}

func TestRevokeIsTerminalAndRepeatable(t *testing.T) {
	b := newBarrier(t, 4)
	mustRegister(t, b, "cred-a", "user-a", 5)
	if got := mustRotate(t, b, "cred-a", "req-1", 10); got != 2 {
		t.Fatalf("rotation generation = %d, want 2", got)
	}
	if err := b.Revoke("cred-a", 20); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := b.Revoke("cred-a", 30); err != nil {
		t.Fatalf("repeated Revoke failed: %v", err)
	}
	if _, err := b.Rotate("cred-a", "req-2", 40); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Rotate on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if _, err := b.Rotate("cred-a", "req-1", 41); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("replayed Rotate on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	gen, ok := b.GenerationOf("cred-a")
	if !ok || gen != 2 {
		t.Fatalf("generation after revoked rotations = %d/%v, want the untouched 2", gen, ok)
	}
	if stats := b.Stats(); stats.Revoked != 1 {
		t.Fatalf("Stats = %+v, want one revoked credential", stats)
	}
}

func TestAuthorizeChecksCurrentGeneration(t *testing.T) {
	b := newBarrier(t, 4)
	mustRegister(t, b, "cred-a", "user-a", 5)
	if err := b.Authorize("cred-a", 1, 5, 6); err != nil {
		t.Fatalf("Authorize at the initial generation failed: %v", err)
	}

	if got := mustRotate(t, b, "cred-a", "req-1", 10); got != 2 {
		t.Fatalf("rotation generation = %d, want 2", got)
	}
	if err := b.Authorize("cred-a", 2, 10, 11); err != nil {
		t.Fatalf("Authorize at the current generation failed: %v", err)
	}
	if err := b.Authorize("cred-a", 1, 5, 12); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Authorize with a lagging generation error = %v, want ErrGenerationStale", err)
	}
	if err := b.Authorize("cred-a", 3, 12, 13); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Authorize with a future generation error = %v, want ErrGenerationStale", err)
	}
}

func TestAuthorizeRejectsRevokedCredential(t *testing.T) {
	b := newBarrier(t, 4)
	mustRegister(t, b, "cred-a", "user-a", 5)
	mustRotate(t, b, "cred-a", "req-1", 10)
	if err := b.Revoke("cred-a", 20); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := b.Authorize("cred-a", 2, 20, 25); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Authorize on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if err := b.Authorize("cred-a", 1, 5, 26); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Authorize with a stale generation on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
}

func TestSnapshotRestoreKeepsGenerationsMappingsAndRevocation(t *testing.T) {
	b := newBarrier(t, 3)
	mustRegister(t, b, "cred-a", "user-a", 5)
	mustRotate(t, b, "cred-a", "req-1", 10)
	mustRotate(t, b, "cred-a", "req-2", 20)

	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newBarrier(t, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	gen, ok := restored.GenerationOf("cred-a")
	if !ok || gen != 3 {
		t.Fatalf("restored generation = %d/%v, want 3", gen, ok)
	}
	attempts, err := restored.Attempts("cred-a")
	if err != nil {
		t.Fatalf("restored Attempts failed: %v", err)
	}
	if len(attempts) != 2 {
		t.Fatalf("restored attempt count = %d, want 2", len(attempts))
	}
	if string(attempts[0].RequestID) != "req-1" || string(attempts[1].RequestID) != "req-2" {
		t.Fatalf("restored attempts = %q, %q, want req-1 then req-2", attempts[0].RequestID, attempts[1].RequestID)
	}

	mustRegister(t, restored, "cred-b", "user-b", 30)
	if _, err := restored.Rotate("cred-b", "req-1", 31); !errors.Is(err, impl.ErrRequestReplayed) {
		t.Fatalf("restored request mapping error = %v, want ErrRequestReplayed", err)
	}
	if stats := restored.Stats(); stats.Committed != 2 {
		t.Fatalf("restored Stats = %+v, want the two committed rotations", stats)
	}

	if err := restored.Revoke("cred-a", 40); err != nil {
		t.Fatalf("Revoke on the restored barrier failed: %v", err)
	}
	revokedSnapshot, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after revoke failed: %v", err)
	}
	another := newBarrier(t, 3)
	if err := another.Restore(revokedSnapshot); err != nil {
		t.Fatalf("Restore of the revoked snapshot failed: %v", err)
	}
	if _, err := another.Rotate("cred-a", "req-9", 50); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("rotation after restoring a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if stats := another.Stats(); stats.Revoked != 1 {
		t.Fatalf("restored revoked Stats = %+v, want one revoked credential", stats)
	}
}

func TestRestoreRejectsBadSnapshotWithoutStateChange(t *testing.T) {
	b := newBarrier(t, 3)
	mustRegister(t, b, "cred-a", "user-a", 5)
	mustRotate(t, b, "cred-a", "req-1", 10)

	if err := b.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if gen, ok := b.GenerationOf("cred-a"); !ok || gen != 2 {
		t.Fatalf("generation after rejected Restore = %d/%v, want the untouched 2", gen, ok)
	}
	attempts, err := b.Attempts("cred-a")
	if err != nil {
		t.Fatalf("Attempts after rejected Restore failed: %v", err)
	}
	if len(attempts) != 1 {
		t.Fatalf("attempt count after rejected Restore = %d, want 1", len(attempts))
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of empty data error = %v, want ErrInvalidSnapshot", err)
	}
	if got := mustRotate(t, b, "cred-a", "req-2", 20); got != 3 {
		t.Fatalf("rotation after rejected Restore generation = %d, want 3", got)
	}
}

func TestExpireRetiresSupersededRequestRecords(t *testing.T) {
	b := newBarrier(t, 1)
	mustRegister(t, b, "cred-a", "user-a", 5)
	mustRotate(t, b, "cred-a", "req-1", 10)
	mustRotate(t, b, "cred-a", "req-2", 20)

	if retired := b.Expire(20); retired != 0 {
		t.Fatalf("Expire at the rotation tick retired %d records, want 0", retired)
	}
	if retired := b.Expire(22); retired != 1 {
		t.Fatalf("Expire after the bridge window retired %d records, want 1", retired)
	}
	if retired := b.Expire(100); retired != 0 {
		t.Fatalf("Expire with only the current generation retired %d records, want 0", retired)
	}
	if gen, ok := b.GenerationOf("cred-a"); !ok || gen != 3 {
		t.Fatalf("generation after Expire = %d/%v, want 3", gen, ok)
	}
}

func TestConcurrentSharedRequestIDCommitsOnce(t *testing.T) {
	b := newBarrier(t, 4)
	mustRegister(t, b, "cred-a", "user-a", 1)
	mustRegister(t, b, "cred-b", "user-b", 2)

	credentialIDs := []string{"cred-a", "cred-b"}
	generations := make([]impl.Generation, len(credentialIDs))
	errs := make([]error, len(credentialIDs))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, credentialID := range credentialIDs {
		wg.Add(1)
		go func(i int, credentialID string) {
			defer wg.Done()
			<-start
			generations[i], errs[i] = b.Rotate(credentialID, "shared-req", 30)
		}(i, credentialID)
	}
	close(start)
	wg.Wait()

	committed := 0
	for i := range credentialIDs {
		if errs[i] == nil {
			committed++
			if generations[i] != 2 {
				t.Fatalf("committed rotation of %q returned generation %d, want 2", credentialIDs[i], generations[i])
			}
			continue
		}
		if !errors.Is(errs[i], impl.ErrRequestReplayed) {
			t.Fatalf("losing rotation of %q error = %v, want ErrRequestReplayed", credentialIDs[i], errs[i])
		}
	}
	if committed != 1 {
		t.Fatalf("committed rotations = %d, want exactly 1", committed)
	}
	if stats := b.Stats(); stats.Committed != 1 {
		t.Fatalf("Stats = %+v, want exactly one committed rotation", stats)
	}
}
