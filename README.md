# batch57-go-safety-net-13 / nfs_slot_boundary

模块路径：gsb/batch57-go-safety-net-13
包名：task
实现文件：nfs_slot_boundary.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-13 导入实现）

## 题面

存储集群做了一次会话最高槽位下调，第二天挂载端成批报请求被丢弃：日志显示下调前正在执行的槽位直接从边界表里消失，回复也没有发出去；另有一次下调失败后，原最高值已经被改小，重连时挂载端按旧值申请的槽位全部被拒。代码在模块 `gsb/batch57-go-safety-net-13` 的文件 `nfs_slot_boundary.go`，包名 `task`，核心类型 `NfsSlotBoundary`，负责会话槽位边界、下调前置校验与审计记录。

对外入口（与实现文件保持一致）：

NewNfsSlotBoundary(maxSlots int) *NfsSlotBoundary
SetTargetHighest(n int) error
CommitTarget() error
Highest() int
TargetHighest() int
Begin(slot int) error
Complete(slot int) error
Drain(on bool) error
SlotState(slot int) (SlotState, error)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() BoundaryStats

需要维持的行为与边界：

1. 槽位编号范围为 1 到构造上限，越界或取零返回 ErrBadSlot；上限本身与 1 都算合法槽位；构造上限小于 1 时按非法参数处理，SlotState 查询越界编号同样返回 ErrBadSlot。
2. Begin 占用空闲槽位，重复占用返回 ErrSlotsBusy；Complete 释放占用，重复完成按幂等处理，不改变已用最大槽位；已用最大槽位指当前占用中的最大编号，全部空闲时按 0 计。
3. 目标值必须为正且不超过协议上限，非法目标返回 ErrInvalidTarget；上调一次只能到上限，不允许越级；目标值与当前最高相等时不产生变更，按幂等成功返回。
4. 下调提交要求全部槽位空闲，任一槽位占用返回 ErrSlotsBusy，Highest 与原目标值都不变，失败原因可查。
5. 下调目标不得低于当前已用最大槽位：恰好等于已用最大槽位允许，低一个槽位返回 ErrLowerBound；全部空闲时目标最低可以到 1。
6. 下调按一步完成：新上限之外的槽位必须已空闲且回复缓存已清空，否则整次下调拒绝，不留下部分收缩；回复缓存是否已清空同样进入快照。
7. 下调失败保持 TargetHighest 与 Highest 原值，失败原因可查；只有成功之后目标值才落到 Highest，提交失败时目标值回到当前最高值，不保留这次失败的目标。
8. 会话排空期间禁止下调，返回 ErrDraining；重复开启排空按幂等处理，结束排空后恢复可下调；排空只阻止下调，不阻止已占用槽位完成与释放。
9. 两次下调之间如果有新请求占用了高于下一次目标的槽位，第二次下调必须失败，且不回退已经生效的第一次下调，边界停在第一次的结果上。
10. 边界变更写审计：每次成功下调与每次被拒的尝试都留一条记录，含原值、目标、结果与原因，记录按发生顺序排列，同一次尝试只留一条，审计只增不减，快照包含审计。
11. 快照保存 Highest、TargetHighest、各槽占用状态、回复缓存清空标记与审计记录，恢复后 Begin 与 CommitTarget 的判定一致，非法快照返回 ErrInvalidSnapshot 且原状态不变；Stats 给出占用峰值、下调成功与失败计数，恢复后继续累加。

硬性约束：下调的前置校验与落地必须在同一临界区内原子完成，失败保持原值；判定只看调用瞬间的槽位占用，不允许先改后校；排空与下调互斥；边界、槽位占用与审计必须随快照完整往返。

验收以 NfsSlotBoundary 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
