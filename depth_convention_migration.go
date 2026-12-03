package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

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

const snapshotVersion = 1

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

type depthConsumer struct {
	info ConsumerInfo
}

// DepthConventionMigration moves every registered depth consumer from one
// depth convention to another in dependency order, or rolls the whole scene
// back to the old convention.
type DepthConventionMigration struct {
	mu       sync.Mutex
	from     string
	to       string
	maxError float64
	stage    string
	steps    int
	order    map[string]*depthConsumer
}

// NewDepthConventionMigration creates a migration between two named depth
// conventions with an upper bound on the linear depth reconstruction error.
func NewDepthConventionMigration(from, to string, maxError float64) *DepthConventionMigration {
	if maxError < 0 {
		maxError = 0
	}
	return &DepthConventionMigration{
		from:     from,
		to:       to,
		maxError: maxError,
		stage:    StagePending,
		order:    make(map[string]*depthConsumer),
	}
}

func isSupportedKind(kind string) bool {
	switch kind {
	case KindMain, KindShadow, KindFog, KindPost, KindCache, KindRetired:
		return true
	default:
		return false
	}
}

// RegisterConsumer records one depth consumer and the consumers it depends on.
func (m *DepthConventionMigration) RegisterConsumer(id, kind string, dependsOn []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(id) == "" {
		return ErrUnknownConsumer
	}
	if existing, ok := m.order[id]; ok {
		if existing.info.Kind != kind {
			return ErrUnknownConsumer
		}
		// Registration is idempotent per kind: the first registration wins.
		return nil
	}
	if m.stage != StagePending && m.stage != StageRolledBack {
		return ErrMigrationIncomplete
	}

	deps := make([]string, 0, len(dependsOn))
	seen := make(map[string]struct{}, len(dependsOn))
	for _, dep := range dependsOn {
		if _, ok := seen[dep]; ok {
			continue
		}
		seen[dep] = struct{}{}
		deps = append(deps, dep)
	}

	m.order[id] = &depthConsumer{info: ConsumerInfo{
		ID:        id,
		Kind:      kind,
		DependsOn: deps,
		State:     ConsumerLegacy,
		CacheMark: initialCacheMark(kind),
	}}
	return nil
}

func initialCacheMark(kind string) string {
	if kind == KindCache {
		return CacheMarkLegacy
	}
	return ""
}

func cloneConsumerInfo(info ConsumerInfo) ConsumerInfo {
	info.DependsOn = append([]string(nil), info.DependsOn...)
	return info
}

// Consumers reports every registered consumer ordered by consumer number.
func (m *DepthConventionMigration) Consumers() []ConsumerInfo {
	m.mu.Lock()
	defer m.mu.Unlock()

	ids := m.idsLocked()
	out := make([]ConsumerInfo, 0, len(ids))
	for _, id := range ids {
		out = append(out, cloneConsumerInfo(m.order[id].info))
	}
	return out
}

