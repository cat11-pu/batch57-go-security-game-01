# batch57-go-game-av-05 / subtitle_resume_cursor

模块路径：gsb/batch57-go-game-av-05
包名：task
实现文件：subtitle_resume_cursor.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-05 导入实现）

## 题面

播放器切到后台再回前台时会从本地快照续播，字幕却总是从头再显示一遍：一句已经显示了三分之二的台词，恢复后又从第一个字开始计时；更糟的是被抢占时记下的欠账余额被清零，该补的帧数凭空消失，已完成的台词也被重新放回显示列表，日志里能看到恢复后的已显示帧数被重置为零，欠账余额回到了初始值。问题落在 gsb/batch57-go-game-av-05 的 subtitle_resume_cursor.go，包名 task，核心类型 SubtitleResumeCursor，负责记录每条字幕的显示断点、剩余可读帧数、欠账余额与快照恢复。

公开接口按下面签名：
- func NewSubtitleResumeCursor(cfg Config) *SubtitleResumeCursor
- func (s *SubtitleResumeCursor) Mark(cueID string, shownTicks int) error
- func (s *SubtitleResumeCursor) Snapshot() (ResumeSnapshot, error)
- func (s *SubtitleResumeCursor) Restore(snap ResumeSnapshot) error
- func (s *SubtitleResumeCursor) Resume(cueID string) (ResumeState, error)
- func (s *SubtitleResumeCursor) Complete(cueID string) error
- func (s *SubtitleResumeCursor) Debt(cueID string) int
- func (s *SubtitleResumeCursor) Validate(snap ResumeSnapshot) error
- func (s *SubtitleResumeCursor) Version() int
- func (s *SubtitleResumeCursor) InvalidateLayout() error
- func (s *SubtitleResumeCursor) Stats() Stats

行为与边界：
1. 未登记的条目返回 ErrCueNotFound；已显示帧数必须落在零到该条总可读帧数之间，越界或比上一次小都返回 ErrMarkOutOfRange，且不改任何计数。
2. 已显示帧数只能单调增加；达到可读下限即视为已完成，完成标记一经写入不因恢复回退，再标记返回 ErrCueCompleted，完成操作重复调用结果一致。
3. 快照记录每条显示中条目的已显示帧数、剩余可读帧数、欠账余额、占用槽位与已完成标记，并带上版本号与布局代际。
4. 恢复时显示中的条目按已显示帧数续显，不重新计时；Resume 返回剩余可读帧数与显示中状态，已显示帧数保持不变。
5. 快照生成时刚好达到可读下限的条目，恢复后按已完成处理，不再续显，也不能被欠账补显重新拉回显示。
6. 同一份快照连续恢复两次，结果必须一致：第二次不得再次推进已显示帧数，也不得重复扣减欠账。
7. 已完成标记与欠账余额随快照一起恢复；恢复到显示中状态的条目，欠账只减不增，补显只消耗欠账、不改变可读帧数，补到零为止，不能出现负数。
8. 快照版本与当前版本不一致返回 ErrVersionMismatch，布局代际不一致返回 ErrLayoutMismatch；两种情况下整份快照都拒绝，不能只应用一部分，现有状态保持不变。
9. Validate 只做结构校验，不改变任何状态；结构与版本合法但内容越界的快照返回 ErrSnapshotInvalid。
10. InvalidateLayout 提升布局代际，旧代际快照此后一律拒绝，旧代际的欠账与断点一并作废；新生成的快照使用新代际，正在显示的条目不受影响。
11. 同一帧内多条字幕同时到期时，按条目标识字典序确定显示与占用槽位的次序，结果与逐条串行处理一致；槽位上限以内的条目正常显示，超出上限的排在后续帧，不挤占已经显示的条目。
12. 硬约束：已显示帧数单调、欠账余额单调递减且不为负；快照与恢复必须整体成功或整体不变；同一快照恢复幂等；帧内显示次序确定，槽位占用在恢复后与快照一致。

验收以 SubtitleResumeCursor 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
