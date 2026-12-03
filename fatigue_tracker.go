package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
)

var (
	// ErrZoneUnknown reports a zone name that was never registered with the
	// tracker.
	ErrZoneUnknown = errors.New("FT_ZONE_UNKNOWN: the zone is not registered")
	// ErrZoneFull reports a repair on a zone whose integrity is already full.
	ErrZoneFull = errors.New("FT_ZONE_FULL: the zone integrity is already full")
	// ErrSwapLine reports a section replacement or a swap line adjustment that
	// falls outside the allowed range.
	ErrSwapLine = errors.New("FT_SWAP_LINE: the zone integrity is above its swap line")
	// ErrSectionLocked reports a second section replacement of the same zone in
	// one tick.
	ErrSectionLocked = errors.New("FT_SECTION_LOCKED: the zone section was already swapped in this tick")
	// ErrFatigueCap reports an impact on a zone whose fatigue already sits on
	// its cap.
	ErrFatigueCap = errors.New("FT_FATIGUE_CAP: the zone fatigue is at its cap")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("FT_SNAPSHOT_INVALID: the snapshot cannot be restored")
)

// FatigueConfig carries the bounds and the initial registry of the tracker.
// MaxIntegrity is the full value of a zone, SwapLine is the default section
// swap line of every registered zone, AmplifyThreshold is the fatigue level
// above which impacts are amplified, AmplifyScale is that amplification and
// FatigueCap is the highest fatigue a zone can carry.
type FatigueConfig struct {
	Zones            []string
	MaxIntegrity     float64
	SwapLine         float64
	AmplifyThreshold float64
	AmplifyScale     float64
	FatigueCap       float64
}

// ImpactResult describes one impact as it was settled against a zone.
type ImpactResult struct {
	Zone      string
	Tick      int64
	Requested float64
	Scale     float64
	Applied   float64
	Integrity float64
	Fatigue   float64
}

// SectionSwap records one successful section replacement.
type SectionSwap struct {
	Zone            string
	Tick            int64
	IntegrityBefore float64
	FatigueBefore   float64
}

// ZoneFatigue is the ledger of one registered zone: its integrity, its
// fatigue, its swap line and the last section replacement.
type ZoneFatigue struct {
	Zone         string
	Integrity    float64
	Fatigue      float64
	SwapLine     float64
	Swaps        int
	LastSwap     SectionSwap
	HasSwapped   bool
	LastSwapTick int64
}

// FatigueStats summarizes the zones and the activity of one tracker.
type FatigueStats struct {
	Zones          int
	Impacts        int
	Repairs        int
	Swaps          int
	Critical       int
	TotalIntegrity float64
	TotalFatigue   float64
}

// FatigueTracker keeps the integrity and fatigue of every zone of one vehicle
// and settles impacts, repairs and section replacements.
type FatigueTracker struct {
	mu      sync.RWMutex
	cfg     FatigueConfig
	zones   map[string]*ZoneFatigue
	impacts int
	repairs int
	swaps   int
}

const snapshotVersion = 1

type snapshotDocument struct {
	Version int           `json:"version"`
	Config  FatigueConfig `json:"config"`
	State   snapshotState `json:"state"`
}

type snapshotState struct {
	Zones   []ZoneFatigue `json:"zones"`
	Impacts int           `json:"impacts"`
	Repairs int           `json:"repairs"`
	Swaps   int           `json:"swaps"`
}

// NewFatigueTracker creates a tracker for the zones named in the config.
func NewFatigueTracker(cfg FatigueConfig) *FatigueTracker {
	cfg.Zones = append([]string(nil), cfg.Zones...)

	tracker := &FatigueTracker{
		cfg:   cfg,
		zones: make(map[string]*ZoneFatigue, len(cfg.Zones)),
	}

	uniqueZones := cfg.Zones[:0]
	for _, zone := range cfg.Zones {
		if _, exists := tracker.zones[zone]; exists {
			continue
		}
		uniqueZones = append(uniqueZones, zone)
		tracker.zones[zone] = &ZoneFatigue{
			Zone:      zone,
			Integrity: cfg.MaxIntegrity,
			SwapLine:  cfg.SwapLine,
		}
	}
	tracker.cfg.Zones = uniqueZones

	return tracker
}

