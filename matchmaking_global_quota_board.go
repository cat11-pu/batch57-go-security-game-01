package task

import (
	"errors"
	"math"
	"sort"
	"sync"
	"sync/atomic"
)

// Exported sentinel errors describe every rejection path a board can take.
var (
	ErrBadConfig       = errors.New("invalid board config")
	ErrQueueExists     = errors.New("queue already exists")
	ErrQueueMissing    = errors.New("queue is unknown")
	ErrQueueTableFull  = errors.New("queue table is full")
	ErrBadRequest      = errors.New("invalid ticket weight or ttl")
	ErrGlobalQuota     = errors.New("global slot budget is exhausted")
	ErrQueueQuota      = errors.New("queue capacity is exhausted")
	ErrTicketTableFull = errors.New("ticket table is full")
	ErrTicketMissing   = errors.New("ticket is unknown")
	ErrTicketClosed    = errors.New("ticket is already closed")
	ErrTicketLapsed    = errors.New("ticket lease has lapsed")
	ErrEpochStale      = errors.New("epoch is stale")
	ErrEpochRegress    = errors.New("epoch cannot regress or be reused")
)

// Config bounds every hard limit of a board.
type Config struct {
	MaxQueues   int
	MaxTickets  int
	GlobalSlots int64
	MaxWeight   int64
	MaxTTL      uint64
}

// BoardStats is a point-in-time counter view. It is always copied.
type BoardStats struct {
	Queues        int
	ActiveTickets int
	GlobalUsed    int64
	GlobalSlots   int64
	Epoch         uint64
	Issued        uint64
	Closed        uint64
	Lapsed        uint64
	Fenced        uint64
	Rollovers     uint64
	Rejected      uint64
}

// QueueView is a read-only view of one matchmaking queue.
type QueueView struct {
	Name     string
	Capacity int64
	Used     int64
	Active   int
}

// TicketView is a read-only view of one queue ticket.
type TicketView struct {
	ID       uint64
	Queue    string
	Epoch    uint64
	Weight   int64
	Deadline uint64
	Active   bool
	Lapsed   bool
	Fenced   bool
}

type ticketState uint8

const (
	ticketActive ticketState = iota
	ticketClosed
	ticketLapsed
	ticketFenced
)

// queue is the per-queue shard. Its mutex guards used and the active ticket
// map. Queue locks are independent, so a hot snapshot of one full queue never
// blocks admission or refunds on another queue.
type queue struct {
	name     string
	capacity int64
	used     int64
	mu       sync.Mutex
	active   map[uint64]*ticket
}

// ticket is one lease record. Immutable fields are set at issue; state and
// deadline are mutated only while the owning queue's mutex is held. Every
// record is retained (including terminal tombstones) so id-based lookups keep
// their historical semantics.
type ticket struct {
	id        uint64
	queue     *queue
	queueName string
	epoch     uint64
	weight    int64
	deadline  uint64
	state     ticketState
}

const recordShardCount = 16
const recordShardMask = recordShardCount - 1

// recordShard is one partition of the append-only ticket id registry.
// Sharding keeps id lookups and inserts off a single global map lock; every
// record (including terminal tombstones) is retained for id-based views.
type recordShard struct {
	mu sync.RWMutex
	m  map[uint64]*ticket
}

// QuotaBoard is a concurrent matchmaking board. Tickets hold slot leases that
// draw from a global budget shared by every queue, every ticket belongs to an
// epoch, and the state can be advanced to a new epoch as a whole.
//
// Concurrency layout:
//   - admission RWMutex linearizes Issue's epoch-gated commit against
//     Rollover's epoch publication and fence sweep.
//   - queuesMu protects the queue registry/order only.
//   - each queue has its own mutex for its capacity and active tickets.
//   - globalUsed and activeTickets are atomic counters reserved with CAS
//     loops, so the global budget and ticket table never over-admit under
//     contention without a shared hot lock.
type QuotaBoard struct {
	cfg Config

	admission sync.RWMutex

	queuesMu sync.RWMutex
	queues   map[string]*queue
	order    []string

	globalUsed    atomic.Int64
	activeTickets atomic.Int64

	epoch  atomic.Uint64
	nextID atomic.Uint64

	recordShards []*recordShard

	issued    atomic.Uint64
	closed    atomic.Uint64
	lapsed    atomic.Uint64
	fenced    atomic.Uint64
	rollovers atomic.Uint64
	rejected  atomic.Uint64
}

