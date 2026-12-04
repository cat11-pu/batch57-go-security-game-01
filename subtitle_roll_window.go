// Package task models a scrolling subtitle window for a live replay player.
//
// The window shows one sentence at a time, reveals characters at a configured
// rate, and keeps a bounded waiting sequence. A newly arrived sentence may only
// cut the visible sentence after it has satisfied its readable minimum, and a
// cut sentence is never shown again. When the window reaches the end of a page
// it wraps to a fresh page without keeping rows from the previous page.
package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"unicode/utf8"
)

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
	mu sync.Mutex

	cfg      Config
	wordRate int

	frame    int64
	page     int64
	cursor   int64
	rowsUsed int

	current *lineRecord
	pending []*lineRecord
	lines   map[string]*lineRecord
	dropped []LineView
	nextSeq int64

	cutCount       int
	completedCount int
	droppedCount   int
}

const snapshotVersion = 1

type lineRecord struct {
	cue          Cue
	state        string
	revealed     int
	arrivalFrame int64
	arrivalSeq   int64
	framesShown  int
	holdLeft     int
	fadeLeft     int
	reason       string
}

type lineSnapshot struct {
	Cue          Cue    `json:"cue"`
	State        string `json:"state"`
	Revealed     int    `json:"revealed"`
	ArrivalFrame int64  `json:"arrival_frame"`
	ArrivalSeq   int64  `json:"arrival_seq"`
	FramesShown  int    `json:"frames_shown"`
	HoldLeft     int    `json:"hold_left"`
	FadeLeft     int    `json:"fade_left"`
	Reason       string `json:"reason,omitempty"`
}

type subtitleSnapshot struct {
	Version        int            `json:"version"`
	Config         Config         `json:"config"`
	WordRate       int            `json:"word_rate"`
	Frame          int64          `json:"frame"`
	Page           int64          `json:"page"`
	Cursor         int64          `json:"cursor"`
	RowsUsed       int            `json:"rows_used"`
	HasCurrent     bool           `json:"has_current"`
	CurrentID      string         `json:"current_id,omitempty"`
	PendingIDs     []string       `json:"pending_ids"`
	Lines          []lineSnapshot `json:"lines"`
	Dropped        []LineView     `json:"dropped"`
	NextSeq        int64          `json:"next_seq"`
	CutCount       int            `json:"cut_count"`
	CompletedCount int            `json:"completed_count"`
	DroppedCount   int            `json:"dropped_count"`
	CutIDs         []string       `json:"cut_ids"`
}

// NewSubtitleRollWindow creates a window with the given geometry and pacing
// policy. Configuration that cannot describe a usable window is kept and every
// mutating call reports ErrInvalidWindow.
func NewSubtitleRollWindow(cfg Config) *SubtitleRollWindow {
	return &SubtitleRollWindow{
		cfg:      cfg,
		wordRate: 1,
		lines:    make(map[string]*lineRecord),
	}
}

// AddLine submits one sentence. A sentence that arrives while the window is idle
// and nothing is waiting starts displaying immediately; otherwise it joins the
// waiting sequence, subject to the priority aware overflow policy. A repeated
// sentence number reports ErrLineDuplicate.
func (w *SubtitleRollWindow) AddLine(cue Cue) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.validateLocked(); err != nil {
		return err
	}
	if _, exists := w.lines[cue.LineID]; exists {
		return ErrLineDuplicate
	}

	rec := &lineRecord{
		cue:          cue,
		state:        StateWaiting,
		arrivalFrame: w.frame,
		arrivalSeq:   w.nextSeq,
		holdLeft:     w.cfg.HoldFrames,
	}
	w.nextSeq++
	w.lines[cue.LineID] = rec

	if w.current == nil && len(w.pending) == 0 {
		w.startDisplayLocked(rec)
		return nil
	}
	if err := w.enqueueLocked(rec); err != nil {
		return err
	}
	if w.current != nil && w.canCutLocked(w.current) {
		w.beginCutLocked(w.current)
	}
	return nil
}

