package task

import "errors"

var (
	errNotImplemented = errors.New("not implemented")

	// ErrTagInvalid reports an empty language tag, an empty segment or
	// characters outside the accepted set.
	ErrTagInvalid = errors.New("LFC_TAG_INVALID")
	// ErrEmptyValue reports a lookup whose matching entries were all empty
	// or blank and that found no usable value on any lower level.
	ErrEmptyValue = errors.New("LFC_EMPTY_VALUE")
	// ErrDefaultMissing reports a catalog that has no usable default
	// language, or an attempt to remove the effective default.
	ErrDefaultMissing = errors.New("LFC_DEFAULT_MISSING")
	// ErrTagUnregistered reports an operation on a language tag that has no
	// registered entries.
	ErrTagUnregistered = errors.New("LFC_TAG_UNREGISTERED")
	// ErrDepthExceeded reports a fallback path longer than the configured
	// depth cap.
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

// LocaleFallbackCatalog keeps the per-tag entry tables of one game build,
// resolves keys along the tag fallback path and records the level that
// supplied each answer. The zero value is not usable; create catalogs with
// NewLocaleCatalog.
type LocaleFallbackCatalog struct {
	defaultTag string
	maxDepth   int
}

// NewLocaleCatalog creates an empty catalog whose lookups terminate at
// defaultTag. maxDepth caps how many levels one lookup may visit; values
// below one fall back to DefaultMaxDepth.
func NewLocaleCatalog(defaultTag string, maxDepth int) *LocaleFallbackCatalog {
	return &LocaleFallbackCatalog{defaultTag: defaultTag, maxDepth: maxDepth}
}

// Register stores the entries of one language tag. A repeated registration
// replaces the previous table of that tag.
func (c *LocaleFallbackCatalog) Register(tag string, entries map[string]string) error {
	return errNotImplemented
}

// SetFallback sets the explicit next level used before the truncation step
// of tag. The setting is rejected when it would make the lookup loop.
func (c *LocaleFallbackCatalog) SetFallback(tag, next string) error {
	return errNotImplemented
}

// SetDefault makes tag the terminal language of the fallback path.
func (c *LocaleFallbackCatalog) SetDefault(tag string) error {
	return errNotImplemented
}

// Resolve walks the fallback path of tag and returns the value of key from
// the first level that holds a usable entry.
func (c *LocaleFallbackCatalog) Resolve(tag, key string) (string, error) {
	return "", errNotImplemented
}

// HitLevel reports the level that supplied the value Resolve would return
// for tag and key.
func (c *LocaleFallbackCatalog) HitLevel(tag, key string) (string, error) {
	return "", errNotImplemented
}

// Missing returns the keys that failed to resolve for tag, in a fixed
// ascending order.
func (c *LocaleFallbackCatalog) Missing(tag string) []string {
	return nil
}

// Disable removes one registered tag from lookups until it is enabled
// again.
func (c *LocaleFallbackCatalog) Disable(tag string) error {
	return errNotImplemented
}

// Enable puts a disabled tag back on the fallback path with its original
// table.
func (c *LocaleFallbackCatalog) Enable(tag string) error {
	return errNotImplemented
}

// Snapshot serializes the catalog, its fallback links, disabled tags, hit
// levels and missing keys.
func (c *LocaleFallbackCatalog) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore loads catalog state from data. Invalid data is rejected without
// touching the live catalog.
func (c *LocaleFallbackCatalog) Restore(data []byte) error {
	return errNotImplemented
}
