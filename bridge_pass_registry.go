package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

var (
	// ErrInvalidIdentity reports a blank credential number or blank user.
	ErrInvalidIdentity = errors.New("invalid credential identity")
	// ErrCredentialConflict reports a credential number that is already
	// registered to a different user.
	ErrCredentialConflict = errors.New("credential is registered to another user")
	// ErrCredentialNotFound reports an unknown credential number.
	ErrCredentialNotFound = errors.New("credential not found")
	// ErrCredentialRevoked reports a credential that has been revoked.
	ErrCredentialRevoked = errors.New("credential has been revoked")
	// ErrGenerationStale reports that a pass generation no longer matches the
	// generation required by the request.
	ErrGenerationStale = errors.New("pass generation is stale")
	// ErrPassNotFound reports an unknown bridge pass number.
	ErrPassNotFound = errors.New("bridge pass not found")
	// ErrPassOwnerMismatch reports a bridge pass whose owning credential or
	// user does not match the request.
	ErrPassOwnerMismatch = errors.New("bridge pass belongs to another credential")
	// ErrPassConsumed reports a bridge pass that has already been consumed.
	ErrPassConsumed = errors.New("bridge pass has already been consumed")
	// ErrPassInvalidated reports a bridge pass invalidated by revocation.
	ErrPassInvalidated = errors.New("bridge pass has been invalidated")
	// ErrPassRequestMismatch reports a bridge pass issued for a different
	// request start tick.
	ErrPassRequestMismatch = errors.New("bridge pass was issued for another request")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid bridge pass snapshot")
)

// Bridge pass states. A pass starts issued, is consumed at most once and may
// be invalidated when its credential is revoked.
const (
	PassIssued      = "issued"
	PassConsumed    = "consumed"
	PassInvalidated = "invalidated"
)

// Generation is the rotation generation of one credential.
type Generation int64

// BridgePass is the bridge pass issued for a request that started before or
// during a credential rotation.
type BridgePass struct {
	PassID       string
	CredentialID string
	User         string
	Generation   Generation
	RequestStart int64
	Issued       int64
	State        string
}

// RotationWatermark records where a credential currently sits in its rotation
// history and whether it has been revoked.
type RotationWatermark struct {
	CredentialID string
	User         string
	Generation   Generation
	RotatedAt    int64
	Revoked      bool
	RevokedAt    int64
}

// PassStats summarizes credentials and bridge passes held by one registry.
type PassStats struct {
	Credentials int
	Revoked     int
	Live        int
	Consumed    int
	Invalidated int
	Authorized  int
	Expired     int
}

// BridgePassRegistry issues bridge passes for rotating credentials and
// authorizes requests against the pass owner and generation.
type BridgePassRegistry struct {
	mu          sync.Mutex
	bridgeTicks int64
	credentials map[string]*credentialRecord
	passes      map[string]*BridgePass
	passSeq     int64
	authorized  int64
	expired     int64
}

// credentialRecord is the rotation watermark of one credential.
type credentialRecord struct {
	user       string
	generation Generation
	rotatedAt  int64
	rotations  int64
	revoked    bool
	revokedAt  int64
}

// NewBridgePassRegistry creates a registry with a bridge window of bridgeTicks
// logical ticks for old-generation passes.
func NewBridgePassRegistry(bridgeTicks int64) *BridgePassRegistry {
	return &BridgePassRegistry{
		bridgeTicks: bridgeTicks,
		credentials: make(map[string]*credentialRecord),
		passes:      make(map[string]*BridgePass),
	}
}

