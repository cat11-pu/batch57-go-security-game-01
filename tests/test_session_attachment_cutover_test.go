package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-04"
)

func newCutover(t *testing.T) *impl.SessionAttachmentCutover {
	t.Helper()
	c := impl.NewSessionAttachmentCutover()
	if c == nil {
		t.Fatal("NewSessionAttachmentCutover returned nil")
	}
	return c
}

func mustOpen(t *testing.T, c *impl.SessionAttachmentCutover, sessionID, user, deviceKey string, tick int64) {
	t.Helper()
	if err := c.Open(sessionID, user, deviceKey, tick); err != nil {
		t.Fatalf("Open(%q, %q, %q, %d) failed: %v", sessionID, user, deviceKey, tick, err)
	}
}

func mustBegin(t *testing.T, c *impl.SessionAttachmentCutover, sessionID, fromKey, toKey string, tick int64) impl.Slip {
	t.Helper()
	slip, err := c.Begin(sessionID, fromKey, toKey, tick)
	if err != nil {
		t.Fatalf("Begin(%q, %q, %q, %d) failed: %v", sessionID, fromKey, toKey, tick, err)
	}
	return slip
}

func mustConfirm(t *testing.T, c *impl.SessionAttachmentCutover, slipID, proof string, tick int64) impl.Attachment {
	t.Helper()
	att, err := c.Confirm(slipID, proof, tick)
	if err != nil {
		t.Fatalf("Confirm(%q, %q, %d) failed: %v", slipID, proof, tick, err)
	}
	return att
}

func TestOpenBindsSessionOnce(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)

	att, err := c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) failed: %v", err)
	}
	if att.SessionID != "sess-1" || att.User != "user-1" || att.DeviceKey != "dev-a" {
		t.Fatalf("attachment = %+v, want sess-1/user-1/dev-a", att)
	}
	if att.Generation != 1 || att.Since != 10 || att.LastSeen != 10 {
		t.Fatalf("attachment = %+v, want generation 1 with both times at 10", att)
	}

	if err := c.Open("sess-1", "user-1", "dev-other", 11); err != nil {
		t.Fatalf("repeated Open must not reject or rebind the session: %v", err)
	}
	again, err := c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) after repeated Open failed: %v", err)
	}
	if again.DeviceKey != "dev-a" || again.Generation != 1 {
		t.Fatalf("binding after repeated Open = %+v, want the original dev-a at generation 1", again)
	}

	stats := c.Stats()
	if stats.Sessions != 1 || stats.Active != 1 || stats.Terminated != 0 || stats.Attached != 1 || stats.Tombstones != 0 {
		t.Fatalf("Stats = %+v, want one active attached session and no tombstone", stats)
	}
}

func TestOpenRejectsTerminatedSessionNumber(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	if err := c.RevokeSession("sess-1", 20); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	if err := c.Open("sess-1", "user-1", "dev-a", 30); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("Open on a terminated session number error = %v, want ErrSessionTerminated", err)
	}
	if _, err := c.AttachmentOf("sess-1"); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("AttachmentOf on a terminated session error = %v, want ErrSessionTerminated", err)
	}

	mustOpen(t, c, "sess-2", "user-1", "dev-a", 40)
	stats := c.Stats()
	if stats.Sessions != 2 || stats.Active != 1 || stats.Terminated != 1 || stats.Tombstones != 1 {
		t.Fatalf("Stats = %+v, want two known sessions with one retained tombstone", stats)
	}
}

