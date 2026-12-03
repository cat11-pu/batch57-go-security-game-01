// Package task models moving one voice from one mix bus to another as a
// transaction. A move first reserves a binding slot on the target bus, then
// releases the original binding and lands the new one in a single commit; a
// target that starts retiring between the reservation and the commit refuses
// the commit and the original binding stays where it was. A transaction is
// created, reserved and finally committed or rolled back, one voice never
// holds more than one valid binding, and one snapshot preserves the binding
// table, the open transactions and the per-bus binding counts.
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrTxnNotFound reports an unknown rebind transaction number.
	ErrTxnNotFound = errors.New("rebind transaction not found")
	// ErrTxnState reports a step that the transaction state does not allow,
	// including a step on a transaction that already settled or on an older
	// transaction overtaken by a newer one.
	ErrTxnState = errors.New("rebind transaction state does not allow this step")
	// ErrTargetRetiring reports a reservation against a bus that already
	// entered retirement and cannot accept a new binding.
	ErrTargetRetiring = errors.New("target bus is retiring")
	// ErrVoiceUnbound reports a voice that has no binding, or a declared
	// source bus that does not match the current binding.
	ErrVoiceUnbound = errors.New("voice is not bound to the declared bus")
	// ErrAlreadyBound reports a voice that already has an open transaction,
	// or a commit that would place a second binding of the same handle on
	// one bus.
	ErrAlreadyBound = errors.New("voice is already bound or already has an open transaction")
	// ErrCommitDenied reports a commit refused because the target bus
	// entered retirement after the reservation.
	ErrCommitDenied = errors.New("commit denied because the target bus started retiring")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid rebind snapshot")
	// ErrBusNotFound reports an unknown bus name.
	ErrBusNotFound = errors.New("bus not found")
	// ErrBusInvalid reports a blank bus name.
	ErrBusInvalid = errors.New("invalid bus name")
)

// TxnState is the lifecycle state of one rebind transaction. A transaction
// starts created, becomes reserved once the target slot is held and finally
// settles as committed or rolled back; settled transactions never move
// again.
type TxnState string

const (
	// TxnCreated is a transaction whose target slot is not held yet. It can
	// be reserved or rolled back.
	TxnCreated TxnState = "created"
	// TxnReserved is a transaction that holds a slot on the target bus. The
	// original binding is still in force until the commit lands.
	TxnReserved TxnState = "reserved"
	// TxnCommitted is a transaction that landed the new binding.
	TxnCommitted TxnState = "committed"
	// TxnRolledBack is a transaction that was given up; the binding table
	// is exactly what it was before the transaction started.
	TxnRolledBack TxnState = "rolled-back"
)

// Binding is one voice placement declared in Config: a voice identifier and
// the bus it is attached to when the manager starts.
type Binding struct {
	// VoiceID is the voice handle.
	VoiceID string
	// Bus is the bus the voice starts on.
	Bus string
}

// Config declares the buses that exist and the voices that are already
// attached when the manager starts. Blank entries are ignored, and a bus
// named only by a binding is treated as an existing bus as well.
type Config struct {
	// Buses lists the mix buses known up front.
	Buses []string
	// Bindings lists the voices that start out attached to a bus.
	Bindings []Binding
}

// TxnView is the read-only picture of one rebind transaction.
type TxnView struct {
	// TxnID is the transaction number returned by Begin.
	TxnID string
	// VoiceID is the voice the transaction moves.
	VoiceID string
	// From is the declared source bus.
	From string
	// To is the declared target bus.
	To string
	// Seq is the creation sequence of the transaction.
	Seq int
	// State is the current transaction state.
	State TxnState
}

