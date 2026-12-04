// Package task keeps the low-frequency effect channel on an isolated low-pass
// branch and blends it back into the main mix under a peak ceiling.
package task

import (
	"errors"
	"math"
	"sync"
)

var (
	// ErrCutoffInvalid reports a low-pass cutoff outside the accepted range.
	ErrCutoffInvalid = errors.New("lfe cutoff is out of range")
	// ErrGainInvalid reports a blend gain outside the accepted range.
	ErrGainInvalid = errors.New("blend gain is out of range")
	// ErrPeakExceeded reports a blended output whose peak passes the ceiling.
	ErrPeakExceeded = errors.New("blended peak exceeds the ceiling")
	// ErrLfeMissing reports a block without the configured lfe channel.
	ErrLfeMissing = errors.New("configured lfe channel is missing")
	// ErrStateInvalid reports an operation that the branch state does not allow.
	ErrStateInvalid = errors.New("lfe branch state does not allow the operation")
	// ErrInvalidSnapshot reports snapshot content that cannot be restored.
	ErrInvalidSnapshot = errors.New("invalid lfe isolator snapshot")
)

// Accepted cutoff range, gain range, the blend gain step taken by the
// protection paths and the branch state names.
const (
	MinCutoffHz = 20
	MaxCutoffHz = 500

	MinGainDB  = -24.0
	MaxGainDB  = 0.0
	GainStepDB = 3.0

	SnapshotVersion = 1

	BranchActive   = "active"
	BranchBypassed = "bypassed"
	BranchMuted    = "muted"

	PolarityPositive = "+"
	PolarityNegative = "-"
	PolaritySilent   = "0"
)

const (
	// correlationThreshold is the minimum absolute Pearson correlation that
	// counts as the LFE branch being tightly coupled to the main mix.
	correlationThreshold = 0.9
	// correlationEnergyEpsilon floors the centered energy used by the
	// correlation check so constant or silent rows never trigger protection.
	correlationEnergyEpsilon = 1e-12
)

// Config carries the lfe channel index, the peak ceiling of the blended
// output and the starting cutoff and gain.
type Config struct {
	LfeChannel int
	PeakLimit  float64
	CutoffHz   int
	GainDB     float64
}

// LfeSplit is the outcome of separating one block: the main rows without the
// lfe channel, the low-passed lfe branch, the cutoff used for the block, the
// source row of the lfe channel and the polarity marker of the main rows.
type LfeSplit struct {
	Main     [][]float32
	Lfe      []float32
	CutoffHz int
	Channel  int
	Polarity string
}

// LfeState is the queryable state of the isolator.
type LfeState struct {
	Branch     string
	CutoffHz   int
	GainDB     float64
	PeakGuards int
}

// PendingChange holds a cutoff or gain change that takes effect on the next
// block.
type PendingChange struct {
	HasCutoff bool
	CutoffHz  int
	HasGain   bool
	GainDB    float64
}

// Snapshot is the restorable state of the isolator: the branch state, the
// cutoff and gain in effect, the protection counters and the pending change.
type Snapshot struct {
	Version    int
	Branch     string
	CutoffHz   int
	GainDB     float64
	PeakGuards int
	CorrGuards int
	Pending    PendingChange
}

// Stats counts the work done by one isolator.
type Stats struct {
	Splits     int
	Blends     int
	PeakGuards int
	CorrGuards int
	LfeMissing int
}

// DownmixLfeIsolator owns the isolated lfe branch and the blend gain that
// feeds it back into the main mix. Every public entry point serializes on
// mu so concurrent callers always observe whole, consistent state.
type DownmixLfeIsolator struct {
	mu sync.Mutex

	cfg Config

	// branch is the current LFE branch mode: active, bypassed or muted.
	branch string
	// cutoffHz and gainDB are the values in effect for the current block.
	cutoffHz int
	gainDB   float64

	// ready marks that a successful Split established a blendable branch
	// since the last Reset; blockLen is the length of that separated row.
	ready    bool
	blockLen int

	// pending holds validated changes that commit at the next block boundary.
	pending PendingChange

	peakGuards int
	corrGuards int
	stats      Stats
}