func TestBeginRequiresCurrentDevice(t *testing.T) {
	c := newCutover(t)
	if _, err := c.Begin("missing", "dev-a", "dev-b", 10); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("Begin on an unknown session error = %v, want ErrSessionNotFound", err)
	}

	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	if _, err := c.Begin("sess-1", "dev-other", "dev-b", 11); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Begin from a device that is not bound error = %v, want ErrDeviceMismatch", err)
	}

	slip := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 12)
	if slip.SlipID == "" {
		t.Fatal("Begin returned an empty slip number")
	}
	if slip.SessionID != "sess-1" || slip.FromKey != "dev-a" || slip.ToKey != "dev-b" {
		t.Fatalf("slip = %+v, want sess-1/dev-a -> dev-b", slip)
	}
	if slip.Generation != 1 || slip.Issued != 12 || slip.State != impl.SlipPending {
		t.Fatalf("slip = %+v, want generation 1 issued at 12 and pending", slip)
	}
	if slip.Deadline != 12+impl.SlipLivenessTicks {
		t.Fatalf("slip deadline = %d, want %d", slip.Deadline, 12+impl.SlipLivenessTicks)
	}

	stored, err := c.SlipOf(slip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", slip.SlipID, err)
	}
	if stored.SlipID != slip.SlipID || stored.State != impl.SlipPending || stored.ToKey != "dev-b" {
		t.Fatalf("stored slip = %+v, want the pending dev-b slip %q", stored, slip.SlipID)
	}
}

func TestSecondBeginIsConsumed(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	first := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 20)

	if _, err := c.Begin("sess-1", "dev-a", "dev-c", 21); !errors.Is(err, impl.ErrSlipConsumed) {
		t.Fatalf("Begin while a slip is still pending error = %v, want ErrSlipConsumed", err)
	}

	stored, err := c.SlipOf(first.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", first.SlipID, err)
	}
	if stored.SlipID != first.SlipID || stored.ToKey != "dev-b" || stored.State != impl.SlipPending || stored.Issued != 20 {
		t.Fatalf("pending slip after refused Begin = %+v, want the unchanged dev-b slip issued at 20", stored)
	}

	stats := c.Stats()
	if stats.Slips != 1 || stats.Pending != 1 {
		t.Fatalf("Stats = %+v, want exactly one pending slip", stats)
	}
}

func TestConfirmMovesBindingAndBumpsGeneration(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 20)

	att := mustConfirm(t, c, slip.SlipID, "dev-b", 30)
	if att.SessionID != "sess-1" || att.User != "user-1" || att.DeviceKey != "dev-b" {
		t.Fatalf("confirmed attachment = %+v, want sess-1/user-1/dev-b", att)
	}
	if att.Generation != 2 || att.Since != 30 || att.LastSeen != 30 {
		t.Fatalf("confirmed attachment = %+v, want generation 2 with both times at 30", att)
	}

	current, err := c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) failed: %v", err)
	}
	if current.DeviceKey != "dev-b" || current.Generation != 2 {
		t.Fatalf("binding after Confirm = %+v, want dev-b at generation 2", current)
	}

	stored, err := c.SlipOf(slip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", slip.SlipID, err)
	}
	if stored.State != impl.SlipConfirmed {
		t.Fatalf("slip state after Confirm = %q, want %q", stored.State, impl.SlipConfirmed)
	}

	stats := c.Stats()
	if stats.Pending != 0 || stats.Confirmed != 1 || stats.Slips != 1 || stats.Attached != 1 {
		t.Fatalf("Stats = %+v, want one confirmed slip and one attached session", stats)
	}
}

func TestConfirmRequiresTargetProof(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 20)

	if _, err := c.Confirm(slip.SlipID, "dev-zzz", 30); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Confirm with a target proof that does not match the slip error = %v, want ErrDeviceMismatch", err)
	}

	current, err := c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) failed: %v", err)
	}
	if current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("binding after rejected proof = %+v, want the untouched dev-a binding", current)
	}

	stored, err := c.SlipOf(slip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", slip.SlipID, err)
	}
	if stored.State != impl.SlipPending {
		t.Fatalf("slip state after rejected proof = %q, want %q", stored.State, impl.SlipPending)
	}
	if stats := c.Stats(); stats.Pending != 1 || stats.Confirmed != 0 {
		t.Fatalf("Stats = %+v, want the slip to stay pending", stats)
	}
}