// RebindStats summarizes one manager: how many buses and voices it knows,
// how many buses are retiring, and how the transactions ended.
type RebindStats struct {
	// Buses is the number of known buses.
	Buses int
	// Voices is the number of voices with a valid binding.
	Voices int
	// Retiring is the number of buses that entered retirement.
	Retiring int
	// Pending is the number of transactions that are created or reserved.
	Pending int
	// Committed is the number of transactions that landed a new binding.
	Committed int
	// RolledBack is the number of transactions that were given up.
	RolledBack int
	// Denied is the number of commits refused because the target started
	// retiring after the reservation.
	Denied int
}

type rebindTxn struct {
	id      string
	voiceID string
	from    string
	to      string
	seq     int
	state   TxnState
}

// BusRebindTxn tracks the binding table of the mix buses, runs one rebind
// transaction per voice, and moves a voice between buses in one atomic
// commit.
type BusRebindTxn struct {
	mu sync.RWMutex

	buses    map[string]struct{}
	retiring map[string]bool
	bindings map[string]string
	txns     map[string]*rebindTxn

	nextSeq       int
	maxSettledSeq int
	denied        int
}

// NewBusRebindTxn creates a manager from the declared buses and start
// bindings.
func NewBusRebindTxn(cfg Config) *BusRebindTxn {
	b := &BusRebindTxn{
		buses:    make(map[string]struct{}),
		retiring: make(map[string]bool),
		bindings: make(map[string]string),
		txns:     make(map[string]*rebindTxn),
		nextSeq:  1,
	}
	for _, bus := range cfg.Buses {
		if blank(bus) {
			continue
		}
		b.buses[bus] = struct{}{}
	}
	for _, binding := range cfg.Bindings {
		if blank(binding.VoiceID) || blank(binding.Bus) {
			continue
		}
		b.buses[binding.Bus] = struct{}{}
		b.bindings[binding.VoiceID] = binding.Bus
	}
	return b
}

// Begin opens a rebind transaction for a voice. The declared source must
// match the current binding; a voice that is not bound, or that already has
// an open transaction, is rejected without touching the existing one.
func (b *BusRebindTxn) Begin(voiceID, from, to string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if blank(voiceID) {
		return "", ErrVoiceUnbound
	}
	current, ok := b.bindings[voiceID]
	if !ok {
		return "", ErrVoiceUnbound
	}
	if blank(from) || blank(to) {
		return "", ErrBusInvalid
	}
	if _, ok := b.buses[from]; !ok {
		return "", ErrBusNotFound
	}
	if _, ok := b.buses[to]; !ok {
		return "", ErrBusNotFound
	}
	if current != from {
		return "", ErrVoiceUnbound
	}
	for _, txn := range b.txns {
		if txn.voiceID == voiceID && open(txn.state) {
			return "", ErrAlreadyBound
		}
	}

	seq := b.nextSeq
	id := fmt.Sprintf("txn-%d", seq)
	for {
		if _, exists := b.txns[id]; !exists {
			break
		}
		seq++
		id = fmt.Sprintf("txn-%d", seq)
	}
	b.nextSeq = seq + 1
	b.txns[id] = &rebindTxn{
		id:      id,
		voiceID: voiceID,
		from:    from,
		to:      to,
		seq:     seq,
		state:   TxnCreated,
	}
	return id, nil
}

// Reserve holds one binding slot on the target bus. The original binding
// stays in force and the reported binding counts do not change.
func (b *BusRebindTxn) Reserve(txnID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	txn, ok := b.txns[txnID]
	if !ok {
		return ErrTxnNotFound
	}
	if txn.state != TxnCreated {
		return ErrTxnState
	}
	if txn.seq <= b.maxSettledSeq {
		return ErrTxnState
	}
	if b.retiring[txn.to] {
		return ErrTargetRetiring
	}
	txn.state = TxnReserved
	return nil
}

