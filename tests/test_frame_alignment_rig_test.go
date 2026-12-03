package task

import (
	"errors"
	"math"
	"runtime"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-dev-09"
)

func newRig(t *testing.T) *impl.FrameAlignmentRig {
	t.Helper()
	rig := impl.NewFrameAlignmentRig()
	if rig == nil {
		t.Fatal("NewFrameAlignmentRig returned nil")
	}
	return rig
}

func mustMount(t *testing.T, rig *impl.FrameAlignmentRig) {
	t.Helper()
	if err := rig.MountJig(); err != nil {
		t.Fatalf("MountJig failed: %v", err)
	}
}

func mustSetSkew(t *testing.T, rig *impl.FrameAlignmentRig, angle, diagonal float64) {
	t.Helper()
	if err := rig.SetSkew(angle, diagonal); err != nil {
		t.Fatalf("SetSkew(%v, %v) failed: %v", angle, diagonal, err)
	}
}

func mustMeasure(t *testing.T, rig *impl.FrameAlignmentRig) float64 {
	t.Helper()
	value, err := rig.Measure()
	if err != nil {
		t.Fatalf("Measure failed: %v", err)
	}
	return value
}

func mustAlign(t *testing.T, rig *impl.FrameAlignmentRig) {
	t.Helper()
	if err := rig.Align(); err != nil {
		t.Fatalf("Align failed: %v", err)
	}
}

func TestNewRigStartsIdle(t *testing.T) {
	rig := newRig(t)
	stats := rig.Stats()
	if stats.JigMounted {
		t.Fatalf("new rig reports a mounted jig: %+v", stats)
	}
	if stats.Measurements != 0 || stats.Alignments != 0 {
		t.Fatalf("new rig counters = %d measurements / %d alignments, want zero", stats.Measurements, stats.Alignments)
	}
	if stats.Residual != 0 {
		t.Fatalf("new rig residual = %v, want 0", stats.Residual)
	}
	if stats.DriftFactor != 1.0 {
		t.Fatalf("new rig drift factor = %v, want 1.0 so that an untouched frame does not drift", stats.DriftFactor)
	}
	if stats.WearRate != 1.0 {
		t.Fatalf("new rig wear rate = %v, want 1.0", stats.WearRate)
	}
}

func TestMountAndDismountJig(t *testing.T) {
	rig := newRig(t)
	mustMount(t, rig)
	if !rig.Stats().JigMounted {
		t.Fatal("Stats reports no mounted jig right after MountJig")
	}
	if err := rig.MountJig(); !errors.Is(err, impl.ErrAlreadyMounted) {
		t.Fatalf("second MountJig error = %v, want ErrAlreadyMounted", err)
	}
	if err := rig.DismountJig(); err != nil {
		t.Fatalf("DismountJig failed: %v", err)
	}
	if rig.Stats().JigMounted {
		t.Fatal("Stats reports a mounted jig right after DismountJig")
	}
	if err := rig.DismountJig(); !errors.Is(err, impl.ErrJigMissing) {
		t.Fatalf("DismountJig without a mounted jig error = %v, want ErrJigMissing", err)
	}
}

func TestMeasureRequiresMountedJig(t *testing.T) {
	rig := newRig(t)
	value, err := rig.Measure()
	if !errors.Is(err, impl.ErrJigMissing) {
		t.Fatalf("Measure without a mounted jig error = %v, want ErrJigMissing", err)
	}
	if value != 0 {
		t.Fatalf("Measure without a mounted jig = %v, want 0", value)
	}
	mustMount(t, rig)
	if _, err := rig.Measure(); err != nil {
		t.Fatalf("Measure with a mounted jig failed: %v", err)
	}
	if err := rig.DismountJig(); err != nil {
		t.Fatalf("DismountJig failed: %v", err)
	}
	if _, err := rig.Measure(); !errors.Is(err, impl.ErrJigMissing) {
		t.Fatalf("Measure after DismountJig error = %v, want ErrJigMissing", err)
	}
	if got := rig.Stats().Measurements; got != 1 {
		t.Fatalf("measurement count = %d, want only the one accepted reading", got)
	}
}

