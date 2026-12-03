package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-09"
)

func newSentry(t *testing.T, bridgeTicks int) *impl.CredentialDeadlineSentry {
	t.Helper()
	s := impl.NewCredentialDeadlineSentry(bridgeTicks)
	if s == nil {
		t.Fatal("NewCredentialDeadlineSentry returned nil")
	}
	return s
}

func mustRegister(t *testing.T, s *impl.CredentialDeadlineSentry, credentialID, user string, issuedTick, deadlineTick int) {
	t.Helper()
	if err := s.Register(credentialID, user, issuedTick, deadlineTick); err != nil {
		t.Fatalf("Register(%q, %q, %d, %d) failed: %v", credentialID, user, issuedTick, deadlineTick, err)
	}
}

func mustRotate(t *testing.T, s *impl.CredentialDeadlineSentry, credentialID, requestID string, tick int) impl.Generation {
	t.Helper()
	gen, err := s.Rotate(credentialID, requestID, tick)
	if err != nil {
		t.Fatalf("Rotate(%q, %q, %d) failed: %v", credentialID, requestID, tick, err)
	}
	return gen
}

func TestRegisterRejectsInvalidDeadline(t *testing.T) {
	s := newSentry(t, 10)
	cases := []struct {
		credentialID string
		user         string
		issuedTick   int
		deadlineTick int
	}{
		{"", "user-a", 10, 100},
		{"cred-a", "", 10, 100},
		{"cred-a", "user-a", -1, 100},
		{"cred-a", "user-a", 10, -5},
		{"cred-a", "user-a", 100, 50},
	}
	for _, tc := range cases {
		if err := s.Register(tc.credentialID, tc.user, tc.issuedTick, tc.deadlineTick); !errors.Is(err, impl.ErrDeadlineInvalid) {
			t.Fatalf("Register(%q, %q, %d, %d) error = %v, want ErrDeadlineInvalid",
				tc.credentialID, tc.user, tc.issuedTick, tc.deadlineTick, err)
		}
	}
	if _, err := s.DeadlineOf("cred-a"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("DeadlineOf after rejected registrations error = %v, want ErrCredentialNotFound", err)
	}
	if stats := s.Stats(); stats.Active != 0 || stats.Expired != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want no credentials", stats)
	}
}

func TestRegisterEnablesQueriesAndStats(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 100, 2000)

	deadline, err := s.DeadlineOf("cred-a")
	if err != nil {
		t.Fatalf("DeadlineOf(cred-a) failed: %v", err)
	}
	if deadline != 2000 {
		t.Fatalf("DeadlineOf(cred-a) = %d, want 2000", deadline)
	}
	generation, err := s.GenerationOf("cred-a")
	if err != nil {
		t.Fatalf("GenerationOf(cred-a) failed: %v", err)
	}
	if generation != int(impl.GenerationInitial) {
		t.Fatalf("GenerationOf(cred-a) = %d, want %d", generation, impl.GenerationInitial)
	}
	stats := s.Stats()
	if stats.Active != 1 || stats.Expired != 0 || stats.Rotations != 0 {
		t.Fatalf("Stats after Register = %+v, want one active credential and no rotations", stats)
	}
}

func TestUnknownCredentialErrors(t *testing.T) {
	s := newSentry(t, 10)
	if _, err := s.Rotate("missing", "req-1", 100); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Rotate on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if err := s.Authorize("missing", int(impl.GenerationInitial), 100, 100); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Authorize on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if err := s.Revoke("missing", 100); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("Revoke on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := s.DeadlineOf("missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("DeadlineOf on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := s.GenerationOf("missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("GenerationOf on an unknown credential error = %v, want ErrCredentialNotFound", err)
	}
}

func TestRotationKeepsAbsoluteDeadline(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 100, 1000)

	first := mustRotate(t, s, "cred-a", "req-1", 200)
	if first != impl.GenerationInitial+1 {
		t.Fatalf("first rotation generation = %d, want %d", first, impl.GenerationInitial+1)
	}
	if current, err := s.GenerationOf("cred-a"); err != nil || current != int(first) {
		t.Fatalf("GenerationOf after rotation = %d/%v, want %d", current, err, first)
	}
	if deadline, err := s.DeadlineOf("cred-a"); err != nil || deadline != 1000 {
		t.Fatalf("DeadlineOf after rotation = %d/%v, want the untouched 1000", deadline, err)
	}

	second := mustRotate(t, s, "cred-a", "req-2", 300)
	if second == first {
		t.Fatalf("second rotation generation = %d, want a generation past %d", second, first)
	}
	if deadline, err := s.DeadlineOf("cred-a"); err != nil || deadline != 1000 {
		t.Fatalf("DeadlineOf after second rotation = %d/%v, want the untouched 1000", deadline, err)
	}
	if stats := s.Stats(); stats.Rotations != 2 {
		t.Fatalf("Stats after two rotations = %+v, want two successful rotations", stats)
	}
}

