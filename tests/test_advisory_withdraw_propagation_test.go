package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-06"
)

func newPropagation(t *testing.T) *impl.AdvisoryWithdrawPropagation {
	t.Helper()
	p := impl.NewAdvisoryWithdrawPropagation()
	if p == nil {
		t.Fatal("NewAdvisoryWithdrawPropagation returned nil")
	}
	return p
}

func mustPublish(t *testing.T, p *impl.AdvisoryWithdrawPropagation, id string, revision int) {
	t.Helper()
	if err := p.Publish(id, revision); err != nil {
		t.Fatalf("Publish(%q, %d) failed: %v", id, revision, err)
	}
}

func mustLink(t *testing.T, p *impl.AdvisoryWithdrawPropagation, findingID, advisoryID string) {
	t.Helper()
	if err := p.Link(findingID, advisoryID); err != nil {
		t.Fatalf("Link(%q, %q) failed: %v", findingID, advisoryID, err)
	}
}

func mustWithdraw(t *testing.T, p *impl.AdvisoryWithdrawPropagation, id, reason string, at int64) {
	t.Helper()
	if err := p.Withdraw(id, reason, at); err != nil {
		t.Fatalf("Withdraw(%q, %q, %d) failed: %v", id, reason, at, err)
	}
}

func mustReevaluate(t *testing.T, p *impl.AdvisoryWithdrawPropagation, findingID string) impl.FindingState {
	t.Helper()
	state, err := p.Reevaluate(findingID)
	if err != nil {
		t.Fatalf("Reevaluate(%q) failed: %v", findingID, err)
	}
	return state
}

func withdrawEvents(events []impl.Event) []impl.Event {
	out := make([]impl.Event, 0, len(events))
	for _, event := range events {
		if event.Kind == impl.EventWithdrawn {
			out = append(out, event)
		}
	}
	return out
}

func checkEventOrder(t *testing.T, events []impl.Event) {
	t.Helper()
	for i := 1; i < len(events); i++ {
		previous, current := events[i-1], events[i]
		if current.At < previous.At || (current.At == previous.At && current.Seq <= previous.Seq) {
			t.Fatalf("events out of order at position %d: %+v before %+v", i, previous, current)
		}
	}
}

func TestPublishAdvancesRevisionOnlyForward(t *testing.T) {
	p := newPropagation(t)
	if err := p.Publish("", 3); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Publish with a blank advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if state, err := p.Status("missing"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Status of an unknown advisory = %q/%v, want ErrAdvisoryNotFound", state, err)
	}
	mustPublish(t, p, "adv-1", 1)
	state, err := p.Status("adv-1")
	if err != nil {
		t.Fatalf("Status(adv-1) failed: %v", err)
	}
	if state != impl.AdvisoryPublished {
		t.Fatalf("Status(adv-1) = %q, want %q", state, impl.AdvisoryPublished)
	}
	if err := p.Publish("adv-1", 1); !errors.Is(err, impl.ErrStaleRevision) {
		t.Fatalf("Publish with the same revision error = %v, want ErrStaleRevision", err)
	}
	if err := p.Publish("adv-1", 0); !errors.Is(err, impl.ErrStaleRevision) {
		t.Fatalf("Publish with a lower revision error = %v, want ErrStaleRevision", err)
	}
	mustPublish(t, p, "adv-1", 6)
	state, err = p.Status("adv-1")
	if err != nil || state != impl.AdvisoryPublished {
		t.Fatalf("Status after a newer publish = %q/%v, want %q", state, err, impl.AdvisoryPublished)
	}
	stats := p.Stats()
	if stats.Advisories != 1 || stats.Published != 1 || stats.Withdrawn != 0 {
		t.Fatalf("Stats after publish = %+v, want exactly one published advisory", stats)
	}
}

func TestWithdrawRejectsUnknownAdvisory(t *testing.T) {
	p := newPropagation(t)
	if err := p.Withdraw("", "规则误判", 10); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Withdraw with a blank advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := p.Withdraw("missing", "规则误判", 10); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Withdraw of an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	stats := p.Stats()
	if stats.Advisories != 0 || stats.Withdrawn != 0 || stats.Events != 0 {
		t.Fatalf("Stats after rejected withdraws = %+v, want no advisories and no events", stats)
	}
}

