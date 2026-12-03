package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch57-go-safety-vuln-01"
)

func newResolver(t *testing.T, maxDepth, maxNodes int) *impl.LicenseOrBranchResolver {
	t.Helper()
	r := impl.NewLicenseOrBranchResolver(maxDepth, maxNodes)
	if r == nil {
		t.Fatal("NewLicenseOrBranchResolver returned nil")
	}
	return r
}

func applyPolicy(t *testing.T, r *impl.LicenseOrBranchResolver, allow, deny []string) {
	t.Helper()
	if err := r.SetPolicy(allow, deny); err != nil {
		t.Fatalf("SetPolicy(%v, %v) failed: %v", allow, deny, err)
	}
}

func registerComponent(t *testing.T, r *impl.LicenseOrBranchResolver, id, expression string) {
	t.Helper()
	if err := r.AddComponent(id, expression); err != nil {
		t.Fatalf("AddComponent(%q, %q) failed: %v", id, expression, err)
	}
}

func resolveComponent(t *testing.T, r *impl.LicenseOrBranchResolver, id string) impl.Resolution {
	t.Helper()
	res, err := r.Resolve(id)
	if err != nil {
		t.Fatalf("Resolve(%q) failed: %v", id, err)
	}
	return res
}

func TestDuplicateComponentKeepsOriginalExpression(t *testing.T) {
	r := newResolver(t, 8, 32)
	applyPolicy(t, r, []string{"MIT"}, []string{"GPL-3.0-only"})
	registerComponent(t, r, "lib-core", "MIT OR GPL-3.0-only")

	if err := r.AddComponent("lib-core", "Apache-2.0"); !errors.Is(err, impl.ErrBadExpression) {
		t.Fatalf("AddComponent on an existing identifier error = %v, want ErrBadExpression", err)
	}
	if got := r.Components(); !reflect.DeepEqual(got, []string{"lib-core"}) {
		t.Fatalf("Components() = %v, want [lib-core]", got)
	}
	res := resolveComponent(t, r, "lib-core")
	if res.Expression != "MIT OR GPL-3.0-only" {
		t.Fatalf("expression after a duplicate registration = %q, want the original one", res.Expression)
	}
	if !reflect.DeepEqual(res.Obligations, []string{"notice"}) {
		t.Fatalf("Obligations = %v, want [notice] from the kept expression", res.Obligations)
	}
}

func TestBadExpressionFormsRejected(t *testing.T) {
	r := newResolver(t, 8, 32)
	bad := []string{
		"",
		"   ",
		"MIT AND",
		"OR MIT",
		"(MIT OR Apache-2.0",
		"MIT Apache-2.0",
		"MIT AND ()",
		"MIT) AND Apache-2.0",
	}
	for _, expression := range bad {
		if err := r.AddComponent("bad", expression); !errors.Is(err, impl.ErrBadExpression) {
			t.Fatalf("AddComponent(%q) error = %v, want ErrBadExpression", expression, err)
		}
	}
	if got := r.Components(); len(got) != 0 {
		t.Fatalf("Components() = %v, want no registered component after rejected expressions", got)
	}
}

func TestValidateChecksStructureWithoutRegistration(t *testing.T) {
	r := newResolver(t, 8, 32)
	good := []string{
		"MIT",
		"(MIT)",
		"MIT OR GPL-3.0-only",
		"MIT AND Apache-2.0",
		"  MIT  AND  Apache-2.0  ",
	}
	for _, expression := range good {
		if err := r.Validate(expression); err != nil {
			t.Fatalf("Validate(%q) error = %v, want nil", expression, err)
		}
	}
	bad := []string{"", "MIT AND", "(MIT"}
	for _, expression := range bad {
		if err := r.Validate(expression); !errors.Is(err, impl.ErrBadExpression) {
			t.Fatalf("Validate(%q) error = %v, want ErrBadExpression", expression, err)
		}
	}
	if got := r.Components(); len(got) != 0 {
		t.Fatalf("Validate registered components: %v", got)
	}
	if got := r.Terms(); len(got) != 0 {
		t.Fatalf("Validate recorded license terms: %v", got)
	}
}

func TestDepthLimitRejectsRegistration(t *testing.T) {
	r := newResolver(t, 3, 64)
	deep := "MIT AND (Apache-2.0 OR (BSD-3-Clause AND (GPL-2.0-only OR MPL-2.0)))"
	if err := r.Validate(deep); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("Validate on a deep expression error = %v, want ErrDepthExceeded", err)
	}
	if err := r.AddComponent("deep", deep); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("AddComponent on a deep expression error = %v, want ErrDepthExceeded", err)
	}
	if got := r.Components(); len(got) != 0 {
		t.Fatalf("Components() = %v, want the over-depth component to stay unregistered", got)
	}
	registerComponent(t, r, "shallow", "MIT AND Apache-2.0 AND BSD-3-Clause")
	if got := r.Components(); !reflect.DeepEqual(got, []string{"shallow"}) {
		t.Fatalf("Components() = %v, want [shallow]", got)
	}
}

