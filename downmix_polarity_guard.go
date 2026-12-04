// Package task measures how far each channel of a surround layout has
// drifted out of phase before the downmix, keeps one polarity mark per
// channel name and flips a channel branch only when the evidence is strong
// enough.
package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

var (
	// ErrLayoutUnknown reports a layout that was never registered, a layout
	// whose registration was invalidated, or a block that does not match the
	// registered channel count.
	ErrLayoutUnknown = errors.New("layout is not registered or no longer valid")
	// ErrChannelUnknown reports a channel name that is not part of the
	// current layout, or a name that cannot identify a channel.
	ErrChannelUnknown = errors.New("channel is not part of the current layout")
	// ErrCoherenceLow reports pair coherence that stays at or below the
	// configured floor, or a sample window that is still too short to decide.
	ErrCoherenceLow = errors.New("pair coherence is below the configured floor")
	// ErrMonoFoldLow reports a mono fold energy below the configured floor.
	ErrMonoFoldLow = errors.New("mono fold energy is below the configured floor")
	// ErrAlreadyApplied reports a second flip of an already flipped branch.
	ErrAlreadyApplied = errors.New("polarity flip has already been applied")
	// ErrNotApplied reports a rollback of a branch that carries no flip.
	ErrNotApplied = errors.New("polarity flip has not been applied")
	// ErrInvalidSnapshot reports snapshot data that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid polarity guard snapshot")
)

// Polarity mark states. A channel that has not been sampled yet holds its
// polarity; sampling may turn the mark into pending flip (invert) or pending
// review (review), and only a pending flip may be applied.
const (
	// MarkHold keeps the original polarity of the channel.
	MarkHold = "hold"
	// MarkInvert marks the channel as a candidate for a polarity flip.
	MarkInvert = "invert"
	// MarkApplied marks a channel whose branch carries the flip right now.
	MarkApplied = "applied"
	// MarkReview marks a channel whose fold check refused the flip.
	MarkReview = "review"
)

// Configuration defaults used when a field of Config is out of range.
const (
	// DefaultCoherenceFloor is the coherence magnitude a pair must exceed
	// before it can support a flip.
	DefaultCoherenceFloor = 0.6
	// DefaultMonoFoldFloor is the mono fold energy a block must reach before
	// a flip is allowed.
	DefaultMonoFoldFloor = 0.001
	// DefaultMinSampleBlocks is the shortest usable sample window.
	DefaultMinSampleBlocks = 1
)

const snapshotVersion = 1

// Config carries the guard limits. CoherenceFloor must fall in (0, 1],
// MonoFoldFloor must be positive and MinSampleBlocks must be at least one;
// an out-of-range field is refused in the constructor and the matching
// default takes its place.
type Config struct {
	CoherenceFloor  float64
	MonoFoldFloor   float64
	MinSampleBlocks int
}

// PairReport is the normalized coherence of one channel pair inside one
// analyzed block. Coherence stays in [-1, 1]; Decisive reports whether the
// pair is allowed to feed a polarity decision.
type PairReport struct {
	Layout    string
	A         string
	B         string
	Coherence float64
	Decisive  bool
}

// PolarityMark is the decision state of one channel: the running coherence,
// the number of sampled blocks, the current mono fold energy and the mark
// itself.
type PolarityMark struct {
	Channel    string
	Mark       string
	Coherence  float64
	Samples    int
	FoldEnergy float64
	FoldPass   bool
}

// Stats summarizes one guard: the registered layout, the channel count, the
// analyzed block count and how the marks currently stand.
type Stats struct {
	Layout   string
	Channels int
	Blocks   int
	Sampled  int
	Held     int
	Inverted int
	Applied  int
	Reviews  int
}

type channelState struct {
	mark             string
	coherence        float64
	corrSum          float64
	corrCount        int
	correlations     []float64
	samples          int
	foldEnergy       float64
	foldPass         bool
	effectSuppressed bool
}

