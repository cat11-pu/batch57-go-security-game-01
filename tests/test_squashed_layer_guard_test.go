package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-14"
)

func newGuard(t *testing.T, cfg impl.GuardConfig) *impl.SquashedLayerGuard {
	t.Helper()
	g := impl.NewSquashedLayerGuard(cfg)
	if g == nil {
		t.Fatal("NewSquashedLayerGuard returned nil")
	}
	return g
}

func mustImage(t *testing.T, g *impl.SquashedLayerGuard, id string, squashed bool) {
	t.Helper()
	if err := g.AddImage(id, squashed); err != nil {
		t.Fatalf("AddImage(%q, %v) failed: %v", id, squashed, err)
	}
}

func mustPackage(t *testing.T, g *impl.SquashedLayerGuard, imageID, name, version string) {
	t.Helper()
	if err := g.AddPackage(imageID, name, version); err != nil {
		t.Fatalf("AddPackage(%q, %q, %q) failed: %v", imageID, name, version, err)
	}
}

func mustMarks(t *testing.T, g *impl.SquashedLayerGuard, imageID string, marks []int) {
	t.Helper()
	if err := g.AddLayerMark(imageID, marks); err != nil {
		t.Fatalf("AddLayerMark(%q, %v) failed: %v", imageID, marks, err)
	}
}

func layerIn(layer int, marks []int) bool {
	for _, m := range marks {
		if m == layer {
			return true
		}
	}
	return false
}

// TestAddImageIdempotentAndRejectsBlank covers behavior 1: whether an image
// identity is refused when blank and whether a repeated identical registration
// stays a single image.
func TestAddImageIdempotentAndRejectsBlank(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	if err := g.AddImage("", false); err == nil {
		t.Fatal("AddImage accepted a blank image identity")
	}
	if err := g.AddImage("   ", true); err == nil {
		t.Fatal("AddImage accepted a whitespace-only image identity")
	}

	mustImage(t, g, "img-a", false)
	if err := g.AddImage("img-a", false); err != nil {
		t.Fatalf("repeated identical AddImage failed: %v", err)
	}
	stats := g.Stats()
	if stats.Images != 1 || stats.Squashed != 0 {
		t.Fatalf("Stats after two identical registrations = %+v, want one layered image", stats)
	}
}

// TestConflictingSquashFlagKeepsOriginal covers behavior 1: a different squash
// flag on an already registered image conflicts and leaves the first
// registration in force.
func TestConflictingSquashFlagKeepsOriginal(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	mustImage(t, g, "img-a", false)
	mustMarks(t, g, "img-a", []int{1, 3})
	mustPackage(t, g, "img-a", "openssl", "3.0.11")

	if err := g.AddImage("img-a", true); !errors.Is(err, impl.ErrMarkConflict) {
		t.Fatalf("AddImage with a different squash flag error = %v, want ErrMarkConflict", err)
	}

	history, err := g.History("img-a")
	if err != nil {
		t.Fatalf("History after conflicting AddImage failed: %v", err)
	}
	if len(history) != 2 || history[0] != 1 || history[1] != 3 {
		t.Fatalf("History after conflicting AddImage = %v, want [1 3]", history)
	}
	view, err := g.Origin("img-a", "openssl")
	if err != nil {
		t.Fatalf("Origin after conflicting AddImage failed: %v", err)
	}
	if !view.Known || !layerIn(view.Layer, []int{1, 3}) {
		t.Fatalf("Origin after conflicting AddImage = %+v, want a recorded layer", view)
	}
	if stats := g.Stats(); stats.Squashed != 0 {
		t.Fatalf("Stats after conflicting AddImage = %+v, want no squashed image", stats)
	}
}

