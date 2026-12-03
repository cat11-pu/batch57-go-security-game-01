package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-game-render-10"
)

func newMigration(t *testing.T, from, to string, maxError float64) *impl.DepthConventionMigration {
	t.Helper()
	m := impl.NewDepthConventionMigration(from, to, maxError)
	if m == nil {
		t.Fatal("NewDepthConventionMigration returned nil")
	}
	return m
}

func mustRegister(t *testing.T, m *impl.DepthConventionMigration, id, kind string, deps ...string) {
	t.Helper()
	if err := m.RegisterConsumer(id, kind, deps); err != nil {
		t.Fatalf("RegisterConsumer(%q, %q, %v) failed: %v", id, kind, deps, err)
	}
}

func mustApply(t *testing.T, m *impl.DepthConventionMigration) string {
	t.Helper()
	id, err := m.ApplyNext()
	if err != nil {
		t.Fatalf("ApplyNext failed: %v", err)
	}
	if id == "" {
		t.Fatal("ApplyNext returned an empty consumer number")
	}
	return id
}

func mustPlan(t *testing.T, m *impl.DepthConventionMigration) []string {
	t.Helper()
	order, err := m.Plan()
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	return order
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

func consumerOf(t *testing.T, m *impl.DepthConventionMigration, id string) impl.ConsumerInfo {
	t.Helper()
	for _, info := range m.Consumers() {
		if info.ID == id {
			return info
		}
	}
	t.Fatalf("consumer %q is missing from Consumers()", id)
	return impl.ConsumerInfo{}
}

func TestRegisterConsumerIsIdempotentPerKind(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "main", impl.KindMain)
	mustRegister(t, m, "main", impl.KindMain, "main")

	info := consumerOf(t, m, "main")
	if info.Kind != impl.KindMain || info.State != impl.ConsumerLegacy {
		t.Fatalf("registered consumer = %+v, want kind main on the old convention", info)
	}
	if len(info.DependsOn) != 0 {
		t.Fatalf("repeated registration changed the dependencies: %v", info.DependsOn)
	}
	if err := m.RegisterConsumer("main", impl.KindFog, nil); !errors.Is(err, impl.ErrUnknownConsumer) {
		t.Fatalf("re-registration under another kind error = %v, want ErrUnknownConsumer", err)
	}
	if err := m.RegisterConsumer("", impl.KindMain, nil); !errors.Is(err, impl.ErrUnknownConsumer) {
		t.Fatalf("blank consumer number error = %v, want ErrUnknownConsumer", err)
	}
	infos := m.Consumers()
	if len(infos) != 1 {
		t.Fatalf("Consumers() returned %d entries after duplicate registrations, want 1", len(infos))
	}
	if stats := m.Stats(); stats.Consumers != 1 || stats.Migrated != 0 {
		t.Fatalf("Stats = %+v, want one consumer on the old convention", stats)
	}
}

func TestPlanRejectsUnknownDependency(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "post", impl.KindPost, "ghost")

	if _, err := m.Plan(); !errors.Is(err, impl.ErrUnknownConsumer) {
		t.Fatalf("Plan with a missing dependency error = %v, want ErrUnknownConsumer", err)
	}
	if _, err := m.ApplyNext(); !errors.Is(err, impl.ErrUnknownConsumer) {
		t.Fatalf("ApplyNext with a missing dependency error = %v, want ErrUnknownConsumer", err)
	}
	if st := m.Status(); st.Stage != impl.StagePending || st.Migrated != 0 {
		t.Fatalf("Status after a rejected plan = %+v, want a pending migration", st)
	}

	mustRegister(t, m, "ghost", impl.KindFog)
	if order := mustPlan(t, m); !sameStrings(order, []string{"ghost", "post"}) {
		t.Fatalf("Plan = %v, want [ghost post] after the missing consumer was registered", order)
	}
}

func TestPlanOrdersDependenciesBeforeDependents(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "main", impl.KindMain)
	mustRegister(t, m, "fog", impl.KindFog, "main")
	mustRegister(t, m, "post", impl.KindPost, "main")
	mustRegister(t, m, "depth_cache", impl.KindCache, "fog", "post")

	want := []string{"main", "fog", "post", "depth_cache"}
	first := mustPlan(t, m)
	if !sameStrings(first, want) {
		t.Fatalf("Plan = %v, want %v", first, want)
	}
	second := mustPlan(t, m)
	if !sameStrings(second, want) {
		t.Fatalf("second Plan = %v, want the same %v", second, want)
	}
}

