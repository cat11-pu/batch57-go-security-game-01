package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// SettingsRuntimeRollback keeps the player value, the committed value and the
// candidate value of every setting and applies a whole group only after the
// runtime check passed.
type SettingsRuntimeRollback struct {
	cfg RollbackConfig
}

// NewSettingsRuntimeRollback registers the settings and their frame budget.
func NewSettingsRuntimeRollback(cfg RollbackConfig) *SettingsRuntimeRollback {
	return &SettingsRuntimeRollback{cfg: cfg}
}

// Stage records a candidate value for one registered setting.
func (s *SettingsRuntimeRollback) Stage(key, value string) error {
	return errNotImplemented
}

// Validate runs the runtime check over the whole candidate group at tick.
func (s *SettingsRuntimeRollback) Validate(tick int64) (Verdict, error) {
	return VerdictNone, errNotImplemented
}

// Commit promotes a validated candidate group into the committed values.
func (s *SettingsRuntimeRollback) Commit() error {
	return errNotImplemented
}

// Rollback restores the effective values of the whole group.
func (s *SettingsRuntimeRollback) Rollback() (RollbackReport, error) {
	return RollbackReport{}, errNotImplemented
}

// Locked reports whether a rollback locked the module.
func (s *SettingsRuntimeRollback) Locked() bool {
	return false
}

// Effective reports the effective value of one setting.
func (s *SettingsRuntimeRollback) Effective(key string) (string, error) {
	return "", errNotImplemented
}

// UserValue reports the value the player picked for one setting.
func (s *SettingsRuntimeRollback) UserValue(key string) (string, error) {
	return "", errNotImplemented
}

// Reset clears the candidate group and the lock.
func (s *SettingsRuntimeRollback) Reset() error {
	return errNotImplemented
}

// Snapshot serializes the three values of every setting together with the lock
// and rollback markers.
func (s *SettingsRuntimeRollback) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the module state with the snapshot content.
func (s *SettingsRuntimeRollback) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the counters of one module.
func (s *SettingsRuntimeRollback) Stats() RollbackStats {
	return RollbackStats{}
}
