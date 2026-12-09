package task

import "errors"

// Exported sentinel errors describe every rejection path a broker can take.
var (
	ErrBadConfig         = errors.New("invalid broker config")
	ErrPoolExists        = errors.New("pool already exists")
	ErrPoolMissing       = errors.New("pool is unknown")
	ErrPoolTableFull     = errors.New("pool table is full")
	ErrBadTicketRequest  = errors.New("invalid ticket weight or ttl")
	ErrQuotaExhausted    = errors.New("pool capacity is exhausted")
	ErrTicketTableFull   = errors.New("ticket table is full")
	ErrTicketMissing     = errors.New("ticket is unknown")
	ErrTicketClosed      = errors.New("ticket is already closed")
	ErrTicketLapsed      = errors.New("ticket lease has lapsed")
	ErrGenerationStale   = errors.New("generation is stale")
	ErrGenerationRegress = errors.New("generation cannot regress or be reused")
	ErrBadSnapshot       = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config bounds every hard limit of a broker.
type Config struct {
	MaxPools   int
	MaxTickets int
	MaxWeight  int64
	MaxTTL     uint64
}

// MatchStats is a point-in-time counter view. It is always copied.
type MatchStats struct {
	Pools         int
	ActiveTickets int
	SlotsUsed     int64
	Issued        uint64
	Closed        uint64
	Reclaimed     uint64
	Fenced        uint64
	Fences        uint64
	Rejected      uint64
}

// PoolView is a read-only view of one match pool.
type PoolView struct {
	Name       string
	Capacity   int64
	Used       int64
	Generation uint64
	Active     int
}

// TicketView is a read-only view of one queue ticket.
type TicketView struct {
	ID         uint64
	Pool       string
	Generation uint64
	Weight     int64
	Deadline   uint64
	Active     bool
	Lapsed     bool
}

// MatchBroker is a concurrent matchmaking ticket broker. Tickets hold slot
// leases in a pool, every pool carries a generation, and the whole state can
// be snapshotted and restored atomically.
type MatchBroker struct{}

// NewMatchBroker validates cfg and returns an empty broker.
func NewMatchBroker(cfg Config) (*MatchBroker, error) {
	return &MatchBroker{}, nil
}

// OpenPool creates an empty match pool with the given slot capacity.
func (b *MatchBroker) OpenPool(name string, capacity int64) error {
	return errNotImplemented
}

// Issue reserves weight slots in a pool and returns a fresh ticket id.
func (b *MatchBroker) Issue(pool string, generation uint64, weight int64, ttl uint64, now uint64) (uint64, error) {
	return 0, errNotImplemented
}

// Extend renews an active ticket lease; a ticket at or past its deadline is
// reclaimed first and reported as lapsed.
func (b *MatchBroker) Extend(id uint64, generation uint64, ttl uint64, now uint64) error {
	return errNotImplemented
}

// Close returns a ticket's slots to its pool exactly once.
func (b *MatchBroker) Close(id uint64) error {
	return errNotImplemented
}

// Fence advances a pool to a strictly greater generation and invalidates every
// ticket issued under the previous generation.
func (b *MatchBroker) Fence(pool string, generation uint64) error {
	return errNotImplemented
}

// Reclaim returns every active ticket whose deadline is at or before now.
func (b *MatchBroker) Reclaim(now uint64) int {
	return 0
}

// Snapshot serializes the active state. The result is deterministic.
func (b *MatchBroker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot as a whole and swaps state only on success.
func (b *MatchBroker) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters.
func (b *MatchBroker) Stats() MatchStats {
	return MatchStats{}
}

// PoolView returns one pool's state.
func (b *MatchBroker) PoolView(name string) (PoolView, error) {
	return PoolView{}, errNotImplemented
}

// TicketView returns one ticket's state.
func (b *MatchBroker) TicketView(id uint64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}
