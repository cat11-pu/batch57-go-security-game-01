package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// SettingsChangesetNotifier holds the current setting values, the ordered
// subscriptions, the per apply change sets and the delivery receipts.
type SettingsChangesetNotifier struct {
	delivery DeliveryFunc
}

// NewSettingsChangesetNotifier creates an empty notifier.
func NewSettingsChangesetNotifier() *SettingsChangesetNotifier {
	return &SettingsChangesetNotifier{}
}

// SetDelivery installs the sink used to hand change lists to observers.
func (n *SettingsChangesetNotifier) SetDelivery(fn DeliveryFunc) {
	n.delivery = fn
}

// Subscribe registers one observer for one setting prefix. Identifier and
// prefix pairs are unique; the same identifier may register several prefixes.
func (n *SettingsChangesetNotifier) Subscribe(id, prefix string) error {
	return errNotImplemented
}

// Unsubscribe removes every subscription of one identifier.
func (n *SettingsChangesetNotifier) Unsubscribe(id string) error {
	return errNotImplemented
}

// Apply validates one batch, computes the change set against the current
// values, commits it under one apply number and notifies the observers in
// registration order.
func (n *SettingsChangesetNotifier) Apply(changes []SettingChange) (ApplyReport, error) {
	return ApplyReport{}, errNotImplemented
}

// LastApply reports the most recent successful apply.
func (n *SettingsChangesetNotifier) LastApply() (ApplyReport, bool) {
	return ApplyReport{}, false
}

// ChangeSet returns a copy of the change set recorded for one apply number.
func (n *SettingsChangesetNotifier) ChangeSet(applyID int) ([]Change, error) {
	return nil, errNotImplemented
}

// Observers lists the identifiers registered for one exact prefix in
// registration order.
func (n *SettingsChangesetNotifier) Observers(prefix string) ([]string, error) {
	return nil, errNotImplemented
}

// Failed reports the identifiers that have at least one failed delivery, in
// the order of their first failure.
func (n *SettingsChangesetNotifier) Failed() []string {
	return nil
}

// Snapshot serializes the subscriptions, current values, apply number, change
// sets and delivery receipts.
func (n *SettingsChangesetNotifier) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the notifier state with the snapshot content.
func (n *SettingsChangesetNotifier) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes applies, deliveries, failures and merged deliveries.
func (n *SettingsChangesetNotifier) Stats() NotifierStats {
	return NotifierStats{}
}

// Reset clears subscriptions, values, apply numbers, change sets, receipts and
// counters.
func (n *SettingsChangesetNotifier) Reset() {
}
