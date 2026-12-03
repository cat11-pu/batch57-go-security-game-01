package task

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-03"
)

func newMark(t *testing.T) *impl.DelegationTerminationMark {
	t.Helper()
	m := impl.NewDelegationTerminationMark()
	if m == nil {
		t.Fatal("NewDelegationTerminationMark returned nil")
	}
	return m
}

func addNode(t *testing.T, m *impl.DelegationTerminationMark, path, parent string) {
	t.Helper()
	if err := m.AddNode(path, parent); err != nil {
		t.Fatalf("AddNode(%q, %q) failed: %v", path, parent, err)
	}
}

func attachTask(t *testing.T, m *impl.DelegationTerminationMark, path, task string) {
	t.Helper()
	if err := m.AttachTask(path, task); err != nil {
		t.Fatalf("AttachTask(%q, %q) failed: %v", path, task, err)
	}
}

func detachTask(t *testing.T, m *impl.DelegationTerminationMark, path, task string) {
	t.Helper()
	if err := m.DetachTask(path, task); err != nil {
		t.Fatalf("DetachTask(%q, %q) failed: %v", path, task, err)
	}
}

func mustRemaining(t *testing.T, m *impl.DelegationTerminationMark, path string) int {
	t.Helper()
	remaining, ok := m.Remaining(path)
	if !ok {
		t.Fatalf("Remaining(%q) reports an unknown path", path)
	}
	return remaining
}

func mustStatus(t *testing.T, m *impl.DelegationTerminationMark, path string) impl.NodeStatus {
	t.Helper()
	status, ok := m.Status(path)
	if !ok {
		t.Fatalf("Status(%q) reports an unknown path", path)
	}
	return status
}

func mustView(t *testing.T, m *impl.DelegationTerminationMark, path string) impl.NodeView {
	t.Helper()
	view, err := m.GetNode(path)
	if err != nil {
		t.Fatalf("GetNode(%q) failed: %v", path, err)
	}
	return view
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAddNodeRegistersTreeAndDuplicateIsIdempotent(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/sandbox", "")
	addNode(t, m, "/sandbox/worker", "/sandbox")
	addNode(t, m, "/sandbox/worker", "/sandbox")
	addNode(t, m, "/sandbox/worker", "/elsewhere")

	view := mustView(t, m, "/sandbox/worker")
	if view.Path != "/sandbox/worker" || view.Parent != "/sandbox" {
		t.Fatalf("worker view = %+v, want path /sandbox/worker under /sandbox", view)
	}
	if view.State != impl.NodeRunning || view.Terminating {
		t.Fatalf("worker view = %+v, want a running node that is not terminating", view)
	}
	if view.OwnTasks != 0 || view.SubtreeTasks != 0 {
		t.Fatalf("worker view = %+v, want no active tasks", view)
	}
	stats := m.Stats()
	if stats.Nodes != 2 || stats.Tasks != 0 {
		t.Fatalf("Stats = %+v, want two nodes and no tasks", stats)
	}
	if got := m.Siblings("/sandbox"); len(got) != 0 {
		t.Fatalf("Siblings(/sandbox) = %v, want no siblings under the root", got)
	}
}

func TestAddNodeRejectsInvalidAndOrphanPaths(t *testing.T) {
	m := newMark(t)
	for _, path := range []string{"", "sandbox", "/a//b", "/a/../b", "/a/"} {
		if err := m.AddNode(path, ""); !errors.Is(err, impl.ErrInvalidPath) {
			t.Fatalf("AddNode(%q) error = %v, want ErrInvalidPath", path, err)
		}
	}
	if err := m.AddNode("/x/y", "/x"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("AddNode(/x/y, /x) error = %v, want ErrNodeNotFound", err)
	}
	if err := m.AddNode("/x", "/nope"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("AddNode(/x, /nope) error = %v, want ErrNodeNotFound", err)
	}
	if stats := m.Stats(); stats.Nodes != 0 {
		t.Fatalf("Stats after rejected adds = %+v, want no registered nodes", stats)
	}
}

func TestAttachTaskRollsCountsUpToRoot(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/a", "")
	addNode(t, m, "/a/b", "/a")
	attachTask(t, m, "/a/b", "t1")
	attachTask(t, m, "/a/b", "t2")
	attachTask(t, m, "/a", "t1")

	if got := mustRemaining(t, m, "/a/b"); got != 2 {
		t.Fatalf("Remaining(/a/b) = %d, want 2", got)
	}
	if got := mustRemaining(t, m, "/a"); got != 3 {
		t.Fatalf("Remaining(/a) = %d, want 3", got)
	}
	if got := mustRemaining(t, m, "/"); got != 3 {
		t.Fatalf("Remaining(/) = %d, want 3", got)
	}
	viewLeaf := mustView(t, m, "/a/b")
	if viewLeaf.OwnTasks != 2 || viewLeaf.SubtreeTasks != 2 {
		t.Fatalf("leaf view = %+v, want own 2 and subtree 2", viewLeaf)
	}
	viewMid := mustView(t, m, "/a")
	if viewMid.OwnTasks != 1 || viewMid.SubtreeTasks != 3 {
		t.Fatalf("middle view = %+v, want own 1 and subtree 3", viewMid)
	}
	if stats := m.Stats(); stats.Nodes != 2 || stats.Tasks != 3 {
		t.Fatalf("Stats = %+v, want two nodes and three tasks", stats)
	}
}

func TestAttachTaskRejectsDuplicateAndUnknown(t *testing.T) {
	m := newMark(t)
	if err := m.AttachTask("/a", "t1"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("AttachTask on an unknown node error = %v, want ErrNodeNotFound", err)
	}
	addNode(t, m, "/a", "")
	addNode(t, m, "/a/b", "/a")
	attachTask(t, m, "/a", "t1")
	if err := m.AttachTask("/a", "t1"); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("repeated AttachTask error = %v, want ErrTaskExists", err)
	}
	attachTask(t, m, "/a/b", "t1")
	if got := mustRemaining(t, m, "/"); got != 2 {
		t.Fatalf("Remaining(/) = %d, want 2 after the rejected duplicate", got)
	}
}

