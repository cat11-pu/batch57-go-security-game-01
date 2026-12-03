// Package task models the dialog route set of a SIP voice gateway: the proxy
// chain of a dialog is taken from its Record-Route header, ordered by the role
// of the local party, frozen once the dialog is confirmed and used to pick the
// next hop of in-dialog requests.
package task

import (
	"errors"
	"strings"
	"sync"
)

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
type SipRouteSetBuilder struct {
	mu      sync.RWMutex
	role    string
	entries []RouteEntry
	frozen  bool
	target  string
	builds  int
	audit   []string
}

// NewSipRouteSetBuilder creates an empty builder.
func NewSipRouteSetBuilder() *SipRouteSetBuilder {
	return &SipRouteSetBuilder{}
}

// validHost reports whether host is a non-empty host or host:port token made
// of characters allowed on a Record-Route header.
func validHost(host string) bool {
	if host == "" {
		return false
	}
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '-' || r == '_' || r == ':' || r == '[' || r == ']':
		default:
			return false
		}
	}
	return true
}

// validParamToken reports whether one parameter token is well formed: a
// non-empty name, optionally followed by a non-empty value, without
// whitespace or control characters.
func validParamToken(token string) bool {
	if token == "" {
		return false
	}
	name, value, hasValue := strings.Cut(token, "=")
	if name == "" || (hasValue && value == "") {
		return false
	}
	for _, r := range token {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	return true
}

// validParams reports whether a parameter string is well formed.
func validParams(params string) bool {
	if params == "" {
		return true
	}
	for _, token := range strings.Split(params, ";") {
		if !validParamToken(token) {
			return false
		}
	}
	return true
}

// isLooseParams reports whether the parameter string carries the lr parameter.
func isLooseParams(params string) bool {
	if params == "" {
		return false
	}
	for _, token := range strings.Split(params, ";") {
		name, _, _ := strings.Cut(token, "=")
		if name == "lr" {
			return true
		}
	}
	return false
}

// parseEntry splits one Record-Route item into host and parameters and
// validates both.
func parseEntry(raw string) (RouteEntry, error) {
	host, params, hasParams := strings.Cut(raw, ";")
	if !validHost(host) {
		return RouteEntry{}, ErrBadRecordRoute
	}
	if hasParams && !validParams(params) {
		return RouteEntry{}, ErrBadRecordRoute
	}
	return RouteEntry{Host: host, Params: params, Loose: isLooseParams(params)}, nil
}

// cloneEntries returns a copy of the entries so callers cannot mutate the
// stored route set.
func cloneEntries(entries []RouteEntry) []RouteEntry {
	out := make([]RouteEntry, len(entries))
	copy(out, entries)
	return out
}

// formatEntry renders one entry the way it appeared on the header.
func formatEntry(entry RouteEntry) string {
	if entry.Params == "" {
		return entry.Host
	}
	return entry.Host + ";" + entry.Params
}

// Build parses the Record-Route entries of one dialog, orders them by role,
// drops proxies that appear more than once, records the remote target and
// returns the stored route set. A build that fails validation leaves the
// current route set untouched.
func (b *SipRouteSetBuilder) Build(role string, recordRoute []string, remoteTarget string) ([]RouteEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.frozen {
		return nil, ErrRouteSetFrozen
	}
	if role != RoleUAC && role != RoleUAS {
		return nil, ErrInvalidRole
	}
	if remoteTarget == "" {
		return nil, ErrEmptyTarget
	}
	parsed := make([]RouteEntry, 0, len(recordRoute))
	seen := make(map[string]struct{}, len(recordRoute))
	for _, raw := range recordRoute {
		entry, err := parseEntry(raw)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[entry.Host]; dup {
			continue
		}
		seen[entry.Host] = struct{}{}
		parsed = append(parsed, entry)
	}
	if role == RoleUAC {
		for i, j := 0, len(parsed)-1; i < j; i, j = i+1, j-1 {
			parsed[i], parsed[j] = parsed[j], parsed[i]
		}
	}
	b.role = role
	b.entries = parsed
	b.target = remoteTarget
	b.builds++
	return cloneEntries(parsed), nil
}

// NextHop reports the hop an in-dialog request is sent to for the given route
// set and remote target. Neither the caller's slice nor the stored route set
// is modified.
func (b *SipRouteSetBuilder) NextHop(routeSet []RouteEntry, target string) (string, error) {
	if target == "" {
		return "", ErrEmptyTarget
	}
	hop := target
	for _, entry := range routeSet {
		if b.IsLoose(entry) {
			hop = entry.Host
			break
		}
	}
	b.mu.Lock()
	b.audit = append(b.audit, hop)
	b.mu.Unlock()
	return hop, nil
}

// IsLoose reports whether the entry carries the lr parameter and may be used
// directly as the next hop.
func (b *SipRouteSetBuilder) IsLoose(entry RouteEntry) bool {
	return isLooseParams(entry.Params)
}

// Normalize parses record-route strings into entries, keeping their relative
// order and their original parameters, for comparison only.
func (b *SipRouteSetBuilder) Normalize(entries []string) ([]RouteEntry, error) {
	out := make([]RouteEntry, 0, len(entries))
	for _, raw := range entries {
		entry, err := parseEntry(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, nil
}

// Freeze marks the route set of the confirmed dialog as immutable.
func (b *SipRouteSetBuilder) Freeze() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.frozen {
		return ErrRouteSetFrozen
	}
	b.frozen = true
	return nil
}

// RouteSet returns a read-only copy of the stored route set.
func (b *SipRouteSetBuilder) RouteSet() []RouteEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return cloneEntries(b.entries)
}

// Entries returns the stored route set in header form.
func (b *SipRouteSetBuilder) Entries() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]string, len(b.entries))
	for i, entry := range b.entries {
		out[i] = formatEntry(entry)
	}
	return out
}

