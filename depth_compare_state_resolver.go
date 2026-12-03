package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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

const snapshotVersion = 1

var roleOrder = []string{
	RoleClear,
	RolePrepass,
	RoleMain,
	RoleTransparent,
	RolePost,
}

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
	return &DepthCompareStateResolver{
		reversed:  reversed,
		passes:    make(map[string]string),
		writeReqs: make(map[string]bool),
		conflicts: make(map[string]int),
	}
}

func roleKnown(role string) bool {
	switch role {
	case RoleClear, RolePrepass, RoleMain, RoleTransparent, RolePost:
		return true
	default:
		return false
	}
}

func roleState(role string, reversed bool) (DepthState, bool) {
	clearValue := 1.0
	if reversed {
		clearValue = 0
	}

	switch role {
	case RoleClear:
		return DepthState{
			Role:       RoleClear,
			Compare:    CompareNone,
			Write:      false,
			ClearValue: clearValue,
			Reads:      false,
		}, true
	case RolePrepass:
		compare := CompareLess
		if reversed {
			compare = CompareGreater
		}
		return DepthState{
			Role:       RolePrepass,
			Compare:    compare,
			Write:      true,
			ClearValue: clearValue,
			Reads:      true,
		}, true
	case RoleMain:
		compare := CompareLessEqual
		if reversed {
			compare = CompareGreaterEqual
		}
		return DepthState{
			Role:       RoleMain,
			Compare:    compare,
			Write:      false,
			ClearValue: clearValue,
			Reads:      true,
		}, true
	case RoleTransparent:
		compare := CompareLessEqual
		if reversed {
			compare = CompareGreaterEqual
		}
		return DepthState{
			Role:       RoleTransparent,
			Compare:    compare,
			Write:      false,
			ClearValue: clearValue,
			Reads:      true,
		}, true
	case RolePost:
		return DepthState{
			Role:       RolePost,
			Compare:    CompareNone,
			Write:      false,
			ClearValue: clearValue,
			Reads:      false,
		}, true
	default:
		return DepthState{}, false
	}
}

func (d *DepthCompareStateResolver) stateForPass(passID string) (DepthState, error) {
	role, ok := d.passes[passID]
	if !ok {
		return DepthState{}, ErrUnknownRole
	}
	state, ok := roleState(role, d.reversed)
	if !ok {
		return DepthState{}, ErrUnknownRole
	}
	return state, nil
}

func (d *DepthCompareStateResolver) hasWriter(role string) bool {
	for passID, wanted := range d.writeReqs {
		if !wanted {
			continue
		}
		if boundRole, ok := d.passes[passID]; ok && boundRole == role {
			return true
		}
	}
	return false
}

func transitionVerdict(fromRole, toRole string) (TransitionVerdict, error) {
	if !roleKnown(fromRole) || !roleKnown(toRole) {
		return TransitionVerdict{}, ErrUnknownRole
	}

	verdict := TransitionVerdict{From: fromRole, To: toRole}
	switch {
	case fromRole == RoleClear && toRole == RolePrepass:
		verdict.Allowed = true
		verdict.NeedsReload = true
	case fromRole == RolePrepass && toRole == RoleMain:
		verdict.Allowed = true
		verdict.NeedsReload = true
	case fromRole == RoleMain && toRole == RoleTransparent:
		verdict.Allowed = true
	case fromRole == RoleTransparent && toRole == RolePost:
		verdict.Allowed = true
	default:
		return verdict, ErrInvalidTransition
	}
	return verdict, nil
}

// Resolve reports the depth state of one channel role. The five roles are the
// only accepted names and each name maps to exactly one state under the
// resolver convention.
func (d *DepthCompareStateResolver) Resolve(role string) (DepthState, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	state, ok := roleState(role, d.reversed)
	if !ok {
		return DepthState{}, ErrUnknownRole
	}
	return state, nil
}

