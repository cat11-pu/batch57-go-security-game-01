package task

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-09"
)

func newResolver(t *testing.T) *impl.DepthCompareStateResolver {
	t.Helper()
	r := impl.NewDepthCompareStateResolver(false)
	if r == nil {
		t.Fatal("NewDepthCompareStateResolver(false) returned nil")
	}
	return r
}

func newReversedResolver(t *testing.T) *impl.DepthCompareStateResolver {
	t.Helper()
	r := impl.NewDepthCompareStateResolver(true)
	if r == nil {
		t.Fatal("NewDepthCompareStateResolver(true) returned nil")
	}
	return r
}

func mustSetRole(t *testing.T, r *impl.DepthCompareStateResolver, passID, role string) {
	t.Helper()
	if err := r.SetRole(passID, role); err != nil {
		t.Fatalf("SetRole(%q, %q) failed: %v", passID, role, err)
	}
}

func mustResolve(t *testing.T, r *impl.DepthCompareStateResolver, role string) impl.DepthState {
	t.Helper()
	state, err := r.Resolve(role)
	if err != nil {
		t.Fatalf("Resolve(%q) failed: %v", role, err)
	}
	return state
}

func mustWriteMask(t *testing.T, r *impl.DepthCompareStateResolver, passID string) bool {
	t.Helper()
	write, err := r.WriteMask(passID)
	if err != nil {
		t.Fatalf("WriteMask(%q) failed: %v", passID, err)
	}
	return write
}

func mustCompareFunc(t *testing.T, r *impl.DepthCompareStateResolver, passID string) impl.CompareFunc {
	t.Helper()
	cmp, err := r.CompareFunc(passID)
	if err != nil {
		t.Fatalf("CompareFunc(%q) failed: %v", passID, err)
	}
	return cmp
}

func TestUnknownRoleAndPassAreRejected(t *testing.T) {
	r := newResolver(t)

	if _, err := r.Resolve("midpass"); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("Resolve of an undefined role error = %v, want ErrUnknownRole", err)
	}
	if _, err := r.Resolve(""); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("Resolve of a blank role error = %v, want ErrUnknownRole", err)
	}

	for _, passID := range []string{"", "never-bound"} {
		if _, err := r.CompareFunc(passID); !errors.Is(err, impl.ErrUnknownRole) {
			t.Fatalf("CompareFunc(%q) error = %v, want ErrUnknownRole", passID, err)
		}
		if _, err := r.WriteMask(passID); !errors.Is(err, impl.ErrUnknownRole) {
			t.Fatalf("WriteMask(%q) error = %v, want ErrUnknownRole", passID, err)
		}
		if _, err := r.ClearValue(passID); !errors.Is(err, impl.ErrUnknownRole) {
			t.Fatalf("ClearValue(%q) error = %v, want ErrUnknownRole", passID, err)
		}
		if err := r.Validate(passID); !errors.Is(err, impl.ErrUnknownRole) {
			t.Fatalf("Validate(%q) error = %v, want ErrUnknownRole", passID, err)
		}
		if err := r.RequireWrite(passID); !errors.Is(err, impl.ErrUnknownRole) {
			t.Fatalf("RequireWrite(%q) error = %v, want ErrUnknownRole", passID, err)
		}
		if _, err := r.DepthTest(passID, 0.5, 0.5); !errors.Is(err, impl.ErrUnknownRole) {
			t.Fatalf("DepthTest(%q) error = %v, want ErrUnknownRole", passID, err)
		}
	}

	if err := r.SetRole("p1", "shadow"); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("SetRole with an undefined role error = %v, want ErrUnknownRole", err)
	}
	if _, err := r.Transition("shadow", impl.RolePrepass); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("Transition from an undefined role error = %v, want ErrUnknownRole", err)
	}
	if _, err := r.NeedsReload(impl.RolePrepass, "shadow"); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("NeedsReload towards an undefined role error = %v, want ErrUnknownRole", err)
	}

	if stats := r.Stats(); stats.Bound != 0 {
		t.Fatalf("Stats().Bound after rejected registrations = %d, want 0", stats.Bound)
	}
}

