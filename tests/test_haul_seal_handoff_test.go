package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-11"
)

func newHandoff(t *testing.T) *impl.HaulSealHandoff {
	t.Helper()
	h := impl.NewHaulSealHandoff()
	if h == nil {
		t.Fatal("NewHaulSealHandoff returned nil")
	}
	return h
}

func mustOpen(t *testing.T, h *impl.HaulSealHandoff, taskID, cargoID string, legs int) {
	t.Helper()
	if err := h.OpenTask(taskID, cargoID, legs); err != nil {
		t.Fatalf("OpenTask(%q, %q, %d) failed: %v", taskID, cargoID, legs, err)
	}
}

func mustSeal(t *testing.T, h *impl.HaulSealHandoff, taskID string, leg int, sealNo, sealer string, tick int64) {
	t.Helper()
	if err := h.SealLeg(taskID, leg, sealNo, sealer, tick); err != nil {
		t.Fatalf("SealLeg(%q, %d, %q, %q, %d) failed: %v", taskID, leg, sealNo, sealer, tick, err)
	}
}

func mustStart(t *testing.T, h *impl.HaulSealHandoff, taskID string, leg int, tick int64) {
	t.Helper()
	if err := h.StartLeg(taskID, leg, tick); err != nil {
		t.Fatalf("StartLeg(%q, %d, %d) failed: %v", taskID, leg, tick, err)
	}
}

func mustArrive(t *testing.T, h *impl.HaulSealHandoff, taskID string, leg int, seal string, broken bool, tick int64) {
	t.Helper()
	if err := h.ArriveLeg(taskID, leg, seal, broken, tick); err != nil {
		t.Fatalf("ArriveLeg(%q, %d, %q, %v, %d) failed: %v", taskID, leg, seal, broken, tick, err)
	}
}

func mustConfirm(t *testing.T, h *impl.HaulSealHandoff, taskID string, leg int, party, seal string, tick int64) impl.TransferRecord {
	t.Helper()
	rec, err := h.ConfirmHandoff(taskID, leg, party, seal, tick)
	if err != nil {
		t.Fatalf("ConfirmHandoff(%q, %d, %q, %q, %d) failed: %v", taskID, leg, party, seal, tick, err)
	}
	return rec
}

func mustQuery(t *testing.T, h *impl.HaulSealHandoff, taskID string, leg int) impl.LegView {
	t.Helper()
	view, err := h.QueryLeg(taskID, leg)
	if err != nil {
		t.Fatalf("QueryLeg(%q, %d) failed: %v", taskID, leg, err)
	}
	return view
}

func TestOpenTaskRegistersSealedLeg(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 3)

	view := mustQuery(t, h, "task-1", 1)
	if view.Phase != impl.LegPending || view.Legs != 3 || view.CargoID != "cargo-1" {
		t.Fatalf("new leg = %+v, want a pending first leg of a three-leg task", view)
	}
	if _, err := h.InspectSeal("task-1", 1); !errors.Is(err, impl.ErrSealMissing) {
		t.Fatalf("InspectSeal before SealLeg error = %v, want ErrSealMissing", err)
	}

	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 5)
	seal, err := h.InspectSeal("task-1", 1)
	if err != nil {
		t.Fatalf("InspectSeal failed: %v", err)
	}
	if seal.SealNo != "SEAL-A" || seal.Sealer != "sealer-1" || seal.Status != impl.SealIntact || seal.SealedTick != 5 {
		t.Fatalf("seal = %+v, want SEAL-A sealed by sealer-1 at tick 5", seal)
	}
	if stats := h.Stats(); stats.Tasks != 1 || stats.Legs != 3 || stats.Sealed != 1 {
		t.Fatalf("Stats = %+v, want one task of three legs with one seal", stats)
	}
}

