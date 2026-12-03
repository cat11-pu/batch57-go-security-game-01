package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
}

// NewAdvisoryRepublishGate creates an empty gate.
func NewAdvisoryRepublishGate() *AdvisoryRepublishGate {
	return &AdvisoryRepublishGate{}
}

// Publish records the first revision of an advisory number. A number can only
// be published once and its first revision number is one.
func (g *AdvisoryRepublishGate) Publish(id string, revision int, content string) error {
	return errNotImplemented
}

// Withdraw closes the active revision of an advisory with a reason. Repeating
// the withdrawal inside one cycle is rejected and keeps the first reason.
func (g *AdvisoryRepublishGate) Withdraw(id, reason string) error {
	return errNotImplemented
}

// Republish opens the next revision of a withdrawn advisory with a reason. One
// withdrawal cycle allows exactly one republish.
func (g *AdvisoryRepublishGate) Republish(id string, revision int, reason string) error {
	return errNotImplemented
}

// BindFinding binds a finding to the active revision of an advisory. A finding
// that is already bound to that revision is left unchanged.
func (g *AdvisoryRepublishGate) BindFinding(findingID, advisoryID string) error {
	return errNotImplemented
}

// Verify starts the verification of a finding against the revision it is
// bound to.
func (g *AdvisoryRepublishGate) Verify(findingID string) error {
	return errNotImplemented
}

// Accept makes a verified finding effective for its bound revision.
func (g *AdvisoryRepublishGate) Accept(findingID string) error {
	return errNotImplemented
}

// Pending lists the findings that wait for re-judgement or are being verified,
// ordered by finding number.
func (g *AdvisoryRepublishGate) Pending() []FindingView {
	return nil
}

// History returns the revision chain of an advisory in increasing revision
// order.
func (g *AdvisoryRepublishGate) History(id string) []RevisionRecord {
	return nil
}

// Validate checks the revision chain and the finding bindings of an advisory.
func (g *AdvisoryRepublishGate) Validate(id string) error {
	return errNotImplemented
}

// Snapshot serializes advisories, revision chains, findings and verification
// progress.
func (g *AdvisoryRepublishGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the gate content with a valid snapshot and leaves the
// current content untouched when the snapshot is rejected.
func (g *AdvisoryRepublishGate) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes advisories, revisions, withdrawal cycles and findings.
func (g *AdvisoryRepublishGate) Stats() GateStats {
	return GateStats{}
}
