package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-14"
)

func newFallback(t *testing.T, codesPerUser, grantTicks int, classes []string) *impl.RecoveryCodeFallback {
	t.Helper()
	r := impl.NewRecoveryCodeFallback(codesPerUser, grantTicks, classes)
	if r == nil {
		t.Fatal("NewRecoveryCodeFallback returned nil")
	}
	return r
}

func mustIssue(t *testing.T, r *impl.RecoveryCodeFallback, user string, tick int64) []impl.Code {
	t.Helper()
	codes, err := r.Issue(user, tick)
	if err != nil {
		t.Fatalf("Issue(%q, %d) failed: %v", user, tick, err)
	}
	return codes
}

func mustChallenge(t *testing.T, r *impl.RecoveryCodeFallback, sessionID, user, class, digest string, tick int64) {
	t.Helper()
	if err := r.BeginChallenge(sessionID, user, class, digest, tick); err != nil {
		t.Fatalf("BeginChallenge(%q, %q, %q, %q, %d) failed: %v", sessionID, user, class, digest, tick, err)
	}
}

func mustRedeem(t *testing.T, r *impl.RecoveryCodeFallback, sessionID, secret string, tick int64) impl.Grant {
	t.Helper()
	grant, err := r.Redeem(sessionID, secret, tick)
	if err != nil {
		t.Fatalf("Redeem(%q, %q, %d) failed: %v", sessionID, secret, tick, err)
	}
	if grant.GrantID == "" {
		t.Fatal("Redeem returned an empty grant number")
	}
	return grant
}

func mustConsume(t *testing.T, r *impl.RecoveryCodeFallback, grantID, class, digest string, tick int64) {
	t.Helper()
	if err := r.Consume(grantID, class, digest, tick); err != nil {
		t.Fatalf("Consume(%q, %q, %q, %d) failed: %v", grantID, class, digest, tick, err)
	}
}

func TestConstructorValidationGatesIssueAndRedeem(t *testing.T) {
	configs := []struct {
		codes   int
		ticks   int
		classes []string
	}{
		{0, 10, []string{"read"}},
		{2, 0, []string{"read"}},
		{2, 10, nil},
		{2, 10, []string{""}},
	}
	for _, cfg := range configs {
		r := impl.NewRecoveryCodeFallback(cfg.codes, cfg.ticks, cfg.classes)
		if _, err := r.Issue("user-1", 10); !errors.Is(err, impl.ErrStateInvalid) {
			t.Fatalf("Issue with codes=%d ticks=%d classes=%v error = %v, want ErrStateInvalid", cfg.codes, cfg.ticks, cfg.classes, err)
		}
		if _, err := r.Redeem("sess-1", "rc-anything", 10); !errors.Is(err, impl.ErrStateInvalid) {
			t.Fatalf("Redeem with codes=%d ticks=%d classes=%v error = %v, want ErrStateInvalid", cfg.codes, cfg.ticks, cfg.classes, err)
		}
	}

	valid := newFallback(t, 2, 10, []string{"read"})
	codes := mustIssue(t, valid, "user-1", 10)
	if len(codes) != 2 {
		t.Fatalf("Issue on a valid configuration returned %d codes, want 2", len(codes))
	}
}

func TestIssueReturnsUniqueCodesPerUser(t *testing.T) {
	r := newFallback(t, 3, 100, []string{"read"})
	first := mustIssue(t, r, "user-1", 10)
	if len(first) != 3 {
		t.Fatalf("first Issue returned %d codes, want 3", len(first))
	}
	seen := make(map[string]bool)
	for i, code := range first {
		if code.Secret == "" {
			t.Fatalf("code %d carries an empty secret", i)
		}
		if code.User != "user-1" {
			t.Fatalf("code %d user = %q, want user-1", i, code.User)
		}
		if seen[code.Secret] {
			t.Fatalf("duplicate code secret %q in one batch", code.Secret)
		}
		seen[code.Secret] = true
	}

	second := mustIssue(t, r, "user-1", 20)
	if len(second) != 3 {
		t.Fatalf("second Issue returned %d codes, want 3", len(second))
	}
	for _, code := range second {
		if seen[code.Secret] {
			t.Fatalf("second batch repeated the secret %q", code.Secret)
		}
		seen[code.Secret] = true
	}

	other := mustIssue(t, r, "user-2", 30)
	if len(other) != 3 {
		t.Fatalf("Issue for a second user returned %d codes, want 3", len(other))
	}
	for _, code := range other {
		if code.User != "user-2" {
			t.Fatalf("second user code user = %q, want user-2", code.User)
		}
		if seen[code.Secret] {
			t.Fatalf("codes repeat across users: %q", code.Secret)
		}
		seen[code.Secret] = true
	}

	if stats := r.Stats(); stats.CodesIssued != 9 {
		t.Fatalf("Stats.CodesIssued = %d, want 9", stats.CodesIssued)
	}
	if _, err := r.Issue("", 40); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("Issue with a blank user error = %v, want ErrStateInvalid", err)
	}
}

