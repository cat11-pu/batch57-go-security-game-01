package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	// ErrInvalidName reports a bus name that is empty or only whitespace.
	ErrInvalidName = errors.New("bus name is empty")
	// ErrNameInUse reports a create request for a name that is still held by
	// an active or retiring bus entry.
	ErrNameInUse = errors.New("bus name is already in use")
	// ErrBusNotFound reports a name that has no entry or whose newest entry
	// has already been reclaimed.
	ErrBusNotFound = errors.New("bus not found")
	// ErrStaleHandle reports a handle whose name is unknown, whose generation
	// is zero, or whose generation does not match the newest entry.
	ErrStaleHandle = errors.New("stale bus handle")
	// ErrVoiceBound reports a voice that is already bound to the bus entry.
	ErrVoiceBound = errors.New("voice is already bound")
	// ErrVoiceLimit reports that the configured number of voices per bus has
	// been reached.
	ErrVoiceLimit = errors.New("bus voice limit reached")
	// ErrVoiceNotFound reports a voice that is not bound to the bus entry.
	ErrVoiceNotFound = errors.New("voice is not bound")
	// ErrBusRetiring reports a write or bind attempt that a retiring bus
	// cannot accept.
	ErrBusRetiring = errors.New("bus is retiring")
	// ErrBusRetired reports an operation on a bus entry that has already been
	// reclaimed.
	ErrBusRetired = errors.New("bus has been reclaimed")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid bus registry snapshot")
)

// BusState is the state of one bus entry.
type BusState string

const (
	// BusActive is a bus that accepts new voices and writes.
	BusActive BusState = "active"
	// BusRetiring is a removed bus that still holds bound voices.
	BusRetiring BusState = "retiring"
	// BusReclaimed is a removed bus whose last voice was released.
	BusReclaimed BusState = "reclaimed"
)

// Config carries the limits of one registry.
type Config struct {
	// MaxVoicesPerBus is the hard cap of voices bound to a single bus entry.
	// A value that is zero or negative leaves the number of voices unbounded.
	MaxVoicesPerBus int
}

// GenerationHandle identifies one generation of one bus name. It is the value
// handed back by CreateBus and accepted by the bind, unbind and write calls.
type GenerationHandle struct {
	// Name is the bus name the handle was issued for.
	Name string
	// Generation is the generation of the bus entry when the handle was
	// issued. Zero means the handle is invalid.
	Generation int
}

// Handle is the handle type returned by CreateBus.
type Handle = GenerationHandle

// BusEntry is one generation of one bus name. A name keeps the entries of its
// previous generations for tracing after the newest entry is reclaimed.
type BusEntry struct {
	Name        string   `json:"name"`
	Generation  int      `json:"generation"`
	State       BusState `json:"state"`
	RetiredAt   int64    `json:"retired_at,omitempty"`
	ReclaimedAt int64    `json:"reclaimed_at,omitempty"`
	Voices      []string `json:"voices,omitempty"`
}

// RegistryStats summarizes the newest entry of every name.
type RegistryStats struct {
	Active    int
	Retiring  int
	Reclaimed int
	Voices    int
	Writes    int64
}

// BusGenerationRegistry manages bus entries by name plus generation, the
// voices bound to them and their lifecycle from active to reclaimed.
type BusGenerationRegistry struct {
	mu        sync.Mutex
	maxVoices int
	// entries keeps every recorded generation per name, ordered by
	// generation; the last element is the newest generation.
	entries map[string][]*busEntry
	writes  int64
}

// busEntry is the internal representation of one bus generation. The voice
// set is the source of truth for binding checks and the sorted slice is the
// materialized view returned by Voices and stored in snapshots.
type busEntry struct {
	name        string
	generation  int
	state       BusState
	retiredAt   int64
	reclaimedAt int64
	voiceSet    map[string]struct{}
	voices      []string
}

// snapshotFile is the on-disk envelope of a registry snapshot.
type snapshotFile struct {
	Version int        `json:"version"`
	Entries []BusEntry `json:"entries"`
	Writes  int64      `json:"writes"`
}

const snapshotVersion = 1

// NewBusGenerationRegistry creates an empty registry with the given limits.
func NewBusGenerationRegistry(cfg Config) *BusGenerationRegistry {
	return &BusGenerationRegistry{
		maxVoices: cfg.MaxVoicesPerBus,
		entries:   make(map[string][]*busEntry),
	}
}

