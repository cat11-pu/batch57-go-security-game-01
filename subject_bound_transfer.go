package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

var (
	// ErrDeviceUnknown reports a device key that was never registered.
	ErrDeviceUnknown = errors.New("device is not registered")
	// ErrSessionNotFound reports an unknown session number.
	ErrSessionNotFound = errors.New("session not found")
	// ErrDeviceMismatch reports a source device that does not match the
	// device currently bound to the session.
	ErrDeviceMismatch = errors.New("source device does not match the session binding")
	// ErrSubjectMismatch reports a target device that is registered to a
	// subject other than the session owner.
	ErrSubjectMismatch = errors.New("target device belongs to another subject")
	// ErrSlipConsumed reports a transfer slip that already reached a final
	// state and can no longer change.
	ErrSlipConsumed = errors.New("transfer slip has already concluded")
	// ErrSlipExpired reports a transfer slip that is past its validity window.
	ErrSlipExpired = errors.New("transfer slip has expired")
	// ErrSlipNotFound reports an unknown transfer slip number.
	ErrSlipNotFound = errors.New("transfer slip not found")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid transfer snapshot")
	// ErrInvalidIdentity reports a blank session number, subject or device key.
	ErrInvalidIdentity = errors.New("invalid identity")
)

// Transfer slip states. A slip starts pending and ends confirmed, cancelled
// or expired; final states never move back to pending.
const (
	SlipPending   = "pending"
	SlipConfirmed = "confirmed"
	SlipCancelled = "cancelled"
	SlipExpired   = "expired"

	// DefaultSlipTTL is the number of logical ticks a transfer slip stays
	// confirmable after it was issued.
	DefaultSlipTTL int64 = 100
)

// TransferSlip is a transfer assertion that moves a session from the source
// device to the target device once confirmed.
type TransferSlip struct {
	SlipID    string
	SessionID string
	User      string
	FromKey   string
	ToKey     string
	Issued    int64
	Deadline  int64
	State     string
}

// Attachment is the binding of one session to one subject and one device.
type Attachment struct {
	SessionID string
	User      string
	DeviceKey string
	Since     int64
}

// TransferStats summarizes the devices, sessions and slips held by one
// SubjectBoundTransfer.
type TransferStats struct {
	Devices   int
	Sessions  int
	Pending   int
	Confirmed int
	Cancelled int
	Expired   int
}

// SubjectBoundTransfer registers device ownership, issues session transfer
// slips and keeps the session subject stable across a confirmed transfer.
type SubjectBoundTransfer struct {
	mu       sync.Mutex
	devices  map[string]string
	sessions map[string]sessionBinding
	slips    map[string]*TransferSlip
	nextSlip uint64
}

type sessionBinding struct {
	User      string `json:"user"`
	DeviceKey string `json:"device_key"`
}

const snapshotVersion = 1

type transferSnapshot struct {
	Version  int                       `json:"version"`
	Devices  map[string]string         `json:"devices"`
	Sessions map[string]sessionBinding `json:"sessions"`
	Slips    map[string]TransferSlip   `json:"slips"`
	NextSlip uint64                    `json:"next_slip"`
}

// NewSubjectBoundTransfer creates an empty SubjectBoundTransfer.
func NewSubjectBoundTransfer() *SubjectBoundTransfer {
	t := &SubjectBoundTransfer{}
	t.ensureLocked()
	return t
}

// RegisterDevice records that the device key belongs to the given subject.
func (t *SubjectBoundTransfer) RegisterDevice(deviceKey, user string) error {
	if err := validateIdentity(deviceKey, user); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()
	t.devices[deviceKey] = user
	return nil
}

// Open binds a session to a subject and a device at the given logical tick.
func (t *SubjectBoundTransfer) Open(sessionID, user, deviceKey string, tick int64) error {
	if err := validateIdentity(sessionID, user, deviceKey); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()
	t.sessions[sessionID] = sessionBinding{User: user, DeviceKey: deviceKey}
	return nil
}

