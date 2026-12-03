package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-10"
)

func newLease(t *testing.T, maxTokens int, ttlTicks int64) *impl.RedisAskTokenLease {
	t.Helper()
	l := impl.NewRedisAskTokenLease(maxTokens, ttlTicks)
	if l == nil {
		t.Fatal("NewRedisAskTokenLease returned nil")
	}
	return l
}

func mustIssue(t *testing.T, l *impl.RedisAskTokenLease, slot int, node, conn string, tick int64) string {
	t.Helper()
	token, err := l.Issue(slot, node, conn, tick)
	if err != nil {
		t.Fatalf("Issue(%d, %q, %q, %d) failed: %v", slot, node, conn, tick, err)
	}
	if token == "" {
		t.Fatal("Issue returned an empty token")
	}
	return token
}

func mustConsume(t *testing.T, l *impl.RedisAskTokenLease, token, conn string, tick int64) {
	t.Helper()
	if err := l.Consume(token, conn, tick); err != nil {
		t.Fatalf("Consume(%q, %q, %d) failed: %v", token, conn, tick, err)
	}
}

func mustPeek(t *testing.T, l *impl.RedisAskTokenLease, token string) impl.TokenView {
	t.Helper()
	view, err := l.Peek(token)
	if err != nil {
		t.Fatalf("Peek(%q) failed: %v", token, err)
	}
	return view
}

func TestIssueRecordsSlotTargetConnAndExpiry(t *testing.T) {
	l := newLease(t, 8, 10)
	token := mustIssue(t, l, 7, "node-a", "conn-1", 100)
	view := mustPeek(t, l, token)
	if view.Token != token || view.Slot != 7 || view.Node != "node-a" || view.Conn != "conn-1" {
		t.Fatalf("issued view = %+v, want slot 7 on node-a for conn-1", view)
	}
	if view.IssuedTick != 100 || view.ExpireTick != 110 {
		t.Fatalf("issued ticks = %d/%d, want 100/110", view.IssuedTick, view.ExpireTick)
	}
	if view.State != impl.TokenIssued || view.ConsumedTick != 0 {
		t.Fatalf("issued state = %+v, want state %q without a consume tick", view, impl.TokenIssued)
	}
	usage := l.Usage()
	if usage.Max != 8 || usage.Live != 1 || usage.Consumed != 0 || usage.Expired != 0 {
		t.Fatalf("Usage after one Issue = %+v", usage)
	}
	stats := l.Stats()
	if stats.Issued != 1 || stats.Consumed != 0 || stats.Audits == 0 {
		t.Fatalf("Stats after one Issue = %+v, want one issuance and at least one audit record", stats)
	}
}

func TestIssueLimitReclaimsFinishedEntries(t *testing.T) {
	l := newLease(t, 2, 10)
	first := mustIssue(t, l, 1, "node-a", "conn-a", 100)
	second := mustIssue(t, l, 2, "node-b", "conn-b", 100)
	if _, err := l.Issue(3, "node-c", "conn-c", 101); !errors.Is(err, impl.ErrTokenLimit) {
		t.Fatalf("Issue on a full table error = %v, want ErrTokenLimit", err)
	}
	if view := mustPeek(t, l, first); view.State != impl.TokenIssued {
		t.Fatalf("first token after a refused Issue = %+v, want it still issued", view)
	}
	if view := mustPeek(t, l, second); view.State != impl.TokenIssued {
		t.Fatalf("second token after a refused Issue = %+v, want it still issued", view)
	}
	if stats := l.Stats(); stats.LimitRejects != 1 || stats.Issued != 2 {
		t.Fatalf("Stats after a refused Issue = %+v, want one limit refusal and two issuances", stats)
	}
	mustConsume(t, l, first, "conn-a", 102)
	third := mustIssue(t, l, 3, "node-c", "conn-c", 103)
	if third == first || third == second {
		t.Fatalf("Issue after reclaim returned the existing token %q", third)
	}
	if _, err := l.Peek(first); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("Peek on the reclaimed token error = %v, want ErrTokenUnknown", err)
	}
	usage := l.Usage()
	if usage.Max != 2 || usage.Live != 2 || usage.Consumed != 0 {
		t.Fatalf("Usage after reclaim = %+v, want two live tokens and no retained consume record", usage)
	}
}

