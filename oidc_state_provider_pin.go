package task

import "errors"

// errNotImplemented is returned by every entry point until the binding,
// consumption and expiry behaviour of the state registry is implemented.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrStateUnknown reports a state string that is not registered, for
	// example one that was never issued or was already swept or revoked.
	ErrStateUnknown = errors.New("state is unknown")
	// ErrStateExpired reports a state string whose liveness window has passed.
	ErrStateExpired = errors.New("state has expired")
	// ErrProviderMismatch reports a callback that names a provider other than
	// the one recorded when the state was issued.
	ErrProviderMismatch = errors.New("provider does not match the issued state")
	// ErrBrowserMismatch reports a callback that arrives from a browser other
	// than the one recorded when the state was issued.
	ErrBrowserMismatch = errors.New("browser does not match the issued state")
	// ErrCallbackMismatch reports a callback address other than the one
	// recorded when the state was issued.
	ErrCallbackMismatch = errors.New("callback address does not match the issued state")
	// ErrStateConsumed reports a state string that has already been consumed.
	ErrStateConsumed = errors.New("state has already been consumed")
	// ErrStateLimit reports that the registry already holds the maximum
	// number of states.
	ErrStateLimit = errors.New("state registry limit reached")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid state pin snapshot")
)

// Binding is the record carried by one issued state string: the provider,
// browser session and callback address it is pinned to, when it was issued,
// when it expires and whether it has been consumed.
type Binding struct {
	State       string
	ProviderID  string
	BrowserID   string
	RedirectURI string
	IssuedAt    int64
	ExpiresAt   int64
	Consumed    bool
}

// PinStats summarizes the state registry of one pin.
type PinStats struct {
	States   int
	Pending  int
	Consumed int
	Expired  int
}

// OidcStateProviderPin issues one-shot state strings that are pinned to a
// provider, a browser session and a callback address, and validates callbacks
// against those bindings.
type OidcStateProviderPin struct {
	ttlTicks  int
	maxStates int
}

// NewOidcStateProviderPin creates a pin registry with a liveness window in
// logical ticks and a hard ceiling on the number of registered states.
func NewOidcStateProviderPin(ttlTicks int, maxStates int) *OidcStateProviderPin {
	return &OidcStateProviderPin{ttlTicks: ttlTicks, maxStates: maxStates}
}

// Issue creates a fresh state string bound to one provider, browser session
// and callback address, and records the logical tick it was issued at.
func (p *OidcStateProviderPin) Issue(providerID, browserID, redirectURI string, tick int64) (string, error) {
	return "", errNotImplemented
}

// Consume accepts a callback for the state string once, provided the provider
// and browser match the binding recorded at issue time.
func (p *OidcStateProviderPin) Consume(state, providerID, browserID string, tick int64) (Binding, error) {
	return Binding{}, errNotImplemented
}

// Peek reports the binding of a state string without consuming it.
func (p *OidcStateProviderPin) Peek(state string) (Binding, error) {
	return Binding{}, errNotImplemented
}

// CheckRedirect validates a callback address against the address recorded when
// the state string was issued.
func (p *OidcStateProviderPin) CheckRedirect(state, redirectURI string) error {
	return errNotImplemented
}

// Expire sweeps the states whose liveness window has passed and returns how
// many states were removed.
func (p *OidcStateProviderPin) Expire(tick int64) int {
	return 0
}

// RevokeBrowser removes every unconsumed state of one browser session and
// returns how many states were removed.
func (p *OidcStateProviderPin) RevokeBrowser(browserID string) int {
	return 0
}

// Count reports how many states are currently registered.
func (p *OidcStateProviderPin) Count() int {
	return 0
}

// Stats summarizes registered states by consumption and expiry.
func (p *OidcStateProviderPin) Stats() PinStats {
	return PinStats{}
}

// Snapshot serializes the bindings, consumption marks, issue ticks and the
// registry policy of the pin.
func (p *OidcStateProviderPin) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the pin state with the snapshot content.
func (p *OidcStateProviderPin) Restore(data []byte) error {
	return errNotImplemented
}
