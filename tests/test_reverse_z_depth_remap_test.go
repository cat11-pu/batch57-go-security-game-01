package task

import (
	"errors"
	"math"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-07"
)

func mustRemap(t *testing.T, bits int) *impl.ReverseZDepthRemap {
	t.Helper()
	m, err := impl.NewReverseZDepthRemap(bits)
	if err != nil {
		t.Fatalf("NewReverseZDepthRemap(%d) failed: %v", bits, err)
	}
	if m == nil {
		t.Fatalf("NewReverseZDepthRemap(%d) returned nil", bits)
	}
	return m
}

func quantum(bits int) float64 {
	return 1 / float64((int64(1)<<bits)-1)
}

func TestNewValidatesBitDepth(t *testing.T) {
	for _, bits := range []int{16, 24, 32} {
		m, err := impl.NewReverseZDepthRemap(bits)
		if err != nil {
			t.Fatalf("NewReverseZDepthRemap(%d) failed: %v", bits, err)
		}
		if m == nil {
			t.Fatalf("NewReverseZDepthRemap(%d) returned nil", bits)
		}
		if stats := m.Stats(); stats.BitDepth != bits {
			t.Fatalf("Stats().BitDepth after New(%d) = %d, want %d", bits, stats.BitDepth, bits)
		}
	}
	for _, bits := range []int{0, 8, 15, 20, 33, 64} {
		m, err := impl.NewReverseZDepthRemap(bits)
		if !errors.Is(err, impl.ErrInvalidBitDepth) {
			t.Fatalf("NewReverseZDepthRemap(%d) error = %v, want ErrInvalidBitDepth", bits, err)
		}
		if m != nil {
			t.Fatalf("NewReverseZDepthRemap(%d) returned a remapper for an unsupported bit depth", bits)
		}
	}
}

func TestEndpointMappingIsExact(t *testing.T) {
	m := mustRemap(t, 24)

	first, err := m.ToReversed(0)
	if err != nil {
		t.Fatalf("ToReversed(0) failed: %v", err)
	}
	if first != 1 {
		t.Fatalf("ToReversed(0) = %v, want exactly 1", first)
	}
	second, err := m.ToReversed(1)
	if err != nil {
		t.Fatalf("ToReversed(1) failed: %v", err)
	}
	if second != 0 {
		t.Fatalf("ToReversed(1) = %v, want exactly 0", second)
	}
	third, err := m.FromReversed(1)
	if err != nil {
		t.Fatalf("FromReversed(1) failed: %v", err)
	}
	if third != 0 {
		t.Fatalf("FromReversed(1) = %v, want exactly 0", third)
	}
	ok, err := m.EndpointCheck()
	if err != nil {
		t.Fatalf("EndpointCheck failed: %v", err)
	}
	if !ok {
		t.Fatal("EndpointCheck reports an endpoint deviation")
	}
}

func TestQuantizeUsesConstructionGrid(t *testing.T) {
	m16 := mustRemap(t, 16)
	if got := m16.Quantize(0); got != 0 {
		t.Fatalf("16-bit Quantize(0) = %v, want 0", got)
	}
	if got := m16.Quantize(1); got != 1 {
		t.Fatalf("16-bit Quantize(1) = %v, want 1", got)
	}
	if got, want := m16.Quantize(0.5), 32768.0/65535.0; got != want {
		t.Fatalf("16-bit Quantize(0.5) = %v, want %v", got, want)
	}

	m24 := mustRemap(t, 24)
	if got := m24.Quantize(0); got != 0 {
		t.Fatalf("24-bit Quantize(0) = %v, want 0", got)
	}
	if got := m24.Quantize(1); got != 1 {
		t.Fatalf("24-bit Quantize(1) = %v, want 1", got)
	}
	if got, want := m24.Quantize(0.25), 4194304.0/16777215.0; got != want {
		t.Fatalf("24-bit Quantize(0.25) = %v, want %v", got, want)
	}

	m32 := mustRemap(t, 32)
	if got, want := m32.Quantize(0.5), math.Round(0.5*4294967295)/4294967295; got != want {
		t.Fatalf("32-bit Quantize(0.5) = %v, want %v", got, want)
	}
}