func TestConsumeRequiresBoundConnection(t *testing.T) {
	l := newLease(t, 4, 10)
	token := mustIssue(t, l, 5, "node-a", "conn-1", 100)
	if err := l.Consume(token, "conn-2", 101); !errors.Is(err, impl.ErrConnMismatch) {
		t.Fatalf("Consume from another connection error = %v, want ErrConnMismatch", err)
	}
	view := mustPeek(t, l, token)
	if view.State != impl.TokenIssued || view.ConsumedTick != 0 {
		t.Fatalf("token after a mismatched Consume = %+v, want it unconsumed", view)
	}
	stats := l.Stats()
	if stats.MismatchRejects != 1 || stats.Consumed != 0 {
		t.Fatalf("Stats after a mismatched Consume = %+v, want one mismatch and no consumption", stats)
	}
	if err := l.Consume(token, "conn-2", 105); !errors.Is(err, impl.ErrConnMismatch) {
		t.Fatalf("second Consume from another connection error = %v, want ErrConnMismatch", err)
	}
	mustConsume(t, l, token, "conn-1", 105)
	if stats := l.Stats(); stats.MismatchRejects != 2 || stats.Consumed != 1 {
		t.Fatalf("Stats after the bound Consume = %+v, want two mismatches and one consumption", stats)
	}
}

func TestConsumeIsOneShotAndRetainsRecord(t *testing.T) {
	l := newLease(t, 4, 10)
	token := mustIssue(t, l, 2, "node-a", "conn-1", 100)
	mustConsume(t, l, token, "conn-1", 101)
	view := mustPeek(t, l, token)
	if view.State != impl.TokenConsumed || view.ConsumedTick != 101 {
		t.Fatalf("consumed view = %+v, want state %q at tick 101", view, impl.TokenConsumed)
	}
	if err := l.Consume(token, "conn-1", 102); !errors.Is(err, impl.ErrTokenUsed) {
		t.Fatalf("second Consume error = %v, want ErrTokenUsed", err)
	}
	usage := l.Usage()
	if usage.Live != 0 || usage.Consumed != 1 {
		t.Fatalf("Usage after a repeated Consume = %+v", usage)
	}
	if stats := l.Stats(); stats.Consumed != 1 || stats.UsedRejects != 1 {
		t.Fatalf("Stats after a repeated Consume = %+v, want one consumption and one used refusal", stats)
	}
}

func TestExpiredTokenRefusedAndRetained(t *testing.T) {
	l := newLease(t, 4, 10)
	token := mustIssue(t, l, 1, "node-a", "conn-1", 100)
	if err := l.Consume(token, "conn-1", 150); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("Consume long past the lease error = %v, want ErrTokenExpired", err)
	}
	view := mustPeek(t, l, token)
	if view.State != impl.TokenExpired {
		t.Fatalf("view after a late Consume = %+v, want state %q", view, impl.TokenExpired)
	}
	if err := l.Consume(token, "conn-1", 151); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("second late Consume error = %v, want ErrTokenExpired", err)
	}
	usage := l.Usage()
	if usage.Live != 0 || usage.Expired != 1 || usage.Consumed != 0 {
		t.Fatalf("Usage after late Consumes = %+v, want one expired record and nothing consumed", usage)
	}
	stats := l.Stats()
	if stats.Consumed != 0 || stats.Expired != 1 || stats.ExpiredRejects != 2 {
		t.Fatalf("Stats after late Consumes = %+v, want one expired token and two expired refusals", stats)
	}
}

