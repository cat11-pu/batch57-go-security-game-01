package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"sync/atomic"
)

var errNotImplemented = errors.New("not implemented")

var (
	// ErrSessionNotFound reports an unknown session number.
	ErrSessionNotFound = errors.New("session not found")
	// ErrSessionTerminated reports a session number that has reached its
	// terminal state and keeps a tombstone.
	ErrSessionTerminated = errors.New("session already terminated")
	// ErrDeviceRevoked reports a device key that has been revoked.
	ErrDeviceRevoked = errors.New("device key revoked")
	// ErrSlipExpired reports a migration slip past its liveness window.
	ErrSlipExpired = errors.New("migration slip expired")
	// ErrSlipConsumed reports a migration slip that already reached a final
	// state and can no longer be confirmed.
	ErrSlipConsumed = errors.New("migration slip already concluded")
	// ErrDeviceMismatch reports a device key or generation that does not match
	// the binding of the session.
	ErrDeviceMismatch = errors.New("device key or generation mismatch")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid cutover snapshot")
	// ErrInvalidSession reports a blank session number, user or device key.
	ErrInvalidSession = errors.New("invalid session identity")
	// ErrSlipNotFound reports an unknown migration slip number.
	ErrSlipNotFound = errors.New("migration slip not found")
)

// SlipLivenessTicks is the liveness window of a migration slip, measured in
// logical ticks from the tick at which the slip was created.
const SlipLivenessTicks int64 = 120

// Migration slip states. A slip starts pending and ends confirmed, cancelled,
// expired or invalidated; final states never move back to pending.
const (
	SlipPending     = "pending"
	SlipConfirmed   = "confirmed"
	SlipCancelled   = "cancelled"
	SlipExpired     = "expired"
	SlipInvalidated = "invalidated"
)

// Attachment is the binding of one authenticated session to a single device
// key at one generation. LastSeen advances when the binding is used.
type Attachment struct {
	SessionID  string
	User       string
	DeviceKey  string
	Generation int64
	Since      int64
	LastSeen   int64
}

// Slip is a session device migration slip that moves a session from its
// current device key to a target device key once confirmed.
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

// CutoverStats summarizes sessions, bindings, tombstones and migration slips
// held by one cutover.
type CutoverStats struct {
	Sessions    int
	Active      int
	Terminated  int
	Attached    int
	Pending     int
	Confirmed   int
	Cancelled   int
	Expired     int
	Invalidated int
	Slips       int
	Tombstones  int
}

type sessionRecord struct {
	id                 string
	user               string
	binding            *Attachment
	pendingSlipID      string
	terminated         bool
	terminalGeneration int64
	terminalTick       int64
	revokeIntent       atomic.Int64
}

// SessionAttachmentCutover keeps every authenticated session bound to exactly
// one device key, issues device migration slips, and enforces session
// termination and device key revocation as terminal events.
type SessionAttachmentCutover struct {
	mu             sync.RWMutex
	sessions       map[string]*sessionRecord
	slips          map[string]*Slip
	slipOrder      []string
	revokedDevices map[string]struct{}
	nextSlipSeq    int64
	deviceIntents  sync.Map
}

type snapshotSession struct {
	SessionID          string      `json:"session_id"`
	User               string      `json:"user"`
	Binding            *Attachment `json:"binding,omitempty"`
	Terminated         bool        `json:"terminated"`
	TerminalGeneration int64       `json:"terminal_generation,omitempty"`
	TerminalTick       int64       `json:"terminal_tick,omitempty"`
}

type snapshotData struct {
	Version        int               `json:"version"`
	NextSlipSeq    int64             `json:"next_slip_seq"`
	Sessions       []snapshotSession `json:"sessions"`
	Slips          []Slip            `json:"slips"`
	RevokedDevices []string          `json:"revoked_devices"`
}

const snapshotVersion = 1

