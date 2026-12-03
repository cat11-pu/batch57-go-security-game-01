package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch57-go-game-av-16"
)

func mustLockedGroup(t *testing.T, blockFrames, inRate, outRate int) *impl.ResamplePhaseGroup {
	t.Helper()
	g := impl.NewResamplePhaseGroup(impl.Config{BlockFrames: blockFrames})
	if g == nil {
		t.Fatal("NewResamplePhaseGroup returned nil")
	}
	if err := g.Lock(inRate, outRate); err != nil {
		t.Fatalf("Lock(%d, %d) failed: %v", inRate, outRate, err)
	}
	return g
}

func mustJoin(t *testing.T, g *impl.ResamplePhaseGroup, streamID string, inRate int) impl.Lane {
	t.Helper()
	lane, err := g.Join(streamID, inRate)
	if err != nil {
		t.Fatalf("Join(%q, %d) failed: %v", streamID, inRate, err)
	}
	return lane
}

func mustAdvance(t *testing.T, g *impl.ResamplePhaseGroup, frames int) []impl.BlockPlan {
	t.Helper()
	plans, err := g.Advance(frames)
	if err != nil {
		t.Fatalf("Advance(%d) failed: %v", frames, err)
	}
	return plans
}

func samePlans(t *testing.T, label string, got, want []impl.BlockPlan) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d plans, want %d", label, len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: plan[%d] = %+v, want %+v", label, i, got[i], want[i])
		}
	}
}

func TestLockRejectsInvalidRates(t *testing.T) {
	g := impl.NewResamplePhaseGroup(impl.Config{BlockFrames: 64})
	if err := g.Lock(0, 48000); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("Lock(0, 48000) error = %v, want ErrInvalidRate", err)
	}
	if err := g.Lock(48000, -1); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("Lock(48000, -1) error = %v, want ErrInvalidRate", err)
	}
	zeroBlock := impl.NewResamplePhaseGroup(impl.Config{BlockFrames: 0})
	if err := zeroBlock.Lock(44100, 48000); !errors.Is(err, impl.ErrInvalidRate) {
		t.Fatalf("Lock with zero block size error = %v, want ErrInvalidRate", err)
	}
	if err := g.Lock(44100, 48000); err != nil {
		t.Fatalf("Lock(44100, 48000) after rejected attempts failed: %v", err)
	}
}

func TestJoinAndAdvanceRequireLockedGroup(t *testing.T) {
	g := impl.NewResamplePhaseGroup(impl.Config{BlockFrames: 64})
	if _, err := g.Join("vocal", 44100); !errors.Is(err, impl.ErrGroupNotLocked) {
		t.Fatalf("Join before Lock error = %v, want ErrGroupNotLocked", err)
	}
	if _, err := g.Advance(32); !errors.Is(err, impl.ErrGroupNotLocked) {
		t.Fatalf("Advance before Lock error = %v, want ErrGroupNotLocked", err)
	}
}

func TestLockReducesRatioAndSetsZeroOrigin(t *testing.T) {
	g := mustLockedGroup(t, 128, 44100, 48000)
	in, out := g.Ratio()
	if in != 147 || out != 160 {
		t.Fatalf("Ratio() = (%d, %d), want (147, 160)", in, out)
	}
	if got := g.Origin(); got != 0 {
		t.Fatalf("Origin() after Lock = %d, want 0", got)
	}
	other := mustLockedGroup(t, 128, 96000, 44100)
	in, out = other.Ratio()
	if in != 320 || out != 147 {
		t.Fatalf("Ratio() = (%d, %d), want (320, 147)", in, out)
	}
}

func TestJoinRejectsDuplicateLane(t *testing.T) {
	g := mustLockedGroup(t, 64, 48000, 48000)
	mustJoin(t, g, "vocal", 48000)
	mustAdvance(t, g, 16)
	if _, err := g.Join("vocal", 48000); !errors.Is(err, impl.ErrLaneExists) {
		t.Fatalf("duplicate Join error = %v, want ErrLaneExists", err)
	}
	if got := g.Emitted("vocal"); got != 16 {
		t.Fatalf("Emitted(vocal) after duplicate Join = %d, want 16", got)
	}
	if got := g.Stats().Lanes; got != 1 {
		t.Fatalf("active lanes after duplicate Join = %d, want 1", got)
	}
}

