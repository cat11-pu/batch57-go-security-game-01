package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrBarrierRegression reports a barrier whose sequence is below the
	// watermark already reached for the same tenant and prefix.
	ErrBarrierRegression = errors.New("invalidation barrier regressed below the current watermark")
	// ErrStaleWrite reports a write whose sequence does not exceed the
	// watermark of every prefix that covers the key.
	ErrStaleWrite = errors.New("write sequence does not exceed the prefix watermark")
	// ErrPrefixInvalid reports a blank prefix or a prefix whose separator
	// form cannot be matched by whole segments.
	ErrPrefixInvalid = errors.New("prefix or key form is invalid")
	// ErrSequenceExhausted reports a reserved or unusable sequence number.
	ErrSequenceExhausted = errors.New("sequence number is exhausted")
	// ErrTenantMismatch reports a blank or foreign tenant.
	ErrTenantMismatch = errors.New("tenant does not match")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid guard snapshot")
	// ErrKeyNotFound reports that no live cache entry exists for a key.
	ErrKeyNotFound = errors.New("cache key not found")
	// ErrBarrierNotFound reports an unknown barrier identifier.
	ErrBarrierNotFound = errors.New("invalidation barrier not found")
)

const (
	snapshotVersion = 1

	auditActionPublish = "publish"
	auditActionReplay  = "replay"
)

// Barrier states. A published barrier is effective while it sits at the
// watermark of its tenant and prefix, and becomes surpassed once a barrier
// with a higher sequence takes the watermark.
const (
	BarrierProposed  = "proposed"
	BarrierEffective = "effective"
	BarrierSurpassed = "surpassed"
)

// Barrier is one prefix invalidation watermark published for a tenant.
type Barrier struct {
	BarrierID string
	Tenant    string
	Prefix    string
	Seq       uint64
	State     string
}

// CacheEntry is one committed cache value together with the sequence it was
// written at and whether a barrier has already invalidated it.
type CacheEntry struct {
	Tenant  string
	Key     string
	Seq     uint64
	Payload string
	Stale   bool
}

// AuditEvent records one barrier publication or one barrier replay.
type AuditEvent struct {
	Action    string
	Tenant    string
	Prefix    string
	BarrierID string
	Seq       uint64
}

// BarrierStats summarizes the tenants, prefixes, entries and barriers held by
// one guard.
type BarrierStats struct {
	Tenants  int
	Prefixes int
	Entries  int
	Valid    int
	Stale    int
	Barriers int
	Events   int
}

type prefixWatermark struct {
	Prefix    string
	Seq       uint64
	BarrierID string
}

type tenantCache struct {
	entries  map[string]*CacheEntry
	prefixes map[string]*prefixWatermark
}

type barrierRecord struct {
	barrier  Barrier
	replayed bool
}

type snapshotState struct {
	Version       int               `json:"version"`
	NextBarrierID uint64            `json:"nextBarrierID"`
	Prefixes      []snapshotPrefix  `json:"prefixes"`
	Barriers      []snapshotBarrier `json:"barriers"`
	Entries       []snapshotEntry   `json:"entries"`
	Audits        []snapshotAudit   `json:"audits"`
}

type snapshotPrefix struct {
	Tenant    string `json:"tenant"`
	Prefix    string `json:"prefix"`
	Seq       uint64 `json:"seq"`
	BarrierID string `json:"barrierID"`
}

type snapshotBarrier struct {
	BarrierID string `json:"barrierID"`
	Tenant    string `json:"tenant"`
	Prefix    string `json:"prefix"`
	Seq       uint64 `json:"seq"`
	State     string `json:"state"`
	Replayed  bool   `json:"replayed"`
}

type snapshotEntry struct {
	Tenant  string `json:"tenant"`
	Key     string `json:"key"`
	Seq     uint64 `json:"seq"`
	Payload string `json:"payload"`
	Stale   bool   `json:"stale"`
}

