package task

import "errors"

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

var errNotImplemented = errors.New("not implemented")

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

// QuotaBoard is a concurrent matchmaking board. Tickets hold slot leases that
// draw from a global budget shared by every queue, every ticket belongs to an
// epoch, and the state can be advanced to a new epoch as a whole.
type QuotaBoard struct{}

// NewBoard validates cfg and returns an empty board.
func NewBoard(cfg Config) (*QuotaBoard, error) {
	return &QuotaBoard{}, nil
}

// OpenQueue creates an empty matchmaking queue with the given slot capacity.
func (b *QuotaBoard) OpenQueue(name string, capacity int64) error {
	return errNotImplemented
}

// Issue reserves weight slots from the global budget and from the queue, then
// returns a fresh ticket id valid for the given epoch.
func (b *QuotaBoard) Issue(queue string, epoch uint64, weight int64, ttl uint64, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// Extend renews an active ticket lease. A ticket whose deadline is at or before
// now is lapsed first and reported as lapsed.
func (b *QuotaBoard) Extend(id uint64, epoch uint64, ttl uint64, now uint64) error {
	return errNotImplemented
}

// Close returns a ticket's slots to its queue and to the global budget exactly
// once.
func (b *QuotaBoard) Close(id uint64) error {
	return errNotImplemented
}

// Reclaim returns every active ticket whose deadline is at or before now.
func (b *QuotaBoard) Reclaim(now uint64) int {
	return 0
}

// Rollover advances the board to a strictly greater epoch and invalidates every
// ticket issued under an earlier epoch, returning its slots exactly once.
func (b *QuotaBoard) Rollover(epoch uint64) (int, error) {
	return 0, errNotImplemented
}

// Stats returns a copy of the current counters.
func (b *QuotaBoard) Stats() BoardStats {
	return BoardStats{}
}

// QueueView returns one queue's state.
func (b *QuotaBoard) QueueView(name string) (QueueView, error) {
	return QueueView{}, errNotImplemented
}

// QueueTickets returns every active ticket of one queue ordered by id.
func (b *QuotaBoard) QueueTickets(name string) ([]TicketView, error) {
	return nil, errNotImplemented
}

// TicketView returns one ticket's state.
func (b *QuotaBoard) TicketView(id uint64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}
