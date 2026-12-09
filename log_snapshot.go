package task

import (
	"encoding/json"
	"sort"
)

const snapshotVersion = 1

type snapshotConfig struct {
	MaxStreams int   `json:"max_streams"`
	MaxEntries int   `json:"max_entries"`
	MaxQuota   int64 `json:"max_quota"`
	MaxAmount  int64 `json:"max_amount"`
}

type snapshotStream struct {
	Name    string `json:"name"`
	Quota   int64  `json:"quota"`
	Balance int64  `json:"balance"`
	Base    int64  `json:"base"`
	LastSeq uint64 `json:"last_seq"`
	Through uint64 `json:"through"`
	Root    uint64 `json:"root"`
}

type snapshotEvent struct {
	Stream   string `json:"stream"`
	Seq      uint64 `json:"seq"`
	Key      string `json:"key"`
	Amount   int64  `json:"amount"`
	Position uint64 `json:"position"`
}

type snapshotKey struct {
	Stream   string `json:"stream"`
	Seq      uint64 `json:"seq"`
	Key      string `json:"key"`
	Position uint64 `json:"position"`
}

type snapshotCounters struct {
	Accepted    uint64 `json:"accepted"`
	Rejected    uint64 `json:"rejected"`
	Duplicates  uint64 `json:"duplicates"`
	OutOfOrder  uint64 `json:"out_of_order"`
	Gaps        uint64 `json:"gaps"`
	Truncations uint64 `json:"truncations"`
}

type snapshotDocument struct {
	Version      int              `json:"version"`
	Config       snapshotConfig   `json:"config"`
	NextPosition uint64           `json:"next_position"`
	MaxRoot      uint64           `json:"max_root"`
	Streams      []snapshotStream `json:"streams"`
	Events       []snapshotEvent  `json:"events"`
	Keys         []snapshotKey    `json:"keys"`
	Counters     snapshotCounters `json:"counters"`
}

func snapshotConfigFrom(cfg Config) snapshotConfig {
	return snapshotConfig{
		MaxStreams: cfg.MaxStreams,
		MaxEntries: cfg.MaxEntries,
		MaxQuota:   cfg.MaxQuota,
		MaxAmount:  cfg.MaxAmount,
	}
}

func (l *Log) snapshotDocument() snapshotDocument {
	state := l.state
	doc := snapshotDocument{
		Version:      snapshotVersion,
		Config:       snapshotConfigFrom(state.cfg),
		NextPosition: state.globalPosition + 1,
		MaxRoot:      state.maxRoot,
		Streams:      make([]snapshotStream, 0, len(state.streams)),
		Events:       make([]snapshotEvent, 0, state.stats.Entries),
		Keys:         make([]snapshotKey, 0, state.stats.Accepted),
		Counters: snapshotCounters{
			Accepted:    state.stats.Accepted,
			Rejected:    state.stats.Rejected,
			Duplicates:  state.stats.Duplicates,
			OutOfOrder:  state.stats.OutOfOrder,
			Gaps:        state.stats.Gaps,
			Truncations: state.stats.Truncations,
		},
	}

	names := make([]string, 0, len(state.streams))
	for name := range state.streams {
		names = append(names, name)
	}

	for _, name := range names {
		stream := state.streams[name]
		doc.Streams = append(doc.Streams, snapshotStream{
			Name:    stream.name,
			Quota:   stream.quota,
			Balance: stream.balance,
			Base:    stream.base,
			LastSeq: stream.lastSeq,
			Through: stream.through,
			Root:    stream.root,
		})
		for _, event := range stream.events {
			doc.Events = append(doc.Events, snapshotEvent{
				Stream:   event.Stream,
				Seq:      event.Seq,
				Key:      event.Key,
				Amount:   event.Amount,
				Position: event.Position,
			})
		}
		for key, index := range stream.keys {
			doc.Keys = append(doc.Keys, snapshotKey{
				Stream:   stream.name,
				Seq:      index.Seq,
				Key:      key,
				Position: index.Position,
			})
		}
	}
	return doc
}

// Snapshot serializes the whole state deterministically.
func (l *Log) Snapshot() ([]byte, error) {
	l.mu.RLock()
	doc := l.snapshotDocument()
	l.mu.RUnlock()

	sort.SliceStable(doc.Streams, func(i, j int) bool {
		return doc.Streams[i].Name < doc.Streams[j].Name
	})
	sort.SliceStable(doc.Events, func(i, j int) bool {
		return doc.Events[i].Position < doc.Events[j].Position
	})
	sort.SliceStable(doc.Keys, func(i, j int) bool {
		if doc.Keys[i].Position != doc.Keys[j].Position {
			return doc.Keys[i].Position < doc.Keys[j].Position
		}
		return doc.Keys[i].Stream < doc.Keys[j].Stream
	})

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return data, nil
}