func TestPlanRejectsDependencyCycle(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "alpha", impl.KindMain, "beta")
	mustRegister(t, m, "beta", impl.KindFog, "alpha")

	if _, err := m.Plan(); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("Plan on a cycle error = %v, want ErrDependencyCycle", err)
	}
	if _, err := m.ApplyNext(); !errors.Is(err, impl.ErrDependencyCycle) {
		t.Fatalf("ApplyNext on a cycle error = %v, want ErrDependencyCycle", err)
	}
	if st := m.Status(); st.Stage != impl.StagePending || st.Migrated != 0 {
		t.Fatalf("Status after a cycle = %+v, want the migration not to start", st)
	}
	if stats := m.Stats(); stats.Migrated != 0 || stats.Steps != 0 {
		t.Fatalf("Stats after a cycle = %+v, want no rewritten consumer", stats)
	}
}

func TestApplyNextRewritesOneConsumerPerCall(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "base", impl.KindMain)
	mustRegister(t, m, "fog", impl.KindFog, "base")

	if got := mustApply(t, m); got != "base" {
		t.Fatalf("first ApplyNext = %q, want base", got)
	}
	if st := m.Status(); st.Stage != impl.StageMigrating || st.Total != 2 || st.Migrated != 1 || st.Remaining != 1 {
		t.Fatalf("Status after one step = %+v, want 1 of 2 rewritten", st)
	}
	if stats := m.Stats(); stats.Migrated != 1 || stats.Steps != 1 {
		t.Fatalf("Stats after one step = %+v, want a single rewrite", stats)
	}

	if got := mustApply(t, m); got != "fog" {
		t.Fatalf("second ApplyNext = %q, want fog", got)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate after every consumer was rewritten failed: %v", err)
	}
	if st := m.Status(); st.Stage != impl.StageActive || st.Migrated != 2 || st.Remaining != 0 {
		t.Fatalf("Status after validation = %+v, want an active migration", st)
	}
	if id, err := m.ApplyNext(); err != nil || id != "" {
		t.Fatalf("ApplyNext after activation = %q/%v, want an empty number and no error", id, err)
	}
	if stats := m.Stats(); stats.Steps != 2 || stats.Migrated != 2 {
		t.Fatalf("Stats after activation = %+v, want the scene to stay fully rewritten", stats)
	}
}

func TestValidateWaitsForEveryConsumer(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "alpha", impl.KindMain)
	mustRegister(t, m, "beta", impl.KindFog, "alpha")

	if err := m.Validate(); !errors.Is(err, impl.ErrMigrationIncomplete) {
		t.Fatalf("Validate before the pass started error = %v, want ErrMigrationIncomplete", err)
	}
	if got := mustApply(t, m); got != "alpha" {
		t.Fatalf("ApplyNext = %q, want alpha", got)
	}
	if err := m.Validate(); !errors.Is(err, impl.ErrMigrationIncomplete) {
		t.Fatalf("Validate halfway through error = %v, want ErrMigrationIncomplete", err)
	}
	if st := m.Status(); st.Stage != impl.StageMigrating || st.Migrated != 1 {
		t.Fatalf("Status halfway through = %+v, want a migrating scene", st)
	}

	if got := mustApply(t, m); got != "beta" {
		t.Fatalf("ApplyNext = %q, want beta", got)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate with every consumer rewritten failed: %v", err)
	}
	if st := m.Status(); st.Stage != impl.StageActive {
		t.Fatalf("Status after validation = %+v, want active", st)
	}
}

func TestUnsupportedConsumerFailsWholePass(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "base", impl.KindMain)
	mustRegister(t, m, "fog", impl.KindFog, "base")
	mustRegister(t, m, "volume", "volume", "fog")

	if got := mustApply(t, m); got != "base" {
		t.Fatalf("first ApplyNext = %q, want base", got)
	}
	if got := mustApply(t, m); got != "fog" {
		t.Fatalf("second ApplyNext = %q, want fog", got)
	}
	if _, err := m.ApplyNext(); !errors.Is(err, impl.ErrUnsupportedConsumer) {
		t.Fatalf("ApplyNext on an unsupported consumer error = %v, want ErrUnsupportedConsumer", err)
	}
	if st := m.Status(); st.Stage != impl.StageFailed || st.Migrated != 2 {
		t.Fatalf("Status after the rejected kind = %+v, want a failed pass with two rewritten consumers", st)
	}
	if got := consumerOf(t, m, "volume"); got.State != impl.ConsumerUnsupported {
		t.Fatalf("unsupported consumer state = %q, want %q", got.State, impl.ConsumerUnsupported)
	}
	if _, err := m.ApplyNext(); !errors.Is(err, impl.ErrMigrationIncomplete) {
		t.Fatalf("ApplyNext after the failed rewrite error = %v, want ErrMigrationIncomplete", err)
	}
	if _, err := m.Plan(); !errors.Is(err, impl.ErrMigrationIncomplete) {
		t.Fatalf("Plan after the failed rewrite error = %v, want ErrMigrationIncomplete", err)
	}

	if err := m.Rollback(); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if st := m.Status(); st.Stage != impl.StageRolledBack || st.Migrated != 0 || st.Remaining != 3 {
		t.Fatalf("Status after Rollback = %+v, want every consumer back on the old convention", st)
	}
	for _, id := range []string{"base", "fog", "volume"} {
		if info := consumerOf(t, m, id); info.State != impl.ConsumerLegacy {
			t.Fatalf("consumer %q state after Rollback = %q, want %q", id, info.State, impl.ConsumerLegacy)
		}
	}
	if err := m.Validate(); !errors.Is(err, impl.ErrMigrationIncomplete) {
		t.Fatalf("Validate after Rollback error = %v, want ErrMigrationIncomplete", err)
	}
	if got := mustApply(t, m); got != "base" {
		t.Fatalf("ApplyNext after Rollback = %q, want a fresh pass starting at base", got)
	}
	if stats := m.Stats(); stats.Unsupported != 1 {
		t.Fatalf("Stats.Unsupported = %d, want the one unsupported kind to stay visible", stats.Unsupported)
	}
}

