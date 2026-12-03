package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrDuplicateRule reports a rule identifier that is already held by a
	// registered rule, including a rule that is currently disabled.
	ErrDuplicateRule = errors.New("tile rule already registered")
	// ErrUnknownRule reports an operation on a rule identifier that is not in
	// the rule table.
	ErrUnknownRule = errors.New("unknown tile rule")
	// ErrUnknownTerrain reports a terrain that no rule has ever named.
	ErrUnknownTerrain = errors.New("unknown terrain")
	// ErrDefaultMissing reports a fallback query when no default variant was
	// configured at construction time.
	ErrDefaultMissing = errors.New("default variant is not set")
	// ErrNoMatch reports an empty hit chain for a registered terrain.
	ErrNoMatch = errors.New("no rule matches")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid resolver snapshot")
	// ErrInvalidRule reports an add request with a blank mask, terrain or
	// variant.
	ErrInvalidRule = errors.New("invalid tile rule")
)

// Variant kinds used by the level editor for corner tiles. The resolver only
// carries variant names; these constants name the kinds the level pipeline
// expects to find in the rule table.
const (
	VariantOuterCorner = "outer-corner"
	VariantInnerCorner = "inner-corner"
	VariantEdge        = "edge"
)

// ResolverStats summarizes the query, match, fallback and cache invalidation
// counters held by one resolver.
type ResolverStats struct {
	Queries       int64
	Hits          int64
	Fallbacks     int64
	Invalidations int64
}

// TileRuleConflictResolver decides exactly one variant for a mask and terrain
// pair and keeps the full hit chain that led to the decision.
type TileRuleConflictResolver struct {
	defaultVariant string
}

// NewTileRuleConflictResolver creates a resolver whose fallback variant is
// fixed at construction time.
func NewTileRuleConflictResolver(defaultVariant string) *TileRuleConflictResolver {
	return &TileRuleConflictResolver{defaultVariant: defaultVariant}
}

// AddRule registers one rule for a mask on a terrain. The identifier stays
// reserved while the rule exists, even if the rule is disabled.
func (r *TileRuleConflictResolver) AddRule(id, mask, terrain, variant string, priority, specificity int) error {
	return errNotImplemented
}

// DisableRule takes a registered rule out of matching immediately.
func (r *TileRuleConflictResolver) DisableRule(id string) error {
	return errNotImplemented
}

// EnableRule puts a registered rule back into matching at its original
// declaration position.
func (r *TileRuleConflictResolver) EnableRule(id string) error {
	return errNotImplemented
}

// RemoveRule deletes a registered rule and releases its identifier.
func (r *TileRuleConflictResolver) RemoveRule(id string) error {
	return errNotImplemented
}

// Resolve returns the winning variant for a mask and terrain pair, falling
// back to the default variant when no rule matches.
func (r *TileRuleConflictResolver) Resolve(mask, terrain string) (string, error) {
	return "", errNotImplemented
}

// Explain returns the ordered hit chain for a mask and terrain pair; the
// first entry is the rule Resolve picks.
func (r *TileRuleConflictResolver) Explain(mask, terrain string) ([]string, error) {
	return nil, errNotImplemented
}

// Candidates returns the identifiers of the rules that take part in matching
// for a mask and terrain pair.
func (r *TileRuleConflictResolver) Candidates(mask, terrain string) ([]string, error) {
	return nil, errNotImplemented
}

// Invalidate drops the cached results of one terrain.
func (r *TileRuleConflictResolver) Invalidate(terrain string) error {
	return errNotImplemented
}

// Snapshot serializes the rule table, declaration order, enabled state, the
// default variant and the cache versions of the resolver.
func (r *TileRuleConflictResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the resolver state with the snapshot content.
func (r *TileRuleConflictResolver) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports the counters of the resolver.
func (r *TileRuleConflictResolver) Stats() ResolverStats {
	return ResolverStats{}
}
