package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-08"
)

func newQuotaGuard(t *testing.T, bridgeTicks, maxBridge int) *impl.BridgeQuotaGuard {
	t.Helper()
	g, err := impl.NewBridgeQuotaGuard(bridgeTicks, maxBridge)
	if err != nil {
		t.Fatalf("NewBridgeQuotaGuard(%d, %d) failed: %v", bridgeTicks, maxBridge, err)
	}
	if g == nil {
		t.Fatal("NewBridgeQuotaGuard returned a nil guard")
	}
	return g
}

func registerCredential(t *testing.T, g *impl.BridgeQuotaGuard, credentialID, sessionID string, tick int) {
	t.Helper()
	if err := g.Register(credentialID, sessionID, tick); err != nil {
		t.Fatalf("Register(%q, %q, %d) failed: %v", credentialID, sessionID, tick, err)
	}
}

func rotateCredential(t *testing.T, g *impl.BridgeQuotaGuard, credentialID, requestID string, tick int) impl.Generation {
	t.Helper()
	gen, err := g.Rotate(credentialID, requestID, tick)
	if err != nil {
		t.Fatalf("Rotate(%q, %q, %d) failed: %v", credentialID, requestID, tick, err)
	}
	return gen
}

func authorizeRequest(t *testing.T, g *impl.BridgeQuotaGuard, credentialID string, gen impl.Generation, requestStart, tick int) {
	t.Helper()
	if err := g.Authorize(credentialID, gen, requestStart, tick); err != nil {
		t.Fatalf("Authorize(%q, %d, %d, %d) failed: %v", credentialID, gen, requestStart, tick, err)
	}
}

func remainingQuota(t *testing.T, g *impl.BridgeQuotaGuard, credentialID string) int {
	t.Helper()
	n, err := g.Remaining(credentialID)
	if err != nil {
		t.Fatalf("Remaining(%q) failed: %v", credentialID, err)
	}
	return n
}

func TestNewValidatesQuotaAndStartsFull(t *testing.T) {
	for _, cfg := range [][2]int{{0, 4}, {4, 0}, {-1, 4}, {4, -1}} {
		g, err := impl.NewBridgeQuotaGuard(cfg[0], cfg[1])
		if !errors.Is(err, impl.ErrQuotaInvalid) {
			t.Fatalf("NewBridgeQuotaGuard(%d, %d) error = %v, want ErrQuotaInvalid", cfg[0], cfg[1], err)
		}
		if g != nil {
			t.Fatalf("NewBridgeQuotaGuard(%d, %d) returned a guard for an invalid configuration", cfg[0], cfg[1])
		}
	}

	g := newQuotaGuard(t, 5, 3)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	if got := remainingQuota(t, g, "cred-1"); got != 3 {
		t.Fatalf("Remaining after registration = %d, want the full quota 3", got)
	}
}

func TestRegisterRejectsBlankIdentity(t *testing.T) {
	g := newQuotaGuard(t, 5, 3)
	for _, pair := range [][2]string{{"", "sess-1"}, {"cred-1", ""}, {"", ""}} {
		if err := g.Register(pair[0], pair[1], 10); !errors.Is(err, impl.ErrQuotaInvalid) {
			t.Fatalf("Register(%q, %q) error = %v, want ErrQuotaInvalid", pair[0], pair[1], err)
		}
	}
	if _, err := g.Remaining("cred-1"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Remaining after rejected registrations error = %v, want ErrCredentialNotFound", err)
	}
	if stats := g.Stats(); stats.Sessions != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want no sessions", stats)
	}
}