func TestOpenTaskRejectsBadIdentityAndLegRange(t *testing.T) {
	h := newHandoff(t)
	if err := h.OpenTask("", "cargo-1", 2); !errors.Is(err, impl.ErrLegOrder) {
		t.Fatalf("OpenTask with a blank task error = %v, want ErrLegOrder", err)
	}
	if err := h.OpenTask("task-1", "   ", 2); !errors.Is(err, impl.ErrLegOrder) {
		t.Fatalf("OpenTask with a blank cargo error = %v, want ErrLegOrder", err)
	}
	if err := h.OpenTask("task-1", "cargo-1", 0); !errors.Is(err, impl.ErrLegOrder) {
		t.Fatalf("OpenTask with zero legs error = %v, want ErrLegOrder", err)
	}
	mustOpen(t, h, "task-1", "cargo-1", 2)

	if _, err := h.QueryLeg("task-1", 0); !errors.Is(err, impl.ErrLegOrder) {
		t.Fatalf("QueryLeg on leg 0 error = %v, want ErrLegOrder", err)
	}
	if _, err := h.QueryLeg("task-1", 3); !errors.Is(err, impl.ErrLegOrder) {
		t.Fatalf("QueryLeg past the last leg error = %v, want ErrLegOrder", err)
	}
	if _, err := h.QueryLeg("task-x", 1); !errors.Is(err, impl.ErrLegOrder) {
		t.Fatalf("QueryLeg on an unregistered task error = %v, want ErrLegOrder", err)
	}
	if err := h.SealLeg("task-x", 1, "SEAL-A", "sealer-1", 1); !errors.Is(err, impl.ErrLegOrder) {
		t.Fatalf("SealLeg on an unregistered task error = %v, want ErrLegOrder", err)
	}
	if stats := h.Stats(); stats.Tasks != 1 || stats.Legs != 2 || stats.Sealed != 0 {
		t.Fatalf("Stats after rejected opens = %+v, want one task of two legs and no seal", stats)
	}
}

func TestStartLegRequiresSealAndOrder(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 3)

	if err := h.StartLeg("task-1", 1, 10); !errors.Is(err, impl.ErrSealMissing) {
		t.Fatalf("StartLeg without a seal error = %v, want ErrSealMissing", err)
	}
	if view := mustQuery(t, h, "task-1", 1); view.Phase != impl.LegPending {
		t.Fatalf("leg after rejected start = %q, want %q", view.Phase, impl.LegPending)
	}

	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 5)
	mustSeal(t, h, "task-1", 3, "SEAL-C", "sealer-3", 5)
	if err := h.StartLeg("task-1", 3, 11); !errors.Is(err, impl.ErrLegOrder) {
		t.Fatalf("StartLeg on leg 3 before leg 2 error = %v, want ErrLegOrder", err)
	}
	if view := mustQuery(t, h, "task-1", 3); view.Phase != impl.LegPending {
		t.Fatalf("skipped leg after rejected start = %q, want %q", view.Phase, impl.LegPending)
	}

	mustStart(t, h, "task-1", 1, 12)
	view := mustQuery(t, h, "task-1", 1)
	if view.Phase != impl.LegInTransit || view.StartedTick != 12 {
		t.Fatalf("started leg = %+v, want the in transit phase since tick 12", view)
	}
}

func TestSealLegTwiceKeepsFirstSeal(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 1)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 5)

	if err := h.SealLeg("task-1", 1, "SEAL-B", "sealer-2", 6); !errors.Is(err, impl.ErrLegClosed) {
		t.Fatalf("second SealLeg error = %v, want ErrLegClosed", err)
	}
	seal, err := h.InspectSeal("task-1", 1)
	if err != nil {
		t.Fatalf("InspectSeal failed: %v", err)
	}
	if seal.SealNo != "SEAL-A" || seal.Sealer != "sealer-1" || seal.SealedTick != 5 {
		t.Fatalf("seal after rejected reseal = %+v, want the first SEAL-A registration", seal)
	}
	if stats := h.Stats(); stats.Sealed != 1 {
		t.Fatalf("Stats after rejected reseal = %+v, want one seal", stats)
	}
}

func TestSealNumberUniqueInsideTask(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)

	if err := h.SealLeg("task-1", 2, "SEAL-A", "sealer-2", 2); !errors.Is(err, impl.ErrSealDuplicate) {
		t.Fatalf("reused seal number error = %v, want ErrSealDuplicate", err)
	}
	if _, err := h.InspectSeal("task-1", 2); !errors.Is(err, impl.ErrSealMissing) {
		t.Fatalf("leg 2 after rejected seal error = %v, want ErrSealMissing", err)
	}

	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 3)
	if stats := h.Stats(); stats.Sealed != 2 {
		t.Fatalf("Stats = %+v, want two sealed legs", stats)
	}
}

