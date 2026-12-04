package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrTagInvalid reports an empty language tag, an empty segment or
	// characters outside the accepted set.
	ErrTagInvalid = errors.New("LFC_TAG_INVALID")
	// ErrEmptyValue reports a lookup whose matching entries were all empty
	// or blank and that found no usable value on any lower level.
	ErrEmptyValue = errors.New("LFC_EMPTY_VALUE")
	// ErrDefaultMissing reports a catalog whose effective default language
	// has no registered entry table.
	ErrDefaultMissing = errors.New("LFC_DEFAULT_MISSING")
	// ErrTagUnregistered reports an operation on a language tag that has no
	// registered entries.
	ErrTagUnregistered = errors.New("LFC_TAG_UNREGISTERED")
	// ErrDepthExceeded reports a fallback walk that needs more levels than
	// the configured depth cap allows.
	ErrDepthExceeded = errors.New("LFC_DEPTH_EXCEEDED")
	// ErrCycle reports a fallback link that would make a lookup loop.
	ErrCycle = errors.New("LFC_CYCLE")
	// ErrKeyMissing reports a lookup that found no usable entry on any
	// level of the fallback path.
	ErrKeyMissing = errors.New("LFC_KEY_MISSING")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("LFC_INVALID_SNAPSHOT")
)

// DefaultMaxDepth is the fallback depth used when NewLocaleCatalog receives
// a non-positive cap.
const DefaultMaxDepth = 8

const snapshotVersion = 1

// LocaleFallbackCatalog keeps the per-tag entry tables of one game build,
// resolves keys along the tag fallback path and records the level that
// supplied each answer. The zero value is not usable; create catalogs with
// NewLocaleCatalog.
type LocaleFallbackCatalog struct {
	mu sync.Mutex

	defaultTag string
	maxDepth   int

	// tables holds the registered entry table per tag.
	tables map[string]map[string]string

	// fallbacks holds explicit successor links that override tag truncation.
	fallbacks map[string]string

	// disabled marks tags that are skipped while resolving.
	disabled map[string]bool

	// hitLevels records the winning level for each (query tag, key).
	hitLevels map[string]map[string]string

	// missing records the keys that failed to resolve for each query tag.
	missing map[string]map[string]struct{}
}

// NewLocaleCatalog creates an empty catalog whose lookups terminate at
// defaultTag. maxDepth caps how many levels one lookup may visit; values
// below one fall back to DefaultMaxDepth.
func NewLocaleCatalog(defaultTag string, maxDepth int) *LocaleFallbackCatalog {
	if maxDepth < 1 {
		maxDepth = DefaultMaxDepth
	}
	return &LocaleFallbackCatalog{
		defaultTag: defaultTag,
		maxDepth:   maxDepth,
		tables:     make(map[string]map[string]string),
		fallbacks:  make(map[string]string),
		disabled:   make(map[string]bool),
		hitLevels:  make(map[string]map[string]string),
		missing:    make(map[string]map[string]struct{}),
	}
}

// validateTag checks the tag grammar: one or more ASCII alphanumeric
// segments joined by single hyphens.
func validateTag(tag string) error {
	if tag == "" {
		return ErrTagInvalid
	}
	for _, segment := range strings.Split(tag, "-") {
		if segment == "" {
			return ErrTagInvalid
		}
		for i := 0; i < len(segment); i++ {
			ch := segment[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
				(ch >= '0' && ch <= '9')) {
				return ErrTagInvalid
			}
		}
	}
	return nil
}

// truncateTag removes the rightmost hyphen segment. It returns false when
// the tag has no parent segment.
func truncateTag(tag string) (string, bool) {
	index := strings.LastIndexByte(tag, '-')
	if index <= 0 {
		return "", false
	}
	return tag[:index], true
}

// depthLimit returns the effective level cap.
func (c *LocaleFallbackCatalog) depthLimit() int {
	if c.maxDepth < 1 {
		return DefaultMaxDepth
	}
	return c.maxDepth
}

// successorLocked returns the next level a walk from tag visits. Explicit
// links win; otherwise the tag is truncated; a base language falls through
// to the configured default, which is the terminal level. The caller holds
// c.mu.
func (c *LocaleFallbackCatalog) successorLocked(tag string) string {
	if next, ok := c.fallbacks[tag]; ok {
		return next
	}
	if parent, ok := truncateTag(tag); ok {
		return parent
	}
	return c.defaultTag
}

// Register stores the entries of one language tag. A repeated registration
// replaces the previous table of that tag.
func (c *LocaleFallbackCatalog) Register(tag string, entries map[string]string) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	table := make(map[string]string, len(entries))
	for key, value := range entries {
		table[key] = value
	}
	c.tables[tag] = table
	return nil
}

