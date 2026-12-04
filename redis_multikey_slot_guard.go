package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Slot decision error codes reported by RedisMultikeySlotGuard.
var (
	// ErrEmptyKey reports a request with no keys or with a blank key string.
	// Such a request is void: no slot is computed and no audit entry is kept.
	ErrEmptyKey = errors.New("empty key or empty key set")
	// ErrCrossSlot reports a key set whose slots do not collapse to a single
	// value. A cross-slot decision clears no execution at all.
	ErrCrossSlot = errors.New("keys span more than one slot")
	// ErrSlotOutOfRange reports a slot that fell outside the fixed slot range.
	ErrSlotOutOfRange = errors.New("slot outside the fixed slot range")
	// ErrTooManyKeys reports a key count above the limit given at construction.
	ErrTooManyKeys = errors.New("key count exceeds the configured maximum")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid slot guard snapshot")
)

const (
	// SlotCountValue is the fixed number of slots every computed slot falls in.
	SlotCountValue = 16384
	// MaxSlotValue is the highest slot value the guard will ever report.
	MaxSlotValue = uint16(SlotCountValue - 1)

	reasonCrossSlot = "cross-slot"
	reasonTooMany   = "too-many-keys"
	snapshotVersion = 1
)

// RouteResult describes one adjudication of a key set. Keys and Slots are
// filled in request order whenever the whole set was examined; a request that
// is refused before any slot computation (for example one above the key limit)
// carries no slots. Executed is the number of key segments cleared for
// execution: it equals Keys only for an allowed decision and stays zero for
// every rejection.
type RouteResult struct {
	Keys     int
	Slot     uint16
	Slots    []uint16
	ReadOnly bool
	Marker   string
	Allowed  bool
	Executed int
}

// AuditEntry records one distinct refused request: the number of keys, the
// computed slot set (empty when the request was refused before slot
// computation), the marker view it was judged under, the reason and how many
// times the same request has been refused. Repeated submissions of an
// identical request refresh Repeats instead of adding another entry.
type AuditEntry struct {
	Keys     int      `json:"keys"`
	Slots    []uint16 `json:"slots"`
	Marker   string   `json:"marker"`
	Reason   string   `json:"reason"`
	ReadOnly bool     `json:"readOnly"`
	Repeats  int      `json:"repeats"`
}

// MarkerRejectStats keeps the refusals of one marker view apart.
type MarkerRejectStats struct {
	CrossSlot int
	TooMany   int
}

// SlotGuardStats summarizes the adjudications handled by one guard. Total
// counts requests that reached a decision; requests voided for an empty key
// are not counted. ByMarker holds one view per marker, and the same marker
// name always lands in the same view.
type SlotGuardStats struct {
	Total               int
	Allowed             int
	CrossSlotRejections int
	TooManyRejections   int
	ByMarker            map[string]MarkerRejectStats
}

// RedisMultikeySlotGuard adjudicates a whole key set against the fixed slot
// range: every key is mapped to a slot first, and the request is allowed only
// when the resulting slot set holds a single value. A refusal clears no
// execution. Refusals are audited and counted per marker view so that key
// spaces of different callers stay apart.
type RedisMultikeySlotGuard struct {
	mu sync.Mutex

	maxKeys             int
	total               int
	allowed             int
	rejects             int
	crossSlotRejections int
	tooManyRejections   int

	auditEntries []AuditEntry
	auditKeys    []string
	auditIndex   map[string]int
	byMarker     map[string]MarkerRejectStats
}

// NewRedisMultikeySlotGuard creates a guard that accepts at most maxKeys keys
// in one request. A request holding exactly maxKeys keys is still adjudicated
// over the whole set.
func NewRedisMultikeySlotGuard(maxKeys int) *RedisMultikeySlotGuard {
	if maxKeys < 0 {
		maxKeys = 0
	}
	return &RedisMultikeySlotGuard{
		maxKeys:    maxKeys,
		auditIndex: make(map[string]int),
		byMarker:   make(map[string]MarkerRejectStats),
	}
}