func TestArriveWithMatchingSealWaitsForHandoff(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 1)
	mustStart(t, h, "task-1", 1, 10)
	mustArrive(t, h, "task-1", 1, "SEAL-A", false, 20)

	view := mustQuery(t, h, "task-1", 1)
	if view.Phase != impl.LegAwaiting || view.ArrivedTick != 20 {
		t.Fatalf("arrived leg = %+v, want the awaiting handoff phase since tick 20", view)
	}
	if view.Seal.Status != impl.SealIntact || view.Seal.ObservedSeal != "SEAL-A" {
		t.Fatalf("seal after a matching arrival = %+v, want an intact SEAL-A", view.Seal)
	}
	if len(view.ConfirmationParties) != 0 || view.HasTransfer {
		t.Fatalf("fresh awaiting leg = %+v, want no confirmation yet", view)
	}
	if stats := h.Stats(); stats.Awaiting != 1 || stats.InTransit != 0 {
		t.Fatalf("Stats = %+v, want one awaiting leg", stats)
	}
}

func TestArriveSealMismatchEntersReview(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 1)
	mustStart(t, h, "task-1", 1, 10)

	if err := h.ArriveLeg("task-1", 1, "SEAL-Z", false, 20); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("arrival with a different seal error = %v, want ErrSealMismatch", err)
	}
	view := mustQuery(t, h, "task-1", 1)
	if view.Phase != impl.LegInReview {
		t.Fatalf("mismatched leg = %q, want %q", view.Phase, impl.LegInReview)
	}
	if view.Seal.Status != impl.SealMismatch || view.Seal.ObservedSeal != "SEAL-Z" || view.Seal.ObservedTick != 20 {
		t.Fatalf("seal after a mismatch = %+v, want SEAL-Z recorded as a mismatch at tick 20", view.Seal)
	}
	if err := h.StartLeg("task-1", 1, 21); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("StartLeg on a leg in review error = %v, want ErrSealMismatch", err)
	}
	if _, err := h.ConfirmHandoff("task-1", 1, "shipper", "SEAL-A", 22); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("ConfirmHandoff on a leg in review error = %v, want ErrSealMismatch", err)
	}
	if err := h.NextLeg("task-1", 1, 23); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("NextLeg on a leg in review error = %v, want ErrSealMismatch", err)
	}
	if err := h.StartLeg("task-1", 2, 24); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("StartLeg of the next leg behind a leg in review error = %v, want ErrSealMismatch", err)
	}
	if stats := h.Stats(); stats.InReview != 1 || stats.SealMismatches != 1 {
		t.Fatalf("Stats = %+v, want one leg in review and one mismatch", stats)
	}
}

func TestBrokenSealEntersReviewAndBlocksConfirm(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 1)
	mustStart(t, h, "task-1", 1, 10)

	if err := h.ArriveLeg("task-1", 1, "SEAL-A", true, 20); !errors.Is(err, impl.ErrSealBroken) {
		t.Fatalf("arrival with a broken seal error = %v, want ErrSealBroken", err)
	}
	view := mustQuery(t, h, "task-1", 1)
	if view.Phase != impl.LegInReview || view.Seal.Status != impl.SealBroken {
		t.Fatalf("broken leg = %+v, want the review phase with a broken seal", view)
	}
	if _, err := h.ConfirmHandoff("task-1", 1, "shipper", "SEAL-A", 21); !errors.Is(err, impl.ErrSealBroken) {
		t.Fatalf("ConfirmHandoff after a broken seal error = %v, want ErrSealBroken", err)
	}
	if err := h.NextLeg("task-1", 1, 22); !errors.Is(err, impl.ErrSealBroken) {
		t.Fatalf("NextLeg after a broken seal error = %v, want ErrSealBroken", err)
	}
	if err := h.StartLeg("task-1", 2, 23); !errors.Is(err, impl.ErrSealBroken) {
		t.Fatalf("StartLeg behind a broken leg error = %v, want ErrSealBroken", err)
	}
	if stats := h.Stats(); stats.SealBreaks != 1 || stats.InReview != 1 {
		t.Fatalf("Stats = %+v, want one broken seal and one leg in review", stats)
	}
}

