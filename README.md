# batch57-go-game-av-03 / subtitle_region_migrator

模块路径：gsb/batch57-go-game-av-03
包名：task
实现文件：subtitle_region_migrator.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-03 导入实现）

## 题面

一条对白刚出现两帧就被从底部搬到顶部注释区，观众还没读完；迁移完成后同一句在上下两个区各占一行；布局改版后旧的迁移计划仍然被执行，字幕落到已经不存在的位置。槽满时迁移只看了行数，没有按目标区剩余窗口重算最短可读帧数。待改模块是 `gsb/batch57-go-game-av-03`，实现文件 `subtitle_region_migrator.go`，包名 `task`，核心类型 `SubtitleRegionMigrator`，负责双显示区的占用、字幕迁移计划、布局代际与占用快照。

公开入口（签名自洽即可，命名与下面一致）：

NewSubtitleRegionMigrator(cfg Config) *SubtitleRegionMigrator
AddRegion(regionID string, rows, cols int) error
Submit(cue Cue) error
Plan(cueID string) (MigrationPlan, error)
Commit(planID string) error
Abort(planID string) error
Occupy(regionID, cueID string) error
Release(regionID, cueID string) error
Regions() []RegionView
InvalidateLayout() error
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：

1. 显示区分为底部对白区与顶部注释区，各自有行数与列宽上限；AddRegion 登记区标识与上限，重复登记同标识同参数幂等，参数冲突返回 ErrMigrationDenied。
2. Submit 把条目放入其首选区；区不存在返回 ErrRegionNotFound，区已满且无法生成迁移时返回 ErrRegionFull；条目标识重复提交以首次内容为准。
3. 区满时 Plan 为目标区生成迁移计划，计划带来源区、目标区、剩余窗口、已显示帧数与欠账；没有可迁移目标返回 ErrMigrationDenied。
4. 生成计划前必须按目标区剩余窗口重算最短可读帧数，容不下时返回 ErrWindowTooShort 并让条目留在原区，不得强行迁移。
5. 目标区行数够但列宽不够时同样不得迁移，列宽按全角两列、半角一列折算，这是第一条容易看漏的边界。
6. 同一时刻一条字幕只能占一个区；Commit 之前原区占用不释放、目标区也不预占，提交成功才一次性移动并保留已显示帧数与欠账。
7. 目标区已经占用同一条目返回 ErrDoubleOccupy；区不存在或条目不存在分别返回 ErrRegionNotFound 与 ErrCueNotFound；提交时目标区窗口不足返回 ErrWindowTooShort。
8. 同一计划只生效一次，重复提交或提交已作废计划返回 ErrPlanNotFound；Abort 让未决计划回到未迁移状态，重复作废不改变两区占用。
9. InvalidateLayout 使布局代际前进并让全部未决计划整体作废；之后提交旧计划返回 ErrPlanNotFound，已生效的迁移与占用保持。
10. 迁移提交与布局失效在同一帧到达时，布局失效优先，计划作废，这是第二条容易看漏的边界；帧内处理顺序必须固定。
11. 分区行数与列宽上限在迁移前检查，迁移不得突破目标区上限；快照保存两区占用、条目顺序、未决计划、布局代际、已显示帧数与欠账。
12. 恢复遇到坏数据返回 ErrInvalidSnapshot 且现有状态不变；恢复后两区占用与未决计划必须与导出前一致；提交、回退、失效与快照之间原子，一次查询看不到半套占用。

硬约束集中在四类：迁移前重算可读帧数，不足则回退原区；同一时刻一条字幕只占一个区；迁移保留已显示帧数与欠账；快照恢复保留两区占用与未决计划。

验收以 SubtitleRegionMigrator 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
