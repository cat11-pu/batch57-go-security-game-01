package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode"
)

var (
	// ErrObserverExists reports a subscription that is already registered for
	// the same identifier and prefix.
	ErrObserverExists = errors.New("observer is already subscribed to the prefix")
	// ErrObserverUnknown reports an operation on an identifier that has no
	// subscription at all.
	ErrObserverUnknown = errors.New("observer is not subscribed")
	// ErrPrefixInvalid reports an empty prefix or one that is not a well formed
	// setting path.
	ErrPrefixInvalid = errors.New("setting prefix is invalid")
	// ErrValueInvalid reports a blank key or a setting value outside the
	// accepted shape and range.
	ErrValueInvalid = errors.New("setting key or value is invalid")
	// ErrApplyNotFound reports an apply number that was never issued.
	ErrApplyNotFound = errors.New("apply id is not recorded")
	// ErrNoChange reports a batch in which no setting value actually changed.
	ErrNoChange = errors.New("no setting value actually changed")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid notifier snapshot")
)

// SettingChange is one key/value pair submitted as part of an apply batch.
type SettingChange struct {
	Key   string
	Value string
}

// Change is one entry of a change set: the value of one key before and after
// one apply.
type Change struct {
	Key string `json:"key"`
	Old string `json:"old"`
	New string `json:"new"`
}

// ApplyReport summarizes one applied batch: the apply number, the number of
// real changes, the number of notified observers and the number of failed
// deliveries.
type ApplyReport struct {
	ApplyID  int `json:"apply_id"`
	Changed  int `json:"changed"`
	Notified int `json:"notified"`
	Failed   int `json:"failed"`
}

// NotifierStats summarizes the lifetime counters of one notifier.
type NotifierStats struct {
	Applies       int `json:"applies"`
	Notifications int `json:"notifications"`
	Failures      int `json:"failures"`
	Merged        int `json:"merged"`
}

// DeliveryFunc hands one merged change list to a single observer. A non nil
// error marks the delivery as failed for that observer.
type DeliveryFunc func(observerID string, changes []Change) error

const snapshotVersion = 1

type subscriptionRecord struct {
	id     string
	prefix string
}

type subscriptionPair struct {
	id     string
	prefix string
}

type deliveryGroup struct {
	id      string
	changes []Change
}

type deliveryPlan struct {
	groups []deliveryGroup
	merged int
}

type snapshotSubscription struct {
	ID     string `json:"id"`
	Prefix string `json:"prefix"`
}

type snapshotChangeSet struct {
	ApplyID int      `json:"apply_id"`
	Changes []Change `json:"changes"`
}

type snapshotPayload struct {
	Version       int                    `json:"version"`
	Subscriptions []snapshotSubscription `json:"subscriptions"`
	Values        map[string]string      `json:"values"`
	ApplySeq      int                    `json:"apply_seq"`
	ChangeSets    []snapshotChangeSet    `json:"change_sets"`
	Failed        []string               `json:"failed_observers"`
	Stats         NotifierStats          `json:"stats"`
	Last          *ApplyReport           `json:"last_apply"`
}

// SettingsChangesetNotifier holds the current setting values, the ordered
// subscriptions, the per apply change sets and the delivery receipts.
type SettingsChangesetNotifier struct {
	mu sync.Mutex

	delivery DeliveryFunc

	values map[string]string

	subscriptions []subscriptionRecord
	pairIndex     map[subscriptionPair]struct{}

	applySeq   int
	changeSets map[int][]Change

	lastReport ApplyReport
	hasLast    bool

	failedOrder []string
	failedSet   map[string]struct{}

	stats NotifierStats
}

// NewSettingsChangesetNotifier creates an empty notifier.
func NewSettingsChangesetNotifier() *SettingsChangesetNotifier {
	return &SettingsChangesetNotifier{
		values:     make(map[string]string),
		pairIndex:  make(map[subscriptionPair]struct{}),
		changeSets: make(map[int][]Change),
		failedSet:  make(map[string]struct{}),
	}
}

// SetDelivery installs the sink used to hand change lists to observers.
func (n *SettingsChangesetNotifier) SetDelivery(fn DeliveryFunc) {
	n.mu.Lock()
	n.delivery = fn
	n.mu.Unlock()
}

// validPath reports whether path is a well formed dot separated setting
// path: one or more non empty segments built from letters, digits, '_' and
// '-'.
func validPath(path string) bool {
	if path == "" {
		return false
	}
	segments := strings.Split(path, ".")
	for _, segment := range segments {
		if segment == "" {
			return false
		}
		for _, r := range segment {
			if r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r) {
				continue
			}
			return false
		}
	}
	return true
}

