package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-render-06"
)

func mustDeclare(t *testing.T, p *impl.DepthConventionPlan, passID string, convention impl.Convention, clearValue float64) {
	t.Helper()
	if err := p.DeclarePass(passID, convention, clearValue); err != nil {
		t.Fatalf("DeclarePass(%q, %q, %v) failed: %v", passID, convention, clearValue, err)
	}
}

func near(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9
}

type snapshotDoc struct {
	Passes []struct {
		PassID     string  `json:"pass"`
		Convention string  `json:"convention"`
		Clear      float64 `json:"clear"`
		Source     string  `json:"source"`
	} `json:"passes"`
}

func TestDeclarePassDerivesClearAndCompare(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	mustDeclare(t, p, "gbuffer", impl.ConventionZeroToOne, 1)
	mustDeclare(t, p, "main", impl.ConventionNegativeOneToOne, 1)
	mustDeclare(t, p, "post", impl.ConventionReversed, 0)

	cases := []struct {
		pass  string
		clear float64
		mode  impl.CompareMode
	}{
		{"gbuffer", 1, impl.CompareLessEqual},
		{"main", 1, impl.CompareLessEqual},
		{"post", 0, impl.CompareGreaterEqual},
	}
	for _, c := range cases {
		clear, err := p.ClearValue(c.pass)
		if err != nil {
			t.Fatalf("ClearValue(%q) failed: %v", c.pass, err)
		}
		if clear != c.clear {
			t.Fatalf("ClearValue(%q) = %v, want %v", c.pass, clear, c.clear)
		}
		mode, err := p.CompareFunc(c.pass)
		if err != nil {
			t.Fatalf("CompareFunc(%q) failed: %v", c.pass, err)
		}
		if mode != c.mode {
			t.Fatalf("CompareFunc(%q) = %q, want %q", c.pass, mode, c.mode)
		}
	}
	if got := p.Stats().Passes; got != 3 {
		t.Fatalf("Stats().Passes = %d, want 3", got)
	}
}

func TestDeclareRejectsUnknownPassAndConvention(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	if err := p.DeclarePass("", impl.ConventionZeroToOne, 1); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("DeclarePass with a blank pass error = %v, want ErrUnknownPass", err)
	}
	if err := p.DeclarePass("main", impl.Convention("half"), 1); !errors.Is(err, impl.ErrInvalidConvention) {
		t.Fatalf("DeclarePass with an unknown convention error = %v, want ErrInvalidConvention", err)
	}
	if got := p.Stats().Passes; got != 0 {
		t.Fatalf("Stats().Passes = %d after rejected declarations, want 0", got)
	}
}

func TestRepeatedIdenticalDeclarationIsIdempotent(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	mustDeclare(t, p, "post", impl.ConventionReversed, 0)
	mustDeclare(t, p, "post", impl.ConventionReversed, 0)
	if got := len(p.Conflicts()); got != 0 {
		t.Fatalf("Conflicts = %d after an identical repeated declaration, want 0", got)
	}
	if got := p.Stats().Passes; got != 1 {
		t.Fatalf("Stats().Passes = %d, want 1", got)
	}
	clear, err := p.ClearValue("post")
	if err != nil {
		t.Fatalf("ClearValue(post) failed: %v", err)
	}
	if clear != 0 {
		t.Fatalf("ClearValue(post) = %v, want 0", clear)
	}
}

