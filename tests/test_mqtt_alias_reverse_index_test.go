package task

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-02"
)

func newIndex(t *testing.T, maxAlias int) *impl.MqttAliasReverseIndex {
	t.Helper()
	idx := impl.NewMqttAliasReverseIndex(maxAlias)
	if idx == nil {
		t.Fatal("NewMqttAliasReverseIndex returned nil")
	}
	return idx
}

func mustBind(t *testing.T, idx *impl.MqttAliasReverseIndex, topic string, alias int, epoch uint64) {
	t.Helper()
	if err := idx.Bind(topic, alias, epoch); err != nil {
		t.Fatalf("Bind(%q, %d, %d) failed: %v", topic, alias, epoch, err)
	}
}

func TestBindFillsForwardAndReverseIndexes(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/line-a/out", 3, 0)

	alias, err := idx.AliasOf("plant/line-a/out", 0)
	if err != nil {
		t.Fatalf("AliasOf failed: %v", err)
	}
	if alias != 3 {
		t.Fatalf("AliasOf = %d, want 3", alias)
	}
	topic, err := idx.TopicOf(3, 0)
	if err != nil {
		t.Fatalf("TopicOf failed: %v", err)
	}
	if topic != "plant/line-a/out" {
		t.Fatalf("TopicOf(3) = %q, want plant/line-a/out", topic)
	}
	stats := idx.Stats()
	if stats.Topics != 1 || stats.Aliases != 1 {
		t.Fatalf("Stats = %+v, want one topic and one alias", stats)
	}
	if stats.Binds != 1 || stats.Records < 1 {
		t.Fatalf("Stats = %+v, want one bind and at least one change record", stats)
	}
}

func TestBindRejectsEmptyTopicZeroAndOutOfRangeAlias(t *testing.T) {
	idx := newIndex(t, 4)
	if err := idx.Bind("", 2, 0); !errors.Is(err, impl.ErrTopicEmpty) {
		t.Fatalf("Bind with empty topic error = %v, want ErrTopicEmpty", err)
	}
	if err := idx.Bind("plant/out", 0, 0); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("Bind with alias 0 error = %v, want ErrAliasZero", err)
	}
	if err := idx.Bind("plant/out", 5, 0); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("Bind with alias 5 against max 4 error = %v, want ErrAliasOutOfRange", err)
	}
	if stats := idx.Stats(); stats.Topics != 0 || stats.Aliases != 0 {
		t.Fatalf("Stats after rejected binds = %+v, want empty indexes", stats)
	}
}

func TestBindRejectsAliasHeldByAnotherTopic(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out-a", 3, 0)

	if err := idx.Bind("plant/out-b", 3, 0); !errors.Is(err, impl.ErrAliasTaken) {
		t.Fatalf("Bind of taken alias error = %v, want ErrAliasTaken", err)
	}
	topic, err := idx.TopicOf(3, 0)
	if err != nil || topic != "plant/out-a" {
		t.Fatalf("TopicOf(3) = (%q, %v), want plant/out-a unchanged", topic, err)
	}
	if _, err := idx.AliasOf("plant/out-b", 0); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf of rejected topic error = %v, want ErrTopicUnbound", err)
	}
}

func TestBindSameAliasIsIdempotent(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out", 3, 0)
	before := idx.Stats()

	if err := idx.Bind("plant/out", 3, 0); err != nil {
		t.Fatalf("repeated Bind failed: %v", err)
	}
	after := idx.Stats()
	if after.Records != before.Records || after.Binds != before.Binds {
		t.Fatalf("repeated Bind changed records: before %+v, after %+v", before, after)
	}
	alias, err := idx.AliasOf("plant/out", 0)
	if err != nil || alias != 3 {
		t.Fatalf("AliasOf after repeated Bind = (%d, %v), want 3", alias, err)
	}
}

func TestRebindFreesOldAliasAndPublishesNewOne(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out", 3, 0)

	if err := idx.Rebind("plant/out", 4, 0); err != nil {
		t.Fatalf("Rebind failed: %v", err)
	}
	alias, err := idx.AliasOf("plant/out", 0)
	if err != nil || alias != 4 {
		t.Fatalf("AliasOf after Rebind = (%d, %v), want 4", alias, err)
	}
	topic, err := idx.TopicOf(4, 0)
	if err != nil || topic != "plant/out" {
		t.Fatalf("TopicOf(4) = (%q, %v), want plant/out", topic, err)
	}
	if _, err := idx.TopicOf(3, 0); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("TopicOf(3) after Rebind error = %v, want ErrTopicUnbound", err)
	}
}

func TestRebindRejectsAliasHeldByAnotherTopic(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out-a", 3, 0)
	mustBind(t, idx, "plant/out-b", 4, 0)

	if err := idx.Rebind("plant/out-a", 4, 0); !errors.Is(err, impl.ErrAliasTaken) {
		t.Fatalf("Rebind onto taken alias error = %v, want ErrAliasTaken", err)
	}
	alias, err := idx.AliasOf("plant/out-a", 0)
	if err != nil || alias != 3 {
		t.Fatalf("AliasOf after rejected Rebind = (%d, %v), want 3", alias, err)
	}
	topic, err := idx.TopicOf(4, 0)
	if err != nil || topic != "plant/out-b" {
		t.Fatalf("TopicOf(4) = (%q, %v), want plant/out-b", topic, err)
	}
}

