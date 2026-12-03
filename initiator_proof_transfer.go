package task

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
)

var (
	// ErrSessionNotFound reports an unknown session identity.
	ErrSessionNotFound = errors.New("session not found")
	// ErrDeviceMismatch reports a device key or generation that does not match
	// the device currently holding the session, or an unusable target device.
	ErrDeviceMismatch = errors.New("device key or generation does not match the session host")
	// ErrInitiatorMismatch reports a request that does not present the source
	// device proof of the session.
	ErrInitiatorMismatch = errors.New("initiator proof does not match the session source device")
	// ErrCancelDenied reports a cancellation that cannot prove it comes from
	// the source device of the transfer.
	ErrCancelDenied = errors.New("cancel denied: source device proof required")
	// ErrSlipExpired reports a transfer slip past its liveness window.
	ErrSlipExpired = errors.New("transfer slip expired")
	// ErrSlipConsumed reports a transfer slip that already reached a final
	// state and can no longer change.
	ErrSlipConsumed = errors.New("transfer slip already consumed")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid transfer snapshot")
)

// Transfer slip states. A slip starts pending and ends confirmed, cancelled or
// expired; final states never return to pending.
const (
	SlipPending   = "pending"
	SlipConfirmed = "confirmed"
	SlipCancelled = "cancelled"
	SlipExpired   = "expired"
)

const (
	// transferWindow is how long a slip stays confirmable after it is issued.
	transferWindow  int64 = 500
	snapshotVersion       = 1
)

// Attachment is the binding of one authenticated session to a single device at
// one generation.
type Attachment struct {
	SessionID  string
	User       string
	DeviceKey  string
	Generation int
	Since      int64
}

// Slip is a transfer request that moves a session from its source device to a
// target device once confirmed. It carries only the transfer relation and the
// current state, never session content.
type Slip struct {
	SlipID       string
	SessionID    string
	InitiatorKey string
	ToKey        string
	Generation   int
	Issued       int64
	Deadline     int64
	State        string
}

// Stats summarizes sessions and transfer slips held by one transfer guard.
type Stats struct {
	Sessions  int
	Pending   int
	Confirmed int
	Cancelled int
	Expired   int
	Slips     int
}

type pendingKey struct {
	sessionID    string
	initiatorKey string
	toKey        string
}

type snapshotData struct {
	Version  int                   `json:"version"`
	NextSlip int64                 `json:"next_slip"`
	Sessions map[string]Attachment `json:"sessions"`
	Slips    map[string]Slip       `json:"slips"`
}

// InitiatorProofTransfer keeps each session bound to the device that proved
// possession of it, issues transfer slips that only the source device can
// create or cancel, and switches the session device on confirmation.
type InitiatorProofTransfer struct {
	mu       sync.RWMutex
	sessions map[string]*Attachment
	slips    map[string]*Slip
	pending  map[pendingKey]string
	nextSlip int64
}

// NewInitiatorProofTransfer creates an empty transfer guard.
func NewInitiatorProofTransfer() *InitiatorProofTransfer {
	return &InitiatorProofTransfer{
		sessions: make(map[string]*Attachment),
		slips:    make(map[string]*Slip),
		pending:  make(map[pendingKey]string),
		nextSlip: 1,
	}
}

func (t *InitiatorProofTransfer) newSlipID() string {
	id := t.nextSlip
	t.nextSlip++
	return "slip-" + strconv.FormatInt(id, 10)
}

