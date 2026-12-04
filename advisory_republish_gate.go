package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrDuplicateRepublish reports a first publish of an advisory number that
	// already exists, or a republish that a single withdrawal cycle does not
	// allow because it has already produced a revision.
	ErrDuplicateRepublish = errors.New("duplicate republish")
	// ErrReasonRequired reports a withdrawal or republish without a reason.
	ErrReasonRequired = errors.New("reason required")
	// ErrNotWithdrawn reports a republish or a finding binding that needs an
	// advisory in a published or republished state, not a withdrawn one.
	ErrNotWithdrawn = errors.New("advisory is not withdrawn")
	// ErrRevisionNotIncreasing reports a republish whose revision number does
	// not exceed the last revision that existed before the withdrawal.
	ErrRevisionNotIncreasing = errors.New("revision does not increase beyond the withdrawn revision")
	// ErrFindingUnverified reports an acceptance of a finding whose revision
	// has not passed verification.
	ErrFindingUnverified = errors.New("finding has not passed verification")
	// ErrFindingNotFound reports a finding that is not registered.
	ErrFindingNotFound = errors.New("finding not found")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid advisory gate snapshot")
	// ErrAdvisoryNotFound reports a blank or unknown advisory number.
	ErrAdvisoryNotFound = errors.New("advisory not found")
	// ErrAlreadyWithdrawn reports a withdrawal of an advisory that is already
	// withdrawn in the current cycle.
	ErrAlreadyWithdrawn = errors.New("advisory is already withdrawn")
	// ErrInvalidRevision reports a first publish whose revision is not one.
	ErrInvalidRevision = errors.New("invalid revision number")
	// ErrContentRequired reports an advisory revision without content.
	ErrContentRequired = errors.New("advisory content required")
	// ErrFindingConflict reports a finding that is already registered with a
	// different advisory.
	ErrFindingConflict = errors.New("finding is already bound to another advisory")
	// ErrBrokenHistory reports a revision chain with a gap, a repeated number
	// or a missing record.
	ErrBrokenHistory = errors.New("advisory revision history is broken")
	// ErrDanglingFinding reports a finding bound to a revision that is not in
	// the chain of its advisory.
	ErrDanglingFinding = errors.New("finding is bound to a revision outside the chain")
)

// Advisory states. An advisory is published, then withdrawn, then republished;
// a republished advisory may be withdrawn again to open the next cycle.
const (
	AdvisoryPublished   = "published"
	AdvisoryWithdrawn   = "withdrawn"
	AdvisoryRepublished = "republished"
)

// Finding states. A finding waits for re-judgement, goes through verification
// and becomes accepted only after that verification passed for the current
// revision; a republish sends every old finding back to the waiting state.
const (
	FindingPending   = "pending"
	FindingVerifying = "verifying"
	FindingAccepted  = "accepted"
)

// RevisionRecord is one entry of the revision chain of an advisory. Content is
// inherited from the first publish, WithdrawReason records why this revision
// was withdrawn and RepublishReason records why the revision was produced by a
// republish. Records are append only.
type RevisionRecord struct {
	Revision        int
	Content         string
	WithdrawReason  string
	RepublishReason string
}

// FindingView is the externally visible state of one finding. Revision is the
// revision the finding is currently bound to; zero means the finding waits to
// be bound again after a republish.
type FindingView struct {
	FindingID  string
	AdvisoryID string
	Revision   int
	State      string
}

// GateStats summarizes the advisories, revisions, withdrawal cycles and
// findings held by one gate.
type GateStats struct {
	Advisories  int
	Revisions   int
	Withdrawals int
	Findings    int
	Pending     int
	Verifying   int
	Accepted    int
}

// AdvisoryRepublishGate keeps advisory revisions and findings: a withdrawal
// closes the active revision, a republish opens a strictly higher revision and
// every old finding has to be bound to that revision and verified again before
// it becomes effective.
type AdvisoryRepublishGate struct {
	mu         sync.Mutex
	advisories map[string]*advisoryState
	findings   map[string]*findingState
}

