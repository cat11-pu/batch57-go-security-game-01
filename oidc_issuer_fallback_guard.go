package task

import (
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrProviderUnknown reports a provider identifier that was never
	// registered or that has been disabled for new authorizations.
	ErrProviderUnknown = errors.New("identity provider is unknown or disabled")
	// ErrProviderExists reports a second registration of the same provider
	// identifier; the original record is kept untouched.
	ErrProviderExists = errors.New("identity provider is already registered")
	// ErrInvalidProvider reports a blank identifier, a token endpoint origin
	// that is not an absolute address, or a blank/empty callback list.
	ErrInvalidProvider = errors.New("invalid identity provider registration")
	// ErrStateUnknown reports a state string that was never started by anyone.
	ErrStateUnknown = errors.New("authorization state is unknown")
	// ErrStateExists reports a second begin that reuses a state string that
	// is still awaiting its response or was already consumed.
	ErrStateExists = errors.New("authorization state is already in use")
	// ErrStateUsed reports a state string whose one successful response has
	// already been accepted or redeemed.
	ErrStateUsed = errors.New("authorization state has already been used")
	// ErrStateExpired reports a state string past its response window.
	ErrStateExpired = errors.New("authorization state has expired")
	// ErrIssuerMissing reports a callback that carries no issuer identifier.
	// The guard fails closed instead of falling back to a current selection.
	ErrIssuerMissing = errors.New("issuer identifier is missing from the authorization response")
	// ErrIssuerMismatch reports an issuer that is not the provider bound at
	// that particular begin.
	ErrIssuerMismatch = errors.New("issuer identifier does not belong to the initiating provider")
	// ErrCallbackMismatch reports a callback address that differs from the
	// one bound at begin or that is not registered for the provider.
	ErrCallbackMismatch = errors.New("callback address is not registered for the provider")
	// ErrTokenOriginMismatch reports a token endpoint origin that differs
	// from the provider record captured when the authorization started.
	ErrTokenOriginMismatch = errors.New("token endpoint origin differs from the provider record")
	// ErrPendingLimit reports that the fixed pending capacity was reached
	// after expired records had been cleaned away.
	ErrPendingLimit = errors.New("pending authorization limit reached")
	// ErrResponsePending reports a token exchange for a state string whose
	// authorization response has not been accepted yet.
	ErrResponsePending = errors.New("authorization response has not been accepted")
	// ErrInvalidRequest reports a blank state string or redirect address.
	ErrInvalidRequest = errors.New("invalid authorization request")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid guard snapshot")
)

const snapshotVersion = 1

// Grant is the token exchange result of one accepted authorization response.
type Grant struct {
	ProviderID  string
	State       string
	Code        string
	RedirectURI string
	TokenOrigin string
	IssuedTick  int64
	SettledTick int64
}

// PendingView is a read-only view of one authorization initiation, either
// still waiting for its response or already answered and waiting for exchange.
type PendingView struct {
	ProviderID  string
	State       string
	RedirectURI string
	Issuer      string
	IssuedTick  int64
	Responded   bool
}

// ProviderStat summarizes one registered provider.
type ProviderStat struct {
	ProviderID string
	Begins     int
	Accepted   int
	Rejected   int
	Expired    int
	Disabled   bool
}

// GuardStats summarizes providers and authorization records held by one guard.
type GuardStats struct {
	Providers   int
	Disabled    int
	Pending     int
	Consumed    int
	Expired     int
	Begins      int
	Accepted    int
	Rejected    int
	PerProvider []ProviderStat
}

type providerRecord struct {
	id          string
	tokenOrigin string
	callbacks   map[string]struct{}
	disabled    bool
	begins      int
	accepted    int
	rejected    int
	expired     int
}

type pendingRecord struct {
	providerID  string
	state       string
	redirectURI string
	tokenOrigin string
	issuedTick  int64
	responded   bool
	issuer      string
	code        string
}

type stateRecord struct {
	state      string
	providerID string
}

// OidcIssuerFallbackGuard registers identity providers, binds every
// authorization initiation to exactly one provider, state string and callback
// address, and fails closed when a response does not carry the issuer that was
// bound at begin.
type OidcIssuerFallbackGuard struct {
	mu          sync.RWMutex
	maxPending  int
	skewTicks   int
	providers   map[string]*providerRecord
	providerIDs []string
	pending     map[string]*pendingRecord
	consumed    map[string]stateRecord
	expired     map[string]stateRecord
}

