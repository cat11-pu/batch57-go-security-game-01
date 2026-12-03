package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-04"
)

func newGate(t *testing.T) *impl.LicenseAllowVersionGate {
	t.Helper()
	g := impl.NewLicenseAllowVersionGate()
	if g == nil {
		t.Fatal("NewLicenseAllowVersionGate returned nil")
	}
	return g
}

func registerKnown(t *testing.T, g *impl.LicenseAllowVersionGate, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := g.RegisterKnown(id); err != nil {
			t.Fatalf("RegisterKnown(%q) failed: %v", id, err)
		}
	}
}

func setPolicy(t *testing.T, g *impl.LicenseAllowVersionGate, version string) {
	t.Helper()
	if err := g.SetPolicyVersion(version); err != nil {
		t.Fatalf("SetPolicyVersion(%q) failed: %v", version, err)
	}
}

func assess(t *testing.T, g *impl.LicenseAllowVersionGate, component, license string) {
	t.Helper()
	if err := g.Assess(component, license); err != nil {
		t.Fatalf("Assess(%q, %q) failed: %v", component, license, err)
	}
}

func allow(t *testing.T, g *impl.LicenseAllowVersionGate, license, approver, version string) {
	t.Helper()
	if err := g.Allow(license, approver, version); err != nil {
		t.Fatalf("Allow(%q, %q, %q) failed: %v", license, approver, version, err)
	}
}

func mustAllowed(t *testing.T, g *impl.LicenseAllowVersionGate, component string) impl.Verdict {
	t.Helper()
	verdict, err := g.Verdict(component)
	if err != nil {
		t.Fatalf("Verdict(%q) failed: %v", component, err)
	}
	if verdict.Status != impl.VerdictAllowed {
		t.Fatalf("Verdict(%q) status = %q, want %q", component, verdict.Status, impl.VerdictAllowed)
	}
	return verdict
}

func mustBlocked(t *testing.T, g *impl.LicenseAllowVersionGate, component string) impl.Verdict {
	t.Helper()
	verdict, err := g.Verdict(component)
	if !errors.Is(err, impl.ErrNotAllowed) {
		t.Fatalf("Verdict(%q) error = %v, want ErrNotAllowed", component, err)
	}
	if verdict.Status != impl.VerdictBlocked {
		t.Fatalf("Verdict(%q) status = %q, want %q", component, verdict.Status, impl.VerdictBlocked)
	}
	return verdict
}

func hasID(list []string, id string) bool {
	for _, item := range list {
		if item == id {
			return true
		}
	}
	return false
}

func sameIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func allowRecordCount(state impl.GateState, license, version string) int {
	count := 0
	for _, record := range state.Allows {
		if record.License == license && record.PolicyVersion == version {
			count++
		}
	}
	return count
}

func TestRegisterKnownIsIdempotent(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT")
	registerKnown(t, g, "component-alpha")
	if stats := g.Stats(); stats.Known != 2 {
		t.Fatalf("Stats().Known = %d, want 2", stats.Known)
	}
	setPolicy(t, g, "v1")
	assess(t, g, "component-alpha", "MIT")
	mustBlocked(t, g, "component-alpha")
}

func TestAssessRejectsUnknownIdentifiers(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT")
	setPolicy(t, g, "v1")

	if err := g.Assess("component-missing", "MIT"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("Assess with an unknown component error = %v, want ErrUnknownComponent", err)
	}
	if err := g.Assess("component-alpha", "GPL-9.9"); !errors.Is(err, impl.ErrUnknownLicense) {
		t.Fatalf("Assess with an unknown license error = %v, want ErrUnknownLicense", err)
	}
	if verdict, err := g.Verdict("component-missing"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("Verdict(%q) = (%+v, %v), want ErrUnknownComponent", "component-missing", verdict, err)
	}

	assess(t, g, "component-alpha", "MIT")
	mustBlocked(t, g, "component-alpha")
	if pending := g.Pending(); !hasID(pending, "component-alpha") {
		t.Fatalf("Pending() = %v, want it to contain component-alpha", pending)
	}
}

