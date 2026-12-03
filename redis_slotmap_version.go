package task

import "errors"

// errNotImplemented is returned by every entry point while the versioned slot
// map is still missing.
var errNotImplemented = errors.New("not implemented")

// Decision error codes reported by RedisSlotmapVersion.
var (
	// ErrSlotOutOfRange reports a slot number outside the configured range.
	ErrSlotOutOfRange = errors.New("slot out of range")
	// ErrMapIncomplete reports a full table that does not cover every slot or
	// carries a non-positive version.
	ErrMapIncomplete = errors.New("slot map does not cover every slot")
	// ErrVersionStale reports a submission whose version cannot advance the
	// current map version.
	ErrVersionStale = errors.New("slot map version is stale")
	// ErrSlotUnassigned reports a slot without an owner and an unknown or
	// already released request number.
	ErrSlotUnassigned = errors.New("slot has no owner")
	// ErrRedirectBudget reports a redirect charge beyond the budget of the
	// request.
	ErrRedirectBudget = errors.New("redirect budget exhausted")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid slot map snapshot")
)

// DefaultSlotCount is the slot count used when construction receives a
// non-positive slot count.
const DefaultSlotCount = 16384

// SlotmapStats summarizes one slot map: the slot range, the assignment split,
// the current version and the two refusal counters.
type SlotmapStats struct {
	Slots          int
	Assigned       int
	Unassigned     int
	Version        int
	VersionRejects int
	BudgetRejects  int
}

// RedisSlotmapVersion keeps the owner of every slot together with a monotonic
// version, refreshes the whole table, applies single-slot moves and bounds the
// redirects of each request.
type RedisSlotmapVersion struct{}

// NewRedisSlotmapVersion creates an unloaded map. A non-positive slot count
// falls back to DefaultSlotCount and a negative redirect budget becomes zero.
func NewRedisSlotmapVersion(slotCount, maxRedirects int) *RedisSlotmapVersion {
	return &RedisSlotmapVersion{}
}

// LoadFull replaces the whole table with owners when the submission carries a
// version above the current one and covers every slot.
func (m *RedisSlotmapVersion) LoadFull(owners []string, version int) error {
	return errNotImplemented
}

// ApplyMoved assigns one slot to node and advances the map version when the
// submitted version is above the current one.
func (m *RedisSlotmapVersion) ApplyMoved(slot int, node string, version int) error {
	return errNotImplemented
}

// OwnerOf reports the node that owns one slot.
func (m *RedisSlotmapVersion) OwnerOf(slot int) (string, error) {
	return "", errNotImplemented
}

// Version reports the current map version.
func (m *RedisSlotmapVersion) Version() int {
	return 0
}

// Unassigned lists every slot without an owner in ascending slot order.
func (m *RedisSlotmapVersion) Unassigned() []int {
	return nil
}

// SlotCount reports the configured slot count.
func (m *RedisSlotmapVersion) SlotCount() int {
	return 0
}

// BeginRequest registers one request and returns its request number.
func (m *RedisSlotmapVersion) BeginRequest() int {
	return 0
}

// ChargeRedirect consumes one redirect from the budget of the request.
func (m *RedisSlotmapVersion) ChargeRedirect(req int) error {
	return errNotImplemented
}

// ReleaseRequest closes the request and clears its redirect count.
func (m *RedisSlotmapVersion) ReleaseRequest(req int) error {
	return errNotImplemented
}

// Snapshot serializes the version, the full ownership table and the counters.
func (m *RedisSlotmapVersion) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the map state with the snapshot content.
func (m *RedisSlotmapVersion) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the slot range, the assignment split and the refusal counters.
func (m *RedisSlotmapVersion) Stats() SlotmapStats {
	return SlotmapStats{}
}
