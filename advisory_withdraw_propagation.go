package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrAdvisoryNotFound reports a blank advisory number or one that has never
	// been published.
	ErrAdvisoryNotFound = errors.New("advisory not found")
	// ErrStaleRevision reports a publish revision that is not higher than the
	// revision already in force for the advisory.
	ErrStaleRevision = errors.New("advisory revision is not newer than the current one")
	// ErrNotPublished reports an advisory that is not in the published state,
	// so it can neither be withdrawn nor take new links.
	ErrNotPublished = errors.New("advisory is not published")
	// ErrReasonRequired reports a withdraw reason that is empty or only blank.
	ErrReasonRequired = errors.New("withdraw reason is required")
	// ErrInvalidTime reports a withdraw time that is not positive.
	ErrInvalidTime = errors.New("withdraw time must be positive")
	// ErrFindingNotFound reports a blank finding number or one that was never
	// registered through a link.
	ErrFindingNotFound = errors.New("finding not found")
	// ErrLinkExists reports that the same finding already holds an active link
	// to the same advisory.
	ErrLinkExists = errors.New("finding is already linked to the advisory")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid propagation snapshot")
)

// AdvisoryState is the state of one advisory.
type AdvisoryState string

const (
	// AdvisoryDraft marks an advisory that has not been published yet.
	AdvisoryDraft AdvisoryState = "draft"
	// AdvisoryPublished marks an advisory whose current generation is in force
	// and whose links drive finding judgements.
	AdvisoryPublished AdvisoryState = "published"
	// AdvisoryWithdrawn marks an advisory that was pulled back. The advisory
	// stays stored together with the reason and time of the withdraw.
	AdvisoryWithdrawn AdvisoryState = "withdrawn"
)

// FindingState is the judgement state of one finding.
type FindingState string

const (
	// FindingLinked means at least one advisory the finding still links to is
	// published, so the finding follows that conclusion.
	FindingLinked FindingState = "linked"
	// FindingPending means every advisory the finding still links to was
	// withdrawn, so the finding waits for a new advisory or a manual outcome.
	FindingPending FindingState = "pending"
	// FindingCleared means the finding holds no active link any more; its link
	// history is kept.
	FindingCleared FindingState = "cleared"
)

// Event kinds recorded on the audit trail of an advisory.
const (
	EventPublished = "published"
	EventWithdrawn = "withdrawn"
)

// Event is one entry of the audit trail of an advisory. Seq orders events that
// share the same time.
type Event struct {
	AdvisoryID string `json:"advisory_id"`
	Kind       string `json:"kind"`
	Revision   int    `json:"revision"`
	Reason     string `json:"reason,omitempty"`
	At         int64  `json:"at,omitempty"`
	Seq        int64  `json:"seq"`
}

// PropagationStats summarizes the advisories, findings and links held by one
// propagation graph.
type PropagationStats struct {
	Advisories int
	Published  int
	Withdrawn  int
	Findings   int
	Linked     int
	Pending    int
	Cleared    int
	Links      int
	Events     int
}

type advisoryRecord struct {
	id          string
	state       AdvisoryState
	revision    int
	reason      string
	withdrawnAt int64
	events      []Event
}

type linkRecord struct {
	advisoryID string
	revision   int
	active     bool
}

type findingRecord struct {
	id      string
	pending bool
	links   []linkRecord
}

const snapshotVersion = 1

type propagationSnapshot struct {
	Version    int                `json:"version"`
	NextSeq    int64              `json:"next_seq"`
	Advisories []snapshotAdvisory `json:"advisories"`
	Findings   []snapshotFinding  `json:"findings"`
}

type snapshotAdvisory struct {
	ID          string        `json:"id"`
	State       AdvisoryState `json:"state"`
	Revision    int           `json:"revision"`
	Reason      string        `json:"reason,omitempty"`
	WithdrawnAt int64         `json:"withdrawn_at,omitempty"`
	Events      []Event       `json:"events,omitempty"`
}

