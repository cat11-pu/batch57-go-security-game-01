package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-sys-10"
)

func newOrder(t *testing.T) *impl.SealedScopeOrder {
	t.Helper()
	o := impl.NewSealedScopeOrder()
	if o == nil {
		t.Fatal("NewSealedScopeOrder returned nil")
	}
	return o
}

func scopeLayer(name, kind string, scope int, digest string) impl.ScopeLayer {
	return impl.ScopeLayer{Name: name, Kind: kind, Scope: scope, Digest: digest}
}

func mustAppend(t *testing.T, o *impl.SealedScopeOrder, pid int, layer impl.ScopeLayer) {
	t.Helper()
	if err := o.AppendLayer(pid, layer); err != nil {
		t.Fatalf("AppendLayer(%d, %+v) failed: %v", pid, layer, err)
	}
}

func mustSeal(t *testing.T, o *impl.SealedScopeOrder, pid int) {
	t.Helper()
	if err := o.Seal(pid); err != nil {
		t.Fatalf("Seal(%d) failed: %v", pid, err)
	}
}

func mustDomain(t *testing.T, o *impl.SealedScopeOrder, pid int) impl.DomainView {
	t.Helper()
	view, err := o.DomainOf(pid)
	if err != nil {
		t.Fatalf("DomainOf(%d) failed: %v", pid, err)
	}
	return view
}

func mustRebuild(t *testing.T, o *impl.SealedScopeOrder, pid int, layers []impl.ScopeLayer) impl.DomainView {
	t.Helper()
	view, err := o.Rebuild(pid, layers)
	if err != nil {
		t.Fatalf("Rebuild(%d, %+v) failed: %v", pid, layers, err)
	}
	return view
}

func mustAllowSignal(t *testing.T, o *impl.SealedScopeOrder, from, to, sig int) impl.Verdict {
	t.Helper()
	verdict, err := o.SendSignal(from, to, sig)
	if err != nil {
		t.Fatalf("SendSignal(%d, %d, %d) failed: %v", from, to, sig, err)
	}
	if !verdict.Allowed {
		t.Fatalf("SendSignal(%d, %d, %d) reported Allowed=false", from, to, sig)
	}
	return verdict
}

func mustDenySignal(t *testing.T, o *impl.SealedScopeOrder, from, to, sig int) impl.Verdict {
	t.Helper()
	verdict, err := o.SendSignal(from, to, sig)
	if !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("SendSignal(%d, %d, %d) error = %v, want ErrScopeDenied", from, to, sig, err)
	}
	if verdict.Allowed {
		t.Fatalf("SendSignal(%d, %d, %d) denied but reported Allowed=true", from, to, sig)
	}
	if verdict.Reason == "" {
		t.Fatalf("SendSignal(%d, %d, %d) denied without a reason", from, to, sig)
	}
	return verdict
}

func TestAppendRegistersProcessAndKeepsOrder(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, impl.MaxSignal, "d-base"))
	mustAppend(t, o, 10, scopeLayer("net", impl.KindGuard, 9, "d-net"))

	if got, want := o.LayerOrder(10), []string{"base", "net"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("LayerOrder(10) = %v, want %v", got, want)
	}
	view := mustDomain(t, o, 10)
	if view.PID != 10 || view.Sealed || len(view.Layers) != 2 {
		t.Fatalf("DomainOf(10) = %+v, want two unsealed layers", view)
	}
	if view.Digest == "" {
		t.Fatal("DomainOf(10) returned an empty fingerprint")
	}
	if o.LayerOrder(99) != nil {
		t.Fatalf("LayerOrder(99) = %v, want nil for an unknown process", o.LayerOrder(99))
	}
	if stats := o.Stats(); stats.Processes != 1 || stats.Sealed != 0 || stats.Layers != 2 {
		t.Fatalf("Stats = %+v, want one unsealed process with two layers", stats)
	}

	order := o.LayerOrder(10)
	order[0] = "tampered"
	if o.LayerOrder(10)[0] != "base" {
		t.Fatal("mutating the returned layer order changed the stored order")
	}
	view.Layers[0].Name = "tampered"
	if mustDomain(t, o, 10).Layers[0].Name != "base" {
		t.Fatal("mutating the returned domain view changed the stored layers")
	}
}

