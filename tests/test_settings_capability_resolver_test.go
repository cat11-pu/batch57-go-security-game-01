package task

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-other-11"
)

func newResolver(t *testing.T) *impl.SettingsCapabilityResolver {
	t.Helper()
	r := impl.NewSettingsCapabilityResolver()
	if r == nil {
		t.Fatal("NewSettingsCapabilityResolver returned nil")
	}
	return r
}

func mustDeclare(t *testing.T, r *impl.SettingsCapabilityResolver, key string, values []string) {
	t.Helper()
	if err := r.Declare(key, values); err != nil {
		t.Fatalf("Declare(%q, %v) failed: %v", key, values, err)
	}
}

func mustCapability(t *testing.T, r *impl.SettingsCapabilityResolver, key, value, state string) {
	t.Helper()
	if err := r.SetCapability(key, value, state); err != nil {
		t.Fatalf("SetCapability(%q, %q, %q) failed: %v", key, value, state, err)
	}
}

func mustUser(t *testing.T, r *impl.SettingsCapabilityResolver, key, value string) {
	t.Helper()
	if err := r.SetUser(key, value); err != nil {
		t.Fatalf("SetUser(%q, %q) failed: %v", key, value, err)
	}
}

func mustEffective(t *testing.T, r *impl.SettingsCapabilityResolver, key string) string {
	t.Helper()
	value, err := r.Effective(key)
	if err != nil {
		t.Fatalf("Effective(%q) failed: %v", key, err)
	}
	return value
}

func mustUserValue(t *testing.T, r *impl.SettingsCapabilityResolver, key string) string {
	t.Helper()
	value, err := r.UserValue(key)
	if err != nil {
		t.Fatalf("UserValue(%q) failed: %v", key, err)
	}
	return value
}

func TestDeclareValidatesAndIsIdempotent(t *testing.T) {
	r := newResolver(t)

	if err := r.Declare("", []string{"low"}); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("Declare with a blank key error = %v, want ErrKeyUnknown", err)
	}
	if err := r.Declare("quality", nil); !errors.Is(err, impl.ErrValueUnknown) {
		t.Fatalf("Declare with an empty value set error = %v, want ErrValueUnknown", err)
	}
	if err := r.Declare("quality", []string{"low", ""}); !errors.Is(err, impl.ErrValueUnknown) {
		t.Fatalf("Declare with a blank value error = %v, want ErrValueUnknown", err)
	}
	if err := r.Declare("quality", []string{"low", "low"}); !errors.Is(err, impl.ErrValueUnknown) {
		t.Fatalf("Declare with a duplicate value error = %v, want ErrValueUnknown", err)
	}

	values := []string{"low", "medium", "high", "ultra"}
	mustDeclare(t, r, "quality", values)
	mustDeclare(t, r, "quality", values)
	if err := r.Declare("quality", []string{"low", "high"}); !errors.Is(err, impl.ErrValueUnknown) {
		t.Fatalf("re-declaring a different value set error = %v, want ErrValueUnknown", err)
	}

	stats := r.Stats()
	if stats.Keys != 1 || stats.WithUser != 0 {
		t.Fatalf("Stats after Declare = %+v, want one declared key without a player value", stats)
	}
}

func TestUndeclaredKeyIsRejected(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium"})

	if err := r.SetCapability("missing", "low", impl.CapSupported); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("SetCapability on an undeclared key error = %v, want ErrKeyUnknown", err)
	}
	if err := r.SetUser("missing", "low"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("SetUser on an undeclared key error = %v, want ErrKeyUnknown", err)
	}
	if _, err := r.Effective("missing"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("Effective on an undeclared key error = %v, want ErrKeyUnknown", err)
	}
	if _, err := r.UserValue("missing"); !errors.Is(err, impl.ErrKeyUnknown) {
		t.Fatalf("UserValue on an undeclared key error = %v, want ErrKeyUnknown", err)
	}
	if err := r.Backfill("missing"); !errors.Is(err, impl.ErrBackfillDenied) {
		t.Fatalf("Backfill on an undeclared key error = %v, want ErrBackfillDenied", err)
	}

	if stats := r.Stats(); stats.Keys != 1 {
		t.Fatalf("Stats after rejected operations = %+v, want one declared key", stats)
	}
}

