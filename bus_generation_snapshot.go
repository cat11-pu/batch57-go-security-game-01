// Package task models how a mixer keeps one logical bus name across several
// incarnations. A bus is created at one generation, may retire with a drain
// deadline, is finally recycled, and may then be created again under the same
// name at the next generation. Every handle carries the generation it was
// created at, so a handle from an older incarnation never reaches a newer one.
// A generation snapshot captures every record with its name, generation,
// state, drain deadline and bound voices; a restore only replays the
// generation that is already running, keeps recycled buses recycled, keeps the
// drain deadline of a retiring bus and never rolls back a newer incarnation.
package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrBusNotFound reports an unknown bus name.
	ErrBusNotFound = errors.New("bus not found")
	// ErrBusRetired reports a bus whose current incarnation is already
	// recycled, so it accepts neither writes nor another recycle.
	ErrBusRetired = errors.New("bus already recycled")
	// ErrBusRetiring reports a bus that is still draining, so it cannot be
	// recycled a second time.
	ErrBusRetiring = errors.New("bus is still retiring")
	// ErrBusExists reports a create for a name whose current incarnation is
	// active or retiring.
	ErrBusExists = errors.New("bus name is still in use")
	// ErrBusLimit reports that the configured number of live buses, active
	// plus retiring, is already reached.
	ErrBusLimit = errors.New("bus limit reached")
	// ErrBusInvalid reports a blank bus name.
	ErrBusInvalid = errors.New("invalid bus name")
	// ErrStaleHandle reports a handle whose generation does not match the
	// current incarnation of its bus.
	ErrStaleHandle = errors.New("stale bus handle")
	// ErrVoiceBound reports a voice that is already bound to another bus.
	ErrVoiceBound = errors.New("voice already bound to another bus")
	// ErrVoiceNotFound reports a voice that is not bound to the bus named by
	// the handle.
	ErrVoiceNotFound = errors.New("voice is not bound to this bus")
	// ErrVoiceInvalid reports a blank voice identifier.
	ErrVoiceInvalid = errors.New("invalid voice id")
	// ErrSnapshotInvalid reports a snapshot that is structurally incomplete,
	// whose generation counter runs behind a record, or whose retiring and
	// recycled records carry no drain deadline.
	ErrSnapshotInvalid = errors.New("invalid generation snapshot")
	// ErrGenerationRegression reports a snapshot captured at a generation
	// newer than the one currently running.
	ErrGenerationRegression = errors.New("snapshot generation is newer than the current generation")
	// ErrRestoreConflict reports a restore that would leave one voice bound to
	// two live buses at the same time.
	ErrRestoreConflict = errors.New("restore would bind one voice to two live buses")
)

// Handle identifies one incarnation of a bus. The generation is fixed when the
// handle is created; a handle from an older incarnation never reaches the
// current one.
type Handle struct {
	// Bus is the bus name.
	Bus string
	// Generation is the incarnation the handle was created at.
	Generation int
}

// BusState is the state of one bus incarnation.
type BusState string

const (
	// BusActive is a bus that accepts writes.
	BusActive BusState = "active"
	// BusRetiring is a bus that still accepts writes while its drain window
	// runs; a write never moves the window later.
	BusRetiring BusState = "retiring"
	// BusRecycled is a bus whose drain window has passed. Its record and
	// bindings stay as history, it accepts no writes and it cannot be
	// recycled again.
	BusRecycled BusState = "recycled"
)

// BusRecord is one bus incarnation as stored in a snapshot.
type BusRecord struct {
	// Name is the bus name.
	Name string
	// Generation is the incarnation number of this record.
	Generation int
	// State is the state of this incarnation.
	State BusState
	// DrainUntil is the logical tick at which a retiring record becomes
	// recycled. Active records carry zero.
	DrainUntil int64
	// Voices lists the voices bound to this incarnation, in binding order.
	Voices []string
}

