// Package task holds a seed energy scheduler for a coverage guided fuzzing
// run. Every corpus seed carries an energy budget: a run that reaches new
// coverage replenishes the budget, a run that stays on known edges decays it
// by a fixed step, and a seed whose budget reaches zero leaves the active set.
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

var (
	// ErrSeedNotFound reports an unknown seed identifier.
	ErrSeedNotFound = errors.New("seed not found")
	// ErrDuplicateSeed reports a repeated seed identifier or a repeated input
	// hash.
	ErrDuplicateSeed = errors.New("duplicate seed")
	// ErrNoActiveSeed reports a pick with no seed left in the active set.
	ErrNoActiveSeed = errors.New("no active seed")
	// ErrEnergyLimit reports a non positive energy limit.
	ErrEnergyLimit = errors.New("energy limit must be positive")
	// ErrDecayRange reports a decay step that is not positive or that exceeds
	// the energy limit.
	ErrDecayRange = errors.New("decay step out of range")
	// ErrRunUnknown reports a run that cannot be settled: unknown, repeated,
	// negative or aimed at a seed that already left the active set.
	ErrRunUnknown = errors.New("run cannot be settled")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid scheduler snapshot")
	// ErrInvalidSeed reports a blank seed identifier or a blank input hash.
	ErrInvalidSeed = errors.New("invalid seed identity")
)

// Seed states. A seed joins as active and ends as retired once its energy
// reaches zero or it is retired explicitly.
const (
	SeedStateActive  = "active"
	SeedStateRetired = "retired"
)

const (
	auditActionPick   = "pick"
	auditActionSettle = "settle"
	snapshotVersion   = 1
)

// Config carries the hard energy budget of one scheduler.
type Config struct {
	// MaxEnergy is the upper bound of the energy of every seed.
	MaxEnergy int
	// Decay is the fixed step subtracted when a run reaches no new coverage.
	Decay int
}

// SeedView is the outward view of one seed.
type SeedView struct {
	ID        string
	InputHash string
	Energy    int
	State     string
	JoinSeq   int
	Runs      int
	Covered   int
}

// BucketView is one energy band of the scheduler. Low and High are the
// inclusive energy bounds of the band, Members are the seed identifiers in
// join order and Count is their number.
type BucketView struct {
	Label   string
	Low     int
	High    int
	Members []string
	Count   int
}

// SchedulerStats summarizes seeds, picks and settlements.
type SchedulerStats struct {
	Seeds        int
	Active       int
	Retired      int
	Picks        int
	Settlements  int
	AuditRecords int
	Coverage     int
}

type seedRecord struct {
	id        string
	inputHash string
	energy    int
	state     string
	joinSeq   int
	runs      int
	covered   int
}

type auditRecord struct {
	Seq          int    `json:"seq"`
	Action       string `json:"action"`
	SeedID       string `json:"seed_id"`
	RunID        string `json:"run_id,omitempty"`
	PickOrder    int    `json:"pick_order,omitempty"`
	EnergyBefore int    `json:"energy_before"`
	EnergyAfter  int    `json:"energy_after"`
	NewEdges     int    `json:"new_edges,omitempty"`
}

type snapshotSeed struct {
	ID        string `json:"id"`
	InputHash string `json:"input_hash"`
	Energy    int    `json:"energy"`
	State     string `json:"state"`
	JoinSeq   int    `json:"join_seq"`
	Runs      int    `json:"runs"`
	Covered   int    `json:"covered"`
}

type schedulerSnapshot struct {
	Version     int            `json:"version"`
	NextJoinSeq int            `json:"next_join_seq"`
	Picks       int            `json:"picks"`
	Seeds       []snapshotSeed `json:"seeds"`
	SettledRuns []string       `json:"settled_runs"`
	AuditTail   []auditRecord  `json:"audit_tail"`
}

// SeedEnergyScheduler keeps the energy budget of every corpus seed and picks
// the next seed to execute in a deterministic order.
type SeedEnergyScheduler struct {
	mu sync.RWMutex

	maxEnergy int
	decay     int

	nextJoinSeq int
	seeds       map[string]*seedRecord
	order       []string
	hashes      map[string]string

	settledRuns  map[string]struct{}
	settledOrder []string
	picks        int
	audit        []auditRecord
}

