package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-safety-net-04"
)

func newAliasGuard(t *testing.T, maxAlias int) *impl.MqttAliasDirectionGuard {
	t.Helper()
	guard := impl.NewMqttAliasDirectionGuard(maxAlias)
	if guard == nil {
		t.Fatal("NewMqttAliasDirectionGuard returned nil")
	}
	return guard
}

func guardEpoch(guard *impl.MqttAliasDirectionGuard) uint64 {
	return guard.Stats().Epoch
}

func mustBind(t *testing.T, guard *impl.MqttAliasDirectionGuard, dir impl.Direction, topic string, alias int, epoch uint64) {
	t.Helper()
	if err := guard.Bind(dir, topic, alias, epoch); err != nil {
		t.Fatalf("Bind(%v, %q, %d, %d) failed: %v", dir, topic, alias, epoch, err)
	}
}

func mustResolve(t *testing.T, guard *impl.MqttAliasDirectionGuard, dir impl.Direction, alias int, epoch uint64) string {
	t.Helper()
	topic, err := guard.Resolve(dir, alias, epoch)
	if err != nil {
		t.Fatalf("Resolve(%v, %d, %d) failed: %v", dir, alias, epoch, err)
	}
	return topic
}

func knownTopic(topic string, allowed []string) bool {
	for _, candidate := range allowed {
		if candidate == topic {
			return true
		}
	}
	return false
}

func TestDirectionsListsExactlyInboundAndOutbound(t *testing.T) {
	guard := newAliasGuard(t, 16)
	dirs := guard.Directions()
	if len(dirs) != 2 {
		t.Fatalf("Directions() returned %d directions, want 2", len(dirs))
	}
	seen := make(map[impl.Direction]bool, len(dirs))
	for _, dir := range dirs {
		seen[dir] = true
	}
	if !seen[impl.DirectionInbound] {
		t.Fatalf("Directions() = %v, want inbound among them", dirs)
	}
	if !seen[impl.DirectionOutbound] {
		t.Fatalf("Directions() = %v, want outbound among them", dirs)
	}
	stats := guard.Stats()
	if stats.InboundBindings != 0 || stats.OutboundBindings != 0 {
		t.Fatalf("Stats() on a fresh guard = %+v, want no bindings", stats)
	}
}

func TestBindResolveAliasOfAndTopicOf(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	mustBind(t, guard, impl.DirectionInbound, "sensors/alpha", 7, epoch)

	if topic := mustResolve(t, guard, impl.DirectionInbound, 7, epoch); topic != "sensors/alpha" {
		t.Fatalf("Resolve(inbound, 7) = %q, want %q", topic, "sensors/alpha")
	}
	alias, err := guard.AliasOf(impl.DirectionInbound, "sensors/alpha", epoch)
	if err != nil {
		t.Fatalf("AliasOf(inbound, sensors/alpha) failed: %v", err)
	}
	if alias != 7 {
		t.Fatalf("AliasOf(inbound, sensors/alpha) = %d, want 7", alias)
	}
	topic, err := guard.TopicOf(impl.DirectionInbound, 7)
	if err != nil {
		t.Fatalf("TopicOf(inbound, 7) failed: %v", err)
	}
	if topic != "sensors/alpha" {
		t.Fatalf("TopicOf(inbound, 7) = %q, want %q", topic, "sensors/alpha")
	}
	stats := guard.Stats()
	if stats.InboundBindings != 1 || stats.OutboundBindings != 0 {
		t.Fatalf("Stats() = %+v, want exactly one inbound binding", stats)
	}
}

func TestBindRejectsZeroAndNegativeAlias(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	if err := guard.Bind(impl.DirectionInbound, "sensors/alpha", 0, epoch); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("Bind(inbound, alias 0) = %v, want ErrAliasZero", err)
	}
	if err := guard.Bind(impl.DirectionOutbound, "sensors/beta", -2, epoch); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("Bind(outbound, alias -2) = %v, want ErrAliasZero", err)
	}
	if _, err := guard.Resolve(impl.DirectionInbound, 0, epoch); !errors.Is(err, impl.ErrAliasZero) {
		t.Fatalf("Resolve(inbound, 0) = %v, want ErrAliasZero", err)
	}
	if stats := guard.Stats(); stats.InboundBindings != 0 || stats.OutboundBindings != 0 {
		t.Fatalf("Stats() after rejected aliases = %+v, want no bindings", stats)
	}
}

