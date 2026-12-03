package task

import (
	"bytes"
	"errors"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-05"
)

func newBudget(t *testing.T, maxAlias, maxTopics, idleTicks int) *impl.MqttAliasBudget {
	t.Helper()
	b := impl.NewMqttAliasBudget(maxAlias, maxTopics, idleTicks)
	if b == nil {
		t.Fatal("NewMqttAliasBudget returned nil")
	}
	return b
}

func mustBind(t *testing.T, b *impl.MqttAliasBudget, topic string, alias int, tick int64) {
	t.Helper()
	if err := b.Bind(topic, alias, tick); err != nil {
		t.Fatalf("Bind(%q, %d, %d) failed: %v", topic, alias, tick, err)
	}
}

func TestBindAndResolveRoundTrip(t *testing.T) {
	b := newBudget(t, 8, 3, 100)
	mustBind(t, b, "sensors/temp", 3, 10)
	mustBind(t, b, "sensors/humidity", 5, 12)

	alias, err := b.AliasOf("sensors/temp")
	if err != nil {
		t.Fatalf("AliasOf(sensors/temp) failed: %v", err)
	}
	if alias != 3 {
		t.Fatalf("AliasOf(sensors/temp) = %d, want 3", alias)
	}
	topic, err := b.TopicOf(5)
	if err != nil {
		t.Fatalf("TopicOf(5) failed: %v", err)
	}
	if topic != "sensors/humidity" {
		t.Fatalf("TopicOf(5) = %q, want %q", topic, "sensors/humidity")
	}

	usage := b.Usage()
	if usage.Topics != 2 || usage.Aliases != 2 {
		t.Fatalf("Usage = %+v, want two topics and two aliases", usage)
	}
	if usage.MaxTopics != 3 || usage.MaxAlias != 8 {
		t.Fatalf("Usage limits = %d/%d, want 3/8", usage.MaxTopics, usage.MaxAlias)
	}
	stats := b.Stats()
	if stats.Topics != 2 || stats.Aliases != 2 || stats.Rejects != 0 {
		t.Fatalf("Stats = %+v, want two topics, two aliases and no rejections", stats)
	}
}

func TestInvalidAliasNumbersRejected(t *testing.T) {
	b := newBudget(t, 8, 3, 100)
	if err := b.Bind("sensors/a", 0, 0); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("Bind with alias 0 = %v, want ErrAliasZero", err)
	}
	if err := b.Bind("sensors/a", -3, 0); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("Bind with alias -3 = %v, want ErrAliasZero", err)
	}
	if err := b.Bind("sensors/a", 9, 0); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("Bind with alias 9 = %v, want ErrAliasOutOfRange", err)
	}
	if _, err := b.AliasOf("sensors/a"); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(sensors/a) after rejected bindings = %v, want ErrTopicUnbound", err)
	}
	usage := b.Usage()
	if usage.Topics != 0 || usage.Aliases != 0 {
		t.Fatalf("Usage after rejected bindings = %+v, want no occupancy", usage)
	}
}

func TestUnknownTopicAndAliasLookups(t *testing.T) {
	b := newBudget(t, 8, 3, 100)
	if err := b.Bind("", 1, 0); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("Bind with a blank topic = %v, want ErrTopicUnbound", err)
	}
	if _, err := b.AliasOf(""); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(blank) = %v, want ErrTopicUnbound", err)
	}
	if _, err := b.AliasOf("absent/topic"); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(absent/topic) = %v, want ErrTopicUnbound", err)
	}
	if _, err := b.TopicOf(0); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("TopicOf(0) = %v, want ErrAliasZero", err)
	}
	if _, err := b.TopicOf(9); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("TopicOf(9) = %v, want ErrAliasOutOfRange", err)
	}
	if _, err := b.TopicOf(4); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("TopicOf(4) on an unbound alias = %v, want ErrTopicUnbound", err)
	}
}

