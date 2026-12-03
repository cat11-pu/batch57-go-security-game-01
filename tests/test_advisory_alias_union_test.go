package task

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-vuln-08"
)

func newAliasUnion(t *testing.T) *impl.AdvisoryAliasUnion {
	t.Helper()
	u := impl.NewAdvisoryAliasUnion()
	if u == nil {
		t.Fatal("NewAdvisoryAliasUnion returned nil")
	}
	return u
}

func addAdvisory(t *testing.T, u *impl.AdvisoryAliasUnion, id string) {
	t.Helper()
	if err := u.AddAdvisory(id); err != nil {
		t.Fatalf("AddAdvisory(%q) failed: %v", id, err)
	}
}

func declareAlias(t *testing.T, u *impl.AdvisoryAliasUnion, advisoryID, alias string) {
	t.Helper()
	if err := u.AddAlias(advisoryID, alias); err != nil {
		t.Fatalf("AddAlias(%q, %q) failed: %v", advisoryID, alias, err)
	}
}

func mergeAliases(t *testing.T, u *impl.AdvisoryAliasUnion, a, b string) string {
	t.Helper()
	rep, err := u.Merge(a, b)
	if err != nil {
		t.Fatalf("Merge(%q, %q) failed: %v", a, b, err)
	}
	return rep
}