func TestReissueVoidsCodesBeyondCap(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read"})
	old := mustIssue(t, r, "user-1", 10)
	fresh := mustIssue(t, r, "user-1", 20)

	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 30)
	if _, err := r.Redeem("sess-1", old[0].Secret, 31); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem with a code beyond the per-user cap error = %v, want ErrCodeInvalid", err)
	}
	if _, err := r.Redeem("sess-1", old[1].Secret, 31); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem with the second lapse code error = %v, want ErrCodeInvalid", err)
	}
	grant := mustRedeem(t, r, "sess-1", fresh[0].Secret, 32)
	if grant.Class != "read" || grant.User != "user-1" {
		t.Fatalf("grant after reissue = %+v, want a read grant for user-1", grant)
	}
	if stats := r.Stats(); stats.CodesRedeemed != 1 || stats.GrantsIssued != 1 {
		t.Fatalf("Stats after reissue = %+v, want one redeemed code and one grant", stats)
	}
}

func TestBeginChallengeLastRegistrationWins(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read", "write"})
	codes := mustIssue(t, r, "user-1", 10)

	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 10)
	mustChallenge(t, r, "sess-1", "user-1", "write", "digest-2", 11)
	grant := mustRedeem(t, r, "sess-1", codes[0].Secret, 12)
	if grant.Class != "write" || grant.Digest != "digest-2" {
		t.Fatalf("grant after re-registration = %+v, want class write with digest-2", grant)
	}
	if grant.ChallengeID != "sess-1" || grant.SessionID != "sess-1" {
		t.Fatalf("grant challenge/session = %q/%q, want sess-1", grant.ChallengeID, grant.SessionID)
	}
}

func TestRedeemUnknownSessionIsInvalid(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read"})
	codes := mustIssue(t, r, "user-1", 10)

	if _, err := r.Redeem("sess-unknown", codes[0].Secret, 11); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem for a session that never registered error = %v, want ErrCodeInvalid", err)
	}
	if stats := r.Stats(); stats.CodesRedeemed != 0 || stats.GrantsIssued != 0 {
		t.Fatalf("Stats after an unknown-session redemption = %+v, want no grant", stats)
	}

	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 12)
	code := mustRedeem(t, r, "sess-1", codes[0].Secret, 13)
	if code.State != impl.GrantActive {
		t.Fatalf("grant state = %q, want %q", code.State, impl.GrantActive)
	}
}

func TestRedeemRejectsForeignOrUnknownCode(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read"})
	alice := mustIssue(t, r, "alice", 10)
	mustIssue(t, r, "bob", 20)

	mustChallenge(t, r, "sess-1", "alice", "read", "digest-1", 30)
	if _, err := r.Redeem("sess-1", "no-such-code", 31); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem with an unknown code error = %v, want ErrCodeInvalid", err)
	}
	bob := mustIssue(t, r, "bob", 32)
	if _, err := r.Redeem("sess-1", bob[0].Secret, 33); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem with a code owned by another user error = %v, want ErrCodeInvalid", err)
	}
	grant := mustRedeem(t, r, "sess-1", alice[0].Secret, 34)
	if grant.User != "alice" {
		t.Fatalf("grant user = %q, want alice", grant.User)
	}
}

func TestRedeemConsumesCodeOnceOnly(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read"})
	codes := mustIssue(t, r, "user-1", 10)
	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 10)
	grant := mustRedeem(t, r, "sess-1", codes[0].Secret, 11)

	if _, err := r.Redeem("sess-1", codes[0].Secret, 12); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("second Redeem with the same code error = %v, want ErrCodeUsed", err)
	}
	if stats := r.Stats(); stats.GrantsIssued != 1 || stats.CodesRedeemed != 1 {
		t.Fatalf("Stats after a repeated Redeem = %+v, want exactly one grant", stats)
	}
	mustConsume(t, r, grant.GrantID, "read", "digest-1", 13)
}