type advisoryState struct {
	id          string
	status      string
	withdrawals int
	records     []RevisionRecord
}

type findingState struct {
	id         string
	advisoryID string
	revision   int
	status     string
}

const snapshotFormatVersion = 1

type snapshotPayload struct {
	Version    int                         `json:"version"`
	Advisories map[string]advisorySnapshot `json:"advisories"`
	Findings   map[string]findingSnapshot  `json:"findings"`
}

type advisorySnapshot struct {
	Status      string           `json:"status"`
	Withdrawals int              `json:"withdrawals"`
	Records     []RevisionRecord `json:"records"`
}

type findingSnapshot struct {
	FindingID  string `json:"finding_id"`
	AdvisoryID string `json:"advisory_id"`
	Revision   int    `json:"revision"`
	Status     string `json:"status"`
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// validateChain enforces the append-only numbering invariant: the chain must
// start at revision one and every following record be exactly one higher.
// Gaps (missing numbers) and repeated numbers both break the chain.
func validateChain(records []RevisionRecord) error {
	if len(records) == 0 {
		return ErrBrokenHistory
	}
	for index, record := range records {
		if record.Revision != index+1 {
			return ErrBrokenHistory
		}
		if isBlank(record.Content) {
			return ErrBrokenHistory
		}
	}
	return nil
}

func chainHasRevision(records []RevisionRecord, revision int) bool {
	for _, record := range records {
		if record.Revision == revision {
			return true
		}
	}
	return false
}

// NewAdvisoryRepublishGate creates an empty gate.
func NewAdvisoryRepublishGate() *AdvisoryRepublishGate {
	return &AdvisoryRepublishGate{
		advisories: make(map[string]*advisoryState),
		findings:   make(map[string]*findingState),
	}
}

// Publish records the first revision of an advisory number. A number can only
// be published once and its first revision number is one.
func (g *AdvisoryRepublishGate) Publish(id string, revision int, content string) error {
	if isBlank(id) {
		return ErrAdvisoryNotFound
	}
	if revision != 1 {
		return ErrInvalidRevision
	}
	if isBlank(content) {
		return ErrContentRequired
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.advisories[id]; exists {
		return ErrDuplicateRepublish
	}

	g.advisories[id] = &advisoryState{
		id:     id,
		status: AdvisoryPublished,
		records: []RevisionRecord{{
			Revision: revision,
			Content:  content,
		}},
	}
	return nil
}

// Withdraw closes the active revision of an advisory with a reason. Repeating
// the withdrawal inside one cycle is rejected and keeps the first reason.
func (g *AdvisoryRepublishGate) Withdraw(id, reason string) error {
	if isBlank(id) {
		return ErrAdvisoryNotFound
	}
	if isBlank(reason) {
		return ErrReasonRequired
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	advisory, exists := g.advisories[id]
	if !exists {
		return ErrAdvisoryNotFound
	}
	if advisory.status == AdvisoryWithdrawn {
		// The first withdrawal reason is authoritative and never overwritten.
		return ErrAlreadyWithdrawn
	}

	advisory.status = AdvisoryWithdrawn
	advisory.withdrawals++
	active := len(advisory.records) - 1
	advisory.records[active].WithdrawReason = reason
	return nil
}

// Republish opens the next revision of a withdrawn advisory with a reason. One
// withdrawal cycle allows exactly one republish.
func (g *AdvisoryRepublishGate) Republish(id string, revision int, reason string) error {
	if isBlank(id) {
		return ErrAdvisoryNotFound
	}
	if isBlank(reason) {
		return ErrReasonRequired
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	advisory, exists := g.advisories[id]
	if !exists {
		return ErrAdvisoryNotFound
	}

	switch advisory.status {
	case AdvisoryWithdrawn:
		// This cycle has not consumed its one republish yet.
	case AdvisoryRepublished:
		// One withdrawal cycle allows exactly one republish.
		return ErrDuplicateRepublish
	default:
		// Published (or any other active state) has no open withdrawal cycle.
		return ErrNotWithdrawn
	}

	lastRevision := advisory.records[len(advisory.records)-1].Revision
	if revision <= lastRevision {
		return ErrRevisionNotIncreasing
	}

	// Republish and takeover are one atomic critical section: append the new
	// revision and send every old finding of this advisory back to waiting
	// with no bound revision, so none of them silently carries over.
	advisory.records = append(advisory.records, RevisionRecord{
		Revision:        revision,
		Content:         advisory.records[0].Content,
		RepublishReason: reason,
	})
	advisory.status = AdvisoryRepublished

	for _, finding := range g.findings {
		if finding.advisoryID == id {
			finding.revision = 0
			finding.status = FindingPending
		}
	}
	return nil
}

// BindFinding binds a finding to the active revision of an advisory. A finding
// that is already bound to that revision is left unchanged.
func (g *AdvisoryRepublishGate) BindFinding(findingID, advisoryID string) error {
	if isBlank(advisoryID) {
		return ErrAdvisoryNotFound
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	advisory, exists := g.advisories[advisoryID]
	if !exists {
		return ErrAdvisoryNotFound
	}
	if advisory.status == AdvisoryWithdrawn {
		// The active revision of a withdrawn advisory is a closed revision.
		return ErrNotWithdrawn
	}

	activeRevision := advisory.records[len(advisory.records)-1].Revision

	if finding, registered := g.findings[findingID]; registered {
		if finding.advisoryID != advisoryID {
			return ErrFindingConflict
		}
		if finding.revision == activeRevision {
			// Same finding bound to the same revision: idempotent no-op.
			return nil
		}
		// Rebinding after a republish points the finding at the new revision
		// and restarts its judgement.
		finding.revision = activeRevision
		finding.status = FindingPending
		return nil
	}

	g.findings[findingID] = &findingState{
		id:         findingID,
		advisoryID: advisoryID,
		revision:   activeRevision,
		status:     FindingPending,
	}
	return nil
}

// Verify starts the verification of a finding against the revision it is
// bound to.
func (g *AdvisoryRepublishGate) Verify(findingID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	finding, exists := g.findings[findingID]
	if !exists {
		return ErrFindingNotFound
	}
	if finding.revision == 0 {
		// An old finding has not been explicitly bound to the new revision.
		return ErrFindingUnverified
	}
	finding.status = FindingVerifying
	return nil
}

// Accept makes a verified finding effective for its bound revision.
func (g *AdvisoryRepublishGate) Accept(findingID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	finding, exists := g.findings[findingID]
	if !exists {
		return ErrFindingNotFound
	}
	if finding.status != FindingVerifying {
		return ErrFindingUnverified
	}
	finding.status = FindingAccepted
	return nil
}

// Pending lists the findings that wait for re-judgement or are being verified,
// ordered by finding number.
func (g *AdvisoryRepublishGate) Pending() []FindingView {
	g.mu.Lock()
	defer g.mu.Unlock()

	views := make([]FindingView, 0, len(g.findings))
	for _, finding := range g.findings {
		if finding.status == FindingAccepted {
			continue
		}
		views = append(views, FindingView{
			FindingID:  finding.id,
			AdvisoryID: finding.advisoryID,
			Revision:   finding.revision,
			State:      finding.status,
		})
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].FindingID < views[j].FindingID
	})
	return views
}

// History returns the revision chain of an advisory in increasing revision
// order.
func (g *AdvisoryRepublishGate) History(id string) []RevisionRecord {
	g.mu.Lock()
	defer g.mu.Unlock()

	advisory, exists := g.advisories[id]
	if !exists {
		return nil
	}
	history := make([]RevisionRecord, len(advisory.records))
	copy(history, advisory.records)
	return history
}

// Validate checks the revision chain and the finding bindings of an advisory.
func (g *AdvisoryRepublishGate) Validate(id string) error {
	if isBlank(id) {
		return ErrAdvisoryNotFound
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	advisory, exists := g.advisories[id]
	if !exists {
		return ErrAdvisoryNotFound
	}
	if err := validateChain(advisory.records); err != nil {
		return err
	}
	for _, finding := range g.findings {
		if finding.advisoryID != id {
			continue
		}
		if finding.revision != 0 && !chainHasRevision(advisory.records, finding.revision) {
			return ErrDanglingFinding
		}
	}
	return nil
}

// Snapshot serializes advisories, revision chains, findings and verification
// progress.
func (g *AdvisoryRepublishGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Version:    snapshotFormatVersion,
		Advisories: make(map[string]advisorySnapshot, len(g.advisories)),
		Findings:   make(map[string]findingSnapshot, len(g.findings)),
	}
	for id, advisory := range g.advisories {
		records := make([]RevisionRecord, len(advisory.records))
		copy(records, advisory.records)
		payload.Advisories[id] = advisorySnapshot{
			Status:      advisory.status,
			Withdrawals: advisory.withdrawals,
			Records:     records,
		}
	}
	for id, finding := range g.findings {
		payload.Findings[id] = findingSnapshot{
			FindingID:  finding.id,
			AdvisoryID: finding.advisoryID,
			Revision:   finding.revision,
			Status:     finding.status,
		}
	}
	return json.Marshal(payload)
}

// Restore replaces the gate content with a valid snapshot and leaves the
// current content untouched when the snapshot is rejected.
func (g *AdvisoryRepublishGate) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if payload.Version != snapshotFormatVersion ||
		payload.Advisories == nil || payload.Findings == nil {
		return ErrInvalidSnapshot
	}

	advisories := make(map[string]*advisoryState, len(payload.Advisories))
	for id, snapshot := range payload.Advisories {
		if isBlank(id) {
			return ErrInvalidSnapshot
		}
		switch snapshot.Status {
		case AdvisoryPublished, AdvisoryWithdrawn, AdvisoryRepublished:
		default:
			return ErrInvalidSnapshot
		}
		if snapshot.Withdrawals < 0 || validateChain(snapshot.Records) != nil {
			return ErrInvalidSnapshot
		}
		advisories[id] = &advisoryState{
			id:          id,
			status:      snapshot.Status,
			withdrawals: snapshot.Withdrawals,
			records:     append([]RevisionRecord(nil), snapshot.Records...),
		}
	}

	findings := make(map[string]*findingState, len(payload.Findings))
	for id, snapshot := range payload.Findings {
		if isBlank(id) || snapshot.FindingID != id {
			return ErrInvalidSnapshot
		}
		switch snapshot.Status {
		case FindingPending, FindingVerifying, FindingAccepted:
		default:
			return ErrInvalidSnapshot
		}
		advisory, exists := advisories[snapshot.AdvisoryID]
		if !exists {
			return ErrInvalidSnapshot
		}
		if snapshot.Revision < 0 ||
			(snapshot.Revision != 0 && !chainHasRevision(advisory.records, snapshot.Revision)) {
			return ErrInvalidSnapshot
		}
		findings[id] = &findingState{
			id:         snapshot.FindingID,
			advisoryID: snapshot.AdvisoryID,
			revision:   snapshot.Revision,
			status:     snapshot.Status,
		}
	}

	// The payload is fully validated before the live state is touched, so a
	// rejected restore leaves the gate exactly as it was.
	g.mu.Lock()
	g.advisories = advisories
	g.findings = findings
	g.mu.Unlock()
	return nil
}

// Stats summarizes advisories, revisions, withdrawal cycles and findings.
func (g *AdvisoryRepublishGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GateStats{
		Advisories: len(g.advisories),
		Findings:   len(g.findings),
	}
	for _, advisory := range g.advisories {
		stats.Revisions += len(advisory.records)
		stats.Withdrawals += advisory.withdrawals
	}
	for _, finding := range g.findings {
		switch finding.status {
		case FindingPending:
			stats.Pending++
		case FindingVerifying:
			stats.Verifying++
		case FindingAccepted:
			stats.Accepted++
		}
	}
	return stats
}
