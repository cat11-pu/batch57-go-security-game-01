package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

var (
	// ErrProviderUnknown reports a provider identifier that was never registered.
	ErrProviderUnknown = errors.New("token endpoint provider is unknown")
	// ErrOriginNotOwned reports an origin that the provider does not own.
	ErrOriginNotOwned = errors.New("origin is not owned by the provider")
	// ErrOriginExpired reports an origin whose availability window has ended.
	ErrOriginExpired = errors.New("origin is no longer available")
	// ErrOriginAmbiguous reports a provider that already registered an origin.
	ErrOriginAmbiguous = errors.New("origin is already registered")
	// ErrProviderDisabled reports a provider whose exchange is switched off.
	ErrProviderDisabled = errors.New("provider is disabled")
	// ErrExchangeDenied reports an authorization code that was already consumed.
	ErrExchangeDenied = errors.New("exchange has already been completed")
	// ErrStateUnknown reports an authorization code that no provider issued.
	ErrStateUnknown = errors.New("authorization code is unknown")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid owner snapshot")
)

// Exchange states. An exchange starts pending and ends consumed; a consumed
// exchange never becomes pending again.
const (
	ExchangePending  = "pending"
	ExchangeConsumed = "consumed"
)

// Exchange is one authorization exchange started by a provider. The code is
// what the token endpoint presents later at redemption time.
type Exchange struct {
	ProviderID string
	Code       string
	Origin     string
	Issued     int64
	State      string
}

// Grant is the result of a successful redemption at a token endpoint origin.
type Grant struct {
	ProviderID string
	Code       string
	Origin     string
	Issued     int64
	RedeemedAt int64
}

// OriginView is the ownership view of one provider's token endpoint origins.
type OriginView struct {
	ProviderID   string
	Current      string
	Previous     string
	OverlapUntil int64
	NotAfter     int64
	HasPrevious  bool
	Disabled     bool
	Effective    bool
}

// OwnerStats summarizes the providers and exchanges held by one owner.
type OwnerStats struct {
	Providers int
	Disabled  int
	Overlap   int
	Expired   int
	Pending   int
	Consumed  int
}

// OAuthExchangeOriginOwner registers the token endpoint origin of each
// provider, locks the origin when an exchange begins and compares origins
// exactly when the exchange is redeemed.
type OAuthExchangeOriginOwner struct {
	mu           sync.RWMutex
	overlapTicks int64
	providers    map[string]*providerState
	exchanges    map[string]*exchangeState
	lastTick     int64
}

type providerState struct {
	ID             string
	Current        string
	Previous       string
	OverlapUntil   int64
	OverlapRetired bool
	NotAfter       int64
	OriginExpired  bool
	Disabled       bool
}

type exchangeState struct {
	Code       string
	ProviderID string
	Origin     string
	Issued     int64
	State      string
}

type snapshotPayload struct {
	Version      int                       `json:"version"`
	OverlapTicks int64                     `json:"overlap_ticks"`
	LastTick     int64                     `json:"last_tick"`
	Providers    map[string]*providerState `json:"providers"`
	Exchanges    map[string]*exchangeState `json:"exchanges"`
}

// NewOAuthExchangeOriginOwner creates an owner that accepts a rotated old
// origin only for the overlap window named by the rotation.
func NewOAuthExchangeOriginOwner(overlapTicks int64) *OAuthExchangeOriginOwner {
	return &OAuthExchangeOriginOwner{
		overlapTicks: overlapTicks,
		providers:    make(map[string]*providerState),
		exchanges:    make(map[string]*exchangeState),
	}
}

// normalizeOrigin keeps only the scheme, host and port of an origin. The
// scheme and host are lowercased and a scheme default port is filled in when
// the origin omits one. Paths and query strings never take part in ownership.
func normalizeOrigin(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", ErrOriginNotOwned
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", ErrOriginNotOwned
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", ErrOriginNotOwned
	}
	port := parsed.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	if _, err := strconv.Atoi(port); err != nil {
		return "", ErrOriginNotOwned
	}
	return scheme + "://" + host + ":" + port, nil
}

// sweepLocked materializes origin availability transitions at the logical
// tick. It returns the number of providers whose availability changes during
// this sweep, so the same provider is never counted twice at the same tick.
func (o *OAuthExchangeOriginOwner) sweepLocked(tick int64) int {
	if tick < o.lastTick {
		o.lastTick = tick
	}
	affected := 0
	for _, provider := range o.providers {
		if !provider.OriginExpired && provider.NotAfter > 0 && tick > provider.NotAfter {
			provider.OriginExpired = true
			affected++
		}
		if provider.HasPrevious() && !provider.OverlapRetired && tick >= provider.OverlapUntil {
			provider.OverlapRetired = true
			if !provider.OriginExpired {
				affected++
			}
		}
	}
	o.lastTick = tick
	return affected
}

