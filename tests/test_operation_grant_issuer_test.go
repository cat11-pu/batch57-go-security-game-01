package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-11"
)

func newIssuer(t *testing.T, grantTicks int64) *impl.OperationGrantIssuer {
	t.Helper()
	s := impl.NewOperationGrantIssuer(grantTicks)
	if s == nil {
		t.Fatal("NewOperationGrantIssuer returned nil")
	}
	return s
}

func mustChallenge(t *testing.T, s *impl.OperationGrantIssuer, sessionID, user, operation, digest string, tick int64) impl.Challenge {
	t.Helper()
	c, err := s.BeginChallenge(sessionID, user, operation, digest, tick)
	if err != nil {
		t.Fatalf("BeginChallenge(%q, %q, %q, %q, %d) failed: %v", sessionID, user, operation, digest, tick, err)
	}
	return c
}

func mustApprove(t *testing.T, s *impl.OperationGrantIssuer, challengeID, proof string, tick int64) impl.Grant {
	t.Helper()
	g, err := s.Approve(challengeID, proof, tick)
	if err != nil {
		t.Fatalf("Approve(%q, %q, %d) failed: %v", challengeID, proof, tick, err)
	}
	return g
}

func mustConsume(t *testing.T, s *impl.OperationGrantIssuer, grantID, operation, consumer string, tick int64) {
	t.Helper()
	if err := s.Consume(grantID, operation, consumer, tick); err != nil {
		t.Fatalf("Consume(%q, %q, %q, %d) failed: %v", grantID, operation, consumer, tick, err)
	}
}

func TestBeginChallengeKeepsChallengePending(t *testing.T) {
	s := newIssuer(t, 10)
	c := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	if c.ChallengeID == "" {
		t.Fatal("BeginChallenge returned an empty challenge number")
	}
	if c.SessionID != "sess-1" || c.User != "user-1" || c.Operation != "op-alpha" || c.Digest != "digest-alpha" {
		t.Fatalf("challenge = %+v, want the submitted session/user/operation/digest", c)
	}
	if c.OpenedTick != 100 {
		t.Fatalf("challenge opened tick = %d, want 100", c.OpenedTick)
	}
	if c.State != impl.ChallengePending {
		t.Fatalf("challenge state = %q, want %q", c.State, impl.ChallengePending)
	}
	stored, ok := s.ChallengeOf(c.ChallengeID)
	if !ok || stored.ChallengeID != c.ChallengeID || stored.State != impl.ChallengePending {
		t.Fatalf("ChallengeOf(%q) = %+v/%v, want the pending challenge", c.ChallengeID, stored, ok)
	}
	stats := s.Stats()
	if stats.Challenges != 1 || stats.Pending != 1 || stats.Approved != 0 || stats.Grants != 0 {
		t.Fatalf("Stats after BeginChallenge = %+v, want one pending challenge and no grants", stats)
	}
}

func TestUnknownIdentifiersAreRejected(t *testing.T) {
	s := newIssuer(t, 10)
	if _, err := s.Approve("chal-missing", "digest", 100); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("Approve of an unknown challenge error = %v, want ErrChallengeNotFound", err)
	}
	if err := s.Consume("grant-missing", "op-alpha", "runner-a", 100); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("Consume of an unknown grant error = %v, want ErrChallengeNotFound", err)
	}
	if err := s.Cancel("grant-missing", 100); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("Cancel of an unknown grant error = %v, want ErrChallengeNotFound", err)
	}
	if _, err := s.ConsumedBy("grant-missing"); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("ConsumedBy of an unknown grant error = %v, want ErrChallengeNotFound", err)
	}
	if _, err := s.ConsumeMarkOf("grant-missing"); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("ConsumeMarkOf of an unknown grant error = %v, want ErrChallengeNotFound", err)
	}
	c := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	if stored, ok := s.ChallengeOf(c.ChallengeID); !ok || stored.State != impl.ChallengePending {
		t.Fatalf("challenge after rejected lookups = %+v/%v, want it untouched and pending", stored, ok)
	}
	stats := s.Stats()
	if stats.Challenges != 1 || stats.Pending != 1 || stats.Grants != 0 {
		t.Fatalf("Stats after rejected lookups = %+v, want only the new pending challenge", stats)
	}
}

