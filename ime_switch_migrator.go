package task

import (
	"errors"
	"sort"
	"sync"
	"unicode/utf8"
)

// Errors reported by the input-method switch migrator.
var (
	// ErrGenerationUnknown reports a generation number that was never issued.
	ErrGenerationUnknown = errors.New("ime generation is unknown")
	// ErrGenerationStale reports a generation that a switch already retired.
	ErrGenerationStale = errors.New("ime generation is stale")
	// ErrCarryLimit reports carry text that would push a buffer past its cap.
	ErrCarryLimit = errors.New("carry limit reached")
	// ErrSwitchBusy reports a second switch that arrived for an owner whose
	// switch was still being applied.
	ErrSwitchBusy = errors.New("owner switch is already in progress")
	// ErrCompositionEmpty reports a commit against an empty composition buffer.
	ErrCompositionEmpty = errors.New("composition buffer is empty")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid ime switch snapshot")
)

// carryLimit is the maximum number of runes a carried composition may add to
// one generation buffer.
const carryLimit = 32

// MigrateReport is the outcome of one input-method switch: the generation the
// owner leaves, the generation it enters and how many runes were carried or
// dropped while the buffer moved.
type MigrateReport struct {
	From    int
	To      int
	Carried int
	Dropped int
}

// GenerationView is the serialized form of one input-method generation.
type GenerationView struct {
	GenID   int
	ImeID   string
	Owner   string
	Buffer  string
	Valid   bool
	Carried int
}

// OwnerView is the serialized form of one owner's current generation.
type OwnerView struct {
	Owner  string
	Active int
}

// Snapshot is the restorable state of the migrator.
type Snapshot struct {
	Generations []GenerationView
	Owners      []OwnerView
	History     map[string][]string
	Watermark   int
}

// Stats summarizes the generations and carried text held by the migrator.
type Stats struct {
	Generations int
	Active      int
	Stale       int
	Carried     int
}

// generationState is the mutable in-memory record of one generation.
type generationState struct {
	id        int
	imeID     string
	owner     string
	buffer    string
	valid     bool
	carried   int
	carrySeen map[string]struct{}
}

// ImeSwitchMigrator keeps input-method generations, the composition buffer of
// each generation, the active generation of each owner, committed history and
// the invalidation watermark.
//
// Every exported method is safe for concurrent use. State transitions are
// guarded by a single mutex; switches for one owner additionally take a
// per-owner try-lock, so a switch overlapping another switch for the same
// owner fails fast with ErrSwitchBusy instead of mutating state twice.
type ImeSwitchMigrator struct {
	mu          sync.Mutex
	nextID      int
	generations map[int]*generationState
	ownerActive map[string]int
	history     map[string][]string
	watermark   int
	switchLocks map[string]*sync.Mutex
}

// NewImeSwitchMigrator creates an empty migrator.
func NewImeSwitchMigrator() *ImeSwitchMigrator {
	return &ImeSwitchMigrator{
		generations: map[int]*generationState{},
		ownerActive: map[string]int{},
		history:     map[string][]string{},
		switchLocks: map[string]*sync.Mutex{},
	}
}

// runeLength reports the number of Unicode runes in text.
func runeLength(text string) int {
	return utf8.RuneCountInString(text)
}

// allocIDLocked returns the next globally monotonic generation number.
// The caller must hold m.mu.
func (m *ImeSwitchMigrator) allocIDLocked() int {
	m.nextID++
	return m.nextID
}

// NewGeneration issues a fresh generation number for one input-method
// instance.
func (m *ImeSwitchMigrator) NewGeneration(imeID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	id := m.allocIDLocked()
	m.generations[id] = &generationState{
		id:        id,
		imeID:     imeID,
		valid:     true,
		carrySeen: map[string]struct{}{},
	}
	return id
}

// Switch retires the owner's current generation and binds a fresh generation
// for the given input-method instance. The pending composition of the retired
// generation is carried into the new generation exactly once. A carry that
// exceeds the limit aborts the whole switch, leaving the owner on the
// original generation with its buffer untouched.
func (m *ImeSwitchMigrator) Switch(owner, imeID string) (MigrateReport, error) {
	m.mu.Lock()
	ownerLock := m.switchLocks[owner]
	if ownerLock == nil {
		ownerLock = &sync.Mutex{}
		m.switchLocks[owner] = ownerLock
	}
	m.mu.Unlock()

	if !ownerLock.TryLock() {
		return MigrateReport{}, ErrSwitchBusy
	}
	defer ownerLock.Unlock()

	m.mu.Lock()
	defer m.mu.Unlock()
	return m.switchLocked(owner, imeID)
}

