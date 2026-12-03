package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

var (
	// ErrQuotaInvalid reports a bridge window or a per-session bridge quota
	// that is not positive, a blank credential or session identity, or an
	// attempt to rebind a credential to a different session.
	ErrQuotaInvalid = errors.New("bridge quota configuration is invalid")
	// ErrCredentialNotFound reports an unknown credential identifier.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrBridgeExhausted reports that the session behind the credential used
	// up its bridge quota for superseded generations.
	ErrBridgeExhausted = errors.New("bridge quota exhausted")
	// ErrGenerationStale reports a generation that is no longer inside its
	// bridge window or is ahead of the credential's current generation.
	ErrGenerationStale = errors.New("generation is stale")
	// ErrCredentialRevoked reports any authorization attempt on a credential
	// whose revocation was recorded.
	ErrCredentialRevoked = errors.New("credential is revoked")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid bridge quota snapshot")
	// ErrTickRegression reports a logical tick that is smaller than the
	// largest tick already observed by the guard.
	ErrTickRegression = errors.New("logical tick moved backwards")
)

// Generation numbers one rotation step of a credential. It starts at
// GenerationInitial right after registration and advances by exactly one step
// on every successful rotation.
type Generation int64

// GenerationInitial is the generation a credential holds after registration
// and before its first rotation.
const GenerationInitial Generation = 1

// BridgeQuota is the bridge budget of one authenticated session. Limit is the
// per-session ceiling fixed at construction time and Remaining counts how many
// superseded-generation requests may still bridge.
type BridgeQuota struct {
	SessionID string
	Limit     int
	Remaining int
}

// RotationWatermark records where the current generation of a credential
// starts: the credential, its session, the generation number and the logical
// tick at which that generation became current.
type RotationWatermark struct {
	CredentialID string
	SessionID    string
	Generation   Generation
	Tick         int64
}

// GuardStats summarizes one guard: registered sessions, authorization
// decisions and retired superseded-generation records.
type GuardStats struct {
	Sessions int
	Allowed  int
	Rejected int
	Expired  int
}

// BridgeQuotaGuard keeps a per-session bridge budget for superseded
// generations, rotates credentials into new generations and authorizes
// requests against generations and sessions.
//
// Every mutable field is guarded by mu. The quota decision and the quota
// write-off for a superseded generation run inside one critical section, so
// concurrent authorizations can never release more bridges than the session
// ceiling. Quota maps are keyed by session and never shared across sessions.
type BridgeQuotaGuard struct {
	mu                  sync.Mutex
	bridgeTicks         int64
	maxBridgePerSession int
	tickHigh            int64

	sessions    map[string]*BridgeQuota
	credentials map[string]*credentialState
	events      []rotationEvent

	stats GuardStats
}

// bridgeRecord is the open bridge window of one superseded generation.
type bridgeRecord struct {
	generation Generation
	openedTick int64
	windowEnd  int64
}

// rotationEvent is the audit record written by every successful Rotate.
type rotationEvent struct {
	RequestID    string     `json:"RequestID"`
	CredentialID string     `json:"CredentialID"`
	SessionID    string     `json:"SessionID"`
	From         Generation `json:"From"`
	To           Generation `json:"To"`
	Tick         int64      `json:"Tick"`
}

// credentialState is the guard-owned state of one registered credential.
type credentialState struct {
	id        string
	sessionID string
	current   Generation
	revoked   bool
	watermark RotationWatermark
	bridges   map[Generation]*bridgeRecord
	events    []rotationEvent
}

// snapshotVersion tags the serialized snapshot format.
const snapshotVersion = 1

// snapshotFile is the JSON envelope produced by Snapshot and consumed by
// Restore. Exported field names keep the payload self-describing.
type snapshotFile struct {
	Version             int                  `json:"Version"`
	BridgeTicks         int64                `json:"BridgeTicks"`
	MaxBridgePerSession int                  `json:"MaxBridgePerSession"`
	TickHigh            int64                `json:"TickHigh"`
	Stats               GuardStats           `json:"Stats"`
	Sessions            []snapshotSession    `json:"Sessions"`
	Credentials         []snapshotCredential `json:"Credentials"`
	Events              []rotationEvent      `json:"Events,omitempty"`
}

type snapshotSession struct {
	SessionID string `json:"SessionID"`
	Remaining int    `json:"Remaining"`
}

type snapshotBridge struct {
	Generation Generation `json:"Generation"`
	OpenedTick int64      `json:"OpenedTick"`
}

