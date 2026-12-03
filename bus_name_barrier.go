// Package task models a mixer that keeps bus names under a single active
// generation. Removing a name and creating the same name again inside one
// frame must be adjudicated by operation sequence, so a retired generation is
// never replaced before it drains and an old operation never overwrites the
// state a newer one already produced.
package task

import "errors"

// errNotImplemented marks every entry point whose behaviour still has to be
// written.
var errNotImplemented = errors.New("not implemented")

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
	waitLimit int
}

// NewBusNameBarrier creates a barrier with the given wait list ceiling.
func NewBusNameBarrier(cfg Config) *BusNameBarrier {
	return &BusNameBarrier{waitLimit: cfg.WaitLimit}
}

// SubmitCreate requests a generation for a name at the given operation
// sequence. A name that is retiring yields a waiting handle instead of a
// generation.
func (b *BusNameBarrier) SubmitCreate(name string, seq int) (Handle, error) {
	return Handle{}, errNotImplemented
}

// SubmitRemove retires a name at the given operation sequence.
func (b *BusNameBarrier) SubmitRemove(name string, seq int) error {
	return errNotImplemented
}

// Drain returns the adjudicated name events above the previous watermark up to
// the given sequence and advances the watermark.
func (b *BusNameBarrier) Drain(seq int) ([]NameEvent, error) {
	return nil, errNotImplemented
}

// Recycle releases the retired generation of a name; a waiting create for the
// same name receives the next generation.
func (b *BusNameBarrier) Recycle(name string) error {
	return errNotImplemented
}

// Active reports the current generation of a name and whether one exists.
func (b *BusNameBarrier) Active(name string) (int, bool) {
	return 0, false
}

// Waiting lists the creates that wait for a retired generation, ordered by
// their operation sequence.
func (b *BusNameBarrier) Waiting() []NameView {
	return nil
}

// Seq reports the highest accepted operation sequence.
func (b *BusNameBarrier) Seq() int {
	return 0
}

// SetWaitLimit replaces the wait list ceiling. Only positive limits are
// accepted.
func (b *BusNameBarrier) SetWaitLimit(n int) error {
	return errNotImplemented
}

// Snapshot captures the names, generations, wait entries and sequence
// watermarks of the barrier.
func (b *BusNameBarrier) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the barrier state with the snapshot content.
func (b *BusNameBarrier) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the names by state together with the stale rejections.
func (b *BusNameBarrier) Stats() Stats {
	return Stats{}
}
