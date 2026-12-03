package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch57-go-game-other-14"
)

func rollbackConfig() impl.RollbackConfig {
	return impl.RollbackConfig{
		FrameBudget: 10,
		Entries: []impl.SettingEntry{
			{
				Key:     "shadow",
				Default: "medium",
				Values:  []string{"low", "medium", "high"},
				Costs:   map[string]int{"low": 1, "medium": 3, "high": 6},
			},
			{
				Key:     "aa",
				Default: "off",
				Values:  []string{"off", "2x", "4x"},
				Costs:   map[string]int{"off": 0, "2x": 2, "4x": 4},
			},
			{
				Key:     "resolution",
				Default: "1080p",
				Values:  []string{"1080p", "1440p", "2160p"},
				Costs:   map[string]int{"1080p": 2, "1440p": 4, "2160p": 8},
			},
		},
	}
}

func newRollback(t *testing.T) *impl.SettingsRuntimeRollback {
	t.Helper()
	r := impl.NewSettingsRuntimeRollback(rollbackConfig())
	if r == nil {
		t.Fatal("NewSettingsRuntimeRollback returned nil")
	}
	return r
}

func stageAll(t *testing.T, r *impl.SettingsRuntimeRollback, shadow, aa, resolution string) {
	t.Helper()
	values := map[string]string{"shadow": shadow, "aa": aa, "resolution": resolution}
	for key, value := range values {
		if err := r.Stage(key, value); err != nil {
			t.Fatalf("Stage(%q, %q) failed: %v", key, value, err)
		}
	}
}

func effectiveOf(t *testing.T, r *impl.SettingsRuntimeRollback, key string) string {
	t.Helper()
	value, err := r.Effective(key)
	if err != nil {
		t.Fatalf("Effective(%q) failed: %v", key, err)
	}
	return value
}

func userValueOf(t *testing.T, r *impl.SettingsRuntimeRollback, key string) string {
	t.Helper()
	value, err := r.UserValue(key)
	if err != nil {
		t.Fatalf("UserValue(%q) failed: %v", key, err)
	}
	return value
}

func TestNewSeedsDefaultValues(t *testing.T) {
	r := newRollback(t)
	if r.Locked() {
		t.Fatal("a fresh module reports Locked after construction")
	}
	want := map[string]string{"shadow": "medium", "aa": "off", "resolution": "1080p"}
	for key, def := range want {
		if got := effectiveOf(t, r, key); got != def {
			t.Fatalf("Effective(%q) = %q, want the default %q", key, got, def)
		}
		if got := userValueOf(t, r, key); got != def {
			t.Fatalf("UserValue(%q) = %q, want the default %q", key, got, def)
		}
	}
	var zero impl.RollbackStats
	if got := r.Stats(); got != zero {
		t.Fatalf("Stats of a fresh module = %+v, want the zero counters", got)
	}
}

func TestStageRejectsUnknownKeyAndIllegalValue(t *testing.T) {
	r := newRollback(t)
	if err := r.Stage("framerate", "60"); !errors.Is(err, impl.ErrValidationFailed) {
		t.Fatalf("Stage on an unregistered key error = %v, want ErrValidationFailed", err)
	}
	if err := r.Stage("shadow", "ultra"); !errors.Is(err, impl.ErrValidationFailed) {
		t.Fatalf("Stage with an illegal value error = %v, want ErrValidationFailed", err)
	}
	if got := effectiveOf(t, r, "shadow"); got != "medium" {
		t.Fatalf("Effective(shadow) after rejected stages = %q, want the untouched medium", got)
	}
	if got := userValueOf(t, r, "shadow"); got != "medium" {
		t.Fatalf("UserValue(shadow) after rejected stages = %q, want the untouched medium", got)
	}
	if got := r.Stats().Staged; got != 0 {
		t.Fatalf("Stats().Staged after rejected stages = %d, want 0", got)
	}
}