func TestSetCapabilityValidatesValueAndState(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium"})

	if err := r.SetCapability("quality", "bogus", impl.CapSupported); !errors.Is(err, impl.ErrValueUnknown) {
		t.Fatalf("SetCapability with an undeclared value error = %v, want ErrValueUnknown", err)
	}
	if err := r.SetCapability("quality", "low", "sometimes"); !errors.Is(err, impl.ErrCapabilityUnknown) {
		t.Fatalf("SetCapability with an unrecognized state error = %v, want ErrCapabilityUnknown", err)
	}
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapUnsupported)
	mustCapability(t, r, "quality", "low", impl.CapSupported)
}

func TestSetUserRejectsValueOutsideSet(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapUnsupported)

	if err := r.SetUser("quality", "bogus"); !errors.Is(err, impl.ErrUserValueInvalid) {
		t.Fatalf("SetUser with an undeclared value error = %v, want ErrUserValueInvalid", err)
	}
	if err := r.SetUser("quality", ""); !errors.Is(err, impl.ErrUserValueInvalid) {
		t.Fatalf("SetUser with a blank value error = %v, want ErrUserValueInvalid", err)
	}
	if got := mustUserValue(t, r, "quality"); got != "" {
		t.Fatalf("UserValue after rejected writes = %q, want an empty value", got)
	}
	if stats := r.Stats(); stats.WithUser != 0 || stats.Resolved != 0 {
		t.Fatalf("Stats after rejected writes = %+v, want no player value and no resolution", stats)
	}

	mustUser(t, r, "quality", "low")
	if got := mustUserValue(t, r, "quality"); got != "low" {
		t.Fatalf("UserValue after SetUser = %q, want low", got)
	}
}

func TestSetUserClipsToSupportedValue(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high", "ultra"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapSupported)
	mustCapability(t, r, "quality", "high", impl.CapSupported)
	mustCapability(t, r, "quality", "ultra", impl.CapSupported)

	mustUser(t, r, "quality", "high")
	if got := mustEffective(t, r, "quality"); got != "high" {
		t.Fatalf("Effective after SetUser(high) = %q, want high", got)
	}
	if got := mustUserValue(t, r, "quality"); got != "high" {
		t.Fatalf("UserValue after SetUser(high) = %q, want high", got)
	}

	mustUser(t, r, "quality", "low")
	if got := mustEffective(t, r, "quality"); got != "low" {
		t.Fatalf("Effective after SetUser(low) = %q, want low", got)
	}

	stats := r.Stats()
	if stats.Keys != 1 || stats.WithUser != 1 || stats.Resolved != 1 || stats.Fallbacks != 0 {
		t.Fatalf("Stats after supported writes = %+v, want one resolved key without fallback", stats)
	}
}

func TestFallbackWalksDownToSupportedValue(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high", "ultra"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapUnsupported)
	mustCapability(t, r, "quality", "high", impl.CapUnsupported)
	mustCapability(t, r, "quality", "ultra", impl.CapUnsupported)

	mustUser(t, r, "quality", "ultra")
	if got := mustEffective(t, r, "quality"); got != "low" {
		t.Fatalf("Effective after SetUser(ultra) = %q, want low", got)
	}
	if got := mustUserValue(t, r, "quality"); got != "ultra" {
		t.Fatalf("UserValue after fallback = %q, want ultra", got)
	}

	mustUser(t, r, "quality", "medium")
	if got := mustEffective(t, r, "quality"); got != "low" {
		t.Fatalf("Effective after SetUser(medium) = %q, want low", got)
	}
	if stats := r.Stats(); stats.Fallbacks != 1 {
		t.Fatalf("Stats after fallback = %+v, want exactly one fallback", stats)
	}
}