// NewSessionAttachmentCutover creates an empty cutover.
func NewSessionAttachmentCutover() *SessionAttachmentCutover {
	return &SessionAttachmentCutover{
		sessions:       make(map[string]*sessionRecord),
		slips:          make(map[string]*Slip),
		revokedDevices: make(map[string]struct{}),
	}
}

func (c *SessionAttachmentCutover) initLocked() {
	if c.sessions == nil {
		c.sessions = make(map[string]*sessionRecord)
	}
	if c.slips == nil {
		c.slips = make(map[string]*Slip)
	}
	if c.revokedDevices == nil {
		c.revokedDevices = make(map[string]struct{})
	}
}

// Open registers a session with its user and initial device key. A session
// number is established at most once; a number that already has a tombstone
// cannot be opened again.
func (c *SessionAttachmentCutover) Open(sessionID, user, deviceKey string, tick int64) error {
	if sessionID == "" || user == "" || deviceKey == "" {
		return ErrInvalidSession
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	if existing, ok := c.sessions[sessionID]; ok {
		if existing.terminated {
			return ErrSessionTerminated
		}
		return nil
	}
	c.sessions[sessionID] = &sessionRecord{
		id:   sessionID,
		user: user,
		binding: &Attachment{
			SessionID:  sessionID,
			User:       user,
			DeviceKey:  deviceKey,
			Generation: 1,
			Since:      tick,
			LastSeen:   tick,
		},
	}
	return nil
}

// Begin issues a pending migration slip from the current device key of the
// session to a target device key.
func (c *SessionAttachmentCutover) Begin(sessionID, fromKey, toKey string, tick int64) (Slip, error) {
	if sessionID == "" || fromKey == "" || toKey == "" {
		return Slip{}, ErrInvalidSession
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	s, ok := c.sessions[sessionID]
	if !ok {
		return Slip{}, ErrSessionNotFound
	}
	if c.applySessionIntentLocked(s, tick) {
		return Slip{}, ErrSessionTerminated
	}
	if s.terminated {
		return Slip{}, ErrSessionTerminated
	}
	c.applyDeviceIntentsLocked([]string{fromKey, toKey}, tick)
	if s.binding == nil {
		return Slip{}, ErrDeviceMismatch
	}
	if s.binding.DeviceKey != fromKey {
		return Slip{}, ErrDeviceMismatch
	}
	if _, revoked := c.revokedDevices[fromKey]; revoked {
		return Slip{}, ErrDeviceRevoked
	}
	if _, revoked := c.revokedDevices[toKey]; revoked {
		return Slip{}, ErrDeviceRevoked
	}
	if c.hasPendingLocked(s) {
		return Slip{}, ErrSlipConsumed
	}
	c.nextSlipSeq++
	id := fmt.Sprintf("slip-%d", c.nextSlipSeq)
	for {
		if _, exists := c.slips[id]; !exists {
			break
		}
		c.nextSlipSeq++
		id = fmt.Sprintf("slip-%d", c.nextSlipSeq)
	}
	slip := &Slip{
		SlipID:     id,
		SessionID:  sessionID,
		FromKey:    fromKey,
		ToKey:      toKey,
		Generation: s.binding.Generation,
		Issued:     tick,
		Deadline:   tick + SlipLivenessTicks,
		State:      SlipPending,
	}
	c.slips[id] = slip
	c.slipOrder = append(c.slipOrder, id)
	s.pendingSlipID = id
	return *slip, nil
}

// Confirm consumes a pending slip after checking the target proof and moves
// the session to the target device key in one atomic step.
func (c *SessionAttachmentCutover) Confirm(slipID, toProof string, tick int64) (Attachment, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	slip, ok := c.slips[slipID]
	if !ok {
		return Attachment{}, ErrSlipNotFound
	}
	s, ok := c.sessions[slip.SessionID]
	if !ok {
		return Attachment{}, ErrSessionNotFound
	}
	if c.applySessionIntentLocked(s, tick) {
		return Attachment{}, ErrSessionTerminated
	}
	if s.terminated {
		return Attachment{}, ErrSessionTerminated
	}

	c.applyDeviceIntentsLocked([]string{slip.FromKey, slip.ToKey}, tick)
	_, revokedSource := c.revokedDevices[slip.FromKey]
	_, revokedTarget := c.revokedDevices[slip.ToKey]

	switch slip.State {
	case SlipConfirmed, SlipCancelled:
		return Attachment{}, ErrSlipConsumed
	case SlipExpired:
		return Attachment{}, ErrSlipExpired
	case SlipInvalidated:
		if revokedSource || revokedTarget {
			return Attachment{}, ErrDeviceRevoked
		}
		return Attachment{}, ErrSlipConsumed
	case SlipPending:
		if revokedSource || revokedTarget {
			c.setSlipStateLocked(slip, SlipInvalidated)
			return Attachment{}, ErrDeviceRevoked
		}
		if tick >= slip.Deadline {
			c.setSlipStateLocked(slip, SlipExpired)
			return Attachment{}, ErrSlipExpired
		}
		if toProof != slip.ToKey {
			return Attachment{}, ErrDeviceMismatch
		}
		if s.binding == nil {
			return Attachment{}, ErrDeviceMismatch
		}
		if _, revoked := c.revokedDevices[s.binding.DeviceKey]; revoked {
			return Attachment{}, ErrDeviceRevoked
		}
		if s.binding.DeviceKey != slip.FromKey || s.binding.Generation != slip.Generation {
			return Attachment{}, ErrDeviceMismatch
		}
		c.setSlipStateLocked(slip, SlipConfirmed)
		s.binding = &Attachment{
			SessionID:  s.id,
			User:       s.user,
			DeviceKey:  slip.ToKey,
			Generation: slip.Generation + 1,
			Since:      tick,
			LastSeen:   tick,
		}
		return *s.binding, nil
	default:
		return Attachment{}, ErrSlipConsumed
	}
}

// Cancel voids a pending or expired slip so it can be reclaimed.
func (c *SessionAttachmentCutover) Cancel(slipID string, tick int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	slip, ok := c.slips[slipID]
	if !ok {
		return ErrSlipNotFound
	}
	s := c.sessions[slip.SessionID]
	if s == nil {
		return ErrSessionNotFound
	}
	switch slip.State {
	case SlipPending:
		if c.applySessionIntentLocked(s, tick) {
			return ErrSlipConsumed
		}
		c.setSlipStateLocked(slip, SlipCancelled)
		return nil
	case SlipExpired:
		c.setSlipStateLocked(slip, SlipCancelled)
		return nil
	default:
		return ErrSlipConsumed
	}
}

// RevokeSession terminates a session, writes its terminal generation and keeps
// a tombstone; every pending slip of the session is invalidated in the same
// step.
func (c *SessionAttachmentCutover) RevokeSession(sessionID string, tick int64) error {
	if sessionID == "" {
		return ErrInvalidSession
	}
	c.mu.RLock()
	s := c.sessions[sessionID]
	c.mu.RUnlock()
	if s == nil {
		return ErrSessionNotFound
	}
	raiseIntent(&s.revokeIntent, tick)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	s = c.sessions[sessionID]
	if s == nil {
		return ErrSessionNotFound
	}
	if s.terminated {
		return nil
	}
	raiseIntent(&s.revokeIntent, tick)
	c.terminateSessionLocked(s, tick)
	return nil
}

// RevokeDevice revokes a device key; migration slips that use the key as their
// source or target are rejected and bindings on the key become unusable.
func (c *SessionAttachmentCutover) RevokeDevice(deviceKey string, tick int64) error {
	if deviceKey == "" {
		return ErrInvalidSession
	}
	c.markDeviceIntent(deviceKey, tick)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	c.revokeDeviceLocked(deviceKey)
	return nil
}

// Touch validates one request against the session, its bound device key and
// generation, and advances the session activity time.
func (c *SessionAttachmentCutover) Touch(sessionID, deviceKey string, generation int64, tick int64) error {
	if sessionID == "" {
		return ErrInvalidSession
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	s, ok := c.sessions[sessionID]
	if !ok {
		return ErrSessionNotFound
	}
	if c.applySessionIntentLocked(s, tick) {
		return ErrSessionTerminated
	}
	if s.terminated {
		return ErrSessionTerminated
	}
	if s.binding == nil {
		return ErrDeviceMismatch
	}
	if _, revoked := c.revokedDevices[s.binding.DeviceKey]; revoked {
		return ErrDeviceRevoked
	}
	if s.binding.DeviceKey != deviceKey || s.binding.Generation != generation {
		return ErrDeviceMismatch
	}
	if tick > s.binding.LastSeen {
		s.binding.LastSeen = tick
	}
	return nil
}

// AttachmentOf reports the current binding of a session.
func (c *SessionAttachmentCutover) AttachmentOf(sessionID string) (Attachment, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s, ok := c.sessions[sessionID]
	if !ok {
		return Attachment{}, ErrSessionNotFound
	}
	if s.terminated {
		return Attachment{}, ErrSessionTerminated
	}
	if s.binding == nil {
		return Attachment{}, ErrDeviceMismatch
	}
	if _, revoked := c.revokedDevices[s.binding.DeviceKey]; revoked {
		return Attachment{}, ErrDeviceRevoked
	}
	return *s.binding, nil
}

// SlipOf reports one migration slip by number.
func (c *SessionAttachmentCutover) SlipOf(slipID string) (Slip, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	slip, ok := c.slips[slipID]
	if !ok {
		return Slip{}, ErrSlipNotFound
	}
	return *slip, nil
}

// Expire marks every pending slip past its liveness window as expired and
// returns the slip numbers that changed state.
func (c *SessionAttachmentCutover) Expire(tick int64) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.initLocked()
	expired := make([]string, 0)
	for _, id := range c.slipOrder {
		slip := c.slips[id]
		if slip == nil || slip.State != SlipPending {
			continue
		}
		if tick >= slip.Deadline {
			c.setSlipStateLocked(slip, SlipExpired)
			expired = append(expired, id)
		}
	}
	return expired
}

// Stats summarizes sessions, bindings, tombstones and slips by state.
func (c *SessionAttachmentCutover) Stats() CutoverStats {
	c.mu.RLock()
	defer c.mu.RUnlock()
	stats := CutoverStats{}
	stats.Sessions = len(c.sessions)
	for _, s := range c.sessions {
		if s.terminated {
			stats.Terminated++
			stats.Tombstones++
			continue
		}
		stats.Active++
		if s.binding != nil {
			if _, revoked := c.revokedDevices[s.binding.DeviceKey]; !revoked {
				stats.Attached++
			}
		}
	}
	stats.Slips = len(c.slips)
	for _, slip := range c.slips {
		switch slip.State {
		case SlipPending:
			stats.Pending++
		case SlipConfirmed:
			stats.Confirmed++
		case SlipCancelled:
			stats.Cancelled++
		case SlipExpired:
			stats.Expired++
		case SlipInvalidated:
			stats.Invalidated++
		}
	}
	return stats
}

// Snapshot serializes sessions, bindings, slips, terminal generations, revoked
// device keys and tombstones.
func (c *SessionAttachmentCutover) Snapshot() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	sessionIDs := make([]string, 0, len(c.sessions))
	for id := range c.sessions {
		sessionIDs = append(sessionIDs, id)
	}
	sort.Strings(sessionIDs)
	data := snapshotData{
		Version:     snapshotVersion,
		NextSlipSeq: c.nextSlipSeq,
	}
	data.Sessions = make([]snapshotSession, 0, len(sessionIDs))
	for _, id := range sessionIDs {
		s := c.sessions[id]
		entry := snapshotSession{
			SessionID:          s.id,
			User:               s.user,
			Terminated:         s.terminated,
			TerminalGeneration: s.terminalGeneration,
			TerminalTick:       s.terminalTick,
		}
		if s.binding != nil {
			binding := *s.binding
			entry.Binding = &binding
		}
		data.Sessions = append(data.Sessions, entry)
	}
	data.Slips = make([]Slip, 0, len(c.slipOrder))
	for _, id := range c.slipOrder {
		if slip := c.slips[id]; slip != nil {
			data.Slips = append(data.Slips, *slip)
		}
	}
	data.RevokedDevices = make([]string, 0, len(c.revokedDevices))
	for key := range c.revokedDevices {
		data.RevokedDevices = append(data.RevokedDevices, key)
	}
	sort.Strings(data.RevokedDevices)
	return json.Marshal(data)
}

// Restore replaces the cutover state with the snapshot content. Invalid data
// leaves the current state untouched.
func (c *SessionAttachmentCutover) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}
	var snap snapshotData
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ErrInvalidSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if snap.NextSlipSeq < 0 {
		return ErrInvalidSnapshot
	}

	sessions := make(map[string]*sessionRecord, len(snap.Sessions))
	for _, entry := range snap.Sessions {
		if entry.SessionID == "" || entry.User == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := sessions[entry.SessionID]; exists {
			return ErrInvalidSnapshot
		}
		rec := &sessionRecord{
			id:   entry.SessionID,
			user: entry.User,
		}
		if entry.Terminated {
			if entry.Binding != nil || entry.TerminalGeneration <= 0 {
				return ErrInvalidSnapshot
			}
			rec.terminated = true
			rec.terminalGeneration = entry.TerminalGeneration
			rec.terminalTick = entry.TerminalTick
		} else {
			if entry.Binding == nil {
				return ErrInvalidSnapshot
			}
			binding := *entry.Binding
			if binding.SessionID != entry.SessionID || binding.User != entry.User ||
				binding.DeviceKey == "" || binding.Generation <= 0 {
				return ErrInvalidSnapshot
			}
			rec.binding = &binding
		}
		sessions[entry.SessionID] = rec
	}

	revoked := make(map[string]struct{}, len(snap.RevokedDevices))
	for _, key := range snap.RevokedDevices {
		if key == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := revoked[key]; exists {
			return ErrInvalidSnapshot
		}
		revoked[key] = struct{}{}
	}

	slips := make(map[string]*Slip, len(snap.Slips))
	order := make([]string, 0, len(snap.Slips))
	for _, value := range snap.Slips {
		slip := value
		if slip.SlipID == "" || slip.SessionID == "" || slip.FromKey == "" || slip.ToKey == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := slips[slip.SlipID]; exists {
			return ErrInvalidSnapshot
		}
		if _, ok := sessions[slip.SessionID]; !ok {
			return ErrInvalidSnapshot
		}
		if slip.Generation <= 0 || slip.Issued > slip.Deadline ||
			slip.Deadline-slip.Issued != SlipLivenessTicks {
			return ErrInvalidSnapshot
		}
		switch slip.State {
		case SlipPending, SlipConfirmed, SlipCancelled, SlipExpired, SlipInvalidated:
		default:
			return ErrInvalidSnapshot
		}
		slips[slip.SlipID] = &slip
		order = append(order, slip.SlipID)
	}

	for _, slip := range slips {
		s := sessions[slip.SessionID]
		_, sourceRevoked := revoked[slip.FromKey]
		_, targetRevoked := revoked[slip.ToKey]
		switch slip.State {
		case SlipPending:
			if s.terminated || s.binding == nil || sourceRevoked || targetRevoked ||
				s.binding.DeviceKey != slip.FromKey ||
				s.binding.Generation != slip.Generation ||
				s.pendingSlipID != "" {
				return ErrInvalidSnapshot
			}
			s.pendingSlipID = slip.SlipID
		case SlipInvalidated:
			if !s.terminated && !sourceRevoked && !targetRevoked {
				return ErrInvalidSnapshot
			}
		}
	}

	nextSeq := snap.NextSlipSeq
	for id := range slips {
		if suffix := parseSlipSequence(id); suffix > nextSeq {
			nextSeq = suffix
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions = sessions
	c.slips = slips
	c.slipOrder = order
	c.revokedDevices = revoked
	c.nextSlipSeq = nextSeq
	c.deviceIntents.Clear()
	return nil
}

func (c *SessionAttachmentCutover) hasPendingLocked(s *sessionRecord) bool {
	if s.pendingSlipID == "" {
		return false
	}
	slip := c.slips[s.pendingSlipID]
	if slip == nil || slip.State != SlipPending {
		s.pendingSlipID = ""
		return false
	}
	return true
}

func (c *SessionAttachmentCutover) setSlipStateLocked(slip *Slip, state string) {
	slip.State = state
	if state == SlipPending {
		return
	}
	if s := c.sessions[slip.SessionID]; s != nil && s.pendingSlipID == slip.SlipID {
		s.pendingSlipID = ""
	}
}

func (c *SessionAttachmentCutover) terminateSessionLocked(s *sessionRecord, tick int64) {
	if s.terminated {
		return
	}
	generation := int64(1)
	if s.binding != nil {
		generation = s.binding.Generation + 1
	}
	s.terminated = true
	s.terminalGeneration = generation
	s.terminalTick = tick
	s.binding = nil
	s.pendingSlipID = ""
	for _, id := range c.slipOrder {
		slip := c.slips[id]
		if slip != nil && slip.SessionID == s.id && slip.State == SlipPending {
			slip.State = SlipInvalidated
		}
	}
}

func (c *SessionAttachmentCutover) applySessionIntentLocked(s *sessionRecord, tick int64) bool {
	intent := s.revokeIntent.Load()
	if intent > 0 && intent <= tick {
		c.terminateSessionLocked(s, intent)
		return true
	}
	return false
}

func (c *SessionAttachmentCutover) revokeDeviceLocked(deviceKey string) {
	if _, exists := c.revokedDevices[deviceKey]; exists {
		return
	}
	c.revokedDevices[deviceKey] = struct{}{}
	for _, id := range c.slipOrder {
		slip := c.slips[id]
		if slip == nil || slip.State != SlipPending {
			continue
		}
		if slip.FromKey == deviceKey || slip.ToKey == deviceKey {
			c.setSlipStateLocked(slip, SlipInvalidated)
		}
	}
}

func (c *SessionAttachmentCutover) markDeviceIntent(deviceKey string, tick int64) {
	value, _ := c.deviceIntents.LoadOrStore(deviceKey, new(atomic.Int64))
	raiseIntent(value.(*atomic.Int64), tick)
}

func (c *SessionAttachmentCutover) applyDeviceIntentsLocked(deviceKeys []string, tick int64) {
	for _, deviceKey := range deviceKeys {
		value, ok := c.deviceIntents.Load(deviceKey)
		if !ok {
			continue
		}
		intent := value.(*atomic.Int64).Load()
		if intent > 0 && intent <= tick {
			c.revokeDeviceLocked(deviceKey)
		}
	}
}

func raiseIntent(target *atomic.Int64, tick int64) {
	for {
		current := target.Load()
		if current >= tick {
			return
		}
		if target.CompareAndSwap(current, tick) {
			return
		}
	}
}

func parseSlipSequence(id string) int64 {
	var seq int64
	if _, err := fmt.Sscanf(id, "slip-%d", &seq); err != nil || seq < 0 {
		return 0
	}
	return seq
}
