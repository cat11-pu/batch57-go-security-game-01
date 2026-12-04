package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var (
	// ErrRotationConflict reports a duplicate registration of one credential or
	// a rotation request that carries no request number.
	ErrRotationConflict = errors.New("rotation request conflicts with the credential state")
	// ErrCredentialNotFound reports a credential number that was never
	// registered.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrGenerationStale reports a request that does not carry the generation
	// currently active for its credential.
	ErrGenerationStale = errors.New("request generation is stale")
	// ErrBridgeExhausted reports that a credential has consumed its whole
	// bridge budget.
	ErrBridgeExhausted = errors.New("bridge budget is exhausted")
	// ErrBridgeClosed reports an old-generation request that arrives after the
	// bridge window of its session has closed.
	ErrBridgeClosed = errors.New("bridge window is closed")
	// ErrCredentialExpired reports a credential at or past its absolute expiry.
	ErrCredentialExpired = errors.New("credential has expired")
	// ErrCredentialRevoked reports a credential that was revoked.
	ErrCredentialRevoked = errors.New("credential has been revoked")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid rotation snapshot")
	// ErrInvalidCredential reports a blank credential number or user.
	ErrInvalidCredential = errors.New("invalid credential identity")
)

// Credential states kept by the gate. A credential starts active and ends
// either expired or revoked.
const (
	CredentialActive  = "active"
	CredentialExpired = "expired"
	CredentialRevoked = "revoked"
)

// CredentialLifetimeTicks is the distance between the registration tick of a
// credential and its absolute expiry tick.
const CredentialLifetimeTicks int64 = 1000

// Generation is the version number of one credential. Registration starts at
// generation one; every accepted rotation advances it by one.
type Generation int64

// RotationStats summarizes the credentials held by a gate, the accepted
// requests per generation and the total number of bridges.
type RotationStats struct {
	Credentials int
	Active      int
	Expired     int
	Revoked     int
	Bridges     int
	Requests    map[Generation]int
}

// RotationWatermarkGate advances credentials generation by generation and
// keeps a per-credential bridge window for requests that were already in
// flight when a rotation was committed.
type RotationWatermarkGate struct {
	mu          sync.Mutex
	bridgeTicks int64
	maxBridge   int
	credentials map[string]*credentialEntry
}

// bridgeSession is the grace window opened for the generation a rotation
// retires. Every rotation gets its own session so bridge deadlines and
// counters stay isolated across generations and credentials.
type bridgeSession struct {
	RetiredGeneration Generation `json:"retired_generation"`
	RotationTick      int64      `json:"rotation_tick"`
	Deadline          int64      `json:"deadline"`
	RequestID         string     `json:"request_id"`
	Used              int        `json:"used"`
}

// credentialEntry is the full watermark state of one credential.
type credentialEntry struct {
	user              string
	registeredAt      int64
	expiryTick        int64
	state             string
	generation        Generation
	lastRotationTick  int64
	hasRotation       bool
	requests          map[Generation]int
	requestGeneration map[string]Generation
	sessions          map[Generation]*bridgeSession
}

func (c *credentialEntry) countRequest(generation Generation) {
	if c.requests == nil {
		c.requests = map[Generation]int{}
	}
	c.requests[generation]++
}

// NewRotationWatermarkGate creates a gate with a bridge window length in ticks
// and a bridge budget for every credential session.
func NewRotationWatermarkGate(bridgeTicks int64, maxBridge int) *RotationWatermarkGate {
	return &RotationWatermarkGate{
		bridgeTicks: bridgeTicks,
		maxBridge:   maxBridge,
		credentials: map[string]*credentialEntry{},
	}
}

// Register adds a credential at generation one. Re-registering an existing
// credential reports ErrRotationConflict without touching its generation.
func (g *RotationWatermarkGate) Register(credentialID, user string, tick int64) (Generation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if credentialID == "" || user == "" {
		return 0, ErrInvalidCredential
	}
	if _, exists := g.credentials[credentialID]; exists {
		return 0, ErrRotationConflict
	}
	g.credentials[credentialID] = &credentialEntry{
		user:              user,
		registeredAt:      tick,
		expiryTick:        tick + CredentialLifetimeTicks,
		state:             CredentialActive,
		generation:        Generation(1),
		requests:          map[Generation]int{},
		requestGeneration: map[string]Generation{},
		sessions:          map[Generation]*bridgeSession{},
	}
	return Generation(1), nil
}

