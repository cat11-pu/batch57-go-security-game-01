package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrDialogNotFound reports a dialog triple that has no record in the set.
	ErrDialogNotFound = errors.New("early dialog not found")
	// ErrDialogTerminated reports a dialog that already reached a final state
	// and therefore no longer accepts in-dialog signalling.
	ErrDialogTerminated = errors.New("early dialog is already concluded")
	// ErrDialogLimit reports that the number of live early dialogs reached the
	// ceiling fixed by the constructor.
	ErrDialogLimit = errors.New("early dialog limit reached")
	// ErrOutOfOrder reports a provisional response whose sequence number is
	// below the value already recorded for the dialog.
	ErrOutOfOrder = errors.New("provisional response out of order")
	// ErrInvalidIdentity reports a blank call identifier or tag.
	ErrInvalidIdentity = errors.New("invalid dialog identity")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid early dialog snapshot")
)

// DialogState is the stage of one early dialog branch.
type DialogState string

const (
	// DialogEarly is a branch that has only seen provisional responses.
	DialogEarly DialogState = "early"
	// DialogConfirmed is the branch selected by a 2xx final response.
	DialogConfirmed DialogState = "confirmed"
	// DialogTerminated is a branch that concluded without being selected.
	DialogTerminated DialogState = "terminated"
)

// DialogView is the observable state of one branch.
type DialogView struct {
	CallID      string
	LocalTag    string
	RemoteTag   string
	LocalCSeq   int
	RecordRoute []string
	State       DialogState
	Reason      string
}

// DialogStats summarizes the dialogs held by one set.
type DialogStats struct {
	Dialogs    int
	Confirmed  int
	Terminated int
	Rejected   int
}

// SipEarlyDialogSet groups the early dialogs of a call and keeps at most one
// confirmed branch per call.
type SipEarlyDialogSet struct {
	maxDialogs int
}

// NewSipEarlyDialogSet creates a set with a fixed ceiling on the number of
// live early dialogs.
func NewSipEarlyDialogSet(maxDialogs int) *SipEarlyDialogSet {
	return &SipEarlyDialogSet{maxDialogs: maxDialogs}
}

// OnProvisional records one provisional response for a branch. The first
// response of a triple opens an early dialog; later ones only refresh it.
func (s *SipEarlyDialogSet) OnProvisional(callID, localTag, remoteTag string, cseq int, recordRoute []string) error {
	return errNotImplemented
}

// OnFinal2xx confirms one branch and concludes every other early branch of
// the same call.
func (s *SipEarlyDialogSet) OnFinal2xx(callID, localTag, remoteTag string, cseq int) error {
	return errNotImplemented
}

// OnFinalNon2xx concludes the early branches of a call that ends without a
// 2xx final response.
func (s *SipEarlyDialogSet) OnFinalNon2xx(callID, localTag string, cseq int) error {
	return errNotImplemented
}

// OnAck accepts an acknowledgement for the confirmed branch of a call.
func (s *SipEarlyDialogSet) OnAck(callID, localTag, remoteTag string, cseq int) error {
	return errNotImplemented
}

// Match reports one branch by its triple.
func (s *SipEarlyDialogSet) Match(callID, localTag, remoteTag string) (DialogView, error) {
	return DialogView{}, errNotImplemented
}

// Branches lists every branch of a call ordered by remote tag.
func (s *SipEarlyDialogSet) Branches(callID, localTag string) ([]DialogView, error) {
	return nil, errNotImplemented
}

// State reports the stage of one branch.
func (s *SipEarlyDialogSet) State(callID, localTag, remoteTag string) (DialogState, error) {
	return "", errNotImplemented
}

// Terminate concludes one branch locally.
func (s *SipEarlyDialogSet) Terminate(callID, localTag, remoteTag string) error {
	return errNotImplemented
}

// Snapshot serializes every branch, route set, sequence number and counter.
func (s *SipEarlyDialogSet) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the set contents with a snapshot.
func (s *SipEarlyDialogSet) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the set counters.
func (s *SipEarlyDialogSet) Stats() DialogStats {
	return DialogStats{}
}
