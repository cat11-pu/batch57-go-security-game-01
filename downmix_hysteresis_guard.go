// Package task keeps the polarity decision of one downmix bus stable while
// the measured coherence of its channels jitters around the switching gates.
package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
)

var (
	// ErrThresholdOrder reports an enter gate that is not above the exit gate.
	ErrThresholdOrder = errors.New("enter threshold must be above the exit threshold")
	// ErrWindowInvalid reports a block window that is not a positive count.
	ErrWindowInvalid = errors.New("block window must be a positive count")
	// ErrChannelUnknown reports a channel name that is not registered on the
	// guard.
	ErrChannelUnknown = errors.New("channel is not registered on this guard")
	// ErrCoherenceRange reports a coherence value outside minus one to plus
	// one.
	ErrCoherenceRange = errors.New("coherence must stay between minus one and plus one")
	// ErrNotCandidate reports a polarity change request on a channel that has
	// not completed a full window.
	ErrNotCandidate = errors.New("channel has not completed a polarity window")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid hysteresis snapshot")
)

// SnapshotVersion identifies the snapshot payload written by Snapshot and
// accepted by Restore.
const SnapshotVersion = 1

// Direction values reported by Observe and State.
const (
	DirectionNone   = ""
	DirectionFlip   = "flip"
	DirectionRevert = "revert"
)

// Config describes one downmix bus: the channels that may be watched, the two
// gates, the consecutive block window and the channel cap.
type Config struct {
	Channels    []string
	Enter       float64
	Exit        float64
	Blocks      int
	MaxChannels int
}

// Decision is the outcome of one coherence observation.
type Decision struct {
	Channel   string
	Coherence float64
	Inverted  bool
	Candidate bool
	Direction string
	Count     int
	Window    int
}

// HysteresisState is the hysteresis state of one channel.
type HysteresisState struct {
	Channel    string
	Inverted   bool
	EnterCount int
	ExitCount  int
	Candidate  bool
	Direction  string
	Window     int
}

// ChannelStats counts the blocks observed and the polarity changes applied on
// one channel.
type ChannelStats struct {
	Channel         string
	ObservedBlocks  int
	Flips           int
	CandidateBlocks int
}

// GuardStats summarizes every channel of one guard.
type GuardStats struct {
	Channels        int
	Inverted        int
	ObservedBlocks  int
	Flips           int
	CandidateBlocks int
	ByChannel       map[string]ChannelStats
}

// channelState holds the mutable hysteresis counters, the committed polarity
// mark and the accumulated work statistics of one registered channel.
type channelState struct {
	name            string
	inverted        bool
	enterCount      int
	exitCount       int
	observedBlocks  int
	flips           int
	candidateBlocks int
}

// snapshotChannel is the persisted representation of one channel.
type snapshotChannel struct {
	Name            string `json:"name"`
	Inverted        bool   `json:"inverted"`
	EnterCount      int    `json:"enter_count"`
	ExitCount       int    `json:"exit_count"`
	ObservedBlocks  int    `json:"observed_blocks"`
	Flips           int    `json:"flips"`
	CandidateBlocks int    `json:"candidate_blocks"`
}

// snapshotPayload is the versioned snapshot document.
type snapshotPayload struct {
	Version  int               `json:"version"`
	Enter    float64           `json:"enter"`
	Exit     float64           `json:"exit"`
	Blocks   int               `json:"blocks"`
	Channels []snapshotChannel `json:"channels"`
}

// DownmixHysteresisGuard keeps the polarity mark and the hysteresis counters
// of every registered channel. All entry points are safe for concurrent use.
type DownmixHysteresisGuard struct {
	mu       sync.Mutex
	enter    float64
	exit     float64
	blocks   int
	order    []string
	channels map[string]*channelState
}

// NewDownmixHysteresisGuard registers the configured channels and gates.
// Names are de-duplicated in configuration order and the registration count
// is bounded by MaxChannels.
func NewDownmixHysteresisGuard(cfg Config) *DownmixHysteresisGuard {
	g := &DownmixHysteresisGuard{
		enter:    cfg.Enter,
		exit:     cfg.Exit,
		blocks:   cfg.Blocks,
		channels: make(map[string]*channelState),
	}
	for _, name := range cfg.Channels {
		if len(g.order) >= cfg.MaxChannels {
			break
		}
		if _, exists := g.channels[name]; exists {
			continue
		}
		g.channels[name] = &channelState{name: name}
		g.order = append(g.order, name)
	}
	return g
}

// activeCount returns the consecutive-window counter belonging to the
// channel's currently committed polarity mark: the enter window while the
// mark is normal and the exit window while it is inverted.
func activeCount(st *channelState) int {
	if st.inverted {
		return st.exitCount
	}
	return st.enterCount
}

// isCandidate reports whether the active consecutive window has been
// completed. The window is always positive for a configured guard.
func isCandidate(st *channelState, blocks int) bool {
	return blocks > 0 && activeCount(st) >= blocks
}

