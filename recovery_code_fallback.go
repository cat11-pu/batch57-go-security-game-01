package task

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
)

var (
	// ErrStateInvalid reports a configuration that can neither issue nor
	// redeem recovery codes, or a request that leaves a required field blank.
	ErrStateInvalid = errors.New("fallback state is invalid")
	// ErrCodeInvalid reports an unknown, revoked or lapsed recovery code, or a
	// redemption request that names no registered challenge.
	ErrCodeInvalid = errors.New("recovery code is invalid")
	// ErrCodeUsed reports a recovery code that has already been redeemed.
	ErrCodeUsed = errors.New("recovery code has already been redeemed")
	// ErrOperationNotAllowed reports an operation class outside the current
	// fallback whitelist.
	ErrOperationNotAllowed = errors.New("operation class is not allowed")
	// ErrClassMismatch reports a consume request whose class or digest does
	// not match the grant.
	ErrClassMismatch = errors.New("operation class or digest does not match the grant")
	// ErrGrantConsumed reports a grant that has already been consumed.
	ErrGrantConsumed = errors.New("grant has already been consumed")
	// ErrGrantExpired reports a grant past its validity ticks.
	ErrGrantExpired = errors.New("grant has expired")
	// ErrGrantNotFound reports a query for an unknown grant.
	ErrGrantNotFound = errors.New("grant not found")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid fallback snapshot")
)

// Grant states. A grant starts active and ends consumed or expired; final
// states never move back to active.
const (
	GrantActive   = "active"
	GrantConsumed = "consumed"
	GrantExpired  = "expired"
)

// Audit event kinds written by the fallback store.
const (
	EventFallbackIssued  = "fallback-issued"
	EventWhitelistDenied = "whitelist-denied"
	EventConsumeDenied   = "consume-denied"
)

// Code is one fallback recovery code handed to its user at issuance. The
// secret is only returned once; the store keeps a digest.
type Code struct {
	User   string
	Secret string
	Issued int64
}

// Grant is a fallback credential bound to one operation class and digest.
type Grant struct {
	GrantID     string
	ChallengeID string
	SessionID   string
	User        string
	Class       string
	Digest      string
	Fallback    bool
	Issued      int64
	Expires     int64
	State       string
}

// Event is one audit record. Events are append only and returned in
// occurrence order.
type Event struct {
	Seq       int
	Kind      string
	SessionID string
	User      string
	GrantID   string
	Class     string
	Digest    string
	Tick      int64
	Detail    string
}

// Stats summarizes fallback activity. SessionAuthorizations counts fallback
// consumptions that were treated as a session level authorization.
type Stats struct {
	CodesIssued           int
	CodesRedeemed         int
	GrantsIssued          int
	GrantsConsumed        int
	GrantsExpired         int
	Denied                int
	SessionAuthorizations int
}

// CodeState is the stored state of one recovery code.
type CodeState struct {
	User    string
	Digest  string
	Issued  int64
	Used    bool
	Revoked bool
	GrantID string
}

// ChallengeState is the last challenge registration of one session.
type ChallengeState struct {
	SessionID string
	User      string
	Operation string
	Digest    string
	Tick      int64
}

// Snapshot carries recovery code states, grant classes and fallback marks,
// challenge registrations and validity ticks for restore.
type Snapshot struct {
	Whitelist  []string
	Codes      []CodeState
	Grants     []Grant
	Challenges []ChallengeState
	Audit      []Event
	Stats      Stats
	NextCode   int64
	NextGrant  int64
	NextEvent  int
}

// RecoveryCodeFallback redeems fallback recovery codes, issues fallback grants
// limited to whitelisted operation classes and records audit events.
type RecoveryCodeFallback struct {
	mu sync.Mutex

	codesPerUser int
	grantTicks   int64
	classes      []string
	classSet     map[string]bool

	codeOrder []string
	codes     map[string]*CodeState
	userCodes map[string][]string

	grantOrder []string
	grants     map[string]*Grant

	challengeOrder []string
	challenges     map[string]*ChallengeState

	audit []Event
	stats Stats

	nextCode  int64
	nextGrant int64
	nextEvent int
}