// Snapshot returns the role, the entries, the frozen marker and the remote
// target of the stored route set.
func (b *SipRouteSetBuilder) Snapshot() (Snapshot, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.role == "" {
		return Snapshot{}, ErrInvalidSnapshot
	}
	return Snapshot{
		Role:    b.role,
		Entries: cloneEntries(b.entries),
		Frozen:  b.frozen,
		Target:  b.target,
	}, nil
}

// Restore replaces the stored route set with a snapshot. A snapshot that does
// not describe a valid route set is refused without touching the current one.
func (b *SipRouteSetBuilder) Restore(s Snapshot) error {
	if s.Role != RoleUAC && s.Role != RoleUAS {
		return ErrInvalidSnapshot
	}
	if s.Target == "" {
		return ErrInvalidSnapshot
	}
	entries := make([]RouteEntry, 0, len(s.Entries))
	seen := make(map[string]struct{}, len(s.Entries))
	for _, entry := range s.Entries {
		if !validHost(entry.Host) || !validParams(entry.Params) {
			return ErrInvalidSnapshot
		}
		if isLooseParams(entry.Params) != entry.Loose {
			return ErrInvalidSnapshot
		}
		if _, dup := seen[entry.Host]; dup {
			return ErrInvalidSnapshot
		}
		seen[entry.Host] = struct{}{}
		entries = append(entries, entry)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.role = s.Role
	b.entries = entries
	b.frozen = s.Frozen
	b.target = s.Target
	return nil
}

// Stats summarizes the stored route set and the number of builds performed.
func (b *SipRouteSetBuilder) Stats() Stats {
	b.mu.RLock()
	defer b.mu.RUnlock()
	stats := Stats{Entries: len(b.entries), Builds: b.builds}
	for _, entry := range b.entries {
		if entry.Loose {
			stats.Loose++
		} else {
			stats.Strict++
		}
	}
	if b.frozen {
		stats.Frozen = 1
	}
	return stats
}

// RefreshTarget updates only the remote target of the dialog without
// rebuilding the route set; it is allowed on a frozen route set.
func (b *SipRouteSetBuilder) RefreshTarget(remoteTarget string) error {
	if remoteTarget == "" {
		return ErrEmptyTarget
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.target = remoteTarget
	return nil
}

// Lookup returns the stored entry for host, or the zero value when the host
// is not part of the route set.
func (b *SipRouteSetBuilder) Lookup(host string) RouteEntry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, entry := range b.entries {
		if entry.Host == host {
			return entry
		}
	}
	return RouteEntry{}
}
