package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// Canonical obligation names produced by the built-in license table. Their
// order in obligationOrder is the fixed output order shared by every merge.
const (
	OblNotice           = "notice"
	OblNoEndorsement    = "no-endorsement"
	OblPatentGrant      = "patent-grant"
	OblStateChanges     = "state-changes"
	OblSourceDisclosure = "source-disclosure"
	OblSameLicense      = "same-license"
)

const (
	snapshotMagic   = "gsb/batch57-go-safety-vuln-01/license-or-branch-resolver"
	snapshotVersion = 1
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

// licenseSpec is the built-in domain knowledge for one license identifier.
// tier is the fixed restrictiveness order: smaller means less restrictive.
type licenseSpec struct {
	obligations []string
	tier        int
}

// licenseTable is the process-fixed comparison order used when an OR node
// chooses the least restrictive allowed branch. Identifiers outside the
// table are treated as unknown licenses and never participate in OR
// comparison.
var licenseTable = map[string]licenseSpec{
	"MIT":              {obligations: []string{OblNotice}, tier: 0},
	"ISC":              {obligations: []string{OblNotice}, tier: 0},
	"BSD-2-Clause":     {obligations: []string{OblNotice, OblNoEndorsement}, tier: 1},
	"BSD-3-Clause":     {obligations: []string{OblNotice, OblNoEndorsement}, tier: 1},
	"Apache-2.0":       {obligations: []string{OblNotice, OblPatentGrant, OblStateChanges}, tier: 2},
	"MPL-2.0":          {obligations: []string{OblNotice, OblSourceDisclosure}, tier: 3},
	"LGPL-2.1-only":    {obligations: []string{OblNotice, OblSourceDisclosure, OblSameLicense}, tier: 4},
	"GPL-2.0-only":     {obligations: []string{OblNotice, OblSourceDisclosure, OblSameLicense}, tier: 5},
	"GPL-2.0-or-later": {obligations: []string{OblNotice, OblSourceDisclosure, OblSameLicense}, tier: 5},
	"GPL-3.0-only":     {obligations: []string{OblNotice, OblSourceDisclosure, OblSameLicense}, tier: 6},
	"GPL-3.0-or-later": {obligations: []string{OblNotice, OblSourceDisclosure, OblSameLicense}, tier: 6},
	"AGPL-3.0-only":    {obligations: []string{OblNotice, OblSourceDisclosure, OblSameLicense}, tier: 7},
}

// obligationOrder defines the fixed, traversal-independent output order of
// merged obligation sets.
var obligationOrder = map[string]int{
	OblNotice:           0,
	OblNoEndorsement:    1,
	OblPatentGrant:      2,
	OblStateChanges:     3,
	OblSourceDisclosure: 4,
	OblSameLicense:      5,
}

// exprNode is one node of a parsed license expression tree.
type exprNode struct {
	kind     string
	license  string
	children []*exprNode
}

// component stores the verbatim registration expression and its parsed tree.
type component struct {
	expression string
	tree       *exprNode
}

// policySet is the active allow/deny policy. A license present in both sets
// is treated as denied because the deny map is consulted first.
type policySet struct {
	allow map[string]struct{}
	deny  map[string]struct{}
}

// evalResult is the concluded value of one subtree.
type evalResult struct {
	obligations []string
	selected    []string
	tier        int
	signature   string
	unknown     bool
}

// snapshotDTO is the JSON shape of a resolver snapshot.
type snapshotDTO struct {
	Magic      string                `json:"magic"`
	Version    int                   `json:"version"`
	MaxDepth   int                   `json:"maxDepth"`
	MaxNodes   int                   `json:"maxNodes"`
	PolicySet  bool                  `json:"policySet"`
	Allow      []string              `json:"allow,omitempty"`
	Deny       []string              `json:"deny,omitempty"`
	Components map[string]string     `json:"components"`
	Edges      []Edge                `json:"edges"`
	Results    map[string]Resolution `json:"results,omitempty"`
}

// LicenseOrBranchResolver parses license expressions into AND/OR trees,
// chooses branches under one policy and merges the obligations of a component
// and its dependencies into one concluded set.
type LicenseOrBranchResolver struct {
	mu       sync.RWMutex
	maxDepth int
	maxNodes int
	comps    map[string]*component
	adj      map[string]map[string]struct{}
	policy   *policySet
}

// NewLicenseOrBranchResolver creates a resolver whose expressions may nest at
// most maxDepth levels and contain at most maxNodes nodes.
func NewLicenseOrBranchResolver(maxDepth, maxNodes int) *LicenseOrBranchResolver {
	return &LicenseOrBranchResolver{
		maxDepth: maxDepth,
		maxNodes: maxNodes,
		comps:    make(map[string]*component),
		adj:      make(map[string]map[string]struct{}),
	}
}

// AddComponent registers one component with its license expression. A
// duplicate identifier is rejected and the original expression is kept.
func (r *LicenseOrBranchResolver) AddComponent(id, expression string) error {
	if strings.TrimSpace(id) == "" {
		return ErrBadExpression
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.comps[id]; exists {
		return ErrBadExpression
	}
	tree, err := parseWithLimits(expression, r.maxDepth, r.maxNodes)
	if err != nil {
		return err
	}
	r.comps[id] = &component{expression: expression, tree: tree}
	return nil
}

// AddDependency records that parent depends on child. Both endpoints must be
// registered and the edge must not close a dependency cycle.
func (r *LicenseOrBranchResolver) AddDependency(parent, child string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.comps[parent]; !ok {
		return ErrUnknownComponent
	}
	if _, ok := r.comps[child]; !ok {
		return ErrUnknownComponent
	}
	if _, exists := r.adj[parent][child]; exists {
		return nil
	}
	if r.reachesLocked(child, parent) {
		return ErrCycle
	}
	if r.adj[parent] == nil {
		r.adj[parent] = make(map[string]struct{})
	}
	r.adj[parent][child] = struct{}{}
	return nil
}

// Resolve concludes the obligation set of one component, including the
// obligations that arrive through its dependency edges.
func (r *LicenseOrBranchResolver) Resolve(id string) (Resolution, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.concludeLocked(id)
}

// Explain returns the branch decisions taken for one component, node by node.
func (r *LicenseOrBranchResolver) Explain(id string) (Explanation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	comp, ok := r.comps[id]
	if !ok {
		return Explanation{}, ErrUnknownComponent
	}
	evaluator := newEvaluator(r.policy)
	result, _, records := evaluator.evalNode(comp.tree)
	if result == nil {
		return Explanation{}, ErrNoAllowedBranch
	}
	return Explanation{
		Component:   id,
		Expression:  comp.expression,
		Obligations: mergeObligations(result.obligations),
		Nodes:       records,
	}, nil
}

// SetPolicy replaces the allow and deny sets used when an OR node chooses a
// branch. A license listed on both sides is denied; an empty combined policy
// is rejected and leaves the active policy untouched.
func (r *LicenseOrBranchResolver) SetPolicy(allow, deny []string) error {
	allowSet := normalizePolicyList(allow)
	denySet := normalizePolicyList(deny)
	if len(allowSet) == 0 && len(denySet) == 0 {
		return ErrPolicyEmpty
	}
	policy := &policySet{
		allow: toSet(allowSet),
		deny:  toSet(denySet),
	}
	r.mu.Lock()
	r.policy = policy
	r.mu.Unlock()
	return nil
}

// Validate checks one expression without registering a component. It applies
// the same structure, depth and node-budget checks as AddComponent.
func (r *LicenseOrBranchResolver) Validate(expression string) error {
	_, err := parseWithLimits(expression, r.maxDepth, r.maxNodes)
	return err
}

// Components lists the registered component identifiers in ascending order.
func (r *LicenseOrBranchResolver) Components() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.comps))
	for id := range r.comps {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Edges lists the dependency edges in a fixed order: parent first, then
// child.
func (r *LicenseOrBranchResolver) Edges() []Edge {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sortedEdgesLocked()
}

// Terms lists the license identifiers used by registered components in
// ascending order.
func (r *LicenseOrBranchResolver) Terms() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	seen := make(map[string]struct{})
	for _, comp := range r.comps {
		collectLicenses(comp.tree, seen)
	}
	out := make([]string, 0, len(seen))
	for term := range seen {
		out = append(out, term)
	}
	sort.Strings(out)
	return out
}