func (m *DepthConventionMigration) idsLocked() []string {
	ids := make([]string, 0, len(m.order))
	for id := range m.order {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Plan returns the rewrite order: dependencies first, ties by consumer number.
func (m *DepthConventionMigration) Plan() ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.planLocked()
}

func (m *DepthConventionMigration) planLocked() ([]string, error) {
	if m.stage == StageFailed {
		return nil, ErrMigrationIncomplete
	}

	ids := m.idsLocked()
	indegree := make(map[string]int, len(ids))
	dependents := make(map[string][]string, len(ids))

	for _, id := range ids {
		indegree[id] = 0
	}
	for _, id := range ids {
		for _, dep := range m.order[id].info.DependsOn {
			if _, ok := m.order[dep]; !ok {
				return nil, ErrUnknownConsumer
			}
			indegree[id]++
			dependents[dep] = append(dependents[dep], id)
		}
	}

	emitted := make(map[string]bool, len(ids))
	order := make([]string, 0, len(ids))
	for len(order) < len(ids) {
		next := ""
		for _, id := range ids {
			if !emitted[id] && indegree[id] == 0 {
				next = id
				break
			}
		}
		if next == "" {
			return nil, ErrDependencyCycle
		}
		emitted[next] = true
		order = append(order, next)
		for _, id := range dependents[next] {
			indegree[id]--
		}
	}
	return order, nil
}

// ApplyNext switches exactly one consumer to the new convention.
func (m *DepthConventionMigration) ApplyNext() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	switch m.stage {
	case StageActive:
		return "", nil
	case StageFailed:
		return "", ErrMigrationIncomplete
	case StageValidating:
		return "", ErrMigrationIncomplete
	}

	order, err := m.planLocked()
	if err != nil {
		return "", err
	}

	next := ""
	for _, id := range order {
		if m.order[id].info.State != ConsumerMigrated {
			next = id
			break
		}
	}
	if next == "" {
		// A restored snapshot may already contain every rewritten consumer
		// without having entered the validating stage yet.
		m.stage = StageValidating
		return "", nil
	}

	c := m.order[next]
	if !isSupportedKind(c.info.Kind) {
		c.info.State = ConsumerUnsupported
		m.stage = StageFailed
		return "", ErrUnsupportedConsumer
	}

	c.info.State = ConsumerMigrated
	if c.info.Kind == KindCache {
		if m.cacheCanBeRemappedLocked(next) {
			c.info.CacheMark = CacheMarkRemapped
		} else {
			// A cache fed by a shadow map stores linear distances, and an
			// unknown convention pair cannot be safely remapped. Both cases
			// are represented by an explicit invalidation rather than by
			// sampling the texture under a half-switched convention.
			c.info.CacheMark = CacheMarkInvalid
		}
	}
	m.steps++

	fullyMigrated := true
	for _, id := range m.idsLocked() {
		if m.order[id].info.State != ConsumerMigrated {
			fullyMigrated = false
			break
		}
	}
	if fullyMigrated {
		m.stage = StageValidating
	} else {
		m.stage = StageMigrating
	}
	return next, nil
}

func (m *DepthConventionMigration) cacheCanBeRemappedLocked(id string) bool {
	if m.linearConsumerLocked(id, make(map[string]bool)) {
		return false
	}
	from, okFrom := normalizedDepthConvention(m.from)
	to, okTo := normalizedDepthConvention(m.to)
	if !okFrom || !okTo {
		return false
	}
	if from == to {
		return true
	}
	return (from == "clip" && to == "reversed") ||
		(from == "reversed" && to == "clip")
}

func (m *DepthConventionMigration) linearConsumerLocked(id string, visiting map[string]bool) bool {
	c, ok := m.order[id]
	if !ok || visiting[id] {
		return false
	}
	if c.info.Kind == KindShadow {
		return true
	}
	if c.info.Kind != KindCache {
		return false
	}
	visiting[id] = true
	defer delete(visiting, id)
	for _, dep := range c.info.DependsOn {
		if m.linearConsumerLocked(dep, visiting) {
			return true
		}
	}
	return false
}

func normalizedDepthConvention(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "clip", "standard", "normal", "forward":
		return "clip", true
	case "reversed", "reverse", "inverse", "inverted":
		return "reversed", true
	default:
		return "", false
	}
}

// Rollback returns the whole scene to the old convention.
func (m *DepthConventionMigration) Rollback() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, id := range m.idsLocked() {
		c := m.order[id]
		c.info.State = ConsumerLegacy
		if c.info.Kind == KindCache {
			c.info.CacheMark = CacheMarkLegacy
		} else {
			c.info.CacheMark = ""
		}
	}
	m.steps = 0
	m.stage = StageRolledBack
	return nil
}

// Status reports the current migration stage and progress.
func (m *DepthConventionMigration) Status() MigrationStatus {
	m.mu.Lock()
	defer m.mu.Unlock()

	migrated := m.migratedCountLocked()
	return MigrationStatus{
		Stage:     m.stage,
		From:      m.from,
		To:        m.to,
		Total:     len(m.order),
		Migrated:  migrated,
		Remaining: len(m.order) - migrated,
	}
}

func (m *DepthConventionMigration) migratedCountLocked() int {
	count := 0
	for _, c := range m.order {
		if c.info.State == ConsumerMigrated {
			count++
		}
	}
	return count
}