func TestAppendRejectsInvalidProcessAndLayer(t *testing.T) {
	o := newOrder(t)
	if err := o.AppendLayer(0, scopeLayer("base", impl.KindGuard, 9, "d-base")); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("AppendLayer(0) error = %v, want ErrProcessNotFound", err)
	}
	if err := o.AppendLayer(-7, scopeLayer("base", impl.KindGuard, 9, "d-base")); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("AppendLayer(-7) error = %v, want ErrProcessNotFound", err)
	}
	if err := o.AppendLayer(31, scopeLayer(" ", impl.KindGuard, 9, "d-base")); err == nil {
		t.Fatal("AppendLayer with a blank layer name succeeded, want rejection")
	}
	if err := o.AppendLayer(31, scopeLayer("base", impl.KindGuard, -1, "d-base")); err == nil {
		t.Fatal("AppendLayer with a negative scope succeeded, want rejection")
	}
	if err := o.AppendLayer(31, scopeLayer("base", impl.KindGuard, impl.MaxSignal+1, "d-base")); err == nil {
		t.Fatal("AppendLayer past the signal ceiling succeeded, want rejection")
	}
	if _, err := o.DomainOf(31); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("DomainOf(31) after rejected appends error = %v, want ErrProcessNotFound", err)
	}
	mustAppend(t, o, 32, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	if stats := o.Stats(); stats.Processes != 1 {
		t.Fatalf("Stats().Processes = %d, want 1", stats.Processes)
	}
}

func TestAppendDuplicateNameRules(t *testing.T) {
	o := newOrder(t)
	layer := scopeLayer("net", impl.KindGuard, 9, "d-net")
	mustAppend(t, o, 10, layer)
	mustAppend(t, o, 10, layer)
	if got := o.LayerOrder(10); !reflect.DeepEqual(got, []string{"net"}) {
		t.Fatalf("LayerOrder after a repeated append = %v, want [net]", got)
	}
	if stats := o.Stats(); stats.Layers != 1 {
		t.Fatalf("Stats().Layers = %d, want 1 after a repeated append", stats.Layers)
	}
	before := mustDomain(t, o, 10)
	if err := o.AppendLayer(10, scopeLayer("net", impl.KindGuard, 9, "d-other")); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("AppendLayer with a conflicting digest error = %v, want ErrLayerOrder", err)
	}
	after := mustDomain(t, o, 10)
	if after.Digest != before.Digest || len(after.Layers) != 1 {
		t.Fatalf("a rejected append changed the domain: %+v -> %+v", before, after)
	}
	mustAppend(t, o, 10, scopeLayer("mask", impl.KindGuard, 5, "d-mask"))
	if got := o.LayerOrder(10); !reflect.DeepEqual(got, []string{"net", "mask"}) {
		t.Fatalf("LayerOrder after appending a new name = %v, want [net mask]", got)
	}
}