func TestConfirmRequiresMatchingSeal(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 1)
	mustStart(t, h, "task-1", 1, 10)
	mustArrive(t, h, "task-1", 1, "SEAL-A", false, 20)

	if _, err := h.ConfirmHandoff("task-1", 1, "shipper", "SEAL-Z", 30); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("confirmation citing a different seal error = %v, want ErrSealMismatch", err)
	}
	view := mustQuery(t, h, "task-1", 1)
	if view.Phase != impl.LegInReview || view.Seal.Status != impl.SealMismatch {
		t.Fatalf("leg after a confirmation mismatch = %+v, want the review phase with a mismatched seal", view)
	}
	if len(view.ConfirmationParties) != 0 {
		t.Fatalf("leg after a confirmation mismatch keeps %v, want no recorded party", view.ConfirmationParties)
	}
	if _, err := h.ConfirmHandoff("task-1", 1, "shipper", "SEAL-A", 31); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("second confirmation on a leg in review error = %v, want ErrSealMismatch", err)
	}
	seal, err := h.InspectSeal("task-1", 1)
	if err != nil {
		t.Fatalf("InspectSeal failed: %v", err)
	}
	if seal.SealNo != "SEAL-A" || seal.Status != impl.SealMismatch {
		t.Fatalf("seal after a confirmation mismatch = %+v, want the registered SEAL-A marked as a mismatch", seal)
	}
}

func TestSingleConfirmCannotOpenNextLeg(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 1)
	mustStart(t, h, "task-1", 1, 10)
	mustArrive(t, h, "task-1", 1, "SEAL-A", false, 20)

	rec := mustConfirm(t, h, "task-1", 1, "shipper", "SEAL-A", 30)
	if rec.Leg != 1 || rec.SealNo != "SEAL-A" || rec.Completed || len(rec.Parties) != 1 {
		t.Fatalf("first handoff record = %+v, want one open record for leg 1", rec)
	}
	view := mustQuery(t, h, "task-1", 1)
	if view.Phase != impl.LegAwaiting || len(view.ConfirmationParties) != 1 || view.ConfirmationParties[0] != "shipper" {
		t.Fatalf("leg after one confirmation = %+v, want the awaiting phase with the shipper only", view)
	}

	if err := h.NextLeg("task-1", 1, 31); !errors.Is(err, impl.ErrSingleConfirm) {
		t.Fatalf("NextLeg after one confirmation error = %v, want ErrSingleConfirm", err)
	}
	if err := h.StartLeg("task-1", 2, 31); !errors.Is(err, impl.ErrSingleConfirm) {
		t.Fatalf("StartLeg of the next leg after one confirmation error = %v, want ErrSingleConfirm", err)
	}
	if next := mustQuery(t, h, "task-1", 2); next.Phase != impl.LegPending || next.StartedTick != 0 {
		t.Fatalf("next leg after a single confirmation = %+v, want it still pending", next)
	}
	if stats := h.Stats(); stats.Transfers != 1 || stats.HandedOff != 0 || stats.Awaiting != 1 {
		t.Fatalf("Stats = %+v, want one open handoff record and no handed off leg", stats)
	}
}

func TestSamePartyTwiceCountsOnce(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 1)
	mustStart(t, h, "task-1", 1, 10)
	mustArrive(t, h, "task-1", 1, "SEAL-A", false, 20)

	mustConfirm(t, h, "task-1", 1, "shipper", "SEAL-A", 30)
	mustConfirm(t, h, "task-1", 1, "shipper", "SEAL-A", 31)

	view := mustQuery(t, h, "task-1", 1)
	if view.Phase != impl.LegAwaiting {
		t.Fatalf("leg after a repeated confirmation = %q, want %q", view.Phase, impl.LegAwaiting)
	}
	if len(view.ConfirmationParties) != 1 {
		t.Fatalf("confirming parties = %v, want one distinct party", view.ConfirmationParties)
	}
	if err := h.NextLeg("task-1", 1, 32); !errors.Is(err, impl.ErrSingleConfirm) {
		t.Fatalf("NextLeg after a repeated same party confirmation error = %v, want ErrSingleConfirm", err)
	}
	if stats := h.Stats(); stats.Transfers != 1 {
		t.Fatalf("transfer count after a repeated confirmation = %d, want 1", stats.Transfers)
	}
}

