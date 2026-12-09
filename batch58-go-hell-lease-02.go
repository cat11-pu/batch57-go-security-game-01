package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	ErrInvalidConfig     = errors.New("invalid config")
	ErrTenantExists      = errors.New("tenant already exists")
	ErrTenantUnknown     = errors.New("tenant is unknown")
	ErrCostInvalid       = errors.New("cost is out of range")
	ErrTTLInvalid        = errors.New("ttl is out of range or overflows")
	ErrQuotaExhausted    = errors.New("tenant quota is exhausted")
	ErrPoolCapacity      = errors.New("token table is at capacity")
	ErrTokenUnknown      = errors.New("token is unknown")
	ErrTokenReleased     = errors.New("token is already closed")
	ErrTokenExpired      = errors.New("token has expired")
	ErrGenerationStale   = errors.New("generation is stale")
	ErrGenerationAhead   = errors.New("generation is ahead of the tenant")
	ErrGenerationRegress = errors.New("generation must strictly increase")
	ErrSnapshotInvalid   = errors.New("snapshot is invalid")
	ErrIDHighWater       = errors.New("token id high-water mark would regress")
)

const snapshotVersion = 3

// Config bounds the pool. MaxSnapshotBytes caps one serialized snapshot.
type Config struct {
	MaxTenants       int
	MaxTokens        int
	MaxCost          int64
	MaxTTL           uint64
	MaxSnapshotBytes int
}

// Stats is a point-in-time view. Cumulative counters are process local and are
// preserved by Restore; the gauges are always recomputed from live state.
type Stats struct {
	Tenants        int
	ActiveTokens   int
	Reserved       int64
	Acquired       uint64
	Released       uint64
	Reclaimed      uint64
	Rejected       uint64
	GenerationHops uint64
}

// TenantState is a read-only view of one tenant.
type TenantState struct {
	Name         string
	Quota        int64
	Reserved     int64
	Generation   uint64
	ActiveTokens int
}

// TokenState is a read-only view of one token. Closed is empty while the token
// is active, otherwise "released", "expired" or "superseded".
type TokenState struct {
	ID         uint64
	Tenant     string
	Generation uint64
	Cost       int64
	IssuedAt   uint64
	Deadline   uint64
	Active     bool
	Closed     string
}

type tenantRecord struct {
	name       string
	quota      int64
	reserved   int64
	generation uint64
	activeIDs  map[uint64]struct{}
}

type tokenRecord struct {
	id         uint64
	tenant     string
	generation uint64
	cost       int64
	issuedAt   uint64
	deadline   uint64
	active     bool
	closed     string
}

// TokenPool is a generation-fenced token pool with deterministic snapshots.
type TokenPool struct {
	mu sync.Mutex

	cfg     Config
	tenants map[string]*tenantRecord
	tokens  map[uint64]*tokenRecord
	active  map[uint64]struct{}
	nextID  uint64

	// floors and retired are process-local monotonic memory. They survive
	// successful restores so a rollback cannot lower a fence or revive a
	// token that expired or was superseded by this process.
	floors  map[string]uint64
	retired map[uint64]struct{}

	acquired       uint64
	released       uint64
	reclaimed      uint64
	rejected       uint64
	generationHops uint64
}

// NewTokenPool validates cfg and returns an empty pool.
func NewTokenPool(cfg Config) (*TokenPool, error) {
	if cfg.MaxTenants <= 0 || cfg.MaxTokens <= 0 || cfg.MaxCost <= 0 ||
		cfg.MaxTTL == 0 || cfg.MaxSnapshotBytes <= 0 {
		return nil, ErrInvalidConfig
	}
	return &TokenPool{
		cfg:     cfg,
		tenants: make(map[string]*tenantRecord),
		tokens:  make(map[uint64]*tokenRecord),
		active:  make(map[uint64]struct{}),
		nextID:  1,
		floors:  make(map[string]uint64),
		retired: make(map[uint64]struct{}),
	}, nil
}