func TestSealFreezesDomainDigest(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, impl.MaxSignal, "d-base"))
	mustAppend(t, o, 10, scopeLayer("net", impl.KindGuard, 9, "d-net"))
	before := mustDomain(t, o, 10)
	if before.Sealed {
		t.Fatal("process 10 is sealed before Seal")
	}
	mustSeal(t, o, 10)
	after := mustDomain(t, o, 10)
	if !after.Sealed {
		t.Fatal("Seal did not mark the process as sealed")
	}
	if after.Digest != before.Digest {
		t.Fatalf("sealing changed the domain fingerprint: %q -> %q", before.Digest, after.Digest)
	}
	if len(after.Layers) != 2 || !reflect.DeepEqual(o.LayerOrder(10), []string{"base", "net"}) {
		t.Fatalf("sealing changed the layer order: %+v / %v", after.Layers, o.LayerOrder(10))
	}
	if err := o.Seal(10); err != nil {
		t.Fatalf("repeated Seal failed: %v", err)
	}
	if again := mustDomain(t, o, 10); again.Digest != after.Digest {
		t.Fatalf("repeated Seal changed the fingerprint: %q -> %q", after.Digest, again.Digest)
	}
	if err := o.Seal(0); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Seal(0) error = %v, want ErrProcessNotFound", err)
	}
	if err := o.Seal(77); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Seal(77) error = %v, want ErrProcessNotFound", err)
	}
	if stats := o.Stats(); stats.Sealed != 1 || stats.Processes != 1 {
		t.Fatalf("Stats = %+v, want one sealed process", stats)
	}
}

func TestAppendAfterSealRejected(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, impl.MaxSignal, "d-base"))
	mustSeal(t, o, 10)
	before := mustDomain(t, o, 10)
	orderBefore := o.LayerOrder(10)

	if err := o.AppendLayer(10, scopeLayer("net", impl.KindGuard, 9, "d-net")); !errors.Is(err, impl.ErrAlreadySealed) {
		t.Fatalf("AppendLayer after Seal error = %v, want ErrAlreadySealed", err)
	}
	after := mustDomain(t, o, 10)
	if after.Digest != before.Digest || len(after.Layers) != 1 {
		t.Fatalf("a rejected append changed the sealed domain: %+v -> %+v", before, after)
	}
	if !reflect.DeepEqual(o.LayerOrder(10), orderBefore) {
		t.Fatalf("a rejected append changed the layer order: %v -> %v", orderBefore, o.LayerOrder(10))
	}
	if stats := o.Stats(); stats.Layers != 1 || stats.Sealed != 1 {
		t.Fatalf("Stats = %+v, want one sealed layer", stats)
	}
	events := o.AuditEvents()
	if len(events) != 1 {
		t.Fatalf("AuditEvents = %d, want 1 after one rejected append", len(events))
	}
	if events[0].Process != 10 || events[0].Reason == "" || events[0].Digest != before.Digest {
		t.Fatalf("audit event = %+v, want the rejected append on process 10 with digest %q", events[0], before.Digest)
	}
}

func TestRebuildRequiresSealAndRegistration(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, impl.MaxSignal, "d-base"))
	if _, err := o.Rebuild(10, []impl.ScopeLayer{scopeLayer("base", impl.KindGuard, impl.MaxSignal, "d-base")}); !errors.Is(err, impl.ErrSealRequired) {
		t.Fatalf("Rebuild on an unsealed process error = %v, want ErrSealRequired", err)
	}
	if _, err := o.Rebuild(0, nil); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Rebuild(0) error = %v, want ErrProcessNotFound", err)
	}
	if _, err := o.Rebuild(88, []impl.ScopeLayer{scopeLayer("base", impl.KindGuard, 9, "d-base")}); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("Rebuild on an unknown process error = %v, want ErrProcessNotFound", err)
	}
	mustSeal(t, o, 10)
	view := mustRebuild(t, o, 10, []impl.ScopeLayer{scopeLayer("base", impl.KindGuard, impl.MaxSignal, "d-base")})
	if !view.Sealed || len(view.Layers) != 1 || view.Digest == "" {
		t.Fatalf("Rebuild view = %+v, want one sealed layer with a fingerprint", view)
	}
}

