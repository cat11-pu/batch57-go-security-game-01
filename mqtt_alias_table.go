package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	// ErrAliasOutOfRange reports an alias outside the configured alias range.
	ErrAliasOutOfRange = errors.New("alias out of range")
	// ErrAliasZero reports the reserved alias zero.
	ErrAliasZero = errors.New("alias must be non-zero")
	// ErrAliasUnbound reports an alias that is not bound on the current
	// connection generation.
	ErrAliasUnbound = errors.New("alias not bound on this connection")
	// ErrTopicEmpty reports an empty topic name.
	ErrTopicEmpty = errors.New("topic must not be empty")
	// ErrEpochMismatch reports a binding, lookup or restore that targets a
	// connection generation other than the current one.
	ErrEpochMismatch = errors.New("connection epoch mismatch")
	// ErrAliasLimit reports a binding that would exceed the table limit.
	ErrAliasLimit = errors.New("alias table limit reached")
	// ErrInvalidSnapshot reports malformed or inconsistent snapshot data.
	ErrInvalidSnapshot = errors.New("invalid alias table snapshot")
)

const (
	aliasSnapshotVersion = 1
	aliasIdleWindow      = int64(0)
)

// Direction selects one of the two per-connection alias tables.
type Direction int

const (
	// DirectionInbound is the table used for inbound publications.
	DirectionInbound Direction = iota
	// DirectionOutbound is the table used for outbound publications.
	DirectionOutbound
)

// AliasStats summarizes one alias table pair. Inbound and Outbound are the
// current occupancy of the two tables; Binds, Rebinds and Clears are running
// counters for the lifetime of the table.
type AliasStats struct {
	Inbound  int
	Outbound int
	Binds    int
	Rebinds  int
	Clears   int
}

type aliasDirection struct {
	aliasToTopic map[int]string
	topicToAlias map[string]int
	lastUsed     map[int]int64
}

func newAliasDirection() aliasDirection {
	return aliasDirection{
		aliasToTopic: make(map[int]string),
		topicToAlias: make(map[string]int),
		lastUsed:     make(map[int]int64),
	}
}

func (d *aliasDirection) clear() {
	clear(d.aliasToTopic)
	clear(d.topicToAlias)
	clear(d.lastUsed)
}

func (d *aliasDirection) removeAlias(alias int) {
	topic, ok := d.aliasToTopic[alias]
	if !ok {
		return
	}
	delete(d.aliasToTopic, alias)
	delete(d.lastUsed, alias)
	if current, ok := d.topicToAlias[topic]; ok && current == alias {
		delete(d.topicToAlias, topic)
	}
}

func (d *aliasDirection) removeTopic(topic string) {
	alias, ok := d.topicToAlias[topic]
	if !ok {
		return
	}
	delete(d.topicToAlias, topic)
	if current, ok := d.aliasToTopic[alias]; ok && current == topic {
		delete(d.aliasToTopic, alias)
		delete(d.lastUsed, alias)
	}
}

// MqttAliasTable tracks the inbound and outbound topic alias tables of one
// MQTT connection together with the connection generation.
type MqttAliasTable struct {
	mu          sync.RWMutex
	maxAlias    int
	maxTopics   int
	epoch       int64
	inbound     aliasDirection
	outbound    aliasDirection
	counters    AliasStats
	currentTick int64
}

// NewMqttAliasTable creates an empty alias table pair. maxAlias is the
// largest alias number accepted, maxTopics is the number of bindings each
// direction may hold.
func NewMqttAliasTable(maxAlias, maxTopics int) *MqttAliasTable {
	return &MqttAliasTable{
		maxAlias:    maxAlias,
		maxTopics:   maxTopics,
		epoch:       1,
		inbound:     newAliasDirection(),
		outbound:    newAliasDirection(),
		currentTick: 0,
	}
}

func (t *MqttAliasTable) validateAlias(alias int) error {
	if alias == 0 {
		return ErrAliasZero
	}
	if alias < 0 || alias > t.maxAlias {
		return ErrAliasOutOfRange
	}
	return nil
}

func (t *MqttAliasTable) direction(dir Direction) *aliasDirection {
	switch dir {
	case DirectionInbound:
		return &t.inbound
	case DirectionOutbound:
		return &t.outbound
	default:
		return nil
	}
}