// NewOidcIssuerFallbackGuard creates a guard with a fixed pending capacity and
// the response window allowed beyond the begin tick.
func NewOidcIssuerFallbackGuard(maxPending, skewTicks int) *OidcIssuerFallbackGuard {
	if skewTicks < 0 {
		skewTicks = 0
	}
	return &OidcIssuerFallbackGuard{
		maxPending: maxPending,
		skewTicks:  skewTicks,
		providers:  make(map[string]*providerRecord),
		pending:    make(map[string]*pendingRecord),
		consumed:   make(map[string]stateRecord),
		expired:    make(map[string]stateRecord),
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func validAbsoluteOrigin(raw string) bool {
	if isBlank(raw) {
		return false
	}
	parsed, err := url.ParseRequestURI(raw)
	return err == nil && parsed.Scheme != "" && parsed.Host != ""
}

func responseExpired(issued, tick int64, skew int) bool {
	if tick <= issued {
		return false
	}
	return uint64(tick)-uint64(issued) > uint64(skew)
}

// RegisterProvider adds one identity provider with its token endpoint origin
// and the callback addresses it may use.
func (g *OidcIssuerFallbackGuard) RegisterProvider(id, tokenOrigin string, callbacks []string) error {
	if isBlank(id) {
		return ErrInvalidProvider
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.providers[id]; exists {
		return ErrProviderExists
	}
	if !validAbsoluteOrigin(tokenOrigin) || len(callbacks) == 0 {
		return ErrInvalidProvider
	}

	callbackSet := make(map[string]struct{}, len(callbacks))
	for _, callback := range callbacks {
		if isBlank(callback) {
			return ErrInvalidProvider
		}
		callbackSet[callback] = struct{}{}
	}

	g.providers[id] = &providerRecord{
		id:          id,
		tokenOrigin: tokenOrigin,
		callbacks:   callbackSet,
	}
	g.providerIDs = append(g.providerIDs, id)
	return nil
}

// Begin starts one authorization with a provider, a globally unique state
// string, a redirect address and the current logical tick.
func (g *OidcIssuerFallbackGuard) Begin(providerID, state, redirectURI string, tick int64) error {
	if isBlank(state) || isBlank(redirectURI) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.expirePendingLocked(tick)

	if _, exists := g.pending[state]; exists {
		return ErrStateExists
	}
	if _, exists := g.consumed[state]; exists {
		return ErrStateExists
	}
	if _, exists := g.expired[state]; exists {
		return ErrStateExists
	}

	provider, exists := g.providers[providerID]
	if !exists || provider.disabled {
		return ErrProviderUnknown
	}
	if len(g.pending) >= g.maxPending {
		return ErrPendingLimit
	}

	g.pending[state] = &pendingRecord{
		providerID:  providerID,
		state:       state,
		redirectURI: redirectURI,
		tokenOrigin: provider.tokenOrigin,
		issuedTick:  tick,
	}
	provider.begins++
	return nil
}

// Callback receives an authorization response and accepts it only when its
// issuer and callback address match the initiation exactly.
func (g *OidcIssuerFallbackGuard) Callback(state, iss, code, redirectURI string, tick int64) error {
	if isBlank(state) || isBlank(redirectURI) {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if stateRecord, exists := g.consumed[state]; exists {
		g.rejectCallbackLocked(stateRecord.providerID)
		return ErrStateUsed
	}
	if stateRecord, exists := g.expired[state]; exists {
		g.rejectCallbackLocked(stateRecord.providerID)
		return ErrStateExpired
	}

	record, exists := g.pending[state]
	if !exists {
		return ErrStateUnknown
	}
	provider, exists := g.providers[record.providerID]
	if !exists {
		return ErrProviderUnknown
	}

	// Once a response has been accepted, every replay has the same outcome.
	if record.responded {
		provider.rejected++
		return ErrStateUsed
	}
	if isBlank(iss) {
		provider.rejected++
		return ErrIssuerMissing
	}
	if provider.disabled {
		provider.rejected++
		return ErrProviderUnknown
	}
	if responseExpired(record.issuedTick, tick, g.skewTicks) {
		g.expireRecordLocked(record)
		provider.rejected++
		return ErrStateExpired
	}
	if iss != provider.id {
		provider.rejected++
		return ErrIssuerMismatch
	}
	if redirectURI != record.redirectURI {
		provider.rejected++
		return ErrCallbackMismatch
	}
	if _, registered := provider.callbacks[redirectURI]; !registered {
		provider.rejected++
		return ErrCallbackMismatch
	}

	record.responded = true
	record.issuer = iss
	record.code = code
	provider.accepted++
	return nil
}

// Exchange redeems the code of an accepted response for a grant that carries
// the token endpoint origin of the initiating provider.
func (g *OidcIssuerFallbackGuard) Exchange(state, code string, tick int64) (Grant, error) {
	if isBlank(state) {
		return Grant{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.consumed[state]; exists {
		return Grant{}, ErrStateUsed
	}
	if _, exists := g.expired[state]; exists {
		return Grant{}, ErrStateExpired
	}

	record, exists := g.pending[state]
	if !exists {
		return Grant{}, ErrStateUnknown
	}
	provider, exists := g.providers[record.providerID]
	if !exists {
		return Grant{}, ErrProviderUnknown
	}
	if responseExpired(record.issuedTick, tick, g.skewTicks) {
		g.expireRecordLocked(record)
		return Grant{}, ErrStateExpired
	}
	if !record.responded {
		return Grant{}, ErrResponsePending
	}
	if record.tokenOrigin != provider.tokenOrigin {
		return Grant{}, ErrTokenOriginMismatch
	}

	// Removing a pending record and marking its state consumed is one
	// indivisible transition for readers of this guard.
	delete(g.pending, state)
	g.consumed[state] = stateRecord{state: state, providerID: record.providerID}

	return Grant{
		ProviderID:  record.providerID,
		State:       record.state,
		Code:        code,
		RedirectURI: record.redirectURI,
		TokenOrigin: record.tokenOrigin,
		IssuedTick:  record.issuedTick,
		SettledTick: tick,
	}, nil
}

// Expire marks every record past its response window as expired and returns
// how many records changed state.
func (g *OidcIssuerFallbackGuard) Expire(tick int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.expirePendingLocked(tick)
}

// Pending reports the initiation bound to a state string.
func (g *OidcIssuerFallbackGuard) Pending(state string) (PendingView, error) {
	if isBlank(state) {
		return PendingView{}, ErrInvalidRequest
	}

	g.mu.RLock()
	defer g.mu.RUnlock()

	if _, exists := g.consumed[state]; exists {
		return PendingView{}, ErrStateUsed
	}
	if _, exists := g.expired[state]; exists {
		return PendingView{}, ErrStateExpired
	}

	record, exists := g.pending[state]
	if !exists {
		return PendingView{}, ErrStateUnknown
	}
	return PendingView{
		ProviderID:  record.providerID,
		State:       record.state,
		RedirectURI: record.redirectURI,
		Issuer:      record.issuer,
		IssuedTick:  record.issuedTick,
		Responded:   record.responded,
	}, nil
}

// DisableProvider stops a provider from starting or answering authorizations
// while leaving already consumed records untouched.
func (g *OidcIssuerFallbackGuard) DisableProvider(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	provider, exists := g.providers[id]
	if !exists {
		return ErrProviderUnknown
	}
	provider.disabled = true
	return nil
}

type providerSnapshot struct {
	ID          string   `json:"id"`
	TokenOrigin string   `json:"token_origin"`
	Callbacks   []string `json:"callbacks"`
	Disabled    bool     `json:"disabled"`
	Begins      int      `json:"begins"`
	Accepted    int      `json:"accepted"`
	Rejected    int      `json:"rejected"`
	Expired     int      `json:"expired"`
}

type pendingSnapshot struct {
	ProviderID  string `json:"provider_id"`
	State       string `json:"state"`
	RedirectURI string `json:"redirect_uri"`
	TokenOrigin string `json:"token_origin"`
	IssuedTick  int64  `json:"issued_tick"`
	Responded   bool   `json:"responded"`
	Issuer      string `json:"issuer"`
	Code        string `json:"code"`
}

type stateSnapshot struct {
	State      string `json:"state"`
	ProviderID string `json:"provider_id"`
}

type guardSnapshot struct {
	Version   int                `json:"version"`
	Providers []providerSnapshot `json:"providers"`
	Pending   []pendingSnapshot  `json:"pending"`
	Consumed  []stateSnapshot    `json:"consumed"`
	Expired   []stateSnapshot    `json:"expired"`
}

// Snapshot serializes providers, pending records, consumed states, disabled
// markers and counters.
func (g *OidcIssuerFallbackGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	snapshot := guardSnapshot{
		Version:   snapshotVersion,
		Providers: make([]providerSnapshot, 0, len(g.providerIDs)),
		Pending:   make([]pendingSnapshot, 0, len(g.pending)),
		Consumed:  make([]stateSnapshot, 0, len(g.consumed)),
		Expired:   make([]stateSnapshot, 0, len(g.expired)),
	}

	for _, id := range g.providerIDs {
		provider := g.providers[id]
		if provider == nil {
			continue
		}
		callbacks := make([]string, 0, len(provider.callbacks))
		for callback := range provider.callbacks {
			callbacks = append(callbacks, callback)
		}
		sort.Strings(callbacks)
		snapshot.Providers = append(snapshot.Providers, providerSnapshot{
			ID:          provider.id,
			TokenOrigin: provider.tokenOrigin,
			Callbacks:   callbacks,
			Disabled:    provider.disabled,
			Begins:      provider.begins,
			Accepted:    provider.accepted,
			Rejected:    provider.rejected,
			Expired:     provider.expired,
		})
	}
	for _, record := range g.pending {
		snapshot.Pending = append(snapshot.Pending, pendingSnapshot{
			ProviderID:  record.providerID,
			State:       record.state,
			RedirectURI: record.redirectURI,
			TokenOrigin: record.tokenOrigin,
			IssuedTick:  record.issuedTick,
			Responded:   record.responded,
			Issuer:      record.issuer,
			Code:        record.code,
		})
	}
	for _, record := range g.consumed {
		snapshot.Consumed = append(snapshot.Consumed, stateSnapshot{
			State:      record.state,
			ProviderID: record.providerID,
		})
	}
	for _, record := range g.expired {
		snapshot.Expired = append(snapshot.Expired, stateSnapshot{
			State:      record.state,
			ProviderID: record.providerID,
		})
	}
	sort.Slice(snapshot.Pending, func(i, j int) bool {
		return snapshot.Pending[i].State < snapshot.Pending[j].State
	})
	sort.Slice(snapshot.Consumed, func(i, j int) bool {
		return snapshot.Consumed[i].State < snapshot.Consumed[j].State
	})
	sort.Slice(snapshot.Expired, func(i, j int) bool {
		return snapshot.Expired[i].State < snapshot.Expired[j].State
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the guard state with the snapshot content.
func (g *OidcIssuerFallbackGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var snapshot guardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}

	providers := make(map[string]*providerRecord, len(snapshot.Providers))
	providerIDs := make([]string, 0, len(snapshot.Providers))
	for _, saved := range snapshot.Providers {
		if isBlank(saved.ID) || !validAbsoluteOrigin(saved.TokenOrigin) || len(saved.Callbacks) == 0 {
			return ErrInvalidSnapshot
		}
		if _, exists := providers[saved.ID]; exists {
			return ErrInvalidSnapshot
		}
		if saved.Begins < 0 || saved.Accepted < 0 || saved.Rejected < 0 || saved.Expired < 0 {
			return ErrInvalidSnapshot
		}
		callbackSet := make(map[string]struct{}, len(saved.Callbacks))
		for _, callback := range saved.Callbacks {
			if isBlank(callback) {
				return ErrInvalidSnapshot
			}
			callbackSet[callback] = struct{}{}
		}
		providers[saved.ID] = &providerRecord{
			id:          saved.ID,
			tokenOrigin: saved.TokenOrigin,
			callbacks:   callbackSet,
			disabled:    saved.Disabled,
			begins:      saved.Begins,
			accepted:    saved.Accepted,
			rejected:    saved.Rejected,
			expired:     saved.Expired,
		}
		providerIDs = append(providerIDs, saved.ID)
	}

	seenStates := make(map[string]struct{}, len(snapshot.Pending)+len(snapshot.Consumed)+len(snapshot.Expired))
	pending := make(map[string]*pendingRecord, len(snapshot.Pending))
	for _, saved := range snapshot.Pending {
		if isBlank(saved.State) || isBlank(saved.RedirectURI) {
			return ErrInvalidSnapshot
		}
		if _, duplicate := seenStates[saved.State]; duplicate {
			return ErrInvalidSnapshot
		}
		provider, exists := providers[saved.ProviderID]
		if !exists || saved.TokenOrigin != provider.tokenOrigin {
			return ErrInvalidSnapshot
		}
		if saved.Responded {
			if isBlank(saved.Issuer) || saved.Issuer != provider.id {
				return ErrInvalidSnapshot
			}
		} else if saved.Issuer != "" || saved.Code != "" {
			return ErrInvalidSnapshot
		}
		seenStates[saved.State] = struct{}{}
		pending[saved.State] = &pendingRecord{
			providerID:  saved.ProviderID,
			state:       saved.State,
			redirectURI: saved.RedirectURI,
			tokenOrigin: saved.TokenOrigin,
			issuedTick:  saved.IssuedTick,
			responded:   saved.Responded,
			issuer:      saved.Issuer,
			code:        saved.Code,
		}
	}

	consumed := make(map[string]stateRecord, len(snapshot.Consumed))
	for _, saved := range snapshot.Consumed {
		if isBlank(saved.State) {
			return ErrInvalidSnapshot
		}
		if _, duplicate := seenStates[saved.State]; duplicate {
			return ErrInvalidSnapshot
		}
		if _, exists := providers[saved.ProviderID]; !exists {
			return ErrInvalidSnapshot
		}
		seenStates[saved.State] = struct{}{}
		consumed[saved.State] = stateRecord{state: saved.State, providerID: saved.ProviderID}
	}

	expired := make(map[string]stateRecord, len(snapshot.Expired))
	for _, saved := range snapshot.Expired {
		if isBlank(saved.State) {
			return ErrInvalidSnapshot
		}
		if _, duplicate := seenStates[saved.State]; duplicate {
			return ErrInvalidSnapshot
		}
		if _, exists := providers[saved.ProviderID]; !exists {
			return ErrInvalidSnapshot
		}
		seenStates[saved.State] = struct{}{}
		expired[saved.State] = stateRecord{state: saved.State, providerID: saved.ProviderID}
	}

	var begins, expiredCount int
	for _, provider := range providers {
		begins += provider.begins
		expiredCount += provider.expired
	}
	if begins != len(pending)+len(consumed)+len(expired) {
		return ErrInvalidSnapshot
	}
	if expiredCount != len(expired) {
		return ErrInvalidSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.providers = providers
	g.providerIDs = providerIDs
	g.pending = pending
	g.consumed = consumed
	g.expired = expired
	return nil
}

// Stats summarizes providers and authorization records.
func (g *OidcIssuerFallbackGuard) Stats() GuardStats {
	g.mu.RLock()
	defer g.mu.RUnlock()

	stats := GuardStats{
		Providers:   len(g.providerIDs),
		Pending:     len(g.pending),
		Consumed:    len(g.consumed),
		Expired:     len(g.expired),
		PerProvider: make([]ProviderStat, 0, len(g.providerIDs)),
	}
	for _, id := range g.providerIDs {
		provider := g.providers[id]
		if provider == nil {
			continue
		}
		if provider.disabled {
			stats.Disabled++
		}
		stats.Begins += provider.begins
		stats.Accepted += provider.accepted
		stats.Rejected += provider.rejected
		stats.PerProvider = append(stats.PerProvider, ProviderStat{
			ProviderID: provider.id,
			Begins:     provider.begins,
			Accepted:   provider.accepted,
			Rejected:   provider.rejected,
			Expired:    provider.expired,
			Disabled:   provider.disabled,
		})
	}
	return stats
}

func (g *OidcIssuerFallbackGuard) rejectCallbackLocked(providerID string) {
	if provider, exists := g.providers[providerID]; exists {
		provider.rejected++
	}
}

func (g *OidcIssuerFallbackGuard) expireRecordLocked(record *pendingRecord) {
	if _, exists := g.pending[record.state]; !exists {
		return
	}
	delete(g.pending, record.state)
	g.expired[record.state] = stateRecord{state: record.state, providerID: record.providerID}
	if provider, exists := g.providers[record.providerID]; exists {
		provider.expired++
	}
}

func (g *OidcIssuerFallbackGuard) expirePendingLocked(tick int64) int {
	count := 0
	for _, record := range g.pending {
		if responseExpired(record.issuedTick, tick, g.skewTicks) {
			g.expireRecordLocked(record)
			count++
		}
	}
	return count
}
