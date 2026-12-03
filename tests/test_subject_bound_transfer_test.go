package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-05"
)

func newTransfer(t *testing.T) *impl.SubjectBoundTransfer {
	t.Helper()
	tb := impl.NewSubjectBoundTransfer()
	if tb == nil {
		t.Fatal("NewSubjectBoundTransfer returned nil")
	}
	return tb
}

func mustRegister(t *testing.T, tb *impl.SubjectBoundTransfer, deviceKey, user string) {
	t.Helper()
	if err := tb.RegisterDevice(deviceKey, user); err != nil {
		t.Fatalf("RegisterDevice(%q, %q) failed: %v", deviceKey, user, err)
	}
}

func mustOpen(t *testing.T, tb *impl.SubjectBoundTransfer, sessionID, user, deviceKey string, tick int64) {
	t.Helper()
	if err := tb.Open(sessionID, user, deviceKey, tick); err != nil {
		t.Fatalf("Open(%q, %q, %q, %d) failed: %v", sessionID, user, deviceKey, tick, err)
	}
}

func mustBegin(t *testing.T, tb *impl.SubjectBoundTransfer, sessionID, fromKey, toKey string, tick int64) impl.TransferSlip {
	t.Helper()
	slip, err := tb.Begin(sessionID, fromKey, toKey, tick)
	if err != nil {
		t.Fatalf("Begin(%q, %q, %q, %d) failed: %v", sessionID, fromKey, toKey, tick, err)
	}
	return slip
}

func mustConfirm(t *testing.T, tb *impl.SubjectBoundTransfer, slipID, proof string, tick int64) impl.Attachment {
	t.Helper()
	att, err := tb.Confirm(slipID, proof, tick)
	if err != nil {
		t.Fatalf("Confirm(%q, %q, %d) failed: %v", slipID, proof, tick, err)
	}
	return att
}

func TestRegisterDeviceTracksLatestOwner(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	if err := tb.RegisterDevice("dev-a", "alice"); err != nil {
		t.Fatalf("re-registering dev-a to the same subject failed: %v", err)
	}
	owner, err := tb.OwnerOf("dev-a")
	if err != nil || owner != "alice" {
		t.Fatalf("OwnerOf(dev-a) = (%q, %v), want alice", owner, err)
	}

	mustRegister(t, tb, "dev-b", "bob")
	mustRegister(t, tb, "dev-b", "alice")
	owner, err = tb.OwnerOf("dev-b")
	if err != nil || owner != "alice" {
		t.Fatalf("OwnerOf(dev-b) after re-registration = (%q, %v), want the latest owner alice", owner, err)
	}

	if _, err := tb.OwnerOf("dev-ghost"); !errors.Is(err, impl.ErrDeviceUnknown) {
		t.Fatalf("OwnerOf on an unregistered device error = %v, want ErrDeviceUnknown", err)
	}
	if stats := tb.Stats(); stats.Devices != 2 {
		t.Fatalf("Stats.Devices = %d, want 2", stats.Devices)
	}
}

func TestOpenBindsSessionSubjectAndRejectsUnknownSession(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)

	subject, err := tb.SubjectOf("sess-1")
	if err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) = (%q, %v), want alice", subject, err)
	}
	if _, err := tb.SubjectOf("sess-missing"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("SubjectOf on an unknown session error = %v, want ErrSessionNotFound", err)
	}
	if _, err := tb.Begin("sess-missing", "dev-a", "dev-a", 11); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("Begin on an unknown session error = %v, want ErrSessionNotFound", err)
	}
	if stats := tb.Stats(); stats.Sessions != 1 {
		t.Fatalf("Stats.Sessions = %d, want 1", stats.Sessions)
	}
}

func TestBeginRequiresBoundSourceDevice(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)

	if _, err := tb.Begin("sess-1", "dev-b", "dev-a", 11); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Begin from a device that is not bound to the session error = %v, want ErrDeviceMismatch", err)
	}

	slip := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 12)
	if slip.SlipID == "" {
		t.Fatal("Begin returned an empty slip number")
	}
	if slip.SessionID != "sess-1" || slip.User != "alice" || slip.FromKey != "dev-a" || slip.ToKey != "dev-b" {
		t.Fatalf("slip = %+v, want sess-1/alice/dev-a -> dev-b", slip)
	}
	if slip.Issued != 12 || slip.Deadline != 12+impl.DefaultSlipTTL {
		t.Fatalf("slip issued/deadline = %d/%d, want 12/%d", slip.Issued, slip.Deadline, 12+impl.DefaultSlipTTL)
	}
	if slip.State != impl.SlipPending {
		t.Fatalf("slip state = %q, want %q", slip.State, impl.SlipPending)
	}
}

