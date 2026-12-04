// Package task keeps a channel layout registry whose every channel change
// opens a new layout generation, and only measurements taken against the
// current generation may drive polarity marks and the programme downmix.
package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

var (
	// ErrLayoutUnknown reports a layout that was never defined, a layout whose
	// definition cannot be used, or a channel that is not part of the current
	// layout.
	ErrLayoutUnknown = errors.New("layout is unknown or the channel is not part of the current layout")
	// ErrActivateMidBlock reports a layout change requested while a block is
	// open; the change has to wait for the block boundary.
	ErrActivateMidBlock = errors.New("layout cannot change in the middle of a block")
	// ErrBlockOpen reports a block begin on an already open block or a block
	// end without an open block.
	ErrBlockOpen = errors.New("block begin and block end are not paired")
	// ErrGenerationStale reports a polarity request whose measurement belongs
	// to an older layout generation.
	ErrGenerationStale = errors.New("the measurement belongs to an older layout generation")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid layout snapshot")
	// ErrBlockTooShort reports a measurement block shorter than the configured
	// minimum.
	ErrBlockTooShort = errors.New("the measurement block is too short")
	// ErrConfigInvalid reports a configuration that cannot describe a usable
	// registry.
	ErrConfigInvalid = errors.New("invalid downmix layout configuration")
)

// SnapshotVersion identifies the snapshot format written by Snapshot and
// accepted by Restore.
const SnapshotVersion = 1

// Config carries the layout channel cap and the shortest block Analyze
// accepts.
type Config struct {
	MaxChannels int
	MinSamples  int
}

// Measure is one coherence measurement of one channel against the reference
// channel of its layout at the generation that was current when it was taken.
type Measure struct {
	Channel    string
	Generation int
	Coherence  float64
	Samples    int
}

// PolarityMark is the polarity state derived from the measurement of one
// channel in the current generation.
type PolarityMark struct {
	Channel    string
	Generation int
	Inverted   bool
	Coherence  float64
}

// DownmixStats counts the work done by one registry.
type DownmixStats struct {
	Activations int
	Analyses    int
	Marks       int
	StaleMarks  int
	Blocks      int
	Restores    int
}

// storedMeasure keeps the measurement together with the sampled block it was
// computed from, so a later channel can use it as a coherence reference.
type storedMeasure struct {
	Measure Measure
	Block   []float32
}

// layoutSnapshot is the serialised form of the whole restorable state:
// layout definitions, the current layout, the generation and every channel
// measurement.
type layoutSnapshot struct {
	Version    int
	Layouts    map[string][]string
	Current    string
	Generation int
	Measures   map[string]storedMeasure
	Stats      DownmixStats
}

// DownmixLayoutGeneration owns the layout definitions, the generation counter
// and the measurements belonging to each generation.
type DownmixLayoutGeneration struct {
	mu sync.RWMutex

	cfg        Config
	layouts    map[string][]string
	current    string
	generation int
	measures   map[string]storedMeasure

	blockOpen bool
	// pendingLayout is a layout switch requested inside a block; it is applied
	// atomically at the beginning of the next block.
	pendingLayout string

	stats DownmixStats
}

// NewDownmixLayoutGeneration validates the configuration and returns an empty
// registry.
func NewDownmixLayoutGeneration(cfg Config) (*DownmixLayoutGeneration, error) {
	if cfg.MaxChannels <= 0 || cfg.MinSamples <= 0 {
		return nil, ErrConfigInvalid
	}
	return &DownmixLayoutGeneration{
		cfg:      cfg,
		layouts:  make(map[string][]string),
		measures: make(map[string]storedMeasure),
	}, nil
}

// Define registers or replaces the channel order of one named layout.
func (d *DownmixLayoutGeneration) Define(layout string, channels []string) error {
	if len(channels) == 0 || len(channels) > d.cfg.MaxChannels || hasDuplicateOrEmpty(channels) {
		return ErrLayoutUnknown
	}

	ordered := make([]string, len(channels))
	copy(ordered, channels)

	d.mu.Lock()
	defer d.mu.Unlock()
	d.layouts[layout] = ordered
	return nil
}

// Activate makes one defined layout current and returns the generation the
// next block has to use.
func (d *DownmixLayoutGeneration) Activate(layout string) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if _, ok := d.layouts[layout]; !ok {
		return 0, ErrLayoutUnknown
	}

	if d.blockOpen {
		if layout == d.current {
			return d.generation, nil
		}
		// The switch cannot split a block: remember it and apply it at the
		// next block boundary while this block keeps the old layout.
		d.pendingLayout = layout
		return d.generation, ErrActivateMidBlock
	}

	d.pendingLayout = ""
	gen := d.applyLayoutLocked(layout)
	return gen, nil
}