// NewRecoveryCodeFallback creates a fallback store with a per-user code cap, a
// grant validity in logical ticks and the initial class whitelist.
func NewRecoveryCodeFallback(codesPerUser, grantTicks int, classes []string) *RecoveryCodeFallback {
	r := &RecoveryCodeFallback{
		codesPerUser: codesPerUser,
		grantTicks:   int64(grantTicks),
		classSet:     make(map[string]bool),
		codes:        make(map[string]*CodeState),
		userCodes:    make(map[string][]string),
		grants:       make(map[string]*Grant),
		challenges:   make(map[string]*ChallengeState),
		nextCode:     1,
		nextGrant:    1,
		nextEvent:    1,
	}
	for _, class := range classes {
		if class == "" || r.classSet[class] {
			continue
		}
		r.classSet[class] = true
		r.classes = append(r.classes, class)
	}
	return r
}

// AllowClass appends one operation class to the current whitelist.
func (r *RecoveryCodeFallback) AllowClass(class string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if class == "" {
		return ErrStateInvalid
	}
	if !r.classSet[class] {
		r.classSet[class] = true
		r.classes = append(r.classes, class)
	}
	return nil
}

// Issue creates up to codesPerUser recovery codes for the user.
func (r *RecoveryCodeFallback) Issue(user string, tick int64) ([]Code, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.configValid() || user == "" {
		return nil, ErrStateInvalid
	}

	codes := make([]Code, 0, r.codesPerUser)
	for i := 0; i < r.codesPerUser; i++ {
		secret, digest, err := r.newCode()
		if err != nil {
			return nil, err
		}
		state := &CodeState{User: user, Digest: digest, Issued: tick}
		r.codes[digest] = state
		r.codeOrder = append(r.codeOrder, digest)
		r.userCodes[user] = append(r.userCodes[user], digest)
		r.stats.CodesIssued++
		r.nextCode++
		codes = append(codes, Code{User: user, Secret: secret, Issued: tick})
	}

	r.enforceUserCap(user)
	return codes, nil
}

// BeginChallenge registers one session, user, operation class and digest.
func (r *RecoveryCodeFallback) BeginChallenge(sessionID, user, operation, digest string, tick int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if sessionID == "" || user == "" || operation == "" || digest == "" {
		return ErrStateInvalid
	}
	if _, exists := r.challenges[sessionID]; !exists {
		r.challengeOrder = append(r.challengeOrder, sessionID)
	}
	r.challenges[sessionID] = &ChallengeState{
		SessionID: sessionID,
		User:      user,
		Operation: operation,
		Digest:    digest,
		Tick:      tick,
	}
	return nil
}

// Redeem consumes one recovery code and issues a fallback grant in one step.
func (r *RecoveryCodeFallback) Redeem(challengeID, code string, tick int64) (Grant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.configValid() {
		return Grant{}, ErrStateInvalid
	}
	if challengeID == "" || code == "" {
		return Grant{}, ErrStateInvalid
	}

	challenge, ok := r.challenges[challengeID]
	if !ok {
		return Grant{}, ErrCodeInvalid
	}

	digest := digestSecret(code)
	state, ok := r.codes[digest]
	if !ok || state.User != challenge.User {
		return Grant{}, ErrCodeInvalid
	}
	if state.Used {
		return Grant{}, ErrCodeUsed
	}
	if state.Revoked {
		return Grant{}, ErrCodeInvalid
	}

	if !r.classSet[challenge.Operation] {
		r.deny(Event{
			SessionID: challenge.SessionID,
			User:      challenge.User,
			Class:     challenge.Operation,
			Digest:    challenge.Digest,
			Tick:      tick,
			Detail:    "recovery class is outside the fallback whitelist",
		}, EventWhitelistDenied)
		return Grant{}, ErrOperationNotAllowed
	}

	grantID := r.newGrantID()
	grant := &Grant{
		GrantID:     grantID,
		ChallengeID: challenge.SessionID,
		SessionID:   challenge.SessionID,
		User:        challenge.User,
		Class:       challenge.Operation,
		Digest:      challenge.Digest,
		Fallback:    true,
		Issued:      tick,
		Expires:     tick + r.grantTicks,
		State:       GrantActive,
	}

	state.Used = true
	state.GrantID = grantID
	r.grants[grantID] = grant
	r.grantOrder = append(r.grantOrder, grantID)
	r.stats.CodesRedeemed++
	r.stats.GrantsIssued++
	r.appendEvent(Event{
		Kind:      EventFallbackIssued,
		SessionID: grant.SessionID,
		User:      grant.User,
		GrantID:   grant.GrantID,
		Class:     grant.Class,
		Digest:    grant.Digest,
		Tick:      tick,
		Detail:    "fallback grant issued for one operation",
	})

	return *grant, nil
}

