package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

const snapshotVersion = 1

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

type tenantState struct {
	name       string
	quota      int
	generation uint64
	used       int
	pending    int
}

type Lock struct {
	ID         uint64
	Tenant     string
	Path       string
	Mode       LockMode
	Generation uint64
	Active     bool
}

type Waiter struct {
	ID          uint64
	Tenant      string
	Path        string
	Mode        LockMode
	UpgradeLock uint64
	Deadline    uint64
	Generation  uint64
	State       WaiterState
	LockID      uint64
}

type waitRequest struct {
	tenant      string
	path        string
	mode        LockMode
	upgradeLock uint64
}

type snapshotTenant struct {
	Name       string `json:"name"`
	Quota      int    `json:"quota"`
	Generation uint64 `json:"generation"`
}

type snapshotLock struct {
	ID         uint64   `json:"id"`
	Tenant     string   `json:"tenant"`
	Path       string   `json:"path"`
	Mode       LockMode `json:"mode"`
	Generation uint64   `json:"generation"`
}

type snapshotWaiter struct {
	ID          uint64   `json:"id"`
	Tenant      string   `json:"tenant"`
	Path        string   `json:"path"`
	Mode        LockMode `json:"mode"`
	UpgradeLock uint64   `json:"upgrade_lock"`
	Deadline    uint64   `json:"deadline"`
	Generation  uint64   `json:"generation"`
}

type snapshotFile struct {
	Version int              `json:"version"`
	Config  Config           `json:"config"`
	NextID  uint64           `json:"next_id"`
	Tenants []snapshotTenant `json:"tenants"`
	Locks   []snapshotLock   `json:"locks"`
	Waiters []snapshotWaiter `json:"waiters"`
	Stats   Stats            `json:"stats"`
}

type restoredSnapshot struct {
	cfg     Config
	tenants map[string]*tenantState
	locks   map[uint64]*Lock
	waiters map[uint64]*Waiter
	queues  map[string][]uint64
	nextID  uint64
	stats   Stats
}

// Table is a concurrent multi-tenant file lock table with generation
// fencing, shared/exclusive upgrades, a bounded wait queue and snapshots.
type Table struct {
	mu      sync.Mutex
	cfg     Config
	tenants map[string]*tenantState
	locks   map[uint64]*Lock
	waiters map[uint64]*Waiter
	queues  map[string][]uint64
	nextID  uint64
	stats   Stats
}

// NewTable validates cfg and returns an empty Table.
func NewTable(cfg Config) (*Table, error) {
	if !validConfig(cfg) {
		return nil, ErrInvalidConfig
	}
	return &Table{
		cfg:     cfg,
		tenants: make(map[string]*tenantState),
		locks:   make(map[uint64]*Lock),
		waiters: make(map[uint64]*Waiter),
		queues:  make(map[string][]uint64),
		nextID:  1,
	}, nil
}

func validConfig(cfg Config) bool {
	return cfg.MaxTenants > 0 && cfg.MaxLocks > 0 && cfg.MaxWaiters >= 0
}

func validMode(mode LockMode) bool {
	return mode == ModeShared || mode == ModeExclusive
}

func validWaitDeadline(now, timeout uint64) bool {
	return timeout > 0 && now <= ^uint64(0)-timeout
}

func (t *Table) activeLockCountLocked() int {
	count := 0
	for _, lock := range t.locks {
		if lock.Active {
			count++
		}
	}
	return count
}

func (t *Table) pendingWaiterCountLocked() int {
	count := 0
	for _, waiter := range t.waiters {
		if waiter.State == WaiterPending {
			count++
		}
	}
	return count
}

func (t *Table) statsViewLocked() Stats {
	stats := t.stats
	stats.Tenants = len(t.tenants)
	stats.ActiveLocks = t.activeLockCountLocked()
	stats.Waiters = t.pendingWaiterCountLocked()
	return stats
}

