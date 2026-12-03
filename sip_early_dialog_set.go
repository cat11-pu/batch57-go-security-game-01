package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

var (
	// ErrDialogNotFound reports a dialog triple that has no record in the set.
	ErrDialogNotFound = errors.New("early dialog not found")
	// ErrDialogTerminated reports a dialog that already reached a final state
	// and therefore no longer accepts in-dialog signalling.
	ErrDialogTerminated = errors.New("early dialog is already concluded")
	// ErrDialogLimit reports that the number of live early dialogs reached the
	// ceiling fixed by the constructor.
	ErrDialogLimit = errors.New("early dialog limit reached")
	// ErrOutOfOrder reports a provisional response whose sequence number is
	// below the value already recorded for the dialog.
	ErrOutOfOrder = errors.New("provisional response out of order")
	// ErrInvalidIdentity reports a blank call identifier or tag.
	ErrInvalidIdentity = errors.New("invalid dialog identity")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid early dialog snapshot")
)

const (
	dialogReasonSelectedOther = "another branch was confirmed by a 2xx response"
	dialogReasonFinalNon2xx   = "call ended with a non-2xx final response"
	dialogReasonLocal         = "dialog terminated locally"

	snapshotVersion = 1
)

// DialogState is the stage of one early dialog branch.
type DialogState string

const (
	// DialogEarly is a branch that has only seen provisional responses.
	DialogEarly DialogState = "early"
	// DialogConfirmed is the branch selected by a 2xx final response.
	DialogConfirmed DialogState = "confirmed"
	// DialogTerminated is a branch that concluded without being selected.
	DialogTerminated DialogState = "terminated"
)

// DialogView is the observable state of one branch.
type DialogView struct {
	CallID      string
	LocalTag    string
	RemoteTag   string
	LocalCSeq   int
	RecordRoute []string
	State       DialogState
	Reason      string
}

// DialogStats summarizes the dialogs held by one set.
type DialogStats struct {
	Dialogs    int
	Confirmed  int
	Terminated int
	Rejected   int
}

type dialogIdentity struct {
	callID    string
	localTag  string
	remoteTag string
}

type callLegIdentity struct {
	callID   string
	localTag string
}

type dialogRecord struct {
	identity    dialogIdentity
	localCSeq   int
	recordRoute []string
	state       DialogState
	reason      string
}

type auditAction string

const (
	auditConfirmed  auditAction = "confirmed"
	auditTerminated auditAction = "terminated"
)

type auditEntry struct {
	Action    auditAction `json:"action"`
	CallID    string      `json:"call_id"`
	LocalTag  string      `json:"local_tag"`
	RemoteTag string      `json:"remote_tag"`
	Reason    string      `json:"reason,omitempty"`
}

// SipEarlyDialogSet groups the early dialogs of a call and keeps at most one
// confirmed branch per call.
type SipEarlyDialogSet struct {
	mu sync.RWMutex

	maxDialogs int
	dialogs    map[dialogIdentity]*dialogRecord
	byCall     map[string]map[dialogIdentity]*dialogRecord
	byCallLeg  map[callLegIdentity]map[dialogIdentity]*dialogRecord
	earlyCount int
	stats      DialogStats
	audit      []auditEntry
}

// NewSipEarlyDialogSet creates a set with a fixed ceiling on the number of
// live early dialogs.
func NewSipEarlyDialogSet(maxDialogs int) *SipEarlyDialogSet {
	return &SipEarlyDialogSet{
		maxDialogs: maxDialogs,
		dialogs:    make(map[dialogIdentity]*dialogRecord),
		byCall:     make(map[string]map[dialogIdentity]*dialogRecord),
		byCallLeg:  make(map[callLegIdentity]map[dialogIdentity]*dialogRecord),
	}
}

// OnProvisional records one provisional response for a branch. The first
// response of a triple opens an early dialog; later ones only refresh it.
func (s *SipEarlyDialogSet) OnProvisional(callID, localTag, remoteTag string, cseq int, recordRoute []string) error {
	if err := validateTriple(callID, localTag, remoteTag); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	identity := dialogIdentity{callID: callID, localTag: localTag, remoteTag: remoteTag}
	if record, ok := s.dialogs[identity]; ok {
		if record.state != DialogEarly {
			s.stats.Rejected++
			return ErrDialogTerminated
		}
		if cseq < record.localCSeq {
			s.stats.Rejected++
			return ErrOutOfOrder
		}
		record.localCSeq = cseq
		record.recordRoute = cloneStrings(recordRoute)
		return nil
	}

	if s.callHasConfirmedDialog(callID) {
		s.stats.Rejected++
		return ErrDialogTerminated
	}
	if s.earlyCount >= s.maxDialogs {
		s.stats.Rejected++
		return ErrDialogLimit
	}

	record := &dialogRecord{
		identity:    identity,
		localCSeq:   cseq,
		recordRoute: cloneStrings(recordRoute),
		state:       DialogEarly,
	}
	s.addRecord(record)
	s.earlyCount++
	s.stats.Dialogs++
	return nil
}

