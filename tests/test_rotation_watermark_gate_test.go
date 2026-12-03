package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-06"
)

func newGate(t *testing.T, bridgeTicks int64, maxBridge int) *impl.RotationWatermarkGate {
	t.Helper()
	g := impl.NewRotationWatermarkGate(bridgeTicks, maxBridge)
	if g == nil {
		t.Fatal("NewRotationWatermarkGate returned nil")
	}
	return g
}

func mustRegister(t *testing.T, g *impl.RotationWatermarkGate, credentialID, user string, tick int64) impl.Generation {
	t.Helper()
	gen, err := g.Register(credentialID, user, tick)
	if err != nil {
		t.Fatalf("Register(%q, %q, %d) failed: %v", credentialID, user, tick, err)
	}
	return gen
}

func mustRotate(t *testing.T, g *impl.RotationWatermarkGate, credentialID, requestID string, tick int64) impl.Generation {
	t.Helper()
	gen, err := g.Rotate(credentialID, requestID, tick)
	if err != nil {
		t.Fatalf("Rotate(%q, %q, %d) failed: %v", credentialID, requestID, tick, err)
	}
	return gen
}

func mustAuthorize(t *testing.T, g *impl.RotationWatermarkGate, credentialID string, generation impl.Generation, requestStart, tick int64) {
	t.Helper()
	if err := g.Authorize(credentialID, generation, requestStart, tick); err != nil {
		t.Fatalf("Authorize(%q, %d, %d, %d) failed: %v", credentialID, generation, requestStart, tick, err)
	}
}

func TestRegisterStartsAtFirstGeneration(t *testing.T) {
	g := newGate(t, 50, 2)
	gen := mustRegister(t, g, "cred-1", "user-1", 100)
	if gen != impl.Generation(1) {
		t.Fatalf("Register generation = %d, want 1", gen)
	}
	current, err := g.GenerationOf("cred-1")
	if err != nil {
		t.Fatalf("GenerationOf(cred-1) failed: %v", err)
	}
	if current != impl.Generation(1) {
		t.Fatalf("GenerationOf(cred-1) = %d, want 1", current)
	}
	stats := g.Stats()
	if stats.Credentials != 1 || stats.Active != 1 || stats.Bridges != 0 {
		t.Fatalf("Stats after one Register = %+v, want one active credential and no bridge", stats)
	}
	if len(stats.Requests) != 0 {
		t.Fatalf("Stats.Requests = %v, want no accepted request yet", stats.Requests)
	}
}

func TestDuplicateRegisterKeepsGeneration(t *testing.T) {
	g := newGate(t, 50, 2)
	mustRegister(t, g, "cred-1", "user-1", 100)
	if _, err := g.Register("cred-1", "user-2", 110); !errors.Is(err, impl.ErrRotationConflict) {
		t.Fatalf("duplicate Register error = %v, want ErrRotationConflict", err)
	}
	if gen := mustRotate(t, g, "cred-1", "req-1", 200); gen != impl.Generation(2) {
		t.Fatalf("Rotate generation = %d, want 2", gen)
	}
	if _, err := g.Register("cred-1", "user-1", 210); !errors.Is(err, impl.ErrRotationConflict) {
		t.Fatalf("Register after a rotation error = %v, want ErrRotationConflict", err)
	}
	current, err := g.GenerationOf("cred-1")
	if err != nil || current != impl.Generation(2) {
		t.Fatalf("GenerationOf(cred-1) = (%d, %v), want (2, nil)", current, err)
	}
	if stats := g.Stats(); stats.Credentials != 1 {
		t.Fatalf("Stats.Credentials = %d, want 1", stats.Credentials)
	}
}

