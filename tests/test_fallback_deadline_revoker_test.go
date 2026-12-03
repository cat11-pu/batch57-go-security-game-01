package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-15"
)

func newRevoker(t *testing.T, codesPerUser, grantTicks int) *impl.FallbackDeadlineRevoker {
	t.Helper()
	r, err := impl.NewFallbackDeadlineRevoker(codesPerUser, grantTicks)
	if err != nil {
		t.Fatalf("NewFallbackDeadlineRevoker(%d, %d) failed: %v", codesPerUser, grantTicks, err)
	}
	if r == nil {
		t.Fatal("NewFallbackDeadlineRevoker returned nil")
	}
	return r
}

func mustIssue(t *testing.T, r *impl.FallbackDeadlineRevoker, user string, tick int) []impl.Code {
	t.Helper()
	codes, err := r.Issue(user, tick)
	if err != nil {
		t.Fatalf("Issue(%q, %d) failed: %v", user, tick, err)
	}
	return codes
}

func mustBegin(t *testing.T, r *impl.FallbackDeadlineRevoker, sessionID, user, operation, digest string, deadline, tick int) string {
	t.Helper()
	id, err := r.BeginChallenge(sessionID, user, operation, digest, deadline, tick)
	if err != nil {
		t.Fatalf("BeginChallenge(%q, %q, %q, %q, %d, %d) failed: %v", sessionID, user, operation, digest, deadline, tick, err)
	}
	if id == "" {
		t.Fatal("BeginChallenge returned an empty challenge identifier")
	}
	return id
}

func mustRedeem(t *testing.T, r *impl.FallbackDeadlineRevoker, challengeID, code string, tick int) impl.Grant {
	t.Helper()
	grant, err := r.Redeem(challengeID, code, tick)
	if err != nil {
		t.Fatalf("Redeem(%q, ..., %d) failed: %v", challengeID, tick, err)
	}
	return grant
}

func TestConstructorRejectsNonPositiveParameters(t *testing.T) {
	cases := []struct {
		codesPerUser int
		grantTicks   int
	}{
		{0, 5},
		{-1, 5},
		{2, 0},
		{2, -3},
	}
	for _, c := range cases {
		r, err := impl.NewFallbackDeadlineRevoker(c.codesPerUser, c.grantTicks)
		if !errors.Is(err, impl.ErrDeadlineInvalid) {
			t.Fatalf("NewFallbackDeadlineRevoker(%d, %d) error = %v, want ErrDeadlineInvalid", c.codesPerUser, c.grantTicks, err)
		}
		if r != nil {
			t.Fatalf("NewFallbackDeadlineRevoker(%d, %d) returned a live revoker for invalid parameters", c.codesPerUser, c.grantTicks)
		}
	}

	r, err := impl.NewFallbackDeadlineRevoker(2, 7)
	if err != nil {
		t.Fatalf("NewFallbackDeadlineRevoker(2, 7) failed: %v", err)
	}
	if r == nil {
		t.Fatal("NewFallbackDeadlineRevoker(2, 7) returned nil")
	}
}

func TestIssueReturnsDistinctPerUserCodes(t *testing.T) {
	r := newRevoker(t, 3, 100)
	codes := mustIssue(t, r, "user-1", 50)
	if len(codes) != 3 {
		t.Fatalf("Issue returned %d codes, want 3", len(codes))
	}
	seen := make(map[string]bool, len(codes))
	for _, code := range codes {
		if code.User != "user-1" {
			t.Fatalf("code user = %q, want user-1", code.User)
		}
		if code.Secret == "" {
			t.Fatal("Issue returned a code with an empty secret")
		}
		if code.Issued != 50 {
			t.Fatalf("code issue tick = %d, want 50", code.Issued)
		}
		if code.State != impl.CodeActive {
			t.Fatalf("code state = %q, want %q", code.State, impl.CodeActive)
		}
		if seen[code.Secret] {
			t.Fatalf("Issue returned the duplicate secret %q", code.Secret)
		}
		seen[code.Secret] = true
	}
	if stats := r.Stats(); stats.CodesIssued != 3 || stats.CodesRedeemed != 0 {
		t.Fatalf("Stats after Issue = %+v, want 3 issued and 0 redeemed", stats)
	}
}