// TestAddPackageRequiresImageAndIsIdempotent covers behavior 3: packages are
// recorded per image, a repeated name and version is idempotent, a second
// version is a separate entry and the listing is ordered.
func TestAddPackageRequiresImageAndIsIdempotent(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	if err := g.AddPackage("img-ghost", "curl", "8.4.0"); !errors.Is(err, impl.ErrImageNotFound) {
		t.Fatalf("AddPackage on an unknown image error = %v, want ErrImageNotFound", err)
	}

	mustImage(t, g, "img-a", false)
	mustPackage(t, g, "img-a", "curl", "8.4.0")
	if err := g.AddPackage("img-a", "curl", "8.4.0"); err != nil {
		t.Fatalf("repeated identical AddPackage failed: %v", err)
	}
	mustPackage(t, g, "img-a", "curl", "8.5.0")
	mustPackage(t, g, "img-a", "zlib", "1.3.1")

	pkgs, err := g.Packages("img-a")
	if err != nil {
		t.Fatalf("Packages failed: %v", err)
	}
	if len(pkgs) != 3 {
		t.Fatalf("Packages = %+v, want three records", pkgs)
	}
	want := []impl.PackageView{
		{Name: "curl", Version: "8.4.0"},
		{Name: "curl", Version: "8.5.0"},
		{Name: "zlib", Version: "1.3.1"},
	}
	for i := range want {
		if pkgs[i] != want[i] {
			t.Fatalf("Packages[%d] = %+v, want %+v", i, pkgs[i], want[i])
		}
	}
}

// TestSquashedImageKeepsZeroLayers covers behavior 2: a squashed image has no
// layer history and adding packages does not invent layer numbers.
func TestSquashedImageKeepsZeroLayers(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	mustImage(t, g, "img-s", true)

	history, err := g.History("img-s")
	if err != nil {
		t.Fatalf("History on a squashed image failed: %v", err)
	}
	if len(history) != 0 {
		t.Fatalf("History on a squashed image = %v, want no layers", history)
	}
	layers, err := g.ListLayers("img-s")
	if err != nil {
		t.Fatalf("ListLayers on a squashed image failed: %v", err)
	}
	if len(layers) != 0 {
		t.Fatalf("ListLayers on a squashed image = %v, want no layers", layers)
	}

	mustPackage(t, g, "img-s", "openssl", "3.0.11")
	after, err := g.ListLayers("img-s")
	if err != nil {
		t.Fatalf("ListLayers after AddPackage failed: %v", err)
	}
	if len(after) != 0 {
		t.Fatalf("ListLayers after AddPackage = %v, want no layers", after)
	}
	stats := g.Stats()
	if stats.Images != 1 || stats.Squashed != 1 {
		t.Fatalf("Stats = %+v, want one squashed image", stats)
	}
}

// TestLayerMarksRejectedOnSquashedImage covers behavior 2: a squashed image
// refuses every layer mark group and stays at zero layers.
func TestLayerMarksRejectedOnSquashedImage(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	mustImage(t, g, "img-s", true)

	if err := g.AddLayerMark("img-s", []int{1, 2}); !errors.Is(err, impl.ErrMarkConflict) {
		t.Fatalf("AddLayerMark on a squashed image error = %v, want ErrMarkConflict", err)
	}
	mustPackage(t, g, "img-s", "openssl", "3.0.11")
	layers, err := g.ListLayers("img-s")
	if err != nil {
		t.Fatalf("ListLayers failed: %v", err)
	}
	if len(layers) != 0 {
		t.Fatalf("ListLayers = %v, want no layers", layers)
	}
	history, err := g.History("img-s")
	if err != nil {
		t.Fatalf("History failed: %v", err)
	}
	if len(history) != 0 {
		t.Fatalf("History = %v, want no layers", history)
	}
}

// TestLayeredOriginStaysWithinRecordedLayers covers behavior 4: attribution of
// a layered image answers with one of the recorded layer numbers.
func TestLayeredOriginStaysWithinRecordedLayers(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	mustImage(t, g, "img-l", false)
	mustMarks(t, g, "img-l", []int{2, 4, 7})
	mustPackage(t, g, "img-l", "libssl", "3.0.12")
	mustPackage(t, g, "img-l", "libcrypto", "3.0.12")
	mustPackage(t, g, "img-l", "zlib", "1.3.1")

	marks := []int{2, 4, 7}
	for _, name := range []string{"libssl", "libcrypto", "zlib"} {
		view, err := g.Origin("img-l", name)
		if err != nil {
			t.Fatalf("Origin(%q) failed: %v", name, err)
		}
		if view.Image != "img-l" || view.Name != name {
			t.Fatalf("Origin(%q) = %+v, want image img-l and package %q", name, view, name)
		}
		if !view.Known {
			t.Fatalf("Origin(%q) = %+v, want a known attribution", name, view)
		}
		if !layerIn(view.Layer, marks) {
			t.Fatalf("Origin(%q) layer = %d, want one of %v", name, view.Layer, marks)
		}
	}
}