func TestBlankAliasAndUnknownAdvisoryRejected(t *testing.T) {
	u := newAliasUnion(t)

	if _, err := u.Conflict("   "); !errors.Is(err, impl.ErrEmptyAlias) {
		t.Fatalf("Conflict with a blank alias error = %v, want ErrEmptyAlias", err)
	}
	if err := u.AddAlias("ghost", "CVE-2024-0001"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("AddAlias for an unknown advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if err := u.AddAdvisory("   "); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("AddAdvisory with a blank identifier error = %v, want ErrAdvisoryNotFound", err)
	}
	if nodes := u.Nodes(); len(nodes) != 0 {
		t.Fatalf("rejected calls created nodes %v", nodes)
	}

	addAdvisory(t, u, "adv-a")
	addAdvisory(t, u, "adv-a")
	if err := u.AddAlias("adv-a", "   "); !errors.Is(err, impl.ErrEmptyAlias) {
		t.Fatalf("AddAlias with a blank alias error = %v, want ErrEmptyAlias", err)
	}
	if err := u.AddAlias("", "CVE-2024-0001"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("AddAlias with a blank advisory error = %v, want ErrAdvisoryNotFound", err)
	}
	if _, ok := u.Find(""); ok {
		t.Fatal("Find with a blank alias reported a representative")
	}
	if stats := u.Stats(); stats.Advisories != 1 || stats.Aliases != 0 {
		t.Fatalf("Stats after rejected calls = %+v, want one advisory and no aliases", stats)
	}
}

func TestAliasComparedNormalizedDisplayKept(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	declareAlias(t, u, "adv-a", "  CVE-2024-0001 ")

	for _, query := range []string{"cve-2024-0001", "  CVE-2024-0001  ", "CVE-2024-0001"} {
		rep, ok := u.Find(query)
		if !ok {
			t.Fatalf("Find(%q) reports no representative", query)
		}
		if rep != "CVE-2024-0001" {
			t.Fatalf("Find(%q) = %q, want the original writing CVE-2024-0001", query, rep)
		}
	}

	aliases, err := u.Aliases("adv-a")
	if err != nil {
		t.Fatalf("Aliases(adv-a) failed: %v", err)
	}
	if len(aliases) != 1 || aliases[0] != "CVE-2024-0001" {
		t.Fatalf("Aliases(adv-a) = %v, want the original writing CVE-2024-0001", aliases)
	}

	declareAlias(t, u, "adv-a", "cve-2024-0001")
	if again, err := u.Aliases("adv-a"); err != nil || len(again) != 1 {
		t.Fatalf("Aliases after a case variant = %v/%v, want one entry", again, err)
	}
}

func TestRepeatedDeclarationFromSameAdvisoryIsIdempotent(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	declareAlias(t, u, "adv-a", "CVE-2024-3000")
	declareAlias(t, u, "adv-a", "CVE-2024-3000")

	stats := u.Stats()
	if stats.Aliases != 1 || stats.Conflicts != 0 || stats.Edges != 0 || stats.Groups != 0 {
		t.Fatalf("Stats after repeated declaration = %+v, want one alias and no conflict", stats)
	}
	if nodes := u.Nodes(); len(nodes) != 1 {
		t.Fatalf("Nodes after repeated declaration = %v, want one node", nodes)
	}
	sides, err := u.Conflict("CVE-2024-3000")
	if err != nil {
		t.Fatalf("Conflict(CVE-2024-3000) failed: %v", err)
	}
	if len(sides) != 1 || sides[0] != "adv-a" {
		t.Fatalf("Conflict(CVE-2024-3000) = %v, want [adv-a]", sides)
	}
	if err := u.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
}

func TestConflictingDeclarationReportsConflictCode(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	addAdvisory(t, u, "adv-b")
	declareAlias(t, u, "adv-a", "CVE-2024-4000")

	if err := u.AddAlias("adv-b", "cve-2024-4000"); !errors.Is(err, impl.ErrAliasConflict) {
		t.Fatalf("conflicting declaration error = %v, want ErrAliasConflict", err)
	}
	rep, ok := u.Find("CVE-2024-4000")
	if !ok || rep != "CVE-2024-4000" {
		t.Fatalf("Find after a conflict = %q/%v, want the first writing CVE-2024-4000", rep, ok)
	}
	stats := u.Stats()
	if stats.Conflicts != 1 || stats.Aliases != 1 {
		t.Fatalf("Stats after a conflict = %+v, want one alias and one conflict", stats)
	}
	if aliases, err := u.Aliases("adv-b"); err != nil || len(aliases) != 1 {
		t.Fatalf("Aliases(adv-b) after its declaration = %v/%v, want one entry", aliases, err)
	}
}

func TestMergePicksDeterministicRepresentative(t *testing.T) {
	build := func(pairs [][2]string) *impl.AdvisoryAliasUnion {
		u := newAliasUnion(t)
		for _, id := range []string{"adv-kilo", "adv-alpha", "adv-mike"} {
			addAdvisory(t, u, id)
		}
		declareAlias(t, u, "adv-kilo", "CVE-KILO")
		declareAlias(t, u, "adv-alpha", "CVE-ALPHA")
		declareAlias(t, u, "adv-mike", "CVE-MIKE")
		for _, pair := range pairs {
			mergeAliases(t, u, pair[0], pair[1])
		}
		return u
	}

	forward := build([][2]string{{"CVE-KILO", "CVE-ALPHA"}, {"CVE-ALPHA", "CVE-MIKE"}})
	backward := build([][2]string{{"CVE-MIKE", "CVE-ALPHA"}, {"CVE-ALPHA", "CVE-KILO"}})

	for _, alias := range []string{"CVE-KILO", "CVE-ALPHA", "CVE-MIKE"} {
		rep, ok := forward.Find(alias)
		if !ok || rep != "CVE-ALPHA" {
			t.Fatalf("Find(%q) on the forward union = %q/%v, want CVE-ALPHA", alias, rep, ok)
		}
		rep, ok = backward.Find(alias)
		if !ok || rep != "CVE-ALPHA" {
			t.Fatalf("Find(%q) on the backward union = %q/%v, want CVE-ALPHA", alias, rep, ok)
		}
	}
}

func TestRepeatedMergeKeepsRepresentativeAndEdges(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	addAdvisory(t, u, "adv-b")
	declareAlias(t, u, "adv-a", "CVE-2024-6001")
	declareAlias(t, u, "adv-b", "CVE-2024-6002")

	first := mergeAliases(t, u, "CVE-2024-6001", "CVE-2024-6002")
	second := mergeAliases(t, u, "CVE-2024-6001", "CVE-2024-6002")
	third := mergeAliases(t, u, "CVE-2024-6002", "CVE-2024-6001")
	if first != "CVE-2024-6001" || second != first || third != first {
		t.Fatalf("representatives = %q/%q/%q, want CVE-2024-6001 every time", first, second, third)
	}

	stats := u.Stats()
	if stats.Groups != 1 || stats.Edges != 1 || stats.Aliases != 2 {
		t.Fatalf("Stats after repeated merge = %+v, want one group, one edge and two aliases", stats)
	}
	if nodes := u.Nodes(); len(nodes) != 2 {
		t.Fatalf("Nodes after repeated merge = %v, want two nodes", nodes)
	}
	wantEdges := [][2]string{{"CVE-2024-6001", "CVE-2024-6002"}}
	if edges := u.Edges(); !reflect.DeepEqual(edges, wantEdges) {
		t.Fatalf("Edges after repeated merge = %v, want %v", edges, wantEdges)
	}
	if err := u.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
}

func TestMergedAliasesResolveToRepresentative(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	addAdvisory(t, u, "adv-b")
	addAdvisory(t, u, "adv-c")
	declareAlias(t, u, "adv-a", "CVE-2024-7001")
	declareAlias(t, u, "adv-b", "CVE-2024-7002")
	declareAlias(t, u, "adv-c", "CVE-2024-7003")

	mergeAliases(t, u, "CVE-2024-7001", "CVE-2024-7002")
	rep := mergeAliases(t, u, "CVE-2024-7002", "CVE-2024-7003")
	if rep != "CVE-2024-7001" {
		t.Fatalf("merged representative = %q, want CVE-2024-7001", rep)
	}
	for _, alias := range []string{"CVE-2024-7001", "CVE-2024-7002", "CVE-2024-7003"} {
		got, ok := u.Find(alias)
		if !ok || got != "CVE-2024-7001" {
			t.Fatalf("Find(%q) after merge = %q/%v, want CVE-2024-7001", alias, got, ok)
		}
	}

	stats := u.Stats()
	if stats.Groups != 1 || stats.Edges != 2 || stats.Aliases != 3 {
		t.Fatalf("Stats after the chain merge = %+v, want one group, two edges and three aliases", stats)
	}
}

func TestSplitIsAlwaysRejected(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	addAdvisory(t, u, "adv-b")
	declareAlias(t, u, "adv-a", "CVE-2024-8001")
	declareAlias(t, u, "adv-b", "CVE-2024-8002")
	rep := mergeAliases(t, u, "CVE-2024-8001", "CVE-2024-8002")

	if err := u.Split("CVE-2024-8001"); !errors.Is(err, impl.ErrSplitNotAllowed) {
		t.Fatalf("Split of a merged alias error = %v, want ErrSplitNotAllowed", err)
	}
	if err := u.Split("  "); !errors.Is(err, impl.ErrEmptyAlias) {
		t.Fatalf("Split of a blank alias error = %v, want ErrEmptyAlias", err)
	}
	if err := u.Split("CVE-2024-9999"); !errors.Is(err, impl.ErrSplitNotAllowed) {
		t.Fatalf("Split of an unknown alias error = %v, want ErrSplitNotAllowed", err)
	}
	for _, alias := range []string{"CVE-2024-8001", "CVE-2024-8002"} {
		got, ok := u.Find(alias)
		if !ok || got != rep {
			t.Fatalf("Find(%q) after rejected splits = %q/%v, want %q", alias, got, ok, rep)
		}
	}
	if stats := u.Stats(); stats.Edges != 1 || stats.Groups != 1 {
		t.Fatalf("Stats after rejected splits = %+v, want the merged group untouched", stats)
	}
}

func TestSelfMergeIsIdempotentWithoutEdge(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	declareAlias(t, u, "adv-a", "CVE-2024-9001")

	rep := mergeAliases(t, u, "CVE-2024-9001", "cve-2024-9001")
	if rep != "CVE-2024-9001" {
		t.Fatalf("self merge representative = %q, want CVE-2024-9001", rep)
	}
	if stats := u.Stats(); stats.Edges != 0 || stats.Groups != 0 {
		t.Fatalf("Stats after a self merge = %+v, want no edge and no group", stats)
	}
	if edges := u.Edges(); len(edges) != 0 {
		t.Fatalf("Edges after a self merge = %v, want none", edges)
	}

	addAdvisory(t, u, "adv-b")
	declareAlias(t, u, "adv-b", "CVE-2024-9002")
	merged := mergeAliases(t, u, "CVE-2024-9001", "CVE-2024-9002")
	if again := mergeAliases(t, u, "CVE-2024-9001", "CVE-2024-9001"); again != merged {
		t.Fatalf("self merge on a merged group = %q, want %q", again, merged)
	}
	if stats := u.Stats(); stats.Edges != 1 {
		t.Fatalf("Stats after a self merge on a merged group = %+v, want one edge", stats)
	}
}

func TestMergeCycleRejectedWithoutChanges(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	addAdvisory(t, u, "adv-b")
	addAdvisory(t, u, "adv-c")
	declareAlias(t, u, "adv-a", "CVE-2024-1001")
	declareAlias(t, u, "adv-b", "CVE-2024-1002")
	declareAlias(t, u, "adv-c", "CVE-2024-1003")
	mergeAliases(t, u, "CVE-2024-1001", "CVE-2024-1002")
	mergeAliases(t, u, "CVE-2024-1002", "CVE-2024-1003")

	if _, err := u.Merge("CVE-2024-1001", "CVE-2024-1003"); !errors.Is(err, impl.ErrMergeCycle) {
		t.Fatalf("closing merge error = %v, want ErrMergeCycle", err)
	}
	stats := u.Stats()
	if stats.Edges != 2 || stats.Groups != 1 || stats.Aliases != 3 {
		t.Fatalf("Stats after a rejected merge = %+v, want the chain untouched", stats)
	}
	for _, alias := range []string{"CVE-2024-1001", "CVE-2024-1002", "CVE-2024-1003"} {
		got, ok := u.Find(alias)
		if !ok || got != "CVE-2024-1001" {
			t.Fatalf("Find(%q) after a rejected merge = %q/%v, want CVE-2024-1001", alias, got, ok)
		}
	}
	if err := u.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
}

func TestSnapshotRestoreKeepsGraphAndRepresentatives(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	addAdvisory(t, u, "adv-b")
	addAdvisory(t, u, "adv-c")
	addAdvisory(t, u, "adv-d")
	addAdvisory(t, u, "adv-e")
	declareAlias(t, u, "adv-a", "CVE-2024-1101")
	declareAlias(t, u, "adv-b", "CVE-2024-1102")
	declareAlias(t, u, "adv-c", "CVE-2024-1103")
	declareAlias(t, u, "adv-e", "CVE-2024-1105")
	if err := u.AddAlias("adv-d", "CVE-2024-1101"); !errors.Is(err, impl.ErrAliasConflict) {
		t.Fatalf("conflicting declaration error = %v, want ErrAliasConflict", err)
	}
	mergeAliases(t, u, "CVE-2024-1101", "CVE-2024-1102")

	data, err := u.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	restored := newAliasUnion(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, alias := range []string{"CVE-2024-1101", "CVE-2024-1102", "CVE-2024-1103", "CVE-2024-1105"} {
		want, wantOK := u.Find(alias)
		got, gotOK := restored.Find(alias)
		if want != got || wantOK != gotOK {
			t.Fatalf("Find(%q) after restore = %q/%v, want %q/%v", alias, got, gotOK, want, wantOK)
		}
	}
	for _, advisory := range []string{"adv-a", "adv-b", "adv-c", "adv-d", "adv-e"} {
		want, wantErr := u.Aliases(advisory)
		got, gotErr := restored.Aliases(advisory)
		if (wantErr == nil) != (gotErr == nil) || !reflect.DeepEqual(want, got) {
			t.Fatalf("Aliases(%q) after restore = %v/%v, want %v/%v", advisory, got, gotErr, want, wantErr)
		}
	}
	if !reflect.DeepEqual(u.Nodes(), restored.Nodes()) {
		t.Fatalf("Nodes after restore = %v, want %v", restored.Nodes(), u.Nodes())
	}
	if !reflect.DeepEqual(u.Edges(), restored.Edges()) {
		t.Fatalf("Edges after restore = %v, want %v", restored.Edges(), u.Edges())
	}
	if u.Stats() != restored.Stats() {
		t.Fatalf("Stats after restore = %+v, want %+v", restored.Stats(), u.Stats())
	}
	if err := restored.Validate(); err != nil {
		t.Fatalf("Validate on the restored union failed: %v", err)
	}
}

func TestRestoreRejectsMalformedSnapshotWithoutChanges(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	declareAlias(t, u, "adv-a", "CVE-2024-1201")

	for _, bad := range [][]byte{[]byte("{not-json"), []byte("[]"), []byte("")} {
		if err := u.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", bad, err)
		}
	}
	rep, ok := u.Find("CVE-2024-1201")
	if !ok || rep != "CVE-2024-1201" {
		t.Fatalf("Find after rejected restores = %q/%v, want the original alias", rep, ok)
	}
	if stats := u.Stats(); stats.Advisories != 1 || stats.Aliases != 1 || stats.Edges != 0 {
		t.Fatalf("Stats after rejected restores = %+v, want the original state", stats)
	}
}

func TestConcurrentMergesConvergeOnRepresentative(t *testing.T) {
	const n = 8
	u := newAliasUnion(t)
	aliases := make([]string, n)
	for i := 0; i < n; i++ {
		aliases[i] = fmt.Sprintf("CVE-2024-%04d", i)
		addAdvisory(t, u, fmt.Sprintf("adv-%02d", i))
		declareAlias(t, u, fmt.Sprintf("adv-%02d", i), aliases[i])
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, n-1)
	for i := 0; i < n-1; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = u.Merge(aliases[i], aliases[i+1])
		}()
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent Merge(%q, %q) failed: %v", aliases[i], aliases[i+1], err)
		}
	}
	for _, alias := range aliases {
		rep, ok := u.Find(alias)
		if !ok || rep != aliases[0] {
			t.Fatalf("Find(%q) after concurrent merges = %q/%v, want %q", alias, rep, ok, aliases[0])
		}
	}
	stats := u.Stats()
	if stats.Groups != 1 || stats.Edges != n-1 || stats.Aliases != n {
		t.Fatalf("Stats after concurrent merges = %+v, want one group, %d edges and %d aliases", stats, n-1, n)
	}
	seen := map[[2]string]bool{}
	for _, pair := range u.Edges() {
		if pair[0] == pair[1] {
			t.Fatalf("merge edges contain a self edge %v", pair)
		}
		key := pair
		if key[0] > key[1] {
			key[0], key[1] = key[1], key[0]
		}
		if seen[key] {
			t.Fatalf("merge edges contain a duplicate %v", pair)
		}
		seen[key] = true
	}
	if err := u.Validate(); err != nil {
		t.Fatalf("Validate after concurrent merges failed: %v", err)
	}
}