// NewSeedEnergyScheduler builds a scheduler with the given hard budget.
func NewSeedEnergyScheduler(cfg Config) *SeedEnergyScheduler {
	return &SeedEnergyScheduler{
		maxEnergy:   cfg.MaxEnergy,
		decay:       cfg.Decay,
		nextJoinSeq: 1,
		seeds:       make(map[string]*seedRecord),
		hashes:      make(map[string]string),
		settledRuns: make(map[string]struct{}),
	}
}

// AddSeed registers one seed together with its full input hash.
func (s *SeedEnergyScheduler) AddSeed(id, inputHash string) error {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(inputHash) == "" {
		return ErrInvalidSeed
	}

	normalizedHash := normalizeHash(inputHash)

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.seeds[id]; ok {
		return ErrDuplicateSeed
	}
	if _, ok := s.hashes[normalizedHash]; ok {
		return ErrDuplicateSeed
	}

	seed := &seedRecord{
		id:        id,
		inputHash: inputHash,
		energy:    s.maxEnergy,
		state:     SeedStateActive,
		joinSeq:   s.nextJoinSeq,
	}
	s.nextJoinSeq++
	s.seeds[id] = seed
	s.hashes[normalizedHash] = id
	s.order = append(s.order, id)
	return nil
}

// RecordRun settles one execution of a seed and returns the energy of the
// seed after the settlement.
func (s *SeedEnergyScheduler) RecordRun(runID, seedID string, newEdges int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	seed, ok := s.seeds[seedID]
	if !ok {
		return 0, ErrSeedNotFound
	}
	if newEdges < 0 {
		return 0, ErrRunUnknown
	}
	if _, ok := s.settledRuns[runID]; ok {
		return 0, ErrRunUnknown
	}
	if seed.state != SeedStateActive {
		return 0, ErrRunUnknown
	}

	before := seed.energy
	after := before
	if newEdges > 0 {
		if newEdges > s.maxEnergy-after {
			after = s.maxEnergy
		} else {
			after += newEdges
		}
	} else {
		if s.decay >= before {
			after = 0
		} else {
			after = before - s.decay
		}
	}

	seed.energy = after
	seed.runs++
	seed.covered += newEdges
	if after == 0 {
		seed.state = SeedStateRetired
	}

	s.settledRuns[runID] = struct{}{}
	s.settledOrder = append(s.settledOrder, runID)
	s.appendAudit(auditRecord{
		Action:       auditActionSettle,
		SeedID:       seedID,
		RunID:        runID,
		EnergyBefore: before,
		EnergyAfter:  after,
		NewEdges:     newEdges,
	})
	return after, nil
}

// Energy reports the energy of a seed and whether the identifier is known.
func (s *SeedEnergyScheduler) Energy(seedID string) (int, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	seed, ok := s.seeds[seedID]
	if !ok {
		return 0, false
	}
	return seed.energy, true
}

// Pick returns the next seed to execute without consuming any energy.
func (s *SeedEnergyScheduler) Pick() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var best *seedRecord
	for _, id := range s.order {
		seed := s.seeds[id]
		if seed.state != SeedStateActive {
			continue
		}
		if best == nil || betterSeed(seed, best) {
			best = seed
		}
	}
	if best == nil {
		return "", ErrNoActiveSeed
	}

	s.picks++
	s.appendAudit(auditRecord{
		Action:       auditActionPick,
		SeedID:       best.id,
		PickOrder:    s.picks,
		EnergyBefore: best.energy,
		EnergyAfter:  best.energy,
	})
	return best.id, nil
}

// Retire removes a seed from the active set and clears its energy.
func (s *SeedEnergyScheduler) Retire(seedID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	seed, ok := s.seeds[seedID]
	if !ok {
		return ErrSeedNotFound
	}
	if seed.state == SeedStateRetired {
		return nil
	}
	seed.energy = 0
	seed.state = SeedStateRetired
	return nil
}

// Active lists the identifiers that still take part in scheduling.
func (s *SeedEnergyScheduler) Active() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	active := make([]string, 0, len(s.seeds))
	for _, id := range s.order {
		if s.seeds[id].state == SeedStateActive {
			active = append(active, id)
		}
	}
	return active
}

