// Package task models the dialog route set of a SIP voice gateway: the proxy
// chain of a dialog is taken from its Record-Route header, ordered by the role
// of the local party, frozen once the dialog is confirmed and used to pick the
// next hop of in-dialog requests.
package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrRouteSetFrozen reports a build or a route change attempted after the
	// route set of the dialog was frozen.
	ErrRouteSetFrozen = errors.New("route set is frozen")
	// ErrBadRecordRoute reports a Record-Route item without a host, with a
	// truncated parameter or with a character that is not allowed in a host or
	// in a parameter.
	ErrBadRecordRoute = errors.New("invalid record-route entry")
	// ErrEmptyTarget reports an empty remote target.
	ErrEmptyTarget = errors.New("empty remote target")
	// ErrInvalidRole reports a role other than the two agreed values.
	ErrInvalidRole = errors.New("invalid dialog role")
	// ErrInvalidSnapshot reports snapshot data that does not describe a valid
	// route set.
	ErrInvalidSnapshot = errors.New("invalid route set snapshot")
)

// Dialog roles accepted by Build. The calling party stores the Record-Route
// entries in reverse order; the answering party keeps the order in which the
// entries arrived.
const (
	RoleUAC = "uac"
	RoleUAS = "uas"
)

// RouteEntry is one proxy of a dialog route set: the host, the parameters as
// they appeared on the header and whether the entry carries the lr parameter.
type RouteEntry struct {
	Host   string
	Params string
	Loose  bool
}

// Snapshot holds the role, the ordered entries, the frozen marker and the
// remote target of one dialog route set.
type Snapshot struct {
	Role    string
	Entries []RouteEntry
	Frozen  bool
	Target  string
}

// Stats summarizes one route set.
type Stats struct {
	Entries int
	Loose   int
	Strict  int
	Frozen  int
	Builds  int
}

// SipRouteSetBuilder builds the route set of one dialog from its Record-Route
// header, reports the next hop of in-dialog requests and keeps the frozen set
// for snapshot and restore.
type SipRouteSetBuilder struct{}

// NewSipRouteSetBuilder creates an empty builder.
func NewSipRouteSetBuilder() *SipRouteSetBuilder {
	return &SipRouteSetBuilder{}
}

// Build parses the Record-Route entries of one dialog, orders them by role,
// drops proxies that appear more than once, records the remote target and
// returns the stored route set. A build that fails validation leaves the
// current route set untouched.
func (b *SipRouteSetBuilder) Build(role string, recordRoute []string, remoteTarget string) ([]RouteEntry, error) {
	return nil, errNotImplemented
}

// NextHop reports the hop an in-dialog request is sent to for the given route
// set and remote target. Neither the caller's slice nor the stored route set
// is modified.
func (b *SipRouteSetBuilder) NextHop(routeSet []RouteEntry, target string) (string, error) {
	return "", errNotImplemented
}

// IsLoose reports whether the entry carries the lr parameter and may be used
// directly as the next hop.
func (b *SipRouteSetBuilder) IsLoose(entry RouteEntry) bool {
	return false
}

// Normalize parses record-route strings into entries, keeping their relative
// order and their original parameters, for comparison only.
func (b *SipRouteSetBuilder) Normalize(entries []string) ([]RouteEntry, error) {
	return nil, errNotImplemented
}

// Freeze marks the route set of the confirmed dialog as immutable.
func (b *SipRouteSetBuilder) Freeze() error {
	return errNotImplemented
}

// RouteSet returns a read-only copy of the stored route set.
func (b *SipRouteSetBuilder) RouteSet() []RouteEntry {
	return nil
}

// Entries returns the stored route set in header form.
func (b *SipRouteSetBuilder) Entries() []string {
	return nil
}

// Snapshot returns the role, the entries, the frozen marker and the remote
// target of the stored route set.
func (b *SipRouteSetBuilder) Snapshot() (Snapshot, error) {
	return Snapshot{}, errNotImplemented
}

// Restore replaces the stored route set with a snapshot. A snapshot that does
// not describe a valid route set is refused without touching the current one.
func (b *SipRouteSetBuilder) Restore(s Snapshot) error {
	return errNotImplemented
}

// Stats summarizes the stored route set and the number of builds performed.
func (b *SipRouteSetBuilder) Stats() Stats {
	return Stats{}
}
