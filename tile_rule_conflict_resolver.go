package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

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

const snapshotVersion = 1

// ResolverStats summarizes the query, match, fallback and cache invalidation
// counters held by one resolver.
type ResolverStats struct {
	Queries       int64
	Hits          int64
	Fallbacks     int64
	Invalidations int64
}

type tileRule struct {
	id          string
	mask        string
	terrain     string
	variant     string
	priority    int
	specificity int
	order       uint64
	enabled     bool
}

type cachedResolution struct {
	variant string
	chain   []string
	matched bool
}

type terrainCache struct {
	version uint64
	entries map[string]cachedResolution
}

// TileRuleConflictResolver decides exactly one variant for a mask and terrain
// pair and keeps the full hit chain that led to the decision.
type TileRuleConflictResolver struct {
	mu sync.RWMutex

	defaultVariant string
	rules          map[string]*tileRule
	terrains       map[string]*terrainCache
	nextOrder      uint64
	stats          ResolverStats
}

// NewTileRuleConflictResolver creates a resolver whose fallback variant is
// fixed at construction time.
func NewTileRuleConflictResolver(defaultVariant string) *TileRuleConflictResolver {
	return &TileRuleConflictResolver{
		defaultVariant: defaultVariant,
		rules:          make(map[string]*tileRule),
		terrains:       make(map[string]*terrainCache),
		nextOrder:      1,
	}
}

