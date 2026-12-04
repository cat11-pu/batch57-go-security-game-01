package task

import (
	"encoding/json"
	"errors"
	"sync"
)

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

// directionState is the watermark of one dialog direction. Seen is false until
// the first request in that direction is admitted.
type directionState struct {
	Seen      bool   `json:"seen"`
	Watermark uint32 `json:"watermark"`
}

// dialogState is everything kept for one dialog.
type dialogState struct {
	Out        directionState `json:"out"`
	In         directionState `json:"in"`
	HasInvite  bool           `json:"has_invite"`
	LastInvite uint32         `json:"last_invite"`
	HasAck     bool           `json:"has_ack"`
	LastAck    uint32         `json:"last_ack"`
	Terminated bool           `json:"terminated"`
	Violations []AuditEntry   `json:"violations"`
}

// decisionCounters accumulates the per-table decision counts reported in Stats.
type decisionCounters struct {
	Admitted   int `json:"admitted"`
	Acks       int `json:"acks"`
	Duplicates int `json:"duplicates"`
	Backwards  int `json:"backwards"`
}

// snapshotFormat is the on-the-wire representation used by Snapshot and Restore.
type snapshotFormat struct {
	Version int                     `json:"version"`
	Dialogs map[string]*dialogState `json:"dialogs"`
	Stats   decisionCounters        `json:"stats"`
}

const snapshotVersion = 1

func validDirection(dir string) bool {
	return dir == DirOut || dir == DirIn
}

// SipCseqWatermark keeps one strictly increasing request sequence watermark per
// dialog and per direction, confirms requests with their matching
// acknowledgement and seals a dialog when it terminates.
type SipCseqWatermark struct {
	mu      sync.RWMutex
	dialogs map[string]*dialogState
	stats   decisionCounters
}