// SetLimits replaces the hard energy limit and the decay step.
func (s *SeedEnergyScheduler) SetLimits(maxEnergy, decay int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if maxEnergy <= 0 {
		return ErrEnergyLimit
	}
	if decay <= 0 || decay > maxEnergy {
		return ErrDecayRange
	}

	s.maxEnergy = maxEnergy
	s.decay = decay
	for _, seed := range s.seeds {
		if seed.energy > maxEnergy {
			seed.energy = maxEnergy
		}
	}
	return nil
}

// Validate reports an inconsistent configuration or state without changing
// anything.
func (s *SeedEnergyScheduler) Validate() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.validateLocked()
}

// Seeds lists every seed in join order.
func (s *SeedEnergyScheduler) Seeds() []SeedView {
	s.mu.RLock()
	defer s.mu.RUnlock()

	views := make([]SeedView, 0, len(s.seeds))
	for _, id := range s.order {
		seed := s.seeds[id]
		views = append(views, SeedView{
			ID:        seed.id,
			InputHash: seed.inputHash,
			Energy:    seed.energy,
			State:     seed.state,
			JoinSeq:   seed.joinSeq,
			Runs:      seed.runs,
			Covered:   seed.covered,
		})
	}
	return views
}

// Buckets splits the seeds into the fixed energy bands.
func (s *SeedEnergyScheduler) Buckets() []BucketView {
	s.mu.RLock()
	defer s.mu.RUnlock()

	quarter := s.maxEnergy / 4
	half := s.maxEnergy / 2
	buckets := []BucketView{
		{Label: "zero", Low: 0, High: 0},
		{Label: "low", Low: 1, High: quarter},
		{Label: "mid", Low: quarter + 1, High: half},
		{Label: "high", Low: half + 1, High: s.maxEnergy},
	}
	for _, id := range s.order {
		seed := s.seeds[id]
		index := bucketIndex(seed.energy, quarter, half)
		buckets[index].Members = append(buckets[index].Members, seed.id)
	}
	for i := range buckets {
		buckets[i].Count = len(buckets[i].Members)
	}
	return buckets
}

