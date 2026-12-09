package task

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	impl "gsb/batch58-go-hell-lease-08"
)

func testConfig() impl.Config {
	return impl.Config{MaxNodes: 8, MaxPartitions: 8, MaxTokens: 64, MaxPending: 64, MaxTTL: 1000}
}

func newTestRebalancer(t *testing.T, cfg impl.Config) *impl.Rebalancer {
	t.Helper()
	r, err := impl.NewRebalancer(cfg)
	if err != nil {
		t.Fatalf("NewRebalancer failed: %v", err)
	}
	if r == nil {
		t.Fatal("NewRebalancer returned nil")
	}
	return r
}

func mustAddNode(t *testing.T, r *impl.Rebalancer, name string) {
	t.Helper()
	if err := r.AddNode(name); err != nil {
		t.Fatalf("AddNode(%q) failed: %v", name, err)
	}
}

func mustCreatePartition(t *testing.T, r *impl.Rebalancer, name, owner string) {
	t.Helper()
	if err := r.CreatePartition(name, owner); err != nil {
		t.Fatalf("CreatePartition(%q, %q) failed: %v", name, owner, err)
	}
}

func mustIssueToken(t *testing.T, r *impl.Rebalancer, partition, node string, gen, ttl, now uint64) uint64 {
	t.Helper()
	id, err := r.IssueToken(partition, node, gen, ttl, now)
	if err != nil {
		t.Fatalf("IssueToken(%q, %q, gen=%d) failed: %v", partition, node, gen, err)
	}
	return id
}

func mustBegin(t *testing.T, r *impl.Rebalancer, partition, target string, gen uint64) {
	t.Helper()
	if err := r.BeginRebalance(partition, target, gen); err != nil {
		t.Fatalf("BeginRebalance(%q, %q, %d) failed: %v", partition, target, gen, err)
	}
}

func mustAck(t *testing.T, r *impl.Rebalancer, partition string, id, seq, now uint64) {
	t.Helper()
	if err := r.ConfirmWrite(partition, id, seq, now); err != nil {
		t.Fatalf("ConfirmWrite(%q, token=%d, seq=%d) failed: %v", partition, id, seq, err)
	}
}

func runWithinTimeout(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("concurrent workload did not finish within 10s (possible deadlock)")
	}
}

func decodeRawSnapshot(t *testing.T, data []byte) map[string]interface{} {
	t.Helper()
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	return raw
}

func cloneRawSnapshot(t *testing.T, raw map[string]interface{}) map[string]interface{} {
	t.Helper()
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal raw snapshot: %v", err)
	}
	var out map[string]interface{}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("re-decode raw snapshot: %v", err)
	}
	return out
}

func encodeRawSnapshot(t *testing.T, raw map[string]interface{}) []byte {
	t.Helper()
	data, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("encode raw snapshot: %v", err)
	}
	return data
}

func TestNewRebalancerRejectsInvalidConfig(t *testing.T) {
	cases := []impl.Config{
		{},
		{MaxNodes: -1, MaxPartitions: 1, MaxTokens: 1, MaxPending: 1, MaxTTL: 1},
		{MaxNodes: 1, MaxPartitions: 0, MaxTokens: 1, MaxPending: 1, MaxTTL: 1},
		{MaxNodes: 1, MaxPartitions: 1, MaxTokens: 0, MaxPending: 1, MaxTTL: 1},
		{MaxNodes: 1, MaxPartitions: 1, MaxTokens: 1, MaxPending: 0, MaxTTL: 1},
		{MaxNodes: 1, MaxPartitions: 1, MaxTokens: 1, MaxPending: 1, MaxTTL: 0},
	}
	for i, cfg := range cases {
		if _, err := impl.NewRebalancer(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("case %d: expected ErrInvalidConfig, got %v", i, err)
		}
	}
}

func TestAddNodeRejectsBlankDuplicateAndCapacity(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	if err := r.AddNode(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("blank node: got %v", err)
	}
	mustAddNode(t, r, "a")
	if err := r.AddNode("a"); !errors.Is(err, impl.ErrNodeExists) {
		t.Fatalf("duplicate node: got %v", err)
	}
	cfg := testConfig()
	cfg.MaxNodes = 2
	r2 := newTestRebalancer(t, cfg)
	mustAddNode(t, r2, "a")
	mustAddNode(t, r2, "b")
	if err := r2.AddNode("c"); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("node capacity: got %v", err)
	}
	if got := r2.Stats().Nodes; got != 2 {
		t.Fatalf("nodes=%d, want 2", got)
	}
}

func TestRemoveNodeRejectsUnknownOwnedAndFrozen(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	if err := r.RemoveNode("ghost"); !errors.Is(err, impl.ErrNodeUnknown) {
		t.Fatalf("unknown node: got %v", err)
	}
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	if err := r.RemoveNode("a"); !errors.Is(err, impl.ErrNodeBusy) {
		t.Fatalf("owed node: got %v", err)
	}
	mustBegin(t, r, "p", "b", 2)
	if err := r.RemoveNode("b"); !errors.Is(err, impl.ErrNodeBusy) {
		t.Fatalf("frozen node: got %v", err)
	}
	if err := r.RollbackRebalance("p", 2); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if err := r.RemoveNode("b"); err != nil {
		t.Fatalf("remove unfrozen empty node: %v", err)
	}
	if _, err := r.NodeInfo("b"); !errors.Is(err, impl.ErrNodeUnknown) {
		t.Fatalf("removed node still visible: %v", err)
	}
	if got := r.Stats().Nodes; got != 1 {
		t.Fatalf("nodes=%d, want 1", got)
	}
}

func TestCreatePartitionRejectsBlankUnknownDuplicateAndCapacity(t *testing.T) {
	cfg := testConfig()
	cfg.MaxNodes = 4
	cfg.MaxPartitions = 2
	r := newTestRebalancer(t, cfg)
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustAddNode(t, r, "c")
	if err := r.CreatePartition("", "a"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("blank partition: got %v", err)
	}
	if err := r.CreatePartition("p", "z"); !errors.Is(err, impl.ErrNodeUnknown) {
		t.Fatalf("unknown owner: got %v", err)
	}
	mustCreatePartition(t, r, "p", "a")
	if err := r.CreatePartition("p", "c"); !errors.Is(err, impl.ErrPartitionExists) {
		t.Fatalf("duplicate partition: got %v", err)
	}
	mustCreatePartition(t, r, "q", "c")
	if err := r.CreatePartition("r", "c"); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("partition capacity: got %v", err)
	}
	mustBegin(t, r, "p", "b", 2)
	if err := r.CreatePartition("s", "a"); !errors.Is(err, impl.ErrNodeFrozen) {
		t.Fatalf("frozen owner: got %v", err)
	}
}