// Tick advances the window by n frames and returns every line that left the
// window during those frames, either naturally or by a finished cut fade.
func (w *SubtitleRollWindow) Tick(n int) ([]Line, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.validateLocked(); err != nil {
		return nil, err
	}
	if n <= 0 {
		return nil, nil
	}

	var left []Line
	for i := 0; i < n; i++ {
		w.frame++
		w.advanceCursorLocked()
		if w.current == nil {
			continue
		}

		rec := w.current
		switch rec.state {
		case StateDisplaying:
			rec.framesShown++
			textLen := utf8.RuneCountInString(rec.cue.Text)
			wasComplete := rec.revealed >= textLen
			if rec.revealed < textLen {
				rec.revealed += w.wordRate
				if rec.revealed > textLen {
					rec.revealed = textLen
				}
			}
			if rec.revealed >= textLen {
				if wasComplete {
					if rec.holdLeft > 0 {
						rec.holdLeft--
					}
					if rec.holdLeft == 0 {
						left = append(left, w.finishLineLocked(rec, StateFinished))
						continue
					}
				} else if rec.holdLeft == 0 {
					left = append(left, w.finishLineLocked(rec, StateFinished))
					continue
				}
			}
			w.rowsUsed = w.rowsOnPageLocked(rec.revealed)
		case StateFading:
			if rec.fadeLeft > 0 {
				rec.fadeLeft--
			}
			if rec.fadeLeft == 0 {
				left = append(left, w.finishLineLocked(rec, StateCut))
			}
		}
	}
	return left, nil
}

// Cut asks to end the visible sentence now. A cut is allowed only after the
// sentence has reached its readable minimum and no fade is running; otherwise
// it reports ErrCutForbidden. A cut sentence is never displayed again.
func (w *SubtitleRollWindow) Cut(lineID string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.validateLocked(); err != nil {
		return err
	}
	rec, exists := w.lines[lineID]
	if !exists {
		return ErrLineNotFound
	}
	if w.current != rec || rec.state != StateDisplaying || !w.canCutLocked(rec) {
		return ErrCutForbidden
	}
	w.beginCutLocked(rec)
	return nil
}

// Promote moves the highest ranked waiting sentence onto the screen when no
// line is displaying or fading, and reports whether a line was promoted.
func (w *SubtitleRollWindow) Promote() (Display, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.validateLocked() != nil || w.current != nil || len(w.pending) == 0 {
		return Display{}, false
	}

	w.sortPendingLocked()
	rec := w.pending[0]
	w.pending = w.pending[1:]
	w.startDisplayLocked(rec)
	return Display{
		LineID:   rec.cue.LineID,
		Text:     rec.cue.Text,
		Priority: rec.cue.Priority,
		Forced:   rec.cue.Forced,
		Revealed: rec.revealed,
		Frame:    w.frame,
	}, true
}

// Pending returns the waiting sequence ordered by priority and arrival frame.
func (w *SubtitleRollWindow) Pending() []LineView {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.sortPendingLocked()
	views := make([]LineView, 0, len(w.pending))
	for _, rec := range w.pending {
		views = append(views, LineView{
			LineID:   rec.cue.LineID,
			Priority: rec.cue.Priority,
			Forced:   rec.cue.Forced,
			Arrival:  rec.arrivalFrame,
			State:    StateWaiting,
		})
	}
	return views
}

// PendingLimit reports the greatest number of waiting sentences.
func (w *SubtitleRollWindow) PendingLimit() int {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.cfg.PendingLimit
}

// SetWordRate sets how many characters are revealed per frame.
func (w *SubtitleRollWindow) SetWordRate(charsPerTick int) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if charsPerTick <= 0 {
		return ErrInvalidRate
	}
	if err := w.validateLocked(); err != nil {
		return err
	}
	w.wordRate = charsPerTick
	return nil
}

// Remaining reports how many frames the sentence still needs to finish being
// revealed at the current word rate.
func (w *SubtitleRollWindow) Remaining(lineID string) (int, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	rec, exists := w.lines[lineID]
	if !exists {
		return 0, false
	}
	if rec.state == StateDisplaying || rec.state == StateWaiting {
		unrevealed := utf8.RuneCountInString(rec.cue.Text) - rec.revealed
		if unrevealed <= 0 {
			return 0, true
		}
		return (unrevealed + w.wordRate - 1) / w.wordRate, true
	}
	return 0, true
}

// Reset clears the window, the waiting sequence and every cut mark.
func (w *SubtitleRollWindow) Reset() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.validateLocked(); err != nil {
		return err
	}
	w.frame = 0
	w.page = 0
	w.cursor = 0
	w.rowsUsed = 0
	w.current = nil
	w.pending = nil
	w.lines = make(map[string]*lineRecord)
	w.dropped = nil
	w.nextSeq = 0
	w.cutCount = 0
	w.completedCount = 0
	w.droppedCount = 0
	return nil
}

