# batch57-go-game-other-12 / settings_changeset_notifier

模块路径：gsb/batch57-go-game-other-12
包名：task
实现文件：settings_changeset_notifier.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-12 导入实现）

## 题面

游戏内画质面板把阴影质量从低调到高并保存后，三个面板一共收到四次刷新通知，其中光照面板读到的是两次修改之间的旧值，显示仍然停在低档；另一个只关心音效的面板也收到了这次刷新。更怪的是，撤销这次修改时，已经关闭的旧面板又收到一条变更，重新打开后看到的组合和实际保存值对不上。代码在模块 `gsb/batch57-go-game-other-12` 的文件 `settings_changeset_notifier.go`，包名 `task`，核心类型 `SettingsChangesetNotifier`，职责是按前缀分发设置变更、合并同一观察者的通知，并保留每次应用的变更集供事后核对。

对外入口（与实现文件保持一致）：

NewSettingsChangesetNotifier() *SettingsChangesetNotifier
Subscribe(id, prefix string) error
Unsubscribe(id string) error
Apply(changes []SettingChange) (ApplyReport, error)
LastApply() (ApplyReport, bool)
ChangeSet(applyID int) ([]Change, error)
Observers(prefix string) ([]string, error)
Failed() []string
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() NotifierStats
Reset()

需要维持的行为与边界：

1. 订阅标识唯一，重复订阅返回 ErrObserverExists；前缀为空或含非法字符返回 ErrPrefixInvalid；对未登记标识取消订阅返回 ErrObserverUnknown，取消后该标识不再收到任何通知。
2. Apply 接收一批键值，先按旧值算变更集：只有取值真正改变的键进入变更集；整批都没有实际变化时返回 ErrNoChange，不生成变更集、不推进应用序号、也不产生任何通知。
3. 键为空或取值非法（例如画质取值超出允许范围）时整批拒绝，返回 ErrValueInvalid，已生效的设置与订阅关系都不变。
4. 一次 Apply 只生成一个变更集与一个应用序号，序号单调递增；变更集条目按 key 字典序排列；同一批输入紧接着再提交一次，因取值未变返回 ErrNoChange，序号不推进。
5. 只通知前缀匹配的观察者：键 a.b 只命中订阅 a 与 a.b 的观察者，订阅 c 的观察者收不到通知；前缀按段匹配，a 不匹配 ab。
6. 同一观察者在一次应用里最多收到一条合并后的变更：即使它订阅的两个前缀都受影响，也只收到一条，内容是它订阅前缀覆盖的全部变更，顺序仍按 key 字典序。
7. 有键没有实际变化时，这些键不进入变更集，但本次应用仍算合法提交并推进应用序号，报告里给出实际变更条数。
8. 通知按观察者注册顺序发出；某个观察者接收失败不影响已生效的设置，也不中止后续通知，其标识进入失败回执，重复失败只记一次。
9. ApplyReport 给出应用序号、变更条数、已通知观察者数与失败数；LastApply 返回最近一次成功应用的报告，尚未应用时返回 false。
10. ChangeSet 按应用序号查询变更集，序号不存在或超出保留范围返回 ErrApplyNotFound；返回的是副本，调用方改动不影响内部记录。
11. 快照保存订阅关系、应用序号、最近变更集与失败回执，恢复后订阅、序号与查询结果一致，非法快照返回 ErrInvalidSnapshot 且当前状态不变；Stats 给出应用次数、通知次数、失败次数与被合并的条数，Reset 清空订阅与全部计数。

硬性约束：应用一批设置时，变更集生成、序号推进与观察者可见的通知必须全有或全无，任何时刻读到的状态都不能是半截；字典序、注册顺序与合并规则必须确定，同一输入重复执行结果一致；同一批输入重复提交按幂等处理；快照必须完整带回订阅关系、应用序号与最近变更集。

验收以 SettingsChangesetNotifier 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