func TestTopicLimitRejectsNewBindingsWithoutEviction(t *testing.T) {
	b := newBudget(t, 8, 2, 100)
	mustBind(t, b, "sensors/a", 1, 0)
	mustBind(t, b, "sensors/b", 2, 0)

	if err := b.Bind("sensors/c", 3, 0); !errors.Is(err, impl.ErrTopicLimit) {
		t.Fatalf("Bind past the topic budget = %v, want ErrTopicLimit", err)
	}

	for topic, want := range map[string]int{"sensors/a": 1, "sensors/b": 2} {
		alias, err := b.AliasOf(topic)
		if err != nil {
			t.Fatalf("AliasOf(%q) after a rejected binding failed: %v", topic, err)
		}
		if alias != want {
			t.Fatalf("AliasOf(%q) after a rejected binding = %d, want %d", topic, alias, want)
		}
	}
	topic, err := b.TopicOf(1)
	if err != nil {
		t.Fatalf("TopicOf(1) after a rejected binding failed: %v", err)
	}
	if topic != "sensors/a" {
		t.Fatalf("TopicOf(1) = %q, want %q", topic, "sensors/a")
	}
	usage := b.Usage()
	if usage.Topics != 2 || usage.Aliases != 2 {
		t.Fatalf("Usage after a rejected binding = %+v, want the original two bindings", usage)
	}
	if stats := b.Stats(); stats.Rejects != 1 || stats.LastReject != impl.AuditTopicLimit {
		t.Fatalf("Stats after a rejected binding = %+v, want one topic-limit rejection", stats)
	}
}

func TestAliasCollisionKeepsOriginalBinding(t *testing.T) {
	b := newBudget(t, 8, 3, 100)
	mustBind(t, b, "sensors/a", 5, 0)

	if err := b.Bind("sensors/b", 5, 0); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("Bind onto a held alias = %v, want ErrAliasLimit", err)
	}
	alias, err := b.AliasOf("sensors/a")
	if err != nil {
		t.Fatalf("AliasOf(sensors/a) after the collision failed: %v", err)
	}
	if alias != 5 {
		t.Fatalf("AliasOf(sensors/a) after the collision = %d, want 5", alias)
	}
	topic, err := b.TopicOf(5)
	if err != nil {
		t.Fatalf("TopicOf(5) after the collision failed: %v", err)
	}
	if topic != "sensors/a" {
		t.Fatalf("TopicOf(5) after the collision = %q, want %q", topic, "sensors/a")
	}
	if _, err := b.AliasOf("sensors/b"); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(sensors/b) after the collision = %v, want ErrTopicUnbound", err)
	}
	if usage := b.Usage(); usage.Topics != 1 || usage.Aliases != 1 {
		t.Fatalf("Usage after the collision = %+v, want a single binding", usage)
	}
}

func TestRepeatedBindIsIdempotent(t *testing.T) {
	b := newBudget(t, 8, 2, 100)
	mustBind(t, b, "sensors/a", 6, 5)
	mustBind(t, b, "sensors/a", 6, 9)

	usage := b.Usage()
	if usage.Topics != 1 || usage.Aliases != 1 {
		t.Fatalf("Usage after a repeated bind = %+v, want a single binding", usage)
	}
	alias, err := b.AliasOf("sensors/a")
	if err != nil {
		t.Fatalf("AliasOf(sensors/a) after a repeated bind failed: %v", err)
	}
	if alias != 6 {
		t.Fatalf("AliasOf(sensors/a) after a repeated bind = %d, want 6", alias)
	}
	if stats := b.Stats(); stats.Rejects != 0 {
		t.Fatalf("Stats after a repeated bind = %+v, want no rejections", stats)
	}
}

func TestRebindReleasesOldAlias(t *testing.T) {
	b := newBudget(t, 8, 2, 100)
	mustBind(t, b, "sensors/a", 2, 0)
	mustBind(t, b, "sensors/a", 7, 4)

	if _, err := b.TopicOf(2); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("TopicOf(old alias 2) = %v, want ErrTopicUnbound", err)
	}
	topic, err := b.TopicOf(7)
	if err != nil {
		t.Fatalf("TopicOf(new alias 7) failed: %v", err)
	}
	if topic != "sensors/a" {
		t.Fatalf("TopicOf(new alias 7) = %q, want %q", topic, "sensors/a")
	}
	alias, err := b.AliasOf("sensors/a")
	if err != nil {
		t.Fatalf("AliasOf(sensors/a) after the rebind failed: %v", err)
	}
	if alias != 7 {
		t.Fatalf("AliasOf(sensors/a) after the rebind = %d, want 7", alias)
	}
	if usage := b.Usage(); usage.Topics != 1 || usage.Aliases != 1 {
		t.Fatalf("Usage after the rebind = %+v, want a single binding", usage)
	}
}

