package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrChallengeNotFound reports an unknown step-up challenge number or a
	// grant reference that was never issued.
	ErrChallengeNotFound = errors.New("step-up challenge not found")
	// ErrProofRejected reports an approval proof that does not match the digest
	// sealed at challenge time.
	ErrProofRejected = errors.New("step-up proof rejected")
	// ErrDigestMismatch reports a consumed payload whose canonical digest or key
	// fields differ from the sealed challenge.
	ErrDigestMismatch = errors.New("payload digest does not match the sealed challenge")
	// ErrGrantConsumed reports a grant that already reached a final state and
	// can no longer change.
	ErrGrantConsumed = errors.New("operation grant already concluded")
	// ErrGrantExpired reports a grant presented outside its validity window.
	ErrGrantExpired = errors.New("operation grant has expired")
	// ErrPayloadInvalid reports an empty payload or one missing key fields.
	ErrPayloadInvalid = errors.New("payload is empty or missing key fields")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid digest seal snapshot")
)

// Challenge states. A challenge starts pending and ends approved once; the
// digest sealed at creation never changes.
const (
	ChallengePending  = "pending"
	ChallengeApproved = "approved"
)

// Grant states. A grant starts pending and ends consumed, voided, cancelled or
// expired; final states never move back to pending.
const (
	GrantPending   = "pending"
	GrantConsumed  = "consumed"
	GrantVoided    = "voided"
	GrantCancelled = "cancelled"
	GrantExpired   = "expired"
)

// Key fields that every payload must carry.
const (
	FieldAmount = "amount"
	FieldPayee  = "payee"
)

// Field is one named value inside a payload. Key identifies the field, Value
// carries the raw notation as written by the caller.
type Field struct {
	Key   string
	Value string
}

// Payload is the ordered set of fields presented for a step-up operation. The
// written order is not part of the payload meaning.
type Payload struct {
	Fields []Field
}

// Canonical is the normalized view of a sealed payload: fields sorted by key,
// values normalized, plus the digest that covers the operation and fields.
type Canonical struct {
	Operation string
	Fields    []Field
	Digest    string
}

// Challenge is one step-up challenge with its sealed digest.
type Challenge struct {
	ChallengeID string
	SessionID   string
	User        string
	Operation   string
	Digest      string
	State       string
	Created     int64
}

// Grant is the operation credential issued after a challenge is approved. It
// carries the sealed digest and operation and is consumable once.
type Grant struct {
	GrantID     string
	ChallengeID string
	SessionID   string
	User        string
	Operation   string
	Digest      string
	Issued      int64
	Deadline    int64
	State       string
}

// Stats summarizes challenges and grants held by one seal.
type Stats struct {
	Challenges int
	Approved   int
	Grants     int
	Pending    int
	Consumed   int
	Voided     int
	Cancelled  int
	Expired    int
}

// StepupDigestSeal seals a step-up payload digest at challenge time, issues
// grants bound to that digest and compares the digest again at consumption.
type StepupDigestSeal struct {
	grantTicks int
}

// NewStepupDigestSeal creates a seal whose grants stay valid for grantTicks
// logical ticks after approval.
func NewStepupDigestSeal(grantTicks int) *StepupDigestSeal {
	return &StepupDigestSeal{grantTicks: grantTicks}
}

// BeginChallenge validates the payload, seals its canonical digest together
// with the operation and returns the pending challenge.
func (s *StepupDigestSeal) BeginChallenge(sessionID, user, operation string, payload Payload, tick int64) (Challenge, error) {
	return Challenge{}, errNotImplemented
}

// Approve checks the proof against the sealed digest and issues a pending
// grant bound to that digest.
func (s *StepupDigestSeal) Approve(challengeID, proof string, tick int64) (Grant, error) {
	return Grant{}, errNotImplemented
}

// Consume recomputes the canonical digest of the payload, compares it with the
// grant digest field by field and concludes the grant in one atomic step.
func (s *StepupDigestSeal) Consume(grantID string, payload Payload, tick int64) error {
	return errNotImplemented
}

// PayloadOf reports the canonical payload and digest sealed for a challenge.
func (s *StepupDigestSeal) PayloadOf(challengeID string) (Canonical, error) {
	return Canonical{}, errNotImplemented
}

// Cancel concludes a pending grant without consuming it.
func (s *StepupDigestSeal) Cancel(grantID string, tick int64) error {
	return errNotImplemented
}

// Expire marks every pending grant past its validity window as expired.
func (s *StepupDigestSeal) Expire(tick int64) {}

// Snapshot serializes challenges with their raw payload, canonical fields,
// digest and grant states.
func (s *StepupDigestSeal) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the seal state with the snapshot content.
func (s *StepupDigestSeal) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes challenges and grants by state.
func (s *StepupDigestSeal) Stats() Stats {
	return Stats{}
}