// AddRule registers one rule for a mask on a terrain. The identifier stays
// reserved while the rule exists, even if the rule is disabled.
func (r *TileRuleConflictResolver) AddRule(id, mask, terrain, variant string, priority, specificity int) error {
	if id == "" || mask == "" || terrain == "" || variant == "" {
		return ErrInvalidRule
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.rules[id]; exists {
		return ErrDuplicateRule
	}

	state, exists := r.terrains[terrain]
	if !exists {
		state = &terrainCache{entries: make(map[string]cachedResolution)}
		r.terrains[terrain] = state
	}

	order := r.nextOrder
	r.nextOrder++
	r.rules[id] = &tileRule{
		id:          id,
		mask:        mask,
		terrain:     terrain,
		variant:     variant,
		priority:    priority,
		specificity: specificity,
		order:       order,
		enabled:     true,
	}
	r.invalidateTerrainLocked(state, false)
	return nil
}

// DisableRule takes a registered rule out of matching immediately.
func (r *TileRuleConflictResolver) DisableRule(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rule, exists := r.rules[id]
	if !exists {
		return ErrUnknownRule
	}
	if !rule.enabled {
		return nil
	}

	rule.enabled = false
	r.invalidateTerrainLocked(r.terrains[rule.terrain], false)
	return nil
}

// EnableRule puts a registered rule back into matching at its original
// declaration position.
func (r *TileRuleConflictResolver) EnableRule(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rule, exists := r.rules[id]
	if !exists {
		return ErrUnknownRule
	}
	if rule.enabled {
		return nil
	}

	rule.enabled = true
	r.invalidateTerrainLocked(r.terrains[rule.terrain], false)
	return nil
}

// RemoveRule deletes a registered rule and releases its identifier.
func (r *TileRuleConflictResolver) RemoveRule(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rule, exists := r.rules[id]
	if !exists {
		return ErrUnknownRule
	}

	delete(r.rules, id)
	r.invalidateTerrainLocked(r.terrains[rule.terrain], false)
	return nil
}

// Resolve returns the winning variant for a mask and terrain pair, falling
// back to the default variant when no rule matches.
func (r *TileRuleConflictResolver) Resolve(mask, terrain string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.stats.Queries++

	state, exists := r.terrains[terrain]
	if !exists {
		return "", ErrUnknownTerrain
	}

	if cached, ok := state.entries[mask]; ok {
		if cached.matched {
			return cached.variant, nil
		}
		if r.defaultVariant == "" {
			return "", ErrDefaultMissing
		}
		return cached.variant, nil
	}

	chain := r.matchLocked(mask, terrain)
	if len(chain) != 0 {
		winner := r.rules[chain[0]]
		state.entries[mask] = cachedResolution{
			variant: winner.variant,
			chain:   chain,
			matched: true,
		}
		r.stats.Hits++
		return winner.variant, nil
	}

	if r.defaultVariant == "" {
		return "", ErrDefaultMissing
	}
	state.entries[mask] = cachedResolution{
		variant: r.defaultVariant,
		matched: false,
	}
	r.stats.Fallbacks++
	return r.defaultVariant, nil
}

// Explain returns the ordered hit chain for a mask and terrain pair; the
// first entry is the rule Resolve picks.
func (r *TileRuleConflictResolver) Explain(mask, terrain string) ([]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	state, exists := r.terrains[terrain]
	if !exists {
		return nil, ErrUnknownTerrain
	}
	if cached, ok := state.entries[mask]; ok {
		if len(cached.chain) == 0 {
			return nil, ErrNoMatch
		}
		return cloneStrings(cached.chain), nil
	}

	chain := r.matchLocked(mask, terrain)
	if len(chain) == 0 {
		return nil, ErrNoMatch
	}
	return chain, nil
}

// Candidates returns the identifiers of the rules that take part in matching
// for a mask and terrain pair.
func (r *TileRuleConflictResolver) Candidates(mask, terrain string) ([]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	state, exists := r.terrains[terrain]
	if !exists {
		return nil, ErrUnknownTerrain
	}
	if cached, ok := state.entries[mask]; ok {
		if len(cached.chain) == 0 {
			return nil, ErrNoMatch
		}
		return cloneStrings(cached.chain), nil
	}

	chain := r.matchLocked(mask, terrain)
	if len(chain) == 0 {
		return nil, ErrNoMatch
	}
	return chain, nil
}

// Invalidate drops the cached results of one terrain.
func (r *TileRuleConflictResolver) Invalidate(terrain string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, exists := r.terrains[terrain]
	if !exists {
		return ErrUnknownTerrain
	}
	r.invalidateTerrainLocked(state, true)
	return nil
}

type snapshotRule struct {
	ID          string `json:"id"`
	Mask        string `json:"mask"`
	Terrain     string `json:"terrain"`
	Variant     string `json:"variant"`
	Priority    int    `json:"priority"`
	Specificity int    `json:"specificity"`
	Order       uint64 `json:"order"`
	Enabled     bool   `json:"enabled"`
}

type snapshotTerrain struct {
	Terrain      string `json:"terrain"`
	CacheVersion uint64 `json:"cache_version"`
}

type snapshotStats struct {
	Queries       int64 `json:"queries"`
	Hits          int64 `json:"hits"`
	Fallbacks     int64 `json:"fallbacks"`
	Invalidations int64 `json:"invalidations"`
}

type resolverSnapshot struct {
	Version        int               `json:"version"`
	DefaultVariant *string           `json:"default_variant"`
	NextOrder      *uint64           `json:"next_order"`
	Rules          []snapshotRule    `json:"rules"`
	Terrains       []snapshotTerrain `json:"terrains"`
	Stats          *snapshotStats    `json:"stats"`
}

// Snapshot serializes the rule table, declaration order, enabled state, the
// default variant and the cache versions of the resolver.
func (r *TileRuleConflictResolver) Snapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	defaultVariant := r.defaultVariant
	nextOrder := r.nextOrder
	stats := snapshotStats{
		Queries:       r.stats.Queries,
		Hits:          r.stats.Hits,
		Fallbacks:     r.stats.Fallbacks,
		Invalidations: r.stats.Invalidations,
	}

	rules := make([]snapshotRule, 0, len(r.rules))
	for _, rule := range r.rules {
		rules = append(rules, snapshotRule{
			ID:          rule.id,
			Mask:        rule.mask,
			Terrain:     rule.terrain,
			Variant:     rule.variant,
			Priority:    rule.priority,
			Specificity: rule.specificity,
			Order:       rule.order,
			Enabled:     rule.enabled,
		})
	}
	sort.Slice(rules, func(i, j int) bool {
		return rules[i].Order < rules[j].Order
	})

	terrains := make([]snapshotTerrain, 0, len(r.terrains))
	for terrain, state := range r.terrains {
		terrains = append(terrains, snapshotTerrain{
			Terrain:      terrain,
			CacheVersion: state.version,
		})
	}
	sort.Slice(terrains, func(i, j int) bool {
		return terrains[i].Terrain < terrains[j].Terrain
	})

	return json.Marshal(resolverSnapshot{
		Version:        snapshotVersion,
		DefaultVariant: &defaultVariant,
		NextOrder:      &nextOrder,
		Rules:          rules,
		Terrains:       terrains,
		Stats:          &stats,
	})
}