func (t *Table) allocateIDLocked() uint64 {
	id := t.nextID
	t.nextID++
	return id
}

func (t *Table) tenantForRequestLocked(tenant string, generation uint64) (*tenantState, error) {
	tenantState, ok := t.tenants[tenant]
	if !ok {
		return nil, ErrTenantUnknown
	}
	if generation != tenantState.generation {
		return nil, ErrGenerationStale
	}
	return tenantState, nil
}

func modeConflicts(holder, requested LockMode) bool {
	if requested == ModeShared {
		return holder != ModeShared
	}
	return true
}

func activeLocksOnPath(locks map[uint64]*Lock, path string) []*Lock {
	active := make([]*Lock, 0)
	for _, lock := range locks {
		if lock.Active && lock.Path == path {
			active = append(active, lock)
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })
	return active
}

func conflictingLocks(locks map[uint64]*Lock, path string, mode LockMode, excludeID uint64) []*Lock {
	conflicts := make([]*Lock, 0)
	for _, lock := range activeLocksOnPath(locks, path) {
		if lock.ID == excludeID {
			continue
		}
		if modeConflicts(lock.Mode, mode) {
			conflicts = append(conflicts, lock)
		}
	}
	return conflicts
}

func addWaitEdge(graph map[string]map[string]struct{}, from, to string) {
	if from == "" || to == "" || from == to {
		return
	}
	edges, ok := graph[from]
	if !ok {
		edges = make(map[string]struct{})
		graph[from] = edges
	}
	edges[to] = struct{}{}
}

func addWaiterEdges(graph map[string]map[string]struct{}, locks map[uint64]*Lock, waiter *Waiter) {
	if waiter.State != WaiterPending {
		return
	}
	if waiter.UpgradeLock != 0 {
		for _, holder := range activeLocksOnPath(locks, waiter.Path) {
			if holder.ID == waiter.UpgradeLock {
				continue
			}
			addWaitEdge(graph, waiter.Tenant, holder.Tenant)
		}
		return
	}
	for _, holder := range conflictingLocks(locks, waiter.Path, waiter.Mode, 0) {
		addWaitEdge(graph, waiter.Tenant, holder.Tenant)
	}
}

func addRequestEdges(graph map[string]map[string]struct{}, locks map[uint64]*Lock, request waitRequest) {
	if request.upgradeLock != 0 {
		for _, holder := range activeLocksOnPath(locks, request.path) {
			if holder.ID == request.upgradeLock {
				continue
			}
			addWaitEdge(graph, request.tenant, holder.Tenant)
		}
		return
	}
	for _, holder := range conflictingLocks(locks, request.path, request.mode, 0) {
		addWaitEdge(graph, request.tenant, holder.Tenant)
	}
}

func graphHasCycle(graph map[string]map[string]struct{}) bool {
	const (
		unvisited = iota
		visiting
		visited
	)
	colors := make(map[string]int, len(graph))
	var visit func(string) bool
	visit = func(node string) bool {
		colors[node] = visiting
		for next := range graph[node] {
			switch colors[next] {
			case visiting:
				return true
			case unvisited:
				if visit(next) {
					return true
				}
			}
		}
		colors[node] = visited
		return false
	}
	for node := range graph {
		if colors[node] == unvisited && visit(node) {
			return true
		}
	}
	return false
}

func (t *Table) proposedRequestCreatesCycleLocked(request waitRequest) bool {
	graph := make(map[string]map[string]struct{})
	for _, waiter := range t.waiters {
		addWaiterEdges(graph, t.locks, waiter)
	}
	addRequestEdges(graph, t.locks, request)
	return graphHasCycle(graph)
}

func snapshotGraphHasCycle(locks map[uint64]*Lock, waiters map[uint64]*Waiter) bool {
	graph := make(map[string]map[string]struct{})
	for _, waiter := range waiters {
		addWaiterEdges(graph, locks, waiter)
	}
	return graphHasCycle(graph)
}

