package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-03"
)

func newTransfer(t *testing.T) *impl.InitiatorProofTransfer {
	t.Helper()
	tr := impl.NewInitiatorProofTransfer()
	if tr == nil {
		t.Fatal("NewInitiatorProofTransfer returned nil")
	}
	return tr
}

func mustOpen(t *testing.T, tr *impl.InitiatorProofTransfer, sessionID, user, deviceKey string, tick int64) {
	t.Helper()
	if err := tr.Open(sessionID, user, deviceKey, tick); err != nil {
		t.Fatalf("Open(%q, %q, %q, %d) failed: %v", sessionID, user, deviceKey, tick, err)
	}
}

func mustBegin(t *testing.T, tr *impl.InitiatorProofTransfer, sessionID, sourceProof, toKey string, tick int64) impl.Slip {
	t.Helper()
	slip, err := tr.Begin(sessionID, sourceProof, toKey, tick)
	if err != nil {
		t.Fatalf("Begin(%q, %q, %q, %d) failed: %v", sessionID, sourceProof, toKey, tick, err)
	}
	return slip
}

func mustConfirm(t *testing.T, tr *impl.InitiatorProofTransfer, slipID, sourceProof, toProof string, tick int64) impl.Attachment {
	t.Helper()
	att, err := tr.Confirm(slipID, sourceProof, toProof, tick)
	if err != nil {
		t.Fatalf("Confirm(%q, %q, %q, %d) failed: %v", slipID, sourceProof, toProof, tick, err)
	}
	return att
}

func TestOpenRegistersSessionDevice(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)

	att, ok := tr.AttachmentOf("sess-1")
	if !ok {
		t.Fatal("AttachmentOf(sess-1) reports no device after Open")
	}
	if att.SessionID != "sess-1" || att.User != "user-1" || att.DeviceKey != "dev-a" {
		t.Fatalf("attachment = %+v, want sess-1/user-1/dev-a", att)
	}
	if att.Generation != 1 || att.Since != 10 {
		t.Fatalf("attachment generation/since = %d/%d, want 1/10", att.Generation, att.Since)
	}

	if err := tr.Open("sess-1", "user-1", "dev-a", 15); err != nil {
		t.Fatalf("repeated Open with the registered device failed: %v", err)
	}
	again, ok := tr.AttachmentOf("sess-1")
	if !ok || again.DeviceKey != "dev-a" || again.Generation != 1 {
		t.Fatalf("attachment after repeated Open = %+v/%v, want dev-a at generation 1", again, ok)
	}

	if err := tr.Open("sess-1", "user-1", "dev-b", 16); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Open of a registered session with another device error = %v, want ErrDeviceMismatch", err)
	}
	kept, ok := tr.AttachmentOf("sess-1")
	if !ok || kept.DeviceKey != "dev-a" || kept.Generation != 1 {
		t.Fatalf("attachment after rejected Open = %+v/%v, want the unchanged dev-a binding", kept, ok)
	}
	if stats := tr.Stats(); stats.Sessions != 1 || stats.Slips != 0 {
		t.Fatalf("Stats after Open = %+v, want one session and no slip", stats)
	}
}

func TestBeginRequiresSourceProof(t *testing.T) {
	tr := newTransfer(t)
	if _, err := tr.Begin("missing", "dev-a", "dev-b", 10); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("Begin on an unknown session error = %v, want ErrSessionNotFound", err)
	}

	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	if _, err := tr.Begin("sess-1", "dev-x", "dev-b", 11); !errors.Is(err, impl.ErrInitiatorMismatch) {
		t.Fatalf("Begin with a foreign device proof error = %v, want ErrInitiatorMismatch", err)
	}
	if _, err := tr.Begin("sess-1", "", "dev-b", 12); !errors.Is(err, impl.ErrInitiatorMismatch) {
		t.Fatalf("Begin without a source proof error = %v, want ErrInitiatorMismatch", err)
	}
	stats := tr.Stats()
	if stats.Slips != 0 || stats.Pending != 0 {
		t.Fatalf("Stats after rejected Begin calls = %+v, want no slip", stats)
	}
}

