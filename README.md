# batch57-go-safety-sys-13 / pidfd_signal_state

模块路径：gsb/batch57-go-safety-sys-13
包名：task
实现文件：pidfd_signal_state.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-13 导入实现）

## 题面

容器里负责转发信号的组件最近连续出错：目标进程其实已经退出、只是还没收尸，向它发信号却被当成投递失败记了一笔错误；更严重的是，旧票据早就收尸了，向它发信号却返回成功，调用方以为信号已经送达，后续清理全被跳过。排查发现，投递裁决只看目标是否登记，没有按票据状态区分，也没有保留逐次投递记录。问题落在模块 `gsb/batch57-go-safety-sys-13`，文件名 `pidfd_signal_state.go`，核心类型 `PidfdSignalState`，围绕收尸票据与信号投递记录工作。

票据从活动走到已退出未收尸，再走到已收尸；每次投递先进入待裁决，再落到已投递或已退出，已收尸的票据不允许再投。跨用户命名空间的请求要按登记属主的命名空间校验，越权请求拒绝并留痕。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewPidfdSignalState() *PidfdSignalState
- func (s *PidfdSignalState) Open(pid, uid int, ns string) error
- func (s *PidfdSignalState) MarkExited(pid, code int) error
- func (s *PidfdSignalState) Reap(pid int) error
- func (s *PidfdSignalState) Send(pid, sig int, group bool, uid int, ns string) (Delivery, error)
- func (s *PidfdSignalState) Deliveries(pid int) []Delivery
- func (s *PidfdSignalState) Status(pid int) (SlipStatus, bool)
- func (s *PidfdSignalState) CheckOwner(pid, uid int, ns string) error
- func (s *PidfdSignalState) Pending(pid int) (int, bool)
- func (s *PidfdSignalState) AuditEvents() []AuditEvent
- func (s *PidfdSignalState) Snapshot() (Snapshot, error)
- func (s *PidfdSignalState) Restore(Snapshot) error
- func (s *PidfdSignalState) Stats() Stats

行为与边界要求：
1. 登记要求进程号为正；同一进程用相同属主重复登记幂等，原有票据状态不变；同一进程换属主登记返回 ErrOwnerMismatch 或 ErrNamespaceMismatch，状态保持原样。
2. 未登记进程的退出标记、收尸、投递与状态查询返回 ErrSlipNotFound；状态查询同时返回 false。
3. 属主核对逐项进行：命名空间不符返回 ErrNamespaceMismatch，用户不符返回 ErrOwnerMismatch，未登记返回 ErrSlipNotFound；通过时返回 nil。
4. 信号值只接受 1 到 64；越界返回 ErrInvalidSignal，不追加投递记录，也不改动票据状态。
5. 活动票据上的投递记为已投递，已投递计数加一，记录信号值与定向方式；记录按发生顺序追加，查询返回副本。
6. 退出标记把票据从活动推进到已退出未收尸，同时记录退出码；重复调用幂等，退出码以第一次为准。
7. 已退出未收尸的票据接受信号，但返回结果是已退出而不是错误，信号不产生任何效果，也不计入已投递数，只追加一条未生效记录。
8. 收尸只对已退出未收尸的票据生效；活动票据调用返回 ErrNotExited；重复收尸返回 ErrAlreadyReaped。
9. 已收尸的票据一律不可投递，再发信号返回 ErrAlreadyReaped，且不得追加投递记录，旧票据不能返回成功。
10. 线程定向与组定向分开记录与统计；组定向对组内已退出的成员只记一次未生效，不重复累加待处理数。
11. 属主不符的投递返回对应错误并写一条审计事件，审计只追加不修改，按发生顺序返回。
12. 快照保存票据状态、退出码、逐次投递记录与计数；恢复时校验投递记录与票据状态是否一致，矛盾或损坏返回 ErrInvalidSnapshot 且现场不变，重复恢复幂等；同一票据上的登记、退出、收尸、投递与快照并发执行时串行生效，不得出现半更新。

硬约束：投递一律按票据状态裁决，已收尸票据不可投递；跨用户命名空间按登记属主校验权限，越权一律拒绝；同一票据的状态推进、投递与快照原子生效；重复调用幂等，投递记录只追加不修改。

验收以 PidfdSignalState 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
