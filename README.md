# batch57-go-safety-sys-06 / landlock_signal_domain

模块路径：gsb/batch57-go-safety-sys-06
包名：task
实现文件：landlock_signal_domain.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-06 导入实现）

## 题面

给沙箱进程加上信号作用域之后，越界投递并没有停下来：同一个租户下的两个兄弟进程仍然能互相发信号，判定时比的是进程号而不是进程所属的域；另一头是子进程 exec 之后域被重置，原本收紧的限制悄悄放宽。审计里还发现被拒绝的投递没有留下双方域指纹，事后无法追查是哪一层放行，越界统计长期偏低，沙箱给出的隔离承诺也就落了空，值班同学只能按进程逐个核对域链。待修的是本工程的 gsb/batch57-go-safety-sys-06 模块，实现文件 landlock_signal_domain.go，类型 SignalScopeDomain，包名 task，职责是按域链判定信号能否投递，并把放行与拒绝都记成可追溯的结果。

对外接口如下，签名需要自洽：

- func NewSignalScopeDomain() *SignalScopeDomain
- func (d *SignalScopeDomain) CreateProcess(pid int, parent int, uid int) error
- func (d *SignalScopeDomain) Restrict(pid int, layers []ScopeLayer) error
- func (d *SignalScopeDomain) SendSignal(from, to int, sig int, tick int64) (Verdict, error)
- func (d *SignalScopeDomain) DomainOf(pid int) (DomainView, error)
- func (d *SignalScopeDomain) InheritExec(pid int) error
- func (d *SignalScopeDomain) CheckPair(from, to int) (bool, string)
- func (d *SignalScopeDomain) RemoveProcess(pid int) error
- func (d *SignalScopeDomain) Snapshot() ([]byte, error)
- func (d *SignalScopeDomain) Restore(data []byte) error
- func (d *SignalScopeDomain) Stats() DomainStats

行为与边界：

1. 创建进程必须给出已经存在的父进程号；父进程不存在或进程号重复返回 ErrProcessNotFound，新进程继承父进程的域链。
2. 根进程自带根域；域只能向下收紧，收紧入口只追加约束层，试图删层或放宽返回 ErrDomainMismatch。
3. 投递要求目标在发送方的同域或后代域：同域放行，后代域放行，兄弟域与祖先域一律拒绝并返回 ErrScopeDenied。
4. 同租户不代表同域，父子同域要放行，同一父进程下的两个兄弟进程各自收紧之后互投必须拒绝，不能按进程号或租户号放行。
5. 未声明信号的约束层不参与判定：该层对任意信号都视作不约束，既不拒绝，也不去放宽其它层已经给出的结论。
6. 拒绝时把发送方与目标的域指纹写进判定结果，并让越界计数加一；允许的投递不改计数，也不产生越界记录。
7. exec 之后进程的域保持不变，新可执行文件不能带来任何放宽；exec 后再向原域内进程投递仍然放行，向更宽的域投递仍然拒绝。
8. 非法信号值返回 ErrInvalidSignal；向不存在的目标投递返回 ErrProcessNotFound，并且不计越界。
9. 进程退出后从域表移除，其子进程的域链保持不变，不因父进程消失而回到根域。
10. 并发投递与收紧必须原子完成：判定看到的域链要么在收紧之前，要么在收紧之后，不能是只追加了一半的层。
11. 快照保存进程表、域链与越界计数；恢复缺少域链或引用了未知父进程时返回 ErrInvalidSnapshot，现有状态保持不变。

不可让步：域只收紧不放松，任何入口都不能让子进程回到更宽的域；投递判定与越界计数要在同一把锁下完成，并发下不能出现放行却不计数或拒绝却漏记；快照与恢复要完整保留域链，恢复后的判定与导出前一致。

验收以 SignalScopeDomain 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
