package task

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"sort"
	"sync"
	"sync/atomic"
)

var (
	// ErrDirectionInvalid reports a direction other than inbound or outbound.
	// Direction validation runs before any table read or write.
	ErrDirectionInvalid = errors.New("alias direction is invalid")
	// ErrAliasZero reports an alias number of zero or below.
	ErrAliasZero = errors.New("alias number must be positive")
	// ErrAliasOutOfRange reports an alias number above the limit given to the
	// constructor.
	ErrAliasOutOfRange = errors.New("alias number is outside the configured range")
	// ErrAliasTaken reports an alias already bound to a different topic in the
	// same direction.
	ErrAliasTaken = errors.New("alias is already bound to another topic")
	// ErrAliasUnbound reports a direction-local alias with no binding.
	ErrAliasUnbound = errors.New("alias is not bound in this direction")
	// ErrTopicUnbound reports a direction-local topic with no alias.
	ErrTopicUnbound = errors.New("topic has no alias in this direction")
	// ErrEpochMismatch reports an epoch that differs from the guard's current
	// fence value.
	ErrEpochMismatch = errors.New("epoch does not match the current fence")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored as a
	// whole.
	ErrInvalidSnapshot = errors.New("invalid alias snapshot")
)

// Direction selects one of the two independent alias tables.
type Direction int

const (
	// DirectionInbound selects the alias table used for received messages.
	DirectionInbound Direction = iota + 1
	// DirectionOutbound selects the alias table used for sent messages.
	DirectionOutbound
)

// AliasDirectionStats is a point-in-time summary of one guard.
type AliasDirectionStats struct {
	// InboundBindings is the number of aliases bound in the inbound table.
	InboundBindings int
	// OutboundBindings is the number of aliases bound in the outbound table.
	OutboundBindings int
	// InboundGeneration counts committed changes to the inbound table.
	InboundGeneration uint64
	// OutboundGeneration counts committed changes to the outbound table.
	OutboundGeneration uint64
	// Epoch is the fence value that writes and queries must carry.
	Epoch uint64
	// IsolationAudits counts calls rejected at the direction boundary.
	IsolationAudits int
}

// MqttAliasDirectionGuard keeps one alias table for inbound traffic and one for
// outbound traffic.
type MqttAliasDirectionGuard struct {
	maxAlias int
	inbound  *aliasTable
	outbound *aliasTable
	epoch    atomic.Uint64
	audits   atomic.Int64
}

// aliasTable is one direction-local table with its own lock so the two
// directions never wait on each other.
type aliasTable struct {
	mu           sync.RWMutex
	aliasToTopic map[int]string
	topicToAlias map[string]int
	generation   uint64
}

func newAliasTable() *aliasTable {
	return &aliasTable{
		aliasToTopic: make(map[int]string),
		topicToAlias: make(map[string]int),
	}
}

// NewMqttAliasDirectionGuard creates a guard whose alias numbers run from 1 to
// maxAlias.
func NewMqttAliasDirectionGuard(maxAlias int) *MqttAliasDirectionGuard {
	return &MqttAliasDirectionGuard{
		maxAlias: maxAlias,
		inbound:  newAliasTable(),
		outbound: newAliasTable(),
	}
}

// table selects the direction-local table, rejecting unknown directions
// before any index is touched.
func (g *MqttAliasDirectionGuard) table(dir Direction) (*aliasTable, error) {
	switch dir {
	case DirectionInbound:
		return g.inbound, nil
	case DirectionOutbound:
		return g.outbound, nil
	}
	g.audits.Add(1)
	return nil, ErrDirectionInvalid
}

func (g *MqttAliasDirectionGuard) checkAlias(alias int) error {
	if alias <= 0 {
		return ErrAliasZero
	}
	if alias > g.maxAlias {
		return ErrAliasOutOfRange
	}
	return nil
}

func (g *MqttAliasDirectionGuard) checkEpoch(epoch uint64) error {
	if epoch != g.epoch.Load() {
		return ErrEpochMismatch
	}
	return nil
}

// Bind binds topic to alias in the chosen direction.
func (g *MqttAliasDirectionGuard) Bind(dir Direction, topic string, alias int, epoch uint64) error {
	tbl, err := g.table(dir)
	if err != nil {
		return err
	}
	if err := g.checkAlias(alias); err != nil {
		return err
	}
	if err := g.checkEpoch(epoch); err != nil {
		return err
	}
	tbl.mu.Lock()
	defer tbl.mu.Unlock()
	if current, ok := tbl.aliasToTopic[alias]; ok {
		if current == topic {
			return nil
		}
		return ErrAliasTaken
	}
	if _, ok := tbl.topicToAlias[topic]; ok {
		return ErrAliasTaken
	}
	tbl.aliasToTopic[alias] = topic
	tbl.topicToAlias[topic] = alias
	tbl.generation++
	return nil
}

