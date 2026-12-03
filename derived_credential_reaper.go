package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

const (
	slipLifetime       int64 = 5000
	credentialLifetime int64 = 100000
	snapshotVersion          = 1
)

var (
	// ErrSessionNotFound reports an unknown session.
	ErrSessionNotFound = errors.New("session not found")
	// ErrDeviceMismatch reports a device key that does not address the
	// binding named by the request.
	ErrDeviceMismatch = errors.New("device key does not match the binding")
	// ErrBindingReleased reports a binding that has already given up its
	// ownership of the session.
	ErrBindingReleased = errors.New("binding has been released")
	// ErrCredentialRevoked reports a credential that is no longer accepted.
	ErrCredentialRevoked = errors.New("credential has been revoked")
	// ErrDeriveLimit reports that a binding has used up its credential budget.
	ErrDeriveLimit = errors.New("binding derive limit reached")
	// ErrSlipExpired reports a migration slip outside its liveness window.
	ErrSlipExpired = errors.New("migration slip has expired")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid reaper snapshot")
	// ErrSlipNotFound reports an unknown migration slip number.
	ErrSlipNotFound = errors.New("migration slip not found")
)

// Binding states. A device binding is either the active owner of a session or
// released after a confirmed migration.
const (
	BindingActive   = "active"
	BindingReleased = "released"
)

// Credential states. A derived credential starts active and ends revoked; a
// revoked credential never becomes active again.
const (
	CredentialActive  = "active"
	CredentialRevoked = "revoked"
)

// Migration slip states.
const (
	SlipPending   = "pending"
	SlipConfirmed = "confirmed"
	SlipExpired   = "expired"
)

// Attachment is the binding of one session to a device at one generation.
type Attachment struct {
	SessionID  string
	User       string
	DeviceKey  string
	Generation int64
	Since      int64
	State      string
}

// Slip is a session migration request moving ownership from one device key to
// another once it is confirmed.
type Slip struct {
	SlipID    string
	SessionID string
	FromKey   string
	ToKey     string
	OpenedAt  int64
	Deadline  int64
	State     string
}

// Credential is one child credential derived from a device binding.
type Credential struct {
	CredentialID string
	SessionID    string
	DeviceKey    string
	Purpose      string
	Generation   int64
	DerivedAt    int64
	State        string
	RevokedAt    int64
}

// Stats summarizes sessions, bindings, derived credentials and migration slips
// held by one reaper.
type Stats struct {
	Sessions    int
	Bindings    int
	Active      int
	Released    int
	Derived     int
	Credentials int
	Revoked     int
	Slips       int
	Pending     int
	Confirmed   int
	Expired     int
}

// DerivedCredentialReaper registers sessions and their device bindings, issues
// derived credentials, and disposes of the credentials of a binding that is
// replaced by a confirmed migration.
type DerivedCredentialReaper struct {
	maxPerBinding int

	mu       sync.Mutex
	seq      int64
	sessions map[string]*sessionRecord
	bindings map[string]*bindingRecord
	creds    map[string]*credentialRecord
	slips    map[string]*slipRecord
}

type sessionRecord struct {
	id            string
	user          string
	pendingSlipID string
}

type bindingRecord struct {
	sessionID  string
	deviceKey  string
	generation int64
	since      int64
	state      string
	credIDs    []string
}

type credentialRecord struct {
	credential Credential
}

type slipRecord struct {
	slip   Slip
	result *Attachment
}

func bindingMapKey(sessionID, deviceKey string) string {
	return sessionID + "\x00" + deviceKey
}

// NewDerivedCredentialReaper creates a reaper whose bindings may each derive at
// most maxPerBinding child credentials.
func NewDerivedCredentialReaper(maxPerBinding int) *DerivedCredentialReaper {
	if maxPerBinding < 0 {
		maxPerBinding = 0
	}
	return &DerivedCredentialReaper{
		maxPerBinding: maxPerBinding,
		sessions:      make(map[string]*sessionRecord),
		bindings:      make(map[string]*bindingRecord),
		creds:         make(map[string]*credentialRecord),
		slips:         make(map[string]*slipRecord),
	}
}