// Route adjudicates one key set. All keys are mapped to slots before the
// decision; a single distinct slot allows the request, two or more distinct
// slots return ErrCrossSlot with no execution. The read-only flag never
// relaxes the cross-slot rule. Hash markers embedded in the keys decide the
// slot.
func (g *RedisMultikeySlotGuard) Route(keys []string, readonly bool) (RouteResult, error) {
	return g.route(keys, "", false, readonly)
}

// RouteWithMarker adjudicates one key set under an explicit marker view. Keys
// that carry no embedded hash marker are mapped through the supplied marker;
// keys that do carry one keep their own marker. Refusals are attributed to the
// supplied marker view.
func (g *RedisMultikeySlotGuard) RouteWithMarker(keys []string, marker string, readonly bool) (RouteResult, error) {
	return g.route(keys, marker, true, readonly)
}

// Slots maps every key to its slot in request order.
func (g *RedisMultikeySlotGuard) Slots(keys []string) ([]uint16, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.validateKeySetLocked(keys); err != nil {
		return nil, err
	}
	return g.computeSlotsLocked(keys, "", false)
}

// DistinctSlots reports how many distinct slots the key set covers.
func (g *RedisMultikeySlotGuard) DistinctSlots(keys []string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.validateKeySetLocked(keys); err != nil {
		return 0, err
	}
	slots, err := g.computeSlotsLocked(keys, "", false)
	if err != nil {
		return 0, err
	}
	return distinctSlotCount(slots), nil
}

// SlotOf maps one key to its slot.
func (g *RedisMultikeySlotGuard) SlotOf(key string) (uint16, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if key == "" {
		return 0, ErrEmptyKey
	}
	if g.maxKeys < 1 {
		return 0, ErrTooManyKeys
	}
	return slotForHash(effectiveHash(key, "", false))
}

// Validate checks a key set without changing any guard state: it reports an
// empty key, a key count above the limit, or slots that do not collapse to a
// single value.
func (g *RedisMultikeySlotGuard) Validate(keys []string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.validateKeySetLocked(keys); err != nil {
		return err
	}
	slots, err := g.computeSlotsLocked(keys, "", false)
	if err != nil {
		return err
	}
	if distinctSlotCount(slots) > 1 {
		return ErrCrossSlot
	}
	return nil
}

// Audit returns the refused requests in first-seen order as isolated copies.
func (g *RedisMultikeySlotGuard) Audit() []AuditEntry {
	g.mu.Lock()
	defer g.mu.Unlock()
	return copyAuditEntries(g.auditEntries)
}

// RejectCount returns the number of refused adjudications since construction
// or the last restore.
func (g *RedisMultikeySlotGuard) RejectCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.rejects
}

// Snapshot serializes the key limit, the allow and refuse counters and the
// audit entries.
func (g *RedisMultikeySlotGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	payload := snapshotPayload{
		Version:          snapshotVersion,
		MaxKeys:          g.maxKeys,
		Total:            g.total,
		Allows:           g.allowed,
		Rejects:          g.rejects,
		CrossSlotRejects: g.crossSlotRejections,
		TooManyRejects:   g.tooManyRejections,
		Audit:            copyAuditEntries(g.auditEntries),
		AuditKeys:        copyStrings(g.auditKeys),
	}
	g.mu.Unlock()

	return json.Marshal(payload)
}

// Restore replaces the guard state with the snapshot content. Snapshot data
// whose counters and audit entries do not agree is rejected as a whole and
// leaves the current state untouched.
func (g *RedisMultikeySlotGuard) Restore(data []byte) error {
	state, err := decodeSnapshot(data)
	if err != nil {
		return ErrInvalidSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.maxKeys = state.maxKeys
	g.total = state.total
	g.allowed = state.allowed
	g.rejects = state.rejects
	g.crossSlotRejections = state.crossSlotRejections
	g.tooManyRejections = state.tooManyRejections
	g.auditEntries = state.auditEntries
	g.auditKeys = state.auditKeys
	g.auditIndex = state.auditIndex
	g.byMarker = state.byMarker
	return nil
}

// Stats returns the allow and refuse counters with one refusal view per
// marker.
func (g *RedisMultikeySlotGuard) Stats() SlotGuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	byMarker := make(map[string]MarkerRejectStats, len(g.byMarker))
	for marker, stats := range g.byMarker {
		byMarker[marker] = stats
	}
	return SlotGuardStats{
		Total:               g.total,
		Allowed:             g.allowed,
		CrossSlotRejections: g.crossSlotRejections,
		TooManyRejections:   g.tooManyRejections,
		ByMarker:            byMarker,
	}
}

