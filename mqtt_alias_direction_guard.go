package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
}

// NewMqttAliasDirectionGuard creates a guard whose alias numbers run from 1 to
// maxAlias.
func NewMqttAliasDirectionGuard(maxAlias int) *MqttAliasDirectionGuard {
	return &MqttAliasDirectionGuard{maxAlias: maxAlias}
}

// Bind binds topic to alias in the chosen direction.
func (g *MqttAliasDirectionGuard) Bind(dir Direction, topic string, alias int, epoch uint64) error {
	return errNotImplemented
}

// Unbind removes the binding of topic in the chosen direction.
func (g *MqttAliasDirectionGuard) Unbind(dir Direction, topic string, epoch uint64) error {
	return errNotImplemented
}

// Resolve returns the topic bound to alias in the chosen direction.
func (g *MqttAliasDirectionGuard) Resolve(dir Direction, alias int, epoch uint64) (string, error) {
	return "", errNotImplemented
}

// AliasOf returns the alias bound to topic in the chosen direction.
func (g *MqttAliasDirectionGuard) AliasOf(dir Direction, topic string, epoch uint64) (int, error) {
	return 0, errNotImplemented
}

// TopicOf returns the topic bound to alias in the chosen direction.
func (g *MqttAliasDirectionGuard) TopicOf(dir Direction, alias int) (string, error) {
	return "", errNotImplemented
}

// Swap moves alias to newTopic in one step inside the chosen direction.
func (g *MqttAliasDirectionGuard) Swap(dir Direction, alias int, newTopic string, epoch uint64) error {
	return errNotImplemented
}

// Directions lists the supported directions.
func (g *MqttAliasDirectionGuard) Directions() []Direction {
	return nil
}

// Stats summarizes both tables.
func (g *MqttAliasDirectionGuard) Stats() AliasDirectionStats {
	return AliasDirectionStats{}
}

// Snapshot serializes both tables, the epoch and the per-table generations.
func (g *MqttAliasDirectionGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the guard state with a snapshot.
func (g *MqttAliasDirectionGuard) Restore(data []byte) error {
	return errNotImplemented
}
