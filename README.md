# batch57-go-game-other-11 / settings_capability_resolver

模块路径：gsb/batch57-go-game-other-11
包名：task
实现文件：settings_capability_resolver.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-11 导入实现）

## 题面

低端机玩家把画质调到最高档，进游戏后画面全黑；他改回中档，重启一次又被系统写回最高档，只能反复手动改。另一台机器上，显卡能力未知，设置页直接把最高档当成可用，回写时又把玩家选的中档覆盖掉。代码集中在模块 gsb/batch57-go-game-other-11 的文件 settings_capability_resolver.go，包名 task，核心类型 SettingsCapabilityResolver，职责是把玩家选择的值与实际生效的值分成两层，按能力矩阵裁剪生效值，并且保证回写只落在生效层。

对外入口（与实现文件保持一致）：

NewSettingsCapabilityResolver() *SettingsCapabilityResolver
Declare(key string, values []string) error
SetCapability(key, value, state string) error
SetUser(key, value string) error
Effective(key string) (string, error)
UserValue(key string) (string, error)
Apply() (ApplyReport, error)
Backfill(key string) error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() Stats

需要维持的行为与边界：

1. 键与取值集合必须先声明；未声明键上的操作返回 ErrKeyUnknown，取值不在集合内返回 ErrValueUnknown，同键同集合重复声明幂等。
2. 用户值只能由玩家写入，写入值必须在声明集合内，否则返回 ErrUserValueInvalid；写入用户值不改动生效值，生效值由裁剪算出。
3. 能力状态只有支持、不支持、未知三种；未知一律按不支持处理，不能当成支持。
4. 生效值从用户值出发，能力不支持该值时按固定方向回退到最近的支持值，不跳过中间档，也不越界回弹。
5. 回退只取最近支持值：相邻两档都支持时取较高的一档，即使存在更低的支持档也不影响结果。
6. 某个键没有任何支持值时返回 ErrNoSupportedValue，生效值保持在最后一档合法值，不写入非法值。
7. 能力从支持变为未知时按不支持回退，生效值随之改变，用户值保持玩家选的那个。
8. 能力恢复支持后，生效值自动回到用户值，不需要玩家再次写入，用户值全程没有被改动过。
9. 每个键独立裁剪，一个键不支持不影响其他键；Apply 返回逐键结果，顺序固定按声明顺序，重复执行结果一致。
10. 回写只写生效层，不覆盖用户值；对未声明键或不满足回写条件的键返回 ErrBackfillDenied，拒绝时不产生任何写入。
11. 能力变化只重算生效值并保留用户值；同一能力状态重复设置幂等，不产生额外变化。
12. 快照同时保存用户值、生效值与能力快照；恢复非法快照返回 ErrInvalidSnapshot，恢复后两层值与能力状态必须和中断前一致。

硬性约束：用户值与生效值在同一次操作内一致更新，读到一层新一层旧不允许；用户值只由玩家修改，任何回写与裁剪都不能碰它；回退方向固定为向下取最近支持值，不允许跳档；能力未知按不支持处理；能力快照与两层值必须来自同一次采集，能力变更先落能力快照再重算生效值；快照必须完整带回两层值与能力快照，恢复后重复裁剪得到相同生效值。

验收以 SettingsCapabilityResolver 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
