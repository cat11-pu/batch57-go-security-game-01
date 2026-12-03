package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-13"
)

func newGate(t *testing.T) *impl.DeliveryWindowGate {
	t.Helper()
	g := impl.NewDeliveryWindowGate()
	if g == nil {
		t.Fatal("NewDeliveryWindowGate returned nil")
	}
	return g
}

func mustOpen(t *testing.T, g *impl.DeliveryWindowGate, taskID string, openTick, closeTick, graceTicks int) {
	t.Helper()
	if err := g.OpenTask(taskID, openTick, closeTick, graceTicks); err != nil {
		t.Fatalf("OpenTask(%q, %d, %d, %d) failed: %v", taskID, openTick, closeTick, graceTicks, err)
	}
}

func mustAttach(t *testing.T, g *impl.DeliveryWindowGate, taskID, code, haulID, seal string) {
	t.Helper()
	if err := g.AttachCode(taskID, code, haulID, seal); err != nil {
		t.Fatalf("AttachCode(%q, %q, %q, %q) failed: %v", taskID, code, haulID, seal, err)
	}
}

func mustArrive(t *testing.T, g *impl.DeliveryWindowGate, taskID string, tick int) {
	t.Helper()
	if err := g.Arrive(taskID, tick); err != nil {
		t.Fatalf("Arrive(%q, %d) failed: %v", taskID, tick, err)
	}
}

func mustSubmit(t *testing.T, g *impl.DeliveryWindowGate, taskID, code string, tick int) impl.DeliveryResult {
	t.Helper()
	res, err := g.SubmitCode(taskID, code, tick)
	if err != nil {
		t.Fatalf("SubmitCode(%q, %q, %d) failed: %v", taskID, code, tick, err)
	}
	return res
}

func mustState(t *testing.T, g *impl.DeliveryWindowGate, taskID string) impl.DeliveryState {
	t.Helper()
	st, err := g.DeliveryState(taskID)
	if err != nil {
		t.Fatalf("DeliveryState(%q) failed: %v", taskID, err)
	}
	return st
}

func mustGrace(t *testing.T, g *impl.DeliveryWindowGate, taskID string) int {
	t.Helper()
	left, err := g.GraceLeft(taskID)
	if err != nil {
		t.Fatalf("GraceLeft(%q) failed: %v", taskID, err)
	}
	return left
}

func TestOpenTaskValidatesWindowAndRejectsDuplicate(t *testing.T) {
	g := newGate(t)
	if err := g.OpenTask("", 10, 20, 0); !errors.Is(err, impl.ErrInvalidTask) {
		t.Fatalf("OpenTask with a blank task number error = %v, want ErrInvalidTask", err)
	}
	if err := g.OpenTask("t-open", 20, 20, 0); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("OpenTask with equal window bounds error = %v, want ErrInvalidWindow", err)
	}
	if err := g.OpenTask("t-open", 30, 20, 0); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("OpenTask with reversed window bounds error = %v, want ErrInvalidWindow", err)
	}
	if err := g.OpenTask("t-open", 10, 20, -1); !errors.Is(err, impl.ErrInvalidWindow) {
		t.Fatalf("OpenTask with a negative grace error = %v, want ErrInvalidWindow", err)
	}

	mustOpen(t, g, "t-open", 10, 20, 2)
	if err := g.OpenTask("t-open", 50, 60, 9); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("reopening the same task error = %v, want ErrTaskExists", err)
	}
	if st := mustState(t, g, "t-open"); st != impl.DeliveryScheduled {
		t.Fatalf("state after a rejected reopen = %q, want %q", st, impl.DeliveryScheduled)
	}
	mustOpen(t, g, "t-other", 30, 40, 0)
	stats := g.Stats()
	if stats.Tasks != 2 || stats.Waiting != 0 || stats.Open != 0 || stats.Delivered != 0 || stats.Failed != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats after opening two tasks = %+v, want two scheduled tasks and no counters", stats)
	}
}

