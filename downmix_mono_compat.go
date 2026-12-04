// Package task checks downmix weight sets for mono compatibility and keeps at
// most one weight set driving the mono fold of the programme output.
package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
)

var (
	// ErrWeightInvalid reports a configuration, channel table or weight value
	// that cannot describe a usable downmix weight set.
	ErrWeightInvalid = errors.New("downmix weight set is invalid")
	// ErrFoldBelowFloor reports a mono fold ratio that stays below the
	// configured floor.
	ErrFoldBelowFloor = errors.New("mono fold ratio is below the floor")
	// ErrNoActiveSet reports an operation that needs an adopted weight set
	// while none is in effect.
	ErrNoActiveSet = errors.New("no downmix weight set is active")
	// ErrSmoothRange reports a smooth block count outside the configured
	// range.
	ErrSmoothRange = errors.New("smooth block count is out of range")
	// ErrLayoutMismatch reports a block whose channel rows do not match the
	// source layout of the weight set.
	ErrLayoutMismatch = errors.New("block layout does not match the weight set")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid downmix snapshot")
)

// Known layout names. A source layout lists its channels in block row order;
// mono is the only target layout.
const (
	LayoutStereo  = "stereo"
	LayoutFiveOne = "5.1"
	LayoutQuad    = "quad"
	LayoutMono    = "mono"
)

// CenterChannel is the channel whose share of the input energy is watched
// separately from the total fold energy.
const CenterChannel = "C"

// SnapshotVersion identifies the snapshot layout written by Snapshot.
const SnapshotVersion = 1

// Config carries the two hard floors and the smoothing upper limit.
type Config struct {
	FoldFloor   float64
	CenterFloor float64
	MaxSmooth   int
}

// WeightSet is one candidate or adopted mapping from the source channels to a
// single mono target.
type WeightSet struct {
	ID      string
	Source  string
	Target  string
	Weights map[string]float64
}

// FoldReport is the outcome of folding one block with one weight set.
type FoldReport struct {
	MonoEnergy         float64
	InputEnergy        float64
	FoldRatio          float64
	CenterContribution float64
	Pass               bool
}

// Stats counts the work done by one checker.
type Stats struct {
	Proposals  int
	Checks     int
	Adopted    int
	Rejected   int
	BelowFloor int
	Smooths    int
}

// SmoothProgress reports how far a pending weight change has ramped.
type SmoothProgress struct {
	Span    int
	Step    int
	Ramping bool
}

// Snapshot is the complete restorable state of one checker: the adopted set,
// the applied weights, every candidate with its latest fold report, the
// rejected identifiers and the smoothing progress.
type Snapshot struct {
	Version    int
	Active     WeightSet
	HasActive  bool
	Applied    WeightSet
	Candidates []WeightSet
	Reports    map[string]FoldReport
	Rejected   []string
	Smooth     SmoothProgress
	RampFrom   WeightSet
	RampTo     WeightSet
	Stats      Stats
}

// channelLayouts defines the canonical row order for every supported source
// layout.
var channelLayouts = map[string][]string{
	LayoutStereo:  {"L", "R"},
	LayoutQuad:    {"L", "R", "SL", "SR"},
	LayoutFiveOne: {"L", "R", "C", "LFE", "SL", "SR"},
	LayoutMono:    {"M"},
}

// candidateRecord is the mutable registry entry behind one stable candidate
// identity.
type candidateRecord struct {
	set       WeightSet
	report    FoldReport
	hasReport bool
	rejected  bool
	adopted   bool
}

// DownmixMonoCompat owns the weight sets proposed by the console and the one
// set that currently drives the mono fold.
type DownmixMonoCompat struct {
	mu  sync.Mutex
	cfg Config

	candidates     map[string]*candidateRecord
	candidateOrder []string

	hasActive bool
	active    WeightSet
	applied   WeightSet

	rampFrom WeightSet
	rampTo   WeightSet
	smooth   SmoothProgress

	stats Stats
}

// NewDownmixMonoCompat validates the fold floor, the centre floor and the
// smoothing upper limit.
func NewDownmixMonoCompat(cfg Config) (*DownmixMonoCompat, error) {
	if !validFloor(cfg.FoldFloor) || !validFloor(cfg.CenterFloor) || cfg.MaxSmooth < 0 {
		return nil, fmt.Errorf("%w: floors must be finite, positive and at most 1, and MaxSmooth must be non-negative", ErrWeightInvalid)
	}
	return &DownmixMonoCompat{
		cfg:        cfg,
		candidates: make(map[string]*candidateRecord),
	}, nil
}