func TestApproveRejectsWrongProofAndAllowsRetry(t *testing.T) {
	s := newIssuer(t, 10)
	c := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	if _, err := s.Approve(c.ChallengeID, "digest-other", 101); !errors.Is(err, impl.ErrProofRejected) {
		t.Fatalf("Approve with a wrong proof error = %v, want ErrProofRejected", err)
	}
	after, ok := s.ChallengeOf(c.ChallengeID)
	if !ok || after.State != impl.ChallengePending {
		t.Fatalf("challenge after a rejected proof = %+v/%v, want it pending", after, ok)
	}
	stats := s.Stats()
	if stats.Approved != 0 || stats.Grants != 0 {
		t.Fatalf("Stats after a rejected proof = %+v, want no approved challenge and no grant", stats)
	}
	g := mustApprove(t, s, c.ChallengeID, "digest-alpha", 102)
	if g.GrantID == "" {
		t.Fatal("Approve returned an empty grant number")
	}
	if g.Operation != "op-alpha" || g.SessionID != "sess-1" || g.User != "user-1" {
		t.Fatalf("grant = %+v, want it bound to sess-1/user-1/op-alpha", g)
	}
	storedChallenge, ok := s.ChallengeOf(c.ChallengeID)
	if !ok || storedChallenge.State != impl.ChallengeApproved {
		t.Fatalf("challenge after approval = %+v/%v, want it approved", storedChallenge, ok)
	}
}

func TestApproveIssuesGrantBoundToOperationAndWindow(t *testing.T) {
	s := newIssuer(t, 12)
	c := mustChallenge(t, s, "sess-2", "user-2", "op-rotate", "digest-rotate", 200)
	g := mustApprove(t, s, c.ChallengeID, "digest-rotate", 203)
	if g.ChallengeID != c.ChallengeID {
		t.Fatalf("grant challenge = %q, want %q", g.ChallengeID, c.ChallengeID)
	}
	if g.Operation != "op-rotate" || g.SessionID != "sess-2" || g.User != "user-2" {
		t.Fatalf("grant = %+v, want it bound to sess-2/user-2/op-rotate", g)
	}
	if g.IssuedTick != 203 {
		t.Fatalf("grant issued tick = %d, want 203", g.IssuedTick)
	}
	if g.ExpiresTick != 215 {
		t.Fatalf("grant expiry tick = %d, want 215", g.ExpiresTick)
	}
	if g.Consumer != "" || g.ConsumedTick != 0 {
		t.Fatalf("fresh grant = %+v, want no registered consumer and no settlement tick", g)
	}
	if g.State != impl.GrantIssued {
		t.Fatalf("grant state = %q, want %q", g.State, impl.GrantIssued)
	}
	stored, ok := s.GrantOf(g.GrantID)
	if !ok || stored.GrantID != g.GrantID || stored.ExpiresTick != 215 || stored.State != impl.GrantIssued {
		t.Fatalf("GrantOf(%q) = %+v/%v, want the issued grant", g.GrantID, stored, ok)
	}
	if _, err := s.ConsumedBy(g.GrantID); !errors.Is(err, impl.ErrGrantPending) {
		t.Fatalf("ConsumedBy on a fresh grant error = %v, want ErrGrantPending", err)
	}
	stats := s.Stats()
	if stats.Challenges != 1 || stats.Pending != 0 || stats.Approved != 1 || stats.Grants != 1 || stats.Issued != 1 {
		t.Fatalf("Stats after approval = %+v, want one approved challenge and one issued grant", stats)
	}
}

func TestRepeatedApproveKeepsFirstGrant(t *testing.T) {
	s := newIssuer(t, 10)
	c := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	first := mustApprove(t, s, c.ChallengeID, "digest-alpha", 101)
	if _, err := s.Approve(c.ChallengeID, "digest-alpha", 102); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("second Approve error = %v, want ErrChallengeNotFound", err)
	}
	stored, ok := s.GrantOf(first.GrantID)
	if !ok || stored.State != impl.GrantIssued || stored.ExpiresTick != first.ExpiresTick || stored.Operation != "op-alpha" {
		t.Fatalf("grant after a repeated approval = %+v/%v, want the first issued grant unchanged", stored, ok)
	}
	stats := s.Stats()
	if stats.Grants != 1 || stats.Issued != 1 || stats.Approved != 1 {
		t.Fatalf("Stats after a repeated approval = %+v, want exactly one granted and issued credential", stats)
	}
}

