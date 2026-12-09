package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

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

const (
	snapshotVersion  = 1
	hardMaxLeases    = 4096
	maxSnapshotBytes = 1 << 20
	retiredHistory   = hardMaxLeases
)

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

type tenantState struct {
	name         string
	quota        int64
	used         int64
	epoch        uint64
	activeLeases int
}

type leaseState struct {
	info LeaseInfo
}

type retiredLease struct {
	info   LeaseInfo
	reason error
}

// Guard is a concurrent lease/quota/epoch state machine with snapshots.
type Guard struct {
	mu sync.RWMutex

	cfg          Config
	tenants      map[string]*tenantState
	leases       map[uint64]*leaseState
	retired      map[uint64]retiredLease
	retiredOrder []uint64
	retiredNext  int

	nextID       uint64
	idsExhausted bool
	clock        uint64
	epochFloors  map[string]uint64

	quotaUsed     int64
	acquired      uint64
	released      uint64
	expired       uint64
	rejected      uint64
	epochAdvances uint64
}

type snapshotTenant struct {
	Name         string `json:"name"`
	Quota        int64  `json:"quota"`
	Used         int64  `json:"used"`
	Epoch        uint64 `json:"epoch"`
	ActiveLeases int    `json:"active_leases"`
}

type snapshotLease struct {
	ID       uint64 `json:"id"`
	Tenant   string `json:"tenant"`
	Epoch    uint64 `json:"epoch"`
	Cost     int64  `json:"cost"`
	Deadline uint64 `json:"deadline"`
}

type diskSnapshot struct {
	Version       int              `json:"version"`
	Clock         uint64           `json:"clock"`
	NextID        uint64           `json:"next_id"`
	IDsExhausted  bool             `json:"ids_exhausted,omitempty"`
	Tenants       []snapshotTenant `json:"tenants"`
	Leases        []snapshotLease  `json:"leases"`
	Acquired      uint64           `json:"acquired"`
	Released      uint64           `json:"released"`
	Expired       uint64           `json:"expired"`
	Rejected      uint64           `json:"rejected"`
	EpochAdvances uint64           `json:"epoch_advances"`
}

type restoredState struct {
	tenants       map[string]*tenantState
	leases        map[uint64]*leaseState
	nextID        uint64
	idsExhausted  bool
	clock         uint64
	quotaUsed     int64
	acquired      uint64
	released      uint64
	expired       uint64
	rejected      uint64
	epochAdvances uint64
	tenantOrder   []string
}

// NewGuard validates cfg and returns an empty Guard.
func NewGuard(cfg Config) (*Guard, error) {
	if cfg.MaxTenants <= 0 || cfg.MaxLeases <= 0 || cfg.MaxCost <= 0 || cfg.MaxTTL == 0 {
		return nil, ErrInvalidConfig
	}
	if cfg.MaxLeases > hardMaxLeases {
		cfg.MaxLeases = hardMaxLeases
	}
	return &Guard{
		cfg:          cfg,
		tenants:      make(map[string]*tenantState),
		leases:       make(map[uint64]*leaseState),
		retired:      make(map[uint64]retiredLease),
		epochFloors:  make(map[string]uint64),
		nextID:       1,
		retiredOrder: make([]uint64, 0, retiredHistory),
	}, nil
}

func (g *Guard) reject(err error) error {
	g.rejected++
	return err
}

// RegisterTenant creates a tenant with a positive quota.
func (g *Guard) RegisterTenant(name string, quota int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if name == "" || quota <= 0 {
		return g.reject(ErrInvalidConfig)
	}
	if _, exists := g.tenants[name]; exists {
		return g.reject(ErrTenantExists)
	}
	if len(g.tenants) >= g.cfg.MaxTenants {
		return g.reject(ErrCapacityExceeded)
	}

	epoch := g.epochFloors[name]
	g.tenants[name] = &tenantState{
		name:  name,
		quota: quota,
		epoch: epoch,
	}
	g.epochFloors[name] = epoch
	return nil
}

