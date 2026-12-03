package task

import "errors"

// errNotImplemented is returned by every entry point of the package until the
// zone damage settlement is written.
var errNotImplemented = errors.New("not implemented")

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

// DamageZoneMap keeps the five zones of every registered vehicle, settles
// impacts against the contact zone, lets overflow travel along the connection
// edges and repairs zones one at a time.
type DamageZoneMap struct{}

// NewDamageZoneMap creates a map that knows no vehicle yet.
func NewDamageZoneMap() *DamageZoneMap {
	return &DamageZoneMap{}
}

// RegisterVehicle adds a vehicle with its five zones, every zone cap and the
// connection edges of every zone. Names outside the five zones, unknown or
// self adjacency, a non-positive cap, a duplicated zone or a second
// registration of the same identifier are all refused as one whole.
func (d *DamageZoneMap) RegisterVehicle(vehicleID string, zones []ZoneSpec) error {
	return errNotImplemented
}

// Impact settles one contact on a vehicle: the main zone first, then overflow
// along the connection edges. Every zone takes at most one deduction per
// impact and every edge carries overflow at most once.
func (d *DamageZoneMap) Impact(vehicleID string, point ImpactPoint) (ImpactResult, error) {
	return ImpactResult{}, errNotImplemented
}

// ZoneIntegrity reports the current integrity of one zone.
func (d *DamageZoneMap) ZoneIntegrity(vehicleID, zone string) (int, error) {
	return 0, errNotImplemented
}

// AdjacentZones returns the zones connected to the named zone in registration
// order.
func (d *DamageZoneMap) AdjacentZones(vehicleID, zone string) ([]string, error) {
	return nil, errNotImplemented
}

// RepairZone restores the named zone only, truncating the amount at the
// current cap of that zone. A request that names more than one zone is
// refused instead of being spread over the zones.
func (d *DamageZoneMap) RepairZone(vehicleID, zone string, amount int) error {
	return errNotImplemented
}

// ReplaceZone installs a new part in the named zone with a new integrity cap.
// Only that zone changes; the other zones keep their caps and integrity.
func (d *DamageZoneMap) ReplaceZone(vehicleID, zone string, newCap int) error {
	return errNotImplemented
}

// IsDisabled reports whether the vehicle has a zone at zero integrity.
func (d *DamageZoneMap) IsDisabled(vehicleID string) (bool, error) {
	return false, errNotImplemented
}

// Towable reports whether the vehicle has to be towed off the field, which is
// the case exactly while it is disabled.
func (d *DamageZoneMap) Towable(vehicleID string) (bool, error) {
	return false, errNotImplemented
}

// Snapshot serializes the zones, caps, adjacency, spill counters and disabled
// flags of every vehicle.
func (d *DamageZoneMap) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the live state with a snapshot. Data that cannot be read is
// refused and the live state stays as it was.
func (d *DamageZoneMap) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes vehicles, disabled vehicles, cumulative zone damage and
// spill events across the whole map.
func (d *DamageZoneMap) Stats() DamageStats {
	return DamageStats{}
}