func TestStandardRoleTableMatchesConvention(t *testing.T) {
	r := newResolver(t)
	want := []impl.DepthState{
		{Role: impl.RoleClear, Compare: impl.CompareNone, Write: false, ClearValue: 1, Reads: false},
		{Role: impl.RolePrepass, Compare: impl.CompareLess, Write: true, ClearValue: 1, Reads: true},
		{Role: impl.RoleMain, Compare: impl.CompareLessEqual, Write: false, ClearValue: 1, Reads: true},
		{Role: impl.RoleTransparent, Compare: impl.CompareLessEqual, Write: false, ClearValue: 1, Reads: true},
		{Role: impl.RolePost, Compare: impl.CompareNone, Write: false, ClearValue: 1, Reads: false},
	}
	for _, expected := range want {
		state := mustResolve(t, r, expected.Role)
		if state != expected {
			t.Fatalf("Resolve(%q) = %+v, want %+v", expected.Role, state, expected)
		}
		again := mustResolve(t, r, expected.Role)
		if again != state {
			t.Fatalf("Resolve(%q) returned %+v and then %+v for the same role", expected.Role, state, again)
		}
	}
}

func TestReversedPrepassFlipsComparisonAndClearValue(t *testing.T) {
	r := newReversedResolver(t)
	pre := mustResolve(t, r, impl.RolePrepass)
	want := impl.DepthState{Role: impl.RolePrepass, Compare: impl.CompareGreater, Write: true, ClearValue: 0, Reads: true}
	if pre != want {
		t.Fatalf("Resolve(prepass) under the reversed convention = %+v, want %+v", pre, want)
	}
	if clear := mustResolve(t, r, impl.RoleClear); clear.ClearValue != 0 {
		t.Fatalf("Resolve(clear).ClearValue under the reversed convention = %v, want 0", clear.ClearValue)
	}
	if post := mustResolve(t, r, impl.RolePost); post.Compare != impl.CompareNone || post.ClearValue != 0 {
		t.Fatalf("Resolve(post) under the reversed convention = %+v, want no comparison and clear value 0", post)
	}

	mustSetRole(t, r, "depth", impl.RolePrepass)
	passed, err := r.DepthTest("depth", 0.9, 0.5)
	if err != nil {
		t.Fatalf("DepthTest(depth, 0.9, 0.5) failed: %v", err)
	}
	if !passed {
		t.Fatal("DepthTest(depth, 0.9, 0.5) under the reversed prepass = false, want the greater depth to survive")
	}
	passed, err = r.DepthTest("depth", 0.4, 0.5)
	if err != nil {
		t.Fatalf("DepthTest(depth, 0.4, 0.5) failed: %v", err)
	}
	if passed {
		t.Fatal("DepthTest(depth, 0.4, 0.5) under the reversed prepass = true, want the smaller depth to be rejected")
	}
}

func TestWriteMaskFollowsRole(t *testing.T) {
	r := newResolver(t)
	cases := []struct {
		passID string
		role   string
		write  bool
	}{
		{"clear-pass", impl.RoleClear, false},
		{"depth-pass", impl.RolePrepass, true},
		{"main-pass", impl.RoleMain, false},
		{"water-pass", impl.RoleTransparent, false},
		{"post-pass", impl.RolePost, false},
	}
	for _, c := range cases {
		mustSetRole(t, r, c.passID, c.role)
		if got := mustWriteMask(t, r, c.passID); got != c.write {
			t.Fatalf("WriteMask(%q) for role %q = %v, want %v", c.passID, c.role, got, c.write)
		}
		if state := mustResolve(t, r, c.role); state.Write != c.write {
			t.Fatalf("Resolve(%q).Write = %v and WriteMask(%q) = %v disagree", c.role, state.Write, c.passID, c.write)
		}
		if err := r.Validate(c.passID); err != nil {
			t.Fatalf("Validate(%q) for role %q failed: %v", c.passID, c.role, err)
		}
	}
}

