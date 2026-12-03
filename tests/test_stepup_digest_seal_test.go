package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-12"
)

func newSeal(grantTicks int) *impl.StepupDigestSeal {
	return impl.NewStepupDigestSeal(grantTicks)
}

func payloadWith(amount, payee, note string) impl.Payload {
	return impl.Payload{Fields: []impl.Field{
		{Key: "amount", Value: amount},
		{Key: "payee", Value: payee},
		{Key: "note", Value: note},
	}}
}

func mustBegin(t *testing.T, s *impl.StepupDigestSeal, sessionID, user, operation string, payload impl.Payload, tick int64) impl.Challenge {
	t.Helper()
	ch, err := s.BeginChallenge(sessionID, user, operation, payload, tick)
	if err != nil {
		t.Fatalf("BeginChallenge(%q, %q, %q, %d) failed: %v", sessionID, user, operation, tick, err)
	}
	return ch
}

func mustApprove(t *testing.T, s *impl.StepupDigestSeal, challengeID, proof string, tick int64) impl.Grant {
	t.Helper()
	g, err := s.Approve(challengeID, proof, tick)
	if err != nil {
		t.Fatalf("Approve(%q, %d) failed: %v", challengeID, tick, err)
	}
	return g
}

func TestBeginChallengeSealsDigest(t *testing.T) {
	s := newSeal(30)
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payloadWith("1280.00", "Acme Ltd", "rent"), 100)
	if ch.ChallengeID == "" {
		t.Fatal("BeginChallenge returned an empty challenge number")
	}
	if ch.SessionID != "sess-1" || ch.User != "user-1" {
		t.Fatalf("challenge identity = %q/%q, want sess-1/user-1", ch.SessionID, ch.User)
	}
	if ch.Operation != "transfer" {
		t.Fatalf("challenge operation = %q, want transfer", ch.Operation)
	}
	if ch.Digest == "" {
		t.Fatal("challenge digest is empty")
	}
	if ch.State != impl.ChallengePending {
		t.Fatalf("challenge state = %q, want %q", ch.State, impl.ChallengePending)
	}
	if ch.Created != 100 {
		t.Fatalf("challenge created tick = %d, want 100", ch.Created)
	}
	if stats := s.Stats(); stats.Challenges != 1 || stats.Approved != 0 || stats.Grants != 0 {
		t.Fatalf("Stats after BeginChallenge = %+v, want one pending challenge and no grant", stats)
	}
}

func TestBeginChallengeRejectsInvalidPayload(t *testing.T) {
	s := newSeal(30)
	cases := []struct {
		name      string
		sessionID string
		operation string
		payload   impl.Payload
	}{
		{"empty payload", "sess-1", "transfer", impl.Payload{}},
		{"missing payee", "sess-1", "transfer", impl.Payload{Fields: []impl.Field{{Key: "amount", Value: "10"}}}},
		{"missing amount", "sess-1", "transfer", impl.Payload{Fields: []impl.Field{{Key: "payee", Value: "Acme Ltd"}}}},
		{"blank amount", "sess-1", "transfer", impl.Payload{Fields: []impl.Field{{Key: "amount", Value: "   "}, {Key: "payee", Value: "Acme Ltd"}}}},
		{"duplicate amount", "sess-1", "transfer", impl.Payload{Fields: []impl.Field{{Key: "amount", Value: "10"}, {Key: "payee", Value: "Acme Ltd"}, {Key: "amount", Value: "99"}}}},
		{"blank session", "", "transfer", payloadWith("10", "Acme Ltd", "")},
		{"blank operation", "sess-1", "   ", payloadWith("10", "Acme Ltd", "")},
	}
	for _, tc := range cases {
		if _, err := s.BeginChallenge(tc.sessionID, "user-1", tc.operation, tc.payload, 10); !errors.Is(err, impl.ErrPayloadInvalid) {
			t.Fatalf("BeginChallenge with %s error = %v, want ErrPayloadInvalid", tc.name, err)
		}
	}
	if stats := s.Stats(); stats.Challenges != 0 {
		t.Fatalf("Stats after rejected payloads = %+v, want no challenge", stats)
	}
}

func TestUnknownChallengeIsNotFound(t *testing.T) {
	s := newSeal(30)
	if _, err := s.PayloadOf("ch-missing"); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("PayloadOf on an unknown challenge error = %v, want ErrChallengeNotFound", err)
	}
	if _, err := s.Approve("ch-missing", "any-proof", 10); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("Approve on an unknown challenge error = %v, want ErrChallengeNotFound", err)
	}
	if err := s.Cancel("gr-missing", 10); !errors.Is(err, impl.ErrChallengeNotFound) {
		t.Fatalf("Cancel on an unknown grant error = %v, want ErrChallengeNotFound", err)
	}
}