func TestBeginIssuesPendingSlip(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 20)

	if slip.SlipID == "" {
		t.Fatal("Begin returned an empty slip number")
	}
	if slip.SessionID != "sess-1" || slip.InitiatorKey != "dev-a" || slip.ToKey != "dev-b" {
		t.Fatalf("slip = %+v, want sess-1 from dev-a to dev-b", slip)
	}
	if slip.Generation != 1 || slip.Issued != 20 {
		t.Fatalf("slip generation/issued = %d/%d, want 1/20", slip.Generation, slip.Issued)
	}
	if slip.State != impl.SlipPending {
		t.Fatalf("slip state = %q, want %q", slip.State, impl.SlipPending)
	}
	if slip.Deadline <= slip.Issued {
		t.Fatalf("slip deadline = %d, want a moment after issued %d", slip.Deadline, slip.Issued)
	}

	stored, ok := tr.SlipOf(slip.SlipID)
	if !ok {
		t.Fatalf("SlipOf(%q) reports no slip", slip.SlipID)
	}
	if stored != slip {
		t.Fatalf("stored slip = %+v, want the returned slip %+v", stored, slip)
	}
	stats := tr.Stats()
	if stats.Sessions != 1 || stats.Slips != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after Begin = %+v, want one session with one pending slip", stats)
	}
}

func TestRepeatedBeginReturnsSameSlip(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	first := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 20)
	second := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 25)

	if second.SlipID != first.SlipID {
		t.Fatalf("repeated Begin slip = %q, want the pending slip %q", second.SlipID, first.SlipID)
	}
	if second.ToKey != first.ToKey || second.Generation != first.Generation || second.State != impl.SlipPending {
		t.Fatalf("repeated Begin slip = %+v, want the unchanged pending slip %+v", second, first)
	}
	stats := tr.Stats()
	if stats.Slips != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after repeated Begin = %+v, want one slip and one pending", stats)
	}
}

func TestConfirmRequiresBothProofs(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 20)

	if _, err := tr.Confirm(slip.SlipID, "dev-x", "dev-b", 30); !errors.Is(err, impl.ErrInitiatorMismatch) {
		t.Fatalf("Confirm with a foreign source proof error = %v, want ErrInitiatorMismatch", err)
	}
	if _, err := tr.Confirm(slip.SlipID, "dev-b", "dev-b", 31); !errors.Is(err, impl.ErrInitiatorMismatch) {
		t.Fatalf("Confirm with the target proof as source proof error = %v, want ErrInitiatorMismatch", err)
	}
	if _, err := tr.Confirm(slip.SlipID, "dev-a", "dev-x", 32); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Confirm with a foreign target proof error = %v, want ErrDeviceMismatch", err)
	}

	att, ok := tr.AttachmentOf("sess-1")
	if !ok || att.DeviceKey != "dev-a" || att.Generation != 1 {
		t.Fatalf("attachment after rejected Confirm calls = %+v/%v, want the untouched dev-a binding", att, ok)
	}
	stored, ok := tr.SlipOf(slip.SlipID)
	if !ok || stored.State != impl.SlipPending {
		t.Fatalf("slip after rejected Confirm calls = %+v/%v, want a pending slip", stored, ok)
	}
	if stats := tr.Stats(); stats.Pending != 1 || stats.Confirmed != 0 {
		t.Fatalf("Stats after rejected Confirm calls = %+v, want the slip to stay pending", stats)
	}
}

