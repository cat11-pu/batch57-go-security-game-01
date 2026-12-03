# batch57-go-safety-sys-04 / cgroup_delegation_revoke

模块路径：gsb/batch57-go-safety-sys-04
包名：task
实现文件：cgroup_delegation_revoke.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-04 导入实现）

## 题面

容器沙箱里，某业务方把子组转授给合作团队后，撤销动作已经发出，旧团队却仍能改写子组限额；重新转授以后，新旧两套凭据同时有效，两边写入互相打架，事后也分不清哪次写入该被拒绝。请在本工程的 gsb/batch57-go-safety-sys-04 模块中修复这套转授与撤销的控制，文件名 cgroup_delegation_revoke.go，类型 DelegationGrantEpoch，核心对象是委派子树节点与归属代次。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewDelegationGrantEpoch() *DelegationGrantEpoch
- func (g *DelegationGrantEpoch) Delegate(path, owner string) (uint64, error)
- func (g *DelegationGrantEpoch) Revoke(path string) (uint64, error)
- func (g *DelegationGrantEpoch) ReDelegate(path, owner string) (uint64, error)
- func (g *DelegationGrantEpoch) SetLimit(path, owner string, epoch uint64, key, value string) error
- func (g *DelegationGrantEpoch) GetNode(path string) (NodeView, error)
- func (g *DelegationGrantEpoch) Epoch(path string) (uint64, bool)
- func (g *DelegationGrantEpoch) Children(path string) []string
- func (g *DelegationGrantEpoch) Release(path string) error
- func (g *DelegationGrantEpoch) Snapshot() (GrantSnapshot, error)
- func (g *DelegationGrantEpoch) Restore(s GrantSnapshot) error
- func (g *DelegationGrantEpoch) Stats() GrantStats

行为与边界要求：
1. 路径必须非空并以斜杠开头，否则返回 ErrInvalidPath；节点未登记时各项操作返回 ErrNodeNotFound，子节点列表按路径字典序返回。
2. 转授只对已登记且当前未处于转授状态的节点有效；对已经转授的路径再次直接转授不生效，返回 ErrNotDelegated，原代次保持不变。
3. 每次转授、撤销与重新转授都发放单调递增的新代次，代次只增不减，同一个代次不会发放两次。
4. 改写限额必须同时携带当前代次与当前受转授方：代次过期返回 ErrStaleEpoch，对方不符返回 ErrOwnerMismatch，尚未转授返回 ErrNotDelegated，节点只读返回 ErrReadOnly；校验全部通过后才写入。
5. 撤销与代次推进必须原子完成：撤销成功后旧代次立刻失效，之后任何以旧代次发起的写入一律失败关闭，不得部分生效，也不得落到子节点上。
6. 撤销只把节点及其子节点转为只读，节点本身保留可查，不能被删除；对已经撤销的节点再次撤销返回 ErrAlreadyRevoked。
7. 撤销恰好发生在一次限额写入进行中时，这次写入要么按旧代次完整生效，要么被完整拒绝，不能出现一半写入。
8. 重新转授发放全新代次，旧代次永久失效；旧子组保持只读，直到显式放开才恢复可写。
9. 显式放开只对已重新转授的节点有效：未转授或未知路径分别返回 ErrNotDelegated 与 ErrNodeNotFound，放开只清除只读标记，代次不回退。
10. 快照须保存每个节点的归属、代次、只读标记、子节点关系与当前的限额键值；恢复后代次不得回退，节点视图与统计保持一致。
11. 快照数据损坏或不完整时返回 ErrInvalidSnapshot，当前现场不被修改。
12. 查询节点、代次、子节点与统计都是只读操作，撤销进行中读到的必须是撤销前或撤销后的完整状态，不能读到只读标记已改而代次未推进的中间态。

硬约束：撤销与代次推进原子完成，读写之间不产生半更新，多路并发撤销同一路径只允许一次成功；代次单调，旧代次写入失败关闭；撤销只转只读不删节点，重新转授后需要显式放开；快照恢复后代次与只读标记原样保留。

验收以 DelegationGrantEpoch 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
