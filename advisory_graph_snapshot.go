package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Sentinel errors reported by the advisory graph.
var (
	// ErrAdvisoryNotFound reports an advisory identity the graph does not hold,
	// or one that can no longer take part in a replacement because it was
	// withdrawn or already replaced.
	ErrAdvisoryNotFound = errors.New("advisory not found")
	// ErrFrozen reports a write attempted while the graph is frozen.
	ErrFrozen = errors.New("advisory graph is frozen")
	// ErrRestoreBusy reports a second restore started while one is running.
	ErrRestoreBusy = errors.New("snapshot restore is already running")
	// ErrSnapshotCorrupt reports snapshot content that is structurally broken.
	ErrSnapshotCorrupt = errors.New("snapshot content is corrupt")
	// ErrInvalidSnapshot reports a snapshot whose version or fields do not fit.
	ErrInvalidSnapshot = errors.New("snapshot version or fields are invalid")
	// ErrEventGap reports an event sequence with a missing number.
	ErrEventGap = errors.New("event sequence has a gap")
	// ErrEventOrder reports an event sequence that regresses or repeats.
	ErrEventOrder = errors.New("event sequence is out of order")
	// ErrInvalidAdvisory reports a blank advisory identity.
	ErrInvalidAdvisory = errors.New("advisory identity is blank")
)

// Event kinds recorded by the graph.
const (
	EventAdd       = "add"
	EventSupersede = "supersede"
	EventWithdraw  = "withdraw"
	EventAlias     = "alias"
	EventFreeze    = "freeze"
	EventUnfreeze  = "unfreeze"
	EventRestore   = "restore"
	EventReject    = "reject"
)

// EdgeSupersedes marks an edge that points from a replaced advisory towards
// the advisory that replaces it.
const EdgeSupersedes = "supersedes"

// SnapshotVersion is the only snapshot layout accepted by Restore.
const SnapshotVersion = 1

// Node is the public view of one advisory.
type Node struct {
	ID           string
	Title        string
	Withdrawn    bool
	SupersededBy string
}

// Edge is the public view of one replacement relation.
type Edge struct {
	From string
	To   string
	Kind string
}

// Event is one entry of the append-only event record.
type Event struct {
	Seq    int
	Kind   string
	Target string
}

// Stats summarizes the current graph.
type Stats struct {
	Nodes    int
	Edges    int
	Aliases  int
	Events   int
	Restored int
}

// Alias records that one advisory identity was folded into a representative.
type Alias struct {
	ID             string
	Representative string
}

// Snapshot is the complete, replayable image of one graph.
type Snapshot struct {
	Version int
	Seq     int
	Nodes   []Node
	Edges   []Edge
	Aliases []Alias
	Events  []Event
}

// AdvisoryGraphSnapshot keeps a state graph of security advisories together
// with their replacements, aliases and the append-only event record that
// produced it.
type AdvisoryGraphSnapshot struct {
}

// NewAdvisoryGraphSnapshot creates an empty graph.
func NewAdvisoryGraphSnapshot() *AdvisoryGraphSnapshot {
	return &AdvisoryGraphSnapshot{}
}

// AddAdvisory records one advisory. Re-adding a known identity is a no-op.
func (g *AdvisoryGraphSnapshot) AddAdvisory(id, title string) error {
	return errNotImplemented
}

// Supersede records that newID replaces oldID.
func (g *AdvisoryGraphSnapshot) Supersede(oldID, newID string) error {
	return errNotImplemented
}

// Withdraw marks one advisory as withdrawn. Repeating the call is a no-op and
// existing edges stay untouched.
func (g *AdvisoryGraphSnapshot) Withdraw(id string) error {
	return errNotImplemented
}

// MergeAlias folds two advisory identities into one alias class.
func (g *AdvisoryGraphSnapshot) MergeAlias(a, b string) error {
	return errNotImplemented
}

// Freeze stops every write until Unfreeze is called.
func (g *AdvisoryGraphSnapshot) Freeze() error {
	return errNotImplemented
}

// Unfreeze releases a frozen graph.
func (g *AdvisoryGraphSnapshot) Unfreeze() error {
	return errNotImplemented
}

// Snapshot captures nodes, replacement edges, alias classes and the event
// record of the whole graph.
func (g *AdvisoryGraphSnapshot) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Validate checks the shape of a snapshot without touching live state.
func (g *AdvisoryGraphSnapshot) Validate(snap Snapshot) error {
	return errNotImplemented
}

// Restore rebuilds the graph by replaying the recorded events in sequence
// order and then checks the recomputed references against the snapshot.
func (g *AdvisoryGraphSnapshot) Restore(snap Snapshot) error {
	return errNotImplemented
}

// Replay applies a contiguous run of recorded events on top of the current
// watermark. The batch is applied completely or not at all.
func (g *AdvisoryGraphSnapshot) Replay(events []Event) error {
	return errNotImplemented
}

// EventSeq reports the highest event number that was recorded.
func (g *AdvisoryGraphSnapshot) EventSeq() int {
	return 0
}

// Nodes reports the current advisory view.
func (g *AdvisoryGraphSnapshot) Nodes() []Node {
	return nil
}

// Edges reports the current replacement edges.
func (g *AdvisoryGraphSnapshot) Edges() []Edge {
	return nil
}

// Events reports the recorded events.
func (g *AdvisoryGraphSnapshot) Events() []Event {
	return nil
}

// Stats summarizes the graph.
func (g *AdvisoryGraphSnapshot) Stats() Stats {
	return Stats{}
}
