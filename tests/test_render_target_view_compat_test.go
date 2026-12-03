package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-18"
)

func newCompat(t *testing.T) *impl.RenderTargetViewCompat {
	t.Helper()
	c := impl.NewRenderTargetViewCompat()
	if c == nil {
		t.Fatal("NewRenderTargetViewCompat returned nil")
	}
	return c
}

func mustCreateResource(t *testing.T, c *impl.RenderTargetViewCompat, id, format string, usageMask uint32) {
	t.Helper()
	if err := c.CreateResource(id, format, usageMask); err != nil {
		t.Fatalf("CreateResource(%q, %q, %d) failed: %v", id, format, usageMask, err)
	}
}

func mustCreateView(t *testing.T, c *impl.RenderTargetViewCompat, viewID, resourceID, format string, usage uint32) {
	t.Helper()
	if err := c.CreateView(viewID, resourceID, format, usage); err != nil {
		t.Fatalf("CreateView(%q, %q, %q, %d) failed: %v", viewID, resourceID, format, usage, err)
	}
}

func mustBind(t *testing.T, c *impl.RenderTargetViewCompat, viewID string, slot int) {
	t.Helper()
	if err := c.Bind(viewID, slot); err != nil {
		t.Fatalf("Bind(%q, %d) failed: %v", viewID, slot, err)
	}
}

func TestCreateResourceRegistersResources(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateResource(t, c, "shadow", "d24_unorm_s8", impl.UsageDepth|impl.UsageStencil|impl.UsageSample)

	if got := c.Views("scene"); len(got) != 0 {
		t.Fatalf("Views(scene) = %v, want no views on a fresh resource", got)
	}
	if got := c.ReadOnlyViews("shadow"); len(got) != 0 {
		t.Fatalf("ReadOnlyViews(shadow) = %v, want no views on a fresh resource", got)
	}
	if got := c.Conflicts("scene"); len(got) != 0 {
		t.Fatalf("Conflicts(scene) = %v, want none before any binding", got)
	}
	stats := c.Stats()
	if stats.Resources != 2 || stats.Views != 0 || stats.Bound != 0 {
		t.Fatalf("Stats = %+v, want two resources and no views", stats)
	}
}

func TestUnknownResourceAndViewErrors(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)

	if err := c.CreateView("v1", "ghost", "rgba8_unorm", impl.UsageSample); !errors.Is(err, impl.ErrUnknownResource) {
		t.Fatalf("CreateView on an unknown resource error = %v, want ErrUnknownResource", err)
	}
	if err := c.Bind("ghost-view", 0); !errors.Is(err, impl.ErrUnknownView) {
		t.Fatalf("Bind of an unknown view error = %v, want ErrUnknownView", err)
	}
	if err := c.Unbind("ghost-view"); !errors.Is(err, impl.ErrUnknownView) {
		t.Fatalf("Unbind of an unknown view error = %v, want ErrUnknownView", err)
	}
	if err := c.Validate("ghost-view"); !errors.Is(err, impl.ErrUnknownView) {
		t.Fatalf("Validate of an unknown view error = %v, want ErrUnknownView", err)
	}
	if got := c.Views("scene"); len(got) != 0 {
		t.Fatalf("Views(scene) = %v, want no view after rejected operations", got)
	}
	if stats := c.Stats(); stats.Views != 0 || stats.Bound != 0 {
		t.Fatalf("Stats after rejected operations = %+v, want no views and no bindings", stats)
	}
}

func TestForeignFormatFamilyRejected(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)

	if err := c.CreateView("swapped", "scene", "bgra8_unorm", impl.UsageColor); !errors.Is(err, impl.ErrFormatFamilyMismatch) {
		t.Fatalf("CreateView with a foreign channel order error = %v, want ErrFormatFamilyMismatch", err)
	}
	if err := c.CreateView("wide", "scene", "rgba16_float", impl.UsageColor); !errors.Is(err, impl.ErrFormatFamilyMismatch) {
		t.Fatalf("CreateView with a foreign bit width error = %v, want ErrFormatFamilyMismatch", err)
	}
	if err := c.CreateView("depth", "scene", "d24_unorm_s8", impl.UsageDepth); !errors.Is(err, impl.ErrFormatFamilyMismatch) {
		t.Fatalf("CreateView of a depth format on a colour resource error = %v, want ErrFormatFamilyMismatch", err)
	}
	if got := c.Views("scene"); len(got) != 0 {
		t.Fatalf("Views(scene) = %v, want no view after family rejections", got)
	}
	if stats := c.Stats(); stats.Resources != 1 || stats.Views != 0 {
		t.Fatalf("Stats after family rejections = %+v, want one resource and no views", stats)
	}
}