func TestNodeBudgetRejectsRegistration(t *testing.T) {
	r := newResolver(t, 10, 3)
	registerComponent(t, r, "small", "MIT AND Apache-2.0")
	wide := "MIT AND Apache-2.0 AND BSD-3-Clause AND GPL-2.0-only AND MPL-2.0"
	if err := r.Validate(wide); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("Validate on a wide expression error = %v, want ErrNodeBudget", err)
	}
	if err := r.AddComponent("wide", wide); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("AddComponent on a wide expression error = %v, want ErrNodeBudget", err)
	}
	if got := r.Components(); !reflect.DeepEqual(got, []string{"small"}) {
		t.Fatalf("Components() = %v, want [small]", got)
	}
}

func TestORSelectsAllowedBranchObligations(t *testing.T) {
	r := newResolver(t, 8, 32)
	applyPolicy(t, r, []string{"MIT"}, []string{"GPL-3.0-only"})
	registerComponent(t, r, "app", "MIT OR GPL-3.0-only")

	res := resolveComponent(t, r, "app")
	if res.Component != "app" || res.Expression != "MIT OR GPL-3.0-only" {
		t.Fatalf("resolution identity = %q/%q, want app/MIT OR GPL-3.0-only", res.Component, res.Expression)
	}
	if !reflect.DeepEqual(res.Selected, []string{"MIT"}) {
		t.Fatalf("Selected = %v, want [MIT] only", res.Selected)
	}
	if !reflect.DeepEqual(res.Obligations, []string{"notice"}) {
		t.Fatalf("Obligations = %v, want only the obligations of the allowed branch", res.Obligations)
	}
}

func TestORPicksLeastRestrictiveAllowedBranch(t *testing.T) {
	r := newResolver(t, 8, 32)
	applyPolicy(t, r, []string{"GPL-3.0-only", "Apache-2.0", "MIT"}, nil)
	cases := []struct {
		id         string
		expression string
		selected   string
		obligation []string
	}{
		{"dual", "GPL-3.0-only OR MIT", "MIT", []string{"notice"}},
		{"pair", "Apache-2.0 OR MIT", "MIT", []string{"notice"}},
		{"mixed", "GPL-3.0-only OR Apache-2.0", "Apache-2.0", []string{"notice", "patent-grant", "state-changes"}},
	}
	for _, c := range cases {
		registerComponent(t, r, c.id, c.expression)
	}
	for _, c := range cases {
		res := resolveComponent(t, r, c.id)
		if !reflect.DeepEqual(res.Selected, []string{c.selected}) {
			t.Fatalf("%s Selected = %v, want [%s]", c.id, res.Selected, c.selected)
		}
		if !reflect.DeepEqual(res.Obligations, c.obligation) {
			t.Fatalf("%s Obligations = %v, want %v", c.id, res.Obligations, c.obligation)
		}
	}
}

func TestANDMergesObligationsInFixedOrder(t *testing.T) {
	r := newResolver(t, 8, 32)
	applyPolicy(t, r, []string{"MIT", "Apache-2.0"}, nil)
	registerComponent(t, r, "forward", "MIT AND Apache-2.0")
	registerComponent(t, r, "reverse", "Apache-2.0 AND MIT")

	want := []string{"notice", "patent-grant", "state-changes"}
	first := resolveComponent(t, r, "forward")
	second := resolveComponent(t, r, "reverse")
	if !reflect.DeepEqual(first.Obligations, want) {
		t.Fatalf("forward Obligations = %v, want %v", first.Obligations, want)
	}
	if !reflect.DeepEqual(second.Obligations, want) {
		t.Fatalf("reverse Obligations = %v, want %v", second.Obligations, want)
	}
	if !reflect.DeepEqual(first.Obligations, second.Obligations) {
		t.Fatalf("obligation order depends on the operand order: %v vs %v", first.Obligations, second.Obligations)
	}
}

