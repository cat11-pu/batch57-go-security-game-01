package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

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

const snapshotVersion = 1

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

type windowEntry struct {
	Seq    uint64 `json:"seq"`
	At     uint64 `json:"at"`
	Weight int64  `json:"weight"`
}

type tenantState struct {
	Name       string
	Quota      int64
	Window     uint64
	Generation uint64
	Clock      uint64
	Used       int64
	Entries    []windowEntry
	Active     int
	ActiveIDs  map[uint64]struct{}
}

type sessionState struct {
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

type snapshotEntry struct {
	Seq    uint64 `json:"seq"`
	At     uint64 `json:"at"`
	Weight int64  `json:"weight"`
}

type snapshotTenant struct {
	Name       string          `json:"name"`
	Quota      int64           `json:"quota"`
	Window     uint64          `json:"window"`
	Generation uint64          `json:"generation"`
	Clock      uint64          `json:"clock"`
	Used       int64           `json:"used"`
	Entries    []snapshotEntry `json:"entries"`
}

type snapshotSession struct {
	ID         uint64 `json:"id"`
	Tenant     string `json:"tenant"`
	Generation uint64 `json:"generation"`
	Budget     int64  `json:"budget"`
	Charged    int64  `json:"charged"`
	Deadline   uint64 `json:"deadline"`
	Active     bool   `json:"active"`
	Closed     bool   `json:"closed"`
	Revoked    bool   `json:"revoked"`
	Expired    bool   `json:"expired"`
}

type snapshotStats struct {
	Tenants            int    `json:"tenants"`
	ActiveSessions     int    `json:"active_sessions"`
	WindowUsed         int64  `json:"window_used"`
	Opened             uint64 `json:"opened"`
	Admitted           uint64 `json:"admitted"`
	Closed             uint64 `json:"closed"`
	Revoked            uint64 `json:"revoked"`
	Expired            uint64 `json:"expired"`
	Rejected           uint64 `json:"rejected"`
	GenerationAdvances uint64 `json:"generation_advances"`
}

type snapshotFile struct {
	Version       int               `json:"version"`
	NextSessionID uint64            `json:"next_session_id"`
	NextEntrySeq  uint64            `json:"next_entry_seq"`
	Stats         snapshotStats     `json:"stats"`
	Tenants       []snapshotTenant  `json:"tenants"`
	Sessions      []snapshotSession `json:"sessions"`
}

// SessionSlideQuotaArbiter is a concurrent sliding-window quota and generation revocation state machine.
type SessionSlideQuotaArbiter struct {
	mu            sync.Mutex
	cfg           Config
	tenants       map[string]*tenantState
	sessions      map[uint64]*sessionState
	nextSessionID uint64
	nextEntrySeq  uint64
	stats         Stats
}

// NewSessionSlideQuotaArbiter validates cfg and returns an empty arbiter.
func NewSessionSlideQuotaArbiter(cfg Config) (*SessionSlideQuotaArbiter, error) {
	if cfg.MaxTenants <= 0 ||
		cfg.MaxSessions <= 0 ||
		cfg.MaxQuota <= 0 ||
		cfg.MaxWindow == 0 ||
		cfg.MaxBudget <= 0 ||
		cfg.MaxWeight <= 0 ||
		cfg.MaxTTL == 0 {
		return nil, ErrInvalidConfig
	}
	return &SessionSlideQuotaArbiter{
		cfg:           cfg,
		tenants:       make(map[string]*tenantState),
		sessions:      make(map[uint64]*sessionState),
		nextSessionID: 1,
		nextEntrySeq:  1,
	}, nil
}

// RegisterTenant creates a tenant with a quota and a sliding window length.
func (a *SessionSlideQuotaArbiter) RegisterTenant(name string, quota int64, window uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if name == "" || quota <= 0 || quota > a.cfg.MaxQuota || window == 0 || window > a.cfg.MaxWindow {
		a.stats.Rejected++
		return ErrInvalidTenant
	}
	if _, ok := a.tenants[name]; ok {
		a.stats.Rejected++
		return ErrTenantExists
	}
	if len(a.tenants) >= a.cfg.MaxTenants {
		a.stats.Rejected++
		return ErrCapacityExceeded
	}
	a.tenants[name] = &tenantState{
		Name:      name,
		Quota:     quota,
		Window:    window,
		Entries:   make([]windowEntry, 0),
		ActiveIDs: make(map[uint64]struct{}),
	}
	return nil
}

// OpenSession creates a session bound to the tenant's current generation.
func (a *SessionSlideQuotaArbiter) OpenSession(tenant string, generation uint64, budget int64, ttl uint64, now uint64) (uint64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	t, ok := a.tenants[tenant]
	if !ok {
		a.stats.Rejected++
		return 0, ErrTenantUnknown
	}
	if generation != t.Generation {
		a.stats.Rejected++
		return 0, ErrGenerationStale
	}
	if now < t.Clock {
		a.stats.Rejected++
		return 0, ErrClockRegression
	}
	if budget <= 0 || budget > a.cfg.MaxBudget || ttl == 0 || ttl > a.cfg.MaxTTL || now > ^uint64(0)-ttl {
		a.stats.Rejected++
		return 0, ErrInvalidBudget
	}

	a.advanceTenantClock(t, now)
	a.expireTenant(t, now)
	if a.stats.ActiveSessions >= a.cfg.MaxSessions {
		a.stats.Rejected++
		return 0, ErrCapacityExceeded
	}
	if a.nextSessionID == 0 {
		a.stats.Rejected++
		return 0, ErrCapacityExceeded
	}

	id := a.nextSessionID
	if id == ^uint64(0) {
		a.nextSessionID = 0
	} else {
		a.nextSessionID++
	}
	s := &sessionState{
		ID:         id,
		Tenant:     tenant,
		Generation: generation,
		Budget:     budget,
		Deadline:   now + ttl,
		Active:     true,
	}
	a.sessions[id] = s
	t.ActiveIDs[id] = struct{}{}
	t.Active++
	a.stats.ActiveSessions++
	a.stats.Opened++
	return id, nil
}

// Admit charges weight from the session budget and the tenant sliding window quota.
func (a *SessionSlideQuotaArbiter) Admit(id uint64, generation uint64, weight int64, now uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	s, ok := a.sessions[id]
	if !ok {
		a.stats.Rejected++
		return ErrSessionUnknown
	}
	t, ok := a.tenants[s.Tenant]
	if !ok {
		a.stats.Rejected++
		return ErrSessionUnknown
	}
	if generation != s.Generation || s.Generation != t.Generation {
		a.stats.Rejected++
		return ErrGenerationStale
	}
	if now < t.Clock {
		a.stats.Rejected++
		return ErrClockRegression
	}
	if weight <= 0 || weight > a.cfg.MaxWeight {
		a.stats.Rejected++
		return ErrInvalidWeight
	}

	a.advanceTenantClock(t, now)
	if s.Active && s.Deadline <= now {
		a.expireSession(t, s)
	}
	if !s.Active {
		a.stats.Rejected++
		return terminalSessionError(s)
	}
	if weight > s.Budget-s.Charged {
		a.stats.Rejected++
		return ErrBudgetExhausted
	}
	if weight > t.Quota-t.Used {
		a.stats.Rejected++
		return ErrQuotaExhausted
	}
	if a.nextEntrySeq == 0 {
		a.stats.Rejected++
		return ErrCapacityExceeded
	}

	seq := a.nextEntrySeq
	if seq == ^uint64(0) {
		a.nextEntrySeq = 0
	} else {
		a.nextEntrySeq++
	}
	t.Entries = append(t.Entries, windowEntry{Seq: seq, At: now, Weight: weight})
	t.Used += weight
	s.Charged += weight
	a.stats.Admitted++
	return nil
}

// ExtendSession moves an active session's deadline to now+ttl.
func (a *SessionSlideQuotaArbiter) ExtendSession(id uint64, generation uint64, ttl uint64, now uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	s, ok := a.sessions[id]
	if !ok {
		a.stats.Rejected++
		return ErrSessionUnknown
	}
	t, ok := a.tenants[s.Tenant]
	if !ok {
		a.stats.Rejected++
		return ErrSessionUnknown
	}
	if generation != s.Generation || s.Generation != t.Generation {
		a.stats.Rejected++
		return ErrGenerationStale
	}
	if now < t.Clock {
		a.stats.Rejected++
		return ErrClockRegression
	}
	if ttl == 0 || ttl > a.cfg.MaxTTL || now > ^uint64(0)-ttl {
		a.stats.Rejected++
		return ErrInvalidBudget
	}

	a.advanceTenantClock(t, now)
	if s.Active && s.Deadline <= now {
		a.expireSession(t, s)
	}
	if !s.Active {
		a.stats.Rejected++
		return terminalSessionError(s)
	}
	s.Deadline = now + ttl
	return nil
}

// CloseSession marks an active session closed and frees its capacity slot.
func (a *SessionSlideQuotaArbiter) CloseSession(id uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	s, ok := a.sessions[id]
	if !ok {
		a.stats.Rejected++
		return ErrSessionUnknown
	}
	t, ok := a.tenants[s.Tenant]
	if !ok {
		a.stats.Rejected++
		return ErrSessionUnknown
	}
	if !s.Active {
		a.stats.Rejected++
		return terminalSessionError(s)
	}
	if s.Deadline <= t.Clock {
		a.expireSession(t, s)
		a.stats.Rejected++
		return ErrSessionExpired
	}
	s.Active = false
	s.Closed = true
	delete(t.ActiveIDs, s.ID)
	t.Active--
	a.stats.ActiveSessions--
	a.stats.Closed++
	return nil
}

// RevokeSession immediately revokes one active session.
func (a *SessionSlideQuotaArbiter) RevokeSession(id uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	s, ok := a.sessions[id]
	if !ok {
		a.stats.Rejected++
		return ErrSessionUnknown
	}
	t, ok := a.tenants[s.Tenant]
	if !ok {
		a.stats.Rejected++
		return ErrSessionUnknown
	}
	if !s.Active {
		a.stats.Rejected++
		return terminalSessionError(s)
	}
	if s.Deadline <= t.Clock {
		a.expireSession(t, s)
		a.stats.Rejected++
		return ErrSessionExpired
	}
	s.Active = false
	s.Revoked = true
	delete(t.ActiveIDs, s.ID)
	t.Active--
	a.stats.ActiveSessions--
	a.stats.Revoked++
	return nil
}

// AdvanceGeneration moves a tenant to a strictly greater generation and revokes older sessions.
func (a *SessionSlideQuotaArbiter) AdvanceGeneration(tenant string, generation uint64) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	t, ok := a.tenants[tenant]
	if !ok {
		return ErrTenantUnknown
	}
	if generation <= t.Generation {
		return ErrGenerationRegression
	}
	a.expireTenant(t, t.Clock)
	t.Generation = generation
	for id := range t.ActiveIDs {
		s := a.sessions[id]
		if s != nil && s.Active && s.Generation < generation {
			s.Active = false
			s.Revoked = true
			delete(t.ActiveIDs, id)
			t.Active--
			a.stats.ActiveSessions--
			a.stats.Revoked++
		}
	}
	a.stats.GenerationAdvances++
	return nil
}

