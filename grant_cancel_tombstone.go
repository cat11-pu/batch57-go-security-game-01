package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

var (
	// ErrChallengeNotFound reports an approval that references no registered
	// challenge, including a challenge that was already approved.
	ErrChallengeNotFound = errors.New("challenge not found")
	// ErrGrantNotFound reports a redemption request for an unknown grant.
	ErrGrantNotFound = errors.New("grant not found")
	// ErrGrantConsumed reports a grant that has already been redeemed.
	ErrGrantConsumed = errors.New("grant already consumed")
	// ErrGrantExpired reports a grant whose validity ticks have elapsed.
	ErrGrantExpired = errors.New("grant has expired")
	// ErrOperationCancelled reports an operation carrying a cancellation
	// tombstone.
	ErrOperationCancelled = errors.New("operation has been cancelled")
	// ErrOperationNotFound reports a cancellation for an operation that was
	// never registered.
	ErrOperationNotFound = errors.New("operation not found")
	// ErrOperationMismatch reports a redemption request whose operation does
	// not match the grant binding.
	ErrOperationMismatch = errors.New("operation does not match the grant binding")
	// ErrProofMismatch reports an approval proof that differs from the
	// digest registered with the challenge.
	ErrProofMismatch = errors.New("approval proof does not match the registered digest")
	// ErrInvalidArgument reports a challenge with a blank identity field.
	ErrInvalidArgument = errors.New("invalid challenge identity")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid cancellation snapshot")
)

// Grant states. A grant starts active and ends consumed, voided or expired;
// final states never move back to active.
const (
	GrantActive   = "active"
	GrantConsumed = "consumed"
	GrantVoided   = "voided"
	GrantExpired  = "expired"

	snapshotVersion = 1
)

// Grant is a strengthened credential bound to one operation number and its
// registered digest.
type Grant struct {
	GrantID     string
	ChallengeID string
	SessionID   string
	User        string
	Operation   string
	Digest      string
	Issued      int
	Expires     int
	State       string
}

// GrantStats summarizes challenges, issued grants, redemptions, cancellations
// and expiry observations. Every counter only grows.
type GrantStats struct {
	Challenges int
	Issued     int
	Consumed   int
	Cancelled  int
	Expired    int
}

// challengeRecord is the internal registration behind one challenge number.
// Approved records are retained so a second approval keeps being reported as
// an unknown challenge.
type challengeRecord struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionID"`
	User      string `json:"user"`
	Operation string `json:"operation"`
	Digest    string `json:"digest"`
	Tick      int    `json:"tick"`
	Approved  bool   `json:"approved"`
}

// snapshotPayload is the complete serializable state of the store.
type snapshotPayload struct {
	Version    int                         `json:"version"`
	GrantTicks int                         `json:"grantTicks"`
	Seq        uint64                      `json:"seq"`
	Stats      GrantStats                  `json:"stats"`
	Tombstones map[string]int              `json:"tombstones"`
	Challenges map[string]*challengeRecord `json:"challenges"`
	Grants     map[string]Grant            `json:"grants"`
}

// GrantCancelTombstone registers challenges, issues operation grants, redeems
// them exactly once and keeps cancellation tombstones so a cancelled operation
// cannot be revived.
type GrantCancelTombstone struct {
	mu sync.Mutex

	grantTicks int
	seq        uint64

	challenges map[string]*challengeRecord
	grants     map[string]Grant

	challengeIDsByOperation map[string]map[string]struct{}
	grantIDsByOperation     map[string]map[string]struct{}
	tombstones              map[string]int

	stats GrantStats
}

// NewGrantCancelTombstone creates a store whose grants stay valid for the given
// number of logical ticks after issuance.
func NewGrantCancelTombstone(grantTicks int) *GrantCancelTombstone {
	return &GrantCancelTombstone{
		grantTicks:              grantTicks,
		challenges:              make(map[string]*challengeRecord),
		grants:                  make(map[string]Grant),
		challengeIDsByOperation: make(map[string]map[string]struct{}),
		grantIDsByOperation:     make(map[string]map[string]struct{}),
		tombstones:              make(map[string]int),
	}
}

