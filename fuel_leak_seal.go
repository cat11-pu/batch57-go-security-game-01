package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"sync"
)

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
	mu           sync.Mutex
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
	if !isFinite(initialFuel) || initialFuel < 0 {
		initialFuel = 0
	}
	if !isFinite(gaugeBias) {
		gaugeBias = 0
	}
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
	if siteID == "" || !isFinite(ratePerTick) || ratePerTick < 0 {
		return ErrInvalidInput
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if site, ok := f.sites[siteID]; ok {
		site.RatePerTick = ratePerTick + site.Wear
		return nil
	}
	f.sites[siteID] = &LeakSite{
		SiteID:      siteID,
		RatePerTick: ratePerTick,
	}
	return nil
}

// SetRoughness records the current road roughness level. The level must be zero
// or positive and finite; the per-tick loss factor rises with the level, and at
// level zero a site loses exactly its base rate. A rejected level leaves the
// previous level in place.
func (f *FuelLeakSeal) SetRoughness(level float64) error {
	if !isFinite(level) || level < 0 {
		return ErrInvalidInput
	}

	f.mu.Lock()
	f.roughness = level
	f.mu.Unlock()
	return nil
}

// ApplyPatch covers one leak site with a patch that lasts the given number of
// logical ticks. The site stops losing fuel from the tick the patch is applied.
// A site that already carries an effective patch keeps that patch and its
// remaining life, and the call reports ErrPatchOccupied. A patch over an
// unknown site reports ErrLeakUnknown, a non-positive life is rejected, and a
// non-zero tow load blocks the patch with ErrTowDenied.
func (f *FuelLeakSeal) ApplyPatch(siteID string, lifeTicks int64) (Patch, error) {
	if lifeTicks <= 0 {
		return Patch{}, ErrInvalidInput
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	site, ok := f.sites[siteID]
	if !ok {
		return Patch{}, ErrLeakUnknown
	}
	if site.PatchID != "" {
		if patch, exists := f.patches[site.PatchID]; exists &&
			patch.State == PatchActive && patch.RemainingTicks > 0 {
			return Patch{}, ErrPatchOccupied
		}
	}
	if f.towLoad != 0 {
		return Patch{}, ErrTowDenied
	}

	patchID := f.nextPatchIDLocked()
	patch := &Patch{
		PatchID:        patchID,
		SiteID:         siteID,
		LifeTicks:      lifeTicks,
		RemainingTicks: lifeTicks,
		State:          PatchActive,
	}
	f.patches[patchID] = patch
	site.PatchID = patchID
	return *patch, nil
}

// RemovePatch takes an effective patch off before its life runs out. The site
// starts losing its base rate again immediately and no wear is added. A patch
// that has already expired or was already taken off reports ErrPatchExpired; a
// patch number that was never issued reports ErrLeakUnknown.
func (f *FuelLeakSeal) RemovePatch(patchID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	patch, ok := f.patches[patchID]
	if !ok {
		return ErrLeakUnknown
	}
	if patch.State != PatchActive || patch.RemainingTicks <= 0 {
		return ErrPatchExpired
	}
	if site, exists := f.sites[patch.SiteID]; exists && site.PatchID == patchID {
		site.PatchID = ""
	}
	patch.State = PatchRemoved
	return nil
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
	if ticks < 0 {
		return LeakReport{}, ErrInvalidInput
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	siteIDs := f.siteIDsLocked()
	report := LeakReport{
		Ticks:      ticks,
		FuelBefore: f.fuel,
		SiteLeaks:  make(map[string]float64, len(siteIDs)),
	}
	for _, siteID := range siteIDs {
		report.SiteLeaks[siteID] = 0
	}

	for tick := int64(0); tick < ticks; tick++ {
		openSites := make([]*LeakSite, 0, len(siteIDs))
		for _, siteID := range siteIDs {
			site := f.sites[siteID]
			if !f.siteSealedLocked(site) {
				openSites = append(openSites, site)
			}
		}

		losses := f.tickLossesLocked(openSites, report.SiteLeaks)
		f.fuel -= losses
		if f.fuel < 0 {
			f.fuel = 0
		}

		report.Expired += f.agePatchesLocked()
	}

	report.FuelAfter = f.fuel
	report.Leaked = report.FuelBefore - report.FuelAfter
	return report, nil
}

// CalibrateGauge records the current zero point of the float sender so gauge
// readings may be used for range budgeting. Repeating it changes nothing.
func (f *FuelLeakSeal) CalibrateGauge() error {
	f.mu.Lock()
	f.calibrated = true
	f.mu.Unlock()
	return nil
}

// ReadGauge reports the float reading, which is the remaining fuel minus the
// gauge bias: a negative bias reads higher than the tank really holds, and a
// reading is never clamped, so it may be negative. Before the gauge has been
// calibrated the reading carries ErrGaugeDrift.
func (f *FuelLeakSeal) ReadGauge() (float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	reading := f.fuel - f.gaugeBias
	if !f.calibrated {
		return reading, ErrGaugeDrift
	}
	return reading, nil
}

// SetTowLoad records the tow load on the hitch. A non-zero load cannot coexist
// with an effective patch in either direction: while a patch is effective this
// call reports ErrTowDenied and keeps the previous load, and a site cannot be
// patched while a non-zero load is set. Zero is always accepted. A negative or
// non-finite load is rejected.
func (f *FuelLeakSeal) SetTowLoad(load float64) error {
	if !isFinite(load) || load < 0 {
		return ErrInvalidInput
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if load != 0 && f.activePatchCountLocked() > 0 {
		return ErrTowDenied
	}
	f.towLoad = load
	return nil
}

// Stats summarizes the tank: fuel, gauge setup, roughness, tow load, sites by
// seal state and patches by state, plus the wear collected across all sites.
func (f *FuelLeakSeal) Stats() FuelStats {
	f.mu.Lock()
	defer f.mu.Unlock()

	stats := FuelStats{
		Fuel:       f.fuel,
		GaugeBias:  f.gaugeBias,
		Calibrated: f.calibrated,
		Roughness:  f.roughness,
		TowLoad:    f.towLoad,
		Sites:      len(f.sites),
		Patches:    len(f.patches),
	}
	for _, site := range f.sites {
		if f.siteSealedLocked(site) {
			stats.SealedSites++
		} else {
			stats.LeakingSites++
		}
		stats.TotalWear += site.Wear
	}
	for _, patch := range f.patches {
		switch patch.State {
		case PatchActive:
			if patch.RemainingTicks > 0 {
				stats.ActivePatches++
			}
		case PatchExpired:
			stats.ExpiredPatches++
		}
	}
	return stats
}

// SiteOf reports one registered leak site by number.
func (f *FuelLeakSeal) SiteOf(siteID string) (LeakSite, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	site, ok := f.sites[siteID]
	if !ok {
		return LeakSite{}, false
	}
	return *site, true
}

// PatchOf reports one patch by number, whatever its state.
func (f *FuelLeakSeal) PatchOf(patchID string) (Patch, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	patch, ok := f.patches[patchID]
	if !ok {
		return Patch{}, false
	}
	return *patch, true
}

type snapshot struct {
	Version      int                 `json:"version"`
	Fuel         float64             `json:"fuel"`
	GaugeBias    float64             `json:"gauge_bias"`
	Calibrated   bool                `json:"calibrated"`
	Roughness    float64             `json:"roughness"`
	TowLoad      float64             `json:"tow_load"`
	Sites        map[string]LeakSite `json:"sites"`
	Patches      map[string]Patch    `json:"patches"`
	NextPatchSeq int64               `json:"next_patch_seq"`
}

// Snapshot serializes the fuel, the gauge setup, the roughness, the tow load,
// every leak site with its rate and wear, every patch with its remaining life
// and state, and the patch numbering. Restoring it and continuing must match an
// uninterrupted run.
func (f *FuelLeakSeal) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	sites := make(map[string]LeakSite, len(f.sites))
	for siteID, site := range f.sites {
		sites[siteID] = *site
	}
	patches := make(map[string]Patch, len(f.patches))
	for patchID, patch := range f.patches {
		patches[patchID] = *patch
	}
	return json.Marshal(snapshot{
		Version:      SnapshotVersion,
		Fuel:         f.fuel,
		GaugeBias:    f.gaugeBias,
		Calibrated:   f.calibrated,
		Roughness:    f.roughness,
		TowLoad:      f.towLoad,
		Sites:        sites,
		Patches:      patches,
		NextPatchSeq: f.nextPatchSeq,
	})
}

// Restore replaces the board state with the snapshot content. Data that is not
// a valid snapshot of this layout reports ErrSnapshotInvalid and leaves the
// board untouched.
func (f *FuelLeakSeal) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		return ErrSnapshotInvalid
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.fuel = restored.Fuel
	f.gaugeBias = restored.GaugeBias
	f.calibrated = restored.Calibrated
	f.roughness = restored.Roughness
	f.towLoad = restored.TowLoad
	sites := make(map[string]*LeakSite, len(restored.Sites))
	for siteID, site := range restored.Sites {
		stored := site
		sites[siteID] = &stored
	}
	patches := make(map[string]*Patch, len(restored.Patches))
	for patchID, patch := range restored.Patches {
		stored := patch
		patches[patchID] = &stored
	}
	f.sites = sites
	f.patches = patches
	f.nextPatchSeq = restored.NextPatchSeq
	return nil
}

func decodeSnapshot(data []byte) (snapshot, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var raw map[string]json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return snapshot{}, err
	}
	if raw == nil || !decoderAtEOF(decoder) {
		return snapshot{}, errors.New("invalid snapshot envelope")
	}

	required := []string{
		"version", "fuel", "gauge_bias", "calibrated", "roughness",
		"tow_load", "sites", "patches", "next_patch_seq",
	}
	allowed := make(map[string]bool, len(required))
	for _, key := range required {
		allowed[key] = true
		if _, ok := raw[key]; !ok {
			return snapshot{}, fmt.Errorf("snapshot is missing %s", key)
		}
	}
	for key := range raw {
		if !allowed[key] {
			return snapshot{}, fmt.Errorf("snapshot has unknown field %s", key)
		}
	}

	var restored snapshot
	if err := unmarshalField(raw, "version", &restored.Version); err != nil {
		return snapshot{}, err
	}
	if err := unmarshalField(raw, "fuel", &restored.Fuel); err != nil {
		return snapshot{}, err
	}
	if err := unmarshalField(raw, "gauge_bias", &restored.GaugeBias); err != nil {
		return snapshot{}, err
	}
	if err := unmarshalField(raw, "calibrated", &restored.Calibrated); err != nil {
		return snapshot{}, err
	}
	if err := unmarshalField(raw, "roughness", &restored.Roughness); err != nil {
		return snapshot{}, err
	}
	if err := unmarshalField(raw, "tow_load", &restored.TowLoad); err != nil {
		return snapshot{}, err
	}
	if err := unmarshalField(raw, "sites", &restored.Sites); err != nil {
		return snapshot{}, err
	}
	if err := unmarshalField(raw, "patches", &restored.Patches); err != nil {
		return snapshot{}, err
	}
	if err := unmarshalField(raw, "next_patch_seq", &restored.NextPatchSeq); err != nil {
		return snapshot{}, err
	}
	if err := validateSnapshot(restored); err != nil {
		return snapshot{}, err
	}
	return restored, nil
}

