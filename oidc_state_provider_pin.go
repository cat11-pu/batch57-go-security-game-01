package task

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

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
	mu        sync.RWMutex
	ttlTicks  int
	maxStates int
	states    map[string]Binding
	expired   int
}

// NewOidcStateProviderPin creates a pin registry with a liveness window in
// logical ticks and a hard ceiling on the number of registered states.
func NewOidcStateProviderPin(ttlTicks int, maxStates int) *OidcStateProviderPin {
	return &OidcStateProviderPin{
		ttlTicks:  ttlTicks,
		maxStates: maxStates,
		states:    make(map[string]Binding),
	}
}

// Issue creates a fresh state string bound to one provider, browser session
// and callback address, and records the logical tick it was issued at.
func (p *OidcStateProviderPin) Issue(providerID, browserID, redirectURI string, tick int64) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.states) >= p.maxStates {
		return "", ErrStateLimit
	}

	for attempt := 0; attempt < 16; attempt++ {
		var raw [32]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", err
		}
		state := hex.EncodeToString(raw[:])
		if _, exists := p.states[state]; exists {
			continue
		}

		binding := Binding{
			State:       state,
			ProviderID:  providerID,
			BrowserID:   browserID,
			RedirectURI: redirectURI,
			IssuedAt:    tick,
			ExpiresAt:   tick + int64(p.ttlTicks),
		}
		p.states[state] = binding
		return state, nil
	}
	return "", errors.New("cannot generate a unique state")
}

// Consume accepts a callback for the state string once, provided the provider
// and browser match the binding recorded at issue time.
func (p *OidcStateProviderPin) Consume(state, providerID, browserID string, tick int64) (Binding, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	binding, ok := p.states[state]
	if !ok {
		return Binding{}, ErrStateUnknown
	}
	if binding.Consumed {
		return Binding{}, ErrStateConsumed
	}
	if tick >= binding.ExpiresAt {
		return Binding{}, ErrStateExpired
	}
	if binding.ProviderID != providerID {
		return Binding{}, ErrProviderMismatch
	}
	if binding.BrowserID != browserID {
		return Binding{}, ErrBrowserMismatch
	}

	binding.Consumed = true
	p.states[state] = binding
	return binding, nil
}

// Peek reports the binding of a state string without consuming it.
func (p *OidcStateProviderPin) Peek(state string) (Binding, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	binding, ok := p.states[state]
	if !ok {
		return Binding{}, ErrStateUnknown
	}
	return binding, nil
}

// CheckRedirect validates a callback address against the address recorded when
// the state string was issued.
func (p *OidcStateProviderPin) CheckRedirect(state, redirectURI string) error {
	p.mu.RLock()
	defer p.mu.RUnlock()

	binding, ok := p.states[state]
	if !ok {
		return ErrStateUnknown
	}
	if binding.Consumed {
		return ErrStateConsumed
	}
	if binding.RedirectURI != redirectURI {
		return ErrCallbackMismatch
	}
	return nil
}

// Expire sweeps the states whose liveness window has passed and returns how
// many states were removed.
func (p *OidcStateProviderPin) Expire(tick int64) int {
	p.mu.Lock()
	defer p.mu.Unlock()

	expired := 0
	for state, binding := range p.states {
		if binding.Consumed || tick < binding.ExpiresAt {
			continue
		}
		delete(p.states, state)
		expired++
	}
	p.expired += expired
	return expired
}

// RevokeBrowser removes every unconsumed state of one browser session and
// returns how many states were removed.
func (p *OidcStateProviderPin) RevokeBrowser(browserID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()

	revoked := 0
	for state, binding := range p.states {
		if binding.Consumed || binding.BrowserID != browserID {
			continue
		}
		delete(p.states, state)
		revoked++
	}
	return revoked
}

// Count reports how many states are currently registered.
func (p *OidcStateProviderPin) Count() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.states)
}

// Stats summarizes registered states by consumption and expiry.
func (p *OidcStateProviderPin) Stats() PinStats {
	p.mu.RLock()
	defer p.mu.RUnlock()

	stats := PinStats{States: len(p.states), Expired: p.expired}
	for _, binding := range p.states {
		if binding.Consumed {
			stats.Consumed++
		} else {
			stats.Pending++
		}
	}
	return stats
}

const snapshotVersion = 1

type statePinSnapshot struct {
	Version   int       `json:"version"`
	TTLTicks  int       `json:"ttl_ticks"`
	MaxStates int       `json:"max_states"`
	Expired   int       `json:"expired"`
	States    []Binding `json:"states"`
}

// Snapshot serializes the bindings, consumption marks, issue ticks and the
// registry policy of the pin.
func (p *OidcStateProviderPin) Snapshot() ([]byte, error) {
	p.mu.RLock()
	snapshot := statePinSnapshot{
		Version:   snapshotVersion,
		TTLTicks:  p.ttlTicks,
		MaxStates: p.maxStates,
		Expired:   p.expired,
		States:    make([]Binding, 0, len(p.states)),
	}
	for _, binding := range p.states {
		snapshot.States = append(snapshot.States, binding)
	}
	p.mu.RUnlock()

	sort.Slice(snapshot.States, func(i, j int) bool {
		return snapshot.States[i].State < snapshot.States[j].State
	})
	return json.Marshal(snapshot)
}

// Restore replaces the pin state with the snapshot content.
func (p *OidcStateProviderPin) Restore(data []byte) error {
	var snapshot statePinSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion ||
		snapshot.Expired < 0 ||
		snapshot.MaxStates < 0 ||
		len(snapshot.States) > snapshot.MaxStates {
		return ErrInvalidSnapshot
	}

	states := make(map[string]Binding, len(snapshot.States))
	for _, binding := range snapshot.States {
		if binding.State == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := states[binding.State]; exists {
			return ErrInvalidSnapshot
		}
		if binding.ExpiresAt != binding.IssuedAt+int64(snapshot.TTLTicks) {
			return ErrInvalidSnapshot
		}
		states[binding.State] = binding
	}

	p.mu.Lock()
	p.ttlTicks = snapshot.TTLTicks
	p.maxStates = snapshot.MaxStates
	p.states = states
	p.expired = snapshot.Expired
	p.mu.Unlock()
	return nil
}
