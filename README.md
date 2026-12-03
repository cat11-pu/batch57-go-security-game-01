# batch57-go-game-dev-04 / fuel_leak_seal

模块路径：gsb/batch57-go-game-dev-04
包名：task
实现文件：fuel_leak_seal.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-04 导入实现）

## 题面

越野车队的油箱在碎石路段被击穿后，一路漏油停在了半山：补片贴上后油表回落明显变慢，可只撑了一小段路又开始漏，司机误以为补片永久有效；同一辆车还有两个漏点，记录里却只按一个漏点扣油。维修间还发现，补片有效期间挂上重载拖车，补片当场被顶开；油表读数与实际余量差着固定一截，调度直接拿未校准的读数估算续航，结果半路熄火。请在本工程的 gsb/batch57-go-game-dev-04 模块中修复油箱泄漏与补片控制，文件名 fuel_leak_seal.go，类型 FuelLeakSeal，核心对象为泄漏位点与补片。

油箱按泄漏位点集合记录漏速，漏速随颠簸强度按逻辑 tick 累加；补片只能覆盖一个漏点，贴上后该点漏速降为零，但补片有固定寿命，寿命到期漏速恢复并叠加一次磨损；补片有效期间禁止拖挂重载。油表按浮子读数显示，读数与实际余量之间存在固定偏差，校准后才允许用于续航估算。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewFuelLeakSeal(initialFuel, gaugeBias float64) *FuelLeakSeal
- func (f *FuelLeakSeal) AddLeakSite(siteID string, ratePerTick float64) error
- func (f *FuelLeakSeal) SetRoughness(level float64) error
- func (f *FuelLeakSeal) ApplyPatch(siteID string, lifeTicks int64) (Patch, error)
- func (f *FuelLeakSeal) RemovePatch(patchID string) error
- func (f *FuelLeakSeal) TickLeak(ticks int64) (LeakReport, error)
- func (f *FuelLeakSeal) CalibrateGauge() error
- func (f *FuelLeakSeal) ReadGauge() (float64, error)
- func (f *FuelLeakSeal) SetTowLoad(load float64) error
- func (f *FuelLeakSeal) Stats() FuelStats
- func (f *FuelLeakSeal) Snapshot() ([]byte, error)
- func (f *FuelLeakSeal) Restore(data []byte) error

行为与边界：

1. 每个泄漏位点记录自己的基础漏速；同一编号重复登记只更新该点参数，不新增第二个点，位点总数保持不变。
2. 每 tick 的漏油量由未封堵位点的漏速之和乘以颠簸系数得出，颠簸系数随强度单调上升；强度为零时按基础漏速扣减。
3. 补片只覆盖一个泄漏位点；该点已有有效补片时再次贴片返回 FLS_PATCH_OCCUPIED，原补片与剩余寿命都不变。
4. 贴片成功后该点漏速立即归零，之后每个逻辑 tick 消耗一点寿命；寿命为一时本 tick 结束前仍按已封堵计算，下一 tick 才恢复漏油。
5. 补片到期后该点漏速恢复，并叠加一次磨损，计入该点基础漏速；对已到期补片调用 RemovePatch 返回 FLS_PATCH_EXPIRED，不重复扣减寿命。
6. 存在有效补片期间设置非零拖挂载荷返回 FLS_TOW_DENIED，载荷保持原值；所有补片解除后拖挂载荷可以正常设置。
7. 一次推进多个 tick 与逐 tick 推进的结果必须一致，扣油按每 tick 累加，余量扣到零为止。
8. 泄漏位点编号未知时贴片或移除补片返回 FLS_LEAK_UNKNOWN，现场不变。
9. 油表读数为实际余量减去偏差；偏差为负时读数高于实际，读数允许为负，不得夹到零，也不得反过来加到余量上。
10. 未校准的读数用于续航估算返回 FLS_GAUGE_DRIFT；CalibrateGauge 记录当前零点，重复校准幂等，校准后再读数按新偏差给出。
11. 漏油扣减与补片寿命消耗在同一 tick 内原子推进，读取任何中间状态都只能看到两者同时生效或同时未生效。
12. 快照保存余量、每个位点的漏速与磨损、各补片剩余寿命、校准状态与拖挂载荷；恢复后继续推进与未中断时一致，非法快照返回 FLS_SNAPSHOT_INVALID 且现场不变。

硬约束有四类：漏油扣减与补片寿命必须按同一 tick 原子推进，不允许先扣油后到期的中间状态；补片寿命按逻辑 tick 推进，同样输入重复推进结果一致；补片有效期与拖挂载荷互斥，任何时刻读取都不会看到两者同时成立；快照必须完整带回每个漏点的漏速、磨损与补片剩余寿命，恢复后行为与中断前一致。

验收以 FuelLeakSeal 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
