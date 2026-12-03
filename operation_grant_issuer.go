package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
)

var (
	// ErrChallengeNotFound reports an unknown challenge number, a challenge
	// that has already been approved, or an unknown grant number.
	ErrChallengeNotFound = errors.New("challenge or grant not found")
	// ErrProofRejected reports a proof that does not match the digest recorded
	// when the challenge was opened.
	ErrProofRejected = errors.New("proof rejected")
	// ErrGrantConsumed reports a grant that has already driven one operation.
	ErrGrantConsumed = errors.New("grant already consumed")
	// ErrGrantExpired reports a grant that is past its validity window.
	ErrGrantExpired = errors.New("grant expired")
	// ErrOperationMismatch reports a settlement for an operation that is not
	// the operation bound to the grant.
	ErrOperationMismatch = errors.New("operation does not match the grant binding")
	// ErrConsumerMismatch reports a settlement from a consumer other than the
	// consumer registered on the grant.
	ErrConsumerMismatch = errors.New("consumer does not match the registered consumer")
	// ErrGrantPending reports a grant whose settlement mark has not been
	// written yet.
	ErrGrantPending = errors.New("grant is not consumed")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid issuer snapshot")
)

// Challenge states. A challenge starts pending and ends approved; a rejected
// proof leaves it pending so another proof can be submitted.
const (
	ChallengePending  = "pending"
	ChallengeApproved = "approved"
)

// Grant states. A grant starts issued, passes through consuming inside the
// atomic settlement step and ends consumed, expired or cancelled; final states
// never move back to issued.
const (
	GrantIssued    = "issued"
	GrantConsuming = "consuming"
	GrantConsumed  = "consumed"
	GrantExpired   = "expired"
	GrantCancelled = "cancelled"
)

// Challenge is one step-up proof request opened for a single high-risk
// operation. The digest is the only proof accepted when the challenge is
// approved.
type Challenge struct {
	ChallengeID string
	SessionID   string
	User        string
	Operation   string
	Digest      string
	OpenedTick  int64
	State       string
}

// Grant is a single-use operation grant issued after a challenge passed. It is
// bound to one session, one user and one operation; Consumer and ConsumedTick
// stay empty until the settlement step writes them.
type Grant struct {
	GrantID      string
	ChallengeID  string
	SessionID    string
	User         string
	Operation    string
	Consumer     string
	IssuedTick   int64
	ExpiresTick  int64
	ConsumedTick int64
	State        string
}

// ConsumeMark is the settlement mark written when a grant is consumed. It
// records which consumer settled the grant and at which logical tick.
type ConsumeMark struct {
	GrantID  string
	Consumer string
	Tick     int64
}

// IssuerStats summarizes the challenges and grants held by one issuer, counted
// by their current state.
type IssuerStats struct {
	Challenges int
	Pending    int
	Approved   int
	Grants     int
	Issued     int
	Consuming  int
	Consumed   int
	Expired    int
	Cancelled  int
}

// OperationGrantIssuer issues single-use operation grants after a step-up
// challenge passes and settles at most one operation per grant.
type OperationGrantIssuer struct {
	// mu guards every challenge, grant and settlement mark. A grant never
	// leaves the critical section in the GrantConsuming state, so the
	// write-off and the consumer registration are one atomic step as far as
	// any caller can observe.
	mu sync.RWMutex

	grantTicks int64
	seq        atomic.Uint64

	challenges map[string]Challenge
	grants     map[string]Grant
	marks      map[string]ConsumeMark
}

// NewOperationGrantIssuer creates an issuer whose grants stay valid for
// grantTicks logical ticks after they are issued.
func NewOperationGrantIssuer(grantTicks int64) *OperationGrantIssuer {
	return &OperationGrantIssuer{
		grantTicks: grantTicks,
		challenges: make(map[string]Challenge),
		grants:     make(map[string]Grant),
		marks:      make(map[string]ConsumeMark),
	}
}

// BeginChallenge opens a step-up challenge for one operation of one session.
func (s *OperationGrantIssuer) BeginChallenge(sessionID, user, operation, digest string, tick int64) (Challenge, error) {
	challenge := Challenge{
		ChallengeID: fmt.Sprintf("challenge-%d", s.seq.Add(1)),
		SessionID:   sessionID,
		User:        user,
		Operation:   operation,
		Digest:      digest,
		OpenedTick:  tick,
		State:       ChallengePending,
	}
	s.mu.Lock()
	s.challenges[challenge.ChallengeID] = challenge
	s.mu.Unlock()
	return challenge, nil
}