// Acquire reserves cost from the tenant's quota and returns a lease id.
func (g *Guard) Acquire(tenant string, epoch uint64, cost int64, ttl uint64, now uint64) (uint64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	current, ok := g.tenants[tenant]
	if !ok {
		return 0, g.reject(ErrTenantUnknown)
	}
	if epoch != current.epoch {
		return 0, g.reject(ErrEpochStale)
	}
	if cost <= 0 || cost > g.cfg.MaxCost || ttl == 0 || ttl > g.cfg.MaxTTL || now > ^uint64(0)-ttl {
		return 0, g.reject(ErrInvalidCost)
	}
	if now < g.clock {
		return 0, g.reject(ErrClockRegression)
	}
	g.clock = now

	if cost > current.quota-current.used {
		return 0, g.reject(ErrQuotaExceeded)
	}
	if len(g.leases) >= g.cfg.MaxLeases || g.idsExhausted {
		return 0, g.reject(ErrCapacityExceeded)
	}

	id := g.nextID
	if id == ^uint64(0) {
		g.nextID = 0
		g.idsExhausted = true
	} else {
		g.nextID = id + 1
	}

	info := LeaseInfo{
		ID:       id,
		Tenant:   tenant,
		Epoch:    epoch,
		Cost:     cost,
		Deadline: now + ttl,
		Active:   true,
	}
	g.leases[id] = &leaseState{info: info}
	current.used += cost
	current.activeLeases++
	g.quotaUsed += cost
	g.acquired++
	return id, nil
}

// Renew extends an active lease.
func (g *Guard) Renew(id uint64, epoch uint64, ttl uint64, now uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if ttl == 0 || ttl > g.cfg.MaxTTL || now > ^uint64(0)-ttl {
		return g.reject(ErrInvalidCost)
	}
	lease, ok := g.leases[id]
	if !ok {
		return g.reject(g.inactiveLeaseError(id))
	}
	current := g.tenants[lease.info.Tenant]
	if current == nil || epoch != lease.info.Epoch || epoch != current.epoch {
		return g.reject(ErrEpochStale)
	}
	if now < g.clock {
		return g.reject(ErrClockRegression)
	}
	g.clock = now

	if now >= lease.info.Deadline {
		g.retireLease(id, lease, ErrLeaseExpired)
		g.expired++
		return g.reject(ErrLeaseExpired)
	}
	lease.info.Deadline = now + ttl
	return nil
}

// Release frees the lease's quota exactly once.
func (g *Guard) Release(id uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	lease, ok := g.leases[id]
	if !ok {
		return g.reject(g.inactiveLeaseError(id))
	}
	g.retireLease(id, lease, ErrLeaseReleased)
	g.released++
	return nil
}

// AdvanceEpoch moves a tenant to a strictly greater epoch.
func (g *Guard) AdvanceEpoch(tenant string, epoch uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	current, ok := g.tenants[tenant]
	if !ok {
		return g.reject(ErrTenantUnknown)
	}
	if epoch <= current.epoch {
		return g.reject(ErrEpochRegression)
	}

	for id, lease := range g.leases {
		if lease.info.Tenant == tenant {
			g.retireLease(id, lease, ErrEpochStale)
		}
	}
	current.epoch = epoch
	g.epochFloors[tenant] = epoch
	g.epochAdvances++
	return nil
}

// Expire releases every active lease whose deadline is at or before now.
func (g *Guard) Expire(now uint64) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	cutoff := now
	if now < g.clock {
		cutoff = g.clock
	} else {
		g.clock = now
	}

	expired := 0
	for id, lease := range g.leases {
		if lease.info.Deadline <= cutoff {
			g.retireLease(id, lease, ErrLeaseExpired)
			expired++
		}
	}
	g.expired += uint64(expired)
	return expired
}

