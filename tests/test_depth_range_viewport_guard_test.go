package task

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-08"
)

func newGuard(t *testing.T, convention impl.DepthConvention) *impl.DepthRangeViewportGuard {
	t.Helper()
	g := impl.NewDepthRangeViewportGuard(convention)
	if g == nil {
		t.Fatal("NewDepthRangeViewportGuard returned nil")
	}
	return g
}

func mustAddViewport(t *testing.T, g *impl.DepthRangeViewportGuard, id string, minDepth, maxDepth float64) {
	t.Helper()
	if err := g.AddViewport(id, minDepth, maxDepth); err != nil {
		t.Fatalf("AddViewport(%q, %v, %v) failed: %v", id, minDepth, maxDepth, err)
	}
}

func checkWindowRange(t *testing.T, g *impl.DepthRangeViewportGuard, id string, wantMin, wantMax float64) {
	t.Helper()
	minDepth, maxDepth, err := g.WindowRange(id)
	if err != nil {
		t.Fatalf("WindowRange(%q) failed: %v", id, err)
	}
	if minDepth != wantMin || maxDepth != wantMax {
		t.Fatalf("WindowRange(%q) = (%v, %v), want (%v, %v)", id, minDepth, maxDepth, wantMin, wantMax)
	}
}

func nearValue(t *testing.T, got, want float64, context string) {
	t.Helper()
	diff := got - want
	if diff < 0 {
		diff = -diff
	}
	if diff > 1e-9 {
		t.Fatalf("%s = %v, want %v", context, got, want)
	}
}

func closeEnough(got, want float64) bool {
	diff := got - want
	if diff < 0 {
		diff = -diff
	}
	return diff <= 1e-9
}

func TestUnknownViewportIsRejected(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	if stats := g.Stats(); stats != (impl.ViewportStats{}) {
		t.Fatalf("Stats of a fresh guard = %+v, want all zero", stats)
	}
	if _, _, err := g.WindowRange("missing"); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("WindowRange on a missing viewport error = %v, want ErrUnknownViewport", err)
	}
	if _, err := g.MapDepth("missing", 0.5); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("MapDepth on a missing viewport error = %v, want ErrUnknownViewport", err)
	}
	if err := g.Validate("missing"); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("Validate on a missing viewport error = %v, want ErrUnknownViewport", err)
	}
	if err := g.ClearDepth("missing"); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("ClearDepth on a missing viewport error = %v, want ErrUnknownViewport", err)
	}
	if err := g.RemoveViewport("missing"); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("RemoveViewport on a missing viewport error = %v, want ErrUnknownViewport", err)
	}
	if _, err := g.Overlaps("missing", "other"); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("Overlaps on a missing viewport error = %v, want ErrUnknownViewport", err)
	}
}

func TestAddViewportRegistersWindowRange(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "main", 0.2, 0.8)
	checkWindowRange(t, g, "main", 0.2, 0.8)
	if err := g.Validate("main"); err != nil {
		t.Fatalf("Validate on a registered range error = %v, want nil", err)
	}
	if stats := g.Stats(); stats != (impl.ViewportStats{Viewports: 1, Ranged: 1}) {
		t.Fatalf("Stats after one registration = %+v, want one ranged viewport", stats)
	}

	got, err := g.MapDepth("main", 0)
	if err != nil {
		t.Fatalf("MapDepth(main, 0) failed: %v", err)
	}
	if got != 0.2 {
		t.Fatalf("MapDepth(main, 0) = %v, want the minimum 0.2", got)
	}
	got, err = g.MapDepth("main", 1)
	if err != nil {
		t.Fatalf("MapDepth(main, 1) failed: %v", err)
	}
	if got != 0.8 {
		t.Fatalf("MapDepth(main, 1) = %v, want the maximum 0.8", got)
	}
	got, err = g.MapDepth("main", 0.5)
	if err != nil {
		t.Fatalf("MapDepth(main, 0.5) failed: %v", err)
	}
	nearValue(t, got, 0.5, "MapDepth(main, 0.5)")
}

func TestDuplicateViewportKeepsFirstRange(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "main", 0.1, 0.3)
	if err := g.AddViewport("main", 0.4, 0.6); !errors.Is(err, impl.ErrDuplicateViewport) {
		t.Fatalf("second AddViewport for the same identifier error = %v, want ErrDuplicateViewport", err)
	}
	checkWindowRange(t, g, "main", 0.1, 0.3)
	if stats := g.Stats(); stats != (impl.ViewportStats{Viewports: 1, Ranged: 1}) {
		t.Fatalf("Stats after a duplicate registration = %+v, want the original single viewport", stats)
	}
}