func TestArriveBeforeWindowEntersWaiting(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-early", 100, 120, 5)
	mustAttach(t, g, "t-early", "code-early", "haul-east", "seal-a")
	mustArrive(t, g, "t-early", 97)
	if st := mustState(t, g, "t-early"); st != impl.DeliveryWaiting {
		t.Fatalf("state after an early arrival = %q, want %q", st, impl.DeliveryWaiting)
	}
	stats := g.Stats()
	if stats.Tasks != 1 || stats.Waiting != 1 || stats.Open != 0 || stats.Delivered != 0 {
		t.Fatalf("Stats after an early arrival = %+v, want one waiting task and no delivery", stats)
	}
	if left := mustGrace(t, g, "t-early"); left <= 0 {
		t.Fatalf("GraceLeft before the window opened = %d, want a positive grace", left)
	}
}

func TestTickWindowIgnoresBackwardAndRepeatedTicks(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-tick", 700, 720, 3)
	mustAttach(t, g, "t-tick", "code-tick", "haul-west", "seal-b")
	mustArrive(t, g, "t-tick", 695)
	if st := mustState(t, g, "t-tick"); st != impl.DeliveryWaiting {
		t.Fatalf("state before the window opened = %q, want %q", st, impl.DeliveryWaiting)
	}

	g.TickWindow(705)
	if st := mustState(t, g, "t-tick"); st != impl.DeliveryOpen {
		t.Fatalf("state after advancing into the window = %q, want %q", st, impl.DeliveryOpen)
	}
	if stats := g.Stats(); stats.Waiting != 1 || stats.Open != 1 || stats.Failed != 0 {
		t.Fatalf("Stats after entering the window = %+v, want one waiting count and one open count", stats)
	}

	g.TickWindow(690)
	if st := mustState(t, g, "t-tick"); st != impl.DeliveryOpen {
		t.Fatalf("state after a backward tick = %q, want %q", st, impl.DeliveryOpen)
	}
	if stats := g.Stats(); stats.Waiting != 1 || stats.Open != 1 || stats.Failed != 0 {
		t.Fatalf("Stats after a backward tick = %+v, want no change", stats)
	}

	g.TickWindow(705)
	if stats := g.Stats(); stats.Open != 1 || stats.Failed != 0 {
		t.Fatalf("Stats after repeating the current tick = %+v, want idempotent counters", stats)
	}

	g.TickWindow(750)
	if st := mustState(t, g, "t-tick"); st != impl.DeliveryFailed {
		t.Fatalf("state after the grace was exhausted = %q, want %q", st, impl.DeliveryFailed)
	}
	if stats := g.Stats(); stats.Failed != 1 {
		t.Fatalf("Stats after the grace was exhausted = %+v, want one failed task", stats)
	}

	g.TickWindow(750)
	if stats := g.Stats(); stats.Failed != 1 {
		t.Fatalf("Stats after repeating the exhausting tick = %+v, want the failed count to stay one", stats)
	}

	g.TickWindow(740)
	if st := mustState(t, g, "t-tick"); st != impl.DeliveryFailed {
		t.Fatalf("state after a backward tick on a failed task = %q, want %q", st, impl.DeliveryFailed)
	}
	if stats := g.Stats(); stats.Failed != 1 {
		t.Fatalf("Stats after a backward tick on a failed task = %+v, want the failed count to stay one", stats)
	}
}

func TestSubmitInsideWindowDeliversOnce(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-box", 1300, 1320, 4)
	mustAttach(t, g, "t-box", "code-box", "haul-north", "seal-c")
	mustArrive(t, g, "t-box", 1305)

	res := mustSubmit(t, g, "t-box", "code-box", 1310)
	want := impl.DeliveryResult{
		TaskID:        "t-box",
		Code:          "code-box",
		HaulID:        "haul-north",
		Seal:          "seal-c",
		DeliveredTick: 1310,
		State:         impl.DeliveryDelivered,
	}
	if res != want {
		t.Fatalf("delivery result = %+v, want %+v", res, want)
	}
	if st := mustState(t, g, "t-box"); st != impl.DeliveryDelivered {
		t.Fatalf("state after a delivery = %q, want %q", st, impl.DeliveryDelivered)
	}
	stats := g.Stats()
	if stats.Tasks != 1 || stats.Open != 1 || stats.Delivered != 1 || stats.Failed != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats after a delivery = %+v, want one open count and one delivery", stats)
	}
}

