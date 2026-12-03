# batch57-go-safety-other-07 / key_backup_scope_guard

模块路径：gsb/batch57-go-safety-other-07
包名：task
实现文件：key_backup_scope_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-other-07 导入实现）

## 题面

密钥托管小组在季度备份时发现，清单混进了不属于本组范围的密钥：按租户标识做范围选择，选了 t1，结果 t10 的密钥也一起进了清单；有些密钥的用途未经授权，却因为范围里写了通配符被一起打包。更严重的是，清单封存后还能追加条目，摘要和实际内容对不上，校验却显示通过。请在本工程的 gsb/batch57-go-safety-other-07 模块中修复密钥备份范围的选择与封存，文件名 key_backup_scope_guard.go，类型 KeyBackupScopeGuard，核心对象是密钥备份清单 KeyBackupManifest 与受管密钥版本 KeyVersion。

密钥备份范围按租户与用途精确选择；租户标识不做前缀或通配匹配，密钥以租户加密钥编号为复合身份；清单创建即冻结所选版本集合，封存后不可追加、不可放宽范围，摘要覆盖排序后的条目。

对外接口至少包含：
- func NewKeyBackupScopeGuard() *KeyBackupScopeGuard
- func (g *KeyBackupScopeGuard) AddKey(tenant, keyID, usage string, version int, state KeyState) error
- func (g *KeyBackupScopeGuard) CreateManifest(scope Scope) (string, error)
- func (g *KeyBackupScopeGuard) Seal(manifestID string) error
- func (g *KeyBackupScopeGuard) AddEntry(manifestID string, keyRef KeyRef) error
- func (g *KeyBackupScopeGuard) NarrowScope(manifestID string, scope Scope) error
- func (g *KeyBackupScopeGuard) Verify(manifestID string) error
- func (g *KeyBackupScopeGuard) Entries(manifestID string) []KeyRef
- func (g *KeyBackupScopeGuard) Digest(manifestID string) (string, error)
- func (g *KeyBackupScopeGuard) AuditEvents(manifestID string) []AuditEvent
- func (g *KeyBackupScopeGuard) Snapshot() ([]byte, error)
- func (g *KeyBackupScopeGuard) Restore(data []byte) error
- func (g *KeyBackupScopeGuard) Stats() GuardStats

行为与边界：
1. AddKey 要求租户、密钥编号与用途非空：租户未登记返回 ErrTenantUnknown，用途不在允许集合返回 ErrUsageNotAllowed，版本非正或状态非法直接拒绝。
2. 密钥身份由租户与密钥编号复合而成；同一编号分属两个租户时是两条独立记录，不得合并或互相覆盖。
3. 同一租户同一编号重复登记按版本推进：新版本高于旧版本才更新，低于或等于旧版本直接拒绝并保留旧值。
4. CreateManifest 按范围精确挑选：租户标识逐字符相等才命中，禁止前缀匹配、通配与大小写折叠；用途同样精确匹配，未授权用途不得入选。
5. 选 t1 时不得把 t10 的密钥带入清单，即使 t10 以 t1 开头；清单记录命中条数与未命中原因，范围外条目永远不出现。
6. 清单创建即冻结所选版本集合：条目按复合身份排序固定，之后新登记或新版本的密钥不会自动进入；条目数有硬上限，超过返回 ErrInvalidManifest，不得静默截断。
7. Seal 之后清单不可变：AddEntry 返回 ErrManifestSealed，重复 Seal 幂等返回成功且不刷新封存时间；封存动作与摘要计算原子完成。
8. NarrowScope 只允许收窄：新范围必须是原范围子集，收窄后条目只能减少；试图放宽返回 ErrScopeWidenDenied，判断在改动前完成，失败不留半更新状态。
9. 每次收窄都写一条审计事件，记录旧范围、新范围与时间；收窄后 Verify 通过且条目数与新范围一致，摘要随条目集合重算。
10. Verify 重算条目摘要并与记录比对：条目被篡改、顺序被改动或父链缺失返回 ErrManifestDigestMismatch；未封存清单只做一致性检查，不宣称摘要有效。
11. 范围里同时出现两个租户且密钥编号相同，按复合身份分别入选，摘要对两条记录分别覆盖；任何按编号去重的合并都视为错误。
12. 快照保存密钥登记、清单条目、范围、封存标记、摘要与审计事件；重启恢复后逐条一致，封存清单保持封存，摘要不重算成新值；坏快照返回 ErrInvalidManifest 且不改动现场；统计按租户、用途与状态汇总。

硬约束有三类：租户与用途精确匹配，选择入口内完成，不允许前缀、通配或大小写折叠；封存后集合不可变，收窄只减不增，放宽给确定错误；摘要覆盖范围、排序条目与父链，快照恢复后逐字节一致。第 5、8、11 条不得用按编号去重或放宽范围来回避。

验收以 KeyBackupScopeGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
