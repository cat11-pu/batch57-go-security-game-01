// Package task models the resume cursor of a subtitle renderer. Every cue
// keeps how many readable frames it has already shown, how many readable
// frames are still left, how many frames it is owed after being preempted and
// which display slot it occupies. A resume snapshot carries all of that
// together with the snapshot version and the layout generation, so a restored
// cursor continues a cue at its breakpoint instead of replaying it from the
// first frame.
package task

import (
	"errors"
	"sort"
	"sync"
)

var (
	// ErrCueNotFound reports an operation on a cue that was never registered.
	ErrCueNotFound = errors.New("subtitle resume cue not found")
	// ErrSnapshotInvalid reports snapshot content that cannot be restored,
	// including duplicate cues, out-of-range counters and impossible slots.
	ErrSnapshotInvalid = errors.New("invalid subtitle resume snapshot")
	// ErrVersionMismatch reports a snapshot written by another format version.
	ErrVersionMismatch = errors.New("snapshot version mismatch")
	// ErrLayoutMismatch reports a snapshot taken under another layout
	// generation.
	ErrLayoutMismatch = errors.New("snapshot layout generation mismatch")
	// ErrCueCompleted reports a cue whose completion mark was already written.
	ErrCueCompleted = errors.New("subtitle cue already completed")
	// ErrMarkOutOfRange reports a shown frame count outside the readable range
	// or a counter that would move backwards.
	ErrMarkOutOfRange = errors.New("shown frame count out of range")
	// ErrRestoreConflict reports snapshot entries that claim the same display
	// slot at once.
	ErrRestoreConflict = errors.New("snapshot restore slot conflict")
)

const (
	// DefaultSlotLimit is used when the configuration does not set a positive
	// limit on simultaneously displayed cues.
	DefaultSlotLimit = 3
	// DefaultSnapshotVersion is used when the configuration does not name a
	// positive snapshot version.
	DefaultSnapshotVersion = 1
	// InitialLayoutGeneration is the generation of a freshly created cursor.
	InitialLayoutGeneration = 1
)

// Config tunes a resume cursor. SlotLimit caps how many cues may be shown at
// the same time; Version is the snapshot format version the cursor writes and
// accepts.
type Config struct {
	SlotLimit int
	Version   int
}

// ResumeEntry is one cue inside a resume snapshot.
type ResumeEntry struct {
	CueID      string
	DueTick    int
	TotalTicks int
	ShownTicks int
	Debt       int
	Slot       int
	Completed  bool
}

// ResumeSnapshot is a complete resume point of a cursor.
type ResumeSnapshot struct {
	Version   int
	LayoutGen int
	Entries   []ResumeEntry
}

// ResumeState reports where a cue stands right now.
type ResumeState struct {
	CueID          string
	ShownTicks     int
	RemainingTicks int
	Debt           int
	Slot           int
	Displaying     bool
	Completed      bool
}

// Display records that a cue took one display slot when a frame advanced.
type Display struct {
	CueID string
	Slot  int
	Tick  int
}

// Stats summarizes the cues held by a cursor.
type Stats struct {
	Registered    int
	Displaying    int
	Completed     int
	Queued        int
	OccupiedSlots int
	DebtTotal     int
}

type cueState struct {
	id         string
	dueTick    int
	totalTicks int
	shownTicks int
	debt       int
	slot       int
	completed  bool
}

// SubtitleResumeCursor tracks per-cue display breakpoints, readable frames left,
// debt balances and display-slot occupancy behind a snapshot.
type SubtitleResumeCursor struct {
	mu        sync.RWMutex
	cfg       Config
	layoutGen int
	cues      map[string]*cueState
}

// NewSubtitleResumeCursor creates a cursor with sane defaults for a slot limit
// and a snapshot version that were left at zero.
func NewSubtitleResumeCursor(cfg Config) *SubtitleResumeCursor {
	if cfg.SlotLimit <= 0 {
		cfg.SlotLimit = DefaultSlotLimit
	}
	if cfg.Version <= 0 {
		cfg.Version = DefaultSnapshotVersion
	}
	return &SubtitleResumeCursor{
		cfg:       cfg,
		layoutGen: InitialLayoutGeneration,
		cues:      make(map[string]*cueState),
	}
}

