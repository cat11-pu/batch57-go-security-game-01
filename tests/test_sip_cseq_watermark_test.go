package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-18"
)

func newWatermark(t *testing.T) *impl.SipCseqWatermark {
	t.Helper()
	s := impl.NewSipCseqWatermark()
	if s == nil {
		t.Fatal("NewSipCseqWatermark returned nil")
	}
	return s
}

func mustAdmit(t *testing.T, s *impl.SipCseqWatermark, dialogID, dir, method string, cseq uint32) {
	t.Helper()
	if err := s.Admit(dialogID, dir, method, cseq); err != nil {
		t.Fatalf("Admit(%q, %q, %q, %d) failed: %v", dialogID, dir, method, cseq, err)
	}
}

func mustWatermark(t *testing.T, s *impl.SipCseqWatermark, dialogID, dir string) uint32 {
	t.Helper()
	wm, err := s.Watermark(dialogID, dir)
	if err != nil {
		t.Fatalf("Watermark(%q, %q) failed: %v", dialogID, dir, err)
	}
	return wm
}

func TestUnknownDialogIsRefusedWithoutRegistering(t *testing.T) {
	s := newWatermark(t)
	if err := s.Admit("dlg-unknown", impl.DirOut, "BYE", 40); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("Admit on an unknown dialog error = %v, want ErrDialogNotFound", err)
	}
	if _, err := s.Watermark("dlg-unknown", impl.DirOut); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("Watermark on an unknown dialog error = %v, want ErrDialogNotFound", err)
	}
	if err := s.AcceptAck("dlg-unknown", 40); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("AcceptAck on an unknown dialog error = %v, want ErrDialogNotFound", err)
	}
	if _, err := s.LastAck("dlg-unknown"); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("LastAck on an unknown dialog error = %v, want ErrDialogNotFound", err)
	}
	if s.IsTerminated("dlg-unknown") {
		t.Fatal("IsTerminated reports true for a dialog that was never registered")
	}
	if entries := s.Violations("dlg-unknown"); len(entries) != 0 {
		t.Fatalf("Violations on an unknown dialog = %d entries, want none", len(entries))
	}
	if stats := s.Stats(); stats.Dialogs != 0 {
		t.Fatalf("Stats after refused requests = %+v, want no registered dialogs", stats)
	}
}

func TestFirstRequestInEachDirectionSetsWatermark(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 10 {
		t.Fatalf("watermark of the establishing direction = %d, want 10", wm)
	}
	mustAdmit(t, s, "dlg-1", impl.DirIn, impl.MethodInvite, 3)
	if wm := mustWatermark(t, s, "dlg-1", impl.DirIn); wm != 3 {
		t.Fatalf("watermark of the opposite direction = %d, want 3", wm)
	}
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 10 {
		t.Fatalf("watermark of the establishing direction after the opposite one moved = %d, want 10", wm)
	}
}

func TestDuplicateCSeqRejectedWithoutAdvancing(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	if err := s.Admit("dlg-1", impl.DirOut, "BYE", 10); !errors.Is(err, impl.ErrCSeqDuplicate) {
		t.Fatalf("Admit with the current sequence number error = %v, want ErrCSeqDuplicate", err)
	}
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 10 {
		t.Fatalf("watermark after a duplicate = %d, want 10", wm)
	}
	stats := s.Stats()
	if stats.Admitted != 1 || stats.Duplicates != 1 {
		t.Fatalf("Stats after a duplicate = %+v, want one admitted request and one duplicate", stats)
	}
}

func TestBackwardsCSeqRejectedWithoutAdvancing(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	if err := s.Admit("dlg-1", impl.DirOut, "BYE", 9); !errors.Is(err, impl.ErrCSeqBackwards) {
		t.Fatalf("Admit with a lower sequence number error = %v, want ErrCSeqBackwards", err)
	}
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 10 {
		t.Fatalf("watermark after a backwards request = %d, want 10", wm)
	}
	if stats := s.Stats(); stats.Backwards != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats after a backwards request = %+v, want one admitted request and one backwards request", stats)
	}
}

func TestStrictAdvanceAndDirectionIsolation(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	mustAdmit(t, s, "dlg-1", impl.DirOut, "UPDATE", 11)
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 11 {
		t.Fatalf("watermark after a strictly higher request = %d, want 11", wm)
	}
	mustAdmit(t, s, "dlg-1", impl.DirIn, "BYE", 2)
	if wm := mustWatermark(t, s, "dlg-1", impl.DirIn); wm != 2 {
		t.Fatalf("watermark of the opposite direction = %d, want 2", wm)
	}
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 11 {
		t.Fatalf("watermark of the established direction after the opposite one moved = %d, want 11", wm)
	}
	if err := s.Admit("dlg-1", impl.DirIn, "BYE", 1); !errors.Is(err, impl.ErrCSeqBackwards) {
		t.Fatalf("Admit below the opposite direction watermark error = %v, want ErrCSeqBackwards", err)
	}
}

