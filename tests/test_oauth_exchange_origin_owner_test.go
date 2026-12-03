package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-17"
)

const (
	originOne   = "https://api.one.example:8443"
	originTwo   = "https://api.two.example:8443"
	originThree = "https://api.three.example:8443"
	originFour  = "https://api.four.example:8443"
)

func newOwner(t *testing.T, overlapTicks int64) *impl.OAuthExchangeOriginOwner {
	t.Helper()
	owner := impl.NewOAuthExchangeOriginOwner(overlapTicks)
	if owner == nil {
		t.Fatal("NewOAuthExchangeOriginOwner returned nil")
	}
	return owner
}

func mustRegister(t *testing.T, owner *impl.OAuthExchangeOriginOwner, providerID, origin string, notAfter int64) {
	t.Helper()
	if err := owner.RegisterOrigin(providerID, origin, notAfter); err != nil {
		t.Fatalf("RegisterOrigin(%q, %q, %d) failed: %v", providerID, origin, notAfter, err)
	}
}

func mustBegin(t *testing.T, owner *impl.OAuthExchangeOriginOwner, providerID string, tick int64) impl.Exchange {
	t.Helper()
	exchange, err := owner.Begin(providerID, tick)
	if err != nil {
		t.Fatalf("Begin(%q, %d) failed: %v", providerID, tick, err)
	}
	return exchange
}

func mustRedeem(t *testing.T, owner *impl.OAuthExchangeOriginOwner, providerID, origin, code string, tick int64) impl.Grant {
	t.Helper()
	grant, err := owner.Redeem(providerID, origin, code, tick)
	if err != nil {
		t.Fatalf("Redeem(%q, %q, %q, %d) failed: %v", providerID, origin, code, tick, err)
	}
	return grant
}

func TestRegisterOriginNormalizesAndPublishes(t *testing.T) {
	owner := newOwner(t, 4)
	if err := owner.RegisterOrigin("prov-1", "HTTPS://API.One.Example:8443/v1/token?state=a", 500); err != nil {
		t.Fatalf("RegisterOrigin failed: %v", err)
	}
	view, err := owner.GetOrigin("prov-1")
	if err != nil {
		t.Fatalf("GetOrigin failed: %v", err)
	}
	if view.Current != originOne {
		t.Fatalf("GetOrigin current = %q, want %q", view.Current, originOne)
	}
	if view.NotAfter != 500 {
		t.Fatalf("GetOrigin notAfter = %d, want 500", view.NotAfter)
	}
	if !view.Effective || view.Disabled || view.HasPrevious {
		t.Fatalf("GetOrigin view = %+v, want an effective origin without overlap", view)
	}
	if _, err := owner.GetOrigin("prov-2"); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("GetOrigin of an unknown provider error = %v, want ErrProviderUnknown", err)
	}
	if stats := owner.Stats(); stats.Providers != 1 {
		t.Fatalf("Stats = %+v, want one provider", stats)
	}
}

func TestRegisterOriginRejectsDuplicateAndMalformed(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-1", originOne, 0)
	if err := owner.RegisterOrigin("prov-1", "https://API.one.example:8443/other/path", 0); !errors.Is(err, impl.ErrOriginAmbiguous) {
		t.Fatalf("duplicate registration error = %v, want ErrOriginAmbiguous", err)
	}
	if err := owner.RegisterOrigin("prov-2", "not-a-url", 0); !errors.Is(err, impl.ErrOriginNotOwned) {
		t.Fatalf("registration of a malformed origin error = %v, want ErrOriginNotOwned", err)
	}
	if err := owner.RegisterOrigin("prov-3", "https://", 0); !errors.Is(err, impl.ErrOriginNotOwned) {
		t.Fatalf("registration of a hostless origin error = %v, want ErrOriginNotOwned", err)
	}
	if err := owner.RegisterOrigin("", originTwo, 0); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("registration with a blank provider error = %v, want ErrProviderUnknown", err)
	}
	view, err := owner.GetOrigin("prov-1")
	if err != nil || view.Current != originOne {
		t.Fatalf("original registration after rejections = %+v/%v, want %q", view, err, originOne)
	}
}