func (g *RedisMultikeySlotGuard) route(keys []string, marker string, markerProvided, readonly bool) (RouteResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := validateKeys(keys); err != nil {
		return RouteResult{}, err
	}

	view := markerView(keys, marker, markerProvided)
	res := RouteResult{
		Keys:     len(keys),
		ReadOnly: readonly,
		Marker:   view,
		Allowed:  false,
		Executed: 0,
	}

	if len(keys) > g.maxKeys {
		g.recordRejectionLocked(keys, marker, markerProvided, readonly, view, reasonTooMany, nil)
		return res, ErrTooManyKeys
	}

	slots, err := g.computeSlotsLocked(keys, marker, markerProvided)
	if err != nil {
		return res, err
	}
	res.Slots = slots

	if distinctSlotCount(slots) > 1 {
		g.recordRejectionLocked(keys, marker, markerProvided, readonly, view, reasonCrossSlot, slots)
		return res, ErrCrossSlot
	}

	res.Slot = slots[0]
	res.Allowed = true
	res.Executed = len(keys)
	g.total++
	g.allowed++
	return res, nil
}

func (g *RedisMultikeySlotGuard) validateKeySetLocked(keys []string) error {
	if err := validateKeys(keys); err != nil {
		return err
	}
	if len(keys) > g.maxKeys {
		return ErrTooManyKeys
	}
	return nil
}

func (g *RedisMultikeySlotGuard) computeSlotsLocked(keys []string, marker string, markerProvided bool) ([]uint16, error) {
	slots := make([]uint16, len(keys))
	for i, key := range keys {
		slot, err := slotForHash(effectiveHash(key, marker, markerProvided))
		if err != nil {
			return nil, err
		}
		slots[i] = slot
	}
	return slots, nil
}

func (g *RedisMultikeySlotGuard) recordRejectionLocked(
	keys []string,
	marker string,
	markerProvided bool,
	readonly bool,
	view string,
	reason string,
	slots []uint16,
) {
	if g.auditIndex == nil {
		g.auditIndex = make(map[string]int)
	}
	if g.byMarker == nil {
		g.byMarker = make(map[string]MarkerRejectStats)
	}

	identity := auditIdentity(keys, marker, markerProvided, readonly, view, reason, slots)
	entry := AuditEntry{
		Keys:     len(keys),
		Slots:    copySlots(slots),
		Marker:   view,
		Reason:   reason,
		ReadOnly: readonly,
		Repeats:  1,
	}

	if index, ok := g.auditIndex[identity]; ok {
		g.auditEntries[index].Repeats++
	} else {
		g.auditIndex[identity] = len(g.auditEntries)
		g.auditEntries = append(g.auditEntries, entry)
		g.auditKeys = append(g.auditKeys, identity)
	}

	g.total++
	g.rejects++
	markerStats := g.byMarker[view]
	switch reason {
	case reasonCrossSlot:
		g.crossSlotRejections++
		markerStats.CrossSlot++
	case reasonTooMany:
		g.tooManyRejections++
		markerStats.TooMany++
	}
	g.byMarker[view] = markerStats
}

func validateKeys(keys []string) error {
	if len(keys) == 0 {
		return ErrEmptyKey
	}
	for _, key := range keys {
		if key == "" {
			return ErrEmptyKey
		}
	}
	return nil
}

func distinctSlotCount(slots []uint16) int {
	seen := make(map[uint16]struct{}, len(slots))
	for _, slot := range slots {
		seen[slot] = struct{}{}
	}
	return len(seen)
}