func TestRestoreRejectsMissingCurrentPartitionOrNode(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustAddNode(t, r, "c")
	mustCreatePartition(t, r, "p", "a")
	tok := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	good, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	missingPart := cloneRawSnapshot(t, decodeRawSnapshot(t, good))
	parts := missingPart["partitions"].([]interface{})
	keptParts := parts[:0]
	for _, entry := range parts {
		if entry.(map[string]interface{})["name"] != "p" {
			keptParts = append(keptParts, entry)
		}
	}
	missingPart["partitions"] = keptParts
	tokens := missingPart["tokens"].([]interface{})
	keptTokens := tokens[:0]
	for _, entry := range tokens {
		if entry.(map[string]interface{})["partition"] != "p" {
			keptTokens = append(keptTokens, entry)
		}
	}
	missingPart["tokens"] = keptTokens
	missingNode := cloneRawSnapshot(t, decodeRawSnapshot(t, good))
	nodes := missingNode["nodes"].([]interface{})
	keptNodes := nodes[:0]
	for _, entry := range nodes {
		if entry != "c" {
			keptNodes = append(keptNodes, entry)
		}
	}
	missingNode["nodes"] = keptNodes
	for i, data := range [][]byte{encodeRawSnapshot(t, missingPart), encodeRawSnapshot(t, missingNode)} {
		if err := r.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("missing piece %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
	}
	info, err := r.PartitionInfo("p")
	if err != nil || info.Owner != "a" || info.Generation != 1 || info.State != impl.StateStable {
		t.Fatalf("partition changed after rejected restore: %+v err=%v", info, err)
	}
	if _, err := r.NodeInfo("c"); err != nil {
		t.Fatalf("node vanished after rejected restore: %v", err)
	}
	if tokInfo, err := r.TokenInfo(tok); err != nil || !tokInfo.Valid {
		t.Fatalf("token changed after rejected restore: %+v err=%v", tokInfo, err)
	}
	stats := r.Stats()
	if stats.Nodes != 3 || stats.Partitions != 1 || stats.ActiveTokens != 1 {
		t.Fatalf("stats changed after rejected restore: %+v", stats)
	}
	if err := r.Restore(good); err != nil {
		t.Fatalf("complete self restore failed: %v", err)
	}
	if info, _ := r.PartitionInfo("p"); info.Owner != "a" || info.Generation != 1 {
		t.Fatalf("complete self restore changed partition: %+v", info)
	}
}

func TestRestoreRejectsGenerationRegressionAndOldOwnerReuse(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	old := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	pre, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	mustBegin(t, r, "p", "b", 2)
	src := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	mustAck(t, r, "p", src, 1, 0)
	mustAck(t, r, "p", dst, 1, 0)
	if err := r.CommitRebalance("p", 2); err != nil {
		t.Fatalf("commit: %v", err)
	}
	cur := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	good, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after commit: %v", err)
	}
	if err := r.Restore(pre); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("older generation restore: got %v", err)
	}
	info, _ := r.PartitionInfo("p")
	if info.Owner != "b" || info.Generation != 2 || info.State != impl.StateStable {
		t.Fatalf("partition after regression rejection: %+v", info)
	}
	if tokInfo, err := r.TokenInfo(cur); err != nil || !tokInfo.Valid {
		t.Fatalf("current token invalid after rejection: %+v err=%v", tokInfo, err)
	}
	if err := r.ConfirmWrite("p", old, 2, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old token revived: %v", err)
	}
	oldOwner := cloneRawSnapshot(t, decodeRawSnapshot(t, good))
	oldOwner["tokens"] = []interface{}{}
	oldOwner["partitions"].([]interface{})[0].(map[string]interface{})["owner"] = "a"
	if err := r.Restore(encodeRawSnapshot(t, oldOwner)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("same-generation old owner: got %v", err)
	}
	tokenRegression := cloneRawSnapshot(t, decodeRawSnapshot(t, good))
	tokenRegression["tokens"] = []interface{}{}
	tokenRegression["next_token_id"] = float64(1)
	if err := r.Restore(encodeRawSnapshot(t, tokenRegression)); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("token id watermark regression: got %v", err)
	}
	info, _ = r.PartitionInfo("p")
	if info.Owner != "b" || info.Generation != 2 {
		t.Fatalf("partition changed after rejected old-owner restores: %+v", info)
	}
	if _, err := r.IssueToken("p", "a", 2, 10, 0); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("old owner issued current token: %v", err)
	}
	if err := r.ConfirmWrite("p", old, 3, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old token after all rejections: %v", err)
	}
	mustIssueToken(t, r, "p", "b", 2, 10, 0)
}

func TestIssueTokenRejectsInvalidTTLIncludingOverflow(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustCreatePartition(t, r, "p", "a")
	if _, err := r.IssueToken("p", "a", 1, 0, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero ttl: got %v", err)
	}
	if _, err := r.IssueToken("p", "a", 1, 1001, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ttl over max: got %v", err)
	}
	if _, err := r.IssueToken("p", "a", 1, 2, ^uint64(0)); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ttl overflow: got %v", err)
	}
	id := mustIssueToken(t, r, "p", "a", 1, 1, ^uint64(0)-1)
	info, err := r.TokenInfo(id)
	if err != nil || info.Deadline != ^uint64(0) || !info.Valid {
		t.Fatalf("boundary token: %+v err=%v", info, err)
	}
}

func TestIssueTokenRejectsNonOwnerAndStaleGeneration(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	if _, err := r.IssueToken("missing", "a", 1, 1, 0); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("unknown partition: got %v", err)
	}
	if _, err := r.IssueToken("p", "missing", 1, 1, 0); !errors.Is(err, impl.ErrNodeUnknown) {
		t.Fatalf("unknown node: got %v", err)
	}
	if _, err := r.IssueToken("p", "b", 1, 10, 0); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("non owner: got %v", err)
	}
	if _, err := r.IssueToken("p", "a", 0, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("zero generation: got %v", err)
	}
	if _, err := r.IssueToken("p", "a", 2, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("future generation: got %v", err)
	}
	mustIssueToken(t, r, "p", "a", 1, 10, 0)
	if got := r.Stats().ActiveTokens; got != 1 {
		t.Fatalf("active tokens=%d, want 1", got)
	}
}

func TestIssueTokenCapacityReleasedByRevokeAndExpire(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTokens = 2
	r := newTestRebalancer(t, cfg)
	mustAddNode(t, r, "a")
	mustCreatePartition(t, r, "p", "a")
	t1 := mustIssueToken(t, r, "p", "a", 1, 5, 0)
	mustIssueToken(t, r, "p", "a", 1, 5, 0)
	if _, err := r.IssueToken("p", "a", 1, 5, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("token capacity: got %v", err)
	}
	if err := r.RevokeToken(t1); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if err := r.RevokeToken(t1); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("double revoke: got %v", err)
	}
	mustIssueToken(t, r, "p", "a", 1, 5, 0)
	if n := r.ExpireTokens(5); n != 2 {
		t.Fatalf("expired=%d, want 2", n)
	}
	stats := r.Stats()
	if stats.ActiveTokens != 0 || stats.TokensIssued != 3 || stats.TokensRevoked != 1 || stats.TokensExpired != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	mustIssueToken(t, r, "p", "a", 1, 1, 5)
	if got := r.Stats().ActiveTokens; got != 1 {
		t.Fatalf("active tokens=%d, want 1", got)
	}
}

