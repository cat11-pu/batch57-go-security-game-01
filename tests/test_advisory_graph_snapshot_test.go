package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-10"
)

func newGraph(t *testing.T) *impl.AdvisoryGraphSnapshot {
	t.Helper()
	g := impl.NewAdvisoryGraphSnapshot()
	if g == nil {
		t.Fatal("NewAdvisoryGraphSnapshot returned nil")
	}
	return g
}

func mustAdd(t *testing.T, g *impl.AdvisoryGraphSnapshot, id, title string) {
	t.Helper()
	if err := g.AddAdvisory(id, title); err != nil {
		t.Fatalf("AddAdvisory(%q, %q) failed: %v", id, title, err)
	}
}

func nodeByID(t *testing.T, g *impl.AdvisoryGraphSnapshot, id string) (impl.Node, bool) {
	t.Helper()
	for _, n := range g.Nodes() {
		if n.ID == id {
			return n, true
		}
	}
	return impl.Node{}, false
}

func sameNodeViews(left, right []impl.Node) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func sameEdgeViews(left, right []impl.Edge) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func sortedIDs(nodes []impl.Node) []string {
	ids := make([]string, 0, len(nodes))
	for _, n := range nodes {
		ids = append(ids, n.ID)
	}
	sort.Strings(ids)
	return ids
}

func sameStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func TestAddAdvisoryAppendsSequencedEvent(t *testing.T) {
	g := newGraph(t)
	if got := g.EventSeq(); got != 0 {
		t.Fatalf("EventSeq on a fresh graph = %d, want 0", got)
	}
	mustAdd(t, g, "adv-1", "First advisory")
	if got := g.EventSeq(); got != 1 {
		t.Fatalf("EventSeq after one add = %d, want 1", got)
	}
	nodes := g.Nodes()
	if len(nodes) != 1 {
		t.Fatalf("Nodes after one add = %+v, want one advisory", nodes)
	}
	if nodes[0].ID != "adv-1" || nodes[0].Title != "First advisory" {
		t.Fatalf("node = %+v, want adv-1 titled %q", nodes[0], "First advisory")
	}
	if nodes[0].Withdrawn || nodes[0].SupersededBy != "" {
		t.Fatalf("fresh node = %+v, want no withdrawal and no replacement", nodes[0])
	}
	events := g.Events()
	if len(events) != 1 || events[0].Seq != 1 || events[0].Kind == "" {
		t.Fatalf("events after one add = %+v, want one numbered event", events)
	}

	mustAdd(t, g, "adv-1", "Renamed advisory")
	if got := g.EventSeq(); got != 1 {
		t.Fatalf("repeated add moved the sequence to %d, want 1", got)
	}
	again, ok := nodeByID(t, g, "adv-1")
	if !ok || again.Title != "First advisory" {
		t.Fatalf("node after repeated add = %+v/%v, want the original title", again, ok)
	}
	if stats := g.Stats(); stats.Nodes != 1 || stats.Events != 1 {
		t.Fatalf("Stats after repeated add = %+v, want one node and one event", stats)
	}
}

func TestAddAdvisoryRejectsBlankIdentity(t *testing.T) {
	g := newGraph(t)
	if err := g.AddAdvisory("", "Nameless advisory"); !errors.Is(err, impl.ErrInvalidAdvisory) {
		t.Fatalf("AddAdvisory with a blank identity error = %v, want ErrInvalidAdvisory", err)
	}
	if nodes := g.Nodes(); len(nodes) != 0 {
		t.Fatalf("Nodes after a rejected add = %+v, want none", nodes)
	}
	if stats := g.Stats(); stats.Nodes != 0 {
		t.Fatalf("Stats after a rejected add = %+v, want no advisories", stats)
	}

	mustAdd(t, g, "adv-1", "First advisory")
	if err := g.AddAdvisory("", "Still nameless"); !errors.Is(err, impl.ErrInvalidAdvisory) {
		t.Fatalf("second blank AddAdvisory error = %v, want ErrInvalidAdvisory", err)
	}
	if nodes := g.Nodes(); len(nodes) != 1 || nodes[0].ID != "adv-1" {
		t.Fatalf("Nodes after the rejected add = %+v, want only adv-1", nodes)
	}
}

