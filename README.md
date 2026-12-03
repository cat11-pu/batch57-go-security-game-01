# batch57-go-game-av-08 / bus_rebind_txn

模块路径：gsb/batch57-go-game-av-08
包名：task
实现文件：bus_rebind_txn.go
用例目录：tests/（package task，经 gsb/batch57-go-game-av-08 导入实现）

## 题面

混音侧换总线时出过一次明显的错位：声部从旧总线改挂新总线，目标在预留之后进入退役，提交却没被拦住，结果声部一边挂在已退役的总线，一边还留着旧绑定；另几次更糟，旧绑定先被解除，提交失败后声部两条总线都不在，声音直接消失。请在本工程的 gsb/batch57-go-game-av-08 模块中修复声部换总线的事务，文件名 bus_rebind_txn.go，类型 BusRebindTxn，核心对象是重绑定事务与两侧绑定计数。

换总线按事务推进：先为目标总线预留一个绑定名额，再在提交阶段解除原绑定并落新绑定，失败则整体回退。事务在已创建、已预留、已提交与已回退之间流转；声部始终最多只有一条有效绑定。提交后原总线计数减一、目标总线加一，两侧在同一时刻对外可见。快照要保留未决事务与两侧计数。

对外的公开接口至少包含以下这些，签名需保持自洽：
- func NewBusRebindTxn(cfg Config) *BusRebindTxn
- func (b *BusRebindTxn) Begin(voiceID, from, to string) (string, error)
- func (b *BusRebindTxn) Reserve(txnID string) error
- func (b *BusRebindTxn) Commit(txnID string) error
- func (b *BusRebindTxn) Rollback(txnID string) error
- func (b *BusRebindTxn) Retire(bus string) error
- func (b *BusRebindTxn) Binding(voiceID string) (string, bool)
- func (b *BusRebindTxn) BindCount(bus string) int
- func (b *BusRebindTxn) TxnState(txnID string) (TxnState, error)
- func (b *BusRebindTxn) Pending() []TxnView
- func (b *BusRebindTxn) Snapshot() ([]byte, error)
- func (b *BusRebindTxn) Restore(data []byte) error
- func (b *BusRebindTxn) Stats() RebindStats

行为与边界要求：
1. 声部未绑定或声明的来源与当前绑定不符时 Begin 返回 ErrVoiceUnbound；同一语音已有未决事务时再次 Begin 返回 ErrAlreadyBound，不覆盖前一个事务。
2. 目标总线活跃时预留成功；目标已进入退役中返回 ErrTargetRetiring，原绑定保持，事务停在已创建状态可回退。
3. 提交前不得解除原绑定：预留之后、提交之前读取绑定，结果仍是原总线，两侧计数也保持原值。
4. 提交瞬间目标进入退役中时按提交拒绝处理：返回 ErrCommitDenied，原绑定保持，目标预留名额释放，事务可回退。
5. 提交要么整体生效要么整体不生效：生效后新绑定与两侧计数在同一时刻可见，任何读取都看不到声部同时挂在两条总线或两条都不挂。
6. 回退后绑定回到原总线，原总线计数不变，目标预留名额释放；重复回退同一事务得到同一结果，不重复扣减。
7. 同一句柄最多一条有效绑定：提交时发现目标总线已有该句柄的绑定，返回 ErrAlreadyBound 并整体回退，不留半条绑定。
8. 事务按创建序号推进：已提交或已回退的事务不能再次预留或提交，旧序号事务在更新的事务落定后被拒绝，返回 ErrTxnState。
9. 未决事务按创建序号升序列出，未知事务编号查询返回 ErrTxnNotFound；并发提交同一语音的两个事务只有一个成功，另一个按状态拒绝。
10. 两侧计数始终等于绑定表能推导出的数值：并发预留、提交与回退交错时，任何一次读取都不会看到计数与绑定表不符。
11. 快照保存绑定表、未决事务与各总线计数；恢复时计数与绑定表不符返回 ErrInvalidSnapshot 且现场不变；恢复后未决事务仍能提交或回退，结果与导出前一致。

验收以 BusRebindTxn 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
