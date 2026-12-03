package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrSessionNotFound reports an unknown session.
	ErrSessionNotFound = errors.New("session not found")
	// ErrDeviceMismatch reports a device key that does not address the
	// binding named by the request.
	ErrDeviceMismatch = errors.New("device key does not match the binding")
	// ErrBindingReleased reports a binding that has already given up its
	// ownership of the session.
	ErrBindingReleased = errors.New("binding has been released")
	// ErrCredentialRevoked reports a credential that is no longer accepted.
	ErrCredentialRevoked = errors.New("credential has been revoked")
	// ErrDeriveLimit reports that a binding has used up its credential budget.
	ErrDeriveLimit = errors.New("binding derive limit reached")
	// ErrSlipExpired reports a migration slip outside its liveness window.
	ErrSlipExpired = errors.New("migration slip has expired")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid reaper snapshot")
	// ErrSlipNotFound reports an unknown migration slip number.
	ErrSlipNotFound = errors.New("migration slip not found")
)

// Binding states. A device binding is either the active owner of a session or
// released after a confirmed migration.
const (
	BindingActive   = "active"
	BindingReleased = "released"
)

// Credential states. A derived credential starts active and ends revoked; a
// revoked credential never becomes active again.
const (
	CredentialActive  = "active"
	CredentialRevoked = "revoked"
)

// Migration slip states.
const (
	SlipPending   = "pending"
	SlipConfirmed = "confirmed"
	SlipExpired   = "expired"
)

// Attachment is the binding of one session to a device at one generation.
type Attachment struct {
	SessionID  string
	User       string
	DeviceKey  string
	Generation int64
	Since      int64
	State      string
}

// Slip is a session migration request moving ownership from one device key to
// another once it is confirmed.
type Slip struct {
	SlipID    string
	SessionID string
	FromKey   string
	ToKey     string
	OpenedAt  int64
	Deadline  int64
	State     string
}

// Credential is one child credential derived from a device binding.
type Credential struct {
	CredentialID string
	SessionID    string
	DeviceKey    string
	Purpose      string
	Generation   int64
	DerivedAt    int64
	State        string
	RevokedAt    int64
}

// Stats summarizes sessions, bindings, derived credentials and migration slips
// held by one reaper.
type Stats struct {
	Sessions    int
	Bindings    int
	Active      int
	Released    int
	Derived     int
	Credentials int
	Revoked     int
	Slips       int
	Pending     int
	Confirmed   int
	Expired     int
}

// DerivedCredentialReaper registers sessions and their device bindings, issues
// derived credentials, and disposes of the credentials of a binding that is
// replaced by a confirmed migration.
type DerivedCredentialReaper struct {
	maxPerBinding int
}

// NewDerivedCredentialReaper creates a reaper whose bindings may each derive at
// most maxPerBinding child credentials.
func NewDerivedCredentialReaper(maxPerBinding int) *DerivedCredentialReaper {
	return &DerivedCredentialReaper{maxPerBinding: maxPerBinding}
}

// Open registers a session with its first device binding.
func (r *DerivedCredentialReaper) Open(sessionID, user, deviceKey string, tick int64) error {
	return errNotImplemented
}

// Begin opens a migration slip from the source device key to the target device
// key.
func (r *DerivedCredentialReaper) Begin(sessionID, fromKey, toKey string, tick int64) (Slip, error) {
	return Slip{}, errNotImplemented
}

// Confirm closes a migration slip after checking the target proof and moves the
// session onto the target binding.
func (r *DerivedCredentialReaper) Confirm(slipID, toProof string, tick int64) (Attachment, error) {
	return Attachment{}, errNotImplemented
}

// Derive issues a child credential from an active binding.
func (r *DerivedCredentialReaper) Derive(sessionID, deviceKey, purpose string, tick int64) (Credential, error) {
	return Credential{}, errNotImplemented
}

// Authorize checks one credential request against its binding and device key.
func (r *DerivedCredentialReaper) Authorize(sessionID, deviceKey, credentialID string, tick int64) error {
	return errNotImplemented
}

// CredentialsOf lists the credentials derived from one binding.
func (r *DerivedCredentialReaper) CredentialsOf(sessionID, deviceKey string) ([]Credential, error) {
	return nil, errNotImplemented
}

// Expire reclaims migration slips and credentials past their liveness window.
func (r *DerivedCredentialReaper) Expire(tick int64) {}

// Snapshot serializes sessions, bindings, derivation relations and revocation
// state.
func (r *DerivedCredentialReaper) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the reaper state with the snapshot content.
func (r *DerivedCredentialReaper) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the reaper state.
func (r *DerivedCredentialReaper) Stats() Stats {
	return Stats{}
}