// Propose records one candidate weight set and returns it in the inactive
// candidate state.
func (d *DownmixMonoCompat) Propose(source, target string, weights map[string]float64) (WeightSet, error) {
	_, normalized, err := validateWeightMapping(source, target, weights)
	if err != nil {
		return WeightSet{}, err
	}
	id := weightSetID(source, target, normalized)

	d.mu.Lock()
	defer d.mu.Unlock()

	if record, ok := d.candidates[id]; ok {
		return cloneWeightSet(record.set), nil
	}

	set := WeightSet{
		ID:      id,
		Source:  source,
		Target:  target,
		Weights: cloneWeightMap(normalized),
	}
	d.candidates[id] = &candidateRecord{set: cloneWeightSet(set)}
	d.candidateOrder = append(d.candidateOrder, id)
	d.stats.Proposals++
	return cloneWeightSet(set), nil
}

// Check folds one block with the candidate weights and stores the report.
func (d *DownmixMonoCompat) Check(set WeightSet, block [][]float32) (FoldReport, error) {
	channels, weights, err := validateWeightSet(set)
	if err != nil {
		return FoldReport{}, err
	}
	report, err := evaluateBlock(d.cfg, channels, weights, block)
	if err != nil {
		return FoldReport{}, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.stats.Checks++
	if !report.Pass {
		d.stats.BelowFloor++
	}
	if record, ok := d.candidates[set.ID]; ok {
		record.report = report
		record.hasReport = true
	}
	return report, nil
}

// Adopt makes a checked and passing weight set the one in effect.
func (d *DownmixMonoCompat) Adopt(set WeightSet) error {
	if _, _, err := validateWeightSet(set); err != nil {
		return err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	record, ok := d.candidates[set.ID]
	if !ok || !weightSetsEqual(record.set, set) {
		return fmt.Errorf("%w: candidate %q was not proposed", ErrWeightInvalid, set.ID)
	}
	if record.rejected {
		return fmt.Errorf("%w: candidate %q was rejected", ErrWeightInvalid, set.ID)
	}
	if !record.hasReport || !record.report.Pass {
		return fmt.Errorf("%w: candidate %q has no passing fold report", ErrFoldBelowFloor, set.ID)
	}

	hadActive := d.hasActive
	adopted := cloneWeightSet(record.set)
	record.adopted = true

	d.hasActive = true
	d.active = cloneWeightSet(adopted)
	d.stats.Adopted++
	d.rampTo = cloneWeightSet(adopted)
	d.smooth = SmoothProgress{}

	if !hadActive {
		d.applied = cloneWeightSet(adopted)
		d.rampFrom = cloneWeightSet(adopted)
	} else {
		d.rampFrom = cloneWeightSet(d.applied)
	}
	return nil
}

// Reject marks a candidate weight set as refused.
func (d *DownmixMonoCompat) Reject(set WeightSet) error {
	if _, _, err := validateWeightSet(set); err != nil {
		return err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	record, ok := d.candidates[set.ID]
	if !ok || !weightSetsEqual(record.set, set) {
		return fmt.Errorf("%w: candidate %q was not proposed", ErrWeightInvalid, set.ID)
	}
	if record.adopted || (d.hasActive && d.active.ID == set.ID) {
		return fmt.Errorf("%w: an adopted active weight set cannot be rejected", ErrWeightInvalid)
	}
	if record.rejected {
		return nil
	}

	record.rejected = true
	d.stats.Rejected++
	return nil
}

// Active returns the adopted weight set when one is in effect.
func (d *DownmixMonoCompat) Active() (WeightSet, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.hasActive {
		return WeightSet{}, false
	}
	return cloneWeightSet(d.active), true
}

// Smooth validates a smoothing span and advances the ramp by one block.
func (d *DownmixMonoCompat) Smooth(blocks int) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.hasActive {
		return fmt.Errorf("%w: cannot smooth without an active weight set", ErrNoActiveSet)
	}
	if blocks < 0 || blocks > d.cfg.MaxSmooth {
		return fmt.Errorf("%w: blocks=%d, maximum=%d", ErrSmoothRange, blocks, d.cfg.MaxSmooth)
	}

	d.stats.Smooths++
	if blocks == 0 {
		d.smooth = SmoothProgress{}
		d.applied = cloneWeightSet(d.rampTo)
		return nil
	}

	d.smooth.Span = blocks
	d.smooth.Step++
	if d.smooth.Step > blocks {
		d.smooth.Step = blocks
	}

	if d.smooth.Step >= blocks {
		d.smooth.Ramping = false
		d.applied = cloneWeightSet(d.rampTo)
		return nil
	}

	d.smooth.Ramping = true
	ratio := float64(d.smooth.Step) / float64(blocks)
	weights := interpolateWeights(d.rampFrom.Weights, d.rampTo.Weights, ratio)
	d.applied = WeightSet{
		ID:      d.rampTo.ID,
		Source:  d.rampTo.Source,
		Target:  d.rampTo.Target,
		Weights: weights,
	}
	return nil
}

// MonoEnergy folds one block with the applied weights and returns its energy.
func (d *DownmixMonoCompat) MonoEnergy(block [][]float32) (float64, error) {
	d.mu.Lock()
	if !d.hasActive {
		d.mu.Unlock()
		return 0, ErrNoActiveSet
	}
	applied := cloneWeightSet(d.applied)
	cfg := d.cfg
	d.mu.Unlock()

	channels, weights, err := validateWeightSet(applied)
	if err != nil {
		return 0, err
	}
	report, err := evaluateBlock(cfg, channels, weights, block)
	if err != nil {
		return 0, err
	}
	return report.MonoEnergy, nil
}

// Snapshot captures the adopted set, the candidates, the fold reports, the
// smoothing progress and the counters.
func (d *DownmixMonoCompat) Snapshot() (Snapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	snapshot := Snapshot{
		Version:    SnapshotVersion,
		Active:     cloneWeightSet(d.active),
		HasActive:  d.hasActive,
		Applied:    cloneWeightSet(d.applied),
		Candidates: make([]WeightSet, 0, len(d.candidateOrder)),
		Reports:    make(map[string]FoldReport, len(d.candidates)),
		Rejected:   make([]string, 0),
		Smooth:     d.smooth,
		RampFrom:   cloneWeightSet(d.rampFrom),
		RampTo:     cloneWeightSet(d.rampTo),
		Stats:      d.stats,
	}

	for _, id := range d.candidateOrder {
		record := d.candidates[id]
		snapshot.Candidates = append(snapshot.Candidates, cloneWeightSet(record.set))
		if record.hasReport {
			snapshot.Reports[id] = record.report
		}
		if record.rejected {
			snapshot.Rejected = append(snapshot.Rejected, id)
		}
	}
	return snapshot, nil
}

// Restore replaces the checker state with the snapshot content.
func (d *DownmixMonoCompat) Restore(snapshot Snapshot) error {
	if err := validateSnapshot(snapshot, d.cfg.MaxSmooth); err != nil {
		return err
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	rejected := make(map[string]struct{}, len(snapshot.Rejected))
	for _, id := range snapshot.Rejected {
		rejected[id] = struct{}{}
	}

	candidates := make(map[string]*candidateRecord, len(snapshot.Candidates))
	order := make([]string, 0, len(snapshot.Candidates))
	for _, set := range snapshot.Candidates {
		_, isRejected := rejected[set.ID]
		record := &candidateRecord{
			set:      cloneWeightSet(set),
			rejected: isRejected,
			adopted:  snapshot.HasActive && snapshot.Active.ID == set.ID,
		}
		if report, ok := snapshot.Reports[set.ID]; ok {
			record.report = report
			record.hasReport = true
		}
		candidates[set.ID] = record
		order = append(order, set.ID)
	}

	d.candidates = candidates
	d.candidateOrder = order
	d.hasActive = snapshot.HasActive
	d.active = cloneWeightSet(snapshot.Active)
	d.applied = cloneWeightSet(snapshot.Applied)
	d.rampFrom = cloneWeightSet(snapshot.RampFrom)
	d.rampTo = cloneWeightSet(snapshot.RampTo)
	d.smooth = snapshot.Smooth
	d.stats = snapshot.Stats
	return nil
}

// Stats returns a copy of the counters.
func (d *DownmixMonoCompat) Stats() Stats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stats
}

func validFloor(value float64) bool {
	return finiteFloat(value) && value > 0 && value <= 1
}

func finiteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func validateWeightMapping(source, target string, weights map[string]float64) ([]string, map[string]float64, error) {
	channels, knownLayout := channelLayouts[source]
	if !knownLayout || target != LayoutMono {
		return nil, nil, fmt.Errorf("%w: unsupported layout %q to %q", ErrWeightInvalid, source, target)
	}
	if len(weights) != len(channels) {
		return nil, nil, fmt.Errorf("%w: weight table for %q has %d channels, want %d", ErrWeightInvalid, source, len(weights), len(channels))
	}

	normalized := make(map[string]float64, len(channels))
	for _, channel := range channels {
		value, present := weights[channel]
		if !present || !finiteFloat(value) {
			return nil, nil, fmt.Errorf("%w: channel %q has a missing or non-finite weight", ErrWeightInvalid, channel)
		}
		if value == 0 {
			value = 0
		}
		normalized[channel] = value
	}

	for channel := range weights {
		found := false
		for _, wanted := range channels {
			if channel == wanted {
				found = true
				break
			}
		}
		if !found {
			return nil, nil, fmt.Errorf("%w: weight table contains unknown channel %q", ErrWeightInvalid, channel)
		}
	}
	return channels, normalized, nil
}

func validateWeightSet(set WeightSet) ([]string, map[string]float64, error) {
	return validateWeightMapping(set.Source, set.Target, set.Weights)
}

func weightSetID(source, target string, weights map[string]float64) string {
	channels := make([]string, 0, len(weights))
	for channel := range weights {
		channels = append(channels, channel)
	}
	sort.Strings(channels)

	hash := sha256.New()
	_, _ = fmt.Fprintf(hash, "%s\x00%s\x00", source, target)
	for _, channel := range channels {
		_, _ = fmt.Fprintf(hash, "%s=%x;", channel, math.Float64bits(weights[channel]))
	}
	return "ws-" + hex.EncodeToString(hash.Sum(nil)[:12])
}

func cloneWeightMap(in map[string]float64) map[string]float64 {
	if in == nil {
		return nil
	}
	out := make(map[string]float64, len(in))
	for channel, value := range in {
		out[channel] = value
	}
	return out
}

func cloneWeightSet(in WeightSet) WeightSet {
	return WeightSet{
		ID:      in.ID,
		Source:  in.Source,
		Target:  in.Target,
		Weights: cloneWeightMap(in.Weights),
	}
}

func weightSetsEqual(a, b WeightSet) bool {
	if a.ID != b.ID || a.Source != b.Source || a.Target != b.Target || len(a.Weights) != len(b.Weights) {
		return false
	}
	for channel, value := range a.Weights {
		if other, ok := b.Weights[channel]; !ok || value != other {
			return false
		}
	}
	return true
}

func validateBlockShape(channels []string, block [][]float32) error {
	if len(block) != len(channels) {
		return fmt.Errorf("%w: block has %d channel rows, want %d", ErrLayoutMismatch, len(block), len(channels))
	}
	samples := len(block[0])
	if samples == 0 {
		return fmt.Errorf("%w: block has no samples", ErrLayoutMismatch)
	}
	for row, channel := range block {
		if len(channel) != samples {
			return fmt.Errorf("%w: channel row %d has %d samples, want %d", ErrLayoutMismatch, row, len(channel), samples)
		}
	}
	return nil
}

func evaluateBlock(cfg Config, channels []string, weights map[string]float64, block [][]float32) (FoldReport, error) {
	if err := validateBlockShape(channels, block); err != nil {
		return FoldReport{}, err
	}

	samples := len(block[0])
	centerRow := -1
	for row, channel := range channels {
		if channel == CenterChannel {
			centerRow = row
			break
		}
	}

	var inputEnergy float64
	var monoEnergy float64
	var centerEnergy float64
	for sample := 0; sample < samples; sample++ {
		folded := 0.0
		for row, channel := range channels {
			value := float64(block[row][sample])
			inputEnergy += value * value

			term := weights[channel] * value
			folded += term
			if row == centerRow {
				centerEnergy += term * term
			}
		}
		monoEnergy += folded * folded
	}

	foldRatio := 0.0
	if inputEnergy > 0 {
		foldRatio = monoEnergy / inputEnergy
	}
	centerContribution := centerContributionValue(channels, centerRow, block, centerEnergy, inputEnergy)

	return FoldReport{
		MonoEnergy:         monoEnergy,
		InputEnergy:        inputEnergy,
		FoldRatio:          foldRatio,
		CenterContribution: centerContribution,
		Pass:               foldRatio >= cfg.FoldFloor && centerContribution >= cfg.CenterFloor,
	}, nil
}

func centerContributionValue(channels []string, centerRow int, block [][]float32, centerEnergy, inputEnergy float64) float64 {
	if centerRow >= 0 {
		if inputEnergy <= 0 {
			return 0
		}
		return centerEnergy / inputEnergy
	}

	// A stereo layout has no discrete C channel. Its coherent L/R mid signal
	// is the phantom centre that must remain present in the mono fold.
	if len(channels) == 2 && channels[0] == "L" && channels[1] == "R" && inputEnergy > 0 {
		var midEnergy float64
		for sample := range block[0] {
			mid := (float64(block[0][sample]) + float64(block[1][sample])) * 0.5
			midEnergy += mid * mid
		}
		return midEnergy / inputEnergy
	}

	// Layouts without a centre channel do not apply the discrete centre floor.
	return 1
}

func interpolateWeights(from, to map[string]float64, ratio float64) map[string]float64 {
	interpolated := make(map[string]float64, len(to))
	for channel, target := range to {
		start := from[channel]
		interpolated[channel] = start + (target-start)*ratio
	}
	return interpolated
}

func validateSnapshot(snapshot Snapshot, maxSmooth int) error {
	if snapshot.Version != SnapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot version %d", ErrInvalidSnapshot, snapshot.Version)
	}

	candidateIDs := make(map[string]struct{}, len(snapshot.Candidates))
	for _, set := range snapshot.Candidates {
		if set.ID == "" {
			return fmt.Errorf("%w: candidate has an empty identifier", ErrInvalidSnapshot)
		}
		if _, _, err := validateWeightMapping(set.Source, set.Target, set.Weights); err != nil {
			return fmt.Errorf("%w: candidate %q has an invalid layout or weights", ErrInvalidSnapshot, set.ID)
		}
		if _, exists := candidateIDs[set.ID]; exists {
			return fmt.Errorf("%w: duplicate candidate %q", ErrInvalidSnapshot, set.ID)
		}
		candidateIDs[set.ID] = struct{}{}
	}

	if snapshot.HasActive {
		if snapshot.Active.ID == "" {
			return fmt.Errorf("%w: active set has an empty identifier", ErrInvalidSnapshot)
		}
		if _, _, err := validateWeightSet(snapshot.Active); err != nil {
			return fmt.Errorf("%w: active set is invalid", ErrInvalidSnapshot)
		}
		if _, ok := candidateIDs[snapshot.Active.ID]; !ok {
			return fmt.Errorf("%w: active set %q is absent from candidates", ErrInvalidSnapshot, snapshot.Active.ID)
		}
		if _, _, err := validateWeightSet(snapshot.Applied); err != nil {
			return fmt.Errorf("%w: applied set is invalid", ErrInvalidSnapshot)
		}
	} else if snapshot.Active.ID != "" || len(snapshot.Active.Weights) != 0 ||
		snapshot.Applied.ID != "" || len(snapshot.Applied.Weights) != 0 {
		return fmt.Errorf("%w: inactive snapshot contains active weight state", ErrInvalidSnapshot)
	}

	for id := range snapshot.Reports {
		if _, ok := candidateIDs[id]; !ok {
			return fmt.Errorf("%w: report refers to unknown candidate %q", ErrInvalidSnapshot, id)
		}
	}
	for _, id := range snapshot.Rejected {
		if _, ok := candidateIDs[id]; !ok {
			return fmt.Errorf("%w: rejected identifier %q is not a candidate", ErrInvalidSnapshot, id)
		}
	}

	progress := snapshot.Smooth
	if progress.Span < 0 || progress.Span > maxSmooth || progress.Step < 0 || progress.Step > progress.Span {
		return fmt.Errorf("%w: smooth progress is outside the configured range", ErrInvalidSnapshot)
	}
	if progress.Ramping {
		if progress.Span == 0 || progress.Step == 0 || progress.Step >= progress.Span {
			return fmt.Errorf("%w: ramping progress is inconsistent", ErrInvalidSnapshot)
		}
		if _, _, err := validateWeightSet(snapshot.RampFrom); err != nil {
			return fmt.Errorf("%w: ramp source is invalid", ErrInvalidSnapshot)
		}
		if _, _, err := validateWeightSet(snapshot.RampTo); err != nil {
			return fmt.Errorf("%w: ramp destination is invalid", ErrInvalidSnapshot)
		}
	}
	if len(snapshot.RampFrom.Weights) > 0 {
		if _, _, err := validateWeightSet(snapshot.RampFrom); err != nil {
			return fmt.Errorf("%w: ramp source is invalid", ErrInvalidSnapshot)
		}
	}
	if len(snapshot.RampTo.Weights) > 0 {
		if _, _, err := validateWeightSet(snapshot.RampTo); err != nil {
			return fmt.Errorf("%w: ramp destination is invalid", ErrInvalidSnapshot)
		}
	}
	return nil
}