// Snapshot serializes the components, dependency edges, policy and concluded
// results of the resolver.
func (r *LicenseOrBranchResolver) Snapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	dto := snapshotDTO{
		Magic:      snapshotMagic,
		Version:    snapshotVersion,
		MaxDepth:   r.maxDepth,
		MaxNodes:   r.maxNodes,
		PolicySet:  r.policy != nil,
		Components: make(map[string]string, len(r.comps)),
		Edges:      r.sortedEdgesLocked(),
		Results:    make(map[string]Resolution),
	}
	for id, comp := range r.comps {
		dto.Components[id] = comp.expression
	}
	if r.policy != nil {
		dto.Allow = sortedSetKeys(r.policy.allow)
		dto.Deny = sortedSetKeys(r.policy.deny)
	}
	for _, id := range r.sortedComponentIDsLocked() {
		if resolution, err := r.concludeLocked(id); err == nil {
			dto.Results[id] = resolution
		}
	}
	return json.MarshalIndent(dto, "", "  ")
}

// Restore replaces the resolver state with the snapshot content. Malformed
// or inconsistent snapshots return ErrInvalidSnapshot and leave the current
// state untouched.
func (r *LicenseOrBranchResolver) Restore(data []byte) error {
	var dto snapshotDTO
	if err := json.Unmarshal(data, &dto); err != nil {
		return ErrInvalidSnapshot
	}
	if dto.Magic != snapshotMagic || dto.Version != snapshotVersion || dto.Components == nil {
		return ErrInvalidSnapshot
	}

	comps := make(map[string]*component, len(dto.Components))
	for id, expression := range dto.Components {
		if strings.TrimSpace(id) == "" || expression == "" {
			return ErrInvalidSnapshot
		}
		tree, err := parseExpression(expression)
		if err != nil {
			return ErrInvalidSnapshot
		}
		comps[id] = &component{expression: expression, tree: tree}
	}

	adj := make(map[string]map[string]struct{})
	edges := make([]Edge, 0, len(dto.Edges))
	seenEdge := make(map[Edge]struct{})
	for _, edge := range dto.Edges {
		if edge.Parent == "" || edge.Child == "" {
			return ErrInvalidSnapshot
		}
		if _, ok := comps[edge.Parent]; !ok {
			return ErrInvalidSnapshot
		}
		if _, ok := comps[edge.Child]; !ok {
			return ErrInvalidSnapshot
		}
		if _, dup := seenEdge[edge]; dup {
			continue
		}
		seenEdge[edge] = struct{}{}
		edges = append(edges, edge)
		if adj[edge.Parent] == nil {
			adj[edge.Parent] = make(map[string]struct{})
		}
		adj[edge.Parent][edge.Child] = struct{}{}
	}
	sortEdges(edges)

	var policy *policySet
	if dto.PolicySet {
		allow := normalizePolicyList(dto.Allow)
		deny := normalizePolicyList(dto.Deny)
		if len(allow) == 0 && len(deny) == 0 {
			return ErrInvalidSnapshot
		}
		policy = &policySet{allow: toSet(allow), deny: toSet(deny)}
	}

	r.mu.Lock()
	r.comps = comps
	r.adj = adj
	r.policy = policy
	r.mu.Unlock()
	return nil
}

