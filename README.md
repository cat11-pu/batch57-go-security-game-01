# batch57-go-game-av-11 / downmix_polarity_guard

模块路径：gsb/batch57-go-game-av-11
包名：task
实现文件：downmix_polarity_guard.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-11 导入实现）

## 题面

上线前的听感验收里，一段标准的环绕声素材下混成立体声后，中置人声几乎听不出来，只剩两侧的音乐；把环绕声道的接线对调后再播，人声才回来。工程里还出现过相反的毛病：明显同相的音轨被判成接反，白白翻了一次极性；某条低频效果声道的相关性一直很低，却被拉进来参与判决，把结论带偏。代码集中在模块 gsb/batch57-go-game-av-11 的文件 downmix_polarity_guard.go，包名 task，核心类型 DownmixPolarityGuard，职责是在下混之前按块测量声道之间的相干度，给出极性标记，并且只在证据充分时翻转支路。

对外入口（与实现文件保持一致）：

NewDownmixPolarityGuard(cfg Config) *DownmixPolarityGuard
Configure(layout string, channels []string) error
Analyze(block [][]float32) ([]PairReport, error)
Decide(channel string) (PolarityMark, error)
Apply(channel string) error
Revert(channel string) error
MonoFoldEnergy(block [][]float32) (float64, error)
InvalidateLayout() error
Marks() []PolarityMark
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() Stats

需要维持的行为与边界：

1. 布局必须先登记；未登记布局上的测量与判决返回 ErrLayoutUnknown，声道名不在当前布局内返回 ErrChannelUnknown。
2. 配置只接受互不重复且非空的声道名；布局一旦变化，此前全部测量与标记立即失效，必须重新采样，旧的标记不能再被应用。
3. 按块逐对统计归一化相关，结果落在闭区间内；同一块重复分析给出相同结果，不随内部遍历顺序变化。
4. 只有相关的绝对值超过配置门限且符号为负，才把该声道标为待翻转；没有过门限时返回 ErrCoherenceLow，极性保持。
5. 相关绝对值高但符号为正时保持原样，不做任何翻转，标记为保持。
6. 同一块里低频效果声道与主声道的相关很低时，该声道不参与判决，按保持处理，不能因为相关低就翻转。
7. 单声道折叠能量低于配置下限时拒绝翻转并返回 ErrMonoFoldLow，折叠检查从通过变为拒绝，极性保持不变。
8. 翻转按声道名字记录，不按声道在列表里的位置；布局内顺序调整后，标记仍跟着原来的声道名走。
9. 翻转只作用于送入主声道的支路，不改变原始声道数据；已经应用过的声道再次应用返回 ErrAlreadyApplied。
10. 没有翻转的声道调用回滚返回 ErrNotApplied，且不得改动其他声道的标记。
11. 相干度门限、折叠下限与最短采样块数都是配置项，越界配置在构造时拒绝；采样块不足时判定为证据不足，按未通过门限处理。
12. 快照保存每个声道的采样结果、相干度、标记与折叠检查结果；恢复非法快照返回 ErrInvalidSnapshot，恢复后的测量与标记必须与中断前一致。

硬性约束：分析与标记、应用与回滚必须在同一临界区内完成，任何时刻读到的标记都不能处于半应用状态；标记跟着声道身份走，不跟位置走；相干度门限与折叠下限是硬门槛，不过门限一律保持；快照必须完整带回测量与标记，布局失效后恢复旧标记无效。

验收以 DownmixPolarityGuard 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
