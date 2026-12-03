// Package task models a scrolling subtitle window for a live replay player.
//
// The window shows one sentence at a time, reveals characters at a configured
// rate, and keeps a bounded waiting sequence. A newly arrived sentence may only
// cut the visible sentence after it has satisfied its readable minimum, and a
// cut sentence is never shown again. When the window reaches the end of a page
// it wraps to a fresh page without keeping rows from the previous page.
package task

import "errors"

var errNotImplemented = errors.New("not implemented")

var (
	// ErrLineNotFound reports an unknown sentence number, including one that
	// was never accepted by the window.
	ErrLineNotFound = errors.New("SRL_LINE_NOT_FOUND")
	// ErrLineDuplicate reports a sentence number that the window already knows,
	// including sentences that have finished or were cut.
	ErrLineDuplicate = errors.New("SRL_LINE_DUPLICATE")
	// ErrInvalidWindow reports window geometry, capacity or pacing
	// configuration that cannot describe a usable window.
	ErrInvalidWindow = errors.New("SRL_INVALID_WINDOW")
	// ErrCutForbidden reports a cut request for a sentence that is not visible
	// or has not yet reached its readable minimum.
	ErrCutForbidden = errors.New("SRL_CUT_FORBIDDEN")
	// ErrPendingFull reports a normal sentence that cannot be admitted because
	// the waiting sequence is full and no droppable entry ranks below it.
	ErrPendingFull = errors.New("SRL_PENDING_FULL")
	// ErrForcedProtected reports a forced sentence that cannot be admitted
	// because every waiting entry is protected.
	ErrForcedProtected = errors.New("SRL_FORCED_PROTECTED")
	// ErrInvalidRate reports a word rate that is zero or negative.
	ErrInvalidRate = errors.New("SRL_INVALID_RATE")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("SRL_INVALID_SNAPSHOT")
)

// Sentence states reported by the window.
const (
	// StateWaiting marks a sentence that sits in the waiting sequence.
	StateWaiting = "waiting"
	// StateDisplaying marks the sentence currently revealed on screen.
	StateDisplaying = "displaying"
	// StateFading marks a cut sentence whose fade out is still running.
	StateFading = "fading"
	// StateCut marks a sentence removed by a cut.
	StateCut = "cut"
	// StateFinished marks a sentence that ended naturally.
	StateFinished = "finished"
	// StateDropped marks an entry that never reached the screen.
	StateDropped = "dropped"
)

// Reasons recorded for entries that never reached the screen.
const (
	// DropReasonNoRoom records a normal sentence that ranked last when the
	// waiting sequence was full.
	DropReasonNoRoom = "pending sequence is full and the new line ranks last"
	// DropReasonReplaced records a waiting entry replaced by a higher priority
	// normal sentence.
	DropReasonReplaced = "replaced by a higher priority line"
	// DropReasonForced records a waiting entry replaced by a forced sentence.
	DropReasonForced = "replaced by a forced line"
	// DropReasonProtected records a forced sentence rejected because every
	// waiting entry is protected.
	DropReasonProtected = "forced line rejected because every pending entry is protected"
)

// Config carries the geometry and pacing policy of one window.
type Config struct {
	// Width is the number of characters the window shows per row.
	Width int
	// Rows is the number of rows in one window page. Width times Rows is the
	// number of cells in a page.
	Rows int
	// PendingLimit is the greatest number of waiting sentences.
	PendingLimit int
	// FadeFrames is the number of frames a cut sentence spends fading out.
	FadeFrames int
	// HoldFrames is the number of extra frames a fully revealed sentence stays
	// on screen before it ends naturally.
	HoldFrames int
}

// Cue is one subtitle sentence submitted to the window.
type Cue struct {
	LineID   string
	Text     string
	Priority int
	Forced   bool
}

// Line is the state of one accepted sentence, including sentences that left
// the window during a tick.
type Line struct {
	LineID   string
	Text     string
	Priority int
	Forced   bool
	State    string
	Revealed int
	Frame    int64
}

// Display is one on screen line returned by Promote.
type Display struct {
	LineID   string
	Text     string
	Priority int
	Forced   bool
	Revealed int
	Frame    int64
}

// LineView describes one waiting or dropped entry.
type LineView struct {
	LineID   string
	Priority int
	Forced   bool
	Arrival  int64
	State    string
	Reason   string
}

// WindowStats summarizes one window at the current frame.
type WindowStats struct {
	Displayed int
	Fading    int
	Waiting   int
	Cut       int
	Completed int
	Dropped   int
	Page      int
	Cursor    int
	RowsUsed  int
	Frame     int64
}

// SubtitleRollWindow is a frame driven rolling subtitle window with one line on
// screen at a time and a bounded waiting sequence.
type SubtitleRollWindow struct {
	cfg Config
}

// NewSubtitleRollWindow creates a window with the given geometry and pacing
// policy. Configuration that cannot describe a usable window is kept and every
// mutating call reports ErrInvalidWindow.
func NewSubtitleRollWindow(cfg Config) *SubtitleRollWindow {
	return &SubtitleRollWindow{cfg: cfg}
}

// AddLine submits one sentence. A sentence that arrives while the window is idle
// and nothing is waiting starts displaying immediately; otherwise it joins the
// waiting sequence, subject to the priority aware overflow policy. A repeated
// sentence number reports ErrLineDuplicate.
func (w *SubtitleRollWindow) AddLine(cue Cue) error {
	return errNotImplemented
}

// Tick advances the window by n frames and returns every line that left the
// window during those frames, either naturally or by a finished cut fade.
func (w *SubtitleRollWindow) Tick(n int) ([]Line, error) {
	return nil, errNotImplemented
}

// Cut asks to end the visible sentence now. A cut is allowed only after the
// sentence has reached its readable minimum and no fade is running; otherwise
// it reports ErrCutForbidden. A cut sentence is never displayed again.
func (w *SubtitleRollWindow) Cut(lineID string) error {
	return errNotImplemented
}

// Promote moves the highest ranked waiting sentence onto the screen when no
// line is displaying or fading, and reports whether a line was promoted.
func (w *SubtitleRollWindow) Promote() (Display, bool) {
	return Display{}, false
}

// Pending returns the waiting sequence ordered by priority and arrival frame.
func (w *SubtitleRollWindow) Pending() []LineView {
	return nil
}

// PendingLimit reports the greatest number of waiting sentences.
func (w *SubtitleRollWindow) PendingLimit() int {
	return 0
}

// SetWordRate sets how many characters are revealed per frame.
func (w *SubtitleRollWindow) SetWordRate(charsPerTick int) error {
	return errNotImplemented
}

// Remaining reports how many frames the sentence still needs to finish being
// revealed at the current word rate.
func (w *SubtitleRollWindow) Remaining(lineID string) (int, bool) {
	return 0, false
}

// Reset clears the window, the waiting sequence and every cut mark.
func (w *SubtitleRollWindow) Reset() error {
	return errNotImplemented
}

// Snapshot serializes the window cursor, the waiting sequence and the cut
// marks.
func (w *SubtitleRollWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window with a snapshot. Data that is corrupt or
// carries a different version reports ErrInvalidSnapshot and leaves the window
// untouched.
func (w *SubtitleRollWindow) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the window, its waiting sequence and its counters.
func (w *SubtitleRollWindow) Stats() WindowStats {
	return WindowStats{}
}

// Dropped returns the entries that never reached the screen, with the reason
// recorded for each of them.
func (w *SubtitleRollWindow) Dropped() []LineView {
	return nil
}