// Snapshot serializes the window cursor, the waiting sequence and the cut
// marks.
func (w *SubtitleRollWindow) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if err := w.validateLocked(); err != nil {
		return nil, err
	}

	pendingIDs := make([]string, 0, len(w.pending))
	w.sortPendingLocked()
	for _, rec := range w.pending {
		pendingIDs = append(pendingIDs, rec.cue.LineID)
	}

	records := make([]*lineRecord, 0, len(w.lines))
	for _, rec := range w.lines {
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].arrivalSeq != records[j].arrivalSeq {
			return records[i].arrivalSeq < records[j].arrivalSeq
		}
		return records[i].cue.LineID < records[j].cue.LineID
	})
	lineSnapshots := make([]lineSnapshot, 0, len(records))
	cutIDs := make([]string, 0)
	for _, rec := range records {
		lineSnapshots = append(lineSnapshots, lineSnapshot{
			Cue:          rec.cue,
			State:        rec.state,
			Revealed:     rec.revealed,
			ArrivalFrame: rec.arrivalFrame,
			ArrivalSeq:   rec.arrivalSeq,
			FramesShown:  rec.framesShown,
			HoldLeft:     rec.holdLeft,
			FadeLeft:     rec.fadeLeft,
			Reason:       rec.reason,
		})
		if rec.state == StateFading || rec.state == StateCut {
			cutIDs = append(cutIDs, rec.cue.LineID)
		}
	}
	sort.Strings(cutIDs)

	currentID := ""
	if w.current != nil {
		currentID = w.current.cue.LineID
	}
	doc := subtitleSnapshot{
		Version:        snapshotVersion,
		Config:         w.cfg,
		WordRate:       w.wordRate,
		Frame:          w.frame,
		Page:           w.page,
		Cursor:         w.cursor,
		RowsUsed:       w.rowsUsed,
		HasCurrent:     w.current != nil,
		CurrentID:      currentID,
		PendingIDs:     pendingIDs,
		Lines:          lineSnapshots,
		Dropped:        append([]LineView(nil), w.dropped...),
		NextSeq:        w.nextSeq,
		CutCount:       w.cutCount,
		CompletedCount: w.completedCount,
		DroppedCount:   w.droppedCount,
		CutIDs:         cutIDs,
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	return data, nil
}

// Restore replaces the whole window with a snapshot. Data that is corrupt or
// carries a different version reports ErrInvalidSnapshot and leaves the window
// untouched.
func (w *SubtitleRollWindow) Restore(data []byte) error {
	var doc subtitleSnapshot
	if err := json.Unmarshal(data, &doc); err != nil || doc.Version != snapshotVersion {
		return ErrInvalidSnapshot
	}
	restored, err := rebuildWindow(doc)
	if err != nil {
		return ErrInvalidSnapshot
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = restored.cfg
	w.wordRate = restored.wordRate
	w.frame = restored.frame
	w.page = restored.page
	w.cursor = restored.cursor
	w.rowsUsed = restored.rowsUsed
	w.current = restored.current
	w.pending = restored.pending
	w.lines = restored.lines
	w.dropped = restored.dropped
	w.nextSeq = restored.nextSeq
	w.cutCount = restored.cutCount
	w.completedCount = restored.completedCount
	w.droppedCount = restored.droppedCount
	return nil
}

// Stats summarizes the window, its waiting sequence and its counters.
func (w *SubtitleRollWindow) Stats() WindowStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := WindowStats{
		Waiting:   len(w.pending),
		Cut:       w.cutCount,
		Completed: w.completedCount,
		Dropped:   w.droppedCount,
		Page:      int(w.page),
		Cursor:    int(w.cursor),
		RowsUsed:  w.rowsUsed,
		Frame:     w.frame,
	}
	if w.current != nil {
		switch w.current.state {
		case StateDisplaying:
			stats.Displayed = 1
		case StateFading:
			stats.Fading = 1
		}
	}
	return stats
}

// Dropped returns the entries that never reached the screen, with the reason
// recorded for each of them.
func (w *SubtitleRollWindow) Dropped() []LineView {
	w.mu.Lock()
	defer w.mu.Unlock()

	return append([]LineView(nil), w.dropped...)
}