func TestRegisterSameSessionIsIdempotent(t *testing.T) {
	g := newQuotaGuard(t, 5, 4)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	registerCredential(t, g, "cred-1", "sess-1", 20)
	if err := g.Register("cred-1", "sess-2", 30); !errors.Is(err, impl.ErrQuotaInvalid) {
		t.Fatalf("rebinding a credential error = %v, want ErrQuotaInvalid", err)
	}
	if got := remainingQuota(t, g, "cred-1"); got != 4 {
		t.Fatalf("Remaining after repeated registration = %d, want 4", got)
	}
	if stats := g.Stats(); stats.Sessions != 1 {
		t.Fatalf("Stats after repeated registration = %+v, want one session", stats)
	}
}

func TestRotateIssuesNewGenerationAndResetsQuota(t *testing.T) {
	g := newQuotaGuard(t, 10, 2)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	first := rotateCredential(t, g, "cred-1", "req-1", 20)
	old := first - 1
	authorizeRequest(t, g, "cred-1", first, 20, 20)
	if got := remainingQuota(t, g, "cred-1"); got != 2 {
		t.Fatalf("Remaining after a current-generation request = %d, want 2", got)
	}
	authorizeRequest(t, g, "cred-1", old, 20, 21)
	if got := remainingQuota(t, g, "cred-1"); got != 1 {
		t.Fatalf("Remaining after one bridge = %d, want 1", got)
	}
	second := rotateCredential(t, g, "cred-1", "req-2", 30)
	if second != first+1 {
		t.Fatalf("second rotation generation = %d, want %d", second, first+1)
	}
	if got := remainingQuota(t, g, "cred-1"); got != 2 {
		t.Fatalf("Remaining after rotation = %d, want the reset quota 2", got)
	}
}

func TestOldGenerationBridgesWithinWindow(t *testing.T) {
	g := newQuotaGuard(t, 5, 4)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	old := current - 1
	authorizeRequest(t, g, "cred-1", old, 25, 26)
	if got := remainingQuota(t, g, "cred-1"); got != 3 {
		t.Fatalf("Remaining after the last in-window bridge = %d, want 3", got)
	}
	authorizeRequest(t, g, "cred-1", old, 20, 27)
	if got := remainingQuota(t, g, "cred-1"); got != 2 {
		t.Fatalf("Remaining after an at-window-start bridge = %d, want 2", got)
	}
	authorizeRequest(t, g, "cred-1", current, 20, 28)
	if got := remainingQuota(t, g, "cred-1"); got != 2 {
		t.Fatalf("Remaining after a current-generation request = %d, want 2", got)
	}
}

func TestOldGenerationStaleAfterWindow(t *testing.T) {
	g := newQuotaGuard(t, 5, 4)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	old := current - 1
	if err := g.Authorize("cred-1", old, 26, 26); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("bridge after the window error = %v, want ErrGenerationStale", err)
	}
	if got := remainingQuota(t, g, "cred-1"); got != 4 {
		t.Fatalf("Remaining after a stale bridge = %d, want the untouched 4", got)
	}
	authorizeRequest(t, g, "cred-1", current, 26, 27)
	if got := remainingQuota(t, g, "cred-1"); got != 4 {
		t.Fatalf("Remaining after a current-generation request = %d, want 4", got)
	}
}

func TestNewGenerationDoesNotConsumeQuota(t *testing.T) {
	g := newQuotaGuard(t, 10, 2)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	for i := 0; i < 5; i++ {
		authorizeRequest(t, g, "cred-1", current, 20, 20+i)
	}
	if got := remainingQuota(t, g, "cred-1"); got != 2 {
		t.Fatalf("Remaining after five current-generation requests = %d, want 2", got)
	}
}

