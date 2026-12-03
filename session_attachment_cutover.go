package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrSessionNotFound reports an unknown session number.
	ErrSessionNotFound = errors.New("session not found")
	// ErrSessionTerminated reports a session number that has reached its
	// terminal state and keeps a tombstone.
	ErrSessionTerminated = errors.New("session already terminated")
	// ErrDeviceRevoked reports a device key that has been revoked.
	ErrDeviceRevoked = errors.New("device key revoked")
	// ErrSlipExpired reports a migration slip past its liveness window.
	ErrSlipExpired = errors.New("migration slip expired")
	// ErrSlipConsumed reports a migration slip that already reached a final
	// state and can no longer be confirmed.
	ErrSlipConsumed = errors.New("migration slip already concluded")
	// ErrDeviceMismatch reports a device key or generation that does not match
	// the binding of the session.
	ErrDeviceMismatch = errors.New("device key or generation mismatch")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid cutover snapshot")
	// ErrInvalidSession reports a blank session number, user or device key.
	ErrInvalidSession = errors.New("invalid session identity")
	// ErrSlipNotFound reports an unknown migration slip number.
	ErrSlipNotFound = errors.New("migration slip not found")
)

// SlipLivenessTicks is the liveness window of a migration slip, measured in
// logical ticks from the tick at which the slip was created.
const SlipLivenessTicks int64 = 120

// Migration slip states. A slip starts pending and ends confirmed, cancelled,
// expired or invalidated; final states never move back to pending.
const (
	SlipPending     = "pending"
	SlipConfirmed   = "confirmed"
	SlipCancelled   = "cancelled"
	SlipExpired     = "expired"
	SlipInvalidated = "invalidated"
)

// Attachment is the binding of one authenticated session to a single device
// key at one generation. LastSeen advances when the binding is used.
type Attachment struct {
	SessionID  string
	User       string
	DeviceKey  string
	Generation int64
	Since      int64
	LastSeen   int64
}

// Slip is a session device migration slip that moves a session from its
// current device key to a target device key once confirmed.
type Slip struct {
	SlipID     string
	SessionID  string
	FromKey    string
	ToKey      string
	Generation int64
	Issued     int64
	Deadline   int64
	State      string
}

// CutoverStats summarizes sessions, bindings, tombstones and migration slips
// held by one cutover.
type CutoverStats struct {
	Sessions    int
	Active      int
	Terminated  int
	Attached    int
	Pending     int
	Confirmed   int
	Cancelled   int
	Expired     int
	Invalidated int
	Slips       int
	Tombstones  int
}

// SessionAttachmentCutover keeps every authenticated session bound to exactly
// one device key, issues device migration slips, and enforces session
// termination and device key revocation as terminal events.
type SessionAttachmentCutover struct{}

// NewSessionAttachmentCutover creates an empty cutover.
func NewSessionAttachmentCutover() *SessionAttachmentCutover {
	return &SessionAttachmentCutover{}
}

// Open registers a session with its user and initial device key. A session
// number is established at most once; a number that already has a tombstone
// cannot be opened again.
func (c *SessionAttachmentCutover) Open(sessionID, user, deviceKey string, tick int64) error {
	return errNotImplemented
}

// Begin issues a pending migration slip from the current device key of the
// session to a target device key.
func (c *SessionAttachmentCutover) Begin(sessionID, fromKey, toKey string, tick int64) (Slip, error) {
	return Slip{}, errNotImplemented
}

// Confirm consumes a pending slip after checking the target proof and moves
// the session to the target device key in one atomic step.
func (c *SessionAttachmentCutover) Confirm(slipID, toProof string, tick int64) (Attachment, error) {
	return Attachment{}, errNotImplemented
}

// Cancel voids a pending or expired slip so it can be reclaimed.
func (c *SessionAttachmentCutover) Cancel(slipID string, tick int64) error {
	return errNotImplemented
}

// RevokeSession terminates a session, writes its terminal generation and keeps
// a tombstone; every pending slip of the session is invalidated in the same
// step.
func (c *SessionAttachmentCutover) RevokeSession(sessionID string, tick int64) error {
	return errNotImplemented
}

// RevokeDevice revokes a device key; migration slips that use the key as their
// source or target are rejected and bindings on the key become unusable.
func (c *SessionAttachmentCutover) RevokeDevice(deviceKey string, tick int64) error {
	return errNotImplemented
}

// Touch validates one request against the session, its bound device key and
// generation, and advances the session activity time.
func (c *SessionAttachmentCutover) Touch(sessionID, deviceKey string, generation int64, tick int64) error {
	return errNotImplemented
}

// AttachmentOf reports the current binding of a session.
func (c *SessionAttachmentCutover) AttachmentOf(sessionID string) (Attachment, error) {
	return Attachment{}, errNotImplemented
}

// SlipOf reports one migration slip by number.
func (c *SessionAttachmentCutover) SlipOf(slipID string) (Slip, error) {
	return Slip{}, errNotImplemented
}

// Expire marks every pending slip past its liveness window as expired and
// returns the slip numbers that changed state.
func (c *SessionAttachmentCutover) Expire(tick int64) []string {
	return nil
}

// Stats summarizes sessions, bindings, tombstones and slips by state.
func (c *SessionAttachmentCutover) Stats() CutoverStats {
	return CutoverStats{}
}

// Snapshot serializes sessions, bindings, slips, terminal generations, revoked
// device keys and tombstones.
func (c *SessionAttachmentCutover) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the cutover state with the snapshot content. Invalid data
// leaves the current state untouched.
func (c *SessionAttachmentCutover) Restore(data []byte) error {
	return errNotImplemented
}