func TestConfirmSwitchesSessionDevice(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 20)

	att := mustConfirm(t, tr, slip.SlipID, "dev-a", "dev-b", 30)
	if att.SessionID != "sess-1" || att.User != "user-1" || att.DeviceKey != "dev-b" {
		t.Fatalf("confirmed attachment = %+v, want sess-1/user-1/dev-b", att)
	}
	if att.Generation != 2 || att.Since != 30 {
		t.Fatalf("confirmed generation/since = %d/%d, want 2/30", att.Generation, att.Since)
	}

	current, ok := tr.AttachmentOf("sess-1")
	if !ok || current.DeviceKey != "dev-b" || current.Generation != 2 {
		t.Fatalf("attachment after Confirm = %+v/%v, want dev-b at generation 2", current, ok)
	}
	stored, ok := tr.SlipOf(slip.SlipID)
	if !ok || stored.State != impl.SlipConfirmed {
		t.Fatalf("confirmed slip = %+v/%v, want state %q", stored, ok, impl.SlipConfirmed)
	}
	if stats := tr.Stats(); stats.Pending != 0 || stats.Confirmed != 1 || stats.Slips != 1 {
		t.Fatalf("Stats after Confirm = %+v, want one confirmed slip and no pending slip", stats)
	}
}

func TestOldDeviceRejectedAfterSwitch(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 20)
	mustConfirm(t, tr, slip.SlipID, "dev-a", "dev-b", 30)

	if err := tr.Touch("sess-1", "dev-a", 1, 31); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Touch by the old device error = %v, want ErrDeviceMismatch", err)
	}
	if _, err := tr.Begin("sess-1", "dev-a", "dev-c", 32); !errors.Is(err, impl.ErrInitiatorMismatch) {
		t.Fatalf("Begin by the old device error = %v, want ErrInitiatorMismatch", err)
	}
	att, ok := tr.AttachmentOf("sess-1")
	if !ok || att.DeviceKey != "dev-b" || att.Generation != 2 {
		t.Fatalf("attachment after old-device attempts = %+v/%v, want dev-b at generation 2", att, ok)
	}
	if err := tr.Touch("sess-1", "dev-b", 2, 33); err != nil {
		t.Fatalf("Touch by the new device at the new generation failed: %v", err)
	}
}

func TestTouchOnlyMovesGenerationForward(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)

	if err := tr.Touch("sess-1", "dev-a", 1, 11); err != nil {
		t.Fatalf("Touch at the current generation failed: %v", err)
	}
	if err := tr.Touch("sess-1", "dev-a", 2, 12); err != nil {
		t.Fatalf("Touch with the next generation failed: %v", err)
	}
	advanced, ok := tr.AttachmentOf("sess-1")
	if !ok || advanced.Generation != 2 {
		t.Fatalf("attachment after generation advance = %+v/%v, want generation 2", advanced, ok)
	}

	if err := tr.Touch("sess-1", "dev-a", 1, 13); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("Touch with a rolled-back generation error = %v, want ErrDeviceMismatch", err)
	}
	held, ok := tr.AttachmentOf("sess-1")
	if !ok || held.Generation != 2 {
		t.Fatalf("attachment after rolled-back Touch = %+v/%v, want the unchanged generation 2", held, ok)
	}
	if err := tr.Touch("sess-2", "dev-a", 1, 14); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("Touch on an unknown session error = %v, want ErrSessionNotFound", err)
	}
}

func TestSourceDeviceCancelsPendingSlip(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 20)

	if err := tr.Cancel(slip.SlipID, "dev-a", 25); err != nil {
		t.Fatalf("Cancel by the source device failed: %v", err)
	}
	att, ok := tr.AttachmentOf("sess-1")
	if !ok || att.DeviceKey != "dev-a" || att.Generation != 1 {
		t.Fatalf("attachment after Cancel = %+v/%v, want the unchanged dev-a binding", att, ok)
	}
	stored, ok := tr.SlipOf(slip.SlipID)
	if !ok || stored.State != impl.SlipCancelled {
		t.Fatalf("cancelled slip = %+v/%v, want state %q", stored, ok, impl.SlipCancelled)
	}
	if stats := tr.Stats(); stats.Pending != 0 || stats.Cancelled != 1 || stats.Slips != 1 {
		t.Fatalf("Stats after Cancel = %+v, want one cancelled slip and no pending slip", stats)
	}

	if err := tr.Cancel(slip.SlipID, "dev-a", 26); err != nil {
		t.Fatalf("repeated Cancel by the source device failed: %v", err)
	}
	if stats := tr.Stats(); stats.Cancelled != 1 {
		t.Fatalf("Stats after repeated Cancel = %+v, want the slip counted once", stats)
	}
}