func TestConsumeRejectsWrongOperation(t *testing.T) {
	s := newIssuer(t, 10)
	c := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g := mustApprove(t, s, c.ChallengeID, "digest-alpha", 101)
	if err := s.Consume(g.GrantID, "op-beta", "runner-a", 105); !errors.Is(err, impl.ErrOperationMismatch) {
		t.Fatalf("Consume with a different operation error = %v, want ErrOperationMismatch", err)
	}
	stored, ok := s.GrantOf(g.GrantID)
	if !ok || stored.State != impl.GrantIssued || stored.Consumer != "" {
		t.Fatalf("grant after an operation mismatch = %+v/%v, want it still issued and unclaimed", stored, ok)
	}
	if _, err := s.ConsumedBy(g.GrantID); !errors.Is(err, impl.ErrGrantPending) {
		t.Fatalf("ConsumedBy after an operation mismatch error = %v, want ErrGrantPending", err)
	}
	mustConsume(t, s, g.GrantID, "op-alpha", "runner-a", 106)
	if who, err := s.ConsumedBy(g.GrantID); err != nil || who != "runner-a" {
		t.Fatalf("ConsumedBy after a valid consume = %q/%v, want runner-a", who, err)
	}
}

func TestConsumeRejectsOtherConsumer(t *testing.T) {
	s := newIssuer(t, 10)
	c := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g := mustApprove(t, s, c.ChallengeID, "digest-alpha", 101)
	mustConsume(t, s, g.GrantID, "op-alpha", "runner-a", 105)
	if err := s.Consume(g.GrantID, "op-alpha", "runner-b", 106); !errors.Is(err, impl.ErrConsumerMismatch) {
		t.Fatalf("Consume by a second consumer error = %v, want ErrConsumerMismatch", err)
	}
	if who, err := s.ConsumedBy(g.GrantID); err != nil || who != "runner-a" {
		t.Fatalf("ConsumedBy after a rejected second consumer = %q/%v, want runner-a, not runner-b", who, err)
	}
	mark, err := s.ConsumeMarkOf(g.GrantID)
	if err != nil || mark.Consumer != "runner-a" || mark.Tick != 105 {
		t.Fatalf("ConsumeMarkOf = %+v/%v, want runner-a at tick 105", mark, err)
	}
	stats := s.Stats()
	if stats.Consumed != 1 || stats.Issued != 0 {
		t.Fatalf("Stats after a rejected second consumer = %+v, want exactly one consumed credential", stats)
	}
}

func TestConsumeRepeatedBySameConsumerIsConsumed(t *testing.T) {
	s := newIssuer(t, 10)
	c := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g := mustApprove(t, s, c.ChallengeID, "digest-alpha", 101)
	mustConsume(t, s, g.GrantID, "op-alpha", "runner-a", 105)
	for _, tick := range []int64{106, 109} {
		if err := s.Consume(g.GrantID, "op-alpha", "runner-a", tick); !errors.Is(err, impl.ErrGrantConsumed) {
			t.Fatalf("repeated Consume at tick %d error = %v, want ErrGrantConsumed", tick, err)
		}
	}
	stored, ok := s.GrantOf(g.GrantID)
	if !ok || stored.State != impl.GrantConsumed || stored.Consumer != "runner-a" || stored.ConsumedTick != 105 {
		t.Fatalf("grant after repeated submissions = %+v/%v, want the settlement kept at tick 105", stored, ok)
	}
}