func TestMeasureWithoutWrittenSkewIsZero(t *testing.T) {
	rig := newRig(t)
	mustMount(t, rig)
	first := mustMeasure(t, rig)
	if first != 0 {
		t.Fatalf("first Measure on an unwritten frame = %v, want 0", first)
	}
	second := mustMeasure(t, rig)
	if second != first {
		t.Fatalf("repeated Measure = %v after %v, want the same reading", second, first)
	}
	if got := rig.Stats().Measurements; got != 2 {
		t.Fatalf("measurement count = %d, want 2", got)
	}
}

func TestComposeOffsetFromAngleAndDiagonal(t *testing.T) {
	rig := newRig(t)
	mustMount(t, rig)
	mustSetSkew(t, rig, 0.5, 0.75)
	if got := mustMeasure(t, rig); got != 1.25 {
		t.Fatalf("measurement for an angle of 0.5 and a diagonal difference of 0.75 = %v, want the sum 1.25", got)
	}
	mustSetSkew(t, rig, 1.25, 0.75)
	if got := mustMeasure(t, rig); got != 2.0 {
		t.Fatalf("measurement after rewriting the skew = %v, want the new sum 2.0", got)
	}
	if got := rig.Residual(); got != 2.0 {
		t.Fatalf("residual after rewriting the skew = %v, want the new sum 2.0", got)
	}
}

func TestSetSkewRejectsInvalidInput(t *testing.T) {
	rig := newRig(t)
	mustMount(t, rig)
	mustSetSkew(t, rig, 0.625, 0.5)
	if got := mustMeasure(t, rig); got != 1.125 {
		t.Fatalf("measurement before the rejected writes = %v, want 1.125", got)
	}

	bad := []struct {
		angle    float64
		diagonal float64
	}{
		{-0.25, 0.5},
		{0.5, -0.25},
		{math.NaN(), 0.5},
		{0.5, math.NaN()},
		{math.Inf(1), 0.5},
		{0.5, math.Inf(-1)},
	}
	for _, tc := range bad {
		if err := rig.SetSkew(tc.angle, tc.diagonal); !errors.Is(err, impl.ErrSkewInvalid) {
			t.Fatalf("SetSkew(%v, %v) error = %v, want ErrSkewInvalid", tc.angle, tc.diagonal, err)
		}
	}
	if got := rig.Residual(); got != 1.125 {
		t.Fatalf("residual after rejected writes = %v, want the untouched 1.125", got)
	}
	if got := mustMeasure(t, rig); got != 1.125 {
		t.Fatalf("measurement after rejected writes = %v, want the untouched 1.125", got)
	}
}

func TestAlignRequiresJigAndMeasurement(t *testing.T) {
	rig := newRig(t)
	mustSetSkew(t, rig, 2.0, 0.5)
	if err := rig.Align(); !errors.Is(err, impl.ErrJigMissing) {
		t.Fatalf("Align without a mounted jig error = %v, want ErrJigMissing", err)
	}
	mustMount(t, rig)
	if err := rig.Align(); !errors.Is(err, impl.ErrJigMissing) {
		t.Fatalf("Align before any measurement error = %v, want ErrJigMissing", err)
	}
	mustMeasure(t, rig)
	mustAlign(t, rig)
	if got := rig.Residual(); got != 1.25 {
		t.Fatalf("residual after the first calibration = %v, want half of 2.5 = 1.25", got)
	}
}

func TestAlignHalvesResidualAndRemeasure(t *testing.T) {
	rig := newRig(t)
	mustMount(t, rig)
	mustSetSkew(t, rig, 2.0, 0.5)
	if got := mustMeasure(t, rig); got != 2.5 {
		t.Fatalf("measurement before calibration = %v, want 2.5", got)
	}
	mustAlign(t, rig)
	if got := rig.Residual(); got != 1.25 {
		t.Fatalf("residual after one calibration = %v, want 1.25", got)
	}
	if got := mustMeasure(t, rig); got != 1.25 {
		t.Fatalf("measurement after one calibration = %v, want the new residual 1.25", got)
	}
	mustAlign(t, rig)
	if got := rig.Residual(); got != 0.625 {
		t.Fatalf("residual after two calibrations = %v, want 0.625", got)
	}
	if got := mustMeasure(t, rig); got != 0.625 {
		t.Fatalf("measurement after two calibrations = %v, want the new residual 0.625", got)
	}
	stats := rig.Stats()
	if stats.Alignments != 2 {
		t.Fatalf("alignment count = %d, want 2", stats.Alignments)
	}
	if stats.Measurements != 3 {
		t.Fatalf("measurement count = %d, want 3", stats.Measurements)
	}
}