func TestUnknownCredentialIsRejectedEverywhere(t *testing.T) {
	g := newGate(t, 50, 2)
	if _, err := g.Rotate("missing", "req-1", 100); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Rotate on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := g.GenerationOf("missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("GenerationOf on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := g.BridgeUsed("missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("BridgeUsed on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if err := g.Revoke("missing", 100); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Revoke on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if err := g.Authorize("missing", 1, 90, 100); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Authorize on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if stats := g.Stats(); stats.Credentials != 0 {
		t.Fatalf("Stats.Credentials after rejected lookups = %d, want 0", stats.Credentials)
	}
}

func TestRotateAdvancesGenerationByOne(t *testing.T) {
	g := newGate(t, 50, 3)
	mustRegister(t, g, "cred-1", "user-1", 100)
	first := mustRotate(t, g, "cred-1", "req-1", 100)
	if first != impl.Generation(2) {
		t.Fatalf("first rotation generation = %d, want 2", first)
	}
	second := mustRotate(t, g, "cred-1", "req-2", 160)
	if second != impl.Generation(3) {
		t.Fatalf("second rotation generation = %d, want 3", second)
	}
	current, err := g.GenerationOf("cred-1")
	if err != nil || current != impl.Generation(3) {
		t.Fatalf("GenerationOf(cred-1) = (%d, %v), want (3, nil)", current, err)
	}
}

func TestRepeatedRequestNumberIsIdempotent(t *testing.T) {
	g := newGate(t, 50, 3)
	mustRegister(t, g, "cred-1", "user-1", 100)
	first := mustRotate(t, g, "cred-1", "req-1", 200)
	if first != impl.Generation(2) {
		t.Fatalf("first rotation generation = %d, want 2", first)
	}
	again := mustRotate(t, g, "cred-1", "req-1", 900)
	if again != impl.Generation(2) {
		t.Fatalf("replayed rotation generation = %d, want the original 2", again)
	}
	late := mustRotate(t, g, "cred-1", "req-1", 1000)
	if late != impl.Generation(2) {
		t.Fatalf("late replay generation = %d, want 2", late)
	}
	current, err := g.GenerationOf("cred-1")
	if err != nil || current != impl.Generation(2) {
		t.Fatalf("GenerationOf after replay = (%d, %v), want (2, nil)", current, err)
	}
}

func TestRotateRejectsEmptyRequestNumber(t *testing.T) {
	g := newGate(t, 50, 3)
	mustRegister(t, g, "cred-1", "user-1", 100)
	if _, err := g.Rotate("cred-1", "", 200); !errors.Is(err, impl.ErrRotationConflict) {
		t.Fatalf("Rotate with a blank request number error = %v, want ErrRotationConflict", err)
	}
	current, err := g.GenerationOf("cred-1")
	if err != nil || current != impl.Generation(1) {
		t.Fatalf("GenerationOf after a rejected rotation = (%d, %v), want (1, nil)", current, err)
	}
	if gen := mustRotate(t, g, "cred-1", "req-1", 210); gen != impl.Generation(2) {
		t.Fatalf("rotation after a rejected request generation = %d, want 2", gen)
	}
}

func TestNewRequestWithOldGenerationIsStale(t *testing.T) {
	g := newGate(t, 50, 4)
	mustRegister(t, g, "cred-1", "user-1", 100)
	mustRotate(t, g, "cred-1", "req-1", 100)
	if err := g.Authorize("cred-1", 1, 100, 120); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation started at the rotation tick error = %v, want ErrGenerationStale", err)
	}
	if err := g.Authorize("cred-1", 1, 125, 130); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation started after the rotation error = %v, want ErrGenerationStale", err)
	}
	mustAuthorize(t, g, "cred-1", 2, 140, 140)
}

func TestBridgeWindowClosesForRequestsStartedAtRotation(t *testing.T) {
	g := newGate(t, 50, 4)
	mustRegister(t, g, "cred-1", "user-1", 100)
	mustRotate(t, g, "cred-1", "req-1", 100)
	if err := g.Authorize("cred-1", 1, 100, 150); !errors.Is(err, impl.ErrBridgeClosed) {
		t.Fatalf("request started at the rotation tick and arriving at the deadline error = %v, want ErrBridgeClosed", err)
	}
	if err := g.Authorize("cred-1", 1, 110, 200); !errors.Is(err, impl.ErrBridgeClosed) {
		t.Fatalf("request started after the rotation and arriving late error = %v, want ErrBridgeClosed", err)
	}
}