func TestAliasAboveTheLimitIsRejected(t *testing.T) {
	guard := newAliasGuard(t, 8)
	epoch := guardEpoch(guard)
	if err := guard.Bind(impl.DirectionInbound, "sensors/alpha", 9, epoch); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("Bind(inbound, alias 9, limit 8) = %v, want ErrAliasOutOfRange", err)
	}
	if _, err := guard.Resolve(impl.DirectionInbound, 9, epoch); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("Resolve(inbound, 9) = %v, want ErrAliasOutOfRange", err)
	}
	if _, err := guard.TopicOf(impl.DirectionOutbound, 9); !errors.Is(err, impl.ErrAliasOutOfRange) {
		t.Fatalf("TopicOf(outbound, 9) = %v, want ErrAliasOutOfRange", err)
	}
	if _, err := guard.Resolve(impl.DirectionInbound, 8, epoch); !errors.Is(err, impl.ErrAliasUnbound) {
		t.Fatalf("Resolve(inbound, 8) = %v, want ErrAliasUnbound", err)
	}
	if stats := guard.Stats(); stats.InboundBindings != 0 || stats.OutboundBindings != 0 {
		t.Fatalf("Stats() after out-of-range work = %+v, want no bindings", stats)
	}
}

func TestAliasTakenKeepsOriginalBinding(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	mustBind(t, guard, impl.DirectionInbound, "sensors/first", 4, epoch)

	if err := guard.Bind(impl.DirectionInbound, "sensors/second", 4, epoch); !errors.Is(err, impl.ErrAliasTaken) {
		t.Fatalf("Bind(inbound, sensors/second, 4) = %v, want ErrAliasTaken", err)
	}
	if topic := mustResolve(t, guard, impl.DirectionInbound, 4, epoch); topic != "sensors/first" {
		t.Fatalf("Resolve(inbound, 4) = %q, want the original %q", topic, "sensors/first")
	}
	if _, err := guard.AliasOf(impl.DirectionInbound, "sensors/second", epoch); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(inbound, sensors/second) = %v, want ErrTopicUnbound", err)
	}
	if stats := guard.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats() after a rejected Bind = %+v, want one inbound binding", stats)
	}
}

func TestSwapReleasesOldTopicAndBindsNew(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	mustBind(t, guard, impl.DirectionInbound, "sensors/first", 4, epoch)

	if err := guard.Swap(impl.DirectionInbound, 4, "sensors/second", epoch); err != nil {
		t.Fatalf("Swap(inbound, 4, sensors/second) failed: %v", err)
	}
	if topic := mustResolve(t, guard, impl.DirectionInbound, 4, epoch); topic != "sensors/second" {
		t.Fatalf("Resolve(inbound, 4) after Swap = %q, want %q", topic, "sensors/second")
	}
	alias, err := guard.AliasOf(impl.DirectionInbound, "sensors/second", epoch)
	if err != nil || alias != 4 {
		t.Fatalf("AliasOf(inbound, sensors/second) = (%d, %v), want (4, nil)", alias, err)
	}
	if _, err := guard.AliasOf(impl.DirectionInbound, "sensors/first", epoch); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(inbound, sensors/first) after Swap = %v, want ErrTopicUnbound", err)
	}
	if topic, err := guard.TopicOf(impl.DirectionInbound, 4); err != nil || topic != "sensors/second" {
		t.Fatalf("TopicOf(inbound, 4) after Swap = (%q, %v), want (sensors/second, nil)", topic, err)
	}
	if err := guard.Swap(impl.DirectionInbound, 5, "sensors/third", epoch); !errors.Is(err, impl.ErrAliasUnbound) {
		t.Fatalf("Swap(inbound, unbound alias 5) = %v, want ErrAliasUnbound", err)
	}
	if stats := guard.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats() after Swap = %+v, want one inbound binding", stats)
	}
}