func TestRegisteredOriginStopsAfterNotAfter(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-1", originOne, 50)
	first := mustBegin(t, owner, "prov-1", 40)
	grant := mustRedeem(t, owner, "prov-1", originOne, first.Code, 50)
	if grant.RedeemedAt != 50 {
		t.Fatalf("grant redeemed at = %d, want 50", grant.RedeemedAt)
	}
	second := mustBegin(t, owner, "prov-1", 49)
	if _, err := owner.Redeem("prov-1", originOne, second.Code, 51); !errors.Is(err, impl.ErrOriginExpired) {
		t.Fatalf("Redeem past notAfter error = %v, want ErrOriginExpired", err)
	}
	if stats := owner.Stats(); stats.Pending != 1 {
		t.Fatalf("Stats after the rejected redeem = %+v, want the code to stay pending", stats)
	}
	if _, err := owner.Begin("prov-1", 51); !errors.Is(err, impl.ErrOriginExpired) {
		t.Fatalf("Begin past notAfter error = %v, want ErrOriginExpired", err)
	}
}

func TestBeginLocksCurrentOrigin(t *testing.T) {
	owner := newOwner(t, 2)
	mustRegister(t, owner, "prov-1", originOne, 0)
	first := mustBegin(t, owner, "prov-1", 10)
	if first.ProviderID != "prov-1" || first.Code == "" {
		t.Fatalf("Begin exchange = %+v, want a coded exchange for prov-1", first)
	}
	if first.Origin != originOne || first.Issued != 10 || first.State != impl.ExchangePending {
		t.Fatalf("Begin exchange = %+v, want origin %q issued at 10 and pending", first, originOne)
	}
	second := mustBegin(t, owner, "prov-1", 12)
	if second.Code == first.Code {
		t.Fatalf("two Begin calls returned the same code %q", first.Code)
	}
	if stats := owner.Stats(); stats.Providers != 1 || stats.Pending != 2 {
		t.Fatalf("Stats = %+v, want one provider with two pending exchanges", stats)
	}
	if _, err := owner.Begin("prov-2", 10); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("Begin on an unknown provider error = %v, want ErrProviderUnknown", err)
	}
}

func TestRedeemMatchingOriginConsumesExchange(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-1", originOne, 0)
	exchange := mustBegin(t, owner, "prov-1", 10)
	grant := mustRedeem(t, owner, "prov-1", "HTTPS://API.One.Example:8443/token?state=abc", exchange.Code, 15)
	if grant.ProviderID != "prov-1" || grant.Code != exchange.Code {
		t.Fatalf("grant = %+v, want the exchange from prov-1", grant)
	}
	if grant.Origin != originOne || grant.Issued != 10 || grant.RedeemedAt != 15 {
		t.Fatalf("grant = %+v, want origin %q issued at 10 and redeemed at 15", grant, originOne)
	}
	if _, err := owner.Redeem("prov-1", originOne, exchange.Code, 16); !errors.Is(err, impl.ErrExchangeDenied) {
		t.Fatalf("second Redeem error = %v, want ErrExchangeDenied", err)
	}
	if stats := owner.Stats(); stats.Pending != 0 || stats.Consumed != 1 {
		t.Fatalf("Stats after Redeem = %+v, want one consumed and no pending", stats)
	}
}

func TestRedeemForeignOriginKeepsCodes(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-a", originOne, 0)
	mustRegister(t, owner, "prov-b", originTwo, 0)
	codeA := mustBegin(t, owner, "prov-a", 10)
	codeB := mustBegin(t, owner, "prov-b", 10)
	if _, err := owner.Redeem("prov-a", originTwo, codeA.Code, 11); !errors.Is(err, impl.ErrOriginNotOwned) {
		t.Fatalf("Redeem with another provider origin error = %v, want ErrOriginNotOwned", err)
	}
	if stats := owner.Stats(); stats.Pending != 2 || stats.Consumed != 0 {
		t.Fatalf("Stats after the rejected redeem = %+v, want both codes pending", stats)
	}
	mustRedeem(t, owner, "prov-a", originOne, codeA.Code, 12)
	mustRedeem(t, owner, "prov-b", originTwo, codeB.Code, 12)
	if stats := owner.Stats(); stats.Pending != 0 || stats.Consumed != 2 {
		t.Fatalf("Stats after both redeems = %+v, want two consumed", stats)
	}
}