// Commit releases the original binding and lands the new one in one step,
// refusing the commit when the target bus started retiring after the
// reservation or when the target already carries the same handle.
func (b *BusRebindTxn) Commit(txnID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	txn, ok := b.txns[txnID]
	if !ok {
		return ErrTxnNotFound
	}
	if txn.state != TxnReserved {
		return ErrTxnState
	}
	if txn.seq <= b.maxSettledSeq {
		return ErrTxnState
	}

	if b.retiring[txn.to] {
		txn.state = TxnCreated
		b.denied++
		return ErrCommitDenied
	}

	current, bound := b.bindings[txn.voiceID]
	if !bound {
		b.settle(txn, TxnRolledBack)
		return ErrVoiceUnbound
	}
	if current == txn.to {
		b.settle(txn, TxnRolledBack)
		return ErrAlreadyBound
	}
	if current != txn.from {
		b.settle(txn, TxnRolledBack)
		return ErrTxnState
	}

	b.bindings[txn.voiceID] = txn.to
	b.settle(txn, TxnCommitted)
	return nil
}

// Rollback gives the transaction up. The original binding is untouched, the
// reservation is released, and rolling back an already rolled-back
// transaction repeats the same result without changing any count.
func (b *BusRebindTxn) Rollback(txnID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	txn, ok := b.txns[txnID]
	if !ok {
		return ErrTxnNotFound
	}
	switch txn.state {
	case TxnCommitted:
		return ErrTxnState
	case TxnRolledBack:
		return nil
	default:
		b.settle(txn, TxnRolledBack)
		return nil
	}
}

// Retire moves a bus into retirement. A retiring bus accepts no new binding
// but keeps the voices that are already attached to it.
func (b *BusRebindTxn) Retire(bus string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if blank(bus) {
		return ErrBusInvalid
	}
	if _, ok := b.buses[bus]; !ok {
		return ErrBusNotFound
	}
	b.retiring[bus] = true
	return nil
}

// Binding reports the bus a voice is attached to.
func (b *BusRebindTxn) Binding(voiceID string) (string, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	bus, ok := b.bindings[voiceID]
	return bus, ok
}

// BindCount reports how many voices are attached to a bus. The count always
// matches the binding table.
func (b *BusRebindTxn) BindCount(bus string) int {
	b.mu.RLock()
	defer b.mu.RUnlock()

	count := 0
	for _, boundBus := range b.bindings {
		if boundBus == bus {
			count++
		}
	}
	return count
}

// TxnState reports the state of one transaction.
func (b *BusRebindTxn) TxnState(txnID string) (TxnState, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	txn, ok := b.txns[txnID]
	if !ok {
		return "", ErrTxnNotFound
	}
	return txn.state, nil
}

// Pending lists the open transactions in creation order.
func (b *BusRebindTxn) Pending() []TxnView {
	b.mu.RLock()
	defer b.mu.RUnlock()

	views := make([]TxnView, 0)
	for _, txn := range b.txns {
		if !open(txn.state) {
			continue
		}
		views = append(views, viewOf(txn))
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].Seq != views[j].Seq {
			return views[i].Seq < views[j].Seq
		}
		return views[i].TxnID < views[j].TxnID
	})
	return views
}

// Snapshot serializes the binding table, the transactions, the buses and
// the binding counts.
func (b *BusRebindTxn) Snapshot() ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	buses := make([]string, 0, len(b.buses))
	for bus := range b.buses {
		buses = append(buses, bus)
	}
	sort.Strings(buses)

	retiring := make([]string, 0, len(b.retiring))
	for bus, yes := range b.retiring {
		if yes {
			retiring = append(retiring, bus)
		}
	}
	sort.Strings(retiring)

	bindings := make(map[string]string, len(b.bindings))
	for voice, bus := range b.bindings {
		bindings[voice] = bus
	}

	counts := make(map[string]int, len(b.buses))
	for _, bus := range buses {
		counts[bus] = 0
	}
	for _, bus := range b.bindings {
		counts[bus]++
	}

	txns := make([]snapshotTxn, 0, len(b.txns))
	for _, txn := range b.txns {
		txns = append(txns, snapshotTxn{
			TxnID:   txn.id,
			VoiceID: txn.voiceID,
			From:    txn.from,
			To:      txn.to,
			Seq:     txn.seq,
			State:   txn.state,
		})
	}
	sort.Slice(txns, func(i, j int) bool {
		if txns[i].Seq != txns[j].Seq {
			return txns[i].Seq < txns[j].Seq
		}
		return txns[i].TxnID < txns[j].TxnID
	})

	doc := snapshotDoc{
		Buses:         buses,
		Retiring:      retiring,
		Bindings:      bindings,
		Counts:        counts,
		Txns:          txns,
		NextSeq:       b.nextSeq,
		MaxSettledSeq: b.maxSettledSeq,
		Denied:        b.denied,
	}
	return json.Marshal(doc)
}

