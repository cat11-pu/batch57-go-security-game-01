package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

var (
	// ErrCredentialNotFound reports an unknown credential or a blank
	// credential identifier.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrRotationConflict reports a rotation request that arrives after the
	// credential already advanced its generation at the same logical tick.
	ErrRotationConflict = errors.New("rotation request conflicts with the generation in progress")
	// ErrRequestReplayed reports a rotation request number that already belongs
	// to another credential.
	ErrRequestReplayed = errors.New("rotation request number already used by another credential")
	// ErrCredentialRevoked reports any rotation or authorization attempt on a
	// credential that was revoked.
	ErrCredentialRevoked = errors.New("credential is revoked")
	// ErrGenerationStale reports a generation that is behind or ahead of the
	// credential's current generation.
	ErrGenerationStale = errors.New("generation is stale")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid barrier snapshot")
	// ErrInvalidRequestID reports a blank rotation request number.
	ErrInvalidRequestID = errors.New("rotation request id is required")
)

// Generation numbers a credential's signing identity. It starts at one on the
// first registration and advances by exactly one step per committed rotation.
type Generation int64

// RotationRequestID identifies one rotation request independently of the
// credential that submits it.
type RotationRequestID string

// RotationWatermark records the logical tick at which a credential's current
// generation was established together with the generation itself.
type RotationWatermark struct {
	CredentialID string
	Generation   Generation
	Tick         int64
}

// Rotation outcomes recorded for every request a credential receives.
const (
	AttemptCommitted = "committed"
	AttemptConflict  = "conflict"
	AttemptReplayed  = "replayed"
)

// Attempt is one rotation request observed for a credential.
type Attempt struct {
	RequestID RotationRequestID
	User      string
	Tick      int64
	Result    string
}

// BarrierStats summarizes credentials and rotation outcomes held by a barrier.
type BarrierStats struct {
	Credentials int
	Committed   int
	Conflicts   int
	Replayed    int
	Revoked     int
}

type requestRecord struct {
	credentialID string
	generation   Generation
	superseded   bool
	supersededAt int64
}

type credentialState struct {
	user             string
	generation       Generation
	watermark        RotationWatermark
	lastRotationTick int64
	hasRotation      bool
	revoked          bool
	revokedTick      int64
	attempts         []Attempt
}

// RotationIdempotencyBarrier advances a credential's generation at most once
// per rotation request number and keeps the generation advance and the request
// registration in one atomic step.
type RotationIdempotencyBarrier struct {
	mu          sync.Mutex
	bridgeTicks int
	credentials map[string]*credentialState
	requests    map[RotationRequestID]requestRecord
}

// NewRotationIdempotencyBarrier creates a barrier with a bridge window of
// bridgeTicks logical ticks during which superseded rotation records are kept
// for replay handling.
func NewRotationIdempotencyBarrier(bridgeTicks int) *RotationIdempotencyBarrier {
	if bridgeTicks < 0 {
		bridgeTicks = 0
	}
	return &RotationIdempotencyBarrier{
		bridgeTicks: bridgeTicks,
		credentials: make(map[string]*credentialState),
		requests:    make(map[RotationRequestID]requestRecord),
	}
}