func TestExpireRemovesDeadTokensOnly(t *testing.T) {
	l := newLease(t, 8, 10)
	first := mustIssue(t, l, 1, "node-a", "conn-a", 100)
	second := mustIssue(t, l, 2, "node-b", "conn-b", 105)
	third := mustIssue(t, l, 3, "node-c", "conn-c", 130)
	if removed := l.Expire(109); removed != 0 {
		t.Fatalf("Expire before any deadline removed %d tokens, want 0", removed)
	}
	if removed := l.Expire(112); removed != 1 {
		t.Fatalf("Expire at 112 removed %d tokens, want 1", removed)
	}
	if _, err := l.Peek(first); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("Peek on the expired token error = %v, want ErrTokenUnknown", err)
	}
	mustConsume(t, l, second, "conn-b", 112)
	if removed := l.Expire(150); removed != 1 {
		t.Fatalf("Expire at 150 removed %d tokens, want 1", removed)
	}
	if view := mustPeek(t, l, second); view.State != impl.TokenConsumed {
		t.Fatalf("consumed token after later Expire = %+v, want it retained", view)
	}
	if _, err := l.Peek(third); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("Peek on the second expired token error = %v, want ErrTokenUnknown", err)
	}
	usage := l.Usage()
	if usage.Live != 0 || usage.Consumed != 1 || usage.Expired != 0 {
		t.Fatalf("Usage after Expire = %+v, want only the consumed record left", usage)
	}
	if stats := l.Stats(); stats.Expired != 2 || stats.Consumed != 1 {
		t.Fatalf("Stats after Expire = %+v, want two expired tokens and one consumption", stats)
	}
}

func TestRevokeConnClearsOnlyUnconsumedOfThatConn(t *testing.T) {
	l := newLease(t, 8, 10)
	first := mustIssue(t, l, 1, "node-a", "conn-a", 100)
	second := mustIssue(t, l, 2, "node-b", "conn-a", 100)
	other := mustIssue(t, l, 3, "node-c", "conn-b", 100)
	mustConsume(t, l, second, "conn-a", 101)
	if revoked := l.RevokeConn("conn-a"); revoked != 1 {
		t.Fatalf("RevokeConn removed %d tokens, want 1", revoked)
	}
	if got := l.ListByConn("conn-a"); len(got) != 0 {
		t.Fatalf("ListByConn after revoke = %v, want none", got)
	}
	if err := l.Consume(first, "conn-a", 102); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("Consume after revoke error = %v, want ErrTokenUnknown", err)
	}
	stats := l.Stats()
	if stats.Revoked != 1 || stats.UnknownRejects != 1 {
		t.Fatalf("Stats after revoke = %+v, want one revoked token and one unknown refusal", stats)
	}
	mustConsume(t, l, other, "conn-b", 102)
	if err := l.Consume(second, "conn-a", 103); !errors.Is(err, impl.ErrTokenUsed) {
		t.Fatalf("Consume of the earlier consumed token error = %v, want ErrTokenUsed", err)
	}
	if revoked := l.RevokeConn("conn-a"); revoked != 0 {
		t.Fatalf("repeated RevokeConn removed %d tokens, want 0", revoked)
	}
}

func TestConsumeAfterCleanupIsUnknown(t *testing.T) {
	l := newLease(t, 4, 10)
	token := mustIssue(t, l, 1, "node-a", "conn-1", 100)
	if removed := l.Expire(150); removed != 1 {
		t.Fatalf("Expire removed %d tokens, want 1", removed)
	}
	if err := l.Consume(token, "conn-1", 150); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("Consume on a cleaned token error = %v, want ErrTokenUnknown", err)
	}
	if _, err := l.Peek(token); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("Peek on a cleaned token error = %v, want ErrTokenUnknown", err)
	}
	if err := l.Consume("ask-never-issued", "conn-1", 150); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("Consume on a never issued token error = %v, want ErrTokenUnknown", err)
	}
	if err := l.BindTarget("ask-never-issued", "node-z"); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("BindTarget on a never issued token error = %v, want ErrTokenUnknown", err)
	}
	if stats := l.Stats(); stats.UnknownRejects != 3 {
		t.Fatalf("unknown refusals = %d, want 3", stats.UnknownRejects)
	}
}