func TestConfirmAfterCancelIsConsumed(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 20)

	if err := c.Cancel(slip.SlipID, 25); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	stored, err := c.SlipOf(slip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", slip.SlipID, err)
	}
	if stored.State != impl.SlipCancelled {
		t.Fatalf("slip state after Cancel = %q, want %q", stored.State, impl.SlipCancelled)
	}
	current, err := c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) failed: %v", err)
	}
	if current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("binding after Cancel = %+v, want the unchanged dev-a binding", current)
	}

	if _, err := c.Confirm(slip.SlipID, "dev-b", 30); !errors.Is(err, impl.ErrSlipConsumed) {
		t.Fatalf("Confirm on a cancelled slip error = %v, want ErrSlipConsumed", err)
	}
	stats := c.Stats()
	if stats.Cancelled != 1 || stats.Pending != 0 || stats.Confirmed != 0 {
		t.Fatalf("Stats = %+v, want one cancelled slip and nothing pending", stats)
	}
}

func TestExpiredSlipRejectsConfirmAndAllowsCancel(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 100)
	slip := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 100)
	deadline := int64(100) + impl.SlipLivenessTicks

	if _, err := c.Confirm(slip.SlipID, "dev-b", deadline); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm at the end of the liveness window error = %v, want ErrSlipExpired", err)
	}
	stored, err := c.SlipOf(slip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", slip.SlipID, err)
	}
	if stored.State != impl.SlipExpired {
		t.Fatalf("slip state after expiry = %q, want %q", stored.State, impl.SlipExpired)
	}
	current, err := c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) failed: %v", err)
	}
	if current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("binding after expired Confirm = %+v, want the untouched dev-a binding", current)
	}

	if err := c.Cancel(slip.SlipID, deadline+1); err != nil {
		t.Fatalf("Cancel must still reclaim an expired slip: %v", err)
	}
	stored, err = c.SlipOf(slip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", slip.SlipID, err)
	}
	if stored.State != impl.SlipCancelled {
		t.Fatalf("slip state after reclaiming Cancel = %q, want %q", stored.State, impl.SlipCancelled)
	}
	if _, err := c.Confirm(slip.SlipID, "dev-b", deadline+2); !errors.Is(err, impl.ErrSlipConsumed) {
		t.Fatalf("Confirm on a reclaimed slip error = %v, want ErrSlipConsumed", err)
	}

	mustOpen(t, c, "sess-2", "user-2", "dev-c", 100)
	second := mustBegin(t, c, "sess-2", "dev-c", "dev-d", 100)
	expired := c.Expire(deadline)
	if len(expired) != 1 || expired[0] != second.SlipID {
		t.Fatalf("Expire = %v, want exactly the slip %q", expired, second.SlipID)
	}
	storedSecond, err := c.SlipOf(second.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", second.SlipID, err)
	}
	if storedSecond.State != impl.SlipExpired {
		t.Fatalf("slip state after Expire = %q, want %q", storedSecond.State, impl.SlipExpired)
	}
	if _, err := c.Confirm(second.SlipID, "dev-d", deadline); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm on an expired slip error = %v, want ErrSlipExpired", err)
	}
}

func TestRevokeSessionInvalidatesPendingSlip(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 20)

	if err := c.RevokeSession("sess-1", 30); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	stored, err := c.SlipOf(slip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", slip.SlipID, err)
	}
	if stored.State != impl.SlipInvalidated {
		t.Fatalf("slip state after RevokeSession = %q, want %q", stored.State, impl.SlipInvalidated)
	}

	if _, err := c.Confirm(slip.SlipID, "dev-b", 31); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("Confirm after RevokeSession error = %v, want ErrSessionTerminated", err)
	}
	if _, err := c.AttachmentOf("sess-1"); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("AttachmentOf after RevokeSession error = %v, want ErrSessionTerminated", err)
	}
	if err := c.Touch("sess-1", "dev-a", 1, 32); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("Touch after RevokeSession error = %v, want ErrSessionTerminated", err)
	}
	if err := c.RevokeSession("sess-1", 40); err != nil {
		t.Fatalf("a repeated RevokeSession must stay accepted: %v", err)
	}

	stats := c.Stats()
	if stats.Active != 0 || stats.Terminated != 1 || stats.Attached != 0 || stats.Tombstones != 1 {
		t.Fatalf("Stats = %+v, want one terminated session with a tombstone and no binding", stats)
	}
	if stats.Pending != 0 || stats.Invalidated != 1 {
		t.Fatalf("Stats = %+v, want the pending slip invalidated", stats)
	}
}