func TestSecondConfirmIsConsumed(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 20)
	mustConfirm(t, tr, slip.SlipID, "dev-a", "dev-b", 30)

	if _, err := tr.Confirm(slip.SlipID, "dev-a", "dev-b", 31); !errors.Is(err, impl.ErrSlipConsumed) {
		t.Fatalf("second Confirm error = %v, want ErrSlipConsumed", err)
	}
	att, ok := tr.AttachmentOf("sess-1")
	if !ok || att.DeviceKey != "dev-b" || att.Generation != 2 {
		t.Fatalf("attachment after second Confirm = %+v/%v, want dev-b at generation 2", att, ok)
	}
	if stats := tr.Stats(); stats.Confirmed != 1 {
		t.Fatalf("Stats after second Confirm = %+v, want the slip counted once", stats)
	}
}

func TestExpiredSlipBlocksConfirm(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 100)

	if _, err := tr.Confirm(slip.SlipID, "dev-a", "dev-b", 100000); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm long after the window error = %v, want ErrSlipExpired", err)
	}
	att, ok := tr.AttachmentOf("sess-1")
	if !ok || att.DeviceKey != "dev-a" || att.Generation != 1 {
		t.Fatalf("attachment after expired Confirm = %+v/%v, want the untouched dev-a binding", att, ok)
	}
	stored, ok := tr.SlipOf(slip.SlipID)
	if !ok || stored.State != impl.SlipExpired {
		t.Fatalf("expired slip = %+v/%v, want state %q", stored, ok, impl.SlipExpired)
	}
	if stats := tr.Stats(); stats.Expired != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after expired Confirm = %+v, want one expired slip and no pending slip", stats)
	}
	if _, err := tr.Confirm(slip.SlipID, "dev-a", "dev-b", 100001); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm on an already expired slip error = %v, want ErrSlipExpired", err)
	}
}

func TestExpireCountsPendingSlipsOnce(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 5)
	mustOpen(t, tr, "sess-2", "user-2", "dev-c", 5)
	done := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 10)
	stale := mustBegin(t, tr, "sess-2", "dev-c", "dev-d", 10)
	mustConfirm(t, tr, done.SlipID, "dev-a", "dev-b", 20)

	if expired := tr.Expire(1000); expired != 1 {
		t.Fatalf("Expire = %d, want 1 (only the pending slip)", expired)
	}
	if expired := tr.Expire(2000); expired != 0 {
		t.Fatalf("second Expire = %d, want 0 (final slips are not recounted)", expired)
	}
	stored, ok := tr.SlipOf(stale.SlipID)
	if !ok || stored.State != impl.SlipExpired {
		t.Fatalf("expired slip = %+v/%v, want state %q", stored, ok, impl.SlipExpired)
	}
	att, ok := tr.AttachmentOf("sess-2")
	if !ok || att.DeviceKey != "dev-c" || att.Generation != 1 {
		t.Fatalf("attachment after Expire = %+v/%v, want the untouched dev-c binding", att, ok)
	}
	if stats := tr.Stats(); stats.Expired != 1 || stats.Confirmed != 1 || stats.Pending != 0 || stats.Slips != 2 {
		t.Fatalf("Stats after Expire = %+v, want one expired, one confirmed and no pending slip", stats)
	}
	if _, err := tr.Confirm(stale.SlipID, "dev-c", "dev-d", 2001); !errors.Is(err, impl.ErrSlipExpired) {
		t.Fatalf("Confirm on an expired slip error = %v, want ErrSlipExpired", err)
	}
}