// nextID returns a process-unique identifier. The caller must hold g.mu.
func (g *GrantCancelTombstone) nextID(prefix string) string {
	g.seq++
	return fmt.Sprintf("%s-%d", prefix, g.seq)
}

// addIDIndex records that id belongs to operation in the given index.
func addIDIndex(index map[string]map[string]struct{}, operation, id string) {
	ids := index[operation]
	if ids == nil {
		ids = make(map[string]struct{})
		index[operation] = ids
	}
	ids[id] = struct{}{}
}

// removeIDIndex drops id from the operation index and removes empty buckets.
func removeIDIndex(index map[string]map[string]struct{}, operation, id string) {
	ids := index[operation]
	if ids == nil {
		return
	}
	delete(ids, id)
	if len(ids) == 0 {
		delete(index, operation)
	}
}

// operationKnownLocked reports whether the operation has a tombstone, a
// registered challenge or a bound grant. The caller must hold g.mu.
func (g *GrantCancelTombstone) operationKnownLocked(operationID string) bool {
	if _, ok := g.tombstones[operationID]; ok {
		return true
	}
	if len(g.challengeIDsByOperation[operationID]) > 0 {
		return true
	}
	if len(g.grantIDsByOperation[operationID]) > 0 {
		return true
	}
	return false
}

