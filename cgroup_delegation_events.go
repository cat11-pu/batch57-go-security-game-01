package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrNodeNotFound reports a delegated path that was never observed.
	ErrNodeNotFound = errors.New("delegated node is not registered")
	// ErrInvalidTick reports a negative logical tick or one that moves back
	// relative to the newest accepted tick.
	ErrInvalidTick = errors.New("logical tick is negative or moved backwards")
	// ErrSubUnknown reports a subscription identifier that was never registered.
	ErrSubUnknown = errors.New("subscription is not registered")
	// ErrCursorExpired reports a cursor that fell behind the retained window and
	// therefore needs a full rebuild instead of an incremental read.
	ErrCursorExpired = errors.New("cursor is behind the retained window")
	// ErrCursorAhead reports a cursor outside the range a subscription may move
	// to; cursors only move forward and never past the newest event.
	ErrCursorAhead = errors.New("cursor is outside the allowed range")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid event cursor snapshot")
)

// SubtreeEvent is one merged activity event of a delegated subtree keyed by a
// logical tick. Seq is a 1-based number that grows monotonically, Active is the
// final activity value of the tick, Terminal marks that the node dropped from
// active to idle within the tick and Transitions is the number of activity
// changes folded into the event.
type SubtreeEvent struct {
	Seq         uint64
	Path        string
	Active      bool
	Terminal    bool
	Tick        int64
	Transitions int
}

// NodeView is the live activity view of one delegated path.
type NodeView struct {
	Path        string
	Active      bool
	Transitions int
	LastTick    int64
}

// Stats summarizes the event window and subscription cursors of one cursor.
type Stats struct {
	Nodes         int
	Events        int
	Subscriptions int
	Transitions   int
	Dropped       int
	LatestTick    int64
	LatestSeq     uint64
}

// Snapshot is a consistent copy of the event window, the open tick, the
// subscription cursors and the transition counters.
type Snapshot struct {
	RetainTicks   int
	LatestTick    int64
	LatestSeq     uint64
	PrunedThrough uint64
	Transitions   int
	Dropped       int
	Events        []SubtreeEvent
	Open          []SubtreeEvent
	Cursors       map[string]uint64
	Nodes         map[string]NodeView
}

// DelegationEventCursor folds delegated-subtree activity into one event per
// logical tick and tracks one cursor per subscriber.
type DelegationEventCursor struct {
	retainTicks int
}

// NewDelegationEventCursor creates a cursor that retains at least retainTicks
// logical ticks of merged events.
func NewDelegationEventCursor(retainTicks int) *DelegationEventCursor {
	if retainTicks < 1 {
		retainTicks = 1
	}
	return &DelegationEventCursor{retainTicks: retainTicks}
}

// SetActive records one activity observation for a delegated path at a logical
// tick. The first observation of a path registers it.
func (d *DelegationEventCursor) SetActive(path string, active bool, tick int64) error {
	return errNotImplemented
}

// Subscribe registers a subscriber at the given cursor. Repeating the same
// subscription identifier keeps a single cursor.
func (d *DelegationEventCursor) Subscribe(sub string, cursor uint64) error {
	return errNotImplemented
}

// Poll returns at most max events after the subscription cursor in ascending
// order without advancing the cursor.
func (d *DelegationEventCursor) Poll(sub string, max int) ([]SubtreeEvent, error) {
	return nil, errNotImplemented
}

// Ack moves the subscription cursor forward to the given event number.
func (d *DelegationEventCursor) Ack(sub string, cursor uint64) error {
	return errNotImplemented
}

// Cursor reports the current cursor of a subscription.
func (d *DelegationEventCursor) Cursor(sub string) (uint64, bool) {
	return 0, false
}

// GetNode reports the live activity view of one delegated path.
func (d *DelegationEventCursor) GetNode(path string) (NodeView, error) {
	return NodeView{}, errNotImplemented
}

// Pending reports how many events of a subscription are not acknowledged yet.
func (d *DelegationEventCursor) Pending(sub string) (int, bool) {
	return 0, false
}

// Snapshot copies the event window, the open tick and every subscription.
func (d *DelegationEventCursor) Snapshot() Snapshot {
	return Snapshot{}
}

// Restore replaces the cursor state with the snapshot content.
func (d *DelegationEventCursor) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes nodes, retained events and subscriptions.
func (d *DelegationEventCursor) Stats() Stats {
	return Stats{}
}