func TestInvertedRangeIsRejected(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	if err := g.AddViewport("inverted", 0.9, 0.1); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("AddViewport(0.9, 0.1) error = %v, want ErrInvalidRange", err)
	}
	if err := g.AddViewport("slightly-inverted", 0.6, 0.2); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("AddViewport(0.6, 0.2) error = %v, want ErrInvalidRange", err)
	}
	if stats := g.Stats(); stats != (impl.ViewportStats{}) {
		t.Fatalf("Stats after rejected ranges = %+v, want no registered viewport", stats)
	}
	if _, _, err := g.WindowRange("inverted"); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("WindowRange of a rejected viewport error = %v, want ErrUnknownViewport", err)
	}

	mustAddViewport(t, g, "kept", 0.0, 0.2)
	if err := g.UpdateViewport("kept", 0.5, 0.4); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("UpdateViewport(0.5, 0.4) error = %v, want ErrInvalidRange", err)
	}
	checkWindowRange(t, g, "kept", 0.0, 0.2)
}

func TestRangeEndpointsOutsideDomainRejected(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	cases := []struct {
		id       string
		minDepth float64
		maxDepth float64
	}{
		{"below", -0.1, 0.5},
		{"above", 0.2, 1.4},
		{"both-high", 1.2, 1.3},
	}
	for _, c := range cases {
		if err := g.AddViewport(c.id, c.minDepth, c.maxDepth); !errors.Is(err, impl.ErrRangeOutOfDomain) {
			t.Fatalf("AddViewport(%q, %v, %v) error = %v, want ErrRangeOutOfDomain", c.id, c.minDepth, c.maxDepth, err)
		}
	}
	if stats := g.Stats(); stats != (impl.ViewportStats{}) {
		t.Fatalf("Stats after domain rejections = %+v, want no registered viewport", stats)
	}

	edge := newGuard(t, impl.DepthStandard)
	if err := edge.AddViewport("full", 0.0, 1.0); err != nil {
		t.Fatalf("AddViewport(0.0, 1.0) error = %v, want the full domain accepted", err)
	}

	mustAddViewport(t, g, "kept", 0.0, 0.3)
	if err := g.UpdateViewport("kept", 0.4, 1.2); !errors.Is(err, impl.ErrRangeOutOfDomain) {
		t.Fatalf("UpdateViewport(0.4, 1.2) error = %v, want ErrRangeOutOfDomain", err)
	}
	checkWindowRange(t, g, "kept", 0.0, 0.3)
}

func TestStandardConventionMapsNearToMinimum(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "cam", 0.2, 0.8)
	cases := []struct {
		clip float64
		want float64
	}{
		{0, 0.2},
		{0.25, 0.35},
		{0.5, 0.5},
		{0.75, 0.65},
		{1, 0.8},
	}
	for _, c := range cases {
		got, err := g.MapDepth("cam", c.clip)
		if err != nil {
			t.Fatalf("MapDepth(cam, %v) failed: %v", c.clip, err)
		}
		nearValue(t, got, c.want, fmt.Sprintf("MapDepth(cam, %v)", c.clip))
	}
}

