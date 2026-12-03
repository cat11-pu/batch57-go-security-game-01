# batch57-go-game-av-17 / resample_join_aligner

模块路径：gsb/batch57-go-game-av-17
包名：task
实现文件：resample_join_aligner.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-17 导入实现）

## 题面

多人联机演播的音视频伴奏轨中途加入，人声已经播出几秒，新轨却从零开始重采样，首个有效输出落在组原点之前，听起来整整错开半拍；混音端想核对前导裁了多少、静音补了多少，成员记录里却查不到；入组计划生成后组原点还在推进，提交时又按旧偏移算了一遍。问题落在模块 `gsb/batch57-go-game-av-17` 的文件 `resample_join_aligner.go`，包名 `task`，核心类型 `ResampleJoinAligner`，负责中途入组的偏移对齐与裁补登记。

公开入口（签名与实现文件一致）：

NewResampleJoinAligner(cfg Config) *ResampleJoinAligner
Prepare(streamID string, inputStart int) (JoinPlan, error)
Join(plan JoinPlan) error
Cancel(streamID string) error
Offset(streamID string) (JoinOffset, bool)
Emitted(streamID string) int
Origin() int
Advance(frames int) error
SetPadLimit(n int) error
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`Config{PadLimit}`；`JoinPlan{StreamID, InputStart, Origin, Trim, Pad}`；`JoinOffset{StreamID, Origin, Trim, Pad}`；`Snapshot` 保存成员、偏移与组原点；`Stats{Streams, Joined, Trimmed, Padded, Canceled}`。样本数用整数表示，查询返回只读副本。

行为要求：

1. 生成入组计划时比较输入起点与组原点：输入起点早于原点就裁掉前导样本，晚于原点就补静音前导，首个有效输出恰好落在组原点，裁补方向由两个起点的差值决定，不靠调用方传值。
2. 裁掉与补齐的样本数登记在成员记录里，Offset 查询返回这两个数，供混音端核对，不得只留总数。
3. 已存在的流重复生成计划报 ErrStreamExists；未知流查询 Offset 或 Emitted 报 ErrStreamNotFound。
4. Join 执行计划，计划字段缺失或已被取消报 ErrPlanInvalid 或 ErrJoinCanceled；同一流并发 Join 只有一个成功。
5. 入组不改变已有成员的余量与已输出数，Join 前后已有成员的 Emitted 必须一致，余量按样本计，入组前后逐成员核对。
6. 输入起点晚于组原点且差额超过补齐上限时拒绝入组并报 ErrPadLimit，不能无限补静音把起点拖到原点。
7. SetPadLimit 只接受非负值，非法值报 ErrPadLimit；调整上限只影响之后的计划，不改已登记偏移。
8. 计划生成后组原点又推进时，Join 按提交时的当前原点重新计算裁补数，不沿用计划里的旧偏移，也不因此报错；只有计划自身字段互相矛盾才报 ErrOriginMismatch。
9. Cancel 取消尚未入组或已入组的流并保留其偏移记录，重复取消幂等；取消后再次 Join 报 ErrJoinCanceled。
10. Advance 推进组原点，回退或推进量为负报 ErrOriginMismatch，推进后 Origin 查询立即反映新值，一次推进对所有成员同时生效。
11. 快照保存成员、入组偏移、裁补数与组原点；恢复后查询与统计一致，非法快照报 ErrInvalidSnapshot。
12. 入组、取消、推进与恢复原子生效；样本计数只由输入起点与原点决定，不依赖真实时钟，重复计算得到同一结果。

硬约束三类：新成员首个有效输出必须落在组原点，早裁晚补且裁补数登记；补齐受上限约束，超限拒绝而不是无限补；快照恢复保留偏移，入组不影响已有成员。

 所有状态迁移、错误码与计数都必须能在单元测试里复现。验收以 ResampleJoinAligner 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