func TestByeAndReinviteShareWatermark(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	mustAdmit(t, s, "dlg-1", impl.DirOut, "BYE", 11)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 12)
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 12 {
		t.Fatalf("watermark after BYE and a new INVITE = %d, want 12", wm)
	}
	if err := s.Admit("dlg-1", impl.DirOut, "BYE", 12); !errors.Is(err, impl.ErrCSeqDuplicate) {
		t.Fatalf("BYE repeating the new INVITE sequence number error = %v, want ErrCSeqDuplicate", err)
	}
	if err := s.Admit("dlg-1", impl.DirOut, impl.MethodInvite, 11); !errors.Is(err, impl.ErrCSeqBackwards) {
		t.Fatalf("INVITE below the shared watermark error = %v, want ErrCSeqBackwards", err)
	}
}

func TestAckMatchesAdmittedInvite(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	if err := s.AcceptAck("dlg-1", 10); err != nil {
		t.Fatalf("AcceptAck for the admitted INVITE failed: %v", err)
	}
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 10 {
		t.Fatalf("watermark after the confirmation = %d, want 10", wm)
	}
	last, err := s.LastAck("dlg-1")
	if err != nil {
		t.Fatalf("LastAck failed: %v", err)
	}
	if last != 10 {
		t.Fatalf("LastAck = %d, want 10", last)
	}
	if err := s.Admit("dlg-1", impl.DirOut, "BYE", 10); !errors.Is(err, impl.ErrCSeqDuplicate) {
		t.Fatalf("Admit with the confirmed sequence number error = %v, want ErrCSeqDuplicate", err)
	}
	if stats := s.Stats(); stats.Acks != 1 {
		t.Fatalf("Stats after one confirmation = %+v, want one accepted confirmation", stats)
	}
}

func TestAckMismatchRejected(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	if err := s.AcceptAck("dlg-1", 12); !errors.Is(err, impl.ErrAckMismatch) {
		t.Fatalf("AcceptAck with a foreign sequence number error = %v, want ErrAckMismatch", err)
	}
	last, err := s.LastAck("dlg-1")
	if err != nil {
		t.Fatalf("LastAck after a refused confirmation failed: %v", err)
	}
	if last != 0 {
		t.Fatalf("LastAck after a refused confirmation = %d, want 0", last)
	}
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 10 {
		t.Fatalf("watermark after a refused confirmation = %d, want 10", wm)
	}
	if stats := s.Stats(); stats.Acks != 0 {
		t.Fatalf("Stats after a refused confirmation = %+v, want no accepted confirmation", stats)
	}
}

func TestAckDoesNotConsumeWatermark(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	if err := s.AcceptAck("dlg-1", 10); err != nil {
		t.Fatalf("AcceptAck for the admitted INVITE failed: %v", err)
	}
	mustAdmit(t, s, "dlg-1", impl.DirOut, "BYE", 11)
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 11 {
		t.Fatalf("watermark after the request following the confirmation = %d, want 11", wm)
	}
	if err := s.Admit("dlg-1", impl.DirOut, "BYE", 10); !errors.Is(err, impl.ErrCSeqBackwards) {
		t.Fatalf("Admit below the advanced watermark error = %v, want ErrCSeqBackwards", err)
	}
}

func TestTerminateBlocksResetAndReportsTerminated(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	mustAdmit(t, s, "dlg-1", impl.DirOut, "BYE", 11)
	if err := s.Terminate("dlg-1"); err != nil {
		t.Fatalf("Terminate failed: %v", err)
	}
	if !s.IsTerminated("dlg-1") {
		t.Fatal("IsTerminated reports false after Terminate")
	}
	if err := s.Reset("dlg-1"); !errors.Is(err, impl.ErrDialogTerminated) {
		t.Fatalf("Reset on a terminated dialog error = %v, want ErrDialogTerminated", err)
	}
	if err := s.Terminate("dlg-unknown"); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("Terminate on an unknown dialog error = %v, want ErrDialogNotFound", err)
	}
	stats := s.Stats()
	if stats.Dialogs != 1 || stats.Active != 0 || stats.Terminated != 1 {
		t.Fatalf("Stats after Terminate = %+v, want one terminated dialog and none active", stats)
	}
}

func TestResetClearsBothDirections(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	mustAdmit(t, s, "dlg-1", impl.DirOut, "BYE", 12)
	mustAdmit(t, s, "dlg-1", impl.DirIn, impl.MethodInvite, 4)
	if err := s.Reset("dlg-1"); err != nil {
		t.Fatalf("Reset on an active dialog failed: %v", err)
	}
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 0 {
		t.Fatalf("watermark of the established direction after Reset = %d, want 0", wm)
	}
	if wm := mustWatermark(t, s, "dlg-1", impl.DirIn); wm != 0 {
		t.Fatalf("watermark of the opposite direction after Reset = %d, want 0", wm)
	}
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 1)
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 1 {
		t.Fatalf("watermark after the first request following Reset = %d, want 1", wm)
	}
	if err := s.Reset("dlg-unknown"); !errors.Is(err, impl.ErrDialogNotFound) {
		t.Fatalf("Reset on an unknown dialog error = %v, want ErrDialogNotFound", err)
	}
}