func TestDetachTaskRollsCountsDown(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/a", "")
	addNode(t, m, "/a/b", "/a")
	attachTask(t, m, "/a", "t1")
	attachTask(t, m, "/a/b", "t2")
	attachTask(t, m, "/a/b", "t3")

	detachTask(t, m, "/a/b", "t2")
	if got := mustRemaining(t, m, "/a/b"); got != 1 {
		t.Fatalf("Remaining(/a/b) = %d, want 1", got)
	}
	if got := mustRemaining(t, m, "/a"); got != 2 {
		t.Fatalf("Remaining(/a) = %d, want 2", got)
	}
	if got := mustRemaining(t, m, "/"); got != 2 {
		t.Fatalf("Remaining(/) = %d, want 2", got)
	}
	if view := mustView(t, m, "/a/b"); view.OwnTasks != 1 || view.SubtreeTasks != 1 {
		t.Fatalf("leaf view after detach = %+v, want own 1 and subtree 1", view)
	}

	if err := m.DetachTask("/a/b", "t2"); !errors.Is(err, impl.ErrTaskNotFound) {
		t.Fatalf("repeated DetachTask error = %v, want ErrTaskNotFound", err)
	}
	if got := mustRemaining(t, m, "/"); got != 2 {
		t.Fatalf("Remaining(/) after repeated detach = %d, want 2", got)
	}
	if err := m.DetachTask("/a", "t9"); !errors.Is(err, impl.ErrTaskNotFound) {
		t.Fatalf("DetachTask of an unknown task error = %v, want ErrTaskNotFound", err)
	}
	if err := m.DetachTask("/missing", "t1"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("DetachTask on an unknown node error = %v, want ErrNodeNotFound", err)
	}
}

