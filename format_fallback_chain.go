package task

import (
	"errors"
	"sync"
)

var (
	// ErrEmptyChain reports a selection attempt while no fallback candidate is
	// registered.
	ErrEmptyChain = errors.New("fallback chain is empty")
	// ErrBudgetExceeded reports a candidate whose accumulated precision
	// deviation no longer fits the requested fidelity budget.
	ErrBudgetExceeded = errors.New("fidelity budget exceeded")
	// ErrUnknownFormat reports a format name that is not part of the fallback
	// chain.
	ErrUnknownFormat = errors.New("format is not part of the fallback chain")
	// ErrInvalidBudget reports a budget whose per-channel bit count is not
	// positive.
	ErrInvalidBudget = errors.New("invalid fidelity budget")
	// ErrNoCandidate reports a non-empty chain whose candidates all fail the
	// request's declared channel needs.
	ErrNoCandidate = errors.New("no candidate format satisfies the request")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid fallback chain snapshot")
)

// Reason codes attached to one candidate while a selection is explained.
const (
	ReasonChosen       = "chosen"
	ReasonWithinBudget = "within-budget"
	ReasonOverBudget   = "over-budget"
	ReasonSRGBMissing  = "srgb-missing"
	ReasonAlphaMissing = "alpha-missing"
)

// Effective-precision conversions applied before any bit count is compared.
// Floating-point formats gain headroom from their exponent range, while a
// missing gamma or alpha channel costs one effective bit per channel when the
// request actually needs it.
const (
	floatPrecisionBonus = 2
	srgbMissingPenalty  = 1
	alphaMissingPenalty = 1
)

func effectiveBits(bits int, isFloat bool) int {
	if isFloat {
		return bits + floatPrecisionBonus
	}
	return bits
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Budget is the fidelity budget a request declares for one fallback pass: the
// per-channel bit count together with the float, alpha and sRGB expectations of
// the baseline.
type Budget struct {
	ChannelBits int
	Float       bool
	Alpha       bool
	SRGB        bool
}

// FormatSpec describes one candidate format in the fallback chain. Bits is the
// nominal per-channel bit count and Bandwidth is the relative transfer cost of
// the format.
type FormatSpec struct {
	Name      string
	Bits      int
	Float     bool
	Alpha     bool
	SRGB      bool
	Bandwidth int
}

// Request is one format request: whether blended alpha is needed, whether sRGB
// output is needed and the target per-channel bit count.
type Request struct {
	NeedsAlpha bool
	NeedsSRGB  bool
	TargetBits int
}

// Choice is the complete result of one successful selection.
type Choice struct {
	Format    string
	Deviation int
	Bandwidth int
	Reason    string
}

// Reason explains how one candidate took part in the latest selection. Delta is
// the precision or channel difference attributed to that candidate.
type Reason struct {
	Format string
	Code   string
	Delta  int
}

// Stats summarizes the chain and the selections made through it.
type Stats struct {
	Candidates int
	Selected   int
	Rejected   int
	Resets     int
}

// Snapshot is the serializable state of one fallback chain.
type Snapshot struct {
	Budget     Budget
	Candidates []FormatSpec
	Choice     Choice
	Reasons    []Reason
	Counts     Stats
}

// FormatFallbackChain keeps an ordered list of candidate formats and walks it
// under a fidelity budget.
type FormatFallbackChain struct {
	mu         sync.Mutex
	budget     Budget
	candidates []FormatSpec
	choice     Choice
	reasons    []Reason
	selected   int
	rejected   int
	resets     int
}

// NewFormatFallbackChain creates an empty chain with the given initial budget.
func NewFormatFallbackChain(budget Budget) *FormatFallbackChain {
	return &FormatFallbackChain{budget: budget}
}

func (c *FormatFallbackChain) validBudget(budget Budget) bool {
	return budget.ChannelBits > 0
}

func (c *FormatFallbackChain) budgetLineLocked() int {
	return effectiveBits(c.budget.ChannelBits, c.budget.Float)
}

func (c *FormatFallbackChain) indexLocked(format string) int {
	for i, spec := range c.candidates {
		if spec.Name == format {
			return i
		}
	}
	return -1
}

// deviationAtLocked returns the monotonic precision loss accumulated from the
// budget baseline down to the candidate at index. The budget acts as a virtual
// chain head, so even the first registered format carries its own shortfall.
func (c *FormatFallbackChain) deviationAtLocked(index int) int {
	line := c.budgetLineLocked()
	head := effectiveBits(c.candidates[0].Bits, c.candidates[0].Float)
	deviation := maxInt(0, line-head)
	for i := 1; i <= index; i++ {
		prev := effectiveBits(c.candidates[i-1].Bits, c.candidates[i-1].Float)
		curr := effectiveBits(c.candidates[i].Bits, c.candidates[i].Float)
		deviation += maxInt(0, prev-curr)
	}
	return deviation
}

// AddCandidate appends one format to the end of the fallback chain. The name
// must be non-empty and unique inside the chain.
func (c *FormatFallbackChain) AddCandidate(format string, spec FormatSpec) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if format == "" || c.indexLocked(format) >= 0 {
		return ErrUnknownFormat
	}
	spec.Name = format
	c.candidates = append(c.candidates, spec)
	return nil
}