func TestStageWritesCandidateAndKeepsUserValue(t *testing.T) {
	r := newRollback(t)
	if err := r.Stage("shadow", "high"); err != nil {
		t.Fatalf("Stage(shadow, high) failed: %v", err)
	}
	if got := effectiveOf(t, r, "shadow"); got != "high" {
		t.Fatalf("Effective(shadow) after Stage = %q, want the candidate high", got)
	}
	if got := userValueOf(t, r, "shadow"); got != "medium" {
		t.Fatalf("UserValue(shadow) after Stage = %q, want the untouched player value medium", got)
	}

	if err := r.Stage("shadow", "low"); err != nil {
		t.Fatalf("second Stage(shadow, low) failed: %v", err)
	}
	if got := effectiveOf(t, r, "shadow"); got != "low" {
		t.Fatalf("Effective(shadow) after a repeated Stage = %q, want the last candidate low", got)
	}

	if err := r.Stage("resolution", "1440p"); err != nil {
		t.Fatalf("Stage(resolution, 1440p) failed: %v", err)
	}
	if got := effectiveOf(t, r, "resolution"); got != "1440p" {
		t.Fatalf("Effective(resolution) after Stage = %q, want 1440p", got)
	}
	if got := userValueOf(t, r, "resolution"); got != "1080p" {
		t.Fatalf("UserValue(resolution) after Stage = %q, want the untouched 1080p", got)
	}
	if got := r.Stats().Staged; got != 3 {
		t.Fatalf("Stats().Staged = %d, want 3", got)
	}
}

func TestValidateAndCommitNeedCandidate(t *testing.T) {
	r := newRollback(t)
	if _, err := r.Validate(3); !errors.Is(err, impl.ErrStagedEmpty) {
		t.Fatalf("Validate without a candidate error = %v, want ErrStagedEmpty", err)
	}
	if err := r.Commit(); !errors.Is(err, impl.ErrStagedEmpty) {
		t.Fatalf("Commit without a candidate error = %v, want ErrStagedEmpty", err)
	}
	if r.Locked() {
		t.Fatal("an empty Validate or Commit locked the module")
	}
	if got := r.Stats().Passed + r.Stats().Failed; got != 0 {
		t.Fatalf("validation counters after empty attempts = %d, want 0", got)
	}
}

func TestRepeatedValidationInSameTickIsStable(t *testing.T) {
	pass := newRollback(t)
	stageAll(t, pass, "high", "2x", "1080p")
	for i := 0; i < 3; i++ {
		verdict, err := pass.Validate(7)
		if err != nil {
			t.Fatalf("Validate attempt %d failed: %v", i, err)
		}
		if verdict != impl.VerdictPass {
			t.Fatalf("Validate attempt %d at tick 7 = %q, want VerdictPass", i, verdict)
		}
	}

	fail := newRollback(t)
	stageAll(t, fail, "high", "4x", "2160p")
	for i := 0; i < 3; i++ {
		verdict, err := fail.Validate(7)
		if err != nil {
			t.Fatalf("Validate attempt %d on the heavy group failed: %v", i, err)
		}
		if verdict != impl.VerdictFail {
			t.Fatalf("Validate attempt %d at tick 7 = %q, want VerdictFail", i, verdict)
		}
	}
}

func TestCommitAppliesValidatedGroup(t *testing.T) {
	r := newRollback(t)
	stageAll(t, r, "high", "2x", "1080p")
	verdict, err := r.Validate(3)
	if err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if verdict != impl.VerdictPass {
		t.Fatalf("Validate = %q, want VerdictPass", verdict)
	}
	if err := r.Commit(); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	applied := map[string]string{"shadow": "high", "aa": "2x", "resolution": "1080p"}
	for key, want := range applied {
		if got := effectiveOf(t, r, key); got != want {
			t.Fatalf("Effective(%q) after Commit = %q, want %q", key, got, want)
		}
		if got := userValueOf(t, r, key); got != want {
			t.Fatalf("UserValue(%q) after Commit = %q, want %q", key, got, want)
		}
	}
	if err := r.Commit(); !errors.Is(err, impl.ErrAlreadyCommitted) {
		t.Fatalf("second Commit error = %v, want ErrAlreadyCommitted", err)
	}
	if got := r.Stats().Committed; got != 1 {
		t.Fatalf("Stats().Committed = %d, want 1", got)
	}
}

