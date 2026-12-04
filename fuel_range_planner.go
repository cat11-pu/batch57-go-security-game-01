package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"sync"
)

var (
	// ErrInvalidRig reports an unknown rig, a bad rig registration or an
	// illegal trailer coupling.
	ErrInvalidRig = errors.New("FPL_INVALID_RIG")
	// ErrBrakeUnlocked reports an attempt to move a rig whose trailer brake
	// line has not been locked.
	ErrBrakeUnlocked = errors.New("FPL_BRAKE_UNLOCKED")
	// ErrInsufficientFuel reports a settlement that the remaining fuel cannot
	// cover.
	ErrInsufficientFuel = errors.New("FPL_INSUFFICIENT_FUEL")
	// ErrLimpActive reports an operation that is not allowed while a rig is
	// limping or stranded.
	ErrLimpActive = errors.New("FPL_LIMP_ACTIVE")
	// ErrDuplicateCommit reports a repeated settlement of the same leg inside
	// one logic tick.
	ErrDuplicateCommit = errors.New("FPL_DUPLICATE_COMMIT")
	// ErrSnapshotCorrupt reports a snapshot that fails decoding, checksum or
	// semantic validation. Live state is never modified for such data.
	ErrSnapshotCorrupt = errors.New("FPL_SNAPSHOT_CORRUPT")
)

// Fuel reserve and limp constants.
const (
	// ReserveLine is the fuel level below which a rig starts limping. A level
	// exactly equal to the line is still considered drivable.
	ReserveLine = 120
	// SpeedCapNormal is the speed cap of a healthy rig in km/h.
	SpeedCapNormal = 90
	// SpeedCapLimp is the speed cap of a limping rig in km/h.
	SpeedCapLimp = 40
	// LimpFuelPercent is the percentage applied to a leg budget while the rig
	// is limping.
	LimpFuelPercent = 150
)

// Budget model constants. Total mass is bucketed into 1000 kg tiers; every
// tier adds a fixed per-100 km consumption rate. The grade coefficient grows
// by a fixed percentage per grade point.
const (
	massTierSize      = 1000
	fuelPerTierPer100 = 2
	distanceRateBase  = 100
	gradeFactorBase   = 100
	gradeStepPercent  = 6
	snapshotMagic     = "gsb-batch57-fuel-range-planner-snapshot-v1"
	snapshotVersion   = 1
)

// FuelPlan is the fixed fuel budget of one leg. It is frozen when the leg is
// planned and does not follow later trailer changes.
type FuelPlan struct {
	RigID     string
	LegID     string
	Distance  int
	Grade     int
	Load      int
	TotalMass int
	Fuel      int
	SpeedCap  int
	Limp      bool
}

// TowCoupler is one trailer coupling record of a rig.
type TowCoupler struct {
	TrailerID   string
	Mass        int
	BrakeLocked bool
}

// RigView is the outward view of one rig.
type RigView struct {
	RigID     string
	CurbMass  int
	TotalMass int
	Fuel      int
	Reserve   int
	Trailers  int
	Limped    bool
	Stranded  bool
}

// LegPlan is the outward view of one planned leg.
type LegPlan struct {
	RigID     string
	LegID     string
	Distance  int
	Grade     int
	Load      int
	TotalMass int
	Fuel      int
	SpeedCap  int
	Limp      bool
}

// Commit is the outward view of one settled leg.
type Commit struct {
	RigID     string
	LegID     string
	Tick      int64
	FuelSpent int
	FuelLeft  int
	Limped    bool
	Stranded  bool
}

// PlannerStats aggregates the current planner state.
type PlannerStats struct {
	Rigs      int
	Trailers  int
	Limped    int
	Stranded  int
	Legs      int
	FuelTotal int
}

