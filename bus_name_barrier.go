// Package task models a mixer that keeps bus names under a single active
// generation. Removing a name and creating the same name again inside one
// frame must be adjudicated by operation sequence, so a retired generation is
// never replaced before it drains and an old operation never overwrites the
// state a newer one already produced.
package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	// ErrSeqStale reports an operation whose sequence is not greater than the
	// highest sequence already accepted, or a drain watermark that moves back.
	ErrSeqStale = errors.New("operation sequence is stale")
	// ErrNameBusy reports a create that finds the wait list already full.
	ErrNameBusy = errors.New("bus name wait list is full")
	// ErrNameNotFound reports a name that has never been created or that has
	// no generation left to remove or recycle.
	ErrNameNotFound = errors.New("bus name not found")
	// ErrNameRetiring reports a recycle on a name that is not retiring.
	ErrNameRetiring = errors.New("bus name is not retiring")
	// ErrDuplicateActive reports a create on a name that still owns an active
	// generation.
	ErrDuplicateActive = errors.New("bus name already has an active generation")
	// ErrWaitLimit reports a wait limit that is not positive.
	ErrWaitLimit = errors.New("wait limit must be positive")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid bus name barrier snapshot")
)

// Event kinds reported by Drain.
const (
	// EventCreated marks a create that allocated a generation.
	EventCreated = "created"
	// EventWaiting marks a create that found the name retiring and entered the
	// wait list without a generation yet.
	EventWaiting = "waiting"
	// EventAllocated marks a waiting create that received a generation once the
	// old generation was recycled.
	EventAllocated = "allocated"
	// EventRemoved marks a name that moved into retiring.
	EventRemoved = "removed"
	// EventRecycled marks a retired generation that was recycled.
	EventRecycled = "recycled"
)

// Config carries the wait list ceiling of one barrier.
type Config struct {
	// WaitLimit is the maximum number of creates that may wait for a retired
	// generation to be recycled across all names.
	WaitLimit int
}

// Handle is the reply to one create request. Waiting reports that the name was
// retiring, so the request holds no generation yet.
type Handle struct {
	Name    string
	Gen     int
	Waiting bool
}

// NameEvent is one adjudicated name operation, ordered by the sequence that
// produced it.
type NameEvent struct {
	Seq  int
	Name string
	Gen  int
	Kind string
}

// NameView is one waiting create as seen by Waiting.
type NameView struct {
	Name string
	Seq  int
}

// Stats summarizes the names, generations and wait entries of one barrier.
type Stats struct {
	Names    int
	Active   int
	Retiring int
	Waiting  int
	Stale    int
}

// NameSnapshot is one name record inside a Snapshot.
type NameSnapshot struct {
	Name       string
	Gen        int
	Retiring   bool
	Waiting    bool
	WaitingSeq int
}

// Snapshot is the portable state of one barrier: name records, undrained
// events, the next generation counter, the highest accepted sequence and the
// settled drain watermark.
type Snapshot struct {
	Names     []NameSnapshot
	Events    []NameEvent
	NextGen   int
	LastSeq   int
	Watermark int
}

// BusNameBarrier serializes create, remove and recycle operations for the same
// set of names and keeps at most one active generation per name.
type BusNameBarrier struct {
	mu        sync.RWMutex
	waitLimit int

	records map[string]*nameState
	order   []string

	events    []NameEvent
	nextGen   int
	lastSeq   int
	watermark int
	stale     int
}

// nameState is the full lifecycle record of one bus name. A record is kept
// even after its generation is recycled, so the name stays known while it has
// no generation.
type nameState struct {
	gen        int
	retiring   bool
	waiting    bool
	waitingSeq int
}

// waitingCount reports how many names currently hold a waiting create. The
// caller must hold b.mu.
func (b *BusNameBarrier) waitingCount() int {
	count := 0
	for _, name := range b.order {
		if b.records[name].waiting {
			count++
		}
	}
	return count
}

// appendEvent records one adjudicated event. The caller must hold b.mu.
func (b *BusNameBarrier) appendEvent(event NameEvent) {
	b.events = append(b.events, event)
}

// sortEvents keeps the event log ordered by sequence. Submit operations
// already arrive in strictly increasing sequence order; recycle-time events
// carry an earlier sequence, so the log is re-sorted stably after a recycle.
// The caller must hold b.mu.
func (b *BusNameBarrier) sortEvents() {
	sort.SliceStable(b.events, func(i, j int) bool {
		return b.events[i].Seq < b.events[j].Seq
	})
}