func TestBothPartiesCompleteHandoffAndOpenNextLegSameTick(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 3)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 1)
	mustSeal(t, h, "task-1", 3, "SEAL-C", "sealer-3", 1)
	mustStart(t, h, "task-1", 1, 10)
	mustArrive(t, h, "task-1", 1, "SEAL-A", false, 20)

	mustConfirm(t, h, "task-1", 1, "shipper", "SEAL-A", 30)
	rec := mustConfirm(t, h, "task-1", 1, "receiver", "SEAL-A", 31)
	if !rec.Completed || rec.Leg != 1 || rec.SealNo != "SEAL-A" || len(rec.Parties) != 2 {
		t.Fatalf("completed handoff record = %+v, want leg 1 of SEAL-A confirmed by two parties", rec)
	}

	first := mustQuery(t, h, "task-1", 1)
	if first.Phase != impl.LegHandedOff || first.HandedOffTick != 31 {
		t.Fatalf("handed off leg = %+v, want %q since tick 31", first, impl.LegHandedOff)
	}
	second := mustQuery(t, h, "task-1", 2)
	if second.Phase != impl.LegInTransit || second.StartedTick != 31 {
		t.Fatalf("next leg = %+v, want it opened at the handoff tick 31", second)
	}

	if err := h.StartLeg("task-1", 1, 32); !errors.Is(err, impl.ErrLegClosed) {
		t.Fatalf("StartLeg on a handed off leg error = %v, want ErrLegClosed", err)
	}
	if err := h.NextLeg("task-1", 1, 32); !errors.Is(err, impl.ErrLegClosed) {
		t.Fatalf("NextLeg on an already opened next leg error = %v, want ErrLegClosed", err)
	}
	if stats := h.Stats(); stats.Transfers != 1 || stats.HandedOff != 1 || stats.InTransit != 1 {
		t.Fatalf("Stats = %+v, want one completed handoff and one running leg", stats)
	}
}

func TestNextLegOpensLateSealedLeg(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustStart(t, h, "task-1", 1, 10)
	mustArrive(t, h, "task-1", 1, "SEAL-A", false, 20)
	mustConfirm(t, h, "task-1", 1, "shipper", "SEAL-A", 30)
	mustConfirm(t, h, "task-1", 1, "receiver", "SEAL-A", 31)

	if next := mustQuery(t, h, "task-1", 2); next.Phase != impl.LegPending {
		t.Fatalf("unsealed next leg after the handoff = %q, want %q", next.Phase, impl.LegPending)
	}
	if err := h.NextLeg("task-1", 1, 40); !errors.Is(err, impl.ErrSealMissing) {
		t.Fatalf("NextLeg towards an unsealed leg error = %v, want ErrSealMissing", err)
	}
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 41)
	if err := h.NextLeg("task-1", 1, 42); err != nil {
		t.Fatalf("NextLeg towards a sealed leg failed: %v", err)
	}
	next := mustQuery(t, h, "task-1", 2)
	if next.Phase != impl.LegInTransit || next.StartedTick != 42 {
		t.Fatalf("next leg after NextLeg = %+v, want it running since tick 42", next)
	}
	if err := h.NextLeg("task-1", 1, 43); !errors.Is(err, impl.ErrLegClosed) {
		t.Fatalf("second NextLeg error = %v, want ErrLegClosed", err)
	}
}

