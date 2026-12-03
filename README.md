# batch57-go-safety-other-10 / key_backup_manifest_seal

模块路径：gsb/batch57-go-safety-other-10
包名：task
实现文件：key_backup_manifest_seal.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-other-10 导入实现）

## 题面

密钥备份的封存校验出了岔子：一批本该冻结的备份清单在封存之后仍被追加了新条目，校验结果依然显示通过；另一份清单的范围字段被悄悄改动，也没能拦住；两个管理员同时发起封存，系统留下了两份互相矛盾的摘要。恢复流程看到校验通过就放行，等于把被动过手脚的备份当成了可信来源。请在本工程的 gsb/batch57-go-safety-other-10 模块中修复清单封存与校验，文件名 key_backup_manifest_seal.go，类型 KeyBackupManifestSeal，核心对象是密钥备份清单、受管密钥版本与封存摘要。

清单在草稿、封存中、已封存与已作废之间流转；追加条目要经过幂等检查后才被接受；摘要则走计算、比对、一致或不一致的判定。范围、按规范顺序排好的条目与父链共同决定摘要，任何一处被改动都必须在校验时暴露出来。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewKeyBackupManifestSeal() *KeyBackupManifestSeal
- func (m *KeyBackupManifestSeal) CreateDraft(scope string) (string, error)
- func (m *KeyBackupManifestSeal) Append(manifestID, keyRef string) error
- func (m *KeyBackupManifestSeal) Seal(manifestID string) (string, error)
- func (m *KeyBackupManifestSeal) Verify(manifestID string) error
- func (m *KeyBackupManifestSeal) Parent(manifestID string) (string, error)
- func (m *KeyBackupManifestSeal) ListEntries(manifestID string) ([]string, error)
- func (m *KeyBackupManifestSeal) AuditEvents(manifestID string) []AuditEvent
- func (m *KeyBackupManifestSeal) Snapshot() ([]byte, error)
- func (m *KeyBackupManifestSeal) Restore(data []byte) error
- func (m *KeyBackupManifestSeal) Stats() SealStats

行为与边界要求：
1. 清单编号唯一；对同一编号重复建草稿只返回原有草稿，不新建第二份，也不改变它已有的范围。
2. 草稿阶段可以追加受管密钥版本；引用不存在的版本返回 ErrKeyNotFound，清单内容一字不动。
3. 同一版本重复追加按幂等处理，返回成功而条目数不变；每次追加都写入审计事件。
4. 封存是一次原子状态迁移：范围、按规范化顺序排好的条目与父链摘要一起参与计算，中途出错则清单留在草稿，不产生半份摘要。
5. 两个请求并发封存同一清单，恰好一个成功，另一个返回 ErrSealConflict，且只存在一份摘要。
6. 已封存清单拒绝追加与改写，返回 ErrManifestSealed 并写入审计事件；范围也不得放宽，范围与封存时不符返回 ErrScopeMismatch。
7. 校验重新计算摘要，而不是读取封存时留下的结果；范围、条目或父链任一被改动都返回 ErrManifestDigestMismatch。
8. 父链指向不存在的清单返回 ErrParentMissing；根清单允许显式空父链，空父链与缺失父链是两种不同状态，不能混为一种。
9. 条目集合相同、加入先后不同时，封存后的摘要必须一致；顺序差异不得影响校验结果。
10. 作废只对已封存清单生效，草稿直接作废返回 ErrInvalidManifest；作废之后的校验一律拒绝。
11. 快照保存清单状态、范围、条目、父链与摘要；恢复时逐项交叉校验，不一致返回 ErrInvalidManifest，现场保持不变。
12. 校验失败必须拒绝后续恢复，并留下审计事件；恢复被拒绝时已有清单不受影响。

硬约束：封存是原子状态迁移且并发只允许一个成功；摘要覆盖范围、规范化排序后的条目与父链；封存后条目集合不可变，追加与改写一律拒绝；快照恢复前后条目与摘要必须连续。

验收以 KeyBackupManifestSeal 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