func TestSupersedeMarksNodeAndEdge(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Old advisory")
	mustAdd(t, g, "adv-2", "New advisory")
	if err := g.Supersede("adv-1", "adv-2"); err != nil {
		t.Fatalf("Supersede failed: %v", err)
	}
	old, ok := nodeByID(t, g, "adv-1")
	if !ok || old.SupersededBy != "adv-2" {
		t.Fatalf("replaced advisory = %+v/%v, want SupersededBy adv-2", old, ok)
	}
	edges := g.Edges()
	if len(edges) != 1 {
		t.Fatalf("Edges after one replacement = %+v, want one edge", edges)
	}
	if edges[0].From != "adv-1" || edges[0].To != "adv-2" || edges[0].Kind == "" {
		t.Fatalf("edge = %+v, want adv-1 -> adv-2 with a kind", edges[0])
	}

	if err := g.Supersede("adv-1", "adv-2"); err != nil {
		t.Fatalf("repeated Supersede failed: %v", err)
	}
	if again := g.Edges(); len(again) != 1 {
		t.Fatalf("Edges after repeated replacement = %+v, want the single edge", again)
	}
	if stats := g.Stats(); stats.Edges != 1 || stats.Nodes != 2 {
		t.Fatalf("Stats = %+v, want two advisories and one edge", stats)
	}
}