func TestCommitRequiresPassingValidation(t *testing.T) {
	unvalidated := newRollback(t)
	stageAll(t, unvalidated, "high", "2x", "1080p")
	if err := unvalidated.Commit(); !errors.Is(err, impl.ErrValidationFailed) {
		t.Fatalf("Commit before Validate error = %v, want ErrValidationFailed", err)
	}
	if got := effectiveOf(t, unvalidated, "shadow"); got != "high" {
		t.Fatalf("Effective(shadow) after a rejected commit = %q, want the candidate high", got)
	}
	verdict, err := unvalidated.Validate(4)
	if err != nil {
		t.Fatalf("Validate after the rejected commit failed: %v", err)
	}
	if verdict != impl.VerdictPass {
		t.Fatalf("Validate after the rejected commit = %q, want VerdictPass", verdict)
	}
	if err := unvalidated.Commit(); err != nil {
		t.Fatalf("Commit after a passing Validate failed: %v", err)
	}

	failed := newRollback(t)
	stageAll(t, failed, "high", "4x", "2160p")
	if verdict, err := failed.Validate(4); err != nil || verdict != impl.VerdictFail {
		t.Fatalf("Validate of the heavy group = (%q, %v), want (VerdictFail, nil)", verdict, err)
	}
	if err := failed.Commit(); !errors.Is(err, impl.ErrValidationFailed) {
		t.Fatalf("Commit after a failing Validate error = %v, want ErrValidationFailed", err)
	}
	if got := effectiveOf(t, failed, "aa"); got != "4x" {
		t.Fatalf("Effective(aa) after the failed application = %q, want the candidate 4x", got)
	}
}

func TestRollbackRestoresWholeGroupAtomically(t *testing.T) {
	r := newRollback(t)
	stageAll(t, r, "high", "4x", "2160p")
	if verdict, err := r.Validate(2); err != nil || verdict != impl.VerdictFail {
		t.Fatalf("Validate of the heavy group = (%q, %v), want (VerdictFail, nil)", verdict, err)
	}

	report, err := r.Rollback()
	if err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if report.RolledBack != 3 {
		t.Fatalf("RollbackReport.RolledBack = %d, want 3", report.RolledBack)
	}
	if !report.Locked {
		t.Fatal("RollbackReport.Locked = false, want true")
	}
	sort.Strings(report.Keys)
	if got := strings.Join(report.Keys, ","); got != "aa,resolution,shadow" {
		t.Fatalf("RollbackReport.Keys = %q, want the whole group", got)
	}
	if !r.Locked() {
		t.Fatal("Locked() = false after Rollback, want true")
	}

	defaults := map[string]string{"shadow": "medium", "aa": "off", "resolution": "1080p"}
	for key, want := range defaults {
		if got := effectiveOf(t, r, key); got != want {
			t.Fatalf("Effective(%q) after Rollback = %q, want the committed %q", key, got, want)
		}
	}
	if stats := r.Stats(); stats.Rollbacks != 1 || stats.Locks != 1 {
		t.Fatalf("Stats after Rollback = %+v, want one rollback and one lock", stats)
	}
}

func TestSecondRollbackReturnsLimit(t *testing.T) {
	r := newRollback(t)
	stageAll(t, r, "high", "4x", "2160p")
	if verdict, err := r.Validate(2); err != nil || verdict != impl.VerdictFail {
		t.Fatalf("Validate of the heavy group = (%q, %v), want (VerdictFail, nil)", verdict, err)
	}
	if _, err := r.Rollback(); err != nil {
		t.Fatalf("first Rollback failed: %v", err)
	}

	report, err := r.Rollback()
	if !errors.Is(err, impl.ErrRollbackLimit) {
		t.Fatalf("second Rollback error = %v, want ErrRollbackLimit", err)
	}
	if report.RolledBack != 0 || len(report.Keys) != 0 || report.Locked {
		t.Fatalf("second Rollback report = %+v, want an empty report", report)
	}
	if !r.Locked() {
		t.Fatal("Locked() = false after the second Rollback, want the lock kept")
	}
	if got := effectiveOf(t, r, "shadow"); got != "medium" {
		t.Fatalf("Effective(shadow) after the second Rollback = %q, want medium", got)
	}
	if stats := r.Stats(); stats.Rollbacks != 1 || stats.Locks != 1 {
		t.Fatalf("Stats after the second Rollback = %+v, want the counters unchanged", stats)
	}
}

