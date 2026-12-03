package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrRotationConflict reports a duplicate registration of one credential or
	// a rotation request that carries no request number.
	ErrRotationConflict = errors.New("rotation request conflicts with the credential state")
	// ErrCredentialNotFound reports a credential number that was never
	// registered.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrGenerationStale reports a request that does not carry the generation
	// currently active for its credential.
	ErrGenerationStale = errors.New("request generation is stale")
	// ErrBridgeExhausted reports that a credential has consumed its whole
	// bridge budget.
	ErrBridgeExhausted = errors.New("bridge budget is exhausted")
	// ErrBridgeClosed reports an old-generation request that arrives after the
	// bridge window of its session has closed.
	ErrBridgeClosed = errors.New("bridge window is closed")
	// ErrCredentialExpired reports a credential at or past its absolute expiry.
	ErrCredentialExpired = errors.New("credential has expired")
	// ErrCredentialRevoked reports a credential that was revoked.
	ErrCredentialRevoked = errors.New("credential has been revoked")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid rotation snapshot")
	// ErrInvalidCredential reports a blank credential number or user.
	ErrInvalidCredential = errors.New("invalid credential identity")
)

// Credential states kept by the gate. A credential starts active and ends
// either expired or revoked.
const (
	CredentialActive  = "active"
	CredentialExpired = "expired"
	CredentialRevoked = "revoked"
)

// CredentialLifetimeTicks is the distance between the registration tick of a
// credential and its absolute expiry tick.
const CredentialLifetimeTicks int64 = 1000

// Generation is the version number of one credential. Registration starts at
// generation one; every accepted rotation advances it by one.
type Generation int64

// RotationStats summarizes the credentials held by a gate, the accepted
// requests per generation and the total number of bridges.
type RotationStats struct {
	Credentials int
	Active      int
	Expired     int
	Revoked     int
	Bridges     int
	Requests    map[Generation]int
}

// RotationWatermarkGate advances credentials generation by generation and
// keeps a per-credential bridge window for requests that were already in
// flight when a rotation was committed.
type RotationWatermarkGate struct {
	bridgeTicks int64
	maxBridge   int
}

// NewRotationWatermarkGate creates a gate with a bridge window length in ticks
// and a bridge budget for every credential session.
func NewRotationWatermarkGate(bridgeTicks int64, maxBridge int) *RotationWatermarkGate {
	return &RotationWatermarkGate{bridgeTicks: bridgeTicks, maxBridge: maxBridge}
}

// Register adds a credential at generation one. Re-registering an existing
// credential reports ErrRotationConflict without touching its generation.
func (g *RotationWatermarkGate) Register(credentialID, user string, tick int64) (Generation, error) {
	return 0, errNotImplemented
}

// Rotate commits one rotation request of a credential and reports the
// generation active afterwards. Replaying a request number reports the same
// generation again instead of advancing twice.
func (g *RotationWatermarkGate) Rotate(credentialID, requestID string, tick int64) (Generation, error) {
	return 0, errNotImplemented
}

// Authorize validates one request against a credential generation. A request
// that started before the rotation may use the retired generation while its
// session still has bridge budget; requests started afterwards must carry the
// active generation.
func (g *RotationWatermarkGate) Authorize(credentialID string, generation Generation, requestStart, tick int64) error {
	return errNotImplemented
}

// BridgeUsed reports how many bridges one credential has already consumed.
func (g *RotationWatermarkGate) BridgeUsed(credentialID string) (int, error) {
	return 0, errNotImplemented
}

// Revoke stops a credential from accepting any further request while keeping
// the rotation records it already committed.
func (g *RotationWatermarkGate) Revoke(credentialID string, tick int64) error {
	return errNotImplemented
}

// Expire moves every active credential at or past its absolute expiry into the
// expired state and reports how many credentials changed state.
func (g *RotationWatermarkGate) Expire(tick int64) int {
	return 0
}

// GenerationOf reports the generation currently active for a credential.
func (g *RotationWatermarkGate) GenerationOf(credentialID string) (Generation, error) {
	return 0, errNotImplemented
}

// Snapshot serializes the generation, rotation tick, bridge deadline and
// bridge counters of every credential.
func (g *RotationWatermarkGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the gate state with snapshot content. Malformed data
// reports ErrInvalidSnapshot and leaves the current state untouched.
func (g *RotationWatermarkGate) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes credentials, accepted requests per generation and bridges.
func (g *RotationWatermarkGate) Stats() RotationStats {
	return RotationStats{}
}