func (t *MqttAliasTable) bindLocked(d *aliasDirection, topic string, alias int) error {
	if t.maxTopics <= 0 {
		return ErrAliasLimit
	}

	oldTopic, aliasExists := d.aliasToTopic[alias]
	_, topicExists := d.topicToAlias[topic]
	if aliasExists && oldTopic == topic {
		d.lastUsed[alias] = t.currentTick
		t.counters.Binds++
		return nil
	}

	if !aliasExists && !topicExists && len(d.aliasToTopic) >= t.maxTopics {
		return ErrAliasLimit
	}

	rebound := aliasExists || topicExists
	if aliasExists {
		d.removeAlias(alias)
	}
	if topicExists {
		d.removeTopic(topic)
	}

	d.aliasToTopic[alias] = topic
	d.topicToAlias[topic] = alias
	d.lastUsed[alias] = t.currentTick
	t.counters.Binds++
	if rebound {
		t.counters.Rebinds++
	}
	return nil
}

func (t *MqttAliasTable) clearLocked() {
	t.inbound.clear()
	t.outbound.clear()
	t.counters.Clears++
}

// BindInbound binds an inbound topic to an alias on the current generation.
func (t *MqttAliasTable) BindInbound(topic string, alias int, epoch int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if epoch != t.epoch {
		return ErrEpochMismatch
	}
	if err := t.validateAlias(alias); err != nil {
		return err
	}
	if topic == "" {
		return ErrTopicEmpty
	}
	return t.bindLocked(&t.inbound, topic, alias)
}

// BindOutbound binds an outbound topic to an alias on the current generation.
func (t *MqttAliasTable) BindOutbound(topic string, alias int, epoch int64) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if epoch != t.epoch {
		return ErrEpochMismatch
	}
	if err := t.validateAlias(alias); err != nil {
		return err
	}
	if topic == "" {
		return ErrTopicEmpty
	}
	return t.bindLocked(&t.outbound, topic, alias)
}

// ResolveInbound resolves an inbound publication. With hasTopic the supplied
// topic is bound to the alias first; without it the alias must already be
// bound on the current generation.
func (t *MqttAliasTable) ResolveInbound(alias int, topic string, hasTopic bool, epoch int64) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if epoch != t.epoch {
		return "", ErrEpochMismatch
	}
	if err := t.validateAlias(alias); err != nil {
		return "", err
	}
	if hasTopic {
		if topic == "" {
			return "", ErrTopicEmpty
		}
		if err := t.bindLocked(&t.inbound, topic, alias); err != nil {
			return "", err
		}
		return topic, nil
	}

	resolved, ok := t.inbound.aliasToTopic[alias]
	if !ok {
		t.clearLocked()
		return "", ErrAliasUnbound
	}
	t.inbound.lastUsed[alias] = t.currentTick
	return resolved, nil
}

// ResolveOutbound resolves the alias of an outbound topic on the current
// generation.
func (t *MqttAliasTable) ResolveOutbound(topic string, epoch int64) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if epoch != t.epoch {
		return 0, ErrEpochMismatch
	}
	if topic == "" {
		return 0, ErrTopicEmpty
	}
	alias, ok := t.outbound.topicToAlias[topic]
	if !ok {
		return 0, ErrAliasUnbound
	}
	t.outbound.lastUsed[alias] = t.currentTick
	return alias, nil
}

// LookupAlias returns the topic currently bound to an alias in one direction.
func (t *MqttAliasTable) LookupAlias(dir Direction, alias int) (string, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	d := t.direction(dir)
	if d == nil {
		return "", false
	}
	topic, ok := d.aliasToTopic[alias]
	return topic, ok
}

// LookupTopic returns the alias currently bound to a topic in one direction.
func (t *MqttAliasTable) LookupTopic(dir Direction, topic string) (int, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	d := t.direction(dir)
	if d == nil {
		return 0, false
	}
	alias, ok := d.topicToAlias[topic]
	return alias, ok
}

// ResetConnection adopts a new connection generation and clears both tables.
// It returns the number of alias bindings that were released.
func (t *MqttAliasTable) ResetConnection(epoch int64) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	removed := len(t.inbound.aliasToTopic) + len(t.outbound.aliasToTopic)
	t.clearLocked()
	t.epoch = epoch
	return removed
}

func expireDirection(d *aliasDirection, tick int64) int {
	removed := 0
	for alias, lastUsed := range d.lastUsed {
		if tick <= lastUsed || tick-lastUsed <= aliasIdleWindow {
			continue
		}
		d.removeAlias(alias)
		removed++
	}
	return removed
}

// ExpireIdle releases bindings that have been idle longer than the idle
// window at the supplied logical tick. It returns the number of released
// bindings.
func (t *MqttAliasTable) ExpireIdle(tick int64) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.currentTick = tick
	return expireDirection(&t.inbound, tick) + expireDirection(&t.outbound, tick)
}

type snapshotBinding struct {
	Alias    int    `json:"alias"`
	Topic    string `json:"topic"`
	LastUsed int64  `json:"last_used"`
}