func TestSetMaxTopicsOnlyShrinks(t *testing.T) {
	b := newBudget(t, 8, 3, 100)
	if err := b.SetMaxTopics(4); !errors.Is(err, impl.ErrBudgetShrink) {
		t.Fatalf("SetMaxTopics(4) above the current limit = %v, want ErrBudgetShrink", err)
	}
	if usage := b.Usage(); usage.MaxTopics != 3 {
		t.Fatalf("Usage.MaxTopics after a rejected raise = %d, want 3", usage.MaxTopics)
	}
	if err := b.SetMaxTopics(3); err != nil {
		t.Fatalf("SetMaxTopics(3) at the current limit failed: %v", err)
	}
	if err := b.SetMaxTopics(0); err != nil {
		t.Fatalf("SetMaxTopics(0) failed: %v", err)
	}
	usage := b.Usage()
	if usage.MaxTopics != 0 || usage.Topics != 0 || usage.Aliases != 0 {
		t.Fatalf("Usage after shrinking to zero = %+v, want an empty budget at limit 0", usage)
	}
	if err := b.SetMaxTopics(1); !errors.Is(err, impl.ErrBudgetShrink) {
		t.Fatalf("SetMaxTopics(1) after zero = %v, want ErrBudgetShrink", err)
	}
	if usage := b.Usage(); usage.MaxTopics != 0 {
		t.Fatalf("Usage.MaxTopics after the rejected raise = %d, want 0", usage.MaxTopics)
	}
}

func TestReleaseClearsBothIndexesOnce(t *testing.T) {
	b := newBudget(t, 8, 3, 100)
	mustBind(t, b, "sensors/a", 1, 0)
	mustBind(t, b, "sensors/b", 2, 0)

	if err := b.Release("sensors/a"); err != nil {
		t.Fatalf("Release(sensors/a) failed: %v", err)
	}
	if _, err := b.AliasOf("sensors/a"); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(sensors/a) after Release = %v, want ErrTopicUnbound", err)
	}
	if _, err := b.TopicOf(1); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("TopicOf(1) after Release = %v, want ErrTopicUnbound", err)
	}
	usage := b.Usage()
	if usage.Topics != 1 || usage.Aliases != 1 {
		t.Fatalf("Usage after Release = %+v, want a single remaining binding", usage)
	}

	if err := b.Release("sensors/a"); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("Repeated Release = %v, want ErrTopicUnbound", err)
	}
	if err := b.Release(""); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("Release(blank) = %v, want ErrTopicUnbound", err)
	}
	if usage := b.Usage(); usage.Topics != 1 || usage.Aliases != 1 {
		t.Fatalf("Usage after repeated releases = %+v, want the count to move only once", usage)
	}
	topic, err := b.TopicOf(2)
	if err != nil {
		t.Fatalf("TopicOf(2) after releasing another topic failed: %v", err)
	}
	if topic != "sensors/b" {
		t.Fatalf("TopicOf(2) = %q, want %q", topic, "sensors/b")
	}
}

func TestExpireReleasesOnlyDueBindings(t *testing.T) {
	b := newBudget(t, 8, 2, 10)
	mustBind(t, b, "sensors/a", 1, 100)
	mustBind(t, b, "sensors/b", 2, 105)

	if n := b.Expire(109); n != 0 {
		t.Fatalf("Expire(109) = %d, want 0 before either binding falls idle", n)
	}
	if n := b.Expire(110); n != 1 {
		t.Fatalf("Expire(110) = %d, want 1", n)
	}
	if _, err := b.AliasOf("sensors/a"); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(sensors/a) after expiry = %v, want ErrTopicUnbound", err)
	}
	if _, err := b.TopicOf(1); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("TopicOf(1) after expiry = %v, want ErrTopicUnbound", err)
	}
	alias, err := b.AliasOf("sensors/b")
	if err != nil {
		t.Fatalf("AliasOf(sensors/b) before its expiry failed: %v", err)
	}
	if alias != 2 {
		t.Fatalf("AliasOf(sensors/b) = %d, want 2", alias)
	}
	if usage := b.Usage(); usage.Topics != 1 || usage.Aliases != 1 {
		t.Fatalf("Usage after the first expiry = %+v, want a single binding", usage)
	}

	mustBind(t, b, "sensors/c", 3, 110)
	if n := b.Expire(115); n != 1 {
		t.Fatalf("Expire(115) = %d, want 1", n)
	}
	if _, err := b.AliasOf("sensors/b"); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(sensors/b) after its expiry = %v, want ErrTopicUnbound", err)
	}
	alias, err = b.AliasOf("sensors/c")
	if err != nil {
		t.Fatalf("AliasOf(sensors/c) after a later expiry failed: %v", err)
	}
	if alias != 3 {
		t.Fatalf("AliasOf(sensors/c) = %d, want 3", alias)
	}
}

