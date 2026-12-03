# batch57-go-game-dev-05 / fuel_grade_mixer

模块路径：gsb/batch57-go-game-dev-05
包名：task
实现文件：fuel_grade_mixer.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-05 导入实现）

## 题面

补给点只备了低标号燃油，几台车加完之后发动机持续爆震，功率掉到一半，拖挂功能却没有被拦住，最后一段坡道差点溜车。维修记录显示油箱里并不是单一标号：先加的高标号被后来补的低标号顶掉，辛烷值按简单平均算高了两档，排空之后旧标号又混进了新油。待改的包是 gsb/batch57-go-game-dev-05，文件名 fuel_grade_mixer.go，主类型 FuelGradeMixer，职责是按体积记录油箱分层、按体积加权计算辛烷值，并据此裁决功率系数与拖挂许可。

对外接口至少包含以下这些，签名需保持自洽：
- func NewFuelGradeMixer() *FuelGradeMixer
- func (m *FuelGradeMixer) RegisterVehicle(id string, spec OctaneSpec, tankLiters float64) error
- func (m *FuelGradeMixer) AddFuel(id string, grade int, liters float64) error
- func (m *FuelGradeMixer) DrainFuel(id string, liters float64) (float64, error)
- func (m *FuelGradeMixer) Blend(id string) (StratumView, error)
- func (m *FuelGradeMixer) Octane(id string) (float64, error)
- func (m *FuelGradeMixer) PowerFactor(id string) float64
- func (m *FuelGradeMixer) TowAllowed(id string) bool
- func (m *FuelGradeMixer) FuelLog(id string) []FuelEvent
- func (m *FuelGradeMixer) Snapshot() ([]byte, error)
- func (m *FuelGradeMixer) Restore(data []byte) error
- func (m *FuelGradeMixer) Stats() MixerStats

行为与边界要求：
1. 标号只接受登记过的取值，未登记标号返回 FGM_GRADE_INVALID；加油量为零或负数同样拒绝，分层不变。
2. 加油量超过油箱剩余空间返回 FGM_TANK_OVERFLOW，整笔拒绝，已存分层与体积不变，不允许先加一部分再报错。
3. 每笔加油按体积记入新的分层，分层保留标号、体积与发生顺序；同一 tick 内的多次加油按调用顺序结算，后到的能看到先到的完整结果。
4. 辛烷值按各分层体积加权：四十升九十五号加四十升九十一号得到九十三；体积为零的分层不参与加权。
5. 混配后辛烷值恰好等于载具需求值时，动力系数为一，拖挂许可为真，不得因为余量为零而误判降档。
6. 辛烷值低于需求时按差值分档：差一以内系数为零点七五，差三以内为零点五，更大为零点二五；只要低于需求就禁止拖挂，拖挂查询返回 FGM_TOW_BLOCKED。
7. 低标号混入后不能靠补高标号直接抵消：高标号只作为新分层增加体积，整体辛烷值仍按全部体积加权，不允许覆盖或删除低标号分层。
8. 排空到零之后再次加油，旧标号不得参与加权：排空后加十升九十八号，辛烷值为九十八，此前分层全部消失。
9. 排空请求超过存量时按存量排空并返回 FGM_DRAIN_PARTIAL，排空后辛烷值按剩余分层重算；排空量小于存量时从最早的分层开始扣减。
10. 加油记录保留每次的体积、标号与 tick，查询按发生顺序返回；快照保存分层顺序与记录顺序，恢复后两者与导出前一致，坏数据返回错误且现场不变。
11. 同一载具的并发加油按到达顺序串行化，最终体积等于各笔之和，任一笔失败不影响已成功的分层；同一快照重复恢复结果一致。

不可让步：加油与混配在同一 tick 内结算；快照必须保持分层顺序与加油记录顺序；辛烷值只由当前体积加权决定，不允许被历史标号污染；单次加油、排空与恢复都要一次性完成，并发查询不能看见半套分层。

验收以 FuelGradeMixer 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
