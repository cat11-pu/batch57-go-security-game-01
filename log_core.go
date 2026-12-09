package task

import "math"

type keyIndex struct {
	Seq      uint64
	Position uint64
}

type streamState struct {
	name    string
	quota   int64
	balance int64
	base    int64
	lastSeq uint64
	through uint64
	root    uint64
	events  map[uint64]EventInfo
	keys    map[string]keyIndex
}

type logState struct {
	cfg            Config
	streams        map[string]*streamState
	globalPosition uint64
	maxRoot        uint64
	stats          Stats
}

func addInt64(left, right int64) (int64, bool) {
	if right > 0 && left > math.MaxInt64-right {
		return 0, false
	}
	if right < 0 && left < math.MinInt64-right {
		return 0, false
	}
	return left + right, true
}

func addUint64(left, right uint64) (uint64, bool) {
	if right > math.MaxUint64-left {
		return 0, false
	}
	return left + right, true
}

func newLogState(cfg Config) *logState {
	return &logState{
		cfg:     cfg,
		streams: make(map[string]*streamState),
	}
}

// NewLog validates cfg and returns an empty log.
func NewLog(cfg Config) (*Log, error) {
	if cfg.MaxStreams <= 0 || cfg.MaxEntries <= 0 || cfg.MaxQuota <= 0 || cfg.MaxAmount <= 0 {
		return nil, ErrInvalidConfig
	}
	return &Log{cfg: cfg, state: newLogState(cfg)}, nil
}

// RegisterStream creates a stream with a positive quota that may not exceed
// the configured per-stream quota ceiling.
func (l *Log) RegisterStream(name string, quota int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	state := l.state
	if name == "" || quota <= 0 || quota > state.cfg.MaxQuota {
		state.stats.Rejected++
		return ErrInvalidConfig
	}
	if _, exists := state.streams[name]; exists {
		state.stats.Rejected++
		return ErrStreamExists
	}
	if len(state.streams) >= state.cfg.MaxStreams {
		state.stats.Rejected++
		return ErrCapacityExceeded
	}

	state.streams[name] = &streamState{
		name:   name,
		quota:  quota,
		events: make(map[uint64]EventInfo),
		keys:   make(map[string]keyIndex),
	}
	state.stats.Streams = len(state.streams)
	return nil
}

// Append applies one event at the next sequence slot of the stream. The key is
// the idempotency token and remains indexed after prefix truncation.
func (l *Log) Append(streamName string, seq uint64, key string, amount int64) (Receipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	state := l.state
	stream := state.streams[streamName]
	if stream == nil {
		state.stats.Rejected++
		return Receipt{}, ErrStreamUnknown
	}

	if seq == 0 || key == "" || amount == 0 ||
		amount < -state.cfg.MaxAmount || amount > state.cfg.MaxAmount {
		state.stats.Rejected++
		return Receipt{}, ErrInvalidEvent
	}

	expectedSeq := stream.lastSeq + 1
	if seq < expectedSeq {
		state.stats.Rejected++
		state.stats.OutOfOrder++
		return Receipt{}, ErrOutOfOrder
	}
	if seq > expectedSeq {
		state.stats.Rejected++
		state.stats.Gaps++
		return Receipt{}, ErrSequenceGap
	}
	if _, exists := stream.keys[key]; exists {
		state.stats.Rejected++
		state.stats.Duplicates++
		return Receipt{}, ErrDuplicateEvent
	}

	newBalance, ok := addInt64(stream.balance, amount)
	if !ok || newBalance < 0 || newBalance > stream.quota {
		state.stats.Rejected++
		return Receipt{}, ErrQuotaExceeded
	}
	if state.stats.Entries >= state.cfg.MaxEntries {
		state.stats.Rejected++
		return Receipt{}, ErrCapacityExceeded
	}
	if state.globalPosition == math.MaxUint64 {
		state.stats.Rejected++
		return Receipt{}, ErrInvalidEvent
	}

	position := state.globalPosition + 1
	stream.balance = newBalance
	stream.lastSeq = seq
	stream.events[seq] = EventInfo{
		Stream:   streamName,
		Seq:      seq,
		Key:      key,
		Amount:   amount,
		Position: position,
	}
	stream.keys[key] = keyIndex{Seq: seq, Position: position}

	state.globalPosition = position
	state.stats.LastPosition = position
	state.stats.Accepted++
	state.stats.Entries++
	return Receipt{
		Stream:   streamName,
		Seq:      seq,
		Position: position,
		Balance:  newBalance,
	}, nil
}

