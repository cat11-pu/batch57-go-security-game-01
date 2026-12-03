# batch57-go-safety-sys-02 / cgroup_delegation_fanout

模块路径：gsb/batch57-go-safety-sys-02
包名：task
实现文件：cgroup_delegation_fanout.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-sys-02 导入实现）

## 题面

巡检时发现某台机器上委派子树的规模数字总比实际大：并发建组和删组交错之后，祖先记录的后代总数一直偏高，父组删掉后留下的子节点还能绕过数量上限继续创建。计数脚本对比父子边与记录值后确认，一边是计数只增不减，另一边是被接管的节点从未计入新祖先，留下的孤儿路径仍可继续创建。请在本工程的 gsb/batch57-go-safety-sys-02 模块中修复后代计数，文件名 cgroup_delegation_fanout.go，类型 DelegationFanoutTally，核心对象是委派子树的节点与后代计数。

每个祖先维护自己的后代总数，建组按新增节点数预留，删组按实际后代数回收，同一子树内的建删串行，跨子树可以并行。节点在预留、已创建、已接管与已删除之间流转，计数在已预留、已确认与已回收之间流转，委派关系则有有效与已撤销两种。维护组要求任何时刻的计数都能由父子边复算出来，接管只能重算一次。预留与确认分离，预留只占名额不落节点，确认后才写入父子边；回收按实际删除的节点数一次完成。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewDelegationFanoutTally(maxDescendants int) *DelegationFanoutTally
- func (d *DelegationFanoutTally) CreatePath(parent, name string) (string, error)
- func (d *DelegationFanoutTally) RemovePath(path string) (int, error)
- func (d *DelegationFanoutTally) AdoptOrphan(path, newParent string) error
- func (d *DelegationFanoutTally) Delegate(path, owner string) error
- func (d *DelegationFanoutTally) Revoke(path string) error
- func (d *DelegationFanoutTally) SetLimit(path, key, value string) error
- func (d *DelegationFanoutTally) GetNode(path string) (NodeView, error)
- func (d *DelegationFanoutTally) Descendants(path string) (int, bool)
- func (d *DelegationFanoutTally) Children(path string) []string
- func (d *DelegationFanoutTally) Snapshot() ([]byte, error)
- func (d *DelegationFanoutTally) Restore(data []byte) error
- func (d *DelegationFanoutTally) Stats() TallyStats

行为与边界要求：
1. 空路径或含非法分段的路径返回 ErrInvalidPath；创建已存在的节点返回 ErrDuplicateNode。
2. 创建前先为新增节点数预留计数，预留失败返回 ErrDescendantsExceeded，树上不落任何节点。
3. 多个创建并发竞争同一配额时只有一个能通过，最终后代总数等于成功创建的节点数。
4. RemovePath 返回实际删除的节点数，祖先的后代总数同步减少相同的数；删除失败时计数一分不减。
5. 删除父节点时其子节点由最近的仍存在祖先接管，接管时按被接管节点数一次计入新祖先，多个子节点一次加回而不是逐个重复累计。
6. 同一个节点被重复接管视为幂等操作，祖先计数不重复累加，节点位置也不再变化。
7. 撤销委派后该路径下的写入返回 ErrReadOnly；未经委派就执行委派专属操作返回 ErrNotDelegated。
8. 同一子树内的建删串行执行、跨子树并行执行，并发结果与逐条串行的结果一致。
9. SetLimit 只影响后续的预留，已经确认的计数不被回改，缩限也不会立即删除已有节点。
10. 快照保存父子边与每个祖先的后代计数；恢复时由父子边重新复算，复算结果与保存计数不符时整份快照按无效处理并保持不变。
11. Descendants 返回不含自身的后代总数，路径不存在时第二返回值为假；Children 只返回直接子节点且顺序确定。

验收以 DelegationFanoutTally 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