func TestRebuildFromSealedLayersKeepsDigest(t *testing.T) {
	o := newOrder(t)
	layers := []impl.ScopeLayer{
		scopeLayer("base", impl.KindGuard, impl.MaxSignal, "d-base"),
		scopeLayer("net", impl.KindGuard, 9, "d-net"),
	}
	for _, l := range layers {
		mustAppend(t, o, 10, l)
	}
	mustSeal(t, o, 10)
	sealed := mustDomain(t, o, 10)

	view := mustRebuild(t, o, 10, layers)
	if !view.Sealed || len(view.Layers) != 2 {
		t.Fatalf("rebuilt view = %+v, want two sealed layers", view)
	}
	if view.Digest != sealed.Digest {
		t.Fatalf("rebuilt fingerprint = %q, want the sealed fingerprint %q", view.Digest, sealed.Digest)
	}
	again := mustRebuild(t, o, 10, layers)
	if again.Digest != sealed.Digest {
		t.Fatalf("repeated rebuild fingerprint = %q, want %q", again.Digest, sealed.Digest)
	}
	if !reflect.DeepEqual(o.LayerOrder(10), []string{"base", "net"}) {
		t.Fatalf("LayerOrder after rebuild = %v, want [base net]", o.LayerOrder(10))
	}
}

func TestRebuildRejectsMissingReorderedAndWider(t *testing.T) {
	o := newOrder(t)
	base := scopeLayer("base", impl.KindGuard, impl.MaxSignal, "d-base")
	net := scopeLayer("net", impl.KindGuard, 9, "d-net")
	mustAppend(t, o, 10, base)
	mustAppend(t, o, 10, net)
	mustSeal(t, o, 10)
	sealed := mustDomain(t, o, 10)

	if _, err := o.Rebuild(10, []impl.ScopeLayer{base}); !errors.Is(err, impl.ErrSealRequired) {
		t.Fatalf("Rebuild without the sealed tail error = %v, want ErrSealRequired", err)
	}
	if _, err := o.Rebuild(10, []impl.ScopeLayer{net, base}); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("Rebuild with a reordered stack error = %v, want ErrLayerOrder", err)
	}
	if _, err := o.Rebuild(10, []impl.ScopeLayer{base, scopeLayer("net", impl.KindGuard, 9, "d-other")}); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("Rebuild with a changed digest error = %v, want ErrScopeDenied", err)
	}
	if _, err := o.Rebuild(10, []impl.ScopeLayer{base, scopeLayer("net", impl.KindGuard, 15, "d-net")}); !errors.Is(err, impl.ErrWidenNotAllowed) {
		t.Fatalf("Rebuild with a wider scope error = %v, want ErrWidenNotAllowed", err)
	}
	after := mustDomain(t, o, 10)
	if after.Digest != sealed.Digest || len(after.Layers) != 2 {
		t.Fatalf("rejected rebuilds changed the sealed domain: %+v -> %+v", sealed, after)
	}
}

func TestSendSignalAcrossDomains(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustSeal(t, o, 10)
	mustAppend(t, o, 11, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustAppend(t, o, 11, scopeLayer("mask", impl.KindGuard, 5, "d-mask"))
	mustSeal(t, o, 11)
	mustAppend(t, o, 12, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustAppend(t, o, 12, scopeLayer("other", impl.KindGuard, 5, "d-other"))
	mustSeal(t, o, 12)

	allowed := mustAllowSignal(t, o, 11, 10, 5)
	if allowed.Reason != "" {
		t.Fatalf("allowed verdict reason = %q, want an empty reason", allowed.Reason)
	}
	wider := mustDenySignal(t, o, 10, 11, 5)
	outside := mustDenySignal(t, o, 11, 10, 9)
	if wider.Reason == outside.Reason {
		t.Fatalf("wider-scope and out-of-scope denials share reason %q", wider.Reason)
	}
	mustDenySignal(t, o, 11, 12, 5)

	if stats := o.Stats(); stats.Processes != 3 || stats.Sealed != 3 || stats.Denials != 3 {
		t.Fatalf("Stats = %+v, want three sealed processes and three denials", stats)
	}
	if _, err := o.SendSignal(999, 10, 5); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("SendSignal from an unknown process error = %v, want ErrProcessNotFound", err)
	}
	if _, err := o.SendSignal(10, 999, 5); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("SendSignal to an unknown process error = %v, want ErrProcessNotFound", err)
	}
	if stats := o.Stats(); stats.Denials != 3 {
		t.Fatalf("unknown-process sends changed Denials to %d, want 3", stats.Denials)
	}
	mustAllowSignal(t, o, 11, 10, 5)
}

