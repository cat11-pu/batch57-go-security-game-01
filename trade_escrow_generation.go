package task

import "errors"

var (
	ErrInvalidConfig        = errors.New("invalid config")
	ErrPlayerExists         = errors.New("player already exists")
	ErrPlayerUnknown        = errors.New("player is unknown")
	ErrInvalidUnits         = errors.New("invalid units")
	ErrInvalidRound         = errors.New("invalid round")
	ErrInsufficientItems    = errors.New("insufficient held items")
	ErrCapacityExceeded     = errors.New("capacity exceeded")
	ErrQuotaExceeded        = errors.New("escrow quota exceeded")
	ErrOfferUnknown         = errors.New("offer is unknown")
	ErrOfferClosed          = errors.New("offer is already closed")
	ErrRoundIncomplete      = errors.New("round needs exactly two active offers")
	ErrRoundFull            = errors.New("round already holds two active offers")
	ErrSelfTrade            = errors.New("round pairs the same player")
	ErrGenerationStale      = errors.New("offer generation is stale")
	ErrGenerationRegression = errors.New("generation cannot regress or be reused")
	ErrInvalidSnapshot      = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config controls the hard limits of an Escrow.
type Config struct {
	MaxPlayers int
	MaxOffers  int
	MaxUnits   int
	MaxEscrow  int
}

// Stats is a point-in-time counter view.
type Stats struct {
	Players        int
	ActiveOffers   int
	EscrowedUnits  int
	Granted        uint64
	Deposited      uint64
	Cancelled      uint64
	SettledRounds  uint64
	VoidedOffers   uint64
	Rejected       uint64
	GenerationHops uint64
}

// PlayerInfo is a read-only view of one player.
type PlayerInfo struct {
	Name       string
	Slots      int
	Held       int
	Escrowed   int
	Free       int
	Generation uint64
	Offers     int
}

// OfferState is the lifecycle state of one escrow offer.
type OfferState uint8

const (
	OfferActive OfferState = iota
	OfferSettled
	OfferCancelled
	OfferVoided
)

// OfferInfo is a read-only view of one escrow offer.
type OfferInfo struct {
	ID         uint64
	Player     string
	Generation uint64
	Round      uint64
	Units      int
	State      OfferState
}

// Escrow is a concurrent inventory trade escrow with slots, generations and snapshots.
type Escrow struct{}

// NewEscrow validates cfg and returns an empty Escrow.
func NewEscrow(cfg Config) (*Escrow, error) {
	return nil, errNotImplemented
}

// RegisterPlayer creates a player with a positive slot capacity.
func (g *Escrow) RegisterPlayer(name string, slots int) error {
	return errNotImplemented
}

// Grant adds held units to a player without exceeding slot capacity.
func (g *Escrow) Grant(name string, units int) error {
	return errNotImplemented
}

// Deposit locks held units into an escrow offer for one trade round.
func (g *Escrow) Deposit(player string, generation uint64, round uint64, units int) (uint64, error) {
	return 0, errNotImplemented
}

// Cancel voids one active offer and returns its units to the owner exactly once.
func (g *Escrow) Cancel(id uint64) error {
	return errNotImplemented
}

// Commit settles one round with exactly two active offers from distinct players.
func (g *Escrow) Commit(round uint64) error {
	return errNotImplemented
}

// AdvanceGeneration fences a player forward and voids every active offer of the old generation.
func (g *Escrow) AdvanceGeneration(player string, generation uint64) error {
	return errNotImplemented
}

// Snapshot serializes the live state; only active offers are included.
func (g *Escrow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates the whole snapshot into a temporary state and swaps only on success.
func (g *Escrow) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the current counters.
func (g *Escrow) Stats() Stats {
	return Stats{}
}

// PlayerInfo returns a copy of one player's state.
func (g *Escrow) PlayerInfo(name string) (PlayerInfo, error) {
	return PlayerInfo{}, errNotImplemented
}

// OfferInfo returns a copy of one offer's state.
func (g *Escrow) OfferInfo(id uint64) (OfferInfo, error) {
	return OfferInfo{}, errNotImplemented
}