func TestConsumeAfterDeadlineIsExpired(t *testing.T) {
	s := newIssuer(t, 10)
	c := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g := mustApprove(t, s, c.ChallengeID, "digest-alpha", 100)
	if err := s.Consume(g.GrantID, "op-alpha", "runner-a", 111); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume after the deadline error = %v, want ErrGrantExpired", err)
	}
	stored, ok := s.GrantOf(g.GrantID)
	if !ok || stored.State != impl.GrantExpired || stored.Consumer != "" {
		t.Fatalf("grant after an overdue Consume = %+v/%v, want it expired and unclaimed", stored, ok)
	}
	if _, err := s.ConsumedBy(g.GrantID); !errors.Is(err, impl.ErrGrantPending) {
		t.Fatalf("ConsumedBy on an expired grant error = %v, want ErrGrantPending", err)
	}
	if err := s.Consume(g.GrantID, "op-alpha", "runner-a", 112); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("repeated Consume on an expired grant error = %v, want ErrGrantExpired", err)
	}
	stats := s.Stats()
	if stats.Expired != 1 || stats.Consumed != 0 {
		t.Fatalf("Stats after an expired Consume = %+v, want one expired credential", stats)
	}
}

func TestExpireMarksOnlyOverdueGrants(t *testing.T) {
	s := newIssuer(t, 10)
	c1 := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g1 := mustApprove(t, s, c1.ChallengeID, "digest-alpha", 100)
	c2 := mustChallenge(t, s, "sess-1", "user-1", "op-beta", "digest-beta", 105)
	g2 := mustApprove(t, s, c2.ChallengeID, "digest-beta", 105)

	s.Expire(111)
	first, ok := s.GrantOf(g1.GrantID)
	if !ok || first.State != impl.GrantExpired {
		t.Fatalf("first grant after Expire(111) = %+v/%v, want expired", first, ok)
	}
	second, ok := s.GrantOf(g2.GrantID)
	if !ok || second.State != impl.GrantIssued {
		t.Fatalf("second grant after Expire(111) = %+v/%v, want still issued", second, ok)
	}
	if err := s.Cancel(g1.GrantID, 111); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Cancel of an expired grant error = %v, want ErrGrantExpired", err)
	}
	if err := s.Consume(g1.GrantID, "op-alpha", "runner-a", 111); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume of an expired grant error = %v, want ErrGrantExpired", err)
	}
	mustConsume(t, s, g2.GrantID, "op-beta", "runner-b", 111)
	stats := s.Stats()
	if stats.Expired != 1 || stats.Consumed != 1 || stats.Issued != 0 {
		t.Fatalf("Stats after Expire and Consume = %+v, want one expired and one consumed", stats)
	}
}

func TestCancelVoidsGrantAndConsumedCancelIsRejected(t *testing.T) {
	s := newIssuer(t, 10)
	c1 := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g1 := mustApprove(t, s, c1.ChallengeID, "digest-alpha", 100)
	if err := s.Cancel(g1.GrantID, 105); err != nil {
		t.Fatalf("Cancel of an issued grant failed: %v", err)
	}
	cancelled, ok := s.GrantOf(g1.GrantID)
	if !ok || cancelled.State != impl.GrantCancelled {
		t.Fatalf("grant after Cancel = %+v/%v, want cancelled", cancelled, ok)
	}
	if err := s.Consume(g1.GrantID, "op-alpha", "runner-a", 106); err == nil {
		t.Fatal("Consume of a cancelled grant succeeded, want a rejection")
	}
	if stored, ok := s.GrantOf(g1.GrantID); !ok || stored.State != impl.GrantCancelled {
		t.Fatalf("cancelled grant was revived to %+v/%v", stored, ok)
	}
	if _, err := s.ConsumedBy(g1.GrantID); !errors.Is(err, impl.ErrGrantPending) {
		t.Fatalf("ConsumedBy on a cancelled grant error = %v, want ErrGrantPending", err)
	}

	c2 := mustChallenge(t, s, "sess-1", "user-1", "op-beta", "digest-beta", 100)
	g2 := mustApprove(t, s, c2.ChallengeID, "digest-beta", 100)
	mustConsume(t, s, g2.GrantID, "op-beta", "runner-b", 107)
	if err := s.Cancel(g2.GrantID, 108); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("Cancel of a consumed grant error = %v, want ErrGrantConsumed", err)
	}
	if who, err := s.ConsumedBy(g2.GrantID); err != nil || who != "runner-b" {
		t.Fatalf("ConsumedBy after a rejected Cancel = %q/%v, want runner-b", who, err)
	}
	stats := s.Stats()
	if stats.Cancelled != 1 || stats.Consumed != 1 {
		t.Fatalf("Stats after cancels = %+v, want one cancelled and one consumed", stats)
	}
}

