package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-02"
)

func newReaper(t *testing.T, maxPerBinding int) *impl.DerivedCredentialReaper {
	t.Helper()
	r := impl.NewDerivedCredentialReaper(maxPerBinding)
	if r == nil {
		t.Fatal("NewDerivedCredentialReaper returned nil")
	}
	return r
}

func mustOpen(t *testing.T, r *impl.DerivedCredentialReaper, sessionID, user, deviceKey string, tick int64) {
	t.Helper()
	if err := r.Open(sessionID, user, deviceKey, tick); err != nil {
		t.Fatalf("Open(%q, %q, %q, %d) failed: %v", sessionID, user, deviceKey, tick, err)
	}
}

func mustDerive(t *testing.T, r *impl.DerivedCredentialReaper, sessionID, deviceKey, purpose string, tick int64) impl.Credential {
	t.Helper()
	cred, err := r.Derive(sessionID, deviceKey, purpose, tick)
	if err != nil {
		t.Fatalf("Derive(%q, %q, %q, %d) failed: %v", sessionID, deviceKey, purpose, tick, err)
	}
	return cred
}

func mustBegin(t *testing.T, r *impl.DerivedCredentialReaper, sessionID, fromKey, toKey string, tick int64) impl.Slip {
	t.Helper()
	slip, err := r.Begin(sessionID, fromKey, toKey, tick)
	if err != nil {
		t.Fatalf("Begin(%q, %q, %q, %d) failed: %v", sessionID, fromKey, toKey, tick, err)
	}
	return slip
}

func mustConfirm(t *testing.T, r *impl.DerivedCredentialReaper, slipID, proof string, tick int64) impl.Attachment {
	t.Helper()
	att, err := r.Confirm(slipID, proof, tick)
	if err != nil {
		t.Fatalf("Confirm(%q, %q, %d) failed: %v", slipID, proof, tick, err)
	}
	return att
}

func TestOpenRegistersOneBindingPerDeviceKey(t *testing.T) {
	r := newReaper(t, 3)
	if err := r.Open("sess-1", "user-1", "dev-a", 10); err != nil {
		t.Fatalf("first Open failed: %v", err)
	}
	if err := r.Open("sess-1", "user-1", "dev-a", 11); err != nil {
		t.Fatalf("repeated Open of the same device key failed: %v", err)
	}

	cred := mustDerive(t, r, "sess-1", "dev-a", "session-sync", 12)
	if cred.DeviceKey != "dev-a" || cred.Generation != 1 {
		t.Fatalf("credential = %+v, want the dev-a binding at generation 1", cred)
	}

	if err := r.Open("sess-2", "user-2", "dev-c", 13); err != nil {
		t.Fatalf("Open of a second session failed: %v", err)
	}

	stats := r.Stats()
	if stats.Sessions != 2 || stats.Bindings != 2 || stats.Active != 2 || stats.Released != 0 {
		t.Fatalf("Stats = %+v, want two sessions with two active bindings", stats)
	}
}

func TestUnknownSessionIsRejected(t *testing.T) {
	r := newReaper(t, 2)

	if _, err := r.Derive("missing", "dev-a", "session-sync", 10); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("Derive on an unknown session error = %v, want ErrSessionNotFound", err)
	}
	if _, err := r.Begin("missing", "dev-a", "dev-b", 10); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("Begin on an unknown session error = %v, want ErrSessionNotFound", err)
	}
	if err := r.Authorize("missing", "dev-a", "cred-1", 10); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("Authorize on an unknown session error = %v, want ErrSessionNotFound", err)
	}
	if _, err := r.CredentialsOf("missing", "dev-a"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("CredentialsOf on an unknown session error = %v, want ErrSessionNotFound", err)
	}
	if stats := r.Stats(); stats.Sessions != 0 || stats.Derived != 0 {
		t.Fatalf("Stats after rejected requests = %+v, want an empty reaper", stats)
	}
}