// Sweep expires due sessions and prunes window entries older than each tenant's window.
func (a *SessionSlideQuotaArbiter) Sweep(now uint64) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	expired := 0
	for _, t := range a.tenants {
		if now < t.Clock {
			continue
		}
		t.Clock = now
		t.prune(now)
		expired += a.expireTenant(t, now)
	}
	return expired
}

// WindowUsage returns the live sliding-window weight for a tenant at now.
func (a *SessionSlideQuotaArbiter) WindowUsage(tenant string, now uint64) (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	t, ok := a.tenants[tenant]
	if !ok {
		a.stats.Rejected++
		return 0, ErrTenantUnknown
	}
	if now < t.Clock {
		a.stats.Rejected++
		return 0, ErrClockRegression
	}
	var used int64
	for _, e := range t.Entries {
		if entryLive(now, t.Window, e.At) {
			used += e.Weight
		}
	}
	return used, nil
}

// Snapshot serializes the active state deterministically.
func (a *SessionSlideQuotaArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	for _, t := range a.tenants {
		t.prune(t.Clock)
		a.expireTenant(t, t.Clock)
	}
	names := make([]string, 0, len(a.tenants))
	for name := range a.tenants {
		names = append(names, name)
	}
	sort.Strings(names)

	tenantViews := make([]snapshotTenant, 0, len(names))
	for _, name := range names {
		t := a.tenants[name]
		entries := make([]snapshotEntry, len(t.Entries))
		for i, e := range t.Entries {
			entries[i] = snapshotEntry{Seq: e.Seq, At: e.At, Weight: e.Weight}
		}
		tenantViews = append(tenantViews, snapshotTenant{
			Name:       t.Name,
			Quota:      t.Quota,
			Window:     t.Window,
			Generation: t.Generation,
			Clock:      t.Clock,
			Used:       t.Used,
			Entries:    entries,
		})
	}

	ids := make([]uint64, 0, len(a.sessions))
	for id := range a.sessions {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	sessionViews := make([]snapshotSession, 0, len(ids))
	for _, id := range ids {
		s := a.sessions[id]
		sessionViews = append(sessionViews, snapshotSession{
			ID:         s.ID,
			Tenant:     s.Tenant,
			Generation: s.Generation,
			Budget:     s.Budget,
			Charged:    s.Charged,
			Deadline:   s.Deadline,
			Active:     s.Active,
			Closed:     s.Closed,
			Revoked:    s.Revoked,
			Expired:    s.Expired,
		})
	}
	stats := a.stats
	stats.Tenants = len(a.tenants)
	stats.WindowUsed = a.windowUsed()
	nextSessionID := a.nextSessionID
	nextEntrySeq := a.nextEntrySeq
	a.mu.Unlock()

	return json.Marshal(snapshotFile{
		Version:       snapshotVersion,
		NextSessionID: nextSessionID,
		NextEntrySeq:  nextEntrySeq,
		Stats:         statsView(stats),
		Tenants:       tenantViews,
		Sessions:      sessionViews,
	})
}

// Restore validates the whole snapshot and swaps state only after every check passes.
func (a *SessionSlideQuotaArbiter) Restore(data []byte) error {
	snap, err := decodeSnapshot(data)
	if err != nil {
		return ErrInvalidSnapshot
	}
	if err := a.validateSnapshot(snap); err != nil {
		return ErrInvalidSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	tenants, sessions, active, used, nextSessionID, nextEntrySeq, stats, err := a.mergeSnapshot(snap)
	if err != nil {
		return ErrInvalidSnapshot
	}
	a.tenants = tenants
	a.sessions = sessions
	a.stats = stats
	a.stats.ActiveSessions = active
	a.stats.WindowUsed = used
	a.nextSessionID = nextSessionID
	a.nextEntrySeq = nextEntrySeq
	return nil
}

// Stats returns a copy of the current counters.
func (a *SessionSlideQuotaArbiter) Stats() Stats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := a.stats
	stats.Tenants = len(a.tenants)
	stats.WindowUsed = a.windowUsed()
	return stats
}

// TenantInfo returns a copy of one tenant's state.
func (a *SessionSlideQuotaArbiter) TenantInfo(tenant string) (TenantInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	t, ok := a.tenants[tenant]
	if !ok {
		return TenantInfo{}, ErrTenantUnknown
	}
	return TenantInfo{
		Name:           t.Name,
		Quota:          t.Quota,
		Window:         t.Window,
		Generation:     t.Generation,
		Used:           t.Used,
		ActiveSessions: t.Active,
	}, nil
}

// SessionInfo returns a copy of one session's state.
func (a *SessionSlideQuotaArbiter) SessionInfo(id uint64) (SessionInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[id]
	if !ok {
		return SessionInfo{}, ErrSessionUnknown
	}
	return SessionInfo{
		ID:         s.ID,
		Tenant:     s.Tenant,
		Generation: s.Generation,
		Budget:     s.Budget,
		Charged:    s.Charged,
		Deadline:   s.Deadline,
		Active:     s.Active,
		Closed:     s.Closed,
		Revoked:    s.Revoked,
		Expired:    s.Expired,
	}, nil
}

func (a *SessionSlideQuotaArbiter) advanceTenantClock(t *tenantState, now uint64) {
	if now > t.Clock {
		t.Clock = now
	}
	t.prune(now)
}

func (a *SessionSlideQuotaArbiter) expireTenant(t *tenantState, now uint64) int {
	expired := 0
	for id := range t.ActiveIDs {
		s := a.sessions[id]
		if s != nil && s.Active && s.Deadline <= now {
			a.expireSession(t, s)
			expired++
		}
	}
	return expired
}

func (a *SessionSlideQuotaArbiter) expireSession(t *tenantState, s *sessionState) {
	if !s.Active {
		return
	}
	s.Active = false
	s.Expired = true
	delete(t.ActiveIDs, s.ID)
	t.Active--
	a.stats.ActiveSessions--
	a.stats.Expired++
}

func (a *SessionSlideQuotaArbiter) windowUsed() int64 {
	var used int64
	for _, t := range a.tenants {
		used += t.Used
	}
	return used
}

func (t *tenantState) prune(now uint64) {
	n := 0
	for n < len(t.Entries) {
		e := t.Entries[n]
		if e.At > now || now-e.At < t.Window {
			break
		}
		t.Used -= e.Weight
		n++
	}
	if n > 0 {
		copy(t.Entries, t.Entries[n:])
		t.Entries = t.Entries[:len(t.Entries)-n]
	}
}

func terminalSessionError(s *sessionState) error {
	switch {
	case s.Closed:
		return ErrSessionClosed
	case s.Revoked:
		return ErrSessionRevoked
	case s.Expired:
		return ErrSessionExpired
	default:
		return ErrSessionClosed
	}
}

func statsView(stats Stats) snapshotStats {
	return snapshotStats{
		Tenants:            stats.Tenants,
		ActiveSessions:     stats.ActiveSessions,
		WindowUsed:         stats.WindowUsed,
		Opened:             stats.Opened,
		Admitted:           stats.Admitted,
		Closed:             stats.Closed,
		Revoked:            stats.Revoked,
		Expired:            stats.Expired,
		Rejected:           stats.Rejected,
		GenerationAdvances: stats.GenerationAdvances,
	}
}

func decodeSnapshot(data []byte) (snapshotFile, error) {
	var snap snapshotFile
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return snap, ErrInvalidSnapshot
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snap); err != nil {
		return snap, ErrInvalidSnapshot
	}
	var extra interface{}
	if err := dec.Decode(&extra); err != io.EOF {
		return snap, ErrInvalidSnapshot
	}
	return snap, nil
}