func TestApproveRejectsWrongProof(t *testing.T) {
	s := newSeal(30)
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payloadWith("1280", "Acme Ltd", "rent"), 100)
	if _, err := s.Approve(ch.ChallengeID, "forged-proof", 120); !errors.Is(err, impl.ErrProofRejected) {
		t.Fatalf("Approve with a wrong proof error = %v, want ErrProofRejected", err)
	}
	canon, err := s.PayloadOf(ch.ChallengeID)
	if err != nil {
		t.Fatalf("PayloadOf after a rejected proof failed: %v", err)
	}
	if canon.Digest != ch.Digest {
		t.Fatalf("sealed digest after a rejected proof = %q, want the original %q", canon.Digest, ch.Digest)
	}
	if stats := s.Stats(); stats.Approved != 0 || stats.Grants != 0 {
		t.Fatalf("Stats after a rejected proof = %+v, want no approved challenge and no grant", stats)
	}
	g := mustApprove(t, s, ch.ChallengeID, ch.Digest, 121)
	if g.Digest != ch.Digest {
		t.Fatalf("grant digest = %q, want the sealed digest %q", g.Digest, ch.Digest)
	}
}

func TestApproveIssuesBoundGrant(t *testing.T) {
	s := newSeal(20)
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payloadWith("1280", "Acme Ltd", "rent"), 100)
	g := mustApprove(t, s, ch.ChallengeID, ch.Digest, 105)
	if g.GrantID == "" {
		t.Fatal("Approve returned an empty grant number")
	}
	if g.ChallengeID != ch.ChallengeID {
		t.Fatalf("grant challenge = %q, want %q", g.ChallengeID, ch.ChallengeID)
	}
	if g.Operation != "transfer" || g.Digest != ch.Digest {
		t.Fatalf("grant binding = %q/%q, want transfer/%q", g.Operation, g.Digest, ch.Digest)
	}
	if g.State != impl.GrantPending {
		t.Fatalf("grant state = %q, want %q", g.State, impl.GrantPending)
	}
	if g.Issued != 105 || g.Deadline != 125 {
		t.Fatalf("grant window = %d..%d, want 105..125", g.Issued, g.Deadline)
	}
	again := mustApprove(t, s, ch.ChallengeID, ch.Digest, 106)
	if again.GrantID != g.GrantID {
		t.Fatalf("repeated Approve grant = %q, want the existing grant %q", again.GrantID, g.GrantID)
	}
	if stats := s.Stats(); stats.Approved != 1 || stats.Grants != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after Approve = %+v, want one approved challenge and one pending grant", stats)
	}
}

func TestConsumeMatchingPayloadSucceeds(t *testing.T) {
	s := newSeal(30)
	payload := payloadWith("1280", "Acme Ltd", "rent")
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payload, 100)
	g := mustApprove(t, s, ch.ChallengeID, ch.Digest, 105)
	if err := s.Consume(g.GrantID, payload, 110); err != nil {
		t.Fatalf("Consume with the sealed payload failed: %v", err)
	}
	if stats := s.Stats(); stats.Consumed != 1 || stats.Pending != 0 || stats.Voided != 0 {
		t.Fatalf("Stats after Consume = %+v, want one consumed grant", stats)
	}
}

func TestConsumeRejectsChangedAmountOrPayee(t *testing.T) {
	payload := payloadWith("1280", "Acme Ltd", "invoice 7")

	amountSeal := newSeal(30)
	ch := mustBegin(t, amountSeal, "sess-1", "user-1", "transfer", payload, 100)
	g := mustApprove(t, amountSeal, ch.ChallengeID, ch.Digest, 105)
	if err := amountSeal.Consume(g.GrantID, payloadWith("128", "Acme Ltd", "invoice 7"), 110); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("Consume with a changed amount error = %v, want ErrDigestMismatch", err)
	}
	if stats := amountSeal.Stats(); stats.Voided != 1 || stats.Consumed != 0 {
		t.Fatalf("Stats after a changed amount = %+v, want one voided grant", stats)
	}
	canon, err := amountSeal.PayloadOf(ch.ChallengeID)
	if err != nil {
		t.Fatalf("PayloadOf after a changed amount failed: %v", err)
	}
	if canon.Digest != ch.Digest {
		t.Fatalf("sealed digest after a changed amount = %q, want the original %q", canon.Digest, ch.Digest)
	}

	payeeSeal := newSeal(30)
	ch2 := mustBegin(t, payeeSeal, "sess-2", "user-2", "transfer", payload, 100)
	g2 := mustApprove(t, payeeSeal, ch2.ChallengeID, ch2.Digest, 105)
	if err := payeeSeal.Consume(g2.GrantID, payloadWith("1280", "Other Payee", "invoice 7"), 110); !errors.Is(err, impl.ErrDigestMismatch) {
		t.Fatalf("Consume with a changed payee error = %v, want ErrDigestMismatch", err)
	}
}

