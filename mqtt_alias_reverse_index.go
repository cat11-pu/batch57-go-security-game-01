package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	maxAlias int
}

// NewMqttAliasReverseIndex creates an empty index whose aliases may range from
// one through maxAlias.
func NewMqttAliasReverseIndex(maxAlias int) *MqttAliasReverseIndex {
	return &MqttAliasReverseIndex{maxAlias: maxAlias}
}

// Bind attaches alias to topic when neither side conflicts with an existing
// binding.
func (m *MqttAliasReverseIndex) Bind(topic string, alias int, epoch uint64) error {
	return errNotImplemented
}

// Rebind moves topic from its current alias to newAlias in one step.
func (m *MqttAliasReverseIndex) Rebind(topic string, newAlias int, epoch uint64) error {
	return errNotImplemented
}

// Release removes topic and its alias from both indexes.
func (m *MqttAliasReverseIndex) Release(topic string, epoch uint64) error {
	return errNotImplemented
}

// AliasOf reports the alias currently bound to topic.
func (m *MqttAliasReverseIndex) AliasOf(topic string, epoch uint64) (int, error) {
	return 0, errNotImplemented
}

// TopicOf reports the topic currently reachable through alias.
func (m *MqttAliasReverseIndex) TopicOf(alias int, epoch uint64) (string, error) {
	return "", errNotImplemented
}

// BindMany binds a batch of topic and alias pairs as one unit.
func (m *MqttAliasReverseIndex) BindMany(pairs []AliasPair, epoch uint64) error {
	return errNotImplemented
}

// Reset clears both indexes and moves the index epoch forward.
func (m *MqttAliasReverseIndex) Reset(epoch uint64) error {
	return errNotImplemented
}

// Snapshot serializes both indexes together with the current epoch.
func (m *MqttAliasReverseIndex) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces both indexes and the epoch with the snapshot content.
func (m *MqttAliasReverseIndex) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the size, epoch and change history of the index.
func (m *MqttAliasReverseIndex) Stats() AliasStats {
	return AliasStats{}
}
