# batch57-go-game-other-08 / ime_focus_rollback

模块路径：gsb/batch57-go-game-other-08
包名：task
实现文件：ime_focus_rollback.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-08 导入实现）

## 题面

玩家在过场动画里按 Esc 跳过，动画结束回到聊天界面，输入框里还留着进动画前打的那半句组字；随手按了一次回车，这半句就被当成新消息发了出去。另一个弹窗抢占输入焦点时也有类似现象：弹窗关掉后旧组字还在，接着敲键就把新旧内容拼在一起提交。追查下来，失焦时组字缓冲没有被清掉，焦点归还后旧的组字号仍然有效，切场景这条路径甚至绕过了失焦清理。待改的包是 `gsb/batch57-go-game-other-08`，实现文件 `ime_focus_rollback.go`，包名 `task`，主类型 `ImeFocusRollback`，负责组字缓冲与焦点归属的成对管理、失焦丢弃、缓冲上限和快照恢复。

对外接口：

NewImeFocusRollback(limit int) *ImeFocusRollback
Acquire(owner string) error
Release(owner string) error
Append(owner, text string) error
Buffer(owner string) (string, error)
Commit(owner string) (string, error)
Invalidate(owner string) int
FocusOwnerOf(compID int) (string, error)
CompositionOf(owner string) (int, error)
SetLimit(n int) error
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() ImeStats

行为与边界：

1. 组字必须绑定焦点归属：只有当前焦点持有者可以追加、读取、提交；持有者标识为空返回 ErrOwnerUnknown，焦点被别人持有时返回 ErrFocusHeld，没有任何焦点时返回 ErrNoFocus。
2. 同一持有者在组字过程中再次获取焦点视为重入：不产生第二个组字，组字号沿用原值，已累积的缓冲不保留，直接清空并计入丢弃。
3. 失焦一律丢弃，不自动提交：释放焦点时清空缓冲、把当前组字号记为作废、把未提交字符计入丢弃计数，提交入口随后返回 ErrCompositionGone。
4. 失焦丢弃的字符只进入丢弃统计，不进入已提交字符数与已提交次数；已提交统计只累加真正提交成功的文本。
5. 提交在焦点有效时返回完整缓冲文本，同时清空缓冲、结束当前组字并累计已提交统计；提交后再次提交返回 ErrCompositionGone，缓冲读取为空串。
6. 作废入口把当前组字标记为作废并清空缓冲，返回本次丢弃的字符数；作废后该组字号不可再提交，焦点仍归原持有者，重新获取焦点会开始新的组字。
7. 切场景与弹窗抢占焦点必须走同一条释放路径：两者都按失焦处理，清空缓冲、作废组字、累加丢弃，不允许任一条路径跳过清理。
8. 缓冲有硬上限：追加后超过上限时只保留最近的若干字符，返回 ErrBufferLimit，被截掉的字符计入丢弃；上限由构造参数给出，设置入口只接受正整数，非正返回 ErrBufferLimit 且不改动现有上限。
9. 设置上限只影响之后的追加，已有缓冲不会被追溯裁剪；同一上限重复设置保持幂等。
10. 组字号单调递增且不复用；按组字号查归属时，已作废、已提交或未知的组字号都返回 ErrCompositionGone。
11. 快照保存焦点归属、当前组字号、作废水位、各持有者缓冲与三类计数；恢复遇到坏数据返回 ErrInvalidSnapshot 且现有状态不变；恢复后的归属、缓冲和统计与导出前一致。
12. 焦点切换、缓冲清空与计数更新必须在同一临界区内完成，并发读取不能看到焦点已归还但缓冲还在，或者组字已作废但仍可提交的中间态；统计按焦点、组字数、丢弃字符数与已提交字符数汇总。

硬约束有三类：焦点与组字的状态切换必须原子，不允许出现半失焦；快照恢复要完整保留归属、组字号、作废水位与计数，坏数据不得改动现有状态；缓冲上限是硬预算，任何追加都不能越过。

验收以 ImeFocusRollback 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