func TestConcurrentAdmitOnlyOneAdvances(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)

	const workers = 16
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- s.Admit("dlg-1", impl.DirOut, "BYE", 11)
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	accepted := 0
	duplicates := 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrCSeqDuplicate):
			duplicates++
		default:
			t.Fatalf("concurrent Admit error = %v, want nil or ErrCSeqDuplicate", err)
		}
	}
	if accepted != 1 || duplicates != workers-1 {
		t.Fatalf("concurrent Admit accepted %d and refused %d duplicates, want 1 and %d", accepted, duplicates, workers-1)
	}
	if wm := mustWatermark(t, s, "dlg-1", impl.DirOut); wm != 11 {
		t.Fatalf("watermark after concurrent admission = %d, want 11", wm)
	}
	if stats := s.Stats(); stats.Admitted != 2 || stats.Duplicates != workers-1 {
		t.Fatalf("Stats after concurrent admission = %+v, want %d admitted requests", stats, 2)
	}
}

func TestSnapshotRestoreContinuesAdmission(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 10)
	if err := s.AcceptAck("dlg-1", 10); err != nil {
		t.Fatalf("AcceptAck for the admitted INVITE failed: %v", err)
	}
	mustAdmit(t, s, "dlg-1", impl.DirOut, "BYE", 11)
	mustAdmit(t, s, "dlg-1", impl.DirIn, impl.MethodInvite, 5)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newWatermark(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if wm := mustWatermark(t, restored, "dlg-1", impl.DirOut); wm != 11 {
		t.Fatalf("restored watermark of the established direction = %d, want 11", wm)
	}
	if wm := mustWatermark(t, restored, "dlg-1", impl.DirIn); wm != 5 {
		t.Fatalf("restored watermark of the opposite direction = %d, want 5", wm)
	}
	last, err := restored.LastAck("dlg-1")
	if err != nil || last != 10 {
		t.Fatalf("restored LastAck = %d/%v, want 10 with no error", last, err)
	}
	mustAdmit(t, restored, "dlg-1", impl.DirOut, impl.MethodInvite, 12)
	if wm := mustWatermark(t, restored, "dlg-1", impl.DirOut); wm != 12 {
		t.Fatalf("watermark after admission on the restored table = %d, want 12", wm)
	}
	if err := restored.Admit("dlg-1", impl.DirOut, "BYE", 11); !errors.Is(err, impl.ErrCSeqBackwards) {
		t.Fatalf("Admit below the restored watermark error = %v, want ErrCSeqBackwards", err)
	}

	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if wm := mustWatermark(t, restored, "dlg-1", impl.DirOut); wm != 12 {
		t.Fatalf("watermark after a refused restore = %d, want 12", wm)
	}
}

func TestSnapshotRestoreKeepsTermination(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-1", impl.DirOut, impl.MethodInvite, 7)
	mustAdmit(t, s, "dlg-1", impl.DirIn, "BYE", 2)
	if err := s.Terminate("dlg-1"); err != nil {
		t.Fatalf("Terminate failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWatermark(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restored.IsTerminated("dlg-1") {
		t.Fatal("restored dialog is not terminated")
	}
	if err := restored.Reset("dlg-1"); !errors.Is(err, impl.ErrDialogTerminated) {
		t.Fatalf("Reset on the restored terminated dialog error = %v, want ErrDialogTerminated", err)
	}
	if stats := restored.Stats(); stats.Terminated != 1 || stats.Active != 0 {
		t.Fatalf("Stats after restoring a terminated dialog = %+v, want one terminated dialog and none active", stats)
	}
}

func TestDialogsAreIndependent(t *testing.T) {
	s := newWatermark(t)
	mustAdmit(t, s, "dlg-a", impl.DirOut, impl.MethodInvite, 1)
	mustAdmit(t, s, "dlg-b", impl.DirOut, impl.MethodInvite, 5)
	if err := s.Admit("dlg-b", impl.DirOut, "BYE", 1); !errors.Is(err, impl.ErrCSeqBackwards) {
		t.Fatalf("Admit below dlg-b's watermark error = %v, want ErrCSeqBackwards", err)
	}
	if err := s.Terminate("dlg-a"); err != nil {
		t.Fatalf("Terminate(dlg-a) failed: %v", err)
	}
	mustAdmit(t, s, "dlg-b", impl.DirOut, "BYE", 6)
	if wm := mustWatermark(t, s, "dlg-b", impl.DirOut); wm != 6 {
		t.Fatalf("watermark of dlg-b after terminating dlg-a = %d, want 6", wm)
	}
	stats := s.Stats()
	if stats.Dialogs != 2 || stats.Active != 1 || stats.Terminated != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats across two dialogs = %+v, want two dialogs, one active, one terminated and three admitted requests", stats)
	}
}