func (a *SessionSlideQuotaArbiter) validateSnapshot(snap snapshotFile) error {
	if snap.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if snap.Tenants == nil || snap.Sessions == nil {
		return ErrInvalidSnapshot
	}
	if snap.NextSessionID == 0 || snap.NextEntrySeq == 0 {
		return ErrInvalidSnapshot
	}

	tenantNames := make(map[string]struct{}, len(snap.Tenants))
	entrySeqs := make(map[uint64]struct{})
	var maxEntrySeq uint64
	var windowUsed int64
	activeSessions := 0
	for _, st := range snap.Tenants {
		if st.Name == "" || st.Quota <= 0 || st.Quota > a.cfg.MaxQuota ||
			st.Window == 0 || st.Window > a.cfg.MaxWindow || st.Used < 0 || st.Used > st.Quota {
			return ErrInvalidSnapshot
		}
		if _, ok := tenantNames[st.Name]; ok {
			return ErrInvalidSnapshot
		}
		tenantNames[st.Name] = struct{}{}
		if st.Entries == nil {
			return ErrInvalidSnapshot
		}

		var computed int64
		var previousAt uint64
		for j, e := range st.Entries {
			if e.Seq == 0 || e.At > st.Clock || e.Weight <= 0 || e.Weight > a.cfg.MaxWeight {
				return ErrInvalidSnapshot
			}
			if _, ok := entrySeqs[e.Seq]; ok {
				return ErrInvalidSnapshot
			}
			entrySeqs[e.Seq] = struct{}{}
			if e.Seq > maxEntrySeq {
				maxEntrySeq = e.Seq
			}
			if j > 0 && e.At < previousAt {
				return ErrInvalidSnapshot
			}
			previousAt = e.At
			if entryLive(st.Clock, st.Window, e.At) {
				if computed > st.Quota-e.Weight {
					return ErrInvalidSnapshot
				}
				computed += e.Weight
			}
		}
		if computed != st.Used {
			return ErrInvalidSnapshot
		}
		if windowUsed > int64(^uint64(0)>>1)-st.Used {
			return ErrInvalidSnapshot
		}
		windowUsed += st.Used
	}
	if snap.NextEntrySeq <= maxEntrySeq {
		return ErrInvalidSnapshot
	}

	sessionIDs := make(map[uint64]struct{}, len(snap.Sessions))
	var maxSessionID uint64
	var previousID uint64
	for i, ss := range snap.Sessions {
		if ss.ID == 0 || ss.Budget <= 0 || ss.Budget > a.cfg.MaxBudget ||
			ss.Charged < 0 || ss.Charged > ss.Budget {
			return ErrInvalidSnapshot
		}
		if _, ok := sessionIDs[ss.ID]; ok {
			return ErrInvalidSnapshot
		}
		sessionIDs[ss.ID] = struct{}{}
		if i > 0 && ss.ID <= previousID {
			return ErrInvalidSnapshot
		}
		previousID = ss.ID
		if ss.ID > maxSessionID {
			maxSessionID = ss.ID
		}
		t, ok := findSnapshotTenant(snap.Tenants, ss.Tenant)
		if !ok || ss.Generation > t.Generation {
			return ErrInvalidSnapshot
		}
		terminalFlags := 0
		if ss.Closed {
			terminalFlags++
		}
		if ss.Revoked {
			terminalFlags++
		}
		if ss.Expired {
			terminalFlags++
		}
		if ss.Active {
			if terminalFlags != 0 || ss.Generation != t.Generation || ss.Deadline <= t.Clock {
				return ErrInvalidSnapshot
			}
			activeSessions++
		} else if terminalFlags != 1 {
			return ErrInvalidSnapshot
		}
	}
	if activeSessions > a.cfg.MaxSessions || len(snap.Tenants) > a.cfg.MaxTenants {
		return ErrInvalidSnapshot
	}
	if maxSessionID == ^uint64(0) || snap.NextSessionID <= maxSessionID {
		return ErrInvalidSnapshot
	}
	if snap.Stats.Tenants != len(snap.Tenants) ||
		snap.Stats.ActiveSessions != activeSessions ||
		snap.Stats.WindowUsed != windowUsed {
		return ErrInvalidSnapshot
	}
	return nil
}