// Impact settles one impact against a zone and reports the integrity and
// fatigue left behind.
func (f *FatigueTracker) Impact(zone string, amount float64, tick int64) (ImpactResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	state, ok := f.zones[zone]
	if !ok {
		return ImpactResult{}, ErrZoneUnknown
	}

	result := ImpactResult{
		Zone:      zone,
		Tick:      tick,
		Requested: amount,
		Scale:     f.damageScale(state),
		Integrity: state.Integrity,
		Fatigue:   state.Fatigue,
	}
	if amount <= 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return result, nil
	}
	if state.Fatigue >= f.cfg.FatigueCap {
		return ImpactResult{}, ErrFatigueCap
	}

	applied := amount * result.Scale
	remaining := state.Integrity
	if remaining < 0 {
		remaining = 0
	}
	if math.IsInf(applied, 0) || applied > remaining {
		applied = remaining
	}
	if applied < 0 {
		applied = 0
	}

	fatigueDelta := 0.0
	if f.cfg.MaxIntegrity > 0 {
		fatigueDelta = applied / f.cfg.MaxIntegrity * 100
	}

	state.Integrity -= applied
	state.Fatigue += fatigueDelta
	if state.Fatigue > f.cfg.FatigueCap {
		state.Fatigue = f.cfg.FatigueCap
	}
	f.impacts++

	result.Applied = applied
	result.Integrity = state.Integrity
	result.Fatigue = state.Fatigue
	return result, nil
}

// RepairZone restores integrity without touching fatigue.
func (f *FatigueTracker) RepairZone(zone string, amount float64, tick int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	state, ok := f.zones[zone]
	if !ok {
		return ErrZoneUnknown
	}
	if state.Integrity >= f.cfg.MaxIntegrity {
		return ErrZoneFull
	}
	if amount <= 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return nil
	}

	state.Integrity += amount
	if state.Integrity > f.cfg.MaxIntegrity {
		state.Integrity = f.cfg.MaxIntegrity
	}
	f.repairs++
	return nil
}

// FatigueOf reports the fatigue of a zone.
func (f *FatigueTracker) FatigueOf(zone string) (float64, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	state, ok := f.zones[zone]
	if !ok {
		return 0, ErrZoneUnknown
	}
	return state.Fatigue, nil
}

// IntegrityOf reports the integrity of a zone.
func (f *FatigueTracker) IntegrityOf(zone string) (float64, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	state, ok := f.zones[zone]
	if !ok {
		return 0, ErrZoneUnknown
	}
	return state.Integrity, nil
}

// DamageScale reports the factor applied to the next impact on a zone.
func (f *FatigueTracker) DamageScale(zone string) float64 {
	f.mu.RLock()
	defer f.mu.RUnlock()

	state, ok := f.zones[zone]
	if !ok {
		return 1.0
	}
	return f.damageScale(state)
}

// CanSwap reports whether the zone integrity allows a section replacement.
func (f *FatigueTracker) CanSwap(zone string) (bool, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	state, ok := f.zones[zone]
	if !ok {
		return false, ErrZoneUnknown
	}
	return state.Integrity <= state.SwapLine, nil
}

// SwapSection replaces the section of a zone and clears its fatigue.
func (f *FatigueTracker) SwapSection(zone string, tick int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	state, ok := f.zones[zone]
	if !ok {
		return ErrZoneUnknown
	}
	if state.HasSwapped && state.LastSwapTick == tick {
		return ErrSectionLocked
	}
	if state.Integrity > state.SwapLine {
		return ErrSwapLine
	}

	state.LastSwap = SectionSwap{
		Zone:            zone,
		Tick:            tick,
		IntegrityBefore: state.Integrity,
		FatigueBefore:   state.Fatigue,
	}
	state.HasSwapped = true
	state.LastSwapTick = tick
	state.Swaps++
	state.Integrity = f.cfg.MaxIntegrity
	state.Fatigue = 0
	f.swaps++
	return nil
}

// SetSwapLine moves the swap line of one zone within its legal range.
func (f *FatigueTracker) SetSwapLine(zone string, line float64) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	state, ok := f.zones[zone]
	if !ok {
		return ErrZoneUnknown
	}
	if math.IsNaN(line) || math.IsInf(line, 0) || line <= 0 || line > f.cfg.MaxIntegrity {
		return ErrSwapLine
	}

	state.SwapLine = line
	return nil
}

// Snapshot serializes the zones, their fatigue and the configured bounds.
func (f *FatigueTracker) Snapshot() ([]byte, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	config := f.cfg
	config.Zones = append([]string(nil), f.cfg.Zones...)

	state := snapshotState{
		Zones:   make([]ZoneFatigue, 0, len(config.Zones)),
		Impacts: f.impacts,
		Repairs: f.repairs,
		Swaps:   f.swaps,
	}
	for _, zone := range config.Zones {
		zoneState, ok := f.zones[zone]
		if !ok {
			continue
		}
		state.Zones = append(state.Zones, *zoneState)
	}

	return json.Marshal(snapshotDocument{
		Version: snapshotVersion,
		Config:  config,
		State:   state,
	})
}

