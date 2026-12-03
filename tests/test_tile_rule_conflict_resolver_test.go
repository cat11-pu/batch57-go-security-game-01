package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-13"
)

func newResolver(t *testing.T, defaultVariant string) *impl.TileRuleConflictResolver {
	t.Helper()
	r := impl.NewTileRuleConflictResolver(defaultVariant)
	if r == nil {
		t.Fatal("NewTileRuleConflictResolver returned nil")
	}
	return r
}

func mustAddRule(t *testing.T, r *impl.TileRuleConflictResolver, id, mask, terrain, variant string, priority, specificity int) {
	t.Helper()
	if err := r.AddRule(id, mask, terrain, variant, priority, specificity); err != nil {
		t.Fatalf("AddRule(%q, %q, %q, %q, %d, %d) failed: %v", id, mask, terrain, variant, priority, specificity, err)
	}
}

func resolveVariant(t *testing.T, r *impl.TileRuleConflictResolver, mask, terrain string) string {
	t.Helper()
	got, err := r.Resolve(mask, terrain)
	if err != nil {
		t.Fatalf("Resolve(%q, %q) failed: %v", mask, terrain, err)
	}
	return got
}

func explainChain(t *testing.T, r *impl.TileRuleConflictResolver, mask, terrain string) []string {
	t.Helper()
	chain, err := r.Explain(mask, terrain)
	if err != nil {
		t.Fatalf("Explain(%q, %q) failed: %v", mask, terrain, err)
	}
	return chain
}

func TestAddRuleValidationAndDuplicate(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "corner-a", "nw", "grass", "outer-a", 4, 2)
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-a" {
		t.Fatalf("Resolve after the first add = %q, want outer-a", got)
	}
	before := r.Stats()

	blank := []struct{ id, mask, terrain, variant string }{
		{"", "nw", "grass", "outer-b"},
		{"corner-b", "", "grass", "outer-b"},
		{"corner-b", "nw", "", "outer-b"},
		{"corner-b", "nw", "grass", ""},
	}
	for _, tc := range blank {
		if err := r.AddRule(tc.id, tc.mask, tc.terrain, tc.variant, 9, 9); !errors.Is(err, impl.ErrInvalidRule) {
			t.Fatalf("AddRule(%q, %q, %q, %q) error = %v, want ErrInvalidRule", tc.id, tc.mask, tc.terrain, tc.variant, err)
		}
	}
	if err := r.AddRule("corner-a", "nw", "grass", "outer-z", 9, 9); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("duplicate add error = %v, want ErrDuplicateRule", err)
	}

	// A rejected add must leave the cached result and its counters alone.
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-a" {
		t.Fatalf("Resolve after the rejected adds = %q, want outer-a", got)
	}
	kept := r.Stats()
	if kept.Hits != before.Hits {
		t.Fatalf("a rejected add dropped cached results: hits %d -> %d", before.Hits, kept.Hits)
	}
	if kept.Queries != before.Queries+1 {
		t.Fatalf("queries after a cached lookup = %d, want %d", kept.Queries, before.Queries+1)
	}

	if err := r.DisableRule("corner-a"); err != nil {
		t.Fatalf("DisableRule(corner-a) failed: %v", err)
	}
	if err := r.AddRule("corner-a", "nw", "grass", "outer-z", 9, 9); !errors.Is(err, impl.ErrDuplicateRule) {
		t.Fatalf("re-add of a disabled identifier error = %v, want ErrDuplicateRule", err)
	}
	if err := r.EnableRule("corner-a"); err != nil {
		t.Fatalf("EnableRule(corner-a) failed: %v", err)
	}
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-a" {
		t.Fatalf("Resolve after re-enabling = %q, want outer-a", got)
	}
	after := r.Stats()
	if after.Hits != kept.Hits+1 {
		t.Fatalf("hits after re-enabling = %d, want %d", after.Hits, kept.Hits+1)
	}
}

