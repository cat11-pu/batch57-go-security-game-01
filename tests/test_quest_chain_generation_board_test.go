package task

import (
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	impl "gsb/batch58-go-hell-lease-16"
)

func testConfig() impl.Config {
	return impl.Config{MaxChains: 8, MaxRuns: 4096, MaxQuests: 256, MaxReward: 1 << 20}
}

func newTestBoard(t *testing.T, cfg impl.Config) *impl.QuestBoard {
	t.Helper()
	b, err := impl.NewBoard(cfg)
	if err != nil {
		t.Fatalf("NewBoard failed: %v", err)
	}
	if b == nil {
		t.Fatal("NewBoard returned nil")
	}
	return b
}

func mustOpenChain(t *testing.T, b *impl.QuestBoard, name string, budget int64, quests []impl.QuestSpec) {
	t.Helper()
	if err := b.OpenChain(name, budget, quests); err != nil {
		t.Fatalf("OpenChain(%q, %d) failed: %v", name, budget, err)
	}
}

func mustStartRun(t *testing.T, b *impl.QuestBoard, chain string) uint64 {
	t.Helper()
	id, err := b.StartRun(chain)
	if err != nil {
		t.Fatalf("StartRun(%q) failed: %v", chain, err)
	}
	if id == 0 {
		t.Fatal("StartRun returned run id 0")
	}
	return id
}

func mustComplete(t *testing.T, b *impl.QuestBoard, runID uint64, quest string) int64 {
	t.Helper()
	paid, err := b.CompleteQuest(runID, quest)
	if err != nil {
		t.Fatalf("CompleteQuest(%d, %q) failed: %v", runID, quest, err)
	}
	return paid
}

func mustSnapshot(t *testing.T, b *impl.QuestBoard) []byte {
	t.Helper()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	return data
}

func TestNewBoardRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxChains: -1, MaxRuns: 1, MaxQuests: 1, MaxReward: 1},
		{MaxChains: 1, MaxRuns: 0, MaxQuests: 1, MaxReward: 1},
		{MaxChains: 1, MaxRuns: 1, MaxQuests: 0, MaxReward: 1},
		{MaxChains: 1, MaxRuns: 1, MaxQuests: 1, MaxReward: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewBoard(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestOpenChainRejectsInvalidInput(t *testing.T) {
	cfg := testConfig()
	cfg.MaxReward = 5
	b := newTestBoard(t, cfg)
	valid := []impl.QuestSpec{{Name: "a", Reward: 1}}
	cases := []struct {
		label  string
		chain  string
		budget int64
		quests []impl.QuestSpec
		config bool
	}{
		{"blank chain", "", 10, valid, true},
		{"zero budget", "x", 0, valid, true},
		{"negative budget", "x", -1, valid, true},
		{"nil quests", "x", 10, nil, false},
		{"empty quests", "x", 10, []impl.QuestSpec{}, false},
		{"blank quest", "x", 10, []impl.QuestSpec{{Name: "", Reward: 1}}, false},
		{"zero reward", "x", 10, []impl.QuestSpec{{Name: "a", Reward: 0}}, false},
		{"negative reward", "x", 10, []impl.QuestSpec{{Name: "a", Reward: -2}}, false},
		{"reward over max", "x", 10, []impl.QuestSpec{{Name: "a", Reward: 6}}, false},
	}
	for _, tc := range cases {
		err := b.OpenChain(tc.chain, tc.budget, tc.quests)
		if tc.config {
			if !errors.Is(err, impl.ErrInvalidConfig) {
				t.Fatalf("%s: expected ErrInvalidConfig, got %v", tc.label, err)
			}
		} else if !errors.Is(err, impl.ErrInvalidQuest) {
			t.Fatalf("%s: expected ErrInvalidQuest, got %v", tc.label, err)
		}
	}
	if _, err := b.ChainInfo("x"); !errors.Is(err, impl.ErrChainUnknown) {
		t.Fatalf("chain x unexpectedly registered: %v", err)
	}
	if got := b.Stats().Rejected; got != uint64(len(cases)) {
		t.Fatalf("rejected=%d, want %d", got, len(cases))
	}
}

func TestOpenChainRejectsDuplicateAndCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxChains = 1
	b := newTestBoard(t, cfg)
	quests := []impl.QuestSpec{{Name: "a", Reward: 1}}
	mustOpenChain(t, b, "alpha", 10, quests)
	if err := b.OpenChain("alpha", 20, quests); !errors.Is(err, impl.ErrChainExists) {
		t.Fatalf("duplicate chain: expected ErrChainExists, got %v", err)
	}
	if err := b.OpenChain("beta", 10, quests); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("chain capacity: expected ErrCapacityExceeded, got %v", err)
	}
	info, err := b.ChainInfo("alpha")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if info.Name != "alpha" || info.Generation != 0 || info.Budget != 10 || info.Used != 0 || info.Quests != 1 || info.ActiveRuns != 0 || info.StaleRuns != 0 {
		t.Fatalf("unexpected chain info: %+v", info)
	}
	if b.Stats().Chains != 1 {
		t.Fatalf("chains=%d, want 1", b.Stats().Chains)
	}
}

