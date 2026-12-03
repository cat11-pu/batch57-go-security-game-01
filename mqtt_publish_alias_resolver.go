package task

import (
	"errors"
	"fmt"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrAliasOutOfRange reports an alias outside 1..maxAlias.
	ErrAliasOutOfRange = errors.New("alias out of range")
	// ErrAliasZero reports the reserved alias 0, which is also out of range.
	ErrAliasZero = fmt.Errorf("%w: alias zero is reserved", ErrAliasOutOfRange)
	// ErrAliasUnbound reports an alias-only publication whose alias has no
	// binding on the current connection generation.
	ErrAliasUnbound = errors.New("alias is not bound on the current connection generation")
	// ErrTopicEmpty reports a binding or publication that carries no topic.
	ErrTopicEmpty = errors.New("topic is empty")
	// ErrConnectionClosed reports a call on a connection that is already
	// closed.
	ErrConnectionClosed = errors.New("connection is already closed")
	// ErrEpochMismatch reports an epoch that does not belong to the current
	// connection generation.
	ErrEpochMismatch = errors.New("epoch does not match the current connection generation")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid resolver snapshot")
)

// Sources recorded on every resolved publication. The value tells which of
// the three publication shapes produced the topic and drives the audit
// counters.
const (
	SourceTopic      = "topic"
	SourceTopicAlias = "topic_alias"
	SourceAliasOnly  = "alias_only"
)

// Publish is one inbound publication as it arrives on the wire. An Alias of
// zero means the publication carries no alias.
type Publish struct {
	Topic   string
	Alias   int
	Payload []byte
	Retain  bool
}

// Resolved is the outcome of resolving one publication: the topic that must
// be used downstream, the shape it came from and the connection generation.
type Resolved struct {
	Topic  string
	Alias  int
	Source string
	Epoch  uint64
}

// AuditCounters holds the monotonic audit totals of one connection. The key
// set is fixed: per-source hits, rejected publications and close events.
type AuditCounters struct {
	TopicOnly  int
	TopicAlias int
	AliasOnly  int
	Rejected   int
	Closed     int
}

// Stats summarizes the tables and the audit counters of one connection.
type Stats struct {
	Epoch            uint64
	Closed           bool
	InboundBindings  int
	OutboundBindings int
	TopicOnly        int
	TopicAlias       int
	AliasOnly        int
	Rejected         int
}

// MqttPublishAliasResolver parses inbound publications in their three shapes,
// binds inbound topic aliases for one connection generation and closes the
// connection when an alias-only publication cannot be resolved.
type MqttPublishAliasResolver struct {
	maxAlias int
}

// NewMqttPublishAliasResolver creates a resolver that accepts aliases in
// 1..maxAlias.
func NewMqttPublishAliasResolver(maxAlias int) *MqttPublishAliasResolver {
	return &MqttPublishAliasResolver{maxAlias: maxAlias}
}

// BindInbound records the topic an alias points at for the current
// generation.
func (r *MqttPublishAliasResolver) BindInbound(topic string, alias int, epoch uint64) error {
	return errNotImplemented
}

// Resolve parses one publication in any of the three shapes.
func (r *MqttPublishAliasResolver) Resolve(pub Publish, epoch uint64) (Resolved, error) {
	return Resolved{}, errNotImplemented
}

// ResolveOnlyAlias resolves a publication that carries an alias but no topic.
func (r *MqttPublishAliasResolver) ResolveOnlyAlias(alias int, epoch uint64) (Resolved, error) {
	return Resolved{}, errNotImplemented
}

// ResolveWithTopic resolves a publication that carries a topic and an alias
// and records the binding.
func (r *MqttPublishAliasResolver) ResolveWithTopic(topic string, alias int, epoch uint64) (Resolved, error) {
	return Resolved{}, errNotImplemented
}

// MarkClosed closes the connection generation and drops both tables.
func (r *MqttPublishAliasResolver) MarkClosed(epoch uint64) error {
	return errNotImplemented
}

// IsClosed reports whether the given generation is closed.
func (r *MqttPublishAliasResolver) IsClosed(epoch uint64) bool {
	return false
}

// AuditCounters returns the audit totals of the connection.
func (r *MqttPublishAliasResolver) AuditCounters() AuditCounters {
	return AuditCounters{}
}

// Snapshot serializes the tables, the close marker, the generation and the
// audit counters.
func (r *MqttPublishAliasResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the connection state with the snapshot content.
func (r *MqttPublishAliasResolver) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes table sizes, per-source hits and rejections.
func (r *MqttPublishAliasResolver) Stats() Stats {
	return Stats{}
}
