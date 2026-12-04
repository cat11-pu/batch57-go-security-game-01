package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

type vehicleState struct {
	id      string
	tankCap int
	reserve int
	fuel    int
	parked  bool
}

type hoseState struct {
	port           HosePort
	ownerSessionID string
}

type sessionState struct {
	session TransferSession
	ticks   int
}

// FuelTransferRig controls vehicle-to-vehicle fuel transfer: registrations,
// parking locks, hose couplings, transfer sessions, tick accounting, snapshots
// and per-session statistics.
type FuelTransferRig struct {
	mu            sync.Mutex
	cfg           RigConfig
	vehicles      map[string]*vehicleState
	hoses         map[string]*hoseState
	sessions      map[string]*sessionState
	nextHoseID    int
	nextSessionID int
}

// NewFuelTransferRig creates a rig with the given settings. Nothing is
// registered yet.
func NewFuelTransferRig(cfg RigConfig) *FuelTransferRig {
	return &FuelTransferRig{
		cfg:           cfg,
		vehicles:      make(map[string]*vehicleState),
		hoses:         make(map[string]*hoseState),
		sessions:      make(map[string]*sessionState),
		nextHoseID:    1,
		nextSessionID: 1,
	}
}

// RegisterVehicle adds a vehicle with its tank ceiling, reserve line and
// current fuel load. The vehicle starts unlocked. A repeated id is refused and
// keeps the stored numbers untouched.
func (r *FuelTransferRig) RegisterVehicle(id string, tankCap, reserve, fuel int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.vehicles[id]; exists {
		return ErrVehicleExists
	}
	if !validVehicleNumbers(id, tankCap, reserve, fuel) {
		return ErrInvalidVehicle
	}

	r.vehicles[id] = &vehicleState{
		id:      id,
		tankCap: tankCap,
		reserve: reserve,
		fuel:    fuel,
	}
	return nil
}

// ParkVehicle locks or releases the parking brake of a vehicle. Both ends of a
// hose must be locked before the hose can be opened.
func (r *FuelTransferRig) ParkVehicle(id string, parked bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	vehicle, ok := r.vehicles[id]
	if !ok {
		return ErrVehicleUnknown
	}
	vehicle.parked = parked
	return nil
}

// OpenHose couples a hose from one vehicle to another and reports the port. The
// port starts attached. Opening is refused when either end is unlocked, when
// both ends name the same vehicle, when the receiving tank has no space left or
// when the source holds nothing above its reserve line; a refused opening
// leaves no coupling behind.
func (r *FuelTransferRig) OpenHose(fromID, toID string) (HosePort, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	from, ok := r.vehicles[fromID]
	if !ok {
		return HosePort{}, ErrVehicleUnknown
	}
	to, ok := r.vehicles[toID]
	if !ok {
		return HosePort{}, ErrVehicleUnknown
	}
	if fromID == toID {
		return HosePort{}, ErrSameVehicle
	}
	if !from.parked || !to.parked {
		return HosePort{}, ErrNotParked
	}
	if from.fuel-from.reserve <= 0 {
		return HosePort{}, ErrReserveLock
	}
	if to.tankCap-to.fuel <= 0 {
		return HosePort{}, ErrTankFull
	}
	if r.pairBusy(fromID, toID) {
		return HosePort{}, ErrHoseBusy
	}

	hoseID := "hose-" + strconv.Itoa(r.nextHoseID)
	r.nextHoseID++
	port := HosePort{
		ID:     hoseID,
		FromID: fromID,
		ToID:   toID,
		State:  HoseAttached,
	}
	r.hoses[hoseID] = &hoseState{port: port}
	return port, nil
}

// CloseHose uncouples a port for good. A running session on that port is
// aborted; its transferred volume stays in the statistics and is never counted
// again.
func (r *FuelTransferRig) CloseHose(hoseID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	hose, ok := r.hoses[hoseID]
	if !ok {
		return ErrHoseUnknown
	}
	if hose.port.State == HoseClosed {
		return nil
	}

	if session, ok := r.sessions[hose.ownerSessionID]; ok {
		if !finalSessionState(session.session.State) {
			session.session.State = SessionAborted
		}
	}
	hose.port.State = HoseClosed
	hose.ownerSessionID = ""
	return nil
}

