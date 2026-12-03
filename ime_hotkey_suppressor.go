package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// Errors reported by the suppression mask.
var (
	// ErrOwnerUnknown reports a composition owner that was not registered in
	// the constructor.
	ErrOwnerUnknown = errors.New("suppression owner is not registered")
	// ErrKeyNotAllowed reports a key that is not part of the fixed
	// pass-through whitelist.
	ErrKeyNotAllowed = errors.New("key is not in the pass-through whitelist")
	// ErrAlreadySuppressed reports a push past the configured nesting limit or
	// a push on an owner that already committed in the current frame.
	ErrAlreadySuppressed = errors.New("owner is already suppressed at the configured limit")
	// ErrSuppressionUnbalanced reports a release on an owner whose nesting
	// count is already zero.
	ErrSuppressionUnbalanced = errors.New("suppression count is already zero")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid suppressor snapshot")
)

// Verdict is the outcome of dispatching one key against the suppression mask.
type Verdict string

const (
	// VerdictPass reports a key that reached the action layer.
	VerdictPass Verdict = "pass"
	// VerdictSuppressed reports an action key that was blocked while its owner
	// was composing.
	VerdictSuppressed Verdict = "suppressed"
)

// OwnerStat is the counter row of one registered owner.
type OwnerStat struct {
	Owner      string
	Pass       int
	Suppressed int
	Cancelled  int
	Rejected   int
}

// SuppressStats is the per-owner counter table in registration order together
// with the total nesting depth and the frame the table belongs to.
type SuppressStats struct {
	Owners []OwnerStat
	Depth  int
	Frame  int64
}

// ImeHotkeySuppressor holds the per-owner nesting counters, the fixed
// pass-through whitelist and the action hotkey set of one input layer.
type ImeHotkeySuppressor struct {
	mu sync.Mutex

	owners    []string
	whitelist []string
	actions   []string
	maxDepth  int
	frame     int64

	ownerIndex map[string]int
	states     []ownerState

	whitelistSet map[string]struct{}
	actionSet    map[string]struct{}
}

// ownerState is the mutable per-owner suppression bookkeeping.
type ownerState struct {
	depth      int
	committed  bool
	pass       int
	suppressed int
	cancelled  int
	rejected   int
}

// NewImeHotkeySuppressor registers the composition owners, fixes the
// pass-through whitelist and the nesting limit.
func NewImeHotkeySuppressor(owners []string, whitelist []string, maxDepth int) *ImeHotkeySuppressor {
	ownerIndex := make(map[string]int, len(owners))
	states := make([]ownerState, len(owners))
	for index, owner := range owners {
		ownerIndex[owner] = index
	}

	whitelistSet := make(map[string]struct{}, len(whitelist))
	for _, key := range whitelist {
		whitelistSet[key] = struct{}{}
	}

	return &ImeHotkeySuppressor{
		owners:       append([]string(nil), owners...),
		whitelist:    append([]string(nil), whitelist...),
		maxDepth:     maxDepth,
		ownerIndex:   ownerIndex,
		states:       states,
		whitelistSet: whitelistSet,
		actionSet:    map[string]struct{}{},
	}
}

// Push adds one nesting level of suppression for a registered owner.
func (s *ImeHotkeySuppressor) Push(owner string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := s.ownerIndex[owner]
	if !ok {
		return ErrOwnerUnknown
	}
	state := &s.states[index]
	if state.committed {
		return ErrAlreadySuppressed
	}
	if state.depth >= s.maxDepth {
		return ErrAlreadySuppressed
	}
	state.depth++
	return nil
}

// Pop releases one nesting level of suppression for a registered owner.
func (s *ImeHotkeySuppressor) Pop(owner string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := s.ownerIndex[owner]
	if !ok {
		return ErrOwnerUnknown
	}
	state := &s.states[index]
	if state.depth == 0 {
		return ErrSuppressionUnbalanced
	}
	state.depth--
	return nil
}

// Commit closes the composition of an owner and marks the owner as committed
// for the current frame.
func (s *ImeHotkeySuppressor) Commit(owner string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := s.ownerIndex[owner]
	if !ok {
		return ErrOwnerUnknown
	}
	state := &s.states[index]
	state.depth = 0
	state.committed = true
	return nil
}

// Suppressing reports whether an owner still holds at least one nesting level.
func (s *ImeHotkeySuppressor) Suppressing(owner string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := s.ownerIndex[owner]
	if !ok {
		return false, ErrOwnerUnknown
	}
	return s.states[index].depth > 0, nil
}

// Allow reports whether a key belongs to the fixed pass-through whitelist.
func (s *ImeHotkeySuppressor) Allow(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.whitelistSet[key]; !ok {
		return ErrKeyNotAllowed
	}
	return nil
}

// Deny registers a key as an action hotkey.
func (s *ImeHotkeySuppressor) Deny(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.actionSet[key]; ok {
		return nil
	}
	s.actionSet[key] = struct{}{}
	s.actions = append(s.actions, key)
	return nil
}

// Dispatch judges one key of an owner against the current suppression state.
func (s *ImeHotkeySuppressor) Dispatch(owner, key string) (Verdict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := s.ownerIndex[owner]
	if !ok {
		return "", ErrOwnerUnknown
	}
	state := &s.states[index]

	if state.depth > 0 {
		if _, whitelisted := s.whitelistSet[key]; whitelisted {
			state.pass++
			return VerdictPass, nil
		}
		if _, isAction := s.actionSet[key]; isAction {
			state.suppressed++
			state.rejected++
			return VerdictSuppressed, nil
		}
	}

	state.pass++
	return VerdictPass, nil
}