func TestClearValueFollowsConvention(t *testing.T) {
	standard := newResolver(t)
	reversed := newReversedResolver(t)
	roles := []string{impl.RoleClear, impl.RolePrepass, impl.RoleMain, impl.RoleTransparent, impl.RolePost}
	for index, role := range roles {
		passID := fmt.Sprintf("pass-%d", index)
		mustSetRole(t, standard, passID, role)
		mustSetRole(t, reversed, passID, role)

		clear, err := standard.ClearValue(passID)
		if err != nil {
			t.Fatalf("ClearValue(%q) on the standard resolver failed: %v", passID, err)
		}
		if clear != 1 {
			t.Fatalf("ClearValue for role %q on the standard resolver = %v, want 1", role, clear)
		}
		clear, err = reversed.ClearValue(passID)
		if err != nil {
			t.Fatalf("ClearValue(%q) on the reversed resolver failed: %v", passID, err)
		}
		if clear != 0 {
			t.Fatalf("ClearValue for role %q on the reversed resolver = %v, want 0", role, clear)
		}
	}
}

func TestReadOnlyRolesRejectDepthWrite(t *testing.T) {
	r := newResolver(t)
	readOnly := []struct {
		passID string
		role   string
	}{
		{"main-pass", impl.RoleMain},
		{"water-pass", impl.RoleTransparent},
		{"post-pass", impl.RolePost},
	}
	for _, c := range readOnly {
		mustSetRole(t, r, c.passID, c.role)
		if err := r.RequireWrite(c.passID); !errors.Is(err, impl.ErrWriteForbidden) {
			t.Fatalf("RequireWrite(%q) on role %q error = %v, want ErrWriteForbidden", c.passID, c.role, err)
		}
	}
	if stats := r.Stats(); stats.Bound != len(readOnly) {
		t.Fatalf("Stats().Bound after refused write requests = %d, want %d", stats.Bound, len(readOnly))
	}
	if mustWriteMask(t, r, "main-pass") {
		t.Fatal("WriteMask(main-pass) = true after a refused write request, want the binding unchanged")
	}

	mustSetRole(t, r, "depth-pass", impl.RolePrepass)
	if err := r.RequireWrite("depth-pass"); err != nil {
		t.Fatalf("RequireWrite(depth-pass) on the prepass failed: %v", err)
	}
	if err := r.RequireWrite("main-pass"); !errors.Is(err, impl.ErrRoleConflict) {
		t.Fatalf("RequireWrite(main-pass) while the prepass writes error = %v, want ErrRoleConflict", err)
	}
	if stats := r.Stats(); stats.Bound != 4 {
		t.Fatalf("Stats().Bound after the conflicting request = %d, want the four bindings unchanged", stats.Bound)
	}
}

func TestPrepassToMainNeedsReload(t *testing.T) {
	r := newResolver(t)
	verdict, err := r.Transition(impl.RolePrepass, impl.RoleMain)
	if err != nil {
		t.Fatalf("Transition(prepass, main) failed: %v", err)
	}
	if !verdict.Allowed || !verdict.NeedsReload {
		t.Fatalf("Transition(prepass, main) = %+v, want an allowed step that needs a reload", verdict)
	}
	if verdict.From != impl.RolePrepass || verdict.To != impl.RoleMain {
		t.Fatalf("Transition(prepass, main) = %+v, want the pair reported verbatim", verdict)
	}
	reload, err := r.NeedsReload(impl.RolePrepass, impl.RoleMain)
	if err != nil {
		t.Fatalf("NeedsReload(prepass, main) failed: %v", err)
	}
	if !reload {
		t.Fatal("NeedsReload(prepass, main) = false, want true")
	}
}

func TestTransparentAndPostChainNeedNoReload(t *testing.T) {
	r := newResolver(t)
	steps := [][2]string{
		{impl.RoleMain, impl.RoleTransparent},
		{impl.RoleTransparent, impl.RolePost},
	}
	for _, step := range steps {
		verdict, err := r.Transition(step[0], step[1])
		if err != nil {
			t.Fatalf("Transition(%q, %q) failed: %v", step[0], step[1], err)
		}
		if !verdict.Allowed || verdict.NeedsReload {
			t.Fatalf("Transition(%q, %q) = %+v, want an allowed step without reload", step[0], step[1], verdict)
		}
		reload, err := r.NeedsReload(step[0], step[1])
		if err != nil {
			t.Fatalf("NeedsReload(%q, %q) failed: %v", step[0], step[1], err)
		}
		if reload {
			t.Fatalf("NeedsReload(%q, %q) = true, want false", step[0], step[1])
		}
	}

	mustSetRole(t, r, "main-pass", impl.RoleMain)
	if _, err := r.Transition(impl.RoleMain, impl.RoleTransparent); err != nil {
		t.Fatalf("Transition(main, transparent) failed: %v", err)
	}
	if cmp := mustCompareFunc(t, r, "main-pass"); cmp != impl.CompareLessEqual {
		t.Fatalf("CompareFunc(main-pass) after a transition query = %v, want the binding untouched", cmp)
	}
}

