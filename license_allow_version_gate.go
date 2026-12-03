package task

import "errors"

// errNotImplemented is returned by every entry point that still has to be
// written.
var errNotImplemented = errors.New("not implemented")

var (
	// ErrUnknownComponent reports a component identifier that was never
	// registered.
	ErrUnknownComponent = errors.New("unknown component identifier")
	// ErrUnknownLicense reports a license identifier that was never
	// registered.
	ErrUnknownLicense = errors.New("unknown license identifier")
	// ErrApproverRequired reports an allow decision without an approver.
	ErrApproverRequired = errors.New("an approver is required for an allow decision")
	// ErrPolicyVersionMismatch reports an allow decision issued for a policy
	// version other than the active one, or a blank policy version.
	ErrPolicyVersionMismatch = errors.New("policy version does not match the active policy")
	// ErrDuplicateAllow reports a second effective allow for the same license
	// under the same policy version.
	ErrDuplicateAllow = errors.New("an effective allow already exists for this license and policy version")
	// ErrNotAllowed reports a conclusion that cannot be granted: the component
	// holds no effective allow, or the allow to withdraw is not effective
	// under the active policy version.
	ErrNotAllowed = errors.New("conclusion is not allowed")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid gate snapshot")
)

// Allow record states. A record is effective for the policy version named in
// its PolicyVersion field until it is revoked; records issued under an earlier
// policy version are kept for audit only.
const (
	// AllowEffective is an allow record that still participates in the
	// adjudication of its own policy version.
	AllowEffective = "effective"
	// AllowRevoked is an allow record that was withdrawn.
	AllowRevoked = "revoked"
)

// Verdict status values.
const (
	// VerdictAllowed is a concludable component: assessed under the active
	// policy version with an effective allow.
	VerdictAllowed = "allowed"
	// VerdictBlocked is a component that cannot be concluded.
	VerdictBlocked = "blocked"
)

// AllowRecord is one license allow decision together with the policy version
// that issued it and the approver who signed it.
type AllowRecord struct {
	// License is the allowed license identifier.
	License string
	// Approver is the identity that signed the allow decision.
	Approver string
	// PolicyVersion is the policy version the decision was issued under.
	PolicyVersion string
	// Status is AllowEffective or AllowRevoked.
	Status string
}

// Verdict is the compliance conclusion of one component.
type Verdict struct {
	// ComponentID is the component the conclusion belongs to.
	ComponentID string
	// License is the license identifier considered by the latest assessment.
	License string
	// PolicyVersion is the policy version the conclusion was produced under.
	PolicyVersion string
	// Status is VerdictAllowed or VerdictBlocked.
	Status string
	// Assessed reports whether the component was assessed under the policy
	// version named above.
	Assessed bool
}

// GateStats summarizes one gate.
type GateStats struct {
	// PolicyVersion is the active policy version.
	PolicyVersion string
	// Known is the number of registered identifiers.
	Known int
	// Assessed is the number of components assessed under the active policy
	// version.
	Assessed int
	// Allowed is the number of components that currently hold a concludable
	// verdict.
	Allowed int
	// Blocked is the number of known components that currently are blocked.
	Blocked int
	// EffectiveAllows is the number of allow records effective under the
	// active policy version.
	EffectiveAllows int
	// RevokedAllows is the number of revoked allow records of the active
	// policy version.
	RevokedAllows int
	// SupersededAllows is the number of allow records kept only for audit from
	// earlier policy versions.
	SupersededAllows int
}

// GateState is the resumable content of a gate: the policy point, the audit
// list of allow records and the conclusions reached at that point.
type GateState struct {
	// PolicyVersion is the policy version of the snapshot.
	PolicyVersion string
	// Epoch counts policy version changes; a restore may not move it back.
	Epoch int
	// Known lists the registered identifiers.
	Known []string
	// Allows lists every allow record, including revoked and superseded ones.
	Allows []AllowRecord
	// Verdicts lists the conclusion of every known component.
	Verdicts []Verdict
}

