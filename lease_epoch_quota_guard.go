package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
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
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

const (
	snapshotVersion   = 1
	absoluteMaxLeases = 4096
	historyLimit      = absoluteMaxLeases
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
	quotaUsed     int64
	tenantOrder   []string
	leaseOrder    []uint64
	acquired      uint64
	released      uint64
	expired       uint64
	rejected      uint64
	epochAdvances uint64
}

// NewGuard validates cfg and returns an empty Guard.
func NewGuard(cfg Config) (*Guard, error) {
	if cfg.MaxTenants <= 0 || cfg.MaxLeases <= 0 || cfg.MaxCost <= 0 || cfg.MaxTTL == 0 {
		return nil, ErrInvalidConfig
	}
	if cfg.MaxLeases > absoluteMaxLeases {
		cfg.MaxLeases = absoluteMaxLeases
	}
	return &Guard{
		cfg:     cfg,
		tenants: make(map[string]*tenantState),
		leases:  make(map[uint64]*leaseState),
		retired: make(map[uint64]retiredLease),
		nextID:  1,
	}, nil
}

// RegisterTenant creates a tenant with a positive quota.
func (g *Guard) RegisterTenant(name string, quota int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if strings.TrimSpace(name) == "" || quota <= 0 {
		g.rejected++
		return ErrInvalidConfig
	}
	if _, ok := g.tenants[name]; ok {
		g.rejected++
		return ErrTenantExists
	}
	if len(g.tenants) >= g.cfg.MaxTenants {
		g.rejected++
		return ErrCapacityExceeded
	}
	g.tenants[name] = &tenantState{name: name, quota: quota}
	return nil
}

