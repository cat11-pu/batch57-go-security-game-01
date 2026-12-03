package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-auth-18"
)

const (
	testProvider = "provider-alpha"
	testBrowser  = "browser-alpha"
	testRedirect = "https://rp.example.com/oidc/callback"
)

func newPin(t *testing.T, ttlTicks, maxStates int) *impl.OidcStateProviderPin {
	t.Helper()
	pin := impl.NewOidcStateProviderPin(ttlTicks, maxStates)
	if pin == nil {
		t.Fatal("NewOidcStateProviderPin returned nil")
	}
	return pin
}

func mustIssue(t *testing.T, pin *impl.OidcStateProviderPin, providerID, browserID, redirectURI string, tick int64) string {
	t.Helper()
	state, err := pin.Issue(providerID, browserID, redirectURI, tick)
	if err != nil {
		t.Fatalf("Issue(%q, %q, %q, %d) failed: %v", providerID, browserID, redirectURI, tick, err)
	}
	if state == "" {
		t.Fatal("Issue returned an empty state string")
	}
	return state
}

func TestIssuePinsProviderBrowserAndCallback(t *testing.T) {
	pin := newPin(t, 100, 8)
	state := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)

	binding, err := pin.Peek(state)
	if err != nil {
		t.Fatalf("Peek(%q) failed: %v", state, err)
	}
	if binding.State != state || binding.ProviderID != testProvider || binding.BrowserID != testBrowser || binding.RedirectURI != testRedirect {
		t.Fatalf("binding = %+v, want the issued provider, browser and callback", binding)
	}
	if binding.IssuedAt != 10 {
		t.Fatalf("binding issue tick = %d, want 10", binding.IssuedAt)
	}
	if binding.ExpiresAt != 110 {
		t.Fatalf("binding expiry tick = %d, want 110", binding.ExpiresAt)
	}
	if binding.Consumed {
		t.Fatal("a freshly issued state is already marked consumed")
	}
	if pin.Count() != 1 {
		t.Fatalf("Count = %d, want 1", pin.Count())
	}
	stats := pin.Stats()
	if stats.States != 1 || stats.Pending != 1 || stats.Consumed != 0 {
		t.Fatalf("Stats = %+v, want one pending state", stats)
	}
}

func TestUnknownStateIsRejectedOnEveryEntry(t *testing.T) {
	pin := newPin(t, 100, 8)
	if _, err := pin.Consume("state-missing", testProvider, testBrowser, 5); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("Consume of an unknown state error = %v, want ErrStateUnknown", err)
	}
	if _, err := pin.Peek("state-missing"); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("Peek of an unknown state error = %v, want ErrStateUnknown", err)
	}
	if err := pin.CheckRedirect("state-missing", testRedirect); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("CheckRedirect of an unknown state error = %v, want ErrStateUnknown", err)
	}
	if pin.Count() != 0 {
		t.Fatalf("Count after unknown lookups = %d, want 0", pin.Count())
	}
}

func TestIssueAtLimitReportsStateLimit(t *testing.T) {
	pin := newPin(t, 100, 2)
	first := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)
	second := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 11)
	if _, err := pin.Issue(testProvider, testBrowser, testRedirect, 12); !errors.Is(err, impl.ErrStateLimit) {
		t.Fatalf("Issue past the registry limit error = %v, want ErrStateLimit", err)
	}
	if pin.Count() != 2 {
		t.Fatalf("Count after a rejected Issue = %d, want 2", pin.Count())
	}
	if _, err := pin.Consume(first, testProvider, testBrowser, 13); err != nil {
		t.Fatalf("the first issued state stopped working: %v", err)
	}
	if _, err := pin.Consume(second, testProvider, testBrowser, 14); err != nil {
		t.Fatalf("the second issued state stopped working: %v", err)
	}
}

