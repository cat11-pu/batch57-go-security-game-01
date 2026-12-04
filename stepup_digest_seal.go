package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrChallengeNotFound reports an unknown step-up challenge number or a
	// grant reference that was never issued.
	ErrChallengeNotFound = errors.New("step-up challenge not found")
	// ErrProofRejected reports an approval proof that does not match the digest
	// sealed at challenge time.
	ErrProofRejected = errors.New("step-up proof rejected")
	// ErrDigestMismatch reports a consumed payload whose canonical digest or key
	// fields differ from the sealed challenge.
	ErrDigestMismatch = errors.New("payload digest does not match the sealed challenge")
	// ErrGrantConsumed reports a grant that already reached a final state and
	// can no longer change.
	ErrGrantConsumed = errors.New("operation grant already concluded")
	// ErrGrantExpired reports a grant presented outside its validity window.
	ErrGrantExpired = errors.New("operation grant has expired")
	// ErrPayloadInvalid reports an empty payload or one missing key fields.
	ErrPayloadInvalid = errors.New("payload is empty or missing key fields")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid digest seal snapshot")
)

// Challenge states. A challenge starts pending and ends approved once; the
// digest sealed at creation never changes.
const (
	ChallengePending  = "pending"
	ChallengeApproved = "approved"
)

// Grant states. A grant starts pending and ends consumed, voided, cancelled or
// expired; final states never move back to pending.
const (
	GrantPending   = "pending"
	GrantConsumed  = "consumed"
	GrantVoided    = "voided"
	GrantCancelled = "cancelled"
	GrantExpired   = "expired"
)

// Key fields that every payload must carry.
const (
	FieldAmount = "amount"
	FieldPayee  = "payee"
)

// snapshotVersion is the snapshot format understood by Restore.
const snapshotVersion = 1

// Field is one named value inside a payload. Key identifies the field, Value
// carries the raw notation as written by the caller.
type Field struct {
	Key   string
	Value string
}

// Payload is the ordered set of fields presented for a step-up operation. The
// written order is not part of the payload meaning.
type Payload struct {
	Fields []Field
}

// Canonical is the normalized view of a sealed payload: fields sorted by key,
// values normalized, plus the digest that covers the operation and fields.
type Canonical struct {
	Operation string
	Fields    []Field
	Digest    string
}

// Challenge is one step-up challenge with its sealed digest.
type Challenge struct {
	ChallengeID string
	SessionID   string
	User        string
	Operation   string
	Digest      string
	State       string
	Created     int64
}

// Grant is the operation credential issued after a challenge is approved. It
// carries the sealed digest and operation and is consumable once.
type Grant struct {
	GrantID     string
	ChallengeID string
	SessionID   string
	User        string
	Operation   string
	Digest      string
	Issued      int64
	Deadline    int64
	State       string
}

// Stats summarizes challenges and grants held by one seal.
type Stats struct {
	Challenges int
	Approved   int
	Grants     int
	Pending    int
	Consumed   int
	Voided     int
	Cancelled  int
	Expired    int
}

// challengeRecord stores the returned challenge alongside the caller's raw
// field order, the sealed canonical view and the grant issued from it.
type challengeRecord struct {
	challenge Challenge
	raw       []Field
	canon     Canonical
	grantID   string
}

// grantRecord stores the returned grant DTO alongside the canonical payload it
// is bound to.
type grantRecord struct {
	grant Grant
	canon Canonical
}

// StepupDigestSeal seals a step-up payload digest at challenge time, issues
// grants bound to that digest and compares the digest again at consumption.
//
// All state is guarded by mu. Digest recomputation, field comparison and the
// terminal grant transition happen inside one locked critical section, so a
// failed comparison can never leave a grant usable.
type StepupDigestSeal struct {
	mu         sync.Mutex
	grantTicks int
	nextID     int64
	challenges map[string]*challengeRecord
	grants     map[string]*grantRecord
}