func TestGenerationGateRejectsOldAndFuture(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 0, 1000)
	initial, err := s.GenerationOf("cred-a")
	if err != nil {
		t.Fatalf("GenerationOf(cred-a) failed: %v", err)
	}
	current := mustRotate(t, s, "cred-a", "req-1", 100)

	if err := s.Authorize("cred-a", initial, 150, 150); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Authorize with the old generation error = %v, want ErrGenerationStale", err)
	}
	if err := s.Authorize("cred-a", int(current)+1, 150, 150); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Authorize with a future generation error = %v, want ErrGenerationStale", err)
	}
	if err := s.Authorize("cred-a", int(current), 150, 150); err != nil {
		t.Fatalf("Authorize with the current generation failed: %v", err)
	}
	stats := s.Stats()
	if stats.RejectedStale != 2 || stats.Rotations != 1 {
		t.Fatalf("Stats after generation checks = %+v, want two stale rejections and one rotation", stats)
	}
}

func TestRotateAfterDeadlineRejected(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 100, 500)

	if _, err := s.Rotate("cred-a", "req-late", 501); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("Rotate just past the deadline error = %v, want ErrCredentialExpired", err)
	}
	if _, err := s.Rotate("cred-a", "req-later", 700); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("Rotate long past the deadline error = %v, want ErrCredentialExpired", err)
	}
	if current, err := s.GenerationOf("cred-a"); err != nil || current != int(impl.GenerationInitial) {
		t.Fatalf("GenerationOf after late rotations = %d/%v, want %d", current, err, impl.GenerationInitial)
	}
	if deadline, err := s.DeadlineOf("cred-a"); err != nil || deadline != 500 {
		t.Fatalf("DeadlineOf after late rotations = %d/%v, want 500", deadline, err)
	}
	stats := s.Stats()
	if stats.Rotations != 0 || stats.RejectedExpired != 2 {
		t.Fatalf("Stats after late rotations = %+v, want no rotations and two expired rejections", stats)
	}
}

func TestRotateBeforeIssuedTickRejected(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 100, 1000)

	if _, err := s.Rotate("cred-a", "req-early", 99); !errors.Is(err, impl.ErrDeadlineInvalid) {
		t.Fatalf("Rotate before the issuance tick error = %v, want ErrDeadlineInvalid", err)
	}
	if current, err := s.GenerationOf("cred-a"); err != nil || current != int(impl.GenerationInitial) {
		t.Fatalf("GenerationOf after an early rotation = %d/%v, want %d", current, err, impl.GenerationInitial)
	}
	if stats := s.Stats(); stats.Rotations != 0 || stats.RejectedInvalid != 1 {
		t.Fatalf("Stats after an early rotation = %+v, want one invalid rejection", stats)
	}

	if _, err := s.Rotate("cred-a", "req-ok", 100); err != nil {
		t.Fatalf("Rotate at the issuance tick failed: %v", err)
	}
}

func TestRepeatedRotationRequestIsIdempotent(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 100, 5000)

	first := mustRotate(t, s, "cred-a", "req-a", 200)
	again := mustRotate(t, s, "cred-a", "req-a", 300)
	if again != first {
		t.Fatalf("repeated rotation request generation = %d, want the first generation %d", again, first)
	}
	if current, err := s.GenerationOf("cred-a"); err != nil || current != int(first) {
		t.Fatalf("GenerationOf after an idempotent replay = %d/%v, want %d", current, err, first)
	}
	if stats := s.Stats(); stats.Rotations != 1 {
		t.Fatalf("Stats after an idempotent replay = %+v, want one successful rotation", stats)
	}

	second := mustRotate(t, s, "cred-a", "req-b", 400)
	if second == first {
		t.Fatalf("a distinct request generation = %d, want a generation past %d", second, first)
	}
	if stats := s.Stats(); stats.Rotations != 2 {
		t.Fatalf("Stats after a distinct request = %+v, want two successful rotations", stats)
	}
}

func TestConcurrentDistinctRequestsAtSameTick(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 0, 10000)
	initial, err := s.GenerationOf("cred-a")
	if err != nil {
		t.Fatalf("GenerationOf(cred-a) failed: %v", err)
	}

	const tick = 500
	requests := []string{"req-left", "req-right"}
	results := make([]error, len(requests))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range requests {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			_, results[index] = s.Rotate("cred-a", requests[index], tick)
		}(i)
	}
	close(start)
	wg.Wait()

	successes := 0
	conflicts := 0
	for i, err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrRotationConflict):
			conflicts++
		default:
			t.Fatalf("concurrent rotation %q error = %v, want nil or ErrRotationConflict", requests[i], err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent rotations returned %d successes and %d conflicts, want one of each", successes, conflicts)
	}
	if current, err := s.GenerationOf("cred-a"); err != nil || current != initial+1 {
		t.Fatalf("GenerationOf after concurrent rotations = %d/%v, want %d", current, err, initial+1)
	}
	stats := s.Stats()
	if stats.Rotations != 1 || stats.RejectedConflict != 1 {
		t.Fatalf("Stats after concurrent rotations = %+v, want one rotation and one conflict", stats)
	}
}

