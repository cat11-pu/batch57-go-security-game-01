package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported by the composition gate.
var (
	// ErrCompositionUnknown reports a composition number the gate never
	// issued.
	ErrCompositionUnknown = errors.New("composition number is unknown")
	// ErrCompositionClosed reports a composition number that already reached
	// a final state: committed or cancelled.
	ErrCompositionClosed = errors.New("composition number is closed")
	// ErrStaleComposition reports an unknown or voided composition number on
	// paths that treat both of them as stale.
	ErrStaleComposition = errors.New("composition number is stale")
	// ErrEmptyComposition reports a commit whose buffer is empty or holds
	// only whitespace.
	ErrEmptyComposition = errors.New("composition buffer is empty")
	// ErrEmptyOwner reports a blank owner passed to Begin.
	ErrEmptyOwner = errors.New("owner must not be empty")
	// ErrOwnerBusy is reserved for callers that query a busy owner; Begin
	// never returns it because a new Begin supersedes the previous
	// composition of the same owner.
	ErrOwnerBusy = errors.New("owner already holds a live composition")
	// ErrAlreadyCommitted is reserved for explicit re-commit requests; a
	// repeated commit returns the original receipt instead.
	ErrAlreadyCommitted = errors.New("composition is already committed")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid composition snapshot")
)

// Composition states. A composition starts composing and ends committed,
// cancelled or stale; final states never move back.
const (
	CompositionComposing = "composing"
	CompositionCommitted = "committed"
	CompositionCancelled = "cancelled"
	CompositionStale     = "stale"
)

const compositionSnapshotVersion = 1

// CompositionBuffer is the running text of one composition together with the
// owner it belongs to and its current state.
type CompositionBuffer struct {
	CompID int
	Owner  string
	Text   string
	State  string
}

// CommitReceipt is the immutable record produced by the first successful
// commit of one composition.
type CommitReceipt struct {
	CompID int
	Owner  string
	Text   string
	Seq    int
}

// Receipt is the value handed back by Commit and ReceiptOf.
type Receipt = CommitReceipt

// GateStats summarizes compositions by state and lists the landed receipts in
// ascending composition-number order.
type GateStats struct {
	Live      int
	Committed int
	Cancelled int
	Stale     int
	Landed    int
	Receipts  []Receipt
}

type compositionRecord struct {
	compID  int
	owner   string
	text    string
	state   string
	receipt *CommitReceipt
}

type snapshotRecord struct {
	CompID  int            `json:"comp_id"`
	Owner   string         `json:"owner"`
	Text    string         `json:"text"`
	State   string         `json:"state"`
	Receipt *CommitReceipt `json:"receipt,omitempty"`
}

type compositionSnapshot struct {
	Version      int              `json:"version"`
	NextID       int              `json:"next_id"`
	Compositions []snapshotRecord `json:"compositions"`
}

// ImeCompositionGate turns one in-progress input-method composition into at
// most one landed chat message.
type ImeCompositionGate struct {
	mu      sync.Mutex
	nextID  int
	nextSeq int
	records map[int]*compositionRecord
	pending map[string]int
}

// NewImeCompositionGate creates an empty gate whose first composition number
// is 1.
func NewImeCompositionGate() *ImeCompositionGate {
	return &ImeCompositionGate{
		nextID:  1,
		nextSeq: 1,
		records: make(map[int]*compositionRecord),
		pending: make(map[string]int),
	}
}

func (g *ImeCompositionGate) initLocked() {
	if g.nextID < 1 {
		g.nextID = 1
	}
	if g.nextSeq < 1 {
		g.nextSeq = 1
	}
	if g.records == nil {
		g.records = make(map[int]*compositionRecord)
	}
	if g.pending == nil {
		g.pending = make(map[string]int)
	}
}

