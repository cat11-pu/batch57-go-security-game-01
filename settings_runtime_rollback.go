package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

var (
	// ErrStagedEmpty reports that an application has no staged candidate.
	ErrStagedEmpty = errors.New("no staged settings")
	// ErrValidationFailed reports an unknown setting, an illegal value, or an
	// apply attempt whose candidate has not passed the runtime check.
	ErrValidationFailed = errors.New("settings validation failed")
	// ErrAlreadyCommitted reports a second commit of the same application.
	ErrAlreadyCommitted = errors.New("settings already committed")
	// ErrRollbackLimit reports a second rollback inside one application.
	ErrRollbackLimit = errors.New("rollback limit reached")
	// ErrLocked reports an application entry while settings are locked after a
	// rollback.
	ErrLocked = errors.New("settings are locked")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid settings snapshot")
)

// Verdict is the outcome of one runtime check over a whole candidate group.
type Verdict string

const (
	// VerdictNone means no runtime check has produced an outcome yet.
	VerdictNone Verdict = ""
	// VerdictPass means the candidate group fits the runtime frame budget.
	VerdictPass Verdict = "pass"
	// VerdictFail means the candidate group exceeds the runtime frame budget.
	VerdictFail Verdict = "fail"
)

// SettingEntry is one registered setting with its default value, the values a
// player may pick, and the runtime cost each value adds to a frame.
type SettingEntry struct {
	Key     string
	Default string
	Values  []string
	Costs   map[string]int
}

// RollbackConfig registers the settings of one module and the frame budget the
// runtime check compares against.
type RollbackConfig struct {
	Entries     []SettingEntry
	FrameBudget int
}

// RollbackReport describes one completed rollback of an application.
type RollbackReport struct {
	RolledBack int
	Keys       []string
	Locked     bool
}

// RollbackStats counts the application steps handled by one module.
type RollbackStats struct {
	Staged    int
	Passed    int
	Failed    int
	Committed int
	Rollbacks int
	Locks     int
	Resets    int
}

type settingDefinition struct {
	defaultValue string
	values       map[string]struct{}
	costs        map[string]int
}

type settingState struct {
	// user is the player's last committed choice.
	user string
	// committed is the last value accepted by the runtime check.
	committed string
	// candidate is only meaningful while candidateActive is true.
	candidate string
}

// SettingsRuntimeRollback keeps the player value, the committed value and the
// candidate value of every setting and applies a whole group only after the
// runtime check passed.
type SettingsRuntimeRollback struct {
	mu sync.Mutex

	frameBudget int64
	definitions map[string]settingDefinition
	order       []string
	states      map[string]*settingState

	candidateActive bool
	locked          bool
	rollbackUsed    bool
	validated       bool
	verdict         Verdict
	roundCommitted  bool
	stats           RollbackStats
}

// NewSettingsRuntimeRollback registers the settings and their frame budget.
func NewSettingsRuntimeRollback(cfg RollbackConfig) *SettingsRuntimeRollback {
	s := &SettingsRuntimeRollback{
		frameBudget: int64(cfg.FrameBudget),
		definitions: make(map[string]settingDefinition, len(cfg.Entries)),
		states:      make(map[string]*settingState, len(cfg.Entries)),
	}

	for _, entry := range cfg.Entries {
		values := make(map[string]struct{}, len(entry.Values))
		for _, value := range entry.Values {
			values[value] = struct{}{}
		}
		costs := make(map[string]int, len(entry.Costs))
		for value, cost := range entry.Costs {
			costs[value] = cost
		}

		s.definitions[entry.Key] = settingDefinition{
			defaultValue: entry.Default,
			values:       values,
			costs:        costs,
		}
		if _, exists := s.states[entry.Key]; !exists {
			s.order = append(s.order, entry.Key)
		}
		s.states[entry.Key] = &settingState{
			user:      entry.Default,
			committed: entry.Default,
		}
	}

	return s
}

// Stage records a candidate value for one registered setting.
func (s *SettingsRuntimeRollback) Stage(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.locked {
		return ErrLocked
	}
	definition, ok := s.definitions[key]
	if !ok {
		return ErrValidationFailed
	}
	if _, ok := definition.values[value]; !ok {
		return ErrValidationFailed
	}

	if !s.candidateActive {
		for _, stagedKey := range s.order {
			state := s.states[stagedKey]
			state.candidate = state.committed
		}
		s.candidateActive = true
		s.roundCommitted = false
		s.rollbackUsed = false
	}

	s.states[key].candidate = value
	s.validated = false
	s.verdict = VerdictNone
	s.stats.Staged++
	return nil
}