// CancelKey cancels the composition of an owner and reports whether a
// composition was actually cancelled.
func (s *ImeHotkeySuppressor) CancelKey(owner string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	index, ok := s.ownerIndex[owner]
	if !ok {
		return false, ErrOwnerUnknown
	}
	state := &s.states[index]
	if state.depth == 0 {
		return false, nil
	}
	state.depth = 0
	state.cancelled++
	return true, nil
}

// AdvanceFrame moves the suppressor to a later frame.
func (s *ImeHotkeySuppressor) AdvanceFrame(tick int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if tick <= s.frame {
		return nil
	}
	s.frame = tick
	for index := range s.states {
		s.states[index].committed = false
	}
	return nil
}

// Depth reports the total nesting depth across every registered owner.
func (s *ImeHotkeySuppressor) Depth() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	total := 0
	for index := range s.states {
		total += s.states[index].depth
	}
	return total
}

// snapshotVersion is the on-wire format version understood by Restore.
const snapshotVersion = 1

// snapshotOwner is the serialized form of one owner state.
type snapshotOwner struct {
	Owner      string `json:"owner"`
	Depth      int    `json:"depth"`
	Committed  bool   `json:"committed"`
	Pass       int    `json:"pass"`
	Suppressed int    `json:"suppressed"`
	Cancelled  int    `json:"cancelled"`
	Rejected   int    `json:"rejected"`
}

// snapshotData is the serialized form of the full suppressor state.
type snapshotData struct {
	Version   int             `json:"version"`
	Frame     int64           `json:"frame"`
	Owners    []snapshotOwner `json:"owners"`
	Whitelist []string        `json:"whitelist"`
	Actions   []string        `json:"actions"`
}

// Snapshot serializes the nesting counters, commit marks, frame number, action
// key set, whitelist and rejection receipts.
func (s *ImeHotkeySuppressor) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	payload := snapshotData{
		Version:   snapshotVersion,
		Frame:     s.frame,
		Owners:    make([]snapshotOwner, 0, len(s.owners)),
		Whitelist: append([]string(nil), s.whitelist...),
		Actions:   append([]string(nil), s.actions...),
	}
	for index, owner := range s.owners {
		state := &s.states[index]
		payload.Owners = append(payload.Owners, snapshotOwner{
			Owner:      owner,
			Depth:      state.depth,
			Committed:  state.committed,
			Pass:       state.pass,
			Suppressed: state.suppressed,
			Cancelled:  state.cancelled,
			Rejected:   state.rejected,
		})
	}

	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the suppressor state with the snapshot content.
func (s *ImeHotkeySuppressor) Restore(data []byte) error {
	var payload snapshotData
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if len(payload.Owners) != len(s.owners) {
		return ErrInvalidSnapshot
	}

	restoredStates := make([]ownerState, len(s.owners))
	seen := make(map[string]struct{}, len(payload.Owners))
	for _, row := range payload.Owners {
		index, ok := s.ownerIndex[row.Owner]
		if !ok {
			return ErrInvalidSnapshot
		}
		if _, duplicate := seen[row.Owner]; duplicate {
			return ErrInvalidSnapshot
		}
		seen[row.Owner] = struct{}{}
		if row.Depth < 0 || row.Depth > s.maxDepth {
			return ErrInvalidSnapshot
		}
		if row.Committed && row.Depth != 0 {
			return ErrInvalidSnapshot
		}
		if row.Pass < 0 || row.Suppressed < 0 || row.Cancelled < 0 || row.Rejected < 0 {
			return ErrInvalidSnapshot
		}
		restoredStates[index] = ownerState{
			depth:      row.Depth,
			committed:  row.Committed,
			pass:       row.Pass,
			suppressed: row.Suppressed,
			cancelled:  row.Cancelled,
			rejected:   row.Rejected,
		}
	}

	whitelist := append([]string(nil), payload.Whitelist...)
	whitelistSet := make(map[string]struct{}, len(whitelist))
	for _, key := range whitelist {
		whitelistSet[key] = struct{}{}
	}
	actions := append([]string(nil), payload.Actions...)
	actionSet := make(map[string]struct{}, len(actions))
	for _, key := range actions {
		if _, duplicate := actionSet[key]; duplicate {
			return ErrInvalidSnapshot
		}
		actionSet[key] = struct{}{}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.frame = payload.Frame
	s.states = restoredStates
	s.whitelist = whitelist
	s.whitelistSet = whitelistSet
	s.actions = actions
	s.actionSet = actionSet
	return nil
}

// Stats reports the per-owner counters in registration order.
func (s *ImeHotkeySuppressor) Stats() SuppressStats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := SuppressStats{
		Owners: make([]OwnerStat, 0, len(s.owners)),
		Frame:  s.frame,
	}
	for index, owner := range s.owners {
		state := &s.states[index]
		stats.Owners = append(stats.Owners, OwnerStat{
			Owner:      owner,
			Pass:       state.pass,
			Suppressed: state.suppressed,
			Cancelled:  state.cancelled,
			Rejected:   state.rejected,
		})
		stats.Depth += state.depth
	}
	return stats
}
