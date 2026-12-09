package task

import "errors"

// Sentinel errors exposed by the FIX session fence state machine.
var (
	ErrInvalidConfig     = errors.New("invalid config")
	ErrInvalidSession    = errors.New("invalid session id")
	ErrInvalidGeneration = errors.New("invalid generation")
	ErrSessionExists     = errors.New("session already exists")
	ErrSessionUnknown    = errors.New("session is unknown")
	ErrSessionRetired    = errors.New("session is retired")
	ErrSessionCapacity   = errors.New("session capacity exceeded")
	ErrStaleGeneration   = errors.New("stale generation rejected")
	ErrFutureGeneration  = errors.New("future generation rejected")
	ErrGenerationGap     = errors.New("generation must advance by one")
	ErrReplaySequence    = errors.New("replayed sequence rejected")
	ErrSequenceTooOld    = errors.New("sequence outside replay window")
	ErrDuplicateGap      = errors.New("duplicate gap sequence")
	ErrGapCapacity       = errors.New("gap capacity exceeded")
	ErrGapSpan           = errors.New("gap span exceeded")
	ErrQuotaExhausted    = errors.New("outbound quota exhausted")
	ErrInvalidAck        = errors.New("invalid acknowledgement")
	ErrAckOutOfOrder     = errors.New("acknowledgement out of order")
	ErrDuplicateAck      = errors.New("duplicate acknowledgement")
	ErrInvalidSnapshot   = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Generation fences all traffic belonging to one FIX session incarnation.
type Generation uint64

// Config holds the hard limits enforced by an Engine.
type Config struct {
	MaxSessions        int
	MaxGapEntries      int
	MaxGapSpan         uint64
	ReplayWindow       uint64
	MaxPendingOutbound int
}

// Frame is one inbound sequence-numbered message tagged with its generation.
type Frame struct {
	Gen     Generation
	Seq     uint64
	Payload []byte
}

// Delivery is a message released to the application in sequence order.
type Delivery struct {
	Gen     Generation
	Seq     uint64
	Payload []byte
}

// GapEntry is one buffered out-of-order message.
type GapEntry struct {
	Seq     uint64
	Payload []byte
}

// Snapshot is the complete restorable state of one FIX session.
type Snapshot struct {
	SessionID     string
	Gen           Generation
	InboundNext   uint64
	OutboundNext  uint64
	AckedOutbound uint64
	Gaps          []GapEntry
}

// Stats is a point-in-time counter view.
type Stats struct {
	Sessions   int
	Active     int
	Delivered  uint64
	Rejected   uint64
	GapsQueued int
	Snapshots  uint64
}

// Engine owns all sessions and their generational fences.
type Engine struct{}

// Session is one FIX session incarnation.
type Session struct{}

// GapQueue is an immutable view over the buffered gap entries.
type GapQueue struct {
	entries []GapEntry
}

// NewEngine validates cfg and returns an empty Engine.
func NewEngine(cfg Config) (*Engine, error) {
	return nil, errNotImplemented
}

// OpenSession creates session id at the requested generation.
func (e *Engine) OpenSession(id string, gen Generation) (*Session, error) {
	return nil, errNotImplemented
}

// Recover validates snap and atomically installs it, fencing the previous generation.
func (e *Engine) Recover(snap Snapshot) (*Session, error) {
	return nil, errNotImplemented
}

// Retire permanently closes a session incarnation.
func (e *Engine) Retire(id string) error {
	return errNotImplemented
}

// Session returns the current incarnations of id, active or retired.
func (e *Engine) Session(id string) (*Session, error) {
	return nil, errNotImplemented
}

// Stats returns the current counters.
func (e *Engine) Stats() Stats {
	return Stats{}
}

// AcceptInbound validates a frame and returns every newly contiguous delivery.
func (s *Session) AcceptInbound(f Frame) ([]Delivery, error) {
	return nil, errNotImplemented
}

// DrainGaps releases at most max contiguous buffered deliveries; max <= 0 means all.
func (s *Session) DrainGaps(max int) ([]Delivery, error) {
	return nil, errNotImplemented
}

// NextOutbound allocates the next outbound sequence number.
func (s *Session) NextOutbound() (uint64, error) {
	return 0, errNotImplemented
}

// AckOutbound acknowledges outbound sequence seq in strict FIFO order.
func (s *Session) AckOutbound(seq uint64) error {
	return errNotImplemented
}

// Snapshot returns a detached copy of the session state.
func (s *Session) Snapshot() Snapshot {
	return Snapshot{}
}

// Generation returns the session generation.
func (s *Session) Generation() Generation {
	return 0
}

// InboundNext returns the next expected inbound sequence number.
func (s *Session) InboundNext() uint64 {
	return 0
}

// OutboundNext returns the next outbound sequence number to allocate.
func (s *Session) OutboundNext() uint64 {
	return 0
}

// PendingOutbound returns the number of allocated but unacknowledged outbound messages.
func (s *Session) PendingOutbound() int {
	return 0
}

// GapQueue returns a copy of the buffered gap entries.
func (s *Session) GapQueue() GapQueue {
	return GapQueue{}
}

// Len returns the number of buffered gap entries.
func (q GapQueue) Len() int {
	return 0
}

// Peek returns the first buffered gap entry.
func (q GapQueue) Peek() (GapEntry, bool) {
	return GapEntry{}, false
}

// Seqs returns the buffered gap sequence numbers in ascending order.
func (q GapQueue) Seqs() []uint64 {
	return nil
}