func TestConflictingDeclarationKeepsOriginalAndListsConflicts(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	mustDeclare(t, p, "zeta", impl.ConventionZeroToOne, 1)
	if err := p.DeclarePass("zeta", impl.ConventionReversed, 0); !errors.Is(err, impl.ErrConventionConflict) {
		t.Fatalf("second declaration of zeta error = %v, want ErrConventionConflict", err)
	}
	clear, err := p.ClearValue("zeta")
	if err != nil {
		t.Fatalf("ClearValue(zeta) failed: %v", err)
	}
	if clear != 1 {
		t.Fatalf("ClearValue(zeta) = %v after the conflict, want the original 1", clear)
	}
	mode, err := p.CompareFunc("zeta")
	if err != nil {
		t.Fatalf("CompareFunc(zeta) failed: %v", err)
	}
	if mode != impl.CompareLessEqual {
		t.Fatalf("CompareFunc(zeta) = %q after the conflict, want the original less-equal", mode)
	}

	mustDeclare(t, p, "alpha", impl.ConventionNegativeOneToOne, 1)
	if err := p.DeclarePass("alpha", impl.ConventionReversed, 0); !errors.Is(err, impl.ErrConventionConflict) {
		t.Fatalf("second declaration of alpha error = %v, want ErrConventionConflict", err)
	}

	got := p.Conflicts()
	if len(got) != 2 {
		t.Fatalf("len(Conflicts) = %d, want 2", len(got))
	}
	if got[0].PassID != "alpha" || got[1].PassID != "zeta" {
		t.Fatalf("Conflicts order = [%q %q], want [alpha zeta]", got[0].PassID, got[1].PassID)
	}
	if got[0].Existing != impl.ConventionNegativeOneToOne || got[0].Incoming != impl.ConventionReversed {
		t.Fatalf("alpha conflict = %+v, want existing negative-one-to-one and incoming reversed", got[0])
	}
	if p.Stats().Conflicts != 2 {
		t.Fatalf("Stats().Conflicts = %d, want 2", p.Stats().Conflicts)
	}

	if err := p.SetConvention("zeta", impl.ConventionReversed); err != nil {
		t.Fatalf("SetConvention(zeta, reversed) failed: %v", err)
	}
	remaining := p.Conflicts()
	if len(remaining) != 1 || remaining[0].PassID != "alpha" {
		t.Fatalf("Conflicts after resolving zeta = %+v, want only alpha", remaining)
	}
	clear, err = p.ClearValue("zeta")
	if err != nil {
		t.Fatalf("ClearValue(zeta) after SetConvention failed: %v", err)
	}
	if clear != 0 {
		t.Fatalf("ClearValue(zeta) after SetConvention = %v, want 0", clear)
	}
	mode, err = p.CompareFunc("zeta")
	if err != nil {
		t.Fatalf("CompareFunc(zeta) after SetConvention failed: %v", err)
	}
	if mode != impl.CompareGreaterEqual {
		t.Fatalf("CompareFunc(zeta) after SetConvention = %q, want greater-equal", mode)
	}
	if err := p.Validate("zeta"); err != nil {
		t.Fatalf("Validate(zeta) after SetConvention failed: %v", err)
	}
}

func TestUnknownPassQueriesReturnErrUnknownPass(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	if _, err := p.ClearValue("missing"); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("ClearValue(missing) error = %v, want ErrUnknownPass", err)
	}
	if _, err := p.CompareFunc("missing"); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("CompareFunc(missing) error = %v, want ErrUnknownPass", err)
	}
	if err := p.Validate("missing"); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("Validate(missing) error = %v, want ErrUnknownPass", err)
	}
	if err := p.SetConvention("missing", impl.ConventionZeroToOne); !errors.Is(err, impl.ErrUnknownPass) {
		t.Fatalf("SetConvention(missing) error = %v, want ErrUnknownPass", err)
	}
}

