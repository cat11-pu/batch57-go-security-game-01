# batch57-go-game-av-15 / downmix_hysteresis_guard

模块路径：gsb/batch57-go-game-av-15
包名：task
实现文件：downmix_hysteresis_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-15 导入实现）

## 题面

车载音响在路口等灯时出现规律性的音量起伏：同一段音乐大约每两秒弱一下再回来，持续十几秒后消失；用测试信号复现，发现左右声道的相干度就在门限附近上下抖动，极性判决跟着起伏逐块翻转，下混输出被反复抵消。另有两处对不上：相关值刚好落在门限上时也被算作超过门限；保存状态再恢复之后，滞回计数从零重新累计，原本已经稳定的声道又开始抖；切换声场布局后，旧计数仍被沿用。问题集中在模块 gsb/batch57-go-game-av-15 的文件 downmix_hysteresis_guard.go，包名 task，核心类型 DownmixHysteresisGuard，职责是用双门限与连续块窗口做极性判决的滞回，并在布局变化与状态恢复时保持计数与标记一致。

对外入口（与实现文件保持一致）：

NewDownmixHysteresisGuard(cfg Config) *DownmixHysteresisGuard
SetThresholds(enter, exit float64, blocks int) error
Observe(channel string, coherence float64) (Decision, error)
State(channel string) (HysteresisState, error)
Apply(channel string) error
Reset(channel string) error
InvalidateLayout() error
Counters() map[string]int
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() GuardStats

需要维持的行为与边界：

1. 上门限必须大于下门限，否则返回 ErrThresholdOrder；连续块数必须为正，否则返回 ErrWindowInvalid。
2. 相干度取值超出负一到正一返回 ErrCoherenceRange，本次观察不计入计数，也不改变当前标记。
3. 未登记声道上的观察、应用、复位与状态查询返回 ErrChannelUnknown；声道由构造配置给出，数量受配置上限约束。
4. 连续负相关未达到窗口块数时保持不翻转；计数逐块累计，每一块的判决只依赖当前标记与计数。
5. 达到窗口块数后翻转，随后相关值回正但未达到退出窗口时保持翻转，不中途回退。
6. 相关值恰好等于上门限时不进入候选，恰好等于下门限时也不退出候选；门限相等一律按未达到处理。
7. 进入与退出各用一段独立窗口计数，方向中途反转时该段计数清零重新起算；计数上限就是窗口块数，任何时刻不超过窗口。
8. 声场布局变化时清空每个声道的滞回计数，但已经应用的极性标记保留；之后的重新确认需要凑满完整窗口。
9. 应用只对已达候选且满足窗口的声道生效，未达候选返回 ErrNotCandidate，并且不改变任何标记与计数。
10. 判决结果确定：同一段相干度序列重复回放，翻转发生在同一块，最终标记与计数完全一致，不受观察调用顺序之外的因素影响。
11. 快照保存每个声道的计数、当前标记、门限与窗口配置；恢复后不重新累计也不重复翻转，坏快照返回 ErrInvalidSnapshot 且现场不变。
12. 统计给出每个声道的观察块数、翻转次数与处于候选的块数；Reset 只清该声道的计数与标记，门限配置保留。

硬性约束按四类处理：计数与标记的更新必须一起生效，观察或恢复失败时两者都停在旧值；快照要带回计数、标记与门限，恢复后的确认状态与中断前一致；判决完全确定，同一序列重复回放结果一致；计数受窗口块数上限约束，超过窗口不再累加。第 6、8 条按上述口径处理。

验收以 DownmixHysteresisGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
