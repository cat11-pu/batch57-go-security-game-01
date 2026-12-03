package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	// ErrAliasZero reports an alias value of zero.
	ErrAliasZero = errors.New("alias must be positive")
	// ErrAliasOutOfRange reports an alias outside the configured range.
	ErrAliasOutOfRange = errors.New("alias is outside the configured range")
	// ErrAliasTaken reports an alias already held by another topic.
	ErrAliasTaken = errors.New("alias is already bound to another topic")
	// ErrTopicEmpty reports a blank topic.
	ErrTopicEmpty = errors.New("topic must not be empty")
	// ErrTopicUnbound reports a topic that currently holds no alias.
	ErrTopicUnbound = errors.New("topic has no bound alias")
	// ErrEpochMismatch reports a write carrying an epoch other than the
	// current one.
	ErrEpochMismatch = errors.New("epoch does not match the current index epoch")
	// ErrIndexMismatch reports a snapshot whose forward and reverse indexes
	// disagree.
	ErrIndexMismatch = errors.New("forward and reverse alias indexes disagree")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid alias index snapshot")
)

// AliasPair associates one outbound topic with one alias inside a batch bind.
type AliasPair struct {
	Topic string
	Alias int
}

// AliasChangeKind identifies the operation that produced an AliasChange.
type AliasChangeKind string

const (
	AliasChangeBind    AliasChangeKind = "bind"
	AliasChangeRebind  AliasChangeKind = "rebind"
	AliasChangeRelease AliasChangeKind = "release"
	AliasChangeReset   AliasChangeKind = "reset"
)

// AliasChange is one observable mutation in the index history.
type AliasChange struct {
	Epoch    uint64          `json:"epoch"`
	Kind     AliasChangeKind `json:"kind"`
	Topic    string          `json:"topic,omitempty"`
	Alias    int             `json:"alias,omitempty"`
	OldAlias int             `json:"old_alias,omitempty"`
	NewAlias int             `json:"new_alias,omitempty"`
}

// AliasStats summarizes the two indexes and the change records of one
// MqttAliasReverseIndex.
type AliasStats struct {
	Topics   int
	Aliases  int
	Epoch    uint64
	Records  int
	Binds    int
	Rebinds  int
	Releases int
	Resets   int
}

// MqttAliasReverseIndex keeps the outbound topic-to-alias reverse index and
// the alias-to-topic forward index in sync for one MQTT connection.
type MqttAliasReverseIndex struct {
	mu sync.RWMutex

	maxAlias int
	epoch    uint64

	topicToAlias map[string]int
	aliasToTopic map[int]string

	changes map[uint64][]AliasChange

	binds    int
	rebinds  int
	releases int
	resets   int
}

type snapshotPayload struct {
	Epoch    uint64                   `json:"epoch"`
	Forward  map[string]int           `json:"forward"`
	Reverse  map[int]string           `json:"reverse"`
	Changes  map[uint64][]AliasChange `json:"changes,omitempty"`
	Binds    int                      `json:"binds,omitempty"`
	Rebinds  int                      `json:"rebinds,omitempty"`
	Releases int                      `json:"releases,omitempty"`
	Resets   int                      `json:"resets,omitempty"`
}

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

const snapshotVersion = 1

// NewMqttAliasReverseIndex creates an empty index whose aliases may range from
// one through maxAlias.
func NewMqttAliasReverseIndex(maxAlias int) *MqttAliasReverseIndex {
	return &MqttAliasReverseIndex{
		maxAlias:     maxAlias,
		topicToAlias: make(map[string]int),
		aliasToTopic: make(map[int]string),
		changes:      make(map[uint64][]AliasChange),
	}
}

// Bind attaches alias to topic when neither side conflicts with an existing
// binding. Repeating the same binding is a no-op.
func (m *MqttAliasReverseIndex) Bind(topic string, alias int, epoch uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.validateWrite(epoch); err != nil {
		return err
	}
	if err := m.validatePair(topic, alias); err != nil {
		return err
	}

	currentAlias, bound := m.topicToAlias[topic]
	if bound && currentAlias == alias {
		return nil
	}
	if owner, taken := m.aliasToTopic[alias]; taken && owner != topic {
		return ErrAliasTaken
	}

	if bound {
		delete(m.aliasToTopic, currentAlias)
	}
	m.topicToAlias[topic] = alias
	m.aliasToTopic[alias] = topic

	m.binds++
	m.appendChange(AliasChange{
		Epoch:    m.epoch,
		Kind:     AliasChangeBind,
		Topic:    topic,
		Alias:    alias,
		OldAlias: currentAlias,
	})
	return nil
}

