package task

import "errors"

// errNotImplemented marks the placeholder bodies shipped with the package.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrStaleEpoch reports a request, reply or snapshot that belongs to a
	// session generation which is no longer the live one.
	ErrStaleEpoch = errors.New("session epoch is stale")
	// ErrEpochOrder reports a create that does not advance the generation, or
	// a create attempted after the generation ceiling was reached.
	ErrEpochOrder = errors.New("session epoch is out of order")
	// ErrSessionClosed reports a destroy without a live session or a destroy
	// whose generation does not match the live session.
	ErrSessionClosed = errors.New("session is not open at that epoch")
	// ErrBadSlot reports a slot count or slot number outside the slot table.
	ErrBadSlot = errors.New("slot number is outside the slot table")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid session fence snapshot")
)

// MaxEpoch is the highest session generation a fence ever accepts. Once a
// generation reached it, every further create is refused; the generation never
// wraps back to zero.
const MaxEpoch uint64 = ^uint64(0)

// SlotView is a read-only copy of one slot of the live session table.
type SlotView struct {
	Slot     int
	Epoch    uint64
	Seq      int
	Running  bool
	HasReply bool
	Reply    []byte
}

// FenceStats counts the operations handled by one fence. Reading the counters
// never changes them.
type FenceStats struct {
	Creates        int
	Destroys       int
	StaleRejects   int
	AuditedReplies int
	Begins         int
	Completes      int
}

// NfsSessionEpochFence keeps one NFSv4.1 session generation behind a destroy
// fence. Slot occupations and reply cache entries belong to exactly one
// generation; a reply whose generation was already fenced off is diverted to
// the audit counters instead of touching the live slot table.
type NfsSessionEpochFence struct {
	slotCount int
}

// NewNfsSessionEpochFence creates a fence with a fixed slot table size. A slot
// count below one is rejected and no usable fence is returned.
func NewNfsSessionEpochFence(slotCount int) (*NfsSessionEpochFence, error) {
	return &NfsSessionEpochFence{slotCount: slotCount}, nil
}

// CreateSession opens a session at the given generation. Without a live
// session the generation must be positive; with a live session a second create
// is refused. After a destroy the new generation must be strictly greater than
// the destroyed one.
func (f *NfsSessionEpochFence) CreateSession(epoch uint64) error {
	return errNotImplemented
}

// DestroySession closes the session at the given generation. The generation
// must match the live session. The fence is raised before the slot table and
// the reply cache are dropped.
func (f *NfsSessionEpochFence) DestroySession(epoch uint64) error {
	return errNotImplemented
}

// Begin marks a slot as executing one request of the given generation. A
// generation other than the live one is refused and leaves the slot free; a
// slot that is already executing is refused.
func (f *NfsSessionEpochFence) Begin(slot, seq int, epoch uint64) error {
	return errNotImplemented
}

// Complete stores the reply of a request that is executing at the given
// generation. A generation that is no longer live is only audited. A slot that
// is not executing the same sequence is refused, and a repeated completion
// never replaces the first reply.
func (f *NfsSessionEpochFence) Complete(slot, seq int, epoch uint64, reply []byte) error {
	return errNotImplemented
}

// AcceptReply reports whether a reply of the given generation may be accepted
// by the live session. A fenced generation reports false and is audited.
func (f *NfsSessionEpochFence) AcceptReply(epoch uint64) (bool, error) {
	return false, errNotImplemented
}

// LastEpoch returns the highest generation this fence has seen.
func (f *NfsSessionEpochFence) LastEpoch() uint64 {
	return 0
}

// Epoch returns the generation of the live session, or zero when no session is
// open.
func (f *NfsSessionEpochFence) Epoch() uint64 {
	return 0
}

// Fence returns the generation barrier raised by the last destroy, or zero
// before the first destroy. It never decreases.
func (f *NfsSessionEpochFence) Fence() uint64 {
	return 0
}

// SlotState reports one slot of the live session at the given generation. The
// returned view is a copy; changing it does not touch the fence.
func (f *NfsSessionEpochFence) SlotState(slot int, epoch uint64) (SlotView, error) {
	return SlotView{}, errNotImplemented
}

// Snapshot serializes the session generation, the fence, the slot table and
// the reply cache.
func (f *NfsSessionEpochFence) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the fence state with the snapshot content. A snapshot from
// an older generation is refused; malformed snapshot data leaves the current
// state untouched.
func (f *NfsSessionEpochFence) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the counters of one fence.
func (f *NfsSessionEpochFence) Stats() FenceStats {
	return FenceStats{}
}
