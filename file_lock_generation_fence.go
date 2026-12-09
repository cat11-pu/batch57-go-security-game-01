package task

import "errors"

var (
	ErrInvalidConfig        = errors.New("invalid config")
	ErrTenantExists         = errors.New("tenant already exists")
	ErrTenantUnknown        = errors.New("tenant is unknown")
	ErrInvalidRequest       = errors.New("invalid request")
	ErrConflict             = errors.New("lock path conflict")
	ErrWaitLimit            = errors.New("waiter limit reached")
	ErrQuotaExceeded        = errors.New("tenant lock quota exceeded")
	ErrCapacityExceeded     = errors.New("lock table capacity exceeded")
	ErrLockUnknown          = errors.New("lock is unknown")
	ErrLockReleased         = errors.New("lock is no longer active")
	ErrWaiterUnknown        = errors.New("waiter is unknown")
	ErrGenerationStale      = errors.New("lock generation is stale")
	ErrGenerationRegression = errors.New("generation cannot regress or be reused")
	ErrDeadlock             = errors.New("request would deadlock")
	ErrInvalidSnapshot      = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// LockMode is the sharing mode of a file lock.
type LockMode int

const (
	// ModeShared allows other shared holders on the same path.
	ModeShared LockMode = iota + 1
	// ModeExclusive forbids any other holder on the same path.
	ModeExclusive
)

// WaiterState describes where a queued request ended up.
type WaiterState int

const (
	// WaiterPending means the request is still queued.
	WaiterPending WaiterState = iota + 1
	// WaiterGranted means the request obtained its lock.
	WaiterGranted
	// WaiterExpired means the wait deadline elapsed first.
	WaiterExpired
	// WaiterCanceled means a generation advance voided the request.
	WaiterCanceled
)

// Ticket is the result of a wait-capable acquisition. Exactly one of the
// two fields is non-zero.
type Ticket struct {
	Waiter uint64
	Lock   uint64
}

// Config holds the hard limits of a Table.
type Config struct {
	MaxTenants int `json:"max_tenants"`
	MaxLocks   int `json:"max_locks"`
	MaxWaiters int `json:"max_waiters"`
}

// Stats is a point-in-time counter view.
type Stats struct {
	Tenants            int    `json:"tenants"`
	ActiveLocks        int    `json:"active_locks"`
	Waiters            int    `json:"waiters"`
	LocksAcquired      uint64 `json:"locks_acquired"`
	LocksReleased      uint64 `json:"locks_released"`
	LocksInvalidated   uint64 `json:"locks_invalidated"`
	Upgrades           uint64 `json:"upgrades"`
	WaitersGranted     uint64 `json:"waiters_granted"`
	WaitersExpired     uint64 `json:"waiters_expired"`
	WaitersCanceled    uint64 `json:"waiters_canceled"`
	GenerationAdvances uint64 `json:"generation_advances"`
	DeadlockRejections uint64 `json:"deadlock_rejections"`
	Rejected           uint64 `json:"rejected"`
}

// TenantInfo is a read-only view of one tenant.
type TenantInfo struct {
	Name       string
	Quota      int
	Used       int
	Pending    int
	Generation uint64
}

// LockInfo is a read-only view of one lock.
type LockInfo struct {
	ID         uint64
	Tenant     string
	Path       string
	Mode       LockMode
	Generation uint64
	Active     bool
}

// WaiterInfo is a read-only view of one queued request.
type WaiterInfo struct {
	ID          uint64
	Tenant      string
	Path        string
	Mode        LockMode
	UpgradeLock uint64
	Deadline    uint64
	State       WaiterState
	LockID      uint64
}

// Table is a concurrent multi-tenant file lock table with generation
// fencing, shared/exclusive upgrades, a bounded wait queue and snapshots.
type Table struct{}

// NewTable validates cfg and returns an empty Table.
func NewTable(cfg Config) (*Table, error) {
	return &Table{}, nil
}

// AddTenant creates a tenant with a positive lock quota.
func (t *Table) AddTenant(name string, quota int) error {
	return errNotImplemented
}

// Lock acquires a lock immediately or reports a conflict.
func (t *Table) Lock(tenant string, generation uint64, path string, mode LockMode) (uint64, error) {
	return 0, errNotImplemented
}

// LockWait acquires immediately when possible and otherwise queues a request.
func (t *Table) LockWait(tenant string, generation uint64, path string, mode LockMode, now, timeout uint64) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// Upgrade converts a lone shared holder to exclusive.
func (t *Table) Upgrade(id uint64) error {
	return errNotImplemented
}

// UpgradeWait converts a shared holder to exclusive or queues the upgrade.
func (t *Table) UpgradeWait(id uint64, now, timeout uint64) (Ticket, error) {
	return Ticket{}, errNotImplemented
}

// Unlock releases a lock exactly once and promotes compatible waiters.
func (t *Table) Unlock(id uint64) error {
	return errNotImplemented
}

// AdvanceGeneration fences a tenant to a strictly greater generation.
func (t *Table) AdvanceGeneration(tenant string, generation uint64) error {
	return errNotImplemented
}

// ExpireWaits expires queued requests whose deadline is at or before now.
func (t *Table) ExpireWaits(now uint64) int {
	return 0
}

// Stats returns the current counters.
func (t *Table) Stats() Stats {
	return Stats{}
}

// TenantInfo returns one tenant's state.
func (t *Table) TenantInfo(tenant string) (TenantInfo, error) {
	return TenantInfo{}, errNotImplemented
}

// LockInfo returns one lock's state.
func (t *Table) LockInfo(id uint64) (LockInfo, error) {
	return LockInfo{}, errNotImplemented
}

// WaiterInfo returns one queued request's state.
func (t *Table) WaiterInfo(id uint64) (WaiterInfo, error) {
	return WaiterInfo{}, errNotImplemented
}

// Snapshot serializes the live state.
func (t *Table) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot and swaps state atomically.
func (t *Table) Restore(data []byte) error {
	return errNotImplemented
}
