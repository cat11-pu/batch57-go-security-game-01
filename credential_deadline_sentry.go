package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrCredentialNotFound reports an unknown credential identifier.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrCredentialExpired reports any judgement made at or past the absolute
	// deadline of a credential.
	ErrCredentialExpired = errors.New("credential reached its absolute deadline")
	// ErrGenerationStale reports an authorization that carries a generation
	// other than the one currently enabled for the credential.
	ErrGenerationStale = errors.New("generation is not current")
	// ErrDeadlineInvalid reports a registration whose ticks are negative, whose
	// deadline is earlier than its issuance, or a rotation submitted before the
	// credential was issued.
	ErrDeadlineInvalid = errors.New("credential deadline is invalid")
	// ErrRotationConflict reports a rotation request that loses against a
	// different request already accepted for the same credential and tick.
	ErrRotationConflict = errors.New("rotation request conflicts with another request in the same tick")
	// ErrInvalidSnapshot reports snapshot payload that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid credential deadline snapshot")
)

// Generation numbers one rotation step of a credential. It starts at
// GenerationInitial right after registration and advances by exactly one step
// on every successful rotation.
type Generation int

// GenerationInitial is the generation a credential holds after registration
// and before its first rotation.
const GenerationInitial Generation = 1

// CredentialStats summarizes what one sentry holds: credentials still inside
// their absolute deadline, credentials already at or past it, successful
// rotations, and rejected operations grouped by reason.
type CredentialStats struct {
	Active           int
	Expired          int
	Rotations        int
	RejectedExpired  int
	RejectedNotFound int
	RejectedStale    int
	RejectedConflict int
	RejectedInvalid  int
}

// CredentialDeadlineSentry keeps the absolute deadline of every registered
// credential and only lets a rotation enable a new generation while the
// credential is still before that deadline.
type CredentialDeadlineSentry struct {
	bridgeTicks int
}

// NewCredentialDeadlineSentry creates a sentry whose cleanup keeps credential
// metadata for bridgeTicks after the absolute deadline.
func NewCredentialDeadlineSentry(bridgeTicks int) *CredentialDeadlineSentry {
	return &CredentialDeadlineSentry{bridgeTicks: bridgeTicks}
}

// Register records a credential with its issuance tick and its absolute
// deadline tick. Both ticks must be non-negative, the deadline must not be
// earlier than the issuance, and the identifier and user must be non-empty.
func (s *CredentialDeadlineSentry) Register(credentialID, user string, issuedTick, deadlineTick int) error {
	return errNotImplemented
}

// Rotate enables the next generation of a credential before its absolute
// deadline. A repeated request number returns the generation created by the
// first submission; two different request numbers in the same tick race and
// only one of them may succeed.
func (s *CredentialDeadlineSentry) Rotate(credentialID, requestID string, tick int) (Generation, error) {
	return 0, errNotImplemented
}

// Authorize decides one request against the current generation and the
// absolute deadline. requestStart is the tick at which the request began.
func (s *CredentialDeadlineSentry) Authorize(credentialID string, generation int, requestStart, tick int) error {
	return errNotImplemented
}

// Revoke ends a credential at the given tick. Every generation becomes
// unusable immediately and repeated revocation stays idempotent.
func (s *CredentialDeadlineSentry) Revoke(credentialID string, tick int) error {
	return errNotImplemented
}

// Expire deletes credential metadata whose absolute deadline plus the bridge
// window lies before tick and returns how many credentials were removed.
func (s *CredentialDeadlineSentry) Expire(tick int) int {
	return 0
}

// DeadlineOf reports the absolute deadline tick of a credential.
func (s *CredentialDeadlineSentry) DeadlineOf(credentialID string) (int, error) {
	return 0, errNotImplemented
}

// GenerationOf reports the generation currently enabled for a credential.
func (s *CredentialDeadlineSentry) GenerationOf(credentialID string) (int, error) {
	return 0, errNotImplemented
}

// Snapshot serializes the deadlines, generations, rotation request numbers and
// revocation markers of the sentry.
func (s *CredentialDeadlineSentry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the sentry state with the snapshot content. Rejected
// payload leaves the current state untouched.
func (s *CredentialDeadlineSentry) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes active and expired credentials, successful rotations and
// rejections grouped by reason.
func (s *CredentialDeadlineSentry) Stats() CredentialStats {
	return CredentialStats{}
}