func TestResolvePrefersHigherPriority(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "broad", "nw", "grass", "edge-variant", 30, 9)
	mustAddRule(t, r, "narrow", "nw", "grass", "outer-variant", 40, 1)
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-variant" {
		t.Fatalf("Resolve = %q, want outer-variant from the higher priority rule", got)
	}
	chain := explainChain(t, r, "nw", "grass")
	want := []string{"narrow", "broad"}
	if len(chain) != len(want) {
		t.Fatalf("chain = %v, want %v", chain, want)
	}
	for i := range want {
		if chain[i] != want[i] {
			t.Fatalf("chain = %v, want %v", chain, want)
		}
	}
}

func TestResolvePrefersHigherSpecificity(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "generic", "nw", "grass", "edge-variant", 20, 1)
	mustAddRule(t, r, "special", "nw", "grass", "outer-variant", 20, 6)
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-variant" {
		t.Fatalf("Resolve = %q, want outer-variant from the more specific rule", got)
	}
	chain := explainChain(t, r, "nw", "grass")
	if len(chain) != 2 || chain[0] != "special" || chain[1] != "generic" {
		t.Fatalf("chain = %v, want [special generic]", chain)
	}
}

func TestExplainChainOrderIsStableUnderRepeat(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "beta", "1111", "grass", "v-beta", 9, 1)
	mustAddRule(t, r, "alpha", "1111", "grass", "v-alpha", 5, 9)
	mustAddRule(t, r, "gamma", "1111", "grass", "v-gamma", 5, 2)
	if got := resolveVariant(t, r, "1111", "grass"); got != "v-beta" {
		t.Fatalf("Resolve = %q, want v-beta", got)
	}
	want := []string{"beta", "alpha", "gamma"}
	for round := 0; round < 3; round++ {
		chain := explainChain(t, r, "1111", "grass")
		if len(chain) != len(want) {
			t.Fatalf("round %d chain length = %d, want %d (%v)", round, len(chain), len(want), chain)
		}
		for i := range want {
			if chain[i] != want[i] {
				t.Fatalf("round %d chain = %v, want %v", round, chain, want)
			}
		}
		ids, err := r.Candidates("1111", "grass")
		if err != nil {
			t.Fatalf("Candidates failed: %v", err)
		}
		sort.Strings(ids)
		if len(ids) != 3 || ids[0] != "alpha" || ids[1] != "beta" || ids[2] != "gamma" {
			t.Fatalf("round %d Candidates = %v, want alpha beta gamma", round, ids)
		}
		if got := resolveVariant(t, r, "1111", "grass"); got != "v-beta" {
			t.Fatalf("round %d Resolve = %q, want v-beta", round, got)
		}
	}
}

func TestDefaultFallbackAndMissingDefault(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "corner-a", "ne", "sand", "outer-a", 3, 1)
	if got := resolveVariant(t, r, "nw", "sand"); got != "void-tile" {
		t.Fatalf("fallback Resolve = %q, want void-tile", got)
	}
	if stats := r.Stats(); stats.Fallbacks != 1 || stats.Hits != 0 {
		t.Fatalf("stats after one fallback = %+v, want Fallbacks=1 Hits=0", stats)
	}

	empty := newResolver(t, "")
	mustAddRule(t, empty, "corner-a", "ne", "sand", "outer-a", 3, 1)
	if got := resolveVariant(t, empty, "ne", "sand"); got != "outer-a" {
		t.Fatalf("Resolve with a matching rule and no default = %q, want outer-a", got)
	}
	if _, err := empty.Resolve("nw", "sand"); !errors.Is(err, impl.ErrDefaultMissing) {
		t.Fatalf("fallback with no default error = %v, want ErrDefaultMissing", err)
	}
	if _, err := empty.Explain("nw", "sand"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("Explain with no match error = %v, want ErrNoMatch", err)
	}
}

func TestDisableRuleDropsMatches(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "only", "nw", "grass", "outer-a", 3, 1)
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-a" {
		t.Fatalf("Resolve before disabling = %q, want outer-a", got)
	}
	if err := r.DisableRule("only"); err != nil {
		t.Fatalf("DisableRule(only) failed: %v", err)
	}
	if got := resolveVariant(t, r, "nw", "grass"); got != "void-tile" {
		t.Fatalf("Resolve after disabling the only match = %q, want void-tile", got)
	}
	if _, err := r.Explain("nw", "grass"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("Explain after disabling the only match error = %v, want ErrNoMatch", err)
	}
	if _, err := r.Candidates("nw", "grass"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("Candidates after disabling the only match error = %v, want ErrNoMatch", err)
	}
}

