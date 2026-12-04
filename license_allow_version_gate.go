package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// errEmptyPolicyVersion is returned when a policy version is set to a blank
// value.
var errEmptyPolicyVersion = errors.New("policy version must not be empty")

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
	// mu serializes every operation. Each call holds it for its whole body and
	// Reevaluate holds it for the entire recompute pass, so concurrent queries
	// always observe a self-consistent state rather than a half-applied change.
	mu sync.Mutex

	policyVersion string
	epoch         int

	known map[string]struct{}

	// allows is the append-only audit trail of every allow decision. Records
	// are bound to the policy version that issued them and are never removed;
	// revocation flips the status of the matching current-version record.
	allows []AllowRecord

	// assessed maps a component id to the license its latest assessment used.
	assessed map[string]string
	// assessedEpoch is the policy epoch at which each assessment was
	// completed. An assessment is current only while its epoch equals the
	// gate epoch.
	assessedEpoch map[string]int
	// assessedVersion records the policy version string at assessment time so
	// blocked verdicts and snapshots can report the originating policy point.
	assessedVersion map[string]string
}

// NewLicenseAllowVersionGate creates an empty gate with no active policy
// version.
func NewLicenseAllowVersionGate() *LicenseAllowVersionGate {
	return &LicenseAllowVersionGate{
		known:           map[string]struct{}{},
		assessed:        map[string]string{},
		assessedEpoch:   map[string]int{},
		assessedVersion: map[string]string{},
	}
}

// RegisterKnown registers one identifier as known. Identifiers cover both
// components and license names. Registering the same identifier again is
// idempotent.
func (g *LicenseAllowVersionGate) RegisterKnown(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.known[id] = struct{}{}
	return nil
}

// SetPolicyVersion makes v the active policy version. The first version bumps
// the policy epoch and retires every allow issued under an earlier version; a
// repeat of the same version is a no-op that does not bump the epoch or
// re-evaluate anything. A blank version is rejected and changes nothing.
func (g *LicenseAllowVersionGate) SetPolicyVersion(v string) error {
	if v == "" {
		return errEmptyPolicyVersion
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	// Re-setting the active version is idempotent: no epoch bump and no
	// recomputation is triggered.
	if v == g.policyVersion {
		return nil
	}

	g.policyVersion = v
	g.epoch++
	return nil
}

// Assess records that componentID was assessed against license under the
// active policy version. Both identifiers must be known; an unknown component
// returns ErrUnknownComponent and an unknown license returns ErrUnknownLicense.
// An assessment never by itself grants a conclusion: without an effective
// allow the component stays blocked.
func (g *LicenseAllowVersionGate) Assess(componentID, license string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.isKnownLocked(componentID) {
		return ErrUnknownComponent
	}
	if !g.isKnownLocked(license) {
		return ErrUnknownLicense
	}

	g.assessed[componentID] = license
	g.assessedEpoch[componentID] = g.epoch
	g.assessedVersion[componentID] = g.policyVersion
	return nil
}

// Allow records an allow decision for license signed by approver under
// policyVersion. The approver must be non-blank (ErrApproverRequired), the
// license must be known (ErrUnknownLicense) and the version must be the active
// one (ErrPolicyVersionMismatch). Only one effective record may exist for one
// license under one policy version, so a duplicate returns ErrDuplicateAllow
// and the existing record is kept unchanged.
func (g *LicenseAllowVersionGate) Allow(license, approver, policyVersion string) error {
	approver = strings.TrimSpace(approver)
	if approver == "" {
		return ErrApproverRequired
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.isKnownLocked(license) {
		return ErrUnknownLicense
	}
	if policyVersion == "" || policyVersion != g.policyVersion {
		return ErrPolicyVersionMismatch
	}

	for i := range g.allows {
		record := &g.allows[i]
		if record.License == license &&
			record.PolicyVersion == g.policyVersion &&
			record.Status == AllowEffective {
			return ErrDuplicateAllow
		}
	}

	g.allows = append(g.allows, AllowRecord{
		License:       license,
		Approver:      approver,
		PolicyVersion: g.policyVersion,
		Status:        AllowEffective,
	})
	return nil
}

// Revoke withdraws the effective allow of license under the active policy
// version. A license without an effective allow in the active version returns
// ErrNotAllowed; revoking an already revoked record is idempotent and changes
// no other record.
func (g *LicenseAllowVersionGate) Revoke(license string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	hasRevokedCurrent := false
	for i := range g.allows {
		record := &g.allows[i]
		if record.License != license || record.PolicyVersion != g.policyVersion {
			continue
		}
		switch record.Status {
		case AllowEffective:
			record.Status = AllowRevoked
			return nil
		case AllowRevoked:
			hasRevokedCurrent = true
		}
	}

	// A current-version record that is already revoked makes the repeated
	// revocation idempotent. A license with no record under the active version
	// (including one only present under an older version) cannot be revoked.
	if hasRevokedCurrent {
		return nil
	}
	return ErrNotAllowed
}

// Reevaluate refreshes every recorded assessment under the active policy
// version. Allow records are grouped by the policy version that issued them;
// only the group matching the active version is adopted, while records from
// earlier versions stay in the audit list and unknown identifiers stay
// blocked. The pass is idempotent and runs as one locked recompute.
func (g *LicenseAllowVersionGate) Reevaluate() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	// Group the audit trail by issuing policy version. The active group is
	// the only one allowed to participate in adjudication; older groups are
	// retained for audit and statistics only.
	groups := make(map[string][]AllowRecord)
	for _, record := range g.allows {
		groups[record.PolicyVersion] = append(groups[record.PolicyVersion], record)
	}

	// Adopt the effective records of the active version. The write path
	// guarantees at most one effective record per license/version; the first
	// record wins defensively if an imported state ever contains extras.
	activeEffective := make(map[string]AllowRecord)
	for _, record := range groups[g.policyVersion] {
		if record.Status != AllowEffective {
			continue
		}
		if _, exists := activeEffective[record.License]; !exists {
			activeEffective[record.License] = record
		}
	}

	// Refresh every completed assessment onto the active policy point.
	// Assessments bound to unknown identifiers are never refreshed into a
	// conclusion: they remain blocked.
	for componentID, license := range g.assessed {
		if !g.isKnownLocked(componentID) || !g.isKnownLocked(license) {
			continue
		}
		g.assessedEpoch[componentID] = g.epoch
		g.assessedVersion[componentID] = g.policyVersion
	}

	// The adopted map is the version-isolated effective allow set of this
	// recompute. Verdict, Pending and Stats derive conclusions from the same
	// active-version records under the gate lock.
	return nil
}

// Verdict returns the conclusion of componentID. An unknown component returns
// ErrUnknownComponent. A component that is not assessed under the active policy
// version, or holds no effective allow, returns a blocked verdict together with
// ErrNotAllowed.
func (g *LicenseAllowVersionGate) Verdict(componentID string) (Verdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.isKnownLocked(componentID) {
		return Verdict{ComponentID: componentID, Status: VerdictBlocked}, ErrUnknownComponent
	}

	verdict := g.verdictLocked(componentID)
	if verdict.Status == VerdictAllowed {
		return verdict, nil
	}
	return verdict, ErrNotAllowed
}

// Pending returns the identifiers of the assessed components that have no
// concludable verdict yet, in ascending order.
func (g *LicenseAllowVersionGate) Pending() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	pending := make([]string, 0)
	for componentID := range g.assessed {
		if g.verdictLocked(componentID).Status != VerdictAllowed {
			pending = append(pending, componentID)
		}
	}
	sort.Strings(pending)
	return pending
}

