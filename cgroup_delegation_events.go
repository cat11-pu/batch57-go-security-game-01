package task

import (
	"errors"
	"sort"
	"sync"
)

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
	mu            sync.RWMutex
	retainTicks   int
	latestTick    int64
	latestSeq     uint64
	prunedThrough uint64
	transitions   int
	dropped       int
	events        []SubtreeEvent
	open          map[string]uint64
	cursors       map[string]uint64
	nodes         map[string]NodeView
}

// NewDelegationEventCursor creates a cursor that retains at least retainTicks
// logical ticks of merged events.
func NewDelegationEventCursor(retainTicks int) *DelegationEventCursor {
	if retainTicks < 1 {
		retainTicks = 1
	}
	return &DelegationEventCursor{
		retainTicks: retainTicks,
		open:        make(map[string]uint64),
		cursors:     make(map[string]uint64),
		nodes:       make(map[string]NodeView),
	}
}

// SetActive records one activity observation for a delegated path at a logical
// tick. The first observation of a path registers it.
func (d *DelegationEventCursor) SetActive(path string, active bool, tick int64) error {
	if tick < 0 {
		return ErrInvalidTick
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	node, known := d.nodes[path]
	if known && tick < node.LastTick {
		return ErrInvalidTick
	}
	if tick > d.latestTick {
		d.latestTick = tick
	}
	if !known {
		d.nodes[path] = NodeView{Path: path, Active: active, Transitions: 1, LastTick: tick}
		d.transitions++
		d.appendEventLocked(path, active, false, tick)
		d.pruneLocked()
		return nil
	}
	if node.Active == active {
		node.LastTick = tick
		d.nodes[path] = node
		d.pruneLocked()
		return nil
	}
	terminal := node.Active && !active
	node.Active = active
	node.Transitions++
	node.LastTick = tick
	d.nodes[path] = node
	d.transitions++
	if seq, ok := d.open[path]; ok {
		if idx := d.indexOfSeqLocked(seq); idx >= 0 && d.events[idx].Tick == tick {
			ev := &d.events[idx]
			ev.Active = active
			ev.Transitions++
			if terminal {
				ev.Terminal = true
			}
			d.pruneLocked()
			return nil
		}
	}
	d.appendEventLocked(path, active, terminal, tick)
	d.pruneLocked()
	return nil
}

// Subscribe registers a subscriber at the given cursor. Repeating the same
// subscription identifier keeps a single cursor.
func (d *DelegationEventCursor) Subscribe(sub string, cursor uint64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.cursors[sub]; ok {
		return nil
	}
	if cursor > d.latestSeq {
		return ErrCursorAhead
	}
	if cursor < d.prunedThrough {
		return ErrCursorExpired
	}
	d.cursors[sub] = cursor
	return nil
}

// Poll returns at most max events after the subscription cursor in ascending
// order without advancing the cursor.
func (d *DelegationEventCursor) Poll(sub string, max int) ([]SubtreeEvent, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	cursor, ok := d.cursors[sub]
	if !ok {
		return nil, ErrSubUnknown
	}
	if cursor < d.prunedThrough {
		return nil, ErrCursorExpired
	}
	if max <= 0 {
		return nil, nil
	}
	start := sort.Search(len(d.events), func(i int) bool { return d.events[i].Seq > cursor })
	if start >= len(d.events) {
		return nil, nil
	}
	end := start + max
	if end > len(d.events) {
		end = len(d.events)
	}
	out := make([]SubtreeEvent, end-start)
	copy(out, d.events[start:end])
	return out, nil
}

// Ack moves the subscription cursor forward to the given event number.
func (d *DelegationEventCursor) Ack(sub string, cursor uint64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	current, ok := d.cursors[sub]
	if !ok {
		return ErrSubUnknown
	}
	if cursor < current || cursor > d.latestSeq {
		return ErrCursorAhead
	}
	d.cursors[sub] = cursor
	return nil
}

// Cursor reports the current cursor of a subscription.
func (d *DelegationEventCursor) Cursor(sub string) (uint64, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	cursor, ok := d.cursors[sub]
	return cursor, ok
}

// GetNode reports the live activity view of one delegated path.
func (d *DelegationEventCursor) GetNode(path string) (NodeView, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	node, ok := d.nodes[path]
	if !ok {
		return NodeView{}, ErrNodeNotFound
	}
	return node, nil
}

// Pending reports how many events of a subscription are not acknowledged yet.
func (d *DelegationEventCursor) Pending(sub string) (int, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	cursor, ok := d.cursors[sub]
	if !ok {
		return 0, false
	}
	return int(d.latestSeq - cursor), true
}

// Snapshot copies the event window, the open tick and every subscription.
func (d *DelegationEventCursor) Snapshot() Snapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()
	snap := Snapshot{
		RetainTicks:   d.retainTicks,
		LatestTick:    d.latestTick,
		LatestSeq:     d.latestSeq,
		PrunedThrough: d.prunedThrough,
		Transitions:   d.transitions,
		Dropped:       d.dropped,
		Cursors:       make(map[string]uint64, len(d.cursors)),
		Nodes:         make(map[string]NodeView, len(d.nodes)),
	}
	for _, ev := range d.events {
		if ev.Tick == d.latestTick {
			snap.Open = append(snap.Open, ev)
		} else {
			snap.Events = append(snap.Events, ev)
		}
	}
	for sub, cursor := range d.cursors {
		snap.Cursors[sub] = cursor
	}
	for path, node := range d.nodes {
		snap.Nodes[path] = node
	}
	return snap
}