func removeQueueID(queue []uint64, waiterID uint64) []uint64 {
	kept := make([]uint64, 0, len(queue))
	for _, id := range queue {
		if id != waiterID {
			kept = append(kept, id)
		}
	}
	return kept
}

func (t *Table) removeWaiterFromQueueLocked(waiter *Waiter) {
	queue := t.queues[waiter.Path]
	queue = removeQueueID(queue, waiter.ID)
	if len(queue) == 0 {
		delete(t.queues, waiter.Path)
	} else {
		t.queues[waiter.Path] = queue
	}
}

func (t *Table) grantNewWaiterLocked(waiter *Waiter) bool {
	tenant := t.tenants[waiter.Tenant]
	if tenant == nil || tenant.used >= tenant.quota {
		return false
	}
	if t.activeLockCountLocked() >= t.cfg.MaxLocks {
		return false
	}
	lockID := t.allocateIDLocked()
	lock := &Lock{
		ID:         lockID,
		Tenant:     waiter.Tenant,
		Path:       waiter.Path,
		Mode:       waiter.Mode,
		Generation: tenant.generation,
		Active:     true,
	}
	t.locks[lockID] = lock
	waiter.State = WaiterGranted
	waiter.LockID = lockID
	tenant.used++
	tenant.pending--
	t.stats.LocksAcquired++
	t.stats.WaitersGranted++
	return true
}

func (t *Table) grantUpgradeWaiterLocked(waiter *Waiter) {
	lock := t.locks[waiter.UpgradeLock]
	lock.Mode = ModeExclusive
	waiter.State = WaiterGranted
	waiter.LockID = lock.ID
	if tenant := t.tenants[waiter.Tenant]; tenant != nil && tenant.pending > 0 {
		tenant.pending--
	}
	t.stats.Upgrades++
	t.stats.WaitersGranted++
}

func (t *Table) cancelBrokenWaiterLocked(waiter *Waiter) {
	waiter.State = WaiterCanceled
	if tenant := t.tenants[waiter.Tenant]; tenant != nil && tenant.pending > 0 {
		tenant.pending--
	}
	t.stats.WaitersCanceled++
	t.removeWaiterFromQueueLocked(waiter)
}

func (t *Table) promotePathLocked(path string) {
	queue := t.queues[path]
	for len(queue) > 0 {
		waiterID := queue[0]
		waiter := t.waiters[waiterID]
		if waiter == nil || waiter.State != WaiterPending {
			queue = queue[1:]
			continue
		}

		if waiter.UpgradeLock != 0 {
			lock := t.locks[waiter.UpgradeLock]
			if lock == nil || !lock.Active || lock.Tenant != waiter.Tenant ||
				lock.Path != path || lock.Mode != ModeShared {
				t.cancelBrokenWaiterLocked(waiter)
				queue = queue[1:]
				continue
			}
			if len(conflictingLocks(t.locks, path, ModeExclusive, lock.ID)) > 0 {
				break
			}
			t.grantUpgradeWaiterLocked(waiter)
			queue = queue[1:]
			continue
		}

		if len(conflictingLocks(t.locks, path, waiter.Mode, 0)) > 0 {
			break
		}
		if !t.grantNewWaiterLocked(waiter) {
			break
		}
		queue = queue[1:]
	}
	if len(queue) == 0 {
		delete(t.queues, path)
	} else {
		t.queues[path] = queue
	}
}