// Register records a credential with its first user and an initial generation
// of one. Registering an existing credential takes the latest user without
// advancing the generation.
func (b *RotationIdempotencyBarrier) Register(credentialID, user string, tick int64) error {
	if credentialID == "" {
		return ErrCredentialNotFound
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if credential, ok := b.credentials[credentialID]; ok {
		credential.user = user
		return nil
	}

	b.credentials[credentialID] = &credentialState{
		user:       user,
		generation: 1,
		watermark: RotationWatermark{
			CredentialID: credentialID,
			Generation:   1,
			Tick:         tick,
		},
	}
	return nil
}

// Rotate submits one rotation request. The first request number to arrive
// advances the generation by one and returns the new generation; a repeated
// request number returns the generation recorded for it; a different request
// number that arrives after the credential already advanced at the same tick
// is rejected as a conflict.
func (b *RotationIdempotencyBarrier) Rotate(credentialID, requestID string, tick int64) (Generation, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	credential, ok := b.credentials[credentialID]
	if !ok {
		return 0, ErrCredentialNotFound
	}
	if credential.revoked {
		return 0, ErrCredentialRevoked
	}
	if requestID == "" {
		return 0, ErrInvalidRequestID
	}

	requestKey := RotationRequestID(requestID)
	if record, exists := b.requests[requestKey]; exists {
		credential.attempts = append(credential.attempts, Attempt{
			RequestID: requestKey,
			User:      credential.user,
			Tick:      tick,
			Result:    AttemptReplayed,
		})
		if record.credentialID != credentialID {
			return 0, ErrRequestReplayed
		}
		return record.generation, nil
	}

	if credential.hasRotation && tick <= credential.lastRotationTick {
		credential.attempts = append(credential.attempts, Attempt{
			RequestID: requestKey,
			User:      credential.user,
			Tick:      tick,
			Result:    AttemptConflict,
		})
		return 0, ErrRotationConflict
	}

	nextGeneration := credential.generation + 1
	for id, record := range b.requests {
		if record.credentialID == credentialID && record.generation < nextGeneration {
			if !record.superseded {
				record.superseded = true
				record.supersededAt = tick
				b.requests[id] = record
			}
		}
	}

	credential.generation = nextGeneration
	credential.watermark = RotationWatermark{
		CredentialID: credentialID,
		Generation:   nextGeneration,
		Tick:         tick,
	}
	credential.lastRotationTick = tick
	credential.hasRotation = true
	b.requests[requestKey] = requestRecord{
		credentialID: credentialID,
		generation:   nextGeneration,
	}
	credential.attempts = append(credential.attempts, Attempt{
		RequestID: requestKey,
		User:      credential.user,
		Tick:      tick,
		Result:    AttemptCommitted,
	})

	return nextGeneration, nil
}

// Authorize checks one request against the credential's current generation and
// rotation watermark. A request that started before the watermark was set is
// treated as stale.
func (b *RotationIdempotencyBarrier) Authorize(credentialID string, generation Generation, requestStart, tick int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	credential, ok := b.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	if credential.revoked {
		return ErrCredentialRevoked
	}
	if generation != credential.generation {
		return ErrGenerationStale
	}
	if requestStart < credential.watermark.Tick {
		return ErrGenerationStale
	}
	return nil
}

// Revoke makes a credential terminal. Repeating the revoke succeeds without
// refreshing the recorded revocation tick.
func (b *RotationIdempotencyBarrier) Revoke(credentialID string, tick int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	credential, ok := b.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	if credential.revoked {
		return nil
	}
	credential.revoked = true
	credential.revokedTick = tick
	return nil
}

// GenerationOf reports the current generation of a credential.
func (b *RotationIdempotencyBarrier) GenerationOf(credentialID string) (Generation, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	credential, ok := b.credentials[credentialID]
	if !ok {
		return 0, false
	}
	return credential.generation, true
}

// Attempts returns every rotation request of a credential in receive order.
func (b *RotationIdempotencyBarrier) Attempts(credentialID string) ([]Attempt, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	credential, ok := b.credentials[credentialID]
	if !ok {
		return nil, ErrCredentialNotFound
	}
	attempts := make([]Attempt, len(credential.attempts))
	copy(attempts, credential.attempts)
	return attempts, nil
}

// Expire retires rotation request records whose generation stopped being the
// credential's current generation more than bridgeTicks before tick. Records
// of the current generation are never retired. It returns how many request
// records were retired.
func (b *RotationIdempotencyBarrier) Expire(tick int64) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	retired := 0
	for id, record := range b.requests {
		credential, ok := b.credentials[record.credentialID]
		if !ok {
			delete(b.requests, id)
			retired++
			continue
		}
		if record.generation >= credential.generation || !record.superseded {
			continue
		}
		if tick-record.supersededAt > int64(b.bridgeTicks) {
			delete(b.requests, id)
			retired++
		}
	}
	return retired
}

type barrierSnapshot struct {
	Version     int                  `json:"version"`
	BridgeTicks int                  `json:"bridge_ticks"`
	Credentials []credentialSnapshot `json:"credentials"`
}

type credentialSnapshot struct {
	CredentialID     string            `json:"credential_id"`
	User             string            `json:"user"`
	Generation       Generation        `json:"generation"`
	Watermark        RotationWatermark `json:"watermark"`
	LastRotationTick int64             `json:"last_rotation_tick"`
	HasRotation      bool              `json:"has_rotation"`
	Revoked          bool              `json:"revoked"`
	RevokedTick      int64             `json:"revoked_tick"`
	Requests         []requestSnapshot `json:"requests"`
	Attempts         []Attempt         `json:"attempts"`
}

type requestSnapshot struct {
	RequestID    RotationRequestID `json:"request_id"`
	Generation   Generation        `json:"generation"`
	Superseded   bool              `json:"superseded"`
	SupersededAt int64             `json:"superseded_at"`
}

const barrierSnapshotVersion = 1