// rigState is the mutable internal record of one registered rig.
type rigState struct {
	id       string
	curbMass int
	fuel     int
	limped   bool
	stranded bool

	trailers map[string]*TowCoupler
	plans    map[string]*FuelPlan
	// committedTicks maps a leg id to the set of logic ticks at which a
	// successful settlement was recorded. It provides per-tick dedup.
	committedTicks map[string]map[int64]struct{}
	legCount       int
}

func newRigState(id string, curbMass, tankFuel int) *rigState {
	return &rigState{
		id:             id,
		curbMass:       curbMass,
		fuel:           tankFuel,
		trailers:       make(map[string]*TowCoupler),
		plans:          make(map[string]*FuelPlan),
		committedTicks: make(map[string]map[int64]struct{}),
	}
}

// totalMass synthesizes curb mass, leg cargo load and every attached trailer
// mass. Trailer mass is counted as soon as the coupling is created.
func (r *rigState) totalMass(load int) int {
	total := r.curbMass + load
	for _, trailer := range r.trailers {
		total += trailer.Mass
	}
	return total
}

// allBrakesLocked reports whether every coupled trailer has its brake line
// locked. A rig without trailers has no brake line to lock.
func (r *rigState) allBrakesLocked() bool {
	for _, trailer := range r.trailers {
		if !trailer.BrakeLocked {
			return false
		}
	}
	return true
}

func (r *rigState) view() RigView {
	return RigView{
		RigID:     r.id,
		CurbMass:  r.curbMass,
		TotalMass: r.totalMass(0),
		Fuel:      r.fuel,
		Reserve:   ReserveLine,
		Trailers:  len(r.trailers),
		Limped:    r.limped,
		Stranded:  r.stranded,
	}
}

// budgetFuel computes the frozen fuel budget for a leg from the mass tier of
// the synthesized total mass, the distance and the grade coefficient. It is
// a pure function of the inputs so behavior never depends on fixed fixtures.
func budgetFuel(totalMass, distance, grade int, limp bool) int {
	tier := (totalMass + massTierSize - 1) / massTierSize
	if tier < 1 {
		tier = 1
	}
	ratePer100 := tier * fuelPerTierPer100
	base := int(int64(distance) * int64(ratePer100) / distanceRateBase)
	gradeFactor := int64(gradeFactorBase) + int64(grade)*gradeStepPercent
	fuel := int(int64(base) * gradeFactor / gradeFactorBase)
	if limp {
		fuel = int(int64(fuel) * LimpFuelPercent / 100)
	}
	if distance > 0 && fuel < 1 {
		fuel = 1
	}
	return fuel
}

// FuelRangePlanner plans and settles leg fuel budgets for rigs that may tow
// trailers, and decides when a rig enters limp or gets stranded.
type FuelRangePlanner struct {
	mu sync.Mutex

	rigs map[string]*rigState
	// trailerOwner records the rig currently coupling each trailer id so a
	// trailer can never be attached to two rigs at once.
	trailerOwner map[string]string
}

// NewFuelRangePlanner creates an empty fuel range planner.
func NewFuelRangePlanner() *FuelRangePlanner {
	return &FuelRangePlanner{
		rigs:         make(map[string]*rigState),
		trailerOwner: make(map[string]string),
	}
}

// RegisterRig registers one rig with its curb mass and tank fuel.
func (p *FuelRangePlanner) RegisterRig(rigID string, curbMass, tankFuel int) (RigView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if rigID == "" || curbMass <= 0 || tankFuel <= 0 {
		return RigView{}, ErrInvalidRig
	}
	if _, exists := p.rigs[rigID]; exists {
		return RigView{}, ErrInvalidRig
	}

	rig := newRigState(rigID, curbMass, tankFuel)
	p.rigs[rigID] = rig
	return rig.view(), nil
}