// GenSnapshot is the full picture of one manager at capture time: every bus
// record including recycled history, the generation counter and the
// configuration.
type GenSnapshot struct {
	// Generation is the generation counter at capture time.
	Generation int
	// MaxBuses is the configured limit on active plus retiring buses.
	MaxBuses int
	// DrainTicks is the configured drain window length.
	DrainTicks int64
	// Records holds one entry per bus incarnation.
	Records []BusRecord
}

// BusStats summarizes one manager. Active, Retiring and Recycled count every
// record, so recycled history stays visible; Voices counts the distinct voices
// still bound to a record that is not recycled.
type BusStats struct {
	// Names is the number of distinct bus names with at least one record.
	Names int
	// Records is the number of bus incarnations ever created or restored.
	Records int
	// Active is the number of records in the active state.
	Active int
	// Retiring is the number of records in the retiring state.
	Retiring int
	// Recycled is the number of records in the recycled state.
	Recycled int
	// Voices is the number of distinct voices bound to a live record.
	Voices int
	// Generation is the current generation counter.
	Generation int
}

// BusGenerationSnapshot keeps bus incarnations by name and generation, hands
// out generation-bound handles and captures or restores whole snapshots.
type BusGenerationSnapshot struct {
	mu         sync.Mutex
	maxBuses   int
	drainTicks int64
	generation int
	logicalNow int64
	byName     map[string][]*busRecord
}

// busRecord is the mutable in-memory form of one bus incarnation. Records for
// a name are kept in generation order, with the last record being the current
// incarnation used by State, Generation and handle lookup.
type busRecord struct {
	name       string
	generation int
	state      BusState
	drainUntil int64
	voices     []string
}

// NewBusGenerationSnapshot creates a manager that holds at most maxBuses
// active plus retiring buses and drains a retiring bus for drainTicks logical
// ticks before recycling it. A drain window of zero recycles a bus at once.
func NewBusGenerationSnapshot(maxBuses int, drainTicks int64) *BusGenerationSnapshot {
	if maxBuses < 0 {
		maxBuses = 0
	}
	if drainTicks < 0 {
		drainTicks = 0
	}
	return &BusGenerationSnapshot{
		maxBuses:   maxBuses,
		drainTicks: drainTicks,
		byName:     make(map[string][]*busRecord),
	}
}