func TestUnbindReleasesBothIndexes(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	mustBind(t, guard, impl.DirectionInbound, "sensors/first", 4, epoch)
	mustBind(t, guard, impl.DirectionInbound, "sensors/second", 5, epoch)

	if err := guard.Unbind(impl.DirectionInbound, "sensors/first", epoch); err != nil {
		t.Fatalf("Unbind(inbound, sensors/first) failed: %v", err)
	}
	if _, err := guard.Resolve(impl.DirectionInbound, 4, epoch); !errors.Is(err, impl.ErrAliasUnbound) {
		t.Fatalf("Resolve(inbound, 4) after Unbind = %v, want ErrAliasUnbound", err)
	}
	if _, err := guard.AliasOf(impl.DirectionInbound, "sensors/first", epoch); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(inbound, sensors/first) after Unbind = %v, want ErrTopicUnbound", err)
	}
	if topic := mustResolve(t, guard, impl.DirectionInbound, 5, epoch); topic != "sensors/second" {
		t.Fatalf("Resolve(inbound, 5) after Unbind = %q, want %q", topic, "sensors/second")
	}
	if err := guard.Unbind(impl.DirectionInbound, "sensors/first", epoch); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("repeated Unbind(inbound, sensors/first) = %v, want ErrTopicUnbound", err)
	}
	if stats := guard.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats() after Unbind = %+v, want one inbound binding", stats)
	}
}

func TestResolveAndAliasOfReportUnboundEntries(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	if _, err := guard.Resolve(impl.DirectionInbound, 6, epoch); !errors.Is(err, impl.ErrAliasUnbound) {
		t.Fatalf("Resolve(inbound, 6) = %v, want ErrAliasUnbound", err)
	}
	if _, err := guard.AliasOf(impl.DirectionInbound, "sensors/missing", epoch); !errors.Is(err, impl.ErrTopicUnbound) {
		t.Fatalf("AliasOf(inbound, sensors/missing) = %v, want ErrTopicUnbound", err)
	}
	if _, err := guard.TopicOf(impl.DirectionInbound, 6); !errors.Is(err, impl.ErrAliasUnbound) {
		t.Fatalf("TopicOf(inbound, 6) = %v, want ErrAliasUnbound", err)
	}
}

func TestInvalidDirectionRejectedBeforeAnyTableChange(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	mustBind(t, guard, impl.DirectionInbound, "sensors/alpha", 4, epoch)
	before := guard.Stats()

	invalid := impl.Direction(99)
	if err := guard.Bind(invalid, "sensors/beta", 5, epoch); !errors.Is(err, impl.ErrDirectionInvalid) {
		t.Fatalf("Bind with an invalid direction = %v, want ErrDirectionInvalid", err)
	}
	if err := guard.Unbind(invalid, "sensors/alpha", epoch); !errors.Is(err, impl.ErrDirectionInvalid) {
		t.Fatalf("Unbind with an invalid direction = %v, want ErrDirectionInvalid", err)
	}
	if _, err := guard.Resolve(invalid, 4, epoch); !errors.Is(err, impl.ErrDirectionInvalid) {
		t.Fatalf("Resolve with an invalid direction = %v, want ErrDirectionInvalid", err)
	}
	if _, err := guard.AliasOf(invalid, "sensors/alpha", epoch); !errors.Is(err, impl.ErrDirectionInvalid) {
		t.Fatalf("AliasOf with an invalid direction = %v, want ErrDirectionInvalid", err)
	}
	if _, err := guard.TopicOf(invalid, 4); !errors.Is(err, impl.ErrDirectionInvalid) {
		t.Fatalf("TopicOf with an invalid direction = %v, want ErrDirectionInvalid", err)
	}
	if err := guard.Swap(invalid, 4, "sensors/gamma", epoch); !errors.Is(err, impl.ErrDirectionInvalid) {
		t.Fatalf("Swap with an invalid direction = %v, want ErrDirectionInvalid", err)
	}
	if _, err := guard.Resolve(impl.Direction(-1), 4, epoch); !errors.Is(err, impl.ErrDirectionInvalid) {
		t.Fatalf("Resolve with a negative direction = %v, want ErrDirectionInvalid", err)
	}

	if topic := mustResolve(t, guard, impl.DirectionInbound, 4, epoch); topic != "sensors/alpha" {
		t.Fatalf("Resolve(inbound, 4) after invalid directions = %q, want %q", topic, "sensors/alpha")
	}
	after := guard.Stats()
	if after.InboundBindings != before.InboundBindings || after.OutboundBindings != before.OutboundBindings {
		t.Fatalf("binding counts after invalid directions = %d/%d, want %d/%d",
			after.InboundBindings, after.OutboundBindings, before.InboundBindings, before.OutboundBindings)
	}
	if after.IsolationAudits != before.IsolationAudits+7 {
		t.Fatalf("IsolationAudits = %d, want %d after seven rejected directions",
			after.IsolationAudits, before.IsolationAudits+7)
	}
}

