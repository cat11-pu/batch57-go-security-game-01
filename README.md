# batch57-go-game-dev-17 / fracture_mode_repair

模块路径：gsb/batch57-go-game-dev-17
包名：task
实现文件：fracture_mode_repair.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-17 导入实现）

## 题面

装备磨损系统更新后收到一串反馈：同一件部件修到第三次，判定仍在用第一次的阈值，磨损已经不重却直接判成断裂；另一件早就断裂的部件还能修回完好，磨损与修理次数都像没动过；疲劳已经累积到上限的部件依旧接受修理；更换部件时还会把隔壁槽位的状态一起清掉。代码集中在模块 gsb/batch57-go-game-dev-17 的文件 fracture_mode_repair.go，包名 task，类型 FractureModeRepair，职责是按槽位维护部件磨损、失效模式、修理代次与疲劳，并决定一次修理是否被接受。

对外入口（与实现文件保持一致）：

NewFractureModeRepair(cfg Config) *FractureModeRepair
Impact(equipID string, slot int, amount int) error
WearOf(equipID string, slot int) (int, error)
Judge(equipID string, slot int) (Mode, error)
Repair(equipID string, slot int) error
ReplacePart(equipID string, slot int, partGrade int) error
RepairCount(equipID string, slot int) (int, error)
ThresholdOf(equipID string, slot int) (Thresholds, error)
FatigueOf(equipID string, slot int) (int, error)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() RepairStats

需要维持的行为与边界：

1. 构造时校验首段阈值、末段阈值、疲劳上限、代次折扣与槽位数量都为正，且首段小于末段，非法返回 ErrInvalidConfig；Impact 首次作用于某件装备时登记该装备，之后对从未登记过的装备做查询、修理或更换返回 ErrUnknownEquip。
2. Impact 要求磨损增量大于零，否则返回 ErrNoDamage；槽位编号超出构造范围返回 ErrUnknownSlot；磨损只累加到目标槽位，不波及其他槽位。
3. 失效模式按磨损与阈值判定：低于当前有效首段阈值为完好，达到首段且低于末段为可修复裂纹，达到末段为不可修复断裂；判定只读，不改变磨损。
4. 第 n 代的有效首段与末段阈值由基础阈值按代次折扣等比缩小，向上取整且至少为一；代次越高两级阈值越低，同一磨损值可能在低代次判完好、在高代次判裂纹甚至断裂。
5. Judge 返回当前失效模式，ThresholdOf 返回当前代次生效的两级阈值，两个入口的结果必须自洽；修理次数与疲劳都有独立查询。
6. Repair 只对可修复裂纹生效：完好返回 ErrNoDamage；断裂返回 ErrNotRepairable，且磨损、代次、疲劳与修理次数全部保持不变。
7. 修复成功时在同一个原子步骤里把目标槽位清回完好、磨损归零、代次加一、修理次数加一，并按固定增量累积疲劳；其他槽位的磨损与代次不受影响。
8. 疲劳到达上限后该部件只能更换：处于可修复裂纹但疲劳已满时 Repair 返回 ErrFatigueLimit，磨损、代次与修理次数都不变。
9. 代次单调递增、不得回退；修理次数与代次同步增长；任何失败路径都不推进代次，也不清零磨损。
10. ReplacePart 只对断裂或疲劳已满的部件生效，其它状态返回 ErrNotRepairable；更换后该槽位回到完好，磨损、疲劳、代次与修理次数全部归零，部件品质按传入值登记。
11. 快照保存每件装备每个槽位的磨损、失效模式、代次、疲劳、修理次数与品质；恢复非法快照返回 ErrInvalidSnapshot 且不改动现场，恢复后的判定与中断前一致。
12. 并发调用 Impact 与 Repair 安全：同一部件的磨损累加与模式转换必须整体生效，读取只能看到修理前或修理后的完整状态；不同部件之间的操作互不阻塞。

硬性约束：断裂件修复一律拒绝，失败时磨损与代次都不变；修理代次单调递增，可修复阈值随代次下降，判定必须按当前代次计算；疲劳上限是硬约束，达到上限后只能更换；快照必须完整带回代次、疲劳与各槽失效模式。

验收以 FractureModeRepair 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