// SetFallback sets the explicit next level used instead of the truncation
// step of tag. The setting is rejected when it would make the effective
// fallback graph loop; the catalog keeps its previous state on rejection.
func (c *LocaleFallbackCatalog) SetFallback(tag, next string) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	if err := validateTag(next); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	proposed := make(map[string]string, len(c.fallbacks)+1)
	for source, target := range c.fallbacks {
		proposed[source] = target
	}
	proposed[tag] = next
	if fallbackGraphHasCycle(c.defaultTag, proposed) {
		return ErrCycle
	}

	c.fallbacks[tag] = next
	return nil
}

// SetDefault makes tag the terminal language of the fallback path.
func (c *LocaleFallbackCatalog) SetDefault(tag string) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.tables[tag]; !ok {
		return ErrTagUnregistered
	}
	c.defaultTag = tag
	return nil
}

// Resolve walks the fallback path of tag and returns the value of key from
// the first level that holds a usable (non-blank) entry.
func (c *LocaleFallbackCatalog) Resolve(tag, key string) (string, error) {
	if err := validateTag(tag); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	value, _, err := c.resolveLocked(tag, key)
	return value, err
}

// HitLevel reports the level that supplied the value Resolve would return
// for tag and key.
func (c *LocaleFallbackCatalog) HitLevel(tag, key string) (string, error) {
	if err := validateTag(tag); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, level, err := c.resolveLocked(tag, key)
	return level, err
}

// resolveLocked performs one deterministic walk and maintains the hit and
// missing records. The caller holds c.mu.
func (c *LocaleFallbackCatalog) resolveLocked(tag, key string) (string, string, error) {
	if _, ok := c.tables[c.defaultTag]; !ok {
		return "", "", ErrDefaultMissing
	}

	limit := c.depthLimit()
	visited := make(map[string]struct{})
	current := tag
	depth := 0
	blankSeen := false

	for {
		depth++
		if depth > limit {
			return "", "", ErrDepthExceeded
		}
		if _, repeated := visited[current]; repeated {
			return "", "", ErrCycle
		}
		visited[current] = struct{}{}

		if !c.disabled[current] {
			if table, registered := c.tables[current]; registered {
				if raw, present := table[key]; present {
					if strings.TrimSpace(raw) != "" {
						c.recordHitLocked(tag, key, current)
						return raw, current, nil
					}
					blankSeen = true
				}
			}
		}

		if current == c.defaultTag {
			break
		}
		current = c.successorLocked(current)
	}

	c.recordMissingLocked(tag, key)
	if blankSeen {
		return "", "", ErrEmptyValue
	}
	return "", "", ErrKeyMissing
}

// recordHitLocked stores the winning level and clears any stale missing
// marker for the same query tag and key. The caller holds c.mu.
func (c *LocaleFallbackCatalog) recordHitLocked(queryTag, key, level string) {
	if c.hitLevels[queryTag] == nil {
		c.hitLevels[queryTag] = make(map[string]string)
	}
	c.hitLevels[queryTag][key] = level

	if keys, ok := c.missing[queryTag]; ok {
		delete(keys, key)
		if len(keys) == 0 {
			delete(c.missing, queryTag)
		}
	}
}

// recordMissingLocked marks a key as unresolved and clears any stale hit
// record for it. The caller holds c.mu.
func (c *LocaleFallbackCatalog) recordMissingLocked(queryTag, key string) {
	if c.missing[queryTag] == nil {
		c.missing[queryTag] = make(map[string]struct{})
	}
	c.missing[queryTag][key] = struct{}{}

	if hits, ok := c.hitLevels[queryTag]; ok {
		delete(hits, key)
		if len(hits) == 0 {
			delete(c.hitLevels, queryTag)
		}
	}
}

// Missing returns the keys that failed to resolve for tag, in a fixed
// ascending order.
func (c *LocaleFallbackCatalog) Missing(tag string) []string {
	if err := validateTag(tag); err != nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	keys := make([]string, 0, len(c.missing[tag]))
	for key := range c.missing[tag] {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Disable removes one registered tag from lookups until it is enabled
// again.
func (c *LocaleFallbackCatalog) Disable(tag string) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.tables[tag]; !ok {
		return ErrTagUnregistered
	}
	c.disabled[tag] = true
	return nil
}

// Enable puts a disabled tag back on the fallback path with its original
// table.
func (c *LocaleFallbackCatalog) Enable(tag string) error {
	if err := validateTag(tag); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.tables[tag]; !ok {
		return ErrTagUnregistered
	}
	delete(c.disabled, tag)
	return nil
}

// snapshotPayload is the serialized representation of a catalog.
type snapshotPayload struct {
	Version    int                          `json:"version"`
	DefaultTag string                       `json:"default_tag"`
	Tables     map[string]map[string]string `json:"tables"`
	Fallbacks  map[string]string            `json:"fallbacks"`
	Disabled   []string                     `json:"disabled"`
	HitLevels  map[string]map[string]string `json:"hit_levels"`
	Missing    map[string][]string          `json:"missing"`
}

// Snapshot serializes the catalog, its default language, explicit fallback
// chain, disabled tags, hit levels and missing key sets.
func (c *LocaleFallbackCatalog) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	payload := snapshotPayload{
		Version:    snapshotVersion,
		DefaultTag: c.defaultTag,
		Tables:     cloneTableMap(c.tables),
		Fallbacks:  cloneStringMap(c.fallbacks),
		Disabled:   sortedDisabledTags(c.disabled),
		HitLevels:  cloneNestedStringMap(c.hitLevels),
		Missing:    missingSetsToSlices(c.missing),
	}
	return json.Marshal(payload)
}

