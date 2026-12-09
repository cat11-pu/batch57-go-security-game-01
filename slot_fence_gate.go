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
	ErrInvalidSlot      = errors.New("slot id is out of range")
	ErrSlotUnassigned   = errors.New("slot has no owner")
	ErrSlotAssigned     = errors.New("slot already has an owner")
	ErrOwnerExists      = errors.New("owner already exists")
	ErrOwnerUnknown     = errors.New("owner is unknown")
	ErrSameOwner        = errors.New("migration target is the current owner")
	ErrMigrationActive  = errors.New("slot already has an active migration")
	ErrNoMigration      = errors.New("slot has no active migration")
	ErrTokenStale       = errors.New("fencing token is stale")
	ErrTokenRegression  = errors.New("fencing token must strictly increase")
	ErrNotFrozen        = errors.New("source has not confirmed the freeze")
	ErrNotClaimed       = errors.New("target has not claimed the slot")
	ErrAlreadyFrozen    = errors.New("source is already frozen")
	ErrAlreadyClaimed   = errors.New("target already claimed the slot")
	ErrSlotFrozen       = errors.New("slot is not serving")
	ErrInvalidCost      = errors.New("invalid cost or ttl")
	ErrQuotaExceeded    = errors.New("owner quota exceeded")
	ErrCapacityExceeded = errors.New("lease capacity exceeded")
	ErrLeaseUnknown     = errors.New("lease is unknown")
	ErrLeaseReleased    = errors.New("lease was already released")
	ErrLeaseExpired     = errors.New("lease has expired")
	ErrLeaseRevoked     = errors.New("lease was revoked by a fence advance")
	ErrInvalidSnapshot  = errors.New("invalid snapshot")
)

// Config holds the hard limits of a SlotFenceGate.
type Config struct {
	Slots     int    `json:"slots"`
	MaxLeases int    `json:"max_leases"`
	MaxCost   int64  `json:"max_cost"`
	MaxTTL    uint64 `json:"max_ttl"`
}

// Phase is the migration phase of one slot.
type Phase int

const (
	// PhaseStable means the slot serves traffic under its current fence.
	PhaseStable Phase = iota
	// PhaseFrozenPending means a migration was opened but the source has not
	// yet confirmed that it stopped serving the slot.
	PhaseFrozenPending
	// PhaseFrozen means the source confirmed the freeze and the target may claim.
	PhaseFrozen
	// PhaseClaimed means the target claimed the slot and may confirm adoption.
	PhaseClaimed
)

// LeaseState is the lifecycle state of one lease. A lease never leaves a
// terminal state: released, expired and revoked are final.
type LeaseState int

const (
	LeaseActive LeaseState = iota
	LeaseReleased
	LeaseExpired
	LeaseRevoked
)

// Stats is a point-in-time counter view. It is copied, never shared.
type Stats struct {
	Slots        int
	Owners       int
	ActiveLeases int
	CapacityUsed int64
	Assigned     uint64
	Grants       uint64
	Renewals     uint64
	Released     uint64
	Expired      uint64
	Revoked      uint64
	Rejections   uint64
	Migrations   uint64
	Aborts       uint64
}

// OwnerInfo is a read-only view of one owner.
type OwnerInfo struct {
	Name         string
	Quota        int64
	Used         int64
	ActiveLeases int
}

// SlotInfo is a read-only view of one slot.
type SlotInfo struct {
	Slot     int
	Owner    string
	Fence    uint64
	MaxToken uint64
	Phase    Phase
	Source   string
	Target   string
	Token    uint64
	Leases   int
}

// LeaseInfo is a read-only view of one lease.
type LeaseInfo struct {
	ID       uint64
	Slot     int
	Owner    string
	Fence    uint64
	Cost     int64
	Deadline uint64
	State    LeaseState
}

type ownerState struct {
	quota  int64
	used   int64
	active int
}

type slotState struct {
	owner    string
	fence    uint64
	maxToken uint64
	phase    Phase
	source   string
	target   string
	token    uint64
}

type leaseState struct {
	id       uint64
	slot     int
	owner    string
	fence    uint64
	cost     int64
	deadline uint64
	state    LeaseState
}

type gateCounters struct {
	assigned   uint64
	grants     uint64
	renewals   uint64
	released   uint64
	expired    uint64
	revoked    uint64
	rejections uint64
	migrations uint64
	aborts     uint64
}

