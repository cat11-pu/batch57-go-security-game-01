// Package task models one explicit depth convention per render pass. A pass
// declares its convention once, and the clear value, the comparison mode and
// the clip range are derived from that convention instead of being supplied as
// independent constants.
package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

var (
	// ErrUnknownPass reports a pass identifier that has no declaration.
	ErrUnknownPass = errors.New("unknown depth pass")
	// ErrInvalidConvention reports a depth convention outside the three
	// supported conventions.
	ErrInvalidConvention = errors.New("invalid depth convention")
	// ErrConventionConflict reports a second declaration for one pass with a
	// different convention. The first declaration stays in effect.
	ErrConventionConflict = errors.New("depth convention conflict")
	// ErrClearValueMismatch reports a clear value that does not match the one
	// derived from the declared convention and its far plane.
	ErrClearValueMismatch = errors.New("clear value does not match the depth convention")
	// ErrRemapRange reports a depth value outside the range of its convention.
	ErrRemapRange = errors.New("depth value is outside the convention range")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid depth convention snapshot")
)

var errComparisonMismatch = errors.New("comparison mode does not match the depth convention")

// Convention is the depth convention a render pass writes and compares with.
type Convention string

const (
	// ConventionZeroToOne is the zero-to-one depth convention with the far
	// plane at one.
	ConventionZeroToOne Convention = "zero-to-one"
	// ConventionNegativeOneToOne is the negative-one-to-one depth convention
	// with the far plane at one.
	ConventionNegativeOneToOne Convention = "negative-one-to-one"
	// ConventionReversed is the reversed convention: the near plane maps to one
	// and the far plane maps to zero.
	ConventionReversed Convention = "reversed"
)

// CompareMode is the depth comparison a pass uses.
type CompareMode string

const (
	// CompareLessEqual keeps fragments with a smaller or equal depth.
	CompareLessEqual CompareMode = "less-equal"
	// CompareGreaterEqual keeps fragments with a greater or equal depth.
	CompareGreaterEqual CompareMode = "greater-equal"
)

// Conflict records a rejected declaration that tried to put a second
// convention on an already declared pass.
type Conflict struct {
	PassID   string
	Existing Convention
	Incoming Convention
}

// DepthStats summarizes the declarations and remaps of one plan.
type DepthStats struct {
	Passes    int
	Conflicts int
	Remaps    int
	Batches   int
	Elements  int
	Rejected  int
}

// DepthConventionPlan holds one explicit depth convention per render pass.
type DepthConventionPlan struct {
	mu        sync.RWMutex
	passes    map[string]*passState
	conflicts map[string]Conflict
	remaps    int
	batches   int
	elements  int
	rejected  int
}

type passState struct {
	Convention Convention
	ClearValue float64
	Compare    CompareMode
	Source     string
}

type snapshotDoc struct {
	Version int            `json:"version"`
	Passes  []snapshotPass `json:"passes"`
}

type snapshotPass struct {
	PassID     string     `json:"pass"`
	Convention Convention `json:"convention"`
	Clear      float64    `json:"clear"`
	Source     string     `json:"source"`
}

// NewDepthConventionPlan creates an empty plan.
func NewDepthConventionPlan() *DepthConventionPlan {
	return &DepthConventionPlan{
		passes:    make(map[string]*passState),
		conflicts: make(map[string]Conflict),
	}
}

