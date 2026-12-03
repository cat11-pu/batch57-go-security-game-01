# batch57-go-game-other-15 / settings_persistence_split

模块路径：gsb/batch57-go-game-other-15
包名：task
实现文件：settings_persistence_split.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-15 导入实现）

## 题面

换机之后玩家反馈设置全部被重置：画面质量、音量、操作反转都回到了出厂值，可实际上这些选项在上一台设备上都改过；另一些玩家则相反，旧设备上因为显卡不支持而自动降下来的画质，被原样搬到了新设备上，明明新设备支持更高的档位。再排查发现，手动把某项设成与默认值相同，重启后被当成从未设置过，又被新设备的默认值顶掉；设置文件损坏时读取直接失败，界面停在空白。问题集中在模块 gsb/batch57-go-game-other-15 的文件 settings_persistence_split.go，包名 task，核心类型 SettingsPersistenceSplit，职责是只把用户值写进持久化轮廓，加载时按当前设备能力重新计算生效值，并把持久层与内存层分开保存与恢复。

对外入口（与实现文件保持一致）：

NewSettingsPersistenceSplit(cfg Config) *SettingsPersistenceSplit
SetUser(key, value string) error
Persist() ([]byte, error)
Load(data []byte) (LoadReport, error)
Effective(key string) (string, error)
UserValue(key string) (string, error)
SetDefault(key, value string) error
Missing(key string) (bool, error)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() SettingsStats
Reset() error

需要维持的行为与边界：

1. 设置项按标识登记，未登记标识的读写返回 ErrKeyUnknown；取值必须属于该项允许的集合，否则返回 ErrValueInvalid 且原用户值不变。
2. 持久化只写设置项标识与用户值，生效值不落盘；同一份用户值重复持久化，输出字节稳定，设置项按标识升序排列。
3. 加载时按当前设备能力重新计算生效值，不直接套用上次算出的值；能力不同则同一用户值得到不同的生效值。
4. 轮廓里出现生效值字段时该字段整份丢弃，同一轮廓里的用户值照常保留并重新计算，加载报告中给出 ErrEffectivePresent 标记。
5. 用户值缺失才使用默认值；显式设置成默认值的项 Missing 为 false，从未设置过的项 Missing 为 true，两者必须可区分。
6. 轮廓版本号不认识返回 ErrOutlineVersion，整个轮廓不加载；轮廓截断或校验不符返回 ErrOutlineCorrupt，回退到全部默认并在报告中标记。
7. 损坏轮廓回退时，内存层与持久层一起回到默认，不保留半份数据，也不把损坏内容写回。
8. 加载是整体替换：成功时内存层整体切到新轮廓并重算，失败时原内存状态与已生效值保持不变。
9. 修改默认值只影响缺失项，显式设置过的项生效值不变；默认值本身不写入持久化轮廓。
10. 快照分持久层与内存层两部分，持久层是用户值原文，内存层是重算后的生效值；恢复非法快照返回 ErrInvalidSnapshot，两层都保持原样。
11. Reset 清空全部用户值并回到默认，全部项的 Missing 变为 true，生效值按当前能力重算；统计随之归零。
12. 统计给出设置项数、已设置项数、缺失项数、回退次数与重算次数；同一份数据重复加载，统计与生效值完全一致。

硬性约束按三类处理：加载与回退必须整体生效，失败时不出现一半用户值已替换、一半还是旧的；快照要分两层带回并原样恢复，坏数据不得写入；持久化与重算的结果必须确定且幂等，同一份数据重复加载得到同样的生效值与统计。第 4、5 条按上述口径处理。

验收以 SettingsPersistenceSplit 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。
## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