func TestFallbackDoesNotRollUpPastBottom(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high", "ultra"})
	mustCapability(t, r, "quality", "low", impl.CapUnsupported)
	mustCapability(t, r, "quality", "medium", impl.CapUnsupported)
	mustCapability(t, r, "quality", "high", impl.CapSupported)
	mustCapability(t, r, "quality", "ultra", impl.CapSupported)

	if err := r.SetUser("quality", "medium"); !errors.Is(err, impl.ErrNoSupportedValue) {
		t.Fatalf("SetUser below every supported value error = %v, want ErrNoSupportedValue", err)
	}
	if got := mustUserValue(t, r, "quality"); got != "medium" {
		t.Fatalf("UserValue after rejected clipping = %q, want medium", got)
	}
	effective, err := r.Effective("quality")
	if !errors.Is(err, impl.ErrNoSupportedValue) {
		t.Fatalf("Effective below every supported value error = %v, want ErrNoSupportedValue", err)
	}
	if effective != "" {
		t.Fatalf("Effective below every supported value = %q, want an empty value", effective)
	}
	if stats := r.Stats(); stats.WithUser != 1 || stats.Resolved != 0 {
		t.Fatalf("Stats below every supported value = %+v, want a player value without resolution", stats)
	}

	mustUser(t, r, "quality", "high")
	if got := mustEffective(t, r, "quality"); got != "high" {
		t.Fatalf("Effective after SetUser(high) = %q, want high", got)
	}
}

func TestNoSupportedValueKeepsLastLegalEffective(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high", "ultra"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapSupported)
	mustCapability(t, r, "quality", "high", impl.CapUnsupported)
	mustCapability(t, r, "quality", "ultra", impl.CapUnsupported)

	mustUser(t, r, "quality", "medium")
	if got := mustEffective(t, r, "quality"); got != "medium" {
		t.Fatalf("Effective after SetUser(medium) = %q, want medium", got)
	}

	mustCapability(t, r, "quality", "low", impl.CapUnsupported)
	if got := mustEffective(t, r, "quality"); got != "medium" {
		t.Fatalf("Effective after retiring low = %q, want the last legal medium", got)
	}
	if err := r.SetCapability("quality", "medium", impl.CapUnsupported); !errors.Is(err, impl.ErrNoSupportedValue) {
		t.Fatalf("SetCapability retiring the last supported value error = %v, want ErrNoSupportedValue", err)
	}
	if got := mustUserValue(t, r, "quality"); got != "medium" {
		t.Fatalf("UserValue after losing support = %q, want medium", got)
	}
	effective, err := r.Effective("quality")
	if !errors.Is(err, impl.ErrNoSupportedValue) {
		t.Fatalf("Effective after losing support error = %v, want ErrNoSupportedValue", err)
	}
	if effective != "medium" {
		t.Fatalf("Effective after losing support = %q, want the last legal medium", effective)
	}

	report, err := r.Apply()
	if !errors.Is(err, impl.ErrNoSupportedValue) {
		t.Fatalf("Apply without a supported value error = %v, want ErrNoSupportedValue", err)
	}
	if len(report.Results) != 1 {
		t.Fatalf("Apply result count = %d, want 1", len(report.Results))
	}
	result := report.Results[0]
	if result.Key != "quality" || result.UserValue != "medium" || result.EffectiveValue != "medium" || result.Supported {
		t.Fatalf("Apply result = %+v, want unchanged two-layer values without support", result)
	}
	if stats := r.Stats(); stats.Keys != 1 || stats.WithUser != 1 || stats.Resolved != 0 {
		t.Fatalf("Stats without a supported value = %+v, want one unresolved key", stats)
	}
}

func TestCapabilityChangeRecomputesEffectiveAndKeepsUser(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high", "ultra"})
	mustCapability(t, r, "quality", "low", impl.CapUnsupported)
	mustCapability(t, r, "quality", "medium", impl.CapSupported)
	mustCapability(t, r, "quality", "high", impl.CapUnsupported)
	mustCapability(t, r, "quality", "ultra", impl.CapSupported)

	mustUser(t, r, "quality", "ultra")
	if got := mustEffective(t, r, "quality"); got != "ultra" {
		t.Fatalf("Effective after SetUser(ultra) = %q, want ultra", got)
	}

	mustCapability(t, r, "quality", "ultra", impl.CapUnsupported)
	if got := mustEffective(t, r, "quality"); got != "medium" {
		t.Fatalf("Effective after retiring ultra = %q, want medium", got)
	}
	if got := mustUserValue(t, r, "quality"); got != "ultra" {
		t.Fatalf("UserValue after capability change = %q, want ultra", got)
	}

	before := r.Stats()
	mustCapability(t, r, "quality", "ultra", impl.CapUnsupported)
	if after := r.Stats(); after != before {
		t.Fatalf("Stats after repeating the same capability state = %+v, want the unchanged %+v", after, before)
	}
	if got := mustEffective(t, r, "quality"); got != "medium" {
		t.Fatalf("Effective after repeating the same capability state = %q, want medium", got)
	}
}