func TestQuantizeTieRoundsUpAndNegativeZero(t *testing.T) {
	m := mustRemap(t, 16)
	half := m.Quantize(0.5)
	if !(half > 0.5) {
		t.Fatalf("16-bit Quantize(0.5) = %v, want a value above the midpoint", half)
	}
	if want := 32768.0 / 65535.0; half != want {
		t.Fatalf("16-bit Quantize(0.5) = %v, want %v", half, want)
	}

	negZero := m.Quantize(math.Copysign(0, -1))
	if negZero != 0 {
		t.Fatalf("Quantize(-0) = %v, want 0", negZero)
	}
	if math.Signbit(negZero) {
		t.Fatal("Quantize(-0) kept the negative sign")
	}
	if got := m.Quantize(-3); got != 0 {
		t.Fatalf("Quantize(-3) = %v, want 0", got)
	}
	if got := m.Quantize(4); got != 1 {
		t.Fatalf("Quantize(4) = %v, want 1", got)
	}
}

func TestReverseNormalRoundTripWithinOneQuantum(t *testing.T) {
	m := mustRemap(t, 24)
	step := quantum(24)
	for _, value := range []float64{0.1, 0.25, 0.5, 0.75, 0.9} {
		reversed, err := m.ToReversed(value)
		if err != nil {
			t.Fatalf("ToReversed(%v) failed: %v", value, err)
		}
		back, err := m.FromReversed(reversed)
		if err != nil {
			t.Fatalf("FromReversed(%v) failed: %v", reversed, err)
		}
		if diff := math.Abs(back - value); diff > step {
			t.Fatalf("reversed then normal round trip of %v drifted by %v, allowed %v", value, diff, step)
		}

		normal, err := m.FromReversed(value)
		if err != nil {
			t.Fatalf("FromReversed(%v) failed: %v", value, err)
		}
		backAgain, err := m.ToReversed(normal)
		if err != nil {
			t.Fatalf("ToReversed(%v) failed: %v", normal, err)
		}
		if diff := math.Abs(backAgain - value); diff > step {
			t.Fatalf("normal then reversed round trip of %v drifted by %v, allowed %v", value, diff, step)
		}
	}
}

func TestZeroOneMinusOneConversionAndClamp(t *testing.T) {
	m := mustRemap(t, 24)
	step := quantum(24)

	if got, err := m.ZeroOneToMinusOne(0); err != nil || got != -1 {
		t.Fatalf("ZeroOneToMinusOne(0) = %v, %v, want -1, nil", got, err)
	}
	if got, err := m.ZeroOneToMinusOne(1); err != nil || got != 1 {
		t.Fatalf("ZeroOneToMinusOne(1) = %v, %v, want 1, nil", got, err)
	}
	if got, err := m.MinusOneToZeroOne(-1); err != nil || got != 0 {
		t.Fatalf("MinusOneToZeroOne(-1) = %v, %v, want 0, nil", got, err)
	}
	if got, err := m.MinusOneToZeroOne(1); err != nil || got != 1 {
		t.Fatalf("MinusOneToZeroOne(1) = %v, %v, want 1, nil", got, err)
	}

	mid, err := m.ZeroOneToMinusOne(0.25)
	if err != nil {
		t.Fatalf("ZeroOneToMinusOne(0.25) failed: %v", err)
	}
	if diff := math.Abs(mid - (-0.5)); diff > 2*step {
		t.Fatalf("ZeroOneToMinusOne(0.25) = %v, want about -0.5 (diff %v)", mid, diff)
	}
	ndc, err := m.MinusOneToZeroOne(0.5)
	if err != nil {
		t.Fatalf("MinusOneToZeroOne(0.5) failed: %v", err)
	}
	if diff := math.Abs(ndc - 0.75); diff > 2*step {
		t.Fatalf("MinusOneToZeroOne(0.5) = %v, want about 0.75 (diff %v)", ndc, diff)
	}

	if got, err := m.ZeroOneToMinusOne(-2); err != nil || got != -1 {
		t.Fatalf("ZeroOneToMinusOne(-2) = %v, %v, want the clamped -1", got, err)
	}
	if got, err := m.ZeroOneToMinusOne(3); err != nil || got != 1 {
		t.Fatalf("ZeroOneToMinusOne(3) = %v, %v, want the clamped 1", got, err)
	}
	if got, err := m.MinusOneToZeroOne(-3); err != nil || got != 0 {
		t.Fatalf("MinusOneToZeroOne(-3) = %v, %v, want the clamped 0", got, err)
	}
	if got, err := m.MinusOneToZeroOne(3); err != nil || got != 1 {
		t.Fatalf("MinusOneToZeroOne(3) = %v, %v, want the clamped 1", got, err)
	}

	if stats := m.Stats(); stats.Clamped != 4 || stats.Processed != 10 {
		t.Fatalf("Stats after conversions = %+v, want 10 processed and 4 clamped", stats)
	}
}

