package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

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

const snapshotVersion = 1

const maxCounterValue = int(^uint(0) >> 1)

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
	TopicOnly  int `json:"topic_only"`
	TopicAlias int `json:"topic_alias"`
	AliasOnly  int `json:"alias_only"`
	Rejected   int `json:"rejected"`
	Closed     int `json:"closed"`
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
	mu sync.Mutex

	maxAlias int
	epoch    uint64
	epochSet bool
	closed   bool

	inbound  map[int]string
	outbound map[int]string
	counters AuditCounters
}

type bindingSnapshot struct {
	Alias int    `json:"alias"`
	Topic string `json:"topic"`
}

type resolverSnapshot struct {
	Version  int               `json:"version"`
	MaxAlias int               `json:"max_alias"`
	Epoch    uint64            `json:"epoch"`
	EpochSet bool              `json:"epoch_set"`
	Closed   bool              `json:"closed"`
	Inbound  []bindingSnapshot `json:"inbound"`
	Outbound []bindingSnapshot `json:"outbound"`
	Counters AuditCounters     `json:"counters"`
}

type resolverSnapshotWire struct {
	Version  *int               `json:"version"`
	MaxAlias *int               `json:"max_alias"`
	Epoch    *uint64            `json:"epoch"`
	EpochSet *bool              `json:"epoch_set"`
	Closed   *bool              `json:"closed"`
	Inbound  *[]bindingSnapshot `json:"inbound"`
	Outbound *[]bindingSnapshot `json:"outbound"`
	Counters *AuditCounters     `json:"counters"`
}

// NewMqttPublishAliasResolver creates a resolver that accepts aliases in
// 1..maxAlias.
func NewMqttPublishAliasResolver(maxAlias int) *MqttPublishAliasResolver {
	return &MqttPublishAliasResolver{
		maxAlias: maxAlias,
		inbound:  make(map[int]string),
		outbound: make(map[int]string),
	}
}

// BindInbound records the topic an alias points at for the current
// generation.
func (r *MqttPublishAliasResolver) BindInbound(topic string, alias int, epoch uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return ErrConnectionClosed
	}
	if err := r.checkEpochLocked(epoch); err != nil {
		return err
	}
	if err := r.checkAliasLocked(alias); err != nil {
		return err
	}
	if topic == "" {
		return ErrTopicEmpty
	}

	r.adoptEpochLocked(epoch)
	r.inbound[alias] = topic
	return nil
}

// Resolve parses one publication in any of the three shapes.
func (r *MqttPublishAliasResolver) Resolve(pub Publish, epoch uint64) (Resolved, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		r.rejectLocked()
		return Resolved{}, ErrConnectionClosed
	}
	if err := r.checkEpochLocked(epoch); err != nil {
		r.rejectLocked()
		return Resolved{}, err
	}

	if pub.Alias == 0 {
		if pub.Topic == "" {
			r.rejectLocked()
			return Resolved{}, ErrTopicEmpty
		}
		r.adoptEpochLocked(epoch)
		r.incrementLocked(&r.counters.TopicOnly)
		return Resolved{
			Topic:  pub.Topic,
			Alias:  0,
			Source: SourceTopic,
			Epoch:  epoch,
		}, nil
	}

	if err := r.checkAliasLocked(pub.Alias); err != nil {
		r.rejectLocked()
		return Resolved{}, err
	}
	if pub.Topic == "" {
		// A publication that carries an alias without a topic reaches the
		// topic-plus-alias path first and must not fall back to alias-only
		// resolution.
		r.rejectLocked()
		return Resolved{}, ErrTopicEmpty
	}

	r.adoptEpochLocked(epoch)
	r.inbound[pub.Alias] = pub.Topic
	r.incrementLocked(&r.counters.TopicAlias)
	return Resolved{
		Topic:  pub.Topic,
		Alias:  pub.Alias,
		Source: SourceTopicAlias,
		Epoch:  epoch,
	}, nil
}