// Open registers a session with its first device binding.
func (r *DerivedCredentialReaper) Open(sessionID, user, deviceKey string, tick int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	sess, ok := r.sessions[sessionID]
	if !ok {
		sess = &sessionRecord{id: sessionID, user: user}
		r.sessions[sessionID] = sess
	}

	key := bindingMapKey(sessionID, deviceKey)
	if _, exists := r.bindings[key]; exists {
		return nil
	}
	r.bindings[key] = &bindingRecord{
		sessionID:  sessionID,
		deviceKey:  deviceKey,
		generation: 1,
		since:      tick,
		state:      BindingActive,
	}
	return nil
}

// Begin opens a migration slip from the source device key to the target device
// key.
func (r *DerivedCredentialReaper) Begin(sessionID, fromKey, toKey string, tick int64) (Slip, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	sess, ok := r.sessions[sessionID]
	if !ok {
		return Slip{}, ErrSessionNotFound
	}

	src, ok := r.bindings[bindingMapKey(sessionID, fromKey)]
	if !ok {
		return Slip{}, ErrDeviceMismatch
	}
	if src.state != BindingActive {
		return Slip{}, ErrBindingReleased
	}
	if fromKey == toKey {
		return Slip{}, ErrDeviceMismatch
	}

	if sess.pendingSlipID != "" {
		if existing, found := r.slips[sess.pendingSlipID]; found && existing.slip.State == SlipPending {
			if tick >= existing.slip.Deadline {
				existing.slip.State = SlipExpired
				sess.pendingSlipID = ""
			} else {
				return existing.slip, nil
			}
		} else {
			sess.pendingSlipID = ""
		}
	}

	r.seq++
	slip := Slip{
		SlipID:    fmt.Sprintf("slip-%d", r.seq),
		SessionID: sessionID,
		FromKey:   fromKey,
		ToKey:     toKey,
		OpenedAt:  tick,
		Deadline:  tick + slipLifetime,
		State:     SlipPending,
	}
	r.slips[slip.SlipID] = &slipRecord{slip: slip}
	sess.pendingSlipID = slip.SlipID
	return slip, nil
}

// Confirm closes a migration slip after checking the target proof and moves the
// session onto the target binding.
func (r *DerivedCredentialReaper) Confirm(slipID, toProof string, tick int64) (Attachment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec, ok := r.slips[slipID]
	if !ok {
		return Attachment{}, ErrSlipNotFound
	}
	sess, ok := r.sessions[rec.slip.SessionID]
	if !ok {
		return Attachment{}, ErrSessionNotFound
	}

	switch rec.slip.State {
	case SlipConfirmed:
		if toProof != rec.slip.ToKey {
			return Attachment{}, ErrDeviceMismatch
		}
		if rec.result != nil {
			return *rec.result, nil
		}
		if target, found := r.bindings[bindingMapKey(rec.slip.SessionID, rec.slip.ToKey)]; found {
			return attachmentFor(sess, target), nil
		}
		return Attachment{}, ErrSlipNotFound
	case SlipExpired:
		return Attachment{}, ErrSlipExpired
	}

	if tick >= rec.slip.Deadline {
		rec.slip.State = SlipExpired
		if sess.pendingSlipID == rec.slip.SlipID {
			sess.pendingSlipID = ""
		}
		return Attachment{}, ErrSlipExpired
	}
	if toProof != rec.slip.ToKey {
		return Attachment{}, ErrDeviceMismatch
	}

	src, ok := r.bindings[bindingMapKey(rec.slip.SessionID, rec.slip.FromKey)]
	if !ok {
		return Attachment{}, ErrSlipNotFound
	}
	if src.state != BindingActive {
		return Attachment{}, ErrBindingReleased
	}

	targetKey := bindingMapKey(rec.slip.SessionID, rec.slip.ToKey)
	target, found := r.bindings[targetKey]
	if !found {
		target = &bindingRecord{
			sessionID:  rec.slip.SessionID,
			deviceKey:  rec.slip.ToKey,
			generation: 1,
			since:      tick,
			state:      BindingActive,
		}
		r.bindings[targetKey] = target
	} else if target.state != BindingActive {
		r.revokeBindingCredentials(target, tick)
		target.generation++
		target.since = tick
		target.state = BindingActive
	}

	r.revokeBindingCredentials(src, tick)
	src.state = BindingReleased

	rec.slip.State = SlipConfirmed
	if sess.pendingSlipID == rec.slip.SlipID {
		sess.pendingSlipID = ""
	}
	att := attachmentFor(sess, target)
	rec.result = &att
	return att, nil
}

