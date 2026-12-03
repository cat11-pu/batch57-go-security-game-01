package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-03"
)

func newResolver(t *testing.T, maxAlias int) *impl.MqttPublishAliasResolver {
	t.Helper()
	r := impl.NewMqttPublishAliasResolver(maxAlias)
	if r == nil {
		t.Fatal("NewMqttPublishAliasResolver returned nil")
	}
	return r
}

func mustBind(t *testing.T, r *impl.MqttPublishAliasResolver, topic string, alias int, epoch uint64) {
	t.Helper()
	if err := r.BindInbound(topic, alias, epoch); err != nil {
		t.Fatalf("BindInbound(%q, %d, %d) failed: %v", topic, alias, epoch, err)
	}
}

func mustResolve(t *testing.T, r *impl.MqttPublishAliasResolver, pub impl.Publish, epoch uint64) impl.Resolved {
	t.Helper()
	res, err := r.Resolve(pub, epoch)
	if err != nil {
		t.Fatalf("Resolve(%+v, %d) failed: %v", pub, epoch, err)
	}
	return res
}

func TestPlainTopicResolvesWithoutBinding(t *testing.T) {
	r := newResolver(t, 8)
	res := mustResolve(t, r, impl.Publish{Topic: "telemetry/raw", Payload: []byte("v=1")}, 1)
	if res.Topic != "telemetry/raw" {
		t.Fatalf("resolved topic = %q, want telemetry/raw", res.Topic)
	}
	if res.Source != impl.SourceTopic {
		t.Fatalf("resolved source = %q, want %q", res.Source, impl.SourceTopic)
	}
	if res.Alias != 0 {
		t.Fatalf("resolved alias = %d, want 0 for a publication without alias", res.Alias)
	}
	if res.Epoch != 1 {
		t.Fatalf("resolved epoch = %d, want 1", res.Epoch)
	}
	stats := r.Stats()
	if stats.InboundBindings != 0 || stats.OutboundBindings != 0 {
		t.Fatalf("Stats after a plain publication = %+v, want untouched tables", stats)
	}
	counters := r.AuditCounters()
	if counters.TopicOnly != 1 || counters.TopicAlias != 0 || counters.AliasOnly != 0 || counters.Rejected != 0 {
		t.Fatalf("AuditCounters after a plain publication = %+v, want one topic-only hit", counters)
	}
}

func TestTopicWithAliasTeachesBinding(t *testing.T) {
	r := newResolver(t, 8)
	res := mustResolve(t, r, impl.Publish{Topic: "sensors/a", Alias: 2}, 1)
	if res.Topic != "sensors/a" || res.Alias != 2 || res.Source != impl.SourceTopicAlias {
		t.Fatalf("resolved = %+v, want sensors/a through alias 2 with source %q", res, impl.SourceTopicAlias)
	}
	if stats := r.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats after a topic-plus-alias publication = %+v, want one inbound binding", stats)
	}

	only, err := r.ResolveOnlyAlias(2, 1)
	if err != nil {
		t.Fatalf("ResolveOnlyAlias(2, 1) failed: %v", err)
	}
	if only.Topic != "sensors/a" || only.Source != impl.SourceAliasOnly || only.Alias != 2 {
		t.Fatalf("alias-only result = %+v, want sensors/a through alias 2 with source %q", only, impl.SourceAliasOnly)
	}

	direct, err := r.ResolveWithTopic("sensors/b", 4, 1)
	if err != nil {
		t.Fatalf("ResolveWithTopic(sensors/b, 4, 1) failed: %v", err)
	}
	if direct.Topic != "sensors/b" || direct.Source != impl.SourceTopicAlias {
		t.Fatalf("ResolveWithTopic result = %+v, want sensors/b with source %q", direct, impl.SourceTopicAlias)
	}
	if stats := r.Stats(); stats.InboundBindings != 2 {
		t.Fatalf("Stats after two bindings = %+v, want two inbound bindings", stats)
	}
}

func TestBindInboundIdempotentAndRebind(t *testing.T) {
	r := newResolver(t, 8)
	mustBind(t, r, "sensors/a", 3, 1)
	mustBind(t, r, "sensors/a", 3, 1)
	if stats := r.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats after a repeated binding = %+v, want one inbound binding", stats)
	}

	mustBind(t, r, "sensors/b", 3, 1)
	if stats := r.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats after a rebind = %+v, want the alias to replace its old topic", stats)
	}
	res, err := r.ResolveOnlyAlias(3, 1)
	if err != nil {
		t.Fatalf("ResolveOnlyAlias(3, 1) failed: %v", err)
	}
	if res.Topic != "sensors/b" {
		t.Fatalf("alias 3 resolved to %q, want the replacement topic sensors/b", res.Topic)
	}
}