func TestReleaseAllEmptiesAndAllowsRebind(t *testing.T) {
	b := newBudget(t, 8, 3, 100)
	mustBind(t, b, "sensors/a", 1, 0)
	mustBind(t, b, "sensors/b", 2, 0)
	mustBind(t, b, "sensors/c", 3, 0)

	if n := b.ReleaseAll(); n != 3 {
		t.Fatalf("ReleaseAll = %d, want 3", n)
	}
	if usage := b.Usage(); usage.Topics != 0 || usage.Aliases != 0 {
		t.Fatalf("Usage after ReleaseAll = %+v, want an empty budget", usage)
	}
	if _, err := b.AliasOf("sensors/a"); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(sensors/a) after ReleaseAll = %v, want ErrTopicUnbound", err)
	}
	if _, err := b.TopicOf(1); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("TopicOf(1) after ReleaseAll = %v, want ErrTopicUnbound", err)
	}
	if n := b.ReleaseAll(); n != 0 {
		t.Fatalf("ReleaseAll on an empty budget = %d, want 0", n)
	}

	mustBind(t, b, "sensors/d", 4, 0)
	alias, err := b.AliasOf("sensors/d")
	if err != nil {
		t.Fatalf("AliasOf(sensors/d) after a rebind failed: %v", err)
	}
	if alias != 4 {
		t.Fatalf("AliasOf(sensors/d) after a rebind = %d, want 4", alias)
	}
}

func TestAuditRecordsLimitRejections(t *testing.T) {
	b := newBudget(t, 8, 2, 100)
	mustBind(t, b, "sensors/a", 3, 0)

	if err := b.Bind("sensors/b", 3, 0); !errors.Is(err, impl.ErrAliasLimit) {
		t.Fatalf("Bind onto a held alias = %v, want ErrAliasLimit", err)
	}
	stats := b.Stats()
	if stats.Rejects != 1 {
		t.Fatalf("Stats.Rejects after an alias rejection = %d, want 1", stats.Rejects)
	}
	if stats.LastReject != impl.AuditAliasLimit {
		t.Fatalf("Stats.LastReject = %q, want %q", stats.LastReject, impl.AuditAliasLimit)
	}
	if stats.LastRejectMaxTopics != 2 || stats.LastRejectMaxAlias != 8 {
		t.Fatalf("recorded limits = %d/%d, want 2/8", stats.LastRejectMaxTopics, stats.LastRejectMaxAlias)
	}

	mustBind(t, b, "sensors/b", 4, 0)
	if err := b.Bind("sensors/c", 5, 0); !errors.Is(err, impl.ErrTopicLimit) {
		t.Fatalf("Bind past the topic budget = %v, want ErrTopicLimit", err)
	}
	stats = b.Stats()
	if stats.Rejects != 2 {
		t.Fatalf("Stats.Rejects after a topic rejection = %d, want 2", stats.Rejects)
	}
	if stats.LastReject != impl.AuditTopicLimit {
		t.Fatalf("Stats.LastReject = %q, want %q", stats.LastReject, impl.AuditTopicLimit)
	}
	if stats.LastRejectMaxTopics != 2 || stats.LastRejectMaxAlias != 8 {
		t.Fatalf("recorded limits = %d/%d, want 2/8", stats.LastRejectMaxTopics, stats.LastRejectMaxAlias)
	}

	usage := b.Usage()
	if usage.Topics != 2 || usage.Aliases != 2 || usage.MaxTopics != 2 || usage.MaxAlias != 8 {
		t.Fatalf("Usage = %+v, want 2/2 under limits 2/8", usage)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	source := newBudget(t, 8, 3, 10)
	mustBind(t, source, "sensors/a", 1, 0)
	mustBind(t, source, "sensors/b", 2, 5)

	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := newBudget(t, 8, 3, 10)
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	alias, err := target.AliasOf("sensors/a")
	if err != nil {
		t.Fatalf("AliasOf(sensors/a) after Restore failed: %v", err)
	}
	if alias != 1 {
		t.Fatalf("AliasOf(sensors/a) after Restore = %d, want 1", alias)
	}
	topic, err := target.TopicOf(2)
	if err != nil {
		t.Fatalf("TopicOf(2) after Restore failed: %v", err)
	}
	if topic != "sensors/b" {
		t.Fatalf("TopicOf(2) after Restore = %q, want %q", topic, "sensors/b")
	}
	usage := target.Usage()
	if usage.Topics != 2 || usage.Aliases != 2 || usage.MaxTopics != 3 || usage.MaxAlias != 8 {
		t.Fatalf("Usage after Restore = %+v, want 2/2 under limits 3/8", usage)
	}

	if n := target.Expire(10); n != 1 {
		t.Fatalf("Expire(10) after Restore = %d, want 1 from the saved expiry times", n)
	}
	if _, err := target.AliasOf("sensors/a"); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(sensors/a) after the restored expiry = %v, want ErrTopicUnbound", err)
	}
	alias, err = target.AliasOf("sensors/b")
	if err != nil {
		t.Fatalf("AliasOf(sensors/b) after the restored expiry failed: %v", err)
	}
	if alias != 2 {
		t.Fatalf("AliasOf(sensors/b) = %d, want 2", alias)
	}
	mustBind(t, target, "sensors/c", 3, 10)
}