func TestBeginRejectsUnregisteredTarget(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)

	if _, err := tb.Begin("sess-1", "dev-a", "dev-ghost", 11); !errors.Is(err, impl.ErrDeviceUnknown) {
		t.Fatalf("Begin to an unregistered target error = %v, want ErrDeviceUnknown", err)
	}
	owner, err := tb.OwnerOf("dev-a")
	if err != nil || owner != "alice" {
		t.Fatalf("OwnerOf(dev-a) after rejected Begin = (%q, %v), want alice", owner, err)
	}
	subject, err := tb.SubjectOf("sess-1")
	if err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after rejected Begin = (%q, %v), want alice", subject, err)
	}
	if stats := tb.Stats(); stats.Pending != 0 || stats.Sessions != 1 {
		t.Fatalf("Stats after rejected Begin = %+v, want no pending slip and one session", stats)
	}
}

func TestConfirmMovesSessionToTargetDevice(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)
	slip := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 12)

	att := mustConfirm(t, tb, slip.SlipID, "dev-b", 20)
	if att.SessionID != "sess-1" || att.User != "alice" || att.DeviceKey != "dev-b" || att.Since != 20 {
		t.Fatalf("attachment = %+v, want sess-1/alice/dev-b since 20", att)
	}
	if subject, err := tb.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after Confirm = (%q, %v), want the source subject alice", subject, err)
	}
	if _, err := tb.Begin("sess-1", "dev-a", "dev-b", 21); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Begin from the released source device error = %v, want ErrDeviceMismatch", err)
	}
	if _, err := tb.Begin("sess-1", "dev-b", "dev-a", 22); err != nil {
		t.Fatalf("Begin from the target device after Confirm failed: %v", err)
	}
	if owner, err := tb.OwnerOf("dev-a"); err != nil || owner != "alice" {
		t.Fatalf("OwnerOf(dev-a) after Confirm = (%q, %v), want the registration to stay alice", owner, err)
	}
	if stats := tb.Stats(); stats.Confirmed != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after Confirm = %+v, want one confirmed and one pending slip", stats)
	}
}

func TestConfirmRejectsWrongTargetProof(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)
	slip := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 12)

	if _, err := tb.Confirm(slip.SlipID, "dev-other", 20); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Confirm with a wrong target proof error = %v, want ErrDeviceMismatch", err)
	}
	if subject, err := tb.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after a rejected proof = (%q, %v), want alice", subject, err)
	}
	if _, err := tb.Begin("sess-1", "dev-a", "dev-b", 21); err != nil {
		t.Fatalf("Begin after a rejected proof failed: %v", err)
	}
	att := mustConfirm(t, tb, slip.SlipID, "dev-b", 22)
	if att.DeviceKey != "dev-b" || att.User != "alice" {
		t.Fatalf("attachment after the retried Confirm = %+v, want dev-b for alice", att)
	}
}

func TestConfirmRejectsCrossSubjectTarget(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "bob")
	mustRegister(t, tb, "dev-c", "bob")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)
	mustOpen(t, tb, "sess-2", "bob", "dev-b", 10)
	slip := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 20)

	if _, err := tb.Confirm(slip.SlipID, "dev-b", 30); !errors.Is(err, impl.ErrSubjectMismatch) {
		t.Fatalf("Confirm to a device owned by another subject error = %v, want ErrSubjectMismatch", err)
	}
	if subject, err := tb.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after a cross-subject Confirm = (%q, %v), want alice", subject, err)
	}
	if owner, err := tb.OwnerOf("dev-b"); err != nil || owner != "bob" {
		t.Fatalf("OwnerOf(dev-b) after a cross-subject Confirm = (%q, %v), want bob", owner, err)
	}
	if _, err := tb.Begin("sess-2", "dev-b", "dev-c", 31); err != nil {
		t.Fatalf("the target subject's own session lost its binding: %v", err)
	}
	if _, err := tb.Begin("sess-1", "dev-a", "dev-b", 32); err != nil {
		t.Fatalf("the source session lost its binding after a rejected Confirm: %v", err)
	}
	if stats := tb.Stats(); stats.Confirmed != 0 {
		t.Fatalf("Stats after a rejected Confirm = %+v, want no confirmed slip", stats)
	}
}