// SlotFenceGate is a concurrent slot-migration fencing state machine. A slot
// serves leases under one fencing token. A migration opens a strictly greater
// token, freezes the source, lets the target claim and confirm, and only then
// moves ownership. Confirming revokes every old-fence lease on the slot and
// returns its quota exactly once. Aborting burns the migration token without
// touching the leases. Restores are monotonic: they can never rewind a slot's
// owner, fence, burned token, lease ids or terminal lease states.
type SlotFenceGate struct {
	mu sync.Mutex

	cfg    Config
	owners map[string]*ownerState
	slots  []slotState
	leases map[uint64]*leaseState
	nextID uint64

	activeLeases int
	capacityUsed int64
	counters     gateCounters
}

const snapshotVersion = 1

type snapshotDoc struct {
	Version  int              `json:"version"`
	NextID   uint64           `json:"next_id"`
	Owners   []snapshotOwner  `json:"owners"`
	Slots    []snapshotSlot   `json:"slots"`
	Leases   []snapshotLease  `json:"leases"`
	Counters snapshotCounters `json:"counters"`
}

type snapshotOwner struct {
	Name         string `json:"name"`
	Quota        int64  `json:"quota"`
	Used         int64  `json:"used"`
	ActiveLeases int    `json:"active_leases"`
}

