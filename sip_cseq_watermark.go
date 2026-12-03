package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrDialogNotFound reports a dialog identifier with no registered
	// watermark record, including a request for an unknown dialog that does
	// not carry the dialog-establishing method.
	ErrDialogNotFound = errors.New("dialog not found")
	// ErrCSeqDuplicate reports a request whose sequence number equals the
	// watermark already recorded for its direction.
	ErrCSeqDuplicate = errors.New("duplicate request sequence number")
	// ErrCSeqBackwards reports a request whose sequence number is below the
	// watermark already recorded for its direction.
	ErrCSeqBackwards = errors.New("request sequence number went backwards")
	// ErrDialogTerminated reports a dialog whose watermarks are sealed and
	// which accepts no further requests.
	ErrDialogTerminated = errors.New("dialog is terminated")
	// ErrAckMismatch reports a confirmation whose sequence number does not
	// match the request it is confirming.
	ErrAckMismatch = errors.New("confirmation sequence number does not match")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid watermark snapshot")
	// ErrInvalidDirection reports a direction other than the two directions of
	// a dialog.
	ErrInvalidDirection = errors.New("invalid dialog direction")
)

// The two directions of a dialog. Each direction keeps its own watermark.
const (
	// DirOut is the direction of the requests sent by the side that
	// established the dialog.
	DirOut = "out"
	// DirIn is the opposite direction of the dialog.
	DirIn = "in"
)

// MethodInvite is the dialog-establishing method. The first INVITE seen for an
// unknown dialog registers that dialog.
const MethodInvite = "INVITE"

// Reasons recorded for refusals in the session audit of a dialog.
const (
	AuditDuplicate   = "duplicate"
	AuditBackwards   = "backwards"
	AuditTerminated  = "terminated"
	AuditAckMismatch = "ack_mismatch"
)

// AuditEntry is one refusal kept in the session audit of a dialog.
type AuditEntry struct {
	DialogID string
	Dir      string
	Method   string
	CSeq     uint32
	Reason   string
}

// CseqStats summarizes the dialogs and decisions held by one watermark table.
type CseqStats struct {
	Dialogs    int
	Active     int
	Terminated int
	Admitted   int
	Acks       int
	Duplicates int
	Backwards  int
}

// SipCseqWatermark keeps one strictly increasing request sequence watermark per
// dialog and per direction, confirms requests with their matching
// acknowledgement and seals a dialog when it terminates.
type SipCseqWatermark struct{}

// NewSipCseqWatermark creates an empty watermark table.
func NewSipCseqWatermark() *SipCseqWatermark {
	return &SipCseqWatermark{}
}

// Admit checks one in-dialog request against the watermark of its direction.
// The first INVITE of an unknown dialog registers the dialog and is accepted
// in that direction; an unknown dialog refuses every other method with
// ErrDialogNotFound and no watermark is created. A registered dialog accepts
// the first request of each direction, then only a sequence number strictly
// above that direction's watermark advances it. A duplicate or backwards
// sequence number is refused without advancing, and a terminated dialog
// refuses every request.
func (s *SipCseqWatermark) Admit(dialogID, dir, method string, cseq uint32) error {
	return errNotImplemented
}

// Watermark reports the current watermark of one direction. An unused
// direction reports zero with no error; a terminated dialog reports the sealed
// value. An unknown dialog reports ErrDialogNotFound.
func (s *SipCseqWatermark) Watermark(dialogID, dir string) (uint32, error) {
	return 0, errNotImplemented
}

// AcceptAck accepts the confirmation of the most recently admitted INVITE of a
// dialog. The sequence number must equal that INVITE's sequence number and the
// call never advances a watermark. It records the last confirmed request
// number. An unknown dialog reports ErrDialogNotFound and a terminated dialog
// refuses the confirmation.
func (s *SipCseqWatermark) AcceptAck(dialogID string, cseq uint32) error {
	return errNotImplemented
}

// LastAck reports the sequence number of the last confirmed request. A dialog
// with no accepted confirmation yet reports zero with no error; an unknown
// dialog reports ErrDialogNotFound.
func (s *SipCseqWatermark) LastAck(dialogID string) (uint32, error) {
	return 0, errNotImplemented
}

// IsTerminated reports whether a dialog has been terminated. An unknown dialog
// is not terminated.
func (s *SipCseqWatermark) IsTerminated(dialogID string) bool {
	return false
}

// Reset clears both direction watermarks and the confirmation record of an
// unterminated dialog so that its next requests are accepted again. An unknown
// dialog reports ErrDialogNotFound; a terminated dialog refuses the reset and
// keeps its sealed values.
func (s *SipCseqWatermark) Reset(dialogID string) error {
	return errNotImplemented
}

// Terminate seals a dialog: both watermarks and the confirmation record stay
// readable at their last values while every further request is refused. An
// unknown dialog reports ErrDialogNotFound.
func (s *SipCseqWatermark) Terminate(dialogID string) error {
	return errNotImplemented
}

// Violations returns a copy of the refusal audit of a dialog in the order the
// refusals happened. An unknown dialog reports no entries.
func (s *SipCseqWatermark) Violations(dialogID string) []AuditEntry {
	return nil
}

// Stats summarizes registered dialogs and the decisions taken so far.
func (s *SipCseqWatermark) Stats() CseqStats {
	return CseqStats{}
}

// Snapshot serializes the watermarks of both directions, the confirmation
// record and the termination mark of every dialog.
func (s *SipCseqWatermark) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the table contents with a snapshot. Data that cannot be
// restored leaves the current table untouched.
func (s *SipCseqWatermark) Restore(data []byte) error {
	return errNotImplemented
}