// Snapshot serializes the active state.
func (g *Guard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	snapshot := diskSnapshot{
		Version:       snapshotVersion,
		Clock:         g.clock,
		NextID:        g.nextID,
		IDsExhausted:  g.idsExhausted,
		Acquired:      g.acquired,
		Released:      g.released,
		Expired:       g.expired,
		Rejected:      g.rejected,
		EpochAdvances: g.epochAdvances,
		Tenants:       make([]snapshotTenant, 0, len(g.tenants)),
		Leases:        make([]snapshotLease, 0, len(g.leases)),
	}
	for _, tenant := range g.tenants {
		snapshot.Tenants = append(snapshot.Tenants, snapshotTenant{
			Name:         tenant.name,
			Quota:        tenant.quota,
			Used:         tenant.used,
			Epoch:        tenant.epoch,
			ActiveLeases: tenant.activeLeases,
		})
	}
	for _, lease := range g.leases {
		snapshot.Leases = append(snapshot.Leases, snapshotLease{
			ID:       lease.info.ID,
			Tenant:   lease.info.Tenant,
			Epoch:    lease.info.Epoch,
			Cost:     lease.info.Cost,
			Deadline: lease.info.Deadline,
		})
	}
	g.mu.RUnlock()

	sort.Slice(snapshot.Tenants, func(i, j int) bool {
		return snapshot.Tenants[i].Name < snapshot.Tenants[j].Name
	})
	sort.Slice(snapshot.Leases, func(i, j int) bool {
		return snapshot.Leases[i].ID < snapshot.Leases[j].ID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	if len(data) > maxSnapshotBytes {
		return nil, ErrInvalidSnapshot
	}
	return data, nil
}

// Restore validates a snapshot and swaps state atomically.
func (g *Guard) Restore(data []byte) error {
	if len(data) == 0 || len(data) > maxSnapshotBytes {
		return ErrInvalidSnapshot
	}

	var snapshot diskSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	restored, err := g.validateSnapshot(snapshot)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.validateAgainstCurrent(restored); err != nil {
		return err
	}

	nextID := restored.nextID
	idsExhausted := restored.idsExhausted
	if g.idsExhausted {
		nextID = 0
		idsExhausted = true
	} else if !idsExhausted && nextID < g.nextID {
		nextID = g.nextID
	}
	clock := g.clock
	if restored.clock > clock {
		clock = restored.clock
	}

	g.tenants = restored.tenants
	g.leases = restored.leases
	g.retired = make(map[uint64]retiredLease)
	g.retiredOrder = make([]uint64, 0, retiredHistory)
	g.retiredNext = 0
	g.nextID = nextID
	g.idsExhausted = idsExhausted
	g.clock = clock
	g.quotaUsed = restored.quotaUsed
	g.acquired = restored.acquired
	g.released = restored.released
	g.expired = restored.expired
	g.rejected = restored.rejected
	g.epochAdvances = restored.epochAdvances

	for name, tenant := range restored.tenants {
		if tenant.epoch > g.epochFloors[name] {
			g.epochFloors[name] = tenant.epoch
		}
	}
	return nil
}

// Stats returns the current counters.
func (g *Guard) Stats() Stats {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return Stats{
		Tenants:       len(g.tenants),
		ActiveLeases:  len(g.leases),
		QuotaUsed:     g.quotaUsed,
		Acquired:      g.acquired,
		Released:      g.released,
		Expired:       g.expired,
		Rejected:      g.rejected,
		EpochAdvances: g.epochAdvances,
	}
}

// TenantInfo returns one tenant's state.
func (g *Guard) TenantInfo(tenant string) (TenantInfo, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	current, ok := g.tenants[tenant]
	if !ok {
		return TenantInfo{}, ErrTenantUnknown
	}
	return TenantInfo{
		Name:         current.name,
		Quota:        current.quota,
		Used:         current.used,
		Epoch:        current.epoch,
		ActiveLeases: current.activeLeases,
	}, nil
}

// LeaseInfo returns one lease's state.
func (g *Guard) LeaseInfo(id uint64) (LeaseInfo, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if lease, ok := g.leases[id]; ok {
		return lease.info, nil
	}
	if retired, ok := g.retired[id]; ok {
		info := retired.info
		info.Active = false
		return info, nil
	}
	if g.isIssuedID(id) {
		return LeaseInfo{ID: id, Active: false}, nil
	}
	return LeaseInfo{}, ErrLeaseUnknown
}

func (g *Guard) retireLease(id uint64, lease *leaseState, reason error) {
	delete(g.leases, id)
	lease.info.Active = false
	g.quotaUsed -= lease.info.Cost
	if tenant := g.tenants[lease.info.Tenant]; tenant != nil {
		tenant.used -= lease.info.Cost
		tenant.activeLeases--
	}
	g.addRetired(id, retiredLease{info: lease.info, reason: reason})
}

func (g *Guard) addRetired(id uint64, retired retiredLease) {
	if len(g.retiredOrder) < retiredHistory {
		g.retiredOrder = append(g.retiredOrder, id)
	} else {
		oldID := g.retiredOrder[g.retiredNext]
		delete(g.retired, oldID)
		g.retiredOrder[g.retiredNext] = id
		g.retiredNext = (g.retiredNext + 1) % retiredHistory
	}
	g.retired[id] = retired
}

func (g *Guard) inactiveLeaseError(id uint64) error {
	if retired, ok := g.retired[id]; ok && retired.reason != nil {
		return retired.reason
	}
	if g.isIssuedID(id) {
		return ErrLeaseReleased
	}
	return ErrLeaseUnknown
}

func (g *Guard) isIssuedID(id uint64) bool {
	if id == 0 {
		return false
	}
	if g.idsExhausted {
		return true
	}
	return id < g.nextID
}

func (g *Guard) validateSnapshot(snapshot diskSnapshot) (*restoredState, error) {
	if snapshot.Version != snapshotVersion {
		return nil, ErrInvalidSnapshot
	}
	if len(snapshot.Tenants) > g.cfg.MaxTenants || len(snapshot.Leases) > g.cfg.MaxLeases {
		return nil, ErrInvalidSnapshot
	}
	if snapshot.IDsExhausted {
		if snapshot.NextID != 0 {
			return nil, ErrInvalidSnapshot
		}
	} else if snapshot.NextID == 0 {
		return nil, ErrInvalidSnapshot
	}

	state := &restoredState{
		tenants:       make(map[string]*tenantState, len(snapshot.Tenants)),
		leases:        make(map[uint64]*leaseState, len(snapshot.Leases)),
		nextID:        snapshot.NextID,
		idsExhausted:  snapshot.IDsExhausted,
		clock:         snapshot.Clock,
		acquired:      snapshot.Acquired,
		released:      snapshot.Released,
		expired:       snapshot.Expired,
		rejected:      snapshot.Rejected,
		epochAdvances: snapshot.EpochAdvances,
		tenantOrder:   make([]string, 0, len(snapshot.Tenants)),
	}

	declaredUsed := make(map[string]int64, len(snapshot.Tenants))
	declaredActive := make(map[string]int, len(snapshot.Tenants))
	for _, tenant := range snapshot.Tenants {
		if tenant.Name == "" {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := state.tenants[tenant.Name]; exists {
			return nil, ErrInvalidSnapshot
		}
		if tenant.Quota <= 0 || tenant.Used < 0 || tenant.Used > tenant.Quota || tenant.ActiveLeases < 0 {
			return nil, ErrInvalidSnapshot
		}
		state.tenants[tenant.Name] = &tenantState{
			name:  tenant.Name,
			quota: tenant.Quota,
			epoch: tenant.Epoch,
		}
		declaredUsed[tenant.Name] = tenant.Used
		declaredActive[tenant.Name] = tenant.ActiveLeases
		state.tenantOrder = append(state.tenantOrder, tenant.Name)
	}

	var maxLeaseID uint64
	for _, lease := range snapshot.Leases {
		if lease.ID == 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := state.leases[lease.ID]; exists {
			return nil, ErrInvalidSnapshot
		}
		tenant, exists := state.tenants[lease.Tenant]
		if !exists || lease.Epoch != tenant.epoch {
			return nil, ErrInvalidSnapshot
		}
		if lease.Cost <= 0 || lease.Cost > g.cfg.MaxCost || lease.Deadline == 0 {
			return nil, ErrInvalidSnapshot
		}
		if lease.Cost > tenant.quota-tenant.used {
			return nil, ErrInvalidSnapshot
		}
		if state.quotaUsed > math.MaxInt64-lease.Cost {
			return nil, ErrInvalidSnapshot
		}

		tenant.used += lease.Cost
		tenant.activeLeases++
		state.quotaUsed += lease.Cost
		if lease.ID > maxLeaseID {
			maxLeaseID = lease.ID
		}
		state.leases[lease.ID] = &leaseState{info: LeaseInfo{
			ID:       lease.ID,
			Tenant:   lease.Tenant,
			Epoch:    lease.Epoch,
			Cost:     lease.Cost,
			Deadline: lease.Deadline,
			Active:   true,
		}}
	}

	for _, name := range state.tenantOrder {
		tenant := state.tenants[name]
		if tenant.used != declaredUsed[name] || tenant.activeLeases != declaredActive[name] {
			return nil, ErrInvalidSnapshot
		}
	}
	if !snapshot.IDsExhausted && (maxLeaseID == ^uint64(0) || snapshot.NextID <= maxLeaseID) {
		return nil, ErrInvalidSnapshot
	}
	return state, nil
}

func (g *Guard) validateAgainstCurrent(state *restoredState) error {
	for name, tenant := range state.tenants {
		if floor, exists := g.epochFloors[name]; exists && tenant.epoch < floor {
			return errors.Join(ErrInvalidSnapshot, ErrEpochRegression)
		}
		if current, exists := g.tenants[name]; exists && tenant.epoch < current.epoch {
			return errors.Join(ErrInvalidSnapshot, ErrEpochRegression)
		}
	}
	return nil
}
