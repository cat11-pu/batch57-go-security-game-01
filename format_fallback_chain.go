package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	mu     sync.Mutex
	budget Budget
}

// NewFormatFallbackChain creates an empty chain with the given initial budget.
func NewFormatFallbackChain(budget Budget) *FormatFallbackChain {
	return &FormatFallbackChain{budget: budget}
}

// AddCandidate appends one format to the end of the fallback chain. The name
// must be non-empty and unique inside the chain.
func (c *FormatFallbackChain) AddCandidate(format string, spec FormatSpec) error {
	return errNotImplemented
}

// SetBudget replaces the budget for later selections. Earlier results are not
// rewritten.
func (c *FormatFallbackChain) SetBudget(budget Budget) error {
	return errNotImplemented
}

// TryFormat checks one registered format against the budget and returns its
// spec without changing the current selection.
func (c *FormatFallbackChain) TryFormat(format string) (FormatSpec, error) {
	return FormatSpec{}, errNotImplemented
}

// NextFallback returns the candidate after current in registration order.
func (c *FormatFallbackChain) NextFallback(current string) (string, error) {
	return "", errNotImplemented
}

// Select walks the chain under the request and returns the chosen format.
func (c *FormatFallbackChain) Select(req Request) (Choice, error) {
	return Choice{}, errNotImplemented
}

// Deviation returns the accumulated precision deviation of one candidate.
func (c *FormatFallbackChain) Deviation(format string) (int, error) {
	return 0, errNotImplemented
}

// Explain returns the reasons of the latest selection in chain order.
func (c *FormatFallbackChain) Explain() []Reason {
	return nil
}

// Reset clears the latest selection and the selection counters while keeping
// the candidates and the budget.
func (c *FormatFallbackChain) Reset() error {
	return errNotImplemented
}

// Stats reports the chain size and the selection counters.
func (c *FormatFallbackChain) Stats() Stats {
	return Stats{}
}

// Snapshot captures the budget, candidates, latest selection and counters.
func (c *FormatFallbackChain) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the chain state with snapshot content.
func (c *FormatFallbackChain) Restore(snapshot Snapshot) error {
	return errNotImplemented
}
