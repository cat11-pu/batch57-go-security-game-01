package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-07"
)

func newResolver(t *testing.T, maxChainLen int) *impl.SupersedeChainResolver {
	t.Helper()
	r := impl.NewSupersedeChainResolver(maxChainLen)
	if r == nil {
		t.Fatal("NewSupersedeChainResolver returned nil")
	}
	return r
}

func mustAdd(t *testing.T, r *impl.SupersedeChainResolver, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := r.AddAdvisory(id); err != nil {
			t.Fatalf("AddAdvisory(%q) failed: %v", id, err)
		}
	}
}

func mustSupersede(t *testing.T, r *impl.SupersedeChainResolver, oldID, newID string) {
	t.Helper()
	if err := r.Supersede(oldID, newID); err != nil {
		t.Fatalf("Supersede(%q, %q) failed: %v", oldID, newID, err)
	}
}

func mustResolve(t *testing.T, r *impl.SupersedeChainResolver, id string) impl.Terminal {
	t.Helper()
	terminal, err := r.Resolve(id)
	if err != nil {
		t.Fatalf("Resolve(%q) failed: %v", id, err)
	}
	return terminal
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func equalPairs(got, want [][2]string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestAddAdvisoryRejectsBlankAndDuplicate(t *testing.T) {
	r := newResolver(t, 10)
	if err := r.AddAdvisory(""); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("AddAdvisory with a blank identifier error = %v, want ErrAdvisoryNotFound", err)
	}
	mustAdd(t, r, "adv-a")
	if err := r.AddAdvisory("adv-a"); !errors.Is(err, impl.ErrAdvisoryExists) {
		t.Fatalf("duplicate AddAdvisory error = %v, want ErrAdvisoryExists", err)
	}
	mustAdd(t, r, "adv-b")
	stats := r.Stats()
	if stats.Advisories != 2 || stats.Edges != 0 || stats.Withdrawn != 0 {
		t.Fatalf("Stats after two adds = %+v, want two advisories and no edges", stats)
	}
	if nodes := r.Nodes(); !equalStrings(nodes, []string{"adv-a", "adv-b"}) {
		t.Fatalf("Nodes = %v, want [adv-a adv-b]", nodes)
	}
	if next, ok := r.Successor("adv-a"); ok || next != "" {
		t.Fatalf("Successor of a fresh advisory = %q/%v, want no successor", next, ok)
	}
}

func TestSupersedeRequiresRegisteredActiveEndpoints(t *testing.T) {
	r := newResolver(t, 5)
	if err := r.Supersede("", "adv-b"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Supersede with a blank source error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := r.Supersede("adv-a", ""); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Supersede with a blank target error = %v, want ErrAdvisoryNotFound", err)
	}
	mustAdd(t, r, "adv-a", "adv-b", "adv-c")
	if err := r.Supersede("adv-a", "adv-ghost"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Supersede to an unregistered advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := r.Supersede("adv-ghost", "adv-b"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Supersede from an unregistered advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := r.Withdraw("adv-a"); err != nil {
		t.Fatalf("Withdraw(adv-a) failed: %v", err)
	}
	if err := r.Supersede("adv-a", "adv-b"); !errors.Is(err, impl.ErrWithdrawnSource) {
		t.Fatalf("Supersede from a withdrawn advisory error = %v, want ErrWithdrawnSource", err)
	}
	if err := r.Supersede("adv-a", "adv-c"); !errors.Is(err, impl.ErrWithdrawnSource) {
		t.Fatalf("second Supersede from a withdrawn advisory error = %v, want ErrWithdrawnSource", err)
	}
	if edges := r.Edges(); len(edges) != 0 {
		t.Fatalf("Edges after rejected supersedes = %v, want none", edges)
	}
	if next, ok := r.Successor("adv-a"); ok || next != "" {
		t.Fatalf("Successor of the rejected source = %q/%v, want no successor", next, ok)
	}
	mustSupersede(t, r, "adv-b", "adv-c")
	terminal := mustResolve(t, r, "adv-b")
	if terminal.ID != "adv-c" || !equalStrings(terminal.Path, []string{"adv-b", "adv-c"}) {
		t.Fatalf("Resolve(adv-b) = %+v, want terminal adv-c with path [adv-b adv-c]", terminal)
	}
}

func TestSupersedeAllowsOnlyOneSuccessor(t *testing.T) {
	r := newResolver(t, 5)
	mustAdd(t, r, "adv-a", "adv-b", "adv-c")
	mustSupersede(t, r, "adv-a", "adv-b")
	if err := r.Supersede("adv-a", "adv-c"); !errors.Is(err, impl.ErrMultipleSuccessors) {
		t.Fatalf("second successor error = %v, want ErrMultipleSuccessors", err)
	}
	if err := r.Supersede("adv-a", "adv-b"); !errors.Is(err, impl.ErrMultipleSuccessors) {
		t.Fatalf("repeated supersede to the same target error = %v, want ErrMultipleSuccessors", err)
	}
	if next, ok := r.Successor("adv-a"); !ok || next != "adv-b" {
		t.Fatalf("Successor(adv-a) = %q/%v, want adv-b", next, ok)
	}
	if edges := r.Edges(); !equalPairs(edges, [][2]string{{"adv-a", "adv-b"}}) {
		t.Fatalf("Edges after a rejected second successor = %v, want only [adv-a adv-b]", edges)
	}
	terminal := mustResolve(t, r, "adv-a")
	if terminal.ID != "adv-b" || !equalStrings(terminal.Path, []string{"adv-a", "adv-b"}) {
		t.Fatalf("Resolve(adv-a) = %+v, want terminal adv-b with path [adv-a adv-b]", terminal)
	}
}

func TestSupersedeRejectsCycle(t *testing.T) {
	r := newResolver(t, 5)
	mustAdd(t, r, "adv-a", "adv-b", "adv-c")
	mustSupersede(t, r, "adv-a", "adv-b")
	if err := r.Supersede("adv-b", "adv-a"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("two-node cycle error = %v, want ErrCycle", err)
	}
	if next, ok := r.Successor("adv-b"); ok || next != "" {
		t.Fatalf("Successor(adv-b) after a rejected cycle = %q/%v, want no successor", next, ok)
	}
	if edges := r.Edges(); !equalPairs(edges, [][2]string{{"adv-a", "adv-b"}}) {
		t.Fatalf("Edges after a rejected two-node cycle = %v, want only [adv-a adv-b]", edges)
	}
	if err := r.Supersede("adv-c", "adv-c"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("self cycle error = %v, want ErrCycle", err)
	}
	if next, ok := r.Successor("adv-c"); ok || next != "" {
		t.Fatalf("Successor(adv-c) after a rejected self cycle = %q/%v, want no successor", next, ok)
	}
	if edges := r.Edges(); !equalPairs(edges, [][2]string{{"adv-a", "adv-b"}}) {
		t.Fatalf("Edges after the rejected cycles = %v, want only [adv-a adv-b]", edges)
	}
	terminal := mustResolve(t, r, "adv-a")
	if terminal.ID != "adv-b" || !equalStrings(terminal.Path, []string{"adv-a", "adv-b"}) {
		t.Fatalf("Resolve(adv-a) after the rejected cycles = %+v, want terminal adv-b", terminal)
	}
}

func TestResolveFollowsWholeChain(t *testing.T) {
	r := newResolver(t, 6)
	mustAdd(t, r, "adv-a", "adv-b", "adv-c", "adv-d")
	mustSupersede(t, r, "adv-a", "adv-b")
	mustSupersede(t, r, "adv-b", "adv-c")
	mustSupersede(t, r, "adv-c", "adv-d")

	terminal := mustResolve(t, r, "adv-a")
	if terminal.ID != "adv-d" || !equalStrings(terminal.Path, []string{"adv-a", "adv-b", "adv-c", "adv-d"}) {
		t.Fatalf("Resolve(adv-a) = %+v, want terminal adv-d with the whole path", terminal)
	}
	terminal = mustResolve(t, r, "adv-b")
	if terminal.ID != "adv-d" || !equalStrings(terminal.Path, []string{"adv-b", "adv-c", "adv-d"}) {
		t.Fatalf("Resolve(adv-b) = %+v, want terminal adv-d with the remaining path", terminal)
	}
	terminal = mustResolve(t, r, "adv-d")
	if terminal.ID != "adv-d" || !equalStrings(terminal.Path, []string{"adv-d"}) {
		t.Fatalf("Resolve(adv-d) = %+v, want the single-advisory chain", terminal)
	}
	if _, err := r.Resolve("adv-ghost"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Resolve of an unregistered advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if _, err := r.Resolve(""); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Resolve of a blank advisory error = %v, want ErrAdvisoryNotFound", err)
	}
}

func TestPathMatchesResolveAndReturnsCopy(t *testing.T) {
	r := newResolver(t, 5)
	mustAdd(t, r, "adv-a", "adv-b", "adv-c")
	mustSupersede(t, r, "adv-a", "adv-b")
	mustSupersede(t, r, "adv-b", "adv-c")

	terminal := mustResolve(t, r, "adv-a")
	path, err := r.Path("adv-a")
	if err != nil {
		t.Fatalf("Path(adv-a) failed: %v", err)
	}
	if !equalStrings(path, terminal.Path) {
		t.Fatalf("Path(adv-a) = %v, want the Resolve path %v", path, terminal.Path)
	}
	if !equalStrings(path, []string{"adv-a", "adv-b", "adv-c"}) {
		t.Fatalf("Path(adv-a) = %v, want [adv-a adv-b adv-c]", path)
	}
	path[0] = "tampered"
	path = append(path, "extra")
	again, err := r.Path("adv-a")
	if err != nil {
		t.Fatalf("second Path(adv-a) failed: %v", err)
	}
	if !equalStrings(again, []string{"adv-a", "adv-b", "adv-c"}) {
		t.Fatalf("Path after the caller changed its copy = %v, want the original chain", again)
	}
	terminalPath, err := r.Path("adv-c")
	if err != nil || !equalStrings(terminalPath, []string{"adv-c"}) {
		t.Fatalf("Path(adv-c) = %v/%v, want [adv-c]", terminalPath, err)
	}
	if _, err := r.Path("adv-ghost"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Path of an unregistered advisory error = %v, want ErrAdvisoryNotFound", err)
	}
}

func TestWithdrawBreaksChainThroughAnyNode(t *testing.T) {
	r := newResolver(t, 5)
	mustAdd(t, r, "adv-a", "adv-b", "adv-c")
	mustSupersede(t, r, "adv-a", "adv-b")
	mustSupersede(t, r, "adv-b", "adv-c")

	if err := r.Withdraw("adv-b"); err != nil {
		t.Fatalf("Withdraw(adv-b) failed: %v", err)
	}
	if _, err := r.Resolve("adv-a"); !errors.Is(err, impl.ErrTerminalWithdrawn) {
		t.Fatalf("Resolve through a withdrawn advisory error = %v, want ErrTerminalWithdrawn", err)
	}
	if _, err := r.Path("adv-a"); !errors.Is(err, impl.ErrTerminalWithdrawn) {
		t.Fatalf("Path through a withdrawn advisory error = %v, want ErrTerminalWithdrawn", err)
	}
	if _, err := r.Resolve("adv-b"); !errors.Is(err, impl.ErrTerminalWithdrawn) {
		t.Fatalf("Resolve from a withdrawn advisory error = %v, want ErrTerminalWithdrawn", err)
	}
	terminal := mustResolve(t, r, "adv-c")
	if terminal.ID != "adv-c" || !equalStrings(terminal.Path, []string{"adv-c"}) {
		t.Fatalf("Resolve(adv-c) = %+v, want the unaffected single-advisory chain", terminal)
	}
	if err := r.Withdraw("adv-b"); err != nil {
		t.Fatalf("repeated Withdraw(adv-b) failed: %v", err)
	}
	if _, err := r.Resolve("adv-a"); !errors.Is(err, impl.ErrTerminalWithdrawn) {
		t.Fatalf("Resolve after a repeated withdraw error = %v, want ErrTerminalWithdrawn", err)
	}
	if err := r.Withdraw("adv-ghost"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Withdraw of an unregistered advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := r.Withdraw(""); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Withdraw of a blank advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if edges := r.Edges(); len(edges) != 2 {
		t.Fatalf("Edges after a withdraw = %v, want both edges kept", edges)
	}
	if stats := r.Stats(); stats.Withdrawn != 1 || stats.Advisories != 3 {
		t.Fatalf("Stats after a withdraw = %+v, want one withdrawn advisory out of three", stats)
	}
}

func TestChainLengthBudgetOnSupersede(t *testing.T) {
	r := newResolver(t, 3)
	mustAdd(t, r, "adv-a", "adv-b", "adv-c", "adv-d", "adv-p")
	mustSupersede(t, r, "adv-a", "adv-b")
	mustSupersede(t, r, "adv-b", "adv-c")
	if err := r.Supersede("adv-c", "adv-d"); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("supersede past the node budget error = %v, want ErrChainTooLong", err)
	}
	if next, ok := r.Successor("adv-c"); ok || next != "" {
		t.Fatalf("Successor(adv-c) after a rejected long chain = %q/%v, want no successor", next, ok)
	}
	if err := r.Supersede("adv-p", "adv-a"); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("supersede that lengthens an existing chain error = %v, want ErrChainTooLong", err)
	}
	if next, ok := r.Successor("adv-p"); ok || next != "" {
		t.Fatalf("Successor(adv-p) after a rejected prefix = %q/%v, want no successor", next, ok)
	}
	terminal := mustResolve(t, r, "adv-a")
	if terminal.ID != "adv-c" || !equalStrings(terminal.Path, []string{"adv-a", "adv-b", "adv-c"}) {
		t.Fatalf("Resolve(adv-a) = %+v, want the three-advisory chain", terminal)
	}
	mustSupersede(t, r, "adv-d", "adv-p")
	terminal = mustResolve(t, r, "adv-d")
	if terminal.ID != "adv-p" || !equalStrings(terminal.Path, []string{"adv-d", "adv-p"}) {
		t.Fatalf("Resolve(adv-d) = %+v, want terminal adv-p", terminal)
	}
	if stats := r.Stats(); stats.Edges != 3 {
		t.Fatalf("Stats edges after the budget checks = %d, want 3", stats.Edges)
	}
}

func TestNonPositiveBudgetAllowsSingleNodeOnly(t *testing.T) {
	r := newResolver(t, 0)
	mustAdd(t, r, "adv-a", "adv-b")
	terminal := mustResolve(t, r, "adv-a")
	if terminal.ID != "adv-a" || !equalStrings(terminal.Path, []string{"adv-a"}) {
		t.Fatalf("Resolve(adv-a) with a non-positive budget = %+v, want the single-advisory chain", terminal)
	}
	if err := r.Supersede("adv-a", "adv-b"); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("supersede with a zero budget error = %v, want ErrChainTooLong", err)
	}
	if edges := r.Edges(); len(edges) != 0 {
		t.Fatalf("Edges with a zero budget = %v, want none", edges)
	}

	negative := newResolver(t, -2)
	mustAdd(t, negative, "adv-x", "adv-y")
	if terminal := mustResolve(t, negative, "adv-x"); terminal.ID != "adv-x" {
		t.Fatalf("Resolve(adv-x) with a negative budget = %+v, want adv-x", terminal)
	}
	if err := negative.Supersede("adv-x", "adv-y"); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("supersede with a negative budget error = %v, want ErrChainTooLong", err)
	}

	one := newResolver(t, 1)
	mustAdd(t, one, "adv-m", "adv-n")
	if terminal := mustResolve(t, one, "adv-m"); terminal.ID != "adv-m" {
		t.Fatalf("Resolve(adv-m) with a one-node budget = %+v, want adv-m", terminal)
	}
	if err := one.Supersede("adv-m", "adv-n"); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("supersede with a one-node budget error = %v, want ErrChainTooLong", err)
	}
}

