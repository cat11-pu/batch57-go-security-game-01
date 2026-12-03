# batch57-go-safety-net-15 / nfs_session_epoch_fence

模块路径：gsb/batch57-go-safety-net-15
包名：task
实现文件：nfs_session_epoch_fence.go
用例目录：tests/（package task，经 gsb/batch57-go-safety-net-15 导入实现）

## 题面

远端文件服务在会话销毁重建后出了乱子：旧会话里没跑完的请求陆续返回，回复被写进了新会话的回复位，新会话的调用方收到根本不属于自己的结果；销毁之后旧代际的请求仍然被接受，还占着槽位；代际一直涨到上限后回绕成 0，新旧会话混在一起，调用方反复收到错位回复。请在本工程的 gsb/batch57-go-safety-net-15 模块修复，文件名 nfs_session_epoch_fence.go，类型 NfsSessionEpochFence，核心对象是会话代际栅栏与未完成回复的丢弃判定。

会话按单调代际创建与销毁，销毁时先立代际栅栏，再清空槽位与回复缓存；重建必须使用更大的代际和全新的槽位表。所有请求都带代际，旧代际的请求一律拒绝；销毁前已经进入执行、销毁后才完成的请求，其回复只能记审计，绝不能写入新会话。旧代际的快照也不能恢复到新会话上。

对外入口（签名与实现文件保持一致）：

NewNfsSessionEpochFence(slotCount int) (*NfsSessionEpochFence, error)
CreateSession(epoch uint64) error
DestroySession(epoch uint64) error
Begin(slot, seq int, epoch uint64) error
Complete(slot, seq int, epoch uint64, reply []byte) error
AcceptReply(epoch uint64) (bool, error)
LastEpoch() uint64
Epoch() uint64
Fence() uint64
SlotState(slot int, epoch uint64) (SlotView, error)
Snapshot() ([]byte, error) 与 Restore([]byte) error
Stats() FenceStats

需要维持的行为与边界：

1. 槽位数量必须为正，槽号从 0 开始，越界返回 ErrBadSlot；构造失败不产生可用实例。
2. 代际只增不减：没有会话时创建要求代际大于 0；会话存在时重复创建返回 ErrEpochOrder。
3. 重建代际必须严格大于上次销毁代际，等于或小于返回 ErrEpochOrder，不允许沿用旧代际重建。
4. 销毁要求代际等于当前会话代际，无会话或代际不符返回 ErrSessionClosed；销毁必须先立栅栏再清状态，顺序不可颠倒。
5. 栅栏一旦等于销毁代际就不再回退，后续任何老代际写入、重建与恢复都不能把栅栏改小。
6. 销毁后槽位表与回复缓存清空，重建使用全新槽位表，不继承上一代会话的槽位、序号与回复。
7. 所有请求带代际：Begin 的代际不等于当前会话代际返回 ErrStaleEpoch，旧代际请求一律拒绝且不占用槽位。
8. 销毁前已进入执行的请求在销毁后完成时返回 ErrStaleEpoch，回复只记审计、不写入新会话回复缓存，新会话也查不到这条回复。
9. Complete 要求槽位与序号在该代际下确实处于执行中，未 Begin 或序号不符返回 ErrBadSlot；同一槽位同一序号重复完成不覆盖首次回复。
10. AcceptReply 只接受当前代际，旧代际返回 false 并记审计；代际达到上限后再次创建返回 ErrEpochOrder，不得回绕到 0。
11. 快照保存会话代际、栅栏、槽位表与回复缓存；把旧代际快照恢复到新会话返回 ErrStaleEpoch，非法快照返回 ErrInvalidSnapshot，原状态不变，恢复后槽位状态与计数一致。
12. 销毁与完成并发时，回复要么在销毁前被接受，要么按旧代际审计拒绝，不出现销毁后仍写入槽位；LastEpoch、Epoch、Fence、SlotState 只读；Stats 分别统计创建、销毁、旧代际拒绝、审计回复与槽位执行，重复查询不改变计数。

硬性约束：代际只增不减，重建代际严格大于销毁代际，到上限后拒绝而不是回绕；销毁先立栅栏再清状态，旧代际请求与未完成回复一律隔离，回复只能进审计；槽位占用与完成写入必须原子，同一槽位同一序号只有一次成功；快照带代际，旧代际快照拒绝恢复。

验收以 NfsSessionEpochFence 的 go test ./... 15 条用例全过为准；不得修改或跳过用例，不得按固定输入写死；并发与恢复自行验证，全部使用标准库在本地实现。

## 运行方式

```bash
go build ./...
go vet ./...
gofmt -l .
go test ./... -count=1
```