func decoderAtEOF(decoder *json.Decoder) bool {
	var extra json.RawMessage
	err := decoder.Decode(&extra)
	return errors.Is(err, io.EOF)
}

func unmarshalField(raw map[string]json.RawMessage, key string, target any) error {
	value := bytes.TrimSpace(raw[key])
	if bytes.Equal(value, []byte("null")) {
		return fmt.Errorf("snapshot field %s is null", key)
	}
	if err := json.Unmarshal(value, target); err != nil {
		return err
	}
	return nil
}

func validateSnapshot(s snapshot) error {
	if s.Version != SnapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if !isFinite(s.Fuel) || s.Fuel < 0 ||
		!isFinite(s.GaugeBias) ||
		!isFinite(s.Roughness) || s.Roughness < 0 ||
		!isFinite(s.TowLoad) || s.TowLoad < 0 ||
		s.NextPatchSeq <= 0 {
		return errors.New("snapshot has invalid numeric state")
	}
	if s.Sites == nil || s.Patches == nil {
		return errors.New("snapshot is missing state maps")
	}

	for siteID, site := range s.Sites {
		if siteID == "" || site.SiteID != siteID ||
			!isFinite(site.RatePerTick) || site.RatePerTick < 0 ||
			!isFinite(site.Wear) || site.Wear < 0 {
			return errors.New("snapshot has an invalid leak site")
		}
		if site.PatchID != "" {
			patch, ok := s.Patches[site.PatchID]
			if !ok || patch.SiteID != siteID || patch.State != PatchActive ||
				patch.RemainingTicks <= 0 {
				return errors.New("snapshot has a dangling active patch")
			}
		}
	}

	activeBySite := make(map[string]string)
	for patchID, patch := range s.Patches {
		if patchID == "" || patch.PatchID != patchID {
			return errors.New("snapshot has an invalid patch id")
		}
		site, ok := s.Sites[patch.SiteID]
		if !ok {
			return errors.New("snapshot patch does not belong to a site")
		}
		if patch.LifeTicks <= 0 || patch.RemainingTicks < 0 ||
			patch.RemainingTicks > patch.LifeTicks {
			return errors.New("snapshot has an invalid patch life")
		}
		switch patch.State {
		case PatchActive:
			if patch.RemainingTicks <= 0 || site.PatchID != patchID {
				return errors.New("snapshot has an inconsistent active patch")
			}
			if previous, exists := activeBySite[patch.SiteID]; exists {
				return fmt.Errorf("snapshot has two active patches on site %s: %s and %s",
					patch.SiteID, previous, patchID)
			}
			activeBySite[patch.SiteID] = patchID
		case PatchExpired:
			if patch.RemainingTicks != 0 || site.PatchID == patchID {
				return errors.New("snapshot has an inconsistent expired patch")
			}
		case PatchRemoved:
			if site.PatchID == patchID {
				return errors.New("snapshot has an inconsistent removed patch")
			}
		default:
			return errors.New("snapshot has an unknown patch state")
		}
	}

	if s.TowLoad != 0 && len(activeBySite) > 0 {
		return errors.New("snapshot has a tow load under an active patch")
	}
	return nil
}