type snapshotCredential struct {
	CredentialID string            `json:"CredentialID"`
	SessionID    string            `json:"SessionID"`
	Current      Generation        `json:"Current"`
	Revoked      bool              `json:"Revoked"`
	Watermark    RotationWatermark `json:"Watermark"`
	Bridges      []snapshotBridge  `json:"Bridges"`
	Events       []rotationEvent   `json:"Events,omitempty"`
}

// restoredState is a fully validated snapshot ready to replace guard state.
type restoredState struct {
	bridgeTicks int64
	maxBridge   int
	tickHigh    int64
	sessions    map[string]*BridgeQuota
	credentials map[string]*credentialState
	events      []rotationEvent
	stats       GuardStats
}

// NewBridgeQuotaGuard creates a guard whose bridge window lasts bridgeTicks
// logical ticks and whose per-session bridge quota starts at and resets to
// maxBridgePerSession. Both values must be positive.
func NewBridgeQuotaGuard(bridgeTicks, maxBridgePerSession int) (*BridgeQuotaGuard, error) {
	if bridgeTicks <= 0 || maxBridgePerSession <= 0 {
		return nil, ErrQuotaInvalid
	}
	return &BridgeQuotaGuard{
		bridgeTicks:         int64(bridgeTicks),
		maxBridgePerSession: maxBridgePerSession,
		sessions:            make(map[string]*BridgeQuota),
		credentials:         make(map[string]*credentialState),
	}, nil
}

// observeTick enforces the guard-wide monotonic logical clock. The caller must
// hold g.mu. A tick equal to the high-water mark is allowed for retries; a
// smaller tick is a regression.
func (g *BridgeQuotaGuard) observeTick(tick int) error {
	observed := int64(tick)
	if observed < g.tickHigh {
		return ErrTickRegression
	}
	g.tickHigh = observed
	return nil
}

// Register binds a credential to a session and gives the credential its
// initial generation. Repeating the same pair succeeds without creating a
// second binding; binding the same credential to another session is rejected.
func (g *BridgeQuotaGuard) Register(credentialID, sessionID string, tick int) error {
	if credentialID == "" || sessionID == "" {
		return ErrQuotaInvalid
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.observeTick(tick); err != nil {
		return err
	}

	if existing, ok := g.credentials[credentialID]; ok {
		if existing.sessionID != sessionID {
			return ErrQuotaInvalid
		}
		return nil
	}

	cred := &credentialState{
		id:        credentialID,
		sessionID: sessionID,
		current:   GenerationInitial,
		watermark: RotationWatermark{
			CredentialID: credentialID,
			SessionID:    sessionID,
			Generation:   GenerationInitial,
			Tick:         int64(tick),
		},
		bridges: make(map[Generation]*bridgeRecord),
	}
	g.credentials[credentialID] = cred

	if _, ok := g.sessions[sessionID]; !ok {
		g.sessions[sessionID] = &BridgeQuota{
			SessionID: sessionID,
			Limit:     g.maxBridgePerSession,
			Remaining: g.maxBridgePerSession,
		}
		g.stats.Sessions++
	}
	return nil
}

// Rotate advances the credential by one generation, opens a bridge window for
// the generation that just became superseded, resets the session bridge quota
// and records a rotation event.
func (g *BridgeQuotaGuard) Rotate(credentialID, requestID string, tick int) (Generation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.observeTick(tick); err != nil {
		return 0, err
	}
	cred, ok := g.credentials[credentialID]
	if !ok {
		return 0, ErrCredentialNotFound
	}

	previous := cred.current
	next := previous + 1
	rotationTick := int64(tick)

	// One critical section publishes the new current generation, opens the
	// bridge window for the superseded generation and resets the session
	// budget. Validation above is the only failure path, so the transition is
	// all-or-nothing and no observer can see a new generation with a stale
	// depleted quota.
	cred.bridges[previous] = &bridgeRecord{
		generation: previous,
		openedTick: rotationTick,
		windowEnd:  rotationTick + g.bridgeTicks,
	}

	sessionQuota := g.sessions[cred.sessionID]
	sessionQuota.Remaining = sessionQuota.Limit

	cred.current = next
	cred.watermark = RotationWatermark{
		CredentialID: credentialID,
		SessionID:    cred.sessionID,
		Generation:   next,
		Tick:         rotationTick,
	}

	event := rotationEvent{
		RequestID:    requestID,
		CredentialID: credentialID,
		SessionID:    cred.sessionID,
		From:         previous,
		To:           next,
		Tick:         rotationTick,
	}
	cred.events = append(cred.events, event)
	g.events = append(g.events, event)

	return next, nil
}

// Authorize decides one request. Current-generation requests pass without
// touching the session bridge quota; a superseded generation bridges only
// inside its window, only while the session quota lasts, and consumes exactly
// one unit in the same critical section as the decision.
func (g *BridgeQuotaGuard) Authorize(credentialID string, gen Generation, requestStart, tick int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.observeTick(tick); err != nil {
		g.stats.Rejected++
		return err
	}

	cred, ok := g.credentials[credentialID]
	if !ok {
		g.stats.Rejected++
		return ErrCredentialNotFound
	}

	if cred.revoked {
		g.stats.Rejected++
		return ErrCredentialRevoked
	}

	if gen == cred.current {
		g.stats.Allowed++
		return nil
	}
	if gen > cred.current {
		g.stats.Rejected++
		return ErrGenerationStale
	}

	record, ok := cred.bridges[gen]
	if !ok {
		g.stats.Rejected++
		return ErrGenerationStale
	}

	// The request start tick places the request inside the bridge window.
	// The upper bound is inclusive: a request starting exactly at the window
	// end is served, while one starting past it is stale.
	start := int64(requestStart)
	if start < record.openedTick || start > record.windowEnd {
		g.stats.Rejected++
		return ErrGenerationStale
	}

	sessionQuota := g.sessions[cred.sessionID]

	// Decision and write-off are a single atomic critical-section operation.
	// The unit that moves Remaining from 1 to 0 is allowed; the next request
	// observes the empty budget and is rejected. No quota is touched on a
	// rejected path, so no post-hoc refill is needed.
	if sessionQuota.Remaining <= 0 {
		g.stats.Rejected++
		return ErrBridgeExhausted
	}
	sessionQuota.Remaining--
	g.stats.Allowed++
	return nil
}

// Remaining reports how many superseded-generation requests the session
// behind the credential may still bridge.
func (g *BridgeQuotaGuard) Remaining(credentialID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	cred, ok := g.credentials[credentialID]
	if !ok {
		return 0, ErrCredentialNotFound
	}
	return g.sessions[cred.sessionID].Remaining, nil
}

// Revoke marks a credential as revoked and freezes its session quota without
// clearing the remaining units.
func (g *BridgeQuotaGuard) Revoke(credentialID string, tick int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.observeTick(tick); err != nil {
		return err
	}
	cred, ok := g.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	cred.revoked = true
	return nil
}

// Expire retires superseded-generation records whose bridge window ended
// before tick and returns how many records were retired. Repeating the call
// for the same tick retires nothing.
func (g *BridgeQuotaGuard) Expire(tick int) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.observeTick(tick); err != nil {
		return 0, err
	}

	expireTick := int64(tick)
	retired := 0
	for _, cred := range g.credentials {
		for generation, record := range cred.bridges {
			if record.windowEnd < expireTick {
				delete(cred.bridges, generation)
				retired++
			}
		}
	}
	g.stats.Expired += retired
	return retired, nil
}

