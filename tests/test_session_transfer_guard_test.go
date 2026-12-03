package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-01"
)

func newGuard(t *testing.T, maxTransfers, cooldownTicks int) *impl.SessionTransferGuard {
	t.Helper()
	g := impl.NewSessionTransferGuard(maxTransfers, cooldownTicks)
	if g == nil {
		t.Fatal("NewSessionTransferGuard returned nil")
	}
	return g
}

func mustOpen(t *testing.T, g *impl.SessionTransferGuard, sessionID, user, deviceKey string, tick int64) impl.Attachment {
	t.Helper()
	att, err := g.Open(sessionID, user, deviceKey, tick)
	if err != nil {
		t.Fatalf("Open(%q, %q, %q, %d) failed: %v", sessionID, user, deviceKey, tick, err)
	}
	return att
}

func mustBegin(t *testing.T, g *impl.SessionTransferGuard, sessionID, fromKey, toKey string, tick int64) impl.Slip {
	t.Helper()
	slip, err := g.Begin(sessionID, fromKey, toKey, tick)
	if err != nil {
		t.Fatalf("Begin(%q, %q, %q, %d) failed: %v", sessionID, fromKey, toKey, tick, err)
	}
	return slip
}

func mustConfirm(t *testing.T, g *impl.SessionTransferGuard, slipID, proof string, tick int64) impl.Attachment {
	t.Helper()
	att, err := g.Confirm(slipID, proof, tick)
	if err != nil {
		t.Fatalf("Confirm(%q, %q, %d) failed: %v", slipID, proof, tick, err)
	}
	return att
}

func TestOpenBindsOneHostPerSession(t *testing.T) {
	g := newGuard(t, 4, 0)
	first := mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	if first.SessionID != "sess-1" || first.User != "user-1" || first.DeviceKey != "dev-a" {
		t.Fatalf("first attachment = %+v, want sess-1/user-1/dev-a", first)
	}
	if first.Generation != 1 {
		t.Fatalf("first generation = %d, want 1", first.Generation)
	}

	again := mustOpen(t, g, "sess-1", "user-1", "dev-other", 11)
	if again.DeviceKey != "dev-a" || again.Generation != 1 {
		t.Fatalf("repeated Open attachment = %+v, want the original dev-a binding at generation 1", again)
	}

	current, ok := g.AttachmentOf("sess-1")
	if !ok {
		t.Fatal("AttachmentOf(sess-1) reports no host after Open")
	}
	if current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("AttachmentOf(sess-1) = %+v, want dev-a at generation 1", current)
	}

	stats := g.Stats()
	if stats.Sessions != 1 || stats.Attached != 1 {
		t.Fatalf("Stats = %+v, want one session with one attached host", stats)
	}
}

func TestOpenRejectsBlankIdentity(t *testing.T) {
	g := newGuard(t, 4, 0)
	if _, err := g.Open("", "user-1", "dev-a", 10); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("Open with a blank session error = %v, want ErrInvalidSession", err)
	}
	if _, err := g.Open("sess-1", "", "dev-a", 10); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("Open with a blank user error = %v, want ErrInvalidSession", err)
	}
	if _, err := g.Open("sess-1", "user-1", "", 10); !errors.Is(err, impl.ErrInvalidSession) {
		t.Fatalf("Open with a blank device key error = %v, want ErrInvalidSession", err)
	}
	if _, ok := g.AttachmentOf("sess-1"); ok {
		t.Fatal("a rejected Open created a binding")
	}
	stats := g.Stats()
	if stats.Sessions != 0 || stats.Attached != 0 {
		t.Fatalf("Stats after rejected opens = %+v, want no sessions", stats)
	}
}