// RegisterTenant creates a tenant with a positive quota. A name that was seen
// before keeps its generation floor, so a tenant dropped by a partial snapshot
// can never be registered again under an older generation.
func (p *TokenPool) RegisterTenant(name string, quota int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if name == "" || quota <= 0 {
		return p.reject(ErrInvalidConfig)
	}
	if _, ok := p.tenants[name]; ok {
		return p.reject(ErrTenantExists)
	}
	if len(p.tenants) >= p.cfg.MaxTenants {
		return p.reject(ErrPoolCapacity)
	}

	generation := p.floors[name]
	p.tenants[name] = &tenantRecord{
		name:       name,
		quota:      quota,
		generation: generation,
		activeIDs:  make(map[uint64]struct{}),
	}
	p.floors[name] = generation
	return nil
}

// AcquireToken reserves cost from the tenant's quota and returns a fresh id.
// The supplied generation must equal the tenant's current generation exactly.
func (p *TokenPool) AcquireToken(tenant string, generation uint64, cost int64, ttl uint64, now uint64) (uint64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	t, ok := p.tenants[tenant]
	if !ok {
		return 0, p.reject(ErrTenantUnknown)
	}
	if generation < t.generation {
		return 0, p.reject(ErrGenerationStale)
	}
	if generation > t.generation {
		return 0, p.reject(ErrGenerationAhead)
	}
	if cost <= 0 || cost > p.cfg.MaxCost {
		return 0, p.reject(ErrCostInvalid)
	}
	if ttl == 0 || ttl > p.cfg.MaxTTL || now > ^uint64(0)-ttl {
		return 0, p.reject(ErrTTLInvalid)
	}
	if len(p.active) >= p.cfg.MaxTokens {
		return 0, p.reject(ErrPoolCapacity)
	}
	if cost > t.quota-t.reserved {
		return 0, p.reject(ErrQuotaExhausted)
	}
	if p.nextID == ^uint64(0) {
		return 0, p.reject(ErrIDHighWater)
	}

	id := p.nextID
	p.nextID++
	tok := &tokenRecord{
		id:         id,
		tenant:     tenant,
		generation: generation,
		cost:       cost,
		issuedAt:   now,
		deadline:   now + ttl,
		active:     true,
	}
	p.tokens[id] = tok
	p.active[id] = struct{}{}
	t.activeIDs[id] = struct{}{}
	t.reserved += cost
	p.acquired++
	return id, nil
}

// RenewToken replaces an active token's deadline with now+ttl. It is legal to
// shorten a deadline; a token that is already due is expired on the spot.
func (p *TokenPool) RenewToken(id uint64, generation uint64, ttl uint64, now uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	tok, ok := p.tokens[id]
	if !ok {
		return p.reject(ErrTokenUnknown)
	}
	if !tok.active {
		if tok.closed == "expired" {
			return p.reject(ErrTokenExpired)
		}
		return p.reject(ErrTokenReleased)
	}
	if generation < tok.generation {
		return p.reject(ErrGenerationStale)
	}
	if generation > tok.generation {
		return p.reject(ErrGenerationAhead)
	}
	if ttl == 0 || ttl > p.cfg.MaxTTL || now > ^uint64(0)-ttl {
		return p.reject(ErrTTLInvalid)
	}
	if now >= tok.deadline {
		p.closeToken(tok, "expired")
		p.reclaimed++
		return p.reject(ErrTokenExpired)
	}

	tok.deadline = now + ttl
	return nil
}

// ReleaseToken frees the token's quota exactly once.
func (p *TokenPool) ReleaseToken(id uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	tok, ok := p.tokens[id]
	if !ok {
		return p.reject(ErrTokenUnknown)
	}
	if !tok.active {
		if tok.closed == "expired" {
			return p.reject(ErrTokenExpired)
		}
		return p.reject(ErrTokenReleased)
	}
	p.closeToken(tok, "released")
	p.released++
	return nil
}

// AdvanceGeneration fences a tenant to a strictly greater generation and closes
// every token issued under an older generation.
func (p *TokenPool) AdvanceGeneration(tenant string, generation uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	t, ok := p.tenants[tenant]
	if !ok {
		return p.reject(ErrTenantUnknown)
	}
	if generation <= t.generation {
		return p.reject(ErrGenerationRegress)
	}

	for id := range t.activeIDs {
		if tok, exists := p.tokens[id]; exists && tok.active {
			p.closeToken(tok, "superseded")
		}
	}
	t.activeIDs = make(map[uint64]struct{})
	t.reserved = 0
	t.generation = generation
	p.floors[tenant] = generation
	p.generationHops++
	return nil
}