// validValue reports whether a submitted value is acceptable: non empty and
// free of control characters such as NUL.
func validValue(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// prefixMatches reports whether key is covered by prefix using exact segment
// boundaries, so prefix "a" matches key "a.b" but not "ab".
func prefixMatches(prefix, key string) bool {
	prefixSegments := strings.Split(prefix, ".")
	keySegments := strings.Split(key, ".")
	if len(keySegments) < len(prefixSegments) {
		return false
	}
	for i, segment := range prefixSegments {
		if keySegments[i] != segment {
			return false
		}
	}
	return true
}

// Subscribe registers one observer for one setting prefix. Identifier and
// prefix pairs are unique; the same identifier may register several prefixes.
func (n *SettingsChangesetNotifier) Subscribe(id, prefix string) error {
	if !validPath(prefix) {
		return ErrPrefixInvalid
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	pair := subscriptionPair{id: id, prefix: prefix}
	if _, exists := n.pairIndex[pair]; exists {
		return ErrObserverExists
	}
	n.pairIndex[pair] = struct{}{}
	n.subscriptions = append(n.subscriptions, subscriptionRecord{id: id, prefix: prefix})
	return nil
}

// Unsubscribe removes every subscription of one identifier.
func (n *SettingsChangesetNotifier) Unsubscribe(id string) error {
	n.mu.Lock()
	defer n.mu.Unlock()

	remaining := make([]subscriptionRecord, 0, len(n.subscriptions))
	removed := 0
	for _, record := range n.subscriptions {
		if record.id == id {
			delete(n.pairIndex, subscriptionPair{id: record.id, prefix: record.prefix})
			removed++
			continue
		}
		remaining = append(remaining, record)
	}
	if removed == 0 {
		return ErrObserverUnknown
	}
	n.subscriptions = remaining
	return nil
}

// planDeliveriesLocked builds the single merged delivery per observer.
// Groups are ordered by the observer's first registration record and each
// group's changes stay sorted by key with every covered key present once.
func (n *SettingsChangesetNotifier) planDeliveriesLocked(changes []Change) deliveryPlan {
	observerOrder := make([]string, 0, len(n.subscriptions))
	seenObserver := make(map[string]struct{}, len(n.subscriptions))
	prefixesByObserver := make(map[string][]string)
	for _, record := range n.subscriptions {
		if _, seen := seenObserver[record.id]; !seen {
			seenObserver[record.id] = struct{}{}
			observerOrder = append(observerOrder, record.id)
		}
		prefixesByObserver[record.id] = append(prefixesByObserver[record.id], record.prefix)
	}

	plan := deliveryPlan{}
	for _, id := range observerOrder {
		prefixes := prefixesByObserver[id]

		hitRecords := 0
		for _, prefix := range prefixes {
			for _, change := range changes {
				if prefixMatches(prefix, change.Key) {
					hitRecords++
					break
				}
			}
		}
		if hitRecords > 1 {
			plan.merged += hitRecords - 1
		}

		groupChanges := make([]Change, 0)
		for _, change := range changes {
			for _, prefix := range prefixes {
				if prefixMatches(prefix, change.Key) {
					groupChanges = append(groupChanges, Change{
						Key: change.Key,
						Old: change.Old,
						New: change.New,
					})
					break
				}
			}
		}
		if len(groupChanges) == 0 {
			continue
		}
		plan.groups = append(plan.groups, deliveryGroup{id: id, changes: groupChanges})
	}
	return plan
}

// Apply validates one batch, computes the change set against the current
// values, commits it under one apply number and notifies the observers in
// registration order.
func (n *SettingsChangesetNotifier) Apply(changes []SettingChange) (ApplyReport, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	batchValues := make(map[string]string, len(changes))
	for _, change := range changes {
		if !validPath(change.Key) || !validValue(change.Value) {
			return ApplyReport{}, ErrValueInvalid
		}
		batchValues[change.Key] = change.Value
	}

	keys := make([]string, 0, len(batchValues))
	for key := range batchValues {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	diff := make([]Change, 0, len(keys))
	for _, key := range keys {
		newValue := batchValues[key]
		oldValue := n.values[key]
		if oldValue == newValue {
			continue
		}
		diff = append(diff, Change{Key: key, Old: oldValue, New: newValue})
	}
	if len(diff) == 0 {
		return ApplyReport{}, ErrNoChange
	}

	n.applySeq++
	applyID := n.applySeq
	for _, entry := range diff {
		n.values[entry.Key] = entry.New
	}
	storedChangeSet := make([]Change, len(diff))
	copy(storedChangeSet, diff)
	n.changeSets[applyID] = storedChangeSet
	n.stats.Applies++

	plan := n.planDeliveriesLocked(diff)
	notified := 0
	failed := 0
	failedIDs := make([]string, 0)
	for _, group := range plan.groups {
		if n.delivery == nil {
			break
		}
		if err := n.delivery(group.id, group.changes); err != nil {
			failed++
			failedIDs = append(failedIDs, group.id)
			continue
		}
		notified++
	}

	for _, id := range failedIDs {
		if _, recorded := n.failedSet[id]; !recorded {
			n.failedSet[id] = struct{}{}
			n.failedOrder = append(n.failedOrder, id)
		}
	}

	n.stats.Notifications += notified
	n.stats.Failures += failed
	n.stats.Merged += plan.merged

	report := ApplyReport{
		ApplyID:  applyID,
		Changed:  len(diff),
		Notified: notified,
		Failed:   failed,
	}
	n.lastReport = report
	n.hasLast = true
	return report, nil
}

// LastApply reports the most recent successful apply.
func (n *SettingsChangesetNotifier) LastApply() (ApplyReport, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.lastReport, n.hasLast
}

// ChangeSet returns a copy of the change set recorded for one apply number.
func (n *SettingsChangesetNotifier) ChangeSet(applyID int) ([]Change, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	stored, ok := n.changeSets[applyID]
	if !ok {
		return nil, ErrApplyNotFound
	}
	out := make([]Change, len(stored))
	copy(out, stored)
	return out, nil
}

// Observers lists the identifiers registered for one exact prefix in
// registration order.
func (n *SettingsChangesetNotifier) Observers(prefix string) ([]string, error) {
	if !validPath(prefix) {
		return nil, ErrPrefixInvalid
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	ids := make([]string, 0)
	for _, record := range n.subscriptions {
		if record.prefix == prefix {
			ids = append(ids, record.id)
		}
	}
	return ids, nil
}

// Failed reports the identifiers that have at least one failed delivery, in
// the order of their first failure.
func (n *SettingsChangesetNotifier) Failed() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]string, len(n.failedOrder))
	copy(out, n.failedOrder)
	return out
}

// Stats summarizes applies, deliveries, failures and merged deliveries.
func (n *SettingsChangesetNotifier) Stats() NotifierStats {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.stats
}

// Reset clears subscriptions, values, apply numbers, change sets, receipts and
// counters. The installed delivery sink is configuration and is retained.
func (n *SettingsChangesetNotifier) Reset() {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.values = make(map[string]string)
	n.subscriptions = nil
	n.pairIndex = make(map[subscriptionPair]struct{})
	n.applySeq = 0
	n.changeSets = make(map[int][]Change)
	n.lastReport = ApplyReport{}
	n.hasLast = false
	n.failedOrder = nil
	n.failedSet = make(map[string]struct{})
	n.stats = NotifierStats{}
}

// Snapshot serializes the subscriptions, current values, apply number, change
// sets, delivery receipts and counters.
func (n *SettingsChangesetNotifier) Snapshot() ([]byte, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	payload := snapshotPayload{
		Version:       snapshotVersion,
		Subscriptions: make([]snapshotSubscription, 0, len(n.subscriptions)),
		Values:        make(map[string]string, len(n.values)),
		ApplySeq:      n.applySeq,
		ChangeSets:    make([]snapshotChangeSet, 0, len(n.changeSets)),
		Failed:        append([]string(nil), n.failedOrder...),
		Stats:         n.stats,
	}
	for _, record := range n.subscriptions {
		payload.Subscriptions = append(payload.Subscriptions, snapshotSubscription{
			ID:     record.id,
			Prefix: record.prefix,
		})
	}
	for key, value := range n.values {
		payload.Values[key] = value
	}

	applyIDs := make([]int, 0, len(n.changeSets))
	for applyID := range n.changeSets {
		applyIDs = append(applyIDs, applyID)
	}
	sort.Ints(applyIDs)
	for _, applyID := range applyIDs {
		stored := n.changeSets[applyID]
		changes := make([]Change, len(stored))
		copy(changes, stored)
		payload.ChangeSets = append(payload.ChangeSets, snapshotChangeSet{
			ApplyID: applyID,
			Changes: changes,
		})
	}
	if n.hasLast {
		report := n.lastReport
		payload.Last = &report
	}

	return json.Marshal(payload)
}

func validateSnapshotPayload(payload *snapshotPayload) error {
	if payload.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	if payload.ApplySeq < 0 ||
		payload.Stats.Applies < 0 || payload.Stats.Notifications < 0 ||
		payload.Stats.Failures < 0 || payload.Stats.Merged < 0 {
		return ErrInvalidSnapshot
	}
	if payload.Stats.Applies != payload.ApplySeq {
		return ErrInvalidSnapshot
	}

	pairs := make(map[subscriptionPair]struct{}, len(payload.Subscriptions))
	for _, subscription := range payload.Subscriptions {
		if !validPath(subscription.Prefix) {
			return ErrInvalidSnapshot
		}
		pair := subscriptionPair{id: subscription.ID, prefix: subscription.Prefix}
		if _, duplicate := pairs[pair]; duplicate {
			return ErrInvalidSnapshot
		}
		pairs[pair] = struct{}{}
	}

	for key, value := range payload.Values {
		if !validPath(key) || !validValue(value) {
			return ErrInvalidSnapshot
		}
	}

	seenChangeSets := make(map[int]struct{}, len(payload.ChangeSets))
	latestChanged := 0
	for _, changeSet := range payload.ChangeSets {
		applyID := changeSet.ApplyID
		if applyID < 1 || applyID > payload.ApplySeq {
			return ErrInvalidSnapshot
		}
		if _, duplicate := seenChangeSets[applyID]; duplicate {
			return ErrInvalidSnapshot
		}
		seenChangeSets[applyID] = struct{}{}
		if len(changeSet.Changes) == 0 {
			return ErrInvalidSnapshot
		}
		previousKey := ""
		for index, change := range changeSet.Changes {
			if !validPath(change.Key) || !validValue(change.New) {
				return ErrInvalidSnapshot
			}
			if change.Old != "" && !validValue(change.Old) {
				return ErrInvalidSnapshot
			}
			if index > 0 && change.Key <= previousKey {
				return ErrInvalidSnapshot
			}
			previousKey = change.Key
		}
		if applyID == payload.ApplySeq {
			latestChanged = len(changeSet.Changes)
		}
	}
	if len(seenChangeSets) != payload.ApplySeq {
		return ErrInvalidSnapshot
	}

	failedIDs := make(map[string]struct{}, len(payload.Failed))
	for _, id := range payload.Failed {
		if _, duplicate := failedIDs[id]; duplicate {
			return ErrInvalidSnapshot
		}
		failedIDs[id] = struct{}{}
	}

	if payload.Last != nil {
		if payload.ApplySeq == 0 || payload.Last.ApplyID != payload.ApplySeq {
			return ErrInvalidSnapshot
		}
		if payload.Last.Changed != latestChanged || payload.Last.Notified < 0 || payload.Last.Failed < 0 {
			return ErrInvalidSnapshot
		}
	} else if payload.ApplySeq > 0 {
		return ErrInvalidSnapshot
	}

	return nil
}

// Restore replaces the notifier state with the snapshot content. Invalid
// snapshots are rejected before the current state is touched.
func (n *SettingsChangesetNotifier) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}

	payload := snapshotPayload{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return ErrInvalidSnapshot
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrInvalidSnapshot
	}
	if err := validateSnapshotPayload(&payload); err != nil {
		return err
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	n.subscriptions = make([]subscriptionRecord, 0, len(payload.Subscriptions))
	n.pairIndex = make(map[subscriptionPair]struct{}, len(payload.Subscriptions))
	for _, subscription := range payload.Subscriptions {
		pair := subscriptionPair{id: subscription.ID, prefix: subscription.Prefix}
		n.pairIndex[pair] = struct{}{}
		n.subscriptions = append(n.subscriptions, subscriptionRecord{
			id:     subscription.ID,
			prefix: subscription.Prefix,
		})
	}

	n.values = make(map[string]string, len(payload.Values))
	for key, value := range payload.Values {
		n.values[key] = value
	}

	n.applySeq = payload.ApplySeq
	n.changeSets = make(map[int][]Change, len(payload.ChangeSets))
	for _, changeSet := range payload.ChangeSets {
		changes := make([]Change, len(changeSet.Changes))
		copy(changes, changeSet.Changes)
		n.changeSets[changeSet.ApplyID] = changes
	}

	n.failedOrder = append([]string(nil), payload.Failed...)
	n.failedSet = make(map[string]struct{}, len(n.failedOrder))
	for _, id := range n.failedOrder {
		n.failedSet[id] = struct{}{}
	}

	n.stats = payload.Stats
	if payload.Last != nil {
		n.lastReport = *payload.Last
		n.hasLast = true
	} else {
		n.lastReport = ApplyReport{}
		n.hasLast = false
	}

	return nil
}