func TestBeginRequiresCurrentHost(t *testing.T) {
	g := newGuard(t, 4, 0)
	if _, err := g.Begin("missing", "dev-a", "dev-b", 10); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("Begin on an unknown session error = %v, want ErrSessionNotFound", err)
	}
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	if _, err := g.Begin("sess-1", "dev-other", "dev-b", 11); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Begin from a non-host device error = %v, want ErrDeviceMismatch", err)
	}

	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 12)
	if slip.SlipID == "" {
		t.Fatal("Begin returned an empty slip number")
	}
	if slip.SessionID != "sess-1" || slip.FromKey != "dev-a" || slip.ToKey != "dev-b" {
		t.Fatalf("slip = %+v, want sess-1/dev-a -> dev-b", slip)
	}
	if slip.Generation != 1 {
		t.Fatalf("slip generation = %d, want 1", slip.Generation)
	}
	if slip.State != impl.SlipPending {
		t.Fatalf("slip state = %q, want %q", slip.State, impl.SlipPending)
	}

	stored, ok := g.SlipOf(slip.SlipID)
	if !ok {
		t.Fatalf("SlipOf(%q) reports no slip", slip.SlipID)
	}
	if stored.SlipID != slip.SlipID || stored.State != impl.SlipPending {
		t.Fatalf("stored slip = %+v, want the pending slip %q", stored, slip.SlipID)
	}
}

func TestRepeatedBeginReturnsExistingSlip(t *testing.T) {
	g := newGuard(t, 5, 5)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	first := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 10)
	second := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 11)
	if second.SlipID != first.SlipID {
		t.Fatalf("repeated Begin slip = %q, want the pending slip %q", second.SlipID, first.SlipID)
	}
	if second.State != impl.SlipPending || second.Generation != first.Generation {
		t.Fatalf("repeated Begin slip = %+v, want the unchanged pending slip", second)
	}
	stats := g.Stats()
	if stats.Transfers != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after repeated Begin = %+v, want one transfer and one pending slip", stats)
	}
}

func TestExpiredSlipReleasesOnlyTheSlip(t *testing.T) {
	g := newGuard(t, 5, 0)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 100)
	if _, err := g.Confirm(slip.SlipID, "dev-b", 100000); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm long after the window error = %v, want ErrSlipExpired", err)
	}
	current, ok := g.AttachmentOf("sess-1")
	if !ok || current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("binding after expired Confirm = %+v/%v, want the untouched dev-a binding", current, ok)
	}
	if stats := g.Stats(); stats.Expired != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after expired Confirm = %+v, want one expired and no pending slip", stats)
	}

	mustOpen(t, g, "sess-2", "user-2", "dev-c", 200)
	slip2 := mustBegin(t, g, "sess-2", "dev-c", "dev-d", 200)
	if expired := g.Expire(100000); expired != 1 {
		t.Fatalf("Expire = %d, want 1", expired)
	}
	current2, ok := g.AttachmentOf("sess-2")
	if !ok || current2.DeviceKey != "dev-c" || current2.Generation != 1 {
		t.Fatalf("binding after Expire = %+v/%v, want the untouched dev-c binding", current2, ok)
	}
	stored, ok := g.SlipOf(slip2.SlipID)
	if !ok || stored.State != impl.SlipExpired {
		t.Fatalf("expired slip = %+v/%v, want state %q", stored, ok, impl.SlipExpired)
	}
	if _, err := g.Confirm(slip2.SlipID, "dev-d", 100001); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm on an expired slip error = %v, want ErrSlipExpired", err)
	}
}

func TestConfirmSwitchesHostAndBumpsGeneration(t *testing.T) {
	g := newGuard(t, 4, 0)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 20)
	att := mustConfirm(t, g, slip.SlipID, "dev-b", 30)
	if att.SessionID != "sess-1" || att.User != "user-1" || att.DeviceKey != "dev-b" {
		t.Fatalf("confirmed attachment = %+v, want sess-1/user-1/dev-b", att)
	}
	if att.Generation != 2 {
		t.Fatalf("confirmed generation = %d, want 2", att.Generation)
	}

	current, ok := g.AttachmentOf("sess-1")
	if !ok || current.DeviceKey != "dev-b" || current.Generation != 2 {
		t.Fatalf("binding after Confirm = %+v/%v, want dev-b at generation 2", current, ok)
	}
	if stats := g.Stats(); stats.Pending != 0 || stats.Confirmed != 1 || stats.Transfers != 1 {
		t.Fatalf("Stats after Confirm = %+v, want one confirmed slip and no pending slip", stats)
	}
	stored, ok := g.SlipOf(slip.SlipID)
	if !ok || stored.State != impl.SlipConfirmed {
		t.Fatalf("confirmed slip = %+v/%v, want state %q", stored, ok, impl.SlipConfirmed)
	}
}