func TestKillWithActiveTasksStaysTerminating(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/a", "")
	addNode(t, m, "/a/b", "/a")
	attachTask(t, m, "/a/b", "t1")
	attachTask(t, m, "/a", "t2")

	report, err := m.Kill("/a")
	if err != nil {
		t.Fatalf("Kill(/a) failed: %v", err)
	}
	if report.Path != "/a" || report.Remaining != 2 {
		t.Fatalf("KillReport = %+v, want path /a with two remaining active nodes", report)
	}
	if got := report.States["/a"]; got != impl.NodeTerminating {
		t.Fatalf("KillReport state of /a = %q, want %q", got, impl.NodeTerminating)
	}
	if got := report.States["/a/b"]; got != impl.NodeTerminating {
		t.Fatalf("KillReport state of /a/b = %q, want %q", got, impl.NodeTerminating)
	}
	if got := mustStatus(t, m, "/a").State; got != impl.NodeTerminating {
		t.Fatalf("Status(/a) = %q, want %q", got, impl.NodeTerminating)
	}
	if got := mustStatus(t, m, "/a/b").State; got != impl.NodeTerminating {
		t.Fatalf("Status(/a/b) = %q, want %q", got, impl.NodeTerminating)
	}
	if got := mustStatus(t, m, "/").State; got != impl.NodeScope {
		t.Fatalf("Status(/) = %q, want %q", got, impl.NodeScope)
	}
	if got := mustRemaining(t, m, "/a"); got != 2 {
		t.Fatalf("Remaining(/a) = %d, want 2", got)
	}
	if got := mustRemaining(t, m, "/"); got != 2 {
		t.Fatalf("Remaining(/) = %d, want 2", got)
	}
}

func TestKillEmptySubtreeTerminatesImmediately(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/a", "")
	addNode(t, m, "/a/b", "/a")
	addNode(t, m, "/a/b/c", "/a/b")

	report, err := m.Kill("/a")
	if err != nil {
		t.Fatalf("Kill(/a) failed: %v", err)
	}
	if report.Remaining != 0 {
		t.Fatalf("KillReport.Remaining = %d, want 0 for an idle subtree", report.Remaining)
	}
	for _, path := range []string{"/a", "/a/b", "/a/b/c"} {
		if got := report.States[path]; got != impl.NodeTerminated {
			t.Fatalf("KillReport state of %q = %q, want %q", path, got, impl.NodeTerminated)
		}
		if got := mustStatus(t, m, path).State; got != impl.NodeTerminated {
			t.Fatalf("Status(%q) = %q, want %q", path, got, impl.NodeTerminated)
		}
		if got := mustRemaining(t, m, path); got != 0 {
			t.Fatalf("Remaining(%q) = %d, want 0", path, got)
		}
	}
	stats := m.Stats()
	if stats.Terminated != 3 || stats.Terminating != 0 || stats.Tasks != 0 {
		t.Fatalf("Stats = %+v, want three terminated nodes and no tasks", stats)
	}
}

func TestKillSubtreeLeavesSiblingsIntact(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/a", "")
	addNode(t, m, "/a/x", "/a")
	addNode(t, m, "/b", "")
	addNode(t, m, "/b/y", "/b")
	attachTask(t, m, "/a/x", "ta")
	attachTask(t, m, "/b/y", "tb")
	attachTask(t, m, "/b", "tb2")

	if got := m.Siblings("/a"); !sameStrings(got, []string{"/b"}) {
		t.Fatalf("Siblings(/a) = %v, want [/b]", got)
	}
	if got := m.Siblings("/b"); !sameStrings(got, []string{"/a"}) {
		t.Fatalf("Siblings(/b) = %v, want [/a]", got)
	}
	if got := m.Siblings("/a/x"); len(got) != 0 {
		t.Fatalf("Siblings(/a/x) = %v, want no cross level siblings", got)
	}

	if _, err := m.Kill("/a"); err != nil {
		t.Fatalf("Kill(/a) failed: %v", err)
	}
	if got := mustStatus(t, m, "/a").State; got != impl.NodeTerminating {
		t.Fatalf("Status(/a) = %q, want %q while its subtree still holds a task", got, impl.NodeTerminating)
	}
	if got := mustStatus(t, m, "/a/x").State; got != impl.NodeTerminating {
		t.Fatalf("Status(/a/x) = %q, want %q while it still holds a task", got, impl.NodeTerminating)
	}
	if got := mustStatus(t, m, "/b").State; got != impl.NodeRunning {
		t.Fatalf("Status(/b) = %q, want the untouched %q", got, impl.NodeRunning)
	}
	if got := mustStatus(t, m, "/b/y").State; got != impl.NodeRunning {
		t.Fatalf("Status(/b/y) = %q, want the untouched %q", got, impl.NodeRunning)
	}
	if got := mustRemaining(t, m, "/b"); got != 2 {
		t.Fatalf("Remaining(/b) = %d, want 2", got)
	}
	if got := mustRemaining(t, m, "/"); got != 3 {
		t.Fatalf("Remaining(/) = %d, want the unchanged 3 after killing only /a", got)
	}
	if stats := m.Stats(); stats.Tasks != 3 || stats.Terminating != 2 || stats.Terminated != 0 {
		t.Fatalf("Stats = %+v, want three tasks and two terminating nodes", stats)
	}

	again, err := m.Kill("/a")
	if err != nil {
		t.Fatalf("repeated Kill(/a) failed: %v", err)
	}
	if again.Remaining != 2 {
		t.Fatalf("repeated KillReport.Remaining = %d, want the unchanged 2", again.Remaining)
	}
}

