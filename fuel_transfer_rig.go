package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrNotParked reports a hose request while either vehicle is moving or is
	// not locked in the parked position.
	ErrNotParked = errors.New("FTR_NOT_PARKED")
	// ErrHoseBusy reports that a hose or a vehicle pair already serves another
	// running transfer.
	ErrHoseBusy = errors.New("FTR_HOSE_BUSY")
	// ErrReserveLock reports that the source side holds no oil above its
	// reserve line, so nothing may leave the tank.
	ErrReserveLock = errors.New("FTR_RESERVE_LOCK")
	// ErrTankFull reports that the receiving tank has no space left.
	ErrTankFull = errors.New("FTR_TANK_FULL")
	// ErrSessionUnknown reports a session number the rig never handed out.
	ErrSessionUnknown = errors.New("FTR_SESSION_UNKNOWN")
	// ErrSameVehicle reports that both hose ends name the same vehicle.
	ErrSameVehicle = errors.New("FTR_SAME_VEHICLE")
	// ErrVehicleUnknown reports a vehicle id that was never registered.
	ErrVehicleUnknown = errors.New("FTR_VEHICLE_UNKNOWN")
	// ErrVehicleExists reports a repeated registration of the same vehicle id.
	ErrVehicleExists = errors.New("FTR_VEHICLE_EXISTS")
	// ErrInvalidVehicle reports tank numbers that cannot describe a vehicle.
	ErrInvalidVehicle = errors.New("FTR_INVALID_VEHICLE")
	// ErrHoseUnknown reports a hose number the rig never handed out or one that
	// was already closed.
	ErrHoseUnknown = errors.New("FTR_HOSE_UNKNOWN")
	// ErrSessionPaused reports an advance request against a session that was
	// stopped and has to be resumed first.
	ErrSessionPaused = errors.New("FTR_SESSION_PAUSED")
	// ErrSessionClosed reports an action on a session that already reached its
	// final phase and never moves again.
	ErrSessionClosed = errors.New("FTR_SESSION_CLOSED")
	// ErrSessionBusy reports that another advance for the same session is in
	// flight. An implementation that serializes advances never returns it.
	ErrSessionBusy = errors.New("FTR_SESSION_BUSY")
	// ErrInvalidTicks reports a non-positive tick count.
	ErrInvalidTicks = errors.New("FTR_INVALID_TICKS")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("FTR_INVALID_SNAPSHOT")
)

// Hose port phases. A port is attached while it holds a clean coupling, flowing
// while its session advances, and closed once it is uncoupled for good.
const (
	HoseAttached = "attached"
	HoseFlowing  = "flowing"
	HoseClosed   = "closed"
)

// Transfer session phases. A session starts flowing, can be paused back to
// attached, and ends either completed (the receiving tank filled up) or
// aborted (the hose was closed). Final phases never move back.
const (
	SessionAttached  = "attached"
	SessionFlowing   = "flowing"
	SessionCompleted = "completed"
	SessionAborted   = "aborted"
)

// RigConfig carries the fixed settings of one transfer rig.
type RigConfig struct {
	// HoseRate is the rated oil volume one hose may move during a single
	// logical tick. It is also the ceiling every tick is measured against.
	HoseRate int
}

// HosePort is one hose coupling between two vehicles.
type HosePort struct {
	ID     string
	FromID string
	ToID   string
	State  string
}

// TransferSession is one end-to-end transfer between a source vehicle and a
// receiving vehicle over one hose.
type TransferSession struct {
	ID          string
	HoseID      string
	FromID      string
	ToID        string
	State       string
	Transferred int
	Truncated   int
}

// TickResult reports what one advance call committed.
type TickResult struct {
	SessionID string
	Ticks     int
	Moved     int
	Truncated int
	FromFuel  int
	ToFuel    int
	State     string
}

// SessionStats reports the running totals of one session.
type SessionStats struct {
	SessionID   string
	State       string
	Transferred int
	Truncated   int
	Ticks       int
}

// FuelTransferRig controls vehicle-to-vehicle fuel transfer: registrations,
// parking locks, hose couplings, transfer sessions, tick accounting, snapshots
// and per-session statistics.
type FuelTransferRig struct {
	cfg RigConfig
}

// NewFuelTransferRig creates a rig with the given settings. Nothing is
// registered yet.
func NewFuelTransferRig(cfg RigConfig) *FuelTransferRig {
	return &FuelTransferRig{cfg: cfg}
}

// RegisterVehicle adds a vehicle with its tank ceiling, reserve line and
// current fuel load. The vehicle starts unlocked. A repeated id is refused and
// keeps the stored numbers untouched.
func (r *FuelTransferRig) RegisterVehicle(id string, tankCap, reserve, fuel int) error {
	return errNotImplemented
}

// ParkVehicle locks or releases the parking brake of a vehicle. Both ends of a
// hose must be locked before the hose can be opened.
func (r *FuelTransferRig) ParkVehicle(id string, parked bool) error {
	return errNotImplemented
}

// OpenHose couples a hose from one vehicle to another and reports the port. The
// port starts attached. Opening is refused when either end is unlocked, when
// both ends name the same vehicle, when the receiving tank has no space left or
// when the source holds nothing above its reserve line; a refused opening
// leaves no coupling behind.
func (r *FuelTransferRig) OpenHose(fromID, toID string) (HosePort, error) {
	return HosePort{}, errNotImplemented
}

// CloseHose uncouples a port for good. A running session on that port is
// aborted; its transferred volume stays in the statistics and is never counted
// again.
func (r *FuelTransferRig) CloseHose(hoseID string) error {
	return errNotImplemented
}

// StartTransfer opens the valve of an attached port and creates the session
// that drives the flow. The session starts in the flowing phase. A port or a
// vehicle pair that already serves a running session is refused.
func (r *FuelTransferRig) StartTransfer(hoseID string) (*TransferSession, error) {
	return nil, errNotImplemented
}

// TickTransfer advances one session by the requested number of logical ticks.
// Each tick moves at most the rated hose flow, at most what the source holds
// above its reserve line and at most the space left in the receiving tank; the
// three bounds are applied together and a tick commits both tank sides at once.
// A shortfall caused by a nearly full receiver is recorded as truncated volume
// and is never carried into a later tick. A call that cannot advance any
// further returns the volume already committed together with the blocking
// error. A receiving tank that fills up during the call ends the session in the
// completed phase.
func (r *FuelTransferRig) TickTransfer(sessionID string, ticks int) (TickResult, error) {
	return TickResult{}, errNotImplemented
}

// StopTransfer interrupts a running session without uncoupling the hose. The
// session returns to the attached phase with its totals kept, and may be
// resumed later. Already finished sessions are refused.
func (r *FuelTransferRig) StopTransfer(sessionID string) error {
	return errNotImplemented
}

// ResumeSession continues a stopped session on the same session number. Only a
// session of this rig can be resumed, a resumed session keeps its transferred
// volume and never moves backwards, and a finished session is refused.
func (r *FuelTransferRig) ResumeSession(sessionID string) (*TransferSession, error) {
	return nil, errNotImplemented
}

// Snapshot serializes the hose couplings, session phases, transferred volumes
// and truncation counters of the rig.
func (r *FuelTransferRig) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the rig state with the snapshot content. Damaged data is
// refused and leaves the current state untouched; restoring the same snapshot
// twice yields the same state.
func (r *FuelTransferRig) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the running totals of one session.
func (r *FuelTransferRig) Stats(sessionID string) (SessionStats, error) {
	return SessionStats{}, errNotImplemented
}