func validConfig(cfg Config) bool {
	if cfg.Width <= 0 || cfg.Rows <= 0 ||
		cfg.PendingLimit < 0 || cfg.FadeFrames < 0 || cfg.HoldFrames < 0 {
		return false
	}
	maxInt := int(^uint(0) >> 1)
	return cfg.Width <= maxInt/cfg.Rows
}

func (w *SubtitleRollWindow) validateLocked() error {
	if !validConfig(w.cfg) || w.wordRate <= 0 {
		return ErrInvalidWindow
	}
	return nil
}

func (w *SubtitleRollWindow) pageCapacityLocked() int64 {
	return int64(w.cfg.Width) * int64(w.cfg.Rows)
}

func (w *SubtitleRollWindow) advanceCursorLocked() {
	capacity := w.pageCapacityLocked()
	if capacity <= 0 {
		return
	}
	w.cursor += int64(w.wordRate)
	w.page += w.cursor / capacity
	w.cursor %= capacity
}

func (w *SubtitleRollWindow) rowsOnPageLocked(revealed int) int {
	if revealed <= 0 {
		return 0
	}
	capacity := w.pageCapacityLocked()
	if capacity <= 0 {
		return 0
	}
	positionOnPage := int64(revealed-1) % capacity
	rows := int(positionOnPage/int64(w.cfg.Width)) + 1
	if rows > w.cfg.Rows {
		return w.cfg.Rows
	}
	return rows
}

func readableMinimum(rec *lineRecord, wordRate int) int {
	textLen := utf8.RuneCountInString(rec.cue.Text)
	if textLen == 0 {
		return 0
	}
	minimum := (textLen + wordRate - 1) / wordRate
	if minimum <= 0 {
		return 1
	}
	return minimum
}

func (w *SubtitleRollWindow) canCutLocked(rec *lineRecord) bool {
	if rec == nil || rec.state != StateDisplaying {
		return false
	}
	return rec.framesShown >= readableMinimum(rec, w.wordRate)
}

func (w *SubtitleRollWindow) beginCutLocked(rec *lineRecord) {
	if rec == nil || rec.state != StateDisplaying {
		return
	}
	rec.state = StateFading
	rec.fadeLeft = w.cfg.FadeFrames
	if rec.fadeLeft == 0 {
		w.finishLineLocked(rec, StateCut)
	}
}

func (w *SubtitleRollWindow) finishLineLocked(rec *lineRecord, state string) Line {
	line := lineFromRecord(rec, state, w.frame)
	rec.state = state
	switch state {
	case StateFinished:
		w.completedCount++
	case StateCut:
		w.cutCount++
	}
	w.current = nil
	w.rowsUsed = 0
	return line
}

func lineFromRecord(rec *lineRecord, state string, frame int64) Line {
	return Line{
		LineID:   rec.cue.LineID,
		Text:     rec.cue.Text,
		Priority: rec.cue.Priority,
		Forced:   rec.cue.Forced,
		State:    state,
		Revealed: rec.revealed,
		Frame:    frame,
	}
}

func (w *SubtitleRollWindow) startDisplayLocked(rec *lineRecord) {
	rec.state = StateDisplaying
	rec.revealed = 0
	rec.framesShown = 0
	rec.holdLeft = w.cfg.HoldFrames
	rec.fadeLeft = 0
	w.current = rec
	w.rowsUsed = 0
}

func (w *SubtitleRollWindow) sortPendingLocked() {
	sort.SliceStable(w.pending, func(i, j int) bool {
		a, b := w.pending[i], w.pending[j]
		if a.cue.Priority != b.cue.Priority {
			return a.cue.Priority > b.cue.Priority
		}
		if a.arrivalFrame != b.arrivalFrame {
			return a.arrivalFrame < b.arrivalFrame
		}
		return a.arrivalSeq < b.arrivalSeq
	})
}

func (w *SubtitleRollWindow) worstNormalIndexLocked() int {
	worst := -1
	for i, rec := range w.pending {
		if rec.cue.Forced {
			continue
		}
		if worst == -1 {
			worst = i
			continue
		}
		candidate := w.pending[worst]
		if rec.cue.Priority < candidate.cue.Priority ||
			(rec.cue.Priority == candidate.cue.Priority && rec.arrivalSeq > candidate.arrivalSeq) {
			worst = i
		}
	}
	return worst
}

