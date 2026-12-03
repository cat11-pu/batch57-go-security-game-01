# batch57-go-game-dev-18 / part_custody_swap

模块路径：gsb/batch57-go-game-dev-18
包名：task
实现文件：part_custody_swap.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-18 导入实现）

## 题面

改版后玩家把一把旧武器的握把拆下来装到另一把同类型武器上，磨损条从四成瞬间回到全新；同一天还有玩家截图，同一个握把同时出现在两把武器上，两把都能正常出手。维修台那边也发现，跨槽位类型的部件被吃了进去，装完两件装备的数据对不上。请在本工程的 gsb/batch57-go-game-dev-18 模块中修复部件归属与换装，文件名 part_custody_swap.go，类型 PartCustodySwap，核心对象是可拆部件与部件归属。

部件是独立实体，自带来源装备、槽位类型和磨损值；它从装备上拆下后磨损原样保留，进入备件区，之后可以装到同槽位类型的另一件装备上。同一部件在同一时刻只能归属一件装备；装入前先校验槽位类型和它当前的归属。换装只重置目标槽位的失效判定缓存，部件自身的磨损不因换装而改变。拆下与装入必须一起完成，任一步失败两边都不改动。

玩家会在两件甚至三件装备之间反复换件，任何时刻都要能回答：部件现在挂在哪、磨损多少、这件装备还差哪些槽。答案必须一致，否则维修台按旧结论报价，玩家按新状态出手，两边就会各说各话。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewPartCustodySwap(cfg CustodyConfig) *PartCustodySwap
- func (p *PartCustodySwap) RegisterPart(partID, slotKind string, wear float64) error
- func (p *PartCustodySwap) Attach(equipID, slot, partID string) error
- func (p *PartCustodySwap) Detach(equipID, slot string) error
- func (p *PartCustodySwap) Install(equipID, slot, partID string) error
- func (p *PartCustodySwap) PartWear(partID string) (float64, error)
- func (p *PartCustodySwap) CustodyOf(partID string) (string, error)
- func (p *PartCustodySwap) SlotKind(equipID, slot string) (string, error)
- func (p *PartCustodySwap) VacantSlots(equipID string) ([]string, error)
- func (p *PartCustodySwap) Stats() CustodyStats
- func (p *PartCustodySwap) Snapshot() ([]byte, error)
- func (p *PartCustodySwap) Restore(data []byte) error

行为与边界要求：
1. 未登记的装备或部件返回 ErrUnknownEquip 或 ErrUnknownPart，两侧状态都不改动。
2. 槽位类型与部件声明的不一致返回 ErrSlotKindMismatch，目标装备与原归属都不改动。
3. 部件已经归属另一件装备时再装入返回 ErrPartInUse，不允许同一部件同时挂两处；从未拆下过的部件直接装入返回 ErrPartNotDetached。
4. 拆下只针对当前装在指定槽位上的部件；槽位空置返回 ErrUnknownPart，两侧状态都不改动。
5. 拆下后部件进入备件区，磨损保持拆下前的数值，不因离开装备而清零。
6. 拆下磨损四成的部件装到另一件同槽位装备后，新装备该槽的磨损仍按四成计算，不能当成全新。
7. 装入成功后原装备该槽位变为空置，原装备的可用性要按新状态重算，不能沿用换件前的结论。
8. 同一部件从第二件再装入第三件时返回 ErrPartInUse，第二件的归属保持不变。
9. 换装只重置目标槽位的失效判定缓存，部件自身磨损全程不变；任何失败都不清缓存。
10. 同一部件在同一 tick 内并发拆下与装入只能有一个生效，另一个必须看到前一个完成后的归属。
11. 快照保存部件磨损、槽位类型、当前归属与备件区标记；恢复后继续换装的结果和未中断时一致；非法快照恢复返回 ErrInvalidSnapshot，当前归属与磨损不变。

硬约束：同一部件同一时刻只归属一件装备；磨损随部件移动，不随装备重置；拆下与装入原子完成，失败不留半态；换装只动目标槽位的缓存。

验收以 PartCustodySwap 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
