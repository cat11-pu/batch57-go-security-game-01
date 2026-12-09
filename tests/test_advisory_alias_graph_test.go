package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-14"
)

func testConfig() impl.Config {
	return impl.Config{
		MaxAdvisories:  4096,
		MaxClusterSize: 512,
		MaxAliases:     64,
		MaxScore:       100,
		MaxGeneration:  1 << 20,
	}
}

func newTestGraph(t *testing.T, cfg impl.Config) *impl.AdvisoryGraph {
	t.Helper()
	g, err := impl.NewAdvisoryGraph(cfg)
	if err != nil {
		t.Fatalf("NewAdvisoryGraph failed: %v", err)
	}
	if g == nil {
		t.Fatal("NewAdvisoryGraph returned nil")
	}
	return g
}

func mustSource(t *testing.T, g *impl.AdvisoryGraph, name string, quota int) {
	t.Helper()
	if err := g.RegisterSource(name, quota); err != nil {
		t.Fatalf("RegisterSource(%q, %d) failed: %v", name, quota, err)
	}
}

func mustAdvisory(t *testing.T, g *impl.AdvisoryGraph, source, id string, score int64) impl.Handle {
	t.Helper()
	h, err := g.AddAdvisory(source, id, score)
	if err != nil {
		t.Fatalf("AddAdvisory(%q, %q, %d) failed: %v", source, id, score, err)
	}
	if h.Root != id || h.Generation == 0 {
		t.Fatalf("unexpected handle %+v for advisory %q", h, id)
	}
	return h
}

func mustBind(t *testing.T, g *impl.AdvisoryGraph, h impl.Handle, alias string) {
	t.Helper()
	if err := g.BindAlias(h, alias); err != nil {
		t.Fatalf("BindAlias(%+v, %q) failed: %v", h, alias, err)
	}
}

func mustMerge(t *testing.T, g *impl.AdvisoryGraph, a, b impl.Handle) impl.Handle {
	t.Helper()
	h, err := g.Merge(a, b)
	if err != nil {
		t.Fatalf("Merge(%+v, %+v) failed: %v", a, b, err)
	}
	return h
}

func mustEscalate(t *testing.T, g *impl.AdvisoryGraph, h impl.Handle, id string, score int64) int64 {
	t.Helper()
	sev, err := g.Escalate(h, id, score)
	if err != nil {
		t.Fatalf("Escalate(%+v, %q, %d) failed: %v", h, id, score, err)
	}
	return sev
}

func assertStatsSame(t *testing.T, g *impl.AdvisoryGraph, want impl.Stats) {
	t.Helper()
	if got := g.Stats(); got != want {
		t.Fatalf("stats changed after rejected restore: got %+v want %+v", got, want)
	}
}

func snapshotDoc(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var doc map[string]interface{}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("snapshot is not a JSON object: %v", err)
	}
	return doc
}

func snapshotList(t *testing.T, doc map[string]interface{}, key string) []interface{} {
	t.Helper()
	v, ok := doc[key].([]interface{})
	if !ok {
		t.Fatalf("snapshot field %q is not a list", key)
	}
	return v
}

func snapshotNum(t *testing.T, m map[string]interface{}, key string) float64 {
	t.Helper()
	v, ok := m[key].(float64)
	if !ok {
		t.Fatalf("snapshot field %q is not a number", key)
	}
	return v
}

func snapshotStr(t *testing.T, m map[string]interface{}, key string) string {
	t.Helper()
	v, ok := m[key].(string)
	if !ok {
		t.Fatalf("snapshot field %q is not a string", key)
	}
	return v
}

func snapshotClusterByRoot(t *testing.T, doc map[string]interface{}, root string) map[string]interface{} {
	t.Helper()
	for _, item := range snapshotList(t, doc, "clusters") {
		m, ok := item.(map[string]interface{})
		if !ok {
			t.Fatalf("snapshot cluster is not an object")
		}
		if snapshotStr(t, m, "root") == root {
			return m
		}
	}
	t.Fatalf("snapshot has no cluster with root %q", root)
	return nil
}

func snapshotMemberByID(t *testing.T, cluster map[string]interface{}, id string) map[string]interface{} {
	t.Helper()
	for _, item := range snapshotList(t, cluster, "members") {
		m, ok := item.(map[string]interface{})
		if !ok {
			t.Fatalf("snapshot member is not an object")
		}
		if snapshotStr(t, m, "id") == id {
			return m
		}
	}
	t.Fatalf("snapshot cluster %q has no member %q", snapshotStr(t, cluster, "root"), id)
	return nil
}

func mutateSnapshot(t *testing.T, data []byte, fn func(doc map[string]interface{})) []byte {
	t.Helper()
	doc := snapshotDoc(t, data)
	fn(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal mutated snapshot: %v", err)
	}
	return out
}

func TestNewAdvisoryGraphRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxAdvisories: -1, MaxClusterSize: 1, MaxAliases: 1, MaxScore: 1, MaxGeneration: 1},
		{MaxAdvisories: 1, MaxClusterSize: 0, MaxAliases: 1, MaxScore: 1, MaxGeneration: 1},
		{MaxAdvisories: 1, MaxClusterSize: 1, MaxAliases: -2, MaxScore: 1, MaxGeneration: 1},
		{MaxAdvisories: 1, MaxClusterSize: 1, MaxAliases: 1, MaxScore: 0, MaxGeneration: 1},
		{MaxAdvisories: 1, MaxClusterSize: 1, MaxAliases: 1, MaxScore: 1, MaxGeneration: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewAdvisoryGraph(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestRegisterSourceRejectsBlankZeroAndDuplicate(t *testing.T) {
	g := newTestGraph(t, testConfig())
	if err := g.RegisterSource("", 5); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank source: got %v", err)
	}
	if err := g.RegisterSource("nvd", 0); !errors.Is(err, impl.ErrInvalidQuota) {
		t.Fatalf("zero quota: got %v", err)
	}
	if err := g.RegisterSource("nvd", -3); !errors.Is(err, impl.ErrInvalidQuota) {
		t.Fatalf("negative quota: got %v", err)
	}
	mustSource(t, g, "nvd", 5)
	if err := g.RegisterSource("nvd", 9); !errors.Is(err, impl.ErrSourceExists) {
		t.Fatalf("duplicate source: got %v", err)
	}
	if st := g.Stats(); st.Rejections != 4 || st.Sources != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	si, err := g.SourceInfo("nvd")
	if err != nil || si.Name != "nvd" || si.Quota != 5 || si.Used != 0 {
		t.Fatalf("unexpected source info: %+v err=%v", si, err)
	}
	if _, err := g.SourceInfo("ghsa"); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("unknown source: got %v", err)
	}
}