func TestSnapshotRestoreKeepsSealsReviewAndConfirmations(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 1)
	mustStart(t, h, "task-1", 1, 10)
	mustArrive(t, h, "task-1", 1, "SEAL-A", false, 20)
	mustConfirm(t, h, "task-1", 1, "shipper", "SEAL-A", 30)

	mustOpen(t, h, "task-2", "cargo-2", 1)
	mustSeal(t, h, "task-2", 1, "SEAL-R", "sealer-9", 2)
	mustStart(t, h, "task-2", 1, 3)
	if err := h.ArriveLeg("task-2", 1, "SEAL-Q", false, 4); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("arrival with a different seal error = %v, want ErrSealMismatch", err)
	}

	data, err := h.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newHandoff(t)
	if err := restored.Restore([]byte("{broken")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if _, err := restored.QueryLeg("task-1", 1); !errors.Is(err, impl.ErrLegOrder) {
		t.Fatalf("rejected Restore left a task behind: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}

	first := mustQuery(t, restored, "task-1", 1)
	if first.Phase != impl.LegAwaiting || len(first.ConfirmationParties) != 1 || first.ConfirmationParties[0] != "shipper" {
		t.Fatalf("restored leg = %+v, want the awaiting leg with the shipper confirmation", first)
	}
	if first.Seal.SealNo != "SEAL-A" || first.Seal.Sealer != "sealer-1" || first.Seal.Status != impl.SealIntact {
		t.Fatalf("restored seal = %+v, want SEAL-A of sealer-1 intact", first.Seal)
	}

	second := mustQuery(t, restored, "task-2", 1)
	if second.Phase != impl.LegInReview || second.Seal.Status != impl.SealMismatch || second.Seal.ObservedSeal != "SEAL-Q" {
		t.Fatalf("restored review leg = %+v, want the mismatch still in review", second)
	}
	if err := restored.NextLeg("task-2", 1, 50); !errors.Is(err, impl.ErrSealMismatch) {
		t.Fatalf("NextLeg after Restore error = %v, want ErrSealMismatch", err)
	}
	if err := restored.StartLeg("task-1", 2, 51); !errors.Is(err, impl.ErrSingleConfirm) {
		t.Fatalf("StartLeg after Restore error = %v, want ErrSingleConfirm", err)
	}
	mustConfirm(t, restored, "task-1", 1, "receiver", "SEAL-A", 52)
	if view := mustQuery(t, restored, "task-1", 1); view.Phase != impl.LegHandedOff {
		t.Fatalf("leg after the restored handoff = %q, want %q", view.Phase, impl.LegHandedOff)
	}
}

func TestConcurrentReadersSeeWholeHandoff(t *testing.T) {
	h := newHandoff(t)
	mustOpen(t, h, "task-1", "cargo-1", 2)
	mustSeal(t, h, "task-1", 1, "SEAL-A", "sealer-1", 1)
	mustSeal(t, h, "task-1", 2, "SEAL-B", "sealer-2", 1)
	mustStart(t, h, "task-1", 1, 10)
	mustArrive(t, h, "task-1", 1, "SEAL-A", false, 20)
	mustConfirm(t, h, "task-1", 1, "shipper", "SEAL-A", 30)

	const readers = 8
	const loops = 200
	start := make(chan struct{})
	out := make(chan impl.LegView, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				view, err := h.QueryLeg("task-1", 1)
				if err != nil {
					out <- impl.LegView{}
					continue
				}
				out <- view
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustConfirm(t, h, "task-1", 1, "receiver", "SEAL-A", 31)
	wg.Wait()
	close(out)

	seen := 0
	for view := range out {
		seen++
		switch view.Phase {
		case impl.LegAwaiting:
			if len(view.ConfirmationParties) != 1 || view.HandedOffTick != 0 {
				t.Fatalf("awaiting leg observed with parties %v and handoff tick %d", view.ConfirmationParties, view.HandedOffTick)
			}
		case impl.LegHandedOff:
			if len(view.ConfirmationParties) != 2 || view.HandedOffTick != 31 {
				t.Fatalf("handed off leg observed with parties %v and handoff tick %d", view.ConfirmationParties, view.HandedOffTick)
			}
		default:
			t.Fatalf("leg observed in phase %q during the handoff", view.Phase)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d legs, want %d", seen, readers*loops)
	}
	if stats := h.Stats(); stats.HandedOff != 1 || stats.Transfers != 1 {
		t.Fatalf("Stats after the concurrent handoff = %+v, want one handed off leg", stats)
	}
}
