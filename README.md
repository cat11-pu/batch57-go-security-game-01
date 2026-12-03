# batch57-go-game-other-06 / ime_composition_gate

模块路径：gsb/batch57-go-game-other-06
包名：task
实现文件：ime_composition_gate.go
用例目录：tests/（package task，经 gsb/batch57-go-game-other-06 导入实现）

## 题面

对战聊天最近频繁出现重复发言：玩家在输入框里打完一段中文按回车，消息发出去一条，隔了一瞬又冒出一条一模一样的；有的玩家按了 Esc 取消组字，聊天框却还能把刚才那段再提交一次。测试同学还发现，连续两次开始组字时，第一段虽然看不见了，却仍然能被提交出去；空组字按回车也会生成一条空消息。请在本工程的 gsb/batch57-go-game-other-06 模块中修复输入法组字闸门，文件名 ime_composition_gate.go，类型 ImeCompositionGate，核心对象是组字缓冲 CompositionBuffer 与提交回执 CommitReceipt。

每次组字分配单调递增的组字号，提交必须携带组字号；同一组字号最多落一次，重复提交返回原回执而不新增文本；取消与提交互斥，取消后组字号作废；空组字提交拒绝；提交成功清空缓冲并把焦点交回输入框；同一 owner 已有组字时再次开始会让旧组字作废；快照保存缓冲、组字号水位与已提交回执。

对外接口至少包含：
- func NewImeCompositionGate() *ImeCompositionGate
- func (g *ImeCompositionGate) Begin(owner string) (int, error)
- func (g *ImeCompositionGate) Append(compID int, text string) error
- func (g *ImeCompositionGate) Commit(compID int) (Receipt, error)
- func (g *ImeCompositionGate) Cancel(compID int) error
- func (g *ImeCompositionGate) Pending(owner string) (int, bool)
- func (g *ImeCompositionGate) Buffer(compID int) (string, error)
- func (g *ImeCompositionGate) ReceiptOf(compID int) (Receipt, bool)
- func (g *ImeCompositionGate) NextID() int
- func (g *ImeCompositionGate) Snapshot() ([]byte, error)
- func (g *ImeCompositionGate) Restore(data []byte) error
- func (g *ImeCompositionGate) Stats() GateStats

行为与边界：
1. Begin 要求 owner 非空，空 owner 直接拒绝；成功返回新组字号，组字号从 1 起单调递增，取消、提交与作废都不回收号码。
2. 同一 owner 已有未结束组字时再次 Begin：旧组字立即作废，旧组字号不能再提交，新组字号正常分配；旧组字作废不产生提交回执，也不返回 ErrOwnerBusy。
3. Append 只接受当前有效的组字号：未知或已作废返回 ErrStaleComposition，已提交或已取消返回 ErrCompositionClosed；空文本追加不改变缓冲。
4. 追加内容按到达顺序拼接，编码无关；单段文本为空视为没有输入，累计缓冲仍为空时提交按空组字处理。
5. Commit 携带组字号：未知编号返回 ErrCompositionUnknown；已取消返回 ErrCompositionClosed，已作废返回 ErrStaleComposition，二者按组字号当前状态区分。
6. 缓冲为空或只含空白的组字提交返回 ErrEmptyComposition，不生成回执、不改变状态，可继续追加后再提交。
7. 同一组字号第一次提交成功后即落一次文本并生成回执；再次提交同一组字号返回同一份回执，文本不再落第二次，也不新增消息。
8. 提交成功后清空该组字的缓冲、把状态置为已提交，并把 owner 的焦点交回输入框；之后对同一组字号的追加一律拒绝。
9. Cancel 与 Commit 互斥：已提交的组字号取消返回 ErrCompositionClosed；已取消的组字号提交同样返回 ErrCompositionClosed；取消后组字号作废，不会再被任何入口接受。
10. 重复读取回执 ReceiptOf 与提交返回的是同一份内容，读取多少次都不重新落文本；未提交的组字号读取回执返回不存在。
11. 快照保存每个进行中组字的 owner、组字号、缓冲内容、状态与已提交回执，并保存组字号水位；重启恢复后水位不回退，已提交组字号不会被重新分配，已作废或已取消的组字号不得复活。
12. 快照损坏或版本不符返回 ErrInvalidSnapshot，现场不变；统计按进行中、已提交、已取消、已作废计数，回执列表按组字号升序。

硬约束有三类：同一组字号只落一次文本，提交判断与落文本在同一原子步骤完成；提交与取消互斥，任何并发组合只能有一个结果；组字号水位随快照持久化，恢复后不回退也不重发。第 2、7、10 条按上述口径处理，不得用清空回执或重复分配组字号来回避。

验收以 ImeCompositionGate 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