// StartTransfer opens the valve of an attached port and creates the session
// that drives the flow. The session starts in the flowing phase. A port or a
// vehicle pair that already serves a running session is refused.
func (r *FuelTransferRig) StartTransfer(hoseID string) (*TransferSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	hose, ok := r.hoses[hoseID]
	if !ok || hose.port.State == HoseClosed {
		return nil, ErrHoseUnknown
	}
	if hose.ownerSessionID != "" || hose.port.State != HoseAttached {
		return nil, ErrHoseBusy
	}

	from, ok := r.vehicles[hose.port.FromID]
	if !ok {
		return nil, ErrVehicleUnknown
	}
	to, ok := r.vehicles[hose.port.ToID]
	if !ok {
		return nil, ErrVehicleUnknown
	}
	if !from.parked || !to.parked {
		return nil, ErrNotParked
	}
	if from.fuel-from.reserve <= 0 {
		return nil, ErrReserveLock
	}
	if to.tankCap-to.fuel <= 0 {
		return nil, ErrTankFull
	}
	if r.pairBusy(from.id, to.id) {
		return nil, ErrHoseBusy
	}

	sessionID := "sess-" + strconv.Itoa(r.nextSessionID)
	r.nextSessionID++
	session := &sessionState{
		session: TransferSession{
			ID:     sessionID,
			HoseID: hose.port.ID,
			FromID: from.id,
			ToID:   to.id,
			State:  SessionFlowing,
		},
	}
	r.sessions[sessionID] = session
	hose.port.State = HoseFlowing
	hose.ownerSessionID = sessionID

	out := session.session
	return &out, nil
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
	r.mu.Lock()
	defer r.mu.Unlock()

	session, ok := r.sessions[sessionID]
	if !ok {
		return TickResult{SessionID: sessionID}, ErrSessionUnknown
	}

	hose := r.hoses[session.session.HoseID]
	from := r.vehicles[session.session.FromID]
	to := r.vehicles[session.session.ToID]
	result := tickResult(session, from, to)

	if ticks <= 0 {
		return result, ErrInvalidTicks
	}
	switch session.session.State {
	case SessionAborted:
		return result, ErrSessionClosed
	case SessionCompleted:
		return result, ErrTankFull
	case SessionAttached:
		return result, ErrSessionPaused
	case SessionFlowing:
	default:
		return result, ErrSessionClosed
	}

	if hose == nil || hose.port.State == HoseClosed {
		return result, ErrHoseUnknown
	}
	if from == nil || to == nil {
		return result, ErrVehicleUnknown
	}
	if !from.parked || !to.parked {
		return result, ErrNotParked
	}
	if r.cfg.HoseRate <= 0 {
		return result, ErrInvalidTicks
	}

	committed := 0
	moved := 0
	truncated := 0
	for i := 0; i < ticks; i++ {
		space := to.tankCap - to.fuel
		if space <= 0 {
			return tickResultWith(session, from, to, committed, moved, truncated), ErrTankFull
		}
		available := from.fuel - from.reserve
		if available <= 0 {
			return tickResultWith(session, from, to, committed, moved, truncated), ErrReserveLock
		}

		amount := r.cfg.HoseRate
		if amount > available {
			amount = available
		}
		cut := 0
		if amount > space {
			cut = amount - space
			amount = space
		}

		from.fuel -= amount
		to.fuel += amount
		session.session.Transferred += amount
		session.session.Truncated += cut
		session.ticks++
		committed++
		moved += amount
		truncated += cut

		if to.fuel >= to.tankCap {
			session.session.State = SessionCompleted
			hose.port.State = HoseAttached
			return tickResultWith(session, from, to, committed, moved, truncated), nil
		}
	}

	return tickResultWith(session, from, to, committed, moved, truncated), nil
}

// StopTransfer interrupts a running session without uncoupling the hose. The
// session returns to the attached phase with its totals kept, and may be
// resumed later. Already finished sessions are refused.
func (r *FuelTransferRig) StopTransfer(sessionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	session, ok := r.sessions[sessionID]
	if !ok {
		return ErrSessionUnknown
	}
	switch session.session.State {
	case SessionCompleted, SessionAborted:
		return ErrSessionClosed
	case SessionFlowing:
		session.session.State = SessionAttached
		if hose, ok := r.hoses[session.session.HoseID]; ok && hose.port.State == HoseFlowing {
			hose.port.State = HoseAttached
		}
	}
	return nil
}