func TestOpenChainRejectsPrerequisiteProblems(t *testing.T) {
	b := newTestBoard(t, testConfig())
	cases := []struct {
		label  string
		quests []impl.QuestSpec
	}{
		{"unknown prereq", []impl.QuestSpec{{Name: "a", Reward: 1, Requires: []string{"ghost"}}}},
		{"self prereq", []impl.QuestSpec{{Name: "a", Reward: 1, Requires: []string{"a"}}}},
		{"duplicate prereq", []impl.QuestSpec{{Name: "a", Reward: 1}, {Name: "b", Reward: 1, Requires: []string{"a", "a"}}}},
		{"duplicate quest", []impl.QuestSpec{{Name: "a", Reward: 1}, {Name: "a", Reward: 2}}},
		{"cycle", []impl.QuestSpec{
			{Name: "a", Reward: 1, Requires: []string{"b"}},
			{Name: "b", Reward: 1, Requires: []string{"c"}},
			{Name: "c", Reward: 1, Requires: []string{"a"}},
		}},
	}
	for _, tc := range cases {
		if err := b.OpenChain("chain", 10, tc.quests); !errors.Is(err, impl.ErrInvalidQuest) {
			t.Fatalf("%s: expected ErrInvalidQuest, got %v", tc.label, err)
		}
	}
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{
		{Name: "a", Reward: 1},
		{Name: "b", Reward: 2, Requires: []string{"a"}},
	})
	if b.Stats().Chains != 1 || b.Stats().Rejected != uint64(len(cases)) {
		t.Fatalf("unexpected stats: %+v", b.Stats())
	}
}

func TestQuestInfoReportsDefinitionAndRejectsUnknown(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 50, []impl.QuestSpec{
		{Name: "a", Reward: 3},
		{Name: "b", Reward: 7, Requires: []string{"a"}},
	})
	qa, err := b.QuestInfo("chain", "a")
	if err != nil {
		t.Fatalf("QuestInfo(a) failed: %v", err)
	}
	if qa.Name != "a" || qa.Reward != 3 || len(qa.Requires) != 0 {
		t.Fatalf("unexpected quest a: %+v", qa)
	}
	qb, err := b.QuestInfo("chain", "b")
	if err != nil {
		t.Fatalf("QuestInfo(b) failed: %v", err)
	}
	if qb.Name != "b" || qb.Reward != 7 || !slices.Equal(qb.Requires, []string{"a"}) {
		t.Fatalf("unexpected quest b: %+v", qb)
	}
	if _, err := b.QuestInfo("chain", "ghost"); !errors.Is(err, impl.ErrQuestUnknown) {
		t.Fatalf("unknown quest: got %v", err)
	}
	if _, err := b.QuestInfo("ghost", "a"); !errors.Is(err, impl.ErrChainUnknown) {
		t.Fatalf("unknown chain: got %v", err)
	}
}

func TestStartRunRejectsUnknownChain(t *testing.T) {
	b := newTestBoard(t, testConfig())
	if _, err := b.StartRun("ghost"); !errors.Is(err, impl.ErrChainUnknown) {
		t.Fatalf("expected ErrChainUnknown, got %v", err)
	}
	if b.Stats().Rejected != 1 {
		t.Fatalf("rejected=%d, want 1", b.Stats().Rejected)
	}
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 1}})
	id := mustStartRun(t, b, "chain")
	if id != 1 {
		t.Fatalf("first run id=%d, want 1", id)
	}
}

func TestStartRunAssignsMonotonicIDsAndGeneration(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 1}})
	id1 := mustStartRun(t, b, "chain")
	id2 := mustStartRun(t, b, "chain")
	if id1 != 1 || id2 != id1+1 {
		t.Fatalf("run ids=%d,%d, want 1,2", id1, id2)
	}
	info, err := b.RunInfo(id1)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if info.ID != id1 || info.Chain != "chain" || info.Generation != 0 || !info.Active || info.Stale || info.Settled != 0 || len(info.Completed) != 0 {
		t.Fatalf("unexpected run info: %+v", info)
	}
	if _, err := b.RunInfo(99); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("unknown run: got %v", err)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.ActiveRuns != 2 || ci.StaleRuns != 0 {
		t.Fatalf("unexpected chain info: %+v", ci)
	}
	if b.Stats().RunsOpened != 2 {
		t.Fatalf("runs opened=%d, want 2", b.Stats().RunsOpened)
	}
}

func TestStartRunCapacityExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxRuns = 2
	b := newTestBoard(t, cfg)
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 1}})
	id1 := mustStartRun(t, b, "chain")
	mustStartRun(t, b, "chain")
	if _, err := b.StartRun("chain"); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded, got %v", err)
	}
	if err := b.AbandonRun(id1); err != nil {
		t.Fatalf("AbandonRun failed: %v", err)
	}
	id3, err := b.StartRun("chain")
	if err != nil {
		t.Fatalf("StartRun after abandon failed: %v", err)
	}
	if id3 == 0 {
		t.Fatal("StartRun returned run id 0")
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.ActiveRuns != 2 {
		t.Fatalf("active runs=%d, want 2", ci.ActiveRuns)
	}
	st := b.Stats()
	if st.RunsOpened != 3 || st.RunsAbandoned != 1 || st.RunsClosed != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestCompleteQuestSettlesRewardExactly(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 4}})
	id := mustStartRun(t, b, "chain")
	if paid := mustComplete(t, b, id, "a"); paid != 4 {
		t.Fatalf("paid=%d, want 4", paid)
	}
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Settled != 4 || !ri.Active || !slices.Equal(ri.Completed, []string{"a"}) {
		t.Fatalf("unexpected run info: %+v", ri)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Used != 4 || ci.Budget != 10 {
		t.Fatalf("unexpected chain info: %+v", ci)
	}
	st := b.Stats()
	if st.QuestsDone != 1 || st.RewardsPaid != 4 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestCompleteQuestRejectsUnknownRunAndQuest(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 1}})
	id := mustStartRun(t, b, "chain")
	if _, err := b.CompleteQuest(777, "a"); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("unknown run: got %v", err)
	}
	if _, err := b.CompleteQuest(id, "ghost"); !errors.Is(err, impl.ErrQuestUnknown) {
		t.Fatalf("unknown quest: got %v", err)
	}
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Settled != 0 || len(ri.Completed) != 0 || !ri.Active {
		t.Fatalf("run mutated by rejected calls: %+v", ri)
	}
	if b.Stats().Rejected != 2 {
		t.Fatalf("rejected=%d, want 2", b.Stats().Rejected)
	}
}

func TestCompleteQuestRejectsDuplicateCompletion(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 4}})
	id := mustStartRun(t, b, "chain")
	mustComplete(t, b, id, "a")
	if _, err := b.CompleteQuest(id, "a"); !errors.Is(err, impl.ErrQuestCompleted) {
		t.Fatalf("expected ErrQuestCompleted, got %v", err)
	}
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Settled != 4 || !slices.Equal(ri.Completed, []string{"a"}) {
		t.Fatalf("run changed after duplicate: %+v", ri)
	}
	if b.Stats().QuestsDone != 1 || b.Stats().RewardsPaid != 4 {
		t.Fatalf("unexpected stats: %+v", b.Stats())
	}
}

func TestPrereqLockedThenUnlocked(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 20, []impl.QuestSpec{
		{Name: "a", Reward: 1},
		{Name: "b", Reward: 2, Requires: []string{"a"}},
	})
	id := mustStartRun(t, b, "chain")
	if _, err := b.CompleteQuest(id, "b"); !errors.Is(err, impl.ErrPrereqLocked) {
		t.Fatalf("expected ErrPrereqLocked, got %v", err)
	}
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Settled != 0 || len(ri.Completed) != 0 {
		t.Fatalf("locked quest settled: %+v", ri)
	}
	if paid := mustComplete(t, b, id, "a"); paid != 1 {
		t.Fatalf("paid=%d, want 1", paid)
	}
	if paid := mustComplete(t, b, id, "b"); paid != 2 {
		t.Fatalf("paid=%d, want 2", paid)
	}
	ri, err = b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Settled != 3 || !slices.Equal(ri.Completed, []string{"a", "b"}) {
		t.Fatalf("unexpected run info: %+v", ri)
	}
}

func TestPrereqRequiresAll(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 20, []impl.QuestSpec{
		{Name: "a", Reward: 1},
		{Name: "c", Reward: 1},
		{Name: "b", Reward: 2, Requires: []string{"a", "c"}},
	})
	id := mustStartRun(t, b, "chain")
	mustComplete(t, b, id, "a")
	if _, err := b.CompleteQuest(id, "b"); !errors.Is(err, impl.ErrPrereqLocked) {
		t.Fatalf("half-prereq: expected ErrPrereqLocked, got %v", err)
	}
	mustComplete(t, b, id, "c")
	if paid := mustComplete(t, b, id, "b"); paid != 2 {
		t.Fatalf("paid=%d, want 2", paid)
	}
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Settled != 4 || !slices.Equal(ri.Completed, []string{"a", "b", "c"}) {
		t.Fatalf("unexpected run info: %+v", ri)
	}
}

func TestBudgetExhaustedExactBoundary(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 3, []impl.QuestSpec{
		{Name: "a", Reward: 2},
		{Name: "b", Reward: 2},
		{Name: "c", Reward: 1},
	})
	id := mustStartRun(t, b, "chain")
	if paid := mustComplete(t, b, id, "a"); paid != 2 {
		t.Fatalf("paid=%d, want 2", paid)
	}
	if _, err := b.CompleteQuest(id, "b"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("first overrun: expected ErrBudgetExhausted, got %v", err)
	}
	if paid := mustComplete(t, b, id, "c"); paid != 1 {
		t.Fatalf("paid=%d, want 1", paid)
	}
	if _, err := b.CompleteQuest(id, "b"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("second overrun: expected ErrBudgetExhausted, got %v", err)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Used != 3 || ci.Budget != 3 {
		t.Fatalf("unexpected chain info: %+v", ci)
	}
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Settled != 3 || !slices.Equal(ri.Completed, []string{"a", "c"}) {
		t.Fatalf("unexpected run info: %+v", ri)
	}
	if b.Stats().RewardsPaid != 3 || b.Stats().QuestsDone != 2 {
		t.Fatalf("unexpected stats: %+v", b.Stats())
	}
}