func TestLockedRejectsValidateUntilReset(t *testing.T) {
	r := newRollback(t)
	stageAll(t, r, "high", "4x", "2160p")
	if verdict, err := r.Validate(2); err != nil || verdict != impl.VerdictFail {
		t.Fatalf("Validate of the heavy group = (%q, %v), want (VerdictFail, nil)", verdict, err)
	}
	if _, err := r.Rollback(); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}

	if _, err := r.Validate(3); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("Validate while locked error = %v, want ErrLocked", err)
	}
	if err := r.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if r.Locked() {
		t.Fatal("Locked() = true after Reset, want false")
	}
	if _, err := r.Validate(3); !errors.Is(err, impl.ErrStagedEmpty) {
		t.Fatalf("Validate after Reset error = %v, want ErrStagedEmpty", err)
	}
	if got := r.Stats().Resets; got != 1 {
		t.Fatalf("Stats().Resets = %d, want 1", got)
	}
}

func TestResetKeepsEffectiveAndStartsNewRound(t *testing.T) {
	r := newRollback(t)
	stageAll(t, r, "high", "4x", "2160p")
	if verdict, err := r.Validate(2); err != nil || verdict != impl.VerdictFail {
		t.Fatalf("Validate of the heavy group = (%q, %v), want (VerdictFail, nil)", verdict, err)
	}
	if _, err := r.Rollback(); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if err := r.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	defaults := map[string]string{"shadow": "medium", "aa": "off", "resolution": "1080p"}
	for key, want := range defaults {
		if got := effectiveOf(t, r, key); got != want {
			t.Fatalf("Effective(%q) after Reset = %q, want %q", key, got, want)
		}
	}

	stageAll(t, r, "high", "2x", "1080p")
	if verdict, err := r.Validate(6); err != nil || verdict != impl.VerdictPass {
		t.Fatalf("Validate after Reset = (%q, %v), want (VerdictPass, nil)", verdict, err)
	}
	if err := r.Commit(); err != nil {
		t.Fatalf("Commit after Reset failed: %v", err)
	}
	applied := map[string]string{"shadow": "high", "aa": "2x", "resolution": "1080p"}
	for key, want := range applied {
		if got := effectiveOf(t, r, key); got != want {
			t.Fatalf("Effective(%q) after the new round = %q, want %q", key, got, want)
		}
		if got := userValueOf(t, r, key); got != want {
			t.Fatalf("UserValue(%q) after the new round = %q, want %q", key, got, want)
		}
	}
	stats := r.Stats()
	if stats.Rollbacks != 1 || stats.Resets != 1 || stats.Committed != 1 {
		t.Fatalf("Stats after the new round = %+v, want one rollback, one reset and one commit", stats)
	}
}

func TestSnapshotRestoresCandidateState(t *testing.T) {
	r := newRollback(t)
	stageAll(t, r, "high", "2x", "1080p")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := r.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if got := effectiveOf(t, r, "shadow"); got != "high" {
		t.Fatalf("Effective(shadow) after a rejected Restore = %q, want the candidate high", got)
	}
	if r.Locked() {
		t.Fatal("a rejected Restore changed the lock state")
	}

	fresh := newRollback(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore of a valid snapshot failed: %v", err)
	}
	if fresh.Locked() {
		t.Fatal("restored module reports Locked, want false")
	}
	staged := map[string]string{"shadow": "high", "aa": "2x", "resolution": "1080p"}
	for key, want := range staged {
		if got := effectiveOf(t, fresh, key); got != want {
			t.Fatalf("restored Effective(%q) = %q, want the candidate %q", key, got, want)
		}
	}
	verdict, err := fresh.Validate(11)
	if err != nil {
		t.Fatalf("Validate after Restore failed: %v", err)
	}
	if verdict != impl.VerdictPass {
		t.Fatalf("Validate after Restore = %q, want VerdictPass", verdict)
	}
	if err := fresh.Commit(); err != nil {
		t.Fatalf("Commit after Restore failed: %v", err)
	}
	for key, want := range staged {
		if got := userValueOf(t, fresh, key); got != want {
			t.Fatalf("UserValue(%q) after restored Commit = %q, want %q", key, got, want)
		}
	}
}