func TestEpochMismatchLeavesBothIndexesUntouched(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	mustBind(t, guard, impl.DirectionInbound, "sensors/alpha", 4, epoch)
	stale := epoch + 1

	if err := guard.Bind(impl.DirectionInbound, "sensors/beta", 5, stale); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Bind with a stale epoch = %v, want ErrEpochMismatch", err)
	}
	if err := guard.Unbind(impl.DirectionInbound, "sensors/alpha", stale); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Unbind with a stale epoch = %v, want ErrEpochMismatch", err)
	}
	if err := guard.Swap(impl.DirectionInbound, 4, "sensors/gamma", stale); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Swap with a stale epoch = %v, want ErrEpochMismatch", err)
	}
	if _, err := guard.Resolve(impl.DirectionInbound, 4, stale); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Resolve with a stale epoch = %v, want ErrEpochMismatch", err)
	}
	if _, err := guard.AliasOf(impl.DirectionInbound, "sensors/alpha", stale); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("AliasOf with a stale epoch = %v, want ErrEpochMismatch", err)
	}

	if topic := mustResolve(t, guard, impl.DirectionInbound, 4, epoch); topic != "sensors/alpha" {
		t.Fatalf("Resolve(inbound, 4) at the current epoch = %q, want %q", topic, "sensors/alpha")
	}
	alias, err := guard.AliasOf(impl.DirectionInbound, "sensors/alpha", epoch)
	if err != nil || alias != 4 {
		t.Fatalf("AliasOf(inbound, sensors/alpha) at the current epoch = (%d, %v), want (4, nil)", alias, err)
	}
	if stats := guard.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats() after stale epochs = %+v, want one inbound binding", stats)
	}
}

func TestRepeatedBindIsIdempotent(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	mustBind(t, guard, impl.DirectionInbound, "sensors/alpha", 4, epoch)
	before := guard.Stats()

	if err := guard.Bind(impl.DirectionInbound, "sensors/alpha", 4, epoch); err != nil {
		t.Fatalf("repeated Bind(inbound, sensors/alpha, 4) failed: %v", err)
	}
	after := guard.Stats()
	if after.InboundBindings != before.InboundBindings || after.InboundGeneration != before.InboundGeneration {
		t.Fatalf("Stats() after a repeated Bind = %+v, want %+v", after, before)
	}
	if topic := mustResolve(t, guard, impl.DirectionInbound, 4, epoch); topic != "sensors/alpha" {
		t.Fatalf("Resolve(inbound, 4) after a repeated Bind = %q, want %q", topic, "sensors/alpha")
	}
}

func TestSwapStaysAtomicForConcurrentReaders(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	topics := []string{"sensors/a", "sensors/b", "sensors/c"}
	mustBind(t, guard, impl.DirectionInbound, topics[0], 4, epoch)

	const writers = 2
	const readers = 6
	const rounds = 30

	start := make(chan struct{})
	errs := make(chan string, writers+readers)
	var wg sync.WaitGroup

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			<-start
			for i := 0; i < rounds; i++ {
				next := topics[(offset+i+1)%len(topics)]
				if err := guard.Swap(impl.DirectionInbound, 4, next, epoch); err != nil {
					errs <- fmt.Sprintf("concurrent Swap failed: %v", err)
					return
				}
			}
		}(w)
	}
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < rounds; i++ {
				topic, err := guard.Resolve(impl.DirectionInbound, 4, epoch)
				if err != nil {
					errs <- fmt.Sprintf("concurrent Resolve failed: %v", err)
					return
				}
				if !knownTopic(topic, topics) {
					errs <- fmt.Sprintf("concurrent Resolve returned %q, want one of %v", topic, topics)
					return
				}
			}
		}()
	}

	close(start)
	wg.Wait()
	close(errs)
	for message := range errs {
		t.Fatal(message)
	}

	finalTopic := mustResolve(t, guard, impl.DirectionInbound, 4, epoch)
	if !knownTopic(finalTopic, topics) {
		t.Fatalf("final Resolve(inbound, 4) = %q, want one of %v", finalTopic, topics)
	}
	alias, err := guard.AliasOf(impl.DirectionInbound, finalTopic, epoch)
	if err != nil || alias != 4 {
		t.Fatalf("AliasOf(inbound, %q) = (%d, %v), want (4, nil)", finalTopic, alias, err)
	}
	for _, topic := range topics {
		if topic == finalTopic {
			continue
		}
		if _, err := guard.AliasOf(impl.DirectionInbound, topic, epoch); !errors.Is(err, impl.ErrTopicUnbound) {
			t.Fatalf("AliasOf(inbound, %q) after concurrent swaps = %v, want ErrTopicUnbound", topic, err)
		}
	}
	if stats := guard.Stats(); stats.InboundBindings != 1 {
		t.Fatalf("Stats() after concurrent swaps = %+v, want one inbound binding", stats)
	}
}