// ReclaimExpired closes every active token whose deadline is at or before now.
func (p *TokenPool) ReclaimExpired(now uint64) int {
	p.mu.Lock()
	defer p.mu.Unlock()

	n := 0
	for id := range p.active {
		tok, ok := p.tokens[id]
		if !ok || !tok.active || tok.deadline > now {
			continue
		}
		p.closeToken(tok, "expired")
		p.reclaimed++
		n++
	}
	return n
}

// Snapshot serializes the live state in a deterministic byte layout. Only
// active tokens are stored; process-local counters are not part of a snapshot.
func (p *TokenPool) Snapshot() ([]byte, error) {
	p.mu.Lock()
	doc := snapshotDoc{
		Version: snapshotVersion,
		NextID:  p.nextID,
		Tenants: make([]snapshotTenant, 0, len(p.tenants)),
		Tokens:  make([]snapshotToken, 0, len(p.active)),
	}
	for _, t := range p.tenants {
		doc.Tenants = append(doc.Tenants, snapshotTenant{
			Name:       t.name,
			Quota:      t.quota,
			Reserved:   t.reserved,
			Generation: t.generation,
		})
	}
	for id := range p.active {
		tok, ok := p.tokens[id]
		if !ok || !tok.active {
			continue
		}
		doc.Tokens = append(doc.Tokens, snapshotToken{
			ID:         tok.id,
			Tenant:     tok.tenant,
			Generation: tok.generation,
			Cost:       tok.cost,
			IssuedAt:   tok.issuedAt,
			Deadline:   tok.deadline,
		})
	}
	p.mu.Unlock()

	sort.Slice(doc.Tenants, func(i, j int) bool {
		return doc.Tenants[i].Name < doc.Tenants[j].Name
	})
	sort.Slice(doc.Tokens, func(i, j int) bool {
		return doc.Tokens[i].ID < doc.Tokens[j].ID
	})
	data, err := json.Marshal(&doc)
	if err != nil || len(data) > p.cfg.MaxSnapshotBytes {
		return nil, ErrSnapshotInvalid
	}
	return data, nil
}

// Restore validates the entire snapshot into a temporary state and swaps it in
// only on success. A failed Restore changes nothing, not even a counter. The
// document may cover only part of the live tenants: missing tenants are simply
// dropped, while the generation fence memory and the token id high-water mark
// never regress, so an older snapshot can never resurrect a fenced generation
// and a dropped tenant gets its old floor back when it is registered again.
func (p *TokenPool) Restore(data []byte) error {
	if len(data) == 0 || len(data) > p.cfg.MaxSnapshotBytes {
		return ErrSnapshotInvalid
	}
	parsed, err := parseSnapshot(data, p.cfg)
	if err != nil {
		return ErrSnapshotInvalid
	}

	newTenants := make(map[string]*tenantRecord, len(parsed.doc.Tenants))
	for _, t := range parsed.doc.Tenants {
		newTenants[t.Name] = &tenantRecord{
			name:       t.Name,
			quota:      t.Quota,
			reserved:   t.Reserved,
			generation: t.Generation,
			activeIDs:  make(map[uint64]struct{}),
		}
	}
	newTokens := make(map[uint64]*tokenRecord, len(parsed.doc.Tokens))
	for _, tok := range parsed.doc.Tokens {
		rec := &tokenRecord{
			id:         tok.ID,
			tenant:     tok.Tenant,
			generation: tok.Generation,
			cost:       tok.Cost,
			issuedAt:   tok.IssuedAt,
			deadline:   tok.Deadline,
			active:     true,
		}
		newTokens[tok.ID] = rec
		newTenants[tok.Tenant].activeIDs[tok.ID] = struct{}{}
	}
	newActive := make(map[uint64]struct{}, len(newTokens))
	for id := range newTokens {
		newActive[id] = struct{}{}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	for _, t := range parsed.doc.Tenants {
		if floor, ok := p.floors[t.Name]; ok && t.Generation < floor {
			return ErrGenerationStale
		}
		if live, ok := p.tenants[t.Name]; ok && t.Generation < live.generation {
			return ErrGenerationStale
		}
	}
	for _, tok := range parsed.doc.Tokens {
		if _, ok := p.retired[tok.ID]; ok {
			return ErrSnapshotInvalid
		}
	}
	if parsed.doc.NextID < p.nextID {
		return ErrIDHighWater
	}

	for _, t := range parsed.doc.Tenants {
		if t.Generation > p.floors[t.Name] {
			p.floors[t.Name] = t.Generation
		}
	}

	p.tenants = newTenants
	p.tokens = newTokens
	p.active = newActive
	p.nextID = parsed.doc.NextID
	return nil
}

// Stats returns a copy of the current counters and gauges.
func (p *TokenPool) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()

	s := Stats{
		Tenants:        len(p.tenants),
		ActiveTokens:   len(p.active),
		Acquired:       p.acquired,
		Released:       p.released,
		Reclaimed:      p.reclaimed,
		Rejected:       p.rejected,
		GenerationHops: p.generationHops,
	}
	for _, t := range p.tenants {
		s.Reserved += t.reserved
	}
	return s
}

