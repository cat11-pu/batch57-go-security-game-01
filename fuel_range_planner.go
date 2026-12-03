package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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
)

// Fuel reserve and limp constants.
const (
	// ReserveLine is the fuel level below which a rig starts limping.
	ReserveLine = 120
	// SpeedCapNormal is the speed cap of a healthy rig in km/h.
	SpeedCapNormal = 90
	// SpeedCapLimp is the speed cap of a limping rig in km/h.
	SpeedCapLimp = 40
	// LimpFuelPercent is the percentage applied to a leg budget while the rig
	// is limping.
	LimpFuelPercent = 150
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

// FuelRangePlanner plans and settles leg fuel budgets for rigs that may tow
// trailers, and decides when a rig enters limp or gets stranded.
type FuelRangePlanner struct {
}

// NewFuelRangePlanner creates an empty fuel range planner.
func NewFuelRangePlanner() *FuelRangePlanner {
	return &FuelRangePlanner{}
}

// RegisterRig registers one rig with its curb mass and tank fuel.
func (p *FuelRangePlanner) RegisterRig(rigID string, curbMass, tankFuel int) (RigView, error) {
	return RigView{}, errNotImplemented
}

// AttachTrailer couples one trailer to a rig. The brake line starts unlocked.
func (p *FuelRangePlanner) AttachTrailer(rigID, trailerID string, mass int) error {
	return errNotImplemented
}

// DetachTrailer uncouples one trailer from a rig.
func (p *FuelRangePlanner) DetachTrailer(rigID, trailerID string) error {
	return errNotImplemented
}

// LockBrakeLine locks the brake line of one coupled trailer.
func (p *FuelRangePlanner) LockBrakeLine(rigID, trailerID string) error {
	return errNotImplemented
}

// PlanLeg freezes the fuel budget of one leg for the rig's current mass.
func (p *FuelRangePlanner) PlanLeg(rigID, legID string, distance, grade, load int) (LegPlan, error) {
	return LegPlan{}, errNotImplemented
}

// CommitLeg settles one planned leg in the given logic tick.
func (p *FuelRangePlanner) CommitLeg(rigID, legID string, tick int64) (Commit, error) {
	return Commit{}, errNotImplemented
}

// Refuel adds fuel to one rig and returns its updated view.
func (p *FuelRangePlanner) Refuel(rigID string, amount int) (RigView, error) {
	return RigView{}, errNotImplemented
}

// EnterLimp marks one rig as limping.
func (p *FuelRangePlanner) EnterLimp(rigID string) error {
	return errNotImplemented
}

// Snapshot serializes all rigs, couplers, plans and settlement marks.
func (p *FuelRangePlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads planner state from a snapshot without touching the live state
// when the data is rejected.
func (p *FuelRangePlanner) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the aggregate planner counters.
func (p *FuelRangePlanner) Stats() PlannerStats {
	return PlannerStats{}
}