func TestAllowRequiresApprover(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT")
	setPolicy(t, g, "v1")
	assess(t, g, "component-alpha", "MIT")

	if err := g.Allow("MIT", "", "v1"); !errors.Is(err, impl.ErrApproverRequired) {
		t.Fatalf("Allow without an approver error = %v, want ErrApproverRequired", err)
	}
	mustBlocked(t, g, "component-alpha")
	if stats := g.Stats(); stats.EffectiveAllows != 0 {
		t.Fatalf("EffectiveAllows after a rejected allow = %d, want 0", stats.EffectiveAllows)
	}

	allow(t, g, "MIT", "alice", "v1")
	if verdict := mustAllowed(t, g, "component-alpha"); verdict.License != "MIT" {
		t.Fatalf("allowed verdict license = %q, want MIT", verdict.License)
	}
}

func TestAllowRequiresCurrentPolicyVersion(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT")
	setPolicy(t, g, "v2")

	if err := g.Allow("MIT", "alice", "v1"); !errors.Is(err, impl.ErrPolicyVersionMismatch) {
		t.Fatalf("Allow for an older policy version error = %v, want ErrPolicyVersionMismatch", err)
	}
	if stats := g.Stats(); stats.EffectiveAllows != 0 {
		t.Fatalf("EffectiveAllows after a mismatched allow = %d, want 0", stats.EffectiveAllows)
	}

	allow(t, g, "MIT", "alice", "v2")
	if stats := g.Stats(); stats.EffectiveAllows != 1 {
		t.Fatalf("EffectiveAllows after a matching allow = %d, want 1", stats.EffectiveAllows)
	}
}

func TestDuplicateAllowDoesNotOverwrite(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "MIT")
	setPolicy(t, g, "v1")
	allow(t, g, "MIT", "alice", "v1")

	if err := g.Allow("MIT", "alice", "v1"); !errors.Is(err, impl.ErrDuplicateAllow) {
		t.Fatalf("duplicate Allow error = %v, want ErrDuplicateAllow", err)
	}
	state, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if got := allowRecordCount(state, "MIT", "v1"); got != 1 {
		t.Fatalf("allow records for MIT at v1 = %d, want 1", got)
	}
	for _, record := range state.Allows {
		if record.License == "MIT" && record.PolicyVersion == "v1" && record.Approver != "alice" {
			t.Fatalf("the duplicate Allow replaced the original approver: %+v", record)
		}
	}
}

func TestAllowRejectsUnknownLicense(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha")
	setPolicy(t, g, "v1")

	if err := g.Allow("BSD-9", "alice", "v1"); !errors.Is(err, impl.ErrUnknownLicense) {
		t.Fatalf("Allow for an unknown license error = %v, want ErrUnknownLicense", err)
	}
	if stats := g.Stats(); stats.EffectiveAllows != 0 {
		t.Fatalf("EffectiveAllows after an unknown license = %d, want 0", stats.EffectiveAllows)
	}
	if err := g.Assess("component-alpha", "BSD-9"); !errors.Is(err, impl.ErrUnknownLicense) {
		t.Fatalf("Assess against an unknown license error = %v, want ErrUnknownLicense", err)
	}
	mustBlocked(t, g, "component-alpha")
}

func TestPolicyVersionChangeRetiresOldAllow(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT")
	setPolicy(t, g, "v1")
	assess(t, g, "component-alpha", "MIT")
	allow(t, g, "MIT", "alice", "v1")
	mustAllowed(t, g, "component-alpha")

	setPolicy(t, g, "v2")
	mustBlocked(t, g, "component-alpha")
	if stats := g.Stats(); stats.EffectiveAllows != 0 {
		t.Fatalf("EffectiveAllows after the version change = %d, want 0", stats.EffectiveAllows)
	}
	if pending := g.Pending(); !hasID(pending, "component-alpha") {
		t.Fatalf("Pending() after the version change = %v, want it to contain component-alpha", pending)
	}
	state, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if got := allowRecordCount(state, "MIT", "v1"); got != 1 {
		t.Fatalf("audit records for MIT at v1 = %d, want 1", got)
	}
}