func TestWithdrawRequiresReason(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 1)
	if err := p.Withdraw("adv-1", "", 10); !errors.Is(err, impl.ErrReasonRequired) {
		t.Fatalf("Withdraw with an empty reason error = %v, want ErrReasonRequired", err)
	}
	if err := p.Withdraw("adv-1", " \t\n ", 10); !errors.Is(err, impl.ErrReasonRequired) {
		t.Fatalf("Withdraw with a blank reason error = %v, want ErrReasonRequired", err)
	}
	state, err := p.Status("adv-1")
	if err != nil || state != impl.AdvisoryPublished {
		t.Fatalf("state after rejected withdraws = %q/%v, want %q", state, err, impl.AdvisoryPublished)
	}
	if events := withdrawEvents(p.Events("adv-1")); len(events) != 0 {
		t.Fatalf("withdraw events after rejected withdraws = %d, want 0", len(events))
	}
}

func TestWithdrawRequiresPositiveTime(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 2)
	if err := p.Withdraw("adv-1", "规则误判", 0); err == nil {
		t.Fatal("Withdraw at time 0 was accepted, want a rejection")
	}
	if err := p.Withdraw("adv-1", "规则误判", -9); err == nil {
		t.Fatal("Withdraw at a negative time was accepted, want a rejection")
	}
	state, err := p.Status("adv-1")
	if err != nil || state != impl.AdvisoryPublished {
		t.Fatalf("state after rejected times = %q/%v, want %q", state, err, impl.AdvisoryPublished)
	}
	if events := withdrawEvents(p.Events("adv-1")); len(events) != 0 {
		t.Fatalf("withdraw events after rejected times = %d, want 0", len(events))
	}
	mustWithdraw(t, p, "adv-1", "规则误判", 12)
}

func TestWithdrawKeepsAdvisoryAndIsIdempotent(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 2)
	mustLink(t, p, "find-1", "adv-1")
	mustWithdraw(t, p, "adv-1", "规则误判", 40)
	state, err := p.Status("adv-1")
	if err != nil || state != impl.AdvisoryWithdrawn {
		t.Fatalf("state after withdraw = %q/%v, want %q", state, err, impl.AdvisoryWithdrawn)
	}
	events := withdrawEvents(p.Events("adv-1"))
	if len(events) != 1 {
		t.Fatalf("withdraw events = %d, want 1", len(events))
	}
	if events[0].Reason != "规则误判" || events[0].At != 40 {
		t.Fatalf("first withdraw event = %+v, want reason 规则误判 at 40", events[0])
	}
	if err := p.Withdraw("adv-1", "another reason", 90); err != nil {
		t.Fatalf("repeated Withdraw failed: %v", err)
	}
	events = withdrawEvents(p.Events("adv-1"))
	if len(events) != 1 {
		t.Fatalf("withdraw events after a repeated withdraw = %d, want 1", len(events))
	}
	if events[0].Reason != "规则误判" || events[0].At != 40 {
		t.Fatalf("withdraw event after a repeated withdraw = %+v, want the first reason and time", events[0])
	}
	state, err = p.Status("adv-1")
	if err != nil || state != impl.AdvisoryWithdrawn {
		t.Fatalf("state after a repeated withdraw = %q/%v, want %q", state, err, impl.AdvisoryWithdrawn)
	}
	if findings := p.Findings("adv-1"); len(findings) != 1 || findings[0] != "find-1" {
		t.Fatalf("Findings after a repeated withdraw = %v, want [find-1]", findings)
	}
	checkEventOrder(t, p.Events("adv-1"))
}