func TestDependencyPropagatesChildObligations(t *testing.T) {
	r := newResolver(t, 8, 32)
	applyPolicy(t, r, []string{"Apache-2.0", "GPL-3.0-only"}, nil)
	registerComponent(t, r, "service", "Apache-2.0")
	registerComponent(t, r, "helper", "GPL-3.0-only")
	if err := r.AddDependency("service", "helper"); err != nil {
		t.Fatalf("AddDependency failed: %v", err)
	}

	wantEdges := []impl.Edge{{Parent: "service", Child: "helper"}}
	if got := r.Edges(); !reflect.DeepEqual(got, wantEdges) {
		t.Fatalf("Edges() = %v, want %v", got, wantEdges)
	}

	want := []string{"notice", "patent-grant", "state-changes", "source-disclosure", "same-license"}
	if res := resolveComponent(t, r, "service"); !reflect.DeepEqual(res.Obligations, want) {
		t.Fatalf("service Obligations = %v, want %v", res.Obligations, want)
	}
	wantChild := []string{"notice", "source-disclosure", "same-license"}
	if res := resolveComponent(t, r, "helper"); !reflect.DeepEqual(res.Obligations, wantChild) {
		t.Fatalf("helper Obligations = %v, want %v", res.Obligations, wantChild)
	}
}

func TestMultiplePathsUnionObligationsAndTerms(t *testing.T) {
	r := newResolver(t, 8, 64)
	applyPolicy(t, r, []string{"MIT", "BSD-3-Clause", "GPL-3.0-only"}, nil)
	registerComponent(t, r, "top", "MIT")
	registerComponent(t, r, "left", "BSD-3-Clause")
	registerComponent(t, r, "right", "MIT")
	registerComponent(t, r, "base", "GPL-3.0-only")

	for _, edge := range [][2]string{{"top", "left"}, {"top", "right"}, {"left", "base"}, {"right", "base"}} {
		if err := r.AddDependency(edge[0], edge[1]); err != nil {
			t.Fatalf("AddDependency(%s, %s) failed: %v", edge[0], edge[1], err)
		}
	}

	wantEdges := []impl.Edge{
		{Parent: "left", Child: "base"},
		{Parent: "right", Child: "base"},
		{Parent: "top", Child: "left"},
		{Parent: "top", Child: "right"},
	}
	if got := r.Edges(); !reflect.DeepEqual(got, wantEdges) {
		t.Fatalf("Edges() = %v, want %v", got, wantEdges)
	}

	wantTerms := []string{"BSD-3-Clause", "GPL-3.0-only", "MIT"}
	if got := r.Terms(); !reflect.DeepEqual(got, wantTerms) {
		t.Fatalf("Terms() = %v, want %v", got, wantTerms)
	}

	want := []string{"notice", "no-endorsement", "source-disclosure", "same-license"}
	res := resolveComponent(t, r, "top")
	if !reflect.DeepEqual(res.Obligations, want) {
		t.Fatalf("top Obligations = %v, want the union %v", res.Obligations, want)
	}
}

func TestPolicyEmptyRejectedAndDenyWins(t *testing.T) {
	r := newResolver(t, 8, 32)
	applyPolicy(t, r, []string{"MIT"}, nil)
	registerComponent(t, r, "solo", "MIT")
	if _, err := r.Resolve("solo"); err != nil {
		t.Fatalf("Resolve under the active policy failed: %v", err)
	}

	if err := r.SetPolicy(nil, nil); !errors.Is(err, impl.ErrPolicyEmpty) {
		t.Fatalf("SetPolicy(nil, nil) error = %v, want ErrPolicyEmpty", err)
	}
	if _, err := r.Resolve("solo"); err != nil {
		t.Fatalf("a rejected policy changed the active policy: %v", err)
	}

	if err := r.SetPolicy([]string{"MIT"}, []string{"MIT"}); err != nil {
		t.Fatalf("SetPolicy with the same license on both sides failed: %v", err)
	}
	if _, err := r.Resolve("solo"); !errors.Is(err, impl.ErrNoAllowedBranch) {
		t.Fatalf("Resolve when deny wins error = %v, want ErrNoAllowedBranch", err)
	}
}

func TestAllBranchesDeniedFailsWholeTree(t *testing.T) {
	r := newResolver(t, 8, 32)
	applyPolicy(t, r, []string{"Apache-2.0"}, []string{"MIT", "GPL-3.0-only"})

	registerComponent(t, r, "either", "MIT OR GPL-3.0-only")
	res, err := r.Resolve("either")
	if !errors.Is(err, impl.ErrNoAllowedBranch) {
		t.Fatalf("Resolve(either) error = %v, want ErrNoAllowedBranch", err)
	}
	if len(res.Obligations) != 0 {
		t.Fatalf("failed resolution returned partial obligations %v", res.Obligations)
	}

	registerComponent(t, r, "mixed", "MIT AND Apache-2.0")
	if _, err := r.Resolve("mixed"); !errors.Is(err, impl.ErrNoAllowedBranch) {
		t.Fatalf("Resolve(mixed) error = %v, want ErrNoAllowedBranch for the whole tree", err)
	}
}

