package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// InitiatorProofTransfer keeps each session bound to the device that proved
// possession of it, issues transfer slips that only the source device can
// create or cancel, and switches the session device on confirmation.
type InitiatorProofTransfer struct {
}

// NewInitiatorProofTransfer creates an empty transfer guard.
func NewInitiatorProofTransfer() *InitiatorProofTransfer {
	return &InitiatorProofTransfer{}
}

// Open registers a session with its first device key. Reopening the same
// session with the same device key is accepted; another device key is not.
func (t *InitiatorProofTransfer) Open(sessionID string, user string, deviceKey string, tick int64) error {
	return errNotImplemented
}

// Begin issues a pending transfer slip after checking that sourceProof is the
// device key currently holding the session.
func (t *InitiatorProofTransfer) Begin(sessionID string, sourceProof string, toKey string, tick int64) (Slip, error) {
	return Slip{}, errNotImplemented
}

// Confirm consumes a pending slip after checking the source device proof and
// the target device proof, and switches the session device atomically.
func (t *InitiatorProofTransfer) Confirm(slipID string, sourceProof string, toProof string, tick int64) (Attachment, error) {
	return Attachment{}, errNotImplemented
}

// Cancel voids a pending slip when the caller proves it is the source device.
func (t *InitiatorProofTransfer) Cancel(slipID string, sourceProof string, tick int64) error {
	return errNotImplemented
}

// Touch validates one request of a device against the session and only allows
// the presented generation to move forward.
func (t *InitiatorProofTransfer) Touch(sessionID string, deviceKey string, generation int, tick int64) error {
	return errNotImplemented
}

// AttachmentOf reports the device currently holding a session.
func (t *InitiatorProofTransfer) AttachmentOf(sessionID string) (Attachment, bool) {
	return Attachment{}, false
}

// SlipOf reports one transfer slip by number.
func (t *InitiatorProofTransfer) SlipOf(slipID string) (Slip, bool) {
	return Slip{}, false
}

// Expire marks every pending slip past its liveness window as expired and
// returns how many slips changed state in this call.
func (t *InitiatorProofTransfer) Expire(tick int64) int {
	return 0
}

// Stats summarizes sessions and slips by state.
func (t *InitiatorProofTransfer) Stats() Stats {
	return Stats{}
}

// Snapshot serializes sessions, current devices, pending slips and the source
// device proof state of each slip.
func (t *InitiatorProofTransfer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with the snapshot content.
func (t *InitiatorProofTransfer) Restore(data []byte) error {
	return errNotImplemented
}