func TestEarlyArrivalDeliversAfterWindowOpens(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-wait", 500, 520, 2)
	mustAttach(t, g, "t-wait", "code-wait", "haul-south", "seal-d")
	mustArrive(t, g, "t-wait", 495)
	if st := mustState(t, g, "t-wait"); st != impl.DeliveryWaiting {
		t.Fatalf("state after arriving early = %q, want %q", st, impl.DeliveryWaiting)
	}

	g.TickWindow(502)
	if st := mustState(t, g, "t-wait"); st != impl.DeliveryOpen {
		t.Fatalf("state after the window opened = %q, want %q", st, impl.DeliveryOpen)
	}
	res := mustSubmit(t, g, "t-wait", "code-wait", 502)
	if res.TaskID != "t-wait" || res.DeliveredTick != 502 || res.State != impl.DeliveryDelivered {
		t.Fatalf("delivery after an early arrival = %+v, want a delivery at tick 502", res)
	}
	stats := g.Stats()
	if stats.Waiting != 1 || stats.Open != 1 || stats.Delivered != 1 {
		t.Fatalf("Stats after an early arrival delivered = %+v, want waiting, open and delivered counts", stats)
	}
}

func TestSubmitBeforeOpenReturnsTooEarly(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-early-submit", 600, 620, 2)
	mustAttach(t, g, "t-early-submit", "code-early-submit", "haul-east", "seal-e")
	mustArrive(t, g, "t-early-submit", 597)

	if _, err := g.SubmitCode("t-early-submit", "code-early-submit", 598); !errors.Is(err, impl.ErrTooEarly) {
		t.Fatalf("submission before the window opened error = %v, want ErrTooEarly", err)
	}
	if st := mustState(t, g, "t-early-submit"); st != impl.DeliveryWaiting {
		t.Fatalf("state after a too early submission = %q, want %q", st, impl.DeliveryWaiting)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Delivered != 0 {
		t.Fatalf("Stats after a too early submission = %+v, want one rejected and no delivery", stats)
	}

	g.TickWindow(601)
	res := mustSubmit(t, g, "t-early-submit", "code-early-submit", 601)
	if res.DeliveredTick != 601 || res.State != impl.DeliveryDelivered {
		t.Fatalf("delivery after the rejected early attempt = %+v, want a delivery at tick 601", res)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Delivered != 1 {
		t.Fatalf("Stats after the retried submission = %+v, want one rejected and one delivery", stats)
	}
}

func TestDuplicateSubmitReturnsFirstResult(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-dup", 1400, 1420, 4)
	mustAttach(t, g, "t-dup", "code-dup", "haul-north", "seal-f")
	mustArrive(t, g, "t-dup", 1405)

	first := mustSubmit(t, g, "t-dup", "code-dup", 1410)
	second := mustSubmit(t, g, "t-dup", "code-dup", 1412)
	if second != first {
		t.Fatalf("repeated submission = %+v, want the first result %+v", second, first)
	}
	late := mustSubmit(t, g, "t-dup", "code-dup", 1430)
	if late != first {
		t.Fatalf("repeated submission after the window = %+v, want the first result %+v", late, first)
	}
	if stats := g.Stats(); stats.Delivered != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats after repeated submissions = %+v, want one delivery and no rejection", stats)
	}
	if st := mustState(t, g, "t-dup"); st != impl.DeliveryDelivered {
		t.Fatalf("state after repeated submissions = %q, want %q", st, impl.DeliveryDelivered)
	}
}

func TestUsedCodeRejectedForOtherTask(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-first", 900, 920, 2)
	mustAttach(t, g, "t-first", "code-first", "haul-one", "seal-g")
	mustArrive(t, g, "t-first", 903)
	mustSubmit(t, g, "t-first", "code-first", 905)

	mustOpen(t, g, "t-second", 900, 920, 2)
	mustAttach(t, g, "t-second", "code-second", "haul-one", "seal-g")
	mustArrive(t, g, "t-second", 903)

	if _, err := g.SubmitCode("t-second", "code-first", 906); !errors.Is(err, impl.ErrCodeUsed) {
		t.Fatalf("submission of a redeemed code by another task error = %v, want ErrCodeUsed", err)
	}
	if st := mustState(t, g, "t-second"); st != impl.DeliveryOpen {
		t.Fatalf("state of the second task after the rejected code = %q, want %q", st, impl.DeliveryOpen)
	}
	res := mustSubmit(t, g, "t-second", "code-second", 907)
	if res.TaskID != "t-second" {
		t.Fatalf("delivery of the second task = %+v, want task t-second", res)
	}
	if stats := g.Stats(); stats.Delivered != 2 {
		t.Fatalf("Stats after two separate deliveries = %+v, want two deliveries", stats)
	}
}

func TestCodeMismatchDoesNotConsumeCode(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-a", 1000, 1020, 2)
	mustAttach(t, g, "t-a", "code-a", "haul-a", "seal-h")
	mustArrive(t, g, "t-a", 1003)
	mustOpen(t, g, "t-b", 1000, 1020, 2)
	mustAttach(t, g, "t-b", "code-b", "haul-b", "seal-i")
	mustArrive(t, g, "t-b", 1003)

	if _, err := g.SubmitCode("t-b", "code-a", 1004); !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("submission of another task's code error = %v, want ErrCodeMismatch", err)
	}
	if _, err := g.SubmitCode("t-b", "code-ghost", 1004); !errors.Is(err, impl.ErrCodeMismatch) {
		t.Fatalf("submission of an unknown code error = %v, want ErrCodeMismatch", err)
	}
	if st := mustState(t, g, "t-b"); st != impl.DeliveryOpen {
		t.Fatalf("state after mismatched codes = %q, want %q", st, impl.DeliveryOpen)
	}
	if stats := g.Stats(); stats.Delivered != 0 {
		t.Fatalf("Stats after mismatched codes = %+v, want no delivery", stats)
	}

	res := mustSubmit(t, g, "t-b", "code-b", 1005)
	if res.Code != "code-b" || res.TaskID != "t-b" {
		t.Fatalf("delivery with the bound code = %+v, want code-b on t-b", res)
	}
	if st := mustState(t, g, "t-a"); st != impl.DeliveryOpen {
		t.Fatalf("state of the untouched first task = %q, want %q", st, impl.DeliveryOpen)
	}
}

