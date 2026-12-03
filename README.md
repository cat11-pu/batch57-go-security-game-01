# batch57-go-safety-vuln-06 / advisory_withdraw_propagation

模块路径：gsb/batch57-go-safety-vuln-06
包名：task
实现文件：advisory_withdraw_propagation.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-06 导入实现）

## 题面

安全团队上周撤回了一条误报的漏洞公告，撤回原因写的是规则误判，可第二天复核时发现，原公告关联的发现还在按旧公告的结论自动出判定，有几条本该重判的对象被继续标成受影响；还有一条发现被直接删掉了，关联记录和处置过程一起消失。更麻烦的是撤回操作被人重复触发了几次，审计里出现多条撤回记录，时间还不一致。请在本工程的 gsb/batch57-go-safety-vuln-06 模块中修复公告撤回的联动传播，文件名 advisory_withdraw_propagation.go，类型 AdvisoryWithdrawPropagation，核心对象是公告状态图与撤回联动记录。

公告有草稿、已发布、已撤回三种状态；撤回时所有引用该公告的发现立即转入待重判，而不是删除；待重判只能由新公告或人工结论解除；撤回保留原因与时间；同一公告重复撤回幂等；并发撤回与关联操作按公告代次串行化。

对外接口至少包含：
- func NewAdvisoryWithdrawPropagation() *AdvisoryWithdrawPropagation
- func (p *AdvisoryWithdrawPropagation) Publish(id string, revision int) error
- func (p *AdvisoryWithdrawPropagation) Withdraw(id, reason string, at int64) error
- func (p *AdvisoryWithdrawPropagation) Link(findingID, advisoryID string) error
- func (p *AdvisoryWithdrawPropagation) Unlink(findingID, advisoryID string) error
- func (p *AdvisoryWithdrawPropagation) Reevaluate(findingID string) (FindingState, error)
- func (p *AdvisoryWithdrawPropagation) Status(id string) (AdvisoryState, error)
- func (p *AdvisoryWithdrawPropagation) Findings(id string) []string
- func (p *AdvisoryWithdrawPropagation) Events(id string) []Event
- func (p *AdvisoryWithdrawPropagation) Nodes() []string
- func (p *AdvisoryWithdrawPropagation) Edges() [][2]string
- func (p *AdvisoryWithdrawPropagation) Snapshot() ([]byte, error)
- func (p *AdvisoryWithdrawPropagation) Restore(data []byte) error
- func (p *AdvisoryWithdrawPropagation) Stats() PropagationStats

行为与边界：
1. 公告标识为空返回 ErrAdvisoryNotFound；同一标识重复发布时只有代次更高的 revision 生效，代次不高于当前值返回 ErrStaleRevision，失败不改动现有公告。
2. 只有已发布公告可以撤回：草稿返回 ErrNotPublished，未知公告返回 ErrAdvisoryNotFound。
3. 撤回必须带非空原因，原因为空或全是空白返回 ErrReasonRequired；撤回时间必须为正，否则同样拒绝且不改动状态。
4. 撤回把公告置为已撤回，同时记录原因与时间；公告保留不删除，历史代次仍可查询。
5. 撤回在同一步里把所有引用该公告的发现标为待重判：发现不删除、不解除关联，只改判定状态并记录触发公告。
6. 引用已撤回公告的发现再次执行判定时，结果必须是待重判，不得按旧公告给出结论；判定入口不得因为公告已撤回而报找不到。
7. 处于待重判的发现只能由新公告的关联或人工结论解除；本题的关联入口会把发现重新关联到新公告并回到已关联，未解除前判定结果始终保持待重判。
8. 同一公告重复撤回幂等：原因与时间以第一次为准，不新增事件、不改写时间；第二次调用返回成功而非冲突。
9. 已撤回的公告不接受新的关联：Link 返回 ErrNotPublished；已存在且未解除的关联再次 Link 返回 ErrLinkExists。
10. 撤回与关联并发发生时，按公告代次串行化：要么关联先成立并被随后的撤回带入待重判，要么关联被撤回挡住返回 ErrNotPublished，不出现关联成功却仍是旧判定的中间态。
11. 发现标识为空或从未登记返回 ErrFindingNotFound；同一发现与同一公告的关联只能有一条，解除后重新关联生成新记录但保留历史。
12. 快照保存公告状态、代次、撤回原因与时间、发现关联与待重判标记；重启恢复后逐条一致，撤回事件按时间与序号稳定排序；坏快照返回 ErrInvalidSnapshot 且不改动现场。

硬约束有三类：撤回联动必须原子完成，任何查询都不得看到公告已撤回而发现仍按旧结论的中间态；撤回幂等，重复调用不新增事件、不改第一次的原因与时间；并发关联与撤回按公告代次串行化，结果确定。第 5、8、10 条按上述口径处理，不得用删除发现或跳过待重判标记来回避。

验收以 AdvisoryWithdrawPropagation 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
