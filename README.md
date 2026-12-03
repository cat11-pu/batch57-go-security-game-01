# batch57-go-safety-vuln-04 / license_allow_version_gate

模块路径：gsb/batch57-go-safety-vuln-04
包名：task
实现文件：license_allow_version_gate.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-vuln-04 导入实现）

## 题面

策略升版后的一次例行检查里，某个组件在上一版策略下拿到过许可证放行，新策略明明要求阻断，它却被判成通过；重新放行时又出现同一标识两条放行并存，旧记录还继续参与裁定。请在本工程的 gsb/batch57-go-safety-vuln-04 模块中修复许可证放行的版本控制，文件名 license_allow_version_gate.go，类型 LicenseAllowVersionGate，核心对象是许可证义务图与放行版本。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewLicenseAllowVersionGate() *LicenseAllowVersionGate
- func (g *LicenseAllowVersionGate) RegisterKnown(id string) error
- func (g *LicenseAllowVersionGate) SetPolicyVersion(v string) error
- func (g *LicenseAllowVersionGate) Assess(componentID, license string) error
- func (g *LicenseAllowVersionGate) Allow(license, approver, policyVersion string) error
- func (g *LicenseAllowVersionGate) Revoke(license string) error
- func (g *LicenseAllowVersionGate) Reevaluate() error
- func (g *LicenseAllowVersionGate) Verdict(componentID string) (Verdict, error)
- func (g *LicenseAllowVersionGate) Pending() []string
- func (g *LicenseAllowVersionGate) Snapshot() (GateState, error)
- func (g *LicenseAllowVersionGate) Restore(s GateState) error
- func (g *LicenseAllowVersionGate) Stats() GateStats

行为与边界要求：
1. 未知的组件或未知的许可证标识不得进入合规结论：评估时返回 ErrUnknownComponent 或 ErrUnknownLicense，对未完成评估的组件查询结论一律按阻塞处理，未知标识也不能因为存在放行记录就被改判为可结论。
2. 放行必须写明放行人与出具它的策略版本；缺少放行人返回 ErrApproverRequired，版本与当前策略不一致返回 ErrPolicyVersionMismatch。
3. 放行记录绑定出具它的策略版本；策略版本一旦变化，旧版本放行立即退出裁定，不再对任何组件生效，尚未重新评估的组件回到阻塞。
4. 同一标识在同一策略版本下只允许一条有效放行，重复放行返回 ErrDuplicateAllow，原有记录不被覆盖。
5. 全量重算时只采纳与当前策略版本一致的放行记录，旧版本记录不得被当成新版本记录使用。
6. 同一标识在新版本下可以被两个租户分别放行，但只保留一条有效记录，后到的那条返回 ErrDuplicateAllow。
7. 重算按策略版本分组进行，未知标识在重算后仍然阻塞；旧版本记录只保留备查，不进入有效放行集合，也不计入统计里的有效条数。
8. 结论只对已完成评估且存在有效放行的组件给出可结论；没有有效放行返回 ErrNotAllowed；未知标识始终阻塞。
9. 撤销只作用于当前策略版本的有效放行，撤销不存在的放行返回 ErrNotAllowed；重复撤销按幂等处理，不改变其他记录。
10. 设置策略版本只接受非空值；重复设置同一版本按幂等处理，不触发额外的重算。
11. 快照保存当前策略版本、有效放行与组件结论；恢复后策略版本不得回退，已完成的评估步骤按恢复点继续，损坏的快照返回 ErrInvalidSnapshot 且现场不变。
12. 待结论列表按组件编号字典序返回，只读查询在重算进行中读到的必须是重算前或重算后的完整状态。

硬约束：放行与策略版本绑定，版本变化后旧放行退出裁定；有效放行集合按版本隔离，重算具备幂等性；未知标识永远阻塞；快照恢复保留策略版本与放行状态；同一时刻只有一次重算在推进，其余查询读到的状态保持自洽。

验收以 LicenseAllowVersionGate 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