func TestBeginRebalanceRejectsUnknownSameOwnerAndDualState(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustAddNode(t, r, "c")
	mustCreatePartition(t, r, "p", "a")
	if err := r.BeginRebalance("missing", "b", 2); !errors.Is(err, impl.ErrPartitionUnknown) {
		t.Fatalf("unknown partition: got %v", err)
	}
	if err := r.BeginRebalance("p", "z", 2); !errors.Is(err, impl.ErrNodeUnknown) {
		t.Fatalf("unknown target: got %v", err)
	}
	if err := r.BeginRebalance("p", "a", 2); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("same owner: got %v", err)
	}
	mustBegin(t, r, "p", "b", 2)
	if err := r.BeginRebalance("p", "c", 3); !errors.Is(err, impl.ErrAlreadyRebalancing) {
		t.Fatalf("already rebalancing: got %v", err)
	}
}

func TestBeginRebalanceRequiresStrictlyGreaterGeneration(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustAddNode(t, r, "c")
	mustCreatePartition(t, r, "p", "a")
	if err := r.BeginRebalance("p", "b", 0); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("zero generation: got %v", err)
	}
	if err := r.BeginRebalance("p", "b", 1); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("same generation: got %v", err)
	}
	mustBegin(t, r, "p", "b", 2)
	if err := r.RollbackRebalance("p", 2); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if err := r.BeginRebalance("p", "b", 2); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("burned generation reuse: got %v", err)
	}
	mustBegin(t, r, "p", "b", 3)
	if err := r.RollbackRebalance("p", 3); err != nil {
		t.Fatalf("rollback gen3: %v", err)
	}
	max := ^uint64(0)
	mustBegin(t, r, "p", "c", max)
	if err := r.CommitRebalance("p", max); err != nil {
		t.Fatalf("commit max generation: %v", err)
	}
	info, _ := r.PartitionInfo("p")
	if info.Generation != max || info.Owner != "c" {
		t.Fatalf("max generation partition: %+v", info)
	}
	if err := r.BeginRebalance("p", "a", max); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("max generation reuse: got %v", err)
	}
	mustIssueToken(t, r, "p", "c", max, 1, 0)
}

func TestBeginRebalanceFreezesBothNodes(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustAddNode(t, r, "c")
	mustCreatePartition(t, r, "p", "a")
	mustBegin(t, r, "p", "b", 5)
	for _, name := range []string{"a", "b"} {
		node, err := r.NodeInfo(name)
		if err != nil || !node.Frozen {
			t.Fatalf("node %q not frozen: %+v err=%v", name, node, err)
		}
	}
	if node, _ := r.NodeInfo("c"); node.Frozen {
		t.Fatal("uninvolved node is frozen")
	}
	info, _ := r.PartitionInfo("p")
	if info.State != impl.StateDualWrite || info.Source != "a" || info.Target != "b" ||
		info.PendingGeneration != 5 || info.Owner != "a" || info.Generation != 1 {
		t.Fatalf("unexpected dual-write partition: %+v", info)
	}
	stats := r.Stats()
	if stats.RebalancesBegun != 1 || stats.DualWritePartitions != 1 || stats.StablePartitions != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestBeginRebalanceRejectsNodeFrozenByOtherPartition(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustAddNode(t, r, "c")
	mustCreatePartition(t, r, "p1", "a")
	mustCreatePartition(t, r, "p2", "a")
	mustCreatePartition(t, r, "p3", "c")
	mustBegin(t, r, "p1", "b", 2)
	if err := r.BeginRebalance("p2", "c", 2); !errors.Is(err, impl.ErrNodeFrozen) {
		t.Fatalf("frozen source: got %v", err)
	}
	if err := r.BeginRebalance("p3", "b", 2); !errors.Is(err, impl.ErrNodeFrozen) {
		t.Fatalf("frozen target: got %v", err)
	}
	if err := r.RemoveNode("a"); !errors.Is(err, impl.ErrNodeBusy) {
		t.Fatalf("frozen node removal: got %v", err)
	}
	if err := r.RollbackRebalance("p1", 2); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	mustBegin(t, r, "p3", "b", 2)
	if err := r.CommitRebalance("p3", 2); err != nil {
		t.Fatalf("commit after unfreeze: %v", err)
	}
	if info, _ := r.PartitionInfo("p2"); info.State != impl.StateStable || info.Generation != 1 {
		t.Fatalf("uninvolved partition changed: %+v", info)
	}
}

func TestIssueTokenDuringDualWriteSourceOldTargetNew(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustAddNode(t, r, "c")
	mustCreatePartition(t, r, "p", "a")
	mustBegin(t, r, "p", "b", 2)
	mustIssueToken(t, r, "p", "a", 1, 10, 0)
	mustIssueToken(t, r, "p", "b", 2, 10, 0)
	if _, err := r.IssueToken("p", "a", 2, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("source new generation: got %v", err)
	}
	if _, err := r.IssueToken("p", "b", 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("target old generation: got %v", err)
	}
	if _, err := r.IssueToken("p", "c", 1, 10, 0); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("uninvolved old generation: got %v", err)
	}
	if _, err := r.IssueToken("p", "c", 2, 10, 0); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("uninvolved new generation: got %v", err)
	}
	if _, err := r.IssueToken("p", "b", 3, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("target future generation: got %v", err)
	}
	if got := r.Stats().ActiveTokens; got != 2 {
		t.Fatalf("active tokens=%d, want 2", got)
	}
}

func TestRollbackRestoreInterleavingKeepsOldTokensDead(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTokens = 2
	r := newTestRebalancer(t, cfg)
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	src := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	mustBegin(t, r, "p", "b", 2)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	mustAck(t, r, "p", src, 1, 0)
	mid, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot during dual write: %v", err)
	}
	if err := r.RollbackRebalance("p", 2); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	info, _ := r.PartitionInfo("p")
	if info.Owner != "a" || info.Generation != 2 || info.State != impl.StateStable {
		t.Fatalf("unexpected rollback result: %+v", info)
	}
	if err := r.ConfirmWrite("p", src, 2, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("source token survived rollback: %v", err)
	}
	if err := r.ConfirmWrite("p", dst, 2, 0); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("target token survived rollback: %v", err)
	}
	if got := r.Stats().ActiveTokens; got != 0 {
		t.Fatalf("active tokens after rollback=%d, want 0", got)
	}
	if err := r.Restore(mid); !errors.Is(err, impl.ErrInvalidSnapshot) {
		t.Fatalf("pre-rollback snapshot restored: %v", err)
	}
	info, _ = r.PartitionInfo("p")
	if info.Generation != 2 || info.State != impl.StateStable || info.PendingAcks != 0 {
		t.Fatalf("state changed after rejected stale restore: %+v", info)
	}
	if err := r.ConfirmWrite("p", src, 3, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old source token revived by rejected restore: %v", err)
	}
	t1 := mustIssueToken(t, r, "p", "a", 2, 100, 0)
	mustIssueToken(t, r, "p", "a", 2, 100, 0)
	if _, err := r.IssueToken("p", "a", 2, 10, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity after rollback: %v", err)
	}
	forward, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after rollback: %v", err)
	}
	if err := r.Restore(forward); err != nil {
		t.Fatalf("forward self restore: %v", err)
	}
	if got := r.Stats().ActiveTokens; got != 2 {
		t.Fatalf("active tokens after forward restore=%d, want 2", got)
	}
	if _, err := r.TokenInfo(src); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("stale token present after restore: %v", err)
	}
	if err := r.ConfirmWrite("p", src, 4, 0); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("stale token write after restore: %v", err)
	}
	if _, err := r.TokenInfo(dst); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("old target token present after restore: %v", err)
	}
	if _, err := r.IssueToken("p", "a", 2, 10, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity double-counted after restore: %v", err)
	}
	mustBegin(t, r, "p", "b", 3)
	mustAck(t, r, "p", t1, 2, 0)
}