func TestReverseConventionFlipsMappingDirection(t *testing.T) {
	g := newGuard(t, impl.DepthReverse)
	if err := g.AddViewport("far-window", 0.9, 1.0); err != nil {
		t.Fatalf("AddViewport(0.9, 1.0) under the reverse convention error = %v, want it accepted", err)
	}
	mustAddViewport(t, g, "near-window", 0.0, 0.2)
	checkWindowRange(t, g, "far-window", 0.9, 1.0)

	got, err := g.MapDepth("far-window", 0)
	if err != nil {
		t.Fatalf("MapDepth(far-window, 0) failed: %v", err)
	}
	if got != 1.0 {
		t.Fatalf("MapDepth(far-window, 0) = %v, want the maximum 1.0 for the near plane", got)
	}
	got, err = g.MapDepth("far-window", 1)
	if err != nil {
		t.Fatalf("MapDepth(far-window, 1) failed: %v", err)
	}
	if got != 0.9 {
		t.Fatalf("MapDepth(far-window, 1) = %v, want the minimum 0.9 for the far plane", got)
	}
	got, err = g.MapDepth("far-window", 0.5)
	if err != nil {
		t.Fatalf("MapDepth(far-window, 0.5) failed: %v", err)
	}
	nearValue(t, got, 0.95, "MapDepth(far-window, 0.5)")

	got, err = g.MapDepth("near-window", 0)
	if err != nil {
		t.Fatalf("MapDepth(near-window, 0) failed: %v", err)
	}
	if got != 0.2 {
		t.Fatalf("MapDepth(near-window, 0) = %v, want the maximum 0.2", got)
	}
	got, err = g.MapDepth("near-window", 1)
	if err != nil {
		t.Fatalf("MapDepth(near-window, 1) failed: %v", err)
	}
	if got != 0.0 {
		t.Fatalf("MapDepth(near-window, 1) = %v, want the minimum 0.0", got)
	}

	previous, err := g.MapDepth("far-window", 0)
	if err != nil {
		t.Fatalf("MapDepth(far-window, 0) failed: %v", err)
	}
	for _, clip := range []float64{0.25, 0.5, 0.75, 1} {
		current, err := g.MapDepth("far-window", clip)
		if err != nil {
			t.Fatalf("MapDepth(far-window, %v) failed: %v", clip, err)
		}
		if current >= previous {
			t.Fatalf("MapDepth(far-window, %v) = %v is not below the previous depth %v; the reverse convention must decrease as clip depth grows", clip, current, previous)
		}
		previous = current
	}
}

func TestClipDepthOutsideConventionRejected(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "cam", 0.2, 0.8)
	for _, clip := range []float64{-0.0001, 1.0001, -1, 2} {
		if _, err := g.MapDepth("cam", clip); !errors.Is(err, impl.ErrDepthOutOfDomain) {
			t.Fatalf("MapDepth(cam, %v) error = %v, want ErrDepthOutOfDomain", clip, err)
		}
	}
	got, err := g.MapDepth("cam", 1.0)
	if err != nil {
		t.Fatalf("MapDepth(cam, 1.0) failed: %v", err)
	}
	if got != 0.8 {
		t.Fatalf("MapDepth(cam, 1.0) = %v, want the maximum 0.8", got)
	}
	got, err = g.MapDepth("cam", 0.0)
	if err != nil {
		t.Fatalf("MapDepth(cam, 0.0) failed: %v", err)
	}
	if got != 0.2 {
		t.Fatalf("MapDepth(cam, 0.0) = %v, want the minimum 0.2", got)
	}
}

func TestOverlappingWriteRangesRejected(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "left", 0.0, 0.4)
	if err := g.AddViewport("right", 0.3, 0.8); !errors.Is(err, impl.ErrViewportOverlap) {
		t.Fatalf("AddViewport(0.3, 0.8) over the held interval error = %v, want ErrViewportOverlap", err)
	}
	if _, _, err := g.WindowRange("right"); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("WindowRange of the refused viewport error = %v, want ErrUnknownViewport", err)
	}
	checkWindowRange(t, g, "left", 0.0, 0.4)
	if stats := g.Stats(); stats != (impl.ViewportStats{Viewports: 1, Ranged: 1}) {
		t.Fatalf("Stats after a refused registration = %+v, want the original single viewport", stats)
	}

	mustAddViewport(t, g, "right", 0.5, 0.9)
	overlap, err := g.Overlaps("left", "right")
	if err != nil {
		t.Fatalf("Overlaps(left, right) failed: %v", err)
	}
	if overlap {
		t.Fatal("Overlaps(left, right) = true for the disjoint intervals 0.0-0.4 and 0.5-0.9")
	}
	if err := g.AddViewport("middle", 0.2, 0.3); !errors.Is(err, impl.ErrViewportOverlap) {
		t.Fatalf("AddViewport(0.2, 0.3) inside the left interval error = %v, want ErrViewportOverlap", err)
	}
}