// Register introduces a cue with its due frame and total readable frames.
func (s *SubtitleResumeCursor) Register(cueID string, dueTick, totalTicks int) error {
	if cueID == "" || dueTick < 0 || totalTicks < 0 {
		return ErrSnapshotInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.cues[cueID]; exists {
		return ErrSnapshotInvalid
	}
	s.cues[cueID] = &cueState{
		id:         cueID,
		dueTick:    dueTick,
		totalTicks: totalTicks,
		slot:       -1,
	}
	return nil
}

// Mark records how many readable frames of a cue have been shown.
func (s *SubtitleResumeCursor) Mark(cueID string, shownTicks int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cue, ok := s.cues[cueID]
	if !ok {
		return ErrCueNotFound
	}
	if cue.completed {
		return ErrCueCompleted
	}
	if shownTicks < 0 || shownTicks > cue.totalTicks || shownTicks < cue.shownTicks {
		return ErrMarkOutOfRange
	}

	cue.shownTicks = shownTicks
	if cue.shownTicks >= cue.totalTicks {
		cue.completed = true
		cue.slot = -1
	}
	return nil
}

// Snapshot captures the breakpoints, debt balances, slot occupancy and
// completion marks of every registered cue.
func (s *SubtitleResumeCursor) Snapshot() (ResumeSnapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	ids := make([]string, 0, len(s.cues))
	for id := range s.cues {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	entries := make([]ResumeEntry, 0, len(ids))
	for _, id := range ids {
		cue := s.cues[id]
		entries = append(entries, ResumeEntry{
			CueID:      cue.id,
			DueTick:    cue.dueTick,
			TotalTicks: cue.totalTicks,
			ShownTicks: cue.shownTicks,
			Debt:       cue.debt,
			Slot:       cue.slot,
			Completed:  cue.completed,
		})
	}
	return ResumeSnapshot{
		Version:   s.cfg.Version,
		LayoutGen: s.layoutGen,
		Entries:   entries,
	}, nil
}

// Restore replaces the cursor state with a snapshot as a whole.
func (s *SubtitleResumeCursor) Restore(snap ResumeSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.validateLocked(snap); err != nil {
		return err
	}

	cues := make(map[string]*cueState, len(snap.Entries))
	for _, entry := range snap.Entries {
		cue := &cueState{
			id:         entry.CueID,
			dueTick:    entry.DueTick,
			totalTicks: entry.TotalTicks,
			shownTicks: entry.ShownTicks,
			debt:       entry.Debt,
			slot:       entry.Slot,
			completed:  entry.Completed,
		}
		if cue.shownTicks >= cue.totalTicks {
			cue.completed = true
		}
		if cue.completed {
			cue.slot = -1
		}
		cues[cue.id] = cue
	}
	s.cues = cues
	return nil
}

// Resume reports the readable frames left and the display state of a cue.
func (s *SubtitleResumeCursor) Resume(cueID string) (ResumeState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cue, ok := s.cues[cueID]
	if !ok {
		return ResumeState{}, ErrCueNotFound
	}
	if cue.completed {
		return ResumeState{}, ErrCueCompleted
	}
	return ResumeState{
		CueID:          cue.id,
		ShownTicks:     cue.shownTicks,
		RemainingTicks: cue.totalTicks - cue.shownTicks,
		Debt:           cue.debt,
		Slot:           cue.slot,
		Displaying:     cue.slot >= 0,
		Completed:      false,
	}, nil
}

// Complete writes the completion mark of a cue once.
func (s *SubtitleResumeCursor) Complete(cueID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cue, ok := s.cues[cueID]
	if !ok {
		return ErrCueNotFound
	}
	if cue.completed {
		return nil
	}
	cue.completed = true
	cue.slot = -1
	return nil
}

// Debt reports the outstanding frame debt of a cue.
func (s *SubtitleResumeCursor) Debt(cueID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cue, ok := s.cues[cueID]
	if !ok {
		return 0
	}
	return cue.debt
}

// Validate checks a snapshot without changing any state.
func (s *SubtitleResumeCursor) Validate(snap ResumeSnapshot) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.validateLocked(snap)
}

func (s *SubtitleResumeCursor) validateLocked(snap ResumeSnapshot) error {
	if snap.Version != s.cfg.Version {
		return ErrVersionMismatch
	}
	if snap.LayoutGen != s.layoutGen {
		return ErrLayoutMismatch
	}

	seen := make(map[string]struct{}, len(snap.Entries))
	usedSlots := make(map[int]struct{}, len(snap.Entries))
	for _, entry := range snap.Entries {
		if entry.CueID == "" {
			return ErrSnapshotInvalid
		}
		if _, exists := seen[entry.CueID]; exists {
			return ErrSnapshotInvalid
		}
		seen[entry.CueID] = struct{}{}

		if entry.DueTick < 0 || entry.TotalTicks < 0 {
			return ErrSnapshotInvalid
		}
		if entry.ShownTicks < 0 || entry.ShownTicks > entry.TotalTicks {
			return ErrSnapshotInvalid
		}
		if entry.Debt < 0 {
			return ErrSnapshotInvalid
		}
		if entry.Slot < -1 || entry.Slot >= s.cfg.SlotLimit {
			return ErrSnapshotInvalid
		}
		if entry.Completed && entry.Slot >= 0 {
			return ErrSnapshotInvalid
		}
		if entry.Slot >= 0 {
			if _, exists := usedSlots[entry.Slot]; exists {
				return ErrRestoreConflict
			}
			usedSlots[entry.Slot] = struct{}{}
		}
	}
	return nil
}

// Version reports the snapshot format version of the cursor.
func (s *SubtitleResumeCursor) Version() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Version
}