// Unbind removes the binding of topic in the chosen direction.
func (g *MqttAliasDirectionGuard) Unbind(dir Direction, topic string, epoch uint64) error {
	tbl, err := g.table(dir)
	if err != nil {
		return err
	}
	if err := g.checkEpoch(epoch); err != nil {
		return err
	}
	tbl.mu.Lock()
	defer tbl.mu.Unlock()
	alias, ok := tbl.topicToAlias[topic]
	if !ok {
		return ErrTopicUnbound
	}
	delete(tbl.topicToAlias, topic)
	delete(tbl.aliasToTopic, alias)
	tbl.generation++
	return nil
}

// Resolve returns the topic bound to alias in the chosen direction.
func (g *MqttAliasDirectionGuard) Resolve(dir Direction, alias int, epoch uint64) (string, error) {
	tbl, err := g.table(dir)
	if err != nil {
		return "", err
	}
	if err := g.checkAlias(alias); err != nil {
		return "", err
	}
	if err := g.checkEpoch(epoch); err != nil {
		return "", err
	}
	tbl.mu.RLock()
	defer tbl.mu.RUnlock()
	topic, ok := tbl.aliasToTopic[alias]
	if !ok {
		return "", ErrAliasUnbound
	}
	return topic, nil
}

// AliasOf returns the alias bound to topic in the chosen direction.
func (g *MqttAliasDirectionGuard) AliasOf(dir Direction, topic string, epoch uint64) (int, error) {
	tbl, err := g.table(dir)
	if err != nil {
		return 0, err
	}
	if err := g.checkEpoch(epoch); err != nil {
		return 0, err
	}
	tbl.mu.RLock()
	defer tbl.mu.RUnlock()
	alias, ok := tbl.topicToAlias[topic]
	if !ok {
		return 0, ErrTopicUnbound
	}
	return alias, nil
}

// TopicOf returns the topic bound to alias in the chosen direction.
func (g *MqttAliasDirectionGuard) TopicOf(dir Direction, alias int) (string, error) {
	tbl, err := g.table(dir)
	if err != nil {
		return "", err
	}
	if err := g.checkAlias(alias); err != nil {
		return "", err
	}
	tbl.mu.RLock()
	defer tbl.mu.RUnlock()
	topic, ok := tbl.aliasToTopic[alias]
	if !ok {
		return "", ErrAliasUnbound
	}
	return topic, nil
}

// Swap moves alias to newTopic in one step inside the chosen direction.
func (g *MqttAliasDirectionGuard) Swap(dir Direction, alias int, newTopic string, epoch uint64) error {
	tbl, err := g.table(dir)
	if err != nil {
		return err
	}
	if err := g.checkAlias(alias); err != nil {
		return err
	}
	if err := g.checkEpoch(epoch); err != nil {
		return err
	}
	tbl.mu.Lock()
	defer tbl.mu.Unlock()
	oldTopic, ok := tbl.aliasToTopic[alias]
	if !ok {
		return ErrAliasUnbound
	}
	if oldTopic == newTopic {
		return nil
	}
	if _, ok := tbl.topicToAlias[newTopic]; ok {
		return ErrAliasTaken
	}
	delete(tbl.topicToAlias, oldTopic)
	tbl.aliasToTopic[alias] = newTopic
	tbl.topicToAlias[newTopic] = alias
	tbl.generation++
	return nil
}

// Directions lists the supported directions.
func (g *MqttAliasDirectionGuard) Directions() []Direction {
	return []Direction{DirectionInbound, DirectionOutbound}
}

// Stats summarizes both tables.
func (g *MqttAliasDirectionGuard) Stats() AliasDirectionStats {
	g.inbound.mu.RLock()
	inboundBindings := len(g.inbound.aliasToTopic)
	inboundGeneration := g.inbound.generation
	g.inbound.mu.RUnlock()
	g.outbound.mu.RLock()
	outboundBindings := len(g.outbound.aliasToTopic)
	outboundGeneration := g.outbound.generation
	g.outbound.mu.RUnlock()
	return AliasDirectionStats{
		InboundBindings:    inboundBindings,
		OutboundBindings:   outboundBindings,
		InboundGeneration:  inboundGeneration,
		OutboundGeneration: outboundGeneration,
		Epoch:              g.epoch.Load(),
		IsolationAudits:    int(g.audits.Load()),
	}
}

