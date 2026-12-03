package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrAliasZero reports an alias number of zero or below.
	ErrAliasZero = errors.New("alias number must be positive")
	// ErrAliasOutOfRange reports an alias number above the configured alias limit.
	ErrAliasOutOfRange = errors.New("alias number is outside the configured range")
	// ErrTopicUnbound reports an empty topic or a topic that carries no alias.
	ErrTopicUnbound = errors.New("topic is not bound to an alias")
	// ErrTopicLimit reports that the topic budget is already exhausted.
	ErrTopicLimit = errors.New("topic budget is exhausted")
	// ErrAliasLimit reports that the alias number is already held by another topic.
	ErrAliasLimit = errors.New("alias is already bound to another topic")
	// ErrBudgetShrink reports an attempt to widen a limit that may only shrink.
	ErrBudgetShrink = errors.New("budget limits may only shrink")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored as a whole.
	ErrInvalidSnapshot = errors.New("invalid alias budget snapshot")
)

// Rejection reasons recorded in the budget audit trail.
const (
	AuditTopicLimit = "topic_limit"
	AuditAliasLimit = "alias_limit"
	AuditAliasRange = "alias_range"
)

// BudgetUsage is the occupancy of one alias budget together with the two
// limits currently in force.
type BudgetUsage struct {
	Topics    int
	Aliases   int
	MaxTopics int
	MaxAlias  int
}

// BudgetStats summarizes occupancy, the two limits, the idle window and the
// most recent rejected bind attempt.
type BudgetStats struct {
	Topics              int
	Aliases             int
	MaxTopics           int
	MaxAlias            int
	IdleTicks           int
	Rejects             int
	LastReject          string
	LastRejectMaxTopics int
	LastRejectMaxAlias  int
}

// MqttAliasBudget holds a topic-to-alias index and its alias-to-topic mirror
// under a topic count budget and an alias number budget.
type MqttAliasBudget struct {
	mu        sync.RWMutex
	maxAlias  int
	maxTopics int
	idleTicks int

	topicToAlias map[string]int
	aliasToTopic map[int]string
	expireAt     map[string]int64

	rejects             int
	lastReject          string
	lastRejectMaxTopics int
	lastRejectMaxAlias  int
}

// NewMqttAliasBudget creates a budget whose alias numbers run from one to
// maxAlias, whose topic count may not exceed maxTopics, and whose bindings
// fall idle idleTicks logical ticks after the tick they were bound at.
func NewMqttAliasBudget(maxAlias, maxTopics, idleTicks int) *MqttAliasBudget {
	if maxAlias < 0 {
		maxAlias = 0
	}
	if maxTopics < 0 {
		maxTopics = 0
	}
	if idleTicks < 0 {
		idleTicks = 0
	}
	return &MqttAliasBudget{
		maxAlias:     maxAlias,
		maxTopics:    maxTopics,
		idleTicks:    idleTicks,
		topicToAlias: make(map[string]int),
		aliasToTopic: make(map[int]string),
		expireAt:     make(map[string]int64),
	}
}

// auditLocked records a limit rejection. The caller must hold the lock.
func (b *MqttAliasBudget) auditLocked(reason string) {
	b.rejects++
	b.lastReject = reason
	b.lastRejectMaxTopics = b.maxTopics
	b.lastRejectMaxAlias = b.maxAlias
}

// Bind maps topic to alias at the given logical tick.
func (b *MqttAliasBudget) Bind(topic string, alias int, tick int64) error {
	if alias <= 0 {
		return ErrAliasZero
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if alias > b.maxAlias {
		b.auditLocked(AuditAliasRange)
		return ErrAliasOutOfRange
	}
	if topic == "" {
		return ErrTopicUnbound
	}
	if current, ok := b.topicToAlias[topic]; ok {
		if current == alias {
			b.expireAt[topic] = tick + int64(b.idleTicks)
			return nil
		}
		if holder, taken := b.aliasToTopic[alias]; taken && holder != topic {
			b.auditLocked(AuditAliasLimit)
			return ErrAliasLimit
		}
		delete(b.aliasToTopic, current)
		b.topicToAlias[topic] = alias
		b.aliasToTopic[alias] = topic
		b.expireAt[topic] = tick + int64(b.idleTicks)
		return nil
	}
	if len(b.topicToAlias) >= b.maxTopics {
		b.auditLocked(AuditTopicLimit)
		return ErrTopicLimit
	}
	if _, taken := b.aliasToTopic[alias]; taken {
		b.auditLocked(AuditAliasLimit)
		return ErrAliasLimit
	}
	b.topicToAlias[topic] = alias
	b.aliasToTopic[alias] = topic
	b.expireAt[topic] = tick + int64(b.idleTicks)
	return nil
}

// Release removes the binding of topic from both indexes.
func (b *MqttAliasBudget) Release(topic string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	alias, ok := b.topicToAlias[topic]
	if !ok {
		return ErrTopicUnbound
	}
	delete(b.topicToAlias, topic)
	delete(b.aliasToTopic, alias)
	delete(b.expireAt, topic)
	return nil
}

// Expire releases every binding whose idle window has elapsed at tick and
// returns how many bindings were released.
func (b *MqttAliasBudget) Expire(tick int64) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	released := 0
	for topic, due := range b.expireAt {
		if tick < due {
			continue
		}
		if alias, ok := b.topicToAlias[topic]; ok {
			delete(b.aliasToTopic, alias)
			delete(b.topicToAlias, topic)
		}
		delete(b.expireAt, topic)
		released++
	}
	return released
}

