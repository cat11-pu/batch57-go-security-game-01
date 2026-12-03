package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-16"
)

const (
	issuerA   = "https://idp-a.example"
	issuerB   = "https://idp-b.example"
	issuerC   = "https://idp-c.example"
	tokenA    = "https://idp-a.example/oauth/token"
	tokenB    = "https://idp-b.example/oauth/token"
	tokenC    = "https://idp-c.example/oauth/token"
	callbackA = "https://idp-a.example/callback"
	callbackB = "https://idp-b.example/callback"
	callbackC = "https://idp-c.example/callback"
)

func newGuard(t *testing.T, maxPending, skewTicks int) *impl.OidcIssuerFallbackGuard {
	t.Helper()
	g := impl.NewOidcIssuerFallbackGuard(maxPending, skewTicks)
	if g == nil {
		t.Fatal("NewOidcIssuerFallbackGuard returned nil")
	}
	return g
}

func mustRegister(t *testing.T, g *impl.OidcIssuerFallbackGuard, id, tokenOrigin string, callbacks ...string) {
	t.Helper()
	if err := g.RegisterProvider(id, tokenOrigin, callbacks); err != nil {
		t.Fatalf("RegisterProvider(%q, %q, %v) failed: %v", id, tokenOrigin, callbacks, err)
	}
}

func mustBegin(t *testing.T, g *impl.OidcIssuerFallbackGuard, providerID, state, redirectURI string, tick int64) {
	t.Helper()
	if err := g.Begin(providerID, state, redirectURI, tick); err != nil {
		t.Fatalf("Begin(%q, %q, %q, %d) failed: %v", providerID, state, redirectURI, tick, err)
	}
}

func mustCallback(t *testing.T, g *impl.OidcIssuerFallbackGuard, state, iss, code, redirectURI string, tick int64) {
	t.Helper()
	if err := g.Callback(state, iss, code, redirectURI, tick); err != nil {
		t.Fatalf("Callback(%q, %q, %q, %q, %d) failed: %v", state, iss, code, redirectURI, tick, err)
	}
}

func TestRegisterProviderRejectsInvalidRegistration(t *testing.T) {
	g := newGuard(t, 4, 10)
	if err := g.RegisterProvider("", tokenA, []string{callbackA}); !errors.Is(err, impl.ErrInvalidProvider) {
		t.Fatalf("RegisterProvider with a blank provider id = %v, want ErrInvalidProvider", err)
	}
	if err := g.RegisterProvider(issuerA, "idp-a.example/oauth/token", []string{callbackA}); !errors.Is(err, impl.ErrInvalidProvider) {
		t.Fatalf("RegisterProvider with a relative token origin = %v, want ErrInvalidProvider", err)
	}
	if err := g.RegisterProvider(issuerA, tokenA, nil); !errors.Is(err, impl.ErrInvalidProvider) {
		t.Fatalf("RegisterProvider with no callbacks = %v, want ErrInvalidProvider", err)
	}
	if err := g.RegisterProvider(issuerA, tokenA, []string{}); !errors.Is(err, impl.ErrInvalidProvider) {
		t.Fatalf("RegisterProvider with an empty callback list = %v, want ErrInvalidProvider", err)
	}
	if err := g.RegisterProvider(issuerA, tokenA, []string{""}); !errors.Is(err, impl.ErrInvalidProvider) {
		t.Fatalf("RegisterProvider with a blank callback address = %v, want ErrInvalidProvider", err)
	}
	if stats := g.Stats(); stats.Providers != 0 || len(stats.PerProvider) != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want no providers", stats)
	}
}