type snapshotAudit struct {
	Action    string `json:"action"`
	Tenant    string `json:"tenant"`
	Prefix    string `json:"prefix"`
	BarrierID string `json:"barrierID"`
	Seq       uint64 `json:"seq"`
}

type prefixKey struct {
	tenant string
	prefix string
}

// CacheBarrierOrderGuard keeps a monotonic invalidation watermark per tenant
// and key prefix and decides entry visibility from tenant, prefix and write
// sequence.
type CacheBarrierOrderGuard struct {
	mu sync.RWMutex

	tenants  map[string]*tenantCache
	barriers map[string]*barrierRecord
	audits   map[string][]AuditEvent

	nextBarrierID uint64
}

// NewCacheBarrierOrderGuard creates an empty guard.
func NewCacheBarrierOrderGuard() *CacheBarrierOrderGuard {
	return &CacheBarrierOrderGuard{
		tenants:       make(map[string]*tenantCache),
		barriers:      make(map[string]*barrierRecord),
		audits:        make(map[string][]AuditEvent),
		nextBarrierID: 1,
	}
}

// Write stores payload for a key at the given write sequence. A write whose
// sequence does not exceed the watermark of any prefix covering the key is
// refused with ErrStaleWrite.
func (g *CacheBarrierOrderGuard) Write(tenant, key string, seq uint64, payload string) error {
	if err := validateTenant(tenant); err != nil {
		return err
	}
	if err := validatePath(key); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.initializeLocked()

	tc := g.tenants[tenant]
	if tc != nil {
		for _, watermark := range tc.prefixes {
			if prefixMatches(key, watermark.Prefix) && seq <= watermark.Seq {
				return ErrStaleWrite
			}
		}
	}

	if tc == nil {
		tc = &tenantCache{
			entries:  make(map[string]*CacheEntry),
			prefixes: make(map[string]*prefixWatermark),
		}
		g.tenants[tenant] = tc
	}
	tc.entries[key] = &CacheEntry{
		Tenant:  tenant,
		Key:     key,
		Seq:     seq,
		Payload: payload,
	}
	return nil
}