// DownmixPolarityGuard measures pair coherence per block, keeps one polarity
// mark per channel name and flips channel branches on demand.
type DownmixPolarityGuard struct {
	mu sync.Mutex

	coherenceFloor  float64
	monoFoldFloor   float64
	minSampleBlocks int

	layout      string
	configured  bool
	channels    []string
	blocks      int
	generation  uint64
	channelData map[string]*channelState
}

// NewDownmixPolarityGuard creates a guard with the given limits. Out-of-range
// limits are refused and replaced by their defaults.
func NewDownmixPolarityGuard(cfg Config) *DownmixPolarityGuard {
	cfg = configWithDefaults(cfg)
	return &DownmixPolarityGuard{
		coherenceFloor:  cfg.CoherenceFloor,
		monoFoldFloor:   cfg.MonoFoldFloor,
		minSampleBlocks: cfg.MinSampleBlocks,
	}
}

// Configure registers a layout name and its channel names. Names must be
// non-empty and unique; a changed layout drops every measurement and mark.
func (g *DownmixPolarityGuard) Configure(layout string, channels []string) error {
	layout = strings.TrimSpace(layout)
	if layout == "" {
		return ErrLayoutUnknown
	}

	names := make([]string, 0, len(channels))
	seen := make(map[string]struct{}, len(channels))
	for _, channel := range channels {
		name := strings.TrimSpace(channel)
		if name == "" {
			return ErrChannelUnknown
		}
		if _, exists := seen[name]; exists {
			return ErrChannelUnknown
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	if len(names) == 0 {
		return ErrChannelUnknown
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.configured && g.layout == layout && sameChannelSet(g.channels, names) {
		// Reordering a layout changes the meaning of future block rows but
		// does not change the identity of any existing measurement or mark.
		g.channels = append([]string(nil), names...)
		return nil
	}

	if g.configured {
		g.generation++
	}

	g.layout = layout
	g.configured = true
	g.channels = append([]string(nil), names...)
	g.blocks = 0
	g.channelData = make(map[string]*channelState, len(names))
	for _, name := range names {
		g.channelData[name] = &channelState{mark: MarkHold}
	}
	return nil
}

// Analyze measures one block and returns the normalized coherence of every
// channel pair.
func (g *DownmixPolarityGuard) Analyze(block [][]float32) ([]PairReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.configured {
		return nil, ErrLayoutUnknown
	}
	sampleCount, err := blockSampleCount(block, len(g.channels))
	if err != nil {
		return nil, err
	}

	foldEnergy := blockMonoFoldEnergy(block, sampleCount)
	coherence := make([][]float64, len(g.channels))
	for i := range coherence {
		coherence[i] = make([]float64, len(g.channels))
	}

	pairs := make([]channelPair, 0, len(g.channels)*(len(g.channels)-1)/2)
	for i := range g.channels {
		for j := i + 1; j < len(g.channels); j++ {
			value := normalizedCoherence(block[i], block[j])
			coherence[i][j] = value
			coherence[j][i] = value

			a, b := i, j
			if g.channels[a] > g.channels[b] {
				a, b = b, a
			}
			pairs = append(pairs, channelPair{
				a: a,
				b: b,
				x: g.channels[a],
				y: g.channels[b],
			})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].x != pairs[j].x {
			return pairs[i].x < pairs[j].x
		}
		return pairs[i].y < pairs[j].y
	})

	// A low-frequency effect channel whose correlation with every main
	// channel is below the gate is not allowed to influence any decision.
	suppressed := make(map[string]bool)
	for i, name := range g.channels {
		if !isLowFrequencyEffect(name) {
			continue
		}
		mainChannels := 0
		allLow := true
		for j, other := range g.channels {
			if i == j || isLowFrequencyEffect(other) {
				continue
			}
			mainChannels++
			if math.Abs(coherence[i][j]) > g.coherenceFloor {
				allLow = false
			}
		}
		if mainChannels > 0 && allLow {
			suppressed[name] = true
		}
	}

	reports := make([]PairReport, 0, len(pairs))
	corrAdds := make(map[string][]float64, len(g.channels))
	for _, pair := range pairs {
		value := coherence[pair.a][pair.b]
		decisive := math.Abs(value) > g.coherenceFloor &&
			!suppressed[pair.x] &&
			!suppressed[pair.y]
		reports = append(reports, PairReport{
			Layout:    g.layout,
			A:         pair.x,
			B:         pair.y,
			Coherence: value,
			Decisive:  decisive,
		})
		if math.Abs(value) > g.coherenceFloor &&
			!suppressed[pair.x] && !suppressed[pair.y] {
			corrAdds[pair.x] = append(corrAdds[pair.x], value)
			corrAdds[pair.y] = append(corrAdds[pair.y], value)
		}
	}

	g.blocks++
	for _, name := range g.channels {
		state := g.channelData[name]
		state.samples++
		state.foldEnergy = foldEnergy
		state.foldPass = state.foldEnergy >= g.monoFoldFloor
		state.effectSuppressed = suppressed[name]
		for _, value := range corrAdds[name] {
			state.corrSum += value
			state.corrCount++
			state.correlations = append(state.correlations, value)
		}
		state.coherence = runningCoherence(state)
	}

	return reports, nil
}

// Decide turns the sampled evidence of one channel into a polarity mark.
func (g *DownmixPolarityGuard) Decide(channel string) (PolarityMark, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.configured {
		return PolarityMark{}, ErrLayoutUnknown
	}
	state, ok := g.channelData[channel]
	if !ok {
		return PolarityMark{}, ErrChannelUnknown
	}
	return g.decideLocked(channel, state)
}

// Apply flips the branch that feeds the channel into the main mix.
func (g *DownmixPolarityGuard) Apply(channel string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.configured {
		return ErrLayoutUnknown
	}
	state, ok := g.channelData[channel]
	if !ok {
		return ErrChannelUnknown
	}
	if state.mark == MarkApplied {
		return ErrAlreadyApplied
	}
	if state.mark != MarkInvert {
		return ErrNotApplied
	}

	// Evidence can have changed since Decide. Re-check the hard gates
	// immediately before changing the branch.
	if _, err := g.decideLocked(channel, state); err != nil || state.mark != MarkInvert {
		return ErrNotApplied
	}
	state.mark = MarkApplied
	return nil
}

// Revert undoes an applied flip of one channel.
func (g *DownmixPolarityGuard) Revert(channel string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.configured {
		return ErrLayoutUnknown
	}
	state, ok := g.channelData[channel]
	if !ok {
		return ErrChannelUnknown
	}
	if state.mark != MarkApplied {
		return ErrNotApplied
	}
	state.mark = MarkInvert
	return nil
}

// MonoFoldEnergy reports the mono fold energy of one block.
func (g *DownmixPolarityGuard) MonoFoldEnergy(block [][]float32) (float64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.configured {
		return 0, ErrLayoutUnknown
	}
	sampleCount, err := blockSampleCount(block, len(g.channels))
	if err != nil {
		return 0, err
	}
	return blockMonoFoldEnergy(block, sampleCount), nil
}

// InvalidateLayout drops the registered layout together with every
// measurement and mark.
func (g *DownmixPolarityGuard) InvalidateLayout() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.generation++
	g.layout = ""
	g.configured = false
	g.channels = nil
	g.blocks = 0
	g.channelData = nil
	return nil
}

// Marks reports the current polarity marks in channel name order.
func (g *DownmixPolarityGuard) Marks() []PolarityMark {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !g.configured {
		return nil
	}
	names := append([]string(nil), g.channels...)
	sort.Strings(names)
	marks := make([]PolarityMark, 0, len(names))
	for _, name := range names {
		marks = append(marks, g.markFor(name, g.channelData[name]))
	}
	return marks
}

type snapshotChannel struct {
	Channel          string    `json:"channel"`
	Mark             string    `json:"mark"`
	Coherence        float64   `json:"coherence"`
	Samples          int       `json:"samples"`
	FoldEnergy       float64   `json:"fold_energy"`
	FoldPass         bool      `json:"fold_pass"`
	CorrSum          float64   `json:"corr_sum"`
	CorrCount        int       `json:"corr_count"`
	Coherences       []float64 `json:"coherences"`
	EffectSuppressed bool      `json:"effect_suppressed"`
}

type guardSnapshot struct {
	Version    int               `json:"version"`
	Generation uint64            `json:"generation"`
	Config     Config            `json:"config"`
	Layout     string            `json:"layout"`
	Channels   []string          `json:"channels"`
	Blocks     int               `json:"blocks"`
	Marks      []snapshotChannel `json:"marks"`
}

// Snapshot serializes the layout, the measurements and the marks.
func (g *DownmixPolarityGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := guardSnapshot{
		Version:    snapshotVersion,
		Generation: g.generation,
		Config: Config{
			CoherenceFloor:  g.coherenceFloor,
			MonoFoldFloor:   g.monoFoldFloor,
			MinSampleBlocks: g.minSampleBlocks,
		},
		Layout:   g.layout,
		Channels: append([]string(nil), g.channels...),
		Blocks:   g.blocks,
	}
	if g.configured {
		names := append([]string(nil), g.channels...)
		sort.Strings(names)
		snapshot.Marks = make([]snapshotChannel, 0, len(names))
		for _, name := range names {
			state := g.channelData[name]
			snapshot.Marks = append(snapshot.Marks, snapshotChannel{
				Channel:          name,
				Mark:             state.mark,
				Coherence:        state.coherence,
				Samples:          state.samples,
				FoldEnergy:       state.foldEnergy,
				FoldPass:         state.foldPass,
				CorrSum:          state.corrSum,
				CorrCount:        state.corrCount,
				Coherences:       append([]float64(nil), state.correlations...),
				EffectSuppressed: state.effectSuppressed,
			})
		}
	}
	return json.Marshal(snapshot)
}

// Restore replaces the guard state with the snapshot content.
func (g *DownmixPolarityGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrInvalidSnapshot
	}
	var snapshot guardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if !validSnapshot(snapshot) {
		return ErrInvalidSnapshot
	}

	states := make(map[string]*channelState, len(snapshot.Channels))
	for _, saved := range snapshot.Marks {
		states[saved.Channel] = &channelState{
			mark:             saved.Mark,
			coherence:        saved.Coherence,
			corrSum:          saved.CorrSum,
			corrCount:        saved.CorrCount,
			correlations:     append([]float64(nil), saved.Coherences...),
			samples:          saved.Samples,
			foldEnergy:       saved.FoldEnergy,
			foldPass:         saved.FoldPass,
			effectSuppressed: saved.EffectSuppressed,
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if snapshot.Generation < g.generation {
		return ErrInvalidSnapshot
	}

	g.coherenceFloor = snapshot.Config.CoherenceFloor
	g.monoFoldFloor = snapshot.Config.MonoFoldFloor
	g.minSampleBlocks = snapshot.Config.MinSampleBlocks
	g.generation = snapshot.Generation
	g.layout = snapshot.Layout
	g.configured = snapshot.Layout != ""
	g.channels = append([]string(nil), snapshot.Channels...)
	g.blocks = snapshot.Blocks
	g.channelData = states
	return nil
}

// Stats summarizes the layout, the sampled blocks and the marks.
func (g *DownmixPolarityGuard) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := Stats{
		Layout:   g.layout,
		Channels: len(g.channels),
		Blocks:   g.blocks,
	}
	if !g.configured {
		return stats
	}
	for _, name := range g.channels {
		state := g.channelData[name]
		if state.samples > 0 {
			stats.Sampled++
		}
		switch state.mark {
		case MarkInvert:
			stats.Inverted++
		case MarkApplied:
			stats.Applied++
		case MarkReview:
			stats.Reviews++
		default:
			stats.Held++
		}
	}
	return stats
}

func (g *DownmixPolarityGuard) decideLocked(channel string, state *channelState) (PolarityMark, error) {
	if state.mark == MarkApplied {
		return g.markFor(channel, state), nil
	}

	state.coherence = runningCoherence(state)
	if state.samples < g.minSampleBlocks || state.effectSuppressed {
		state.mark = MarkHold
		return g.markFor(channel, state), ErrCoherenceLow
	}
	if state.corrCount == 0 || math.Abs(state.coherence) <= g.coherenceFloor {
		state.mark = MarkHold
		return g.markFor(channel, state), ErrCoherenceLow
	}
	if state.coherence > g.coherenceFloor {
		state.mark = MarkHold
		return g.markFor(channel, state), nil
	}
	if !state.foldPass {
		state.mark = MarkReview
		return g.markFor(channel, state), ErrMonoFoldLow
	}

	state.mark = MarkInvert
	return g.markFor(channel, state), nil
}

func (g *DownmixPolarityGuard) markFor(channel string, state *channelState) PolarityMark {
	return PolarityMark{
		Channel:    channel,
		Mark:       state.mark,
		Coherence:  state.coherence,
		Samples:    state.samples,
		FoldEnergy: state.foldEnergy,
		FoldPass:   state.foldPass,
	}
}

type channelPair struct {
	a int
	b int
	x string
	y string
}

func configWithDefaults(cfg Config) Config {
	if math.IsNaN(cfg.CoherenceFloor) ||
		math.IsInf(cfg.CoherenceFloor, 0) ||
		cfg.CoherenceFloor <= 0 ||
		cfg.CoherenceFloor > 1 {
		cfg.CoherenceFloor = DefaultCoherenceFloor
	}
	if math.IsNaN(cfg.MonoFoldFloor) ||
		math.IsInf(cfg.MonoFoldFloor, 0) ||
		cfg.MonoFoldFloor <= 0 {
		cfg.MonoFoldFloor = DefaultMonoFoldFloor
	}
	if cfg.MinSampleBlocks < 1 {
		cfg.MinSampleBlocks = DefaultMinSampleBlocks
	}
	return cfg
}

func sameChannelSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	set := channelSet(a)
	for _, name := range b {
		if _, ok := set[name]; !ok {
			return false
		}
	}
	return true
}