func TestRegisterProviderDuplicateKeepsOriginal(t *testing.T) {
	g := newGuard(t, 4, 10)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	if err := g.RegisterProvider(issuerA, "https://other.example/oauth/token", []string{"https://other.example/callback"}); !errors.Is(err, impl.ErrProviderExists) {
		t.Fatalf("duplicate registration = %v, want ErrProviderExists", err)
	}
	mustBegin(t, g, issuerA, "st-duplicate", callbackA, 100)
	mustCallback(t, g, "st-duplicate", issuerA, "code-1", callbackA, 101)
	grant, err := g.Exchange("st-duplicate", "code-1", 102)
	if err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	if grant.TokenOrigin != tokenA {
		t.Fatalf("Grant.TokenOrigin = %q, want the original record %q", grant.TokenOrigin, tokenA)
	}
	if stats := g.Stats(); stats.Providers != 1 {
		t.Fatalf("Stats after the duplicate registration = %+v, want one provider", stats)
	}
}

func TestBeginRejectsUnknownOrDisabledProvider(t *testing.T) {
	g := newGuard(t, 4, 10)
	if err := g.Begin(issuerA, "st-1", callbackA, 100); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("Begin on an unregistered provider = %v, want ErrProviderUnknown", err)
	}
	mustRegister(t, g, issuerA, tokenA, callbackA)
	if err := g.Begin(issuerA, "", callbackA, 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Begin with a blank state = %v, want ErrInvalidRequest", err)
	}
	if err := g.Begin(issuerA, "st-1", "", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Begin with a blank redirect address = %v, want ErrInvalidRequest", err)
	}
	if err := g.DisableProvider(issuerA); err != nil {
		t.Fatalf("DisableProvider failed: %v", err)
	}
	if err := g.Begin(issuerA, "st-2", callbackA, 101); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("Begin on a disabled provider = %v, want ErrProviderUnknown", err)
	}
	if err := g.DisableProvider(issuerB); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("DisableProvider on an unregistered provider = %v, want ErrProviderUnknown", err)
	}
	if stats := g.Stats(); stats.Providers != 1 || stats.Disabled != 1 {
		t.Fatalf("Stats after disabling = %+v, want one provider with one disabled", stats)
	}
}

func TestPendingReportsBoundRecord(t *testing.T) {
	g := newGuard(t, 4, 20)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustRegister(t, g, issuerB, tokenB, callbackB)
	mustBegin(t, g, issuerA, "st-1", callbackA, 100)
	view, err := g.Pending("st-1")
	if err != nil {
		t.Fatalf("Pending(st-1) failed: %v", err)
	}
	if view.ProviderID != issuerA || view.State != "st-1" || view.RedirectURI != callbackA || view.IssuedTick != 100 || view.Responded {
		t.Fatalf("Pending(st-1) = %+v, want the untouched provider A record", view)
	}
	if err := g.Begin(issuerB, "st-1", callbackB, 101); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("Begin reusing a live state = %v, want ErrStateExists", err)
	}
	view, err = g.Pending("st-1")
	if err != nil || view.ProviderID != issuerA || view.RedirectURI != callbackA {
		t.Fatalf("Pending(st-1) after the rejected begin = %+v, %v, want the original record", view, err)
	}
	if _, err := g.Pending("st-missing"); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("Pending on an unknown state = %v, want ErrStateUnknown", err)
	}
	if stats := g.Stats(); stats.Begins != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after the rejected duplicate begin = %+v, want one begin and one pending record", stats)
	}
}

func TestPendingLimitCleansExpiredFirst(t *testing.T) {
	g := newGuard(t, 1, 5)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustBegin(t, g, issuerA, "st-consumed", callbackA, 0)
	mustCallback(t, g, "st-consumed", issuerA, "code-0", callbackA, 1)
	if _, err := g.Exchange("st-consumed", "code-0", 2); err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	mustBegin(t, g, issuerA, "st-live", callbackA, 0)
	if err := g.Begin(issuerA, "st-next", callbackA, 0); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("Begin at the pending limit = %v, want ErrPendingLimit", err)
	}
	if err := g.Begin(issuerA, "st-next", callbackA, 10); err != nil {
		t.Fatalf("Begin after the expired record was cleaned = %v, want success", err)
	}
	if stats := g.Stats(); stats.Expired != 1 || stats.Pending != 1 || stats.Begins != 3 {
		t.Fatalf("Stats after the cleanup = %+v, want one expired, one pending and three begins", stats)
	}
	if err := g.Begin(issuerA, "st-live", callbackA, 20); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("Begin reusing an expired state = %v, want ErrStateExists", err)
	}
	if err := g.Begin(issuerA, "st-consumed", callbackA, 20); !errors.Is(err, impl.ErrStateExists) {
		t.Fatalf("Begin reusing a consumed state = %v, want ErrStateExists", err)
	}

	blocked := newGuard(t, 0, 5)
	mustRegister(t, blocked, issuerA, tokenA, callbackA)
	if err := blocked.Begin(issuerA, "st-blocked", callbackA, 0); !errors.Is(err, impl.ErrPendingLimit) {
		t.Fatalf("Begin with a zero pending capacity = %v, want ErrPendingLimit", err)
	}
}

