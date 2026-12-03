# batch57-go-safety-vuln-07 / supersede_chain_resolver

模块路径：gsb/batch57-go-safety-vuln-07
包名：task
实现文件：supersede_chain_resolver.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-07 导入实现）

## 题面

漏洞公告值班室里，分析员发现一条早已被替代的旧公告仍在结论页上被当作有效条目；另一条替代关系断成两截，系统却报出解析成功；还有一条公告的替代关系绕回自身，查询窗口卡了十几秒。更麻烦的是，名单里的终端公告后来被撤回，导出结果仍把它当成有效结论，交班记录里同一条公告还留下了两份互相矛盾的解析结果。现在重做落在 gsb/batch57-go-safety-vuln-07 的 supersede_chain_resolver.go，类型 SupersedeChainResolver（包名 task），核心对象是公告状态图与替代链。

对外方法按下面的签名来：

- func NewSupersedeChainResolver(maxChainLen int) *SupersedeChainResolver
- func (r *SupersedeChainResolver) AddAdvisory(id string) error
- func (r *SupersedeChainResolver) Supersede(oldID, newID string) error
- func (r *SupersedeChainResolver) Withdraw(id string) error
- func (r *SupersedeChainResolver) Resolve(id string) (Terminal, error)
- func (r *SupersedeChainResolver) Path(id string) ([]string, error)
- func (r *SupersedeChainResolver) Successor(id string) (string, bool)
- func (r *SupersedeChainResolver) Roots() []string
- func (r *SupersedeChainResolver) Nodes() []string
- func (r *SupersedeChainResolver) Edges() [][2]string
- func (r *SupersedeChainResolver) Validate() error
- func (r *SupersedeChainResolver) Snapshot() ([]byte, error)
- func (r *SupersedeChainResolver) Restore(data []byte) error
- func (r *SupersedeChainResolver) Stats() ChainStats

行为与边界要求：

1. 登记公告只接受非空标识，空标识返回 ErrAdvisoryNotFound；重复登记返回 ErrAdvisoryExists；新登记公告处于有效、无后继状态。
2. 替代关系要求两端都已登记且都未撤回，任一端缺失返回 ErrAdvisoryNotFound，源公告已撤回返回 ErrWithdrawnSource，这次调用整体不生效。
3. 同一公告只能有一个后继：第二次给同一公告建立替代返回 ErrMultipleSuccessors，已有后继与整张图都不改动。
4. 替代边成环立即拒绝：A 指向 B、B 再指回 A 时返回 ErrCycle，两条边都不能落地。
5. 替代目标可以是一个已被替代的中间节点，解析时仍沿链走到最末端，不得停在中间节点上。
6. Resolve 返回终端公告标识与完整路径，路径按链方向从起点排到终端；任何一次解析都不允许只走一跳就把中间公告当结论。
7. 链上出现指向未登记公告的边判整链不可用，返回 ErrDanglingSupersede，缺失节点不得被当成有效终端。
8. 链长按节点数计算，超过构造上限返回 ErrChainTooLong；上限非正时只允许单节点链。
9. 撤回把公告置为已撤回但保留在图里；链上任何节点撤回后 Resolve 返回 ErrTerminalWithdrawn，其中终端公告本身后来被撤回这条要单独判，不能沿用撤回前算好的结论。
10. Path 与 Resolve 的结果在单次调用内一致；Path 返回副本，外部修改不影响内部；Successor 只回答直接后继，链的末端返回不存在。
11. Roots 返回没有前驱且未撤回的公告，Nodes 与 Edges 返回稳定排序的副本；Validate 做全图检查，返回第一个问题对应的错误。
12. 每次解析、撤回与替代都写一条审计记录；快照保存公告状态、替代边与链长上限，坏快照返回 ErrInvalidSnapshot 且现场不变，恢复后 Resolve 与 Path 的结果与中断前一致。

硬约束有四类：替代边与解析必须线性化，并发的替代与解析不能读到边已加、索引未更新的半状态；快照恢复要完整保留公告状态、替代边与链长上限，坏数据不改动现场；链长是硬预算，建立边与解析都不能越界，Roots、Nodes、Edges 的返回顺序必须确定。第 5、9 条按上述口径处理，不得把中间节点当终端，也不得跳过撤回检查。

验收以 SupersedeChainResolver 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```


