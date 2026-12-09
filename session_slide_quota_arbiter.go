package task

import "errors"

var (
	ErrInvalidConfig        = errors.New("invalid config")
	ErrInvalidTenant        = errors.New("invalid tenant name, quota or window")
	ErrTenantExists         = errors.New("tenant already exists")
	ErrTenantUnknown        = errors.New("tenant is unknown")
	ErrInvalidBudget        = errors.New("invalid session budget or ttl")
	ErrInvalidWeight        = errors.New("invalid admission weight")
	ErrQuotaExhausted       = errors.New("sliding window quota exhausted")
	ErrBudgetExhausted      = errors.New("session budget exhausted")
	ErrCapacityExceeded     = errors.New("capacity exceeded")
	ErrSessionUnknown       = errors.New("session is unknown")
	ErrSessionClosed        = errors.New("session is closed")
	ErrSessionRevoked       = errors.New("session is revoked")
	ErrSessionExpired       = errors.New("session has expired")
	ErrGenerationStale      = errors.New("session generation is stale")
	ErrGenerationRegression = errors.New("generation cannot regress or be reused")
	ErrClockRegression      = errors.New("tenant clock cannot move backwards")
	ErrInvalidSnapshot      = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config controls the hard limits of a SessionSlideQuotaArbiter.
type Config struct {
	MaxTenants  int
	MaxSessions int
	MaxQuota    int64
	MaxWindow   uint64
	MaxBudget   int64
	MaxWeight   int64
	MaxTTL      uint64
}

// Stats is a point-in-time counter view.
type Stats struct {
	Tenants            int
	ActiveSessions     int
	WindowUsed         int64
	Opened             uint64
	Admitted           uint64
	Closed             uint64
	Revoked            uint64
	Expired            uint64
	Rejected           uint64
	GenerationAdvances uint64
}

// TenantInfo is a read-only view of one tenant.
type TenantInfo struct {
	Name           string
	Quota          int64
	Window         uint64
	Generation     uint64
	Used           int64
	ActiveSessions int
}

// SessionInfo is a read-only view of one session.
type SessionInfo struct {
	ID         uint64
	Tenant     string
	Generation uint64
	Budget     int64
	Charged    int64
	Deadline   uint64
	Active     bool
	Closed     bool
	Revoked    bool
	Expired    bool
}

// SessionSlideQuotaArbiter is a concurrent sliding-window quota and generation revocation state machine.
type SessionSlideQuotaArbiter struct{}

// NewSessionSlideQuotaArbiter validates cfg and returns an empty arbiter.
func NewSessionSlideQuotaArbiter(cfg Config) (*SessionSlideQuotaArbiter, error) {
	return &SessionSlideQuotaArbiter{}, nil
}

// RegisterTenant creates a tenant with a quota and a sliding window length.
func (a *SessionSlideQuotaArbiter) RegisterTenant(name string, quota int64, window uint64) error {
	return errNotImplemented
}

// OpenSession creates a session bound to the tenant's current generation.
func (a *SessionSlideQuotaArbiter) OpenSession(tenant string, generation uint64, budget int64, ttl uint64, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// Admit charges weight from the session budget and the tenant sliding window quota.
func (a *SessionSlideQuotaArbiter) Admit(id uint64, generation uint64, weight int64, now uint64) error {
	return errNotImplemented
}

// ExtendSession moves an active session's deadline to now+ttl.
func (a *SessionSlideQuotaArbiter) ExtendSession(id uint64, generation uint64, ttl uint64, now uint64) error {
	return errNotImplemented
}

// CloseSession marks an active session closed and frees its capacity slot.
func (a *SessionSlideQuotaArbiter) CloseSession(id uint64) error {
	return errNotImplemented
}

// RevokeSession immediately revokes one active session.
func (a *SessionSlideQuotaArbiter) RevokeSession(id uint64) error {
	return errNotImplemented
}

// AdvanceGeneration moves a tenant to a strictly greater generation and revokes older sessions.
func (a *SessionSlideQuotaArbiter) AdvanceGeneration(tenant string, generation uint64) error {
	return errNotImplemented
}

// Sweep expires due sessions and prunes window entries older than each tenant's window.
func (a *SessionSlideQuotaArbiter) Sweep(now uint64) int {
	return 0
}

// WindowUsage returns the live sliding-window weight for a tenant at now.
func (a *SessionSlideQuotaArbiter) WindowUsage(tenant string, now uint64) (int64, error) {
	return 0, errNotImplemented
}

// Snapshot serializes the active state deterministically.
func (a *SessionSlideQuotaArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates the whole snapshot and swaps state only after every check passes.
func (a *SessionSlideQuotaArbiter) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters.
func (a *SessionSlideQuotaArbiter) Stats() Stats {
	return Stats{}
}

// TenantInfo returns a copy of one tenant's state.
func (a *SessionSlideQuotaArbiter) TenantInfo(tenant string) (TenantInfo, error) {
	return TenantInfo{}, errNotImplemented
}

// SessionInfo returns a copy of one session's state.
func (a *SessionSlideQuotaArbiter) SessionInfo(id uint64) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}