func TestCallbackRequiresIssuer(t *testing.T) {
	g := newGuard(t, 4, 10)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustBegin(t, g, issuerA, "st-1", callbackA, 100)
	if err := g.Callback("st-1", "", "code-1", callbackA, 101); !errors.Is(err, impl.ErrIssuerMissing) {
		t.Fatalf("Callback without an issuer = %v, want ErrIssuerMissing", err)
	}
	view, err := g.Pending("st-1")
	if err != nil {
		t.Fatalf("Pending(st-1) after the rejected callback: %v", err)
	}
	if view.Responded || view.Issuer != "" {
		t.Fatalf("Pending(st-1) = %+v, want the record untouched by the missing issuer", view)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.Rejected != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after the missing issuer = %+v, want one rejection and the record kept", stats)
	}
	mustCallback(t, g, "st-1", issuerA, "code-1", callbackA, 102)
	if stats := g.Stats(); stats.Accepted != 1 || stats.Pending != 1 {
		t.Fatalf("Stats after the accepted response = %+v, want one accepted response", stats)
	}
}

func TestCallbackRejectsForeignIssuer(t *testing.T) {
	g := newGuard(t, 4, 10)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustRegister(t, g, issuerB, tokenB, callbackB)
	mustBegin(t, g, issuerA, "st-1", callbackA, 100)
	if err := g.Callback("st-1", issuerB, "code-1", callbackA, 101); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("Callback with the issuer of another provider = %v, want ErrIssuerMismatch", err)
	}
	if view, err := g.Pending("st-1"); err != nil || view.ProviderID != issuerA || view.Responded {
		t.Fatalf("Pending(st-1) = %+v, %v, want the record still bound to provider A and unanswered", view, err)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.Rejected != 1 {
		t.Fatalf("Stats after the foreign issuer = %+v, want one rejection", stats)
	}
}

func TestCallbackRejectsUnregisteredRedirect(t *testing.T) {
	g := newGuard(t, 4, 10)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustRegister(t, g, issuerB, tokenB, callbackB)
	mustBegin(t, g, issuerA, "st-1", callbackB, 100)
	if err := g.Callback("st-1", issuerA, "code-1", callbackB, 101); !errors.Is(err, impl.ErrCallbackMismatch) {
		t.Fatalf("Callback with an address registered only for another provider = %v, want ErrCallbackMismatch", err)
	}
	mustBegin(t, g, issuerA, "st-2", callbackA, 100)
	if err := g.Callback("st-2", issuerA, "code-2", "HTTPS://IDP-A.example/callback", 101); !errors.Is(err, impl.ErrCallbackMismatch) {
		t.Fatalf("Callback with a case-varied address = %v, want ErrCallbackMismatch", err)
	}
	if err := g.Callback("st-2", issuerA, "code-2", callbackA+"/", 101); !errors.Is(err, impl.ErrCallbackMismatch) {
		t.Fatalf("Callback with a trailing slash = %v, want ErrCallbackMismatch", err)
	}
	mustCallback(t, g, "st-2", issuerA, "code-2", callbackA, 102)
	if stats := g.Stats(); stats.Accepted != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats after the address checks = %+v, want three rejections and one acceptance", stats)
	}
}