func findSnapshotTenant(tenants []snapshotTenant, name string) (snapshotTenant, bool) {
	for _, t := range tenants {
		if t.Name == name {
			return t, true
		}
	}
	return snapshotTenant{}, false
}

func (a *SessionSlideQuotaArbiter) mergeSnapshot(snap snapshotFile) (map[string]*tenantState, map[uint64]*sessionState, int, int64, uint64, uint64, Stats, error) {
	tenants := make(map[string]*tenantState, len(a.tenants)+len(snap.Tenants))
	for name, t := range a.tenants {
		entries := append([]windowEntry(nil), t.Entries...)
		tenants[name] = &tenantState{
			Name:       t.Name,
			Quota:      t.Quota,
			Window:     t.Window,
			Generation: t.Generation,
			Clock:      t.Clock,
			Used:       t.Used,
			Entries:    entries,
			ActiveIDs:  make(map[uint64]struct{}),
		}
	}

	for _, st := range snap.Tenants {
		current, ok := tenants[st.Name]
		if !ok {
			entries := make([]windowEntry, 0, len(st.Entries))
			for _, e := range st.Entries {
				entries = append(entries, windowEntry{Seq: e.Seq, At: e.At, Weight: e.Weight})
			}
			t := &tenantState{
				Name:       st.Name,
				Quota:      st.Quota,
				Window:     st.Window,
				Generation: st.Generation,
				Clock:      st.Clock,
				Entries:    entries,
				ActiveIDs:  make(map[uint64]struct{}),
			}
			if err := normalizeTenantWindow(t); err != nil {
				return nil, nil, 0, 0, 0, 0, Stats{}, err
			}
			tenants[st.Name] = t
			continue
		}
		if current.Quota != st.Quota || current.Window != st.Window {
			return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
		}
		if st.Generation > current.Generation {
			current.Generation = st.Generation
		}
		if st.Clock > current.Clock {
			current.Clock = st.Clock
		}
		bySeq := make(map[uint64]windowEntry, len(current.Entries))
		for _, e := range current.Entries {
			bySeq[e.Seq] = e
		}
		for _, e := range st.Entries {
			entry := windowEntry{Seq: e.Seq, At: e.At, Weight: e.Weight}
			if previous, ok := bySeq[entry.Seq]; ok {
				if previous.At != entry.At || previous.Weight != entry.Weight {
					return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
				}
				continue
			}
			bySeq[entry.Seq] = entry
			current.Entries = append(current.Entries, entry)
		}
		if err := normalizeTenantWindow(current); err != nil {
			return nil, nil, 0, 0, 0, 0, Stats{}, err
		}
	}
	if len(tenants) > a.cfg.MaxTenants {
		return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
	}

	sessions := make(map[uint64]*sessionState, len(a.sessions)+len(snap.Sessions))
	for id, s := range a.sessions {
		copied := *s
		sessions[id] = &copied
	}

	stats := mergeStats(a.stats, snap.Stats)
	for _, ss := range snap.Sessions {
		incoming := sessionState{
			ID:         ss.ID,
			Tenant:     ss.Tenant,
			Generation: ss.Generation,
			Budget:     ss.Budget,
			Charged:    ss.Charged,
			Deadline:   ss.Deadline,
			Active:     ss.Active,
			Closed:     ss.Closed,
			Revoked:    ss.Revoked,
			Expired:    ss.Expired,
		}
		current, ok := sessions[ss.ID]
		if !ok {
			sessions[ss.ID] = &incoming
			continue
		}
		if current.Tenant != incoming.Tenant || current.Generation != incoming.Generation || current.Budget != incoming.Budget {
			return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
		}
		if !current.Active && incoming.Active {
			return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
		}
		if current.Active && incoming.Active {
			if incoming.Charged > current.Charged {
				current.Charged = incoming.Charged
			}
			if incoming.Deadline > current.Deadline {
				current.Deadline = incoming.Deadline
			}
			continue
		}
		if current.Active {
			if incoming.Charged > current.Charged {
				current.Charged = incoming.Charged
			}
			if incoming.Deadline > current.Deadline {
				current.Deadline = incoming.Deadline
			}
			current.Active = false
			current.Closed = incoming.Closed
			current.Revoked = incoming.Revoked
			current.Expired = incoming.Expired
			continue
		}
		if current.Closed != incoming.Closed || current.Revoked != incoming.Revoked || current.Expired != incoming.Expired {
			return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
		}
		if incoming.Charged > current.Charged {
			current.Charged = incoming.Charged
		}
		if incoming.Deadline > current.Deadline {
			current.Deadline = incoming.Deadline
		}
	}

	active := 0
	var used int64
	for id, s := range sessions {
		t, ok := tenants[s.Tenant]
		if !ok || s.Generation > t.Generation {
			return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
		}
		if s.Active && s.Generation != t.Generation {
			s.Active = false
			s.Revoked = true
			stats.Revoked++
		}
		if s.Active && s.Deadline <= t.Clock {
			s.Active = false
			s.Expired = true
			stats.Expired++
		}
		terminalFlags := 0
		if s.Closed {
			terminalFlags++
		}
		if s.Revoked {
			terminalFlags++
		}
		if s.Expired {
			terminalFlags++
		}
		if s.Active {
			if terminalFlags != 0 || s.Generation != t.Generation || s.Deadline <= t.Clock {
				return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
			}
			t.ActiveIDs[id] = struct{}{}
			t.Active++
			active++
		} else if terminalFlags != 1 {
			return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
		}
	}
	if active > a.cfg.MaxSessions {
		return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
	}
	for _, t := range tenants {
		used += t.Used
	}

	nextSessionID := a.nextSessionID
	if snap.NextSessionID > nextSessionID {
		nextSessionID = snap.NextSessionID
	}
	for _, s := range sessions {
		if nextSessionID <= s.ID {
			return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
		}
	}
	nextEntrySeq := a.nextEntrySeq
	if snap.NextEntrySeq > nextEntrySeq {
		nextEntrySeq = snap.NextEntrySeq
	}
	for _, t := range tenants {
		for _, e := range t.Entries {
			if nextEntrySeq <= e.Seq {
				return nil, nil, 0, 0, 0, 0, Stats{}, ErrInvalidSnapshot
			}
		}
	}

	stats.Tenants = len(tenants)
	stats.ActiveSessions = active
	stats.WindowUsed = used
	return tenants, sessions, active, used, nextSessionID, nextEntrySeq, stats, nil
}