func TestCycleAndUnknownComponentErrors(t *testing.T) {
	r := newResolver(t, 8, 32)
	applyPolicy(t, r, []string{"MIT"}, nil)
	registerComponent(t, r, "one", "MIT")
	registerComponent(t, r, "two", "MIT")
	if err := r.AddDependency("one", "two"); err != nil {
		t.Fatalf("AddDependency failed: %v", err)
	}

	err := r.AddDependency("two", "one")
	if err == nil {
		_, err = r.Resolve("one")
	}
	if !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("closing the dependency loop error = %v, want ErrCycle", err)
	}

	if err := r.AddDependency("one", "ghost"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("AddDependency with an unknown child error = %v, want ErrUnknownComponent", err)
	}
	if err := r.AddDependency("ghost", "one"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("AddDependency with an unknown parent error = %v, want ErrUnknownComponent", err)
	}
	if _, err := r.Resolve("ghost"); !errors.Is(err, impl.ErrUnknownComponent) {
		t.Fatalf("Resolve on an unknown component error = %v, want ErrUnknownComponent", err)
	}
}

func TestResolveIsDeterministicAcrossRuns(t *testing.T) {
	build := func() *impl.LicenseOrBranchResolver {
		r := newResolver(t, 8, 64)
		applyPolicy(t, r, []string{"MIT", "Apache-2.0", "BSD-3-Clause", "GPL-3.0-only"}, nil)
		registerComponent(t, r, "top", "Apache-2.0 OR MIT")
		registerComponent(t, r, "left", "MIT AND BSD-3-Clause")
		registerComponent(t, r, "right", "GPL-3.0-only OR MIT")
		for _, edge := range [][2]string{{"top", "left"}, {"top", "right"}} {
			if err := r.AddDependency(edge[0], edge[1]); err != nil {
				t.Fatalf("AddDependency(%s, %s) failed: %v", edge[0], edge[1], err)
			}
		}
		return r
	}

	first := resolveComponent(t, build(), "top")
	second := resolveComponent(t, build(), "top")
	third := resolveComponent(t, build(), "top")
	if len(first.Obligations) == 0 {
		t.Fatal("Resolve returned an empty obligation set for an allowed graph")
	}
	if !reflect.DeepEqual(first, second) || !reflect.DeepEqual(first, third) {
		t.Fatalf("repeated builds disagree: %+v vs %+v vs %+v", first, second, third)
	}

	shared := build()
	again := resolveComponent(t, shared, "top")
	repeat := resolveComponent(t, shared, "top")
	if !reflect.DeepEqual(again, repeat) {
		t.Fatalf("repeated Resolve on one resolver disagrees: %+v vs %+v", again, repeat)
	}
}

func TestExplainRecordsRejectionsAndSnapshotRoundTrip(t *testing.T) {
	r := newResolver(t, 8, 32)
	applyPolicy(t, r, []string{"MIT"}, []string{"GPL-3.0-only"})
	registerComponent(t, r, "app", "MIT OR GPL-3.0-only")

	explanation, err := r.Explain("app")
	if err != nil {
		t.Fatalf("Explain failed: %v", err)
	}
	var orNode *impl.NodeRecord
	for i := range explanation.Nodes {
		if explanation.Nodes[i].Kind == impl.NodeOr {
			orNode = &explanation.Nodes[i]
			break
		}
	}
	if orNode == nil {
		t.Fatalf("Explain returned no OR node: %+v", explanation.Nodes)
	}
	if orNode.Selected != "MIT" {
		t.Fatalf("OR node selected %q, want MIT", orNode.Selected)
	}
	if len(orNode.Rejected) != 1 || orNode.Rejected[0] != "GPL-3.0-only" {
		t.Fatalf("OR node rejected %v, want [GPL-3.0-only]", orNode.Rejected)
	}
	if len(orNode.Reasons) != len(orNode.Rejected) || orNode.Reasons[0] == "" {
		t.Fatalf("OR node reasons %v do not describe the rejected branches", orNode.Reasons)
	}

	repeat, err := r.Explain("app")
	if err != nil {
		t.Fatalf("second Explain failed: %v", err)
	}
	if !reflect.DeepEqual(explanation, repeat) {
		t.Fatalf("Explain is not stable: %+v vs %+v", explanation, repeat)
	}

	before := resolveComponent(t, r, "app")
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	fresh := newResolver(t, 8, 32)
	if err := fresh.Restore([]byte("{not a snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if got := fresh.Components(); len(got) != 0 {
		t.Fatalf("a failed Restore left components behind: %v", got)
	}
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := resolveComponent(t, fresh, "app")
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("restored resolution = %+v, want %+v", after, before)
	}
	restored, err := fresh.Explain("app")
	if err != nil {
		t.Fatalf("Explain after Restore failed: %v", err)
	}
	if !reflect.DeepEqual(explanation, restored) {
		t.Fatalf("restored explanation = %+v, want %+v", restored, explanation)
	}
}