// RebuildLinearDepth rebuilds linear depth for one consumer from its stored
// depth samples and checks the result against the configured error bound.
func (m *DepthConventionMigration) RebuildLinearDepth(id string, values []float64) ([]float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.order[id]
	if !ok {
		return nil, ErrUnknownConsumer
	}
	if m.stage != StageActive {
		return nil, ErrMigrationIncomplete
	}
	if c.info.State == ConsumerUnsupported {
		return nil, ErrUnsupportedConsumer
	}
	if c.info.State != ConsumerMigrated {
		return nil, ErrMigrationIncomplete
	}

	if m.linearConsumerLocked(id, make(map[string]bool)) {
		// Shadow maps carry linear distances already. They must not be run
		// through the normalized clip-space inversion used for depth samples.
		out := make([]float64, len(values))
		for i, value := range values {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return nil, ErrLinearDepthMismatch
			}
			out[i] = value
		}
		return out, nil
	}

	from, okFrom := normalizedDepthConvention(m.from)
	to, okTo := normalizedDepthConvention(m.to)
	if !okFrom || !okTo {
		return nil, ErrLinearDepthMismatch
	}

	out := make([]float64, len(values))
	reversed := (from == "clip" && to == "reversed") || (from == "reversed" && to == "clip")
	for i, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, ErrLinearDepthMismatch
		}
		if value < -m.maxError || value > 1+m.maxError {
			return nil, ErrLinearDepthMismatch
		}
		if reversed {
			out[i] = 1 - value
		} else {
			out[i] = value
		}
	}
	return out, nil
}

// Validate confirms that every consumer has been rewritten and may activate
// the migration.
func (m *DepthConventionMigration) Validate() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.stage == StageActive {
		return nil
	}
	if m.stage != StageValidating {
		return ErrMigrationIncomplete
	}
	for _, id := range m.idsLocked() {
		c := m.order[id]
		if c.info.State != ConsumerMigrated {
			return ErrMigrationIncomplete
		}
		if c.info.Kind == KindCache {
			if c.info.CacheMark != CacheMarkRemapped && c.info.CacheMark != CacheMarkInvalid {
				return ErrMigrationIncomplete
			}
		}
	}
	m.stage = StageActive
	return nil
}

type snapshotConsumer struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	DependsOn []string `json:"dependsOn,omitempty"`
	State     string   `json:"state"`
	CacheMark string   `json:"cacheMark"`
}

type snapshotDocument struct {
	Version   int                `json:"version"`
	Stage     string             `json:"stage"`
	From      string             `json:"from"`
	To        string             `json:"to"`
	MaxError  float64            `json:"maxError"`
	Steps     int                `json:"steps"`
	Order     []string           `json:"order"`
	Consumers []snapshotConsumer `json:"consumers"`
}