func TestConcurrentConflictingDeclarationsCountOnce(t *testing.T) {
	const n = 8
	u := newAliasUnion(t)
	for i := 0; i < n; i++ {
		addAdvisory(t, u, fmt.Sprintf("adv-%02d", i))
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = u.AddAlias(fmt.Sprintf("adv-%02d", i), "CVE-2024-7777")
		}()
	}
	close(start)
	wg.Wait()

	accepted := 0
	conflicts := 0
	for i, err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrAliasConflict):
			conflicts++
		default:
			t.Fatalf("AddAlias(adv-%02d) error = %v, want nil or ErrAliasConflict", i, err)
		}
	}
	if accepted != 1 || conflicts != n-1 {
		t.Fatalf("concurrent declarations accepted/conflicted = %d/%d, want 1/%d", accepted, conflicts, n-1)
	}
	stats := u.Stats()
	if stats.Conflicts != n-1 || stats.Aliases != 1 {
		t.Fatalf("Stats after concurrent conflicts = %+v, want %d conflicts on one alias", stats, n-1)
	}
	if rep, ok := u.Find("CVE-2024-7777"); !ok || rep != "CVE-2024-7777" {
		t.Fatalf("Find(CVE-2024-7777) = %q/%v, want the alias itself", rep, ok)
	}
}

