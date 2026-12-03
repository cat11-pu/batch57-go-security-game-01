package task

import (
	"errors"
	"sync"
)

// errNotImplemented is returned by every entry point whose behaviour still has
// to be supplied.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrUnknownRole reports a role name that is not one of the five defined
	// passes, or a pass number that was never registered.
	ErrUnknownRole = errors.New("unknown depth role")
	// ErrInvalidTransition reports a role change that is not one of the four
	// forward steps of the depth sequence.
	ErrInvalidTransition = errors.New("invalid depth role transition")
	// ErrWriteForbidden reports a depth write request on a read-only or
	// non-writing role.
	ErrWriteForbidden = errors.New("depth writing is forbidden for this role")
	// ErrRoleConflict reports a write request that would leave both the
	// prepass and the main pass writing depth into the same attachment.
	ErrRoleConflict = errors.New("conflicting depth writing roles")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid depth state snapshot")
)

// CompareFunc names the direction of the depth comparison used by one pass.
type CompareFunc int

const (
	// CompareNone means the pass does not compare against the depth buffer.
	CompareNone CompareFunc = iota
	// CompareLess keeps a fragment whose depth is below the stored depth.
	CompareLess
	// CompareLessEqual keeps a fragment whose depth is at or below the stored
	// depth.
	CompareLessEqual
	// CompareGreater keeps a fragment whose depth is above the stored depth.
	CompareGreater
	// CompareGreaterEqual keeps a fragment whose depth is at or above the
	// stored depth.
	CompareGreaterEqual
)

// Depth role names, in the order the depth sequence visits them.
const (
	RoleClear       = "clear"
	RolePrepass     = "prepass"
	RoleMain        = "main"
	RoleTransparent = "transparent"
	RolePost        = "post"
)

// DepthState is the complete depth configuration of one channel role: the
// comparison it uses, whether it writes depth, the value applied when the
// attachment is cleared and whether it samples depth at all.
type DepthState struct {
	Role       string
	Compare    CompareFunc
	Write      bool
	ClearValue float64
	Reads      bool
}

// TransitionVerdict describes the outcome of moving the depth attachment from
// one role to the next.
type TransitionVerdict struct {
	From        string
	To          string
	Allowed     bool
	NeedsReload bool
}

// RoleStat is the binding and conflict count of one channel role.
type RoleStat struct {
	Role      string
	Bound     int
	Conflicts int
}

// DepthStats summarizes the registered passes by channel role. Roles always
// appear in the fixed order clear, prepass, main, transparent, post.
type DepthStats struct {
	Roles     []RoleStat
	Bound     int
	Conflicts int
}

// DepthCompareStateResolver derives the depth comparison, write mask and clear
// value of every channel role under one depth convention, tracks which pass
// number is bound to which role and decides whether a role change needs the
// depth attachment to be reloaded.
type DepthCompareStateResolver struct {
	mu        sync.RWMutex
	reversed  bool
	passes    map[string]string
	writeReqs map[string]bool
	clearGen  int64
	conflicts map[string]int
}

// NewDepthCompareStateResolver creates a resolver for one depth convention.
// Reversed selects the greater-than direction for the size comparison while the
// equality part of every comparison stays unchanged.
func NewDepthCompareStateResolver(reversed bool) *DepthCompareStateResolver {
	return &DepthCompareStateResolver{reversed: reversed}
}

// Resolve reports the depth state of one channel role. The five roles are the
// only accepted names and each name maps to exactly one state under the
// resolver convention.
func (d *DepthCompareStateResolver) Resolve(role string) (DepthState, error) {
	return DepthState{}, errNotImplemented
}

// SetRole binds a pass number to a channel role. Setting the same role again is
// idempotent and leaves the clear generation untouched.
func (d *DepthCompareStateResolver) SetRole(passID, role string) error {
	return errNotImplemented
}

// CompareFunc reports the comparison direction of one registered pass.
func (d *DepthCompareStateResolver) CompareFunc(passID string) (CompareFunc, error) {
	return CompareNone, errNotImplemented
}

// WriteMask reports whether one registered pass writes depth.
func (d *DepthCompareStateResolver) WriteMask(passID string) (bool, error) {
	return false, errNotImplemented
}

// ClearValue reports the clear value that one registered pass applies to the
// depth attachment.
func (d *DepthCompareStateResolver) ClearValue(passID string) (float64, error) {
	return 0, errNotImplemented
}

// Transition reports whether the depth attachment may move from one role to
// another and whether that step needs a reload of the attachment.
func (d *DepthCompareStateResolver) Transition(fromRole, toRole string) (TransitionVerdict, error) {
	return TransitionVerdict{}, errNotImplemented
}

// NeedsReload reports whether moving from one role to another requires the
// depth attachment to be reloaded.
func (d *DepthCompareStateResolver) NeedsReload(fromRole, toRole string) (bool, error) {
	return false, errNotImplemented
}

// Validate checks that one registered pass holds a usable depth state.
func (d *DepthCompareStateResolver) Validate(passID string) error {
	return errNotImplemented
}

// Stats summarizes the registered passes by role with a stable role order.
func (d *DepthCompareStateResolver) Stats() DepthStats {
	return DepthStats{}
}

// Snapshot serializes the depth convention, the pass to role bindings and the
// clear generation.
func (d *DepthCompareStateResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the resolver state with the snapshot content.
func (d *DepthCompareStateResolver) Restore(data []byte) error {
	return errNotImplemented
}

// RequireWrite declares that one registered pass needs to write depth in its
// current role. Roles that do not write depth are refused and a write that
// would leave both the prepass and the main pass writing is a conflict.
func (d *DepthCompareStateResolver) RequireWrite(passID string) error {
	return errNotImplemented
}

// DepthTest reports whether an incoming fragment depth survives the depth test
// of one registered pass against the stored depth.
func (d *DepthCompareStateResolver) DepthTest(passID string, incoming, stored float64) (bool, error) {
	return false, errNotImplemented
}