func TestReallowUnderNewVersionConcludes(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT")
	setPolicy(t, g, "v1")
	assess(t, g, "component-alpha", "MIT")
	allow(t, g, "MIT", "alice", "v1")
	mustAllowed(t, g, "component-alpha")

	setPolicy(t, g, "v2")
	assess(t, g, "component-alpha", "MIT")
	mustBlocked(t, g, "component-alpha")
	allow(t, g, "MIT", "bob", "v2")
	verdict := mustAllowed(t, g, "component-alpha")
	if verdict.PolicyVersion != "v2" {
		t.Fatalf("allowed verdict policy version = %q, want v2", verdict.PolicyVersion)
	}
	if stats := g.Stats(); stats.EffectiveAllows != 1 {
		t.Fatalf("EffectiveAllows under v2 = %d, want 1", stats.EffectiveAllows)
	}
	state, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if got := allowRecordCount(state, "MIT", "v1"); got != 1 {
		t.Fatalf("audit records for MIT at v1 = %d, want 1", got)
	}
	if got := allowRecordCount(state, "MIT", "v2"); got != 1 {
		t.Fatalf("allow records for MIT at v2 = %d, want 1", got)
	}
}

func TestReevaluateRefreshesStaleAssessment(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT")
	setPolicy(t, g, "v1")
	assess(t, g, "component-alpha", "MIT")
	allow(t, g, "MIT", "alice", "v1")
	mustAllowed(t, g, "component-alpha")

	setPolicy(t, g, "v2")
	allow(t, g, "MIT", "bob", "v2")
	mustBlocked(t, g, "component-alpha")

	if err := g.Reevaluate(); err != nil {
		t.Fatalf("Reevaluate failed: %v", err)
	}
	mustAllowed(t, g, "component-alpha")
	if stats := g.Stats(); stats.EffectiveAllows != 1 {
		t.Fatalf("EffectiveAllows after Reevaluate = %d, want 1", stats.EffectiveAllows)
	}
}

func TestRevokeOnlyCurrentVersionAllow(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT", "never-allowed")
	setPolicy(t, g, "v1")
	assess(t, g, "component-alpha", "MIT")
	allow(t, g, "MIT", "alice", "v1")
	mustAllowed(t, g, "component-alpha")

	if err := g.Revoke("MIT"); err != nil {
		t.Fatalf("Revoke of the current allow failed: %v", err)
	}
	mustBlocked(t, g, "component-alpha")
	if stats := g.Stats(); stats.EffectiveAllows != 0 || stats.RevokedAllows != 1 {
		t.Fatalf("Stats after Revoke = %+v, want no effective allow and one revoked record", stats)
	}
	if err := g.Revoke("MIT"); err != nil {
		t.Fatalf("repeated Revoke failed: %v", err)
	}

	setPolicy(t, g, "v2")
	if err := g.Revoke("MIT"); !errors.Is(err, impl.ErrNotAllowed) {
		t.Fatalf("Revoke of a record outside the current version error = %v, want ErrNotAllowed", err)
	}
	if err := g.Revoke("never-allowed"); !errors.Is(err, impl.ErrNotAllowed) {
		t.Fatalf("Revoke without any allow record error = %v, want ErrNotAllowed", err)
	}
}

func TestSetPolicyVersionValidationAndIdempotence(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT")
	setPolicy(t, g, "v1")
	assess(t, g, "component-alpha", "MIT")
	allow(t, g, "MIT", "alice", "v1")
	mustAllowed(t, g, "component-alpha")

	if err := g.SetPolicyVersion(""); err == nil {
		t.Fatal("SetPolicyVersion(\"\") returned nil, want an error")
	}
	mustAllowed(t, g, "component-alpha")

	setPolicy(t, g, "v1")
	mustAllowed(t, g, "component-alpha")
	if stats := g.Stats(); stats.EffectiveAllows != 1 {
		t.Fatalf("EffectiveAllows after repeating the same version = %d, want 1", stats.EffectiveAllows)
	}
}

func TestVerdictDefaultsToBlocked(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "component-beta", "MIT")
	setPolicy(t, g, "v1")

	if _, err := g.Verdict("component-missing"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("Verdict on an unknown component error = %v, want ErrUnknownComponent", err)
	}
	mustBlocked(t, g, "component-beta")

	assess(t, g, "component-alpha", "MIT")
	mustBlocked(t, g, "component-alpha")

	allow(t, g, "MIT", "alice", "v1")
	mustAllowed(t, g, "component-alpha")
	mustBlocked(t, g, "component-beta")
}