// Create creates a new incarnation of a bus name and returns its handle. A
// name whose current incarnation is active or retiring is refused, and so is a
// create that would exceed the bus limit.
func (b *BusGenerationSnapshot) Create(name string) (Handle, error) {
	if strings.TrimSpace(name) == "" {
		return Handle{}, ErrBusInvalid
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.advanceLocked()

	if history := b.byName[name]; len(history) > 0 {
		current := history[len(history)-1]
		if current.state == BusActive || current.state == BusRetiring {
			return Handle{}, ErrBusExists
		}
	}
	if b.liveCountLocked() >= b.maxBuses {
		return Handle{}, ErrBusLimit
	}

	generation := 1
	if history := b.byName[name]; len(history) > 0 {
		generation = history[len(history)-1].generation + 1
	}
	if generation > b.generation {
		b.generation = generation
	}
	record := &busRecord{
		name:       name,
		generation: generation,
		state:      BusActive,
	}
	b.byName[name] = append(b.byName[name], record)
	return Handle{Bus: name, Generation: record.generation}, nil
}

// Recycle starts the retirement of an active bus. A retiring bus is refused,
// and so is a bus whose current incarnation is already recycled.
func (b *BusGenerationSnapshot) Recycle(name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.advanceLocked()

	current, ok := b.currentLocked(name)
	if !ok {
		return ErrBusNotFound
	}
	switch current.state {
	case BusActive:
		current.state = BusRetiring
		current.drainUntil = b.logicalNow + b.drainTicks
		if b.drainTicks <= 0 || current.drainUntil <= b.logicalNow {
			current.state = BusRecycled
		}
		return nil
	case BusRetiring:
		return ErrBusRetiring
	case BusRecycled:
		return ErrBusRetired
	default:
		return ErrSnapshotInvalid
	}
}

// Bind binds a voice to the bus named by the handle after checking the handle
// generation and the bus state.
func (b *BusGenerationSnapshot) Bind(h Handle, voiceID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.advanceLocked()

	record, err := b.resolveWriteHandleLocked(h)
	if err != nil {
		return err
	}
	if strings.TrimSpace(voiceID) == "" {
		return ErrVoiceInvalid
	}

	for _, voice := range record.voices {
		if voice == voiceID {
			return nil
		}
	}
	for _, history := range b.byName {
		for _, other := range history {
			if other == record || other.state == BusRecycled {
				continue
			}
			for _, voice := range other.voices {
				if voice == voiceID {
					return ErrVoiceBound
				}
			}
		}
	}

	record.voices = append(record.voices, voiceID)
	return nil
}

// Unbind removes a voice from the bus named by the handle after checking the
// handle generation and the bus state.
func (b *BusGenerationSnapshot) Unbind(h Handle, voiceID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.advanceLocked()

	record, err := b.resolveWriteHandleLocked(h)
	if err != nil {
		return err
	}
	if strings.TrimSpace(voiceID) == "" {
		return ErrVoiceInvalid
	}
	for i, voice := range record.voices {
		if voice == voiceID {
			record.voices = append(record.voices[:i], record.voices[i+1:]...)
			return nil
		}
	}
	return ErrVoiceNotFound
}

// State reports the state of the current incarnation of a bus.
func (b *BusGenerationSnapshot) State(name string) (BusState, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refreshLocked()

	current, ok := b.currentLocked(name)
	if !ok {
		return "", ErrBusNotFound
	}
	return current.state, nil
}

// Generation reports the generation of the current incarnation of a bus.
func (b *BusGenerationSnapshot) Generation(name string) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refreshLocked()

	current, ok := b.currentLocked(name)
	if !ok {
		return 0, ErrBusNotFound
	}
	return current.generation, nil
}

// Capture returns a snapshot of every bus record, the generation counter and
// the configuration.
func (b *BusGenerationSnapshot) Capture() (GenSnapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refreshLocked()

	snap := GenSnapshot{
		Generation: b.generation,
		MaxBuses:   b.maxBuses,
		DrainTicks: b.drainTicks,
		Records:    make([]BusRecord, 0, b.recordCountLocked()),
	}
	names := make([]string, 0, len(b.byName))
	for name := range b.byName {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		history := b.byName[name]
		for _, record := range history {
			snap.Records = append(snap.Records, BusRecord{
				Name:       record.name,
				Generation: record.generation,
				State:      record.state,
				DrainUntil: record.drainUntil,
				Voices:     append([]string(nil), record.voices...),
			})
		}
	}
	return snap, nil
}