func TestSnapshotRestoreKeepsProofState(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	mustOpen(t, tr, "sess-2", "user-2", "dev-c", 10)
	first := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 20)
	second := mustBegin(t, tr, "sess-2", "dev-c", "dev-d", 20)

	data, err := tr.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	if err := tr.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	kept, ok := tr.AttachmentOf("sess-1")
	if !ok || kept.DeviceKey != "dev-a" || kept.Generation != 1 {
		t.Fatalf("attachment after rejected Restore = %+v/%v, want the untouched dev-a binding", kept, ok)
	}
	stillPending, ok := tr.SlipOf(first.SlipID)
	if !ok || stillPending.State != impl.SlipPending {
		t.Fatalf("slip after rejected Restore = %+v/%v, want the pending slip", stillPending, ok)
	}

	restored := newTransfer(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	recovered, ok := restored.AttachmentOf("sess-1")
	if !ok || recovered.DeviceKey != "dev-a" || recovered.Generation != 1 {
		t.Fatalf("restored attachment = %+v/%v, want dev-a at generation 1", recovered, ok)
	}
	recoveredSlip, ok := restored.SlipOf(first.SlipID)
	if !ok || recoveredSlip.State != impl.SlipPending || recoveredSlip.InitiatorKey != "dev-a" || recoveredSlip.ToKey != "dev-b" {
		t.Fatalf("restored slip = %+v/%v, want the pending dev-a to dev-b slip", recoveredSlip, ok)
	}

	mustConfirm(t, restored, first.SlipID, "dev-a", "dev-b", 30)
	after, ok := restored.AttachmentOf("sess-1")
	if !ok || after.DeviceKey != "dev-b" || after.Generation != 2 {
		t.Fatalf("attachment after restored Confirm = %+v/%v, want dev-b at generation 2", after, ok)
	}
	if _, err := restored.Confirm(first.SlipID, "dev-a", "dev-b", 31); !errors.Is(err, impl.ErrSlipConsumed) {
		t.Fatalf("second Confirm after restore error = %v, want ErrSlipConsumed", err)
	}

	if err := restored.Cancel(second.SlipID, "dev-c", 30); err != nil {
		t.Fatalf("Cancel after restore failed: %v", err)
	}
	secondAtt, ok := restored.AttachmentOf("sess-2")
	if !ok || secondAtt.DeviceKey != "dev-c" || secondAtt.Generation != 1 {
		t.Fatalf("attachment after restored Cancel = %+v/%v, want the unchanged dev-c binding", secondAtt, ok)
	}
	if cancelled, ok := restored.SlipOf(second.SlipID); !ok || cancelled.State != impl.SlipCancelled {
		t.Fatalf("slip after restored Cancel = %+v/%v, want state %q", cancelled, ok, impl.SlipCancelled)
	}
}

func TestConcurrentReadersSeeWholeAttachment(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)
	slip := mustBegin(t, tr, "sess-1", "dev-a", "dev-b", 20)

	type observation struct {
		deviceKey  string
		generation int
	}
	const readers = 8
	const loops = 150
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				att, ok := tr.AttachmentOf("sess-1")
				if !ok {
					out <- observation{}
					continue
				}
				out <- observation{deviceKey: att.DeviceKey, generation: att.Generation}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustConfirm(t, tr, slip.SlipID, "dev-a", "dev-b", 30)
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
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

func TestConcurrentBeginKeepsOneSlip(t *testing.T) {
	tr := newTransfer(t)
	mustOpen(t, tr, "sess-1", "user-1", "dev-a", 10)

	const writers = 8
	start := make(chan struct{})
	ids := make(chan string, writers)
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			slip, err := tr.Begin("sess-1", "dev-a", "dev-b", 20)
			if err != nil {
				errs <- err
				return
			}
			ids <- slip.SlipID
		}()
	}
	close(start)
	wg.Wait()
	close(ids)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Begin failed: %v", err)
	}
	want := ""
	count := 0
	for id := range ids {
		count++
		if want == "" {
			want = id
		}
		if id != want {
			t.Fatalf("concurrent Begin produced slip %q and %q, want one pending slip", want, id)
		}
	}
	if count != writers {
		t.Fatalf("collected %d slips from %d Begin calls", count, writers)
	}
	if stats := tr.Stats(); stats.Slips != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after concurrent Begin = %+v, want one pending slip", stats)
	}
	if stored, ok := tr.SlipOf(want); !ok || stored.State != impl.SlipPending {
		t.Fatalf("stored slip = %+v/%v, want the pending slip %q", stored, ok, want)
	}
}
