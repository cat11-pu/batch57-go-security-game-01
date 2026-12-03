package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	overlapTicks int64
}

// NewOAuthExchangeOriginOwner creates an owner that accepts a rotated old
// origin only for the overlap window named by the rotation.
func NewOAuthExchangeOriginOwner(overlapTicks int64) *OAuthExchangeOriginOwner {
	return &OAuthExchangeOriginOwner{overlapTicks: overlapTicks}
}

// RegisterOrigin records the token endpoint origin of a provider. The origin
// stays effective until the logical tick passes notAfter.
func (o *OAuthExchangeOriginOwner) RegisterOrigin(providerID, origin string, notAfter int64) error {
	return errNotImplemented
}

// RotateOrigin replaces the current origin of a provider and keeps the old
// origin available until overlapUntil.
func (o *OAuthExchangeOriginOwner) RotateOrigin(providerID, oldOrigin, newOrigin string, overlapUntil int64) error {
	return errNotImplemented
}

// Begin starts an authorization exchange and locks the provider's current
// origin into the exchange.
func (o *OAuthExchangeOriginOwner) Begin(providerID string, tick int64) (Exchange, error) {
	return Exchange{}, errNotImplemented
}

// Redeem finishes an exchange when the presented origin matches the locked
// origin or one of the provider's currently available origins.
func (o *OAuthExchangeOriginOwner) Redeem(providerID, origin, code string, tick int64) (Grant, error) {
	return Grant{}, errNotImplemented
}

// Expire scans registered origins and exchange snapshots at the logical tick
// and returns the number of providers whose origin availability changed.
func (o *OAuthExchangeOriginOwner) Expire(tick int64) int {
	return 0
}

// DisableProvider switches a provider off. Repeated calls are idempotent.
func (o *OAuthExchangeOriginOwner) DisableProvider(providerID string) error {
	return errNotImplemented
}

// GetOrigin reports the registered origin ownership of a provider.
func (o *OAuthExchangeOriginOwner) GetOrigin(providerID string) (OriginView, error) {
	return OriginView{}, errNotImplemented
}

// Snapshot serializes origins, overlap windows, disabled markers and exchange
// states.
func (o *OAuthExchangeOriginOwner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the owner state with the snapshot content.
func (o *OAuthExchangeOriginOwner) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes providers and exchange states.
func (o *OAuthExchangeOriginOwner) Stats() OwnerStats {
	return OwnerStats{}
}