// Validate runs the runtime check over the whole candidate group at tick.
func (s *SettingsRuntimeRollback) Validate(tick int64) (Verdict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.locked {
		return VerdictNone, ErrLocked
	}
	if !s.candidateActive {
		return VerdictNone, ErrStagedEmpty
	}

	// The check is a deterministic function of the complete candidate group.
	// In particular, repeated checks at the same tick cannot drift.
	_ = tick
	var total int64
	for _, key := range s.order {
		state := s.states[key]
		cost := s.definitions[key].costs[state.candidate]
		total += int64(cost)
	}

	verdict := VerdictPass
	if total > s.frameBudget {
		verdict = VerdictFail
	}
	s.verdict = verdict
	s.validated = true
	if verdict == VerdictPass {
		s.stats.Passed++
	} else {
		s.stats.Failed++
	}
	return verdict, nil
}

// Commit promotes a validated candidate group into the committed values.
func (s *SettingsRuntimeRollback) Commit() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.locked {
		return ErrLocked
	}
	if s.roundCommitted {
		return ErrAlreadyCommitted
	}
	if !s.candidateActive {
		return ErrStagedEmpty
	}
	if !s.validated || s.verdict != VerdictPass {
		return ErrValidationFailed
	}

	for _, key := range s.order {
		state := s.states[key]
		state.committed = state.candidate
		state.user = state.candidate
	}
	s.candidateActive = false
	s.validated = false
	s.verdict = VerdictNone
	s.rollbackUsed = false
	s.locked = false
	s.roundCommitted = true
	s.stats.Committed++
	return nil
}

// Rollback restores the effective values of the whole group.
func (s *SettingsRuntimeRollback) Rollback() (RollbackReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.locked || s.rollbackUsed {
		return RollbackReport{}, ErrRollbackLimit
	}
	if !s.candidateActive {
		return RollbackReport{}, ErrStagedEmpty
	}

	for _, key := range s.order {
		state := s.states[key]
		state.candidate = state.committed
	}
	s.candidateActive = false
	s.validated = false
	s.verdict = VerdictNone
	s.locked = true
	s.rollbackUsed = true
	s.roundCommitted = false
	s.stats.Rollbacks++
	s.stats.Locks++

	keys := make([]string, len(s.order))
	copy(keys, s.order)
	return RollbackReport{
		RolledBack: len(keys),
		Keys:       keys,
		Locked:     true,
	}, nil
}

// Locked reports whether a rollback locked the module.
func (s *SettingsRuntimeRollback) Locked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.locked
}

// Effective reports the effective value of one setting.
func (s *SettingsRuntimeRollback) Effective(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, ok := s.states[key]
	if !ok {
		return "", ErrValidationFailed
	}
	if s.candidateActive {
		return state.candidate, nil
	}
	return state.committed, nil
}

// UserValue reports the value the player picked for one setting.
func (s *SettingsRuntimeRollback) UserValue(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, ok := s.states[key]
	if !ok {
		return "", ErrValidationFailed
	}
	return state.user, nil
}

// Reset clears the candidate group and the lock.
func (s *SettingsRuntimeRollback) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, key := range s.order {
		state := s.states[key]
		state.candidate = state.committed
	}
	s.candidateActive = false
	s.locked = false
	s.rollbackUsed = false
	s.validated = false
	s.verdict = VerdictNone
	s.roundCommitted = false
	s.stats.Resets++
	return nil
}

const snapshotVersion = 1

type settingsSnapshot struct {
	Version         int                     `json:"version"`
	Entries         []settingsSnapshotEntry `json:"entries"`
	CandidateActive bool                    `json:"candidate_active"`
	Locked          bool                    `json:"locked"`
	RollbackUsed    bool                    `json:"rollback_used"`
	Validated       bool                    `json:"validated"`
	Verdict         Verdict                 `json:"verdict"`
	RoundCommitted  bool                    `json:"round_committed"`
	Stats           RollbackStats           `json:"stats"`
}

type settingsSnapshotEntry struct {
	Key       string  `json:"key"`
	User      string  `json:"user"`
	Committed string  `json:"committed"`
	Candidate *string `json:"candidate,omitempty"`
}