func TestUpdateViewportKeepsOldRangeOnFailure(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "left", 0.0, 0.3)
	mustAddViewport(t, g, "right", 0.5, 0.9)

	if err := g.UpdateViewport("left", 0.85, 1.0); !errors.Is(err, impl.ErrViewportOverlap) {
		t.Fatalf("UpdateViewport(0.85, 1.0) over the right interval error = %v, want ErrViewportOverlap", err)
	}
	checkWindowRange(t, g, "left", 0.0, 0.3)

	if err := g.UpdateViewport("left", 0.1, 0.2); err != nil {
		t.Fatalf("UpdateViewport(0.1, 0.2) failed: %v", err)
	}
	checkWindowRange(t, g, "left", 0.1, 0.2)

	if err := g.UpdateViewport("left", 0.6, 0.7); !errors.Is(err, impl.ErrViewportOverlap) {
		t.Fatalf("UpdateViewport(0.6, 0.7) over the right interval error = %v, want ErrViewportOverlap", err)
	}
	checkWindowRange(t, g, "left", 0.1, 0.2)

	if err := g.UpdateViewport("missing", 0.0, 0.1); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("UpdateViewport on a missing viewport error = %v, want ErrUnknownViewport", err)
	}
	if err := g.UpdateViewport("left", 0.3, 0.2); !errors.Is(err, impl.ErrInvalidRange) {
		t.Fatalf("UpdateViewport(0.3, 0.2) error = %v, want ErrInvalidRange", err)
	}
	checkWindowRange(t, g, "left", 0.1, 0.2)
}

func TestRemoveViewportFreesRange(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "first", 0.0, 0.4)
	mustAddViewport(t, g, "second", 0.6, 0.9)
	if err := g.RemoveViewport("first"); err != nil {
		t.Fatalf("RemoveViewport(first) failed: %v", err)
	}
	if stats := g.Stats(); stats != (impl.ViewportStats{Viewports: 1, Ranged: 1}) {
		t.Fatalf("Stats after RemoveViewport = %+v, want the single remaining viewport", stats)
	}
	mustAddViewport(t, g, "third", 0.1, 0.3)
	checkWindowRange(t, g, "third", 0.1, 0.3)
	if err := g.RemoveViewport("first"); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("second RemoveViewport(first) error = %v, want ErrUnknownViewport", err)
	}
}

func TestClearDepthReleasesRangeIdempotently(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "left", 0.0, 0.4)
	mustAddViewport(t, g, "right", 0.6, 0.9)

	if err := g.ClearDepth("left"); err != nil {
		t.Fatalf("ClearDepth(left) failed: %v", err)
	}
	want := impl.ViewportStats{Viewports: 2, Ranged: 1, Cleared: 1}
	if stats := g.Stats(); stats != want {
		t.Fatalf("Stats after clearing one range = %+v, want %+v", stats, want)
	}

	if err := g.ClearDepth("left"); err != nil {
		t.Fatalf("repeated ClearDepth(left) error = %v, want it accepted without changing the counters", err)
	}
	if stats := g.Stats(); stats != want {
		t.Fatalf("Stats after a repeated clear = %+v, want the counters unchanged at %+v", stats, want)
	}

	mustAddViewport(t, g, "middle", 0.1, 0.3)
	checkWindowRange(t, g, "middle", 0.1, 0.3)
	if stats := g.Stats(); stats != (impl.ViewportStats{Viewports: 3, Ranged: 2, Cleared: 1}) {
		t.Fatalf("Stats after reusing the released interval = %+v, want three viewports with two ranged", stats)
	}

	overlap, err := g.Overlaps("left", "right")
	if err != nil {
		t.Fatalf("Overlaps(left, right) failed: %v", err)
	}
	if overlap {
		t.Fatal("Overlaps(left, right) = true after the left range was cleared")
	}
}

func TestSnapshotRestoreKeepsConventionAndMapping(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "near", 0.2, 0.4)
	mustAddViewport(t, g, "far", 0.6, 0.8)

	clips := []float64{0, 0.1, 0.25, 0.5, 0.75, 1}
	type sample struct {
		viewport string
		clip     float64
		window   float64
	}
	var before []sample
	for _, id := range []string{"near", "far"} {
		for _, clip := range clips {
			window, err := g.MapDepth(id, clip)
			if err != nil {
				t.Fatalf("MapDepth(%q, %v) failed: %v", id, clip, err)
			}
			before = append(before, sample{viewport: id, clip: clip, window: window})
		}
	}

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newGuard(t, impl.DepthReverse)
	mustAddViewport(t, restored, "stale", 0.0, 0.1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, _, err := restored.WindowRange("stale"); !errors.Is(err, impl.ErrUnknownViewport) {
		t.Fatalf("WindowRange of the pre-restore viewport error = %v, want ErrUnknownViewport", err)
	}
	checkWindowRange(t, restored, "near", 0.2, 0.4)
	checkWindowRange(t, restored, "far", 0.6, 0.8)
	if stats := restored.Stats(); stats != (impl.ViewportStats{Viewports: 2, Ranged: 2}) {
		t.Fatalf("Stats after Restore = %+v, want two ranged viewports", stats)
	}
	for _, s := range before {
		window, err := restored.MapDepth(s.viewport, s.clip)
		if err != nil {
			t.Fatalf("MapDepth(%q, %v) after Restore failed: %v", s.viewport, s.clip, err)
		}
		if window != s.window {
			t.Fatalf("MapDepth(%q, %v) after Restore = %v, want the pre-snapshot value %v", s.viewport, s.clip, window, s.window)
		}
	}
}