// Restore replaces the cursor state with the snapshot content.
func (d *DelegationEventCursor) Restore(s Snapshot) error {
	if err := validateSnapshot(s); err != nil {
		return err
	}
	events := make([]SubtreeEvent, 0, len(s.Events)+len(s.Open))
	events = append(events, s.Events...)
	events = append(events, s.Open...)
	sort.Slice(events, func(i, j int) bool { return events[i].Seq < events[j].Seq })
	open := make(map[string]uint64, len(events))
	for _, ev := range events {
		open[ev.Path] = ev.Seq
	}
	cursors := make(map[string]uint64, len(s.Cursors))
	for sub, cursor := range s.Cursors {
		cursors[sub] = cursor
	}
	nodes := make(map[string]NodeView, len(s.Nodes))
	for path, node := range s.Nodes {
		nodes[path] = node
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.retainTicks = s.RetainTicks
	d.latestTick = s.LatestTick
	d.latestSeq = s.LatestSeq
	d.prunedThrough = s.PrunedThrough
	d.transitions = s.Transitions
	d.dropped = s.Dropped
	d.events = events
	d.open = open
	d.cursors = cursors
	d.nodes = nodes
	return nil
}

// Stats summarizes nodes, retained events and subscriptions.
func (d *DelegationEventCursor) Stats() Stats {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return Stats{
		Nodes:         len(d.nodes),
		Events:        len(d.events),
		Subscriptions: len(d.cursors),
		Transitions:   d.transitions,
		Dropped:       d.dropped,
		LatestTick:    d.latestTick,
		LatestSeq:     d.latestSeq,
	}
}

// appendEventLocked folds one activity change into a fresh event at the tail
// of the window.
func (d *DelegationEventCursor) appendEventLocked(path string, active bool, terminal bool, tick int64) {
	d.latestSeq++
	ev := SubtreeEvent{
		Seq:         d.latestSeq,
		Path:        path,
		Active:      active,
		Terminal:    terminal,
		Tick:        tick,
		Transitions: 1,
	}
	d.events = append(d.events, ev)
	d.open[path] = ev.Seq
}

// pruneLocked drops merged events that fell out of the retained tick window.
func (d *DelegationEventCursor) pruneLocked() {
	threshold := d.latestTick - int64(d.retainTicks)
	cut := 0
	for cut < len(d.events) && d.events[cut].Tick <= threshold {
		cut++
	}
	if cut == 0 {
		return
	}
	if last := d.events[cut-1].Seq; last > d.prunedThrough {
		d.prunedThrough = last
	}
	d.dropped += cut
	kept := make([]SubtreeEvent, len(d.events)-cut)
	copy(kept, d.events[cut:])
	d.events = kept
	for path, seq := range d.open {
		if seq <= d.prunedThrough {
			delete(d.open, path)
		}
	}
}

// indexOfSeqLocked locates a retained event by sequence number.
func (d *DelegationEventCursor) indexOfSeqLocked(seq uint64) int {
	idx := sort.Search(len(d.events), func(i int) bool { return d.events[i].Seq >= seq })
	if idx < len(d.events) && d.events[idx].Seq == seq {
		return idx
	}
	return -1
}

// validateSnapshot checks a snapshot for internal consistency before any
// state is replaced.
func validateSnapshot(s Snapshot) error {
	if s.RetainTicks < 1 || s.LatestTick < 0 || s.Transitions < 0 || s.Dropped < 0 {
		return ErrInvalidSnapshot
	}
	if s.PrunedThrough > s.LatestSeq {
		return ErrInvalidSnapshot
	}
	all := make([]SubtreeEvent, 0, len(s.Events)+len(s.Open))
	for _, ev := range s.Events {
		if ev.Seq == 0 || ev.Tick < 0 || ev.Tick >= s.LatestTick {
			return ErrInvalidSnapshot
		}
		all = append(all, ev)
	}
	for _, ev := range s.Open {
		if ev.Seq == 0 || ev.Tick != s.LatestTick {
			return ErrInvalidSnapshot
		}
		all = append(all, ev)
	}
	seen := make(map[uint64]bool, len(all))
	var maxSeq uint64
	for _, ev := range all {
		if ev.Seq <= s.PrunedThrough || seen[ev.Seq] || ev.Transitions < 1 {
			return ErrInvalidSnapshot
		}
		seen[ev.Seq] = true
		if ev.Seq > maxSeq {
			maxSeq = ev.Seq
		}
	}
	if maxSeq > s.LatestSeq {
		return ErrInvalidSnapshot
	}
	for _, cursor := range s.Cursors {
		if cursor > s.LatestSeq {
			return ErrInvalidSnapshot
		}
	}
	transitions := 0
	for path, node := range s.Nodes {
		if node.Path != path || node.Transitions < 1 || node.LastTick < 0 || node.LastTick > s.LatestTick {
			return ErrInvalidSnapshot
		}
		transitions += node.Transitions
	}
	if transitions != s.Transitions {
		return ErrInvalidSnapshot
	}
	return nil
}