// candidateDirection reports the pending polarity direction of a completed
// window, or DirectionNone while no candidate is armed.
func candidateDirection(st *channelState, blocks int) string {
	if !isCandidate(st, blocks) {
		return DirectionNone
	}
	if st.inverted {
		return DirectionRevert
	}
	return DirectionFlip
}

// SetThresholds replaces both gates and the block window. Invalid arguments
// are rejected before any state is touched, so the current configuration and
// counters stay in place.
func (g *DownmixHysteresisGuard) SetThresholds(enter, exit float64, blocks int) error {
	if !(enter > exit) {
		return ErrThresholdOrder
	}
	if blocks <= 0 {
		return ErrWindowInvalid
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.enter = enter
	g.exit = exit
	g.blocks = blocks
	// Keep the hard invariant that no counter ever exceeds the window.
	for _, st := range g.channels {
		if st.enterCount > blocks {
			st.enterCount = blocks
		}
		if st.exitCount > blocks {
			st.exitCount = blocks
		}
	}
	return nil
}

// Observe feeds one block of coherence into one channel and reports the
// resulting decision. A value outside [-1, 1] is rejected without counting
// the block or touching the mark or counters.
func (g *DownmixHysteresisGuard) Observe(channel string, coherence float64) (Decision, error) {
	if math.IsNaN(coherence) || coherence < -1 || coherence > 1 {
		return Decision{}, ErrCoherenceRange
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	st, ok := g.channels[channel]
	if !ok {
		return Decision{}, ErrChannelUnknown
	}

	blocks := g.blocks
	previousCount := activeCount(st)
	st.observedBlocks++

	if !st.inverted {
		// Strong negative correlation strictly beyond the enter gate builds
		// the flip window. Equality with the gate and every block inside the
		// band (including weak negatives and positive values) breaks the
		// consecutive run and restarts the segment.
		if coherence < -g.enter {
			if st.enterCount < blocks {
				st.enterCount++
			}
		} else {
			st.enterCount = 0
		}
	} else {
		// With the polarity already inverted, strong positive correlation
		// strictly beyond the exit gate builds the revert window; equality
		// with the exit gate does not count.
		if coherence > g.exit {
			if st.exitCount < blocks {
				st.exitCount++
			}
		} else {
			st.exitCount = 0
		}
	}

	count := activeCount(st)
	candidate := isCandidate(st, blocks)
	if candidate {
		st.candidateBlocks++
	}

	// The Direction in a Decision marks exactly the block that completes the
	// window; later capped blocks keep the candidate but report no event.
	direction := DirectionNone
	if candidate && previousCount < blocks && count >= blocks {
		if st.inverted {
			direction = DirectionRevert
		} else {
			direction = DirectionFlip
		}
	}

	return Decision{
		Channel:   channel,
		Coherence: coherence,
		Inverted:  st.inverted,
		Candidate: candidate,
		Direction: direction,
		Count:     count,
		Window:    blocks,
	}, nil
}

// State reports the hysteresis state of one channel.
func (g *DownmixHysteresisGuard) State(channel string) (HysteresisState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	st, ok := g.channels[channel]
	if !ok {
		return HysteresisState{}, ErrChannelUnknown
	}

	blocks := g.blocks
	return HysteresisState{
		Channel:    channel,
		Inverted:   st.inverted,
		EnterCount: st.enterCount,
		ExitCount:  st.exitCount,
		Candidate:  isCandidate(st, blocks),
		Direction:  candidateDirection(st, blocks),
		Window:     blocks,
	}, nil
}

// Apply commits the pending polarity change of one channel. Only a channel
// whose active window is complete is eligible. A rejected Apply returns
// ErrNotCandidate and changes neither the mark nor any counter.
func (g *DownmixHysteresisGuard) Apply(channel string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	st, ok := g.channels[channel]
	if !ok {
		return ErrChannelUnknown
	}
	if !isCandidate(st, g.blocks) {
		return ErrNotCandidate
	}

	// Mark commit, counter clearing and flip accounting happen in one
	// critical section so they can never be observed half-applied.
	st.inverted = !st.inverted
	st.enterCount = 0
	st.exitCount = 0
	st.flips++
	return nil
}

// Reset clears the counters and the polarity mark of one channel. The gate and
// window configuration as well as the accumulated statistics are retained.
func (g *DownmixHysteresisGuard) Reset(channel string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	st, ok := g.channels[channel]
	if !ok {
		return ErrChannelUnknown
	}
	st.inverted = false
	st.enterCount = 0
	st.exitCount = 0
	return nil
}

// InvalidateLayout signals a sound-field layout change. Every channel's
// consecutive-window counters are cleared so re-confirmation needs a full
// window again, while the applied polarity marks are preserved.
func (g *DownmixHysteresisGuard) InvalidateLayout() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	for _, st := range g.channels {
		st.enterCount = 0
		st.exitCount = 0
	}
	return nil
}

// Counters reports the active window count of every channel as a fresh map.
func (g *DownmixHysteresisGuard) Counters() map[string]int {
	g.mu.Lock()
	defer g.mu.Unlock()

	counters := make(map[string]int, len(g.order))
	for _, name := range g.order {
		counters[name] = activeCount(g.channels[name])
	}
	return counters
}

// Snapshot serialises the gates, the window and every channel's counts, mark
// and statistics into a versioned JSON document.
func (g *DownmixHysteresisGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	payload := snapshotPayload{
		Version:  SnapshotVersion,
		Enter:    g.enter,
		Exit:     g.exit,
		Blocks:   g.blocks,
		Channels: make([]snapshotChannel, 0, len(g.order)),
	}
	for _, name := range g.order {
		st := g.channels[name]
		payload.Channels = append(payload.Channels, snapshotChannel{
			Name:            name,
			Inverted:        st.inverted,
			EnterCount:      st.enterCount,
			ExitCount:       st.exitCount,
			ObservedBlocks:  st.observedBlocks,
			Flips:           st.flips,
			CandidateBlocks: st.candidateBlocks,
		})
	}
	g.mu.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode downmix hysteresis snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole guard state with the snapshot content. The
// payload is fully parsed and validated before the live state is touched, so
// a bad snapshot returns ErrInvalidSnapshot and leaves the guard unchanged.
func (g *DownmixHysteresisGuard) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: malformed payload: %v", ErrInvalidSnapshot, err)
	}
	if err := validateSnapshot(&payload); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.enter = payload.Enter
	g.exit = payload.Exit
	g.blocks = payload.Blocks
	g.order = make([]string, 0, len(payload.Channels))
	g.channels = make(map[string]*channelState, len(payload.Channels))
	for _, ch := range payload.Channels {
		g.channels[ch.Name] = &channelState{
			name:            ch.Name,
			inverted:        ch.Inverted,
			enterCount:      ch.EnterCount,
			exitCount:       ch.ExitCount,
			observedBlocks:  ch.ObservedBlocks,
			flips:           ch.Flips,
			candidateBlocks: ch.CandidateBlocks,
		}
		g.order = append(g.order, ch.Name)
	}
	return nil
}