const snapshotVersion = 1

type snapshotEntry struct {
	Alias int    `json:"alias"`
	Topic string `json:"topic"`
}

type snapshotTable struct {
	Generation uint64          `json:"generation"`
	Entries    []snapshotEntry `json:"entries"`
	Checksum   uint64          `json:"checksum"`
}

type snapshot struct {
	Version  int            `json:"version"`
	Epoch    uint64         `json:"epoch"`
	Inbound  *snapshotTable `json:"inbound"`
	Outbound *snapshotTable `json:"outbound"`
}

func tableChecksum(generation uint64, entries []snapshotEntry) uint64 {
	hash := fnv.New64a()
	var buf [8]byte
	putUint64 := func(value uint64) {
		for i := 0; i < 8; i++ {
			buf[i] = byte(value >> (8 * i))
		}
		hash.Write(buf[:])
	}
	putUint64(generation)
	putUint64(uint64(len(entries)))
	for _, entry := range entries {
		putUint64(uint64(int64(entry.Alias)))
		hash.Write([]byte(entry.Topic))
		hash.Write([]byte{0})
	}
	return hash.Sum64()
}

func snapshotTableOf(tbl *aliasTable) *snapshotTable {
	tbl.mu.RLock()
	defer tbl.mu.RUnlock()
	entries := make([]snapshotEntry, 0, len(tbl.aliasToTopic))
	for alias, topic := range tbl.aliasToTopic {
		entries = append(entries, snapshotEntry{Alias: alias, Topic: topic})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Alias < entries[j].Alias })
	return &snapshotTable{
		Generation: tbl.generation,
		Entries:    entries,
		Checksum:   tableChecksum(tbl.generation, entries),
	}
}

// validate checks one decoded table against this guard's limits and its own
// checksum, and builds fresh indexes from it.
func (g *MqttAliasDirectionGuard) validate(tbl *snapshotTable) (*aliasTable, error) {
	if tbl == nil {
		return nil, ErrInvalidSnapshot
	}
	if tbl.Checksum != tableChecksum(tbl.Generation, tbl.Entries) {
		return nil, ErrInvalidSnapshot
	}
	fresh := newAliasTable()
	fresh.generation = tbl.Generation
	for _, entry := range tbl.Entries {
		if entry.Alias <= 0 || entry.Alias > g.maxAlias || entry.Topic == "" {
			return nil, ErrInvalidSnapshot
		}
		if _, dup := fresh.aliasToTopic[entry.Alias]; dup {
			return nil, ErrInvalidSnapshot
		}
		if _, dup := fresh.topicToAlias[entry.Topic]; dup {
			return nil, ErrInvalidSnapshot
		}
		fresh.aliasToTopic[entry.Alias] = entry.Topic
		fresh.topicToAlias[entry.Topic] = entry.Alias
	}
	return fresh, nil
}

// Snapshot serializes both tables, the epoch and the per-table generations.
func (g *MqttAliasDirectionGuard) Snapshot() ([]byte, error) {
	payload := snapshot{
		Version:  snapshotVersion,
		Epoch:    g.epoch.Load(),
		Inbound:  snapshotTableOf(g.inbound),
		Outbound: snapshotTableOf(g.outbound),
	}
	return json.Marshal(payload)
}

// Restore replaces the guard state with a snapshot.
func (g *MqttAliasDirectionGuard) Restore(data []byte) error {
	var payload snapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	inbound, err := g.validate(payload.Inbound)
	if err != nil {
		return err
	}
	outbound, err := g.validate(payload.Outbound)
	if err != nil {
		return err
	}
	g.inbound.mu.Lock()
	g.inbound.aliasToTopic = inbound.aliasToTopic
	g.inbound.topicToAlias = inbound.topicToAlias
	g.inbound.generation = inbound.generation
	g.inbound.mu.Unlock()
	g.outbound.mu.Lock()
	g.outbound.aliasToTopic = outbound.aliasToTopic
	g.outbound.topicToAlias = outbound.topicToAlias
	g.outbound.generation = outbound.generation
	g.outbound.mu.Unlock()
	for {
		current := g.epoch.Load()
		next := current + 1
		if payload.Epoch >= next {
			next = payload.Epoch + 1
		}
		if g.epoch.CompareAndSwap(current, next) {
			break
		}
	}
	return nil
}