func (t *Table) promoteAllPathsLocked() {
	paths := make([]string, 0, len(t.queues))
	for path, queue := range t.queues {
		if len(queue) > 0 {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		t.promotePathLocked(path)
	}
}

func (t *Table) createImmediateLockLocked(tenant *tenantState, path string, mode LockMode) (*Lock, error) {
	if tenant.used >= tenant.quota {
		return nil, ErrQuotaExceeded
	}
	if t.activeLockCountLocked() >= t.cfg.MaxLocks {
		return nil, ErrCapacityExceeded
	}
	lockID := t.allocateIDLocked()
	lock := &Lock{
		ID:         lockID,
		Tenant:     tenant.name,
		Path:       path,
		Mode:       mode,
		Generation: tenant.generation,
		Active:     true,
	}
	t.locks[lockID] = lock
	tenant.used++
	t.stats.LocksAcquired++
	return lock, nil
}

func (t *Table) hasPendingUpgradeLocked(lockID uint64) bool {
	for _, waiter := range t.waiters {
		if waiter.State == WaiterPending && waiter.UpgradeLock == lockID {
			return true
		}
	}
	return false
}

// AddTenant creates a tenant with a positive lock quota.
func (t *Table) AddTenant(name string, quota int) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if name == "" || quota <= 0 {
		t.stats.Rejected++
		return ErrInvalidConfig
	}
	if _, exists := t.tenants[name]; exists {
		t.stats.Rejected++
		return ErrTenantExists
	}
	if len(t.tenants) >= t.cfg.MaxTenants {
		t.stats.Rejected++
		return ErrCapacityExceeded
	}
	t.tenants[name] = &tenantState{name: name, quota: quota}
	return nil
}

// Lock acquires a lock immediately or reports a conflict.
func (t *Table) Lock(tenant string, generation uint64, path string, mode LockMode) (uint64, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenantState, err := t.tenantForRequestLocked(tenant, generation)
	if err != nil {
		t.stats.Rejected++
		return 0, err
	}
	if path == "" || !validMode(mode) {
		t.stats.Rejected++
		return 0, ErrInvalidRequest
	}
	if len(conflictingLocks(t.locks, path, mode, 0)) > 0 {
		t.stats.Rejected++
		return 0, ErrConflict
	}
	lock, err := t.createImmediateLockLocked(tenantState, path, mode)
	if err != nil {
		t.stats.Rejected++
		return 0, err
	}
	return lock.ID, nil
}

// LockWait acquires immediately when possible and otherwise queues a request.
func (t *Table) LockWait(tenant string, generation uint64, path string, mode LockMode, now, timeout uint64) (Ticket, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenantState, err := t.tenantForRequestLocked(tenant, generation)
	if err != nil {
		t.stats.Rejected++
		return Ticket{}, err
	}
	if path == "" || !validMode(mode) || !validWaitDeadline(now, timeout) {
		t.stats.Rejected++
		return Ticket{}, ErrInvalidRequest
	}

	request := waitRequest{tenant: tenant, path: path, mode: mode}
	if t.proposedRequestCreatesCycleLocked(request) {
		t.stats.DeadlockRejections++
		t.stats.Rejected++
		return Ticket{}, ErrDeadlock
	}

	blockers := conflictingLocks(t.locks, path, mode, 0)
	queue := t.queues[path]
	if len(queue) == 0 && len(blockers) == 0 {
		lock, err := t.createImmediateLockLocked(tenantState, path, mode)
		if err != nil {
			t.stats.Rejected++
			return Ticket{}, err
		}
		return Ticket{Lock: lock.ID}, nil
	}

	if tenantState.used >= tenantState.quota {
		t.stats.Rejected++
		return Ticket{}, ErrQuotaExceeded
	}
	if t.pendingWaiterCountLocked() >= t.cfg.MaxWaiters {
		t.stats.Rejected++
		return Ticket{}, ErrWaitLimit
	}

	waiterID := t.allocateIDLocked()
	waiter := &Waiter{
		ID:         waiterID,
		Tenant:     tenant,
		Path:       path,
		Mode:       mode,
		Deadline:   now + timeout,
		Generation: tenantState.generation,
		State:      WaiterPending,
	}
	t.waiters[waiterID] = waiter
	t.queues[path] = append(t.queues[path], waiterID)
	tenantState.pending++
	return Ticket{Waiter: waiterID}, nil
}