func slipSequence(id string) int64 {
	if !strings.HasPrefix(id, "slip-") {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(id, "slip-"), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func (t *InitiatorProofTransfer) finishSlip(slip *Slip, state string) {
	slip.State = state
	key := pendingKey{
		sessionID:    slip.SessionID,
		initiatorKey: slip.InitiatorKey,
		toKey:        slip.ToKey,
	}
	if id, ok := t.pending[key]; ok && id == slip.SlipID {
		delete(t.pending, key)
	}
}

// Open registers a session with its first device key. Reopening the same
// session with the same device key is accepted; another device key is not.
func (t *InitiatorProofTransfer) Open(sessionID string, user string, deviceKey string, tick int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if current, ok := t.sessions[sessionID]; ok {
		if current.DeviceKey != deviceKey {
			return ErrDeviceMismatch
		}
		return nil
	}

	t.sessions[sessionID] = &Attachment{
		SessionID:  sessionID,
		User:       user,
		DeviceKey:  deviceKey,
		Generation: 1,
		Since:      tick,
	}
	return nil
}

// Begin issues a pending transfer slip after checking that sourceProof is the
// device key currently holding the session.
func (t *InitiatorProofTransfer) Begin(sessionID string, sourceProof string, toKey string, tick int64) (Slip, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	session, ok := t.sessions[sessionID]
	if !ok {
		return Slip{}, ErrSessionNotFound
	}
	if sourceProof == "" || sourceProof != session.DeviceKey {
		return Slip{}, ErrInitiatorMismatch
	}
	if toKey == "" || toKey == sourceProof {
		return Slip{}, ErrDeviceMismatch
	}

	key := pendingKey{
		sessionID:    sessionID,
		initiatorKey: sourceProof,
		toKey:        toKey,
	}
	if slipID, ok := t.pending[key]; ok {
		if slip, exists := t.slips[slipID]; exists && slip.State == SlipPending {
			return *slip, nil
		}
		delete(t.pending, key)
	}

	slip := &Slip{
		SlipID:       t.newSlipID(),
		SessionID:    sessionID,
		InitiatorKey: sourceProof,
		ToKey:        toKey,
		Generation:   session.Generation,
		Issued:       tick,
		Deadline:     tick + transferWindow,
		State:        SlipPending,
	}
	t.slips[slip.SlipID] = slip
	t.pending[key] = slip.SlipID

	return *slip, nil
}

// Confirm consumes a pending slip after checking the source device proof and
// the target device proof, and switches the session device atomically.
func (t *InitiatorProofTransfer) Confirm(slipID string, sourceProof string, toProof string, tick int64) (Attachment, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	slip, ok := t.slips[slipID]
	if !ok {
		return Attachment{}, ErrSlipConsumed
	}
	session, ok := t.sessions[slip.SessionID]
	if !ok {
		return Attachment{}, ErrSessionNotFound
	}

	switch slip.State {
	case SlipPending:
	case SlipExpired:
		return Attachment{}, ErrSlipExpired
	case SlipConfirmed, SlipCancelled:
		return Attachment{}, ErrSlipConsumed
	default:
		return Attachment{}, ErrSlipConsumed
	}

	if tick > slip.Deadline {
		t.finishSlip(slip, SlipExpired)
		return Attachment{}, ErrSlipExpired
	}
	if sourceProof == "" || sourceProof != slip.InitiatorKey || sourceProof != session.DeviceKey {
		return Attachment{}, ErrInitiatorMismatch
	}
	if slip.Generation != session.Generation {
		return Attachment{}, ErrInitiatorMismatch
	}
	if toProof == "" || toProof != slip.ToKey {
		return Attachment{}, ErrDeviceMismatch
	}

	session.DeviceKey = slip.ToKey
	session.Generation++
	session.Since = tick
	t.finishSlip(slip, SlipConfirmed)

	return *session, nil
}

// Cancel voids a pending slip when the caller proves it is the source device.
func (t *InitiatorProofTransfer) Cancel(slipID string, sourceProof string, tick int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	slip, ok := t.slips[slipID]
	if !ok {
		return ErrCancelDenied
	}
	session, ok := t.sessions[slip.SessionID]
	if !ok {
		return ErrCancelDenied
	}

	switch slip.State {
	case SlipPending:
	case SlipExpired:
		return ErrSlipExpired
	case SlipConfirmed:
		return ErrSlipConsumed
	case SlipCancelled:
		if sourceProof == "" || sourceProof != slip.InitiatorKey || sourceProof != session.DeviceKey {
			return ErrCancelDenied
		}
		return nil
	default:
		return ErrCancelDenied
	}

	if tick > slip.Deadline {
		t.finishSlip(slip, SlipExpired)
		return ErrSlipExpired
	}
	if sourceProof == "" || sourceProof != slip.InitiatorKey || sourceProof != session.DeviceKey {
		return ErrCancelDenied
	}

	t.finishSlip(slip, SlipCancelled)
	return nil
}

// Touch validates one request of a device against the session and only allows
// the presented generation to move forward.
func (t *InitiatorProofTransfer) Touch(sessionID string, deviceKey string, generation int, tick int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	session, ok := t.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	if deviceKey != session.DeviceKey {
		return ErrDeviceMismatch
	}
	if generation < session.Generation {
		return ErrDeviceMismatch
	}
	if generation > session.Generation {
		session.Generation = generation
	}
	return nil
}

// AttachmentOf reports the device currently holding a session.
func (t *InitiatorProofTransfer) AttachmentOf(sessionID string) (Attachment, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	session, ok := t.sessions[sessionID]
	if !ok {
		return Attachment{}, false
	}
	return *session, true
}

// SlipOf reports one transfer slip by number.
func (t *InitiatorProofTransfer) SlipOf(slipID string) (Slip, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	slip, ok := t.slips[slipID]
	if !ok {
		return Slip{}, false
	}
	return *slip, true
}

// Expire marks every pending slip past its liveness window as expired and
// returns how many slips changed state in this call.
func (t *InitiatorProofTransfer) Expire(tick int64) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	expired := 0
	for key, slipID := range t.pending {
		slip, ok := t.slips[slipID]
		if !ok || slip.State != SlipPending {
			delete(t.pending, key)
			continue
		}
		if tick > slip.Deadline {
			slip.State = SlipExpired
			delete(t.pending, key)
			expired++
		}
	}
	return expired
}

// Stats summarizes sessions and slips by state.
func (t *InitiatorProofTransfer) Stats() Stats {
	t.mu.RLock()
	defer t.mu.RUnlock()

	stats := Stats{
		Sessions: len(t.sessions),
		Slips:    len(t.slips),
	}
	for _, slip := range t.slips {
		switch slip.State {
		case SlipPending:
			stats.Pending++
		case SlipConfirmed:
			stats.Confirmed++
		case SlipCancelled:
			stats.Cancelled++
		case SlipExpired:
			stats.Expired++
		}
	}
	return stats
}

// Snapshot serializes sessions, current devices, pending slips and the source
// device proof state of each slip.
func (t *InitiatorProofTransfer) Snapshot() ([]byte, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	snapshot := snapshotData{
		Version:  snapshotVersion,
		NextSlip: t.nextSlip,
		Sessions: make(map[string]Attachment, len(t.sessions)),
		Slips:    make(map[string]Slip, len(t.slips)),
	}
	for sessionID, session := range t.sessions {
		snapshot.Sessions[sessionID] = *session
	}
	for slipID, slip := range t.slips {
		snapshot.Slips[slipID] = *slip
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the guard state with the snapshot content.
func (t *InitiatorProofTransfer) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.Sessions == nil || snapshot.Slips == nil {
		return ErrInvalidSnapshot
	}

	sessions := make(map[string]*Attachment, len(snapshot.Sessions))
	for sessionID, attachment := range snapshot.Sessions {
		if sessionID == "" || attachment.SessionID != sessionID || attachment.DeviceKey == "" || attachment.Generation < 1 {
			return ErrInvalidSnapshot
		}
		restored := attachment
		sessions[sessionID] = &restored
	}

	slips := make(map[string]*Slip, len(snapshot.Slips))
	pending := make(map[pendingKey]string)
	var highestSlip int64
	for slipID, slip := range snapshot.Slips {
		if slipID == "" || slip.SlipID != slipID || slip.InitiatorKey == "" || slip.ToKey == "" || slip.Generation < 1 {
			return ErrInvalidSnapshot
		}
		if _, ok := sessions[slip.SessionID]; !ok {
			return ErrInvalidSnapshot
		}
		if slip.Deadline <= slip.Issued {
			return ErrInvalidSnapshot
		}
		switch slip.State {
		case SlipPending:
			key := pendingKey{
				sessionID:    slip.SessionID,
				initiatorKey: slip.InitiatorKey,
				toKey:        slip.ToKey,
			}
			if _, duplicate := pending[key]; duplicate {
				return ErrInvalidSnapshot
			}
			pending[key] = slipID
		case SlipConfirmed, SlipCancelled, SlipExpired:
		default:
			return ErrInvalidSnapshot
		}
		if sequence := slipSequence(slipID); sequence > highestSlip {
			highestSlip = sequence
		}
		restored := slip
		slips[slipID] = &restored
	}

	nextSlip := snapshot.NextSlip
	if nextSlip < 1 {
		return ErrInvalidSnapshot
	}
	if highestSlip >= nextSlip {
		nextSlip = highestSlip + 1
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.sessions = sessions
	t.slips = slips
	t.pending = pending
	t.nextSlip = nextSlip
	return nil
}
