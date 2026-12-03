package task

import (
	"encoding/json"
	"errors"
	"sync"
)

var (
	// ErrCandidateEmpty reports a blank composition number or an empty
	// candidate sequence passed to Load.
	ErrCandidateEmpty = errors.New("candidate sequence is empty")
	// ErrCandidateLimit reports a load that would exceed the hard candidate
	// limit of the pager.
	ErrCandidateLimit = errors.New("candidate limit exceeded")
	// ErrPageSizeInvalid reports a page size that is zero or negative.
	ErrPageSizeInvalid = errors.New("page size must be positive")
	// ErrCompositionUnknown reports an entry point used before a composition
	// has been loaded.
	ErrCompositionUnknown = errors.New("composition is not loaded")
	// ErrCursorOutOfRange reports an index that does not address an existing
	// candidate.
	ErrCursorOutOfRange = errors.New("cursor is out of range")
	// ErrInvalidSnapshot reports snapshot bytes that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid pager snapshot")
)

// Page is one visible window of a candidate sequence and the cursor position
// inside it.
type Page struct {
	CompID  string
	Number  int
	Pages   int
	Start   int
	Entries []string
	Cursor  int
	Offset  int
	Clamped bool
}

// PagerStats summarizes the candidate sequence and the page cursor.
type PagerStats struct {
	Total    int
	PageSize int
	Page     int
	Pages    int
	Flips    int
	Clamps   int
}

// ImeCandidatePager holds one game chat composition's candidate sequence and
// the global page cursor over it.
type ImeCandidatePager struct {
	mu sync.RWMutex

	maxCandidates int
	pageSize      int

	loaded     bool
	compID     string
	candidates []string
	cursor     int

	flips  int
	clamps int
}

// NewImeCandidatePager creates a pager with a hard candidate limit and an
// initial page size.
func NewImeCandidatePager(maxCandidates, pageSize int) *ImeCandidatePager {
	if pageSize <= 0 {
		pageSize = 1
	}
	return &ImeCandidatePager{
		maxCandidates: maxCandidates,
		pageSize:      pageSize,
		cursor:        -1,
	}
}

// Load binds a candidate sequence to a composition number and puts the cursor
// on the first entry.
func (p *ImeCandidatePager) Load(compID string, candidates []string) error {
	if compID == "" || len(candidates) == 0 {
		return ErrCandidateEmpty
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if len(candidates) > p.maxCandidates {
		return ErrCandidateLimit
	}

	bound := make([]string, len(candidates))
	copy(bound, candidates)

	p.loaded = true
	p.compID = compID
	p.candidates = bound
	p.cursor = 0
	p.flips = 0
	p.clamps = 0
	return nil
}

// PageSize changes how many candidates one page holds.
func (p *ImeCandidatePager) PageSize(n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.loaded {
		return ErrCompositionUnknown
	}
	if n <= 0 {
		return ErrPageSizeInvalid
	}

	// The global cursor indexes the same candidate; only the surrounding
	// page geometry changes, so the size and every derived value switch
	// together under the same lock.
	p.pageSize = n
	return nil
}

// Next turns to the following page.
func (p *ImeCandidatePager) Next() (Page, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.loaded {
		return Page{}, ErrCompositionUnknown
	}

	if len(p.candidates) == 0 {
		return p.buildPageLocked(false), nil
	}

	page := p.pageNumberLocked()
	if page >= p.pageCountLocked() {
		p.clamps++
		return p.buildPageLocked(true), nil
	}

	start := page * p.pageSize
	p.cursor = start
	p.flips++
	return p.buildPageLocked(false), nil
}

// Prev turns to the preceding page.
func (p *ImeCandidatePager) Prev() (Page, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.loaded {
		return Page{}, ErrCompositionUnknown
	}

	if len(p.candidates) == 0 {
		return p.buildPageLocked(false), nil
	}

	page := p.pageNumberLocked()
	if page <= 1 {
		p.clamps++
		return p.buildPageLocked(true), nil
	}

	start := (page - 2) * p.pageSize
	p.cursor = start
	p.flips++
	return p.buildPageLocked(false), nil
}

// Current reports the page that contains the cursor.
func (p *ImeCandidatePager) Current() (Page, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if !p.loaded {
		return Page{}, ErrCompositionUnknown
	}
	return p.buildPageLocked(false), nil
}

// Select chooses the candidate at a global index.
func (p *ImeCandidatePager) Select(index int) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.loaded {
		return "", ErrCompositionUnknown
	}
	if index < 0 || index >= len(p.candidates) {
		return "", ErrCursorOutOfRange
	}

	p.cursor = index
	return p.candidates[index], nil
}