// concludeLocked builds the fully merged resolution of one component and its
// transitive dependency closure. The caller must hold at least an RLock.
func (r *LicenseOrBranchResolver) concludeLocked(id string) (Resolution, error) {
	comp, ok := r.comps[id]
	if !ok {
		return Resolution{}, ErrUnknownComponent
	}
	reachable, err := r.closureLocked(id)
	if err != nil {
		return Resolution{}, err
	}

	evaluator := newEvaluator(r.policy)
	conclusions := make(map[string]*evalResult, len(reachable))
	for _, componentID := range reachable {
		current := r.comps[componentID]
		result, _, _ := evaluator.evalNode(current.tree)
		if result == nil {
			return Resolution{}, ErrNoAllowedBranch
		}
		conclusions[componentID] = result
	}

	union := make([]string, 0)
	for _, componentID := range reachable {
		union = append(union, conclusions[componentID].obligations...)
	}
	own := conclusions[id]
	return Resolution{
		Component:   id,
		Expression:  comp.expression,
		Obligations: mergeObligations(union),
		Selected:    normalizeSelected(own.selected),
	}, nil
}

// closureLocked returns the deterministic dependency closure of start and
// detects cycles and dangling edges. Children are visited in ascending order
// so traversal is reproducible.
func (r *LicenseOrBranchResolver) closureLocked(start string) ([]string, error) {
	if _, ok := r.comps[start]; !ok {
		return nil, ErrUnknownComponent
	}
	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	color := make(map[string]int)
	reachable := make([]string, 0)
	var visit func(string) error
	visit = func(current string) error {
		color[current] = visiting
		reachable = append(reachable, current)
		children := sortedSetKeys(r.adj[current])
		for _, child := range children {
			if _, ok := r.comps[child]; !ok {
				return ErrUnknownComponent
			}
			switch color[child] {
			case visiting:
				return ErrCycle
			case unvisited:
				if err := visit(child); err != nil {
					return err
				}
			}
		}
		color[current] = done
		return nil
	}
	if err := visit(start); err != nil {
		return nil, err
	}
	return reachable, nil
}