// Snapshot serializes credentials, generations, request number to generation
// mappings, revocation marks and rotation records.
func (b *RotationIdempotencyBarrier) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	credentialIDs := make([]string, 0, len(b.credentials))
	for credentialID := range b.credentials {
		credentialIDs = append(credentialIDs, credentialID)
	}
	sort.Strings(credentialIDs)

	snapshot := barrierSnapshot{
		Version:     barrierSnapshotVersion,
		BridgeTicks: b.bridgeTicks,
		Credentials: make([]credentialSnapshot, 0, len(credentialIDs)),
	}
	for _, credentialID := range credentialIDs {
		credential := b.credentials[credentialID]
		requests := make([]requestSnapshot, 0)
		for id, record := range b.requests {
			if record.credentialID != credentialID {
				continue
			}
			requests = append(requests, requestSnapshot{
				RequestID:    id,
				Generation:   record.generation,
				Superseded:   record.superseded,
				SupersededAt: record.supersededAt,
			})
		}
		sort.Slice(requests, func(i, j int) bool {
			return requests[i].RequestID < requests[j].RequestID
		})

		attempts := make([]Attempt, len(credential.attempts))
		copy(attempts, credential.attempts)
		snapshot.Credentials = append(snapshot.Credentials, credentialSnapshot{
			CredentialID:     credentialID,
			User:             credential.user,
			Generation:       credential.generation,
			Watermark:        credential.watermark,
			LastRotationTick: credential.lastRotationTick,
			HasRotation:      credential.hasRotation,
			Revoked:          credential.revoked,
			RevokedTick:      credential.revokedTick,
			Requests:         requests,
			Attempts:         attempts,
		})
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the barrier state with the snapshot content. Malformed
// content is rejected without touching the current state.
func (b *RotationIdempotencyBarrier) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	var snapshot barrierSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != barrierSnapshotVersion || snapshot.BridgeTicks < 0 {
		return ErrInvalidSnapshot
	}

	credentials := make(map[string]*credentialState, len(snapshot.Credentials))
	requests := make(map[RotationRequestID]requestRecord)
	for _, saved := range snapshot.Credentials {
		if saved.CredentialID == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := credentials[saved.CredentialID]; exists {
			return ErrInvalidSnapshot
		}
		if saved.Generation < 1 {
			return ErrInvalidSnapshot
		}
		if saved.Watermark.CredentialID != saved.CredentialID ||
			saved.Watermark.Generation != saved.Generation {
			return ErrInvalidSnapshot
		}
		if saved.Generation == 1 {
			if saved.HasRotation || saved.LastRotationTick != 0 {
				return ErrInvalidSnapshot
			}
		} else {
			if !saved.HasRotation || saved.LastRotationTick != saved.Watermark.Tick {
				return ErrInvalidSnapshot
			}
		}

		attempts := make([]Attempt, len(saved.Attempts))
		copy(attempts, saved.Attempts)
		for _, attempt := range attempts {
			if attempt.RequestID == "" {
				return ErrInvalidSnapshot
			}
			switch attempt.Result {
			case AttemptCommitted, AttemptConflict, AttemptReplayed:
			default:
				return ErrInvalidSnapshot
			}
		}

		credential := &credentialState{
			user:             saved.User,
			generation:       saved.Generation,
			watermark:        saved.Watermark,
			lastRotationTick: saved.LastRotationTick,
			hasRotation:      saved.HasRotation,
			revoked:          saved.Revoked,
			revokedTick:      saved.RevokedTick,
			attempts:         attempts,
		}
		credentials[saved.CredentialID] = credential

		for _, savedRequest := range saved.Requests {
			if savedRequest.RequestID == "" ||
				savedRequest.Generation < 1 ||
				savedRequest.Generation > saved.Generation {
				return ErrInvalidSnapshot
			}
			if _, exists := requests[savedRequest.RequestID]; exists {
				return ErrInvalidSnapshot
			}
			if savedRequest.Superseded != (savedRequest.Generation < saved.Generation) {
				return ErrInvalidSnapshot
			}
			requests[savedRequest.RequestID] = requestRecord{
				credentialID: saved.CredentialID,
				generation:   savedRequest.Generation,
				superseded:   savedRequest.Superseded,
				supersededAt: savedRequest.SupersededAt,
			}
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	// Revocation is terminal. An older snapshot may be restored, but it must
	// never make a credential that is revoked in the live state usable again.
	for credentialID, live := range b.credentials {
		if !live.revoked {
			continue
		}
		if restored, exists := credentials[credentialID]; exists {
			restored.revoked = true
			restored.revokedTick = live.revokedTick
			continue
		}

		restored := &credentialState{
			user:             live.user,
			generation:       live.generation,
			watermark:        live.watermark,
			lastRotationTick: live.lastRotationTick,
			hasRotation:      live.hasRotation,
			revoked:          true,
			revokedTick:      live.revokedTick,
			attempts:         make([]Attempt, len(live.attempts)),
		}
		copy(restored.attempts, live.attempts)
		credentials[credentialID] = restored
		for id, record := range b.requests {
			if record.credentialID == credentialID {
				if _, exists := requests[id]; !exists {
					requests[id] = record
				}
			}
		}
	}

	b.bridgeTicks = snapshot.BridgeTicks
	b.credentials = credentials
	b.requests = requests
	return nil
}

// Stats counts credentials and rotation outcomes by result.
func (b *RotationIdempotencyBarrier) Stats() BarrierStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := BarrierStats{Credentials: len(b.credentials)}
	for _, credential := range b.credentials {
		if credential.revoked {
			stats.Revoked++
		}
		for _, attempt := range credential.attempts {
			switch attempt.Result {
			case AttemptCommitted:
				stats.Committed++
			case AttemptConflict:
				stats.Conflicts++
			case AttemptReplayed:
				stats.Replayed++
			}
		}
	}
	return stats
}