func TestCallbackAcceptsThenRejectsReplay(t *testing.T) {
	g := newGuard(t, 4, 10)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustBegin(t, g, issuerA, "st-1", callbackA, 100)
	mustCallback(t, g, "st-1", issuerA, "code-1", callbackA, 101)
	view, err := g.Pending("st-1")
	if err != nil {
		t.Fatalf("Pending(st-1) after the accepted response: %v", err)
	}
	if !view.Responded || view.Issuer != issuerA {
		t.Fatalf("Pending(st-1) = %+v, want an accepted response from provider A", view)
	}
	if err := g.Callback("st-1", issuerA, "code-1", callbackA, 102); !errors.Is(err, impl.ErrStateUsed) {
		t.Fatalf("second Callback = %v, want ErrStateUsed", err)
	}
	if err := g.Callback("st-1", issuerB, "code-2", callbackB, 103); !errors.Is(err, impl.ErrStateUsed) {
		t.Fatalf("Callback from another provider after the first success = %v, want ErrStateUsed", err)
	}
	if stats := g.Stats(); stats.Accepted != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats after the replays = %+v, want a single accepted response and two rejections", stats)
	}
}

func TestCallbackRejectsExpiredState(t *testing.T) {
	g := newGuard(t, 4, 10)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustBegin(t, g, issuerA, "st-1", callbackA, 100)
	if err := g.Callback("st-1", issuerA, "code-1", callbackA, 111); !errors.Is(err, impl.ErrStateExpired) {
		t.Fatalf("Callback past the response window = %v, want ErrStateExpired", err)
	}
	if _, err := g.Pending("st-1"); !errors.Is(err, impl.ErrStateExpired) {
		t.Fatalf("Pending on an expired state = %v, want ErrStateExpired", err)
	}
	if _, err := g.Exchange("st-1", "code-1", 111); !errors.Is(err, impl.ErrStateExpired) {
		t.Fatalf("Exchange on an expired state = %v, want ErrStateExpired", err)
	}
	if expired := g.Expire(111); expired != 0 {
		t.Fatalf("Expire = %d, want 0 for a record already marked expired", expired)
	}
	if stats := g.Stats(); stats.Expired != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after the expiry = %+v, want one expired record and no pending", stats)
	}

	mustBegin(t, g, issuerA, "st-2", callbackA, 200)
	mustCallback(t, g, "st-2", issuerA, "code-2", callbackA, 210)
	if _, err := g.Exchange("st-2", "code-2", 210); err != nil {
		t.Fatalf("Exchange at the window boundary failed: %v", err)
	}
	if _, err := g.Exchange("st-2", "code-2", 211); !errors.Is(err, impl.ErrStateUsed) {
		t.Fatalf("Exchange after the window on a consumed state = %v, want ErrStateUsed", err)
	}
}

func TestExchangeReturnsOwnProviderTokenOrigin(t *testing.T) {
	g := newGuard(t, 4, 20)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustRegister(t, g, issuerB, tokenB, callbackB)
	mustBegin(t, g, issuerA, "st-a", callbackA, 100)
	mustBegin(t, g, issuerB, "st-b", callbackB, 100)
	mustCallback(t, g, "st-a", issuerA, "code-a", callbackA, 101)
	mustCallback(t, g, "st-b", issuerB, "code-b", callbackB, 101)
	grant, err := g.Exchange("st-a", "code-a", 102)
	if err != nil {
		t.Fatalf("Exchange(st-a) failed: %v", err)
	}
	if grant.ProviderID != issuerA || grant.State != "st-a" || grant.Code != "code-a" || grant.RedirectURI != callbackA {
		t.Fatalf("Grant = %+v, want the provider A initiation", grant)
	}
	if grant.TokenOrigin != tokenA {
		t.Fatalf("Grant.TokenOrigin = %q, want the provider A record %q", grant.TokenOrigin, tokenA)
	}
	if grant.IssuedTick != 100 || grant.SettledTick != 102 {
		t.Fatalf("Grant ticks = %d/%d, want 100/102", grant.IssuedTick, grant.SettledTick)
	}
	if _, err := g.Exchange("st-a", "code-a", 103); !errors.Is(err, impl.ErrStateUsed) {
		t.Fatalf("second Exchange = %v, want ErrStateUsed", err)
	}
	mustBegin(t, g, issuerA, "st-c", callbackA, 100)
	if _, err := g.Exchange("st-c", "code-c", 101); !errors.Is(err, impl.ErrResponsePending) {
		t.Fatalf("Exchange before the response was accepted = %v, want ErrResponsePending", err)
	}
	if stats := g.Stats(); stats.Consumed != 1 || stats.Accepted != 2 || stats.Begins != 3 {
		t.Fatalf("Stats = %+v, want one consumed, two accepted and three begins", stats)
	}
}