func TestWithdrawMarksLinkedFindingsPending(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 1)
	mustLink(t, p, "find-2", "adv-1")
	mustLink(t, p, "find-1", "adv-1")
	if state := mustReevaluate(t, p, "find-1"); state != impl.FindingLinked {
		t.Fatalf("judgement before withdraw = %q, want %q", state, impl.FindingLinked)
	}
	mustWithdraw(t, p, "adv-1", "规则误判", 25)
	for _, id := range []string{"find-1", "find-2"} {
		if state := mustReevaluate(t, p, id); state != impl.FindingPending {
			t.Fatalf("judgement of %s after withdraw = %q, want %q", id, state, impl.FindingPending)
		}
	}
	findings := p.Findings("adv-1")
	if len(findings) != 2 || findings[0] != "find-1" || findings[1] != "find-2" {
		t.Fatalf("Findings after withdraw = %v, want [find-1 find-2]", findings)
	}
	stats := p.Stats()
	if stats.Withdrawn != 1 || stats.Pending != 2 || stats.Linked != 0 {
		t.Fatalf("Stats after withdraw = %+v, want one withdrawn advisory and two pending findings", stats)
	}
}

func TestReevaluateUnknownFinding(t *testing.T) {
	p := newPropagation(t)
	if _, err := p.Reevaluate(""); !errors.Is(err, impl.ErrFindingNotFound) {
		t.Fatalf("Reevaluate of a blank finding error = %v, want ErrFindingNotFound", err)
	}
	if _, err := p.Reevaluate("ghost"); !errors.Is(err, impl.ErrFindingNotFound) {
		t.Fatalf("Reevaluate of a never linked finding error = %v, want ErrFindingNotFound", err)
	}
	mustPublish(t, p, "adv-1", 1)
	if _, err := p.Reevaluate("ghost"); !errors.Is(err, impl.ErrFindingNotFound) {
		t.Fatalf("Reevaluate of a never linked finding with an advisory present error = %v, want ErrFindingNotFound", err)
	}
	if stats := p.Stats(); stats.Findings != 0 {
		t.Fatalf("Stats findings after rejected lookups = %d, want 0", stats.Findings)
	}
}

func TestLinkValidatesIdentifiers(t *testing.T) {
	p := newPropagation(t)
	if err := p.Link("", "adv-1"); !errors.Is(err, impl.ErrFindingNotFound) {
		t.Fatalf("Link with a blank finding error = %v, want ErrFindingNotFound", err)
	}
	if err := p.Link("find-1", ""); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Link with a blank advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := p.Link("find-1", "missing"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Link to an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	mustPublish(t, p, "adv-1", 1)
	mustLink(t, p, "find-1", "adv-1")
	if state := mustReevaluate(t, p, "find-1"); state != impl.FindingLinked {
		t.Fatalf("judgement after link = %q, want %q", state, impl.FindingLinked)
	}
	stats := p.Stats()
	if stats.Findings != 1 || stats.Links != 1 || stats.Linked != 1 {
		t.Fatalf("Stats after one link = %+v, want one linked finding and one link", stats)
	}
}

func TestLinkRejectsDuplicateActiveLink(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 1)
	mustLink(t, p, "find-1", "adv-1")
	if err := p.Link("find-1", "adv-1"); !errors.Is(err, impl.ErrLinkExists) {
		t.Fatalf("second Link error = %v, want ErrLinkExists", err)
	}
	if findings := p.Findings("adv-1"); len(findings) != 1 {
		t.Fatalf("Findings after a duplicate link = %v, want one entry", findings)
	}
	if edges := p.Edges(); len(edges) != 1 {
		t.Fatalf("Edges after a duplicate link = %v, want one edge", edges)
	}
	if stats := p.Stats(); stats.Links != 1 {
		t.Fatalf("Stats links after a duplicate link = %d, want 1", stats.Links)
	}
}