func TestInvalidTransitionsRejected(t *testing.T) {
	r := newResolver(t)
	invalid := [][2]string{
		{impl.RoleMain, impl.RolePrepass},
		{impl.RoleClear, impl.RoleMain},
		{impl.RolePrepass, impl.RoleTransparent},
		{impl.RoleTransparent, impl.RoleMain},
		{impl.RolePost, impl.RoleClear},
		{impl.RoleClear, impl.RoleClear},
	}
	for _, pair := range invalid {
		if _, err := r.Transition(pair[0], pair[1]); !errors.Is(err, impl.ErrInvalidTransition) {
			t.Fatalf("Transition(%q, %q) error = %v, want ErrInvalidTransition", pair[0], pair[1], err)
		}
		if _, err := r.NeedsReload(pair[0], pair[1]); !errors.Is(err, impl.ErrInvalidTransition) {
			t.Fatalf("NeedsReload(%q, %q) error = %v, want ErrInvalidTransition", pair[0], pair[1], err)
		}
	}

	mustSetRole(t, r, "depth-pass", impl.RolePrepass)
	if _, err := r.Transition(impl.RoleMain, impl.RolePrepass); !errors.Is(err, impl.ErrInvalidTransition) {
		t.Fatalf("reversed Transition error = %v, want ErrInvalidTransition", err)
	}
	if cmp := mustCompareFunc(t, r, "depth-pass"); cmp != impl.CompareLess {
		t.Fatalf("CompareFunc(depth-pass) after a refused transition = %v, want the binding untouched", cmp)
	}
	if err := r.Validate("depth-pass"); err != nil {
		t.Fatalf("Validate(depth-pass) after a refused transition failed: %v", err)
	}
}

func TestRepeatedRoleBindingIsIdempotent(t *testing.T) {
	r := newResolver(t)
	mustSetRole(t, r, "frame", impl.RoleClear)
	first, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after the first binding failed: %v", err)
	}
	if len(first) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	mustSetRole(t, r, "frame", impl.RoleClear)
	mustSetRole(t, r, "frame", impl.RoleClear)
	second, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after repeated bindings failed: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("repeated binding of the same role changed the snapshot, want an idempotent binding")
	}
	if stats := r.Stats(); stats.Bound != 1 {
		t.Fatalf("Stats().Bound after repeated bindings = %d, want 1", stats.Bound)
	}

	mustSetRole(t, r, "depth", impl.RolePrepass)
	before, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot before repeating the prepass binding failed: %v", err)
	}
	mustSetRole(t, r, "depth", impl.RolePrepass)
	after, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after repeating the prepass binding failed: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("repeated prepass binding changed the snapshot, want it unchanged")
	}
}

func TestBindingChangeIsScopedToPass(t *testing.T) {
	r := newResolver(t)
	mustSetRole(t, r, "a", impl.RolePrepass)
	mustSetRole(t, r, "b", impl.RoleMain)

	mustSetRole(t, r, "a", impl.RoleTransparent)
	if mustWriteMask(t, r, "a") {
		t.Fatal("WriteMask(a) = true after the pass was moved to the transparent role")
	}
	if cmp := mustCompareFunc(t, r, "a"); cmp != impl.CompareLessEqual {
		t.Fatalf("CompareFunc(a) after the move = %v, want the transparent comparison", cmp)
	}
	if mustWriteMask(t, r, "b") {
		t.Fatal("WriteMask(b) changed when only pass a was rebound")
	}
	if cmp := mustCompareFunc(t, r, "b"); cmp != impl.CompareLessEqual {
		t.Fatalf("CompareFunc(b) = %v, want the main comparison unchanged", cmp)
	}
	if _, err := r.CompareFunc("c"); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("CompareFunc(c) for an unregistered pass error = %v, want ErrUnknownRole", err)
	}
	if stats := r.Stats(); stats.Bound != 2 {
		t.Fatalf("Stats().Bound = %d, want the two registered passes", stats.Bound)
	}
}