func TestAttachCodeRejectsUnknownHaulAndSealMismatch(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-bind", 1100, 1120, 2)
	mustAttach(t, g, "t-bind", "code-bind", "haul-core", "seal-core")

	if err := g.AttachCode("t-bind", "code-bind", "haul-core", "seal-core"); err != nil {
		t.Fatalf("repeating the same binding failed: %v", err)
	}
	if err := g.AttachCode("t-bind", "code-bind", "haul-other", "seal-core"); !errors.Is(err, impl.ErrHaulUnknown) {
		t.Fatalf("rebinding a code to another haul error = %v, want ErrHaulUnknown", err)
	}
	if err := g.AttachCode("t-bind", "code-bind", "haul-core", "seal-other"); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("rebinding a code to another seal error = %v, want ErrSealMismatch", err)
	}
	if err := g.AttachCode("t-bind", "code-extra", "haul-other", "seal-core"); !errors.Is(err, impl.ErrHaulUnknown) {
		t.Fatalf("binding a second code to an unknown haul error = %v, want ErrHaulUnknown", err)
	}
	if err := g.AttachCode("t-bind", "code-extra", "haul-core", "seal-other"); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("binding a second code to another seal error = %v, want ErrSealMismatch", err)
	}
	if err := g.AttachCode("t-bind", "", "haul-core", "seal-core"); !errors.Is(err, impl.ErrInvalidCode) {
		t.Fatalf("binding a blank code error = %v, want ErrInvalidCode", err)
	}
	if err := g.AttachCode("t-ghost", "code-ghost", "haul-core", "seal-core"); !errors.Is(err, impl.ErrTaskUnknown) {
		t.Fatalf("binding a code to an unknown task error = %v, want ErrTaskUnknown", err)
	}

	mustArrive(t, g, "t-bind", 1103)
	res := mustSubmit(t, g, "t-bind", "code-bind", 1105)
	if res.HaulID != "haul-core" || res.Seal != "seal-core" {
		t.Fatalf("delivery binding = %+v, want haul-core and seal-core", res)
	}
}