func TestRollbackRestoresCachedTextureMarks(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "color", impl.KindMain)
	mustRegister(t, m, "depth_cache", impl.KindCache, "color")

	if got := mustApply(t, m); got != "color" {
		t.Fatalf("first ApplyNext = %q, want color", got)
	}
	if got := mustApply(t, m); got != "depth_cache" {
		t.Fatalf("second ApplyNext = %q, want depth_cache", got)
	}
	if stats := m.Stats(); stats.RemappedCaches != 1 || stats.InvalidCaches != 0 {
		t.Fatalf("Stats after the pass = %+v, want one remapped cached texture", stats)
	}
	if info := consumerOf(t, m, "depth_cache"); info.CacheMark != impl.CacheMarkRemapped {
		t.Fatalf("cached texture mark = %q, want %q", info.CacheMark, impl.CacheMarkRemapped)
	}

	if err := m.Rollback(); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if stats := m.Stats(); stats.RemappedCaches != 0 || stats.InvalidCaches != 0 || stats.Migrated != 0 {
		t.Fatalf("Stats after Rollback = %+v, want the old texture marks and no rewritten consumer", stats)
	}
	if info := consumerOf(t, m, "depth_cache"); info.CacheMark != impl.CacheMarkLegacy {
		t.Fatalf("cached texture mark after Rollback = %q, want %q", info.CacheMark, impl.CacheMarkLegacy)
	}
	if st := m.Status(); st.Stage != impl.StageRolledBack {
		t.Fatalf("Status after Rollback = %+v, want rolledback", st)
	}
}

func TestRollbackAfterActiveReturnsToOldConvention(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "alpha", impl.KindMain)
	mustRegister(t, m, "beta", impl.KindFog, "alpha")
	mustApply(t, m)
	mustApply(t, m)
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if id, err := m.ApplyNext(); err != nil || id != "" {
		t.Fatalf("ApplyNext on an active migration = %q/%v, want an empty number and no error", id, err)
	}

	if err := m.Rollback(); err != nil {
		t.Fatalf("Rollback after activation failed: %v", err)
	}
	if st := m.Status(); st.Stage != impl.StageRolledBack || st.Migrated != 0 {
		t.Fatalf("Status after Rollback = %+v, want the whole scene on the old convention", st)
	}
	for _, id := range []string{"alpha", "beta"} {
		if info := consumerOf(t, m, id); info.State != impl.ConsumerLegacy {
			t.Fatalf("consumer %q state after Rollback = %q, want %q", id, info.State, impl.ConsumerLegacy)
		}
	}
	if err := m.Validate(); !errors.Is(err, impl.ErrMigrationIncomplete) {
		t.Fatalf("Validate after Rollback error = %v, want ErrMigrationIncomplete", err)
	}
	if got := mustApply(t, m); got != "alpha" {
		t.Fatalf("ApplyNext after Rollback = %q, want the pass to restart at alpha", got)
	}
}

func TestSnapshotRestoreContinuesMigrationStage(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "first", impl.KindMain)
	mustRegister(t, m, "second", impl.KindFog, "first")
	mustRegister(t, m, "third", impl.KindPost, "second")
	if got := mustApply(t, m); got != "first" {
		t.Fatalf("ApplyNext = %q, want first", got)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newMigration(t, "other", "convention", 99)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if st := restored.Status(); st.Stage != impl.StageMigrating || st.Total != 3 || st.Migrated != 1 || st.Remaining != 2 {
		t.Fatalf("restored Status = %+v, want the pass to continue at 1 of 3", st)
	}
	if got := mustApply(t, restored); got != "second" {
		t.Fatalf("ApplyNext after Restore = %q, want second", got)
	}
	if got := mustApply(t, restored); got != "third" {
		t.Fatalf("ApplyNext after Restore = %q, want third", got)
	}
	if err := restored.Validate(); err != nil {
		t.Fatalf("Validate after Restore failed: %v", err)
	}
	if st := restored.Status(); st.Stage != impl.StageActive || st.Migrated != 3 {
		t.Fatalf("Status after restored validation = %+v, want an active migration", st)
	}
}

