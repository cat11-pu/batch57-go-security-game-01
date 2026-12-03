# batch57-go-safety-net-12 / nfs_sequence_gap_guard

模块路径：gsb/batch57-go-safety-net-12
包名：task
实现文件：nfs_sequence_gap_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-12 导入实现）

## 题面

机房里一组远端文件服务在压测十几分钟后集体失败：调用端发来的请求序号跳了一次，服务端把该槽位当成异常锁死，之后序号正确的请求也一律被拒，只能重启会话；重启后同类问题在另一组连接上复发，日志里看不出槽位为什么一直停在占用态。问题落在模块 `gsb/batch57-go-safety-net-12` 的文件 `nfs_sequence_gap_guard.go`，包名 `task`，核心类型 `NfsSequenceGapGuard`，负责多槽位的期望序号推进与缺口判定。

公开入口（签名与实现文件一致）：

NewNfsSequenceGapGuard(slotCount int) (*NfsSequenceGapGuard, error)
Expect(slot int) (uint32, error)
Advance(slot int, seq uint32) error
Classify(slot int, seq uint32) (Verdict, error)
Replay(slot int, seq uint32) error
LastCompleted(slot int) (uint32, bool)
SlotState(slot int) (SlotState, error)
ResetSlot(slot int) error
DestroySession() error
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`Verdict` 取值 Advance、Replay、Gap 三种；`SlotState` 取值 Idle、Busy、Done；`Snapshot` 保存槽位数量、各槽位期望值、完成值、完成帧号、重放缓存与销毁标记；`Stats{Slots, Advances, Replays, Gaps, StaleSequences, Resets, Destroyed}`。序号与槽位号都用整数表示，视图字段只读。

行为要求：

1. 槽位号从 0 开始，负数和越界报 ErrBadSlot；构造时槽位数量必须为正，否则同样报 ErrBadSlot。每个槽位初始期望序号为 1，Expect 返回当前期望值。
2. Advance 只接受恰好等于期望值的序号：成功推进后完成值记为序号，期望值加一，记录完成帧号并释放槽位占用。
3. 序号小于期望值时走重放判断：先查重放缓存，命中按重放处理，不改变任何状态并返回成功；缓存缺失报 ErrStaleSequence。
4. 序号大于期望值时返回 ErrGap，槽位状态、期望值与完成值都保持不变；缺口拒绝不占用槽位，也不污染重放缓存。
5. 缺口被拒后，正确的期望序号随后到达仍可正常推进；连续多次缺口拒绝不改变任何槽位状态，这是本次故障最核心的回归点。
6. Classify 只做判定，返回 Advance、Replay、Gap 三种结论之一，不改变状态；同一输入下判定结果与随后调用的 Advance 一致。
7. 槽位处于占用态时再次推进报 ErrSlotBusy；占用态只会来自恢复的进行中快照，ResetSlot 清空该槽位的占用标记、完成值与重放缓存，其他槽位不受影响。
8. DestroySession 清空全部槽位状态、完成值与重放缓存；销毁后 Expect、SlotState、LastCompleted 一律返回 ErrSessionClosed，不得返回销毁前的旧状态；重复销毁幂等。
9. 销毁后的快照请求返回 ErrSessionClosed，恢复也不能复活已销毁的会话；对已销毁会话的重置报 ErrSessionClosed。
10. 快照保存槽位数量、各槽位期望值、完成值、完成帧号、重放缓存与销毁标记；恢复后查询与计数一致，槽位数量不符或字段缺失报 ErrInvalidSnapshot，重复恢复幂等。
11. Stats 分别累计推进、重放、缺口、过期序号、重置与销毁次数，重复查询不改变计数；LastCompleted 对未完成槽位返回零值与 false。
12. 同一槽位的推进、重放、重置与销毁原子生效，不同槽位互不阻塞；并发下完成值不后退、期望值不跳变，缺口判定不出现半更新。

硬约束三类：同一槽位的状态变更原子生效、并发推进不得打乱期望值；缺口与重放的分支顺序固定，重放必须先查缓存再判缺口；快照恢复保留期望值、完成值、缓存与销毁标记，恢复幂等。

验收以 NfsSequenceGapGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