// switchLocked applies one atomic owner hand-over. The caller holds m.mu.
func (m *ImeSwitchMigrator) switchLocked(owner, imeID string) (MigrateReport, error) {
	from := m.ownerActive[owner]

	var previous *generationState
	if from != 0 {
		previous = m.generations[from]
	}

	carryText := ""
	carried := 0
	if previous != nil && previous.valid {
		carryText = previous.buffer
		carried = runeLength(carryText)
		if carried > carryLimit {
			return MigrateReport{}, ErrCarryLimit
		}
	}

	to := m.allocIDLocked()
	next := &generationState{
		id:        to,
		imeID:     imeID,
		owner:     owner,
		buffer:    carryText,
		valid:     true,
		carried:   carried,
		carrySeen: map[string]struct{}{},
	}
	if carried > 0 {
		next.carrySeen[carryText] = struct{}{}
	}
	m.generations[to] = next

	if previous != nil {
		previous.valid = false
		if from > m.watermark {
			m.watermark = from
		}
	}
	m.ownerActive[owner] = to

	return MigrateReport{From: from, To: to, Carried: carried, Dropped: 0}, nil
}

// Append adds text to the composition buffer of a live generation.
func (m *ImeSwitchMigrator) Append(genID int, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	gen, ok := m.generations[genID]
	if !ok {
		return ErrGenerationUnknown
	}
	if !gen.valid {
		return ErrGenerationStale
	}
	gen.buffer += text
	return nil
}

// Commit returns the composition buffer of a live generation, clears it and
// records the text in the owner's history exactly once per successful commit.
func (m *ImeSwitchMigrator) Commit(genID int) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	gen, ok := m.generations[genID]
	if !ok {
		return "", ErrGenerationUnknown
	}
	if !gen.valid {
		return "", ErrGenerationStale
	}
	if gen.buffer == "" {
		return "", ErrCompositionEmpty
	}

	text := gen.buffer
	gen.buffer = ""
	m.history[gen.owner] = append(m.history[gen.owner], text)
	return text, nil
}

// Active reports the generation currently bound to an owner.
func (m *ImeSwitchMigrator) Active(owner string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	id, ok := m.ownerActive[owner]
	if !ok {
		return 0, ErrGenerationUnknown
	}
	gen := m.generations[id]
	if gen == nil || !gen.valid {
		return 0, ErrGenerationUnknown
	}
	return id, nil
}

// Drop discards the composition buffer of a generation and reports how many
// runes were removed. Unknown and retired generations are no-ops returning 0
// and leave all state unchanged.
func (m *ImeSwitchMigrator) Drop(genID int) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	gen, ok := m.generations[genID]
	if !ok || !gen.valid {
		return 0
	}
	removed := runeLength(gen.buffer)
	gen.buffer = ""
	return removed
}

// Carry merges text into a generation buffer subject to the carry limit.
// Carrying the exact same text into the same generation again is idempotent
// and does not accumulate the carried rune count.
func (m *ImeSwitchMigrator) Carry(genID int, text string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	gen, ok := m.generations[genID]
	if !ok {
		return ErrGenerationUnknown
	}
	if !gen.valid {
		return ErrGenerationStale
	}
	if _, repeated := gen.carrySeen[text]; repeated {
		return nil
	}
	if runeLength(text) > carryLimit {
		return ErrCarryLimit
	}

	if gen.carrySeen == nil {
		gen.carrySeen = map[string]struct{}{}
	}
	gen.buffer += text
	gen.carried += runeLength(text)
	gen.carrySeen[text] = struct{}{}
	return nil
}

// History returns the committed texts of an owner in commit order. The
// returned slice is an independent copy.
func (m *ImeSwitchMigrator) History(owner string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	source := m.history[owner]
	if len(source) == 0 {
		return []string{}
	}
	return append([]string(nil), source...)
}