func TestRestoreRejectsBadDataAndKeepsState(t *testing.T) {
	b := newBudget(t, 8, 3, 10)
	mustBind(t, b, "sensors/a", 4, 0)

	good, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	if err := b.Restore(nil); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore(nil) = %v, want ErrInvalidSnapshot", err)
	}
	if err := b.Restore([]byte("this is not a snapshot")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of plain text = %v, want ErrInvalidSnapshot", err)
	}
	truncated := good[:len(good)/2]
	if err := b.Restore(truncated); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a truncated snapshot = %v, want ErrInvalidSnapshot", err)
	}
	trailing := append(append([]byte(nil), good...), []byte(" trailing")...)
	if err := b.Restore(trailing); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with trailing bytes = %v, want ErrInvalidSnapshot", err)
	}
	wrongVersion := bytes.Replace(append([]byte(nil), good...), []byte(`"version":1`), []byte(`"version":9`), 1)
	if bytes.Equal(wrongVersion, good) {
		t.Fatal("test could not change the snapshot version")
	}
	if err := b.Restore(wrongVersion); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore with an unknown version = %v, want ErrInvalidSnapshot", err)
	}

	alias, err := b.AliasOf("sensors/a")
	if err != nil {
		t.Fatalf("AliasOf(sensors/a) after rejected restores failed: %v", err)
	}
	if alias != 4 {
		t.Fatalf("AliasOf(sensors/a) after rejected restores = %d, want 4", alias)
	}
	topic, err := b.TopicOf(4)
	if err != nil {
		t.Fatalf("TopicOf(4) after rejected restores failed: %v", err)
	}
	if topic != "sensors/a" {
		t.Fatalf("TopicOf(4) after rejected restores = %q, want %q", topic, "sensors/a")
	}
	usage := b.Usage()
	if usage.Topics != 1 || usage.Aliases != 1 || usage.MaxTopics != 3 || usage.MaxAlias != 8 {
		t.Fatalf("Usage after rejected restores = %+v, want the original 1/1 under limits 3/8", usage)
	}
}

func TestConcurrentReadersSeeWholeIndex(t *testing.T) {
	b := newBudget(t, 8, 4, 100)
	mustBind(t, b, "anchor/topic", 1, 0)

	const readers = 6
	const iterations = 200

	start := make(chan struct{})
	var wg sync.WaitGroup

	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < iterations; j++ {
				usage := b.Usage()
				if usage.Topics != usage.Aliases {
					t.Errorf("observed a mixed usage %+v", usage)
					return
				}
				if usage.Topics < 1 || usage.Topics > 2 {
					t.Errorf("usage outside the expected range: %+v", usage)
					return
				}
				alias, err := b.AliasOf("anchor/topic")
				if err != nil {
					t.Errorf("AliasOf(anchor/topic) failed during a concurrent write: %v", err)
					return
				}
				if alias != 1 {
					t.Errorf("AliasOf(anchor/topic) = %d, want 1", alias)
					return
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for j := 0; j < iterations; j++ {
			if err := b.Bind("churn/topic", 2, int64(j)); err != nil {
				t.Errorf("Bind(churn/topic) during the concurrent run failed: %v", err)
				return
			}
			if err := b.Release("churn/topic"); err != nil {
				t.Errorf("Release(churn/topic) during the concurrent run failed: %v", err)
				return
			}
		}
	}()

	close(start)
	wg.Wait()

	usage := b.Usage()
	if usage.Topics != 1 || usage.Aliases != 1 {
		t.Fatalf("Usage after the concurrent run = %+v, want only the anchor binding", usage)
	}
	if _, err := b.TopicOf(1); err != nil {
		t.Fatalf("TopicOf(1) after the concurrent run failed: %v", err)
	}
}
