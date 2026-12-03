package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

var (
	// ErrCredentialNotFound reports an unknown credential identifier.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrCredentialExpired reports any judgement made at or past the absolute
	// deadline of a credential.
	ErrCredentialExpired = errors.New("credential reached its absolute deadline")
	// ErrGenerationStale reports an authorization that carries a generation
	// other than the one currently enabled for the credential.
	ErrGenerationStale = errors.New("generation is not current")
	// ErrDeadlineInvalid reports a registration whose ticks are negative, whose
	// deadline is earlier than its issuance, or a rotation submitted before the
	// credential was issued.
	ErrDeadlineInvalid = errors.New("credential deadline is invalid")
	// ErrRotationConflict reports a rotation request that loses against a
	// different request already accepted for the same credential and tick.
	ErrRotationConflict = errors.New("rotation request conflicts with another request in the same tick")
	// ErrInvalidSnapshot reports snapshot payload that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid credential deadline snapshot")
)

// Generation numbers one rotation step of a credential. It starts at
// GenerationInitial right after registration and advances by exactly one step
// on every successful rotation.
type Generation int

// GenerationInitial is the generation a credential holds after registration
// and before its first rotation.
const GenerationInitial Generation = 1

// CredentialStats summarizes what one sentry holds: credentials still inside
// their absolute deadline, credentials already at or past it, successful
// rotations, and rejected operations grouped by reason.
type CredentialStats struct {
	Active           int
	Expired          int
	Rotations        int
	RejectedExpired  int
	RejectedNotFound int
	RejectedStale    int
	RejectedConflict int
	RejectedInvalid  int
}

// CredentialDeadlineSentry keeps the absolute deadline of every registered
// credential and only lets a rotation enable a new generation while the
// credential is still before that deadline.
type CredentialDeadlineSentry struct {
	mu          sync.RWMutex
	bridgeTicks int
	nowTick     int
	credentials map[string]*credentialState

	rotations        int
	rejectedExpired  int
	rejectedNotFound int
	rejectedStale    int
	rejectedConflict int
	rejectedInvalid  int
}

type credentialState struct {
	user           string
	issuedTick     int
	deadlineTick   int
	generation     Generation
	requests       map[string]Generation
	revoked        bool
	revokedTick    int
	lastRotateTick int
	lastRequestID  string
}

const snapshotVersion = 1

type credentialSnapshot struct {
	CredentialID     string         `json:"credential_id"`
	User             string         `json:"user"`
	IssuedTick       int            `json:"issued_tick"`
	DeadlineTick     int            `json:"deadline_tick"`
	Generation       int            `json:"generation"`
	Requests         map[string]int `json:"requests"`
	Revoked          bool           `json:"revoked"`
	RevokedTick      int            `json:"revoked_tick"`
	LastRotationTick int            `json:"last_rotation_tick"`
	LastRequestID    string         `json:"last_request_id"`
}

type sentrySnapshot struct {
	Version          int                  `json:"version"`
	NowTick          int                  `json:"now_tick"`
	Credentials      []credentialSnapshot `json:"credentials"`
	Rotations        int                  `json:"rotations"`
	RejectedExpired  int                  `json:"rejected_expired"`
	RejectedNotFound int                  `json:"rejected_not_found"`
	RejectedStale    int                  `json:"rejected_stale"`
	RejectedConflict int                  `json:"rejected_conflict"`
	RejectedInvalid  int                  `json:"rejected_invalid"`
}

// NewCredentialDeadlineSentry creates a sentry whose cleanup keeps credential
// metadata for bridgeTicks after the absolute deadline.
func NewCredentialDeadlineSentry(bridgeTicks int) *CredentialDeadlineSentry {
	return &CredentialDeadlineSentry{
		bridgeTicks: bridgeTicks,
		credentials: make(map[string]*credentialState),
	}
}

// Register records a credential with its issuance tick and its absolute
// deadline tick. Both ticks must be non-negative, the deadline must not be
// earlier than the issuance, and the identifier and user must be non-empty.
func (s *CredentialDeadlineSentry) Register(credentialID, user string, issuedTick, deadlineTick int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if credentialID == "" || user == "" || issuedTick < 0 || deadlineTick < 0 || deadlineTick < issuedTick {
		s.rejectedInvalid++
		return ErrDeadlineInvalid
	}

	s.credentials[credentialID] = &credentialState{
		user:         user,
		issuedTick:   issuedTick,
		deadlineTick: deadlineTick,
		generation:   GenerationInitial,
		requests:     make(map[string]Generation),
	}
	return nil
}

