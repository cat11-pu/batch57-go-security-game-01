package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrChallengeNotFound reports an approval that references no registered
	// challenge, including a challenge that was already approved.
	ErrChallengeNotFound = errors.New("challenge not found")
	// ErrGrantNotFound reports a redemption request for an unknown grant.
	ErrGrantNotFound = errors.New("grant not found")
	// ErrGrantConsumed reports a grant that has already been redeemed.
	ErrGrantConsumed = errors.New("grant already consumed")
	// ErrGrantExpired reports a grant whose validity ticks have elapsed.
	ErrGrantExpired = errors.New("grant has expired")
	// ErrOperationCancelled reports an operation carrying a cancellation
	// tombstone.
	ErrOperationCancelled = errors.New("operation has been cancelled")
	// ErrOperationNotFound reports a cancellation for an operation that was
	// never registered.
	ErrOperationNotFound = errors.New("operation not found")
	// ErrOperationMismatch reports a redemption request whose operation does
	// not match the grant binding.
	ErrOperationMismatch = errors.New("operation does not match the grant binding")
	// ErrProofMismatch reports an approval proof that differs from the
	// digest registered with the challenge.
	ErrProofMismatch = errors.New("approval proof does not match the registered digest")
	// ErrInvalidArgument reports a challenge with a blank identity field.
	ErrInvalidArgument = errors.New("invalid challenge identity")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid cancellation snapshot")
)

// Grant states. A grant starts active and ends consumed, voided or expired;
// final states never move back to active.
const (
	GrantActive   = "active"
	GrantConsumed = "consumed"
	GrantVoided   = "voided"
	GrantExpired  = "expired"
)

// Grant is a strengthened credential bound to one operation number and its
// registered digest.
type Grant struct {
	GrantID     string
	ChallengeID string
	SessionID   string
	User        string
	Operation   string
	Digest      string
	Issued      int
	Expires     int
	State       string
}

// GrantStats summarizes challenges, issued grants, redemptions, cancellations
// and expiry observations. Every counter only grows.
type GrantStats struct {
	Challenges int
	Issued     int
	Consumed   int
	Cancelled  int
	Expired    int
}

// GrantCancelTombstone registers challenges, issues operation grants, redeems
// them exactly once and keeps cancellation tombstones so a cancelled operation
// cannot be revived.
type GrantCancelTombstone struct {
	grantTicks int
}

// NewGrantCancelTombstone creates a store whose grants stay valid for the given
// number of logical ticks after issuance.
func NewGrantCancelTombstone(grantTicks int) *GrantCancelTombstone {
	return &GrantCancelTombstone{grantTicks: grantTicks}
}

// BeginChallenge registers a challenge for one session, user, operation and
// digest and returns its challenge number.
func (g *GrantCancelTombstone) BeginChallenge(sessionID, user, operation, digest string, tick int) (string, error) {
	return "", errNotImplemented
}

// Approve checks the proof against the registered digest and issues one grant
// bound to the operation.
func (g *GrantCancelTombstone) Approve(challengeID, proof string, tick int) (Grant, error) {
	return Grant{}, errNotImplemented
}

// Consume redeems a grant for the given operation after checking the
// cancellation tombstone and the validity window.
func (g *GrantCancelTombstone) Consume(grantID, operation string, tick int) error {
	return errNotImplemented
}

// CancelOperation records a tombstone for the operation and voids its active
// grants in one atomic step.
func (g *GrantCancelTombstone) CancelOperation(operationID string, tick int) error {
	return errNotImplemented
}

// GrantOf reports one grant by number.
func (g *GrantCancelTombstone) GrantOf(grantID string) (Grant, bool) {
	return Grant{}, false
}

// TombstoneOf reports whether an operation carries a cancellation tombstone.
func (g *GrantCancelTombstone) TombstoneOf(operationID string) (bool, error) {
	return false, errNotImplemented
}

// Expire cleans challenges and grants whose validity ticks have elapsed and
// leaves cancellation tombstones untouched.
func (g *GrantCancelTombstone) Expire(tick int) {
}

// Snapshot serializes tombstones, challenges, grants and counters.
func (g *GrantCancelTombstone) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the store state with the snapshot content.
func (g *GrantCancelTombstone) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the counters held by the store.
func (g *GrantCancelTombstone) Stats() GrantStats {
	return GrantStats{}
}