// Consume spends a fallback grant for one operation class and digest.
func (r *RecoveryCodeFallback) Consume(grantID, operation, digest string, tick int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !r.configValid() {
		return ErrStateInvalid
	}
	if grantID == "" || operation == "" || digest == "" {
		return ErrStateInvalid
	}

	grant, ok := r.grants[grantID]
	if !ok {
		return ErrGrantNotFound
	}
	switch grant.State {
	case GrantConsumed:
		return ErrGrantConsumed
	case GrantExpired:
		return ErrGrantExpired
	}

	if tick >= grant.Expires {
		grant.State = GrantExpired
		r.stats.GrantsExpired++
		return ErrGrantExpired
	}

	if !r.classSet[operation] {
		r.deny(Event{
			SessionID: grant.SessionID,
			User:      grant.User,
			GrantID:   grant.GrantID,
			Class:     operation,
			Digest:    digest,
			Tick:      tick,
			Detail:    "consumed class is outside the fallback whitelist",
		}, EventWhitelistDenied)
		return ErrOperationNotAllowed
	}
	if operation != grant.Class {
		r.deny(Event{
			SessionID: grant.SessionID,
			User:      grant.User,
			GrantID:   grant.GrantID,
			Class:     operation,
			Digest:    digest,
			Tick:      tick,
			Detail:    "operation class does not match the fallback grant",
		}, EventConsumeDenied)
		return ErrClassMismatch
	}

	digestMatches := digest == grant.Digest
	if challenge, ok := r.challenges[grant.ChallengeID]; ok {
		digestMatches = digestMatches && digest == challenge.Digest
	}
	if !digestMatches {
		r.deny(Event{
			SessionID: grant.SessionID,
			User:      grant.User,
			GrantID:   grant.GrantID,
			Class:     operation,
			Digest:    digest,
			Tick:      tick,
			Detail:    "operation digest does not match the challenge registration",
		}, EventConsumeDenied)
		return ErrClassMismatch
	}

	grant.State = GrantConsumed
	r.stats.GrantsConsumed++
	return nil
}

// ClassOf reports the operation class fixed for one grant.
func (r *RecoveryCodeFallback) ClassOf(grantID string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	grant, ok := r.grants[grantID]
	if !ok {
		return "", ErrGrantNotFound
	}
	return grant.Class, nil
}

// AuditTrail returns the audit events in occurrence order.
func (r *RecoveryCodeFallback) AuditTrail() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]Event, len(r.audit))
	copy(out, r.audit)
	return out
}

// Expire marks grants past their validity ticks as expired.
func (r *RecoveryCodeFallback) Expire(tick int64) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, grantID := range r.grantOrder {
		grant := r.grants[grantID]
		if grant == nil || grant.State != GrantActive {
			continue
		}
		if tick >= grant.Expires {
			grant.State = GrantExpired
			r.stats.GrantsExpired++
		}
	}
}

// Snapshot serializes the fallback state.
func (r *RecoveryCodeFallback) Snapshot() (Snapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	codes := make([]CodeState, 0, len(r.codeOrder))
	for _, digest := range r.codeOrder {
		if state := r.codes[digest]; state != nil {
			codes = append(codes, *state)
		}
	}
	grants := make([]Grant, 0, len(r.grantOrder))
	for _, grantID := range r.grantOrder {
		if grant := r.grants[grantID]; grant != nil {
			grants = append(grants, *grant)
		}
	}
	challenges := make([]ChallengeState, 0, len(r.challengeOrder))
	for _, sessionID := range r.challengeOrder {
		if challenge := r.challenges[sessionID]; challenge != nil {
			challenges = append(challenges, *challenge)
		}
	}
	whitelist := make([]string, len(r.classes))
	copy(whitelist, r.classes)
	audit := make([]Event, len(r.audit))
	copy(audit, r.audit)

	return Snapshot{
		Whitelist:  whitelist,
		Codes:      codes,
		Grants:     grants,
		Challenges: challenges,
		Audit:      audit,
		Stats:      r.stats,
		NextCode:   r.nextCode,
		NextGrant:  r.nextGrant,
		NextEvent:  r.nextEvent,
	}, nil
}