func TestAlignPinsResidualAtRaisedFloor(t *testing.T) {
	rig := newRig(t)
	if err := rig.SetStructuralDamage(0.75); err != nil {
		t.Fatalf("SetStructuralDamage(0.75) failed: %v", err)
	}
	mustMount(t, rig)
	mustSetSkew(t, rig, 1.5, 0.5)
	mustMeasure(t, rig)
	mustAlign(t, rig)
	mustAlign(t, rig)
	if got := rig.Residual(); got != 0.75 {
		t.Fatalf("residual after halving below the damaged floor = %v, want the floor 0.75", got)
	}
	if got := rig.Stats().Alignments; got != 2 {
		t.Fatalf("alignment count = %d, want 2", got)
	}
}

func TestDriftFactorBelowThresholdIsOne(t *testing.T) {
	rig := newRig(t)
	mustSetSkew(t, rig, 0.25, 0.25)
	if got := rig.DriftFactor(); got != 1.0 {
		t.Fatalf("drift factor for an offset of 0.5 = %v, want 1.0", got)
	}
	if got := rig.WearRate(); got != 1.0 {
		t.Fatalf("wear rate for an offset of 0.5 = %v, want 1.0", got)
	}
	stats := rig.Stats()
	if stats.DriftFactor != 1.0 || stats.WearRate != 1.0 {
		t.Fatalf("Stats drift/wear = %v/%v, want 1.0/1.0 for an offset of 0.5", stats.DriftFactor, stats.WearRate)
	}
}

func TestDriftFactorAboveThresholdScales(t *testing.T) {
	rig := newRig(t)
	mustSetSkew(t, rig, 1.0, 0.5)
	if got := rig.DriftFactor(); got != 1.5 {
		t.Fatalf("drift factor for an offset of 1.5 = %v, want 1.5", got)
	}
	if got := rig.WearRate(); got != 2.25 {
		t.Fatalf("wear rate for an offset of 1.5 = %v, want 2.25", got)
	}
	mustSetSkew(t, rig, 1.5, 1.0)
	if got := rig.DriftFactor(); got != 2.5 {
		t.Fatalf("drift factor for an offset of 2.5 = %v, want 2.5", got)
	}
	if got := rig.WearRate(); got != 6.25 {
		t.Fatalf("wear rate for an offset of 2.5 = %v, want 6.25", got)
	}
}

func TestAlignLowersDriftAndWear(t *testing.T) {
	rig := newRig(t)
	mustSetSkew(t, rig, 2.5, 0)
	if got := rig.DriftFactor(); got != 2.5 {
		t.Fatalf("drift factor for a raw offset of 2.5 = %v, want 2.5", got)
	}
	if got := rig.WearRate(); got != 6.25 {
		t.Fatalf("wear rate for a raw offset of 2.5 = %v, want 6.25", got)
	}
	mustMount(t, rig)
	mustMeasure(t, rig)
	mustAlign(t, rig)
	if got := rig.Residual(); got != 1.25 {
		t.Fatalf("residual after one calibration = %v, want 1.25", got)
	}
	if got := rig.DriftFactor(); got != 1.25 {
		t.Fatalf("drift factor after one calibration = %v, want 1.25", got)
	}
	if got := rig.Stats().WearRate; got != 1.5625 {
		t.Fatalf("wear rate after one calibration = %v, want 1.5625", got)
	}
	mustAlign(t, rig)
	if got := rig.Residual(); got != 0.625 {
		t.Fatalf("residual after two calibrations = %v, want 0.625", got)
	}
	if got := rig.DriftFactor(); got != 1.0 {
		t.Fatalf("drift factor for a residual of 0.625 = %v, want 1.0", got)
	}
	if got := rig.WearRate(); got != 1.0 {
		t.Fatalf("wear rate for a residual of 0.625 = %v, want 1.0", got)
	}
}

