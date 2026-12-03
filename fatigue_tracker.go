package task

import (
	"errors"
	"sync"
)

// errNotImplemented is returned by every operation whose behaviour is still
// missing from this package.
var errNotImplemented = errors.New("not implemented")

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

// NewFatigueTracker creates a tracker for the zones named in the config.
func NewFatigueTracker(cfg FatigueConfig) *FatigueTracker {
	return &FatigueTracker{}
}

// Impact settles one impact against a zone and reports the integrity and
// fatigue left behind.
func (f *FatigueTracker) Impact(zone string, amount float64, tick int64) (ImpactResult, error) {
	return ImpactResult{}, errNotImplemented
}

// RepairZone restores integrity without touching fatigue.
func (f *FatigueTracker) RepairZone(zone string, amount float64, tick int64) error {
	return errNotImplemented
}

// FatigueOf reports the fatigue of a zone.
func (f *FatigueTracker) FatigueOf(zone string) (float64, error) {
	return 0, errNotImplemented
}

// IntegrityOf reports the integrity of a zone.
func (f *FatigueTracker) IntegrityOf(zone string) (float64, error) {
	return 0, errNotImplemented
}

// DamageScale reports the factor applied to the next impact on a zone.
func (f *FatigueTracker) DamageScale(zone string) float64 {
	return 0
}

// CanSwap reports whether the zone integrity allows a section replacement.
func (f *FatigueTracker) CanSwap(zone string) (bool, error) {
	return false, errNotImplemented
}

// SwapSection replaces the section of a zone and clears its fatigue.
func (f *FatigueTracker) SwapSection(zone string, tick int64) error {
	return errNotImplemented
}

// SetSwapLine moves the swap line of one zone within its legal range.
func (f *FatigueTracker) SetSwapLine(zone string, line float64) error {
	return errNotImplemented
}

// Snapshot serializes the zones, their fatigue and the configured bounds.
func (f *FatigueTracker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the tracker state with the snapshot content.
func (f *FatigueTracker) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the zones and the activity counters of the tracker.
func (f *FatigueTracker) Stats() FatigueStats {
	return FatigueStats{}
}