func TestConcurrentRedeemYieldsSingleGrant(t *testing.T) {
	r := newFallback(t, 4, 100, []string{"read"})
	codes := mustIssue(t, r, "user-1", 10)
	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 10)

	const workers = 8
	results := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := r.Redeem("sess-1", codes[0].Secret, 11)
			results[i] = err
		}(i)
	}
	close(start)
	wg.Wait()

	succeeded := 0
	used := 0
	for i, err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, impl.ErrCodeUsed):
			used++
		default:
			t.Fatalf("concurrent Redeem %d returned %v, want success or ErrCodeUsed", i, err)
		}
	}
	if succeeded != 1 || used != workers-1 {
		t.Fatalf("concurrent Redeem outcomes = %d success and %d used, want 1 and %d", succeeded, used, workers-1)
	}
	if stats := r.Stats(); stats.GrantsIssued != 1 || stats.CodesRedeemed != 1 {
		t.Fatalf("Stats after concurrent Redeem = %+v, want exactly one grant", stats)
	}
}

func TestAllowClassGateAndExtension(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read"})
	codes := mustIssue(t, r, "user-1", 10)

	mustChallenge(t, r, "sess-1", "user-1", "write", "digest-1", 10)
	if _, err := r.Redeem("sess-1", codes[0].Secret, 11); !errors.Is(err, impl.ErrOperationNotAllowed) {
		t.Fatalf("Redeem for a class outside the whitelist error = %v, want ErrOperationNotAllowed", err)
	}

	if err := r.AllowClass("write"); err != nil {
		t.Fatalf("AllowClass(write) failed: %v", err)
	}
	if err := r.AllowClass("write"); err != nil {
		t.Fatalf("AllowClass(write) twice failed: %v", err)
	}
	if err := r.AllowClass(""); !errors.Is(err, impl.ErrStateInvalid) {
		t.Fatalf("AllowClass with a blank class error = %v, want ErrStateInvalid", err)
	}

	mustChallenge(t, r, "sess-1", "user-1", "write", "digest-1", 12)
	grant := mustRedeem(t, r, "sess-1", codes[0].Secret, 13)
	if grant.Class != "write" {
		t.Fatalf("grant class after AllowClass = %q, want write", grant.Class)
	}
}

func TestGrantCarriesFixedClassAndFallbackMark(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read"})
	codes := mustIssue(t, r, "user-1", 10)
	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 10)
	grant := mustRedeem(t, r, "sess-1", codes[0].Secret, 11)

	if !grant.Fallback {
		t.Fatal("grant is missing the fallback mark")
	}
	if grant.Class != "read" || grant.Digest != "digest-1" {
		t.Fatalf("grant class/digest = %q/%q, want read/digest-1", grant.Class, grant.Digest)
	}
	if grant.User != "user-1" || grant.SessionID != "sess-1" {
		t.Fatalf("grant user/session = %q/%q, want user-1/sess-1", grant.User, grant.SessionID)
	}
	if grant.State != impl.GrantActive {
		t.Fatalf("grant state = %q, want %q", grant.State, impl.GrantActive)
	}
	if grant.Expires <= grant.Issued {
		t.Fatalf("grant expiry = %d, want a tick after issuance %d", grant.Expires, grant.Issued)
	}

	class, err := r.ClassOf(grant.GrantID)
	if err != nil {
		t.Fatalf("ClassOf(%q) failed: %v", grant.GrantID, err)
	}
	if class != "read" {
		t.Fatalf("ClassOf(%q) = %q, want read", grant.GrantID, class)
	}
	if _, err := r.ClassOf("grant-missing"); !errors.Is(err, impl.ErrGrantNotFound) {
		t.Fatalf("ClassOf for an unknown grant error = %v, want ErrGrantNotFound", err)
	}
}

