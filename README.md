# batch57-go-game-dev-03 / axle_load_hitch

模块路径：gsb/batch57-go-game-dev-03
包名：task
实现文件：axle_load_hitch.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-03 导入实现）

## 题面

卡车模拟的新关卡在测试时出了两处物理问题：玩家把货物装到挂车后段，前轴明显发飘；同一关卡的坡道上，挂车还没置驻车就解耦，挂车顺着坡溜了下去。排查下来，轴荷计算只用了总重，没按前后轴距分配，总轴荷超过上限也照样允许挂接；坡道解耦没有和驻车状态联动；重新挂接时两车高度差超了容差，也没有被拦住。现在重做落在 gsb/batch57-go-game-dev-03 的 axle_load_hitch.go，类型 AxleLoadHitch（包名 task）。

对外方法按下面的签名来：

NewAxleLoadHitch(maxAxleLoad int, alignTolerance int) *AxleLoadHitch
RegisterTractor(id string, frontBase int, rearBase int) error
RegisterTrailer(id string, frontBase int, rearBase int) error
LoadCargo(trailerID string, weight int, offset int) error
ShiftCargo(trailerID string, offset int) error
AlignHitch(trailerID string, heightDiff int) error
LockHitch(trailerID string) error
SetParkBrake(trailerID string, set bool) error
Uncouple(trailerID string, slopeDegrees int) error
AxleLoads(trailerID string) (front int, rear int, err error)
Stats() Stats
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：

1. RegisterTractor 与 RegisterTrailer 登记前后轴距基准，基准不是正数时拒绝登记且保持原状态；牵引车与挂车的轴距基准分别记录，互不覆盖；未登记的挂车参与任何操作返回 ALH_TRAILER_UNKNOWN。
2. LoadCargo 按货物重量与装载偏移计算前后轴荷：偏移以轴距中点为基准，向后为正，货物总重不变时偏移越大后轴份额越大，总轴荷等于前后轴荷之和。
3. 挂车已经锁定挂接时再装载或挪货返回 ALH_CARGO_LOCKED，载荷保持不变。
4. 总轴荷超过上限时拒绝挂接：LockHitch 返回 ALH_AXLE_OVERLOAD，挂接保持未锁定，轴荷记录保留供排查。
5. 总轴荷恰好等于上限时允许挂接，超出一点才拒绝；前后轴荷怎么分不影响这条判定。
6. 对准时高度差恰好等于容差时锁定成功，大于容差 1 毫米即返回 ALH_ALIGN_TOLERANCE。
7. AlignHitch 只记录本次对准的高度差，不改变挂接状态；没有对准就直接 LockHitch 返回 ALH_ALIGN_TOLERANCE；对准记录在解耦后清除，重新挂接必须重新对准。
8. 坡道解耦：坡度大于 0 时挂车必须处于驻车锁定，否则 Uncouple 返回 ALH_PARK_UNSET；平路解耦不要求驻车。
9. 解耦成功后挂车保留独立驻车状态，牵引车一侧解除挂接；解耦不改变挂车上的载荷分布，只解除与牵引车的挂接关系；已锁定状态重复 LockHitch、或未挂接就 Uncouple，都返回 ALH_HITCH_BUSY。
10. 重新挂接同样要求高度差在容差内，否则返回 ALH_ALIGN_TOLERANCE；挂接成功后按当前载荷重新计算轴荷。
11. 轴荷只按当前载荷快照重算：挪货后按新位置算，但不得追溯改写挂接当时记录的轴荷结论，每次挂接只保留最近一次计算。
12. Snapshot 保存轴荷、高度差、挂接状态与驻车标记；Restore 后 AxleLoads 与解锁判定与之前一致；恢复后重复解耦仍按挂接状态拒绝；快照损坏返回错误且不改动当前状态。

硬约束：挂接与驻车状态在同一 tick 内原子切换，并发读轴荷不得看到已锁定但轴荷未算的中间态；同一 tick 内先算轴荷再做挂接判定，两步要么都生效要么都不生效；SetParkBrake 重复置相同值幂等；快照必须同时含挂接与驻车，恢复后逐项可比对。

验收以 AxleLoadHitch 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
