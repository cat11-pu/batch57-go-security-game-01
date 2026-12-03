// Package task implements the field patch kit of a test-drive stage: one
// temporary patch per zone, the patch lifetime countdown, the shared zone
// lock with the formal repair and a snapshot of the whole kit.
package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	// ErrInvalidLife reports a kit constructed with a non-positive patch life.
	ErrInvalidLife = errors.New("FPK_INVALID_LIFE: patch life must be positive")
	// ErrInvalidZone reports a blank zone identity or an integrity outside
	// the closed range zero to one hundred.
	ErrInvalidZone = errors.New("FPK_INVALID_ZONE: zone identity or integrity is out of range")
	// ErrZoneUnknown reports a zone the kit does not know.
	ErrZoneUnknown = errors.New("FPK_ZONE_UNKNOWN: zone is not registered")
	// ErrPatchStack reports a second patch requested for a zone that already
	// carries one.
	ErrPatchStack = errors.New("FPK_PATCH_STACK: the zone already carries a field patch")
	// ErrRepairConflict reports a formal repair that is blocked by a patch or
	// a repair that is already running.
	ErrRepairConflict = errors.New("FPK_REPAIR_CONFLICT: formal repair is blocked or already running")
	// ErrPatchUnknown reports a peel without a known patch on the zone.
	ErrPatchUnknown = errors.New("FPK_PATCH_UNKNOWN: the zone carries no field patch")
	// ErrZoneLocked reports an action on a zone whose shared lock is held by
	// the other action.
	ErrZoneLocked = errors.New("FPK_ZONE_LOCKED: the zone lock is held by another action")
	// ErrPatchExpired reports a peel of a patch that already expired. The
	// fallback and the wear were applied once and are not repeated.
	ErrPatchExpired = errors.New("FPK_PATCH_EXPIRED: the field patch has already expired")
	// ErrTickRegression reports a tick earlier than the last processed tick.
	ErrTickRegression = errors.New("FPK_TICK_REGRESSION: the tick moves backwards")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("FPK_INVALID_SNAPSHOT: snapshot cannot be restored")
)

// expiryWear is the fixed wear a zone takes when its patch reaches the end of
// its life.
const expiryWear = 5

const snapshotVersion = 1

// ZoneView is a read-only copy of one zone together with its patch and lock
// state. PrePatch and RemainingLife are only meaningful while Patched is true;
// Locked covers the shared lock and Repairing tells whether the formal repair
// currently holds it.
type ZoneView struct {
	ZoneID        string
	Integrity     int
	PrePatch      int
	Patched       bool
	RemainingLife int
	Locked        bool
	Repairing     bool
}

// PatchStats summarizes the actions of one kit. Every counter grows only when
// the corresponding action succeeds.
type PatchStats struct {
	PatchesApplied int
	PatchesPeeled  int
	PatchesExpired int
	ImpactEvents   int
	RepairsDone    int
}

type lockOwner int

const (
	lockNone lockOwner = iota
	lockPatch
	lockRepair
)

// patchState is the single active patch allowed for a zone.
type patchState struct {
	prePatch      int
	remainingLife int
	appliedTick   int
	lastTick      int
}

// zoneState contains the current integrity and the one shared lock slot.
// expiredTombstone lets a later Peel distinguish an expired patch from a
// zone that never had an active patch or whose patch was peeled.
type zoneState struct {
	id               string
	integrity        int
	lock             lockOwner
	patch            *patchState
	expiredTombstone bool
}

// FieldPatchKit keeps the registered zones, the field patch of each zone and
// the lock shared by the patch and the formal repair.
type FieldPatchKit struct {
	mu        sync.Mutex
	patchLife int
	zones     map[string]*zoneState
	clockTick int
	hasClock  bool
	stats     PatchStats
}

type snapshotFile struct {
	Version   int            `json:"version"`
	ClockTick int            `json:"clockTick"`
	HasClock  bool           `json:"hasClock"`
	Stats     PatchStats     `json:"stats"`
	Zones     []zoneSnapshot `json:"zones"`
}