// Get returns the payload of one live entry. A missing or invalidated entry
// reports ErrKeyNotFound.
func (g *CacheBarrierOrderGuard) Get(tenant, key string) (string, error) {
	if err := validateTenant(tenant); err != nil {
		return "", err
	}
	if err := validatePath(key); err != nil {
		return "", err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	tc := g.tenants[tenant]
	if tc == nil {
		return "", ErrKeyNotFound
	}
	entry := tc.entries[key]
	if entry == nil || entry.Tenant != tenant || entry.Stale ||
		entryInvalidatedByWatermark(tc, entry.Key, entry.Seq) {
		return "", ErrKeyNotFound
	}
	return entry.Payload, nil
}

// InvalidatePrefix publishes a barrier at seq for the tenant and prefix and
// invalidates every matching entry written at or below that sequence.
func (g *CacheBarrierOrderGuard) InvalidatePrefix(tenant, prefix string, seq uint64) (Barrier, error) {
	if err := validateTenant(tenant); err != nil {
		return Barrier{}, err
	}
	if err := validatePath(prefix); err != nil {
		return Barrier{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.initializeLocked()

	tc := g.tenants[tenant]
	if tc == nil {
		tc = &tenantCache{
			entries:  make(map[string]*CacheEntry),
			prefixes: make(map[string]*prefixWatermark),
		}
		g.tenants[tenant] = tc
	}

	current := tc.prefixes[prefix]
	if current != nil {
		if seq < current.Seq {
			return Barrier{}, ErrBarrierRegression
		}
		if seq == current.Seq {
			record := g.barriers[current.BarrierID]
			if record == nil {
				return Barrier{}, ErrInvalidSnapshot
			}
			return record.barrier, nil
		}

		if previous := g.barriers[current.BarrierID]; previous != nil {
			previous.barrier.State = BarrierSurpassed
		}
	}

	barrier := Barrier{
		BarrierID: g.allocateBarrierIDLocked(),
		Tenant:    tenant,
		Prefix:    prefix,
		Seq:       seq,
		State:     BarrierEffective,
	}
	g.barriers[barrier.BarrierID] = &barrierRecord{barrier: barrier}
	tc.prefixes[prefix] = &prefixWatermark{
		Prefix:    prefix,
		Seq:       seq,
		BarrierID: barrier.BarrierID,
	}

	for key, entry := range tc.entries {
		if entry.Tenant == tenant && prefixMatches(key, prefix) && entry.Seq <= seq {
			entry.Stale = true
		}
	}
	g.audits[tenant] = append(g.audits[tenant], AuditEvent{
		Action:    auditActionPublish,
		Tenant:    tenant,
		Prefix:    prefix,
		BarrierID: barrier.BarrierID,
		Seq:       seq,
	})
	return barrier, nil
}

// Barrier reports the current barrier of a tenant and prefix.
func (g *CacheBarrierOrderGuard) Barrier(tenant, prefix string) (Barrier, error) {
	if err := validateTenant(tenant); err != nil {
		return Barrier{}, err
	}
	if err := validatePath(prefix); err != nil {
		return Barrier{}, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	tc := g.tenants[tenant]
	if tc == nil {
		return Barrier{}, ErrBarrierNotFound
	}
	current := tc.prefixes[prefix]
	if current == nil {
		return Barrier{}, ErrBarrierNotFound
	}
	record := g.barriers[current.BarrierID]
	if record == nil {
		return Barrier{}, ErrBarrierNotFound
	}
	return record.barrier, nil
}

// ReplayBarrier re-applies an existing barrier by identifier without raising
// the watermark or touching entries written after it.
func (g *CacheBarrierOrderGuard) ReplayBarrier(barrierID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initializeLocked()

	record := g.barriers[barrierID]
	if record == nil {
		return ErrBarrierNotFound
	}

	tc := g.tenants[record.barrier.Tenant]
	if tc != nil {
		for key, entry := range tc.entries {
			if entry.Tenant == record.barrier.Tenant &&
				prefixMatches(key, record.barrier.Prefix) &&
				entry.Seq <= record.barrier.Seq {
				entry.Stale = true
			}
		}
	}

	if !record.replayed {
		record.replayed = true
		g.audits[record.barrier.Tenant] = append(g.audits[record.barrier.Tenant], AuditEvent{
			Action:    auditActionReplay,
			Tenant:    record.barrier.Tenant,
			Prefix:    record.barrier.Prefix,
			BarrierID: record.barrier.BarrierID,
			Seq:       record.barrier.Seq,
		})
	}
	return nil
}

// ListStale lists the invalidated keys under a prefix in stable order without
// changing entries or watermarks.
func (g *CacheBarrierOrderGuard) ListStale(tenant, prefix string) ([]string, error) {
	if err := validateTenant(tenant); err != nil {
		return nil, err
	}
	if err := validatePath(prefix); err != nil {
		return nil, err
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	stale := make([]string, 0)
	tc := g.tenants[tenant]
	if tc == nil {
		return stale, nil
	}
	for key, entry := range tc.entries {
		if !prefixMatches(key, prefix) {
			continue
		}
		if entry.Tenant == tenant &&
			(entry.Stale || entryInvalidatedByWatermark(tc, entry.Key, entry.Seq)) {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	return stale, nil
}

// AuditEvents returns the audit trail of one tenant in append order.
func (g *CacheBarrierOrderGuard) AuditEvents(tenant string) []AuditEvent {
	g.mu.RLock()
	defer g.mu.RUnlock()

	events := make([]AuditEvent, len(g.audits[tenant]))
	copy(events, g.audits[tenant])
	return events
}

// Stats summarizes the guard without changing its state.
func (g *CacheBarrierOrderGuard) Stats() BarrierStats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	stats := BarrierStats{
		Tenants:  len(g.tenants),
		Barriers: len(g.barriers),
	}
	for _, tc := range g.tenants {
		stats.Prefixes += len(tc.prefixes)
		for _, entry := range tc.entries {
			stats.Entries++
			if entry.Stale || entryInvalidatedByWatermark(tc, entry.Key, entry.Seq) {
				stats.Stale++
			} else {
				stats.Valid++
			}
		}
	}
	for _, events := range g.audits {
		stats.Events += len(events)
	}
	return stats
}

// Snapshot serializes watermarks, barriers, entries and the audit trail.
func (g *CacheBarrierOrderGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()

	snapshot := snapshotState{
		Version:       snapshotVersion,
		NextBarrierID: g.nextBarrierID,
		Prefixes:      make([]snapshotPrefix, 0),
		Barriers:      make([]snapshotBarrier, 0, len(g.barriers)),
		Entries:       make([]snapshotEntry, 0),
		Audits:        make([]snapshotAudit, 0),
	}

	for tenant, tc := range g.tenants {
		for prefix, watermark := range tc.prefixes {
			snapshot.Prefixes = append(snapshot.Prefixes, snapshotPrefix{
				Tenant:    tenant,
				Prefix:    prefix,
				Seq:       watermark.Seq,
				BarrierID: watermark.BarrierID,
			})
		}
		for key, entry := range tc.entries {
			snapshot.Entries = append(snapshot.Entries, snapshotEntry{
				Tenant:  tenant,
				Key:     key,
				Seq:     entry.Seq,
				Payload: entry.Payload,
				Stale:   entry.Stale,
			})
		}
	}
	for _, record := range g.barriers {
		snapshot.Barriers = append(snapshot.Barriers, snapshotBarrier{
			BarrierID: record.barrier.BarrierID,
			Tenant:    record.barrier.Tenant,
			Prefix:    record.barrier.Prefix,
			Seq:       record.barrier.Seq,
			State:     record.barrier.State,
			Replayed:  record.replayed,
		})
	}

	auditTenants := make([]string, 0, len(g.audits))
	for tenant := range g.audits {
		auditTenants = append(auditTenants, tenant)
	}
	sort.Strings(auditTenants)
	for _, tenant := range auditTenants {
		for _, event := range g.audits[tenant] {
			snapshot.Audits = append(snapshot.Audits, snapshotAudit{
				Action:    event.Action,
				Tenant:    event.Tenant,
				Prefix:    event.Prefix,
				BarrierID: event.BarrierID,
				Seq:       event.Seq,
			})
		}
	}
	g.mu.RUnlock()

	sort.Slice(snapshot.Prefixes, func(i, j int) bool {
		if snapshot.Prefixes[i].Tenant != snapshot.Prefixes[j].Tenant {
			return snapshot.Prefixes[i].Tenant < snapshot.Prefixes[j].Tenant
		}
		return snapshot.Prefixes[i].Prefix < snapshot.Prefixes[j].Prefix
	})
	sort.Slice(snapshot.Barriers, func(i, j int) bool {
		return snapshot.Barriers[i].BarrierID < snapshot.Barriers[j].BarrierID
	})
	sort.Slice(snapshot.Entries, func(i, j int) bool {
		if snapshot.Entries[i].Tenant != snapshot.Entries[j].Tenant {
			return snapshot.Entries[i].Tenant < snapshot.Entries[j].Tenant
		}
		return snapshot.Entries[i].Key < snapshot.Entries[j].Key
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the guard state with the snapshot content. Malformed data
// is rejected with ErrInvalidSnapshot and leaves the current state untouched.
func (g *CacheBarrierOrderGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}
	var snapshot snapshotState
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}

	barriers := make(map[string]*barrierRecord, len(snapshot.Barriers))
	for _, saved := range snapshot.Barriers {
		if strings.TrimSpace(saved.BarrierID) == "" {
			return ErrInvalidSnapshot
		}
		if err := validateTenant(saved.Tenant); err != nil {
			return ErrInvalidSnapshot
		}
		if err := validatePath(saved.Prefix); err != nil {
			return ErrInvalidSnapshot
		}
		if !validBarrierState(saved.State) {
			return ErrInvalidSnapshot
		}
		if _, exists := barriers[saved.BarrierID]; exists {
			return ErrInvalidSnapshot
		}
		record := &barrierRecord{
			barrier: Barrier{
				BarrierID: saved.BarrierID,
				Tenant:    saved.Tenant,
				Prefix:    saved.Prefix,
				Seq:       saved.Seq,
				State:     saved.State,
			},
			replayed: saved.Replayed,
		}
		barriers[saved.BarrierID] = record
	}

	prefixStates := make(map[prefixKey]*prefixWatermark, len(snapshot.Prefixes))
	for _, saved := range snapshot.Prefixes {
		if err := validateTenant(saved.Tenant); err != nil {
			return ErrInvalidSnapshot
		}
		if err := validatePath(saved.Prefix); err != nil {
			return ErrInvalidSnapshot
		}
		if strings.TrimSpace(saved.BarrierID) == "" {
			return ErrInvalidSnapshot
		}
		key := prefixKey{tenant: saved.Tenant, prefix: saved.Prefix}
		if _, exists := prefixStates[key]; exists {
			return ErrInvalidSnapshot
		}
		record := barriers[saved.BarrierID]
		if record == nil ||
			record.barrier.Tenant != saved.Tenant ||
			record.barrier.Prefix != saved.Prefix ||
			record.barrier.Seq != saved.Seq ||
			record.barrier.State != BarrierEffective {
			return ErrInvalidSnapshot
		}
		prefixStates[key] = &prefixWatermark{
			Prefix:    saved.Prefix,
			Seq:       saved.Seq,
			BarrierID: saved.BarrierID,
		}
	}

	barrierSeqs := make(map[prefixKey]uint64, len(snapshot.Barriers))
	for _, saved := range snapshot.Barriers {
		key := prefixKey{tenant: saved.Tenant, prefix: saved.Prefix}
		current := prefixStates[key]
		if current == nil {
			return ErrInvalidSnapshot
		}
		if saved.Seq > current.Seq {
			return ErrInvalidSnapshot
		}
		if previous, exists := barrierSeqs[key]; exists && previous == saved.Seq {
			return ErrInvalidSnapshot
		}
		barrierSeqs[key] = saved.Seq

		if saved.BarrierID == current.BarrierID {
			if saved.State != BarrierEffective {
				return ErrInvalidSnapshot
			}
		} else if saved.State != BarrierSurpassed {
			return ErrInvalidSnapshot
		}
	}

	tenants := make(map[string]*tenantCache)
	tenantFor := func(tenant string) *tenantCache {
		tc := tenants[tenant]
		if tc == nil {
			tc = &tenantCache{
				entries:  make(map[string]*CacheEntry),
				prefixes: make(map[string]*prefixWatermark),
			}
			tenants[tenant] = tc
		}
		return tc
	}
	for key, watermark := range prefixStates {
		tenantFor(key.tenant).prefixes[key.prefix] = watermark
	}

	for _, saved := range snapshot.Entries {
		if err := validateTenant(saved.Tenant); err != nil {
			return ErrInvalidSnapshot
		}
		if err := validatePath(saved.Key); err != nil {
			return ErrInvalidSnapshot
		}
		tc := tenantFor(saved.Tenant)
		if _, exists := tc.entries[saved.Key]; exists {
			return ErrInvalidSnapshot
		}
		expectedStale := entryInvalidatedByWatermark(tc, saved.Key, saved.Seq)
		if saved.Stale != expectedStale {
			return ErrInvalidSnapshot
		}
		tc.entries[saved.Key] = &CacheEntry{
			Tenant:  saved.Tenant,
			Key:     saved.Key,
			Seq:     saved.Seq,
			Payload: saved.Payload,
			Stale:   saved.Stale,
		}
	}

	audits := make(map[string][]AuditEvent)
	publishCounts := make(map[string]int)
	replayCounts := make(map[string]int)
	for _, saved := range snapshot.Audits {
		if err := validateTenant(saved.Tenant); err != nil {
			return ErrInvalidSnapshot
		}
		record := barriers[saved.BarrierID]
		if record == nil ||
			record.barrier.Tenant != saved.Tenant ||
			record.barrier.Prefix != saved.Prefix ||
			record.barrier.Seq != saved.Seq {
			return ErrInvalidSnapshot
		}
		switch saved.Action {
		case auditActionPublish:
			publishCounts[saved.BarrierID]++
			if publishCounts[saved.BarrierID] != 1 {
				return ErrInvalidSnapshot
			}
		case auditActionReplay:
			replayCounts[saved.BarrierID]++
			if replayCounts[saved.BarrierID] != 1 {
				return ErrInvalidSnapshot
			}
		default:
			return ErrInvalidSnapshot
		}
		audits[saved.Tenant] = append(audits[saved.Tenant], AuditEvent{
			Action:    saved.Action,
			Tenant:    saved.Tenant,
			Prefix:    saved.Prefix,
			BarrierID: saved.BarrierID,
			Seq:       saved.Seq,
		})
	}
	for barrierID, record := range barriers {
		if publishCounts[barrierID] != 1 {
			return ErrInvalidSnapshot
		}
		if record.replayed != (replayCounts[barrierID] == 1) {
			return ErrInvalidSnapshot
		}
	}

	nextBarrierID := snapshot.NextBarrierID
	if nextBarrierID == 0 {
		nextBarrierID = 1
	}

	g.mu.Lock()
	g.tenants = tenants
	g.barriers = barriers
	g.audits = audits
	g.nextBarrierID = nextBarrierID
	g.mu.Unlock()
	return nil
}

func (g *CacheBarrierOrderGuard) initializeLocked() {
	if g.tenants == nil {
		g.tenants = make(map[string]*tenantCache)
	}
	if g.barriers == nil {
		g.barriers = make(map[string]*barrierRecord)
	}
	if g.audits == nil {
		g.audits = make(map[string][]AuditEvent)
	}
	if g.nextBarrierID == 0 {
		g.nextBarrierID = 1
	}
}

func (g *CacheBarrierOrderGuard) allocateBarrierIDLocked() string {
	for {
		if g.nextBarrierID == 0 {
			g.nextBarrierID = 1
		}
		barrierID := fmt.Sprintf("barrier-%d", g.nextBarrierID)
		g.nextBarrierID++
		if _, exists := g.barriers[barrierID]; !exists {
			return barrierID
		}
	}
}

func validateTenant(tenant string) error {
	if strings.TrimSpace(tenant) == "" {
		return ErrTenantMismatch
	}
	return nil
}

func validatePath(value string) error {
	if strings.TrimSpace(value) == "" {
		return ErrPrefixInvalid
	}
	for _, segment := range strings.Split(value, "/") {
		if strings.TrimSpace(segment) == "" {
			return ErrPrefixInvalid
		}
	}
	return nil
}

func validBarrierState(state string) bool {
	switch state {
	case BarrierProposed, BarrierEffective, BarrierSurpassed:
		return true
	default:
		return false
	}
}

func prefixMatches(key, prefix string) bool {
	if key == prefix {
		return true
	}
	return len(key) > len(prefix) && strings.HasPrefix(key, prefix+"/")
}

func entryInvalidatedByWatermark(tc *tenantCache, key string, seq uint64) bool {
	if tc == nil {
		return false
	}
	for _, watermark := range tc.prefixes {
		if prefixMatches(key, watermark.Prefix) && seq <= watermark.Seq {
			return true
		}
	}
	return false
}
