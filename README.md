# batch57-go-game-av-01 / subtitle_slot_arbiter

模块路径：gsb/batch57-go-game-av-01
包名：task
实现文件：subtitle_slot_arbiter.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-01 导入实现）

## 题面

播放器试听时发现底部注释字幕会长期占住显示槽：注释一出现就停在那里，正片对白到达后没有可用位置，整段对白被推到可读窗口之外，观众只能看到一行注释。另有三处对不上：高优先级对白抢占注释时，注释已经显示的帧数被清零，补显时从头重播；强制字幕偶尔被普通字幕顶掉；同一槽同一帧还会同时出现两条字幕。代码集中在模块 gsb/batch57-go-game-av-01 的文件 subtitle_slot_arbiter.go，包名 task，核心类型 SubtitleSlotArbiter，职责是按显示槽排布字幕、维护每条字幕的可读帧数预算，并在抢占、释放与恢复之间保持账目一致。

对外入口（与实现文件保持一致）：

NewSubtitleSlotArbiter(cfg Config) *SubtitleSlotArbiter
AddSlot(id string, rows, cols int) error
Submit(cue Cue) error
Advance(tick int) ([]Display, error)
Preempt(slotID, cueID string) error
Release(slotID, cueID string) error
Remaining(cueID string) (int, bool)
Occupant(slotID string) (string, bool)
SetPriority(cueID string, p int) error
Pending() []CueView
Snapshot() ([]byte, error) 与 Restore([]byte) error

需要维持的行为与边界：

1. 槽位按标识唯一登记，行列必须为正数，非法尺寸返回 ErrInvalidWindow；重复登记同一槽位返回 ErrSlotConflict，未登记槽位上的操作返回 ErrSlotNotFound。
2. 每个槽每一帧最多显示一条字幕；同一帧多条候选竞争时，比较顺序固定为优先级从高到低、到达帧从早到晚、标识字典序，只有胜者占用该槽。
3. 同一帧两条同优先级字幕同时到达时，按标识字典序裁决，后到者不覆盖先到者，重复执行顺序不变。
4. 高优先级抢占低优先级，必须等被抢占条目达到配置的最短可读帧数；未达到时抢占不生效，高优先级整体延后到后续帧，不截断也不顶掉对方。
5. 被抢占条目保留已经显示的帧数并形成欠账，后续槽位空出时按欠账补显，补显从剩余帧继续，不从第一帧重播。
6. 强制字幕不参与抢占，也不允许被丢弃或挤出；普通字幕不能占用强制字幕正在使用的槽位，针对强制字幕的抢占返回 ErrForcedProtected。
7. 每帧全场可显示的条目数有上限，超出上限的候选留在待显示集合等待，不丢弃也不越界显示；预算耗尽时提交返回 ErrBudgetExhausted。
8. 重复提交同一标识返回 ErrCueDuplicate；提交引用未登记槽位返回 ErrSlotNotFound；查询未登记标识的剩余帧数返回不存在标记。
9. 调度结果必须确定：相同输入序列在同一帧上的显示名单、顺序与欠账完全一致，不受内部扫描顺序影响。
10. 被抢占条目的欠账超过剩余可显示窗口时，只补显窗口内能容纳的部分，未补帧数单独记录，统计时给出。
11. 快照保存每槽占用、每条字幕已显示帧数、欠账、待显示集合与优先级；恢复非法快照返回 ErrInvalidSnapshot，原来的占用与欠账保持不变。
12. 释放槽位只释放当前占用者；释放对象与实际占用者不符返回 ErrCueNotFound，且不得改动其他槽的账目。

硬性约束：抢占、释放与补显对槽位占用和欠账的改动必须全有或全无，任何时刻读到的账目都不能是半截状态；同一槽同一帧的唯一性与比较顺序必须确定，同一输入重复执行结果一致；每帧显示条数受上限约束，超限只能延后不能丢弃；快照必须完整带回占用、已显示帧数与欠账，恢复后的排布与中断前一致。

验收以 SubtitleSlotArbiter 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./...
```