// Approve checks the proof of a pending challenge and issues one grant bound to
// the challenge's operation.
func (s *OperationGrantIssuer) Approve(challengeID, proof string, tick int64) (Grant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	challenge, ok := s.challenges[challengeID]
	// An unknown challenge and an already approved challenge are both
	// un-approvable, so a repeated approval never mints a second grant.
	if !ok || challenge.State != ChallengePending {
		return Grant{}, ErrChallengeNotFound
	}
	if proof != challenge.Digest {
		// The challenge stays pending, so a fresh proof can be retried.
		return Grant{}, ErrProofRejected
	}

	challenge.State = ChallengeApproved
	s.challenges[challengeID] = challenge

	grant := Grant{
		GrantID:     fmt.Sprintf("grant-%d", s.seq.Add(1)),
		ChallengeID: challengeID,
		SessionID:   challenge.SessionID,
		User:        challenge.User,
		Operation:   challenge.Operation,
		IssuedTick:  tick,
		ExpiresTick: tick + s.grantTicks,
		State:       GrantIssued,
	}
	s.grants[grant.GrantID] = grant
	return grant, nil
}

// Consume settles a grant for one operation and one consumer. The settlement
// mark and the consumer registration are written together, and a grant drives
// at most one operation.
func (s *OperationGrantIssuer) Consume(grantID, operation, consumer string, tick int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	grant, ok := s.grants[grantID]
	if !ok {
		return ErrChallengeNotFound
	}

	// The operation binding is checked before every state transition, so a
	// grant can never drive a sibling operation of the same session.
	if operation != grant.Operation {
		return ErrOperationMismatch
	}

	switch grant.State {
	case GrantExpired:
		return ErrGrantExpired
	case GrantCancelled:
		// A cancelled grant is void and can never be settled or revived.
		return ErrGrantExpired
	case GrantConsumed:
		// The registered consumer is fixed at the first settlement. A
		// different consumer cannot take the grant over; the same consumer
		// simply hits the single-use limit.
		if grant.Consumer != "" && grant.Consumer != consumer {
			return ErrConsumerMismatch
		}
		return ErrGrantConsumed
	}

	// The validity decision uses the tick at which the consume request is
	// made; a request initiated before the deadline settles on that tick.
	if tick > grant.ExpiresTick {
		grant.State = GrantExpired
		s.grants[grantID] = grant
		return ErrGrantExpired
	}

	// Single atomic settlement: the consuming state, the consumer
	// registration, the settlement tick and the settlement mark are all
	// written while the lock is held, so no caller can observe a grant that
	// is written off without a consumer or registered but still consumable.
	grant.State = GrantConsuming
	grant.Consumer = consumer
	grant.ConsumedTick = tick
	grant.State = GrantConsumed
	s.grants[grantID] = grant
	s.marks[grantID] = ConsumeMark{
		GrantID:  grantID,
		Consumer: consumer,
		Tick:     tick,
	}
	return nil
}

// ConsumedBy reports the consumer registered on a consumed grant.
func (s *OperationGrantIssuer) ConsumedBy(grantID string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	grant, ok := s.grants[grantID]
	if !ok {
		return "", ErrChallengeNotFound
	}
	if grant.State != GrantConsumed {
		return "", ErrGrantPending
	}
	return grant.Consumer, nil
}

// ConsumeMarkOf reports the settlement mark of a consumed grant.
func (s *OperationGrantIssuer) ConsumeMarkOf(grantID string) (ConsumeMark, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if mark, ok := s.marks[grantID]; ok {
		return mark, nil
	}
	if _, ok := s.grants[grantID]; !ok {
		return ConsumeMark{}, ErrChallengeNotFound
	}
	return ConsumeMark{}, ErrGrantPending
}

// Cancel voids a grant that has not been consumed and has not expired.
func (s *OperationGrantIssuer) Cancel(grantID string, tick int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	grant, ok := s.grants[grantID]
	if !ok {
		return ErrChallengeNotFound
	}
	switch grant.State {
	case GrantConsumed:
		return ErrGrantConsumed
	case GrantExpired, GrantCancelled:
		// Terminal void states are final and cannot be cancelled again.
		return ErrGrantExpired
	}

	// A grant past its window is expired rather than cancelled.
	if tick > grant.ExpiresTick {
		grant.State = GrantExpired
		s.grants[grantID] = grant
		return ErrGrantExpired
	}

	grant.State = GrantCancelled
	s.grants[grantID] = grant
	return nil
}