// SetBudget replaces the budget for later selections. Earlier results are not
// rewritten.
func (c *FormatFallbackChain) SetBudget(budget Budget) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.validBudget(budget) {
		return ErrInvalidBudget
	}
	c.budget = budget
	return nil
}

// TryFormat checks one registered format against the budget and returns its
// spec without changing the current selection.
func (c *FormatFallbackChain) TryFormat(format string) (FormatSpec, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.validBudget(c.budget) {
		return FormatSpec{}, ErrInvalidBudget
	}
	index := c.indexLocked(format)
	if index < 0 {
		return FormatSpec{}, ErrUnknownFormat
	}
	spec := c.candidates[index]
	if effectiveBits(spec.Bits, spec.Float) < c.budgetLineLocked() {
		return FormatSpec{}, ErrBudgetExceeded
	}
	return spec, nil
}

// NextFallback returns the candidate after current in registration order.
func (c *FormatFallbackChain) NextFallback(current string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.indexLocked(current)
	if index < 0 {
		return "", ErrUnknownFormat
	}
	if index == len(c.candidates)-1 {
		return "", ErrNoCandidate
	}
	return c.candidates[index+1].Name, nil
}

// Select walks the chain under the request and returns the chosen format.
func (c *FormatFallbackChain) Select(req Request) (Choice, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.validBudget(c.budget) {
		c.choice = Choice{}
		c.reasons = nil
		c.rejected++
		return Choice{}, ErrInvalidBudget
	}
	if len(c.candidates) == 0 {
		c.choice = Choice{}
		c.reasons = nil
		c.rejected++
		return Choice{}, ErrEmptyChain
	}

	line := c.budgetLineLocked()
	reasons := make([]Reason, 0, len(c.candidates))
	eligible := make([]int, 0, len(c.candidates))
	for i, spec := range c.candidates {
		deviation := c.deviationAtLocked(i)

		// The ordered walk stops at the first step below the budgeted
		// precision line: the accumulated loss can no longer be accepted.
		if effectiveBits(spec.Bits, spec.Float) < line {
			reasons = append(reasons, Reason{
				Format: spec.Name,
				Code:   ReasonOverBudget,
				Delta:  deviation,
			})
			c.choice = Choice{}
			c.reasons = reasons
			c.rejected++
			return Choice{}, ErrBudgetExceeded
		}

		delta := deviation
		code := ReasonWithinBudget
		excluded := false
		if req.NeedsSRGB && !spec.SRGB {
			delta += srgbMissingPenalty
			code = ReasonSRGBMissing
			excluded = true
		}
		if req.NeedsAlpha && !spec.Alpha {
			delta += alphaMissingPenalty
			if !excluded {
				code = ReasonAlphaMissing
			}
			excluded = true
		}
		reasons = append(reasons, Reason{
			Format: spec.Name,
			Code:   code,
			Delta:  delta,
		})
		if !excluded {
			eligible = append(eligible, i)
		}
	}

	if len(eligible) == 0 {
		c.choice = Choice{}
		c.reasons = reasons
		c.rejected++
		return Choice{}, ErrNoCandidate
	}

	winner := eligible[0]
	for _, index := range eligible[1:] {
		if c.candidates[index].Bandwidth < c.candidates[winner].Bandwidth {
			winner = index
		}
	}
	chosen := c.candidates[winner]
	choice := Choice{
		Format:    chosen.Name,
		Deviation: c.deviationAtLocked(winner),
		Bandwidth: chosen.Bandwidth,
		Reason:    ReasonChosen,
	}
	reasons[winner].Code = ReasonChosen

	c.choice = choice
	c.reasons = reasons
	c.selected++
	return choice, nil
}