// TestOriginRejectsUnknownImageAndPackage covers behavior 3 and 4: unknown
// images and unknown packages have their own errors.
func TestOriginRejectsUnknownImageAndPackage(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	if _, err := g.Origin("img-ghost", "curl"); !errors.Is(err, impl.ErrImageNotFound) {
		t.Fatalf("Origin on an unknown image error = %v, want ErrImageNotFound", err)
	}

	mustImage(t, g, "img-l", false)
	mustMarks(t, g, "img-l", []int{1, 2})
	mustPackage(t, g, "img-l", "curl", "8.4.0")
	if _, err := g.Origin("img-l", "openssl"); !errors.Is(err, impl.ErrPackageNotFound) {
		t.Fatalf("Origin on an unknown package error = %v, want ErrPackageNotFound", err)
	}
	view, err := g.Origin("img-l", "curl")
	if err != nil {
		t.Fatalf("Origin on a recorded package failed: %v", err)
	}
	if !view.Known || !layerIn(view.Layer, []int{1, 2}) {
		t.Fatalf("Origin on a recorded package = %+v, want a recorded layer", view)
	}
}

// TestSquashedOriginRefusedAndCounted covers behavior 5 and the refusal part
// of behavior 12: a squashed image never answers with a layer number and the
// refusal is counted without being invented as zero.
func TestSquashedOriginRefusedAndCounted(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	mustImage(t, g, "img-s", true)
	mustPackage(t, g, "img-s", "openssl", "3.0.11")
	mustPackage(t, g, "img-s", "curl", "8.4.0")

	view, err := g.Origin("img-s", "openssl")
	if !errors.Is(err, impl.ErrOriginUnavailable) {
		t.Fatalf("Origin on a squashed image error = %v, want ErrOriginUnavailable", err)
	}
	if view.Layer != 0 || view.Known {
		t.Fatalf("Origin on a squashed image = %+v, want no layer number", view)
	}

	stats := g.Stats()
	if stats.OriginRefused != 1 || stats.UnknownOrigins != 2 {
		t.Fatalf("Stats after one refusal = %+v, want one refusal and two unknown packages", stats)
	}
	again := g.Stats()
	if again != stats {
		t.Fatalf("repeated Stats = %+v, first read %+v", again, stats)
	}
}

// TestLayerMarksSingleIncreasingGroup covers behavior 7: marks are accepted as
// one strictly increasing group only.
func TestLayerMarksSingleIncreasingGroup(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	mustImage(t, g, "img-l", false)

	for _, group := range [][]int{{1, 1}, {3, 1}, {0, 2}, {-1, 1}, {}} {
		if err := g.AddLayerMark("img-l", group); err == nil {
			t.Fatalf("AddLayerMark(%v) was accepted, want a rejection", group)
		}
	}
	history, err := g.History("img-l")
	if err != nil {
		t.Fatalf("History after rejected groups failed: %v", err)
	}
	if len(history) != 0 {
		t.Fatalf("History after rejected groups = %v, want no layers", history)
	}

	mustMarks(t, g, "img-l", []int{1, 3, 5})
	if err := g.AddLayerMark("img-l", []int{1, 3}); !errors.Is(err, impl.ErrMarkConflict) {
		t.Fatalf("second different mark group error = %v, want ErrMarkConflict", err)
	}
	if err := g.AddLayerMark("img-l", []int{1, 3, 5}); err != nil {
		t.Fatalf("resubmitting the accepted group failed: %v", err)
	}
	history, err = g.History("img-l")
	if err != nil {
		t.Fatalf("History failed: %v", err)
	}
	if len(history) != 3 || history[0] != 1 || history[1] != 3 || history[2] != 5 {
		t.Fatalf("History = %v, want [1 3 5]", history)
	}
}