// Snapshot serializes sessions, remaining quotas, generations, rotation
// watermarks, revocation marks and counters.
func (g *BridgeQuotaGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := snapshotFile{
		Version:             snapshotVersion,
		BridgeTicks:         g.bridgeTicks,
		MaxBridgePerSession: g.maxBridgePerSession,
		TickHigh:            g.tickHigh,
		Stats:               g.stats,
		Sessions:            make([]snapshotSession, 0, len(g.sessions)),
		Credentials:         make([]snapshotCredential, 0, len(g.credentials)),
		Events:              g.events,
	}

	for _, quota := range g.sessions {
		snap.Sessions = append(snap.Sessions, snapshotSession{
			SessionID: quota.SessionID,
			Remaining: quota.Remaining,
		})
	}

	for _, cred := range g.credentials {
		entry := snapshotCredential{
			CredentialID: cred.id,
			SessionID:    cred.sessionID,
			Current:      cred.current,
			Revoked:      cred.revoked,
			Watermark:    cred.watermark,
			Bridges:      make([]snapshotBridge, 0, len(cred.bridges)),
			Events:       cred.events,
		}
		for _, record := range cred.bridges {
			entry.Bridges = append(entry.Bridges, snapshotBridge{
				Generation: record.generation,
				OpenedTick: record.openedTick,
			})
		}
		snap.Credentials = append(snap.Credentials, entry)
	}

	sort.Slice(snap.Sessions, func(i, j int) bool {
		return snap.Sessions[i].SessionID < snap.Sessions[j].SessionID
	})
	sort.Slice(snap.Credentials, func(i, j int) bool {
		return snap.Credentials[i].CredentialID < snap.Credentials[j].CredentialID
	})
	for i := range snap.Credentials {
		sort.Slice(snap.Credentials[i].Bridges, func(a, b int) bool {
			return snap.Credentials[i].Bridges[a].Generation < snap.Credentials[i].Bridges[b].Generation
		})
	}

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, fmt.Errorf("marshal bridge quota snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the guard state with the snapshot content. Content that
// cannot be validated is rejected without touching the current state.
func (g *BridgeQuotaGuard) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.bridgeTicks = restored.bridgeTicks
	g.maxBridgePerSession = restored.maxBridge
	g.tickHigh = restored.tickHigh
	g.sessions = restored.sessions
	g.credentials = restored.credentials
	g.events = restored.events
	g.stats = restored.stats
	return nil
}

// decodeSnapshot parses and fully validates a snapshot without touching the
// live guard. Any malformed or inconsistent payload yields ErrInvalidSnapshot.
func decodeSnapshot(data []byte) (*restoredState, error) {
	var snap snapshotFile
	if err := json.Unmarshal(data, &snap); err != nil {
		return nil, ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion {
		return nil, ErrInvalidSnapshot
	}
	if snap.BridgeTicks <= 0 || snap.MaxBridgePerSession <= 0 {
		return nil, ErrInvalidSnapshot
	}
	if snap.TickHigh < 0 {
		return nil, ErrInvalidSnapshot
	}
	if snap.Stats.Sessions < 0 || snap.Stats.Allowed < 0 ||
		snap.Stats.Rejected < 0 || snap.Stats.Expired < 0 {
		return nil, ErrInvalidSnapshot
	}

	sessions := make(map[string]*BridgeQuota, len(snap.Sessions))
	for _, entry := range snap.Sessions {
		if entry.SessionID == "" {
			return nil, ErrInvalidSnapshot
		}
		if entry.Remaining < 0 || entry.Remaining > snap.MaxBridgePerSession {
			return nil, ErrInvalidSnapshot
		}
		if _, duplicate := sessions[entry.SessionID]; duplicate {
			return nil, ErrInvalidSnapshot
		}
		sessions[entry.SessionID] = &BridgeQuota{
			SessionID: entry.SessionID,
			Limit:     snap.MaxBridgePerSession,
			Remaining: entry.Remaining,
		}
	}

	credentials := make(map[string]*credentialState, len(snap.Credentials))
	for _, entry := range snap.Credentials {
		if entry.CredentialID == "" || entry.SessionID == "" {
			return nil, ErrInvalidSnapshot
		}
		if _, ok := sessions[entry.SessionID]; !ok {
			return nil, ErrInvalidSnapshot
		}
		if entry.Current < GenerationInitial {
			return nil, ErrInvalidSnapshot
		}
		if entry.Watermark.Generation != entry.Current {
			return nil, ErrInvalidSnapshot
		}
		if entry.Watermark.CredentialID != "" && entry.Watermark.CredentialID != entry.CredentialID {
			return nil, ErrInvalidSnapshot
		}
		if entry.Watermark.SessionID != "" && entry.Watermark.SessionID != entry.SessionID {
			return nil, ErrInvalidSnapshot
		}
		if entry.Watermark.Tick < 0 {
			return nil, ErrInvalidSnapshot
		}
		if _, duplicate := credentials[entry.CredentialID]; duplicate {
			return nil, ErrInvalidSnapshot
		}

		cred := &credentialState{
			id:        entry.CredentialID,
			sessionID: entry.SessionID,
			current:   entry.Current,
			revoked:   entry.Revoked,
			watermark: entry.Watermark,
			bridges:   make(map[Generation]*bridgeRecord, len(entry.Bridges)),
			events:    entry.Events,
		}
		for _, bridge := range entry.Bridges {
			if bridge.Generation < GenerationInitial || bridge.Generation >= entry.Current {
				return nil, ErrInvalidSnapshot
			}
			if bridge.OpenedTick < 0 {
				return nil, ErrInvalidSnapshot
			}
			if _, duplicate := cred.bridges[bridge.Generation]; duplicate {
				return nil, ErrInvalidSnapshot
			}
			cred.bridges[bridge.Generation] = &bridgeRecord{
				generation: bridge.Generation,
				openedTick: bridge.OpenedTick,
				windowEnd:  bridge.OpenedTick + snap.BridgeTicks,
			}
		}
		credentials[entry.CredentialID] = cred
	}

	return &restoredState{
		bridgeTicks: snap.BridgeTicks,
		maxBridge:   snap.MaxBridgePerSession,
		tickHigh:    snap.TickHigh,
		sessions:    sessions,
		credentials: credentials,
		events:      snap.Events,
		stats:       snap.Stats,
	}, nil
}

// Stats reports registered sessions, allowed requests, rejected requests and
// retired superseded-generation records.
func (g *BridgeQuotaGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}
