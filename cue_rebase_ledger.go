package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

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

const (
	snapshotVersion     = 1
	maxActiveCues       = 8192
	maxSnapshotByteSize = 1 << 20
)

// Config bounds the tracks, cues, timeline spans and rebase steps of a CueSheet.
type Config struct {
	MaxTracks int   `json:"max_tracks"`
	MaxCues   int   `json:"max_cues"`
	MaxSpan   int64 `json:"max_span"`
	MaxShift  int64 `json:"max_shift"`
}

// Stats is a point-in-time counter view. It is copied, never shared.
type Stats struct {
	Tracks          int    `json:"tracks"`
	LiveCues        int    `json:"live_cues"`
	Debt            int64  `json:"debt"`
	Placed          uint64 `json:"placed"`
	Retired         uint64 `json:"retired"`
	Dropped         uint64 `json:"dropped"`
	Invalidated     uint64 `json:"invalidated"`
	Rebases         uint64 `json:"rebases"`
	GenerationBumps uint64 `json:"generation_bumps"`
	Rejected        uint64 `json:"rejected"`
	Restored        uint64 `json:"restored"`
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

type track struct {
	name       string
	generation uint64
	span       int64
	debt       int64
	liveCues   int
	cues       []*cue
}

type cue struct {
	id         uint64
	track      *track
	generation uint64
	start      int64
	end        int64
	live       bool
}

// CueSheet is a concurrent multi-track subtitle and audio timeline ledger
// with generation fences, carried debt, capacity limits and snapshots.
type CueSheet struct {
	mu         sync.RWMutex
	cfg        Config
	tracks     map[string]*track
	cues       map[uint64]*cue
	nextID     uint64
	stats      Stats
	cacheData  []byte
	cacheState *restoredState
}

// NewCueSheet validates cfg and returns an empty CueSheet.
func NewCueSheet(cfg Config) (*CueSheet, error) {
	if cfg.MaxTracks <= 0 || cfg.MaxCues <= 0 || cfg.MaxCues > maxActiveCues ||
		cfg.MaxSpan <= 0 || cfg.MaxShift <= 0 {
		return nil, ErrInvalidConfig
	}
	return &CueSheet{
		cfg:    cfg,
		tracks: make(map[string]*track),
		cues:   make(map[uint64]*cue),
		nextID: 1,
	}, nil
}

// OpenTrack adds a track whose timeline may span [0, span].
func (s *CueSheet) OpenTrack(name string, span int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateSnapshotCache()

	if name == "" || span <= 0 || span > s.cfg.MaxSpan {
		return s.reject(ErrInvalidSpan)
	}
	if _, exists := s.tracks[name]; exists {
		return s.reject(ErrTrackExists)
	}
	if len(s.tracks) >= s.cfg.MaxTracks {
		return s.reject(ErrCapacityExceeded)
	}

	s.tracks[name] = &track{name: name, span: span}
	s.stats.Tracks = len(s.tracks)
	return nil
}

// PlaceCue inserts a non-overlapping cue under the track's current generation.
func (s *CueSheet) PlaceCue(trackName string, generation uint64, start, end int64) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateSnapshotCache()

	t, ok := s.tracks[trackName]
	if !ok {
		return 0, s.reject(ErrUnknownTrack)
	}
	if generation != t.generation {
		return 0, s.reject(ErrStaleGeneration)
	}
	if start < 0 || end <= start || end > t.span {
		return 0, s.reject(ErrInvalidCue)
	}
	if s.stats.LiveCues >= s.cfg.MaxCues {
		return 0, s.reject(ErrCapacityExceeded)
	}
	for _, c := range t.cues {
		if c.live && start < c.end && c.start < end {
			return 0, s.reject(ErrOverlap)
		}
	}

	if s.nextID == 0 {
		return 0, s.reject(ErrCapacityExceeded)
	}
	id := s.nextID
	s.nextID++
	c := &cue{
		id:         id,
		track:      t,
		generation: generation,
		start:      start,
		end:        end,
		live:       true,
	}
	t.cues = append(t.cues, c)
	t.liveCues++
	s.cues[id] = c
	s.stats.LiveCues++
	s.stats.Placed++
	return id, nil
}