func TestAdvanceGenerationResetsBudgetAndRetiresRuns(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 4, []impl.QuestSpec{{Name: "a", Reward: 2}})
	r1 := mustStartRun(t, b, "chain")
	r2 := mustStartRun(t, b, "chain")
	mustComplete(t, b, r1, "a")
	mustComplete(t, b, r2, "a")
	gen, err := b.AdvanceGeneration("chain")
	if err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	if gen != 1 {
		t.Fatalf("generation=%d, want 1", gen)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Generation != 1 || ci.Used != 0 || ci.ActiveRuns != 0 || ci.StaleRuns != 2 {
		t.Fatalf("unexpected chain info after advance: %+v", ci)
	}
	ri, err := b.RunInfo(r1)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Active || !ri.Stale || ri.Settled != 2 || !slices.Equal(ri.Completed, []string{"a"}) {
		t.Fatalf("unexpected retired run info: %+v", ri)
	}
	if _, err := b.CompleteQuest(r1, "a"); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("retired completion: expected ErrGenerationStale, got %v", err)
	}
	r3 := mustStartRun(t, b, "chain")
	ri, err = b.RunInfo(r3)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Generation != 1 || !ri.Active || ri.Stale {
		t.Fatalf("new-generation run info: %+v", ri)
	}
	if paid := mustComplete(t, b, r3, "a"); paid != 2 {
		t.Fatalf("paid=%d, want 2", paid)
	}
	if _, err := b.AdvanceGeneration("ghost"); !errors.Is(err, impl.ErrChainUnknown) {
		t.Fatalf("unknown chain advance: got %v", err)
	}
	st := b.Stats()
	if st.Generations != 1 || st.RunsRetired != 2 || st.RunsClosed != 2 || st.RewardsPaid != 6 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestAdvanceGenerationAtMaximumGeneration(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 1}})
	raw := decodeSnapshot(t, mustSnapshot(t, b))
	raw.Chains[0].Generation = ^uint64(0)
	if err := b.Restore(encodeSnapshot(t, raw)); err != nil {
		t.Fatalf("Restore at max generation failed: %v", err)
	}
	gen, err := b.AdvanceGeneration("chain")
	if !errors.Is(err, impl.ErrGenerationExhausted) {
		t.Fatalf("expected ErrGenerationExhausted, got %v", err)
	}
	if gen != ^uint64(0) {
		t.Fatalf("generation=%d, want max", gen)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Generation != ^uint64(0) {
		t.Fatalf("generation regressed: %+v", ci)
	}
	id := mustStartRun(t, b, "chain")
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Generation != ^uint64(0) || !ri.Active {
		t.Fatalf("unexpected run info: %+v", ri)
	}
	mustComplete(t, b, id, "a")
}

func TestRunInfoMarksStaleGeneration(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 1}})
	r1 := mustStartRun(t, b, "chain")
	r2 := mustStartRun(t, b, "chain")
	mustComplete(t, b, r1, "a")
	if _, err := b.AdvanceGeneration("chain"); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	for _, id := range []uint64{r1, r2} {
		ri, err := b.RunInfo(id)
		if err != nil {
			t.Fatalf("RunInfo(%d) failed: %v", id, err)
		}
		if ri.Generation != 0 || ri.Active || !ri.Stale {
			t.Fatalf("run %d not marked stale: %+v", id, ri)
		}
	}
	r3 := mustStartRun(t, b, "chain")
	ri, err := b.RunInfo(r3)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Generation != 1 || !ri.Active || ri.Stale {
		t.Fatalf("fresh run info: %+v", ri)
	}
}

func TestAbandonRunClosesWithoutRefund(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 3}})
	id := mustStartRun(t, b, "chain")
	mustComplete(t, b, id, "a")
	if err := b.AbandonRun(id); err != nil {
		t.Fatalf("AbandonRun failed: %v", err)
	}
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Active || ri.Stale || ri.Settled != 3 || !slices.Equal(ri.Completed, []string{"a"}) {
		t.Fatalf("unexpected abandoned run: %+v", ri)
	}
	if _, err := b.CompleteQuest(id, "a"); !errors.Is(err, impl.ErrRunClosed) {
		t.Fatalf("closed completion: expected ErrRunClosed, got %v", err)
	}
	if err := b.AbandonRun(id); !errors.Is(err, impl.ErrRunClosed) {
		t.Fatalf("double abandon: expected ErrRunClosed, got %v", err)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Used != 3 || ci.ActiveRuns != 0 {
		t.Fatalf("unexpected chain info: %+v", ci)
	}
	st := b.Stats()
	if st.RunsAbandoned != 1 || st.RunsClosed != 1 || st.RewardsPaid != 3 {
		t.Fatalf("unexpected stats: %+v", st)
	}
}

