package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var (
	// ErrSessionNotFound reports an unknown session or one whose binding was
	// revoked and therefore no longer accepts requests.
	ErrSessionNotFound = errors.New("session not found")
	// ErrDeviceMismatch reports that a request does not carry the device key
	// and generation bound to the session.
	ErrDeviceMismatch = errors.New("device key or generation does not match the bound host")
	// ErrSlipPending reports that a transfer slip is still awaiting a decision.
	ErrSlipPending = errors.New("transfer slip is still pending")
	// ErrSlipExpired reports that a transfer slip is past its liveness window.
	ErrSlipExpired = errors.New("transfer slip has expired")
	// ErrSlipConsumed reports that a transfer slip has already reached a final
	// state and can no longer change.
	ErrSlipConsumed = errors.New("transfer slip has already concluded")
	// ErrTransferLimit reports that a session exhausted its transfer budget.
	ErrTransferLimit = errors.New("session transfer limit reached")
	// ErrCooldownActive reports that two transfer starts are closer than the
	// configured cooldown.
	ErrCooldownActive = errors.New("transfer cooldown has not elapsed")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid guard snapshot")
	// ErrInvalidSession reports a blank session number, user or device key.
	ErrInvalidSession = errors.New("invalid session identity")
	// ErrSlipNotFound reports an unknown transfer slip number.
	ErrSlipNotFound = errors.New("transfer slip not found")
)

// Slip states. A slip starts pending and ends confirmed, cancelled or expired;
// final states never move back to pending.
const (
	SlipPending   = "pending"
	SlipConfirmed = "confirmed"
	SlipCancelled = "cancelled"
	SlipExpired   = "expired"
)

// Attachment is the binding of one authenticated session to a single host
// device at one generation.
type Attachment struct {
	SessionID  string
	User       string
	DeviceKey  string
	Generation int64
	Since      int64
}

// Slip is a signed transfer request that moves a session from the source host
// to the target host once confirmed.
type Slip struct {
	SlipID     string
	SessionID  string
	FromKey    string
	ToKey      string
	Generation int64
	Issued     int64
	Deadline   int64
	State      string
}

// GuardStats summarizes sessions and transfer slips held by one guard.
type GuardStats struct {
	Sessions  int
	Attached  int
	Pending   int
	Confirmed int
	Cancelled int
	Expired   int
	Transfers int
}

const (
	slipLifetimeTicks int64 = 100
	snapshotKind            = "session-transfer-guard-snapshot"
	snapshotVersion         = 1
)

// SessionTransferGuard keeps each authenticated session bound to exactly one
// host device, issues transfer slips and switches the binding atomically.
type SessionTransferGuard struct {
	mu            sync.Mutex
	maxTransfers  int
	cooldownTicks int
	nextSlipSeq   uint64
	sessions      map[string]*sessionRecord
	slips         map[string]Slip
}

type sessionRecord struct {
	SessionID     string `json:"sessionID"`
	User          string `json:"user"`
	DeviceKey     string `json:"deviceKey"`
	Generation    int64  `json:"generation"`
	Since         int64  `json:"since"`
	Bound         bool   `json:"bound"`
	TransferCount int    `json:"transferCount"`
	LastBeginTick int64  `json:"lastBeginTick"`
	HasLastBegin  bool   `json:"hasLastBegin"`
	PendingSlipID string `json:"pendingSlipID"`
}

type snapshotData struct {
	Kind          string          `json:"kind"`
	Version       int             `json:"version"`
	MaxTransfers  int             `json:"maxTransfers"`
	CooldownTicks int             `json:"cooldownTicks"`
	NextSlipSeq   uint64          `json:"nextSlipSeq"`
	Sessions      []sessionRecord `json:"sessions"`
	Slips         []Slip          `json:"slips"`
}