func TestUnlinkClearsFindingAndRelinkCreatesNewLink(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 1)
	mustLink(t, p, "find-1", "adv-1")
	if err := p.Unlink("find-1", "missing"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Unlink from an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := p.Unlink("ghost", "adv-1"); !errors.Is(err, impl.ErrFindingNotFound) {
		t.Fatalf("Unlink of a never linked finding error = %v, want ErrFindingNotFound", err)
	}
	if err := p.Unlink("find-1", "adv-1"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if state := mustReevaluate(t, p, "find-1"); state != impl.FindingCleared {
		t.Fatalf("judgement after unlink = %q, want %q", state, impl.FindingCleared)
	}
	if findings := p.Findings("adv-1"); len(findings) != 0 {
		t.Fatalf("Findings after unlink = %v, want none", findings)
	}
	if edges := p.Edges(); len(edges) != 0 {
		t.Fatalf("Edges after unlink = %v, want none", edges)
	}
	if err := p.Unlink("find-1", "adv-1"); err != nil {
		t.Fatalf("repeated Unlink failed: %v", err)
	}
	mustLink(t, p, "find-1", "adv-1")
	if state := mustReevaluate(t, p, "find-1"); state != impl.FindingLinked {
		t.Fatalf("judgement after relink = %q, want %q", state, impl.FindingLinked)
	}
	if findings := p.Findings("adv-1"); len(findings) != 1 || findings[0] != "find-1" {
		t.Fatalf("Findings after relink = %v, want [find-1]", findings)
	}
	if stats := p.Stats(); stats.Findings != 1 || stats.Links != 1 {
		t.Fatalf("Stats after relink = %+v, want one finding and one active link", stats)
	}
}

func TestNewAdvisoryLinkLiftsPending(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 1)
	mustLink(t, p, "find-1", "adv-1")
	mustWithdraw(t, p, "adv-1", "规则误判", 30)
	if state := mustReevaluate(t, p, "find-1"); state != impl.FindingPending {
		t.Fatalf("judgement after withdraw = %q, want %q", state, impl.FindingPending)
	}
	mustPublish(t, p, "adv-2", 1)
	mustLink(t, p, "find-1", "adv-2")
	if state := mustReevaluate(t, p, "find-1"); state != impl.FindingLinked {
		t.Fatalf("judgement after linking a new advisory = %q, want %q", state, impl.FindingLinked)
	}
	if findings := p.Findings("adv-2"); len(findings) != 1 || findings[0] != "find-1" {
		t.Fatalf("Findings of the new advisory = %v, want [find-1]", findings)
	}
	if findings := p.Findings("adv-1"); len(findings) != 1 || findings[0] != "find-1" {
		t.Fatalf("Findings of the withdrawn advisory = %v, want the original link kept", findings)
	}
	mustWithdraw(t, p, "adv-2", "规则误判", 60)
	if state := mustReevaluate(t, p, "find-1"); state != impl.FindingPending {
		t.Fatalf("judgement after the second withdraw = %q, want %q", state, impl.FindingPending)
	}
	if stats := p.Stats(); stats.Pending != 1 || stats.Linked != 0 || stats.Withdrawn != 2 {
		t.Fatalf("Stats after the second withdraw = %+v, want two withdrawn advisories and one pending finding", stats)
	}
}

func TestUnlinkKeepsJudgementDrivenByOtherAdvisory(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 1)
	mustPublish(t, p, "adv-2", 1)
	mustLink(t, p, "find-1", "adv-1")
	mustLink(t, p, "find-1", "adv-2")
	if state := mustReevaluate(t, p, "find-1"); state != impl.FindingLinked {
		t.Fatalf("judgement with two published advisories = %q, want %q", state, impl.FindingLinked)
	}
	if err := p.Unlink("find-1", "adv-1"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	if state := mustReevaluate(t, p, "find-1"); state != impl.FindingLinked {
		t.Fatalf("judgement after dropping one of two links = %q, want %q", state, impl.FindingLinked)
	}
	if findings := p.Findings("adv-1"); len(findings) != 0 {
		t.Fatalf("Findings of the unlinked advisory = %v, want none", findings)
	}
	if findings := p.Findings("adv-2"); len(findings) != 1 || findings[0] != "find-1" {
		t.Fatalf("Findings of the remaining advisory = %v, want [find-1]", findings)
	}
	if stats := p.Stats(); stats.Links != 1 || stats.Linked != 1 {
		t.Fatalf("Stats after unlink = %+v, want one active link and one linked finding", stats)
	}
}