// reachesLocked reports whether there is a dependency path from start to
// target in the current graph.
func (r *LicenseOrBranchResolver) reachesLocked(start, target string) bool {
	seen := make(map[string]struct{})
	queue := []string{start}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current == target {
			return true
		}
		if _, ok := seen[current]; ok {
			continue
		}
		seen[current] = struct{}{}
		queue = append(queue, sortedSetKeys(r.adj[current])...)
	}
	return false
}

func (r *LicenseOrBranchResolver) sortedComponentIDsLocked() []string {
	out := make([]string, 0, len(r.comps))
	for id := range r.comps {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (r *LicenseOrBranchResolver) sortedEdgesLocked() []Edge {
	edges := make([]Edge, 0)
	for parent, children := range r.adj {
		for child := range children {
			edges = append(edges, Edge{Parent: parent, Child: child})
		}
	}
	sortEdges(edges)
	return edges
}

func sortEdges(edges []Edge) {
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].Parent != edges[j].Parent {
			return edges[i].Parent < edges[j].Parent
		}
		return edges[i].Child < edges[j].Child
	})
}

func sortedSetKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func normalizePolicyList(values []string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return out
}

func toSet(values []string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		set[value] = struct{}{}
	}
	return set
}

func collectLicenses(node *exprNode, seen map[string]struct{}) {
	if node.kind == NodeLicense {
		seen[node.license] = struct{}{}
		return
	}
	for _, child := range node.children {
		collectLicenses(child, seen)
	}
}

// mergeObligations returns the union of all obligation sets in the fixed
// canonical order, de-duplicated.
func mergeObligations(sets ...[]string) []string {
	seen := make(map[string]struct{})
	for _, set := range sets {
		for _, obligation := range set {
			if obligation == "" {
				continue
			}
			seen[obligation] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for obligation := range seen {
		out = append(out, obligation)
	}
	sort.Slice(out, func(i, j int) bool {
		rankI, knownI := obligationOrder[out[i]]
		rankJ, knownJ := obligationOrder[out[j]]
		if knownI && knownJ {
			if rankI != rankJ {
				return rankI < rankJ
			}
			return out[i] < out[j]
		}
		if knownI != knownJ {
			return knownI
		}
		return out[i] < out[j]
	})
	return out
}

// normalizeSelected de-duplicates chosen license identifiers and orders them
// by the fixed restrictiveness table, with identifier order as tie break.
func normalizeSelected(items []string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		specI, knownI := licenseTable[out[i]]
		specJ, knownJ := licenseTable[out[j]]
		if knownI && knownJ && specI.tier != specJ.tier {
			return specI.tier < specJ.tier
		}
		if knownI != knownJ {
			return knownI
		}
		return out[i] < out[j]
	})
	return out
}