func TestEnableRuleRestoresParticipation(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "base", "nw", "grass", "edge-variant", 5, 1)
	mustAddRule(t, r, "detail", "nw", "grass", "inner-variant", 5, 4)
	if got := resolveVariant(t, r, "nw", "grass"); got != "inner-variant" {
		t.Fatalf("Resolve before disabling = %q, want inner-variant", got)
	}
	if err := r.DisableRule("detail"); err != nil {
		t.Fatalf("DisableRule(detail) failed: %v", err)
	}
	if got := resolveVariant(t, r, "nw", "grass"); got != "edge-variant" {
		t.Fatalf("Resolve with detail disabled = %q, want edge-variant", got)
	}
	if err := r.EnableRule("detail"); err != nil {
		t.Fatalf("EnableRule(detail) failed: %v", err)
	}
	if got := resolveVariant(t, r, "nw", "grass"); got != "inner-variant" {
		t.Fatalf("Resolve after re-enabling = %q, want inner-variant", got)
	}
	chain := explainChain(t, r, "nw", "grass")
	if len(chain) != 2 || chain[0] != "detail" || chain[1] != "base" {
		t.Fatalf("chain after re-enabling = %v, want [detail base]", chain)
	}
}

func TestUnknownRuleErrors(t *testing.T) {
	r := newResolver(t, "void-tile")
	if err := r.DisableRule("ghost"); !errors.Is(err, impl.ErrUnknownRule) {
		t.Fatalf("DisableRule(ghost) error = %v, want ErrUnknownRule", err)
	}
	if err := r.EnableRule("ghost"); !errors.Is(err, impl.ErrUnknownRule) {
		t.Fatalf("EnableRule(ghost) error = %v, want ErrUnknownRule", err)
	}
	if err := r.RemoveRule("ghost"); !errors.Is(err, impl.ErrUnknownRule) {
		t.Fatalf("RemoveRule(ghost) error = %v, want ErrUnknownRule", err)
	}

	mustAddRule(t, r, "corner-a", "nw", "grass", "outer-a", 3, 1)
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-a" {
		t.Fatalf("Resolve = %q, want outer-a", got)
	}
	before := r.Stats()
	if err := r.RemoveRule("ghost"); !errors.Is(err, impl.ErrUnknownRule) {
		t.Fatalf("RemoveRule(ghost) on a live resolver error = %v, want ErrUnknownRule", err)
	}
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-a" {
		t.Fatalf("Resolve after an unknown removal = %q, want outer-a", got)
	}
	after := r.Stats()
	if after.Hits != before.Hits {
		t.Fatalf("an unknown removal dropped cached results: hits %d -> %d", before.Hits, after.Hits)
	}
	if after.Queries != before.Queries+1 {
		t.Fatalf("queries after a cached lookup = %d, want %d", after.Queries, before.Queries+1)
	}
}