// NewBoard validates cfg and returns an empty board.
func NewBoard(cfg Config) (*QuotaBoard, error) {
	if cfg.MaxQueues <= 0 || cfg.MaxTickets <= 0 || cfg.GlobalSlots <= 0 ||
		cfg.MaxWeight <= 0 || cfg.MaxTTL == 0 {
		return nil, ErrBadConfig
	}
	return &QuotaBoard{
		cfg:          cfg,
		queues:       make(map[string]*queue),
		order:        make([]string, 0, cfg.MaxQueues),
		recordShards: newRecordShards(),
	}, nil
}

func newRecordShards() []*recordShard {
	shards := make([]*recordShard, recordShardCount)
	for i := range shards {
		shards[i] = &recordShard{m: make(map[uint64]*ticket)}
	}
	return shards
}

func (b *QuotaBoard) storeRecord(t *ticket) {
	shard := b.recordShards[t.id&recordShardMask]
	shard.mu.Lock()
	shard.m[t.id] = t
	shard.mu.Unlock()
}

func (b *QuotaBoard) loadRecord(id uint64) *ticket {
	shard := b.recordShards[id&recordShardMask]
	shard.mu.RLock()
	t := shard.m[id]
	shard.mu.RUnlock()
	return t
}

// OpenQueue creates an empty matchmaking queue with the given slot capacity.
func (b *QuotaBoard) OpenQueue(name string, capacity int64) error {
	if name == "" || capacity <= 0 || capacity > b.cfg.GlobalSlots {
		return ErrBadConfig
	}
	b.queuesMu.Lock()
	defer b.queuesMu.Unlock()
	if _, exists := b.queues[name]; exists {
		return ErrQueueExists
	}
	if len(b.order) >= b.cfg.MaxQueues {
		return ErrQueueTableFull
	}
	b.queues[name] = &queue{
		name:     name,
		capacity: capacity,
		active:   make(map[uint64]*ticket),
	}
	b.order = append(b.order, name)
	return nil
}

func (b *QuotaBoard) lookupQueue(name string) *queue {
	b.queuesMu.RLock()
	q := b.queues[name]
	b.queuesMu.RUnlock()
	return q
}

func (b *QuotaBoard) snapshotQueues() []*queue {
	b.queuesMu.RLock()
	qs := make([]*queue, len(b.order))
	for i, name := range b.order {
		qs[i] = b.queues[name]
	}
	b.queuesMu.RUnlock()
	return qs
}

// refundLocked removes t from its queue's active set and returns its weight
// to both the queue and the global budget. It must be called with t's queue
// mutex held and exactly once per ticket transition into a terminal state.
func (b *QuotaBoard) refundLocked(t *ticket, state ticketState) {
	q := t.queue
	delete(q.active, t.id)
	q.used -= t.weight
	t.state = state
	b.globalUsed.Add(-t.weight)
	b.activeTickets.Add(-1)
}

// reserveActiveSlot atomically claims one ticket-table slot.
func (b *QuotaBoard) reserveActiveSlot() bool {
	for {
		current := b.activeTickets.Load()
		if current >= int64(b.cfg.MaxTickets) {
			return false
		}
		if b.activeTickets.CompareAndSwap(current, current+1) {
			return true
		}
	}
}

