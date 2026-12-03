package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrStateInvalid reports a configuration that can neither issue nor
	// redeem recovery codes, or a request that leaves a required field blank.
	ErrStateInvalid = errors.New("fallback state is invalid")
	// ErrCodeInvalid reports an unknown, revoked or lapsed recovery code, or a
	// redemption request that names no registered challenge.
	ErrCodeInvalid = errors.New("recovery code is invalid")
	// ErrCodeUsed reports a recovery code that has already been redeemed.
	ErrCodeUsed = errors.New("recovery code has already been redeemed")
	// ErrOperationNotAllowed reports an operation class outside the current
	// fallback whitelist.
	ErrOperationNotAllowed = errors.New("operation class is not allowed")
	// ErrClassMismatch reports a consume request whose class or digest does
	// not match the grant.
	ErrClassMismatch = errors.New("operation class or digest does not match the grant")
	// ErrGrantConsumed reports a grant that has already been consumed.
	ErrGrantConsumed = errors.New("grant has already been consumed")
	// ErrGrantExpired reports a grant past its validity ticks.
	ErrGrantExpired = errors.New("grant has expired")
	// ErrGrantNotFound reports a query for an unknown grant.
	ErrGrantNotFound = errors.New("grant not found")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid fallback snapshot")
)

// Grant states. A grant starts active and ends consumed or expired; final
// states never move back to active.
const (
	GrantActive   = "active"
	GrantConsumed = "consumed"
	GrantExpired  = "expired"
)

// Audit event kinds written by the fallback store.
const (
	EventFallbackIssued  = "fallback-issued"
	EventWhitelistDenied = "whitelist-denied"
	EventConsumeDenied   = "consume-denied"
)

// Code is one fallback recovery code handed to its user at issuance. The
// secret is only returned once; the store keeps a digest.
type Code struct {
	User   string
	Secret string
	Issued int64
}

// Grant is a fallback credential bound to one operation class and digest.
type Grant struct {
	GrantID     string
	ChallengeID string
	SessionID   string
	User        string
	Class       string
	Digest      string
	Fallback    bool
	Issued      int64
	Expires     int64
	State       string
}

// Event is one audit record. Events are append only and returned in
// occurrence order.
type Event struct {
	Seq       int
	Kind      string
	SessionID string
	User      string
	GrantID   string
	Class     string
	Digest    string
	Tick      int64
	Detail    string
}

// Stats summarizes fallback activity. SessionAuthorizations counts fallback
// consumptions that were treated as a session level authorization.
type Stats struct {
	CodesIssued           int
	CodesRedeemed         int
	GrantsIssued          int
	GrantsConsumed        int
	GrantsExpired         int
	Denied                int
	SessionAuthorizations int
}

// CodeState is the stored state of one recovery code.
type CodeState struct {
	User    string
	Digest  string
	Issued  int64
	Used    bool
	Revoked bool
	GrantID string
}

// ChallengeState is the last challenge registration of one session.
type ChallengeState struct {
	SessionID string
	User      string
	Operation string
	Digest    string
	Tick      int64
}

// Snapshot carries recovery code states, grant classes and fallback marks,
// challenge registrations and validity ticks for restore.
type Snapshot struct {
	Whitelist  []string
	Codes      []CodeState
	Grants     []Grant
	Challenges []ChallengeState
	Audit      []Event
	Stats      Stats
	NextCode   int64
	NextGrant  int64
	NextEvent  int
}

// RecoveryCodeFallback redeems fallback recovery codes, issues fallback grants
// limited to whitelisted operation classes and records audit events.
type RecoveryCodeFallback struct {
	codesPerUser   int
	grantTicks     int64
	initialClasses []string
}

// NewRecoveryCodeFallback creates a fallback store with a per-user code cap, a
// grant validity in logical ticks and the initial class whitelist.
func NewRecoveryCodeFallback(codesPerUser, grantTicks int, classes []string) *RecoveryCodeFallback {
	whitelist := make([]string, len(classes))
	copy(whitelist, classes)
	return &RecoveryCodeFallback{codesPerUser: codesPerUser, grantTicks: int64(grantTicks), initialClasses: whitelist}
}

// AllowClass appends one operation class to the current whitelist.
func (r *RecoveryCodeFallback) AllowClass(class string) error {
	return errNotImplemented
}

// Issue creates up to codesPerUser recovery codes for the user.
func (r *RecoveryCodeFallback) Issue(user string, tick int64) ([]Code, error) {
	return nil, errNotImplemented
}

// BeginChallenge registers one session, user, operation class and digest.
func (r *RecoveryCodeFallback) BeginChallenge(sessionID, user, operation, digest string, tick int64) error {
	return errNotImplemented
}

// Redeem consumes one recovery code and issues a fallback grant in one step.
func (r *RecoveryCodeFallback) Redeem(challengeID, code string, tick int64) (Grant, error) {
	return Grant{}, errNotImplemented
}

// Consume spends a fallback grant for one operation class and digest.
func (r *RecoveryCodeFallback) Consume(grantID, operation, digest string, tick int64) error {
	return errNotImplemented
}

// ClassOf reports the operation class fixed for one grant.
func (r *RecoveryCodeFallback) ClassOf(grantID string) (string, error) {
	return "", errNotImplemented
}

// AuditTrail returns the audit events in occurrence order.
func (r *RecoveryCodeFallback) AuditTrail() []Event {
	return nil
}

// Expire marks grants past their validity ticks as expired.
func (r *RecoveryCodeFallback) Expire(tick int64) {
}

// Snapshot serializes the fallback state.
func (r *RecoveryCodeFallback) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the fallback state with the snapshot content.
func (r *RecoveryCodeFallback) Restore(snapshot Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the counters held by the fallback store.
func (r *RecoveryCodeFallback) Stats() Stats {
	return Stats{}
}