func TestConsumeRejectsClassAndDigestMismatch(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read", "write"})
	codes := mustIssue(t, r, "user-1", 10)
	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 10)
	grant := mustRedeem(t, r, "sess-1", codes[0].Secret, 11)

	if err := r.Consume(grant.GrantID, "write", "digest-1", 12); !errors.Is(err, impl.ErrClassMismatch) {
		t.Fatalf("Consume with a different class error = %v, want ErrClassMismatch", err)
	}
	if err := r.Consume(grant.GrantID, "read", "digest-2", 13); !errors.Is(err, impl.ErrClassMismatch) {
		t.Fatalf("Consume with a different digest error = %v, want ErrClassMismatch", err)
	}
	if stats := r.Stats(); stats.GrantsConsumed != 0 {
		t.Fatalf("Stats after rejected Consume = %+v, want no consumption", stats)
	}
	if class, err := r.ClassOf(grant.GrantID); err != nil || class != "read" {
		t.Fatalf("ClassOf after rejected Consume = %q/%v, want read", class, err)
	}

	mustConsume(t, r, grant.GrantID, "read", "digest-1", 14)
	if stats := r.Stats(); stats.GrantsConsumed != 1 {
		t.Fatalf("Stats after a valid Consume = %+v, want one consumption", stats)
	}
}

func TestConsumeOutsideWhitelistRejected(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read"})
	codes := mustIssue(t, r, "user-1", 10)
	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 10)
	grant := mustRedeem(t, r, "sess-1", codes[0].Secret, 11)

	if err := r.Consume(grant.GrantID, "delete", "digest-1", 12); !errors.Is(err, impl.ErrOperationNotAllowed) {
		t.Fatalf("Consume with a class outside the whitelist error = %v, want ErrOperationNotAllowed", err)
	}
	if stats := r.Stats(); stats.GrantsConsumed != 0 {
		t.Fatalf("Stats after a denied Consume = %+v, want no consumption", stats)
	}
	mustConsume(t, r, grant.GrantID, "read", "digest-1", 13)
}

func TestConsumeSingleUseAndExpire(t *testing.T) {
	r := newFallback(t, 4, 50, []string{"read"})
	codes := mustIssue(t, r, "user-1", 10)

	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 10)
	first := mustRedeem(t, r, "sess-1", codes[0].Secret, 20)
	mustConsume(t, r, first.GrantID, "read", "digest-1", 25)
	if err := r.Consume(first.GrantID, "read", "digest-1", 26); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("second Consume of the same grant error = %v, want ErrGrantConsumed", err)
	}

	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-2", 30)
	second := mustRedeem(t, r, "sess-1", codes[1].Secret, 40)
	if err := r.Consume(second.GrantID, "read", "digest-2", 100); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume past the validity ticks error = %v, want ErrGrantExpired", err)
	}
	if stats := r.Stats(); stats.GrantsExpired != 1 || stats.GrantsConsumed != 1 {
		t.Fatalf("Stats after a lapsed Consume = %+v, want one expired and one consumed grant", stats)
	}

	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-3", 50)
	third := mustRedeem(t, r, "sess-1", codes[2].Secret, 55)
	r.Expire(1000)
	if stats := r.Stats(); stats.GrantsExpired != 2 {
		t.Fatalf("Stats after Expire = %+v, want two expired grants", stats)
	}
	if err := r.Consume(third.GrantID, "read", "digest-3", 1001); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume of an expired grant error = %v, want ErrGrantExpired", err)
	}
}