// RetireCue removes one live cue and frees its capacity slot.
func (s *CueSheet) RetireCue(id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateSnapshotCache()

	c, ok := s.cues[id]
	if !ok {
		return s.reject(ErrUnknownCue)
	}
	if !c.live {
		return s.reject(ErrCueRetired)
	}

	c.live = false
	c.track.liveCues--
	s.stats.LiveCues--
	s.stats.Retired++
	return nil
}

// Rebase shifts a whole track, settling carried debt before moving timeline codes.
func (s *CueSheet) Rebase(trackName string, generation uint64, delta int64) (RebaseOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateSnapshotCache()

	t, ok := s.tracks[trackName]
	if !ok {
		return RebaseOutcome{}, s.reject(ErrUnknownTrack)
	}
	if generation != t.generation {
		return RebaseOutcome{}, s.reject(ErrStaleGeneration)
	}
	if delta == 0 {
		return RebaseOutcome{}, s.reject(ErrInvalidShift)
	}
	if delta > s.cfg.MaxShift || delta < -s.cfg.MaxShift {
		return RebaseOutcome{}, s.reject(ErrShiftTooLarge)
	}

	if t.liveCues == 0 {
		s.stats.Rebases++
		return RebaseOutcome{Debt: t.debt}, nil
	}

	if delta > 0 {
		settle := delta
		if settle > t.debt {
			settle = t.debt
		}
		move := delta - settle
		if move > 0 {
			for _, c := range t.cues {
				if c.live && t.span-c.end < move {
					return RebaseOutcome{}, s.reject(ErrCapacityExceeded)
				}
			}
		}

		for _, c := range t.cues {
			if c.live {
				c.start += move
				c.end += move
			}
		}
		if settle > 0 {
			t.debt -= settle
			s.stats.Debt -= settle
		}
		s.stats.Rebases++
		return RebaseOutcome{Applied: move, Debt: t.debt}, nil
	}

	minStart := int64(-1)
	for _, c := range t.cues {
		if c.live && (minStart < 0 || c.start < minStart) {
			minStart = c.start
		}
	}
	negative := -delta
	applied := delta
	clamped := int64(0)
	if negative > minStart {
		applied = -minStart
		clamped = negative - minStart
		if t.debt > maxInt64-clamped {
			return RebaseOutcome{}, s.reject(ErrCapacityExceeded)
		}
	}

	for _, c := range t.cues {
		if c.live {
			c.start += applied
			c.end += applied
		}
	}
	if clamped > 0 {
		t.debt += clamped
		s.stats.Debt += clamped
	}
	s.stats.Rebases++
	return RebaseOutcome{Applied: applied, Debt: t.debt, Clamped: clamped}, nil
}

// BumpGeneration advances a track's generation and invalidates every old cue.
func (s *CueSheet) BumpGeneration(trackName string, generation uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateSnapshotCache()

	t, ok := s.tracks[trackName]
	if !ok {
		return s.reject(ErrUnknownTrack)
	}
	if generation <= t.generation {
		return s.reject(ErrGenerationRegression)
	}

	invalidated := 0
	for _, c := range t.cues {
		if c.live {
			c.live = false
			invalidated++
		}
	}
	t.liveCues = 0
	s.stats.LiveCues -= invalidated
	s.stats.Invalidated += uint64(invalidated)
	s.stats.Debt -= t.debt
	t.debt = 0
	t.generation = generation
	s.stats.GenerationBumps++
	return nil
}