func TestRedeemRejectsLookalikeOrigins(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-1", originOne, 0)
	exchange := mustBegin(t, owner, "prov-1", 10)
	lookalikes := []string{
		"https://api.one.example.evil:8443",
		"https://api.one.example:9443",
		"http://api.one.example:8443",
		"https://evil.example:8443/api.one.example",
	}
	for _, lookalike := range lookalikes {
		if _, err := owner.Redeem("prov-1", lookalike, exchange.Code, 11); !errors.Is(err, impl.ErrOriginNotOwned) {
			t.Fatalf("Redeem with lookalike origin %q error = %v, want ErrOriginNotOwned", lookalike, err)
		}
	}
	if stats := owner.Stats(); stats.Pending != 1 {
		t.Fatalf("Stats after lookalike redeems = %+v, want the code to stay pending", stats)
	}
	if _, err := owner.Redeem("prov-1", "api.one.example", exchange.Code, 12); !errors.Is(err, impl.ErrOriginNotOwned) {
		t.Fatalf("Redeem with a scheme-less origin error = %v, want ErrOriginNotOwned", err)
	}
	mustRedeem(t, owner, "prov-1", originOne, exchange.Code, 13)
}

func TestRotateOriginRequiresExactCurrent(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-1", originOne, 0)
	if err := owner.RotateOrigin("prov-x", originOne, originTwo, 100); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("RotateOrigin on an unknown provider error = %v, want ErrProviderUnknown", err)
	}
	if err := owner.RotateOrigin("prov-1", originThree, originTwo, 100); !errors.Is(err, impl.ErrOriginNotOwned) {
		t.Fatalf("RotateOrigin with a foreign old origin error = %v, want ErrOriginNotOwned", err)
	}
	if err := owner.RotateOrigin("prov-1", originOne, "no-scheme", 100); !errors.Is(err, impl.ErrOriginNotOwned) {
		t.Fatalf("RotateOrigin to a malformed origin error = %v, want ErrOriginNotOwned", err)
	}
	if err := owner.RotateOrigin("prov-1", originOne, originTwo, 100); err != nil {
		t.Fatalf("RotateOrigin failed: %v", err)
	}
	view, err := owner.GetOrigin("prov-1")
	if err != nil {
		t.Fatalf("GetOrigin after RotateOrigin failed: %v", err)
	}
	if view.Current != originTwo || view.Previous != originOne || !view.HasPrevious || view.OverlapUntil != 100 {
		t.Fatalf("GetOrigin after RotateOrigin = %+v, want %q over %q until 100", view, originTwo, originOne)
	}
}

func TestRotateOverlapWindowAcceptsOldOrigin(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-1", originOne, 0)
	if err := owner.RotateOrigin("prov-1", originOne, originTwo, 200); err != nil {
		t.Fatalf("RotateOrigin failed: %v", err)
	}
	inside := mustBegin(t, owner, "prov-1", 105)
	if inside.Origin != originTwo {
		t.Fatalf("Begin after rotation origin = %q, want %q", inside.Origin, originTwo)
	}
	mustRedeem(t, owner, "prov-1", originOne, inside.Code, 109)
	outside := mustBegin(t, owner, "prov-1", 110)
	if _, err := owner.Redeem("prov-1", originOne, outside.Code, 220); !errors.Is(err, impl.ErrOriginExpired) {
		t.Fatalf("Redeem with the old origin after the overlap error = %v, want ErrOriginExpired", err)
	}
	if stats := owner.Stats(); stats.Pending != 1 || stats.Consumed != 1 {
		t.Fatalf("Stats = %+v, want one consumed and one pending", stats)
	}
	mustRedeem(t, owner, "prov-1", originTwo, outside.Code, 221)
}

