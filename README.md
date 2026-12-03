# batch57-go-game-dev-07 / repair_procedure_bay

模块路径：gsb/batch57-go-game-dev-07
包名：task
实现文件：repair_procedure_bay.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-07 导入实现）

## 题面

赛车游戏的维修工坊按四道工序修完一辆玩家赛车，复检通过放行，出场就异响；拆开一看，装上去的零件规格和原装对不上，磨损也过了线；还有的记录被复检打回后没有回到拆解前的状态，零件白扣，拆解记录也跟着丢了；同一张维修记录甚至被交付了两次，赛道结算里却只算了一次。范围在模块 `gsb/batch57-go-game-dev-07` 的文件 `repair_procedure_bay.go`，包名 `task`，核心类型 `RepairProcedureBay`，负责开单、拆解、装件、校准、复检、返工与交付，并保留零件清单、拆解记录与统计。

需要落地的公开入口：

NewRepairProcedureBay(maxWear int, tolerance float64) *RepairProcedureBay
OpenOrder(id, device, specCode string) error
Disassemble(order string) error
InstallPart(order, partID, slot string, critical bool) error
Calibrate(order string, residual float64) error
Inspect(order string) error
Rework(order string) error
Deliver(order string) error
Parts(order string) ([]PartView, error)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() RepairStats

行为与边界：

1. 维修记录编号唯一，重复开同一编号只保留第一次登记的设备与规格代号并返回已存在；设备为空、规格代号为空都整笔拒绝；开单后设备与规格代号不能再改。
2. 工序严格按拆解、更换、校准、复检推进，跳步报工序错，记录停在原工序、已消耗的零件不退回；同一步重复执行不重复推进、不重复扣件。
3. 只有已拆解记录能装件；未拆解直接装按工序错拒绝，记录与零件都不变；回退后的记录要先重新拆解才能装件。
4. 零件带规格代号与磨损量；规格代号与设备登记的原装规格不符时拒绝装配，整笔不改，零件仍留在清单外。
5. 磨损量不超过上限的零件可装任意位置；超过上限只能装非关键位，关键位拒装；恰好等于上限仍算可用，超出一点即拒，非关键位同样按上限卡。
6. 同一位置重复装配以最后一次为准，旧件不退回；位置编号未登记整笔拒绝；关键位与非关键位在开单时固定。
7. 校准只在已更换后允许，写入一个残留误差；负值按绝对值记，重复校准覆盖旧值、不累加，校准次数单独计数。
8. 复检要求残留误差不超过容差：恰好等于容差判通过，超出一点判失败；通过后进入已复检，失败原因按工序归类。
9. 复检失败回退到拆解前的状态，拆解记录保留供查，本次消耗的零件不返还，残留误差清零，记录可重新走工序。
10. 只有已复检记录能交付；交付后记录关闭并转为只读，再次交付报已关闭；回退后的记录不能交付。
11. 统计给出各工序次数、失败次数、交付次数与零件消耗量，计数只增不减，回退不清零；零件消耗按实际装配成功计。
12. 快照保住工序、零件清单、残留误差、拆解记录、交付标记与全部计数；恢复后继续推进的结果须与未中断时一致。

硬约束：工序推进与零件消耗在同一帧原子完成，读不到半更新状态；工序顺序与交付都幂等；磨损上限与容差取构造参数且固定；快照必须保住残留误差。

验收以 RepairProcedureBay 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