func TestDisableProviderBlocksPendingKeepsConsumed(t *testing.T) {
	g := newGuard(t, 4, 50)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustBegin(t, g, issuerA, "st-1", callbackA, 100)
	mustCallback(t, g, "st-1", issuerA, "code-1", callbackA, 101)
	if _, err := g.Exchange("st-1", "code-1", 102); err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	mustBegin(t, g, issuerA, "st-2", callbackA, 100)
	if err := g.DisableProvider(issuerA); err != nil {
		t.Fatalf("DisableProvider failed: %v", err)
	}
	if err := g.Callback("st-2", issuerA, "code-2", callbackA, 101); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("Callback on a record of a disabled provider = %v, want ErrProviderUnknown", err)
	}
	if view, err := g.Pending("st-2"); err != nil || view.Responded {
		t.Fatalf("Pending(st-2) = %+v, %v, want the unanswered record", view, err)
	}
	if _, err := g.Exchange("st-1", "code-1", 103); !errors.Is(err, impl.ErrStateUsed) {
		t.Fatalf("Exchange of a consumed state after disabling = %v, want ErrStateUsed", err)
	}
	if err := g.Begin(issuerA, "st-3", callbackA, 104); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("Begin on the disabled provider = %v, want ErrProviderUnknown", err)
	}
	stats := g.Stats()
	if stats.Disabled != 1 || stats.Consumed != 1 || len(stats.PerProvider) != 1 || !stats.PerProvider[0].Disabled {
		t.Fatalf("Stats after disabling = %+v, want one disabled provider and one consumed record", stats)
	}
}

func TestSnapshotRestoreKeepsStateAndCounters(t *testing.T) {
	g := newGuard(t, 4, 1000)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustRegister(t, g, issuerB, tokenB, callbackB)
	mustRegister(t, g, issuerC, tokenC, callbackC)
	mustBegin(t, g, issuerA, "st-1", callbackA, 10)
	mustCallback(t, g, "st-1", issuerA, "code-1", callbackA, 11)
	if _, err := g.Exchange("st-1", "code-1", 12); err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	mustBegin(t, g, issuerB, "st-2", callbackB, 10)
	if err := g.DisableProvider(issuerC); err != nil {
		t.Fatalf("DisableProvider failed: %v", err)
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	damaged := newGuard(t, 4, 1000)
	if err := damaged.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data = %v, want ErrInvalidSnapshot", err)
	}
	if stats := damaged.Stats(); stats.Providers != 0 || stats.Pending != 0 {
		t.Fatalf("Stats of the guard that rejected the snapshot = %+v, want an untouched empty guard", stats)
	}

	restored := newGuard(t, 4, 1000)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := restored.Stats()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("Stats after Restore = %+v, want %+v", after, before)
	}
	view, err := restored.Pending("st-2")
	if err != nil || view.ProviderID != issuerB || view.Responded {
		t.Fatalf("Pending(st-2) after Restore = %+v, %v, want the pending provider B record", view, err)
	}
	if _, err := restored.Exchange("st-1", "code-1", 13); !errors.Is(err, impl.ErrStateUsed) {
		t.Fatalf("Exchange of the restored consumed state = %v, want ErrStateUsed", err)
	}
	if err := restored.Begin(issuerC, "st-3", callbackC, 14); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("Begin on the restored disabled provider = %v, want ErrProviderUnknown", err)
	}
	mustCallback(t, restored, "st-2", issuerB, "code-2", callbackB, 15)
	grant, err := restored.Exchange("st-2", "code-2", 16)
	if err != nil {
		t.Fatalf("Exchange(st-2) after Restore failed: %v", err)
	}
	if grant.ProviderID != issuerB || grant.TokenOrigin != tokenB {
		t.Fatalf("Grant after Restore = %+v, want the provider B record", grant)
	}
	if stats := restored.Stats(); stats.Consumed != 2 || stats.Disabled != 1 {
		t.Fatalf("Stats after the restored exchange = %+v, want two consumed and one disabled", stats)
	}
}

