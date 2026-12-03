# batch57-go-safety-sys-10 / landlock_scope_seal

模块路径：gsb/batch57-go-safety-sys-10
包名：task
实现文件：landlock_scope_seal.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-10 导入实现）

## 题面

沙箱节点重启之后，先前已经封印的作用域层又变回未约束状态，跨域信号随手就能发出去；把一份旧快照灌回去，层序看着一样，实际域却更宽，隔离形同虚设。监控里还能看到同一节点的域指纹在重启前后对不上，拒绝记录只剩一半。问题落在模块 `gsb/batch57-go-safety-sys-10` 的文件 `landlock_scope_seal.go`，包名 `task`，核心类型 `SealedScopeOrder`，负责进程作用域层的追加、封印、重建与快照。

公开入口（签名与实现文件一致）：

NewSealedScopeOrder() *SealedScopeOrder
AppendLayer(pid int, layer ScopeLayer) error
Seal(pid int) error
Rebuild(pid int, layers []ScopeLayer) (DomainView, error)
SendSignal(from, to int, sig int) (Verdict, error)
DomainOf(pid int) (DomainView, error)
CheckPair(from, to int) (bool, string)
LayerOrder(pid int) []string
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
AuditEvents() []AuditEvent
Stats() Stats

视图：`ScopeLayer{Name, Kind, Scope, Digest}`；`DomainView{PID, Layers, Digest, Sealed}`；`Verdict{Allowed, Reason}`；`AuditEvent{Process, Digest, Reason}`；`Stats{Processes, Sealed, Layers, Denials}`。包内定义的错误码都按失败关闭处理，错误值可直接比较。

行为要求：

1. 进程必须先登记，未登记进程的追加、封印、重建与查询一律报 ErrProcessNotFound；登记只接受正整数进程号，非法进程号同样报 ErrProcessNotFound，同一进程重复登记幂等，不重置已有层。
2. 追加层只允许在未封印时进行，层名与内容摘要一起进入层序；同名同摘要重复追加幂等，同名不同摘要报 ErrLayerOrder。
3. 封印一经执行不可撤销；封印标记与域指纹一起固化，后续查询只读；重复封印幂等；封印后任何追加都报 ErrAlreadySealed，层序与域指纹不再变化。
4. 重建必须带上封印层，缺层报 ErrSealRequired；重建结果只能与封印域同等或更严，出现更宽的域报 ErrWidenNotAllowed。
5. 重建从封印层逐层比对层名、层序与摘要，层序错乱报 ErrLayerOrder，摘要不符报 ErrScopeDenied。
6. 发送信号要求收发双方都已登记，且发送方域不得宽于接收方域；越域或方向不合规报 ErrScopeDenied，并记录拒绝原因。
7. 校验成对关系返回是否允许与原因文本；允许时原因为空，拒绝时原因要能区分缺进程、越域与层序不符。
8. 查询域与层序只读，返回副本；层序按追加顺序返回，封印后不再重排；未封印进程的域标记为未封印，已封印进程返回封印时的域指纹。
9. 快照保存每个进程的层、封印状态、层序与域指纹；传入损坏或版本不符的快照报 ErrInvalidSnapshot，重复恢复幂等。
10. 恢复快照时先比层序：层序不同报 ErrLayerOrder；层序相同但域更宽必须报 ErrWidenNotAllowed，不能因为层序相同就放行。
11. 封印后进程重启走重建路径，重建出的域指纹必须与原进程封印时一致，不一致按失败关闭处理。
12. 每次拒绝都写一条审计事件，包含进程、域指纹与拒绝原因；审计事件只追加不修改，查询按产生顺序返回；并发追加、封印与恢复按进程串行，状态不可半更新。

硬约束三类：封印不可撤销，追加、封印与恢复对同一进程原子生效；快照只能恢复到同等或更严的域并保存层序；重复追加、封印与恢复一律幂等，旧状态不得覆盖新状态。

验收以 SealedScopeOrder 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