func TestRevokeDeviceBlocksBegin(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)

	if err := c.RevokeDevice("dev-b", 20); err != nil {
		t.Fatalf("RevokeDevice(dev-b) failed: %v", err)
	}
	if _, err := c.Begin("sess-1", "dev-a", "dev-b", 21); !errors.Is(err, impl.ErrDeviceRevoked) {
		t.Fatalf("Begin with a revoked target key error = %v, want ErrDeviceRevoked", err)
	}

	if err := c.RevokeDevice("dev-a", 22); err != nil {
		t.Fatalf("RevokeDevice(dev-a) failed: %v", err)
	}
	if _, err := c.Begin("sess-1", "dev-a", "dev-c", 23); !errors.Is(err, impl.ErrDeviceRevoked) {
		t.Fatalf("Begin with a revoked source key error = %v, want ErrDeviceRevoked", err)
	}
	if stats := c.Stats(); stats.Slips != 0 {
		t.Fatalf("Stats = %+v, want no slip to be created for a revoked device key", stats)
	}
}

func TestRevokeDeviceVoidsPendingSlip(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 20)

	if err := c.RevokeDevice("dev-b", 30); err != nil {
		t.Fatalf("RevokeDevice(dev-b) failed: %v", err)
	}
	stored, err := c.SlipOf(slip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) failed: %v", slip.SlipID, err)
	}
	if stored.State != impl.SlipInvalidated {
		t.Fatalf("slip state after device revocation = %q, want %q", stored.State, impl.SlipInvalidated)
	}
	if _, err := c.Confirm(slip.SlipID, "dev-b", 31); !errors.Is(err, impl.ErrDeviceRevoked) {
		t.Fatalf("Confirm of a slip whose target key was revoked error = %v, want ErrDeviceRevoked", err)
	}
	current, err := c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) failed: %v", err)
	}
	if current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("binding after device revocation = %+v, want the untouched dev-a binding", current)
	}
	if stats := c.Stats(); stats.Invalidated != 1 || stats.Pending != 0 {
		t.Fatalf("Stats = %+v, want one invalidated slip", stats)
	}
}

func TestTouchValidatesDeviceAndGeneration(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)

	if err := c.Touch("sess-1", "dev-other", 1, 20); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Touch with a device key that is not bound error = %v, want ErrDeviceMismatch", err)
	}
	if err := c.Touch("sess-1", "dev-a", 2, 20); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Touch with a generation that does not match error = %v, want ErrDeviceMismatch", err)
	}

	att, err := c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) failed: %v", err)
	}
	if att.LastSeen != 10 || att.Generation != 1 {
		t.Fatalf("binding after rejected touches = %+v, want generation 1 last seen at 10", att)
	}

	if err := c.Touch("sess-1", "dev-a", 1, 25); err != nil {
		t.Fatalf("Touch with the bound device and generation failed: %v", err)
	}
	att, err = c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) failed: %v", err)
	}
	if att.LastSeen != 25 || att.Generation != 1 || att.DeviceKey != "dev-a" {
		t.Fatalf("binding after a successful touch = %+v, want dev-a at generation 1 last seen at 25", att)
	}
}