func TestConsumeDoesNotAuthorizeSessionSiblings(t *testing.T) {
	s := newIssuer(t, 10)
	c1 := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g1 := mustApprove(t, s, c1.ChallengeID, "digest-alpha", 100)
	c2 := mustChallenge(t, s, "sess-1", "user-1", "op-beta", "digest-beta", 100)
	g2 := mustApprove(t, s, c2.ChallengeID, "digest-beta", 100)

	mustConsume(t, s, g1.GrantID, "op-alpha", "runner-a", 105)
	if _, err := s.ConsumedBy(g2.GrantID); !errors.Is(err, impl.ErrGrantPending) {
		t.Fatalf("sibling grant after the first consume error = %v, want ErrGrantPending", err)
	}
	if err := s.Consume(g1.GrantID, "op-beta", "runner-a", 106); !errors.Is(err, impl.ErrOperationMismatch) {
		t.Fatalf("consumed grant driving a sibling operation error = %v, want ErrOperationMismatch", err)
	}
	if err := s.Consume(g2.GrantID, "op-alpha", "runner-a", 106); !errors.Is(err, impl.ErrOperationMismatch) {
		t.Fatalf("sibling grant driving the first operation error = %v, want ErrOperationMismatch", err)
	}
	mustConsume(t, s, g2.GrantID, "op-beta", "runner-b", 107)
	if who, err := s.ConsumedBy(g2.GrantID); err != nil || who != "runner-b" {
		t.Fatalf("sibling grant consumer = %q/%v, want runner-b", who, err)
	}
}

func TestConsumeIsAtomicForObservers(t *testing.T) {
	s := newIssuer(t, 10)
	c1 := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g1 := mustApprove(t, s, c1.ChallengeID, "digest-alpha", 100)
	c2 := mustChallenge(t, s, "sess-2", "user-2", "op-beta", "digest-beta", 100)
	g2 := mustApprove(t, s, c2.ChallengeID, "digest-beta", 100)

	type observation struct {
		grantID  string
		state    string
		consumer string
		found    bool
	}
	const readers = 6
	const loops = 120
	start := make(chan struct{})
	out := make(chan observation, readers*loops*2)
	var readersWG sync.WaitGroup
	for i := 0; i < readers; i++ {
		readersWG.Add(1)
		go func() {
			defer readersWG.Done()
			<-start
			for j := 0; j < loops; j++ {
				first, ok := s.GrantOf(g1.GrantID)
				out <- observation{grantID: g1.GrantID, state: first.State, consumer: first.Consumer, found: ok}
				second, ok := s.GrantOf(g2.GrantID)
				out <- observation{grantID: g2.GrantID, state: second.State, consumer: second.Consumer, found: ok}
				runtime.Gosched()
			}
		}()
	}
	var writersWG sync.WaitGroup
	writersWG.Add(2)
	go func() {
		defer writersWG.Done()
		<-start
		if err := s.Consume(g1.GrantID, "op-alpha", "runner-a", 105); err != nil {
			t.Errorf("Consume(g1) failed: %v", err)
		}
	}()
	go func() {
		defer writersWG.Done()
		<-start
		if err := s.Consume(g2.GrantID, "op-beta", "runner-b", 105); err != nil {
			t.Errorf("Consume(g2) failed: %v", err)
		}
	}()
	close(start)
	writersWG.Wait()
	readersWG.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if !obs.found {
			t.Fatalf("GrantOf(%q) lost the grant during concurrent reads", obs.grantID)
		}
		switch obs.state {
		case impl.GrantIssued:
			if obs.consumer != "" {
				t.Fatalf("observed an issued grant %q that already carries consumer %q", obs.grantID, obs.consumer)
			}
		case impl.GrantConsumed:
			if obs.consumer == "" {
				t.Fatalf("observed a consumed grant %q without a registered consumer", obs.grantID)
			}
		default:
			t.Fatalf("observed grant %q in unexpected state %q", obs.grantID, obs.state)
		}
	}
	if seen != readers*loops*2 {
		t.Fatalf("observed %d grants, want %d", seen, readers*loops*2)
	}
	if who, err := s.ConsumedBy(g1.GrantID); err != nil || who != "runner-a" {
		t.Fatalf("ConsumedBy(g1) = %q/%v, want runner-a", who, err)
	}
	if who, err := s.ConsumedBy(g2.GrantID); err != nil || who != "runner-b" {
		t.Fatalf("ConsumedBy(g2) = %q/%v, want runner-b", who, err)
	}
	if stats := s.Stats(); stats.Consumed != 2 {
		t.Fatalf("Stats after concurrent settlements = %+v, want two consumed grants", stats)
	}
}

