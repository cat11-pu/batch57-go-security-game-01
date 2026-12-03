package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrInvalidKind reports a component kind outside the supported set.
	ErrInvalidKind = errors.New("invalid component kind")
	// ErrUnknownLicense reports a license identifier outside the recognized
	// set.
	ErrUnknownLicense = errors.New("unknown license identifier")
	// ErrUnknownNode reports a parent or child identifier that was never
	// registered.
	ErrUnknownNode = errors.New("unknown component")
	// ErrCycle reports an edge that would make the dependency graph cyclic.
	ErrCycle = errors.New("dependency graph contains a cycle")
	// ErrNoRoot reports a root identifier that was never registered.
	ErrNoRoot = errors.New("unknown root component")
	// ErrDepthExceeded reports a dependency path longer than the configured
	// depth limit.
	ErrDepthExceeded = errors.New("path exceeds the depth limit")
	// ErrPathBudget reports a dependency graph with more paths than the
	// configured path budget.
	ErrPathBudget = errors.New("dependency graph exceeds the path budget")
	// ErrPathNotFound reports a path identifier that has no record.
	ErrPathNotFound = errors.New("path record not found")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid obligation snapshot")
	// ErrInvalidLimits reports non-positive path limits.
	ErrInvalidLimits = errors.New("invalid path limits")
)

// Component kinds. AddComponent accepts exactly these three values.
const (
	KindStrongCopyleft = "strong-copyleft"
	KindWeakCopyleft   = "weak-copyleft"
	KindPlain          = "plain"
)

// Obligation codes a dependency path can accumulate.
const (
	// ObligationSourceOffer is the source provision obligation a strong
	// copyleft component pushes upstream to the distribution root.
	ObligationSourceOffer = "source-offer"
	// ObligationLibraryBoundary is the boundary obligation a weak copyleft
	// component records at the library itself.
	ObligationLibraryBoundary = "library-boundary"
	// ObligationNone is the policy of a plain component.
	ObligationNone = "none"
)

// Path classes reported by Explain. The class of a path is the strongest
// copyleft kind met on that path.
const (
	PathClassStrong = "strong"
	PathClassWeak   = "weak"
	PathClassPlain  = "plain"
)

// PathReport describes one root-to-component dependency path and the
// obligations accumulated along it. PathID is the node identifiers joined
// with ">" in root-to-target order.
type PathReport struct {
	PathID        string   `json:"pathId"`
	Root          string   `json:"root"`
	Nodes         []string `json:"nodes"`
	Depth         int      `json:"depth"`
	Class         string   `json:"class"`
	FirstStrong   string   `json:"firstStrong"`
	Obligations   []string `json:"obligations"`
	RootTriggered bool     `json:"rootTriggered"`
}

// Stats summarizes the registered graph and the retained path records.
type Stats struct {
	Components int `json:"components"`
	Edges      int `json:"edges"`
	Roots      int `json:"roots"`
	Paths      int `json:"paths"`
	Triggered  int `json:"triggered"`
	Rejected   int `json:"rejected"`
}

// CopyleftPathObligation accumulates copyleft obligations along the
// dependency paths of a distribution root.
//
// The zero value is ready to use; the default path limits are a depth of 64
// edges and a budget of 4096 paths. Recognized license identifiers are MIT,
// Apache-2.0, BSD-2-Clause, BSD-3-Clause, ISC, Zlib, MPL-2.0, EPL-2.0,
// CDDL-1.0, Unlicense, GPL-2.0-only, GPL-3.0-only, LGPL-2.1-only,
// LGPL-3.0-only and AGPL-3.0-only.
type CopyleftPathObligation struct{}

// AddComponent registers a component identifier with its license and kind.
// A repeated identifier replaces the earlier registration.
func (o *CopyleftPathObligation) AddComponent(id string, license string, kind string) error {
	return errNotImplemented
}

// AddEdge records a parent-to-child dependency. Unknown endpoints and edges
// that would close a cycle are refused without leaving a partial edge behind.
func (o *CopyleftPathObligation) AddEdge(parent string, child string) error {
	return errNotImplemented
}

// Evaluate expands every dependency path of the root and records the
// obligations accumulated along each one. Paths deeper than the depth limit
// are refused with ErrDepthExceeded while the accepted paths keep their
// results.
func (o *CopyleftPathObligation) Evaluate(root string) error {
	return errNotImplemented
}

// Triggers reports the components that trigger the distribution obligation
// of the root, sorted by identifier. A root that is not triggered yields an
// empty set without an error.
func (o *CopyleftPathObligation) Triggers(root string) ([]string, error) {
	return nil, errNotImplemented
}

// Explain reports one retained dependency path by its identifier.
func (o *CopyleftPathObligation) Explain(pathID string) (PathReport, error) {
	return PathReport{}, errNotImplemented
}

// SetLimits sets the depth limit and the path budget used by Evaluate.
func (o *CopyleftPathObligation) SetLimits(maxDepth int, maxPaths int) error {
	return errNotImplemented
}

// ValidateGraph reports unknown nodes, cycles and illegal component kinds
// without changing any retained evaluation result.
func (o *CopyleftPathObligation) ValidateGraph() error {
	return errNotImplemented
}

// Components lists the registered component identifiers in sorted order.
func (o *CopyleftPathObligation) Components() []string {
	return nil
}

// Edges lists the dependency edges in sorted order.
func (o *CopyleftPathObligation) Edges() [][2]string {
	return nil
}

// Policy reports the obligation policy a component imposes.
func (o *CopyleftPathObligation) Policy(componentID string) (string, error) {
	return "", errNotImplemented
}

// Stats summarizes the graph and the retained path records.
func (o *CopyleftPathObligation) Stats() Stats {
	return Stats{}
}

// Reset clears the graph and every retained evaluation result.
func (o *CopyleftPathObligation) Reset() {
}

// Snapshot serializes the components, edges, kinds, licenses, path sources
// and root trigger states.
func (o *CopyleftPathObligation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the current state with snapshot content. Damaged data is
// refused with ErrInvalidSnapshot and leaves the current state untouched.
func (o *CopyleftPathObligation) Restore(data []byte) error {
	return errNotImplemented
}