// Rotate enables the next generation of a credential before its absolute
// deadline. A repeated request number returns the generation created by the
// first submission; two different request numbers in the same tick race and
// only one of them may succeed.
func (s *CredentialDeadlineSentry) Rotate(credentialID, requestID string, tick int) (Generation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observe(tick)

	credential, ok := s.credentials[credentialID]
	if !ok {
		s.rejectedNotFound++
		return 0, ErrCredentialNotFound
	}
	if credential.revoked || tick >= credential.deadlineTick {
		s.rejectedExpired++
		return 0, ErrCredentialExpired
	}
	if tick < credential.issuedTick {
		s.rejectedInvalid++
		return 0, ErrDeadlineInvalid
	}
	if generation, ok := credential.requests[requestID]; ok {
		return generation, nil
	}
	if credential.generation > GenerationInitial && tick == credential.lastRotateTick {
		s.rejectedConflict++
		return 0, ErrRotationConflict
	}

	credential.generation++
	credential.requests[requestID] = credential.generation
	credential.lastRotateTick = tick
	credential.lastRequestID = requestID
	s.rotations++
	return credential.generation, nil
}

// Authorize decides one request against the current generation and the
// absolute deadline. requestStart is the tick at which the request began.
func (s *CredentialDeadlineSentry) Authorize(credentialID string, generation int, requestStart, tick int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observe(tick)

	credential, ok := s.credentials[credentialID]
	if !ok {
		s.rejectedNotFound++
		return ErrCredentialNotFound
	}
	if credential.revoked || tick >= credential.deadlineTick {
		s.rejectedExpired++
		return ErrCredentialExpired
	}
	if generation != int(credential.generation) {
		s.rejectedStale++
		return ErrGenerationStale
	}
	return nil
}

// Revoke ends a credential at the given tick. Every generation becomes
// unusable immediately and repeated revocation stays idempotent.
func (s *CredentialDeadlineSentry) Revoke(credentialID string, tick int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observe(tick)

	credential, ok := s.credentials[credentialID]
	if !ok {
		s.rejectedNotFound++
		return ErrCredentialNotFound
	}
	if credential.revoked {
		return nil
	}
	credential.revoked = true
	credential.revokedTick = tick
	return nil
}

// Expire deletes credential metadata whose absolute deadline plus the bridge
// window lies before tick and returns how many credentials were removed.
func (s *CredentialDeadlineSentry) Expire(tick int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observe(tick)

	removed := 0
	for credentialID, credential := range s.credentials {
		if s.bridgeTicks < tick-credential.deadlineTick {
			delete(s.credentials, credentialID)
			removed++
		}
	}
	return removed
}

// DeadlineOf reports the absolute deadline tick of a credential.
func (s *CredentialDeadlineSentry) DeadlineOf(credentialID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	credential, ok := s.credentials[credentialID]
	if !ok {
		s.rejectedNotFound++
		return 0, ErrCredentialNotFound
	}
	return credential.deadlineTick, nil
}

// GenerationOf reports the generation currently enabled for a credential.
func (s *CredentialDeadlineSentry) GenerationOf(credentialID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	credential, ok := s.credentials[credentialID]
	if !ok {
		s.rejectedNotFound++
		return 0, ErrCredentialNotFound
	}
	return int(credential.generation), nil
}

// Snapshot serializes the deadlines, generations, rotation request numbers and
// revocation markers of the sentry.
func (s *CredentialDeadlineSentry) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	payload := sentrySnapshot{
		Version:          snapshotVersion,
		NowTick:          s.nowTick,
		Credentials:      make([]credentialSnapshot, 0, len(s.credentials)),
		Rotations:        s.rotations,
		RejectedExpired:  s.rejectedExpired,
		RejectedNotFound: s.rejectedNotFound,
		RejectedStale:    s.rejectedStale,
		RejectedConflict: s.rejectedConflict,
		RejectedInvalid:  s.rejectedInvalid,
	}
	for credentialID, credential := range s.credentials {
		requests := make(map[string]int, len(credential.requests))
		for requestID, generation := range credential.requests {
			requests[requestID] = int(generation)
		}
		payload.Credentials = append(payload.Credentials, credentialSnapshot{
			CredentialID:     credentialID,
			User:             credential.user,
			IssuedTick:       credential.issuedTick,
			DeadlineTick:     credential.deadlineTick,
			Generation:       int(credential.generation),
			Requests:         requests,
			Revoked:          credential.revoked,
			RevokedTick:      credential.revokedTick,
			LastRotationTick: credential.lastRotateTick,
			LastRequestID:    credential.lastRequestID,
		})
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the sentry state with the snapshot content. Rejected
// payload leaves the current state untouched.
func (s *CredentialDeadlineSentry) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return ErrInvalidSnapshot
	}

	credentials := make(map[string]*credentialState, len(payload.Credentials))
	for _, snapshot := range payload.Credentials {
		if _, exists := credentials[snapshot.CredentialID]; exists {
			return ErrInvalidSnapshot
		}
		credential, err := snapshot.credentialState()
		if err != nil {
			return ErrInvalidSnapshot
		}
		credentials[snapshot.CredentialID] = credential
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.credentials = credentials
	s.nowTick = payload.NowTick
	s.rotations = payload.Rotations
	s.rejectedExpired = payload.RejectedExpired
	s.rejectedNotFound = payload.RejectedNotFound
	s.rejectedStale = payload.RejectedStale
	s.rejectedConflict = payload.RejectedConflict
	s.rejectedInvalid = payload.RejectedInvalid
	return nil
}