// LicenseAllowVersionGate judges component compliance from license allow
// decisions that are bound to the policy version which issued them.
type LicenseAllowVersionGate struct {
	policyVersion string
	epoch         int
	known         map[string]struct{}
	allows        []AllowRecord
	assessed      map[string]string
	assessedEpoch map[string]int
}

// NewLicenseAllowVersionGate creates an empty gate with no active policy
// version.
func NewLicenseAllowVersionGate() *LicenseAllowVersionGate {
	return &LicenseAllowVersionGate{
		known:         map[string]struct{}{},
		assessed:      map[string]string{},
		assessedEpoch: map[string]int{},
	}
}

// RegisterKnown registers one identifier as known. Identifiers cover both
// components and license names. Registering the same identifier again is
// idempotent.
func (g *LicenseAllowVersionGate) RegisterKnown(id string) error {
	return errNotImplemented
}

// SetPolicyVersion makes v the active policy version. The first version bumps
// the policy epoch and retires every allow issued under an earlier version; a
// repeat of the same version is a no-op that does not bump the epoch or
// re-evaluate anything. A blank version is rejected and changes nothing.
func (g *LicenseAllowVersionGate) SetPolicyVersion(v string) error {
	return errNotImplemented
}

// Assess records that componentID was assessed against license under the
// active policy version. Both identifiers must be known; an unknown component
// returns ErrUnknownComponent and an unknown license returns ErrUnknownLicense.
// An assessment never by itself grants a conclusion: without an effective
// allow the component stays blocked.
func (g *LicenseAllowVersionGate) Assess(componentID, license string) error {
	return errNotImplemented
}

// Allow records an allow decision for license signed by approver under
// policyVersion. The approver must be non-blank (ErrApproverRequired), the
// license must be known (ErrUnknownLicense) and the version must be the active
// one (ErrPolicyVersionMismatch). Only one effective record may exist for one
// license under one policy version, so a duplicate returns ErrDuplicateAllow
// and the existing record is kept unchanged.
func (g *LicenseAllowVersionGate) Allow(license, approver, policyVersion string) error {
	return errNotImplemented
}

// Revoke withdraws the effective allow of license under the active policy
// version. A license without an effective allow in the active version returns
// ErrNotAllowed; revoking an already revoked record is idempotent and changes
// no other record.
func (g *LicenseAllowVersionGate) Revoke(license string) error {
	return errNotImplemented
}

// Reevaluate refreshes every recorded assessment under the active policy
// version. Only allow records of the active version are taken into account;
// records from earlier versions stay in the audit list and unknown identifiers
// stay blocked.
func (g *LicenseAllowVersionGate) Reevaluate() error {
	return errNotImplemented
}

// Verdict returns the conclusion of componentID. An unknown component returns
// ErrUnknownComponent. A component that is not assessed under the active policy
// version, or holds no effective allow, returns a blocked verdict together with
// ErrNotAllowed.
func (g *LicenseAllowVersionGate) Verdict(componentID string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// Pending returns the identifiers of the assessed components that have no
// concludable verdict yet, in ascending order.
func (g *LicenseAllowVersionGate) Pending() []string {
	return nil
}

// Snapshot copies the policy point, the audit list of allow records and the
// conclusions into a resumable state.
func (g *LicenseAllowVersionGate) Snapshot() (GateState, error) {
	return GateState{}, errNotImplemented
}

// Restore replaces the gate content with a snapshot. A state that cannot be
// restored returns ErrInvalidSnapshot and leaves the gate untouched; a restore
// may not move the policy epoch back.
func (g *LicenseAllowVersionGate) Restore(s GateState) error {
	return errNotImplemented
}

// Stats reports the counters of the gate.
func (g *LicenseAllowVersionGate) Stats() GateStats {
	return GateStats{}
}