// Begin starts a composition for owner and returns its composition number.
// A blank owner is rejected. Starting again for the same owner supersedes the
// previous composition of that owner without reporting a busy error.
func (g *ImeCompositionGate) Begin(owner string) (int, error) {
	if strings.TrimSpace(owner) == "" {
		return 0, ErrEmptyOwner
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()

	if oldID, ok := g.pending[owner]; ok {
		if old, exists := g.records[oldID]; exists && old.state == CompositionComposing {
			old.state = CompositionStale
		}
		delete(g.pending, owner)
	}

	compID := g.nextID
	g.nextID++
	g.records[compID] = &compositionRecord{
		compID: compID,
		owner:  owner,
		state:  CompositionComposing,
	}
	g.pending[owner] = compID
	return compID, nil
}

// Append adds one segment of text to a live composition. Unknown or voided
// numbers are stale, committed or cancelled numbers are closed, and an empty
// segment leaves the buffer unchanged.
func (g *ImeCompositionGate) Append(compID int, text string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()

	record, ok := g.records[compID]
	if !ok || record.state == CompositionStale {
		return ErrStaleComposition
	}
	if record.state != CompositionComposing {
		return ErrCompositionClosed
	}
	if text == "" {
		return nil
	}
	record.text += text
	return nil
}

// Commit lands the buffered text of a composition once and returns its
// receipt. Repeating the call returns the original receipt; an empty or
// whitespace-only buffer is rejected.
func (g *ImeCompositionGate) Commit(compID int) (Receipt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()

	record, ok := g.records[compID]
	if !ok {
		return Receipt{}, ErrCompositionUnknown
	}

	switch record.state {
	case CompositionCommitted:
		if record.receipt != nil {
			return *record.receipt, nil
		}
		return Receipt{}, ErrCompositionClosed
	case CompositionCancelled:
		return Receipt{}, ErrCompositionClosed
	case CompositionStale:
		return Receipt{}, ErrStaleComposition
	case CompositionComposing:
		// Continue below.
	default:
		return Receipt{}, ErrCompositionClosed
	}

	if strings.TrimSpace(record.text) == "" {
		return Receipt{}, ErrEmptyComposition
	}

	receipt := CommitReceipt{
		CompID: record.compID,
		Owner:  record.owner,
		Text:   record.text,
		Seq:    g.nextSeq,
	}
	g.nextSeq++
	record.receipt = &receipt
	record.text = ""
	record.state = CompositionCommitted
	if pendingID, ok := g.pending[record.owner]; ok && pendingID == record.compID {
		delete(g.pending, record.owner)
	}
	return receipt, nil
}

// Cancel closes a live composition so that it can never be committed.
func (g *ImeCompositionGate) Cancel(compID int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()

	record, ok := g.records[compID]
	if !ok {
		return ErrCompositionUnknown
	}
	switch record.state {
	case CompositionComposing:
		record.state = CompositionCancelled
		if pendingID, ok := g.pending[record.owner]; ok && pendingID == record.compID {
			delete(g.pending, record.owner)
		}
		return nil
	case CompositionCommitted, CompositionCancelled:
		return ErrCompositionClosed
	case CompositionStale:
		return ErrStaleComposition
	default:
		return ErrCompositionClosed
	}
}

// Pending reports the live composition of an owner, if any.
func (g *ImeCompositionGate) Pending(owner string) (int, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()

	compID, ok := g.pending[owner]
	if !ok {
		return 0, false
	}
	record, exists := g.records[compID]
	if !exists || record.state != CompositionComposing {
		return 0, false
	}
	return compID, true
}

// Buffer returns the current buffered text of a known composition.
func (g *ImeCompositionGate) Buffer(compID int) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()

	record, ok := g.records[compID]
	if !ok {
		return "", ErrCompositionUnknown
	}
	return record.text, nil
}

// ReceiptOf returns the receipt of a committed composition without landing
// anything.
func (g *ImeCompositionGate) ReceiptOf(compID int) (Receipt, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()

	record, ok := g.records[compID]
	if !ok || record.state != CompositionCommitted || record.receipt == nil {
		return Receipt{}, false
	}
	return *record.receipt, true
}

// NextID reports the next composition number that Begin will hand out.
func (g *ImeCompositionGate) NextID() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()
	return g.nextID
}