// Validate checks that a snapshot is structurally complete, that its
// generation counter is not behind any record and that retiring and recycled
// records carry a drain deadline.
func (b *BusGenerationSnapshot) Validate(s GenSnapshot) error {
	if s.Generation < 0 || s.MaxBuses < 0 || s.DrainTicks < 0 {
		return ErrSnapshotInvalid
	}

	type recordKey struct {
		name       string
		generation int
	}

	seen := make(map[recordKey]struct{}, len(s.Records))
	nameRecords := make(map[string][]BusRecord, len(s.Records))
	liveCount := 0
	for _, record := range s.Records {
		if strings.TrimSpace(record.Name) == "" {
			return ErrSnapshotInvalid
		}
		if record.Generation <= 0 || record.Generation > s.Generation {
			return ErrSnapshotInvalid
		}

		key := recordKey{name: record.Name, generation: record.Generation}
		if _, exists := seen[key]; exists {
			return ErrSnapshotInvalid
		}
		seen[key] = struct{}{}

		switch record.State {
		case BusActive, BusRetiring:
			liveCount++
		case BusRecycled:
		default:
			return ErrSnapshotInvalid
		}
		if (record.State == BusRetiring || record.State == BusRecycled) && record.DrainUntil <= 0 {
			return ErrSnapshotInvalid
		}

		voices := make(map[string]struct{}, len(record.Voices))
		for _, voice := range record.Voices {
			if strings.TrimSpace(voice) == "" {
				return ErrSnapshotInvalid
			}
			if _, exists := voices[voice]; exists {
				return ErrSnapshotInvalid
			}
			voices[voice] = struct{}{}
		}
		nameRecords[record.Name] = append(nameRecords[record.Name], record)
	}

	if liveCount > s.MaxBuses {
		return ErrSnapshotInvalid
	}

	for _, records := range nameRecords {
		newest := 0
		live := 0
		for _, record := range records {
			if record.Generation > newest {
				newest = record.Generation
			}
		}
		for _, record := range records {
			if record.State == BusActive || record.State == BusRetiring {
				if record.Generation < newest {
					return ErrSnapshotInvalid
				}
				live++
			}
		}
		if live > 1 {
			return ErrSnapshotInvalid
		}
	}

	return nil
}

// Restore replays a snapshot over the running state. Records of a newer
// incarnation are never rolled back, recycled buses stay recycled, retiring
// buses keep their drain deadline and new records are kept.
func (b *BusGenerationSnapshot) Restore(s GenSnapshot) error {
	if err := b.Validate(s); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.refreshLocked()
	if s.Generation > b.generation {
		return ErrGenerationRegression
	}

	records := b.cloneLocked()
	for _, snapshotRecord := range s.Records {
		history := records[snapshotRecord.Name]
		var current *busRecord
		for _, record := range history {
			if record.generation == snapshotRecord.Generation {
				current = record
				break
			}
		}

		if current == nil {
			current = &busRecord{
				name:       snapshotRecord.Name,
				generation: snapshotRecord.Generation,
				state:      snapshotRecord.State,
				drainUntil: snapshotRecord.DrainUntil,
				voices:     append([]string(nil), snapshotRecord.Voices...),
			}
			if current.state == BusActive {
				current.drainUntil = 0
			}
			records[snapshotRecord.Name] = append(records[snapshotRecord.Name], current)
		} else {
			mergeRecord(current, snapshotRecord)
		}
	}

	for name := range records {
		sortRecords(records[name])
		normalizeHistory(records[name], b.logicalNow)
	}

	if countLive(records) > b.maxBuses {
		return ErrBusLimit
	}
	if hasLiveVoiceConflict(records) {
		return ErrRestoreConflict
	}

	b.byName = records
	return nil
}

// Stats summarizes the manager by records, states, voices and generation.
func (b *BusGenerationSnapshot) Stats() BusStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refreshLocked()

	stats := BusStats{
		Names:      len(b.byName),
		Generation: b.generation,
	}
	for _, history := range b.byName {
		stats.Records += len(history)
		for _, record := range history {
			switch record.state {
			case BusActive:
				stats.Active++
			case BusRetiring:
				stats.Retiring++
			case BusRecycled:
				stats.Recycled++
			}
		}
	}

	liveVoices := make(map[string]struct{})
	for _, history := range b.byName {
		for _, record := range history {
			if record.state == BusRecycled {
				continue
			}
			for _, voice := range record.voices {
				liveVoices[voice] = struct{}{}
			}
		}
	}
	stats.Voices = len(liveVoices)
	return stats
}

// advanceLocked moves the logical mixer clock forward and applies deadlines
// that have elapsed. Mutating operations use it so a finite drain eventually
// completes even though callers do not provide a separate clock API.
func (b *BusGenerationSnapshot) advanceLocked() {
	b.logicalNow++
	b.refreshLocked()
}

