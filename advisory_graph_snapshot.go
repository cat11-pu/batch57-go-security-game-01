package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

// pairPayload is the self-describing encoding used inside a multi-target
// event (supersede and alias merge) so the event stream alone can rebuild
// both endpoints during replay.
type pairPayload struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// graphData is the mutable state behind AdvisoryGraphSnapshot. All fields are
// guarded by AdvisoryGraphSnapshot.mu.
type graphData struct {
	// nodes is keyed by the canonical (representative) identity of each
	// alias class that holds at least one registered advisory.
	nodes map[string]*Node
	// nodeOrder keeps canonical node identities in first-visibility order so
	// public views and restores are deterministic.
	nodeOrder []string
	// parent is the alias union-find structure over every identity ever seen.
	parent map[string]string
	// edges is keyed by edgeKey(From, To) with canonical endpoints.
	edges map[string]Edge
	// edgeOrder keeps edge keys in first-insertion order.
	edgeOrder []string
	// events is the append-only, strictly sequenced record.
	events []Event
	// frozen is the freeze gate for the public mutation commands.
	frozen bool
	// restored counts completed Restore calls on this instance.
	restored int
}

func newGraphData() *graphData {
	return &graphData{
		nodes:  make(map[string]*Node),
		parent: make(map[string]string),
		edges:  make(map[string]Edge),
	}
}

func edgeKey(from, to string) string {
	return from + "\x00" + to
}

func encodePair(from, to string) string {
	payload, err := json.Marshal(pairPayload{From: from, To: to})
	if err != nil {
		// json.Marshal of two strings cannot fail.
		return from + "->" + to
	}
	return string(payload)
}

// decodePair accepts the JSON pair encoding produced by encodePair and also
// understands the simple "from->to" convention used by hand-built streams.
func decodePair(target string) (string, string, bool) {
	var payload pairPayload
	if err := json.Unmarshal([]byte(target), &payload); err == nil && payload.From != "" && payload.To != "" {
		return payload.From, payload.To, true
	}
	if idx := strings.Index(target, "->"); idx >= 0 {
		from := target[:idx]
		to := target[idx+len("->"):]
		if from != "" && to != "" {
			return from, to, true
		}
	}
	if idx := strings.IndexByte(target, 0); idx >= 0 {
		from := target[:idx]
		to := target[idx+1:]
		if from != "" && to != "" {
			return from, to, true
		}
	}
	return "", "", false
}

func cloneEvents(in []Event) []Event {
	out := make([]Event, len(in))
	copy(out, in)
	return out
}

// ensure registers id in the union-find structure and returns its root.
func (d *graphData) ensure(id string) string {
	if _, ok := d.parent[id]; !ok {
		d.parent[id] = id
	}
	return d.find(id)
}

// find returns the representative of id with path compression.
func (d *graphData) find(id string) string {
	root := id
	for {
		parent, ok := d.parent[root]
		if !ok || parent == root {
			break
		}
		root = parent
	}
	x := id
	for {
		parent, ok := d.parent[x]
		if !ok || parent == x {
			break
		}
		next := parent
		d.parent[x] = root
		if next == root {
			break
		}
		x = next
	}
	return root
}

func (d *graphData) removeOrder(id string) {
	for i, candidate := range d.nodeOrder {
		if candidate == id {
			d.nodeOrder = append(d.nodeOrder[:i], d.nodeOrder[i+1:]...)
			return
		}
	}
}

func (d *graphData) moveOrder(from, to string) {
	for i, candidate := range d.nodeOrder {
		if candidate == from {
			d.nodeOrder[i] = to
			return
		}
	}
	d.nodeOrder = append(d.nodeOrder, to)
}

// canonicalizeEdges resolves every endpoint through the union-find structure
// and drops duplicate canonical edges while preserving first-seen order.
func (d *graphData) canonicalizeEdges() {
	if len(d.edges) == 0 {
		return
	}
	merged := make(map[string]Edge, len(d.edges))
	order := make([]string, 0, len(d.edgeOrder))
	for _, key := range d.edgeOrder {
		edge, ok := d.edges[key]
		if !ok {
			continue
		}
		from := d.find(edge.From)
		to := d.find(edge.To)
		newKey := edgeKey(from, to)
		if _, exists := merged[newKey]; exists {
			continue
		}
		edge.From = from
		edge.To = to
		merged[newKey] = edge
		order = append(order, newKey)
	}
	d.edges = merged
	d.edgeOrder = order
}

