package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrChallengeNotFound reports an unknown challenge number, a challenge
	// that has already been approved, or an unknown grant number.
	ErrChallengeNotFound = errors.New("challenge or grant not found")
	// ErrProofRejected reports a proof that does not match the digest recorded
	// when the challenge was opened.
	ErrProofRejected = errors.New("proof rejected")
	// ErrGrantConsumed reports a grant that has already driven one operation.
	ErrGrantConsumed = errors.New("grant already consumed")
	// ErrGrantExpired reports a grant that is past its validity window.
	ErrGrantExpired = errors.New("grant expired")
	// ErrOperationMismatch reports a settlement for an operation that is not
	// the operation bound to the grant.
	ErrOperationMismatch = errors.New("operation does not match the grant binding")
	// ErrConsumerMismatch reports a settlement from a consumer other than the
	// consumer registered on the grant.
	ErrConsumerMismatch = errors.New("consumer does not match the registered consumer")
	// ErrGrantPending reports a grant whose settlement mark has not been
	// written yet.
	ErrGrantPending = errors.New("grant is not consumed")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid issuer snapshot")
)

// Challenge states. A challenge starts pending and ends approved; a rejected
// proof leaves it pending so another proof can be submitted.
const (
	ChallengePending  = "pending"
	ChallengeApproved = "approved"
)

// Grant states. A grant starts issued, passes through consuming inside the
// atomic settlement step and ends consumed, expired or cancelled; final states
// never move back to issued.
const (
	GrantIssued    = "issued"
	GrantConsuming = "consuming"
	GrantConsumed  = "consumed"
	GrantExpired   = "expired"
	GrantCancelled = "cancelled"
)

// Challenge is one step-up proof request opened for a single high-risk
// operation. The digest is the only proof accepted when the challenge is
// approved.
type Challenge struct {
	ChallengeID string
	SessionID   string
	User        string
	Operation   string
	Digest      string
	OpenedTick  int64
	State       string
}

// Grant is a single-use operation grant issued after a challenge passed. It is
// bound to one session, one user and one operation; Consumer and ConsumedTick
// stay empty until the settlement step writes them.
type Grant struct {
	GrantID      string
	ChallengeID  string
	SessionID    string
	User         string
	Operation    string
	Consumer     string
	IssuedTick   int64
	ExpiresTick  int64
	ConsumedTick int64
	State        string
}

// ConsumeMark is the settlement mark written when a grant is consumed. It
// records which consumer settled the grant and at which logical tick.
type ConsumeMark struct {
	GrantID  string
	Consumer string
	Tick     int64
}

// IssuerStats summarizes the challenges and grants held by one issuer, counted
// by their current state.
type IssuerStats struct {
	Challenges int
	Pending    int
	Approved   int
	Grants     int
	Issued     int
	Consuming  int
	Consumed   int
	Expired    int
	Cancelled  int
}

// OperationGrantIssuer issues single-use operation grants after a step-up
// challenge passes and settles at most one operation per grant.
type OperationGrantIssuer struct {
	grantTicks int64
}

// NewOperationGrantIssuer creates an issuer whose grants stay valid for
// grantTicks logical ticks after they are issued.
func NewOperationGrantIssuer(grantTicks int64) *OperationGrantIssuer {
	return &OperationGrantIssuer{grantTicks: grantTicks}
}

// BeginChallenge opens a step-up challenge for one operation of one session.
func (s *OperationGrantIssuer) BeginChallenge(sessionID, user, operation, digest string, tick int64) (Challenge, error) {
	return Challenge{}, errNotImplemented
}

// Approve checks the proof of a pending challenge and issues one grant bound to
// the challenge's operation.
func (s *OperationGrantIssuer) Approve(challengeID, proof string, tick int64) (Grant, error) {
	return Grant{}, errNotImplemented
}

// Consume settles a grant for one operation and one consumer. The settlement
// mark and the consumer registration are written together, and a grant drives
// at most one operation.
func (s *OperationGrantIssuer) Consume(grantID, operation, consumer string, tick int64) error {
	return errNotImplemented
}

// ConsumedBy reports the consumer registered on a consumed grant.
func (s *OperationGrantIssuer) ConsumedBy(grantID string) (string, error) {
	return "", errNotImplemented
}

// ConsumeMarkOf reports the settlement mark of a consumed grant.
func (s *OperationGrantIssuer) ConsumeMarkOf(grantID string) (ConsumeMark, error) {
	return ConsumeMark{}, errNotImplemented
}

// Cancel voids a grant that has not been consumed and has not expired.
func (s *OperationGrantIssuer) Cancel(grantID string, tick int64) error {
	return errNotImplemented
}

// Expire marks every issued grant whose validity window ended before tick as
// expired.
func (s *OperationGrantIssuer) Expire(tick int64) {
}

// ChallengeOf reports one challenge by number.
func (s *OperationGrantIssuer) ChallengeOf(challengeID string) (Challenge, bool) {
	return Challenge{}, false
}

// GrantOf reports one grant by number.
func (s *OperationGrantIssuer) GrantOf(grantID string) (Grant, bool) {
	return Grant{}, false
}

// Snapshot serializes the challenges, the grants, the settlement marks and the
// validity windows of the issuer.
func (s *OperationGrantIssuer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the issuer state with the snapshot content.
func (s *OperationGrantIssuer) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes challenges and grants by state.
func (s *OperationGrantIssuer) Stats() IssuerStats {
	return IssuerStats{}
}