func slotForHash(hash string) (uint16, error) {
	slot := uint16(crc16(hash) % SlotCountValue)
	if uint32(slot) >= SlotCountValue {
		return 0, ErrSlotOutOfRange
	}
	return slot, nil
}

func crc16(value string) uint32 {
	var crc uint32
	for _, b := range []byte(value) {
		crc ^= uint32(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = ((crc << 1) ^ 0x1021) & 0xffff
			} else {
				crc = (crc << 1) & 0xffff
			}
		}
	}
	return crc
}

func effectiveHash(key, marker string, markerProvided bool) string {
	if tag, ok := firstHashTag(key); ok {
		return tag
	}
	if markerProvided {
		if tag, ok := firstHashTag(marker); ok {
			return tag
		}
		if marker != "" {
			return marker
		}
	}
	return key
}

func firstHashTag(key string) (string, bool) {
	open := strings.IndexByte(key, '{')
	if open < 0 {
		return "", false
	}
	closeOffset := strings.IndexByte(key[open+1:], '}')
	if closeOffset < 0 {
		return "", false
	}
	close := open + 1 + closeOffset
	if close == open+1 {
		return "", false
	}
	return key[open+1 : close], true
}

func markerView(keys []string, marker string, markerProvided bool) string {
	if markerProvided {
		if tag, ok := firstHashTag(marker); ok {
			return tag
		}
		return marker
	}

	common := ""
	for i, key := range keys {
		view := ""
		if tag, ok := firstHashTag(key); ok {
			view = tag
		}
		if i == 0 {
			common = view
			continue
		}
		if common != view {
			return ""
		}
	}
	return common
}

