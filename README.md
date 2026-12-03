# batch57-go-game-dev-16 / part_wear_attribution

模块路径：gsb/batch57-go-game-dev-16
包名：task
实现文件：part_wear_attribution.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-16 导入实现）

## 题面

对战里举盾格挡，护手完好，刀刃却先断了；同一段冲击在统计里被记了两遍，磨损直接翻倍；换成不认识的伤害类型，系统不报错，默默按钝击记到护手和护肩。范围在模块 `gsb/batch57-go-game-dev-16` 的文件 `part_wear_attribution.go`，包名 `task`，核心类型 `PartWearAttribution`，负责装备登记、冲击归因、磨损累计、部件判定、修复更换、快照恢复与统计。

需要落地的公开入口：

NewPartWearAttribution(cfg WearConfig) *PartWearAttribution
Impact(equipID, impactID, slot, damageType string, amount float64, deflected bool) (ImpactResult, error)
WearOf(equipID, slot string) (float64, error)
TotalWear(equipID string) (float64, error)
Judge(equipID, slot string) (PartState, error)
Repair(equipID, slot string, amount float64) error
ReplacePart(equipID, slot, partGrade string) error
Availability(equipID string) ([]SlotView, error)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() WearStats

行为与边界：

1. 装备编号唯一，登记时四个槽位（刀刃、护手、护肩、锁环）同时建立并与装备绑定，每个槽位带各自的失效阈值；未知装备与未知槽位整笔拒绝，不产生任何磨损。
2. 冲击按伤害类型归因到规定槽位：斩击记刀刃，钝击记护手与护肩，穿刺记锁环；钝击同时落在护手与护肩时两槽各自按全额累计，同一次冲击不得记到规定之外的槽位。
3. 带偏转标记的格挡冲击只记护手并全额计入，刀刃一律不动，即便同时标注了斩击类型。
4. 未知伤害类型整笔拒绝并报未知类型，四槽磨损都不变；伤害类型已知但与槽位不匹配时同样拒绝，不静默改记到别的槽位。
5. 冲量必须为正；零值与负值报无效冲量，四槽不变；冲量按原值累加，不做四舍五入。
6. 同一冲击编号只登记一次：重复提交返回第一次的归因结果与当时冲量，本次带来的冲量不入账，磨损不再增加。
7. 同一装备同一刻的多段冲击按冲击编号区分，编号不同才累计；编号相同视为同一事件，不论提交几次。
8. 磨损值单调不减，任何入口都不得写回更小的值；修复只能通过 Repair 降低磨损，降低量不得超过已记录值。
9. 部件状态按磨损与失效阈值判定：完好、磨损中、失效；恰好等于阈值判失效，失效后再冲击只累加数值，不重复置状态，也不把状态回退为磨损中。
10. 更换部件把该槽磨损清零并按部件品级重设失效阈值，其余槽不受影响；品级未登记整笔拒绝，槽位与装备都不变。
11. 可用性按四槽给出：任一槽失效整件不可用，其余槽按失效阈值减当前磨损给出剩余可承受冲量，剩余量不允许为负。
12. 统计按槽位分别累计冲击次数与磨损总量，计数只增不减；快照保住各槽磨损、已登记冲击编号、部件品级与全部统计，恢复后归因结果与未中断时一致。

硬约束：冲击编号登记与磨损累加在同一临界区内原子完成，读不到半更新状态；同一冲击编号幂等，重复提交返回原结论；磨损单调不减；快照必须保住已登记冲击编号。

验收以 PartWearAttribution 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