func TestReleaseClearsBothIndexes(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out-a", 3, 0)
	mustBind(t, idx, "plant/out-b", 4, 0)
	before := idx.Stats()

	if err := idx.Release("plant/out-a", 0); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if _, err := idx.AliasOf("plant/out-a", 0); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf after Release error = %v, want ErrTopicUnbound", err)
	}
	if _, err := idx.TopicOf(3, 0); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("TopicOf(3) after Release error = %v, want ErrTopicUnbound", err)
	}
	if topic, err := idx.TopicOf(4, 0); err != nil || topic != "plant/out-b" {
		t.Fatalf("TopicOf(4) = (%q, %v), want plant/out-b untouched", topic, err)
	}
	after := idx.Stats()
	if after.Aliases != 1 || after.Releases != before.Releases+1 || after.Records <= before.Records {
		t.Fatalf("Stats after Release = %+v (before %+v), want one alias freed and recorded", after, before)
	}
}

func TestReleaseUnknownTopicAddsNoRecord(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out", 3, 0)
	before := idx.Stats()

	if err := idx.Release("plant/missing", 0); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("Release of unknown topic error = %v, want ErrTopicUnbound", err)
	}
	after := idx.Stats()
	if after.Records != before.Records || after.Releases != before.Releases {
		t.Fatalf("failed Release changed records: before %+v, after %+v", before, after)
	}
	if alias, err := idx.AliasOf("plant/out", 0); err != nil || alias != 3 {
		t.Fatalf("AliasOf after failed Release = (%d, %v), want 3", alias, err)
	}
}

func TestStaleEpochRejectsAllWrites(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out-a", 3, 0)

	if err := idx.Bind("plant/out-b", 4, 1); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Bind with stale epoch error = %v, want ErrEpochMismatch", err)
	}
	if err := idx.Rebind("plant/out-a", 5, 1); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Rebind with stale epoch error = %v, want ErrEpochMismatch", err)
	}
	if err := idx.Release("plant/out-a", 1); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Release with stale epoch error = %v, want ErrEpochMismatch", err)
	}
	if alias, err := idx.AliasOf("plant/out-a", 0); err != nil || alias != 3 {
		t.Fatalf("AliasOf after stale writes = (%d, %v), want 3", alias, err)
	}
}

func TestBindManyPublishesWholeBatch(t *testing.T) {
	idx := newIndex(t, 8)
	pairs := []impl.AliasPair{
		{Topic: "plant/out-a", Alias: 1},
		{Topic: "plant/out-b", Alias: 2},
		{Topic: "plant/out-c", Alias: 3},
	}
	if err := idx.BindMany(pairs, 0); err != nil {
		t.Fatalf("BindMany failed: %v", err)
	}
	for _, pair := range pairs {
		alias, err := idx.AliasOf(pair.Topic, 0)
		if err != nil || alias != pair.Alias {
			t.Fatalf("AliasOf(%q) = (%d, %v), want %d", pair.Topic, alias, err, pair.Alias)
		}
		topic, err := idx.TopicOf(pair.Alias, 0)
		if err != nil || topic != pair.Topic {
			t.Fatalf("TopicOf(%d) = (%q, %v), want %q", pair.Alias, topic, err, pair.Topic)
		}
	}
	if stats := idx.Stats(); stats.Aliases != 3 || stats.Topics != 3 {
		t.Fatalf("Stats after BindMany = %+v, want three bound topics", stats)
	}
}

func TestBindManyIsAtomicOnConflict(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/keep", 2, 0)
	before := idx.Stats()

	bad := []impl.AliasPair{
		{Topic: "plant/new-a", Alias: 4},
		{Topic: "plant/new-b", Alias: 5},
		{Topic: "plant/new-c", Alias: 4},
	}
	if err := idx.BindMany(bad, 0); !errors.Is(err, impl.ErrAliasTaken) {
		t.Fatalf("BindMany with clashing aliases error = %v, want ErrAliasTaken", err)
	}
	for _, topic := range []string{"plant/new-a", "plant/new-b", "plant/new-c"} {
		if _, err := idx.AliasOf(topic, 0); !errors.Is(err, impl.ErrTopicUnbound) {
			t.Fatalf("AliasOf(%q) after failed BindMany error = %v, want ErrTopicUnbound", topic, err)
		}
	}
	if alias, err := idx.AliasOf("plant/keep", 0); err != nil || alias != 2 {
		t.Fatalf("AliasOf(plant/keep) after failed BindMany = (%d, %v), want 2", alias, err)
	}
	after := idx.Stats()
	if after.Records != before.Records || after.Aliases != before.Aliases {
		t.Fatalf("failed BindMany changed state: before %+v, after %+v", before, after)
	}

	invalid := []impl.AliasPair{
		{Topic: "plant/new-d", Alias: 6},
		{Topic: "plant/new-e", Alias: 0},
	}
	if err := idx.BindMany(invalid, 0); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("BindMany with a zero alias error = %v, want ErrAliasZero", err)
	}
	if _, err := idx.AliasOf("plant/new-d", 0); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatal("BindMany with a zero alias left plant/new-d bound")
	}
}