// ResolveOnlyAlias resolves a publication that carries an alias but no topic.
func (r *MqttPublishAliasResolver) ResolveOnlyAlias(alias int, epoch uint64) (Resolved, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		r.rejectLocked()
		return Resolved{}, ErrConnectionClosed
	}
	if err := r.checkEpochLocked(epoch); err != nil {
		r.rejectLocked()
		return Resolved{}, err
	}
	if err := r.checkAliasLocked(alias); err != nil {
		r.rejectLocked()
		return Resolved{}, err
	}

	r.adoptEpochLocked(epoch)
	topic, ok := r.inbound[alias]
	if !ok {
		r.rejectLocked()
		r.closeLocked()
		return Resolved{}, ErrAliasUnbound
	}

	r.incrementLocked(&r.counters.AliasOnly)
	return Resolved{
		Topic:  topic,
		Alias:  alias,
		Source: SourceAliasOnly,
		Epoch:  epoch,
	}, nil
}

// ResolveWithTopic resolves a publication that carries a topic and an alias
// and records the binding.
func (r *MqttPublishAliasResolver) ResolveWithTopic(topic string, alias int, epoch uint64) (Resolved, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		r.rejectLocked()
		return Resolved{}, ErrConnectionClosed
	}
	if err := r.checkEpochLocked(epoch); err != nil {
		r.rejectLocked()
		return Resolved{}, err
	}
	if err := r.checkAliasLocked(alias); err != nil {
		r.rejectLocked()
		return Resolved{}, err
	}
	if topic == "" {
		r.rejectLocked()
		return Resolved{}, ErrTopicEmpty
	}

	r.adoptEpochLocked(epoch)
	r.inbound[alias] = topic
	r.incrementLocked(&r.counters.TopicAlias)
	return Resolved{
		Topic:  topic,
		Alias:  alias,
		Source: SourceTopicAlias,
		Epoch:  epoch,
	}, nil
}

// MarkClosed closes the connection generation and drops both tables.
func (r *MqttPublishAliasResolver) MarkClosed(epoch uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		if r.epochSet && epoch != r.epoch {
			return ErrEpochMismatch
		}
		return nil
	}
	if err := r.checkEpochLocked(epoch); err != nil {
		return err
	}

	r.adoptEpochLocked(epoch)
	r.closeLocked()
	return nil
}

// IsClosed reports whether the given generation is closed.
func (r *MqttPublishAliasResolver) IsClosed(epoch uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.closed && r.epochSet && epoch == r.epoch
}

// AuditCounters returns the audit totals of the connection.
func (r *MqttPublishAliasResolver) AuditCounters() AuditCounters {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.counters
}

// Snapshot serializes the tables, the close marker, the generation and the
// audit counters.
func (r *MqttPublishAliasResolver) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := resolverSnapshot{
		Version:  snapshotVersion,
		MaxAlias: r.maxAlias,
		Epoch:    r.epoch,
		EpochSet: r.epochSet,
		Closed:   r.closed,
		Inbound:  sortedBindings(r.inbound),
		Outbound: sortedBindings(r.outbound),
		Counters: r.counters,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the connection state with the snapshot content.
func (r *MqttPublishAliasResolver) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	if snapshot.Version != snapshotVersion || snapshot.MaxAlias != r.maxAlias {
		return ErrInvalidSnapshot
	}

	inbound, err := r.validateSnapshotBindings(snapshot.Inbound, snapshot.Closed)
	if err != nil {
		return err
	}
	outbound, err := r.validateSnapshotBindings(snapshot.Outbound, snapshot.Closed)
	if err != nil {
		return err
	}
	if err := validateSnapshotState(snapshot); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.epoch = snapshot.Epoch
	r.epochSet = snapshot.EpochSet
	r.closed = snapshot.Closed
	r.inbound = inbound
	r.outbound = outbound
	r.counters = snapshot.Counters
	return nil
}

// Stats summarizes table sizes, per-source hits and rejections.
func (r *MqttPublishAliasResolver) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()

	return Stats{
		Epoch:            r.epoch,
		Closed:           r.closed,
		InboundBindings:  len(r.inbound),
		OutboundBindings: len(r.outbound),
		TopicOnly:        r.counters.TopicOnly,
		TopicAlias:       r.counters.TopicAlias,
		AliasOnly:        r.counters.AliasOnly,
		Rejected:         r.counters.Rejected,
	}
}

