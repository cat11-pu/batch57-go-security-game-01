package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-16"
)

func newMountContext(t *testing.T) *impl.MountContextParams {
	t.Helper()
	c := impl.NewMountContextParams()
	if c == nil {
		t.Fatal("NewMountContextParams returned nil")
	}
	return c
}

func mustOpenContext(t *testing.T, c *impl.MountContextParams, source, fstype string) {
	t.Helper()
	if err := c.Open(source, fstype); err != nil {
		t.Fatalf("Open(%q, %q) failed: %v", source, fstype, err)
	}
}

func mustSetString(t *testing.T, c *impl.MountContextParams, key, value string) {
	t.Helper()
	if err := c.SetString(key, value); err != nil {
		t.Fatalf("SetString(%q, %q) failed: %v", key, value, err)
	}
}

func mustSetFlag(t *testing.T, c *impl.MountContextParams, key string) {
	t.Helper()
	if err := c.SetFlag(key); err != nil {
		t.Fatalf("SetFlag(%q) failed: %v", key, err)
	}
}

func mustCreateContext(t *testing.T, c *impl.MountContextParams) {
	t.Helper()
	if err := c.Create(); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
}

func mustAttachContext(t *testing.T, c *impl.MountContextParams, target string) {
	t.Helper()
	if err := c.Attach(target); err != nil {
		t.Fatalf("Attach(%q) failed: %v", target, err)
	}
}

func paramOf(params []impl.Param, key string) (impl.Param, bool) {
	for _, p := range params {
		if p.Key == key {
			return p, true
		}
	}
	return impl.Param{}, false
}

func TestOpenMovesContextToOpenedStage(t *testing.T) {
	c := newMountContext(t)
	if stage, ok := c.State(); ok || stage != "" {
		t.Fatalf("State before Open = %q/%v, want no stage", stage, ok)
	}

	mustOpenContext(t, c, "overlay", "squashfs")
	stage, ok := c.State()
	if !ok || stage != impl.StateOpened {
		t.Fatalf("State after Open = %q/%v, want %q", stage, ok, impl.StateOpened)
	}
	if params := c.Params(); len(params) != 0 {
		t.Fatalf("Params after Open = %+v, want none", params)
	}
	if _, ok := c.Result(); ok {
		t.Fatal("Result after Open reports a mount result")
	}
	stats := c.Stats()
	if stats.Opens != 1 || stats.Creates != 0 || stats.Attaches != 0 || stats.Aborts != 0 {
		t.Fatalf("Stats after Open = %+v, want exactly one open", stats)
	}
}

func TestStageOrderIsIrreversible(t *testing.T) {
	c := newMountContext(t)
	if err := c.SetString(impl.KeyMode, "0755"); !errors.Is(err, impl.ErrBadPhase) {
		t.Fatalf("SetString before Open error = %v, want ErrBadPhase", err)
	}
	if stats := c.Stats(); stats.PhaseRejects != 1 || stats.Rejects != 1 {
		t.Fatalf("Stats after the early SetString = %+v, want one phase rejection", stats)
	}

	mustOpenContext(t, c, "overlay", "squashfs")
	if err := c.Abort(); err != nil {
		t.Fatalf("Abort of an opened context failed: %v", err)
	}
	stage, ok := c.State()
	if !ok || stage != impl.StateReleased {
		t.Fatalf("State after Abort = %q/%v, want %q", stage, ok, impl.StateReleased)
	}

	if err := c.SetString(impl.KeyMode, "0755"); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("SetString after Abort error = %v, want ErrContextNotFound", err)
	}
	if err := c.Create(); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("Create after Abort error = %v, want ErrContextNotFound", err)
	}
	if err := c.Attach("/mnt/data"); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("Attach after Abort error = %v, want ErrContextNotFound", err)
	}
	if err := c.Abort(); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("second Abort error = %v, want ErrContextNotFound", err)
	}
	if err := c.Open("overlay", "squashfs"); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("reopen after Abort error = %v, want ErrContextNotFound", err)
	}
	if params := c.Params(); len(params) != 0 {
		t.Fatalf("Params of a released context = %+v, want none", params)
	}
	if _, ok := c.Result(); ok {
		t.Fatal("Result of a released context reports a mount result")
	}
}