// Rebind moves topic from its current alias to newAlias in one step.
func (m *MqttAliasReverseIndex) Rebind(topic string, newAlias int, epoch uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.validateWrite(epoch); err != nil {
		return err
	}
	if err := m.validatePair(topic, newAlias); err != nil {
		return err
	}

	oldAlias, bound := m.topicToAlias[topic]
	if !bound {
		return ErrTopicUnbound
	}
	if oldAlias == newAlias {
		return nil
	}
	if owner, taken := m.aliasToTopic[newAlias]; taken && owner != topic {
		return ErrAliasTaken
	}

	delete(m.aliasToTopic, oldAlias)
	m.topicToAlias[topic] = newAlias
	m.aliasToTopic[newAlias] = topic

	m.rebinds++
	m.appendChange(AliasChange{
		Epoch:    m.epoch,
		Kind:     AliasChangeRebind,
		Topic:    topic,
		OldAlias: oldAlias,
		NewAlias: newAlias,
	})
	return nil
}

// Release removes topic and its alias from both indexes.
func (m *MqttAliasReverseIndex) Release(topic string, epoch uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.validateWrite(epoch); err != nil {
		return err
	}
	if topic == "" {
		return ErrTopicEmpty
	}

	alias, bound := m.topicToAlias[topic]
	if !bound {
		return ErrTopicUnbound
	}

	delete(m.topicToAlias, topic)
	delete(m.aliasToTopic, alias)

	m.releases++
	m.appendChange(AliasChange{
		Epoch: m.epoch,
		Kind:  AliasChangeRelease,
		Topic: topic,
		Alias: alias,
	})
	return nil
}

// AliasOf reports the alias currently bound to topic.
func (m *MqttAliasReverseIndex) AliasOf(topic string, epoch uint64) (int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if topic == "" {
		return 0, ErrTopicEmpty
	}
	alias, ok := m.topicToAlias[topic]
	if !ok {
		return 0, ErrTopicUnbound
	}
	return alias, nil
}

// TopicOf reports the topic currently reachable through alias.
func (m *MqttAliasReverseIndex) TopicOf(alias int, epoch uint64) (string, error) {
	if err := m.validateAlias(alias); err != nil {
		return "", err
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	topic, ok := m.aliasToTopic[alias]
	if !ok {
		return "", ErrTopicUnbound
	}
	return topic, nil
}

// BindMany binds a batch of topic and alias pairs as one unit.
func (m *MqttAliasReverseIndex) BindMany(pairs []AliasPair, epoch uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.validateWrite(epoch); err != nil {
		return err
	}

	nextTopics := make(map[string]int, len(m.topicToAlias)+len(pairs))
	nextAliases := make(map[int]string, len(m.aliasToTopic)+len(pairs))
	for topic, alias := range m.topicToAlias {
		nextTopics[topic] = alias
	}
	for alias, topic := range m.aliasToTopic {
		nextAliases[alias] = topic
	}

	changes := make([]AliasChange, 0, len(pairs))
	for _, pair := range pairs {
		if err := m.validatePair(pair.Topic, pair.Alias); err != nil {
			return err
		}

		currentAlias, bound := nextTopics[pair.Topic]
		if bound && currentAlias == pair.Alias {
			continue
		}
		if owner, taken := nextAliases[pair.Alias]; taken && owner != pair.Topic {
			return ErrAliasTaken
		}

		if bound {
			delete(nextAliases, currentAlias)
		}
		nextTopics[pair.Topic] = pair.Alias
		nextAliases[pair.Alias] = pair.Topic
		changes = append(changes, AliasChange{
			Epoch:    m.epoch,
			Kind:     AliasChangeBind,
			Topic:    pair.Topic,
			Alias:    pair.Alias,
			OldAlias: currentAlias,
		})
	}

	if len(changes) == 0 {
		return nil
	}

	m.topicToAlias = nextTopics
	m.aliasToTopic = nextAliases
	m.binds += len(changes)
	for _, change := range changes {
		m.appendChange(change)
	}
	return nil
}

// Reset clears both indexes and moves the index epoch forward.
func (m *MqttAliasReverseIndex) Reset(epoch uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if epoch <= m.epoch {
		return ErrEpochMismatch
	}

	m.topicToAlias = make(map[string]int)
	m.aliasToTopic = make(map[int]string)
	m.epoch = epoch

	m.resets++
	m.appendChange(AliasChange{
		Epoch: epoch,
		Kind:  AliasChangeReset,
	})
	return nil
}

// Snapshot serializes both indexes together with the current epoch.
func (m *MqttAliasReverseIndex) Snapshot() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	payload := snapshotPayload{
		Epoch:    m.epoch,
		Forward:  make(map[string]int, len(m.topicToAlias)),
		Reverse:  make(map[int]string, len(m.aliasToTopic)),
		Changes:  make(map[uint64][]AliasChange, len(m.changes)),
		Binds:    m.binds,
		Rebinds:  m.rebinds,
		Releases: m.releases,
		Resets:   m.resets,
	}
	for topic, alias := range m.topicToAlias {
		payload.Forward[topic] = alias
	}
	for alias, topic := range m.aliasToTopic {
		payload.Reverse[alias] = topic
	}
	for epoch, changes := range m.changes {
		payload.Changes[epoch] = append([]AliasChange(nil), changes...)
	}

	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	sum := sha256.Sum256(rawPayload)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  rawPayload,
	}
	return json.Marshal(envelope)
}