func TestReissueRevokesUnspentCodesButKeepsUsedMarks(t *testing.T) {
	r := newRevoker(t, 2, 1000)
	first := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 1000, 10)
	spent := mustRedeem(t, r, challenge, first[0].Secret, 11)
	if spent.State != impl.GrantActive {
		t.Fatalf("first grant state = %q, want %q", spent.State, impl.GrantActive)
	}

	second := mustIssue(t, r, "user-1", 12)
	if _, err := r.Redeem(challenge, first[0].Secret, 13); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("Redeem of an already spent code after reissue error = %v, want ErrCodeUsed", err)
	}
	if _, err := r.Redeem(challenge, first[1].Secret, 13); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem of a revoked code error = %v, want ErrCodeInvalid", err)
	}
	if _, err := r.Redeem(challenge, "no-such-recovery-code", 13); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem of an unknown code error = %v, want ErrCodeInvalid", err)
	}

	fresh := mustRedeem(t, r, challenge, second[0].Secret, 14)
	if fresh.User != "user-1" || fresh.Operation != "rebind-phone" || fresh.Digest != "digest-1" {
		t.Fatalf("fresh grant = %+v, want the user operation and digest of the challenge", fresh)
	}
	if stats := r.Stats(); stats.CodesIssued != 4 || stats.CodesRedeemed != 2 || stats.CodesRevoked != 1 {
		t.Fatalf("Stats after reissue = %+v, want 4 issued, 2 redeemed and 1 revoked", stats)
	}
}

func TestBeginChallengeRejectsPastDeadline(t *testing.T) {
	r := newRevoker(t, 2, 10)
	if _, err := r.BeginChallenge("sess-1", "user-1", "rebind-phone", "digest-1", 99, 100); !errors.Is(err, impl.ErrDeadlineInvalid) {
		t.Fatalf("BeginChallenge with a deadline before the current tick error = %v, want ErrDeadlineInvalid", err)
	}
	atDeadline := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 100, 100)
	if atDeadline == "" {
		t.Fatal("BeginChallenge at the current tick returned no challenge identifier")
	}
	if stats := r.Stats(); stats.Challenges != 1 {
		t.Fatalf("Stats after BeginChallenge = %+v, want one challenge", stats)
	}
}

func TestRepeatedIdenticalChallengeKeepsSameIdentifier(t *testing.T) {
	r := newRevoker(t, 3, 50)
	first := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 500, 10)
	second := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 500, 20)
	if second != first {
		t.Fatalf("repeated identical challenge = %q, want the original %q", second, first)
	}
	if _, err := r.BeginChallenge("sess-1", "user-1", "rebind-phone", "digest-2", 500, 21); !errors.Is(err, impl.ErrDeadlineInvalid) {
		t.Fatalf("BeginChallenge with a different digest error = %v, want ErrDeadlineInvalid", err)
	}
	third := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 500, 22)
	if third != first {
		t.Fatalf("challenge identifier after a rejected variant = %q, want the original %q", third, first)
	}
	if stats := r.Stats(); stats.Challenges != 1 {
		t.Fatalf("Stats after repeated challenges = %+v, want one challenge", stats)
	}
}