// Restore loads catalog state from data. Invalid data is rejected without
// touching the live catalog; on success the whole state is swapped in
// atomically.
func (c *LocaleFallbackCatalog) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshotPayload(&payload); err != nil {
		return err
	}

	tables := cloneTableMap(payload.Tables)
	fallbacks := cloneStringMap(payload.Fallbacks)
	disabled := make(map[string]bool, len(payload.Disabled))
	for _, tag := range payload.Disabled {
		disabled[tag] = true
	}
	hitLevels := cloneNestedStringMap(payload.HitLevels)
	missing := make(map[string]map[string]struct{}, len(payload.Missing))
	for queryTag, keys := range payload.Missing {
		set := make(map[string]struct{}, len(keys))
		for _, key := range keys {
			set[key] = struct{}{}
		}
		missing[queryTag] = set
	}

	c.mu.Lock()
	c.defaultTag = payload.DefaultTag
	c.tables = tables
	c.fallbacks = fallbacks
	c.disabled = disabled
	c.hitLevels = hitLevels
	c.missing = missing
	c.mu.Unlock()
	return nil
}

// validateSnapshotPayload checks the structural and invariant rules of a
// snapshot before it is allowed to replace the live catalog.
func validateSnapshotPayload(payload *snapshotPayload) error {
	if payload.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if err := validateTag(payload.DefaultTag); err != nil {
		return ErrInvalidSnapshot
	}
	for tag := range payload.Tables {
		if err := validateTag(tag); err != nil {
			return ErrInvalidSnapshot
		}
	}
	for source, target := range payload.Fallbacks {
		if err := validateTag(source); err != nil {
			return ErrInvalidSnapshot
		}
		if err := validateTag(target); err != nil {
			return ErrInvalidSnapshot
		}
	}
	for _, tag := range payload.Disabled {
		if err := validateTag(tag); err != nil {
			return ErrInvalidSnapshot
		}
		if _, registered := payload.Tables[tag]; !registered {
			return ErrInvalidSnapshot
		}
	}
	for queryTag, hits := range payload.HitLevels {
		if err := validateTag(queryTag); err != nil {
			return ErrInvalidSnapshot
		}
		for _, level := range hits {
			if err := validateTag(level); err != nil {
				return ErrInvalidSnapshot
			}
		}
	}
	for queryTag := range payload.Missing {
		if err := validateTag(queryTag); err != nil {
			return ErrInvalidSnapshot
		}
	}
	if fallbackGraphHasCycle(payload.DefaultTag, payload.Fallbacks) {
		return ErrInvalidSnapshot
	}
	return nil
}

// fallbackGraphHasCycle reports whether the effective successor graph
// (explicit links override truncation; the default tag is terminal)
// contains a loop. Truncation alone only shortens tags, so every loop must
// contain at least one explicit link whose source is used as a start.
func fallbackGraphHasCycle(defaultTag string, fallbacks map[string]string) bool {
	for start := range fallbacks {
		seen := make(map[string]struct{})
		current := start
		for {
			if _, repeated := seen[current]; repeated {
				return true
			}
			seen[current] = struct{}{}
			if current == defaultTag {
				break
			}
			if next, explicit := fallbacks[current]; explicit {
				current = next
				continue
			}
			if parent, ok := truncateTag(current); ok {
				current = parent
				continue
			}
			current = defaultTag
		}
	}
	return false
}

func cloneTableMap(in map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(in))
	for tag, table := range in {
		copied := make(map[string]string, len(table))
		for key, value := range table {
			copied[key] = value
		}
		out[tag] = copied
	}
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneNestedStringMap(in map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(in))
	for outer, inner := range in {
		copied := make(map[string]string, len(inner))
		for key, value := range inner {
			copied[key] = value
		}
		out[outer] = copied
	}
	return out
}

func sortedDisabledTags(disabled map[string]bool) []string {
	tags := make([]string, 0, len(disabled))
	for tag, isDisabled := range disabled {
		if isDisabled {
			tags = append(tags, tag)
		}
	}
	sort.Strings(tags)
	return tags
}

func missingSetsToSlices(missing map[string]map[string]struct{}) map[string][]string {
	out := make(map[string][]string, len(missing))
	for tag, set := range missing {
		keys := make([]string, 0, len(set))
		for key := range set {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out[tag] = keys
	}
	return out
}