// TestMatchOrdersHitsByPackageAndVersion covers the ordering part of behavior
// 12 and case-insensitive matching on a layered image.
func TestMatchOrdersHitsByPackageAndVersion(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	mustImage(t, g, "img-l", false)
	mustMarks(t, g, "img-l", []int{4, 9})
	mustPackage(t, g, "img-l", "zlib", "1.3.1")
	mustPackage(t, g, "img-l", "openssl", "3.0.12")
	mustPackage(t, g, "img-l", "openssl", "1.1.1w")
	mustPackage(t, g, "img-l", "curl", "8.4.0")

	hits, err := g.Match("img-l", "openssl")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("Match = %+v, want two openssl hits", hits)
	}
	if hits[0].Version != "1.1.1w" || hits[1].Version != "3.0.12" {
		t.Fatalf("Match order = %+v, want 1.1.1w then 3.0.12", hits)
	}
	for _, hit := range hits {
		if hit.Name != "openssl" || !hit.Known || !layerIn(hit.Layer, []int{4, 9}) {
			t.Fatalf("hit = %+v, want a known openssl layer", hit)
		}
	}

	upper, err := g.Match("img-l", "OpenSSL")
	if err != nil {
		t.Fatalf("Match with different case failed: %v", err)
	}
	if len(upper) != 2 {
		t.Fatalf("Match with different case = %+v, want two hits", upper)
	}
	if stats := g.Stats(); stats.MatchHits != 4 {
		t.Fatalf("Stats.MatchHits = %d, want 4", stats.MatchHits)
	}
}

// TestEmptyMatchDoesNotDisturbOrigin covers behavior 8: matching nothing does
// not change an attribution verdict.
func TestEmptyMatchDoesNotDisturbOrigin(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	mustImage(t, g, "img-l", false)
	mustMarks(t, g, "img-l", []int{3})
	mustPackage(t, g, "img-l", "curl", "8.4.0")

	hits, err := g.Match("img-l", "openssl")
	if err != nil {
		t.Fatalf("Match failed: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("Match = %+v, want no hits", hits)
	}
	view, err := g.Origin("img-l", "curl")
	if err != nil {
		t.Fatalf("Origin after an empty match failed: %v", err)
	}
	if !view.Known || view.Layer != 3 {
		t.Fatalf("Origin after an empty match = %+v, want layer 3", view)
	}
	if stats := g.Stats(); stats.MatchHits != 0 {
		t.Fatalf("Stats.MatchHits = %d, want 0", stats.MatchHits)
	}
}

// TestInvalidPolicyDenied covers behavior 9: only the two known policies are
// accepted and the policy does not change a working attribution.
func TestInvalidPolicyDenied(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{Policy: impl.PolicyLoose})
	if err := g.SetPolicy(impl.AttributionPolicy(0)); !errors.Is(err, impl.ErrPolicyDenied) {
		t.Fatalf("SetPolicy(0) error = %v, want ErrPolicyDenied", err)
	}
	if err := g.SetPolicy(impl.AttributionPolicy(99)); !errors.Is(err, impl.ErrPolicyDenied) {
		t.Fatalf("SetPolicy(99) error = %v, want ErrPolicyDenied", err)
	}
	if err := g.SetPolicy(impl.PolicyStrict); err != nil {
		t.Fatalf("SetPolicy(strict) failed: %v", err)
	}
	if err := g.SetPolicy(impl.PolicyLoose); err != nil {
		t.Fatalf("SetPolicy(loose) failed: %v", err)
	}

	mustImage(t, g, "img-l", false)
	mustMarks(t, g, "img-l", []int{2})
	mustPackage(t, g, "img-l", "curl", "8.4.0")
	view, err := g.Origin("img-l", "curl")
	if err != nil {
		t.Fatalf("Origin under the loose policy failed: %v", err)
	}
	if !view.Known || view.Layer != 2 {
		t.Fatalf("Origin under the loose policy = %+v, want layer 2", view)
	}
}

// TestValidateReadsStateWithoutChangingIt covers behavior 10: validation of a
// consistent guard passes, repeats with the same verdict and changes no
// counters.
func TestValidateReadsStateWithoutChangingIt(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	mustImage(t, g, "img-l", false)
	mustMarks(t, g, "img-l", []int{1, 2})
	mustPackage(t, g, "img-l", "curl", "8.4.0")
	mustImage(t, g, "img-s", true)
	mustPackage(t, g, "img-s", "openssl", "3.0.11")

	if err := g.Validate(); err != nil {
		t.Fatalf("Validate on a consistent guard failed: %v", err)
	}
	before := g.Stats()
	if err := g.Validate(); err != nil {
		t.Fatalf("repeated Validate failed: %v", err)
	}
	after := g.Stats()
	if before != after {
		t.Fatalf("Stats before %+v and after %+v differ after Validate", before, after)
	}

	view, err := g.Origin("img-l", "curl")
	if err != nil {
		t.Fatalf("Origin after Validate failed: %v", err)
	}
	if !view.Known || !layerIn(view.Layer, []int{1, 2}) {
		t.Fatalf("Origin after Validate = %+v, want a recorded layer", view)
	}
	if stats := g.Stats(); stats.OriginRefused != before.OriginRefused {
		t.Fatalf("OriginRefused changed from %d to %d", before.OriginRefused, stats.OriginRefused)
	}
}