func TestConfirmRequiresTargetProof(t *testing.T) {
	g := newGuard(t, 4, 0)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 20)
	if _, err := g.Confirm(slip.SlipID, "dev-zzz", 30); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Confirm with a wrong proof error = %v, want ErrDeviceMismatch", err)
	}
	current, ok := g.AttachmentOf("sess-1")
	if !ok || current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("binding after rejected proof = %+v/%v, want the untouched dev-a binding", current, ok)
	}
	stored, ok := g.SlipOf(slip.SlipID)
	if !ok || stored.State != impl.SlipPending {
		t.Fatalf("slip after rejected proof = %+v/%v, want a pending slip", stored, ok)
	}
	if stats := g.Stats(); stats.Pending != 1 || stats.Confirmed != 0 {
		t.Fatalf("Stats after rejected proof = %+v, want the slip to stay pending", stats)
	}
}

func TestOldGenerationRejectedAfterSwitch(t *testing.T) {
	g := newGuard(t, 4, 0)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 20)
	mustConfirm(t, g, slip.SlipID, "dev-b", 30)

	if _, err := g.Touch("sess-1", "dev-a", 1, 31); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Touch with the old device and generation error = %v, want ErrDeviceMismatch", err)
	}
	if _, err := g.Touch("sess-1", "dev-b", 1, 31); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Touch with the old generation error = %v, want ErrDeviceMismatch", err)
	}
	att, err := g.Touch("sess-1", "dev-b", 2, 32)
	if err != nil {
		t.Fatalf("Touch with the new device and generation failed: %v", err)
	}
	if att.DeviceKey != "dev-b" || att.Generation != 2 {
		t.Fatalf("Touch attachment = %+v, want dev-b at generation 2", att)
	}
}

func TestCancelKeepsSourceHost(t *testing.T) {
	g := newGuard(t, 4, 0)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 20)
	if err := g.Cancel(slip.SlipID, 25); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	current, ok := g.AttachmentOf("sess-1")
	if !ok || current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("binding after Cancel = %+v/%v, want the unchanged dev-a binding", current, ok)
	}
	stored, ok := g.SlipOf(slip.SlipID)
	if !ok || stored.State != impl.SlipCancelled {
		t.Fatalf("cancelled slip = %+v/%v, want state %q", stored, ok, impl.SlipCancelled)
	}
	if stats := g.Stats(); stats.Pending != 0 || stats.Cancelled != 1 {
		t.Fatalf("Stats after Cancel = %+v, want one cancelled slip and no pending slip", stats)
	}
}

func TestConfirmAfterConfirmIsConsumed(t *testing.T) {
	g := newGuard(t, 4, 0)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 20)
	mustConfirm(t, g, slip.SlipID, "dev-b", 30)
	if _, err := g.Confirm(slip.SlipID, "dev-b", 31); !errors.Is(err, impl.ErrSlipConsumed) {
		t.Fatalf("second Confirm error = %v, want ErrSlipConsumed", err)
	}
	current, ok := g.AttachmentOf("sess-1")
	if !ok || current.DeviceKey != "dev-b" || current.Generation != 2 {
		t.Fatalf("binding after second Confirm = %+v/%v, want dev-b at generation 2", current, ok)
	}
}

func TestTransferLimitIsHardBudget(t *testing.T) {
	g := newGuard(t, 1, 0)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 20)
	mustConfirm(t, g, slip.SlipID, "dev-b", 30)
	if _, err := g.Begin("sess-1", "dev-b", "dev-c", 40); !errors.Is(err, impl.ErrTransferLimit) {
		t.Fatalf("Begin past the transfer budget error = %v, want ErrTransferLimit", err)
	}

	blocked := newGuard(t, 0, 0)
	mustOpen(t, blocked, "sess-2", "user-2", "dev-x", 10)
	if _, err := blocked.Begin("sess-2", "dev-x", "dev-y", 11); !errors.Is(err, impl.ErrTransferLimit) {
		t.Fatalf("Begin with a zero transfer budget error = %v, want ErrTransferLimit", err)
	}
}

