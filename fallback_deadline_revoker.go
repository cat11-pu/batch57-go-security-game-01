package task

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
)

var (
	// ErrCodeInvalid reports an unknown recovery code, a code that no longer
	// belongs to any active issuance, or a redemption that names no challenge.
	ErrCodeInvalid = errors.New("recovery code is invalid")
	// ErrCodeUsed reports a recovery code that has already been redeemed.
	ErrCodeUsed = errors.New("recovery code has already been used")
	// ErrOperationClosed reports an operation whose deadline tick has arrived.
	ErrOperationClosed = errors.New("operation has reached its deadline")
	// ErrDeadlineInvalid reports an unusable operation deadline or an invalid
	// constructor parameter.
	ErrDeadlineInvalid = errors.New("operation deadline is invalid")
	// ErrGrantConsumed reports a grant that has already been spent.
	ErrGrantConsumed = errors.New("grant has already been consumed")
	// ErrGrantExpired reports a grant whose own validity window has elapsed.
	ErrGrantExpired = errors.New("grant has expired")
	// ErrGrantCancelled reports a grant that was withdrawn before use.
	ErrGrantCancelled = errors.New("grant has been cancelled")
	// ErrGrantMismatch reports a consume request whose operation or digest does
	// not match the values fixed when the grant was issued.
	ErrGrantMismatch = errors.New("operation or digest does not match the grant")
	// ErrGrantNotFound reports a query for an unknown grant.
	ErrGrantNotFound = errors.New("grant not found")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid revoker snapshot")
)

// Recovery code states. A code starts active and ends used or revoked; final
// states never move back to active.
const (
	CodeActive  = "active"
	CodeUsed    = "used"
	CodeRevoked = "revoked"
)

// Grant states. A grant starts active and ends consumed, expired, cancelled
// or voided; final states never move back to active.
const (
	GrantActive    = "active"
	GrantConsumed  = "consumed"
	GrantExpired   = "expired"
	GrantCancelled = "cancelled"
	GrantVoided    = "voided"
)

// Code is one recovery code handed to its user at issuance. The secret is
// returned once and kept by the caller.
type Code struct {
	User    string
	Secret  string
	Issued  int
	State   string
	GrantID string
}

// Grant is an operation strengthening credential issued from one recovery
// code. Expires is the end of the grant's own window, OperationDeadline is the
// deadline of the operation it belongs to, and Deadline is the earlier of the
// two, fixed at issuance.
type Grant struct {
	GrantID           string
	ChallengeID       string
	SessionID         string
	User              string
	Operation         string
	Digest            string
	Issued            int
	Expires           int
	OperationDeadline int
	Deadline          int
	State             string
}

// RevokerStats summarizes issuance, redemption, challenges, successful
// consumption, refusals by reason and cleanup performed by the revoker.
type RevokerStats struct {
	CodesIssued           int
	CodesRedeemed         int
	CodesRevoked          int
	Challenges            int
	GrantsIssued          int
	GrantsConsumed        int
	GrantsCancelled       int
	DeniedCodeInvalid     int
	DeniedCodeUsed        int
	DeniedOperationClosed int
	DeniedGrantConsumed   int
	DeniedGrantExpired    int
	DeniedMismatch        int
	Cleaned               int
}

type codeRecord struct {
	User    string `json:"user"`
	Secret  string `json:"secret"`
	Issued  int    `json:"issued"`
	State   string `json:"state"`
	GrantID string `json:"grant_id"`
}

type challengeRecord struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	User      string `json:"user"`
	Operation string `json:"operation"`
	Digest    string `json:"digest"`
	Deadline  int    `json:"deadline"`
	Began     int    `json:"began"`
}

type grantRecord struct {
	GrantID           string `json:"grant_id"`
	ChallengeID       string `json:"challenge_id"`
	SessionID         string `json:"session_id"`
	User              string `json:"user"`
	Operation         string `json:"operation"`
	Digest            string `json:"digest"`
	Issued            int    `json:"issued"`
	Expires           int    `json:"expires"`
	OperationDeadline int    `json:"operation_deadline"`
	Deadline          int    `json:"deadline"`
	State             string `json:"state"`
}

