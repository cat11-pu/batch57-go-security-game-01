package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-17"
)

func newChain(t *testing.T, budget impl.Budget) *impl.FormatFallbackChain {
	t.Helper()
	c := impl.NewFormatFallbackChain(budget)
	if c == nil {
		t.Fatal("NewFormatFallbackChain returned nil")
	}
	return c
}

func addSpec(t *testing.T, c *impl.FormatFallbackChain, spec impl.FormatSpec) {
	t.Helper()
	if err := c.AddCandidate(spec.Name, spec); err != nil {
		t.Fatalf("AddCandidate(%q) failed: %v", spec.Name, err)
	}
}

func colorSpec(name string, bits, bandwidth int) impl.FormatSpec {
	return impl.FormatSpec{
		Name:      name,
		Bits:      bits,
		Alpha:     true,
		SRGB:      true,
		Bandwidth: bandwidth,
	}
}

func reasonFor(reasons []impl.Reason, format string) (impl.Reason, bool) {
	for _, reason := range reasons {
		if reason.Format == format {
			return reason, true
		}
	}
	return impl.Reason{}, false
}

func TestAddCandidateRejectsBlankAndDuplicateNames(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	if err := c.AddCandidate("", colorSpec("blank", 12, 8)); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("AddCandidate with a blank name error = %v, want ErrUnknownFormat", err)
	}
	if err := c.AddCandidate("wide", colorSpec("wide", 12, 8)); err != nil {
		t.Fatalf("AddCandidate(wide) failed: %v", err)
	}
	if err := c.AddCandidate("wide", colorSpec("wide", 10, 4)); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("duplicate AddCandidate(wide) error = %v, want ErrUnknownFormat", err)
	}
	if got := c.Stats().Candidates; got != 1 {
		t.Fatalf("Stats().Candidates after a rejected duplicate = %d, want 1", got)
	}
	if next, err := c.NextFallback("wide"); !errors.Is(err, impl.ErrNoCandidate) || next != "" {
		t.Fatalf("NextFallback(wide) after a rejected duplicate = %q/%v, want the tail of a one-format chain", next, err)
	}
}

func TestDeviationAndTryFormatRejectUnknownFormat(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("wide", 12, 8))
	if _, err := c.Deviation("ghost"); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("Deviation(ghost) error = %v, want ErrUnknownFormat", err)
	}
	if _, err := c.TryFormat("ghost"); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("TryFormat(ghost) error = %v, want ErrUnknownFormat", err)
	}
	spec, err := c.TryFormat("wide")
	if err != nil {
		t.Fatalf("TryFormat(wide) failed: %v", err)
	}
	if spec.Name != "wide" || spec.Bits != 12 || spec.Bandwidth != 8 {
		t.Fatalf("TryFormat(wide) = %+v, want the registered twelve-bit format", spec)
	}
	dev, err := c.Deviation("wide")
	if err != nil {
		t.Fatalf("Deviation(wide) failed: %v", err)
	}
	if dev != 0 {
		t.Fatalf("Deviation(wide) = %d, want 0 for a chain head above the budget", dev)
	}
}

func TestSetBudgetRejectsNonPositiveChannelBits(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("mid", 10, 4))
	if err := c.SetBudget(impl.Budget{}); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("SetBudget with zero channel bits error = %v, want ErrInvalidBudget", err)
	}
	if err := c.SetBudget(impl.Budget{ChannelBits: -1}); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("SetBudget with negative channel bits error = %v, want ErrInvalidBudget", err)
	}
	choice, err := c.Select(impl.Request{})
	if err != nil {
		t.Fatalf("Select after rejected budgets failed: %v", err)
	}
	if choice.Format != "mid" {
		t.Fatalf("Select after rejected budgets chose %q, want the earlier budget to stay in force", choice.Format)
	}
	invalid := newChain(t, impl.Budget{})
	addSpec(t, invalid, colorSpec("mid", 10, 4))
	if _, err := invalid.Select(impl.Request{}); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("Select on a chain created with an empty budget error = %v, want ErrInvalidBudget", err)
	}
}