// Register adds a credential for a user. Registering the same credential for
// the same user again is a no-op.
func (r *BridgePassRegistry) Register(credentialID, user string, tick int64) error {
	if credentialID == "" || user == "" {
		return ErrInvalidIdentity
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec, ok := r.credentials[credentialID]; ok {
		if rec.user != user {
			return ErrCredentialConflict
		}
		return nil
	}
	r.credentials[credentialID] = &credentialRecord{user: user, generation: 1}
	return nil
}

// Rotate moves a credential to its next generation and returns the new
// generation.
func (r *BridgePassRegistry) Rotate(credentialID, requestID string, tick int64) (Generation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.credentials[credentialID]
	if !ok {
		return 0, ErrCredentialNotFound
	}
	if rec.revoked {
		return 0, ErrCredentialRevoked
	}
	rec.generation++
	rec.rotations++
	rec.rotatedAt = tick
	return rec.generation, nil
}

// IssuePass issues one bridge pass for a request that started at requestStart.
func (r *BridgePassRegistry) IssuePass(credentialID string, requestStart, tick int64) (BridgePass, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.credentials[credentialID]
	if !ok {
		return BridgePass{}, ErrCredentialNotFound
	}
	if rec.revoked {
		return BridgePass{}, ErrCredentialRevoked
	}
	generation := rec.generation
	if rec.rotations > 0 && requestStart < rec.rotatedAt {
		if tick > rec.rotatedAt+r.bridgeTicks {
			return BridgePass{}, ErrGenerationStale
		}
		generation = rec.generation - 1
	}
	r.passSeq++
	passID := fmt.Sprintf("bp-%06d", r.passSeq)
	r.passes[passID] = &BridgePass{
		PassID:       passID,
		CredentialID: credentialID,
		User:         rec.user,
		Generation:   generation,
		RequestStart: requestStart,
		Issued:       tick,
		State:        PassIssued,
	}
	return BridgePass{PassID: passID}, nil
}

// Authorize checks a bridge pass against the requesting credential, generation
// and request start, and consumes it when it is valid.
func (r *BridgePassRegistry) Authorize(credentialID string, generation Generation, passID string, requestStart, tick int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	if rec.revoked {
		return ErrCredentialRevoked
	}
	pass, ok := r.passes[passID]
	if !ok {
		return ErrPassNotFound
	}
	if pass.CredentialID != credentialID || pass.User != rec.user {
		return ErrPassOwnerMismatch
	}
	switch pass.State {
	case PassConsumed:
		return ErrPassConsumed
	case PassInvalidated:
		return ErrPassInvalidated
	}
	if pass.Generation != generation {
		return ErrGenerationStale
	}
	if pass.RequestStart != requestStart {
		return ErrPassRequestMismatch
	}
	pass.State = PassConsumed
	r.authorized++
	return nil
}

// Revoke revokes a credential and invalidates its outstanding bridge passes.
func (r *BridgePassRegistry) Revoke(credentialID string, tick int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	if rec.revoked {
		return nil
	}
	rec.revoked = true
	rec.revokedAt = tick
	for _, pass := range r.passes {
		if pass.CredentialID == credentialID && pass.State == PassIssued {
			pass.State = PassInvalidated
		}
	}
	return nil
}

// PassOf reports one bridge pass by number.
func (r *BridgePassRegistry) PassOf(passID string) (BridgePass, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pass, ok := r.passes[passID]
	if !ok {
		return BridgePass{}, ErrPassNotFound
	}
	return *pass, nil
}

// Expire removes bridge passes past the bridge window and returns how many
// passes were removed.
func (r *BridgePassRegistry) Expire(tick int64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	removed := 0
	for passID, pass := range r.passes {
		if pass.State == PassIssued && tick > pass.Issued+r.bridgeTicks {
			delete(r.passes, passID)
			removed++
		}
	}
	r.expired += int64(removed)
	return removed
}

const snapshotVersion = 1

type snapshotCredential struct {
	CredentialID string     `json:"credentialId"`
	User         string     `json:"user"`
	Generation   Generation `json:"generation"`
	RotatedAt    int64      `json:"rotatedAt"`
	Rotations    int64      `json:"rotations"`
	Revoked      bool       `json:"revoked"`
	RevokedAt    int64      `json:"revokedAt"`
}

type snapshotPass struct {
	PassID       string     `json:"passId"`
	CredentialID string     `json:"credentialId"`
	User         string     `json:"user"`
	Generation   Generation `json:"generation"`
	RequestStart int64      `json:"requestStart"`
	Issued       int64      `json:"issued"`
	State        string     `json:"state"`
}

type snapshot struct {
	Version     int                  `json:"version"`
	BridgeTicks int64                `json:"bridgeTicks"`
	PassSeq     int64                `json:"passSeq"`
	Authorized  int64                `json:"authorized"`
	Expired     int64                `json:"expired"`
	Credentials []snapshotCredential `json:"credentials"`
	Passes      []snapshotPass       `json:"passes"`
}

// Snapshot serializes credentials, generations, pass ownership and pass
// states.
func (r *BridgePassRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	snap := snapshot{
		Version:     snapshotVersion,
		BridgeTicks: r.bridgeTicks,
		PassSeq:     r.passSeq,
		Authorized:  r.authorized,
		Expired:     r.expired,
		Credentials: make([]snapshotCredential, 0, len(r.credentials)),
		Passes:      make([]snapshotPass, 0, len(r.passes)),
	}
	for credentialID, rec := range r.credentials {
		snap.Credentials = append(snap.Credentials, snapshotCredential{
			CredentialID: credentialID,
			User:         rec.user,
			Generation:   rec.generation,
			RotatedAt:    rec.rotatedAt,
			Rotations:    rec.rotations,
			Revoked:      rec.revoked,
			RevokedAt:    rec.revokedAt,
		})
	}
	for _, pass := range r.passes {
		snap.Passes = append(snap.Passes, snapshotPass{
			PassID:       pass.PassID,
			CredentialID: pass.CredentialID,
			User:         pass.User,
			Generation:   pass.Generation,
			RequestStart: pass.RequestStart,
			Issued:       pass.Issued,
			State:        pass.State,
		})
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the registry state with the snapshot content.
func (r *BridgePassRegistry) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion || snap.BridgeTicks < 0 ||
		snap.PassSeq < 0 || snap.Authorized < 0 || snap.Expired < 0 {
		return ErrInvalidSnapshot
	}
	credentials := make(map[string]*credentialRecord, len(snap.Credentials))
	for _, sc := range snap.Credentials {
		if sc.CredentialID == "" || sc.User == "" || sc.Generation < 1 || sc.Rotations < 0 {
			return ErrInvalidSnapshot
		}
		if _, dup := credentials[sc.CredentialID]; dup {
			return ErrInvalidSnapshot
		}
		credentials[sc.CredentialID] = &credentialRecord{
			user:       sc.User,
			generation: sc.Generation,
			rotatedAt:  sc.RotatedAt,
			rotations:  sc.Rotations,
			revoked:    sc.Revoked,
			revokedAt:  sc.RevokedAt,
		}
	}
	passes := make(map[string]*BridgePass, len(snap.Passes))
	for _, sp := range snap.Passes {
		if sp.PassID == "" {
			return ErrInvalidSnapshot
		}
		if _, dup := passes[sp.PassID]; dup {
			return ErrInvalidSnapshot
		}
		rec, ok := credentials[sp.CredentialID]
		if !ok || rec.user != sp.User {
			return ErrInvalidSnapshot
		}
		if sp.Generation < 1 || sp.Generation > rec.generation {
			return ErrInvalidSnapshot
		}
		switch sp.State {
		case PassIssued, PassConsumed, PassInvalidated:
		default:
			return ErrInvalidSnapshot
		}
		passes[sp.PassID] = &BridgePass{
			PassID:       sp.PassID,
			CredentialID: sp.CredentialID,
			User:         sp.User,
			Generation:   sp.Generation,
			RequestStart: sp.RequestStart,
			Issued:       sp.Issued,
			State:        sp.State,
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bridgeTicks = snap.BridgeTicks
	r.credentials = credentials
	r.passes = passes
	r.passSeq = snap.PassSeq
	r.authorized = snap.Authorized
	r.expired = snap.Expired
	return nil
}

// Stats summarizes credentials and bridge passes by state.
func (r *BridgePassRegistry) Stats() PassStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := PassStats{
		Credentials: len(r.credentials),
		Authorized:  int(r.authorized),
		Expired:     int(r.expired),
	}
	for _, rec := range r.credentials {
		if rec.revoked {
			stats.Revoked++
		}
	}
	for _, pass := range r.passes {
		switch pass.State {
		case PassIssued:
			stats.Live++
		case PassConsumed:
			stats.Consumed++
		case PassInvalidated:
			stats.Invalidated++
		}
	}
	return stats
}