func TestBeginBeforeRotationKeepsSnapshot(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-1", originOne, 0)
	early := mustBegin(t, owner, "prov-1", 10)
	alsoEarly := mustBegin(t, owner, "prov-1", 11)
	if early.Origin != originOne || alsoEarly.Origin != originOne {
		t.Fatalf("Begin before rotation origins = %q/%q, want %q", early.Origin, alsoEarly.Origin, originOne)
	}
	if err := owner.RotateOrigin("prov-1", originOne, originTwo, 20); err != nil {
		t.Fatalf("RotateOrigin failed: %v", err)
	}
	grant := mustRedeem(t, owner, "prov-1", originOne, early.Code, 500)
	if grant.Origin != originOne || grant.RedeemedAt != 500 {
		t.Fatalf("grant = %+v, want %q redeemed at 500", grant, originOne)
	}
	mustRedeem(t, owner, "prov-1", originOne, alsoEarly.Code, 501)
	if stats := owner.Stats(); stats.Pending != 0 || stats.Consumed != 2 {
		t.Fatalf("Stats = %+v, want two consumed exchanges", stats)
	}
}

func TestDisableProviderIsTerminalAndIdempotent(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-1", originOne, 0)
	exchange := mustBegin(t, owner, "prov-1", 10)
	if err := owner.DisableProvider("prov-1"); err != nil {
		t.Fatalf("DisableProvider failed: %v", err)
	}
	if err := owner.DisableProvider("prov-1"); err != nil {
		t.Fatalf("repeated DisableProvider error = %v, want nil", err)
	}
	if err := owner.DisableProvider("prov-x"); !errors.Is(err, impl.ErrProviderUnknown) {
		t.Fatalf("DisableProvider on an unknown provider error = %v, want ErrProviderUnknown", err)
	}
	if _, err := owner.Redeem("prov-1", originOne, exchange.Code, 11); !errors.Is(err, impl.ErrProviderDisabled) {
		t.Fatalf("Redeem on a disabled provider error = %v, want ErrProviderDisabled", err)
	}
	if _, err := owner.Begin("prov-1", 12); !errors.Is(err, impl.ErrProviderDisabled) {
		t.Fatalf("Begin on a disabled provider error = %v, want ErrProviderDisabled", err)
	}
	view, err := owner.GetOrigin("prov-1")
	if err != nil || !view.Disabled || view.Effective {
		t.Fatalf("GetOrigin on a disabled provider = %+v/%v, want disabled and not effective", view, err)
	}
	if stats := owner.Stats(); stats.Pending != 1 || stats.Disabled != 1 {
		t.Fatalf("Stats = %+v, want the code still pending on one disabled provider", stats)
	}
}

func TestExpireCountsAffectedProviders(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-a", originOne, 50)
	mustRegister(t, owner, "prov-b", originThree, 0)
	if err := owner.RotateOrigin("prov-b", originThree, originFour, 60); err != nil {
		t.Fatalf("RotateOrigin failed: %v", err)
	}
	codeA := mustBegin(t, owner, "prov-a", 10)
	codeB := mustBegin(t, owner, "prov-b", 15)
	if affected := owner.Expire(61); affected != 2 {
		t.Fatalf("Expire(61) = %d, want 2", affected)
	}
	if affected := owner.Expire(61); affected != 0 {
		t.Fatalf("repeated Expire(61) = %d, want 0", affected)
	}
	if stats := owner.Stats(); stats.Pending != 2 || stats.Expired != 1 || stats.Overlap != 0 {
		t.Fatalf("Stats after Expire = %+v, want two pending codes, one expired origin and no overlap", stats)
	}
	if _, err := owner.Redeem("prov-a", originOne, codeA.Code, 61); !errors.Is(err, impl.ErrOriginExpired) {
		t.Fatalf("Redeem of a code whose origin expired error = %v, want ErrOriginExpired", err)
	}
	if _, err := owner.Redeem("prov-b", originThree, codeB.Code, 61); !errors.Is(err, impl.ErrOriginExpired) {
		t.Fatalf("Redeem with the retired old origin error = %v, want ErrOriginExpired", err)
	}
	mustRedeem(t, owner, "prov-b", originFour, codeB.Code, 61)
	view, err := owner.GetOrigin("prov-b")
	if err != nil || view.HasPrevious {
		t.Fatalf("GetOrigin after Expire = %+v/%v, want no overlap origin", view, err)
	}
}