func TestUsageOutsideMaskRejected(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageSample)

	if err := c.CreateView("writer", "scene", "rgba8_unorm", impl.UsageColor); !errors.Is(err, impl.ErrUsageNotAllowed) {
		t.Fatalf("CreateView with a disallowed colour usage error = %v, want ErrUsageNotAllowed", err)
	}
	if err := c.CreateView("mixed", "scene", "rgba8_unorm", impl.UsageSample|impl.UsageColor); !errors.Is(err, impl.ErrUsageNotAllowed) {
		t.Fatalf("CreateView with one allowed and one disallowed bit error = %v, want ErrUsageNotAllowed", err)
	}
	if err := c.CreateView("unknown-bit", "scene", "rgba8_unorm", impl.UsageSample|1<<20); !errors.Is(err, impl.ErrUsageNotAllowed) {
		t.Fatalf("CreateView with an unknown usage bit error = %v, want ErrUsageNotAllowed", err)
	}
	if err := c.CreateView("empty", "scene", "rgba8_unorm", 0); !errors.Is(err, impl.ErrUsageNotAllowed) {
		t.Fatalf("CreateView without any usage error = %v, want ErrUsageNotAllowed", err)
	}
	if got := c.Views("scene"); len(got) != 0 {
		t.Fatalf("Views(scene) = %v, want no view after usage rejections", got)
	}
}

func TestDepthAspectMustMatch(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "depth", "d32_float", impl.UsageDepth|impl.UsageSample)

	if err := c.CreateView("narrow", "depth", "d16_unorm", impl.UsageDepth); !errors.Is(err, impl.ErrAspectMismatch) {
		t.Fatalf("CreateView with a narrower depth component error = %v, want ErrAspectMismatch", err)
	}
	mustCreateView(t, c, "wide", "depth", "d32_float", impl.UsageDepth)
	if got := c.Views("depth"); !reflect.DeepEqual(got, []string{"wide"}) {
		t.Fatalf("Views(depth) = %v, want only the matching view", got)
	}
}

func TestSecondWriteViewConflicts(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "first", "scene", "rgba8_unorm", impl.UsageColor)
	mustCreateView(t, c, "second", "scene", "rgba8_unorm", impl.UsageColor)

	mustBind(t, c, "first", 0)
	if err := c.Bind("second", 0); !errors.Is(err, impl.ErrWriteConflict) {
		t.Fatalf("Bind of a second write view error = %v, want ErrWriteConflict", err)
	}
	if got := c.Conflicts("scene"); !reflect.DeepEqual(got, []string{"first"}) {
		t.Fatalf("Conflicts(scene) = %v, want the first write view", got)
	}
	if got := c.Views("scene"); !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Fatalf("Views(scene) = %v, want both declared views", got)
	}
	stats := c.Stats()
	if stats.Resources != 1 || stats.Views != 2 || stats.Bound != 1 || stats.Writers != 1 || stats.Conflicts != 1 {
		t.Fatalf("Stats = %+v, want one bound writer and its single conflict entry", stats)
	}
}

func TestReadOnlyViewsCoexist(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "linear", "scene", "rgba8_unorm", impl.UsageSample)
	mustCreateView(t, c, "srgb", "scene", "rgba8_srgb", impl.UsageSample)

	mustBind(t, c, "linear", 0)
	mustBind(t, c, "srgb", 1)

	if got := c.Conflicts("scene"); len(got) != 0 {
		t.Fatalf("Conflicts(scene) = %v, want no conflict between read-only views", got)
	}
	wantViews := []string{"linear", "srgb"}
	if got := c.Views("scene"); !reflect.DeepEqual(got, wantViews) {
		t.Fatalf("Views(scene) = %v, want %v", got, wantViews)
	}
	if got := c.ReadOnlyViews("scene"); !reflect.DeepEqual(got, wantViews) {
		t.Fatalf("ReadOnlyViews(scene) = %v, want %v", got, wantViews)
	}
	stats := c.Stats()
	if stats.Bound != 2 || stats.Writers != 0 || stats.Readers != 2 || stats.Conflicts != 0 {
		t.Fatalf("Stats = %+v, want two bound readers without conflicts", stats)
	}
}