func TestTerrainScopedCacheInvalidation(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "grass-a", "nw", "grass", "grass-a-variant", 3, 1)
	mustAddRule(t, r, "sand-a", "nw", "sand", "sand-a-variant", 3, 1)
	if got := resolveVariant(t, r, "nw", "grass"); got != "grass-a-variant" {
		t.Fatalf("grass Resolve = %q, want grass-a-variant", got)
	}
	if got := resolveVariant(t, r, "nw", "sand"); got != "sand-a-variant" {
		t.Fatalf("sand Resolve = %q, want sand-a-variant", got)
	}
	before := r.Stats()
	if before.Queries != 2 || before.Hits != 2 {
		t.Fatalf("stats after two fresh resolutions = %+v, want Queries=2 Hits=2", before)
	}

	if err := r.Invalidate("grass"); err != nil {
		t.Fatalf("Invalidate(grass) failed: %v", err)
	}
	if got := resolveVariant(t, r, "nw", "sand"); got != "sand-a-variant" {
		t.Fatalf("sand Resolve after invalidating grass = %q, want sand-a-variant", got)
	}
	mid := r.Stats()
	if mid.Hits != before.Hits {
		t.Fatalf("invalidating grass dropped the sand cache: hits %d -> %d", before.Hits, mid.Hits)
	}
	if mid.Invalidations != before.Invalidations+1 {
		t.Fatalf("invalidations after Invalidate(grass) = %d, want %d", mid.Invalidations, before.Invalidations+1)
	}
	if got := resolveVariant(t, r, "nw", "grass"); got != "grass-a-variant" {
		t.Fatalf("grass Resolve after invalidating = %q, want grass-a-variant", got)
	}
	after := r.Stats()
	if after.Hits != mid.Hits+1 {
		t.Fatalf("hits after the grass recompute = %d, want %d", after.Hits, mid.Hits+1)
	}

	mustAddRule(t, r, "grass-b", "nw", "grass", "grass-b-variant", 9, 1)
	if got := resolveVariant(t, r, "nw", "grass"); got != "grass-b-variant" {
		t.Fatalf("grass Resolve after adding a rule = %q, want grass-b-variant", got)
	}
	if got := resolveVariant(t, r, "nw", "sand"); got != "sand-a-variant" {
		t.Fatalf("sand Resolve after adding a grass rule = %q, want sand-a-variant", got)
	}
	final := r.Stats()
	if final.Hits != after.Hits+1 {
		t.Fatalf("adding a grass rule dropped the sand cache: hits %d -> %d", after.Hits, final.Hits)
	}
	if err := r.Invalidate("lava"); !errors.Is(err, impl.ErrUnknownTerrain) {
		t.Fatalf("Invalidate on an unknown terrain error = %v, want ErrUnknownTerrain", err)
	}
}

func TestUnknownTerrainAndNoMatch(t *testing.T) {
	r := newResolver(t, "void-tile")
	if _, err := r.Resolve("nw", "lava"); !errors.Is(err, impl.ErrUnknownTerrain) {
		t.Fatalf("Resolve on an unknown terrain error = %v, want ErrUnknownTerrain", err)
	}
	if _, err := r.Explain("nw", "lava"); !errors.Is(err, impl.ErrUnknownTerrain) {
		t.Fatalf("Explain on an unknown terrain error = %v, want ErrUnknownTerrain", err)
	}
	if _, err := r.Candidates("nw", "lava"); !errors.Is(err, impl.ErrUnknownTerrain) {
		t.Fatalf("Candidates on an unknown terrain error = %v, want ErrUnknownTerrain", err)
	}
	if err := r.Invalidate("lava"); !errors.Is(err, impl.ErrUnknownTerrain) {
		t.Fatalf("Invalidate on an unknown terrain error = %v, want ErrUnknownTerrain", err)
	}

	mustAddRule(t, r, "corner-a", "ne", "sand", "outer-a", 3, 1)
	if _, err := r.Explain("nw", "sand"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("Explain with an empty chain error = %v, want ErrNoMatch", err)
	}
	if _, err := r.Candidates("nw", "sand"); !errors.Is(err, impl.ErrNoMatch) {
		t.Fatalf("Candidates with an empty chain error = %v, want ErrNoMatch", err)
	}
	if got := resolveVariant(t, r, "nw", "sand"); got != "void-tile" {
		t.Fatalf("Resolve with an empty chain = %q, want void-tile", got)
	}
	if got := resolveVariant(t, r, "ne", "sand"); got != "outer-a" {
		t.Fatalf("Resolve on the registered mask = %q, want outer-a", got)
	}
}

func TestMaskScopedRules(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "nw-rule", "nw", "grass", "outer-nw", 3, 5)
	mustAddRule(t, r, "se-rule", "se", "grass", "outer-se", 3, 5)
	mustAddRule(t, r, "ne-rule", "ne", "grass", "outer-ne", 9, 1)

	cases := []struct{ mask, id, variant string }{
		{"nw", "nw-rule", "outer-nw"},
		{"se", "se-rule", "outer-se"},
		{"ne", "ne-rule", "outer-ne"},
	}
	for _, tc := range cases {
		if got := resolveVariant(t, r, tc.mask, "grass"); got != tc.variant {
			t.Fatalf("Resolve(%q, grass) = %q, want %q", tc.mask, got, tc.variant)
		}
		chain := explainChain(t, r, tc.mask, "grass")
		if len(chain) != 1 || chain[0] != tc.id {
			t.Fatalf("chain for mask %q = %v, want [%s]", tc.mask, chain, tc.id)
		}
	}
	if got := resolveVariant(t, r, "sw", "grass"); got != "void-tile" {
		t.Fatalf("Resolve for an unregistered mask = %q, want void-tile", got)
	}
	chain := explainChain(t, r, "nw", "grass")
	if len(chain) != 1 || chain[0] != "nw-rule" {
		t.Fatalf("chain for mask nw = %v, want [nw-rule]", chain)
	}
}