func TestAbandonRunRejectsUnknownAndStale(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 1}})
	id := mustStartRun(t, b, "chain")
	if err := b.AbandonRun(999); !errors.Is(err, impl.ErrRunUnknown) {
		t.Fatalf("unknown run: expected ErrRunUnknown, got %v", err)
	}
	if _, err := b.AdvanceGeneration("chain"); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	if err := b.AbandonRun(id); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale abandon: expected ErrGenerationStale, got %v", err)
	}
	if b.Stats().RunsAbandoned != 0 {
		t.Fatalf("abandoned=%d, want 0", b.Stats().RunsAbandoned)
	}
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Active || !ri.Stale {
		t.Fatalf("retired run info: %+v", ri)
	}
}

func TestConcurrent64RunsExactBudget(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 64, []impl.QuestSpec{{Name: "q", Reward: 1}})
	ids := make([]uint64, 64)
	for i := range ids {
		ids[i] = mustStartRun(t, b, "chain")
	}
	start := make(chan struct{})
	var ok, bad int64
	var wg sync.WaitGroup
	for _, id := range ids {
		id := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := b.CompleteQuest(id, "q"); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok != 64 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 64/0", ok, bad)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Used != 64 || ci.ActiveRuns != 64 {
		t.Fatalf("unexpected chain info: %+v", ci)
	}
	if b.Stats().QuestsDone != 64 || b.Stats().RewardsPaid != 64 {
		t.Fatalf("unexpected stats: %+v", b.Stats())
	}
	for _, id := range ids {
		ri, err := b.RunInfo(id)
		if err != nil {
			t.Fatalf("RunInfo(%d) failed: %v", id, err)
		}
		if ri.Settled != 1 || !slices.Equal(ri.Completed, []string{"q"}) {
			t.Fatalf("run %d not settled: %+v", id, ri)
		}
	}
}