func TestDeriveRecordsOwningBinding(t *testing.T) {
	r := newReaper(t, 3)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)

	cred, err := r.Derive("sess-1", "dev-a", "session-sync", 20)
	if err != nil {
		t.Fatalf("Derive failed: %v", err)
	}
	if cred.CredentialID == "" {
		t.Fatal("Derive returned an empty credential number")
	}
	if cred.SessionID != "sess-1" || cred.DeviceKey != "dev-a" || cred.Purpose != "session-sync" {
		t.Fatalf("credential = %+v, want sess-1/dev-a/session-sync", cred)
	}
	if cred.Generation != 1 || cred.DerivedAt != 20 {
		t.Fatalf("credential = %+v, want generation 1 derived at tick 20", cred)
	}
	if cred.State != impl.CredentialActive {
		t.Fatalf("credential state = %q, want %q", cred.State, impl.CredentialActive)
	}

	if err := r.Authorize("sess-1", "dev-a", cred.CredentialID, 25); err != nil {
		t.Fatalf("Authorize on the owning device failed: %v", err)
	}
	if err := r.Authorize("sess-1", "dev-b", cred.CredentialID, 25); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Authorize with a foreign device key error = %v, want ErrDeviceMismatch", err)
	}

	list, err := r.CredentialsOf("sess-1", "dev-a")
	if err != nil {
		t.Fatalf("CredentialsOf failed: %v", err)
	}
	if len(list) != 1 || list[0].CredentialID != cred.CredentialID || list[0].State != impl.CredentialActive {
		t.Fatalf("CredentialsOf = %+v, want the one active credential %q", list, cred.CredentialID)
	}
	if stats := r.Stats(); stats.Derived != 1 || stats.Credentials != 1 || stats.Revoked != 0 {
		t.Fatalf("Stats = %+v, want one live credential", stats)
	}
}

func TestDeriveRejectsUnboundDeviceKey(t *testing.T) {
	r := newReaper(t, 2)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)

	if _, err := r.Derive("sess-1", "dev-b", "session-sync", 11); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Derive from an unbound device key error = %v, want ErrDeviceMismatch", err)
	}
	if _, err := r.CredentialsOf("sess-1", "dev-b"); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("CredentialsOf on an unbound device key error = %v, want ErrDeviceMismatch", err)
	}
	if stats := r.Stats(); stats.Derived != 0 || stats.Credentials != 0 {
		t.Fatalf("Stats after rejected derives = %+v, want no credentials", stats)
	}
	list, err := r.CredentialsOf("sess-1", "dev-a")
	if err != nil {
		t.Fatalf("CredentialsOf on the bound device failed: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("bound device holds %d credentials, want none", len(list))
	}
}

func TestDeriveLimitPerBinding(t *testing.T) {
	r := newReaper(t, 2)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)

	first := mustDerive(t, r, "sess-1", "dev-a", "session-sync", 11)
	second := mustDerive(t, r, "sess-1", "dev-a", "audit", 12)

	if _, err := r.Derive("sess-1", "dev-a", "telemetry", 13); !errors.Is(err, impl.ErrDeriveLimit) {
		t.Fatalf("Derive past the binding budget error = %v, want ErrDeriveLimit", err)
	}

	list, err := r.CredentialsOf("sess-1", "dev-a")
	if err != nil {
		t.Fatalf("CredentialsOf failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("CredentialsOf returned %d credentials, want 2", len(list))
	}
	for i, want := range []string{first.CredentialID, second.CredentialID} {
		if list[i].CredentialID != want || list[i].State != impl.CredentialActive {
			t.Fatalf("credential %d = %+v, want the active credential %q", i, list[i], want)
		}
	}
	if err := r.Authorize("sess-1", "dev-a", first.CredentialID, 14); err != nil {
		t.Fatalf("a credential existing before the rejected derive no longer authorizes: %v", err)
	}
	if stats := r.Stats(); stats.Derived != 2 || stats.Credentials != 2 {
		t.Fatalf("Stats = %+v, want exactly two credentials", stats)
	}
}