// Derive issues a child credential from an active binding.
func (r *DerivedCredentialReaper) Derive(sessionID, deviceKey, purpose string, tick int64) (Credential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.sessions[sessionID]; !ok {
		return Credential{}, ErrSessionNotFound
	}
	binding, ok := r.bindings[bindingMapKey(sessionID, deviceKey)]
	if !ok {
		return Credential{}, ErrDeviceMismatch
	}
	if binding.state != BindingActive {
		return Credential{}, ErrBindingReleased
	}
	if len(binding.credIDs) >= r.maxPerBinding {
		return Credential{}, ErrDeriveLimit
	}

	r.seq++
	cred := Credential{
		CredentialID: fmt.Sprintf("cred-%d", r.seq),
		SessionID:    sessionID,
		DeviceKey:    deviceKey,
		Purpose:      purpose,
		Generation:   binding.generation,
		DerivedAt:    tick,
		State:        CredentialActive,
	}
	r.creds[cred.CredentialID] = &credentialRecord{credential: cred}
	binding.credIDs = append(binding.credIDs, cred.CredentialID)
	return cred, nil
}

// Authorize checks one credential request against its binding and device key.
func (r *DerivedCredentialReaper) Authorize(sessionID, deviceKey, credentialID string, tick int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.sessions[sessionID]; !ok {
		return ErrSessionNotFound
	}
	credRec, ok := r.creds[credentialID]
	if !ok || credRec.credential.SessionID != sessionID {
		return ErrCredentialRevoked
	}
	cred := &credRec.credential
	if cred.DeviceKey != deviceKey {
		return ErrDeviceMismatch
	}

	binding, ok := r.bindings[bindingMapKey(sessionID, deviceKey)]
	if !ok {
		return ErrDeviceMismatch
	}
	if cred.Generation != binding.generation {
		return ErrCredentialRevoked
	}

	switch cred.State {
	case CredentialActive:
		if binding.state != BindingActive {
			return ErrCredentialRevoked
		}
		return nil
	case CredentialRevoked:
		if tick < cred.RevokedAt {
			return nil
		}
		return ErrCredentialRevoked
	default:
		return ErrCredentialRevoked
	}
}

// CredentialsOf lists the credentials derived from one binding.
func (r *DerivedCredentialReaper) CredentialsOf(sessionID, deviceKey string) ([]Credential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.sessions[sessionID]; !ok {
		return nil, ErrSessionNotFound
	}
	binding, ok := r.bindings[bindingMapKey(sessionID, deviceKey)]
	if !ok {
		return nil, ErrDeviceMismatch
	}
	result := make([]Credential, 0, len(binding.credIDs))
	for _, id := range binding.credIDs {
		if rec, found := r.creds[id]; found {
			result = append(result, rec.credential)
		}
	}
	return result, nil
}

// Expire reclaims migration slips and credentials past their liveness window.
func (r *DerivedCredentialReaper) Expire(tick int64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, rec := range r.slips {
		if rec.slip.State != SlipPending || tick < rec.slip.Deadline {
			continue
		}
		rec.slip.State = SlipExpired
		if sess, ok := r.sessions[rec.slip.SessionID]; ok && sess.pendingSlipID == rec.slip.SlipID {
			sess.pendingSlipID = ""
		}
	}

	for _, rec := range r.creds {
		cred := &rec.credential
		if cred.State != CredentialActive {
			continue
		}
		expiresAt := cred.DerivedAt + credentialLifetime
		if tick < expiresAt {
			continue
		}
		cred.State = CredentialRevoked
		cred.RevokedAt = expiresAt
	}
}