func TestConfirmWriteRejectsUnknownExpiredRevokedAndMismatched(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustAddNode(t, r, "c")
	mustCreatePartition(t, r, "p", "a")
	mustCreatePartition(t, r, "q", "c")
	qt := mustIssueToken(t, r, "q", "c", 1, 10, 0)
	mustBegin(t, r, "p", "b", 2)
	mustIssueToken(t, r, "p", "a", 1, 10, 0)
	dst := mustIssueToken(t, r, "p", "b", 2, 10, 0)
	expiring := mustIssueToken(t, r, "p", "a", 1, 5, 0)
	if err := r.ConfirmWrite("p", 999, 1, 0); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("unknown token: got %v", err)
	}
	if err := r.ConfirmWrite("p", qt, 1, 0); !errors.Is(err, impl.ErrTokenMismatch) {
		t.Fatalf("cross-partition token: got %v", err)
	}
	if err := r.ConfirmWrite("p", expiring, 1, 5); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("expired at deadline: got %v", err)
	}
	if err := r.RevokeToken(dst); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if err := r.ConfirmWrite("p", dst, 1, 0); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("revoked token: got %v", err)
	}
	if err := r.RevokeToken(dst); !errors.Is(err, impl.ErrTokenRevoked) {
		t.Fatalf("double revoke: got %v", err)
	}
	if err := r.RevokeToken(999); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("revoke unknown: got %v", err)
	}
	if n := r.ExpireTokens(5); n != 1 {
		t.Fatalf("expired sweep=%d, want 1", n)
	}
	if err := r.ConfirmWrite("p", expiring, 1, 0); !errors.Is(err, impl.ErrTokenExpired) {
		t.Fatalf("swept token: got %v", err)
	}
}

func TestConfirmWriteRejectsDuplicateAckAndConfirmedSequence(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	mustBegin(t, r, "p", "b", 2)
	src := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	mustAck(t, r, "p", src, 1, 0)
	if err := r.ConfirmWrite("p", src, 1, 0); !errors.Is(err, impl.ErrDuplicateAck) {
		t.Fatalf("duplicate source ack: got %v", err)
	}
	mustAck(t, r, "p", dst, 1, 0)
	if err := r.ConfirmWrite("p", dst, 1, 0); !errors.Is(err, impl.ErrSeqAlreadyConfirmed) {
		t.Fatalf("ack after confirmation: got %v", err)
	}
	if err := r.ConfirmWrite("p", src, 1, 0); !errors.Is(err, impl.ErrSeqAlreadyConfirmed) {
		t.Fatalf("source ack after confirmation: got %v", err)
	}
	stats := r.Stats()
	if stats.Confirmations != 1 || stats.PendingAcks != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	mustAck(t, r, "p", src, 2, 0)
	if info, _ := r.PartitionInfo("p"); info.PendingAcks != 1 {
		t.Fatalf("pending acks=%d, want 1", info.PendingAcks)
	}
}

func TestConfirmWriteCompletesOnlyWhenBothSidesAck(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	mustBegin(t, r, "p", "b", 2)
	src := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	if err := r.ConfirmWrite("p", src, 0, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero sequence: got %v", err)
	}
	mustAck(t, r, "p", src, 5, 0)
	info, _ := r.PartitionInfo("p")
	if info.PendingAcks != 1 {
		t.Fatalf("pending acks=%d, want 1", info.PendingAcks)
	}
	stats := r.Stats()
	if stats.PendingAcks != 1 || stats.Confirmations != 0 {
		t.Fatalf("unexpected stats after one side: %+v", stats)
	}
	if err := r.CommitRebalance("p", 2); !errors.Is(err, impl.ErrPendingUnconfirmed) {
		t.Fatalf("commit with one side: got %v", err)
	}
	if info, _ := r.PartitionInfo("p"); info.State != impl.StateDualWrite {
		t.Fatalf("partition left dual-write early: %+v", info)
	}
	mustAck(t, r, "p", dst, 5, 0)
	info, _ = r.PartitionInfo("p")
	if info.PendingAcks != 0 {
		t.Fatalf("pending acks=%d, want 0", info.PendingAcks)
	}
	stats = r.Stats()
	if stats.PendingAcks != 0 || stats.Confirmations != 1 {
		t.Fatalf("unexpected stats after both sides: %+v", stats)
	}
	if info, _ := r.PartitionInfo("p"); info.State != impl.StateDualWrite || info.PendingAcks != 0 {
		t.Fatalf("partition info: %+v", info)
	}
	mustAck(t, r, "p", src, 6, 0)
	if info, _ := r.PartitionInfo("p"); info.PendingAcks != 1 {
		t.Fatalf("pending acks=%d, want 1 after new sequence", info.PendingAcks)
	}
}

func TestConfirmWritePendingCapacityExhausted(t *testing.T) {
	cfg := testConfig()
	cfg.MaxPending = 2
	r := newTestRebalancer(t, cfg)
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	mustBegin(t, r, "p", "b", 2)
	src := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	mustAck(t, r, "p", src, 1, 0)
	mustAck(t, r, "p", src, 2, 0)
	if err := r.ConfirmWrite("p", src, 3, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("pending capacity: got %v", err)
	}
	if info, _ := r.PartitionInfo("p"); info.PendingAcks != 2 {
		t.Fatalf("pending acks=%d, want 2", info.PendingAcks)
	}
	mustAck(t, r, "p", dst, 1, 0)
	if info, _ := r.PartitionInfo("p"); info.PendingAcks != 1 {
		t.Fatalf("pending acks=%d, want 1 after completion", info.PendingAcks)
	}
	mustAck(t, r, "p", src, 3, 0)
	if info, _ := r.PartitionInfo("p"); info.PendingAcks != 2 {
		t.Fatalf("pending acks=%d, want 2 after reuse", info.PendingAcks)
	}
	if got := r.Stats().Confirmations; got != 1 {
		t.Fatalf("confirmations=%d, want 1", got)
	}
	if err := r.RollbackRebalance("p", 2); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}

func TestCommitRejectsPendingWrongGenerationAndStableState(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	if err := r.CommitRebalance("p", 1); !errors.Is(err, impl.ErrNotRebalancing) {
		t.Fatalf("commit stable: got %v", err)
	}
	mustBegin(t, r, "p", "b", 2)
	src := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	mustAck(t, r, "p", src, 1, 0)
	if err := r.CommitRebalance("p", 3); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("commit wrong generation: got %v", err)
	}
	if err := r.CommitRebalance("p", 1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("commit old generation: got %v", err)
	}
	if err := r.CommitRebalance("p", 2); !errors.Is(err, impl.ErrPendingUnconfirmed) {
		t.Fatalf("commit pending: got %v", err)
	}
	info, _ := r.PartitionInfo("p")
	if info.State != impl.StateDualWrite || info.PendingAcks != 1 || info.Generation != 1 {
		t.Fatalf("state changed after rejections: %+v", info)
	}
	if node, _ := r.NodeInfo("a"); !node.Frozen {
		t.Fatal("source unfrozen after rejected commits")
	}
	if err := r.RollbackRebalance("p", 2); err != nil {
		t.Fatalf("rollback: %v", err)
	}
}