func TestConsumeAfterDeadlineExpires(t *testing.T) {
	s := newSeal(10)
	payload := payloadWith("1280", "Acme Ltd", "rent")
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payload, 100)
	g := mustApprove(t, s, ch.ChallengeID, ch.Digest, 100)
	if err := s.Consume(g.GrantID, payload, 110); err != nil {
		t.Fatalf("Consume at the last valid tick failed: %v", err)
	}

	ch2 := mustBegin(t, s, "sess-2", "user-2", "transfer", payload, 200)
	g2 := mustApprove(t, s, ch2.ChallengeID, ch2.Digest, 200)
	if err := s.Consume(g2.GrantID, payload, 211); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume past the validity window error = %v, want ErrGrantExpired", err)
	}
	if stats := s.Stats(); stats.Expired != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after an expired Consume = %+v, want one expired grant", stats)
	}
}

func TestSecondConsumeIsRejected(t *testing.T) {
	s := newSeal(30)
	payload := payloadWith("1280", "Acme Ltd", "rent")
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payload, 100)
	g := mustApprove(t, s, ch.ChallengeID, ch.Digest, 105)
	if err := s.Consume(g.GrantID, payload, 110); err != nil {
		t.Fatalf("first Consume failed: %v", err)
	}
	if err := s.Consume(g.GrantID, payload, 111); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("second Consume error = %v, want ErrGrantConsumed", err)
	}
	if stats := s.Stats(); stats.Consumed != 1 {
		t.Fatalf("Stats after a repeated Consume = %+v, want exactly one consumed grant", stats)
	}
}

func TestCancelConcludesGrant(t *testing.T) {
	s := newSeal(30)
	payload := payloadWith("1280", "Acme Ltd", "rent")
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payload, 100)
	g := mustApprove(t, s, ch.ChallengeID, ch.Digest, 105)
	if err := s.Cancel(g.GrantID, 108); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if err := s.Consume(g.GrantID, payload, 109); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("Consume of a cancelled grant error = %v, want ErrGrantConsumed", err)
	}
	if stats := s.Stats(); stats.Cancelled != 1 || stats.Pending != 0 || stats.Consumed != 0 {
		t.Fatalf("Stats after Cancel = %+v, want one cancelled grant", stats)
	}
}

func TestExpireSweepsPendingGrants(t *testing.T) {
	s := newSeal(5)
	payload := payloadWith("1280", "Acme Ltd", "rent")
	ch1 := mustBegin(t, s, "sess-1", "user-1", "transfer", payload, 100)
	g1 := mustApprove(t, s, ch1.ChallengeID, ch1.Digest, 100)
	ch2 := mustBegin(t, s, "sess-2", "user-2", "refund", payload, 200)
	g2 := mustApprove(t, s, ch2.ChallengeID, ch2.Digest, 200)
	if stats := s.Stats(); stats.Pending != 2 {
		t.Fatalf("Stats before Expire = %+v, want two pending grants", stats)
	}
	s.Expire(206)
	if stats := s.Stats(); stats.Expired != 2 || stats.Pending != 0 {
		t.Fatalf("Stats after Expire = %+v, want two expired grants", stats)
	}
	if err := s.Consume(g1.GrantID, payload, 207); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume of the first expired grant error = %v, want ErrGrantExpired", err)
	}
	if err := s.Consume(g2.GrantID, payload, 207); !errors.Is(err, impl.ErrGrantExpired) {
		t.Fatalf("Consume of the second expired grant error = %v, want ErrGrantExpired", err)
	}
}

func TestNumericNotationNormalized(t *testing.T) {
	s := newSeal(30)
	payload := payloadWith("1280", "Acme Ltd", "rent")
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payload, 100)
	g := mustApprove(t, s, ch.ChallengeID, ch.Digest, 105)
	if err := s.Consume(g.GrantID, payloadWith("+1280.00", "Acme Ltd", "rent"), 110); err != nil {
		t.Fatalf("Consume with the same amount in another notation failed: %v", err)
	}

	ch2 := mustBegin(t, s, "sess-2", "user-2", "transfer", payloadWith("0.50", "Acme Ltd", "fee"), 200)
	g2 := mustApprove(t, s, ch2.ChallengeID, ch2.Digest, 205)
	if err := s.Consume(g2.GrantID, payloadWith(" 0.5 ", "Acme Ltd", "fee"), 210); err != nil {
		t.Fatalf("Consume with padded and shortened decimal notation failed: %v", err)
	}
}

