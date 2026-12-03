package task

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-03"
)

func newScope(t *testing.T, maxExceptions int) *impl.LicenseExceptionScope {
	t.Helper()
	s := impl.NewLicenseExceptionScope(maxExceptions)
	if s == nil {
		t.Fatal("NewLicenseExceptionScope returned nil")
	}
	return s
}

func mustRegister(t *testing.T, s *impl.LicenseExceptionScope, name string, removes ...string) {
	t.Helper()
	if err := s.RegisterException(name, removes); err != nil {
		t.Fatalf("RegisterException(%q, %v) failed: %v", name, removes, err)
	}
}

func mustParse(t *testing.T, s *impl.LicenseExceptionScope, expression string) impl.Term {
	t.Helper()
	term, err := s.Parse(expression)
	if err != nil {
		t.Fatalf("Parse(%q) failed: %v", expression, err)
	}
	return term
}

func mustObligations(t *testing.T, s *impl.LicenseExceptionScope, term impl.Term) []string {
	t.Helper()
	names, err := s.Obligations(term)
	if err != nil {
		t.Fatalf("Obligations(%+v) failed: %v", term, err)
	}
	return names
}

func licenseOrder(term impl.Term) []string {
	var out []string
	var walk func(impl.Term)
	walk = func(n impl.Term) {
		if n.Kind == impl.TermLicense {
			out = append(out, n.License)
			return
		}
		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(term)
	return out
}

func collectWith(term impl.Term) []impl.Term {
	var out []impl.Term
	var walk func(impl.Term)
	walk = func(n impl.Term) {
		if n.Kind == impl.TermWith {
			out = append(out, n)
		}
		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(term)
	return out
}

func TestParseRejectsEmptyAndMalformedExpressions(t *testing.T) {
	s := newScope(t, 4)
	if _, err := s.Parse("   "); !errors.Is(err, impl.ErrEmptyTerm) {
		t.Fatalf("Parse of a blank expression error = %v, want ErrEmptyTerm", err)
	}
	bad := []string{
		"MIT AND",
		"AND MIT",
		"(MIT OR GPL-2.0-only",
		"MIT OR GPL-2.0-only)",
		"MIT WITH",
		"MIT WITH AND GPL-2.0-only",
		"MIT & GPL-2.0-only",
	}
	for _, expression := range bad {
		if _, err := s.Parse(expression); !errors.Is(err, impl.ErrBadExpression) {
			t.Fatalf("Parse(%q) error = %v, want ErrBadExpression", expression, err)
		}
	}
	if stats := s.Stats(); stats.Parsed != 0 {
		t.Fatalf("Stats after rejected parses = %+v, want Parsed 0", stats)
	}
}

func TestParseRecordsCombinationStructure(t *testing.T) {
	s := newScope(t, 4)
	term := mustParse(t, s, "Apache-2.0 OR (MIT AND GPL-2.0-only)")
	if term.Kind != impl.TermOr {
		t.Fatalf("root kind = %q, want %q", term.Kind, impl.TermOr)
	}
	if len(term.Children) != 2 {
		t.Fatalf("root has %d children, want 2", len(term.Children))
	}
	left := term.Children[0]
	if left.Kind != impl.TermLicense || left.License != "Apache-2.0" {
		t.Fatalf("left branch = %+v, want a bare Apache-2.0 item", left)
	}
	right := term.Children[1]
	if right.Kind != impl.TermAnd || len(right.Children) != 2 {
		t.Fatalf("right branch = %+v, want an AND of two items", right)
	}
	if right.Children[0].License != "MIT" || right.Children[1].License != "GPL-2.0-only" {
		t.Fatalf("right branch items = %+v, want MIT then GPL-2.0-only", right.Children)
	}

	flat := mustParse(t, s, "MIT AND Apache-2.0 AND GPL-2.0-only")
	if flat.Kind != impl.TermAnd || len(flat.Children) != 3 {
		t.Fatalf("repeated AND = %+v, want one node with three items", flat)
	}
	if order := licenseOrder(flat); !reflect.DeepEqual(order, []string{"MIT", "Apache-2.0", "GPL-2.0-only"}) {
		t.Fatalf("repeated AND order = %v, want source order", order)
	}
}

func TestWithBindsSingleAdjacentLicense(t *testing.T) {
	s := newScope(t, 4)
	mustRegister(t, s, "Classpath-exception-2.0", "source-disclosure")
	term := mustParse(t, s, "GPL-2.0-only WITH Classpath-exception-2.0")
	if term.Kind != impl.TermWith {
		t.Fatalf("kind = %q, want %q", term.Kind, impl.TermWith)
	}
	if term.Exception != "Classpath-exception-2.0" {
		t.Fatalf("exception = %q, want Classpath-exception-2.0", term.Exception)
	}
	if len(term.Children) != 1 {
		t.Fatalf("a WITH node holds %d items, want exactly 1", len(term.Children))
	}
	item := term.Children[0]
	if item.Kind != impl.TermLicense || item.License != "GPL-2.0-only" {
		t.Fatalf("bound item = %+v, want the bare GPL-2.0-only item", item)
	}
	if got, want := mustObligations(t, s, term), []string{"attribution", "copyleft", "notice"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Obligations = %v, want %v", got, want)
	}
	explain := s.Explain(term)
	if !strings.Contains(explain, "GPL-2.0-only WITH Classpath-exception-2.0") {
		t.Fatalf("Explain = %q, want the item and its exception", explain)
	}
	if !strings.Contains(explain, "[scope GPL-2.0-only]") {
		t.Fatalf("Explain = %q, want the owning item marked as the scope", explain)
	}
	if err := s.Validate(term); err != nil {
		t.Fatalf("Validate of a registered single-item exception failed: %v", err)
	}
}

func TestExplainShowsChoicesAndPlainItems(t *testing.T) {
	s := newScope(t, 4)
	orTerm := mustParse(t, s, "MIT OR Apache-2.0")
	text := s.Explain(orTerm)
	if !strings.Contains(text, "MIT") || !strings.Contains(text, "Apache-2.0") {
		t.Fatalf("Explain of an OR = %q, want both branches", text)
	}
	if !strings.Contains(text, "one of") {
		t.Fatalf("Explain of an OR = %q, want the choice marked", text)
	}

	andTerm := mustParse(t, s, "MIT AND GPL-2.0-only")
	if got := s.Explain(andTerm); got != "MIT AND GPL-2.0-only" {
		t.Fatalf("Explain of an AND = %q, want %q", got, "MIT AND GPL-2.0-only")
	}
}

func TestObligationsOfBareLicenseAreSorted(t *testing.T) {
	s := newScope(t, 4)
	mit := impl.Term{Kind: impl.TermLicense, License: "MIT"}
	if got, want := mustObligations(t, s, mit), []string{"attribution", "notice"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("MIT obligations = %v, want %v", got, want)
	}
	apache := impl.Term{Kind: impl.TermLicense, License: "Apache-2.0"}
	if got, want := mustObligations(t, s, apache), []string{"attribution", "notice", "patent-grant", "state-changes"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Apache-2.0 obligations = %v, want %v", got, want)
	}

	duplicated := impl.Term{Kind: impl.TermAnd, Children: []impl.Term{mit, mit}}
	if got, want := mustObligations(t, s, duplicated), []string{"attribution", "notice"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("repeated item obligations = %v, want %v without duplicates", got, want)
	}
}

func TestObligationsMergeAndBranches(t *testing.T) {
	s := newScope(t, 4)
	term := mustParse(t, s, "MIT AND Apache-2.0")
	got := mustObligations(t, s, term)
	want := []string{"attribution", "notice", "patent-grant", "state-changes"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Obligations of an AND = %v, want %v", got, want)
	}
	if stats := s.Stats(); stats.Parsed != 1 {
		t.Fatalf("Stats.Parsed = %d after one Parse, want 1", stats.Parsed)
	}
}

func TestApplyDeletesOnlyListedObligations(t *testing.T) {
	s := newScope(t, 4)
	mustRegister(t, s, "notice-waiver", "notice")
	base := impl.Term{Kind: impl.TermLicense, License: "MIT"}

	applied, err := s.Apply(base, "notice-waiver")
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if applied.Kind != impl.TermWith || applied.Exception != "notice-waiver" {
		t.Fatalf("applied term = %+v, want a WITH node carrying notice-waiver", applied)
	}
	if got, want := mustObligations(t, s, applied), []string{"attribution"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Obligations after Apply = %v, want %v", got, want)
	}
	if got, want := mustObligations(t, s, base), []string{"attribution", "notice"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the item handed to Apply now carries %v, want its untouched %v", got, want)
	}
}

func TestApplyRejectsRemovalOutsideItem(t *testing.T) {
	s := newScope(t, 4)
	mustRegister(t, s, "gpl-link", "copyleft")
	base := impl.Term{Kind: impl.TermLicense, License: "MIT"}
	if _, err := s.Apply(base, "gpl-link"); !errors.Is(err, impl.ErrExceptionScope) {
		t.Fatalf("Apply of a removal outside the item error = %v, want ErrExceptionScope", err)
	}
	if got, want := mustObligations(t, s, base), []string{"attribution", "notice"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the rejected Apply changed the item to %v, want %v", got, want)
	}
	if _, err := s.Apply(base, "never-registered"); !errors.Is(err, impl.ErrUnknownException) {
		t.Fatalf("Apply of an unregistered exception error = %v, want ErrUnknownException", err)
	}
}

func TestUnknownExceptionFailsClosed(t *testing.T) {
	s := newScope(t, 4)
	term := mustParse(t, s, "MIT WITH Ghost-exception")
	if term.Kind != impl.TermWith || term.Exception != "Ghost-exception" {
		t.Fatalf("parsed term = %+v, want the unknown exception recorded on the item", term)
	}
	if len(term.Children) != 1 || term.Children[0].License != "MIT" {
		t.Fatalf("parsed term binds %+v, want the MIT item", term.Children)
	}
	if _, err := s.Obligations(term); !errors.Is(err, impl.ErrUnknownException) {
		t.Fatalf("Obligations with an unknown exception error = %v, want ErrUnknownException", err)
	}
	if err := s.Validate(term); !errors.Is(err, impl.ErrUnknownException) {
		t.Fatalf("Validate with an unknown exception error = %v, want ErrUnknownException", err)
	}
	combined := impl.Term{Kind: impl.TermAnd, Children: []impl.Term{term, {Kind: impl.TermLicense, License: "MIT"}}}
	if _, err := s.Obligations(combined); !errors.Is(err, impl.ErrUnknownException) {
		t.Fatalf("Obligations of a combination holding an unknown exception error = %v, want ErrUnknownException", err)
	}
}

func TestRegisterExceptionRejectsBlankInput(t *testing.T) {
	s := newScope(t, 4)
	cases := []struct {
		name    string
		removes []string
	}{
		{"", []string{"notice"}},
		{"   ", []string{"notice"}},
		{"ok", nil},
		{"ok", []string{}},
		{"ok", []string{"notice", "notice"}},
		{"ok", []string{""}},
	}
	for _, tc := range cases {
		if err := s.RegisterException(tc.name, tc.removes); !errors.Is(err, impl.ErrBadExpression) {
			t.Fatalf("RegisterException(%q, %v) error = %v, want ErrBadExpression", tc.name, tc.removes, err)
		}
	}
	if names := s.Exceptions(); len(names) != 0 {
		t.Fatalf("Exceptions after rejected registrations = %v, want none", names)
	}
	if stats := s.Stats(); stats.Exceptions != 0 {
		t.Fatalf("Stats after rejected registrations = %+v, want 0 exceptions", stats)
	}
}

func TestRegisterExceptionDuplicateAndBudget(t *testing.T) {
	s := newScope(t, 2)
	mustRegister(t, s, "beta", "notice")
	mustRegister(t, s, "alpha", "attribution")
	if names := s.Exceptions(); !reflect.DeepEqual(names, []string{"alpha", "beta"}) {
		t.Fatalf("Exceptions = %v, want ascending order", names)
	}
	if err := s.RegisterException("alpha", []string{"notice"}); !errors.Is(err, impl.ErrDuplicateException) {
		t.Fatalf("repeated registration error = %v, want ErrDuplicateException", err)
	}
	if err := s.RegisterException("gamma", []string{"notice"}); !errors.Is(err, impl.ErrExceptionBudget) {
		t.Fatalf("registration past the limit error = %v, want ErrExceptionBudget", err)
	}
	if err := s.RegisterException("beta", []string{"notice"}); !errors.Is(err, impl.ErrDuplicateException) {
		t.Fatalf("repeated registration of a full table error = %v, want ErrDuplicateException", err)
	}
	if names := s.Exceptions(); !reflect.DeepEqual(names, []string{"alpha", "beta"}) {
		t.Fatalf("Exceptions after rejected registrations = %v, want the original table", names)
	}
}

func TestNormalizeIsIdempotentAndOrderStable(t *testing.T) {
	s := newScope(t, 4)
	mustRegister(t, s, "notice-waiver", "notice")
	nested := impl.Term{Kind: impl.TermAnd, Children: []impl.Term{
		{Kind: impl.TermAnd, Children: []impl.Term{
			{Kind: impl.TermLicense, License: "MIT"},
			{Kind: impl.TermLicense, License: "GPL-2.0-only"},
		}},
		{Kind: impl.TermWith, Exception: "notice-waiver", Children: []impl.Term{
			{Kind: impl.TermLicense, License: "Apache-2.0"},
		}},
	}}
	once, err := s.Normalize(nested)
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	twice, err := s.Normalize(once)
	if err != nil {
		t.Fatalf("second Normalize failed: %v", err)
	}
	if !reflect.DeepEqual(once, twice) {
		t.Fatalf("Normalize is not idempotent: %+v then %+v", once, twice)
	}
	if order := licenseOrder(once); !reflect.DeepEqual(order, []string{"MIT", "GPL-2.0-only", "Apache-2.0"}) {
		t.Fatalf("normalized item order = %v, want the original order", order)
	}
	withs := collectWith(once)
	if len(withs) != 1 {
		t.Fatalf("normalized term holds %d exception bindings, want 1", len(withs))
	}
	if withs[0].Exception != "notice-waiver" || len(withs[0].Children) != 1 || withs[0].Children[0].License != "Apache-2.0" {
		t.Fatalf("normalized binding = %+v, want notice-waiver on Apache-2.0", withs[0])
	}
	before := mustObligations(t, s, nested)
	after := mustObligations(t, s, once)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("obligations changed by Normalize: %v then %v", before, after)
	}
}

func TestValidateBindingRules(t *testing.T) {
	s := newScope(t, 4)
	mustRegister(t, s, "notice-waiver", "notice")
	ok := mustParse(t, s, "MIT WITH notice-waiver")
	if err := s.Validate(ok); err != nil {
		t.Fatalf("Validate of a valid binding failed: %v", err)
	}
	plain := impl.Term{Kind: impl.TermAnd, Children: []impl.Term{
		{Kind: impl.TermLicense, License: "MIT"},
		{Kind: impl.TermLicense, License: "Apache-2.0"},
	}}
	if err := s.Validate(plain); err != nil {
		t.Fatalf("Validate of a plain combination failed: %v", err)
	}

	mustRegister(t, s, "gpl-link", "copyleft")
	foreign := impl.Term{Kind: impl.TermWith, Exception: "gpl-link", Children: []impl.Term{
		{Kind: impl.TermLicense, License: "MIT"},
	}}
	if err := s.Validate(foreign); !errors.Is(err, impl.ErrExceptionScope) {
		t.Fatalf("Validate of a foreign removal error = %v, want ErrExceptionScope", err)
	}
	unknown := impl.Term{Kind: impl.TermWith, Exception: "ghost", Children: []impl.Term{
		{Kind: impl.TermLicense, License: "MIT"},
	}}
	if err := s.Validate(unknown); !errors.Is(err, impl.ErrUnknownException) {
		t.Fatalf("Validate of an unknown exception error = %v, want ErrUnknownException", err)
	}
}

func TestSnapshotRestoreKeepsTableBindingsAndObligations(t *testing.T) {
	source := newScope(t, 4)
	mustRegister(t, source, "notice-waiver", "notice")
	mustRegister(t, source, "gpl-link", "copyleft")
	term := mustParse(t, source, "MIT WITH notice-waiver")
	sourceObligations := mustObligations(t, source, term)
	if explain := source.Explain(term); explain == "" {
		t.Fatal("Explain returned an empty rendering")
	}
	if stats := source.Stats(); stats.Bindings != 1 {
		t.Fatalf("source Stats.Bindings = %d, want the one parsed binding", stats.Bindings)
	}

	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := newScope(t, 1)
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := target.Exceptions(), source.Exceptions(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored exception table = %v, want %v", got, want)
	}
	if got, want := target.Explain(term), source.Explain(term); got != want {
		t.Fatalf("Explain after restore = %q, want %q", got, want)
	}
	if got := mustObligations(t, target, term); !reflect.DeepEqual(got, sourceObligations) {
		t.Fatalf("Obligations after restore = %v, want %v", got, sourceObligations)
	}
	if got, want := target.Stats().Bindings, source.Stats().Bindings; got != want {
		t.Fatalf("restored bindings = %d, want %d", got, want)
	}

	if err := target.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if got, want := target.Exceptions(), []string{"gpl-link", "notice-waiver"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("table after a rejected Restore = %v, want the untouched %v", got, want)
	}
	if err := target.RegisterException("third", []string{"notice"}); !errors.Is(err, impl.ErrExceptionBudget) {
		t.Fatalf("registration after restore error = %v, want ErrExceptionBudget: the limit only refuses new names", err)
	}
}

func TestConcurrentParseAndIdempotentApply(t *testing.T) {
	s := newScope(t, 4)
	mustRegister(t, s, "notice-waiver", "notice")

	item := impl.Term{Kind: impl.TermLicense, License: "MIT"}
	applied, err := s.Apply(item, "notice-waiver")
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	repeat, err := s.Apply(applied, "notice-waiver")
	if err != nil {
		t.Fatalf("repeated Apply failed: %v", err)
	}
	if !reflect.DeepEqual(applied, repeat) {
		t.Fatalf("repeated Apply changed the term: %+v then %+v", applied, repeat)
	}
	if hits := s.Stats().ScopeHits; hits != 1 {
		t.Fatalf("ScopeHits = %d after one bind and one repeat, want 1", hits)
	}

	const workers = 8
	const loops = 25
	want := []string{"attribution", "copyleft", "notice", "source-disclosure"}

	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers*loops)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				term, err := s.Parse("MIT AND GPL-2.0-only")
				if err != nil {
					errs <- err
					return
				}
				got, err := s.Obligations(term)
				if err != nil {
					errs <- err
					return
				}
				if !reflect.DeepEqual(got, want) {
					errs <- fmt.Errorf("Obligations = %v, want %v", got, want)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent work failed: %v", err)
	}
	stats := s.Stats()
	if stats.Parsed != workers*loops {
		t.Fatalf("Stats.Parsed = %d, want %d", stats.Parsed, workers*loops)
	}
	if stats.ScopeHits != 1 {
		t.Fatalf("Stats.ScopeHits = %d, want the single audited binding", stats.ScopeHits)
	}
}
