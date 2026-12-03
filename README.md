# batch57-go-safety-sys-03 / cgroup_delegation_kill

模块路径：gsb/batch57-go-safety-sys-03
包名：task
实现文件：cgroup_delegation_kill.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-03 导入实现）

## 题面

整棵委派子树宣布停止后，回收侧仍在子组里看到活动任务，却已经把该子树记为停稳并释放了资源；另一次，祖先节点的终结标记把兄弟子树的计数一起清零，兄弟仍在运行的任务被当成已退出。终结只落在部分节点上，回收提前宣布完成。待改模块是 `gsb/batch57-go-safety-sys-03`，实现文件 `cgroup_delegation_kill.go`，包名 `task`，核心类型 `DelegationTerminationMark`，负责委派子树的节点登记、任务挂载、整树终结与进度快照。

公开入口（签名自洽即可，命名与下面一致）：

NewDelegationTerminationMark() *DelegationTerminationMark
AddNode(path, parent string) error
AttachTask(path, task string) error
DetachTask(path, task string) error
Kill(path string) (KillReport, error)
Status(path string) (NodeStatus, bool)
Remaining(path string) (int, bool)
GetNode(path string) (NodeView, error)
Siblings(path string) []string
Snapshot() (Snapshot, error)
Restore(state Snapshot) error
Stats() Stats

行为与边界：

1. AddNode 登记节点路径与父路径，父路径为空表示挂在根下；路径为空、格式非法或父节点不存在分别返回 ErrInvalidPath 与 ErrNodeNotFound；同一路径重复登记幂等，不改变已有父子关系与计数。
2. AttachTask 只接受已登记且未终结的节点，任务标识在同一节点内唯一；重复挂入同一任务返回 ErrTaskExists，终结中的节点拒绝新任务并返回 ErrTerminating。
3. DetachTask 移除已挂入任务，并让该节点及其全部祖先的活动计数同步减少；任务不存在返回 ErrTaskNotFound，重复退出不重复扣减；终结中的节点允许已挂入任务正常退出。
4. Kill 对目标节点及其全部后代整体打上终结标记，再逐节点收敛；返回剩余活动节点数与各节点状态，子组仍有任务时目标状态为终结中。
5. 节点只有在自身与全部后代的活动任务都归零时才转为已终结；最后一个任务退出时必须把整棵树推进到已终结，不能停在终结中，这是第一条容易看漏的边界。
6. 终结中拒绝新任务挂入，但已挂入任务仍允许退出，两条规则同时成立，这是第二条容易看漏的边界。
7. 祖先终结不影响兄弟子树：兄弟的节点状态、活动计数与任务集合保持原样；Siblings 只返回同父的其他节点，不跨层展开。
8. 对已终结节点再次 Kill 幂等，剩余活动节点数不变，也不重复扣减；对不存在节点返回 ErrNodeNotFound，对未运行节点返回 ErrNotRunning。
9. Remaining 返回目标子树的剩余活动任务总数，未知路径返回零与假；GetNode 给出路径、父级、自身计数、子树计数、状态与是否处于终结中。
10. 快照保存节点树、父子边、各节点任务集合、终结标记与活动计数；恢复时终结进度与计数不符、计数为负或已终结节点仍有任务，返回 ErrInvalidSnapshot 且现有状态不变。
11. 恢复后的 Status、Remaining 与再次 Kill 的结果必须能从快照复算，与导出前逐项一致；终结标记与任务集合不能出现一半新一半旧。
12. 挂入、退出、终结与快照之间必须原子：整树标记一次生效，一次查询看到同一时刻的计数；并发退出时计数不丢，整树只在全部归零那一刻推进。

硬约束集中在四类：终结标记整树原子生效；终结完成要求全部后代归零；重复终结幂等且不翻倍计数；快照恢复保留终结进度与活动计数。

验收以 DelegationTerminationMark 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