func TestCommitSwitchesOwnerAdvancesGenerationAndUnfreezes(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	mustBegin(t, r, "p", "b", 2)
	src := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	mustAck(t, r, "p", src, 1, 0)
	mustAck(t, r, "p", dst, 1, 0)
	mustAck(t, r, "p", src, 2, 0)
	mustAck(t, r, "p", dst, 2, 0)
	if err := r.CommitRebalance("p", 2); err != nil {
		t.Fatalf("commit: %v", err)
	}
	info, _ := r.PartitionInfo("p")
	if info.Owner != "b" || info.Generation != 2 || info.State != impl.StateStable ||
		info.Source != "" || info.Target != "" || info.PendingGeneration != 0 || info.PendingAcks != 0 {
		t.Fatalf("unexpected committed partition: %+v", info)
	}
	nodeA, _ := r.NodeInfo("a")
	nodeB, _ := r.NodeInfo("b")
	if nodeA.Owned != 0 || nodeA.Frozen || nodeB.Owned != 1 || nodeB.Frozen {
		t.Fatalf("node ownership after commit: a=%+v b=%+v", nodeA, nodeB)
	}
	stats := r.Stats()
	if stats.RebalancesBegun != 1 || stats.RebalancesCommitted != 1 || stats.RebalancesRolledBack != 0 ||
		stats.Confirmations != 2 || stats.StablePartitions != 1 || stats.DualWritePartitions != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if got := r.Stats().ActiveTokens; got != 1 {
		t.Fatalf("active tokens=%d, want 1", got)
	}
	mustIssueToken(t, r, "p", "b", 2, 10, 0)
	if got := r.Stats().ActiveTokens; got != 2 {
		t.Fatalf("active tokens=%d, want 2", got)
	}
	if _, err := r.IssueToken("p", "a", 2, 10, 0); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("old owner token: got %v", err)
	}
	if _, err := r.IssueToken("p", "b", 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation token: got %v", err)
	}
}

func TestRollbackRestoresOwnerClearsPendingAndUnfreezes(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	old := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	mustBegin(t, r, "p", "b", 2)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	mustAck(t, r, "p", old, 3, 0)
	if err := r.RollbackRebalance("p", 2); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	info, _ := r.PartitionInfo("p")
	if info.Owner != "a" || info.Generation != 2 || info.State != impl.StateStable ||
		info.Source != "" || info.Target != "" || info.PendingGeneration != 0 || info.PendingAcks != 0 {
		t.Fatalf("unexpected rolled-back partition: %+v", info)
	}
	for _, name := range []string{"a", "b"} {
		if node, _ := r.NodeInfo(name); node.Frozen {
			t.Fatalf("node %q still frozen after rollback", name)
		}
	}
	if node, _ := r.NodeInfo("a"); node.Owned != 1 {
		t.Fatalf("source ownership lost: %+v", node)
	}
	if err := r.ConfirmWrite("p", old, 4, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old source token after rollback: got %v", err)
	}
	if err := r.ConfirmWrite("p", dst, 3, 0); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("target token after rollback: got %v", err)
	}
	fresh := mustIssueToken(t, r, "p", "a", 2, 10, 0)
	if err := r.ConfirmWrite("p", fresh, 1, 0); !errors.Is(err, impl.ErrNotRebalancing) {
		t.Fatalf("new owner token in stable state: got %v", err)
	}
	stats := r.Stats()
	if stats.RebalancesBegun != 1 || stats.RebalancesRolledBack != 1 || stats.RebalancesCommitted != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestStaleTokenRejectedAfterCommit(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	old := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	mustBegin(t, r, "p", "b", 2)
	src := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	mustAck(t, r, "p", src, 1, 0)
	mustAck(t, r, "p", dst, 1, 0)
	if err := r.CommitRebalance("p", 2); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := r.ConfirmWrite("p", old, 2, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("stale token confirmation: got %v", err)
	}
	if tok, err := r.TokenInfo(old); err != nil || tok.Valid {
		t.Fatalf("stale token reported valid: %+v err=%v", tok, err)
	}
	if _, err := r.IssueToken("p", "a", 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old owner old generation: got %v", err)
	}
	if _, err := r.IssueToken("p", "b", 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("new owner old generation: got %v", err)
	}
	fresh := mustIssueToken(t, r, "p", "b", 2, 10, 0)
	if err := r.ConfirmWrite("p", fresh, 3, 0); !errors.Is(err, impl.ErrNotRebalancing) {
		t.Fatalf("fresh owner token: got %v", err)
	}
}

func TestRollbackBurnsGenerationAndRejectsOldEndpoints(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	mustBegin(t, r, "p", "b", 2)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	if err := r.RollbackRebalance("p", 2); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if info, _ := r.PartitionInfo("p"); info.Generation != 2 || info.Owner != "a" {
		t.Fatalf("rollback did not burn generation: %+v", info)
	}
	if err := r.BeginRebalance("p", "b", 2); !errors.Is(err, impl.ErrGenerationRegression) {
		t.Fatalf("reuse burned generation: got %v", err)
	}
	if _, err := r.IssueToken("p", "a", 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation token after rollback: got %v", err)
	}
	mustIssueToken(t, r, "p", "a", 2, 10, 0)
	if err := r.ConfirmWrite("p", dst, 1, 0); !errors.Is(err, impl.ErrNotOwner) {
		t.Fatalf("aborted target token: got %v", err)
	}
	mustBegin(t, r, "p", "b", 3)
	if err := r.ConfirmWrite("p", dst, 1, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old target token under new generation: got %v", err)
	}
	if err := r.RollbackRebalance("p", 3); err != nil {
		t.Fatalf("rollback gen3: %v", err)
	}
	stats := r.Stats()
	if stats.RebalancesBegun != 2 || stats.RebalancesRolledBack != 2 || stats.RebalancesCommitted != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestSnapshotRestoreRoundTripDuringDualWrite(t *testing.T) {
	r := newTestRebalancer(t, testConfig())
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	tp := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	mustCreatePartition(t, r, "q", "a")
	mustBegin(t, r, "q", "b", 2)
	qsrc := mustIssueToken(t, r, "q", "a", 1, 100, 0)
	qdst := mustIssueToken(t, r, "q", "b", 2, 100, 0)
	mustAck(t, r, "q", qsrc, 7, 0)
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	other := newTestRebalancer(t, testConfig())
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	nodeA, _ := other.NodeInfo("a")
	nodeB, _ := other.NodeInfo("b")
	if nodeA.Owned != 2 || !nodeA.Frozen || nodeB.Owned != 0 || !nodeB.Frozen {
		t.Fatalf("restored nodes: a=%+v b=%+v", nodeA, nodeB)
	}
	pinfo, _ := other.PartitionInfo("p")
	qinfo, _ := other.PartitionInfo("q")
	if pinfo.State != impl.StateStable || pinfo.Owner != "a" || pinfo.Generation != 1 {
		t.Fatalf("restored stable partition: %+v", pinfo)
	}
	if qinfo.State != impl.StateDualWrite || qinfo.Owner != "a" || qinfo.Source != "a" ||
		qinfo.Target != "b" || qinfo.PendingGeneration != 2 || qinfo.PendingAcks != 1 {
		t.Fatalf("restored dual partition: %+v", qinfo)
	}
	for _, id := range []uint64{tp, qsrc, qdst} {
		tok, err := other.TokenInfo(id)
		if err != nil || !tok.Valid {
			t.Fatalf("restored token %d: %+v err=%v", id, tok, err)
		}
	}
	mustAck(t, other, "q", qdst, 7, 0)
	if err := other.CommitRebalance("q", 2); err != nil {
		t.Fatalf("commit after restore: %v", err)
	}
	info, _ := other.PartitionInfo("q")
	if info.Owner != "b" || info.Generation != 2 {
		t.Fatalf("restored commit result: %+v", info)
	}
	stats := other.Stats()
	if stats.Nodes != 2 || stats.Partitions != 2 || stats.StablePartitions != 2 ||
		stats.DualWritePartitions != 0 || stats.ActiveTokens != 2 {
		t.Fatalf("restored stats: %+v", stats)
	}
	post, err := other.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after commit: %v", err)
	}
	fresh := newTestRebalancer(t, testConfig())
	if err := fresh.Restore(post); err != nil {
		t.Fatalf("restore committed snapshot: %v", err)
	}
	committed, _ := fresh.PartitionInfo("q")
	if committed.Owner != "b" || committed.Generation != 2 || committed.State != impl.StateStable {
		t.Fatalf("committed snapshot partition: %+v", committed)
	}
	if _, err := fresh.TokenInfo(qsrc); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("old source token survived committed restore: %v", err)
	}
	if err := fresh.ConfirmWrite("q", qsrc, 8, 0); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("old source token wrote after committed restore: %v", err)
	}
	if err := fresh.ConfirmWrite("q", qdst, 8, 0); !errors.Is(err, impl.ErrNotRebalancing) {
		t.Fatalf("new owner wrote in stable state: %v", err)
	}
	if _, err := fresh.IssueToken("q", "b", 1, 10, 0); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("old generation token after committed restore: %v", err)
	}
	mustIssueToken(t, fresh, "q", "b", 2, 10, 0)
	if got := fresh.Stats().ActiveTokens; got != 3 {
		t.Fatalf("active tokens after committed restore=%d, want 3", got)
	}
}