// merge unions two identities and folds any node records into the
// deterministic surviving representative. It reports whether two distinct
// classes were joined.
func (d *graphData) merge(a, b string) bool {
	rootA := d.ensure(a)
	rootB := d.ensure(b)
	if rootA == rootB {
		return false
	}
	// The lexicographically smallest root always survives, which makes the
	// representative independent of map iteration and replay details.
	root, child := rootA, rootB
	if child < root {
		root, child = child, root
	}
	d.parent[child] = root

	rootNode, rootHasNode := d.nodes[root]
	childNode, childHasNode := d.nodes[child]
	switch {
	case rootHasNode && childHasNode:
		rootNode.Withdrawn = rootNode.Withdrawn || childNode.Withdrawn
		delete(d.nodes, child)
		d.removeOrder(child)
	case childHasNode && !rootHasNode:
		childNode.ID = root
		d.nodes[root] = childNode
		delete(d.nodes, child)
		d.moveOrder(child, root)
	}
	d.canonicalizeEdges()
	return true
}

// addNode creates the canonical node for id unless its alias class already
// holds one. It reports whether a new node was created.
func (d *graphData) addNode(id, title string) bool {
	root := d.ensure(id)
	if _, exists := d.nodes[root]; exists {
		return false
	}
	d.nodes[root] = &Node{ID: root, Title: title}
	d.nodeOrder = append(d.nodeOrder, root)
	return true
}

func (d *graphData) applyWithdraw(id string) {
	root := d.ensure(id)
	if node, ok := d.nodes[root]; ok {
		node.Withdrawn = true
	}
}

func (d *graphData) applySupersede(oldID, newID string) {
	oldRoot := d.ensure(oldID)
	newRoot := d.ensure(newID)
	key := edgeKey(oldRoot, newRoot)
	if _, exists := d.edges[key]; exists {
		return
	}
	d.edges[key] = Edge{From: oldRoot, To: newRoot, Kind: EdgeSupersedes}
	d.edgeOrder = append(d.edgeOrder, key)
	if node, ok := d.nodes[oldRoot]; ok {
		node.SupersededBy = newRoot
	}
}

// applyEvent mechanically replays one recorded event. It deliberately does
// not re-run write-time business guards: the recorded sequence is the
// authoritative history, so a withdraw that precedes a supersede is applied
// in that exact order.
func (d *graphData) applyEvent(event Event) error {
	switch event.Kind {
	case EventAdd:
		if event.Target == "" {
			return ErrSnapshotCorrupt
		}
		d.addNode(event.Target, "")
	case EventWithdraw:
		if event.Target == "" {
			return ErrSnapshotCorrupt
		}
		d.applyWithdraw(event.Target)
	case EventSupersede:
		oldID, newID, ok := decodePair(event.Target)
		if !ok {
			return ErrSnapshotCorrupt
		}
		d.applySupersede(oldID, newID)
	case EventAlias:
		a, b, ok := decodePair(event.Target)
		if !ok {
			return ErrSnapshotCorrupt
		}
		d.merge(a, b)
	case EventFreeze:
		d.frozen = true
	case EventUnfreeze:
		d.frozen = false
	case EventReject, EventRestore:
		// Audit-only records carry no graph transition.
	default:
		// Unknown event kinds are retained as history but do not mutate state.
	}
	return nil
}

func eventPayloadValid(event Event) error {
	switch event.Kind {
	case EventAdd, EventWithdraw:
		if event.Target == "" {
			return ErrSnapshotCorrupt
		}
	case EventSupersede, EventAlias:
		if _, _, ok := decodePair(event.Target); !ok {
			return ErrSnapshotCorrupt
		}
	}
	return nil
}