// AttachTrailer couples one trailer to a rig. The brake line starts unlocked.
func (p *FuelRangePlanner) AttachTrailer(rigID, trailerID string, mass int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	rig, ok := p.rigs[rigID]
	if !ok {
		return ErrInvalidRig
	}
	if rig.limped || rig.stranded {
		return ErrLimpActive
	}
	if trailerID == "" || mass <= 0 {
		return ErrInvalidRig
	}
	if _, coupled := rig.trailers[trailerID]; coupled {
		return ErrInvalidRig
	}
	if owner, taken := p.trailerOwner[trailerID]; taken && owner != rigID {
		return ErrInvalidRig
	}

	rig.trailers[trailerID] = &TowCoupler{
		TrailerID:   trailerID,
		Mass:        mass,
		BrakeLocked: false,
	}
	p.trailerOwner[trailerID] = rigID
	return nil
}

// DetachTrailer uncouples one trailer from a rig.
func (p *FuelRangePlanner) DetachTrailer(rigID, trailerID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	rig, ok := p.rigs[rigID]
	if !ok {
		return ErrInvalidRig
	}
	if rig.limped || rig.stranded {
		return ErrLimpActive
	}
	if _, ok := rig.trailers[trailerID]; !ok {
		return ErrInvalidRig
	}

	delete(rig.trailers, trailerID)
	delete(p.trailerOwner, trailerID)
	return nil
}

// LockBrakeLine locks the brake line of one coupled trailer.
func (p *FuelRangePlanner) LockBrakeLine(rigID, trailerID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	rig, ok := p.rigs[rigID]
	if !ok {
		return ErrInvalidRig
	}
	coupler, ok := rig.trailers[trailerID]
	if !ok {
		return ErrInvalidRig
	}

	coupler.BrakeLocked = true
	return nil
}

// PlanLeg freezes the fuel budget of one leg for the rig's current mass.
func (p *FuelRangePlanner) PlanLeg(rigID, legID string, distance, grade, load int) (LegPlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	rig, ok := p.rigs[rigID]
	if !ok {
		return LegPlan{}, ErrInvalidRig
	}
	if legID == "" || distance < 0 || grade < 0 || load < 0 {
		return LegPlan{}, ErrInvalidRig
	}
	if !rig.allBrakesLocked() {
		return LegPlan{}, ErrBrakeUnlocked
	}

	totalMass := rig.totalMass(load)
	limp := rig.limped
	fuel := budgetFuel(totalMass, distance, grade, limp)
	speedCap := SpeedCapNormal
	if limp {
		speedCap = SpeedCapLimp
	}

	plan := &FuelPlan{
		RigID:     rigID,
		LegID:     legID,
		Distance:  distance,
		Grade:     grade,
		Load:      load,
		TotalMass: totalMass,
		Fuel:      fuel,
		SpeedCap:  speedCap,
		Limp:      limp,
	}
	// Re-planning the same leg id replaces the frozen budget; settlement
	// always uses the plan that was current when the leg was planned.
	rig.plans[legID] = plan

	return LegPlan{
		RigID:     plan.RigID,
		LegID:     plan.LegID,
		Distance:  plan.Distance,
		Grade:     plan.Grade,
		Load:      plan.Load,
		TotalMass: plan.TotalMass,
		Fuel:      plan.Fuel,
		SpeedCap:  plan.SpeedCap,
		Limp:      plan.Limp,
	}, nil
}

