// Package task models the entry cache of a multi-tenant service in which
// suspending a tenant installs a read/write barrier for that tenant,
// quarantines its private entries and withdraws the shared entries it
// publishes to other tenants.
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
	// ErrTenantSuspended reports a read or a write aimed at a tenant that is
	// currently suspended; it is returned regardless of whether the key
	// exists, so no value leaks through a rejected call.
	ErrTenantSuspended = errors.New("tenant is suspended")
	// ErrAlreadySuspended reports a suspension request for a tenant that
	// already carries a suspension mark.
	ErrAlreadySuspended = errors.New("tenant is already suspended")
	// ErrResumeConflict reports a resume request that cannot produce a second
	// terminal state for the tenant.
	ErrResumeConflict = errors.New("resume conflicts with the tenant state")
	// ErrSharedSourceInvalid reports a shared entry whose source set is
	// malformed or names an unknown tenant, and a withdrawal naming an
	// unknown source.
	ErrSharedSourceInvalid = errors.New("shared source is invalid")
	// ErrEpochStale reports a write that still carries the mark of a retired
	// tenant generation; nothing is stored for such a write.
	ErrEpochStale = errors.New("write carries a stale tenant epoch")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid guard snapshot")
	// ErrTenantNotFound reports an unknown tenant.
	ErrTenantNotFound = errors.New("tenant not found")
	// ErrKeyNotFound reports a key with no readable entry in the tenant's
	// current generation.
	ErrKeyNotFound = errors.New("key not found")
)

// Tenant states reported by Status.
const (
	TenantStateActive    = "active"
	TenantStateSuspended = "suspended"
)

// Entry states. A private entry is active, then quarantined by a suspension and
// finally retired by a resume; a shared entry is active and then withdrawn once
// one of its sources is suspended or its source calls WithdrawShared.
const (
	EntryStateActive      = "active"
	EntryStateQuarantined = "quarantined"
	EntryStateWithdrawn   = "withdrawn"
)

// Audit actions appended by the guard, plus the rejection action used when a
// request is refused.
const (
	AuditActionSuspend  = "suspend"
	AuditActionResume   = "resume"
	AuditActionWithdraw = "withdraw"
	AuditActionReject   = "reject"
)

// SharedKeyPrefix marks keys that describe a shared entry rather than a private
// entry. A shared key is written as "shared:<source>+<source>...:<key>": every
// listed source must be a known tenant, the writing tenant must be one of the
// sources, and any tenant can read the entry by passing the same key to Get.
const SharedKeyPrefix = "shared:"

// SharedSourceSeparator joins the source tenants inside a shared key.
const SharedSourceSeparator = "+"

// TenantCacheEpoch is the generation counter of one tenant. A tenant starts at
// generation one; Resume advances it and entries stamped with an older
// generation are no longer visible.
type TenantCacheEpoch struct {
	Tenant string
	Epoch  uint64
}

// CacheEntry is one private or shared entry held by the guard.
type CacheEntry struct {
	Key     string
	Owner   string
	Value   string
	Epoch   uint64
	State   string
	Shared  bool
	Sources []string
}

// SuspensionMark is the record left by a successful suspension: the tenant, the
// generation that was suspended and the audit sequence number of the mark.
type SuspensionMark struct {
	Tenant string
	Epoch  uint64
	Seq    uint64
}

// TenantStatus reports one tenant. Private counts every private entry the
// tenant owns (active and quarantined), Quarantined counts the isolated ones
// and Readable counts the entries the tenant can read right now.
type TenantStatus struct {
	Tenant      string
	State       string
	Epoch       uint64
	Private     int
	Quarantined int
	Readable    int
}

// AuditEvent is one audit record. Rejections are recorded with the reject
// action; successful suspensions, resumes and withdrawals use their own action
// and a non-empty Result.
type AuditEvent struct {
	Seq    uint64
	Action string
	Tenant string
	Epoch  uint64
	Result string
}