// Expire marks every issued grant whose validity window ended before tick as
// expired.
func (s *OperationGrantIssuer) Expire(tick int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for id, grant := range s.grants {
		if grant.State == GrantIssued && grant.ExpiresTick < tick {
			grant.State = GrantExpired
			s.grants[id] = grant
		}
	}
}

// ChallengeOf reports one challenge by number.
func (s *OperationGrantIssuer) ChallengeOf(challengeID string) (Challenge, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	challenge, ok := s.challenges[challengeID]
	return challenge, ok
}

// GrantOf reports one grant by number.
func (s *OperationGrantIssuer) GrantOf(grantID string) (Grant, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	grant, ok := s.grants[grantID]
	return grant, ok
}

// issuerSnapshot is the persisted form of an issuer. It keeps every grant
// state, the settlement marks, the registered consumers and the issuance
// windows, so a consumed grant stays consumed after restore and an idle grant
// still expires against its original tick.
type issuerSnapshot struct {
	Version    int
	GrantTicks int64
	Seq        uint64
	Challenges map[string]Challenge
	Grants     map[string]Grant
	Marks      map[string]ConsumeMark
}

func validChallengeState(state string) bool {
	switch state {
	case ChallengePending, ChallengeApproved:
		return true
	}
	return false
}

func validGrantState(state string) bool {
	switch state {
	case GrantIssued, GrantConsuming, GrantConsumed, GrantExpired, GrantCancelled:
		return true
	}
	return false
}

func (snap issuerSnapshot) validate() error {
	if snap.Challenges == nil || snap.Grants == nil || snap.Marks == nil {
		return ErrInvalidSnapshot
	}
	for _, challenge := range snap.Challenges {
		if !validChallengeState(challenge.State) {
			return ErrInvalidSnapshot
		}
	}
	for id, grant := range snap.Grants {
		if !validGrantState(grant.State) || grant.GrantID != id {
			return ErrInvalidSnapshot
		}
		if grant.State == GrantConsumed {
			mark, ok := snap.Marks[id]
			if !ok || mark.Consumer != grant.Consumer || mark.Tick != grant.ConsumedTick ||
				grant.Consumer == "" || grant.ConsumedTick == 0 {
				return ErrInvalidSnapshot
			}
		}
	}
	for id, mark := range snap.Marks {
		grant, ok := snap.Grants[id]
		if !ok || grant.State != GrantConsumed || mark.GrantID != id {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

// Snapshot serializes the challenges, the grants, the settlement marks and the
// validity windows of the issuer.
func (s *OperationGrantIssuer) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snap := issuerSnapshot{
		Version:    1,
		GrantTicks: s.grantTicks,
		Seq:        s.seq.Load(),
		Challenges: make(map[string]Challenge, len(s.challenges)),
		Grants:     make(map[string]Grant, len(s.grants)),
		Marks:      make(map[string]ConsumeMark, len(s.marks)),
	}
	for id, challenge := range s.challenges {
		snap.Challenges[id] = challenge
	}
	for id, grant := range s.grants {
		snap.Grants[id] = grant
	}
	for id, mark := range s.marks {
		snap.Marks[id] = mark
	}

	data, err := json.Marshal(&snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the issuer state with the snapshot content.
func (s *OperationGrantIssuer) Restore(data []byte) error {
	var snap issuerSnapshot
	// Unmarshal into a detached value first: a malformed snapshot must not
	// touch the live issuer state.
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if err := snap.validate(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.grantTicks = snap.GrantTicks
	s.seq.Store(snap.Seq)
	s.challenges = snap.Challenges
	s.grants = snap.Grants
	s.marks = snap.Marks
	return nil
}

// Stats summarizes challenges and grants by state.
func (s *OperationGrantIssuer) Stats() IssuerStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := IssuerStats{}
	for _, challenge := range s.challenges {
		stats.Challenges++
		switch challenge.State {
		case ChallengePending:
			stats.Pending++
		case ChallengeApproved:
			stats.Approved++
		}
	}
	for _, grant := range s.grants {
		stats.Grants++
		switch grant.State {
		case GrantIssued:
			stats.Issued++
		case GrantConsuming:
			stats.Consuming++
		case GrantConsumed:
			stats.Consumed++
		case GrantExpired:
			stats.Expired++
		case GrantCancelled:
			stats.Cancelled++
		}
	}
	return stats
}