// Generation returns the generation of the layout that is currently in
// effect.
func (d *DownmixLayoutGeneration) Generation() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.generation
}

// Analyze samples one channel of the current layout and records its coherence
// measurement for the current generation.
func (d *DownmixLayoutGeneration) Analyze(channel string, block []float32) (Measure, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.channelInCurrentLocked(channel) {
		return Measure{}, ErrLayoutUnknown
	}
	if len(block) < d.cfg.MinSamples {
		return Measure{}, ErrBlockTooShort
	}

	samples := make([]float32, len(block))
	copy(samples, block)

	coherence := d.coherenceLocked(channel, samples)
	measure := Measure{
		Channel:    channel,
		Generation: d.generation,
		Coherence:  coherence,
		Samples:    len(samples),
	}
	d.measures[channel] = storedMeasure{Measure: measure, Block: samples}
	d.stats.Analyses++
	return measure, nil
}

// Mark returns the polarity mark of one channel when its measurement belongs
// to the current generation.
func (d *DownmixLayoutGeneration) Mark(channel string) (PolarityMark, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.channelInCurrentLocked(channel) {
		return PolarityMark{}, ErrLayoutUnknown
	}
	stored, ok := d.measures[channel]
	if !ok || stored.Measure.Generation != d.generation {
		d.stats.StaleMarks++
		return PolarityMark{}, ErrGenerationStale
	}

	d.stats.Marks++
	return PolarityMark{
		Channel:    channel,
		Generation: stored.Measure.Generation,
		Inverted:   stored.Measure.Coherence < 0,
		Coherence:  stored.Measure.Coherence,
	}, nil
}

// Measured reports whether one channel has been sampled in the current
// generation and still belongs to the current layout.
func (d *DownmixLayoutGeneration) Measured(channel string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if !d.channelInCurrentLocked(channel) {
		return false
	}
	stored, ok := d.measures[channel]
	return ok && stored.Measure.Generation == d.generation
}

// BeginBlock opens one processing block.
func (d *DownmixLayoutGeneration) BeginBlock() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.blockOpen {
		return ErrBlockOpen
	}

	// A switch deferred from the previous block takes effect exactly here:
	// layout change, generation advance and measurement clearing happen in one
	// atomic step before any sample of the new block is processed.
	if d.pendingLayout != "" {
		layout := d.pendingLayout
		d.pendingLayout = ""
		if _, ok := d.layouts[layout]; ok {
			d.applyLayoutLocked(layout)
		}
	}

	d.blockOpen = true
	d.stats.Blocks++
	return nil
}

// EndBlock closes the open block. A layout change requested while the block
// was open stays pending until the next BeginBlock, where it is applied before
// any sample of the new block is processed.
func (d *DownmixLayoutGeneration) EndBlock() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.blockOpen {
		return ErrBlockOpen
	}
	d.blockOpen = false
	return nil
}

// Mix folds the sampled channels of the current layout into one output frame
// lane; channels without a current measurement contribute silence.
func (d *DownmixLayoutGeneration) Mix(frames map[string][]float32) ([]float32, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	for channel := range frames {
		if !d.channelInCurrentLocked(channel) {
			return nil, ErrLayoutUnknown
		}
	}

	outputLen := 0
	for _, samples := range frames {
		if len(samples) > outputLen {
			outputLen = len(samples)
		}
	}

	mixed := make([]float32, outputLen)
	for channel, samples := range frames {
		stored, ok := d.measures[channel]
		if !ok || stored.Measure.Generation != d.generation {
			// Unsampled or stale channels stay silent: they must not borrow
			// a neighbour's samples and must not enter the sum.
			continue
		}
		for i, value := range samples {
			mixed[i] += value
		}
	}
	return mixed, nil
}

// Snapshot serialises the layout definitions, the current layout, the
// generation and every channel measurement.
func (d *DownmixLayoutGeneration) Snapshot() ([]byte, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	layouts := make(map[string][]string, len(d.layouts))
	for name, channels := range d.layouts {
		dup := make([]string, len(channels))
		copy(dup, channels)
		layouts[name] = dup
	}

	measures := make(map[string]storedMeasure, len(d.measures))
	for channel, stored := range d.measures {
		block := make([]float32, len(stored.Block))
		copy(block, stored.Block)
		measures[channel] = storedMeasure{
			Measure: stored.Measure,
			Block:   block,
		}
	}

	snapshot := layoutSnapshot{
		Version:    SnapshotVersion,
		Layouts:    layouts,
		Current:    d.current,
		Generation: d.generation,
		Measures:   measures,
		Stats:      d.stats,
	}
	return json.Marshal(snapshot)
}