// ResumeSession continues a stopped session on the same session number. Only a
// session of this rig can be resumed, a resumed session keeps its transferred
// volume and never moves backwards, and a finished session is refused.
func (r *FuelTransferRig) ResumeSession(sessionID string) (*TransferSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	session, ok := r.sessions[sessionID]
	if !ok {
		return nil, ErrSessionUnknown
	}
	switch session.session.State {
	case SessionCompleted, SessionAborted:
		return nil, ErrSessionClosed
	case SessionFlowing:
		out := session.session
		return &out, nil
	}

	hose, ok := r.hoses[session.session.HoseID]
	if !ok || hose.port.State == HoseClosed {
		return nil, ErrHoseUnknown
	}
	from, ok := r.vehicles[session.session.FromID]
	if !ok {
		return nil, ErrVehicleUnknown
	}
	to, ok := r.vehicles[session.session.ToID]
	if !ok {
		return nil, ErrVehicleUnknown
	}
	if !from.parked || !to.parked {
		return nil, ErrNotParked
	}

	session.session.State = SessionFlowing
	hose.port.State = HoseFlowing
	out := session.session
	return &out, nil
}

// Snapshot serializes the hose couplings, session phases, transferred volumes
// and truncation counters of the rig.
func (r *FuelTransferRig) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := rigSnapshot{
		Version:       snapshotVersion,
		HoseRate:      r.cfg.HoseRate,
		NextHoseID:    r.nextHoseID,
		NextSessionID: r.nextSessionID,
		Vehicles:      make([]vehicleSnapshot, 0, len(r.vehicles)),
		Hoses:         make([]hoseSnapshot, 0, len(r.hoses)),
		Sessions:      make([]sessionSnapshot, 0, len(r.sessions)),
	}

	for _, vehicle := range r.vehicles {
		snapshot.Vehicles = append(snapshot.Vehicles, vehicleSnapshot{
			ID:      vehicle.id,
			TankCap: vehicle.tankCap,
			Reserve: vehicle.reserve,
			Fuel:    vehicle.fuel,
			Parked:  vehicle.parked,
		})
	}
	for _, hose := range r.hoses {
		snapshot.Hoses = append(snapshot.Hoses, hoseSnapshot{
			ID:             hose.port.ID,
			FromID:         hose.port.FromID,
			ToID:           hose.port.ToID,
			State:          hose.port.State,
			OwnerSessionID: hose.ownerSessionID,
		})
	}
	for _, session := range r.sessions {
		snapshot.Sessions = append(snapshot.Sessions, sessionSnapshot{
			ID:          session.session.ID,
			HoseID:      session.session.HoseID,
			FromID:      session.session.FromID,
			ToID:        session.session.ToID,
			State:       session.session.State,
			Transferred: session.session.Transferred,
			Truncated:   session.session.Truncated,
			Ticks:       session.ticks,
		})
	}

	sort.Slice(snapshot.Vehicles, func(i, j int) bool {
		return snapshot.Vehicles[i].ID < snapshot.Vehicles[j].ID
	})
	sort.Slice(snapshot.Hoses, func(i, j int) bool {
		return snapshot.Hoses[i].ID < snapshot.Hoses[j].ID
	})
	sort.Slice(snapshot.Sessions, func(i, j int) bool {
		return snapshot.Sessions[i].ID < snapshot.Sessions[j].ID
	})

	return json.Marshal(snapshot)
}