// Begin issues a transfer slip from the source device to the target device
// for the session.
func (t *SubjectBoundTransfer) Begin(sessionID, fromKey, toKey string, tick int64) (TransferSlip, error) {
	if err := validateIdentity(sessionID, fromKey, toKey); err != nil {
		return TransferSlip{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()

	session, ok := t.sessions[sessionID]
	if !ok {
		return TransferSlip{}, ErrSessionNotFound
	}
	if _, ok := t.devices[fromKey]; !ok {
		return TransferSlip{}, ErrDeviceUnknown
	}
	if _, ok := t.devices[toKey]; !ok {
		return TransferSlip{}, ErrDeviceUnknown
	}
	if session.DeviceKey != fromKey {
		return TransferSlip{}, ErrDeviceMismatch
	}

	slip := &TransferSlip{
		SlipID:    t.newSlipIDLocked(),
		SessionID: sessionID,
		User:      session.User,
		FromKey:   fromKey,
		ToKey:     toKey,
		Issued:    tick,
		Deadline:  tick + DefaultSlipTTL,
		State:     SlipPending,
	}
	t.slips[slip.SlipID] = slip
	return *slip, nil
}

// Confirm consumes a pending slip after checking the target device proof and
// rebinds the session to the target device.
func (t *SubjectBoundTransfer) Confirm(slipID, toProof string, tick int64) (Attachment, error) {
	if err := validateIdentity(slipID); err != nil {
		return Attachment{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()

	slip, ok := t.slips[slipID]
	if !ok {
		return Attachment{}, ErrSlipNotFound
	}
	switch slip.State {
	case SlipPending:
		// Continue below.
	case SlipExpired:
		return Attachment{}, ErrSlipExpired
	default:
		return Attachment{}, ErrSlipConsumed
	}

	if tick > slip.Deadline {
		slip.State = SlipExpired
		return Attachment{}, ErrSlipExpired
	}
	if err := validateIdentity(toProof); err != nil {
		return Attachment{}, err
	}
	if toProof != slip.ToKey {
		return Attachment{}, ErrDeviceMismatch
	}

	session, ok := t.sessions[slip.SessionID]
	if !ok {
		return Attachment{}, ErrSessionNotFound
	}
	if session.User != slip.User {
		return Attachment{}, ErrSubjectMismatch
	}
	if session.DeviceKey != slip.FromKey {
		return Attachment{}, ErrDeviceMismatch
	}

	owner, ok := t.devices[slip.ToKey]
	if !ok {
		return Attachment{}, ErrDeviceUnknown
	}
	if owner != slip.User {
		return Attachment{}, ErrSubjectMismatch
	}

	session.DeviceKey = slip.ToKey
	t.sessions[slip.SessionID] = session
	slip.State = SlipConfirmed

	return Attachment{
		SessionID: slip.SessionID,
		User:      slip.User,
		DeviceKey: slip.ToKey,
		Since:     tick,
	}, nil
}

// Cancel voids a pending slip without touching the session binding.
func (t *SubjectBoundTransfer) Cancel(slipID string, tick int64) error {
	if err := validateIdentity(slipID); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()

	slip, ok := t.slips[slipID]
	if !ok {
		return ErrSlipNotFound
	}
	switch slip.State {
	case SlipPending:
		if tick > slip.Deadline {
			slip.State = SlipExpired
			return ErrSlipExpired
		}
		slip.State = SlipCancelled
		return nil
	case SlipExpired:
		return ErrSlipExpired
	default:
		return ErrSlipConsumed
	}
}

// OwnerOf reports the subject currently registered for the device key.
func (t *SubjectBoundTransfer) OwnerOf(deviceKey string) (string, error) {
	if err := validateIdentity(deviceKey); err != nil {
		return "", err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()
	owner, ok := t.devices[deviceKey]
	if !ok {
		return "", ErrDeviceUnknown
	}
	return owner, nil
}

// SubjectOf reports the subject that owns the session.
func (t *SubjectBoundTransfer) SubjectOf(sessionID string) (string, error) {
	if err := validateIdentity(sessionID); err != nil {
		return "", err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()
	session, ok := t.sessions[sessionID]
	if !ok {
		return "", ErrSessionNotFound
	}
	return session.User, nil
}

// Expire marks pending slips past their validity window as expired and
// returns how many slips changed state.
func (t *SubjectBoundTransfer) Expire(tick int64) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()

	expired := 0
	for _, slip := range t.slips {
		if slip.State == SlipPending && tick > slip.Deadline {
			slip.State = SlipExpired
			expired++
		}
	}
	return expired
}

// Snapshot serializes device ownership, session subjects and slip states.
func (t *SubjectBoundTransfer) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()

	snap := transferSnapshot{
		Version:  snapshotVersion,
		Devices:  make(map[string]string, len(t.devices)),
		Sessions: make(map[string]sessionBinding, len(t.sessions)),
		Slips:    make(map[string]TransferSlip, len(t.slips)),
		NextSlip: t.nextSlip,
	}
	for key, owner := range t.devices {
		snap.Devices[key] = owner
	}
	for sessionID, session := range t.sessions {
		snap.Sessions[sessionID] = session
	}
	for slipID, slip := range t.slips {
		snap.Slips[slipID] = *slip
	}
	return json.Marshal(snap)
}

// Restore replaces the current state with the snapshot content.
func (t *SubjectBoundTransfer) Restore(data []byte) error {
	var snap *transferSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&snap); err != nil || snap == nil {
		return ErrInvalidSnapshot
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion ||
		snap.Devices == nil ||
		snap.Sessions == nil ||
		snap.Slips == nil {
		return ErrInvalidSnapshot
	}

	devices := make(map[string]string, len(snap.Devices))
	for deviceKey, owner := range snap.Devices {
		if err := validateIdentity(deviceKey, owner); err != nil {
			return ErrInvalidSnapshot
		}
		devices[deviceKey] = owner
	}

	sessions := make(map[string]sessionBinding, len(snap.Sessions))
	for sessionID, session := range snap.Sessions {
		if err := validateIdentity(sessionID, session.User, session.DeviceKey); err != nil {
			return ErrInvalidSnapshot
		}
		sessions[sessionID] = session
	}

	slips := make(map[string]*TransferSlip, len(snap.Slips))
	for slipID, stored := range snap.Slips {
		if err := validateIdentity(slipID, stored.SlipID, stored.SessionID, stored.User, stored.FromKey, stored.ToKey); err != nil {
			return ErrInvalidSnapshot
		}
		if stored.SlipID != slipID || !validSlipState(stored.State) {
			return ErrInvalidSnapshot
		}
		if _, ok := sessions[stored.SessionID]; !ok {
			return ErrInvalidSnapshot
		}
		slip := stored
		slips[slipID] = &slip
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.devices = devices
	t.sessions = sessions
	t.slips = slips
	t.nextSlip = snap.NextSlip
	t.ensureLocked()
	return nil
}

// Stats summarizes devices, sessions and slips by state.
func (t *SubjectBoundTransfer) Stats() TransferStats {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureLocked()

	stats := TransferStats{
		Devices:  len(t.devices),
		Sessions: len(t.sessions),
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

func validateIdentity(values ...string) error {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return ErrInvalidIdentity
		}
	}
	return nil
}

func validSlipState(state string) bool {
	switch state {
	case SlipPending, SlipConfirmed, SlipCancelled, SlipExpired:
		return true
	default:
		return false
	}
}

func (t *SubjectBoundTransfer) ensureLocked() {
	if t.devices == nil {
		t.devices = make(map[string]string)
	}
	if t.sessions == nil {
		t.sessions = make(map[string]sessionBinding)
	}
	if t.slips == nil {
		t.slips = make(map[string]*TransferSlip)
	}
	if t.nextSlip == 0 {
		t.nextSlip = 1
	}
}

func (t *SubjectBoundTransfer) newSlipIDLocked() string {
	for {
		slipID := fmt.Sprintf("slip-%d", t.nextSlip)
		t.nextSlip++
		if _, exists := t.slips[slipID]; !exists {
			return slipID
		}
	}
}