func TestJoinRejectsRatioMismatch(t *testing.T) {
	g := mustLockedGroup(t, 64, 44100, 48000)
	mustJoin(t, g, "vocal", 44100)
	if _, err := g.Join("guitar", 48000); !errors.Is(err, impl.ErrRatioMismatch) {
		t.Fatalf("Join with mismatched rate error = %v, want ErrRatioMismatch", err)
	}
	if _, err := g.LaneState("guitar"); !errors.Is(err, impl.ErrLaneNotFound) {
		t.Fatalf("LaneState(guitar) after rejected Join error = %v, want ErrLaneNotFound", err)
	}
	plans := mustAdvance(t, g, 40)
	if len(plans) != 1 || plans[0].StreamID != "vocal" {
		t.Fatalf("plans after rejected Join = %+v, want only vocal", plans)
	}
	if got := g.Origin(); got != 40 {
		t.Fatalf("Origin() = %d, want 40", got)
	}
}

func TestJoinAlignsNewLaneToCurrentOrigin(t *testing.T) {
	g := mustLockedGroup(t, 128, 48000, 48000)
	mustJoin(t, g, "vocal", 48000)
	mustAdvance(t, g, 96)
	if got := g.Origin(); got != 96 {
		t.Fatalf("Origin() before joining bass = %d, want 96", got)
	}
	lane := mustJoin(t, g, "bass", 48000)
	if lane.JoinedAt != 96 || lane.Emitted != 96 {
		t.Fatalf("joined lane = %+v, want JoinedAt 96 and Emitted 96", lane)
	}
	if lane.State != impl.LaneLocked {
		t.Fatalf("joined lane state = %q, want %q", lane.State, impl.LaneLocked)
	}
	if got := g.Emitted("bass"); got != 96 {
		t.Fatalf("Emitted(bass) after Join = %d, want 96", got)
	}
	state, err := g.LaneState("bass")
	if err != nil {
		t.Fatalf("LaneState(bass) failed: %v", err)
	}
	if state.Emitted != 96 || state.Remainder != 0 || state.InRate != 48000 {
		t.Fatalf("LaneState(bass) = %+v, want Emitted 96, Remainder 0, InRate 48000", state)
	}
}

func TestAdvanceAssignsSharedStartPerBlock(t *testing.T) {
	g := mustLockedGroup(t, 128, 48000, 48000)
	mustJoin(t, g, "vocal", 48000)
	mustJoin(t, g, "bass", 48000)
	first := mustAdvance(t, g, 64)
	if len(first) != 2 {
		t.Fatalf("first block has %d plans, want 2", len(first))
	}
	for _, plan := range first {
		if plan.Start != 0 || plan.Frames != 64 || plan.Consumed != 64 {
			t.Fatalf("first block plan = %+v, want Start 0, Frames 64, Consumed 64", plan)
		}
	}
	if got := g.Origin(); got != 64 {
		t.Fatalf("Origin() after first block = %d, want 64", got)
	}
	second := mustAdvance(t, g, 48)
	if len(second) != 2 {
		t.Fatalf("second block has %d plans, want 2", len(second))
	}
	for _, plan := range second {
		if plan.Start != 64 || plan.Frames != 48 {
			t.Fatalf("second block plan = %+v, want Start 64 and Frames 48", plan)
		}
	}
	if got := g.Origin(); got != 112 {
		t.Fatalf("Origin() after second block = %d, want 112", got)
	}
}

func TestAdvancePlansFollowStreamOrder(t *testing.T) {
	build := func() *impl.ResamplePhaseGroup {
		g := mustLockedGroup(t, 64, 48000, 48000)
		for _, id := range []string{"cello", "alto", "vocal"} {
			mustJoin(t, g, id, 48000)
		}
		return g
	}
	g := build()
	plans := mustAdvance(t, g, 32)
	wantOrder := []string{"alto", "cello", "vocal"}
	if len(plans) != len(wantOrder) {
		t.Fatalf("block has %d plans, want %d", len(plans), len(wantOrder))
	}
	for i, id := range wantOrder {
		if plans[i].StreamID != id {
			t.Fatalf("plan[%d] stream = %q, want %q", i, plans[i].StreamID, id)
		}
		if plans[i].Start != 0 || plans[i].Frames != 32 {
			t.Fatalf("plan[%d] = %+v, want Start 0 and Frames 32", i, plans[i])
		}
	}
	twin := build()
	again := mustAdvance(t, twin, 32)
	samePlans(t, "repeated run", again, plans)
}

func TestAdvanceConsumesAtGroupRatio(t *testing.T) {
	g := mustLockedGroup(t, 128, 48000, 32000)
	mustJoin(t, g, "vocal", 48000)
	plans := mustAdvance(t, g, 100)
	if len(plans) != 1 {
		t.Fatalf("block has %d plans, want 1", len(plans))
	}
	if plans[0].Consumed != 150 || plans[0].Remainder != 0 {
		t.Fatalf("plan = %+v, want Consumed 150 and Remainder 0", plans[0])
	}
	if got := g.Origin(); got != 100 {
		t.Fatalf("Origin() = %d, want 100", got)
	}
	if got := g.Emitted("vocal"); got != 100 {
		t.Fatalf("Emitted(vocal) = %d, want 100", got)
	}
	more := mustAdvance(t, g, 50)
	if more[0].Consumed != 75 || more[0].Remainder != 0 {
		t.Fatalf("second plan = %+v, want Consumed 75 and Remainder 0", more[0])
	}
}

