package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrLeakUnknown reports a leak site number that was never registered, or a
	// patch number that does not belong to any patch.
	ErrLeakUnknown = errors.New("FLS_LEAK_UNKNOWN")
	// ErrPatchOccupied reports a second patch asked for a site that already
	// carries an effective patch. The existing patch and its remaining life are
	// left untouched.
	ErrPatchOccupied = errors.New("FLS_PATCH_OCCUPIED")
	// ErrPatchExpired reports a patch that is no longer effective because its
	// life ran out or because it was already taken off.
	ErrPatchExpired = errors.New("FLS_PATCH_EXPIRED")
	// ErrTowDenied reports a non-zero tow load that would coexist with an
	// effective patch, in either direction.
	ErrTowDenied = errors.New("FLS_TOW_DENIED")
	// ErrGaugeDrift reports a gauge read taken before the gauge was calibrated.
	// Such a read must not be used for range budgeting.
	ErrGaugeDrift = errors.New("FLS_GAUGE_DRIFT")
	// ErrSnapshotInvalid reports snapshot bytes that cannot be restored. The
	// live state is left untouched in that case.
	ErrSnapshotInvalid = errors.New("FLS_SNAPSHOT_INVALID")
	// ErrInvalidInput reports a blank site number, a negative or non-finite
	// rate, load or roughness level, a non-positive patch life or a negative
	// tick count.
	ErrInvalidInput = errors.New("FLS_INVALID_INPUT")
)

// WearPerExpiry is the loss rate added to a leak site every time one of its
// patches runs out of life. The added rate is folded into the site base rate
// from the tick after expiry.
const WearPerExpiry = 0.25

// SnapshotVersion identifies the snapshot layout written by Snapshot and
// accepted by Restore.
const SnapshotVersion = 1

// Patch states. A patch starts effective and then either runs out of life or
// is taken off deliberately; both final states stay final.
const (
	PatchActive  = "active"
	PatchExpired = "expired"
	PatchRemoved = "removed"
)

// LeakSite is one punctured spot on the tank. RatePerTick is the base loss per
// logical tick, already carrying every wear step collected so far; Wear is the
// sum of those wear steps. PatchID names the effective patch covering the site
// and stays empty while the site leaks.
type LeakSite struct {
	SiteID      string
	RatePerTick float64
	Wear        float64
	PatchID     string
}

// Patch is one repair piece glued over a single leak site. A patch covers
// exactly one site, lasts LifeTicks logical ticks and cannot be moved.
type Patch struct {
	PatchID        string
	SiteID         string
	LifeTicks      int64
	RemainingTicks int64
	State          string
}

// LeakReport describes what one TickLeak call did: how many ticks were
// advanced, the fuel before and after, the fuel actually lost, the loss
// attributed to each site, and how many patches ran out of life.
type LeakReport struct {
	Ticks      int64
	FuelBefore float64
	FuelAfter  float64
	Leaked     float64
	SiteLeaks  map[string]float64
	Expired    int
}

// FuelStats summarizes the tank: remaining fuel, gauge setup, roughness, tow
// load, sites by seal state and patches by state, plus the wear collected
// across all sites.
type FuelStats struct {
	Fuel           float64
	GaugeBias      float64
	Calibrated     bool
	Roughness      float64
	TowLoad        float64
	Sites          int
	SealedSites    int
	LeakingSites   int
	Patches        int
	ActivePatches  int
	ExpiredPatches int
	TotalWear      float64
}

// FuelLeakSeal keeps one tank's leak sites, the patches glued over them, the
// road roughness, the tow load on the hitch and the float gauge of the tank.
type FuelLeakSeal struct {
	fuel         float64
	gaugeBias    float64
	calibrated   bool
	roughness    float64
	towLoad      float64
	sites        map[string]*LeakSite
	patches      map[string]*Patch
	nextPatchSeq int64
}

// NewFuelLeakSeal creates the board for one tank with the fuel it holds at the
// start and the fixed offset of its float sender.
func NewFuelLeakSeal(initialFuel, gaugeBias float64) *FuelLeakSeal {
	return &FuelLeakSeal{
		fuel:         initialFuel,
		gaugeBias:    gaugeBias,
		sites:        make(map[string]*LeakSite),
		patches:      make(map[string]*Patch),
		nextPatchSeq: 1,
	}
}