// NewDownmixLfeIsolator stores the channel table, the peak ceiling and the
// starting cutoff and gain.
func NewDownmixLfeIsolator(cfg Config) *DownmixLfeIsolator {
	return &DownmixLfeIsolator{
		cfg:      cfg,
		branch:   BranchActive,
		cutoffHz: cfg.CutoffHz,
		gainDB:   cfg.GainDB,
	}
}

// validCutoffHz reports whether h lies in the accepted cutoff range.
func validCutoffHz(h int) bool {
	return h >= MinCutoffHz && h <= MaxCutoffHz
}

// validGainDB reports whether db is finite and inside the accepted gain range.
func validGainDB(db float64) bool {
	return !math.IsNaN(db) && !math.IsInf(db, 0) && db >= MinGainDB && db <= MaxGainDB
}

// clampGainDB keeps a protection-adjusted gain inside the accepted range.
func clampGainDB(db float64) float64 {
	if db < MinGainDB {
		return MinGainDB
	}
	if db > MaxGainDB {
		return MaxGainDB
	}
	return db
}

// gainFactor converts a gain in decibels to a linear multiplier.
func gainFactor(gainDB float64) float64 {
	return math.Pow(10, gainDB/20.0)
}

// peakOf returns the largest absolute sample of a block.
func peakOf(block []float32) float64 {
	peak := 0.0
	for _, sample := range block {
		if absolute := math.Abs(float64(sample)); absolute > peak {
			peak = absolute
		}
	}
	return peak
}

// lowPassLfe applies the independent LFE low-pass branch. The one-pole state
// is local to the block and seeded with the first sample, so a steady row
// passes at unity DC gain and repeating a block (even after other blocks)
// yields bit-identical results. The normalized coefficient maps the accepted
// cutoff window onto [0.04, 1]: 500 Hz is effectively open while 20 Hz strongly
// attenuates alternating content.
func lowPassLfe(row []float32, cutoffHz int) []float32 {
	length := len(row)
	filtered := make([]float32, length)
	if length == 0 {
		return filtered
	}
	alpha := float64(cutoffHz) / float64(MaxCutoffHz)
	previous := float64(row[0])
	filtered[0] = row[0]
	for i := 1; i < length; i++ {
		current := float64(row[i])
		previous += alpha * (current - previous)
		filtered[i] = float32(previous)
	}
	return filtered
}

// mainPolarity derives the polarity marker from the main rows only; the LFE
// row never participates. A positive aggregate marks "+", a negative one "-"
// and silence "0".
func mainPolarity(main [][]float32) string {
	var aggregate float64
	for _, row := range main {
		for _, sample := range row {
			aggregate += float64(sample)
		}
	}
	switch {
	case aggregate > 0:
		return PolarityPositive
	case aggregate < 0:
		return PolarityNegative
	default:
		return PolaritySilent
	}
}

// highlyCorrelated reports whether two equal-length AC signals move together
// strongly enough to trigger correlation protection. Constant or silent rows
// have no centered energy and are never treated as correlated.
func highlyCorrelated(main, lfe []float32) bool {
	length := len(main)
	if length < 2 || len(lfe) != length {
		return false
	}
	var meanMain, meanLfe float64
	for i := 0; i < length; i++ {
		meanMain += float64(main[i])
		meanLfe += float64(lfe[i])
	}
	meanMain /= float64(length)
	meanLfe /= float64(length)

	var covariance, energyMain, energyLfe float64
	for i := 0; i < length; i++ {
		deltaMain := float64(main[i]) - meanMain
		deltaLfe := float64(lfe[i]) - meanLfe
		covariance += deltaMain * deltaLfe
		energyMain += deltaMain * deltaMain
		energyLfe += deltaLfe * deltaLfe
	}
	if energyMain <= correlationEnergyEpsilon || energyLfe <= correlationEnergyEpsilon {
		return false
	}
	correlation := covariance / math.Sqrt(energyMain*energyLfe)
	if math.IsNaN(correlation) {
		return false
	}
	return math.Abs(correlation) >= correlationThreshold
}