func TestAddAdvisoryRejectsBlankIDAndInvalidScore(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	if _, err := g.AddAdvisory("nvd", "", 5); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank id: got %v", err)
	}
	if _, err := g.AddAdvisory("nvd", "CVE-2025-1", -1); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("negative score: got %v", err)
	}
	if _, err := g.AddAdvisory("nvd", "CVE-2025-1", 101); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("score over max: got %v", err)
	}
	if st := g.Stats(); st.Advisories != 0 || st.Rejections != 3 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	si, _ := g.SourceInfo("nvd")
	if si.Used != 0 {
		t.Fatalf("rejected advisories consumed quota: %+v", si)
	}
}

func TestAddAdvisoryRejectsUnknownSourceAndDuplicateID(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	mustSource(t, g, "ghsa", 10)
	if _, err := g.AddAdvisory("ghost", "CVE-2025-2", 5); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("unknown source: got %v", err)
	}
	mustAdvisory(t, g, "nvd", "CVE-2025-2", 5)
	if _, err := g.AddAdvisory("ghsa", "CVE-2025-2", 7); !errors.Is(err, impl.ErrAdvisoryExists) {
		t.Fatalf("duplicate advisory id: got %v", err)
	}
	si, _ := g.SourceInfo("ghsa")
	if si.Used != 0 {
		t.Fatalf("duplicate consumed quota: %+v", si)
	}
	if st := g.Stats(); st.Advisories != 1 || st.Clusters != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestAddAdvisorySourceQuotaExactBoundary(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 2)
	mustSource(t, g, "ghsa", 5)
	mustAdvisory(t, g, "nvd", "CVE-2025-3", 5)
	mustAdvisory(t, g, "nvd", "CVE-2025-4", 6)
	if _, err := g.AddAdvisory("nvd", "CVE-2025-5", 7); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("quota boundary: got %v", err)
	}
	mustAdvisory(t, g, "ghsa", "GHSA-1", 9)
	nvd, _ := g.SourceInfo("nvd")
	if nvd.Used != 2 || nvd.Quota != 2 {
		t.Fatalf("nvd info: %+v", nvd)
	}
	ghsa, _ := g.SourceInfo("ghsa")
	if ghsa.Used != 1 || ghsa.Quota != 5 {
		t.Fatalf("ghsa info: %+v", ghsa)
	}
	if st := g.Stats(); st.Advisories != 3 || st.Clusters != 3 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestAddAdvisoryGlobalCapacityRejected(t *testing.T) {
	cfg := testConfig()
	cfg.MaxAdvisories = 2
	g := newTestGraph(t, cfg)
	mustSource(t, g, "s1", 10)
	mustSource(t, g, "s2", 10)
	mustAdvisory(t, g, "s1", "adv-1", 1)
	mustAdvisory(t, g, "s1", "adv-2", 2)
	if _, err := g.AddAdvisory("s2", "adv-3", 3); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity boundary: got %v", err)
	}
	si, _ := g.SourceInfo("s2")
	if si.Used != 0 {
		t.Fatalf("capacity rejection consumed quota: %+v", si)
	}
	if st := g.Stats(); st.Advisories != 2 || st.Rejections != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestAddAdvisoryInitialViewAndHandle(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	h := mustAdvisory(t, g, "nvd", "CVE-2025-6", 42)
	if h.Root != "CVE-2025-6" || h.Generation != 1 {
		t.Fatalf("unexpected handle: %+v", h)
	}
	ci, err := g.ClusterInfo("CVE-2025-6")
	if err != nil || ci.Root != "CVE-2025-6" || ci.Generation != 1 || ci.Severity != 42 ||
		ci.Members != 1 || ci.Aliases != 0 || ci.Conflicts != 0 {
		t.Fatalf("unexpected cluster info: %+v err=%v", ci, err)
	}
	ai, err := g.AdvisoryInfo("CVE-2025-6")
	if err != nil || ai.ID != "CVE-2025-6" || ai.Source != "nvd" || ai.Root != "CVE-2025-6" ||
		ai.Generation != 1 || ai.Score != 42 || ai.Members != 1 || len(ai.Aliases) != 0 {
		t.Fatalf("unexpected advisory info: %+v err=%v", ai, err)
	}
}

func TestBindAliasResolvesCluster(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	h := mustAdvisory(t, g, "nvd", "CVE-2024-1000", 30)
	mustBind(t, g, h, "GHSA-abcd-1234")
	mustBind(t, g, h, "CVE-2024-0001")
	ci, err := g.LookupAlias("CVE-2024-0001")
	if err != nil || ci.Root != "CVE-2024-1000" || ci.Generation != 1 || ci.Severity != 30 || ci.Aliases != 2 {
		t.Fatalf("unexpected alias view: %+v err=%v", ci, err)
	}
	ai, err := g.AdvisoryInfo("CVE-2024-1000")
	if err != nil || len(ai.Aliases) != 2 || ai.Aliases[0] != "CVE-2024-0001" || ai.Aliases[1] != "GHSA-abcd-1234" {
		t.Fatalf("unexpected advisory info: %+v err=%v", ai, err)
	}
	if st := g.Stats(); st.Aliases != 2 || st.Rejections != 0 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestBindAliasRejectsDuplicateAndCountsConflict(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	a := mustAdvisory(t, g, "nvd", "adv-a", 10)
	b := mustAdvisory(t, g, "nvd", "adv-b", 20)
	mustBind(t, g, a, "CVE-2025-9")
	if err := g.BindAlias(a, "CVE-2025-9"); !errors.Is(err, impl.ErrAliasExists) {
		t.Fatalf("duplicate alias: got %v", err)
	}
	if err := g.BindAlias(b, "CVE-2025-9"); !errors.Is(err, impl.ErrAliasConflict) {
		t.Fatalf("cross-cluster alias: got %v", err)
	}
	if st := g.Stats(); st.Conflicts != 1 || st.Aliases != 1 || st.Rejections != 2 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	ac, err := g.ClusterInfo("adv-a")
	if err != nil || ac.Conflicts != 0 || ac.Aliases != 1 {
		t.Fatalf("unexpected cluster a: %+v err=%v", ac, err)
	}
	bc, err := g.ClusterInfo("adv-b")
	if err != nil || bc.Conflicts != 1 || bc.Aliases != 0 {
		t.Fatalf("unexpected cluster b: %+v err=%v", bc, err)
	}
	ci, err := g.LookupAlias("CVE-2025-9")
	if err != nil || ci.Root != "adv-a" {
		t.Fatalf("conflict stole the alias: %+v err=%v", ci, err)
	}
}

func TestBindAliasRejectsStaleAndUnknownHandles(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "nvd", "bb", 20)
	if err := g.BindAlias(impl.Handle{Root: "aa", Generation: 2}, "alias-1"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("wrong generation: got %v", err)
	}
	if err := g.BindAlias(impl.Handle{Root: "zz", Generation: 1}, "alias-1"); !errors.Is(err, impl.ErrAdvisoryUnknown) {
		t.Fatalf("unknown root: got %v", err)
	}
	if err := g.BindAlias(impl.Handle{}, "alias-1"); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank root: got %v", err)
	}
	m := mustMerge(t, g, a, b)
	if m.Root != "aa" || m.Generation != 2 {
		t.Fatalf("unexpected merged handle: %+v", m)
	}
	if err := g.BindAlias(a, "alias-1"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("old root handle: got %v", err)
	}
	if err := g.BindAlias(b, "alias-1"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("old member handle: got %v", err)
	}
	mustBind(t, g, m, "alias-1")
	ci, err := g.LookupAlias("alias-1")
	if err != nil || ci.Root != "aa" || ci.Generation != 2 {
		t.Fatalf("alias after merge: %+v err=%v", ci, err)
	}
}