func TestGraceAcceptsThenClosesAfterExhaustion(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-grace", 200, 210, 3)
	mustAttach(t, g, "t-grace", "code-grace", "haul-g", "seal-g")
	mustArrive(t, g, "t-grace", 203)

	g.TickWindow(212)
	if st := mustState(t, g, "t-grace"); st != impl.DeliveryOpen {
		t.Fatalf("state inside the grace segment = %q, want %q", st, impl.DeliveryOpen)
	}
	res := mustSubmit(t, g, "t-grace", "code-grace", 212)
	if res.DeliveredTick != 212 || res.State != impl.DeliveryDelivered {
		t.Fatalf("delivery inside the grace segment = %+v, want a delivery at tick 212", res)
	}

	mustOpen(t, g, "t-late", 300, 310, 3)
	mustAttach(t, g, "t-late", "code-late", "haul-l", "seal-l")
	mustArrive(t, g, "t-late", 303)
	g.TickWindow(316)
	if st := mustState(t, g, "t-late"); st != impl.DeliveryFailed {
		t.Fatalf("state after the grace was exhausted = %q, want %q", st, impl.DeliveryFailed)
	}
	if left := mustGrace(t, g, "t-late"); left != 0 {
		t.Fatalf("GraceLeft after the grace was exhausted = %d, want 0", left)
	}
	if _, err := g.SubmitCode("t-late", "code-late", 316); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("submission after the grace was exhausted error = %v, want ErrWindowClosed", err)
	}
	stats := g.Stats()
	if stats.Delivered != 1 || stats.Failed != 1 {
		t.Fatalf("Stats after one delivery and one exhaustion = %+v, want both counts at one", stats)
	}
}