func TestRemoveRuleFreesIDForReAdd(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "corner", "nw", "grass", "outer-old", 2, 1)
	if err := r.RemoveRule("corner"); err != nil {
		t.Fatalf("RemoveRule(corner) failed: %v", err)
	}
	if err := r.AddRule("corner", "nw", "grass", "", 9, 9); !errors.Is(err, impl.ErrInvalidRule) {
		t.Fatalf("re-add without a variant error = %v, want ErrInvalidRule", err)
	}
	mustAddRule(t, r, "corner", "nw", "grass", "outer-new", 9, 3)
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-new" {
		t.Fatalf("Resolve after re-adding the identifier = %q, want outer-new", got)
	}
	chain := explainChain(t, r, "nw", "grass")
	if len(chain) != 1 || chain[0] != "corner" {
		t.Fatalf("chain after re-adding = %v, want [corner]", chain)
	}
	if got := resolveVariant(t, r, "nw", "grass"); got == "outer-old" {
		t.Fatalf("Resolve still returns the removed variant %q", got)
	}
	if err := r.RemoveRule("corner"); err != nil {
		t.Fatalf("second RemoveRule(corner) failed: %v", err)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "beta", "1111", "grass", "v-beta", 9, 1)
	mustAddRule(t, r, "alpha", "1111", "grass", "v-alpha", 5, 9)
	mustAddRule(t, r, "edge", "1010", "grass", "v-edge", 1, 0)
	mustAddRule(t, r, "sand", "1111", "sand", "v-sand", 2, 2)
	if err := r.DisableRule("alpha"); err != nil {
		t.Fatalf("DisableRule(alpha) failed: %v", err)
	}

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 || !json.Valid(data) {
		t.Fatalf("Snapshot payload is not valid JSON: %q", data)
	}

	wantVariant := resolveVariant(t, r, "1111", "grass")
	wantChain := explainChain(t, r, "1111", "grass")

	restored := newResolver(t, "void-tile")
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := resolveVariant(t, restored, "1111", "grass"); got != wantVariant {
		t.Fatalf("restored Resolve = %q, want %q", got, wantVariant)
	}
	chain := explainChain(t, restored, "1111", "grass")
	if len(chain) != len(wantChain) {
		t.Fatalf("restored chain = %v, want %v", chain, wantChain)
	}
	for i := range wantChain {
		if chain[i] != wantChain[i] {
			t.Fatalf("restored chain = %v, want %v", chain, wantChain)
		}
	}
	if got := resolveVariant(t, restored, "1010", "grass"); got != "v-edge" {
		t.Fatalf("restored Resolve on mask 1010 = %q, want v-edge", got)
	}
	if got := resolveVariant(t, restored, "1111", "sand"); got != "v-sand" {
		t.Fatalf("restored Resolve on terrain sand = %q, want v-sand", got)
	}
	if got := resolveVariant(t, restored, "0000", "grass"); got != "void-tile" {
		t.Fatalf("restored fallback = %q, want void-tile", got)
	}

	if err := restored.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := restored.Restore([]byte(`{"version":0}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an unsupported snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if got := resolveVariant(t, restored, "1111", "grass"); got != wantVariant {
		t.Fatalf("Resolve after a rejected Restore = %q, want %q", got, wantVariant)
	}
	chain = explainChain(t, restored, "1111", "grass")
	for _, id := range chain {
		if id == "alpha" {
			t.Fatalf("a disabled rule is back in the chain after Restore: %v", chain)
		}
	}
}

func TestStatsCountersAccumulate(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "corner-a", "nw", "grass", "outer-a", 3, 1)
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-a" {
		t.Fatalf("Resolve = %q, want outer-a", got)
	}
	if got := resolveVariant(t, r, "nw", "grass"); got != "outer-a" {
		t.Fatalf("repeated Resolve = %q, want outer-a", got)
	}
	s := r.Stats()
	if s.Queries != 2 || s.Hits != 1 || s.Fallbacks != 0 || s.Invalidations != 0 {
		t.Fatalf("stats after a repeated matched query = %+v, want Queries=2 Hits=1 Fallbacks=0 Invalidations=0", s)
	}

	if got := resolveVariant(t, r, "se", "grass"); got != "void-tile" {
		t.Fatalf("fallback Resolve = %q, want void-tile", got)
	}
	if got := resolveVariant(t, r, "se", "grass"); got != "void-tile" {
		t.Fatalf("repeated fallback Resolve = %q, want void-tile", got)
	}
	s = r.Stats()
	if s.Queries != 4 || s.Hits != 1 || s.Fallbacks != 1 {
		t.Fatalf("stats after a repeated fallback query = %+v, want Queries=4 Hits=1 Fallbacks=1", s)
	}

	if err := r.Invalidate("grass"); err != nil {
		t.Fatalf("Invalidate(grass) failed: %v", err)
	}
	s = r.Stats()
	if s.Invalidations != 1 {
		t.Fatalf("invalidations after one Invalidate = %d, want 1", s.Invalidations)
	}
	if s.Queries != 4 || s.Hits != 1 || s.Fallbacks != 1 {
		t.Fatalf("Invalidate changed the query counters: %+v", s)
	}

	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newResolver(t, "void-tile")
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	before := restored.Stats()
	if before.Queries != 4 || before.Hits != 1 || before.Fallbacks != 1 || before.Invalidations != 1 {
		t.Fatalf("restored stats = %+v, want Queries=4 Hits=1 Fallbacks=1 Invalidations=1", before)
	}
	if got := resolveVariant(t, restored, "nw", "grass"); got != "outer-a" {
		t.Fatalf("restored Resolve = %q, want outer-a", got)
	}
	after := restored.Stats()
	if after.Queries != before.Queries+1 {
		t.Fatalf("queries after restored lookup = %d, want %d", after.Queries, before.Queries+1)
	}
	if after.Hits != before.Hits+1 {
		t.Fatalf("hits after restored lookup = %d, want %d", after.Hits, before.Hits+1)
	}
	if after.Invalidations < before.Invalidations {
		t.Fatalf("invalidations went backwards: %d -> %d", before.Invalidations, after.Invalidations)
	}
}

func TestConcurrentResolveSeesConsistentState(t *testing.T) {
	r := newResolver(t, "void-tile")
	mustAddRule(t, r, "base", "nw", "grass", "outer-base", 3, 1)
	mustAddRule(t, r, "detail", "nw", "grass", "inner-detail", 8, 1)

	const readers = 8
	const loops = 120
	start := make(chan struct{})
	results := make(chan string, readers*loops)
	failures := make(chan error, readers*loops+1)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				got, err := r.Resolve("nw", "grass")
				if err != nil {
					failures <- err
					continue
				}
				results <- got
			}
		}()
	}

	stop := make(chan struct{})
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := r.DisableRule("detail"); err != nil {
				failures <- err
				return
			}
			if err := r.EnableRule("detail"); err != nil {
				failures <- err
				return
			}
		}
	}()

	close(start)
	wg.Wait()
	close(stop)
	writer.Wait()
	close(results)
	close(failures)

	seen := 0
	for got := range results {
		seen++
		if got != "outer-base" && got != "inner-detail" {
			t.Fatalf("observed a variant that never held: %q", got)
		}
	}
	if seen != readers*loops {
		t.Fatalf("observed %d resolutions, want %d", seen, readers*loops)
	}
	for err := range failures {
		t.Fatalf("a concurrent call failed: %v", err)
	}
	if err := r.EnableRule("detail"); err != nil {
		t.Fatalf("final EnableRule(detail) failed: %v", err)
	}
	if got := resolveVariant(t, r, "nw", "grass"); got != "inner-detail" {
		t.Fatalf("final Resolve = %q, want inner-detail", got)
	}
}