func TestConcurrent128RunsBudget64HalfRejected(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 64, []impl.QuestSpec{{Name: "q", Reward: 1}})
	ids := make([]uint64, 128)
	for i := range ids {
		ids[i] = mustStartRun(t, b, "chain")
	}
	start := make(chan struct{})
	var ok, exhausted, other int64
	var wg sync.WaitGroup
	for _, id := range ids {
		id := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := b.CompleteQuest(id, "q")
			switch {
			case err == nil:
				atomic.AddInt64(&ok, 1)
			case errors.Is(err, impl.ErrBudgetExhausted):
				atomic.AddInt64(&exhausted, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok != 64 || exhausted != 64 || other != 0 {
		t.Fatalf("ok=%d exhausted=%d other=%d, want 64/64/0", ok, exhausted, other)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Used != 64 {
		t.Fatalf("used=%d, want 64", ci.Used)
	}
	if b.Stats().RewardsPaid != 64 || b.Stats().QuestsDone != 64 {
		t.Fatalf("unexpected stats: %+v", b.Stats())
	}
}

func TestConcurrent128RunsExactBudget(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 128, []impl.QuestSpec{{Name: "q", Reward: 1}})
	ids := make([]uint64, 128)
	for i := range ids {
		ids[i] = mustStartRun(t, b, "chain")
	}
	start := make(chan struct{})
	var ok, bad int64
	var wg sync.WaitGroup
	for _, id := range ids {
		id := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := b.CompleteQuest(id, "q"); err == nil {
				atomic.AddInt64(&ok, 1)
			} else {
				atomic.AddInt64(&bad, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok != 128 || bad != 0 {
		t.Fatalf("ok=%d bad=%d, want 128/0", ok, bad)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Used != 128 || ci.ActiveRuns != 128 {
		t.Fatalf("unexpected chain info: %+v", ci)
	}
}

func TestConcurrentDuplicateCompletionSingleWinner(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 128, []impl.QuestSpec{{Name: "q", Reward: 1}})
	id := mustStartRun(t, b, "chain")
	start := make(chan struct{})
	var ok, duplicate, other int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := b.CompleteQuest(id, "q")
			switch {
			case err == nil:
				atomic.AddInt64(&ok, 1)
			case errors.Is(err, impl.ErrQuestCompleted):
				atomic.AddInt64(&duplicate, 1)
			default:
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok != 1 || duplicate != 127 || other != 0 {
		t.Fatalf("ok=%d duplicate=%d other=%d, want 1/127/0", ok, duplicate, other)
	}
	ri, err := b.RunInfo(id)
	if err != nil {
		t.Fatalf("RunInfo failed: %v", err)
	}
	if ri.Settled != 1 || !slices.Equal(ri.Completed, []string{"q"}) {
		t.Fatalf("unexpected run info: %+v", ri)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Used != 1 {
		t.Fatalf("used=%d, want 1", ci.Used)
	}
}

func TestConcurrentRunCapacityExact(t *testing.T) {
	cfg := testConfig()
	cfg.MaxRuns = 64
	b := newTestBoard(t, cfg)
	mustOpenChain(t, b, "chain", 4096, []impl.QuestSpec{{Name: "a", Reward: 1}})
	start := make(chan struct{})
	var ok, capacity, other int64
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := b.StartRun("chain"); err == nil {
				atomic.AddInt64(&ok, 1)
			} else if errors.Is(err, impl.ErrCapacityExceeded) {
				atomic.AddInt64(&capacity, 1)
			} else {
				atomic.AddInt64(&other, 1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok != 64 || capacity != 64 || other != 0 {
		t.Fatalf("ok=%d capacity=%d other=%d, want 64/64/0", ok, capacity, other)
	}
	ci, err := b.ChainInfo("chain")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.ActiveRuns != 64 {
		t.Fatalf("active runs=%d, want 64", ci.ActiveRuns)
	}
	if b.Stats().RunsOpened != 64 {
		t.Fatalf("runs opened=%d, want 64", b.Stats().RunsOpened)
	}
}

func TestConcurrentChainIsolation(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "alpha", 32, []impl.QuestSpec{{Name: "q", Reward: 1}})
	mustOpenChain(t, b, "beta", 32, []impl.QuestSpec{{Name: "q", Reward: 1}})
	type target struct {
		chain string
		id    uint64
	}
	targets := make([]target, 0, 128)
	for i := 0; i < 64; i++ {
		targets = append(targets, target{chain: "alpha", id: mustStartRun(t, b, "alpha")})
	}
	for i := 0; i < 64; i++ {
		targets = append(targets, target{chain: "beta", id: mustStartRun(t, b, "beta")})
	}
	var okAlpha, okBeta, badAlpha, badBeta int64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, tg := range targets {
		tg := tg
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := b.CompleteQuest(tg.id, "q")
			if tg.chain == "alpha" {
				if err == nil {
					atomic.AddInt64(&okAlpha, 1)
				} else {
					atomic.AddInt64(&badAlpha, 1)
				}
			} else {
				if err == nil {
					atomic.AddInt64(&okBeta, 1)
				} else {
					atomic.AddInt64(&badBeta, 1)
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if okAlpha != 32 || badAlpha != 32 || okBeta != 32 || badBeta != 32 {
		t.Fatalf("alpha=%d/%d beta=%d/%d, want 32/32 each", okAlpha, badAlpha, okBeta, badBeta)
	}
	ia, err := b.ChainInfo("alpha")
	if err != nil {
		t.Fatalf("ChainInfo(alpha) failed: %v", err)
	}
	ib, err := b.ChainInfo("beta")
	if err != nil {
		t.Fatalf("ChainInfo(beta) failed: %v", err)
	}
	if ia.Used != 32 || ib.Used != 32 {
		t.Fatalf("used alpha=%d beta=%d, want 32 each", ia.Used, ib.Used)
	}
	if b.Stats().RewardsPaid != 64 {
		t.Fatalf("rewards paid=%d, want 64", b.Stats().RewardsPaid)
	}
}

type runBurst struct {
	newOK  int64
	oldOK  int64
	oldBad int64
	other  int64
}

func burstComplete(t *testing.T, b *impl.QuestBoard, quest string, oldIDs, newIDs []uint64) runBurst {
	t.Helper()
	var burst runBurst
	start := make(chan struct{})
	var wg sync.WaitGroup
	launch := func(id uint64, old bool) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := b.CompleteQuest(id, quest)
			switch {
			case err == nil && old:
				atomic.AddInt64(&burst.oldOK, 1)
			case err == nil:
				atomic.AddInt64(&burst.newOK, 1)
			case old && errors.Is(err, impl.ErrGenerationStale):
				atomic.AddInt64(&burst.oldBad, 1)
			default:
				atomic.AddInt64(&burst.other, 1)
			}
		}()
	}
	for _, id := range oldIDs {
		launch(id, true)
	}
	for _, id := range newIDs {
		launch(id, false)
	}
	close(start)
	wg.Wait()
	return burst
}

func TestTrapGenerationRetirementUnderDualGoal(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "season", 128, []impl.QuestSpec{
		{Name: "gate", Reward: 1},
		{Name: "finale", Reward: 1, Requires: []string{"gate"}},
	})
	oldIDs := make([]uint64, 64)
	for i := range oldIDs {
		oldIDs[i] = mustStartRun(t, b, "season")
	}
	for _, id := range oldIDs {
		mustComplete(t, b, id, "gate")
	}
	if _, err := b.AdvanceGeneration("season"); err != nil {
		t.Fatalf("AdvanceGeneration failed: %v", err)
	}
	newIDs := make([]uint64, 64)
	for i := range newIDs {
		newIDs[i] = mustStartRun(t, b, "season")
	}
	gate := burstComplete(t, b, "gate", oldIDs, newIDs)
	if gate.newOK != 64 || gate.oldOK != 0 || gate.oldBad != 64 || gate.other != 0 {
		t.Fatalf("gate burst new=%d oldOK=%d oldStale=%d other=%d", gate.newOK, gate.oldOK, gate.oldBad, gate.other)
	}
	finale := burstComplete(t, b, "finale", oldIDs, newIDs)
	if finale.newOK != 64 || finale.oldOK != 0 || finale.oldBad != 64 || finale.other != 0 {
		t.Fatalf("finale burst new=%d oldOK=%d oldStale=%d other=%d", finale.newOK, finale.oldOK, finale.oldBad, finale.other)
	}
	ci, err := b.ChainInfo("season")
	if err != nil {
		t.Fatalf("ChainInfo failed: %v", err)
	}
	if ci.Used != 128 || ci.Budget != 128 || ci.ActiveRuns != 64 || ci.StaleRuns != 64 {
		t.Fatalf("unexpected chain info: %+v", ci)
	}
	st := b.Stats()
	if st.RewardsPaid != 192 || st.QuestsDone != 192 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	for _, id := range newIDs {
		ri, err := b.RunInfo(id)
		if err != nil {
			t.Fatalf("RunInfo(%d) failed: %v", id, err)
		}
		if ri.Settled != 2 || !slices.Equal(ri.Completed, []string{"finale", "gate"}) {
			t.Fatalf("new run %d not fully settled: %+v", id, ri)
		}
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := testConfig()
	b1 := newTestBoard(t, cfg)
	mustOpenChain(t, b1, "alpha", 20, []impl.QuestSpec{
		{Name: "a", Reward: 2},
		{Name: "b", Reward: 3, Requires: []string{"a"}},
	})
	mustOpenChain(t, b1, "beta", 20, []impl.QuestSpec{{Name: "c", Reward: 4}})
	ra := mustStartRun(t, b1, "alpha")
	mustComplete(t, b1, ra, "a")
	mustComplete(t, b1, ra, "b")
	rb := mustStartRun(t, b1, "beta")
	mustComplete(t, b1, rb, "c")
	if _, err := b1.AdvanceGeneration("beta"); err != nil {
		t.Fatalf("AdvanceGeneration(beta) failed: %v", err)
	}
	rb2 := mustStartRun(t, b1, "beta")
	mustComplete(t, b1, rb2, "c")
	data := mustSnapshot(t, b1)

	b2 := newTestBoard(t, cfg)
	if err := b2.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	ia, err := b2.ChainInfo("alpha")
	if err != nil {
		t.Fatalf("ChainInfo(alpha) failed: %v", err)
	}
	if ia.Generation != 0 || ia.Budget != 20 || ia.Used != 5 || ia.Quests != 2 || ia.ActiveRuns != 1 || ia.StaleRuns != 0 {
		t.Fatalf("unexpected alpha info: %+v", ia)
	}
	ib, err := b2.ChainInfo("beta")
	if err != nil {
		t.Fatalf("ChainInfo(beta) failed: %v", err)
	}
	if ib.Generation != 1 || ib.Budget != 20 || ib.Used != 4 || ib.Quests != 1 || ib.ActiveRuns != 1 || ib.StaleRuns != 1 {
		t.Fatalf("unexpected beta info: %+v", ib)
	}
	ria, err := b2.RunInfo(ra)
	if err != nil {
		t.Fatalf("RunInfo(ra) failed: %v", err)
	}
	if ria.Generation != 0 || !ria.Active || ria.Stale || ria.Settled != 5 || !slices.Equal(ria.Completed, []string{"a", "b"}) {
		t.Fatalf("unexpected alpha run: %+v", ria)
	}
	rib, err := b2.RunInfo(rb)
	if err != nil {
		t.Fatalf("RunInfo(rb) failed: %v", err)
	}
	if rib.Generation != 0 || rib.Active || !rib.Stale || rib.Settled != 4 {
		t.Fatalf("unexpected retired beta run: %+v", rib)
	}
	if s1, s2 := b1.Stats(), b2.Stats(); s1 != s2 {
		t.Fatalf("stats drifted: source=%+v restored=%+v", s1, s2)
	}
	r3 := mustStartRun(t, b2, "alpha")
	if paid := mustComplete(t, b2, r3, "a"); paid != 2 {
		t.Fatalf("paid=%d, want 2", paid)
	}
	mustComplete(t, b2, r3, "b")
	r4 := mustStartRun(t, b2, "beta")
	mustComplete(t, b2, r4, "c")
	ib, err = b2.ChainInfo("beta")
	if err != nil {
		t.Fatalf("ChainInfo(beta) failed: %v", err)
	}
	if ib.Used != 8 {
		t.Fatalf("beta used=%d, want 8", ib.Used)
	}
}

func TestRestoreRejectsCorruptSnapshotAtomically(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{{Name: "a", Reward: 4}})
	id := mustStartRun(t, b, "chain")
	mustComplete(t, b, id, "a")
	good := mustSnapshot(t, b)
	bad := [][]byte{
		[]byte("{"),
		[]byte("null"),
		[]byte(""),
	}
	raw := decodeSnapshot(t, good)
	raw.Version = 99
	bad = append(bad, encodeSnapshot(t, raw))
	raw = decodeSnapshot(t, good)
	raw.Config.MaxRuns = 0
	bad = append(bad, encodeSnapshot(t, raw))
	raw = decodeSnapshot(t, good)
	raw.NextRunID = 0
	bad = append(bad, encodeSnapshot(t, raw))
	for i, data := range bad {
		if err := b.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		ci, err := b.ChainInfo("chain")
		if err != nil {
			t.Fatalf("case %d: ChainInfo failed: %v", i, err)
		}
		ri, err := b.RunInfo(id)
		if err != nil {
			t.Fatalf("case %d: RunInfo failed: %v", i, err)
		}
		if ci.Used != 4 || ci.ActiveRuns != 1 || ri.Settled != 4 || !ri.Active {
			t.Fatalf("case %d: state mutated: chain=%+v run=%+v", i, ci, ri)
		}
	}
}

func TestRestoreRejectsInconsistentAccounting(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{
		{Name: "a", Reward: 2},
		{Name: "b", Reward: 3, Requires: []string{"a"}},
	})
	id := mustStartRun(t, b, "chain")
	mustComplete(t, b, id, "a")
	mustComplete(t, b, id, "b")
	good := mustSnapshot(t, b)
	expectRejected := func(label string, data []byte) {
		t.Helper()
		if err := b.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: expected ErrInvalidSnapshot, got %v", label, err)
		}
		ci, err := b.ChainInfo("chain")
		if err != nil {
			t.Fatalf("%s: ChainInfo failed: %v", label, err)
		}
		ri, err := b.RunInfo(id)
		if err != nil {
			t.Fatalf("%s: RunInfo failed: %v", label, err)
		}
		if ci.Used != 5 || ci.ActiveRuns != 1 || ri.Settled != 5 || !ri.Active || !slices.Equal(ri.Completed, []string{"a", "b"}) {
			t.Fatalf("%s: state mutated: chain=%+v run=%+v", label, ci, ri)
		}
	}
	raw := decodeSnapshot(t, good)
	raw.Chains[0].Used = 99
	expectRejected("budget mismatch", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.Runs[0].Settled = 4
	expectRejected("settled mismatch", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.Runs[0].Completed = []string{"b"}
	raw.Runs[0].Settled = 3
	raw.Chains[0].Used = 3
	expectRejected("prereq closure broken", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.NextRunID = raw.Runs[0].ID
	expectRejected("next run id not ahead", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.Runs[0].Chain = "ghost"
	expectRejected("unknown chain reference", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.Chains[0].Generation = 1
	raw.Chains[0].Used = 0
	raw.Runs[0].Generation = 0
	raw.Runs[0].Active = true
	expectRejected("resurrected stale run", encodeSnapshot(t, raw))
}

func TestRestoreRejectsInvalidQuestGraph(t *testing.T) {
	b := newTestBoard(t, testConfig())
	mustOpenChain(t, b, "chain", 10, []impl.QuestSpec{
		{Name: "a", Reward: 2},
		{Name: "b", Reward: 3, Requires: []string{"a"}},
	})
	id := mustStartRun(t, b, "chain")
	mustComplete(t, b, id, "a")
	mustComplete(t, b, id, "b")
	good := mustSnapshot(t, b)
	expectRejected := func(label string, data []byte) {
		t.Helper()
		if err := b.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("%s: expected ErrInvalidSnapshot, got %v", label, err)
		}
		ci, err := b.ChainInfo("chain")
		if err != nil {
			t.Fatalf("%s: ChainInfo failed: %v", label, err)
		}
		if ci.Used != 5 || ci.Quests != 2 {
			t.Fatalf("%s: chain state mutated: %+v", label, ci)
		}
	}
	raw := decodeSnapshot(t, good)
	raw.Chains[0].Quests[1].Name = "a"
	expectRejected("duplicate quest name", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.Chains[0].Quests[1].Requires = []string{"ghost"}
	expectRejected("unknown prereq", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.Chains[0].Quests[0].Reward = 0
	expectRejected("zero reward", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.Chains[0].Quests[0].Requires = []string{"b"}
	expectRejected("prereq cycle", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.Chains[0].Quests = nil
	expectRejected("empty quest list", encodeSnapshot(t, raw))

	raw = decodeSnapshot(t, good)
	raw.Chains[0].Quests[0].Reward = raw.Config.MaxReward + 1
	expectRejected("reward over limit", encodeSnapshot(t, raw))
}

type rawSnapshot struct {
	Version   int         `json:"version"`
	Config    impl.Config `json:"config"`
	Chains    []rawChain  `json:"chains"`
	Runs      []rawRun    `json:"runs"`
	NextRunID uint64      `json:"next_run_id"`
	Stats     impl.Stats  `json:"stats"`
}

type rawChain struct {
	Name       string     `json:"name"`
	Generation uint64     `json:"generation"`
	Budget     int64      `json:"budget"`
	Used       int64      `json:"used"`
	Quests     []rawQuest `json:"quests"`
}

type rawQuest struct {
	Name     string   `json:"name"`
	Reward   int64    `json:"reward"`
	Requires []string `json:"requires"`
}

type rawRun struct {
	ID         uint64   `json:"id"`
	Chain      string   `json:"chain"`
	Generation uint64   `json:"generation"`
	Active     bool     `json:"active"`
	Settled    int64    `json:"settled"`
	Completed  []string `json:"completed"`
}

func decodeSnapshot(t *testing.T, data []byte) *rawSnapshot {
	t.Helper()
	var raw rawSnapshot
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	return &raw
}

func encodeSnapshot(t *testing.T, raw *rawSnapshot) []byte {
	t.Helper()
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("encode snapshot: %v", err)
	}
	return data
}