func normalizeTenantWindow(t *tenantState) error {
	entries := make([]windowEntry, 0, len(t.Entries))
	seen := make(map[uint64]struct{}, len(t.Entries))
	var used int64
	for _, e := range t.Entries {
		if e.Seq == 0 || e.At > t.Clock || e.Weight <= 0 {
			return ErrInvalidSnapshot
		}
		if _, ok := seen[e.Seq]; ok {
			return ErrInvalidSnapshot
		}
		seen[e.Seq] = struct{}{}
		if !entryLive(t.Clock, t.Window, e.At) {
			continue
		}
		if used > t.Quota-e.Weight {
			return ErrInvalidSnapshot
		}
		used += e.Weight
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].At != entries[j].At {
			return entries[i].At < entries[j].At
		}
		return entries[i].Seq < entries[j].Seq
	})
	t.Entries = entries
	t.Used = used
	return nil
}

func entryLive(now, window, at uint64) bool {
	if at > now {
		return true
	}
	return now-at < window
}

func mergeStats(current Stats, snap snapshotStats) Stats {
	merged := current
	if int(snap.Tenants) > merged.Tenants {
		merged.Tenants = int(snap.Tenants)
	}
	if int(snap.ActiveSessions) > merged.ActiveSessions {
		merged.ActiveSessions = int(snap.ActiveSessions)
	}
	if snap.WindowUsed > merged.WindowUsed {
		merged.WindowUsed = snap.WindowUsed
	}
	if snap.Opened > merged.Opened {
		merged.Opened = snap.Opened
	}
	if snap.Admitted > merged.Admitted {
		merged.Admitted = snap.Admitted
	}
	if snap.Closed > merged.Closed {
		merged.Closed = snap.Closed
	}
	if snap.Revoked > merged.Revoked {
		merged.Revoked = snap.Revoked
	}
	if snap.Expired > merged.Expired {
		merged.Expired = snap.Expired
	}
	if snap.Rejected > merged.Rejected {
		merged.Rejected = snap.Rejected
	}
	if snap.GenerationAdvances > merged.GenerationAdvances {
		merged.GenerationAdvances = snap.GenerationAdvances
	}
	return merged
}
