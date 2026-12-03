# batch57-go-safety-vuln-09 / advisory_republish_gate

模块路径：gsb/batch57-go-safety-vuln-09
包名：task
实现文件：advisory_republish_gate.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-09 导入实现）

## 题面

公告撤回后按同一编号重新发布，线上却乱成一片：旧修订留下的发现被新修订静默接管，既没有重新核验，也看不出哪些结论仍待重判；同一编号一度出现两个所谓的最新修订，撤回原因被后一次发布覆盖，追溯时无处可查，发布记录里撤回原因与重发理由经常只剩一条，谁也说不清哪次修订对应哪次撤回。范围在模块 `gsb/batch57-go-safety-vuln-09`，文件 `advisory_republish_gate.go`，核心类型 `AdvisoryRepublishGate`，负责公告的发布、撤回、重发，旧发现的绑定与核验，以及修订历史的完整性。

需要落地的公开入口：

- func NewAdvisoryRepublishGate() *AdvisoryRepublishGate
- func (g *AdvisoryRepublishGate) Publish(id string, revision int, content string) error
- func (g *AdvisoryRepublishGate) Withdraw(id, reason string) error
- func (g *AdvisoryRepublishGate) Republish(id string, revision int, reason string) error
- func (g *AdvisoryRepublishGate) BindFinding(findingID, advisoryID string) error
- func (g *AdvisoryRepublishGate) Verify(findingID string) error
- func (g *AdvisoryRepublishGate) Accept(findingID string) error
- func (g *AdvisoryRepublishGate) Pending() []FindingView
- func (g *AdvisoryRepublishGate) History(id string) []RevisionRecord
- func (g *AdvisoryRepublishGate) Validate(id string) error
- func (g *AdvisoryRepublishGate) Snapshot() ([]byte, error) 与 Restore([]byte) error
- func (g *AdvisoryRepublishGate) Stats() GateStats

行为与边界要求：

1. 首次发布编号唯一，修订号从一算起；同编号重复首次发布返回 ErrDuplicateRepublish，原公告不变。
2. 撤回只对已发布公告有效，原因不能为空，为空返回 ErrReasonRequired；重复撤回被拒绝，保留第一次的撤回原因，后写的原因不覆盖。
3. 重发要求公告处于已撤回，否则返回 ErrNotWithdrawn；新修订号必须严格大于撤回前的最后修订，否则返回 ErrRevisionNotIncreasing；重发理由同样必填，内容为空的修订同样拒绝。
4. 一次撤回只允许重发一次，再次重发返回 ErrDuplicateRepublish；要继续发布必须先重新撤回，不能靠连发推进修订。
5. 重发必须逐个显式绑定被接管的旧发现；没有绑定的旧发现保持待重判，不随新修订自动生效。
6. 旧发现在核验通过前保持待重判；对未核验的发现调用 Accept 返回 ErrFindingUnverified；未登记的发现返回 ErrFindingNotFound。
7. 核验进行中又发生重发时，这一次核验作废，发现回到待重判，必须针对新修订重新核验。
8. 同一撤回周期里出现修订号相同但内容不同的重发，一律拒绝，不允许同号两个修订并存。
9. 绑定只能指向已发布或已重发的修订；同一发现与同一修订的重复绑定幂等，不追加第二条记录；绑定到已撤回的修订返回 ErrNotWithdrawn。
10. History 按修订号递增返回完整链，包含每次撤回原因与重发理由；记录只追加不覆盖，修订链一旦断开，整条历史都不可信。
11. Validate 检查断号、重号、记录缺失与绑定悬空，发现问题即报错；Pending 按发现编号升序返回待重判与核验中的清单，顺序确定，未登记编号在 Validate 时报未找到。
12. 快照保存公告状态、发现状态、修订链与核验进度；恢复后逐项一致，无效快照返回 ErrInvalidSnapshot 且现场不变；同一快照恢复两次结果相同。

硬约束：重发必须递增修订号；旧发现必须重新核验；发布记录不可覆盖；重发与接管原子完成；快照恢复保留核验进度；重复发布拒绝。

验收以 AdvisoryRepublishGate 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
