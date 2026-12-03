package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidIdentity reports a blank credential number or blank user.
	ErrInvalidIdentity = errors.New("invalid credential identity")
	// ErrCredentialConflict reports a credential number that is already
	// registered to a different user.
	ErrCredentialConflict = errors.New("credential is registered to another user")
	// ErrCredentialNotFound reports an unknown credential number.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrCredentialRevoked reports a credential that has been revoked.
	ErrCredentialRevoked = errors.New("credential has been revoked")
	// ErrGenerationStale reports that a pass generation no longer matches the
	// generation required by the request.
	ErrGenerationStale = errors.New("pass generation is stale")
	// ErrPassNotFound reports an unknown bridge pass number.
	ErrPassNotFound = errors.New("bridge pass not found")
	// ErrPassOwnerMismatch reports a bridge pass whose owning credential or
	// user does not match the request.
	ErrPassOwnerMismatch = errors.New("bridge pass belongs to another credential")
	// ErrPassConsumed reports a bridge pass that has already been consumed.
	ErrPassConsumed = errors.New("bridge pass has already been consumed")
	// ErrPassInvalidated reports a bridge pass invalidated by revocation.
	ErrPassInvalidated = errors.New("bridge pass has been invalidated")
	// ErrPassRequestMismatch reports a bridge pass issued for a different
	// request start tick.
	ErrPassRequestMismatch = errors.New("bridge pass was issued for another request")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid bridge pass snapshot")
)

// Bridge pass states. A pass starts issued, is consumed at most once and may
// be invalidated when its credential is revoked.
const (
	PassIssued      = "issued"
	PassConsumed    = "consumed"
	PassInvalidated = "invalidated"
)

// Generation is the rotation generation of one credential.
type Generation int64

// BridgePass is the bridge pass issued for a request that started before or
// during a credential rotation.
type BridgePass struct {
	PassID       string
	CredentialID string
	User         string
	Generation   Generation
	RequestStart int64
	Issued       int64
	State        string
}

// RotationWatermark records where a credential currently sits in its rotation
// history and whether it has been revoked.
type RotationWatermark struct {
	CredentialID string
	User         string
	Generation   Generation
	RotatedAt    int64
	Revoked      bool
	RevokedAt    int64
}

// PassStats summarizes credentials and bridge passes held by one registry.
type PassStats struct {
	Credentials int
	Revoked     int
	Live        int
	Consumed    int
	Invalidated int
	Authorized  int
	Expired     int
}

// BridgePassRegistry issues bridge passes for rotating credentials and
// authorizes requests against the pass owner and generation.
type BridgePassRegistry struct {
	bridgeTicks int64
}

// NewBridgePassRegistry creates a registry with a bridge window of bridgeTicks
// logical ticks for old-generation passes.
func NewBridgePassRegistry(bridgeTicks int64) *BridgePassRegistry {
	return &BridgePassRegistry{bridgeTicks: bridgeTicks}
}

// Register adds a credential for a user. Registering the same credential for
// the same user again is a no-op.
func (r *BridgePassRegistry) Register(credentialID, user string, tick int64) error {
	return errNotImplemented
}

// Rotate moves a credential to its next generation and returns the new
// generation.
func (r *BridgePassRegistry) Rotate(credentialID, requestID string, tick int64) (Generation, error) {
	return 0, errNotImplemented
}

// IssuePass issues one bridge pass for a request that started at requestStart.
func (r *BridgePassRegistry) IssuePass(credentialID string, requestStart, tick int64) (BridgePass, error) {
	return BridgePass{}, errNotImplemented
}

// Authorize checks a bridge pass against the requesting credential, generation
// and request start, and consumes it when it is valid.
func (r *BridgePassRegistry) Authorize(credentialID string, generation Generation, passID string, requestStart, tick int64) error {
	return errNotImplemented
}

// Revoke revokes a credential and invalidates its outstanding bridge passes.
func (r *BridgePassRegistry) Revoke(credentialID string, tick int64) error {
	return errNotImplemented
}

// PassOf reports one bridge pass by number.
func (r *BridgePassRegistry) PassOf(passID string) (BridgePass, error) {
	return BridgePass{}, errNotImplemented
}

// Expire removes bridge passes past the bridge window and returns how many
// passes were removed.
func (r *BridgePassRegistry) Expire(tick int64) int {
	return 0
}

// Snapshot serializes credentials, generations, pass ownership and pass
// states.
func (r *BridgePassRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registry state with the snapshot content.
func (r *BridgePassRegistry) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes credentials and bridge passes by state.
func (r *BridgePassRegistry) Stats() PassStats {
	return PassStats{}
}