func TestRedeemRejectsWrongUserUnknownAndSpentCodes(t *testing.T) {
	r := newRevoker(t, 2, 100)
	mine := mustIssue(t, r, "user-1", 10)
	other := mustIssue(t, r, "user-2", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 500, 20)

	if _, err := r.Redeem(challenge, other[0].Secret, 21); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem with another user's code error = %v, want ErrCodeInvalid", err)
	}
	if _, err := r.Redeem(challenge, "not-a-code", 21); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem with an unknown code error = %v, want ErrCodeInvalid", err)
	}

	grant := mustRedeem(t, r, challenge, mine[0].Secret, 22)
	if grant.State != impl.GrantActive {
		t.Fatalf("grant state = %q, want %q", grant.State, impl.GrantActive)
	}
	if grant.SessionID != "sess-1" || grant.ChallengeID != challenge {
		t.Fatalf("grant binding = %+v, want sess-1 and challenge %q", grant, challenge)
	}
	if _, err := r.Redeem(challenge, mine[0].Secret, 23); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("Redeem of a spent code error = %v, want ErrCodeUsed", err)
	}
	if stats := r.Stats(); stats.CodesRedeemed != 1 || stats.GrantsIssued != 1 || stats.DeniedCodeUsed != 1 {
		t.Fatalf("Stats after redemption = %+v, want one redemption and one spent-code refusal", stats)
	}
}

func TestRedeemRejectsChallengeAtItsDeadline(t *testing.T) {
	r := newRevoker(t, 2, 1000)
	codes := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 50, 40)

	before := mustRedeem(t, r, challenge, codes[0].Secret, 49)
	if before.OperationDeadline != 50 || before.Deadline != 50 {
		t.Fatalf("grant deadline = %d with operation deadline %d, want both 50", before.Deadline, before.OperationDeadline)
	}
	if _, err := r.Redeem(challenge, codes[1].Secret, 50); !errors.Is(err, impl.ErrOperationClosed) {
		t.Fatalf("Redeem at the operation deadline error = %v, want ErrOperationClosed", err)
	}
	if stats := r.Stats(); stats.CodesRedeemed != 1 || stats.DeniedOperationClosed != 1 {
		t.Fatalf("Stats after deadline refusal = %+v, want one redemption and one closed refusal", stats)
	}
}

func TestConsumeWithinWindowSucceedsOnlyOnce(t *testing.T) {
	r := newRevoker(t, 2, 30)
	codes := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 100, 10)
	grant := mustRedeem(t, r, challenge, codes[0].Secret, 60)

	if grant.Expires != 90 {
		t.Fatalf("grant own window end = %d, want 90", grant.Expires)
	}
	if grant.Deadline != 90 {
		t.Fatalf("grant effective deadline = %d, want the earlier window end 90", grant.Deadline)
	}
	deadline, err := r.DeadlineOf(grant.GrantID)
	if err != nil {
		t.Fatalf("DeadlineOf failed: %v", err)
	}
	if deadline != 90 {
		t.Fatalf("DeadlineOf = %d, want 90", deadline)
	}

	if err := r.Consume(grant.GrantID, "rebind-phone", "digest-1", 70); err != nil {
		t.Fatalf("Consume inside the window failed: %v", err)
	}
	if err := r.Consume(grant.GrantID, "rebind-phone", "digest-1", 71); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("second Consume error = %v, want ErrGrantConsumed", err)
	}
	if stats := r.Stats(); stats.GrantsConsumed != 1 || stats.DeniedGrantConsumed != 1 {
		t.Fatalf("Stats after Consume = %+v, want one consumption and one consumed refusal", stats)
	}
}

func TestConsumeRejectsGrantWindowExpiry(t *testing.T) {
	r := newRevoker(t, 2, 10)
	codes := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 1000, 10)
	first := mustRedeem(t, r, challenge, codes[0].Secret, 20)
	second := mustRedeem(t, r, challenge, codes[1].Secret, 20)

	if first.Expires != 30 || first.Deadline != 30 {
		t.Fatalf("first grant window = %+v, want expiring at 30", first)
	}
	if err := r.Consume(first.GrantID, "rebind-phone", "digest-1", 29); err != nil {
		t.Fatalf("Consume one tick before the window end failed: %v", err)
	}
	if err := r.Consume(second.GrantID, "rebind-phone", "digest-1", 30); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume at the window end error = %v, want ErrGrantExpired", err)
	}
	if stats := r.Stats(); stats.GrantsConsumed != 1 || stats.DeniedGrantExpired != 1 {
		t.Fatalf("Stats after window expiry = %+v, want one consumption and one expiry refusal", stats)
	}
}

