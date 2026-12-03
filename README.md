# batch57-go-safety-sys-08 / landlock_signal_broadcast

模块路径：gsb/batch57-go-safety-sys-08
包名：task
实现文件：landlock_signal_broadcast.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-08 导入实现）

## 题面

容器里的一次广播操作最近只送达了一半：被作用域挡住的目标没有回执，调用方看到整体成功就把操作收了尾，另一侧却始终没有收到；同一个编号再广播一次，又产生一份新的裁决，前后计数对不上。维护人员还发现，已经退出的目标被计进了已拒绝，排查时以为策略过严。请在本工程的 gsb/batch57-go-safety-sys-08 模块中修复信号广播的裁决与回执，文件名 landlock_signal_broadcast.go，类型 BroadcastSignalScope，核心对象是信号域与广播裁决集。

广播在投递前先对全部目标做一次整批作用域判定，形成裁决集，再按裁决逐项投递；回执必须区分已投递、已拒绝与目标已退出三类，三类之和等于目标数。信号编号一经使用即固定，重复广播同一编号返回同一份裁决集。部分目标被拒不影响其它目标，但已投递的部分不因后续失败而撤销。快照保存编号、裁决集与投递计数。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewBroadcastSignalScope() *BroadcastSignalScope
- func (s *BroadcastSignalScope) CreateProcess(pid int, domain string) error
- func (s *BroadcastSignalScope) Restrict(pid int, layers []ScopeLayer) error
- func (s *BroadcastSignalScope) Broadcast(from int, targets []int, sig int, batch uint64) (BroadcastReport, error)
- func (s *BroadcastSignalScope) Collect(batch uint64) (BroadcastReport, error)
- func (s *BroadcastSignalScope) CheckTarget(from, to int) (bool, string)
- func (s *BroadcastSignalScope) RemoveProcess(pid int) error
- func (s *BroadcastSignalScope) Pending(batch uint64) (int, bool)
- func (s *BroadcastSignalScope) Snapshot() ([]byte, error)
- func (s *BroadcastSignalScope) Restore(data []byte) error
- func (s *BroadcastSignalScope) Stats() BroadcastStats

行为与边界要求：
1. 发送方或目标未登记返回 ErrProcessNotFound；目标标识非法时整次广播拒绝，不产生任何投递。
2. 先整批判定再投递：任意目标被作用域拒绝时给出对应的拒绝项，其它目标照常按裁决投递，不因一个拒绝而中止全部。
3. 回执逐项给出三类结果，已投递、已拒绝、已退出计数之和必须等于目标数；三类计数齐全，调用方才能判断是否全部送达。
4. 目标在广播开始后退出时按已退出回执计数，不并入已拒绝，也不从目标数中扣除，回执里要能查到该目标。
5. 部分目标投递失败不撤销已投递目标：已送达的保持送达状态，只补齐其余目标的回执，不做整体回退。
6. 同一编号重复广播返回首次的裁决集，不重复投递、不新增回执，Pending 与计数保持首次结果。
7. 已使用的编号换一组目标再广播返回 ErrBatchExists，原裁决集不被覆盖；未知编号查询返回未使用标记。
8. 裁决与投递顺序一致：回执按目标给出的顺序排列，同一编号从任何读取入口得到的顺序相同。
9. Pending 返回该编号尚未投递的目标数；编号未使用或已全部投递时给出明确标记，不返回含混的零。
10. 并发广播不同编号互不阻塞，同一编号的并发广播只有一个生效，其余按重复编号处理并得到同一裁决集；计数原子累加，不出现半份回执。
11. 快照保存编号、裁决集和投递计数；恢复时裁决集与计数不符返回 ErrInvalidSnapshot 且现场不变；恢复后 Collect、Pending 与 Stats 与导出前一致。

验收以 BroadcastSignalScope 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