func TestStatsCountsAndOrderAreStable(t *testing.T) {
	r := newResolver(t)
	mustSetRole(t, r, "clear-1", impl.RoleClear)
	mustSetRole(t, r, "depth-1", impl.RolePrepass)
	mustSetRole(t, r, "depth-2", impl.RolePrepass)
	mustSetRole(t, r, "main-1", impl.RoleMain)

	want := []impl.RoleStat{
		{Role: impl.RoleClear, Bound: 1},
		{Role: impl.RolePrepass, Bound: 2},
		{Role: impl.RoleMain, Bound: 1},
		{Role: impl.RoleTransparent, Bound: 0},
		{Role: impl.RolePost, Bound: 0},
	}
	stats := r.Stats()
	if !reflect.DeepEqual(stats.Roles, want) {
		t.Fatalf("Stats().Roles = %+v, want %+v", stats.Roles, want)
	}
	if stats.Bound != 4 {
		t.Fatalf("Stats().Bound = %d, want 4", stats.Bound)
	}

	mustSetRole(t, r, "main-1", impl.RolePost)
	want[2].Bound = 0
	want[4].Bound = 1
	stats = r.Stats()
	if !reflect.DeepEqual(stats.Roles, want) {
		t.Fatalf("Stats().Roles after a rebound pass = %+v, want %+v", stats.Roles, want)
	}
	if stats.Bound != 4 {
		t.Fatalf("Stats().Bound after a rebound pass = %d, want 4", stats.Bound)
	}
	if len(stats.Roles) != 5 || stats.Roles[0].Role != impl.RoleClear || stats.Roles[4].Role != impl.RolePost {
		t.Fatalf("Stats().Roles = %+v, want the fixed clear to post order", stats.Roles)
	}
}

func TestSnapshotRestoreIsConsistentAndIdempotent(t *testing.T) {
	r := newResolver(t)
	mustSetRole(t, r, "depth", impl.RolePrepass)
	mustSetRole(t, r, "color", impl.RoleMain)
	if err := r.RequireWrite("depth"); err != nil {
		t.Fatalf("RequireWrite(depth) failed: %v", err)
	}
	before := r.Stats()

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := impl.NewDepthCompareStateResolver(true)
	if restored == nil {
		t.Fatal("NewDepthCompareStateResolver(true) returned nil")
	}
	mustSetRole(t, restored, "stale", impl.RolePost)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.WriteMask("stale"); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("WriteMask(stale) after Restore error = %v, want the pre-restore binding gone", err)
	}
	if cmp := mustCompareFunc(t, restored, "depth"); cmp != impl.CompareLess {
		t.Fatalf("CompareFunc(depth) after Restore = %v, want the snapshotted standard comparison", cmp)
	}
	if !mustWriteMask(t, restored, "depth") {
		t.Fatal("WriteMask(depth) after Restore = false, want the prepass writable")
	}
	if mustWriteMask(t, restored, "color") {
		t.Fatal("WriteMask(color) after Restore = true, want the main pass read-only")
	}
	clear, err := restored.ClearValue("depth")
	if err != nil {
		t.Fatalf("ClearValue(depth) after Restore failed: %v", err)
	}
	if clear != 1 {
		t.Fatalf("ClearValue(depth) after Restore = %v, want 1", clear)
	}
	if after := restored.Stats(); !reflect.DeepEqual(after, before) {
		t.Fatalf("Stats() after Restore = %+v, want the pre-snapshot %+v", after, before)
	}

	again, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after Restore failed: %v", err)
	}
	if !bytes.Equal(data, again) {
		t.Fatal("Snapshot after Restore differs from the restored payload")
	}
	if err := restored.Restore(data); err != nil {
		t.Fatalf("second Restore of the same payload failed: %v", err)
	}
	third, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after the second Restore failed: %v", err)
	}
	if !bytes.Equal(again, third) {
		t.Fatal("restoring the same payload twice produced different states")
	}
	passed, err := restored.DepthTest("depth", 0.4, 0.5)
	if err != nil {
		t.Fatalf("DepthTest after Restore failed: %v", err)
	}
	if !passed {
		t.Fatal("DepthTest(depth, 0.4, 0.5) after Restore = false, want the standard prepass comparison")
	}
}