func (w *SubtitleRollWindow) removePendingLocked(index int) {
	copy(w.pending[index:], w.pending[index+1:])
	w.pending = w.pending[:len(w.pending)-1]
}

func (w *SubtitleRollWindow) enqueueLocked(rec *lineRecord) error {
	if len(w.pending) < w.cfg.PendingLimit {
		w.pending = append(w.pending, rec)
		w.sortPendingLocked()
		return nil
	}

	worst := w.worstNormalIndexLocked()
	if rec.cue.Forced {
		if worst == -1 {
			w.dropLocked(rec, DropReasonProtected)
			return ErrForcedProtected
		}
		victim := w.pending[worst]
		w.removePendingLocked(worst)
		w.dropLocked(victim, DropReasonForced)
		w.pending = append(w.pending, rec)
		w.sortPendingLocked()
		return nil
	}

	if worst == -1 {
		w.dropLocked(rec, DropReasonNoRoom)
		return ErrPendingFull
	}
	victim := w.pending[worst]
	if rec.cue.Priority <= victim.cue.Priority {
		w.dropLocked(rec, DropReasonNoRoom)
		return ErrPendingFull
	}

	w.removePendingLocked(worst)
	w.dropLocked(victim, DropReasonReplaced)
	w.pending = append(w.pending, rec)
	w.sortPendingLocked()
	return nil
}

func (w *SubtitleRollWindow) dropLocked(rec *lineRecord, reason string) {
	if rec == nil || rec.state == StateDropped {
		return
	}
	rec.state = StateDropped
	rec.reason = reason
	w.dropped = append(w.dropped, LineView{
		LineID:   rec.cue.LineID,
		Priority: rec.cue.Priority,
		Forced:   rec.cue.Forced,
		Arrival:  rec.arrivalFrame,
		State:    StateDropped,
		Reason:   reason,
	})
	w.droppedCount++
}