func TestParamsKeepInsertionOrderAndRawValues(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustSetString(t, c, impl.KeySize, " 64K ")
	mustSetString(t, c, impl.KeyMode, " 0755 ")
	mustSetString(t, c, impl.KeyUID, "1000")

	stage, ok := c.State()
	if !ok || stage != impl.StateParams {
		t.Fatalf("State after the first parameter = %q/%v, want %q", stage, ok, impl.StateParams)
	}
	params := c.Params()
	if len(params) != 3 {
		t.Fatalf("Params = %+v, want three entries", params)
	}
	want := []impl.Param{
		{Key: impl.KeySize, Value: " 64K "},
		{Key: impl.KeyMode, Value: " 0755 "},
		{Key: impl.KeyUID, Value: "1000"},
	}
	for i := range want {
		if params[i].Key != want[i].Key || params[i].Value != want[i].Value {
			t.Fatalf("Params[%d] = %+v, want %+v", i, params[i], want[i])
		}
		if params[i].Flag || params[i].Frozen {
			t.Fatalf("Params[%d] = %+v, want an unfrozen string parameter", i, params[i])
		}
	}
}

func TestDuplicateKeysAreRejected(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustSetString(t, c, impl.KeyMode, "0755")
	if err := c.SetString(impl.KeyMode, "0700"); !errors.Is(err, impl.ErrDuplicateParam) {
		t.Fatalf("repeated SetString error = %v, want ErrDuplicateParam", err)
	}
	params := c.Params()
	if len(params) != 1 || params[0].Value != "0755" {
		t.Fatalf("Params after the repeated SetString = %+v, want the original 0755 value", params)
	}

	mustSetFlag(t, c, impl.FlagNoDev)
	if err := c.SetFlag(impl.FlagNoDev); !errors.Is(err, impl.ErrDuplicateParam) {
		t.Fatalf("repeated SetFlag error = %v, want ErrDuplicateParam", err)
	}
	params = c.Params()
	if len(params) != 2 {
		t.Fatalf("Params after the repeated SetFlag = %+v, want two entries", params)
	}
	flag, ok := paramOf(params, impl.FlagNoDev)
	if !ok || !flag.Flag || flag.Value != "" {
		t.Fatalf("stored noexec flag = %+v/%v, want one valueless flag", flag, ok)
	}
	stats := c.Stats()
	if stats.DuplicateParamRejects != 2 || stats.UnknownParamRejects != 0 {
		t.Fatalf("Stats after duplicate rejections = %+v, want two duplicate rejections", stats)
	}
	if stats.Rejects != 2 {
		t.Fatalf("Rejects = %d, want the sum of the rejection kinds", stats.Rejects)
	}
}

func TestCreateFreezesFlagsIntoMountResult(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustSetFlag(t, c, impl.FlagReadOnly)
	mustSetFlag(t, c, impl.FlagNoExec)
	mustSetString(t, c, impl.KeyMode, "0755")
	mustCreateContext(t, c)

	stage, ok := c.State()
	if !ok || stage != impl.StateCreated {
		t.Fatalf("State after Create = %q/%v, want %q", stage, ok, impl.StateCreated)
	}
	result, ok := c.Result()
	if !ok {
		t.Fatal("Result after Create reports no mount result")
	}
	if result.Stage != impl.StateCreated {
		t.Fatalf("result stage = %q, want %q", result.Stage, impl.StateCreated)
	}
	if result.Source != "overlay" || result.FSType != "squashfs" || result.Target != "" {
		t.Fatalf("result identity = %+v, want overlay/squashfs with no target", result)
	}
	if !result.ReadOnly || !result.NoExec || result.NoDev {
		t.Fatalf("result flags = ro:%v nodev:%v noexec:%v, want ro and noexec set", result.ReadOnly, result.NoDev, result.NoExec)
	}
	params := c.Params()
	if len(params) != 3 {
		t.Fatalf("Params after Create = %+v, want the three frozen entries", params)
	}
	for i, p := range params {
		if !p.Frozen {
			t.Fatalf("Params[%d] = %+v, want it frozen by Create", i, p)
		}
	}
	if flag, ok := paramOf(params, impl.FlagReadOnly); !ok || !flag.Flag || !flag.Frozen {
		t.Fatalf("frozen read-only flag = %+v/%v, want a frozen flag entry", flag, ok)
	}
	if len(result.Params) != len(params) {
		t.Fatalf("result params = %+v, want the frozen parameter set", result.Params)
	}
	if stats := c.Stats(); stats.Creates != 1 {
		t.Fatalf("Stats.Creates = %d, want 1", stats.Creates)
	}
}