func TestSnapshotKeepsLockAndRollbackUse(t *testing.T) {
	r := newRollback(t)
	stageAll(t, r, "high", "4x", "2160p")
	if verdict, err := r.Validate(2); err != nil || verdict != impl.VerdictFail {
		t.Fatalf("Validate of the heavy group = (%q, %v), want (VerdictFail, nil)", verdict, err)
	}
	if _, err := r.Rollback(); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after Rollback failed: %v", err)
	}

	fresh := newRollback(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore of the locked snapshot failed: %v", err)
	}
	if !fresh.Locked() {
		t.Fatal("restored module reports Locked = false, want true")
	}
	if got := effectiveOf(t, fresh, "resolution"); got != "1080p" {
		t.Fatalf("restored Effective(resolution) = %q, want the committed 1080p", got)
	}
	if _, err := fresh.Validate(5); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("Validate on the restored locked module error = %v, want ErrLocked", err)
	}
	if _, err := fresh.Rollback(); !errors.Is(err, impl.ErrRollbackLimit) {
		t.Fatalf("Rollback on the restored locked module error = %v, want ErrRollbackLimit", err)
	}
	if err := fresh.Reset(); err != nil {
		t.Fatalf("Reset on the restored module failed: %v", err)
	}
	if fresh.Locked() {
		t.Fatal("Locked() = true after Reset on the restored module, want false")
	}
}

func TestStatsCountsOperationsAndIsRepeatable(t *testing.T) {
	r := newRollback(t)
	stageAll(t, r, "high", "2x", "1080p")
	if verdict, err := r.Validate(1); err != nil || verdict != impl.VerdictPass {
		t.Fatalf("Validate of the light group = (%q, %v), want (VerdictPass, nil)", verdict, err)
	}
	if err := r.Commit(); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	stageAll(t, r, "high", "4x", "2160p")
	if verdict, err := r.Validate(2); err != nil || verdict != impl.VerdictFail {
		t.Fatalf("Validate of the heavy group = (%q, %v), want (VerdictFail, nil)", verdict, err)
	}
	if _, err := r.Rollback(); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if err := r.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}

	want := impl.RollbackStats{
		Staged:    6,
		Passed:    1,
		Failed:    1,
		Committed: 1,
		Rollbacks: 1,
		Locks:     1,
		Resets:    1,
	}
	if got := r.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
	if again := r.Stats(); again != want {
		t.Fatalf("repeated Stats = %+v, want the unchanged %+v", again, want)
	}
}

func TestConcurrentRollbackOnlyOneSucceeds(t *testing.T) {
	r := newRollback(t)
	stageAll(t, r, "high", "4x", "2160p")
	if verdict, err := r.Validate(2); err != nil || verdict != impl.VerdictFail {
		t.Fatalf("Validate of the heavy group = (%q, %v), want (VerdictFail, nil)", verdict, err)
	}

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	var okCount int32
	var limitCount int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			switch _, err := r.Rollback(); {
			case err == nil:
				atomic.AddInt32(&okCount, 1)
			case errors.Is(err, impl.ErrRollbackLimit):
				atomic.AddInt32(&limitCount, 1)
			default:
				t.Errorf("concurrent Rollback error = %v, want nil or ErrRollbackLimit", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := atomic.LoadInt32(&okCount); got != 1 {
		t.Fatalf("successful rollbacks = %d, want exactly 1", got)
	}
	if got := atomic.LoadInt32(&limitCount); got != workers-1 {
		t.Fatalf("limited rollbacks = %d, want %d", got, workers-1)
	}
	if !r.Locked() {
		t.Fatal("Locked() = false after the concurrent rollback, want true")
	}
	if got := effectiveOf(t, r, "shadow"); got != "medium" {
		t.Fatalf("Effective(shadow) after the concurrent rollback = %q, want medium", got)
	}
	if got := r.Stats().Rollbacks; got != 1 {
		t.Fatalf("Stats().Rollbacks = %d, want 1", got)
	}
}