// Restore replaces the manager state with the snapshot content. Snapshot
// data whose counts do not match its binding table is rejected and the
// current state is left untouched.
func (b *BusRebindTxn) Restore(data []byte) error {
	doc, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	state, err := stateFromSnapshot(doc)
	if err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.buses = state.buses
	b.retiring = state.retiring
	b.bindings = state.bindings
	b.txns = state.txns
	b.nextSeq = state.nextSeq
	b.maxSettledSeq = state.maxSettledSeq
	b.denied = state.denied
	return nil
}

// Stats summarizes buses, bindings and transactions.
func (b *BusRebindTxn) Stats() RebindStats {
	b.mu.RLock()
	defer b.mu.RUnlock()

	stats := RebindStats{
		Buses:  len(b.buses),
		Voices: len(b.bindings),
		Denied: b.denied,
	}
	for _, yes := range b.retiring {
		if yes {
			stats.Retiring++
		}
	}
	for _, txn := range b.txns {
		switch txn.state {
		case TxnCommitted:
			stats.Committed++
		case TxnRolledBack:
			stats.RolledBack++
		default:
			stats.Pending++
		}
	}
	return stats
}

func (b *BusRebindTxn) settle(txn *rebindTxn, state TxnState) {
	txn.state = state
	if txn.seq > b.maxSettledSeq {
		b.maxSettledSeq = txn.seq
	}
}

func open(state TxnState) bool {
	return state == TxnCreated || state == TxnReserved
}

func blank(name string) bool {
	return strings.TrimSpace(name) == ""
}

func viewOf(txn *rebindTxn) TxnView {
	return TxnView{
		TxnID:   txn.id,
		VoiceID: txn.voiceID,
		From:    txn.from,
		To:      txn.to,
		Seq:     txn.seq,
		State:   txn.state,
	}
}

type snapshotDoc struct {
	Buses         []string          `json:"buses"`
	Retiring      []string          `json:"retiring"`
	Bindings      map[string]string `json:"bindings"`
	Counts        map[string]int    `json:"counts"`
	Txns          []snapshotTxn     `json:"txns"`
	NextSeq       int               `json:"nextSeq"`
	MaxSettledSeq int               `json:"maxSettledSeq"`
	Denied        int               `json:"denied"`
}

type snapshotTxn struct {
	TxnID   string   `json:"txnID"`
	VoiceID string   `json:"voiceID"`
	From    string   `json:"from"`
	To      string   `json:"to"`
	Seq     int      `json:"seq"`
	State   TxnState `json:"state"`
}

type managerState struct {
	buses         map[string]struct{}
	retiring      map[string]bool
	bindings      map[string]string
	txns          map[string]*rebindTxn
	nextSeq       int
	maxSettledSeq int
	denied        int
}

func decodeSnapshot(data []byte) (snapshotDoc, error) {
	var doc snapshotDoc
	if len(data) == 0 {
		return doc, invalidSnapshot("empty snapshot")
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, invalidSnapshot(err)
	}
	if doc.Buses == nil || doc.Bindings == nil || doc.Counts == nil {
		return doc, invalidSnapshot("snapshot is missing buses, bindings or counts")
	}
	return doc, nil
}