func rebuildWindow(doc subtitleSnapshot) (*SubtitleRollWindow, error) {
	if doc.Version != snapshotVersion || !validConfig(doc.Config) || doc.WordRate <= 0 {
		return nil, ErrInvalidSnapshot
	}
	capacity := int64(doc.Config.Width) * int64(doc.Config.Rows)
	if doc.Frame < 0 || doc.Page < 0 || doc.Cursor < 0 || doc.Cursor >= capacity ||
		doc.RowsUsed < 0 || doc.RowsUsed > doc.Config.Rows ||
		doc.NextSeq < 0 || doc.CutCount < 0 || doc.CompletedCount < 0 || doc.DroppedCount < 0 {
		return nil, ErrInvalidSnapshot
	}

	w := &SubtitleRollWindow{
		cfg:            doc.Config,
		wordRate:       doc.WordRate,
		frame:          doc.Frame,
		page:           doc.Page,
		cursor:         doc.Cursor,
		rowsUsed:       doc.RowsUsed,
		lines:          make(map[string]*lineRecord, len(doc.Lines)),
		dropped:        append([]LineView(nil), doc.Dropped...),
		nextSeq:        doc.NextSeq,
		cutCount:       doc.CutCount,
		completedCount: doc.CompletedCount,
		droppedCount:   doc.DroppedCount,
	}

	var maxSeq int64 = -1
	arrivalSeqs := make(map[int64]bool, len(doc.Lines))
	for _, snapshot := range doc.Lines {
		if _, exists := w.lines[snapshot.Cue.LineID]; exists || !validState(snapshot.State) {
			return nil, ErrInvalidSnapshot
		}
		if snapshot.Revealed < 0 || snapshot.Revealed > utf8.RuneCountInString(snapshot.Cue.Text) ||
			snapshot.ArrivalFrame < 0 || snapshot.ArrivalSeq < 0 ||
			snapshot.FramesShown < 0 || snapshot.HoldLeft < 0 || snapshot.FadeLeft < 0 ||
			snapshot.ArrivalFrame > doc.Frame || arrivalSeqs[snapshot.ArrivalSeq] ||
			!validLineState(snapshot, doc.Config) {
			return nil, ErrInvalidSnapshot
		}
		arrivalSeqs[snapshot.ArrivalSeq] = true
		rec := &lineRecord{
			cue:          snapshot.Cue,
			state:        snapshot.State,
			revealed:     snapshot.Revealed,
			arrivalFrame: snapshot.ArrivalFrame,
			arrivalSeq:   snapshot.ArrivalSeq,
			framesShown:  snapshot.FramesShown,
			holdLeft:     snapshot.HoldLeft,
			fadeLeft:     snapshot.FadeLeft,
			reason:       snapshot.Reason,
		}
		w.lines[rec.cue.LineID] = rec
		if rec.arrivalSeq > maxSeq {
			maxSeq = rec.arrivalSeq
		}
	}
	if maxSeq >= w.nextSeq {
		w.nextSeq = maxSeq + 1
	}

	pendingSeen := make(map[string]bool, len(doc.PendingIDs))
	for _, id := range doc.PendingIDs {
		rec, exists := w.lines[id]
		if !exists || rec.state != StateWaiting || pendingSeen[id] {
			return nil, ErrInvalidSnapshot
		}
		pendingSeen[id] = true
		w.pending = append(w.pending, rec)
	}
	if len(w.pending) > w.cfg.PendingLimit {
		return nil, ErrInvalidSnapshot
	}

	if !doc.HasCurrent {
		if doc.CurrentID != "" {
			return nil, ErrInvalidSnapshot
		}
		if w.rowsUsed != 0 {
			return nil, ErrInvalidSnapshot
		}
	} else {
		rec, exists := w.lines[doc.CurrentID]
		if !exists || (rec.state != StateDisplaying && rec.state != StateFading) {
			return nil, ErrInvalidSnapshot
		}
		w.current = rec
	}
	for _, rec := range w.lines {
		switch rec.state {
		case StateWaiting:
			if !pendingSeen[rec.cue.LineID] {
				return nil, ErrInvalidSnapshot
			}
		case StateDisplaying, StateFading:
			if w.current != rec {
				return nil, ErrInvalidSnapshot
			}
		}
	}

	cutSeen := make(map[string]bool, len(doc.CutIDs))
	for _, id := range doc.CutIDs {
		rec, exists := w.lines[id]
		if !exists || (rec.state != StateFading && rec.state != StateCut) || cutSeen[id] {
			return nil, ErrInvalidSnapshot
		}
		cutSeen[id] = true
	}
	for _, rec := range w.lines {
		if (rec.state == StateFading || rec.state == StateCut) && !cutSeen[rec.cue.LineID] {
			return nil, ErrInvalidSnapshot
		}
	}

	droppedSeen := make(map[string]bool, len(w.dropped))
	for _, view := range w.dropped {
		rec, exists := w.lines[view.LineID]
		if !exists || rec.state != StateDropped || droppedSeen[view.LineID] ||
			view.State != StateDropped || view.Reason != rec.reason ||
			view.Priority != rec.cue.Priority || view.Forced != rec.cue.Forced ||
			view.Arrival != rec.arrivalFrame {
			return nil, ErrInvalidSnapshot
		}
		droppedSeen[view.LineID] = true
	}
	for _, rec := range w.lines {
		if rec.state == StateDropped && !droppedSeen[rec.cue.LineID] {
			return nil, ErrInvalidSnapshot
		}
	}

	var countCut, countCompleted, countDropped int
	for _, rec := range w.lines {
		switch rec.state {
		case StateCut:
			countCut++
		case StateFinished:
			countCompleted++
		case StateDropped:
			countDropped++
		}
	}
	if countCut != w.cutCount || countCompleted != w.completedCount ||
		countDropped != w.droppedCount || len(w.dropped) != w.droppedCount {
		return nil, ErrInvalidSnapshot
	}

	w.sortPendingLocked()
	return w, nil
}

func validState(state string) bool {
	switch state {
	case StateWaiting, StateDisplaying, StateFading, StateCut, StateFinished, StateDropped:
		return true
	default:
		return false
	}
}

func validLineState(snapshot lineSnapshot, cfg Config) bool {
	switch snapshot.State {
	case StateWaiting:
		return snapshot.Revealed == 0 && snapshot.FramesShown == 0 &&
			snapshot.FadeLeft == 0 && snapshot.HoldLeft <= cfg.HoldFrames
	case StateDisplaying:
		return snapshot.FadeLeft == 0 && snapshot.HoldLeft <= cfg.HoldFrames
	case StateFading:
		return snapshot.FadeLeft > 0 && snapshot.FadeLeft <= cfg.FadeFrames
	case StateCut, StateFinished, StateDropped:
		return snapshot.FadeLeft == 0
	default:
		return false
	}
}