// Stats summarizes active and expired credentials, successful rotations and
// rejections grouped by reason.
func (s *CredentialDeadlineSentry) Stats() CredentialStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := CredentialStats{
		Rotations:        s.rotations,
		RejectedExpired:  s.rejectedExpired,
		RejectedNotFound: s.rejectedNotFound,
		RejectedStale:    s.rejectedStale,
		RejectedConflict: s.rejectedConflict,
		RejectedInvalid:  s.rejectedInvalid,
	}
	for _, credential := range s.credentials {
		if credential.revoked || s.nowTick >= credential.deadlineTick {
			stats.Expired++
		} else {
			stats.Active++
		}
	}
	return stats
}

func (s *CredentialDeadlineSentry) observe(tick int) {
	if tick > s.nowTick {
		s.nowTick = tick
	}
}

func decodeSnapshot(data []byte) (sentrySnapshot, error) {
	var payload sentrySnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return sentrySnapshot{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return sentrySnapshot{}, ErrInvalidSnapshot
	}
	if payload.Version != snapshotVersion {
		return sentrySnapshot{}, ErrInvalidSnapshot
	}
	if payload.Rotations < 0 ||
		payload.RejectedExpired < 0 ||
		payload.RejectedNotFound < 0 ||
		payload.RejectedStale < 0 ||
		payload.RejectedConflict < 0 ||
		payload.RejectedInvalid < 0 {
		return sentrySnapshot{}, ErrInvalidSnapshot
	}

	rotationCount := 0
	for _, snapshot := range payload.Credentials {
		if len(snapshot.Requests) != snapshot.Generation-int(GenerationInitial) {
			return sentrySnapshot{}, ErrInvalidSnapshot
		}
		rotationCount += len(snapshot.Requests)
	}
	if rotationCount != payload.Rotations {
		return sentrySnapshot{}, ErrInvalidSnapshot
	}
	return payload, nil
}

func (snapshot credentialSnapshot) credentialState() (*credentialState, error) {
	if snapshot.CredentialID == "" ||
		snapshot.User == "" ||
		snapshot.IssuedTick < 0 ||
		snapshot.DeadlineTick < 0 ||
		snapshot.DeadlineTick < snapshot.IssuedTick ||
		snapshot.Generation < int(GenerationInitial) {
		return nil, ErrInvalidSnapshot
	}

	requests := make(map[string]Generation, len(snapshot.Requests))
	seenGenerations := make(map[int]bool, len(snapshot.Requests))
	for requestID, generation := range snapshot.Requests {
		if generation <= int(GenerationInitial) ||
			generation > snapshot.Generation ||
			seenGenerations[generation] {
			return nil, ErrInvalidSnapshot
		}
		seenGenerations[generation] = true
		requests[requestID] = Generation(generation)
	}

	if snapshot.Generation > int(GenerationInitial) {
		lastGeneration, ok := requests[snapshot.LastRequestID]
		if !ok ||
			int(lastGeneration) != snapshot.Generation ||
			snapshot.LastRotationTick < snapshot.IssuedTick ||
			snapshot.LastRotationTick >= snapshot.DeadlineTick {
			return nil, ErrInvalidSnapshot
		}
	} else if snapshot.LastRequestID != "" {
		return nil, ErrInvalidSnapshot
	}

	return &credentialState{
		user:           snapshot.User,
		issuedTick:     snapshot.IssuedTick,
		deadlineTick:   snapshot.DeadlineTick,
		generation:     Generation(snapshot.Generation),
		requests:       requests,
		revoked:        snapshot.Revoked,
		revokedTick:    snapshot.RevokedTick,
		lastRotateTick: snapshot.LastRotationTick,
		lastRequestID:  snapshot.LastRequestID,
	}, nil
}