func TestSnapshotRestoreKeepsOwnership(t *testing.T) {
	owner := newOwner(t, 3)
	mustRegister(t, owner, "prov-1", originOne, 0)
	before := mustBegin(t, owner, "prov-1", 10)
	if err := owner.RotateOrigin("prov-1", originOne, originTwo, 60); err != nil {
		t.Fatalf("RotateOrigin failed: %v", err)
	}
	after := mustBegin(t, owner, "prov-1", 20)
	data, err := owner.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want a payload", len(data), err)
	}
	if err := owner.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if view, err := owner.GetOrigin("prov-1"); err != nil || view.Current != originTwo || view.Previous != originOne {
		t.Fatalf("state after rejected Restore = %+v/%v, want the rotated owner intact", view, err)
	}
	restored := newOwner(t, 0)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	view, err := restored.GetOrigin("prov-1")
	if err != nil {
		t.Fatalf("GetOrigin after Restore failed: %v", err)
	}
	if view.Current != originTwo || view.Previous != originOne || view.OverlapUntil != 60 {
		t.Fatalf("restored origin view = %+v, want %q over %q until 60", view, originTwo, originOne)
	}
	mustRedeem(t, restored, "prov-1", originOne, before.Code, 100)
	if _, err := restored.Redeem("prov-1", originOne, after.Code, 100); !errors.Is(err, impl.ErrOriginExpired) {
		t.Fatalf("restored Redeem with the old origin after the overlap error = %v, want ErrOriginExpired", err)
	}
	mustRedeem(t, restored, "prov-1", originTwo, after.Code, 101)
	if stats := restored.Stats(); stats.Pending != 0 || stats.Consumed != 2 {
		t.Fatalf("restored Stats = %+v, want two consumed exchanges", stats)
	}
}

func TestRedeemUnknownAndConsumedCodes(t *testing.T) {
	owner := newOwner(t, 0)
	mustRegister(t, owner, "prov-1", originOne, 0)
	exchange := mustBegin(t, owner, "prov-1", 10)
	if _, err := owner.Redeem("prov-1", originOne, "code-9999", 11); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("Redeem of an unknown code error = %v, want ErrStateUnknown", err)
	}
	mustRedeem(t, owner, "prov-1", originOne, exchange.Code, 12)
	if _, err := owner.Redeem("prov-1", originOne, exchange.Code, 13); !errors.Is(err, impl.ErrExchangeDenied) {
		t.Fatalf("Redeem of a consumed code error = %v, want ErrExchangeDenied", err)
	}
	if stats := owner.Stats(); stats.Consumed != 1 || stats.Pending != 0 {
		t.Fatalf("Stats = %+v, want one consumed exchange", stats)
	}
}

func TestConcurrentBeginRedeemAndRotate(t *testing.T) {
	owner := newOwner(t, 5)
	mustRegister(t, owner, "prov-1", originOne, 0)
	origins := []string{originOne, originTwo, originThree, originFour}

	const workers = 6
	const loops = 20
	start := make(chan struct{})
	errs := make(chan error, workers*loops+len(origins))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				exchange, err := owner.Begin("prov-1", 10)
				if err != nil {
					errs <- err
					return
				}
				grant, err := owner.Redeem("prov-1", exchange.Origin, exchange.Code, 11)
				if err != nil {
					errs <- err
					return
				}
				if grant.Code != exchange.Code {
					errs <- errors.New("grant does not match its exchange")
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for index := 0; index < len(origins); index++ {
			old := origins[index]
			next := origins[(index+1)%len(origins)]
			if err := owner.RotateOrigin("prov-1", old, next, 1000000); err != nil {
				errs <- err
				return
			}
		}
	}()
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent call failed: %v", err)
	}
	if stats := owner.Stats(); stats.Consumed != workers*loops || stats.Pending != 0 {
		t.Fatalf("Stats after concurrent exchanges = %+v, want %d consumed and no pending", stats, workers*loops)
	}
}
