package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrBadExpression reports an expression that is not a well formed
	// license expression, or a component identifier that cannot be used.
	ErrBadExpression = errors.New("invalid license expression")
	// ErrDepthExceeded reports an expression nested deeper than the limit the
	// resolver was created with.
	ErrDepthExceeded = errors.New("license expression exceeds the depth limit")
	// ErrNodeBudget reports an expression with more nodes than the budget the
	// resolver was created with.
	ErrNodeBudget = errors.New("license expression exceeds the node budget")
	// ErrNoAllowedBranch reports that the policy leaves the expression with
	// no usable branch, so no obligation set can be concluded.
	ErrNoAllowedBranch = errors.New("no branch is allowed by the policy")
	// ErrUnknownComponent reports a component identifier that was never
	// registered.
	ErrUnknownComponent = errors.New("unknown component")
	// ErrCycle reports a dependency graph that contains a cycle.
	ErrCycle = errors.New("dependency graph contains a cycle")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid resolver snapshot")
	// ErrPolicyEmpty reports a policy whose allow and deny sets are both
	// empty.
	ErrPolicyEmpty = errors.New("policy is empty")
)

// Node kinds reported by Explain.
const (
	NodeLicense = "license"
	NodeAnd     = "and"
	NodeOr      = "or"
)

// Reasons recorded for a branch that an OR node did not take.
const (
	ReasonDenied     = "denied by policy"
	ReasonNotAllowed = "not allowed by policy"
	ReasonUnknown    = "unknown license"
	ReasonNoBranch   = "no allowed branch"
)

// Edge is one dependency edge: Parent depends on Child.
type Edge struct {
	Parent string
	Child  string
}

// Resolution is the concluded obligation set of one component.
type Resolution struct {
	Component   string
	Expression  string
	Obligations []string
	Selected    []string
}

// NodeRecord is the branch decision taken at one node of an expression.
type NodeRecord struct {
	Node        string
	Kind        string
	Selected    string
	Rejected    []string
	Reasons     []string
	Obligations []string
}

// Explanation is the per-node selection record of one component.
type Explanation struct {
	Component   string
	Expression  string
	Obligations []string
	Nodes       []NodeRecord
}

// LicenseOrBranchResolver parses license expressions into AND/OR trees,
// chooses branches under one policy and merges the obligations of a component
// and its dependencies into one concluded set.
type LicenseOrBranchResolver struct {
	maxDepth int
	maxNodes int
}

// NewLicenseOrBranchResolver creates a resolver whose expressions may nest at
// most maxDepth levels and contain at most maxNodes nodes.
func NewLicenseOrBranchResolver(maxDepth, maxNodes int) *LicenseOrBranchResolver {
	return &LicenseOrBranchResolver{maxDepth: maxDepth, maxNodes: maxNodes}
}

// AddComponent registers one component with its license expression. A
// duplicate identifier is rejected and the original expression is kept.
func (r *LicenseOrBranchResolver) AddComponent(id, expression string) error {
	return errNotImplemented
}

// AddDependency records that parent depends on child.
func (r *LicenseOrBranchResolver) AddDependency(parent, child string) error {
	return errNotImplemented
}

// Resolve concludes the obligation set of one component, including the
// obligations that arrive through its dependency edges.
func (r *LicenseOrBranchResolver) Resolve(id string) (Resolution, error) {
	return Resolution{}, errNotImplemented
}

// Explain returns the branch decisions taken for one component, node by node.
func (r *LicenseOrBranchResolver) Explain(id string) (Explanation, error) {
	return Explanation{}, errNotImplemented
}

// SetPolicy replaces the allow and deny sets used when an OR node chooses a
// branch.
func (r *LicenseOrBranchResolver) SetPolicy(allow, deny []string) error {
	return errNotImplemented
}

// Validate checks one expression without registering a component.
func (r *LicenseOrBranchResolver) Validate(expression string) error {
	return errNotImplemented
}

// Components lists the registered component identifiers in ascending order.
func (r *LicenseOrBranchResolver) Components() []string {
	return nil
}

// Edges lists the dependency edges in a fixed order.
func (r *LicenseOrBranchResolver) Edges() []Edge {
	return nil
}

// Terms lists the license identifiers used by registered components in
// ascending order.
func (r *LicenseOrBranchResolver) Terms() []string {
	return nil
}

// Snapshot serializes the components, dependency edges, policy and concluded
// results of the resolver.
func (r *LicenseOrBranchResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the resolver state with the snapshot content.
func (r *LicenseOrBranchResolver) Restore(data []byte) error {
	return errNotImplemented
}