func TestSetBudgetDoesNotRewriteEarlierExplanation(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("wide", 16, 8))
	addSpec(t, c, colorSpec("mid", 10, 4))
	choice, err := c.Select(impl.Request{})
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	if choice.Format != "mid" || choice.Deviation != 6 || choice.Bandwidth != 4 {
		t.Fatalf("choice = %+v, want mid with deviation 6 and bandwidth 4", choice)
	}
	before := c.Explain()
	if len(before) != 2 {
		t.Fatalf("Explain after one selection returned %d reasons, want 2", len(before))
	}
	if err := c.SetBudget(impl.Budget{ChannelBits: 16}); err != nil {
		t.Fatalf("SetBudget(16) failed: %v", err)
	}
	after := c.Explain()
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("Explain changed after SetBudget: %v then %v", before, after)
	}
	if choice.Deviation != 6 {
		t.Fatalf("the earlier choice deviation changed to %d after SetBudget", choice.Deviation)
	}
	if stats := c.Stats(); stats.Selected != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats after SetBudget = %+v, want the earlier selection counters untouched", stats)
	}
	if _, err := c.Select(impl.Request{}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Select under the raised budget error = %v, want ErrBudgetExceeded", err)
	}
	if stats := c.Stats(); stats.Selected != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats after the raised-budget rejection = %+v, want Selected 1 and Rejected 1", stats)
	}
}

func TestSelectRejectsCandidateBelowBudget(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("six", 6, 2))
	choice, err := c.Select(impl.Request{})
	if !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Select over a six-bit candidate with an eight-bit budget = %+v/%v, want ErrBudgetExceeded", choice, err)
	}
	if choice.Format != "" || choice.Reason != "" {
		t.Fatalf("a rejected selection returned %+v, want the zero choice", choice)
	}
	if stats := c.Stats(); stats.Rejected != 1 || stats.Selected != 0 {
		t.Fatalf("Stats after one rejected selection = %+v, want Rejected 1", stats)
	}
	reasons := c.Explain()
	reason, ok := reasonFor(reasons, "six")
	if !ok {
		t.Fatalf("Explain after the rejection = %v, want an entry for six", reasons)
	}
	if reason.Code != impl.ReasonOverBudget {
		t.Fatalf("reason code for six = %q, want %q", reason.Code, impl.ReasonOverBudget)
	}
	if reason.Delta <= 0 {
		t.Fatalf("deviation reported for six = %d, want a positive shortfall", reason.Delta)
	}
}

func TestSelectRejectsWhenFallbackCrossesBudget(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("high", 16, 8))
	addSpec(t, c, colorSpec("mid", 12, 6))
	addSpec(t, c, colorSpec("low", 6, 2))
	dev, err := c.Deviation("mid")
	if err != nil {
		t.Fatalf("Deviation(mid) failed: %v", err)
	}
	if dev != 4 {
		t.Fatalf("Deviation(mid) = %d, want the accumulated loss 4 from high to mid", dev)
	}
	if _, err := c.Select(impl.Request{}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Select over a chain that falls to six bits error = %v, want ErrBudgetExceeded", err)
	}
	reasons := c.Explain()
	reason, ok := reasonFor(reasons, "low")
	if !ok {
		t.Fatalf("Explain after the rejection = %v, want an entry for low", reasons)
	}
	if reason.Code != impl.ReasonOverBudget {
		t.Fatalf("reason code for low = %q, want %q", reason.Code, impl.ReasonOverBudget)
	}
	if reason.Delta != 10 {
		t.Fatalf("deviation reported for low = %d, want the accumulated loss 10", reason.Delta)
	}
}

func TestSelectDistinguishesEmptyChainFromExhaustedCandidates(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	if _, err := c.Select(impl.Request{}); !errors.Is(err, impl.ErrEmptyChain) {
		t.Fatalf("Select on an empty chain error = %v, want ErrEmptyChain", err)
	}
	addSpec(t, c, impl.FormatSpec{Name: "linear", Bits: 10, Alpha: true, Bandwidth: 4})
	if _, err := c.Select(impl.Request{NeedsSRGB: true}); !errors.Is(err, impl.ErrNoCandidate) {
		t.Fatalf("Select without any srgb candidate error = %v, want ErrNoCandidate", err)
	} else if errors.Is(err, impl.ErrEmptyChain) {
		t.Fatalf("Select on a non-empty chain reported ErrEmptyChain")
	}
	if stats := c.Stats(); stats.Candidates != 1 {
		t.Fatalf("Stats().Candidates = %d, want 1", stats.Candidates)
	}
}

func TestSelectCountsMissingSRGBInDeviation(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, impl.FormatSpec{Name: "linear10", Bits: 10, Alpha: true, Bandwidth: 4})
	if _, err := c.Select(impl.Request{NeedsSRGB: true}); !errors.Is(err, impl.ErrNoCandidate) {
		t.Fatalf("Select for an srgb request over a linear format error = %v, want ErrNoCandidate", err)
	}
	reasons := c.Explain()
	reason, ok := reasonFor(reasons, "linear10")
	if !ok {
		t.Fatalf("Explain after the srgb rejection = %v, want an entry for linear10", reasons)
	}
	if reason.Code != impl.ReasonSRGBMissing {
		t.Fatalf("reason code for linear10 = %q, want %q", reason.Code, impl.ReasonSRGBMissing)
	}
	if reason.Delta <= 0 {
		t.Fatalf("srgb deviation for linear10 = %d, want a positive per-channel difference", reason.Delta)
	}
	choice, err := c.Select(impl.Request{})
	if err != nil {
		t.Fatalf("Select without the srgb need failed: %v", err)
	}
	if choice.Format != "linear10" {
		t.Fatalf("Select without the srgb need chose %q, want linear10", choice.Format)
	}
}

