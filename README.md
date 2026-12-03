# batch57-go-game-other-13 / settings_preset_deviation

模块路径：gsb/batch57-go-game-other-13
包名：task
实现文件：settings_preset_deviation.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-13 导入实现）

## 题面

玩家反馈：套用一次高画质预设之后，自己单独调过的两项设置被一起抹掉了；切回自定义预设，那两项也找不回来，只能重新一项项调。更奇怪的是，反复套用同一个预设，设置项的偏离标记还在增加。问题落在模块 `gsb/batch57-go-game-other-13`，文件名 `settings_preset_deviation.go`，核心类型 `SettingsPresetDeviation`，负责预设基准值、玩家单项修改与偏离集合之间的换算。

预设是一组设置项的基准值；应用预设只改跟随项，玩家单独修改过的项记为偏离并保留。切回自定义预设时按偏离集合重建，不恢复出厂值。设置项只有跟随预设与已偏离两种状态。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewSettingsPresetDeviation(factory map[string]string) *SettingsPresetDeviation
- func (s *SettingsPresetDeviation) DefinePreset(id string, values map[string]string) error
- func (s *SettingsPresetDeviation) ApplyPreset(id string) (ApplyReport, error)
- func (s *SettingsPresetDeviation) SetUser(key, value string) error
- func (s *SettingsPresetDeviation) Deviations() []string
- func (s *SettingsPresetDeviation) ClearDeviation(key string) error
- func (s *SettingsPresetDeviation) CurrentPreset() (string, error)
- func (s *SettingsPresetDeviation) Effective(key string) (string, error)
- func (s *SettingsPresetDeviation) Reset() error
- func (s *SettingsPresetDeviation) Snapshot() (Snapshot, error)
- func (s *SettingsPresetDeviation) Restore(Snapshot) error
- func (s *SettingsPresetDeviation) Stats() Stats

行为与边界要求：
1. 预设编号非空、设置项与值均合法；重复定义同名预设且未被应用时按后一次覆盖；已应用过的预设再定义返回 ErrPresetLocked。
2. 未知预设返回 ErrPresetUnknown，未知设置项返回 ErrKeyUnknown，非法值返回 ErrValueInvalid，且都不改动生效值与偏离集合。
3. 应用预设只改跟随项：已偏离的项保持玩家值，不因应用预设被覆盖，报告中同时列出被改动的跟随项与被保留的偏离项。
4. 玩家单项修改把设置项标为已偏离，生效值立即变为玩家值，偏离集合增加该项；重复写入同一值幂等，不重复记录。
5. 应用另一个预设时，已有的玩家偏离项继续保留，不得被算成新偏离，也不得被写回预设基准值。
6. 应用预设本身不产生新的偏离；同一预设连续应用多次幂等，报告为空，偏离集合不变。
7. 清除偏离要求该项确实在偏离集合内，否则返回 ErrDeviationMissing；清除后该项回落到当前预设的基准值，而不是出厂值。
8. 自定义预设按偏离集合重建：偏离项保持玩家值，未偏离项回到最近一次普通预设的基准值，重建后再应用其他预设仍按同样规则处理。
9. 查询生效值时，偏离项返回玩家值，跟随项返回当前预设基准值；偏离集合按设置项名称排序返回副本。
10. 未应用任何预设时查询当前预设返回空与错误；重置清空偏离集合并回到出厂基准值，之后可重新定义与应用预设。
11. 预设、偏离集合与生效值在并发应用、修改与清除时按设置项串行，不得出现一半跟随一半偏离的中间态。
12. 快照保存当前预设、各预设基准值、偏离集合与生效值；恢复时校验三者是否自洽，损坏或矛盾返回 ErrInvalidSnapshot 且现场不变，重复恢复幂等。

硬约束：应用预设只改跟随项；偏离只由玩家单项修改产生；切回自定义按偏离集合重建，清除偏离回落到当前预设值；快照保留预设、偏离与生效值，恢复前后连续。

验收以 SettingsPresetDeviation 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