func cloneStrings(values []string) []string {
	return append(make([]string, 0, len(values)), values...)
}

// renderNode renders a node as a readable canonical expression fragment.
func renderNode(node *exprNode) string {
	switch node.kind {
	case NodeLicense:
		return node.license
	case NodeAnd:
		parts := make([]string, len(node.children))
		for i, child := range node.children {
			parts[i] = renderOperand(child)
		}
		return strings.Join(parts, " AND ")
	case NodeOr:
		parts := make([]string, len(node.children))
		for i, child := range node.children {
			parts[i] = renderOperand(child)
		}
		return strings.Join(parts, " OR ")
	default:
		return ""
	}
}

// renderOperand renders a child branch, parenthesizing composite nodes so
// the tree shape stays unambiguous in records and rejection labels.
func renderOperand(node *exprNode) string {
	if node.kind == NodeLicense {
		return node.license
	}
	return "(" + renderNode(node) + ")"
}

// ---------------------------------------------------------------------------
// Expression parsing
// ---------------------------------------------------------------------------

type tokenKind int

const (
	tokenWord tokenKind = iota
	tokenLParen
	tokenRParen
)

type token struct {
	kind tokenKind
	text string
}

func tokenizeExpression(expression string) ([]token, error) {
	tokens := make([]token, 0)
	for i := 0; i < len(expression); {
		ch := expression[i]
		switch {
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r':
			i++
		case ch == '(':
			tokens = append(tokens, token{kind: tokenLParen, text: "("})
			i++
		case ch == ')':
			tokens = append(tokens, token{kind: tokenRParen, text: ")"})
			i++
		default:
			start := i
			for i < len(expression) {
				next := expression[i]
				if next == '(' || next == ')' || next == ' ' || next == '\t' || next == '\n' || next == '\r' {
					break
				}
				i++
			}
			word := expression[start:i]
			if !validLicenseIdentifier(word) {
				return nil, ErrBadExpression
			}
			tokens = append(tokens, token{kind: tokenWord, text: word})
		}
	}
	if len(tokens) == 0 {
		return nil, ErrBadExpression
	}
	return tokens, nil
}