func (p *providerState) HasPrevious() bool {
	return p.Previous != ""
}

func (p *providerState) currentAvailable(tick int64) bool {
	return !p.OriginExpired && (p.NotAfter == 0 || tick <= p.NotAfter)
}

func (p *providerState) previousAvailable(tick int64) bool {
	return p.HasPrevious() && !p.OverlapRetired && tick < p.OverlapUntil
}

func (o *OAuthExchangeOriginOwner) newCodeLocked() string {
	for {
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err != nil {
			panic(err)
		}
		code := hex.EncodeToString(buf[:])
		if _, exists := o.exchanges[code]; !exists {
			return code
		}
	}
}

// RegisterOrigin records the token endpoint origin of a provider. The origin
// stays effective until the logical tick passes notAfter.
func (o *OAuthExchangeOriginOwner) RegisterOrigin(providerID, origin string, notAfter int64) error {
	if strings.TrimSpace(providerID) == "" {
		return ErrProviderUnknown
	}
	normalized, err := normalizeOrigin(origin)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, exists := o.providers[providerID]; exists {
		return ErrOriginAmbiguous
	}
	o.providers[providerID] = &providerState{
		ID:       providerID,
		Current:  normalized,
		NotAfter: notAfter,
	}
	return nil
}

// RotateOrigin replaces the current origin of a provider and keeps the old
// origin available until overlapUntil.
func (o *OAuthExchangeOriginOwner) RotateOrigin(providerID, oldOrigin, newOrigin string, overlapUntil int64) error {
	normalizedOld, err := normalizeOrigin(oldOrigin)
	if err != nil {
		return ErrOriginNotOwned
	}
	normalizedNew, err := normalizeOrigin(newOrigin)
	if err != nil {
		return ErrOriginNotOwned
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	provider, exists := o.providers[providerID]
	if !exists {
		return ErrProviderUnknown
	}
	if provider.Disabled {
		return ErrProviderDisabled
	}
	if provider.Current != normalizedOld {
		return ErrOriginNotOwned
	}
	provider.Current = normalizedNew
	provider.Previous = normalizedOld
	provider.OverlapUntil = overlapUntil
	provider.OverlapRetired = false
	return nil
}

// Begin starts an authorization exchange and locks the provider's current
// origin into the exchange.
func (o *OAuthExchangeOriginOwner) Begin(providerID string, tick int64) (Exchange, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	provider, exists := o.providers[providerID]
	if !exists {
		return Exchange{}, ErrProviderUnknown
	}
	if provider.Disabled {
		return Exchange{}, ErrProviderDisabled
	}
	o.sweepLocked(tick)
	if !provider.currentAvailable(tick) {
		return Exchange{}, ErrOriginExpired
	}
	code := o.newCodeLocked()
	state := &exchangeState{
		Code:       code,
		ProviderID: providerID,
		Origin:     provider.Current,
		Issued:     tick,
		State:      ExchangePending,
	}
	o.exchanges[code] = state
	return Exchange{
		ProviderID: providerID,
		Code:       code,
		Origin:     state.Origin,
		Issued:     tick,
		State:      ExchangePending,
	}, nil
}

// Redeem finishes an exchange when the presented origin matches the locked
// origin or one of the provider's currently available origins.
func (o *OAuthExchangeOriginOwner) Redeem(providerID, origin, code string, tick int64) (Grant, error) {
	normalized, err := normalizeOrigin(origin)
	if err != nil {
		return Grant{}, ErrOriginNotOwned
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	provider, exists := o.providers[providerID]
	if !exists {
		return Grant{}, ErrProviderUnknown
	}
	if provider.Disabled {
		return Grant{}, ErrProviderDisabled
	}
	exchange, exists := o.exchanges[code]
	if !exists || exchange.ProviderID != providerID {
		return Grant{}, ErrStateUnknown
	}
	if exchange.State == ExchangeConsumed {
		return Grant{}, ErrExchangeDenied
	}
	o.sweepLocked(tick)
	matched := false
	if normalized == exchange.Origin && normalized != provider.Current {
		// The exchange locked this origin before a rotation. A later rotation
		// can never invalidate a locked snapshot, including a retired overlap
		// origin or an origin replaced by several subsequent rotations.
		matched = true
	} else if provider.currentAvailable(tick) && normalized == provider.Current {
		matched = true
	} else if provider.previousAvailable(tick) && normalized == provider.Previous {
		matched = true
	}
	if !matched {
		if provider.HasPrevious() && normalized == provider.Previous {
			return Grant{}, ErrOriginExpired
		}
		if provider.OriginExpired && normalized == provider.Current {
			return Grant{}, ErrOriginExpired
		}
		return Grant{}, ErrOriginNotOwned
	}
	exchange.State = ExchangeConsumed
	return Grant{
		ProviderID: providerID,
		Code:       code,
		Origin:     exchange.Origin,
		Issued:     exchange.Issued,
		RedeemedAt: tick,
	}, nil
}

// Expire scans registered origins and exchange snapshots at the logical tick
// and returns the number of providers whose origin availability changed.
func (o *OAuthExchangeOriginOwner) Expire(tick int64) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.sweepLocked(tick)
}

// DisableProvider switches a provider off. Repeated calls are idempotent.
func (o *OAuthExchangeOriginOwner) DisableProvider(providerID string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	provider, exists := o.providers[providerID]
	if !exists {
		return ErrProviderUnknown
	}
	provider.Disabled = true
	return nil
}

// GetOrigin reports the registered origin ownership of a provider.
func (o *OAuthExchangeOriginOwner) GetOrigin(providerID string) (OriginView, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	provider, exists := o.providers[providerID]
	if !exists {
		return OriginView{}, ErrProviderUnknown
	}
	view := OriginView{
		ProviderID:   providerID,
		Current:      provider.Current,
		OverlapUntil: provider.OverlapUntil,
		NotAfter:     provider.NotAfter,
		HasPrevious:  provider.HasPrevious() && !provider.OverlapRetired,
		Disabled:     provider.Disabled,
		Effective:    !provider.Disabled && !provider.OriginExpired,
	}
	if view.HasPrevious {
		view.Previous = provider.Previous
	}
	return view, nil
}

// Snapshot serializes origins, overlap windows, disabled markers and exchange
// states.
func (o *OAuthExchangeOriginOwner) Snapshot() ([]byte, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	providers := make(map[string]*providerState, len(o.providers))
	for id, provider := range o.providers {
		copy := *provider
		providers[id] = &copy
	}
	exchanges := make(map[string]*exchangeState, len(o.exchanges))
	for code, exchange := range o.exchanges {
		copy := *exchange
		exchanges[code] = &copy
	}
	payload := snapshotPayload{
		Version:      1,
		OverlapTicks: o.overlapTicks,
		LastTick:     o.lastTick,
		Providers:    providers,
		Exchanges:    exchanges,
	}
	return json.Marshal(payload)
}

// Restore replaces the owner state with the snapshot content.
func (o *OAuthExchangeOriginOwner) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Version != 1 || payload.Providers == nil || payload.Exchanges == nil {
		return ErrInvalidSnapshot
	}
	providers := make(map[string]*providerState, len(payload.Providers))
	for id, provider := range payload.Providers {
		if id == "" || provider == nil || provider.ID != id || provider.Current == "" {
			return ErrInvalidSnapshot
		}
		copy := *provider
		providers[id] = &copy
	}
	exchanges := make(map[string]*exchangeState, len(payload.Exchanges))
	for code, exchange := range payload.Exchanges {
		if code == "" || exchange == nil || exchange.Code != code {
			return ErrInvalidSnapshot
		}
		if _, ok := providers[exchange.ProviderID]; !ok {
			return ErrInvalidSnapshot
		}
		if exchange.State != ExchangePending && exchange.State != ExchangeConsumed {
			return ErrInvalidSnapshot
		}
		if exchange.Origin == "" {
			return ErrInvalidSnapshot
		}
		copy := *exchange
		exchanges[code] = &copy
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.overlapTicks = payload.OverlapTicks
	o.lastTick = payload.LastTick
	o.providers = providers
	o.exchanges = exchanges
	return nil
}

// Stats summarizes providers and exchange states.
func (o *OAuthExchangeOriginOwner) Stats() OwnerStats {
	o.mu.RLock()
	defer o.mu.RUnlock()
	stats := OwnerStats{
		Providers: len(o.providers),
	}
	for _, provider := range o.providers {
		if provider.Disabled {
			stats.Disabled++
		}
		if provider.HasPrevious() && !provider.OverlapRetired {
			stats.Overlap++
		}
		if provider.OriginExpired {
			stats.Expired++
		}
	}
	for _, exchange := range o.exchanges {
		switch exchange.State {
		case ExchangePending:
			stats.Pending++
		case ExchangeConsumed:
			stats.Consumed++
		}
	}
	return stats
}