type zoneSnapshot struct {
	ZoneID           string         `json:"zoneId"`
	Integrity        int            `json:"integrity"`
	Lock             string         `json:"lock"`
	ExpiredTombstone bool           `json:"expiredTombstone"`
	Patch            *patchSnapshot `json:"patch,omitempty"`
}

type patchSnapshot struct {
	PrePatch      int `json:"prePatch"`
	RemainingLife int `json:"remainingLife"`
	AppliedTick   int `json:"appliedTick"`
	LastTick      int `json:"lastTick"`
}

// NewFieldPatchKit creates a kit whose patches live for the given number of
// logical ticks. A non-positive life is retained as an invalid configuration;
// operations on the kit report ErrInvalidLife because the constructor has no
// error result.
func NewFieldPatchKit(patchLife int) *FieldPatchKit {
	return &FieldPatchKit{
		patchLife: patchLife,
		zones:     make(map[string]*zoneState),
	}
}

func (k *FieldPatchKit) lifeValid() bool {
	return k.patchLife > 0
}

func (k *FieldPatchKit) ensureZonesLocked() {
	if k.zones == nil {
		k.zones = make(map[string]*zoneState)
	}
}

func clampIntegrity(value int) int {
	switch {
	case value < 0:
		return 0
	case value > 100:
		return 100
	default:
		return value
	}
}

// RegisterZone adds a zone with an initial integrity between zero and one
// hundred. Registering an already known zone leaves its current state intact.
func (k *FieldPatchKit) RegisterZone(zoneID string, integrity int) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return ErrInvalidLife
	}
	if zoneID == "" || integrity < 0 || integrity > 100 {
		return ErrInvalidZone
	}

	k.ensureZonesLocked()
	if _, exists := k.zones[zoneID]; exists {
		return nil
	}
	k.zones[zoneID] = &zoneState{
		id:        zoneID,
		integrity: integrity,
		lock:      lockNone,
	}
	return nil
}

// ApplyPatch covers one zone with a temporary patch that lifts its integrity
// to liftTo for the configured lifetime. The patch records the pre-patch
// integrity and immediately takes the shared zone lock.
func (k *FieldPatchKit) ApplyPatch(zoneID string, liftTo, tick int) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return ErrInvalidLife
	}
	zone, ok := k.zones[zoneID]
	if !ok {
		return ErrZoneUnknown
	}
	if zone.patch != nil {
		return ErrPatchStack
	}
	if zone.lock == lockRepair {
		return ErrZoneLocked
	}
	if liftTo < 0 || liftTo > 100 {
		return ErrInvalidZone
	}

	zone.patch = &patchState{
		prePatch:      zone.integrity,
		remainingLife: k.patchLife,
		appliedTick:   tick,
		lastTick:      tick,
	}
	zone.integrity = liftTo
	zone.lock = lockPatch
	zone.expiredTombstone = false
	k.stats.PatchesApplied++
	return nil
}

// PeelPatch removes the active patch, keeps the current displayed integrity,
// voids the remaining lifetime and releases the shared lock immediately.
func (k *FieldPatchKit) PeelPatch(zoneID string, tick int) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return ErrInvalidLife
	}
	zone, ok := k.zones[zoneID]
	if !ok {
		return ErrPatchUnknown
	}
	if zone.lock == lockRepair {
		return ErrZoneLocked
	}
	if zone.patch == nil {
		if zone.expiredTombstone {
			return ErrPatchExpired
		}
		return ErrPatchUnknown
	}

	zone.patch = nil
	zone.lock = lockNone
	zone.expiredTombstone = false
	k.stats.PatchesPeeled++
	return nil
}