func TestBindTargetMovesAndIsIdempotent(t *testing.T) {
	l := newLease(t, 4, 10)
	token := mustIssue(t, l, 2, "node-a", "conn-1", 100)
	if err := l.BindTarget(token, "node-b"); err != nil {
		t.Fatalf("BindTarget failed: %v", err)
	}
	view := mustPeek(t, l, token)
	if view.Node != "node-b" || view.Slot != 2 || view.Conn != "conn-1" || view.State != impl.TokenIssued {
		t.Fatalf("view after retarget = %+v, want node-b with the original slot and connection", view)
	}
	if stats := l.Stats(); stats.Rebinds != 1 {
		t.Fatalf("rebind counter = %d, want 1", stats.Rebinds)
	}
	if err := l.BindTarget(token, "node-b"); err != nil {
		t.Fatalf("idempotent BindTarget failed: %v", err)
	}
	if stats := l.Stats(); stats.Rebinds != 1 {
		t.Fatalf("rebind counter after an idempotent call = %d, want 1", stats.Rebinds)
	}
	if err := l.BindTarget(token, "node-c"); err != nil {
		t.Fatalf("second retarget failed: %v", err)
	}
	if view := mustPeek(t, l, token); view.Node != "node-c" {
		t.Fatalf("view after the second retarget = %+v, want node-c", view)
	}
}

func TestBindTargetRefusesUsedAndExpiredTokens(t *testing.T) {
	l := newLease(t, 4, 10)
	used := mustIssue(t, l, 1, "node-a", "conn-1", 100)
	mustConsume(t, l, used, "conn-1", 101)
	if err := l.BindTarget(used, "node-x"); !errors.Is(err, impl.ErrTokenUsed) {
		t.Fatalf("BindTarget on a consumed token error = %v, want ErrTokenUsed", err)
	}
	expired := mustIssue(t, l, 2, "node-b", "conn-1", 100)
	if err := l.Consume(expired, "conn-1", 150); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("late Consume error = %v, want ErrTokenExpired", err)
	}
	if err := l.BindTarget(expired, "node-y"); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("BindTarget on an expired token error = %v, want ErrTokenExpired", err)
	}
	if view := mustPeek(t, l, expired); view.Node != "node-b" {
		t.Fatalf("expired token after a refused BindTarget = %+v, want node-b unchanged", view)
	}
	stats := l.Stats()
	if stats.Rebinds != 0 || stats.UsedRejects != 1 || stats.ExpiredRejects != 2 {
		t.Fatalf("Stats after refused rebinds = %+v", stats)
	}
}

func TestListByConnAndUsageAreReadOnlyViews(t *testing.T) {
	l := newLease(t, 6, 10)
	first := mustIssue(t, l, 1, "node-a", "conn-a", 100)
	second := mustIssue(t, l, 2, "node-b", "conn-a", 101)
	third := mustIssue(t, l, 3, "node-c", "conn-b", 102)

	if got, want := l.ListByConn("conn-a"), []string{first, second}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListByConn(conn-a) = %v, want %v", got, want)
	}
	if got, want := l.ListByConn("conn-b"), []string{third}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ListByConn(conn-b) = %v, want %v", got, want)
	}
	if got := l.ListByConn("conn-missing"); len(got) != 0 {
		t.Fatalf("ListByConn for an unknown connection = %v, want none", got)
	}
	usage := l.Usage()
	stats := l.Stats()
	if again := l.Usage(); !reflect.DeepEqual(usage, again) {
		t.Fatalf("Usage changed between read-only calls: %+v then %+v", usage, again)
	}
	if again := l.Stats(); !reflect.DeepEqual(stats, again) {
		t.Fatalf("Stats changed between read-only calls: %+v then %+v", stats, again)
	}
	if usage.Max != 6 || usage.Live != 3 || usage.Consumed != 0 {
		t.Fatalf("Usage of three live tokens = %+v", usage)
	}
	if stats.Issued != 3 || stats.Consumed != 0 || stats.Audits != 3 {
		t.Fatalf("Stats after three Issues = %+v, want three issuance audit records", stats)
	}

	if err := l.Consume(first, "conn-a", 120); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("Consume past the untouched deadline error = %v, want ErrTokenExpired", err)
	}
	if removed := l.Expire(120); removed != 3 {
		t.Fatalf("Expire after the read-only calls removed %d tokens, want 3", removed)
	}
}

