package task

import (
	"errors"
	"testing"

	impl "gsb/batch57-go-safety-net-01"
)

func newTable(t *testing.T, maxAlias, maxTopics int) *impl.MqttAliasTable {
	t.Helper()
	tbl := impl.NewMqttAliasTable(maxAlias, maxTopics)
	if tbl == nil {
		t.Fatal("NewMqttAliasTable returned nil")
	}
	return tbl
}

func TestBindInboundStoresAlias(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindInbound("sensors/room", 5, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	topic, ok := tbl.LookupAlias(impl.DirectionInbound, 5)
	if !ok || topic != "sensors/room" {
		t.Fatalf("LookupAlias(inbound, 5) = (%q, %v), want sensors/room", topic, ok)
	}
	alias, ok := tbl.LookupTopic(impl.DirectionInbound, "sensors/room")
	if !ok || alias != 5 {
		t.Fatalf("LookupTopic(inbound, sensors/room) = (%d, %v), want 5", alias, ok)
	}
	got, err := tbl.ResolveInbound(5, "", false, 1)
	if err != nil {
		t.Fatalf("ResolveInbound of a bound alias failed: %v", err)
	}
	if got != "sensors/room" {
		t.Fatalf("ResolveInbound(5) = %q, want sensors/room", got)
	}
	stats := tbl.Stats()
	if stats.Inbound != 1 || stats.Outbound != 0 || stats.Binds != 1 || stats.Rebinds != 0 || stats.Clears != 0 {
		t.Fatalf("Stats = %+v, want one inbound binding and one bind", stats)
	}
}

func TestBindOutboundStoresAlias(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindOutbound("commands/pump", 7, 1); err != nil {
		t.Fatalf("BindOutbound failed: %v", err)
	}
	topic, ok := tbl.LookupAlias(impl.DirectionOutbound, 7)
	if !ok || topic != "commands/pump" {
		t.Fatalf("LookupAlias(outbound, 7) = (%q, %v), want commands/pump", topic, ok)
	}
	alias, err := tbl.ResolveOutbound("commands/pump", 1)
	if err != nil {
		t.Fatalf("ResolveOutbound failed: %v", err)
	}
	if alias != 7 {
		t.Fatalf("ResolveOutbound(commands/pump) = %d, want 7", alias)
	}
	if _, err := tbl.ResolveOutbound("commands/missing", 1); !errors.Is(err, impl.ErrAliasUnbound) {
		t.Fatalf("ResolveOutbound of an unknown topic error = %v, want ErrAliasUnbound", err)
	}
	stats := tbl.Stats()
	if stats.Inbound != 0 || stats.Outbound != 1 || stats.Binds != 1 {
		t.Fatalf("Stats = %+v, want one outbound binding", stats)
	}
}

func TestDirectionsAreIndependent(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindInbound("stream/in", 4, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	if err := tbl.BindOutbound("stream/out", 4, 1); err != nil {
		t.Fatalf("BindOutbound failed: %v", err)
	}
	if topic, ok := tbl.LookupAlias(impl.DirectionInbound, 4); !ok || topic != "stream/in" {
		t.Fatalf("inbound alias 4 = (%q, %v), want stream/in", topic, ok)
	}
	if topic, ok := tbl.LookupAlias(impl.DirectionOutbound, 4); !ok || topic != "stream/out" {
		t.Fatalf("outbound alias 4 = (%q, %v), want stream/out", topic, ok)
	}
	if _, ok := tbl.LookupTopic(impl.DirectionInbound, "stream/out"); ok {
		t.Fatal("outbound topic leaked into the inbound table")
	}
	if _, ok := tbl.LookupTopic(impl.DirectionOutbound, "stream/in"); ok {
		t.Fatal("inbound topic leaked into the outbound table")
	}
	before := tbl.Stats()
	for i := 0; i < 5; i++ {
		tbl.LookupAlias(impl.DirectionInbound, 4)
		tbl.LookupTopic(impl.DirectionOutbound, "stream/out")
		tbl.LookupAlias(impl.Direction(99), 4)
	}
	after := tbl.Stats()
	if after != before {
		t.Fatalf("Stats changed by lookups: before %+v, after %+v", before, after)
	}
}

func TestInvalidAliasAndTopicRejected(t *testing.T) {
	tbl := newTable(t, 8, 8)
	if err := tbl.BindInbound("topics/a", 0, 1); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("zero alias error = %v, want ErrAliasZero", err)
	}
	if err := tbl.BindInbound("topics/a", 9, 1); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("alias above the maximum error = %v, want ErrAliasOutOfRange", err)
	}
	if err := tbl.BindOutbound("topics/a", -1, 1); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("negative alias error = %v, want ErrAliasOutOfRange", err)
	}
	if err := tbl.BindInbound("", 3, 1); !errors.Is(err, impl.ErrTopicEmpty) {
		t.Fatalf("empty topic error = %v, want ErrTopicEmpty", err)
	}
	if _, err := tbl.ResolveInbound(0, "", false, 1); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("resolve with alias zero error = %v, want ErrAliasZero", err)
	}
	stats := tbl.Stats()
	if stats.Inbound != 0 || stats.Outbound != 0 || stats.Binds != 0 {
		t.Fatalf("Stats = %+v, want no bindings after rejected calls", stats)
	}
}

