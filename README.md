# batch57-go-game-render-12 / tile_chunk_dirty_tracker

模块路径：gsb/batch57-go-game-render-12
包名：task
实现文件：tile_chunk_dirty_tracker.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-12 导入实现）

## 题面

一张两万格见方的地图在滚屏时出现接缝撕裂：同一帧里连续刷了几笔，靠近块边界的图块重画后和邻块对不上，晚到的重建结果又把新画的内容盖回旧样，玩家拖动镜头就能看到横向错位的条纹。问题落在模块 `gsb/batch57-go-game-render-12` 的文件 `tile_chunk_dirty_tracker.go`，包名 `task`，核心类型 `TileChunkDirtyTracker`，负责格子变更到块脏标记的合并与重建代次。

公开入口（签名与实现文件一致）：

NewTileChunkDirtyTracker(chunkW, chunkH int) (*TileChunkDirtyTracker, error)
SetMapSize(width, height int) error
MarkCell(x, y int) error
MarkRect(x0, y0, x1, y1 int) error
DrainFrame() ([]ChunkID, error)
NextDirty() (ChunkID, bool)
BeginRebuild(id ChunkID) (int, error)
FinishRebuild(id ChunkID, gen int) error
CancelRebuild(id ChunkID) error
Generation(id ChunkID) (int, error)
Snapshot() (Snapshot, error) 与 Restore(Snapshot) error
Stats() Stats

视图：`ChunkID{Row, Col}`；`Snapshot` 保存地图尺寸、块尺寸、脏集合、重建中块与代次、帧号；`Stats{Chunks, Dirty, Rebuilding, Frames, Rebuilds, StaleGenerations}`。块号按行列表示，视图字段只读。

行为要求：

1. 块宽高必须为正，否则构造报 ErrInvalidChunkSize；地图尺寸必须在标脏前设置，宽高非正报 ErrOutOfBounds。
2. 格子按行优先映射到块；MarkCell 越界（负数或超出地图）报 ErrOutOfBounds，合法标脏返回 nil。
3. 标脏一格时，除了它所在的块，还要把它在块边界上的邻格所在的块一并标脏；邻块只用于边界重算，不重复计数。
4. 地图尺寸不被块尺寸整除时，最后一行与最后一列块更小，边界一圈按实际邻格计算，不能引用越界坐标，这是接缝错位的常见来源。
5. MarkRect 包含四角，起点大于终点视为越界报 ErrOutOfBounds；一次矩形横跨多个块时每块只标脏一次，同时每块的边界邻块也要标脏并去重。
6. 同一帧内对同一块重复标脏只保留一个脏标记，DrainFrame 每块只出现一次，返回顺序按块行列稳定升序，并结束本帧、帧号加一。
7. NextDirty 按同样的稳定顺序给出下一个待重建块；没有脏块时返回 false；DrainFrame 之后新标脏的块属于下一帧。
8. BeginRebuild 只接受脏块并取单调递增的代次，块进入重建中；对非脏块报 ErrChunkNotFound，对重建中块报 ErrRebuildInProgress。
9. FinishRebuild 的代次必须等于当前代次，旧代次结果报 ErrStaleGeneration，不能覆盖新代次；成功后块回到干净并记录完成帧号，重复完成报 ErrStaleGeneration。
10. CancelRebuild 把重建中块退回脏态并保留原代次，对非重建中块报 ErrChunkNotFound；Generation 返回当前代次，未知块报 ErrChunkNotFound。
11. 快照保存地图尺寸、块尺寸、脏集合、重建中块与代次、帧号；恢复后 DrainFrame 顺序与计数一致，字段缺失或尺寸不符报 ErrInvalidSnapshot，重复恢复幂等。
12. 标脏、代次推进与重建状态切换原子生效，同一块不会同时处于两个重建；并发标脏不影响确定性顺序，代次只增不减。

硬约束三类：同一帧的脏标记合并与重建代次推进必须原子完成，不允许半更新；输出顺序按块行列确定，同一输入多次运行结果一致；快照恢复保留脏集合、代次与帧号，恢复幂等。

 所有状态迁移、错误码与计数都必须能在单元测试里复现。验收以 TileChunkDirtyTracker 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