func TestRevokeFreezesQuota(t *testing.T) {
	g := newQuotaGuard(t, 5, 3)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	old := current - 1
	authorizeRequest(t, g, "cred-1", old, 20, 20)
	if err := g.Revoke("cred-1", 21); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := g.Authorize("cred-1", current, 22, 22); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("current-generation request on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if err := g.Authorize("cred-1", old, 22, 22); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("bridge request on a revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	if got := remainingQuota(t, g, "cred-1"); got != 2 {
		t.Fatalf("Remaining after revocation = %d, want the frozen 2", got)
	}
	if err := g.Revoke("cred-1", 23); err != nil {
		t.Fatalf("repeated Revoke failed: %v", err)
	}
	if got := remainingQuota(t, g, "cred-1"); got != 2 {
		t.Fatalf("Remaining after repeated revocation = %d, want 2", got)
	}
}

func TestQuotaExhaustionRejectsOldGeneration(t *testing.T) {
	g := newQuotaGuard(t, 20, 3)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	old := current - 1
	bridged := 0
	var exhausted error
	for attempt := 0; attempt <= 3; attempt++ {
		err := g.Authorize("cred-1", old, 20, 20+attempt)
		if errors.Is(err, impl.ErrBridgeExhausted) {
			exhausted = err
			break
		}
		if err != nil {
			t.Fatalf("bridge attempt %d error = %v, want nil or ErrBridgeExhausted", attempt, err)
		}
		bridged++
	}
	if !errors.Is(exhausted, impl.ErrBridgeExhausted) {
		t.Fatalf("bridge after consuming the quota error = %v, want ErrBridgeExhausted", exhausted)
	}
	if bridged < 1 {
		t.Fatal("no superseded-generation request bridged before the quota ran out")
	}
	if got := remainingQuota(t, g, "cred-1"); got != 0 {
		t.Fatalf("Remaining after exhaustion = %d, want 0", got)
	}
	authorizeRequest(t, g, "cred-1", current, 24, 25)
	if err := g.Authorize("cred-1", old, 41, 41); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("bridge after the window and the quota error = %v, want ErrGenerationStale", err)
	}
}

func TestConcurrentOldGenerationDoesNotOversell(t *testing.T) {
	g := newQuotaGuard(t, 30, 4)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	old := current - 1

	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	rejected := 0
	var unexpected []error
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := g.Authorize("cred-1", old, 20, 20)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				allowed++
			case errors.Is(err, impl.ErrBridgeExhausted):
				rejected++
			default:
				unexpected = append(unexpected, err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if len(unexpected) > 0 {
		t.Fatalf("concurrent bridge returned unexpected errors: %v", unexpected)
	}
	if allowed > 4 {
		t.Fatalf("concurrent bridge allowed %d requests, want at most the quota 4", allowed)
	}
	if allowed+rejected != workers {
		t.Fatalf("concurrent bridge decisions = %d allowed + %d rejected, want %d", allowed, rejected, workers)
	}
	stats := g.Stats()
	if stats.Allowed != allowed || stats.Rejected != rejected {
		t.Fatalf("Stats = %+v, want allowed=%d rejected=%d", stats, allowed, rejected)
	}
	if got := remainingQuota(t, g, "cred-1"); got != 4-allowed {
		t.Fatalf("Remaining after concurrent bridge = %d, want %d", got, 4-allowed)
	}
}

func TestExpireCleansOldGenerations(t *testing.T) {
	g := newQuotaGuard(t, 5, 2)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	old := current - 1
	if n, err := g.Expire(25); err != nil || n != 0 {
		t.Fatalf("Expire at the window end = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := g.Expire(26); err != nil || n != 1 {
		t.Fatalf("Expire after the window = (%d, %v), want (1, nil)", n, err)
	}
	if n, err := g.Expire(26); err != nil || n != 0 {
		t.Fatalf("repeated Expire = (%d, %v), want (0, nil)", n, err)
	}
	if err := g.Authorize("cred-1", old, 24, 27); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("bridge on a retired window error = %v, want ErrGenerationStale", err)
	}
}

func TestTickRegressionRejected(t *testing.T) {
	g := newQuotaGuard(t, 10, 3)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	if _, err := g.Expire(19); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("Expire with a regressed tick error = %v, want ErrTickRegression", err)
	}
	if err := g.Authorize("cred-1", current, 20, 15); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("Authorize with a regressed tick error = %v, want ErrTickRegression", err)
	}
	if err := g.Register("cred-2", "sess-2", 10); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("Register with a regressed tick error = %v, want ErrTickRegression", err)
	}
	if _, err := g.Rotate("cred-1", "req-2", 10); !errors.Is(err, impl.ErrTickRegression) {
		t.Fatalf("Rotate with a regressed tick error = %v, want ErrTickRegression", err)
	}
	if got := remainingQuota(t, g, "cred-1"); got != 3 {
		t.Fatalf("Remaining after regressed calls = %d, want the untouched 3", got)
	}
	if stats := g.Stats(); stats.Sessions != 1 {
		t.Fatalf("Stats after regressed calls = %+v, want one session", stats)
	}
}

