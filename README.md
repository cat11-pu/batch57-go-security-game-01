# batch57-go-game-dev-06 / damage_zone_map

模块路径：gsb/batch57-go-game-dev-06
包名：task
实现文件：damage_zone_map.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-06 导入实现）

## 题面

游戏关卡里一台载具被正面撞了一下，维修记录只登记了前舱一个分区，可吊起来检查时货斗和悬挂的完整度也跟着掉了，底盘甚至直接归零让整台载具趴窝。同一处接触点连续撞两次，相邻分区的扣减重复发生；维修班只修了驾驶舱，别处的完整度也跟着回涨。待修的是本工程的 gsb/batch57-go-game-dev-06 模块，实现文件 damage_zone_map.go，类型 DamageZoneMap，包名 task，职责是把载具分成前舱、驾驶舱、底盘、货斗、悬挂五个区，按冲击接触点结算损伤，并让维修只落在指定分区。

对外接口如下，签名需要自洽：

- func NewDamageZoneMap() *DamageZoneMap
- func (d *DamageZoneMap) RegisterVehicle(vehicleID string, zones []ZoneSpec) error
- func (d *DamageZoneMap) Impact(vehicleID string, point ImpactPoint) (ImpactResult, error)
- func (d *DamageZoneMap) ZoneIntegrity(vehicleID, zone string) (int, error)
- func (d *DamageZoneMap) AdjacentZones(vehicleID, zone string) ([]string, error)
- func (d *DamageZoneMap) RepairZone(vehicleID, zone string, amount int) error
- func (d *DamageZoneMap) ReplaceZone(vehicleID, zone string, newCap int) error
- func (d *DamageZoneMap) IsDisabled(vehicleID string) (bool, error)
- func (d *DamageZoneMap) Towable(vehicleID string) (bool, error)
- func (d *DamageZoneMap) Snapshot() ([]byte, error)
- func (d *DamageZoneMap) Restore(data []byte) error
- func (d *DamageZoneMap) Stats() DamageStats

行为与边界：

1. 注册载具必须给出五个分区、每个区的完整度上限与邻接关系；分区名不在五个之内、邻接指向未知分区、上限非正都返回 DZM_ZONE_UNKNOWN，整次注册作废。
2. 一次冲击只先结算接触点所属的主区；冲击值不超过主区阈值时只扣主区，不向任何相邻区溢出。
3. 冲击值恰好等于溢出阈值时按不溢出处理，只有超出的那一部分才按超出的点数扣到相邻区，等于阈值不得触发邻区扣减。
4. 溢出在主区结算之后发生，每条连接边在一次冲击里最多溢出一次，同一次冲击不得沿两条路径重复扣减同一个区。
5. 相邻区的完整度已经是零时再次收到溢出，只把溢出事件计数加一，不再扣减，也不把负数写进完整度。
6. 任一区完整度归零就把载具标记为失效；失效载具上的冲击返回 DZM_VEHICLE_DISABLED，维修某区回正也不会自动解除失效，必须所有区都不为零。
7. 维修只作用于指定分区，恢复量按本区当前上限截断，超出部分舍弃；试图借维修去恢复别的分区返回 DZM_REPAIR_FORBIDDEN。
8. 分区更换可以改变该区上限，更换后按新件生效；维修只能修到新上限，不能借维修把上限抬高，更换也只影响该区。
9. 冲击结算、失效标记与溢出事件计数在同一次调用里原子完成，并发冲击同一载具的结果与逐条串行一致，不会出现半个区的扣减。
10. 快照保存五个区的完整度、当前上限、邻接边、溢出事件计数与失效标记；恢复遇到坏数据返回 DZM_IMPACT_INVALID，现有状态保持不变。
11. 统计给出载具数、失效数、各区累计扣减与溢出事件数；查询未知载具与未知分区都返回 DZM_ZONE_UNKNOWN，取邻接区按登记顺序给出。

不可让步：一次冲击的分区扣减、失效判定与溢出事件必须在同一时刻整体落地，并发冲击不能读到半套完整度；维修严格按区隔离，任何入口都不能跨区回补；快照要保留完整度、上限、邻接边与失效标记，恢复后的查询结果与导出前一致。

验收以 DamageZoneMap 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