func (f *FuelLeakSeal) nextPatchIDLocked() string {
	for {
		patchID := fmt.Sprintf("patch-%d", f.nextPatchSeq)
		f.nextPatchSeq++
		if _, exists := f.patches[patchID]; !exists {
			return patchID
		}
	}
}

func (f *FuelLeakSeal) siteIDsLocked() []string {
	ids := make([]string, 0, len(f.sites))
	for siteID := range f.sites {
		ids = append(ids, siteID)
	}
	sort.Strings(ids)
	return ids
}

func (f *FuelLeakSeal) patchIDsLocked() []string {
	ids := make([]string, 0, len(f.patches))
	for patchID := range f.patches {
		ids = append(ids, patchID)
	}
	sort.Strings(ids)
	return ids
}

func (f *FuelLeakSeal) siteSealedLocked(site *LeakSite) bool {
	if site.PatchID == "" {
		return false
	}
	patch, ok := f.patches[site.PatchID]
	return ok && patch.State == PatchActive && patch.RemainingTicks > 0
}

func (f *FuelLeakSeal) activePatchCountLocked() int {
	count := 0
	for _, patch := range f.patches {
		if patch.State == PatchActive && patch.RemainingTicks > 0 {
			count++
		}
	}
	return count
}

func (f *FuelLeakSeal) tickLossesLocked(openSites []*LeakSite, siteLeaks map[string]float64) float64 {
	if len(openSites) == 0 || f.fuel <= 0 {
		return 0
	}

	factor := 1 + f.roughness
	var totalBase float64
	var nominalTotal float64
	for _, site := range openSites {
		totalBase += site.RatePerTick
		nominalTotal += site.RatePerTick * factor
	}
	if totalBase <= 0 {
		return 0
	}

	if math.IsInf(nominalTotal, 1) || nominalTotal >= f.fuel {
		return f.distributeLossLocked(openSites, f.fuel, siteLeaks)
	}

	for _, site := range openSites {
		siteLeaks[site.SiteID] += site.RatePerTick * factor
	}
	return nominalTotal
}