// Upgrade converts a lone shared holder to exclusive.
func (t *Table) Upgrade(id uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	lock, exists := t.locks[id]
	if !exists {
		t.stats.Rejected++
		return ErrLockUnknown
	}
	if !lock.Active {
		t.stats.Rejected++
		return ErrLockReleased
	}
	if lock.Mode != ModeShared {
		t.stats.Rejected++
		return ErrInvalidRequest
	}
	if t.hasPendingUpgradeLocked(id) {
		t.stats.Rejected++
		return ErrInvalidRequest
	}
	if len(conflictingLocks(t.locks, lock.Path, ModeExclusive, id)) > 0 {
		t.stats.Rejected++
		return ErrConflict
	}
	lock.Mode = ModeExclusive
	t.stats.Upgrades++
	return nil
}

// UpgradeWait converts a shared holder to exclusive or queues the upgrade.
func (t *Table) UpgradeWait(id uint64, now, timeout uint64) (Ticket, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !validWaitDeadline(now, timeout) {
		t.stats.Rejected++
		return Ticket{}, ErrInvalidRequest
	}
	lock, exists := t.locks[id]
	if !exists {
		t.stats.Rejected++
		return Ticket{}, ErrLockUnknown
	}
	if !lock.Active {
		t.stats.Rejected++
		return Ticket{}, ErrLockReleased
	}
	if lock.Mode != ModeShared {
		t.stats.Rejected++
		return Ticket{}, ErrInvalidRequest
	}
	if t.hasPendingUpgradeLocked(id) {
		t.stats.Rejected++
		return Ticket{}, ErrInvalidRequest
	}

	request := waitRequest{
		tenant:      lock.Tenant,
		path:        lock.Path,
		mode:        ModeExclusive,
		upgradeLock: id,
	}
	if t.proposedRequestCreatesCycleLocked(request) {
		t.stats.DeadlockRejections++
		t.stats.Rejected++
		return Ticket{}, ErrDeadlock
	}

	blockers := conflictingLocks(t.locks, lock.Path, ModeExclusive, id)
	queue := t.queues[lock.Path]
	if len(queue) == 0 && len(blockers) == 0 {
		lock.Mode = ModeExclusive
		t.stats.Upgrades++
		return Ticket{Lock: id}, nil
	}

	if t.pendingWaiterCountLocked() >= t.cfg.MaxWaiters {
		t.stats.Rejected++
		return Ticket{}, ErrWaitLimit
	}

	waiterID := t.allocateIDLocked()
	waiter := &Waiter{
		ID:          waiterID,
		Tenant:      lock.Tenant,
		Path:        lock.Path,
		Mode:        ModeExclusive,
		UpgradeLock: id,
		Deadline:    now + timeout,
		Generation:  lock.Generation,
		State:       WaiterPending,
	}
	t.waiters[waiterID] = waiter
	t.queues[lock.Path] = append(t.queues[lock.Path], waiterID)
	if tenant := t.tenants[lock.Tenant]; tenant != nil {
		tenant.pending++
	}
	return Ticket{Waiter: waiterID}, nil
}

// Unlock releases a lock exactly once and promotes compatible waiters.
func (t *Table) Unlock(id uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	lock, exists := t.locks[id]
	if !exists {
		return ErrLockUnknown
	}
	if !lock.Active {
		return ErrLockReleased
	}

	lock.Active = false
	if tenant := t.tenants[lock.Tenant]; tenant != nil && tenant.used > 0 {
		tenant.used--
	}
	t.stats.LocksReleased++

	t.promotePathLocked(lock.Path)
	t.promoteAllPathsLocked()
	return nil
}