// Restore replaces the tracker state with the snapshot content.
func (f *FatigueTracker) Restore(data []byte) error {
	var document snapshotDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	if err := validateSnapshot(document); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}

	zoneStates := make(map[string]*ZoneFatigue, len(document.State.Zones))
	for i := range document.State.Zones {
		zoneState := document.State.Zones[i]
		zoneStates[zoneState.Zone] = &zoneState
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.cfg = document.Config
	f.zones = zoneStates
	f.impacts = document.State.Impacts
	f.repairs = document.State.Repairs
	f.swaps = document.State.Swaps
	return nil
}

// Stats summarizes the zones and the activity counters of the tracker.
func (f *FatigueTracker) Stats() FatigueStats {
	f.mu.RLock()
	defer f.mu.RUnlock()

	stats := FatigueStats{
		Zones:   len(f.zones),
		Impacts: f.impacts,
		Repairs: f.repairs,
		Swaps:   f.swaps,
	}
	for _, state := range f.zones {
		stats.TotalIntegrity += state.Integrity
		stats.TotalFatigue += state.Fatigue
		if state.Fatigue > f.cfg.AmplifyThreshold {
			stats.Critical++
		}
	}
	return stats
}

func (f *FatigueTracker) damageScale(state *ZoneFatigue) float64 {
	if state.Fatigue > f.cfg.AmplifyThreshold {
		return f.cfg.AmplifyScale
	}
	return 1.0
}

func validateSnapshot(document snapshotDocument) error {
	if document.Version != snapshotVersion {
		return errors.New("unsupported snapshot version")
	}
	if !isFinitePositive(document.Config.MaxIntegrity) {
		return errors.New("invalid maximum integrity")
	}
	if !isFinite(document.Config.SwapLine) ||
		document.Config.SwapLine <= 0 ||
		document.Config.SwapLine > document.Config.MaxIntegrity {
		return errors.New("invalid default swap line")
	}
	if !isFinite(document.Config.AmplifyThreshold) ||
		document.Config.AmplifyThreshold < 0 {
		return errors.New("invalid amplification threshold")
	}
	if !isFinite(document.Config.AmplifyScale) ||
		document.Config.AmplifyScale <= 0 {
		return errors.New("invalid amplification scale")
	}
	if !isFinitePositive(document.Config.FatigueCap) {
		return errors.New("invalid fatigue cap")
	}
	if document.State.Impacts < 0 ||
		document.State.Repairs < 0 ||
		document.State.Swaps < 0 {
		return errors.New("invalid activity counters")
	}

	configured := make(map[string]struct{}, len(document.Config.Zones))
	for _, zone := range document.Config.Zones {
		if zone == "" {
			return errors.New("empty zone name")
		}
		if _, exists := configured[zone]; exists {
			return errors.New("duplicate configured zone")
		}
		configured[zone] = struct{}{}
	}
	if len(configured) != len(document.State.Zones) {
		return errors.New("zone registry mismatch")
	}

	seen := make(map[string]struct{}, len(document.State.Zones))
	totalSwaps := 0
	for i := range document.State.Zones {
		zoneState := &document.State.Zones[i]
		if _, exists := configured[zoneState.Zone]; !exists {
			return fmt.Errorf("unregistered zone %q", zoneState.Zone)
		}
		if _, exists := seen[zoneState.Zone]; exists {
			return fmt.Errorf("duplicate zone state %q", zoneState.Zone)
		}
		seen[zoneState.Zone] = struct{}{}

		if !isFinite(zoneState.Integrity) ||
			zoneState.Integrity < 0 ||
			zoneState.Integrity > document.Config.MaxIntegrity {
			return fmt.Errorf("invalid integrity for zone %q", zoneState.Zone)
		}
		if !isFinite(zoneState.Fatigue) ||
			zoneState.Fatigue < 0 ||
			zoneState.Fatigue > document.Config.FatigueCap {
			return fmt.Errorf("invalid fatigue for zone %q", zoneState.Zone)
		}
		if !isFinite(zoneState.SwapLine) ||
			zoneState.SwapLine <= 0 ||
			zoneState.SwapLine > document.Config.MaxIntegrity {
			return fmt.Errorf("invalid swap line for zone %q", zoneState.Zone)
		}
		if zoneState.Swaps < 0 {
			return fmt.Errorf("invalid swap count for zone %q", zoneState.Zone)
		}
		if zoneState.HasSwapped {
			if zoneState.Swaps == 0 ||
				zoneState.LastSwap.Zone != zoneState.Zone ||
				zoneState.LastSwap.Tick != zoneState.LastSwapTick {
				return fmt.Errorf("invalid last swap for zone %q", zoneState.Zone)
			}
		} else if zoneState.Swaps != 0 {
			return fmt.Errorf("invalid swap history for zone %q", zoneState.Zone)
		}
		totalSwaps += zoneState.Swaps
	}

	if totalSwaps != document.State.Swaps {
		return errors.New("swap counter mismatch")
	}
	return nil
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func isFinitePositive(value float64) bool {
	return isFinite(value) && value > 0
}