func TestBridgeBudgetIsPerCredential(t *testing.T) {
	g := newGate(t, 50, 1)
	mustRegister(t, g, "cred-a", "user-a", 100)
	mustRegister(t, g, "cred-b", "user-b", 100)
	mustRotate(t, g, "cred-a", "req-a", 100)
	mustRotate(t, g, "cred-b", "req-b", 100)

	mustAuthorize(t, g, "cred-a", 1, 90, 120)
	if err := g.Authorize("cred-a", 1, 80, 130); !errors.Is(err, impl.ErrBridgeExhausted) {
		t.Fatalf("second bridge on cred-a error = %v, want ErrBridgeExhausted", err)
	}
	mustAuthorize(t, g, "cred-b", 1, 90, 120)

	usedA, err := g.BridgeUsed("cred-a")
	if err != nil || usedA != 1 {
		t.Fatalf("BridgeUsed(cred-a) = (%d, %v), want (1, nil)", usedA, err)
	}
	usedB, err := g.BridgeUsed("cred-b")
	if err != nil || usedB != 1 {
		t.Fatalf("BridgeUsed(cred-b) = (%d, %v), want (1, nil)", usedB, err)
	}
}

func TestBridgeUsedAndStatsCountAcceptedRequests(t *testing.T) {
	g := newGate(t, 100, 5)
	mustRegister(t, g, "cred-1", "user-1", 100)
	mustRotate(t, g, "cred-1", "req-1", 200)
	mustAuthorize(t, g, "cred-1", 1, 150, 220)
	mustAuthorize(t, g, "cred-1", 1, 160, 240)
	mustAuthorize(t, g, "cred-1", 2, 250, 250)
	used, err := g.BridgeUsed("cred-1")
	if err != nil || used != 2 {
		t.Fatalf("BridgeUsed(cred-1) = (%d, %v), want (2, nil)", used, err)
	}
	stats := g.Stats()
	if stats.Bridges != 2 {
		t.Fatalf("Stats.Bridges = %d, want 2", stats.Bridges)
	}
	if stats.Requests[1] != 2 || stats.Requests[2] != 1 {
		t.Fatalf("Stats.Requests = %v, want two generation-1 requests and one generation-2 request", stats.Requests)
	}
}

func TestExpireMovesDueCredentials(t *testing.T) {
	g := newGate(t, 50, 2)
	firstRegistered := int64(100)
	secondRegistered := int64(200)
	firstExpiry := firstRegistered + impl.CredentialLifetimeTicks
	secondExpiry := secondRegistered + impl.CredentialLifetimeTicks
	mustRegister(t, g, "cred-1", "user-1", firstRegistered)
	mustRegister(t, g, "cred-2", "user-2", secondRegistered)
	if got := g.Expire(firstExpiry - 1); got != 0 {
		t.Fatalf("Expire before any expiry = %d, want 0", got)
	}
	if got := g.Expire(firstExpiry); got != 1 {
		t.Fatalf("Expire at the first expiry = %d, want 1", got)
	}
	if got := g.Expire(firstExpiry); got != 0 {
		t.Fatalf("repeated Expire at the first expiry = %d, want 0", got)
	}
	stats := g.Stats()
	if stats.Expired != 1 || stats.Active != 1 {
		t.Fatalf("Stats after Expire = %+v, want one expired and one active credential", stats)
	}
	if err := g.Authorize("cred-1", 1, firstExpiry-1, firstExpiry); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("Authorize on an expired credential error = %v, want ErrCredentialExpired", err)
	}
	if got := g.Expire(secondExpiry); got != 1 {
		t.Fatalf("Expire at the second expiry = %d, want 1", got)
	}
}

func TestAuthorizeAfterAbsoluteExpiryFailsForEveryGeneration(t *testing.T) {
	g := newGate(t, 50, 4)
	registered := int64(100)
	mustRegister(t, g, "cred-1", "user-1", registered)
	mustRotate(t, g, "cred-1", "req-1", 200)
	mustRotate(t, g, "cred-1", "req-2", 300)
	expiry := registered + impl.CredentialLifetimeTicks
	if err := g.Authorize("cred-1", 1, 900, expiry); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("old generation at the expiry tick error = %v, want ErrCredentialExpired", err)
	}
	if err := g.Authorize("cred-1", 3, expiry, expiry); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("active generation at the expiry tick error = %v, want ErrCredentialExpired", err)
	}
	if err := g.Authorize("cred-1", 2, 1000, expiry+100); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("generation after the expiry tick error = %v, want ErrCredentialExpired", err)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats.Expired = %d, want 1", stats.Expired)
	}
}