func TestSnapshotRestoreKeepsConsumeMarks(t *testing.T) {
	s := newIssuer(t, 10)
	c1 := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g1 := mustApprove(t, s, c1.ChallengeID, "digest-alpha", 100)
	c2 := mustChallenge(t, s, "sess-1", "user-1", "op-beta", "digest-beta", 101)
	g2 := mustApprove(t, s, c2.ChallengeID, "digest-beta", 101)
	mustConsume(t, s, g1.GrantID, "op-alpha", "runner-a", 105)

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := s.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if who, err := s.ConsumedBy(g1.GrantID); err != nil || who != "runner-a" {
		t.Fatalf("ConsumedBy after a rejected Restore = %q/%v, want runner-a", who, err)
	}

	restored := newIssuer(t, 1000)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if who, err := restored.ConsumedBy(g1.GrantID); err != nil || who != "runner-a" {
		t.Fatalf("restored ConsumedBy = %q/%v, want runner-a", who, err)
	}
	mark, err := restored.ConsumeMarkOf(g1.GrantID)
	if err != nil || mark.Consumer != "runner-a" || mark.Tick != 105 {
		t.Fatalf("restored ConsumeMarkOf = %+v/%v, want runner-a at tick 105", mark, err)
	}
	if err := restored.Consume(g1.GrantID, "op-alpha", "runner-a", 113); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("restored Consume of the consumed grant error = %v, want ErrGrantConsumed", err)
	}
	if err := restored.Consume(g2.GrantID, "op-beta", "runner-b", 112); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("restored Consume of the idle grant error = %v, want ErrGrantExpired at the original tick", err)
	}
	if stored, ok := restored.GrantOf(g2.GrantID); !ok || stored.State != impl.GrantExpired {
		t.Fatalf("restored idle grant after an overdue Consume = %+v/%v, want expired", stored, ok)
	}
}

func TestStatsReflectGrantStates(t *testing.T) {
	s := newIssuer(t, 10)
	c1 := mustChallenge(t, s, "sess-1", "user-1", "op-alpha", "digest-alpha", 100)
	g1 := mustApprove(t, s, c1.ChallengeID, "digest-alpha", 100)
	mustConsume(t, s, g1.GrantID, "op-alpha", "runner-a", 105)

	c2 := mustChallenge(t, s, "sess-1", "user-1", "op-beta", "digest-beta", 100)
	g2 := mustApprove(t, s, c2.ChallengeID, "digest-beta", 100)
	if err := s.Cancel(g2.GrantID, 106); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}

	c3 := mustChallenge(t, s, "sess-1", "user-1", "op-gamma", "digest-gamma", 100)
	g3 := mustApprove(t, s, c3.ChallengeID, "digest-gamma", 100)
	mustChallenge(t, s, "sess-1", "user-1", "op-delta", "digest-delta", 100)

	stats := s.Stats()
	if stats.Challenges != 4 || stats.Pending != 1 || stats.Approved != 3 {
		t.Fatalf("challenge stats = %+v, want four challenges with one pending and three approved", stats)
	}
	if stats.Grants != 3 || stats.Issued != 1 || stats.Consuming != 0 || stats.Consumed != 1 || stats.Cancelled != 1 || stats.Expired != 0 {
		t.Fatalf("grant stats = %+v, want one issued, one consumed and one cancelled", stats)
	}

	s.Expire(111)
	stats = s.Stats()
	if stats.Expired != 1 || stats.Issued != 0 || stats.Consumed != 1 || stats.Cancelled != 1 {
		t.Fatalf("grant stats after Expire = %+v, want the idle grant expired", stats)
	}
	if stored, ok := s.GrantOf(g3.GrantID); !ok || stored.State != impl.GrantExpired {
		t.Fatalf("idle grant after Expire = %+v/%v, want expired", stored, ok)
	}
}