type revokerSnapshot struct {
	Version      int                        `json:"version"`
	CodesPerUser int                        `json:"codes_per_user"`
	GrantTicks   int                        `json:"grant_ticks"`
	Codes        map[string]codeRecord      `json:"codes"`
	UserCodes    map[string][]string        `json:"user_codes"`
	Challenges   map[string]challengeRecord `json:"challenges"`
	Sessions     map[string]string          `json:"sessions"`
	Grants       map[string]grantRecord     `json:"grants"`
	Stats        RevokerStats               `json:"stats"`
}

// FallbackDeadlineRevoker issues recovery codes, exchanges them for operation
// grants and refuses every grant whose operation deadline has arrived.
type FallbackDeadlineRevoker struct {
	mu sync.Mutex

	codesPerUser int
	grantTicks   int

	codes      map[string]*codeRecord
	userCodes  map[string][]string
	challenges map[string]*challengeRecord
	sessions   map[string]string
	grants     map[string]*grantRecord
	stats      RevokerStats
}

// NewFallbackDeadlineRevoker creates a revoker with a per-user recovery code
// count and a grant window measured in logical ticks.
func NewFallbackDeadlineRevoker(codesPerUser, grantTicks int) (*FallbackDeadlineRevoker, error) {
	if codesPerUser <= 0 || grantTicks <= 0 {
		return nil, ErrDeadlineInvalid
	}
	return &FallbackDeadlineRevoker{
		codesPerUser: codesPerUser,
		grantTicks:   grantTicks,
		codes:        make(map[string]*codeRecord),
		userCodes:    make(map[string][]string),
		challenges:   make(map[string]*challengeRecord),
		sessions:     make(map[string]string),
		grants:       make(map[string]*grantRecord),
	}, nil
}

func randomToken(prefix string) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}

func (r *FallbackDeadlineRevoker) newCodeSecret() (string, error) {
	for {
		secret, err := randomToken("rc-")
		if err != nil {
			return "", err
		}
		if _, exists := r.codes[secret]; !exists {
			return secret, nil
		}
	}
}

func (r *FallbackDeadlineRevoker) newChallengeID() (string, error) {
	for {
		id, err := randomToken("ch-")
		if err != nil {
			return "", err
		}
		if _, exists := r.challenges[id]; !exists {
			return id, nil
		}
	}
}

func (r *FallbackDeadlineRevoker) newGrantID() (string, error) {
	for {
		id, err := randomToken("gr-")
		if err != nil {
			return "", err
		}
		if _, exists := r.grants[id]; !exists {
			return id, nil
		}
	}
}