func (d *graphData) appendEvent(kind, target string) Event {
	event := Event{Seq: len(d.events) + 1, Kind: kind, Target: target}
	d.events = append(d.events, event)
	return event
}

func (d *graphData) watermark() int {
	if len(d.events) == 0 {
		return 0
	}
	return d.events[len(d.events)-1].Seq
}

// successorOf returns the canonical successor currently recorded for root,
// or "" when the class has no replacement edge.
func (d *graphData) successorOf(root string) string {
	for _, key := range d.edgeOrder {
		if edge, ok := d.edges[key]; ok && edge.From == root {
			return edge.To
		}
	}
	return ""
}

// nodesView builds the deterministic public node view. The
// SupersededBy marker is recomputed from the canonical edge set so alias
// normalization and reference recomputation always agree.
func (d *graphData) nodesView() []Node {
	marker := make(map[string]string)
	for _, key := range d.edgeOrder {
		if edge, ok := d.edges[key]; ok {
			marker[edge.From] = edge.To
		}
	}
	nodes := make([]Node, 0, len(d.nodeOrder))
	for _, id := range d.nodeOrder {
		node, ok := d.nodes[id]
		if !ok || node == nil {
			continue
		}
		view := *node
		view.ID = id
		view.SupersededBy = marker[id]
		nodes = append(nodes, view)
	}
	return nodes
}

func (d *graphData) edgesView() []Edge {
	edges := make([]Edge, 0, len(d.edgeOrder))
	for _, key := range d.edgeOrder {
		if edge, ok := d.edges[key]; ok {
			edges = append(edges, edge)
		}
	}
	return edges
}

func (d *graphData) aliasesView() []Alias {
	aliases := make([]Alias, 0)
	for id := range d.parent {
		representative := d.find(id)
		if representative != id {
			aliases = append(aliases, Alias{ID: id, Representative: representative})
		}
	}
	sort.Slice(aliases, func(i, j int) bool { return aliases[i].ID < aliases[j].ID })
	return aliases
}

