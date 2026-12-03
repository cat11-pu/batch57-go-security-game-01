package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-09"
)

func newGate(t *testing.T) *impl.AdvisoryRepublishGate {
	t.Helper()
	g := impl.NewAdvisoryRepublishGate()
	if g == nil {
		t.Fatal("NewAdvisoryRepublishGate returned nil")
	}
	return g
}

func mustPublish(t *testing.T, g *impl.AdvisoryRepublishGate, id string, revision int, content string) {
	t.Helper()
	if err := g.Publish(id, revision, content); err != nil {
		t.Fatalf("Publish(%q, %d, %q) failed: %v", id, revision, content, err)
	}
}

func mustWithdraw(t *testing.T, g *impl.AdvisoryRepublishGate, id, reason string) {
	t.Helper()
	if err := g.Withdraw(id, reason); err != nil {
		t.Fatalf("Withdraw(%q, %q) failed: %v", id, reason, err)
	}
}

func mustRepublish(t *testing.T, g *impl.AdvisoryRepublishGate, id string, revision int, reason string) {
	t.Helper()
	if err := g.Republish(id, revision, reason); err != nil {
		t.Fatalf("Republish(%q, %d, %q) failed: %v", id, revision, reason, err)
	}
}

func mustBind(t *testing.T, g *impl.AdvisoryRepublishGate, findingID, advisoryID string) {
	t.Helper()
	if err := g.BindFinding(findingID, advisoryID); err != nil {
		t.Fatalf("BindFinding(%q, %q) failed: %v", findingID, advisoryID, err)
	}
}

func mustVerify(t *testing.T, g *impl.AdvisoryRepublishGate, findingID string) {
	t.Helper()
	if err := g.Verify(findingID); err != nil {
		t.Fatalf("Verify(%q) failed: %v", findingID, err)
	}
}

func mustAccept(t *testing.T, g *impl.AdvisoryRepublishGate, findingID string) {
	t.Helper()
	if err := g.Accept(findingID); err != nil {
		t.Fatalf("Accept(%q) failed: %v", findingID, err)
	}
}

func findingIDs(views []impl.FindingView) []string {
	ids := make([]string, 0, len(views))
	for _, view := range views {
		ids = append(ids, view.FindingID)
	}
	return ids
}

func TestPublishStartsAtRevisionOneAndRejectsDuplicates(t *testing.T) {
	g := newGate(t)
	if err := g.Publish("adv-1", 1, "heap overflow in the decoder"); err != nil {
		t.Fatalf("Publish(adv-1, 1) failed: %v", err)
	}
	if err := g.Publish("adv-1", 1, "a different content"); !errors.Is(err, impl.ErrDuplicateRepublish) {
		t.Fatalf("repeated first publish error = %v, want ErrDuplicateRepublish", err)
	}

	history := g.History("adv-1")
	if len(history) != 1 {
		t.Fatalf("History(adv-1) returned %d records, want 1", len(history))
	}
	first := history[0]
	if first.Revision != 1 {
		t.Fatalf("first revision = %d, want 1", first.Revision)
	}
	if first.Content != "heap overflow in the decoder" {
		t.Fatalf("first content = %q, want the originally published content", first.Content)
	}
	if first.WithdrawReason != "" || first.RepublishReason != "" {
		t.Fatalf("first record carries reasons %+v, want none before any withdrawal or republish", first)
	}
	if stats := g.Stats(); stats.Advisories != 1 || stats.Revisions != 1 {
		t.Fatalf("Stats after one first publish = %+v, want one advisory and one revision", stats)
	}
}

func TestPublishRejectsInvalidRevisionAndEmptyContent(t *testing.T) {
	g := newGate(t)
	for _, revision := range []int{0, -1, 2} {
		if err := g.Publish("adv-1", revision, "content"); !errors.Is(err, impl.ErrInvalidRevision) {
			t.Fatalf("Publish with revision %d error = %v, want ErrInvalidRevision", revision, err)
		}
	}
	if err := g.Publish("adv-1", 1, "   "); !errors.Is(err, impl.ErrContentRequired) {
		t.Fatalf("Publish with a blank content error = %v, want ErrContentRequired", err)
	}
	if err := g.Publish("", 1, "content"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Publish with a blank advisory number error = %v, want ErrAdvisoryNotFound", err)
	}
	if history := g.History("adv-1"); len(history) != 0 {
		t.Fatalf("rejected publishes created history %+v", history)
	}
	if stats := g.Stats(); stats.Advisories != 0 || stats.Revisions != 0 {
		t.Fatalf("Stats after rejected publishes = %+v, want an empty gate", stats)
	}
}

