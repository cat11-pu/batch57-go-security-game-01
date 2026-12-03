# batch57-go-safety-sys-09 / landlock_setns_scope

模块路径：gsb/batch57-go-safety-sys-09
包名：task
实现文件：landlock_setns_scope.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-09 导入实现）

## 题面

沙箱里一个进程切换到新的 pid 命名空间后，信号判定仍按切换前的旧域放行：同层进程能收到的信号，跨层也照发；更严重的是重算出错时进程落进空域，什么请求都放行，审计里却只留一条切换记录。运维只看到切换成功，实际权限没有跟着走，切换记录里也看不到失败计数，事后无法判断哪一次切换真的收紧过。范围在模块 `gsb/batch57-go-safety-sys-09`，文件 `landlock_setns_scope.go`，核心类型 `SetnsSignalScope`，负责维护命名空间树、进程域与切换记录，并在每次切换时重算可信号集合。

需要落地的公开入口：

- func NewSetnsSignalScope() *SetnsSignalScope
- func (s *SetnsSignalScope) AddNamespace(name, parent string) error
- func (s *SetnsSignalScope) CreateProcess(pid int, ns string, parent int) error
- func (s *SetnsSignalScope) Restrict(pid int, layers []ScopeLayer) error
- func (s *SetnsSignalScope) EnterNamespace(pid int, ns string) (DomainView, error)
- func (s *SetnsSignalScope) SendSignal(from, to int, sig int, tick int64) (Verdict, error)
- func (s *SetnsSignalScope) DomainOf(pid int) (DomainView, error)
- func (s *SetnsSignalScope) CheckPair(from, to int) (bool, string)
- func (s *SetnsSignalScope) Snapshot() (Snapshot, error)
- func (s *SetnsSignalScope) Restore(Snapshot) error
- func (s *SetnsSignalScope) Stats() Stats

行为与边界要求：

1. 命名空间以父子成树：父必须已存在，名字唯一，根以空父登记，父子名字都不允许为空；登记成环被拒绝，原树保持不变。
2. 进程编号唯一，所属命名空间与父进程都必须已登记，父子不能相同；重复创建或未知进程返回 ErrProcessNotFound。
3. 限制层按命名空间链累积，只增不减；Restrict 只收紧可信号集合，层内容非法时整笔拒绝，进程保持原样。
4. EnterNamespace 把切换与域重算合并为一步：成功时返回新域视图，旧域判定在同一刻失效，切换记录带上切换前后的域指纹。
5. 目标命名空间不存在返回 ErrNamespaceNotFound；目标与进程当前命名空间对不上返回 ErrNamespaceMismatch，两者都不改动现场。
6. 重算失败返回 ErrRecomputeFailed，进程保持旧域，不落到空域；此后新请求按拒绝处理，失败关闭而不是放开，空域等于全部放行，这是最坏的失败形态。
7. 切到限制更宽的命名空间时域不得放宽，只能保持或收紧，更宽的层被忽略；新命名空间的层不是信任来源，只能往上叠加限制。
8. 重算失败前已经发出的信号不回滚，记录保留；失败之后的新请求一律拒绝，直到再次成功切换。
9. 跨层级信号只在祖先链方向允许：祖先向子孙发信号可以受层约束，平级或反向一律拒绝并返回 ErrScopeDenied。
10. CheckPair 只读，返回是否允许与原因，不产生记录；同一对进程重复判定结果一致。
11. 重复切到同一命名空间幂等，不追加切换记录也不放宽域；DomainOf 对未登记进程返回 ErrProcessNotFound；同一进程连续切换先失败后成功，域以最后一次成功为准。
12. 快照保存命名空间树、进程、限制层、切换前后的域视图、失败计数与已发信号记录；恢复缺少切换记录或结构不符返回 ErrInvalidSnapshot；恢复后域、失败计数与信号记录原样保留，重复恢复结果相同。

硬约束：切换与域重算原子；重算失败保持旧域并按失败关闭；新域只收紧不放宽；已发信号不回滚；快照恢复保留切换记录；重复操作幂等。

验收以 SetnsSignalScope 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```text
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
