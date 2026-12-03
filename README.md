# batch57-go-game-dev-08 / field_patch_kit

模块路径：gsb/batch57-go-game-dev-08
包名：task
实现文件：field_patch_kit.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-08 导入实现）

## 题面

试驾关卡里，同一个分区被连贴了两片补片；补片还没撕就开了正式维修，补片最后被当成结构件焊了进去；补片到期后分区完整度没有回落到贴片前的值，贴片当 tick 的冲击还被照常扣了完整度。维修班还发现，撕片之后锁没有立刻释放，同一 tick 开不了正式维修。现在重做落在 gsb/batch57-go-game-dev-08 的 field_patch_kit.go，类型 FieldPatchKit（包名 task），核心对象是临时补片与分区锁。

对外方法按下面的签名来：

- func NewFieldPatchKit(patchLife int) *FieldPatchKit
- func (k *FieldPatchKit) RegisterZone(zoneID string, integrity int) error
- func (k *FieldPatchKit) ApplyPatch(zoneID string, liftTo, tick int) error
- func (k *FieldPatchKit) PeelPatch(zoneID string, tick int) error
- func (k *FieldPatchKit) TickPatches(tick int) error
- func (k *FieldPatchKit) ZoneState(zoneID string) (ZoneView, error)
- func (k *FieldPatchKit) RepairBlocked(zoneID string) bool
- func (k *FieldPatchKit) StartRepair(zoneID string, tick int) error
- func (k *FieldPatchKit) FinishRepair(zoneID string, amount int) error
- func (k *FieldPatchKit) ImpactDuringPatch(zoneID string, force, tick int) error
- func (k *FieldPatchKit) PatchCount() int
- func (k *FieldPatchKit) Snapshot() ([]byte, error)
- func (k *FieldPatchKit) Restore(data []byte) error
- func (k *FieldPatchKit) Stats() PatchStats

行为与边界要求：

1. 构造时补片寿命必须为正，非正返回 FPK_INVALID_LIFE；分区完整度限定在零到一百，越界返回 FPK_INVALID_ZONE，未知分区返回 FPK_ZONE_UNKNOWN。
2. 同一分区最多一片补片：已有补片时再贴返回 FPK_PATCH_STACK，原补片的剩余寿命与分区完整度都不变。
3. 贴片记录贴片前的完整度与剩余寿命，补片期间分区进入锁定；贴片可以在载具行驶中执行，不要求停车。
4. 补片期间该分区的正式维修被拦住，StartRepair 返回 FPK_REPAIR_CONFLICT；必须先撕片才能开正式维修，撕片后同一 tick 允许立刻开始维修。
5. 补片到期的那一 tick 先执行完整度回落再解除锁定，两步在同一 tick 内原子完成：例如贴片前完整度四十、补片期间显示六十，到期回落到四十再扣五的磨损，最终三十五，不能停在六十。
6. 贴片当 tick 内该分区承受的冲击只记入事件计数，不扣分区完整度；之后每 tick 的冲击按普通规则处理，事件计数与完整度分开维护。
7. 撕片立刻解除锁定，完整度停在当前值，不补回也不额外扣减，剩余寿命作废；未知分区上的撕片返回 FPK_PATCH_UNKNOWN。
8. 补片与正式维修共用分区锁：维修进行中贴片返回 FPK_ZONE_LOCKED，撕片同样被拒；锁的变更只由当前持有动作发起。
9. 补片到期与撕片的重复调用都要幂等：已经到期的补片再撕返回 FPK_PATCH_EXPIRED，不重复回落，也不重复扣磨损。
10. TickPatches 的 tick 必须单调不减，倒退返回 FPK_TICK_REGRESSION；同一 tick 内到期多片补片时按分区标识升序处理，保证相同输入结果一致。
11. 快照保存每区完整度、贴片前值、剩余寿命与锁状态；恢复后 ZoneState 与 PatchCount 的结果与快照一致，坏快照返回 FPK_INVALID_SNAPSHOT 且现场不变，恢复不接受已到期却仍锁定的状态。
12. Stats 汇总贴片次数、撕片次数、到期次数、冲击事件计数与维修次数，计数只在实际动作成功后增加。

硬约束有四类：补片寿命归零、完整度回落与解除锁定必须在同一 tick 内原子完成，不允许出现已到期仍锁定或已回落仍显示补片的半状态；快照恢复要完整保留剩余寿命、贴片前完整度与分区锁，坏数据不改动现场；单区一片是硬上限，任何路径都不得叠加第二片；同一 tick 的处理顺序必须确定，到期多片按分区标识升序。第 5、6 条按上述口径处理，不得让到期补片继续遮住完整度。

验收以 FieldPatchKit 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