func TestBothDirectionsAdvanceInParallel(t *testing.T) {
	guard := newAliasGuard(t, 32)
	epoch := guardEpoch(guard)
	inboundTopics := []string{"in/zero", "in/one", "in/two"}
	outboundTopics := []string{"out/zero", "out/one", "out/two"}
	mustBind(t, guard, impl.DirectionInbound, inboundTopics[0], 11, epoch)
	mustBind(t, guard, impl.DirectionOutbound, outboundTopics[0], 21, epoch)

	const rounds = 40
	const readers = 4

	start := make(chan struct{})
	errs := make(chan string, 2+readers)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < rounds; i++ {
			if err := guard.Swap(impl.DirectionInbound, 11, inboundTopics[i%len(inboundTopics)], epoch); err != nil {
				errs <- fmt.Sprintf("inbound Swap failed: %v", err)
				return
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < rounds; i++ {
			if err := guard.Swap(impl.DirectionOutbound, 21, outboundTopics[i%len(outboundTopics)], epoch); err != nil {
				errs <- fmt.Sprintf("outbound Swap failed: %v", err)
				return
			}
		}
	}()
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < rounds; i++ {
				inboundTopic, err := guard.Resolve(impl.DirectionInbound, 11, epoch)
				if err != nil {
					errs <- fmt.Sprintf("inbound Resolve failed: %v", err)
					return
				}
				if !knownTopic(inboundTopic, inboundTopics) {
					errs <- fmt.Sprintf("inbound Resolve returned %q, want one of %v", inboundTopic, inboundTopics)
					return
				}
				outboundTopic, err := guard.Resolve(impl.DirectionOutbound, 21, epoch)
				if err != nil {
					errs <- fmt.Sprintf("outbound Resolve failed: %v", err)
					return
				}
				if !knownTopic(outboundTopic, outboundTopics) {
					errs <- fmt.Sprintf("outbound Resolve returned %q, want one of %v", outboundTopic, outboundTopics)
					return
				}
			}
		}()
	}

	close(start)
	wg.Wait()
	close(errs)
	for message := range errs {
		t.Fatal(message)
	}

	inboundTopic := mustResolve(t, guard, impl.DirectionInbound, 11, epoch)
	if !knownTopic(inboundTopic, inboundTopics) {
		t.Fatalf("final inbound Resolve = %q, want one of %v", inboundTopic, inboundTopics)
	}
	outboundTopic := mustResolve(t, guard, impl.DirectionOutbound, 21, epoch)
	if !knownTopic(outboundTopic, outboundTopics) {
		t.Fatalf("final outbound Resolve = %q, want one of %v", outboundTopic, outboundTopics)
	}
	stats := guard.Stats()
	if stats.InboundBindings != 1 || stats.OutboundBindings != 1 {
		t.Fatalf("Stats() after parallel work = %+v, want one binding per direction", stats)
	}
}

