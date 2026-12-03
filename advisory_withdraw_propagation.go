package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// AdvisoryWithdrawPropagation keeps the advisory state graph together with the
// findings that reference each advisory, and propagates a withdraw to every
// referencing finding.
type AdvisoryWithdrawPropagation struct{}

// NewAdvisoryWithdrawPropagation creates an empty propagation graph.
func NewAdvisoryWithdrawPropagation() *AdvisoryWithdrawPropagation {
	return &AdvisoryWithdrawPropagation{}
}

// Publish puts an advisory into the published state at the given generation. A
// blank advisory number is rejected with ErrAdvisoryNotFound. For an advisory
// already known, only a strictly higher revision takes effect; a revision that
// is not higher returns ErrStaleRevision and leaves the advisory untouched.
func (p *AdvisoryWithdrawPropagation) Publish(id string, revision int) error {
	return errNotImplemented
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
	return errNotImplemented
}

// Link attaches a finding to a published advisory. A blank finding returns
// ErrFindingNotFound, a blank or unknown advisory returns ErrAdvisoryNotFound,
// an advisory that is not published returns ErrNotPublished and an active
// duplicate link returns ErrLinkExists.
func (p *AdvisoryWithdrawPropagation) Link(findingID, advisoryID string) error {
	return errNotImplemented
}

// Unlink drops the active link between one finding and one advisory while the
// link history stays stored. A blank or never registered finding returns
// ErrFindingNotFound, an unknown advisory returns ErrAdvisoryNotFound and a
// pair without an active link is a no-op.
func (p *AdvisoryWithdrawPropagation) Unlink(findingID, advisoryID string) error {
	return errNotImplemented
}

// Reevaluate reports the judgement of a finding: FindingLinked while at least
// one advisory it still links to is published, FindingPending when every
// advisory still linked was withdrawn, and FindingCleared when no active link
// remains. A blank or never registered finding returns ErrFindingNotFound; a
// withdrawn advisory must not turn the lookup into a not-found error.
func (p *AdvisoryWithdrawPropagation) Reevaluate(findingID string) (FindingState, error) {
	return "", errNotImplemented
}

// Status reports the state of one advisory. A blank or unknown number returns
// ErrAdvisoryNotFound.
func (p *AdvisoryWithdrawPropagation) Status(id string) (AdvisoryState, error) {
	return "", errNotImplemented
}

// Findings lists, in ascending number order, the findings that still link to
// the advisory, including the ones already waiting for a new judgement after a
// withdraw. An unknown advisory has no findings.
func (p *AdvisoryWithdrawPropagation) Findings(id string) []string {
	return nil
}

// Events returns the audit trail of one advisory ordered by time and then by
// sequence. An unknown advisory has no events.
func (p *AdvisoryWithdrawPropagation) Events(id string) []Event {
	return nil
}

// Nodes lists, in ascending order, every advisory number and every registered
// finding number kept by the graph, including withdrawn advisories and
// findings whose links were dropped.
func (p *AdvisoryWithdrawPropagation) Nodes() []string {
	return nil
}

// Edges lists the active advisory-to-finding links as {advisory, finding}
// pairs in ascending order.
func (p *AdvisoryWithdrawPropagation) Edges() [][2]string {
	return nil
}

// Snapshot serializes the advisory states, revisions, withdraw reasons and
// times, finding links and judgements of the graph.
func (p *AdvisoryWithdrawPropagation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the graph with the snapshot content. Data that cannot be
// read is rejected with ErrInvalidSnapshot and leaves the current state
// untouched.
func (p *AdvisoryWithdrawPropagation) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes advisories by state, findings by judgement, active links
// and audit events.
func (p *AdvisoryWithdrawPropagation) Stats() PropagationStats {
	return PropagationStats{}
}