func TestBeginOpensSinglePendingSlip(t *testing.T) {
	r := newReaper(t, 3)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)

	slip, err := r.Begin("sess-1", "dev-a", "dev-b", 100)
	if err != nil {
		t.Fatalf("Begin failed: %v", err)
	}
	if slip.SlipID == "" {
		t.Fatal("Begin returned an empty slip number")
	}
	if slip.SessionID != "sess-1" || slip.FromKey != "dev-a" || slip.ToKey != "dev-b" {
		t.Fatalf("slip = %+v, want sess-1/dev-a -> dev-b", slip)
	}
	if slip.OpenedAt != 100 || slip.Deadline <= slip.OpenedAt {
		t.Fatalf("slip = %+v, want a deadline after the opening tick", slip)
	}
	if slip.State != impl.SlipPending {
		t.Fatalf("slip state = %q, want %q", slip.State, impl.SlipPending)
	}

	again := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 105)
	if again.SlipID != slip.SlipID {
		t.Fatalf("repeated Begin slip = %q, want the pending slip %q", again.SlipID, slip.SlipID)
	}
	if again.OpenedAt != slip.OpenedAt || again.Deadline != slip.Deadline || again.State != impl.SlipPending {
		t.Fatalf("repeated Begin slip = %+v, want the unchanged pending slip", again)
	}
	stats := r.Stats()
	if stats.Slips != 1 || stats.Pending != 1 || stats.Confirmed != 0 {
		t.Fatalf("Stats after repeated Begin = %+v, want exactly one pending slip", stats)
	}
}

func TestBeginRequiresActiveSourceBinding(t *testing.T) {
	r := newReaper(t, 4)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)

	if _, err := r.Begin("sess-1", "dev-z", "dev-b", 11); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Begin from an unbound device key error = %v, want ErrDeviceMismatch", err)
	}

	slip := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 20)
	mustConfirm(t, r, slip.SlipID, "dev-b", 30)

	if _, err := r.Begin("sess-1", "dev-a", "dev-c", 40); !errors.Is(err, impl.ErrBindingReleased) {
		t.Fatalf("Begin from a released device key error = %v, want ErrBindingReleased", err)
	}
	if stats := r.Stats(); stats.Slips != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after the rejected Begin = %+v, want one concluded slip", stats)
	}
}

func TestConfirmSwitchesBindingAndRevokesSourceCredentials(t *testing.T) {
	r := newReaper(t, 4)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)
	sync := mustDerive(t, r, "sess-1", "dev-a", "session-sync", 20)
	audit := mustDerive(t, r, "sess-1", "dev-a", "audit", 21)
	slip := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 30)

	att, err := r.Confirm(slip.SlipID, "dev-b", 40)
	if err != nil {
		t.Fatalf("Confirm failed: %v", err)
	}
	if att.SessionID != "sess-1" || att.User != "user-1" || att.DeviceKey != "dev-b" {
		t.Fatalf("confirmed attachment = %+v, want sess-1/user-1/dev-b", att)
	}
	if att.State != impl.BindingActive || att.Generation != 1 || att.Since != 40 {
		t.Fatalf("confirmed attachment = %+v, want an active dev-b binding at generation 1 since tick 40", att)
	}

	for _, cred := range []impl.Credential{sync, audit} {
		if err := r.Authorize("sess-1", "dev-a", cred.CredentialID, 45); !errors.Is(err, impl.ErrCredentialRevoked) {
			t.Fatalf("Authorize on the replaced credential %q error = %v, want ErrCredentialRevoked", cred.CredentialID, err)
		}
	}
	if err := r.Authorize("sess-1", "dev-b", sync.CredentialID, 45); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Authorize of a source credential on the target device error = %v, want ErrDeviceMismatch", err)
	}

	list, err := r.CredentialsOf("sess-1", "dev-a")
	if err != nil {
		t.Fatalf("CredentialsOf on the released binding failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("released binding holds %d credentials, want 2", len(list))
	}
	for _, cred := range list {
		if cred.State != impl.CredentialRevoked || cred.RevokedAt != 40 {
			t.Fatalf("released binding credential = %+v, want revoked at tick 40", cred)
		}
	}

	stats := r.Stats()
	if stats.Active != 1 || stats.Released != 1 || stats.Revoked != 2 || stats.Derived != 2 {
		t.Fatalf("Stats = %+v, want one active and one released binding with two revoked credentials", stats)
	}
	if stats.Confirmed != 1 || stats.Pending != 0 {
		t.Fatalf("Stats = %+v, want one confirmed slip and no pending slip", stats)
	}
}