func TestOutOfRangeValuesClamp(t *testing.T) {
	m := mustRemap(t, 24)

	below, err := m.ToReversed(-0.5)
	if err != nil {
		t.Fatalf("ToReversed(-0.5) failed: %v", err)
	}
	if below != 1 {
		t.Fatalf("ToReversed(-0.5) = %v, want the clamped far plane 1", below)
	}
	above, err := m.ToReversed(2)
	if err != nil {
		t.Fatalf("ToReversed(2) failed: %v", err)
	}
	if above != 0 {
		t.Fatalf("ToReversed(2) = %v, want the clamped plane 0", above)
	}
	lowReverse, err := m.FromReversed(-2)
	if err != nil {
		t.Fatalf("FromReversed(-2) failed: %v", err)
	}
	if lowReverse != 1 {
		t.Fatalf("FromReversed(-2) = %v, want 1", lowReverse)
	}
	highReverse, err := m.FromReversed(3)
	if err != nil {
		t.Fatalf("FromReversed(3) failed: %v", err)
	}
	if highReverse != 0 {
		t.Fatalf("FromReversed(3) = %v, want 0", highReverse)
	}
	sameHigh, err := m.Remap(1.5, impl.ConventionNormal, impl.ConventionNormal)
	if err != nil {
		t.Fatalf("Remap(1.5) failed: %v", err)
	}
	if sameHigh != 1 {
		t.Fatalf("Remap(1.5, normal, normal) = %v, want 1", sameHigh)
	}
	sameLow, err := m.Remap(-0.1, impl.ConventionNormal, impl.ConventionNormal)
	if err != nil {
		t.Fatalf("Remap(-0.1) failed: %v", err)
	}
	if sameLow != 0 {
		t.Fatalf("Remap(-0.1, normal, normal) = %v, want 0", sameLow)
	}

	if stats := m.Stats(); stats.Clamped != 6 || stats.Processed != 6 {
		t.Fatalf("Stats after clamped values = %+v, want 6 processed and 6 clamped", stats)
	}
}

func TestRemapSameConventionEqualsQuantize(t *testing.T) {
	m := mustRemap(t, 16)
	for _, value := range []float64{0, 0.1, 0.25, 0.5, 0.75, 1} {
		got, err := m.Remap(value, impl.ConventionNormal, impl.ConventionNormal)
		if err != nil {
			t.Fatalf("Remap(%v, normal, normal) failed: %v", value, err)
		}
		if want := m.Quantize(value); got != want {
			t.Fatalf("Remap(%v, normal, normal) = %v, want Quantize = %v", value, got, want)
		}
		got, err = m.Remap(value, impl.ConventionReversed, impl.ConventionReversed)
		if err != nil {
			t.Fatalf("Remap(%v, reversed, reversed) failed: %v", value, err)
		}
		if want := m.Quantize(value); got != want {
			t.Fatalf("Remap(%v, reversed, reversed) = %v, want Quantize = %v", value, got, want)
		}
	}

	crossed, err := m.Remap(0.5, impl.ConventionNormal, impl.ConventionReversed)
	if err != nil {
		t.Fatalf("Remap(0.5, normal, reversed) failed: %v", err)
	}
	if diff := math.Abs(crossed - 0.5); diff > quantum(16) {
		t.Fatalf("Remap(0.5, normal, reversed) = %v, want about 0.5 (diff %v)", crossed, diff)
	}
}