// CommitLeg settles one planned leg in the given logic tick. Fuel deduction
// and the settlement record happen atomically under the planner lock.
func (p *FuelRangePlanner) CommitLeg(rigID, legID string, tick int64) (Commit, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	rig, ok := p.rigs[rigID]
	if !ok {
		return Commit{}, ErrInvalidRig
	}
	plan, ok := rig.plans[legID]
	if !ok {
		return Commit{}, ErrInvalidRig
	}
	if rig.stranded {
		return Commit{}, ErrLimpActive
	}
	if !rig.allBrakesLocked() {
		return Commit{}, ErrBrakeUnlocked
	}
	if ticks, recorded := rig.committedTicks[legID]; recorded {
		if _, duplicate := ticks[tick]; duplicate {
			return Commit{}, ErrDuplicateCommit
		}
	}
	if rig.fuel < plan.Fuel {
		// Nothing is mutated: no fuel deduction and no settlement mark.
		return Commit{}, ErrInsufficientFuel
	}

	// Atomic settlement: deduct fuel, then derive the hard budget states from
	// the resulting level. Equality with ReserveLine stays drivable.
	rig.fuel -= plan.Fuel
	fuelLeft := rig.fuel
	stranded := fuelLeft == 0
	limped := fuelLeft < ReserveLine
	rig.stranded = stranded
	rig.limped = limped

	ticks, ok := rig.committedTicks[legID]
	if !ok {
		ticks = make(map[int64]struct{})
		rig.committedTicks[legID] = ticks
	}
	ticks[tick] = struct{}{}
	rig.legCount++

	return Commit{
		RigID:     rigID,
		LegID:     legID,
		Tick:      tick,
		FuelSpent: plan.Fuel,
		FuelLeft:  fuelLeft,
		Limped:    limped,
		Stranded:  stranded,
	}, nil
}

// Refuel adds fuel to one rig and returns its updated view. A positive refuel
// recovers a stranded rig; once fuel reaches the reserve line the rig leaves
// limp mode (equality is treated as drivable).
func (p *FuelRangePlanner) Refuel(rigID string, amount int) (RigView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	rig, ok := p.rigs[rigID]
	if !ok {
		return RigView{}, ErrInvalidRig
	}
	if amount <= 0 {
		return RigView{}, ErrInvalidRig
	}

	rig.fuel += amount
	rig.stranded = false
	rig.limped = rig.fuel < ReserveLine
	return rig.view(), nil
}

// EnterLimp marks one rig as limping.
func (p *FuelRangePlanner) EnterLimp(rigID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	rig, ok := p.rigs[rigID]
	if !ok {
		return ErrInvalidRig
	}
	rig.limped = true
	return nil
}

// PlannerStats aggregates the current planner counters.
func (p *FuelRangePlanner) Stats() PlannerStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := PlannerStats{Rigs: len(p.rigs)}
	for _, rig := range p.rigs {
		stats.Trailers += len(rig.trailers)
		stats.Legs += rig.legCount
		stats.FuelTotal += rig.fuel
		if rig.limped {
			stats.Limped++
		}
		if rig.stranded {
			stats.Stranded++
		}
	}
	return stats
}

// Snapshot DTOs.

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Checksum uint64          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotData struct {
	Version int           `json:"version"`
	Rigs    []rigSnapshot `json:"rigs"`
}

type rigSnapshot struct {
	ID             string             `json:"id"`
	CurbMass       int                `json:"curb_mass"`
	Fuel           int                `json:"fuel"`
	Limped         bool               `json:"limped"`
	Stranded       bool               `json:"stranded"`
	LegCount       int                `json:"leg_count"`
	Trailers       []couplerSnapshot  `json:"trailers"`
	Plans          []FuelPlan         `json:"plans"`
	CommittedTicks map[string][]int64 `json:"committed_ticks"`
}

type couplerSnapshot struct {
	TrailerID   string `json:"trailer_id"`
	Mass        int    `json:"mass"`
	BrakeLocked bool   `json:"brake_locked"`
}

func snapshotCorrupt(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrSnapshotCorrupt, fmt.Sprintf(format, args...))
}