func TestRevokeStopsRequestsAndKeepsGeneration(t *testing.T) {
	g := newGate(t, 50, 4)
	mustRegister(t, g, "cred-1", "user-1", 100)
	mustRotate(t, g, "cred-1", "req-1", 200)
	if err := g.Revoke("cred-1", 300); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := g.Authorize("cred-1", 2, 290, 310); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Authorize on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if _, err := g.Rotate("cred-1", "req-2", 320); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Rotate on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	current, err := g.GenerationOf("cred-1")
	if err != nil || current != impl.Generation(2) {
		t.Fatalf("GenerationOf after Revoke = (%d, %v), want (2, nil)", current, err)
	}
	if stats := g.Stats(); stats.Revoked != 1 || stats.Active != 0 {
		t.Fatalf("Stats after Revoke = %+v, want one revoked credential", stats)
	}
}

func TestSnapshotRestoreKeepsRotationAndBridgeState(t *testing.T) {
	g := newGate(t, 50, 3)
	mustRegister(t, g, "cred-1", "user-1", 100)
	mustRotate(t, g, "cred-1", "req-1", 200)
	mustAuthorize(t, g, "cred-1", 1, 150, 220)

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := g.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of empty data error = %v, want ErrInvalidSnapshot", err)
	}
	current, err := g.GenerationOf("cred-1")
	if err != nil || current != impl.Generation(2) {
		t.Fatalf("GenerationOf after rejected Restore = (%d, %v), want (2, nil)", current, err)
	}
	if used, err := g.BridgeUsed("cred-1"); err != nil || used != 1 {
		t.Fatalf("BridgeUsed after rejected Restore = (%d, %v), want (1, nil)", used, err)
	}

	restored := newGate(t, 50, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	current, err = restored.GenerationOf("cred-1")
	if err != nil || current != impl.Generation(2) {
		t.Fatalf("restored GenerationOf = (%d, %v), want (2, nil)", current, err)
	}
	if used, err := restored.BridgeUsed("cred-1"); err != nil || used != 1 {
		t.Fatalf("restored BridgeUsed = (%d, %v), want (1, nil)", used, err)
	}
	mustAuthorize(t, restored, "cred-1", 1, 160, 240)
	mustAuthorize(t, restored, "cred-1", 2, 245, 245)
	if err := restored.Authorize("cred-1", 1, 200, 251); !errors.Is(err, impl.ErrBridgeClosed) {
		t.Fatalf("restored late request error = %v, want ErrBridgeClosed", err)
	}
	if err := g.Authorize("cred-1", 1, 200, 251); !errors.Is(err, impl.ErrBridgeClosed) {
		t.Fatalf("original gate late request error = %v, want ErrBridgeClosed", err)
	}
	if used, err := restored.BridgeUsed("cred-1"); err != nil || used != 2 {
		t.Fatalf("restored BridgeUsed after two bridges = (%d, %v), want (2, nil)", used, err)
	}
}

func TestConcurrentRotationsCommitOneGeneration(t *testing.T) {
	g := newGate(t, 50, 4)
	mustRegister(t, g, "cred-1", "user-1", 100)

	const workers = 16
	start := make(chan struct{})
	results := make([]impl.Generation, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			<-start
			results[slot], errs[slot] = g.Rotate("cred-1", fmt.Sprintf("req-%02d", slot), 200)
		}(i)
	}
	close(start)
	wg.Wait()

	for slot := 0; slot < workers; slot++ {
		if errs[slot] != nil {
			t.Fatalf("concurrent Rotate %d failed: %v", slot, errs[slot])
		}
		if results[slot] != impl.Generation(2) {
			t.Fatalf("concurrent Rotate %d generation = %d, want the single committed 2", slot, results[slot])
		}
	}
	current, err := g.GenerationOf("cred-1")
	if err != nil || current != impl.Generation(2) {
		t.Fatalf("GenerationOf after concurrent rotations = (%d, %v), want (2, nil)", current, err)
	}
	if gen := mustRotate(t, g, "cred-1", "req-next", 300); gen != impl.Generation(3) {
		t.Fatalf("rotation after the concurrent batch generation = %d, want 3", gen)
	}
}