func TestConfirmRejectsWrongTargetProof(t *testing.T) {
	r := newReaper(t, 3)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)
	cred := mustDerive(t, r, "sess-1", "dev-a", "session-sync", 20)
	slip := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 20)

	if _, err := r.Confirm(slip.SlipID, "dev-zzz", 24); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Confirm with a wrong proof error = %v, want ErrDeviceMismatch", err)
	}
	if err := r.Authorize("sess-1", "dev-a", cred.CredentialID, 25); err != nil {
		t.Fatalf("source credential rejected after a refused confirmation: %v", err)
	}
	if again := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 26); again.SlipID != slip.SlipID {
		t.Fatalf("slip changed from %q to %q after a refused confirmation", slip.SlipID, again.SlipID)
	}
	if stats := r.Stats(); stats.Revoked != 0 || stats.Released != 0 || stats.Confirmed != 0 {
		t.Fatalf("Stats after refused confirmation = %+v, want an untouched binding", stats)
	}

	att := mustConfirm(t, r, slip.SlipID, "dev-b", 40)
	if att.DeviceKey != "dev-b" || att.State != impl.BindingActive {
		t.Fatalf("confirmed attachment = %+v, want an active dev-b binding", att)
	}
	if stats := r.Stats(); stats.Revoked != 1 || stats.Released != 1 || stats.Confirmed != 1 {
		t.Fatalf("Stats after confirmation = %+v, want one revoked credential and one released binding", stats)
	}
}

func TestConcurrentConfirmSwitchesOnce(t *testing.T) {
	r := newReaper(t, 4)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)
	mustDerive(t, r, "sess-1", "dev-a", "session-sync", 20)
	mustDerive(t, r, "sess-1", "dev-a", "audit", 21)
	slip := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 30)

	const callers = 8
	start := make(chan struct{})
	results := make([]impl.Attachment, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			<-start
			results[slot], errs[slot] = r.Confirm(slip.SlipID, "dev-b", 40)
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Confirm %d failed: %v", i, errs[i])
		}
		att := results[i]
		if att.DeviceKey != "dev-b" || att.State != impl.BindingActive || att.Generation != 1 {
			t.Fatalf("concurrent Confirm %d attachment = %+v, want the active dev-b binding", i, att)
		}
	}
	stats := r.Stats()
	if stats.Confirmed != 1 || stats.Revoked != 2 || stats.Released != 1 || stats.Active != 1 {
		t.Fatalf("Stats after concurrent confirms = %+v, want one switch and two revoked credentials", stats)
	}
}

func TestDeriveOnReleasedBindingRejected(t *testing.T) {
	r := newReaper(t, 3)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)
	mustDerive(t, r, "sess-1", "dev-a", "session-sync", 20)
	slip := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 30)
	mustConfirm(t, r, slip.SlipID, "dev-b", 40)

	if _, err := r.Derive("sess-1", "dev-a", "read", 50); !errors.Is(err, impl.ErrBindingReleased) {
		t.Fatalf("Derive from the released binding error = %v, want ErrBindingReleased", err)
	}
	cred := mustDerive(t, r, "sess-1", "dev-b", "read", 51)
	if cred.DeviceKey != "dev-b" || cred.State != impl.CredentialActive {
		t.Fatalf("target credential = %+v, want an active dev-b credential", cred)
	}
	stats := r.Stats()
	if stats.Released != 1 || stats.Active != 1 || stats.Derived != 2 {
		t.Fatalf("Stats = %+v, want one released and one active binding with two derivatives", stats)
	}
}

