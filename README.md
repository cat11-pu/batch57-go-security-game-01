# batch57-go-safety-sys-07 / landlock_ns_signal

模块路径：gsb/batch57-go-safety-sys-07
包名：task
实现文件：landlock_ns_signal.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-07 导入实现）

## 题面

沙箱里一个子命名空间的 init 被同域进程直接发信号杀掉，整组进程连带终止；另一些跨命名空间的普通进程只是发个普通信号，却被一律拒绝；恢复现场后命名空间树少了一层父级，同一个进程号在父子命名空间各有一个，查出来的所属命名空间张冠李戴；越权统计里还混进了连带终结的条数，数字虚高；同一份快照换台机器恢复，进程归属与连带记录又对不上。范围在模块 `gsb/batch57-go-safety-sys-07` 的文件 `landlock_ns_signal.go`，包名 `task`，核心类型 `NamespaceSignalScope`，负责登记命名空间与进程、维护域链与限制层、判定信号能否投递并记录连带终结。

需要落地的公开入口：

NewNamespaceSignalScope() *NamespaceSignalScope
AddNamespace(ns, parent string) error
CreateProcess(pid int, ns string, parent int) error
Restrict(pid int, layers []ScopeLayer) error
SendSignal(from, to, sig int, tick int64) (Verdict, error)
MarkInit(pid int) error
NamespaceOf(pid int) (string, bool)
CheckPair(from, to int) (bool, string)
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() SignalStats

行为与边界：

1. 命名空间按父子登记，根命名空间无父且必须先登记；重名报已存在，父级不存在整笔拒绝，登记成功不改动已有层级。
2. 同一进程号在不同命名空间是两个进程，查找与判定都带命名空间标识，不串号；按号查找只返回第一个匹配的命名空间标识。
3. 进程登记记录所属命名空间与父进程；父进程为零表示无父，命名空间不存在或父进程不存在整笔拒绝，重复登记报已存在。
4. 判定先看域再看层级：同域且目标不是 init 直接允许，域不同报范围拒绝，信号值非正整笔拒绝。
5. 子命名空间的 init 只接受祖先命名空间且同域链的发送方；兄弟命名空间发来即使同域也按 init 保护拒绝。
6. 祖先命名空间同域链向子命名空间 init 发信号允许，并记一次放行；该放行信号使 init 退出并触发整组终结，放行与拒绝分开计数。
7. 跨命名空间普通进程之间只允许祖先向子方向，子向祖先报命名空间不符，同层兄弟之间同样按不符拒绝。
8. init 退出触发整组终结，组内每个进程各生成一条连带记录，含 init 自身，顺序按进程号升序，数量与组内进程数一致。
9. 连带终结不计入越界拒绝计数，单独成一类；越权拒绝也不产生连带记录。
10. 越权发送不改进程状态、不改变 init 标记，只记拒绝计数；被拒绝的目标仍保持原状态。
11. 限制层只增不减，重复登记同一层不重复计数；层为空或含未知层整笔拒绝且不改已有层，层顺序按登记顺序保留。
12. 快照保住命名空间树、进程归属、init 标记、域链与连带记录；恢复时父级缺失或进程归属未知报无效快照，恢复后域链与 init 标记须与快照一致。

硬约束：init 只接受祖先命名空间的信号；跨命名空间按层级判定；连带终结逐目标记录；快照完整恢复命名空间树；单次判定原子完成，读不到半更新状态。

验收以 NamespaceSignalScope 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