func TestBindInboundRejectsBadInput(t *testing.T) {
	r := newResolver(t, 8)
	if err := r.BindInbound("", 2, 1); !errors.Is(err, impl.ErrTopicEmpty) {
		t.Fatalf("BindInbound with a blank topic error = %v, want ErrTopicEmpty", err)
	}
	if err := r.BindInbound("sensors/x", 0, 1); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("BindInbound with alias 0 error = %v, want ErrAliasOutOfRange", err)
	}
	if err := r.BindInbound("sensors/x", 9, 1); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("BindInbound with alias 9 error = %v, want ErrAliasOutOfRange", err)
	}
	if stats := r.Stats(); stats.InboundBindings != 0 {
		t.Fatalf("Stats after rejected bindings = %+v, want no bindings", stats)
	}

	if _, err := r.Resolve(impl.Publish{}, 1); !errors.Is(err, impl.ErrTopicEmpty) {
		t.Fatalf("Resolve of an empty publication error = %v, want ErrTopicEmpty", err)
	}
}

func TestAliasRangeRejectsOnResolve(t *testing.T) {
	r := newResolver(t, 4)
	mustBind(t, r, "sensors/a", 2, 1)
	before := r.Stats()

	if _, err := r.ResolveOnlyAlias(0, 1); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("ResolveOnlyAlias(0) error = %v, want ErrAliasOutOfRange", err)
	}
	if _, err := r.ResolveOnlyAlias(5, 1); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("ResolveOnlyAlias(5) error = %v, want ErrAliasOutOfRange above the limit", err)
	}
	if _, err := r.ResolveWithTopic("sensors/b", -1, 1); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("ResolveWithTopic with alias -1 error = %v, want ErrAliasOutOfRange", err)
	}

	after := r.Stats()
	if after.InboundBindings != before.InboundBindings {
		t.Fatalf("inbound bindings after rejected aliases = %d, want the unchanged %d", after.InboundBindings, before.InboundBindings)
	}
	res, err := r.ResolveOnlyAlias(2, 1)
	if err != nil {
		t.Fatalf("ResolveOnlyAlias(2, 1) failed: %v", err)
	}
	if res.Topic != "sensors/a" {
		t.Fatalf("alias 2 resolved to %q, want the untouched sensors/a", res.Topic)
	}
}

func TestEpochMismatchRejectsAndOldBindingMisses(t *testing.T) {
	r := newResolver(t, 8)
	mustBind(t, r, "sensors/a", 3, 1)
	if err := r.BindInbound("sensors/b", 4, 2); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("BindInbound on a foreign generation error = %v, want ErrEpochMismatch", err)
	}
	if _, err := r.ResolveOnlyAlias(3, 2); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("ResolveOnlyAlias on a foreign generation error = %v, want ErrEpochMismatch", err)
	}
	if stats := r.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats after a foreign-generation binding = %+v, want the old binding untouched", stats)
	}
	res, err := r.ResolveOnlyAlias(3, 1)
	if err != nil {
		t.Fatalf("ResolveOnlyAlias(3, 1) failed: %v", err)
	}
	if res.Topic != "sensors/a" || res.Epoch != 1 {
		t.Fatalf("same-generation alias-only result = %+v, want sensors/a at epoch 1", res)
	}
}

func TestAliasOnlyResolvesBoundTopic(t *testing.T) {
	r := newResolver(t, 8)
	mustBind(t, r, "sensors/temp", 5, 7)
	res, err := r.ResolveOnlyAlias(5, 7)
	if err != nil {
		t.Fatalf("ResolveOnlyAlias(5, 7) failed: %v", err)
	}
	if res.Topic != "sensors/temp" || res.Alias != 5 || res.Epoch != 7 || res.Source != impl.SourceAliasOnly {
		t.Fatalf("alias-only result = %+v, want sensors/temp through alias 5 at epoch 7", res)
	}
	counters := r.AuditCounters()
	if counters.AliasOnly != 1 || counters.TopicOnly != 0 || counters.TopicAlias != 0 || counters.Rejected != 0 {
		t.Fatalf("AuditCounters after one alias-only hit = %+v", counters)
	}
}

