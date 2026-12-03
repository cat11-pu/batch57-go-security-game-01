# batch57-go-game-dev-14 / route_checkpoint_track

模块路径：gsb/batch57-go-game-dev-14
包名：task
实现文件：route_checkpoint_track.go
用例目录：tests/（package task，经 gsb/batch57-go-game-dev-14 导入实现）

## 题面

运输考核系统里出现了一件说不通的事：司机绕过第三个检查点直接开到终点，任务照样被判定完成；另一位司机在同一个检查点反复经过，通过记录的时间被一次次刷新，最后连剩余时限的判定也跟着偏移。回看现场数据，检查点没有按序把关，重复经过把旧的通过时刻覆盖掉了，停留时间没算够也照样放行。请在本工程的 gsb/batch57-go-game-dev-14 模块中修复路线检查点序列，文件名 route_checkpoint_track.go，类型 RouteCheckpointTrack，核心对象是检查点序列与通过回执。

任务开启时确定整条路线的检查点顺序，每经过一个点都要留下通过回执，回执里记下通过的那一刻与停留时长。通过序列只增不减，每个点只记一次通过时刻；绕路、跳点、逆序上报都不能让后面的点提前通过。剩余时限从任务开启那一刻起算，绕路不会重置，也不会把已经用掉的时间补回来。

值班同事关心的是三件事：现在通过到第几个点、下一个该去哪个点、还剩多少时间。这三个答案必须能对上，任何一个对不上，运输考核的结果就不可信。任务结束之后再来上报的到达与离开都只能查看，不再改变通过序列。

对外公开的接口至少包含以下这些，签名需保持自洽：
- func NewRouteCheckpointTrack(totalTicks int64) *RouteCheckpointTrack
- func (t *RouteCheckpointTrack) OpenRoute(name string, tick int64) error
- func (t *RouteCheckpointTrack) AddCheckpoint(name string, holdTicks int64) error
- func (t *RouteCheckpointTrack) ArriveCheckpoint(name string, tick int64) error
- func (t *RouteCheckpointTrack) HoldAt(name string, ticks int64) error
- func (t *RouteCheckpointTrack) LeaveCheckpoint(name string, tick int64) error
- func (t *RouteCheckpointTrack) PassedCount() int
- func (t *RouteCheckpointTrack) NextCheckpoint() (string, bool)
- func (t *RouteCheckpointTrack) DeadlineLeft(tick int64) (int64, error)
- func (t *RouteCheckpointTrack) Snapshot() ([]byte, error)
- func (t *RouteCheckpointTrack) Restore(data []byte) error
- func (t *RouteCheckpointTrack) Stats() RouteStats

行为与边界要求：
1. 未登记的路线名或不存在的检查点返回 RCT_CHECKPOINT_UNKNOWN，通过序列保持原样。
2. 检查点必须按顺序通过：跳过前面的点去报后面的点返回 RCT_OUT_OF_ORDER，被跳过的点保持未通过，后面的点也不推进。
3. 重复上报已经通过的点返回 RCT_ALREADY_PASSED，按幂等处理：不刷新该点的通过时刻，不改变通过计数，也不产生新的回执。
4. 逆序上报只写进回执记录，不推进通过序列，不影响下一个待通过的点。
5. 到达检查点后必须停留足够时长才算通过；停留不足返回 RCT_HOLD_SHORT，该点仍停在未通过。
6. 停留时长恰好等于要求值算通过，少一个 tick 就不算，边界上不能取巧。
7. 没有到达就上报离开返回 RCT_OUT_OF_ORDER；离开本身不产生通过回执。
8. 剩余时限从任务开启时刻起算；截止时刻当刻到达检查点仍然有效，超过一个 tick 才判失败。
9. 到达时刻已经超过截止时刻返回 RCT_DEADLINE，任务转入超限失败，之后的上报不再改变结果。
10. 通过序列只增不减，每个检查点最多一条通过回执；同一 tick 内多次上报按幂等处理，结果一致。
11. 通过回执、停留计数与任务开启时刻在同一步内原子更新，读不到半更新状态，并发上报也不能出现两个点同时通过。
12. 快照保存路线名、检查点顺序、每个点的通过时刻与停留计数；恢复后继续上报的结果与未中断时一致，快照损坏返回错误且保持当前状态。

硬约束：通过序列只增不减、每个点只记一次通过时刻；停留时长按 tick 精确判定，边界以恰好等于为通过；剩余时限沿用任务开启时刻，绕路不重置；快照与恢复必须把通过序列与停留计数原样还原。

验收以 RouteCheckpointTrack 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