func TestCorruptSnapshotLeavesStateUnchanged(t *testing.T) {
	r := newResolver(t)
	mustSetRole(t, r, "depth", impl.RolePrepass)
	if err := r.RequireWrite("depth"); err != nil {
		t.Fatalf("RequireWrite(depth) failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	corrupt := [][]byte{
		[]byte("{not-json"),
		{},
		[]byte("null"),
		[]byte("{}"),
		[]byte(`{"version":2}`),
		data[:len(data)/2],
	}
	for index, payload := range corrupt {
		if err := r.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore of corrupt payload %d error = %v, want ErrInvalidSnapshot", index, err)
		}
	}

	if cmp := mustCompareFunc(t, r, "depth"); cmp != impl.CompareLess {
		t.Fatalf("CompareFunc(depth) after rejected restores = %v, want the binding unchanged", cmp)
	}
	if !mustWriteMask(t, r, "depth") {
		t.Fatal("WriteMask(depth) after rejected restores = false, want the prepass still writable")
	}
	if stats := r.Stats(); stats.Bound != 1 {
		t.Fatalf("Stats().Bound after rejected restores = %d, want 1", stats.Bound)
	}
	if err := r.Restore(data); err != nil {
		t.Fatalf("Restore of the valid payload after rejected restores failed: %v", err)
	}
}

func TestConcurrentBindingAndQueriesAreAtomic(t *testing.T) {
	r := newResolver(t)
	mustSetRole(t, r, "flip", impl.RolePrepass)

	const rounds = 200
	const readers = 4
	start := make(chan struct{})
	problems := make(chan error, 2+readers)

	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		<-start
		for i := 0; i < rounds; i++ {
			role := impl.RolePrepass
			if i%2 == 1 {
				role = impl.RoleMain
			}
			if err := r.SetRole("flip", role); err != nil {
				problems <- fmt.Errorf("SetRole(flip, %q) during reads: %w", role, err)
				return
			}
			runtime.Gosched()
		}
	}()
	group.Add(1)
	go func() {
		defer group.Done()
		<-start
		for i := 0; i < 8; i++ {
			if err := r.SetRole(fmt.Sprintf("batch-%d", i), impl.RoleMain); err != nil {
				problems <- fmt.Errorf("SetRole(batch-%d) during reads: %w", i, err)
				return
			}
		}
	}()
	for i := 0; i < readers; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			for j := 0; j < rounds; j++ {
				cmp, err := r.CompareFunc("flip")
				if err != nil {
					problems <- fmt.Errorf("CompareFunc(flip) during rebinding: %w", err)
					return
				}
				if cmp != impl.CompareLess && cmp != impl.CompareLessEqual {
					problems <- fmt.Errorf("CompareFunc(flip) during rebinding = %v, want a whole prepass or main state", cmp)
					return
				}
				if _, err := r.WriteMask("flip"); err != nil {
					problems <- fmt.Errorf("WriteMask(flip) during rebinding: %w", err)
					return
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	group.Wait()
	close(problems)
	for err := range problems {
		t.Fatal(err)
	}

	if stats := r.Stats(); stats.Bound != 9 {
		t.Fatalf("Stats().Bound after the concurrent bindings = %d, want the nine registered passes", stats.Bound)
	}
	reload, err := r.NeedsReload(impl.RolePrepass, impl.RoleMain)
	if err != nil {
		t.Fatalf("NeedsReload after the concurrent bindings failed: %v", err)
	}
	if !reload {
		t.Fatal("NeedsReload(prepass, main) after the concurrent bindings = false, want true")
	}
}