// Remove drops the candidate at a global index.
func (p *ImeCandidatePager) Remove(index int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.loaded {
		return ErrCompositionUnknown
	}
	if index < 0 || index >= len(p.candidates) {
		return ErrCursorOutOfRange
	}

	p.candidates = append(p.candidates[:index], p.candidates[index+1:]...)

	switch {
	case len(p.candidates) == 0:
		p.cursor = -1
	case index < p.cursor:
		p.cursor--
	case index == p.cursor:
		if p.cursor >= len(p.candidates) {
			p.cursor = len(p.candidates) - 1
		}
	}
	return nil
}

// Cursor reports the global cursor index.
func (p *ImeCandidatePager) Cursor() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cursor
}

// Total reports how many candidates the sequence holds.
func (p *ImeCandidatePager) Total() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.candidates)
}

func (p *ImeCandidatePager) pageCountLocked() int {
	total := len(p.candidates)
	if total == 0 {
		return 0
	}
	return (total + p.pageSize - 1) / p.pageSize
}

func (p *ImeCandidatePager) pageNumberLocked() int {
	if p.cursor < 0 {
		return 0
	}
	return p.cursor/p.pageSize + 1
}

func (p *ImeCandidatePager) buildPageLocked(clamped bool) Page {
	total := len(p.candidates)
	if total == 0 {
		return Page{
			CompID:  p.compID,
			Number:  0,
			Pages:   0,
			Start:   0,
			Entries: []string{},
			Cursor:  -1,
			Offset:  -1,
			Clamped: false,
		}
	}

	number := p.pageNumberLocked()
	start := (number - 1) * p.pageSize
	end := start + p.pageSize
	if end > total {
		end = total
	}

	entries := make([]string, end-start)
	copy(entries, p.candidates[start:end])

	return Page{
		CompID:  p.compID,
		Number:  number,
		Pages:   p.pageCountLocked(),
		Start:   start,
		Entries: entries,
		Cursor:  p.cursor,
		Offset:  p.cursor - start,
		Clamped: clamped,
	}
}

// Snapshot serializes the composition number, candidates, cursor and page
// size.
func (p *ImeCandidatePager) Snapshot() ([]byte, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	snap := pagerSnapshot{
		Version:  1,
		Loaded:   p.loaded,
		CompID:   p.compID,
		Cursor:   p.cursor,
		PageSize: p.pageSize,
	}
	snap.Candidates = make([]string, len(p.candidates))
	copy(snap.Candidates, p.candidates)

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the pager content with snapshot bytes.
func (p *ImeCandidatePager) Restore(data []byte) error {
	var snap pagerSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrInvalidSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if snap.Version != 1 || snap.PageSize <= 0 {
		return ErrInvalidSnapshot
	}
	if snap.Loaded {
		if snap.CompID == "" || len(snap.Candidates) == 0 {
			return ErrInvalidSnapshot
		}
		if len(snap.Candidates) > p.maxCandidates {
			return ErrInvalidSnapshot
		}
		if snap.Cursor < 0 || snap.Cursor >= len(snap.Candidates) {
			return ErrInvalidSnapshot
		}
	} else {
		if snap.CompID != "" || len(snap.Candidates) != 0 || snap.Cursor != -1 {
			return ErrInvalidSnapshot
		}
	}

	candidates := make([]string, len(snap.Candidates))
	copy(candidates, snap.Candidates)

	// Only commit once every snapshot field has been validated, so a bad
	// snapshot leaves the live pager untouched.
	p.loaded = snap.Loaded
	p.compID = snap.CompID
	p.candidates = candidates
	p.cursor = snap.Cursor
	p.pageSize = snap.PageSize
	p.flips = 0
	p.clamps = 0
	return nil
}

// Stats summarizes the sequence and page counters.
func (p *ImeCandidatePager) Stats() PagerStats {
	p.mu.RLock()
	defer p.mu.RUnlock()

	return PagerStats{
		Total:    len(p.candidates),
		PageSize: p.pageSize,
		Page:     p.pageNumberLocked(),
		Pages:    p.pageCountLocked(),
		Flips:    p.flips,
		Clamps:   p.clamps,
	}
}

type pagerSnapshot struct {
	Version    int      `json:"version"`
	Loaded     bool     `json:"loaded"`
	CompID     string   `json:"compID"`
	Candidates []string `json:"candidates"`
	Cursor     int      `json:"cursor"`
	PageSize   int      `json:"pageSize"`
}