func TestRepeatedKillIsIdempotent(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/a", "")
	attachTask(t, m, "/a", "t1")

	first, err := m.Kill("/a")
	if err != nil {
		t.Fatalf("Kill(/a) failed: %v", err)
	}
	if first.Remaining != 1 || first.States["/a"] != impl.NodeTerminating {
		t.Fatalf("first KillReport = %+v, want one remaining active node in terminating state", first)
	}
	second, err := m.Kill("/a")
	if err != nil {
		t.Fatalf("second Kill(/a) failed: %v", err)
	}
	if second.Remaining != 1 {
		t.Fatalf("second KillReport.Remaining = %d, want the unchanged 1", second.Remaining)
	}
	if !reflect.DeepEqual(first.States, second.States) {
		t.Fatalf("second KillReport states = %v, want %v", second.States, first.States)
	}
	if got := mustRemaining(t, m, "/a"); got != 1 {
		t.Fatalf("Remaining(/a) = %d, want 1 after two kills", got)
	}
	if stats := m.Stats(); stats.Tasks != 1 || stats.Terminating != 1 {
		t.Fatalf("Stats = %+v, want one task and one terminating node", stats)
	}
}

func TestKillRejectsRootAndUnknownTargets(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/a", "")

	if _, err := m.Kill("/"); !errors.Is(err, impl.ErrNotRunning) {
		t.Fatalf("Kill(/) error = %v, want ErrNotRunning", err)
	}
	if _, err := m.Kill("/absent"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("Kill(/absent) error = %v, want ErrNodeNotFound", err)
	}
	for _, path := range []string{"", "relative", "/a/"} {
		if _, err := m.Kill(path); !errors.Is(err, impl.ErrInvalidPath) {
			t.Fatalf("Kill(%q) error = %v, want ErrInvalidPath", path, err)
		}
	}

	status, ok := m.Status("/")
	if !ok || status.State != impl.NodeScope {
		t.Fatalf("Status(/) = %+v/%v, want the scope root", status, ok)
	}
	if _, ok := m.Status("/absent"); ok {
		t.Fatal("Status(/absent) reports an unknown node")
	}
	if _, ok := m.Remaining("/absent"); ok {
		t.Fatal("Remaining(/absent) reports an unknown node")
	}
	if _, err := m.GetNode("/absent"); !errors.Is(err, impl.ErrNodeNotFound) {
		t.Fatalf("GetNode(/absent) error = %v, want ErrNodeNotFound", err)
	}
	if _, err := m.GetNode("bad"); !errors.Is(err, impl.ErrInvalidPath) {
		t.Fatalf("GetNode(bad) error = %v, want ErrInvalidPath", err)
	}
}

func TestGetNodeReportsScopeAndNodeState(t *testing.T) {
	m := newMark(t)
	root := mustView(t, m, "/")
	if root.Parent != "" || root.State != impl.NodeScope || root.Terminating {
		t.Fatalf("root view = %+v, want the fixed scope root", root)
	}
	if root.OwnTasks != 0 || root.SubtreeTasks != 0 {
		t.Fatalf("root view = %+v, want no tasks on the scope root", root)
	}

	addNode(t, m, "/a", "")
	addNode(t, m, "/a/b", "/a")
	attachTask(t, m, "/a/b", "t1")
	attachTask(t, m, "/a", "t2")

	view := mustView(t, m, "/a")
	if view.Path != "/a" || view.Parent != "/" {
		t.Fatalf("view of /a = %+v, want path /a under the root", view)
	}
	if view.OwnTasks != 1 || view.SubtreeTasks != 2 || view.Terminating {
		t.Fatalf("view of /a = %+v, want own 1, subtree 2 and not terminating", view)
	}
	if view.State != impl.NodeRunning {
		t.Fatalf("view of /a state = %q, want %q", view.State, impl.NodeRunning)
	}

	if _, err := m.Kill("/a"); err != nil {
		t.Fatalf("Kill(/a) failed: %v", err)
	}
	view = mustView(t, m, "/a")
	if view.State != impl.NodeTerminating || !view.Terminating {
		t.Fatalf("view of /a after Kill = %+v, want a terminating node", view)
	}
	if view.OwnTasks != 1 || view.SubtreeTasks != 2 {
		t.Fatalf("view of /a after Kill = %+v, want the unchanged own 1 and subtree 2", view)
	}
}