func TestSuccessorReportsDirectStepOnly(t *testing.T) {
	r := newResolver(t, 5)
	mustAdd(t, r, "adv-a", "adv-b", "adv-c")
	mustSupersede(t, r, "adv-a", "adv-b")
	mustSupersede(t, r, "adv-b", "adv-c")

	if next, ok := r.Successor("adv-a"); !ok || next != "adv-b" {
		t.Fatalf("Successor(adv-a) = %q/%v, want the direct successor adv-b", next, ok)
	}
	if next, ok := r.Successor("adv-b"); !ok || next != "adv-c" {
		t.Fatalf("Successor(adv-b) = %q/%v, want the direct successor adv-c", next, ok)
	}
	if next, ok := r.Successor("adv-c"); ok || next != "" {
		t.Fatalf("Successor of the chain terminal = %q/%v, want no successor", next, ok)
	}
	if next, ok := r.Successor("adv-ghost"); ok || next != "" {
		t.Fatalf("Successor of an unregistered advisory = %q/%v, want no successor", next, ok)
	}
	if next, ok := r.Successor(""); ok || next != "" {
		t.Fatalf("Successor of a blank advisory = %q/%v, want no successor", next, ok)
	}
}

func TestRootsNodesEdgesAreSortedCopies(t *testing.T) {
	r := newResolver(t, 5)
	mustAdd(t, r, "adv-c", "adv-a", "adv-b", "adv-d")
	mustSupersede(t, r, "adv-c", "adv-a")
	mustSupersede(t, r, "adv-a", "adv-b")

	if roots := r.Roots(); !equalStrings(roots, []string{"adv-c", "adv-d"}) {
		t.Fatalf("Roots = %v, want [adv-c adv-d]", roots)
	}
	nodes := r.Nodes()
	if !equalStrings(nodes, []string{"adv-a", "adv-b", "adv-c", "adv-d"}) {
		t.Fatalf("Nodes = %v, want the four advisories in ascending order", nodes)
	}
	edges := r.Edges()
	want := [][2]string{{"adv-a", "adv-b"}, {"adv-c", "adv-a"}}
	if !equalPairs(edges, want) {
		t.Fatalf("Edges = %v, want %v", edges, want)
	}
	nodes[0] = "tampered"
	edges[0][0] = "tampered"
	if again := r.Nodes(); !equalStrings(again, []string{"adv-a", "adv-b", "adv-c", "adv-d"}) {
		t.Fatalf("Nodes after the caller changed its copy = %v, want the original order", again)
	}
	if again := r.Edges(); !equalPairs(again, want) {
		t.Fatalf("Edges after the caller changed its copy = %v, want %v", again, want)
	}
	if err := r.Withdraw("adv-d"); err != nil {
		t.Fatalf("Withdraw(adv-d) failed: %v", err)
	}
	if roots := r.Roots(); !equalStrings(roots, []string{"adv-c"}) {
		t.Fatalf("Roots after a withdraw = %v, want [adv-c]", roots)
	}
}