// Snapshot serializes all rigs, couplers, brake marks, plans and settlement
// marks together with a checksum so tampered or truncated data is rejected.
func (p *FuelRangePlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snap := snapshotData{Version: snapshotVersion, Rigs: make([]rigSnapshot, 0, len(p.rigs))}
	rigIDs := make([]string, 0, len(p.rigs))
	for rigID := range p.rigs {
		rigIDs = append(rigIDs, rigID)
	}
	sort.Strings(rigIDs)

	for _, rigID := range rigIDs {
		rig := p.rigs[rigID]
		record := rigSnapshot{
			ID:             rig.id,
			CurbMass:       rig.curbMass,
			Fuel:           rig.fuel,
			Limped:         rig.limped,
			Stranded:       rig.stranded,
			LegCount:       rig.legCount,
			Trailers:       make([]couplerSnapshot, 0, len(rig.trailers)),
			Plans:          make([]FuelPlan, 0, len(rig.plans)),
			CommittedTicks: make(map[string][]int64),
		}

		trailerIDs := make([]string, 0, len(rig.trailers))
		for trailerID := range rig.trailers {
			trailerIDs = append(trailerIDs, trailerID)
		}
		sort.Strings(trailerIDs)
		for _, trailerID := range trailerIDs {
			coupler := rig.trailers[trailerID]
			record.Trailers = append(record.Trailers, couplerSnapshot{
				TrailerID:   coupler.TrailerID,
				Mass:        coupler.Mass,
				BrakeLocked: coupler.BrakeLocked,
			})
		}

		legIDs := make([]string, 0, len(rig.plans))
		for legID := range rig.plans {
			legIDs = append(legIDs, legID)
		}
		sort.Strings(legIDs)
		for _, legID := range legIDs {
			record.Plans = append(record.Plans, *rig.plans[legID])
		}

		for legID, tickSet := range rig.committedTicks {
			ticks := make([]int64, 0, len(tickSet))
			for tick := range tickSet {
				ticks = append(ticks, tick)
			}
			sort.Slice(ticks, func(i, j int) bool { return ticks[i] < ticks[j] })
			record.CommittedTicks[legID] = ticks
		}

		snap.Rigs = append(snap.Rigs, record)
	}

	payload, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("marshal snapshot payload: %w", err)
	}
	checksum := fnv.New64a()
	_, _ = checksum.Write(payload)

	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Checksum: checksum.Sum64(),
		Payload:  payload,
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("marshal snapshot envelope: %w", err)
	}
	return data, nil
}

// validateSnapshot performs all semantic checks before the live planner is
// touched. It rejects duplicate ids, impossible masses/fuel and a trailer
// claimed by two rigs.
func validateSnapshot(snap *snapshotData) error {
	if snap.Version != snapshotVersion {
		return snapshotCorrupt("unsupported version %d", snap.Version)
	}
	seenRigs := make(map[string]struct{}, len(snap.Rigs))
	trailerOwner := make(map[string]string)

	for _, rig := range snap.Rigs {
		if rig.ID == "" {
			return snapshotCorrupt("snapshot contains a rig with an empty id")
		}
		if _, duplicate := seenRigs[rig.ID]; duplicate {
			return snapshotCorrupt("duplicate rig id %q", rig.ID)
		}
		seenRigs[rig.ID] = struct{}{}
		if rig.CurbMass <= 0 {
			return snapshotCorrupt("rig %q has invalid curb mass %d", rig.ID, rig.CurbMass)
		}
		if rig.Fuel < 0 {
			return snapshotCorrupt("rig %q has negative fuel %d", rig.ID, rig.Fuel)
		}
		if rig.LegCount < 0 {
			return snapshotCorrupt("rig %q has negative leg count", rig.ID)
		}

		seenTrailers := make(map[string]struct{}, len(rig.Trailers))
		for _, trailer := range rig.Trailers {
			if trailer.TrailerID == "" || trailer.Mass <= 0 {
				return snapshotCorrupt("rig %q has an invalid trailer record", rig.ID)
			}
			if _, duplicate := seenTrailers[trailer.TrailerID]; duplicate {
				return snapshotCorrupt("trailer %q duplicated on rig %q", trailer.TrailerID, rig.ID)
			}
			seenTrailers[trailer.TrailerID] = struct{}{}
			if owner, taken := trailerOwner[trailer.TrailerID]; taken && owner != rig.ID {
				return snapshotCorrupt("trailer %q coupled to both %q and %q", trailer.TrailerID, owner, rig.ID)
			}
			trailerOwner[trailer.TrailerID] = rig.ID
		}

		seenLegs := make(map[string]struct{}, len(rig.Plans))
		for _, plan := range rig.Plans {
			if plan.LegID == "" {
				return snapshotCorrupt("rig %q has a plan with an empty leg id", rig.ID)
			}
			if _, duplicate := seenLegs[plan.LegID]; duplicate {
				return snapshotCorrupt("duplicate plan for leg %q on rig %q", plan.LegID, rig.ID)
			}
			seenLegs[plan.LegID] = struct{}{}
			if plan.RigID != "" && plan.RigID != rig.ID {
				return snapshotCorrupt("plan %q belongs to rig %q but is stored on %q", plan.LegID, plan.RigID, rig.ID)
			}
			if plan.Fuel < 0 || plan.TotalMass < 0 {
				return snapshotCorrupt("plan %q on rig %q has invalid budget", plan.LegID, rig.ID)
			}
		}

		for legID, ticks := range rig.CommittedTicks {
			if legID == "" {
				return snapshotCorrupt("rig %q has a commit mark with an empty leg id", rig.ID)
			}
			seenTick := make(map[int64]struct{}, len(ticks))
			for _, tick := range ticks {
				if _, duplicate := seenTick[tick]; duplicate {
					return snapshotCorrupt("duplicate tick %d for leg %q", tick, legID)
				}
				seenTick[tick] = struct{}{}
			}
		}
	}
	return nil
}

