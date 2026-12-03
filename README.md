# batch57-go-game-dev-02 / fuel_transfer_rig

模块路径：gsb/batch57-go-game-dev-02
包名：task
实现文件：fuel_transfer_rig.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-02 导入实现）

## 题面

深夜的机坪上，两辆加油车互相转油时出了状况：转出车被抽到见底，接收车的油从箱口溢了一地，值班记录里同一段油量还被记了两遍。现场回放显示，转出方油量跌破储备线后抽油没有停，接收方接近满箱时也没有截断，软管关掉再接管又重复计入了一段油量。请在本工程的 gsb/batch57-go-game-dev-02 模块中修复这套车对车转油控制，文件名 fuel_transfer_rig.go，类型 FuelTransferRig，核心对象为转油会话与软管接口。

整套装置按逻辑 tick 推进，每个 tick 的转出量取双方余量、接收方剩余空间与软管额定值三者的下界。会话经历待接管、已接管、转出中、已完成与已中止几个阶段，油量则分为可转、储备锁定与满箱截断几种状态。维修组希望调用方式保持不变，但每次推进都能复核，中断后能接着上一次继续，快照回放不出现进度倒退。软管接口在接管、开阀与关闭之间切换，同一根软管的状态只能由持有它的会话来改变。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewFuelTransferRig(cfg RigConfig) *FuelTransferRig
- func (r *FuelTransferRig) RegisterVehicle(id string, tankCap, reserve, fuel int) error
- func (r *FuelTransferRig) ParkVehicle(id string, parked bool) error
- func (r *FuelTransferRig) OpenHose(fromID, toID string) (HosePort, error)
- func (r *FuelTransferRig) CloseHose(hoseID string) error
- func (r *FuelTransferRig) StartTransfer(hoseID string) (*TransferSession, error)
- func (r *FuelTransferRig) TickTransfer(sessionID string, ticks int) (TickResult, error)
- func (r *FuelTransferRig) StopTransfer(sessionID string) error
- func (r *FuelTransferRig) ResumeSession(sessionID string) (*TransferSession, error)
- func (r *FuelTransferRig) Snapshot() ([]byte, error)
- func (r *FuelTransferRig) Restore(data []byte) error
- func (r *FuelTransferRig) Stats(sessionID string) (SessionStats, error)

行为与边界要求：
1. 转出与接收两端都必须处于静止且驻车锁定状态，任一端未锁定就开阀返回 FTR_NOT_PARKED，软管不进入占用。
2. 同一根软管同一时刻只服务一个转油会话，第二个请求返回 FTR_HOSE_BUSY，先有会话的进度不受影响。
3. 转出与接收指向同一载具，或同一载具同时出现在两端，返回 FTR_SAME_VEHICLE。
4. 转出方可用油量等于储备线时开阀直接返回 FTR_RESERVE_LOCK；推进过程中可用油量触到储备线，本 tick 不提交任何油量。
5. 接收方剩余空间为零时开阀或推进返回 FTR_TANK_FULL，两端油量与统计都不变。
6. 接收方剩余空间小于本 tick 软管额定流量时，本 tick 只按剩余空间计入，差额单独记为截断量，绝不允许溢出，也不能把差额留到下一 tick 再补。
7. 转出方余量高于储备线却不足一个额定 tick 时，只转出高于储备线的部分，余额继续保留在转出方，会话保持可继续状态。
8. 单个 tick 的两端油量与统计计数一次性提交，不允许出现转出方已减、接收方未加，也不允许两支并发推进同一会话同时成功。
9. 会话中断后已转油量保留；续接只认同一会话编号，未知编号返回 FTR_SESSION_UNKNOWN，续接后的进度不得回退。
10. 快照包含软管占用、会话阶段、两端已转量与截断计数；同一快照重复恢复结果一致，损坏数据返回错误且现场不变。
11. 关闭软管后会话只能中止，已转油量留在统计里，不自动续接，也不重复计入。

验收以 FuelTransferRig 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