// Restore replaces the fallback state with the snapshot content.
func (r *RecoveryCodeFallback) Restore(snapshot Snapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := validateSnapshot(snapshot); err != nil {
		return ErrInvalidSnapshot
	}

	classes := append([]string(nil), snapshot.Whitelist...)
	classSet := make(map[string]bool, len(classes))
	for _, class := range classes {
		classSet[class] = true
	}

	codes := make(map[string]*CodeState, len(snapshot.Codes))
	codeOrder := make([]string, 0, len(snapshot.Codes))
	userCodes := make(map[string][]string)
	for _, state := range snapshot.Codes {
		state := state
		codes[state.Digest] = &state
		codeOrder = append(codeOrder, state.Digest)
		userCodes[state.User] = append(userCodes[state.User], state.Digest)
	}

	grants := make(map[string]*Grant, len(snapshot.Grants))
	grantOrder := make([]string, 0, len(snapshot.Grants))
	for _, grant := range snapshot.Grants {
		grant := grant
		grants[grant.GrantID] = &grant
		grantOrder = append(grantOrder, grant.GrantID)
	}

	challenges := make(map[string]*ChallengeState, len(snapshot.Challenges))
	challengeOrder := make([]string, 0, len(snapshot.Challenges))
	for _, challenge := range snapshot.Challenges {
		challenge := challenge
		challenges[challenge.SessionID] = &challenge
		challengeOrder = append(challengeOrder, challenge.SessionID)
	}

	audit := make([]Event, len(snapshot.Audit))
	copy(audit, snapshot.Audit)

	nextCode := snapshot.NextCode
	if nextCode < 1 {
		nextCode = 1
	}
	nextGrant := snapshot.NextGrant
	if nextGrant < 1 {
		nextGrant = 1
	}
	nextEvent := snapshot.NextEvent
	if nextEvent < len(audit)+1 {
		nextEvent = len(audit) + 1
	}

	r.classes = classes
	r.classSet = classSet
	r.codeOrder = codeOrder
	r.codes = codes
	r.userCodes = userCodes
	r.grantOrder = grantOrder
	r.grants = grants
	r.challengeOrder = challengeOrder
	r.challenges = challenges
	r.audit = audit
	r.stats = snapshot.Stats
	r.nextCode = nextCode
	r.nextGrant = nextGrant
	r.nextEvent = nextEvent
	return nil
}

// Stats summarizes the counters held by the fallback store.
func (r *RecoveryCodeFallback) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

func (r *RecoveryCodeFallback) configValid() bool {
	return r.codesPerUser >= 1 && r.grantTicks > 0 && len(r.classes) > 0
}

func (r *RecoveryCodeFallback) enforceUserCap(user string) {
	active := make([]string, 0, len(r.userCodes[user]))
	for _, digest := range r.userCodes[user] {
		state := r.codes[digest]
		if state != nil && !state.Used && !state.Revoked {
			active = append(active, digest)
		}
	}
	excess := len(active) - r.codesPerUser
	for i := 0; i < excess; i++ {
		r.codes[active[i]].Revoked = true
	}
}

func (r *RecoveryCodeFallback) newCode() (string, string, error) {
	for {
		var raw [32]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return "", "", err
		}
		secret := hex.EncodeToString(raw[:])
		digest := digestSecret(secret)
		if _, exists := r.codes[digest]; !exists {
			return secret, digest, nil
		}
	}
}

func (r *RecoveryCodeFallback) newGrantID() string {
	for {
		grantID := fmt.Sprintf("fallback-grant-%d", r.nextGrant)
		r.nextGrant++
		if _, exists := r.grants[grantID]; !exists {
			return grantID
		}
	}
}

func (r *RecoveryCodeFallback) deny(event Event, kind string) {
	event.Kind = kind
	r.appendEvent(event)
	r.stats.Denied++
}

