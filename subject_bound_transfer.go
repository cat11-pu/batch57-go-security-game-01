package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
}

// NewSubjectBoundTransfer creates an empty SubjectBoundTransfer.
func NewSubjectBoundTransfer() *SubjectBoundTransfer {
	return &SubjectBoundTransfer{}
}

// RegisterDevice records that the device key belongs to the given subject.
func (t *SubjectBoundTransfer) RegisterDevice(deviceKey, user string) error {
	return errNotImplemented
}

// Open binds a session to a subject and a device at the given logical tick.
func (t *SubjectBoundTransfer) Open(sessionID, user, deviceKey string, tick int64) error {
	return errNotImplemented
}

// Begin issues a transfer slip from the source device to the target device
// for the session.
func (t *SubjectBoundTransfer) Begin(sessionID, fromKey, toKey string, tick int64) (TransferSlip, error) {
	return TransferSlip{}, errNotImplemented
}

// Confirm consumes a pending slip after checking the target device proof and
// rebinds the session to the target device.
func (t *SubjectBoundTransfer) Confirm(slipID, toProof string, tick int64) (Attachment, error) {
	return Attachment{}, errNotImplemented
}

// Cancel voids a pending slip without touching the session binding.
func (t *SubjectBoundTransfer) Cancel(slipID string, tick int64) error {
	return errNotImplemented
}

// OwnerOf reports the subject currently registered for the device key.
func (t *SubjectBoundTransfer) OwnerOf(deviceKey string) (string, error) {
	return "", errNotImplemented
}

// SubjectOf reports the subject that owns the session.
func (t *SubjectBoundTransfer) SubjectOf(sessionID string) (string, error) {
	return "", errNotImplemented
}

// Expire marks pending slips past their validity window as expired and
// returns how many slips changed state.
func (t *SubjectBoundTransfer) Expire(tick int64) int {
	return 0
}

// Snapshot serializes device ownership, session subjects and slip states.
func (t *SubjectBoundTransfer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the current state with the snapshot content.
func (t *SubjectBoundTransfer) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes devices, sessions and slips by state.
func (t *SubjectBoundTransfer) Stats() TransferStats {
	return TransferStats{}
}