// Issue replaces the user's unspent recovery codes with a fresh set.
func (r *FallbackDeadlineRevoker) Issue(user string, tick int) ([]Code, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	secrets := make([]string, 0, r.codesPerUser)
	for len(secrets) < r.codesPerUser {
		secret, err := r.newCodeSecret()
		if err != nil {
			return nil, err
		}
		duplicate := false
		for _, existing := range secrets {
			if existing == secret {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		secrets = append(secrets, secret)
	}

	for _, secret := range r.userCodes[user] {
		record := r.codes[secret]
		if record != nil && record.State == CodeActive {
			record.State = CodeRevoked
			record.GrantID = ""
			r.stats.CodesRevoked++
		}
	}

	codes := make([]Code, 0, len(secrets))
	for _, secret := range secrets {
		r.codes[secret] = &codeRecord{
			User:   user,
			Secret: secret,
			Issued: tick,
			State:  CodeActive,
		}
		r.userCodes[user] = append(r.userCodes[user], secret)
		r.stats.CodesIssued++
		codes = append(codes, Code{
			User:   user,
			Secret: secret,
			Issued: tick,
			State:  CodeActive,
		})
	}
	return codes, nil
}

// BeginChallenge registers one high risk operation with its deadline tick.
func (r *FallbackDeadlineRevoker) BeginChallenge(sessionID, user, operation, digest string, deadline, tick int) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if challengeID, exists := r.sessions[sessionID]; exists {
		challenge := r.challenges[challengeID]
		if challenge != nil &&
			challenge.User == user &&
			challenge.Operation == operation &&
			challenge.Digest == digest &&
			challenge.Deadline == deadline {
			return challengeID, nil
		}
		return "", ErrDeadlineInvalid
	}
	if deadline < tick {
		return "", ErrDeadlineInvalid
	}

	challengeID, err := r.newChallengeID()
	if err != nil {
		return "", err
	}
	r.challenges[challengeID] = &challengeRecord{
		ID:        challengeID,
		SessionID: sessionID,
		User:      user,
		Operation: operation,
		Digest:    digest,
		Deadline:  deadline,
		Began:     tick,
	}
	r.sessions[sessionID] = challengeID
	r.stats.Challenges++
	return challengeID, nil
}

// Redeem exchanges one recovery code for an operation grant.
func (r *FallbackDeadlineRevoker) Redeem(challengeID, code string, tick int) (Grant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	challenge := r.challenges[challengeID]
	if challenge == nil {
		r.stats.DeniedCodeInvalid++
		return Grant{}, ErrCodeInvalid
	}
	record := r.codes[code]
	if record == nil || record.User != challenge.User {
		r.stats.DeniedCodeInvalid++
		return Grant{}, ErrCodeInvalid
	}
	switch record.State {
	case CodeUsed:
		r.stats.DeniedCodeUsed++
		return Grant{}, ErrCodeUsed
	case CodeActive:
		// Continue below.
	default:
		r.stats.DeniedCodeInvalid++
		return Grant{}, ErrCodeInvalid
	}
	if tick >= challenge.Deadline {
		r.stats.DeniedOperationClosed++
		return Grant{}, ErrOperationClosed
	}

	grantID, err := r.newGrantID()
	if err != nil {
		return Grant{}, err
	}
	expires := tick + r.grantTicks
	deadline := challenge.Deadline
	if expires < deadline {
		deadline = expires
	}
	record.State = CodeUsed
	record.GrantID = grantID
	r.grants[grantID] = &grantRecord{
		GrantID:           grantID,
		ChallengeID:       challengeID,
		SessionID:         challenge.SessionID,
		User:              challenge.User,
		Operation:         challenge.Operation,
		Digest:            challenge.Digest,
		Issued:            tick,
		Expires:           expires,
		OperationDeadline: challenge.Deadline,
		Deadline:          deadline,
		State:             GrantActive,
	}
	r.stats.CodesRedeemed++
	r.stats.GrantsIssued++
	return Grant{
		GrantID:           grantID,
		ChallengeID:       challengeID,
		SessionID:         challenge.SessionID,
		User:              challenge.User,
		Operation:         challenge.Operation,
		Digest:            challenge.Digest,
		Issued:            tick,
		Expires:           expires,
		OperationDeadline: challenge.Deadline,
		Deadline:          deadline,
		State:             GrantActive,
	}, nil
}

func effectiveGrantEnd(grant *grantRecord) (end int, operationClosed bool) {
	if grant.OperationDeadline <= grant.Expires {
		return grant.OperationDeadline, true
	}
	return grant.Expires, false
}

// Consume spends one grant for the bound operation and digest.
func (r *FallbackDeadlineRevoker) Consume(grantID, operation, digest string, tick int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	grant := r.grants[grantID]
	if grant == nil {
		return ErrGrantNotFound
	}
	switch grant.State {
	case GrantConsumed:
		r.stats.DeniedGrantConsumed++
		return ErrGrantConsumed
	case GrantCancelled:
		return ErrGrantCancelled
	case GrantExpired:
		r.stats.DeniedGrantExpired++
		return ErrGrantExpired
	case GrantVoided:
		r.stats.DeniedOperationClosed++
		return ErrOperationClosed
	case GrantActive:
		// Continue below.
	default:
		return ErrGrantNotFound
	}

	end, operationClosed := effectiveGrantEnd(grant)
	if tick >= end {
		if operationClosed {
			grant.State = GrantVoided
			r.stats.DeniedOperationClosed++
			return ErrOperationClosed
		}
		grant.State = GrantExpired
		r.stats.DeniedGrantExpired++
		return ErrGrantExpired
	}
	if operation != grant.Operation || digest != grant.Digest {
		r.stats.DeniedMismatch++
		return ErrGrantMismatch
	}

	grant.State = GrantConsumed
	r.stats.GrantsConsumed++
	return nil
}

// Cancel withdraws an unspent grant.
func (r *FallbackDeadlineRevoker) Cancel(grantID string, tick int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	grant := r.grants[grantID]
	if grant == nil {
		return ErrGrantNotFound
	}
	switch grant.State {
	case GrantConsumed:
		r.stats.DeniedGrantConsumed++
		return ErrGrantConsumed
	case GrantCancelled:
		return ErrGrantCancelled
	case GrantExpired:
		r.stats.DeniedGrantExpired++
		return ErrGrantExpired
	case GrantVoided:
		r.stats.DeniedOperationClosed++
		return ErrOperationClosed
	case GrantActive:
		// Continue below.
	default:
		return ErrGrantNotFound
	}

	end, operationClosed := effectiveGrantEnd(grant)
	if tick >= end {
		if operationClosed {
			grant.State = GrantVoided
			r.stats.DeniedOperationClosed++
			return ErrOperationClosed
		}
		grant.State = GrantExpired
		r.stats.DeniedGrantExpired++
		return ErrGrantExpired
	}

	grant.State = GrantCancelled
	r.stats.GrantsCancelled++
	return nil
}

// DeadlineOf reports the effective deadline of a grant.
func (r *FallbackDeadlineRevoker) DeadlineOf(grantID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	grant := r.grants[grantID]
	if grant == nil {
		return 0, ErrGrantNotFound
	}
	return grant.Deadline, nil
}

// Expire cleans every unspent grant whose window or operation has ended.
func (r *FallbackDeadlineRevoker) Expire(tick int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, grant := range r.grants {
		if grant.State != GrantActive {
			continue
		}
		end, operationClosed := effectiveGrantEnd(grant)
		if tick < end {
			continue
		}
		if operationClosed {
			grant.State = GrantVoided
		} else {
			grant.State = GrantExpired
		}
		r.stats.Cleaned++
	}
}

// Snapshot serializes challenges, grant windows, operation deadlines and
// final-state marks.
func (r *FallbackDeadlineRevoker) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := revokerSnapshot{
		Version:      1,
		CodesPerUser: r.codesPerUser,
		GrantTicks:   r.grantTicks,
		Codes:        make(map[string]codeRecord, len(r.codes)),
		UserCodes:    make(map[string][]string, len(r.userCodes)),
		Challenges:   make(map[string]challengeRecord, len(r.challenges)),
		Sessions:     make(map[string]string, len(r.sessions)),
		Grants:       make(map[string]grantRecord, len(r.grants)),
		Stats:        r.stats,
	}
	for secret, code := range r.codes {
		snapshot.Codes[secret] = *code
	}
	for user, secrets := range r.userCodes {
		snapshot.UserCodes[user] = append([]string(nil), secrets...)
	}
	for id, challenge := range r.challenges {
		snapshot.Challenges[id] = *challenge
	}
	for sessionID, challengeID := range r.sessions {
		snapshot.Sessions[sessionID] = challengeID
	}
	for id, grant := range r.grants {
		snapshot.Grants[id] = *grant
	}
	return json.Marshal(snapshot)
}