// Snapshot serializes the generations, owners, history and invalidation
// watermark. The returned value contains independent copies.
func (m *ImeSwitchMigrator) Snapshot() (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	generations := make([]GenerationView, 0, len(m.generations))
	for _, gen := range m.generations {
		generations = append(generations, GenerationView{
			GenID:   gen.id,
			ImeID:   gen.imeID,
			Owner:   gen.owner,
			Buffer:  gen.buffer,
			Valid:   gen.valid,
			Carried: gen.carried,
		})
	}
	sort.Slice(generations, func(i, j int) bool {
		return generations[i].GenID < generations[j].GenID
	})

	owners := make([]OwnerView, 0, len(m.ownerActive))
	for owner, active := range m.ownerActive {
		owners = append(owners, OwnerView{Owner: owner, Active: active})
	}
	sort.Slice(owners, func(i, j int) bool {
		return owners[i].Owner < owners[j].Owner
	})

	history := make(map[string][]string, len(m.history))
	for owner, texts := range m.history {
		history[owner] = append([]string(nil), texts...)
	}

	return Snapshot{
		Generations: generations,
		Owners:      owners,
		History:     history,
		Watermark:   m.watermark,
	}, nil
}

// Restore replaces the migrator state with snapshot content. A malformed
// snapshot returns ErrInvalidSnapshot without changing the migrator.
// Restoring the same snapshot repeatedly is idempotent, and the invalidation
// watermark never moves backwards.
func (m *ImeSwitchMigrator) Restore(snapshot Snapshot) error {
	if err := validateSnapshot(snapshot); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	generations := make(map[int]*generationState, len(snapshot.Generations))
	maxGenID := 0
	for _, view := range snapshot.Generations {
		if view.GenID > maxGenID {
			maxGenID = view.GenID
		}
		gen := &generationState{
			id:        view.GenID,
			imeID:     view.ImeID,
			owner:     view.Owner,
			buffer:    view.Buffer,
			valid:     view.Valid,
			carried:   view.Carried,
			carrySeen: map[string]struct{}{},
		}
		if view.Carried > 0 && runeLength(view.Buffer) == view.Carried {
			gen.carrySeen[view.Buffer] = struct{}{}
		}
		generations[view.GenID] = gen
	}

	owners := make(map[string]int, len(snapshot.Owners))
	for _, view := range snapshot.Owners {
		owners[view.Owner] = view.Active
	}

	history := make(map[string][]string, len(snapshot.History))
	for owner, texts := range snapshot.History {
		history[owner] = append([]string(nil), texts...)
	}

	m.generations = generations
	m.ownerActive = owners
	m.history = history
	if snapshot.Watermark > m.watermark {
		m.watermark = snapshot.Watermark
	}
	if maxGenID > m.nextID {
		m.nextID = maxGenID
	}
	if m.watermark > m.nextID {
		m.nextID = m.watermark
	}
	return nil
}

// validateSnapshot checks the structural invariants a restorable snapshot must
// satisfy.
func validateSnapshot(snapshot Snapshot) error {
	if snapshot.Watermark < 0 {
		return ErrInvalidSnapshot
	}

	seenGen := make(map[int]struct{}, len(snapshot.Generations))
	for _, view := range snapshot.Generations {
		if view.GenID <= 0 || view.Carried < 0 {
			return ErrInvalidSnapshot
		}
		if _, duplicate := seenGen[view.GenID]; duplicate {
			return ErrInvalidSnapshot
		}
		seenGen[view.GenID] = struct{}{}
	}

	for _, owner := range snapshot.Owners {
		if owner.Owner == "" || owner.Active <= 0 {
			return ErrInvalidSnapshot
		}
		view, ok := findGenerationView(snapshot.Generations, owner.Active)
		if !ok || !view.Valid || view.Owner != owner.Owner {
			return ErrInvalidSnapshot
		}
	}

	for owner := range snapshot.History {
		if owner == "" {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

func findGenerationView(views []GenerationView, genID int) (GenerationView, bool) {
	for _, view := range views {
		if view.GenID == genID {
			return view, true
		}
	}
	return GenerationView{}, false
}

// Stats summarizes generations by validity plus the carried rune total.
func (m *ImeSwitchMigrator) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()

	stats := Stats{Generations: len(m.generations)}
	for owner, active := range m.ownerActive {
		gen := m.generations[active]
		if gen != nil && gen.valid && gen.owner == owner {
			stats.Active++
		}
	}
	for _, gen := range m.generations {
		if !gen.valid {
			stats.Stale++
		}
		stats.Carried += gen.carried
	}
	return stats
}