// SetRole binds a pass number to a channel role. Setting the same role again is
// idempotent and leaves the clear generation untouched.
func (d *DepthCompareStateResolver) SetRole(passID, role string) error {
	if passID == "" || !roleKnown(role) {
		return ErrUnknownRole
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	previous, bound := d.passes[passID]
	if bound && previous == role {
		return nil
	}

	d.passes[passID] = role
	delete(d.writeReqs, passID)
	if role == RoleClear {
		d.clearGen++
	}
	return nil
}

// CompareFunc reports the comparison direction of one registered pass.
func (d *DepthCompareStateResolver) CompareFunc(passID string) (CompareFunc, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	state, err := d.stateForPass(passID)
	if err != nil {
		return CompareNone, err
	}
	return state.Compare, nil
}

// WriteMask reports whether one registered pass writes depth.
func (d *DepthCompareStateResolver) WriteMask(passID string) (bool, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	state, err := d.stateForPass(passID)
	if err != nil {
		return false, err
	}
	return state.Write, nil
}

// ClearValue reports the clear value that one registered pass applies to the
// depth attachment.
func (d *DepthCompareStateResolver) ClearValue(passID string) (float64, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	state, err := d.stateForPass(passID)
	if err != nil {
		return 0, err
	}
	return state.ClearValue, nil
}

// Transition reports whether the depth attachment may move from one role to
// another and whether that step needs a reload of the attachment.
func (d *DepthCompareStateResolver) Transition(fromRole, toRole string) (TransitionVerdict, error) {
	return transitionVerdict(fromRole, toRole)
}

// NeedsReload reports whether moving from one role to another requires the
// depth attachment to be reloaded.
func (d *DepthCompareStateResolver) NeedsReload(fromRole, toRole string) (bool, error) {
	verdict, err := transitionVerdict(fromRole, toRole)
	if err != nil {
		return false, err
	}
	return verdict.NeedsReload, nil
}

// Validate checks that one registered pass holds a usable depth state.
func (d *DepthCompareStateResolver) Validate(passID string) error {
	d.mu.RLock()
	defer d.mu.RUnlock()

	_, err := d.stateForPass(passID)
	return err
}

// Stats summarizes the registered passes by role with a stable role order.
func (d *DepthCompareStateResolver) Stats() DepthStats {
	d.mu.RLock()
	defer d.mu.RUnlock()

	roleBounds := make(map[string]int, len(roleOrder))
	for _, role := range d.passes {
		roleBounds[role]++
	}

	stats := DepthStats{
		Roles:     make([]RoleStat, 0, len(roleOrder)),
		Bound:     len(d.passes),
		Conflicts: 0,
	}
	for _, role := range roleOrder {
		conflicts := d.conflicts[role]
		stats.Roles = append(stats.Roles, RoleStat{
			Role:      role,
			Bound:     roleBounds[role],
			Conflicts: conflicts,
		})
		stats.Conflicts += conflicts
	}
	return stats
}

type snapshotPayload struct {
	Version   int               `json:"version"`
	Reversed  *bool             `json:"reversed"`
	Passes    map[string]string `json:"passes"`
	ClearGen  *int64            `json:"clear_gen"`
	WriteReqs map[string]bool   `json:"write_reqs,omitempty"`
	Conflicts map[string]int    `json:"conflicts,omitempty"`
}

// Snapshot serializes the depth convention, the pass to role bindings and the
// clear generation.
func (d *DepthCompareStateResolver) Snapshot() ([]byte, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	passes := make(map[string]string, len(d.passes))
	for passID, role := range d.passes {
		passes[passID] = role
	}
	writeReqs := make(map[string]bool, len(d.writeReqs))
	for passID, wanted := range d.writeReqs {
		writeReqs[passID] = wanted
	}
	conflicts := make(map[string]int, len(d.conflicts))
	for role, count := range d.conflicts {
		conflicts[role] = count
	}

	reversed := d.reversed
	clearGen := d.clearGen
	payload := snapshotPayload{
		Version:   snapshotVersion,
		Reversed:  &reversed,
		Passes:    passes,
		ClearGen:  &clearGen,
		WriteReqs: writeReqs,
		Conflicts: conflicts,
	}
	return json.Marshal(payload)
}

// Restore replaces the resolver state with the snapshot content.
func (d *DepthCompareStateResolver) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Version != snapshotVersion || payload.Reversed == nil ||
		payload.Passes == nil || payload.ClearGen == nil {
		return ErrInvalidSnapshot
	}
	if *payload.ClearGen < 0 {
		return ErrInvalidSnapshot
	}

	for passID, role := range payload.Passes {
		if passID == "" || !roleKnown(role) {
			return ErrInvalidSnapshot
		}
	}
	for passID, wanted := range payload.WriteReqs {
		if !wanted {
			continue
		}
		role, ok := payload.Passes[passID]
		if !ok {
			return ErrInvalidSnapshot
		}
		state, ok := roleState(role, *payload.Reversed)
		if !ok || !state.Write {
			return ErrInvalidSnapshot
		}
	}
	for role, count := range payload.Conflicts {
		if !roleKnown(role) || count < 0 {
			return ErrInvalidSnapshot
		}
	}

	passes := make(map[string]string, len(payload.Passes))
	for passID, role := range payload.Passes {
		passes[passID] = role
	}
	writeReqs := make(map[string]bool, len(payload.WriteReqs))
	for passID, wanted := range payload.WriteReqs {
		if wanted {
			writeReqs[passID] = true
		}
	}
	conflicts := make(map[string]int, len(payload.Conflicts))
	for role, count := range payload.Conflicts {
		if count != 0 {
			conflicts[role] = count
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.reversed = *payload.Reversed
	d.passes = passes
	d.writeReqs = writeReqs
	d.clearGen = *payload.ClearGen
	d.conflicts = conflicts
	return nil
}

// RequireWrite declares that one registered pass needs to write depth in its
// current role. Roles that do not write depth are refused and a write that
// would leave both the prepass and the main pass writing is a conflict.
func (d *DepthCompareStateResolver) RequireWrite(passID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	role, ok := d.passes[passID]
	if !ok {
		return ErrUnknownRole
	}

	if role == RoleMain && d.hasWriter(RolePrepass) {
		d.conflicts[RoleMain]++
		return ErrRoleConflict
	}
	if role == RolePrepass && d.hasWriter(RoleMain) {
		d.conflicts[RolePrepass]++
		return ErrRoleConflict
	}

	state, ok := roleState(role, d.reversed)
	if !ok {
		return ErrUnknownRole
	}
	if !state.Write {
		return ErrWriteForbidden
	}

	d.writeReqs[passID] = true
	return nil
}

// DepthTest reports whether an incoming fragment depth survives the depth test
// of one registered pass against the stored depth.
func (d *DepthCompareStateResolver) DepthTest(passID string, incoming, stored float64) (bool, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	state, err := d.stateForPass(passID)
	if err != nil {
		return false, err
	}

	switch state.Compare {
	case CompareLess:
		return incoming < stored, nil
	case CompareLessEqual:
		return incoming <= stored, nil
	case CompareGreater:
		return incoming > stored, nil
	case CompareGreaterEqual:
		return incoming >= stored, nil
	default:
		return false, nil
	}
}