func TestSelectPrefersSmallerBandwidth(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("wide", 12, 10))
	addSpec(t, c, colorSpec("middle", 11, 6))
	addSpec(t, c, colorSpec("slim", 10, 3))
	choice, err := c.Select(impl.Request{})
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	if choice.Format != "slim" {
		t.Fatalf("Select chose %q, want the smallest bandwidth candidate slim", choice.Format)
	}
	if choice.Bandwidth != 3 || choice.Deviation != 2 {
		t.Fatalf("choice = %+v, want bandwidth 3 and cumulative deviation 2", choice)
	}
}

func TestSelectTieBreaksByRegistrationOrder(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("first", 10, 4))
	addSpec(t, c, colorSpec("second", 10, 4))
	for attempt := 0; attempt < 2; attempt++ {
		choice, err := c.Select(impl.Request{})
		if err != nil {
			t.Fatalf("Select attempt %d failed: %v", attempt, err)
		}
		if choice.Format != "first" || choice.Bandwidth != 4 {
			t.Fatalf("Select attempt %d chose %+v, want the first registered format", attempt, choice)
		}
	}
}

func TestTryFormatKeepsCurrentSelection(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("wide", 12, 8))
	addSpec(t, c, colorSpec("slim", 10, 3))
	choice, err := c.Select(impl.Request{})
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	if choice.Format != "slim" {
		t.Fatalf("Select chose %q, want slim", choice.Format)
	}
	before := c.Explain()
	spec, err := c.TryFormat("wide")
	if err != nil {
		t.Fatalf("TryFormat(wide) failed: %v", err)
	}
	if spec.Name != "wide" {
		t.Fatalf("TryFormat(wide) = %+v, want wide", spec)
	}
	after := c.Explain()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("TryFormat changed Explain: %v then %v", before, after)
	}
	again, err := c.Select(impl.Request{})
	if err != nil {
		t.Fatalf("Select after TryFormat failed: %v", err)
	}
	if again.Format != "slim" {
		t.Fatalf("Select after TryFormat chose %q, want the earlier slim", again.Format)
	}
	if stats := c.Stats(); stats.Selected != 2 {
		t.Fatalf("Stats().Selected after two selections and one TryFormat = %d, want 2", stats.Selected)
	}
	addSpec(t, c, colorSpec("tiny", 6, 1))
	if _, err := c.TryFormat("tiny"); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("TryFormat(tiny) error = %v, want ErrBudgetExceeded", err)
	}
}

func TestNextFallbackWalksRegistrationOrder(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("high", 16, 8))
	addSpec(t, c, colorSpec("mid", 12, 6))
	addSpec(t, c, colorSpec("low", 10, 4))
	next, err := c.NextFallback("high")
	if err != nil || next != "mid" {
		t.Fatalf("NextFallback(high) = %q/%v, want mid", next, err)
	}
	next, err = c.NextFallback("mid")
	if err != nil || next != "low" {
		t.Fatalf("NextFallback(mid) = %q/%v, want low", next, err)
	}
	next, err = c.NextFallback("low")
	if !errors.Is(err, impl.ErrNoCandidate) || next != "" {
		t.Fatalf("NextFallback(low) = %q/%v, want the empty tail with ErrNoCandidate", next, err)
	}
	if _, err := c.NextFallback("ghost"); !errors.Is(err, impl.ErrUnknownFormat) {
		t.Fatalf("NextFallback(ghost) error = %v, want ErrUnknownFormat", err)
	}
	if err := c.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	next, err = c.NextFallback("high")
	if err != nil || next != "mid" {
		t.Fatalf("NextFallback(high) after Reset = %q/%v, want the registration order to survive", next, err)
	}
}