// AdvanceGeneration fences a tenant to a strictly greater generation.
func (t *Table) AdvanceGeneration(tenant string, generation uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	tenantState, exists := t.tenants[tenant]
	if !exists {
		return ErrTenantUnknown
	}
	if generation <= tenantState.generation {
		return ErrGenerationRegression
	}

	tenantState.generation = generation
	t.stats.GenerationAdvances++
	affectedPaths := make(map[string]struct{})

	for _, lock := range t.locks {
		if lock.Active && lock.Tenant == tenant {
			lock.Active = false
			if tenantState.used > 0 {
				tenantState.used--
			}
			t.stats.LocksInvalidated++
			affectedPaths[lock.Path] = struct{}{}
		}
	}

	for _, waiter := range t.waiters {
		if waiter.State == WaiterPending && waiter.Tenant == tenant {
			waiter.State = WaiterCanceled
			if tenantState.pending > 0 {
				tenantState.pending--
			}
			t.stats.WaitersCanceled++
			t.removeWaiterFromQueueLocked(waiter)
			affectedPaths[waiter.Path] = struct{}{}
		}
	}

	for path := range affectedPaths {
		t.promotePathLocked(path)
	}
	t.promoteAllPathsLocked()
	return nil
}

// ExpireWaits expires queued requests whose deadline is at or before now.
func (t *Table) ExpireWaits(now uint64) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	expired := 0
	affectedPaths := make(map[string]struct{})
	for _, waiter := range t.waiters {
		if waiter.State != WaiterPending || waiter.Deadline > now {
			continue
		}
		waiter.State = WaiterExpired
		if tenant := t.tenants[waiter.Tenant]; tenant != nil && tenant.pending > 0 {
			tenant.pending--
		}
		t.stats.WaitersExpired++
		t.removeWaiterFromQueueLocked(waiter)
		affectedPaths[waiter.Path] = struct{}{}
		expired++
	}

	for path := range affectedPaths {
		t.promotePathLocked(path)
	}
	return expired
}

// Stats returns the current counters.
func (t *Table) Stats() Stats {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.statsViewLocked()
}

// TenantInfo returns one tenant's state.
func (t *Table) TenantInfo(tenant string) (TenantInfo, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tenantState, exists := t.tenants[tenant]
	if !exists {
		return TenantInfo{}, ErrTenantUnknown
	}
	return TenantInfo{
		Name:       tenantState.name,
		Quota:      tenantState.quota,
		Used:       tenantState.used,
		Pending:    tenantState.pending,
		Generation: tenantState.generation,
	}, nil
}

// LockInfo returns one lock's state.
func (t *Table) LockInfo(id uint64) (LockInfo, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	lock, exists := t.locks[id]
	if !exists {
		return LockInfo{}, ErrLockUnknown
	}
	return LockInfo{
		ID:         lock.ID,
		Tenant:     lock.Tenant,
		Path:       lock.Path,
		Mode:       lock.Mode,
		Generation: lock.Generation,
		Active:     lock.Active,
	}, nil
}

// WaiterInfo returns one queued request's state.
func (t *Table) WaiterInfo(id uint64) (WaiterInfo, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	waiter, exists := t.waiters[id]
	if !exists {
		return WaiterInfo{}, ErrWaiterUnknown
	}
	return WaiterInfo{
		ID:          waiter.ID,
		Tenant:      waiter.Tenant,
		Path:        waiter.Path,
		Mode:        waiter.Mode,
		UpgradeLock: waiter.UpgradeLock,
		Deadline:    waiter.Deadline,
		State:       waiter.State,
		LockID:      waiter.LockID,
	}, nil
}