type snapshotFinding struct {
	ID      string         `json:"id"`
	Pending bool           `json:"pending"`
	Links   []snapshotLink `json:"links,omitempty"`
}

type snapshotLink struct {
	AdvisoryID string `json:"advisory_id"`
	Revision   int    `json:"revision"`
	Active     bool   `json:"active"`
}

// AdvisoryWithdrawPropagation keeps the advisory state graph together with the
// findings that reference each advisory, and propagates a withdraw to every
// referencing finding.
type AdvisoryWithdrawPropagation struct {
	mu         sync.Mutex
	advisories map[string]*advisoryRecord
	findings   map[string]*findingRecord
	seq        int64
}

// NewAdvisoryWithdrawPropagation creates an empty propagation graph.
func NewAdvisoryWithdrawPropagation() *AdvisoryWithdrawPropagation {
	return &AdvisoryWithdrawPropagation{
		advisories: make(map[string]*advisoryRecord),
		findings:   make(map[string]*findingRecord),
	}
}

func blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func (p *AdvisoryWithdrawPropagation) nextSeq() int64 {
	p.seq++
	return p.seq
}

func (p *AdvisoryWithdrawPropagation) findingState(f *findingRecord) FindingState {
	if f.pending {
		return FindingPending
	}
	hasActiveLink := false
	for _, link := range f.links {
		if !link.active {
			continue
		}
		hasActiveLink = true
		if advisory := p.advisories[link.advisoryID]; advisory != nil && advisory.state == AdvisoryPublished {
			return FindingLinked
		}
	}
	if hasActiveLink {
		return FindingPending
	}
	return FindingCleared
}

func sortedEvents(events []Event) []Event {
	out := append([]Event(nil), events...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At < out[j].At
		}
		return out[i].Seq < out[j].Seq
	})
	return out
}