func TestNonPositiveLimitRejectsBinding(t *testing.T) {
	tbl := newTable(t, 5, 0)
	if err := tbl.BindInbound("topics/a", 1, 1); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("binding with a non-positive topic limit error = %v, want ErrAliasLimit", err)
	}
	if err := tbl.BindOutbound("topics/b", 2, 1); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("outbound binding with a non-positive topic limit error = %v, want ErrAliasLimit", err)
	}
	if stats := tbl.Stats(); stats.Inbound != 0 || stats.Outbound != 0 {
		t.Fatalf("Stats = %+v, want empty tables", stats)
	}
}

func TestEpochMismatchRejected(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindInbound("topics/a", 3, 2); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("binding on a future epoch error = %v, want ErrEpochMismatch", err)
	}
	if err := tbl.BindOutbound("topics/a", 3, 0); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("binding on an old epoch error = %v, want ErrEpochMismatch", err)
	}
	if _, err := tbl.ResolveInbound(3, "", false, 2); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("resolving on a future epoch error = %v, want ErrEpochMismatch", err)
	}
	if _, err := tbl.ResolveOutbound("topics/a", 2); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("outbound resolving on a future epoch error = %v, want ErrEpochMismatch", err)
	}
	if err := tbl.BindInbound("topics/a", 3, 1); err != nil {
		t.Fatalf("binding on the current epoch failed: %v", err)
	}
	if _, err := tbl.ResolveInbound(3, "", false, 0); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("resolving a bound alias on an old epoch error = %v, want ErrEpochMismatch", err)
	}
}

func TestRebindAliasMovesTopicAtomically(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindOutbound("devices/a", 7, 1); err != nil {
		t.Fatalf("first BindOutbound failed: %v", err)
	}
	if err := tbl.BindOutbound("devices/b", 7, 1); err != nil {
		t.Fatalf("rebinding BindOutbound failed: %v", err)
	}
	if topic, ok := tbl.LookupAlias(impl.DirectionOutbound, 7); !ok || topic != "devices/b" {
		t.Fatalf("outbound alias 7 = (%q, %v), want devices/b", topic, ok)
	}
	if _, ok := tbl.LookupTopic(impl.DirectionOutbound, "devices/a"); ok {
		t.Fatal("old topic still has a reverse entry after the alias moved")
	}
	if alias, ok := tbl.LookupTopic(impl.DirectionOutbound, "devices/b"); !ok || alias != 7 {
		t.Fatalf("new topic reverse entry = (%d, %v), want 7", alias, ok)
	}
	stats := tbl.Stats()
	if stats.Outbound != 1 || stats.Binds != 2 || stats.Rebinds != 1 {
		t.Fatalf("Stats = %+v, want one binding, two binds and one rebind", stats)
	}

	got, err := tbl.ResolveInbound(9, "sensors/new", true, 1)
	if err != nil {
		t.Fatalf("ResolveInbound with a topic failed: %v", err)
	}
	if got != "sensors/new" {
		t.Fatalf("ResolveInbound with a topic = %q, want sensors/new", got)
	}
	if alias, ok := tbl.LookupTopic(impl.DirectionInbound, "sensors/new"); !ok || alias != 9 {
		t.Fatalf("inbound topic after resolve = (%d, %v), want 9", alias, ok)
	}
	if stats := tbl.Stats(); stats.Inbound != 1 || stats.Binds != 3 {
		t.Fatalf("Stats after inbound resolve = %+v, want one inbound binding and three binds", stats)
	}
}