// CreateBus opens a new bus entry for the name and returns its handle. Blank
// names are rejected and a name held by a live entry is refused.
func (r *BusGenerationRegistry) CreateBus(name string) (Handle, error) {
	if strings.TrimSpace(name) == "" {
		return Handle{}, ErrInvalidName
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	history := r.entries[name]
	if len(history) > 0 {
		newest := history[len(history)-1]
		if newest.state == BusActive || newest.state == BusRetiring {
			return Handle{}, ErrNameInUse
		}
	}

	generation := 1
	if len(history) > 0 {
		generation = history[len(history)-1].generation + 1
	}
	entry := &busEntry{
		name:       name,
		generation: generation,
		state:      BusActive,
		voiceSet:   make(map[string]struct{}),
	}
	r.entries[name] = append(history, entry)
	return Handle{Name: name, Generation: generation}, nil
}

// RemoveBus moves the newest entry of the name into the retiring state.
func (r *BusGenerationRegistry) RemoveBus(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.liveEntry(name)
	if !ok {
		return ErrBusNotFound
	}
	if entry.state == BusActive {
		entry.state = BusRetiring
		entry.retiredAt = time.Now().UnixNano()
	}
	return nil
}

// Bind attaches a voice to the bus entry identified by the handle.
func (r *BusGenerationRegistry) Bind(h Handle, voiceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, err := r.resolve(h)
	if err != nil {
		return err
	}
	if entry.state == BusRetiring {
		return ErrBusRetiring
	}
	if _, ok := entry.voiceSet[voiceID]; ok {
		return ErrVoiceBound
	}
	if r.maxVoices > 0 && len(entry.voices) >= r.maxVoices {
		return ErrVoiceLimit
	}

	entry.voiceSet[voiceID] = struct{}{}
	pos := sort.SearchStrings(entry.voices, voiceID)
	entry.voices = append(entry.voices, "")
	copy(entry.voices[pos+1:], entry.voices[pos:])
	entry.voices[pos] = voiceID
	return nil
}

// Unbind releases a voice from the bus entry identified by the handle.
func (r *BusGenerationRegistry) Unbind(h Handle, voiceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, err := r.resolve(h)
	if err != nil {
		return err
	}
	if _, ok := entry.voiceSet[voiceID]; !ok {
		return ErrVoiceNotFound
	}

	delete(entry.voiceSet, voiceID)
	pos := sort.SearchStrings(entry.voices, voiceID)
	entry.voices = append(entry.voices[:pos], entry.voices[pos+1:]...)

	if entry.state == BusRetiring && len(entry.voices) == 0 {
		entry.state = BusReclaimed
		entry.reclaimedAt = time.Now().UnixNano()
	}
	return nil
}

// Write submits a block of mixed frames to the bus entry identified by the
// handle. At least one voice must still be bound to the entry.
func (r *BusGenerationRegistry) Write(h Handle, frames []float32) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, err := r.resolve(h)
	if err != nil {
		return err
	}
	if entry.state == BusReclaimed {
		return ErrBusRetired
	}
	if len(entry.voices) == 0 {
		return ErrVoiceNotFound
	}
	r.writes++
	return nil
}

// State reports the state of the newest entry of the name.
func (r *BusGenerationRegistry) State(name string) (BusState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	history := r.entries[name]
	if len(history) == 0 {
		return "", ErrBusNotFound
	}
	return history[len(history)-1].state, nil
}

// Generation reports the newest generation recorded for the name.
func (r *BusGenerationRegistry) Generation(name string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	history := r.entries[name]
	if len(history) == 0 {
		return 0, false
	}
	return history[len(history)-1].generation, true
}

// Voices reports the bound voices of the newest entry of the name in
// ascending identifier order.
func (r *BusGenerationRegistry) Voices(name string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()

	history := r.entries[name]
	if len(history) == 0 {
		return nil
	}
	newest := history[len(history)-1]
	if newest.state == BusReclaimed {
		return nil
	}
	return append([]string(nil), newest.voices...)
}

