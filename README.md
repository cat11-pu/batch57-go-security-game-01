# batch57-go-safety-sys-01 / cgroup_delegation_depth

模块路径：`gsb/batch57-go-safety-sys-01`
包名：`task`
实现文件：`cgroup_delegation_depth.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-01` 导入实现）

## 题面

沙箱环境里，委派出去的子组最近连续嵌套了五六层，超过深度上限却没有被拦住；创建失败之后目录树里还留着前半截节点，父组下面挂着几个空壳，删除时深度计数也不回落。另一些场景里，委派被撤销之后原持有方仍能新建子组，读取也照常放行。问题集中在模块 gsb/batch57-go-safety-sys-01 的文件 cgroup_delegation_depth.go，类型 DelegationDepthBudget，核心对象是委派子树节点 DelegatedNode 与深度预算 DepthBudget，负责路径创建、深度预检、委派与撤销、只读转换与快照恢复。

公开入口：

func NewDelegationDepthBudget(maxDepth int) *DelegationDepthBudget
func (d *DelegationDepthBudget) CreatePath(parent, name string) (string, error)
func (d *DelegationDepthBudget) RemovePath(path string) (int, error)
func (d *DelegationDepthBudget) Delegate(path, owner string) error
func (d *DelegationDepthBudget) Revoke(path string) error
func (d *DelegationDepthBudget) SetLimit(path, key, value string) error
func (d *DelegationDepthBudget) GetNode(path string) (NodeView, error)
func (d *DelegationDepthBudget) Depth(path string) (int, bool)
func (d *DelegationDepthBudget) Children(path string) []string
func (d *DelegationDepthBudget) Snapshot() (Snapshot, error)
func (d *DelegationDepthBudget) Restore(s Snapshot) error
func (d *DelegationDepthBudget) Stats() BudgetStats

行为与边界：

1. 路径必须是以根开头的绝对路径，空路径、空段或重复斜杠返回 ErrInvalidPath；根路径不可删除、不可委派。
2. 创建前对整条目标路径逐级预检，深度按祖先链累计，任何一级超过构造上限就返回 ErrDepthExceeded，且一个节点都不落地。
3. 深度按祖先链累计，不只看直接父级；中间层被删除后，接管的子节点按新链长重算深度。
4. 同名节点重复创建返回 ErrDuplicateNode，父节点不存在返回 ErrNodeNotFound；创建成功的节点由预留转为已创建。
5. 删除按实际链长逐级回收额度，同一路径连续删除第二次返回零个回收，祖先计数不再变化；删除不存在的路径返回 ErrNodeNotFound。
6. 删除中间节点时其子节点由父级接管，深度按新链长重算，子节点上已有的委派标记保留。
7. 委派只对已存在的节点生效，重复委派返回 ErrNotDelegated；已委派节点上持有方与调用方不一致返回 ErrOwnerMismatch。
8. 撤销把整棵子树转为只读，不删除节点：之后写入返回 ErrReadOnly，读取与深度查询照常放行；撤销后原持有方不能再新建子组。
9. 快照保存父子边、深度计数与委派标记，只读标记随快照一起保留，恢复后计数可由父子边复算；计数与父子边不一致的快照返回 ErrInvalidSnapshot 且现场不变。
10. 深度额度在创建阶段一次性预留，创建失败不留任何预留；预留与建链在同一临界区内完成，并发创建不能突破上限。
11. 统计按节点数、只读节点数、委派节点数与深度上限汇总；Children 按名称升序返回，同一状态重复查询结果一致。

硬约束按四类处理：建链与逐级预留必须在同一临界区内完成，失败时不留半棵子树；深度按整条祖先链累计，任何一级越界都整体拒绝；删除幂等且额度只回收一次，重复删除返回零；快照恢复后委派标记与计数必须和父子边自洽，坏数据不得写入。第 6、8 条按上述口径处理。

 本题只做本地状态机，不依赖网络、真实时钟或外部服务。验收以 DelegationDepthBudget 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