func TestCreateWithoutFlagsFreezesThemOff(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustCreateContext(t, c)

	result, ok := c.Result()
	if !ok {
		t.Fatal("Result after Create reports no mount result")
	}
	if result.ReadOnly || result.NoDev || result.NoExec {
		t.Fatalf("result flags = ro:%v nodev:%v noexec:%v, want all off", result.ReadOnly, result.NoDev, result.NoExec)
	}
	if params := c.Params(); len(params) != 0 {
		t.Fatalf("Params after Create = %+v, want none", params)
	}
}

func TestReadOnlyWithWritableParamIsRefused(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustSetFlag(t, c, impl.FlagReadOnly)
	mustSetString(t, c, impl.KeyWritable, "1")

	if err := c.Create(); !errors.Is(err, impl.ErrReadOnlyFlag) {
		t.Fatalf("Create with read-only and writable parameters error = %v, want ErrReadOnlyFlag", err)
	}
	stage, ok := c.State()
	if !ok || stage != impl.StateParams {
		t.Fatalf("State after the refused Create = %q/%v, want %q", stage, ok, impl.StateParams)
	}
	if _, ok := c.Result(); ok {
		t.Fatal("a refused Create produced a mount result")
	}
	if stats := c.Stats(); stats.Creates != 0 {
		t.Fatalf("Stats.Creates = %d, want no successful create", stats.Creates)
	}
	if err := c.Create(); !errors.Is(err, impl.ErrReadOnlyFlag) {
		t.Fatalf("second Create error = %v, want ErrReadOnlyFlag again", err)
	}
}

func TestCreateRunsOnlyOnce(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustCreateContext(t, c)
	if err := c.Create(); !errors.Is(err, impl.ErrBadPhase) {
		t.Fatalf("second Create error = %v, want ErrBadPhase", err)
	}
	if stage, ok := c.State(); !ok || stage != impl.StateCreated {
		t.Fatalf("State after the second Create = %q/%v, want %q", stage, ok, impl.StateCreated)
	}
	stats := c.Stats()
	if stats.Creates != 1 || stats.PhaseRejects != 1 || stats.Rejects != 1 {
		t.Fatalf("Stats after the repeated Create = %+v, want one create and one phase rejection", stats)
	}
}

func TestCreateFailureReleasesContext(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "", "ext4")
	if err := c.Create(); !errors.Is(err, impl.ErrCreateFailed) {
		t.Fatalf("Create without a source error = %v, want ErrCreateFailed", err)
	}
	stage, ok := c.State()
	if !ok || stage != impl.StateReleased {
		t.Fatalf("State after the failed Create = %q/%v, want %q", stage, ok, impl.StateReleased)
	}
	if _, ok := c.Result(); ok {
		t.Fatal("a failed Create produced a mount result")
	}
	if params := c.Params(); len(params) != 0 {
		t.Fatalf("Params after the failed Create = %+v, want none", params)
	}
	if err := c.Create(); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("Create after the failed Create error = %v, want ErrContextNotFound", err)
	}
	if err := c.Attach("/mnt/data"); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("Attach after the failed Create error = %v, want ErrContextNotFound", err)
	}
	stats := c.Stats()
	if stats.Creates != 0 || stats.Aborts != 0 || stats.Opens != 1 {
		t.Fatalf("Stats after the failed Create = %+v, want one open and no create or abort", stats)
	}
}

func TestAttachRequiresCreatedStageAndNonEmptyTarget(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustSetString(t, c, impl.KeyMode, "0755")
	if err := c.Attach("/mnt/data"); !errors.Is(err, impl.ErrBadPhase) {
		t.Fatalf("Attach before Create error = %v, want ErrBadPhase", err)
	}
	if stage, ok := c.State(); !ok || stage != impl.StateParams {
		t.Fatalf("State after the early Attach = %q/%v, want %q", stage, ok, impl.StateParams)
	}

	mustCreateContext(t, c)
	if err := c.Attach(""); !errors.Is(err, impl.ErrAttachFailed) {
		t.Fatalf("Attach with an empty target error = %v, want ErrAttachFailed", err)
	}
	stage, ok := c.State()
	if !ok || stage != impl.StateCreated {
		t.Fatalf("State after the empty target = %q/%v, want %q", stage, ok, impl.StateCreated)
	}
	result, ok := c.Result()
	if !ok || result.Target != "" || result.Stage != impl.StateCreated {
		t.Fatalf("result after the empty target = %+v/%v, want an un-attached created result", result, ok)
	}
	if audit := c.Audit(); len(audit) != 0 {
		t.Fatalf("Audit after the empty target = %+v, want none", audit)
	}
	if stats := c.Stats(); stats.Attaches != 0 {
		t.Fatalf("Stats.Attaches = %d, want no successful attach", stats.Attaches)
	}
}