func nonNegativeStats(stats RevokerStats) bool {
	return stats.CodesIssued >= 0 &&
		stats.CodesRedeemed >= 0 &&
		stats.CodesRevoked >= 0 &&
		stats.Challenges >= 0 &&
		stats.GrantsIssued >= 0 &&
		stats.GrantsConsumed >= 0 &&
		stats.GrantsCancelled >= 0 &&
		stats.DeniedCodeInvalid >= 0 &&
		stats.DeniedCodeUsed >= 0 &&
		stats.DeniedOperationClosed >= 0 &&
		stats.DeniedGrantConsumed >= 0 &&
		stats.DeniedGrantExpired >= 0 &&
		stats.DeniedMismatch >= 0 &&
		stats.Cleaned >= 0
}

func validCodeState(state string) bool {
	return state == CodeActive || state == CodeUsed || state == CodeRevoked
}

func validGrantState(state string) bool {
	return state == GrantActive || state == GrantConsumed || state == GrantExpired ||
		state == GrantCancelled || state == GrantVoided
}

func validateSnapshot(snapshot *revokerSnapshot) error {
	if snapshot == nil || snapshot.Version != 1 {
		return ErrInvalidSnapshot
	}
	if snapshot.CodesPerUser <= 0 || snapshot.GrantTicks <= 0 || !nonNegativeStats(snapshot.Stats) {
		return ErrInvalidSnapshot
	}
	if snapshot.Codes == nil || snapshot.UserCodes == nil || snapshot.Challenges == nil ||
		snapshot.Sessions == nil || snapshot.Grants == nil {
		return ErrInvalidSnapshot
	}

	for secret, code := range snapshot.Codes {
		if secret == "" || code.Secret != secret || !validCodeState(code.State) {
			return ErrInvalidSnapshot
		}
		switch code.State {
		case CodeActive, CodeRevoked:
			if code.GrantID != "" {
				return ErrInvalidSnapshot
			}
		case CodeUsed:
			if code.GrantID == "" {
				return ErrInvalidSnapshot
			}
			grant, exists := snapshot.Grants[code.GrantID]
			if !exists || grant.User != code.User {
				return ErrInvalidSnapshot
			}
		}
	}

	expectedUserCodes := make(map[string][]string)
	for _, code := range snapshot.Codes {
		expectedUserCodes[code.User] = append(expectedUserCodes[code.User], code.Secret)
	}
	for user, secrets := range snapshot.UserCodes {
		if len(secrets) != len(expectedUserCodes[user]) {
			return ErrInvalidSnapshot
		}
		seen := make(map[string]bool, len(secrets))
		for _, secret := range secrets {
			if seen[secret] {
				return ErrInvalidSnapshot
			}
			seen[secret] = true
			code, exists := snapshot.Codes[secret]
			if !exists || code.User != user {
				return ErrInvalidSnapshot
			}
		}
	}
	for user := range expectedUserCodes {
		if _, exists := snapshot.UserCodes[user]; !exists {
			return ErrInvalidSnapshot
		}
	}

	for id, challenge := range snapshot.Challenges {
		if id == "" || challenge.ID != id {
			return ErrInvalidSnapshot
		}
		if snapshot.Sessions[challenge.SessionID] != id {
			return ErrInvalidSnapshot
		}
	}
	for sessionID, challengeID := range snapshot.Sessions {
		challenge, exists := snapshot.Challenges[challengeID]
		if !exists || challenge.SessionID != sessionID {
			return ErrInvalidSnapshot
		}
	}

	for id, grant := range snapshot.Grants {
		if id == "" || grant.GrantID != id || !validGrantState(grant.State) {
			return ErrInvalidSnapshot
		}
		challenge, exists := snapshot.Challenges[grant.ChallengeID]
		if !exists ||
			challenge.SessionID != grant.SessionID ||
			challenge.User != grant.User ||
			challenge.Operation != grant.Operation ||
			challenge.Digest != grant.Digest ||
			challenge.Deadline != grant.OperationDeadline {
			return ErrInvalidSnapshot
		}
		if grant.Expires != grant.Issued+snapshot.GrantTicks {
			return ErrInvalidSnapshot
		}
		expectedDeadline := grant.Expires
		if grant.OperationDeadline < expectedDeadline {
			expectedDeadline = grant.OperationDeadline
		}
		if grant.Deadline != expectedDeadline {
			return ErrInvalidSnapshot
		}
	}

	for _, code := range snapshot.Codes {
		if code.State != CodeUsed {
			continue
		}
		grant, exists := snapshot.Grants[code.GrantID]
		if !exists || grant.User != code.User {
			return ErrInvalidSnapshot
		}
	}
	return nil
}