func TestRebindTopicReleasesOldAlias(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindOutbound("devices/a", 7, 1); err != nil {
		t.Fatalf("first BindOutbound failed: %v", err)
	}
	if err := tbl.BindOutbound("devices/a", 9, 1); err != nil {
		t.Fatalf("second BindOutbound failed: %v", err)
	}
	if alias, ok := tbl.LookupTopic(impl.DirectionOutbound, "devices/a"); !ok || alias != 9 {
		t.Fatalf("topic alias = (%d, %v), want 9", alias, ok)
	}
	if _, ok := tbl.LookupAlias(impl.DirectionOutbound, 7); ok {
		t.Fatal("old alias is still bound after the topic moved to a new alias")
	}
	stats := tbl.Stats()
	if stats.Outbound != 1 || stats.Binds != 2 || stats.Rebinds != 1 {
		t.Fatalf("Stats = %+v, want one binding, two binds and one rebind", stats)
	}
}

func TestAliasLimitRejectsWithoutEviction(t *testing.T) {
	tbl := newTable(t, 32, 1)
	if err := tbl.BindInbound("topics/a", 1, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	if err := tbl.BindInbound("topics/b", 2, 1); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("binding into a full table error = %v, want ErrAliasLimit", err)
	}
	if topic, ok := tbl.LookupAlias(impl.DirectionInbound, 1); !ok || topic != "topics/a" {
		t.Fatalf("existing binding = (%q, %v), want topics/a without eviction", topic, ok)
	}
	if _, ok := tbl.LookupAlias(impl.DirectionInbound, 2); ok {
		t.Fatal("rejected alias was inserted into the table")
	}
	if err := tbl.BindInbound("topics/a", 2, 1); err != nil {
		t.Fatalf("rebinding the existing topic at the limit failed: %v", err)
	}
	if _, ok := tbl.LookupAlias(impl.DirectionInbound, 1); ok {
		t.Fatal("old alias survived a rebind at the table limit")
	}
	if alias, ok := tbl.LookupTopic(impl.DirectionInbound, "topics/a"); !ok || alias != 2 {
		t.Fatalf("topic after rebind = (%d, %v), want 2", alias, ok)
	}
}