func (f *FuelLeakSeal) distributeLossLocked(openSites []*LeakSite, loss float64, siteLeaks map[string]float64) float64 {
	if loss <= 0 || len(openSites) == 0 {
		return 0
	}

	var maxRate float64
	for _, site := range openSites {
		if site.RatePerTick > maxRate {
			maxRate = site.RatePerTick
		}
	}
	if maxRate <= 0 {
		return 0
	}
	var scaledTotal float64
	lastPositive := -1
	for index, site := range openSites {
		scaledTotal += site.RatePerTick / maxRate
		if site.RatePerTick > 0 {
			lastPositive = index
		}
	}

	var distributed float64
	for index, site := range openSites {
		var amount float64
		if site.RatePerTick <= 0 {
			amount = 0
		} else if index == lastPositive {
			amount = loss - distributed
		} else {
			weight := (site.RatePerTick / maxRate) / scaledTotal
			amount = loss * weight
		}
		siteLeaks[site.SiteID] += amount
		distributed += amount
	}
	return loss
}

func (f *FuelLeakSeal) agePatchesLocked() int {
	expired := 0
	for _, patchID := range f.patchIDsLocked() {
		patch := f.patches[patchID]
		if patch.State != PatchActive || patch.RemainingTicks <= 0 {
			continue
		}
		patch.RemainingTicks--
		if patch.RemainingTicks > 0 {
			continue
		}

		patch.State = PatchExpired
		expired++
		site, ok := f.sites[patch.SiteID]
		if !ok {
			continue
		}
		if site.PatchID == patchID {
			site.PatchID = ""
		}
		site.Wear += WearPerExpiry
		site.RatePerTick += WearPerExpiry
	}
	return expired
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
