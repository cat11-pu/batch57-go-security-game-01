package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"unicode"
)

var (
	// ErrZoneUnknown reports an unknown vehicle, a zone name outside the five
	// zones of a vehicle, or a registration that cannot form five usable zones.
	// A rejected registration leaves the map unchanged.
	ErrZoneUnknown = errors.New("DZM_ZONE_UNKNOWN: vehicle or zone is not registered")
	// ErrImpactInvalid reports an impact value that is not positive or snapshot
	// bytes that cannot be restored. The live state is left untouched.
	ErrImpactInvalid = errors.New("DZM_IMPACT_INVALID: impact or snapshot data is not usable")
	// ErrVehicleDisabled reports an impact against a vehicle that already has a
	// zone at zero integrity.
	ErrVehicleDisabled = errors.New("DZM_VEHICLE_DISABLED: vehicle is disabled and refuses impacts")
	// ErrRepairForbidden reports a repair that does not name exactly one zone. A
	// repair is never redirected to another zone.
	ErrRepairForbidden = errors.New("DZM_REPAIR_FORBIDDEN: repair must stay inside the named zone")
	// ErrZoneCap reports a replacement cap that is not positive.
	ErrZoneCap = errors.New("DZM_ZONE_CAP: zone cap must be positive")
)

// Zone names a vehicle is built from. Every registration must carry exactly
// these five zones.
const (
	ZoneFront      = "front"
	ZoneCabin      = "cabin"
	ZoneChassis    = "chassis"
	ZoneBed        = "bed"
	ZoneSuspension = "suspension"
)

// SnapshotVersion identifies the snapshot layout written by Snapshot and
// accepted by Restore.
const SnapshotVersion = 1

// ZoneSpec is the registration of one zone: its name, the integrity cap of the
// zone and the zones connected to it.
type ZoneSpec struct {
	Name     string
	Cap      int
	Adjacent []string
}

// ImpactPoint is one contact on a vehicle: the zone the contact lands in and
// the size of the impact.
type ImpactPoint struct {
	Zone  string
	Value int
}

// SpillEdge reports one connection edge that carried overflow during an
// impact. Amount is the overflow offered to the zone, Deducted is the part
// that really left its integrity and Applied tells whether anything was
// deducted at all.
type SpillEdge struct {
	Zone     string
	Amount   int
	Deducted int
	Applied  bool
}

// ImpactResult is the settlement of one impact: the main zone, the part of the
// impact the main zone absorbed, the overflow that left it, every edge that
// carried overflow and the disabled state of the vehicle after the settlement.
type ImpactResult struct {
	MainZone string
	Absorbed int
	Overflow int
	Spills   []SpillEdge
	Disabled bool
}

// DamageStats summarizes a map: how many vehicles it knows, how many of them
// are disabled, the damage every zone has taken over time and how many spill
// events were recorded.
type DamageStats struct {
	Vehicles    int
	Disabled    int
	Deducted    map[string]int
	SpillEvents int
}

type zoneState struct {
	cap       int
	integrity int
	adjacent  []string
}

type vehicleState struct {
	zones       map[string]*zoneState
	deducted    map[string]int
	spillEvents int
	disabled    bool
}

type snapshotZone struct {
	Name      string   `json:"name"`
	Cap       int      `json:"cap"`
	Integrity int      `json:"integrity"`
	Adjacent  []string `json:"adjacent"`
}

type snapshotVehicle struct {
	ID          string         `json:"id"`
	Zones       []snapshotZone `json:"zones"`
	Deducted    map[string]int `json:"deducted"`
	SpillEvents int            `json:"spill_events"`
	Disabled    bool           `json:"disabled"`
}

type snapshotData struct {
	Version  int               `json:"version"`
	Vehicles []snapshotVehicle `json:"vehicles"`
}

var zoneNames = [...]string{
	ZoneFront,
	ZoneCabin,
	ZoneChassis,
	ZoneBed,
	ZoneSuspension,
}

// DamageZoneMap keeps the five zones of every registered vehicle, settles
// impacts against the contact zone, lets overflow travel along the connection
// edges and repairs zones one at a time.
type DamageZoneMap struct {
	mu       sync.Mutex
	vehicles map[string]*vehicleState
}

