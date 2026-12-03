package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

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

// MqttAliasTable tracks the inbound and outbound topic alias tables of one
// MQTT connection together with the connection generation.
type MqttAliasTable struct {
	maxAlias  int
	maxTopics int
}

// NewMqttAliasTable creates an empty alias table pair. maxAlias is the
// largest alias number accepted, maxTopics is the number of bindings each
// direction may hold.
func NewMqttAliasTable(maxAlias, maxTopics int) *MqttAliasTable {
	return &MqttAliasTable{maxAlias: maxAlias, maxTopics: maxTopics}
}

// BindInbound binds an inbound topic to an alias on the current generation.
func (t *MqttAliasTable) BindInbound(topic string, alias int, epoch int64) error {
	return errNotImplemented
}

// BindOutbound binds an outbound topic to an alias on the current generation.
func (t *MqttAliasTable) BindOutbound(topic string, alias int, epoch int64) error {
	return errNotImplemented
}

// ResolveInbound resolves an inbound publication. With hasTopic the supplied
// topic is bound to the alias first; without it the alias must already be
// bound on the current generation.
func (t *MqttAliasTable) ResolveInbound(alias int, topic string, hasTopic bool, epoch int64) (string, error) {
	return "", errNotImplemented
}

// ResolveOutbound resolves the alias of an outbound topic on the current
// generation.
func (t *MqttAliasTable) ResolveOutbound(topic string, epoch int64) (int, error) {
	return 0, errNotImplemented
}

// LookupAlias returns the topic currently bound to an alias in one direction.
func (t *MqttAliasTable) LookupAlias(dir Direction, alias int) (string, bool) {
	return "", false
}

// LookupTopic returns the alias currently bound to a topic in one direction.
func (t *MqttAliasTable) LookupTopic(dir Direction, topic string) (int, bool) {
	return 0, false
}

// ResetConnection adopts a new connection generation and clears both tables.
// It returns the number of alias bindings that were released.
func (t *MqttAliasTable) ResetConnection(epoch int64) int {
	return 0
}

// ExpireIdle releases bindings that have been idle longer than the idle
// window at the supplied logical tick. It returns the number of released
// bindings.
func (t *MqttAliasTable) ExpireIdle(tick int64) int {
	return 0
}

// Snapshot serializes both alias tables, the connection generation and the
// statistics.
func (t *MqttAliasTable) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads both alias tables from a snapshot produced on the current
// connection generation.
func (t *MqttAliasTable) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current occupancy and the running counters.
func (t *MqttAliasTable) Stats() AliasStats {
	return AliasStats{}
}