// NewBusNameBarrier creates a barrier with the given wait list ceiling.
func NewBusNameBarrier(cfg Config) *BusNameBarrier {
	return &BusNameBarrier{
		waitLimit: cfg.WaitLimit,
		records:   make(map[string]*nameState),
		nextGen:   1,
	}
}

// SubmitCreate requests a generation for a name at the given operation
// sequence. A name that is retiring yields a waiting handle instead of a
// generation.
func (b *BusNameBarrier) SubmitCreate(name string, seq int) (Handle, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if seq <= b.lastSeq {
		b.stale++
		return Handle{}, ErrSeqStale
	}

	rec, known := b.records[name]
	if !known || (rec.gen == 0 && !rec.retiring) {
		gen := b.nextGen
		b.nextGen++
		if !known {
			rec = &nameState{}
			b.records[name] = rec
			b.order = append(b.order, name)
		}
		rec.gen = gen
		rec.retiring = false
		rec.waiting = false
		rec.waitingSeq = 0
		b.appendEvent(NameEvent{Seq: seq, Name: name, Gen: gen, Kind: EventCreated})
		b.lastSeq = seq
		return Handle{Name: name, Gen: gen}, nil
	}

	if !rec.retiring {
		return Handle{}, ErrDuplicateActive
	}

	// The name is retiring: creates wait for the old generation to be
	// recycled. At most one pending allocation is retained per name, so a
	// second waiting create coalesces onto the existing waiting request.
	if rec.waiting {
		b.lastSeq = seq
		return Handle{Name: name, Waiting: true}, nil
	}
	if b.waitingCount() >= b.waitLimit {
		return Handle{}, ErrNameBusy
	}
	rec.waiting = true
	rec.waitingSeq = seq
	b.appendEvent(NameEvent{Seq: seq, Name: name, Kind: EventWaiting})
	b.lastSeq = seq
	return Handle{Name: name, Waiting: true}, nil
}

// SubmitRemove retires a name at the given operation sequence.
func (b *BusNameBarrier) SubmitRemove(name string, seq int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if seq <= b.lastSeq {
		b.stale++
		return ErrSeqStale
	}

	rec, known := b.records[name]
	if !known || rec.gen == 0 {
		return ErrNameNotFound
	}

	b.lastSeq = seq
	if rec.retiring {
		return nil
	}
	rec.retiring = true
	b.appendEvent(NameEvent{Seq: seq, Name: name, Gen: rec.gen, Kind: EventRemoved})
	return nil
}

// Drain returns the adjudicated name events above the previous watermark up to
// the given sequence and advances the watermark.
func (b *BusNameBarrier) Drain(seq int) ([]NameEvent, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if seq < b.watermark {
		return nil, ErrSeqStale
	}

	firstPending := 0
	for firstPending < len(b.events) && b.events[firstPending].Seq <= b.watermark {
		firstPending++
	}
	b.events = b.events[firstPending:]

	upto := 0
	for upto < len(b.events) && b.events[upto].Seq <= seq {
		upto++
	}
	drained := append([]NameEvent(nil), b.events[:upto]...)
	b.events = b.events[upto:]
	b.watermark = seq
	return drained, nil
}

// Recycle releases the retired generation of a name; a waiting create for the
// same name receives the next generation.
func (b *BusNameBarrier) Recycle(name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	rec, known := b.records[name]
	if !known {
		return ErrNameNotFound
	}
	if !rec.retiring {
		if rec.gen == 0 {
			return nil
		}
		return ErrNameRetiring
	}

	oldGen := rec.gen
	b.appendEvent(NameEvent{Seq: b.lastSeq, Name: name, Gen: oldGen, Kind: EventRecycled})
	if rec.waiting {
		waitSeq := rec.waitingSeq
		gen := b.nextGen
		b.nextGen++
		rec.gen = gen
		rec.retiring = false
		rec.waiting = false
		rec.waitingSeq = 0
		b.appendEvent(NameEvent{Seq: waitSeq, Name: name, Gen: gen, Kind: EventAllocated})
	} else {
		rec.gen = 0
		rec.retiring = false
	}
	b.sortEvents()
	return nil
}

// Active reports the current generation of a name and whether one exists.
func (b *BusNameBarrier) Active(name string) (int, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	rec, known := b.records[name]
	if !known || rec.gen == 0 {
		return 0, false
	}
	return rec.gen, true
}