func decodeSnapshot(data []byte) (snapshotDocument, error) {
	var doc snapshotDocument
	if len(data) == 0 {
		return doc, ErrInvalidSnapshot
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, ErrInvalidSnapshot
	}
	if doc.Version != snapshotVersion {
		return doc, ErrInvalidSnapshot
	}
	return doc, nil
}

func stateFromSnapshot(doc snapshotDocument, cfg Config) (*logState, error) {
	if doc.Config != snapshotConfigFrom(cfg) || doc.NextPosition == 0 {
		return nil, ErrInvalidSnapshot
	}
	if len(doc.Streams) > cfg.MaxStreams || len(doc.Events) > cfg.MaxEntries {
		return nil, ErrInvalidSnapshot
	}

	state := &logState{
		cfg:            cfg,
		streams:        make(map[string]*streamState, len(doc.Streams)),
		globalPosition: doc.NextPosition - 1,
		maxRoot:        doc.MaxRoot,
	}
	streamsByName := make(map[string]*streamState, len(doc.Streams))
	keySequences := make(map[string]map[uint64]struct{}, len(doc.Streams))
	rootIDs := make(map[uint64]struct{})

	var totalSequences uint64
	var highestRoot uint64
	rootedStreams := 0

	for _, streamDoc := range doc.Streams {
		if streamDoc.Name == "" || streamDoc.Quota <= 0 || streamDoc.Quota > cfg.MaxQuota {
			return nil, ErrInvalidSnapshot
		}
		if streamDoc.LastSeq == 0 {
			if streamDoc.Through != 0 || streamDoc.Root != 0 || streamDoc.Base != 0 ||
				streamDoc.Balance != 0 {
				return nil, ErrInvalidSnapshot
			}
		} else {
			if streamDoc.Through > streamDoc.LastSeq {
				return nil, ErrInvalidSnapshot
			}
			if streamDoc.Through == 0 {
				if streamDoc.Root != 0 {
					return nil, ErrInvalidSnapshot
				}
			} else {
				if streamDoc.Root == 0 {
					return nil, ErrInvalidSnapshot
				}
				rootedStreams++
			}
			if streamDoc.Root > doc.MaxRoot {
				return nil, ErrInvalidSnapshot
			}
			if streamDoc.Root != 0 {
				if _, exists := rootIDs[streamDoc.Root]; exists {
					return nil, ErrInvalidSnapshot
				}
				rootIDs[streamDoc.Root] = struct{}{}
			}
			if streamDoc.Base < 0 || streamDoc.Base > streamDoc.Quota ||
				streamDoc.Balance < 0 || streamDoc.Balance > streamDoc.Quota {
				return nil, ErrInvalidSnapshot
			}
		}

		stream := &streamState{
			name:    streamDoc.Name,
			quota:   streamDoc.Quota,
			balance: streamDoc.Balance,
			base:    streamDoc.Base,
			lastSeq: streamDoc.LastSeq,
			through: streamDoc.Through,
			root:    streamDoc.Root,
			events:  make(map[uint64]EventInfo),
			keys:    make(map[string]keyIndex),
		}
		state.streams[streamDoc.Name] = stream
		streamsByName[streamDoc.Name] = stream
		keySequences[streamDoc.Name] = make(map[uint64]struct{})

		total, ok := addUint64(totalSequences, streamDoc.LastSeq)
		if !ok {
			return nil, ErrInvalidSnapshot
		}
		totalSequences = total
		if streamDoc.Root > highestRoot {
			highestRoot = streamDoc.Root
		}
	}

	if totalSequences != state.globalPosition || doc.Counters.Accepted != totalSequences ||
		doc.MaxRoot != highestRoot || doc.Counters.Truncations < uint64(rootedStreams) {
		return nil, ErrInvalidSnapshot
	}
	if doc.Counters.Duplicates > doc.Counters.Rejected ||
		doc.Counters.OutOfOrder > doc.Counters.Rejected ||
		doc.Counters.Gaps > doc.Counters.Rejected {
		return nil, ErrInvalidSnapshot
	}

	positions := make(map[uint64]struct{}, len(doc.Keys))
	for _, keyDoc := range doc.Keys {
		stream := streamsByName[keyDoc.Stream]
		if stream == nil || keyDoc.Key == "" || keyDoc.Seq == 0 ||
			keyDoc.Seq > stream.lastSeq || keyDoc.Position == 0 ||
			keyDoc.Position > state.globalPosition {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := stream.keys[keyDoc.Key]; exists {
			return nil, ErrInvalidSnapshot
		}
		sequenceSet := keySequences[keyDoc.Stream]
		if _, exists := sequenceSet[keyDoc.Seq]; exists {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := positions[keyDoc.Position]; exists {
			return nil, ErrInvalidSnapshot
		}

		stream.keys[keyDoc.Key] = keyIndex{Seq: keyDoc.Seq, Position: keyDoc.Position}
		sequenceSet[keyDoc.Seq] = struct{}{}
		positions[keyDoc.Position] = struct{}{}
	}
	if uint64(len(doc.Keys)) != totalSequences || uint64(len(positions)) != state.globalPosition {
		return nil, ErrInvalidSnapshot
	}
	for name, stream := range state.streams {
		if uint64(len(stream.keys)) != stream.lastSeq ||
			len(keySequences[name]) != int(stream.lastSeq) {
			return nil, ErrInvalidSnapshot
		}
	}

	eventPositions := make(map[uint64]struct{}, len(doc.Events))
	for _, eventDoc := range doc.Events {
		stream := streamsByName[eventDoc.Stream]
		if stream == nil || eventDoc.Key == "" || eventDoc.Amount == 0 ||
			eventDoc.Amount < -cfg.MaxAmount || eventDoc.Amount > cfg.MaxAmount ||
			eventDoc.Seq <= stream.through || eventDoc.Seq > stream.lastSeq ||
			eventDoc.Position == 0 || eventDoc.Position > state.globalPosition {
			return nil, ErrInvalidSnapshot
		}
		key, exists := stream.keys[eventDoc.Key]
		if !exists || key.Seq != eventDoc.Seq || key.Position != eventDoc.Position {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := stream.events[eventDoc.Seq]; exists {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := eventPositions[eventDoc.Position]; exists {
			return nil, ErrInvalidSnapshot
		}
		stream.events[eventDoc.Seq] = EventInfo{
			Stream:   eventDoc.Stream,
			Seq:      eventDoc.Seq,
			Key:      eventDoc.Key,
			Amount:   eventDoc.Amount,
			Position: eventDoc.Position,
		}
		eventPositions[eventDoc.Position] = struct{}{}
	}

	for _, streamDoc := range doc.Streams {
		stream := streamsByName[streamDoc.Name]
		if uint64(len(stream.events)) != stream.lastSeq-stream.through {
			return nil, ErrInvalidSnapshot
		}

		var retainedSum int64
		if stream.through < stream.lastSeq {
			for seq := stream.through + 1; ; seq++ {
				event, exists := stream.events[seq]
				if !exists {
					return nil, ErrInvalidSnapshot
				}
				var ok bool
				retainedSum, ok = addInt64(retainedSum, event.Amount)
				if !ok {
					return nil, ErrInvalidSnapshot
				}
				if seq == stream.lastSeq {
					break
				}
			}
		}
		balance, ok := addInt64(stream.base, retainedSum)
		if !ok || balance != stream.balance {
			return nil, ErrInvalidSnapshot
		}
	}

	state.stats = Stats{
		Streams:      len(doc.Streams),
		Entries:      len(doc.Events),
		LastPosition: state.globalPosition,
		Accepted:     doc.Counters.Accepted,
		Rejected:     doc.Counters.Rejected,
		Duplicates:   doc.Counters.Duplicates,
		OutOfOrder:   doc.Counters.OutOfOrder,
		Gaps:         doc.Counters.Gaps,
		Truncations:  doc.Counters.Truncations,
		MaxRoot:      doc.MaxRoot,
	}
	return state, nil
}

func checkRestoreForward(current, candidate *logState) error {
	if candidate.maxRoot <= current.maxRoot {
		return ErrSnapshotRootReuse
	}
	if candidate.globalPosition < current.globalPosition {
		return ErrSnapshotRollback
	}

	for name, currentStream := range current.streams {
		candidateStream, exists := candidate.streams[name]
		if !exists {
			return ErrSnapshotRollback
		}
		if candidateStream.lastSeq < currentStream.lastSeq ||
			candidateStream.through < currentStream.through ||
			candidateStream.root < currentStream.root {
			return ErrSnapshotRollback
		}
		for key, currentKey := range currentStream.keys {
			candidateKey, exists := candidateStream.keys[key]
			if !exists || candidateKey != currentKey {
				return ErrSnapshotRollback
			}
		}
	}
	return nil
}

// Restore validates a snapshot into a temporary state and swaps it in only
// after every check passed. A failed restore leaves the live state untouched.
func (l *Log) Restore(data []byte) error {
	doc, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	candidate, err := stateFromSnapshot(doc, l.cfg)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	current := l.state
	if len(current.streams) == 0 {
		l.state = candidate
		return nil
	}
	if err := checkRestoreForward(current, candidate); err != nil {
		return err
	}
	l.state = candidate
	return nil
}