func TestWithdrawRequiresReasonAndRepeatedWithdrawKeepsFirst(t *testing.T) {
	g := newGate(t)
	if err := g.Withdraw("ghost", "reason"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Withdraw on an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}

	mustPublish(t, g, "adv-1", 1, "content")
	if err := g.Withdraw("adv-1", "   "); !errors.Is(err, impl.ErrReasonRequired) {
		t.Fatalf("Withdraw with a blank reason error = %v, want ErrReasonRequired", err)
	}
	mustWithdraw(t, g, "adv-1", "patch pulled after a regression")
	if err := g.Withdraw("adv-1", "a later note"); !errors.Is(err, impl.ErrAlreadyWithdrawn) {
		t.Fatalf("repeated withdrawal error = %v, want ErrAlreadyWithdrawn", err)
	}
	history := g.History("adv-1")
	if len(history) != 1 || history[0].WithdrawReason != "patch pulled after a regression" {
		t.Fatalf("history after the rejected second withdrawal = %+v, want the first reason kept", history)
	}

	// The rejected second withdrawal does not block the open cycle.
	mustRepublish(t, g, "adv-1", 2, "regression fixed")
}

func TestRepublishRequiresWithdrawalAndIncreasingRevision(t *testing.T) {
	g := newGate(t)
	if err := g.Republish("ghost", 2, "reason"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Republish on an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	mustPublish(t, g, "adv-1", 1, "content")
	if err := g.Republish("adv-1", 2, "reason"); !errors.Is(err, impl.ErrNotWithdrawn) {
		t.Fatalf("Republish on a published advisory error = %v, want ErrNotWithdrawn", err)
	}

	mustWithdraw(t, g, "adv-1", "withdrawn after a lab reproduction")
	if err := g.Republish("adv-1", 1, "reason"); !errors.Is(err, impl.ErrRevisionNotIncreasing) {
		t.Fatalf("Republish with the same revision error = %v, want ErrRevisionNotIncreasing", err)
	}
	if err := g.Republish("adv-1", 0, "reason"); !errors.Is(err, impl.ErrRevisionNotIncreasing) {
		t.Fatalf("Republish with a lower revision error = %v, want ErrRevisionNotIncreasing", err)
	}
	if err := g.Republish("adv-1", 2, "   "); !errors.Is(err, impl.ErrReasonRequired) {
		t.Fatalf("Republish with a blank reason error = %v, want ErrReasonRequired", err)
	}
	if history := g.History("adv-1"); len(history) != 1 {
		t.Fatalf("rejected republications changed the chain to %+v", history)
	}

	mustRepublish(t, g, "adv-1", 2, "corrected build")
	history := g.History("adv-1")
	if len(history) != 2 {
		t.Fatalf("History after one republish returned %d records, want 2", len(history))
	}
	if history[0].WithdrawReason != "withdrawn after a lab reproduction" {
		t.Fatalf("withdraw reason on the first record = %q, want the recorded reason", history[0].WithdrawReason)
	}
	second := history[1]
	if second.Revision != 2 {
		t.Fatalf("second revision = %d, want 2", second.Revision)
	}
	if second.Content != "content" {
		t.Fatalf("second content = %q, want the content inherited from the first publish", second.Content)
	}
	if second.RepublishReason != "corrected build" {
		t.Fatalf("second republish reason = %q, want the recorded reason", second.RepublishReason)
	}
	if second.WithdrawReason != "" {
		t.Fatalf("second record carries a withdraw reason %q before it was withdrawn", second.WithdrawReason)
	}
}

func TestRepublishOncePerWithdrawalCycle(t *testing.T) {
	g := newGate(t)
	mustPublish(t, g, "adv-1", 1, "content")
	mustWithdraw(t, g, "adv-1", "withdrawn")
	mustRepublish(t, g, "adv-1", 2, "reissued build")

	if err := g.Republish("adv-1", 2, "reissued build"); !errors.Is(err, impl.ErrDuplicateRepublish) {
		t.Fatalf("second republish in one cycle error = %v, want ErrDuplicateRepublish", err)
	}
	history := g.History("adv-1")
	if len(history) != 2 {
		t.Fatalf("History after the rejected second republish returned %d records, want 2", len(history))
	}
	if stats := g.Stats(); stats.Revisions != 2 || stats.Withdrawals != 1 {
		t.Fatalf("Stats after the rejected second republish = %+v, want one withdrawal cycle and two revisions", stats)
	}
}

func TestRepublishResetsOldFindingsToPending(t *testing.T) {
	g := newGate(t)
	mustPublish(t, g, "adv-1", 1, "content")
	mustBind(t, g, "finding-1", "adv-1")
	mustBind(t, g, "finding-2", "adv-1")
	mustVerify(t, g, "finding-1")
	mustAccept(t, g, "finding-1")
	if stats := g.Stats(); stats.Accepted != 1 || stats.Pending != 1 {
		t.Fatalf("Stats before the withdrawal = %+v, want one accepted and one pending finding", stats)
	}

	mustWithdraw(t, g, "adv-1", "withdrawn")
	mustRepublish(t, g, "adv-1", 2, "reissued")

	views := g.Pending()
	if len(views) != 2 {
		t.Fatalf("Pending after the republish returned %d findings, want 2", len(views))
	}
	for _, view := range views {
		if view.State != impl.FindingPending {
			t.Fatalf("finding %q state after the republish = %q, want %q", view.FindingID, view.State, impl.FindingPending)
		}
	}
	if ids := findingIDs(views); !reflect.DeepEqual(ids, []string{"finding-1", "finding-2"}) {
		t.Fatalf("Pending after the republish = %v, want finding-1 and finding-2", ids)
	}
	if err := g.Accept("finding-1"); !errors.Is(err, impl.ErrFindingUnverified) {
		t.Fatalf("Accept on the old accepted finding error = %v, want ErrFindingUnverified", err)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.Pending != 2 {
		t.Fatalf("Stats after the republish = %+v, want every old finding back in the waiting state", stats)
	}
}

func TestOldFindingsMustBeReboundAndReverified(t *testing.T) {
	g := newGate(t)
	mustPublish(t, g, "adv-1", 1, "content")
	mustBind(t, g, "finding-1", "adv-1")
	mustBind(t, g, "finding-2", "adv-1")
	mustVerify(t, g, "finding-1")
	mustAccept(t, g, "finding-1")
	mustWithdraw(t, g, "adv-1", "withdrawn")
	mustRepublish(t, g, "adv-1", 2, "reissued")

	// Only the finding bound to the active revision can move forward.
	mustBind(t, g, "finding-1", "adv-1")
	if err := g.Verify("finding-2"); !errors.Is(err, impl.ErrFindingUnverified) {
		t.Fatalf("Verify on an unbound old finding error = %v, want ErrFindingUnverified", err)
	}
	if stats := g.Stats(); stats.Findings != 2 || stats.Pending != 2 {
		t.Fatalf("Stats after rebinding one finding = %+v, want two findings and both waiting", stats)
	}

	mustVerify(t, g, "finding-1")
	views := g.Pending()
	if len(views) != 2 {
		t.Fatalf("Pending after rebinding returned %d findings, want 2", len(views))
	}
	if views[0].FindingID != "finding-1" || views[0].State != impl.FindingVerifying {
		t.Fatalf("first pending view = %+v, want finding-1 under verification", views[0])
	}
	if views[1].FindingID != "finding-2" || views[1].State != impl.FindingPending {
		t.Fatalf("second pending view = %+v, want finding-2 still waiting", views[1])
	}
	mustAccept(t, g, "finding-1")

	// The unbound old finding stays waiting for re-judgement.
	if err := g.Accept("finding-2"); !errors.Is(err, impl.ErrFindingUnverified) {
		t.Fatalf("Accept on the unbound old finding error = %v, want ErrFindingUnverified", err)
	}
	if views := g.Pending(); len(views) != 1 || views[0].FindingID != "finding-2" {
		t.Fatalf("Pending after accepting finding-1 = %+v, want only finding-2", views)
	}
	if stats := g.Stats(); stats.Accepted != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after accepting finding-1 = %+v, want one accepted and one waiting", stats)
	}
}

func TestAcceptRequiresVerification(t *testing.T) {
	g := newGate(t)
	mustPublish(t, g, "adv-1", 1, "content")
	mustBind(t, g, "finding-1", "adv-1")

	if err := g.Accept("finding-1"); !errors.Is(err, impl.ErrFindingUnverified) {
		t.Fatalf("Accept before Verify error = %v, want ErrFindingUnverified", err)
	}
	if err := g.Accept("ghost"); !errors.Is(err, impl.ErrFindingNotFound) {
		t.Fatalf("Accept on an unregistered finding error = %v, want ErrFindingNotFound", err)
	}
	if err := g.Verify("ghost"); !errors.Is(err, impl.ErrFindingNotFound) {
		t.Fatalf("Verify on an unregistered finding error = %v, want ErrFindingNotFound", err)
	}

	mustVerify(t, g, "finding-1")
	views := g.Pending()
	if len(views) != 1 || views[0].State != impl.FindingVerifying {
		t.Fatalf("Pending after Verify = %+v, want finding-1 under verification", views)
	}
	mustAccept(t, g, "finding-1")
	if stats := g.Stats(); stats.Accepted != 1 || stats.Pending != 0 || stats.Verifying != 0 {
		t.Fatalf("Stats after Accept = %+v, want one accepted finding", stats)
	}
	if views := g.Pending(); len(views) != 0 {
		t.Fatalf("Pending after accepting the only finding = %+v, want an empty list", views)
	}
}

func TestBindRequiresActiveRevisionAndIsIdempotent(t *testing.T) {
	g := newGate(t)
	mustPublish(t, g, "adv-1", 1, "content")
	mustBind(t, g, "finding-1", "adv-1")
	mustBind(t, g, "finding-1", "adv-1")
	if stats := g.Stats(); stats.Findings != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after repeated binding = %+v, want one finding", stats)
	}

	if err := g.BindFinding("finding-2", "ghost"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("BindFinding on an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := g.BindFinding("finding-2", ""); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("BindFinding with a blank advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	mustWithdraw(t, g, "adv-1", "withdrawn")
	if err := g.BindFinding("finding-2", "adv-1"); !errors.Is(err, impl.ErrNotWithdrawn) {
		t.Fatalf("BindFinding on a withdrawn advisory error = %v, want ErrNotWithdrawn", err)
	}
	if stats := g.Stats(); stats.Findings != 1 {
		t.Fatalf("Stats after the rejected binding = %+v, want the rejected finding unregistered", stats)
	}

	mustRepublish(t, g, "adv-1", 2, "reissued")
	mustBind(t, g, "finding-2", "adv-1")
	if stats := g.Stats(); stats.Findings != 2 || stats.Pending != 2 {
		t.Fatalf("Stats after binding on the republished advisory = %+v, want two findings waiting", stats)
	}
	if views := g.Pending(); len(views) != 2 || views[0].FindingID != "finding-1" || views[1].FindingID != "finding-2" {
		t.Fatalf("Pending after the second binding = %+v, want both findings in order", views)
	}
}

func TestHistoryReturnsAppendOnlyChain(t *testing.T) {
	g := newGate(t)
	mustPublish(t, g, "adv-1", 1, "shared content")
	mustWithdraw(t, g, "adv-1", "withdraw-one")
	mustRepublish(t, g, "adv-1", 2, "reissue-one")
	mustWithdraw(t, g, "adv-1", "withdraw-two")
	mustRepublish(t, g, "adv-1", 3, "reissue-two")

	chain := g.History("adv-1")
	want := []impl.RevisionRecord{
		{Revision: 1, Content: "shared content", WithdrawReason: "withdraw-one"},
		{Revision: 2, Content: "shared content", WithdrawReason: "withdraw-two", RepublishReason: "reissue-one"},
		{Revision: 3, Content: "shared content", RepublishReason: "reissue-two"},
	}
	if !reflect.DeepEqual(chain, want) {
		t.Fatalf("History = %+v, want %+v", chain, want)
	}

	// Another cycle appends a record and never rewrites the older ones.
	stable := g.History("adv-1")
	mustWithdraw(t, g, "adv-1", "withdraw-three")
	mustRepublish(t, g, "adv-1", 4, "reissue-three")
	grown := g.History("adv-1")
	if len(grown) != 4 {
		t.Fatalf("History after a third cycle returned %d records, want 4", len(grown))
	}
	if !reflect.DeepEqual(grown[:2], stable[:2]) {
		t.Fatalf("older records were rewritten: %+v, want %+v", grown[:2], stable[:2])
	}
	if grown[2].WithdrawReason != "withdraw-three" || grown[3].RepublishReason != "reissue-three" {
		t.Fatalf("appended records = %+v, want the third cycle reasons", grown[2:])
	}

	// History hands out a copy, not the live chain.
	grown[3].RepublishReason = "tampered"
	if again := g.History("adv-1"); again[3].RepublishReason != "reissue-three" {
		t.Fatalf("History returned the live chain, republish reason is now %q", again[3].RepublishReason)
	}
}

func TestValidateHealthyAndUnknown(t *testing.T) {
	g := newGate(t)
	if err := g.Validate("ghost"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Validate on an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}

	mustPublish(t, g, "adv-1", 1, "content")
	if err := g.Validate("adv-1"); err != nil {
		t.Fatalf("Validate right after the first publish failed: %v", err)
	}
	mustBind(t, g, "finding-1", "adv-1")
	if err := g.Validate("adv-1"); err != nil {
		t.Fatalf("Validate after binding a finding failed: %v", err)
	}
	mustWithdraw(t, g, "adv-1", "withdrawn")
	if err := g.Validate("adv-1"); err != nil {
		t.Fatalf("Validate after the withdrawal failed: %v", err)
	}
	mustRepublish(t, g, "adv-1", 2, "reissued")
	if err := g.Validate("adv-1"); err != nil {
		t.Fatalf("Validate after the republish failed: %v", err)
	}
	mustBind(t, g, "finding-1", "adv-1")
	mustVerify(t, g, "finding-1")
	mustAccept(t, g, "finding-1")
	if err := g.Validate("adv-1"); err != nil {
		t.Fatalf("Validate after the accepted finding failed: %v", err)
	}
}

func TestPendingSortedAndFiltered(t *testing.T) {
	g := newGate(t)
	mustPublish(t, g, "adv-1", 1, "content")
	for _, findingID := range []string{"finding-c", "finding-a", "finding-b"} {
		mustBind(t, g, findingID, "adv-1")
	}

	views := g.Pending()
	if ids := findingIDs(views); !reflect.DeepEqual(ids, []string{"finding-a", "finding-b", "finding-c"}) {
		t.Fatalf("Pending = %v, want ascending finding order", ids)
	}
	for _, view := range views {
		if view.State != impl.FindingPending {
			t.Fatalf("finding %q state = %q, want %q", view.FindingID, view.State, impl.FindingPending)
		}
		if view.AdvisoryID != "adv-1" {
			t.Fatalf("finding %q advisory = %q, want adv-1", view.FindingID, view.AdvisoryID)
		}
	}

	mustVerify(t, g, "finding-b")
	views = g.Pending()
	if len(views) != 3 {
		t.Fatalf("Pending after Verify returned %d findings, want 3", len(views))
	}
	if views[1].FindingID != "finding-b" || views[1].State != impl.FindingVerifying {
		t.Fatalf("middle pending view = %+v, want finding-b under verification", views[1])
	}

	mustVerify(t, g, "finding-a")
	mustAccept(t, g, "finding-a")
	mustAccept(t, g, "finding-b")
	if ids := findingIDs(g.Pending()); !reflect.DeepEqual(ids, []string{"finding-c"}) {
		t.Fatalf("Pending after two acceptances = %v, want only finding-c", ids)
	}
}

func TestSnapshotRestorePreservesStateAndRejectsBadData(t *testing.T) {
	g := newGate(t)
	mustPublish(t, g, "adv-1", 1, "content")
	mustBind(t, g, "finding-1", "adv-1")
	mustBind(t, g, "finding-2", "adv-1")
	mustVerify(t, g, "finding-1")
	mustWithdraw(t, g, "adv-1", "withdraw-one")

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	// Broken snapshots are rejected and leave the gate untouched.
	if err := g.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := g.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of truncated data error = %v, want ErrInvalidSnapshot", err)
	}
	if views := g.Pending(); len(views) != 2 {
		t.Fatalf("Pending after rejected restores = %+v, want the original two findings", views)
	}
	history := g.History("adv-1")
	if len(history) != 1 || history[0].WithdrawReason != "withdraw-one" {
		t.Fatalf("History after rejected restores = %+v, want the untouched chain", history)
	}
	if stats := g.Stats(); stats.Verifying != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after rejected restores = %+v, want the verification progress untouched", stats)
	}

	// Restoring the same snapshot twice yields the same state.
	restored := newGate(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("second Restore failed: %v", err)
	}
	stats := restored.Stats()
	if stats.Advisories != 1 || stats.Revisions != 1 || stats.Withdrawals != 1 || stats.Findings != 2 || stats.Pending != 1 || stats.Verifying != 1 || stats.Accepted != 0 {
		t.Fatalf("Stats after restore = %+v, want the snapshot content", stats)
	}
	views := restored.Pending()
	if len(views) != 2 || views[0].FindingID != "finding-1" || views[0].State != impl.FindingVerifying {
		t.Fatalf("Pending after restore = %+v, want finding-1 under verification", views)
	}
	restoredHistory := restored.History("adv-1")
	if len(restoredHistory) != 1 || restoredHistory[0].WithdrawReason != "withdraw-one" {
		t.Fatalf("History after restore = %+v, want the stored withdrawal reason", restoredHistory)
	}
	if err := restored.Validate("adv-1"); err != nil {
		t.Fatalf("Validate after restore failed: %v", err)
	}

	// Verification progress survives the restore.
	mustAccept(t, restored, "finding-1")
	if stats := restored.Stats(); stats.Accepted != 1 || stats.Verifying != 0 || stats.Pending != 1 {
		t.Fatalf("Stats after accepting the restored finding = %+v, want the verification to have survived", stats)
	}
}

