package task

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-16"
)

func newNegotiator(t *testing.T) *impl.RenderTargetFormatNegotiator {
	t.Helper()
	n := impl.NewRenderTargetFormatNegotiator()
	if n == nil {
		t.Fatal("NewRenderTargetFormatNegotiator returned nil")
	}
	return n
}

func mustRegister(t *testing.T, n *impl.RenderTargetFormatNegotiator, name string, channels, bits int, colorSpace string, usages ...string) {
	t.Helper()
	if err := n.RegisterFormat(name, channels, bits, colorSpace, usages...); err != nil {
		t.Fatalf("RegisterFormat(%q, %d, %d, %q, %v) failed: %v", name, channels, bits, colorSpace, usages, err)
	}
}

func usageSet(usages []string) map[string]bool {
	set := make(map[string]bool, len(usages))
	for _, usage := range usages {
		set[usage] = true
	}
	return set
}

func requireUsages(t *testing.T, label string, got, want []string) {
	t.Helper()
	gotSet := usageSet(got)
	wantSet := usageSet(want)
	if len(gotSet) != len(wantSet) {
		t.Fatalf("%s usages = %v, want %v", label, got, want)
	}
	for usage := range wantSet {
		if !gotSet[usage] {
			t.Fatalf("%s usages = %v, want %v", label, got, want)
		}
	}
}

func TestRegisterFormatRejectsInvalidShapes(t *testing.T) {
	n := newNegotiator(t)
	if err := n.RegisterFormat("bad-channels", 0, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("RegisterFormat with zero channels error = %v, want ErrInvalidRequest", err)
	}
	if err := n.RegisterFormat("bad-bits", 4, 0, impl.ColorSpaceSRGB, impl.UsageColorAttachment); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("RegisterFormat with zero bits error = %v, want ErrInvalidRequest", err)
	}
	if err := n.RegisterFormat("no-usage", 4, 8, impl.ColorSpaceSRGB); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("RegisterFormat without any usage error = %v, want ErrInvalidRequest", err)
	}
	if err := n.RegisterFormat("bad-usage", 4, 8, impl.ColorSpaceSRGB, "blend-mode"); !errors.Is(err, impl.ErrUsageUnsupported) {
		t.Fatalf("RegisterFormat with an unknown usage error = %v, want ErrUsageUnsupported", err)
	}
	for _, name := range []string{"bad-channels", "bad-bits", "no-usage", "bad-usage"} {
		if _, err := n.Explain(name); !errors.Is(err, impl.ErrUnknownFormat) {
			t.Fatalf("Explain(%q) after a rejected registration error = %v, want ErrUnknownFormat", name, err)
		}
	}
}

func TestDuplicateRegistrationIsIdempotent(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	if err := n.RegisterFormat("rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageSampling, impl.UsageColorAttachment); err != nil {
		t.Fatalf("identical re-registration with reordered usages failed: %v", err)
	}
	if err := n.RegisterFormat("rgba8", 4, 16, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling); !errors.Is(err, impl.ErrFormatConflict) {
		t.Fatalf("re-registration with a different bit width error = %v, want ErrFormatConflict", err)
	}
	if err := n.RegisterFormat("rgba8", 4, 8, impl.ColorSpaceLinear, impl.UsageColorAttachment, impl.UsageSampling); !errors.Is(err, impl.ErrFormatConflict) {
		t.Fatalf("re-registration with a different colour space error = %v, want ErrFormatConflict", err)
	}
	if err := n.RegisterFormat("rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageStorage); !errors.Is(err, impl.ErrFormatConflict) {
		t.Fatalf("re-registration with a different usage set error = %v, want ErrFormatConflict", err)
	}
	view, err := n.Explain("rgba8")
	if err != nil {
		t.Fatalf("Explain(rgba8) failed: %v", err)
	}
	if view.Name != "rgba8" || view.Channels != 4 || view.Bits != 8 || view.ColorSpace != impl.ColorSpaceSRGB {
		t.Fatalf("format after conflicting registrations = %+v, want the original 4-channel 8-bit srgb format", view)
	}
	requireUsages(t, "rgba8", view.Usages, []string{impl.UsageColorAttachment, impl.UsageSampling})
}

