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

import "errors"

// errNotImplemented marks every entry point whose behaviour still has to be
// written.
var errNotImplemented = errors.New("not implemented")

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
	maxBuses   int
	drainTicks int64
}

// NewBusGenerationSnapshot creates a manager that holds at most maxBuses
// active plus retiring buses and drains a retiring bus for drainTicks logical
// ticks before recycling it. A drain window of zero recycles a bus at once.
func NewBusGenerationSnapshot(maxBuses int, drainTicks int64) *BusGenerationSnapshot {
	return &BusGenerationSnapshot{maxBuses: maxBuses, drainTicks: drainTicks}
}

// Create creates a new incarnation of a bus name and returns its handle. A
// name whose current incarnation is active or retiring is refused, and so is a
// create that would exceed the bus limit.
func (b *BusGenerationSnapshot) Create(name string) (Handle, error) {
	return Handle{}, errNotImplemented
}

// Recycle starts the retirement of an active bus. A retiring bus is refused,
// and so is a bus whose current incarnation is already recycled.
func (b *BusGenerationSnapshot) Recycle(name string) error {
	return errNotImplemented
}

// Bind binds a voice to the bus named by the handle after checking the handle
// generation and the bus state.
func (b *BusGenerationSnapshot) Bind(h Handle, voiceID string) error {
	return errNotImplemented
}

// Unbind removes a voice from the bus named by the handle after checking the
// handle generation and the bus state.
func (b *BusGenerationSnapshot) Unbind(h Handle, voiceID string) error {
	return errNotImplemented
}

// State reports the state of the current incarnation of a bus.
func (b *BusGenerationSnapshot) State(name string) (BusState, error) {
	return "", errNotImplemented
}

// Generation reports the generation of the current incarnation of a bus.
func (b *BusGenerationSnapshot) Generation(name string) (int, error) {
	return 0, errNotImplemented
}

// Capture returns a snapshot of every bus record, the generation counter and
// the configuration.
func (b *BusGenerationSnapshot) Capture() (GenSnapshot, error) {
	return GenSnapshot{}, errNotImplemented
}

// Validate checks that a snapshot is structurally complete, that its
// generation counter is not behind any record and that retiring and recycled
// records carry a drain deadline.
func (b *BusGenerationSnapshot) Validate(s GenSnapshot) error {
	return errNotImplemented
}

// Restore replays a snapshot over the running state. Records of a newer
// incarnation are never rolled back, recycled buses stay recycled, retiring
// buses keep their drain deadline and new records are kept.
func (b *BusGenerationSnapshot) Restore(s GenSnapshot) error {
	return errNotImplemented
}

// Stats summarizes the manager by records, states, voices and generation.
func (b *BusGenerationSnapshot) Stats() BusStats {
	return BusStats{}
}
