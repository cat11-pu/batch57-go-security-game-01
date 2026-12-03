# batch57-go-safety-sys-11 / pidfd_reap_book

模块路径：gsb/batch57-go-safety-sys-11
包名：task
实现文件：pidfd_reap_book.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-11 导入实现）

## 题面

容器隔离侧报了一起提前收尸：线程组 leader 先退出，回收方立刻把 pidfd 当成可收，把退出状态读走；可组里还有三个线程在跑，等它们退出时，退出状态已取不到，残留线程成了没人能观测的幽灵。复现后还牵出几处：同一张票据被两个回收方各收了一次，退出码被消费了两遍；非 leader 线程退出没有计入线程集合，组看起来早空了；快照恢复后活动线程集合丢失，票据状态与真实线程对不上。请在本工程的 gsb/batch57-go-safety-sys-11 模块中修复线程组退出票据的登记与回收，文件名 pidfd_reap_book.go，类型 PidfdReapBook，核心对象是收尸票据与线程组退出记录。

票据只有三个阶段：待收、可收、已收；线程从活动走到已退出；线程组从部分退出走到全部退出。leader 退出只把票据推进到待收，只要组内还有活动线程，回收就必须被拒绝；全部线程退出后票据才进入可收，退出状态只允许被消费一次，消费后其他副本一律返回已收尸。非 leader 线程退出单独计数并从活动集合移除，与 leader 退出走不同入口。票据状态、线程集合与退出码在同一原子步骤内更新，读不到票据已可收但线程集合仍非空的中间态。快照保存线程集合、票据状态与退出码，恢复后活动线程一个都不能少。

票据绑定的不是一个线程，而是整个线程组；leader 先走不等于整组走完，提前收走退出状态，等于把活着的线程变成无法观测的孤儿。系统只承诺：整组退出之前不可收，退出状态至多被消费一次。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewPidfdReapBook() *PidfdReapBook
- func (b *PidfdReapBook) Open(pid, tgid int) error
- func (b *PidfdReapBook) ExitThread(pid, tid, code int) error
- func (b *PidfdReapBook) ExitLeader(pid, code int) error
- func (b *PidfdReapBook) Reap(pid int) (ExitInfo, error)
- func (b *PidfdReapBook) ReapAs(pid int, reaper string) (ExitInfo, error)
- func (b *PidfdReapBook) AllowReaper(pid int, reaper string) error
- func (b *PidfdReapBook) Peek(pid int) (ExitInfo, bool, error)
- func (b *PidfdReapBook) Threads(pid int) []int
- func (b *PidfdReapBook) Status(pid int) (SlipStatus, bool)
- func (b *PidfdReapBook) Copies(pid int) int
- func (b *PidfdReapBook) Snapshot() (Snapshot, error)
- func (b *PidfdReapBook) Restore(s Snapshot) error
- func (b *PidfdReapBook) Stats() Stats

行为与边界要求：
1. pid 非正返回 ErrInvalidPid；未登记的 pid 或票据返回 ErrSlipNotFound。
2. 同一 pid 重复 Open 返回 ErrInvalidPid，已有票据与线程集合保持不变。
3. Open 同时登记 leader 线程；ExitThread 只接受已登记的线程，未知线程返回 ErrThreadUnknown。
4. 非 leader 线程退出从活动集合移除并单独计数，票据仍保持待收。
5. leader 退出把票据从待收推进到可收并暂存退出码；组内仍有活动线程时 Reap 返回 ErrGroupAlive。
6. leader 退出但组内线程仍活动时，Peek 可以显示退出码已就绪，Reap 仍然必须拒绝，两者不能混为一谈。
7. 全部线程退出后 Reap 返回退出码并消费状态；再次 Reap 返回 ErrAlreadyReaped。
8. 并发 Reap 同一票据只有一个成功，其余返回 ErrAlreadyReaped；Copies 只在成功消费时加一。
9. 票据状态、线程集合与退出码在同一原子步骤内更新，不会出现可收但线程集合非空的可见状态。
10. 未获授权的回收方调用 ReapAs 返回 ErrReaperDenied 并记录审计事件，票据状态不变；审计事件不影响 Threads 与 Copies。
11. AllowReaper 只登记回收方，不改票据状态；重复登记同一回收方返回成功且不重复计数。
12. 快照保存线程集合、票据状态与退出码；恢复时线程集合与票据状态不一致返回 ErrInvalidSnapshot，恢复成功后活动线程原样保留。

硬约束：回收要求整组退出，leader 先退不得放行；退出状态只允许消费一次，并发回收只有一个成功；票据状态、线程集合与退出码在同一原子步骤内更新；快照必须保存线程集合与票据状态，恢复后活动线程一个都不能少。

验收以 PidfdReapBook 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