// BeginChallenge registers a challenge for one session, user, operation and
// digest and returns its challenge number. A cancelled operation is rejected
// by its tombstone regardless of the other identity fields.
func (g *GrantCancelTombstone) BeginChallenge(sessionID, user, operation, digest string, tick int) (string, error) {
	if sessionID == "" || user == "" || operation == "" || digest == "" {
		return "", ErrInvalidArgument
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, cancelled := g.tombstones[operation]; cancelled {
		return "", ErrOperationCancelled
	}

	challenge := &challengeRecord{
		ID:        g.nextID("challenge"),
		SessionID: sessionID,
		User:      user,
		Operation: operation,
		Digest:    digest,
		Tick:      tick,
	}
	g.challenges[challenge.ID] = challenge
	addIDIndex(g.challengeIDsByOperation, operation, challenge.ID)
	g.stats.Challenges++
	return challenge.ID, nil
}

// Approve checks the proof against the registered digest and issues one grant
// bound to the operation. A challenge can be approved at most once; a wrong
// proof leaves the challenge registered and approvable.
func (g *GrantCancelTombstone) Approve(challengeID, proof string, tick int) (Grant, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	challenge, ok := g.challenges[challengeID]
	if !ok || challenge.Approved {
		return Grant{}, ErrChallengeNotFound
	}
	if proof != challenge.Digest {
		return Grant{}, ErrProofMismatch
	}

	challenge.Approved = true
	grant := Grant{
		GrantID:     g.nextID("grant"),
		ChallengeID: challenge.ID,
		SessionID:   challenge.SessionID,
		User:        challenge.User,
		Operation:   challenge.Operation,
		Digest:      challenge.Digest,
		Issued:      tick,
		Expires:     tick + g.grantTicks,
		State:       GrantActive,
	}
	g.grants[grant.GrantID] = grant
	addIDIndex(g.grantIDsByOperation, grant.Operation, grant.GrantID)
	g.stats.Issued++
	return grant, nil
}

// Consume redeems a grant for the given operation after checking the
// cancellation tombstone and the validity window. The tombstone check, the
// binding check and the state transition all happen in one critical section.
func (g *GrantCancelTombstone) Consume(grantID, operation string, tick int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	grant, ok := g.grants[grantID]
	if !ok {
		return ErrGrantNotFound
	}

	// Tombstone has priority over expiry: a cancelled operation is dead even
	// when its grant would otherwise be inside the validity window.
	if _, cancelled := g.tombstones[grant.Operation]; cancelled {
		return ErrOperationCancelled
	}

	if operation != grant.Operation {
		return ErrOperationMismatch
	}

	switch grant.State {
	case GrantConsumed:
		return ErrGrantConsumed
	case GrantVoided:
		return ErrOperationCancelled
	case GrantExpired:
		return ErrGrantExpired
	}

	// The window is inclusive on Expires: tick == Expires is still valid and
	// only tick > Expires counts as expired.
	if tick > grant.Expires {
		grant.State = GrantExpired
		g.grants[grantID] = grant
		g.stats.Expired++
		return ErrGrantExpired
	}

	grant.State = GrantConsumed
	g.grants[grantID] = grant
	g.stats.Consumed++
	return nil
}

// CancelOperation records a tombstone for the operation and voids its active
// grants in one atomic critical section. Repeating a successful cancellation
// is idempotent; if a grant was already consumed the cancellation loses the
// race and no tombstone is written.
func (g *GrantCancelTombstone) CancelOperation(operationID string, tick int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.tombstones[operationID]; exists {
		return nil
	}
	if !g.operationKnownLocked(operationID) {
		return ErrOperationNotFound
	}

	// A prior successful redemption for this operation wins: never leave a
	// tombstone beside a consumed grant.
	for grantID := range g.grantIDsByOperation[operationID] {
		if g.grants[grantID].State == GrantConsumed {
			return ErrGrantConsumed
		}
	}

	// Tombstone and voiding become visible together because the whole step is
	// serialized under g.mu.
	g.tombstones[operationID] = tick
	for grantID := range g.grantIDsByOperation[operationID] {
		grant := g.grants[grantID]
		if grant.State == GrantActive {
			grant.State = GrantVoided
			g.grants[grantID] = grant
		}
	}
	g.stats.Cancelled++
	return nil
}

// GrantOf reports one grant by number.
func (g *GrantCancelTombstone) GrantOf(grantID string) (Grant, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	grant, ok := g.grants[grantID]
	return grant, ok
}

// TombstoneOf reports whether an operation carries a cancellation tombstone.
// A registered operation without a tombstone returns (false, nil); an
// operation that was never registered returns ErrOperationNotFound.
func (g *GrantCancelTombstone) TombstoneOf(operationID string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.tombstones[operationID]; ok {
		return true, nil
	}
	if g.operationKnownLocked(operationID) {
		return false, nil
	}
	return false, ErrOperationNotFound
}

// Expire runs the logical-clock sweep: active grants past their inclusive
// window are marked expired and stale unapproved challenges are dropped.
// Cancellation tombstones are never touched.
func (g *GrantCancelTombstone) Expire(tick int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	for grantID, grant := range g.grants {
		if grant.State == GrantActive && tick > grant.Expires {
			grant.State = GrantExpired
			g.grants[grantID] = grant
			g.stats.Expired++
		}
	}

	for challengeID, challenge := range g.challenges {
		if challenge.Approved {
			continue
		}
		if tick > challenge.Tick+g.grantTicks {
			delete(g.challenges, challengeID)
			removeIDIndex(g.challengeIDsByOperation, challenge.Operation, challengeID)
		}
	}
}

// Snapshot serializes tombstones, challenges, grants, counters and the
// validity configuration into one atomic payload.
func (g *GrantCancelTombstone) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Version:    snapshotVersion,
		GrantTicks: g.grantTicks,
		Seq:        g.seq,
		Stats:      g.stats,
		Tombstones: make(map[string]int, len(g.tombstones)),
		Challenges: make(map[string]*challengeRecord, len(g.challenges)),
		Grants:     make(map[string]Grant, len(g.grants)),
	}
	for operationID, tick := range g.tombstones {
		payload.Tombstones[operationID] = tick
	}
	for challengeID, challenge := range g.challenges {
		copyRecord := *challenge
		payload.Challenges[challengeID] = &copyRecord
	}
	for grantID, grant := range g.grants {
		payload.Grants[grantID] = grant
	}
	return json.Marshal(payload)
}

