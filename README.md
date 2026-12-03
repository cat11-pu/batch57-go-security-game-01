# batch57-go-game-dev-09 / frame_alignment_rig

模块路径：gsb/batch57-go-game-dev-09
包名：task
实现文件：frame_alignment_rig.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-09 导入实现）

## 题面

赛车游戏的车辆调校台反馈：玩家赛车左前角撞过一次之后，方向盘已经回正，车还是持续往右跑，校准仪读数却说在容差内。拆检发现前后轴中心线夹角不大，但对角差明显，两者合起来的偏移早就超了阈值；另有一次校准前没装夹具就测了数，测出来的偏移直接拿去校准，残余被写成了零，结构性损伤也被当成修好了，操控手感因此完全跑偏。待改的包是 `gsb/batch57-go-game-dev-09`，实现文件 `frame_alignment_rig.go`，包名 `task`，主类型 `FrameAlignmentRig`，负责车架偏移测量、夹具状态、校准残余、跑偏与磨损评估。

对外接口：

NewFrameAlignmentRig() *FrameAlignmentRig
MountJig() error
DismountJig() error
SetSkew(angle, diagonal float64) error
SetStructuralDamage(damage float64) error
Measure() (float64, error)
Align() error
Residual() float64
DriftFactor() float64
WearRate() float64
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() RigStats

行为与边界：

1. 合成偏移等于前后轴中心线夹角的绝对值加对角差的绝对值，两者缺一不可；任一数值非有限或为负返回 FAR_SKEW_INVALID，且不改变已有偏移。
2. 夹具未装时测量返回 FAR_JIG_MISSING；已装时重复装夹具返回 FAR_ALREADY_MOUNTED；未装时卸夹具返回 FAR_JIG_MISSING。
3. 测量必须基于最近一次写入的偏移，重复测量结果一致，两次读数差不超过夹具的重复精度；未写入过偏移时测量返回 0。
4. 校准必须同时满足夹具已装且已经测量过，任一不满足返回 FAR_JIG_MISSING；校准成功把当前残余减半，减半后低于残余下限时钉在下限，返回 nil。
5. 残余下限为 0.2：残余恰好等于下限时再次校准不下降，残余保持 0.2，并返回 FAR_RESIDUAL_FLOOR 表示已到底。
6. 跑偏阈值固定为 1.0：当前偏移不超过阈值时跑偏系数为 1.0，表示不跑偏；超过阈值时系数等于偏移除以阈值，严格大于 1。
7. 校准前的合成偏移恰好等于阈值时跑偏系数为 1.0，不算跑偏；只要比阈值大一点点，系数就大于 1。
8. 磨损率等于跑偏系数的平方：不跑偏时为 1.0，跑偏时随偏移超出量增大，且只增不减。
9. 结构性损伤不能被校准消除：损伤值为正时残余下限提高到损伤值与 0.2 中的较大者，校准后残余不得低于该下限；试图把残余清到下限以下返回 FAR_STRUCTURAL_DAMAGE。
10. 校准一次只生效一次，校准次数单调累加；校准后再次测量读到的是新的残余，而不是原始偏移。
11. 测量结果、残余与校准次数的写入在同一临界区内完成，并发读取只能看到校准前或校准后的完整结果；快照保存夹具状态、夹角、对角差、残余、校准次数与结构损伤，坏快照返回 FAR_SKEW_INVALID 且现有状态不变，恢复后各读数与导出前一致。
12. 统计给出夹具状态、测量次数、校准次数、当前残余、跑偏系数与磨损率，读数按当前状态实时计算，不做缓存。

硬约束有三类：合成与阈值判定必须确定，不允许任何随机或近似抖动；测量与残余写入必须原子，不允许看到半次校准；快照恢复要完整保留夹具与残余，坏数据不改动现有状态。

验收以 FrameAlignmentRig 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