// Deviation returns the accumulated precision deviation of one candidate.
func (c *FormatFallbackChain) Deviation(format string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.indexLocked(format)
	if index < 0 {
		return 0, ErrUnknownFormat
	}
	return c.deviationAtLocked(index), nil
}

// Explain returns the reasons of the latest selection in chain order.
func (c *FormatFallbackChain) Explain() []Reason {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.reasons) == 0 {
		return nil
	}
	explained := make([]Reason, len(c.reasons))
	copy(explained, c.reasons)
	return explained
}

// Reset clears the latest selection and the selection counters while keeping
// the candidates and the budget.
func (c *FormatFallbackChain) Reset() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.choice = Choice{}
	c.reasons = nil
	c.selected = 0
	c.rejected = 0
	c.resets++
	return nil
}

// Stats reports the chain size and the selection counters.
func (c *FormatFallbackChain) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Stats{
		Candidates: len(c.candidates),
		Selected:   c.selected,
		Rejected:   c.rejected,
		Resets:     c.resets,
	}
}

// Snapshot captures the budget, candidates, latest selection and counters.
func (c *FormatFallbackChain) Snapshot() (Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	snapshot := Snapshot{
		Budget: c.budget,
		Choice: c.choice,
		Counts: Stats{
			Candidates: len(c.candidates),
			Selected:   c.selected,
			Rejected:   c.rejected,
			Resets:     c.resets,
		},
	}
	if len(c.candidates) > 0 {
		snapshot.Candidates = make([]FormatSpec, len(c.candidates))
		copy(snapshot.Candidates, c.candidates)
	}
	if len(c.reasons) > 0 {
		snapshot.Reasons = make([]Reason, len(c.reasons))
		copy(snapshot.Reasons, c.reasons)
	}
	return snapshot, nil
}

// Restore replaces the chain state with snapshot content.
func (c *FormatFallbackChain) Restore(snapshot Snapshot) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.validBudget(snapshot.Budget) {
		return ErrInvalidSnapshot
	}
	seen := make(map[string]struct{}, len(snapshot.Candidates))
	for _, spec := range snapshot.Candidates {
		if spec.Name == "" {
			return ErrInvalidSnapshot
		}
		if _, ok := seen[spec.Name]; ok {
			return ErrInvalidSnapshot
		}
		seen[spec.Name] = struct{}{}
	}

	candidates := make([]FormatSpec, len(snapshot.Candidates))
	copy(candidates, snapshot.Candidates)
	var reasons []Reason
	if len(snapshot.Reasons) > 0 {
		reasons = make([]Reason, len(snapshot.Reasons))
		copy(reasons, snapshot.Reasons)
	}

	c.budget = snapshot.Budget
	c.candidates = candidates
	c.choice = snapshot.Choice
	c.reasons = reasons
	c.selected = snapshot.Counts.Selected
	c.rejected = snapshot.Counts.Rejected
	c.resets = snapshot.Counts.Resets
	return nil
}