func TestSetConventionRecomputesAndRecordsSource(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	mustDeclare(t, p, "main", impl.ConventionZeroToOne, 1)
	if err := p.SetConvention("main", impl.Convention("half")); !errors.Is(err, impl.ErrInvalidConvention) {
		t.Fatalf("SetConvention with an unknown convention error = %v, want ErrInvalidConvention", err)
	}
	clear, err := p.ClearValue("main")
	if err != nil {
		t.Fatalf("ClearValue(main) failed: %v", err)
	}
	if clear != 1 {
		t.Fatalf("ClearValue(main) = %v after a rejected SetConvention, want 1", clear)
	}

	if err := p.SetConvention("main", impl.ConventionReversed); err != nil {
		t.Fatalf("SetConvention(main, reversed) failed: %v", err)
	}
	clear, err = p.ClearValue("main")
	if err != nil {
		t.Fatalf("ClearValue(main) failed: %v", err)
	}
	if clear != 0 {
		t.Fatalf("ClearValue(main) = %v, want 0", clear)
	}
	mode, err := p.CompareFunc("main")
	if err != nil {
		t.Fatalf("CompareFunc(main) failed: %v", err)
	}
	if mode != impl.CompareGreaterEqual {
		t.Fatalf("CompareFunc(main) = %q, want greater-equal", mode)
	}

	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("snapshot is not valid JSON: %v", err)
	}
	found := false
	for _, pass := range doc.Passes {
		if pass.PassID == "main" {
			found = true
			if pass.Source != "set" {
				t.Fatalf("snapshot source of main = %q, want set", pass.Source)
			}
			if pass.Clear != 0 {
				t.Fatalf("snapshot clear of main = %v, want 0", pass.Clear)
			}
		}
	}
	if !found {
		t.Fatal("snapshot does not contain the main pass")
	}

	if err := p.SetConvention("main", impl.ConventionNegativeOneToOne); err != nil {
		t.Fatalf("SetConvention(main, negative-one-to-one) failed: %v", err)
	}
	clear, err = p.ClearValue("main")
	if err != nil {
		t.Fatalf("ClearValue(main) failed: %v", err)
	}
	if clear != 1 {
		t.Fatalf("ClearValue(main) = %v, want 1", clear)
	}
	mode, err = p.CompareFunc("main")
	if err != nil {
		t.Fatalf("CompareFunc(main) failed: %v", err)
	}
	if mode != impl.CompareLessEqual {
		t.Fatalf("CompareFunc(main) = %q, want less-equal", mode)
	}
}