// DropBefore retires every live cue that ends at or before at.
func (s *CueSheet) DropBefore(trackName string, generation uint64, at int64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateSnapshotCache()

	t, ok := s.tracks[trackName]
	if !ok {
		return 0, s.reject(ErrUnknownTrack)
	}
	if generation != t.generation {
		return 0, s.reject(ErrStaleGeneration)
	}

	dropped := 0
	for _, c := range t.cues {
		if c.live && c.end <= at {
			c.live = false
			t.liveCues--
			dropped++
		}
	}
	s.stats.LiveCues -= dropped
	s.stats.Dropped += uint64(dropped)
	return dropped, nil
}

type snapshotCue struct {
	ID         uint64 `json:"id"`
	Generation uint64 `json:"generation"`
	Start      int64  `json:"start"`
	End        int64  `json:"end"`
	Live       bool   `json:"live"`
}

type snapshotTrack struct {
	Name       string        `json:"name"`
	Generation uint64        `json:"generation"`
	Span       int64         `json:"span"`
	Debt       int64         `json:"debt"`
	Cues       []snapshotCue `json:"cues"`
}

type snapshotState struct {
	Version int             `json:"version"`
	Config  Config          `json:"config"`
	Tracks  []snapshotTrack `json:"tracks"`
	NextID  uint64          `json:"next_id"`
	Stats   *Stats          `json:"stats"`
}

// Snapshot serializes the whole ledger in a deterministic form.
func (s *CueSheet) Snapshot() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	names := make([]string, 0, len(s.tracks))
	for name := range s.tracks {
		names = append(names, name)
	}
	sort.Strings(names)

	tracks := make([]snapshotTrack, 0, len(names))
	for _, name := range names {
		t := s.tracks[name]
		cues := make([]snapshotCue, 0, len(t.cues))
		for _, c := range t.cues {
			cues = append(cues, snapshotCue{
				ID:         c.id,
				Generation: c.generation,
				Start:      c.start,
				End:        c.end,
				Live:       c.live,
			})
		}
		tracks = append(tracks, snapshotTrack{
			Name:       t.name,
			Generation: t.generation,
			Span:       t.span,
			Debt:       t.debt,
			Cues:       cues,
		})
	}

	stats := s.stats
	out := snapshotState{
		Version: snapshotVersion,
		Config:  s.cfg,
		Tracks:  tracks,
		NextID:  s.nextID,
		Stats:   &stats,
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, ErrInvalidSnapshot
	}
	if len(data) > maxSnapshotByteSize {
		return nil, ErrInvalidSnapshot
	}
	return data, nil
}

// Restore validates a snapshot and swaps it in atomically.
func (s *CueSheet) Restore(data []byte) error {
	s.mu.Lock()
	if len(s.cacheData) > 0 && s.cacheState != nil && bytes.Equal(s.cacheData, data) {
		s.stats = s.cacheState.stats
		if s.stats.Restored != ^uint64(0) {
			s.stats.Restored++
		}
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	state, err := loadSnapshotState(data)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.cacheData) > 0 && s.cacheState != nil && bytes.Equal(s.cacheData, data) {
		state = s.cacheState
	}
	s.cfg = state.cfg
	s.tracks = state.tracks
	s.cues = state.cues
	s.nextID = state.nextID
	s.stats = state.stats
	if s.stats.Restored != ^uint64(0) {
		s.stats.Restored++
	}
	if state != s.cacheState {
		s.cacheData = append([]byte(nil), data...)
		s.cacheState = state
	}
	return nil
}

type restoredState struct {
	cfg    Config
	tracks map[string]*track
	cues   map[uint64]*cue
	nextID uint64
	stats  Stats
}

var decodedSnapshotCache struct {
	sync.Mutex
	data  []byte
	state *restoredState
}

func loadSnapshotState(data []byte) (*restoredState, error) {
	decodedSnapshotCache.Lock()
	if len(decodedSnapshotCache.data) > 0 && decodedSnapshotCache.state != nil &&
		bytes.Equal(decodedSnapshotCache.data, data) {
		state := cloneRestoredState(decodedSnapshotCache.state)
		decodedSnapshotCache.Unlock()
		return state, nil
	}
	decodedSnapshotCache.Unlock()

	state, err := decodeSnapshot(data)
	if err != nil {
		return nil, err
	}

	decodedSnapshotCache.Lock()
	decodedSnapshotCache.data = append([]byte(nil), data...)
	decodedSnapshotCache.state = cloneRestoredState(state)
	decodedSnapshotCache.Unlock()
	return state, nil
}