// Acquire reserves cost from the tenant's quota and returns a lease id.
func (g *Guard) Acquire(tenant string, epoch uint64, cost int64, ttl uint64, now uint64) (uint64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	t, ok := g.tenants[tenant]
	if !ok {
		g.rejected++
		return 0, ErrTenantUnknown
	}
	if epoch != t.epoch {
		g.rejected++
		return 0, ErrEpochStale
	}
	if cost <= 0 || cost > g.cfg.MaxCost || ttl == 0 || ttl > g.cfg.MaxTTL || now > math.MaxUint64-ttl {
		g.rejected++
		return 0, ErrInvalidCost
	}
	if cost > t.quota-t.used {
		g.rejected++
		return 0, ErrQuotaExceeded
	}
	if len(g.leases) >= g.cfg.MaxLeases || g.idsExhausted {
		g.rejected++
		return 0, ErrCapacityExceeded
	}

	id := g.nextID
	if id == math.MaxUint64 {
		g.nextID = 0
		g.idsExhausted = true
	} else {
		g.nextID++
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
	t.used += cost
	t.activeLeases++
	g.quotaUsed += cost
	g.acquired++
	return id, nil
}

// Renew extends an active lease.
func (g *Guard) Renew(id uint64, epoch uint64, ttl uint64, now uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if ttl == 0 || ttl > g.cfg.MaxTTL || now > math.MaxUint64-ttl {
		g.rejected++
		return ErrInvalidCost
	}
	ls, ok := g.leases[id]
	if !ok {
		g.rejected++
		return g.inactiveLeaseError(id)
	}
	t := g.tenants[ls.info.Tenant]
	if epoch != ls.info.Epoch || t == nil || epoch != t.epoch {
		g.rejected++
		return ErrEpochStale
	}
	if now >= ls.info.Deadline {
		g.retireLease(id, ls, ErrLeaseExpired)
		g.expired++
		g.rejected++
		return ErrLeaseExpired
	}
	ls.info.Deadline = now + ttl
	return nil
}

// Release frees the lease's quota exactly once.
func (g *Guard) Release(id uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	ls, ok := g.leases[id]
	if !ok {
		g.rejected++
		return g.inactiveLeaseError(id)
	}
	g.retireLease(id, ls, ErrLeaseReleased)
	g.released++
	return nil
}

// AdvanceEpoch moves a tenant to a strictly greater epoch.
func (g *Guard) AdvanceEpoch(tenant string, epoch uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	t, ok := g.tenants[tenant]
	if !ok {
		g.rejected++
		return ErrTenantUnknown
	}
	if epoch <= t.epoch {
		g.rejected++
		return ErrEpochRegression
	}
	for id, ls := range g.leases {
		if ls.info.Tenant == tenant {
			g.retireLease(id, ls, ErrEpochStale)
		}
	}
	t.epoch = epoch
	g.epochAdvances++
	return nil
}

// Expire releases every active lease whose deadline is at or before now.
func (g *Guard) Expire(now uint64) int {
	g.mu.Lock()
	defer g.mu.Unlock()

	n := 0
	for id, ls := range g.leases {
		if ls.info.Deadline <= now {
			g.retireLease(id, ls, ErrLeaseExpired)
			n++
		}
	}
	g.expired += uint64(n)
	return n
}

// Snapshot serializes the active state.
func (g *Guard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	snap := diskSnapshot{
		Version:       snapshotVersion,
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
	for _, t := range g.tenants {
		snap.Tenants = append(snap.Tenants, snapshotTenant{
			Name:         t.name,
			Quota:        t.quota,
			Used:         t.used,
			Epoch:        t.epoch,
			ActiveLeases: t.activeLeases,
		})
	}
	for _, ls := range g.leases {
		snap.Leases = append(snap.Leases, snapshotLease{
			ID:       ls.info.ID,
			Tenant:   ls.info.Tenant,
			Epoch:    ls.info.Epoch,
			Cost:     ls.info.Cost,
			Deadline: ls.info.Deadline,
		})
	}
	g.mu.RUnlock()

	sort.Slice(snap.Tenants, func(i, j int) bool {
		return snap.Tenants[i].Name < snap.Tenants[j].Name
	})
	sort.Slice(snap.Leases, func(i, j int) bool {
		return snap.Leases[i].ID < snap.Leases[j].ID
	})
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return data, nil
}

// Restore validates a snapshot and swaps state atomically.
func (g *Guard) Restore(data []byte) error {
	var snap diskSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	restored, err := g.validateSnapshot(snap)
	if err != nil {
		return ErrInvalidSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.validateAgainstCurrent(restored); err != nil {
		return ErrInvalidSnapshot
	}
	nextID := restored.nextID
	idsExhausted := restored.idsExhausted
	if g.idsExhausted {
		nextID = 0
		idsExhausted = true
	} else if !idsExhausted && nextID < g.nextID {
		nextID = g.nextID
	}

	g.tenants = restored.tenants
	g.leases = restored.leases
	g.retired = make(map[uint64]retiredLease)
	g.retiredOrder = make([]uint64, 0, historyLimit)
	g.retiredNext = 0
	g.nextID = nextID
	g.idsExhausted = idsExhausted
	g.quotaUsed = restored.quotaUsed
	g.acquired = restored.acquired
	g.released = restored.released
	g.expired = restored.expired
	g.rejected = restored.rejected
	g.epochAdvances = restored.epochAdvances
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
	t, ok := g.tenants[tenant]
	if !ok {
		return TenantInfo{}, ErrTenantUnknown
	}
	return TenantInfo{
		Name:         t.name,
		Quota:        t.quota,
		Used:         t.used,
		Epoch:        t.epoch,
		ActiveLeases: t.activeLeases,
	}, nil
}

// LeaseInfo returns one lease's state.
func (g *Guard) LeaseInfo(id uint64) (LeaseInfo, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if ls, ok := g.leases[id]; ok {
		return ls.info, nil
	}
	if r, ok := g.retired[id]; ok {
		r.info.Active = false
		return r.info, nil
	}
	if g.isIssuedID(id) {
		return LeaseInfo{ID: id, Active: false}, nil
	}
	return LeaseInfo{}, ErrLeaseUnknown
}

func (g *Guard) retireLease(id uint64, ls *leaseState, reason error) {
	delete(g.leases, id)
	ls.info.Active = false
	g.quotaUsed -= ls.info.Cost
	if t := g.tenants[ls.info.Tenant]; t != nil {
		t.used -= ls.info.Cost
		t.activeLeases--
	}
	g.addRetired(id, retiredLease{info: ls.info, reason: reason})
}

func (g *Guard) addRetired(id uint64, r retiredLease) {
	if historyLimit == 0 {
		return
	}
	if len(g.retiredOrder) < historyLimit {
		g.retiredOrder = append(g.retiredOrder, id)
	} else {
		old := g.retiredOrder[g.retiredNext]
		delete(g.retired, old)
		g.retiredOrder[g.retiredNext] = id
		g.retiredNext = (g.retiredNext + 1) % historyLimit
	}
	g.retired[id] = r
}

func (g *Guard) inactiveLeaseError(id uint64) error {
	if r, ok := g.retired[id]; ok {
		if r.reason != nil {
			return r.reason
		}
		return ErrLeaseReleased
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

func (g *Guard) validateSnapshot(snap diskSnapshot) (*restoredState, error) {
	if snap.Version != snapshotVersion {
		return nil, ErrInvalidSnapshot
	}
	if len(snap.Tenants) > g.cfg.MaxTenants || len(snap.Leases) > g.cfg.MaxLeases {
		return nil, ErrInvalidSnapshot
	}
	if snap.IDsExhausted {
		if snap.NextID != 0 {
			return nil, ErrInvalidSnapshot
		}
	} else if snap.NextID == 0 {
		return nil, ErrInvalidSnapshot
	}

	state := &restoredState{
		tenants:       make(map[string]*tenantState, len(snap.Tenants)),
		leases:        make(map[uint64]*leaseState, len(snap.Leases)),
		nextID:        snap.NextID,
		idsExhausted:  snap.IDsExhausted,
		acquired:      snap.Acquired,
		released:      snap.Released,
		expired:       snap.Expired,
		rejected:      snap.Rejected,
		epochAdvances: snap.EpochAdvances,
		tenantOrder:   make([]string, 0, len(snap.Tenants)),
		leaseOrder:    make([]uint64, 0, len(snap.Leases)),
	}

	declaredUsed := make(map[string]int64, len(snap.Tenants))
	declaredActive := make(map[string]int, len(snap.Tenants))
	for _, st := range snap.Tenants {
		if strings.TrimSpace(st.Name) == "" {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := state.tenants[st.Name]; exists {
			return nil, ErrInvalidSnapshot
		}
		if st.Quota <= 0 || st.Used < 0 || st.Used > st.Quota || st.ActiveLeases < 0 {
			return nil, ErrInvalidSnapshot
		}
		state.tenants[st.Name] = &tenantState{
			name:  st.Name,
			quota: st.Quota,
			epoch: st.Epoch,
		}
		declaredUsed[st.Name] = st.Used
		declaredActive[st.Name] = st.ActiveLeases
		state.tenantOrder = append(state.tenantOrder, st.Name)
	}

	var maxLeaseID uint64
	for _, sl := range snap.Leases {
		if sl.ID == 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := state.leases[sl.ID]; exists {
			return nil, ErrInvalidSnapshot
		}
		t, exists := state.tenants[sl.Tenant]
		if !exists || sl.Epoch != t.epoch {
			return nil, ErrInvalidSnapshot
		}
		if sl.Cost <= 0 || sl.Cost > g.cfg.MaxCost || sl.Deadline == 0 {
			return nil, ErrInvalidSnapshot
		}
		if sl.Cost > t.quota-t.used {
			return nil, ErrInvalidSnapshot
		}
		t.used += sl.Cost
		t.activeLeases++
		if t.used > math.MaxInt64-state.quotaUsed {
			return nil, ErrInvalidSnapshot
		}
		state.quotaUsed += sl.Cost
		if sl.ID > maxLeaseID {
			maxLeaseID = sl.ID
		}
		state.leases[sl.ID] = &leaseState{info: LeaseInfo{
			ID:       sl.ID,
			Tenant:   sl.Tenant,
			Epoch:    sl.Epoch,
			Cost:     sl.Cost,
			Deadline: sl.Deadline,
			Active:   true,
		}}
		state.leaseOrder = append(state.leaseOrder, sl.ID)
	}

	for _, name := range state.tenantOrder {
		t := state.tenants[name]
		if t.used != declaredUsed[name] || t.activeLeases != declaredActive[name] {
			return nil, ErrInvalidSnapshot
		}
	}
	if !snap.IDsExhausted {
		if maxLeaseID == math.MaxUint64 || snap.NextID <= maxLeaseID {
			return nil, ErrInvalidSnapshot
		}
	}
	return state, nil
}

func (g *Guard) validateAgainstCurrent(restored *restoredState) error {
	for name, t := range restored.tenants {
		if current, ok := g.tenants[name]; ok && t.epoch < current.epoch {
			return ErrInvalidSnapshot
		}
	}
	return nil
}