func TestAliasOnlyUnknownAliasRejected(t *testing.T) {
	r := newResolver(t, 8)
	if _, err := r.ResolveOnlyAlias(6, 1); !errors.Is(err, impl.ErrAliasUnbound) {
		t.Fatalf("ResolveOnlyAlias on an unbound alias error = %v, want ErrAliasUnbound", err)
	}
	counters := r.AuditCounters()
	if counters.Rejected != 1 || counters.AliasOnly != 0 {
		t.Fatalf("AuditCounters after an unbound alias = %+v, want one rejection and no hit", counters)
	}
}

func TestAuditCountersBySource(t *testing.T) {
	r := newResolver(t, 8)
	for i := 0; i < 2; i++ {
		mustResolve(t, r, impl.Publish{Topic: "telemetry/plain"}, 1)
	}
	mustResolve(t, r, impl.Publish{Topic: "sensors/a", Alias: 1}, 1)
	mustResolve(t, r, impl.Publish{Topic: "sensors/b", Alias: 2}, 1)
	if _, err := r.ResolveOnlyAlias(1, 1); err != nil {
		t.Fatalf("ResolveOnlyAlias(1, 1) failed: %v", err)
	}
	if _, err := r.ResolveOnlyAlias(2, 1); err != nil {
		t.Fatalf("ResolveOnlyAlias(2, 1) failed: %v", err)
	}

	counters := r.AuditCounters()
	want := impl.AuditCounters{TopicOnly: 2, TopicAlias: 2, AliasOnly: 2, Rejected: 0}
	if counters != want {
		t.Fatalf("AuditCounters = %+v, want %+v", counters, want)
	}

	if _, err := r.ResolveOnlyAlias(7, 1); !errors.Is(err, impl.ErrAliasUnbound) {
		t.Fatalf("ResolveOnlyAlias on an unbound alias error = %v, want ErrAliasUnbound", err)
	}
	after := r.AuditCounters()
	if after.TopicOnly != 2 || after.TopicAlias != 2 || after.AliasOnly != 2 || after.Rejected != 1 {
		t.Fatalf("AuditCounters after one rejection = %+v, want the previous totals plus one rejection", after)
	}
	stats := r.Stats()
	if stats.TopicOnly != 2 || stats.TopicAlias != 2 || stats.AliasOnly != 2 || stats.Rejected != 1 {
		t.Fatalf("Stats counters = %+v, want the same totals as AuditCounters", stats)
	}
}

func TestMarkClosedIdempotentAndBlocksBinding(t *testing.T) {
	r := newResolver(t, 8)
	mustBind(t, r, "sensors/a", 1, 1)
	if err := r.MarkClosed(1); err != nil {
		t.Fatalf("MarkClosed(1) failed: %v", err)
	}
	if !r.IsClosed(1) {
		t.Fatal("IsClosed(1) is false after MarkClosed")
	}
	if err := r.MarkClosed(1); err != nil {
		t.Fatalf("repeated MarkClosed(1) failed: %v", err)
	}
	if counters := r.AuditCounters(); counters.Closed != 1 {
		t.Fatalf("close counter after repeated MarkClosed = %d, want 1", counters.Closed)
	}
	if err := r.BindInbound("sensors/b", 2, 1); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("BindInbound after close error = %v, want ErrConnectionClosed", err)
	}
	stats := r.Stats()
	if stats.InboundBindings != 0 || stats.OutboundBindings != 0 || !stats.Closed {
		t.Fatalf("Stats after close = %+v, want both tables empty and the connection closed", stats)
	}
}

func TestClosedConnectionRejectsEveryForm(t *testing.T) {
	r := newResolver(t, 8)
	mustBind(t, r, "sensors/a", 1, 1)
	mustBind(t, r, "sensors/b", 2, 1)
	if err := r.MarkClosed(1); err != nil {
		t.Fatalf("MarkClosed(1) failed: %v", err)
	}
	if _, err := r.Resolve(impl.Publish{Topic: "telemetry/x"}, 1); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("plain publication after close error = %v, want ErrConnectionClosed", err)
	}
	if _, err := r.Resolve(impl.Publish{Topic: "sensors/a", Alias: 1}, 1); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("topic-plus-alias publication after close error = %v, want ErrConnectionClosed", err)
	}
	if _, err := r.ResolveOnlyAlias(2, 1); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("alias-only publication after close error = %v, want ErrConnectionClosed", err)
	}
	if _, err := r.ResolveWithTopic("sensors/c", 3, 1); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("ResolveWithTopic after close error = %v, want ErrConnectionClosed", err)
	}
	if stats := r.Stats(); stats.InboundBindings != 0 {
		t.Fatalf("inbound bindings after close = %d, want the cleared table", stats.InboundBindings)
	}
}