// Waiting lists the creates that wait for a retired generation, ordered by
// their operation sequence.
func (b *BusNameBarrier) Waiting() []NameView {
	b.mu.RLock()
	defer b.mu.RUnlock()

	views := make([]NameView, 0, b.waitingCount())
	for _, name := range b.order {
		rec := b.records[name]
		if rec.waiting {
			views = append(views, NameView{Name: name, Seq: rec.waitingSeq})
		}
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].Seq < views[j].Seq
	})
	return views
}

// Seq reports the highest accepted operation sequence.
func (b *BusNameBarrier) Seq() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.lastSeq
}

// SetWaitLimit replaces the wait list ceiling. Only positive limits are
// accepted.
func (b *BusNameBarrier) SetWaitLimit(n int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n <= 0 {
		return ErrWaitLimit
	}
	b.waitLimit = n
	return nil
}

// Snapshot captures the names, generations, wait entries and sequence
// watermarks of the barrier.
func (b *BusNameBarrier) Snapshot() (Snapshot, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	names := make([]NameSnapshot, 0, len(b.order))
	for _, name := range b.order {
		rec := b.records[name]
		names = append(names, NameSnapshot{
			Name:       name,
			Gen:        rec.gen,
			Retiring:   rec.retiring,
			Waiting:    rec.waiting,
			WaitingSeq: rec.waitingSeq,
		})
	}
	return Snapshot{
		Names:     names,
		Events:    append([]NameEvent(nil), b.events...),
		NextGen:   b.nextGen,
		LastSeq:   b.lastSeq,
		Watermark: b.watermark,
	}, nil
}

// Restore replaces the barrier state with the snapshot content.
func (b *BusNameBarrier) Restore(s Snapshot) error {
	if err := validateSnapshot(s); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	records := make(map[string]*nameState, len(s.Names))
	order := make([]string, 0, len(s.Names))
	for _, record := range s.Names {
		records[record.Name] = &nameState{
			gen:        record.Gen,
			retiring:   record.Retiring,
			waiting:    record.Waiting,
			waitingSeq: record.WaitingSeq,
		}
		order = append(order, record.Name)
	}
	events := append([]NameEvent(nil), s.Events...)
	sort.SliceStable(events, func(i, j int) bool {
		return events[i].Seq < events[j].Seq
	})

	b.records = records
	b.order = order
	b.events = events
	b.nextGen = s.NextGen
	b.lastSeq = s.LastSeq
	b.watermark = s.Watermark
	b.stale = 0
	return nil
}

// validateSnapshot rejects snapshots that break the barrier invariants before
// any live state is touched.
func validateSnapshot(s Snapshot) error {
	if s.NextGen < 1 || s.LastSeq < 0 || s.Watermark < 0 {
		return ErrInvalidSnapshot
	}

	known := make(map[string]struct{}, len(s.Names))
	for _, record := range s.Names {
		if record.Name == "" {
			return ErrInvalidSnapshot
		}
		if _, dup := known[record.Name]; dup {
			return ErrInvalidSnapshot
		}
		known[record.Name] = struct{}{}

		if record.Gen < 0 || record.Gen >= s.NextGen {
			return ErrInvalidSnapshot
		}
		if record.Retiring && record.Gen == 0 {
			return ErrInvalidSnapshot
		}
		if record.Waiting && (!record.Retiring || record.WaitingSeq <= 0 || record.WaitingSeq > s.LastSeq) {
			return ErrInvalidSnapshot
		}
		if !record.Waiting && record.WaitingSeq != 0 {
			return ErrInvalidSnapshot
		}
	}

	kinds := map[string]bool{
		EventCreated:   true,
		EventWaiting:   true,
		EventAllocated: true,
		EventRemoved:   true,
		EventRecycled:  true,
	}
	for _, event := range s.Events {
		if !kinds[event.Kind] || event.Seq < 0 || event.Seq <= s.Watermark {
			return ErrInvalidSnapshot
		}
		if event.Gen < 0 || event.Gen >= s.NextGen {
			return ErrInvalidSnapshot
		}
		if _, ok := known[event.Name]; !ok {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

// Stats summarizes the names by state together with the stale rejections.
func (b *BusNameBarrier) Stats() Stats {
	b.mu.RLock()
	defer b.mu.RUnlock()

	stats := Stats{Stale: b.stale}
	for _, name := range b.order {
		rec := b.records[name]
		stats.Names++
		switch {
		case rec.retiring:
			stats.Retiring++
		case rec.gen > 0:
			stats.Active++
		}
		if rec.waiting {
			stats.Waiting++
		}
	}
	return stats
}
