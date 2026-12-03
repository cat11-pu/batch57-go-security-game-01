# batch57-go-game-other-09 / ime_hotkey_suppressor

模块路径：gsb/batch57-go-game-other-09
包名：task
实现文件：ime_hotkey_suppressor.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-09 导入实现）

## 题面

玩家在聊天框用中文输入法打名字，按空格选词时角色突然起跳，左右方向键把镜头扫过一大圈；按取消键想放下组字，暂停菜单却同时弹出来；等输入法上屏之后，之前被挡下的按键又被补放一遍，角色连跳两次，输入框之外的快捷键也一起失灵，鼠标点击与手柄按键却正常。范围在模块 `gsb/batch57-go-game-other-09`，文件 `ime_hotkey_suppressor.go`，核心类型 `ImeHotkeySuppressor`，负责在组字期间按来源嵌套地抑制动作热键，并保证取消与提交只作用于组字本身。

需要落地的公开入口：

- func NewImeHotkeySuppressor(owners []string, whitelist []string, maxDepth int) *ImeHotkeySuppressor
- func (s *ImeHotkeySuppressor) Push(owner string) error
- func (s *ImeHotkeySuppressor) Pop(owner string) error
- func (s *ImeHotkeySuppressor) Commit(owner string) error
- func (s *ImeHotkeySuppressor) Suppressing(owner string) (bool, error)
- func (s *ImeHotkeySuppressor) Allow(key string) error
- func (s *ImeHotkeySuppressor) Deny(key string) error
- func (s *ImeHotkeySuppressor) Dispatch(owner, key string) (Verdict, error)
- func (s *ImeHotkeySuppressor) CancelKey(owner string) (bool, error)
- func (s *ImeHotkeySuppressor) AdvanceFrame(tick int64) error
- func (s *ImeHotkeySuppressor) Depth() int
- func (s *ImeHotkeySuppressor) Snapshot() ([]byte, error) 与 Restore([]byte) error
- func (s *ImeHotkeySuppressor) Stats() SuppressStats

行为与边界要求：

1. 来源必须在构造时登记，未登记返回 ErrOwnerUnknown；穿透白名单构造时固定，Allow 只校验某个键能否穿透，不在名单返回 ErrKeyNotAllowed，调用不会扩充名单。
2. Deny 把键登记为动作热键，重复登记幂等；未登记为动作的键按普通文字键处理，不触发动作，同一键重复登记不改变集合。
3. Push 对同一来源按嵌套计数累加，超过构造给出的最大层数返回 ErrAlreadySuppressed；同一来源两次 Push 之后只 Pop 一次，仍处于抑制状态。
4. Pop 计数减一，减到零才解除抑制；计数已为零再 Pop 返回 ErrSuppressionUnbalanced，不能把其他来源的层级抵消掉，不同来源的计数互不抵扣。
5. 抑制期间 Dispatch：白名单键与文字键照常通过；动作键被拒绝，返回抑制判定且动作不执行；被拒的键只记入拒绝回执，不缓存、不在之后补发。
6. 取消键在组字中只取消组字：清空该来源的全部嵌套计数并返回已取消，不打开菜单、不触发动作；没有组字时返回未取消，交由菜单处理。
7. Commit 把该来源计数清零并置为本帧已提交；同一帧随后的按键不再被抑制，也不补发之前被拒的按键，这条最容易被写成缓存放行。
8. 同一帧内已提交的来源再次 Push 返回 ErrAlreadySuppressed；进入下一帧后才允许重新组字。
9. AdvanceFrame 要求帧号递增，重复或更早的帧号不改变任何状态，提交标记在新帧清除，帧号倒退时提交标记与计数保持不变。
10. Depth 返回所有来源的嵌套计数总和；Suppressing 对未登记来源报错，计数为零返回否，总深度随每次 Push 与 Pop 同步变化。
11. 快照保存各来源的计数、提交标记、当前帧号、动作键集合、白名单与拒绝回执；恢复后逐项一致，结构不符返回 ErrInvalidSnapshot 且现场不变。
12. Stats 按来源给出通过、抑制、取消、拒绝的计数，顺序固定；同一输入序列重复执行结果完全相同。

硬约束：抑制按嵌套计数配对；取消键只作用于组字；穿透白名单固定；快照保留嵌套计数；帧序幂等；计数更新原子。

验收以 ImeHotkeySuppressor 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