func TestRemapRejectsUnknownConvention(t *testing.T) {
	m := mustRemap(t, 16)

	if _, err := m.Remap(0.5, impl.Convention("log"), impl.ConventionNormal); !errors.Is(err, impl.ErrInvalidConvention) {
		t.Fatalf("Remap with an unknown source convention error = %v, want ErrInvalidConvention", err)
	}
	if _, err := m.Remap(0.5, impl.ConventionNormal, impl.Convention("")); !errors.Is(err, impl.ErrInvalidConvention) {
		t.Fatalf("Remap with a blank target convention error = %v, want ErrInvalidConvention", err)
	}
	out, err := m.RemapBuffer([]float64{0.5}, impl.Convention("log"), impl.ConventionNormal)
	if !errors.Is(err, impl.ErrInvalidConvention) {
		t.Fatalf("RemapBuffer with an unknown convention error = %v, want ErrInvalidConvention", err)
	}
	if out != nil {
		t.Fatalf("RemapBuffer with an unknown convention returned %v, want nil", out)
	}

	stats := m.Stats()
	if stats.Rejected != 3 {
		t.Fatalf("Stats().Rejected after rejected calls = %d, want 3", stats.Rejected)
	}
	if stats.LastError == "" {
		t.Fatal("Stats().LastError is empty after rejected calls")
	}
	if stats.Processed != 0 {
		t.Fatalf("Stats().Processed after rejected calls = %d, want 0", stats.Processed)
	}
}

func TestRemapBufferReturnsIndependentCopy(t *testing.T) {
	m := mustRemap(t, 24)
	in := []float64{0.1, 0.25, 0.5, 0.75, 0.9}
	out, err := m.RemapBuffer(in, impl.ConventionNormal, impl.ConventionReversed)
	if err != nil {
		t.Fatalf("RemapBuffer failed: %v", err)
	}
	if len(out) != len(in) {
		t.Fatalf("RemapBuffer returned %d values, want %d", len(out), len(in))
	}
	step := quantum(24)
	for i := range in {
		if diff := math.Abs(out[i] - (1 - in[i])); diff > step {
			t.Fatalf("RemapBuffer[%d] = %v, want about %v (diff %v)", i, out[i], 1-in[i], diff)
		}
	}

	out[0] = 42
	if in[0] != 0.1 {
		t.Fatalf("writing the result changed the input: input[0] = %v, want 0.1", in[0])
	}
	kept := out[1]
	in[1] = -3
	if out[1] != kept {
		t.Fatalf("writing the input changed the result: result[1] = %v, want %v", out[1], kept)
	}
}

func TestRemapBufferEmptyRejected(t *testing.T) {
	m := mustRemap(t, 24)

	out, err := m.RemapBuffer(nil, impl.ConventionNormal, impl.ConventionReversed)
	if !errors.Is(err, impl.ErrBufferEmpty) {
		t.Fatalf("RemapBuffer(nil) error = %v, want ErrBufferEmpty", err)
	}
	if out != nil {
		t.Fatalf("RemapBuffer(nil) returned %v, want nil", out)
	}
	out, err = m.RemapBuffer([]float64{}, impl.ConventionNormal, impl.ConventionReversed)
	if !errors.Is(err, impl.ErrBufferEmpty) {
		t.Fatalf("RemapBuffer(empty) error = %v, want ErrBufferEmpty", err)
	}
	if out != nil {
		t.Fatalf("RemapBuffer(empty) returned %v, want nil", out)
	}
}