func TestRepeatedIssueProducesDistinctLiveStates(t *testing.T) {
	pin := newPin(t, 100, 4)
	first := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 50)
	second := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 50)
	if second == first {
		t.Fatalf("two issues returned the same state string %q", first)
	}
	if pin.Count() != 2 {
		t.Fatalf("Count after two issues = %d, want 2", pin.Count())
	}
	if _, err := pin.Consume(first, testProvider, testBrowser, 51); err != nil {
		t.Fatalf("the earlier state stopped working after a repeated issue: %v", err)
	}
	if _, err := pin.Consume(second, testProvider, testBrowser, 52); err != nil {
		t.Fatalf("the later state does not work: %v", err)
	}
}

func TestProviderMismatchLeavesStateUnconsumed(t *testing.T) {
	pin := newPin(t, 100, 4)
	state := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)
	if _, err := pin.Consume(state, "provider-beta", testBrowser, 11); !errors.Is(err, impl.ErrProviderMismatch) {
		t.Fatalf("Consume from a foreign provider error = %v, want ErrProviderMismatch", err)
	}
	binding, err := pin.Peek(state)
	if err != nil {
		t.Fatalf("Peek after a provider mismatch failed: %v", err)
	}
	if binding.Consumed {
		t.Fatal("a provider mismatch consumed the state")
	}
	if binding.ProviderID != testProvider {
		t.Fatalf("binding provider after a mismatch = %q, want %q", binding.ProviderID, testProvider)
	}
	if _, err := pin.Consume(state, testProvider, testBrowser, 12); err != nil {
		t.Fatalf("Consume with the issuing provider failed: %v", err)
	}
}

func TestBrowserMismatchLeavesStateUnconsumed(t *testing.T) {
	pin := newPin(t, 100, 4)
	state := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)
	if _, err := pin.Consume(state, testProvider, "browser-beta", 11); !errors.Is(err, impl.ErrBrowserMismatch) {
		t.Fatalf("Consume from a foreign browser error = %v, want ErrBrowserMismatch", err)
	}
	binding, err := pin.Peek(state)
	if err != nil {
		t.Fatalf("Peek after a browser mismatch failed: %v", err)
	}
	if binding.Consumed {
		t.Fatal("a browser mismatch consumed the state")
	}
	if binding.BrowserID != testBrowser {
		t.Fatalf("binding browser after a mismatch = %q, want %q", binding.BrowserID, testBrowser)
	}
	if _, err := pin.Consume(state, testProvider, testBrowser, 12); err != nil {
		t.Fatalf("Consume with the issuing browser failed: %v", err)
	}
}

func TestCallbackMismatchLeavesStateUnconsumed(t *testing.T) {
	pin := newPin(t, 100, 4)
	state := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)
	if err := pin.CheckRedirect(state, "https://rp.example.com/oidc/other"); !errors.Is(err, impl.ErrCallbackMismatch) {
		t.Fatalf("CheckRedirect with a foreign address error = %v, want ErrCallbackMismatch", err)
	}
	binding, err := pin.Peek(state)
	if err != nil {
		t.Fatalf("Peek after a callback mismatch failed: %v", err)
	}
	if binding.Consumed {
		t.Fatal("a callback mismatch consumed the state")
	}
	if binding.RedirectURI != testRedirect {
		t.Fatalf("binding callback after a mismatch = %q, want %q", binding.RedirectURI, testRedirect)
	}
	if err := pin.CheckRedirect(state, testRedirect); err != nil {
		t.Fatalf("CheckRedirect with the issuing address failed: %v", err)
	}
	if _, err := pin.Consume(state, testProvider, testBrowser, 11); err != nil {
		t.Fatalf("Consume after a matching redirect check failed: %v", err)
	}
}