func TestTargetBindingKeepsOwnCredentials(t *testing.T) {
	r := newReaper(t, 5)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)
	mustDerive(t, r, "sess-1", "dev-a", "session-sync", 20)
	mustDerive(t, r, "sess-1", "dev-a", "audit", 21)
	slip := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 30)
	mustConfirm(t, r, slip.SlipID, "dev-b", 40)

	list, err := r.CredentialsOf("sess-1", "dev-b")
	if err != nil {
		t.Fatalf("CredentialsOf on the target binding failed: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("target binding holds %d source credentials, want none", len(list))
	}

	cred := mustDerive(t, r, "sess-1", "dev-b", "telemetry", 50)
	if cred.Generation != 1 || cred.State != impl.CredentialActive {
		t.Fatalf("target credential = %+v, want an active credential of the target generation", cred)
	}
	if err := r.Authorize("sess-1", "dev-b", cred.CredentialID, 55); err != nil {
		t.Fatalf("target credential does not authorize: %v", err)
	}
	list, err = r.CredentialsOf("sess-1", "dev-b")
	if err != nil {
		t.Fatalf("CredentialsOf on the target binding failed: %v", err)
	}
	if len(list) != 1 || list[0].CredentialID != cred.CredentialID {
		t.Fatalf("target binding credentials = %+v, want the single new credential", list)
	}
	if stats := r.Stats(); stats.Derived != 3 || stats.Revoked != 2 {
		t.Fatalf("Stats = %+v, want three derivatives with two revoked", stats)
	}
}

func TestExpiredSlipConfirmLeavesSourceIntact(t *testing.T) {
	r := newReaper(t, 3)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)
	cred := mustDerive(t, r, "sess-1", "dev-a", "session-sync", 90)
	slip := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 100)

	if _, err := r.Confirm(slip.SlipID, "dev-b", 5100); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm long after the window error = %v, want ErrSlipExpired", err)
	}
	if err := r.Authorize("sess-1", "dev-a", cred.CredentialID, 5101); err != nil {
		t.Fatalf("source credential rejected after an expired slip: %v", err)
	}
	if _, err := r.Derive("sess-1", "dev-a", "audit", 5102); err != nil {
		t.Fatalf("source binding rejected a derive after an expired slip: %v", err)
	}
	if stats := r.Stats(); stats.Expired != 1 || stats.Pending != 0 || stats.Confirmed != 0 {
		t.Fatalf("Stats after the expired slip = %+v, want one expired slip and no pending slip", stats)
	}
	if stats := r.Stats(); stats.Released != 0 || stats.Revoked != 0 {
		t.Fatalf("Stats after the expired slip = %+v, want the source binding unchanged", stats)
	}

	next := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 5200)
	if next.SlipID == slip.SlipID {
		t.Fatalf("Begin after an expired slip returned the concluded slip %q", next.SlipID)
	}
	if _, err := r.Confirm(slip.SlipID, "dev-b", 5201); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm on the expired slip error = %v, want ErrSlipExpired", err)
	}
}

func TestExpireIsIdempotentAndUpdatesCounters(t *testing.T) {
	r := newReaper(t, 4)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 5)
	first := mustDerive(t, r, "sess-1", "dev-a", "session-sync", 10)
	second := mustDerive(t, r, "sess-1", "dev-a", "audit", 20)

	r.Expire(200000)
	if stats := r.Stats(); stats.Revoked != 2 || stats.Derived != 2 {
		t.Fatalf("Stats after the first Expire = %+v, want two revoked credentials", stats)
	}
	if err := r.Authorize("sess-1", "dev-a", first.CredentialID, 200001); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("Authorize of an expired credential error = %v, want ErrCredentialRevoked", err)
	}
	r.Expire(200000)
	if stats := r.Stats(); stats.Revoked != 2 {
		t.Fatalf("Stats after a repeated Expire = %+v, want the count to stay at two", stats)
	}
	r.Expire(5)
	if stats := r.Stats(); stats.Revoked != 2 {
		t.Fatalf("Stats after an earlier Expire = %+v, want the count to stay at two", stats)
	}

	list, err := r.CredentialsOf("sess-1", "dev-a")
	if err != nil {
		t.Fatalf("CredentialsOf failed: %v", err)
	}
	for i, want := range []string{first.CredentialID, second.CredentialID} {
		if list[i].CredentialID != want || list[i].State != impl.CredentialRevoked {
			t.Fatalf("credential %d = %+v, want the revoked credential %q", i, list[i], want)
		}
	}

	slip := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 300)
	r.Expire(5300)
	if stats := r.Stats(); stats.Expired != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after reclaiming the slip = %+v, want one expired slip", stats)
	}
	r.Expire(5300)
	if stats := r.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats after a repeated slip reclaim = %+v, want the count to stay at one", stats)
	}
	if _, err := r.Confirm(slip.SlipID, "dev-b", 5301); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm on a reclaimed slip error = %v, want ErrSlipExpired", err)
	}
}