func TestAuditTrailIsAppendOnlyAndOrdered(t *testing.T) {
	r := newFallback(t, 2, 100, []string{"read"})
	codes := mustIssue(t, r, "user-1", 10)

	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 10)
	grant := mustRedeem(t, r, "sess-1", codes[0].Secret, 11)

	mustChallenge(t, r, "sess-1", "user-1", "write", "digest-1", 12)
	if _, err := r.Redeem("sess-1", codes[1].Secret, 13); !errors.Is(err, impl.ErrOperationNotAllowed) {
		t.Fatalf("Redeem outside the whitelist error = %v, want ErrOperationNotAllowed", err)
	}
	if err := r.Consume(grant.GrantID, "write", "digest-1", 14); !errors.Is(err, impl.ErrOperationNotAllowed) {
		t.Fatalf("Consume outside the whitelist error = %v, want ErrOperationNotAllowed", err)
	}
	if err := r.Consume(grant.GrantID, "read", "digest-2", 15); !errors.Is(err, impl.ErrClassMismatch) {
		t.Fatalf("Consume with a mismatched digest error = %v, want ErrClassMismatch", err)
	}

	trail := r.AuditTrail()
	if len(trail) != 4 {
		t.Fatalf("AuditTrail length = %d, want 4", len(trail))
	}
	wantKinds := []string{
		impl.EventFallbackIssued,
		impl.EventWhitelistDenied,
		impl.EventWhitelistDenied,
		impl.EventConsumeDenied,
	}
	for i, want := range wantKinds {
		if trail[i].Kind != want {
			t.Fatalf("audit event %d kind = %q, want %q", i, trail[i].Kind, want)
		}
		if trail[i].Seq != i+1 {
			t.Fatalf("audit event %d sequence = %d, want %d", i, trail[i].Seq, i+1)
		}
	}
	if trail[0].GrantID != grant.GrantID || trail[0].Class != "read" || trail[0].User != "user-1" || trail[0].SessionID != "sess-1" {
		t.Fatalf("issuance audit event = %+v, want the read grant of user-1 in sess-1", trail[0])
	}
	if trail[3].GrantID != grant.GrantID || trail[3].Kind != impl.EventConsumeDenied {
		t.Fatalf("denied consume audit event = %+v, want a consume denial for %q", trail[3], grant.GrantID)
	}

	again := r.AuditTrail()
	if len(again) != len(trail) {
		t.Fatalf("second AuditTrail length = %d, want %d", len(again), len(trail))
	}
	again[0].Kind = "tampered"
	if r.AuditTrail()[0].Kind != impl.EventFallbackIssued {
		t.Fatal("AuditTrail exposed the internal event slice")
	}
}

func TestSnapshotRestoreKeepsClassAndFallback(t *testing.T) {
	r := newFallback(t, 3, 100, []string{"read"})
	codes := mustIssue(t, r, "user-1", 10)

	mustChallenge(t, r, "sess-1", "user-1", "read", "digest-1", 10)
	consumed := mustRedeem(t, r, "sess-1", codes[0].Secret, 11)
	mustConsume(t, r, consumed.GrantID, "read", "digest-1", 12)

	mustChallenge(t, r, "sess-2", "user-1", "read", "digest-2", 20)
	active := mustRedeem(t, r, "sess-2", codes[1].Secret, 21)

	snapshot, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snapshot.Grants) != 2 {
		t.Fatalf("snapshot holds %d grants, want 2", len(snapshot.Grants))
	}
	for _, grant := range snapshot.Grants {
		if !grant.Fallback {
			t.Fatalf("snapshot grant %q lost the fallback mark", grant.GrantID)
		}
		if grant.Class != "read" {
			t.Fatalf("snapshot grant %q class = %q, want read", grant.GrantID, grant.Class)
		}
	}
	if len(snapshot.Whitelist) != 1 || snapshot.Whitelist[0] != "read" {
		t.Fatalf("snapshot whitelist = %v, want [read]", snapshot.Whitelist)
	}

	restored := newFallback(t, 3, 100, []string{"read"})
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if class, err := restored.ClassOf(consumed.GrantID); err != nil || class != "read" {
		t.Fatalf("ClassOf after Restore = %q/%v, want read", class, err)
	}
	if stats := restored.Stats(); stats.GrantsConsumed != 1 || stats.GrantsIssued != 2 || stats.CodesRedeemed != 2 {
		t.Fatalf("Stats after Restore = %+v, want the pre-snapshot counters", stats)
	}

	broken := snapshot
	broken.Grants = append([]impl.Grant(nil), snapshot.Grants...)
	broken.Grants[0].Class = ""
	if err := restored.Restore(broken); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an inconsistent snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if class, err := restored.ClassOf(consumed.GrantID); err != nil || class != "read" {
		t.Fatalf("ClassOf after rejected Restore = %q/%v, want the untouched read grant", class, err)
	}
	if err := restored.Consume(consumed.GrantID, "read", "digest-1", 30); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("Consume of the restored consumed grant error = %v, want ErrGrantConsumed", err)
	}
	mustConsume(t, restored, active.GrantID, "read", "digest-2", 31)

	mustChallenge(t, restored, "sess-3", "user-1", "read", "digest-3", 40)
	third := mustRedeem(t, restored, "sess-3", codes[2].Secret, 41)
	if third.Class != "read" || third.User != "user-1" {
		t.Fatalf("grant from a restored unused code = %+v, want a read grant for user-1", third)
	}
}