func TestRestoreRejectsCorruptSnapshotWithoutChangingState(t *testing.T) {
	g := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, g, "cam", 0.2, 0.4)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	corrupt := [][]byte{
		[]byte("{not-json"),
		{},
		data[:len(data)/2],
	}
	for index, payload := range corrupt {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore of corrupt payload %d error = %v, want ErrInvalidSnapshot", index, err)
		}
	}
	checkWindowRange(t, g, "cam", 0.2, 0.4)
	if stats := g.Stats(); stats != (impl.ViewportStats{Viewports: 1, Ranged: 1}) {
		t.Fatalf("Stats after rejected restores = %+v, want the original single viewport", stats)
	}
	window, err := g.MapDepth("cam", 0.5)
	if err != nil {
		t.Fatalf("MapDepth(cam, 0.5) after rejected restores failed: %v", err)
	}
	nearValue(t, window, 0.3, "MapDepth(cam, 0.5) after rejected restores")
}

func TestConcurrentAdmissionAndMappingSeeWholeState(t *testing.T) {
	admission := newGuard(t, impl.DepthStandard)
	const contenders = 8
	start := make(chan struct{})
	results := make(chan error, contenders)
	var adderGroup sync.WaitGroup
	for i := 0; i < contenders; i++ {
		id := fmt.Sprintf("view-%d", i)
		adderGroup.Add(1)
		go func(id string) {
			defer adderGroup.Done()
			<-start
			results <- admission.AddViewport(id, 0.2, 0.6)
		}(id)
	}
	close(start)
	adderGroup.Wait()
	close(results)

	admitted, refused := 0, 0
	for err := range results {
		switch {
		case err == nil:
			admitted++
		case errors.Is(err, impl.ErrViewportOverlap):
			refused++
		default:
			t.Fatalf("concurrent AddViewport error = %v, want nil or ErrViewportOverlap", err)
		}
	}
	if admitted != 1 || refused != contenders-1 {
		t.Fatalf("concurrent admission = %d admitted and %d refused, want 1 and %d", admitted, refused, contenders-1)
	}
	if stats := admission.Stats(); stats != (impl.ViewportStats{Viewports: 1, Ranged: 1}) {
		t.Fatalf("Stats after concurrent admission = %+v, want exactly one viewport", stats)
	}

	mapping := newGuard(t, impl.DepthStandard)
	mustAddViewport(t, mapping, "depth", 0.2, 0.4)
	const readers = 4
	const loops = 150
	start = make(chan struct{})
	problems := make(chan error, readers*loops+1)
	var runGroup sync.WaitGroup
	runGroup.Add(1)
	go func() {
		defer runGroup.Done()
		<-start
		for i := 0; i < 300; i++ {
			low, high := 0.6, 0.8
			if i%2 == 1 {
				low, high = 0.2, 0.4
			}
			if err := mapping.UpdateViewport("depth", low, high); err != nil {
				problems <- fmt.Errorf("UpdateViewport(%v, %v) during reads: %w", low, high, err)
				return
			}
		}
	}()
	for i := 0; i < readers; i++ {
		runGroup.Add(1)
		go func() {
			defer runGroup.Done()
			<-start
			for j := 0; j < loops; j++ {
				window, err := mapping.MapDepth("depth", 0.5)
				if err != nil {
					problems <- fmt.Errorf("MapDepth during updates: %w", err)
					return
				}
				if !closeEnough(window, 0.3) && !closeEnough(window, 0.7) {
					problems <- fmt.Errorf("MapDepth during updates = %v, want 0.3 or 0.7 from a whole interval", window)
					return
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	runGroup.Wait()
	close(problems)
	for err := range problems {
		t.Fatal(err)
	}
}