func TestConsumeRejectsOperationAndDigestMismatch(t *testing.T) {
	r := newRevoker(t, 2, 100)
	codes := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 1000, 10)
	grant := mustRedeem(t, r, challenge, codes[0].Secret, 20)

	if err := r.Consume(grant.GrantID, "rebind-email", "digest-1", 30); !errors.Is(err, impl.ErrGrantMismatch) {
		t.Fatalf("Consume with a different operation error = %v, want ErrGrantMismatch", err)
	}
	if err := r.Consume(grant.GrantID, "rebind-phone", "digest-2", 30); !errors.Is(err, impl.ErrGrantMismatch) {
		t.Fatalf("Consume with a different digest error = %v, want ErrGrantMismatch", err)
	}
	if err := r.Consume(grant.GrantID, "rebind-phone", "digest-1", 30); err != nil {
		t.Fatalf("Consume after rejected requests failed: %v", err)
	}
	if stats := r.Stats(); stats.DeniedMismatch != 2 || stats.GrantsConsumed != 1 {
		t.Fatalf("Stats after mismatches = %+v, want two mismatches and one consumption", stats)
	}
}

func TestCancelVoidsOnlyUnspentGrant(t *testing.T) {
	r := newRevoker(t, 3, 100)
	codes := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 500, 10)
	first := mustRedeem(t, r, challenge, codes[0].Secret, 20)

	if err := r.Cancel(first.GrantID, 25); err != nil {
		t.Fatalf("Cancel of an unspent grant failed: %v", err)
	}
	deadline, err := r.DeadlineOf(first.GrantID)
	if err != nil {
		t.Fatalf("DeadlineOf after Cancel failed: %v", err)
	}
	if deadline != 120 {
		t.Fatalf("DeadlineOf after Cancel = %d, want the unchanged 120", deadline)
	}
	if err := r.Consume(first.GrantID, "rebind-phone", "digest-1", 30); err == nil {
		t.Fatal("Consume of a cancelled grant succeeded")
	}

	second := mustRedeem(t, r, challenge, codes[1].Secret, 30)
	if err := r.Consume(second.GrantID, "rebind-phone", "digest-1", 40); err != nil {
		t.Fatalf("Consume of the second grant failed: %v", err)
	}
	if err := r.Cancel(second.GrantID, 41); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("Cancel of a consumed grant error = %v, want ErrGrantConsumed", err)
	}
	if stats := r.Stats(); stats.GrantsCancelled != 1 {
		t.Fatalf("Stats after Cancel = %+v, want one cancelled grant", stats)
	}
}

func TestExpireCleansExpiredGrantsIdempotently(t *testing.T) {
	r := newRevoker(t, 3, 5)
	codes := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 1000, 10)
	first := mustRedeem(t, r, challenge, codes[0].Secret, 10)
	second := mustRedeem(t, r, challenge, codes[1].Secret, 20)

	r.Expire(15)
	if stats := r.Stats(); stats.Cleaned != 1 {
		t.Fatalf("Stats after the first Expire = %+v, want one cleaned grant", stats)
	}
	r.Expire(15)
	if stats := r.Stats(); stats.Cleaned != 1 {
		t.Fatalf("Stats after the repeated Expire = %+v, want the cleanup count to stay at one", stats)
	}
	if err := r.Consume(first.GrantID, "rebind-phone", "digest-1", 16); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume of the cleaned grant error = %v, want ErrGrantExpired", err)
	}
	if err := r.Consume(second.GrantID, "rebind-phone", "digest-1", 24); err != nil {
		t.Fatalf("Consume of the still live grant failed: %v", err)
	}
}