// OnFinal2xx confirms one branch and concludes every other early branch of
// the same call.
func (s *SipEarlyDialogSet) OnFinal2xx(callID, localTag, remoteTag string, cseq int) error {
	if err := validateTriple(callID, localTag, remoteTag); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	identity := dialogIdentity{callID: callID, localTag: localTag, remoteTag: remoteTag}
	record, ok := s.dialogs[identity]
	if !ok {
		s.stats.Rejected++
		return ErrDialogNotFound
	}

	switch record.state {
	case DialogConfirmed:
		return nil
	case DialogTerminated:
		s.stats.Rejected++
		return ErrDialogTerminated
	}

	record.state = DialogConfirmed
	record.reason = ""
	s.earlyCount--
	s.stats.Confirmed++
	s.appendAudit(auditEntry{
		Action:    auditConfirmed,
		CallID:    callID,
		LocalTag:  localTag,
		RemoteTag: remoteTag,
	})

	for _, other := range s.byCall[callID] {
		if other == record || other.state != DialogEarly {
			continue
		}
		other.state = DialogTerminated
		other.reason = dialogReasonSelectedOther
		s.earlyCount--
		s.stats.Terminated++
		s.appendAudit(auditEntry{
			Action:    auditTerminated,
			CallID:    other.identity.callID,
			LocalTag:  other.identity.localTag,
			RemoteTag: other.identity.remoteTag,
			Reason:    other.reason,
		})
	}
	return nil
}

// OnFinalNon2xx concludes the early branches of a call that ends without a
// 2xx final response.
func (s *SipEarlyDialogSet) OnFinalNon2xx(callID, localTag string, cseq int) error {
	if err := validatePair(callID, localTag); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	leg := callLegIdentity{callID: callID, localTag: localTag}
	records, ok := s.byCallLeg[leg]
	if !ok || len(records) == 0 {
		s.stats.Rejected++
		return ErrDialogNotFound
	}

	for _, record := range records {
		if record.state != DialogEarly {
			continue
		}
		record.state = DialogTerminated
		record.reason = dialogReasonFinalNon2xx
		s.earlyCount--
		s.stats.Terminated++
		s.appendAudit(auditEntry{
			Action:    auditTerminated,
			CallID:    callID,
			LocalTag:  localTag,
			RemoteTag: record.identity.remoteTag,
			Reason:    record.reason,
		})
	}
	return nil
}

// OnAck accepts an acknowledgement for the confirmed branch of a call.
func (s *SipEarlyDialogSet) OnAck(callID, localTag, remoteTag string, cseq int) error {
	if err := validateTriple(callID, localTag, remoteTag); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	identity := dialogIdentity{callID: callID, localTag: localTag, remoteTag: remoteTag}
	record, ok := s.dialogs[identity]
	if !ok || record.state == DialogEarly {
		s.stats.Rejected++
		return ErrDialogNotFound
	}
	if record.state == DialogTerminated {
		s.stats.Rejected++
		return ErrDialogTerminated
	}
	return nil
}