// Restore loads planner state from a snapshot. Every decode, checksum and
// semantic validation succeeds before the live state is replaced, so a bad
// snapshot leaves the current scene untouched.
func (p *FuelRangePlanner) Restore(data []byte) error {
	if len(data) == 0 {
		return snapshotCorrupt("empty snapshot data")
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return snapshotCorrupt("decode envelope: %v", err)
	}
	if envelope.Magic != snapshotMagic || len(envelope.Payload) == 0 {
		return snapshotCorrupt("unrecognized snapshot format")
	}
	checksum := fnv.New64a()
	_, _ = checksum.Write(envelope.Payload)
	if checksum.Sum64() != envelope.Checksum {
		return snapshotCorrupt("checksum mismatch")
	}

	var snap snapshotData
	if err := json.Unmarshal(envelope.Payload, &snap); err != nil {
		return snapshotCorrupt("decode payload: %v", err)
	}
	if err := validateSnapshot(&snap); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	rigs := make(map[string]*rigState, len(snap.Rigs))
	trailerOwner := make(map[string]string)
	for _, record := range snap.Rigs {
		rig := newRigState(record.ID, record.CurbMass, record.Fuel)
		rig.limped = record.Limped
		rig.stranded = record.Stranded
		rig.legCount = record.LegCount

		for _, trailer := range record.Trailers {
			rig.trailers[trailer.TrailerID] = &TowCoupler{
				TrailerID:   trailer.TrailerID,
				Mass:        trailer.Mass,
				BrakeLocked: trailer.BrakeLocked,
			}
			trailerOwner[trailer.TrailerID] = record.ID
		}
		for i := range record.Plans {
			plan := record.Plans[i]
			if plan.RigID == "" {
				plan.RigID = record.ID
			}
			rig.plans[plan.LegID] = &plan
		}
		for legID, ticks := range record.CommittedTicks {
			tickSet := make(map[int64]struct{}, len(ticks))
			for _, tick := range ticks {
				tickSet[tick] = struct{}{}
			}
			rig.committedTicks[legID] = tickSet
		}
		rigs[record.ID] = rig
	}

	p.rigs = rigs
	p.trailerOwner = trailerOwner
	return nil
}