// Snapshot serializes every recorded entry with its state, timestamps and
// bound voices.
func (r *BusGenerationRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	names := make([]string, 0, len(r.entries))
	for name := range r.entries {
		names = append(names, name)
	}
	sort.Strings(names)

	file := snapshotFile{
		Version: snapshotVersion,
		Entries: make([]BusEntry, 0),
		Writes:  r.writes,
	}
	for _, name := range names {
		for _, entry := range r.entries[name] {
			file.Entries = append(file.Entries, BusEntry{
				Name:        entry.name,
				Generation:  entry.generation,
				State:       entry.state,
				RetiredAt:   entry.retiredAt,
				ReclaimedAt: entry.reclaimedAt,
				Voices:      append([]string(nil), entry.voices...),
			})
		}
	}
	return json.Marshal(file)
}

// Restore replaces the registry content with the snapshot. A snapshot that is
// damaged, carries a different version or misses fields is refused as a whole.
func (r *BusGenerationRegistry) Restore(data []byte) error {
	var file snapshotFile
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&file); err != nil {
		return ErrInvalidSnapshot
	}
	if decoder.More() {
		return ErrInvalidSnapshot
	}
	if file.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}

	restored := make(map[string][]*busEntry)
	for _, raw := range file.Entries {
		if strings.TrimSpace(raw.Name) == "" || raw.Generation <= 0 {
			return ErrInvalidSnapshot
		}
		switch raw.State {
		case BusActive:
			if raw.RetiredAt != 0 || raw.ReclaimedAt != 0 {
				return ErrInvalidSnapshot
			}
		case BusRetiring:
			if raw.RetiredAt == 0 || raw.ReclaimedAt != 0 {
				return ErrInvalidSnapshot
			}
		case BusReclaimed:
			if raw.RetiredAt == 0 || raw.ReclaimedAt == 0 || len(raw.Voices) != 0 {
				return ErrInvalidSnapshot
			}
		default:
			return ErrInvalidSnapshot
		}

		voices := append([]string(nil), raw.Voices...)
		sort.Strings(voices)
		voiceSet := make(map[string]struct{}, len(voices))
		for index, voice := range voices {
			if index > 0 && voices[index-1] == voice {
				return ErrInvalidSnapshot
			}
			voiceSet[voice] = struct{}{}
		}

		history := restored[raw.Name]
		if len(history) > 0 {
			last := history[len(history)-1]
			if raw.Generation != last.generation+1 {
				return ErrInvalidSnapshot
			}
			if last.state != BusReclaimed {
				return ErrInvalidSnapshot
			}
		} else if raw.Generation != 1 {
			return ErrInvalidSnapshot
		}

		restored[raw.Name] = append(history, &busEntry{
			name:        raw.Name,
			generation:  raw.Generation,
			state:       raw.State,
			retiredAt:   raw.RetiredAt,
			reclaimedAt: raw.ReclaimedAt,
			voiceSet:    voiceSet,
			voices:      voices,
		})
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = restored
	r.writes = file.Writes
	return nil
}

// Stats summarizes entries by state plus the number of bound voices and
// accepted writes.
func (r *BusGenerationRegistry) Stats() RegistryStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := RegistryStats{Writes: r.writes}
	for _, history := range r.entries {
		newest := history[len(history)-1]
		switch newest.state {
		case BusActive:
			stats.Active++
		case BusRetiring:
			stats.Retiring++
		case BusReclaimed:
			stats.Reclaimed++
		}
		stats.Voices += len(newest.voices)
	}
	return stats
}

// liveEntry returns the newest entry of a name while it can still be removed:
// active or retiring. Reclaimed and unknown names report no live entry.
func (r *BusGenerationRegistry) liveEntry(name string) (*busEntry, bool) {
	history := r.entries[name]
	if len(history) == 0 {
		return nil, false
	}
	newest := history[len(history)-1]
	if newest.state == BusReclaimed {
		return nil, false
	}
	return newest, true
}

// resolve validates a handle against the registry and returns the exact
// generation it identifies. The name and generation must both match the newest
// entry of the name; any mismatch is reported as a stale handle. Callers must
// hold r.mu, so the generation check and the subsequent operation are one
// atomic step.
func (r *BusGenerationRegistry) resolve(h Handle) (*busEntry, error) {
	if strings.TrimSpace(h.Name) == "" || h.Generation == 0 {
		return nil, ErrStaleHandle
	}
	history := r.entries[h.Name]
	if len(history) == 0 {
		return nil, ErrStaleHandle
	}
	newest := history[len(history)-1]
	if newest.generation != h.Generation {
		return nil, ErrStaleHandle
	}
	return newest, nil
}