func TestPendingReturnsLexicographicOrder(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "zulu", "alpha", "mike", "MIT")
	setPolicy(t, g, "v1")
	assess(t, g, "zulu", "MIT")
	assess(t, g, "alpha", "MIT")
	assess(t, g, "mike", "MIT")

	pending := g.Pending()
	index := map[string]int{}
	for i, id := range pending {
		index[id] = i
	}
	for _, want := range []string{"alpha", "mike", "zulu"} {
		if _, ok := index[want]; !ok {
			t.Fatalf("Pending() = %v, want it to contain %q", pending, want)
		}
	}
	if !(index["alpha"] < index["mike"] && index["mike"] < index["zulu"]) {
		t.Fatalf("Pending() = %v, want alpha, mike and zulu in ascending order", pending)
	}
}

func TestSnapshotRestoreContinuesEvaluation(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "component-alpha", "MIT")
	setPolicy(t, g, "v1")
	assess(t, g, "component-alpha", "MIT")
	allow(t, g, "MIT", "alice", "v1")
	mustAllowed(t, g, "component-alpha")

	state, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if state.PolicyVersion != "v1" {
		t.Fatalf("snapshot policy version = %q, want v1", state.PolicyVersion)
	}
	if len(state.Allows) == 0 || len(state.Verdicts) == 0 {
		t.Fatalf("snapshot = %+v, want allow records and verdicts", state)
	}

	restored := newGate(t)
	if err := restored.Restore(state); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	mustAllowed(t, restored, "component-alpha")
	if stats := restored.Stats(); stats.EffectiveAllows != 1 {
		t.Fatalf("restored EffectiveAllows = %d, want 1", stats.EffectiveAllows)
	}

	if err := restored.Restore(impl.GateState{}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty state error = %v, want ErrInvalidSnapshot", err)
	}
	mustAllowed(t, restored, "component-alpha")

	setPolicy(t, restored, "v2")
	mustBlocked(t, restored, "component-alpha")
}

func TestConcurrentQueriesSeeWholeReevaluate(t *testing.T) {
	g := newGate(t)
	registerKnown(t, g, "svc-a", "svc-b", "svc-c", "MIT")
	setPolicy(t, g, "v1")
	for _, component := range []string{"svc-a", "svc-b", "svc-c"} {
		assess(t, g, component, "MIT")
	}
	allow(t, g, "MIT", "alice", "v1")
	for _, component := range []string{"svc-a", "svc-b", "svc-c"} {
		mustAllowed(t, g, component)
	}

	setPolicy(t, g, "v2")
	allow(t, g, "MIT", "bob", "v2")
	for _, component := range []string{"svc-a", "svc-b", "svc-c"} {
		mustBlocked(t, g, component)
	}
	if stats := g.Stats(); stats.Allowed != 0 {
		t.Fatalf("Stats().Allowed before Reevaluate = %d, want 0", stats.Allowed)
	}
	pre := g.Pending()

	type observation struct {
		pending []string
		allowed int
	}
	const readers = 8
	const loops = 100
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				out <- observation{pending: g.Pending(), allowed: g.Stats().Allowed}
			}
		}()
	}
	close(start)
	if err := g.Reevaluate(); err != nil {
		t.Fatalf("Reevaluate failed: %v", err)
	}
	wg.Wait()
	close(out)

	for _, component := range []string{"svc-a", "svc-b", "svc-c"} {
		mustAllowed(t, g, component)
	}
	if stats := g.Stats(); stats.Allowed != 3 {
		t.Fatalf("Stats().Allowed after Reevaluate = %d, want 3", stats.Allowed)
	}
	post := g.Pending()
	if sameIDs(pre, post) {
		t.Fatalf("Pending() did not change across Reevaluate: %v", post)
	}

	observed := 0
	for obs := range out {
		observed++
		switch {
		case sameIDs(obs.pending, pre) && obs.allowed == 0:
		case sameIDs(obs.pending, post) && obs.allowed == 3:
		default:
			t.Fatalf("observed a mixed state: pending=%v allowed=%d, want %v/%d or %v/%d",
				obs.pending, obs.allowed, pre, 0, post, 3)
		}
	}
	if observed != readers*loops {
		t.Fatalf("observed %d states, want %d", observed, readers*loops)
	}
}