func TestSnapshotRestoreKeepsGenerationsAndFence(t *testing.T) {
	guard := newAliasGuard(t, 32)
	epoch := guardEpoch(guard)
	mustBind(t, guard, impl.DirectionInbound, "in/alpha", 3, epoch)
	mustBind(t, guard, impl.DirectionOutbound, "out/alpha", 9, epoch)
	mustBind(t, guard, impl.DirectionInbound, "in/beta", 5, epoch)
	if err := guard.Swap(impl.DirectionInbound, 3, "in/gamma", epoch); err != nil {
		t.Fatalf("Swap(inbound, 3, in/gamma) failed: %v", err)
	}
	before := guard.Stats()

	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot() returned an empty payload")
	}

	restored := newAliasGuard(t, 32)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	after := restored.Stats()
	if after.InboundBindings != before.InboundBindings || after.OutboundBindings != before.OutboundBindings {
		t.Fatalf("restored binding counts = %d/%d, want %d/%d",
			after.InboundBindings, after.OutboundBindings, before.InboundBindings, before.OutboundBindings)
	}
	if after.InboundGeneration != before.InboundGeneration || after.OutboundGeneration != before.OutboundGeneration {
		t.Fatalf("restored generations = %d/%d, want %d/%d",
			after.InboundGeneration, after.OutboundGeneration, before.InboundGeneration, before.OutboundGeneration)
	}
	if after.Epoch == before.Epoch {
		t.Fatalf("restored epoch = %d, want a fence newer than %d", after.Epoch, before.Epoch)
	}

	if topic := mustResolve(t, restored, impl.DirectionInbound, 3, after.Epoch); topic != "in/gamma" {
		t.Fatalf("restored Resolve(inbound, 3) = %q, want %q", topic, "in/gamma")
	}
	if topic := mustResolve(t, restored, impl.DirectionInbound, 5, after.Epoch); topic != "in/beta" {
		t.Fatalf("restored Resolve(inbound, 5) = %q, want %q", topic, "in/beta")
	}
	alias, err := restored.AliasOf(impl.DirectionOutbound, "out/alpha", after.Epoch)
	if err != nil || alias != 9 {
		t.Fatalf("restored AliasOf(outbound, out/alpha) = (%d, %v), want (9, nil)", alias, err)
	}
	if _, err := restored.Resolve(impl.DirectionInbound, 3, before.Epoch); !errors.Is(err, impl.ErrEpochMismatch) {
		t.Fatalf("Resolve with the pre-restore epoch = %v, want ErrEpochMismatch", err)
	}
	if err := restored.Swap(impl.DirectionOutbound, 9, "out/beta", after.Epoch); err != nil {
		t.Fatalf("Swap(outbound, 9, out/beta) after Restore failed: %v", err)
	}
	if topic := mustResolve(t, restored, impl.DirectionOutbound, 9, after.Epoch); topic != "out/beta" {
		t.Fatalf("Resolve(outbound, 9) after restored Swap = %q, want %q", topic, "out/beta")
	}
}

func TestRestoreRejectsMalformedDataAndKeepsState(t *testing.T) {
	guard := newAliasGuard(t, 16)
	epoch := guardEpoch(guard)
	mustBind(t, guard, impl.DirectionInbound, "in/keep", 3, epoch)
	mustBind(t, guard, impl.DirectionOutbound, "out/keep", 9, epoch)

	payloads := [][]byte{
		nil,
		{},
		[]byte("{not-json"),
		[]byte(`{"version":999,"epoch":1,"inbound":{"generation":0,"entries":[]},"outbound":{"generation":0,"entries":[]}}`),
		[]byte(`{"version":1,"epoch":1,"inbound":{"generation":0,"entries":[]}}`),
	}
	for index, payload := range payloads {
		if err := guard.Restore(payload); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore of malformed payload %d = %v, want ErrInvalidSnapshot", index, err)
		}
	}

	if topic := mustResolve(t, guard, impl.DirectionInbound, 3, epoch); topic != "in/keep" {
		t.Fatalf("Resolve(inbound, 3) after rejected Restores = %q, want %q", topic, "in/keep")
	}
	if topic := mustResolve(t, guard, impl.DirectionOutbound, 9, epoch); topic != "out/keep" {
		t.Fatalf("Resolve(outbound, 9) after rejected Restores = %q, want %q", topic, "out/keep")
	}
	if stats := guard.Stats(); stats.InboundBindings != 1 || stats.OutboundBindings != 1 {
		t.Fatalf("Stats() after rejected Restores = %+v, want one binding per direction", stats)
	}

	data, err := guard.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	fresh := newAliasGuard(t, 16)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore of a valid snapshot failed: %v", err)
	}
	freshEpoch := guardEpoch(fresh)
	if freshEpoch == epoch {
		t.Fatalf("restored guard reports the old epoch %d, want a newer fence", freshEpoch)
	}
	if topic := mustResolve(t, fresh, impl.DirectionInbound, 3, freshEpoch); topic != "in/keep" {
		t.Fatalf("restored Resolve(inbound, 3) = %q, want %q", topic, "in/keep")
	}
}
