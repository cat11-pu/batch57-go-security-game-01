# batch57-go-game-av-02 / subtitle_roll_window

模块路径：gsb/batch57-go-game-av-02
包名：task
实现文件：subtitle_roll_window.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-02 导入实现）

## 题面

直播回放里的滚动字幕最近很难读：新一句一到，旧句立刻被截断，停留时间明显不够，过一会儿同一句又从等待区冒出来补显示一遍。播放侧还发现，窗口回卷时上一轮的行没有清干净，待显示区塞满后强制句反而被直接丢弃。请在本工程的 gsb/batch57-go-game-av-02 模块中修复滚动窗口的截断裁决，文件名 subtitle_roll_window.go，类型 SubtitleRollWindow，核心对象是滚动窗口游标与截断标记。

滚动窗口按帧推进，新句到达时先比较窗口剩余可读帧数与旧句欠账，再决定立刻截断还是进入等待。旧句在显示中、可截断、已截断与自然结束之间流转，新句在待显示、等待中、显示中与被丢弃之间流转，窗口则按推进、换行、回卷循环。字幕组要求截断有下限、补显不重复、回卷不残留。待显示区里的条目按优先级与到达帧排序，低优先级条目在溢出时先被丢弃，强制条目始终保留；被丢弃的条目要留下可查询的原因。淡出未结束时窗口回卷，淡出仍由旧窗口推进，新窗口不接管旧内容的收尾。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewSubtitleRollWindow(cfg Config) *SubtitleRollWindow
- func (w *SubtitleRollWindow) AddLine(cue Cue) error
- func (w *SubtitleRollWindow) Tick(n int) ([]Line, error)
- func (w *SubtitleRollWindow) Cut(lineID string) error
- func (w *SubtitleRollWindow) Promote() (Display, bool)
- func (w *SubtitleRollWindow) Pending() []LineView
- func (w *SubtitleRollWindow) PendingLimit() int
- func (w *SubtitleRollWindow) SetWordRate(charsPerTick int) error
- func (w *SubtitleRollWindow) Remaining(lineID string) (int, bool)
- func (w *SubtitleRollWindow) Reset() error
- func (w *SubtitleRollWindow) Snapshot() ([]byte, error)
- func (w *SubtitleRollWindow) Restore(data []byte) error
- func (w *SubtitleRollWindow) Stats() WindowStats

行为与边界要求：
1. 重复的句子编号返回 ErrLineDuplicate；未知编号返回 ErrLineNotFound。
2. 字速为零或为负返回 ErrInvalidRate；窗口宽度与行数配置矛盾返回 ErrInvalidWindow。
3. 新句到达时先比较旧句已显示帧数与可读下限，旧句未达下限不得截断，Cut 返回 ErrCutForbidden，新句只能进入待显示序列。
4. 旧句达到可读下限后才允许截断并淡出，淡出期间不再接收新的显示内容。
5. 被截断的句子不再补显，Promote 永远不会第二次返回同一句，避免同句二次出现。
6. 待显示序列有上限，溢出时只丢弃可丢弃的低优先级条目，并记录未显示原因；受保护的强制条目不能被普通条目挤掉。
7. 待显示序列已满时新的强制句到达，可以挤掉低优先级等待项，被挤掉的条目记录未显示原因，而不是让强制句直接失败。
8. 待显示序列按优先级与到达帧排序，同优先级按到达顺序，相同输入每次推进结果一致。
9. 窗口推进到尽头回卷时清空本轮行，不残留上一轮内容；回卷与淡出未结束重叠时，淡出由旧窗口继续推进直到结束。
10. 快照保存窗口游标、待显示序列与截断标记；恢复后三者与快照一致，且已截断的句子不会被重新排入待显示。
11. 快照损坏或版本不符返回 ErrInvalidSnapshot，现场不变；Reset 清空窗口与待显示序列并清除全部截断标记。

验收以 SubtitleRollWindow 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