func TestKeysAreClippedIndependently(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high", "ultra"})
	mustDeclare(t, r, "shadowQuality", []string{"off", "low", "high"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapUnsupported)
	mustCapability(t, r, "quality", "high", impl.CapUnsupported)
	mustCapability(t, r, "quality", "ultra", impl.CapUnsupported)
	mustCapability(t, r, "shadowQuality", "off", impl.CapUnsupported)
	mustCapability(t, r, "shadowQuality", "low", impl.CapUnsupported)
	mustCapability(t, r, "shadowQuality", "high", impl.CapSupported)

	mustUser(t, r, "quality", "ultra")
	mustUser(t, r, "shadowQuality", "high")
	if got := mustEffective(t, r, "quality"); got != "low" {
		t.Fatalf("Effective(quality) = %q, want low", got)
	}
	if got := mustEffective(t, r, "shadowQuality"); got != "high" {
		t.Fatalf("Effective(shadowQuality) = %q, want high", got)
	}
	if stats := r.Stats(); stats.Keys != 2 || stats.WithUser != 2 || stats.Resolved != 2 || stats.Fallbacks != 1 {
		t.Fatalf("Stats with two independent keys = %+v, want two resolved keys and one fallback", stats)
	}

	if err := r.SetCapability("quality", "low", impl.CapUnsupported); !errors.Is(err, impl.ErrNoSupportedValue) {
		t.Fatalf("retiring the last supported quality value error = %v, want ErrNoSupportedValue", err)
	}
	if got := mustEffective(t, r, "shadowQuality"); got != "high" {
		t.Fatalf("Effective(shadowQuality) after quality lost support = %q, want high", got)
	}
	if got := mustUserValue(t, r, "quality"); got != "ultra" {
		t.Fatalf("UserValue(quality) after losing support = %q, want ultra", got)
	}
	if stats := r.Stats(); stats.Keys != 2 || stats.WithUser != 2 || stats.Resolved != 1 || stats.Fallbacks != 0 {
		t.Fatalf("Stats after quality lost support = %+v, want only shadowQuality resolved", stats)
	}
}

func TestApplyReportsDeclarationOrderAndIsRepeatable(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high", "ultra"})
	mustDeclare(t, r, "shadowQuality", []string{"off", "low", "high"})
	mustDeclare(t, r, "frameCap", []string{"cap30", "cap60", "cap120"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapUnsupported)
	mustCapability(t, r, "quality", "high", impl.CapUnsupported)
	mustCapability(t, r, "quality", "ultra", impl.CapUnsupported)
	mustCapability(t, r, "shadowQuality", "off", impl.CapUnsupported)
	mustCapability(t, r, "shadowQuality", "low", impl.CapSupported)
	mustCapability(t, r, "shadowQuality", "high", impl.CapUnsupported)
	mustCapability(t, r, "frameCap", "cap30", impl.CapUnsupported)
	mustCapability(t, r, "frameCap", "cap60", impl.CapSupported)
	mustCapability(t, r, "frameCap", "cap120", impl.CapUnsupported)

	mustUser(t, r, "quality", "ultra")
	mustUser(t, r, "shadowQuality", "high")
	mustUser(t, r, "frameCap", "cap120")

	first, err := r.Apply()
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	want := []struct {
		key       string
		user      string
		effective string
	}{
		{key: "quality", user: "ultra", effective: "low"},
		{key: "shadowQuality", user: "high", effective: "low"},
		{key: "frameCap", user: "cap120", effective: "cap60"},
	}
	if len(first.Results) != len(want) {
		t.Fatalf("Apply result count = %d, want %d", len(first.Results), len(want))
	}
	for index, expected := range want {
		result := first.Results[index]
		if result.Key != expected.key || result.UserValue != expected.user || result.EffectiveValue != expected.effective || !result.Supported {
			t.Fatalf("Apply result[%d] = %+v, want key=%q user=%q effective=%q supported", index, result, expected.key, expected.user, expected.effective)
		}
	}

	second, err := r.Apply()
	if err != nil {
		t.Fatalf("repeated Apply failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("repeated Apply = %+v, want the unchanged %+v", second, first)
	}
}

func TestBackfillTouchesOnlyEffectiveLayer(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high", "ultra"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapUnsupported)
	mustCapability(t, r, "quality", "high", impl.CapUnsupported)
	mustCapability(t, r, "quality", "ultra", impl.CapUnsupported)
	mustUser(t, r, "quality", "ultra")

	if err := r.Backfill("quality"); err != nil {
		t.Fatalf("Backfill failed: %v", err)
	}
	if got := mustUserValue(t, r, "quality"); got != "ultra" {
		t.Fatalf("UserValue after Backfill = %q, want ultra", got)
	}
	if got := mustEffective(t, r, "quality"); got != "low" {
		t.Fatalf("Effective after Backfill = %q, want low", got)
	}
	if stats := r.Stats(); stats.Backfills != 1 {
		t.Fatalf("Stats after Backfill = %+v, want one backfill", stats)
	}

	blocked := newResolver(t)
	mustDeclare(t, blocked, "quality", []string{"low", "medium", "high", "ultra"})
	if err := blocked.Backfill("quality"); !errors.Is(err, impl.ErrBackfillDenied) {
		t.Fatalf("Backfill without a player value error = %v, want ErrBackfillDenied", err)
	}
	mustCapability(t, blocked, "quality", "low", impl.CapUnsupported)
	mustCapability(t, blocked, "quality", "medium", impl.CapUnsupported)
	mustCapability(t, blocked, "quality", "high", impl.CapUnsupported)
	mustCapability(t, blocked, "quality", "ultra", impl.CapUnsupported)
	if err := blocked.SetUser("quality", "medium"); !errors.Is(err, impl.ErrNoSupportedValue) {
		t.Fatalf("SetUser without a supported value error = %v, want ErrNoSupportedValue", err)
	}
	if err := blocked.Backfill("quality"); !errors.Is(err, impl.ErrBackfillDenied) {
		t.Fatalf("Backfill without a legal effective value error = %v, want ErrBackfillDenied", err)
	}
	if stats := blocked.Stats(); stats.Backfills != 0 || stats.WithUser != 1 {
		t.Fatalf("Stats after denied Backfill = %+v, want one player value and no backfill", stats)
	}
	if got := mustUserValue(t, blocked, "quality"); got != "medium" {
		t.Fatalf("UserValue after denied Backfill = %q, want medium", got)
	}
}

func TestSnapshotRestorePreservesBothLayersAndCapabilities(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high", "ultra"})
	mustDeclare(t, r, "shadowQuality", []string{"off", "low", "high"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapUnsupported)
	mustCapability(t, r, "quality", "high", impl.CapUnsupported)
	mustCapability(t, r, "quality", "ultra", impl.CapUnsupported)
	mustCapability(t, r, "shadowQuality", "off", impl.CapUnsupported)
	mustCapability(t, r, "shadowQuality", "low", impl.CapSupported)
	mustCapability(t, r, "shadowQuality", "high", impl.CapUnsupported)
	mustUser(t, r, "quality", "ultra")
	mustUser(t, r, "shadowQuality", "high")

	first, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(first) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newResolver(t)
	if err := restored.Restore(first); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	want := []struct {
		key       string
		user      string
		effective string
	}{
		{key: "quality", user: "ultra", effective: "low"},
		{key: "shadowQuality", user: "high", effective: "low"},
	}
	for _, expected := range want {
		if got := mustUserValue(t, restored, expected.key); got != expected.user {
			t.Fatalf("restored UserValue(%q) = %q, want %q", expected.key, got, expected.user)
		}
		if got := mustEffective(t, restored, expected.key); got != expected.effective {
			t.Fatalf("restored Effective(%q) = %q, want %q", expected.key, got, expected.effective)
		}
	}
	if stats := restored.Stats(); stats.Keys != 2 || stats.WithUser != 2 || stats.Resolved != 2 || stats.Fallbacks != 2 {
		t.Fatalf("restored Stats = %+v, want two resolved keys with two fallbacks", stats)
	}

	report, err := restored.Apply()
	if err != nil {
		t.Fatalf("Apply after Restore failed: %v", err)
	}
	if len(report.Results) != 2 || report.Results[0].Key != "quality" || report.Results[1].Key != "shadowQuality" {
		t.Fatalf("Apply after Restore = %+v, want quality then shadowQuality", report.Results)
	}
	if report.Results[0].EffectiveValue != "low" || report.Results[1].EffectiveValue != "low" {
		t.Fatalf("Apply after Restore effective values = %q/%q, want low/low", report.Results[0].EffectiveValue, report.Results[1].EffectiveValue)
	}

	second, err := restored.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after Restore failed: %v", err)
	}
	if string(first) != string(second) {
		t.Fatalf("snapshot after Restore = %s, want the original %s", second, first)
	}
}

func TestRestoreRejectsInvalidSnapshotWithoutChangingState(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapSupported)
	mustCapability(t, r, "quality", "high", impl.CapSupported)
	mustUser(t, r, "quality", "high")

	before, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	badSnapshots := [][]byte{
		[]byte("{not-json"),
		[]byte(`{"version":1}`),
		[]byte(`{"version":1,"entries":[{"key":"","values":["low"],"user_set":true,"user_value":"low","has_effective":true,"effective_value":"low"}],"backfills":0}`),
		[]byte(`{"version":1,"entries":[{"key":"quality","values":["low","high"],"user_set":true,"user_value":"ultra","has_effective":true,"effective_value":"low"}],"backfills":0}`),
	}
	for _, data := range badSnapshots {
		if err := r.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%s) error = %v, want ErrInvalidSnapshot", data, err)
		}
	}

	if got := mustUserValue(t, r, "quality"); got != "high" {
		t.Fatalf("UserValue after rejected Restore = %q, want high", got)
	}
	if got := mustEffective(t, r, "quality"); got != "high" {
		t.Fatalf("Effective after rejected Restore = %q, want high", got)
	}
	after, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after rejected Restore failed: %v", err)
	}
	if string(before) != string(after) {
		t.Fatalf("snapshot after rejected Restore = %s, want the unchanged %s", after, before)
	}
}