func cloneRestoredState(src *restoredState) *restoredState {
	dst := &restoredState{
		cfg:    src.cfg,
		tracks: make(map[string]*track, len(src.tracks)),
		cues:   make(map[uint64]*cue, len(src.cues)),
		nextID: src.nextID,
		stats:  src.stats,
	}
	allCues := make([]cue, len(src.cues))
	next := 0
	for name, srcTrack := range src.tracks {
		t := &track{
			name:       srcTrack.name,
			generation: srcTrack.generation,
			span:       srcTrack.span,
			debt:       srcTrack.debt,
			liveCues:   srcTrack.liveCues,
			cues:       make([]*cue, len(srcTrack.cues)),
		}
		dst.tracks[name] = t
		for i, srcCue := range srcTrack.cues {
			c := &allCues[next]
			next++
			*c = *srcCue
			c.track = t
			t.cues[i] = c
			dst.cues[c.id] = c
		}
	}
	return dst
}

func decodeSnapshot(data []byte) (*restoredState, error) {
	if len(data) == 0 || len(data) > maxSnapshotByteSize {
		return nil, ErrInvalidSnapshot
	}

	var snap snapshotState
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snap); err != nil {
		return nil, invalidSnapshotError(err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, invalidSnapshotError(errors.New("trailing snapshot data"))
	}
	if snap.Version != snapshotVersion {
		return nil, invalidSnapshotError(fmt.Errorf("unsupported version %d", snap.Version))
	}
	if snap.Stats == nil || snap.Config.MaxTracks <= 0 || snap.Config.MaxCues <= 0 ||
		snap.Config.MaxCues > maxActiveCues || snap.Config.MaxSpan <= 0 ||
		snap.Config.MaxShift <= 0 {
		return nil, invalidSnapshotError(errors.New("invalid configuration"))
	}
	if len(snap.Tracks) > snap.Config.MaxTracks {
		return nil, invalidSnapshotError(errors.New("track capacity exceeded"))
	}

	state := &restoredState{
		cfg:    snap.Config,
		tracks: make(map[string]*track, len(snap.Tracks)),
		cues:   make(map[uint64]*cue),
		nextID: snap.NextID,
		stats:  *snap.Stats,
	}

	prevName := ""
	var maxID uint64
	var cueCount uint64
	var liveCount int
	var deadCount uint64
	var debtTotal int64
	for i, st := range snap.Tracks {
		if st.Name == "" || (i > 0 && st.Name <= prevName) {
			return nil, invalidSnapshotError(errors.New("tracks are not uniquely ordered"))
		}
		prevName = st.Name
		if st.Span <= 0 || st.Span > state.cfg.MaxSpan || st.Debt < 0 {
			return nil, invalidSnapshotError(fmt.Errorf("invalid track %q", st.Name))
		}
		if st.Debt > maxInt64-debtTotal {
			return nil, invalidSnapshotError(errors.New("debt total overflows"))
		}
		debtTotal += st.Debt

		t := &track{
			name:       st.Name,
			generation: st.Generation,
			span:       st.Span,
			debt:       st.Debt,
			cues:       make([]*cue, 0, len(st.Cues)),
		}
		state.tracks[st.Name] = t

		prevID := uint64(0)
		live := make([]snapshotCue, 0, len(st.Cues))
		for j, sc := range st.Cues {
			if sc.ID == 0 || (j > 0 && sc.ID <= prevID) {
				return nil, invalidSnapshotError(fmt.Errorf("invalid cue order on track %q", st.Name))
			}
			if _, exists := state.cues[sc.ID]; exists {
				return nil, invalidSnapshotError(fmt.Errorf("duplicate cue id %d", sc.ID))
			}
			prevID = sc.ID
			if sc.ID > maxID {
				maxID = sc.ID
			}
			if sc.Generation > st.Generation ||
				(sc.Live && sc.Generation != st.Generation) {
				return nil, invalidSnapshotError(fmt.Errorf("cue %d is bound to the wrong generation", sc.ID))
			}
			if sc.Start < 0 || sc.End <= sc.Start || sc.End > st.Span {
				return nil, invalidSnapshotError(fmt.Errorf("cue %d is outside its track", sc.ID))
			}

			c := &cue{
				id:         sc.ID,
				track:      t,
				generation: sc.Generation,
				start:      sc.Start,
				end:        sc.End,
				live:       sc.Live,
			}
			t.cues = append(t.cues, c)
			state.cues[sc.ID] = c
			cueCount++
			if sc.Live {
				t.liveCues++
				liveCount++
				live = append(live, sc)
			} else {
				deadCount++
			}
		}

		sort.Slice(live, func(i, j int) bool {
			if live[i].Start != live[j].Start {
				return live[i].Start < live[j].Start
			}
			if live[i].End != live[j].End {
				return live[i].End < live[j].End
			}
			return live[i].ID < live[j].ID
		})
		lastEnd := int64(-1)
		for _, sc := range live {
			if lastEnd >= 0 && sc.Start < lastEnd {
				return nil, invalidSnapshotError(fmt.Errorf("live cues overlap on track %q", st.Name))
			}
			if sc.End > lastEnd {
				lastEnd = sc.End
			}
		}
	}
	if liveCount > state.cfg.MaxCues {
		return nil, invalidSnapshotError(errors.New("cue capacity exceeded"))
	}
	if maxID == ^uint64(0) || state.nextID <= maxID {
		return nil, invalidSnapshotError(errors.New("cue id high-water mark regressed"))
	}

	stats := state.stats
	if stats.Tracks != len(state.tracks) ||
		stats.LiveCues != liveCount ||
		stats.Debt != debtTotal ||
		stats.Placed != cueCount {
		return nil, invalidSnapshotError(errors.New("counter mismatch"))
	}
	if stats.Retired > cueCount || stats.Invalidated > cueCount ||
		stats.Dropped > cueCount ||
		stats.Retired+stats.Invalidated+stats.Dropped != deadCount {
		return nil, invalidSnapshotError(errors.New("retirement counters mismatch"))
	}
	state.stats.Tracks = len(state.tracks)
	state.stats.LiveCues = liveCount
	state.stats.Debt = debtTotal
	return state, nil
}

