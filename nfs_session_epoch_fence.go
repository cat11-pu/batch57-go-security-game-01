package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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

type sessionSlot struct {
	Epoch    uint64 `json:"epoch"`
	Seq      int    `json:"seq"`
	Running  bool   `json:"running"`
	HasReply bool   `json:"has_reply"`
	Reply    []byte `json:"reply,omitempty"`
}

const snapshotVersion = 1

type sessionSnapshot struct {
	Version   int           `json:"version"`
	SlotCount int           `json:"slot_count"`
	Epoch     uint64        `json:"epoch"`
	LastEpoch uint64        `json:"last_epoch"`
	Fence     uint64        `json:"fence"`
	Slots     []sessionSlot `json:"slots"`
	Stats     FenceStats    `json:"stats"`
}

// NfsSessionEpochFence keeps one NFSv4.1 session generation behind a destroy
// fence. Slot occupations and reply cache entries belong to exactly one
// generation; a reply whose generation was already fenced off is diverted to
// the audit counters instead of touching the live slot table.
type NfsSessionEpochFence struct {
	mu        sync.RWMutex
	slotCount int
	epoch     uint64
	lastEpoch uint64
	fence     uint64
	slots     []sessionSlot
	stats     FenceStats
}

// NewNfsSessionEpochFence creates a fence with a fixed slot table size. A slot
// count below one is rejected and no usable fence is returned.
func NewNfsSessionEpochFence(slotCount int) (*NfsSessionEpochFence, error) {
	if slotCount <= 0 {
		return nil, ErrBadSlot
	}
	return &NfsSessionEpochFence{slotCount: slotCount}, nil
}

// CreateSession opens a session at the given generation. Without a live
// session the generation must be positive; with a live session a second create
// is refused. After a destroy the new generation must be strictly greater than
// the destroyed one.
func (f *NfsSessionEpochFence) CreateSession(epoch uint64) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if epoch == 0 || f.epoch != 0 || epoch <= f.lastEpoch {
		return ErrEpochOrder
	}

	slots := make([]sessionSlot, f.slotCount)
	for i := range slots {
		slots[i].Epoch = epoch
	}
	f.slots = slots
	f.epoch = epoch
	f.lastEpoch = epoch
	f.stats.Creates++
	return nil
}

// DestroySession closes the session at the given generation. The generation
// must match the live session. The fence is raised before the slot table and
// the reply cache are dropped.
func (f *NfsSessionEpochFence) DestroySession(epoch uint64) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.epoch == 0 || epoch != f.epoch {
		return ErrSessionClosed
	}

	f.fence = epoch
	f.slots = nil
	f.epoch = 0
	f.stats.Destroys++
	return nil
}

// Begin marks a slot as executing one request of the given generation. A
// generation other than the live one is refused and leaves the slot free; a
// slot that is already executing is refused.
func (f *NfsSessionEpochFence) Begin(slot, seq int, epoch uint64) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if slot < 0 || slot >= f.slotCount {
		return ErrBadSlot
	}
	if f.epoch == 0 || epoch != f.epoch {
		f.stats.StaleRejects++
		return ErrStaleEpoch
	}
	if f.slots[slot].Running {
		return ErrBadSlot
	}
	if f.slots[slot].HasReply && seq <= f.slots[slot].Seq {
		return ErrBadSlot
	}

	f.slots[slot] = sessionSlot{
		Epoch:   epoch,
		Seq:     seq,
		Running: true,
	}
	f.stats.Begins++
	return nil
}

// Complete stores the reply of a request that is executing at the given
// generation. A generation that is no longer live is only audited. A slot that
// is not executing the same sequence is refused, and a repeated completion
// never replaces the first reply.
func (f *NfsSessionEpochFence) Complete(slot, seq int, epoch uint64, reply []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if slot < 0 || slot >= f.slotCount {
		return ErrBadSlot
	}
	if f.epoch == 0 || epoch != f.epoch {
		f.stats.StaleRejects++
		f.stats.AuditedReplies++
		return ErrStaleEpoch
	}
	if !f.slots[slot].Running || f.slots[slot].Seq != seq {
		return ErrBadSlot
	}

	f.slots[slot].Running = false
	f.slots[slot].HasReply = true
	f.slots[slot].Reply = append([]byte(nil), reply...)
	f.stats.Completes++
	return nil
}

// AcceptReply reports whether a reply of the given generation may be accepted
// by the live session. A fenced generation reports false and is audited.
func (f *NfsSessionEpochFence) AcceptReply(epoch uint64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.epoch != 0 && epoch == f.epoch {
		return true, nil
	}
	f.stats.AuditedReplies++
	return false, nil
}