// TickPatches advances the logical clock. Due patches are processed in ascending
// zone identifier order. For each expiry the pre-patch fallback, fixed wear and
// lock release happen in one critical section, so no intermediate state is
// observable.
func (k *FieldPatchKit) TickPatches(tick int) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return ErrInvalidLife
	}
	if k.hasClock && tick < k.clockTick {
		return ErrTickRegression
	}

	k.clockTick = tick
	k.hasClock = true

	zoneIDs := make([]string, 0, len(k.zones))
	for zoneID, zone := range k.zones {
		if zone.patch != nil {
			zoneIDs = append(zoneIDs, zoneID)
		}
	}
	sort.Strings(zoneIDs)

	for _, zoneID := range zoneIDs {
		zone := k.zones[zoneID]
		patch := zone.patch
		if patch == nil {
			continue
		}

		if elapsed := tick - patch.lastTick; elapsed > 0 {
			patch.remainingLife -= elapsed
			patch.lastTick = tick
		}
		if patch.remainingLife <= 0 {
			k.expirePatchLocked(zone)
		}
	}
	return nil
}

// expirePatchLocked applies the deterministic expiry transition. The caller
// must hold k.mu.
func (k *FieldPatchKit) expirePatchLocked(zone *zoneState) {
	prePatch := zone.patch.prePatch

	// First restore the value recorded before the patch masked the zone.
	zone.integrity = prePatch
	// Then apply the one-time expiry wear and keep the integrity in range.
	zone.integrity = clampIntegrity(zone.integrity - expiryWear)

	// Finally remove the patch and release the shared lock atomically with
	// the integrity transition above.
	zone.patch = nil
	zone.lock = lockNone
	zone.expiredTombstone = true
	k.stats.PatchesExpired++
}

// ZoneState reports a read-only copy of one zone.
func (k *FieldPatchKit) ZoneState(zoneID string) (ZoneView, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return ZoneView{}, ErrInvalidLife
	}
	zone, ok := k.zones[zoneID]
	if !ok {
		return ZoneView{}, ErrZoneUnknown
	}

	view := ZoneView{
		ZoneID:    zone.id,
		Integrity: zone.integrity,
		Locked:    zone.lock != lockNone,
		Repairing: zone.lock == lockRepair,
	}
	if zone.patch != nil {
		view.Patched = true
		view.PrePatch = zone.patch.prePatch
		view.RemainingLife = zone.patch.remainingLife
	}
	return view, nil
}

// RepairBlocked reports whether an active patch currently blocks the formal
// repair of a zone.
func (k *FieldPatchKit) RepairBlocked(zoneID string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return false
	}
	zone, ok := k.zones[zoneID]
	return ok && zone.patch != nil
}

// StartRepair takes the shared zone lock for a formal repair. A patch or an
// already running repair owns the lock and rejects the request.
func (k *FieldPatchKit) StartRepair(zoneID string, tick int) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return ErrInvalidLife
	}
	zone, ok := k.zones[zoneID]
	if !ok {
		return ErrZoneUnknown
	}
	if zone.patch != nil || zone.lock == lockPatch || zone.lock == lockRepair {
		return ErrRepairConflict
	}

	zone.lock = lockRepair
	return nil
}

// FinishRepair adds the repaired integrity, capped at one hundred, and
// releases the shared zone lock. Only the repair owner can finish it.
func (k *FieldPatchKit) FinishRepair(zoneID string, amount int) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return ErrInvalidLife
	}
	zone, ok := k.zones[zoneID]
	if !ok {
		return ErrZoneUnknown
	}
	if zone.lock != lockRepair {
		return ErrRepairConflict
	}

	zone.integrity = clampIntegrity(zone.integrity + amount)
	zone.lock = lockNone
	k.stats.RepairsDone++
	return nil
}

// ImpactDuringPatch records one impact event and applies ordinary damage unless
// the impact lands on the exact tick the current patch was applied. That
// opening-tick impact is counted only and does not change integrity.
func (k *FieldPatchKit) ImpactDuringPatch(zoneID string, force, tick int) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return ErrInvalidLife
	}
	zone, ok := k.zones[zoneID]
	if !ok {
		return ErrZoneUnknown
	}
	if force < 0 {
		return ErrInvalidZone
	}

	openingTickImpact := zone.patch != nil && tick == zone.patch.appliedTick
	if !openingTickImpact {
		zone.integrity = clampIntegrity(zone.integrity - force)
	}
	k.stats.ImpactEvents++
	return nil
}

