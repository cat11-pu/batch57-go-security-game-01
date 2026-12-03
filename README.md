# batch57-go-safety-sys-12 / pidfd_exit_peek

模块路径：gsb/batch57-go-safety-sys-12
包名：task
实现文件：pidfd_exit_peek.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-12 导入实现）

## 题面

进程隔离组件在滚动升级时出现诡异现象：监控线程先窥视了一眼被隔离进程的退出状态，主流程随后正式收尸，却拿不到退出码，只能按未知状态处理，隔离进程的退出取证因此失真；同一个票据的两个副本还各自报出不同的退出码，退出码在两个持有者眼里对不上，排障时无法判断进程究竟以什么状态结束；重启容器后现象消失，换个节点又出现。问题落在模块 `gsb/batch57-go-safety-sys-12` 的文件 `pidfd_exit_peek.go`，包名 `task`，核心类型 `PidfdExitPeek`，负责退出票据的窥视与收尸。

公开入口（签名与实现文件一致）：

NewPidfdExitPeek() *PidfdExitPeek
Open(pid int) error
MarkExited(pid, code int) error
Peek(pid int) (ExitInfo, bool, error)
Reap(pid int) (ExitInfo, error)
Dup(pid int, copyName string) error
CloseCopy(pid int, copyName string) error
Status(pid int) (SlipStatus, bool)
Copies(pid int) int
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`ExitInfo{Pid, Code, Seq}`；`SlipStatus` 取值 Waiting、Exited、Reaped；`Snapshot` 保存票据、退出记录、副本表、窥视计数与退出序号；`Stats{Slips, Active, Exited, Reaped, Peeks, Copies}`。pid 与退出码都用整数表示，视图字段只读。

行为要求：

1. Open 登记票据，pid 必须为正，否则报 ErrInvalidPid；重复 Open 同一 pid 幂等，不新建票据，也不重置已有状态。
2. 未登记 pid 的 Status 返回零值与 false；Peek、Reap、Dup、CloseCopy 对未知票据报 ErrSlipNotFound。
3. MarkExited 写入一条退出记录并把票据置为可收，退出序号按登记顺序单调递增；未知 pid 报 ErrSlipNotFound，重复标记幂等且先到的退出码为准，后续不同退出码不得覆盖。
4. 未就绪时 Peek 返回 ErrNotExited，票据仍为待收，且不得创建空退出记录；Status 在窥视前后都保持待收，不能出现已窥视但无记录的中间态。
5. Peek 只读，不消费退出记录，不改变活动计数，也不推进票据状态；连续多次 Peek 返回同一退出码与序号。
6. 首次 Reap 返回完整退出信息并把票据置为已收，活动计数减一；再次 Reap 报 ErrAlreadyReaped，任何副本都一样。
7. 同一票据的全部副本共享一份退出记录：任一副本收尸后，其余副本窥视返回 ErrAlreadyReaped，而不是旧退出码；收尸前各副本看到的退出码完全一致。
8. Dup 增加副本名，空名或已存在的名字报 ErrCopyUnknown；Copies 返回副本数量，关闭最后一个副本后票据与退出记录仍然保留。
9. CloseCopy 只移除副本登记，未知副本报 ErrCopyUnknown；关闭副本不改变票据状态、退出记录与活动计数，重复关闭幂等。
10. 快照保存票据、退出记录、副本表、窥视计数与退出序号；恢复时副本表引用了未知票据或字段缺失报 ErrInvalidSnapshot，恢复幂等且不重置窥视计数。
11. 同一票据的窥视、收尸、加副本与关副本原子生效，收尸在并发下只成功一次，其余调用返回 ErrAlreadyReaped；Stats 分项累计窥视、收尸与拒绝次数，重复查询不改变计数。

硬约束三类：窥视与收尸互斥且原子，同一票据的收尸只允许发生一次；窥视幂等、不消费记录，收尸顺序按退出序号单调；快照恢复保留票据、记录、副本与窥视计数，恢复幂等。

验收以 PidfdExitPeek 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