// Publish puts an advisory into the published state at the given generation. A
// blank advisory number is rejected with ErrAdvisoryNotFound. For an advisory
// already known, only a strictly higher revision takes effect; a revision that
// is not higher returns ErrStaleRevision and leaves the advisory untouched.
func (p *AdvisoryWithdrawPropagation) Publish(id string, revision int) error {
	if blank(id) {
		return ErrAdvisoryNotFound
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	advisory, ok := p.advisories[id]
	if ok && revision <= advisory.revision {
		return ErrStaleRevision
	}
	if !ok {
		advisory = &advisoryRecord{id: id}
		p.advisories[id] = advisory
	}

	advisory.state = AdvisoryPublished
	advisory.revision = revision
	advisory.reason = ""
	advisory.withdrawnAt = 0
	advisory.events = append(advisory.events, Event{
		AdvisoryID: id,
		Kind:       EventPublished,
		Revision:   revision,
		Seq:        p.nextSeq(),
	})
	return nil
}

// Withdraw pulls a published advisory back, keeps the reason and time of the
// withdraw and marks every finding that still references the advisory as
// waiting for a new judgement. A blank or unknown advisory returns
// ErrAdvisoryNotFound, an advisory that was never published returns
// ErrNotPublished, a blank reason returns ErrReasonRequired and a time that is
// not positive returns ErrInvalidTime without changing anything. Withdrawing
// an already withdrawn advisory is accepted and keeps the first reason, time
// and audit trail.
func (p *AdvisoryWithdrawPropagation) Withdraw(id, reason string, at int64) error {
	if blank(id) {
		return ErrAdvisoryNotFound
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	advisory, ok := p.advisories[id]
	if !ok {
		return ErrAdvisoryNotFound
	}
	if advisory.state == AdvisoryDraft {
		return ErrNotPublished
	}
	if blank(reason) {
		return ErrReasonRequired
	}
	if at <= 0 {
		return ErrInvalidTime
	}
	if advisory.state == AdvisoryWithdrawn {
		return nil
	}

	advisory.state = AdvisoryWithdrawn
	advisory.reason = reason
	advisory.withdrawnAt = at
	advisory.events = append(advisory.events, Event{
		AdvisoryID: id,
		Kind:       EventWithdrawn,
		Revision:   advisory.revision,
		Reason:     reason,
		At:         at,
		Seq:        p.nextSeq(),
	})

	for _, finding := range p.findings {
		for _, link := range finding.links {
			if link.active && link.advisoryID == id {
				finding.pending = true
				break
			}
		}
	}
	return nil
}

// Link attaches a finding to a published advisory. A blank finding returns
// ErrFindingNotFound, a blank or unknown advisory returns ErrAdvisoryNotFound,
// an advisory that is not published returns ErrNotPublished and an active
// duplicate link returns ErrLinkExists.
func (p *AdvisoryWithdrawPropagation) Link(findingID, advisoryID string) error {
	if blank(findingID) {
		return ErrFindingNotFound
	}
	if blank(advisoryID) {
		return ErrAdvisoryNotFound
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	advisory, ok := p.advisories[advisoryID]
	if !ok {
		return ErrAdvisoryNotFound
	}
	if advisory.state != AdvisoryPublished {
		return ErrNotPublished
	}

	finding, ok := p.findings[findingID]
	if !ok {
		finding = &findingRecord{id: findingID}
		p.findings[findingID] = finding
	}
	for _, link := range finding.links {
		if link.active && link.advisoryID == advisoryID {
			return ErrLinkExists
		}
	}

	finding.links = append(finding.links, linkRecord{
		advisoryID: advisoryID,
		revision:   advisory.revision,
		active:     true,
	})
	finding.pending = false
	return nil
}

// Unlink drops the active link between one finding and one advisory while the
// link history stays stored. A blank or never registered finding returns
// ErrFindingNotFound, an unknown advisory returns ErrAdvisoryNotFound and a
// pair without an active link is a no-op.
func (p *AdvisoryWithdrawPropagation) Unlink(findingID, advisoryID string) error {
	if blank(findingID) {
		return ErrFindingNotFound
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	finding, ok := p.findings[findingID]
	if !ok {
		return ErrFindingNotFound
	}
	if _, ok := p.advisories[advisoryID]; !ok {
		return ErrAdvisoryNotFound
	}

	for i := len(finding.links) - 1; i >= 0; i-- {
		if finding.links[i].active && finding.links[i].advisoryID == advisoryID {
			finding.links[i].active = false
			break
		}
	}
	return nil
}

// Reevaluate reports the judgement of a finding: FindingLinked while at least
// one advisory it still links to is published, FindingPending when every
// advisory still linked was withdrawn, and FindingCleared when no active link
// remains. A blank or never registered finding returns ErrFindingNotFound; a
// withdrawn advisory must not turn the lookup into a not-found error.
func (p *AdvisoryWithdrawPropagation) Reevaluate(findingID string) (FindingState, error) {
	if blank(findingID) {
		return "", ErrFindingNotFound
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	finding, ok := p.findings[findingID]
	if !ok {
		return "", ErrFindingNotFound
	}
	return p.findingState(finding), nil
}

// Status reports the state of one advisory. A blank or unknown number returns
// ErrAdvisoryNotFound.
func (p *AdvisoryWithdrawPropagation) Status(id string) (AdvisoryState, error) {
	if blank(id) {
		return "", ErrAdvisoryNotFound
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	advisory, ok := p.advisories[id]
	if !ok {
		return "", ErrAdvisoryNotFound
	}
	return advisory.state, nil
}

// Findings lists, in ascending number order, the findings that still link to
// the advisory, including the ones already waiting for a new judgement after a
// withdraw. An unknown advisory has no findings.
func (p *AdvisoryWithdrawPropagation) Findings(id string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.advisories[id]; !ok {
		return []string{}
	}

	findings := make([]string, 0)
	for findingID, finding := range p.findings {
		for _, link := range finding.links {
			if link.active && link.advisoryID == id {
				findings = append(findings, findingID)
				break
			}
		}
	}
	sort.Strings(findings)
	return findings
}

// Events returns the audit trail of one advisory ordered by time and then by
// sequence. An unknown advisory has no events.
func (p *AdvisoryWithdrawPropagation) Events(id string) []Event {
	p.mu.Lock()
	defer p.mu.Unlock()

	advisory, ok := p.advisories[id]
	if !ok {
		return []Event{}
	}
	return sortedEvents(advisory.events)
}

// Nodes lists, in ascending order, every advisory number and every registered
// finding number kept by the graph, including withdrawn advisories and
// findings whose links were dropped.
func (p *AdvisoryWithdrawPropagation) Nodes() []string {
	p.mu.Lock()
	defer p.mu.Unlock()

	nodes := make(map[string]struct{}, len(p.advisories)+len(p.findings))
	for id := range p.advisories {
		nodes[id] = struct{}{}
	}
	for id := range p.findings {
		nodes[id] = struct{}{}
	}
	out := make([]string, 0, len(nodes))
	for id := range nodes {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Edges lists the active advisory-to-finding links as {advisory, finding}
// pairs in ascending order.
func (p *AdvisoryWithdrawPropagation) Edges() [][2]string {
	p.mu.Lock()
	defer p.mu.Unlock()

	edges := make([][2]string, 0)
	for findingID, finding := range p.findings {
		for _, link := range finding.links {
			if link.active {
				edges = append(edges, [2]string{link.advisoryID, findingID})
			}
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i][0] != edges[j][0] {
			return edges[i][0] < edges[j][0]
		}
		return edges[i][1] < edges[j][1]
	})
	return edges
}

// Snapshot serializes the advisory states, revisions, withdraw reasons and
// times, finding links and judgements of the graph.
func (p *AdvisoryWithdrawPropagation) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	advisories := make([]snapshotAdvisory, 0, len(p.advisories))
	for _, advisory := range p.advisories {
		advisories = append(advisories, snapshotAdvisory{
			ID:          advisory.id,
			State:       advisory.state,
			Revision:    advisory.revision,
			Reason:      advisory.reason,
			WithdrawnAt: advisory.withdrawnAt,
			Events:      sortedEvents(advisory.events),
		})
	}
	sort.Slice(advisories, func(i, j int) bool {
		return advisories[i].ID < advisories[j].ID
	})

	findings := make([]snapshotFinding, 0, len(p.findings))
	for _, finding := range p.findings {
		links := make([]snapshotLink, 0, len(finding.links))
		for _, link := range finding.links {
			links = append(links, snapshotLink{
				AdvisoryID: link.advisoryID,
				Revision:   link.revision,
				Active:     link.active,
			})
		}
		findings = append(findings, snapshotFinding{
			ID:      finding.id,
			Pending: finding.pending,
			Links:   links,
		})
	}
	sort.Slice(findings, func(i, j int) bool {
		return findings[i].ID < findings[j].ID
	})

	return json.Marshal(propagationSnapshot{
		Version:    snapshotVersion,
		NextSeq:    p.seq + 1,
		Advisories: advisories,
		Findings:   findings,
	})
}

// Restore replaces the graph with the snapshot content. Data that cannot be
// read is rejected with ErrInvalidSnapshot and leaves the current state
// untouched.
func (p *AdvisoryWithdrawPropagation) Restore(data []byte) error {
	var snapshot propagationSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.NextSeq <= 0 {
		return ErrInvalidSnapshot
	}

	advisories := make(map[string]*advisoryRecord, len(snapshot.Advisories))
	maxSeq := int64(0)
	seenSeq := make(map[int64]struct{})
	for _, stored := range snapshot.Advisories {
		if blank(stored.ID) {
			return ErrInvalidSnapshot
		}
		if _, exists := advisories[stored.ID]; exists {
			return ErrInvalidSnapshot
		}
		switch stored.State {
		case AdvisoryDraft, AdvisoryPublished, AdvisoryWithdrawn:
		default:
			return ErrInvalidSnapshot
		}

		events := sortedEvents(stored.Events)
		for _, event := range events {
			if event.AdvisoryID != stored.ID || event.Seq <= 0 {
				return ErrInvalidSnapshot
			}
			if event.Kind != EventPublished && event.Kind != EventWithdrawn {
				return ErrInvalidSnapshot
			}
			if event.Kind == EventWithdrawn && (blank(event.Reason) || event.At <= 0) {
				return ErrInvalidSnapshot
			}
			if _, exists := seenSeq[event.Seq]; exists {
				return ErrInvalidSnapshot
			}
			seenSeq[event.Seq] = struct{}{}
			if event.Seq > maxSeq {
				maxSeq = event.Seq
			}
		}

		if stored.State == AdvisoryWithdrawn {
			if blank(stored.Reason) || stored.WithdrawnAt <= 0 {
				return ErrInvalidSnapshot
			}
			foundCurrentWithdraw := false
			for _, event := range events {
				if event.Kind == EventWithdrawn && event.Reason == stored.Reason && event.At == stored.WithdrawnAt {
					foundCurrentWithdraw = true
					break
				}
			}
			if !foundCurrentWithdraw {
				return ErrInvalidSnapshot
			}
		}

		advisories[stored.ID] = &advisoryRecord{
			id:          stored.ID,
			state:       stored.State,
			revision:    stored.Revision,
			reason:      stored.Reason,
			withdrawnAt: stored.WithdrawnAt,
			events:      events,
		}
	}

	findings := make(map[string]*findingRecord, len(snapshot.Findings))
	for _, stored := range snapshot.Findings {
		if blank(stored.ID) {
			return ErrInvalidSnapshot
		}
		if _, exists := findings[stored.ID]; exists {
			return ErrInvalidSnapshot
		}

		finding := &findingRecord{id: stored.ID, pending: stored.Pending}
		activeByAdvisory := make(map[string]struct{})
		hasActiveWithdrawn := false
		for _, storedLink := range stored.Links {
			advisory, exists := advisories[storedLink.AdvisoryID]
			if !exists {
				return ErrInvalidSnapshot
			}
			if storedLink.Active {
				if advisory.state == AdvisoryDraft {
					return ErrInvalidSnapshot
				}
				if _, exists := activeByAdvisory[storedLink.AdvisoryID]; exists {
					return ErrInvalidSnapshot
				}
				activeByAdvisory[storedLink.AdvisoryID] = struct{}{}
				if advisory.state == AdvisoryWithdrawn {
					hasActiveWithdrawn = true
				}
			}
			if storedLink.Revision > advisory.revision {
				return ErrInvalidSnapshot
			}
			finding.links = append(finding.links, linkRecord{
				advisoryID: storedLink.AdvisoryID,
				revision:   storedLink.Revision,
				active:     storedLink.Active,
			})
		}
		if hasActiveWithdrawn && !finding.pending {
			return ErrInvalidSnapshot
		}
		findings[stored.ID] = finding
	}

	if snapshot.NextSeq < maxSeq+1 {
		return ErrInvalidSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.advisories = advisories
	p.findings = findings
	p.seq = snapshot.NextSeq - 1
	return nil
}

// Stats summarizes advisories by state, findings by judgement, active links
// and audit events.
func (p *AdvisoryWithdrawPropagation) Stats() PropagationStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := PropagationStats{
		Advisories: len(p.advisories),
		Findings:   len(p.findings),
	}
	for _, advisory := range p.advisories {
		switch advisory.state {
		case AdvisoryPublished:
			stats.Published++
		case AdvisoryWithdrawn:
			stats.Withdrawn++
		}
		stats.Events += len(advisory.events)
	}
	for _, finding := range p.findings {
		switch p.findingState(finding) {
		case FindingLinked:
			stats.Linked++
		case FindingPending:
			stats.Pending++
		case FindingCleared:
			stats.Cleared++
		}
		for _, link := range finding.links {
			if link.active {
				stats.Links++
			}
		}
	}
	return stats
}