// commitPendingLocked applies the validated pending changes at a block boundary
// and clears the pending slot. Callers must hold d.mu.
func (d *DownmixLfeIsolator) commitPendingLocked() {
	if d.pending.HasCutoff {
		d.cutoffHz = d.pending.CutoffHz
	}
	if d.pending.HasGain {
		d.gainDB = d.pending.GainDB
	}
	d.pending = PendingChange{}
}

// Configure records a cutoff and gain change that takes effect on the next
// block. Out-of-range values are rejected without touching the current or
// pending configuration.
func (d *DownmixLfeIsolator) Configure(cutoffHz int, gainDB float64) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !validCutoffHz(cutoffHz) {
		return ErrCutoffInvalid
	}
	if !validGainDB(gainDB) {
		return ErrGainInvalid
	}
	d.pending = PendingChange{
		HasCutoff: true,
		CutoffHz:  cutoffHz,
		HasGain:   true,
		GainDB:    gainDB,
	}
	return nil
}

// Split separates the lfe channel from the block and low-passes it on its own
// branch. The input block is never modified and repeated splits of the same
// block produce identical results.
func (d *DownmixLfeIsolator) Split(block [][]float32) (LfeSplit, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.stats.Splits++
	// The block boundary is where requested changes become the block's values;
	// the whole block below uses one cutoff and one gain snapshot.
	d.commitPendingLocked()

	channel := d.cfg.LfeChannel
	if channel < 0 || channel >= len(block) {
		d.branch = BranchBypassed
		d.stats.LfeMissing++
		return LfeSplit{}, ErrLfeMissing
	}
	lfeSource := block[channel]
	length := len(lfeSource)

	// Main is a deep mirror of every row except the configured LFE row; the
	// LFE channel never participates in main weights or polarity.
	main := make([][]float32, 0, len(block)-1)
	for index, row := range block {
		if index == channel {
			continue
		}
		main = append(main, append([]float32(nil), row...))
	}

	var lfe []float32
	if d.branch == BranchMuted {
		lfe = make([]float32, length)
	} else {
		lfe = lowPassLfe(lfeSource, d.cutoffHz)
	}
	polarity := mainPolarity(main)

	d.ready = true
	d.blockLen = length
	if d.branch == BranchBypassed {
		// A complete block restores the branch after a missing-channel bypass.
		d.branch = BranchActive
	}

	return LfeSplit{
		Main:     main,
		Lfe:      lfe,
		CutoffHz: d.cutoffHz,
		Channel:  channel,
		Polarity: polarity,
	}, nil
}

// Blend adds the low-passed branch to the main signal under the current block
// gain and the peak ceiling. It requires a prior successful Split and rows
// whose length matches the separated branch. A ceiling violation lowers the
// effective gain by one protection step, returns an empty output and leaves
// the same block ready for a retry at the new gain.
func (d *DownmixLfeIsolator) Blend(main, lfe []float32) ([]float32, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.ready || d.branch == BranchBypassed {
		return nil, ErrStateInvalid
	}
	if len(main) != len(lfe) || len(lfe) != d.blockLen {
		return nil, ErrStateInvalid
	}

	d.stats.Blends++

	// Tight main/LFE coupling only trims the blend gain; the branch stays
	// active and the protection event is counted once per detection.
	if highlyCorrelated(main, lfe) {
		d.corrGuards++
		d.stats.CorrGuards++
		d.gainDB = clampGainDB(d.gainDB - GainStepDB)
	}

	factor := gainFactor(d.gainDB)
	length := len(main)
	output := make([]float32, length)
	peak := 0.0
	for i := 0; i < length; i++ {
		sample := float32(float64(main[i]) + factor*float64(lfe[i]))
		output[i] = sample
		if absolute := math.Abs(float64(sample)); absolute > peak {
			peak = absolute
		}
	}

	if peak > d.cfg.PeakLimit {
		d.peakGuards++
		d.stats.PeakGuards++
		d.gainDB = clampGainDB(d.gainDB - GainStepDB)
		return nil, ErrPeakExceeded
	}
	return output, nil
}