// AddLeakSite records one leak site with its base loss rate per tick. A
// repeated site number updates the rate of the existing site instead of adding
// a second one; wear already collected on that site is kept. A blank site
// number, a negative rate or a non-finite rate is rejected and changes nothing.
func (f *FuelLeakSeal) AddLeakSite(siteID string, ratePerTick float64) error {
	return errNotImplemented
}

// SetRoughness records the current road roughness level. The level must be zero
// or positive and finite; the per-tick loss factor rises with the level, and at
// level zero a site loses exactly its base rate. A rejected level leaves the
// previous level in place.
func (f *FuelLeakSeal) SetRoughness(level float64) error {
	return errNotImplemented
}

// ApplyPatch covers one leak site with a patch that lasts the given number of
// logical ticks. The site stops losing fuel from the tick the patch is applied.
// A site that already carries an effective patch keeps that patch and its
// remaining life, and the call reports ErrPatchOccupied. A patch over an
// unknown site reports ErrLeakUnknown, a non-positive life is rejected, and a
// non-zero tow load blocks the patch with ErrTowDenied.
func (f *FuelLeakSeal) ApplyPatch(siteID string, lifeTicks int64) (Patch, error) {
	return Patch{}, errNotImplemented
}

// RemovePatch takes an effective patch off before its life runs out. The site
// starts losing its base rate again immediately and no wear is added. A patch
// that has already expired or was already taken off reports ErrPatchExpired; a
// patch number that was never issued reports ErrLeakUnknown.
func (f *FuelLeakSeal) RemovePatch(patchID string) error {
	return errNotImplemented
}

// TickLeak advances the leak model by the given number of logical ticks and
// reports what was lost. Every tick leaks the sum of the base rates of the
// sites that are not sealed, multiplied by the roughness factor. The loss is
// deducted tick by tick and stops at an empty tank. Patch life is consumed in
// the same tick that fuel is deducted: a patch with one tick left still seals
// its site for that tick, and the site leaks again from the next tick. Pushing
// several ticks in one call must match pushing them one by one. A negative tick
// count is rejected and changes nothing.
func (f *FuelLeakSeal) TickLeak(ticks int64) (LeakReport, error) {
	return LeakReport{}, errNotImplemented
}

// CalibrateGauge records the current zero point of the float sender so gauge
// readings may be used for range budgeting. Repeating it changes nothing.
func (f *FuelLeakSeal) CalibrateGauge() error {
	return errNotImplemented
}

// ReadGauge reports the float reading, which is the remaining fuel minus the
// gauge bias: a negative bias reads higher than the tank really holds, and a
// reading is never clamped, so it may be negative. Before the gauge has been
// calibrated the reading carries ErrGaugeDrift.
func (f *FuelLeakSeal) ReadGauge() (float64, error) {
	return 0, errNotImplemented
}

// SetTowLoad records the tow load on the hitch. A non-zero load cannot coexist
// with an effective patch in either direction: while a patch is effective this
// call reports ErrTowDenied and keeps the previous load, and a site cannot be
// patched while a non-zero load is set. Zero is always accepted. A negative or
// non-finite load is rejected.
func (f *FuelLeakSeal) SetTowLoad(load float64) error {
	return errNotImplemented
}

// Stats summarizes the tank: fuel, gauge setup, roughness, tow load, sites by
// seal state and patches by state, plus the wear collected across all sites.
func (f *FuelLeakSeal) Stats() FuelStats {
	return FuelStats{}
}

// SiteOf reports one registered leak site by number.
func (f *FuelLeakSeal) SiteOf(siteID string) (LeakSite, bool) {
	return LeakSite{}, false
}

// PatchOf reports one patch by number, whatever its state.
func (f *FuelLeakSeal) PatchOf(patchID string) (Patch, bool) {
	return Patch{}, false
}

// Snapshot serializes the fuel, the gauge setup, the roughness, the tow load,
// every leak site with its rate and wear, every patch with its remaining life
// and state, and the patch numbering. Restoring it and continuing must match an
// uninterrupted run.
func (f *FuelLeakSeal) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the board state with the snapshot content. Data that is not
// a valid snapshot of this layout reports ErrSnapshotInvalid and leaves the
// board untouched.
func (f *FuelLeakSeal) Restore(data []byte) error {
	return errNotImplemented
}
