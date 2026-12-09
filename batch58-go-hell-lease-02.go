package task

import "errors"

var (
	ErrInvalidConfig     = errors.New("invalid config")
	ErrTenantExists      = errors.New("tenant already exists")
	ErrTenantUnknown     = errors.New("tenant is unknown")
	ErrCostInvalid       = errors.New("cost is out of range")
	ErrTTLInvalid        = errors.New("ttl is out of range or overflows")
	ErrQuotaExhausted    = errors.New("tenant quota is exhausted")
	ErrPoolCapacity      = errors.New("token table is at capacity")
	ErrTokenUnknown      = errors.New("token is unknown")
	ErrTokenReleased     = errors.New("token is already closed")
	ErrTokenExpired      = errors.New("token has expired")
	ErrGenerationStale   = errors.New("generation is stale")
	ErrGenerationAhead   = errors.New("generation is ahead of the tenant")
	ErrGenerationRegress = errors.New("generation must strictly increase")
	ErrSnapshotInvalid   = errors.New("snapshot is invalid")
	ErrIDHighWater       = errors.New("token id high-water mark would regress")
)

var errNotImplemented = errors.New("not implemented")

// Config bounds the pool. MaxSnapshotBytes caps one serialized snapshot.
type Config struct {
	MaxTenants       int
	MaxTokens        int
	MaxCost          int64
	MaxTTL           uint64
	MaxSnapshotBytes int
}

// Stats is a point-in-time view. Cumulative counters are process local and are
// preserved by Restore; the gauges are always recomputed from live state.
type Stats struct {
	Tenants        int
	ActiveTokens   int
	Reserved       int64
	Acquired       uint64
	Released       uint64
	Reclaimed      uint64
	Rejected       uint64
	GenerationHops uint64
}

// TenantState is a read-only view of one tenant.
type TenantState struct {
	Name         string
	Quota        int64
	Reserved     int64
	Generation   uint64
	ActiveTokens int
}

// TokenState is a read-only view of one token. Closed is empty while the token
// is active, otherwise "released", "expired" or "superseded".
type TokenState struct {
	ID         uint64
	Tenant     string
	Generation uint64
	Cost       int64
	IssuedAt   uint64
	Deadline   uint64
	Active     bool
	Closed     string
}

// TokenPool is a generation-fenced token pool with deterministic snapshots.
type TokenPool struct{}

// NewTokenPool validates cfg and returns an empty pool.
func NewTokenPool(cfg Config) (*TokenPool, error) {
	return nil, errNotImplemented
}

// RegisterTenant creates a tenant with a positive quota. A name that was seen
// before keeps its generation floor, so a tenant dropped by a partial snapshot
// can never be registered again under an older generation.
func (p *TokenPool) RegisterTenant(name string, quota int64) error {
	return errNotImplemented
}

// AcquireToken reserves cost from the tenant's quota and returns a fresh id.
// The supplied generation must equal the tenant's current generation exactly.
func (p *TokenPool) AcquireToken(tenant string, generation uint64, cost int64, ttl uint64, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// RenewToken replaces an active token's deadline with now+ttl. It is legal to
// shorten a deadline; a token that is already due is expired on the spot.
func (p *TokenPool) RenewToken(id uint64, generation uint64, ttl uint64, now uint64) error {
	return errNotImplemented
}

// ReleaseToken frees the token's quota exactly once.
func (p *TokenPool) ReleaseToken(id uint64) error {
	return errNotImplemented
}

// AdvanceGeneration fences a tenant to a strictly greater generation and closes
// every token issued under an older generation.
func (p *TokenPool) AdvanceGeneration(tenant string, generation uint64) error {
	return errNotImplemented
}

// ReclaimExpired closes every active token whose deadline is at or before now.
func (p *TokenPool) ReclaimExpired(now uint64) int {
	return 0
}

// Snapshot serializes the live state in a deterministic byte layout. Only
// active tokens are stored; process-local counters are not part of a snapshot.
func (p *TokenPool) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates the entire snapshot into a temporary state and swaps it in
// only on success. A failed Restore changes nothing, not even a counter. The
// document may cover only part of the live tenants: missing tenants are simply
// dropped, while the generation fence memory and the token id high-water mark
// never regress, so an older snapshot can never resurrect a fenced generation
// and a dropped tenant gets its old floor back when it is registered again.
func (p *TokenPool) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters and gauges.
func (p *TokenPool) Stats() Stats {
	return Stats{}
}

// TenantState returns a copy of one tenant's state.
func (p *TokenPool) TenantState(tenant string) (TenantState, error) {
	return TenantState{}, errNotImplemented
}

// TokenState returns a copy of one token's state.
func (p *TokenPool) TokenState(id uint64) (TokenState, error) {
	return TokenState{}, errNotImplemented
}
