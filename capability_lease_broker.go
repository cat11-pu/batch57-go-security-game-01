package task

import "errors"

var (
	ErrInvalidConfig        = errors.New("invalid config")
	ErrDomainExists         = errors.New("domain is already enrolled")
	ErrDomainUnknown        = errors.New("domain is not enrolled")
	ErrDomainMismatch       = errors.New("capability is presented by a foreign domain")
	ErrInvalidCost          = errors.New("cost or ttl is out of range")
	ErrQuotaExceeded        = errors.New("domain quota is exhausted")
	ErrCapacityExceeded     = errors.New("capability table is at capacity")
	ErrLeaseUnknown         = errors.New("capability is unknown")
	ErrLeaseRevoked         = errors.New("capability has been revoked")
	ErrLeaseExpired         = errors.New("capability has expired")
	ErrStaleGeneration      = errors.New("generation is stale or not current")
	ErrGenerationRegression = errors.New("generation must strictly increase")
	ErrInvalidSnapshot      = errors.New("snapshot is invalid")
)

var errNotImplemented = errors.New("not implemented")

// Config bounds the broker. Every field must be positive.
type Config struct {
	MaxDomains int
	MaxLeases  int
	MaxCost    int64
	MaxTTL     uint64
}

// Stats is a point-in-time counter view.
type Stats struct {
	Domains      int
	ActiveLeases int
	Reserved     int64
	Granted      uint64
	Revoked      uint64
	Expired      uint64
	Fenced       uint64
	Rejected     uint64
}

// DomainInfo is a read-only view of one process isolation domain.
type DomainInfo struct {
	Name         string
	Quota        int64
	Reserved     int64
	Generation   uint64
	ActiveLeases int
}

// LeaseInfo is a read-only view of one capability lease.
type LeaseInfo struct {
	ID         uint64
	Domain     string
	Generation uint64
	Cost       int64
	Deadline   uint64
	Active     bool
}

// CapabilityBroker is a concurrent capability lease state machine with
// process-domain generation isolation and deterministic snapshots.
type CapabilityBroker struct{}

// NewCapabilityBroker validates cfg and returns an empty broker.
func NewCapabilityBroker(cfg Config) (*CapabilityBroker, error) {
	return &CapabilityBroker{}, nil
}

// EnrollDomain registers a process isolation domain with a positive quota.
func (b *CapabilityBroker) EnrollDomain(name string, quota int64) error {
	return errNotImplemented
}

// Grant issues a capability lease bound to a domain and generation.
func (b *CapabilityBroker) Grant(domain string, generation uint64, cost int64, ttl uint64, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// Renew extends an active lease after checking domain and generation binding.
func (b *CapabilityBroker) Renew(id uint64, domain string, generation uint64, ttl uint64, now uint64) error {
	return errNotImplemented
}

// Revoke releases a lease and frees its quota exactly once.
func (b *CapabilityBroker) Revoke(id uint64, domain string, generation uint64) error {
	return errNotImplemented
}

// Fence advances a domain generation and invalidates its old leases.
func (b *CapabilityBroker) Fence(domain string, generation uint64) error {
	return errNotImplemented
}

// Reap releases every active lease whose deadline is at or before now.
func (b *CapabilityBroker) Reap(now uint64) int {
	return 0
}

// Snapshot serializes the active state deterministically.
func (b *CapabilityBroker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot and swaps state atomically.
func (b *CapabilityBroker) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current counters.
func (b *CapabilityBroker) Stats() Stats {
	return Stats{}
}

// DomainInfo returns one domain's state.
func (b *CapabilityBroker) DomainInfo(domain string) (DomainInfo, error) {
	return DomainInfo{}, errNotImplemented
}

// LeaseInfo returns one lease's state.
func (b *CapabilityBroker) LeaseInfo(id uint64) (LeaseInfo, error) {
	return LeaseInfo{}, errNotImplemented
}