// InvalidateLayout moves the cursor to a new layout generation and voids
// breakpoints and debt held by cues that are not on screen.
func (s *SubtitleResumeCursor) InvalidateLayout() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.layoutGen++
	for _, cue := range s.cues {
		if cue.slot >= 0 {
			continue
		}
		cue.debt = 0
		cue.shownTicks = 0
	}
	return nil
}

// Stats summarizes registered, displaying, completed and queued cues.
func (s *SubtitleResumeCursor) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var stats Stats
	stats.Registered = len(s.cues)
	for _, cue := range s.cues {
		if cue.completed {
			stats.Completed++
		}
		if cue.slot >= 0 {
			stats.Displaying++
			stats.OccupiedSlots++
		} else if !cue.completed {
			stats.Queued++
		}
		stats.DebtTotal += cue.debt
	}
	return stats
}

// Preempt records frames a cue is owed after it lost its display slot.
func (s *SubtitleResumeCursor) Preempt(cueID string, debtTicks int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cue, ok := s.cues[cueID]
	if !ok {
		return ErrCueNotFound
	}
	if debtTicks < 0 {
		return ErrMarkOutOfRange
	}
	if cue.completed {
		return ErrCueCompleted
	}
	if debtTicks > int(^uint(0)>>1)-cue.debt {
		return ErrMarkOutOfRange
	}
	cue.debt += debtTicks
	cue.slot = -1
	return nil
}

// ConsumeDebt pays back owed frames without changing the readable frame count
// of the cue and returns the debt that is still outstanding.
func (s *SubtitleResumeCursor) ConsumeDebt(cueID string, ticks int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cue, ok := s.cues[cueID]
	if !ok {
		return 0, ErrCueNotFound
	}
	if ticks < 0 {
		return cue.debt, ErrMarkOutOfRange
	}
	if ticks > cue.debt {
		cue.debt = 0
	} else {
		cue.debt -= ticks
	}
	return cue.debt, nil
}

// Advance lets the cues due at a frame take free display slots in a
// deterministic order.
func (s *SubtitleResumeCursor) Advance(tick int) ([]Display, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if tick < 0 {
		return nil, ErrMarkOutOfRange
	}

	used := make(map[int]struct{}, len(s.cues))
	candidates := make([]*cueState, 0, len(s.cues))
	for _, cue := range s.cues {
		if cue.slot >= 0 {
			used[cue.slot] = struct{}{}
			continue
		}
		if cue.completed || cue.dueTick > tick {
			continue
		}
		candidates = append(candidates, cue)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].dueTick != candidates[j].dueTick {
			return candidates[i].dueTick < candidates[j].dueTick
		}
		return candidates[i].id < candidates[j].id
	})

	displays := make([]Display, 0, s.cfg.SlotLimit)
	nextSlot := 0
	for _, cue := range candidates {
		for {
			if nextSlot >= s.cfg.SlotLimit {
				return displays, nil
			}
			if _, occupied := used[nextSlot]; !occupied {
				break
			}
			nextSlot++
		}
		cue.slot = nextSlot
		used[nextSlot] = struct{}{}
		displays = append(displays, Display{CueID: cue.id, Slot: nextSlot, Tick: tick})
		nextSlot++
	}
	return displays, nil
}