func TestBindAliasLimitBoundary(t *testing.T) {
	cfg := testConfig()
	cfg.MaxAliases = 2
	g := newTestGraph(t, cfg)
	mustSource(t, g, "nvd", 10)
	h := mustAdvisory(t, g, "nvd", "CVE-2025-7", 10)
	mustBind(t, g, h, "alias-a")
	mustBind(t, g, h, "alias-b")
	if err := g.BindAlias(h, "alias-c"); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("alias limit: got %v", err)
	}
	ai, _ := g.AdvisoryInfo("CVE-2025-7")
	if len(ai.Aliases) != 2 {
		t.Fatalf("alias leaked over the limit: %+v", ai)
	}
	if _, err := g.LookupAlias("alias-c"); !errors.Is(err, impl.ErrAliasUnknown) {
		t.Fatalf("over-limit alias is visible: %v", err)
	}
	if st := g.Stats(); st.Aliases != 2 || st.Rejections != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestMergeCombinesClustersAndSeverity(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	mustSource(t, g, "ghsa", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "ghsa", "bb", 60)
	mustBind(t, g, a, "alias-x")
	mustBind(t, g, b, "alias-y")
	m := mustMerge(t, g, a, b)
	if m.Root != "aa" || m.Generation != 2 {
		t.Fatalf("unexpected merged handle: %+v", m)
	}
	ci, err := g.ClusterInfo("bb")
	if err != nil || ci.Root != "aa" || ci.Generation != 2 || ci.Severity != 60 ||
		ci.Members != 2 || ci.Aliases != 2 || ci.Conflicts != 0 {
		t.Fatalf("unexpected cluster info: %+v err=%v", ci, err)
	}
	ai, err := g.AdvisoryInfo("bb")
	if err != nil || ai.Root != "aa" || ai.Generation != 2 || ai.Members != 2 ||
		len(ai.Aliases) != 2 || ai.Aliases[0] != "alias-x" || ai.Aliases[1] != "alias-y" {
		t.Fatalf("unexpected advisory info: %+v err=%v", ai, err)
	}
	li, err := g.LookupAlias("alias-y")
	if err != nil || li.Root != "aa" {
		t.Fatalf("alias did not follow the merge: %+v err=%v", li, err)
	}
	if st := g.Stats(); st.Clusters != 1 || st.Merges != 1 || st.Aliases != 2 || st.Advisories != 2 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestMergeRejectsSelfUnknownAndStale(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "nvd", "bb", 20)
	m := mustMerge(t, g, a, b)
	if _, err := g.Merge(m, m); !errors.Is(err, impl.ErrSelfMerge) {
		t.Fatalf("self merge: got %v", err)
	}
	if _, err := g.Merge(m, impl.Handle{Root: "zz", Generation: 1}); !errors.Is(err, impl.ErrAdvisoryUnknown) {
		t.Fatalf("unknown root: got %v", err)
	}
	if _, err := g.Merge(a, b); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("stale first handle: got %v", err)
	}
	if _, err := g.Merge(m, b); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("stale second handle: got %v", err)
	}
	if st := g.Stats(); st.Rejections != 4 || st.Merges != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	ci, err := g.ClusterInfo("aa")
	if err != nil || ci.Generation != 2 || ci.Members != 2 {
		t.Fatalf("state changed after rejected merges: %+v err=%v", ci, err)
	}
}

func TestMergeRejectsClusterSizeAndAliasLimits(t *testing.T) {
	cfg := testConfig()
	cfg.MaxClusterSize = 3
	g := newTestGraph(t, cfg)
	mustSource(t, g, "nvd", 20)
	a := mustAdvisory(t, g, "nvd", "aa", 1)
	b := mustAdvisory(t, g, "nvd", "bb", 2)
	c := mustAdvisory(t, g, "nvd", "cc", 3)
	d := mustAdvisory(t, g, "nvd", "dd", 4)
	e := mustAdvisory(t, g, "nvd", "ee", 5)
	ab := mustMerge(t, g, a, b)
	abc := mustMerge(t, g, ab, c)
	de := mustMerge(t, g, d, e)
	if _, err := g.Merge(abc, de); !errors.Is(err, impl.ErrClusterFull) {
		t.Fatalf("cluster size limit: got %v", err)
	}
	mustBind(t, g, abc, "still-valid")
	if ci, err := g.ClusterInfo("aa"); err != nil || ci.Members != 3 || ci.Generation != 3 {
		t.Fatalf("state changed after rejected size merge: %+v err=%v", ci, err)
	}
	if ci, err := g.ClusterInfo("dd"); err != nil || ci.Members != 2 || ci.Generation != 2 {
		t.Fatalf("second cluster changed: %+v err=%v", ci, err)
	}

	cfg2 := testConfig()
	cfg2.MaxAliases = 3
	g2 := newTestGraph(t, cfg2)
	mustSource(t, g2, "nvd", 10)
	x := mustAdvisory(t, g2, "nvd", "xx", 10)
	y := mustAdvisory(t, g2, "nvd", "yy", 20)
	mustBind(t, g2, x, "x1")
	mustBind(t, g2, x, "x2")
	mustBind(t, g2, y, "y1")
	mustBind(t, g2, y, "y2")
	if _, err := g2.Merge(x, y); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("alias union limit: got %v", err)
	}
	if ci, err := g2.ClusterInfo("xx"); err != nil || ci.Aliases != 2 || ci.Generation != 1 {
		t.Fatalf("cluster xx changed: %+v err=%v", ci, err)
	}
	if li, err := g2.LookupAlias("y1"); err != nil || li.Root != "yy" {
		t.Fatalf("alias moved after rejected union: %+v err=%v", li, err)
	}
}