func (r *RecoveryCodeFallback) appendEvent(event Event) {
	event.Seq = r.nextEvent
	r.nextEvent++
	r.audit = append(r.audit, event)
}

func digestSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func validateSnapshot(snapshot Snapshot) error {
	if len(snapshot.Whitelist) == 0 {
		return ErrInvalidSnapshot
	}
	whitelist := make(map[string]bool, len(snapshot.Whitelist))
	for _, class := range snapshot.Whitelist {
		if class == "" || whitelist[class] {
			return ErrInvalidSnapshot
		}
		whitelist[class] = true
	}

	if snapshot.Stats.CodesIssued < 0 ||
		snapshot.Stats.CodesRedeemed < 0 ||
		snapshot.Stats.GrantsIssued < 0 ||
		snapshot.Stats.GrantsConsumed < 0 ||
		snapshot.Stats.GrantsExpired < 0 ||
		snapshot.Stats.Denied < 0 ||
		snapshot.Stats.SessionAuthorizations != 0 {
		return ErrInvalidSnapshot
	}

	codes := make(map[string]CodeState, len(snapshot.Codes))
	usedGrantIDs := make(map[string]bool)
	usedCodes := 0
	for _, state := range snapshot.Codes {
		if state.User == "" || state.Digest == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := codes[state.Digest]; exists {
			return ErrInvalidSnapshot
		}
		if state.Used && state.Revoked {
			return ErrInvalidSnapshot
		}
		if state.Used {
			if state.GrantID == "" || usedGrantIDs[state.GrantID] {
				return ErrInvalidSnapshot
			}
			usedGrantIDs[state.GrantID] = true
			usedCodes++
		} else if state.GrantID != "" {
			return ErrInvalidSnapshot
		}
		codes[state.Digest] = state
	}

	grants := make(map[string]Grant, len(snapshot.Grants))
	consumed := 0
	expired := 0
	for _, grant := range snapshot.Grants {
		if grant.GrantID == "" || grant.ChallengeID == "" || grant.SessionID == "" ||
			grant.User == "" || grant.Class == "" || grant.Digest == "" {
			return ErrInvalidSnapshot
		}
		if !grant.Fallback || !whitelist[grant.Class] {
			return ErrInvalidSnapshot
		}
		if grant.Expires <= grant.Issued {
			return ErrInvalidSnapshot
		}
		if _, exists := grants[grant.GrantID]; exists {
			return ErrInvalidSnapshot
		}
		switch grant.State {
		case GrantActive:
		case GrantConsumed:
			consumed++
		case GrantExpired:
			expired++
		default:
			return ErrInvalidSnapshot
		}
		if !usedGrantIDs[grant.GrantID] {
			return ErrInvalidSnapshot
		}
		grants[grant.GrantID] = grant
	}
	for _, state := range snapshot.Codes {
		if !state.Used {
			continue
		}
		grant, exists := grants[state.GrantID]
		if !exists || grant.User != state.User {
			return ErrInvalidSnapshot
		}
	}

	challenges := make(map[string]bool, len(snapshot.Challenges))
	for _, challenge := range snapshot.Challenges {
		if challenge.SessionID == "" || challenge.User == "" ||
			challenge.Operation == "" || challenge.Digest == "" {
			return ErrInvalidSnapshot
		}
		if challenges[challenge.SessionID] {
			return ErrInvalidSnapshot
		}
		challenges[challenge.SessionID] = true
	}

	denied := 0
	for i, event := range snapshot.Audit {
		if event.Seq != i+1 || event.Kind == "" {
			return ErrInvalidSnapshot
		}
		if event.Kind == EventWhitelistDenied || event.Kind == EventConsumeDenied {
			denied++
		}
	}

	if snapshot.Stats.CodesIssued != len(snapshot.Codes) ||
		snapshot.Stats.CodesRedeemed != usedCodes ||
		snapshot.Stats.GrantsIssued != len(snapshot.Grants) ||
		snapshot.Stats.GrantsConsumed != consumed ||
		snapshot.Stats.GrantsExpired != expired ||
		snapshot.Stats.Denied != denied {
		return ErrInvalidSnapshot
	}
	if snapshot.NextCode < 0 || snapshot.NextGrant < 0 || snapshot.NextEvent < 0 {
		return ErrInvalidSnapshot
	}
	return nil
}