func TestUnauthorizedAttachIsAudited(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustCreateContext(t, c)
	if audit := c.Audit(); len(audit) != 0 {
		t.Fatalf("Audit before any attach = %+v, want none", audit)
	}

	if err := c.Attach("/tmp/escape"); !errors.Is(err, impl.ErrAttachFailed) {
		t.Fatalf("Attach outside the mount root error = %v, want ErrAttachFailed", err)
	}
	if stage, ok := c.State(); !ok || stage != impl.StateCreated {
		t.Fatalf("State after the refused attach = %q/%v, want %q", stage, ok, impl.StateCreated)
	}
	audit := c.Audit()
	if len(audit) != 1 {
		t.Fatalf("Audit after one refused attach = %+v, want one event", audit)
	}
	if audit[0].Seq != 1 || audit[0].Action != "attach" || audit[0].Target != "/tmp/escape" || audit[0].Reason != "permission" {
		t.Fatalf("refused attach event = %+v, want seq 1 attach /tmp/escape permission", audit[0])
	}
	first := audit[0]

	if err := c.Attach("/mnt/../etc"); !errors.Is(err, impl.ErrAttachFailed) {
		t.Fatalf("Attach escaping the mount root error = %v, want ErrAttachFailed", err)
	}
	audit = c.Audit()
	if len(audit) != 2 {
		t.Fatalf("Audit after two refused attaches = %+v, want two events", audit)
	}
	if audit[0] != first {
		t.Fatalf("first audit event changed after a later refusal: %+v", audit[0])
	}
	if audit[1].Seq != 2 || audit[1].Target != "/mnt/../etc" {
		t.Fatalf("second audit event = %+v, want seq 2 for /mnt/../etc", audit[1])
	}
	if stats := c.Stats(); stats.AuditEvents != 2 || stats.Attaches != 0 {
		t.Fatalf("Stats after refused attaches = %+v, want two audit events and no attach", stats)
	}
}

func TestAttachIsIdempotent(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustCreateContext(t, c)
	mustAttachContext(t, c, "/mnt/data")
	if stage, ok := c.State(); !ok || stage != impl.StateAttached {
		t.Fatalf("State after Attach = %q/%v, want %q", stage, ok, impl.StateAttached)
	}

	if err := c.Attach("/mnt/other"); err != nil {
		t.Fatalf("repeated Attach failed: %v", err)
	}
	if stage, ok := c.State(); !ok || stage != impl.StateAttached {
		t.Fatalf("State after the repeated Attach = %q/%v, want %q", stage, ok, impl.StateAttached)
	}
	result, ok := c.Result()
	if !ok || result.Target != "/mnt/data" || result.Stage != impl.StateAttached {
		t.Fatalf("result after the repeated Attach = %+v/%v, want the original /mnt/data target", result, ok)
	}
	if stats := c.Stats(); stats.Attaches != 1 {
		t.Fatalf("Stats.Attaches = %d, want one successful attach", stats.Attaches)
	}
}

func TestAbortReleasesAndAttachedAbortIsPhaseError(t *testing.T) {
	attached := newMountContext(t)
	mustOpenContext(t, attached, "overlay", "squashfs")
	mustCreateContext(t, attached)
	mustAttachContext(t, attached, "/mnt/data")
	if err := attached.Abort(); !errors.Is(err, impl.ErrBadPhase) {
		t.Fatalf("Abort of an attached context error = %v, want ErrBadPhase", err)
	}
	if stage, ok := attached.State(); !ok || stage != impl.StateAttached {
		t.Fatalf("State after the refused Abort = %q/%v, want %q", stage, ok, impl.StateAttached)
	}
	if stats := attached.Stats(); stats.Aborts != 0 || stats.PhaseRejects != 1 {
		t.Fatalf("Stats after the refused Abort = %+v, want no abort and one phase rejection", stats)
	}

	released := newMountContext(t)
	mustOpenContext(t, released, "overlay", "squashfs")
	mustSetString(t, released, impl.KeyMode, "0755")
	mustCreateContext(t, released)
	if err := released.Abort(); err != nil {
		t.Fatalf("Abort of a created context failed: %v", err)
	}
	if stage, ok := released.State(); !ok || stage != impl.StateReleased {
		t.Fatalf("State after Abort = %q/%v, want %q", stage, ok, impl.StateReleased)
	}
	if params := released.Params(); len(params) != 0 {
		t.Fatalf("Params after Abort = %+v, want none", params)
	}
	if _, ok := released.Result(); ok {
		t.Fatal("Result after Abort reports a mount result")
	}
	if stats := released.Stats(); stats.Aborts != 1 {
		t.Fatalf("Stats.Aborts = %d, want 1", stats.Aborts)
	}
	if err := released.Abort(); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("second Abort error = %v, want ErrContextNotFound", err)
	}
}