func auditIdentity(
	keys []string,
	marker string,
	markerProvided bool,
	readonly bool,
	view string,
	reason string,
	slots []uint16,
) string {
	normalizedMarker := marker
	if markerProvided {
		normalizedMarker = markerView(nil, marker, true)
	}

	digest := sha256.New()
	fmt.Fprintf(
		digest,
		"%t|%t|%d|%d|%d:%s|%d:%s|%d:%s|",
		markerProvided,
		readonly,
		len(keys),
		len(slots),
		len(normalizedMarker),
		normalizedMarker,
		len(view),
		view,
		len(reason),
		reason,
	)
	for _, key := range keys {
		fmt.Fprintf(digest, "%d:%s|", len(key), key)
	}
	for _, slot := range slots {
		fmt.Fprintf(digest, "%d|", slot)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func copySlots(slots []uint16) []uint16 {
	out := make([]uint16, len(slots))
	copy(out, slots)
	return out
}

func copyStrings(values []string) []string {
	out := make([]string, len(values))
	copy(out, values)
	return out
}

func copyAuditEntries(entries []AuditEntry) []AuditEntry {
	out := make([]AuditEntry, len(entries))
	for i, entry := range entries {
		out[i] = entry
		out[i].Slots = copySlots(entry.Slots)
	}
	return out
}

type snapshotPayload struct {
	Version          int          `json:"version"`
	MaxKeys          int          `json:"maxKeys"`
	Total            int          `json:"total"`
	Allows           int          `json:"allows"`
	Rejects          int          `json:"rejects"`
	CrossSlotRejects int          `json:"crossSlotRejects"`
	TooManyRejects   int          `json:"tooManyRejects"`
	Audit            []AuditEntry `json:"audit"`
	AuditKeys        []string     `json:"auditKeys"`
}

type snapshotInput struct {
	Version          *int          `json:"version"`
	MaxKeys          *int          `json:"maxKeys"`
	Total            *int          `json:"total"`
	Allows           *int          `json:"allows"`
	Rejects          *int          `json:"rejects"`
	CrossSlotRejects *int          `json:"crossSlotRejects"`
	TooManyRejects   *int          `json:"tooManyRejects"`
	Audit            *[]AuditEntry `json:"audit"`
	AuditKeys        *[]string     `json:"auditKeys"`
}

type restoredState struct {
	maxKeys             int
	total               int
	allowed             int
	rejects             int
	crossSlotRejections int
	tooManyRejections   int
	auditEntries        []AuditEntry
	auditKeys           []string
	auditIndex          map[string]int
	byMarker            map[string]MarkerRejectStats
}

func decodeSnapshot(data []byte) (*restoredState, error) {
	var input snapshotInput
	if err := json.Unmarshal(data, &input); err != nil {
		return nil, err
	}
	if input.Version == nil || input.MaxKeys == nil || input.Total == nil ||
		input.Allows == nil || input.Rejects == nil || input.CrossSlotRejects == nil ||
		input.TooManyRejects == nil || input.Audit == nil || input.AuditKeys == nil {
		return nil, errors.New("snapshot is missing required fields")
	}
	if *input.Version != snapshotVersion || *input.MaxKeys < 0 ||
		*input.Total < 0 || *input.Allows < 0 || *input.Rejects < 0 ||
		*input.CrossSlotRejects < 0 || *input.TooManyRejects < 0 {
		return nil, errors.New("snapshot has invalid metadata")
	}

	total := int64(*input.Total)
	allows := int64(*input.Allows)
	rejects := int64(*input.Rejects)
	crossSlotRejects := int64(*input.CrossSlotRejects)
	tooManyRejects := int64(*input.TooManyRejects)
	if total != allows+rejects || rejects != crossSlotRejects+tooManyRejects {
		return nil, errors.New("snapshot counters disagree")
	}

	entries := *input.Audit
	identities := *input.AuditKeys
	if len(entries) != len(identities) {
		return nil, errors.New("snapshot audit and identities differ in length")
	}

	auditIndex := make(map[string]int, len(entries))
	byMarker := make(map[string]MarkerRejectStats)
	var repeated, crossSum, tooManySum int64

	for i, entry := range entries {
		identity := identities[i]
		if identity == "" {
			return nil, errors.New("snapshot has an empty audit identity")
		}
		if _, exists := auditIndex[identity]; exists {
			return nil, errors.New("snapshot has a duplicate audit identity")
		}
		if entry.Keys <= 0 || entry.Repeats <= 0 {
			return nil, errors.New("snapshot has an invalid audit entry")
		}

		markerStats := byMarker[entry.Marker]
		switch entry.Reason {
		case reasonCrossSlot:
			if entry.Keys < 2 || entry.Keys > *input.MaxKeys ||
				len(entry.Slots) != entry.Keys || !validCrossSlotEntry(entry.Slots) {
				return nil, errors.New("snapshot has an invalid cross-slot audit entry")
			}
			crossSum += int64(entry.Repeats)
			markerStats.CrossSlot += entry.Repeats
		case reasonTooMany:
			if entry.Keys <= *input.MaxKeys || len(entry.Slots) != 0 {
				return nil, errors.New("snapshot has an invalid too-many-keys audit entry")
			}
			tooManySum += int64(entry.Repeats)
			markerStats.TooMany += entry.Repeats
		default:
			return nil, errors.New("snapshot has an unknown audit reason")
		}
		byMarker[entry.Marker] = markerStats
		repeated += int64(entry.Repeats)
		auditIndex[identity] = i
		entries[i].Slots = copySlots(entry.Slots)
	}

	if repeated != rejects || crossSum != crossSlotRejects || tooManySum != tooManyRejects {
		return nil, errors.New("snapshot audit disagrees with counters")
	}

	return &restoredState{
		maxKeys:             *input.MaxKeys,
		total:               *input.Total,
		allowed:             *input.Allows,
		rejects:             *input.Rejects,
		crossSlotRejections: *input.CrossSlotRejects,
		tooManyRejections:   *input.TooManyRejects,
		auditEntries:        entries,
		auditKeys:           copyStrings(identities),
		auditIndex:          auditIndex,
		byMarker:            byMarker,
	}, nil
}

func validCrossSlotEntry(slots []uint16) bool {
	firstSet := false
	var first uint16
	for _, slot := range slots {
		if uint32(slot) >= SlotCountValue {
			return false
		}
		if !firstSet {
			first = slot
			firstSet = true
			continue
		}
		if slot != first {
			return true
		}
	}
	return false
}
