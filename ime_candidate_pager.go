package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	maxCandidates int
	pageSize      int
}

// NewImeCandidatePager creates a pager with a hard candidate limit and an
// initial page size.
func NewImeCandidatePager(maxCandidates, pageSize int) *ImeCandidatePager {
	return &ImeCandidatePager{maxCandidates: maxCandidates, pageSize: pageSize}
}

// Load binds a candidate sequence to a composition number and puts the cursor
// on the first entry.
func (p *ImeCandidatePager) Load(compID string, candidates []string) error {
	return errNotImplemented
}

// PageSize changes how many candidates one page holds.
func (p *ImeCandidatePager) PageSize(n int) error {
	return errNotImplemented
}

// Next turns to the following page.
func (p *ImeCandidatePager) Next() (Page, error) {
	return Page{}, errNotImplemented
}

// Prev turns to the preceding page.
func (p *ImeCandidatePager) Prev() (Page, error) {
	return Page{}, errNotImplemented
}

// Current reports the page that contains the cursor.
func (p *ImeCandidatePager) Current() (Page, error) {
	return Page{}, errNotImplemented
}

// Select chooses the candidate at a global index.
func (p *ImeCandidatePager) Select(index int) (string, error) {
	return "", errNotImplemented
}

// Remove drops the candidate at a global index.
func (p *ImeCandidatePager) Remove(index int) error {
	return errNotImplemented
}

// Cursor reports the global cursor index.
func (p *ImeCandidatePager) Cursor() int {
	return 0
}

// Total reports how many candidates the sequence holds.
func (p *ImeCandidatePager) Total() int {
	return 0
}

// Snapshot serializes the composition number, candidates, cursor and page
// size.
func (p *ImeCandidatePager) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the pager content with snapshot bytes.
func (p *ImeCandidatePager) Restore(data []byte) error {
	return errNotImplemented
}

// Stats summarizes the sequence and page counters.
func (p *ImeCandidatePager) Stats() PagerStats {
	return PagerStats{}
}