func TestReadWriteOverlapRejectedForSameFormat(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "writer", "scene", "rgba8_unorm", impl.UsageColor)
	mustCreateView(t, c, "reader", "scene", "rgba8_unorm", impl.UsageSample)

	mustBind(t, c, "reader", 0)
	if err := c.Bind("writer", 1); !errors.Is(err, impl.ErrWriteConflict) {
		t.Fatalf("Bind of a writer beside an equal-format reader error = %v, want ErrWriteConflict", err)
	}

	mustCreateResource(t, c, "scene2", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "writer2", "scene2", "rgba8_unorm", impl.UsageColor)
	mustCreateView(t, c, "reader2", "scene2", "rgba8_unorm", impl.UsageSample)
	mustBind(t, c, "writer2", 0)
	if err := c.Bind("reader2", 1); !errors.Is(err, impl.ErrWriteConflict) {
		t.Fatalf("Bind of a reader beside an equal-format writer error = %v, want ErrWriteConflict", err)
	}
	if got := c.Conflicts("scene2"); !reflect.DeepEqual(got, []string{"writer2"}) {
		t.Fatalf("Conflicts(scene2) = %v, want the bound writer", got)
	}
}

func TestUnbindWithoutBindingIsNoop(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "writer", "scene", "rgba8_unorm", impl.UsageColor)

	before := c.Stats()
	if err := c.Unbind("writer"); err != nil {
		t.Fatalf("Unbind of an unbound view failed: %v", err)
	}
	if after := c.Stats(); after != before {
		t.Fatalf("Stats after unbinding an unbound view = %+v, want %+v", after, before)
	}
	if got := c.Views("scene"); !reflect.DeepEqual(got, []string{"writer"}) {
		t.Fatalf("Views(scene) = %v, want the declared view to stay", got)
	}

	mustBind(t, c, "writer", 0)
	if got := c.Conflicts("scene"); !reflect.DeepEqual(got, []string{"writer"}) {
		t.Fatalf("Conflicts(scene) = %v, want the bound writer", got)
	}
	if err := c.Unbind("writer"); err != nil {
		t.Fatalf("Unbind of a bound view failed: %v", err)
	}
	if got := c.Conflicts("scene"); len(got) != 0 {
		t.Fatalf("Conflicts(scene) = %v, want no conflict after unbinding the writer", got)
	}
	if err := c.Bind("writer", 2); err != nil {
		t.Fatalf("Rebinding after Unbind failed: %v", err)
	}
}

func TestUnbindReleasesWriteSlot(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "first", "scene", "rgba8_unorm", impl.UsageColor)
	mustCreateView(t, c, "second", "scene", "rgba8_unorm", impl.UsageColor)

	mustBind(t, c, "first", 0)
	if err := c.Bind("second", 0); !errors.Is(err, impl.ErrWriteConflict) {
		t.Fatalf("Bind of a second write view error = %v, want ErrWriteConflict", err)
	}
	if err := c.Unbind("first"); err != nil {
		t.Fatalf("Unbind of the bound writer failed: %v", err)
	}
	mustBind(t, c, "second", 0)
	if got := c.Conflicts("scene"); !reflect.DeepEqual(got, []string{"second"}) {
		t.Fatalf("Conflicts(scene) = %v, want the newly bound writer", got)
	}
	stats := c.Stats()
	if stats.Writers != 1 || stats.Bound != 1 {
		t.Fatalf("Stats = %+v, want exactly one bound writer", stats)
	}
}