func TestRestoreRejectsCorruptSnapshotsWithoutAdvancingGeneration(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTokens = 2
	r := newTestRebalancer(t, cfg)
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	mustBegin(t, r, "p", "b", 2)
	src := mustIssueToken(t, r, "p", "a", 1, 100, 0)
	dst := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	mustAck(t, r, "p", src, 1, 0)
	mustAck(t, r, "p", dst, 1, 0)
	if err := r.CommitRebalance("p", 2); err != nil {
		t.Fatalf("commit: %v", err)
	}
	cur := mustIssueToken(t, r, "p", "b", 2, 100, 0)
	good, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	versionBad := decodeRawSnapshot(t, good)
	versionBad["version"] = float64(99)
	cfgBad := decodeRawSnapshot(t, good)
	cfgBad["config"].(map[string]interface{})["MaxNodes"] = float64(0)
	cases := [][]byte{
		nil,
		[]byte(""),
		[]byte("{"),
		encodeRawSnapshot(t, versionBad),
		encodeRawSnapshot(t, cfgBad),
	}
	for i, data := range cases {
		if err := r.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("case %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
	}
	info, err := r.PartitionInfo("p")
	if err != nil || info.Owner != "b" || info.Generation != 2 || info.State != impl.StateStable {
		t.Fatalf("generation advanced after failed restores: %+v err=%v", info, err)
	}
	if tokInfo, err := r.TokenInfo(src); err != nil || tokInfo.Valid {
		t.Fatalf("stale source token became valid: %+v err=%v", tokInfo, err)
	}
	for _, id := range []uint64{dst, cur} {
		if tokInfo, err := r.TokenInfo(id); err != nil || !tokInfo.Valid {
			t.Fatalf("live token %d changed after failed restores: %+v err=%v", id, tokInfo, err)
		}
	}
	stats := r.Stats()
	if stats.ActiveTokens != 2 || stats.RebalancesCommitted != 1 {
		t.Fatalf("stats changed after failed restores: %+v", stats)
	}
	if _, err := r.IssueToken("p", "b", 2, 10, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity leaked after failed restores: %v", err)
	}
	if err := r.Restore(good); err != nil {
		t.Fatalf("self restore of identical snapshot: %v", err)
	}
	if info, _ := r.PartitionInfo("p"); info.Generation != 2 || info.Owner != "b" {
		t.Fatalf("self restore regressed partition: %+v", info)
	}
	if got := r.Stats().ActiveTokens; got != 2 {
		t.Fatalf("active tokens after self restore=%d, want 2", got)
	}
}

func TestRestoreFailureKeepsRebalanceWatermarksAtomically(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTokens = 3
	r := newTestRebalancer(t, cfg)
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	mustIssueToken(t, r, "p", "a", 1, 100, 0)
	mustCreatePartition(t, r, "q", "a")
	qsrc := mustIssueToken(t, r, "q", "a", 1, 100, 0)
	pre, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot before rebalance: %v", err)
	}
	mustBegin(t, r, "q", "b", 2)
	qdst := mustIssueToken(t, r, "q", "b", 2, 100, 0)
	mustAck(t, r, "q", qsrc, 1, 0)
	good, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	base := decodeRawSnapshot(t, good)
	findDual := func(raw map[string]interface{}) map[string]interface{} {
		for _, entry := range raw["partitions"].([]interface{}) {
			pm := entry.(map[string]interface{})
			if pm["state"] == impl.StateDualWrite {
				return pm
			}
		}
		t.Fatal("dual partition not found in raw snapshot")
		return nil
	}
	tokenFor := func(raw map[string]interface{}, partition string) map[string]interface{} {
		for _, entry := range raw["tokens"].([]interface{}) {
			tm := entry.(map[string]interface{})
			if tm["partition"] == partition {
				return tm
			}
		}
		t.Fatalf("token for partition %q not found", partition)
		return nil
	}
	mutants := make([][]byte, 0, 7)
	{
		raw := cloneRawSnapshot(t, base)
		findDual(raw)["pending_generation"] = float64(1)
		mutants = append(mutants, encodeRawSnapshot(t, raw))
	}
	{
		raw := cloneRawSnapshot(t, base)
		pending := findDual(raw)["pending"].([]interface{})
		if len(pending) == 0 {
			t.Fatal("expected pending ack in snapshot")
		}
		pending[0].(map[string]interface{})["target"] = true
		mutants = append(mutants, encodeRawSnapshot(t, raw))
	}
	{
		raw := cloneRawSnapshot(t, base)
		tokenFor(raw, "p")["generation"] = float64(3)
		mutants = append(mutants, encodeRawSnapshot(t, raw))
	}
	{
		raw := cloneRawSnapshot(t, base)
		raw["nodes"] = append(raw["nodes"].([]interface{}), "a")
		mutants = append(mutants, encodeRawSnapshot(t, raw))
	}
	{
		raw := cloneRawSnapshot(t, base)
		findDual(raw)["target"] = "ghost"
		mutants = append(mutants, encodeRawSnapshot(t, raw))
	}
	mutants = append(mutants, pre)
	{
		raw := cloneRawSnapshot(t, base)
		raw["tokens"] = []interface{}{}
		raw["next_token_id"] = float64(1)
		mutants = append(mutants, encodeRawSnapshot(t, raw))
	}
	for i, data := range mutants {
		if err := r.Restore(data); !errors.Is(err, impl.ErrInvalidSnapshot) {
			t.Fatalf("mutant %d: expected ErrInvalidSnapshot, got %v", i, err)
		}
		qinfo, err := r.PartitionInfo("q")
		if err != nil || qinfo.State != impl.StateDualWrite || qinfo.Generation != 1 ||
			qinfo.PendingGeneration != 2 || qinfo.PendingAcks != 1 {
			t.Fatalf("mutant %d changed rebalance watermark: %+v err=%v", i, qinfo, err)
		}
		if got := r.Stats().ActiveTokens; got != 3 {
			t.Fatalf("mutant %d changed token capacity: active=%d", i, got)
		}
	}
	if _, err := r.IssueToken("p", "a", 1, 10, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity leaked after failed restores: %v", err)
	}
	if err := r.Restore(good); err != nil {
		t.Fatalf("self restore of identical snapshot: %v", err)
	}
	qinfo, _ := r.PartitionInfo("q")
	if qinfo.State != impl.StateDualWrite || qinfo.PendingGeneration != 2 || qinfo.PendingAcks != 1 {
		t.Fatalf("self restore lost in-flight rebalance: %+v", qinfo)
	}
	mustAck(t, r, "q", qdst, 1, 0)
	if err := r.CommitRebalance("q", 2); err != nil {
		t.Fatalf("commit after restore: %v", err)
	}
	if info, _ := r.PartitionInfo("q"); info.Owner != "b" || info.Generation != 2 {
		t.Fatalf("commit result after restore: %+v", info)
	}
}