// Rotate commits one rotation request of a credential and reports the
// generation active afterwards. Replaying a request number reports the same
// generation again instead of advancing twice.
func (g *RotationWatermarkGate) Rotate(credentialID, requestID string, tick int64) (Generation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.credentials[credentialID]
	if !ok {
		return 0, ErrCredentialNotFound
	}
	if requestID == "" {
		return 0, ErrRotationConflict
	}
	switch entry.state {
	case CredentialRevoked:
		return 0, ErrCredentialRevoked
	case CredentialExpired:
		return 0, ErrCredentialExpired
	}
	// Expiry wins over a rotation landing on the same tick.
	if tick >= entry.expiryTick {
		entry.state = CredentialExpired
		return 0, ErrCredentialExpired
	}
	// Replaying a known request number is idempotent and never advances the
	// generation again.
	if committed, seen := entry.requestGeneration[requestID]; seen {
		return committed, nil
	}
	// Concurrent (or late) submissions at or before the committed watermark
	// collapse onto the generation already in force.
	if entry.hasRotation && tick <= entry.lastRotationTick {
		entry.requestGeneration[requestID] = entry.generation
		return entry.generation, nil
	}

	retired := entry.generation
	next := retired + 1
	entry.sessions[retired] = &bridgeSession{
		RetiredGeneration: retired,
		RotationTick:      tick,
		Deadline:          tick + g.bridgeTicks,
		RequestID:         requestID,
	}
	entry.requestGeneration[requestID] = next
	entry.generation = next
	entry.lastRotationTick = tick
	entry.hasRotation = true
	return next, nil
}

// Authorize validates one request against a credential generation. A request
// that started before the rotation may use the retired generation while its
// session still has bridge budget; requests started afterwards must carry the
// active generation.
func (g *RotationWatermarkGate) Authorize(credentialID string, generation Generation, requestStart, tick int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	if entry.state == CredentialRevoked {
		return ErrCredentialRevoked
	}
	if entry.state == CredentialExpired || tick >= entry.expiryTick {
		entry.state = CredentialExpired
		return ErrCredentialExpired
	}

	if generation == entry.generation {
		entry.countRequest(generation)
		return nil
	}

	session, bridged := entry.sessions[generation]
	if !bridged {
		return ErrGenerationStale
	}

	// Requests that were not already in flight when the generation retired
	// never consume bridge budget: stale inside the window, closed once the
	// deadline tick has been reached.
	if requestStart >= session.RotationTick {
		if tick < session.Deadline {
			return ErrGenerationStale
		}
		return ErrBridgeClosed
	}

	// Pre-rotation requests stay bridgeable even when they arrive after the
	// deadline, until the per-session budget is exhausted.
	if session.Used >= g.maxBridge {
		return ErrBridgeExhausted
	}
	session.Used++
	entry.countRequest(generation)
	return nil
}

// BridgeUsed reports how many bridges one credential has already consumed.
func (g *RotationWatermarkGate) BridgeUsed(credentialID string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.credentials[credentialID]
	if !ok {
		return 0, ErrCredentialNotFound
	}
	used := 0
	for _, session := range entry.sessions {
		used += session.Used
	}
	return used, nil
}

// Revoke stops a credential from accepting any further request while keeping
// the rotation records it already committed.
func (g *RotationWatermarkGate) Revoke(credentialID string, tick int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	if entry.state == CredentialActive {
		entry.state = CredentialRevoked
	}
	return nil
}

// Expire moves every active credential at or past its absolute expiry into the
// expired state and reports how many credentials changed state.
func (g *RotationWatermarkGate) Expire(tick int64) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	expired := 0
	for _, entry := range g.credentials {
		if entry.state == CredentialActive && tick >= entry.expiryTick {
			entry.state = CredentialExpired
			expired++
		}
	}
	return expired
}

// GenerationOf reports the generation currently active for a credential.
func (g *RotationWatermarkGate) GenerationOf(credentialID string) (Generation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.credentials[credentialID]
	if !ok {
		return 0, ErrCredentialNotFound
	}
	return entry.generation, nil
}

const snapshotVersion = 1

type credentialSnapshot struct {
	User               string                        `json:"user"`
	RegisteredAt       int64                         `json:"registered_at"`
	ExpiryTick         int64                         `json:"expiry_tick"`
	State              string                        `json:"state"`
	Generation         Generation                    `json:"generation"`
	LastRotationTick   int64                         `json:"last_rotation_tick"`
	HasRotation        bool                          `json:"has_rotation"`
	Requests           map[Generation]int            `json:"requests"`
	RequestGenerations map[string]Generation         `json:"request_generations"`
	Sessions           map[Generation]*bridgeSession `json:"sessions"`
}