func TestAdvanceCarriesRemainderAcrossBlocks(t *testing.T) {
	g := mustLockedGroup(t, 128, 48000, 44100)
	mustJoin(t, g, "vocal", 48000)
	first := mustAdvance(t, g, 100)
	if len(first) != 1 {
		t.Fatalf("first block has %d plans, want 1", len(first))
	}
	if first[0].Consumed != 108 || first[0].Remainder != 124 {
		t.Fatalf("first plan = %+v, want Consumed 108 and Remainder 124", first[0])
	}
	second := mustAdvance(t, g, 100)
	if len(second) != 1 {
		t.Fatalf("second block has %d plans, want 1", len(second))
	}
	if second[0].Consumed != 109 || second[0].Remainder != 101 {
		t.Fatalf("second plan = %+v, want Consumed 109 and Remainder 101", second[0])
	}
	state, err := g.LaneState("vocal")
	if err != nil {
		t.Fatalf("LaneState(vocal) failed: %v", err)
	}
	if state.Remainder != 101 {
		t.Fatalf("lane remainder = %d, want 101", state.Remainder)
	}
	if got := g.Origin(); got != 200 {
		t.Fatalf("Origin() = %d, want 200", got)
	}
	if got := g.Emitted("vocal"); got != 200 {
		t.Fatalf("Emitted(vocal) = %d, want 200", got)
	}
}

func TestLeaveRetainsEmittedAndRejectsSecondLeave(t *testing.T) {
	g := mustLockedGroup(t, 64, 48000, 48000)
	mustJoin(t, g, "vocal", 48000)
	mustJoin(t, g, "bass", 48000)
	mustAdvance(t, g, 40)
	mustAdvance(t, g, 24)
	if got := g.Emitted("vocal"); got != 64 {
		t.Fatalf("Emitted(vocal) before Leave = %d, want 64", got)
	}
	if err := g.Leave("vocal"); err != nil {
		t.Fatalf("Leave(vocal) failed: %v", err)
	}
	if got := g.Emitted("vocal"); got != 64 {
		t.Fatalf("Emitted(vocal) after Leave = %d, want 64", got)
	}
	if err := g.Leave("vocal"); !errors.Is(err, impl.ErrLaneNotFound) {
		t.Fatalf("second Leave(vocal) error = %v, want ErrLaneNotFound", err)
	}
	if err := g.Leave("ghost"); !errors.Is(err, impl.ErrLaneNotFound) {
		t.Fatalf("Leave(ghost) error = %v, want ErrLaneNotFound", err)
	}
	stats := g.Stats()
	if stats.Lanes != 1 || stats.Exited != 1 {
		t.Fatalf("stats after Leave = %+v, want 1 active and 1 exited lane", stats)
	}
	plans := mustAdvance(t, g, 16)
	if len(plans) != 1 || plans[0].StreamID != "bass" || plans[0].Frames != 16 {
		t.Fatalf("plans after Leave = %+v, want only bass with 16 frames", plans)
	}
}

func TestCloseBlocksJoinAndAdvance(t *testing.T) {
	g := mustLockedGroup(t, 64, 48000, 48000)
	mustJoin(t, g, "vocal", 48000)
	mustAdvance(t, g, 32)
	if err := g.Close(); err != nil {
		t.Fatalf("Close() failed: %v", err)
	}
	if err := g.Close(); err != nil {
		t.Fatalf("second Close() = %v, want nil", err)
	}
	if _, err := g.Join("bass", 48000); !errors.Is(err, impl.ErrGroupClosed) {
		t.Fatalf("Join after Close error = %v, want ErrGroupClosed", err)
	}
	if _, err := g.Advance(16); !errors.Is(err, impl.ErrGroupClosed) {
		t.Fatalf("Advance after Close error = %v, want ErrGroupClosed", err)
	}
	if got := g.Emitted("vocal"); got != 32 {
		t.Fatalf("Emitted(vocal) after Close = %d, want 32", got)
	}
	stats := g.Stats()
	if stats.Phase != impl.GroupClosed {
		t.Fatalf("stats phase after Close = %q, want %q", stats.Phase, impl.GroupClosed)
	}
	if stats.Lanes != 1 || stats.Origin != 32 || stats.Advances != 1 {
		t.Fatalf("stats after Close = %+v, want 1 lane, origin 32 and 1 advance", stats)
	}
}

