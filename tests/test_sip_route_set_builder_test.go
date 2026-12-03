package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-17"
)

func newBuilder(t *testing.T) *impl.SipRouteSetBuilder {
	t.Helper()
	b := impl.NewSipRouteSetBuilder()
	if b == nil {
		t.Fatal("NewSipRouteSetBuilder returned nil")
	}
	return b
}

func mustBuild(t *testing.T, b *impl.SipRouteSetBuilder, role string, recordRoute []string, target string) []impl.RouteEntry {
	t.Helper()
	set, err := b.Build(role, recordRoute, target)
	if err != nil {
		t.Fatalf("Build(%q, %v, %q) failed: %v", role, recordRoute, target, err)
	}
	return set
}

func hostsOf(set []impl.RouteEntry) []string {
	out := make([]string, len(set))
	for i, entry := range set {
		out[i] = entry.Host
	}
	return out
}

func sameStrings(got, want []string) bool {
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

func TestNewBuilderReportsEmptyState(t *testing.T) {
	b := newBuilder(t)
	if set := b.RouteSet(); len(set) != 0 {
		t.Fatalf("RouteSet of a new builder = %v, want no entries", set)
	}
	if entries := b.Entries(); len(entries) != 0 {
		t.Fatalf("Entries of a new builder = %v, want no entries", entries)
	}
	if stats := b.Stats(); stats != (impl.Stats{}) {
		t.Fatalf("Stats of a new builder = %+v, want the zero value", stats)
	}
	hop, err := b.NextHop(nil, "callee.example.net")
	if err != nil {
		t.Fatalf("NextHop with no route set failed: %v", err)
	}
	if hop != "callee.example.net" {
		t.Fatalf("NextHop with no route set = %q, want the remote target", hop)
	}
}

func TestBuildReversesRecordRouteForCallingParty(t *testing.T) {
	b := newBuilder(t)
	set := mustBuild(t, b, impl.RoleUAC,
		[]string{"edge1.example.net;lr", "edge2.example.net;lr", "edge3.example.net;lr"},
		"callee.example.net")
	if got, want := hostsOf(set), []string{"edge3.example.net", "edge2.example.net", "edge1.example.net"}; !sameStrings(got, want) {
		t.Fatalf("Build(uac) route set = %v, want %v", got, want)
	}
	entries := b.Entries()
	want := []string{"edge3.example.net;lr", "edge2.example.net;lr", "edge1.example.net;lr"}
	if !sameStrings(entries, want) {
		t.Fatalf("Entries() = %v, want %v", entries, want)
	}
	stats := b.Stats()
	if stats.Entries != 3 || stats.Loose != 3 || stats.Strict != 0 || stats.Frozen != 0 || stats.Builds != 1 {
		t.Fatalf("Stats after one build = %+v, want 3 loose entries, not frozen, 1 build", stats)
	}
}

func TestBuildKeepsRecordRouteForAnsweringParty(t *testing.T) {
	b := newBuilder(t)
	set := mustBuild(t, b, impl.RoleUAS,
		[]string{"edge1.example.net;lr;ttl=60", "edge2.example.net"},
		"callee.example.net")
	if len(set) != 2 {
		t.Fatalf("Build(uas) route set = %v, want 2 entries", set)
	}
	if set[0].Host != "edge1.example.net" || set[0].Params != "lr;ttl=60" || !set[0].Loose {
		t.Fatalf("first entry = %+v, want edge1 with the original lr;ttl=60 parameters and loose routing", set[0])
	}
	if set[1].Host != "edge2.example.net" || set[1].Params != "" || set[1].Loose {
		t.Fatalf("second entry = %+v, want edge2 without parameters and with strict routing", set[1])
	}
	entries := b.Entries()
	want := []string{"edge1.example.net;lr;ttl=60", "edge2.example.net"}
	if !sameStrings(entries, want) {
		t.Fatalf("Entries() = %v, want %v", entries, want)
	}
	stats := b.Stats()
	if stats.Entries != 2 || stats.Loose != 1 || stats.Strict != 1 || stats.Frozen != 0 || stats.Builds != 1 {
		t.Fatalf("Stats after Build(uas) = %+v, want 2 entries split one loose and one strict", stats)
	}
}

func TestBuildRejectsUnknownRole(t *testing.T) {
	b := newBuilder(t)
	for _, role := range []string{"caller", "proxy", "", "UAC"} {
		if _, err := b.Build(role, []string{"edge.example.net;lr"}, "callee.example.net"); !errors.Is(err, impl.ErrInvalidRole) {
			t.Fatalf("Build with role %q error = %v, want ErrInvalidRole", role, err)
		}
	}
	if stats := b.Stats(); stats != (impl.Stats{}) {
		t.Fatalf("Stats after rejected builds = %+v, want the zero value", stats)
	}
	if set := b.RouteSet(); len(set) != 0 {
		t.Fatalf("RouteSet after rejected builds = %v, want no entries", set)
	}
}

func TestBuildRejectsEmptyTarget(t *testing.T) {
	b := newBuilder(t)
	if _, err := b.Build(impl.RoleUAS, []string{"edge.example.net;lr"}, ""); !errors.Is(err, impl.ErrEmptyTarget) {
		t.Fatalf("Build with an empty target error = %v, want ErrEmptyTarget", err)
	}
	mustBuild(t, b, impl.RoleUAS, []string{"edge1.example.net;lr"}, "callee.example.net")
	if _, err := b.Build(impl.RoleUAS, []string{"edge2.example.net;lr"}, ""); !errors.Is(err, impl.ErrEmptyTarget) {
		t.Fatalf("second Build with an empty target error = %v, want ErrEmptyTarget", err)
	}
	if got := hostsOf(b.RouteSet()); !sameStrings(got, []string{"edge1.example.net"}) {
		t.Fatalf("route set after a rejected rebuild = %v, want the original edge1 entry", got)
	}
	stats := b.Stats()
	if stats.Entries != 1 || stats.Builds != 1 {
		t.Fatalf("Stats after a rejected rebuild = %+v, want 1 entry and 1 build", stats)
	}
}

func TestBuildRejectsMalformedRecordRoute(t *testing.T) {
	b := newBuilder(t)
	mustBuild(t, b, impl.RoleUAS, []string{"edge1.example.net;lr"}, "callee.example.net")
	bad := [][]string{
		{""},
		{";lr"},
		{"edge.example.net;;lr"},
		{"edge.example.net;=60"},
		{"bad host.example.net;lr"},
		{"edge.example.net;lr;"},
	}
	for _, recordRoute := range bad {
		if _, err := b.Build(impl.RoleUAS, recordRoute, "callee.example.net"); !errors.Is(err, impl.ErrBadRecordRoute) {
			t.Fatalf("Build(%v) error = %v, want ErrBadRecordRoute", recordRoute, err)
		}
	}
	if got := hostsOf(b.RouteSet()); !sameStrings(got, []string{"edge1.example.net"}) {
		t.Fatalf("route set after rejected builds = %v, want the original edge1 entry", got)
	}
	stats := b.Stats()
	if stats.Entries != 1 || stats.Builds != 1 {
		t.Fatalf("Stats after rejected builds = %+v, want 1 entry and 1 build", stats)
	}
}

func TestIsLooseFollowsLrParameter(t *testing.T) {
	b := newBuilder(t)
	cases := []struct {
		params string
		want   bool
	}{
		{"lr", true},
		{"lr;ttl=60", true},
		{"ttl=60;lr", true},
		{"ttl=60", false},
		{"", false},
		{"lrx", false},
	}
	for _, c := range cases {
		entry := impl.RouteEntry{Host: "edge.example.net", Params: c.params, Loose: !c.want}
		if got := b.IsLoose(entry); got != c.want {
			t.Fatalf("IsLoose(entry with params %q) = %v, want %v", c.params, got, c.want)
		}
	}
}

func TestNextHopUsesFirstLooseEntry(t *testing.T) {
	b := newBuilder(t)
	set := mustBuild(t, b, impl.RoleUAS,
		[]string{"edge1.example.net;lr", "edge2.example.net;lr"},
		"callee.example.net")
	hop, err := b.NextHop(set, "callee.example.net")
	if err != nil {
		t.Fatalf("NextHop failed: %v", err)
	}
	if hop != "edge1.example.net" {
		t.Fatalf("NextHop = %q, want the first loose entry edge1.example.net", hop)
	}
	hop, err = b.NextHop([]impl.RouteEntry{{Host: "edge7.example.net", Params: "lr", Loose: true}}, "callee.example.net")
	if err != nil {
		t.Fatalf("NextHop with a single loose entry failed: %v", err)
	}
	if hop != "edge7.example.net" {
		t.Fatalf("NextHop with a single loose entry = %q, want edge7.example.net", hop)
	}
}

func TestNextHopWithoutRouteSetUsesTarget(t *testing.T) {
	b := newBuilder(t)
	hop, err := b.NextHop(nil, "callee.example.net")
	if err != nil {
		t.Fatalf("NextHop(nil) failed: %v", err)
	}
	if hop != "callee.example.net" {
		t.Fatalf("NextHop(nil) = %q, want the remote target", hop)
	}
	hop, err = b.NextHop([]impl.RouteEntry{}, "edge.example.net")
	if err != nil {
		t.Fatalf("NextHop with an empty route set failed: %v", err)
	}
	if hop != "edge.example.net" {
		t.Fatalf("NextHop with an empty route set = %q, want the remote target", hop)
	}
}

func TestNextHopRejectsEmptyTarget(t *testing.T) {
	b := newBuilder(t)
	if _, err := b.NextHop(nil, ""); !errors.Is(err, impl.ErrEmptyTarget) {
		t.Fatalf("NextHop with no target error = %v, want ErrEmptyTarget", err)
	}
	set := []impl.RouteEntry{{Host: "edge.example.net", Params: "lr", Loose: true}}
	if _, err := b.NextHop(set, ""); !errors.Is(err, impl.ErrEmptyTarget) {
		t.Fatalf("NextHop over a route set with no target error = %v, want ErrEmptyTarget", err)
	}
}

func TestFreezeLocksTheRouteSet(t *testing.T) {
	b := newBuilder(t)
	mustBuild(t, b, impl.RoleUAS, []string{"edge1.example.net;lr"}, "callee.example.net")
	if err := b.Freeze(); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	if stats := b.Stats(); stats.Frozen != 1 || stats.Entries != 1 {
		t.Fatalf("Stats after Freeze = %+v, want 1 entry marked frozen", stats)
	}
	if _, err := b.Build(impl.RoleUAS, []string{"edge9.example.net;lr"}, "callee.example.net"); !errors.Is(err, impl.ErrRouteSetFrozen) {
		t.Fatalf("Build after Freeze error = %v, want ErrRouteSetFrozen", err)
	}
	if got := hostsOf(b.RouteSet()); !sameStrings(got, []string{"edge1.example.net"}) {
		t.Fatalf("route set after a rejected rebuild = %v, want the frozen edge1 entry", got)
	}
	stats := b.Stats()
	if stats.Entries != 1 || stats.Builds != 1 || stats.Frozen != 1 {
		t.Fatalf("Stats after a rejected rebuild = %+v, want the frozen route set unchanged", stats)
	}
}

func TestRouteSetAndEntriesAreCopies(t *testing.T) {
	b := newBuilder(t)
	mustBuild(t, b, impl.RoleUAS,
		[]string{"edge1.example.net;lr", "edge2.example.net;lr"},
		"callee.example.net")
	set := b.RouteSet()
	set[0].Host = "tampered.example.net"
	set[1].Params = "lr;ttl=1"
	if got := hostsOf(b.RouteSet()); !sameStrings(got, []string{"edge1.example.net", "edge2.example.net"}) {
		t.Fatalf("stored hosts after mutating a RouteSet copy = %v, want the original entries", got)
	}
	if got := b.Entries(); !sameStrings(got, []string{"edge1.example.net;lr", "edge2.example.net;lr"}) {
		t.Fatalf("stored entries after mutating a RouteSet copy = %v, want the original entries", got)
	}
	entries := b.Entries()
	entries[0] = "tampered.example.net;lr"
	if got := b.Entries(); got[0] != "edge1.example.net;lr" {
		t.Fatalf("stored entry after mutating an Entries copy = %q, want edge1.example.net;lr", got[0])
	}
}

func TestNormalizeKeepsOrderAndParameters(t *testing.T) {
	b := newBuilder(t)
	got, err := b.Normalize([]string{"edge-b.example.net;lr;ttl=60", "edge-a.example.net;lr"})
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Normalize returned %d entries, want 2", len(got))
	}
	if got[0].Host != "edge-b.example.net" || got[0].Params != "lr;ttl=60" || !got[0].Loose {
		t.Fatalf("first normalized entry = %+v, want edge-b with lr;ttl=60 and loose routing", got[0])
	}
	if got[1].Host != "edge-a.example.net" || got[1].Params != "lr" || !got[1].Loose {
		t.Fatalf("second normalized entry = %+v, want edge-a with lr and loose routing", got[1])
	}
	if _, err := b.Normalize([]string{"edge-a.example.net", ";lr"}); !errors.Is(err, impl.ErrBadRecordRoute) {
		t.Fatalf("Normalize of a malformed list error = %v, want ErrBadRecordRoute", err)
	}
	mustBuild(t, b, impl.RoleUAS, []string{"edge1.example.net;lr"}, "callee.example.net")
	if _, err := b.Normalize([]string{"edge9.example.net;lr"}); err != nil {
		t.Fatalf("Normalize after a build failed: %v", err)
	}
	if got := hostsOf(b.RouteSet()); !sameStrings(got, []string{"edge1.example.net"}) {
		t.Fatalf("route set after Normalize = %v, want the built edge1 entry", got)
	}
	stats := b.Stats()
	if stats.Entries != 1 || stats.Builds != 1 {
		t.Fatalf("Stats after Normalize = %+v, want 1 entry and 1 build", stats)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	src := newBuilder(t)
	mustBuild(t, src, impl.RoleUAC,
		[]string{"edge1.example.net;lr", "edge2.example.net;lr"},
		"callee.example.net")
	if err := src.Freeze(); err != nil {
		t.Fatalf("Freeze failed: %v", err)
	}
	snap, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Role != impl.RoleUAC || !snap.Frozen || snap.Target != "callee.example.net" {
		t.Fatalf("snapshot header = role %q frozen %v target %q, want uac/frozen/callee.example.net", snap.Role, snap.Frozen, snap.Target)
	}
	if got := hostsOf(snap.Entries); !sameStrings(got, []string{"edge2.example.net", "edge1.example.net"}) {
		t.Fatalf("snapshot entries = %v, want the reversed calling-party order", got)
	}

	dst := newBuilder(t)
	if err := dst.Restore(impl.Snapshot{}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a zero snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if err := dst.Restore(snap); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	want := []string{"edge2.example.net;lr", "edge1.example.net;lr"}
	if got := dst.Entries(); !sameStrings(got, want) {
		t.Fatalf("restored entries = %v, want %v", got, want)
	}
	stats := dst.Stats()
	if stats.Entries != 2 || stats.Loose != 2 || stats.Strict != 0 || stats.Frozen != 1 {
		t.Fatalf("Stats after Restore = %+v, want the frozen two-entry route set", stats)
	}
	if _, err := dst.Build(impl.RoleUAC, []string{"edge8.example.net;lr"}, "callee.example.net"); !errors.Is(err, impl.ErrRouteSetFrozen) {
		t.Fatalf("Build on a restored frozen set error = %v, want ErrRouteSetFrozen", err)
	}
	if err := dst.Restore(impl.Snapshot{Role: "proxy", Target: "callee.example.net"}); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an unknown role error = %v, want ErrInvalidSnapshot", err)
	}
	if got := dst.Entries(); !sameStrings(got, want) {
		t.Fatalf("restored entries after a rejected Restore = %v, want %v", got, want)
	}
}

func TestConcurrentBuildsKeepOneRouteSet(t *testing.T) {
	b := newBuilder(t)
	const builders = 8
	start := make(chan struct{})
	failures := make(chan error, builders)
	var building sync.WaitGroup
	for i := 0; i < builders; i++ {
		building.Add(1)
		go func() {
			defer building.Done()
			<-start
			if _, err := b.Build(impl.RoleUAS,
				[]string{"edge1.example.net;lr", "edge2.example.net;lr"},
				"callee.example.net"); err != nil {
				failures <- err
			}
		}()
	}

	const readers = 4
	observed := make(chan int, readers*100)
	var reading sync.WaitGroup
	for i := 0; i < readers; i++ {
		reading.Add(1)
		go func() {
			defer reading.Done()
			<-start
			for j := 0; j < 100; j++ {
				routeSet := b.RouteSet()
				entries := b.Entries()
				if len(routeSet) != len(entries) {
					observed <- -1
					continue
				}
				observed <- len(routeSet)
				runtime.Gosched()
			}
		}()
	}

	close(start)
	building.Wait()
	reading.Wait()
	close(failures)
	close(observed)
	for err := range failures {
		t.Fatalf("concurrent Build failed: %v", err)
	}
	for size := range observed {
		if size != 0 && size != 2 {
			t.Fatalf("a concurrent reader saw %d entries, want 0 before the first build or 2 after", size)
		}
	}
	stats := b.Stats()
	if stats.Entries != 2 || stats.Loose != 2 || stats.Strict != 0 || stats.Frozen != 0 {
		t.Fatalf("Stats after concurrent builds = %+v, want one loose two-entry route set", stats)
	}
	if stats.Builds != builders {
		t.Fatalf("Builds after %d concurrent builds = %d, want every successful build counted", builders, stats.Builds)
	}
	if got := hostsOf(b.RouteSet()); !sameStrings(got, []string{"edge1.example.net", "edge2.example.net"}) {
		t.Fatalf("route set after concurrent builds = %v, want the answering-party order", got)
	}
}