// validateSnapshot checks the version, gate/window invariants and per-channel
// counter consistency of a decoded snapshot without touching the guard.
func validateSnapshot(payload *snapshotPayload) error {
	if payload.Version != SnapshotVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrInvalidSnapshot, payload.Version)
	}
	if !(payload.Enter > payload.Exit) || payload.Blocks <= 0 {
		return fmt.Errorf("%w: gates must be ordered and the window positive", ErrInvalidSnapshot)
	}

	seen := make(map[string]struct{}, len(payload.Channels))
	for _, ch := range payload.Channels {
		if ch.Name == "" {
			return fmt.Errorf("%w: channel with an empty name", ErrInvalidSnapshot)
		}
		if _, duplicate := seen[ch.Name]; duplicate {
			return fmt.Errorf("%w: duplicate channel %q", ErrInvalidSnapshot, ch.Name)
		}
		seen[ch.Name] = struct{}{}

		if ch.EnterCount < 0 || ch.ExitCount < 0 ||
			ch.EnterCount > payload.Blocks || ch.ExitCount > payload.Blocks {
			return fmt.Errorf("%w: counter outside the window for channel %q", ErrInvalidSnapshot, ch.Name)
		}
		if ch.ObservedBlocks < 0 || ch.Flips < 0 || ch.CandidateBlocks < 0 {
			return fmt.Errorf("%w: negative statistic for channel %q", ErrInvalidSnapshot, ch.Name)
		}
		// The mark phase owns exactly one window: an inverted mark carries
		// only an exit count and a normal mark only an enter count.
		if ch.Inverted && ch.EnterCount != 0 {
			return fmt.Errorf("%w: inverted channel %q holds an enter count", ErrInvalidSnapshot, ch.Name)
		}
		if !ch.Inverted && ch.ExitCount != 0 {
			return fmt.Errorf("%w: normal channel %q holds an exit count", ErrInvalidSnapshot, ch.Name)
		}
	}
	return nil
}

// Stats summarizes the work done by the guard. The returned ByChannel map is
// a fresh copy and safe for the caller to retain.
func (g *DownmixHysteresisGuard) Stats() GuardStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	summary := GuardStats{
		Channels:  len(g.order),
		ByChannel: make(map[string]ChannelStats, len(g.order)),
	}
	for _, name := range g.order {
		st := g.channels[name]
		summary.ByChannel[name] = ChannelStats{
			Channel:         name,
			ObservedBlocks:  st.observedBlocks,
			Flips:           st.flips,
			CandidateBlocks: st.candidateBlocks,
		}
		summary.ObservedBlocks += st.observedBlocks
		summary.Flips += st.flips
		summary.CandidateBlocks += st.candidateBlocks
		if st.inverted {
			summary.Inverted++
		}
	}
	return summary
}