// Stats summarizes the tenants and entries held by the guard.
type Stats struct {
	Tenants     int
	Active      int
	Suspended   int
	Entries     int
	Readable    int
	Quarantined int
	Withdrawn   int
	Shared      int
}

// TenantCacheSuspensionGuard owns tenant generations, private entries, shared
// entries, suspension marks and the audit trail.
// Every public operation is serialized by mu, so a suspension transition, a
// resume promotion, a read, a write and a snapshot restore always observe a
// fully applied state; there is no observable window in which a tenant is
// both suspended and resumed.
type TenantCacheSuspensionGuard struct {
	mu      sync.RWMutex
	tenants map[string]*tenantState
	shared  map[string]*CacheEntry
	audit   []AuditEvent
	seq     uint64
}

// tenantState is the per-tenant slice of the guard: the current generation,
// the mark of the active suspension (nil while the tenant is active), the
// private entries of the live and quarantined generations and the keys that
// were retired together with an old generation.
type tenantState struct {
	name      string
	epoch     uint64
	suspended bool
	mark      *SuspensionMark
	private   map[string]*CacheEntry
	stale     map[string]uint64
}

const snapshotVersion = "tenant-cache-suspension-guard/v1"

// snapshotEnvelope is the versioned JSON payload produced by Snapshot.
type snapshotEnvelope struct {
	Version  string           `json:"version"`
	AuditSeq uint64           `json:"audit_seq"`
	Events   []AuditEvent     `json:"events"`
	Tenants  []tenantSnapshot `json:"tenants"`
	Entries  []*CacheEntry    `json:"entries"`
}

// tenantSnapshot is the serializable form of one tenantState.
type tenantSnapshot struct {
	Name      string            `json:"name"`
	Epoch     uint64            `json:"epoch"`
	Suspended bool              `json:"suspended"`
	Mark      *SuspensionMark   `json:"mark,omitempty"`
	Stale     map[string]uint64 `json:"stale,omitempty"`
}

// NewTenantCacheSuspensionGuard creates an empty guard.
func NewTenantCacheSuspensionGuard() *TenantCacheSuspensionGuard {
	return &TenantCacheSuspensionGuard{
		tenants: make(map[string]*tenantState),
		shared:  make(map[string]*CacheEntry),
	}
}

func newTenantState(name string, epoch uint64) *tenantState {
	return &tenantState{
		name:    name,
		epoch:   epoch,
		private: make(map[string]*CacheEntry),
		stale:   make(map[string]uint64),
	}
}

// nextSeqLocked hands out the next audit sequence number; the caller must
// hold mu with write access.
func (g *TenantCacheSuspensionGuard) nextSeqLocked() uint64 {
	g.seq++
	return g.seq
}

func (g *TenantCacheSuspensionGuard) appendEventLocked(event AuditEvent) {
	g.audit = append(g.audit, event)
}

// recordLocked appends an audit event with a fresh sequence number.
func (g *TenantCacheSuspensionGuard) recordLocked(action, tenant string, epoch uint64, result string) {
	g.appendEventLocked(AuditEvent{
		Seq:    g.nextSeqLocked(),
		Action: action,
		Tenant: tenant,
		Epoch:  epoch,
		Result: result,
	})
}

func containsSource(sources []string, tenant string) bool {
	for _, source := range sources {
		if source == tenant {
			return true
		}
	}
	return false
}

// parseSharedKey splits a shared key of the form
// "shared:<source>+<source>...:<entry-key>" into its source set and the entry
// key. The first colon separates the source list from the entry key.
func parseSharedKey(key string) ([]string, string, bool) {
	if !strings.HasPrefix(key, SharedKeyPrefix) {
		return nil, "", false
	}
	rest := key[len(SharedKeyPrefix):]
	colon := strings.IndexByte(rest, ':')
	if colon <= 0 || colon == len(rest)-1 {
		return nil, "", false
	}
	sourcePart := rest[:colon]
	entryKey := rest[colon+1:]
	if sourcePart == "" || entryKey == "" {
		return nil, "", false
	}
	sources := strings.Split(sourcePart, SharedSourceSeparator)
	for _, source := range sources {
		if source == "" {
			return nil, "", false
		}
	}
	return sources, entryKey, true
}