func TestConcurrent128MixedRebalanceDualWriteRestoreExact(t *testing.T) {
	cfg := testConfig()
	cfg.MaxNodes = 3
	cfg.MaxPartitions = 2
	cfg.MaxTokens = 2
	cfg.MaxPending = 128
	r := newTestRebalancer(t, cfg)
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustAddNode(t, r, "c")
	mustCreatePartition(t, r, "p1", "a")
	mustCreatePartition(t, r, "p2", "a")
	stale, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot before rebalance: %v", err)
	}
	mustBegin(t, r, "p1", "b", 2)
	src := mustIssueToken(t, r, "p1", "a", 1, 1000, 0)
	dst := mustIssueToken(t, r, "p1", "b", 2, 1000, 0)
	mustAck(t, r, "p1", src, 1, 0)
	var beginOK, tokenOK, tokenOther, restoreOK, restoreOther, confirmErrs int64
	runWithinTimeout(t, func() {
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				var err error
				if i%2 == 0 {
					err = r.BeginRebalance("p2", "b", 2)
				} else {
					err = r.BeginRebalance("p1", "b", 3)
				}
				if err == nil {
					atomic.AddInt64(&beginOK, 1)
				}
			}(i)
		}
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				var err error
				switch i % 3 {
				case 0:
					_, err = r.IssueToken("p1", "a", 1, 10, 1)
				case 1:
					_, err = r.IssueToken("p1", "b", 2, 10, 1)
				default:
					_, err = r.IssueToken("p2", "a", 1, 10, 1)
				}
				if err == nil {
					atomic.AddInt64(&tokenOK, 1)
				} else if !errors.Is(err, impl.ErrCapacityExceeded) {
					atomic.AddInt64(&tokenOther, 1)
				}
			}(i)
		}
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := r.Restore(stale); err == nil {
					atomic.AddInt64(&restoreOK, 1)
				} else if !errors.Is(err, impl.ErrInvalidSnapshot) {
					atomic.AddInt64(&restoreOther, 1)
				}
			}()
		}
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if i == 0 {
					if err := r.ConfirmWrite("p1", dst, 1, 1); err != nil {
						atomic.AddInt64(&confirmErrs, 1)
					}
					return
				}
				seq := uint64(i + 1)
				if err := r.ConfirmWrite("p1", src, seq, 1); err != nil {
					atomic.AddInt64(&confirmErrs, 1)
					return
				}
				if err := r.ConfirmWrite("p1", dst, seq, 1); err != nil {
					atomic.AddInt64(&confirmErrs, 1)
				}
			}(i)
		}
		wg.Wait()
	})
	if beginOK != 0 || tokenOK != 0 || tokenOther != 0 || restoreOK != 0 || restoreOther != 0 || confirmErrs != 0 {
		t.Fatalf("beginOK=%d tokenOK=%d tokenOther=%d restoreOK=%d restoreOther=%d confirmErrs=%d",
			beginOK, tokenOK, tokenOther, restoreOK, restoreOther, confirmErrs)
	}
	info, _ := r.PartitionInfo("p1")
	if info.State != impl.StateDualWrite || info.Generation != 1 || info.PendingGeneration != 2 || info.PendingAcks != 0 {
		t.Fatalf("rebalance watermark changed: %+v", info)
	}
	if info, _ := r.PartitionInfo("p2"); info.State != impl.StateStable || info.Generation != 1 {
		t.Fatalf("loser partition changed: %+v", info)
	}
	stats := r.Stats()
	if stats.Confirmations != 32 || stats.ActiveTokens != 2 || stats.PendingAcks != 0 {
		t.Fatalf("unexpected mixed stats: %+v", stats)
	}
	if err := r.CommitRebalance("p1", 2); err != nil {
		t.Fatalf("commit p1: %v", err)
	}
	post, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after commit: %v", err)
	}
	fresh := newTestRebalancer(t, cfg)
	if err := fresh.Restore(post); err != nil {
		t.Fatalf("restore committed snapshot: %v", err)
	}
	p1, _ := fresh.PartitionInfo("p1")
	p2, _ := fresh.PartitionInfo("p2")
	if p1.Owner != "b" || p1.Generation != 2 || p1.State != impl.StateStable {
		t.Fatalf("restored winner: %+v", p1)
	}
	if p2.Owner != "a" || p2.Generation != 1 || p2.State != impl.StateStable {
		t.Fatalf("restored loser: %+v", p2)
	}
	if _, err := fresh.TokenInfo(src); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("old source token resurrected: %v", err)
	}
	if err := fresh.ConfirmWrite("p1", src, 33, 0); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("old source wrote after restore: %v", err)
	}
	mustIssueToken(t, fresh, "p1", "b", 2, 10, 0)
	if got := fresh.Stats().ActiveTokens; got != 2 {
		t.Fatalf("restored active tokens=%d, want 2", got)
	}
	if _, err := fresh.IssueToken("p1", "b", 2, 10, 0); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("restored capacity leaked: %v", err)
	}
}