// Snapshot serializes seeds, settled runs and the audit tail.
func (s *SeedEnergyScheduler) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if err := s.validateLocked(); err != nil {
		return nil, err
	}

	snapshot := schedulerSnapshot{
		Version:     snapshotVersion,
		NextJoinSeq: s.nextJoinSeq,
		Picks:       s.picks,
		Seeds:       make([]snapshotSeed, 0, len(s.seeds)),
		SettledRuns: append([]string(nil), s.settledOrder...),
		AuditTail:   append([]auditRecord(nil), s.audit...),
	}
	for _, id := range s.order {
		seed := s.seeds[id]
		snapshot.Seeds = append(snapshot.Seeds, snapshotSeed{
			ID:        seed.id,
			InputHash: seed.inputHash,
			Energy:    seed.energy,
			State:     seed.state,
			JoinSeq:   seed.joinSeq,
			Runs:      seed.runs,
			Covered:   seed.covered,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole state with the snapshot content.
func (s *SeedEnergyScheduler) Restore(data []byte) error {
	var snapshot schedulerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.maxEnergy <= 0 || s.decay <= 0 || s.decay > s.maxEnergy {
		return ErrInvalidSnapshot
	}

	candidate := &SeedEnergyScheduler{
		maxEnergy:   s.maxEnergy,
		decay:       s.decay,
		nextJoinSeq: snapshot.NextJoinSeq,
		seeds:       make(map[string]*seedRecord, len(snapshot.Seeds)),
		hashes:      make(map[string]string, len(snapshot.Seeds)),
		settledRuns: make(map[string]struct{}, len(snapshot.SettledRuns)),
		settledOrder: append(
			[]string(nil), snapshot.SettledRuns...,
		),
		picks: snapshot.Picks,
		audit: append([]auditRecord(nil), snapshot.AuditTail...),
	}

	for _, view := range snapshot.Seeds {
		if _, ok := candidate.seeds[view.ID]; ok {
			return ErrInvalidSnapshot
		}
		normalizedHash := normalizeHash(view.InputHash)
		if _, ok := candidate.hashes[normalizedHash]; ok {
			return ErrInvalidSnapshot
		}
		candidate.seeds[view.ID] = &seedRecord{
			id:        view.ID,
			inputHash: view.InputHash,
			energy:    view.Energy,
			state:     view.State,
			joinSeq:   view.JoinSeq,
			runs:      view.Runs,
			covered:   view.Covered,
		}
		candidate.hashes[normalizedHash] = view.ID
		candidate.order = append(candidate.order, view.ID)
	}
	for _, runID := range snapshot.SettledRuns {
		if _, ok := candidate.settledRuns[runID]; ok {
			return ErrInvalidSnapshot
		}
		candidate.settledRuns[runID] = struct{}{}
	}
	if err := candidate.validateLocked(); err != nil {
		return ErrInvalidSnapshot
	}

	s.maxEnergy = candidate.maxEnergy
	s.decay = candidate.decay
	s.nextJoinSeq = candidate.nextJoinSeq
	s.seeds = candidate.seeds
	s.order = candidate.order
	s.hashes = candidate.hashes
	s.settledRuns = candidate.settledRuns
	s.settledOrder = candidate.settledOrder
	s.picks = candidate.picks
	s.audit = candidate.audit
	return nil
}

// Stats summarizes the scheduler counters.
func (s *SeedEnergyScheduler) Stats() SchedulerStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := SchedulerStats{
		Seeds:        len(s.seeds),
		Picks:        s.picks,
		Settlements:  len(s.settledRuns),
		AuditRecords: len(s.audit),
	}
	for _, seed := range s.seeds {
		stats.Coverage += seed.covered
		if seed.state == SeedStateActive {
			stats.Active++
		} else {
			stats.Retired++
		}
	}
	return stats
}

func (s *SeedEnergyScheduler) appendAudit(record auditRecord) {
	record.Seq = len(s.audit) + 1
	s.audit = append(s.audit, record)
}

func (s *SeedEnergyScheduler) validateLocked() error {
	if s.maxEnergy <= 0 {
		return ErrEnergyLimit
	}
	if s.decay <= 0 || s.decay > s.maxEnergy {
		return ErrDecayRange
	}
	if len(s.order) != len(s.seeds) {
		return fmt.Errorf("seed order has %d entries for %d seeds", len(s.order), len(s.seeds))
	}
	if s.nextJoinSeq != len(s.order)+1 {
		return fmt.Errorf("next join sequence is %d, want %d", s.nextJoinSeq, len(s.order)+1)
	}

	seenHashes := make(map[string]string, len(s.seeds))
	for index, id := range s.order {
		seed, ok := s.seeds[id]
		if !ok {
			return fmt.Errorf("seed %q is in join order but missing from the seed map", id)
		}
		if seed.id != id {
			return fmt.Errorf("seed map key %q holds identifier %q", id, seed.id)
		}
		if strings.TrimSpace(seed.id) == "" || strings.TrimSpace(seed.inputHash) == "" {
			return fmt.Errorf("seed %q has a blank identity", id)
		}
		if seed.joinSeq != index+1 {
			return fmt.Errorf("seed %q has join sequence %d, want %d", id, seed.joinSeq, index+1)
		}
		if seed.energy < 0 || seed.energy > s.maxEnergy {
			return fmt.Errorf("seed %q energy %d is outside [0, %d]", id, seed.energy, s.maxEnergy)
		}
		if seed.runs < 0 || seed.covered < 0 {
			return fmt.Errorf("seed %q has negative counters", id)
		}
		switch seed.state {
		case SeedStateActive:
			if seed.energy == 0 {
				return fmt.Errorf("active seed %q has zero energy", id)
			}
		case SeedStateRetired:
			if seed.energy != 0 {
				return fmt.Errorf("retired seed %q has energy %d", id, seed.energy)
			}
		default:
			return fmt.Errorf("seed %q has unknown state %q", id, seed.state)
		}

		normalizedHash := normalizeHash(seed.inputHash)
		if other, ok := seenHashes[normalizedHash]; ok {
			return fmt.Errorf("seeds %q and %q share input hash %q", other, id, normalizedHash)
		}
		seenHashes[normalizedHash] = id
		if indexedID, ok := s.hashes[normalizedHash]; !ok || indexedID != id {
			return fmt.Errorf("seed %q is missing from the hash index", id)
		}
	}
	if len(s.hashes) != len(s.seeds) {
		return fmt.Errorf("hash index has %d entries for %d seeds", len(s.hashes), len(s.seeds))
	}
	for hash, id := range s.hashes {
		seed, ok := s.seeds[id]
		if !ok {
			return fmt.Errorf("hash index points at unknown seed %q", id)
		}
		if normalizeHash(seed.inputHash) != hash {
			return fmt.Errorf("hash index key %q does not match seed %q", hash, id)
		}
	}

	if s.picks < 0 {
		return fmt.Errorf("picks is negative: %d", s.picks)
	}
	if len(s.settledRuns) != len(s.settledOrder) {
		return fmt.Errorf("settled run order has %d entries for %d runs", len(s.settledOrder), len(s.settledRuns))
	}
	seenRuns := make(map[string]struct{}, len(s.settledOrder))
	for _, runID := range s.settledOrder {
		if _, ok := s.settledRuns[runID]; !ok {
			return fmt.Errorf("settled run %q is missing from the run set", runID)
		}
		if _, ok := seenRuns[runID]; ok {
			return fmt.Errorf("settled run %q appears more than once", runID)
		}
		seenRuns[runID] = struct{}{}
	}

	auditPicks := 0
	settledByAudit := make(map[string]struct{}, len(s.settledRuns))
	runsBySeed := make(map[string]int, len(s.seeds))
	coveredBySeed := make(map[string]int, len(s.seeds))
	for index, record := range s.audit {
		if record.Seq != index+1 {
			return fmt.Errorf("audit record %d has sequence %d, want %d", index, record.Seq, index+1)
		}
		if _, ok := s.seeds[record.SeedID]; !ok {
			return fmt.Errorf("audit record %d names unknown seed %q", index+1, record.SeedID)
		}
		if record.EnergyBefore < 0 || record.EnergyAfter < 0 {
			return fmt.Errorf("audit record %d has negative energy", index+1)
		}
		switch record.Action {
		case auditActionPick:
			if record.EnergyBefore != record.EnergyAfter {
				return fmt.Errorf("pick audit record %d changes energy", index+1)
			}
			if record.RunID != "" || record.NewEdges != 0 {
				return fmt.Errorf("pick audit record %d has settlement fields", index+1)
			}
			auditPicks++
			if record.PickOrder != auditPicks {
				return fmt.Errorf("pick audit record %d has pick order %d, want %d", index+1, record.PickOrder, auditPicks)
			}
		case auditActionSettle:
			if record.PickOrder != 0 {
				return fmt.Errorf("settlement audit record %d has a pick order", index+1)
			}
			if record.NewEdges < 0 {
				return fmt.Errorf("settlement audit record %d has negative new edges", index+1)
			}
			if _, ok := s.settledRuns[record.RunID]; !ok {
				return fmt.Errorf("settlement audit record %d names unknown run %q", index+1, record.RunID)
			}
			if _, ok := settledByAudit[record.RunID]; ok {
				return fmt.Errorf("run %q is settled more than once in the audit", record.RunID)
			}
			settledByAudit[record.RunID] = struct{}{}
			runsBySeed[record.SeedID]++
			coveredBySeed[record.SeedID] += record.NewEdges
		default:
			return fmt.Errorf("audit record %d has unknown action %q", index+1, record.Action)
		}
	}
	if auditPicks != s.picks {
		return fmt.Errorf("picks is %d but the audit contains %d pick records", s.picks, auditPicks)
	}
	if len(settledByAudit) != len(s.settledRuns) {
		return fmt.Errorf("settled runs is %d but the audit contains %d settlements", len(s.settledRuns), len(settledByAudit))
	}
	for id, seed := range s.seeds {
		if runsBySeed[id] != seed.runs {
			return fmt.Errorf("seed %q has %d runs but the audit contains %d settlements", id, seed.runs, runsBySeed[id])
		}
		if coveredBySeed[id] != seed.covered {
			return fmt.Errorf("seed %q has coverage %d but the audit contains %d", id, seed.covered, coveredBySeed[id])
		}
	}
	return nil
}

func betterSeed(candidate, current *seedRecord) bool {
	if candidate.energy != current.energy {
		return candidate.energy > current.energy
	}
	if candidate.joinSeq != current.joinSeq {
		return candidate.joinSeq < current.joinSeq
	}
	return candidate.id < current.id
}

func normalizeHash(inputHash string) string {
	return strings.ToLower(strings.TrimSpace(inputHash))
}

func bucketIndex(energy, quarter, half int) int {
	switch {
	case energy == 0:
		return 0
	case energy <= quarter:
		return 1
	case energy <= half:
		return 2
	default:
		return 3
	}
}