type gateSnapshot struct {
	Version     int                           `json:"version"`
	BridgeTicks int64                         `json:"bridge_ticks"`
	MaxBridge   int                           `json:"max_bridge"`
	Credentials map[string]credentialSnapshot `json:"credentials"`
}

// Snapshot serializes the generation, rotation tick, bridge deadline and
// bridge counters of every credential.
func (g *RotationWatermarkGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := gateSnapshot{
		Version:     snapshotVersion,
		BridgeTicks: g.bridgeTicks,
		MaxBridge:   g.maxBridge,
		Credentials: map[string]credentialSnapshot{},
	}
	for id, entry := range g.credentials {
		requests := make(map[Generation]int, len(entry.requests))
		for generation, count := range entry.requests {
			requests[generation] = count
		}
		requestGenerations := make(map[string]Generation, len(entry.requestGeneration))
		for requestID, generation := range entry.requestGeneration {
			requestGenerations[requestID] = generation
		}
		sessions := make(map[Generation]*bridgeSession, len(entry.sessions))
		for generation, session := range entry.sessions {
			copy := *session
			sessions[generation] = &copy
		}
		snapshot.Credentials[id] = credentialSnapshot{
			User:               entry.user,
			RegisteredAt:       entry.registeredAt,
			ExpiryTick:         entry.expiryTick,
			State:              entry.state,
			Generation:         entry.generation,
			LastRotationTick:   entry.lastRotationTick,
			HasRotation:        entry.hasRotation,
			Requests:           requests,
			RequestGenerations: requestGenerations,
			Sessions:           sessions,
		}
	}
	return json.Marshal(snapshot)
}

// Restore replaces the gate state with snapshot content. Malformed data
// reports ErrInvalidSnapshot and leaves the current state untouched.
func (g *RotationWatermarkGate) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}
	var snapshot gateSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.Credentials == nil {
		return ErrInvalidSnapshot
	}

	restored := make(map[string]*credentialEntry, len(snapshot.Credentials))
	for id, snap := range snapshot.Credentials {
		if id == "" {
			return ErrInvalidSnapshot
		}
		switch snap.State {
		case CredentialActive, CredentialExpired, CredentialRevoked:
		default:
			return ErrInvalidSnapshot
		}
		if snap.Generation < 1 || snap.ExpiryTick < snap.RegisteredAt {
			return ErrInvalidSnapshot
		}
		if snap.Requests == nil || snap.RequestGenerations == nil || snap.Sessions == nil {
			return ErrInvalidSnapshot
		}
		entry := &credentialEntry{
			user:              snap.User,
			registeredAt:      snap.RegisteredAt,
			expiryTick:        snap.ExpiryTick,
			state:             snap.State,
			generation:        snap.Generation,
			lastRotationTick:  snap.LastRotationTick,
			hasRotation:       snap.HasRotation,
			requests:          map[Generation]int{},
			requestGeneration: map[string]Generation{},
			sessions:          map[Generation]*bridgeSession{},
		}
		for generation, count := range snap.Requests {
			if count < 0 {
				return ErrInvalidSnapshot
			}
			entry.requests[generation] = count
		}
		for requestID, generation := range snap.RequestGenerations {
			if requestID == "" || generation < 1 {
				return ErrInvalidSnapshot
			}
			entry.requestGeneration[requestID] = generation
		}
		for retired, session := range snap.Sessions {
			if session == nil || retired != session.RetiredGeneration ||
				retired >= snap.Generation || session.Deadline < session.RotationTick ||
				session.Used < 0 || session.Used > snapshot.MaxBridge {
				return ErrInvalidSnapshot
			}
			copy := *session
			entry.sessions[retired] = &copy
		}
		restored[id] = entry
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.bridgeTicks = snapshot.BridgeTicks
	g.maxBridge = snapshot.MaxBridge
	g.credentials = restored
	return nil
}

// Stats summarizes credentials, accepted requests per generation and bridges.
func (g *RotationWatermarkGate) Stats() RotationStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := RotationStats{Requests: map[Generation]int{}}
	for _, entry := range g.credentials {
		stats.Credentials++
		switch entry.state {
		case CredentialActive:
			stats.Active++
		case CredentialExpired:
			stats.Expired++
		case CredentialRevoked:
			stats.Revoked++
		}
		for generation, count := range entry.requests {
			stats.Requests[generation] += count
		}
		for _, session := range entry.sessions {
			stats.Bridges += session.Used
		}
	}
	return stats
}