func TestStructuralDamageKeepsResidualFloor(t *testing.T) {
	rig := newRig(t)
	if err := rig.SetStructuralDamage(0.5); err != nil {
		t.Fatalf("SetStructuralDamage(0.5) failed: %v", err)
	}
	mustMount(t, rig)
	mustSetSkew(t, rig, 1.5, 0.5)
	mustMeasure(t, rig)
	mustAlign(t, rig)
	mustAlign(t, rig)
	if got := rig.Residual(); got != 0.5 {
		t.Fatalf("residual at the damaged floor = %v, want 0.5", got)
	}
	if err := rig.Align(); !errors.Is(err, impl.ErrStructuralDamage) {
		t.Fatalf("Align at the damaged floor error = %v, want ErrStructuralDamage", err)
	}
	if got := rig.Residual(); got != 0.5 {
		t.Fatalf("residual after the rejected calibration = %v, want the unchanged 0.5", got)
	}
	if got := rig.Stats().Alignments; got != 2 {
		t.Fatalf("alignment count after the rejected calibration = %d, want 2", got)
	}
}

func TestSnapshotRestoreKeepsRigState(t *testing.T) {
	rig := newRig(t)
	if err := rig.SetStructuralDamage(0.75); err != nil {
		t.Fatalf("SetStructuralDamage(0.75) failed: %v", err)
	}
	mustMount(t, rig)
	mustSetSkew(t, rig, 2.0, 0.5)
	mustMeasure(t, rig)
	mustAlign(t, rig)
	data, err := rig.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	if err := rig.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrSkewInvalid) {
		t.Fatalf("Restore of malformed data error = %v, want ErrSkewInvalid", err)
	}
	if got := rig.Residual(); got != 1.25 {
		t.Fatalf("residual after the rejected Restore = %v, want the untouched 1.25", got)
	}
	if got := rig.Stats().Alignments; got != 1 {
		t.Fatalf("alignment count after the rejected Restore = %d, want 1", got)
	}

	restored := newRig(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	stats := restored.Stats()
	if !stats.JigMounted {
		t.Fatalf("restored rig reports no mounted jig: %+v", stats)
	}
	if stats.Measurements != 1 || stats.Alignments != 1 {
		t.Fatalf("restored counters = %d measurements / %d alignments, want 1/1", stats.Measurements, stats.Alignments)
	}
	if stats.Residual != 1.25 {
		t.Fatalf("restored residual = %v, want 1.25", stats.Residual)
	}
	if got := mustMeasure(t, restored); got != 1.25 {
		t.Fatalf("measurement on the restored rig = %v, want 1.25", got)
	}
	mustAlign(t, restored)
	if got := restored.Residual(); got != 0.75 {
		t.Fatalf("residual after calibrating through the restored damage = %v, want the damaged floor 0.75", got)
	}
}

func TestConcurrentReadersSeeWholeAlign(t *testing.T) {
	rig := newRig(t)
	mustMount(t, rig)
	mustSetSkew(t, rig, 2.5, 0)
	mustMeasure(t, rig)

	type observation struct {
		alignments int
		residual   float64
		drift      float64
	}
	const readers = 8
	const loops = 120
	start := make(chan struct{})
	out := make(chan observation, readers*loops)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				stats := rig.Stats()
				out <- observation{alignments: stats.Alignments, residual: stats.Residual, drift: stats.DriftFactor}
				runtime.Gosched()
			}
		}()
	}
	close(start)
	mustAlign(t, rig)
	wg.Wait()
	close(out)

	seen := 0
	for obs := range out {
		seen++
		switch {
		case obs.alignments == 0 && obs.residual == 2.5 && obs.drift == 2.5:
		case obs.alignments == 1 && obs.residual == 1.25 && obs.drift == 1.25:
		default:
			t.Fatalf("observed a mixed reading after one calibration: %+v", obs)
		}
	}
	if seen != readers*loops {
		t.Fatalf("collected %d readings, want %d", seen, readers*loops)
	}
}
