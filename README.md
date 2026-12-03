# batch57-go-game-av-12 / downmix_mono_compat

模块路径：gsb/batch57-go-game-av-12
包名：task
实现文件：downmix_mono_compat.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-12 导入实现）

## 题面

一套演出扩声系统切到单声道备用输出后几乎听不见人声：立体声监听完全正常，左右电平表都在动，可一按下单声道兼容按钮，能量表瞬间掉到底，只剩一点残响，换回立体声又正常，返场时同一段节目再次出现；现场调音师反复切换单声道与立体声，能量落差始终存在，监听耳机里却听不出左右有问题。问题落在模块 `gsb/batch57-go-game-av-12` 的文件 `downmix_mono_compat.go`，包名 `task`，核心类型 `DownmixMonoCompat`，负责下混权重的单声道兼容校验与采用。

公开入口（签名与实现文件一致）：

NewDownmixMonoCompat(cfg Config) (*DownmixMonoCompat, error)
Propose(source, target string, weights map[string]float64) (WeightSet, error)
Check(set WeightSet, block [][]float32) (FoldReport, error)
Adopt(set WeightSet) error
Reject(set WeightSet) error
Active() (WeightSet, bool)
Smooth(blocks int) error
MonoEnergy(block [][]float32) (float64, error)
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`WeightSet{ID, Source, Target, Weights}`；`FoldReport{MonoEnergy, InputEnergy, FoldRatio, CenterContribution, Pass}`；`Config{FoldFloor, CenterFloor, MaxSmooth}`；`Stats{Proposals, Checks, Adopted, Rejected, BelowFloor, Smooths}`。权重与能量都用浮点数表示，视图字段只读。

行为要求：

1. 构造时布局与声道名必须自洽，权重表缺失声道、出现多余声道或含非有限数值报 ErrWeightInvalid；折叠下限与中置下限必须为正且不超过 1。
2. Propose 校验源与目标的声道集合，返回未激活的候选权重组；同一候选重复提交幂等，返回同一标识，不改变当前采纳的权重。
3. Check 按候选权重把各输入声道折叠到目标声道，计算单声道能量、输入能量和与折叠比；块为空或声道数与布局不符报 ErrLayoutMismatch。
4. 折叠比低于下限时 Pass 为假，Adopt 报 ErrFoldBelowFloor 并保留旧权重；没有旧权重时 Active 返回 false。
5. 折叠比达标但中置贡献低于下限时同样判为不通过，Adopt 报错；不得只看总能量就采用，这正是反相输入被漏放的路径。
6. Reject 把候选标记为被拒，保留旧权重且幂等；对已采纳的权重组调用 Reject 报 ErrWeightInvalid，不得把正在使用的权重撤下。
7. Smooth 在旧权重与新权重之间按块数线性插值，块数范围为零到上限；块数为零表示单块直接采用、不做插值，超范围报 ErrSmoothRange。
8. 左右声道反相的输入（左正右负、幅值相同）折叠后能量接近零，Check 返回低于下限，Adopt 必须拒绝，且不得通过翻转原始声道符号来绕过校验。
9. MonoEnergy 按当前采纳权重计算单声道能量，没有采纳权重报 ErrNoActiveSet；权重调整优先保留中置与环绕贡献，单块内权重不跳变。
10. 快照保存已采纳权重、候选、折叠比与平滑进度；恢复后 Active 与折叠比一致，非法快照报 ErrInvalidSnapshot，重复恢复幂等。
11. 同一时刻最多一个已采纳权重组，采纳与拒绝互斥并按调用顺序生效；并发下 Adopt 不会出现两个生效组，Stats 计数确定。

硬约束三类：折叠下限与中置下限是硬门槛，未达标只能保留旧权重；平滑块数受上限约束，单块内权重不跳变；采纳、拒绝与快照恢复原子生效且幂等。

 并发、恢复与重复提交的行为需要保持确定。验收以 DownmixMonoCompat 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./...
```
