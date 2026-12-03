# batch57-go-game-render-15 / tilemap_snapshot_rebuild

模块路径：gsb/batch57-go-game-render-15
包名：task
实现文件：tilemap_snapshot_rebuild.go
用例目录：tests/（package task，经 gsb/batch57-go-game-render-15 导入实现）

## 题面

关卡编辑器做热重载演练时出了状况：切回编辑状态的瞬间，地图只恢复了一半，河岸与路面的接缝整片错位，右侧几块图块还停留在上一次编辑的地形；再触发一次重载，出错的位置又换了一批。进一步排查发现，规则表版本已经换过，旧快照依然被接受；重建过程中报错退出后，地图停在半新半旧的状态，脏块标记也一起丢了。问题集中在模块 gsb/batch57-go-game-render-15 的文件 tilemap_snapshot_rebuild.go，包名 task，核心类型 TileMapSnapshotRebuild，职责是采集与恢复地图快照、维护块脏标记与块代次，并让全量重建与增量重建给出逐格一致的拼接结果。

对外入口（与实现文件保持一致）：

NewTileMapSnapshotRebuild(chunkW, chunkH int) *TileMapSnapshotRebuild
SetCell(x, y, terrain int) error
SetRuleVersion(v int) error
Snapshot() (Snapshot, error)
Restore(s Snapshot, mode string) error
RebuildAll() error
RebuildDirty() error
CellAt(x, y int) (int, error)
DirtyChunks() []ChunkID
Verify(s Snapshot) error
Stats() RebuildStats

需要维持的行为与边界：

1. 块宽高必须为正，否则构造失败；地图坐标越界返回 ErrOutOfBounds，写入非法地形值被拒绝且原格保持不变。
2. 规则表版本必须为正整数，未设置规则版本时不允许采集快照；快照必须同时包含逐格地形、规则表版本、块脏标记与块代次四类内容。
3. 恢复模式只接受全量与增量两种，其他取值返回 ErrInvalidMode，并且不触碰当前地图。
4. 快照里的规则表版本与当前版本不一致时拒绝恢复，返回 ErrRuleVersionMismatch，当前地图、脏标记与代次全部保持原样。
5. 快照内容不完整或校验不通过返回 ErrSnapshotCorrupt；快照内部自相矛盾，例如脏标记与格子内容对不上，返回 ErrInvalidSnapshot，两种情况都不改动现场。
6. 恢复后块代次必须从快照里记录的值继续递增，不能回到零；同一块在恢复后再次变脏时，代次在旧值的基础上加一。
7. 规则表只是追加新规则且不改动已有掩码时，增量重建可以复用旧块结果；是否复用由脏块与规则版本共同决定，复用本身不得改变任何输出。
8. 同一份快照分别按全量与增量重建，所有格子结果逐格一致；块边界处的接缝规则只依赖格子内容与规则版本，不依赖重建走了哪条路径。
9. 重建中途失败返回 ErrRebuildFailed，地图与脏标记回滚到重建前的完整状态，不留下半新半旧的结果。
10. 增量重建只重算脏块，未脏块保持原结果；DirtyChunks 按块坐标先行后列升序返回，同一状态重复查询顺序不变。
11. 重建统计给出覆盖块数与重算格数；同一状态重复重建，统计值保持稳定，不随调用次数累加。
12. Verify 只做校验不写状态，校验通过返回空结果；恢复与重建的每一步对外可见状态要么是旧的要么是新的，不存在中间态。

硬性约束按四类处理：重建的全量或增量路径必须全部成功或整体回滚，失败时地图、脏标记与代次保持重建前的值；快照恢复要带回四类内容，坏数据一律拒绝；全量与增量对同一快照的输出必须逐格一致，同一输入重复执行结果不变；块尺寸、坐标与快照规模受构造上限约束，超限直接拒绝。第 6、7 条按上述口径处理。

验收以 TileMapSnapshotRebuild 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