func TestRestoreRejectsCorruptSnapshot(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "first", impl.KindMain)
	mustRegister(t, m, "second", impl.KindFog, "first")
	mustRegister(t, m, "third", impl.KindPost, "second")
	mustApply(t, m)
	before := m.Status()

	if err := m.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := m.Restore([]byte("{}")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty document error = %v, want ErrInvalidSnapshot", err)
	}
	after := m.Status()
	if after.Stage != before.Stage || after.Total != before.Total || after.Migrated != before.Migrated {
		t.Fatalf("Status after rejected restores = %+v, want the untouched %+v", after, before)
	}
	if got := mustApply(t, m); got != "second" {
		t.Fatalf("ApplyNext after rejected restores = %q, want second", got)
	}
}

func TestSnapshotKeepsCachedTextureMarks(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "color", impl.KindMain)
	mustRegister(t, m, "depth_cache", impl.KindCache, "color")
	mustApply(t, m)
	mustApply(t, m)
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	restored := newMigration(t, "clip", "reversed", 0.01)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if st := restored.Status(); st.Stage != impl.StageActive || st.Migrated != 2 {
		t.Fatalf("restored Status = %+v, want an active migration", st)
	}
	if stats := restored.Stats(); stats.RemappedCaches != 1 || stats.InvalidCaches != 0 {
		t.Fatalf("restored Stats = %+v, want one remapped cached texture", stats)
	}
	if info := consumerOf(t, restored, "depth_cache"); info.CacheMark != impl.CacheMarkRemapped {
		t.Fatalf("restored cached texture mark = %q, want %q", info.CacheMark, impl.CacheMarkRemapped)
	}
}

func TestRebuildLinearDepthRequiresKnownActiveConsumer(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "main", impl.KindMain)

	if _, err := m.RebuildLinearDepth("ghost", []float64{0.5}); !errors.Is(err, impl.ErrUnknownConsumer) {
		t.Fatalf("rebuild for an unknown consumer error = %v, want ErrUnknownConsumer", err)
	}
	if _, err := m.RebuildLinearDepth("main", []float64{0.5}); !errors.Is(err, impl.ErrMigrationIncomplete) {
		t.Fatalf("rebuild before activation error = %v, want ErrMigrationIncomplete", err)
	}

	mustApply(t, m)
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	out, err := m.RebuildLinearDepth("main", []float64{0.5})
	if err != nil {
		t.Fatalf("rebuild after activation failed: %v", err)
	}
	if len(out) != 1 || out[0] != 0.5 {
		t.Fatalf("rebuilt values = %v, want a single 0.5 sample", out)
	}
}

func TestRebuildLinearDepthUsesTargetConvention(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.001)
	mustRegister(t, m, "main", impl.KindMain)
	mustApply(t, m)
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	out, err := m.RebuildLinearDepth("main", []float64{0, 0.25, 0.5, 1})
	if err != nil {
		t.Fatalf("RebuildLinearDepth failed: %v", err)
	}
	want := []float64{1, 0.75, 0.5, 0}
	if len(out) != len(want) {
		t.Fatalf("rebuilt %d values, want %d", len(out), len(want))
	}
	for i := range want {
		if diff := out[i] - want[i]; diff > 1e-9 || diff < -1e-9 {
			t.Fatalf("rebuilt value %d = %v, want %v", i, out[i], want[i])
		}
	}
}

func TestRebuildLinearDepthEnforcesErrorBound(t *testing.T) {
	m := newMigration(t, "clip", "reversed", 0.01)
	mustRegister(t, m, "main", impl.KindMain)
	mustApply(t, m)
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	if _, err := m.RebuildLinearDepth("main", []float64{1.2}); !errors.Is(err, impl.ErrLinearDepthMismatch) {
		t.Fatalf("rebuild above the valid range error = %v, want ErrLinearDepthMismatch", err)
	}
	if _, err := m.RebuildLinearDepth("main", []float64{0.2, -0.3}); !errors.Is(err, impl.ErrLinearDepthMismatch) {
		t.Fatalf("rebuild below the valid range error = %v, want ErrLinearDepthMismatch", err)
	}
	out, err := m.RebuildLinearDepth("main", []float64{0, 0.5, 1})
	if err != nil {
		t.Fatalf("rebuild inside the valid range failed: %v", err)
	}
	if len(out) != 3 || out[0] != 1 || out[1] != 0.5 || out[2] != 0 {
		t.Fatalf("rebuilt values = %v, want [1 0.5 0]", out)
	}
}