func TestConfirmTwiceReportsConsumed(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)
	slip := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 12)
	mustConfirm(t, tb, slip.SlipID, "dev-b", 20)

	if _, err := tb.Confirm(slip.SlipID, "dev-b", 21); !errors.Is(err, impl.ErrSlipConsumed) {
		t.Fatalf("second Confirm error = %v, want ErrSlipConsumed", err)
	}
	if subject, err := tb.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after a second Confirm = (%q, %v), want alice", subject, err)
	}
	if _, err := tb.Begin("sess-1", "dev-b", "dev-a", 22); err != nil {
		t.Fatalf("the confirmed binding is not usable: %v", err)
	}
}

func TestCancelKeepsSourceBinding(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)
	slip := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 12)

	if err := tb.Cancel(slip.SlipID, 15); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if subject, err := tb.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after Cancel = (%q, %v), want alice", subject, err)
	}
	if _, err := tb.Confirm(slip.SlipID, "dev-b", 16); !errors.Is(err, impl.ErrSlipConsumed) {
		t.Fatalf("Confirm on a cancelled slip error = %v, want ErrSlipConsumed", err)
	}
	if _, err := tb.Begin("sess-1", "dev-a", "dev-b", 17); err != nil {
		t.Fatalf("the source binding was lost after Cancel: %v", err)
	}
	if stats := tb.Stats(); stats.Cancelled != 1 {
		t.Fatalf("Stats after Cancel = %+v, want one cancelled slip", stats)
	}
}

func TestExpireOnlyDueSlips(t *testing.T) {
	tb := newTransfer(t)
	ttl := impl.DefaultSlipTTL
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustRegister(t, tb, "dev-c", "alice")
	mustRegister(t, tb, "dev-d", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 0)
	mustOpen(t, tb, "sess-2", "alice", "dev-c", 0)

	slipA := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 0)
	slipB := mustBegin(t, tb, "sess-2", "dev-c", "dev-d", 2*ttl)

	if expired := tb.Expire(ttl + 1); expired != 1 {
		t.Fatalf("Expire(%d) = %d, want 1", ttl+1, expired)
	}
	if _, err := tb.Confirm(slipA.SlipID, "dev-b", ttl+1); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm on the expired slip error = %v, want ErrSlipExpired", err)
	}
	att := mustConfirm(t, tb, slipB.SlipID, "dev-d", ttl+1)
	if att.DeviceKey != "dev-d" || att.User != "alice" {
		t.Fatalf("attachment for the still valid slip = %+v, want dev-d for alice", att)
	}
	if expired := tb.Expire(ttl + 1); expired != 0 {
		t.Fatalf("second Expire(%d) = %d, want 0", ttl+1, expired)
	}
	if stats := tb.Stats(); stats.Expired != 1 || stats.Confirmed != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after Expire = %+v, want one expired, one confirmed and no pending slip", stats)
	}
}

func TestConfirmAfterDeadlineExpires(t *testing.T) {
	tb := newTransfer(t)
	ttl := impl.DefaultSlipTTL
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 0)

	slip := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 0)
	att := mustConfirm(t, tb, slip.SlipID, "dev-b", ttl)
	if att.DeviceKey != "dev-b" {
		t.Fatalf("attachment at the deadline = %+v, want dev-b", att)
	}

	late := mustBegin(t, tb, "sess-1", "dev-b", "dev-a", ttl)
	if _, err := tb.Confirm(late.SlipID, "dev-a", 2*ttl+1); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm after the deadline error = %v, want ErrSlipExpired", err)
	}
	if subject, err := tb.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after an expired Confirm = (%q, %v), want alice", subject, err)
	}
	if _, err := tb.Begin("sess-1", "dev-b", "dev-a", 2*ttl+2); err != nil {
		t.Fatalf("the binding was lost after an expired Confirm: %v", err)
	}
	if stats := tb.Stats(); stats.Expired != 1 || stats.Confirmed != 1 {
		t.Fatalf("Stats after an expired Confirm = %+v, want one expired and one confirmed slip", stats)
	}
}