func TestMergePreservesConflictCounters(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "nvd", "bb", 20)
	mustBind(t, g, a, "CVE-2026-1")
	if err := g.BindAlias(b, "CVE-2026-1"); !errors.Is(err, impl.ErrAliasConflict) {
		t.Fatalf("cross-cluster alias: got %v", err)
	}
	m := mustMerge(t, g, a, b)
	ci, err := g.ClusterInfo("aa")
	if err != nil || ci.Conflicts != 1 || ci.Aliases != 1 || ci.Root != "aa" {
		t.Fatalf("conflict counter lost in merge: %+v err=%v", ci, err)
	}
	if st := g.Stats(); st.Conflicts != 1 || st.Rejections != 1 || st.Aliases != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	ai, err := g.AdvisoryInfo("bb")
	if err != nil || len(ai.Aliases) != 1 || ai.Aliases[0] != "CVE-2026-1" {
		t.Fatalf("merged aliases: %+v err=%v", ai, err)
	}
	_ = m
}

func TestMergeRootAndGenerationDeterministic(t *testing.T) {
	g1 := newTestGraph(t, testConfig())
	mustSource(t, g1, "nvd", 10)
	a1 := mustAdvisory(t, g1, "nvd", "aa", 10)
	b1 := mustAdvisory(t, g1, "nvd", "bb", 20)
	m1 := mustMerge(t, g1, a1, b1)

	g2 := newTestGraph(t, testConfig())
	mustSource(t, g2, "nvd", 10)
	b2 := mustAdvisory(t, g2, "nvd", "bb", 20)
	a2 := mustAdvisory(t, g2, "nvd", "aa", 10)
	m2 := mustMerge(t, g2, b2, a2)

	if m1.Root != "aa" || m2.Root != "aa" || m1.Generation != 2 || m2.Generation != 2 {
		t.Fatalf("root selection not deterministic: %+v %+v", m1, m2)
	}
	c1 := mustAdvisory(t, g1, "nvd", "cc", 30)
	m3 := mustMerge(t, g1, m1, c1)
	c2 := mustAdvisory(t, g2, "nvd", "cc", 30)
	m4 := mustMerge(t, g2, c2, m2)
	if m3.Root != "aa" || m4.Root != "aa" || m3.Generation != 3 || m4.Generation != 3 {
		t.Fatalf("third merge not deterministic: %+v %+v", m3, m4)
	}
}

func TestMergeGenerationLimitBoundary(t *testing.T) {
	cfg := testConfig()
	cfg.MaxGeneration = 2
	g := newTestGraph(t, cfg)
	mustSource(t, g, "nvd", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "nvd", "bb", 20)
	c := mustAdvisory(t, g, "nvd", "cc", 30)
	m := mustMerge(t, g, a, b)
	if m.Generation != 2 {
		t.Fatalf("merge generation=%d, want 2", m.Generation)
	}
	if _, err := g.Merge(m, c); !errors.Is(err, impl.ErrGenerationLimit) {
		t.Fatalf("generation limit: got %v", err)
	}
	if ci, err := g.ClusterInfo("aa"); err != nil || ci.Generation != 2 || ci.Members != 2 {
		t.Fatalf("state changed after generation rejection: %+v err=%v", ci, err)
	}
	if ci, err := g.ClusterInfo("cc"); err != nil || ci.Generation != 1 || ci.Members != 1 {
		t.Fatalf("third cluster changed: %+v err=%v", ci, err)
	}
	if st := g.Stats(); st.Merges != 1 || st.Rejections != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestEscalatePropagatesClusterSeverity(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "nvd", "bb", 60)
	m := mustMerge(t, g, a, b)
	if sev := mustEscalate(t, g, m, "aa", 90); sev != 90 {
		t.Fatalf("severity after raising aa=%d, want 90", sev)
	}
	if ci, _ := g.ClusterInfo("aa"); ci.Severity != 90 {
		t.Fatalf("cluster severity=%d, want 90", ci.Severity)
	}
	if sev := mustEscalate(t, g, m, "bb", 20); sev != 90 {
		t.Fatalf("severity after lowering bb=%d, want 90", sev)
	}
	if sev := mustEscalate(t, g, m, "aa", 15); sev != 20 {
		t.Fatalf("severity after lowering aa=%d, want 20", sev)
	}
	ai, err := g.AdvisoryInfo("aa")
	if err != nil || ai.Score != 15 {
		t.Fatalf("member score not updated: %+v err=%v", ai, err)
	}
	if ci, _ := g.ClusterInfo("bb"); ci.Severity != 20 {
		t.Fatalf("cluster severity=%d, want 20", ci.Severity)
	}
}

func TestEscalateRejectsInvalidScoreAndForeignMember(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "nvd", "bb", 60)
	_ = mustAdvisory(t, g, "nvd", "cc", 30)
	m := mustMerge(t, g, a, b)
	if _, err := g.Escalate(m, "aa", -1); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("negative score: got %v", err)
	}
	if _, err := g.Escalate(m, "aa", 101); !errors.Is(err, impl.ErrInvalidScore) {
		t.Fatalf("score over max: got %v", err)
	}
	if _, err := g.Escalate(m, "cc", 50); !errors.Is(err, impl.ErrAdvisoryUnknown) {
		t.Fatalf("foreign member: got %v", err)
	}
	if _, err := g.Escalate(impl.Handle{Root: "aa", Generation: 1}, "aa", 50); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("stale handle: got %v", err)
	}
	if _, err := g.Escalate(impl.Handle{Root: "zz", Generation: 1}, "zz", 50); !errors.Is(err, impl.ErrAdvisoryUnknown) {
		t.Fatalf("unknown handle: got %v", err)
	}
	if st := g.Stats(); st.Rejections != 5 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	if ci, _ := g.ClusterInfo("aa"); ci.Severity != 60 {
		t.Fatalf("severity changed after rejections: %d", ci.Severity)
	}
}