func TestAuthorizeAfterDeadlineRejected(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 10, 800)

	if err := s.Authorize("cred-a", int(impl.GenerationInitial), 801, 802); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("Authorize just past the deadline error = %v, want ErrCredentialExpired", err)
	}
	current, err := s.GenerationOf("cred-a")
	if err != nil {
		t.Fatalf("GenerationOf(cred-a) failed: %v", err)
	}
	if err := s.Authorize("cred-a", current, 999, 1000); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("Authorize long past the deadline error = %v, want ErrCredentialExpired", err)
	}
	if stats := s.Stats(); stats.RejectedExpired != 2 {
		t.Fatalf("Stats after late authorizations = %+v, want two expired rejections", stats)
	}
}

func TestRevokeInvalidatesEveryGeneration(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 0, 5000)
	rotated := mustRotate(t, s, "cred-a", "req-a", 100)

	if err := s.Revoke("cred-a", 200); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	if err := s.Authorize("cred-a", int(impl.GenerationInitial), 250, 250); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("Authorize with the old generation after Revoke error = %v, want ErrCredentialExpired", err)
	}
	if err := s.Authorize("cred-a", int(rotated), 250, 250); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("Authorize with the current generation after Revoke error = %v, want ErrCredentialExpired", err)
	}
	if _, err := s.Rotate("cred-a", "req-b", 300); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("Rotate after Revoke error = %v, want ErrCredentialExpired", err)
	}
	if err := s.Revoke("cred-a", 400); err != nil {
		t.Fatalf("repeated Revoke failed: %v", err)
	}
	if stats := s.Stats(); stats.Active != 0 {
		t.Fatalf("Stats after Revoke = %+v, want no active credential", stats)
	}
}

func TestExpireCleansAfterBridgeWindow(t *testing.T) {
	s := newSentry(t, 50)
	mustRegister(t, s, "cred-a", "user-a", 10, 100)
	mustRegister(t, s, "cred-b", "user-b", 10, 1000)

	if removed := s.Expire(120); removed != 0 {
		t.Fatalf("Expire inside the bridge window removed %d credentials, want 0", removed)
	}
	if deadline, err := s.DeadlineOf("cred-a"); err != nil || deadline != 100 {
		t.Fatalf("DeadlineOf inside the bridge window = %d/%v, want 100", deadline, err)
	}

	if removed := s.Expire(180); removed != 1 {
		t.Fatalf("Expire past the bridge window removed %d credentials, want 1", removed)
	}
	if _, err := s.DeadlineOf("cred-a"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("DeadlineOf after cleanup error = %v, want ErrCredentialNotFound", err)
	}
	if deadline, err := s.DeadlineOf("cred-b"); err != nil || deadline != 1000 {
		t.Fatalf("DeadlineOf of the untouched credential = %d/%v, want 1000", deadline, err)
	}
	if stats := s.Stats(); stats.Active != 1 {
		t.Fatalf("Stats after cleanup = %+v, want one active credential", stats)
	}
}

func TestSnapshotRestoreKeepsDeadlineAndRequests(t *testing.T) {
	s := newSentry(t, 25)
	mustRegister(t, s, "cred-a", "user-a", 10, 1000)
	mustRegister(t, s, "cred-b", "user-b", 10, 2000)
	rotated := mustRotate(t, s, "cred-a", "req-a", 100)
	if err := s.Revoke("cred-b", 150); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	before := s.Stats()

	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newSentry(t, 999)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := restored.Stats()
	if after != before {
		t.Fatalf("Stats after Restore = %+v, want %+v", after, before)
	}
	if deadline, err := restored.DeadlineOf("cred-a"); err != nil || deadline != 1000 {
		t.Fatalf("restored DeadlineOf(cred-a) = %d/%v, want 1000", deadline, err)
	}
	if current, err := restored.GenerationOf("cred-a"); err != nil || current != int(rotated) {
		t.Fatalf("restored GenerationOf(cred-a) = %d/%v, want %d", current, err, rotated)
	}

	replayed := mustRotate(t, restored, "cred-a", "req-a", 200)
	if replayed != rotated {
		t.Fatalf("restored repeated request generation = %d, want %d", replayed, rotated)
	}
	if err := restored.Authorize("cred-b", int(impl.GenerationInitial), 250, 250); !errors.Is(err, impl.ErrCredentialExpired) {
		t.Fatalf("restored Authorize on the revoked credential error = %v, want ErrCredentialExpired", err)
	}
	next := mustRotate(t, restored, "cred-a", "req-b", 300)
	if next == rotated {
		t.Fatalf("restored next rotation generation = %d, want a generation past %d", next, rotated)
	}
	if deadline, err := restored.DeadlineOf("cred-a"); err != nil || deadline != 1000 {
		t.Fatalf("DeadlineOf after restored rotations = %d/%v, want 1000", deadline, err)
	}
}