// validLicenseIdentifier accepts the usual license identifier characters:
// letters, digits, dots, dashes and plus signs, starting with an
// alphanumeric character.
func validLicenseIdentifier(word string) bool {
	if word == "" {
		return false
	}
	for i := 0; i < len(word); i++ {
		ch := word[i]
		switch {
		case ch >= 'a' && ch <= 'z':
		case ch >= 'A' && ch <= 'Z':
		case ch >= '0' && ch <= '9':
		case ch == '.' || ch == '-' || ch == '+':
		default:
			return false
		}
	}
	first := word[0]
	return (first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || (first >= '0' && first <= '9')
}

type expressionParser struct {
	tokens []token
	pos    int
}

func parseExpression(expression string) (*exprNode, error) {
	tokens, err := tokenizeExpression(expression)
	if err != nil {
		return nil, err
	}
	parser := &expressionParser{tokens: tokens}
	tree, err := parser.parseOr()
	if err != nil {
		return nil, err
	}
	if parser.pos != len(tokens) {
		return nil, ErrBadExpression
	}
	return tree, nil
}

// parseOr handles OR at the lowest precedence and associates to the left.
func (p *expressionParser) parseOr() (*exprNode, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peekWord() == "OR" {
		p.pos++
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &exprNode{kind: NodeOr, children: []*exprNode{left, right}}
	}
	return left, nil
}

// parseAnd handles AND at higher precedence and associates to the left.
func (p *expressionParser) parseAnd() (*exprNode, error) {
	left, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for p.peekWord() == "AND" {
		p.pos++
		right, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		left = &exprNode{kind: NodeAnd, children: []*exprNode{left, right}}
	}
	return left, nil
}

func (p *expressionParser) parsePrimary() (*exprNode, error) {
	current, ok := p.peek()
	if !ok {
		return nil, ErrBadExpression
	}
	switch current.kind {
	case tokenLParen:
		p.pos++
		inner, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		closing, ok := p.peek()
		if !ok || closing.kind != tokenRParen {
			return nil, ErrBadExpression
		}
		p.pos++
		return inner, nil
	case tokenWord:
		if current.text == "AND" || current.text == "OR" {
			return nil, ErrBadExpression
		}
		p.pos++
		return &exprNode{kind: NodeLicense, license: current.text}, nil
	default:
		return nil, ErrBadExpression
	}
}

func (p *expressionParser) peek() (token, bool) {
	if p.pos >= len(p.tokens) {
		return token{}, false
	}
	return p.tokens[p.pos], true
}

func (p *expressionParser) peekWord() string {
	current, ok := p.peek()
	if !ok || current.kind != tokenWord {
		return ""
	}
	return current.text
}

func treeDepth(node *exprNode) int {
	if node.kind == NodeLicense {
		return 1
	}
	maxChild := 0
	for _, child := range node.children {
		if depth := treeDepth(child); depth > maxChild {
			maxChild = depth
		}
	}
	return maxChild + 1
}

func treeNodeCount(node *exprNode) int {
	count := 1
	for _, child := range node.children {
		count += treeNodeCount(child)
	}
	return count
}

// parseWithLimits parses an expression and enforces the depth and node
// budgets. The depth check runs first; a tree violating both reports depth.
func parseWithLimits(expression string, maxDepth, maxNodes int) (*exprNode, error) {
	tree, err := parseExpression(expression)
	if err != nil {
		return nil, err
	}
	if treeDepth(tree) > maxDepth {
		return nil, ErrDepthExceeded
	}
	if treeNodeCount(tree) > maxNodes {
		return nil, ErrNodeBudget
	}
	return tree, nil
}

// ---------------------------------------------------------------------------
// Deterministic tree evaluation and explanation records
// ---------------------------------------------------------------------------

type evaluator struct {
	policy *policySet
}

func newEvaluator(policy *policySet) *evaluator {
	return &evaluator{policy: policy}
}

// licenseStatus classifies one license leaf against the active policy and the
// built-in table. A non-empty reason is a policy/table rejection;
// ReasonUnknown means the policy allows the identifier but no obligation
// model exists for it.
func (e *evaluator) licenseStatus(license string) (licenseSpec, string) {
	if e.policy == nil {
		return licenseSpec{}, ReasonNotAllowed
	}
	if _, denied := e.policy.deny[license]; denied {
		return licenseSpec{}, ReasonDenied
	}
	if _, allowed := e.policy.allow[license]; !allowed {
		return licenseSpec{}, ReasonNotAllowed
	}
	spec, known := licenseTable[license]
	if !known {
		return licenseSpec{}, ReasonUnknown
	}
	return spec, ""
}

func (e *evaluator) evalNode(node *exprNode) (*evalResult, string, []NodeRecord) {
	switch node.kind {
	case NodeLicense:
		return e.evalLicense(node)
	case NodeAnd:
		return e.evalAnd(node)
	case NodeOr:
		return e.evalOr(node)
	default:
		return nil, ReasonNoBranch, []NodeRecord{{Node: renderNode(node), Kind: node.kind, Reasons: []string{ReasonNoBranch}}}
	}
}

func (e *evaluator) evalLicense(node *exprNode) (*evalResult, string, []NodeRecord) {
	record := NodeRecord{Node: renderNode(node), Kind: NodeLicense}
	spec, reason := e.licenseStatus(node.license)
	switch reason {
	case ReasonDenied:
		record.Reasons = []string{ReasonDenied}
		return nil, ReasonDenied, []NodeRecord{record}
	case ReasonNotAllowed:
		record.Reasons = []string{ReasonNotAllowed}
		return nil, ReasonNotAllowed, []NodeRecord{record}
	case ReasonUnknown:
		record.Selected = node.license
		return &evalResult{
			obligations: []string{},
			selected:    []string{node.license},
			tier:        -1,
			signature:   node.license,
			unknown:     true,
		}, "", []NodeRecord{record}
	}
	obligations := cloneStrings(spec.obligations)
	record.Selected = node.license
	record.Obligations = cloneStrings(obligations)
	return &evalResult{
		obligations: obligations,
		selected:    []string{node.license},
		tier:        spec.tier,
		signature:   node.license,
	}, "", []NodeRecord{record}
}

func (e *evaluator) evalAnd(node *exprNode) (*evalResult, string, []NodeRecord) {
	childRecords := make([]NodeRecord, 0)
	merged := make([]string, 0)
	selected := make([]string, 0)
	maxTier := -1
	allUnknown := true
	for _, child := range node.children {
		result, reason, records := e.evalNode(child)
		childRecords = append(childRecords, records...)
		if result == nil {
			andRecord := NodeRecord{
				Node:    renderNode(node),
				Kind:    NodeAnd,
				Reasons: []string{reason},
			}
			return nil, reason, append([]NodeRecord{andRecord}, childRecords...)
		}
		merged = append(merged, result.obligations...)
		selected = append(selected, result.selected...)
		if !result.unknown {
			allUnknown = false
			if result.tier > maxTier {
				maxTier = result.tier
			}
		}
	}
	obligations := mergeObligations(merged)
	record := NodeRecord{
		Node:        renderNode(node),
		Kind:        NodeAnd,
		Obligations: cloneStrings(obligations),
	}
	result := &evalResult{
		obligations: obligations,
		selected:    normalizeSelected(selected),
		tier:        maxTier,
		signature:   strings.Join(obligations, "|"),
		unknown:     allUnknown,
	}
	if allUnknown {
		result.tier = -1
	}
	return result, "", append([]NodeRecord{record}, childRecords...)
}

func (e *evaluator) evalOr(node *exprNode) (*evalResult, string, []NodeRecord) {
	childRecords := make([]NodeRecord, 0)
	record := NodeRecord{Node: renderNode(node), Kind: NodeOr}

	type candidate struct {
		result *evalResult
		label  string
	}
	candidates := make([]candidate, 0, len(node.children))
	for _, child := range node.children {
		label := renderOperand(child)
		result, reason, records := e.evalNode(child)
		childRecords = append(childRecords, records...)
		if result == nil {
			record.Rejected = append(record.Rejected, label)
			record.Reasons = append(record.Reasons, reason)
			continue
		}
		if result.unknown {
			record.Rejected = append(record.Rejected, label)
			record.Reasons = append(record.Reasons, ReasonUnknown)
			continue
		}
		candidates = append(candidates, candidate{result: result, label: label})
	}

	if len(candidates) == 0 {
		if len(record.Reasons) == 0 {
			record.Reasons = []string{ReasonNoBranch}
		}
		return nil, ReasonNoBranch, append([]NodeRecord{record}, childRecords...)
	}

	best := candidates[0]
	for _, current := range candidates[1:] {
		if branchLess(current.result, current.label, best.result, best.label) {
			best = current
		}
	}
	record.Selected = best.label
	record.Obligations = cloneStrings(best.result.obligations)
	return &evalResult{
		obligations: cloneStrings(best.result.obligations),
		selected:    cloneStrings(best.result.selected),
		tier:        best.result.tier,
		signature:   best.result.signature,
	}, "", append([]NodeRecord{record}, childRecords...)
}

// branchLess reports whether branch a is less restrictive than branch b under
// the process-fixed comparison order: restrictiveness tier first, then the
// canonical obligation signature, then the branch label.
func branchLess(a *evalResult, aLabel string, b *evalResult, bLabel string) bool {
	if a.tier != b.tier {
		return a.tier < b.tier
	}
	if a.signature != b.signature {
		return a.signature < b.signature
	}
	return aLabel < bLabel
}