// SetGain records a blend gain change that takes effect on the next block.
func (d *DownmixLfeIsolator) SetGain(db float64) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !validGainDB(db) {
		return ErrGainInvalid
	}
	d.pending.HasGain = true
	d.pending.GainDB = db
	return nil
}

// Mute silences or restores the lfe branch. While muted every split branch is
// zero; unmuting resumes blending at the current gain.
func (d *DownmixLfeIsolator) Mute(lfe bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if lfe {
		d.branch = BranchMuted
	} else {
		d.branch = BranchActive
	}
	return nil
}

// Peak reports the largest absolute sample of a block.
func (d *DownmixLfeIsolator) Peak(block []float32) float64 {
	return peakOf(block)
}

// State reports the branch state, the cutoff and gain in effect and the peak
// protection counter.
func (d *DownmixLfeIsolator) State() LfeState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return LfeState{
		Branch:     d.branch,
		CutoffHz:   d.cutoffHz,
		GainDB:     d.gainDB,
		PeakGuards: d.peakGuards,
	}
}

// Reset returns the isolator to the construction configuration and clears the
// accumulated counters and the pending change.
func (d *DownmixLfeIsolator) Reset() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.branch = BranchActive
	d.cutoffHz = d.cfg.CutoffHz
	d.gainDB = d.cfg.GainDB
	d.pending = PendingChange{}
	d.ready = false
	d.blockLen = 0
	d.peakGuards = 0
	d.corrGuards = 0
	d.stats = Stats{}
	return nil
}

// Snapshot captures the branch state, the cutoff and gain in effect, the
// protection counters and the pending change.
func (d *DownmixLfeIsolator) Snapshot() (Snapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	return Snapshot{
		Version:    SnapshotVersion,
		Branch:     d.branch,
		CutoffHz:   d.cutoffHz,
		GainDB:     d.gainDB,
		PeakGuards: d.peakGuards,
		CorrGuards: d.corrGuards,
		Pending:    d.pending,
	}, nil
}

// Restore replaces the isolator state with the snapshot content. Every field
// is validated before any mutation, so a damaged or contradictory snapshot
// returns ErrInvalidSnapshot and leaves the current state untouched.
// Restoring the same snapshot repeatedly is idempotent.
func (d *DownmixLfeIsolator) Restore(snapshot Snapshot) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if snapshot.Version != SnapshotVersion {
		return ErrInvalidSnapshot
	}
	switch snapshot.Branch {
	case BranchActive, BranchBypassed, BranchMuted:
	default:
		return ErrInvalidSnapshot
	}
	if !validCutoffHz(snapshot.CutoffHz) || !validGainDB(snapshot.GainDB) {
		return ErrInvalidSnapshot
	}
	if snapshot.PeakGuards < 0 || snapshot.CorrGuards < 0 {
		return ErrInvalidSnapshot
	}

	if snapshot.Pending.HasCutoff {
		if !validCutoffHz(snapshot.Pending.CutoffHz) {
			return ErrInvalidSnapshot
		}
	} else if snapshot.Pending.CutoffHz != 0 {
		return ErrInvalidSnapshot
	}
	if snapshot.Pending.HasGain {
		if !validGainDB(snapshot.Pending.GainDB) {
			return ErrInvalidSnapshot
		}
	} else if snapshot.Pending.GainDB != 0 {
		return ErrInvalidSnapshot
	}

	d.branch = snapshot.Branch
	d.cutoffHz = snapshot.CutoffHz
	d.gainDB = snapshot.GainDB
	d.peakGuards = snapshot.PeakGuards
	d.corrGuards = snapshot.CorrGuards
	d.pending = snapshot.Pending
	// Guard counters are part of the restorable state and stay aligned with
	// the counters exposed through Stats.
	d.stats.PeakGuards = snapshot.PeakGuards
	d.stats.CorrGuards = snapshot.CorrGuards
	return nil
}

// Stats returns a copy of the counters.
func (d *DownmixLfeIsolator) Stats() Stats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.stats
}