func (b *BusGenerationSnapshot) refreshLocked() {
	for _, history := range b.byName {
		for _, record := range history {
			if record.state == BusRetiring && record.drainUntil <= b.logicalNow {
				record.state = BusRecycled
			}
		}
	}
}

func (b *BusGenerationSnapshot) currentLocked(name string) (*busRecord, bool) {
	history := b.byName[name]
	if len(history) == 0 {
		return nil, false
	}
	return history[len(history)-1], true
}

func (b *BusGenerationSnapshot) resolveWriteHandleLocked(h Handle) (*busRecord, error) {
	current, ok := b.currentLocked(h.Bus)
	if !ok {
		return nil, ErrBusNotFound
	}
	if h.Generation != current.generation {
		return nil, ErrStaleHandle
	}
	if current.state == BusRecycled {
		return nil, ErrBusRetired
	}
	return current, nil
}

func (b *BusGenerationSnapshot) liveCountLocked() int {
	count := 0
	for _, history := range b.byName {
		for _, record := range history {
			if record.state == BusActive || record.state == BusRetiring {
				count++
			}
		}
	}
	return count
}

func (b *BusGenerationSnapshot) recordCountLocked() int {
	count := 0
	for _, history := range b.byName {
		count += len(history)
	}
	return count
}

func (b *BusGenerationSnapshot) cloneLocked() map[string][]*busRecord {
	clone := make(map[string][]*busRecord, len(b.byName))
	for name, history := range b.byName {
		records := make([]*busRecord, len(history))
		for i, record := range history {
			copied := *record
			copied.voices = append([]string(nil), record.voices...)
			records[i] = &copied
		}
		clone[name] = records
	}
	return clone
}

func mergeRecord(current *busRecord, snapshot BusRecord) {
	state := current.state
	if stateRank(snapshot.State) > stateRank(state) {
		state = snapshot.State
	}

	drainUntil := current.drainUntil
	if snapshot.DrainUntil > drainUntil {
		drainUntil = snapshot.DrainUntil
	}
	switch state {
	case BusActive:
		drainUntil = 0
	case BusRetiring:
		if drainUntil <= 0 {
			drainUntil = snapshot.DrainUntil
		}
	}

	seen := make(map[string]struct{}, len(current.voices)+len(snapshot.Voices))
	for _, voice := range current.voices {
		seen[voice] = struct{}{}
	}
	for _, voice := range snapshot.Voices {
		if _, exists := seen[voice]; exists {
			continue
		}
		seen[voice] = struct{}{}
		current.voices = append(current.voices, voice)
	}

	current.state = state
	current.drainUntil = drainUntil
}

func stateRank(state BusState) int {
	switch state {
	case BusActive:
		return 0
	case BusRetiring:
		return 1
	case BusRecycled:
		return 2
	default:
		return -1
	}
}

func sortRecords(records []*busRecord) {
	sort.Slice(records, func(i, j int) bool {
		return records[i].generation < records[j].generation
	})
}

func normalizeHistory(history []*busRecord, now int64) {
	if len(history) == 0 {
		return
	}
	newest := history[len(history)-1].generation
	for _, record := range history {
		if record.generation >= newest {
			continue
		}
		if record.state == BusActive || record.state == BusRetiring {
			record.state = BusRecycled
			if record.drainUntil <= 0 {
				record.drainUntil = now
			}
		}
	}
}

func countLive(records map[string][]*busRecord) int {
	count := 0
	for _, history := range records {
		for _, record := range history {
			if record.state == BusActive || record.state == BusRetiring {
				count++
			}
		}
	}
	return count
}

func hasLiveVoiceConflict(records map[string][]*busRecord) bool {
	owners := make(map[string]*busRecord)
	for _, history := range records {
		for _, record := range history {
			if record.state == BusRecycled {
				continue
			}
			for _, voice := range record.voices {
				if owner, exists := owners[voice]; exists && owner != record {
					return true
				}
				owners[voice] = record
			}
		}
	}
	return false
}
