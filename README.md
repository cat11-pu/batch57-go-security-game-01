# batch57-go-safety-sys-14 / pidfd_reap_refs

模块路径：gsb/batch57-go-safety-sys-14
包名：task
实现文件：pidfd_reap_refs.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-14 导入实现）

## 题面

容器隔离组件上线之后，运维发现退出通知会提前消失：一个进程把票据复制给同伴，同伴关掉自己的副本后，本体的退出记录连带没了；另一次是把票据转交给别的进程之后，原来的持有者仍然能收到收尸结果，新持有者反而查不到。根源是引用计数没有随复制和转移同步调整，收尸的权限也没有跟着票据走。请在本工程的 gsb/batch57-go-safety-sys-14 模块中修复票据引用与收尸，文件名 pidfd_reap_refs.go，类型 PidfdReapRefs，核心对象是收尸票据与引用计数。

票据按引用计数管理：打开创建第一个引用，复制与转移都调整引用数，只有最后一个副本关闭才释放退出通知。转移之后，收尸的权限跟着票据新的持有者走，原持有者只保留窥视的资格；关闭一个副本不影响其他副本的窥视。收尸完成之后所有副本都能读到退出记录，但记录只能被取走一次。

排障时需要能问：某个进程还有几个副本、副本分别属于谁、退出记录是否已经被取走。这三个答案与引用计数必须一致，否则容器退出就会出现通知丢失，或者同一个进程被收尸两次。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewPidfdReapRefs() *PidfdReapRefs
- func (r *PidfdReapRefs) Open(pid int, owner string) error
- func (r *PidfdReapRefs) Dup(pid int, owner string) error
- func (r *PidfdReapRefs) Transfer(pid int, from, to string) error
- func (r *PidfdReapRefs) Close(pid int, owner string) error
- func (r *PidfdReapRefs) Peek(pid int, owner string) (ExitInfo, bool, error)
- func (r *PidfdReapRefs) Reap(pid int, owner string) (ExitInfo, error)
- func (r *PidfdReapRefs) Refs(pid int) int
- func (r *PidfdReapRefs) Copies(pid int) []string
- func (r *PidfdReapRefs) Snapshot() (Snapshot, error)
- func (r *PidfdReapRefs) Restore(s Snapshot) error
- func (r *PidfdReapRefs) Stats() ReapStats

行为与边界要求：
1. 对不存在的进程操作返回 ErrSlipNotFound，引用计数保持不变。
2. 打开同一进程的票据时创建第一个引用；已经存在时重复打开返回 ErrSlipNotFound，不叠加引用。
3. 复制给已经持有副本的同一持有者返回 ErrOwnerMismatch；复制成功之后引用数加一，两个副本各自独立关闭。
4. 转移把票据的收尸权限交给新持有者，引用数不变；原持有者之后只能窥视，收尸返回 ErrOwnerMismatch。
5. 转移之后原持有者关闭自己的副本，新持有者的窥视与收尸都不受影响。
6. 关闭副本必须由副本的持有者发起，他人代关返回 ErrOwnerMismatch，引用数不减。
7. 重复关闭同一副本幂等，返回成功但不重复减引用，引用数不会因此变成负数。
8. 关闭最后一个副本时退出通知释放，之后再窥视返回 ErrSlipNotFound；还有副本存在时窥视始终可用。
9. 进程尚未退出时收尸返回 ErrNotExited，票据状态不变，可以稍后再来。
10. 退出记录只能被取走一次；取走之后再收尸返回 ErrAlreadyReaped，窥视仍能读到记录但不能再取。
11. 引用计数与票据状态在同一步内原子变更，越权收尸在拒绝的同时写一条审计记录。
12. 快照保存每个票据的引用数、副本持有者、票据状态与退出记录；恢复时引用数为负或持有者为空返回 ErrInvalidSnapshot，恢复失败不改动现有状态。

硬约束：引用计数与票据状态必须原子变更；最后一个副本关闭才释放通知；收尸权限始终跟着票据持有者；快照恢复后引用数与副本名单必须与快照前完全一致。

验收以 PidfdReapRefs 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