func TestLookupAndInfoUnknowns(t *testing.T) {
	g := newTestGraph(t, testConfig())
	if _, err := g.LookupAlias("nope"); !errors.Is(err, impl.ErrAliasUnknown) {
		t.Fatalf("unknown alias: got %v", err)
	}
	if _, err := g.LookupAlias(""); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank alias: got %v", err)
	}
	if _, err := g.ClusterInfo(""); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank cluster id: got %v", err)
	}
	if _, err := g.ClusterInfo("nope"); !errors.Is(err, impl.ErrAdvisoryUnknown) {
		t.Fatalf("unknown cluster id: got %v", err)
	}
	if _, err := g.AdvisoryInfo("nope"); !errors.Is(err, impl.ErrAdvisoryUnknown) {
		t.Fatalf("unknown advisory: got %v", err)
	}
	if _, err := g.SourceInfo("nope"); !errors.Is(err, impl.ErrSourceUnknown) {
		t.Fatalf("unknown source: got %v", err)
	}
	if st := g.Stats(); st.Rejections != 0 {
		t.Fatalf("read-only misses moved rejections: %+v", st)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	mustSource(t, g, "ghsa", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "ghsa", "bb", 60)
	c := mustAdvisory(t, g, "nvd", "cc", 30)
	mustBind(t, g, a, "CVE-2025-1000")
	mustBind(t, g, b, "GHSA-xyz")
	m := mustMerge(t, g, a, b)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	other := newTestGraph(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	ci, err := other.ClusterInfo("bb")
	if err != nil || ci.Root != "aa" || ci.Generation != 2 || ci.Severity != 60 ||
		ci.Members != 2 || ci.Aliases != 2 {
		t.Fatalf("restored cluster: %+v err=%v", ci, err)
	}
	ai, err := other.AdvisoryInfo("aa")
	if err != nil || ai.Score != 10 || ai.Members != 2 || len(ai.Aliases) != 2 {
		t.Fatalf("restored advisory: %+v err=%v", ai, err)
	}
	li, err := other.LookupAlias("GHSA-xyz")
	if err != nil || li.Root != "aa" {
		t.Fatalf("restored alias: %+v err=%v", li, err)
	}
	si, err := other.SourceInfo("nvd")
	if err != nil || si.Quota != 10 || si.Used != 2 {
		t.Fatalf("restored source: %+v err=%v", si, err)
	}
	if st := other.Stats(); st.Advisories != 3 || st.Clusters != 2 || st.Aliases != 2 || st.Merges != 1 {
		t.Fatalf("restored stats: %+v", st)
	}
	mustBind(t, other, m, "CVE-2025-2000")
	if sev := mustEscalate(t, other, m, "bb", 90); sev != 90 {
		t.Fatalf("escalation after restore=%d", sev)
	}
	final := mustMerge(t, other, m, c)
	if final.Root != "aa" || final.Generation != 3 {
		t.Fatalf("merge after restore: %+v", final)
	}
	if st := other.Stats(); st.Clusters != 1 || st.Advisories != 3 || st.Merges != 2 {
		t.Fatalf("stats after restore mutations: %+v", st)
	}
}

func TestRestoreRejectsCorruptJSONAndVersionAtomically(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "nvd", "bb", 60)
	mustBind(t, g, a, "CVE-2025-3000")
	mustMerge(t, g, a, b)
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	before := g.Stats()
	for _, data := range [][]byte{[]byte("{"), []byte(""), []byte("null"), []byte("[]")} {
		if err := g.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("corrupt snapshot %q: got %v", string(data), err)
		}
		assertStatsSame(t, g, before)
	}
	badVersion := mutateSnapshot(t, good, func(doc map[string]interface{}) {
		doc["version"] = float64(99)
	})
	if err := g.Restore(badVersion); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("version mismatch: got %v", err)
	}
	assertStatsSame(t, g, before)
	ci, err := g.ClusterInfo("bb")
	if err != nil || ci.Root != "aa" || ci.Generation != 2 || ci.Members != 2 || ci.Aliases != 1 {
		t.Fatalf("live state changed after corrupt restores: %+v err=%v", ci, err)
	}
}

func TestRestoreRejectsConfigAndSourceInconsistency(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	mustAdvisory(t, g, "nvd", "CVE-2025-4000", 42)
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	configMap := func(doc map[string]interface{}) map[string]interface{} {
		m, ok := doc["config"].(map[string]interface{})
		if !ok {
			t.Fatalf("snapshot config is not an object")
		}
		return m
	}
	cases := map[string]func(doc map[string]interface{}){
		"zero-max-advisories": func(doc map[string]interface{}) {
			configMap(doc)["max_advisories"] = float64(0)
		},
		"zero-max-generation": func(doc map[string]interface{}) {
			configMap(doc)["max_generation"] = float64(0)
		},
		"blank-source-name": func(doc map[string]interface{}) {
			snapshotList(t, doc, "sources")[0].(map[string]interface{})["name"] = ""
		},
		"zero-source-quota": func(doc map[string]interface{}) {
			snapshotList(t, doc, "sources")[0].(map[string]interface{})["quota"] = float64(0)
		},
		"used-over-quota": func(doc map[string]interface{}) {
			snapshotList(t, doc, "sources")[0].(map[string]interface{})["used"] = float64(11)
		},
		"used-mismatch": func(doc map[string]interface{}) {
			snapshotList(t, doc, "sources")[0].(map[string]interface{})["used"] = float64(0)
		},
		"duplicate-source": func(doc map[string]interface{}) {
			sources := snapshotList(t, doc, "sources")
			doc["sources"] = append(sources, sources[0])
		},
	}
	before := g.Stats()
	for name, fn := range cases {
		bad := mutateSnapshot(t, good, fn)
		if err := g.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: expected ErrInvalidSnapshot, got %v", name, err)
		}
		assertStatsSame(t, g, before)
	}
	si, err := g.SourceInfo("nvd")
	if err != nil || si.Used != 1 || si.Quota != 10 {
		t.Fatalf("source changed after rejected restores: %+v err=%v", si, err)
	}
	ci, err := g.ClusterInfo("CVE-2025-4000")
	if err != nil || ci.Severity != 42 || ci.Members != 1 {
		t.Fatalf("cluster changed after rejected restores: %+v err=%v", ci, err)
	}
}