// Match reports one branch by its triple.
func (s *SipEarlyDialogSet) Match(callID, localTag, remoteTag string) (DialogView, error) {
	if err := validateTriple(callID, localTag, remoteTag); err != nil {
		return DialogView{}, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.dialogs[dialogIdentity{callID: callID, localTag: localTag, remoteTag: remoteTag}]
	if !ok {
		return DialogView{}, ErrDialogNotFound
	}
	return record.view(), nil
}

// Branches lists every branch of a call ordered by remote tag.
func (s *SipEarlyDialogSet) Branches(callID, localTag string) ([]DialogView, error) {
	if err := validatePair(callID, localTag); err != nil {
		return nil, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	records := s.byCallLeg[callLegIdentity{callID: callID, localTag: localTag}]
	if len(records) == 0 {
		return nil, ErrDialogNotFound
	}

	branches := make([]DialogView, 0, len(records))
	for _, record := range records {
		branches = append(branches, record.view())
	}
	sort.Slice(branches, func(i, j int) bool {
		return branches[i].RemoteTag < branches[j].RemoteTag
	})
	return branches, nil
}

// State reports the stage of one branch.
func (s *SipEarlyDialogSet) State(callID, localTag, remoteTag string) (DialogState, error) {
	if err := validateTriple(callID, localTag, remoteTag); err != nil {
		return "", err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	record, ok := s.dialogs[dialogIdentity{callID: callID, localTag: localTag, remoteTag: remoteTag}]
	if !ok {
		return "", ErrDialogNotFound
	}
	return record.state, nil
}

// Terminate concludes one branch locally.
func (s *SipEarlyDialogSet) Terminate(callID, localTag, remoteTag string) error {
	if err := validateTriple(callID, localTag, remoteTag); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	identity := dialogIdentity{callID: callID, localTag: localTag, remoteTag: remoteTag}
	record, ok := s.dialogs[identity]
	if !ok {
		s.stats.Rejected++
		return ErrDialogNotFound
	}
	if record.state == DialogConfirmed || record.state == DialogTerminated {
		return nil
	}

	record.state = DialogTerminated
	record.reason = dialogReasonLocal
	s.earlyCount--
	s.stats.Terminated++
	s.appendAudit(auditEntry{
		Action:    auditTerminated,
		CallID:    callID,
		LocalTag:  localTag,
		RemoteTag: remoteTag,
		Reason:    record.reason,
	})
	return nil
}

type storedDialog struct {
	CallID      string      `json:"call_id"`
	LocalTag    string      `json:"local_tag"`
	RemoteTag   string      `json:"remote_tag"`
	LocalCSeq   int         `json:"local_cseq"`
	RecordRoute []string    `json:"record_route"`
	State       DialogState `json:"state"`
	Reason      string      `json:"reason,omitempty"`
}

type storedSnapshot struct {
	Version int            `json:"version"`
	Dialogs []storedDialog `json:"dialogs"`
	Stats   DialogStats    `json:"stats"`
	Audit   []auditEntry   `json:"audit,omitempty"`
}

// Snapshot serializes every branch, route set, sequence number and counter.
func (s *SipEarlyDialogSet) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	identities := make([]dialogIdentity, 0, len(s.dialogs))
	for identity := range s.dialogs {
		identities = append(identities, identity)
	}
	sort.Slice(identities, func(i, j int) bool {
		left, right := identities[i], identities[j]
		if left.callID != right.callID {
			return left.callID < right.callID
		}
		if left.localTag != right.localTag {
			return left.localTag < right.localTag
		}
		return left.remoteTag < right.remoteTag
	})

	snapshot := storedSnapshot{
		Version: snapshotVersion,
		Dialogs: make([]storedDialog, 0, len(identities)),
		Stats:   s.stats,
		Audit:   append([]auditEntry(nil), s.audit...),
	}
	for _, identity := range identities {
		record := s.dialogs[identity]
		snapshot.Dialogs = append(snapshot.Dialogs, storedDialog{
			CallID:      identity.callID,
			LocalTag:    identity.localTag,
			RemoteTag:   identity.remoteTag,
			LocalCSeq:   record.localCSeq,
			RecordRoute: cloneStrings(record.recordRoute),
			State:       record.state,
			Reason:      record.reason,
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces the set contents with a snapshot.
func (s *SipEarlyDialogSet) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	dialogs, byCall, byCallLeg, earlyCount, err := buildSnapshotIndexes(snapshot)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.dialogs = dialogs
	s.byCall = byCall
	s.byCallLeg = byCallLeg
	s.earlyCount = earlyCount
	s.stats = snapshot.Stats
	s.audit = append([]auditEntry(nil), snapshot.Audit...)
	return nil
}

// Stats summarizes the set counters.
func (s *SipEarlyDialogSet) Stats() DialogStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stats
}

func validateTriple(callID, localTag, remoteTag string) error {
	if callID == "" || localTag == "" || remoteTag == "" {
		return ErrInvalidIdentity
	}
	return nil
}

func validatePair(callID, localTag string) error {
	if callID == "" || localTag == "" {
		return ErrInvalidIdentity
	}
	return nil
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func (s *SipEarlyDialogSet) addRecord(record *dialogRecord) {
	identity := record.identity
	s.dialogs[identity] = record

	calls := s.byCall[identity.callID]
	if calls == nil {
		calls = make(map[dialogIdentity]*dialogRecord)
		s.byCall[identity.callID] = calls
	}
	calls[identity] = record

	leg := callLegIdentity{callID: identity.callID, localTag: identity.localTag}
	legs := s.byCallLeg[leg]
	if legs == nil {
		legs = make(map[dialogIdentity]*dialogRecord)
		s.byCallLeg[leg] = legs
	}
	legs[identity] = record
}

func (s *SipEarlyDialogSet) callHasConfirmedDialog(callID string) bool {
	for _, record := range s.byCall[callID] {
		if record.state == DialogConfirmed {
			return true
		}
	}
	return false
}

func (s *SipEarlyDialogSet) appendAudit(entry auditEntry) {
	s.audit = append(s.audit, entry)
}

func (r *dialogRecord) view() DialogView {
	return DialogView{
		CallID:      r.identity.callID,
		LocalTag:    r.identity.localTag,
		RemoteTag:   r.identity.remoteTag,
		LocalCSeq:   r.localCSeq,
		RecordRoute: cloneStrings(r.recordRoute),
		State:       r.state,
		Reason:      r.reason,
	}
}

func decodeSnapshot(data []byte) (*storedSnapshot, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, ErrInvalidSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var snapshot storedSnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return nil, ErrInvalidSnapshot
	}
	if err := ensureEOF(decoder); err != nil {
		return nil, ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return nil, ErrInvalidSnapshot
	}
	return &snapshot, nil
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("multiple JSON values")
	}
	return err
}

func buildSnapshotIndexes(snapshot *storedSnapshot) (
	map[dialogIdentity]*dialogRecord,
	map[string]map[dialogIdentity]*dialogRecord,
	map[callLegIdentity]map[dialogIdentity]*dialogRecord,
	int,
	error,
) {
	if snapshot.Stats.Dialogs < 0 || snapshot.Stats.Confirmed < 0 ||
		snapshot.Stats.Terminated < 0 || snapshot.Stats.Rejected < 0 {
		return nil, nil, nil, 0, ErrInvalidSnapshot
	}
	if snapshot.Stats.Dialogs != len(snapshot.Dialogs) {
		return nil, nil, nil, 0, ErrInvalidSnapshot
	}

	dialogs := make(map[dialogIdentity]*dialogRecord, len(snapshot.Dialogs))
	byCall := make(map[string]map[dialogIdentity]*dialogRecord)
	byCallLeg := make(map[callLegIdentity]map[dialogIdentity]*dialogRecord)
	earlyCount := 0
	confirmedCount := 0
	terminatedCount := 0
	confirmedByCall := make(map[string]bool)

	for _, stored := range snapshot.Dialogs {
		if validateTriple(stored.CallID, stored.LocalTag, stored.RemoteTag) != nil {
			return nil, nil, nil, 0, ErrInvalidSnapshot
		}
		if !validStoredState(stored.State, stored.Reason) {
			return nil, nil, nil, 0, ErrInvalidSnapshot
		}

		identity := dialogIdentity{
			callID:    stored.CallID,
			localTag:  stored.LocalTag,
			remoteTag: stored.RemoteTag,
		}
		if _, exists := dialogs[identity]; exists {
			return nil, nil, nil, 0, ErrInvalidSnapshot
		}
		if stored.State == DialogConfirmed {
			if confirmedByCall[identity.callID] {
				return nil, nil, nil, 0, ErrInvalidSnapshot
			}
			confirmedByCall[identity.callID] = true
			confirmedCount++
		}

		record := &dialogRecord{
			identity:    identity,
			localCSeq:   stored.LocalCSeq,
			recordRoute: cloneStrings(stored.RecordRoute),
			state:       stored.State,
			reason:      stored.Reason,
		}
		dialogs[identity] = record

		calls := byCall[identity.callID]
		if calls == nil {
			calls = make(map[dialogIdentity]*dialogRecord)
			byCall[identity.callID] = calls
		}
		calls[identity] = record

		leg := callLegIdentity{callID: identity.callID, localTag: identity.localTag}
		legs := byCallLeg[leg]
		if legs == nil {
			legs = make(map[dialogIdentity]*dialogRecord)
			byCallLeg[leg] = legs
		}
		legs[identity] = record

		switch stored.State {
		case DialogEarly:
			earlyCount++
		case DialogTerminated:
			terminatedCount++
		}
	}

	if confirmedCount != snapshot.Stats.Confirmed || terminatedCount != snapshot.Stats.Terminated {
		return nil, nil, nil, 0, ErrInvalidSnapshot
	}
	if err := validateAudit(snapshot.Audit); err != nil {
		return nil, nil, nil, 0, ErrInvalidSnapshot
	}

	return dialogs, byCall, byCallLeg, earlyCount, nil
}

func validStoredState(state DialogState, reason string) bool {
	switch state {
	case DialogEarly:
		return reason == ""
	case DialogConfirmed:
		return reason == ""
	case DialogTerminated:
		return reason != ""
	default:
		return false
	}
}

func validateAudit(entries []auditEntry) error {
	for _, entry := range entries {
		if validateTriple(entry.CallID, entry.LocalTag, entry.RemoteTag) != nil {
			return ErrInvalidSnapshot
		}
		switch entry.Action {
		case auditConfirmed:
			if entry.Reason != "" {
				return ErrInvalidSnapshot
			}
		case auditTerminated:
			if entry.Reason == "" {
				return ErrInvalidSnapshot
			}
		default:
			return ErrInvalidSnapshot
		}
	}
	return nil
}