func TestAliasesListingAndStats(t *testing.T) {
	u := newAliasUnion(t)
	addAdvisory(t, u, "adv-a")
	declareAlias(t, u, "adv-a", "CVE-2024-0003")
	declareAlias(t, u, "adv-a", "cve-2024-0001")
	declareAlias(t, u, "adv-a", " CVE-2024-0002 ")
	declareAlias(t, u, "adv-a", "CVE-2024-0003")

	want := []string{"cve-2024-0001", "CVE-2024-0002", "CVE-2024-0003"}
	if got, err := u.Aliases("adv-a"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Aliases(adv-a) = %v/%v, want %v", got, err, want)
	}
	if got := u.Nodes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Nodes = %v, want %v", got, want)
	}
	if got := u.Edges(); len(got) != 0 {
		t.Fatalf("Edges = %v, want none", got)
	}
	if _, err := u.Aliases("ghost"); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Aliases(ghost) error = %v, want ErrAdvisoryNotFound", err)
	}
	if _, err := u.Aliases("   "); !errors.Is(err, impl.ErrAdvisoryNotFound) {
		t.Fatalf("Aliases with a blank identifier error = %v, want ErrAdvisoryNotFound", err)
	}
	stats := u.Stats()
	if stats.Advisories != 1 || stats.Aliases != 3 || stats.Groups != 0 || stats.Edges != 0 || stats.Conflicts != 0 {
		t.Fatalf("Stats = %+v, want one advisory, three aliases and no groups", stats)
	}
	if err := u.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
}