func TestConcurrentDualWrite64GoroutinesRemainConsistent(t *testing.T) {
	cfg := testConfig()
	cfg.MaxTokens = 8
	cfg.MaxPending = 64
	r := newTestRebalancer(t, cfg)
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p", "a")
	mustBegin(t, r, "p", "b", 2)
	src := mustIssueToken(t, r, "p", "a", 1, 1000, 0)
	dst := mustIssueToken(t, r, "p", "b", 2, 1000, 0)
	errs := make(chan error, 128)
	runWithinTimeout(t, func() {
		var wg sync.WaitGroup
		for i := 0; i < 64; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				seq := uint64(i + 1)
				if err := r.ConfirmWrite("p", src, seq, 0); err != nil {
					errs <- err
					return
				}
				if err := r.ConfirmWrite("p", dst, seq, 0); err != nil {
					errs <- err
				}
			}(i)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 16; i++ {
				data, err := r.Snapshot()
				if err != nil {
					errs <- err
					return
				}
				fresh, err := impl.NewRebalancer(cfg)
				if err != nil {
					errs <- err
					return
				}
				if err := fresh.Restore(data); err != nil {
					errs <- err
					return
				}
			}
		}()
		wg.Wait()
	})
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent dual write failed: %v", err)
	}
	info, _ := r.PartitionInfo("p")
	if info.PendingAcks != 0 || info.State != impl.StateDualWrite {
		t.Fatalf("partition after confirmations: %+v", info)
	}
	stats := r.Stats()
	if stats.Confirmations != 64 || stats.PendingAcks != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if err := r.CommitRebalance("p", 2); err != nil {
		t.Fatalf("commit: %v", err)
	}
	info, _ = r.PartitionInfo("p")
	if info.Owner != "b" || info.Generation != 2 || info.State != impl.StateStable {
		t.Fatalf("committed partition: %+v", info)
	}
}

func TestTradeoffTrapExclusiveFreezeUnder128ConcurrentGenerations(t *testing.T) {
	cfg := testConfig()
	cfg.MaxNodes = 2
	cfg.MaxPartitions = 2
	cfg.MaxTokens = 2
	cfg.MaxPending = 64
	r := newTestRebalancer(t, cfg)
	mustAddNode(t, r, "a")
	mustAddNode(t, r, "b")
	mustCreatePartition(t, r, "p1", "a")
	mustCreatePartition(t, r, "p2", "a")
	stale, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot before rebalance: %v", err)
	}
	var success, staleSuccess, successGen int64
	runWithinTimeout(t, func() {
		var wg sync.WaitGroup
		for i := 0; i < 128; i++ {
			partition := "p1"
			gen := uint64(2)
			if i >= 64 {
				partition = "p2"
			}
			if i%2 == 1 {
				gen = 1
			}
			wg.Add(1)
			go func(partition string, gen uint64) {
				defer wg.Done()
				err := r.BeginRebalance(partition, "b", gen)
				if err == nil {
					atomic.AddInt64(&success, 1)
					if gen == 1 {
						atomic.AddInt64(&staleSuccess, 1)
					}
					atomic.StoreInt64(&successGen, int64(gen))
				}
			}(partition, gen)
		}
		wg.Wait()
	})
	if success != 1 || staleSuccess != 0 || successGen != 2 {
		t.Fatalf("success=%d staleSuccess=%d successGen=%d, want 1/0/2", success, staleSuccess, successGen)
	}
	winner, loser := "", ""
	for _, name := range []string{"p1", "p2"} {
		info, _ := r.PartitionInfo(name)
		if info.State == impl.StateDualWrite {
			winner = name
			if info.PendingGeneration != 2 {
				t.Fatalf("winner pending generation: %+v", info)
			}
		} else {
			loser = name
		}
	}
	if winner == "" || loser == "" {
		t.Fatalf("expected exactly one dual partition, winner=%q loser=%q", winner, loser)
	}
	src := mustIssueToken(t, r, winner, "a", 1, 100, 1)
	dst := mustIssueToken(t, r, winner, "b", 2, 100, 1)
	var capacityOK, capacityOther, confirmErrs, beginOK, restoreOK, restoreOther int64
	runWithinTimeout(t, func() {
		var wg sync.WaitGroup
		for i := 0; i < 64; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				var err error
				switch i % 3 {
				case 0:
					_, err = r.IssueToken(winner, "a", 1, 10, 1)
				case 1:
					_, err = r.IssueToken(winner, "b", 2, 10, 1)
				default:
					_, err = r.IssueToken(loser, "a", 1, 10, 1)
				}
				if err == nil {
					atomic.AddInt64(&capacityOK, 1)
				} else if !errors.Is(err, impl.ErrCapacityExceeded) {
					atomic.AddInt64(&capacityOther, 1)
				}
			}(i)
		}
		for i := 0; i < 64; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				seq := uint64(i + 1)
				if err := r.ConfirmWrite(winner, src, seq, 1); err != nil {
					atomic.AddInt64(&confirmErrs, 1)
					return
				}
				if err := r.ConfirmWrite(winner, dst, seq, 1); err != nil {
					atomic.AddInt64(&confirmErrs, 1)
				}
			}(i)
		}
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := r.BeginRebalance(loser, "b", 2); err == nil {
					atomic.AddInt64(&beginOK, 1)
				}
			}()
		}
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := r.Restore(stale); err == nil {
					atomic.AddInt64(&restoreOK, 1)
				} else if !errors.Is(err, impl.ErrInvalidSnapshot) {
					atomic.AddInt64(&restoreOther, 1)
				}
			}()
		}
		wg.Wait()
	})
	if capacityOK != 0 || capacityOther != 0 || confirmErrs != 0 || beginOK != 0 ||
		restoreOK != 0 || restoreOther != 0 {
		t.Fatalf("capacityOK=%d capacityOther=%d confirmErrs=%d beginOK=%d restoreOK=%d restoreOther=%d",
			capacityOK, capacityOther, confirmErrs, beginOK, restoreOK, restoreOther)
	}
	winInfo, _ := r.PartitionInfo(winner)
	if winInfo.State != impl.StateDualWrite || winInfo.Generation != 1 || winInfo.PendingGeneration != 2 {
		t.Fatalf("failed restores changed rebalance watermark: %+v", winInfo)
	}
	if got := r.Stats().ActiveTokens; got != 2 {
		t.Fatalf("failed restores changed capacity: active=%d, want 2", got)
	}
	if _, err := r.IssueToken(winner, "a", 1, 10, 1); !errors.Is(err, impl.ErrCapacityExceeded) {
		t.Fatalf("capacity leaked after failed restores: %v", err)
	}
	if err := r.CommitRebalance(winner, 2); err != nil {
		t.Fatalf("commit winner: %v", err)
	}
	win, _ := r.PartitionInfo(winner)
	lose, _ := r.PartitionInfo(loser)
	if win.Owner != "b" || win.Generation != 2 || win.State != impl.StateStable {
		t.Fatalf("winner after commit: %+v", win)
	}
	if lose.Owner != "a" || lose.Generation != 1 || lose.State != impl.StateStable {
		t.Fatalf("loser after commit: %+v", lose)
	}
	for _, name := range []string{"a", "b"} {
		if node, _ := r.NodeInfo(name); node.Frozen {
			t.Fatalf("node %q still frozen after commit", name)
		}
	}
	stats := r.Stats()
	if stats.RebalancesBegun != 1 || stats.RebalancesCommitted != 1 ||
		stats.RebalancesRolledBack != 0 || stats.Confirmations != 64 {
		t.Fatalf("unexpected final stats: %+v", stats)
	}
}