// LastEpoch returns the highest generation this fence has seen.
func (f *NfsSessionEpochFence) LastEpoch() uint64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.lastEpoch
}

// Epoch returns the generation of the live session, or zero when no session is
// open.
func (f *NfsSessionEpochFence) Epoch() uint64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.epoch
}

// Fence returns the generation barrier raised by the last destroy, or zero
// before the first destroy. It never decreases.
func (f *NfsSessionEpochFence) Fence() uint64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.fence
}

// SlotState reports one slot of the live session at the given generation. The
// returned view is a copy; changing it does not touch the fence.
func (f *NfsSessionEpochFence) SlotState(slot int, epoch uint64) (SlotView, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	if slot < 0 || slot >= f.slotCount {
		return SlotView{}, ErrBadSlot
	}
	if f.epoch == 0 || epoch != f.epoch {
		return SlotView{}, ErrStaleEpoch
	}

	state := f.slots[slot]
	return SlotView{
		Slot:     slot,
		Epoch:    state.Epoch,
		Seq:      state.Seq,
		Running:  state.Running,
		HasReply: state.HasReply,
		Reply:    append([]byte(nil), state.Reply...),
	}, nil
}

// Snapshot serializes the session generation, the fence, the slot table and
// the reply cache.
func (f *NfsSessionEpochFence) Snapshot() ([]byte, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	slots := make([]sessionSlot, len(f.slots))
	for i, slot := range f.slots {
		slots[i] = slot
		slots[i].Reply = append([]byte(nil), slot.Reply...)
	}
	return json.Marshal(sessionSnapshot{
		Version:   snapshotVersion,
		SlotCount: f.slotCount,
		Epoch:     f.epoch,
		LastEpoch: f.lastEpoch,
		Fence:     f.fence,
		Slots:     slots,
		Stats:     f.stats,
	})
}

// Restore replaces the fence state with the snapshot content. A snapshot from
// an older generation is refused; malformed snapshot data leaves the current
// state untouched.
func (f *NfsSessionEpochFence) Restore(data []byte) error {
	var snapshot sessionSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshot(&snapshot, f.slotCount); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if snapshot.Epoch != 0 && snapshot.Epoch <= f.fence {
		return ErrStaleEpoch
	}
	if snapshot.Fence < f.fence || snapshot.LastEpoch < f.lastEpoch {
		return ErrStaleEpoch
	}
	if f.epoch != 0 && snapshot.Epoch != f.epoch {
		return ErrStaleEpoch
	}

	slots := make([]sessionSlot, len(snapshot.Slots))
	for i, slot := range snapshot.Slots {
		slots[i] = slot
		slots[i].Reply = append([]byte(nil), slot.Reply...)
	}
	f.slots = slots
	f.epoch = snapshot.Epoch
	f.lastEpoch = snapshot.LastEpoch
	f.fence = snapshot.Fence
	f.stats = snapshot.Stats
	return nil
}

// Stats returns the counters of one fence.
func (f *NfsSessionEpochFence) Stats() FenceStats {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.stats
}

func validateSnapshot(snapshot *sessionSnapshot, slotCount int) error {
	if snapshot.Version != snapshotVersion || snapshot.SlotCount != slotCount {
		return ErrInvalidSnapshot
	}
	if snapshot.LastEpoch < snapshot.Fence {
		return ErrInvalidSnapshot
	}
	if snapshot.Epoch == 0 {
		if len(snapshot.Slots) != 0 {
			return ErrInvalidSnapshot
		}
	} else {
		if snapshot.Epoch > snapshot.LastEpoch || snapshot.Epoch <= snapshot.Fence {
			return ErrInvalidSnapshot
		}
		if len(snapshot.Slots) != slotCount {
			return ErrInvalidSnapshot
		}
	}
	if !validStats(snapshot.Stats) {
		return ErrInvalidSnapshot
	}
	for _, slot := range snapshot.Slots {
		if slot.Epoch != snapshot.Epoch {
			return ErrInvalidSnapshot
		}
		if slot.Running && slot.HasReply {
			return ErrInvalidSnapshot
		}
		if !slot.HasReply && len(slot.Reply) != 0 {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

func validStats(stats FenceStats) bool {
	return stats.Creates >= 0 &&
		stats.Destroys >= 0 &&
		stats.StaleRejects >= 0 &&
		stats.AuditedReplies >= 0 &&
		stats.Begins >= 0 &&
		stats.Completes >= 0
}
