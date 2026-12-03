# batch57-go-safety-other-09 / key_backup_restore_guard

模块路径：gsb/batch57-go-safety-other-09
包名：task
实现文件：key_backup_restore_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-other-09 导入实现）

## 题面

一次演练里，三个月前封存的密钥清单被整套恢复，其中两把早已销毁的密钥重新变成了可用状态；另有一把撤销过的密钥，恢复后直接回到活动，绕过了隔离环节。更糟的是，同一份恢复请求里只有一把密钥不满足条件，其余密钥仍然被写回，留下半套状态，查询时还能看到部分新密钥。待改的包是 `gsb/batch57-go-safety-other-09`，实现文件 `key_backup_restore_guard.go`，包名 `task`，主类型 `KeyBackupRestoreGuard`，负责密钥备份清单、恢复凭据、状态恢复、隔离与审计。

对外接口：

NewKeyBackupRestoreGuard() *KeyBackupRestoreGuard
SealManifest(manifestID, tenant, purpose string, refs []KeyRef) (string, error)
IssueGrant(manifestID, tenant, purpose string, expiresTick int) (string, error)
Restore(grantID string, refs []KeyRef, tick int) (RestoreResult, error)
ReleaseQuarantine(ref KeyRef) error
GetKey(ref KeyRef) (KeyView, error)
Destroy(ref KeyRef) error
Revoke(ref KeyRef) error
Snapshot() ([]byte, error)
RestoreState(data []byte) error
Stats() KeyStats
AuditEvents() []AuditEvent

行为与边界：

1. 封存清单时按版本身份排序后计算摘要，租户与用途随清单固定；清单标识为空、集合为空或租户为空返回 ErrManifestNotFound；同一清单重复封存相同集合返回同一摘要，不改动已有摘要。
2. 恢复凭据必须绑定清单摘要、租户与用途：清单不存在返回 ErrManifestNotFound；凭据未知、已撤销或不属于该清单返回 ErrGrantMismatch；凭据到期 tick 小于等于当前 tick 返回 ErrGrantExpired。
3. 恢复前先整体预检：请求集合中任一密钥不满足条件，整套拒绝且不写入任何状态，不允许部分恢复；请求集合为空返回 ErrRestoreDenied。
4. 销毁密钥一律拒绝恢复：集合中出现销毁态返回 ErrKeyDestroyed，整套不写入，其他密钥保持原状态。
5. 撤销密钥不能直接回到活动：预检发现撤销态时，该密钥进入隔离态并写一条审计事件，整套请求仍按不满足处理并返回 ErrKeyRevoked。
6. 隔离释放把密钥从隔离态放回撤销态并写审计事件，撤销态依旧不可用于恢复；对不在隔离态的密钥调用释放返回 ErrRestoreDenied。
7. 活动与宽限密钥按原状态恢复，退役密钥按退役态恢复，不得提升为活动；恢复成功后对应密钥的可用性按恢复后的状态判定。
8. 恢复结果必须能按清单摘要核对：写入过程中若集合与摘要不符，回滚本次全部写入并返回 ErrPartialRestore，不允许留下半套密钥。
9. 凭据在恢复开始后到期时，本次恢复按开始时刻判定仍然有效，但此后不得用它开启新的恢复；同一凭据同时只允许一个进行中的恢复。
10. 请求集合中同一版本重复出现时按版本身份去重，只计一次恢复，不产生重复的恢复计数，也不因为重复而误判冲突。
11. 每次恢复尝试与每次隔离释放都追加审计事件，事件按发生顺序只增不改，包含凭据、清单摘要、结果与时间 tick；被拒绝的请求也要留痕。
12. 快照保存清单、摘要、密钥状态、凭据、隔离标记与审计事件；坏快照返回 ErrInvalidSnapshot 且现有状态不变；恢复后查询结果、审计条数与统计一致；统计按密钥状态计数，恢复次数只计成功恢复。

硬约束有三类：恢复必须整体原子，预检、写入与回滚不能暴露半套状态；凭据校验绑定摘要、租户、用途与到期，缺一项都不能放行；快照恢复要完整保留状态与审计顺序，坏数据不改动现有状态。

验收以 KeyBackupRestoreGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