func TestNegotiateSelectsFullUsageMatch(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	req := impl.FormatRequest{
		Channels:   4,
		Bits:       8,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	choice, err := n.Negotiate(req)
	if err != nil {
		t.Fatalf("Negotiate failed: %v", err)
	}
	if choice.Format != "rgba8" || choice.Channels != 4 || choice.Bits != 8 || choice.ColorSpace != impl.ColorSpaceSRGB {
		t.Fatalf("choice = %+v, want rgba8 with 4 channels at 8 bits in srgb", choice)
	}
	requireUsages(t, "choice", choice.Usages, []string{impl.UsageColorAttachment, impl.UsageSampling})
}

func TestCandidatesExcludePartialUsageMatch(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8-full", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageStorage)
	mustRegister(t, n, "rgba8-color-only", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment)
	req := impl.FormatRequest{
		Channels:   4,
		Bits:       8,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageStorage},
	}
	cands, err := n.Candidates(req)
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	if len(cands) != 1 || cands[0].Format != "rgba8-full" {
		t.Fatalf("candidates = %+v, want only rgba8-full", cands)
	}
	missing := impl.FormatRequest{
		Channels:   4,
		Bits:       8,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageResolve},
	}
	if _, err := n.Candidates(missing); !errors.Is(err, impl.ErrNoCandidate) {
		t.Fatalf("Candidates without a full usage match error = %v, want ErrNoCandidate", err)
	}
}

func TestNoCandidateListsEachMissingUsage(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	req := impl.FormatRequest{
		Channels:   4,
		Bits:       8,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageStorage, "blend-mode"},
	}
	_, err := n.Negotiate(req)
	if !errors.Is(err, impl.ErrNoCandidate) {
		t.Fatalf("Negotiate without any full match error = %v, want ErrNoCandidate", err)
	}
	for _, usage := range []string{impl.UsageStorage, "blend-mode"} {
		if !strings.Contains(err.Error(), usage) {
			t.Fatalf("no-candidate error %q does not name the missing usage %q", err.Error(), usage)
		}
	}
	if stats := n.Stats(); stats.NoCandidate != 1 {
		t.Fatalf("Stats after one failed negotiation = %+v, want NoCandidate 1", stats)
	}
	if name, err := n.Select(req); !errors.Is(err, impl.ErrNoCandidate) || name != "" {
		t.Fatalf("Select without any full match = %q/%v, want an empty name and ErrNoCandidate", name, err)
	}
}