func TestSnapshotRestoreKeepsDerivationAndRevocation(t *testing.T) {
	r := newReaper(t, 5)
	mustOpen(t, r, "sess-1", "user-1", "dev-a", 10)
	first := mustDerive(t, r, "sess-1", "dev-a", "session-sync", 20)
	second := mustDerive(t, r, "sess-1", "dev-a", "audit", 21)
	slip := mustBegin(t, r, "sess-1", "dev-a", "dev-b", 30)
	mustConfirm(t, r, slip.SlipID, "dev-b", 40)
	target := mustDerive(t, r, "sess-1", "dev-b", "telemetry", 50)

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
	if err := r.Authorize("sess-1", "dev-a", first.CredentialID, 60); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("source credential after a refused Restore error = %v, want ErrCredentialRevoked", err)
	}
	if err := r.Authorize("sess-1", "dev-b", target.CredentialID, 60); err != nil {
		t.Fatalf("target credential after a refused Restore was rejected: %v", err)
	}

	restored := newReaper(t, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := restored.Authorize("sess-1", "dev-a", first.CredentialID, 70); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("restored source credential error = %v, want ErrCredentialRevoked", err)
	}
	if err := restored.Authorize("sess-1", "dev-a", second.CredentialID, 70); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("restored second source credential error = %v, want ErrCredentialRevoked", err)
	}
	if err := restored.Authorize("sess-1", "dev-b", target.CredentialID, 70); err != nil {
		t.Fatalf("restored target credential was rejected: %v", err)
	}

	sourceList, err := restored.CredentialsOf("sess-1", "dev-a")
	if err != nil {
		t.Fatalf("CredentialsOf on the released binding failed: %v", err)
	}
	if len(sourceList) != 2 {
		t.Fatalf("restored released binding holds %d credentials, want 2", len(sourceList))
	}
	for _, cred := range sourceList {
		if cred.State != impl.CredentialRevoked {
			t.Fatalf("restored source credential = %+v, want a revoked state", cred)
		}
	}
	targetList, err := restored.CredentialsOf("sess-1", "dev-b")
	if err != nil {
		t.Fatalf("CredentialsOf on the target binding failed: %v", err)
	}
	if len(targetList) != 1 || targetList[0].CredentialID != target.CredentialID || targetList[0].State != impl.CredentialActive {
		t.Fatalf("restored target credentials = %+v, want the single active credential", targetList)
	}
	if _, err := restored.Derive("sess-1", "dev-a", "read", 80); !errors.Is(err, impl.ErrBindingReleased) {
		t.Fatalf("Derive on the restored released binding error = %v, want ErrBindingReleased", err)
	}

	stats := restored.Stats()
	if stats.Sessions != 1 || stats.Bindings != 2 || stats.Active != 1 || stats.Released != 1 {
		t.Fatalf("restored Stats = %+v, want one active and one released binding", stats)
	}
	if stats.Derived != 3 || stats.Credentials != 3 || stats.Revoked != 2 {
		t.Fatalf("restored Stats = %+v, want three derivatives with two revoked", stats)
	}
	if stats.Slips != 1 || stats.Confirmed != 1 || stats.Pending != 0 {
		t.Fatalf("restored Stats = %+v, want one confirmed slip", stats)
	}
}