func TestRestoreRejectsClusterInconsistency(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	mustSource(t, g, "ghsa", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "ghsa", "bb", 60)
	_ = mustAdvisory(t, g, "nvd", "cc", 30)
	mustBind(t, g, a, "cve-a1")
	mustBind(t, g, a, "cve-a2")
	if err := g.BindAlias(b, "cve-a1"); !errors.Is(err, impl.ErrAliasConflict) {
		t.Fatalf("seed conflict: got %v", err)
	}
	mustMerge(t, g, a, b)
	good, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	mainCluster := func(doc map[string]interface{}) map[string]interface{} {
		return snapshotClusterByRoot(t, doc, "aa")
	}
	cases := map[string]func(doc map[string]interface{}){
		"blank-root": func(doc map[string]interface{}) {
			mainCluster(doc)["root"] = ""
		},
		"zero-generation": func(doc map[string]interface{}) {
			mainCluster(doc)["generation"] = float64(0)
		},
		"generation-over-max": func(doc map[string]interface{}) {
			mainCluster(doc)["generation"] = float64(1 << 21)
		},
		"severity-mismatch": func(doc map[string]interface{}) {
			mainCluster(doc)["severity"] = float64(61)
		},
		"member-score-over-max": func(doc map[string]interface{}) {
			snapshotMemberByID(t, mainCluster(doc), "aa")["score"] = float64(101)
		},
		"member-score-negative": func(doc map[string]interface{}) {
			snapshotMemberByID(t, mainCluster(doc), "aa")["score"] = float64(-1)
		},
		"blank-member-id": func(doc map[string]interface{}) {
			snapshotMemberByID(t, mainCluster(doc), "aa")["id"] = ""
		},
		"unknown-member-source": func(doc map[string]interface{}) {
			snapshotMemberByID(t, mainCluster(doc), "aa")["source"] = "ghost"
		},
		"root-not-a-member": func(doc map[string]interface{}) {
			mainCluster(doc)["root"] = "zz"
		},
		"root-not-minimal": func(doc map[string]interface{}) {
			mainCluster(doc)["root"] = "bb"
		},
		"blank-alias": func(doc map[string]interface{}) {
			cluster := mainCluster(doc)
			cluster["aliases"] = append(snapshotList(t, cluster, "aliases"), "")
		},
		"duplicate-alias-across-clusters": func(doc map[string]interface{}) {
			cluster := snapshotClusterByRoot(t, doc, "cc")
			cluster["aliases"] = append(snapshotList(t, cluster, "aliases"), "cve-a1")
		},
		"alias-over-limit": func(doc map[string]interface{}) {
			config, ok := doc["config"].(map[string]interface{})
			if !ok {
				t.Fatalf("snapshot config is not an object")
			}
			config["max_aliases"] = float64(1)
		},
		"cluster-over-limit": func(doc map[string]interface{}) {
			config, ok := doc["config"].(map[string]interface{})
			if !ok {
				t.Fatalf("snapshot config is not an object")
			}
			config["max_cluster_size"] = float64(1)
		},
		"total-over-capacity": func(doc map[string]interface{}) {
			config, ok := doc["config"].(map[string]interface{})
			if !ok {
				t.Fatalf("snapshot config is not an object")
			}
			config["max_advisories"] = float64(2)
		},
		"conflicts-below-cluster-sum": func(doc map[string]interface{}) {
			stats, ok := doc["stats"].(map[string]interface{})
			if !ok {
				t.Fatalf("snapshot stats is not an object")
			}
			stats["conflicts"] = float64(0)
		},
		"duplicate-member-across-clusters": func(doc map[string]interface{}) {
			mainMembers := snapshotList(t, mainCluster(doc), "members")
			other := snapshotClusterByRoot(t, doc, "cc")
			other["members"] = append(snapshotList(t, other, "members"), mainMembers[0])
		},
		"duplicate-cluster-root": func(doc map[string]interface{}) {
			clusters := snapshotList(t, doc, "clusters")
			doc["clusters"] = append(clusters, clusters[0])
		},
		"empty-cluster": func(doc map[string]interface{}) {
			snapshotClusterByRoot(t, doc, "cc")["members"] = []interface{}{}
		},
	}
	before := g.Stats()
	for name, fn := range cases {
		bad := mutateSnapshot(t, good, fn)
		if err := g.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: expected ErrInvalidSnapshot, got %v", name, err)
		}
		assertStatsSame(t, g, before)
	}
	ci, err := g.ClusterInfo("bb")
	if err != nil || ci.Root != "aa" || ci.Generation != 2 || ci.Severity != 60 ||
		ci.Members != 2 || ci.Aliases != 2 || ci.Conflicts != 1 {
		t.Fatalf("live cluster changed after rejected restores: %+v err=%v", ci, err)
	}
}

func TestRestoreRejectsRollbackOldRootAndMissingEntries(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "nvd", 10)
	a := mustAdvisory(t, g, "nvd", "aa", 10)
	b := mustAdvisory(t, g, "nvd", "bb", 60)
	m := mustMerge(t, g, a, b)
	early, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	c := mustAdvisory(t, g, "nvd", "cc", 30)
	mustMerge(t, g, m, c)
	before := g.Stats()
	if err := g.Restore(early); !errors.Is(err, impl.ErrSnapshotRollback) {
		t.Fatalf("rollback restore: expected ErrSnapshotRollback, got %v", err)
	}
	assertStatsSame(t, g, before)
	if ci, err := g.ClusterInfo("bb"); err != nil || ci.Root != "aa" || ci.Generation != 3 || ci.Members != 3 {
		t.Fatalf("live cluster changed after rollback attempt: %+v err=%v", ci, err)
	}

	g2 := newTestGraph(t, testConfig())
	mustSource(t, g2, "nvd", 10)
	mustAdvisory(t, g2, "nvd", "aa", 10)
	missing, err := g2.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	mustAdvisory(t, g2, "nvd", "bb", 20)
	before2 := g2.Stats()
	if err := g2.Restore(missing); !errors.Is(err, impl.ErrSnapshotRollback) {
		t.Fatalf("missing-entry restore: expected ErrSnapshotRollback, got %v", err)
	}
	assertStatsSame(t, g2, before2)
	if st := g2.Stats(); st.Advisories != 2 || st.Clusters != 2 {
		t.Fatalf("missing-entry restore dropped state: %+v", st)
	}

	good3, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	split := mutateSnapshot(t, good3, func(doc map[string]interface{}) {
		clusters := snapshotList(t, doc, "clusters")
		var main map[string]interface{}
		for _, item := range clusters {
			cluster := item.(map[string]interface{})
			if snapshotStr(t, cluster, "root") == "aa" {
				main = cluster
			}
		}
		if main == nil {
			t.Fatal("snapshot has no aa cluster")
		}
		var moved map[string]interface{}
		kept := make([]interface{}, 0)
		for _, item := range snapshotList(t, main, "members") {
			member := item.(map[string]interface{})
			if snapshotStr(t, member, "id") == "bb" {
				moved = member
			} else {
				kept = append(kept, item)
			}
		}
		if moved == nil {
			t.Fatal("snapshot has no bb member")
		}
		main["members"] = kept
		main["severity"] = float64(30)
		splitCluster := map[string]interface{}{
			"root":       "bb",
			"generation": float64(3),
			"severity":   snapshotNum(t, moved, "score"),
			"conflicts":  float64(0),
			"members":    []interface{}{moved},
			"aliases":    []interface{}{},
		}
		doc["clusters"] = append(clusters, splitCluster)
	})
	before3 := g.Stats()
	if err := g.Restore(split); !errors.Is(err, impl.ErrSnapshotRollback) {
		t.Fatalf("split restore: expected ErrSnapshotRollback, got %v", err)
	}
	assertStatsSame(t, g, before3)
	if ci, err := g.ClusterInfo("cc"); err != nil || ci.Root != "aa" || ci.Generation != 3 || ci.Members != 3 {
		t.Fatalf("live cluster changed after split attempt: %+v err=%v", ci, err)
	}
}