// TenantState returns a copy of one tenant's state.
func (p *TokenPool) TenantState(tenant string) (TenantState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	t, ok := p.tenants[tenant]
	if !ok {
		return TenantState{}, ErrTenantUnknown
	}
	return TenantState{
		Name:         t.name,
		Quota:        t.quota,
		Reserved:     t.reserved,
		Generation:   t.generation,
		ActiveTokens: len(t.activeIDs),
	}, nil
}

// TokenState returns a copy of one token's state.
func (p *TokenPool) TokenState(id uint64) (TokenState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	tok, ok := p.tokens[id]
	if !ok {
		return TokenState{}, ErrTokenUnknown
	}
	return TokenState{
		ID:         tok.id,
		Tenant:     tok.tenant,
		Generation: tok.generation,
		Cost:       tok.cost,
		IssuedAt:   tok.issuedAt,
		Deadline:   tok.deadline,
		Active:     tok.active,
		Closed:     tok.closed,
	}, nil
}

func (p *TokenPool) reject(err error) error {
	p.rejected++
	return err
}

func (p *TokenPool) closeToken(tok *tokenRecord, closed string) {
	if !tok.active {
		return
	}
	tok.active = false
	tok.closed = closed
	delete(p.active, tok.id)
	if closed == "expired" || closed == "superseded" {
		p.retired[tok.id] = struct{}{}
	}
	if t, ok := p.tenants[tok.tenant]; ok {
		delete(t.activeIDs, tok.id)
		t.reserved -= tok.cost
	}
}

type snapshotDoc struct {
	Version int              `json:"version"`
	NextID  uint64           `json:"next_id"`
	Tenants []snapshotTenant `json:"tenants"`
	Tokens  []snapshotToken  `json:"tokens"`
}

type snapshotTenant struct {
	Name       string `json:"name"`
	Quota      int64  `json:"quota"`
	Reserved   int64  `json:"reserved"`
	Generation uint64 `json:"generation"`
}

type snapshotToken struct {
	ID         uint64 `json:"id"`
	Tenant     string `json:"tenant"`
	Generation uint64 `json:"generation"`
	Cost       int64  `json:"cost"`
	IssuedAt   uint64 `json:"issued_at"`
	Deadline   uint64 `json:"deadline"`
}

type validatedSnapshot struct {
	doc snapshotDoc
}