func TestSnapshotRestoreKeepsDeadlineAndChallenge(t *testing.T) {
	r := newRevoker(t, 2, 40)
	codes := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 200, 10)
	grant := mustRedeem(t, r, challenge, codes[0].Secret, 20)

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := r.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	deadline, err := r.DeadlineOf(grant.GrantID)
	if err != nil {
		t.Fatalf("DeadlineOf after a rejected Restore failed: %v", err)
	}
	if deadline != 60 {
		t.Fatalf("DeadlineOf after a rejected Restore = %d, want the untouched 60", deadline)
	}

	restored, err := impl.NewFallbackDeadlineRevoker(1, 1)
	if err != nil {
		t.Fatalf("NewFallbackDeadlineRevoker for restore failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredDeadline, err := restored.DeadlineOf(grant.GrantID)
	if err != nil {
		t.Fatalf("DeadlineOf after Restore failed: %v", err)
	}
	if restoredDeadline != 60 {
		t.Fatalf("restored deadline = %d, want 60", restoredDeadline)
	}
	if repeated := mustBegin(t, restored, "sess-1", "user-1", "rebind-phone", "digest-1", 200, 12); repeated != challenge {
		t.Fatalf("restored challenge identifier = %q, want %q", repeated, challenge)
	}
	next := mustRedeem(t, restored, challenge, codes[1].Secret, 25)
	if next.Expires != 65 || next.Deadline != 65 {
		t.Fatalf("grant after Restore = %+v, want the restored 40 tick window ending at 65", next)
	}
	if err := restored.Consume(grant.GrantID, "rebind-phone", "digest-1", 30); err != nil {
		t.Fatalf("Consume of the restored grant failed: %v", err)
	}
}

func TestStatsCountersStayStable(t *testing.T) {
	r := newRevoker(t, 2, 50)
	codes := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 500, 10)
	first := mustRedeem(t, r, challenge, codes[0].Secret, 20)
	if err := r.Consume(first.GrantID, "rebind-phone", "digest-1", 30); err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	if _, err := r.Redeem(challenge, "unknown-code", 31); !errors.Is(err, impl.ErrCodeInvalid) {
		t.Fatalf("Redeem of an unknown code error = %v, want ErrCodeInvalid", err)
	}
	if _, err := r.Redeem(challenge, codes[0].Secret, 31); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("Redeem of a spent code error = %v, want ErrCodeUsed", err)
	}
	second := mustRedeem(t, r, challenge, codes[1].Secret, 32)
	if err := r.Consume(second.GrantID, "rebind-email", "digest-1", 33); !errors.Is(err, impl.ErrGrantMismatch) {
		t.Fatalf("Consume with a different operation error = %v, want ErrGrantMismatch", err)
	}

	firstStats := r.Stats()
	secondStats := r.Stats()
	if firstStats != secondStats {
		t.Fatalf("repeated Stats differ: %+v vs %+v", firstStats, secondStats)
	}
	want := impl.RevokerStats{
		CodesIssued:       2,
		CodesRedeemed:     2,
		CodesRevoked:      0,
		Challenges:        1,
		GrantsIssued:      2,
		GrantsConsumed:    1,
		GrantsCancelled:   0,
		DeniedCodeInvalid: 1,
		DeniedCodeUsed:    1,
		DeniedMismatch:    1,
		Cleaned:           0,
	}
	if firstStats != want {
		t.Fatalf("Stats = %+v, want %+v", firstStats, want)
	}
}

func TestConcurrentConsumeHasSingleWinner(t *testing.T) {
	r := newRevoker(t, 2, 100)
	codes := mustIssue(t, r, "user-1", 10)
	challenge := mustBegin(t, r, "sess-1", "user-1", "rebind-phone", "digest-1", 1000, 10)
	grant := mustRedeem(t, r, challenge, codes[0].Secret, 20)

	const workers = 8
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- r.Consume(grant.GrantID, "rebind-phone", "digest-1", 30)
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	success := 0
	consumed := 0
	other := 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrGrantConsumed):
			consumed++
		default:
			other++
		}
	}
	if success != 1 || consumed != workers-1 || other != 0 {
		t.Fatalf("concurrent Consume results: success=%d consumed=%d other=%d, want 1/%d/0", success, consumed, other, workers-1)
	}
	if stats := r.Stats(); stats.GrantsConsumed != 1 || stats.DeniedGrantConsumed != workers-1 {
		t.Fatalf("Stats after concurrent Consume = %+v, want one consumption and %d consumed refusals", stats, workers-1)
	}
}