// Snapshot copies the policy point, the audit list of allow records and the
// conclusions into a resumable state.
func (g *LicenseAllowVersionGate) Snapshot() (GateState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	known := make([]string, 0, len(g.known))
	for id := range g.known {
		known = append(known, id)
	}
	sort.Strings(known)

	allows := make([]AllowRecord, len(g.allows))
	copy(allows, g.allows)

	verdicts := make([]Verdict, 0, len(g.known))
	for _, id := range known {
		verdicts = append(verdicts, g.verdictLocked(id))
	}

	return GateState{
		PolicyVersion: g.policyVersion,
		Epoch:         g.epoch,
		Known:         known,
		Allows:        allows,
		Verdicts:      verdicts,
	}, nil
}

// Restore replaces the gate content with a snapshot. A state that cannot be
// restored returns ErrInvalidSnapshot and leaves the gate untouched; a restore
// may not move the policy epoch back.
func (g *LicenseAllowVersionGate) Restore(state GateState) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validateSnapshot(state, g.epoch); err != nil {
		return err
	}

	known := make(map[string]struct{}, len(state.Known))
	for _, id := range state.Known {
		known[id] = struct{}{}
	}

	allows := make([]AllowRecord, len(state.Allows))
	copy(allows, state.Allows)

	assessed := make(map[string]string)
	assessedEpoch := make(map[string]int)
	assessedVersion := make(map[string]string)
	for _, verdict := range state.Verdicts {
		// A verdict without a license carries no completed assessment step.
		if verdict.License == "" {
			continue
		}
		assessed[verdict.ComponentID] = verdict.License
		if verdict.Assessed {
			// The step completed under the snapshot's active policy point.
			assessedEpoch[verdict.ComponentID] = state.Epoch
			assessedVersion[verdict.ComponentID] = state.PolicyVersion
		} else {
			// The step predates the snapshot policy point and must stay stale
			// until a fresh Assess or Reevaluate.
			assessedEpoch[verdict.ComponentID] = state.Epoch - 1
			assessedVersion[verdict.ComponentID] = verdict.PolicyVersion
		}
	}

	// Commit the validated state as one atomic replacement.
	g.policyVersion = state.PolicyVersion
	g.epoch = state.Epoch
	g.known = known
	g.allows = allows
	g.assessed = assessed
	g.assessedEpoch = assessedEpoch
	g.assessedVersion = assessedVersion
	return nil
}