// DeclarePass declares the depth convention of a pass together with the clear
// value the caller intends to use.
func (p *DepthConventionPlan) DeclarePass(passID string, convention Convention, clearValue float64) error {
	if passID == "" {
		p.recordRejected()
		return ErrUnknownPass
	}
	if !convention.valid() {
		p.recordRejected()
		return ErrInvalidConvention
	}
	if clearValue != clearValueFor(convention) {
		p.recordRejected()
		return ErrClearValueMismatch
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if existing, ok := p.passes[passID]; ok {
		if existing.Convention == convention {
			return nil
		}
		p.conflicts[passID] = Conflict{
			PassID:   passID,
			Existing: existing.Convention,
			Incoming: convention,
		}
		p.rejected++
		return ErrConventionConflict
	}

	p.passes[passID] = &passState{
		Convention: convention,
		ClearValue: clearValue,
		Compare:    compareFor(convention),
		Source:     "declared",
	}
	return nil
}

// SetConvention explicitly moves a declared pass to another convention.
func (p *DepthConventionPlan) SetConvention(passID string, convention Convention) error {
	if passID == "" {
		p.recordRejected()
		return ErrUnknownPass
	}
	if !convention.valid() {
		p.recordRejected()
		return ErrInvalidConvention
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	state, ok := p.passes[passID]
	if !ok {
		p.rejected++
		return ErrUnknownPass
	}
	state.Convention = convention
	state.ClearValue = clearValueFor(convention)
	state.Compare = compareFor(convention)
	state.Source = "set"
	delete(p.conflicts, passID)
	return nil
}

// ClearValue returns the clear value derived from a pass convention.
func (p *DepthConventionPlan) ClearValue(passID string) (float64, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	state, ok := p.passes[passID]
	if !ok {
		return 0, ErrUnknownPass
	}
	return state.ClearValue, nil
}

// CompareFunc returns the comparison mode derived from a pass convention.
func (p *DepthConventionPlan) CompareFunc(passID string) (CompareMode, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	state, ok := p.passes[passID]
	if !ok {
		return "", ErrUnknownPass
	}
	return state.Compare, nil
}

// RemapDepth converts one depth value from the source convention to the target
// convention. Inputs are in the source convention's own depth representation.
func (p *DepthConventionPlan) RemapDepth(from, to Convention, value float64) (float64, error) {
	if !from.valid() || !to.valid() {
		p.recordRejected()
		return 0, ErrInvalidConvention
	}

	mapped, ok := remapDepth(from, to, value)
	if !ok {
		p.recordRejected()
		return 0, ErrRemapRange
	}

	p.mu.Lock()
	p.remaps++
	p.mu.Unlock()
	return mapped, nil
}

// RemapBuffer converts depth values read from a depth attachment. Inputs are
// window depths in the zero-to-one window range; they are restored to the
// source convention's representation before the target convention is applied.
// The input slice is never modified.
func (p *DepthConventionPlan) RemapBuffer(from, to Convention, values []float64) ([]float64, error) {
	if !from.valid() || !to.valid() {
		p.recordRejected()
		return nil, ErrInvalidConvention
	}

	out := make([]float64, len(values))
	for i, value := range values {
		if !inRange(value, windowLow, windowHigh) {
			p.recordRejected()
			return nil, ErrRemapRange
		}
		canonical := restoreWindowDepth(from, value)
		mapped, ok := remapDepth(from, to, canonical)
		if !ok {
			p.recordRejected()
			return nil, ErrRemapRange
		}
		out[i] = mapped
	}

	p.mu.Lock()
	p.batches++
	p.elements += len(out)
	p.mu.Unlock()
	return out, nil
}

// Validate checks that the stored convention, clear value and comparison mode
// of one pass agree.
func (p *DepthConventionPlan) Validate(passID string) error {
	p.mu.RLock()
	defer p.mu.RUnlock()

	state, ok := p.passes[passID]
	if !ok {
		return ErrUnknownPass
	}
	if !state.Convention.valid() {
		return ErrInvalidConvention
	}
	if state.ClearValue != clearValueFor(state.Convention) {
		return ErrClearValueMismatch
	}
	if state.Compare != compareFor(state.Convention) {
		return errComparisonMismatch
	}
	return nil
}

// Conflicts returns the rejected declarations, ordered by pass identifier.
func (p *DepthConventionPlan) Conflicts() []Conflict {
	p.mu.RLock()
	defer p.mu.RUnlock()

	out := make([]Conflict, 0, len(p.conflicts))
	for _, conflict := range p.conflicts {
		out = append(out, conflict)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].PassID < out[j].PassID
	})
	return out
}