func TestCheckPairDistinctReasons(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustSeal(t, o, 10)
	mustAppend(t, o, 11, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustAppend(t, o, 11, scopeLayer("mask", impl.KindGuard, 5, "d-mask"))
	mustSeal(t, o, 11)
	mustAppend(t, o, 12, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustAppend(t, o, 12, scopeLayer("other", impl.KindGuard, 5, "d-other"))
	mustSeal(t, o, 12)

	allowed, reason := o.CheckPair(11, 10)
	if !allowed || reason != "" {
		t.Fatalf("CheckPair(11, 10) = %v/%q, want an allowed pair with an empty reason", allowed, reason)
	}
	_, wider := o.CheckPair(10, 11)
	_, order := o.CheckPair(11, 12)
	_, missing := o.CheckPair(999, 10)
	if wider == "" || order == "" || missing == "" {
		t.Fatalf("CheckPair returned an empty denial reason: wider=%q order=%q missing=%q", wider, order, missing)
	}
	if wider == order || wider == missing || order == missing {
		t.Fatalf("CheckPair denial reasons are not distinguishable: %q / %q / %q", wider, order, missing)
	}
	before := o.Stats()
	eventsBefore := len(o.AuditEvents())
	o.CheckPair(10, 11)
	o.CheckPair(999, 10)
	if after := o.Stats(); after != before {
		t.Fatalf("CheckPair changed the counters: %+v -> %+v", before, after)
	}
	if len(o.AuditEvents()) != eventsBefore {
		t.Fatalf("CheckPair added audit events: %d -> %d", eventsBefore, len(o.AuditEvents()))
	}
}

func TestAuditEventsAppendOnlyInOrder(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustSeal(t, o, 10)
	mustAppend(t, o, 11, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustAppend(t, o, 11, scopeLayer("mask", impl.KindGuard, 5, "d-mask"))
	mustSeal(t, o, 11)
	ten := mustDomain(t, o, 10)
	eleven := mustDomain(t, o, 11)

	mustDenySignal(t, o, 10, 11, 5)
	mustDenySignal(t, o, 11, 10, 9)
	events := o.AuditEvents()
	if len(events) != 2 {
		t.Fatalf("AuditEvents = %d, want 2", len(events))
	}
	if events[0].Process != 10 || events[0].Digest != ten.Digest || events[0].Reason == "" {
		t.Fatalf("first audit event = %+v, want the denial from process 10 with digest %q", events[0], ten.Digest)
	}
	if events[1].Process != 11 || events[1].Digest != eleven.Digest || events[1].Reason == "" {
		t.Fatalf("second audit event = %+v, want the denial from process 11 with digest %q", events[1], eleven.Digest)
	}
	if events[0].Reason == events[1].Reason {
		t.Fatalf("two different denials share reason %q", events[0].Reason)
	}
	mustAllowSignal(t, o, 11, 10, 5)
	if got := len(o.AuditEvents()); got != 2 {
		t.Fatalf("an allowed signal wrote %d audit events, want 2", got)
	}
	events[0].Process = 999
	if o.AuditEvents()[0].Process != 10 {
		t.Fatal("mutating the returned audit events changed the stored log")
	}
	if stats := o.Stats(); stats.Denials != 2 {
		t.Fatalf("Stats().Denials = %d, want 2", stats.Denials)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustSeal(t, o, 10)
	mustAppend(t, o, 11, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustAppend(t, o, 11, scopeLayer("mask", impl.KindGuard, 5, "d-mask"))
	mustSeal(t, o, 11)
	ten := mustDomain(t, o, 10)
	eleven := mustDomain(t, o, 11)

	snap, err := o.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if snap.Version != impl.SnapshotVersion {
		t.Fatalf("snapshot version = %d, want %d", snap.Version, impl.SnapshotVersion)
	}
	if len(snap.Processes) != 2 {
		t.Fatalf("snapshot carries %d processes, want 2", len(snap.Processes))
	}
	var entry *impl.ProcessSnapshot
	for i := range snap.Processes {
		if snap.Processes[i].PID == 10 {
			entry = &snap.Processes[i]
		}
	}
	if entry == nil {
		t.Fatal("snapshot has no entry for process 10")
	}
	if !entry.Sealed || !reflect.DeepEqual(entry.Order, []string{"base"}) || len(entry.SealedLayers) != 1 || len(entry.Layers) != 1 {
		t.Fatalf("snapshot entry = %+v, want one sealed base layer", *entry)
	}
	if entry.Digest != ten.Digest {
		t.Fatalf("snapshot digest = %q, want %q", entry.Digest, ten.Digest)
	}

	fresh := newOrder(t)
	if err := fresh.Restore(snap); err != nil {
		t.Fatalf("Restore into a fresh table failed: %v", err)
	}
	gotTen := mustDomain(t, fresh, 10)
	gotEleven := mustDomain(t, fresh, 11)
	if gotTen.Digest != ten.Digest || !gotTen.Sealed || len(gotTen.Layers) != 1 {
		t.Fatalf("restored domain 10 = %+v, want %+v", gotTen, ten)
	}
	if gotEleven.Digest != eleven.Digest || !gotEleven.Sealed || len(gotEleven.Layers) != 2 {
		t.Fatalf("restored domain 11 = %+v, want %+v", gotEleven, eleven)
	}
	mustAllowSignal(t, fresh, 11, 10, 5)
	mustDenySignal(t, fresh, 10, 11, 5)

	before := mustDomain(t, fresh, 10)
	if err := fresh.Restore(snap); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	after := mustDomain(t, fresh, 10)
	if after.Digest != before.Digest || len(after.Layers) != len(before.Layers) || after.Sealed != before.Sealed {
		t.Fatalf("repeated Restore changed the domain: %+v -> %+v", before, after)
	}
}

func TestRestoreRejectsBrokenAndReorderedSnapshots(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustAppend(t, o, 10, scopeLayer("net", impl.KindGuard, 9, "d-net"))
	mustSeal(t, o, 10)
	sealed := mustDomain(t, o, 10)
	snap, err := o.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	wrongVersion := snap
	wrongVersion.Version = impl.SnapshotVersion + 1
	if err := o.Restore(wrongVersion); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a wrong-version snapshot error = %v, want ErrInvalidSnapshot", err)
	}

	brokenOrder := snap
	brokenOrder.Processes = append([]impl.ProcessSnapshot(nil), snap.Processes...)
	for i := range brokenOrder.Processes {
		if brokenOrder.Processes[i].PID == 10 {
			brokenOrder.Processes[i].Order = []string{"net", "base"}
		}
	}
	if err := o.Restore(brokenOrder); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an internally inconsistent order error = %v, want ErrInvalidSnapshot", err)
	}

	missingSeal := snap
	missingSeal.Processes = append([]impl.ProcessSnapshot(nil), snap.Processes...)
	for i := range missingSeal.Processes {
		if missingSeal.Processes[i].PID == 10 {
			missingSeal.Processes[i].SealedLayers = missingSeal.Processes[i].SealedLayers[:1]
		}
	}
	if err := o.Restore(missingSeal); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a truncated sealed prefix error = %v, want ErrInvalidSnapshot", err)
	}
	if after := mustDomain(t, o, 10); after.Digest != sealed.Digest || len(after.Layers) != 2 {
		t.Fatalf("rejected restores changed the live domain: %+v -> %+v", sealed, after)
	}

	other := newOrder(t)
	mustAppend(t, other, 10, scopeLayer("net", impl.KindGuard, 9, "d-net"))
	mustAppend(t, other, 10, scopeLayer("base", impl.KindGuard, 9, "d-base"))
	mustSeal(t, other, 10)
	reordered, err := other.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot of the reordered table failed: %v", err)
	}
	if err := o.Restore(reordered); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("Restore of a snapshot with a different layer order error = %v, want ErrLayerOrder", err)
	}
	if after := mustDomain(t, o, 10); after.Digest != sealed.Digest {
		t.Fatalf("a rejected reordered Restore changed the fingerprint: %q -> %q", sealed.Digest, after.Digest)
	}
}