func TestValidateAcceptsConsistentGraph(t *testing.T) {
	r := newResolver(t, 4)
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate on an empty graph = %v, want nil", err)
	}
	mustAdd(t, r, "adv-a", "adv-b", "adv-c", "adv-d")
	mustSupersede(t, r, "adv-a", "adv-b")
	mustSupersede(t, r, "adv-b", "adv-c")
	mustSupersede(t, r, "adv-c", "adv-d")
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate on a four-advisory chain = %v, want nil", err)
	}
	if err := r.Withdraw("adv-b"); err != nil {
		t.Fatalf("Withdraw(adv-b) failed: %v", err)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate after a withdraw = %v, want nil", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newResolver(t, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if err := restored.Validate(); err != nil {
		t.Fatalf("Validate after a restore = %v, want nil", err)
	}
}

func TestSnapshotRestoreKeepsGraphAndBudget(t *testing.T) {
	r := newResolver(t, 3)
	mustAdd(t, r, "adv-a", "adv-b", "adv-c", "adv-d")
	mustSupersede(t, r, "adv-a", "adv-b")
	mustSupersede(t, r, "adv-b", "adv-c")
	if err := r.Withdraw("adv-a"); err != nil {
		t.Fatalf("Withdraw(adv-a) failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newResolver(t, 9)
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if nodes := restored.Nodes(); len(nodes) != 0 {
		t.Fatalf("Nodes after a rejected Restore = %v, want an empty graph", nodes)
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if nodes := restored.Nodes(); !equalStrings(nodes, []string{"adv-a", "adv-b", "adv-c", "adv-d"}) {
		t.Fatalf("restored Nodes = %v, want the four advisories", nodes)
	}
	if edges := restored.Edges(); !equalPairs(edges, [][2]string{{"adv-a", "adv-b"}, {"adv-b", "adv-c"}}) {
		t.Fatalf("restored Edges = %v, want the two chain edges", edges)
	}
	if _, err := restored.Resolve("adv-a"); !errors.Is(err, impl.ErrTerminalWithdrawn) {
		t.Fatalf("restored Resolve of a withdrawn start error = %v, want ErrTerminalWithdrawn", err)
	}
	terminal := mustResolve(t, restored, "adv-b")
	if terminal.ID != "adv-c" || !equalStrings(terminal.Path, []string{"adv-b", "adv-c"}) {
		t.Fatalf("restored Resolve(adv-b) = %+v, want terminal adv-c", terminal)
	}

	mustAdd(t, restored, "adv-e", "adv-f", "adv-g", "adv-h")
	mustSupersede(t, restored, "adv-e", "adv-f")
	mustSupersede(t, restored, "adv-f", "adv-g")
	if err := restored.Supersede("adv-g", "adv-h"); !errors.Is(err, impl.ErrChainTooLong) {
		t.Fatalf("supersede past the restored budget error = %v, want ErrChainTooLong", err)
	}
	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("second Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if nodes := restored.Nodes(); len(nodes) != 8 {
		t.Fatalf("Nodes after the second rejected Restore = %v, want the eight advisories kept", nodes)
	}
}

func TestAuditCountsSuccessfulOperations(t *testing.T) {
	r := newResolver(t, 5)
	mustAdd(t, r, "adv-a", "adv-b")
	if stats := r.Stats(); stats.Audits != 0 || stats.Resolves != 0 || stats.Withdrawals != 0 || stats.Supersessions != 0 {
		t.Fatalf("Stats on a fresh graph = %+v, want no operations", stats)
	}
	mustSupersede(t, r, "adv-a", "adv-b")
	if stats := r.Stats(); stats.Supersessions != 1 || stats.Audits != 1 {
		t.Fatalf("Stats after one supersede = %+v, want one supersede audit", stats)
	}
	if err := r.Supersede("adv-a", "adv-b"); !errors.Is(err, impl.ErrMultipleSuccessors) {
		t.Fatalf("repeated supersede error = %v, want ErrMultipleSuccessors", err)
	}
	if stats := r.Stats(); stats.Audits != 1 {
		t.Fatalf("Stats after a rejected supersede = %+v, want the audit count unchanged", stats)
	}
	mustResolve(t, r, "adv-a")
	if stats := r.Stats(); stats.Resolves != 1 || stats.Audits != 2 {
		t.Fatalf("Stats after one resolve = %+v, want one resolve audit", stats)
	}
	if _, err := r.Resolve("adv-ghost"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Resolve of an unregistered advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if stats := r.Stats(); stats.Audits != 2 {
		t.Fatalf("Stats after a rejected resolve = %+v, want the audit count unchanged", stats)
	}
	if err := r.Withdraw("adv-b"); err != nil {
		t.Fatalf("Withdraw(adv-b) failed: %v", err)
	}
	if stats := r.Stats(); stats.Withdrawals != 1 || stats.Audits != 3 {
		t.Fatalf("Stats after one withdraw = %+v, want one withdraw audit", stats)
	}
	if err := r.Withdraw("adv-b"); err != nil {
		t.Fatalf("repeated Withdraw(adv-b) failed: %v", err)
	}
	if stats := r.Stats(); stats.Withdrawals != 1 || stats.Audits != 3 {
		t.Fatalf("Stats after a repeated withdraw = %+v, want the audit count unchanged", stats)
	}
	if err := r.Withdraw("adv-ghost"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Withdraw of an unregistered advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if stats := r.Stats(); stats.Audits != 3 {
		t.Fatalf("Stats after a rejected withdraw = %+v, want the audit count unchanged", stats)
	}
}

func TestConcurrentResolveSeesWholeChain(t *testing.T) {
	r := newResolver(t, 6)
	mustAdd(t, r, "adv-a", "adv-b", "adv-c")
	mustSupersede(t, r, "adv-a", "adv-b")

	const readers = 8
	const loops = 150
	type observation struct {
		id   string
		path []string
		err  error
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
				terminal, err := r.Resolve("adv-a")
				out <- observation{id: terminal.ID, path: terminal.Path, err: err}
				runtime.Gosched()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		runtime.Gosched()
		if err := r.Supersede("adv-b", "adv-c"); err != nil {
			t.Errorf("concurrent Supersede(adv-b, adv-c) failed: %v", err)
		}
	}()
	close(start)
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if obs.err != nil {
			t.Fatalf("concurrent Resolve error = %v, want a whole chain", obs.err)
		}
		switch {
		case obs.id == "adv-b" && equalStrings(obs.path, []string{"adv-a", "adv-b"}):
		case obs.id == "adv-c" && equalStrings(obs.path, []string{"adv-a", "adv-b", "adv-c"}):
		default:
			t.Fatalf("torn resolution during a supersede: id=%q path=%v", obs.id, obs.path)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d resolutions, want %d", seen, readers*loops)
	}
	terminal := mustResolve(t, r, "adv-a")
	if terminal.ID != "adv-c" || !equalStrings(terminal.Path, []string{"adv-a", "adv-b", "adv-c"}) {
		t.Fatalf("Resolve after the concurrent supersede = %+v, want terminal adv-c", terminal)
	}
	if stats := r.Stats(); stats.Edges != 2 {
		t.Fatalf("Stats edges after the concurrent supersede = %d, want 2", stats.Edges)
	}
}