// NewDamageZoneMap creates a map that knows no vehicle yet.
func NewDamageZoneMap() *DamageZoneMap {
	return &DamageZoneMap{vehicles: make(map[string]*vehicleState)}
}

// RegisterVehicle adds a vehicle with its five zones, every zone cap and the
// connection edges of every zone. Names outside the five zones, unknown or
// self adjacency, a non-positive cap, a duplicated zone or a second
// registration of the same identifier are all refused as one whole.
func (d *DamageZoneMap) RegisterVehicle(vehicleID string, zones []ZoneSpec) error {
	state, err := buildVehicleState(zones)
	if err != nil {
		return err
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.vehicles == nil {
		d.vehicles = make(map[string]*vehicleState)
	}
	if _, exists := d.vehicles[vehicleID]; exists {
		return ErrZoneUnknown
	}
	d.vehicles[vehicleID] = state
	return nil
}

// Impact settles one contact on a vehicle: the main zone first, then overflow
// along the connection edges. Every zone takes at most one deduction per
// impact and every edge carries overflow at most once.
func (d *DamageZoneMap) Impact(vehicleID string, point ImpactPoint) (ImpactResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	vehicle, ok := d.vehicles[vehicleID]
	if !ok {
		return ImpactResult{}, ErrZoneUnknown
	}
	main, ok := vehicle.zones[point.Zone]
	if !ok {
		return ImpactResult{}, ErrZoneUnknown
	}
	if point.Value <= 0 {
		return ImpactResult{}, ErrImpactInvalid
	}
	if vehicle.disabled {
		return ImpactResult{}, ErrVehicleDisabled
	}

	absorbed := point.Value
	if absorbed > main.integrity {
		absorbed = main.integrity
	}
	overflow := point.Value - absorbed
	main.integrity -= absorbed
	vehicle.deducted[point.Zone] += absorbed

	result := ImpactResult{
		MainZone: point.Zone,
		Absorbed: absorbed,
		Overflow: overflow,
	}
	if overflow > 0 {
		for _, zoneName := range main.adjacent {
			neighbor := vehicle.zones[zoneName]
			deducted := overflow
			if deducted > neighbor.integrity {
				deducted = neighbor.integrity
			}
			if deducted > 0 {
				neighbor.integrity -= deducted
				vehicle.deducted[zoneName] += deducted
			}
			vehicle.spillEvents++
			result.Spills = append(result.Spills, SpillEdge{
				Zone:     zoneName,
				Amount:   overflow,
				Deducted: deducted,
				Applied:  deducted > 0,
			})
		}
	}
	vehicle.disabled = vehicleIsDisabled(vehicle)
	result.Disabled = vehicle.disabled
	return result, nil
}

// ZoneIntegrity reports the current integrity of one zone.
func (d *DamageZoneMap) ZoneIntegrity(vehicleID, zone string) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	vehicle, ok := d.vehicles[vehicleID]
	if !ok {
		return 0, ErrZoneUnknown
	}
	state, ok := vehicle.zones[zone]
	if !ok {
		return 0, ErrZoneUnknown
	}
	return state.integrity, nil
}

// AdjacentZones returns the zones connected to the named zone in registration
// order.
func (d *DamageZoneMap) AdjacentZones(vehicleID, zone string) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	vehicle, ok := d.vehicles[vehicleID]
	if !ok {
		return nil, ErrZoneUnknown
	}
	state, ok := vehicle.zones[zone]
	if !ok {
		return nil, ErrZoneUnknown
	}
	adjacent := make([]string, len(state.adjacent))
	copy(adjacent, state.adjacent)
	return adjacent, nil
}

// RepairZone restores the named zone only, truncating the amount at the
// current cap of that zone. A request that names more than one zone is
// refused instead of being spread over the zones.
func (d *DamageZoneMap) RepairZone(vehicleID, zone string, amount int) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	vehicle, ok := d.vehicles[vehicleID]
	if !ok {
		return ErrZoneUnknown
	}
	state, ok := vehicle.zones[zone]
	if !ok {
		if repairNamesMultipleZones(zone) {
			return ErrRepairForbidden
		}
		return ErrZoneUnknown
	}
	if amount <= 0 {
		return nil
	}
	if amount >= state.cap-state.integrity {
		state.integrity = state.cap
	} else {
		state.integrity += amount
	}
	vehicle.disabled = vehicleIsDisabled(vehicle)
	return nil
}

