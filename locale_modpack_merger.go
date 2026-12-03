package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrBaseMissing reports a base catalog lookup before any base was loaded.
	ErrBaseMissing = errors.New("base catalog is not loaded")
	// ErrBaseLoaded reports a second attempt to load the base catalog.
	ErrBaseLoaded = errors.New("base catalog is already loaded")
	// ErrPackDuplicate reports a pack id that is already loaded.
	ErrPackDuplicate = errors.New("pack id is already loaded")
	// ErrPackMissing reports an unknown pack, a missing dependency or a pack
	// that other packs still require.
	ErrPackMissing = errors.New("pack is not loaded")
	// ErrPackCycle reports a dependency cycle among loaded packs.
	ErrPackCycle = errors.New("pack dependency cycle")
	// ErrPriorityInvalid reports a priority outside the allowed range.
	ErrPriorityInvalid = errors.New("pack priority is invalid")
	// ErrKeyMissing reports a key carried by neither the base catalog nor a
	// loaded pack.
	ErrKeyMissing = errors.New("catalog key is missing")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid merger snapshot")
	// ErrPackLimit reports a pack that exceeds the constructed pack count or
	// per-pack entry count.
	ErrPackLimit = errors.New("pack exceeds merger limits")
)

// Stats summarizes the catalogs and packs held by one merger.
type Stats struct {
	BaseEntries int
	PackEntries int
	Packs       int
	Keys        int
}

// LocaleModpackMerger merges a base locale catalog with prioritized mod packs
// into one stable entry view.
type LocaleModpackMerger struct {
	maxPacks          int
	maxEntriesPerPack int
}

// NewLocaleModpackMerger creates an empty merger. Priorities accepted by the
// merger lie between zero and maxPacks inclusive; maxPacks also caps the number
// of loaded packs and maxEntriesPerPack caps the entries of one pack.
func NewLocaleModpackMerger(maxPacks, maxEntriesPerPack int) *LocaleModpackMerger {
	return &LocaleModpackMerger{maxPacks: maxPacks, maxEntriesPerPack: maxEntriesPerPack}
}

// LoadBase installs the base catalog. The base catalog can be loaded only once.
func (m *LocaleModpackMerger) LoadBase(entries map[string]string) error {
	return errNotImplemented
}

// AddPack loads one mod pack with an explicit priority and the pack ids it
// requires. Dependencies must already be loaded.
func (m *LocaleModpackMerger) AddPack(id string, priority int, entries map[string]string, requires []string) error {
	return errNotImplemented
}

// RemovePack unloads one pack and recalculates the entry view.
func (m *LocaleModpackMerger) RemovePack(id string) error {
	return errNotImplemented
}

// Resolve reports the effective value and the covering pack id of one key. An
// empty pack id means the value comes from the base catalog.
func (m *LocaleModpackMerger) Resolve(key string) (string, string, error) {
	return "", "", errNotImplemented
}

// Sources lists the pack ids that cover one key, ordered by priority.
func (m *LocaleModpackMerger) Sources(key string) []string {
	return nil
}

// Packs lists the loaded pack ids.
func (m *LocaleModpackMerger) Packs() []string {
	return nil
}

// SetPriority changes the priority of a loaded pack and recalculates the view.
func (m *LocaleModpackMerger) SetPriority(id string, priority int) error {
	return errNotImplemented
}

// Missing reports dependencies of one pack that are not loaded.
func (m *LocaleModpackMerger) Missing(id string) ([]string, error) {
	return nil, errNotImplemented
}

// Snapshot serializes the base catalog, packs, priorities, dependencies and
// effective sources.
func (m *LocaleModpackMerger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the merger state with the snapshot content.
func (m *LocaleModpackMerger) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the catalogs and packs held by the merger.
func (m *LocaleModpackMerger) Stats() Stats {
	return Stats{}
}