func TestSnapshotRestoreResumesTimeline(t *testing.T) {
	build := func() *impl.ResamplePhaseGroup {
		g := mustLockedGroup(t, 128, 48000, 44100)
		mustJoin(t, g, "vocal", 48000)
		mustJoin(t, g, "bass", 48000)
		mustAdvance(t, g, 100)
		mustAdvance(t, g, 100)
		return g
	}
	source := build()
	snap, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snap) == 0 {
		t.Fatal("Snapshot() returned empty content")
	}
	wantFirst := mustAdvance(t, source, 100)
	wantSecond := mustAdvance(t, source, 100)

	restored := build()
	if _, err := restored.Advance(37); err != nil {
		t.Fatalf("Advance before Restore failed: %v", err)
	}
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore() failed: %v", err)
	}
	in, out := restored.Ratio()
	if in != 160 || out != 147 {
		t.Fatalf("restored Ratio() = (%d, %d), want (160, 147)", in, out)
	}
	if got := restored.Origin(); got != 200 {
		t.Fatalf("restored Origin() = %d, want 200", got)
	}
	if got := restored.Emitted("vocal"); got != 200 {
		t.Fatalf("restored Emitted(vocal) = %d, want 200", got)
	}
	gotFirst := mustAdvance(t, restored, 100)
	gotSecond := mustAdvance(t, restored, 100)
	samePlans(t, "first block after restore", gotFirst, wantFirst)
	samePlans(t, "second block after restore", gotSecond, wantSecond)
	if restored.Origin() != source.Origin() {
		t.Fatalf("restored origin = %d, want %d", restored.Origin(), source.Origin())
	}
	if restored.Emitted("bass") != source.Emitted("bass") {
		t.Fatalf("restored Emitted(bass) = %d, want %d", restored.Emitted("bass"), source.Emitted("bass"))
	}
}

func TestRestoreRejectsInvalidSnapshotWithoutStateChange(t *testing.T) {
	g := mustLockedGroup(t, 64, 48000, 48000)
	mustJoin(t, g, "vocal", 48000)
	mustAdvance(t, g, 48)
	for _, bad := range [][]byte{nil, []byte(""), []byte("{not a snapshot"), []byte("{}")} {
		if err := g.Restore(bad); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrInvalidSnapshot", bad, err)
		}
	}
	if got := g.Origin(); got != 48 {
		t.Fatalf("Origin() after rejected snapshots = %d, want 48", got)
	}
	if got := g.Emitted("vocal"); got != 48 {
		t.Fatalf("Emitted(vocal) after rejected snapshots = %d, want 48", got)
	}
	in, out := g.Ratio()
	if in != 1 || out != 1 {
		t.Fatalf("Ratio() after rejected snapshots = (%d, %d), want (1, 1)", in, out)
	}
	plans := mustAdvance(t, g, 16)
	if len(plans) != 1 || plans[0].Start != 48 || plans[0].Frames != 16 {
		t.Fatalf("plans after rejected snapshots = %+v, want Start 48 and Frames 16", plans)
	}
}

func TestConcurrentJoinAndAdvanceStaysConsistent(t *testing.T) {
	g := mustLockedGroup(t, 64, 48000, 48000)
	const (
		lanes  = 12
		blocks = 4
		frames = 32
	)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < lanes; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if _, err := g.Join(fmt.Sprintf("lane-%02d", i), 48000); err != nil {
				t.Errorf("Join lane-%02d failed: %v", i, err)
			}
		}(i)
	}
	for b := 0; b < blocks; b++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := g.Advance(frames); err != nil {
				t.Errorf("concurrent Advance failed: %v", err)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := 0; i < lanes; i++ {
			id := fmt.Sprintf("lane-%02d", i)
			if got := g.Emitted(id); got < 0 || got > blocks*frames {
				t.Errorf("Emitted(%s) = %d, want within [0, %d]", id, got, blocks*frames)
			}
			_ = g.Origin()
			_ = g.Stats()
		}
	}()
	close(start)
	wg.Wait()

	want := blocks * frames
	if got := g.Origin(); got != want {
		t.Fatalf("Origin() after concurrent run = %d, want %d", got, want)
	}
	for i := 0; i < lanes; i++ {
		id := fmt.Sprintf("lane-%02d", i)
		if got := g.Emitted(id); got != want {
			t.Fatalf("Emitted(%s) after concurrent run = %d, want %d", id, got, want)
		}
	}
	stats := g.Stats()
	if stats.Lanes != lanes || stats.Origin != want || stats.Emitted != lanes*want {
		t.Fatalf("stats after concurrent run = %+v, want %d lanes, origin %d and emitted %d", stats, lanes, want, lanes*want)
	}
}