func TestExplainRepeatableAndResetKeepsChain(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("wide", 12, 8))
	addSpec(t, c, colorSpec("slim", 10, 3))
	if _, err := c.Select(impl.Request{}); err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	first := c.Explain()
	second := c.Explain()
	if len(first) == 0 {
		t.Fatal("Explain returned no reasons after a successful selection")
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("Explain is not repeatable: %v then %v", first, second)
	}
	if stats := c.Stats(); stats.Candidates != 2 || stats.Selected != 1 || stats.Rejected != 0 {
		t.Fatalf("Stats before Reset = %+v, want two candidates and one selection", stats)
	}
	if err := c.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if reasons := c.Explain(); len(reasons) != 0 {
		t.Fatalf("Explain after Reset = %v, want no reasons", reasons)
	}
	if stats := c.Stats(); stats.Candidates != 2 || stats.Selected != 0 || stats.Rejected != 0 || stats.Resets != 1 {
		t.Fatalf("Stats after Reset = %+v, want candidates kept, counters cleared, one reset", stats)
	}
	choice, err := c.Select(impl.Request{})
	if err != nil {
		t.Fatalf("Select after Reset failed: %v", err)
	}
	if choice.Format != "slim" {
		t.Fatalf("Select after Reset chose %q, want slim", choice.Format)
	}
}

func TestSnapshotRestorePreservesSelectionAndOrder(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("wide", 12, 8))
	addSpec(t, c, colorSpec("slim", 10, 3))
	choice, err := c.Select(impl.Request{})
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	reasons := c.Explain()
	stats := c.Stats()
	snapshot, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if err := c.SetBudget(impl.Budget{ChannelBits: 16}); err != nil {
		t.Fatalf("SetBudget after Snapshot failed: %v", err)
	}
	addSpec(t, c, colorSpec("extra", 14, 2))
	if err := c.Reset(); err != nil {
		t.Fatalf("Reset after Snapshot failed: %v", err)
	}
	if err := c.Restore(snapshot); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := c.Explain(); !reflect.DeepEqual(got, reasons) {
		t.Fatalf("Explain after Restore = %v, want %v", got, reasons)
	}
	if got := c.Stats(); got != stats {
		t.Fatalf("Stats after Restore = %+v, want %+v", got, stats)
	}
	next, err := c.NextFallback("wide")
	if err != nil || next != "slim" {
		t.Fatalf("NextFallback(wide) after Restore = %q/%v, want the restored registration order", next, err)
	}
	if next, err := c.NextFallback("slim"); !errors.Is(err, impl.ErrNoCandidate) || next != "" {
		t.Fatalf("NextFallback(slim) after Restore = %q/%v, want the restored tail", next, err)
	}
	again, err := c.Select(impl.Request{})
	if err != nil {
		t.Fatalf("Select after Restore failed: %v", err)
	}
	if again.Format != choice.Format || again.Deviation != choice.Deviation {
		t.Fatalf("Select after Restore = %+v, want %+v", again, choice)
	}
	if err := c.Restore(snapshot); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if got := c.Explain(); !reflect.DeepEqual(got, reasons) {
		t.Fatalf("Explain after a repeated Restore = %v, want %v", got, reasons)
	}
	if err := c.Restore(impl.Snapshot{Budget: impl.Budget{}}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot without a budget error = %v, want ErrInvalidSnapshot", err)
	}
	if got := c.Explain(); !reflect.DeepEqual(got, reasons) {
		t.Fatalf("Explain after a rejected Restore = %v, want the untouched %v", got, reasons)
	}
	if got := c.Stats(); got != stats {
		t.Fatalf("Stats after a rejected Restore = %+v, want the untouched %+v", got, stats)
	}
	bad := impl.Snapshot{
		Budget:     impl.Budget{ChannelBits: 8},
		Candidates: []impl.FormatSpec{{Name: "", Bits: 8, Bandwidth: 4}},
	}
	if err := c.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a snapshot with a blank candidate name error = %v, want ErrInvalidSnapshot", err)
	}
	if got := c.Stats(); got != stats {
		t.Fatalf("Stats after the second rejected Restore = %+v, want the untouched %+v", got, stats)
	}
}

func TestConcurrentSelectIsAtomic(t *testing.T) {
	c := newChain(t, impl.Budget{ChannelBits: 8})
	addSpec(t, c, colorSpec("wide", 12, 8))
	addSpec(t, c, colorSpec("slim", 10, 3))
	const workers = 8
	start := make(chan struct{})
	formats := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			choice, err := c.Select(impl.Request{})
			formats[index] = choice.Format
			errs[index] = err
		}(i)
	}
	close(start)
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent Select %d failed: %v", i, errs[i])
		}
		if formats[i] != "slim" {
			t.Fatalf("concurrent Select %d chose %q, want slim for every caller", i, formats[i])
		}
	}
	if stats := c.Stats(); stats.Selected != workers || stats.Candidates != 2 {
		t.Fatalf("Stats after %d concurrent selections = %+v, want Selected %d", workers, stats, workers)
	}
}