func TestDuplicateBindToSameSlotIsIdempotent(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "writer", "scene", "rgba8_unorm", impl.UsageColor)

	mustBind(t, c, "writer", 3)
	mustBind(t, c, "writer", 3)
	if stats := c.Stats(); stats.Bound != 1 {
		t.Fatalf("Stats.Bound after a repeated bind = %d, want one binding record", stats.Bound)
	}
	mustBind(t, c, "writer", 4)
	stats := c.Stats()
	if stats.Bound != 2 {
		t.Fatalf("Stats.Bound after binding the same view to a second slot = %d, want two records", stats.Bound)
	}
	if stats.Writers != 1 {
		t.Fatalf("Stats.Writers = %d, want the view counted once", stats.Writers)
	}
	if got := c.Conflicts("scene"); !reflect.DeepEqual(got, []string{"writer"}) {
		t.Fatalf("Conflicts(scene) = %v, want the single writer", got)
	}
}

func TestConcurrentWriteBindsAllowSingleWriter(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "left", "scene", "rgba8_unorm", impl.UsageColor)
	mustCreateView(t, c, "right", "scene", "rgba8_unorm", impl.UsageColor)

	ids := []string{"left", "right"}
	errs := make([]error, len(ids))
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(len(ids))
	for i, id := range ids {
		go func(i int, id string) {
			defer wg.Done()
			<-start
			errs[i] = c.Bind(id, 0)
		}(i, id)
	}
	close(start)
	wg.Wait()

	success, conflicts := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrWriteConflict):
			conflicts++
		default:
			t.Fatalf("concurrent Bind error = %v, want nil or ErrWriteConflict", err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("concurrent Binds: %d successes and %d write conflicts, want exactly one of each", success, conflicts)
	}
	stats := c.Stats()
	if stats.Bound != 1 || stats.Writers != 1 {
		t.Fatalf("Stats after concurrent Binds = %+v, want one bound writer", stats)
	}
	if got := c.Conflicts("scene"); len(got) != 1 {
		t.Fatalf("Conflicts(scene) = %v, want the single bound writer", got)
	}
}

func TestSnapshotRestoreKeepsBindings(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "writer", "scene", "rgba8_unorm", impl.UsageColor)
	mustCreateView(t, c, "reader", "scene", "rgba8_unorm", impl.UsageSample)
	mustBind(t, c, "writer", 0)

	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newCompat(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Views("scene"), c.Views("scene"); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored Views(scene) = %v, want %v", got, want)
	}
	if got, want := restored.Conflicts("scene"), []string{"writer"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("restored Conflicts(scene) = %v, want %v", got, want)
	}
	if got, want := restored.Stats(), c.Stats(); got != want {
		t.Fatalf("restored Stats = %+v, want %+v", got, want)
	}

	mustCreateView(t, restored, "extra", "scene", "rgba8_unorm", impl.UsageSample)
	if err := restored.Bind("extra", 1); !errors.Is(err, impl.ErrWriteConflict) {
		t.Fatalf("Bind beside a restored writer error = %v, want ErrWriteConflict", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "writer", "scene", "rgba8_unorm", impl.UsageColor)
	mustBind(t, c, "writer", 0)

	before := c.Stats()
	if err := c.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := c.Restore([]byte("null")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty document error = %v, want ErrInvalidSnapshot", err)
	}
	if after := c.Stats(); after != before {
		t.Fatalf("Stats after rejected Restore = %+v, want %+v", after, before)
	}
	if got := c.Views("scene"); !reflect.DeepEqual(got, []string{"writer"}) {
		t.Fatalf("Views(scene) after rejected Restore = %v, want the declared view to stay", got)
	}
	if got := c.Conflicts("scene"); !reflect.DeepEqual(got, []string{"writer"}) {
		t.Fatalf("Conflicts(scene) after rejected Restore = %v, want the binding to stay", got)
	}
}

func TestValidateReportsViewState(t *testing.T) {
	c := newCompat(t)
	mustCreateResource(t, c, "scene", "rgba8_unorm", impl.UsageColor|impl.UsageSample)
	mustCreateView(t, c, "writer", "scene", "rgba8_unorm", impl.UsageColor)

	if err := c.Validate("writer"); err != nil {
		t.Fatalf("Validate of a compatible view failed: %v", err)
	}
	if err := c.Validate("ghost"); !errors.Is(err, impl.ErrUnknownView) {
		t.Fatalf("Validate of an unknown view error = %v, want ErrUnknownView", err)
	}
}
