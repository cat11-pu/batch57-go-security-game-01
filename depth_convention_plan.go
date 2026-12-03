// Package task models one explicit depth convention per render pass. A pass
// declares its convention once, and the clear value, the comparison mode and
// the clip range are derived from that convention instead of being supplied as
// independent constants.
package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return errNotImplemented
}

// SetConvention explicitly moves a declared pass to another convention.
func (p *DepthConventionPlan) SetConvention(passID string, convention Convention) error {
	return errNotImplemented
}

// ClearValue returns the clear value derived from a pass convention.
func (p *DepthConventionPlan) ClearValue(passID string) (float64, error) {
	return 0, errNotImplemented
}

// CompareFunc returns the comparison mode derived from a pass convention.
func (p *DepthConventionPlan) CompareFunc(passID string) (CompareMode, error) {
	return "", errNotImplemented
}

// RemapDepth converts one depth value from the source convention to the target
// convention. Inputs are in the source convention's own depth representation.
func (p *DepthConventionPlan) RemapDepth(from, to Convention, value float64) (float64, error) {
	return 0, errNotImplemented
}

// RemapBuffer converts depth values read from a depth attachment. Inputs are
// window depths in the zero-to-one window range; they are restored to the
// source convention's representation before the target convention is applied.
// The input slice is never modified.
func (p *DepthConventionPlan) RemapBuffer(from, to Convention, values []float64) ([]float64, error) {
	return nil, errNotImplemented
}

// Validate checks that the stored convention, clear value and comparison mode
// of one pass agree.
func (p *DepthConventionPlan) Validate(passID string) error {
	return errNotImplemented
}

// Conflicts returns the rejected declarations, ordered by pass identifier.
func (p *DepthConventionPlan) Conflicts() []Conflict {
	return nil
}

// Snapshot serializes the convention, clear value and source of every pass.
func (p *DepthConventionPlan) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the plan state with the snapshot content.
func (p *DepthConventionPlan) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the passes, conflicts and remaps of the plan.
func (p *DepthConventionPlan) Stats() DepthStats {
	return DepthStats{}
}