func TestRemapDepthZeroOneToNegativeOne(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	cases := []struct {
		in   float64
		want float64
	}{
		{0, -1},
		{0.25, -0.5},
		{0.5, 0},
		{0.75, 0.5},
		{1, 1},
	}
	for _, c := range cases {
		got, err := p.RemapDepth(impl.ConventionZeroToOne, impl.ConventionNegativeOneToOne, c.in)
		if err != nil {
			t.Fatalf("RemapDepth(zero-to-one, negative-one-to-one, %v) failed: %v", c.in, err)
		}
		if !near(got, c.want) {
			t.Fatalf("RemapDepth(zero-to-one, negative-one-to-one, %v) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := p.Stats().Remaps; got != len(cases) {
		t.Fatalf("Stats().Remaps = %d, want %d", got, len(cases))
	}
}

func TestRemapDepthNegativeOneToZeroOne(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	cases := []struct {
		in   float64
		want float64
	}{
		{-1, 0},
		{-0.5, 0.25},
		{0, 0.5},
		{0.5, 0.75},
		{1, 1},
	}
	for _, c := range cases {
		got, err := p.RemapDepth(impl.ConventionNegativeOneToOne, impl.ConventionZeroToOne, c.in)
		if err != nil {
			t.Fatalf("RemapDepth(negative-one-to-one, zero-to-one, %v) failed: %v", c.in, err)
		}
		if !near(got, c.want) {
			t.Fatalf("RemapDepth(negative-one-to-one, zero-to-one, %v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestRemapDepthIntoReversedConvention(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	zeroToOne := []struct {
		in   float64
		want float64
	}{
		{0, 1},
		{0.25, 0.75},
		{0.5, 0.5},
		{1, 0},
	}
	for _, c := range zeroToOne {
		got, err := p.RemapDepth(impl.ConventionZeroToOne, impl.ConventionReversed, c.in)
		if err != nil {
			t.Fatalf("RemapDepth(zero-to-one, reversed, %v) failed: %v", c.in, err)
		}
		if !near(got, c.want) {
			t.Fatalf("RemapDepth(zero-to-one, reversed, %v) = %v, want %v", c.in, got, c.want)
		}
	}

	negative := []struct {
		in   float64
		want float64
	}{
		{-1, 1},
		{-0.5, 0.75},
		{0, 0.5},
		{0.5, 0.25},
		{1, 0},
	}
	for _, c := range negative {
		got, err := p.RemapDepth(impl.ConventionNegativeOneToOne, impl.ConventionReversed, c.in)
		if err != nil {
			t.Fatalf("RemapDepth(negative-one-to-one, reversed, %v) failed: %v", c.in, err)
		}
		if !near(got, c.want) {
			t.Fatalf("RemapDepth(negative-one-to-one, reversed, %v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestRemapDepthSameConventionAndEndpoints(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	for _, value := range []float64{0, 0.42, 1} {
		got, err := p.RemapDepth(impl.ConventionZeroToOne, impl.ConventionZeroToOne, value)
		if err != nil {
			t.Fatalf("identity remap of %v failed: %v", value, err)
		}
		if !near(got, value) {
			t.Fatalf("identity remap of %v = %v", value, got)
		}
	}
	got, err := p.RemapDepth(impl.ConventionNegativeOneToOne, impl.ConventionNegativeOneToOne, -0.42)
	if err != nil {
		t.Fatalf("identity remap of -0.42 failed: %v", err)
	}
	if !near(got, -0.42) {
		t.Fatalf("identity remap of -0.42 = %v", got)
	}

	got, err = p.RemapDepth(impl.ConventionZeroToOne, impl.ConventionNegativeOneToOne, 0)
	if err != nil {
		t.Fatalf("endpoint remap of 0 failed: %v", err)
	}
	if !near(got, -1) {
		t.Fatalf("endpoint remap of 0 = %v, want -1", got)
	}
	got, err = p.RemapDepth(impl.ConventionZeroToOne, impl.ConventionNegativeOneToOne, 1)
	if err != nil {
		t.Fatalf("endpoint remap of 1 failed: %v", err)
	}
	if !near(got, 1) {
		t.Fatalf("endpoint remap of 1 = %v, want 1", got)
	}
	got, err = p.RemapDepth(impl.ConventionNegativeOneToOne, impl.ConventionZeroToOne, -1)
	if err != nil {
		t.Fatalf("endpoint remap of -1 failed: %v", err)
	}
	if !near(got, 0) {
		t.Fatalf("endpoint remap of -1 = %v, want 0", got)
	}
}

func TestRemapDepthRejectsOutOfRangeAndInvalidConvention(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	cases := []struct {
		from  impl.Convention
		to    impl.Convention
		value float64
	}{
		{impl.ConventionZeroToOne, impl.ConventionNegativeOneToOne, -0.01},
		{impl.ConventionZeroToOne, impl.ConventionNegativeOneToOne, 1.01},
		{impl.ConventionNegativeOneToOne, impl.ConventionZeroToOne, -1.5},
		{impl.ConventionNegativeOneToOne, impl.ConventionZeroToOne, 1.5},
		{impl.ConventionZeroToOne, impl.ConventionNegativeOneToOne, math.NaN()},
		{impl.ConventionZeroToOne, impl.ConventionNegativeOneToOne, math.Inf(1)},
	}
	for _, c := range cases {
		if _, err := p.RemapDepth(c.from, c.to, c.value); !errors.Is(err, impl.ErrRemapRange) {
			t.Fatalf("RemapDepth(%q, %q, %v) error = %v, want ErrRemapRange", c.from, c.to, c.value, err)
		}
	}
	if _, err := p.RemapDepth(impl.Convention("half"), impl.ConventionZeroToOne, 0.5); !errors.Is(err, impl.ErrInvalidConvention) {
		t.Fatalf("RemapDepth with an unknown source convention error = %v, want ErrInvalidConvention", err)
	}
	if _, err := p.RemapDepth(impl.ConventionZeroToOne, impl.Convention("half"), 0.5); !errors.Is(err, impl.ErrInvalidConvention) {
		t.Fatalf("RemapDepth with an unknown target convention error = %v, want ErrInvalidConvention", err)
	}
	if got := p.Stats().Remaps; got != 0 {
		t.Fatalf("Stats().Remaps = %d after rejected remaps, want 0", got)
	}
}

func TestRemapBufferMapsElementsAndKeepsInput(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	in := []float64{0, 0.25, 0.5, 0.75, 1}
	original := append([]float64(nil), in...)

	out, err := p.RemapBuffer(impl.ConventionZeroToOne, impl.ConventionNegativeOneToOne, in)
	if err != nil {
		t.Fatalf("RemapBuffer(zero-to-one, negative-one-to-one) failed: %v", err)
	}
	want := []float64{-1, -0.5, 0, 0.5, 1}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("buffer remap = %v, want %v", out, want)
	}
	if !reflect.DeepEqual(in, original) {
		t.Fatalf("input buffer changed to %v, want %v", in, original)
	}

	out[0] = 42
	if in[0] != 0 {
		t.Fatalf("output shares its backing array with the input: in[0] = %v", in[0])
	}

	reversed, err := p.RemapBuffer(impl.ConventionZeroToOne, impl.ConventionReversed, in)
	if err != nil {
		t.Fatalf("RemapBuffer(zero-to-one, reversed) failed: %v", err)
	}
	wantReversed := []float64{1, 0.75, 0.5, 0.25, 0}
	if !reflect.DeepEqual(reversed, wantReversed) {
		t.Fatalf("buffer remap into reversed = %v, want %v", reversed, wantReversed)
	}
	if got := p.Stats().Elements; got != 10 {
		t.Fatalf("Stats().Elements = %d, want 10", got)
	}
}

func TestRemapBufferRejectsBatchAtomicallyAndAcceptsEmpty(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	in := []float64{0.1, 1.2, 0.3}
	original := append([]float64(nil), in...)
	out, err := p.RemapBuffer(impl.ConventionZeroToOne, impl.ConventionReversed, in)
	if !errors.Is(err, impl.ErrRemapRange) {
		t.Fatalf("buffer remap with an out-of-range element error = %v, want ErrRemapRange", err)
	}
	if out != nil {
		t.Fatalf("buffer remap with an out-of-range element = %v, want nil", out)
	}
	if !reflect.DeepEqual(in, original) {
		t.Fatalf("input buffer changed after a rejected batch: %v", in)
	}

	if _, err := p.RemapBuffer(impl.ConventionZeroToOne, impl.ConventionReversed, []float64{-0.1}); !errors.Is(err, impl.ErrRemapRange) {
		t.Fatalf("buffer remap with a negative element error = %v, want ErrRemapRange", err)
	}
	if _, err := p.RemapBuffer(impl.ConventionZeroToOne, impl.ConventionReversed, []float64{math.NaN()}); !errors.Is(err, impl.ErrRemapRange) {
		t.Fatalf("buffer remap with a NaN element error = %v, want ErrRemapRange", err)
	}
	if _, err := p.RemapBuffer(impl.Convention("half"), impl.ConventionReversed, []float64{0.5}); !errors.Is(err, impl.ErrInvalidConvention) {
		t.Fatalf("buffer remap with an unknown source convention error = %v, want ErrInvalidConvention", err)
	}

	empty, err := p.RemapBuffer(impl.ConventionZeroToOne, impl.ConventionReversed, nil)
	if err != nil {
		t.Fatalf("buffer remap of a nil slice failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("buffer remap of a nil slice returned %v, want an empty result", empty)
	}
	empty, err = p.RemapBuffer(impl.ConventionZeroToOne, impl.ConventionReversed, []float64{})
	if err != nil {
		t.Fatalf("buffer remap of an empty slice failed: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("buffer remap of an empty slice returned %v, want an empty result", empty)
	}
}

func TestSnapshotRestorePreservesPassesAndRejectsBadData(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	mustDeclare(t, p, "gbuffer", impl.ConventionNegativeOneToOne, 1)
	mustDeclare(t, p, "main", impl.ConventionZeroToOne, 1)
	if err := p.SetConvention("main", impl.ConventionReversed); err != nil {
		t.Fatalf("SetConvention(main, reversed) failed: %v", err)
	}
	snapshot, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatal("Snapshot returned no bytes")
	}

	if err := p.SetConvention("main", impl.ConventionZeroToOne); err != nil {
		t.Fatalf("SetConvention(main, zero-to-one) failed: %v", err)
	}
	if err := p.Restore(snapshot); err != nil {
		t.Fatalf("Restore of a valid snapshot failed: %v", err)
	}
	cases := []struct {
		pass  string
		clear float64
		mode  impl.CompareMode
	}{
		{"gbuffer", 1, impl.CompareLessEqual},
		{"main", 0, impl.CompareGreaterEqual},
	}
	for _, c := range cases {
		clear, err := p.ClearValue(c.pass)
		if err != nil {
			t.Fatalf("ClearValue(%q) after Restore failed: %v", c.pass, err)
		}
		if clear != c.clear {
			t.Fatalf("ClearValue(%q) after Restore = %v, want %v", c.pass, clear, c.clear)
		}
		mode, err := p.CompareFunc(c.pass)
		if err != nil {
			t.Fatalf("CompareFunc(%q) after Restore failed: %v", c.pass, err)
		}
		if mode != c.mode {
			t.Fatalf("CompareFunc(%q) after Restore = %q, want %q", c.pass, mode, c.mode)
		}
		if err := p.Validate(c.pass); err != nil {
			t.Fatalf("Validate(%q) after Restore failed: %v", c.pass, err)
		}
	}
	var doc snapshotDoc
	if err := json.Unmarshal(snapshot, &doc); err != nil {
		t.Fatalf("snapshot is not valid JSON: %v", err)
	}
	for _, pass := range doc.Passes {
		if pass.PassID == "main" && pass.Source != "set" {
			t.Fatalf("snapshot source of main = %q, want set", pass.Source)
		}
	}

	before, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot before rejected restores failed: %v", err)
	}
	bad := [][]byte{
		nil,
		[]byte("not json"),
		[]byte(`{"version":99,"passes":[]}`),
		[]byte(`{"version":1,"passes":[{"pass":"x","convention":"reversed","clear":0.5,"source":"declared"}]}`),
		[]byte(`{"version":1,"passes":[{"pass":"","convention":"zero-to-one","clear":1,"source":"declared"}]}`),
		[]byte(`{"version":1,"passes":[{"pass":"x","convention":"zero-to-one","clear":1,"source":"declared"},{"pass":"x","convention":"reversed","clear":0,"source":"declared"}]}`),
	}
	for _, data := range bad {
		if err := p.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", data, err)
		}
		after, err := p.Snapshot()
		if err != nil {
			t.Fatalf("Snapshot after a rejected restore failed: %v", err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("state changed after a rejected restore: before %s, after %s", before, after)
		}
	}

	if err := p.Restore([]byte(`{"version":1,"passes":[]}`)); err != nil {
		t.Fatalf("Restore of an empty snapshot failed: %v", err)
	}
	if got := p.Stats().Passes; got != 0 {
		t.Fatalf("Stats().Passes after restoring an empty snapshot = %d, want 0", got)
	}
}

func TestConcurrentDeclareAndRead(t *testing.T) {
	p := impl.NewDepthConventionPlan()
	const n = 48
	conventions := []impl.Convention{
		impl.ConventionZeroToOne,
		impl.ConventionNegativeOneToOne,
		impl.ConventionReversed,
	}
	start := make(chan struct{})
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			passID := fmt.Sprintf("pass-%02d", i)
			convention := conventions[i%len(conventions)]
			clear := 1.0
			if convention == impl.ConventionReversed {
				clear = 0
			}
			if err := p.DeclarePass(passID, convention, clear); err != nil {
				errs <- err
				return
			}
			got, err := p.ClearValue(passID)
			if err != nil {
				errs <- err
				return
			}
			if got != clear {
				errs <- fmt.Errorf("pass %s clear value = %v, want %v", passID, got, clear)
				return
			}
			if _, err := p.CompareFunc(passID); err != nil {
				errs <- err
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent declare failed: %v", err)
	}
	if got := p.Stats().Passes; got != n {
		t.Fatalf("Stats().Passes = %d, want %d", got, n)
	}
	for i := 0; i < n; i++ {
		passID := fmt.Sprintf("pass-%02d", i)
		if err := p.Validate(passID); err != nil {
			t.Fatalf("Validate(%q) failed: %v", passID, err)
		}
	}
}