func stateFromSnapshot(doc snapshotDoc) (managerState, error) {
	state := managerState{
		buses:    make(map[string]struct{}, len(doc.Buses)),
		retiring: make(map[string]bool, len(doc.Retiring)),
		bindings: make(map[string]string, len(doc.Bindings)),
		txns:     make(map[string]*rebindTxn, len(doc.Txns)),
		denied:   doc.Denied,
	}
	if state.denied < 0 {
		return state, invalidSnapshot("negative denied count")
	}

	for _, bus := range doc.Buses {
		if blank(bus) {
			return state, invalidSnapshot("blank bus name")
		}
		if _, exists := state.buses[bus]; exists {
			return state, invalidSnapshot("duplicate bus name")
		}
		state.buses[bus] = struct{}{}
	}

	for voice, bus := range doc.Bindings {
		if blank(voice) || blank(bus) {
			return state, invalidSnapshot("blank binding")
		}
		if _, ok := state.buses[bus]; !ok {
			return state, invalidSnapshot("binding refers to an unknown bus")
		}
		state.bindings[voice] = bus
	}

	for _, bus := range doc.Retiring {
		if blank(bus) {
			return state, invalidSnapshot("blank retiring bus")
		}
		if _, ok := state.buses[bus]; !ok {
			return state, invalidSnapshot("retiring bus is not known")
		}
		state.retiring[bus] = true
	}

	if len(doc.Counts) != len(state.buses) {
		return state, invalidSnapshot("counts do not cover exactly the known buses")
	}
	derived := make(map[string]int, len(state.buses))
	for _, bus := range state.bindings {
		derived[bus]++
	}
	for _, bus := range doc.Buses {
		count, ok := doc.Counts[bus]
		if !ok {
			return state, invalidSnapshot("missing binding count")
		}
		if count < 0 {
			return state, invalidSnapshot("negative binding count")
		}
		if count != derived[bus] {
			return state, invalidSnapshot("binding count does not match the binding table")
		}
	}

	maxSeq := 0
	maxSettled := 0
	for _, txn := range doc.Txns {
		if blank(txn.TxnID) || blank(txn.VoiceID) || blank(txn.From) || blank(txn.To) {
			return state, invalidSnapshot("transaction has a blank field")
		}
		if txn.Seq <= 0 {
			return state, invalidSnapshot("transaction has an invalid sequence")
		}
		switch txn.State {
		case TxnCreated, TxnReserved, TxnCommitted, TxnRolledBack:
		default:
			return state, invalidSnapshot("transaction has an invalid state")
		}
		if _, ok := state.buses[txn.From]; !ok {
			return state, invalidSnapshot("transaction source bus is not known")
		}
		if _, ok := state.buses[txn.To]; !ok {
			return state, invalidSnapshot("transaction target bus is not known")
		}
		if _, exists := state.txns[txn.TxnID]; exists {
			return state, invalidSnapshot("duplicate transaction number")
		}
		if txn.Seq > maxSeq {
			maxSeq = txn.Seq
		}
		if txn.State == TxnCommitted || txn.State == TxnRolledBack {
			if txn.Seq > maxSettled {
				maxSettled = txn.Seq
			}
		}
		state.txns[txn.TxnID] = &rebindTxn{
			id:      txn.TxnID,
			voiceID: txn.VoiceID,
			from:    txn.From,
			to:      txn.To,
			seq:     txn.Seq,
			state:   txn.State,
		}
	}

	if doc.MaxSettledSeq < 0 {
		return state, invalidSnapshot("negative settled sequence")
	}
	if doc.MaxSettledSeq > maxSettled {
		maxSettled = doc.MaxSettledSeq
	}
	nextSeq := doc.NextSeq
	if nextSeq <= maxSeq {
		nextSeq = maxSeq + 1
	}
	state.nextSeq = nextSeq
	state.maxSettledSeq = maxSettled
	return state, nil
}

func invalidSnapshot(reason any) error {
	return fmt.Errorf("%w: %v", ErrInvalidSnapshot, reason)
}