// NewSessionTransferGuard creates a guard with a per-session transfer budget
// and a minimum distance between two transfer starts.
func NewSessionTransferGuard(maxTransfers, cooldownTicks int) *SessionTransferGuard {
	return &SessionTransferGuard{
		maxTransfers:  maxTransfers,
		cooldownTicks: cooldownTicks,
		sessions:      make(map[string]*sessionRecord),
		slips:         make(map[string]Slip),
	}
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func (record *sessionRecord) attachment() Attachment {
	return Attachment{
		SessionID:  record.SessionID,
		User:       record.User,
		DeviceKey:  record.DeviceKey,
		Generation: record.Generation,
		Since:      record.Since,
	}
}

func (g *SessionTransferGuard) ensureMapsLocked() {
	if g.sessions == nil {
		g.sessions = make(map[string]*sessionRecord)
	}
	if g.slips == nil {
		g.slips = make(map[string]Slip)
	}
}

func (g *SessionTransferGuard) clearPendingLocked(slip Slip) {
	record, ok := g.sessions[slip.SessionID]
	if ok && record.PendingSlipID == slip.SlipID {
		record.PendingSlipID = ""
	}
}

func (g *SessionTransferGuard) expirePendingLocked(slip Slip, tick int64) (Slip, bool) {
	if slip.State != SlipPending || tick <= slip.Deadline {
		return slip, false
	}
	slip.State = SlipExpired
	g.slips[slip.SlipID] = slip
	g.clearPendingLocked(slip)
	return slip, true
}

func invalidSnapshotError(detail string) error {
	return fmt.Errorf("%w: %s", ErrInvalidSnapshot, detail)
}

func validateSnapshot(snapshot *snapshotData) error {
	if snapshot.Kind != snapshotKind || snapshot.Version != snapshotVersion {
		return invalidSnapshotError("unsupported snapshot format or version")
	}

	sessionByID := make(map[string]*sessionRecord, len(snapshot.Sessions))
	for i := range snapshot.Sessions {
		record := &snapshot.Sessions[i]
		if isBlank(record.SessionID) {
			return invalidSnapshotError("session has an empty ID")
		}
		if _, exists := sessionByID[record.SessionID]; exists {
			return invalidSnapshotError("duplicate session ID")
		}
		if isBlank(record.User) {
			return invalidSnapshotError("session has an empty user")
		}
		if record.TransferCount < 0 || record.Generation < 0 {
			return invalidSnapshotError("negative session counter or generation")
		}
		if record.Bound {
			if isBlank(record.DeviceKey) || record.Generation < 1 {
				return invalidSnapshotError("bound session has incomplete host identity")
			}
		} else {
			if record.DeviceKey != "" {
				return invalidSnapshotError("unbound session still has a device key")
			}
			if record.PendingSlipID != "" {
				return invalidSnapshotError("unbound session still has a pending slip")
			}
		}
		if record.HasLastBegin != (record.TransferCount > 0) {
			return invalidSnapshotError("session transfer history is inconsistent")
		}
		sessionByID[record.SessionID] = record
	}

	slipByID := make(map[string]*Slip, len(snapshot.Slips))
	slipCountBySession := make(map[string]int, len(snapshot.Sessions))
	var maxSlipSeq uint64
	for i := range snapshot.Slips {
		slip := &snapshot.Slips[i]
		if isBlank(slip.SlipID) {
			return invalidSnapshotError("slip has an empty ID")
		}
		if _, exists := slipByID[slip.SlipID]; exists {
			return invalidSnapshotError("duplicate slip ID")
		}
		record, exists := sessionByID[slip.SessionID]
		if !exists {
			return invalidSnapshotError("slip references an unknown session")
		}
		if isBlank(slip.FromKey) || isBlank(slip.ToKey) || slip.Generation < 1 {
			return invalidSnapshotError("slip has incomplete transfer identity")
		}
		if slip.Generation > record.Generation {
			return invalidSnapshotError("slip generation is ahead of its session")
		}
		if slip.Deadline-slip.Issued != slipLifetimeTicks {
			return invalidSnapshotError("slip deadline does not match the liveness window")
		}
		switch slip.State {
		case SlipPending, SlipConfirmed, SlipCancelled, SlipExpired:
		default:
			return invalidSnapshotError("unknown slip state")
		}
		if suffix, ok := slipSequence(slip.SlipID); ok && suffix > maxSlipSeq {
			maxSlipSeq = suffix
		}
		slipByID[slip.SlipID] = slip
		slipCountBySession[slip.SessionID]++
	}

	for _, record := range snapshot.Sessions {
		if record.TransferCount != slipCountBySession[record.SessionID] {
			return invalidSnapshotError("transfer count does not match slip history")
		}
		if record.PendingSlipID == "" {
			continue
		}
		slip, exists := slipByID[record.PendingSlipID]
		if !exists || slip.State != SlipPending || slip.SessionID != record.SessionID {
			return invalidSnapshotError("session pending slip reference is invalid")
		}
	}

	for _, slip := range snapshot.Slips {
		if slip.State != SlipPending {
			continue
		}
		record := sessionByID[slip.SessionID]
		if !record.Bound || record.PendingSlipID != slip.SlipID {
			return invalidSnapshotError("pending slip is not the session active slip")
		}
		if slip.FromKey != record.DeviceKey || slip.Generation != record.Generation {
			return invalidSnapshotError("pending slip does not belong to the bound host")
		}
	}

	if snapshot.NextSlipSeq < maxSlipSeq {
		return invalidSnapshotError("next slip sequence would reuse an existing slip")
	}
	return nil
}

func slipSequence(slipID string) (uint64, bool) {
	const prefix = "slip-"
	if !strings.HasPrefix(slipID, prefix) {
		return 0, false
	}
	sequence, err := strconv.ParseUint(strings.TrimPrefix(slipID, prefix), 10, 64)
	if err != nil {
		return 0, false
	}
	return sequence, true
}

// Open binds a session to its first host device. Reopening an already bound
// session returns the existing binding.
func (g *SessionTransferGuard) Open(sessionID, user, deviceKey string, tick int64) (Attachment, error) {
	if isBlank(sessionID) || isBlank(user) || isBlank(deviceKey) {
		return Attachment{}, ErrInvalidSession
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	if record, exists := g.sessions[sessionID]; exists {
		if record.Bound {
			return record.attachment(), nil
		}
		record.User = user
		record.DeviceKey = deviceKey
		if record.Generation < 1 {
			record.Generation = 1
		}
		record.Since = tick
		record.Bound = true
		return record.attachment(), nil
	}

	record := &sessionRecord{
		SessionID:  sessionID,
		User:       user,
		DeviceKey:  deviceKey,
		Generation: 1,
		Since:      tick,
		Bound:      true,
	}
	g.sessions[sessionID] = record
	return record.attachment(), nil
}

// Begin issues a transfer slip for the session. Only the current host may
// start a transfer, and a pending slip is returned instead of a new one.
func (g *SessionTransferGuard) Begin(sessionID, fromKey, toKey string, tick int64) (Slip, error) {
	if isBlank(sessionID) || isBlank(fromKey) || isBlank(toKey) {
		return Slip{}, ErrInvalidSession
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	record, exists := g.sessions[sessionID]
	if !exists || !record.Bound {
		return Slip{}, ErrSessionNotFound
	}
	if fromKey != record.DeviceKey {
		return Slip{}, ErrDeviceMismatch
	}

	if record.PendingSlipID != "" {
		if existing, ok := g.slips[record.PendingSlipID]; ok {
			if existing.State == SlipPending && tick <= existing.Deadline {
				return existing, nil
			}
			if existing.State == SlipPending {
				existing, _ = g.expirePendingLocked(existing, tick)
			}
			g.clearPendingLocked(existing)
		} else {
			record.PendingSlipID = ""
		}
	}

	if g.maxTransfers <= 0 || record.TransferCount >= g.maxTransfers {
		return Slip{}, ErrTransferLimit
	}
	if g.cooldownTicks > 0 && record.HasLastBegin {
		if tick-record.LastBeginTick < int64(g.cooldownTicks) {
			return Slip{}, ErrCooldownActive
		}
	}

	var slipID string
	for {
		g.nextSlipSeq++
		slipID = fmt.Sprintf("slip-%d", g.nextSlipSeq)
		if _, collision := g.slips[slipID]; !collision {
			break
		}
	}
	slip := Slip{
		SlipID:     slipID,
		SessionID:  sessionID,
		FromKey:    fromKey,
		ToKey:      toKey,
		Generation: record.Generation,
		Issued:     tick,
		Deadline:   tick + slipLifetimeTicks,
		State:      SlipPending,
	}
	g.slips[slipID] = slip

	record.TransferCount++
	record.LastBeginTick = tick
	record.HasLastBegin = true
	record.PendingSlipID = slipID

	return slip, nil
}

// Confirm consumes a pending slip after checking the target device proof and
// switches the session host and generation in one atomic step.
func (g *SessionTransferGuard) Confirm(slipID, toProof string, tick int64) (Attachment, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	slip, exists := g.slips[slipID]
	if !exists {
		return Attachment{}, ErrSlipNotFound
	}
	switch slip.State {
	case SlipConfirmed, SlipCancelled:
		return Attachment{}, ErrSlipConsumed
	case SlipExpired:
		return Attachment{}, ErrSlipExpired
	case SlipPending:
	default:
		return Attachment{}, ErrSlipConsumed
	}

	if slip, _ = g.expirePendingLocked(slip, tick); slip.State == SlipExpired {
		return Attachment{}, ErrSlipExpired
	}
	if toProof != slip.ToKey {
		return Attachment{}, ErrDeviceMismatch
	}

	record, exists := g.sessions[slip.SessionID]
	if !exists || !record.Bound {
		return Attachment{}, ErrSessionNotFound
	}
	if record.DeviceKey != slip.FromKey || record.Generation != slip.Generation {
		return Attachment{}, ErrDeviceMismatch
	}

	slip.State = SlipConfirmed
	g.slips[slipID] = slip

	record.DeviceKey = slip.ToKey
	record.Generation = slip.Generation + 1
	record.Since = tick
	record.Bound = true
	record.PendingSlipID = ""

	return record.attachment(), nil
}

// Cancel voids a pending slip. The source host keeps the session unchanged.
func (g *SessionTransferGuard) Cancel(slipID string, tick int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	slip, exists := g.slips[slipID]
	if !exists {
		return ErrSlipNotFound
	}
	switch slip.State {
	case SlipConfirmed, SlipCancelled:
		return ErrSlipConsumed
	case SlipExpired:
		return ErrSlipExpired
	case SlipPending:
	default:
		return ErrSlipConsumed
	}

	if slip, _ = g.expirePendingLocked(slip, tick); slip.State == SlipExpired {
		return ErrSlipExpired
	}

	slip.State = SlipCancelled
	g.slips[slipID] = slip
	g.clearPendingLocked(slip)
	return nil
}

// Touch validates one request against the bound host and generation.
func (g *SessionTransferGuard) Touch(sessionID, deviceKey string, generation, tick int64) (Attachment, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.sessions[sessionID]
	if !exists || !record.Bound {
		return Attachment{}, ErrSessionNotFound
	}
	if deviceKey != record.DeviceKey || generation != record.Generation {
		return Attachment{}, ErrDeviceMismatch
	}
	return record.attachment(), nil
}

// Revoke removes the host binding of a session.
func (g *SessionTransferGuard) Revoke(sessionID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	record, exists := g.sessions[sessionID]
	if !exists {
		return ErrSessionNotFound
	}

	if record.PendingSlipID != "" {
		if slip, ok := g.slips[record.PendingSlipID]; ok && slip.State == SlipPending {
			slip.State = SlipCancelled
			g.slips[slip.SlipID] = slip
		}
		record.PendingSlipID = ""
	}
	record.Bound = false
	record.DeviceKey = ""
	record.Since = 0
	return nil
}

// AttachmentOf reports the current binding of a session.
func (g *SessionTransferGuard) AttachmentOf(sessionID string) (Attachment, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, exists := g.sessions[sessionID]
	if !exists || !record.Bound {
		return Attachment{}, false
	}
	return record.attachment(), true
}

// SlipOf reports one transfer slip by number.
func (g *SessionTransferGuard) SlipOf(slipID string) (Slip, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	slip, exists := g.slips[slipID]
	return slip, exists
}

// Expire marks every pending slip past its liveness window as expired and
// returns how many slips changed state.
func (g *SessionTransferGuard) Expire(tick int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	changed := 0
	for slipID, slip := range g.slips {
		if slip.State != SlipPending || tick <= slip.Deadline {
			continue
		}
		slip.State = SlipExpired
		g.slips[slipID] = slip
		changed++
		g.clearPendingLocked(slip)
	}
	return changed
}

// Snapshot serializes the bindings, generations, transfer budgets and slip
// states of the guard.
func (g *SessionTransferGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	sessions := make([]sessionRecord, 0, len(g.sessions))
	for _, record := range g.sessions {
		sessions = append(sessions, *record)
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].SessionID < sessions[j].SessionID
	})

	slips := make([]Slip, 0, len(g.slips))
	for _, slip := range g.slips {
		slips = append(slips, slip)
	}
	sort.Slice(slips, func(i, j int) bool {
		return slips[i].SlipID < slips[j].SlipID
	})

	snapshot := snapshotData{
		Kind:          snapshotKind,
		Version:       snapshotVersion,
		MaxTransfers:  g.maxTransfers,
		CooldownTicks: g.cooldownTicks,
		NextSlipSeq:   g.nextSlipSeq,
		Sessions:      sessions,
		Slips:         slips,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("marshal session transfer guard snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the guard state with the snapshot content.
func (g *SessionTransferGuard) Restore(data []byte) error {
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return invalidSnapshotError(err.Error())
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.ensureMapsLocked()

	g.maxTransfers = snapshot.MaxTransfers
	g.cooldownTicks = snapshot.CooldownTicks
	g.nextSlipSeq = snapshot.NextSlipSeq
	g.sessions = make(map[string]*sessionRecord, len(snapshot.Sessions))
	for i := range snapshot.Sessions {
		record := snapshot.Sessions[i]
		g.sessions[record.SessionID] = &record
	}
	g.slips = make(map[string]Slip, len(snapshot.Slips))
	for _, slip := range snapshot.Slips {
		g.slips[slip.SlipID] = slip
	}
	return nil
}

// Stats summarizes sessions and slips by state.
func (g *SessionTransferGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GuardStats{Sessions: len(g.sessions)}
	for _, record := range g.sessions {
		if record.Bound {
			stats.Attached++
		}
		stats.Transfers += record.TransferCount
	}
	for _, slip := range g.slips {
		switch slip.State {
		case SlipPending:
			stats.Pending++
		case SlipConfirmed:
			stats.Confirmed++
		case SlipCancelled:
			stats.Cancelled++
		case SlipExpired:
			stats.Expired++
		}
	}
	return stats
}