func TestFinishedAndUnarrivedTasksRejectFailure(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-done", 800, 820, 2)
	mustAttach(t, g, "t-done", "code-done", "haul-d", "seal-d")
	mustAttach(t, g, "t-done", "code-spare", "haul-d", "seal-d")
	mustArrive(t, g, "t-done", 803)
	mustSubmit(t, g, "t-done", "code-done", 805)

	if _, err := g.SubmitCode("t-done", "code-spare", 806); !errors.Is(err, impl.ErrTaskFinished) {
		t.Fatalf("submission of a spare code on a delivered task error = %v, want ErrTaskFinished", err)
	}
	if err := g.FailTask("t-done"); err != nil {
		t.Fatalf("FailTask on a delivered task failed: %v", err)
	}
	if st := mustState(t, g, "t-done"); st != impl.DeliveryDelivered {
		t.Fatalf("state after FailTask on a delivered task = %q, want %q", st, impl.DeliveryDelivered)
	}

	mustOpen(t, g, "t-unarrived", 830, 850, 2)
	if err := g.FailTask("t-unarrived"); !errors.Is(err, impl.ErrNotArrived) {
		t.Fatalf("FailTask on a task without an arrival record error = %v, want ErrNotArrived", err)
	}
	if st := mustState(t, g, "t-unarrived"); st != impl.DeliveryScheduled {
		t.Fatalf("state after a rejected FailTask = %q, want %q", st, impl.DeliveryScheduled)
	}

	mustOpen(t, g, "t-failed", 860, 880, 2)
	mustAttach(t, g, "t-failed", "code-failed", "haul-f", "seal-f")
	mustArrive(t, g, "t-failed", 863)
	if err := g.FailTask("t-failed"); err != nil {
		t.Fatalf("FailTask on an open task failed: %v", err)
	}
	if err := g.FailTask("t-failed"); err != nil {
		t.Fatalf("repeated FailTask failed: %v", err)
	}
	if st := mustState(t, g, "t-failed"); st != impl.DeliveryFailed {
		t.Fatalf("state after FailTask = %q, want %q", st, impl.DeliveryFailed)
	}
	if _, err := g.SubmitCode("t-failed", "code-failed", 865); !errors.Is(err, impl.ErrTaskFinished) {
		t.Fatalf("submission on a failed task error = %v, want ErrTaskFinished", err)
	}
	stats := g.Stats()
	if stats.Delivered != 1 || stats.Failed != 1 {
		t.Fatalf("Stats after one delivery and one failure = %+v, want both counts at one", stats)
	}
}

func TestGraceLeftIsZeroForEndedAndUnarrived(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-none", 1200, 1220, 4)
	if left := mustGrace(t, g, "t-none"); left != 0 {
		t.Fatalf("GraceLeft of a task without an arrival record = %d, want 0", left)
	}

	mustOpen(t, g, "t-delivered", 1200, 1220, 4)
	mustAttach(t, g, "t-delivered", "code-delivered", "haul-x", "seal-x")
	mustArrive(t, g, "t-delivered", 1203)
	mustSubmit(t, g, "t-delivered", "code-delivered", 1205)
	if left := mustGrace(t, g, "t-delivered"); left != 0 {
		t.Fatalf("GraceLeft of a delivered task = %d, want 0", left)
	}

	mustOpen(t, g, "t-stopped", 1200, 1220, 4)
	mustAttach(t, g, "t-stopped", "code-stopped", "haul-y", "seal-y")
	mustArrive(t, g, "t-stopped", 1203)
	if err := g.FailTask("t-stopped"); err != nil {
		t.Fatalf("FailTask failed: %v", err)
	}
	if left := mustGrace(t, g, "t-stopped"); left != 0 {
		t.Fatalf("GraceLeft of a failed task = %d, want 0", left)
	}

	mustOpen(t, g, "t-open", 1200, 1220, 6)
	mustAttach(t, g, "t-open", "code-open", "haul-z", "seal-z")
	mustArrive(t, g, "t-open", 1203)
	g.TickWindow(1223)
	if st := mustState(t, g, "t-open"); st != impl.DeliveryOpen {
		t.Fatalf("state inside the grace segment = %q, want %q", st, impl.DeliveryOpen)
	}
	if left := mustGrace(t, g, "t-open"); left != 4 {
		t.Fatalf("GraceLeft inside the grace segment = %d, want 4", left)
	}
	g.TickWindow(1230)
	if st := mustState(t, g, "t-open"); st != impl.DeliveryFailed {
		t.Fatalf("state after the grace was exhausted = %q, want %q", st, impl.DeliveryFailed)
	}
	if left := mustGrace(t, g, "t-open"); left != 0 {
		t.Fatalf("GraceLeft after the grace was exhausted = %d, want 0", left)
	}
}