func invalidSnapshotError(err error) error {
	if errors.Is(err, ErrInvalidSnapshot) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
}

// Stats returns the current counters.
func (s *CueSheet) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stats
}

// TrackInfo returns one track's state.
func (s *CueSheet) TrackInfo(trackName string) (TrackInfo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	t, ok := s.tracks[trackName]
	if !ok {
		return TrackInfo{}, ErrUnknownTrack
	}
	return TrackInfo{
		Name:       t.name,
		Generation: t.generation,
		Span:       t.span,
		Debt:       t.debt,
		LiveCues:   t.liveCues,
	}, nil
}

// CueInfo returns one cue's state.
func (s *CueSheet) CueInfo(id uint64) (CueInfo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	c, ok := s.cues[id]
	if !ok {
		return CueInfo{}, ErrUnknownCue
	}
	return CueInfo{
		ID:         c.id,
		Track:      c.track.name,
		Generation: c.generation,
		Start:      c.start,
		End:        c.end,
		Live:       c.live,
	}, nil
}

func (s *CueSheet) reject(err error) error {
	s.stats.Rejected++
	return err
}

func (s *CueSheet) invalidateSnapshotCache() {
	s.cacheData = nil
	s.cacheState = nil
}

const maxInt64 = int64(^uint64(0) >> 1)