// reserveGlobal atomically claims weight slots from the shared budget.
func (b *QuotaBoard) reserveGlobal(weight int64) bool {
	for {
		current := b.globalUsed.Load()
		if weight > b.cfg.GlobalSlots-current {
			return false
		}
		if b.globalUsed.CompareAndSwap(current, current+weight) {
			return true
		}
	}
}

func validLeaseRequest(cfg Config, weight int64, ttl uint64, now uint64) bool {
	return weight > 0 && weight <= cfg.MaxWeight &&
		ttl > 0 && ttl <= cfg.MaxTTL &&
		now <= math.MaxUint64-ttl
}

// Issue reserves weight slots from the global budget and from the queue, then
// returns a fresh ticket id valid for the given epoch.
func (b *QuotaBoard) Issue(queueName string, epoch uint64, weight int64, ttl uint64, now uint64) (uint64, error) {
	// The read lock is held across the whole admission commit so a rollover
	// (which takes the write lock and sweeps every queue) cannot publish a
	// new epoch between the epoch check and the ticket insertion.
	b.admission.RLock()
	defer b.admission.RUnlock()

	q := b.lookupQueue(queueName)
	if q == nil {
		b.rejected.Add(1)
		return 0, ErrQueueMissing
	}
	if epoch != b.epoch.Load() {
		b.rejected.Add(1)
		return 0, ErrEpochStale
	}
	if !validLeaseRequest(b.cfg, weight, ttl, now) {
		b.rejected.Add(1)
		return 0, ErrBadRequest
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	if weight > q.capacity-q.used {
		b.rejected.Add(1)
		return 0, ErrQueueQuota
	}

	// Reserve the ticket-table slot first (matching the rejection
	// precedence), then the global budget. A global rejection rolls the
	// tentative table reservation back.
	if !b.reserveActiveSlot() {
		b.rejected.Add(1)
		return 0, ErrTicketTableFull
	}
	if !b.reserveGlobal(weight) {
		b.activeTickets.Add(-1)
		b.rejected.Add(1)
		return 0, ErrGlobalQuota
	}

	id := b.nextID.Add(1)
	t := &ticket{
		id:        id,
		queue:     q,
		queueName: queueName,
		epoch:     epoch,
		weight:    weight,
		deadline:  now + ttl,
		state:     ticketActive,
	}
	q.used += weight
	q.active[id] = t
	b.storeRecord(t)
	b.issued.Add(1)
	return id, nil
}

// Extend renews an active ticket lease. A ticket whose deadline is at or before
// now is lapsed first and reported as lapsed.
func (b *QuotaBoard) Extend(id uint64, epoch uint64, ttl uint64, now uint64) error {
	t := b.loadRecord(id)
	if t == nil {
		return ErrTicketMissing
	}
	q := t.queue

	q.mu.Lock()
	defer q.mu.Unlock()

	if epoch != b.epoch.Load() {
		return ErrEpochStale
	}
	if !validLeaseRequest(b.cfg, t.weight, ttl, now) {
		return ErrBadRequest
	}
	if b.epoch.Load() != t.epoch || epoch != t.epoch {
		return ErrEpochStale
	}

	switch t.state {
	case ticketClosed:
		return ErrTicketClosed
	case ticketLapsed:
		return ErrTicketLapsed
	case ticketFenced:
		return ErrEpochStale
	}

	if t.deadline <= now {
		b.refundLocked(t, ticketLapsed)
		b.lapsed.Add(1)
		return ErrTicketLapsed
	}
	t.deadline = now + ttl
	return nil
}

// Close returns a ticket's slots to its queue and to the global budget exactly
// once.
func (b *QuotaBoard) Close(id uint64) error {
	t := b.loadRecord(id)
	if t == nil {
		return ErrTicketMissing
	}
	q := t.queue

	q.mu.Lock()
	defer q.mu.Unlock()

	if t.state != ticketActive {
		return ErrTicketClosed
	}
	b.refundLocked(t, ticketClosed)
	b.closed.Add(1)
	return nil
}

// Reclaim returns every active ticket whose deadline is at or before now.
func (b *QuotaBoard) Reclaim(now uint64) int {
	reclaimed := 0
	for _, q := range b.snapshotQueues() {
		q.mu.Lock()
		for _, t := range q.active {
			if t.deadline <= now {
				b.refundLocked(t, ticketLapsed)
				b.lapsed.Add(1)
				reclaimed++
			}
		}
		q.mu.Unlock()
	}
	return reclaimed
}

// Rollover advances the board to a strictly greater epoch and invalidates every
// ticket issued under an earlier epoch, returning its slots exactly once.
func (b *QuotaBoard) Rollover(epoch uint64) (int, error) {
	// Exclusive admission: no Issue commit can be in flight (or start) while
	// the epoch is published and the old generation is swept.
	b.admission.Lock()
	defer b.admission.Unlock()

	if epoch <= b.epoch.Load() {
		return 0, ErrEpochRegress
	}
	b.epoch.Store(epoch)

	fenced := 0
	for _, q := range b.snapshotQueues() {
		q.mu.Lock()
		for _, t := range q.active {
			if t.epoch >= epoch {
				continue
			}
			b.refundLocked(t, ticketFenced)
			b.fenced.Add(1)
			fenced++
		}
		q.mu.Unlock()
	}
	b.rollovers.Add(1)
	return fenced, nil
}

// Stats returns a copy of the current counters.
func (b *QuotaBoard) Stats() BoardStats {
	globalUsed := b.globalUsed.Load()
	activeTickets := b.activeTickets.Load()

	b.queuesMu.RLock()
	queueCount := len(b.order)
	b.queuesMu.RUnlock()

	return BoardStats{
		Queues:        queueCount,
		ActiveTickets: int(activeTickets),
		GlobalUsed:    globalUsed,
		GlobalSlots:   b.cfg.GlobalSlots,
		Epoch:         b.epoch.Load(),
		Issued:        b.issued.Load(),
		Closed:        b.closed.Load(),
		Lapsed:        b.lapsed.Load(),
		Fenced:        b.fenced.Load(),
		Rollovers:     b.rollovers.Load(),
		Rejected:      b.rejected.Load(),
	}
}

// QueueView returns one queue's state.
func (b *QuotaBoard) QueueView(name string) (QueueView, error) {
	q := b.lookupQueue(name)
	if q == nil {
		return QueueView{}, ErrQueueMissing
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return QueueView{
		Name:     q.name,
		Capacity: q.capacity,
		Used:     q.used,
		Active:   len(q.active),
	}, nil
}

// QueueTickets returns every active ticket of one queue ordered by id.
func (b *QuotaBoard) QueueTickets(name string) ([]TicketView, error) {
	q := b.lookupQueue(name)
	if q == nil {
		return nil, ErrQueueMissing
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	ids := make([]uint64, 0, len(q.active))
	for id := range q.active {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	views := make([]TicketView, 0, len(ids))
	for _, id := range ids {
		t := q.active[id]
		views = append(views, TicketView{
			ID:       t.id,
			Queue:    t.queueName,
			Epoch:    t.epoch,
			Weight:   t.weight,
			Deadline: t.deadline,
			Active:   t.state == ticketActive,
			Lapsed:   t.state == ticketLapsed,
			Fenced:   t.state == ticketFenced,
		})
	}
	return views, nil
}

// TicketView returns one ticket's state.
func (b *QuotaBoard) TicketView(id uint64) (TicketView, error) {
	t := b.loadRecord(id)
	if t == nil {
		return TicketView{}, ErrTicketMissing
	}
	q := t.queue

	q.mu.Lock()
	defer q.mu.Unlock()
	return TicketView{
		ID:       t.id,
		Queue:    t.queueName,
		Epoch:    t.epoch,
		Weight:   t.weight,
		Deadline: t.deadline,
		Active:   t.state == ticketActive,
		Lapsed:   t.state == ticketLapsed,
		Fenced:   t.state == ticketFenced,
	}, nil
}
