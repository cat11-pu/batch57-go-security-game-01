# batch57-go-game-av-16 / resample_phase_group

模块路径：gsb/batch57-go-game-av-16
包名：task
实现文件：resample_phase_group.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-16 导入实现）

## 题面

多轨回放测试时发现，几路分轨各自重采样再混音后，人声出现明显的梳状滤波，左右声道的声像还随时间漂移；单独听每一路都正常，合在一起就错位。排查时还看到：同一段素材连放两遍，错位程度不一样；某一路分轨停掉再打开，时间轴会往回跳一截；两路采样率不同的分轨收进同一组后，整组输出样本序号从零重新开始，混音端再也对不齐。代码集中在模块 gsb/batch57-go-game-av-16 的文件 resample_phase_group.go，包名 task，类型 ResamplePhaseGroup，职责是把多路分轨收进一个相位锁定组，按统一的有理比率与输出样本原点推进，让混音端能直接按序号叠加。

对外入口（与实现文件保持一致）：

NewResamplePhaseGroup(cfg Config) *ResamplePhaseGroup
Lock(inRate, outRate int) error
Join(streamID string, inRate int) (Lane, error)
Leave(streamID string) error
Advance(frames int) ([]BlockPlan, error)
Origin() int
Ratio() (int, int)
LaneState(streamID string) (LaneState, error)
Emitted(streamID string) int
Close() error
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() GroupStats

需要维持的行为与边界：

1. Lock 时校验输入与输出采样率为正整数，构造时校验块大小同样为正整数，非法都返回 ErrInvalidRate；组初始为空，未锁定前调用 Join 或 Advance 返回 ErrGroupNotLocked。
2. 首次 Lock 以约分后的互质比率确立组比率，并把输出原点置零；比率一旦锁定，再次调用 Lock 一律返回 ErrGroupLocked，现有成员、原点与余量都不受影响。
3. Join 要求标识非空且组内不存在，重复入组返回 ErrLaneExists；入组采样率与组比率不一致返回 ErrRatioMismatch，该路不进入组，不占用序号；组关闭后入组返回 ErrGroupClosed。
4. 新成员入组时不做从零累计：相位余量按组原点对齐，已输出数从组当前原点起算，已分配的序号不重排、不回退。
5. Advance 只按组原点统一分配区间：每路本块应输出的样本区间由组计算，计划按标识字典序返回，同一块内各路的起始输出序号相同，混音端可直接按序号相加。
6. 一次 Advance 之后，Origin 的增加量必须等于本块计划输出的样本数；各成员 Emitted 的增加量与其输入侧消耗保持固定有理比，余数留到下一块。
7. 每路只保存相对组原点的相位余量，余量跨块保留、不归零；推进只使用组锁定的比率，不读成员自报的比率，成员侧比率变化不影响已锁定的推进。
8. 成员退出只移除该路并保留其已输出数供查询，组原点不回退、不重置，后续块的输出序号继续单调；对已退出成员再次退出返回 ErrLaneNotFound。
9. 成员在推进中途加入或退出时，已发出的输出序号保持单调，后续块的序号从组当前原点续接，不回填也不重新编号。
10. 组关闭后 Join 与 Advance 都返回 ErrGroupClosed；关闭前已输出的序号、余量与统计仍可查询，重复关闭不产生新错误。
11. 快照保存组的阶段、约分比率、输出原点、每路相位余量与已输出数；恢复非法快照返回 ErrInvalidSnapshot 且不改动现场，恢复后继续推进的序号必须与中断前衔接。
12. 并发调用 Join、Leave 与 Advance 安全：序号分配与余量推进必须整体生效，读取只能看到推进前后的完整状态；并发结果与串行执行一致。

硬性约束：组比率、原点与序号分配是唯一事实来源，成员不得各自累计；入组、退出与推进对原点和余量的改动必须全有或全无；快照必须完整带回原点、比率与每路余量，恢复后的时间轴与中断前完全一致；同一输入序列重复执行，分块与序号逐项相同。

验收以 ResamplePhaseGroup 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
