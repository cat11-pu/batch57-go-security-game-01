package task

import "errors"

var (
	ErrInvalidConfig        = errors.New("invalid configuration")
	ErrTrackExists          = errors.New("track already exists")
	ErrUnknownTrack         = errors.New("track is unknown")
	ErrInvalidSpan          = errors.New("invalid track name or span")
	ErrInvalidCue           = errors.New("invalid cue range")
	ErrOverlap              = errors.New("cue overlaps a live cue")
	ErrCapacityExceeded     = errors.New("capacity exceeded")
	ErrUnknownCue           = errors.New("cue is unknown")
	ErrCueRetired           = errors.New("cue was already retired")
	ErrStaleGeneration      = errors.New("cue generation is stale")
	ErrGenerationRegression = errors.New("generation cannot regress or be reused")
	ErrInvalidShift         = errors.New("invalid rebase delta")
	ErrShiftTooLarge        = errors.New("rebase delta exceeds the configured maximum")
	ErrInvalidSnapshot      = errors.New("invalid snapshot")
)

var errNotImplemented = errors.New("not implemented")

// Config bounds the tracks, cues, timeline spans and rebase steps of a CueSheet.
type Config struct {
	MaxTracks int   `json:"max_tracks"`
	MaxCues   int   `json:"max_cues"`
	MaxSpan   int64 `json:"max_span"`
	MaxShift  int64 `json:"max_shift"`
}

// Stats is a point-in-time counter view. It is copied, never shared.
type Stats struct {
	Tracks          int
	LiveCues        int
	Debt            int64
	Placed          uint64
	Retired         uint64
	Dropped         uint64
	Invalidated     uint64
	Rebases         uint64
	GenerationBumps uint64
	Rejected        uint64
	Restored        uint64
}

// TrackInfo is a read-only view of one track.
type TrackInfo struct {
	Name       string
	Generation uint64
	Span       int64
	Debt       int64
	LiveCues   int
}

// CueInfo is a read-only view of one cue, retired cues included.
type CueInfo struct {
	ID         uint64
	Track      string
	Generation uint64
	Start      int64
	End        int64
	Live       bool
}

// RebaseOutcome reports how one timeline rebase was applied.
type RebaseOutcome struct {
	Applied int64
	Debt    int64
	Clamped int64
}

// CueSheet is a concurrent multi-track subtitle and audio timeline ledger
// with generation fences, carried debt, capacity limits and snapshots.
type CueSheet struct{}

// NewCueSheet validates cfg and returns an empty CueSheet.
func NewCueSheet(cfg Config) (*CueSheet, error) {
	return &CueSheet{}, nil
}

// OpenTrack adds a track whose timeline may span [0, span].
func (s *CueSheet) OpenTrack(name string, span int64) error {
	return errNotImplemented
}

// PlaceCue inserts a non-overlapping cue under the track's current generation.
func (s *CueSheet) PlaceCue(track string, generation uint64, start, end int64) (uint64, error) {
	return 0, errNotImplemented
}

// RetireCue removes one live cue and frees its capacity slot.
func (s *CueSheet) RetireCue(id uint64) error {
	return errNotImplemented
}

// Rebase shifts a whole track, settling carried debt before moving timeline codes.
func (s *CueSheet) Rebase(track string, generation uint64, delta int64) (RebaseOutcome, error) {
	return RebaseOutcome{}, errNotImplemented
}

// BumpGeneration advances a track's generation and invalidates every old cue.
func (s *CueSheet) BumpGeneration(track string, generation uint64) error {
	return errNotImplemented
}

// DropBefore retires every live cue that ends at or before at.
func (s *CueSheet) DropBefore(track string, generation uint64, at int64) (int, error) {
	return 0, errNotImplemented
}

// Snapshot serializes the whole ledger in a deterministic form.
func (s *CueSheet) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot and swaps it in atomically.
func (s *CueSheet) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns the current counters.
func (s *CueSheet) Stats() Stats {
	return Stats{}
}

// TrackInfo returns one track's state.
func (s *CueSheet) TrackInfo(track string) (TrackInfo, error) {
	return TrackInfo{}, errNotImplemented
}

// CueInfo returns one cue's state.
func (s *CueSheet) CueInfo(id uint64) (CueInfo, error) {
	return CueInfo{}, errNotImplemented
}