// TestSnapshotRestoreRoundTrip covers behavior 11: snapshot and restore keep
// marks, packages, policy and conclusions, while bad bytes change nothing.
func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{Policy: impl.PolicyLoose})
	mustImage(t, g, "img-l", false)
	mustMarks(t, g, "img-l", []int{2, 5})
	mustPackage(t, g, "img-l", "openssl", "3.0.11")
	mustPackage(t, g, "img-l", "curl", "8.4.0")
	mustImage(t, g, "img-s", true)
	mustPackage(t, g, "img-s", "zlib", "1.3.1")

	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := g.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed bytes error = %v, want ErrInvalidSnapshot", err)
	}
	history, err := g.History("img-l")
	if err != nil {
		t.Fatalf("History after rejected Restore failed: %v", err)
	}
	if len(history) != 2 || history[0] != 2 || history[1] != 5 {
		t.Fatalf("History after rejected Restore = %v, want [2 5]", history)
	}

	restored := newGuard(t, impl.GuardConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restoredHistory, err := restored.History("img-l")
	if err != nil {
		t.Fatalf("restored History failed: %v", err)
	}
	if len(restoredHistory) != 2 || restoredHistory[0] != 2 || restoredHistory[1] != 5 {
		t.Fatalf("restored History = %v, want [2 5]", restoredHistory)
	}
	view, err := restored.Origin("img-l", "openssl")
	if err != nil {
		t.Fatalf("restored Origin failed: %v", err)
	}
	if !view.Known || !layerIn(view.Layer, []int{2, 5}) {
		t.Fatalf("restored Origin = %+v, want a recorded layer", view)
	}
	hits, err := restored.Match("img-l", "openssl")
	if err != nil {
		t.Fatalf("restored Match failed: %v", err)
	}
	if len(hits) != 1 || hits[0].Version != "3.0.11" {
		t.Fatalf("restored Match = %+v, want the openssl 3.0.11 hit", hits)
	}
	if _, err := restored.Origin("img-s", "zlib"); !errors.Is(err, impl.ErrOriginUnavailable) {
		t.Fatalf("restored squashed Origin error = %v, want ErrOriginUnavailable", err)
	}
	layers, err := restored.ListLayers("img-s")
	if err != nil {
		t.Fatalf("restored ListLayers failed: %v", err)
	}
	if len(layers) != 0 {
		t.Fatalf("restored squashed layers = %v, want none", layers)
	}
}

// TestConcurrentRegistrationsAreAtomic covers behavior 12: concurrent
// registration and package writes across images stay complete and atomic.
func TestConcurrentRegistrationsAreAtomic(t *testing.T) {
	g := newGuard(t, impl.GuardConfig{})
	const imageCount = 6
	const perImage = 10

	for i := 0; i < imageCount; i++ {
		mustImage(t, g, fmt.Sprintf("img-%02d", i), false)
	}

	errCh := make(chan error, imageCount*perImage*2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < imageCount; i++ {
		for j := 0; j < perImage; j++ {
			wg.Add(1)
			go func(i, j int) {
				defer wg.Done()
				<-start
				imageID := fmt.Sprintf("img-%02d", i)
				if err := g.AddPackage(imageID, fmt.Sprintf("pkg-%02d", j), "1.0.0"); err != nil {
					errCh <- fmt.Errorf("AddPackage(%s, pkg-%02d): %w", imageID, j, err)
				}
				if err := g.AddImage(imageID, false); err != nil {
					errCh <- fmt.Errorf("AddImage(%s): %w", imageID, err)
				}
			}(i, j)
		}
	}
	close(start)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent write failed: %v", err)
	}

	for i := 0; i < imageCount; i++ {
		imageID := fmt.Sprintf("img-%02d", i)
		pkgs, err := g.Packages(imageID)
		if err != nil {
			t.Fatalf("Packages(%s) failed: %v", imageID, err)
		}
		if len(pkgs) != perImage {
			t.Fatalf("Packages(%s) = %d entries, want %d", imageID, len(pkgs), perImage)
		}
	}
	if stats := g.Stats(); stats.Images != imageCount {
		t.Fatalf("Stats.Images = %d, want %d", stats.Images, imageCount)
	}
}