func (r *MqttPublishAliasResolver) checkEpochLocked(epoch uint64) error {
	if r.epochSet && epoch != r.epoch {
		return ErrEpochMismatch
	}
	return nil
}

func (r *MqttPublishAliasResolver) adoptEpochLocked(epoch uint64) {
	if !r.epochSet {
		r.epoch = epoch
		r.epochSet = true
	}
}

func (r *MqttPublishAliasResolver) checkAliasLocked(alias int) error {
	if alias == 0 {
		return ErrAliasZero
	}
	if alias < 1 || alias > r.maxAlias {
		return ErrAliasOutOfRange
	}
	return nil
}

func (r *MqttPublishAliasResolver) rejectLocked() {
	r.incrementLocked(&r.counters.Rejected)
}

func (r *MqttPublishAliasResolver) closeLocked() {
	if r.closed {
		return
	}
	r.closed = true
	r.inbound = make(map[int]string)
	r.outbound = make(map[int]string)
	r.incrementLocked(&r.counters.Closed)
}

func (r *MqttPublishAliasResolver) incrementLocked(counter *int) {
	if *counter < maxCounterValue {
		(*counter)++
	}
}

func (r *MqttPublishAliasResolver) validateSnapshotBindings(entries []bindingSnapshot, closed bool) (map[int]string, error) {
	if closed && len(entries) != 0 {
		return nil, ErrInvalidSnapshot
	}

	table := make(map[int]string, len(entries))
	for _, entry := range entries {
		if entry.Topic == "" {
			return nil, ErrInvalidSnapshot
		}
		if entry.Alias < 1 || entry.Alias > r.maxAlias {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := table[entry.Alias]; exists {
			return nil, ErrInvalidSnapshot
		}
		table[entry.Alias] = entry.Topic
	}
	return table, nil
}

func decodeSnapshot(data []byte) (resolverSnapshot, error) {
	var wire resolverSnapshotWire
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return resolverSnapshot{}, ErrInvalidSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return resolverSnapshot{}, ErrInvalidSnapshot
	}
	if wire.Version == nil || wire.MaxAlias == nil || wire.Epoch == nil ||
		wire.EpochSet == nil || wire.Closed == nil || wire.Inbound == nil ||
		wire.Outbound == nil || wire.Counters == nil {
		return resolverSnapshot{}, ErrInvalidSnapshot
	}
	return resolverSnapshot{
		Version:  *wire.Version,
		MaxAlias: *wire.MaxAlias,
		Epoch:    *wire.Epoch,
		EpochSet: *wire.EpochSet,
		Closed:   *wire.Closed,
		Inbound:  *wire.Inbound,
		Outbound: *wire.Outbound,
		Counters: *wire.Counters,
	}, nil
}

func validateSnapshotState(snapshot resolverSnapshot) error {
	if !snapshot.EpochSet && snapshot.Epoch != 0 {
		return ErrInvalidSnapshot
	}
	if snapshot.Closed && !snapshot.EpochSet {
		return ErrInvalidSnapshot
	}
	if !snapshot.Closed && snapshot.Counters.Closed != 0 {
		return ErrInvalidSnapshot
	}
	if snapshot.Closed && snapshot.Counters.Closed != 1 {
		return ErrInvalidSnapshot
	}
	if !validCounter(snapshot.Counters.TopicOnly) ||
		!validCounter(snapshot.Counters.TopicAlias) ||
		!validCounter(snapshot.Counters.AliasOnly) ||
		!validCounter(snapshot.Counters.Rejected) ||
		!validCounter(snapshot.Counters.Closed) {
		return ErrInvalidSnapshot
	}
	return nil
}

func validCounter(counter int) bool {
	return counter >= 0 && counter <= maxCounterValue
}

func sortedBindings(table map[int]string) []bindingSnapshot {
	entries := make([]bindingSnapshot, 0, len(table))
	for alias, topic := range table {
		entries = append(entries, bindingSnapshot{Alias: alias, Topic: topic})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Alias < entries[j].Alias
	})
	return entries
}