// Snapshot serializes the three values of every setting together with the lock
// and rollback markers.
func (s *SettingsRuntimeRollback) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := settingsSnapshot{
		Version:         snapshotVersion,
		Entries:         make([]settingsSnapshotEntry, 0, len(s.order)),
		CandidateActive: s.candidateActive,
		Locked:          s.locked,
		RollbackUsed:    s.rollbackUsed,
		Validated:       s.validated,
		Verdict:         s.verdict,
		RoundCommitted:  s.roundCommitted,
		Stats:           s.stats,
	}
	for _, key := range s.order {
		state := s.states[key]
		entry := settingsSnapshotEntry{
			Key:       key,
			User:      state.user,
			Committed: state.committed,
		}
		if s.candidateActive {
			candidate := state.candidate
			entry.Candidate = &candidate
		}
		snapshot.Entries = append(snapshot.Entries, entry)
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the module state with the snapshot content.
func (s *SettingsRuntimeRollback) Restore(data []byte) error {
	var snapshot settingsSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrInvalidSnapshot
	}

	if err := s.validateSnapshot(snapshot); err != nil {
		return err
	}

	states := make(map[string]*settingState, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		candidate := entry.Committed
		if entry.Candidate != nil {
			candidate = *entry.Candidate
		}
		states[entry.Key] = &settingState{
			user:      entry.User,
			committed: entry.Committed,
			candidate: candidate,
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.states = states
	s.candidateActive = snapshot.CandidateActive
	s.locked = snapshot.Locked
	s.rollbackUsed = snapshot.RollbackUsed
	s.validated = snapshot.Validated
	s.verdict = snapshot.Verdict
	s.roundCommitted = snapshot.RoundCommitted
	s.stats = snapshot.Stats
	return nil
}

func (s *SettingsRuntimeRollback) validateSnapshot(snapshot settingsSnapshot) error {
	if snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if len(snapshot.Entries) != len(s.order) {
		return ErrInvalidSnapshot
	}

	if snapshot.Validated {
		if !snapshot.CandidateActive || snapshot.Verdict != VerdictPass && snapshot.Verdict != VerdictFail {
			return ErrInvalidSnapshot
		}
	} else if snapshot.Verdict != VerdictNone {
		return ErrInvalidSnapshot
	}
	if snapshot.CandidateActive {
		if snapshot.Locked || snapshot.RoundCommitted {
			return ErrInvalidSnapshot
		}
	}
	if snapshot.Locked && !snapshot.RollbackUsed {
		return ErrInvalidSnapshot
	}
	if snapshot.RollbackUsed && !snapshot.Locked {
		return ErrInvalidSnapshot
	}
	if snapshot.RoundCommitted && (snapshot.CandidateActive || snapshot.Locked) {
		return ErrInvalidSnapshot
	}
	if snapshot.Locked && (snapshot.Stats.Rollbacks < 1 || snapshot.Stats.Locks < 1) {
		return ErrInvalidSnapshot
	}
	if snapshot.Stats.Staged < 0 || snapshot.Stats.Passed < 0 || snapshot.Stats.Failed < 0 ||
		snapshot.Stats.Committed < 0 || snapshot.Stats.Rollbacks < 0 ||
		snapshot.Stats.Locks < 0 || snapshot.Stats.Resets < 0 {
		return ErrInvalidSnapshot
	}

	seen := make(map[string]struct{}, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		definition, ok := s.definitions[entry.Key]
		if !ok {
			return ErrInvalidSnapshot
		}
		if _, duplicate := seen[entry.Key]; duplicate {
			return ErrInvalidSnapshot
		}
		seen[entry.Key] = struct{}{}
		if !snapshotValueAllowed(definition, entry.User) || !snapshotValueAllowed(definition, entry.Committed) {
			return ErrInvalidSnapshot
		}

		if snapshot.CandidateActive {
			if entry.Candidate == nil || !snapshotValueAllowed(definition, *entry.Candidate) {
				return ErrInvalidSnapshot
			}
		} else if entry.Candidate != nil {
			return ErrInvalidSnapshot
		}
	}
	if len(seen) != len(s.order) {
		return ErrInvalidSnapshot
	}
	return nil
}

func snapshotValueAllowed(definition settingDefinition, value string) bool {
	if value == definition.defaultValue {
		return true
	}
	_, ok := definition.values[value]
	return ok
}

// Stats reports the counters of one module.
func (s *SettingsRuntimeRollback) Stats() RollbackStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}