func parseSnapshot(data []byte, cfg Config) (*validatedSnapshot, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil || top == nil {
		return nil, ErrSnapshotInvalid
	}
	if !hasExactKeys(top, "version", "next_id", "tenants", "tokens") {
		return nil, ErrSnapshotInvalid
	}
	if isJSONNull(top["version"]) || isJSONNull(top["next_id"]) {
		return nil, ErrSnapshotInvalid
	}

	var version int
	var nextID uint64
	if err := json.Unmarshal(top["version"], &version); err != nil {
		return nil, ErrSnapshotInvalid
	}
	if err := json.Unmarshal(top["next_id"], &nextID); err != nil {
		return nil, ErrSnapshotInvalid
	}
	if version != snapshotVersion || nextID == 0 {
		return nil, ErrSnapshotInvalid
	}

	var tenantRaw []json.RawMessage
	var tokenRaw []json.RawMessage
	if err := json.Unmarshal(top["tenants"], &tenantRaw); err != nil {
		return nil, ErrSnapshotInvalid
	}
	if err := json.Unmarshal(top["tokens"], &tokenRaw); err != nil {
		return nil, ErrSnapshotInvalid
	}
	if len(tenantRaw) > cfg.MaxTenants || len(tokenRaw) > cfg.MaxTokens {
		return nil, ErrSnapshotInvalid
	}

	doc := snapshotDoc{
		Version: version,
		NextID:  nextID,
		Tenants: make([]snapshotTenant, 0, len(tenantRaw)),
		Tokens:  make([]snapshotToken, 0, len(tokenRaw)),
	}
	tenantByName := make(map[string]snapshotTenant, len(tenantRaw))
	tenantSums := make(map[string]int64, len(tenantRaw))
	for _, raw := range tenantRaw {
		t, err := decodeTenant(raw)
		if err != nil {
			return nil, err
		}
		if _, duplicate := tenantByName[t.Name]; duplicate {
			return nil, ErrSnapshotInvalid
		}
		tenantByName[t.Name] = t
		tenantSums[t.Name] = 0
		doc.Tenants = append(doc.Tenants, t)
	}

	tokenIDs := make(map[uint64]struct{}, len(tokenRaw))
	for _, raw := range tokenRaw {
		tok, err := decodeToken(raw)
		if err != nil {
			return nil, err
		}
		if tok.ID == 0 || tok.ID >= doc.NextID {
			return nil, ErrSnapshotInvalid
		}
		if _, duplicate := tokenIDs[tok.ID]; duplicate {
			return nil, ErrSnapshotInvalid
		}
		t, ok := tenantByName[tok.Tenant]
		if !ok || tok.Generation != t.Generation {
			return nil, ErrSnapshotInvalid
		}
		if tok.Cost <= 0 || tok.Cost > cfg.MaxCost {
			return nil, ErrSnapshotInvalid
		}
		if tok.Deadline <= tok.IssuedAt || tok.Deadline-tok.IssuedAt > cfg.MaxTTL {
			return nil, ErrSnapshotInvalid
		}
		sum := tenantSums[tok.Tenant]
		if tok.Cost > t.Reserved-sum {
			return nil, ErrSnapshotInvalid
		}
		tenantSums[tok.Tenant] = sum + tok.Cost
		tokenIDs[tok.ID] = struct{}{}
		doc.Tokens = append(doc.Tokens, tok)
	}
	for _, t := range doc.Tenants {
		if tenantSums[t.Name] != t.Reserved {
			return nil, ErrSnapshotInvalid
		}
	}
	return &validatedSnapshot{doc: doc}, nil
}

func decodeTenant(raw json.RawMessage) (snapshotTenant, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return snapshotTenant{}, ErrSnapshotInvalid
	}
	if !hasExactKeys(fields, "name", "quota", "reserved", "generation") {
		return snapshotTenant{}, ErrSnapshotInvalid
	}
	if isJSONNull(fields["name"]) || isJSONNull(fields["quota"]) ||
		isJSONNull(fields["reserved"]) || isJSONNull(fields["generation"]) {
		return snapshotTenant{}, ErrSnapshotInvalid
	}

	var t snapshotTenant
	if err := json.Unmarshal(raw, &t); err != nil {
		return snapshotTenant{}, ErrSnapshotInvalid
	}
	if t.Name == "" || t.Quota <= 0 || t.Reserved < 0 || t.Reserved > t.Quota {
		return snapshotTenant{}, ErrSnapshotInvalid
	}
	return t, nil
}

func decodeToken(raw json.RawMessage) (snapshotToken, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return snapshotToken{}, ErrSnapshotInvalid
	}
	if !hasExactKeys(fields, "id", "tenant", "generation", "cost", "issued_at", "deadline") {
		return snapshotToken{}, ErrSnapshotInvalid
	}
	for _, key := range []string{"id", "tenant", "generation", "cost", "issued_at", "deadline"} {
		if isJSONNull(fields[key]) {
			return snapshotToken{}, ErrSnapshotInvalid
		}
	}

	var tok snapshotToken
	if err := json.Unmarshal(raw, &tok); err != nil {
		return snapshotToken{}, ErrSnapshotInvalid
	}
	if tok.Tenant == "" {
		return snapshotToken{}, ErrSnapshotInvalid
	}
	return tok, nil
}

func hasExactKeys(fields map[string]json.RawMessage, keys ...string) bool {
	if len(fields) != len(keys) {
		return false
	}
	for _, key := range keys {
		if _, ok := fields[key]; !ok {
			return false
		}
	}
	return true
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