func TestRebuildAcceptsStricterExtraLayers(t *testing.T) {
	o := newOrder(t)
	base := scopeLayer("base", impl.KindGuard, impl.MaxSignal, "d-base")
	net := scopeLayer("net", impl.KindGuard, 9, "d-net")
	mustAppend(t, o, 10, base)
	mustAppend(t, o, 10, net)
	mustSeal(t, o, 10)

	stricter := []impl.ScopeLayer{base, net, scopeLayer("mask", impl.KindSignal, 5, "d-mask")}
	view := mustRebuild(t, o, 10, stricter)
	if !view.Sealed || len(view.Layers) != 3 {
		t.Fatalf("stricter rebuild view = %+v, want three sealed layers", view)
	}
	if got := o.LayerOrder(10); !reflect.DeepEqual(got, []string{"base", "net", "mask"}) {
		t.Fatalf("LayerOrder after a stricter rebuild = %v, want [base net mask]", got)
	}
	if _, err := o.Rebuild(10, []impl.ScopeLayer{base, net, scopeLayer("net", impl.KindGuard, 5, "d-net-2")}); !errors.Is(err, impl.ErrLayerOrder) {
		t.Fatalf("Rebuild with a repeated layer name error = %v, want ErrLayerOrder", err)
	}
}

func TestConcurrentReadersSeeWholeDomain(t *testing.T) {
	o := newOrder(t)
	mustAppend(t, o, 10, scopeLayer("base", impl.KindGuard, 32, "d-base"))
	mustAppend(t, o, 10, scopeLayer("net", impl.KindGuard, 18, "d-net"))
	before := mustDomain(t, o, 10)
	if before.Sealed {
		t.Fatal("process 10 is sealed before the concurrent phase")
	}

	type observation struct {
		found  bool
		digest string
		sealed bool
		layers int
	}
	const readers = 6
	const loops = 120
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				view, err := o.DomainOf(10)
				if err != nil {
					out <- observation{found: false}
					continue
				}
				out <- observation{found: true, digest: view.Digest, sealed: view.Sealed, layers: len(view.Layers)}
			}
		}()
	}
	close(start)
	mustSeal(t, o, 10)
	wg.Wait()
	close(out)

	after := mustDomain(t, o, 10)
	if !after.Sealed {
		t.Fatal("Seal did not take effect")
	}
	seen := 0
	for obs := range out {
		seen++
		if !obs.found {
			t.Fatal("concurrent DomainOf failed")
		}
		if obs.digest == before.Digest && obs.sealed == before.Sealed && obs.layers == len(before.Layers) {
			continue
		}
		if obs.digest == after.Digest && obs.sealed == after.Sealed && obs.layers == len(after.Layers) {
			continue
		}
		t.Fatalf("observed a mixed domain view: %+v", obs)
	}
	if seen != readers*loops {
		t.Fatalf("observed %d domain views, want %d", seen, readers*loops)
	}
}