// Restore replaces both indexes and the epoch with the snapshot content.
func (m *MqttAliasReverseIndex) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrInvalidSnapshot
	}
	if envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrInvalidSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Forward == nil {
		payload.Forward = make(map[string]int)
	}
	if payload.Reverse == nil {
		payload.Reverse = make(map[int]string)
	}
	if payload.Changes == nil {
		payload.Changes = make(map[uint64][]AliasChange)
	}

	for topic, alias := range payload.Forward {
		if topic == "" {
			return ErrInvalidSnapshot
		}
		if err := m.validateAlias(alias); err != nil {
			return ErrInvalidSnapshot
		}
	}
	for alias, topic := range payload.Reverse {
		if topic == "" {
			return ErrInvalidSnapshot
		}
		if err := m.validateAlias(alias); err != nil {
			return ErrInvalidSnapshot
		}
	}

	indexMismatch := len(payload.Forward) != len(payload.Reverse)
	if !indexMismatch {
		for topic, alias := range payload.Forward {
			if payload.Reverse[alias] != topic {
				indexMismatch = true
				break
			}
		}
	}
	if !indexMismatch {
		for alias, topic := range payload.Reverse {
			if payload.Forward[topic] != alias {
				indexMismatch = true
				break
			}
		}
	}
	sum := sha256.Sum256(envelope.Payload)
	checksumOK := envelope.Checksum == hex.EncodeToString(sum[:])
	if indexMismatch && !checksumOK {
		return errors.Join(ErrIndexMismatch, ErrInvalidSnapshot)
	}
	if indexMismatch {
		return ErrIndexMismatch
	}
	if !checksumOK {
		return ErrInvalidSnapshot
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.epoch = payload.Epoch
	m.topicToAlias = payload.Forward
	m.aliasToTopic = payload.Reverse
	m.changes = payload.Changes
	m.binds = payload.Binds
	m.rebinds = payload.Rebinds
	m.releases = payload.Releases
	m.resets = payload.Resets
	return nil
}

// Stats reports the size, epoch and change history of the index.
func (m *MqttAliasReverseIndex) Stats() AliasStats {
	m.mu.RLock()
	defer m.mu.RUnlock()

	records := 0
	for _, changes := range m.changes {
		records += len(changes)
	}
	return AliasStats{
		Topics:   len(m.topicToAlias),
		Aliases:  len(m.aliasToTopic),
		Epoch:    m.epoch,
		Records:  records,
		Binds:    m.binds,
		Rebinds:  m.rebinds,
		Releases: m.releases,
		Resets:   m.resets,
	}
}

// Records returns a copy of the change records for epoch. It never mutates
// the index.
func (m *MqttAliasReverseIndex) Records(epoch uint64) []AliasChange {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]AliasChange(nil), m.changes[epoch]...)
}

// Changes is an alias for Records.
func (m *MqttAliasReverseIndex) Changes(epoch uint64) []AliasChange {
	return m.Records(epoch)
}

// History returns a copy of every change record in epoch order.
func (m *MqttAliasReverseIndex) History() []AliasChange {
	m.mu.RLock()
	defer m.mu.RUnlock()

	epochs := make([]uint64, 0, len(m.changes))
	for epoch := range m.changes {
		epochs = append(epochs, epoch)
	}
	sort.Slice(epochs, func(i, j int) bool { return epochs[i] < epochs[j] })

	history := make([]AliasChange, 0)
	for _, epoch := range epochs {
		history = append(history, m.changes[epoch]...)
	}
	return history
}

func (m *MqttAliasReverseIndex) validateWrite(epoch uint64) error {
	if epoch != m.epoch {
		return ErrEpochMismatch
	}
	return nil
}

func (m *MqttAliasReverseIndex) validatePair(topic string, alias int) error {
	if topic == "" {
		return ErrTopicEmpty
	}
	return m.validateAlias(alias)
}

func (m *MqttAliasReverseIndex) validateAlias(alias int) error {
	if alias == 0 {
		return ErrAliasZero
	}
	if alias < 0 || alias > m.maxAlias {
		return ErrAliasOutOfRange
	}
	return nil
}

func (m *MqttAliasReverseIndex) appendChange(change AliasChange) {
	m.changes[change.Epoch] = append(m.changes[change.Epoch], change)
}