// Snapshot serializes the convention, clear value and source of every pass.
func (p *DepthConventionPlan) Snapshot() ([]byte, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	doc := snapshotDoc{
		Version: 1,
		Passes:  make([]snapshotPass, 0, len(p.passes)),
	}
	for passID, state := range p.passes {
		doc.Passes = append(doc.Passes, snapshotPass{
			PassID:     passID,
			Convention: state.Convention,
			Clear:      state.ClearValue,
			Source:     state.Source,
		})
	}
	sort.Slice(doc.Passes, func(i, j int) bool {
		return doc.Passes[i].PassID < doc.Passes[j].PassID
	})
	return json.Marshal(doc)
}

// Restore replaces the plan state with the snapshot content.
func (p *DepthConventionPlan) Restore(data []byte) error {
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrInvalidSnapshot
	}
	if doc.Version != 1 || doc.Passes == nil {
		return ErrInvalidSnapshot
	}

	restored := make(map[string]*passState, len(doc.Passes))
	for _, pass := range doc.Passes {
		if pass.PassID == "" || pass.Source == "" || !pass.Convention.valid() {
			return ErrInvalidSnapshot
		}
		if pass.Clear != clearValueFor(pass.Convention) {
			return ErrInvalidSnapshot
		}
		if _, exists := restored[pass.PassID]; exists {
			return ErrInvalidSnapshot
		}
		restored[pass.PassID] = &passState{
			Convention: pass.Convention,
			ClearValue: pass.Clear,
			Compare:    compareFor(pass.Convention),
			Source:     pass.Source,
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.passes = restored
	p.conflicts = make(map[string]Conflict)
	p.remaps = 0
	p.batches = 0
	p.elements = 0
	p.rejected = 0
	return nil
}

// Stats summarizes the passes, conflicts and remaps of the plan.
func (p *DepthConventionPlan) Stats() DepthStats {
	p.mu.RLock()
	defer p.mu.RUnlock()

	return DepthStats{
		Passes:    len(p.passes),
		Conflicts: len(p.conflicts),
		Remaps:    p.remaps,
		Batches:   p.batches,
		Elements:  p.elements,
		Rejected:  p.rejected,
	}
}

const (
	windowLow  = 0.0
	windowHigh = 1.0
)

func (c Convention) valid() bool {
	switch c {
	case ConventionZeroToOne, ConventionNegativeOneToOne, ConventionReversed:
		return true
	default:
		return false
	}
}

func clearValueFor(convention Convention) float64 {
	if convention == ConventionReversed {
		return 0
	}
	return 1
}

func compareFor(convention Convention) CompareMode {
	if convention == ConventionReversed {
		return CompareGreaterEqual
	}
	return CompareLessEqual
}

func depthRange(convention Convention) (float64, float64) {
	if convention == ConventionNegativeOneToOne {
		return -1, 1
	}
	return 0, 1
}

func inRange(value, low, high float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= low && value <= high
}

// normalizedPosition converts a canonical depth to the [0,1] position along
// the view ray, where zero is the near plane and one is the far plane.
func normalizedPosition(convention Convention, value float64) float64 {
	switch convention {
	case ConventionNegativeOneToOne:
		return (value + 1) / 2
	case ConventionReversed:
		return 1 - value
	default:
		return value
	}
}

func canonicalDepth(convention Convention, position float64) float64 {
	switch convention {
	case ConventionNegativeOneToOne:
		return 2*position - 1
	case ConventionReversed:
		return 1 - position
	default:
		return position
	}
}

func remapDepth(from, to Convention, value float64) (float64, bool) {
	low, high := depthRange(from)
	if !inRange(value, low, high) {
		return 0, false
	}
	if from == to {
		return value, true
	}

	mapped := canonicalDepth(to, normalizedPosition(from, value))
	targetLow, targetHigh := depthRange(to)
	if mapped < targetLow {
		mapped = targetLow
	} else if mapped > targetHigh {
		mapped = targetHigh
	}
	return mapped, true
}

// restoreWindowDepth turns a viewport-mapped window depth back into the
// canonical depth of the source convention before any convention change.
func restoreWindowDepth(convention Convention, windowDepth float64) float64 {
	if convention == ConventionNegativeOneToOne {
		return 2*windowDepth - 1
	}
	return windowDepth
}

func (p *DepthConventionPlan) recordRejected() {
	p.mu.Lock()
	p.rejected++
	p.mu.Unlock()
}