func TestResolveIsReadOnly(t *testing.T) {
	r := newResolver(t, 8)
	mustBind(t, r, "sensors/a", 2, 1)
	before := r.Stats()

	mustResolve(t, r, impl.Publish{Topic: "sensors/a", Alias: 2}, 1)
	if _, err := r.ResolveOnlyAlias(2, 1); err != nil {
		t.Fatalf("ResolveOnlyAlias(2, 1) failed: %v", err)
	}
	mustResolve(t, r, impl.Publish{Topic: "telemetry/raw"}, 1)

	after := r.Stats()
	if after.InboundBindings != before.InboundBindings || after.OutboundBindings != before.OutboundBindings {
		t.Fatalf("tables after read-only resolutions = %+v, want the unchanged %+v", after, before)
	}
	res, err := r.ResolveOnlyAlias(2, 1)
	if err != nil {
		t.Fatalf("ResolveOnlyAlias(2, 1) after reads failed: %v", err)
	}
	if res.Topic != "sensors/a" {
		t.Fatalf("alias 2 resolved to %q after read-only calls, want sensors/a", res.Topic)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	r := newResolver(t, 8)
	mustBind(t, r, "sensors/a", 1, 1)
	mustResolve(t, r, impl.Publish{Topic: "sensors/b", Alias: 2}, 1)
	mustResolve(t, r, impl.Publish{Topic: "telemetry/plain"}, 1)
	if _, err := r.ResolveOnlyAlias(1, 1); err != nil {
		t.Fatalf("ResolveOnlyAlias(1, 1) failed: %v", err)
	}

	beforeStats := r.Stats()
	beforeCounters := r.AuditCounters()
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	clone := newResolver(t, 8)
	if err := clone.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := clone.Stats(); !reflect.DeepEqual(got, beforeStats) {
		t.Fatalf("Stats after restore = %+v, want %+v", got, beforeStats)
	}
	if got := clone.AuditCounters(); got != beforeCounters {
		t.Fatalf("AuditCounters after restore = %+v, want %+v", got, beforeCounters)
	}

	res, err := clone.ResolveOnlyAlias(2, 1)
	if err != nil {
		t.Fatalf("ResolveOnlyAlias(2, 1) on the restored resolver failed: %v", err)
	}
	if res.Topic != "sensors/b" || res.Source != impl.SourceAliasOnly {
		t.Fatalf("restored alias-only result = %+v, want sensors/b from alias 2", res)
	}
}

func TestRestoreMalformedKeepsState(t *testing.T) {
	r := newResolver(t, 8)
	mustBind(t, r, "sensors/a", 3, 1)
	if err := r.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed data error = %v, want ErrInvalidSnapshot", err)
	}
	if err := r.Restore([]byte("{}")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of an empty document error = %v, want ErrInvalidSnapshot", err)
	}
	if stats := r.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats after rejected restores = %+v, want the untouched binding", stats)
	}
	res, err := r.ResolveOnlyAlias(3, 1)
	if err != nil {
		t.Fatalf("ResolveOnlyAlias(3, 1) after rejected restores failed: %v", err)
	}
	if res.Topic != "sensors/a" {
		t.Fatalf("alias 3 resolved to %q after rejected restores, want sensors/a", res.Topic)
	}
}

func TestConcurrentRebindSeenWhole(t *testing.T) {
	r := newResolver(t, 8)
	mustBind(t, r, "sensors/a", 1, 1)

	const readers = 8
	const readLoops = 120
	const writes = 240

	var mu sync.Mutex
	bad := 0
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < readLoops; j++ {
				res, err := r.ResolveOnlyAlias(1, 1)
				if err != nil {
					mu.Lock()
					bad++
					mu.Unlock()
					continue
				}
				if res.Alias != 1 || (res.Topic != "sensors/a" && res.Topic != "sensors/b") {
					mu.Lock()
					bad++
					mu.Unlock()
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for j := 0; j < writes; j++ {
			topic := "sensors/a"
			if j%2 == 1 {
				topic = "sensors/b"
			}
			if err := r.BindInbound(topic, 1, 1); err != nil {
				mu.Lock()
				bad++
				mu.Unlock()
			}
		}
	}()

	close(start)
	wg.Wait()

	if bad != 0 {
		t.Fatalf("%d invalid observations during concurrent rebinding", bad)
	}
	if stats := r.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("inbound bindings after concurrent rebinding = %d, want 1", stats.InboundBindings)
	}
}
