package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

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

// snapshotFormat identifies the serialization layout produced by Snapshot.
const snapshotFormat = "redis-slotmap-version/v1"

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

// requestState tracks the redirect consumption of one BeginRequest handle.
// A released request keeps a tombstone so that repeated Release calls stay
// idempotent while later charges are rejected.
type requestState struct {
	charges  int
	released bool
}

// snapshotState is the portable, checksummed body of a Snapshot payload.
// The JSON tags keep the compact counter keys (for example "assigned":4).
type snapshotState struct {
	Format         string   `json:"format"`
	SlotCount      int      `json:"slots"`
	Version        int      `json:"version"`
	Owners         []string `json:"owners"`
	Assigned       int      `json:"assigned"`
	Unassigned     int      `json:"unassigned"`
	VersionRejects int      `json:"version_rejects"`
	BudgetRejects  int      `json:"budget_rejects"`
}

// snapshotEnvelope wraps the compact state body with an integrity checksum.
type snapshotEnvelope struct {
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// RedisSlotmapVersion keeps the owner of every slot together with a monotonic
// version, refreshes the whole table, applies single-slot moves and bounds the
// redirects of each request.
//
// All state is guarded by mu. The owners slice is treated as an immutable
// published snapshot: every update builds a fresh slice and swaps the header
// under the write lock, so concurrent readers always observe a complete table
// (either the old one or the new one), never a partially rewritten one.
type RedisSlotmapVersion struct {
	mu             sync.RWMutex
	slotCount      int
	maxRedirects   int
	owners         []string
	version        int
	versionRejects int
	budgetRejects  int

	requestSeq int
	requests   map[int]*requestState
}

// NewRedisSlotmapVersion creates an unloaded map. A non-positive slot count
// falls back to DefaultSlotCount and a negative redirect budget becomes zero.
func NewRedisSlotmapVersion(slotCount, maxRedirects int) *RedisSlotmapVersion {
	if slotCount <= 0 {
		slotCount = DefaultSlotCount
	}
	if maxRedirects < 0 {
		maxRedirects = 0
	}
	return &RedisSlotmapVersion{
		slotCount:    slotCount,
		maxRedirects: maxRedirects,
		owners:       make([]string, slotCount),
		requests:     make(map[int]*requestState),
	}
}

// LoadFull replaces the whole table with owners when the submission carries a
// version above the current one and covers every slot. Equal-version identical
// tables are idempotent; equal-version conflicting tables are rejected as
// stale and never overwrite existing ownership.
func (m *RedisSlotmapVersion) LoadFull(owners []string, version int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Completeness is a hard gate: a malformed submission never touches the
	// table and is not counted as a version refusal.
	if version <= 0 || len(owners) != m.slotCount {
		return ErrMapIncomplete
	}
	for _, node := range owners {
		if node == "" {
			return ErrMapIncomplete
		}
	}

	switch {
	case version < m.version:
		m.versionRejects++
		return ErrVersionStale
	case version == m.version:
		if sameOwners(m.owners, owners) {
			return nil
		}
		m.versionRejects++
		return ErrVersionStale
	default: // version > m.version
		next := append([]string(nil), owners...)
		m.owners = next
		m.version = version
		return nil
	}
}

// ApplyMoved assigns one slot to node. A version below the current one is
// stale; an equal version accepts only the same slot/value pair as an
// idempotent retry; a higher version advances the map version after changing
// the single slot.
func (m *RedisSlotmapVersion) ApplyMoved(slot int, node string, version int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if slot < 0 || slot >= m.slotCount {
		return ErrSlotOutOfRange
	}

	switch {
	case version < m.version:
		m.versionRejects++
		return ErrVersionStale
	case version == m.version:
		if m.owners[slot] == node {
			return nil
		}
		m.versionRejects++
		return ErrVersionStale
	default: // version > m.version
		next := append([]string(nil), m.owners...)
		next[slot] = node
		m.owners = next
		m.version = version
		return nil
	}
}

// OwnerOf reports the node that owns one slot. An in-range slot with no owner
// returns ErrSlotUnassigned rather than an empty node.
func (m *RedisSlotmapVersion) OwnerOf(slot int) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if slot < 0 || slot >= m.slotCount {
		return "", ErrSlotOutOfRange
	}
	node := m.owners[slot]
	if node == "" {
		return "", ErrSlotUnassigned
	}
	return node, nil
}

// Version reports the current map version.
func (m *RedisSlotmapVersion) Version() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.version
}

// Unassigned lists every slot without an owner in ascending slot order. The
// returned slice is a fresh copy owned by the caller.
func (m *RedisSlotmapVersion) Unassigned() []int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	unassigned := make([]int, 0)
	for slot, node := range m.owners {
		if node == "" {
			unassigned = append(unassigned, slot)
		}
	}
	return unassigned
}