// Snapshot serializes the migration stage, rewritten consumers and cached
// texture marks.
func (m *DepthConventionMigration) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ids := m.idsLocked()
	doc := snapshotDocument{
		Version:   snapshotVersion,
		Stage:     m.stage,
		From:      m.from,
		To:        m.to,
		MaxError:  m.maxError,
		Steps:     m.steps,
		Order:     ids,
		Consumers: make([]snapshotConsumer, 0, len(ids)),
	}
	for _, id := range ids {
		c := m.order[id]
		doc.Consumers = append(doc.Consumers, snapshotConsumer{
			ID:        c.info.ID,
			Kind:      c.info.Kind,
			DependsOn: append([]string(nil), c.info.DependsOn...),
			State:     c.info.State,
			CacheMark: c.info.CacheMark,
		})
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func validStage(stage string) bool {
	switch stage {
	case StagePending, StageMigrating, StageValidating, StageActive, StageRolledBack, StageFailed:
		return true
	default:
		return false
	}
}

func validConsumerState(state string) bool {
	switch state {
	case ConsumerLegacy, ConsumerMigrated, ConsumerUnsupported:
		return true
	default:
		return false
	}
}

func validCacheMark(mark string) bool {
	switch mark {
	case "", CacheMarkLegacy, CacheMarkRemapped, CacheMarkInvalid:
		return true
	default:
		return false
	}
}

func validateSnapshotDocument(doc snapshotDocument) error {
	if doc.Version != snapshotVersion || !validStage(doc.Stage) || doc.Steps < 0 {
		return ErrInvalidSnapshot
	}
	if math.IsNaN(doc.MaxError) || math.IsInf(doc.MaxError, 0) || doc.MaxError < 0 {
		return ErrInvalidSnapshot
	}
	if len(doc.Order) != len(doc.Consumers) {
		return ErrInvalidSnapshot
	}

	orderIDs := make(map[string]bool, len(doc.Order))
	for _, id := range doc.Order {
		if id == "" || orderIDs[id] {
			return ErrInvalidSnapshot
		}
		orderIDs[id] = true
	}

	consumerIDs := make(map[string]bool, len(doc.Consumers))
	migrated := 0
	unsupported := 0
	for _, c := range doc.Consumers {
		if c.ID == "" || c.Kind == "" || consumerIDs[c.ID] || !validConsumerState(c.State) || !validCacheMark(c.CacheMark) {
			return ErrInvalidSnapshot
		}
		consumerIDs[c.ID] = true
		if c.State == ConsumerMigrated {
			migrated++
		}
		if c.State == ConsumerUnsupported {
			unsupported++
		}
		if c.Kind == KindCache {
			if c.CacheMark == "" {
				return ErrInvalidSnapshot
			}
		} else if c.CacheMark != "" {
			return ErrInvalidSnapshot
		}
	}
	for _, id := range doc.Order {
		if !consumerIDs[id] {
			return ErrInvalidSnapshot
		}
	}

	switch doc.Stage {
	case StagePending, StageRolledBack:
		if migrated != 0 || unsupported != 0 || doc.Steps != 0 {
			return ErrInvalidSnapshot
		}
		for _, c := range doc.Consumers {
			if c.State != ConsumerLegacy || (c.Kind == KindCache && c.CacheMark != CacheMarkLegacy) {
				return ErrInvalidSnapshot
			}
		}
	case StageActive, StageValidating:
		if migrated != len(doc.Consumers) || unsupported != 0 {
			return ErrInvalidSnapshot
		}
		for _, c := range doc.Consumers {
			if c.Kind == KindCache && c.CacheMark == CacheMarkLegacy {
				return ErrInvalidSnapshot
			}
		}
	case StageFailed:
		if unsupported == 0 {
			return ErrInvalidSnapshot
		}
	case StageMigrating:
		if migrated == 0 || migrated == len(doc.Consumers) {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

// Restore replaces the migration state with snapshot content.
func (m *DepthConventionMigration) Restore(data []byte) error {
	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshotDocument(doc); err != nil {
		return ErrInvalidSnapshot
	}

	next := make(map[string]*depthConsumer, len(doc.Consumers))
	for _, c := range doc.Consumers {
		deps := append([]string(nil), c.DependsOn...)
		next[c.ID] = &depthConsumer{info: ConsumerInfo{
			ID:        c.ID,
			Kind:      c.Kind,
			DependsOn: deps,
			State:     c.State,
			CacheMark: c.CacheMark,
		}}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.from = doc.From
	m.to = doc.To
	m.maxError = doc.MaxError
	m.stage = doc.Stage
	m.steps = doc.Steps
	m.order = next
	return nil
}

// Stats summarizes consumers and cached texture marks.
func (m *DepthConventionMigration) Stats() MigrationStats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := MigrationStats{Consumers: len(m.order), Steps: m.steps}
	for _, c := range m.order {
		switch c.info.State {
		case ConsumerMigrated:
			stats.Migrated++
		case ConsumerLegacy:
			stats.Legacy++
		}
		if !isSupportedKind(c.info.Kind) {
			// Unsupported kinds remain visible in stats even after a rollback
			// has returned their consumer state to the old convention.
			stats.Unsupported++
		}
		switch c.info.CacheMark {
		case CacheMarkRemapped:
			stats.RemappedCaches++
		case CacheMarkInvalid:
			stats.InvalidCaches++
		}
	}
	return stats
}