func TestSnapshotRestoreKeepsOwnershipSubjectAndSlip(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)
	slip := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 20)

	data, err := tb.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newTransfer(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if owner, err := restored.OwnerOf("dev-a"); err != nil || owner != "alice" {
		t.Fatalf("restored OwnerOf(dev-a) = (%q, %v), want alice", owner, err)
	}
	if owner, err := restored.OwnerOf("dev-b"); err != nil || owner != "alice" {
		t.Fatalf("restored OwnerOf(dev-b) = (%q, %v), want alice", owner, err)
	}
	if subject, err := restored.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("restored SubjectOf(sess-1) = (%q, %v), want alice", subject, err)
	}

	att := mustConfirm(t, restored, slip.SlipID, "dev-b", 30)
	if att.DeviceKey != "dev-b" || att.User != "alice" {
		t.Fatalf("attachment from the restored slip = %+v, want dev-b for alice", att)
	}
	if subject, err := restored.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("restored subject after Confirm = (%q, %v), want alice", subject, err)
	}
}

func TestRestoreRejectsBadSnapshotWithoutChanges(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)

	if err := tb.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := tb.Restore([]byte("null")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of null data error = %v, want ErrInvalidSnapshot", err)
	}
	if owner, err := tb.OwnerOf("dev-a"); err != nil || owner != "alice" {
		t.Fatalf("OwnerOf(dev-a) after rejected Restore = (%q, %v), want alice", owner, err)
	}
	if subject, err := tb.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after rejected Restore = (%q, %v), want alice", subject, err)
	}
	if stats := tb.Stats(); stats.Sessions != 1 || stats.Devices != 1 {
		t.Fatalf("Stats after rejected Restore = %+v, want the original state", stats)
	}
}

func TestSecondTransferOnSameSessionLoses(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustRegister(t, tb, "dev-c", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)

	first := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 20)
	second := mustBegin(t, tb, "sess-1", "dev-a", "dev-c", 21)
	if first.SlipID == second.SlipID {
		t.Fatalf("two Begins returned the same slip %q", first.SlipID)
	}

	att := mustConfirm(t, tb, first.SlipID, "dev-b", 30)
	if att.DeviceKey != "dev-b" {
		t.Fatalf("first transfer attachment = %+v, want dev-b", att)
	}
	if _, err := tb.Confirm(second.SlipID, "dev-c", 31); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("second transfer after the source device was released error = %v, want ErrDeviceMismatch", err)
	}
	if subject, err := tb.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after two transfers = (%q, %v), want alice", subject, err)
	}
	if stats := tb.Stats(); stats.Confirmed != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after two transfers = %+v, want one confirmed and one pending slip", stats)
	}
	if _, err := tb.Begin("sess-1", "dev-a", "dev-c", 32); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Begin from the released source device error = %v, want ErrDeviceMismatch", err)
	}
	if _, err := tb.Begin("sess-1", "dev-b", "dev-c", 33); err != nil {
		t.Fatalf("Begin from the winning device failed: %v", err)
	}
}

func TestConcurrentConfirmsLeaveSingleBinding(t *testing.T) {
	tb := newTransfer(t)
	mustRegister(t, tb, "dev-a", "alice")
	mustRegister(t, tb, "dev-b", "alice")
	mustRegister(t, tb, "dev-c", "alice")
	mustOpen(t, tb, "sess-1", "alice", "dev-a", 10)

	first := mustBegin(t, tb, "sess-1", "dev-a", "dev-b", 20)
	second := mustBegin(t, tb, "sess-1", "dev-a", "dev-c", 21)

	type attempt struct {
		slipID string
		proof  string
	}
	attempts := []attempt{{first.SlipID, "dev-b"}, {second.SlipID, "dev-c"}}

	start := make(chan struct{})
	results := make(chan error, len(attempts))
	var wg sync.WaitGroup
	for _, a := range attempts {
		a := a
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := tb.Confirm(a.slipID, a.proof, 30)
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	success, mismatched := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrDeviceMismatch):
			mismatched++
		default:
			t.Fatalf("concurrent Confirm returned an unexpected error: %v", err)
		}
	}
	if success != 1 || mismatched != 1 {
		t.Fatalf("concurrent Confirm results: %d succeeded, %d mismatched, want 1 and 1", success, mismatched)
	}
	if subject, err := tb.SubjectOf("sess-1"); err != nil || subject != "alice" {
		t.Fatalf("SubjectOf(sess-1) after concurrent Confirm = (%q, %v), want alice", subject, err)
	}
	if stats := tb.Stats(); stats.Confirmed != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after concurrent Confirm = %+v, want one confirmed and one pending slip", stats)
	}

	bound := 0
	for _, deviceKey := range []string{"dev-b", "dev-c"} {
		if _, err := tb.Begin("sess-1", deviceKey, "dev-a", 31); err == nil {
			bound++
		}
	}
	if bound != 1 {
		t.Fatalf("the session accepted %d source devices, want exactly one", bound)
	}
}