func TestSnapshotRestoreKeepsTerminationProgress(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/keep", "")
	addNode(t, m, "/kill", "")
	attachTask(t, m, "/keep", "keep-1")
	attachTask(t, m, "/kill", "kill-1")

	before, err := m.Kill("/kill")
	if err != nil {
		t.Fatalf("Kill(/kill) failed: %v", err)
	}
	snapshot, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snapshot.Nodes) != 2 {
		t.Fatalf("Snapshot holds %d nodes, want 2", len(snapshot.Nodes))
	}

	restored := newMark(t)
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := mustStatus(t, restored, "/keep").State; got != impl.NodeRunning {
		t.Fatalf("Status(/keep) after restore = %q, want %q", got, impl.NodeRunning)
	}
	if got := mustStatus(t, restored, "/kill").State; got != impl.NodeTerminating {
		t.Fatalf("Status(/kill) after restore = %q, want %q", got, impl.NodeTerminating)
	}
	if got := mustRemaining(t, restored, "/"); got != 2 {
		t.Fatalf("Remaining(/) after restore = %d, want 2", got)
	}
	if got := mustRemaining(t, restored, "/kill"); got != 1 {
		t.Fatalf("Remaining(/kill) after restore = %d, want 1", got)
	}
	if original, copy := mustView(t, m, "/kill"), mustView(t, restored, "/kill"); !reflect.DeepEqual(original, copy) {
		t.Fatalf("restored view = %+v, want the exported %+v", copy, original)
	}
	if original, copy := m.Stats(), restored.Stats(); !reflect.DeepEqual(original, copy) {
		t.Fatalf("restored Stats = %+v, want the exported %+v", copy, original)
	}

	after, err := restored.Kill("/kill")
	if err != nil {
		t.Fatalf("Kill(/kill) on the restored mark failed: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("KillReport after restore = %+v, want the exported %+v", after, before)
	}
	roundTrip, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("second Snapshot failed: %v", err)
	}
	if !reflect.DeepEqual(snapshot, roundTrip) {
		t.Fatalf("snapshot after restore = %+v, want the exported %+v", roundTrip, snapshot)
	}
}

func TestRestoreRejectsInconsistentSnapshots(t *testing.T) {
	m := newMark(t)
	valid := impl.Snapshot{Nodes: []impl.NodeSnapshot{
		{Path: "/a", Parent: "/", Tasks: []string{"t1"}, State: impl.NodeRunning, Subtree: 1},
		{Path: "/b", Parent: "/", State: impl.NodeTerminated, Subtree: 0},
	}}
	if err := m.Restore(valid); err != nil {
		t.Fatalf("Restore of a consistent snapshot failed: %v", err)
	}

	cases := []struct {
		name string
		snap impl.Snapshot
	}{
		{"count mismatch", impl.Snapshot{Nodes: []impl.NodeSnapshot{
			{Path: "/a", Parent: "/", Tasks: []string{"t1"}, State: impl.NodeRunning, Subtree: 2},
		}}},
		{"negative count", impl.Snapshot{Nodes: []impl.NodeSnapshot{
			{Path: "/a", Parent: "/", State: impl.NodeRunning, Subtree: -1},
		}}},
		{"terminated node with tasks", impl.Snapshot{Nodes: []impl.NodeSnapshot{
			{Path: "/a", Parent: "/", Tasks: []string{"t1"}, State: impl.NodeTerminated, Subtree: 1},
		}}},
		{"terminating node without activity", impl.Snapshot{Nodes: []impl.NodeSnapshot{
			{Path: "/a", Parent: "/", State: impl.NodeTerminating, Subtree: 0},
		}}},
		{"missing parent", impl.Snapshot{Nodes: []impl.NodeSnapshot{
			{Path: "/a", Parent: "/missing", State: impl.NodeRunning, Subtree: 0},
		}}},
		{"parent cycle", impl.Snapshot{Nodes: []impl.NodeSnapshot{
			{Path: "/a", Parent: "/b", State: impl.NodeRunning, Subtree: 0},
			{Path: "/b", Parent: "/a", State: impl.NodeRunning, Subtree: 0},
		}}},
		{"terminated parent with running child", impl.Snapshot{Nodes: []impl.NodeSnapshot{
			{Path: "/a", Parent: "/", State: impl.NodeTerminated, Subtree: 0},
			{Path: "/a/b", Parent: "/a", State: impl.NodeRunning, Subtree: 0},
		}}},
	}
	for _, tc := range cases {
		if err := m.Restore(tc.snap); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: Restore error = %v, want ErrInvalidSnapshot", tc.name, err)
		}
		if got := mustRemaining(t, m, "/"); got != 1 {
			t.Fatalf("%s: Remaining(/) = %d after a rejected restore, want the unchanged 1", tc.name, got)
		}
		if got := mustStatus(t, m, "/a").State; got != impl.NodeRunning {
			t.Fatalf("%s: Status(/a) = %q after a rejected restore, want %q", tc.name, got, impl.NodeRunning)
		}
		if got := mustStatus(t, m, "/b").State; got != impl.NodeTerminated {
			t.Fatalf("%s: Status(/b) = %q after a rejected restore, want %q", tc.name, got, impl.NodeTerminated)
		}
		if _, ok := m.Status("/a/b"); ok {
			t.Fatalf("%s: rejected restore created /a/b", tc.name)
		}
	}
}

