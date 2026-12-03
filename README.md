# batch57-go-game-dev-10 / fatigue_tracker

模块路径：gsb/batch57-go-game-dev-10
包名：task
实现文件：fatigue_tracker.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-10 导入实现）

## 题面

赛车线上反馈了一件怪事：同一块钣金前五次碰撞都只是凹陷，维修后第六次被轻轻一蹭就整块裂开；另一些分区第一次被撞就掉得特别狠。回看记录，维修把疲劳一起抹平了，疲劳是按碰撞次数而不是按掉血比例累加的，临界之后的扣减也没有放大。请在本工程的 gsb/batch57-go-game-dev-10 模块中修复分区疲劳累积，文件名 fatigue_tracker.go，类型 FatigueTracker，核心对象是分区疲劳与区段更换。

分区从低疲劳走到高疲劳，再到临界；维修只恢复完整度，不消疲劳；更换区段要求完整度低于更换线，换段成功后疲劳清零。疲劳与完整度必须在同一个 tick 内同步更新，快照要连同更换线一起保存，恢复后继续碰撞的结果不能与未中断时出现偏差。

同一块钣金反复维修能把完整度补回来，疲劳却只增不减，玩家做同样的操作，车辆的反应会一次比一次脆。任何一个分区在任意时刻都要能回答三件事：完整度还剩多少、疲劳到了哪一档、下一次冲击会被放大多少，三者对不上就等于账目失真。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewFatigueTracker(cfg FatigueConfig) *FatigueTracker
- func (f *FatigueTracker) Impact(zone string, amount float64, tick int64) (ImpactResult, error)
- func (f *FatigueTracker) RepairZone(zone string, amount float64, tick int64) error
- func (f *FatigueTracker) FatigueOf(zone string) (float64, error)
- func (f *FatigueTracker) IntegrityOf(zone string) (float64, error)
- func (f *FatigueTracker) DamageScale(zone string) float64
- func (f *FatigueTracker) CanSwap(zone string) (bool, error)
- func (f *FatigueTracker) SwapSection(zone string, tick int64) error
- func (f *FatigueTracker) SetSwapLine(zone string, line float64) error
- func (f *FatigueTracker) Snapshot() ([]byte, error)
- func (f *FatigueTracker) Restore(data []byte) error
- func (f *FatigueTracker) Stats() FatigueStats

行为与边界要求：
1. 未登记的分区返回 FT_ZONE_UNKNOWN，完整度与疲劳都不改动。
2. 冲击量非正视为无效冲击，返回成功但不改变完整度与疲劳，也不产生记录。
3. 疲劳按完整度扣减的比例累加，而不是按冲击次数计数：同样的冲击打掉的比例越大，疲劳涨得越快。
4. 疲劳未到放大阈值时扣减系数为 1.0；超过阈值后按配置的放大系数放大扣减。
5. 疲劳恰好等于放大阈值时系数仍为 1.0，只有真正超过阈值才放大。
6. 维修只恢复完整度，不消疲劳；完整度已满时再维修返回 FT_ZONE_FULL，疲劳保持不变。
7. 完整度低于更换线才可换段；恰好等于更换线时允许换段并清零疲劳。
8. 完整度高于更换线时换段返回 FT_SWAP_LINE；同一分区在同一 tick 内重复换段返回 FT_SECTION_LOCKED。
9. 疲劳有上限，达到上限后再受冲击返回 FT_FATIGUE_CAP，完整度保持原值，不再扣减。
10. 更换线可在合法区间内调整，越界返回 FT_SWAP_LINE；调整前的疲劳不被重置。
11. 疲劳与完整度在同一 tick 内同步更新：一次冲击要么两者都生效，要么都不生效，读不到半更新状态。
12. 快照保存每个分区的完整度、疲劳、更换线与最近换段 tick；恢复后继续冲击的结果与未中断时一致。

硬约束：疲劳与完整度在同一 tick 内原子更新；维修只恢复完整度、绝不消疲劳；换段是全量清零疲劳的唯一途径；疲劳上限与更换线随快照保存并在恢复后原样生效。

验收以 FatigueTracker 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