func TestConsumedStateCannotBeConsumedAgain(t *testing.T) {
	pin := newPin(t, 100, 4)
	state := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)
	if _, err := pin.Consume(state, testProvider, testBrowser, 20); err != nil {
		t.Fatalf("first Consume failed: %v", err)
	}
	if _, err := pin.Consume(state, testProvider, testBrowser, 21); !errors.Is(err, impl.ErrStateConsumed) {
		t.Fatalf("second Consume error = %v, want ErrStateConsumed", err)
	}
	binding, err := pin.Peek(state)
	if err != nil {
		t.Fatalf("Peek after consumption failed: %v", err)
	}
	if !binding.Consumed {
		t.Fatal("Peek reports an unconsumed state after Consume succeeded")
	}
	if binding.IssuedAt != 10 || binding.ProviderID != testProvider {
		t.Fatalf("consumed binding = %+v, want the original issue record", binding)
	}
	stats := pin.Stats()
	if stats.States != 1 || stats.Consumed != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after consumption = %+v, want one consumed state", stats)
	}
}

func TestExpireSweepsOnlyStatesPastTheirWindow(t *testing.T) {
	pin := newPin(t, 5, 8)
	consumed := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)
	pending := mustIssue(t, pin, "provider-beta", "browser-beta", "https://rp.example.com/oidc/second", 10)
	if _, err := pin.Consume(consumed, testProvider, testBrowser, 12); err != nil {
		t.Fatalf("Consume before the window end failed: %v", err)
	}
	if expired := pin.Expire(100); expired != 1 {
		t.Fatalf("Expire = %d, want 1", expired)
	}
	if pin.Count() != 1 {
		t.Fatalf("Count after Expire = %d, want the consumed state to remain", pin.Count())
	}
	if _, err := pin.Peek(pending); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("Peek of a swept state error = %v, want ErrStateUnknown", err)
	}
	stats := pin.Stats()
	if stats.Expired != 1 || stats.Consumed != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after Expire = %+v, want one expired and one consumed state", stats)
	}
	if expired := pin.Expire(101); expired != 0 {
		t.Fatalf("second Expire = %d, want 0", expired)
	}
}

func TestStateBeforeWindowEndIsStillConsumable(t *testing.T) {
	pin := newPin(t, 10, 4)
	state := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 20)
	if _, err := pin.Consume(state, testProvider, testBrowser, 29); err != nil {
		t.Fatalf("Consume one tick before the window end failed: %v", err)
	}
}

func TestStateLongPastWindowReportsExpired(t *testing.T) {
	pin := newPin(t, 10, 4)
	state := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 20)
	if _, err := pin.Consume(state, testProvider, testBrowser, 40); !errors.Is(err, impl.ErrStateExpired) {
		t.Fatalf("Consume well past the window error = %v, want ErrStateExpired", err)
	}
}

func TestConcurrentConsumeAllowsSingleWinner(t *testing.T) {
	pin := newPin(t, 100, 4)
	state := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)

	const racers = 8
	start := make(chan struct{})
	results := make(chan error, racers)
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := pin.Consume(state, testProvider, testBrowser, 20)
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	winners, losers := 0, 0
	for err := range results {
		switch {
		case err == nil:
			winners++
		case errors.Is(err, impl.ErrStateConsumed):
			losers++
		default:
			t.Fatalf("concurrent Consume error = %v, want nil or ErrStateConsumed", err)
		}
	}
	if winners != 1 || losers != racers-1 {
		t.Fatalf("concurrent Consume winners/losers = %d/%d, want 1/%d", winners, losers, racers-1)
	}
	stats := pin.Stats()
	if stats.Consumed != 1 || stats.Pending != 0 {
		t.Fatalf("Stats after concurrent Consume = %+v, want one consumed state", stats)
	}
}