func TestConcurrentDetachKeepsExactCounts(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/a", "")
	addNode(t, m, "/a/b", "/a")
	const taskCount = 64
	for i := 0; i < taskCount; i++ {
		attachTask(t, m, "/a/b", fmt.Sprintf("task-%02d", i))
	}
	if got := mustRemaining(t, m, "/"); got != taskCount {
		t.Fatalf("Remaining(/) = %d, want %d", got, taskCount)
	}

	start := make(chan struct{})
	errCh := make(chan error, taskCount)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for i := worker; i < taskCount; i += 8 {
				task := fmt.Sprintf("task-%02d", i)
				if err := m.DetachTask("/a/b", task); err != nil {
					errCh <- fmt.Errorf("DetachTask(/a/b, %q): %w", task, err)
					return
				}
			}
		}(worker)
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent detach failed: %v", err)
	}

	if got := mustRemaining(t, m, "/"); got != 0 {
		t.Fatalf("Remaining(/) = %d, want 0", got)
	}
	if got := mustRemaining(t, m, "/a"); got != 0 {
		t.Fatalf("Remaining(/a) = %d, want 0", got)
	}
	if got := mustRemaining(t, m, "/a/b"); got != 0 {
		t.Fatalf("Remaining(/a/b) = %d, want 0", got)
	}
	if stats := m.Stats(); stats.Tasks != 0 {
		t.Fatalf("Stats = %+v, want no active tasks", stats)
	}
}

func TestConcurrentReadersSeeWholeTerminationState(t *testing.T) {
	m := newMark(t)
	addNode(t, m, "/a", "")
	attachTask(t, m, "/a", "t1")

	type observation struct {
		found     bool
		state     string
		remaining int
		own       int
		subtree   int
	}
	const readers = 8
	const loops = 120
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				status, ok := m.Status("/a")
				remaining, _ := m.Remaining("/a")
				view, err := m.GetNode("/a")
				if err != nil {
					out <- observation{}
					continue
				}
				out <- observation{
					found:     ok,
					state:     status.State,
					remaining: remaining,
					own:       view.OwnTasks,
					subtree:   view.SubtreeTasks,
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	report, err := m.Kill("/a")
	if err != nil {
		t.Fatalf("Kill(/a) failed: %v", err)
	}
	wg.Wait()
	close(out)
	if report.Remaining != 1 {
		t.Fatalf("KillReport.Remaining = %d, want 1", report.Remaining)
	}

	seen := 0
	for obs := range out {
		seen++
		if !obs.found {
			t.Fatal("Status lost the registered node during Kill")
		}
		if obs.remaining != 1 || obs.own != 1 || obs.subtree != 1 {
			t.Fatalf("observed mixed counts: %+v", obs)
		}
		if obs.state != impl.NodeRunning && obs.state != impl.NodeTerminating {
			t.Fatalf("observed unexpected state %q", obs.state)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d reads, want %d", seen, readers*loops)
	}
}