// NewStepupDigestSeal creates a seal whose grants stay valid for grantTicks
// logical ticks after approval.
func NewStepupDigestSeal(grantTicks int) *StepupDigestSeal {
	return &StepupDigestSeal{
		grantTicks: grantTicks,
		challenges: make(map[string]*challengeRecord),
		grants:     make(map[string]*grantRecord),
	}
}

// normalizeWhitespace collapses every run of whitespace to a single space and
// trims the ends, so written spacing is not part of the payload meaning.
func normalizeWhitespace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// canonicalDecimal renders a plain decimal notation in its semantic form:
// surrounding whitespace is already collapsed by the caller, a leading positive
// sign is dropped and redundant leading/trailing zeros are removed. It returns
// false when the value is not a single decimal number.
func canonicalDecimal(value string) (string, bool) {
	text := strings.TrimSpace(value)
	if text == "" {
		return "", false
	}
	sign := ""
	switch text[0] {
	case '+':
		text = text[1:]
	case '-':
		sign = "-"
		text = text[1:]
	}
	if text == "" {
		return "", false
	}
	intPart := text
	fracPart := ""
	if dot := strings.IndexByte(text, '.'); dot >= 0 {
		if strings.IndexByte(text[dot+1:], '.') >= 0 {
			return "", false
		}
		intPart = text[:dot]
		fracPart = text[dot+1:]
	}
	if intPart == "" && fracPart == "" {
		return "", false
	}
	for _, r := range intPart {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	for _, r := range fracPart {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	if intPart == "" {
		intPart = "0"
	}
	intPart = strings.TrimLeft(intPart, "0")
	if intPart == "" {
		intPart = "0"
	}
	fracPart = strings.TrimRight(fracPart, "0")
	if sign == "-" && intPart == "0" && fracPart == "" {
		sign = ""
	}
	if fracPart == "" {
		return sign + intPart, true
	}
	return sign + intPart + "." + fracPart, true
}

// normalizeFieldValue applies whitespace normalization and, for values written
// as decimal numbers, numeric normalization. Non-numeric values keep their
// whitespace-normalized text.
func normalizeFieldValue(raw string) string {
	text := normalizeWhitespace(raw)
	if numeric, ok := canonicalDecimal(text); ok {
		return numeric
	}
	return text
}

// canonicalize validates a payload, normalizes every field independently of
// its written order, sorts the fields by key and seals operation plus fields
// into one digest. Session and user are deliberately not covered.
func canonicalize(operation string, payload Payload) (Canonical, error) {
	if len(payload.Fields) == 0 {
		return Canonical{}, ErrPayloadInvalid
	}
	op := normalizeWhitespace(operation)
	if op == "" {
		return Canonical{}, ErrPayloadInvalid
	}
	fields := make([]Field, 0, len(payload.Fields))
	seen := make(map[string]struct{}, len(payload.Fields))
	hasAmount := false
	hasPayee := false
	for _, field := range payload.Fields {
		key := strings.TrimSpace(field.Key)
		if key == "" {
			return Canonical{}, ErrPayloadInvalid
		}
		if _, duplicate := seen[key]; duplicate {
			return Canonical{}, ErrPayloadInvalid
		}
		seen[key] = struct{}{}
		value := normalizeFieldValue(field.Value)
		switch key {
		case FieldAmount:
			if value != "" {
				hasAmount = true
			}
		case FieldPayee:
			if value != "" {
				hasPayee = true
			}
		}
		fields = append(fields, Field{Key: key, Value: value})
	}
	if !hasAmount || !hasPayee {
		return Canonical{}, ErrPayloadInvalid
	}
	sort.Slice(fields, func(i, j int) bool {
		return fields[i].Key < fields[j].Key
	})
	return Canonical{
		Operation: op,
		Fields:    fields,
		Digest:    sealDigest(op, fields),
	}, nil
}

// sealDigest hashes the canonical operation and sorted normalized fields. The
// input is a struct with an ordered slice, so encoding is deterministic and
// unambiguous regardless of caller field order.
func sealDigest(operation string, fields []Field) string {
	encoded, err := json.Marshal(struct {
		Operation string  `json:"operation"`
		Fields    []Field `json:"fields"`
	}{
		Operation: operation,
		Fields:    fields,
	})
	if err != nil {
		panic(fmt.Errorf("seal digest encoding failed: %w", err))
	}
	sum := sha256.Sum256(encoded)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// sameCanonical compares the recomputed canonical view against the sealed one:
// digest, operation and every sorted key/value field must all agree.
func sameCanonical(sealed, presented Canonical) bool {
	if sealed.Operation != presented.Operation || sealed.Digest != presented.Digest {
		return false
	}
	if len(sealed.Fields) != len(presented.Fields) {
		return false
	}
	for i := range sealed.Fields {
		if sealed.Fields[i] != presented.Fields[i] {
			return false
		}
	}
	return true
}

func cloneFields(fields []Field) []Field {
	if fields == nil {
		return nil
	}
	cloned := make([]Field, len(fields))
	copy(cloned, fields)
	return cloned
}

func cloneCanonical(canon Canonical) Canonical {
	canon.Fields = cloneFields(canon.Fields)
	return canon
}

// newID allocates a unique, stable identifier. The caller must hold mu.
func (s *StepupDigestSeal) newID(prefix string) string {
	s.nextID++
	return fmt.Sprintf("%s-%d", prefix, s.nextID)
}

// BeginChallenge validates the identity and payload, seals its canonical
// digest together with the operation and returns the pending challenge.
func (s *StepupDigestSeal) BeginChallenge(sessionID, user, operation string, payload Payload, tick int64) (Challenge, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(user) == "" {
		return Challenge{}, ErrPayloadInvalid
	}
	canon, err := canonicalize(operation, payload)
	if err != nil {
		return Challenge{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	challengeID := s.newID("ch")
	challenge := Challenge{
		ChallengeID: challengeID,
		SessionID:   sessionID,
		User:        user,
		Operation:   canon.Operation,
		Digest:      canon.Digest,
		State:       ChallengePending,
		Created:     tick,
	}
	s.challenges[challengeID] = &challengeRecord{
		challenge: challenge,
		raw:       cloneFields(payload.Fields),
		canon:     cloneCanonical(canon),
	}
	return challenge, nil
}

// Approve checks the proof against the sealed digest and issues a pending
// grant bound to that digest. A challenge that already carries a grant returns
// the same grant, so repeated approvals are idempotent.
func (s *StepupDigestSeal) Approve(challengeID, proof string, tick int64) (Grant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.challenges[challengeID]
	if !ok {
		return Grant{}, ErrChallengeNotFound
	}
	if subtle.ConstantTimeCompare([]byte(proof), []byte(record.challenge.Digest)) != 1 {
		return Grant{}, ErrProofRejected
	}
	if record.challenge.State == ChallengeApproved && record.grantID != "" {
		if existing, ok := s.grants[record.grantID]; ok {
			return existing.grant, nil
		}
	}

	grantID := s.newID("gr")
	grant := Grant{
		GrantID:     grantID,
		ChallengeID: challengeID,
		SessionID:   record.challenge.SessionID,
		User:        record.challenge.User,
		Operation:   record.canon.Operation,
		Digest:      record.canon.Digest,
		Issued:      tick,
		Deadline:    tick + int64(s.grantTicks),
		State:       GrantPending,
	}
	s.grants[grantID] = &grantRecord{
		grant: grant,
		canon: cloneCanonical(record.canon),
	}
	record.grantID = grantID
	record.challenge.State = ChallengeApproved
	return grant, nil
}

// Consume recomputes the canonical digest of the payload, compares it field by
// field with the grant's sealed canonical view and concludes the grant in one
// atomic step. A mismatch voids the grant permanently; every later submission
// then sees a final state and is rejected as ErrGrantConsumed.
func (s *StepupDigestSeal) Consume(grantID string, payload Payload, tick int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.grants[grantID]
	if !ok {
		return ErrChallengeNotFound
	}
	grant := &record.grant

	switch grant.State {
	case GrantConsumed, GrantVoided, GrantCancelled:
		return ErrGrantConsumed
	case GrantExpired:
		return ErrGrantExpired
	}

	if tick > grant.Deadline {
		grant.State = GrantExpired
		return ErrGrantExpired
	}

	presented, err := canonicalize(grant.Operation, payload)
	if err != nil || !sameCanonical(record.canon, presented) {
		grant.State = GrantVoided
		return ErrDigestMismatch
	}

	grant.State = GrantConsumed
	return nil
}

// PayloadOf reports the canonical payload and digest sealed for a challenge.
func (s *StepupDigestSeal) PayloadOf(challengeID string) (Canonical, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.challenges[challengeID]
	if !ok {
		return Canonical{}, ErrChallengeNotFound
	}
	return cloneCanonical(record.canon), nil
}

// Cancel concludes a pending grant without consuming it. Final states do not
// move; cancelling an already cancelled grant is a no-op.
func (s *StepupDigestSeal) Cancel(grantID string, tick int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.grants[grantID]
	if !ok {
		return ErrChallengeNotFound
	}
	switch record.grant.State {
	case GrantPending:
		record.grant.State = GrantCancelled
		return nil
	case GrantCancelled:
		return nil
	default:
		return ErrGrantConsumed
	}
}

// Expire marks every pending grant strictly past its validity window as
// expired. Grants at or before their deadline remain valid.
func (s *StepupDigestSeal) Expire(tick int64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, record := range s.grants {
		if record.grant.State == GrantPending && tick > record.grant.Deadline {
			record.grant.State = GrantExpired
		}
	}
}

// Stats summarizes challenges and grants by state.
func (s *StepupDigestSeal) Stats() Stats {
	s.mu.Lock()
	defer s.mu.Unlock()

	stats := Stats{Challenges: len(s.challenges), Grants: len(s.grants)}
	for _, record := range s.challenges {
		if record.challenge.State == ChallengeApproved {
			stats.Approved++
		}
	}
	for _, record := range s.grants {
		switch record.grant.State {
		case GrantPending:
			stats.Pending++
		case GrantConsumed:
			stats.Consumed++
		case GrantVoided:
			stats.Voided++
		case GrantCancelled:
			stats.Cancelled++
		case GrantExpired:
			stats.Expired++
		}
	}
	return stats
}

// snapshotFile is the serializable state of one seal. It carries the raw
// payload, the normalized canonical view with its digest and every grant
// state needed to preserve final conclusions across a restore.
type snapshotFile struct {
	Version    int                 `json:"version"`
	GrantTicks int                 `json:"grantTicks"`
	NextID     int64               `json:"nextID"`
	Challenges []snapshotChallenge `json:"challenges"`
	Grants     []snapshotGrant     `json:"grants"`
}

type snapshotChallenge struct {
	Challenge Challenge `json:"challenge"`
	Raw       []Field   `json:"raw"`
	Canon     Canonical `json:"canon"`
	GrantID   string    `json:"grantID"`
}

type snapshotGrant struct {
	Grant Grant     `json:"grant"`
	Canon Canonical `json:"canon"`
}

// Snapshot serializes challenges with their raw payload, canonical fields,
// digest and grant states.
func (s *StepupDigestSeal) Snapshot() ([]byte, error) {
	s.mu.Lock()
	snapshot := snapshotFile{
		Version:    snapshotVersion,
		GrantTicks: s.grantTicks,
		NextID:     s.nextID,
	}
	for _, record := range s.challenges {
		snapshot.Challenges = append(snapshot.Challenges, snapshotChallenge{
			Challenge: record.challenge,
			Raw:       cloneFields(record.raw),
			Canon:     cloneCanonical(record.canon),
			GrantID:   record.grantID,
		})
	}
	for _, record := range s.grants {
		snapshot.Grants = append(snapshot.Grants, snapshotGrant{
			Grant: record.grant,
			Canon: cloneCanonical(record.canon),
		})
	}
	s.mu.Unlock()

	sort.Slice(snapshot.Challenges, func(i, j int) bool {
		return snapshot.Challenges[i].Challenge.ChallengeID < snapshot.Challenges[j].Challenge.ChallengeID
	})
	sort.Slice(snapshot.Grants, func(i, j int) bool {
		return snapshot.Grants[i].Grant.GrantID < snapshot.Grants[j].Grant.GrantID
	})

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal seal snapshot: %w", err)
	}
	return data, nil
}

// Restore validates the snapshot and replaces the seal state atomically. Any
// malformed or internally inconsistent snapshot returns ErrInvalidSnapshot and
// leaves the live seal untouched. Recovered digests are recomputed from the
// saved raw payload and must match the saved canonical digest.
func (s *StepupDigestSeal) Restore(data []byte) error {
	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}

	challenges := make(map[string]*challengeRecord, len(snapshot.Challenges))
	for i := range snapshot.Challenges {
		item := snapshot.Challenges[i]
		challenge := item.Challenge
		if challenge.ChallengeID == "" || challenge.Operation == "" || challenge.Digest == "" {
			return ErrInvalidSnapshot
		}
		if challenge.State != ChallengePending && challenge.State != ChallengeApproved {
			return ErrInvalidSnapshot
		}
		if _, exists := challenges[challenge.ChallengeID]; exists {
			return ErrInvalidSnapshot
		}
		if challenge.State == ChallengePending && item.GrantID != "" {
			return ErrInvalidSnapshot
		}
		if challenge.State == ChallengeApproved && item.GrantID == "" {
			return ErrInvalidSnapshot
		}

		recomputed, err := canonicalize(challenge.Operation, Payload{Fields: item.Raw})
		if err != nil {
			return ErrInvalidSnapshot
		}
		if recomputed.Digest != challenge.Digest || recomputed.Digest != item.Canon.Digest {
			return ErrInvalidSnapshot
		}
		if !sameCanonical(item.Canon, recomputed) {
			return ErrInvalidSnapshot
		}

		challenges[challenge.ChallengeID] = &challengeRecord{
			challenge: challenge,
			raw:       cloneFields(item.Raw),
			canon:     cloneCanonical(item.Canon),
			grantID:   item.GrantID,
		}
	}

	grants := make(map[string]*grantRecord, len(snapshot.Grants))
	for i := range snapshot.Grants {
		item := snapshot.Grants[i]
		grant := item.Grant
		if grant.GrantID == "" || grant.ChallengeID == "" || grant.Operation == "" || grant.Digest == "" {
			return ErrInvalidSnapshot
		}
		switch grant.State {
		case GrantPending, GrantConsumed, GrantVoided, GrantCancelled, GrantExpired:
		default:
			return ErrInvalidSnapshot
		}
		if _, exists := grants[grant.GrantID]; exists {
			return ErrInvalidSnapshot
		}
		challengeRecord, ok := challenges[grant.ChallengeID]
		if !ok {
			return ErrInvalidSnapshot
		}
		if grant.Digest != challengeRecord.challenge.Digest || grant.Operation != challengeRecord.canon.Operation {
			return ErrInvalidSnapshot
		}
		if item.Canon.Digest != grant.Digest || !sameCanonical(item.Canon, challengeRecord.canon) {
			return ErrInvalidSnapshot
		}
		if challengeRecord.grantID != "" && challengeRecord.grantID != grant.GrantID {
			return ErrInvalidSnapshot
		}
		grants[grant.GrantID] = &grantRecord{
			grant: grant,
			canon: cloneCanonical(item.Canon),
		}
	}

	for _, record := range challenges {
		if record.challenge.State != ChallengeApproved {
			continue
		}
		grantRecord, ok := grants[record.grantID]
		if !ok || grantRecord.grant.ChallengeID != record.challenge.ChallengeID {
			return ErrInvalidSnapshot
		}
	}

	s.mu.Lock()
	s.challenges = challenges
	s.grants = grants
	s.grantTicks = snapshot.GrantTicks
	s.nextID = snapshot.NextID
	s.mu.Unlock()
	return nil
}