func TestRevokeBrowserClearsOnlyItsPendingStates(t *testing.T) {
	pin := newPin(t, 100, 8)
	first := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)
	second := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 11)
	other := mustIssue(t, pin, testProvider, "browser-beta", "https://rp.example.com/oidc/second", 12)
	if _, err := pin.Consume(first, testProvider, testBrowser, 20); err != nil {
		t.Fatalf("Consume before RevokeBrowser failed: %v", err)
	}
	if revoked := pin.RevokeBrowser(testBrowser); revoked != 1 {
		t.Fatalf("RevokeBrowser = %d, want 1", revoked)
	}
	if _, err := pin.Consume(second, testProvider, testBrowser, 21); !errors.Is(err, impl.ErrStateUnknown) {
		t.Fatalf("Consume of a revoked state error = %v, want ErrStateUnknown", err)
	}
	if _, err := pin.Consume(other, testProvider, "browser-beta", 22); err != nil {
		t.Fatalf("RevokeBrowser removed a state of another browser: %v", err)
	}
	if _, err := pin.Consume(first, testProvider, testBrowser, 23); !errors.Is(err, impl.ErrStateConsumed) {
		t.Fatalf("Consume of a consumed state after RevokeBrowser error = %v, want ErrStateConsumed", err)
	}
	if revoked := pin.RevokeBrowser(testBrowser); revoked != 0 {
		t.Fatalf("second RevokeBrowser = %d, want 0", revoked)
	}
}

func TestSnapshotRestoreKeepsBindingsConsumptionAndPolicy(t *testing.T) {
	pin := newPin(t, 8, 4)
	consumed := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)
	pending := mustIssue(t, pin, "provider-beta", "browser-beta", "https://rp.example.com/oidc/second", 15)
	if _, err := pin.Consume(consumed, testProvider, testBrowser, 12); err != nil {
		t.Fatalf("Consume before Snapshot failed: %v", err)
	}
	data, err := pin.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newPin(t, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	binding, err := restored.Peek(consumed)
	if err != nil {
		t.Fatalf("Peek after Restore failed: %v", err)
	}
	if !binding.Consumed || binding.ProviderID != testProvider || binding.IssuedAt != 10 {
		t.Fatalf("restored consumed binding = %+v, want the original consumption record", binding)
	}
	if _, err := restored.Consume(consumed, testProvider, testBrowser, 16); !errors.Is(err, impl.ErrStateConsumed) {
		t.Fatalf("Consume of the restored consumed state error = %v, want ErrStateConsumed", err)
	}
	if _, err := restored.Consume(pending, "provider-beta", "browser-beta", 22); err != nil {
		t.Fatalf("Consume of the restored pending state failed: %v", err)
	}
	if restored.Count() != 2 {
		t.Fatalf("restored Count = %d, want 2", restored.Count())
	}
	mustIssue(t, restored, testProvider, testBrowser, testRedirect, 23)
	mustIssue(t, restored, testProvider, testBrowser, testRedirect, 24)
	if _, err := restored.Issue(testProvider, testBrowser, testRedirect, 25); !errors.Is(err, impl.ErrStateLimit) {
		t.Fatalf("restored Issue past the original limit error = %v, want ErrStateLimit", err)
	}
	if restored.Count() != 4 {
		t.Fatalf("restored Count at the limit = %d, want 4", restored.Count())
	}
}

func TestInvalidSnapshotLeavesExistingBindingsUntouched(t *testing.T) {
	pin := newPin(t, 100, 4)
	state := mustIssue(t, pin, testProvider, testBrowser, testRedirect, 10)
	if err := pin.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	binding, err := pin.Peek(state)
	if err != nil {
		t.Fatalf("Peek after a rejected Restore failed: %v", err)
	}
	if binding.Consumed || binding.ProviderID != testProvider || binding.IssuedAt != 10 {
		t.Fatalf("binding after a rejected Restore = %+v, want the untouched original", binding)
	}
	if err := pin.Restore([]byte(`{"version":99,"states":[]}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an unsupported version error = %v, want ErrInvalidSnapshot", err)
	}
	if _, err := pin.Consume(state, testProvider, testBrowser, 11); err != nil {
		t.Fatalf("the original state stopped working after rejected restores: %v", err)
	}
}