func TestRestoreRejectsBadSnapshot(t *testing.T) {
	s := newSentry(t, 10)
	mustRegister(t, s, "cred-a", "user-a", 10, 1000)
	mustRotate(t, s, "cred-a", "req-a", 20)
	before := s.Stats()
	deadlineBefore, err := s.DeadlineOf("cred-a")
	if err != nil {
		t.Fatalf("DeadlineOf(cred-a) failed: %v", err)
	}
	generationBefore, err := s.GenerationOf("cred-a")
	if err != nil {
		t.Fatalf("GenerationOf(cred-a) failed: %v", err)
	}

	payloads := [][]byte{
		{0x00, 0xff, 0x00, 0x01},
		[]byte("not a credential snapshot"),
	}
	for _, payload := range payloads {
		if err := s.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore of %v error = %v, want ErrInvalidSnapshot", payload, err)
		}
	}
	if deadline, err := s.DeadlineOf("cred-a"); err != nil || deadline != deadlineBefore {
		t.Fatalf("DeadlineOf after rejected restores = %d/%v, want %d", deadline, err, deadlineBefore)
	}
	if current, err := s.GenerationOf("cred-a"); err != nil || current != generationBefore {
		t.Fatalf("GenerationOf after rejected restores = %d/%v, want %d", current, err, generationBefore)
	}
	if after := s.Stats(); after != before {
		t.Fatalf("Stats after rejected restores = %+v, want %+v", after, before)
	}
	if _, err := s.Rotate("cred-a", "req-b", 30); err != nil {
		t.Fatalf("Rotate after rejected restores failed: %v", err)
	}
}

func TestConcurrentRotationAndAuthorizationStayConsistent(t *testing.T) {
	s := newSentry(t, 0)
	mustRegister(t, s, "cred-a", "user-a", 0, 100000)
	initial, err := s.GenerationOf("cred-a")
	if err != nil {
		t.Fatalf("GenerationOf(cred-a) failed: %v", err)
	}

	const rotations = 60
	const readers = 4
	const loops = 100

	var failureMu sync.Mutex
	failure := ""
	record := func(message string) {
		failureMu.Lock()
		if failure == "" {
			failure = message
		}
		failureMu.Unlock()
	}

	start := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < rotations; i++ {
			requestID := fmt.Sprintf("req-%02d", i)
			if _, err := s.Rotate("cred-a", requestID, 1000+i); err != nil {
				record(fmt.Sprintf("Rotate(%q) failed: %v", requestID, err))
				return
			}
		}
	}()

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				deadline, err := s.DeadlineOf("cred-a")
				if err != nil {
					record(fmt.Sprintf("DeadlineOf failed: %v", err))
					return
				}
				if deadline != 100000 {
					record(fmt.Sprintf("DeadlineOf = %d, want the unchanged 100000", deadline))
					return
				}
				generation, err := s.GenerationOf("cred-a")
				if err != nil {
					record(fmt.Sprintf("GenerationOf failed: %v", err))
					return
				}
				err = s.Authorize("cred-a", generation, 500, 500)
				if err != nil && !errors.Is(err, impl.ErrGenerationStale) {
					record(fmt.Sprintf("Authorize with generation %d error = %v, want nil or ErrGenerationStale", generation, err))
					return
				}
			}
		}()
	}

	close(start)
	wg.Wait()

	if failure != "" {
		t.Fatal(failure)
	}
	final, err := s.GenerationOf("cred-a")
	if err != nil {
		t.Fatalf("GenerationOf(cred-a) failed: %v", err)
	}
	if final != initial+rotations {
		t.Fatalf("final generation = %d, want %d", final, initial+rotations)
	}
	if stats := s.Stats(); stats.Rotations != rotations {
		t.Fatalf("Stats after concurrent rotations = %+v, want %d rotations", stats, rotations)
	}
	if err := s.Authorize("cred-a", initial, 500, 500); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Authorize with the initial generation at the end error = %v, want ErrGenerationStale", err)
	}
	if err := s.Authorize("cred-a", final, 500, 500); err != nil {
		t.Fatalf("Authorize with the final generation failed: %v", err)
	}
}
