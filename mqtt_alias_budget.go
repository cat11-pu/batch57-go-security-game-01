package task

import "errors"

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
	maxAlias  int
	maxTopics int
	idleTicks int
}

// NewMqttAliasBudget creates a budget whose alias numbers run from one to
// maxAlias, whose topic count may not exceed maxTopics, and whose bindings
// fall idle idleTicks logical ticks after the tick they were bound at.
func NewMqttAliasBudget(maxAlias, maxTopics, idleTicks int) *MqttAliasBudget {
	return &MqttAliasBudget{maxAlias: maxAlias, maxTopics: maxTopics, idleTicks: idleTicks}
}

// Bind maps topic to alias at the given logical tick.
func (b *MqttAliasBudget) Bind(topic string, alias int, tick int64) error {
	return errNotImplemented
}

// Release removes the binding of topic from both indexes.
func (b *MqttAliasBudget) Release(topic string) error {
	return errNotImplemented
}

// Expire releases every binding whose idle window has elapsed at tick and
// returns how many bindings were released.
func (b *MqttAliasBudget) Expire(tick int64) int {
	return 0
}

// SetMaxTopics lowers the topic budget. Limits never grow back.
func (b *MqttAliasBudget) SetMaxTopics(n int) error {
	return errNotImplemented
}

// AliasOf reports the alias bound to topic.
func (b *MqttAliasBudget) AliasOf(topic string) (int, error) {
	return 0, errNotImplemented
}

// TopicOf reports the topic bound to alias.
func (b *MqttAliasBudget) TopicOf(alias int) (string, error) {
	return "", errNotImplemented
}

// Usage reports occupancy and the two limits currently in force.
func (b *MqttAliasBudget) Usage() BudgetUsage {
	return BudgetUsage{}
}

// ReleaseAll removes every binding and returns how many were released.
func (b *MqttAliasBudget) ReleaseAll() int {
	return 0
}

// Snapshot serializes the two limits, the expiry times and every binding.
func (b *MqttAliasBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the budget state with the snapshot content.
func (b *MqttAliasBudget) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes occupancy, limits and the most recent rejection.
func (b *MqttAliasBudget) Stats() BudgetStats {
	return BudgetStats{}
}
