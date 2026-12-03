package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrQuotaInvalid reports a bridge window or a per-session bridge quota
	// that is not positive, a blank credential or session identity, or an
	// attempt to rebind a credential to a different session.
	ErrQuotaInvalid = errors.New("bridge quota configuration is invalid")
	// ErrCredentialNotFound reports an unknown credential identifier.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrBridgeExhausted reports that the session behind the credential used
	// up its bridge quota for superseded generations.
	ErrBridgeExhausted = errors.New("bridge quota exhausted")
	// ErrGenerationStale reports a generation that is no longer inside its
	// bridge window or is ahead of the credential's current generation.
	ErrGenerationStale = errors.New("generation is stale")
	// ErrCredentialRevoked reports any authorization attempt on a credential
	// whose revocation was recorded.
	ErrCredentialRevoked = errors.New("credential is revoked")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid bridge quota snapshot")
	// ErrTickRegression reports a logical tick that is smaller than the
	// largest tick already observed by the guard.
	ErrTickRegression = errors.New("logical tick moved backwards")
)

// Generation numbers one rotation step of a credential. It starts at
// GenerationInitial right after registration and advances by exactly one step
// on every successful rotation.
type Generation int64

// GenerationInitial is the generation a credential holds after registration
// and before its first rotation.
const GenerationInitial Generation = 1

// BridgeQuota is the bridge budget of one authenticated session. Limit is the
// per-session ceiling fixed at construction time and Remaining counts how many
// superseded-generation requests may still bridge.
type BridgeQuota struct {
	SessionID string
	Limit     int
	Remaining int
}

// RotationWatermark records where the current generation of a credential
// starts: the credential, its session, the generation number and the logical
// tick at which that generation became current.
type RotationWatermark struct {
	CredentialID string
	SessionID    string
	Generation   Generation
	Tick         int64
}

// GuardStats summarizes one guard: registered sessions, authorization
// decisions and retired superseded-generation records.
type GuardStats struct {
	Sessions int
	Allowed  int
	Rejected int
	Expired  int
}

// BridgeQuotaGuard keeps a per-session bridge budget for superseded
// generations, rotates credentials into new generations and authorizes
// requests against generations and sessions.
type BridgeQuotaGuard struct {
}

// NewBridgeQuotaGuard creates a guard whose bridge window lasts bridgeTicks
// logical ticks and whose per-session bridge quota starts at and resets to
// maxBridgePerSession. Both values must be positive.
func NewBridgeQuotaGuard(bridgeTicks, maxBridgePerSession int) (*BridgeQuotaGuard, error) {
	return nil, errNotImplemented
}

// Register binds a credential to a session and gives the credential its
// initial generation. Repeating the same pair succeeds without creating a
// second binding; binding the same credential to another session is rejected.
func (g *BridgeQuotaGuard) Register(credentialID, sessionID string, tick int) error {
	return errNotImplemented
}

// Rotate advances the credential by one generation, opens a bridge window for
// the generation that just became superseded, resets the session bridge quota
// and records a rotation event.
func (g *BridgeQuotaGuard) Rotate(credentialID, requestID string, tick int) (Generation, error) {
	return 0, errNotImplemented
}

// Authorize decides one request. Current-generation requests pass without
// touching the session bridge quota; a superseded generation bridges only
// inside its window, only while the session quota lasts, and consumes exactly
// one unit in the same critical section as the decision.
func (g *BridgeQuotaGuard) Authorize(credentialID string, gen Generation, requestStart, tick int) error {
	return errNotImplemented
}

// Remaining reports how many superseded-generation requests the session
// behind the credential may still bridge.
func (g *BridgeQuotaGuard) Remaining(credentialID string) (int, error) {
	return 0, errNotImplemented
}

// Revoke marks a credential as revoked and freezes its session quota without
// clearing the remaining units.
func (g *BridgeQuotaGuard) Revoke(credentialID string, tick int) error {
	return errNotImplemented
}

// Expire retires superseded-generation records whose bridge window ended
// before tick and returns how many records were retired. Repeating the call
// for the same tick retires nothing.
func (g *BridgeQuotaGuard) Expire(tick int) (int, error) {
	return 0, errNotImplemented
}

// Snapshot serializes sessions, remaining quotas, generations, rotation
// watermarks, revocation marks and counters.
func (g *BridgeQuotaGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with the snapshot content. Content that
// cannot be validated is rejected without touching the current state.
func (g *BridgeQuotaGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports registered sessions, allowed requests, rejected requests and
// retired superseded-generation records.
func (g *BridgeQuotaGuard) Stats() GuardStats {
	return GuardStats{}
}