// Projection returns the derived view of one stream. Applied always equals
// LastSeq because the dedupe index is never garbage collected.
func (l *Log) Projection(streamName string) (Projection, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	stream := l.state.streams[streamName]
	if stream == nil {
		return Projection{}, ErrStreamUnknown
	}
	return Projection{
		Stream:  stream.name,
		Balance: stream.balance,
		LastSeq: stream.lastSeq,
		Applied: int(stream.lastSeq),
		Entries: len(stream.events),
		Through: stream.through,
		Root:    stream.root,
	}, nil
}

// StreamInfo returns one stream's quota, baseline and retained-event view.
func (l *Log) StreamInfo(name string) (StreamInfo, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	stream := l.state.streams[name]
	if stream == nil {
		return StreamInfo{}, ErrStreamUnknown
	}
	return StreamInfo{
		Name:    stream.name,
		Quota:   stream.quota,
		Balance: stream.balance,
		Base:    stream.base,
		LastSeq: stream.lastSeq,
		Through: stream.through,
		Root:    stream.root,
		Entries: len(stream.events),
		Applied: int(stream.lastSeq),
	}, nil
}

// Event returns one retained event. Events at or below the truncation
// watermark are reported as truncated, never as unknown.
func (l *Log) Event(streamName string, seq uint64) (EventInfo, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	stream := l.state.streams[streamName]
	if stream == nil {
		return EventInfo{}, ErrStreamUnknown
	}
	if seq == 0 || seq > stream.lastSeq {
		return EventInfo{}, ErrEventUnknown
	}
	if seq <= stream.through {
		return EventInfo{}, ErrEventTruncated
	}
	event, ok := stream.events[seq]
	if !ok {
		return EventInfo{}, ErrEventUnknown
	}
	return event, nil
}

// Truncate folds every retained event at or below through into the stream
// baseline. The cutoff and root frontiers only move forward, while the key
// index remains intact.
func (l *Log) Truncate(streamName string, root, through uint64) (Truncation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	state := l.state
	stream := state.streams[streamName]
	if stream == nil {
		state.stats.Rejected++
		return Truncation{}, ErrStreamUnknown
	}
	if root == 0 || root <= state.maxRoot {
		state.stats.Rejected++
		return Truncation{}, ErrSnapshotRootReuse
	}
	if through == 0 || through <= stream.through || through > stream.lastSeq {
		state.stats.Rejected++
		return Truncation{}, ErrStaleCutoff
	}

	newBase := stream.base
	for seq, event := range stream.events {
		if seq <= through {
			nextBase, ok := addInt64(newBase, event.Amount)
			if !ok {
				state.stats.Rejected++
				return Truncation{}, ErrInvalidEvent
			}
			newBase = nextBase
		}
	}

	dropped := 0
	for seq := range stream.events {
		if seq <= through {
			delete(stream.events, seq)
			dropped++
		}
	}

	stream.base = newBase
	stream.through = through
	stream.root = root
	state.maxRoot = root
	state.stats.Entries -= dropped
	state.stats.Truncations++
	state.stats.MaxRoot = root

	return Truncation{
		Stream:  streamName,
		Root:    root,
		Through: through,
		Dropped: dropped,
		Entries: state.stats.Entries,
	}, nil
}

// Stats returns a copy of the current counters.
func (l *Log) Stats() Stats {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.state.stats
}