// Snapshot serializes sessions, bindings, derivation relations and revocation
// state.
func (r *DerivedCredentialReaper) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snap := snapshotData{
		Version:       snapshotVersion,
		MaxPerBinding: r.maxPerBinding,
		NextID:        r.seq,
		Sessions:      make([]snapshotSession, 0, len(r.sessions)),
		Bindings:      make([]snapshotBinding, 0, len(r.bindings)),
		Credentials:   make([]Credential, 0, len(r.creds)),
		Slips:         make([]snapshotSlip, 0, len(r.slips)),
	}
	for _, sess := range r.sessions {
		snap.Sessions = append(snap.Sessions, snapshotSession{ID: sess.id, User: sess.user})
	}
	for _, binding := range r.bindings {
		ids := append([]string(nil), binding.credIDs...)
		snap.Bindings = append(snap.Bindings, snapshotBinding{
			SessionID:     binding.sessionID,
			DeviceKey:     binding.deviceKey,
			Generation:    binding.generation,
			Since:         binding.since,
			State:         binding.state,
			CredentialIDs: ids,
		})
	}
	for _, rec := range r.creds {
		snap.Credentials = append(snap.Credentials, rec.credential)
	}
	for _, rec := range r.slips {
		var result *Attachment
		if rec.result != nil {
			copy := *rec.result
			result = &copy
		}
		snap.Slips = append(snap.Slips, snapshotSlip{Slip: rec.slip, Result: result})
	}
	return json.Marshal(snap)
}

// Restore replaces the reaper state with the snapshot content.
func (r *DerivedCredentialReaper) Restore(data []byte) error {
	var snap snapshotData
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion || snap.MaxPerBinding < 0 || snap.NextID < 0 {
		return ErrInvalidSnapshot
	}

	sessions := make(map[string]*sessionRecord, len(snap.Sessions))
	bindings := make(map[string]*bindingRecord, len(snap.Bindings))
	creds := make(map[string]*credentialRecord, len(snap.Credentials))
	slips := make(map[string]*slipRecord, len(snap.Slips))

	for _, item := range snap.Sessions {
		if item.ID == "" {
			return ErrInvalidSnapshot
		}
		if _, duplicate := sessions[item.ID]; duplicate {
			return ErrInvalidSnapshot
		}
		sessions[item.ID] = &sessionRecord{id: item.ID, user: item.User}
	}

	for _, item := range snap.Bindings {
		if _, ok := sessions[item.SessionID]; !ok {
			return ErrInvalidSnapshot
		}
		if item.State != BindingActive && item.State != BindingReleased {
			return ErrInvalidSnapshot
		}
		if item.Generation < 1 {
			return ErrInvalidSnapshot
		}
		key := bindingMapKey(item.SessionID, item.DeviceKey)
		if _, duplicate := bindings[key]; duplicate {
			return ErrInvalidSnapshot
		}
		bindings[key] = &bindingRecord{
			sessionID:  item.SessionID,
			deviceKey:  item.DeviceKey,
			generation: item.Generation,
			since:      item.Since,
			state:      item.State,
			credIDs:    append([]string(nil), item.CredentialIDs...),
		}
	}

	for _, item := range snap.Credentials {
		if item.CredentialID == "" {
			return ErrInvalidSnapshot
		}
		if _, duplicate := creds[item.CredentialID]; duplicate {
			return ErrInvalidSnapshot
		}
		if _, ok := sessions[item.SessionID]; !ok {
			return ErrInvalidSnapshot
		}
		binding, ok := bindings[bindingMapKey(item.SessionID, item.DeviceKey)]
		if !ok {
			return ErrInvalidSnapshot
		}
		if item.Generation < 1 || item.Generation > binding.generation {
			return ErrInvalidSnapshot
		}
		switch item.State {
		case CredentialActive:
			if item.Generation != binding.generation || binding.state != BindingActive {
				return ErrInvalidSnapshot
			}
		case CredentialRevoked:
		default:
			return ErrInvalidSnapshot
		}
		creds[item.CredentialID] = &credentialRecord{credential: item}
	}

	for _, binding := range bindings {
		seen := make(map[string]struct{}, len(binding.credIDs))
		for _, id := range binding.credIDs {
			if _, duplicate := seen[id]; duplicate {
				return ErrInvalidSnapshot
			}
			seen[id] = struct{}{}
			rec, ok := creds[id]
			if !ok {
				return ErrInvalidSnapshot
			}
			cred := rec.credential
			if cred.SessionID != binding.sessionID || cred.DeviceKey != binding.deviceKey {
				return ErrInvalidSnapshot
			}
		}
	}
	for id, rec := range creds {
		binding := bindings[bindingMapKey(rec.credential.SessionID, rec.credential.DeviceKey)]
		found := false
		for _, listed := range binding.credIDs {
			if listed == id {
				found = true
				break
			}
		}
		if !found {
			return ErrInvalidSnapshot
		}
	}

	pendingBySession := make(map[string]string)
	for _, item := range snap.Slips {
		slip := item.Slip
		if slip.SlipID == "" || slip.SessionID == "" || slip.FromKey == "" || slip.ToKey == "" {
			return ErrInvalidSnapshot
		}
		if _, duplicate := slips[slip.SlipID]; duplicate {
			return ErrInvalidSnapshot
		}
		if _, ok := sessions[slip.SessionID]; !ok {
			return ErrInvalidSnapshot
		}
		switch slip.State {
		case SlipPending:
			if _, duplicate := pendingBySession[slip.SessionID]; duplicate {
				return ErrInvalidSnapshot
			}
			pendingBySession[slip.SessionID] = slip.SlipID
			src, ok := bindings[bindingMapKey(slip.SessionID, slip.FromKey)]
			if !ok || src.state != BindingActive {
				return ErrInvalidSnapshot
			}
		case SlipConfirmed:
			if item.Result != nil {
				result := *item.Result
				if result.SessionID != slip.SessionID || result.DeviceKey != slip.ToKey ||
					result.State != BindingActive || result.Generation < 1 {
					return ErrInvalidSnapshot
				}
			}
		case SlipExpired:
		default:
			return ErrInvalidSnapshot
		}
		var result *Attachment
		if item.Result != nil {
			copy := *item.Result
			result = &copy
		}
		slips[slip.SlipID] = &slipRecord{slip: slip, result: result}
	}
	for sessionID, slipID := range pendingBySession {
		sessions[sessionID].pendingSlipID = slipID
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.maxPerBinding = snap.MaxPerBinding
	r.seq = snap.NextID
	r.sessions = sessions
	r.bindings = bindings
	r.creds = creds
	r.slips = slips
	return nil
}

// Stats summarizes the reaper state.
func (r *DerivedCredentialReaper) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := Stats{
		Sessions:    len(r.sessions),
		Bindings:    len(r.bindings),
		Derived:     len(r.creds),
		Credentials: len(r.creds),
		Slips:       len(r.slips),
	}
	for _, binding := range r.bindings {
		switch binding.state {
		case BindingActive:
			stats.Active++
		case BindingReleased:
			stats.Released++
		}
	}
	for _, rec := range r.creds {
		if rec.credential.State == CredentialRevoked {
			stats.Revoked++
		}
	}
	for _, rec := range r.slips {
		switch rec.slip.State {
		case SlipPending:
			stats.Pending++
		case SlipConfirmed:
			stats.Confirmed++
		case SlipExpired:
			stats.Expired++
		}
	}
	return stats
}