// PatchCount reports how many zones currently carry an active patch.
func (k *FieldPatchKit) PatchCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return 0
	}

	count := 0
	for _, zone := range k.zones {
		if zone.patch != nil {
			count++
		}
	}
	return count
}

// Snapshot serializes the zones, patch pre-patch values and lifetimes, shared
// locks, logical clock and counters. Zone entries are sorted by identifier so
// identical state produces identical bytes.
func (k *FieldPatchKit) Snapshot() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return nil, ErrInvalidLife
	}

	zones := make([]zoneSnapshot, 0, len(k.zones))
	for _, zone := range k.zones {
		entry := zoneSnapshot{
			ZoneID:           zone.id,
			Integrity:        zone.integrity,
			ExpiredTombstone: zone.expiredTombstone,
		}
		switch zone.lock {
		case lockPatch:
			entry.Lock = "patch"
		case lockRepair:
			entry.Lock = "repair"
		default:
			entry.Lock = "none"
		}
		if zone.patch != nil {
			entry.Patch = &patchSnapshot{
				PrePatch:      zone.patch.prePatch,
				RemainingLife: zone.patch.remainingLife,
				AppliedTick:   zone.patch.appliedTick,
				LastTick:      zone.patch.lastTick,
			}
		}
		zones = append(zones, entry)
	}
	sort.Slice(zones, func(i, j int) bool {
		return zones[i].ZoneID < zones[j].ZoneID
	})

	data, err := json.Marshal(snapshotFile{
		Version:   snapshotVersion,
		ClockTick: k.clockTick,
		HasClock:  k.hasClock,
		Stats:     k.stats,
		Zones:     zones,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore validates the complete snapshot and only then replaces the live
// state. Any malformed or internally inconsistent snapshot returns
// ErrInvalidSnapshot and leaves the receiver unchanged.
func (k *FieldPatchKit) Restore(data []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !k.lifeValid() {
		return ErrInvalidLife
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if !validStats(snapshot.Stats) {
		return ErrInvalidSnapshot
	}

	zones := make(map[string]*zoneState, len(snapshot.Zones))
	for _, entry := range snapshot.Zones {
		if entry.ZoneID == "" || entry.Integrity < 0 || entry.Integrity > 100 {
			return ErrInvalidSnapshot
		}
		if _, exists := zones[entry.ZoneID]; exists {
			return ErrInvalidSnapshot
		}

		zone := &zoneState{
			id:               entry.ZoneID,
			integrity:        entry.Integrity,
			expiredTombstone: entry.ExpiredTombstone,
			lock:             lockNone,
		}

		switch entry.Lock {
		case "none":
			if entry.Patch != nil {
				return ErrInvalidSnapshot
			}
		case "patch":
			patch := entry.Patch
			if patch == nil || patch.PrePatch < 0 || patch.PrePatch > 100 || patch.RemainingLife <= 0 {
				return ErrInvalidSnapshot
			}
			zone.lock = lockPatch
			zone.patch = &patchState{
				prePatch:      patch.PrePatch,
				remainingLife: patch.RemainingLife,
				appliedTick:   patch.AppliedTick,
				lastTick:      patch.LastTick,
			}
		case "repair":
			if entry.Patch != nil {
				return ErrInvalidSnapshot
			}
			zone.lock = lockRepair
		default:
			return ErrInvalidSnapshot
		}

		zones[entry.ZoneID] = zone
	}

	k.zones = zones
	k.stats = snapshot.Stats
	k.clockTick = snapshot.ClockTick
	k.hasClock = snapshot.HasClock
	return nil
}

func validStats(stats PatchStats) bool {
	return stats.PatchesApplied >= 0 &&
		stats.PatchesPeeled >= 0 &&
		stats.PatchesExpired >= 0 &&
		stats.ImpactEvents >= 0 &&
		stats.RepairsDone >= 0
}

// Stats summarizes the actions of the kit.
func (k *FieldPatchKit) Stats() PatchStats {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.stats
}