func TestSelectAgreesWithNegotiatePerRequest(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	mustRegister(t, n, "rgba16", 4, 16, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	req := impl.FormatRequest{
		Channels:   4,
		Bits:       16,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    4,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	name, err := n.Select(req)
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	choice, err := n.Negotiate(req)
	if err != nil {
		t.Fatalf("Negotiate failed: %v", err)
	}
	if choice.Format != name {
		t.Fatalf("Negotiate chose %q while Select returned %q", choice.Format, name)
	}
	again, err := n.Negotiate(req)
	if err != nil {
		t.Fatalf("repeated Negotiate failed: %v", err)
	}
	if again.Format != name {
		t.Fatalf("repeated Negotiate chose %q, want the stable format %q", again.Format, name)
	}
	first, err := n.Candidates(req)
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	second, err := n.Candidates(req)
	if err != nil {
		t.Fatalf("repeated Candidates failed: %v", err)
	}
	if len(first) != len(second) {
		t.Fatalf("Candidates returned %d then %d entries", len(first), len(second))
	}
	for i := range first {
		if first[i].Format != second[i].Format {
			t.Fatalf("Candidates order changed between calls: %v then %v", first, second)
		}
	}
}

func TestFidelityPrefersMatchingBitDepth(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	mustRegister(t, n, "rgba16", 4, 16, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	req := impl.FormatRequest{
		Channels:   4,
		Bits:       16,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	choice, err := n.Negotiate(req)
	if err != nil {
		t.Fatalf("Negotiate failed: %v", err)
	}
	if choice.Format != "rgba16" || choice.Bits != 16 {
		t.Fatalf("choice = %+v, want rgba16", choice)
	}
	cands, err := n.Candidates(req)
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	if len(cands) != 2 || cands[0].Format != "rgba16" || cands[1].Format != "rgba8" {
		t.Fatalf("candidates = %+v, want rgba16 ahead of rgba8", cands)
	}
}

func TestEqualFidelityFallsBackToRegistrationOrder(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "first", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	mustRegister(t, n, "second", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	req := impl.FormatRequest{
		Channels:   4,
		Bits:       8,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	cands, err := n.Candidates(req)
	if err != nil {
		t.Fatalf("Candidates failed: %v", err)
	}
	if len(cands) != 2 || cands[0].Format != "first" || cands[1].Format != "second" {
		t.Fatalf("candidates = %+v, want the registration order first then second", cands)
	}
	name, err := n.Select(req)
	if err != nil || name != "first" {
		t.Fatalf("Select on equal fidelity = %q/%v, want the first registered format", name, err)
	}
	if err := n.RemoveFormat("first"); err != nil {
		t.Fatalf("RemoveFormat(first) failed: %v", err)
	}
	name, err = n.Select(req)
	if err != nil || name != "second" {
		t.Fatalf("Select after removing the first format = %q/%v, want second", name, err)
	}
}

func TestColorSpaceMismatchExcludedFromCandidates(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "linear8", 4, 8, impl.ColorSpaceLinear, impl.UsageColorAttachment, impl.UsageSampling)
	mustRegister(t, n, "srgb8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	srgbReq := impl.FormatRequest{
		Channels:   4,
		Bits:       8,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	cands, err := n.Candidates(srgbReq)
	if err != nil {
		t.Fatalf("Candidates for an srgb request failed: %v", err)
	}
	if len(cands) != 1 || cands[0].Format != "srgb8" {
		t.Fatalf("srgb candidates = %+v, want only srgb8", cands)
	}
	if name, err := n.Select(srgbReq); err != nil || name != "srgb8" {
		t.Fatalf("Select for an srgb request = %q/%v, want srgb8", name, err)
	}
	linearReq := impl.FormatRequest{
		Channels:   4,
		Bits:       8,
		ColorSpace: impl.ColorSpaceLinear,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	linearCands, err := n.Candidates(linearReq)
	if err != nil {
		t.Fatalf("Candidates for a linear request failed: %v", err)
	}
	if len(linearCands) != 1 || linearCands[0].Format != "linear8" {
		t.Fatalf("linear candidates = %+v, want only linear8", linearCands)
	}
}

func TestInvalidRequestsRejected(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment)
	bad := []impl.FormatRequest{
		{Channels: 0, Bits: 8, ColorSpace: impl.ColorSpaceSRGB, Samples: 1, Usages: []string{impl.UsageColorAttachment}},
		{Channels: 4, Bits: -1, ColorSpace: impl.ColorSpaceSRGB, Samples: 1, Usages: []string{impl.UsageColorAttachment}},
		{Channels: 4, Bits: 8, ColorSpace: impl.ColorSpaceSRGB, Samples: 0, Usages: []string{impl.UsageColorAttachment}},
		{Channels: 4, Bits: 8, ColorSpace: impl.ColorSpaceSRGB, Samples: 1},
	}
	for i, req := range bad {
		if _, err := n.Negotiate(req); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("invalid request %d (channels=%d bits=%d samples=%d usages=%v) error = %v, want ErrInvalidRequest", i, req.Channels, req.Bits, req.Samples, req.Usages, err)
		}
	}
	if stats := n.Stats(); stats.InvalidRequests != len(bad) {
		t.Fatalf("Stats after %d invalid requests = %+v, want InvalidRequests %d", len(bad), stats, len(bad))
	}
	good := impl.FormatRequest{Channels: 4, Bits: 8, ColorSpace: impl.ColorSpaceSRGB, Samples: 1, Usages: []string{impl.UsageColorAttachment}}
	if _, err := n.Negotiate(good); err != nil {
		t.Fatalf("valid request failed: %v", err)
	}
	if stats := n.Stats(); stats.Negotiations != 1 {
		t.Fatalf("Stats after one valid negotiation = %+v, want Negotiations 1", stats)
	}
}

func TestExplainReportsFormatView(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	view, err := n.Explain("rgba8")
	if err != nil {
		t.Fatalf("Explain(rgba8) failed: %v", err)
	}
	if view.Name != "rgba8" || view.Channels != 4 || view.Bits != 8 || view.ColorSpace != impl.ColorSpaceSRGB {
		t.Fatalf("view = %+v, want rgba8 with 4 channels at 8 bits in srgb", view)
	}
	requireUsages(t, "rgba8", view.Usages, []string{impl.UsageColorAttachment, impl.UsageSampling})
	if _, err := n.Explain("rgba16"); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("Explain on an unknown format error = %v, want ErrUnknownFormat", err)
	}
}

func TestSupportsReportsRegisteredUsages(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "depth32", 1, 32, impl.ColorSpaceLinear, impl.UsageDepthAttachment, impl.UsageStorage)
	if !n.Supports("depth32", impl.UsageStorage) {
		t.Fatal("Supports(depth32, storage) = false, want true")
	}
	if !n.Supports("depth32", impl.UsageDepthAttachment) {
		t.Fatal("Supports(depth32, depth-attachment) = false, want true")
	}
	if n.Supports("depth32", impl.UsageResolve) {
		t.Fatal("Supports(depth32, resolve) = true, want false for an unregistered usage")
	}
	if n.Supports("missing", impl.UsageStorage) {
		t.Fatal("Supports(missing, storage) = true, want false for an unknown format")
	}
}

func TestRemoveFormatAffectsOnlyLaterNegotiations(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	mustRegister(t, n, "rgba16", 4, 16, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	colorReq := impl.FormatRequest{
		Channels:   4,
		Bits:       16,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	before, err := n.Negotiate(colorReq)
	if err != nil {
		t.Fatalf("Negotiate before removal failed: %v", err)
	}
	storageReq := impl.FormatRequest{
		Channels:   4,
		Bits:       16,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageStorage},
	}
	if _, err := n.Negotiate(storageReq); !errors.Is(err, impl.ErrNoCandidate) {
		t.Fatalf("Negotiate for storage before any storage format error = %v, want ErrNoCandidate", err)
	}
	if err := n.RemoveFormat("rgba8"); err != nil {
		t.Fatalf("RemoveFormat(rgba8) failed: %v", err)
	}
	if err := n.RemoveFormat("rgba8"); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("repeated RemoveFormat error = %v, want ErrUnknownFormat", err)
	}
	mustRegister(t, n, "rgba8", 4, 16, impl.ColorSpaceSRGB, impl.UsageStorage)
	view, err := n.Explain("rgba8")
	if err != nil {
		t.Fatalf("Explain(rgba8) after re-registration failed: %v", err)
	}
	if view.Bits != 16 {
		t.Fatalf("re-registered format bits = %d, want 16", view.Bits)
	}
	requireUsages(t, "re-registered rgba8", view.Usages, []string{impl.UsageStorage})
	if n.Supports("rgba8", impl.UsageColorAttachment) {
		t.Fatal("re-registered rgba8 still reports the old colour attachment usage")
	}
	if err := n.RegisterFormat("rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling); !errors.Is(err, impl.ErrFormatConflict) {
		t.Fatalf("RegisterFormat with the old parameters after re-registration error = %v, want ErrFormatConflict", err)
	}
	storage, err := n.Negotiate(storageReq)
	if err != nil {
		t.Fatalf("Negotiate for storage after re-registration failed: %v", err)
	}
	if storage.Format != "rgba8" {
		t.Fatalf("storage choice = %q, want rgba8", storage.Format)
	}
	after, err := n.Negotiate(colorReq)
	if err != nil {
		t.Fatalf("Negotiate for colour after removal failed: %v", err)
	}
	if after.Format != before.Format {
		t.Fatalf("colour choice changed from %q to %q after removal", before.Format, after.Format)
	}
}

func TestSnapshotRestorePreservesNegotiation(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "rgba8", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	mustRegister(t, n, "rgba16", 4, 16, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	req := impl.FormatRequest{
		Channels:   4,
		Bits:       16,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	choice, err := n.Negotiate(req)
	if err != nil {
		t.Fatalf("Negotiate failed: %v", err)
	}
	statsBefore := n.Stats()
	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := n.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	again, err := n.Negotiate(req)
	if err != nil {
		t.Fatalf("Negotiate after a rejected Restore failed: %v", err)
	}
	if again.Format != choice.Format {
		t.Fatalf("choice after a rejected Restore = %q, want the untouched %q", again.Format, choice.Format)
	}
	restored := newNegotiator(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Stats(); got != statsBefore {
		t.Fatalf("restored stats = %+v, want %+v", got, statsBefore)
	}
	restoredChoice, err := restored.Negotiate(req)
	if err != nil {
		t.Fatalf("Negotiate on the restored table failed: %v", err)
	}
	if restoredChoice.Format != choice.Format || restoredChoice.Bits != choice.Bits {
		t.Fatalf("restored choice = %+v, want %+v", restoredChoice, choice)
	}
	view, err := restored.Explain("rgba8")
	if err != nil {
		t.Fatalf("Explain on the restored table failed: %v", err)
	}
	if view.Bits != 8 || view.ColorSpace != impl.ColorSpaceSRGB {
		t.Fatalf("restored rgba8 = %+v, want 8 bits in srgb", view)
	}
	requireUsages(t, "restored rgba8", view.Usages, []string{impl.UsageColorAttachment, impl.UsageSampling})
	lowReq := impl.FormatRequest{
		Channels:   4,
		Bits:       8,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	if name, err := restored.Negotiate(lowReq); err != nil || name.Format != "rgba8" {
		t.Fatalf("restored registration order choice = %+v/%v, want rgba8", name, err)
	}
}

func TestConcurrentNegotiationSeesWholeTable(t *testing.T) {
	n := newNegotiator(t)
	mustRegister(t, n, "wide", 4, 16, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	mustRegister(t, n, "narrow", 4, 8, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling)
	req := impl.FormatRequest{
		Channels:   4,
		Bits:       8,
		ColorSpace: impl.ColorSpaceSRGB,
		Samples:    1,
		Usages:     []string{impl.UsageColorAttachment, impl.UsageSampling},
	}
	const readers = 8
	const loops = 100
	start := make(chan struct{})
	failures := make(chan string, readers+1)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				choice, err := n.Negotiate(req)
				if err != nil {
					failures <- fmt.Sprintf("concurrent Negotiate failed: %v", err)
					return
				}
				if choice.Format != "narrow" && choice.Format != "wide" {
					failures <- fmt.Sprintf("concurrent Negotiate chose %q", choice.Format)
					return
				}
				if choice.Channels != 4 || choice.ColorSpace != impl.ColorSpaceSRGB {
					failures <- fmt.Sprintf("concurrent choice has incomplete fields: %+v", choice)
					return
				}
				set := usageSet(choice.Usages)
				if !set[impl.UsageColorAttachment] || !set[impl.UsageSampling] {
					failures <- fmt.Sprintf("concurrent choice lost usages: %v", choice.Usages)
					return
				}
				if choice.Format == "narrow" && choice.Bits != 8 {
					failures <- fmt.Sprintf("narrow choice reported %d bits", choice.Bits)
					return
				}
				if choice.Format == "wide" && choice.Bits != 16 {
					failures <- fmt.Sprintf("wide choice reported %d bits", choice.Bits)
					return
				}
				cands, err := n.Candidates(req)
				if err != nil {
					failures <- fmt.Sprintf("concurrent Candidates failed: %v", err)
					return
				}
				if len(cands) < 1 || len(cands) > 2 {
					failures <- fmt.Sprintf("concurrent Candidates returned %d entries", len(cands))
					return
				}
				if cands[0].Format != "narrow" {
					failures <- fmt.Sprintf("concurrent candidate head = %q, want narrow", cands[0].Format)
					return
				}
				if len(cands) == 2 && cands[1].Format != "wide" {
					failures <- fmt.Sprintf("concurrent candidate tail = %q, want wide", cands[1].Format)
					return
				}
				runtime.Gosched()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for k := 0; k < 30; k++ {
			if err := n.RemoveFormat("wide"); err != nil && !errors.Is(err, impl.ErrUnknownFormat) {
				failures <- fmt.Sprintf("concurrent RemoveFormat failed: %v", err)
				return
			}
			if err := n.RegisterFormat("wide", 4, 16, impl.ColorSpaceSRGB, impl.UsageColorAttachment, impl.UsageSampling); err != nil {
				failures <- fmt.Sprintf("concurrent RegisterFormat failed: %v", err)
				return
			}
			runtime.Gosched()
		}
	}()
	close(start)
	wg.Wait()
	close(failures)
	for message := range failures {
		t.Fatal(message)
	}
}