type aliasSnapshot struct {
	Version  int               `json:"version"`
	Epoch    int64             `json:"epoch"`
	Inbound  []snapshotBinding `json:"inbound"`
	Outbound []snapshotBinding `json:"outbound"`
	Stats    AliasStats        `json:"stats"`
	Tick     int64             `json:"tick"`
}

func snapshotDirection(d *aliasDirection) []snapshotBinding {
	entries := make([]snapshotBinding, 0, len(d.aliasToTopic))
	for alias, topic := range d.aliasToTopic {
		entries = append(entries, snapshotBinding{
			Alias:    alias,
			Topic:    topic,
			LastUsed: d.lastUsed[alias],
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Alias < entries[j].Alias
	})
	return entries
}

func (t *MqttAliasTable) statsLocked() AliasStats {
	stats := t.counters
	stats.Inbound = len(t.inbound.aliasToTopic)
	stats.Outbound = len(t.outbound.aliasToTopic)
	return stats
}

// Snapshot serializes both alias tables, the connection generation and the
// statistics.
func (t *MqttAliasTable) Snapshot() ([]byte, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	snapshot := aliasSnapshot{
		Version:  aliasSnapshotVersion,
		Epoch:    t.epoch,
		Inbound:  snapshotDirection(&t.inbound),
		Outbound: snapshotDirection(&t.outbound),
		Stats:    t.statsLocked(),
		Tick:     t.currentTick,
	}
	return json.Marshal(snapshot)
}

func buildSnapshotDirection(entries []snapshotBinding, maxAlias, maxTopics int) (aliasDirection, error) {
	d := newAliasDirection()
	if len(entries) > maxTopics {
		return d, ErrInvalidSnapshot
	}
	for _, entry := range entries {
		if entry.Alias == 0 || entry.Alias < 0 || entry.Alias > maxAlias {
			return aliasDirection{}, ErrInvalidSnapshot
		}
		if entry.Topic == "" {
			return aliasDirection{}, ErrInvalidSnapshot
		}
		if _, exists := d.aliasToTopic[entry.Alias]; exists {
			return aliasDirection{}, ErrInvalidSnapshot
		}
		if _, exists := d.topicToAlias[entry.Topic]; exists {
			return aliasDirection{}, ErrInvalidSnapshot
		}
		d.aliasToTopic[entry.Alias] = entry.Topic
		d.topicToAlias[entry.Topic] = entry.Alias
		d.lastUsed[entry.Alias] = entry.LastUsed
	}
	return d, nil
}

func decodeSnapshot(data []byte, maxAlias, maxTopics int) (aliasSnapshot, aliasDirection, aliasDirection, error) {
	var snapshot aliasSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return aliasSnapshot{}, aliasDirection{}, aliasDirection{}, ErrInvalidSnapshot
	}
	if snapshot.Version != aliasSnapshotVersion {
		return aliasSnapshot{}, aliasDirection{}, aliasDirection{}, ErrInvalidSnapshot
	}
	if snapshot.Inbound == nil || snapshot.Outbound == nil {
		return aliasSnapshot{}, aliasDirection{}, aliasDirection{}, ErrInvalidSnapshot
	}

	inbound, err := buildSnapshotDirection(snapshot.Inbound, maxAlias, maxTopics)
	if err != nil {
		return aliasSnapshot{}, aliasDirection{}, aliasDirection{}, err
	}
	outbound, err := buildSnapshotDirection(snapshot.Outbound, maxAlias, maxTopics)
	if err != nil {
		return aliasSnapshot{}, aliasDirection{}, aliasDirection{}, err
	}

	stats := snapshot.Stats
	if stats.Inbound != len(inbound.aliasToTopic) ||
		stats.Outbound != len(outbound.aliasToTopic) ||
		stats.Binds < 0 ||
		stats.Rebinds < 0 ||
		stats.Clears < 0 ||
		stats.Rebinds > stats.Binds {
		return aliasSnapshot{}, aliasDirection{}, aliasDirection{}, ErrInvalidSnapshot
	}
	return snapshot, inbound, outbound, nil
}

// Restore loads both alias tables from a snapshot produced on the current
// connection generation.
func (t *MqttAliasTable) Restore(data []byte) error {
	snapshot, inbound, outbound, err := decodeSnapshot(data, t.maxAlias, t.maxTopics)
	if err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if snapshot.Epoch != t.epoch {
		return ErrEpochMismatch
	}
	t.inbound = inbound
	t.outbound = outbound
	t.counters.Binds = snapshot.Stats.Binds
	t.counters.Rebinds = snapshot.Stats.Rebinds
	t.counters.Clears = snapshot.Stats.Clears
	t.currentTick = snapshot.Tick
	return nil
}

// Stats returns the current occupancy and the running counters.
func (t *MqttAliasTable) Stats() AliasStats {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.statsLocked()
}