// Stats reports the counters of the gate.
func (g *LicenseAllowVersionGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GateStats{
		PolicyVersion: g.policyVersion,
		Known:         len(g.known),
	}

	for _, record := range g.allows {
		switch {
		case record.PolicyVersion == g.policyVersion && record.Status == AllowEffective:
			stats.EffectiveAllows++
		case record.PolicyVersion == g.policyVersion && record.Status == AllowRevoked:
			stats.RevokedAllows++
		default:
			// Records from earlier policy versions are audit-only and never
			// count as effective under the active version.
			stats.SupersededAllows++
		}
	}

	for componentID := range g.assessed {
		if g.assessedEpoch[componentID] == g.epoch {
			stats.Assessed++
		}
		if g.verdictLocked(componentID).Status == VerdictAllowed {
			stats.Allowed++
		} else {
			stats.Blocked++
		}
	}

	return stats
}

// isKnownLocked reports whether id was registered. The caller must hold the
// gate lock.
func (g *LicenseAllowVersionGate) isKnownLocked(id string) bool {
	_, ok := g.known[id]
	return ok
}

// verdictLocked computes the conclusion for a known component from the
// current policy point, the component's latest assessment and the effective
// allow set of the active policy version. The caller must hold the read or
// gate lock.
func (g *LicenseAllowVersionGate) verdictLocked(componentID string) Verdict {
	verdict := Verdict{ComponentID: componentID, Status: VerdictBlocked}

	license, hasAssessment := g.assessed[componentID]
	if hasAssessment {
		verdict.License = license
	}

	currentAssessment := hasAssessment && g.assessedEpoch[componentID] == g.epoch
	if currentAssessment {
		verdict.Assessed = true
		verdict.PolicyVersion = g.policyVersion
		if g.policyVersion != "" {
			if _, ok := g.effectiveAllowLocked(license); ok {
				verdict.Status = VerdictAllowed
			}
		}
		return verdict
	}

	if hasAssessment {
		// The assessment was completed under an earlier policy point and no
		// longer participates until the component is re-assessed or the gate
		// is recomputed.
		verdict.Assessed = false
		verdict.PolicyVersion = g.assessedVersion[componentID]
	}
	return verdict
}

// effectiveAllowLocked returns the effective allow record for license under
// the active policy version. The version isolation means records issued under
// older versions are never returned here. The caller must hold the read or
// gate lock.
func (g *LicenseAllowVersionGate) effectiveAllowLocked(license string) (AllowRecord, bool) {
	for i := range g.allows {
		record := &g.allows[i]
		if record.License == license &&
			record.PolicyVersion == g.policyVersion &&
			record.Status == AllowEffective {
			return *record, true
		}
	}
	return AllowRecord{}, false
}

// validateSnapshot checks that state is internally consistent and does not
// move the gate epoch backward. It never touches the receiver.
func validateSnapshot(state GateState, currentEpoch int) error {
	if state.PolicyVersion == "" || state.Epoch <= 0 {
		return ErrInvalidSnapshot
	}
	if state.Epoch < currentEpoch {
		return ErrInvalidSnapshot
	}

	known := make(map[string]struct{}, len(state.Known))
	for _, id := range state.Known {
		if id == "" {
			return ErrInvalidSnapshot
		}
		known[id] = struct{}{}
	}

	effectiveKeys := make(map[string]int)
	for _, record := range state.Allows {
		if record.License == "" || record.PolicyVersion == "" {
			return ErrInvalidSnapshot
		}
		if record.Status != AllowEffective && record.Status != AllowRevoked {
			return ErrInvalidSnapshot
		}
		if _, ok := known[record.License]; !ok {
			return ErrInvalidSnapshot
		}
		if record.Status == AllowEffective {
			key := record.License + "\x00" + record.PolicyVersion
			effectiveKeys[key]++
			if effectiveKeys[key] > 1 {
				// Two effective records for one license under one version would
				// break the single-effective-allow invariant.
				return ErrInvalidSnapshot
			}
		}
	}

	for _, verdict := range state.Verdicts {
		if verdict.ComponentID == "" {
			return ErrInvalidSnapshot
		}
		if _, ok := known[verdict.ComponentID]; !ok {
			return ErrInvalidSnapshot
		}
		if verdict.Status != VerdictAllowed && verdict.Status != VerdictBlocked {
			return ErrInvalidSnapshot
		}
		if verdict.License != "" {
			if _, ok := known[verdict.License]; !ok {
				return ErrInvalidSnapshot
			}
		}
		if verdict.Status == VerdictAllowed {
			if !verdict.Assessed || verdict.License == "" || verdict.PolicyVersion == "" {
				return ErrInvalidSnapshot
			}
			backed := false
			for _, record := range state.Allows {
				if record.License == verdict.License &&
					record.PolicyVersion == verdict.PolicyVersion &&
					record.Status == AllowEffective {
					backed = true
					break
				}
			}
			if !backed {
				return ErrInvalidSnapshot
			}
		}
	}

	return nil
}