func channelSet(channels []string) map[string]struct{} {
	set := make(map[string]struct{}, len(channels))
	for _, channel := range channels {
		set[channel] = struct{}{}
	}
	return set
}

func blockSampleCount(block [][]float32, channels int) (int, error) {
	if len(block) != channels {
		return 0, ErrLayoutUnknown
	}
	sampleCount := len(block[0])
	if sampleCount == 0 {
		return 0, ErrCoherenceLow
	}
	for _, row := range block[1:] {
		if len(row) != sampleCount {
			return 0, ErrCoherenceLow
		}
	}
	return sampleCount, nil
}

func blockMonoFoldEnergy(block [][]float32, sampleCount int) float64 {
	var energy float64
	for sample := 0; sample < sampleCount; sample++ {
		var folded float64
		for _, row := range block {
			folded += float64(row[sample])
		}
		energy += folded * folded
	}
	return energy / float64(sampleCount)
}

func normalizedCoherence(a, b []float32) float64 {
	var dot, energyA, energyB float64
	for i := range a {
		av := float64(a[i])
		bv := float64(b[i])
		dot += av * bv
		energyA += av * av
		energyB += bv * bv
	}
	denominator := math.Sqrt(energyA) * math.Sqrt(energyB)
	if denominator == 0 || math.IsNaN(denominator) {
		return 0
	}
	value := dot / denominator
	if math.IsNaN(value) {
		return 0
	}
	if value > 1 {
		return 1
	}
	if value < -1 {
		return -1
	}
	return value
}