func TestSnapshotRestoreKeepsConfigurationAndCounters(t *testing.T) {
	l := newLease(t, 3, 10)
	consumed := mustIssue(t, l, 1, "node-a", "conn-a", 100)
	mustConsume(t, l, consumed, "conn-a", 101)
	mustIssue(t, l, 2, "node-b", "conn-b", 102)

	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	restored := newLease(t, 9, 99)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if usage := restored.Usage(); usage.Max != 3 {
		t.Fatalf("restored capacity = %d, want 3", usage.Max)
	}
	stats := restored.Stats()
	if stats.Issued != 2 || stats.Consumed != 1 || stats.LimitRejects != 0 {
		t.Fatalf("restored Stats = %+v, want the snapshot counters", stats)
	}
	fresh := mustIssue(t, restored, 7, "node-c", "conn-c", 200)
	mustConsume(t, restored, fresh, "conn-c", 205)
	if view := mustPeek(t, restored, fresh); view.State != impl.TokenConsumed {
		t.Fatalf("fresh token after Restore = %+v, want it consumable on the restored lease", view)
	}
	if got := restored.ListByConn("conn-c"); len(got) != 0 {
		t.Fatalf("ListByConn after consuming the fresh token = %v, want none", got)
	}
}

func TestRestoreRejectsBrokenSnapshotAndKeepsState(t *testing.T) {
	l := newLease(t, 4, 10)
	token := mustIssue(t, l, 1, "node-a", "conn-1", 100)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) < 4 {
		t.Fatalf("snapshot payload too short: %d bytes", len(data))
	}
	if err := l.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a truncated snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if err := l.Restore([]byte("{not-a-snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := l.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty payload error = %v, want ErrInvalidSnapshot", err)
	}
	if view := mustPeek(t, l, token); view.State != impl.TokenIssued {
		t.Fatalf("token after rejected Restores = %+v, want it still issued", view)
	}
	mustConsume(t, l, token, "conn-1", 105)
	if stats := l.Stats(); stats.Consumed != 1 {
		t.Fatalf("Stats after the live Consume = %+v, want one consumption", stats)
	}
}

func TestConcurrentConsumeHasSingleWinner(t *testing.T) {
	l := newLease(t, 4, 10)
	token := mustIssue(t, l, 1, "node-a", "conn-1", 100)
	const workers = 8
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- l.Consume(token, "conn-1", 101)
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	used := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrTokenUsed):
			used++
		default:
			t.Fatalf("concurrent Consume error = %v, want nil or ErrTokenUsed", err)
		}
	}
	if successes != 1 || used != workers-1 {
		t.Fatalf("concurrent Consume gave %d successes and %d used refusals, want 1 and %d", successes, used, workers-1)
	}
	stats := l.Stats()
	if stats.Consumed != 1 || stats.UsedRejects != workers-1 {
		t.Fatalf("Stats after concurrent Consume = %+v, want one winner and %d refusals", stats, workers-1)
	}
}

func TestConcurrentIssueRespectsLimit(t *testing.T) {
	l := newLease(t, 5, 10)
	const workers = 20
	type outcome struct {
		token string
		err   error
	}
	start := make(chan struct{})
	out := make(chan outcome, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			<-start
			token, err := l.Issue(slot, "node-a", "conn-a", 100)
			out <- outcome{token: token, err: err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(out)
	issued := make(map[string]bool, workers)
	refused := 0
	for result := range out {
		switch {
		case result.err == nil:
			if result.token == "" {
				t.Fatal("Issue succeeded with an empty token")
			}
			if issued[result.token] {
				t.Fatalf("Issue returned the duplicate token %q", result.token)
			}
			issued[result.token] = true
		case errors.Is(result.err, impl.ErrTokenLimit):
			refused++
		default:
			t.Fatalf("concurrent Issue error = %v, want nil or ErrTokenLimit", result.err)
		}
	}
	if len(issued) != 5 || refused != workers-5 {
		t.Fatalf("concurrent Issue gave %d tokens and %d refusals, want 5 and %d", len(issued), refused, workers-5)
	}
	usage := l.Usage()
	if usage.Max != 5 || usage.Live != 5 {
		t.Fatalf("Usage after concurrent Issue = %+v, want a full table of live tokens", usage)
	}
	if stats := l.Stats(); stats.Issued != 5 || stats.LimitRejects != workers-5 {
		t.Fatalf("Stats after concurrent Issue = %+v", stats)
	}
}