// Restore replaces the resolver state with the snapshot content.
func (r *TileRuleConflictResolver) Restore(data []byte) error {
	var snapshot resolverSnapshot

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != snapshotVersion ||
		snapshot.DefaultVariant == nil ||
		snapshot.NextOrder == nil ||
		snapshot.Rules == nil ||
		snapshot.Terrains == nil ||
		snapshot.Stats == nil {
		return ErrInvalidSnapshot
	}
	if *snapshot.NextOrder == 0 ||
		snapshot.Stats.Queries < 0 ||
		snapshot.Stats.Hits < 0 ||
		snapshot.Stats.Fallbacks < 0 ||
		snapshot.Stats.Invalidations < 0 {
		return ErrInvalidSnapshot
	}

	terrains := make(map[string]*terrainCache, len(snapshot.Terrains))
	for _, saved := range snapshot.Terrains {
		if saved.Terrain == "" {
			return ErrInvalidSnapshot
		}
		if _, exists := terrains[saved.Terrain]; exists {
			return ErrInvalidSnapshot
		}
		terrains[saved.Terrain] = &terrainCache{
			version: saved.CacheVersion,
			entries: make(map[string]cachedResolution),
		}
	}

	rules := make(map[string]*tileRule, len(snapshot.Rules))
	orders := make(map[uint64]struct{}, len(snapshot.Rules))
	var maxOrder uint64
	for _, saved := range snapshot.Rules {
		if saved.ID == "" || saved.Mask == "" || saved.Terrain == "" || saved.Variant == "" || saved.Order == 0 {
			return ErrInvalidSnapshot
		}
		if _, exists := rules[saved.ID]; exists {
			return ErrInvalidSnapshot
		}
		if _, exists := orders[saved.Order]; exists {
			return ErrInvalidSnapshot
		}
		if _, exists := terrains[saved.Terrain]; !exists {
			return ErrInvalidSnapshot
		}

		orders[saved.Order] = struct{}{}
		if saved.Order > maxOrder {
			maxOrder = saved.Order
		}
		rules[saved.ID] = &tileRule{
			id:          saved.ID,
			mask:        saved.Mask,
			terrain:     saved.Terrain,
			variant:     saved.Variant,
			priority:    saved.Priority,
			specificity: saved.Specificity,
			order:       saved.Order,
			enabled:     saved.Enabled,
		}
	}
	if *snapshot.NextOrder <= maxOrder {
		return ErrInvalidSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.defaultVariant = *snapshot.DefaultVariant
	r.rules = rules
	r.terrains = terrains
	r.nextOrder = *snapshot.NextOrder
	r.stats = ResolverStats{
		Queries:       snapshot.Stats.Queries,
		Hits:          snapshot.Stats.Hits,
		Fallbacks:     snapshot.Stats.Fallbacks,
		Invalidations: snapshot.Stats.Invalidations,
	}
	return nil
}

// Stats reports the counters of the resolver.
func (r *TileRuleConflictResolver) Stats() ResolverStats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.stats
}

func (r *TileRuleConflictResolver) matchLocked(mask, terrain string) []string {
	matches := make([]*tileRule, 0)
	for _, rule := range r.rules {
		if rule.enabled && rule.mask == mask && rule.terrain == terrain {
			matches = append(matches, rule)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		left, right := matches[i], matches[j]
		if left.priority != right.priority {
			return left.priority > right.priority
		}
		if left.specificity != right.specificity {
			return left.specificity > right.specificity
		}
		return left.order < right.order
	})

	chain := make([]string, len(matches))
	for i, rule := range matches {
		chain[i] = rule.id
	}
	return chain
}

func (r *TileRuleConflictResolver) invalidateTerrainLocked(state *terrainCache, explicit bool) {
	state.version++
	hadEntries := len(state.entries) != 0
	if hadEntries {
		state.entries = make(map[string]cachedResolution)
	}
	if explicit || hadEntries {
		r.stats.Invalidations++
	}
}

func cloneStrings(values []string) []string {
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}
