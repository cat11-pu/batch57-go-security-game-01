package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrAliasConflict reports that an alias is already declared by another
	// advisory. The declaration is still recorded so that the conflict stays
	// visible from both sides.
	ErrAliasConflict = errors.New("alias is already declared by another advisory")
	// ErrAdvisoryNotFound reports a blank or unknown advisory identifier.
	ErrAdvisoryNotFound = errors.New("advisory not found")
	// ErrAliasBound reports an alias that is not bound to any advisory yet.
	ErrAliasBound = errors.New("alias is not bound to any advisory")
	// ErrSplitNotAllowed reports a request to separate an alias from its
	// merged group.
	ErrSplitNotAllowed = errors.New("alias split is not allowed")
	// ErrEmptyAlias reports a blank alias after trimming surrounding space.
	ErrEmptyAlias = errors.New("empty alias")
	// ErrMergeCycle reports a merge that would close a cycle between aliases
	// that already share a group.
	ErrMergeCycle = errors.New("merge would close a cycle")
	// ErrInvalidSnapshot reports snapshot data or a graph that cannot be
	// accepted without corrupting the stored alias graph.
	ErrInvalidSnapshot = errors.New("invalid advisory alias snapshot")
)

// AliasStats summarizes the advisories and aliases held by one union.
type AliasStats struct {
	// Advisories is the number of registered advisories.
	Advisories int
	// Aliases is the number of distinct normalised aliases.
	Aliases int
	// Groups is the number of alias groups that hold more than one alias.
	Groups int
	// Edges is the number of explicit merge edges.
	Edges int
	// Conflicts is the number of conflicting declarations recorded so far.
	Conflicts int
}

// AdvisoryAliasUnion keeps the alias graph of vulnerability advisories: every
// alias is one node of a union-find structure, merges link two groups under a
// deterministic representative, and conflicting declarations stay visible
// instead of overwriting each other.
type AdvisoryAliasUnion struct {
}

// NewAdvisoryAliasUnion creates an empty alias union.
func NewAdvisoryAliasUnion() *AdvisoryAliasUnion {
	return &AdvisoryAliasUnion{}
}

// AddAdvisory registers an advisory identifier. Registering the same
// identifier twice is idempotent.
func (u *AdvisoryAliasUnion) AddAdvisory(id string) error {
	return errNotImplemented
}

// AddAlias records that an advisory declares an alias. The alias is compared
// trimmed and lower-cased, while the original writing is kept for display.
func (u *AdvisoryAliasUnion) AddAlias(advisoryID, alias string) error {
	return errNotImplemented
}

// Merge joins the groups of two aliases and returns the representative alias
// of the merged group.
func (u *AdvisoryAliasUnion) Merge(a, b string) (string, error) {
	return "", errNotImplemented
}

// Find reports the representative alias of the group that holds alias.
func (u *AdvisoryAliasUnion) Find(alias string) (string, bool) {
	return "", false
}

// Aliases lists the aliases declared by one advisory.
func (u *AdvisoryAliasUnion) Aliases(id string) ([]string, error) {
	return nil, errNotImplemented
}

// Conflict lists the advisories that declared the alias.
func (u *AdvisoryAliasUnion) Conflict(alias string) ([]string, error) {
	return nil, errNotImplemented
}

// Split rejects every request to separate an alias from its group.
func (u *AdvisoryAliasUnion) Split(alias string) error {
	return errNotImplemented
}

// Validate checks the alias graph for structural consistency.
func (u *AdvisoryAliasUnion) Validate() error {
	return errNotImplemented
}

// Nodes lists every alias node in deterministic order.
func (u *AdvisoryAliasUnion) Nodes() []string {
	return nil
}

// Edges lists every explicit merge edge in deterministic order.
func (u *AdvisoryAliasUnion) Edges() [][2]string {
	return nil
}

// Snapshot serializes the nodes, edges and representative mapping.
func (u *AdvisoryAliasUnion) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the union state with the snapshot content.
func (u *AdvisoryAliasUnion) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes advisories, aliases, groups, edges and conflicts.
func (u *AdvisoryAliasUnion) Stats() AliasStats {
	return AliasStats{}
}