func (r *DerivedCredentialReaper) revokeBindingCredentials(binding *bindingRecord, tick int64) {
	for _, id := range binding.credIDs {
		rec, ok := r.creds[id]
		if !ok {
			continue
		}
		cred := &rec.credential
		if cred.State == CredentialActive {
			cred.State = CredentialRevoked
			cred.RevokedAt = tick
		}
	}
}

func attachmentFor(sess *sessionRecord, binding *bindingRecord) Attachment {
	return Attachment{
		SessionID:  sess.id,
		User:       sess.user,
		DeviceKey:  binding.deviceKey,
		Generation: binding.generation,
		Since:      binding.since,
		State:      binding.state,
	}
}

type snapshotData struct {
	Version       int               `json:"version"`
	MaxPerBinding int               `json:"max_per_binding"`
	NextID        int64             `json:"next_id"`
	Sessions      []snapshotSession `json:"sessions"`
	Bindings      []snapshotBinding `json:"bindings"`
	Credentials   []Credential      `json:"credentials"`
	Slips         []snapshotSlip    `json:"slips"`
}

type snapshotSession struct {
	ID   string `json:"id"`
	User string `json:"user"`
}

type snapshotBinding struct {
	SessionID     string   `json:"session_id"`
	DeviceKey     string   `json:"device_key"`
	Generation    int64    `json:"generation"`
	Since         int64    `json:"since"`
	State         string   `json:"state"`
	CredentialIDs []string `json:"credential_ids"`
}

type snapshotSlip struct {
	Slip   Slip        `json:"slip"`
	Result *Attachment `json:"result,omitempty"`
}
