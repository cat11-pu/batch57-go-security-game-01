package task

import "errors"

var (
	ErrInvalidConfig    = errors.New("invalid config")
	ErrTenantExists     = errors.New("tenant already exists")
	ErrTenantUnknown    = errors.New("tenant is unknown")
	ErrInvalidCost      = errors.New("invalid cost or ttl")
	ErrQuotaExceeded    = errors.New("tenant quota exceeded")
	ErrCapacityExceeded = errors.New("lease capacity exceeded")
	ErrLeaseUnknown     = errors.New("lease is unknown")
	ErrLeaseReleased    = errors.New("lease was already released")
	ErrLeaseExpired     = errors.New("lease has expired")
	ErrEpochStale       = errors.New("lease epoch is stale")
	ErrEpochRegression  = errors.New("epoch cannot regress or be reused")
	ErrClockRegression  = errors.New("logical clock cannot move backwards")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config controls the hard limits of a Guard.
type Config struct {
	MaxTenants int
	MaxLeases  int
	MaxCost    int64
	MaxTTL     uint64
}

// Stats is a point-in-time counter view.
type Stats struct {
	Tenants       int
	ActiveLeases  int
	QuotaUsed     int64
	Acquired      uint64
	Released      uint64
	Expired       uint64
	Rejected      uint64
	EpochAdvances uint64
}

// TenantInfo is a read-only view of one tenant.
type TenantInfo struct {
	Name         string
	Quota        int64
	Used         int64
	Epoch        uint64
	ActiveLeases int
}

// LeaseInfo is a read-only view of one lease.
type LeaseInfo struct {
	ID       uint64
	Tenant   string
	Epoch    uint64
	Cost     int64
	Deadline uint64
	Active   bool
}

// Guard is a concurrent lease/quota/epoch state machine with snapshots.
type Guard struct{}

// NewGuard validates cfg and returns an empty Guard.
func NewGuard(cfg Config) (*Guard, error) {
	return &Guard{}, nil
}

// RegisterTenant creates a tenant with a positive quota.
func (g *Guard) RegisterTenant(name string, quota int64) error {
	return errNotImplemented
}

// Acquire reserves cost from the tenant's quota and returns a lease id.
func (g *Guard) Acquire(tenant string, epoch uint64, cost int64, ttl uint64, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// Renew extends an active lease.
func (g *Guard) Renew(id uint64, epoch uint64, ttl uint64, now uint64) error {
	return errNotImplemented
}

// Release frees the lease's quota exactly once.
func (g *Guard) Release(id uint64) error {
	return errNotImplemented
}

// AdvanceEpoch moves a tenant to a strictly greater epoch.
func (g *Guard) AdvanceEpoch(tenant string, epoch uint64) error {
	return errNotImplemented
}

// Expire releases every active lease whose deadline is at or before now.
func (g *Guard) Expire(now uint64) int {
	return 0
}

// Snapshot serializes the active state.
func (g *Guard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot and swaps state atomically.
func (g *Guard) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current counters.
func (g *Guard) Stats() Stats {
	return Stats{}
}

// TenantInfo returns one tenant's state.
func (g *Guard) TenantInfo(tenant string) (TenantInfo, error) {
	return TenantInfo{}, errNotImplemented
}

// LeaseInfo returns one lease's state.
func (g *Guard) LeaseInfo(id uint64) (LeaseInfo, error) {
	return LeaseInfo{}, errNotImplemented
}