// ReplaceZone installs a new part in the named zone with a new integrity cap.
// Only that zone changes; the other zones keep their caps and integrity.
func (d *DamageZoneMap) ReplaceZone(vehicleID, zone string, newCap int) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	vehicle, ok := d.vehicles[vehicleID]
	if !ok {
		return ErrZoneUnknown
	}
	state, ok := vehicle.zones[zone]
	if !ok {
		return ErrZoneUnknown
	}
	if newCap <= 0 {
		return ErrZoneCap
	}
	state.cap = newCap
	state.integrity = newCap
	vehicle.disabled = vehicleIsDisabled(vehicle)
	return nil
}

// IsDisabled reports whether the vehicle has a zone at zero integrity.
func (d *DamageZoneMap) IsDisabled(vehicleID string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	vehicle, ok := d.vehicles[vehicleID]
	if !ok {
		return false, ErrZoneUnknown
	}
	return vehicle.disabled, nil
}

// Towable reports whether the vehicle has to be towed off the field, which is
// the case exactly while it is disabled.
func (d *DamageZoneMap) Towable(vehicleID string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	vehicle, ok := d.vehicles[vehicleID]
	if !ok {
		return false, ErrZoneUnknown
	}
	return vehicle.disabled, nil
}

// Snapshot serializes the zones, caps, adjacency, spill counters and disabled
// flags of every vehicle.
func (d *DamageZoneMap) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	ids := make([]string, 0, len(d.vehicles))
	for id := range d.vehicles {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	data := snapshotData{
		Version:  SnapshotVersion,
		Vehicles: make([]snapshotVehicle, 0, len(ids)),
	}
	for _, id := range ids {
		vehicle := d.vehicles[id]
		entry := snapshotVehicle{
			ID:          id,
			Zones:       make([]snapshotZone, 0, len(zoneNames)),
			Deducted:    make(map[string]int, len(zoneNames)),
			SpillEvents: vehicle.spillEvents,
			Disabled:    vehicle.disabled,
		}
		for _, name := range zoneNames {
			state := vehicle.zones[name]
			adjacent := make([]string, len(state.adjacent))
			copy(adjacent, state.adjacent)
			entry.Zones = append(entry.Zones, snapshotZone{
				Name:      name,
				Cap:       state.cap,
				Integrity: state.integrity,
				Adjacent:  adjacent,
			})
			entry.Deducted[name] = vehicle.deducted[name]
		}
		data.Vehicles = append(data.Vehicles, entry)
	}
	return json.Marshal(data)
}