func TestConcurrentApplyObservesConsistentLayers(t *testing.T) {
	r := newResolver(t)
	mustDeclare(t, r, "quality", []string{"low", "medium", "high"})
	mustCapability(t, r, "quality", "low", impl.CapSupported)
	mustCapability(t, r, "quality", "medium", impl.CapSupported)
	mustCapability(t, r, "quality", "high", impl.CapSupported)
	mustUser(t, r, "quality", "low")

	const readers = 8
	const loops = 120
	start := make(chan struct{})
	problems := make(chan string, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				report, err := r.Apply()
				if err != nil {
					problems <- fmt.Sprintf("Apply failed: %v", err)
					return
				}
				if len(report.Results) != 1 {
					problems <- fmt.Sprintf("Apply result count = %d, want 1", len(report.Results))
					return
				}
				result := report.Results[0]
				if !result.Supported || result.UserValue != result.EffectiveValue {
					problems <- fmt.Sprintf("mixed layers: user=%q effective=%q supported=%v", result.UserValue, result.EffectiveValue, result.Supported)
					return
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)

	for round := 0; round < loops; round++ {
		value := "low"
		if round%2 == 1 {
			value = "high"
		}
		if err := r.SetUser("quality", value); err != nil {
			t.Fatalf("SetUser(%q) during concurrent reads failed: %v", value, err)
		}
	}
	wg.Wait()
	close(problems)
	for problem := range problems {
		t.Fatal(problem)
	}
	if got := mustEffective(t, r, "quality"); got != "high" {
		t.Fatalf("Effective after the last SetUser(high) = %q, want high", got)
	}
}