func TestNodesAndEdgesKeepWithdrawnGraph(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 2)
	mustLink(t, p, "find-1", "adv-1")
	mustLink(t, p, "find-2", "adv-1")
	mustWithdraw(t, p, "adv-1", "规则误判", 15)
	nodes := p.Nodes()
	want := []string{"adv-1", "find-1", "find-2"}
	if len(nodes) != len(want) {
		t.Fatalf("Nodes after withdraw = %v, want %v", nodes, want)
	}
	for i := range want {
		if nodes[i] != want[i] {
			t.Fatalf("Nodes after withdraw = %v, want %v", nodes, want)
		}
	}
	edges := p.Edges()
	if len(edges) != 2 || edges[0] != [2]string{"adv-1", "find-1"} || edges[1] != [2]string{"adv-1", "find-2"} {
		t.Fatalf("Edges after withdraw = %v, want the two advisory-to-finding pairs", edges)
	}
	if err := p.Unlink("find-2", "adv-1"); err != nil {
		t.Fatalf("Unlink failed: %v", err)
	}
	edges = p.Edges()
	if len(edges) != 1 || edges[0] != [2]string{"adv-1", "find-1"} {
		t.Fatalf("Edges after unlink = %v, want only the remaining pair", edges)
	}
	if nodes = p.Nodes(); len(nodes) != 3 {
		t.Fatalf("Nodes after unlink = %v, want the withdrawn advisory and both findings", nodes)
	}
}

func TestSnapshotRestoreKeepsWithdrawAndPending(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 2)
	mustLink(t, p, "find-1", "adv-1")
	mustLink(t, p, "find-2", "adv-1")
	mustWithdraw(t, p, "adv-1", "规则误判", 77)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newPropagation(t)
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if stats := restored.Stats(); stats.Advisories != 0 || stats.Findings != 0 {
		t.Fatalf("Stats after a rejected Restore = %+v, want an empty graph", stats)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, err := restored.Status("adv-1")
	if err != nil || state != impl.AdvisoryWithdrawn {
		t.Fatalf("restored advisory state = %q/%v, want %q", state, err, impl.AdvisoryWithdrawn)
	}
	findings := restored.Findings("adv-1")
	if len(findings) != 2 || findings[0] != "find-1" || findings[1] != "find-2" {
		t.Fatalf("restored findings = %v, want [find-1 find-2]", findings)
	}
	if state := mustReevaluate(t, restored, "find-1"); state != impl.FindingPending {
		t.Fatalf("restored judgement = %q, want %q", state, impl.FindingPending)
	}
	events := withdrawEvents(restored.Events("adv-1"))
	if len(events) != 1 || events[0].Reason != "规则误判" || events[0].At != 77 {
		t.Fatalf("restored withdraw events = %+v, want one event with the original reason and time", events)
	}

	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("second Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	state, err = restored.Status("adv-1")
	if err != nil || state != impl.AdvisoryWithdrawn {
		t.Fatalf("restored state after a rejected Restore = %q/%v, want the state from the good snapshot", state, err)
	}
	if findings := restored.Findings("adv-1"); len(findings) != 2 {
		t.Fatalf("restored findings after a rejected Restore = %v, want both findings", findings)
	}
}

func TestConcurrentSummariesSeeAtomicWithdraw(t *testing.T) {
	p := newPropagation(t)
	mustPublish(t, p, "adv-1", 1)
	mustLink(t, p, "find-1", "adv-1")

	const readers = 8
	const loops = 120
	type observation struct {
		withdrawn int
		linked    int
		pending   int
		findings  int
	}
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				stats := p.Stats()
				out <- observation{
					withdrawn: stats.Withdrawn,
					linked:    stats.Linked,
					pending:   stats.Pending,
					findings:  stats.Findings,
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustWithdraw(t, p, "adv-1", "规则误判", 33)
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if obs.findings != 1 {
			t.Fatalf("findings visible during a withdraw = %d, want 1", obs.findings)
		}
		switch {
		case obs.withdrawn == 0 && obs.linked == 1 && obs.pending == 0:
		case obs.withdrawn == 1 && obs.linked == 0 && obs.pending == 1:
		default:
			t.Fatalf("torn summary during a withdraw: withdrawn=%d linked=%d pending=%d", obs.withdrawn, obs.linked, obs.pending)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d summaries, want %d", seen, readers*loops)
	}
}