// NewSipCseqWatermark creates an empty watermark table.
func NewSipCseqWatermark() *SipCseqWatermark {
	return &SipCseqWatermark{dialogs: make(map[string]*dialogState)}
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
	if !validDirection(dir) {
		return ErrInvalidDirection
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	d, ok := s.dialogs[dialogID]
	if !ok {
		// Only the dialog-establishing INVITE may register an unknown
		// dialog; every other method is refused and creates no state.
		if method != MethodInvite {
			return ErrDialogNotFound
		}
		d = &dialogState{Violations: make([]AuditEntry, 0)}
		s.dialogs[dialogID] = d
	}

	if d.Terminated {
		d.Violations = append(d.Violations, AuditEntry{
			DialogID: dialogID,
			Dir:      dir,
			Method:   method,
			CSeq:     cseq,
			Reason:   AuditTerminated,
		})
		return ErrDialogTerminated
	}

	ds := &d.Out
	if dir == DirIn {
		ds = &d.In
	}

	if !ds.Seen {
		ds.Seen = true
		ds.Watermark = cseq
	} else if cseq == ds.Watermark {
		s.stats.Duplicates++
		d.Violations = append(d.Violations, AuditEntry{
			DialogID: dialogID,
			Dir:      dir,
			Method:   method,
			CSeq:     cseq,
			Reason:   AuditDuplicate,
		})
		return ErrCSeqDuplicate
	} else if cseq < ds.Watermark {
		s.stats.Backwards++
		d.Violations = append(d.Violations, AuditEntry{
			DialogID: dialogID,
			Dir:      dir,
			Method:   method,
			CSeq:     cseq,
			Reason:   AuditBackwards,
		})
		return ErrCSeqBackwards
	} else {
		ds.Watermark = cseq
	}

	s.stats.Admitted++
	if method == MethodInvite {
		d.HasInvite = true
		d.LastInvite = cseq
	}
	return nil
}

// Watermark reports the current watermark of one direction. An unused
// direction reports zero with no error; a terminated dialog reports the sealed
// value. An unknown dialog reports ErrDialogNotFound.
func (s *SipCseqWatermark) Watermark(dialogID, dir string) (uint32, error) {
	if !validDirection(dir) {
		return 0, ErrInvalidDirection
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	d, ok := s.dialogs[dialogID]
	if !ok {
		return 0, ErrDialogNotFound
	}
	if dir == DirIn {
		return d.In.Watermark, nil
	}
	return d.Out.Watermark, nil
}

// AcceptAck accepts the confirmation of the most recently admitted INVITE of a
// dialog. The sequence number must equal that INVITE's sequence number and the
// call never advances a watermark. It records the last confirmed request
// number. An unknown dialog reports ErrDialogNotFound and a terminated dialog
// refuses the confirmation.
func (s *SipCseqWatermark) AcceptAck(dialogID string, cseq uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	d, ok := s.dialogs[dialogID]
	if !ok {
		return ErrDialogNotFound
	}
	if d.Terminated {
		return ErrDialogTerminated
	}
	if !d.HasInvite || cseq != d.LastInvite {
		d.Violations = append(d.Violations, AuditEntry{
			DialogID: dialogID,
			Method:   "ACK",
			CSeq:     cseq,
			Reason:   AuditAckMismatch,
		})
		return ErrAckMismatch
	}

	d.HasAck = true
	d.LastAck = cseq
	s.stats.Acks++
	return nil
}

// LastAck reports the sequence number of the last confirmed request. A dialog
// with no accepted confirmation yet reports zero with no error; an unknown
// dialog reports ErrDialogNotFound.
func (s *SipCseqWatermark) LastAck(dialogID string) (uint32, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	d, ok := s.dialogs[dialogID]
	if !ok {
		return 0, ErrDialogNotFound
	}
	return d.LastAck, nil
}

// IsTerminated reports whether a dialog has been terminated. An unknown dialog
// is not terminated.
func (s *SipCseqWatermark) IsTerminated(dialogID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	d, ok := s.dialogs[dialogID]
	return ok && d.Terminated
}

// Reset clears both direction watermarks and the confirmation record of an
// unterminated dialog so that its next requests are accepted again. An unknown
// dialog reports ErrDialogNotFound; a terminated dialog refuses the reset and
// keeps its sealed values.
func (s *SipCseqWatermark) Reset(dialogID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	d, ok := s.dialogs[dialogID]
	if !ok {
		return ErrDialogNotFound
	}
	if d.Terminated {
		return ErrDialogTerminated
	}

	d.Out = directionState{}
	d.In = directionState{}
	d.HasInvite = false
	d.LastInvite = 0
	d.HasAck = false
	d.LastAck = 0
	return nil
}

// Terminate seals a dialog: both watermarks and the confirmation record stay
// readable at their last values while every further request is refused. An
// unknown dialog reports ErrDialogNotFound.
func (s *SipCseqWatermark) Terminate(dialogID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	d, ok := s.dialogs[dialogID]
	if !ok {
		return ErrDialogNotFound
	}
	d.Terminated = true
	return nil
}

// Violations returns a copy of the refusal audit of a dialog in the order the
// refusals happened. An unknown dialog reports no entries.
func (s *SipCseqWatermark) Violations(dialogID string) []AuditEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	d, ok := s.dialogs[dialogID]
	if !ok || len(d.Violations) == 0 {
		return make([]AuditEntry, 0)
	}
	out := make([]AuditEntry, len(d.Violations))
	copy(out, d.Violations)
	return out
}

// Stats summarizes registered dialogs and the decisions taken so far.
func (s *SipCseqWatermark) Stats() CseqStats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	stats := CseqStats{
		Dialogs:    len(s.dialogs),
		Admitted:   s.stats.Admitted,
		Acks:       s.stats.Acks,
		Duplicates: s.stats.Duplicates,
		Backwards:  s.stats.Backwards,
	}
	for _, d := range s.dialogs {
		if d.Terminated {
			stats.Terminated++
		} else {
			stats.Active++
		}
	}
	return stats
}

// Snapshot serializes the watermarks of both directions, the confirmation
// record and the termination mark of every dialog.
func (s *SipCseqWatermark) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	dialogs := make(map[string]*dialogState, len(s.dialogs))
	for id, d := range s.dialogs {
		copied := *d
		if copied.Violations != nil {
			copied.Violations = append(make([]AuditEntry, 0, len(d.Violations)), d.Violations...)
		}
		dialogs[id] = &copied
	}

	return json.Marshal(snapshotFormat{
		Version: snapshotVersion,
		Dialogs: dialogs,
		Stats:   s.stats,
	})
}

// Restore replaces the table contents with a snapshot. Data that cannot be
// restored leaves the current table untouched.
func (s *SipCseqWatermark) Restore(data []byte) error {
	var snap snapshotFormat
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}
	if snap.Version != snapshotVersion || snap.Dialogs == nil {
		return ErrInvalidSnapshot
	}
	for id, d := range snap.Dialogs {
		if id == "" || d == nil {
			return ErrInvalidSnapshot
		}
		if !validDirectionState(d.Out) || !validDirectionState(d.In) {
			return ErrInvalidSnapshot
		}
		if d.Violations == nil {
			d.Violations = make([]AuditEntry, 0)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.dialogs = snap.Dialogs
	s.stats = snap.Stats
	return nil
}

// validDirectionState checks a direction record decoded from a snapshot.
func validDirectionState(ds directionState) bool {
	if !ds.Seen && ds.Watermark != 0 {
		return false
	}
	return true
}