// Snapshot serializes compositions, receipts and the composition-number
// watermark.
func (g *ImeCompositionGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()

	ids := make([]int, 0, len(g.records))
	for id := range g.records {
		ids = append(ids, id)
	}
	sort.Ints(ids)

	snapshot := compositionSnapshot{
		Version:      compositionSnapshotVersion,
		NextID:       g.nextID,
		Compositions: make([]snapshotRecord, 0, len(ids)),
	}
	for _, id := range ids {
		record := g.records[id]
		var receipt *CommitReceipt
		if record.receipt != nil {
			copy := *record.receipt
			receipt = &copy
		}
		snapshot.Compositions = append(snapshot.Compositions, snapshotRecord{
			CompID:  record.compID,
			Owner:   record.owner,
			Text:    record.text,
			State:   record.state,
			Receipt: receipt,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the gate state with snapshot content. Invalid data is
// rejected without touching the current state.
func (g *ImeCompositionGate) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.nextID = restored.nextID
	g.nextSeq = restored.nextSeq
	g.records = restored.records
	g.pending = restored.pending
	return nil
}

type decodedState struct {
	nextID  int
	nextSeq int
	records map[int]*compositionRecord
	pending map[string]int
}

func decodeSnapshot(data []byte) (*decodedState, error) {
	if len(data) == 0 {
		return nil, ErrInvalidSnapshot
	}

	var snapshot compositionSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, ErrInvalidSnapshot
	}
	if snapshot.Version != compositionSnapshotVersion || snapshot.NextID < 1 {
		return nil, ErrInvalidSnapshot
	}

	state := &decodedState{
		nextID:  snapshot.NextID,
		nextSeq: 1,
		records: make(map[int]*compositionRecord, len(snapshot.Compositions)),
		pending: make(map[string]int),
	}
	seenSeq := make(map[int]bool)
	maxSeq := 0

	for _, saved := range snapshot.Compositions {
		if saved.CompID < 1 || saved.CompID >= snapshot.NextID {
			return nil, ErrInvalidSnapshot
		}
		if _, exists := state.records[saved.CompID]; exists {
			return nil, ErrInvalidSnapshot
		}
		if strings.TrimSpace(saved.Owner) == "" {
			return nil, ErrInvalidSnapshot
		}
		if !validCompositionState(saved.State) {
			return nil, ErrInvalidSnapshot
		}
		if saved.State == CompositionCommitted {
			if saved.Receipt == nil ||
				saved.Receipt.CompID != saved.CompID ||
				saved.Receipt.Owner != saved.Owner ||
				saved.Receipt.Seq < 1 ||
				seenSeq[saved.Receipt.Seq] ||
				saved.Text != "" ||
				strings.TrimSpace(saved.Receipt.Text) == "" {
				return nil, ErrInvalidSnapshot
			}
			seenSeq[saved.Receipt.Seq] = true
			if saved.Receipt.Seq > maxSeq {
				maxSeq = saved.Receipt.Seq
			}
		} else if saved.Receipt != nil {
			return nil, ErrInvalidSnapshot
		}

		record := &compositionRecord{
			compID: saved.CompID,
			owner:  saved.Owner,
			text:   saved.Text,
			state:  saved.State,
		}
		if saved.Receipt != nil {
			receipt := *saved.Receipt
			record.receipt = &receipt
		}
		state.records[saved.CompID] = record

		if saved.State == CompositionComposing {
			if _, exists := state.pending[saved.Owner]; exists {
				return nil, ErrInvalidSnapshot
			}
			state.pending[saved.Owner] = saved.CompID
		}
	}
	state.nextSeq = maxSeq + 1
	return state, nil
}

func validCompositionState(state string) bool {
	switch state {
	case CompositionComposing, CompositionCommitted, CompositionCancelled, CompositionStale:
		return true
	default:
		return false
	}
}

// Stats summarizes compositions by state and lists landed receipts.
func (g *ImeCompositionGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.initLocked()

	var stats GateStats
	for _, record := range g.records {
		switch record.state {
		case CompositionComposing:
			stats.Live++
		case CompositionCommitted:
			stats.Committed++
		case CompositionCancelled:
			stats.Cancelled++
		case CompositionStale:
			stats.Stale++
		}
		if record.receipt != nil {
			stats.Receipts = append(stats.Receipts, *record.receipt)
		}
	}
	sort.Slice(stats.Receipts, func(i, j int) bool {
		return stats.Receipts[i].CompID < stats.Receipts[j].CompID
	})
	stats.Landed = len(stats.Receipts)
	return stats
}
