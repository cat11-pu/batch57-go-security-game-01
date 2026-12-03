# batch57-go-safety-vuln-10 / advisory_graph_snapshot

模块路径：gsb/batch57-go-safety-vuln-10
包名：task
实现文件：advisory_graph_snapshot.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-10 导入实现）

## 题面

安全公告库做了一次快照迁移，恢复之后撤回与替代的先后顺序反了，已经被撤回的条目又顶替了别人；还有一次快照中间少了事件，恢复照样成功，引用计数全对不上。值班同事只能手工比对旧图，审计里只剩最后一条重放记录，无法还原中间步骤。问题落在模块 `gsb/batch57-go-safety-vuln-10` 的文件 `advisory_graph_snapshot.go`，包名 `task`，核心类型 `AdvisoryGraphSnapshot`，负责公告状态图的快照采集、按序号重放与恢复。

公开入口（签名与实现文件一致）：

NewAdvisoryGraphSnapshot() *AdvisoryGraphSnapshot
AddAdvisory(id, title string) error
Supersede(oldID, newID string) error
Withdraw(id string) error
MergeAlias(a, b string) error
Snapshot() (Snapshot, error)
Restore(Snapshot) error
Replay(events []Event) error
EventSeq() int
Freeze() error 与 Unfreeze() error
Validate(Snapshot) error
Nodes() []Node
Edges() []Edge
Events() []Event
Stats() Stats

视图：`Node{ID, Title, Withdrawn, SupersededBy}`；`Edge{From, To, Kind}`；`Event{Seq, Kind, Target}`；`Stats{Nodes, Edges, Aliases, Events, Restored}`。事件序号从一递增，零表示还没有事件；所有查询返回切片副本，调用方修改不影响内部状态。

行为要求：

1. 新增公告生成节点并追加一条带序号的事件；重复新增同一编号幂等，事件序号不前进。
2. 替代要求新旧节点都存在且旧节点未被撤回；已撤回节点再被替代报 ErrAdvisoryNotFound，边与标记同时写入；同一对节点的重复替代幂等。
3. 撤回节点后它不再能被替代，重复撤回幂等；未知节点报 ErrAdvisoryNotFound，撤回不改动已有边。
4. 别名合并按并查集处理，两个别名重复合并幂等，事件只记一次；合并后查询、边与节点都按代表元归一。
5. 冻结期间所有写操作报 ErrFrozen，重复冻结幂等；解冻后才能继续写入，冻结不影响只读查询，也不改变事件序号。
6. 快照采集节点、替代边、别名并查集与事件序号，采集与写入互斥；已有恢复在进行时再发起恢复报 ErrRestoreBusy。
7. 恢复先校验快照结构，损坏报 ErrSnapshotCorrupt，版本或字段不符报 ErrInvalidSnapshot。
8. 恢复必须按事件序号重放，不能只灌终态；序号出现缺口报 ErrEventGap，序号倒退或乱序报 ErrEventOrder。
9. 快照落在撤回与替代之间时，恢复后必须先应用撤回再应用替代，顺序与采集时一致，不能只留下最后状态。
10. 恢复完成后重新计算引用：节点的被替代标记、别名代表元与边集合都要与快照终态一致，事件水位与快照序号一致，重复恢复幂等。
11. 重放接口只接受从当前水位开始的连续事件，缺口与乱序分别报 ErrEventGap 与 ErrEventOrder；重放不改变已提交的旧事件。
12. 每次冻结、恢复与拒绝写审计事件，包含事件序号与原因；审计事件只追加不修改；快照、恢复与写入对同一状态原子生效。

硬约束三类：快照与写入互斥，恢复期间不接收新写入；恢复按事件序号重放，序号必须连续单调；恢复结果确定，重复恢复与重复重放幂等。

 并发、恢复与重复提交的行为需要保持确定。 并发、恢复与重复提交的行为需要保持确定。验收以 AdvisoryGraphSnapshot 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