// Snapshot serializes the live state.
func (t *Table) Snapshot() ([]byte, error) {
	t.mu.Lock()
	snapshot := snapshotFile{
		Version: snapshotVersion,
		Config:  t.cfg,
		NextID:  t.nextID,
		Tenants: make([]snapshotTenant, 0, len(t.tenants)),
		Locks:   make([]snapshotLock, 0, t.activeLockCountLocked()),
		Waiters: make([]snapshotWaiter, 0, t.pendingWaiterCountLocked()),
		Stats:   t.statsViewLocked(),
	}
	for _, tenantState := range t.tenants {
		snapshot.Tenants = append(snapshot.Tenants, snapshotTenant{
			Name:       tenantState.name,
			Quota:      tenantState.quota,
			Generation: tenantState.generation,
		})
	}
	for _, lock := range t.locks {
		if !lock.Active {
			continue
		}
		snapshot.Locks = append(snapshot.Locks, snapshotLock{
			ID:         lock.ID,
			Tenant:     lock.Tenant,
			Path:       lock.Path,
			Mode:       lock.Mode,
			Generation: lock.Generation,
		})
	}
	for _, waiter := range t.waiters {
		if waiter.State != WaiterPending {
			continue
		}
		snapshot.Waiters = append(snapshot.Waiters, snapshotWaiter{
			ID:          waiter.ID,
			Tenant:      waiter.Tenant,
			Path:        waiter.Path,
			Mode:        waiter.Mode,
			UpgradeLock: waiter.UpgradeLock,
			Deadline:    waiter.Deadline,
			Generation:  waiter.Generation,
		})
	}
	t.mu.Unlock()

	sort.Slice(snapshot.Tenants, func(i, j int) bool { return snapshot.Tenants[i].Name < snapshot.Tenants[j].Name })
	sort.Slice(snapshot.Locks, func(i, j int) bool { return snapshot.Locks[i].ID < snapshot.Locks[j].ID })
	sort.Slice(snapshot.Waiters, func(i, j int) bool { return snapshot.Waiters[i].ID < snapshot.Waiters[j].ID })

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func buildSnapshotCandidate(snapshot snapshotFile) (*restoredSnapshot, error) {
	if snapshot.Version != snapshotVersion || !validConfig(snapshot.Config) {
		return nil, ErrInvalidSnapshot
	}
	if len(snapshot.Tenants) > snapshot.Config.MaxTenants ||
		len(snapshot.Locks) > snapshot.Config.MaxLocks ||
		len(snapshot.Waiters) > snapshot.Config.MaxWaiters {
		return nil, ErrInvalidSnapshot
	}

	candidate := &restoredSnapshot{
		cfg:     snapshot.Config,
		tenants: make(map[string]*tenantState, len(snapshot.Tenants)),
		locks:   make(map[uint64]*Lock, len(snapshot.Locks)),
		waiters: make(map[uint64]*Waiter, len(snapshot.Waiters)),
		queues:  make(map[string][]uint64),
	}

	tenantGenerations := make(map[string]uint64, len(snapshot.Tenants))
	for _, tenant := range snapshot.Tenants {
		if tenant.Name == "" || tenant.Quota <= 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := candidate.tenants[tenant.Name]; exists {
			return nil, ErrInvalidSnapshot
		}
		candidate.tenants[tenant.Name] = &tenantState{
			name:       tenant.Name,
			quota:      tenant.Quota,
			generation: tenant.Generation,
		}
		tenantGenerations[tenant.Name] = tenant.Generation
	}

	sort.Slice(snapshot.Waiters, func(i, j int) bool { return snapshot.Waiters[i].ID < snapshot.Waiters[j].ID })

	lockByID := make(map[uint64]*Lock, len(snapshot.Locks))
	entityIDs := make(map[uint64]struct{}, len(snapshot.Locks)+len(snapshot.Waiters))
	maxEntityID := uint64(0)
	lockUsage := make(map[string]int, len(snapshot.Tenants))

	for _, recordedLock := range snapshot.Locks {
		if recordedLock.ID == 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, duplicate := entityIDs[recordedLock.ID]; duplicate {
			return nil, ErrInvalidSnapshot
		}
		entityIDs[recordedLock.ID] = struct{}{}

		tenant, exists := candidate.tenants[recordedLock.Tenant]
		if !exists || recordedLock.Path == "" || !validMode(recordedLock.Mode) {
			return nil, ErrInvalidSnapshot
		}
		if recordedLock.Generation != tenant.generation {
			return nil, ErrInvalidSnapshot
		}
		lockUsage[recordedLock.Tenant]++
		if lockUsage[recordedLock.Tenant] > tenant.quota {
			return nil, ErrInvalidSnapshot
		}

		lock := &Lock{
			ID:         recordedLock.ID,
			Tenant:     recordedLock.Tenant,
			Path:       recordedLock.Path,
			Mode:       recordedLock.Mode,
			Generation: recordedLock.Generation,
			Active:     true,
		}
		candidate.locks[recordedLock.ID] = lock
		lockByID[recordedLock.ID] = lock
		tenant.used = lockUsage[recordedLock.Tenant]
		if recordedLock.ID > maxEntityID {
			maxEntityID = recordedLock.ID
		}
	}

	for _, recordedWaiter := range snapshot.Waiters {
		if recordedWaiter.ID == 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, duplicate := entityIDs[recordedWaiter.ID]; duplicate {
			return nil, ErrInvalidSnapshot
		}
		entityIDs[recordedWaiter.ID] = struct{}{}

		tenant, exists := candidate.tenants[recordedWaiter.Tenant]
		if !exists || recordedWaiter.Path == "" || !validMode(recordedWaiter.Mode) ||
			recordedWaiter.Generation != tenant.generation {
			return nil, ErrInvalidSnapshot
		}

		if recordedWaiter.UpgradeLock != 0 {
			target, exists := lockByID[recordedWaiter.UpgradeLock]
			if !exists || target.Tenant != recordedWaiter.Tenant ||
				target.Path != recordedWaiter.Path || target.Mode != ModeShared ||
				recordedWaiter.Mode != ModeExclusive {
				return nil, ErrInvalidSnapshot
			}
		}

		waiter := &Waiter{
			ID:          recordedWaiter.ID,
			Tenant:      recordedWaiter.Tenant,
			Path:        recordedWaiter.Path,
			Mode:        recordedWaiter.Mode,
			UpgradeLock: recordedWaiter.UpgradeLock,
			Deadline:    recordedWaiter.Deadline,
			Generation:  recordedWaiter.Generation,
			State:       WaiterPending,
		}
		candidate.waiters[recordedWaiter.ID] = waiter
		tenant.pending++
		candidate.queues[recordedWaiter.Path] = append(candidate.queues[recordedWaiter.Path], recordedWaiter.ID)
		if recordedWaiter.ID > maxEntityID {
			maxEntityID = recordedWaiter.ID
		}
	}

	if snapshot.NextID <= maxEntityID {
		return nil, ErrInvalidSnapshot
	}
	if snapshotGraphHasCycle(candidate.locks, candidate.waiters) {
		return nil, ErrInvalidSnapshot
	}

	stats := snapshot.Stats
	stats.Tenants = len(candidate.tenants)
	stats.ActiveLocks = len(candidate.locks)
	stats.Waiters = len(candidate.waiters)
	candidate.stats = stats
	candidate.nextID = snapshot.NextID
	return candidate, nil
}

// Restore validates a snapshot and swaps state atomically.
func (t *Table) Restore(data []byte) error {
	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	candidate, err := buildSnapshotCandidate(snapshot)
	if err != nil {
		return ErrInvalidSnapshot
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	for name, current := range t.tenants {
		restoredTenant, exists := candidate.tenants[name]
		if !exists || restoredTenant.generation < current.generation {
			return ErrInvalidSnapshot
		}
	}
	if candidate.nextID < t.nextID {
		return ErrInvalidSnapshot
	}

	t.cfg = candidate.cfg
	t.tenants = candidate.tenants
	t.locks = candidate.locks
	t.waiters = candidate.waiters
	t.queues = candidate.queues
	t.nextID = candidate.nextID
	t.stats = candidate.stats
	return nil
}