func TestSnapshotRestoreKeepsWindowAndCodeState(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-snap", 1200, 1220, 6)
	mustAttach(t, g, "t-snap", "code-snap", "haul-snap", "seal-snap")
	mustArrive(t, g, "t-snap", 1203)
	g.TickWindow(1223)
	if st := mustState(t, g, "t-snap"); st != impl.DeliveryOpen {
		t.Fatalf("state before the snapshot = %q, want %q", st, impl.DeliveryOpen)
	}
	if left := mustGrace(t, g, "t-snap"); left != 4 {
		t.Fatalf("GraceLeft before the snapshot = %d, want 4", left)
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	res := mustSubmit(t, g, "t-snap", "code-snap", 1224)
	if res.DeliveredTick != 1224 || res.State != impl.DeliveryDelivered {
		t.Fatalf("delivery before the restore = %+v, want a delivery at tick 1224", res)
	}

	if err := g.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if st := mustState(t, g, "t-snap"); st != impl.DeliveryDelivered {
		t.Fatalf("state after a rejected restore = %q, want %q", st, impl.DeliveryDelivered)
	}
	if left := mustGrace(t, g, "t-snap"); left != 0 {
		t.Fatalf("GraceLeft after a rejected restore = %d, want 0", left)
	}
	if stats := g.Stats(); stats.Delivered != 1 {
		t.Fatalf("Stats after a rejected restore = %+v, want one delivery", stats)
	}

	if err := g.Restore([]byte("{}")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty object error = %v, want ErrInvalidSnapshot", err)
	}
	if st := mustState(t, g, "t-snap"); st != impl.DeliveryDelivered {
		t.Fatalf("state after an empty restore = %q, want %q", st, impl.DeliveryDelivered)
	}

	restored := newGate(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore of a snapshot failed: %v", err)
	}
	if st := mustState(t, restored, "t-snap"); st != impl.DeliveryOpen {
		t.Fatalf("restored state = %q, want %q", st, impl.DeliveryOpen)
	}
	if left := mustGrace(t, restored, "t-snap"); left != 4 {
		t.Fatalf("restored GraceLeft = %d, want 4", left)
	}
	stats := restored.Stats()
	if stats.Tasks != 1 || stats.Open != 1 || stats.Waiting != 0 || stats.Delivered != 0 || stats.Failed != 0 || stats.Rejected != 0 {
		t.Fatalf("restored Stats = %+v, want the snapshot counters", stats)
	}

	res = mustSubmit(t, restored, "t-snap", "code-snap", 1225)
	if res.DeliveredTick != 1225 || res.State != impl.DeliveryDelivered {
		t.Fatalf("delivery after the restore = %+v, want a delivery at tick 1225", res)
	}
	if stats := restored.Stats(); stats.Delivered != 1 {
		t.Fatalf("restored Stats after a delivery = %+v, want one delivery", stats)
	}
}

func TestConcurrentSubmitsDeliverOnce(t *testing.T) {
	g := newGate(t)
	mustOpen(t, g, "t-race", 1500, 1520, 4)
	mustAttach(t, g, "t-race", "code-race", "haul-race", "seal-race")
	mustArrive(t, g, "t-race", 1505)

	const workers = 16
	type outcome struct {
		res impl.DeliveryResult
		err error
	}
	out := make([]outcome, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			out[i].res, out[i].err = g.SubmitCode("t-race", "code-race", 1510)
		}(i)
	}
	close(start)
	wg.Wait()

	first := out[0].res
	for i, item := range out {
		if item.err != nil {
			t.Fatalf("concurrent SubmitCode #%d failed: %v", i, item.err)
		}
		if item.res != first {
			t.Fatalf("concurrent SubmitCode #%d = %+v, want the first result %+v", i, item.res, first)
		}
	}
	if first.TaskID != "t-race" || first.DeliveredTick != 1510 || first.State != impl.DeliveryDelivered {
		t.Fatalf("concurrent delivery result = %+v, want a delivery of t-race at tick 1510", first)
	}
	if stats := g.Stats(); stats.Delivered != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats after concurrent submissions = %+v, want one delivery and no rejection", stats)
	}
	if st := mustState(t, g, "t-race"); st != impl.DeliveryDelivered {
		t.Fatalf("state after concurrent submissions = %q, want %q", st, impl.DeliveryDelivered)
	}
}