// Restore validates the payload before replacing any state, so an invalid
// snapshot leaves the store exactly as it was.
func (g *GrantCancelTombstone) Restore(data []byte) error {
	payload, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	challenges := make(map[string]*challengeRecord, len(payload.Challenges))
	challengeIDsByOperation := make(map[string]map[string]struct{})
	for _, challenge := range payload.Challenges {
		record := *challenge
		challenges[record.ID] = &record
		addIDIndex(challengeIDsByOperation, record.Operation, record.ID)
	}

	grants := make(map[string]Grant, len(payload.Grants))
	grantIDsByOperation := make(map[string]map[string]struct{})
	for _, grant := range payload.Grants {
		grants[grant.GrantID] = grant
		addIDIndex(grantIDsByOperation, grant.Operation, grant.GrantID)
	}

	tombstones := make(map[string]int, len(payload.Tombstones))
	for operationID, tick := range payload.Tombstones {
		tombstones[operationID] = tick
	}

	g.mu.Lock()
	g.grantTicks = payload.GrantTicks
	g.seq = payload.Seq
	g.stats = payload.Stats
	g.challenges = challenges
	g.grants = grants
	g.challengeIDsByOperation = challengeIDsByOperation
	g.grantIDsByOperation = grantIDsByOperation
	g.tombstones = tombstones
	g.mu.Unlock()
	return nil
}

// decodeSnapshot unmarshals and structurally validates a snapshot payload.
func decodeSnapshot(data []byte) (*snapshotPayload, error) {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, ErrInvalidSnapshot
	}
	if payload.Version != snapshotVersion {
		return nil, ErrInvalidSnapshot
	}
	if payload.Stats.Challenges < 0 || payload.Stats.Issued < 0 ||
		payload.Stats.Consumed < 0 || payload.Stats.Cancelled < 0 ||
		payload.Stats.Expired < 0 {
		return nil, ErrInvalidSnapshot
	}

	if payload.Tombstones == nil {
		payload.Tombstones = make(map[string]int)
	}
	for operationID := range payload.Tombstones {
		if operationID == "" {
			return nil, ErrInvalidSnapshot
		}
	}

	if payload.Challenges == nil {
		payload.Challenges = make(map[string]*challengeRecord)
	}
	seenChallenges := make(map[string]struct{}, len(payload.Challenges))
	for _, challenge := range payload.Challenges {
		if challenge == nil || challenge.ID == "" || challenge.SessionID == "" ||
			challenge.User == "" || challenge.Operation == "" || challenge.Digest == "" {
			return nil, ErrInvalidSnapshot
		}
		if _, duplicate := seenChallenges[challenge.ID]; duplicate {
			return nil, ErrInvalidSnapshot
		}
		seenChallenges[challenge.ID] = struct{}{}
	}

	if payload.Grants == nil {
		payload.Grants = make(map[string]Grant)
	}
	seenGrants := make(map[string]struct{}, len(payload.Grants))
	for _, grant := range payload.Grants {
		if grant.GrantID == "" || grant.Operation == "" {
			return nil, ErrInvalidSnapshot
		}
		switch grant.State {
		case GrantActive, GrantConsumed, GrantVoided, GrantExpired:
		default:
			return nil, ErrInvalidSnapshot
		}
		if _, duplicate := seenGrants[grant.GrantID]; duplicate {
			return nil, ErrInvalidSnapshot
		}
		seenGrants[grant.GrantID] = struct{}{}
	}

	return &payload, nil
}

// Stats summarizes the counters held by the store.
func (g *GrantCancelTombstone) Stats() GrantStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}