func sortedNodes(nodes []Node) []Node {
	out := append([]Node(nil), nodes...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sameNodeSet(left, right []Node) bool {
	if len(left) != len(right) {
		return false
	}
	leftSorted := sortedNodes(left)
	rightSorted := sortedNodes(right)
	for i := range leftSorted {
		if leftSorted[i] != rightSorted[i] {
			return false
		}
	}
	return true
}

func sortedEdges(edges []Edge) []Edge {
	out := append([]Edge(nil), edges...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		if out[i].To != out[j].To {
			return out[i].To < out[j].To
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

func sameEdgeSet(left, right []Edge) bool {
	if len(left) != len(right) {
		return false
	}
	leftSorted := sortedEdges(left)
	rightSorted := sortedEdges(right)
	for i := range leftSorted {
		if leftSorted[i] != rightSorted[i] {
			return false
		}
	}
	return true
}

func sortedAliases(aliases []Alias) []Alias {
	out := append([]Alias(nil), aliases...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sameAliasSet(left, right []Alias) bool {
	if len(left) != len(right) {
		return false
	}
	leftSorted := sortedAliases(left)
	rightSorted := sortedAliases(right)
	for i := range leftSorted {
		if leftSorted[i] != rightSorted[i] {
			return false
		}
	}
	return true
}

// AdvisoryGraphSnapshot keeps a state graph of security advisories together
// with their replacements, aliases and the append-only event record that
// produced it.
type AdvisoryGraphSnapshot struct {
	// mu guards data and every public read/write entry point.
	mu sync.Mutex
	// restoreGate makes overlapping restores fail fast with ErrRestoreBusy.
	restoreGate sync.Mutex
	// data is replaced atomically by a successful restore.
	data *graphData
}

// NewAdvisoryGraphSnapshot creates an empty graph.
func NewAdvisoryGraphSnapshot() *AdvisoryGraphSnapshot {
	return &AdvisoryGraphSnapshot{data: newGraphData()}
}

// rejectLocked appends a sequenced audit record for a rejected write and
// returns the cause so callers can return the original sentinel error.
// The caller must hold g.mu.
func (g *AdvisoryGraphSnapshot) rejectLocked(operation string, cause error) error {
	g.data.appendEvent(EventReject, fmt.Sprintf("%s rejected: %v", operation, cause))
	return cause
}

// AddAdvisory records one advisory. Re-adding a known identity is a no-op
// that does not advance the event sequence or overwrite the original title.
func (g *AdvisoryGraphSnapshot) AddAdvisory(id, title string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	data := g.data
	if data.frozen {
		return g.rejectLocked("AddAdvisory", ErrFrozen)
	}
	if id == "" {
		return g.rejectLocked("AddAdvisory", ErrInvalidAdvisory)
	}
	if !data.addNode(id, title) {
		return nil
	}
	data.appendEvent(EventAdd, id)
	return nil
}

// Supersede records that newID replaces oldID. Both identities must be
// known and the old advisory must not be withdrawn or already replaced by
// a different successor; repeating the same pair is idempotent.
func (g *AdvisoryGraphSnapshot) Supersede(oldID, newID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	data := g.data
	if data.frozen {
		return g.rejectLocked("Supersede", ErrFrozen)
	}
	if oldID == "" || newID == "" {
		return g.rejectLocked("Supersede", ErrInvalidAdvisory)
	}

	oldRoot := data.ensure(oldID)
	newRoot := data.ensure(newID)
	oldNode, oldKnown := data.nodes[oldRoot]
	_, newKnown := data.nodes[newRoot]
	if !oldKnown || !newKnown {
		return g.rejectLocked("Supersede", ErrAdvisoryNotFound)
	}
	if oldNode.Withdrawn {
		return g.rejectLocked("Supersede", ErrAdvisoryNotFound)
	}
	if successor := data.successorOf(oldRoot); successor != "" {
		if successor == newRoot {
			return nil
		}
		return g.rejectLocked("Supersede", ErrAdvisoryNotFound)
	}

	key := edgeKey(oldRoot, newRoot)
	if _, exists := data.edges[key]; exists {
		return nil
	}
	data.edges[key] = Edge{From: oldRoot, To: newRoot, Kind: EdgeSupersedes}
	data.edgeOrder = append(data.edgeOrder, key)
	oldNode.SupersededBy = newRoot
	data.appendEvent(EventSupersede, encodePair(oldID, newID))
	return nil
}

// Withdraw marks one advisory as withdrawn. Repeating the call is a no-op
// and existing edges stay untouched. Unknown identities are rejected.
func (g *AdvisoryGraphSnapshot) Withdraw(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	data := g.data
	if data.frozen {
		return g.rejectLocked("Withdraw", ErrFrozen)
	}
	if id == "" {
		return g.rejectLocked("Withdraw", ErrInvalidAdvisory)
	}
	root := data.ensure(id)
	node, known := data.nodes[root]
	if !known {
		return g.rejectLocked("Withdraw", ErrAdvisoryNotFound)
	}
	if node.Withdrawn {
		return nil
	}
	node.Withdrawn = true
	data.appendEvent(EventWithdraw, id)
	return nil
}

// MergeAlias folds two advisory identities into one union-find class.
// Repeating a merge inside the same class is idempotent and records no
// additional event.
func (g *AdvisoryGraphSnapshot) MergeAlias(a, b string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	data := g.data
	if data.frozen {
		return g.rejectLocked("MergeAlias", ErrFrozen)
	}
	if a == "" || b == "" {
		return g.rejectLocked("MergeAlias", ErrInvalidAdvisory)
	}
	if !data.merge(a, b) {
		return nil
	}
	data.appendEvent(EventAlias, encodePair(a, b))
	return nil
}

// Freeze stops every write until Unfreeze is called. Freezing an already
// frozen graph is idempotent and does not append another event.
func (g *AdvisoryGraphSnapshot) Freeze() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.data.frozen {
		return nil
	}
	g.data.frozen = true
	g.data.appendEvent(EventFreeze, "graph frozen by operator")
	return nil
}

// Unfreeze releases a frozen graph. Unfreezing an active graph is a no-op.
func (g *AdvisoryGraphSnapshot) Unfreeze() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.data.frozen {
		return nil
	}
	g.data.frozen = false
	g.data.appendEvent(EventUnfreeze, "graph unfrozen by operator")
	return nil
}

// Snapshot captures nodes, replacement edges, alias classes and the full
// sequenced event record. It takes the same lock as writers so the image
// is internally consistent. All returned slices are copies.
func (g *AdvisoryGraphSnapshot) Snapshot() (Snapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	data := g.data
	return Snapshot{
		Version: SnapshotVersion,
		Seq:     data.watermark(),
		Nodes:   data.nodesView(),
		Edges:   data.edgesView(),
		Aliases: data.aliasesView(),
		Events:  cloneEvents(data.events),
	}, nil
}

// Validate checks the shape, version and field consistency of a snapshot
// without touching live state. Structural damage reports
// ErrSnapshotCorrupt; unsupported versions or impossible fields report
// ErrInvalidSnapshot. Sequence continuity is checked while replaying.
func (g *AdvisoryGraphSnapshot) Validate(snap Snapshot) error {
	if snap.Version != SnapshotVersion {
		return ErrInvalidSnapshot
	}
	if snap.Seq < 0 {
		return ErrInvalidSnapshot
	}
	if snap.Seq == 0 && len(snap.Events) > 0 {
		return ErrInvalidSnapshot
	}
	if snap.Seq > 0 && len(snap.Events) == 0 {
		return ErrInvalidSnapshot
	}

	for i := range snap.Nodes {
		if snap.Nodes[i].ID == "" {
			return ErrSnapshotCorrupt
		}
	}
	for i := range snap.Edges {
		edge := snap.Edges[i]
		if edge.From == "" || edge.To == "" || edge.Kind == "" {
			return ErrSnapshotCorrupt
		}
	}
	for i := range snap.Aliases {
		if snap.Aliases[i].ID == "" || snap.Aliases[i].Representative == "" {
			return ErrSnapshotCorrupt
		}
	}
	for i := range snap.Events {
		event := snap.Events[i]
		if event.Kind == "" {
			return ErrSnapshotCorrupt
		}
		if err := eventPayloadValid(event); err != nil {
			return err
		}
	}
	return nil
}

// Restore rebuilds the graph by replaying the snapshot events strictly in
// sequence order, enriches node titles from the terminal node views and
// verifies the recomputed references against the snapshot. A successful
// restore atomically replaces the live state; a failed restore leaves the
// graph and its committed record intact apart from the appended audit entry.
func (g *AdvisoryGraphSnapshot) Restore(snap Snapshot) error {
	// Overlapping restores are rejected instead of queued.
	if !g.restoreGate.TryLock() {
		return ErrRestoreBusy
	}
	defer g.restoreGate.Unlock()

	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.Validate(snap); err != nil {
		g.data.appendEvent(EventReject, fmt.Sprintf("Restore rejected: %v", err))
		return err
	}

	candidate := newGraphData()
	expectedSeq := 1
	for _, event := range snap.Events {
		switch {
		case event.Seq < expectedSeq:
			reason := fmt.Errorf("%w: seq=%d expected=%d", ErrEventOrder, event.Seq, expectedSeq)
			g.data.appendEvent(EventReject, "Restore rejected: "+reason.Error())
			return ErrEventOrder
		case event.Seq > expectedSeq:
			reason := fmt.Errorf("%w: seq=%d expected=%d", ErrEventGap, event.Seq, expectedSeq)
			g.data.appendEvent(EventReject, "Restore rejected: "+reason.Error())
			return ErrEventGap
		}
		if err := candidate.applyEvent(event); err != nil {
			g.data.appendEvent(EventReject, fmt.Sprintf("Restore rejected: %v", err))
			return err
		}
		expectedSeq++
	}

	if snap.Seq != len(snap.Events) {
		err := ErrInvalidSnapshot
		g.data.appendEvent(EventReject, fmt.Sprintf("Restore rejected: %v snap.Seq=%d event count=%d", err, snap.Seq, len(snap.Events)))
		return err
	}

	if err := candidate.verifyAgainstSnapshot(snap); err != nil {
		g.data.appendEvent(EventReject, fmt.Sprintf("Restore rejected: %v", err))
		return err
	}

	candidate.presentInSnapshotOrder(snap)
	candidate.restored = g.data.restored + 1
	candidate.events = cloneEvents(snap.Events)
	candidate.appendEvent(EventRestore, fmt.Sprintf("restore applied version=%d seq=%d", snap.Version, snap.Seq))
	g.data = candidate
	return nil
}

// verifyAgainstSnapshot fills the title attributes that only survive in the
// terminal node views and then checks that replay-derived nodes, edges and
// alias representatives match the snapshot terminal state.
func (d *graphData) verifyAgainstSnapshot(snap Snapshot) error {
	for i := range snap.Nodes {
		terminal := snap.Nodes[i]
		node, ok := d.nodes[terminal.ID]
		if !ok {
			return ErrSnapshotCorrupt
		}
		node.Title = terminal.Title
	}
	if !sameNodeSet(d.nodesView(), snap.Nodes) {
		return ErrSnapshotCorrupt
	}
	if !sameEdgeSet(d.edgesView(), snap.Edges) {
		return ErrSnapshotCorrupt
	}
	if !sameAliasSet(d.aliasesView(), snap.Aliases) {
		return ErrSnapshotCorrupt
	}
	return nil
}

// presentInSnapshotOrder aligns the deterministic view order with the order
// carried by the snapshot when the reconstructed sets match.
func (d *graphData) presentInSnapshotOrder(snap Snapshot) {
	if len(snap.Nodes) > 0 {
		order := make([]string, 0, len(snap.Nodes))
		for i := range snap.Nodes {
			id := snap.Nodes[i].ID
			if _, ok := d.nodes[id]; ok {
				order = append(order, id)
			}
		}
		if len(order) == len(d.nodeOrder) {
			d.nodeOrder = order
		}
	}
	if len(snap.Edges) > 0 {
		order := make([]string, 0, len(snap.Edges))
		for i := range snap.Edges {
			key := edgeKey(snap.Edges[i].From, snap.Edges[i].To)
			if _, ok := d.edges[key]; ok {
				order = append(order, key)
			}
		}
		if len(order) == len(d.edgeOrder) {
			d.edgeOrder = order
		}
	}
}

// Replay applies a contiguous run of sequenced events on top of the current
// watermark. The whole batch is sequence-validated before any state changes,
// so a gap or regression leaves the committed record untouched.
func (g *AdvisoryGraphSnapshot) Replay(events []Event) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	data := g.data
	expectedSeq := data.watermark() + 1
	for _, event := range events {
		switch {
		case event.Seq < expectedSeq:
			return ErrEventOrder
		case event.Seq > expectedSeq:
			return ErrEventGap
		}
		expectedSeq++
	}
	for _, event := range events {
		if err := eventPayloadValid(event); err != nil {
			return err
		}
	}
	for _, event := range events {
		if err := data.applyEvent(event); err != nil {
			return err
		}
		data.events = append(data.events, event)
	}
	return nil
}

// EventSeq reports the highest event number that was recorded.
func (g *AdvisoryGraphSnapshot) EventSeq() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.data.watermark()
}

// Nodes reports the current advisory view as a fresh slice.
func (g *AdvisoryGraphSnapshot) Nodes() []Node {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.data.nodesView()
}

// Edges reports the current replacement edges as a fresh slice.
func (g *AdvisoryGraphSnapshot) Edges() []Edge {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.data.edgesView()
}

// Events reports the append-only event record as a fresh slice.
func (g *AdvisoryGraphSnapshot) Events() []Event {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cloneEvents(g.data.events)
}

// Stats summarizes the graph.
func (g *AdvisoryGraphSnapshot) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()
	data := g.data
	return Stats{
		Nodes:    len(data.nodeOrder),
		Edges:    len(data.edges),
		Aliases:  len(data.aliasesView()),
		Events:   len(data.events),
		Restored: data.restored,
	}
}