// Restore replaces the rig state with the snapshot content. Damaged data is
// refused and leaves the current state untouched; restoring the same snapshot
// twice yields the same state.
func (r *FuelTransferRig) Restore(data []byte) error {
	restored, err := decodeRigSnapshot(data)
	if err != nil {
		return ErrInvalidSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.cfg = RigConfig{HoseRate: restored.HoseRate}
	r.vehicles = restored.vehicles
	r.hoses = restored.hoses
	r.sessions = restored.sessions
	r.nextHoseID = restored.NextHoseID
	r.nextSessionID = restored.NextSessionID
	return nil
}

// Stats reports the running totals of one session.
func (r *FuelTransferRig) Stats(sessionID string) (SessionStats, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	session, ok := r.sessions[sessionID]
	if !ok {
		return SessionStats{}, ErrSessionUnknown
	}
	return SessionStats{
		SessionID:   session.session.ID,
		State:       session.session.State,
		Transferred: session.session.Transferred,
		Truncated:   session.session.Truncated,
		Ticks:       session.ticks,
	}, nil
}

func validVehicleNumbers(id string, tankCap, reserve, fuel int) bool {
	return id != "" &&
		tankCap > 0 &&
		reserve >= 0 &&
		reserve <= tankCap &&
		fuel >= 0 &&
		fuel <= tankCap
}

func finalSessionState(state string) bool {
	return state == SessionCompleted || state == SessionAborted
}

func (r *FuelTransferRig) pairBusy(fromID, toID string) bool {
	for _, session := range r.sessions {
		if finalSessionState(session.session.State) {
			continue
		}
		if (session.session.FromID == fromID && session.session.ToID == toID) ||
			(session.session.FromID == toID && session.session.ToID == fromID) {
			return true
		}
	}
	return false
}

func tickResult(session *sessionState, from, to *vehicleState) TickResult {
	return tickResultWith(session, from, to, 0, 0, 0)
}

func tickResultWith(session *sessionState, from, to *vehicleState, ticks, moved, truncated int) TickResult {
	result := TickResult{
		SessionID: session.session.ID,
		Ticks:     ticks,
		Moved:     moved,
		Truncated: truncated,
		State:     session.session.State,
	}
	if from != nil {
		result.FromFuel = from.fuel
	}
	if to != nil {
		result.ToFuel = to.fuel
	}
	return result
}

const snapshotVersion = 1

type rigSnapshot struct {
	Version       int               `json:"version"`
	HoseRate      int               `json:"hose_rate"`
	NextHoseID    int               `json:"next_hose_id"`
	NextSessionID int               `json:"next_session_id"`
	Vehicles      []vehicleSnapshot `json:"vehicles"`
	Hoses         []hoseSnapshot    `json:"hoses"`
	Sessions      []sessionSnapshot `json:"sessions"`
}

type vehicleSnapshot struct {
	ID      string `json:"id"`
	TankCap int    `json:"tank_cap"`
	Reserve int    `json:"reserve"`
	Fuel    int    `json:"fuel"`
	Parked  bool   `json:"parked"`
}

type hoseSnapshot struct {
	ID             string `json:"id"`
	FromID         string `json:"from_id"`
	ToID           string `json:"to_id"`
	State          string `json:"state"`
	OwnerSessionID string `json:"owner_session_id"`
}

type sessionSnapshot struct {
	ID          string `json:"id"`
	HoseID      string `json:"hose_id"`
	FromID      string `json:"from_id"`
	ToID        string `json:"to_id"`
	State       string `json:"state"`
	Transferred int    `json:"transferred"`
	Truncated   int    `json:"truncated"`
	Ticks       int    `json:"ticks"`
}

type decodedRig struct {
	HoseRate      int
	NextHoseID    int
	NextSessionID int
	vehicles      map[string]*vehicleState
	hoses         map[string]*hoseState
	sessions      map[string]*sessionState
}

func decodeRigSnapshot(data []byte) (*decodedRig, error) {
	var snapshot rigSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, err
	}
	if snapshot.Version != snapshotVersion ||
		snapshot.HoseRate <= 0 ||
		snapshot.NextHoseID < 1 ||
		snapshot.NextSessionID < 1 {
		return nil, ErrInvalidSnapshot
	}

	decoded := &decodedRig{
		HoseRate:      snapshot.HoseRate,
		NextHoseID:    snapshot.NextHoseID,
		NextSessionID: snapshot.NextSessionID,
		vehicles:      make(map[string]*vehicleState, len(snapshot.Vehicles)),
		hoses:         make(map[string]*hoseState, len(snapshot.Hoses)),
		sessions:      make(map[string]*sessionState, len(snapshot.Sessions)),
	}

	for _, vehicle := range snapshot.Vehicles {
		if !validVehicleNumbers(vehicle.ID, vehicle.TankCap, vehicle.Reserve, vehicle.Fuel) {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := decoded.vehicles[vehicle.ID]; exists {
			return nil, ErrInvalidSnapshot
		}
		decoded.vehicles[vehicle.ID] = &vehicleState{
			id:      vehicle.ID,
			tankCap: vehicle.TankCap,
			reserve: vehicle.Reserve,
			fuel:    vehicle.Fuel,
			parked:  vehicle.Parked,
		}
	}

	for _, hose := range snapshot.Hoses {
		if hose.ID == "" || !validHoseState(hose.State) {
			return nil, ErrInvalidSnapshot
		}
		if hose.FromID == hose.ToID {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := decoded.hoses[hose.ID]; exists {
			return nil, ErrInvalidSnapshot
		}
		if _, ok := decoded.vehicles[hose.FromID]; !ok {
			return nil, ErrInvalidSnapshot
		}
		if _, ok := decoded.vehicles[hose.ToID]; !ok {
			return nil, ErrInvalidSnapshot
		}
		decoded.hoses[hose.ID] = &hoseState{
			port: HosePort{
				ID:     hose.ID,
				FromID: hose.FromID,
				ToID:   hose.ToID,
				State:  hose.State,
			},
			ownerSessionID: hose.OwnerSessionID,
		}
	}

	for _, session := range snapshot.Sessions {
		if session.ID == "" || !validSessionState(session.State) {
			return nil, ErrInvalidSnapshot
		}
		if session.Transferred < 0 || session.Truncated < 0 || session.Ticks < 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := decoded.sessions[session.ID]; exists {
			return nil, ErrInvalidSnapshot
		}
		hose, ok := decoded.hoses[session.HoseID]
		if !ok || hose.port.FromID != session.FromID || hose.port.ToID != session.ToID {
			return nil, ErrInvalidSnapshot
		}
		if _, ok := decoded.vehicles[session.FromID]; !ok {
			return nil, ErrInvalidSnapshot
		}
		if _, ok := decoded.vehicles[session.ToID]; !ok {
			return nil, ErrInvalidSnapshot
		}
		decoded.sessions[session.ID] = &sessionState{
			session: TransferSession{
				ID:          session.ID,
				HoseID:      session.HoseID,
				FromID:      session.FromID,
				ToID:        session.ToID,
				State:       session.State,
				Transferred: session.Transferred,
				Truncated:   session.Truncated,
			},
			ticks: session.Ticks,
		}
	}

	if snapshot.NextHoseID <= maxSequenceID("hose-", snapshot.Hoses, func(h hoseSnapshot) string { return h.ID }) ||
		snapshot.NextSessionID <= maxSequenceID("sess-", snapshot.Sessions, func(s sessionSnapshot) string { return s.ID }) {
		return nil, ErrInvalidSnapshot
	}

	if err := validateSnapshotLinks(decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

func maxSequenceID[T any](prefix string, items []T, id func(T) string) int {
	max := 0
	for _, item := range items {
		itemID := id(item)
		if !strings.HasPrefix(itemID, prefix) {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(itemID, prefix)); err == nil && n > max {
			max = n
		}
	}
	return max
}

func validHoseState(state string) bool {
	return state == HoseAttached || state == HoseFlowing || state == HoseClosed
}

func validSessionState(state string) bool {
	return state == SessionAttached ||
		state == SessionFlowing ||
		state == SessionCompleted ||
		state == SessionAborted
}

func validateSnapshotLinks(decoded *decodedRig) error {
	for _, session := range decoded.sessions {
		hose := decoded.hoses[session.session.HoseID]
		switch session.session.State {
		case SessionAttached:
			if hose.port.State != HoseAttached || hose.ownerSessionID != session.session.ID {
				return ErrInvalidSnapshot
			}
		case SessionFlowing:
			if hose.port.State != HoseFlowing || hose.ownerSessionID != session.session.ID {
				return ErrInvalidSnapshot
			}
		case SessionAborted:
			if hose.port.State != HoseClosed {
				return ErrInvalidSnapshot
			}
		case SessionCompleted:
			switch hose.port.State {
			case HoseAttached:
				if hose.ownerSessionID != session.session.ID {
					return ErrInvalidSnapshot
				}
			case HoseClosed:
				if hose.ownerSessionID != "" {
					return ErrInvalidSnapshot
				}
			default:
				return ErrInvalidSnapshot
			}
		}
	}

	for _, hose := range decoded.hoses {
		if hose.port.State == HoseClosed && hose.ownerSessionID != "" {
			return ErrInvalidSnapshot
		}
		if hose.ownerSessionID == "" {
			continue
		}
		session, ok := decoded.sessions[hose.ownerSessionID]
		if !ok || session.session.HoseID != hose.port.ID {
			return ErrInvalidSnapshot
		}
	}
	return nil
}
