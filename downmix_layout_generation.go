// Package task keeps a channel layout registry whose every channel change
// opens a new layout generation, and only measurements taken against the
// current generation may drive polarity marks and the programme downmix.
package task

import "errors"

// errNotImplemented marks every entry point whose behaviour still has to be
// built.
var errNotImplemented = errors.New("not implemented")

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
	cfg Config
}

// NewDownmixLayoutGeneration validates the configuration and returns an empty
// registry.
func NewDownmixLayoutGeneration(cfg Config) (*DownmixLayoutGeneration, error) {
	return nil, errNotImplemented
}

// Define registers or replaces the channel order of one named layout.
func (d *DownmixLayoutGeneration) Define(layout string, channels []string) error {
	return errNotImplemented
}

// Activate makes one defined layout current and returns the generation the
// next block has to use.
func (d *DownmixLayoutGeneration) Activate(layout string) (int, error) {
	return 0, errNotImplemented
}

// Generation returns the generation of the layout that is currently in
// effect.
func (d *DownmixLayoutGeneration) Generation() int {
	return 0
}

// Analyze samples one channel of the current layout and records its coherence
// measurement for the current generation.
func (d *DownmixLayoutGeneration) Analyze(channel string, block []float32) (Measure, error) {
	return Measure{}, errNotImplemented
}

// Mark returns the polarity mark of one channel when its measurement belongs
// to the current generation.
func (d *DownmixLayoutGeneration) Mark(channel string) (PolarityMark, error) {
	return PolarityMark{}, errNotImplemented
}

// Measured reports whether one channel has been sampled in the current
// generation and still belongs to the current layout.
func (d *DownmixLayoutGeneration) Measured(channel string) bool {
	return false
}

// BeginBlock opens one processing block.
func (d *DownmixLayoutGeneration) BeginBlock() error {
	return errNotImplemented
}

// EndBlock closes the open block and applies a layout change that was
// requested in the middle of it.
func (d *DownmixLayoutGeneration) EndBlock() error {
	return errNotImplemented
}

// Mix folds the sampled channels of the current layout into one output frame
// lane; channels without a current measurement contribute silence.
func (d *DownmixLayoutGeneration) Mix(frames map[string][]float32) ([]float32, error) {
	return nil, errNotImplemented
}

// Snapshot serialises the layout definitions, the current layout, the
// generation and every channel measurement.
func (d *DownmixLayoutGeneration) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole restorable state with the snapshot content.
func (d *DownmixLayoutGeneration) Restore(data []byte) error {
	return errNotImplemented
}

// Stats returns a copy of the counters.
func (d *DownmixLayoutGeneration) Stats() DownmixStats {
	return DownmixStats{}
}