func TestRemapBufferPreservesOrderAndCounts(t *testing.T) {
	m := mustRemap(t, 24)
	in := []float64{0.25, 0.5, 0.75}
	out, err := m.RemapBuffer(in, impl.ConventionNormal, impl.ConventionReversed)
	if err != nil {
		t.Fatalf("RemapBuffer failed: %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("RemapBuffer returned %d values, want 3", len(out))
	}
	step := quantum(24)
	if diff := math.Abs(out[0] - 0.75); diff > step {
		t.Fatalf("result[0] = %v, want about 0.75", out[0])
	}
	if diff := math.Abs(out[1] - 0.5); diff > step {
		t.Fatalf("result[1] = %v, want about 0.5", out[1])
	}
	if diff := math.Abs(out[2] - 0.25); diff > step {
		t.Fatalf("result[2] = %v, want about 0.25", out[2])
	}

	stats := m.Stats()
	if stats.Batches != 1 || stats.Elements != 3 || stats.Processed != 3 {
		t.Fatalf("Stats after one buffer = %+v, want one batch, three elements and three processed values", stats)
	}
	if stats.BitDepth != 24 {
		t.Fatalf("Stats().BitDepth = %d, want 24", stats.BitDepth)
	}
}

func TestSnapshotRestoreKeepsBitDepthCountsAndResult(t *testing.T) {
	m := mustRemap(t, 16)
	if _, err := m.ToReversed(0.5); err != nil {
		t.Fatalf("ToReversed(0.5) failed: %v", err)
	}
	if _, err := m.Remap(2, impl.ConventionNormal, impl.ConventionNormal); err != nil {
		t.Fatalf("Remap(2) failed: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	before := m.Stats()

	restored := mustRemap(t, 16)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Stats(); !reflect.DeepEqual(got, before) {
		t.Fatalf("Stats after Restore = %+v, want %+v", got, before)
	}

	first, err := m.ToReversed(0.375)
	if err != nil {
		t.Fatalf("ToReversed(0.375) failed: %v", err)
	}
	second, err := restored.ToReversed(0.375)
	if err != nil {
		t.Fatalf("ToReversed on the restored remapper failed: %v", err)
	}
	if first != second {
		t.Fatalf("restored remapper produced %v, want the original %v", second, first)
	}

	if err := restored.Restore(data); err != nil {
		t.Fatalf("repeated Restore failed: %v", err)
	}
	if got := restored.Stats(); !reflect.DeepEqual(got, before) {
		t.Fatalf("Stats after repeated Restore = %+v, want %+v", got, before)
	}
}

func TestRestoreRejectsBitDepthMismatchAndBadData(t *testing.T) {
	source := mustRemap(t, 24)
	if _, err := source.ToReversed(0.5); err != nil {
		t.Fatalf("ToReversed(0.5) failed: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	wide := mustRemap(t, 32)
	err = wide.Restore(data)
	if !errors.Is(err, impl.ErrSnapshotBitDepth) {
		t.Fatalf("Restore of a 24-bit snapshot into a 32-bit remapper error = %v, want ErrSnapshotBitDepth", err)
	}
	if !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of a 24-bit snapshot into a 32-bit remapper error = %v, want it treated as an invalid snapshot", err)
	}
	if stats := wide.Stats(); stats.BitDepth != 32 || stats.Processed != 0 || stats.Remaps != 0 {
		t.Fatalf("Stats after a rejected Restore = %+v, want the untouched 32-bit remapper", stats)
	}

	broken := mustRemap(t, 24)
	if err := broken.Restore([]byte("{not-json")); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("Restore of malformed bytes error = %v, want ErrInvalidSnapshot", err)
	}
	if stats := broken.Stats(); stats.Processed != 0 || stats.Remaps != 0 {
		t.Fatalf("Stats after malformed Restore = %+v, want the untouched remapper", stats)
	}
}

func TestConcurrentRemapCountsAreWhole(t *testing.T) {
	m := mustRemap(t, 24)
	const workers = 8
	const loops = 200
	start := make(chan struct{})
	failures := make(chan string, workers*loops)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := 0; j < loops; j++ {
				value, err := m.ToReversed(0.5)
				if err != nil {
					failures <- "remap error"
					continue
				}
				if value < 0 || value > 1 {
					failures <- "result outside zero to one"
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(failures)
	for message := range failures {
		t.Fatalf("concurrent remap failed: %s", message)
	}

	stats := m.Stats()
	if stats.Remaps != workers*loops {
		t.Fatalf("Stats().Remaps = %d, want %d", stats.Remaps, workers*loops)
	}
	if stats.Processed != workers*loops {
		t.Fatalf("Stats().Processed = %d, want %d", stats.Processed, workers*loops)
	}
}