func TestSnapshotRestoreContinuesToAttach(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustSetFlag(t, c, impl.FlagReadOnly)
	mustSetString(t, c, impl.KeyMode, "0755")
	mustCreateContext(t, c)

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := c.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if stage, ok := c.State(); !ok || stage != impl.StateCreated {
		t.Fatalf("State after the rejected Restore = %q/%v, want %q", stage, ok, impl.StateCreated)
	}

	restored := newMountContext(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stage, ok := restored.State()
	if !ok || stage != impl.StateCreated {
		t.Fatalf("restored State = %q/%v, want %q", stage, ok, impl.StateCreated)
	}
	result, ok := restored.Result()
	if !ok || !result.ReadOnly || result.Source != "overlay" || result.FSType != "squashfs" {
		t.Fatalf("restored result = %+v/%v, want the frozen overlay/squashfs read-only result", result, ok)
	}
	mode, ok := paramOf(restored.Params(), impl.KeyMode)
	if !ok || mode.Value != "0755" || !mode.Frozen {
		t.Fatalf("restored mode parameter = %+v/%v, want the frozen 0755 value", mode, ok)
	}

	mustAttachContext(t, restored, "/mnt/restored")
	stage, ok = restored.State()
	if !ok || stage != impl.StateAttached {
		t.Fatalf("State after the restored Attach = %q/%v, want %q", stage, ok, impl.StateAttached)
	}
	result, ok = restored.Result()
	if !ok || result.Target != "/mnt/restored" || result.Stage != impl.StateAttached || !result.ReadOnly {
		t.Fatalf("restored attached result = %+v/%v, want /mnt/restored with the read-only flag", result, ok)
	}
}

func TestConcurrentReadersSeeWholeContext(t *testing.T) {
	c := newMountContext(t)
	mustOpenContext(t, c, "overlay", "squashfs")
	mustSetFlag(t, c, impl.FlagReadOnly)
	mustSetString(t, c, impl.KeyMode, "0755")
	mustCreateContext(t, c)

	type observation struct {
		ok       bool
		stage    impl.MountState
		target   string
		mode     string
		params   int
		readOnly bool
		frozen   bool
	}

	const readers = 8
	const loops = 200
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				res, ok := c.Result()
				mode := ""
				frozen := true
				for _, p := range res.Params {
					if p.Key == impl.KeyMode {
						mode = p.Value
						frozen = p.Frozen
					}
				}
				out <- observation{
					ok:       ok,
					stage:    res.Stage,
					target:   res.Target,
					mode:     mode,
					params:   len(res.Params),
					readOnly: res.ReadOnly,
					frozen:   frozen,
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustAttachContext(t, c, "/mnt/data")
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		if !obs.ok {
			t.Fatal("Result lost the mount result during attach")
		}
		if !obs.readOnly {
			t.Fatalf("observed result lost the frozen read-only flag: %+v", obs)
		}
		if obs.params != 2 || obs.mode != "0755" || !obs.frozen {
			t.Fatalf("observed result carried a changed parameter set: %+v", obs)
		}
		switch obs.stage {
		case impl.StateCreated:
			if obs.target != "" {
				t.Fatalf("created result carried target %q before attach", obs.target)
			}
		case impl.StateAttached:
			if obs.target != "/mnt/data" {
				t.Fatalf("attached result carried target %q, want /mnt/data", obs.target)
			}
		default:
			t.Fatalf("observed an unexpected result stage %q", obs.stage)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d results, want %d", seen, readers*loops)
	}
	if stage, ok := c.State(); !ok || stage != impl.StateAttached {
		t.Fatalf("final State = %q/%v, want %q", stage, ok, impl.StateAttached)
	}
}