// SlotCount reports the configured slot count.
func (m *RedisSlotmapVersion) SlotCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.slotCount
}

// BeginRequest registers one independent redirect budget and returns its
// positive request number.
func (m *RedisSlotmapVersion) BeginRequest() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.requestSeq++
	req := m.requestSeq
	m.requests[req] = &requestState{}
	return req
}

// ChargeRedirect consumes one redirect from the request budget. Once the
// budget is exhausted the next charge fails with ErrRedirectBudget and the
// refusal is counted; the last allowed charge is never released for free.
// Unknown or released request numbers report ErrSlotUnassigned without
// creating state or touching another request.
func (m *RedisSlotmapVersion) ChargeRedirect(req int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.requests[req]
	if !ok || state.released {
		return ErrSlotUnassigned
	}
	if state.charges >= m.maxRedirects {
		m.budgetRejects++
		return ErrRedirectBudget
	}
	state.charges++
	return nil
}

// ReleaseRequest closes a live request and clears its redirect count. Releasing
// the same request repeatedly is idempotent; releasing an unknown number is
// an error.
func (m *RedisSlotmapVersion) ReleaseRequest(req int) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	state, ok := m.requests[req]
	if !ok {
		return ErrSlotUnassigned
	}
	state.released = true
	state.charges = 0
	return nil
}

// Snapshot serializes the version, the full ownership table and the refusal
// counters into a self-checking payload.
func (m *RedisSlotmapVersion) Snapshot() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	assigned := 0
	for _, node := range m.owners {
		if node != "" {
			assigned++
		}
	}
	state := snapshotState{
		Format:         snapshotFormat,
		SlotCount:      m.slotCount,
		Version:        m.version,
		Owners:         append([]string(nil), m.owners...),
		Assigned:       assigned,
		Unassigned:     m.slotCount - assigned,
		VersionRejects: m.versionRejects,
		BudgetRejects:  m.budgetRejects,
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("marshal slotmap snapshot: %w", err)
	}
	checksum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Payload:  payload,
		Checksum: hex.EncodeToString(checksum[:]),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("marshal snapshot envelope: %w", err)
	}
	return data, nil
}

// Restore replaces the map state with a verified snapshot. Any malformed,
// tampered or internally inconsistent payload yields ErrInvalidSnapshot and
// leaves the current map untouched.
func (m *RedisSlotmapVersion) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrInvalidSnapshot
	}
	if len(envelope.Payload) == 0 || envelope.Checksum == "" {
		return ErrInvalidSnapshot
	}
	checksum := sha256.Sum256(envelope.Payload)
	if hex.EncodeToString(checksum[:]) != envelope.Checksum {
		return ErrInvalidSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return ErrInvalidSnapshot
	}
	if !validSnapshot(state) {
		return ErrInvalidSnapshot
	}
	owners := append([]string(nil), state.Owners...)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.slotCount = state.SlotCount
	m.owners = owners
	m.version = state.Version
	m.versionRejects = state.VersionRejects
	m.budgetRejects = state.BudgetRejects
	return nil
}

// Stats returns the slot range, the assignment split and the refusal counters.
func (m *RedisSlotmapVersion) Stats() SlotmapStats {
	m.mu.RLock()
	defer m.mu.RUnlock()

	assigned := 0
	for _, node := range m.owners {
		if node != "" {
			assigned++
		}
	}
	return SlotmapStats{
		Slots:          m.slotCount,
		Assigned:       assigned,
		Unassigned:     m.slotCount - assigned,
		Version:        m.version,
		VersionRejects: m.versionRejects,
		BudgetRejects:  m.budgetRejects,
	}
}

// sameOwners reports whether two tables carry identical owners at every slot.
func sameOwners(current, submitted []string) bool {
	if len(current) != len(submitted) {
		return false
	}
	for slot := range current {
		if current[slot] != submitted[slot] {
			return false
		}
	}
	return true
}

// validSnapshot checks the envelope body for structural and counter
// consistency before any live state is replaced.
func validSnapshot(state snapshotState) bool {
	if state.Format != snapshotFormat || state.SlotCount <= 0 {
		return false
	}
	if len(state.Owners) != state.SlotCount {
		return false
	}
	if state.Version < 0 || state.VersionRejects < 0 || state.BudgetRejects < 0 {
		return false
	}
	assigned := 0
	for _, node := range state.Owners {
		if node != "" {
			assigned++
		}
	}
	return state.Assigned == assigned && state.Unassigned == state.SlotCount-assigned
}