func TestStatsSummarizesGate(t *testing.T) {
	g := newGate(t)
	mustPublish(t, g, "adv-1", 1, "content")
	mustPublish(t, g, "adv-2", 1, "other content")
	mustBind(t, g, "finding-1", "adv-1")
	mustBind(t, g, "finding-2", "adv-1")

	if stats := g.Stats(); stats.Advisories != 2 || stats.Revisions != 2 || stats.Withdrawals != 0 || stats.Findings != 2 || stats.Pending != 2 {
		t.Fatalf("Stats after the first publishes = %+v, want two advisories and two waiting findings", stats)
	}

	mustWithdraw(t, g, "adv-1", "withdrawn")
	mustRepublish(t, g, "adv-1", 2, "reissued")
	if stats := g.Stats(); stats.Advisories != 2 || stats.Revisions != 3 || stats.Withdrawals != 1 || stats.Findings != 2 || stats.Pending != 2 || stats.Accepted != 0 {
		t.Fatalf("Stats after the republish = %+v, want three revisions and both findings waiting", stats)
	}

	mustBind(t, g, "finding-1", "adv-1")
	mustVerify(t, g, "finding-1")
	if stats := g.Stats(); stats.Verifying != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after Verify = %+v, want one verifying and one pending finding", stats)
	}
	mustAccept(t, g, "finding-1")
	if stats := g.Stats(); stats.Accepted != 1 || stats.Verifying != 0 || stats.Pending != 1 || stats.Findings != 2 {
		t.Fatalf("Stats after Accept = %+v, want one accepted and one waiting finding", stats)
	}
}

func TestConcurrentPublishOnlyOneWins(t *testing.T) {
	g := newGate(t)
	const writers = 8

	start := make(chan struct{})
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			errs <- g.Publish("adv-race", 1, fmt.Sprintf("content-%d", index))
		}(i)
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
		case errors.Is(err, impl.ErrDuplicateRepublish):
			rejected++
		default:
			t.Fatalf("concurrent Publish returned an unexpected error: %v", err)
		}
	}
	if accepted != 1 || rejected != writers-1 {
		t.Fatalf("concurrent Publish outcomes = %d accepted, %d rejected, want 1 and %d", accepted, rejected, writers-1)
	}
	if stats := g.Stats(); stats.Advisories != 1 || stats.Revisions != 1 {
		t.Fatalf("Stats after concurrent publishes = %+v, want exactly one advisory and one revision", stats)
	}
	history := g.History("adv-race")
	if len(history) != 1 || history[0].Revision != 1 {
		t.Fatalf("History after concurrent publishes = %+v, want one revision", history)
	}
}