func TestUnknownCredentialReturnsNotFound(t *testing.T) {
	g := newQuotaGuard(t, 5, 2)
	if err := g.Authorize("missing", impl.GenerationInitial, 10, 10); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Authorize on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := g.Remaining("missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Remaining on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := g.Rotate("missing", "req-x", 10); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Rotate on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if err := g.Revoke("missing", 10); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Revoke on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
}

func TestSnapshotRestoreKeepsQuotaGenerationAndRevocation(t *testing.T) {
	g := newQuotaGuard(t, 10, 4)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	registerCredential(t, g, "cred-2", "sess-2", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	old := current - 1
	authorizeRequest(t, g, "cred-1", old, 20, 21)
	if err := g.Revoke("cred-2", 22); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := g.Restore([]byte(`{"BridgeTicks":-1}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an invalid snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if got := remainingQuota(t, g, "cred-1"); got != 3 {
		t.Fatalf("Remaining after a rejected Restore = %d, want the untouched 3", got)
	}
	if err := g.Authorize("cred-2", impl.GenerationInitial, 23, 23); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("revoked credential after a rejected Restore error = %v, want ErrCredentialRevoked", err)
	}

	restored := newQuotaGuard(t, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := remainingQuota(t, restored, "cred-1"); got != 3 {
		t.Fatalf("restored Remaining = %d, want 3", got)
	}
	authorizeRequest(t, restored, "cred-1", current, 24, 24)
	if got := remainingQuota(t, restored, "cred-1"); got != 3 {
		t.Fatalf("restored Remaining after a current-generation request = %d, want 3", got)
	}
	authorizeRequest(t, restored, "cred-1", old, 24, 24)
	if got := remainingQuota(t, restored, "cred-1"); got != 2 {
		t.Fatalf("restored Remaining after a bridge = %d, want 2", got)
	}
	if err := restored.Authorize("cred-2", impl.GenerationInitial, 24, 24); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("restored revoked credential error = %v, want ErrCredentialRevoked", err)
	}
}

func TestStatsCountsDecisions(t *testing.T) {
	g := newQuotaGuard(t, 5, 3)
	registerCredential(t, g, "cred-1", "sess-1", 10)
	registerCredential(t, g, "cred-2", "sess-2", 10)
	current := rotateCredential(t, g, "cred-1", "req-1", 20)
	old := current - 1
	authorizeRequest(t, g, "cred-1", old, 20, 20)
	if err := g.Authorize("cred-1", old, 26, 26); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale bridge error = %v, want ErrGenerationStale", err)
	}
	if n, err := g.Expire(26); err != nil || n != 1 {
		t.Fatalf("Expire = (%d, %v), want (1, nil)", n, err)
	}
	if err := g.Revoke("cred-2", 27); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := g.Authorize("cred-2", impl.GenerationInitial, 27, 27); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("revoked credential error = %v, want ErrCredentialRevoked", err)
	}
	authorizeRequest(t, g, "cred-1", current, 27, 28)
	stats := g.Stats()
	if stats.Sessions != 2 || stats.Allowed != 2 || stats.Rejected != 2 || stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want sessions=2 allowed=2 rejected=2 expired=1", stats)
	}
}
