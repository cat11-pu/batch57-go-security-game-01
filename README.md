# batch57-go-safety-other-11 / key_backup_chain_guard

模块路径：gsb/batch57-go-safety-other-11
包名：task
实现文件：key_backup_chain_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-other-11 导入实现）

## 题面

一次密钥恢复演练里，增量清单把父清单里同一版本的条目覆盖成了另一份内容，恢复出来的密钥版本对不上；还有一条链中间缺了一级，恢复竟然继续往下走，演练记录里同一条链出现两个不同摘要。值守人员只能凭目录手工拼链。问题落在模块 `gsb/batch57-go-safety-other-11` 的文件 `key_backup_chain_guard.go`，包名 `task`，核心类型 `KeyBackupChainGuard`，负责密钥备份清单的父链解析、逐级校验与恢复。

公开入口（签名与实现文件一致）：

NewKeyBackupChainGuard() *KeyBackupChainGuard
AddRoot(manifestID string) error
AddIncremental(manifestID, parentID string, entries []Entry) error
Seal(manifestID string) error
ResolveChain(leafID string) ([]string, error)
Restore(leafID string) ([]Entry, error)
VerifyLink(manifestID string) error
Snapshot() (Snapshot, error) 与 RestoreState(Snapshot) error
AuditEvents() []AuditEvent
Stats() Stats

视图：`Entry{KeyID, Version, Digest, Tenant}`；`Snapshot{Manifests, Roots, Entries}`；`AuditEvent{Kind, Manifest, Reason}`；`Stats{Manifests, Roots, Depth, Conflicts}`。清单编号、版本与租户都用字符串表示，空值视为非法输入。

行为要求：

1. 根清单必须显式登记，根标记与父链为空是两回事；父链缺失但不是根报 ErrRootMissing，根重复登记幂等，空编号或未知编号报 ErrInvalidManifest。
2. 增量清单只能挂到已存在的父清单上，父清单未知报 ErrChainBroken；同一编号重复登记且内容一致幂等，内容不同报 ErrManifestConflict。
3. 清单封存后不能再追加条目，重复封存幂等；未封存的清单参与恢复报 ErrInvalidManifest。
4. 解析链从叶子逐级回溯到显式根，返回根到叶子的顺序；中间缺任何一级报 ErrChainBroken，返回顺序用于后续合并，不得倒序。
5. 父链不得成环，回溯时再次遇到已访问清单报 ErrChainCycle，解析必须终止。
6. 每级清单都要校验本级摘要与父摘要链接，摘要不符报 ErrManifestDigestMismatch。
7. 恢复先解析链再按链顺序合并条目，合并结果去重后再统一计数；跨租户清单不得拼接，租户不一致报 ErrManifestConflict。
8. 同一密钥版本在链上重复出现时，内容摘要必须一致；摘要不同报 ErrVersionConflict，摘要比较按版本逐条进行，不允许子清单覆盖父清单。
9. 同一版本在链中重复且内容一致时按幂等合并，不报冲突、计数不增加；恢复结果与链顺序确定。
10. 重复恢复同一叶子结果集一致、计数不变；恢复期间并发写入与另一次恢复互斥，冲突按失败关闭。
11. 快照保存清单、父链、条目摘要、封存状态与根标记；状态恢复后解析结果一致，非法快照报 ErrInvalidManifest，重复恢复幂等。
12. 断链、成环、版本冲突与摘要不符都写审计事件，包含清单编号与原因，审计只追加不修改，按发生顺序返回。

硬约束四类：链必须从叶子连续回溯到显式根，根不得与缺失混淆；同一版本在链上摘要必须一致，冲突拒绝恢复；逐级摘要校验且父链不得成环；恢复顺序确定、重复恢复幂等，快照与恢复对清单集合原子生效。

 并发、恢复与重复提交的行为需要保持确定。 并发、恢复与重复提交的行为需要保持确定。验收以 KeyBackupChainGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
