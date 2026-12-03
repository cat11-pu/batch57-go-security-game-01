# batch57-go-game-dev-01 / fuel_range_planner

模块路径：`gsb/batch57-go-game-dev-01`
包名：`task`
实现文件：`fuel_range_planner.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-01` 导入实现）

## 题面

山区线路上跑运输的载具连续几次出现同一种故障：仪表显示剩余油量足够撑到下一个补给点，实际却在半路熄火；拖挂的挂车越重、坡度越大，偏差越明显。检修时还发现，制动管路尚未锁定的车被允许起步，已经进入跛行的车仍在挂接新挂车，同一段行程被提交两次时油量被扣了两遍。问题集中在模块 gsb/batch57-go-game-dev-01 的文件 fuel_range_planner.go，类型 FuelRangePlanner，核心对象是燃油预算表 FuelPlan 与拖挂耦合器 TowCoupler，负责载具登记、拖挂质量合成、分段预算、结算与跛行判定。

公开入口：

func NewFuelRangePlanner() *FuelRangePlanner
func (p *FuelRangePlanner) RegisterRig(rigID string, curbMass, tankFuel int) (RigView, error)
func (p *FuelRangePlanner) AttachTrailer(rigID, trailerID string, mass int) error
func (p *FuelRangePlanner) DetachTrailer(rigID, trailerID string) error
func (p *FuelRangePlanner) LockBrakeLine(rigID, trailerID string) error
func (p *FuelRangePlanner) PlanLeg(rigID, legID string, distance, grade, load int) (LegPlan, error)
func (p *FuelRangePlanner) CommitLeg(rigID, legID string, tick int64) (Commit, error)
func (p *FuelRangePlanner) Refuel(rigID string, amount int) (RigView, error)
func (p *FuelRangePlanner) EnterLimp(rigID string) error
func (p *FuelRangePlanner) Snapshot() ([]byte, error)
func (p *FuelRangePlanner) Restore(data []byte) error
func (p *FuelRangePlanner) Stats() PlannerStats

行为与边界：

1. 登记时整备质量与油箱油量必须为正，标识为空或重复登记返回 FPL_INVALID_RIG；未登记的载具做任何操作都返回该错误。
2. 总质量由整备质量、货载质量与已挂接挂车质量合成，挂车质量在挂接时计入，不是发车时才补。
3. 同一载具可以挂多辆挂车，同一挂车不能被两辆载具同时挂接；重复挂接返回 FPL_INVALID_RIG。
4. 挂接后制动管路默认未锁定；未锁定时提交行程返回 FPL_BRAKE_UNLOCKED，只有已锁定的挂车参与牵引。
5. 每段预算按总质量所在档位与坡度系数累加消耗，坡度越大系数越高；预算在规划时固定，之后增减挂车不改变已规划的段。
6. 结算与扣油在同一逻辑 tick 内原子完成：油量足够才扣，不足返回 FPL_INSUFFICIENT_FUEL 且油量不变。
7. 同一段在同一 tick 内重复提交只保留最后一次，油量只扣一次，第二次返回 FPL_DUPLICATE_COMMIT，不叠加扣油。
8. 扣油后剩余油量跌破储备线才进入跛行；恰好等于储备线仍按可行驶处理，不提前跛行，也不动用储备油。
9. 跛行状态下禁止新的挂接与脱开，只允许沿已结算的段继续或加油；加油后余量回到储备线以上自动退出跛行。
10. 跛行时预算按跛行系数放大并限制速度；油量耗尽进入抛锚，抛锚载具只能靠加油恢复，恢复前对任何结算返回 FPL_LIMP_ACTIVE。
11. 快照保存耦合状态、制动管路标记、跛行标记与油量，被破坏的快照整体拒绝且不改动现场；恢复后耦合、跛行与油量与中断前一致，统计按载具、挂接数与抛锚数汇总。

硬约束按四类处理：结算与扣油必须原子完成，不能出现扣了油却没有记录或反过来；同一段的重复提交按逻辑 tick 去重，油量不允许被叠加扣除；储备线与跛行门槛是硬预算，判定恰好等于储备线时按可行驶处理；快照恢复要完整还原耦合、锁定与跛行标记，坏数据不得改动现场。第 7、8 条按上述口径处理。

验收以 FuelRangePlanner 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./... -count=1
```