func TestConcurrentReadersSeeWholePendingRecord(t *testing.T) {
	g := newGuard(t, 4, 10)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustBegin(t, g, issuerA, "st-1", callbackA, 100)

	type observation struct {
		view impl.PendingView
		err  error
	}
	const readers = 8
	const loops = 200
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				view, err := g.Pending("st-1")
				out <- observation{view: view, err: err}
			}
		}()
	}
	close(start)
	mustCallback(t, g, "st-1", issuerA, "code-1", callbackA, 101)
	if _, err := g.Exchange("st-1", "code-1", 102); err != nil {
		t.Fatalf("Exchange failed: %v", err)
	}
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		switch {
		case obs.err == nil:
			if obs.view.ProviderID != issuerA || obs.view.State != "st-1" || obs.view.RedirectURI != callbackA || obs.view.IssuedTick != 100 {
				t.Fatalf("observed an incomplete record %+v", obs.view)
			}
			if obs.view.Responded && obs.view.Issuer != issuerA {
				t.Fatalf("observed an accepted record without its issuer: %+v", obs.view)
			}
		case errors.Is(obs.err, impl.ErrStateUsed):
		default:
			t.Fatalf("observed an unexpected result: %+v", obs)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d records, want %d", seen, readers*loops)
	}
}

func TestStatsPerProviderCounters(t *testing.T) {
	g := newGuard(t, 5, 10)
	mustRegister(t, g, issuerA, tokenA, callbackA)
	mustRegister(t, g, issuerB, tokenB, callbackB)
	mustBegin(t, g, issuerA, "st-a", callbackA, 0)
	if err := g.Callback("st-a", "", "code-a", callbackA, 1); !errors.Is(err, impl.ErrIssuerMissing) {
		t.Fatalf("Callback without an issuer = %v, want ErrIssuerMissing", err)
	}
	if err := g.Callback("st-a", issuerB, "code-a", callbackA, 1); !errors.Is(err, impl.ErrIssuerMismatch) {
		t.Fatalf("Callback with a foreign issuer = %v, want ErrIssuerMismatch", err)
	}
	mustCallback(t, g, "st-a", issuerA, "code-a", callbackA, 2)
	mustBegin(t, g, issuerB, "st-b1", callbackB, 0)
	mustCallback(t, g, "st-b1", issuerB, "code-b1", callbackB, 2)
	mustBegin(t, g, issuerB, "st-b2", callbackB, 0)
	if expired := g.Expire(100); expired != 3 {
		t.Fatalf("Expire = %d, want 3", expired)
	}
	stats := g.Stats()
	if stats.Begins != 3 || stats.Accepted != 2 || stats.Rejected != 2 || stats.Expired != 3 || stats.Pending != 0 {
		t.Fatalf("GuardStats = %+v, want 3 begins, 2 accepted, 2 rejected, 3 expired and no pending", stats)
	}
	if len(stats.PerProvider) != 2 {
		t.Fatalf("PerProvider = %+v, want two providers", stats.PerProvider)
	}
	wantA := impl.ProviderStat{ProviderID: issuerA, Begins: 1, Accepted: 1, Rejected: 2, Expired: 1}
	wantB := impl.ProviderStat{ProviderID: issuerB, Begins: 2, Accepted: 1, Expired: 2}
	if stats.PerProvider[0] != wantA || stats.PerProvider[1] != wantB {
		t.Fatalf("PerProvider = %+v, want %+v then %+v", stats.PerProvider, wantA, wantB)
	}
}