// SetMaxTopics lowers the topic budget. Limits never grow back.
func (b *MqttAliasBudget) SetMaxTopics(n int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n > b.maxTopics {
		return ErrBudgetShrink
	}
	b.maxTopics = n
	return nil
}

// AliasOf reports the alias bound to topic.
func (b *MqttAliasBudget) AliasOf(topic string) (int, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	alias, ok := b.topicToAlias[topic]
	if !ok {
		return 0, ErrTopicUnbound
	}
	return alias, nil
}

// TopicOf reports the topic bound to alias.
func (b *MqttAliasBudget) TopicOf(alias int) (string, error) {
	if alias <= 0 {
		return "", ErrAliasZero
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	if alias > b.maxAlias {
		return "", ErrAliasOutOfRange
	}
	topic, ok := b.aliasToTopic[alias]
	if !ok {
		return "", ErrTopicUnbound
	}
	return topic, nil
}

// Usage reports occupancy and the two limits currently in force.
func (b *MqttAliasBudget) Usage() BudgetUsage {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return BudgetUsage{
		Topics:    len(b.topicToAlias),
		Aliases:   len(b.aliasToTopic),
		MaxTopics: b.maxTopics,
		MaxAlias:  b.maxAlias,
	}
}

// ReleaseAll removes every binding and returns how many were released.
func (b *MqttAliasBudget) ReleaseAll() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	released := len(b.topicToAlias)
	b.topicToAlias = make(map[string]int)
	b.aliasToTopic = make(map[int]string)
	b.expireAt = make(map[string]int64)
	return released
}

// snapshotBinding is one serialized binding with its expiry tick.
type snapshotBinding struct {
	Topic    string `json:"topic"`
	Alias    int    `json:"alias"`
	ExpireAt int64  `json:"expireAt"`
}

// snapshotData is the serialized form of the whole budget state.
type snapshotData struct {
	Version   int               `json:"version"`
	MaxAlias  int               `json:"maxAlias"`
	MaxTopics int               `json:"maxTopics"`
	IdleTicks int               `json:"idleTicks"`
	Bindings  []snapshotBinding `json:"bindings"`
}

// Snapshot serializes the two limits, the expiry times and every binding.
func (b *MqttAliasBudget) Snapshot() ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	data := snapshotData{
		Version:   1,
		MaxAlias:  b.maxAlias,
		MaxTopics: b.maxTopics,
		IdleTicks: b.idleTicks,
		Bindings:  make([]snapshotBinding, 0, len(b.topicToAlias)),
	}
	for topic, alias := range b.topicToAlias {
		data.Bindings = append(data.Bindings, snapshotBinding{
			Topic:    topic,
			Alias:    alias,
			ExpireAt: b.expireAt[topic],
		})
	}
	return json.Marshal(data)
}

// Restore replaces the budget state with the snapshot content.
func (b *MqttAliasBudget) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != 1 || snap.MaxAlias < 0 || snap.MaxTopics < 0 {
		return ErrInvalidSnapshot
	}
	topicToAlias := make(map[string]int, len(snap.Bindings))
	aliasToTopic := make(map[int]string, len(snap.Bindings))
	expireAt := make(map[string]int64, len(snap.Bindings))
	for _, binding := range snap.Bindings {
		if binding.Topic == "" || binding.Alias <= 0 || binding.Alias > snap.MaxAlias {
			return ErrInvalidSnapshot
		}
		if _, dup := topicToAlias[binding.Topic]; dup {
			return ErrInvalidSnapshot
		}
		if _, dup := aliasToTopic[binding.Alias]; dup {
			return ErrInvalidSnapshot
		}
		topicToAlias[binding.Topic] = binding.Alias
		aliasToTopic[binding.Alias] = binding.Topic
		expireAt[binding.Topic] = binding.ExpireAt
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if snap.MaxAlias > b.maxAlias {
		snap.MaxAlias = b.maxAlias
	}
	if snap.MaxTopics > b.maxTopics {
		snap.MaxTopics = b.maxTopics
	}
	for _, binding := range snap.Bindings {
		if binding.Alias > snap.MaxAlias {
			return ErrInvalidSnapshot
		}
	}
	b.maxAlias = snap.MaxAlias
	b.maxTopics = snap.MaxTopics
	b.idleTicks = snap.IdleTicks
	b.topicToAlias = topicToAlias
	b.aliasToTopic = aliasToTopic
	b.expireAt = expireAt
	return nil
}

// Stats summarizes occupancy, limits and the most recent rejection.
func (b *MqttAliasBudget) Stats() BudgetStats {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return BudgetStats{
		Topics:              len(b.topicToAlias),
		Aliases:             len(b.aliasToTopic),
		MaxTopics:           b.maxTopics,
		MaxAlias:            b.maxAlias,
		IdleTicks:           b.idleTicks,
		Rejects:             b.rejects,
		LastReject:          b.lastReject,
		LastRejectMaxTopics: b.lastRejectMaxTopics,
		LastRejectMaxAlias:  b.lastRejectMaxAlias,
	}
}
