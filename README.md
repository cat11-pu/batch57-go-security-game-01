# batch57-go-game-av-10 / bus_name_barrier

模块路径：gsb/batch57-go-game-av-10
包名：task
实现文件：bus_name_barrier.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-10 导入实现）

## 题面

直播混音台上，同一帧里先删掉一条同名总线又立刻新建同名总线，结果两条总线同时活着，声音叠了一倍；更糟的是，一条旧操作序号晚到的删除把刚建好的新总线也一并带走。现场只能整轨重开。问题落在模块 `gsb/batch57-go-game-av-10` 的文件 `bus_name_barrier.go`，包名 `task`，核心类型 `BusNameBarrier`，负责同名总线的创建栅栏与活跃代际裁决。

公开入口（签名与实现文件一致）：

NewBusNameBarrier(cfg Config) *BusNameBarrier
SubmitCreate(name string, seq int) (Handle, error)
SubmitRemove(name string, seq int) error
Drain(seq int) ([]NameEvent, error)
Recycle(name string) error
Active(name string) (int, bool)
Waiting() []NameView
Seq() int
SetWaitLimit(n int) error
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`Handle{Name, Gen, Waiting}`；`NameEvent{Seq, Name, Gen, Kind}`；`NameView{Name, Seq}`；`Config{WaitLimit}`；`Stats{Names, Active, Retiring, Waiting, Stale}`。名称与代际都用整数表示，视图字段只读。

行为要求：

1. 名称第一次创建时分配代际号，代际号全局单调递增；Active 查询返回当前活跃代际与是否存在，未知名称返回零与 false。
2. 同名已有活跃代际时再次创建报 ErrDuplicateActive；名称不存在时删除报 ErrNameNotFound，删除不存在的代际同样报这个错。
3. 所有操作按操作序号串行裁决，序号必须严格大于已接受的最大序号，否则报 ErrSeqStale；旧序号不得覆盖新状态。
4. 删除把名称置为退役中，旧代际在回收前仍占着名称，但不再接受新创建直接分配；重复删除幂等。
5. 退役中收到创建请求时不报错，返回带等待标记的句柄并进入等待名单；同一名称同时等待的创建按序号排队，最多保留一个待分配代际。
6. 旧代际回收后，等待中的创建按序号分配下一个代际，同一名称任何时刻最多一个活跃代际；分配后等待标记清除，事件里带上新代际号。
7. 等待名单有上限，超过上限的新创建报 ErrNameBusy，不得无限挂起；SetWaitLimit 只接受正数，非法值报 ErrWaitLimit。
8. 删除序号小于创建序号时，删除先作用于旧代际，创建在旧代际回收后分配新代际，不会把新代际一起退役。
9. Drain 按序号升序给出已裁决的名称事件，并推进已结算水位；重复调用同一水位不重复给出事件，回退水位报 ErrSeqStale。
10. Recycle 只回收退役中的旧代际，非退役名称报 ErrNameRetiring，未知名称报 ErrNameNotFound；回收幂等，回收后计数立即更新。
11. 快照保存名称、活跃代际、退役状态、等待句柄、操作序号与结算水位；恢复后查询与计数一致，非法快照报 ErrInvalidSnapshot，重复恢复幂等。
12. 创建、删除、回收与恢复对同一名称原子生效；并发同一帧操作按序号串行，不允许出现两个活跃代际。

硬约束三类：同名操作按单调序号串行，状态原子更新；同一名称最多一个活跃代际，退役中创建只能等待且受上限约束；快照恢复保留名称、代际、等待标记与序号，重复恢复幂等。

 本题只做本地状态机，不依赖网络、真实时钟或外部服务。验收以 BusNameBarrier 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