func TestTouchOnTerminatedSessionKeepsTombstone(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	if err := c.RevokeSession("sess-1", 20); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}

	if err := c.Touch("sess-1", "dev-a", 1, 30); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("Touch on a terminated session error = %v, want ErrSessionTerminated", err)
	}
	if err := c.Open("sess-1", "user-1", "dev-a", 40); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("the tombstone must survive a failed touch, Open error = %v, want ErrSessionTerminated", err)
	}
	if stats := c.Stats(); stats.Tombstones != 1 || stats.Terminated != 1 {
		t.Fatalf("Stats = %+v, want one retained tombstone", stats)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 20)
	mustOpen(t, c, "sess-2", "user-2", "dev-c", 11)
	secondSlip := mustBegin(t, c, "sess-2", "dev-c", "dev-d", 11)
	if err := c.RevokeSession("sess-2", 12); err != nil {
		t.Fatalf("RevokeSession(sess-2) failed: %v", err)
	}
	if err := c.RevokeDevice("dev-x", 13); err != nil {
		t.Fatalf("RevokeDevice(dev-x) failed: %v", err)
	}

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	if err := c.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	current, err := c.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) after rejected Restore failed: %v", err)
	}
	if current.DeviceKey != "dev-a" || current.Generation != 1 {
		t.Fatalf("binding after rejected Restore = %+v, want the untouched dev-a binding", current)
	}
	if stored, err := c.SlipOf(slip.SlipID); err != nil || stored.State != impl.SlipPending {
		t.Fatalf("slip after rejected Restore = %+v/%v, want the pending slip", stored, err)
	}

	restored := newCutover(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredAtt, err := restored.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) on the restored cutover failed: %v", err)
	}
	if restoredAtt.DeviceKey != "dev-a" || restoredAtt.Generation != 1 {
		t.Fatalf("restored binding = %+v, want dev-a at generation 1", restoredAtt)
	}
	restoredSlip, err := restored.SlipOf(slip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) on the restored cutover failed: %v", slip.SlipID, err)
	}
	if restoredSlip.State != impl.SlipPending || restoredSlip.ToKey != "dev-b" {
		t.Fatalf("restored slip = %+v, want the pending dev-b slip", restoredSlip)
	}
	if err := restored.Open("sess-2", "user-2", "dev-c", 50); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("Open on a restored tombstone error = %v, want ErrSessionTerminated", err)
	}
	restoredInvalid, err := restored.SlipOf(secondSlip.SlipID)
	if err != nil {
		t.Fatalf("SlipOf(%q) on the restored cutover failed: %v", secondSlip.SlipID, err)
	}
	if restoredInvalid.State != impl.SlipInvalidated {
		t.Fatalf("restored slip of the terminated session = %+v, want state %q", restoredInvalid, impl.SlipInvalidated)
	}
	if _, err := restored.Confirm(secondSlip.SlipID, "dev-d", 50); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("Confirm after restoring a terminated session error = %v, want ErrSessionTerminated", err)
	}
	if _, err := restored.Begin("sess-1", "dev-a", "dev-x", 50); !errors.Is(err, impl.ErrDeviceRevoked) {
		t.Fatalf("Begin toward a restored revoked key error = %v, want ErrDeviceRevoked", err)
	}
	restoredStats := restored.Stats()
	if restoredStats.Sessions != 2 || restoredStats.Active != 1 || restoredStats.Terminated != 1 || restoredStats.Tombstones != 1 || restoredStats.Pending != 1 || restoredStats.Slips != 2 || restoredStats.Invalidated != 1 {
		t.Fatalf("restored Stats = %+v, want the pre-snapshot counts", restoredStats)
	}

	mustConfirm(t, restored, slip.SlipID, "dev-b", 30)
	after, err := restored.AttachmentOf("sess-1")
	if err != nil {
		t.Fatalf("AttachmentOf(sess-1) after restored Confirm failed: %v", err)
	}
	if after.DeviceKey != "dev-b" || after.Generation != 2 {
		t.Fatalf("binding after restored Confirm = %+v, want dev-b at generation 2", after)
	}
}

func TestConcurrentReadersSeeWholeBinding(t *testing.T) {
	c := newCutover(t)
	mustOpen(t, c, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, c, "sess-1", "dev-a", "dev-b", 20)

	type observation struct {
		deviceKey  string
		generation int64
		err        error
	}
	const readers = 8
	const loops = 100
	var wg sync.WaitGroup
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				att, err := c.AttachmentOf("sess-1")
				out <- observation{deviceKey: att.DeviceKey, generation: att.Generation, err: err}
			}
		}()
	}
	close(start)
	mustConfirm(t, c, slip.SlipID, "dev-b", 30)
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if obs.err != nil {
			t.Fatalf("AttachmentOf lost the binding during the switch: %v", obs.err)
		}
		switch {
		case obs.deviceKey == "dev-a" && obs.generation == 1:
		case obs.deviceKey == "dev-b" && obs.generation == 2:
		default:
			t.Fatalf("observed a mixed binding %q at generation %d", obs.deviceKey, obs.generation)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d bindings, want %d", seen, readers*loops)
	}
}
