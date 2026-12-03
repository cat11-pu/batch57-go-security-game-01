# batch57-go-safety-sys-15 / pidfd_ns_init_exit

模块路径：gsb/batch57-go-safety-sys-15
包名：task
实现文件：pidfd_ns_init_exit.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-15 导入实现）

## 题面

容器运行环境做隔离演练时，一组进程在 pid 命名空间的 init 退出后没有按预期收尾：父进程先收到了孙进程的退出记录，直接子进程反而排在后面；同一层两个子进程几乎同时退出时，交付顺序每次都不一样。还有几处对不上：init 收走整组记录以后，待收列表仍然挂着标识；同一份记录被两个进程各收了一次；从快照恢复之后，记录顺序又乱回创建顺序。问题集中在模块 gsb/batch57-go-safety-sys-15 的文件 pidfd_ns_init_exit.go，包名 task，核心类型 PidfdNsInitExit，职责是维护命名空间层级、在 init 退出时生成连带终结集、按层级排序并统一交付退出记录。

对外入口（与实现文件保持一致）：

NewPidfdNsInitExit() *PidfdNsInitExit
AddNamespace(ns, parent string) error
AddProcess(pid int, ns string, parent int) error
MarkInit(pid int) error
ExitInit(pid int) (CascadeReport, error)
Reap(pid int, reaper int) (ExitInfo, error)
Pending(ns string) []int
Status(pid int) (SlipStatus, bool)
Order(ns string) []int
Snapshot() Snapshot
Restore(s Snapshot) error
Stats() Stats

需要维持的行为与边界：

1. 命名空间按名称唯一登记，可以挂在已登记的父命名空间下形成层级；重复登记被拒绝且原层级不变，父命名空间不存在返回 ErrNamespaceNotFound。
2. 进程按进程号登记，必须属于已登记的命名空间，否则返回 ErrNamespaceNotFound；同一进程号重复登记被拒绝，原记录与父进程关系保持不变。
3. 每个命名空间只能有一个 init，标记对象未登记返回 ErrProcessNotFound；同一命名空间第二次标记 init 返回 ErrNotInit，原 init 保留。
4. ExitInit 只能由该命名空间的 init 自己触发，其他进程调用返回 ErrNotInit；触发成功后整棵子树进入终结中，记录随之生成。
5. 连带终结集按命名空间层级生成，记录按层级从深到浅排列，同层按进程号升序；排序在生成时一次定死，不随退出到达顺序变化。
6. 同一层多个子进程的记录按进程号升序交付，不按到达顺序；到达顺序只影响记录生成的时刻，不影响交付次序。
7. 收尸时父进程只能收自己的直接子进程，收其他进程返回 ErrNotDirectChild 并写一条审计事件；越权收尸不改变任何票据状态。
8. init 票据统一收走整组连带记录；其他进程不能收连带记录，同样返回 ErrNotDirectChild；被统一收走之后，该命名空间的待收列表为空。
9. 已经退出但还没被取走的记录，在 init 统一收走之前仍可查询到一次状态；被收走之后状态显示为已收，再查不再返回待收。
10. 同一进程重复收尸返回 ErrAlreadyReaped，退出码保持第一次记录的值，后续收尸不得改写。
11. 收尸顺序不改变退出码；退出码只来自进程自身退出时的记录，排序与交付只调整先后。
12. 快照保存终结集、收尸顺序与票据状态；恢复时顺序与层级不符返回 ErrInvalidSnapshot，现场不变；恢复后的待收列表与顺序列表必须和中断前一致。

硬性约束按四类处理：连带终结集的生成与票据状态变更必须在同一临界区内完成，要么整组进入可收、要么一步都不生效；快照必须带回终结集、顺序与票据状态，坏数据不得写入；排序与交付顺序完全确定，同一层级结构重复执行得到同样的序列；重复收尸幂等，已收记录不再变化。第 6、9 条按上述口径处理。

验收以 PidfdNsInitExit 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