// Restore replaces the revoker state with the snapshot content.
func (r *FallbackDeadlineRevoker) Restore(data []byte) error {
	var snapshot revokerSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return ErrInvalidSnapshot
	}

	codes := make(map[string]*codeRecord, len(snapshot.Codes))
	for secret, code := range snapshot.Codes {
		record := code
		codes[secret] = &record
	}
	userCodes := make(map[string][]string, len(snapshot.UserCodes))
	for user, secrets := range snapshot.UserCodes {
		userCodes[user] = append([]string(nil), secrets...)
	}
	challenges := make(map[string]*challengeRecord, len(snapshot.Challenges))
	for id, challenge := range snapshot.Challenges {
		record := challenge
		challenges[id] = &record
	}
	sessions := make(map[string]string, len(snapshot.Sessions))
	for sessionID, challengeID := range snapshot.Sessions {
		sessions[sessionID] = challengeID
	}
	grants := make(map[string]*grantRecord, len(snapshot.Grants))
	for id, grant := range snapshot.Grants {
		record := grant
		grants[id] = &record
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.codesPerUser = snapshot.CodesPerUser
	r.grantTicks = snapshot.GrantTicks
	r.codes = codes
	r.userCodes = userCodes
	r.challenges = challenges
	r.sessions = sessions
	r.grants = grants
	r.stats = snapshot.Stats
	return nil
}

// Stats summarizes the counters held by the revoker.
func (r *FallbackDeadlineRevoker) Stats() RevokerStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}