func TestPayloadOfReturnsCanonicalView(t *testing.T) {
	s := newSeal(30)
	payload := impl.Payload{Fields: []impl.Field{
		{Key: "payee", Value: " Acme  Ltd "},
		{Key: "note", Value: "rent"},
		{Key: "amount", Value: "1280.00"},
	}}
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payload, 100)
	canon, err := s.PayloadOf(ch.ChallengeID)
	if err != nil {
		t.Fatalf("PayloadOf failed: %v", err)
	}
	if canon.Operation != "transfer" || canon.Digest != ch.Digest {
		t.Fatalf("canonical view = %q/%q, want transfer/%q", canon.Operation, canon.Digest, ch.Digest)
	}
	values := make(map[string]string, len(canon.Fields))
	for _, f := range canon.Fields {
		if _, dup := values[f.Key]; dup {
			t.Fatalf("canonical fields repeat key %q", f.Key)
		}
		values[f.Key] = f.Value
	}
	if len(values) != 3 {
		t.Fatalf("canonical field count = %d, want 3", len(values))
	}
	if values[impl.FieldAmount] != "1280" {
		t.Fatalf("canonical amount = %q, want 1280", values[impl.FieldAmount])
	}
	if values[impl.FieldPayee] != "Acme Ltd" {
		t.Fatalf("canonical payee = %q, want %q", values[impl.FieldPayee], "Acme Ltd")
	}
	if values["note"] != "rent" {
		t.Fatalf("canonical note = %q, want rent", values["note"])
	}
}

func TestSnapshotRestorePreservesStates(t *testing.T) {
	s := newSeal(50)
	payload := payloadWith("1280", "Acme Ltd", "rent")
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payload, 100)
	g := mustApprove(t, s, ch.ChallengeID, ch.Digest, 100)
	if err := s.Consume(g.GrantID, payload, 105); err != nil {
		t.Fatalf("Consume before Snapshot failed: %v", err)
	}
	ch2 := mustBegin(t, s, "sess-2", "user-2", "refund", payload, 110)
	g2 := mustApprove(t, s, ch2.ChallengeID, ch2.Digest, 110)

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
	if err := s.Consume(g.GrantID, payload, 106); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("Consume after a rejected Restore error = %v, want the local state to stay consumed", err)
	}

	restored := newSeal(1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := restored.Consume(g.GrantID, payload, 107); !errors.Is(err, impl.ErrGrantConsumed) {
		t.Fatalf("Consume of the restored consumed grant error = %v, want ErrGrantConsumed", err)
	}
	canon, err := restored.PayloadOf(ch.ChallengeID)
	if err != nil {
		t.Fatalf("PayloadOf after Restore failed: %v", err)
	}
	if canon.Digest != ch.Digest {
		t.Fatalf("restored digest = %q, want the original %q", canon.Digest, ch.Digest)
	}
	if err := restored.Consume(g2.GrantID, payload, 115); err != nil {
		t.Fatalf("Consume of the restored pending grant failed: %v", err)
	}
	if stats := restored.Stats(); stats.Grants != 2 || stats.Consumed != 2 || stats.Pending != 0 {
		t.Fatalf("Stats after Restore = %+v, want two concluded grants", stats)
	}
}

func TestConcurrentConsumeSingleSuccess(t *testing.T) {
	s := newSeal(50)
	payload := payloadWith("1280", "Acme Ltd", "rent")
	ch := mustBegin(t, s, "sess-1", "user-1", "transfer", payload, 100)
	g := mustApprove(t, s, ch.ChallengeID, ch.Digest, 105)

	const workers = 8
	start := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- s.Consume(g.GrantID, payload, 110)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)

	accepted := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrGrantConsumed):
			rejected++
		default:
			t.Fatalf("concurrent Consume returned an unexpected error: %v", err)
		}
	}
	if accepted != 1 || rejected != workers-1 {
		t.Fatalf("concurrent Consume accepted %d and rejected %d, want 1 and %d", accepted, rejected, workers-1)
	}
	if stats := s.Stats(); stats.Consumed != 1 || stats.Grants != 1 {
		t.Fatalf("Stats after concurrent Consume = %+v, want one consumed grant", stats)
	}
}