// Restore replaces the live state with a snapshot. Data that cannot be read is
// refused and the live state stays as it was.
func (d *DamageZoneMap) Restore(data []byte) error {
	var snapshot *snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot == nil {
		return ErrImpactInvalid
	}
	if snapshot.Version != SnapshotVersion {
		return ErrImpactInvalid
	}

	vehicles := make(map[string]*vehicleState, len(snapshot.Vehicles))
	for _, entry := range snapshot.Vehicles {
		if _, exists := vehicles[entry.ID]; exists {
			return ErrImpactInvalid
		}
		vehicle, err := restoreVehicleState(entry)
		if err != nil {
			return ErrImpactInvalid
		}
		vehicles[entry.ID] = vehicle
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.vehicles = vehicles
	return nil
}

// Stats summarizes vehicles, disabled vehicles, cumulative zone damage and
// spill events across the whole map.
func (d *DamageZoneMap) Stats() DamageStats {
	d.mu.Lock()
	defer d.mu.Unlock()

	stats := DamageStats{Deducted: make(map[string]int, len(zoneNames))}
	for _, name := range zoneNames {
		stats.Deducted[name] = 0
	}
	for _, vehicle := range d.vehicles {
		stats.Vehicles++
		if vehicle.disabled {
			stats.Disabled++
		}
		for _, name := range zoneNames {
			stats.Deducted[name] += vehicle.deducted[name]
		}
		stats.SpillEvents += vehicle.spillEvents
	}
	return stats
}

func buildVehicleState(specs []ZoneSpec) (*vehicleState, error) {
	if len(specs) != len(zoneNames) {
		return nil, ErrZoneUnknown
	}

	vehicle := &vehicleState{
		zones:    make(map[string]*zoneState, len(zoneNames)),
		deducted: make(map[string]int, len(zoneNames)),
	}
	for _, name := range zoneNames {
		vehicle.deducted[name] = 0
	}
	for _, spec := range specs {
		if !knownZoneName(spec.Name) || spec.Cap <= 0 {
			return nil, ErrZoneUnknown
		}
		if _, exists := vehicle.zones[spec.Name]; exists {
			return nil, ErrZoneUnknown
		}
		vehicle.zones[spec.Name] = &zoneState{
			cap:       spec.Cap,
			integrity: spec.Cap,
		}
	}

	for _, spec := range specs {
		seen := make(map[string]bool, len(spec.Adjacent))
		adjacent := make([]string, 0, len(spec.Adjacent))
		for _, neighbor := range spec.Adjacent {
			if !knownZoneName(neighbor) || neighbor == spec.Name {
				return nil, ErrZoneUnknown
			}
			if _, exists := vehicle.zones[neighbor]; !exists {
				return nil, ErrZoneUnknown
			}
			if seen[neighbor] {
				continue
			}
			seen[neighbor] = true
			adjacent = append(adjacent, neighbor)
		}
		vehicle.zones[spec.Name].adjacent = adjacent
	}
	vehicle.disabled = vehicleIsDisabled(vehicle)
	return vehicle, nil
}

func restoreVehicleState(entry snapshotVehicle) (*vehicleState, error) {
	if len(entry.Zones) != len(zoneNames) {
		return nil, ErrImpactInvalid
	}
	if entry.SpillEvents < 0 {
		return nil, ErrImpactInvalid
	}

	vehicle := &vehicleState{
		zones:       make(map[string]*zoneState, len(zoneNames)),
		deducted:    make(map[string]int, len(zoneNames)),
		spillEvents: entry.SpillEvents,
	}
	for _, name := range zoneNames {
		vehicle.deducted[name] = 0
	}
	for _, zone := range entry.Zones {
		if !knownZoneName(zone.Name) || zone.Cap <= 0 {
			return nil, ErrImpactInvalid
		}
		if zone.Integrity < 0 || zone.Integrity > zone.Cap {
			return nil, ErrImpactInvalid
		}
		if _, exists := vehicle.zones[zone.Name]; exists {
			return nil, ErrImpactInvalid
		}
		vehicle.zones[zone.Name] = &zoneState{
			cap:       zone.Cap,
			integrity: zone.Integrity,
		}
	}
	for _, zone := range entry.Zones {
		seen := make(map[string]bool, len(zone.Adjacent))
		adjacent := make([]string, 0, len(zone.Adjacent))
		for _, neighbor := range zone.Adjacent {
			if !knownZoneName(neighbor) || neighbor == zone.Name {
				return nil, ErrImpactInvalid
			}
			if _, exists := vehicle.zones[neighbor]; !exists {
				return nil, ErrImpactInvalid
			}
			if seen[neighbor] {
				continue
			}
			seen[neighbor] = true
			adjacent = append(adjacent, neighbor)
		}
		vehicle.zones[zone.Name].adjacent = adjacent
	}

	for name, amount := range entry.Deducted {
		if !knownZoneName(name) || amount < 0 {
			return nil, ErrImpactInvalid
		}
		vehicle.deducted[name] = amount
	}
	vehicle.disabled = vehicleIsDisabled(vehicle)
	if vehicle.disabled != entry.Disabled {
		return nil, ErrImpactInvalid
	}
	return vehicle, nil
}

func vehicleIsDisabled(vehicle *vehicleState) bool {
	for _, name := range zoneNames {
		if vehicle.zones[name].integrity <= 0 {
			return true
		}
	}
	return false
}

func knownZoneName(name string) bool {
	for _, known := range zoneNames {
		if name == known {
			return true
		}
	}
	return false
}

func repairNamesMultipleZones(zone string) bool {
	if knownZoneName(zone) {
		return false
	}
	parts := strings.FieldsFunc(zone, func(r rune) bool {
		return r == ',' || r == '+' || r == ';' || r == '|' || r == '/' ||
			r == '&' || r == ':' || unicode.IsSpace(r)
	})
	found := false
	for _, part := range parts {
		if knownZoneName(part) {
			found = true
		}
	}
	return found
}