func TestResetClearsIndexesAndMovesEpoch(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out-a", 3, 0)
	mustBind(t, idx, "plant/out-b", 4, 0)

	if err := idx.Reset(9); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if _, err := idx.AliasOf("plant/out-a", 9); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf after Reset error = %v, want ErrTopicUnbound", err)
	}
	if _, err := idx.TopicOf(3, 9); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("TopicOf(3) after Reset error = %v, want ErrTopicUnbound", err)
	}
	stats := idx.Stats()
	if stats.Aliases != 0 || stats.Topics != 0 || stats.Epoch != 9 {
		t.Fatalf("Stats after Reset = %+v, want empty indexes at epoch 9", stats)
	}
	mustBind(t, idx, "plant/out-c", 5, 9)
	if err := idx.Bind("plant/out-d", 6, 0); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Bind with pre-Reset epoch error = %v, want ErrEpochMismatch", err)
	}
}

func TestSnapshotAndRestoreKeepBothIndexes(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out-a", 3, 0)
	mustBind(t, idx, "plant/out-b", 4, 0)
	data, err := idx.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	if err := idx.Reset(9); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	restored := newIndex(t, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if alias, err := restored.AliasOf("plant/out-a", 0); err != nil || alias != 3 {
		t.Fatalf("restored AliasOf(plant/out-a) = (%d, %v), want 3", alias, err)
	}
	if topic, err := restored.TopicOf(4, 0); err != nil || topic != "plant/out-b" {
		t.Fatalf("restored TopicOf(4) = (%q, %v), want plant/out-b", topic, err)
	}
	if stats := restored.Stats(); stats.Epoch != 0 || stats.Aliases != 2 {
		t.Fatalf("restored Stats = %+v, want epoch 0 with two aliases", stats)
	}
	mustBind(t, restored, "plant/out-c", 5, 0)
	if err := restored.Bind("plant/out-d", 6, 9); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Bind with epoch from before Restore error = %v, want ErrEpochMismatch", err)
	}
}

func TestRestoreRejectsTruncatedSnapshot(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out-a", 3, 0)
	data, err := idx.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) < 8 {
		t.Fatalf("snapshot payload unexpectedly short: %d bytes", len(data))
	}

	if err := idx.Restore(data[:len(data)/2]); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of truncated snapshot error = %v, want ErrInvalidSnapshot", err)
	}
	if alias, err := idx.AliasOf("plant/out-a", 0); err != nil || alias != 3 {
		t.Fatalf("AliasOf after rejected Restore = (%d, %v), want 3", alias, err)
	}
	if stats := idx.Stats(); stats.Aliases != 1 {
		t.Fatalf("Stats after rejected Restore = %+v, want the original alias", stats)
	}
}

func TestConcurrentRebindAndReadersStayConsistent(t *testing.T) {
	idx := newIndex(t, 8)
	mustBind(t, idx, "plant/out", 3, 0)

	const writers = 6
	const readers = 6
	const loops = 40
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := idx.Rebind("plant/out", 6, 0); err != nil {
				t.Errorf("concurrent Rebind failed: %v", err)
			}
		}()
	}
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				alias, err := idx.AliasOf("plant/out", 0)
				if err != nil {
					t.Errorf("AliasOf during rebind failed: %v", err)
					continue
				}
				if alias != 3 && alias != 6 {
					t.Errorf("AliasOf during rebind = %d, want 3 or 6", alias)
				}
				if topic, err := idx.TopicOf(6, 0); err != nil {
					if !errors.Is(err, impl.ErrTopicUnbound) {
						t.Errorf("TopicOf(6) during rebind error = %v", err)
					}
				} else if topic != "plant/out" {
					t.Errorf("TopicOf(6) = %q, want plant/out", topic)
				}
				if topic, err := idx.TopicOf(3, 0); err != nil {
					if !errors.Is(err, impl.ErrTopicUnbound) {
						t.Errorf("TopicOf(3) during rebind error = %v", err)
					}
				} else if topic != "plant/out" {
					t.Errorf("TopicOf(3) = %q, want plant/out", topic)
				}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	wg.Wait()

	alias, err := idx.AliasOf("plant/out", 0)
	if err != nil || alias != 6 {
		t.Fatalf("final AliasOf = (%d, %v), want 6", alias, err)
	}
	if _, err := idx.TopicOf(3, 0); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("final TopicOf(3) error = %v, want ErrTopicUnbound", err)
	}
	if stats := idx.Stats(); stats.Aliases != 1 {
		t.Fatalf("final Stats = %+v, want exactly one alias", stats)
	}
}
