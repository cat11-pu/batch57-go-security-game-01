package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrCredentialNotFound reports an unknown credential or a blank
	// credential identifier.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrRotationConflict reports a rotation request that arrives after the
	// credential already advanced its generation at the same logical tick.
	ErrRotationConflict = errors.New("rotation request conflicts with the generation in progress")
	// ErrRequestReplayed reports a rotation request number that already belongs
	// to another credential.
	ErrRequestReplayed = errors.New("rotation request number already used by another credential")
	// ErrCredentialRevoked reports any rotation or authorization attempt on a
	// credential that was revoked.
	ErrCredentialRevoked = errors.New("credential is revoked")
	// ErrGenerationStale reports a generation that is behind or ahead of the
	// credential's current generation.
	ErrGenerationStale = errors.New("generation is stale")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid barrier snapshot")
)

// Generation numbers a credential's signing identity. It starts at one on the
// first registration and advances by exactly one step per committed rotation.
type Generation int64

// RotationRequestID identifies one rotation request independently of the
// credential that submits it.
type RotationRequestID string

// RotationWatermark records the logical tick at which a credential's current
// generation was established together with the generation itself.
type RotationWatermark struct {
	CredentialID string
	Generation   Generation
	Tick         int64
}

// Rotation outcomes recorded for every request a credential receives.
const (
	AttemptCommitted = "committed"
	AttemptConflict  = "conflict"
	AttemptReplayed  = "replayed"
)

// Attempt is one rotation request observed for a credential.
type Attempt struct {
	RequestID RotationRequestID
	User      string
	Tick      int64
	Result    string
}

// BarrierStats summarizes credentials and rotation outcomes held by a barrier.
type BarrierStats struct {
	Credentials int
	Committed   int
	Conflicts   int
	Replayed    int
	Revoked     int
}

// RotationIdempotencyBarrier advances a credential's generation at most once
// per rotation request number and keeps the generation advance and the request
// registration in one atomic step.
type RotationIdempotencyBarrier struct {
	bridgeTicks int
}

// NewRotationIdempotencyBarrier creates a barrier with a bridge window of
// bridgeTicks logical ticks during which superseded rotation records are kept
// for replay handling.
func NewRotationIdempotencyBarrier(bridgeTicks int) *RotationIdempotencyBarrier {
	return &RotationIdempotencyBarrier{bridgeTicks: bridgeTicks}
}

// Register records a credential with its first user and an initial generation
// of one. Registering an existing credential takes the latest user without
// advancing the generation.
func (b *RotationIdempotencyBarrier) Register(credentialID, user string, tick int64) error {
	return errNotImplemented
}

// Rotate submits one rotation request. The first request number to arrive
// advances the generation by one and returns the new generation; a repeated
// request number returns the generation recorded for it; a different request
// number that arrives after the credential already advanced at the same tick
// is rejected as a conflict.
func (b *RotationIdempotencyBarrier) Rotate(credentialID, requestID string, tick int64) (Generation, error) {
	return 0, errNotImplemented
}

// Authorize checks one request against the credential's current generation and
// rotation watermark. A request that started before the watermark was set is
// treated as stale.
func (b *RotationIdempotencyBarrier) Authorize(credentialID string, generation Generation, requestStart, tick int64) error {
	return errNotImplemented
}

// Revoke makes a credential terminal. Repeating the revoke succeeds without
// refreshing the recorded revocation tick.
func (b *RotationIdempotencyBarrier) Revoke(credentialID string, tick int64) error {
	return errNotImplemented
}

// GenerationOf reports the current generation of a credential.
func (b *RotationIdempotencyBarrier) GenerationOf(credentialID string) (Generation, bool) {
	return 0, false
}

// Attempts returns every rotation request of a credential in receive order.
func (b *RotationIdempotencyBarrier) Attempts(credentialID string) ([]Attempt, error) {
	return nil, errNotImplemented
}

// Expire retires rotation request records whose generation stopped being the
// credential's current generation more than bridgeTicks before tick. Records
// of the current generation are never retired. It returns how many request
// records were retired.
func (b *RotationIdempotencyBarrier) Expire(tick int64) int {
	return 0
}

// Snapshot serializes credentials, generations, request number to generation
// mappings, revocation marks and rotation records.
func (b *RotationIdempotencyBarrier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the barrier state with the snapshot content. Malformed
// content is rejected without touching the current state.
func (b *RotationIdempotencyBarrier) Restore(data []byte) error {
	return errNotImplemented
}

// Stats counts credentials and rotation outcomes by result.
func (b *RotationIdempotencyBarrier) Stats() BarrierStats {
	return BarrierStats{}
}
