package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrUnknownConsumer reports an unknown consumer number, a blank consumer
	// number, or a re-registration of an existing number under another kind.
	ErrUnknownConsumer = errors.New("unknown depth consumer")
	// ErrUnsupportedConsumer reports a consumer whose kind cannot be switched
	// to the target depth convention.
	ErrUnsupportedConsumer = errors.New("unsupported depth consumer kind")
	// ErrDependencyCycle reports that the registered consumers depend on each
	// other in a cycle, so no rewrite order exists.
	ErrDependencyCycle = errors.New("depth consumer dependency cycle")
	// ErrMigrationIncomplete reports that a migration step is requested before
	// the whole scene has been rewritten, or that a broken pass has to be
	// rolled back before it can be planned again.
	ErrMigrationIncomplete = errors.New("depth convention migration is incomplete")
	// ErrLinearDepthMismatch reports a linear depth reconstruction that drifts
	// past the configured error bound, or a cached texture whose stored depth
	// convention makes such a reconstruction impossible.
	ErrLinearDepthMismatch = errors.New("linear depth reconstruction exceeds the allowed error")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid depth convention migration snapshot")
)

// Migration stages. A migration starts pending, advances one consumer at a
// time while migrating, waits for validation, and ends either active or
// rolled back. A consumer kind that cannot be rewritten stops the pass in the
// failed stage until an explicit rollback.
const (
	StagePending    = "pending"
	StageMigrating  = "migrating"
	StageValidating = "validating"
	StageActive     = "active"
	StageRolledBack = "rolledback"
	StageFailed     = "failed"
)

// Consumer states. Every consumer starts on the old convention; a rewritten
// consumer carries the new convention, and a rejected kind is reported as
// unsupported until the scene is rolled back.
const (
	ConsumerLegacy      = "legacy"
	ConsumerMigrated    = "migrated"
	ConsumerUnsupported = "unsupported"
)

// Consumer kinds recognized by the migration. Main, fog and post sample clip
// space depth; shadow holds linear distances in its shadow map; cache is a
// cached depth texture; retired is a torn down stage that still feeds a cached
// texture and must be registered before the pass.
const (
	KindMain    = "main"
	KindShadow  = "shadow"
	KindFog     = "fog"
	KindPost    = "post"
	KindCache   = "cache"
	KindRetired = "retired"
)

// Marks carried by a cached depth texture.
const (
	CacheMarkLegacy   = "legacy"
	CacheMarkRemapped = "remapped"
	CacheMarkInvalid  = "invalid"
)

// ConsumerInfo is one registered depth consumer as reported to callers.
type ConsumerInfo struct {
	ID        string
	Kind      string
	DependsOn []string
	State     string
	CacheMark string
}

// MigrationStatus describes the current stage and how far the pass has moved.
type MigrationStatus struct {
	Stage     string
	From      string
	To        string
	Total     int
	Migrated  int
	Remaining int
}

// MigrationStats summarizes consumers and cached texture marks.
type MigrationStats struct {
	Consumers      int
	Migrated       int
	Legacy         int
	Unsupported    int
	RemappedCaches int
	InvalidCaches  int
	Steps          int
}

// DepthConventionMigration moves every registered depth consumer from one
// depth convention to another in dependency order, or rolls the whole scene
// back to the old convention.
type DepthConventionMigration struct {
	mu       sync.Mutex
	from     string
	to       string
	maxError float64
}

// NewDepthConventionMigration creates a migration between two named depth
// conventions with an upper bound on the linear depth reconstruction error.
func NewDepthConventionMigration(from, to string, maxError float64) *DepthConventionMigration {
	return &DepthConventionMigration{from: from, to: to, maxError: maxError}
}

// RegisterConsumer records one depth consumer and the consumers it depends on.
func (m *DepthConventionMigration) RegisterConsumer(id, kind string, dependsOn []string) error {
	return errNotImplemented
}

// Consumers reports every registered consumer ordered by consumer number.
func (m *DepthConventionMigration) Consumers() []ConsumerInfo {
	return nil
}

// Plan returns the rewrite order: dependencies first, ties by consumer number.
func (m *DepthConventionMigration) Plan() ([]string, error) {
	return nil, errNotImplemented
}

// ApplyNext switches exactly one consumer to the new convention.
func (m *DepthConventionMigration) ApplyNext() (string, error) {
	return "", errNotImplemented
}

// Rollback returns the whole scene to the old convention.
func (m *DepthConventionMigration) Rollback() error {
	return errNotImplemented
}

// Status reports the current migration stage and progress.
func (m *DepthConventionMigration) Status() MigrationStatus {
	return MigrationStatus{}
}

// RebuildLinearDepth rebuilds linear depth for one consumer from its stored
// depth samples and checks the result against the configured error bound.
func (m *DepthConventionMigration) RebuildLinearDepth(id string, values []float64) ([]float64, error) {
	return nil, errNotImplemented
}

// Validate confirms that every consumer has been rewritten and may activate
// the migration.
func (m *DepthConventionMigration) Validate() error {
	return errNotImplemented
}

// Snapshot serializes the migration stage, rewritten consumers and cached
// texture marks.
func (m *DepthConventionMigration) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the migration state with snapshot content.
func (m *DepthConventionMigration) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes consumers and cached texture marks.
func (m *DepthConventionMigration) Stats() MigrationStats {
	return MigrationStats{}
}