func TestConcurrentAddAdvisory64ExactQuota(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "feed", 64)
	var ok, quota, other atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := g.AddAdvisory("feed", fmt.Sprintf("cve-64-%03d", i), 1); err == nil {
				ok.Add(1)
			} else if errors.Is(err, impl.ErrQuotaExceeded) {
				quota.Add(1)
			} else {
				other.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if ok.Load() != 64 || quota.Load() != 0 || other.Load() != 0 {
		t.Fatalf("ok=%d quota=%d other=%d", ok.Load(), quota.Load(), other.Load())
	}
	si, err := g.SourceInfo("feed")
	if err != nil || si.Used != 64 || si.Quota != 64 {
		t.Fatalf("source info: %+v err=%v", si, err)
	}
	if st := g.Stats(); st.Advisories != 64 || st.Clusters != 64 {
		t.Fatalf("stats: %+v", st)
	}
}

func TestConcurrentAddAdvisory128GlobalCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxAdvisories = 64
	g := newTestGraph(t, cfg)
	mustSource(t, g, "feed", 1000)
	var ok, capacity, other atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := g.AddAdvisory("feed", fmt.Sprintf("cve-128-%03d", i), 2); err == nil {
				ok.Add(1)
			} else if errors.Is(err, impl.ErrCapacityExceeded) {
				capacity.Add(1)
			} else {
				other.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if ok.Load() != 64 || capacity.Load() != 64 || other.Load() != 0 {
		t.Fatalf("ok=%d capacity=%d other=%d", ok.Load(), capacity.Load(), other.Load())
	}
	if st := g.Stats(); st.Advisories != 64 || st.Clusters != 64 {
		t.Fatalf("stats: %+v", st)
	}
	si, _ := g.SourceInfo("feed")
	if si.Used != 64 {
		t.Fatalf("source used=%d, want 64", si.Used)
	}
}

func TestConcurrentAliasClaimOneWinner(t *testing.T) {
	g := newTestGraph(t, testConfig())
	mustSource(t, g, "feed", 100)
	handles := make([]impl.Handle, 64)
	for i := 0; i < 64; i++ {
		handles[i] = mustAdvisory(t, g, "feed", fmt.Sprintf("adv-%02d", i), int64(i%100))
	}
	const alias = "CVE-2026-0001"
	var ok, conflict, other atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := g.BindAlias(handles[i], alias)
			if err == nil {
				ok.Add(1)
			} else if errors.Is(err, impl.ErrAliasConflict) {
				conflict.Add(1)
			} else {
				other.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if ok.Load() != 1 || conflict.Load() != 63 || other.Load() != 0 {
		t.Fatalf("ok=%d conflict=%d other=%d", ok.Load(), conflict.Load(), other.Load())
	}
	if st := g.Stats(); st.Aliases != 1 || st.Conflicts != 63 {
		t.Fatalf("stats: %+v", st)
	}
	ci, err := g.LookupAlias(alias)
	if err != nil || ci.Root == "" || ci.Aliases != 1 {
		t.Fatalf("alias owner: %+v err=%v", ci, err)
	}
}

func TestConcurrentMergeTournament128(t *testing.T) {
	cfg := testConfig()
	cfg.MaxAdvisories = 128
	cfg.MaxClusterSize = 128
	g := newTestGraph(t, cfg)
	mustSource(t, g, "feed", 128)
	handles := make([]impl.Handle, 128)
	var maxScore int64
	for i := 0; i < 128; i++ {
		score := int64(i%50 + 1)
		if score > maxScore {
			maxScore = score
		}
		handles[i] = mustAdvisory(t, g, "feed", fmt.Sprintf("adv-%03d", i), score)
	}
	cur := handles
	rounds := 0
	for len(cur) > 1 {
		next := make([]impl.Handle, len(cur)/2)
		errs := make([]error, len(next))
		var wg sync.WaitGroup
		for i := range next {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				h, err := g.Merge(cur[2*i], cur[2*i+1])
				if err != nil {
					errs[i] = err
					return
				}
				next[i] = h
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("round %d merge %d failed: %v", rounds, i, err)
			}
		}
		cur = next
		rounds++
	}
	if rounds != 7 {
		t.Fatalf("rounds=%d, want 7", rounds)
	}
	final := cur[0]
	if final.Root != "adv-000" || final.Generation != 8 {
		t.Fatalf("final handle: %+v", final)
	}
	ci, err := g.ClusterInfo("adv-127")
	if err != nil || ci.Root != "adv-000" || ci.Generation != 8 || ci.Members != 128 ||
		ci.Severity != maxScore || ci.Aliases != 0 || ci.Conflicts != 0 {
		t.Fatalf("final cluster: %+v err=%v", ci, err)
	}
	if st := g.Stats(); st.Clusters != 1 || st.Merges != 127 || st.Advisories != 128 {
		t.Fatalf("stats: %+v", st)
	}
	for _, h := range []impl.Handle{handles[0], handles[1], handles[127]} {
		if err := g.BindAlias(h, "late-"+h.Root); !errors.Is(err, impl.ErrStaleHandle) {
			t.Fatalf("stale handle %+v: got %v", h, err)
		}
	}
	mustBind(t, g, final, "post-merge")
	if vi, err := g.LookupAlias("post-merge"); err != nil || vi.Root != "adv-000" {
		t.Fatalf("alias after tournament: %+v err=%v", vi, err)
	}
}