func cloneEntry(entry *CacheEntry) *CacheEntry {
	if entry == nil {
		return nil
	}
	clone := *entry
	if entry.Sources != nil {
		clone.Sources = append([]string(nil), entry.Sources...)
	}
	return &clone
}

// validateSnapshot checks a decoded snapshot before any live state is touched.
func validateSnapshot(snap *snapshotEnvelope) error {
	if snap.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	knownTenants := make(map[string]bool, len(snap.Tenants))
	for _, tenant := range snap.Tenants {
		if tenant.Name == "" || knownTenants[tenant.Name] {
			return ErrInvalidSnapshot
		}
		knownTenants[tenant.Name] = true
		if tenant.Epoch == 0 {
			return ErrInvalidSnapshot
		}
		if tenant.Suspended {
			if tenant.Mark == nil || tenant.Mark.Tenant != tenant.Name || tenant.Mark.Epoch == 0 || tenant.Mark.Seq == 0 {
				return ErrInvalidSnapshot
			}
		}
		for key, epoch := range tenant.Stale {
			if key == "" || epoch == 0 {
				return ErrInvalidSnapshot
			}
		}
	}
	seenEntries := make(map[string]bool)
	for _, entry := range snap.Entries {
		if entry == nil || entry.Key == "" {
			return ErrInvalidSnapshot
		}
		switch entry.State {
		case EntryStateActive, EntryStateQuarantined, EntryStateWithdrawn:
		default:
			return ErrInvalidSnapshot
		}
		if entry.Shared {
			if len(entry.Sources) == 0 {
				return ErrInvalidSnapshot
			}
			for _, source := range entry.Sources {
				if source == "" {
					return ErrInvalidSnapshot
				}
			}
			identity := "shared:" + entry.Key
			if seenEntries[identity] {
				return ErrInvalidSnapshot
			}
			seenEntries[identity] = true
			continue
		}
		if entry.Owner == "" || !knownTenants[entry.Owner] {
			return ErrInvalidSnapshot
		}
		identity := "private:" + entry.Owner + "\x00" + entry.Key
		if seenEntries[identity] {
			return ErrInvalidSnapshot
		}
		seenEntries[identity] = true
	}
	for _, event := range snap.Events {
		if event.Seq == 0 || event.Action == "" || event.Result == "" {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

// Suspend installs the barrier for a tenant in one atomic step: the tenant is
// marked suspended, its private entries are quarantined and every shared entry
// that lists the tenant as a source is withdrawn.
func (g *TenantCacheSuspensionGuard) Suspend(tenant string) (SuspensionMark, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.tenants[tenant]
	if state == nil {
		g.recordLocked(AuditActionReject, tenant, 0, ErrTenantNotFound.Error())
		return SuspensionMark{}, ErrTenantNotFound
	}
	if state.suspended {
		g.recordLocked(AuditActionReject, tenant, state.epoch, ErrAlreadySuspended.Error())
		return SuspensionMark{}, ErrAlreadySuspended
	}

	seq := g.nextSeqLocked()
	mark := SuspensionMark{Tenant: tenant, Epoch: state.epoch, Seq: seq}
	state.suspended = true
	state.mark = &mark

	quarantined := 0
	for _, entry := range state.private {
		if entry.State != EntryStateQuarantined {
			entry.State = EntryStateQuarantined
			quarantined++
		}
	}

	withdrawn := 0
	for _, entry := range g.shared {
		if entry.State == EntryStateActive && containsSource(entry.Sources, tenant) {
			entry.State = EntryStateWithdrawn
			withdrawn++
		}
	}

	g.appendEventLocked(AuditEvent{
		Seq:    seq,
		Action: AuditActionSuspend,
		Tenant: tenant,
		Epoch:  state.epoch,
		Result: fmt.Sprintf("suspended epoch %d; quarantined %d private entries; withdrew %d shared entries", state.epoch, quarantined, withdrawn),
	})
	return mark, nil
}

// Resume returns a suspended tenant to service under a new generation and
// returns that generation. Entries quarantined by the suspension are retired
// with it, so their keys stay invisible afterwards.
func (g *TenantCacheSuspensionGuard) Resume(tenant string) (uint64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := g.tenants[tenant]
	if state == nil {
		g.recordLocked(AuditActionReject, tenant, 0, ErrTenantNotFound.Error())
		return 0, ErrTenantNotFound
	}
	if !state.suspended {
		g.recordLocked(AuditActionReject, tenant, state.epoch, ErrResumeConflict.Error())
		return 0, ErrResumeConflict
	}

	// Promote the generation and retire every entry still held by the old
	// generation. Each retired key is recorded as stale so a later write to
	// the same key is rejected with ErrEpochStale and the old generation can
	// never come back to life.
	newEpoch := state.epoch + 1
	retired := len(state.private)
	for key, entry := range state.private {
		state.stale[key] = entry.Epoch
		delete(state.private, key)
	}
	state.private = make(map[string]*CacheEntry)
	state.suspended = false
	state.mark = nil
	state.epoch = newEpoch

	g.recordLocked(AuditActionResume, tenant, newEpoch,
		fmt.Sprintf("resumed at epoch %d; retired %d old-generation entries", newEpoch, retired))
	return newEpoch, nil
}

// Get reads a private entry of the tenant, or a shared entry when the key
// carries the shared prefix. A suspended tenant cannot read anything.
func (g *TenantCacheSuspensionGuard) Get(tenant, key string) (string, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if strings.HasPrefix(key, SharedKeyPrefix) {
		if reader := g.tenants[tenant]; reader != nil && reader.suspended {
			return "", ErrTenantSuspended
		}
		entry := g.shared[key]
		if entry == nil || entry.State != EntryStateActive {
			return "", ErrKeyNotFound
		}
		// Validate every source at read time: one suspended or unknown source
		// withdraws the whole entry for every reader, even when the other
		// sources remain healthy.
		for _, source := range entry.Sources {
			sourceState := g.tenants[source]
			if sourceState == nil || sourceState.suspended {
				return "", ErrKeyNotFound
			}
		}
		return entry.Value, nil
	}

	state := g.tenants[tenant]
	if state == nil {
		return "", ErrTenantNotFound
	}
	if state.suspended {
		return "", ErrTenantSuspended
	}
	entry := state.private[key]
	if entry == nil || entry.State != EntryStateActive || entry.Epoch != state.epoch {
		return "", ErrKeyNotFound
	}
	return entry.Value, nil
}

// Write stores a private entry of the tenant, or publishes a shared entry when
// the key carries the shared prefix. A suspended tenant cannot write; a key
// whose old entry was quarantined by an earlier suspension is refused as stale.
func (g *TenantCacheSuspensionGuard) Write(tenant, key, value string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	// The suspension barrier is absolute and precedes any key handling: a
	// suspended tenant's write is refused without touching entry content,
	// whatever the key looks like.
	if barrier := g.tenants[tenant]; barrier != nil && barrier.suspended {
		return ErrTenantSuspended
	}

	if strings.HasPrefix(key, SharedKeyPrefix) {
		sources, _, ok := parseSharedKey(key)
		if !ok {
			return ErrSharedSourceInvalid
		}
		for _, source := range sources {
			if g.tenants[source] == nil {
				return ErrSharedSourceInvalid
			}
		}
		writer := g.tenants[tenant]
		if writer == nil || !containsSource(sources, tenant) {
			return ErrSharedSourceInvalid
		}
		state := EntryStateActive
		for _, source := range sources {
			if g.tenants[source].suspended {
				state = EntryStateWithdrawn
				break
			}
		}
		g.shared[key] = &CacheEntry{
			Key:     key,
			Owner:   tenant,
			Value:   value,
			Epoch:   writer.epoch,
			State:   state,
			Shared:  true,
			Sources: append([]string(nil), sources...),
		}
		return nil
	}

	state := g.tenants[tenant]
	if state == nil {
		state = newTenantState(tenant, 1)
		g.tenants[tenant] = state
	}
	if state.suspended {
		return ErrTenantSuspended
	}
	if _, stale := state.stale[key]; stale {
		return ErrEpochStale
	}
	state.private[key] = &CacheEntry{
		Key:    key,
		Owner:  tenant,
		Value:  value,
		Epoch:  state.epoch,
		State:  EntryStateActive,
		Shared: false,
	}
	return nil
}

// WithdrawShared withdraws every active shared entry published by the source
// tenant and returns how many entries changed state.
func (g *TenantCacheSuspensionGuard) WithdrawShared(sourceTenant string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	source := g.tenants[sourceTenant]
	if source == nil {
		g.recordLocked(AuditActionReject, sourceTenant, 0, ErrSharedSourceInvalid.Error())
		return 0, ErrSharedSourceInvalid
	}

	withdrawn := 0
	for _, entry := range g.shared {
		if entry.State == EntryStateActive && containsSource(entry.Sources, sourceTenant) {
			entry.State = EntryStateWithdrawn
			withdrawn++
		}
	}
	g.recordLocked(AuditActionWithdraw, sourceTenant, source.epoch,
		fmt.Sprintf("withdrew %d shared entries for source %s", withdrawn, sourceTenant))
	return withdrawn, nil
}

// Status reports the state, generation and entry counts of one tenant.
func (g *TenantCacheSuspensionGuard) Status(tenant string) (TenantStatus, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	state := g.tenants[tenant]
	if state == nil {
		return TenantStatus{}, ErrTenantNotFound
	}
	status := TenantStatus{Tenant: tenant, Epoch: state.epoch}
	if state.suspended {
		status.State = TenantStateSuspended
	} else {
		status.State = TenantStateActive
	}
	for _, entry := range state.private {
		status.Private++
		switch entry.State {
		case EntryStateQuarantined:
			status.Quarantined++
		case EntryStateActive:
			if !state.suspended && entry.Epoch == state.epoch {
				status.Readable++
			}
		}
	}
	return status, nil
}

// Snapshot serializes the suspension marks, tenant generations, entry states,
// shared sources, stale key marks and the audit sequence number.
func (g *TenantCacheSuspensionGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	snapshot := snapshotEnvelope{
		Version:  snapshotVersion,
		AuditSeq: g.seq,
		Events:   append([]AuditEvent(nil), g.audit...),
	}

	tenantNames := make([]string, 0, len(g.tenants))
	for name := range g.tenants {
		tenantNames = append(tenantNames, name)
	}
	sort.Strings(tenantNames)
	for _, name := range tenantNames {
		state := g.tenants[name]
		tenantSnapshot := tenantSnapshot{
			Name:      state.name,
			Epoch:     state.epoch,
			Suspended: state.suspended,
			Stale:     make(map[string]uint64, len(state.stale)),
		}
		for key, epoch := range state.stale {
			tenantSnapshot.Stale[key] = epoch
		}
		if state.mark != nil {
			mark := *state.mark
			tenantSnapshot.Mark = &mark
		}
		snapshot.Tenants = append(snapshot.Tenants, tenantSnapshot)
	}

	entries := make([]*CacheEntry, 0, len(g.shared))
	for _, entry := range g.shared {
		entries = append(entries, cloneEntry(entry))
	}
	for _, state := range g.tenants {
		for _, entry := range state.private {
			entries = append(entries, cloneEntry(entry))
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entrySortIdentity(entries[i]) < entrySortIdentity(entries[j])
	})
	snapshot.Entries = entries

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal guard snapshot: %w", err)
	}
	return data, nil
}

func entrySortIdentity(entry *CacheEntry) string {
	if entry.Shared {
		return "shared:" + entry.Key
	}
	return "private:" + entry.Owner + "\x00" + entry.Key
}

// Restore replaces the guard state with the snapshot content. Suspension marks
// already held by the guard stay in force, so a snapshot taken before a
// suspension never lifts it.
func (g *TenantCacheSuspensionGuard) Restore(data []byte) error {
	var snapshot snapshotEnvelope
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	// The marks currently held by this guard outrank the snapshot: restoring
	// an older snapshot must never lift a suspension that is in force now.
	overlay := make(map[string]*SuspensionMark)
	for name, state := range g.tenants {
		if state.suspended && state.mark != nil {
			mark := *state.mark
			overlay[name] = &mark
		}
	}

	restored := &TenantCacheSuspensionGuard{
		tenants: make(map[string]*tenantState, len(snapshot.Tenants)),
		shared:  make(map[string]*CacheEntry),
		audit:   append([]AuditEvent(nil), snapshot.Events...),
		seq:     snapshot.AuditSeq,
	}

	for _, tenantSnapshot := range snapshot.Tenants {
		state := newTenantState(tenantSnapshot.Name, tenantSnapshot.Epoch)
		state.suspended = tenantSnapshot.Suspended
		if tenantSnapshot.Mark != nil {
			mark := *tenantSnapshot.Mark
			state.mark = &mark
		}
		for key, epoch := range tenantSnapshot.Stale {
			state.stale[key] = epoch
		}
		restored.tenants[tenantSnapshot.Name] = state
	}

	for _, entry := range snapshot.Entries {
		restoredEntry := cloneEntry(entry)
		if restoredEntry.Shared {
			restored.shared[restoredEntry.Key] = restoredEntry
			continue
		}
		owner := restored.tenants[restoredEntry.Owner]
		owner.private[restoredEntry.Key] = restoredEntry
	}

	for name, mark := range overlay {
		state := restored.tenants[name]
		if state == nil {
			state = newTenantState(name, mark.Epoch)
			restored.tenants[name] = state
		}
		state.suspended = true
		state.mark = mark
		if mark.Epoch > state.epoch {
			state.epoch = mark.Epoch
		}
		// Entries the snapshot carries for a tenant whose current mark is a
		// suspension must stay isolated and must not become readable.
		for _, entry := range state.private {
			entry.State = EntryStateQuarantined
		}
		for _, entry := range restored.shared {
			if entry.State == EntryStateActive && containsSource(entry.Sources, name) {
				entry.State = EntryStateWithdrawn
			}
		}
		if mark.Seq > restored.seq {
			restored.seq = mark.Seq
		}
	}

	for _, event := range restored.audit {
		if event.Seq > restored.seq {
			restored.seq = event.Seq
		}
	}

	g.tenants = restored.tenants
	g.shared = restored.shared
	g.audit = restored.audit
	g.seq = restored.seq
	return nil
}

// AuditEvents returns the audit trail in the order the events were recorded.
func (g *TenantCacheSuspensionGuard) AuditEvents() []AuditEvent {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return append([]AuditEvent(nil), g.audit...)
}

// Stats summarizes tenants and entries by state.
func (g *TenantCacheSuspensionGuard) Stats() Stats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	var stats Stats
	stats.Tenants = len(g.tenants)
	for _, state := range g.tenants {
		if state.suspended {
			stats.Suspended++
		} else {
			stats.Active++
		}
		for _, entry := range state.private {
			stats.Entries++
			switch entry.State {
			case EntryStateQuarantined:
				stats.Quarantined++
			case EntryStateActive:
				if !state.suspended && entry.Epoch == state.epoch {
					stats.Readable++
				}
			}
		}
	}
	for _, entry := range g.shared {
		stats.Entries++
		stats.Shared++
		if entry.State == EntryStateWithdrawn {
			stats.Withdrawn++
			continue
		}
		if entry.State == EntryStateActive {
			readable := true
			for _, source := range entry.Sources {
				sourceState := g.tenants[source]
				if sourceState == nil || sourceState.suspended {
					readable = false
					break
				}
			}
			if readable {
				stats.Readable++
			}
		}
	}
	return stats
}