func TestCooldownBetweenBegins(t *testing.T) {
	g := newGuard(t, 5, 10)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 100)
	first := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 100)
	if err := g.Cancel(first.SlipID, 100); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if _, err := g.Begin("sess-1", "dev-a", "dev-b", 105); !errors.Is(err, impl.ErrCooldownActive) {
		t.Fatalf("Begin inside the cooldown error = %v, want ErrCooldownActive", err)
	}
	second := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 110)
	if second.SlipID == first.SlipID {
		t.Fatalf("Begin after the cooldown returned the cancelled slip %q", second.SlipID)
	}
	if second.State != impl.SlipPending {
		t.Fatalf("second slip state = %q, want %q", second.State, impl.SlipPending)
	}
}

func TestRevokeRemovesBinding(t *testing.T) {
	g := newGuard(t, 4, 0)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	before, ok := g.AttachmentOf("sess-1")
	if !ok || before.DeviceKey != "dev-a" {
		t.Fatalf("binding before Revoke = %+v/%v, want dev-a", before, ok)
	}
	if err := g.Revoke("sess-1"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if att, ok := g.AttachmentOf("sess-1"); ok {
		t.Fatalf("revoked session still reports attachment %+v", att)
	}
	if stats := g.Stats(); stats.Attached != 0 {
		t.Fatalf("Stats after Revoke = %+v, want no attached host", stats)
	}
}

func TestSnapshotRestoreKeepsHostGenerationAndSlip(t *testing.T) {
	g := newGuard(t, 3, 5)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 20)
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
	current, ok := g.AttachmentOf("sess-1")
	if !ok || current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("binding after rejected Restore = %+v/%v, want the untouched dev-a binding", current, ok)
	}

	restored := newGuard(t, 1, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredAtt, ok := restored.AttachmentOf("sess-1")
	if !ok || restoredAtt.DeviceKey != "dev-a" || restoredAtt.Generation != 1 {
		t.Fatalf("restored binding = %+v/%v, want dev-a at generation 1", restoredAtt, ok)
	}
	restoredSlip, ok := restored.SlipOf(slip.SlipID)
	if !ok || restoredSlip.State != impl.SlipPending || restoredSlip.ToKey != "dev-b" {
		t.Fatalf("restored slip = %+v/%v, want the pending dev-b slip", restoredSlip, ok)
	}
	mustConfirm(t, restored, slip.SlipID, "dev-b", 30)
	after, ok := restored.AttachmentOf("sess-1")
	if !ok || after.DeviceKey != "dev-b" || after.Generation != 2 {
		t.Fatalf("binding after restored Confirm = %+v/%v, want dev-b at generation 2", after, ok)
	}
}

func TestConcurrentReadersSeeWholeAttachment(t *testing.T) {
	g := newGuard(t, 4, 0)
	mustOpen(t, g, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, g, "sess-1", "dev-a", "dev-b", 20)

	type observation struct {
		deviceKey  string
		generation int64
		found      bool
	}
	const readers = 8
	const loops = 200
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				att, ok := g.AttachmentOf("sess-1")
				out <- observation{deviceKey: att.DeviceKey, generation: att.Generation, found: ok}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustConfirm(t, g, slip.SlipID, "dev-b", 30)
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if !obs.found {
			t.Fatal("AttachmentOf lost the bound host during a switch")
		}
		switch {
		case obs.deviceKey == "dev-a" && obs.generation == 1:
		case obs.deviceKey == "dev-b" && obs.generation == 2:
		default:
			t.Fatalf("observed a mixed attachment %q at generation %d", obs.deviceKey, obs.generation)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d attachments, want %d", seen, readers*loops)
	}
}