func TestDualGoalTrapStaleHandlesUnderLoad(t *testing.T) {
	cfg := impl.Config{
		MaxAdvisories:  128,
		MaxClusterSize: 128,
		MaxAliases:     32,
		MaxScore:       100,
		MaxGeneration:  1 << 20,
	}
	g := newTestGraph(t, cfg)
	mustSource(t, g, "feed", 128)
	handles := make([]impl.Handle, 0, 128)
	for i := 0; i < 128; i++ {
		handles = append(handles, mustAdvisory(t, g, "feed", fmt.Sprintf("adv-%03d", i), int64(i%100+1)))
	}
	staleSnapshot, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	cur := handles
	for len(cur) > 1 {
		next := make([]impl.Handle, len(cur)/2)
		errs := make([]error, len(next))
		var wg sync.WaitGroup
		for i := range next {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				h, err := g.Merge(cur[2*i], cur[2*i+1])
				if err != nil {
					errs[i] = err
					return
				}
				next[i] = h
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("tournament merge %d failed: %v", i, err)
			}
		}
		cur = next
	}
	merged := cur[0]
	if merged.Root != "adv-000" || merged.Generation != 8 {
		t.Fatalf("merged handle: %+v", merged)
	}

	var aliasOK, phaseOneBad atomic.Int64
	var phaseOne sync.WaitGroup
	for i := 0; i < 32; i++ {
		phaseOne.Add(1)
		go func(i int) {
			defer phaseOne.Done()
			if err := g.BindAlias(merged, fmt.Sprintf("ali-%02d", i)); err != nil {
				phaseOneBad.Add(1)
				return
			}
			aliasOK.Add(1)
		}(i)
	}
	phaseOne.Wait()
	if aliasOK.Load() != 32 || phaseOneBad.Load() != 0 {
		t.Fatalf("alias budget phase: ok=%d bad=%d", aliasOK.Load(), phaseOneBad.Load())
	}

	var overflowLimit, staleReject, capacityReject, rollbackReject, escalateOK, phaseTwoBad atomic.Int64
	var phaseTwo sync.WaitGroup
	for i := 0; i < 32; i++ {
		i := i
		phaseTwo.Add(1)
		go func() {
			defer phaseTwo.Done()
			if err := g.BindAlias(merged, fmt.Sprintf("ali-%02d", i+32)); errors.Is(err, impl.ErrAliasLimit) {
				overflowLimit.Add(1)
			} else {
				phaseTwoBad.Add(1)
			}
		}()
	}
	for i := 0; i < 64; i++ {
		i := i
		phaseTwo.Add(1)
		go func() {
			defer phaseTwo.Done()
			if err := g.BindAlias(handles[i], fmt.Sprintf("stale-%02d", i)); errors.Is(err, impl.ErrStaleHandle) {
				staleReject.Add(1)
			} else {
				phaseTwoBad.Add(1)
			}
		}()
	}
	for i := 0; i < 16; i++ {
		phaseTwo.Add(1)
		go func() {
			defer phaseTwo.Done()
			if err := g.Restore(staleSnapshot); errors.Is(err, impl.ErrSnapshotRollback) {
				rollbackReject.Add(1)
			} else {
				phaseTwoBad.Add(1)
			}
		}()
	}
	for i := 0; i < 32; i++ {
		i := i
		phaseTwo.Add(1)
		go func() {
			defer phaseTwo.Done()
			if _, err := g.AddAdvisory("feed", fmt.Sprintf("extra-%02d", i), 5); errors.Is(err, impl.ErrCapacityExceeded) {
				capacityReject.Add(1)
			} else {
				phaseTwoBad.Add(1)
			}
		}()
	}
	for i := 0; i < 32; i++ {
		i := i
		phaseTwo.Add(1)
		go func() {
			defer phaseTwo.Done()
			sev, err := g.Escalate(merged, fmt.Sprintf("adv-%03d", i), 100)
			if err != nil || sev != 100 {
				phaseTwoBad.Add(1)
				return
			}
			escalateOK.Add(1)
		}()
	}
	phaseTwo.Wait()
	if overflowLimit.Load() != 32 || staleReject.Load() != 64 || rollbackReject.Load() != 16 ||
		capacityReject.Load() != 32 || escalateOK.Load() != 32 || phaseTwoBad.Load() != 0 {
		t.Fatalf("mixed round: limit=%d stale=%d rollback=%d capacity=%d escalate=%d bad=%d",
			overflowLimit.Load(), staleReject.Load(), rollbackReject.Load(),
			capacityReject.Load(), escalateOK.Load(), phaseTwoBad.Load())
	}
	st := g.Stats()
	if st.Advisories != 128 || st.Clusters != 1 || st.Aliases != 32 || st.Merges != 127 ||
		st.Conflicts != 0 || st.Rejections != 128 {
		t.Fatalf("stats after dual workload: %+v", st)
	}
	ci, err := g.ClusterInfo("adv-127")
	if err != nil || ci.Root != "adv-000" || ci.Generation != 8 || ci.Members != 128 ||
		ci.Aliases != 32 || ci.Severity != 100 || ci.Conflicts != 0 {
		t.Fatalf("cluster after dual workload: %+v err=%v", ci, err)
	}
	si, err := g.SourceInfo("feed")
	if err != nil || si.Quota != 128 || si.Used != 128 {
		t.Fatalf("source after dual workload: %+v err=%v", si, err)
	}
	for _, name := range []string{"ali-32", "ali-63", "stale-00"} {
		if _, err := g.LookupAlias(name); !errors.Is(err, impl.ErrAliasUnknown) {
			t.Fatalf("rejected alias %q leaked: %v", name, err)
		}
	}
	if vi, err := g.LookupAlias("ali-31"); err != nil || vi.Root != "adv-000" {
		t.Fatalf("kept alias: %+v err=%v", vi, err)
	}
	if err := g.BindAlias(impl.Handle{Root: "adv-000", Generation: 1}, "late-1"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("stale generation accepted: %v", err)
	}
	if err := g.BindAlias(impl.Handle{Root: "adv-127", Generation: 8}, "late-2"); !errors.Is(err, impl.ErrStaleHandle) {
		t.Fatalf("old root accepted: %v", err)
	}
	finalSnapshot, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	fresh := newTestGraph(t, cfg)
	if err := fresh.Restore(finalSnapshot); err != nil {
		t.Fatalf("final Restore failed: %v", err)
	}
	fc, err := fresh.ClusterInfo("adv-000")
	if err != nil || fc.Generation != 8 || fc.Members != 128 || fc.Aliases != 32 || fc.Severity != 100 {
		t.Fatalf("restored final cluster: %+v err=%v", fc, err)
	}
}
