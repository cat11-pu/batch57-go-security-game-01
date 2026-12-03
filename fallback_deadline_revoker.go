package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrCodeInvalid reports an unknown recovery code, a code that no longer
	// belongs to any active issuance, or a redemption that names no challenge.
	ErrCodeInvalid = errors.New("recovery code is invalid")
	// ErrCodeUsed reports a recovery code that has already been redeemed.
	ErrCodeUsed = errors.New("recovery code has already been used")
	// ErrOperationClosed reports an operation whose deadline tick has arrived.
	ErrOperationClosed = errors.New("operation has reached its deadline")
	// ErrDeadlineInvalid reports an unusable operation deadline or an invalid
	// constructor parameter.
	ErrDeadlineInvalid = errors.New("operation deadline is invalid")
	// ErrGrantConsumed reports a grant that has already been spent.
	ErrGrantConsumed = errors.New("grant has already been consumed")
	// ErrGrantExpired reports a grant whose own validity window has elapsed.
	ErrGrantExpired = errors.New("grant has expired")
	// ErrGrantCancelled reports a grant that was withdrawn before use.
	ErrGrantCancelled = errors.New("grant has been cancelled")
	// ErrGrantMismatch reports a consume request whose operation or digest does
	// not match the values fixed when the grant was issued.
	ErrGrantMismatch = errors.New("operation or digest does not match the grant")
	// ErrGrantNotFound reports a query for an unknown grant.
	ErrGrantNotFound = errors.New("grant not found")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid revoker snapshot")
)

// Recovery code states. A code starts active and ends used or revoked; final
// states never move back to active.
const (
	CodeActive  = "active"
	CodeUsed    = "used"
	CodeRevoked = "revoked"
)

// Grant states. A grant starts active and ends consumed, expired, cancelled
// or voided; final states never move back to active.
const (
	GrantActive    = "active"
	GrantConsumed  = "consumed"
	GrantExpired   = "expired"
	GrantCancelled = "cancelled"
	GrantVoided    = "voided"
)

// Code is one recovery code handed to its user at issuance. The secret is
// returned once and kept by the caller.
type Code struct {
	User    string
	Secret  string
	Issued  int
	State   string
	GrantID string
}

// Grant is an operation strengthening credential issued from one recovery
// code. Expires is the end of the grant's own window, OperationDeadline is the
// deadline of the operation it belongs to, and Deadline is the earlier of the
// two, fixed at issuance.
type Grant struct {
	GrantID           string
	ChallengeID       string
	SessionID         string
	User              string
	Operation         string
	Digest            string
	Issued            int
	Expires           int
	OperationDeadline int
	Deadline          int
	State             string
}

// RevokerStats summarizes issuance, redemption, challenges, successful
// consumption, refusals by reason and cleanup performed by the revoker.
type RevokerStats struct {
	CodesIssued           int
	CodesRedeemed         int
	CodesRevoked          int
	Challenges            int
	GrantsIssued          int
	GrantsConsumed        int
	GrantsCancelled       int
	DeniedCodeInvalid     int
	DeniedCodeUsed        int
	DeniedOperationClosed int
	DeniedGrantConsumed   int
	DeniedGrantExpired    int
	DeniedMismatch        int
	Cleaned               int
}

// FallbackDeadlineRevoker issues recovery codes, exchanges them for operation
// grants and refuses every grant whose operation deadline has arrived.
type FallbackDeadlineRevoker struct {
	codesPerUser int
	grantTicks   int
}

// NewFallbackDeadlineRevoker creates a revoker with a per-user recovery code
// count and a grant window measured in logical ticks.
func NewFallbackDeadlineRevoker(codesPerUser, grantTicks int) (*FallbackDeadlineRevoker, error) {
	return nil, errNotImplemented
}

// Issue replaces the user's unspent recovery codes with a fresh set.
func (r *FallbackDeadlineRevoker) Issue(user string, tick int) ([]Code, error) {
	return nil, errNotImplemented
}

// BeginChallenge registers one high risk operation with its deadline tick.
func (r *FallbackDeadlineRevoker) BeginChallenge(sessionID, user, operation, digest string, deadline, tick int) (string, error) {
	return "", errNotImplemented
}

// Redeem exchanges one recovery code for an operation grant.
func (r *FallbackDeadlineRevoker) Redeem(challengeID, code string, tick int) (Grant, error) {
	return Grant{}, errNotImplemented
}

// Consume spends one grant for the bound operation and digest.
func (r *FallbackDeadlineRevoker) Consume(grantID, operation, digest string, tick int) error {
	return errNotImplemented
}

// Cancel withdraws an unspent grant.
func (r *FallbackDeadlineRevoker) Cancel(grantID string, tick int) error {
	return errNotImplemented
}

// DeadlineOf reports the effective deadline of a grant.
func (r *FallbackDeadlineRevoker) DeadlineOf(grantID string) (int, error) {
	return 0, errNotImplemented
}

// Expire cleans every unspent grant whose window or operation has ended.
func (r *FallbackDeadlineRevoker) Expire(tick int) {
}

// Snapshot serializes challenges, grant windows, operation deadlines and
// final-state marks.
func (r *FallbackDeadlineRevoker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the revoker state with the snapshot content.
func (r *FallbackDeadlineRevoker) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the counters held by the revoker.
func (r *FallbackDeadlineRevoker) Stats() RevokerStats {
	return RevokerStats{}
}