// Restore replaces the whole restorable state with the snapshot content.
func (d *DownmixLayoutGeneration) Restore(data []byte) error {
	var snapshot layoutSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrInvalidSnapshot
	}
	if snapshot.Version != SnapshotVersion {
		return ErrInvalidSnapshot
	}
	if len(snapshot.Layouts) == 0 {
		return ErrInvalidSnapshot
	}

	layouts := make(map[string][]string, len(snapshot.Layouts))
	for name, channels := range snapshot.Layouts {
		if name == "" || len(channels) == 0 || len(channels) > d.cfg.MaxChannels || hasDuplicateOrEmpty(channels) {
			return ErrInvalidSnapshot
		}
		dup := make([]string, len(channels))
		copy(dup, channels)
		layouts[name] = dup
	}

	currentChannels, ok := layouts[snapshot.Current]
	if !ok || len(currentChannels) == 0 {
		return ErrInvalidSnapshot
	}
	if snapshot.Generation <= 0 {
		return ErrInvalidSnapshot
	}

	measures := make(map[string]storedMeasure, len(snapshot.Measures))
	for channel, stored := range snapshot.Measures {
		if channel == "" || channel != stored.Measure.Channel || stored.Measure.Generation <= 0 ||
			stored.Measure.Generation > snapshot.Generation || len(stored.Block) != stored.Measure.Samples {
			return ErrInvalidSnapshot
		}
		block := make([]float32, len(stored.Block))
		copy(block, stored.Block)
		measures[channel] = storedMeasure{Measure: stored.Measure, Block: block}
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.layouts = layouts
	d.current = snapshot.Current
	d.generation = snapshot.Generation
	d.measures = measures
	d.blockOpen = false
	d.pendingLayout = ""
	d.stats = snapshot.Stats
	d.stats.Restores++
	return nil
}

// Stats returns a copy of the counters.
func (d *DownmixLayoutGeneration) Stats() DownmixStats {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.stats
}

// applyLayoutLocked makes the given defined layout current. Activating the
// layout already in effect keeps the generation and every measurement; any
// other layout opens a new generation and clears the measurements in one
// atomic step so no reader can observe a new generation beside old data.
func (d *DownmixLayoutGeneration) applyLayoutLocked(layout string) int {
	if layout == d.current {
		return d.generation
	}
	d.current = layout
	d.generation++
	d.measures = make(map[string]storedMeasure)
	d.stats.Activations++
	return d.generation
}

// channelInCurrentLocked reports whether the channel belongs to the layout
// currently in effect. With no active layout every channel is unknown.
func (d *DownmixLayoutGeneration) channelInCurrentLocked(channel string) bool {
	channels, ok := d.layouts[d.current]
	if !ok {
		return false
	}
	for _, name := range channels {
		if name == channel {
			return true
		}
	}
	return false
}

// coherenceLocked computes the Pearson correlation between the sampled block
// and the reference channel's block. The first channel of the current layout
// is the reference; when no reference sample exists yet, or either signal has
// no variance, the channel is treated as coherently in phase.
func (d *DownmixLayoutGeneration) coherenceLocked(channel string, block []float32) float64 {
	channels, ok := d.layouts[d.current]
	if !ok || len(channels) == 0 {
		return 1
	}
	reference := channels[0]
	if channel == reference {
		return 1
	}
	ref, ok := d.measures[reference]
	if !ok || ref.Measure.Generation != d.generation || len(ref.Block) == 0 {
		return 1
	}

	n := len(block)
	if len(ref.Block) < n {
		n = len(ref.Block)
	}

	var sumX, sumY, sumXY, sumXX, sumYY float64
	for i := 0; i < n; i++ {
		x := float64(ref.Block[i])
		y := float64(block[i])
		sumX += x
		sumY += y
		sumXY += x * y
		sumXX += x * x
		sumYY += y * y
	}

	denominator := math.Sqrt((float64(n)*sumXX - sumX*sumX) * (float64(n)*sumYY - sumY*sumY))
	if denominator == 0 {
		return 1
	}
	return (float64(n)*sumXY - sumX*sumY) / denominator
}

// hasDuplicateOrEmpty reports whether the channel list repeats a name or
// contains an empty name.
func hasDuplicateOrEmpty(channels []string) bool {
	seen := make(map[string]struct{}, len(channels))
	for _, channel := range channels {
		if channel == "" {
			return true
		}
		if _, ok := seen[channel]; ok {
			return true
		}
		seen[channel] = struct{}{}
	}
	return false
}