func TestSupersedeRequiresKnownActiveAdvisories(t *testing.T) {
	g := newGraph(t)
	if err := g.Supersede("missing", "adv-2"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Supersede with an unknown old advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	mustAdd(t, g, "adv-1", "Old advisory")
	mustAdd(t, g, "adv-2", "New advisory")
	if err := g.Supersede("adv-1", "missing"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Supersede towards an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := g.Withdraw("adv-1"); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if err := g.Supersede("adv-1", "adv-2"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Supersede of a withdrawn advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if edges := g.Edges(); len(edges) != 0 {
		t.Fatalf("Edges after rejected replacements = %+v, want none", edges)
	}
	old, ok := nodeByID(t, g, "adv-1")
	if !ok || old.SupersededBy != "" || !old.Withdrawn {
		t.Fatalf("advisory after rejected replacements = %+v/%v, want withdrawn without replacement", old, ok)
	}
}

func TestWithdrawIsIdempotentAndKeepsEdges(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Old advisory")
	mustAdd(t, g, "adv-2", "New advisory")
	mustAdd(t, g, "adv-3", "Other advisory")
	if err := g.Supersede("adv-1", "adv-2"); err != nil {
		t.Fatalf("Supersede failed: %v", err)
	}
	if err := g.Withdraw("adv-3"); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	third, ok := nodeByID(t, g, "adv-3")
	if !ok || !third.Withdrawn {
		t.Fatalf("withdrawn advisory = %+v/%v, want Withdrawn true", third, ok)
	}
	if err := g.Withdraw("adv-3"); err != nil {
		t.Fatalf("repeated Withdraw failed: %v", err)
	}
	if again, ok := nodeByID(t, g, "adv-3"); !ok || !again.Withdrawn {
		t.Fatalf("advisory after repeated Withdraw = %+v/%v, want it still withdrawn", again, ok)
	}
	if edges := g.Edges(); len(edges) != 1 || edges[0].From != "adv-1" || edges[0].To != "adv-2" {
		t.Fatalf("Edges after Withdraw = %+v, want the untouched replacement edge", edges)
	}
	if err := g.Withdraw("missing"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Withdraw of an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if edges := g.Edges(); len(edges) != 1 {
		t.Fatalf("Edges after the rejected Withdraw = %+v, want the single edge", edges)
	}
}

func TestMergeAliasUnifiesLookup(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Alias one")
	mustAdd(t, g, "adv-2", "Alias two")
	mustAdd(t, g, "adv-3", "Replacement advisory")
	if err := g.MergeAlias("adv-1", "adv-2"); err != nil {
		t.Fatalf("MergeAlias failed: %v", err)
	}
	nodes := g.Nodes()
	if len(nodes) != 2 {
		t.Fatalf("Nodes after one merge = %+v, want two classes", nodes)
	}
	survivors := 0
	for _, n := range nodes {
		if n.ID == "adv-1" || n.ID == "adv-2" {
			survivors++
		}
	}
	if survivors != 1 {
		t.Fatalf("merged classes = %+v, want exactly one of adv-1/adv-2 visible", nodes)
	}
	if stats := g.Stats(); stats.Aliases < 1 || stats.Nodes != 2 {
		t.Fatalf("Stats after one merge = %+v, want an alias class and two advisories", stats)
	}

	before := g.EventSeq()
	if err := g.MergeAlias("adv-2", "adv-1"); err != nil {
		t.Fatalf("repeated MergeAlias failed: %v", err)
	}
	if after := g.EventSeq(); after != before {
		t.Fatalf("repeated merge moved the sequence from %d to %d, want it unchanged", before, after)
	}

	if err := g.Supersede("adv-2", "adv-3"); err != nil {
		t.Fatalf("Supersede through an alias failed: %v", err)
	}
	edges := g.Edges()
	if len(edges) != 1 || edges[0].To != "adv-3" {
		t.Fatalf("Edges after a supersede through an alias = %+v, want one edge towards adv-3", edges)
	}
	if _, ok := nodeByID(t, g, edges[0].From); !ok {
		t.Fatalf("edge source %q is not a visible advisory", edges[0].From)
	}
}

func TestFreezeBlocksWritesButKeepsReads(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Old advisory")
	mustAdd(t, g, "adv-2", "New advisory")
	if err := g.Freeze(); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	frozenSeq := g.EventSeq()
	if err := g.Freeze(); err != nil {
		t.Fatalf("repeated Freeze failed: %v", err)
	}
	if got := g.EventSeq(); got != frozenSeq {
		t.Fatalf("repeated Freeze moved the sequence from %d to %d", frozenSeq, got)
	}
	if err := g.AddAdvisory("adv-3", "Blocked advisory"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("AddAdvisory while frozen error = %v, want ErrFrozen", err)
	}
	if err := g.Supersede("adv-1", "adv-2"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("Supersede while frozen error = %v, want ErrFrozen", err)
	}
	if err := g.Withdraw("adv-1"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("Withdraw while frozen error = %v, want ErrFrozen", err)
	}
	if err := g.MergeAlias("adv-1", "adv-2"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("MergeAlias while frozen error = %v, want ErrFrozen", err)
	}
	if nodes := g.Nodes(); len(nodes) != 2 {
		t.Fatalf("Nodes while frozen = %+v, want the two advisories", nodes)
	}
	if stats := g.Stats(); stats.Nodes != 2 || stats.Edges != 0 {
		t.Fatalf("Stats while frozen = %+v, want an unchanged graph", stats)
	}

	if err := g.Unfreeze(); err != nil {
		t.Fatalf("Unfreeze failed: %v", err)
	}
	mustAdd(t, g, "adv-3", "Third advisory")
	if nodes := g.Nodes(); len(nodes) != 3 {
		t.Fatalf("Nodes after Unfreeze = %+v, want three advisories", nodes)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Old advisory")
	mustAdd(t, g, "adv-2", "New advisory")
	mustAdd(t, g, "adv-3", "Other advisory")
	if err := g.Supersede("adv-1", "adv-2"); err != nil {
		t.Fatalf("Supersede failed: %v", err)
	}
	if err := g.Withdraw("adv-3"); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	if err := g.Freeze(); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if err := g.Unfreeze(); err != nil {
		t.Fatalf("Unfreeze failed: %v", err)
	}

	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Version == 0 {
		t.Fatal("Snapshot carries no version")
	}
	if snap.Seq != g.EventSeq() {
		t.Fatalf("snapshot seq = %d, want the graph sequence %d", snap.Seq, g.EventSeq())
	}

	restored := newGraph(t)
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Nodes(), g.Nodes(); !sameNodeViews(got, want) {
		t.Fatalf("restored nodes = %+v, want %+v", got, want)
	}
	if got, want := restored.Edges(), g.Edges(); !sameEdgeViews(got, want) {
		t.Fatalf("restored edges = %+v, want %+v", got, want)
	}
	if got := restored.EventSeq(); got < snap.Seq {
		t.Fatalf("restored sequence = %d, want at least the snapshot seq %d", got, snap.Seq)
	}
	if stats := restored.Stats(); stats.Nodes != 3 || stats.Edges != 1 || stats.Restored < 1 {
		t.Fatalf("restored stats = %+v, want three advisories, one edge and one restore", stats)
	}

	firstView := restored.Nodes()
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if secondView := restored.Nodes(); !sameNodeViews(secondView, firstView) {
		t.Fatalf("repeated Restore changed the nodes from %+v to %+v", firstView, secondView)
	}
	if stats := restored.Stats(); stats.Restored < 2 {
		t.Fatalf("restored stats after repeated Restore = %+v, want two restores", stats)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Old advisory")
	mustAdd(t, g, "adv-2", "New advisory")
	if err := g.Supersede("adv-1", "adv-2"); err != nil {
		t.Fatalf("Supersede failed: %v", err)
	}
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	live := newGraph(t)
	mustAdd(t, live, "keep-1", "Kept advisory")

	blankNode := snap
	blankNode.Nodes = append(append([]impl.Node(nil), snap.Nodes...), impl.Node{ID: ""})
	if err := live.Restore(blankNode); !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("Restore of a snapshot with an unnamed advisory error = %v, want ErrSnapshotCorrupt", err)
	}
	if nodes := live.Nodes(); len(nodes) != 1 || nodes[0].ID != "keep-1" {
		t.Fatalf("Nodes after the rejected restore = %+v, want only keep-1", nodes)
	}

	namelessEvent := snap
	namelessEvent.Events = append([]impl.Event(nil), snap.Events...)
	namelessEvent.Events[0].Kind = ""
	if err := live.Restore(namelessEvent); !errors.Is(err, impl.ErrSnapshotCorrupt) {
		t.Fatalf("Restore of a snapshot with an untyped event error = %v, want ErrSnapshotCorrupt", err)
	}
	if nodes := live.Nodes(); len(nodes) != 1 || nodes[0].ID != "keep-1" {
		t.Fatalf("Nodes after the second rejected restore = %+v, want only keep-1", nodes)
	}
	if seq := live.EventSeq(); seq == 0 {
		t.Fatal("the live graph lost its own event record after a rejected restore")
	}
}

func TestRestoreRejectsWrongVersionOrFields(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Old advisory")
	snap, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	live := newGraph(t)
	mustAdd(t, live, "keep-1", "Kept advisory")

	wrongVersion := snap
	wrongVersion.Version = snap.Version + 1
	if err := live.Restore(wrongVersion); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an unknown version error = %v, want ErrInvalidSnapshot", err)
	}
	negative := snap
	negative.Seq = -1
	if err := live.Restore(negative); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a negative sequence error = %v, want ErrInvalidSnapshot", err)
	}
	aheadOfEvents := snap
	aheadOfEvents.Seq = 0
	if err := live.Restore(aheadOfEvents); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot whose fields disagree error = %v, want ErrInvalidSnapshot", err)
	}
	if nodes := live.Nodes(); len(nodes) != 1 || nodes[0].ID != "keep-1" {
		t.Fatalf("Nodes after the rejected restores = %+v, want only keep-1", nodes)
	}
}

func TestConcurrentRestoresAreSerialized(t *testing.T) {
	source := newGraph(t)
	for i := 0; i < 40; i++ {
		mustAdd(t, source, fmt.Sprintf("adv-%02d", i), "Bulk advisory")
	}
	snap, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	target := newGraph(t)
	const workers = 8
	start := make(chan struct{})
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for slot := 0; slot < workers; slot++ {
		wg.Add(1)
		go func(at int) {
			defer wg.Done()
			<-start
			errs[at] = target.Restore(snap)
		}(slot)
	}
	close(start)
	wg.Wait()

	completed := 0
	for at, err := range errs {
		switch {
		case err == nil:
			completed++
		case errors.Is(err, impl.ErrRestoreBusy):
		default:
			t.Fatalf("restore worker %d error = %v, want nil or ErrRestoreBusy", at, err)
		}
	}
	if completed == 0 {
		t.Fatal("no concurrent restore completed")
	}
	if nodes := target.Nodes(); len(nodes) != 40 {
		t.Fatalf("restored nodes = %d, want 40", len(nodes))
	}
	if seq := target.EventSeq(); seq < snap.Seq {
		t.Fatalf("restored sequence = %d, want at least %d", seq, snap.Seq)
	}
}

func TestReplayAppliesContiguousEvents(t *testing.T) {
	source := newGraph(t)
	mustAdd(t, source, "adv-1", "Old advisory")
	mustAdd(t, source, "adv-2", "New advisory")
	mustAdd(t, source, "adv-3", "Other advisory")
	if err := source.Supersede("adv-1", "adv-2"); err != nil {
		t.Fatalf("Supersede failed: %v", err)
	}
	if err := source.Withdraw("adv-3"); err != nil {
		t.Fatalf("Withdraw failed: %v", err)
	}
	events := source.Events()
	if len(events) == 0 || len(events) != source.EventSeq() {
		t.Fatalf("source events = %d, want %d numbered events", len(events), source.EventSeq())
	}

	target := newGraph(t)
	if err := target.Replay(events); err != nil {
		t.Fatalf("Replay of the contiguous run failed: %v", err)
	}
	if got, want := target.EventSeq(), source.EventSeq(); got != want {
		t.Fatalf("replayed sequence = %d, want %d", got, want)
	}
	if got, want := sortedIDs(target.Nodes()), sortedIDs(source.Nodes()); !sameStrings(got, want) {
		t.Fatalf("replayed advisories = %v, want %v", got, want)
	}
	if got, want := target.Edges(), source.Edges(); !sameEdgeViews(got, want) {
		t.Fatalf("replayed edges = %+v, want %+v", got, want)
	}
	if err := target.Replay(events); !errors.Is(err, impl.ErrEventOrder) {
		t.Fatalf("Replay of an already applied run error = %v, want ErrEventOrder", err)
	}
	if got := target.EventSeq(); got != source.EventSeq() {
		t.Fatalf("rejected Replay moved the sequence to %d, want %d", got, source.EventSeq())
	}
}

func TestReplayRejectsGapAndRegression(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Old advisory")
	mustAdd(t, g, "adv-2", "New advisory")
	if got := g.EventSeq(); got != 2 {
		t.Fatalf("EventSeq after two adds = %d, want 2", got)
	}

	donor := newGraph(t)
	mustAdd(t, donor, "adv-9", "Donor advisory")
	template := donor.Events()[0]

	if err := g.Replay([]impl.Event{{Seq: 7, Kind: template.Kind, Target: template.Target}}); !errors.Is(err, impl.ErrEventGap) {
		t.Fatalf("Replay starting after a hole error = %v, want ErrEventGap", err)
	}
	if err := g.Replay([]impl.Event{{Seq: 1, Kind: template.Kind, Target: template.Target}}); !errors.Is(err, impl.ErrEventOrder) {
		t.Fatalf("Replay behind the watermark error = %v, want ErrEventOrder", err)
	}
	if got := g.EventSeq(); got != 2 {
		t.Fatalf("rejected Replay moved the sequence to %d, want 2", got)
	}
	if nodes := g.Nodes(); len(nodes) != 2 {
		t.Fatalf("rejected Replay changed the advisories to %+v", nodes)
	}
	if events := g.Events(); len(events) != 2 {
		t.Fatalf("rejected Replay changed the event record to %+v", events)
	}
	if err := g.Replay([]impl.Event{{Seq: 3, Kind: template.Kind, Target: template.Target}}); err != nil {
		t.Fatalf("Replay of the next contiguous event failed: %v", err)
	}
	if got := g.EventSeq(); got != 3 {
		t.Fatalf("EventSeq after the accepted replay = %d, want 3", got)
	}
	if nodes := g.Nodes(); len(nodes) != 3 {
		t.Fatalf("Nodes after the accepted replay = %+v, want three advisories", nodes)
	}
}

func TestAuditEventsRecordRejectionsAndKeepHistory(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Old advisory")
	before := g.Events()
	if len(before) != 1 {
		t.Fatalf("events after one add = %+v, want one event", before)
	}
	beforeSeq := g.EventSeq()

	if err := g.Freeze(); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if err := g.AddAdvisory("adv-2", "Blocked advisory"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("AddAdvisory while frozen error = %v, want ErrFrozen", err)
	}
	after := g.Events()
	if len(after) <= len(before) {
		t.Fatalf("a rejected write left the record at %d events, want more than %d", len(after), len(before))
	}
	if after[0] != before[0] {
		t.Fatalf("the first event changed from %+v to %+v", before[0], after[0])
	}
	last := after[len(after)-1]
	if last.Seq <= beforeSeq {
		t.Fatalf("audit event seq = %d, want more than %d", last.Seq, beforeSeq)
	}
	if last.Kind == "" && last.Target == "" {
		t.Fatalf("audit event = %+v, want a reason", last)
	}

	after[0].Kind = "tampered"
	if stored := g.Events(); stored[0].Kind == "tampered" {
		t.Fatal("Events returned a slice that aliases the internal record")
	}
	if seq := g.EventSeq(); seq != last.Seq {
		t.Fatalf("EventSeq = %d, want the last recorded number %d", seq, last.Seq)
	}
	if err := g.Unfreeze(); err != nil {
		t.Fatalf("Unfreeze failed: %v", err)
	}
}

func TestConcurrentReadersSeeWholeGraph(t *testing.T) {
	g := newGraph(t)
	mustAdd(t, g, "adv-1", "Old advisory")
	mustAdd(t, g, "adv-2", "New advisory")
	if err := g.Supersede("adv-1", "adv-2"); err != nil {
		t.Fatalf("Supersede failed: %v", err)
	}

	const readers = 6
	const loops = 120
	const writes = 60
	problems := make(chan string, readers+1)
	start := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < writes; i++ {
			if err := g.AddAdvisory(fmt.Sprintf("adv-w%02d", i), "Streamed advisory"); err != nil {
				problems <- fmt.Sprintf("concurrent add failed: %v", err)
				return
			}
		}
	}()

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lastEvents := -1
			for i := 0; i < loops; i++ {
				for _, n := range g.Nodes() {
					if n.ID == "" {
						problems <- "an advisory without an identity became visible"
						return
					}
				}
				for _, e := range g.Edges() {
					if e.From == "" || e.To == "" || e.Kind == "" {
						problems <- "an edge with a missing endpoint became visible"
						return
					}
				}
				events := g.EventSeq()
				if events < lastEvents {
					problems <- fmt.Sprintf("the event watermark went from %d back to %d", lastEvents, events)
					return
				}
				lastEvents = events
			}
		}()
	}

	close(start)
	wg.Wait()
	close(problems)
	for problem := range problems {
		t.Fatal(problem)
	}
	if nodes := g.Nodes(); len(nodes) != 2+writes {
		t.Fatalf("final advisory count = %d, want %d", len(nodes), 2+writes)
	}
	if stats := g.Stats(); stats.Nodes != 2+writes || stats.Edges != 1 {
		t.Fatalf("final stats = %+v, want %d advisories and one edge", stats, 2+writes)
	}
}
