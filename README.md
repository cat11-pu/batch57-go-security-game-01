# batch57-go-game-other-14 / settings_runtime_rollback

模块路径：gsb/batch57-go-game-other-14
包名：task
实现文件：settings_runtime_rollback.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-14 导入实现）

## 题面

画质设置改版后，玩家把阴影、抗锯齿与分辨率一起调高，点应用后画面自检没有通过，系统自动回滚——可回滚把玩家刚选的值一并改回了默认，再打开设置面板看到的不是自己选的那组；另外几次只回滚了一半设置项，画面半新半旧；同一帧里连续校验两次，结论还会前后不一致；回滚过一次之后再点应用直接卡在失败状态。请在本工程的 gsb/batch57-go-game-other-14 模块修复设置回滚，文件名 settings_runtime_rollback.go，类型 SettingsRuntimeRollback，核心对象是设置项与运行时校验回执。

设置项有三份值：玩家选的值、已经提交的生效值、本次待校验的候选值。应用新设置时先写候选，运行时检查通过才提交；检查失败按上一份已提交值整组回滚，玩家选的值原样保留。三者不能混在一起，任何时刻查询都要能分开回答。

对外入口（签名与实现文件保持一致）：

NewSettingsRuntimeRollback(cfg RollbackConfig) *SettingsRuntimeRollback
Stage(key, value string) error
Validate(tick int64) (Verdict, error)
Commit() error
Rollback() (RollbackReport, error)
Locked() bool
Effective(key string) (string, error)
UserValue(key string) (string, error)
Reset() error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() RollbackStats

需要维持的行为与边界：

1. Stage 只接受已登记设置项与合法取值，否则返回 ErrValidationFailed，候选集保持原样，不触发回滚，也不改变生效值与用户值。
2. Stage 只写候选生效值，用户值与已提交值都不动；同一设置项重复 Stage 以最后一次为准，候选始终按整组看待。
3. 没有候选时 Validate 与 Commit 都返回 ErrStagedEmpty，不允许空提交，也不进入校验通过态。
4. Validate 在传入 tick 上对整组候选做运行时检查，同一 tick 内重复调用结论一致，通过记 VerdictPass、不通过记 VerdictFail，结论不因调用次数漂移。
5. 校验失败时只把生效值回滚到上一份已提交值，用户值保持玩家所选不变，不随生效值一起回退。
6. 回滚是整组原子操作：要么全部设置项回到上一份已提交值，要么全部保持原样，不出现半组回滚、半新半旧。
7. 一次应用最多回滚一次；同一轮应用内第二次 Rollback 返回 ErrRollbackLimit，不产生任何状态变化。
8. 回滚后进入锁定态，Locked 为 true，Stage 与 Validate 返回 ErrLocked，直到显式 Reset 才能继续。
9. 只有校验通过的候选才能 Commit；未校验或校验失败时 Commit 返回 ErrValidationFailed，已提交后再次 Commit 返回 ErrAlreadyCommitted。
10. Commit 成功后候选并入已提交值，用户值同步为本次候选值，锁定标记清除，回滚计数在下一轮应用重新开始。
11. 快照保存每项的用户值、已提交值、候选值、锁定标记与回滚计数；恢复非法快照返回 ErrInvalidSnapshot，三份值与锁定状态保持不变，恢复后继续应用的结果与未中断一致。
12. Stats 统计暂存、校验通过与失败、提交、回滚、锁定与复位次数，重复查询不改变计数；Reset 清空候选与锁定，不改动用户值与已提交值。

硬性约束：用户值永远不参与回滚，回滚只动生效值；整组回滚全有或全无，读不到半组状态；一次应用内最多回滚一次，回滚后再失败只能进入锁定，不得无限回滚；同一 tick 的校验结果必须确定；快照必须同时带回候选、已提交值与锁定标记，恢复后与中断前一致。

验收以 SettingsRuntimeRollback 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