func runningCoherence(state *channelState) float64 {
	if state.corrCount == 0 {
		return 0
	}
	return medianCoherence(state.correlations)
}

func medianCoherence(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	ordered := append([]float64(nil), values...)
	sort.Float64s(ordered)
	middle := len(ordered) / 2
	if len(ordered)%2 == 1 {
		return ordered[middle]
	}
	return (ordered[middle-1] + ordered[middle]) / 2
}

func isLowFrequencyEffect(channel string) bool {
	name := strings.ToUpper(strings.TrimSpace(channel))
	switch name {
	case "LFE", "LFE1", "LFE2", "SW", "SUB", "SUBWOOFER", "0.1":
		return true
	}
	return strings.HasPrefix(name, "LFE")
}

func validSnapshot(snapshot guardSnapshot) bool {
	if snapshot.Version != snapshotVersion || snapshot.Blocks < 0 {
		return false
	}
	if !validSnapshotConfig(snapshot.Config) {
		return false
	}

	if snapshot.Layout == "" {
		return len(snapshot.Channels) == 0 &&
			len(snapshot.Marks) == 0 &&
			snapshot.Blocks == 0
	}
	if strings.TrimSpace(snapshot.Layout) != snapshot.Layout {
		return false
	}
	if len(snapshot.Channels) == 0 || len(snapshot.Marks) != len(snapshot.Channels) {
		return false
	}

	channels := make(map[string]struct{}, len(snapshot.Channels))
	for _, channel := range snapshot.Channels {
		if strings.TrimSpace(channel) != channel || channel == "" {
			return false
		}
		if _, exists := channels[channel]; exists {
			return false
		}
		channels[channel] = struct{}{}
	}

	marks := make(map[string]struct{}, len(snapshot.Marks))
	maxPairsPerBlock := len(snapshot.Channels) - 1
	for _, saved := range snapshot.Marks {
		if _, ok := channels[saved.Channel]; !ok {
			return false
		}
		if _, exists := marks[saved.Channel]; exists {
			return false
		}
		marks[saved.Channel] = struct{}{}

		if !validMarkName(saved.Mark) ||
			!finite(saved.Coherence) ||
			saved.Coherence < -1 || saved.Coherence > 1 ||
			!finite(saved.FoldEnergy) || saved.FoldEnergy < 0 ||
			!finite(saved.CorrSum) ||
			len(saved.Coherences) != saved.CorrCount ||
			saved.Samples < 0 || saved.CorrCount < 0 {
			return false
		}
		if saved.EffectSuppressed && !isLowFrequencyEffect(saved.Channel) {
			return false
		}

		if snapshot.Blocks == 0 {
			if saved.Mark != MarkHold ||
				saved.Samples != 0 ||
				saved.CorrCount != 0 ||
				len(saved.Coherences) != 0 ||
				saved.CorrSum != 0 ||
				saved.Coherence != 0 ||
				saved.FoldEnergy != 0 ||
				saved.FoldPass ||
				saved.EffectSuppressed {
				return false
			}
			continue
		}

		if saved.Samples != snapshot.Blocks ||
			saved.CorrCount > snapshot.Blocks*maxPairsPerBlock ||
			math.Abs(saved.CorrSum) > float64(saved.CorrCount)+1e-9 {
			return false
		}
		if saved.Mark != MarkHold && saved.Samples < snapshot.Config.MinSampleBlocks {
			return false
		}
		if saved.Mark != MarkHold && saved.CorrCount == 0 {
			return false
		}

		var observedSum float64
		for _, value := range saved.Coherences {
			if !finite(value) || value < -1 || value > 1 {
				return false
			}
			observedSum += value
		}
		if !closeEnough(saved.CorrSum, observedSum) {
			return false
		}
		expectedCoherence := medianCoherence(saved.Coherences)
		if !closeEnough(saved.Coherence, expectedCoherence) {
			return false
		}

		if saved.FoldPass != (saved.FoldEnergy >= snapshot.Config.MonoFoldFloor) {
			return false
		}
	}
	return true
}

func validSnapshotConfig(cfg Config) bool {
	return finite(cfg.CoherenceFloor) &&
		cfg.CoherenceFloor > 0 && cfg.CoherenceFloor <= 1 &&
		finite(cfg.MonoFoldFloor) &&
		cfg.MonoFoldFloor > 0 &&
		cfg.MinSampleBlocks >= 1
}

func validMarkName(mark string) bool {
	switch mark {
	case MarkHold, MarkInvert, MarkApplied, MarkReview:
		return true
	default:
		return false
	}
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func closeEnough(a, b float64) bool {
	scale := math.Max(1, math.Max(math.Abs(a), math.Abs(b)))
	return math.Abs(a-b) <= 1e-12*scale
}