func TestResetClearsBothTables(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindInbound("in/a", 1, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	if err := tbl.BindInbound("in/b", 2, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	if err := tbl.BindOutbound("out/a", 3, 1); err != nil {
		t.Fatalf("BindOutbound failed: %v", err)
	}
	if removed := tbl.ResetConnection(2); removed != 3 {
		t.Fatalf("ResetConnection released %d bindings, want 3", removed)
	}
	for _, alias := range []int{1, 2} {
		if _, ok := tbl.LookupAlias(impl.DirectionInbound, alias); ok {
			t.Fatalf("inbound alias %d survived the reset", alias)
		}
	}
	if _, ok := tbl.LookupAlias(impl.DirectionOutbound, 3); ok {
		t.Fatal("outbound alias survived the reset")
	}
	if _, err := tbl.ResolveInbound(1, "", false, 1); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("resolving with the old generation after reset error = %v, want ErrEpochMismatch", err)
	}
	if err := tbl.BindInbound("in/c", 4, 2); err != nil {
		t.Fatalf("binding on the new generation failed: %v", err)
	}
	if alias, ok := tbl.LookupTopic(impl.DirectionInbound, "in/c"); !ok || alias != 4 {
		t.Fatalf("new generation binding = (%d, %v), want 4", alias, ok)
	}
	stats := tbl.Stats()
	if stats.Clears != 1 || stats.Inbound != 1 || stats.Outbound != 0 || stats.Binds != 4 {
		t.Fatalf("Stats = %+v, want one clear, one inbound binding and four binds", stats)
	}
}

func TestUnboundAliasRejectedAndClearsTables(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindInbound("in/a", 1, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	if err := tbl.BindOutbound("out/a", 2, 1); err != nil {
		t.Fatalf("BindOutbound failed: %v", err)
	}
	if _, err := tbl.ResolveInbound(3, "", false, 1); !errors.Is(err, impl.ErrAliasUnbound) {
		t.Fatalf("publication with an unbound alias error = %v, want ErrAliasUnbound", err)
	}
	if _, ok := tbl.LookupAlias(impl.DirectionInbound, 1); ok {
		t.Fatal("inbound table was not cleared after the unbound alias")
	}
	if _, ok := tbl.LookupAlias(impl.DirectionOutbound, 2); ok {
		t.Fatal("outbound table was not cleared after the unbound alias")
	}
	stats := tbl.Stats()
	if stats.Clears != 1 || stats.Inbound != 0 || stats.Outbound != 0 || stats.Binds != 2 {
		t.Fatalf("Stats = %+v, want one clear and two bindings counted", stats)
	}
	if err := tbl.BindInbound("in/b", 4, 1); err != nil {
		t.Fatalf("binding after the clear failed: %v", err)
	}
}

func TestExpireIdleReleasesOnlyAliases(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindInbound("in/a", 1, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	if err := tbl.BindOutbound("out/a", 2, 1); err != nil {
		t.Fatalf("BindOutbound failed: %v", err)
	}
	if removed := tbl.ExpireIdle(1000); removed != 2 {
		t.Fatalf("ExpireIdle released %d bindings, want 2", removed)
	}
	if _, ok := tbl.LookupAlias(impl.DirectionInbound, 1); ok {
		t.Fatal("idle inbound alias was not released")
	}
	if _, ok := tbl.LookupAlias(impl.DirectionOutbound, 2); ok {
		t.Fatal("idle outbound alias was not released")
	}
	if again := tbl.ExpireIdle(1000); again != 0 {
		t.Fatalf("ExpireIdle on the same tick released %d bindings, want 0", again)
	}
	if stats := tbl.Stats(); stats.Clears != 0 {
		t.Fatalf("Stats.Clears = %d, want 0 because expiry is not a connection clear", stats.Clears)
	}
	if err := tbl.BindInbound("in/b", 3, 1); err != nil {
		t.Fatalf("binding after expiry failed, epoch should be unchanged: %v", err)
	}
	if alias, ok := tbl.LookupTopic(impl.DirectionInbound, "in/b"); !ok || alias != 3 {
		t.Fatalf("binding after expiry = (%d, %v), want 3", alias, ok)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindInbound("in/a", 1, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	if err := tbl.BindInbound("in/b", 2, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	if err := tbl.BindOutbound("out/a", 3, 1); err != nil {
		t.Fatalf("BindOutbound failed: %v", err)
	}
	if err := tbl.BindOutbound("out/a", 4, 1); err != nil {
		t.Fatalf("BindOutbound rebind failed: %v", err)
	}
	data, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	restored := newTable(t, 32, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if topic, ok := restored.LookupAlias(impl.DirectionInbound, 1); !ok || topic != "in/a" {
		t.Fatalf("restored inbound alias 1 = (%q, %v), want in/a", topic, ok)
	}
	if topic, ok := restored.LookupAlias(impl.DirectionInbound, 2); !ok || topic != "in/b" {
		t.Fatalf("restored inbound alias 2 = (%q, %v), want in/b", topic, ok)
	}
	if alias, ok := restored.LookupTopic(impl.DirectionOutbound, "out/a"); !ok || alias != 4 {
		t.Fatalf("restored outbound topic = (%d, %v), want 4", alias, ok)
	}
	if _, ok := restored.LookupAlias(impl.DirectionOutbound, 3); ok {
		t.Fatal("restored table contains the pre-rebind alias")
	}
	if got, want := restored.Stats(), tbl.Stats(); got != want {
		t.Fatalf("restored Stats = %+v, want %+v", got, want)
	}
	if got, err := restored.ResolveInbound(2, "", false, 1); err != nil || got != "in/b" {
		t.Fatalf("restored ResolveInbound(2) = (%q, %v), want in/b", got, err)
	}
}

func TestInvalidSnapshotLeavesState(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindInbound("in/a", 1, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	before := tbl.Stats()
	if err := tbl.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := tbl.Restore([]byte(`{"version":99}`)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an unknown snapshot version error = %v, want ErrInvalidSnapshot", err)
	}
	if after := tbl.Stats(); after != before {
		t.Fatalf("Stats changed by rejected restores: before %+v, after %+v", before, after)
	}
	if topic, ok := tbl.LookupAlias(impl.DirectionInbound, 1); !ok || topic != "in/a" {
		t.Fatalf("existing binding = (%q, %v), want in/a after rejected restores", topic, ok)
	}
}

func TestSnapshotEpochMismatchRejected(t *testing.T) {
	tbl := newTable(t, 32, 8)
	if err := tbl.BindInbound("in/a", 1, 1); err != nil {
		t.Fatalf("BindInbound failed: %v", err)
	}
	data, err := tbl.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if removed := tbl.ResetConnection(2); removed != 1 {
		t.Fatalf("ResetConnection released %d bindings, want 1", removed)
	}
	if err := tbl.BindInbound("in/b", 2, 2); err != nil {
		t.Fatalf("BindInbound on generation 2 failed: %v", err)
	}
	if err := tbl.Restore(data); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Restore of a snapshot from an older generation error = %v, want ErrEpochMismatch", err)
	}
	if _, ok := tbl.LookupTopic(impl.DirectionInbound, "in/a"); ok {
		t.Fatal("old generation binding was restored")
	}
	if alias, ok := tbl.LookupTopic(impl.DirectionInbound, "in/b"); !ok || alias != 2 {
		t.Fatalf("current binding after rejected restore = (%d, %v), want 2", alias, ok)
	}
}
