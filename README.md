# batch57-go-game-av-04 / subtitle_track_arbiter

模块路径：gsb/batch57-go-game-av-04
包名：task
实现文件：subtitle_track_arbiter.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-04 导入实现）

## 题面

上线后观众反馈：主语言字幕刚显示半句就被次语言顶掉，同一帧里两种语言争一个显示槽，次语言反而分走了更多显示帧；中途切换主语言时，已经播过的分配又被重算，画面明显跳变。请在本工程的 gsb/batch57-go-game-av-04 模块中修复多语言字幕轨的显示分配，文件名 subtitle_track_arbiter.go，类型 SubtitleTrackArbiter，核心对象是语言轨优先级表与共享预算。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewSubtitleTrackArbiter(cfg Config) *SubtitleTrackArbiter
- func (a *SubtitleTrackArbiter) AddTrack(trackID string) error
- func (a *SubtitleTrackArbiter) SetPrimary(trackID string) error
- func (a *SubtitleTrackArbiter) Submit(trackID string, cue Cue) error
- func (a *SubtitleTrackArbiter) Allocate(tick int) ([]Share, error)
- func (a *SubtitleTrackArbiter) Release(trackID, cueID string) error
- func (a *SubtitleTrackArbiter) Budget(trackID string) (int, error)
- func (a *SubtitleTrackArbiter) Remaining(tick int) int
- func (a *SubtitleTrackArbiter) Tracks() []TrackView
- func (a *SubtitleTrackArbiter) Snapshot() (ArbiterState, error)
- func (a *SubtitleTrackArbiter) Restore(s ArbiterState) error
- func (a *SubtitleTrackArbiter) Stats() ArbiterStats

行为与边界要求：
1. 轨道编号唯一，重复添加返回 ErrTrackDuplicate；对未添加的轨道做任何操作返回 ErrTrackNotFound。
2. 未指定主语言时进行分配返回 ErrPrimaryMissing；主语言必须是已添加且未停用的轨道，否则按未找到处理，原主语言保持不变。
3. 每一帧先给主语言分配基础可读预算，再给次语言分配剩余预算；所有轨道的占用之和不得超过该帧的槽预算。
4. 次语言请求超过当前剩余预算时返回 ErrBudgetExceeded，主语言已经占用的行数与显示帧数保持不变。
5. 主语言的分配合计不得低于单行可读下限；剩余不够时优先压缩次语言，而不是削减主语言。
6. 主语言与次语言在同一帧提交且剩余预算只够一条时，次语言只保留单行可读下限，不能整条丢弃。
7. 同一轨道内两条字幕重叠时，按开始帧先后串行分配，两条不共享同一份预算。
8. 切换主语言只影响此后新产生的分配，已经显示过的帧数不回溯、不重算；原主语言按次语言口径参与后续分配，原次语言的占用不自动转正。
9. 释放只对已分配的条目有效：未知轨道返回 ErrTrackNotFound，未知条目返回 ErrCueNotFound；重复释放按幂等处理，不重复归还预算，也不把归还的预算挪给别的轨道。
10. 同一帧号重复分配返回一致结果，更早的帧号不改动任何占用；分配与释放必须原子完成，不能出现一半扣减一半未记的状态。
11. 条目被压缩到零帧仍无法满足可读下限时返回 ErrCueClipped，且不占用任何显示槽，统计里单独记一次裁剪。
12. 快照保存每条轨道的占用、预算余额、主语言标记与已显示帧数；恢复后余额与占用一致，损坏数据返回 ErrInvalidSnapshot 且现场不变。

硬约束：预算总量不得超限，主语言先分配、次语言只能用剩余并保留单行可读下限；切换主语言只作用于新分配，不回溯既有显示帧数；同一帧号分配幂等且结果确定；所有轨道按帧号推进，迟到的帧号不改变任何占用；快照恢复保留每轨占用与预算余额。

验收以 SubtitleTrackArbiter 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

"""bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
"""