type snapshotSlot struct {
	Slot     int    `json:"slot"`
	Owner    string `json:"owner"`
	Fence    uint64 `json:"fence"`
	MaxToken uint64 `json:"max_token"`
	Phase    Phase  `json:"phase"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Token    uint64 `json:"token"`
	Leases   int    `json:"leases"`
}

type snapshotLease struct {
	ID       uint64     `json:"id"`
	Slot     int        `json:"slot"`
	Owner    string     `json:"owner"`
	Fence    uint64     `json:"fence"`
	Cost     int64      `json:"cost"`
	Deadline uint64     `json:"deadline"`
	State    LeaseState `json:"state"`
}

type snapshotCounters struct {
	Assigned   uint64 `json:"assigned"`
	Grants     uint64 `json:"grants"`
	Renewals   uint64 `json:"renewals"`
	Released   uint64 `json:"released"`
	Expired    uint64 `json:"expired"`
	Revoked    uint64 `json:"revoked"`
	Rejections uint64 `json:"rejections"`
	Migrations uint64 `json:"migrations"`
	Aborts     uint64 `json:"aborts"`
}

// NewSlotFenceGate validates cfg and returns an empty gate.
func NewSlotFenceGate(cfg Config) (*SlotFenceGate, error) {
	if cfg.Slots <= 0 || cfg.MaxLeases <= 0 || cfg.MaxCost <= 0 || cfg.MaxTTL == 0 {
		return nil, ErrInvalidConfig
	}
	return &SlotFenceGate{
		cfg:    cfg,
		owners: make(map[string]*ownerState),
		slots:  make([]slotState, cfg.Slots),
		leases: make(map[uint64]*leaseState),
		nextID: 1,
	}, nil
}

// RegisterOwner creates an owner with a positive capacity quota.
func (m *SlotFenceGate) RegisterOwner(name string, quota int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.TrimSpace(name) == "" || quota <= 0 {
		m.reject()
		return ErrInvalidConfig
	}
	if _, ok := m.owners[name]; ok {
		m.reject()
		return ErrOwnerExists
	}
	m.owners[name] = &ownerState{quota: quota}
	return nil
}

// AssignSlot bootstraps an unassigned slot with its first owner and token.
func (m *SlotFenceGate) AssignSlot(slot int, owner string, token uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.validSlot(slot) {
		m.reject()
		return ErrInvalidSlot
	}
	s := &m.slots[slot-1]
	if s.owner != "" {
		m.reject()
		return ErrSlotAssigned
	}
	if owner == "" {
		m.reject()
		return ErrOwnerUnknown
	}
	if _, ok := m.owners[owner]; !ok {
		m.reject()
		return ErrOwnerUnknown
	}
	if token == 0 || token <= s.maxToken {
		m.reject()
		return ErrTokenRegression
	}

	s.owner = owner
	s.fence = token
	s.maxToken = token
	s.phase = PhaseStable
	s.source = ""
	s.target = ""
	s.token = 0
	m.counters.assigned++
	return nil
}

// BeginMigration opens a migration of slot towards target under a strictly
// greater fencing token.
func (m *SlotFenceGate) BeginMigration(slot int, target string, token uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.validSlot(slot) {
		m.reject()
		return ErrInvalidSlot
	}
	s := &m.slots[slot-1]
	if s.owner == "" {
		m.reject()
		return ErrSlotUnassigned
	}
	if target == "" {
		m.reject()
		return ErrOwnerUnknown
	}
	if _, ok := m.owners[target]; !ok {
		m.reject()
		return ErrOwnerUnknown
	}
	if target == s.owner {
		m.reject()
		return ErrSameOwner
	}
	if s.phase != PhaseStable {
		m.reject()
		return ErrMigrationActive
	}
	if token == 0 || token <= s.maxToken {
		m.reject()
		return ErrTokenRegression
	}

	s.maxToken = token
	s.phase = PhaseFrozenPending
	s.source = s.owner
	s.target = target
	s.token = token
	return nil
}

// FreezeSource records the source-side confirmation.
func (m *SlotFenceGate) FreezeSource(slot int, token uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.validSlot(slot) {
		m.reject()
		return ErrInvalidSlot
	}
	s := &m.slots[slot-1]
	if s.owner == "" {
		m.reject()
		return ErrSlotUnassigned
	}
	if s.phase == PhaseStable {
		m.reject()
		return ErrNoMigration
	}
	if token != s.token {
		m.reject()
		return ErrTokenStale
	}
	switch s.phase {
	case PhaseFrozenPending:
		s.phase = PhaseFrozen
		return nil
	case PhaseFrozen, PhaseClaimed:
		m.reject()
		return ErrAlreadyFrozen
	default:
		m.reject()
		return ErrNoMigration
	}
}

// ClaimTarget records the target-side claim.
func (m *SlotFenceGate) ClaimTarget(slot int, token uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.validSlot(slot) {
		m.reject()
		return ErrInvalidSlot
	}
	s := &m.slots[slot-1]
	if s.owner == "" {
		m.reject()
		return ErrSlotUnassigned
	}
	if s.phase == PhaseStable {
		m.reject()
		return ErrNoMigration
	}
	if token != s.token {
		m.reject()
		return ErrTokenStale
	}
	switch s.phase {
	case PhaseFrozenPending:
		m.reject()
		return ErrNotFrozen
	case PhaseFrozen:
		s.phase = PhaseClaimed
		return nil
	case PhaseClaimed:
		m.reject()
		return ErrAlreadyClaimed
	default:
		m.reject()
		return ErrNoMigration
	}
}

// ConfirmTarget completes the bidirectional handshake.
func (m *SlotFenceGate) ConfirmTarget(slot int, token uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.validSlot(slot) {
		m.reject()
		return ErrInvalidSlot
	}
	s := &m.slots[slot-1]
	if s.owner == "" {
		m.reject()
		return ErrSlotUnassigned
	}
	if s.phase == PhaseStable {
		m.reject()
		return ErrNoMigration
	}
	if token != s.token {
		m.reject()
		return ErrTokenStale
	}
	switch s.phase {
	case PhaseFrozenPending:
		m.reject()
		return ErrNotFrozen
	case PhaseFrozen:
		m.reject()
		return ErrNotClaimed
	case PhaseClaimed:
		// The lock makes the revoke-and-advance block atomic: no grant can
		// slip into the old generation between quota return and owner swap.
		for _, l := range m.leases {
			if l.state == LeaseActive && l.slot == slot {
				l.state = LeaseRevoked
				m.returnQuota(l)
				m.counters.revoked++
			}
		}
		s.owner = s.target
		s.fence = s.token
		s.maxToken = s.token
		s.phase = PhaseStable
		s.source = ""
		s.target = ""
		s.token = 0
		m.counters.migrations++
		return nil
	default:
		m.reject()
		return ErrNoMigration
	}
}

// AbortMigration rolls a non-confirmed migration back to the source.
func (m *SlotFenceGate) AbortMigration(slot int, token uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.validSlot(slot) {
		m.reject()
		return ErrInvalidSlot
	}
	s := &m.slots[slot-1]
	if s.owner == "" {
		m.reject()
		return ErrSlotUnassigned
	}
	if s.phase == PhaseStable {
		m.reject()
		return ErrNoMigration
	}
	if token != s.token {
		m.reject()
		return ErrTokenStale
	}

	s.phase = PhaseStable
	s.source = ""
	s.target = ""
	s.token = 0
	m.counters.aborts++
	return nil
}

// Grant reserves cost from the current owner's quota and returns a lease id.
func (m *SlotFenceGate) Grant(slot int, token uint64, cost int64, ttl uint64, now uint64) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.validSlot(slot) {
		m.reject()
		return 0, ErrInvalidSlot
	}
	s := &m.slots[slot-1]
	if s.owner == "" {
		m.reject()
		return 0, ErrSlotUnassigned
	}
	if token != s.fence {
		m.reject()
		return 0, ErrTokenStale
	}
	if s.phase != PhaseStable {
		m.reject()
		return 0, ErrSlotFrozen
	}
	if cost <= 0 || cost > m.cfg.MaxCost || ttl == 0 || ttl > m.cfg.MaxTTL ||
		ttl > ^uint64(0)-now {
		m.reject()
		return 0, ErrInvalidCost
	}
	o := m.owners[s.owner]
	if o == nil {
		m.reject()
		return 0, ErrOwnerUnknown
	}
	if m.activeLeases >= m.cfg.MaxLeases {
		m.reject()
		return 0, ErrCapacityExceeded
	}
	if cost > o.quota || o.used > o.quota-cost {
		m.reject()
		return 0, ErrQuotaExceeded
	}
	if m.capacityUsed > math.MaxInt64-cost {
		m.reject()
		return 0, ErrCapacityExceeded
	}
	if m.nextID == 0 || m.nextID == ^uint64(0) {
		m.reject()
		return 0, ErrCapacityExceeded
	}

	id := m.nextID
	m.nextID++
	l := &leaseState{
		id:       id,
		slot:     slot,
		owner:    s.owner,
		fence:    s.fence,
		cost:     cost,
		deadline: now + ttl,
		state:    LeaseActive,
	}
	m.leases[id] = l
	o.used += cost
	o.active++
	m.activeLeases++
	m.capacityUsed += cost
	m.counters.grants++
	return id, nil
}

// Renew extends an active lease.
func (m *SlotFenceGate) Renew(id uint64, token uint64, ttl uint64, now uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	l, ok := m.leases[id]
	if !ok {
		m.reject()
		return ErrLeaseUnknown
	}
	switch l.state {
	case LeaseReleased:
		m.reject()
		return ErrLeaseReleased
	case LeaseExpired:
		m.reject()
		return ErrLeaseExpired
	case LeaseRevoked:
		m.reject()
		return ErrLeaseRevoked
	}
	if !m.validSlot(l.slot) {
		m.reject()
		return ErrInvalidSlot
	}
	s := &m.slots[l.slot-1]
	if token != l.fence || token != s.fence {
		m.reject()
		return ErrTokenStale
	}
	if s.phase != PhaseStable {
		m.reject()
		return ErrSlotFrozen
	}
	if ttl == 0 || ttl > m.cfg.MaxTTL || ttl > ^uint64(0)-now {
		m.reject()
		return ErrInvalidCost
	}
	if l.deadline <= now {
		m.expireLease(l)
		m.reject()
		return ErrLeaseExpired
	}
	l.deadline = now + ttl
	m.counters.renewals++
	return nil
}

// Release frees the lease's quota exactly once.
func (m *SlotFenceGate) Release(id uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	l, ok := m.leases[id]
	if !ok {
		m.reject()
		return ErrLeaseUnknown
	}
	switch l.state {
	case LeaseReleased:
		m.reject()
		return ErrLeaseReleased
	case LeaseExpired:
		m.reject()
		return ErrLeaseExpired
	case LeaseRevoked:
		m.reject()
		return ErrLeaseRevoked
	}
	l.state = LeaseReleased
	m.returnQuota(l)
	m.counters.released++
	return nil
}

// Expire releases every active lease whose deadline is at or before now.
func (m *SlotFenceGate) Expire(now uint64) int {
	m.mu.Lock()
	defer m.mu.Unlock()

	n := 0
	for _, l := range m.leases {
		if l.state == LeaseActive && l.deadline <= now {
			m.expireLease(l)
			n++
		}
	}
	return n
}

// Snapshot serializes the whole state deterministically.
func (m *SlotFenceGate) Snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	doc := snapshotDoc{
		Version: snapshotVersion,
		NextID:  m.nextID,
		Owners:  make([]snapshotOwner, 0, len(m.owners)),
		Slots:   make([]snapshotSlot, 0, m.cfg.Slots),
		Leases:  make([]snapshotLease, 0, len(m.leases)),
		Counters: snapshotCounters{
			Assigned:   m.counters.assigned,
			Grants:     m.counters.grants,
			Renewals:   m.counters.renewals,
			Released:   m.counters.released,
			Expired:    m.counters.expired,
			Revoked:    m.counters.revoked,
			Rejections: m.counters.rejections,
			Migrations: m.counters.migrations,
			Aborts:     m.counters.aborts,
		},
	}
	for name, o := range m.owners {
		doc.Owners = append(doc.Owners, snapshotOwner{
			Name:         name,
			Quota:        o.quota,
			Used:         o.used,
			ActiveLeases: o.active,
		})
	}
	for i := range m.slots {
		s := &m.slots[i]
		if s.owner == "" {
			continue
		}
		doc.Slots = append(doc.Slots, snapshotSlot{
			Slot:     i + 1,
			Owner:    s.owner,
			Fence:    s.fence,
			MaxToken: s.maxToken,
			Phase:    s.phase,
			Source:   s.source,
			Target:   s.target,
			Token:    s.token,
			Leases:   activeLeaseCountIn(m, i+1),
		})
	}
	for _, l := range m.leases {
		doc.Leases = append(doc.Leases, snapshotLease{
			ID:       l.id,
			Slot:     l.slot,
			Owner:    l.owner,
			Fence:    l.fence,
			Cost:     l.cost,
			Deadline: l.deadline,
			State:    l.state,
		})
	}
	sort.Slice(doc.Owners, func(i, j int) bool { return doc.Owners[i].Name < doc.Owners[j].Name })
	sort.Slice(doc.Slots, func(i, j int) bool { return doc.Slots[i].Slot < doc.Slots[j].Slot })
	sort.Slice(doc.Leases, func(i, j int) bool { return doc.Leases[i].ID < doc.Leases[j].ID })
	return json.Marshal(doc)
}

// Restore validates a snapshot and swaps state atomically.
func (m *SlotFenceGate) Restore(data []byte) error {
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrInvalidSnapshot
	}
	candidate, err := m.buildCandidate(&doc)
	if err != nil {
		return ErrInvalidSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.validateRestoreLocked(candidate); err != nil {
		return ErrInvalidSnapshot
	}
	m.owners = candidate.owners
	m.slots = candidate.slots
	m.leases = candidate.leases
	m.nextID = candidate.nextID
	m.activeLeases = candidate.activeLeases
	m.capacityUsed = candidate.capacityUsed
	m.counters = candidate.counters
	return nil
}

// Stats returns a copy of the current counters.
func (m *SlotFenceGate) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()

	slots := 0
	for i := range m.slots {
		if m.slots[i].owner != "" {
			slots++
		}
	}
	return Stats{
		Slots:        slots,
		Owners:       len(m.owners),
		ActiveLeases: m.activeLeases,
		CapacityUsed: m.capacityUsed,
		Assigned:     m.counters.assigned,
		Grants:       m.counters.grants,
		Renewals:     m.counters.renewals,
		Released:     m.counters.released,
		Expired:      m.counters.expired,
		Revoked:      m.counters.revoked,
		Rejections:   m.counters.rejections,
		Migrations:   m.counters.migrations,
		Aborts:       m.counters.aborts,
	}
}

// SlotInfo returns a copy of one slot's state.
func (m *SlotFenceGate) SlotInfo(slot int) (SlotInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.validSlot(slot) {
		return SlotInfo{}, ErrInvalidSlot
	}
	s := &m.slots[slot-1]
	if s.owner == "" {
		return SlotInfo{}, ErrSlotUnassigned
	}
	return SlotInfo{
		Slot:     slot,
		Owner:    s.owner,
		Fence:    s.fence,
		MaxToken: s.maxToken,
		Phase:    s.phase,
		Source:   s.source,
		Target:   s.target,
		Token:    s.token,
		Leases:   activeLeaseCountIn(m, slot),
	}, nil
}

// OwnerInfo returns a copy of one owner's state.
func (m *SlotFenceGate) OwnerInfo(name string) (OwnerInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	o, ok := m.owners[name]
	if !ok {
		return OwnerInfo{}, ErrOwnerUnknown
	}
	return OwnerInfo{
		Name:         name,
		Quota:        o.quota,
		Used:         o.used,
		ActiveLeases: o.active,
	}, nil
}

// LeaseInfo returns a copy of one lease's state.
func (m *SlotFenceGate) LeaseInfo(id uint64) (LeaseInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	l, ok := m.leases[id]
	if !ok {
		return LeaseInfo{}, ErrLeaseUnknown
	}
	return LeaseInfo{
		ID:       l.id,
		Slot:     l.slot,
		Owner:    l.owner,
		Fence:    l.fence,
		Cost:     l.cost,
		Deadline: l.deadline,
		State:    l.state,
	}, nil
}

func (m *SlotFenceGate) validSlot(slot int) bool {
	return slot >= 1 && slot <= m.cfg.Slots
}

func (m *SlotFenceGate) reject() {
	m.counters.rejections++
}

func (m *SlotFenceGate) returnQuota(l *leaseState) {
	if o := m.owners[l.owner]; o != nil {
		o.used -= l.cost
		o.active--
	}
	m.activeLeases--
	m.capacityUsed -= l.cost
}

func (m *SlotFenceGate) expireLease(l *leaseState) {
	l.state = LeaseExpired
	m.returnQuota(l)
	m.counters.expired++
}

func activeLeaseCountIn(g *SlotFenceGate, slot int) int {
	n := 0
	for _, l := range g.leases {
		if l.slot == slot && l.state == LeaseActive {
			n++
		}
	}
	return n
}

func (m *SlotFenceGate) buildCandidate(doc *snapshotDoc) (*SlotFenceGate, error) {
	if doc.Version != snapshotVersion || doc.NextID == 0 {
		return nil, ErrInvalidSnapshot
	}

	c := &SlotFenceGate{
		cfg:    m.cfg,
		owners: make(map[string]*ownerState),
		slots:  make([]slotState, m.cfg.Slots),
		leases: make(map[uint64]*leaseState),
		nextID: doc.NextID,
		counters: gateCounters{
			assigned:   doc.Counters.Assigned,
			grants:     doc.Counters.Grants,
			renewals:   doc.Counters.Renewals,
			released:   doc.Counters.Released,
			expired:    doc.Counters.Expired,
			revoked:    doc.Counters.Revoked,
			rejections: doc.Counters.Rejections,
			migrations: doc.Counters.Migrations,
			aborts:     doc.Counters.Aborts,
		},
	}
	if doc.Counters.Assigned != uint64(len(doc.Slots)) {
		return nil, ErrInvalidSnapshot
	}
	if doc.NextID != uint64(len(doc.Leases))+1 {
		return nil, ErrInvalidSnapshot
	}

	declaredUsed := make(map[string]int64, len(doc.Owners))
	declaredActive := make(map[string]int, len(doc.Owners))
	for _, o := range doc.Owners {
		if strings.TrimSpace(o.Name) == "" || o.Quota <= 0 || o.Used < 0 || o.Used > o.Quota ||
			o.ActiveLeases < 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := c.owners[o.Name]; exists {
			return nil, ErrInvalidSnapshot
		}
		c.owners[o.Name] = &ownerState{quota: o.Quota}
		declaredUsed[o.Name] = o.Used
		declaredActive[o.Name] = o.ActiveLeases
	}

	seenSlots := make(map[int]struct{}, len(doc.Slots))
	declaredSlotLeases := make(map[int]int, len(doc.Slots))
	for _, ss := range doc.Slots {
		if !m.validSlot(ss.Slot) {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := seenSlots[ss.Slot]; exists {
			return nil, ErrInvalidSnapshot
		}
		seenSlots[ss.Slot] = struct{}{}
		if ss.Owner == "" || c.owners[ss.Owner] == nil || ss.Fence == 0 || ss.MaxToken < ss.Fence ||
			ss.Leases < 0 {
			return nil, ErrInvalidSnapshot
		}
		declaredSlotLeases[ss.Slot] = ss.Leases
		if ss.Phase < PhaseStable || ss.Phase > PhaseClaimed {
			return nil, ErrInvalidSnapshot
		}
		switch ss.Phase {
		case PhaseStable:
			if ss.Source != "" || ss.Target != "" || ss.Token != 0 {
				return nil, ErrInvalidSnapshot
			}
		case PhaseFrozenPending, PhaseFrozen, PhaseClaimed:
			if ss.Source != ss.Owner || ss.Target == "" || ss.Target == ss.Owner ||
				c.owners[ss.Target] == nil || ss.Token == 0 ||
				ss.Token <= ss.Fence || ss.Token != ss.MaxToken {
				return nil, ErrInvalidSnapshot
			}
		}
		c.slots[ss.Slot-1] = slotState{
			owner:    ss.Owner,
			fence:    ss.Fence,
			maxToken: ss.MaxToken,
			phase:    ss.Phase,
			source:   ss.Source,
			target:   ss.Target,
			token:    ss.Token,
		}
	}

	seenLeases := make(map[uint64]struct{}, len(doc.Leases))
	for _, ls := range doc.Leases {
		if ls.ID == 0 || ls.ID >= doc.NextID {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := seenLeases[ls.ID]; exists {
			return nil, ErrInvalidSnapshot
		}
		seenLeases[ls.ID] = struct{}{}
		if !m.validSlot(ls.Slot) || c.slots[ls.Slot-1].owner == "" ||
			c.owners[ls.Owner] == nil || ls.Fence == 0 ||
			ls.Fence > c.slots[ls.Slot-1].maxToken ||
			ls.Cost <= 0 || ls.Cost > m.cfg.MaxCost ||
			ls.Deadline == 0 ||
			ls.State < LeaseActive || ls.State > LeaseRevoked {
			return nil, ErrInvalidSnapshot
		}
		if ls.State == LeaseActive {
			s := &c.slots[ls.Slot-1]
			if ls.Owner != s.owner || ls.Fence != s.fence {
				return nil, ErrInvalidSnapshot
			}
			o := c.owners[ls.Owner]
			if o.used > math.MaxInt64-ls.Cost {
				return nil, ErrInvalidSnapshot
			}
			o.used += ls.Cost
			o.active++
			if c.activeLeases == m.cfg.MaxLeases ||
				c.capacityUsed > math.MaxInt64-ls.Cost {
				return nil, ErrInvalidSnapshot
			}
			c.activeLeases++
			c.capacityUsed += ls.Cost
		}
		c.leases[ls.ID] = &leaseState{
			id:       ls.ID,
			slot:     ls.Slot,
			owner:    ls.Owner,
			fence:    ls.Fence,
			cost:     ls.Cost,
			deadline: ls.Deadline,
			state:    ls.State,
		}
	}

	for name, o := range c.owners {
		if o.used != declaredUsed[name] || o.active != declaredActive[name] || o.used > o.quota {
			return nil, ErrInvalidSnapshot
		}
	}
	for slot, declared := range declaredSlotLeases {
		if activeLeaseCountIn(c, slot) != declared {
			return nil, ErrInvalidSnapshot
		}
	}
	return c, nil
}

func (m *SlotFenceGate) validateRestoreLocked(candidate *SlotFenceGate) error {
	if candidate.nextID < m.nextID {
		return ErrInvalidSnapshot
	}

	for name, live := range m.owners {
		cand, ok := candidate.owners[name]
		if !ok || cand.quota != live.quota {
			return ErrInvalidSnapshot
		}
	}

	for i := range m.slots {
		live := &m.slots[i]
		if live.owner == "" {
			continue
		}
		cand := &candidate.slots[i]
		if cand.owner == "" {
			return ErrInvalidSnapshot
		}
		if cand.owner == live.owner {
			if cand.fence < live.fence {
				return ErrInvalidSnapshot
			}
		} else if cand.fence <= live.fence {
			return ErrInvalidSnapshot
		}
		if cand.maxToken < live.maxToken {
			return ErrInvalidSnapshot
		}

		// A non-stable candidate whose token is at or below the live
		// watermark can only be the continuation of the same migration. Any
		// other such state is a burned generation being hung back on.
		if cand.phase != PhaseStable && cand.token <= live.maxToken {
			if live.phase == PhaseStable || live.token != cand.token ||
				live.owner != cand.owner || live.fence != cand.fence ||
				cand.phase < live.phase {
				return ErrInvalidSnapshot
			}
		}
	}

	for id, live := range m.leases {
		cand, ok := candidate.leases[id]
		if !ok {
			return ErrInvalidSnapshot
		}
		if cand.slot != live.slot || cand.owner != live.owner ||
			cand.fence != live.fence || cand.cost != live.cost {
			return ErrInvalidSnapshot
		}
		if live.state != LeaseActive {
			if cand.state != live.state || cand.deadline != live.deadline {
				return ErrInvalidSnapshot
			}
		}
	}
	return nil
}
